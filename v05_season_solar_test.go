package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"
)

func TestV05SeasonSolarTerms2024To2030(t *testing.T) {
	keyDates := []struct {
		iso       string
		wantIdx   int
		wantName  string
		wantDay   bool
		wantNext  string
		wantCalSn string
	}{
		{"2026-01-01T10:00:00+08:00", 23, "冬至", false, "小寒", "winter"},
		{"2026-01-05T10:00:00+08:00", 0, "小寒", true, "大寒", "winter"},
		{"2026-02-04T10:00:00+08:00", 2, "立春", true, "雨水", "spring"},
		{"2026-02-18T10:00:00+08:00", 3, "雨水", true, "惊蛰", "spring"},
		{"2026-03-20T10:00:00+08:00", 5, "春分", true, "清明", "spring"},
		{"2026-06-21T10:00:00+08:00", 11, "夏至", true, "小暑", "summer"},
		{"2026-08-07T10:00:00+08:00", 14, "立秋", true, "处暑", "autumn"},
		{"2026-09-23T10:00:00+08:00", 17, "秋分", true, "寒露", "autumn"},
		{"2026-11-07T10:00:00+08:00", 20, "立冬", true, "小雪", "winter"},
		{"2026-11-19T19:00:00+08:00", 20, "立冬", false, "小雪", "winter"},
		{"2026-11-22T10:00:00+08:00", 21, "小雪", true, "大雪", "winter"},
		{"2026-12-22T10:00:00+08:00", 23, "冬至", true, "小寒", "winter"},
		{"2026-12-29T10:00:00+08:00", 23, "冬至", false, "小寒", "winter"},
	}

	for _, tc := range keyDates {
		dt, err := time.Parse(time.RFC3339, tc.iso)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.iso, err)
		}
		pulse := computeSeasonSolarPulseGo(dt, "", "clear")
		st := stageMap(pulse, "solar_term")
		if st == nil {
			t.Fatalf("%s missing solar_term map", tc.iso)
		}
		gotIdx, _ := stageInt(st, "solar_term_idx")
		gotName := stageStr(st, "term_name_cn")
		gotIsDay, _ := stageBool(st, "is_term_day")
		gotNext := stageStr(st, "next_term_name_cn")
		gotSeason := stageStr(pulse, "season")
		if gotIdx != tc.wantIdx || gotName != tc.wantName || gotIsDay != tc.wantDay || gotNext != tc.wantNext || gotSeason != tc.wantCalSn {
			t.Fatalf("%s mismatch: got=(idx=%d name=%q isDay=%v next=%q season=%q) want=(idx=%d name=%q isDay=%v next=%q season=%q)",
				tc.iso, gotIdx, gotName, gotIsDay, gotNext, gotSeason, tc.wantIdx, tc.wantName, tc.wantDay, tc.wantNext, tc.wantCalSn)
		}
		if pulse["llm_calls"] != 0 || pulse["zero_write"] != true {
			t.Fatalf("%s must report llm_calls=0 and zero_write=true, got %+v", tc.iso, pulse)
		}
		anti := stageMap(pulse, "anti_chore_contract")
		if anti == nil || anti["check_in_debt"] != false || anti["forced_greeting"] != false || anti["affection_points"] != false {
			t.Fatalf("%s invalid anti_chore_contract: %+v", tc.iso, anti)
		}
	}

	// Exhaustive 2024..2030 x 24 solar-term exact day & day-before boundary check
	for year := 2024; year <= 2030; year++ {
		for idx := 0; idx < 24; idx++ {
			row := v05SolarTerms24[idx]
			day := solarTermDayOfMonthGo(year, idx)
			exactDt := time.Date(year, time.Month(row.Month), day, 12, 0, 0, 0, v05SeasonTZ)
			pExact := computeSeasonSolarPulseGo(exactDt, "", "clear")
			stExact := stageMap(pExact, "solar_term")
			gotIdx, _ := stageInt(stExact, "solar_term_idx")
			gotDayFlag, _ := stageBool(stExact, "is_term_day")
			gotSince, _ := stageInt(stExact, "days_since_term")
			if gotIdx != idx || stageStr(stExact, "term_name_cn") != row.TermNameCN || !gotDayFlag || gotSince != 0 {
				t.Fatalf("year=%d idx=%d date=%s mismatch: %+v", year, idx, exactDt.Format("2006-01-02"), stExact)
			}

			prevDt := exactDt.AddDate(0, 0, -1)
			pPrev := computeSeasonSolarPulseGo(prevDt, "", "clear")
			stPrev := stageMap(pPrev, "solar_term")
			prevDayFlag, _ := stageBool(stPrev, "is_term_day")
			prevUntil, _ := stageInt(stPrev, "days_until_next_term")
			prevNextIdx, _ := stageInt(stPrev, "next_term_idx")
			if prevDayFlag || prevUntil != 1 || prevNextIdx != idx {
				t.Fatalf("year=%d idx=%d prev=%s boundary mismatch: %+v", year, idx, prevDt.Format("2006-01-02"), stPrev)
			}
		}
	}

	// Verify microclimate monotonicity & explicit_season override
	refDt := time.Date(2026, 11, 19, 14, 0, 0, 0, v05SeasonTZ)
	teaMul := map[string]float64{}
	frostMul := map[string]float64{}
	wantSun := map[string]string{
		"spring": "06:30-18:00",
		"summer": "05:30-19:30",
		"autumn": "06:30-17:30",
		"winter": "07:45-16:30",
	}
	for _, s := range []string{"spring", "summer", "autumn", "winter"} {
		p := computeSeasonSolarPulseGo(refDt, s, "clear")
		if stageStr(p, "season_source") != "world_state_override" || stageStr(p, "season") != s {
			t.Fatalf("override %s failed: %+v", s, p)
		}
		mc := stageMap(p, "microclimate")
		if stageStr(mc, "sunlight_window") != wantSun[s] {
			t.Fatalf("%s sunlight_window=%q want %q", s, stageStr(mc, "sunlight_window"), wantSun[s])
		}
		tm, _ := stageFloat(mc, "tea_cooling_multiplier")
		fm, _ := stageFloat(mc, "frost_melt_multiplier")
		teaMul[s] = tm
		frostMul[s] = fm
		tweaks := stageMap(p, "regular_seasonal_tweaks")
		if len(tweaks) != 5 {
			t.Fatalf("%s expected 5 regular_seasonal_tweaks, got %d", s, len(tweaks))
		}
	}
	if !(teaMul["summer"] < teaMul["spring"] && teaMul["spring"] < teaMul["autumn"] && teaMul["autumn"] < teaMul["winter"]) {
		t.Fatalf("unexpected tea_cooling_multiplier ordering: %+v", teaMul)
	}
	if !(frostMul["winter"] < frostMul["autumn"] && frostMul["autumn"] < frostMul["spring"] && frostMul["spring"] < frostMul["summer"]) {
		t.Fatalf("unexpected frost_melt_multiplier ordering: %+v", frostMul)
	}
}

func TestV05SeasonSolarCrossCheckWithPython(t *testing.T) {
	pyModPath := `D:\nyairo-rc1-body-backend\components\world\scripts\v05_season_solar_pulse.py`
	if _, err := os.Stat(pyModPath); err != nil {
		t.Skipf("python module %s not present yet, skipping Go-vs-Python cross-check", pyModPath)
	}
	pyBin := ""
	for _, cand := range []string{"python", "python3"} {
		if p, err := exec.LookPath(cand); err == nil {
			pyBin = p
			break
		}
	}
	if pyBin == "" {
		t.Skip("python executable not found in PATH")
	}

	// Build representative dates across 2024..2030 covering all 24 solar terms + cross-year edges
	sampleISOs := []string{
		"2024-01-02T09:00:00+08:00",
		"2024-02-04T12:00:00+08:00",
		"2025-03-20T12:00:00+08:00",
		"2025-06-21T12:00:00+08:00",
		"2026-01-05T12:00:00+08:00",
		"2026-01-20T12:00:00+08:00",
		"2026-02-04T12:00:00+08:00",
		"2026-02-18T12:00:00+08:00",
		"2026-03-05T12:00:00+08:00",
		"2026-03-20T12:00:00+08:00",
		"2026-04-05T12:00:00+08:00",
		"2026-04-20T12:00:00+08:00",
		"2026-05-05T12:00:00+08:00",
		"2026-05-21T12:00:00+08:00",
		"2026-06-05T12:00:00+08:00",
		"2026-06-21T12:00:00+08:00",
		"2026-07-07T12:00:00+08:00",
		"2026-07-23T12:00:00+08:00",
		"2026-08-07T12:00:00+08:00",
		"2026-08-23T12:00:00+08:00",
		"2026-09-07T12:00:00+08:00",
		"2026-09-23T12:00:00+08:00",
		"2026-10-08T12:00:00+08:00",
		"2026-10-23T12:00:00+08:00",
		"2026-11-07T12:00:00+08:00",
		"2026-11-19T12:00:00+08:00",
		"2026-11-22T12:00:00+08:00",
		"2026-12-07T12:00:00+08:00",
		"2026-12-22T12:00:00+08:00",
		"2026-12-30T12:00:00+08:00",
		"2028-02-19T12:00:00+08:00",
		"2030-12-21T12:00:00+08:00",
	}

	datesJSON, _ := json.Marshal(sampleISOs)
	pyScript := fmt.Sprintf(`
import json, sys
sys.path.insert(0, r"D:\nyairo-rc1-body-backend\components\world\scripts")
import v05_season_solar_pulse as mod
dates = json.loads(%q)
out = []
for iso in dates:
    p = mod.project_season_solar_pulse(now_iso=iso)
    st = p["solar_term"]
    mc = p["microclimate"]
    out.append({
        "iso": iso,
        "season": p["season"],
        "solar_term_idx": st["solar_term_idx"],
        "term_name_cn": st["term_name_cn"],
        "is_term_day": st["is_term_day"],
        "next_term_name_cn": st["next_term_name_cn"],
        "days_until_next_term": st["days_until_next_term"],
        "tea_cooling_multiplier": mc["tea_cooling_multiplier"],
        "frost_melt_multiplier": mc["frost_melt_multiplier"],
    })
print(json.dumps(out, ensure_ascii=False))
`, string(datesJSON))

	cmd := exec.Command(pyBin, "-B", "-c", pyScript)
	rawOut, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("python cross-check command failed: %v\n%s", err, string(rawOut))
	}

	var pyRows []map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(rawOut), &pyRows); err != nil {
		t.Fatalf("unmarshal python output failed: %v\nraw=%s", err, string(rawOut))
	}
	if len(pyRows) != len(sampleISOs) {
		t.Fatalf("python returned %d rows, want %d", len(pyRows), len(sampleISOs))
	}

	for _, pr := range pyRows {
		iso := stageStr(pr, "iso")
		dt, err := time.Parse(time.RFC3339, iso)
		if err != nil {
			t.Fatalf("parse %s: %v", iso, err)
		}
		gp := computeSeasonSolarPulseGo(dt, "", "clear")
		gst := stageMap(gp, "solar_term")
		gmc := stageMap(gp, "microclimate")

		pyIdx, _ := stageInt(pr, "solar_term_idx")
		goIdx, _ := stageInt(gst, "solar_term_idx")
		pyUntil, _ := stageInt(pr, "days_until_next_term")
		goUntil, _ := stageInt(gst, "days_until_next_term")
		pyIsDay, _ := stageBool(pr, "is_term_day")
		goIsDay, _ := stageBool(gst, "is_term_day")

		if pyIdx != goIdx ||
			stageStr(pr, "term_name_cn") != stageStr(gst, "term_name_cn") ||
			stageStr(pr, "season") != stageStr(gp, "season") ||
			pyIsDay != goIsDay ||
			stageStr(pr, "next_term_name_cn") != stageStr(gst, "next_term_name_cn") ||
			pyUntil != goUntil {
			t.Fatalf("Go vs Python mismatch on %s:\n  py=%+v\n  go_term=%+v go_season=%q", iso, pr, gst, stageStr(gp, "season"))
		}
		pyTea, _ := stageFloat(pr, "tea_cooling_multiplier")
		goTea, _ := stageFloat(gmc, "tea_cooling_multiplier")
		pyFrost, _ := stageFloat(pr, "frost_melt_multiplier")
		goFrost, _ := stageFloat(gmc, "frost_melt_multiplier")
		if pyTea != goTea || pyFrost != goFrost {
			t.Fatalf("Go vs Python microclimate mismatch on %s: py=(%.2f,%.2f) go=(%.2f,%.2f)", iso, pyTea, pyFrost, goTea, goFrost)
		}
	}
}

func TestV05SeasonUnpersistedNeighborhoodAndSunlightAuthority(t *testing.T) {
	// Defect #1 regression: unpersisted v04/neighborhood (revision=0, updated_at=nil)
	// must NEVER freeze spring/summer/winter dates to default "autumn".
	unpersistedAutumn := map[string]any{
		"revision": 0,
		"season":   "autumn",
		"weather":  "clear",
		"environment": map[string]any{
			"season":     "autumn",
			"updated_at": nil,
			"season_ecology": map[string]any{
				"season":                 "autumn",
				"sunlight_window":        "06:30-18:00",
				"tea_cooling_multiplier": 1.28,
				"soundscape_palette":     "autumn_crisp_leaf_rustle",
				"window_motif":           "amber_slant_drifting_ginkgo_maple",
			},
		},
	}
	unpersistedCases := []struct {
		iso        string
		wantSeason string
		wantSunWin string
		wantMotif  string
	}{
		{"2026-03-20T12:00:00+08:00", "spring", "06:30-18:00", "floating_petals_pale_green_beam"},
		{"2026-06-21T12:00:00+08:00", "summer", "05:30-19:30", "high_sun_swaying_leaf_shadow"},
		{"2026-10-15T12:00:00+08:00", "autumn", "06:30-17:30", "amber_slant_drifting_ginkgo_maple"},
		{"2026-11-19T12:00:00+08:00", "winter", "07:45-16:30", "early_dusk_warm_lamp_frost_rim_snow"},
		{"2026-12-22T12:00:00+08:00", "winter", "07:45-16:30", "early_dusk_warm_lamp_frost_rim_snow"},
	}
	for _, tc := range unpersistedCases {
		dt, err := time.Parse(time.RFC3339, tc.iso)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.iso, err)
		}
		pulse := resolveStageSeasonPulse(dt, unpersistedAutumn, "clear")
		if stageStr(pulse, "season") != tc.wantSeason || stageStr(pulse, "season_source") != "calendar_live" {
			t.Fatalf("%s unpersisted neighborhood should resolve calendar_live %q, got season=%q source=%q",
				tc.iso, tc.wantSeason, stageStr(pulse, "season"), stageStr(pulse, "season_source"))
		}
		mc := stageMap(pulse, "microclimate")
		if stageStr(mc, "sunlight_window") != tc.wantSunWin {
			t.Fatalf("%s sunlight_window=%q want authoritative %q (must never be overwritten by legacy v04 label)",
				tc.iso, stageStr(mc, "sunlight_window"), tc.wantSunWin)
		}
		if stageStr(mc, "window_motif") != tc.wantMotif {
			t.Fatalf("%s window_motif=%q want %q", tc.iso, stageStr(mc, "window_motif"), tc.wantMotif)
		}
		cue := stageStr(pulse, "compact_context_cue_cn")
		if !strings.Contains(cue, tc.wantSunWin) {
			t.Fatalf("%s compact_context_cue_cn %q must agree with authoritative sunlight_window %q", tc.iso, cue, tc.wantSunWin)
		}
	}

	// Defect #1 + #3 regression: persisted override (revision > 0 or updated_at != "")
	// honors explicit season while keeping authoritative sunlight_window (never legacy "08:00-16:30" or "06:30-18:00").
	dtNov := time.Date(2026, 11, 19, 14, 0, 0, 0, v05SeasonTZ)
	persistedByRev := map[string]any{
		"revision": 2,
		"environment": map[string]any{
			"season": "winter",
			"season_ecology": map[string]any{
				"season":          "winter",
				"sunlight_window": "08:00-16:30",
			},
		},
	}
	pRev := resolveStageSeasonPulse(dtNov, persistedByRev, "clear")
	if stageStr(pRev, "season") != "winter" || stageStr(pRev, "season_source") != "world_state_override" {
		t.Fatalf("persisted revision>0 should override to winter, got %+v", pRev)
	}
	if sw := stageStr(stageMap(pRev, "microclimate"), "sunlight_window"); sw != "07:45-16:30" {
		t.Fatalf("persisted winter sunlight_window=%q want authoritative 07:45-16:30", sw)
	}

	persistedByTS := map[string]any{
		"revision": 0,
		"environment": map[string]any{
			"season":     "autumn",
			"updated_at": "2026-11-19T08:00:00+08:00",
			"season_ecology": map[string]any{
				"season":          "autumn",
				"sunlight_window": "06:30-18:00",
			},
		},
	}
	pTS := resolveStageSeasonPulse(time.Date(2026, 6, 21, 12, 0, 0, 0, v05SeasonTZ), persistedByTS, "clear")
	if stageStr(pTS, "season") != "autumn" || stageStr(pTS, "season_source") != "world_state_override" {
		t.Fatalf("persisted updated_at!='' should override to autumn, got %+v", pTS)
	}
	if sw := stageStr(stageMap(pTS, "microclimate"), "sunlight_window"); sw != "06:30-17:30" {
		t.Fatalf("persisted autumn sunlight_window=%q want authoritative 06:30-17:30", sw)
	}

	// Regression: live /root/.nyairo-day has revision=664 & updated_at!=nil with season_explicit=false;
	// must NOT treat computed/stale autumn as an explicit override on post-立冬 dates!
	liveNonExplicit := map[string]any{
		"revision":        664,
		"season":          "autumn",
		"season_explicit": false,
		"weather":         "clear",
		"environment": map[string]any{
			"season":          nil,
			"season_explicit": false,
			"updated_at":      "2026-11-21T10:00:00+08:00",
			"season_ecology": map[string]any{
				"season":          "autumn",
				"sunlight_window": "06:30-18:00",
			},
		},
	}
	dtNov21 := time.Date(2026, 11, 21, 10, 30, 0, 0, v05SeasonTZ)
	pLive := resolveStageSeasonPulse(dtNov21, liveNonExplicit, "clear")
	if stageStr(pLive, "season") != "winter" || stageStr(pLive, "season_source") != "calendar_live" {
		t.Fatalf("revision=664 with season_explicit=false must follow live solar-term winter on 2026-11-21, got season=%q source=%q",
			stageStr(pLive, "season"), stageStr(pLive, "season_source"))
	}
	if sw := stageStr(stageMap(pLive, "microclimate"), "sunlight_window"); sw != "07:45-16:30" {
		t.Fatalf("post-立冬 live winter sunlight_window=%q want 07:45-16:30", sw)
	}
}

func TestV05SeasonStageSnapshotAndTwistsContract(t *testing.T) {
	// 1. Offline contract
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)
	code, raw, docOff := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, "/api/v05-stage/snapshot", "")
	if code != http.StatusOK || docOff["ok"] != true || docOff["online"] != false {
		t.Fatalf("offline snapshot failed: %d %s", code, raw)
	}
	stOff := stageMap(docOff, "stage")
	ssOff := stageMap(stOff, "season_solar")
	if ssOff == nil || stageStr(ssOff, "season") == "" || stageMap(ssOff, "solar_term") == nil {
		t.Fatalf("offline snapshot missing season_solar: %s", raw)
	}

	code, raw, twOff := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if code != http.StatusOK || twOff["ok"] != true {
		t.Fatalf("offline twists failed: %d %s", code, raw)
	}
	if stageMap(twOff, "season_solar") == nil {
		t.Fatalf("offline twists missing season_solar: %s", raw)
	}

	// 2. Online contract with upstream season_ecology + poisoned private fields
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/living":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"clock":{"hhmm":"15:20"},"world":{"location":{"place_id":"home","name":"家里"},"body":{"pose":"seated"}}}}`))
		case "/api/phone/v08/living-traces":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"active_traces":[],"routines":[],"zone_boundary_states":[],"matter_space":{"zones":[],"objects":[]}}}`))
		case "/api/phone/v08/microzones":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"weather":"clear","window_state":"ajar","lamp_on":false,"sound_cue_cn":"秋风拂过东窗"}}`))
		case "/api/phone/desk/presence":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"door_sign":"AT_HOME_OPEN","door_status":"ok","desk":{}}}`))
		case "/api/phone/v04/neighborhood":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"revision": 2,
					"season": "winter",
					"weather": "clear",
					"moisture_pct": 44.2,
					"private_season_diary": "LEAK_SEASON_PRIVATE",
					"solo": "LEAK_SEASON_SOLO",
					"environment": {
						"season": "winter",
						"updated_at": "2026-11-19T12:00:00+08:00",
						"season_ecology": {
							"season": "winter",
							"sunlight_window": "08:00-16:30",
							"tea_cooling_multiplier": 1.45,
							"soundscape_palette": "winter_muffled_glass_hum",
							"window_motif": "early_dusk_warm_lamp_frost_rim_snow",
							"private_eco_secret": "LEAK_ECO_SECRET"
						}
					}
				}
			}`))
		case "/api/phone/v03/ecology":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"economy":{"subject_balance_jpy":1200},"illness":{"status_cn":"日常平稳"},"slow_letters":[]}}`))
		case "/api/phone/home/window":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"at_home":true,"plants":[],"window":{"window":{"orientation":{"value":"east"},"view":{"value":"看得见坡道"}}}}}`))
		case "/api/phone/v02/runtime-migration":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"antipuppet_scorecard":{"plain_chinese_receipt":"本地核对正常"}}}`))
		case "/api/phone/world":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"weather":"clear","location":{"label_cn":"家里"}}}`))
		case "/api/phone/home":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"at_home":true}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	code, raw, snapDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v05-stage/snapshot", "")
	if code != http.StatusOK || snapDoc["ok"] != true || snapDoc["online"] != true {
		t.Fatalf("online snapshot failed: %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_SEASON_PRIVATE", "LEAK_SEASON_SOLO", "LEAK_ECO_SECRET", "moisture_pct"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("snapshot leaked %q in %s", leak, raw)
		}
	}

	stage := stageMap(snapDoc, "stage")
	ss := stageMap(stage, "season_solar")
	if ss == nil || stageStr(ss, "season") != "winter" {
		t.Fatalf("expected season_solar.season=winter from upstream override, got %+v", ss)
	}
	wMap := stageMap(stage, "weather")
	for _, reqKey := range []string{
		"solar_term_idx", "solar_term_name_cn", "solar_term_phenology_cn",
		"sunlight_window", "soundscape_palette", "window_motif", "tea_cooling_multiplier",
	} {
		if _, exists := wMap[reqKey]; !exists {
			t.Fatalf("stage.weather missing enriched field %q: %+v", reqKey, wMap)
		}
	}
	if stageStr(wMap, "window_motif") != "early_dusk_warm_lamp_frost_rim_snow" {
		t.Fatalf("unexpected window_motif: %+v", wMap["window_motif"])
	}
	if stageStr(wMap, "sunlight_window") != "07:45-16:30" {
		t.Fatalf("stage.weather.sunlight_window=%q want authoritative 07:45-16:30 (never legacy 08:00-16:30)", stageStr(wMap, "sunlight_window"))
	}

	// Verify /api/v05-stage/twists carries real solar_term_idx in shortwave_callsign + top-level season_solar
	code, raw, twDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if code != http.StatusOK || twDoc["ok"] != true {
		t.Fatalf("online twists failed: %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_SEASON_PRIVATE", "LEAK_SEASON_SOLO", "LEAK_ECO_SECRET", "moisture_pct"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("twists leaked %q in %s", leak, raw)
		}
	}
	twSeason := stageMap(twDoc, "season_solar")
	if twSeason == nil || stageStr(twSeason, "season") != "winter" {
		t.Fatalf("twists missing season_solar or wrong season: %+v", twSeason)
	}
	wantPulse := computeSeasonSolarPulseGo(time.Now(), "winter", "clear")
	wantIdx, _ := stageInt(stageMap(wantPulse, "solar_term"), "solar_term_idx")

	cs := stageStr(twDoc, "shortwave_callsign")
	code, raw, decDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05-stage/twists", `{"action":"decode_callsign","callsign":"`+cs+`"}`)
	if code != http.StatusOK || decDoc["ok"] != true {
		t.Fatalf("decode_callsign failed: %d %s", code, raw)
	}
	dec := stageMap(decDoc, "decoded")
	gotDecIdx, _ := stageInt(dec, "solar_term_idx")
	if gotDecIdx != wantIdx {
		t.Fatalf("decoded shortwave solar_term_idx=%d want real calendar idx=%d (callsign=%s)", gotDecIdx, wantIdx, cs)
	}
}

func TestV05SeasonFrontendPreviewSafetyAndHygiene(t *testing.T) {
	// 1. web/index.html untouched invariant: count of pronoun == 7, zero hardcoded name
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)
	const bannedPronoun = "\u5979"
	const bannedName = "\u5343\u4ee3"
	if cnt := strings.Count(html, bannedPronoun); cnt != 7 {
		t.Fatalf("web/index.html pronoun count=%d, want strictly 7", cnt)
	}
	if strings.Contains(html, bannedName) {
		t.Fatalf("web/index.html must contain zero hardcoded name")
	}

	// 2. Check all 7 owned files for pure LF, zero BOM, zero emojis, zero banned strings
	ownedFiles := []string{
		"v05_stage.go",
		"v05_season_solar_test.go",
		filepath.Join("web", "styles", "matte-apple.css"),
		filepath.Join("web", "js", "room-stage.js"),
		filepath.Join("web", "js", "light-sketch-card.js"),
		filepath.Join("web", "js", "ambient-soundscape.js"),
		filepath.Join("web", "js", "v05-living-world.js"),
	}
	for _, fp := range ownedFiles {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("%s must not have UTF-8 BOM", fp)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF line endings (found CRLF)", fp)
		}
		txt := string(b)
		if strings.Contains(txt, bannedPronoun) || strings.Contains(txt, bannedName) {
			t.Fatalf("%s must stay pronoun-neutral (zero hardcoded name/pronoun)", fp)
		}
		for _, r := range txt {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis/unicode.So, found U+%04X", fp, r)
			}
		}
		// Ensure zero external CDN / font / audio URLs in CSS/JS (standard W3C SVG XML namespace URI excluded)
		if strings.HasPrefix(fp, "web") {
			urlCheck := strings.ReplaceAll(txt, "http://www.w3.org/2000/svg", "")
			if strings.Contains(urlCheck, "http://") || strings.Contains(urlCheck, "https://") {
				t.Fatalf("%s must not reference external URLs/CDNs", fp)
			}
		}
	}

	// 3. Syntax check all 4 modified JS files via node --check
	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Fatalf("node executable not found")
	}
	jsFiles := []string{
		filepath.Join("web", "js", "room-stage.js"),
		filepath.Join("web", "js", "light-sketch-card.js"),
		filepath.Join("web", "js", "ambient-soundscape.js"),
		filepath.Join("web", "js", "v05-living-world.js"),
	}
	for _, jf := range jsFiles {
		out, err := exec.Command(nodeBin, "--check", jf).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check failed for %s: %v\n%s", jf, err, string(out))
		}
	}

	// 4. Static audit of room-stage.js: preview mode triggers ZERO backend writes + required dynamic DOM/SVG markers
	roomRaw, _ := os.ReadFile(filepath.Join("web", "js", "room-stage.js"))
	roomTxt := string(roomRaw)
	reFn := regexp.MustCompile(`(?s)function setSeasonPreviewMode\([^)]*\)\s*\{(.*?)\n\s*\}`)
	m := reFn.FindStringSubmatch(roomTxt)
	if len(m) < 2 {
		t.Fatalf("room-stage.js missing setSeasonPreviewMode function")
	}
	fnBody := m[1]
	for _, forbidden := range []string{"fetch(", "jpost(", "jget(", "/api/"} {
		if strings.Contains(fnBody, forbidden) {
			t.Fatalf("setSeasonPreviewMode must be 100%% local preview with zero network writes, found %q", forbidden)
		}
	}
	for _, marker := range []string{
		"v05SeasonPreviewBar",
		"v05SeasonPreviewNotice",
		"v05WinterFrostRim",
		"pointer-events",
		"createElementNS",
		"NyairoAmbientSoundscape.syncEnvironment(wObj.weather || \"clear\", wObj.window_state || \"closed\", eff.season)",
	} {
		if !strings.Contains(roomTxt, marker) {
			t.Fatalf("room-stage.js missing required marker %q", marker)
		}
	}
	// Defect #4 regression: CSS transform animation classes (.v05-leaf-drift / .v05-petal-drift)
	// must NEVER share the same svgEl(...) call as SVG transform="translate(...)" or "rotate(...)"
	reSameSvgTransform := regexp.MustCompile(`(?s)svgEl\([^)]*(?:v05-leaf-drift|v05-petal-drift)[^)]*transform\s*:|svgEl\([^)]*transform\s*:[^)]*(?:v05-leaf-drift|v05-petal-drift)`)
	if match := reSameSvgTransform.FindString(roomTxt); match != "" {
		t.Fatalf("room-stage.js must not put SVG transform and CSS drift animation class on the same element: %s", match)
	}

	// 5. Static audit of light-sketch-card.js, ambient-soundscape.js, v05-living-world.js
	sketchRaw, _ := os.ReadFile(filepath.Join("web", "js", "light-sketch-card.js"))
	sketchTxt := string(sketchRaw)
	for _, marker := range []string{"预览试拍", "实景明信片", "节气 · ", "MAX_CORKBOARD_PINS = 6"} {
		if !strings.Contains(sketchTxt, marker) {
			t.Fatalf("light-sketch-card.js missing required marker %q", marker)
		}
	}

	soundRaw, _ := os.ReadFile(filepath.Join("web", "js", "ambient-soundscape.js"))
	soundTxt := string(soundRaw)
	for _, marker := range []string{"setSeason", "stopSpringShimmerTimer", "syncEnvironment(weather, windowState, season)"} {
		if !strings.Contains(soundTxt, marker) {
			t.Fatalf("ambient-soundscape.js missing required marker %q", marker)
		}
	}

	worldRaw, _ := os.ReadFile(filepath.Join("web", "js", "v05-living-world.js"))
	worldTxt := string(worldRaw)
	for _, marker := range []string{"今日时令与二十四节气", "seasonal_item_cn", "seasonal_special_cn", "seasonal_tone_cn", "seasonalFrostDefaults", "ss.frost_melt_multiplier"} {
		if !strings.Contains(worldTxt, marker) {
			t.Fatalf("v05-living-world.js missing required marker %q", marker)
		}
	}
}
