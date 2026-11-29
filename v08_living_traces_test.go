package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func v08TestPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	_, pStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	port, err := strconv.Atoi(pStr)
	if err != nil {
		t.Fatalf("Atoi port: %v", err)
	}
	return port
}

func TestV08LivingTracesOfflineAndUpstream404GracefulDegradation(t *testing.T) {
	// 找一个已关闭的空闲本地端口模拟上游完全离线
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)

	validLeave := `{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"擦亮窗角","state_sticker_cn":"玻璃角刚擦亮"}`
	validClear := `{"action":"clear_partner_trace","trace_id":"tr_01"}`

	codeG, rawG, docG := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, "/api/v08/living-traces", "")
	if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true || docG["supported"] != false {
		t.Fatalf("offline GET expected 200 ok:false unavailable:true, got %d %s", codeG, rawG)
	}
	if rsn, _ := docG["reason"].(string); strings.TrimSpace(rsn) == "" {
		t.Fatalf("offline GET expected non-empty Chinese reason, got %s", rawG)
	}

	for _, body := range []string{validLeave, validClear} {
		codeP, rawP, docP := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodPost, "/api/v08/living-traces", body)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true {
			t.Fatalf("offline POST %s expected 200 unavailable:true, got %d %s", body, codeP, rawP)
		}
	}

	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		codeM, _, _ := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, method, "/api/v08/living-traces", "")
		if codeM != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, codeM)
		}
	}

	// 上游在线但路由级 404 时同样优雅降级为 200 unavailable:true
	mock404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v08-404-csrf"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"error":"NOT_FOUND"}`))
	}))
	defer mock404.Close()

	d404, base404, sess404, client404 := startAuthedTestDesktop(t, v08TestPort(t, mock404))
	codeG, rawG, docG = doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodGet, "/api/v08/living-traces", "")
	if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true {
		t.Fatalf("404 GET expected 200 unavailable:true, got %d %s", codeG, rawG)
	}
	for _, body := range []string{validLeave, validClear} {
		codeP, rawP, docP := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodPost, "/api/v08/living-traces", body)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true {
			t.Fatalf("404 POST %s expected 200 unavailable:true, got %d %s", body, codeP, rawP)
		}
	}
}

func TestV08LivingTracesMalformedWhitelistAndStrictFields(t *testing.T) {
	var mu sync.Mutex
	upstreamPostCount := 0

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v08-reject-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			mu.Lock()
			upstreamPostCount++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/living-traces"

	// 1) 畸形 JSON、空包、null、数组、尾随垃圾与缺失 action 一律 400
	for _, bad := range []string{"", "null", "[1,2]", "{bad", `{"a":1}{"b":2}`, `{}`, `{"action":""}`, `{"action":123}`} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "BAD_JSON" && doc["reason"] != "MISSING_ACTION" {
			t.Fatalf("malformed %q expected 400 ok:false, got %d %s", bad, code, raw)
		}
	}

	// 2) 伴侣白名单以外的动作（主体动作 / 套路动作）一律 403 FORBIDDEN_PARTNER_ACTION
	forbiddenActions := []string{
		"execute_universal_verb",
		"apply_living_trace",
		"clear_living_trace",
		"save_personal_routine",
		"run_personal_routine",
		"retire_personal_routine",
		"inscribe_object",
		"toggle_adjust_object",
	}
	for _, act := range forbiddenActions {
		body := `{"action":"` + act + `","object_id":"home_desk","verb":"INSCRIBE"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, code, raw)
		}
	}

	// 3) 偷塞主体身份 / 可见性字段一律 400 INVALID_FIELDS
	for _, banned := range []string{"author_side", "visibility", "uid", "by", "actor", "subject", "capability"} {
		body := `{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"擦亮窗角","state_sticker_cn":"玻璃角刚擦亮","` + banned + `":"partner"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "INVALID_FIELDS" {
			t.Fatalf("forbidden field %q expected 400 INVALID_FIELDS, got %d %s", banned, code, raw)
		}
	}

	// 4) 淡去方式与 TTL 严格校验
	for _, body := range []string{
		`{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"擦亮窗角","state_sticker_cn":"玻璃角刚擦亮","fade_mode":"forever"}`,
		`{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"擦亮窗角","state_sticker_cn":"玻璃角刚擦亮","fade_mode":123}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["reason"] != "INVALID_FADE_MODE" {
			t.Fatalf("bad fade_mode expected 400 INVALID_FADE_MODE, got %d %s", code, raw)
		}
	}
	for _, ttl := range []string{"0", "1441", "true", `"abc"`, "5.5"} {
		body := `{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"擦亮窗角","state_sticker_cn":"玻璃角刚擦亮","fade_mode":"timed","ttl_minutes":` + ttl + `}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["reason"] != "INVALID_TTL" {
			t.Fatalf("ttl %s expected 400 INVALID_TTL, got %d %s", ttl, code, raw)
		}
	}

	// 5) 缺必填项与超长字段一律 400
	overLongObject := strings.Repeat("o", 81)
	overLongGesture := strings.Repeat("擦", 49)
	overLongTraceID := strings.Repeat("t", 97)
	for _, body := range []string{
		`{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"擦亮窗角"}`,
		`{"action":"leave_partner_trace","object_id":"","gesture_cn":"擦亮窗角","state_sticker_cn":"玻璃角刚擦亮"}`,
		`{"action":"leave_partner_trace","object_id":"` + overLongObject + `","gesture_cn":"擦亮窗角","state_sticker_cn":"玻璃角刚擦亮"}`,
		`{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"` + overLongGesture + `","state_sticker_cn":"玻璃角刚擦亮"}`,
		`{"action":"clear_partner_trace","trace_id":"   "}`,
		`{"action":"clear_partner_trace","trace_id":"` + overLongTraceID + `"}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("invalid field body expected 400 ok:false, got %d %s", code, raw)
		}
	}

	mu.Lock()
	gotUpstream := upstreamPostCount
	mu.Unlock()
	if gotUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls on 400/403 rejections, got %d", gotUpstream)
	}
}

func TestV08LivingTracesPoisonedUpstreamZeroPrivacyLeak(t *testing.T) {
	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/phone/v08/living-traces" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"data": map[string]any{
				"active_traces": []any{
					map[string]any{
						"trace_id": "tr_pub_1", "object_id": "home_desk", "object_label_cn": "书桌",
						"author_side": "partner", "gesture_cn": "擦亮窗角", "state_sticker_cn": "玻璃角刚擦亮",
						"fade_mode": "timed", "ttl_minutes": 45, "remaining_minutes": 40,
						"created_at": "2026-11-16T10:00:00+08:00", "expires_at": "2026-11-16T10:45:00+08:00",
						"visibility": "shared",
					},
					map[string]any{
						"trace_id": "tr_priv_1", "object_id": "home_desk", "object_label_cn": "书桌",
						"author_side": "subject", "gesture_cn": "LEAK_PRIVATE_TRACE_GESTURE",
						"state_sticker_cn": "LEAK_PRIVATE_TRACE_STICKER", "visibility": "private",
					},
					map[string]any{
						"trace_id": "tr_priv_2", "object_id": "home_window", "object_label_cn": "窗玻璃",
						"author_side": "subject", "gesture_cn": "LEAK_SUBJECT_ONLY_GESTURE",
						"state_sticker_cn": "LEAK_SUBJECT_ONLY_STICKER", "visibility": "subject_only",
					},
					map[string]any{
						"trace_id": "tr_priv_3", "object_id": "home_window", "object_label_cn": "窗玻璃",
						"author_side": "subject", "gesture_cn": "LEAK_UNSHARED_GESTURE",
						"state_sticker_cn": "LEAK_UNSHARED_STICKER", "shared": false,
					},
				},
				"reachable_objects": []any{
					map[string]any{"object_id": "home_desk", "label_cn": "书桌", "location_hint": "窗边", "source": "home", "is_outdoor": false, "traits": []any{"movable", "inscribable"}},
					map[string]any{"object_id": "home_window", "label_cn": "窗玻璃", "location_hint": "南窗", "source": "home", "is_outdoor": false, "traits": []any{"switchable", "thermal_or_damp"}},
				},
				"universal_verbs": []any{
					map[string]any{"verb": "INSCRIBE", "label_cn": "留一句字", "detail_cn": "在能写字的物件上留字", "requires_any": []any{"inscribable"}},
				},
				"routines": []any{
					map[string]any{
						"routine_id": "rt_pub_1", "title_cn": "下雨前把窗关小", "when_cue": "rainy",
						"status": "active", "steps": []any{
							map[string]any{"kind": "verb", "object_id": "home_window", "verb": "TOGGLE_ADJUST"},
						},
						"times_used": 2, "visibility": "shared",
					},
					map[string]any{
						"routine_id": "rt_priv_1", "title_cn": "LEAK_PRIVATE_ROUTINE_TITLE", "when_cue": "evening",
						"status": "active", "visibility": "private",
					},
					map[string]any{
						"routine_id": "rt_priv_2", "title_cn": "LEAK_UNSHARED_ROUTINE_TITLE", "when_cue": "morning",
						"status": "active", "shared_with_partner": false,
					},
				},
				"inscriptions_by_object": map[string]any{
					"home_desk": []any{
						map[string]any{"inscription_id": "ins_pub", "note_text": "明天记得买茶叶", "author_side": "partner", "visibility": "shared"},
						map[string]any{"inscription_id": "ins_priv", "note_text": "LEAK_PRIVATE_INSCRIPTION", "author_side": "subject", "visibility": "private"},
					},
					"home_window": []any{
						map[string]any{"inscription_id": "ins_priv_only", "note_text": "LEAK_ONLY_PRIVATE_INSCRIPTION", "author_side": "subject", "visibility": "private"},
					},
				},
				"object_placements": map[string]any{
					"home_desk": map[string]any{"target_spot": "窗边", "at": "2026-11-16T09:00:00+08:00", "by": "partner"},
				},
				"object_settings": map[string]any{
					"home_window": map[string]any{"setting_value": "open", "at": "2026-11-16T09:00:00+08:00", "by": "subject"},
				},
				"combinations": []any{
					map[string]any{"object_id": "home_desk", "with_object_id": "home_window", "summary_cn": "书桌挨着窗"},
					map[string]any{"object_id": "home_desk", "summary_cn": "LEAK_PRIVATE_COMBINATION", "visibility": "private"},
				},
				"hidden_count":  9,
				"private_count": 4,
			},
		})
	}))
	defer mockPoisoned.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockPoisoned))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v08/living-traces", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET poisoned upstream failed: %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_", "hidden_count", "private_count", "unshared_count"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("v08 living-traces leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{"擦亮窗角", "玻璃角刚擦亮", "下雨前把窗关小", "明天记得买茶叶", "书桌", "窗玻璃"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("v08 living-traces lost public item %q: %s", keep, raw)
		}
	}

	data, _ := doc["data"].(map[string]any)
	if traces, ok := data["active_traces"].([]any); !ok || len(traces) != 1 {
		t.Fatalf("expected exactly 1 public active trace, got %+v", data["active_traces"])
	}
	if routines, ok := data["routines"].([]any); !ok || len(routines) != 1 {
		t.Fatalf("expected exactly 1 public routine, got %+v", data["routines"])
	}
	ins, _ := data["inscriptions_by_object"].(map[string]any)
	if len(ins) != 1 {
		t.Fatalf("expected only home_desk inscription bucket, got %+v", ins)
	}
	if deskRows, ok := ins["home_desk"].([]any); !ok || len(deskRows) != 1 {
		t.Fatalf("expected only 1 public inscription on home_desk, got %+v", ins["home_desk"])
	}
	if combos, ok := data["combinations"].([]any); !ok || len(combos) != 1 {
		t.Fatalf("expected exactly 1 public combination, got %+v", data["combinations"])
	}
}

func TestV08LivingTracesPositiveProxyCleanPayloadAndNamedRefusals(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v08-pos-csrf"}`))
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
			if m["action"] == "clear_partner_trace" && m["trace_id"] == "tr_subject_owned" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"ok":false,"reason":"只能撤回自己留在物件上的贴纸","reason_code":"AUTHOR_MISMATCH"}`))
				return
			}
			if m["action"] == "clear_partner_trace" && m["trace_id"] == "tr_missing" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"ok":false,"reason":"这张贴纸已经散去了","reason_code":"TRACE_NOT_FOUND"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied_action":"` + m["action"].(string) + `"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/living-traces"

	leaveBody := `{"action":"leave_partner_trace","object_id":"home_desk","gesture_cn":"  拿袖口擦出一块窗角  ","state_sticker_cn":"玻璃角刚擦亮","fade_mode":"timed","ttl_minutes":45,"operation_key":"forged_key","extra_secret":"drop_me"}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, leaveBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("leave_partner_trace expected 200 ok:true, got %d %s", code, raw)
	}

	untilTouchedBody := `{"action":"leave_partner_trace","object_id":"home_window","gesture_cn":"把盆栽转个面","state_sticker_cn":"叶子朝光那边转了转","fade_mode":"until_touched","ttl_minutes":30}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, untilTouchedBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("until_touched leave expected 200 ok:true, got %d %s", code, raw)
	}

	clearBody := `{"action":"clear_partner_trace","trace_id":"tr_own_01","uid":"forged"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, clearBody)
	if code != http.StatusBadRequest {
		t.Fatalf("clear with uid expected 400, got %d %s", code, raw)
	}

	clearOK := `{"action":"clear_partner_trace","trace_id":"tr_own_02","operation_key":"forged"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, clearOK)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("clear_partner_trace expected 200 ok:true, got %d %s", code, raw)
	}

	// 误清主体贴纸：409 AUTHOR_MISMATCH 必须如实透传，不假成功
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, `{"action":"clear_partner_trace","trace_id":"tr_subject_owned"}`)
	if code != http.StatusOK || doc["ok"] != false || doc["reason_code"] != "AUTHOR_MISMATCH" {
		t.Fatalf("AUTHOR_MISMATCH expected 200 ok:false reason_code passthrough, got %d %s", code, raw)
	}
	if rsn, _ := doc["reason"].(string); !strings.Contains(rsn, "自己") {
		t.Fatalf("expected friendly Chinese AUTHOR_MISMATCH reason, got %s", raw)
	}

	// 业务级 404 TRACE_NOT_FOUND 同样不吞
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, `{"action":"clear_partner_trace","trace_id":"tr_missing"}`)
	if code != http.StatusOK || doc["ok"] != false || doc["reason_code"] != "TRACE_NOT_FOUND" || doc["unavailable"] == true {
		t.Fatalf("TRACE_NOT_FOUND expected honest ok:false passthrough, got %d %s", code, raw)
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
	if len(gotCalls) != 5 {
		t.Fatalf("expected 5 upstream POST calls, got %d", len(gotCalls))
	}
	for _, c := range gotCalls {
		if c.path != "/api/phone/v08/living-traces" {
			t.Fatalf("unexpected upstream path %q", c.path)
		}
	}

	c0 := gotCalls[0].payload
	if c0["action"] != "leave_partner_trace" || c0["object_id"] != "home_desk" ||
		c0["gesture_cn"] != "拿袖口擦出一块窗角" || c0["state_sticker_cn"] != "玻璃角刚擦亮" ||
		c0["fade_mode"] != "timed" || c0["ttl_minutes"] != float64(45) {
		t.Fatalf("unexpected clean leave payload: %+v", c0)
	}
	opKey, _ := c0["operation_key"].(string)
	if !strings.HasPrefix(opKey, "desk-v08lt-") || opKey == "forged_key" {
		t.Fatalf("unexpected operation_key %q", opKey)
	}
	for _, banned := range []string{"extra_secret", "uid", "visibility", "author_side", "by", "actor", "subject", "capability"} {
		if _, leaked := c0[banned]; leaked {
			t.Fatalf("leave payload leaked forbidden field %q: %+v", banned, c0)
		}
	}
	if len(c0) != 7 {
		t.Fatalf("expected exactly 7 clean leave fields, got %+v", c0)
	}

	c1 := gotCalls[1].payload
	if c1["fade_mode"] != "until_touched" {
		t.Fatalf("expected until_touched fade_mode, got %+v", c1)
	}
	if _, hasTTL := c1["ttl_minutes"]; hasTTL {
		t.Fatalf("until_touched should not forward ttl_minutes, got %+v", c1)
	}

	c2 := gotCalls[2].payload
	if c2["action"] != "clear_partner_trace" || c2["trace_id"] != "tr_own_02" {
		t.Fatalf("unexpected clear payload: %+v", c2)
	}
	opKey2, _ := c2["operation_key"].(string)
	if !strings.HasPrefix(opKey2, "desk-v08lt-") || opKey2 == "forged" {
		t.Fatalf("unexpected clear operation_key %q", opKey2)
	}
	if len(c2) != 3 {
		t.Fatalf("expected exactly 3 clean clear fields, got %+v", c2)
	}
}

func TestV08LivingTracesWebHTMLWiringPronounNeutral(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"homeLivingTracesStrip",
		"homeLivingTracesDrawer",
		"tileV08OpenObjects",
		"tileV08LivingTraces",
		"tileV08HabitRoutines",
		"btnCloseLivingTracesDrawer",
		"v08TraceObjectSelect",
		"v08TraceGestureInp",
		"v08TraceStickerInp",
		"v08TraceFadeSelect",
		"btnV08LeavePartnerTrace",
		"v08ActiveTracesList",
		"v08ReachableObjectsList",
		"v08RoutinesList",
		"loadV08LivingTraces",
		"/api/v08/living-traces",
		"leave_partner_trace",
		"clear_partner_trace",
		"data-v08-clear-trace",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected v0.8 marker %q in web/index.html", marker)
		}
	}

	start := strings.Index(html, `id="homeLivingTracesStrip"`)
	if start < 0 {
		t.Fatalf("missing #homeLivingTracesStrip")
	}
	end := strings.Index(html[start:], `id="herDayStoryWrap"`)
	if end <= 0 {
		t.Fatalf("missing end anchor #herDayStoryWrap after living traces strip")
	}
	region := html[start : start+end]
	for _, banned := range []string{"她", "千代"} {
		if strings.Contains(region, banned) {
			t.Fatalf("living traces region must stay pronoun-neutral, found hardcoded %q", banned)
		}
	}
	for _, code := range []string{"thermal_or_damp", "INSERT_EXTRACT", "TOGGLE_ADJUST", "subject_only"} {
		if strings.Contains(region, code) {
			t.Fatalf("living traces markup must not expose raw English code %q", code)
		}
	}
	for _, cue := range []string{"下雨时", "晚上", "早上", "天凉时", "专心时", "随时"} {
		if !strings.Contains(html, cue) {
			t.Fatalf("expected plain Chinese cue label %q in v0.8 JS", cue)
		}
	}
	if !strings.Contains(region, "data-pron-tpl=") || !strings.Contains(region, "{p}") {
		t.Fatalf("expected pronoun-neutral data-pron-tpl templates in living traces region")
	}
}
