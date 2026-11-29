package main

// v09_wave46_town_suitcase_proxy_test.go: Wave 46 Desktop Go Proxy Track tests.
// Covers:
//   1. /api/v05/living-town allowlist (7 new partner actions), field truncation,
//      403 FORBIDDEN_PARTNER_ACTION on subject-only actions, and GET 9-key envelope forwarding + privacy scrub.
//   2. /api/v05/home-craft allowlist (mint_shortwave_callsign, tune_shortwave_callsign 24-char Base32+CRC8,
//      record_pitfall_map_note two-color), GET 5-key forwarding, and legacy v05_stage.go shortwave compatibility.
//   3. /api/v07/v03-ecology grant_or_redeem_town_courtesy, 403 subject-only livelihood blocks,
//      GET town_livelihood sanitization, and /api/v07/long-companionship archive_seasonal_volume + GET seasonal_volumes.
//   4. /api/v07/suitcase zero-write preview (online + offline 3-line fallback, zero writes to DayRoot/backups)
//      and validated target_world_id / cross_world_move forwarding on import.
//   5. ensureWorldEditorRunning / writeWorldEditorActiveBeacon inside actual_data_dir matching world-editor/server.py
//      without exposing raw host filesystem paths in UI, plus scrubPartnerV04BuilderTryLive preservation of
//      three_line_summary_cn, broken_road_plain_cn, and microzone_coverage.

import (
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
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"
)

func w46LoopbackPort(t *testing.T, rawURL string) int {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse url %q: %v", rawURL, err)
	}
	_, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("split host port %q: %v", u.Host, err)
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 {
		t.Fatalf("atoi port %q: %v", portStr, err)
	}
	return p
}

func w46SnapshotDirTree(root string) (bool, map[string]int64, error) {
	st, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !st.IsDir() {
		return true, map[string]int64{".": st.ModTime().UnixNano()}, nil
	}
	snap := map[string]int64{}
	walkErr := filepath.Walk(root, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		snap[filepath.ToSlash(rel)] = info.ModTime().UnixNano()
		return nil
	})
	return true, snap, walkErr
}

func TestV09Wave46LivingTownAllowlistTruncation403AndGetSanitize(t *testing.T) {
	var (
		mu          sync.Mutex
		lastAction  string
		lastPayload map[string]any
		sawSubjCap  bool
	)

	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(r.Header.Get("X-Subject-Capability")) != "" ||
			strings.TrimSpace(r.Header.Get("Authorization")) != "" {
			mu.Lock()
			sawSubjCap = true
			mu.Unlock()
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/state":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "phone-csrf-w46-lt"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v05/living-town":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"private_notes":    "secret-private-note",
				"internal_thought": "secret-thought",
				"actual_data_dir":  `D:\secret\host\dir`,
				"data": map[string]any{
					"town_bylaws": map[string]any{
						"smoke_knob": "light_ink",
						"note_cn":    `小镇公约说明 D:\secret\leak.json 已启用`,
					},
					"world_director": map[string]any{
						"daily_sheet": map[string]any{
							"planned_errands": []any{
								map[string]any{"errand_id": "err_milk", "title_cn": "顺手归还玻璃瓶", "coin_reward": 99},
							},
						},
					},
					"ferry_and_lamps": map[string]any{
						"ferry_status": "docked",
						"street_lamps": "warm_lit",
					},
					"regular_movements": map[string]any{
						"slots": map[string]any{"bakery_corner": "auntie_lin"},
						"active_errands": []any{
							map[string]any{"errand_id": "err_flour", "title_cn": "搭手拎面粉", "coin_reward": 50},
						},
					},
					"third_spaces": map[string]any{
						"station_stamp":     map[string]any{"stamp_count": 2, "last_spot_id": "station"},
						"photobooth_strips": []any{map[string]any{"strip_id": "photo_1", "frame_count": 4}},
					},
					"partner_presence": map[string]any{
						"location_id":        "river_pier",
						"presence_state":     "co_walking",
						"status":             "walking_together",
						"bringing_umbrella":  true,
						"partner_carry_slot": map[string]any{"item_label_cn": "热烤红薯", "quantity": 2},
						"home_drop_notes":    []any{"放在餐桌木盘里"},
						"held_errand_id":     "err_flour",
					},
					"ta_presence": map[string]any{
						"location_id": "river_pier",
					},
					"committed_op_ring": []any{"op_secret_1"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v05/living-town":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			lastAction, _ = body["action"].(string)
			lastPayload = body
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":   true,
				"data": map[string]any{"applied_action": body["action"]},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockPhone.Close()

	dayPort := w46LoopbackPort(t, mockPhone.URL)
	d, baseURL, sess, client := startAuthedTestDesktop(t, dayPort)

	// 1) GET /api/v05/living-town forwards all 9 required keys + scrubs private/host paths + forces coin_reward=0
	gCode, gRaw, gDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v05/living-town", "")
	if gCode != http.StatusOK || gDoc["ok"] != true {
		t.Fatalf("GET /api/v05/living-town failed: %d %s", gCode, gRaw)
	}
	if strings.Contains(gRaw, "secret-private-note") || strings.Contains(gRaw, "secret-thought") ||
		strings.Contains(gRaw, "op_secret_1") || strings.Contains(gRaw, `D:\secret`) {
		t.Fatalf("GET /api/v05/living-town leaked private or host path data: %s", gRaw)
	}
	gData, _ := gDoc["data"].(map[string]any)
	requiredLTKeys := []string{
		"town_bylaws", "world_director", "ferry_and_lamps", "regular_movements",
		"station_stamp", "photobooth_strips", "partner_carry_bag", "town_errands", "co_walking",
	}
	for _, k := range requiredLTKeys {
		if gDoc[k] == nil {
			t.Fatalf("GET /api/v05/living-town missing top-level key %q in %s", k, gRaw)
		}
		if gData == nil || gData[k] == nil {
			t.Fatalf("GET /api/v05/living-town missing data.%s in %s", k, gRaw)
		}
	}
	teItems, okTE := gData["town_errands"].([]any)
	if !okTE || len(teItems) == 0 {
		t.Fatalf("expected town_errands []any, got %T (%v)", gData["town_errands"], gData["town_errands"])
	}
	if em, _ := teItems[0].(map[string]any); em["coin_reward"] != float64(0) {
		t.Fatalf("expected coin_reward == 0 on town_errands item, got %v", em["coin_reward"])
	}
	if cwFlag, okCW := gData["co_walking"].(bool); !okCW || !cwFlag {
		t.Fatalf("expected co_walking == true (bool), got %T (%v)", gData["co_walking"], gData["co_walking"])
	}
	cbItems, okCB := gData["partner_carry_bag"].([]any)
	if !okCB || len(cbItems) != 1 {
		t.Fatalf("expected partner_carry_bag []any len 1, got %T (%v)", gData["partner_carry_bag"], gData["partner_carry_bag"])
	}

	// 2) Subject-only actions return 403 FORBIDDEN_PARTNER_ACTION
	for _, subjAct := range []string{"set_subject_town_state", "advance_town_pulse"} {
		code, raw, doc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/living-town",
			fmt.Sprintf(`{"action":%q}`, subjAct),
		)
		if code != http.StatusForbidden || doc["error"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", subjAct, code, raw)
		}
	}

	// 3) All 7 new partner actions allowlisted with strict field allowlist & rune truncation
	long30 := strings.Repeat("桂", 30)
	long50 := strings.Repeat("暖", 50)
	long140 := strings.Repeat("暖", 140)
	validActions := []struct {
		name  string
		body  string
		check func(t *testing.T, up map[string]any)
	}{
		{
			name: "set_smoke_knob",
			body: `{"action":"set_smoke_knob","smoke_knob":"light_ink","operation_key":"op_sk_1"}`,
			check: func(t *testing.T, up map[string]any) {
				if up["smoke_knob"] != "light_ink" || up["operation_key"] != "op_sk_1" {
					t.Fatalf("unexpected set_smoke_knob payload: %v", up)
				}
			},
		},
		{
			name: "pick_up_on_way_home truncates item_label_cn to 24 runes",
			body: fmt.Sprintf(`{"action":"pick_up_on_way_home","spot_id":"bakery_corner","item_label_cn":%q,"quantity":2}`, long30),
			check: func(t *testing.T, up map[string]any) {
				lbl, _ := up["item_label_cn"].(string)
				if utf8.RuneCountInString(lbl) != 24 {
					t.Fatalf("expected item_label_cn truncated to 24 runes, got %d (%q)", utf8.RuneCountInString(lbl), lbl)
				}
				if q, _ := up["quantity"].(float64); q != 2 {
					t.Fatalf("expected quantity=2, got %v", up["quantity"])
				}
			},
		},
		{
			name: "deliver_carried_item normalizes dining_table->table and truncates label",
			body: fmt.Sprintf(`{"action":"deliver_carried_item","target_zone":"dining_table","item_index":0,"item_label_cn":%q}`, long30),
			check: func(t *testing.T, up map[string]any) {
				if up["target_zone"] != "table" {
					t.Fatalf("expected target_zone=table, got %v", up["target_zone"])
				}
				lbl, _ := up["item_label_cn"].(string)
				if utf8.RuneCountInString(lbl) != 28 {
					t.Fatalf("expected item_label_cn 28 runes, got %d", utf8.RuneCountInString(lbl))
				}
			},
		},
		{
			name: "claim_or_relay_town_errand normalizes relay->relay_to_subject and truncates note_cn to 120",
			body: fmt.Sprintf(`{"action":"claim_or_relay_town_errand","op":"relay","errand_id":"err_flour","note_cn":%q}`, long140),
			check: func(t *testing.T, up map[string]any) {
				if up["op"] != "relay_to_subject" || up["errand_id"] != "errand_flour" && up["errand_id"] != "err_flour" {
					t.Fatalf("unexpected errand payload: %v", up)
				}
				nt, _ := up["note_cn"].(string)
				if utf8.RuneCountInString(nt) != 120 {
					t.Fatalf("expected note_cn truncated to 120 runes, got %d", utf8.RuneCountInString(nt))
				}
			},
		},
		{
			name: "stamp_station_postmark",
			body: `{"action":"stamp_station_postmark","spot_id":"station","press_strength":"heavy","close_notebook_immediately":false,"elapsed_seconds_before_close":18.5}`,
			check: func(t *testing.T, up map[string]any) {
				if up["press_strength"] != "heavy" || up["close_notebook_immediately"] != false {
					t.Fatalf("unexpected stamp payload: %v", up)
				}
			},
		},
		{
			name: "snap_four_frame_photobooth",
			body: `{"action":"snap_four_frame_photobooth","split_mode":true}`,
			check: func(t *testing.T, up map[string]any) {
				if up["split_mode"] != true {
					t.Fatalf("expected split_mode=true, got %v", up)
				}
			},
		},
		{
			name: "observe_regular_taste_note truncates taste_note_cn to 16 and open_thread to 40",
			body: fmt.Sprintf(`{"action":"observe_regular_taste_note","regular_id":"auntie_lin","taste_note_cn":%q,"open_thread":%q}`, long30, long50),
			check: func(t *testing.T, up map[string]any) {
				tn, _ := up["taste_note_cn"].(string)
				ot, _ := up["open_thread"].(string)
				if utf8.RuneCountInString(tn) != 16 || utf8.RuneCountInString(ot) != 40 {
					t.Fatalf("expected 16/40 rune truncation, got %d/%d", utf8.RuneCountInString(tn), utf8.RuneCountInString(ot))
				}
			},
		},
	}

	for _, tc := range validActions {
		t.Run(tc.name, func(t *testing.T) {
			code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/living-town", tc.body)
			if code != http.StatusOK || doc["ok"] != true {
				t.Fatalf("expected 200 ok, got %d %s", code, raw)
			}
			mu.Lock()
			gotUp := lastPayload
			_ = lastAction
			mu.Unlock()
			if _, forged := gotUp["actor_side"]; forged {
				t.Fatalf("must never inject actor_side into partner upstream payload: %v", gotUp)
			}
			tc.check(t, gotUp)
		})
	}

	// 4) Strict allowlist & guard rejections (unknown key, forged actor_side, indoor pickup, non-veg)
	nonVegItem := "\u732a\u8089\u5305"
	badCases := []struct {
		body     string
		wantCode int
	}{
		{`{"action":"set_smoke_knob","smoke_knob":"light_ink","extra_hack":1}`, http.StatusBadRequest},
		{`{"action":"set_smoke_knob","smoke_knob":"light_ink","actor_side":"subject"}`, http.StatusBadRequest},
		{`{"action":"pick_up_on_way_home","spot_id":"home","item_label_cn":"热桂花糕"}`, http.StatusBadRequest},
		{fmt.Sprintf(`{"action":"pick_up_on_way_home","spot_id":"bakery_corner","item_label_cn":%q}`, nonVegItem), http.StatusBadRequest},
	}
	for i, bc := range badCases {
		code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/living-town", bc.body)
		if code != bc.wantCode {
			t.Fatalf("bad case #%d expected %d, got %d (%s)", i, bc.wantCode, code, raw)
		}
	}

	mu.Lock()
	leakedCap := sawSubjCap
	mu.Unlock()
	if leakedCap {
		t.Fatalf("partner living-town proxy must never forward subject capability headers")
	}
}

func TestV09Wave46HomeCraftShortwave24AndPitfallAndLegacyStage(t *testing.T) {
	cs := v05EncodeShortwaveCallsign24(2, 3, 18, 4, 2, 5, 21, 0x4A2B)
	if len(cs) != 24 || !strings.HasPrefix(cs, "NY5-") {
		t.Fatalf("expected 24-char NY5- callsign, got %d %q", len(cs), cs)
	}
	if verified, ok := v05VerifyShortwaveCallsign24(cs); !ok || verified != cs {
		t.Fatalf("valid 24-char callsign failed verification: %q", cs)
	}
	// Flip last char -> CRC8 must fail
	lastByte := cs[len(cs)-1]
	flipped := "A"
	if lastByte == 'A' {
		flipped = "B"
	}
	corruptedCS := cs[:len(cs)-1] + flipped
	if _, ok := v05VerifyShortwaveCallsign24(corruptedCS); ok {
		t.Fatalf("corrupted callsign %q must fail CRC8 verification", corruptedCS)
	}

	var (
		mu          sync.Mutex
		lastPayload map[string]any
	)
	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/state":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "phone-csrf-w46-hc"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v05/home-craft":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"shortwave_station": map[string]any{
						"tuned_callsign":       cs,
						"last_minted_callsign": cs,
						"band_hint_cn":         "海雾微弱波段",
					},
					"lunar_pulse": map[string]any{
						"lunar_phase_cn": "上弦月",
						"conch_hum":      true,
					},
					"distant_pulse": map[string]any{
						"headline_cn": "山南小站今夜有薄霜",
					},
					"pitfall_map_notes": []any{
						map[string]any{"place_id": "river_pier", "note_cn": "雨后第三块木板略滑", "color_mode": "warm_blue_pen"},
					},
					"weekly_evidence_chain": map[string]any{
						"summary_cn": "本周攒下三枚散步印记",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v05/home-craft":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			lastPayload = body
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"shortwave_station": map[string]any{"last_minted_callsign": cs, "tuned_callsign": body["callsign"]},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockPhone.Close()

	dayPort := w46LoopbackPort(t, mockPhone.URL)
	d, baseURL, sess, client := startAuthedTestDesktop(t, dayPort)

	// 1) GET /api/v05/home-craft forwards all 5 Wave 46 keys
	gCode, gRaw, gDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v05/home-craft", "")
	if gCode != http.StatusOK || gDoc["ok"] != true {
		t.Fatalf("GET /api/v05/home-craft failed: %d %s", gCode, gRaw)
	}
	gData, _ := gDoc["data"].(map[string]any)
	for _, k := range []string{"shortwave_callsign", "lunar_and_conch", "daily_distant_pulse", "pitfall_map_notes", "weekly_evidence_chain"} {
		if gDoc[k] == nil || gData == nil || gData[k] == nil {
			t.Fatalf("GET /api/v05/home-craft missing %q in %s", k, gRaw)
		}
	}
	swMap, _ := gData["shortwave_callsign"].(map[string]any)
	if swMap == nil || swMap["callsign"] != cs {
		t.Fatalf("expected shortwave_callsign.callsign == %q, got %v", cs, gData["shortwave_callsign"])
	}

	// 2) mint_shortwave_callsign
	mCode, mRaw, mDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/home-craft", `{"action":"mint_shortwave_callsign","operation_key":"op_sw_m1"}`)
	if mCode != http.StatusOK || mDoc["ok"] != true {
		t.Fatalf("mint_shortwave_callsign failed: %d %s", mCode, mRaw)
	}
	mu.Lock()
	if lastPayload["action"] != "mint_shortwave_callsign" || lastPayload["operation_key"] != "op_sw_m1" {
		t.Fatalf("unexpected mint upstream payload: %v", lastPayload)
	}
	mu.Unlock()

	// 3) tune_shortwave_callsign (valid 24-char passes; corrupted CRC / free-text fails 400 INVALID_CALLSIGN_CRC)
	tCode, tRaw, tDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/home-craft", fmt.Sprintf(`{"action":"tune_shortwave_callsign","callsign":%q}`, cs))
	if tCode != http.StatusOK || tDoc["ok"] != true {
		t.Fatalf("tune_shortwave_callsign valid failed: %d %s", tCode, tRaw)
	}
	for _, badCS := range []string{corruptedCS, "NY5-FREE-TEXT-SECRET-MSG", "short"} {
		bCode, bRaw, bDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/home-craft", fmt.Sprintf(`{"action":"tune_shortwave_callsign","callsign":%q}`, badCS))
		if bCode != http.StatusBadRequest || bDoc["error"] != "INVALID_CALLSIGN_CRC" {
			t.Fatalf("bad callsign %q expected 400 INVALID_CALLSIGN_CRC, got %d %s", badCS, bCode, bRaw)
		}
	}

	// 4) record_pitfall_map_note (two colors warm_blue_pen & light_gray_pencil, spot_id alias, truncation, non-veg/path/color checks)
	longNote := strings.Repeat("湿", 95)
	for _, color := range []string{"warm_blue_pen", "light_gray_pencil"} {
		pCode, pRaw, pDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/home-craft",
			fmt.Sprintf(`{"action":"record_pitfall_map_note","spot_id":"slope_corner","note_cn":%q,"color_mode":%q,"evidence_ref":"ev_rain_01"}`, longNote, color),
		)
		if pCode != http.StatusOK || pDoc["ok"] != true {
			t.Fatalf("record_pitfall_map_note (%s) failed: %d %s", color, pCode, pRaw)
		}
		mu.Lock()
		gotNote, _ := lastPayload["note_cn"].(string)
		gotPlace, _ := lastPayload["place_id"].(string)
		gotColor, _ := lastPayload["color_mode"].(string)
		mu.Unlock()
		if gotPlace != "slope_corner" || gotColor != color || utf8.RuneCountInString(gotNote) != 80 {
			t.Fatalf("unexpected pitfall payload: place=%q color=%q runes=%d", gotPlace, gotColor, utf8.RuneCountInString(gotNote))
		}
	}
	badColorCode, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/home-craft", `{"action":"record_pitfall_map_note","place_id":"cafe","note_cn":"台阶略陡","color_mode":"neon_red"}`)
	if badColorCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid color_mode, got %d", badColorCode)
	}
	nonVegNote := "\u6d77\u9c9c\u644a"
	badVegCode, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/home-craft", fmt.Sprintf(`{"action":"record_pitfall_map_note","place_id":"cafe","note_cn":%q}`, nonVegNote))
	if badVegCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on non-veg pitfall note, got %d", badVegCode)
	}

	// 5) Legacy v05_stage.go shortwave remains unbroken
	legacyCS := computeShortwaveCallsignGo(1, 5, 2, 3)
	if strings.TrimSpace(legacyCS) == "" {
		t.Fatalf("legacy computeShortwaveCallsignGo returned empty")
	}
	stCode, stRaw, stDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if stCode != http.StatusOK || stDoc["ok"] != true {
		t.Fatalf("legacy /api/v05-stage/twists broken: %d %s", stCode, stRaw)
	}
}

func TestV09Wave46EcologyCourtesy403AndLongCompanionshipSeasonal(t *testing.T) {
	var (
		mu              sync.Mutex
		ecoPosts        []map[string]any
		longtermPosts   []map[string]any
		rejectOpKeyOnce = true
	)

	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/state":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "phone-csrf-w46-v07"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v03/ecology":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"town_livelihood": map[string]any{
						"deadline_pressure":  true,
						"missed_day_penalty": 99,
						"committed_op_ring":  []any{"secret_op"},
						"operations":         map[string]any{"op1": true},
						"town_courtesies": []any{
							map[string]any{
								"courtesy_id":   "ct_book_1",
								"courtesy_kind": "under_counter_48h_book",
								"status":        "active",
								"coin_reward":   88,
								"private_note":  "secret-courtesy-note",
							},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v03/ecology":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			ecoPosts = append(ecoPosts, body)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"receipt": map[string]any{
					"courtesy_id":   "ct_book_1",
					"courtesy_kind": body["courtesy_kind"],
					"op":            body["op"],
					"coin_reward":   0,
				},
				"data": map[string]any{
					"town_livelihood": map[string]any{
						"town_courtesies": []any{
							map[string]any{"courtesy_id": "ct_book_1", "courtesy_kind": body["courtesy_kind"], "coin_reward": 0},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/longterm/first-room-habits":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"habits": []any{},
					"seasonal_volumes": []any{
						map[string]any{
							"volume_id":     "vol_2026_autumn",
							"season_label":  "2026_autumn",
							"title_cn":      "秋日散步合订册",
							"author_side":   "partner",
							"item_refs":     []any{"stamp_01", "photo_02"},
							"private_diary": "must-not-leak",
						},
					},
				},
			})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/longterm/gifts-lantern" || r.URL.Path == "/api/phone/longterm/resume-hub"):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/longterm/first-room-habits":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			longtermPosts = append(longtermPosts, body)
			shouldRejectOpKey := rejectOpKeyOnce && body["operation_key"] != nil
			if shouldRejectOpKey {
				rejectOpKeyOnce = false
			}
			mu.Unlock()
			if shouldRejectOpKey {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"ok":          false,
					"reason_code": "UNKNOWN_FIELD:operation_key",
					"error":       "UNKNOWN_FIELD",
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": "archived",
				"data": map[string]any{
					"seasonal_volumes": []any{
						map[string]any{
							"volume_id":    "vol_2026_winter",
							"season_label": body["season_label"],
							"title_cn":     body["title_cn"],
							"author_side":  body["author_side"],
							"item_refs":    body["item_refs"],
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockPhone.Close()

	dayPort := w46LoopbackPort(t, mockPhone.URL)
	d, baseURL, sess, client := startAuthedTestDesktop(t, dayPort)

	// 1) /api/v07/v03-ecology: grant_or_redeem_town_courtesy (grant + redeem)
	cCode, cRaw, cDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology",
		`{"action":"grant_or_redeem_town_courtesy","courtesy_kind":"under_counter_48h_book","op":"grant","item_ref":"book_chapbook_01","operation_key":"op_ct_1"}`,
	)
	if cCode != http.StatusOK || cDoc["ok"] != true {
		t.Fatalf("grant_or_redeem_town_courtesy grant failed: %d %s", cCode, cRaw)
	}
	rCode, rRaw, rDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology",
		`{"action":"grant_or_redeem_town_courtesy","courtesy_kind":"under_counter_48h_book","op":"redeem","item_ref":"ct_book_1","operation_key":"op_ct_2"}`,
	)
	if rCode != http.StatusOK || rDoc["ok"] != true {
		t.Fatalf("grant_or_redeem_town_courtesy redeem failed: %d %s", rCode, rRaw)
	}
	mu.Lock()
	if len(ecoPosts) != 2 {
		t.Fatalf("expected 2 ecology upstream posts, got %d", len(ecoPosts))
	}
	firstEco := ecoPosts[0]
	secondEco := ecoPosts[1]
	mu.Unlock()
	if firstEco["action"] != "grant_or_redeem_town_courtesy" || firstEco["op"] != "grant" ||
		firstEco["courtesy_kind"] != "under_counter_48h_book" || firstEco["target_id"] != "book_chapbook_01" ||
		firstEco["operation_key"] != "op_ct_1" || firstEco["item_ref"] != nil {
		t.Fatalf("unexpected grant upstream payload: %v", firstEco)
	}
	if secondEco["op"] != "redeem" || secondEco["target_id"] != "ct_book_1" {
		t.Fatalf("unexpected redeem upstream payload: %v", secondEco)
	}

	// 2) Subject-only livelihood actions explicitly rejected with 403
	for _, body := range []string{
		`{"action":"settle_finished_booklet_royalty","booklet_id":"bk_1","version_count":3}`,
		`{"op":"settle_finished_booklet_royalty","booklet_id":"bk_1","version_count":3}`,
		`{"action":"consign_or_collect_bookstore_card","op":"consign","card_id":"card_1"}`,
		`{"action":"trade_in_idle_item","item_id":"lamp_1","original_price_cents":1200}`,
	} {
		fCode, fRaw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", body)
		if fCode != http.StatusForbidden {
			t.Fatalf("expected 403 for %s, got %d (%s)", body, fCode, fRaw)
		}
	}

	// 3) GET /api/v07/v03-ecology forwards sanitized town_livelihood
	egCode, egRaw, egDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v03-ecology", "")
	if egCode != http.StatusOK || egDoc["ok"] != true {
		t.Fatalf("GET /api/v07/v03-ecology failed: %d %s", egCode, egRaw)
	}
	if strings.Contains(egRaw, "secret_op") || strings.Contains(egRaw, "secret-courtesy-note") {
		t.Fatalf("GET /api/v07/v03-ecology leaked internal/private fields: %s", egRaw)
	}
	tlMap, _ := egDoc["town_livelihood"].(map[string]any)
	if tlMap == nil || tlMap["deadline_pressure"] != false {
		t.Fatalf("expected sanitized town_livelihood with deadline_pressure=false, got %v", egDoc["town_livelihood"])
	}
	if mdp, _ := tlMap["missed_day_penalty"].(float64); mdp != 0 {
		t.Fatalf("expected missed_day_penalty=0, got %v", tlMap["missed_day_penalty"])
	}
	tcs, _ := tlMap["town_courtesies"].([]any)
	if len(tcs) != 1 {
		t.Fatalf("expected 1 courtesy, got %v", tcs)
	}
	if cm, _ := tcs[0].(map[string]any); cm["coin_reward"] != float64(0) {
		t.Fatalf("expected coin_reward=0 on sanitized courtesy, got %v", cm["coin_reward"])
	}

	// 4) /api/v07/long-companionship: archive_seasonal_volume + GET seasonal_volumes
	svCode, svRaw, svDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/long-companionship",
		`{"op":"archive_seasonal_volume","season_label":"2026_winter","title_cn":"冬日炉边合订册","item_refs":["habit_tea","gift_scarf"],"operation_key":"op_sv_1"}`,
	)
	if svCode != http.StatusOK || svDoc["ok"] != true {
		t.Fatalf("archive_seasonal_volume failed: %d %s", svCode, svRaw)
	}
	mu.Lock()
	if len(longtermPosts) != 2 {
		t.Fatalf("expected initial post with operation_key + fallback retry without operation_key, got %d posts", len(longtermPosts))
	}
	firstLT := longtermPosts[0]
	secondLT := longtermPosts[1]
	mu.Unlock()
	if firstLT["action"] != "archive_seasonal_volume" || firstLT["author_side"] != "partner" ||
		firstLT["season_label"] != "2026_winter" || firstLT["title_cn"] != "冬日炉边合订册" ||
		firstLT["operation_key"] != "op_sv_1" {
		t.Fatalf("unexpected first longterm post: %v", firstLT)
	}
	if _, hasOp := secondLT["operation_key"]; hasOp {
		t.Fatalf("retry payload should strip operation_key for strict upstream compatibility: %v", secondLT)
	}

	// Reject forged author_side
	forgedCode, _, _ := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/long-companionship",
		`{"op":"archive_seasonal_volume","author_side":"subject","season_label":"2026_winter","title_cn":"伪造","item_refs":["a"]}`,
	)
	if forgedCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on forged author_side, got %d", forgedCode)
	}

	// GET /api/v07/long-companionship preserves seasonal_volumes & scrubs private_diary
	lgCode, lgRaw, lgDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/long-companionship", "")
	if lgCode != http.StatusOK || lgDoc["ok"] != true {
		t.Fatalf("GET /api/v07/long-companionship failed: %d %s", lgCode, lgRaw)
	}
	if strings.Contains(lgRaw, "must-not-leak") {
		t.Fatalf("GET /api/v07/long-companionship leaked private_diary: %s", lgRaw)
	}
	svList, _ := lgDoc["seasonal_volumes"].([]any)
	if len(svList) != 1 {
		t.Fatalf("expected top-level seasonal_volumes len 1, got %v", lgDoc["seasonal_volumes"])
	}
}

func TestV09Wave46SuitcaseZeroWritePreviewAndCrossWorldImport(t *testing.T) {
	tempApp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tempApp)
	nonExistentDayRoot := filepath.Join(t.TempDir(), "missing-day-root")

	// Part A: Offline preview — zero writes to non-existent DayRoot and non-existent backupDir
	dOff, baseOff, sessOff, cliOff := startAuthedTestDesktop(t, 0)
	dOff.cfg.DayRoot = nonExistentDayRoot

	offlinePreviewReq := `{
		"action": "preview",
		"bundle_json": {
			"schema": "nyairo.suitcase.bundle.v1",
			"profile_mode": "full_practice",
			"origin_world_id": "coastal_tram_town",
			"character_pack": {"display_name": "小澄", "pronoun": "TA", "note": "C:\\Users\\secret\\key sk-abcdef1234567890"},
			"shared_memories": [{"id": "m1"}, {"id": "m2"}],
			"migrated_skills": [{"id": "s1"}],
			"keepsakes": [{"id": "k1"}]
		}
	}`
	pCode, pRaw, pDoc := doAuthedDesktopReq(t, cliOff, baseOff, sessOff, dOff.csrfToken, http.MethodPost, "/api/v07/suitcase", offlinePreviewReq)
	if pCode != http.StatusOK || pDoc["ok"] != true {
		t.Fatalf("offline suitcase preview failed: %d %s", pCode, pRaw)
	}
	if pDoc["zero_write"] != true || pDoc["read_only"] != true || pDoc["offline_fallback"] != true {
		t.Fatalf("unexpected preview flags: %v", pDoc)
	}
	linesRaw, _ := pDoc["preview_lines_cn"].([]any)
	if len(linesRaw) != 3 {
		t.Fatalf("expected exact 3 preview_lines_cn, got %d (%v)", len(linesRaw), linesRaw)
	}
	if strings.Contains(pRaw, `C:\Users`) || strings.Contains(pRaw, "sk-abcdef") {
		t.Fatalf("suitcase preview leaked host path or secret token: %s", pRaw)
	}
	if _, err := os.Lstat(nonExistentDayRoot); !os.IsNotExist(err) {
		t.Fatalf("DayRoot must remain untouched/non-existent during preview, got err=%v", err)
	}
	backupPath := filepath.Join(appDataDir(), "backups")
	if _, err := os.Lstat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("backupDir must not be created during preview, got err=%v", err)
	}

	// Sourceless quick preview (as triggered by #v05SuitcasePreviewBtn in pocket-phone.js)
	spCode, spRaw, spDoc := doAuthedDesktopReq(
		t, cliOff, baseOff, sessOff, dOff.csrfToken, http.MethodPost, "/api/v07/suitcase",
		`{"action":"preview","target_world_id":"harbor_02","cross_world_move":true}`,
	)
	if spCode != http.StatusOK || spDoc["ok"] != true {
		t.Fatalf("sourceless quick preview failed: %d %s", spCode, spRaw)
	}
	if spLines, _ := spDoc["preview_lines_cn"].([]any); len(spLines) != 3 {
		t.Fatalf("expected 3 preview_lines_cn on sourceless preview, got %v", spDoc["preview_lines_cn"])
	}
	if _, err := os.Lstat(nonExistentDayRoot); !os.IsNotExist(err) {
		t.Fatalf("DayRoot must remain untouched on sourceless preview")
	}

	// Part B: Online preview + cross-world import validation & forwarding
	populatedDayRoot := filepath.Join(t.TempDir(), "populated-day-root")
	if err := os.MkdirAll(filepath.Join(populatedDayRoot, "world"), 0o700); err != nil {
		t.Fatal(err)
	}
	sentinelFile := filepath.Join(populatedDayRoot, "world", "state.json")
	if err := os.WriteFile(sentinelFile, []byte("{\"ok\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu          sync.Mutex
		sawPreview  map[string]any
		sawImport   map[string]any
	)
	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/state":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "phone-csrf-w46-sc"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v02/runtime-migration":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			act, _ := body["action"].(string)
			mu.Lock()
			if act == "preview_suitcase_manifest" {
				sawPreview = body
			} else if act == "import_suitcase" {
				sawImport = body
			}
			mu.Unlock()
			if act == "preview_suitcase_manifest" {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok": true,
					"plain_preview_lines_cn": []any{
						"第一行：小澄（TA）· 完整随行箱",
						`第二行：包含两段共同记忆 D:\host\leak\file.json`,
						"第三行：迁入前只读核验通过",
					},
					"suitcase_preview": map[string]any{
						"profile_mode":   "full_practice",
						"host_path":      `D:\host\leak`,
						"private_diary":  "never-expose",
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"import_receipt": map[string]any{
					"status":           "imported",
					"target_world_id":  body["target_world_id"],
					"cross_world_move": body["cross_world_move"],
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/character/pack":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockPhone.Close()

	dayPort := w46LoopbackPort(t, mockPhone.URL)
	dOn, baseOn, sessOn, cliOn := startAuthedTestDesktop(t, dayPort)
	dOn.cfg.DayRoot = populatedDayRoot

	_, beforeTree, err := w46SnapshotDirTree(populatedDayRoot)
	if err != nil {
		t.Fatal(err)
	}

	onCode, onRaw, onDoc := doAuthedDesktopReq(
		t, cliOn, baseOn, sessOn, dOn.csrfToken, http.MethodPost, "/api/v07/suitcase",
		`{"action":"preview","bundle":{"schema":"nyairo.suitcase.bundle.v1","profile_mode":"full_practice"}}`,
	)
	if onCode != http.StatusOK || onDoc["ok"] != true || onDoc["offline_fallback"] != false {
		t.Fatalf("online suitcase preview failed: %d %s", onCode, onRaw)
	}
	if strings.Contains(onRaw, `D:\host\leak`) || strings.Contains(onRaw, "never-expose") {
		t.Fatalf("online preview leaked host path or private field: %s", onRaw)
	}
	_, afterTree, err := w46SnapshotDirTree(populatedDayRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeTree) != len(afterTree) {
		t.Fatalf("populated DayRoot entry count mutated during preview: before=%v after=%v", beforeTree, afterTree)
	}
	for k, mt := range beforeTree {
		if afterTree[k] != mt {
			t.Fatalf("populated DayRoot mtime mutated at %q during preview", k)
		}
	}
	mu.Lock()
	if sawPreview == nil || sawPreview["action"] != "preview_suitcase_manifest" {
		t.Fatalf("expected upstream preview_suitcase_manifest call, got %v", sawPreview)
	}
	mu.Unlock()

	// Invalid target_world_id traversal rejected with 400
	badImpCode, badImpRaw, _ := doAuthedDesktopReq(
		t, cliOn, baseOn, sessOn, dOn.csrfToken, http.MethodPost, "/api/v07/suitcase",
		`{"action":"import","target_world_id":"../escape_world","cross_world_move":true,"bundle_json":{"schema":"nyairo.suitcase.bundle.v1"}}`,
	)
	if badImpCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal target_world_id, got %d %s", badImpCode, badImpRaw)
	}

	// Valid target_world_id & cross_world_move forwarded on import
	impCode, impRaw, impDoc := doAuthedDesktopReq(
		t, cliOn, baseOn, sessOn, dOn.csrfToken, http.MethodPost, "/api/v07/suitcase",
		`{"action":"import","target_world_id":"mountain_book_town","cross_world_move":true,"bundle_json":{"schema":"nyairo.suitcase.bundle.v1","profile_mode":"full_practice"}}`,
	)
	if impCode != http.StatusOK || impDoc["ok"] != true {
		t.Fatalf("cross-world suitcase import failed: %d %s", impCode, impRaw)
	}
	mu.Lock()
	gotImp := sawImport
	mu.Unlock()
	if gotImp == nil || gotImp["target_world_id"] != "mountain_book_town" || gotImp["cross_world_move"] != true {
		t.Fatalf("expected target_world_id & cross_world_move forwarded to import_suitcase, got %v", gotImp)
	}
}

func TestV09Wave46WorldEditorActiveBeaconAndBuilderTryLiveScrub(t *testing.T) {
	parentDir := t.TempDir()
	dayRoot := filepath.Join(parentDir, "day-instance")
	wpDir := filepath.Join(dayRoot, "world-package")
	if err := os.MkdirAll(wpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wpDir, "world.json"), []byte("{\"world_id\":\"harbor_05\",\"name\":\"海港小镇\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wpDir, "topology.json"), []byte("{\"places\":[]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dayRoot, "nyairo-active-world.json"), []byte("{\"slug\":\"autumn_harbor\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock editor HTTP server so ensureWorldEditorRunning verifies beacon write without WSL launch
	mockEditor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/api/health":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		case "/api/bootstrap":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"active_world_id": "harbor_05",
				"draft": map[string]any{
					"package": map[string]any{
						"meta": map[string]any{"id": "harbor_05", "name": "海港小镇"},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockEditor.Close()
	edPort := w46LoopbackPort(t, mockEditor.URL)

	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/state":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "phone-csrf-w46-bt"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v04/builder-trylive":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"active_world_dir":  wpDir,
					"world_package_dir": wpDir,
					"actual_data_dir":   filepath.Join(parentDir, ".nyairo-world-editor", "autumn_harbor"),
					"note_cn":           "沙盒校验目录 " + wpDir + " 与 /mnt/d/secret/pkg 已隔离",
					"last_trylive_run": map[string]any{
						"three_line_summary_cn": "第一行：晨间从木廊顺畅走到面包房。\n第二行：午后在旧书店靠窗木桌避雨。\n第三行：傍晚沿河岸石阶回到家。",
						"broken_road_plain_cn":  "道路图不连通：「山坡瞭望台」还没连上道路，补一条小径就能顺畅往返。",
						"microzone_coverage": map[string]any{
							"window_side":         true,
							"room_side":           true,
							"discovered_zone_cnt": 4,
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockPhone.Close()
	dayPort := w46LoopbackPort(t, mockPhone.URL)

	d, baseURL, sess, client := startAuthedTestDesktop(t, dayPort)
	d.cfg.DayRoot = dayRoot
	d.cfg.EditorPort = edPort

	edURL, gotPort, err := d.ensureWorldEditorRunning()
	if err != nil || gotPort != edPort || edURL == "" {
		t.Fatalf("ensureWorldEditorRunning failed: url=%q port=%d err=%v", edURL, gotPort, err)
	}

	expectedBeacon := filepath.Join(parentDir, ".nyairo-world-editor", "autumn_harbor", "active_world_beacon.json")
	rawBeacon, rErr := os.ReadFile(expectedBeacon)
	if rErr != nil {
		t.Fatalf("expected active_world_beacon.json at %s: %v", expectedBeacon, rErr)
	}
	if bytes.Contains(rawBeacon, []byte("\r\n")) {
		t.Fatalf("active_world_beacon.json must use LF line endings")
	}
	var beaconDoc map[string]any
	if err := json.Unmarshal(rawBeacon, &beaconDoc); err != nil {
		t.Fatalf("unmarshal beacon json: %v", err)
	}
	if beaconDoc["schema"] != "nyairo.world_editor.active_world_beacon.v1" ||
		beaconDoc["slug"] != "autumn_harbor" ||
		beaconDoc["world_id"] != "harbor_05" ||
		beaconDoc["active_world_dir"] != filepath.Clean(wpDir) ||
		beaconDoc["world_package_dir"] != filepath.Clean(wpDir) {
		t.Fatalf("unexpected active_world_beacon.json contents: %v", beaconDoc)
	}

	// Verify /api/v07/v04-builder-trylive preserves three_line_summary_cn, broken_road_plain_cn, microzone_coverage
	// and NEVER exposes raw host filesystem paths in UI JSON!
	btCode, btRaw, btDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v04-builder-trylive", "")
	if btCode != http.StatusOK || btDoc["ok"] != true {
		t.Fatalf("GET /api/v07/v04-builder-trylive failed: %d %s", btCode, btRaw)
	}
	if strings.Contains(btRaw, wpDir) || strings.Contains(btRaw, "/mnt/d/secret") ||
		strings.Contains(btRaw, "active_world_dir") || strings.Contains(btRaw, "world_package_dir") ||
		strings.Contains(btRaw, "actual_data_dir") {
		t.Fatalf("builder-trylive response leaked raw host filesystem path: %s", btRaw)
	}
	builderMap, _ := btDoc["builder"].(map[string]any)
	if builderMap == nil {
		t.Fatalf("missing builder map in %s", btRaw)
	}
	for _, preserveKey := range []string{"three_line_summary_cn", "broken_road_plain_cn", "microzone_coverage"} {
		if builderMap[preserveKey] == nil || btDoc[preserveKey] == nil {
			t.Fatalf("expected %q preserved on builder and top-level response: %s", preserveKey, btRaw)
		}
	}
	beaconUI, _ := btDoc["active_world_beacon"].(map[string]any)
	if beaconUI == nil || beaconUI["bound"] != true || beaconUI["slug"] != "autumn_harbor" {
		t.Fatalf("expected safe path-free active_world_beacon summary, got %v", btDoc["active_world_beacon"])
	}
}

func TestV09Wave46CrossStackRealPythonSmoke(t *testing.T) {
	backendRoot := `D:\nyairo-rc1-body-backend`
	if st, err := os.Stat(backendRoot); err != nil || !st.IsDir() {
		t.Skip("backend repo not present on this machine")
	}
	pyBin, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python not in PATH")
	}

	tempParent := t.TempDir()
	dayRoot := filepath.Join(tempParent, "day-instance")
	wpDir := filepath.Join(dayRoot, "world-package")
	if err := os.MkdirAll(wpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(wpDir, "world.json"), []byte("{\"world_id\":\"smoke_world_46\",\"name\":\"测试港湾\"}\n"), 0o600)
	_ = os.WriteFile(filepath.Join(wpDir, "topology.json"), []byte("{\"places\":[]}\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dayRoot, "nyairo-active-world.json"), []byte("{\"slug\":\"smoke_slug\"}\n"), 0o600)

	beaconPath, _, bErr := writeWorldEditorActiveBeacon(Config{DayRoot: dayRoot})
	if bErr != nil || beaconPath == "" {
		t.Fatalf("writeWorldEditorActiveBeacon error: %v", bErr)
	}
	actualDataDir := filepath.Dir(beaconPath)
	goCS := v05EncodeShortwaveCallsign24(1, 2, 10, 3, 1, 4, 19, 0x1234)

	pyScript := `
import importlib.util, json, sys
from pathlib import Path

repo = Path(sys.argv[1])
day_root = Path(sys.argv[2])
actual_data_dir = Path(sys.argv[3])
go_cs = sys.argv[4]

sys.path.insert(0, str(repo / "components" / "world-editor"))
sys.path.insert(0, str(repo))
from components.phone import v05_home_craft_view as hcv

code1, doc1 = hcv.mutate_v05_home_craft_view(day_root, {"action": "tune_shortwave_callsign", "callsign": go_cs})
code2, doc2 = hcv.mutate_v05_home_craft_view(day_root, {"action": "mint_shortwave_callsign"})
minted = ((doc2.get("shortwave_station") or {}).get("last_minted_callsign")) or ""

spec = importlib.util.spec_from_file_location("we_srv", repo / "components" / "world-editor" / "server.py")
we_srv = importlib.util.module_from_spec(spec)
spec.loader.exec_module(we_srv)
we_srv._load_active_world_package = lambda raw: {"package_dir": str(Path(raw).resolve())} if (Path(raw) / "world.json").is_file() else None
resolved_beacon = we_srv._read_active_world_beacon(actual_data_dir)
beacon_dir = resolved_beacon["package_dir"] if isinstance(resolved_beacon, dict) else ""

print(json.dumps({
    "tune_code": code1,
    "tune_ok": bool(doc1.get("ok")),
    "mint_code": code2,
    "minted": minted,
    "beacon_dir": beacon_dir,
}))
`
	cmd := exec.Command(pyBin, "-B", "-c", pyScript, backendRoot, dayRoot, actualDataDir, goCS)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	out, cErr := cmd.Output()
	if cErr != nil {
		t.Fatalf("cross-stack python smoke failed: %v\n%s", cErr, string(out))
	}
	var res map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
		t.Fatalf("unmarshal python output %q: %v", string(out), err)
	}
	if res["tune_ok"] != true {
		t.Fatalf("Python rejected Go-encoded 24-char callsign %q: %v", goCS, res)
	}
	pyMinted, _ := res["minted"].(string)
	if _, ok := v05VerifyShortwaveCallsign24(pyMinted); !ok {
		t.Fatalf("Go rejected Python-minted 24-char callsign %q", pyMinted)
	}
	gotBeaconDir, _ := res["beacon_dir"].(string)
	if filepath.Clean(gotBeaconDir) != filepath.Clean(wpDir) {
		t.Fatalf("world-editor _read_active_world_beacon got %q, want %q", gotBeaconDir, filepath.Clean(wpDir))
	}
}

func TestV09Wave46SourceHygiene(t *testing.T) {
	ownedFiles := []string{
		"v05_living_world.go",
		"v05.go",
		"v07_extra.go",
		"v09_wave46_town_suitcase_proxy_test.go",
	}
	for _, fn := range ownedFiles {
		raw, err := os.ReadFile(fn)
		if err != nil {
			t.Fatalf("read %s: %v", fn, err)
		}
		if !utf8.Valid(raw) {
			t.Fatalf("%s is not valid UTF-8", fn)
		}
		if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("%s contains UTF-8 BOM", fn)
		}
		if bytes.Contains(raw, []byte("\r")) {
			t.Fatalf("%s contains CR/CRLF; must use pure LF", fn)
		}
		text := string(raw)
		for idx, r := range text {
			if r >= 0x2500 && r <= 0x257F {
				continue
			}
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0xFE00 && r <= 0xFE0F) {
				line := 1 + strings.Count(text[:idx], "\n")
				t.Fatalf("%s contains disallowed symbol/emoji U+%04X at line %d", fn, r, line)
			}
		}
	}

	// Strict zero non-vegetarian literals and zero gender/character pronouns in newly written/updated v05_living_world.go & test
	forbidPronouns := []string{"\u5979", "\u4ed6", "\u5343\u4ee3"}
	for _, strictFile := range []string{"v05_living_world.go", "v09_wave46_town_suitcase_proxy_test.go"} {
		b, _ := os.ReadFile(strictFile)
		s := string(b)
		if v05ContainsNonVeg(s) {
			t.Fatalf("%s contains literal non-vegetarian token", strictFile)
		}
		for _, pr := range forbidPronouns {
			if strings.Contains(s, pr) {
				t.Fatalf("%s contains forbidden pronoun/name %q", strictFile, pr)
			}
		}
	}
}
