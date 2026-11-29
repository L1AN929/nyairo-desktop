package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestV08ComposableBodyOfflineGracefulDegradation(t *testing.T) {
	// 找一个已关闭的空闲本地端口模拟上游完全离线
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, closedPort)
	const route = "/api/v08/composable-body"

	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
	if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true || docG["supported"] != false {
		t.Fatalf("offline GET expected 200 ok:false unavailable:true, got %d %s", codeG, rawG)
	}
	if rsn, _ := docG["reason"].(string); !strings.Contains(rsn, "暂未连接") {
		t.Fatalf("offline GET expected friendly Chinese reason, got %s", rawG)
	}

	codeP, rawP, docP := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route,
		`{"action":"offer_ordinary_care","care_kind":"warm_pad","note_cn":"先暖一暖"}`)
	if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true || docP["supported"] != false {
		t.Fatalf("offline POST expected 200 unavailable:true, got %d %s", codeP, rawP)
	}

	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		codeM, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, method, route, "")
		if codeM != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, codeM)
		}
	}
}

func TestV08ComposableBodyGetStripsPackSecrets(t *testing.T) {
	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/phone/v08/composable-body" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":     true,
			"status": "ready",
			"data": map[string]any{
				"schema":           "v08.composable_body.v1",
				"shared_care_hint": "今天腰有点酸，坐久了想垫一下",
				"recent_partner_care": []any{
					map[string]any{
						"care_id": "care_pub_1", "care_kind": "warm_pad", "note_cn": "先暖一暖",
						"actor_side": "partner", "visibility": "shared",
					},
					map[string]any{
						"care_id": "care_subject", "care_kind": "quiet_space",
						"note_cn": "LEAK_SUBJECT_CARE", "actor_side": "subject",
					},
					map[string]any{
						"care_id": "care_priv", "care_kind": "warm_drink",
						"note_cn": "LEAK_PRIVATE_CARE", "visibility": "private",
					},
					map[string]any{
						"care_id": "care_pub_2", "care_kind": "warm_drink", "note_cn": "泡了杯热的",
						"private_note": "LEAK_CARE_PRIVATE_NOTE", "hidden_count": 3,
					},
				},
				"day_directions": []any{
					map[string]any{
						"direction_id": "dir_pub", "label_cn": "把书架第二层整理好",
						"status": "in_progress", "visibility": "shared",
					},
					map[string]any{
						"direction_id": "dir_priv", "label_cn": "LEAK_DIRECTION_PRIVATE",
						"status": "completed", "visibility": "private",
					},
					map[string]any{
						"direction_id": "dir_raw", "label_cn": "随手练一段琴",
						"status": "weird_raw_status", "visibility": "shared",
					},
				},
				"packs": map[string]any{
					"menstrual_cycle":      map[string]any{"cycle_length_days": 28, "day_in_cycle": 12},
					"probability_permille": 420,
				},
				"menstrual_cycle":       map[string]any{"active_days": []any{2, 3, 4}},
				"cycle_length_days":     28,
				"active_days":           []any{1, 2},
				"day_in_cycle":          12,
				"in_active_window":      true,
				"discomfort_profile":    "LEAK_DISCOMFORT_PROFILE",
				"pre_symptom_enabled":   true,
				"probability_permille":  420,
				"sleep_activities":      []any{"LEAK_SLEEP_ACTIVITY"},
				"pending_garment_care":  "LEAK_PENDING_GARMENT",
				"needs_supply_change":   true,
				"current_feeling_cn":    "LEAK_CURRENT_FEELING",
				"hidden_count":          9,
				"private_note":          "LEAK_TOP_PRIVATE",
				"private_text_included": true,
			},
		})
	}))
	defer mockPoisoned.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockPoisoned))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v08/composable-body", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET poisoned upstream failed: %d %s", code, raw)
	}

	for _, leak := range []string{
		"LEAK_", "packs", "menstrual_cycle", "nocturnal_emission", "cycle_length_days",
		"active_days", "day_in_cycle", "in_active_window", "discomfort_profile",
		"pre_symptom_enabled", "probability_permille", "sleep_activities",
		"pending_garment_care", "needs_supply_change", "current_feeling_cn",
		"hidden_count", "private_note", "private_text_included\":true", "weird_raw_status",
	} {
		if strings.Contains(raw, leak) {
			t.Fatalf("v08 composable-body leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{
		"今天腰有点酸，坐久了想垫一下", "先暖一暖", "泡了杯热的",
		"把书架第二层整理好", "随手练一段琴", "in_progress",
	} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("v08 composable-body lost shared item %q: %s", keep, raw)
		}
	}

	data, _ := doc["data"].(map[string]any)
	if data == nil {
		t.Fatalf("missing data object: %s", raw)
	}
	if data["view"] != "partner_default" {
		t.Fatalf("expected forced partner_default view, got %+v", data["view"])
	}
	if data["private_text_included"] != false {
		t.Fatalf("expected forced private_text_included=false, got %+v", data["private_text_included"])
	}
	if data["shared_care_hint"] != "今天腰有点酸，坐久了想垫一下" {
		t.Fatalf("shared_care_hint should be kept as trimmed string, got %+v", data["shared_care_hint"])
	}

	care, ok := data["recent_partner_care"].([]any)
	if !ok || len(care) != 2 {
		t.Fatalf("expected 2 partner-offered care entries, got %+v", data["recent_partner_care"])
	}
	for _, item := range care {
		m, _ := item.(map[string]any)
		if len(m) == 0 {
			t.Fatalf("care entry must not be empty: %+v", item)
		}
		for k := range m {
			switch k {
			case "care_id", "care_kind", "note_cn", "created_at", "offered_at":
			default:
				t.Fatalf("care entry leaked unexpected field %q: %+v", k, m)
			}
		}
	}

	dirs, ok := data["day_directions"].([]any)
	if !ok || len(dirs) != 2 {
		t.Fatalf("expected 2 shared day directions, got %+v", data["day_directions"])
	}
	if m, _ := dirs[0].(map[string]any); m["status"] != "in_progress" || m["label_cn"] != "把书架第二层整理好" {
		t.Fatalf("unexpected first day direction: %+v", dirs[0])
	}
	if m, _ := dirs[1].(map[string]any); m["status"] != nil {
		t.Fatalf("unknown status must be dropped, got %+v", dirs[1])
	}
}

func TestV08ComposableBodyPostRejectsAndForwardsCleanPayload(t *testing.T) {
	type capturedCall struct {
		path    string
		payload map[string]any
	}
	var (
		mu              sync.Mutex
		calls           []capturedCall
		sawSecretHeader bool
		sawBadCSRF      bool
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, hk := range []string{"X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if r.Header.Get(hk) != "" {
				mu.Lock()
				sawSecretHeader = true
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-unit-token-1"}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") == "" || r.Header.Get("Origin") == "" {
				mu.Lock()
				sawBadCSRF = true
				mu.Unlock()
			}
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
	const route = "/api/v08/composable-body"

	// 1) 畸形 JSON / 缺失 action 一律 400
	for _, bad := range []string{"", "null", "[1,2]", "{bad", `{"a":1}{"b":2}`, `{}`, `{"action":""}`, `{"action":123}`} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("malformed %q expected 400 ok:false, got %d %s", bad, code, raw)
		}
	}

	// 2) 主体独占动作一律 403，且绝不转发上游
	for act := range v08ComposableBodySubjectOnlyActions {
		body := `{"action":"` + act + `"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject-only action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, code, raw)
		}
	}
	codeForbidden, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, `{"action":"unknown_partner_thing"}`)
	if codeForbidden != http.StatusForbidden {
		t.Fatalf("unknown action expected 403, got %d", codeForbidden)
	}

	// 3) 夹带主体身份 / 凭据 / 关系分数字段一律 400，且绝不转发上游
	for _, banned := range v08ComposableBodyForbiddenFields {
		body := `{"action":"offer_ordinary_care","care_kind":"warm_pad","` + banned + `":"forged"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "INVALID_FIELDS" {
			t.Fatalf("forbidden field %q expected 400 INVALID_FIELDS, got %d %s", banned, code, raw)
		}
	}

	// 4) care_kind 不在白名单 / 缺失 / 类型错误 / 附言超长一律 400
	for _, body := range []string{
		`{"action":"offer_ordinary_care"}`,
		`{"action":"offer_ordinary_care","care_kind":"hot_stone"}`,
		`{"action":"offer_ordinary_care","care_kind":123}`,
		`{"action":"offer_ordinary_care","care_kind":"warm_pad","note_cn":123}`,
		`{"action":"offer_ordinary_care","care_kind":"warm_pad","note_cn":"` + strings.Repeat("字", 101) + `"}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("invalid body %s expected 400 ok:false, got %d %s", body, code, raw)
		}
	}

	mu.Lock()
	gotBefore := len(calls)
	mu.Unlock()
	if gotBefore != 0 {
		t.Fatalf("expected 0 upstream POST calls on rejected requests, got %d", gotBefore)
	}

	// 5) 白名单动作从零重建干净请求体
	firstBody := `{"action":"offer_ordinary_care","care_kind":" warm_pad ","note_cn":"  先暖一暖  ","operation_key":"forged_key","extra_secret":"drop_me","intent_fingerprint":"fp_123"}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, firstBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("offer_ordinary_care with note expected 200 ok:true, got %d %s", code, raw)
	}

	secondBody := `{"action":"offer_ordinary_care","care_kind":"fresh_supplies","note_cn":"   ","operation_key":"forged"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, secondBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("offer_ordinary_care without note expected 200 ok:true, got %d %s", code, raw)
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	secretHdr := sawSecretHeader
	badCSRF := sawBadCSRF
	mu.Unlock()
	if secretHdr {
		t.Fatalf("gateway MUST NOT send subject capability/actor/auth headers")
	}
	if badCSRF {
		t.Fatalf("gateway MUST send Partner X-CSRF-Token and Origin headers")
	}
	if len(gotCalls) != 2 {
		t.Fatalf("expected 2 upstream POST calls, got %d", len(gotCalls))
	}
	for _, c := range gotCalls {
		if c.path != "/api/phone/v08/composable-body" {
			t.Fatalf("unexpected upstream path %q", c.path)
		}
	}

	c0 := gotCalls[0].payload
	if c0["action"] != "offer_ordinary_care" || c0["care_kind"] != "warm_pad" || c0["note_cn"] != "先暖一暖" {
		t.Fatalf("unexpected clean care payload: %+v", c0)
	}
	opKey, _ := c0["operation_key"].(string)
	if !strings.HasPrefix(opKey, "desk-body-") || opKey == "forged_key" {
		t.Fatalf("unexpected operation_key %q", opKey)
	}
	if len(c0) != 4 {
		t.Fatalf("expected exactly 4 clean fields with note, got %+v", c0)
	}
	for _, banned := range append(append([]string{}, v08ComposableBodyForbiddenFields...), "extra_secret", "intent_fingerprint") {
		if _, leaked := c0[banned]; leaked {
			t.Fatalf("clean payload leaked forbidden field %q: %+v", banned, c0)
		}
	}

	c1 := gotCalls[1].payload
	if c1["action"] != "offer_ordinary_care" || c1["care_kind"] != "fresh_supplies" {
		t.Fatalf("unexpected clean care payload: %+v", c1)
	}
	if _, leaked := c1["note_cn"]; leaked {
		t.Fatalf("blank note must not be forwarded: %+v", c1)
	}
	if len(c1) != 3 {
		t.Fatalf("expected exactly 3 clean fields without note, got %+v", c1)
	}
}

func TestV08ComposableBodyWebWiringPronounNeutral(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"homeOrdinaryBodyCareBox",
		"v08OrdinaryBodyCareHint",
		"v08BodyCareNote",
		"v08RecentPartnerCareList",
		"v08DayDirectionsBlock",
		"v08DayDirectionsList",
		"data-v08-body-care",
		"data-spot-chat",
		"loadV08ComposableBody",
		"/api/v08/composable-body",
		"offer_ordinary_care",
		"递温水袋",
		"泡杯温热饮",
		"备好替换日用品",
		"留段安静时间",
		"今日粗略方向（没做完也不算失约）",
		"先有个想法",
		"正在做",
		"先停在这里",
		"已完成",
		"自然淡掉了",
		"就这件聊聊",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected v0.8 composable-body marker %q in web/index.html", marker)
		}
	}

	// 新增的日常身体照应 / 今日粗略方向区块保持称呼中性、零英文代码外露。
	start := strings.Index(html, `id="v08DayDirectionsBlock"`)
	if start < 0 {
		t.Fatalf("missing #v08DayDirectionsBlock")
	}
	end := strings.Index(html[start:], `id="homeV02DeepStrip"`)
	if end <= 0 {
		t.Fatalf("missing end anchor #homeV02DeepStrip after day-directions block")
	}
	region := html[start : start+end]
	for _, banned := range []string{"她", "千代", "warm_pad", "warm_drink", "fresh_supplies", "quiet_space", "private_", "shared_care_hint", "day_directions"} {
		if strings.Contains(region, banned) {
			t.Fatalf("composable-body markup must stay clean, found %q", banned)
		}
	}

	// 新增脚本同样不硬编码称呼，且「就这件聊聊」只填输入框、绝不自动发送。
	jsStart := strings.Index(html, "const V08_BODY_CARE_KIND_CN")
	if jsStart < 0 {
		t.Fatalf("missing composable-body script section")
	}
	jsEnd := strings.Index(html[jsStart:], "async function loadV07V02Deep")
	if jsEnd <= 0 {
		t.Fatalf("missing end anchor loadV07V02Deep after composable-body script")
	}
	jsRegion := html[jsStart : jsStart+jsEnd]
	for _, banned := range []string{"她", "千代"} {
		if strings.Contains(jsRegion, banned) {
			t.Fatalf("composable-body script must stay pronoun-neutral, found hardcoded %q", banned)
		}
	}
	for _, want := range []string{
		"navGo('talk', 'nav')",
		"autoGrowComposer()",
		"inp.focus()",
	} {
		if !strings.Contains(jsRegion, want) {
			t.Fatalf("spot-chat handler missing %q", want)
		}
	}
	if strings.Contains(jsRegion, "send(text") || strings.Contains(jsRegion, "send(inp.value") {
		t.Fatalf("spot-chat handler MUST NOT auto-send messages")
	}

	if !strings.Contains(html, "loadV08ComposableBody(!!force)") {
		t.Fatalf("expected loadV08ComposableBody hooked into the refresh path")
	}
}
