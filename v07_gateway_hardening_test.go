package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

func startAuthedTestDesktop(t *testing.T, dayPort int) (*Desktop, string, *http.Cookie, *http.Client) {
	t.Helper()
	tmpAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpAppData)

	cfg := defaultConfig()
	cfg.Distro = "NyairoUnitNonExistentDistro"
	cfg.DayPort = dayPort

	sup := NewSupervisor(cfg, t.TempDir())
	d := NewDesktop(cfg, sup)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	t.Cleanup(func() {
		if d.srv != nil {
			_ = d.srv.Close()
		}
	})

	noRedirect := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	respBoot, err := noRedirect.Get(d.BootURL())
	if err != nil {
		t.Fatalf("boot GET failed: %v", err)
	}
	respBoot.Body.Close()
	var sessCookie *http.Cookie
	for _, ck := range respBoot.Cookies() {
		if ck.Name == "nyairo_session" {
			sessCookie = ck
		}
	}
	if sessCookie == nil {
		t.Fatalf("missing nyairo_session cookie")
	}
	return d, "http://" + addr, sessCookie, &http.Client{Timeout: 10 * time.Second}
}

func doAuthedDesktopReq(t *testing.T, client *http.Client, baseURL string, sess *http.Cookie, csrf, method, path, body string) (int, string, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, baseURL+path, rdr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.AddCookie(sess)
	req.Header.Set("Origin", baseURL)
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-Nyairo-CSRF", csrf)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s err: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	return resp.StatusCode, string(raw), doc
}

func TestScrubPartnerSubjectPrivacyDeepAndCharacterPack(t *testing.T) {
	poisoned := map[string]any{
		"title":                   "公开书桌卡片",
		"private_text_included":   false,
		"private_diary_isolated":  true,
		"private_space":           map[string]any{"locked": true, "private_note": "SECRET_NOTE_1"},
		"solo_and_memory":         map[string]any{"shared_count": 2, "solo_secret": "SECRET_SOLO_1"},
		"solo_partition_redacted": true,
		"solo_talk":               map[string]any{"topic": "散步", "internal_monologue": "SECRET_MONO_1"},
		"private_diary":           "LEAK_DIARY",
		"PRIVATE_DIARY_ENTRY":     "LEAK_DIARY_ENTRY",
		"private_thought":         "LEAK_THOUGHT",
		"solo_inclination":        "LEAK_SOLO_INC",
		"solo_state":              "LEAK_SOLO_STATE",
		"solo_activity":           "LEAK_SOLO_ACT",
		"internal_note":           "LEAK_INT_NOTE",
		"internal_thought_draft":  "LEAK_INT_THOUGHT",
		"raw_seed":                "LEAK_RAW_SEED",
		"raw_subject_seed":        "LEAK_RAW_SUBJ_SEED",
		"raw_diary":               "LEAK_RAW_DIARY",
		"raw_payload":             "LEAK_RAW_PAYLOAD",
		"raw_text":                "LEAK_RAW_TEXT",
		"sexual_seed":             "LEAK_SEXUAL_SEED",
		"subject_only_trace":      "LEAK_SUBJ_ONLY",
		"secret_whisper":          "LEAK_SECRET",
		"diary_ref":               "LEAK_DIARY_REF",
		"diary_ref_id":            "LEAK_DIARY_REF_ID",
		"diary_excerpt":           "LEAK_DIARY_EXCERPT",
		"operation_key":           "LEAK_OP_KEY",
		"capability_token":        "LEAK_CAP_TOKEN",
		"items": []any{
			map[string]any{
				"label":              "公开摆件",
				"private_diary":      "LEAK_NESTED_SLICE_DIARY",
				"internal_monologue": "LEAK_NESTED_SLICE_MONO",
				"raw_seed":           "LEAK_NESTED_SLICE_SEED",
			},
		},
	}

	cleaned := scrubPartnerMapDeep(poisoned)
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		t.Fatalf("Marshal cleaned: %v", err)
	}
	s := string(encoded)

	for _, leak := range []string{
		"SECRET_NOTE_1", "SECRET_SOLO_1", "SECRET_MONO_1",
		"LEAK_DIARY", "LEAK_DIARY_ENTRY", "LEAK_THOUGHT",
		"LEAK_SOLO_INC", "LEAK_SOLO_STATE", "LEAK_SOLO_ACT",
		"LEAK_INT_NOTE", "LEAK_INT_THOUGHT", "LEAK_RAW_SEED",
		"LEAK_RAW_SUBJ_SEED", "LEAK_RAW_DIARY", "LEAK_RAW_PAYLOAD",
		"LEAK_RAW_TEXT", "LEAK_SEXUAL_SEED", "LEAK_SUBJ_ONLY",
		"LEAK_SECRET", "LEAK_DIARY_REF", "LEAK_DIARY_EXCERPT",
		"LEAK_OP_KEY", "LEAK_CAP_TOKEN", "LEAK_NESTED_SLICE",
	} {
		if strings.Contains(s, leak) {
			t.Fatalf("expected %q to be scrubbed, got JSON: %s", leak, s)
		}
	}

	for _, keep := range []string{
		"公开书桌卡片", "公开摆件", "private_text_included", "private_diary_isolated",
		"private_space", "solo_and_memory", "solo_partition_redacted", "solo_talk",
	} {
		if !strings.Contains(s, keep) {
			t.Fatalf("expected legitimate partner key/value %q preserved, got JSON: %s", keep, s)
		}
	}

	pack := scrubPartnerCharacterPack(map[string]any{
		"voice":            "warm",
		"stances":          []any{"SECRET_STANCE"},
		"orientation":      "SECRET_ORIENTATION",
		"solo_inclination": "SECRET_SOLO_INC",
		"raw_subject_seed": "SECRET_RAW_SUBJ_SEED",
		"active_pack": map[string]any{
			"display_name":     "千代",
			"stances":          []any{"SECRET_PACK_STANCE"},
			"orientation":      "SECRET_PACK_ORIENT",
			"solo_inclination": "SECRET_PACK_SOLO_INC",
			"raw_subject_seed": "SECRET_PACK_SEED",
		},
	})
	packBytes, _ := json.Marshal(pack)
	for _, banned := range []string{"SECRET_STANCE", "SECRET_ORIENTATION", "SECRET_SOLO_INC", "SECRET_RAW_SUBJ_SEED", "SECRET_PACK_"} {
		if strings.Contains(string(packBytes), banned) {
			t.Fatalf("scrubPartnerCharacterPack leaked %q: %s", banned, string(packBytes))
		}
	}
	if !strings.Contains(string(packBytes), "千代") || !strings.Contains(string(packBytes), "warm") {
		t.Fatalf("scrubPartnerCharacterPack lost public fields: %s", string(packBytes))
	}
}

func TestStanceContainmentOverflowAndBounds(t *testing.T) {
	var mu sync.Mutex
	var forwarded []map[string]any

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"sc-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			mu.Lock()
			forwarded = append(forwarded, m)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"ok":true}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()
	_, portStr, _ := net.SplitHostPort(mockDay.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, port)

	badPayloads := []struct {
		payload  string
		wantCode string
	}{
		{`{"op":"propose_copresence","declared_minutes":1e30}`, "BAD_MINUTES"},
		{`{"op":"propose_copresence","declared_minutes":999999999}`, "BAD_MINUTES"},
		{`{"op":"propose_copresence","declared_minutes":0}`, "BAD_MINUTES"},
		{`{"op":"propose_copresence","declared_minutes":-10}`, "BAD_MINUTES"},
		{`{"op":"switch_copresence_mode","declared_minutes":1441}`, "BAD_MINUTES"},
		{`{"op":"partner_bring_snack","title":"草莓大福","portions":1e30}`, "BAD_PORTIONS"},
		{`{"op":"partner_bring_snack","title":"草莓大福","portions":25}`, "BAD_PORTIONS"},
		{`{"op":"partner_bring_snack","title":"草莓大福","portions":0}`, "BAD_PORTIONS"},
		{`{"op":"take_portion","dish_id":"d1","portions":-3}`, "BAD_PORTIONS"},
		{`{"op":"propose_copresence","declared_minutes":30,"portions":1e30}`, "BAD_PORTIONS"},
	}

	for _, tc := range badPayloads {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment", tc.payload)
		if code != http.StatusBadRequest || doc["error"] != tc.wantCode || doc["ok"] != false {
			t.Fatalf("payload %s expected 400 %s, got %d %s", tc.payload, tc.wantCode, code, raw)
		}
	}

	mu.Lock()
	if len(forwarded) != 0 {
		t.Fatalf("expected 0 overflow requests forwarded upstream, got %+v", forwarded)
	}
	mu.Unlock()

	// Valid bounded values should still succeed
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment",
		`{"op":"propose_copresence","declared_minutes":45}`)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("expected valid declared_minutes=45 to pass, got %d %s", code, raw)
	}
	code2, raw2, doc2 := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment",
		`{"op":"partner_bring_snack","title":"抹茶羊羹","portions":4}`)
	if code2 != http.StatusOK || doc2["ok"] != true {
		t.Fatalf("expected valid portions=4 to pass, got %d %s", code2, raw2)
	}
}

func TestJSONNullAntiWipeAndStrictBadJSON(t *testing.T) {
	var mu sync.Mutex
	var upstreamPosts []string

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"nw-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			upstreamPosts = append(upstreamPosts, r.URL.Path+":"+string(raw))
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"ok":true}}`))
	}))
	defer mockDay.Close()
	_, portStr, _ := net.SplitHostPort(mockDay.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, port)

	// 1) workbench-curio & wardrobe-pocket must reject empty, null, {}, array, malformed, and null field without wiping upstream!
	for _, route := range []string{"/api/v07/workbench-curio", "/api/v07/wardrobe-pocket"} {
		for _, bad := range []string{"", "null", "{}", "[1,2,3]", "{bad", `{"partner_picks":null}`, `{"suggestions":null}`} {
			code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
			if code != http.StatusBadRequest || doc["error"] != "BAD_JSON" || doc["ok"] != false {
				t.Fatalf("%s with %q expected 400 BAD_JSON, got %d %s", route, bad, code, raw)
			}
		}
	}
	mu.Lock()
	if len(upstreamPosts) != 0 {
		t.Fatalf("expected zero upstream wipe calls on invalid/empty/null payloads, got %v", upstreamPosts)
	}
	mu.Unlock()

	// Explicit intentional empty array still works for user-initiated clear
	codeWC, rawWC, docWC := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/workbench-curio", `{"partner_picks":[]}`)
	if codeWC != http.StatusOK || docWC["ok"] != true {
		t.Fatalf("explicit partner_picks:[] failed: %d %s", codeWC, rawWC)
	}
	codeWP, rawWP, docWP := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/wardrobe-pocket", `{"suggestions":[]}`)
	if codeWP != http.StatusOK || docWP["ok"] != true {
		t.Fatalf("explicit suggestions:[] failed: %d %s", codeWP, rawWP)
	}

	// 2) setup/browse, setup/launch, proactive, setup, uninstall reject null/array/malformed
	for _, route := range []string{
		"/api/v07/proactive",
		"/api/v07/setup/browse",
		"/api/v07/setup/launch",
		"/api/v07/setup",
		"/api/v07/uninstall",
		"/api/v05/world-editor/open",
		"/api/v05/companion-web/open",
		"/api/v05/memory/enable",
		"/api/v05/claims/observe",
		"/api/v05/model/test",
	} {
		for _, bad := range []string{"{bad", "[1,2,3]", "null"} {
			code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
			if code != http.StatusBadRequest || doc["reason"] != "BAD_JSON" {
				t.Fatalf("%s with %q expected 400 BAD_JSON, got %d %s", route, bad, code, raw)
			}
		}
	}

	// setup/launch also rejects empty body
	codeLaunchEmpty, rawLaunchEmpty, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/setup/launch", "")
	if codeLaunchEmpty != http.StatusBadRequest {
		t.Fatalf("setup/launch empty body expected 400, got %d %s", codeLaunchEmpty, rawLaunchEmpty)
	}

	// v05 optional-body routes still accept empty body and {}
	for _, route := range []string{"/api/v05/memory/enable", "/api/v05/claims/observe"} {
		for _, validOpt := range []string{"", "{}"} {
			code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, validOpt)
			if code != http.StatusOK || doc["ok"] != true {
				t.Fatalf("%s with %q expected 200 ok:true, got %d %s", route, validOpt, code, raw)
			}
		}
	}
}

func TestRoomDisplayParallelTimeoutAndMethodGuard(t *testing.T) {
	// Start a TCP blackhole listener that accepts connections and stalls without replying
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen tcp: %v", err)
	}
	done := make(chan struct{})
	defer func() {
		close(done)
		_ = ln.Close()
	}()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				<-done
			}(conn)
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	hungPort, _ := strconv.Atoi(portStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, hungPort)

	// Non-GET methods must immediately return 405 METHOD_NOT_ALLOWED
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, method, "/api/v07/room-display", `{}`)
		if code != http.StatusMethodNotAllowed || doc["error"] != "METHOD_NOT_ALLOWED" {
			t.Fatalf("%s /api/v07/room-display expected 405 METHOD_NOT_ALLOWED, got %d %s", method, code, raw)
		}
	}

	// Parallel GET against hung TCP blackhole must finish under 3.5s (not 20s!)
	t0 := time.Now()
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/room-display", "")
	elapsed := time.Since(t0)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET /api/v07/room-display expected 200 ok:true, got %d %s", code, raw)
	}
	if elapsed >= 3500*time.Millisecond {
		t.Fatalf("GET /api/v07/room-display took %v against hung upstream (expected < 3.5s)", elapsed)
	}
}

func TestV03EcologyFriendlyChineseReasonCodes(t *testing.T) {
	var currentCode string
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"eco-csrf"}`))
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":          false,
			"reason_code": currentCode,
			"detail":      currentCode,
		})
	}))
	defer mockDay.Close()
	_, portStr, _ := net.SplitHostPort(mockDay.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, port)

	cases := map[string]string{
		"STIPEND_CAP_EXCEEDED":            "今日资助托管次数或金额已达温和上限",
		"TRANSACTIONAL_FUNDING_FORBIDDEN": "资助与陪伴完全独立",
		"AMOUNT_OUT_OF_RANGE":             "单笔资助金额需在合理日常范围内",
		"INVALID_AMOUNT":                  "单笔资助金额需在合理日常范围内",
	}
	for rc, wantSub := range cases {
		currentCode = rc
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology",
			`{"op":"offer_stipend","amount_cents":5000}`)
		if code != http.StatusOK || doc["ok"] != false || doc["reason_code"] != rc {
			t.Fatalf("rc=%s unexpected response: %d %s", rc, code, raw)
		}
		reasonStr, _ := doc["reason"].(string)
		if !strings.Contains(reasonStr, wantSub) {
			t.Fatalf("rc=%s expected friendly Chinese reason containing %q, got %q", rc, wantSub, reasonStr)
		}
	}
}

func TestCleanWSLUTF16LEAndRunPyOnceTimeout(t *testing.T) {
	msg := "不存在具有所提供名称的分发。\r\n"
	u16 := utf16.Encode([]rune(msg))
	var raw bytes.Buffer
	for _, v := range u16 {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		raw.Write(b[:])
	}
	cleaned := strings.TrimSpace(cleanWSLOutputBytes(raw.Bytes()))
	if strings.Contains(cleaned, "\x00") {
		t.Fatalf("cleaned output still contains NUL byte: %q", cleaned)
	}
	if cleaned != "不存在具有所提供名称的分发。" {
		t.Fatalf("expected clean UTF-8 Chinese %q, got %q", "不存在具有所提供名称的分发。", cleaned)
	}

	// Verify runPyOnce cleanly honors caller timeout and strips NUL bytes on failure
	cfg := defaultConfig()
	cfg.Distro = "NyairoNonExistentDistroForTimeoutTest"
	t0 := time.Now()
	_, err := runPyOnce(cfg, "import time; time.sleep(30)", 1500*time.Millisecond)
	elapsed := time.Since(t0)
	if err == nil {
		t.Fatalf("expected error for non-existent distro")
	}
	if strings.Contains(err.Error(), "\x00") {
		t.Fatalf("runPyOnce error leaked NUL bytes: %q", err.Error())
	}
	if elapsed > 5*time.Second {
		t.Fatalf("runPyOnce took too long: %v", elapsed)
	}
}
