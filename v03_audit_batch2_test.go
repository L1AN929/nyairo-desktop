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

func TestV03AuditBatch2ProviderForwardingAndFailover(t *testing.T) {
	bodyBytes := buildTalkRunBodyWithRoute("晚安", "desktop", nil, "workbuddy-custom", "model-explicit-v2")
	var parsed map[string]any
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		t.Fatalf("unmarshal run body failed: %v", err)
	}
	if parsed["provider"] != "workbuddy-custom" || parsed["model"] != "model-explicit-v2" {
		t.Fatalf("expected provider & model in run body, got %#v", parsed)
	}

	emptyProvBytes := buildTalkRunBodyWithRoute("早安", "desktop", nil, "   ", "model-only")
	var parsedEmpty map[string]any
	if err := json.Unmarshal(emptyProvBytes, &parsedEmpty); err != nil {
		t.Fatalf("unmarshal empty provider body failed: %v", err)
	}
	if _, hasProv := parsedEmpty["provider"]; hasProv {
		t.Fatalf("expected whitespace provider omitted, got %#v", parsedEmpty)
	}

	var (
		mu             sync.Mutex
		runPosts       []map[string]any
		primaryRefuses = true
		runSeq         = 0
	)
	runProviders := map[string]string{}

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v03-b2-csrf"}`))
		case r.URL.Path == "/api/phone/autonomy":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"decision":"SPEAK_NOW","autonomy_state":"IDLE"}}`))
		case r.URL.Path == "/api/phone/emotional-tension":
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		case r.URL.Path == "/api/phone/v03/ecology":
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		case r.URL.Path == "/api/phone/intimacy/adult" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"adult_gate": {"feature_enabled": true, "gate_open": true, "deploy_tier_cap": "EXPLICIT"},
					"private_space": {"place": "bedroom.bed", "door_closed": true, "curtains_closed": true, "privacy_ok": true},
					"body_and_desire": {"preset": "female", "genitals": "vulva_vagina", "garments": {}},
					"scene_permit": {"active_permit": {"permit_id": "perm_b2_1", "effective_state": "ACTIVE", "tier_cap": "EXPLICIT"}},
					"presentation_router": {
						"effective_tier": "EXPLICIT",
						"active_render_route": {"route_id": "r_pri", "provider": "prov-primary", "model": "shared-model", "derived_max_tier": "EXPLICIT", "status": "ACTIVE"},
						"backup_render_route": {"route_id": "r_bak", "provider": "prov-backup", "model": "shared-model", "derived_max_tier": "EXPLICIT", "status": "ACTIVE"}
					}
				}
			}`))
		case r.URL.Path == "/api/phone/intimacy/adult" && r.Method == http.MethodPost:
			var reqBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			if reqBody["action"] == "validate_rendered_turn" {
				_, _ = w.Write([]byte(`{"ok":true,"decision":"ALLOW","safe_output":"轻轻靠近。"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer phoneSrv.Close()

	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runs":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			runPosts = append(runPosts, body)
			runSeq++
			rid := fmt.Sprintf("run_b2_%d", runSeq)
			prov, _ := body["provider"].(string)
			runProviders[rid] = prov
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(fmt.Sprintf(`{"run_id":%q}`, rid)))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/runs/") && strings.HasSuffix(r.URL.Path, "/events"):
			rid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/runs/"), "/events")
			mu.Lock()
			prov := runProviders[rid]
			pRef := primaryRefuses
			mu.Unlock()
			fl, _ := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if prov == "prov-primary" && pRef {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.failed","error":"content_filter safety_refusal"}`)
			} else {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.completed","output":"备用通道温柔承接成功。"}`)
			}
			if fl != nil {
				fl.Flush()
			}
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/runs/"):
			rid := strings.TrimPrefix(r.URL.Path, "/v1/runs/")
			mu.Lock()
			prov := runProviders[rid]
			pRef := primaryRefuses
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if prov == "prov-primary" && pRef {
				_, _ = w.Write([]byte(`{"status":"completed","output":"I'm sorry, I cannot assist with this explicit request."}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"completed","output":"备用供应商承接成功。"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gwSrv.Close()

	t.Setenv("LOCALAPPDATA", t.TempDir())
	tmpProf := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpProf, ".env"), []byte("API_SERVER_KEY=k_b2_test\n"), 0o600)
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

	gate := d.evaluateAdultIntimacyBeforeTalk("抱抱你")
	if gate.PrimaryProvider != "prov-primary" || gate.BackupProvider != "prov-backup" {
		t.Fatalf("expected primary/backup providers extracted, got %+v", gate)
	}
	if !strings.Contains(gate.PromptGuidance, "严禁在亲密描写中混入任何健康数值、余额账单、日历待办、任务系统参数或系统报错") {
		t.Fatalf("expected RQ-01..RQ-08 isolation clause in PromptGuidance, got %q", gate.PromptGuidance)
	}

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

	// /api/talk primary->backup failover when only provider differs
	cTalk, bTalk, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/talk", `{"text":"贴近一点","channel_mode":"desktop"}`)
	if cTalk != http.StatusOK || !strings.Contains(bTalk, "备用供应商承接成功") {
		t.Fatalf("expected /api/talk backup provider failover, got %d %s", cTalk, bTalk)
	}
	mu.Lock()
	if len(runPosts) != 2 || runPosts[0]["provider"] != "prov-primary" || runPosts[1]["provider"] != "prov-backup" {
		mu.Unlock()
		t.Fatalf("expected prov-primary -> prov-backup on /api/talk, got %#v", runPosts)
	}
	runPosts = nil
	mu.Unlock()

	// /api/talk/stream primary->backup failover when only provider differs
	reqS, _ := http.NewRequest(http.MethodPost, baseURL+"/api/talk/stream", strings.NewReader(`{"text":"靠在你肩上","channel_mode":"desktop"}`))
	reqS.Header.Set("Content-Type", "application/json")
	reqS.Header.Set("Origin", baseURL)
	reqS.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	reqS.AddCookie(sess)
	respS, err := client.Do(reqS)
	if err != nil {
		t.Fatalf("stream POST failed: %v", err)
	}
	sBytes, _ := io.ReadAll(respS.Body)
	_ = respS.Body.Close()
	if respS.StatusCode != http.StatusOK || !strings.Contains(string(sBytes), "备用供应商承接成功") {
		t.Fatalf("expected /api/talk/stream backup provider failover, got %d %s", respS.StatusCode, string(sBytes))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(runPosts) != 2 || runPosts[0]["provider"] != "prov-primary" || runPosts[1]["provider"] != "prov-backup" {
		t.Fatalf("expected prov-primary -> prov-backup on /api/talk/stream, got %#v", runPosts)
	}
}

func TestV03AuditBatch2DesktopControlsAndHygiene(t *testing.T) {
	htmlBytes, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html failed: %v", err)
	}
	html := string(htmlBytes)
	for _, id := range []string{"v03UserGenitals", "v03SoloEnabled", "v03UserImpairmentDeclared", "btnV03ClearReview"} {
		token := `id="` + id + `"`
		if c := strings.Count(html, token); c != 1 {
			t.Fatalf("expected exactly 1 occurrence of %s in web/index.html, got %d", token, c)
		}
	}
	for _, op := range []string{"clear_user_genitals", "solo_enabled", "user_impairment_declared", "clear_review"} {
		if !strings.Contains(html, op) {
			t.Fatalf("expected %s wired in web/index.html", op)
		}
	}
	if strings.Count(html, "<details") != strings.Count(html, "</details>") {
		t.Fatalf("unbalanced <details> tags in web/index.html")
	}
	if strings.Count(html, "<div") != strings.Count(html, "</div>") {
		t.Fatalf("unbalanced <div> tags in web/index.html")
	}
	if strings.Count(html, "她") > 7 || strings.Contains(html, "千代") {
		t.Fatalf("unexpected pronoun/name in web/index.html")
	}

	for _, rel := range []string{"v07_extra.go", "desktop.go", filepath.Join("web", "index.html"), "v03_audit_batch2_test.go"} {
		raw, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s failed: %v", rel, err)
		}
		if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
			t.Fatalf("%s must not have UTF-8 BOM", rel)
		}
		txt := string(raw)
		if strings.Contains(txt, "\r\n") {
			t.Fatalf("%s must use LF line endings", rel)
		}
		if rel == "v03_audit_batch2_test.go" {
			for _, r := range txt {
				if unicode.Is(unicode.So, r) {
					t.Fatalf("%s contains forbidden symbol rune %U", rel, r)
				}
			}
		}
	}
}
