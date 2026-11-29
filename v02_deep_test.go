package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestV02DeepOfflineAndUpstream404GracefulDegradation(t *testing.T) {
	// 找一个已关闭的空闲本地端口模拟上游完全离线
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)

	routes := []struct {
		path      string
		validPost string
	}{
		{"/api/v07/v02-agency-depth", `{"action":"offer_low_cost_option","domain":"茶饮","option_title":"焙茶"}`},
		{"/api/v07/v02-crossmodal", `{"action":"clear_color_trial_pad"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"set_budget_mode","mode":"NORMAL"}`},
	}

	for _, rt := range routes {
		codeG, rawG, docG := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, rt.path, "")
		if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true {
			t.Fatalf("offline GET %s expected 200 ok:false unavailable:true, got %d %s", rt.path, codeG, rawG)
		}
		if rsn, _ := docG["reason"].(string); strings.TrimSpace(rsn) == "" {
			t.Fatalf("offline GET %s expected non-empty Chinese reason, got %s", rt.path, rawG)
		}

		codeP, rawP, docP := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodPost, rt.path, rt.validPost)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true {
			t.Fatalf("offline POST %s expected 200 ok:false unavailable:true, got %d %s", rt.path, codeP, rawP)
		}

		codePut, _, _ := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodPut, rt.path, "")
		if codePut != http.StatusMethodNotAllowed {
			t.Fatalf("PUT %s expected 405, got %d", rt.path, codePut)
		}
	}

	// 上游在线但返回 404 时同样优雅降级为 200 unavailable:true
	mock404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v02-404-csrf"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"error":"NOT_FOUND"}`))
	}))
	defer mock404.Close()
	_, pStr, _ := net.SplitHostPort(mock404.Listener.Addr().String())
	port404, _ := strconv.Atoi(pStr)

	d404, base404, sess404, client404 := startAuthedTestDesktop(t, port404)
	for _, rt := range routes {
		codeG, rawG, docG := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodGet, rt.path, "")
		if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true {
			t.Fatalf("404 GET %s expected 200 unavailable:true, got %d %s", rt.path, codeG, rawG)
		}
		codeP, rawP, docP := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodPost, rt.path, rt.validPost)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true {
			t.Fatalf("404 POST %s expected 200 unavailable:true, got %d %s", rt.path, codeP, rawP)
		}
	}
}

func TestV02DeepMalformedJSONMissingFields400AndForbidden403(t *testing.T) {
	var mu sync.Mutex
	upstreamPostCount := 0

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v02-guard-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			mu.Lock()
			upstreamPostCount++
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()
	_, pStr, _ := net.SplitHostPort(mockDay.Listener.Addr().String())
	port, _ := strconv.Atoi(pStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, port)

	allRoutes := []string{
		"/api/v07/v02-agency-depth",
		"/api/v07/v02-crossmodal",
		"/api/v07/v02-runtime-migration",
	}

	// 1) 畸形 JSON、空包、null、数组、尾随垃圾与缺失 action 一律 400
	for _, rt := range allRoutes {
		for _, bad := range []string{"", "null", "[1,2]", "{bad", `{"a":1}{"b":2}`, `{}`, `{"action":""}`, `{"action":123}`} {
			code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, rt, bad)
			if code != http.StatusBadRequest || doc["ok"] != false {
				t.Fatalf("%s with %q expected 400 ok:false, got %d %s", rt, bad, code, raw)
			}
		}
	}

	// 2) 伴侣白名单以外的动作一律 403 FORBIDDEN_PARTNER_ACTION
	forbiddenCases := []struct {
		route string
		body  string
	}{
		{"/api/v07/v02-agency-depth", `{"action":"record_regret_reflection","text":"secret"}`},
		{"/api/v07/v02-agency-depth", `{"action":"force_preference_override"}`},
		{"/api/v07/v02-crossmodal", `{"action":"save_private_subject_palette","title":"x"}`},
		{"/api/v07/v02-crossmodal", `{"action":"delete_raw_album_file"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"backfill_fake_diary"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"dump_private_memory_db"}`},
	}
	for _, fc := range forbiddenCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, fc.route, fc.body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("%s with %s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", fc.route, fc.body, code, raw)
		}
	}

	// 3) 缺必填项或越界参数一律 400
	badFieldCases := []struct {
		route string
		body  string
	}{
		{"/api/v07/v02-agency-depth", `{"action":"offer_low_cost_option","domain":"茶饮"}`},
		{"/api/v07/v02-agency-depth", `{"action":"offer_low_cost_option","option_title":"焙茶"}`},
		{"/api/v07/v02-agency-depth", `{"action":"propose_shared_gentle_rule","title":"早点睡"}`},
		{"/api/v07/v02-agency-depth", `{"action":"share_incubation_clue","topic":"只有话题缺线索"}`},
		{"/api/v07/v02-agency-depth", `{"action":"withdraw_partner_option","option_id":"   "}`},
		{"/api/v07/v02-crossmodal", `{"action":"analyze_image_palette","title":"缺图片源"}`},
		{"/api/v07/v02-crossmodal", `{"action":"analyze_image_palette","image_base64":"aGVsbG8="}`},
		{"/api/v07/v02-crossmodal", `{"action":"try_color_swatches","swatches":[]}`},
		{"/api/v07/v02-crossmodal", `{"action":"try_color_swatches","swatches":["#112233","#223344","#334455","#445566"]}`},
		{"/api/v07/v02-crossmodal", `{"action":"try_color_swatches","swatches":[{"hex":"#12345G"}]}`},
		{"/api/v07/v02-crossmodal", `{"action":"try_color_swatches","swatches":["#FFF"]}`},
		{"/api/v07/v02-crossmodal", `{"action":"mark_reading_uncertain","book_title":"海风集","passage_hint":"第二段","page":0}`},
		{"/api/v07/v02-crossmodal", `{"action":"mark_reading_uncertain","book_title":"海风集","passage_hint":"第二段","page":-5}`},
		{"/api/v07/v02-crossmodal", `{"action":"mark_reading_uncertain","book_title":"海风集","passage_hint":"第二段","page":1.5}`},
		{"/api/v07/v02-crossmodal", `{"action":"mark_reading_uncertain","book_title":"海风集","passage_hint":"第二段","page":1e30}`},
		{"/api/v07/v02-runtime-migration", `{"action":"set_budget_mode","mode":"TURBO_BURN"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"set_budget_mode","mode":"LOW_BUDGET_CONSERVATION","budget_scale_pct":0}`},
		{"/api/v07/v02-runtime-migration", `{"action":"set_budget_mode","mode":"LOW_BUDGET_CONSERVATION","budget_scale_pct":101}`},
		{"/api/v07/v02-runtime-migration", `{"action":"set_budget_mode","mode":"LOW_BUDGET_CONSERVATION","budget_scale_pct":1e30}`},
		{"/api/v07/v02-runtime-migration", `{"action":"record_carrier_check","model_id":""}`},
		{"/api/v07/v02-runtime-migration", `{"action":"record_carrier_check","model_id":"gpt-4.1","preview_available":"yes"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"pack_selective_suitcase","profile_mode":"steal_private_diary"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"pack_selective_suitcase","profile_mode":"records_only","keep_skill_ids":123}`},
		{"/api/v07/v02-runtime-migration", `{"action":"coalesce_probe","family":"weather"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"coalesce_probe","family":"weather","summary_cn":"微雨","is_control":"true"}`},
	}
	for _, bc := range badFieldCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, bc.route, bc.body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("%s with %s expected 400 ok:false, got %d %s", bc.route, bc.body, code, raw)
		}
	}

	mu.Lock()
	gotUpstream := upstreamPostCount
	mu.Unlock()
	if gotUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls on 400/403 rejections, got %d", gotUpstream)
	}
}

func TestV02DeepPositiveProxyForeignFieldStripAndZeroCapHeaders(t *testing.T) {
	type capturedCall struct {
		path    string
		payload map[string]any
	}
	var (
		mu              sync.Mutex
		calls           []capturedCall
		sawSecretHeader bool
		sawMissingCSRF  bool
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, hk := range []string{"X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if r.Header.Get(hk) != "" {
				mu.Lock()
				sawSecretHeader = true
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v02-pos-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") != "v02-pos-csrf" || r.Header.Get("Origin") == "" {
				mu.Lock()
				sawMissingCSRF = true
				mu.Unlock()
			}
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{path: r.URL.Path, payload: m})
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied_action":"` + m["action"].(string) + `"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()
	_, pStr, _ := net.SplitHostPort(mockDay.Listener.Addr().String())
	port, _ := strconv.Atoi(pStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, port)

	testPosts := []struct {
		route      string
		wantUpPath string
		wantPrefix string
		body       string
	}{
		// agency-depth 4 actions
		{
			"/api/v07/v02-agency-depth", "/api/phone/v02/agency-depth", "desk-v02ad-",
			`{"action":"offer_low_cost_option","domain":"茶饮","option_title":"玄米焙茶","note":"   ","actor":"subject","private_override":true,"operation_key":"forged_key"}`,
		},
		{
			"/api/v07/v02-agency-depth", "/api/phone/v02/agency-depth", "desk-v02ad-",
			`{"action":"propose_shared_gentle_rule","title":"十一点半调暗灯光","trigger_window":"23:30-01:00","reason_cn":"护眼放松","foreign_field":"drop_me"}`,
		},
		{
			"/api/v07/v02-agency-depth", "/api/phone/v02/agency-depth", "desk-v02ad-",
			`{"action":"share_incubation_clue","clue_text":"阴天散射光读纸质书更柔和","topic":"雨天阅读","question_id":"","evil_flag":1}`,
		},
		{
			"/api/v07/v02-agency-depth", "/api/phone/v02/agency-depth", "desk-v02ad-",
			`{"action":"withdraw_partner_option","option_id":"opt_01","extra_secret":"drop"}`,
		},
		// crossmodal 4 actions
		{
			"/api/v07/v02-crossmodal", "/api/phone/v02/crossmodal", "desk-v02cm-",
			`{"action":"analyze_image_palette","title":"海岸暖霞","image_base64":"data:image/png;base64,iVBORw0KGgo=","share_with_room":false,"subject_only":true}`,
		},
		{
			"/api/v07/v02-crossmodal", "/api/phone/v02/crossmodal", "desk-v02cm-",
			`{"action":"try_color_swatches","swatches":[{"hex":"#e07a5f","label":"暖霞","evil":"x"},{"hex":"#3d5a80","label":""}],"note_cn":"配窗帘","actor":"owner"}`,
		},
		{
			"/api/v07/v02-crossmodal", "/api/phone/v02/crossmodal", "desk-v02cm-",
			`{"action":"clear_color_trial_pad","foreign":"ignored"}`,
		},
		{
			"/api/v07/v02-crossmodal", "/api/phone/v02/crossmodal", "desk-v02cm-",
			`{"action":"mark_reading_uncertain","book_title":"木构与海风","page":18,"passage_hint":"出挑檐口比例推演","mark_id":"","state":"uncertain","bypass":true}`,
		},
		// runtime-migration 4 actions
		{
			"/api/v07/v02-runtime-migration", "/api/phone/v02/runtime-migration", "desk-v02rm-",
			`{"action":"set_budget_mode","mode":"LOW_BUDGET_CONSERVATION","budget_scale_pct":10,"reason_cn":"省电保活","raw_override":"x"}`,
		},
		{
			"/api/v07/v02-runtime-migration", "/api/phone/v02/runtime-migration", "desk-v02rm-",
			`{"action":"record_carrier_check","model_id":"claude-sonnet-4-5","carrier_name":"本地代理","preview_available":true,"api_key":"DO_NOT_FORWARD"}`,
		},
		{
			"/api/v07/v02-runtime-migration", "/api/phone/v02/runtime-migration", "desk-v02rm-",
			`{"action":"pack_selective_suitcase","profile_mode":"selective_practice","keep_skill_ids":["tea_brewing","sketching"],"leave_behind_note":"旧草稿留原地","include_private_diary":true}`,
		},
		{
			"/api/v07/v02-runtime-migration", "/api/phone/v02/runtime-migration", "desk-v02rm-",
			`{"action":"coalesce_probe","family":"ambient_wind","summary_cn":"晚风轻拂门廊","is_control":false,"secret":"drop"}`,
		},
	}

	for i, tc := range testPosts {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, tc.route, tc.body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("case #%d (%s) expected 200 ok:true, got %d %s", i, tc.route, code, raw)
		}
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	secretHdr := sawSecretHeader
	missingCSRF := sawMissingCSRF
	mu.Unlock()

	if secretHdr {
		t.Fatalf("gateway MUST NOT send any subject capability/actor/auth headers")
	}
	if missingCSRF {
		t.Fatalf("gateway MUST send Partner X-CSRF-Token and Origin headers")
	}
	if len(gotCalls) != len(testPosts) {
		t.Fatalf("expected %d upstream calls, got %d", len(testPosts), len(gotCalls))
	}

	for i, c := range gotCalls {
		if c.path != testPosts[i].wantUpPath {
			t.Fatalf("call #%d path = %q, want %q", i, c.path, testPosts[i].wantUpPath)
		}
		opKey, _ := c.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, testPosts[i].wantPrefix) || opKey == "forged_key" {
			t.Fatalf("call #%d unexpected operation_key %q (want prefix %q)", i, opKey, testPosts[i].wantPrefix)
		}
		for _, banned := range []string{"actor", "private_override", "foreign_field", "evil_flag", "extra_secret", "subject_only", "foreign", "bypass", "raw_override", "api_key", "include_private_diary", "secret"} {
			if _, leaked := c.payload[banned]; leaked {
				t.Fatalf("call #%d leaked foreign field %q: %+v", i, banned, c.payload)
			}
		}
	}

	// 核验空可选键被剥离 & analyze_image_palette 强制 share_with_room=true 并剥离 data URL 头
	if _, hasEmptyNote := gotCalls[0].payload["note"]; hasEmptyNote {
		t.Fatalf("expected whitespace-only optional note omitted, got %+v", gotCalls[0].payload)
	}
	if _, hasEmptyQID := gotCalls[2].payload["question_id"]; hasEmptyQID {
		t.Fatalf("expected empty optional question_id omitted, got %+v", gotCalls[2].payload)
	}
	if gotCalls[4].payload["share_with_room"] != true || gotCalls[4].payload["image_base64"] != "iVBORw0KGgo=" {
		t.Fatalf("expected share_with_room forced true & clean base64, got %+v", gotCalls[4].payload)
	}
	swSlice, _ := gotCalls[5].payload["swatches"].([]any)
	if len(swSlice) != 2 {
		t.Fatalf("expected 2 cleaned swatches, got %+v", gotCalls[5].payload)
	}
	sw0, _ := swSlice[0].(string)
	sw1, _ := swSlice[1].(string)
	if sw0 != "#E07A5F" || sw1 != "#3D5A80" {
		t.Fatalf("unexpected cleaned hex swatches: %q, %q", sw0, sw1)
	}
}

func TestV02DeepPoisonedUpstreamZeroPrivacyLeak(t *testing.T) {
	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/v02/agency-depth":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"preferences": []any{
						map[string]any{"domain": "tea", "title": "玄米焙茶", "shared": true, "saturated": true, "private_note": "LEAK_PREF_PRIV_NOTE"},
						map[string]any{"domain": "secret", "title": "LEAK_UNSHARED_PREF", "shared": false},
					},
					"parked_conflicts": []any{
						map[string]any{"title": "想早睡又想看雨", "shared": true, "diary_ref": "LEAK_CF_DIARY"},
						map[string]any{"title": "LEAK_PRIV_CONFLICT", "private_only": true},
					},
					"open_incubations": []any{
						map[string]any{"question_id": "q_1", "topic": "老木窗的隔音做法", "shared": true, "internal_monologue": "LEAK_INC_MONO"},
						map[string]any{"question_id": "q_priv", "topic": "LEAK_SUBJ_ONLY_INC", "visibility": "subject_only"},
					},
					"second_order_rules": []any{
						map[string]any{"title": "深夜十一点半调暗屏幕", "trigger_window": "23:30-01:00", "shared": true},
					},
					"regret_reflections": []any{
						map[string]any{"id": "reg_01", "text": "LEAK_REGRET_BODY_1", "private_reason": "LEAK_REGRET_REASON"},
					},
					"private_regrets":   "LEAK_PRIVATE_REGRETS_STR",
					"raw_diary":         "LEAK_RAW_DIARY_AD",
					"operation_key":     "LEAK_OP_KEY_AD",
					"capability_token":  "LEAK_CAP_TOK_AD",
					"hidden_regret_count": 7,
				},
			})
		case "/api/phone/v02/crossmodal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"palette_studies": []any{
						map[string]any{
							"study_id":          "pal_pub_1",
							"title":             "海岸暖霞色卡",
							"shared":            true,
							"share_with_room":   true,
							"swatches":          []any{map[string]any{"hex": "#E07A5F", "label": "霞光橙"}, map[string]any{"hex": "#3D5A80", "label": "暮海蓝"}},
							"temperature":       "warm",
							"brightness":        "medium",
							"width":             96,
							"height":            64,
							"album_id":          "LEAK_PRIVATE_ALBUM_ID_01",
							"album_artifact_id": "LEAK_ALBUM_ARTIFACT_ID_02",
							"source_path":       "/root/.nyairo-day/album/LEAK_DISK_PATH.png",
							"image_path":        "/tmp/LEAK_IMG_FILE.png",
							"image_base64":      "LEAK_RAW_IMAGE_BASE64",
							"sha256":            "LEAK_RAW_SHA256",
							"private_thought":   "LEAK_CM_THOUGHT",
						},
						map[string]any{
							"study_id": "pal_priv_2",
							"title":    "LEAK_UNSHARED_PALETTE_TITLE",
							"shared":   false,
							"swatches": []any{map[string]any{"hex": "#111111"}},
						},
						map[string]any{
							"study_id":        "pal_priv_3",
							"title":           "LEAK_ROOM_UNSHARED_PALETTE",
							"share_with_room": false,
						},
					},
					"color_trial_pad": map[string]any{
						"partner_swatches": []any{map[string]any{"hex": "#D98A6C", "label": "试色 1"}},
						"subject_swatches": []any{map[string]any{"hex": "#5B7B8C", "label": "岩青"}},
						"private_note":     "LEAK_PAD_PRIVATE_NOTE",
					},
					"reading_uncertainty_marks": []any{
						map[string]any{"book_title": "海风与木构", "page": 14, "passage_hint": "出挑檐口受风推演", "shared": true},
						map[string]any{"book_title": "LEAK_UNSHARED_BOOK_MARK", "page": 99, "passage_hint": "LEAK_HINT", "shared": false},
					},
				},
			})
		case "/api/phone/v02/runtime-migration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"runtime_mode": map[string]any{
						"mode":             "LOW_BUDGET_CONSERVATION",
						"budget_scale_pct": 10,
						"private_debug":    "LEAK_RM_DEBUG",
					},
					"wake_coalescer": map[string]any{
						"saved_wakes": 5,
					},
					"today_capability_card": map[string]any{
						"headline_cn": "日常对话与看图色板均正常可用",
						"api_key":     "LEAK_CARRIER_API_KEY",
					},
					"migration_suitcase": map[string]any{
						"profile_mode": "selective_practice",
						"private_path": "/root/.nyairo-day/LEAK_SUITCASE_PATH",
						"items": []any{
							map[string]any{"title": "公开共同实践记录", "shared": true},
							map[string]any{"title": "LEAK_UNSHARED_SUITCASE_ITEM", "shared": false},
						},
					},
					"regret_reflections": []any{"LEAK_RM_REGRET"},
				},
			})
		}
	}))
	defer mockPoisoned.Close()
	_, pStr, _ := net.SplitHostPort(mockPoisoned.Listener.Addr().String())
	port, _ := strconv.Atoi(pStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, port)

	// 1) Agency Depth 隐私零泄漏断言
	codeAD, rawAD, docAD := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-agency-depth", "")
	if codeAD != http.StatusOK || docAD["ok"] != true {
		t.Fatalf("GET v02-agency-depth failed: %d %s", codeAD, rawAD)
	}
	if strings.Contains(rawAD, "LEAK_") {
		t.Fatalf("v02-agency-depth leaked poisoned private field: %s", rawAD)
	}
	adData, _ := docAD["data"].(map[string]any)
	rrList, okRR := adData["regret_reflections"].([]any)
	if !okRR || len(rrList) != 0 {
		t.Fatalf("expected regret_reflections strictly emptied to [], got %+v", adData["regret_reflections"])
	}
	for _, mustKeep := range []string{"玄米焙茶", "想早睡又想看雨", "老木窗的隔音做法", "深夜十一点半调暗屏幕"} {
		if !strings.Contains(rawAD, mustKeep) {
			t.Fatalf("v02-agency-depth lost public shared item %q: %s", mustKeep, rawAD)
		}
	}

	// 2) Crossmodal 隐私零泄漏断言（shared==false 条目与 album_id / 磁盘路径全剥离）
	codeCM, rawCM, docCM := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-crossmodal", "")
	if codeCM != http.StatusOK || docCM["ok"] != true {
		t.Fatalf("GET v02-crossmodal failed: %d %s", codeCM, rawCM)
	}
	if strings.Contains(rawCM, "LEAK_") || strings.Contains(rawCM, `"album_id"`) {
		t.Fatalf("v02-crossmodal leaked unshared item, album_id, or file path: %s", rawCM)
	}
	for _, mustKeep := range []string{"海岸暖霞色卡", "#E07A5F", "#D98A6C", "#5B7B8C", "海风与木构"} {
		if !strings.Contains(rawCM, mustKeep) {
			t.Fatalf("v02-crossmodal lost public shared item %q: %s", mustKeep, rawCM)
		}
	}

	// 3) Runtime Migration 隐私零泄漏断言
	codeRM, rawRM, docRM := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if codeRM != http.StatusOK || docRM["ok"] != true {
		t.Fatalf("GET v02-runtime-migration failed: %d %s", codeRM, rawRM)
	}
	if strings.Contains(rawRM, "LEAK_") {
		t.Fatalf("v02-runtime-migration leaked private field: %s", rawRM)
	}
	for _, mustKeep := range []string{"LOW_BUDGET_CONSERVATION", "日常对话与看图色板均正常可用", "公开共同实践记录"} {
		if !strings.Contains(rawRM, mustKeep) {
			t.Fatalf("v02-runtime-migration lost public field %q: %s", mustKeep, rawRM)
		}
	}
}

func TestV02DeepWebHTMLWiringAndKazumiRestraint(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"homeV02DeepStrip",
		"tileV02AgencyDepth",
		"homeV02AgencyDepthDrawer",
		"tileV02Crossmodal",
		"homeV02CrossmodalDrawer",
		"tileV02RuntimeMigration",
		"homeV02RuntimeMigrationDrawer",
		"loadV07V02Deep",
		"/api/v07/v02-agency-depth",
		"/api/v07/v02-crossmodal",
		"/api/v07/v02-runtime-migration",
		"仅作配色灵感·非亲历事件",
		"原图已移除，色板已停用",
		"海岸暖霞样张",
		"夜雨岩青样张",
		"offer_low_cost_option",
		"propose_shared_gentle_rule",
		"share_incubation_clue",
		"analyze_image_palette",
		"try_color_swatches",
		"clear_color_trial_pad",
		"mark_reading_uncertain",
		"set_budget_mode",
		"record_carrier_check",
		"pack_selective_suitcase",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected v0.2 deep marker %q in web/index.html", marker)
		}
	}
}
