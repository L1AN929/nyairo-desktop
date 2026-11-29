package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
)

func TestV02FinalClosureGatewayBuildersAndStrictValidation(t *testing.T) {
	validSha := strings.Repeat("a1", 32)

	// 1. F-025 buildV02IngestAudioNotePayload: valid with optional fields + strict stripping + zero actor_side
	audioPayload, errCode, errDoc := buildV02IngestAudioNotePayload(map[string]any{
		"action":            "ingest_audio_note",
		"title_cn":          "晚间窗外细雨声",
		"duration_seconds":  18.5,
		"audio_format":      "WAV",
		"source_kind":       "local_file",
		"sha256_hex":        strings.ToUpper(validSha),
		"transcript_cn":     "雨点敲打铁皮雨棚的声音",
		"ambient_tag_cn":    "雨夜窗边",
		"shared":            true,
		"operation_key":     "FORGED_OP_KEY",
		"actor_side":        "subject",
		"transcript_status": "USER_SUPPLIED",
		"capability_token":  "secret-cap",
	})
	if errCode != 0 || errDoc != nil || audioPayload == nil {
		t.Fatalf("valid ingest_audio_note rejected: code=%d doc=%+v", errCode, errDoc)
	}
	if audioPayload["action"] != "ingest_audio_note" ||
		audioPayload["title_cn"] != "晚间窗外细雨声" ||
		audioPayload["duration_seconds"] != 18.5 ||
		audioPayload["audio_format"] != "wav" ||
		audioPayload["source_kind"] != "local_file" ||
		audioPayload["sha256_hex"] != validSha ||
		audioPayload["transcript_cn"] != "雨点敲打铁皮雨棚的声音" ||
		audioPayload["ambient_tag_cn"] != "雨夜窗边" ||
		audioPayload["shared"] != true {
		t.Fatalf("unexpected ingest_audio_note payload: %+v", audioPayload)
	}
	if opKey, _ := audioPayload["operation_key"].(string); !strings.HasPrefix(opKey, "desk-v02cm") || opKey == "FORGED_OP_KEY" {
		t.Fatalf("expected freshly minted desk-v02cm operation_key, got %q", opKey)
	}
	for _, forbidden := range []string{"actor_side", "transcript_status", "capability_token"} {
		if _, leaked := audioPayload[forbidden]; leaked {
			t.Fatalf("ingest_audio_note leaked forbidden key %q: %+v", forbidden, audioPayload)
		}
	}

	// Default audio_format / source_kind / shared when omitted
	minAudio, minCode, minErr := buildV02IngestAudioNotePayload(map[string]any{
		"title_cn":         "晨间茶壶鸣声",
		"duration_seconds": 6,
	})
	if minCode != 0 || minErr != nil || minAudio["audio_format"] != "voice_memo" || minAudio["source_kind"] != "ambient_memo" || minAudio["shared"] != true {
		t.Fatalf("default ingest_audio_note mismatch: code=%d err=%+v payload=%+v", minCode, minErr, minAudio)
	}

	// Invalid ingest_audio_note inputs -> 400
	badAudioCases := []map[string]any{
		{"duration_seconds": 10},
		{"title_cn": "   ", "duration_seconds": 10},
		{"title_cn": strings.Repeat("音", 81), "duration_seconds": 10},
		{"title_cn": "太短", "duration_seconds": 0.4},
		{"title_cn": "太长", "duration_seconds": 600.5},
		{"title_cn": "布尔时长", "duration_seconds": true},
		{"title_cn": "错格式", "duration_seconds": 10, "audio_format": "flac"},
		{"title_cn": "错来源", "duration_seconds": 10, "source_kind": "cloud_url"},
		{"title_cn": "错指纹长度", "duration_seconds": 10, "sha256_hex": "abcd1234"},
		{"title_cn": "错指纹字符", "duration_seconds": 10, "sha256_hex": strings.Repeat("z", 64)},
		{"title_cn": "错共享类型", "duration_seconds": 10, "shared": "yes"},
		{"title_cn": "错转写类型", "duration_seconds": 10, "transcript_cn": 123},
	}
	for i, bc := range badAudioCases {
		_, c, d := buildV02IngestAudioNotePayload(bc)
		if c != http.StatusBadRequest || d == nil || d["ok"] != false {
			t.Fatalf("badAudioCases[%d] (%+v) expected 400 ok:false, got %d %+v", i, bc, c, d)
		}
	}

	// 2. Runtime closure builders: all 6 partner actions + zero actor_side + strict rejection
	validRuntimeCases := []struct {
		act   string
		req   map[string]any
		check func(t *testing.T, p map[string]any)
	}{
		{
			act: "configure_proactive_outbound",
			req: map[string]any{
				"enabled":              true,
				"quiet_start_hm":       "22:30",
				"quiet_end_hm":         "07:30",
				"daily_cap":            3,
				"min_cooldown_minutes": 120,
				"actor_side":           "subject",
				"operation_key":        "SPOOF",
			},
			check: func(t *testing.T, p map[string]any) {
				if p["enabled"] != true || p["quiet_start_hm"] != "22:30" || p["quiet_end_hm"] != "07:30" || p["daily_cap"] != 3 || p["min_cooldown_minutes"] != 120 {
					t.Fatalf("unexpected configure_proactive_outbound payload: %+v", p)
				}
			},
		},
		{
			act: "acknowledge_or_cancel_proactive_message",
			req: map[string]any{
				"message_id": "pmsg_001",
				"decision":   "ACKNOWLEDGE",
				"actor_side": "subject",
			},
			check: func(t *testing.T, p map[string]any) {
				if p["message_id"] != "pmsg_001" || p["decision"] != "acknowledge" {
					t.Fatalf("unexpected acknowledge payload: %+v", p)
				}
			},
		},
		{
			act: "prepare_dignified_retirement",
			req: map[string]any{
				"reason_cn":        "准备休整一段时间",
				"farewell_note_cn": "把这些安静的日子好好收进归档",
				"actor_side":       "subject",
			},
			check: func(t *testing.T, p map[string]any) {
				if p["reason_cn"] != "准备休整一段时间" || p["farewell_note_cn"] != "把这些安静的日子好好收进归档" {
					t.Fatalf("unexpected prepare_dignified_retirement payload: %+v", p)
				}
			},
		},
		{
			act: "cancel_dignified_retirement",
			req: map[string]any{
				"actor_side":   "subject",
				"extra_unsafe": true,
			},
			check: func(t *testing.T, p map[string]any) {
				if len(p) != 2 {
					t.Fatalf("cancel_dignified_retirement should only contain action & operation_key, got %+v", p)
				}
			},
		},
		{
			act: "confirm_dignified_retirement",
			req: map[string]any{
				"confirmation_phrase": "确认温和封存归档",
				"farewell_note_cn":    "谢谢陪伴，珍重",
				"actor_side":          "subject",
			},
			check: func(t *testing.T, p map[string]any) {
				if p["confirmation_phrase"] != "确认温和封存归档" || p["farewell_note_cn"] != "谢谢陪伴，珍重" {
					t.Fatalf("unexpected confirm_dignified_retirement payload: %+v", p)
				}
			},
		},
		{
			act: "revoke_representation_lease",
			req: map[string]any{
				"scope":      "skill_book",
				"lease_id":   "lease_2026_01",
				"reason_cn":  "伴侣端主动收回",
				"actor_side": "subject",
			},
			check: func(t *testing.T, p map[string]any) {
				if p["scope"] != "skill_book" || p["lease_id"] != "lease_2026_01" || p["reason_cn"] != "伴侣端主动收回" {
					t.Fatalf("unexpected revoke_representation_lease payload: %+v", p)
				}
			},
		},
	}

	for _, vc := range validRuntimeCases {
		p, c, d := buildV02RuntimeClosurePayload(vc.act, vc.req)
		if c != 0 || d != nil || p == nil {
			t.Fatalf("action %s unexpectedly rejected: %d %+v", vc.act, c, d)
		}
		if p["action"] != vc.act {
			t.Fatalf("action mismatch: got %v want %s", p["action"], vc.act)
		}
		if _, hasActor := p["actor_side"]; hasActor {
			t.Fatalf("action %s MUST NOT inject actor_side: %+v", vc.act, p)
		}
		if opKey, _ := p["operation_key"].(string); !strings.HasPrefix(opKey, "desk-v02rm") || opKey == "SPOOF" {
			t.Fatalf("action %s expected fresh desk-v02rm operation_key, got %q", vc.act, opKey)
		}
		vc.check(t, p)
	}

	badRuntimeCases := []struct {
		act string
		req map[string]any
	}{
		{"configure_proactive_outbound", map[string]any{}},
		{"configure_proactive_outbound", map[string]any{"enabled": "yes"}},
		{"configure_proactive_outbound", map[string]any{"quiet_start_hm": "25:00"}},
		{"configure_proactive_outbound", map[string]any{"quiet_end_hm": "7:30"}},
		{"configure_proactive_outbound", map[string]any{"daily_cap": 0}},
		{"configure_proactive_outbound", map[string]any{"daily_cap": 7}},
		{"configure_proactive_outbound", map[string]any{"min_cooldown_minutes": 15}},
		{"configure_proactive_outbound", map[string]any{"min_cooldown_minutes": 1500}},
		{"acknowledge_or_cancel_proactive_message", map[string]any{"decision": "acknowledge"}},
		{"acknowledge_or_cancel_proactive_message", map[string]any{"message_id": "../bad", "decision": "acknowledge"}},
		{"acknowledge_or_cancel_proactive_message", map[string]any{"message_id": "m1", "decision": "delete_all"}},
		{"prepare_dignified_retirement", map[string]any{"reason_cn": 999}},
		{"confirm_dignified_retirement", map[string]any{}},
		{"confirm_dignified_retirement", map[string]any{"confirmation_phrase": "   "}},
		{"revoke_representation_lease", map[string]any{}},
		{"revoke_representation_lease", map[string]any{"scope": "../etc"}},
		{"revoke_representation_lease", map[string]any{"scope": "skill_book", "lease_id": "../bad"}},
	}
	for i, bc := range badRuntimeCases {
		_, c, d := buildV02RuntimeClosurePayload(bc.act, bc.req)
		if c != http.StatusBadRequest || d == nil || d["ok"] != false {
			t.Fatalf("badRuntimeCases[%d] (%s %+v) expected 400 ok:false, got %d %+v", i, bc.act, bc.req, c, d)
		}
	}
}

func TestV02FinalClosureGatewayHTTPSubjectBlocksScrubAndCSRF(t *testing.T) {
	type capturedPost struct {
		path    string
		payload map[string]any
		csrf    string
		origin  string
	}
	var (
		mu              sync.Mutex
		posts           []capturedPost
		sawSecretHeader bool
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"final-closure-upstream-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			posts = append(posts, capturedPost{
				path:    r.URL.Path,
				payload: body,
				csrf:    r.Header.Get("X-CSRF-Token"),
				origin:  r.Header.Get("Origin"),
			})
			mu.Unlock()
			// Simulate upstream business error pass-through for specific test markers
			if body["confirmation_phrase"] == "WRONG_PHRASE_TEST" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"reason_code":"CONFIRMATION_PHRASE_MISMATCH","reason":"CONFIRMATION_PHRASE_MISMATCH"}`))
				return
			}
			if body["confirmation_phrase"] == "NOT_PREPARED_TEST" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"ok":false,"reason_code":"RETIREMENT_NOT_PREPARED","reason":"RETIREMENT_NOT_PREPARED"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied_action":"` + fmt.Sprint(body["action"]) + `"}}`))
			return
		}

		switch r.URL.Path {
		case "/api/phone/v02/crossmodal":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"audio_note_count": 2,
					"local_path": "/secret/audio/raw.wav",
					"audio_notes": [
						{
							"audio_note_id": "an_shared_01",
							"title_cn": "雨夜屋檐滴水",
							"duration_seconds": 14.5,
							"audio_format": "wav",
							"source_kind": "ambient_memo",
							"transcript_status": "UNAVAILABLE_LOCAL_ASR",
							"transcript_cn": "",
							"ambient_tag_cn": "雨夜",
							"author_side": "partner",
							"shared": true,
							"file_path": "/secret/should_strip.wav"
						},
						{
							"audio_note_id": "an_private_02",
							"title_cn": "LEAK_PRIVATE_AUDIO_NOTE",
							"duration_seconds": 9.0,
							"audio_format": "voice_memo",
							"source_kind": "mic_capture",
							"transcript_status": "USER_SUPPLIED",
							"transcript_cn": "LEAK_PRIVATE_TRANSCRIPT",
							"author_side": "subject",
							"shared": false
						}
					]
				}
			}`))
		case "/api/phone/v02/runtime-migration":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"api_key": "LEAK_API_KEY",
					"private_path": "/secret/db.sqlite",
					"retirement_status": {
						"status": "PENDING_CONFIRMATION",
						"prepared_at": "2026-11-19T20:00:00+08:00",
						"sealed_at": null,
						"farewell_note_cn": "暂告一段落",
						"confirmation_phrase": "确认温和封存归档",
						"archive_manifest": {"memories_count": 12, "keepsakes_count": 5, "skills_count": 3}
					},
					"proactive_outbound": {
						"enabled": false,
						"quiet_start_hm": "22:30",
						"quiet_end_hm": "07:30",
						"daily_cap": 2,
						"min_cooldown_minutes": 180,
						"sent_today_count": 0,
						"last_sent_at": null,
						"pending_queue": [
							{
								"message_id": "pm_01",
								"message_cn": "雨停了，窗台有点微凉",
								"reason_cn": "傍晚转晴",
								"channel_hint": "pocket_phone",
								"status": "QUEUED",
								"created_at": "2026-11-19T18:30:00+08:00"
							}
						]
					},
					"observability_status": {
						"observability_class": "INTENTIONAL_REST_RECOVERY",
						"has_pending_unknown": false,
						"is_intentional_rest": true,
						"is_quiet_unblocked": false,
						"stalled_flag": false
					},
					"budget_quota_status": {
						"present": true,
						"used": 3,
						"daily_cap": 12,
						"remaining": 9,
						"exhausted": false,
						"slot_mode": "four_slot_v03",
						"active_slot": "evening",
						"slot_cap": 3,
						"carry_ratio": 0.5
					},
					"canonical_ledger_status": {"present": true, "journal_events": 8, "decisions": 4, "unresolved_attempts": 0},
					"s07_affect_summary": {"present": true, "entry_count": 3, "active_count": 1},
					"representation_lease_health": {"present": true, "active_count": 1, "expired_count": 0, "revoked_count": 0},
					"budget_survival_status": {"present": true, "tier": "NORMAL", "llm_calls": 0}
				}
			}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1. All 5 subject-only actions MUST be blocked at Go gateway with 403 FORBIDDEN_PARTNER_ACTION.
	subjectOnlyActions := []string{
		"enqueue_proactive_message",
		"record_self_claim",
		"issue_representation_lease",
		"rebuild_projection_from_canonical",
		"observe_external_edit",
	}
	for _, act := range subjectOnlyActions {
		for _, route := range []string{"/api/v07/v02-runtime-migration", "/api/v07/v02-crossmodal"} {
			code, raw, doc := doAuthedDesktopReq(
				t, client, baseURL, sess, d.csrfToken, http.MethodPost, route,
				fmt.Sprintf(`{"action":%q,"scope":"skill_book","message_cn":"test"}`, act),
			)
			if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
				t.Fatalf("subject-only %s on %s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, route, code, raw)
			}
		}
	}

	// 2. Forged CSRF rejected 403 without hitting upstream
	badCode, badRaw, badDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, "forged-csrf", http.MethodPost,
		"/api/v07/v02-runtime-migration", `{"action":"cancel_dignified_retirement"}`,
	)
	if badCode != http.StatusForbidden || badDoc["reason"] != "FORBIDDEN_CSRF" {
		t.Fatalf("forged CSRF expected 403 FORBIDDEN_CSRF, got %d %s", badCode, badRaw)
	}

	mu.Lock()
	if len(posts) != 0 {
		mu.Unlock()
		t.Fatalf("blocked actions must not reach upstream, got %d posts", len(posts))
	}
	mu.Unlock()

	// 3. GET privacy scrub on crossmodal & runtime-migration
	cmCode, cmRaw, cmDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-crossmodal", "")
	if cmCode != http.StatusOK || cmDoc["ok"] != true {
		t.Fatalf("GET /api/v07/v02-crossmodal failed: %d %s", cmCode, cmRaw)
	}
	for _, leaked := range []string{"LEAK_PRIVATE_AUDIO_NOTE", "LEAK_PRIVATE_TRANSCRIPT", "/secret/audio", "/secret/should_strip"} {
		if strings.Contains(cmRaw, leaked) {
			t.Fatalf("GET crossmodal leaked %q: %s", leaked, cmRaw)
		}
	}
	cmData, _ := cmDoc["data"].(map[string]any)
	notes, _ := cmData["audio_notes"].([]any)
	if len(notes) != 1 {
		t.Fatalf("expected 1 visible shared audio note, got %d (%s)", len(notes), cmRaw)
	}
	if cnt, _ := cmData["audio_note_count"].(float64); int(cnt) != 1 {
		t.Fatalf("expected recalculated audio_note_count == 1 (zero side-channel leak), got %v (%s)", cmData["audio_note_count"], cmRaw)
	}

	rmCode, rmRaw, rmDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if rmCode != http.StatusOK || rmDoc["ok"] != true {
		t.Fatalf("GET /api/v07/v02-runtime-migration failed: %d %s", rmCode, rmRaw)
	}
	for _, leaked := range []string{"LEAK_API_KEY", "/secret/db.sqlite"} {
		if strings.Contains(rmRaw, leaked) {
			t.Fatalf("GET runtime-migration leaked %q: %s", leaked, rmRaw)
		}
	}
	rmData, _ := rmDoc["data"].(map[string]any)
	for _, mustKeep := range []string{
		"retirement_status",
		"proactive_outbound",
		"observability_status",
		"budget_quota_status",
		"canonical_ledger_status",
		"s07_affect_summary",
		"representation_lease_health",
		"budget_survival_status",
	} {
		if _, ok := rmData[mustKeep]; !ok {
			t.Fatalf("GET runtime-migration missing expected key %q: %s", mustKeep, rmRaw)
		}
	}

	// 4. All 7 partner POST actions forward cleanly with fresh operation_key, ZERO actor_side, CSRF & zero capability headers
	partnerPosts := []struct {
		route      string
		upPath     string
		opPrefix   string
		wantAction string
		body       string
	}{
		{
			route:      "/api/v07/v02-crossmodal",
			upPath:     "/api/phone/v02/crossmodal",
			opPrefix:   "desk-v02cm",
			wantAction: "ingest_audio_note",
			body:       `{"action":"ingest_audio_note","title_cn":"窗边鸟鸣","duration_seconds":12.5,"audio_format":"wav","source_kind":"ambient_memo","ambient_tag_cn":"清晨","shared":true,"actor_side":"subject","operation_key":"SPOOF"}`,
		},
		{
			route:      "/api/v07/v02-runtime-migration",
			upPath:     "/api/phone/v02/runtime-migration",
			opPrefix:   "desk-v02rm",
			wantAction: "configure_proactive_outbound",
			body:       `{"action":"configure_proactive_outbound","enabled":true,"quiet_start_hm":"22:30","quiet_end_hm":"07:30","daily_cap":2,"min_cooldown_minutes":180,"actor_side":"subject","operation_key":"SPOOF"}`,
		},
		{
			route:      "/api/v07/v02-runtime-migration",
			upPath:     "/api/phone/v02/runtime-migration",
			opPrefix:   "desk-v02rm",
			wantAction: "acknowledge_or_cancel_proactive_message",
			body:       `{"action":"acknowledge_or_cancel_proactive_message","message_id":"pm_01","decision":"acknowledge","actor_side":"subject","operation_key":"SPOOF"}`,
		},
		{
			route:      "/api/v07/v02-runtime-migration",
			upPath:     "/api/phone/v02/runtime-migration",
			opPrefix:   "desk-v02rm",
			wantAction: "prepare_dignified_retirement",
			body:       `{"action":"prepare_dignified_retirement","reason_cn":"暂歇一段时间","farewell_note_cn":"好好珍藏","actor_side":"subject","operation_key":"SPOOF"}`,
		},
		{
			route:      "/api/v07/v02-runtime-migration",
			upPath:     "/api/phone/v02/runtime-migration",
			opPrefix:   "desk-v02rm",
			wantAction: "cancel_dignified_retirement",
			body:       `{"action":"cancel_dignified_retirement","actor_side":"subject","operation_key":"SPOOF"}`,
		},
		{
			route:      "/api/v07/v02-runtime-migration",
			upPath:     "/api/phone/v02/runtime-migration",
			opPrefix:   "desk-v02rm",
			wantAction: "confirm_dignified_retirement",
			body:       `{"action":"confirm_dignified_retirement","confirmation_phrase":"确认温和封存归档","farewell_note_cn":"珍重","actor_side":"subject","operation_key":"SPOOF"}`,
		},
		{
			route:      "/api/v07/v02-runtime-migration",
			upPath:     "/api/phone/v02/runtime-migration",
			opPrefix:   "desk-v02rm",
			wantAction: "revoke_representation_lease",
			body:       `{"action":"revoke_representation_lease","scope":"skill_book","lease_id":"ls_01","reason_cn":"回收租约","actor_side":"subject","operation_key":"SPOOF"}`,
		},
	}

	for _, pp := range partnerPosts {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, pp.route, pp.body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("POST %s (%s) expected 200 ok:true, got %d %s", pp.route, pp.wantAction, code, raw)
		}
	}

	// Upstream 400 / 409 business errors pass through intact
	c400, r400, d400 := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-runtime-migration", `{"action":"confirm_dignified_retirement","confirmation_phrase":"WRONG_PHRASE_TEST"}`,
	)
	if c400 != http.StatusBadRequest || d400["reason_code"] != "CONFIRMATION_PHRASE_MISMATCH" {
		t.Fatalf("expected 400 CONFIRMATION_PHRASE_MISMATCH pass-through, got %d %s", c400, r400)
	}
	c409, r409, d409 := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-runtime-migration", `{"action":"confirm_dignified_retirement","confirmation_phrase":"NOT_PREPARED_TEST"}`,
	)
	if c409 != http.StatusConflict || d409["reason_code"] != "RETIREMENT_NOT_PREPARED" {
		t.Fatalf("expected 409 RETIREMENT_NOT_PREPARED pass-through, got %d %s", c409, r409)
	}

	mu.Lock()
	defer mu.Unlock()
	if sawSecretHeader {
		t.Fatalf("partner gateway forwarded forbidden subject capability header")
	}
	if len(posts) != len(partnerPosts)+2 {
		t.Fatalf("expected %d upstream posts, got %d", len(partnerPosts)+2, len(posts))
	}
	for i, pp := range partnerPosts {
		got := posts[i]
		if got.path != pp.upPath {
			t.Fatalf("post[%d] path=%q want %q", i, got.path, pp.upPath)
		}
		if got.csrf != "final-closure-upstream-csrf" || strings.TrimSpace(got.origin) == "" {
			t.Fatalf("post[%d] missing upstream CSRF/Origin: csrf=%q origin=%q", i, got.csrf, got.origin)
		}
		if got.payload["action"] != pp.wantAction {
			t.Fatalf("post[%d] action=%v want %s", i, got.payload["action"], pp.wantAction)
		}
		if _, hasActor := got.payload["actor_side"]; hasActor {
			t.Fatalf("post[%d] MUST NOT contain actor_side: %+v", i, got.payload)
		}
		opKey, _ := got.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, pp.opPrefix) || opKey == "SPOOF" {
			t.Fatalf("post[%d] expected fresh %s operation_key, got %q", i, pp.opPrefix, opKey)
		}
	}
}

func TestV02FinalClosureWebAssetsUIHooksAndHygiene(t *testing.T) {
	_, baseURL, sess, client := startAuthedTestDesktop(t, 0)
	req, err := http.NewRequest(http.MethodGet, baseURL+"/js/v02-waveb-panels.js", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.AddCookie(sess)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /js/v02-waveb-panels.js: %v", err)
	}
	jsBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /js/v02-waveb-panels.js status=%d", resp.StatusCode)
	}
	jsText := string(jsBody)

	requiredMarkers := []string{
		"声音便笺留痕",
		"ingest_audio_note",
		"crypto.subtle.digest",
		`accept="audio/*"`,
		"未开启本地转写",
		"运行状态与四段预算一眼看",
		"风平浪静",
		"正在休息恢复",
		"有事待核对",
		"运行卡顿需关注",
		"四段节律预算余量",
		"轻度节流小步",
		"revoke_representation_lease",
		"主动联络节制开关",
		"configure_proactive_outbound",
		"acknowledge_or_cancel_proactive_message",
		"收到了",
		"先取消",
		"长期停用与体面归档",
		"体面告别与只读封存",
		"活跃运行中",
		"待二次确认",
		"已温和封存",
		"准备封存清单",
		"确认只读封存",
		"取消封存",
		"prepare_dignified_retirement",
		"confirm_dignified_retirement",
		"cancel_dignified_retirement",
	}
	for _, m := range requiredMarkers {
		if !strings.Contains(jsText, m) {
			t.Fatalf("served /js/v02-waveb-panels.js missing required UI hook %q", m)
		}
	}

	// Node syntax check
	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Fatalf("node executable not found")
	}
	if out, err := exec.Command(nodeBin, "--check", filepath.Join("web", "js", "v02-waveb-panels.js")).CombinedOutput(); err != nil {
		t.Fatalf("node --check v02-waveb-panels.js failed: %v\n%s", err, string(out))
	}

	// Verify web/index.html exact hardcoded pronoun count == 7, pure LF, no BOM
	htmlBytes, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	if bytes.Contains(htmlBytes, []byte("\r\n")) {
		t.Fatalf("web/index.html must use pure LF")
	}
	if bytes.HasPrefix(htmlBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("web/index.html must not have UTF-8 BOM")
	}
	if sheCount := strings.Count(string(htmlBytes), "\u5979"); sheCount != 7 {
		t.Fatalf("web/index.html hardcoded pronoun count = %d, want exact 7", sheCount)
	}

	// Verify pure LF, UTF-8 no BOM, neutral pronoun, zero unicode.So / emojis across our 3 owned files
	for _, fp := range []string{
		"v02_deep.go",
		filepath.Join("web", "js", "v02-waveb-panels.js"),
		"v02_final_closure_test.go",
	} {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF", fp)
		}
		if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("%s must not have UTF-8 BOM", fp)
		}
		txt := string(b)
		for _, banned := range []string{"\u5979", "\u5343\u4ee3"} {
			if strings.Contains(txt, banned) {
				t.Fatalf("%s must remain pronoun-neutral, found %q", fp, banned)
			}
		}
		for _, r := range txt {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis/unicode.So, found U+%04X", fp, r)
			}
		}
	}
}

func TestV02FinalClosureRealGoToPythonCrossStack(t *testing.T) {
	pyBin, repoDir := findLivePythonAndRepo(t)
	dayRoot := filepath.Join(t.TempDir(), "day_root_closure")
	const (
		pyCSRF = "final-closure-py-csrf"
		pyCap  = "final-closure-subject-cap-20261119"
	)

	pyPort := startRealPythonPhoneServer(t, pyBin, repoDir, dayRoot, pyCSRF, pyCap)
	d, baseURL, sess, client := startAuthedTestDesktop(t, pyPort)

	// Probe whether parallel backend-a final closure fields have landed yet.
	probeCode, probeRaw, probeDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if probeCode != http.StatusOK || probeDoc["ok"] != true {
		t.Fatalf("live GET /api/v07/v02-runtime-migration failed: %d %s", probeCode, probeRaw)
	}
	probeData, _ := probeDoc["data"].(map[string]any)
	_, hasRetirement := probeData["retirement_status"]
	_, hasProactive := probeData["proactive_outbound"]
	_, hasObservability := probeData["observability_status"]

	// Always verify representation_lease_health + revoke_representation_lease (already live on backend)
	t.Run("RepresentationLeaseRevoke", func(t *testing.T) {
		issCode, issRaw, _ := doRealPythonSubjectPost(
			t, pyPort, pyCSRF, pyCap,
			"/api/phone/v02/runtime-migration",
			`{"action":"issue_representation_lease","scope":"skill_book","ttl_minutes":60,"reason_cn":"crossstack test","operation_key":"seed-lease-01"}`,
		)
		if issCode != http.StatusOK {
			t.Fatalf("subject issue_representation_lease failed: %d %s", issCode, issRaw)
		}
		// Partner trying subject-only issue_representation_lease must get 403 from Go gateway
		blkCode, blkRaw, blkDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"issue_representation_lease","scope":"skill_book"}`,
		)
		if blkCode != http.StatusForbidden || blkDoc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("partner issue_representation_lease expected 403, got %d %s", blkCode, blkRaw)
		}
		// Partner revoking lease via Go gateway succeeds
		revCode, revRaw, revDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"revoke_representation_lease","scope":"skill_book","reason_cn":"伴侣回收测试"}`,
		)
		if revCode != http.StatusOK || revDoc["ok"] != true {
			t.Fatalf("partner revoke_representation_lease failed: %d %s", revCode, revRaw)
		}
	})

	// F-025 Audio Notes cross-stack
	t.Run("F025AudioNotes", func(t *testing.T) {
		cmProbeCode, cmProbeRaw, cmProbeDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-crossmodal", "")
		if cmProbeCode != http.StatusOK || cmProbeDoc["ok"] != true {
			t.Fatalf("live GET /api/v07/v02-crossmodal failed: %d %s", cmProbeCode, cmProbeRaw)
		}
		cmProbeData, _ := cmProbeDoc["data"].(map[string]any)
		if _, hasAudio := cmProbeData["audio_notes"]; !hasAudio {
			t.Skip("backend-a F-025 audio_notes not yet landed in D:\\nyairo-rc1-body-backend")
		}

		// Subject seeds a private unshared audio note directly
		privCode, privRaw, _ := doRealPythonSubjectPost(
			t, pyPort, pyCSRF, pyCap,
			"/api/phone/v02/crossmodal",
			`{"action":"ingest_audio_note","title_cn":"私密自言自语","duration_seconds":8.0,"audio_format":"voice_memo","source_kind":"mic_capture","transcript_cn":"PRIVATE_AUDIO_SECRET_NEVER_LEAK","shared":false,"operation_key":"seed-priv-audio-01"}`,
		)
		if privCode != http.StatusOK {
			t.Fatalf("seed subject private audio note failed: %d %s", privCode, privRaw)
		}

		// Partner posts an audio note WITHOUT transcript -> UNAVAILABLE_LOCAL_ASR
		p1Code, p1Raw, p1Doc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-crossmodal",
			`{"action":"ingest_audio_note","title_cn":"窗外雨滴","duration_seconds":15.5,"audio_format":"wav","source_kind":"ambient_memo","ambient_tag_cn":"夜雨","shared":true}`,
		)
		if p1Code != http.StatusOK || p1Doc["ok"] != true {
			t.Fatalf("partner ingest_audio_note (no transcript) failed: %d %s", p1Code, p1Raw)
		}

		// Partner posts an audio note WITH user-supplied transcript -> USER_SUPPLIED
		p2Code, p2Raw, p2Doc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-crossmodal",
			`{"action":"ingest_audio_note","title_cn":"煮茶水开声","duration_seconds":22.0,"audio_format":"m4a","source_kind":"local_file","transcript_cn":"陶壶水开了，准备温杯","shared":true}`,
		)
		if p2Code != http.StatusOK || p2Doc["ok"] != true {
			t.Fatalf("partner ingest_audio_note (with transcript) failed: %d %s", p2Code, p2Raw)
		}

		// Partner GET verifies shared notes visible, honest transcript_status, and private note scrubbed
		gCode, gRaw, gDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-crossmodal", "")
		if gCode != http.StatusOK || gDoc["ok"] != true {
			t.Fatalf("GET /api/v07/v02-crossmodal failed: %d %s", gCode, gRaw)
		}
		if strings.Contains(gRaw, "PRIVATE_AUDIO_SECRET_NEVER_LEAK") || strings.Contains(gRaw, "私密自言自语") {
			t.Fatalf("partner GET /api/v07/v02-crossmodal leaked subject shared:false audio note: %s", gRaw)
		}
		if !strings.Contains(gRaw, "窗外雨滴") || !strings.Contains(gRaw, "UNAVAILABLE_LOCAL_ASR") || !strings.Contains(gRaw, "USER_SUPPLIED") {
			t.Fatalf("partner GET /api/v07/v02-crossmodal missing expected audio notes/transcript_status: %s", gRaw)
		}
	})

	if !hasRetirement || !hasProactive || !hasObservability {
		t.Skip("backend-a F-113/F-148/F-168/F-171 fields not yet landed in D:\\nyairo-rc1-body-backend")
	}

	// F-168 / F-171 4-slot quota & observability
	t.Run("F168F171ObservabilityAndQuota", func(t *testing.T) {
		obsMap, _ := probeData["observability_status"].(map[string]any)
		if obsMap == nil || strings.TrimSpace(fmt.Sprint(obsMap["observability_class"])) == "" {
			t.Fatalf("missing observability_status.observability_class: %s", probeRaw)
		}
		qMap, _ := probeData["budget_quota_status"].(map[string]any)
		if qMap == nil || strings.TrimSpace(fmt.Sprint(qMap["slot_mode"])) == "" {
			t.Fatalf("missing budget_quota_status.slot_mode: %s", probeRaw)
		}
	})

	// F-113 Opt-In Proactive Outbound Gate
	t.Run("F113ProactiveOutboundGate", func(t *testing.T) {
		// Pick a quiet window guaranteed NOT to contain current East-8 local time.
		east8 := time.FixedZone("CST", 8*3600)
		nowE8 := time.Now().In(east8)
		qStart := nowE8.Add(2 * time.Hour).Format("15:04")
		qEnd := nowE8.Add(3 * time.Hour).Format("15:04")

		cfgBody := fmt.Sprintf(
			`{"action":"configure_proactive_outbound","enabled":true,"quiet_start_hm":%q,"quiet_end_hm":%q,"daily_cap":3,"min_cooldown_minutes":30}`,
			qStart, qEnd,
		)
		cfgCode, cfgRaw, cfgDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v02-runtime-migration", cfgBody)
		if cfgCode != http.StatusOK || cfgDoc["ok"] != true {
			t.Fatalf("configure_proactive_outbound failed: %d %s", cfgCode, cfgRaw)
		}

		// Subject enqueues a proactive message on real Python
		enqCode, enqRaw, _ := doRealPythonSubjectPost(
			t, pyPort, pyCSRF, pyCap,
			"/api/phone/v02/runtime-migration",
			`{"action":"enqueue_proactive_message","message_cn":"傍晚起风了，记得顺手关窗","reason_cn":"天气转凉","channel_hint":"pocket_phone","operation_key":"seed-pro-msg-01"}`,
		)
		if enqCode != http.StatusOK {
			t.Fatalf("subject enqueue_proactive_message failed: %d %s", enqCode, enqRaw)
		}

		// Partner reads queue & acknowledges
		_, gRaw, gDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
		gData, _ := gDoc["data"].(map[string]any)
		proMap, _ := gData["proactive_outbound"].(map[string]any)
		queue, _ := proMap["pending_queue"].([]any)
		if len(queue) == 0 {
			t.Fatalf("expected queued proactive message in GET runtime-migration: %s", gRaw)
		}
		firstMsg, _ := queue[0].(map[string]any)
		msgID, _ := firstMsg["message_id"].(string)
		if msgID == "" {
			t.Fatalf("queued proactive message missing message_id: %s", gRaw)
		}

		ackCode, ackRaw, ackDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			fmt.Sprintf(`{"action":"acknowledge_or_cancel_proactive_message","message_id":%q,"decision":"acknowledge"}`, msgID),
		)
		if ackCode != http.StatusOK || ackDoc["ok"] != true {
			t.Fatalf("acknowledge_or_cancel_proactive_message failed: %d %s", ackCode, ackRaw)
		}
	})

	// F-148 Two-Step Dignified Retirement
	t.Run("F148TwoStepDignifiedRetirement", func(t *testing.T) {
		// Confirm before prepare -> 409 RETIREMENT_NOT_PREPARED
		c0, r0, d0 := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"confirm_dignified_retirement","confirmation_phrase":"确认温和封存归档"}`,
		)
		if c0 != http.StatusConflict || d0["reason_code"] != "RETIREMENT_NOT_PREPARED" {
			t.Fatalf("confirm before prepare expected 409 RETIREMENT_NOT_PREPARED, got %d %s", c0, r0)
		}

		// Step 1: Prepare
		p1, r1, d1 := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"prepare_dignified_retirement","reason_cn":"准备归档","farewell_note_cn":"好好珍藏这些记忆"}`,
		)
		if p1 != http.StatusOK || d1["ok"] != true {
			t.Fatalf("prepare_dignified_retirement failed: %d %s", p1, r1)
		}

		// Cancel reverts cleanly to ACTIVE
		cx, rx, dx := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"cancel_dignified_retirement"}`,
		)
		if cx != http.StatusOK || dx["ok"] != true {
			t.Fatalf("cancel_dignified_retirement failed: %d %s", cx, rx)
		}

		// Prepare again & inspect exact confirmation_phrase from GET
		p2, r2, d2 := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"prepare_dignified_retirement","reason_cn":"正式只读封存","farewell_note_cn":"谢谢陪伴"}`,
		)
		if p2 != http.StatusOK || d2["ok"] != true {
			t.Fatalf("second prepare_dignified_retirement failed: %d %s", p2, r2)
		}
		_, rgRaw, rgDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
		rgData, _ := rgDoc["data"].(map[string]any)
		retMap, _ := rgData["retirement_status"].(map[string]any)
		phrase, _ := retMap["confirmation_phrase"].(string)
		if retMap["status"] != "PENDING_CONFIRMATION" || strings.TrimSpace(phrase) == "" {
			t.Fatalf("expected PENDING_CONFIRMATION with confirmation_phrase: %s", rgRaw)
		}

		// Wrong phrase -> 400 CONFIRMATION_PHRASE_MISMATCH
		badP, badPRaw, badPDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"confirm_dignified_retirement","confirmation_phrase":"错误的确认口令"}`,
		)
		if badP != http.StatusBadRequest || badPDoc["reason_code"] != "CONFIRMATION_PHRASE_MISMATCH" {
			t.Fatalf("wrong phrase expected 400 CONFIRMATION_PHRASE_MISMATCH, got %d %s", badP, badPRaw)
		}

		// Exact phrase -> RETIRED_ARCHIVE_SEALED
		okC, okCRaw, okCDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			fmt.Sprintf(`{"action":"confirm_dignified_retirement","confirmation_phrase":%q,"farewell_note_cn":"愿记忆静静留存"}`, phrase),
		)
		if okC != http.StatusOK || okCDoc["ok"] != true {
			t.Fatalf("confirm_dignified_retirement failed: %d %s", okC, okCRaw)
		}

		// Cancel after sealed -> 409 ALREADY_SEALED
		sealC, sealRaw, sealDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken, http.MethodPost,
			"/api/v07/v02-runtime-migration",
			`{"action":"cancel_dignified_retirement"}`,
		)
		if sealC != http.StatusConflict || sealDoc["reason_code"] != "ALREADY_SEALED" {
			t.Fatalf("cancel after seal expected 409 ALREADY_SEALED, got %d %s", sealC, sealRaw)
		}
	})
}
