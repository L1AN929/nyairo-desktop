package main

// v08_microzone_test.go：桌面端「房间微气候带与同住窗/灯控制」接线验收
//   - scrubPartnerV08LivingTraces 保留共享房间的光线/窗/气味，未明确 shared 时剥掉私人工作断点；
//   - POST adjust_microzone_comfort 只放行 window_state / lamp_on / lamp_angle / note_cn，
//     伴侣座位与工作断点字段一律 403，非法枚举与类型一律 400，且被拒时零上游调用；
//   - web/index.html 的微气候带标记、按钮与纯中文文案接线。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV08MicrozoneScrubAtmosphereVsWorkBreakpoint(t *testing.T) {
	// 未显式 shared：安全氛围字段全部保留，私人工作断点与 extra 字段必须剥掉。
	raw := map[string]any{
		"data": map[string]any{
			"microzone_ecology": map[string]any{
				"weather":                 "rainy",
				"window_state":            "open",
				"lamp_on":                 true,
				"lamp_angle":              "soft_side",
				"aroma_cue_cn":            "屋里有刚温好的热汤香气",
				"sound_cue_cn":            "窗外雨声很轻",
				"salient_reasons":         []any{"窗边小桌正在反光", 42, "subject_private_drawer"},
				"is_quiet_background":     false,
				"preserved_work_ref":      "LEAK_WORK_REF",
				"preserved_breakpoint_cn": "LEAK_BREAKPOINT",
				"continuity_preserved":    true,
				"spots": map[string]any{
					"home_window_desk": map[string]any{
						"label_cn":         "窗边小桌",
						"light_quality":    "glare",
						"draft_state":      "chilly_draft",
						"shelter_exposure": "rain_splash",
						"subject_note_cn":  "LEAK_SPOT_NOTE",
					},
				},
			},
		},
	}
	out := scrubPartnerV08LivingTraces(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed microzone: %v", err)
	}
	for _, leak := range []string{
		"LEAK_WORK_REF", "LEAK_BREAKPOINT", "LEAK_SPOT_NOTE", "subject_private_drawer",
		"preserved_work_ref", "preserved_breakpoint_cn", "continuity_preserved", "42",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("microzone scrub leaked %q: %s", leak, encoded)
		}
	}

	dataMap, _ := out["data"].(map[string]any)
	if dataMap == nil {
		t.Fatalf("expected data envelope in scrubbed output: %+v", out)
	}
	mz, _ := dataMap["microzone_ecology"].(map[string]any)
	if mz == nil {
		t.Fatalf("expected microzone_ecology kept: %+v", dataMap)
	}
	if mz["weather"] != "rainy" || mz["window_state"] != "open" || mz["lamp_on"] != true ||
		mz["lamp_angle"] != "soft_side" || mz["aroma_cue_cn"] != "屋里有刚温好的热汤香气" ||
		mz["sound_cue_cn"] != "窗外雨声很轻" || mz["is_quiet_background"] != false {
		t.Fatalf("safe room atmosphere fields must be kept: %+v", mz)
	}
	reasons, _ := mz["salient_reasons"].([]any)
	if len(reasons) != 1 || reasons[0] != "窗边小桌正在反光" {
		t.Fatalf("expected clean salient_reasons only, got %+v", mz["salient_reasons"])
	}
	spots, _ := mz["spots"].(map[string]any)
	spot, _ := spots["home_window_desk"].(map[string]any)
	if spot == nil {
		t.Fatalf("expected sanitized spot kept: %+v", mz["spots"])
	}
	if len(spot) != 4 || spot["label_cn"] != "窗边小桌" || spot["light_quality"] != "glare" ||
		spot["draft_state"] != "chilly_draft" || spot["shelter_exposure"] != "rain_splash" {
		t.Fatalf("spot must keep only the four clean fields: %+v", spot)
	}
	for _, key := range []string{"preserved_work_ref", "preserved_breakpoint_cn", "continuity_preserved"} {
		if _, exists := mz[key]; exists {
			t.Fatalf("non-shared microzone must strip %q: %+v", key, mz)
		}
	}

	// 顶层也认；显式 shared 且非私有时才保留工作断点。
	shared := map[string]any{
		"microzone_ecology": map[string]any{
			"weather":                 "clear",
			"window_state":            "closed",
			"visibility":              "shared",
			"preserved_work_ref":      "work_shared_1",
			"preserved_breakpoint_cn": "写到第五行停笔",
			"continuity_preserved":    true,
		},
	}
	sharedOut := scrubPartnerV08LivingTraces(shared)
	sharedMz, _ := sharedOut["microzone_ecology"].(map[string]any)
	if sharedMz == nil {
		t.Fatalf("expected shared microzone kept: %+v", sharedOut)
	}
	if sharedMz["preserved_work_ref"] != "work_shared_1" ||
		sharedMz["preserved_breakpoint_cn"] != "写到第五行停笔" ||
		sharedMz["continuity_preserved"] != true {
		t.Fatalf("shared microzone may keep work continuity: %+v", sharedMz)
	}

	// 显式 private：整块微气候都不该被伴侣看到。
	privateOut := scrubPartnerV08LivingTraces(map[string]any{
		"microzone_ecology": map[string]any{
			"weather":            "clear",
			"visibility":         "private",
			"preserved_work_ref": "LEAK_PRIV_REF",
		},
	})
	if encodedPrivate, _ := json.Marshal(privateOut); strings.Contains(string(encodedPrivate), "LEAK_PRIV_REF") ||
		strings.Contains(string(encodedPrivate), "microzone_ecology") {
		t.Fatalf("private microzone must be dropped: %s", encodedPrivate)
	}
}

func TestV08MicrozoneComfortPartnerWhitelist(t *testing.T) {
	type capturedCall struct {
		path    string
		payload map[string]any
	}
	var (
		mu    sync.Mutex
		calls []capturedCall
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"mz-csrf-token"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{path: r.URL.Path, payload: m})
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/living-traces"

	rejectCases := []struct {
		body   string
		code   int
		reason string
	}{
		// 伴侣碰不到主体的座位、姿态与工作断点。
		{`{"action":"adjust_microzone_comfort","target_spot_id":"desk_inner"}`, 403, "FORBIDDEN_PARTNER_ACTION"},
		{`{"action":"adjust_microzone_comfort","posture_cn":"靠着椅背"}`, 403, "FORBIDDEN_PARTNER_ACTION"},
		{`{"action":"adjust_microzone_comfort","preserve_work_ref":"work_1"}`, 403, "FORBIDDEN_PARTNER_ACTION"},
		{`{"action":"adjust_microzone_comfort","preserve_breakpoint_cn":"写到第三段停笔"}`, 403, "FORBIDDEN_PARTNER_ACTION"},
		// 夹带可见性同样被既有身份字段门禁挡下，绝不转发。
		{`{"action":"adjust_microzone_comfort","window_state":"closed","visibility":"private"}`, 400, "INVALID_FIELDS"},
		// 非法枚举与类型。
		{`{"action":"adjust_microzone_comfort","window_state":"slammed"}`, 400, "INVALID_WINDOW_STATE"},
		{`{"action":"adjust_microzone_comfort","window_state":3}`, 400, "INVALID_WINDOW_STATE"},
		{`{"action":"adjust_microzone_comfort","lamp_on":"yes"}`, 400, "INVALID_LAMP_ON"},
		{`{"action":"adjust_microzone_comfort","lamp_on":1}`, 400, "INVALID_LAMP_ON"},
		{`{"action":"adjust_microzone_comfort","lamp_on":null}`, 400, "INVALID_LAMP_ON"},
		{`{"action":"adjust_microzone_comfort","lamp_angle":"diagonal"}`, 400, "INVALID_LAMP_ANGLE"},
		{`{"action":"adjust_microzone_comfort","lamp_angle":true}`, 400, "INVALID_LAMP_ANGLE"},
		// 一个可调字段都没有。
		{`{"action":"adjust_microzone_comfort"}`, 400, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"adjust_microzone_comfort","note_cn":"只是想说句话"}`, 400, "MISSING_REQUIRED_FIELDS"},
		// note 超长。
		{`{"action":"adjust_microzone_comfort","window_state":"ajar","note_cn":"` + strings.Repeat("久", 81) + `"}`, 400, "INVALID_NOTE"},
	}
	for _, tc := range rejectCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, tc.body)
		if code != tc.code || doc["ok"] != false || doc["reason"] != tc.reason {
			t.Fatalf("body %s expected %d reason %s, got %d %s", tc.body, tc.code, tc.reason, code, raw)
		}
	}
	mu.Lock()
	rejectedUpstream := len(calls)
	mu.Unlock()
	if rejectedUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls on rejected comfort requests, got %d", rejectedUpstream)
	}

	// 合法请求：从零重建干净荷载，只转发可调的窗与灯，operation_key 必须重新铸造。
	validBodies := []string{
		`{"action":"adjust_microzone_comfort","window_state":" ajar ","lamp_on":true,"lamp_angle":"soft_side","note_cn":"  顺手留条缝  ","operation_key":"forged","extra_secret":"drop_me"}`,
		`{"action":"adjust_microzone_comfort","lamp_on":false}`,
	}
	for _, body := range validBodies {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid comfort action expected 200 ok:true, got %d %s", code, raw)
		}
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("expected 2 upstream POST calls, got %d", len(gotCalls))
	}
	for _, c := range gotCalls {
		if c.path != "/api/phone/v08/living-traces" {
			t.Fatalf("unexpected upstream path %q", c.path)
		}
		if c.payload["action"] != "adjust_microzone_comfort" {
			t.Fatalf("unexpected forwarded action: %+v", c.payload)
		}
		opKey, _ := c.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, "desk-v08mz-") || opKey == "forged" {
			t.Fatalf("operation_key must be re-minted, got %q", opKey)
		}
		for _, banned := range []string{
			"extra_secret", "target_spot_id", "posture_cn", "preserve_work_ref",
			"preserve_breakpoint_cn", "visibility", "uid", "capability",
		} {
			if _, leaked := c.payload[banned]; leaked {
				t.Fatalf("comfort payload leaked forbidden field %q: %+v", banned, c.payload)
			}
		}
	}

	c0 := gotCalls[0].payload
	if c0["window_state"] != "ajar" || c0["lamp_on"] != true || c0["lamp_angle"] != "soft_side" ||
		c0["note_cn"] != "顺手留条缝" {
		t.Fatalf("unexpected clean comfort payload: %+v", c0)
	}
	if len(c0) != 6 {
		t.Fatalf("expected exactly 6 clean comfort fields, got %+v", c0)
	}

	c1 := gotCalls[1].payload
	if c1["lamp_on"] != false {
		t.Fatalf("strict false lamp_on must be forwarded as bool false: %+v", c1)
	}
	if len(c1) != 3 {
		t.Fatalf("expected exactly 3 clean fields for lamp-only request, got %+v", c1)
	}
}

func TestV08MicrozoneWebHTMLWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		`id="v08MicrozoneBar"`,
		`id="v08MicrozoneSummary"`,
		`id="btnV08MzWindowClose"`,
		`id="btnV08MzWindowAjar"`,
		`id="btnV08MzSoftLamp"`,
		"顺手关好窗",
		"窗留条小缝",
		"开盏柔光侧灯",
		"adjust_microzone_comfort",
		"data.microzone_ecology",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected microzone marker %q in web/index.html", marker)
		}
	}

	// 微气候带必须排在分区列表上方，方便先看氛围再看分区。
	barIdx := strings.Index(html, `id="v08MicrozoneBar"`)
	zonesIdx := strings.Index(html, `id="v08MatterZonesList"`)
	if barIdx < 0 || zonesIdx < 0 || barIdx > zonesIdx {
		t.Fatalf("expected #v08MicrozoneBar above #v08MatterZonesList (bar=%d zones=%d)", barIdx, zonesIdx)
	}

	start := barIdx
	end := strings.Index(html[start:], `id="v08MatterZonesList"`)
	if end <= 0 {
		t.Fatalf("missing #v08MatterZonesList anchor after microzone bar")
	}
	block := html[start : start+end]
	for _, rawToken := range []string{
		"glare", "rain_splash", "soft_side", "desk_inner", "sheltered_slow_dry",
		"chilly_draft", "window_state", "lamp_on", "lamp_angle", "_cn\"",
	} {
		if strings.Contains(block, rawToken) {
			t.Fatalf("microzone markup must not expose raw enum %q", rawToken)
		}
	}
	for _, r := range block {
		if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
			t.Fatalf("microzone markup must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
		}
	}
}
