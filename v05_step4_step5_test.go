package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestV05Step4ChannelSessionKeysAndWorkbenchMode(t *testing.T) {
	if got := sessionKeyForChannel(""); got != sessionKey {
		t.Fatalf("empty channel should keep default %q, got %q", sessionKey, got)
	}
	if got := sessionKeyForChannel("room"); got != sessionKey {
		t.Fatalf("room channel should keep default %q, got %q", sessionKey, got)
	}
	if got := sessionKeyForChannel("wechat"); got != "agent:main:weixin:dm:remote-phone" {
		t.Fatalf("wechat channel mismatch: %q", got)
	}
	if got := sessionKeyForChannel("workbench"); got != "agent:main:api_server:dm:local-owner:workbench" {
		t.Fatalf("workbench channel mismatch: %q", got)
	}

	d, base, sess, client := startAuthedTestDesktop(t, 0)

	// Enter workbench while storing a REFUSED_FIRM lock & deferred hours
	code, raw, enterDoc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/workbench-mode",
		`{"action":"enter","book_title":"《山道图志》","book_page":6,"deferred_hours_active":true,"refused_firm_topics":["peek_private_draft"]}`,
	)
	if code != http.StatusOK || enterDoc["workbench_mode"] != true || enterDoc["bypass_idle_deferral"] != true {
		t.Fatalf("enter workbench failed: %d %s", code, raw)
	}
	parked, _ := enterDoc["parked_bookmark"].(map[string]any)
	if parked["title"] != "《山道图志》" || int(parked["page"].(float64)) != 6 {
		t.Fatalf("expected parked bookmark 6, got %+v", parked)
	}

	// Refused firm lock MUST survive entering workbench
	code, raw, refDoc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/workbench-mode",
		`{"action":"check","topic_id":"peek_private_draft","channel":"IN_ROOM_TOGETHER"}`,
	)
	if code != http.StatusOK || refDoc["allowed"] != false || refDoc["reason"] != "REFUSED_FIRM_NON_CAPITULATION" {
		t.Fatalf("expected REFUSED_FIRM_NON_CAPITULATION preserved, got %d %s", code, raw)
	}

	// Remote channel blocks physical in-room actions
	code, raw, remDoc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/workbench-mode",
		`{"action":"check","topic_id":"close_window","channel":"agent:main:weixin:dm:owner","requires_in_room":true}`,
	)
	if code != http.StatusOK || remDoc["allowed"] != false || remDoc["reason"] != "REQUIRES_IN_ROOM_PRESENCE" {
		t.Fatalf("expected REQUIRES_IN_ROOM_PRESENCE, got %d %s", code, raw)
	}

	// Exit rejects workspace path or SECRET leaks
	code, _, _ = doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/workbench-mode",
		`{"action":"exit","summary_cn":"修改了 D:\\secret\\config.yaml"}`,
	)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 on workspace path leak, got %d", code)
	}

	// Clean exit restores bookmark
	code, raw, exitDoc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/workbench-mode",
		`{"action":"exit","summary_cn":"一起梳理完连接超时的起因"}`,
	)
	if code != http.StatusOK || exitDoc["workbench_mode"] != false {
		t.Fatalf("clean exit failed: %d %s", code, raw)
	}
	resumed, _ := exitDoc["resumed_bookmark"].(map[string]any)
	if resumed["title"] != "《山道图志》" || int(resumed["page"].(float64)) != 6 {
		t.Fatalf("expected resumed bookmark 6, got %+v", resumed)
	}
}

func TestV05Step4ThreeSentenceHatchWorldAndStep5CoReading(t *testing.T) {
	d, base, sess, client := startAuthedTestDesktop(t, 0)

	// 1. Hatch urban_apartment -> balcony, Ring 1 unlocked (4), Ring 2/3 locked
	code, raw, aptDoc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/hatch-world",
		`{"opening_sentence_cn":"能听见高架电车的十楼都市公寓","starter_objects":["冰美式玻璃杯","双屏工作台"]}`,
	)
	if code != http.StatusOK || aptDoc["terrain_base"] != "urban_apartment" || aptDoc["outdoor_drying_zone"] != "balcony" {
		t.Fatalf("urban_apartment hatch mismatch: %d %s", code, raw)
	}
	if int(aptDoc["unlocked_count"].(float64)) != 4 {
		t.Fatalf("expected 4 ring-1 unlocked places, got %v", aptDoc["unlocked_count"])
	}

	// Legacy upgrade unlocks all 7 places immediately
	code, raw, legDoc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/hatch-world",
		`{"opening_sentence_cn":"能闻见海风咸味与退潮礁石的港町","is_legacy_upgrade":true}`,
	)
	if code != http.StatusOK || int(legDoc["unlocked_count"].(float64)) != 7 {
		t.Fatalf("legacy upgrade expected all 7 places unlocked, got %d %s", code, raw)
	}

	// 2. Co-reading ~1000-rune pagination + strict zero-spoiler hiding
	page1Text := strings.Repeat("早", 950)
	page2Text := strings.Repeat("晚", 220) + "UNIQUE_PAGE_TWO_SPOILER"
	loadBody, _ := json.Marshal(map[string]any{
		"action": "load",
		"title":  "《测试共读》",
		"text":   page1Text + page2Text,
	})
	code, raw, loadDoc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/co-reading", string(loadBody))
	if code != http.StatusOK || int(loadDoc["total_pages"].(float64)) != 2 {
		t.Fatalf("co-reading load failed: %d %s", code, raw)
	}
	if utf8.RuneCountInString(loadDoc["current_text"].(string)) > 1000 {
		t.Fatalf("page rune count exceeds 1000")
	}
	if strings.Contains(raw, "UNIQUE_PAGE_TWO_SPOILER") {
		t.Fatalf("page 2 text leaked while on page 1: %s", raw)
	}

	// Tuck note onto future page 2; must NOT leak on page 1!
	code, raw, tuckDoc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/co-reading",
		`{"action":"tuck_note","target_page":2,"kind":"leaf","note_cn":"FUTURE_PAGE_TWO_SECRET_LEAF"}`,
	)
	if code != http.StatusOK || int(tuckDoc["hidden_future_notes"].(float64)) != 1 {
		t.Fatalf("tuck_note failed: %d %s", code, raw)
	}
	if strings.Contains(raw, "FUTURE_PAGE_TWO_SECRET_LEAF") {
		t.Fatalf("future page note spoiled on page 1: %s", raw)
	}

	// Turn to page 2 -> reveals page 2 text & note
	code, raw, p2Doc := doAuthedDesktopReq(
		t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/co-reading",
		`{"action":"turn","page":2}`,
	)
	if code != http.StatusOK || int(p2Doc["current_page"].(float64)) != 2 {
		t.Fatalf("turn page 2 failed: %d %s", code, raw)
	}
	if !strings.Contains(raw, "UNIQUE_PAGE_TWO_SPOILER") || !strings.Contains(raw, "FUTURE_PAGE_TWO_SECRET_LEAF") {
		t.Fatalf("expected page 2 text and leaf revealed on turn: %s", raw)
	}
}

func TestV05Step5MiniCompanionPreStatePreservationAndJSAssets(t *testing.T) {
	normal := WindowState{W: 1280, H: 820, X: 140, Y: 90, Valid: true}
	saved := EnterMiniCompanionMode(nil, normal)
	defer ExitMiniCompanionMode(nil)
	if !IsMiniCompanionMode() || saved.W != 1280 || saved.H != 820 {
		t.Fatalf("expected preMiniState preserved as 1280x820, got active=%v saved=%+v", IsMiniCompanionMode(), saved)
	}
	// Closing/saving while minimized into 280x64 corner mode must preserve 1280x820!
	captured := captureWindowState(nil)
	if !captured.Valid || captured.W != 1280 || captured.H != 820 {
		t.Fatalf("captureWindowState during mini mode must return preMiniState 1280x820, got %+v", captured)
	}
	restored := ExitMiniCompanionMode(nil)
	if IsMiniCompanionMode() || restored.W != 1280 || restored.H != 820 {
		t.Fatalf("exit mini companion failed: active=%v restored=%+v", IsMiniCompanionMode(), restored)
	}

	t.Setenv("LOCALAPPDATA", t.TempDir())
	// Check Step 5 JS assets are embedded and served with nosniff + mini-companion route works
	d, base, sess, client := startAuthedTestDesktop(t, 0)
	for _, asset := range []string{"/js/ambient-soundscape.js", "/js/light-sketch-card.js"} {
		req, _ := http.NewRequest(http.MethodGet, base+asset, nil)
		req.AddCookie(sess)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", asset, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", asset, resp.StatusCode)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s missing nosniff header", asset)
		}
	}
	code, raw, mDoc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/mini-companion", `{"active":true}`)
	if code != http.StatusOK || mDoc["active"] != true {
		t.Fatalf("POST /api/v05-stage/mini-companion activate failed: %d %s", code, raw)
	}
	code, raw, mDoc2 := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/mini-companion", `{"active":false}`)
	if code != http.StatusOK || mDoc2["active"] != false {
		t.Fatalf("POST /api/v05-stage/mini-companion restore failed: %d %s", code, raw)
	}
	clean, chalk := stripPiggybackChalkTail("外头风有点凉，喝碗热汤。<chalk>热豆腐汤 220円</chalk>\n")
	if clean != "外头风有点凉，喝碗热汤。" || chalk != "热豆腐汤 220円" {
		t.Fatalf("stripPiggybackChalkTail mismatch: clean=%q chalk=%q", clean, chalk)
	}
	plain, emptyChalk := stripPiggybackChalkTail("普通对话不含标签")
	if plain != "普通对话不含标签" || emptyChalk != "" {
		t.Fatalf("stripPiggybackChalkTail plain mismatch: plain=%q chalk=%q", plain, emptyChalk)
	}

	// Verify /api/v05-stage/twists (lunar, diner chalkboard, shortwave callsign, paper lot tear veto, SVG sanitizer, ink dial)
	code, raw, twDoc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if code != http.StatusOK || twDoc["shortwave_callsign"] == "" || twDoc["scorecard_receipt"] == "" {
		t.Fatalf("GET /api/v05-stage/twists failed: %d %s", code, raw)
	}
	cs := twDoc["shortwave_callsign"].(string)
	code, raw, decDoc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/twists", `{"action":"decode_callsign","callsign":"`+cs+`"}`)
	if code != http.StatusOK || decDoc["ok"] != true {
		t.Fatalf("decode_callsign failed: %d %s", code, raw)
	}
	code, raw, lotDoc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/twists", `{"action":"paper_lot","drawn_option":"再看书","other_option":"关灯睡觉","user_tore_ticket":true}`)
	if code != http.StatusOK || lotDoc["chosen"] != "关灯睡觉" || lotDoc["mode"] != "TORN_TICKET_TRUE_WISH" {
		t.Fatalf("paper_lot tear veto failed: %d %s", code, raw)
	}
	code, raw, badSvg := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/twists", `{"action":"validate_svg_skin","svg_text":"<svg><script>alert(1)</script></svg>"}`)
	if code != http.StatusOK || badSvg["valid"] != false {
		t.Fatalf("validate_svg_skin must reject script: %d %s", code, raw)
	}
	code, raw, goodSvg := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/twists", `{"action":"validate_svg_skin","svg_text":"<svg><g id='sky-outside'/><g id='window-glass'/><g id='room-base'/><g id='lamp-glow'/><g id='spots'/></svg>"}`)
	if code != http.StatusOK || goodSvg["valid"] != true {
		t.Fatalf("validate_svg_skin valid 5-layer rejected: %d %s", code, raw)
	}
	code, raw, dialDoc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/twists", `{"action":"set_ink_dial","mode":"micro_amber"}`)
	if code != http.StatusOK || dialDoc["ink_dial_mode"] != "micro_amber" {
		t.Fatalf("set_ink_dial failed: %d %s", code, raw)
	}
	_ = httptest.NewRequest
}

func TestV05Step12TwistsReceiptPersistenceAndPocketPhoneWiring(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// 1. Offline twists GET must report honest offline receipt (never fake green copy)
	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, 0)
	code, raw, twOff := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if code != http.StatusOK {
		t.Fatalf("offline GET /api/v05-stage/twists: %d %s", code, raw)
	}
	offReceipt, _ := twOff["scorecard_receipt"].(string)
	if !strings.Contains(offReceipt, "未连接") {
		t.Fatalf("offline scorecard_receipt should honestly state disconnected, got %q", offReceipt)
	}

	// 2. Live mock DayPort: GET twists pulls real plain_chinese_receipt; POST set_ink_dial persists & syncs set_budget_mode
	var (
		mu             sync.Mutex
		sawBudgetMode  string
		sawBudgetAct   string
		liveReceiptTxt = "已核对本地记录：屋里 21 件可见小物均有来处，最近观察未满 7 天，暂未发现异常。"
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"step12-twists-csrf"}`))
		case "/api/phone/v02/runtime-migration":
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"data": map[string]any{
						"antipuppet_scorecard": map[string]any{
							"plain_chinese_receipt": liveReceiptTxt,
						},
					},
				})
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sawBudgetAct, _ = body["action"].(string)
			sawBudgetMode, _ = body["mode"].(string)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"data":{"budget_mode":{"mode":"LOW_BUDGET_CONSERVATION"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false}`))
		}
	}))
	defer mockDay.Close()
	u, _ := url.Parse(mockDay.URL)
	dayPort, _ := strconv.Atoi(u.Port())

	dLive, baseLive, sessLive, clientLive := startAuthedTestDesktop(t, dayPort)
	code, raw, twLive := doAuthedDesktopReq(t, clientLive, baseLive, sessLive, dLive.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if code != http.StatusOK || twLive["scorecard_receipt"] != liveReceiptTxt {
		t.Fatalf("live GET /api/v05-stage/twists receipt mismatch: got=%v want=%q (%s)", twLive["scorecard_receipt"], liveReceiptTxt, raw)
	}

	code, raw, dialLive := doAuthedDesktopReq(t, clientLive, baseLive, sessLive, dLive.csrfToken, http.MethodPost, "/api/v05-stage/twists", `{"action":"set_ink_dial","mode":"micro_amber"}`)
	if code != http.StatusOK || dialLive["ok"] != true || dialLive["ink_dial_mode"] != "micro_amber" || dialLive["budget_synced"] != true {
		t.Fatalf("live set_ink_dial failed: %d %s", code, raw)
	}
	mu.Lock()
	gotAct, gotMode := sawBudgetAct, sawBudgetMode
	mu.Unlock()
	if gotAct != "set_budget_mode" || gotMode != "LOW_BUDGET_CONSERVATION" {
		t.Fatalf("set_ink_dial did not sync budget mode: action=%q mode=%q", gotAct, gotMode)
	}

	// Simulate app restart by clearing in-memory v05InkDialMode, then reload from .nyairo-v05-ink-dial.json
	v05InkDialMu.Lock()
	v05InkDialMode = "offline_zero"
	v05InkDialMu.Unlock()
	if reloaded := loadV05InkDialMode(); reloaded != "micro_amber" {
		t.Fatalf("ink dial did not persist across reload: got %q, want micro_amber", reloaded)
	}
	if _, err := os.Stat(v05InkDialConfigPath()); err != nil {
		t.Fatalf("missing persisted ink dial config %s: %v", v05InkDialConfigPath(), err)
	}

	// 3. Proactive default quiet hours unified to 23:30 - 07:30
	pCfg := loadProactiveConfig()
	if pCfg.QuietStart != "23:30" || pCfg.QuietEnd != "07:30" {
		t.Fatalf("proactive quiet hours defaults = %s..%s, want 23:30..07:30", pCfg.QuietStart, pCfg.QuietEnd)
	}

	// 4. pocket-phone.js static wiring assertions
	ppBytes, err := os.ReadFile(filepath.Join("web", "js", "pocket-phone.js"))
	if err != nil {
		t.Fatalf("read pocket-phone.js: %v", err)
	}
	ppTxt := string(ppBytes)
	for _, mustHave := range []string{
		`action: "set_budget_mode"`,
		`setPower("NORMAL")`,
		`setPower("LOW_BUDGET_CONSERVATION")`,
		`setPower("DORMANT_NO_COGNITION")`,
		`cm.palette_studies`,
		`cm.reading_uncertainty_marks`,
		`正在核对本地真实度回执`,
	} {
		if !strings.Contains(ppTxt, mustHave) {
			t.Fatalf("pocket-phone.js missing expected wiring %q", mustHave)
		}
	}
	for _, mustNotHave := range []string{
		`action: "set_runtime_mode"`,
		`setPower("low_budget_conservation")`,
		`刚核对完本地记录：屋里小物都有真实来处`,
	} {
		if strings.Contains(ppTxt, mustNotHave) {
			t.Fatalf("pocket-phone.js still contains stale/fake string %q", mustNotHave)
		}
	}
}
