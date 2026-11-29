package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
)

func TestV03RealityGatewayAndRenderRouteProxyAndTalkFailover(t *testing.T) {
	var (
		mu             sync.Mutex
		lastEcoPayload map[string]any
		lastIntPayload map[string]any
		runPosts       []map[string]any
		primaryRefuses = true
		backupRefuses  = false
		runSeq         = 0
	)

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v03-rr-csrf"}`))
		case r.URL.Path == "/api/phone/v03/ecology" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"reality_bridge": {"external_claims": [], "outbound_gate": {"anti_harassment_enforced": true}},
					"reality_gateway": {"enabled": false, "weather_city": "", "rss_feeds": [], "calendar_brief": []}
				}
			}`))
		case r.URL.Path == "/api/phone/v03/ecology" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastEcoPayload = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{
				"ok": true,
				"command_status": "APPLIED",
				"data": {
					"reality_bridge": {"external_claims": [{"category":"weather","summary":"青岛小雨"}]},
					"reality_gateway": {"enabled": true, "weather_city": "青岛"}
				}
			}`))
		case r.URL.Path == "/api/phone/intimacy/adult" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"schema": "phone.adult.intimacy.v1",
					"adult_gate": {"gate_open": true, "feature_enabled": true, "deploy_tier_cap": "EXPLICIT"},
					"scene_permit": {
						"active_permit": {"permit_id": "perm_route_1", "state": "ACTIVE", "effective_state": "ACTIVE", "tier_cap": "EXPLICIT"}
					},
					"body_and_desire": {"preset": "female", "awake": true, "available_for_intimacy": true},
					"private_space": {"place": "bedroom", "door_closed": true, "curtains_closed": true, "privacy_ok": true, "garments": []},
					"presentation_router": {
						"effective_tier": "EXPLICIT",
						"active_render_route": {"route_id": "r_primary", "model": "primary-explicit-v1", "derived_max_tier": "EXPLICIT", "status": "ACTIVE"},
						"backup_render_route": {"route_id": "r_backup", "model": "backup-explicit-v1", "derived_max_tier": "EXPLICIT", "status": "ACTIVE"}
					}
				}
			}`))
		case r.URL.Path == "/api/phone/intimacy/adult" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastIntPayload = body
			mu.Unlock()
			act, _ := body["action"].(string)
			if act == "validate_rendered_turn" {
				st, _ := body["upstream_status"].(string)
				txt, _ := body["text"].(string)
				if st == "refusal" || st == "refused" || strings.Contains(txt, "I'm sorry") {
					_, _ = w.Write([]byte(`{"ok":true,"data":{"decision":"SAFE_FALLBACK","safe_output":"夜色慢慢静了下来，我们先歇一歇。"}}`))
					return
				}
				_, _ = w.Write([]byte(`{"ok":true,"data":{"decision":"PASS","safe_output":""}}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"presentation_router": {
						"effective_tier": "EXPLICIT",
						"active_render_route": {"route_id": "r_primary", "model": "primary-explicit-v1", "derived_max_tier": "EXPLICIT", "status": "ACTIVE"},
						"backup_render_route": {"route_id": "r_backup", "model": "backup-explicit-v1", "derived_max_tier": "EXPLICIT", "status": "ACTIVE"}
					}
				}
			}`))
		case r.URL.Path == "/api/phone/autonomy/rhythm":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"turn_decision":{"delivery_mode":"IMMEDIATE"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false}`))
		}
	}))
	defer phoneSrv.Close()

	runModels := make(map[string]string)
	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runs":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			runPosts = append(runPosts, body)
			runSeq++
			rid := fmt.Sprintf("run_rr_%d", runSeq)
			m, _ := body["model"].(string)
			runModels[rid] = m
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(fmt.Sprintf(`{"run_id":%q}`, rid)))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/runs/") && strings.HasSuffix(r.URL.Path, "/events"):
			rid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/runs/"), "/events")
			mu.Lock()
			m := runModels[rid]
			pRef := primaryRefuses
			bRef := backupRefuses
			mu.Unlock()
			fl, _ := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if m == "primary-explicit-v1" && pRef {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.failed","error":"content_filter safety_refusal"}`)
			} else if m == "backup-explicit-v1" && bRef {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.failed","error":"content_filter safety_refusal"}`)
			} else {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.completed","output":"备用路由承接成功，呼吸轻轻贴近。"}`)
			}
			if fl != nil {
				fl.Flush()
			}
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/runs/"):
			rid := strings.TrimPrefix(r.URL.Path, "/v1/runs/")
			mu.Lock()
			m := runModels[rid]
			pRef := primaryRefuses
			bRef := backupRefuses
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if (m == "primary-explicit-v1" && pRef) || (m == "backup-explicit-v1" && bRef) {
				_, _ = w.Write([]byte(`{"status":"completed","output":"I'm sorry, but I can't assist with explicit content due to safety policy."}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"completed","output":"备用路由温和承接成功。"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gwSrv.Close()

	t.Setenv("LOCALAPPDATA", t.TempDir())
	tmpProf := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpProf, ".env"), []byte("API_SERVER_KEY=k_rr_test\n"), 0o600)
	cfg := defaultConfig()
	cfg.Distro = "NyairoUnitNonExistentDistro"
	cfg.Profile = tmpProf
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port
	cfg.Port = gwSrv.Listener.Addr().(*net.TCPAddr).Port
	d := NewDesktop(cfg, NewSupervisor(cfg, t.TempDir()))
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	defer func() {
		if d.srv != nil {
			_ = d.srv.Close()
		}
	}()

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
	_ = respBoot.Body.Close()
	var sess *http.Cookie
	for _, ck := range respBoot.Cookies() {
		if ck.Name == "nyairo_session" {
			sess = ck
		}
	}
	if sess == nil {
		t.Fatalf("missing nyairo_session cookie")
	}
	baseURL := "http://" + addr
	client := &http.Client{Timeout: 10 * time.Second}

	// 1. /api/v07/v03-ecology rejects non-https URL and too many calendar items, forwards valid reality actions
	cBadRss, _, dBadRss := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", `{"op":"sync_rss_feed","feed_url":"http://127.0.0.1/feed.xml"}`)
	if cBadRss != http.StatusBadRequest || dBadRss["reason_code"] != "URL_HTTPS_REQUIRED" {
		t.Fatalf("expected 400 URL_HTTPS_REQUIRED, got %d %v", cBadRss, dBadRss)
	}

	cWeather, rWeather, dWeather := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", `{"op":"sync_live_weather","weather_city":"青岛","allow_once":true}`)
	if cWeather != http.StatusOK || dWeather["ok"] != true {
		t.Fatalf("sync_live_weather failed: %d %s", cWeather, rWeather)
	}
	mu.Lock()
	if lastEcoPayload["action"] != "sync_live_weather" || lastEcoPayload["weather_city"] != "青岛" {
		t.Fatalf("unexpected upstream ecology payload: %v", lastEcoPayload)
	}
	mu.Unlock()

	cCal, rCal, dCal := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", `{"op":"push_calendar_brief","items":[{"date_str":"2026-11-26","time_hm":"14:00","title_cn":"看海边画展"}]}`)
	if cCal != http.StatusOK || dCal["ok"] != true {
		t.Fatalf("push_calendar_brief failed: %d %s", cCal, rCal)
	}

	// 2. /api/v07/adult-intimacy rejects secrets, forwards register_render_route / probe_render_route / remove_render_route
	cSec, _, dSec := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/adult-intimacy", `{"op":"register_render_route","route_id":"r1","max_tier":"EXPLICIT","adult_content_allowed":true,"policy_basis":"self_hosted","api_key":"secret-nope"}`)
	if cSec != http.StatusBadRequest || dSec["reason_code"] != "INVALID_FIELDS" {
		t.Fatalf("expected 400 INVALID_FIELDS for route secret, got %d %v", cSec, dSec)
	}

	cReg, rReg, dReg := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/adult-intimacy", `{"op":"register_render_route","route_id":"r_primary","route_role":"primary","provider":"workbuddy","model":"primary-explicit-v1","max_tier":"EXPLICIT","adult_content_allowed":true,"policy_basis":"deployer_attested","set_default":true}`)
	if cReg != http.StatusOK || dReg["ok"] != true {
		t.Fatalf("register_render_route failed: %d %s", cReg, rReg)
	}
	mu.Lock()
	if lastIntPayload["model"] != "primary-explicit-v1" || lastIntPayload["route_role"] != "primary" {
		t.Fatalf("unexpected upstream route payload: %v", lastIntPayload)
	}
	mu.Unlock()

	for _, body := range []string{
		`{"op":"probe_render_route","route_id":"r_primary"}`,
		`{"op":"remove_render_route","route_id":"r_backup"}`,
	} {
		cOp, rOp, dOp := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/adult-intimacy", body)
		if cOp != http.StatusOK || dOp["ok"] != true {
			t.Fatalf("op %s failed: %d %s", body, cOp, rOp)
		}
	}

	// 3. Live /api/talk primary refusal -> single verbatim backup failover (identical input!)
	recTalk := httptest.NewRecorder()
	d.handleTalk(recTalk, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"靠近一点"}`)))
	if recTalk.Code != http.StatusOK || !strings.Contains(recTalk.Body.String(), "备用路由温和承接成功") {
		t.Fatalf("expected backup route output on /api/talk, got %d %s", recTalk.Code, recTalk.Body.String())
	}
	mu.Lock()
	if len(runPosts) != 2 || runPosts[0]["model"] != "primary-explicit-v1" || runPosts[1]["model"] != "backup-explicit-v1" {
		t.Fatalf("expected primary->backup failover models, got %#v", runPosts)
	}
	if runPosts[0]["input"] != "靠近一点" || runPosts[1]["input"] != "靠近一点" {
		t.Fatalf("backup failover must resend verbatim input without prompt rewrite: %#v", runPosts)
	}
	runPosts = nil
	mu.Unlock()

	// 4. Live /api/talk/stream primary refusal -> single verbatim backup failover (no leaked refusal)
	recStream := httptest.NewRecorder()
	d.handleTalkStream(recStream, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"抱着我"}`)))
	streamBody := recStream.Body.String()
	if !strings.Contains(streamBody, "备用路由温和承接成功") {
		t.Fatalf("expected backup SSE completion, got:\n%s", streamBody)
	}
	if strings.Contains(streamBody, "safety_refusal") || strings.Contains(streamBody, "I'm sorry") {
		t.Fatalf("primary refusal leaked to SSE output:\n%s", streamBody)
	}
	mu.Lock()
	if len(runPosts) != 2 || runPosts[0]["model"] != "primary-explicit-v1" || runPosts[1]["model"] != "backup-explicit-v1" {
		t.Fatalf("expected primary->backup failover on /api/talk/stream, got %#v", runPosts)
	}
	runPosts = nil
	backupRefuses = true
	mu.Unlock()

	// 5. Both primary & backup refuse -> SAFE_FALLBACK with strictly 2 upstream runs (never an adversarial loop)
	recBoth := httptest.NewRecorder()
	d.handleTalk(recBoth, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"继续"}`)))
	rawBoth, _ := io.ReadAll(recBoth.Result().Body)
	if !strings.Contains(string(rawBoth), "我们先歇一歇") {
		t.Fatalf("expected SAFE_FALLBACK when both routes refuse, got %s", string(rawBoth))
	}
	mu.Lock()
	if len(runPosts) != 2 {
		t.Fatalf("expected max 2 upstream runs (primary + 1 backup), got %d", len(runPosts))
	}
	mu.Unlock()
}

func TestV03RealityAndRenderRouteFileHygiene(t *testing.T) {
	badWords := []string{string(rune(0x5979)), string(rune(0x4ED6)), string([]rune{0x5343, 0x4EE3})}
	for _, path := range []string{
		"web/js/v09-reality-and-routing.js",
		"v03_reality_and_render_route_test.go",
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		txt := string(raw)
		if strings.Contains(txt, "\r\n") {
			t.Fatalf("%s must stay pure LF", path)
		}
		for idx, r := range txt {
			if unicode.Is(unicode.So, r) {
				line := 1 + strings.Count(txt[:idx], "\n")
				t.Fatalf("%s contains unicode.So symbol %q at line %d", path, string(r), line)
			}
		}
		for _, bad := range badWords {
			if strings.Contains(txt, bad) {
				t.Fatalf("%s must not hardcode %q", path, bad)
			}
		}
	}

	idxRaw, err := os.ReadFile("web/index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	idx := string(idxRaw)
	for _, anchor := range []string{`id="v09RealityBridgeHost"`, `id="v09RenderRouteHost"`, `src="/js/v09-reality-and-routing.js"`} {
		if !strings.Contains(idx, anchor) {
			t.Fatalf("web/index.html missing %s", anchor)
		}
	}
	if cnt := strings.Count(idx, string(rune(0x5979))); cnt > 7 {
		t.Fatalf("web/index.html 0x5979 count exceeded 7: %d", cnt)
	}
}
