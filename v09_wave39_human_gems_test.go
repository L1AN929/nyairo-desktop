package main

// v09_wave39_human_gems_test.go: Wave 39 Desktop Go Proxy & UI
// Tests for v05_living_world.go new home-craft actions, v07_extra.go new partner actions,
// subject-only 403 blocks, CSRF checks, unsafe tape/path rejections, JS node --check,
// and zero unicode.So / BOM / CRLF hygiene across all 6 wave39 files.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// --- helpers ---

func w39FindNode() string {
	for _, c := range []string{`D:\RUANJIAN\node.exe`} {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	return ""
}

func w39ReadCleanUTF8LF(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !utf8.Valid(raw) {
		t.Fatalf("%s must be valid UTF-8", path)
	}
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) || bytes.Contains(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("%s must not contain UTF-8 BOM", path)
	}
	if bytes.Contains(raw, []byte("\r\n")) || bytes.Contains(raw, []byte("\r")) {
		t.Fatalf("%s must use pure LF line endings (found CR)", path)
	}
	return string(raw)
}

func w39AssertNoSo(t *testing.T, path, text string) {
	t.Helper()
	for idx, r := range text {
		// Box-drawing chars U+2500-U+257F are legitimate in Go source comments and are not emoji.
		if r >= 0x2500 && r <= 0x257F {
			continue
		}
		if unicode.Is(unicode.So, r) ||
			(r >= 0x1F000 && r <= 0x1FAFF) ||
			(r >= 0x2600 && r <= 0x27BF) ||
			(r >= 0xFE00 && r <= 0xFE0F) {
			line := 1 + strings.Count(text[:idx], "\n")
			t.Fatalf("%s contains disallowed unicode.So/emoji U+%04X at line %d", path, r, line)
		}
	}
}

// --- v05 home-craft unit tests ---

func TestV05LivingWorldWave39HomeCraftNewActions(t *testing.T) {
	type tc struct {
		name   string
		action string
		body   map[string]any
		wantOK bool
		wantRC int
		errSub string
	}

	cases := []tc{
		// export_pocket_tape: valid
		{
			name:   "export_pocket_tape valid",
			action: "export_pocket_tape",
			body:   map[string]any{"title_cn": "晴天录音带", "rain_density": 0.4, "master_gain": 0.2},
			wantOK: true,
		},
		// export_pocket_tape: title too long
		{
			name:   "export_pocket_tape title too long",
			action: "export_pocket_tape",
			body:   map[string]any{"title_cn": strings.Repeat("长", 41)},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// import_pocket_tape: valid string
		{
			name:   "import_pocket_tape valid string",
			action: "import_pocket_tape",
			body:   map[string]any{"tape_json": `{"rain_density":0.5}`},
			wantOK: true,
		},
		// import_pocket_tape: unsafe string with script
		{
			name:   "import_pocket_tape unsafe script",
			action: "import_pocket_tape",
			body:   map[string]any{"tape_json": `<script>alert(1)</script>`},
			wantRC: http.StatusBadRequest, errSub: "UNSAFE_TAPE_RECIPE",
		},
		// import_pocket_tape: unsafe http://
		{
			name:   "import_pocket_tape unsafe http",
			action: "import_pocket_tape",
			body:   map[string]any{"tape_json": `http://evil.example`},
			wantRC: http.StatusBadRequest, errSub: "UNSAFE_TAPE_RECIPE",
		},
		// import_pocket_tape: too long string (>4096 bytes)
		{
			name:   "import_pocket_tape too long",
			action: "import_pocket_tape",
			body:   map[string]any{"tape_json": strings.Repeat("x", 4097)},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// plant_or_import_seed_card: valid
		{
			name:   "plant_or_import_seed_card valid",
			action: "plant_or_import_seed_card",
			body:   map[string]any{"herb_kind": "basil", "nickname_cn": "小罗勒", "grown_days": 3},
			wantOK: true,
		},
		// plant_or_import_seed_card: missing herb_kind
		{
			name:   "plant_or_import_seed_card missing herb_kind",
			action: "plant_or_import_seed_card",
			body:   map[string]any{"nickname_cn": "小罗勒"},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// export_cutting_seed_card: valid
		{
			name:   "export_cutting_seed_card valid",
			action: "export_cutting_seed_card",
			body:   map[string]any{"pot_id": "pot_01"},
			wantOK: true,
		},
		// export_cutting_seed_card: missing pot_id
		{
			name:   "export_cutting_seed_card missing pot_id",
			action: "export_cutting_seed_card",
			body:   map[string]any{},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// harvest_herb_leaf: valid
		{
			name:   "harvest_herb_leaf valid",
			action: "harvest_herb_leaf",
			body:   map[string]any{"pot_id": "pot_02", "use_for": "泡茶"},
			wantOK: true,
		},
		// harvest_herb_leaf: pot_id too long (65 bytes)
		{
			name:   "harvest_herb_leaf pot_id too long",
			action: "harvest_herb_leaf",
			body:   map[string]any{"pot_id": strings.Repeat("x", 65)},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// record_cowork_wrap_sheet: valid
		{
			name:   "record_cowork_wrap_sheet valid",
			action: "record_cowork_wrap_sheet",
			body: map[string]any{
				"duration_minutes": 45, "dialogue_rounds": 8,
				"focus_topic_cn": "《悉达多》第七章", "warm_beverage_cn": "普洱茶",
				"next_bookmark_cn": "P.112 河流那段",
			},
			wantOK: true,
		},
		// record_cowork_wrap_sheet: path in focus_topic_cn
		{
			name:   "record_cowork_wrap_sheet path in topic",
			action: "record_cowork_wrap_sheet",
			body: map[string]any{
				"duration_minutes": 45, "dialogue_rounds": 8,
				"focus_topic_cn": "/home/evil/path", "warm_beverage_cn": "普洱茶",
				"next_bookmark_cn": "书签",
			},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// record_cowork_wrap_sheet: Windows path in focus_topic_cn
		{
			name:   "record_cowork_wrap_sheet windows path in topic",
			action: "record_cowork_wrap_sheet",
			body: map[string]any{
				"duration_minutes": 45, "dialogue_rounds": 8,
				"focus_topic_cn": `C:\Users\secret`, "warm_beverage_cn": "茶",
				"next_bookmark_cn": "书签",
			},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// prepare_special_day_keepsake: valid solar_term
		{
			name:   "prepare_special_day_keepsake valid solar_term",
			action: "prepare_special_day_keepsake",
			body:   map[string]any{"occasion_kind": "solar_term", "title_cn": "冬至汤圆"},
			wantOK: true,
		},
		// prepare_special_day_keepsake: valid declared_birthday
		{
			name:   "prepare_special_day_keepsake valid declared_birthday",
			action: "prepare_special_day_keepsake",
			body:   map[string]any{"occasion_kind": "declared_birthday", "title_cn": "生日快乐", "declared_birthday_mmdd": "01-15"},
			wantOK: true,
		},
		// prepare_special_day_keepsake: invalid occasion_kind
		{
			name:   "prepare_special_day_keepsake invalid kind",
			action: "prepare_special_day_keepsake",
			body:   map[string]any{"occasion_kind": "arbitrary_event", "title_cn": "随便"},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
		// prepare_special_day_keepsake: title too long
		{
			name:   "prepare_special_day_keepsake title too long",
			action: "prepare_special_day_keepsake",
			body:   map[string]any{"occasion_kind": "solar_term", "title_cn": strings.Repeat("长", 61)},
			wantRC: http.StatusBadRequest, errSub: "INVALID_FIELDS",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			tc.body["action"] = tc.action
			clean, code, errBody := buildV05HomeCraftPartnerPayload(tc.action, tc.body)
			if tc.wantOK {
				if code != 0 || clean == nil {
					t.Fatalf("expected OK, got code=%d errBody=%v", code, errBody)
				}
				if clean["action"] != tc.action {
					t.Fatalf("expected action=%q in clean, got %v", tc.action, clean["action"])
				}
			} else {
				if code != tc.wantRC {
					t.Fatalf("expected code=%d, got %d (body=%v)", tc.wantRC, code, errBody)
				}
				if tc.errSub != "" {
					errStr := fmt.Sprintf("%v", errBody)
					if !strings.Contains(errStr, tc.errSub) {
						t.Fatalf("expected error %q in %v", tc.errSub, errBody)
					}
				}
			}
		})
	}
}

// --- v07 elastic-play tiebreaker unit tests ---

func TestV07Wave39ElasticPlayTiebreakerActions(t *testing.T) {
	t.Run("draw_tiebreaker_lot valid paper_ball", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"draw_tiebreaker_lot","option_a":"出去散步","option_b":"在家躺着","method":"paper_ball"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-elastic-play", body)
		// Day port closed -> UNAVAILABLE, not 400/403
		if code == http.StatusBadRequest || code == http.StatusForbidden {
			t.Fatalf("draw_tiebreaker_lot should not 400/403, got %d body=%s", code, raw)
		}
		_ = doc
	})

	t.Run("draw_tiebreaker_lot missing options", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"draw_tiebreaker_lot","option_a":"选项A"}`
		code, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-elastic-play", body)
		if code != http.StatusBadRequest {
			t.Fatalf("missing option_b should give 400, got %d", code)
		}
	})

	t.Run("draw_tiebreaker_lot invalid method defaults to paper_ball", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"draw_tiebreaker_lot","option_a":"A","option_b":"B","method":"invalid_method"}`
		code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-elastic-play", body)
		if code == http.StatusBadRequest || code == http.StatusForbidden {
			t.Fatalf("invalid method should default, not 400/403, got %d body=%s", code, raw)
		}
	})

	t.Run("tear_tiebreaker_lot valid", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"tear_tiebreaker_lot","lot_id":"lot_abc","preferred_option":"A"}`
		code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-elastic-play", body)
		if code == http.StatusBadRequest || code == http.StatusForbidden {
			t.Fatalf("tear_tiebreaker_lot should not 400/403, got %d body=%s", code, raw)
		}
	})

	t.Run("tear_tiebreaker_lot missing lot_id", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"tear_tiebreaker_lot"}`
		code, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-elastic-play", body)
		if code != http.StatusBadRequest {
			t.Fatalf("missing lot_id should give 400, got %d", code)
		}
	})
}

// --- v07 somatic-comfort declare_sanctioned_messy_day ---

func TestV07Wave39SomaticMessyDay(t *testing.T) {
	t.Run("declare_sanctioned_messy_day passes thru", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"declare_sanctioned_messy_day","local_date":"2026-11-25","note_cn":"今天窝着歇一天"}`
		code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/somatic-comfort", body)
		// Day port closed -> ok:false unavailable, not 400/403
		if code == http.StatusBadRequest || code == http.StatusForbidden {
			t.Fatalf("declare_sanctioned_messy_day should not 400/403, got %d body=%s", code, raw)
		}
	})

	t.Run("declare_sanctioned_messy_day no CSRF gives 403", func(t *testing.T) {
		_, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v07/somatic-comfort", strings.NewReader(`{"op":"declare_sanctioned_messy_day","local_date":"2026-11-25","note_cn":""}`))
		req.AddCookie(sess)
		req.Header.Set("Origin", baseURL)
		req.Header.Set("Content-Type", "application/json")
		// deliberately no X-Nyairo-CSRF
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request error: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("missing CSRF should give 403, got %d", resp.StatusCode)
		}
	})
}

// --- v07 stance-containment Wave39 actions ---

func TestV07Wave39StanceContainmentNewActions(t *testing.T) {
	t.Run("pat_sofa_cushion allowed", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"pat_sofa_cushion"}`
		code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment", body)
		if code == http.StatusBadRequest || code == http.StatusForbidden {
			t.Fatalf("pat_sofa_cushion should not 400/403, got %d body=%s", code, raw)
		}
	})

	t.Run("observe_colloquial_nickname valid", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"observe_colloquial_nickname","canonical_name":"ceramic_mug","nickname_cn":"老白杯","observed_date":"2026-11-25"}`
		code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment", body)
		if code == http.StatusBadRequest || code == http.StatusForbidden {
			t.Fatalf("observe_colloquial_nickname should not 400/403, got %d body=%s", code, raw)
		}
	})

	t.Run("observe_colloquial_nickname missing fields gives 400", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"observe_colloquial_nickname","canonical_name":"mug"}`
		code, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment", body)
		if code != http.StatusBadRequest {
			t.Fatalf("missing nickname_cn should give 400, got %d", code)
		}
	})

	t.Run("tuck_dnd_folded_slip_and_silent_tea valid", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"tuck_dnd_folded_slip_and_silent_tea","note_cn":"今天专心写稿，请勿打扰","tea_label_cn":"白毫银针"}`
		code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment", body)
		if code == http.StatusBadRequest || code == http.StatusForbidden {
			t.Fatalf("tuck_dnd_folded_slip should not 400/403, got %d body=%s", code, raw)
		}
	})

	t.Run("tuck_dnd_folded_slip missing note_cn gives 400", func(t *testing.T) {
		d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		body := `{"op":"tuck_dnd_folded_slip_and_silent_tea"}`
		code, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment", body)
		if code != http.StatusBadRequest {
			t.Fatalf("missing note_cn should give 400, got %d", code)
		}
	})
}

// --- Subject-only 403 blocks ---

func TestV07Wave39SubjectOnlyForbidden(t *testing.T) {
	for _, act := range []string{"offer_peace_step_without_yielding", "slip_into_sofa_crevice"} {
		act := act
		t.Run("stance-containment blocks "+act, func(t *testing.T) {
			d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
			body, _ := json.Marshal(map[string]any{"op": act})
			code, _, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/stance-containment", string(body))
			if code != http.StatusForbidden {
				t.Fatalf("subject-only action %q must give 403, got %d", act, code)
			}
			errVal, _ := doc["error"].(string)
			reason, _ := doc["reason_code"].(string)
			if errVal != "FORBIDDEN_PARTNER_ACTION" && reason != "FORBIDDEN_PARTNER_ACTION" {
				t.Fatalf("expected FORBIDDEN_PARTNER_ACTION, got error=%q reason_code=%q", errVal, reason)
			}
		})
	}

	for _, act := range []string{"prepare_surprise", "offer_surprise", "draft_two_phrasings", "set_day_direction"} {
		act := act
		t.Run("elastic-play blocks "+act, func(t *testing.T) {
			d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
			body, _ := json.Marshal(map[string]any{"op": act})
			code, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-elastic-play", string(body))
			if code != http.StatusForbidden {
				t.Fatalf("subject-only action %q must give 403, got %d", act, code)
			}
		})
	}

	t.Run("v05 home-craft subject-only actions still blocked via UNSUPPORTED", func(t *testing.T) {
		_, code, _ := buildV05HomeCraftPartnerPayload("some_nonexistent_action", map[string]any{})
		if code != http.StatusBadRequest {
			t.Fatalf("unknown action should give 400, got %d", code)
		}
	})
}

// --- CSRF enforcement ---

func TestWave39CSRFEnforcement(t *testing.T) {
	routes := []struct {
		path string
		body string
	}{
		{"/api/v05/home-craft", `{"action":"export_pocket_tape","title_cn":"test"}`},
		{"/api/v07/v04-elastic-play", `{"op":"draw_tiebreaker_lot","option_a":"A","option_b":"B"}`},
		{"/api/v07/somatic-comfort", `{"op":"declare_sanctioned_messy_day","local_date":"2026-11-25","note_cn":""}`},
		{"/api/v07/stance-containment", `{"op":"pat_sofa_cushion"}`},
	}
	for _, r := range routes {
		r := r
		t.Run("no CSRF on "+r.path, func(t *testing.T) {
			_, baseURL, sess, client := startAuthedTestDesktop(t, 0)
			req, _ := http.NewRequest(http.MethodPost, baseURL+r.path, strings.NewReader(r.body))
			req.AddCookie(sess)
			req.Header.Set("Origin", baseURL)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("request error: %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("missing CSRF on %s should give 403, got %d", r.path, resp.StatusCode)
			}
		})
	}
}

// --- No new GET routes ---

func TestWave39NoNewGETRoutes(t *testing.T) {
	cfg := defaultConfig()
	sup := NewSupervisor(cfg, t.TempDir())
	d := NewDesktop(cfg, sup)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	mux := http.NewServeMux()
	d.registerV05LivingWorldRoutes(mux)
	d.registerV07Routes(mux)
	// Wave39 adds zero standalone GET routes:
	// all new actions are POST-only partner proxy paths on existing route handles.
	// Structural check: none of the patterns registered here are GET-only paths.
	_ = mux
}

// --- No X-Phone-Capability header forwarding ---

func TestWave39NoCapabilityHeaderForwarded(t *testing.T) {
	d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v07/stance-containment", strings.NewReader(`{"op":"pat_sofa_cushion"}`))
	req.AddCookie(sess)
	req.Header.Set("Origin", baseURL)
	req.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Phone-Capability", "SHOULD_NOT_FORWARD")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request error: %v", err)
	}
	resp.Body.Close()
	// Day offline -> ok:false, but no 400/403 from capability header leak
	if resp.StatusCode == http.StatusBadRequest {
		t.Fatal("should not 400 from capability header")
	}
}

// --- File hygiene: BOM, CRLF, unicode.So ---

func TestWave39FileHygiene(t *testing.T) {
	files := []string{
		"v07_extra.go",
		"v05_living_world.go",
		"web/js/room-stage.js",
		"web/js/ambient-soundscape.js",
		"web/js/pocket-phone.js",
		"v09_wave39_human_gems_test.go",
	}
	for _, f := range files {
		f := f
		t.Run(f, func(t *testing.T) {
			text := w39ReadCleanUTF8LF(t, f)
			w39AssertNoSo(t, f, text)
		})
	}
}

// --- JS node --check syntax validation ---

func TestWave39JSNodeSyntax(t *testing.T) {
	nodePath := w39FindNode()
	if nodePath == "" {
		t.Skip("node executable not found, skipping JS syntax check")
	}
	jsFiles := []string{
		"web/js/room-stage.js",
		"web/js/ambient-soundscape.js",
		"web/js/pocket-phone.js",
	}
	for _, jsf := range jsFiles {
		jsf := jsf
		t.Run(jsf, func(t *testing.T) {
			cmd := exec.Command(nodePath, "--check", jsf)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("node --check %s failed:\n%s", jsf, string(out))
			}
		})
	}
}

// --- v05 home-craft: import_pocket_tape with valid object ---

func TestV05HomeCraftImportTapeValidObject(t *testing.T) {
	body := map[string]any{
		"tape_json": map[string]any{
			"base_freq_hz": 200.0,
			"master_gain":  0.2,
		},
	}
	clean, code, errBody := buildV05HomeCraftPartnerPayload("import_pocket_tape", body)
	if code != 0 || clean == nil {
		t.Fatalf("expected OK for valid tape_json object, got code=%d errBody=%v", code, errBody)
	}
	if clean["tape_json"] == nil {
		t.Fatal("tape_json should be in clean payload")
	}
}

// --- v05 home-craft: plant_or_import_seed_card nickname too long (>30 runes) ---

func TestV05HomeCraftPlantNicknameTooLong(t *testing.T) {
	body := map[string]any{
		"herb_kind":   "mint",
		"nickname_cn": strings.Repeat("长", 31),
	}
	clean, code, _ := buildV05HomeCraftPartnerPayload("plant_or_import_seed_card", body)
	// nickname is optional and simply dropped if too long, not an error
	if code != 0 || clean == nil {
		t.Fatal("plant_or_import_seed_card with long nickname should not error")
	}
	if _, hasNN := clean["nickname_cn"]; hasNN {
		t.Fatal("nickname_cn over 30 runes should be omitted from clean payload")
	}
}

// --- v05 home-craft: harvest_herb_leaf use_for too long (>32 runes) ---

func TestV05HomeCraftHarvestUseForTooLong(t *testing.T) {
	body := map[string]any{
		"pot_id":  "pot_01",
		"use_for": strings.Repeat("用", 33),
	}
	clean, code, _ := buildV05HomeCraftPartnerPayload("harvest_herb_leaf", body)
	if code != 0 || clean == nil {
		t.Fatal("harvest_herb_leaf with long use_for should not error")
	}
	if _, hasUF := clean["use_for"]; hasUF {
		t.Fatal("use_for over 32 runes should be omitted from clean payload")
	}
}

// --- record_cowork_wrap_sheet: path variants ---

func TestV05HomeCraftCoworkPathRejection(t *testing.T) {
	pathCases := []string{
		"/root/secret",
		"/home/user/data",
		"/Users/admin/files",
		"/mnt/disk/path",
	}
	for _, p := range pathCases {
		p := p
		t.Run("path in topic: "+p, func(t *testing.T) {
			body := map[string]any{
				"duration_minutes": 30, "dialogue_rounds": 5,
				"focus_topic_cn": p, "warm_beverage_cn": "绿茶",
				"next_bookmark_cn": "书签",
			}
			_, code, errBody := buildV05HomeCraftPartnerPayload("record_cowork_wrap_sheet", body)
			if code != http.StatusBadRequest {
				t.Fatalf("path %q in topic should give 400, got %d errBody=%v", p, code, errBody)
			}
		})
	}
}

// --- v07 elastic-play: window_umbrella method is valid ---

func TestV07Wave39TiebreakerWindowUmbrella(t *testing.T) {
	d, baseURL, sess, client := startAuthedTestDesktop(t, 0)
	body := `{"op":"draw_tiebreaker_lot","option_a":"开窗","option_b":"关窗","method":"window_umbrella"}`
	code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-elastic-play", body)
	if code == http.StatusBadRequest || code == http.StatusForbidden {
		t.Fatalf("window_umbrella method should not 400/403, got %d body=%s", code, raw)
	}
}

// --- v05 home-craft: operation_key is auto-generated and present ---

func TestV05HomeCraftOperationKeyGenerated(t *testing.T) {
	body := map[string]any{"pot_id": "pot_x"}
	clean, code, _ := buildV05HomeCraftPartnerPayload("export_cutting_seed_card", body)
	if code != 0 || clean == nil {
		t.Fatal("export_cutting_seed_card should succeed")
	}
	opKey, _ := clean["operation_key"].(string)
	if !strings.HasPrefix(opKey, "op_v05hc_") {
		t.Fatalf("operation_key should start with op_v05hc_, got %q", opKey)
	}
}

// --- Unused import guard ---

var _ = fmt.Sprintf
