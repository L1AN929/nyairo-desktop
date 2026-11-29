package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
)

func TestV05WindowRoofGeometryMinWidthAndNarrowProtection(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	defer SetPreNarrowStateForTest(WindowState{})
	defer ExitMiniCompanionMode(nil)

	if minWinW != 320 || normalDesktopMinW != 680 || minWinH != 620 {
		t.Fatalf("unexpected window constants: minWinW=%d normalDesktopMinW=%d minWinH=%d", minWinW, normalDesktopMinW, minWinH)
	}

	// 1. 1180x830 -> narrow 340x620 -> CaptureWindowStateFromRect returns 1180x830
	wNormal := px(1180)
	hNormal := px(830)
	normal := WindowState{X: 120, Y: 90, W: wNormal, H: hNormal, Maximized: false, Valid: true}
	SetPreNarrowStateForTest(normal)

	narrowRc := rectT{L: 16, T: 40, R: 16 + int32(px(340)), B: 40 + int32(px(620))}
	captured := CaptureWindowStateFromRect(narrowRc, false)
	if !captured.Valid || captured.W != wNormal || captured.H != hNormal || captured.X != 120 || captured.Y != 90 {
		t.Fatalf("expected narrow capture to preserve pre-narrow %dx%d, got %+v", wNormal, hNormal, captured)
	}

	// 2. loadWindowState rejects any saved width < px(normalDesktopMinW)
	saveWindowState(WindowState{X: 100, Y: 100, W: px(340), H: px(640), Valid: true})
	if loaded := loadWindowState(); loaded.Valid {
		t.Fatalf("loadWindowState must reject narrow <680px geometry, got %+v", loaded)
	}
	saveWindowState(WindowState{X: 100, Y: 100, W: px(679), H: px(640), Valid: true})
	if loaded := loadWindowState(); loaded.Valid {
		t.Fatalf("loadWindowState must reject 679px geometry, got %+v", loaded)
	}

	// Valid >= 680px saved window.json loads cleanly and acts as fallback when narrowPreState is empty
	saveWindowState(WindowState{X: 140, Y: 80, W: wNormal, H: hNormal, Valid: true})
	loaded := loadWindowState()
	if !loaded.Valid || loaded.W != wNormal || loaded.H != hNormal {
		t.Fatalf("loadWindowState should accept %dx%d, got %+v", wNormal, hNormal, loaded)
	}
	SetPreNarrowStateForTest(WindowState{})
	fallbackCap := CaptureWindowStateFromRect(narrowRc, false)
	if !fallbackCap.Valid || fallbackCap.W != wNormal || fallbackCap.H != hNormal {
		t.Fatalf("expected narrow capture fallback to valid window.json %dx%d, got %+v", wNormal, hNormal, fallbackCap)
	}

	// 3. preMiniState precedence stays intact above narrowPreState
	SetPreNarrowStateForTest(normal)
	miniPre := WindowState{X: 200, Y: 110, W: px(1280), H: px(820), Valid: true}
	EnterMiniCompanionMode(nil, miniPre)
	gotMini := CaptureWindowStateFromRect(narrowRc, false)
	if !gotMini.Valid || gotMini.W != miniPre.W || gotMini.H != miniPre.H {
		t.Fatalf("preMiniState must take precedence over narrowPreState, got %+v", gotMini)
	}
	ExitMiniCompanionMode(nil)
}

func TestV05WindowRoofOpticsDockSecondaryAndLock(t *testing.T) {
	ResetWindowRoofOpticsForTest()
	defer ResetWindowRoofOpticsForTest()

	work := rectT{L: 0, T: 0, R: 1920, B: 1040}
	nowMs := int64(1763560000000)

	// Left dock on primary monitor
	leftRc := rectT{L: 8, T: 60, R: 8 + int32(px(900)), B: 60 + int32(px(760))}
	optL, mon1, tr1 := classifyWindowRoofOptics(leftRc, work, 0x101, true, false, 0, 0, nowMs)
	if optL.DockSide != "left" || optL.EffectiveLightSide != "left" || optL.IsSecondaryMonitor || tr1 || optL.CorridorTransitAtMs != 0 || optL.IsNarrowPeep {
		t.Fatalf("left dock mismatch: %+v transit=%v", optL, tr1)
	}

	// Right dock on primary monitor (same monitor -> no corridor transit)
	rightRc := rectT{L: 1920 - int32(px(900)) - 10, T: 60, R: 1920 - 10, B: 60 + int32(px(760))}
	optR, mon2, tr2 := classifyWindowRoofOptics(rightRc, work, 0x101, true, false, mon1, optL.CorridorTransitAtMs, nowMs+1000)
	if optR.DockSide != "right" || optR.EffectiveLightSide != "right" || tr2 || optR.CorridorTransitAtMs != 0 {
		t.Fatalf("right dock mismatch: %+v transit=%v", optR, tr2)
	}

	// Center dock
	centerRc := rectT{L: 400, T: 100, R: 400 + int32(px(900)), B: 100 + int32(px(760))}
	optC, _, _ := classifyWindowRoofOptics(centerRc, work, 0x101, true, false, mon2, 0, nowMs+2000)
	if optC.DockSide != "center" || optC.EffectiveLightSide != "center" {
		t.Fatalf("center dock mismatch: %+v", optC)
	}

	// Move to secondary monitor -> detects secondary & stamps corridor_transit_at_ms
	secWork := rectT{L: 1920, T: 0, R: 3840, B: 1040}
	secLeft := rectT{L: 1925, T: 80, R: 1925 + int32(px(420)), B: 80 + int32(px(640))}
	optSec, _, trSec := classifyWindowRoofOptics(secLeft, secWork, 0x202, false, false, mon2, 0, nowMs+5000)
	if !optSec.IsSecondaryMonitor || !trSec || optSec.CorridorTransitAtMs != nowMs+5000 || optSec.DockSide != "left" || !optSec.IsNarrowPeep {
		t.Fatalf("secondary monitor transit & narrow peep mismatch: %+v transit=%v", optSec, trSec)
	}

	// lock_default_light overrides left/right dock to center
	optLocked, _, _ := classifyWindowRoofOptics(leftRc, work, 0x101, true, true, mon1, 0, nowMs+6000)
	if optLocked.DockSide != "left" || !optLocked.LockDefaultLight || optLocked.EffectiveLightSide != "center" {
		t.Fatalf("lock_default_light override mismatch: %+v", optLocked)
	}
}

func TestV05WindowRoofTinMemoTimeParser(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	// 2026-11-19 is Thursday 14:00+08:00
	now := time.Date(2026, 11, 19, 14, 0, 0, 0, loc)

	cases := []struct {
		text     string
		wantHHMM string
		wantDate string
		wantDue  bool
	}{
		{"16:30 取快递", "16:30", "2026-11-19", false},
		{"09:15 交水电费", "09:15", "2026-11-19", true},
		{"下午四点开会", "16:00", "2026-11-19", false},
		{"四点半喝茶", "16:30", "2026-11-19", false},
		{"明早九点出门", "09:00", "2026-11-20", false},
		{"周五四点拿干洗大衣", "16:00", "2026-11-20", false},
		{"今晚八点十五散步", "20:15", "2026-11-19", false},
		{"凌晨三点看流星", "03:00", "2026-11-19", true},
		{"明天上午十点一刻复诊", "10:15", "2026-11-20", false},
		{"顺手买一瓶苏打水", "", "", false},
	}

	for _, tc := range cases {
		hhmm, iso, isDue := parseTinMemoDueTime(tc.text, now)
		if hhmm != tc.wantHHMM {
			t.Errorf("%q: due_hhmm=%q want %q (iso=%q)", tc.text, hhmm, tc.wantHHMM, iso)
		}
		if tc.wantDate == "" {
			if iso != "" || isDue {
				t.Errorf("%q: expected empty due_at_iso and isDue=false, got iso=%q isDue=%v", tc.text, iso, isDue)
			}
		} else {
			if !strings.HasPrefix(iso, tc.wantDate+"T"+tc.wantHHMM) {
				t.Errorf("%q: due_at_iso=%q want prefix %q", tc.text, iso, tc.wantDate+"T"+tc.wantHHMM)
			}
			if isDue != tc.wantDue {
				t.Errorf("%q: isDue=%v want %v", tc.text, isDue, tc.wantDue)
			}
		}
	}
}

func TestV05WindowRoofAndPadZeroWriteGuardsDWMAndPersistence(t *testing.T) {
	tmpLocal := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpLocal)
	ResetWindowRoofOpticsForTest()
	defer ResetWindowRoofOpticsForTest()
	defer func() {
		applyWindowTheme(nil, false)
		setWindowBedtimeTint(nil, false)
	}()

	var upstreamHits int64
	spyUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&upstreamHits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer spyUp.Close()

	d := &Desktop{
		csrfToken:          "csrf-roof-test",
		sessionToken:       "local-sess-tok",
		pairedSessionToken: "paired-remote-tok",
		cfg:                Config{DayPort: v08TestPort(t, spyUp)},
	}
	mux := http.NewServeMux()
	d.registerV05WindowRoofRoutes(mux)

	localReq := func(method, route, body string, withCSRF bool) *httptest.ResponseRecorder {
		var rdr *strings.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		} else {
			rdr = strings.NewReader("")
		}
		req := httptest.NewRequest(method, route, rdr)
		req.RemoteAddr = "127.0.0.1:45123"
		if withCSRF {
			req.Header.Set("X-Nyairo-CSRF", d.csrfToken)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. 100% Zero-Write GET on BOTH /api/v05/window-roof & /api/v05/window-roof/pad
	recRoofGet := localReq(http.MethodGet, v05WindowRoofRoute, "", false)
	if recRoofGet.Code != http.StatusOK {
		t.Fatalf("GET window-roof failed: %d %s", recRoofGet.Code, recRoofGet.Body.String())
	}
	var roofDoc map[string]any
	_ = json.Unmarshal(recRoofGet.Body.Bytes(), &roofDoc)
	if roofDoc["ok"] != true || roofDoc["zero_write"] != true || roofDoc["llm_calls"].(float64) != 0 {
		t.Fatalf("unexpected GET window-roof body: %s", recRoofGet.Body.String())
	}

	recPadGet := localReq(http.MethodGet, v05WindowRoofPadRoute, "", false)
	if recPadGet.Code != http.StatusOK {
		t.Fatalf("GET window-roof/pad failed: %d %s", recPadGet.Code, recPadGet.Body.String())
	}
	var padDoc map[string]any
	_ = json.Unmarshal(recPadGet.Body.Bytes(), &padDoc)
	if padDoc["ok"] != true || padDoc["zero_write"] != true || padDoc["llm_calls"].(float64) != 0 {
		t.Fatalf("unexpected GET window-roof/pad body: %s", recPadGet.Body.String())
	}

	// Verify ZERO files or directories created on GET!
	if _, err := os.Stat(appDataDir()); !os.IsNotExist(err) {
		t.Fatalf("zero-write GET must NOT create %s, stat err=%v", appDataDir(), err)
	}
	if _, err := os.Stat(windowRoofPath()); !os.IsNotExist(err) {
		t.Fatalf("zero-write GET must NOT create window_roof.json")
	}
	if _, err := os.Stat(windowPadPath()); !os.IsNotExist(err) {
		t.Fatalf("zero-write GET must NOT create window_pad.json")
	}

	// 2. CSRF 403 on POST to both routes
	for _, tc := range []struct {
		route string
		body  string
	}{
		{v05WindowRoofRoute, `{"action":"set_light_lock","lock_default_light":true}`},
		{v05WindowRoofPadRoute, `{"action":"save_outer_draft","text":"草稿"}`},
	} {
		rec := localReq(http.MethodPost, tc.route, tc.body, false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "FORBIDDEN_CSRF") {
			t.Fatalf("%s missing CSRF expected 403 FORBIDDEN_CSRF, got %d %s", tc.route, rec.Code, rec.Body.String())
		}
	}

	// 3. Remote 403 DEPLOYER_LOCAL_ONLY on pad GET/POST & DWM mutations
	remoteCases := []struct {
		method string
		route  string
		body   string
		paired bool
	}{
		{http.MethodGet, v05WindowRoofPadRoute, "", false},
		{http.MethodGet, v05WindowRoofPadRoute, "", true},
		{http.MethodPost, v05WindowRoofPadRoute, `{"action":"save_outer_draft","text":"remote"}`, false},
		{http.MethodPost, v05WindowRoofPadRoute, `{"action":"save_outer_draft","text":"remote"}`, true},
		{http.MethodPost, v05WindowRoofRoute, `{"action":"set_bedtime_alarm","enabled":true,"bedtime_hhmm":"00:30"}`, true},
		{http.MethodPost, v05WindowRoofRoute, `{"action":"toggle_ceiling_cord","override_bright":true}`, false},
		{http.MethodPost, v05WindowRoofRoute, `{"action":"sync_bedtime_dwm","active":true}`, false},
	}
	for _, rc := range remoteCases {
		req := httptest.NewRequest(rc.method, rc.route, strings.NewReader(rc.body))
		if rc.paired {
			req.RemoteAddr = "127.0.0.1:45123"
			req.AddCookie(&http.Cookie{Name: "nyairo_session", Value: d.pairedSessionToken})
		} else {
			req.RemoteAddr = "100.88.12.9:54321"
		}
		if rc.method == http.MethodPost {
			req.Header.Set("X-Nyairo-CSRF", d.csrfToken)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "DEPLOYER_LOCAL_ONLY") {
			t.Fatalf("remote %s %s (paired=%v) expected 403 DEPLOYER_LOCAL_ONLY, got %d %s", rc.method, rc.route, rc.paired, rec.Code, rec.Body.String())
		}
	}

	// 4. Local pad save_outer_draft persists 0600 window_pad.json with ZERO upstream HTTP calls
	recSave := localReq(http.MethodPost, v05WindowRoofPadRoute, `{"action":"save_outer_draft","text":"窗沿本机备忘：明天记得修剪绿植"}`, true)
	if recSave.Code != http.StatusOK {
		t.Fatalf("save_outer_draft failed: %d %s", recSave.Code, recSave.Body.String())
	}
	if atomic.LoadInt64(&upstreamHits) != 0 {
		t.Fatalf("save_outer_draft MUST make zero upstream calls, got %d", atomic.LoadInt64(&upstreamHits))
	}
	padBytes, err := os.ReadFile(windowPadPath())
	if err != nil || !strings.Contains(string(padBytes), "明天记得修剪绿植") {
		t.Fatalf("window_pad.json not persisted properly: err=%v content=%q", err, string(padBytes))
	}

	// 5. > 80 runes rejected with 400 PAD_NOTE_TOO_LONG_FOR_PAPERWEIGHT (zero upstream calls)
	longNote := strings.Repeat("风", 81)
	recLong := localReq(http.MethodPost, v05WindowRoofPadRoute, `{"action":"fold_into_room","text":"`+longNote+`"}`, true)
	if recLong.Code != http.StatusBadRequest || !strings.Contains(recLong.Body.String(), "PAD_NOTE_TOO_LONG_FOR_PAPERWEIGHT") {
		t.Fatalf(">80 rune fold_into_room expected 400 PAD_NOTE_TOO_LONG_FOR_PAPERWEIGHT, got %d %s", recLong.Code, recLong.Body.String())
	}
	if atomic.LoadInt64(&upstreamHits) != 0 {
		t.Fatalf("rejected >80 rune fold_into_room must make zero upstream calls, got %d", atomic.LoadInt64(&upstreamHits))
	}

	// 6. Bedtime alarm, DWM walnut-espresso tint toggle & clean restore across dark/light themes
	recBadTime := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"set_bedtime_alarm","enabled":true,"bedtime_hhmm":"25:99"}`, true)
	if recBadTime.Code != http.StatusBadRequest || !strings.Contains(recBadTime.Body.String(), "INVALID_TIME_HHMM") {
		t.Fatalf("invalid HH:MM expected 400 INVALID_TIME_HHMM, got %d %s", recBadTime.Code, recBadTime.Body.String())
	}

	applyWindowTheme(nil, false)
	recAlarm := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"set_bedtime_alarm","enabled":true,"bedtime_hhmm":"00:30"}`, true)
	if recAlarm.Code != http.StatusOK {
		t.Fatalf("set_bedtime_alarm failed: %d %s", recAlarm.Code, recAlarm.Body.String())
	}
	recTintOn := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"sync_bedtime_dwm","active":true,"mark_water_date":"2026-11-19"}`, true)
	if recTintOn.Code != http.StatusOK {
		t.Fatalf("sync_bedtime_dwm active=true failed: %d %s", recTintOn.Code, recTintOn.Body.String())
	}
	light, bedtime, capCol, borderCol := getWindowThemeState()
	if light || !bedtime || borderCol != colorDarkBedtimeBorder || capCol != colorDarkBedtimeCaption {
		t.Fatalf("dark bedtime tint mismatch: light=%v bedtime=%v cap=0x%08X border=0x%08X", light, bedtime, capCol, borderCol)
	}

	// Switching theme to light while bedtime is active switches border to light walnut (0x004F6B8C)
	applyWindowTheme(nil, true)
	light, bedtime, capCol, borderCol = getWindowThemeState()
	if !light || !bedtime || borderCol != colorLightBedtimeBorder || capCol != colorLightBedtimeCaption {
		t.Fatalf("light bedtime tint mismatch: light=%v bedtime=%v cap=0x%08X border=0x%08X", light, bedtime, capCol, borderCol)
	}

	// Ceiling pull-cord override clears DWM bedtime tint cleanly back to normal light border
	recCord := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"toggle_ceiling_cord","override_bright":true}`, true)
	if recCord.Code != http.StatusOK || !strings.Contains(recCord.Body.String(), `"tonight_override_bright":true`) {
		t.Fatalf("toggle_ceiling_cord override=true failed: %d %s", recCord.Code, recCord.Body.String())
	}
	light, bedtime, _, borderCol = getWindowThemeState()
	if !light || bedtime || borderCol != colorLightBorder {
		t.Fatalf("pull-cord restore light border mismatch: light=%v bedtime=%v border=0x%08X", light, bedtime, borderCol)
	}

	// Switching back to dark restores normal dark border
	applyWindowTheme(nil, false)
	light, bedtime, _, borderCol = getWindowThemeState()
	if light || bedtime || borderCol != colorDarkBorder {
		t.Fatalf("dark normal border mismatch: light=%v bedtime=%v border=0x%08X", light, bedtime, borderCol)
	}

	// Re-engaging pull-cord (override_bright=false while enabled=true) re-applies dark walnut border, then disabling alarm clears it
	recCordOff := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"toggle_ceiling_cord","override_bright":false}`, true)
	if recCordOff.Code != http.StatusOK {
		t.Fatalf("toggle_ceiling_cord override=false failed: %d %s", recCordOff.Code, recCordOff.Body.String())
	}
	if _, bt, _, bc := getWindowThemeState(); !bt || bc != colorDarkBedtimeBorder {
		t.Fatalf("expected bedtime tint re-applied on cord reset, got bt=%v border=0x%08X", bt, bc)
	}
	recAlarmOff := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"set_bedtime_alarm","enabled":false}`, true)
	if recAlarmOff.Code != http.StatusOK {
		t.Fatalf("set_bedtime_alarm enabled=false failed: %d %s", recAlarmOff.Code, recAlarmOff.Body.String())
	}
	if _, bt, _, bc := getWindowThemeState(); bt || bc != colorDarkBorder {
		t.Fatalf("disabling bedtime alarm must clear DWM tint, got bt=%v border=0x%08X", bt, bc)
	}

	// 7. Tin box store / dismiss + sill cup sip + light lock persistence
	recMemo := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"store_tin_memo","text":"周五四点拿干洗大衣"}`, true)
	if recMemo.Code != http.StatusOK || !strings.Contains(recMemo.Body.String(), `"due_hhmm":"16:00"`) {
		t.Fatalf("store_tin_memo failed: %d %s", recMemo.Code, recMemo.Body.String())
	}
	recSip := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"sip_sill_cup","drink_sig":"warm_tea_20261119"}`, true)
	if recSip.Code != http.StatusOK || !strings.Contains(recSip.Body.String(), `"last_sipped_sig":"warm_tea_20261119"`) {
		t.Fatalf("sip_sill_cup failed: %d %s", recSip.Code, recSip.Body.String())
	}
	recLock := localReq(http.MethodPost, v05WindowRoofRoute, `{"action":"set_light_lock","lock_default_light":true}`, true)
	if recLock.Code != http.StatusOK || !strings.Contains(recLock.Body.String(), `"lock_default_light":true`) {
		t.Fatalf("set_light_lock failed: %d %s", recLock.Code, recLock.Body.String())
	}
}

func TestV05HomeCraftSignalCrumpledDraftPrivacyGate(t *testing.T) {
	// 1. Recursive 400 RAW_TEXT_FORBIDDEN on top-level & nested keys BEFORE generic validation
	forbiddenPayloads := []map[string]any{
		{"text": "secret draft"},
		{"content": "secret content"},
		{"note": "secret note"},
		{"draft": "secret draft"},
		{"RAW_TEXT": "upper case"},
		{"user_note_cn": "substring note"},
		{"disposal_kind": "invalid_kind", "body": "must hit RAW_TEXT_FORBIDDEN first"},
		{"disposal_kind": "wastebasket", "meta": map[string]any{"nested_draft": "hidden"}},
		{"disposal_kind": "winter_hearth", "items": []any{map[string]any{"Content": "nested in slice"}}},
		{"message": "no messages"},
		{"base64": "YWJj"},
	}
	for i, raw := range forbiddenPayloads {
		clean, code, errBody := buildV05HomeCraftPartnerPayload("signal_crumpled_draft", raw)
		if clean != nil || code != http.StatusBadRequest || errBody["reason_code"] != "RAW_TEXT_FORBIDDEN" || errBody["error"] != "RAW_TEXT_FORBIDDEN" {
			t.Fatalf("case %d (%+v) expected 400 RAW_TEXT_FORBIDDEN, got code=%d body=%+v clean=%+v", i, raw, code, errBody, clean)
		}
	}

	// 2. Invalid disposal_kind without forbidden keys -> 400 INVALID_FIELDS
	if _, code, errBody := buildV05HomeCraftPartnerPayload("signal_crumpled_draft", map[string]any{
		"disposal_kind": "bonfire",
	}); code != http.StatusBadRequest || errBody["error"] != "INVALID_FIELDS" {
		t.Fatalf("invalid disposal_kind expected 400 INVALID_FIELDS, got code=%d body=%+v", code, errBody)
	}

	// 3. Valid passthrough with default wastebasket & winter_hearth, freshly minted operation_key, ZERO actor_side
	for _, tc := range []struct {
		raw      map[string]any
		wantKind string
	}{
		{map[string]any{"actor_side": "subject", "operation_key": "FORGED"}, "wastebasket"},
		{map[string]any{"disposal_kind": "winter_hearth", "actor_side": "subject", "author_side": "subject"}, "winter_hearth"},
	} {
		clean, code, errBody := buildV05HomeCraftPartnerPayload("signal_crumpled_draft", tc.raw)
		if code != 0 || errBody != nil {
			t.Fatalf("valid signal_crumpled_draft failed: code=%d err=%+v", code, errBody)
		}
		if clean["action"] != "signal_crumpled_draft" || clean["disposal_kind"] != tc.wantKind {
			t.Fatalf("unexpected clean payload: %+v", clean)
		}
		if _, hasActor := clean["actor_side"]; hasActor {
			t.Fatalf("clean payload MUST NOT contain actor_side: %+v", clean)
		}
		if _, hasAuthor := clean["author_side"]; hasAuthor {
			t.Fatalf("clean payload MUST NOT contain author_side: %+v", clean)
		}
		if opk, _ := clean["operation_key"].(string); !strings.HasPrefix(opk, "op_v05hc_") || opk == "FORGED" {
			t.Fatalf("must freshly mint operation_key, got %q", opk)
		}
		if len(clean) != 3 {
			t.Fatalf("expected strictly 3 keys in clean payload, got %+v", clean)
		}
	}
}

func TestV05WindowRoofOwnedFilesHygiene(t *testing.T) {
	const bannedPronoun = "\u5979"
	const bannedName = "\u5343\u4ee3"

	// All 7 owned Go files must be pure LF without UTF-8 BOM
	allOwned := []string{
		"windowstate.go",
		"titlebar.go",
		"theme_windows.go",
		"desktop.go",
		"v05_living_world.go",
		"v05_window_roof.go",
		"v05_window_roof_test.go",
	}
	for _, fp := range allOwned {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("%s must not have UTF-8 BOM", fp)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF line endings", fp)
		}
	}

	// New & living-world Go files must have zero unicode.So emojis and strictly neutral TA
	strictNeutral := []string{
		"v05_living_world.go",
		"v05_window_roof.go",
		"v05_window_roof_test.go",
	}
	for _, fp := range strictNeutral {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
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
	}
}

func TestV05WindowRoofCrossStackRealPython(t *testing.T) {
	backendRoot := `D:\nyairo-rc1-body-backend`
	if _, err := os.Stat(filepath.Join(backendRoot, "components", "phone", "server.py")); err != nil {
		t.Skip("backend repository not found at D:\\nyairo-rc1-body-backend")
	}
	pythonBin := "python"
	if _, err := exec.LookPath(pythonBin); err != nil {
		pythonBin = "python3"
		if _, err2 := exec.LookPath(pythonBin); err2 != nil {
			t.Skip("python not available on Windows PATH for live cross-stack test")
		}
	}

	t.Setenv("LOCALAPPDATA", t.TempDir())
	pyRoot := t.TempDir()
	portFile := filepath.Join(pyRoot, "port.txt")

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
srv = ps.PhoneHTTPServer(("127.0.0.1", 0), service=svc, csrf_token="live-py-roof-csrf")
pathlib.Path(sys.argv[2]).write_text(str(srv.server_address[1]), encoding="utf-8")
srv.serve_forever()
`
	cmd := exec.Command(pythonBin, "-B", "-c", pyScript, pyRoot, portFile)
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
		csrfToken: "csrf-live-roof",
		cfg:       Config{DayPort: pyPort},
	}
	mux := http.NewServeMux()
	dLive.registerV05WindowRoofRoutes(mux)
	dLive.registerV05LivingWorldRoutes(mux)

	postLocal := func(route string, body map[string]any) (int, map[string]any, string) {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(raw))
		req.RemoteAddr = "127.0.0.1:49200"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nyairo-CSRF", dLive.csrfToken)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		return rec.Code, doc, rec.Body.String()
	}

	// 1. save_outer_draft must NEVER touch Python backend
	code, saveDoc, saveRaw := postLocal(v05WindowRoofPadRoute, map[string]any{
		"action": "save_outer_draft",
		"text":   "晚风凉，桌上有刚泡好的焙茶，回来趁热喝。",
	})
	if code != http.StatusOK || saveDoc["ok"] != true {
		t.Fatalf("save_outer_draft failed: %d %s", code, saveRaw)
	}
	if _, err := os.Stat(filepath.Join(pyRoot, "phone", "v08_living_traces.json")); !os.IsNotExist(err) {
		t.Fatalf("save_outer_draft must NOT write Python living_traces state")
	}

	// 2. fold_into_room -> real Python /api/phone/v08/living-traces leave_partner_trace (fade_mode=until_touched)
	code, foldDoc, foldRaw := postLocal(v05WindowRoofPadRoute, map[string]any{
		"action": "fold_into_room",
		"text":   "晚风凉，桌上有刚泡好的焙茶，回来趁热喝。",
	})
	if code != http.StatusOK || foldDoc["ok"] != true {
		t.Fatalf("fold_into_room against real Python failed: %d %s", code, foldRaw)
	}
	traceID, _ := foldDoc["trace_id"].(string)
	if traceID == "" {
		t.Fatalf("fold_into_room missing real trace_id: %s", foldRaw)
	}
	padAfterFold, _ := foldDoc["pad"].(map[string]any)
	if padAfterFold["folded_in"] != true || padAfterFold["folded_trace_id"] != traceID {
		t.Fatalf("unexpected pad state after fold: %+v", padAfterFold)
	}

	// Verify trace truly exists on real Python backend with fade_mode == until_touched
	ltDoc, ltCode, ltErr := dLive.phoneGetJSON("/api/phone/v08/living-traces", 4*time.Second)
	if ltErr != nil || ltCode != http.StatusOK || ltDoc == nil {
		t.Fatalf("GET /api/phone/v08/living-traces failed: code=%d err=%v", ltCode, ltErr)
	}
	traces, _ := ltDoc["active_traces"].([]any)
	foundTrace := false
	for _, item := range traces {
		tm, _ := item.(map[string]any)
		if tm["trace_id"] == traceID {
			foundTrace = true
			if tm["fade_mode"] != "until_touched" || tm["state_sticker_cn"] != "晚风凉，桌上有刚泡好的焙茶，回来趁热喝。" {
				t.Fatalf("unexpected trace row on real Python backend: %+v", tm)
			}
		}
	}
	if !foundTrace {
		t.Fatalf("folded trace_id %q not found in real Python active_traces: %+v", traceID, traces)
	}

	// 3. retract_from_room -> real Python clear_partner_trace, preserves outer_text 100% intact
	code, retDoc, retRaw := postLocal(v05WindowRoofPadRoute, map[string]any{
		"action": "retract_from_room",
	})
	if code != http.StatusOK || retDoc["ok"] != true || retDoc["upstream_cleared"] != true {
		t.Fatalf("retract_from_room failed: %d %s", code, retRaw)
	}
	padAfterRetract, _ := retDoc["pad"].(map[string]any)
	if padAfterRetract["folded_in"] != false || padAfterRetract["folded_trace_id"] != "" ||
		padAfterRetract["outer_text"] != "晚风凉，桌上有刚泡好的焙茶，回来趁热喝。" {
		t.Fatalf("retract_from_room must restore folded_in=false and preserve outer_text: %+v", padAfterRetract)
	}

	// Verify trace is genuinely removed from real Python backend
	ltDoc2, ltCode2, ltErr2 := dLive.phoneGetJSON("/api/phone/v08/living-traces", 4*time.Second)
	if ltErr2 != nil || ltCode2 != http.StatusOK || ltDoc2 == nil {
		t.Fatalf("second GET /api/phone/v08/living-traces failed: code=%d err=%v", ltCode2, ltErr2)
	}
	if traces2, _ := ltDoc2["active_traces"].([]any); len(traces2) != 0 {
		t.Fatalf("expected active_traces empty after retract_from_room, got %+v", traces2)
	}

	// 4. signal_crumpled_draft: Go gateway blocks RAW_TEXT_FORBIDDEN (zero Python write), then valid passthrough lands in real Python!
	code, badDoc, badRaw := postLocal(v05HomeCraftRoute, map[string]any{
		"action":        "signal_crumpled_draft",
		"disposal_kind": "wastebasket",
		"draft":         "NEVER_UPLOAD_THIS_TEXT",
	})
	if code != http.StatusBadRequest || badDoc["reason_code"] != "RAW_TEXT_FORBIDDEN" {
		t.Fatalf("Go gateway expected 400 RAW_TEXT_FORBIDDEN, got %d %s", code, badRaw)
	}
	if _, err := os.Stat(filepath.Join(pyRoot, "world", "v05_home_craft.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected signal_crumpled_draft must NOT create Python v05_home_craft.json")
	}

	code, okDoc, okRaw := postLocal(v05HomeCraftRoute, map[string]any{
		"action":        "signal_crumpled_draft",
		"disposal_kind": "winter_hearth",
		"actor_side":    "subject", // stripped by Go gateway
	})
	if code != http.StatusOK || okDoc["ok"] != true {
		t.Fatalf("valid signal_crumpled_draft cross-stack failed: %d %s", code, okRaw)
	}
	if !strings.Contains(okRaw, `"disposal_kind":"winter_hearth"`) || strings.Contains(okRaw, "NEVER_UPLOAD_THIS_TEXT") {
		t.Fatalf("unexpected signal_crumpled_draft response: %s", okRaw)
	}
}
