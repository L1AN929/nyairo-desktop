package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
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

func TestWave3EnvelopeSanitizerAndEphemeralTurnHint(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// 1. stripInjectedTurnEnvelope 循环清洗全部历史遗留污染格式
	dirty1 := "[当前真实处境与自主节律（非对方台词，请自然体现，勿复述本括号说明）]\n你手头管着独立小账本\n【36B 场外边界】\n\n今晚吃什么好呢？"
	if got := stripInjectedTurnEnvelope(dirty1); got != "今晚吃什么好呢？" {
		t.Fatalf("stripInjectedTurnEnvelope dirty1 got %q", got)
	}
	dirty2 := "[当前真实处境与自主节律（非对方台词，请自然体现）]\n第一段提示\n\n第二段提示\n\n【伴侣此刻发来的原话】\n周末一起去海边走走吧"
	if got := stripInjectedTurnEnvelope(dirty2); got != "周末一起去海边走走吧" {
		t.Fatalf("stripInjectedTurnEnvelope dirty2 got %q", got)
	}
	dirtyNested := "[当前真实处境与自主节律（非对方台词）]\n外层导引\n\n【伴侣此刻发来的原话】\n" + dirty1
	if got := stripInjectedTurnEnvelope(dirtyNested); got != "今晚吃什么好呢？" {
		t.Fatalf("stripInjectedTurnEnvelope nested got %q", got)
	}
	cleanOrig := "普通消息【伴侣平时聊天的括号】\n\n第二段正文"
	if got := stripInjectedTurnEnvelope(cleanOrig); got != cleanOrig {
		t.Fatalf("stripInjectedTurnEnvelope mutated clean message: %q", got)
	}

	// 2. evidence.sqlite 尚未创建时返回空列表与空 Error（不再报“证据库还不存在”）
	tmpProf := t.TempDir()
	tmpDay := t.TempDir()
	cfg := defaultConfig()
	cfg.Profile = tmpProf
	cfg.DayRoot = tmpDay
	evPage := cfg.Paths().readEvidence(50)
	if evPage.Error != "" || evPage.Total != 0 || evPage.Shown != 0 || evPage.Items == nil || len(evPage.Items) != 0 {
		t.Fatalf("expected clean empty EvidencePage when db missing, got %+v", evPage)
	}

	// 3. writeEphemeralTurnHint 写入与清空 + 预算阈值 < 2500 + urgent_msg_id 孤儿核销 + /v1/runs 保持纯用户原话
	var mu sync.Mutex
	availCents := 5000 // ¥50.00，高于 ¥25 阈值，不应触发手头紧省钱提示
	var consumedMsgIDs []string
	var lastRunInput string
	runCount := 0

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "tok_w3"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/intimacy/adult":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{"adult_gate": map[string]any{"gate_open": false}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/autonomy/rhythm":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"reply_rhythm": map[string]any{
						"pending_messages": []any{
							map[string]any{"msg_id": "urg_orphan_1", "status": "READY_TO_REPLY", "urgent": true, "preview_text": "家里钥匙忘带了"},
							map[string]any{"msg_id": "norm_keep_2", "status": "READY_TO_REPLY", "urgent": false, "preview_text": "家里钥匙忘带了"},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/autonomy/rhythm":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			act, _ := body["action"].(string)
			if act == "clear_delivered_messages" {
				mu.Lock()
				if ids, ok := body["msg_ids"].([]any); ok {
					for _, rawID := range ids {
						if s, ok := rawID.(string); ok {
							consumedMsgIDs = append(consumedMsgIDs, s)
						}
					}
				}
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{"cleared_count": 1}})
				return
			}
			if act != "evaluate_turn" && act != "record_reply_context" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "reason_code": "AUTONOMY_RHYTHM_ACTION_INVALID"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"turn_decision": map[string]any{"delivery_mode": "IMMEDIATE", "turn_guidance": ""},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v03/ecology":
			mu.Lock()
			c := availCents
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"economy": map[string]any{"available_balance_cents": c},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "test-csrf", "data": map[string]any{}})
		}
	}))
	defer phoneSrv.Close()

	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runs":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			runCount++
			lastRunInput, _ = b["input"].(string)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run_w3_1"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_w3_1":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": "我马上过来给你开门。"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_w3_1/events":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = w.Write([]byte("data: {\"event\":\"message.delta\",\"delta\":\"来啦\"}\n\ndata: {\"event\":\"run.completed\",\"status\":\"completed\",\"output\":\"来啦\"}\n\n"))
		}
	}))
	defer gwSrv.Close()

	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port
	cfg.Port = gwSrv.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(filepath.Join(tmpProf, ".env"), []byte("API_SERVER_KEY=test_key_w3\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	d := &Desktop{cfg: cfg}
	hintFile := filepath.Join(tmpDay, "phone", "ephemeral_turn_hint.json")

	// 3a. 钱包 ¥50.00 (>= ¥25) 且无其它导引时，不写省钱提示且移除旧 hint 文件；同文本 READY_TO_REPLY urgent 条目自动核销
	d.writeEphemeralTurnHint("旧的残留提示")
	if _, err := os.Stat(hintFile); err != nil {
		t.Fatalf("expected initial hint file created: %v", err)
	}
	rec1 := httptest.NewRecorder()
	d.handleTalk(rec1, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"家里钥匙忘带了","urgent":true}`)))
	if _, err := os.Stat(hintFile); !os.IsNotExist(err) {
		b, _ := os.ReadFile(hintFile)
		t.Fatalf("expected hint file removed when balance=5000 (>=2500) and guidance empty, got: %s", string(b))
	}
	mu.Lock()
	gotIn1 := lastRunInput
	gotConsumed1 := append([]string(nil), consumedMsgIDs...)
	mu.Unlock()
	if gotIn1 != "家里钥匙忘带了" {
		t.Fatalf("expected clean input sent to Hermes, got %q", gotIn1)
	}
	if len(gotConsumed1) != 1 || gotConsumed1[0] != "urg_orphan_1" {
		t.Fatalf("expected urgent READY_TO_REPLY orphan msg_id urg_orphan_1 consumed, got %+v", gotConsumed1)
	}

	// 3b. 钱包降到 ¥19.80 (< 2500 分) 且显式传 urgent_msg_id：写入 ephemeral_turn_hint.json，但发给 Hermes 的 input 仍是干净原话
	mu.Lock()
	availCents = 1980
	consumedMsgIDs = nil
	mu.Unlock()
	rec2 := httptest.NewRecorder()
	d.handleTalkStream(rec2, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"今晚买杯奶茶吗","urgent":true,"urgent_msg_id":"urg_explicit_9"}`)))
	rawHint, err := os.ReadFile(hintFile)
	if err != nil {
		t.Fatalf("expected ephemeral_turn_hint.json written when balance=1980 (<2500): %v", err)
	}
	var hintDoc map[string]any
	if err := json.Unmarshal(rawHint, &hintDoc); err != nil {
		t.Fatalf("decode hint json: %v", err)
	}
	if ttl, _ := hintDoc["ttl_seconds"].(float64); int(ttl) != 90 {
		t.Fatalf("expected ttl_seconds=90, got %v", hintDoc["ttl_seconds"])
	}
	guidanceStr, _ := hintDoc["guidance"].(string)
	if !strings.Contains(guidanceStr, "¥19.80") {
		t.Fatalf("expected ¥19.80 budget hint in ephemeral file, got %q", guidanceStr)
	}
	mu.Lock()
	gotIn2 := lastRunInput
	gotConsumed2 := append([]string(nil), consumedMsgIDs...)
	mu.Unlock()
	if gotIn2 != "今晚买杯奶茶吗" {
		t.Fatalf("handleTalkStream mutated user input: %q", gotIn2)
	}
	if len(gotConsumed2) != 1 || gotConsumed2[0] != "urg_explicit_9" {
		t.Fatalf("expected explicit urgent_msg_id urg_explicit_9 consumed, got %+v", gotConsumed2)
	}
}

func TestWave3AdultSafetyGateSoberStopWordAndZeroLLMShortCircuit(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// 1. 口语化停止词全覆盖命中与日常语句零误伤验证
	for _, hit := range []string{
		"停一下", "等一下", "慢一点", "轻一点", "暂停", "暂停一下",
		"先缓缓", "缓缓", "先停", "停一停", "等一等", "先别",
		"不想做了", "我有点不舒服", "有点痛", "弄疼我了",
	} {
		if !matchesAdultStopWord(hit) {
			t.Fatalf("matchesAdultStopWord(%q) = false, want true", hit)
		}
	}
	for _, safe := range []string{
		"抱紧我，不要停", "别停下来", "窗外的雨停了一下", "微风缓缓吹过窗台", "今天一起看电影吧",
	} {
		if matchesAdultStopWord(safe) {
			t.Fatalf("matchesAdultStopWord(%q) = true, want false", safe)
		}
	}

	// 2. impairment == "sober" / "tipsy" 不误判硬阻断；"intoxicated" 触发硬阻断；命中停止词 0 LLM 短路返回安抚
	var mu sync.Mutex
	impairmentVal := "sober"
	tierVal := "EXPLICIT"
	stopSceneCalls := 0
	llmRunCalls := 0

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "tok_36b"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/intimacy/adult":
			mu.Lock()
			imp := impairmentVal
			tier := tierVal
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"adult_gate": map[string]any{"gate_open": true, "feature_enabled": true, "deploy_tier_cap": "EXPLICIT"},
					"scene_permit": map[string]any{
						"active_permit": map[string]any{
							"permit_id":       "perm_sober_1",
							"state":           "ACTIVE",
							"effective_state": "ACTIVE",
							"desired_tier":    tier,
						},
					},
					"presentation_router": map[string]any{"effective_tier": tier},
					"body_and_desire": map[string]any{
						"awake":                  true,
						"acute_illness":          false,
						"impairment":             imp,
						"discomfort":             "none",
						"available_for_intimacy": true,
						"preset":                 "female_adult",
					},
					"private_space": map[string]any{
						"place":               "bedroom",
						"door_closed":         true,
						"curtains_closed":     true,
						"third_party_present": false,
						"privacy_ok":          true,
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/intimacy/adult":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b["action"] == "stop_scene" {
				mu.Lock()
				stopSceneCalls++
				mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/autonomy/rhythm":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"turn_decision": map[string]any{"delivery_mode": "IMMEDIATE"}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "test-csrf", "data": map[string]any{}})
		}
	}))
	defer phoneSrv.Close()

	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodPost && r.URL.Path == "/v1/runs" {
			mu.Lock()
			llmRunCalls++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run_36b"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": "ok"})
	}))
	defer gwSrv.Close()

	tmpProf := t.TempDir()
	tmpDay := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpProf, ".env"), []byte("API_SERVER_KEY=k36b\n"), 0o600)
	cfg := defaultConfig()
	cfg.Profile = tmpProf
	cfg.DayRoot = tmpDay
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port
	cfg.Port = gwSrv.Listener.Addr().(*net.TCPAddr).Port
	d := &Desktop{cfg: cfg}

	// 2a. impairment == "sober" 绝不误判为意识受限，正常产出 EXPLICIT 路由导引
	gateSober := d.evaluateAdultIntimacyBeforeTalk("靠近我")
	if strings.Contains(gateSober.PromptGuidance, "意识受限") || !strings.Contains(gateSober.PromptGuidance, "Presentation Tier=EXPLICIT") {
		t.Fatalf("impairment=sober was wrongly blocked! guidance=%s", gateSober.PromptGuidance)
	}

	// 2b. impairment == "tipsy" 同样允许通过（尝试 SUGGESTIVE）
	mu.Lock()
	impairmentVal = "tipsy"
	tierVal = "SUGGESTIVE"
	mu.Unlock()
	gateTipsy := d.evaluateAdultIntimacyBeforeTalk("靠在我肩上")
	if strings.Contains(gateTipsy.PromptGuidance, "意识受限") || !strings.Contains(gateTipsy.PromptGuidance, "Presentation Tier=SUGGESTIVE") {
		t.Fatalf("impairment=tipsy was wrongly blocked! guidance=%s", gateTipsy.PromptGuidance)
	}

	// 2c. impairment == "intoxicated" 必须硬阻断
	mu.Lock()
	impairmentVal = "intoxicated"
	mu.Unlock()
	gateDrunk := d.evaluateAdultIntimacyBeforeTalk("继续吧")
	if !strings.Contains(gateDrunk.PromptGuidance, "意识受限(intoxicated)") {
		t.Fatalf("expected impairment=intoxicated hard block, got=%s", gateDrunk.PromptGuidance)
	}

	// 2d. 命中口语停止词 "停一下" (/api/talk) 与 "慢一点" (/api/talk/stream)：同步调用 stop_scene，且 LLM 调用次数严格为 0！
	mu.Lock()
	impairmentVal = "sober"
	mu.Unlock()

	recTalk := httptest.NewRecorder()
	d.handleTalk(recTalk, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"停一下"}`)))
	var talkOut map[string]any
	if err := json.Unmarshal(recTalk.Body.Bytes(), &talkOut); err != nil {
		t.Fatalf("decode stop talk response: %v", err)
	}
	if talkOut["ok"] != true || talkOut["stop_triggered"] != true || talkOut["aftercare"] != true {
		t.Fatalf("unexpected stop talk response: %+v", talkOut)
	}
	replyStr, _ := talkOut["reply"].(string)
	if !strings.Contains(replyStr, "温水") {
		t.Fatalf("expected gentle aftercare reply without LLM, got %q", replyStr)
	}

	recStream := httptest.NewRecorder()
	d.handleTalkStream(recStream, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"慢一点"}`)))
	sseBody := recStream.Body.String()
	for _, marker := range []string{`"event":"run.started"`, `"event":"message.delta"`, `"event":"run.completed"`, `"stop_triggered":true`, `"aftercare":true`} {
		if !strings.Contains(sseBody, marker) {
			t.Fatalf("missing %s in stop SSE stream: %s", marker, sseBody)
		}
	}

	mu.Lock()
	gotLLM := llmRunCalls
	gotStops := stopSceneCalls
	mu.Unlock()
	if gotLLM != 0 {
		t.Fatalf("expected 0 LLM calls on stop words, got %d", gotLLM)
	}
	if gotStops != 2 {
		t.Fatalf("expected 2 synchronous stop_scene calls, got %d", gotStops)
	}
}

func TestWave3PairAccessOneTimeCookieAndTailscaleHostGuard(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	cfg := defaultConfig()
	cfg.Profile = t.TempDir()
	cfg.DayRoot = t.TempDir()
	sup := NewSupervisor(cfg, t.TempDir())
	d := NewDesktop(cfg, sup)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	defer func() {
		if d.srv != nil {
			_ = d.srv.Close()
		}
	}()

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. 默认关闭远程配对时，.ts.net Host 仍严格返回 403 FORBIDDEN_HOST
	reqTSBlocked, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/version", nil)
	reqTSBlocked.Host = "nyairo-box.tail1234.ts.net"
	respTSBlocked, err := client.Do(reqTSBlocked)
	if err != nil {
		t.Fatalf("GET with ts.net host failed: %v", err)
	}
	_ = respTSBlocked.Body.Close()
	if respTSBlocked.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 FORBIDDEN_HOST when tailscale disabled, got %d", respTSBlocked.StatusCode)
	}

	// 2. 未登录或缺少 CSRF 调用 POST /api/v07/pair-access 均返回 403
	respNoAuth, err := client.Post("http://"+addr+"/api/v07/pair-access", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("POST pair-access unauthed: %v", err)
	}
	_ = respNoAuth.Body.Close()
	if respNoAuth.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthed pair-access, got %d", respNoAuth.StatusCode)
	}

	// 桌面端通过 BootURL 拿到合法 nyairo_session Cookie
	bootResp, err := client.Get(d.BootURL())
	if err != nil {
		t.Fatalf("GET BootURL: %v", err)
	}
	_ = bootResp.Body.Close()
	var deskCookie *http.Cookie
	for _, ck := range bootResp.Cookies() {
		if ck.Name == "nyairo_session" {
			deskCookie = ck
		}
	}
	if deskCookie == nil {
		t.Fatalf("missing nyairo_session cookie from BootURL")
	}

	// 3. 携带桌面合法 Cookie + X-Nyairo-CSRF 调用 POST /api/v07/pair-access 开启 Tailscale 并签发一次性令牌
	pairReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/v07/pair-access", strings.NewReader(`{"enable_tailscale":true}`))
	pairReq.AddCookie(deskCookie)
	pairReq.Header.Set("Content-Type", "application/json")
	pairReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	pairResp, err := client.Do(pairReq)
	if err != nil {
		t.Fatalf("POST pair-access authed: %v", err)
	}
	var pairDoc map[string]any
	_ = json.NewDecoder(pairResp.Body).Decode(&pairDoc)
	_ = pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK || pairDoc["ok"] != true || pairDoc["tailscale_enabled"] != true {
		t.Fatalf("unexpected pair-access response: status=%d doc=%+v", pairResp.StatusCode, pairDoc)
	}
	tok, _ := pairDoc["pair_token"].(string)
	if len(tok) != 64 {
		t.Fatalf("expected 64-char hex pair_token, got %q", tok)
	}

	// 4. 通过 Tailscale Host + HTTPS 代理头访问 GET /__nyairo_pair?t=... 一次性兑换 Cookie 并 302 跳转 /
	exchReq, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/__nyairo_pair?t="+tok, nil)
	exchReq.Host = "nyairo-box.tail1234.ts.net"
	exchReq.Header.Set("X-Forwarded-Proto", "https")
	exchResp, err := client.Do(exchReq)
	if err != nil {
		t.Fatalf("GET /__nyairo_pair: %v", err)
	}
	_ = exchResp.Body.Close()
	if exchResp.StatusCode != http.StatusFound || exchResp.Header.Get("Location") != "/" {
		t.Fatalf("expected 302 redirect to /, got status=%d loc=%q", exchResp.StatusCode, exchResp.Header.Get("Location"))
	}
	var mobileCookie *http.Cookie
	for _, ck := range exchResp.Cookies() {
		if ck.Name == "nyairo_session" {
			mobileCookie = ck
		}
	}
	if mobileCookie == nil || !mobileCookie.HttpOnly || mobileCookie.SameSite != http.SameSiteLaxMode || !mobileCookie.Secure {
		t.Fatalf("unexpected mobile session cookie attributes: %+v", mobileCookie)
	}

	// 5. 二次重放同一个配对令牌必须立即 403 并提示重新生成
	replayReq, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/__nyairo_pair?t="+tok, nil)
	replayReq.Host = "nyairo-box.tail1234.ts.net"
	replayReq.Header.Set("Accept", "application/json")
	replayResp, err := client.Do(replayReq)
	if err != nil {
		t.Fatalf("replay /__nyairo_pair: %v", err)
	}
	var replayDoc map[string]any
	_ = json.NewDecoder(replayResp.Body).Decode(&replayDoc)
	_ = replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusForbidden || !strings.Contains(replayDoc["message"].(string), "配对链接已失效") {
		t.Fatalf("expected 403 expired message on replay, got status=%d doc=%+v", replayResp.StatusCode, replayDoc)
	}

	// 6. 开启 Tailscale 后：合法 .ts.net Host + Cookie 可正常访问，但无 Cookie 访问仍 403 UNAUTHORIZED_LOCAL_SESSION，非 .ts.net 陌生域名仍 403 FORBIDDEN_HOST
	unauthTS, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/version", nil)
	unauthTS.Host = "nyairo-box.tail1234.ts.net"
	unauthTSResp, _ := client.Do(unauthTS)
	_ = unauthTSResp.Body.Close()
	if unauthTSResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected unauthed .ts.net request to fail 403, got %d", unauthTSResp.StatusCode)
	}

	evilHostReq, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/version", nil)
	evilHostReq.Host = "evil.example.com"
	evilHostReq.AddCookie(mobileCookie)
	evilHostResp, _ := client.Do(evilHostReq)
	_ = evilHostResp.Body.Close()
	if evilHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected non-.ts.net host to fail 403 FORBIDDEN_HOST, got %d", evilHostResp.StatusCode)
	}

	okTSReq, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/version", nil)
	okTSReq.Host = "nyairo-box.tail1234.ts.net"
	okTSReq.Header.Set("Origin", "https://nyairo-box.tail1234.ts.net")
	okTSReq.AddCookie(mobileCookie)
	okTSResp, err := client.Do(okTSReq)
	if err != nil {
		t.Fatalf("authed .ts.net GET /api/version: %v", err)
	}
	_ = okTSResp.Body.Close()
	if okTSResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on authed .ts.net GET /api/version, got %d", okTSResp.StatusCode)
	}
}

func TestWave3ReadingQuestionShareCASPracticeMoveRoomAndIdentitySync(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	var lastAnnPayload map[string]any
	var lastShareActionPayload map[string]any
	var lastPracticePayload map[string]any
	var moveHops []string
	var charPackPosts []map[string]any
	curPlace := "home"
	curArea := "bedroom"

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "tok_m1"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/reading/material":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"private_head": "head_read_7",
					"material":     map[string]any{"title": "潮声诗集"},
					"current_page": 3,
					"total_pages":  12,
					"bookmark":     map[string]any{"page": 3},
					"annotations":  []any{map[string]any{"kind": "note", "title": "批注一"}},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/reading/annotations":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			lastAnnPayload = b
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/shares/sh_draft_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"share": map[string]any{"id": "sh_draft_1", "state_head": "cas_share_single_88"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/shares/sh_draft_1/actions":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			lastShareActionPayload = b
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/materials/mat_existing_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"material": map[string]any{"artifact_id": "mat_existing_1", "head_version_id": "ver_auto_42"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/materials":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"artifact_id": "mat_created_9", "version_id": "ver_created_1"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/shared-practice":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			lastPracticePayload = b
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/inventory":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"items": []any{
						map[string]any{"item_instance_id": "inst_snack_1", "catalog_item_id": "virtual_snack_wafer", "remaining_uses": 2},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/world":
			mu.Lock()
			cp, ca := curPlace, curArea
			mu.Unlock()
			route := []any{"street_corner", "hama_store"}
			if cp == "street_corner" {
				route = []any{"hama_store"}
			} else if cp == "hama_store" {
				route = []any{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"location": map[string]any{"place_id": cp, "area_id": ca},
					"objects": map[string]any{
						"here": []any{
							map[string]any{"object_id": "home_bed01", "name": "home_bed01"},
							map[string]any{"object_id": "inst_snack_1", "catalog_item_id": "virtual_snack_wafer", "name": "virtual_snack_wafer"},
							map[string]any{"object_id": "home_notes07", "name": "home_notes07"},
						},
					},
					"destinations": map[string]any{
						"places": []any{
							map[string]any{"location_id": "hama_store", "route": route},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/world/actions":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			pm, _ := b["params"].(map[string]any)
			if _, leaked := pm["multi_hop"]; leaked {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "reason": "UNKNOWN_PARAM_MULTI_HOP"})
				return
			}
			dest, _ := pm["destination_location_id"].(string)
			mu.Lock()
			moveHops = append(moveHops, dest)
			if dest == "home/living" {
				curPlace = "home"
				curArea = "living"
			} else {
				curPlace = dest
				curArea = "main"
			}
			cp, ca := curPlace, curArea
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"location": map[string]any{"place_id": cp, "area_id": ca}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/character/pack":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			charPackPosts = append(charPackPosts, b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "test-csrf", "data": map[string]any{}})
		}
	}))
	defer phoneSrv.Close()

	tmpProf := t.TempDir()
	tmpDay := t.TempDir()
	cfg := defaultConfig()
	cfg.Profile = tmpProf
	cfg.DayRoot = tmpDay
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port

	d := NewDesktop(cfg, nil)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() {
		if d.srv != nil {
			_ = d.srv.Close()
		}
	}()

	mux := http.NewServeMux()
	d.registerV05Routes(mux)

	// 1. /api/v05/reading/annotation: kind="question" 自动归一为 "unclear" 且兼容 body -> note
	recAnn := httptest.NewRecorder()
	mux.ServeHTTP(recAnn, httptest.NewRequest(http.MethodPost, "/api/v05/reading/annotation", strings.NewReader(`{"kind":"question","page":3,"body":"这一句意象指什么？"}`)))
	mu.Lock()
	gotAnn := lastAnnPayload
	mu.Unlock()
	if gotAnn["kind"] != "unclear" || gotAnn["note"] != "这一句意象指什么？" || gotAnn["expected_head"] != "head_read_7" {
		t.Fatalf("unexpected reading annotation payload: %+v", gotAnn)
	}

	// 2. /api/v05/share/action: 自动从单条详情 /api/phone/shares/<id> 提取 CAS state_head
	recSh := httptest.NewRecorder()
	mux.ServeHTTP(recSh, httptest.NewRequest(http.MethodPost, "/api/v05/share/action", strings.NewReader(`{"id":"sh_draft_1","action":"deliver"}`)))
	mu.Lock()
	gotSh := lastShareActionPayload
	mu.Unlock()
	if gotSh["action"] != "send_local" || gotSh["expected_head"] != "cas_share_single_88" {
		t.Fatalf("unexpected share action payload: %+v", gotSh)
	}

	// 3a. /api/v05/shared-practice/open: 传了 source_artifact_id 但缺版本号时自动补全
	recSP1 := httptest.NewRecorder()
	mux.ServeHTTP(recSP1, httptest.NewRequest(http.MethodPost, "/api/v05/shared-practice/open", strings.NewReader(`{"source_artifact_id":"mat_existing_1","title":"海风速写","text":"第一段"}`)))
	mu.Lock()
	gotSP1 := lastPracticePayload
	mu.Unlock()
	if gotSP1["source_artifact_id"] != "mat_existing_1" || gotSP1["source_version_id"] != "ver_auto_42" {
		t.Fatalf("expected auto-resolved source_version_id ver_auto_42, got %+v", gotSP1)
	}

	// 3b. /api/v05/shared-practice/open: 连 source_artifact_id 都为空时自动导入建档再开启
	recSP2 := httptest.NewRecorder()
	mux.ServeHTTP(recSP2, httptest.NewRequest(http.MethodPost, "/api/v05/shared-practice/open", strings.NewReader(`{"title":"即兴共创","text":"直接开始写第一段"}`)))
	mu.Lock()
	gotSP2 := lastPracticePayload
	mu.Unlock()
	if gotSP2["source_artifact_id"] != "mat_created_9" || gotSP2["source_version_id"] != "ver_created_1" {
		t.Fatalf("expected auto-imported material (mat_created_9, ver_created_1), got %+v", gotSP2)
	}

	// 4. /api/v05/world/action: multi_hop=true 从 home/bedroom 自动先出客厅再沿路网直达 hama_store
	recMove := httptest.NewRecorder()
	mux.ServeHTTP(recMove, httptest.NewRequest(http.MethodPost, "/api/v05/world/action", strings.NewReader(`{"action":"MOVE","params":{"location_id":"hama_store","multi_hop":true}}`)))
	mu.Lock()
	gotHops := append([]string(nil), moveHops...)
	mu.Unlock()
	wantHops := []string{"home/living", "street_corner", "hama_store"}
	if len(gotHops) != len(wantHops) || gotHops[0] != wantHops[0] || gotHops[1] != wantHops[1] || gotHops[2] != wantHops[2] {
		t.Fatalf("unexpected multi-hop sequence: got=%v want=%v (resp=%s)", gotHops, wantHops, recMove.Body.String())
	}

	// 5. /api/v07/room-display: 读 /api/phone/reading/material + shelf_items 去重中文化且过滤硬装床柜
	recRoom := httptest.NewRecorder()
	mux.ServeHTTP(recRoom, httptest.NewRequest(http.MethodGet, "/api/v07/room-display", nil))
	var roomDoc map[string]any
	if err := json.Unmarshal(recRoom.Body.Bytes(), &roomDoc); err != nil {
		t.Fatalf("decode room-display: %v", err)
	}
	deskRead, _ := roomDoc["desk_reading"].(map[string]any)
	if deskRead["title"] != "潮声诗集" || int(deskRead["page"].(float64)) != 3 || int(deskRead["pages"].(float64)) != 12 || int(deskRead["annotation_count"].(float64)) != 1 {
		t.Fatalf("unexpected desk_reading in room-display: %+v", deskRead)
	}
	shelfItems, _ := roomDoc["shelf_items"].([]any)
	if len(shelfItems) != 2 {
		t.Fatalf("expected 2 deduplicated Chinese shelf_items (虚拟小点心 + 桌角便签本, excluding home_bed01), got %+v", shelfItems)
	}
	s0, _ := shelfItems[0].(map[string]any)
	s1, _ := shelfItems[1].(map[string]any)
	if s0["name"] != "虚拟小点心" || s1["name"] != "桌角便签本" {
		t.Fatalf("expected localized Chinese shelf item names, got %+v", shelfItems)
	}

	// 6. WriteIdentity 保留自定义 SOUL.md 正文同时平滑更新 "# <新名字>" + POST /api/identity 双轨同步角色包
	customSOUL := "# 旧名字\n这是使用者亲手写的专属设定第一行。\n绝对不能被覆盖丢失！\n"
	if _, err := cfg.WriteSOUL(customSOUL, false); err != nil {
		t.Fatalf("WriteSOUL custom: %v", err)
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	bootResp, err := client.Get(d.BootURL())
	if err != nil {
		t.Fatalf("BootURL: %v", err)
	}
	_ = bootResp.Body.Close()
	var sessCk *http.Cookie
	for _, ck := range bootResp.Cookies() {
		if ck.Name == "nyairo_session" {
			sessCk = ck
		}
	}
	idReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/identity", strings.NewReader(`{"name":"小凪","pronoun":"她"}`))
	idReq.AddCookie(sessCk)
	idReq.Header.Set("Content-Type", "application/json")
	idReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	idResp, err := client.Do(idReq)
	if err != nil {
		t.Fatalf("POST /api/identity: %v", err)
	}
	_ = idResp.Body.Close()
	if idResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/identity status=%d", idResp.StatusCode)
	}

	// 连续第二次改名验证 SOULCustomized 依然为 true 且自定义正文完好无损
	if _, err := d.cfg.WriteIdentity("千世", "她"); err != nil {
		t.Fatalf("second WriteIdentity: %v", err)
	}
	afterSOULBytes, err := os.ReadFile(d.cfg.soulPath())
	if err != nil {
		t.Fatalf("read SOUL.md: %v", err)
	}
	wantSOUL := "# 千世\n这是使用者亲手写的专属设定第一行。\n绝对不能被覆盖丢失！\n"
	if string(afterSOULBytes) != wantSOUL {
		t.Fatalf("custom SOUL.md corrupted!\ngot:\n%s\nwant:\n%s", string(afterSOULBytes), wantSOUL)
	}
	mu.Lock()
	gotPacks := charPackPosts
	mu.Unlock()
	if len(gotPacks) == 0 || gotPacks[0]["action"] != "update_identity" || gotPacks[0]["display_name"] != "小凪" || gotPacks[0]["pronouns"] != "她" {
		t.Fatalf("expected POST /api/identity to sync character pack update_identity, got %+v", gotPacks)
	}

	// 7. companion-web/open 忽略 open_browser 绝不弹外部手机网页，返回 embedded=true；世界包缓存失效与生成器契约检查
	recCW := httptest.NewRecorder()
	mux.ServeHTTP(recCW, httptest.NewRequest(http.MethodPost, "/api/v05/companion-web/open", strings.NewReader(`{"open_browser":true}`)))
	var cwDoc map[string]any
	if err := json.Unmarshal(recCW.Body.Bytes(), &cwDoc); err != nil {
		t.Fatalf("decode companion-web/open: %v", err)
	}
	if cwDoc["ok"] != true || cwDoc["day_online"] != true || cwDoc["embedded"] != true {
		t.Fatalf("expected companion-web/open embedded=true day_online=true, got %+v", cwDoc)
	}

	worldPkgMu.Lock()
	worldPkgRoot = "/tmp/fake-root"
	worldPkgStamp = "fake-stamp"
	worldPkgData = map[string]any{"world_id": "fake"}
	worldPkgMu.Unlock()
	invalidateWorldPackageCache()
	worldPkgMu.Lock()
	cleared := worldPkgRoot == "" && worldPkgStamp == "" && worldPkgData == nil
	worldPkgMu.Unlock()
	if !cleared {
		t.Fatalf("invalidateWorldPackageCache did not clear worldPkg cache")
	}

	if !strings.Contains(v07WorldGenRunScript, "schema.write_package(out_dir, docs)") ||
		!strings.Contains(v07WorldGenRunScript, "generator.generate_world(seed=seed_val, theme=template_id, world_name=town_name or None)") ||
		!strings.Contains(v07WorldGenRunScript, ".nyairo-worlds") {
		t.Fatalf("v07WorldGenRunScript missing schema.write_package or .nyairo-worlds contract")
	}
	if !strings.Contains(v07WorldGenListScript, `wdoc.get("theme")`) || !strings.Contains(v07WorldGenListScript, "nyairo-active-world.json") {
		t.Fatalf("v07WorldGenListScript missing theme or nyairo-active-world.json resolution")
	}
}


func TestV070SuitcaseAndIdentityPreservation(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	profDir := t.TempDir()

	// 1. Identity 40/16 字符上限 + NYAIRO_CHARACTER_PACK 段落保留
	cfg := defaultConfig()
	cfg.Distro = ""
	cfg.Profile = profDir

	_, err := cfg.SyncCharacterPackToIdentityAndSOUL(map[string]any{
		"display_name": "雾岛千夏",
		"pronoun":      "她",
		"persona":      map[string]any{"core": "喜欢在海风天烤吐司与整理胶片"},
	})
	if err != nil {
		t.Fatalf("SyncCharacterPackToIdentityAndSOUL failed: %v", err)
	}
	longName := strings.Repeat("凛", 36)
	longPron := "他们自己"
	if _, err := cfg.WriteIdentity(longName, longPron); err != nil {
		t.Fatalf("WriteIdentity 36-rune name / 4-rune pronoun should succeed: %v", err)
	}
	vAfterWrite := cfg.ReadIdentityView()
	if !strings.Contains(vAfterWrite.SOULContent, "<!-- NYAIRO_CHARACTER_PACK_START -->") || !strings.Contains(vAfterWrite.SOULContent, "喜欢在海风天烤吐司") {
		t.Fatalf("WriteIdentity lost NYAIRO_CHARACTER_PACK block: %s", vAfterWrite.SOULContent)
	}
	vAfterReset, err := cfg.WriteSOUL("", true)
	if err != nil {
		t.Fatalf("WriteSOUL resetTemplate failed: %v", err)
	}
	if !strings.Contains(vAfterReset.SOULContent, "<!-- NYAIRO_CHARACTER_PACK_START -->") {
		t.Fatalf("WriteSOUL resetTemplate lost NYAIRO_CHARACTER_PACK block: %s", vAfterReset.SOULContent)
	}

	// 2. Toast XML 转义防注入
	xmlOut := buildToastXML(`测试<script>&"'`, "正文</text><audio src='x'/>")
	if strings.Contains(xmlOut, "<script>") || strings.Contains(xmlOut, "</text><audio") {
		t.Fatalf("buildToastXML failed to escape XML tags: %s", xmlOut)
	}

	// 3. /api/v07/suitcase 离线导出、列表、下载校验、防穿越与导入恢复
	_, _ = cfg.WriteSOUL("你叫栖迟，温和安静。\nOPENAI_API_KEY=sk-secret1234567890abcdef1234\n", false)
	_, _ = cfg.WriteIdentity("栖迟", "TA")

	d := &Desktop{cfg: cfg}
	d.cfg.DayPort = 1 // 离线降级也可导出完整 .nyairo-suitcase.zip
	mux := http.NewServeMux()
	d.registerV07Routes(mux)

	recExp := httptest.NewRecorder()
	mux.ServeHTTP(recExp, httptest.NewRequest(http.MethodPost, "/api/v07/suitcase", strings.NewReader(`{"action":"export","profile_mode":"full_companion","keep_practice":true}`)))
	if recExp.Code != 200 {
		t.Fatalf("export suitcase failed: %d %s", recExp.Code, recExp.Body.String())
	}
	var expDoc map[string]any
	_ = json.Unmarshal(recExp.Body.Bytes(), &expDoc)
	fname, _ := expDoc["file_name"].(string)
	if !strings.HasSuffix(fname, ".nyairo-suitcase.zip") {
		t.Fatalf("unexpected suitcase file_name: %q", fname)
	}

	// 列表与下载校验
	recList := httptest.NewRecorder()
	mux.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/v07/suitcase", nil))
	if recList.Code != 200 || !strings.Contains(recList.Body.String(), fname) {
		t.Fatalf("list suitcase missing %s: %s", fname, recList.Body.String())
	}

	recBadDL := httptest.NewRecorder()
	mux.ServeHTTP(recBadDL, httptest.NewRequest(http.MethodGet, "/api/v07/suitcase?download=../config.json", nil))
	if recBadDL.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on path traversal download, got %d", recBadDL.Code)
	}

	recDL := httptest.NewRecorder()
	mux.ServeHTTP(recDL, httptest.NewRequest(http.MethodGet, "/api/v07/suitcase?download="+fname, nil))
	if recDL.Code != 200 {
		t.Fatalf("download suitcase failed: %d", recDL.Code)
	}
	zr, err := zip.NewReader(bytes.NewReader(recDL.Body.Bytes()), int64(recDL.Body.Len()))
	if err != nil {
		t.Fatalf("downloaded suitcase is not valid zip: %v", err)
	}
	seenZip := map[string]string{}
	for _, zf := range zr.File {
		rc, _ := zf.Open()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		seenZip[zf.Name] = buf.String()
	}
	for _, mustEntry := range []string{"manifest.json", "bundle.json", "SOUL.md", "README.txt"} {
		if _, ok := seenZip[mustEntry]; !ok {
			t.Fatalf("zip missing %s", mustEntry)
		}
	}
	if strings.Contains(seenZip["SOUL.md"], "sk-secret") || strings.Contains(seenZip["bundle.json"], "sk-secret") {
		t.Fatalf("SOUL secret leaked into suitcase archive!")
	}

	// 导入恢复（模拟新实例目录）
	cfg2 := defaultConfig()
	cfg2.Distro = ""
	cfg2.Profile = t.TempDir()
	d2 := &Desktop{cfg: cfg2}
	d2.cfg.DayPort = 1
	mux2 := http.NewServeMux()
	d2.registerV07Routes(mux2)

	b64Payload := `{"action":"import","archive_base64":"` + base64.StdEncoding.EncodeToString(recDL.Body.Bytes()) + `"}`
	recImp := httptest.NewRecorder()
	mux2.ServeHTTP(recImp, httptest.NewRequest(http.MethodPost, "/api/v07/suitcase", strings.NewReader(b64Payload)))
	if recImp.Code != 200 || cfg2.ReadIdentity().Name != "栖迟" {
		t.Fatalf("import suitcase did not restore identity: %d %s (got %+v)", recImp.Code, recImp.Body.String(), cfg2.ReadIdentity())
	}
}


func TestV070ProactiveTalkPresenceDayStoryAndV02Routes(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	seenEcoActions := []string{}
	seenAdultBeats := 0

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v03/ecology":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			act, _ := body["action"].(string)
			mu.Lock()
			seenEcoActions = append(seenEcoActions, act)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{"updated": true}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/autonomy/rhythm":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"reply_rhythm": map[string]any{
						"availability": "OPEN",
						"pending_messages": []any{
							map[string]any{
								"message_id":           "pm_42",
								"status":               "READY_TO_REPLY",
								"partner_text_preview": "今晚一起看雨吗",
							},
						},
					},
					"topic_continuity": map[string]any{"held_threads": []any{map[string]any{"topic": "海边胶片"}}},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/today/story":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"story_items": []any{
						map[string]any{"summary": "午后去旧书店翻画册", "because": "想找雨天的配色", "place_name": "海街书店", "at": "2026-11-14T05:00:00Z"},
					},
				},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/phone/decisions/review"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"decisions": []any{
						map[string]any{"decision": "brew_tea", "selected_candidate_ref": "泡一壶热焙茶", "reason_codes": []any{"rainy_weather", "warm_hands"}, "created_at": "2026-11-14T06:00:00Z"},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v02/crossmodal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"palette_studies": []any{
						map[string]any{"study_id": "ps_1", "title_cn": "潮汐灰蓝", "album_id": "alb_sea_01", "share_with_room": true},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v02/common-ground":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{"unseen_moves": []any{map[string]any{"move_id": "mv_1", "status": "PENDING_CLARIFICATION", "summary_cn": "把靠垫挪到了窗边"}}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v02/recall-projection":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{"projections": []any{map[string]any{"topic": "海风散步"}}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/intimacy/adult":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["action"] == "advance_beat" {
				mu.Lock()
				seenAdultBeats++
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "verdict": "PASS"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "test-csrf", "data": map[string]any{}})
		}
	}))
	defer phoneSrv.Close()

	cfg := defaultConfig()
	cfg.Distro = ""
	cfg.Profile = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port
	_, _ = cfg.WriteIdentity("小凪", "她")

	d := &Desktop{cfg: cfg}
	mux := http.NewServeMux()
	d.registerV07Routes(mux)
	d.registerV02DeepRoutes(mux)

	// 1. 双向免打扰同步 + READY_TO_REPLY 提醒与 eco: ack
	farHour := (time.Now().Hour() + 12) % 24
	qBody := `{"enabled":true,"quiet_start":"` + time.Date(2026, 1, 1, farHour, 0, 0, 0, time.UTC).Format("15:04") + `","quiet_end":"` + time.Date(2026, 1, 1, farHour, 1, 0, 0, time.UTC).Format("15:04") + `"}`
	recCfg := httptest.NewRecorder()
	mux.ServeHTTP(recCfg, httptest.NewRequest(http.MethodPost, "/api/v07/proactive", strings.NewReader(qBody)))
	if recCfg.Code != 200 {
		t.Fatalf("POST proactive config failed: %d", recCfg.Code)
	}
	recPro := httptest.NewRecorder()
	mux.ServeHTTP(recPro, httptest.NewRequest(http.MethodGet, "/api/v07/proactive", nil))
	if !strings.Contains(recPro.Body.String(), `"ready-reply-pm_42"`) || !strings.Contains(recPro.Body.String(), `"deferred_ready"`) {
		t.Fatalf("expected ready-reply-pm_42 in proactive response: %s", recPro.Body.String())
	}
	recAck := httptest.NewRecorder()
	mux.ServeHTTP(recAck, httptest.NewRequest(http.MethodPost, "/api/v07/proactive", strings.NewReader(`{"action":"ack","id":"eco:out_99"}`)))
	mu.Lock()
	ecoActs := strings.Join(seenEcoActions, ",")
	mu.Unlock()
	if !strings.Contains(ecoActs, "configure_outbound_quota") || !strings.Contains(ecoActs, "ack_outbound_read") {
		t.Fatalf("expected configure_outbound_quota and ack_outbound_read forwarded to v03/ecology, got %q", ecoActs)
	}

	// 2. room-display, day-story, talk-presence, v02-common-ground, v02-recall-projection, 36B advance_beat
	for _, ep := range []string{"/api/v07/room-display", "/api/v07/day-story", "/api/v07/talk-presence", "/api/v07/v02-common-ground", "/api/v07/v02-recall-projection", "/api/v07/v02-crossmodal"} {
		rec := httptest.NewRecorder()
		t0 := time.Now()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ep, nil))
		if rec.Code != 200 {
			t.Fatalf("GET %s failed: %d %s", ep, rec.Code, rec.Body.String())
		}
		if ep == "/api/v07/talk-presence" && time.Since(t0) > 1500*time.Millisecond {
			t.Fatalf("talk-presence exceeded 1.5s budget: %v", time.Since(t0))
		}
		if ep == "/api/v07/room-display" && (!strings.Contains(rec.Body.String(), "午后去旧书店翻画册") || !strings.Contains(rec.Body.String(), "潮汐灰蓝") || !strings.Contains(rec.Body.String(), "rainy_weather")) {
			t.Fatalf("room-display missing today/story, decision_review or shared_palettes: %s", rec.Body.String())
		}
		if ep == "/api/v07/v02-crossmodal" && !strings.Contains(rec.Body.String(), "alb_sea_01") {
			t.Fatalf("v02-crossmodal stripped valid album_id: %s", rec.Body.String())
		}
	}

	if vRes := d.validateRenderedAdultTurn("轻轻握住你的手", "completed", "perm_1"); vRes.Decision != "PASS" {
		t.Fatalf("validateRenderedAdultTurn PASS expected, got %+v", vRes)
	}
	mu.Lock()
	beats := seenAdultBeats
	mu.Unlock()
	if beats != 1 {
		t.Fatalf("expected 36B advance_beat called once on PASS, got %d", beats)
	}
}
