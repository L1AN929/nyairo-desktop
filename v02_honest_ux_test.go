package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
)

func TestV02HonestUXHandler(t *testing.T) {
	d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true || doc["status"] != "unavailable" {
		t.Fatalf("offline /api/v07/v02-honest-ux expected 200 unavailable, got %d %s", code, raw)
	}
}

func TestV02HonestUXGatewayOfflineAnd404Fallback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)
	code, raw, doc := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true || doc["epistemic_status"] != "UNKNOWN" {
		t.Fatalf("closed port expected honest unavailable/UNKNOWN, got %d %s", code, raw)
	}

	mock404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"reason_code":"ROUTE_NOT_FOUND"}`))
	}))
	defer mock404.Close()

	d404, base404, sess404, client404 := startAuthedTestDesktop(t, v08TestPort(t, mock404))
	code, raw, doc = doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true || doc["status"] != "unavailable" {
		t.Fatalf("upstream 404 expected honest unavailable, got %d %s", code, raw)
	}

	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		mCode, _, _ := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, method, "/api/v07/v02-honest-ux", `{}`)
		if mCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, mCode)
		}
	}

	// Missing / forged X-Nyairo-CSRF must fail 403 FORBIDDEN_CSRF
	csrfCode, csrfRaw, csrfDoc := doAuthedDesktopReq(t, client404, base404, sess404, "bad-csrf", http.MethodPost, "/api/v07/v02-honest-ux", `{"action":"request_forget_scope_hold","scope_hint":"recent_turn"}`)
	if csrfCode != http.StatusForbidden || csrfDoc["reason"] != "FORBIDDEN_CSRF" {
		t.Fatalf("bad CSRF expected 403 FORBIDDEN_CSRF, got %d %s", csrfCode, csrfRaw)
	}

	// Upstream 500 or malformed JSON must return read_failed (distinct from offline unavailable)
	mock500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"ok":false,"reason_code":"INTERNAL_ERROR"}`))
	}))
	defer mock500.Close()
	d500, base500, sess500, client500 := startAuthedTestDesktop(t, v08TestPort(t, mock500))
	code500, raw500, doc500 := doAuthedDesktopReq(t, client500, base500, sess500, d500.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if code500 != http.StatusOK || doc500["ok"] != false || doc500["unavailable"] != false || doc500["read_failed"] != true || doc500["epistemic_status"] != "UNVERIFIED" {
		t.Fatalf("upstream 500 expected read_failed/UNVERIFIED (unavailable=false), got %d %s", code500, raw500)
	}

	mockBadJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(`{broken-json`))
	}))
	defer mockBadJSON.Close()
	dBad, baseBad, sessBad, clientBad := startAuthedTestDesktop(t, v08TestPort(t, mockBadJSON))
	codeBad, rawBad, docBad := doAuthedDesktopReq(t, clientBad, baseBad, sessBad, dBad.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if codeBad != http.StatusOK || docBad["ok"] != false || docBad["unavailable"] != false || docBad["read_failed"] != true || docBad["epistemic_status"] != "UNVERIFIED" {
		t.Fatalf("bad JSON expected read_failed/UNVERIFIED (unavailable=false), got %d %s", codeBad, rawBad)
	}
}

func TestV02HonestUXGatewayDeepRecursionFailClosed(t *testing.T) {
	deep := map[string]any{"secret_leaf": "LEAK_DEEP_SECRET"}
	for i := 0; i < 72; i++ {
		deep = map[string]any{"nested": deep}
	}
	scrubbedHux := scrubPartnerV02HonestUX(map[string]any{
		"ok":   true,
		"deep": deep,
	})
	rawHux, _ := json.Marshal(scrubbedHux)
	if strings.Contains(string(rawHux), "LEAK_DEEP_SECRET") {
		t.Fatalf("scrubPartnerV02HonestUX leaked >64 depth secret: %s", string(rawHux))
	}

	scrubbedDeep := scrubPartnerMapDeep(map[string]any{
		"ok":   true,
		"deep": deep,
	})
	rawDeep, _ := json.Marshal(scrubbedDeep)
	if strings.Contains(string(rawDeep), "LEAK_DEEP_SECRET") {
		t.Fatalf("scrubPartnerMapDeep leaked >64 depth secret: %s", string(rawDeep))
	}
}

func TestV02HonestUXGatewayPrivacyScrubAndPartnerAllowlist(t *testing.T) {
	type capturedPost struct {
		path    string
		payload map[string]any
	}
	var (
		mu              sync.Mutex
		posts           []capturedPost
		sawSecretHeader bool
		sawMissingCSRF  bool
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, hk := range []string{"X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if strings.TrimSpace(r.Header.Get(hk)) != "" {
				mu.Lock()
				sawSecretHeader = true
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"hux-upstream-csrf"}`))
			return
		}
		if r.URL.Path != "/api/phone/v02/honest-ux" {
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") != "hux-upstream-csrf" || strings.TrimSpace(r.Header.Get("Origin")) == "" {
				mu.Lock()
				sawMissingCSRF = true
				mu.Unlock()
			}
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			posts = append(posts, capturedPost{path: r.URL.Path, payload: m})
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied_action":"` + fmt.Sprint(m["action"]) + `"}}`))
			return
		}

		_, _ = w.Write([]byte(`{
			"ok": true,
			"data": {
				"provenance": {
					"source_domain": "living_traces",
					"last_synced_at": "2026-11-18T14:30:00+08:00",
					"epistemic_status": "UNVERIFIED",
					"unverified_count": 1,
					"has_unknown": true
				},
				"private_drafts": ["LEAK_PRIVATE_DRAFT"],
				"raw_secret_text": "LEAK_RAW_SECRET",
				"internal_lease_token": "LEAK_LEASE_TOKEN",
				"unshared_periods": [{"title": "LEAK_UNSHARED_PERIOD"}],
				"unshared_scraps": [{"title": "LEAK_UNSHARED_SCRAP"}],
				"deleted_excerpt": "LEAK_DELETED_EXCERPT",
				"tombstone_plaintext": "LEAK_TOMBSTONE_PLAINTEXT",
				"original_text": "LEAK_ORIGINAL_TEXT",
				"matched_quote": "LEAK_MATCHED_QUOTE",
				"periods": [
					{"period_id": "p_shared", "title_cn": "公开时期概览", "shared": true},
					{"period_id": "p_priv", "title_cn": "LEAK_PRIVATE_PERIOD", "shared": false}
				],
				"scraps": [
					{"scrap_id": "s_shared", "title_cn": "公开可复用草图边角", "shared_with_partner": true},
					{"scrap_id": "s_priv", "title_cn": "LEAK_PRIVATE_SCRAP"}
				],
				"personal_tools": [
					{"tool_id": "t_priv", "title_cn": "LEAK_PRIVATE_TOOL"}
				],
				"chatless_traces": {
					"objects": [{"title_cn": "书桌粗陶杯", "shared": true}],
					"works": [{"title_cn": "海堤写生 v2", "shared": true}],
					"bookmarks": [{"title_cn": "第3页折角", "shared": true}],
					"waits": [{"title_cn": "周末旧书店待定", "shared": true}]
				},
				"md_conflicts": [
					{
						"artifact_id": "notes_readme_md",
						"doc_label": "工作区随手笔记.md",
						"state": "DIVERGED",
						"observed_head_hash": "sha256:abc123",
						"divergence_seen": false,
						"raw_secret_text": "LEAK_CONFLICT_SECRET"
					}
				],
				"forget_cases": [
					{
						"case_id": "hold_001",
						"status": "HOLD_PENDING_SCOPE_CLARIFICATION",
						"original_text": "LEAK_FORGET_ECHO",
						"matched_quote": "LEAK_FORGET_QUOTE"
					}
				],
				"rescaled_copractices": [
					{
						"practice_id": "cop_01",
						"title_cn": "晚间共读半章",
						"scale_mode": "light_relay",
						"partner_confirmed": false
					}
				]
			}
		}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) GET deep privacy scrub + partner projection check
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET honest-ux failed: %d %s", code, raw)
	}
	for _, banned := range []string{
		"LEAK_", "private_drafts", "raw_secret_text", "internal_lease_token",
		"unshared_periods", "unshared_scraps", "deleted_excerpt", "tombstone_plaintext",
		"original_text", "matched_quote",
	} {
		if strings.Contains(raw, banned) {
			t.Fatalf("GET response leaked %q: %s", banned, raw)
		}
	}
	for _, keep := range []string{"公开时期概览", "公开可复用草图边角", "书桌粗陶杯", "notes_readme_md", "hold_001", "cop_01"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("GET response missing expected public item %q: %s", keep, raw)
		}
	}
	dataMap, _ := doc["data"].(map[string]any)
	if dataMap["view"] != "partner_default" || dataMap["private_text_included"] != false {
		t.Fatalf("expected view=partner_default & private_text_included=false, got %+v", dataMap)
	}

	// 2) Subject-only actions MUST be blocked 403 with zero upstream POST
	subjectOnly := []string{
		`{"action":"explicit_import_representation","artifact_id":"notes_readme_md"}`,
		`{"action":"approve_pending_forget_hold","case_id":"hold_001"}`,
		`{"action":"record_period_snapshot","period_id":"p1"}`,
		`{"action":"salvage_work_scrap","scrap_id":"s1"}`,
		`{"action":"simplify_personal_tool","tool_id":"t1"}`,
		`{"action":"unknown_evil_action"}`,
	}
	for _, body := range subjectOnly {
		pCode, pRaw, pDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux", body)
		if pCode != http.StatusForbidden || pDoc["ok"] != false || pDoc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("%s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", body, pCode, pRaw)
		}
	}

	// 3) Invalid field inputs MUST return 400 with zero upstream POST
	badInputs := []string{
		`{"action":"confirm_rescaled_copractice"}`,
		`{"action":"confirm_rescaled_copractice","practice_id":"cop_01","scale_mode":"bad_mode"}`,
		`{"action":"request_forget_scope_hold"}`,
		`{"action":"request_forget_scope_hold","scope_hint":"recent","target_domain":"evil_domain"}`,
		`{"action":"clarify_forget_scope","case_id":"hold_001"}`,
		`{"action":"clarify_forget_scope","case_id":"hold_001","scope_choice":"invalid_choice"}`,
		`{"action":"clarify_forget_scope","case_id":"hold_001","scope_choice":"time_window","window_minutes":99999}`,
		`{"action":"mark_representation_divergence_seen","artifact_id":"../escape"}`,
		`{"action":"mark_representation_divergence_seen","artifact_id":"doc_1","representation_state":"INVALID"}`,
	}
	for _, body := range badInputs {
		bCode, bRaw, bDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux", body)
		if bCode != http.StatusBadRequest || bDoc["ok"] != false {
			t.Fatalf("bad body %s expected 400 ok:false, got %d %s", body, bCode, bRaw)
		}
	}

	mu.Lock()
	if len(posts) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 upstream POSTs for 403/400 cases, got %d", len(posts))
	}
	mu.Unlock()

	// 4) Valid partner actions -> rebuilt from scratch with actor_side="partner", minted operation_key, stripped smuggling
	validPosts := []string{
		`{"action":"confirm_rescaled_copractice","practice_id":"  cop_01  ","scale_mode":"light_relay","confirmed":true,"actor_side":"subject","operation_key":"forged","capability_token":"evil"}`,
		`{"action":"request_forget_scope_hold","scope_hint":"recent_turn","target_domain":"conversation","actor_side":"subject","evil_field":1}`,
		`{"action":"clarify_forget_scope","case_id":"hold_001","scope_choice":"current_topic","window_minutes":15,"actor_side":"subject","raw_secret_text":"drop_me"}`,
		`{"action":"mark_representation_divergence_seen","artifact_id":"notes_readme_md","observed_head_hash":"sha256:abc123","representation_state":"DIVERGED","actor_side":"subject"}`,
	}
	for i, body := range validPosts {
		vCode, vRaw, vDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux", body)
		if vCode != http.StatusOK || vDoc["ok"] != true {
			t.Fatalf("valid post #%d failed: %d %s", i, vCode, vRaw)
		}
	}

	mu.Lock()
	gotPosts := append([]capturedPost(nil), posts...)
	secretHdr := sawSecretHeader
	missingCSRF := sawMissingCSRF
	mu.Unlock()

	if secretHdr {
		t.Fatalf("gateway MUST NOT forward subject capability headers")
	}
	if missingCSRF {
		t.Fatalf("gateway MUST forward partner X-CSRF-Token and Origin")
	}
	if len(gotPosts) != len(validPosts) {
		t.Fatalf("expected %d upstream POSTs, got %d", len(validPosts), len(gotPosts))
	}
	for i, p := range gotPosts {
		if p.payload["actor_side"] != "partner" {
			t.Fatalf("post #%d actor_side = %v, want partner", i, p.payload["actor_side"])
		}
		opKey, _ := p.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, "desk-v02hux-") || opKey == "forged" {
			t.Fatalf("post #%d unexpected operation_key %q", i, opKey)
		}
		for _, smuggled := range []string{"capability_token", "evil_field", "raw_secret_text"} {
			if _, ok := p.payload[smuggled]; ok {
				t.Fatalf("post #%d leaked smuggled key %q", i, smuggled)
			}
		}
	}
}

func TestV02HonestUXWiringAndWebAssets(t *testing.T) {
	_, baseURL, sess, client := startAuthedTestDesktop(t, 0)
	req, err := http.NewRequest(http.MethodGet, baseURL+"/js/v02-honest-ux.js", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.AddCookie(sess)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /js/v02-honest-ux.js: %v", err)
	}
	jsBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(jsBytes), "__nyairoV02HonestUX") {
		t.Fatalf("GET /js/v02-honest-ux.js failed: %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header on /js/v02-honest-ux.js")
	}

	checks := []struct {
		path    string
		markers []string
	}{
		{"v05.go", []string{"d.registerV02HonestUXRoutes(mux)"}},
		{filepath.Join("web", "index.html"), []string{
			`<script src="/js/v02-honest-ux.js" defer></script>`,
			`id="v02HonestUXTopbarStrip"`,
			`id="v05ChatlessModeNote"`,
		}},
		{filepath.Join("web", "js", "room-stage.js"), []string{
			`__nyairoV02HonestUX`,
			`v02HonestUXTopbarStrip`,
			`renderProvenanceStrip`,
		}},
		{filepath.Join("web", "js", "pocket-phone.js"), []string{
			`__nyairoV02HonestUX`,
			`v02HonestUXPhoneHost`,
			`renderHonestUXPanel`,
		}},
	}
	for _, chk := range checks {
		b, err := os.ReadFile(chk.path)
		if err != nil {
			t.Fatalf("read %s: %v", chk.path, err)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF line endings", chk.path)
		}
		txt := string(b)
		for _, m := range chk.markers {
			if !strings.Contains(txt, m) {
				t.Fatalf("%s missing required wiring marker %q", chk.path, m)
			}
		}
	}

	for _, fp := range []string{
		"v02_honest_ux.go",
		filepath.Join("web", "js", "v02-honest-ux.js"),
		filepath.Join("web", "js", "room-stage.js"),
		filepath.Join("web", "js", "pocket-phone.js"),
	} {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF line endings", fp)
		}
		txt := string(b)
		for _, banned := range []string{"千代", "她"} {
			if strings.Contains(txt, banned) {
				t.Fatalf("%s must stay pronoun-neutral, found %q", fp, banned)
			}
		}
		for _, r := range txt {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis, found U+%04X", fp, r)
			}
		}
	}

	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Fatalf("node executable not found")
	}
	for _, jsFile := range []string{
		filepath.Join("web", "js", "v02-honest-ux.js"),
		filepath.Join("web", "js", "room-stage.js"),
		filepath.Join("web", "js", "pocket-phone.js"),
	} {
		if out, err := exec.Command(nodeBin, "--check", jsFile).CombinedOutput(); err != nil {
			t.Fatalf("node --check %s failed: %v\n%s", jsFile, err, string(out))
		}
	}
	rawHTML, _ := os.ReadFile(filepath.Join("web", "index.html"))
	if sheCount := strings.Count(string(rawHTML), "她"); sheCount != 7 {
		t.Fatalf("web/index.html must not introduce new hardcoded 她 (got %d, want 7)", sheCount)
	}
	scriptRe := regexp.MustCompile(`(?s)<script([^>]*)>(.*?)</script>`)
	tmpDir := t.TempDir()
	for i, m := range scriptRe.FindAllStringSubmatch(string(rawHTML), -1) {
		if strings.Contains(strings.ToLower(m[1]), "src=") {
			continue
		}
		p := filepath.Join(tmpDir, "inline_"+strconv.Itoa(i+1)+".js")
		_ = os.WriteFile(p, []byte(m[2]), 0o600)
		if out, err := exec.Command(nodeBin, "--check", p).CombinedOutput(); err != nil {
			t.Fatalf("inline script #%d syntax failed: %v\n%s", i+1, err, string(out))
		}
	}
}

func TestV02HonestUXHeadlessChromeAudit(t *testing.T) {
	chromeExe := `C:\Program Files\Google\Chrome\Application\chrome.exe`
	if _, err := os.Stat(chromeExe); err != nil {
		t.Skipf("Chrome not installed at %s: %v", chromeExe, err)
	}
	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Skip("Node.js not found")
	}

	var (
		mu                 sync.Mutex
		divSeen            bool
		holdCreated        bool
		holdStatus         = map[string]string{
			"hold_chrome_1":      "HOLD_PENDING_SCOPE_CLARIFICATION",
			"hold_chrome_last":   "HOLD_PENDING_SCOPE_CLARIFICATION",
			"hold_chrome_seg":    "HOLD_PENDING_SCOPE_CLARIFICATION",
			"hold_chrome_win":    "HOLD_PENDING_SCOPE_CLARIFICATION",
			"hold_chrome_cancel": "HOLD_PENDING_SCOPE_CLARIFICATION",
		}
		practiceConf       bool
		pauseConf          bool
		recordedAction     []string
		recordedScaleModes []string
		recordedScopes     []string
		recordedWinMins    []int
		holdClickCount     int
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"chrome-hux-csrf"}`))
		case "/api/phone/living":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"clock":{"hhmm":"17:40"},"world":{"location":{"place_id":"home","name":"家里"},"body":{"pose":"seated"},"destinations":{"places":[{"place_id":"home","name":"家里","reachable":true},{"place_id":"bookstore","name":"旧书店","reachable":true}]}}}}`))
		case "/api/phone/v08/living-traces":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"active_traces":[{"trace_id":"t1","object_id":"desk_cup","object_label_cn":"粗陶杯","state_sticker_cn":"热茶温热","visibility":"shared","shared":true}],"zone_boundary_states":[{"zone_id":"home_desk","storage_status":"OCCUPIED","item_count":2}]}}`))
		case "/api/phone/v08/microzones":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"weather":"rain","window_state":"ajar","lamp_on":true,"lamp_angle":"soft_side","sound_cue_cn":"细雨敲打东窗檐"}}`))
		case "/api/phone/desk/presence":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"door_sign":"AT_HOME_OPEN","door_status":"ok","desk":{"current_work":{"available":true,"title":"海堤风物记","version_number":4},"reading":{"available":true,"title":"港町风物诗","page":3,"pages":8,"bookmark_page":3,"unclear_count":1}}}}`))
		case "/api/phone/v04/neighborhood":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"season":"autumn","weather":"rain","second_resident":{"name_cn":"佐伯葵","role_cn":"咖啡屋店主","public_status_cn":"烘豆中"}}}`))
		case "/api/phone/v03/ecology":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"economy":{"subject_balance_jpy":1820},"illness":{"status_cn":"日常平稳"},"slow_letters":[]}}`))
		case "/api/phone/home/window":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"at_home":true,"plants":[{"object_id":"p1","name":"东窗薄荷"}],"window":{"window":{"orientation":{"value":"east"},"view":{"value":"防波堤海景"}}}}}`))
		case "/api/phone/v02/honest-ux":
			if r.Method == http.MethodPost {
				raw, _ := io.ReadAll(r.Body)
				var req map[string]any
				_ = json.Unmarshal(raw, &req)
				act, _ := req["action"].(string)
				mu.Lock()
				recordedAction = append(recordedAction, act)
				switch act {
				case "mark_representation_divergence_seen":
					divSeen = true
				case "request_forget_scope_hold":
					holdClickCount++
					n := holdClickCount
					if n == 2 || n == 3 {
						mu.Unlock()
						w.WriteHeader(http.StatusForbidden)
						_, _ = w.Write([]byte(`{"ok":false,"reason_code":"CSRF_TOKEN_INVALID","reason":"bad csrf"}`))
						return
					}
					if n == 4 {
						mu.Unlock()
						w.Header().Set("Content-Type", "text/plain")
						w.WriteHeader(http.StatusForbidden)
						_, _ = w.Write([]byte(`plain 403 forbidden`))
						return
					}
					if n == 5 {
						mu.Unlock()
						w.WriteHeader(http.StatusConflict)
						_, _ = w.Write([]byte(`{"ok":false,"reason_code":"FORGET_NO_ELIGIBLE_CANDIDATES"}`))
						return
					}
					holdCreated = true
				case "clarify_forget_scope":
					cid, _ := req["case_id"].(string)
					sc, _ := req["scope_choice"].(string)
					recordedScopes = append(recordedScopes, sc)
					if wm, ok := req["window_minutes"].(float64); ok {
						recordedWinMins = append(recordedWinMins, int(wm))
					}
					if sc == "cancel_hold" {
						holdStatus[cid] = "HOLD_CANCELLED_EXPLICIT"
					} else {
						holdStatus[cid] = "RETRACTED_ONLY"
					}
				case "confirm_rescaled_copractice":
					sm, _ := req["scale_mode"].(string)
					recordedScaleModes = append(recordedScaleModes, sm)
					pid, _ := req["practice_id"].(string)
					if pid == "cop_chrome_pause" {
						pauseConf = true
					} else {
						practiceConf = true
					}
				}
				mu.Unlock()
				_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied_action":"` + act + `"}}`))
				return
			}
			mu.Lock()
			curSeen := divSeen
			curHoldCreated := holdCreated
			curHoldStatus := make(map[string]string, len(holdStatus))
			for k, v := range holdStatus {
				curHoldStatus[k] = v
			}
			curConf := practiceConf
			curPauseConf := pauseConf
			mu.Unlock()
			cases := []any{
				map[string]any{"case_id": "hold_chrome_1", "status": curHoldStatus["hold_chrome_1"], "original_text": "LEAK_CHROME_RAW_UTTERANCE"},
				map[string]any{"case_id": "hold_chrome_last", "status": curHoldStatus["hold_chrome_last"]},
				map[string]any{"case_id": "hold_chrome_seg", "status": curHoldStatus["hold_chrome_seg"]},
				map[string]any{"case_id": "hold_chrome_win", "status": curHoldStatus["hold_chrome_win"]},
				map[string]any{"case_id": "hold_chrome_cancel", "status": curHoldStatus["hold_chrome_cancel"]},
			}
			if curHoldCreated {
				cases = append(cases, map[string]any{
					"case_id": "hold_chrome_2",
					"status":  "HOLD_PENDING_SCOPE_CLARIFICATION",
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"provenance": map[string]any{
						"source_domain":    "living_traces",
						"last_synced_at":   "2026-11-18T14:32:00+08:00",
						"epistemic_status": "UNVERIFIED",
						"unverified_count": 1,
						"has_unknown":      true,
					},
					"raw_secret_text":      "LEAK_CHROME_SECRET",
					"internal_lease_token": "LEAK_CHROME_LEASE",
					"chatless_traces": map[string]any{
						"objects":   []any{map[string]any{"title_cn": "窗台青瓷杯", "shared": true}},
						"works":     []any{map[string]any{"title_cn": "海堤草图 v3", "shared": true}},
						"bookmarks": []any{map[string]any{"title_cn": "第6页折角", "shared": true}},
						"waits":     []any{map[string]any{"title_cn": "下周旧书店小约", "shared": true}},
					},
					"md_conflicts": []any{
						map[string]any{
							"artifact_id":        "chrome_note_md",
							"doc_label":          "防波堤笔记.md",
							"state":              "DIVERGED",
							"observed_head_hash": "sha256:chrome123",
							"divergence_seen":    curSeen,
						},
					},
					"forget_cases": cases,
					"rescaled_copractices": []any{
						map[string]any{
							"practice_id":       "cop_chrome_1",
							"title_cn":          "晚间轻接力散步",
							"scale_mode":        "light_relay",
							"partner_confirmed": curConf,
						},
						map[string]any{
							"practice_id":       "cop_chrome_pause",
							"title_cn":          "周末无负担暂歇",
							"scale_mode":        "paused_no_debt",
							"partner_confirmed": curPauseConf,
						},
					},
				},
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, _, _, _ := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	auditScript := filepath.Join(t.TempDir(), "honest_ux_chrome_audit.mjs")
	mjs := strings.Join([]string{
		`import { spawn } from 'node:child_process';`,
		`import fs from 'node:fs';`,
		`import os from 'node:os';`,
		`import path from 'node:path';`,
		`const CHROME_EXE = ` + strconv.Quote(chromeExe) + `;`,
		`const bootUrl = process.argv[2];`,
		`const sleep = (ms) => new Promise((r) => setTimeout(r, ms));`,
		`class CDPClient {`,
		`  constructor(wsUrl) {`,
		`    this.ws = new WebSocket(wsUrl);`,
		`    this.nextId = 1;`,
		`    this.pending = new Map();`,
		`    this.ready = new Promise((resolve, reject) => {`,
		`      this.ws.addEventListener('open', resolve);`,
		`      this.ws.addEventListener('error', reject);`,
		`    });`,
		`    this.ws.addEventListener('message', (ev) => {`,
		`      const msg = JSON.parse(typeof ev.data === 'string' ? ev.data : ev.data.toString());`,
		`      if (msg.id) {`,
		`        const entry = this.pending.get(msg.id);`,
		`        if (entry) {`,
		`          this.pending.delete(msg.id);`,
		`          if (msg.error) entry.reject(new Error(entry.method + ': ' + JSON.stringify(msg.error)));`,
		`          else entry.resolve(msg.result);`,
		`        }`,
		`      }`,
		`    });`,
		`  }`,
		`  send(method, params = {}) {`,
		`    const id = this.nextId++;`,
		`    return new Promise((resolve, reject) => {`,
		`      const timer = setTimeout(() => { this.pending.delete(id); reject(new Error('CDP timeout on ' + method)); }, 20000);`,
		`      this.pending.set(id, { method, resolve: (r) => { clearTimeout(timer); resolve(r); }, reject: (e) => { clearTimeout(timer); reject(e); } });`,
		`      this.ws.send(JSON.stringify({ id, method, params }));`,
		`    });`,
		`  }`,
		`  close() { try { this.ws.close(); } catch (_) {} }`,
		`}`,
		`async function launchChrome(userDataDir) {`,
		`  const proc = spawn(CHROME_EXE, [`,
		`    '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check', '--disable-extensions',`,
		`    '--window-size=1360,920', '--user-data-dir=' + userDataDir, '--remote-debugging-port=0', 'about:blank'`,
		`  ], { stdio: ['ignore', 'pipe', 'pipe'] });`,
		`  let stderrBuf = '';`,
		`  const wsEndpoint = await new Promise((resolve, reject) => {`,
		`    const timer = setTimeout(() => reject(new Error('Chrome timeout: ' + stderrBuf)), 15000);`,
		`    proc.stderr.on('data', (chunk) => {`,
		`      stderrBuf += chunk.toString('utf8');`,
		`      const m = stderrBuf.match(/DevTools listening on (ws:\/\/[^\r\n]+)/);`,
		`      if (m) { clearTimeout(timer); resolve(m[1].trim()); }`,
		`    });`,
		`    proc.on('exit', (code) => { clearTimeout(timer); reject(new Error('Chrome exited (' + code + '): ' + stderrBuf)); });`,
		`  });`,
		`  const u = new URL(wsEndpoint);`,
		`  const targets = await (await fetch('http://' + u.host + '/json/list')).json();`,
		`  const pageTarget = targets.find((t) => t.type === 'page') || targets[0];`,
		`  return { proc, pageWsUrl: pageTarget.webSocketDebuggerUrl };`,
		`}`,
		`async function evalJs(cdp, expression) {`,
		`  const res = await cdp.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });`,
		`  if (res.exceptionDetails) throw new Error('JS exception: ' + JSON.stringify(res.exceptionDetails));`,
		`  return res.result ? res.result.value : undefined;`,
		`}`,
		`async function main() {`,
		`  const userDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nyairo-hux-chrome-'));`,
		`  let proc = null, cdp = null;`,
		`  try {`,
		`    const launched = await launchChrome(userDir);`,
		`    proc = launched.proc;`,
		`    cdp = new CDPClient(launched.pageWsUrl);`,
		`    await cdp.ready;`,
		`    await cdp.send('Runtime.enable');`,
		`    await cdp.send('Page.enable');`,
		`    await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1360, height: 920, deviceScaleFactor: 1, mobile: false });`,
		`    const pageErrors = [];`,
		`    cdp.ws.addEventListener('message', (ev) => {`,
		`      const msg = JSON.parse(typeof ev.data === 'string' ? ev.data : ev.data.toString());`,
		`      if (msg.method === 'Runtime.exceptionThrown') pageErrors.push(JSON.stringify(msg.params.exceptionDetails));`,
		`    });`,
		`    await cdp.send('Page.navigate', { url: bootUrl });`,
		`    for (let i = 0; i < 40; i++) {`,
		`      const ready = await evalJs(cdp, "(() => { const s = document.getElementById('v02HonestUXTopbarStrip'); return Boolean(document.getElementById('v05RoomSvg') && window.__nyairoV02HonestUX && s && s.querySelector('.v02-hux-strip') && s.textContent.includes('屋里物件与痕迹') && !s.textContent.includes('暂未连接上游服务')); })()");`,
		`      if (ready) break;`,
		`      await sleep(250);`,
		`    }`,
		`    const audit = await evalJs(cdp, '(' + (async () => {`,
		`      const waitMs = (ms) => new Promise((r) => setTimeout(r, ms));`,
		`      const strip = document.getElementById('v02HonestUXTopbarStrip');`,
		`      const stripText = strip ? strip.textContent : '';`,
		`      const toggleBtn = strip ? strip.querySelector('[data-hux-action="toggle-chatless"]') : null;`,
		`      if (!toggleBtn) throw new Error('missing topbar chatless toggle button');`,
		`      toggleBtn.click();`,
		`      await waitMs(80);`,
		`      const chatlessOn = document.body.classList.contains('nyairo-chatless-review');`,
		`      const noteEl = document.getElementById('v05ChatlessModeNote');`,
		`      const noteVisible = !!(noteEl && noteEl.offsetHeight > 0);`,
		`      const msgEls = [...document.querySelectorAll('#v05TalkMsgList .v05-msg')];`,
		`      const msgsHidden = msgEls.length > 0 && msgEls.every((el) => el.offsetHeight === 0);`,
		`      const toggledLabel = (strip.querySelector('[data-hux-action="toggle-chatless"]') || {}).textContent || '';`,
		`      const toggleBtn2 = strip.querySelector('[data-hux-action="toggle-chatless"]');`,
		`      if (toggleBtn2) toggleBtn2.click();`,
		`      await waitMs(80);`,
		`      const chatlessOff = !document.body.classList.contains('nyairo-chatless-review');`,
		`      const fab = document.getElementById('btnV05PocketPhone');`,
		`      if (fab) fab.click();`,
		`      const memTab = document.querySelector('#v05PhoneTabs [data-ptab="memories"]');`,
		`      if (memTab) memTab.click();`,
		`      for (let i = 0; i < 40; i++) {`,
		`        if (document.querySelector('#v02HonestUXPhoneHost [data-hux-mark-seen="chrome_note_md"]')) break;`,
		`        await waitMs(100);`,
		`      }`,
		`      const host = () => document.getElementById('v02HonestUXPhoneHost');`,
		`      const phoneHost = host();`,
		`      const phoneText = phoneHost ? phoneHost.textContent : '';`,
		`      const markSeenBtn = phoneHost ? phoneHost.querySelector('[data-hux-mark-seen="chrome_note_md"]') : null;`,
		`      if (!markSeenBtn) throw new Error('missing mark-seen button in pocket phone');`,
		`      markSeenBtn.click();`,
		`      for (let i = 0; i < 30; i++) {`,
		`        if (host()?.querySelector('[data-hux-mark-seen="chrome_note_md"]')?.disabled) break;`,
		`        await waitMs(50);`,
		`      }`,
		`      const markSeenDisabled = Boolean(host()?.querySelector('[data-hux-mark-seen="chrome_note_md"]')?.disabled || markSeenBtn.disabled);`,
		`      const holdBtn = host()?.querySelector('[data-hux-action="request-forget-hold"]');`,
		`      if (!holdBtn) throw new Error('missing request-forget-hold button');`,
		`      holdBtn.click();`,
		`      for (let i = 0; i < 40; i++) {`,
		`        if (host()?.querySelector('[data-hux-forget-case="hold_chrome_2"]')) break;`,
		`        await waitMs(50);`,
		`      }`,
		`      const scopeSel = host()?.querySelector('[data-hux-scope-select="hold_chrome_1"]');`,
		`      const winOptionText = scopeSel ? (scopeSel.querySelector('option[value="time_window"]') || {}).textContent || '' : '';`,
		`      const clarifyBtn = host()?.querySelector('[data-hux-clarify-case="hold_chrome_1"]');`,
		`      if (!scopeSel || !clarifyBtn) throw new Error('missing forget scope selector');`,
		`      scopeSel.value = 'current_topic';`,
		`      clarifyBtn.click();`,
		`      let holdRowText = '';`,
		`      for (let i = 0; i < 40; i++) {`,
		`        holdRowText = (host()?.querySelector('[data-hux-forget-case="hold_chrome_1"]') || {}).textContent || '';`,
		`        if (holdRowText.includes('已锁定所选范围继续屏蔽') && !holdRowText.includes('待确认遗忘请求')) break;`,
		`        await waitMs(50);`,
		`      }`,
		`      async function runScopeCase(cid, scopeVal, wantTxt) {`,
		`        const s = host()?.querySelector('[data-hux-scope-select="' + cid + '"]');`,
		`        const b = host()?.querySelector('[data-hux-clarify-case="' + cid + '"]');`,
		`        if (!s || !b) throw new Error('missing selector for ' + cid);`,
		`        s.value = scopeVal;`,
		`        b.click();`,
		`        let txt = '';`,
		`        for (let i = 0; i < 40; i++) {`,
		`          txt = (host()?.querySelector('[data-hux-forget-case="' + cid + '"]') || {}).textContent || '';`,
		`          if (txt.includes(wantTxt) && !txt.includes('待确认遗忘请求')) break;`,
		`          await waitMs(50);`,
		`        }`,
		`        return txt;`,
		`      }`,
		`      const lastRowText = await runScopeCase('hold_chrome_last', 'last_turn', '已锁定所选范围继续屏蔽');`,
		`      const segRowText = await runScopeCase('hold_chrome_seg', 'session_segment', '已锁定所选范围继续屏蔽');`,
		`      const winRowText = await runScopeCase('hold_chrome_win', 'time_window', '已锁定所选范围继续屏蔽');`,
		`      const cancelRowText = await runScopeCase('hold_chrome_cancel', 'cancel_hold', '已取消本次遗忘暂停');`,
		`      const practiceBtn = host()?.querySelector('[data-hux-confirm-practice="cop_chrome_1"]');`,
		`      const pauseBtn = host()?.querySelector('[data-hux-confirm-practice="cop_chrome_pause"]');`,
		`      if (!practiceBtn || !pauseBtn) throw new Error('missing confirm-practice button');`,
		`      const pauseBtnBefore = pauseBtn.textContent || '';`,
		`      practiceBtn.click();`,
		`      for (let i = 0; i < 30; i++) {`,
		`        if (host()?.querySelector('[data-hux-confirm-practice="cop_chrome_1"]')?.disabled) break;`,
		`        await waitMs(50);`,
		`      }`,
		`      pauseBtn.click();`,
		`      for (let i = 0; i < 30; i++) {`,
		`        if (host()?.querySelector('[data-hux-confirm-practice="cop_chrome_pause"]')?.disabled) break;`,
		`        await waitMs(50);`,
		`      }`,
		`      const pauseBtnAfter = (host()?.querySelector('[data-hux-confirm-practice="cop_chrome_pause"]') || pauseBtn).textContent || '';`,
		`      const practiceDisabled = Boolean(host()?.querySelector('[data-hux-confirm-practice="cop_chrome_1"]')?.disabled || practiceBtn.disabled);`,
		`      const pauseDisabled = Boolean(host()?.querySelector('[data-hux-confirm-practice="cop_chrome_pause"]')?.disabled || pauseBtn.disabled);`,
		`      // Trigger real browser error clicks (click #2 -> CSRF_TOKEN_INVALID, #3 -> non-JSON 403 -> HTTP_403, #4 -> 409 FORGET_NO_ELIGIBLE_CANDIDATES) and read rendered #toastPill`,
		`      async function clickHoldToast() {`,
		`        const b = host()?.querySelector('[data-hux-action="request-forget-hold"]');`,
		`        if (!b) throw new Error('missing request-forget-hold btn for toast test');`,
		`        b.click();`,
		`        await waitMs(220);`,
		`        return (document.getElementById('toastPill') || {}).textContent || '';`,
		`      }`,
		`      const toastCsrf = await clickHoldToast();`,
		`      const toastHttp403 = await clickHoldToast();`,
		`      const toastConflict409 = await clickHoldToast();`,
		`      const failedProv = window.__nyairoV02HonestUX.buildProvenanceSummary({ok: false, status: 'rejected'});`,
		`      const forbiddenMsg = window.__nyairoV02HonestUX.formatActionFailure({ok: false, reason_code: 'FORBIDDEN_FORGET_CASE_SCOPE'}, '请求未完成');`,
		`      const bodyHasLeak = document.body.innerText.includes('LEAK_');`,
		`      const liveHost = host();`,
		`      return {`,
		`        stripText, chatlessOn, noteVisible, msgsHidden, toggledLabel, chatlessOff,`,
		`        hasAllCards: Boolean(liveHost && liveHost.querySelector('[data-hux-part="chatless-review-card"]') && liveHost.querySelector('[data-hux-part="md-conflict-card"]') && liveHost.querySelector('[data-hux-part="forget-scope-card"]') && liveHost.querySelector('[data-hux-part="rescaled-copractice-card"]')),`,
		`        phoneTextHasConflict: phoneText.includes('防波堤笔记.md'),`,
		`        holdRowText, winOptionText, lastRowText, segRowText, winRowText, cancelRowText,`,
		`        pauseBtnBefore, pauseBtnAfter, toastCsrf, toastHttp403, toastConflict409,`,
		`        failedProvLabel: failedProv.epistemicLabel, forbiddenMsg,`,
		`        markSeenDisabled, practiceDisabled, pauseDisabled, bodyHasLeak`,
		`      };`,
		`    }).toString() + ')()');`,
		`    if (!audit.stripText.includes('屋里物件与痕迹') || !audit.stripText.includes('14:32') || !audit.stripText.includes('1 项待核实')) throw new Error('Strip missing provenance/sync/epistemic: ' + JSON.stringify(audit));`,
		`    if (!audit.chatlessOn || !audit.noteVisible || !audit.msgsHidden || !audit.toggledLabel.includes('恢复显示聊天记录') || !audit.chatlessOff) throw new Error('Chatless toggle check failed: ' + JSON.stringify(audit));`,
		`    if (!audit.hasAllCards || !audit.phoneTextHasConflict || !audit.markSeenDisabled || !audit.practiceDisabled || !audit.pauseDisabled || audit.bodyHasLeak) throw new Error('Pocket phone honest-ux audit failed: ' + JSON.stringify(audit));`,
		`    if (!audit.winOptionText.includes('最近 30 分钟内')) throw new Error('Time window option missing 30 minute label: ' + JSON.stringify(audit));`,
		`    if (!audit.holdRowText.includes('已锁定所选范围继续屏蔽') || audit.holdRowText.includes('待确认遗忘请求')) throw new Error('Clarify refresh kept stale pending state: ' + JSON.stringify(audit));`,
		`    if (!audit.lastRowText.includes('已锁定所选范围继续屏蔽') || !audit.segRowText.includes('已锁定所选范围继续屏蔽') || !audit.winRowText.includes('已锁定所选范围继续屏蔽') || !audit.cancelRowText.includes('已取消本次遗忘暂停')) throw new Error('All-4-scopes/cancel audit failed: ' + JSON.stringify(audit));`,
		`    if (!audit.pauseBtnBefore.includes('确认无负担暂歇') || !audit.pauseBtnAfter.includes('已确认暂歇状态')) throw new Error('Pause button copy check failed: ' + JSON.stringify(audit));`,
		`    if (!audit.toastCsrf.includes('页面校验已过期') || !audit.toastHttp403.includes('没有执行权限') || !audit.toastConflict409.includes('没有可暂停的共享记录')) throw new Error('Real DOM toast error mapping check failed: ' + JSON.stringify(audit));`,
		`    if (audit.failedProvLabel === '已按来源核实' || !audit.failedProvLabel.includes('暂无法核实')) throw new Error('Failed read falsely showed verified: ' + JSON.stringify(audit));`,
		`    if (!audit.forbiddenMsg.includes('私人范围')) throw new Error('Action error reason lost: ' + JSON.stringify(audit));`,
		`    if (pageErrors.length > 0) throw new Error('Uncaught Chrome errors: ' + pageErrors.join(' | '));`,
		`    console.log('CHROME_V02_HONEST_UX_AUDIT_OK', JSON.stringify(audit));`,
		`  } finally {`,
		`    if (cdp) cdp.close();`,
		`    if (proc) { try { proc.kill(); } catch (_) {} }`,
		`    try { fs.rmSync(userDir, { recursive: true, force: true }); } catch (_) {}`,
		`  }`,
		`}`,
		`main().catch((err) => { console.error(err); process.exit(1); });`,
	}, "\n")
	if err := os.WriteFile(auditScript, []byte(mjs), 0o600); err != nil {
		t.Fatalf("write chrome audit script: %v", err)
	}

	out, err := exec.Command(nodeBin, auditScript, d.BootURL()).CombinedOutput()
	t.Logf("Headless Chrome audit output:\n%s", string(out))
	if err != nil {
		t.Fatalf("Headless Chrome audit failed: %v", err)
	}

	mu.Lock()
	acts := strings.Join(recordedAction, ",")
	modes := strings.Join(recordedScaleModes, ",")
	scopes := strings.Join(recordedScopes, ",")
	winMins := append([]int(nil), recordedWinMins...)
	mu.Unlock()
	for _, wantAct := range []string{
		"mark_representation_divergence_seen",
		"request_forget_scope_hold",
		"clarify_forget_scope",
		"confirm_rescaled_copractice",
	} {
		if !strings.Contains(acts, wantAct) {
			t.Fatalf("expected action %q recorded by mockDay from Chrome click-through, got [%s]", wantAct, acts)
		}
	}
	for _, wantScope := range []string{"last_turn", "current_topic", "session_segment", "time_window", "cancel_hold"} {
		if !strings.Contains(scopes, wantScope) {
			t.Fatalf("expected forget scope %q clicked through in Chrome, got [%s]", wantScope, scopes)
		}
	}
	if len(winMins) == 0 || winMins[0] != 30 {
		t.Fatalf("expected time_window click to submit window_minutes=30, got %v", winMins)
	}
	if !strings.Contains(modes, "pause_without_debt") {
		t.Fatalf("expected paused_no_debt copractice button to submit pause_without_debt, got [%s]", modes)
	}
}

func TestV02HonestUXCrossStackLive(t *testing.T) {
	if _, err := exec.LookPath("wsl.exe"); err != nil {
		t.Skip("wsl.exe not available")
	}
	if err := exec.Command("wsl.exe", "-d", "Ubuntu", "-u", "root", "--", "test", "-f", "/root/nyairo-v051/components/phone/v02_honest_ux_view.py").Run(); err != nil {
		t.Skipf("/root/nyairo-v051 honest-ux route not present in WSL Ubuntu: %v", err)
	}

	pyScript := strings.Join([]string{
		"import json, shutil, sys, tempfile, threading",
		"from pathlib import Path",
		"ROOT = Path('/root/nyairo-v051')",
		"for p in (str(ROOT), str(ROOT/'components'), str(ROOT/'components/life/scripts'), str(ROOT/'components/world/scripts'), str(ROOT/'chiyo_bundle')):",
		"    sys.path.insert(0, p)",
		"import v02_representation_lease_forget as m_rlf",
		"import v02_autobiography_skill_provenance as m_asp",
		"import v02_common_ground as m_cg",
		"import v02_lived_slices_and_vd_protocols as m_ls",
		"import v02_crash_and_partial_reconciler as m_rec",
		"from components.phone import capability as pc, server as ps, service as psvc",
		"tmp_root = Path(tempfile.mkdtemp(prefix='nyairo-v02-hux-live-'))",
		"ws_root = tmp_root / 'workspace'",
		"ws_root.mkdir(parents=True, exist_ok=True)",
		"class _EmptySharing:",
		"    def listing(self, **_kw): return {'ok': True, 'status': psvc.STATUS_OK, 'data': {'shares': [], 'truncated': False}}",
		"inst = {'root': str(tmp_root), 'subject': 'subject_1', 'world_home': str(tmp_root/'world'), 'supply_socket': str(tmp_root/'run/supply.sock'), 'private_items_artifact_id': 'art:priv', 'artifact_grant_id': 'grant:hux', 'workspace_id': 'ws:hux'}",
		"svc = psvc.PhoneService(inst, environment={}, sharing=_EmptySharing())",
		"cap = pc.Capability(token='hux-cap-tok', subject='subject_1', endpoint='http://127.0.0.1:1', issued_at='2026-11-18T00:00:00+08:00')",
		"# Seed tmp_root using real Wave 1 modules",
		"m_rlf._ensure_control_ledger_locked(tmp_root)",
		"m_rlf.create_managed_artifact(tmp_root, artifact_id='art_md_1', controller_principal_ref='subject_1', subject_id='subject_1', initial_body='# 笔记\\n第一行', operation_id='op_art_1', title='工作区备忘.md', visibility='shared')",
		"m_rlf.bind_representation(tmp_root, artifact_id='art_md_1', workspace_root=ws_root, workspace_rel_path='memo.md', operation_id='op_bind_1')",
		"(ws_root / 'memo.md').write_text('# 笔记\\n外部编辑追加行', encoding='utf-8')",
		"m_rlf.observe_external_edit(tmp_root, artifact_id='art_md_1', workspace_root=ws_root, operation_id='op_obs_1')",
		"m_rlf.create_managed_artifact(tmp_root, artifact_id='art_md_priv', controller_principal_ref='subject_1', subject_id='subject_1', initial_body='# 私密\\nLEAK_PRIVATE_MD_BODY', operation_id='op_art_priv', title='LEAK_PRIVATE_MD_TITLE.md', visibility='private')",
		"m_rlf.ingest_source(tmp_root, source_id='src_turn_1', text='LEAK_RAW_UTTERANCE_SECRET', visibility='shared', topic='topic_tea', session_id='sess_live', operation_id='op_src_1', now_iso='2026-11-18T10:00:00+08:00')",
		"m_rlf.ingest_source(tmp_root, source_id='src_turn_shared_2', text='LEAK_SHARED_TOPIC_TEXT', visibility='shared', topic='topic_tea', session_id='sess_live', operation_id='op_src_1b', now_iso='2026-11-18T10:05:00+08:00')",
		"_st_f, hold_res = m_rlf.submit_forget_command(tmp_root, command_text='忘掉刚才那段 LEAK_RAW_UTTERANCE_SECRET', operation_id='op_fgt_1', recent_source_ids=['src_turn_1'], actor_side='partner', shared_with_partner=True)",
		"hold_id_1 = hold_res['hold_id']",
		"m_rlf.ingest_source(tmp_root, source_id='src_turn_2', text='LEAK_SECOND_TURN_SECRET', visibility='private', topic='topic_tea', session_id='sess_live', operation_id='op_src_2', now_iso='2026-11-18T10:10:00+08:00')",
		"_st_fp, hold_priv_res = m_rlf.submit_forget_command(tmp_root, command_text='忘掉刚才那段 LEAK_SECOND_TURN_SECRET', operation_id='op_fgt_priv', recent_source_ids=['src_turn_2'], actor_side='subject', shared_with_partner=False)",
		"hold_priv_id = hold_priv_res['hold_id']",
		"m_cg.record_ground_item(tmp_root, item_id='cg_pause_live', topic='周末安静歇会儿', summary='不设打卡负担', item_kind='copractice', requires_agreement=True)",
		"m_asp.record_autobiographical_episode(tmp_root, {'period_id': '2026-10', 'domain': 'sketch', 'title': 'LEAK_PRIVATE_PERIOD', 'summary': 'LEAK_PRIVATE_SUMMARY', 'outcome': 'abandoned', 'visibility': 'private'})",
		"m_asp.compile_period_summary(tmp_root, {'period_id': '2026-10'})",
		"m_asp.record_autobiographical_episode(tmp_root, {'period_id': '2026-11', 'domain': 'coastal', 'title': '海堤晚步记录', 'summary': '沿着防波堤散步', 'outcome': 'succeeded', 'visibility': 'shared'})",
		"m_asp.compile_period_summary(tmp_root, {'period_id': '2026-11'})",
		"m_ls.mutate_v02_lived_slices(tmp_root, {'action': 'register_copractice_routine', 'routine_id': 'cop_live_1', 'title': '傍晚慢走接力', 'cadence_mode': 'light_relay', 'frequency_per_week': 2, 'shared': True}, actor_side='subject')",
		"m_ls.mutate_v02_lived_slices(tmp_root, {'action': 'salvage_scrap_fragment', 'scrap_id': 'scrap_priv', 'source_work_id': 'work:priv', 'source_version_id': 'v1', 'source_outcome': 'unfinished', 'fragment_title': 'LEAK_PRIVATE_SCRAP', 'reusable_payload': {'secret': 'LEAK_SCRAP_PAYLOAD'}, 'applicability_tags': ['private'], 'provenance_receipt': 'rcpt:priv', 'shared': False}, actor_side='subject')",
		"m_ls.mutate_v02_lived_slices(tmp_root, {'action': 'salvage_scrap_fragment', 'scrap_id': 'scrap_pub', 'source_work_id': 'work:pub', 'source_version_id': 'v1', 'source_outcome': 'unfinished', 'fragment_title': '公开海岸色卡', 'reusable_payload': {'base': '#6E8294'}, 'applicability_tags': ['coastal'], 'provenance_receipt': 'rcpt:pub', 'shared': True}, actor_side='subject')",
		"m_ls.mutate_v02_lived_slices(tmp_root, {'action': 'register_personal_script', 'script_id': 'tool_priv', 'title': 'LEAK_PRIVATE_TOOL', 'options': [{'option_id': 'opt_1', 'label': 's1', 'used_count': 2, 'maintenance_cost': 1.0}, {'option_id': 'opt_2', 'label': 's2', 'used_count': 0, 'maintenance_cost': 1.0}], 'shared': False}, actor_side='subject')",
		"m_ls.mutate_v02_lived_slices(tmp_root, {'action': 'register_personal_script', 'script_id': 'tool_pub', 'title': '公开常用整理脚本', 'options': [{'option_id': 'opt_1', 'label': 's1', 'used_count': 2, 'maintenance_cost': 1.0}, {'option_id': 'opt_2', 'label': 's2', 'used_count': 0, 'maintenance_cost': 1.0}], 'shared': True}, actor_side='subject')",
		"rec_store = m_rec.CrashAndPartialReconcilerStore(tmp_root / 'reconciler')",
		"rec_store.initialize()",
		"rec_store.create_decision(decision_id='dec_live_1')",
		"t1_res = rec_store.tx_t1_commit_adoption_activity_action(decision_id='dec_live_1', request_id='req_live_1', logical_action_id='la_live_1')",
		"rec_store.create_action_attempt(attempt_id='att_live_1', action_id=t1_res['action_id'])",
		"rec_store.tx_t3_admit_action_result(action_id=t1_res['action_id'], attempt_id='att_live_1', outcome='UNKNOWN', receipt_kind='PROVIDER_RECEIPT', receipt_id='rcpt_unk_1')",
		"# Boot REAL PhoneHTTPServer via components.phone.server.create_server",
		"srv_closed = ps.create_server(svc, csrf_token='wsl-closed-csrf', port=0, capability=cap)",
		"closed_port = srv_closed.server_port",
		"srv_closed.server_close()",
		"srv_live = ps.create_server(svc, csrf_token='wsl-live-csrf', port=0, capability=cap)",
		"threading.Thread(target=srv_live.serve_forever, daemon=True).start()",
		"print(json.dumps({'closed_port': closed_port, 'live_port': srv_live.server_port, 'hold_id': hold_id_1, 'hold_priv': hold_priv_id}), flush=True)",
		"sys.stdin.readline()",
		"srv_live.shutdown()",
		"srv_live.server_close()",
		"shutil.rmtree(tmp_root, ignore_errors=True)",
	}, "\n")

	cmd := exec.Command("wsl.exe", "-d", "Ubuntu", "-u", "root", "--",
		"/root/nyairo-v051/vendor/hermes/.venv/bin/python", "-u", "-c", pyScript)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start WSL python live server: %v", err)
	}
	defer func() {
		_, _ = io.WriteString(stdin, "stop\n")
		_ = stdin.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			_ = cmd.Process.Kill()
		}
	}()

	rd := bufio.NewReader(stdout)
	line, err := rd.ReadString('\n')
	if err != nil {
		t.Fatalf("read WSL python ports: %v (stderr: %s)", err, stderrBuf.String())
	}
	var boot struct {
		ClosedPort int    `json:"closed_port"`
		LivePort   int    `json:"live_port"`
		HoldID     string `json:"hold_id"`
		HoldPriv   string `json:"hold_priv"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &boot); err != nil || boot.ClosedPort <= 0 || boot.LivePort <= 0 || boot.HoldID == "" || boot.HoldPriv == "" {
		t.Fatalf("invalid WSL boot json %q: %v (stderr: %s)", line, err, stderrBuf.String())
	}
	deadline := time.Now().Add(4 * time.Second)
	for !portOpen(boot.LivePort) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !portOpen(boot.LivePort) {
		t.Fatalf("live PhoneHTTPServer port %d did not open (stderr: %s)", boot.LivePort, stderrBuf.String())
	}

	// 1) Unavailable/404 checks: closed PhoneHTTPServer port + unmounted route on real PhoneHTTPServer
	dC, baseC, sessC, clientC := startAuthedTestDesktop(t, boot.ClosedPort)
	cCode, cRaw, cDoc := doAuthedDesktopReq(t, clientC, baseC, sessC, dC.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if cCode != http.StatusOK || cDoc["ok"] != false || cDoc["unavailable"] != true || cDoc["epistemic_status"] != "UNKNOWN" {
		t.Fatalf("closed PhoneHTTPServer port expected honest unavailable/UNKNOWN, got %d %s", cCode, cRaw)
	}
	unmountedResp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/phone/v02/unmounted-route", boot.LivePort))
	if err != nil {
		t.Fatalf("GET unmounted route on real PhoneHTTPServer: %v", err)
	}
	_ = unmountedResp.Body.Close()
	if unmountedResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on unmounted PhoneHTTPServer route, got %d", unmountedResp.StatusCode)
	}

	// 2) Live Go /api/v07/v02-honest-ux <-> REAL PhoneHTTPServer /api/phone/v02/honest-ux GET
	d, baseURL, sess, client := startAuthedTestDesktop(t, boot.LivePort)
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("live GET honest-ux failed: %d %s", code, raw)
	}
	for _, banned := range []string{"LEAK_", "original_text", "matched_quote", "raw_secret_text", "command_text", "2026-10", "scrap_priv", "tool_priv", "art_md_priv", boot.HoldPriv} {
		if strings.Contains(raw, banned) {
			t.Fatalf("live GET honest-ux leaked private/unshared field %q: %s", banned, raw)
		}
	}
	for _, want := range []string{"DIVERGED", "art_md_1", "工作区备忘.md", boot.HoldID, "HOLD_PENDING_SCOPE_CLARIFICATION", "cop_live_1", "cg_pause_live", "UNVERIFIED", `"perspective_redacted":true`, `"unknown_actions":0`, "2026-11", "scrap_pub", "tool_pub"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("live GET missing expected state %q: %s", want, raw)
		}
	}

	// Private hold clarify must be rejected with 403 FORBIDDEN_FORGET_CASE_SCOPE on partner route
	privCode, privRaw, privDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux",
		`{"action":"clarify_forget_scope","case_id":"`+boot.HoldPriv+`","scope_choice":"current_topic"}`)
	if privCode != http.StatusForbidden || privDoc["ok"] != false || privDoc["reason_code"] != "FORBIDDEN_FORGET_CASE_SCOPE" {
		t.Fatalf("clarify private hold expected 403 FORBIDDEN_FORGET_CASE_SCOPE, got %d %s", privCode, privRaw)
	}

	// 3) Subject-only actions blocked 403 FORBIDDEN_PARTNER_ACTION
	for _, body := range []string{
		`{"action":"explicit_import_representation","artifact_id":"art_md_1"}`,
		`{"action":"approve_pending_forget_hold","case_id":"` + boot.HoldID + `"}`,
		`{"action":"record_period_snapshot","period_id":"2026-11"}`,
		`{"action":"salvage_work_scrap","scrap_id":"scrap_pub"}`,
		`{"action":"simplify_personal_tool","script_id":"tool_pub"}`,
	} {
		sCode, sRaw, sDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux", body)
		if sCode != http.StatusForbidden || sDoc["ok"] != false || sDoc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("%s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", body, sCode, sRaw)
		}
	}

	// 4) All 4 partner POST actions -> 200 OK, write into real Python state, persist on follow-up GET
	// 4a) mark_representation_divergence_seen
	mCode, mRaw, mDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux",
		`{"action":"mark_representation_divergence_seen","artifact_id":"art_md_1","representation_state":"DIVERGED"}`)
	if mCode != http.StatusOK || mDoc["ok"] != true {
		t.Fatalf("live mark_representation_divergence_seen failed: %d %s", mCode, mRaw)
	}

	// 4b) request_forget_scope_hold (must select ONLY shared conversation sources, never private src_turn_2)
	hCode, hRaw, hDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux",
		`{"action":"request_forget_scope_hold","scope_hint":"recent_turn","target_domain":"conversation"}`)
	if hCode != http.StatusOK || hDoc["ok"] != true {
		t.Fatalf("live request_forget_scope_hold failed: %d %s", hCode, hRaw)
	}
	hData, _ := hDoc["data"].(map[string]any)
	newHoldID, _ := hData["case_id"].(string)
	if newHoldID == "" {
		newHoldID, _ = hData["hold_id"].(string)
	}
	if newHoldID == "" || newHoldID == boot.HoldID {
		t.Fatalf("expected distinct hold_id from request_forget_scope_hold, got %q (%s)", newHoldID, hRaw)
	}
	if strings.Contains(hRaw, "LEAK_") || strings.Contains(hRaw, "src_turn_2") {
		t.Fatalf("request_forget_scope_hold leaked raw/private source: %s", hRaw)
	}

	// 4c) clarify_forget_scope across all 4 scopes (expand current_topic -> session_segment -> time_window -> narrow last_turn)
	for _, clarBody := range []string{
		`{"action":"clarify_forget_scope","case_id":"` + boot.HoldID + `","scope_choice":"current_topic"}`,
		`{"action":"clarify_forget_scope","case_id":"` + newHoldID + `","scope_choice":"session_segment"}`,
		`{"action":"clarify_forget_scope","case_id":"` + newHoldID + `","scope_choice":"time_window","window_minutes":30}`,
		`{"action":"clarify_forget_scope","case_id":"` + newHoldID + `","scope_choice":"last_turn"}`,
	} {
		clCode, clRaw, clDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux", clarBody)
		if clCode != http.StatusOK || clDoc["ok"] != true || strings.Contains(clRaw, "src_turn_2") {
			t.Fatalf("live clarify_forget_scope (%s) failed or leaked private source: %d %s", clarBody, clCode, clRaw)
		}
	}

	// 4d) confirm_rescaled_copractice against real v02_lived_slices_and_vd_protocols + v02_common_ground ("paused_no_debt" -> 0 frequency/participation)
	pCode, pRaw, pDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux",
		`{"action":"confirm_rescaled_copractice","practice_id":"cop_live_1","scale_mode":"light_relay","confirmed":true}`)
	if pCode != http.StatusOK || pDoc["ok"] != true {
		t.Fatalf("live confirm_rescaled_copractice failed: %d %s", pCode, pRaw)
	}
	p2Code, p2Raw, p2Doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-honest-ux",
		`{"action":"confirm_rescaled_copractice","practice_id":"cg_pause_live","scale_mode":"paused_no_debt","confirmed":true}`)
	if p2Code != http.StatusOK || p2Doc["ok"] != true {
		t.Fatalf("live confirm_rescaled_copractice (common ground paused_no_debt) failed: %d %s", p2Code, p2Raw)
	}
	p2Data, _ := p2Doc["data"].(map[string]any)
	if freq, _ := p2Data["frequency_per_week"].(float64); freq != 0.0 {
		t.Fatalf("expected paused_no_debt frequency_per_week=0.0, got %+v (%s)", p2Data["frequency_per_week"], p2Raw)
	}
	if part, _ := p2Data["participation_scale"].(float64); part != 0.0 {
		t.Fatalf("expected paused_no_debt participation_scale=0.0, got %+v (%s)", p2Data["participation_scale"], p2Raw)
	}

	// 5) Follow-up GET confirms all 4 partner POST mutations persisted in real Python state
	fCode, fRaw, fDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if fCode != http.StatusOK || fDoc["ok"] != true {
		t.Fatalf("final live GET failed: %d %s", fCode, fRaw)
	}
	for _, banned := range []string{"LEAK_", "original_text", "matched_quote", "raw_secret_text", boot.HoldPriv} {
		if strings.Contains(fRaw, banned) {
			t.Fatalf("final live GET leaked %q: %s", banned, fRaw)
		}
	}
	for _, want := range []string{`"divergence_seen":true`, `"partner_confirmed":true`, "RETRACTED_ONLY", newHoldID, "pause_without_debt"} {
		if !strings.Contains(fRaw, want) {
			t.Fatalf("final live GET missing persisted state %q: %s", want, fRaw)
		}
	}
}

func TestV02HonestUXStep12ScrapsToolsPeriodsAndChatlessSync(t *testing.T) {
	// 1. Verify v02-honest-ux.js mounts scraps/personal_tools/periods cards and emits chatless sync event
	jsBytes, err := os.ReadFile(filepath.Join("web", "js", "v02-honest-ux.js"))
	if err != nil {
		t.Fatalf("read v02-honest-ux.js: %v", err)
	}
	jsTxt := string(jsBytes)
	for _, marker := range []string{
		`renderCraftAndToolsCard`,
		`renderPeriodsSnapshotCard`,
		`data-hux-part="scraps-tools-card"`,
		`data-hux-part="periods-card"`,
		`nyairo:v02-chatless-mode-changed`,
		`FORGET_NO_ELIGIBLE_CANDIDATES`,
	} {
		if !strings.Contains(jsTxt, marker) {
			t.Fatalf("v02-honest-ux.js missing Step 1/2 marker %q", marker)
		}
	}

	// 2. Verify web/index.html syncs dual chatless toggle, binds v02PaletteWorkSelect -> work_id, and unifies quiet hours
	htmlBytes, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	htmlTxt := string(htmlBytes)
	for _, marker := range []string{
		`nyairo:v02-chatless-mode-changed`,
		`palettePayload.work_id = workId`,
		`id="v03QuietStart" value="23:30"`,
		`id="v03QuietEnd" value="07:30"`,
		`id="fQuietStart" value="23:30"`,
		`id="fQuietEnd" value="07:30"`,
	} {
		if !strings.Contains(htmlTxt, marker) {
			t.Fatalf("web/index.html missing Step 1/2 wiring marker %q", marker)
		}
	}

	// 3. Verify /api/v07/v02-crossmodal forwards optional work_id on analyze_image_palette
	var (
		mu        sync.Mutex
		gotWorkID string
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"step12-cm-csrf"}`))
		case "/api/phone/v02/crossmodal":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotWorkID, _ = body["work_id"].(string)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"data":{"palette_studies":[{"study_id":"ps_1","linked_work_id":"work_demo_01"}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false}`))
		}
	}))
	defer mockDay.Close()
	u, _ := url.Parse(mockDay.URL)
	dayPort, _ := strconv.Atoi(u.Port())

	d, base, sess, client := startAuthedTestDesktop(t, dayPort)
	code, raw, doc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-crossmodal",
		`{"action":"analyze_image_palette","title":"试色绑定作品","album_id":"alb_01","work_id":"work_demo_01"}`)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("POST /api/v07/v02-crossmodal analyze_image_palette failed: %d %s", code, raw)
	}
	mu.Lock()
	forwarded := gotWorkID
	mu.Unlock()
	if forwarded != "work_demo_01" {
		t.Fatalf("expected work_id=work_demo_01 forwarded to upstream crossmodal, got %q", forwarded)
	}
}
