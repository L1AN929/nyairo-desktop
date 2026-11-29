package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

func TestV05HomeCraftAndLivingTownBuildersZeroActorSide(t *testing.T) {
	// 1. Living Town 3 new partner builders: strict whitelist, freshly minted operation_key, ZERO actor_side
	ltCases := []struct {
		name     string
		action   string
		raw      map[string]any
		wantKeys []string
	}{
		{
			name:   "leave_drifting_book",
			action: "leave_drifting_book",
			raw: map[string]any{
				"book_title":     "  海边旧信集  ",
				"slip_note_cn":   "  读完记得在窗边喝口热茶  ",
				"spot_id":        "old_bookshop",
				"actor_side":     "subject",
				"author_side":    "subject",
				"operation_key":  "FORGED_KEY",
				"evil_smuggling": true,
			},
			wantKeys: []string{"action", "operation_key", "book_title", "slip_note_cn", "spot_id"},
		},
		{
			name:   "borrow_or_annotate_drifting_book",
			action: "borrow_or_annotate_drifting_book",
			raw: map[string]any{
				"book_id":        "book_starter_01",
				"op":             "return_with_note",
				"margin_note_cn": "第三章写海风那段很安静",
				"actor_side":     "subject",
				"operation_key":  "FORGED_KEY",
			},
			wantKeys: []string{"action", "operation_key", "book_id", "op", "margin_note_cn"},
		},
		{
			name:   "post_bulletin_followup",
			action: "post_bulletin_followup",
			raw: map[string]any{
				"notice_id":     "notice_alley_cat",
				"title_cn":      "巷口小猫近况",
				"followup_cn":   "今天下午它在旧书店台阶上打盹了",
				"actor_side":    "subject",
				"operation_key": "FORGED_KEY",
			},
			wantKeys: []string{"action", "operation_key", "notice_id", "title_cn", "followup_cn"},
		},
	}

	for _, tc := range ltCases {
		clean, code, errBody := buildV05LivingTownPartnerPayload(tc.action, tc.raw)
		if code != 0 || errBody != nil {
			t.Fatalf("%s unexpectedly failed: code=%d err=%+v", tc.name, code, errBody)
		}
		if _, has := clean["actor_side"]; has {
			t.Fatalf("%s MUST NOT contain actor_side: %+v", tc.name, clean)
		}
		if _, has := clean["author_side"]; has {
			t.Fatalf("%s MUST NOT contain author_side: %+v", tc.name, clean)
		}
		if _, has := clean["evil_smuggling"]; has {
			t.Fatalf("%s MUST strip unknown key: %+v", tc.name, clean)
		}
		if opk, _ := clean["operation_key"].(string); !strings.HasPrefix(opk, "op_v05lt_") || opk == "FORGED_KEY" {
			t.Fatalf("%s must freshly mint operation_key, got %q", tc.name, opk)
		}
		if len(clean) != len(tc.wantKeys) {
			t.Fatalf("%s key count=%d want %d: %+v", tc.name, len(clean), len(tc.wantKeys), clean)
		}
		for _, k := range tc.wantKeys {
			if _, ok := clean[k]; !ok {
				t.Fatalf("%s missing expected key %q: %+v", tc.name, k, clean)
			}
		}
	}

	// Living Town negative validation checks
	if _, code, _ := buildV05LivingTownPartnerPayload("leave_drifting_book", map[string]any{"book_title": ""}); code != http.StatusBadRequest {
		t.Fatalf("empty book_title expected 400, got %d", code)
	}
	if _, code, _ := buildV05LivingTownPartnerPayload("borrow_or_annotate_drifting_book", map[string]any{"book_id": "b1", "op": "steal"}); code != http.StatusBadRequest {
		t.Fatalf("invalid op expected 400, got %d", code)
	}
	if _, code, _ := buildV05LivingTownPartnerPayload("post_bulletin_followup", map[string]any{"followup_cn": ""}); code != http.StatusBadRequest {
		t.Fatalf("empty followup_cn expected 400, got %d", code)
	}

	// 2. Home Craft all 7 partner builders: strict whitelist, nested item stripping, freshly minted operation_key, ZERO actor_side
	hcCases := []struct {
		name     string
		action   string
		raw      map[string]any
		wantKeys []string
	}{
		{
			name:   "log_object_patina_or_repair",
			action: "log_object_patina_or_repair",
			raw: map[string]any{
				"object_id":     "ceramic_mug",
				"event_kind":    "mended",
				"note_cn":       "杯口磕了一小块，用金缮细细补好",
				"actor_side":    "subject",
				"wear_pct":      15,
				"operation_key": "FORGED_HC",
			},
			wantKeys: []string{"action", "operation_key", "object_id", "event_kind", "note_cn"},
		},
		{
			name:   "propose_arrangement_change",
			action: "propose_arrangement_change",
			raw: map[string]any{
				"object_id":   "warm_desk_lamp",
				"target_zone": "window_sill",
				"reason_cn":   "傍晚窗台光线暗，挪过去看书更柔和",
				"actor_side":  "subject",
				"proposed_by": "subject",
			},
			wantKeys: []string{"action", "operation_key", "object_id", "target_zone", "reason_cn"},
		},
		{
			name:   "resolve_arrangement_compromise",
			action: "resolve_arrangement_compromise",
			raw: map[string]any{
				"proposal_id":     "arr_1_abc",
				"decision":        "compromise_middle",
				"compromise_zone": "hearth_table",
				"note_cn":         "先摆在餐桌暖灯旁，两边都顺手",
				"actor_side":      "subject",
			},
			wantKeys: []string{"action", "operation_key", "proposal_id", "decision", "compromise_zone", "note_cn"},
		},
		{
			name:   "pack_moving_carton",
			action: "pack_moving_carton",
			raw: map[string]any{
				"origin_town_cn": "雾港旧屋",
				"items": []any{
					map[string]any{
						"label_cn":         "旧木书签",
						"keepsake_note_cn": "在海边旧书店捡到的雪松木书签",
						"actor_side":       "subject",
						"extra_drop":       123,
					},
				},
				"actor_side": "subject",
			},
			wantKeys: []string{"action", "operation_key", "origin_town_cn", "items"},
		},
		{
			name:   "unpack_carton_item",
			action: "unpack_carton_item",
			raw: map[string]any{
				"carton_id":      "carton_1_abc",
				"item_id":        "ci_1_def",
				"target_zone":    "entryway_shelf",
				"settle_note_cn": "进门就能看见它",
				"actor_side":     "subject",
			},
			wantKeys: []string{"action", "operation_key", "carton_id", "item_id", "target_zone", "settle_note_cn"},
		},
		{
			name:   "mint_parallel_postcard",
			action: "mint_parallel_postcard",
			raw: map[string]any{
				"greeting_cn":     "今晚窗外有桂花香，遥寄一盏灯",
				"sender_label_cn": "东窗住客",
				"town_name_cn":    "海坡小镇",
				"actor_side":      "subject",
			},
			wantKeys: []string{"action", "operation_key", "greeting_cn", "sender_label_cn", "town_name_cn"},
		},
		{
			name:   "import_parallel_postcard",
			action: "import_parallel_postcard",
			raw: map[string]any{
				"png_base64":         "data:image/png;base64, iVBORw0KGgo= \n",
				"from_friend_note_cn": "收到远方寄来的秋意明信片",
				"actor_side":         "subject",
			},
			wantKeys: []string{"action", "operation_key", "png_base64", "from_friend_note_cn"},
		},
	}

	for _, tc := range hcCases {
		clean, code, errBody := buildV05HomeCraftPartnerPayload(tc.action, tc.raw)
		if code != 0 || errBody != nil {
			t.Fatalf("%s unexpectedly failed: code=%d err=%+v", tc.name, code, errBody)
		}
		if _, has := clean["actor_side"]; has {
			t.Fatalf("%s MUST NOT contain actor_side: %+v", tc.name, clean)
		}
		if opk, _ := clean["operation_key"].(string); !strings.HasPrefix(opk, "op_v05hc_") || opk == "FORGED_HC" {
			t.Fatalf("%s must freshly mint operation_key, got %q", tc.name, opk)
		}
		if len(clean) != len(tc.wantKeys) {
			t.Fatalf("%s key count=%d want %d: %+v", tc.name, len(clean), len(tc.wantKeys), clean)
		}
		for _, k := range tc.wantKeys {
			if _, ok := clean[k]; !ok {
				t.Fatalf("%s missing expected key %q: %+v", tc.name, k, clean)
			}
		}
		if tc.action == "pack_moving_carton" {
			items, _ := clean["items"].([]map[string]any)
			if len(items) != 1 {
				t.Fatalf("pack_moving_carton expected 1 rebuilt item, got %+v", clean["items"])
			}
			if _, hasNestedActor := items[0]["actor_side"]; hasNestedActor {
				t.Fatalf("pack_moving_carton leaked nested actor_side: %+v", items[0])
			}
			if _, hasExtra := items[0]["extra_drop"]; hasExtra {
				t.Fatalf("pack_moving_carton leaked nested extra field: %+v", items[0])
			}
		}
		if tc.action == "import_parallel_postcard" {
			if got, _ := clean["png_base64"].(string); got != "iVBORw0KGgo=" {
				t.Fatalf("import_parallel_postcard should strip data URI prefix and whitespace, got %q", got)
			}
		}
	}

	// Home Craft negative validation checks
	badHCCases := []struct {
		action string
		raw    map[string]any
	}{
		{"unknown_action", map[string]any{}},
		{"log_object_patina_or_repair", map[string]any{"object_id": "ceramic_mug", "event_kind": "destroyed", "note_cn": "bad"}},
		{"propose_arrangement_change", map[string]any{"object_id": "ceramic_mug", "target_zone": "roof_attic", "reason_cn": "bad"}},
		{"resolve_arrangement_compromise", map[string]any{"proposal_id": "p1", "decision": "force_override"}},
		{"resolve_arrangement_compromise", map[string]any{"proposal_id": "p1", "decision": "compromise_middle", "compromise_zone": "invalid_zone"}},
		{"pack_moving_carton", map[string]any{"origin_town_cn": "旧镇", "items": []any{}}},
		{"unpack_carton_item", map[string]any{"carton_id": "c1", "item_id": "i1", "target_zone": "bad_zone"}},
		{"mint_parallel_postcard", map[string]any{"greeting_cn": ""}},
		{"import_parallel_postcard", map[string]any{"png_base64": ""}},
	}
	for _, bc := range badHCCases {
		if _, code, _ := buildV05HomeCraftPartnerPayload(bc.action, bc.raw); code != http.StatusBadRequest {
			t.Fatalf("bad home-craft %s expected 400, got %d", bc.action, code)
		}
	}
	if _, code, errBody := buildV05HomeCraftPartnerPayload("import_parallel_postcard", map[string]any{
		"png_base64": strings.Repeat("A", v05MaxPostcardB64Bytes+16),
	}); code != http.StatusBadRequest || !strings.Contains(v05Str(errBody, "reason"), "360KB") {
		t.Fatalf("oversized b64 expected 400 mentioning 360KB, got code=%d body=%+v", code, errBody)
	}
}

func TestV05HomeCraftGatewayCSRFOfflineLimitAndNoActorSideWire(t *testing.T) {
	// 1. Offline honest degradation + CSRF 403 + 512KB limit check
	dOff := &Desktop{csrfToken: "csrf-hc-guard", cfg: Config{DayPort: 1}}
	muxOff := http.NewServeMux()
	dOff.registerV05LivingWorldRoutes(muxOff)

	// GET offline -> honest 200 ok:false available:false
	recGetOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recGetOff, httptest.NewRequest(http.MethodGet, v05HomeCraftRoute, nil))
	if recGetOff.Code != http.StatusOK {
		t.Fatalf("offline GET expected 200, got %d", recGetOff.Code)
	}
	var offDoc map[string]any
	_ = json.Unmarshal(recGetOff.Body.Bytes(), &offDoc)
	if okVal, _ := offDoc["ok"].(bool); okVal {
		t.Fatalf("offline GET must not fake ok:true: %s", recGetOff.Body.String())
	}
	if avail, _ := offDoc["available"].(bool); avail {
		t.Fatalf("offline GET must return available:false: %s", recGetOff.Body.String())
	}

	// POST without CSRF on /api/v05/home-craft and /api/v05/living-town -> 403 FORBIDDEN_CSRF
	for _, route := range []string{v05HomeCraftRoute, v05LivingTownRoute} {
		recNoCSRF := httptest.NewRecorder()
		reqNoCSRF := httptest.NewRequest(http.MethodPost, route, strings.NewReader(`{"action":"mint_parallel_postcard","greeting_cn":"你好"}`))
		muxOff.ServeHTTP(recNoCSRF, reqNoCSRF)
		if recNoCSRF.Code != http.StatusForbidden || !strings.Contains(recNoCSRF.Body.String(), "FORBIDDEN_CSRF") {
			t.Fatalf("%s missing CSRF expected 403 FORBIDDEN_CSRF, got %d %s", route, recNoCSRF.Code, recNoCSRF.Body.String())
		}
	}

	// POST with wrong CSRF -> 403 FORBIDDEN_CSRF
	recWrongCSRF := httptest.NewRecorder()
	reqWrongCSRF := httptest.NewRequest(http.MethodPost, v05HomeCraftRoute, strings.NewReader(`{"action":"mint_parallel_postcard","greeting_cn":"你好"}`))
	reqWrongCSRF.Header.Set("X-Nyairo-CSRF", "wrong-token")
	muxOff.ServeHTTP(recWrongCSRF, reqWrongCSRF)
	if recWrongCSRF.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF expected 403, got %d", recWrongCSRF.Code)
	}

	// POST > 512 KB rejected cleanly with 400 BAD_JSON
	hugePayload := `{"action":"import_parallel_postcard","png_base64":"` + strings.Repeat("A", 530*1024) + `"}`
	recHuge := httptest.NewRecorder()
	reqHuge := httptest.NewRequest(http.MethodPost, v05HomeCraftRoute, strings.NewReader(hugePayload))
	reqHuge.Header.Set("X-Nyairo-CSRF", dOff.csrfToken)
	muxOff.ServeHTTP(recHuge, reqHuge)
	if recHuge.Code != http.StatusBadRequest {
		t.Fatalf("oversized >512KB POST expected 400, got %d: %s", recHuge.Code, recHuge.Body.String())
	}

	// 2. Wire-level check against mock upstream: >128KB (e.g. 220KB) PNG base64 ACCEPTED up to 512KB,
	//    and ZERO actor_side or capability headers forwarded to upstream!
	var capturedBody map[string]any
	var capturedCapHeader string
	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"up-csrf-hc"}`))
			return
		}
		if r.URL.Path == v05HomeCraftUpstreamPath && r.Method == http.MethodPost {
			capturedCapHeader = r.Header.Get("X-Nyairo-Subject-Capability")
			_ = json.NewDecoder(r.Body).Decode(&capturedBody)
			_, _ = w.Write([]byte(`{"ok":true,"llm_calls":0,"private_notes":"MUST_BE_STRIPPED","data":{"ok":true}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockUp.Close()

	dMock := &Desktop{csrfToken: "csrf-hc-wire", cfg: Config{DayPort: v08TestPort(t, mockUp)}}
	muxMock := http.NewServeMux()
	dMock.registerV05LivingWorldRoutes(muxMock)

	// 220KB base64 payload (larger than old 128KB limit, well within 512KB limit & 360KB b64 cap)
	medB64 := strings.Repeat("A", 220*1024)
	wireReqBody := `{"action":"import_parallel_postcard","png_base64":"` + medB64 + `","actor_side":"subject","capability_token":"evil"}`
	recWire := httptest.NewRecorder()
	reqWire := httptest.NewRequest(http.MethodPost, v05HomeCraftRoute, strings.NewReader(wireReqBody))
	reqWire.Header.Set("X-Nyairo-CSRF", dMock.csrfToken)
	muxMock.ServeHTTP(recWire, reqWire)
	if recWire.Code != http.StatusOK {
		t.Fatalf("220KB import POST should pass 512KB limit, got %d %s", recWire.Code, recWire.Body.String())
	}
	if strings.Contains(recWire.Body.String(), "MUST_BE_STRIPPED") {
		t.Fatalf("gateway must strip private_notes from response: %s", recWire.Body.String())
	}
	if capturedCapHeader != "" {
		t.Fatalf("partner gateway must never forward subject capability header, got %q", capturedCapHeader)
	}
	if _, hasActor := capturedBody["actor_side"]; hasActor {
		t.Fatalf("wire payload to upstream must contain zero actor_side: %+v", capturedBody)
	}
	if _, hasCap := capturedBody["capability_token"]; hasCap {
		t.Fatalf("wire payload to upstream must strip capability_token: %+v", capturedBody)
	}
}

func TestV05HomeCraftHygieneIndexHTMLAndFrontendMarkers(t *testing.T) {
	const bannedPronoun = "\u5979"
	const bannedName = "\u5343\u4ee3"

	// 1. web/index.html untouched invariant: count of bannedPronoun == 7, zero bannedName
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)
	if cnt := strings.Count(html, bannedPronoun); cnt != 7 {
		t.Fatalf("web/index.html pronoun count=%d, want strictly 7", cnt)
	}
	if strings.Contains(html, bannedName) {
		t.Fatalf("web/index.html must contain zero hardcoded name")
	}

	// 2. Check all 3 exclusive owned files: pure LF, zero BOM, zero emojis, zero banned strings
	ownedFiles := []string{
		"v05_living_world.go",
		filepath.Join("web", "js", "v05-living-world.js"),
		"v05_home_craft_test.go",
	}
	for _, fp := range ownedFiles {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("%s must not have UTF-8 BOM", fp)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF line endings (found CRLF)", fp)
		}
		txt := string(b)
		if strings.Contains(txt, bannedPronoun) || strings.Contains(txt, bannedName) {
			t.Fatalf("%s must stay pronoun-neutral (zero banned pronoun/name)", fp)
		}
		for _, r := range txt {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis/unicode.So, found U+%04X", fp, r)
			}
		}
		if strings.HasPrefix(fp, "web") {
			if strings.Contains(txt, "http://") || strings.Contains(txt, "https://") {
				t.Fatalf("%s must not contain external URLs", fp)
			}
		}
	}

	// 3. Static audit of v05_living_world.go: zero actor_side injection into outbound clean map
	goRaw, _ := os.ReadFile("v05_living_world.go")
	if strings.Contains(string(goRaw), `clean["actor_side"]`) {
		t.Fatalf("v05_living_world.go must never inject actor_side into clean payload")
	}

	// 4. Node syntax check & required interactive UI markers in web/js/v05-living-world.js
	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Fatalf("node executable not found")
	}
	if out, err := exec.Command(nodeBin, "--check", filepath.Join("web", "js", "v05-living-world.js")).CombinedOutput(); err != nil {
		t.Fatalf("node --check web/js/v05-living-world.js failed: %v\n%s", err, string(out))
	}

	jsRaw, _ := os.ReadFile(filepath.Join("web", "js", "v05-living-world.js"))
	jsTxt := string(jsRaw)
	requiredMarkers := []string{
		"闭眼听街景·声音与气味地图",
		"sound_scent_map",
		"小镇漂流书箱",
		"drifting_bookbox",
		"leave_drifting_book",
		"borrow_or_annotate_drifting_book",
		"小镇布告栏后续",
		"bulletin_followups",
		"post_bulletin_followup",
		"v05HomeCraftSubHost",
		"renderHomeCraftCard",
		"/api/v05/home-craft",
		"物件包浆与修补手账",
		"log_object_patina_or_repair",
		"小家布置与温柔商量",
		"propose_arrangement_change",
		"resolve_arrangement_compromise",
		"照这样摆",
		"折中摆法",
		"还是先不动",
		"玄关搬家纸箱",
		"pack_moving_carton",
		"unpack_carton_item",
		"跨电脑明信片漂流墙",
		"生成可寄送 PNG 明信片",
		"mint_parallel_postcard",
		"导入朋友寄来的明信片 PNG",
		`accept="image/png"`,
		"import_parallel_postcard",
	}
	for _, mk := range requiredMarkers {
		if !strings.Contains(jsTxt, mk) {
			t.Fatalf("web/js/v05-living-world.js missing required UI marker %q", mk)
		}
	}
}

func TestV05HomeCraftAndSensoryMapCrossStackRealPython(t *testing.T) {
	backendRoot := `D:\nyairo-rc1-body-backend`
	if _, err := os.Stat(filepath.Join(backendRoot, "components", "phone", "v05_home_craft_view.py")); err != nil {
		t.Skip("backend v05_home_craft_view.py not found yet")
	}
	pythonBin := "python"
	if _, err := exec.LookPath(pythonBin); err != nil {
		pythonBin = "python3"
		if _, err2 := exec.LookPath(pythonBin); err2 != nil {
			t.Skip("python not available on Windows PATH for live cross-stack test")
		}
	}

	tmpDir := t.TempDir()
	portFile := filepath.Join(tmpDir, "port.txt")
	pyScript := `
import pathlib, sys
sys.path.insert(0, r"D:\nyairo-rc1-body-backend")
from components.phone import server as ps, service as svc_mod
root = pathlib.Path(sys.argv[1])
inst = {
    "root": str(root),
    "subject": "chiyo.global",
    "world_home": str(root / "world"),
    "supply_socket": str(root / "run" / "supply.sock"),
    "private_items_artifact_id": "art_priv",
    "artifact_grant_id": "grant_priv",
    "workspace_id": "ws_default",
}
svc = svc_mod.PhoneService(inst)
srv = ps.PhoneHTTPServer(("127.0.0.1", 0), service=svc, csrf_token="live-py-hc-csrf")
pathlib.Path(sys.argv[2]).write_text(str(srv.server_address[1]), encoding="utf-8")
srv.serve_forever()
`
	cmd := exec.Command(pythonBin, "-B", "-c", pyScript, tmpDir, portFile)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed starting real Python backend: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	var pyPort int
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(portFile); err == nil {
			var p int
			if err2 := json.Unmarshal(raw, &p); err2 == nil && p > 0 && portOpen(p) {
				pyPort = p
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if pyPort == 0 {
		t.Fatalf("real Python backend failed to open port within 8s; stderr=%s", stderrBuf.String())
	}

	dLive := &Desktop{
		csrfToken: "csrf-live-hc",
		cfg:       Config{DayPort: pyPort},
	}
	mux := http.NewServeMux()
	dLive.registerV05LivingWorldRoutes(mux)

	getJSON := func(route string) (int, map[string]any, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route, nil))
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		return rec.Code, doc, rec.Body.String()
	}
	postJSON := func(route string, body map[string]any) (int, map[string]any, string) {
		raw, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nyairo-CSRF", dLive.csrfToken)
		mux.ServeHTTP(rec, req)
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		return rec.Code, doc, rec.Body.String()
	}

	// 1. Zero-write GET /api/v05/living-town -> sound_scent_map (7 spots), drifting_bookbox, bulletin_followups
	code, ltDoc, ltRaw := getJSON(v05LivingTownRoute)
	if code != http.StatusOK || ltDoc["ok"] != true || ltDoc["available"] != true {
		t.Fatalf("GET living-town failed: %d %s", code, ltRaw)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "world", "v05_living_town.json")); err == nil {
		t.Fatalf("GET living-town must be 100%% zero-write, but created v05_living_town.json")
	}
	ssMap, _ := ltDoc["sound_scent_map"].([]any)
	if len(ssMap) != 7 {
		t.Fatalf("expected 7 spots in sound_scent_map, got %d: %s", len(ssMap), ltRaw)
	}
	for _, entry := range ssMap {
		m, _ := entry.(map[string]any)
		for _, reqKey := range []string{"spot_id", "name_cn", "scent_cn", "sound_cn", "tactile_air_cn"} {
			if s, _ := m[reqKey].(string); strings.TrimSpace(s) == "" {
				t.Fatalf("sound_scent_map item missing %q: %+v", reqKey, m)
			}
		}
	}

	// 2. Drifting bookbox leave -> borrow -> return_with_note + bulletin followup
	code, leaveDoc, leaveRaw := postJSON(v05LivingTownRoute, map[string]any{
		"action":       "leave_drifting_book",
		"book_title":   "灯塔小札",
		"slip_note_cn": "翻开第十二页有海盐气味",
		"spot_id":      "old_bookshop",
		"actor_side":   "subject", // must be stripped by Go gateway!
	})
	if code != http.StatusOK || leaveDoc["ok"] != true {
		t.Fatalf("leave_drifting_book failed: %d %s", code, leaveRaw)
	}
	leaveRcpt, _ := leaveDoc["action_receipt"].(map[string]any)
	bookObj, _ := leaveRcpt["book"].(map[string]any)
	bookID, _ := bookObj["book_id"].(string)
	if bookID == "" || bookObj["left_by_side"] != "partner" {
		t.Fatalf("expected partner-attributed drifting book_id, got %+v", bookObj)
	}

	code, borDoc, borRaw := postJSON(v05LivingTownRoute, map[string]any{
		"action":  "borrow_or_annotate_drifting_book",
		"book_id": bookID,
		"op":      "borrow",
	})
	if code != http.StatusOK || borDoc["ok"] != true {
		t.Fatalf("borrow drifting book failed: %d %s", code, borRaw)
	}

	code, retDoc, retRaw := postJSON(v05LivingTownRoute, map[string]any{
		"action":         "borrow_or_annotate_drifting_book",
		"book_id":        bookID,
		"op":             "return_with_note",
		"margin_note_cn": "在河岸长椅一口气读完了",
	})
	if code != http.StatusOK || retDoc["ok"] != true || !strings.Contains(retRaw, "在河岸长椅一口气读完了") {
		t.Fatalf("return_with_note failed: %d %s", code, retRaw)
	}

	code, bulDoc, bulRaw := postJSON(v05LivingTownRoute, map[string]any{
		"action":      "post_bulletin_followup",
		"title_cn":    "旧书店门口多了一盆迷迭香",
		"followup_cn": "老板说路过可以轻轻掐一叶闻闻",
	})
	if code != http.StatusOK || bulDoc["ok"] != true || !strings.Contains(bulRaw, "老板说路过可以轻轻掐一叶闻闻") {
		t.Fatalf("post_bulletin_followup failed: %d %s", code, bulRaw)
	}

	// 3. Zero-write GET /api/v05/home-craft
	code, hcDoc, hcRaw := getJSON(v05HomeCraftRoute)
	if code != http.StatusOK || hcDoc["ok"] != true || hcDoc["available"] != true {
		t.Fatalf("GET home-craft failed: %d %s", code, hcRaw)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "world", "v05_home_craft.json")); err == nil {
		t.Fatalf("GET home-craft must be 100%% zero-write, but created v05_home_craft.json")
	}
	if llmVal, _ := hcDoc["llm_calls"].(float64); llmVal != 0 {
		t.Fatalf("GET home-craft must have llm_calls=0, got %v", hcDoc["llm_calls"])
	}
	patinaList, _ := hcDoc["object_patina"].([]any)
	if len(patinaList) < 6 {
		t.Fatalf("expected 6 starter room objects in object_patina, got %d", len(patinaList))
	}

	// 4. Ch.67 Object patina & repair (no numeric wear/durability)
	code, patDoc, patRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":     "log_object_patina_or_repair",
		"object_id":  "ceramic_mug",
		"event_kind": "mended",
		"note_cn":    "杯沿磕出细纹，涂金漆补妥后握着更顺手",
		"actor_side": "subject",
	})
	if code != http.StatusOK || patDoc["ok"] != true || !strings.Contains(patRaw, "涂金漆补妥后握着更顺手") {
		t.Fatalf("log_object_patina_or_repair failed: %d %s", code, patRaw)
	}
	if strings.Contains(patRaw, "wear_pct") || strings.Contains(patRaw, "durability_pct") {
		t.Fatalf("object_patina must never include numeric wear/durability fields: %s", patRaw)
	}

	// 5. Ch.98+103 Arrangement negotiation: propose (no teleport) -> compromise_middle
	code, propDoc, propRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":      "propose_arrangement_change",
		"object_id":   "warm_desk_lamp",
		"target_zone": "bedside",
		"reason_cn":   "睡前翻几页书光线正好",
	})
	if code != http.StatusOK || propDoc["ok"] != true {
		t.Fatalf("propose_arrangement_change failed: %d %s", code, propRaw)
	}
	propRcpt, _ := propDoc["action_receipt"].(map[string]any)
	if tele, _ := propRcpt["object_teleported"].(bool); tele {
		t.Fatalf("proposal must NOT forcibly teleport object")
	}
	propObj, _ := propRcpt["proposal"].(map[string]any)
	propID, _ := propObj["proposal_id"].(string)
	if propID == "" {
		t.Fatalf("missing proposal_id in %+v", propRcpt)
	}

	code, resDoc, resRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":          "resolve_arrangement_compromise",
		"proposal_id":     propID,
		"decision":        "compromise_middle",
		"compromise_zone": "hearth_table",
		"note_cn":         "放餐桌暖灯旁，晚饭后和睡前都方便",
	})
	if code != http.StatusOK || resDoc["ok"] != true {
		t.Fatalf("resolve_arrangement_compromise failed: %d %s", code, resRaw)
	}
	resRcpt, _ := resDoc["action_receipt"].(map[string]any)
	if resRcpt["moved_to_zone"] != "hearth_table" {
		t.Fatalf("expected moved_to_zone=hearth_table, got %+v", resRcpt)
	}

	// Second arrangement proposal settled gently with keep_current_gently
	code, prop2Doc, prop2Raw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":      "propose_arrangement_change",
		"object_id":   "linen_throw",
		"target_zone": "entryway_shelf",
		"reason_cn":   "出门顺手披着方便",
	})
	if code != http.StatusOK || prop2Doc["ok"] != true {
		t.Fatalf("second propose_arrangement_change failed: %d %s", code, prop2Raw)
	}
	prop2ID, _ := prop2Doc["action_receipt"].(map[string]any)["proposal"].(map[string]any)["proposal_id"].(string)
	code, keepDoc, keepRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":      "resolve_arrangement_compromise",
		"proposal_id": prop2ID,
		"decision":    "keep_current_gently",
		"note_cn":     "还是留床头晚上盖着暖和",
	})
	if code != http.StatusOK || keepDoc["ok"] != true || keepDoc["action_receipt"].(map[string]any)["moved_to_zone"] != "bedside" {
		t.Fatalf("keep_current_gently failed: %d %s", code, keepRaw)
	}

	// 6. Ch.106 Moving carton pack -> unpack item 1 (UNPACKING) -> unpack item 2 (ALL_SETTLED) + promotes to object_patina
	code, packDoc, packRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":         "pack_moving_carton",
		"origin_town_cn": "雾港旧屋",
		"items": []any{
			map[string]any{"label_cn": "贝壳风铃", "keepsake_note_cn": "去年夏天在栈桥边捡的"},
			map[string]any{"label_cn": "黄铜镇纸", "keepsake_note_cn": "压信纸最稳当"},
		},
	})
	if code != http.StatusOK || packDoc["ok"] != true {
		t.Fatalf("pack_moving_carton failed: %d %s", code, packRaw)
	}
	packRcpt, _ := packDoc["action_receipt"].(map[string]any)
	cartonObj, _ := packRcpt["carton"].(map[string]any)
	cartonID, _ := cartonObj["carton_id"].(string)
	cartonItems, _ := cartonObj["items"].([]any)
	if cartonID == "" || len(cartonItems) != 2 {
		t.Fatalf("unexpected packed carton: %+v", cartonObj)
	}
	item1ID, _ := cartonItems[0].(map[string]any)["item_id"].(string)
	item2ID, _ := cartonItems[1].(map[string]any)["item_id"].(string)

	code, unp1Doc, unp1Raw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":         "unpack_carton_item",
		"carton_id":      cartonID,
		"item_id":        item1ID,
		"target_zone":    "window_sill",
		"settle_note_cn": "挂在东窗边迎风",
	})
	if code != http.StatusOK || unp1Doc["ok"] != true {
		t.Fatalf("unpack item 1 failed: %d %s", code, unp1Raw)
	}
	unp1Rcpt, _ := unp1Doc["action_receipt"].(map[string]any)
	if unp1Rcpt["carton_status"] != "UNPACKING" {
		t.Fatalf("after 1/2 unpack expected UNPACKING, got %+v", unp1Rcpt)
	}

	code, unp2Doc, unp2Raw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":         "unpack_carton_item",
		"carton_id":      cartonID,
		"item_id":        item2ID,
		"target_zone":    "desk",
		"settle_note_cn": "放在书桌右上角压明信片",
	})
	if code != http.StatusOK || unp2Doc["ok"] != true {
		t.Fatalf("unpack item 2 failed: %d %s", code, unp2Raw)
	}
	unp2Rcpt, _ := unp2Doc["action_receipt"].(map[string]any)
	if unp2Rcpt["carton_status"] != "ALL_SETTLED" {
		t.Fatalf("after 2/2 unpack expected ALL_SETTLED, got %+v", unp2Rcpt)
	}
	if !strings.Contains(unp2Raw, "贝壳风铃") || !strings.Contains(unp2Raw, "黄铜镇纸") {
		t.Fatalf("unpacked items should appear in object_patina: %s", unp2Raw)
	}

	// 7. Ch.112 Full real PNG postcard mint -> decode PNG in Go -> import roundtrip + reject corrupt PNG
	code, mintDoc, mintRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":          "mint_parallel_postcard",
		"greeting_cn":     "跨电脑寄一张秋夜暖灯明信片给你",
		"sender_label_cn": "窗边旧友",
		"town_name_cn":    "海坡小镇",
	})
	if code != http.StatusOK || mintDoc["ok"] != true {
		t.Fatalf("mint_parallel_postcard failed: %d %s", code, mintRaw)
	}
	mintRcpt, _ := mintDoc["action_receipt"].(map[string]any)
	pngB64, _ := mintRcpt["postcard_png_base64"].(string)
	if pngB64 == "" {
		t.Fatalf("mint_parallel_postcard missing postcard_png_base64: %+v", mintRcpt)
	}
	pngBytes, err := base64.StdEncoding.DecodeString(pngB64)
	if err != nil {
		t.Fatalf("base64 decode minted PNG failed: %v", err)
	}
	if !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("minted bytes lack PNG signature")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || cfg.Width != 160 || cfg.Height != 104 {
		t.Fatalf("minted PNG decode failed or unexpected dims: cfg=%+v err=%v", cfg, err)
	}
	// Privacy check: minted PNG must contain zero local filesystem paths or CSRF tokens
	for _, secret := range []string{tmpDir, "live-py-hc-csrf", "csrf-live-hc", "nyairo-rc1-body-backend"} {
		if bytes.Contains(pngBytes, []byte(secret)) {
			t.Fatalf("minted PNG leaked local path or token %q", secret)
		}
	}

	// Import that exact minted PNG back through Go gateway -> Python extract_postcard_png_chunk
	code, impDoc, impRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":              "import_parallel_postcard",
		"png_base64":          "data:image/png;base64," + pngB64,
		"from_friend_note_cn": "钉在书桌旁的软木板上",
	})
	if code != http.StatusOK || impDoc["ok"] != true {
		t.Fatalf("import_parallel_postcard failed: %d %s", code, impRaw)
	}

	// Verify GET reflects the imported postcard pinned on parallel_postcards.received
	code, finalDoc, finalRaw := getJSON(v05HomeCraftRoute)
	if code != http.StatusOK || finalDoc["ok"] != true {
		t.Fatalf("final GET home-craft failed: %d %s", code, finalRaw)
	}
	ppWall, _ := finalDoc["parallel_postcards"].(map[string]any)
	recvList, _ := ppWall["received"].([]any)
	if len(recvList) != 1 {
		t.Fatalf("expected 1 received postcard on wall, got %d: %s", len(recvList), finalRaw)
	}
	card0, _ := recvList[0].(map[string]any)
	if card0["greeting_cn"] != "跨电脑寄一张秋夜暖灯明信片给你" ||
		card0["town_name_cn"] != "海坡小镇" ||
		card0["sender_label_cn"] != "窗边旧友" ||
		card0["from_friend_note_cn"] != "钉在书桌旁的软木板上" ||
		strings.TrimSpace(v05Str(card0, "solar_term_name_cn")) == "" {
		t.Fatalf("imported postcard fields mismatch: %+v", card0)
	}

	// Corrupt/plain non-postcard PNG must be rejected cleanly with 400 INVALID_POSTCARD_PNG
	badB64 := base64.StdEncoding.EncodeToString([]byte("not-a-real-png-postcard"))
	code, badDoc, badRaw := postJSON(v05HomeCraftRoute, map[string]any{
		"action":     "import_parallel_postcard",
		"png_base64": badB64,
	})
	if code != http.StatusBadRequest || badDoc["ok"] != false || !strings.Contains(badRaw, "INVALID_POSTCARD_PNG") {
		t.Fatalf("corrupt PNG expected 400 INVALID_POSTCARD_PNG, got %d %s", code, badRaw)
	}
}
