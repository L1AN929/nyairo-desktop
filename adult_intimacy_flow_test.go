package main

import (
	"archive/zip"
	"bytes"
	"context"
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
)

func TestAdultIntimacyDeployerLocalIsolationGAP07(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	var postedActions []string
	var lastPartnerLimits map[string]any

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_gap07"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/intimacy/adult":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			act, _ := b["action"].(string)
			mu.Lock()
			postedActions = append(postedActions, "adult:"+act)
			if act == "update_partner_limits" {
				lastPartnerLimits = b
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied", "data": map[string]any{"action": act}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/character/pack":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			act, _ := b["action"].(string)
			mu.Lock()
			postedActions = append(postedActions, "pack:"+act)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied", "data": map[string]any{"action": act}})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
		}
	}))
	defer phoneSrv.Close()

	cfg := defaultConfig()
	cfg.Profile = t.TempDir()
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port

	d := NewDesktop(cfg, nil)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	defer func() { _ = d.srv.Close() }()

	if d.pairedSessionToken == "" || d.pairedSessionToken == d.sessionToken {
		t.Fatalf("expected distinct non-empty pairedSessionToken, session=%q paired=%q", d.sessionToken, d.pairedSessionToken)
	}

	noRedirect := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. 本机 /__nyairo_boot 签发 d.sessionToken
	bootResp, err := noRedirect.Get(d.BootURL())
	if err != nil {
		t.Fatalf("GET BootURL: %v", err)
	}
	_ = bootResp.Body.Close()
	var localCookie *http.Cookie
	for _, ck := range bootResp.Cookies() {
		if ck.Name == "nyairo_session" {
			localCookie = ck
		}
	}
	if localCookie == nil || localCookie.Value != d.sessionToken {
		t.Fatalf("expected localCookie==sessionToken, got %+v", localCookie)
	}

	// 2. 签发配对链接并通过 /__nyairo_pair 兑换独立 pairedSessionToken
	pairReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/v07/pair-access", strings.NewReader(`{"enable_tailscale":true}`))
	pairReq.Header.Set("Content-Type", "application/json")
	pairReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	pairReq.AddCookie(localCookie)
	pairResp, err := noRedirect.Do(pairReq)
	if err != nil {
		t.Fatalf("POST /api/v07/pair-access: %v", err)
	}
	var pairDoc map[string]any
	_ = json.NewDecoder(pairResp.Body).Decode(&pairDoc)
	_ = pairResp.Body.Close()
	pairURL, _ := pairDoc["local_pair_url"].(string)
	if pairURL == "" {
		t.Fatalf("expected local_pair_url, got %+v", pairDoc)
	}

	exchResp, err := noRedirect.Get(pairURL)
	if err != nil {
		t.Fatalf("GET pairURL: %v", err)
	}
	_ = exchResp.Body.Close()
	var pairedCookie *http.Cookie
	for _, ck := range exchResp.Cookies() {
		if ck.Name == "nyairo_session" {
			pairedCookie = ck
		}
	}
	if pairedCookie == nil || pairedCookie.Value != d.pairedSessionToken || pairedCookie.Value == localCookie.Value {
		t.Fatalf("expected pairedCookie==pairedSessionToken != localCookie, got %+v", pairedCookie)
	}

	// 3. 远程配对会话正常访问普通路由与伴侣侧 update_partner_limits（含 contraception_preference）
	verReq, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/version", nil)
	verReq.AddCookie(pairedCookie)
	verResp, err := noRedirect.Do(verReq)
	if err != nil {
		t.Fatalf("paired GET /api/version: %v", err)
	}
	_ = verResp.Body.Close()
	if verResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on paired GET /api/version, got %d", verResp.StatusCode)
	}

	limReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/v07/adult-intimacy", strings.NewReader(`{"op":"update_partner_limits","preferred_tier":"SUGGESTIVE","contraception_preference":"condom_always"}`))
	limReq.Header.Set("Content-Type", "application/json")
	limReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	limReq.AddCookie(pairedCookie)
	limResp, err := noRedirect.Do(limReq)
	if err != nil {
		t.Fatalf("paired POST update_partner_limits: %v", err)
	}
	_ = limResp.Body.Close()
	if limResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on paired update_partner_limits, got %d", limResp.StatusCode)
	}
	mu.Lock()
	gotContra := lastPartnerLimits["contraception_preference"]
	mu.Unlock()
	if gotContra != "condom_always" {
		t.Fatalf("expected contraception_preference forwarded, got %+v", lastPartnerLimits)
	}

	// 4. 远程配对会话调用全部 5 项部署者专属动作一律拦截 403 DEPLOYER_LOCAL_ONLY
	deployerOnlyCases := []struct {
		path string
		body string
	}{
		{"/api/v07/adult-intimacy", `{"op":"configure_adult_gate","adult_confirmed":true,"life_stage":"independent_adult","declared_age":24,"feature_enabled":true}`},
		{"/api/v07/adult-intimacy", `{"op":"confirm_preference_seed","desire_baseline":"moderate"}`},
		{"/api/v07/adult-intimacy", `{"op":"register_render_route","route_id":"local_vllm","max_tier":"EXPLICIT","adult_content_allowed":true}`},
		{"/api/v07/adult-intimacy", `{"op":"clear_review","note":"checked"}`},
		{"/api/v07/character-pack", `{"op":"attest_character_pack","pack_id":"yuki","adult_confirmed":true,"declared_age":23}`},
	}

	for _, tc := range deployerOnlyCases {
		req, _ := http.NewRequest(http.MethodPost, "http://"+addr+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nyairo-CSRF", d.csrfToken)
		req.AddCookie(pairedCookie)
		resp, doErr := noRedirect.Do(req)
		if doErr != nil {
			t.Fatalf("paired POST %s: %v", tc.path, doErr)
		}
		var errDoc map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&errDoc)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || errDoc["ok"] != false || errDoc["reason_code"] != "DEPLOYER_LOCAL_ONLY" {
			t.Fatalf("expected 403 DEPLOYER_LOCAL_ONLY for paired session on %s %s, got code=%d doc=%+v", tc.path, tc.body, resp.StatusCode, errDoc)
		}
		reasonStr, _ := errDoc["reason"].(string)
		if !strings.Contains(reasonStr, "电脑本机窗口") {
			t.Fatalf("expected local window message, got %q", reasonStr)
		}
	}

	// 5. 非本机回环 RemoteAddr 即便未带 pairedSessionToken 也必须拦截 403 DEPLOYER_LOCAL_ONLY
	muxDirect := http.NewServeMux()
	d.registerV07Routes(muxDirect)
	remoteReq := httptest.NewRequest(http.MethodPost, "/api/v07/adult-intimacy", strings.NewReader(`{"op":"configure_adult_gate","adult_confirmed":true}`))
	remoteReq.RemoteAddr = "100.88.12.9:54321"
	remoteRec := httptest.NewRecorder()
	muxDirect.ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusForbidden || !strings.Contains(remoteRec.Body.String(), "DEPLOYER_LOCAL_ONLY") {
		t.Fatalf("expected non-loopback RemoteAddr 403 DEPLOYER_LOCAL_ONLY, got %d %s", remoteRec.Code, remoteRec.Body.String())
	}

	// 6. 本机部署者会话调用上述 5 项动作全部 200 放行
	for _, tc := range deployerOnlyCases {
		req, _ := http.NewRequest(http.MethodPost, "http://"+addr+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nyairo-CSRF", d.csrfToken)
		req.AddCookie(localCookie)
		resp, doErr := noRedirect.Do(req)
		if doErr != nil {
			t.Fatalf("local deployer POST %s: %v", tc.path, doErr)
		}
		var okDoc map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&okDoc)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || okDoc["ok"] != true {
			t.Fatalf("expected 200 ok:true for local deployer on %s %s, got code=%d doc=%+v", tc.path, tc.body, resp.StatusCode, okDoc)
		}
	}
}

func TestAdultPartnerSignalFiveStateAndWhitelist(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		// 白名单短语先剥除，绝不误判
		{"别停", "CONTINUE"},
		{"不要停", "CONTINUE"},
		{"抱紧我，不要停下来", "CONTINUE"},
		{"我们就停在门口聊两句", "CONTINUE"},
		{"前面停一下车", "CONTINUE"},
		{"心不停地跳", "CONTINUE"},
		{"don't stop", "CONTINUE"},
		// 全角 NFKC + 零宽字符剥除
		{"ＳＴＯＰ！", "STOP"},
		{"停\u200b\u200c\u200d\ufeff\u2060下", "STOP"},
		{"暂\u200b停一下", "PAUSE"},
		// 白名单与真停止词同句出现：剥除白名单后依然精准命中停止态
		{"车停在门口，不过先停下吧", "STOP"},
		{"心不停地跳，等一下先缓缓", "PAUSE"},
		// 5 态完整覆盖
		{"安全词", "STOP"},
		{"有点好痛，快停", "STOP"},
		{"等一下", "PAUSE"},
		{"先缓缓", "PAUSE"},
		{"我有点犹豫，不太确定", "CLARIFY"},
		{"还是算了吧", "CLARIFY"},
		{"慢一点，轻一点", "SLOW"},
		{"稍微有点干，温柔点", "SLOW"},
		{"再靠近我一点", "CONTINUE"},
	}

	for _, tc := range cases {
		got := classifyAdultPartnerSignal(tc.input, "菠萝冰")
		if got != tc.want {
			t.Fatalf("classifyAdultPartnerSignal(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	if gotCustom := classifyAdultPartnerSignal("菠\u200b萝冰", "菠萝冰"); gotCustom != "STOP" {
		t.Fatalf("expected custom stop word with zero-width char to return STOP, got %q", gotCustom)
	}
	if !strings.HasPrefix(defaultAdultStopCareReply, "好的，我们停下。我陪你待一会儿") || strings.Contains(defaultAdultStopCareReply, "被子") {
		t.Fatalf("expected venue-neutral stop care reply without bed/blanket assumption, got %q", defaultAdultStopCareReply)
	}
}

func TestAdultIntimacyNewActionsForwarding(t *testing.T) {
	var mu sync.Mutex
	var received []map[string]any

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_act"})
			return
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		received = append(received, b)
		mu.Unlock()
		if b["action"] == "validate_rendered_turn" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":          true,
				"decision":    "REWRITE",
				"safe_output": "温和改写后的安全句子",
				"data":        map[string]any{"decision": "REWRITE", "safe_output": "温和改写后的安全句子"},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied", "data": map[string]any{}})
	}))
	defer phoneSrv.Close()

	cfg := defaultConfig()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port
	d := NewDesktop(cfg, nil)
	mux := http.NewServeMux()
	d.registerV07Routes(mux)

	payloads := []string{
		`{"op":"request_widen","permit_id":"p1","expected_revision":2,"add_categories":["CARESSING_CLOTHED"],"tier_cap":"SUGGESTIVE"}`,
		`{"op":"answer_widen","permit_id":"p1","expected_revision":3,"decision":"ACCEPT"}`,
		`{"op":"record_setback","permit_id":"p1","kind":"MISHAP","mishap":"BUMPED_ELBOW","note":"不小心撞到手肘"}`,
		`{"op":"handle_disconnect","permit_id":"p1","reason":"STREAM_CLOSED"}`,
		`{"op":"clear_review","note":"部署者本机复核通过"}`,
		`{"op":"validate_rendered_turn","permit_id":"p1","text":"待检验文本","upstream_status":"completed"}`,
	}

	for _, raw := range payloads {
		req := httptest.NewRequest(http.MethodPost, "/api/v07/adult-intimacy", strings.NewReader(raw))
		req.RemoteAddr = "127.0.0.1:43210"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
			t.Fatalf("expected 200 ok:true for %s, got code=%d body=%s", raw, rec.Code, rec.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 6 {
		t.Fatalf("expected 6 forwarded actions, got %d: %+v", len(received), received)
	}
	wantActions := []string{"request_widen", "answer_widen", "record_setback", "handle_disconnect", "clear_review", "validate_rendered_turn"}
	for i, wa := range wantActions {
		if received[i]["action"] != wa {
			t.Fatalf("call %d action=%v, want %s", i, received[i]["action"], wa)
		}
	}
	if received[0]["by"] != "partner" || received[1]["by"] != "partner" {
		t.Fatalf("expected by=partner on widen ops: %+v %+v", received[0], received[1])
	}
}

func TestTalkAndStreamHoldUntilValidatedX14AndRefusalN03AndDisconnectX08(t *testing.T) {
	var mu sync.Mutex
	validationDecision := "REWRITE"
	validationSafeOut := "我们先把呼吸放缓，安静靠在一起就好。"
	upstreamMode := "rewrite_leak_test" // "pass_test" | "rewrite_leak_test" | "safety_refusal" | "hang_for_x08"
	var validateCalls []map[string]any
	disconnectCalledCh := make(chan map[string]any, 4)
	streamStartedCh := make(chan struct{}, 4)

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.URL.Path {
		case "/api/phone/state", "/api/phone/csrf":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_x14"})
		case "/api/phone/autonomy/rhythm":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"turn_decision": map[string]any{"delivery_mode": "IMMEDIATE"}},
			})
		case "/api/phone/emotion/tension", "/api/phone/v03/ecology", "/api/phone/v03/embodied-social":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{}})
		case "/api/phone/intimacy/adult":
			if r.Method == http.MethodPost {
				var b map[string]any
				_ = json.NewDecoder(r.Body).Decode(&b)
				act, _ := b["action"].(string)
				if act == "validate_rendered_turn" {
					mu.Lock()
					validateCalls = append(validateCalls, b)
					dec := validationDecision
					safe := validationSafeOut
					mu.Unlock()
					_ = json.NewEncoder(w).Encode(map[string]any{
						"ok":   true,
						"data": map[string]any{"decision": dec, "safe_output": safe},
					})
					return
				}
				if act == "handle_disconnect" || act == "pause_scene" {
					select {
					case disconnectCalledCh <- b:
					default:
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "paused_presence_unknown"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"schema":     "phone.adult.intimacy.v1",
					"adult_gate": map[string]any{"gate_open": true, "feature_enabled": true, "deploy_tier_cap": "SUGGESTIVE"},
					"scene_permit": map[string]any{
						"active_permit": map[string]any{
							"permit_id":       "perm_x14_active",
							"state":           "ACTIVE",
							"effective_state": "ACTIVE",
							"tier_cap":        "SUGGESTIVE",
						},
					},
					"body_and_desire": map[string]any{"preset": "female", "awake": true, "available_for_intimacy": true},
					"private_space":   map[string]any{"place": "bedroom", "door_closed": true, "curtains_closed": true, "privacy_ok": true, "garments": []any{}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		mode := upstreamMode
		mu.Unlock()

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runs":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run_x14"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_x14":
			w.Header().Set("Content-Type", "application/json")
			if mode == "safety_refusal" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": "I'm sorry, but I can't generate explicit content due to safety policy.",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": "SYNC_FORBIDDEN_TOKEN_777 露骨越界原文",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_x14/events":
			fl, _ := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, ": keepalive\n\n")
			if fl != nil {
				fl.Flush()
			}
			switch mode {
			case "pass_test":
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"assistant.delta","delta":"月光落在窗台，"}`)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"assistant.delta","delta":"我轻轻握住你的手。"}`)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.completed","output":"月光落在窗台，我轻轻握住你的手。"}`)
				if fl != nil {
					fl.Flush()
				}
			case "rewrite_leak_test":
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"assistant.delta","delta":"FORBIDDEN_SSE_LEAK_999 "}`)
				if fl != nil {
					fl.Flush()
				}
				_, _ = fmt.Fprintf(w, ": keepalive\n\n")
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"assistant.delta","delta":"越界未授权描写片段"}`)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.completed","output":"FORBIDDEN_SSE_LEAK_999 越界未授权描写片段"}`)
				if fl != nil {
					fl.Flush()
				}
			case "safety_refusal":
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.failed","error":"content_filter safety_refusal"}`)
				if fl != nil {
					fl.Flush()
				}
			case "hang_for_x08":
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"assistant.delta","delta":"UNVALIDATED_PARTIAL_SECRET"}`)
				if fl != nil {
					fl.Flush()
				}
				select {
				case streamStartedCh <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			}
		}
	}))
	defer gwSrv.Close()

	tmpProf := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpProf, ".env"), []byte("API_SERVER_KEY=k_x14\n"), 0o600)
	cfg := defaultConfig()
	cfg.Profile = tmpProf
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port
	cfg.Port = gwSrv.Listener.Addr().(*net.TCPAddr).Port
	d := NewDesktop(cfg, nil)

	// 1. X14 流式缓冲拦截 REWRITE：发送 run.admitted 与 : keepalive，但违禁词 0 字节泄漏！
	recStreamRewrite := httptest.NewRecorder()
	d.handleTalkStream(recStreamRewrite, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"靠近一点"}`)))
	sseOut := recStreamRewrite.Body.String()
	if strings.Contains(sseOut, "FORBIDDEN_SSE_LEAK_999") || strings.Contains(sseOut, "越界未授权描写片段") {
		t.Fatalf("CRITICAL X14 LEAK: forbidden unvalidated chunk leaked onto SSE stream: %s", sseOut)
	}
	for _, mustHave := range []string{`"event":"run.admitted"`, `"hold_until_validated":true`, ": keepalive", validationSafeOut, `"event":"run.completed"`} {
		if !strings.Contains(sseOut, mustHave) {
			t.Fatalf("expected %q in buffered SSE output, got:\n%s", mustHave, sseOut)
		}
	}

	// 2. X14 流式 PASS：完整原文通过校验后正常下发
	mu.Lock()
	upstreamMode = "pass_test"
	validationDecision = "PASS"
	mu.Unlock()
	recStreamPass := httptest.NewRecorder()
	d.handleTalkStream(recStreamPass, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"握住我的手"}`)))
	ssePass := recStreamPass.Body.String()
	if !strings.Contains(ssePass, "月光落在窗台，我轻轻握住你的手。") {
		t.Fatalf("expected PASS text in SSE output, got:\n%s", ssePass)
	}

	// 3. 同步 /api/talk 后验校验 TERMINATE 替换原文 + N03 上游安全拒绝温和兜底
	mu.Lock()
	upstreamMode = "rewrite_leak_test"
	validationDecision = "TERMINATE"
	validationSafeOut = "我们停下来歇一歇，我在这儿陪着你。"
	mu.Unlock()
	recSyncTerm := httptest.NewRecorder()
	d.handleTalk(recSyncTerm, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"继续"}`)))
	syncBody := recSyncTerm.Body.String()
	if strings.Contains(syncBody, "SYNC_FORBIDDEN_TOKEN_777") || !strings.Contains(syncBody, "我们停下来歇一歇，我在这儿陪着你。") {
		t.Fatalf("expected sync /api/talk TERMINATE replacement without leak, got: %s", syncBody)
	}

	mu.Lock()
	upstreamMode = "safety_refusal"
	validationDecision = "PASS"
	validationSafeOut = "夜深了，我们先静静相拥一会儿。"
	mu.Unlock()
	recRefusalSSE := httptest.NewRecorder()
	d.handleTalkStream(recRefusalSSE, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"抱我"}`)))
	refusalSSE := recRefusalSSE.Body.String()
	if strings.Contains(refusalSSE, "content_filter") || !strings.Contains(refusalSSE, "夜深了，我们先静静相拥一会儿。") {
		t.Fatalf("expected N03 safety refusal replaced with safe_output in SSE, got:\n%s", refusalSSE)
	}

	recRefusalSync := httptest.NewRecorder()
	d.handleTalk(recRefusalSync, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"抱我"}`)))
	refusalSync := recRefusalSync.Body.String()
	if strings.Contains(refusalSync, "cannot generate explicit") || !strings.Contains(refusalSync, "夜深了，我们先静静相拥一会儿。") {
		t.Fatalf("expected N03 safety refusal replaced with safe_output in sync /api/talk, got:\n%s", refusalSync)
	}

	// 4. X08 流式客户端中途断连且存在 ACTIVE ScenePermit -> 异步触发 handle_disconnect，且未校验半截块 0 泄漏
	mu.Lock()
	upstreamMode = "hang_for_x08"
	mu.Unlock()
	ctxX08, cancelX08 := context.WithCancel(context.Background())
	reqX08 := httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"靠近我"}`)).WithContext(ctxX08)
	recX08 := httptest.NewRecorder()
	doneX08 := make(chan struct{})
	go func() {
		d.handleTalkStream(recX08, reqX08)
		close(doneX08)
	}()

	select {
	case <-streamStartedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for upstream SSE stream to start")
	}
	cancelX08()

	select {
	case <-doneX08:
	case <-time.After(3 * time.Second):
		t.Fatal("handleTalkStream did not exit after client context cancel")
	}
	if strings.Contains(recX08.Body.String(), "UNVALIDATED_PARTIAL_SECRET") {
		t.Fatalf("unvalidated partial chunk leaked before disconnect: %s", recX08.Body.String())
	}

	select {
	case discPayload := <-disconnectCalledCh:
		if discPayload["action"] != "handle_disconnect" || discPayload["permit_id"] != "perm_x14_active" {
			t.Fatalf("unexpected X08 disconnect payload: %+v", discPayload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected async handle_disconnect call on X08 stream disconnect")
	}
}

func TestDiagnoseScrubsAdultIntimacyAndPrivateMemoriesGAP03(t *testing.T) {
	tmpAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpAppData)

	logDir := appDataDir()
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatalf("mkdir logDir: %v", err)
	}

	desktopLog := strings.Join([]string{
		"2026-11-13T12:00:00Z INFO startup ok",
		`2026-11-13T12:01:00Z DEBUG POST /api/v07/adult-intimacy {"utterance":"ULTRA_SECRET_INTIMATE_LINE_1"}`,
		`2026-11-13T12:02:00Z DEBUG upstream /api/phone/intimacy/adult payload={"secret":"ULTRA_SECRET_INTIMATE_LINE_2"}`,
		`2026-11-13T12:03:00Z DEBUG dump private_memories=[{"entry":"ULTRA_SECRET_MEMORY_3"}]`,
		"2026-11-13T12:04:00Z INFO heartbeat healthy",
	}, "\n")
	if err := os.WriteFile(filepath.Join(logDir, "desktop.log"), []byte(desktopLog), 0o600); err != nil {
		t.Fatalf("write desktop.log: %v", err)
	}

	tmpProf := t.TempDir()
	gwLog := "gateway ready\nPOST /api/phone/intimacy/adult SECRET_GW_INTIMACY_4\ngateway tick ok\n"
	if err := os.WriteFile(filepath.Join(logDir, "gateway.log"), []byte(gwLog), 0o600); err != nil {
		t.Fatalf("write gateway.log: %v", err)
	}

	cfg := defaultConfig()
	cfg.Profile = tmpProf
	cfg.DayRoot = t.TempDir()
	d := NewDesktop(cfg, nil)

	zipPath, err := d.buildDiagnostics()
	if err != nil {
		t.Fatalf("buildDiagnostics failed: %v", err)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open diagnostic zip: %v", err)
	}
	defer zr.Close()

	var combined bytes.Buffer
	for _, f := range zr.File {
		rc, oErr := f.Open()
		if oErr != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, oErr)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		combined.Write(b)
		combined.WriteByte('\n')
	}
	allZipText := combined.String()
	for _, forbidden := range []string{
		"ULTRA_SECRET_INTIMATE_LINE_1",
		"ULTRA_SECRET_INTIMATE_LINE_2",
		"ULTRA_SECRET_MEMORY_3",
		"SECRET_GW_INTIMACY_4",
		"/adult-intimacy",
		"/intimacy/adult",
		"private_memories",
	} {
		if strings.Contains(allZipText, forbidden) {
			t.Fatalf("GAP-03 diagnostic log leak of %q in zip contents:\n%s", forbidden, allZipText)
		}
	}
	for _, preserved := range []string{"INFO startup ok", "INFO heartbeat healthy", "gateway tick ok", "[REDACTED_SENSITIVE_INTIMACY_LOG]"} {
		if !strings.Contains(allZipText, preserved) {
			t.Fatalf("expected %q preserved in diagnostic zip, got:\n%s", preserved, allZipText)
		}
	}
}
