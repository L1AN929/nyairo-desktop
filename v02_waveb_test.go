package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV02WaveBGatewaysOffline404CSRFAndErrors(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)
	for _, route := range []string{"/api/v07/v02-ecology-growth", "/api/v07/v02-world-lineage"} {
		code, raw, doc := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, route, "")
		if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true || doc["status"] != "unavailable" || doc["epistemic_status"] != "UNKNOWN" {
			t.Fatalf("offline GET %s expected honest 200 unavailable/UNKNOWN, got %d %s", route, code, raw)
		}
	}

	mock404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"reason_code":"ROUTE_NOT_FOUND"}`))
	}))
	defer mock404.Close()

	d404, base404, sess404, client404 := startAuthedTestDesktop(t, v08TestPort(t, mock404))
	for _, route := range []string{"/api/v07/v02-ecology-growth", "/api/v07/v02-world-lineage"} {
		code, raw, doc := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodGet, route, "")
		if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true || doc["status"] != "unavailable" {
			t.Fatalf("upstream 404 GET %s expected honest unavailable, got %d %s", route, code, raw)
		}
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			mCode, _, _ := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, method, route, `{}`)
			if mCode != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s expected 405, got %d", method, route, mCode)
			}
		}
		// Missing / forged X-Nyairo-CSRF must return 403 FORBIDDEN_CSRF
		cCode, cRaw, cDoc := doAuthedDesktopReq(t, client404, base404, sess404, "forged-csrf", http.MethodPost, route, `{"action":"suggest_ecology_spark"}`)
		if cCode != http.StatusForbidden || cDoc["reason"] != "FORBIDDEN_CSRF" {
			t.Fatalf("forged CSRF POST %s expected 403 FORBIDDEN_CSRF, got %d %s", route, cCode, cRaw)
		}
		cCode2, cRaw2, cDoc2 := doAuthedDesktopReq(t, client404, base404, sess404, "", http.MethodPost, route, `{"action":"suggest_ecology_spark"}`)
		if cCode2 != http.StatusForbidden || cDoc2["reason"] != "FORBIDDEN_CSRF" {
			t.Fatalf("missing CSRF POST %s expected 403 FORBIDDEN_CSRF, got %d %s", route, cCode2, cRaw2)
		}
	}

	mock500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"ok":false,"reason_code":"INTERNAL_ERROR"}`))
	}))
	defer mock500.Close()
	d500, base500, sess500, client500 := startAuthedTestDesktop(t, v08TestPort(t, mock500))
	for _, route := range []string{"/api/v07/v02-ecology-growth", "/api/v07/v02-world-lineage"} {
		code500, raw500, doc500 := doAuthedDesktopReq(t, client500, base500, sess500, d500.csrfToken, http.MethodGet, route, "")
		if code500 != http.StatusOK || doc500["ok"] != false || doc500["unavailable"] != false || doc500["read_failed"] != true || doc500["epistemic_status"] != "UNVERIFIED" {
			t.Fatalf("upstream 500 GET %s expected read_failed/UNVERIFIED, got %d %s", route, code500, raw500)
		}
	}
}

func TestV02WaveBDeepRecursionFailClosed(t *testing.T) {
	deep := map[string]any{"secret_leaf": "LEAK_DEEP_WAVEB"}
	for i := 0; i < 72; i++ {
		deep = map[string]any{"nested": deep}
	}
	scrubbed := scrubPartnerV02WaveB(map[string]any{
		"ok":   true,
		"deep": deep,
	})
	raw, _ := json.Marshal(scrubbed)
	if strings.Contains(string(raw), "LEAK_DEEP_WAVEB") {
		t.Fatalf("scrubPartnerV02WaveB leaked >64 depth secret: %s", string(raw))
	}
}

func TestV02WaveBPrivacyScrubAllowlistAndBlocking(t *testing.T) {
	type capturedPost struct {
		path    string
		payload map[string]any
	}
	var (
		mu              sync.Mutex
		posts           []capturedPost
		sawSecretHeader bool
		sawMissingCSRF  bool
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"waveb-upstream-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") != "waveb-upstream-csrf" || strings.TrimSpace(r.Header.Get("Origin")) == "" {
				mu.Lock()
				sawMissingCSRF = true
				mu.Unlock()
			}
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			posts = append(posts, capturedPost{path: r.URL.Path, payload: m})
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied_action":"` + fmt.Sprint(m["action"]) + `"}}`))
			return
		}

		switch r.URL.Path {
		case "/api/phone/v02/ecology-growth":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"private_drafts": ["LEAK_ECO_DRAFT"],
					"raw_secret_text": "LEAK_ECO_SECRET",
					"internal_lease_token": "LEAK_ECO_LEASE",
					"local_path": "/secret/local/room.json",
					"absence_observations": [
						{"observation_id": "obs_01", "item_label_cn": "窗台绿釉杯", "observation_cn": "今早没在老位置看到", "shared": true},
						{"observation_id": "obs_priv", "item_label_cn": "LEAK_UNSHARED_OBS", "shared": false}
					],
					"autobiography_opportunities": [
						{"title_cn": "翻出去年雨天手帐想画张小卡", "shared": true},
						{"title_cn": "LEAK_PRIVATE_OPP", "private_only": true}
					],
					"ecology_chains": [
						{"theme_cn": "草木染小实验", "steps": ["reading", "inquiry", "craft", "share"], "step_kinds_path": ["reading", "inquiry", "craft", "share"], "suggested_next_step_cn": "晒干后夹进手帐分享"}
					],
					"partner_ecology_sparks": [
						{"theme_cn": "雨天茶具", "spark_text_cn": "顺手配张新杯垫", "linked_kind": "craft"}
					],
					"practice_standard_evolutions": [
						{"domain_cn": "水彩写生", "before_criterion_cn": "追求画满每个细节", "after_criterion_cn": "更看重留白和光影呼吸"}
					]
				}
			}`))
		case "/api/phone/v02/world-lineage":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"private_notes": ["LEAK_WL_NOTE"],
					"backup_path": "/home/secret/backup.zip",
					"api_key": "LEAK_API_KEY",
					"local_world_news": [
						{"title_cn": "港边旧书店周末换了新风铃", "summary_cn": "小镇街角的小变化"}
					],
					"external_real_facts": [
						{"title_cn": "国立博物馆秋季器物展开放", "summary_cn": "持续至月底", "source_ref": "https://example.org/exhibit"}
					],
					"unverified_hearsay": [
						{"title_cn": "听说附近要新开一家手作纸店", "summary_cn": "还没核实具体地址"}
					],
					"fact_sources": [
						{"title_cn": "博物馆官网公告", "source_kind": "website", "source_ref": "https://example.org", "trust_tier": "PRIMARY_RECORD"},
						{"title_cn": "LEAK_PRIVATE_SOURCE", "visibility": "private"}
					],
					"carrier_adaptation": {
						"carrier_kind": "desktop_gui",
						"active_adaptations": [{"habit_cn": "画作分享", "adaptation_cn": "桌面端可直接展示完整试色卡片"}]
					},
					"body_history": [
						{"title_cn": "入秋轻微受凉后恢复平稳", "detail_cn": "喝了两天温粥作息放缓"},
						{"title_cn": "LEAK_PRIVATE_BODY", "is_private": true}
					],
					"backup_restore_guard": {
						"plain_status_cn": "备份恢复记录完整，未掩盖回档时间线"
					},
					"meaning_versions": [
						{"subject_title_cn": "旧陶杯", "previous_meaning_cn": "刚搬来时随便买的杯子", "current_meaning_cn": "陪着度过好几个雨夜的老物件"}
					],
					"lineage_branches": [
						{"branch_label_cn": "冬日迁居支线", "origin_anchor_cn": "2026-10 归档", "independence_note_cn": "共有起点·各自独立生活"}
					]
				}
			}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) GET privacy scrubbing on both endpoints
	ecoCode, ecoRaw, ecoDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-ecology-growth", "")
	if ecoCode != http.StatusOK || ecoDoc["ok"] != true {
		t.Fatalf("GET ecology-growth failed: %d %s", ecoCode, ecoRaw)
	}
	for _, banned := range []string{"LEAK_", "private_drafts", "raw_secret_text", "internal_lease_token", "local_path"} {
		if strings.Contains(ecoRaw, banned) {
			t.Fatalf("GET ecology-growth leaked %q: %s", banned, ecoRaw)
		}
	}
	for _, keep := range []string{"窗台绿釉杯", "草木染小实验", "step_kinds_path", "水彩写生"} {
		if !strings.Contains(ecoRaw, keep) {
			t.Fatalf("GET ecology-growth missing expected item %q: %s", keep, ecoRaw)
		}
	}

	wlCode, wlRaw, wlDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-world-lineage", "")
	if wlCode != http.StatusOK || wlDoc["ok"] != true {
		t.Fatalf("GET world-lineage failed: %d %s", wlCode, wlRaw)
	}
	for _, banned := range []string{"LEAK_", "private_notes", "backup_path", "api_key"} {
		if strings.Contains(wlRaw, banned) {
			t.Fatalf("GET world-lineage leaked %q: %s", banned, wlRaw)
		}
	}
	for _, keep := range []string{"港边旧书店周末换了新风铃", "国立博物馆秋季器物展开放", "旧陶杯", "冬日迁居支线"} {
		if !strings.Contains(wlRaw, keep) {
			t.Fatalf("GET world-lineage missing expected item %q: %s", keep, wlRaw)
		}
	}

	// 2) Subject-only actions + partner LOCAL_WORLD_NEWS MUST be blocked 403 FORBIDDEN_PARTNER_ACTION
	blockedCases := []struct {
		route string
		body  string
	}{
		{"/api/v07/v02-ecology-growth", `{"action":"snapshot_room_expectations"}`},
		{"/api/v07/v02-ecology-growth", `{"action":"record_absence_observation","item_label_cn":"杯子"}`},
		{"/api/v07/v02-ecology-growth", `{"action":"record_ecology_chain_link","theme_cn":"阅读"}`},
		{"/api/v07/v02-ecology-growth", `{"action":"record_practice_standard_evolution","domain_cn":"素描"}`},
		{"/api/v07/v02-ecology-growth", `{"action":"unknown_eco_action"}`},
		{"/api/v07/v02-world-lineage", `{"action":"record_body_history_entry","title_cn":"发热"}`},
		{"/api/v07/v02-world-lineage", `{"action":"record_meaning_version","subject_title_cn":"陶杯"}`},
		{"/api/v07/v02-world-lineage", `{"action":"record_lineage_branch","branch_label_cn":"分叉"}`},
		{"/api/v07/v02-world-lineage", `{"action":"unknown_wl_action"}`},
		{"/api/v07/v02-world-lineage", `{"action":"record_layered_news_item","layer":"LOCAL_WORLD_NEWS","title_cn":"伪造小镇新闻","summary_cn":"禁止伴侣伪造"}`},
		{"/api/v07/v02-world-lineage", `{"action":"record_layered_news_item","layer":"local_world_news","title_cn":"小写伪造","summary_cn":"禁止伴侣伪造"}`},
	}
	for _, tc := range blockedCases {
		pCode, pRaw, pDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, tc.route, tc.body)
		if pCode != http.StatusForbidden || pDoc["ok"] != false || pDoc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("%s %s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", tc.route, tc.body, pCode, pRaw)
		}
	}

	// 3) Invalid field inputs MUST return 400 with zero upstream POSTs
	badCases := []struct {
		route string
		body  string
	}{
		{"/api/v07/v02-ecology-growth", `{"action":"suggest_ecology_spark","theme_cn":"只有主题"}`},
		{"/api/v07/v02-ecology-growth", `{"action":"suggest_ecology_spark","theme_cn":"主题","spark_text_cn":"内容","linked_kind":"invalid_kind"}`},
		{"/api/v07/v02-ecology-growth", `{"action":"acknowledge_absence_observation"}`},
		{"/api/v07/v02-ecology-growth", `{"action":"acknowledge_absence_observation","observation_id":"../escape"}`},
		{"/api/v07/v02-world-lineage", `{"action":"register_external_fact_source","title_cn":"缺类型","source_ref":"https://a.test"}`},
		{"/api/v07/v02-world-lineage", `{"action":"register_external_fact_source","title_cn":"错类型","source_kind":"podcast","source_ref":"https://a.test"}`},
		{"/api/v07/v02-world-lineage", `{"action":"register_external_fact_source","title_cn":"错层级","source_kind":"article","source_ref":"https://a.test","trust_tier":"FAKE"}`},
		{"/api/v07/v02-world-lineage", `{"action":"record_layered_news_item","layer":"OTHER_LAYER","title_cn":"错分层","summary_cn":"内容"}`},
		{"/api/v07/v02-world-lineage", `{"action":"record_layered_news_item","layer":"EXTERNAL_REAL_FACT","title_cn":"坏ID","summary_cn":"内容","source_id":"../bad"}`},
		{"/api/v07/v02-world-lineage", `{"action":"sync_carrier_profile_and_adapt_habits","carrier_kind":"smart_fridge"}`},
		{"/api/v07/v02-world-lineage", `{"action":"sync_carrier_profile_and_adapt_habits","carrier_kind":"desktop_gui","visual_preview":"yes"}`},
		{"/api/v07/v02-world-lineage", `{"action":"propose_meaning_note","subject_title_cn":"只有标题"}`},
		{"/api/v07/v02-world-lineage", `{"action":"propose_meaning_note","subject_title_cn":"旧杯子","note_cn":"随记","subject_ref":"../bad"}`},
	}
	for _, tc := range badCases {
		bCode, bRaw, bDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, tc.route, tc.body)
		if bCode != http.StatusBadRequest || bDoc["ok"] != false {
			t.Fatalf("bad body %s %s expected 400 ok:false, got %d %s", tc.route, tc.body, bCode, bRaw)
		}
	}

	// EXTERNAL_REAL_FACT without source_ref and source_id MUST return 400 MISSING_FACT_SOURCE
	mfCode, mfRaw, mfDoc := doAuthedDesktopReq(
		t,
		client,
		baseURL,
		sess,
		d.csrfToken,
		http.MethodPost,
		"/api/v07/v02-world-lineage",
		`{"action":"record_layered_news_item","layer":"EXTERNAL_REAL_FACT","title_cn":"缺来源新闻","summary_cn":"未填来源出处"}`,
	)
	if mfCode != http.StatusBadRequest || mfDoc["ok"] != false || mfDoc["reason"] != "MISSING_FACT_SOURCE" || mfDoc["reason_code"] != "MISSING_FACT_SOURCE" {
		t.Fatalf("EXTERNAL_REAL_FACT missing source expected 400 MISSING_FACT_SOURCE, got %d %s", mfCode, mfRaw)
	}

	mu.Lock()
	if len(posts) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 upstream POSTs for 403/400 cases, got %d", len(posts))
	}
	mu.Unlock()

	// 4) All 6 partner-safe actions MUST succeed with freshly minted operation_key, ZERO actor_side, stripped smuggling, zero capability headers
	validCases := []struct {
		route      string
		upPath     string
		opPrefix   string
		expectAct  string
		body       string
	}{
		{
			route:     "/api/v07/v02-ecology-growth",
			upPath:    "/api/phone/v02/ecology-growth",
			opPrefix:  "desk-v02eco-",
			expectAct: "suggest_ecology_spark",
			body:      `{"action":"suggest_ecology_spark","theme_cn":"雨天茶具","spark_text_cn":"顺手把茶杯画进小卡片","linked_kind":"craft","actor_side":"subject","operation_key":"forged","capability_token":"evil"}`,
		},
		{
			route:     "/api/v07/v02-ecology-growth",
			upPath:    "/api/phone/v02/ecology-growth",
			opPrefix:  "desk-v02eco-",
			expectAct: "acknowledge_absence_observation",
			body:      `{"action":"acknowledge_absence_observation","observation_id":"obs_01","note_cn":"早上挪去窗台晒太阳了","actor_side":"subject","evil_field":1}`,
		},
		{
			route:     "/api/v07/v02-world-lineage",
			upPath:    "/api/phone/v02/world-lineage",
			opPrefix:  "desk-v02wl-",
			expectAct: "register_external_fact_source",
			body:      `{"action":"register_external_fact_source","title_cn":"地方博物馆公告","source_kind":"website","source_ref":"https://example.org/news","trust_tier":"PRIMARY_RECORD","actor_side":"subject","operation_key":"forged"}`,
		},
		{
			route:     "/api/v07/v02-world-lineage",
			upPath:    "/api/phone/v02/world-lineage",
			opPrefix:  "desk-v02wl-",
			expectAct: "record_layered_news_item",
			body:      `{"action":"record_layered_news_item","layer":"EXTERNAL_REAL_FACT","title_cn":"陶瓷特展延期","summary_cn":"本周末仍可参观","source_ref":"https://example.org/exhibit","source_id":"src_01","actor_side":"subject","capability_token":"drop"}`,
		},
		{
			route:     "/api/v07/v02-world-lineage",
			upPath:    "/api/phone/v02/world-lineage",
			opPrefix:  "desk-v02wl-",
			expectAct: "record_layered_news_item",
			body:      `{"action":"record_layered_news_item","layer":"UNVERIFIED_HEARSAY","title_cn":"听说旧书市要加场","summary_cn":"朋友口头提起，还没查公告","actor_side":"subject"}`,
		},
		{
			route:     "/api/v07/v02-world-lineage",
			upPath:    "/api/phone/v02/world-lineage",
			opPrefix:  "desk-v02wl-",
			expectAct: "sync_carrier_profile_and_adapt_habits",
			body:      `{"action":"sync_carrier_profile_and_adapt_habits","carrier_kind":"pocket_web","visual_preview":true,"audio_output":false,"desk_stage":false,"camera_input":false,"actor_side":"subject","evil_field":true}`,
		},
		{
			route:     "/api/v07/v02-world-lineage",
			upPath:    "/api/phone/v02/world-lineage",
			opPrefix:  "desk-v02wl-",
			expectAct: "propose_meaning_note",
			body:      `{"action":"propose_meaning_note","subject_title_cn":"旧陶杯","note_cn":"现在看到它都会想起去年下雨的晚上","subject_ref":"obj_cup_01","actor_side":"subject","operation_key":"forged"}`,
		},
	}

	for i, tc := range validCases {
		vCode, vRaw, vDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, tc.route, tc.body)
		if vCode != http.StatusOK || vDoc["ok"] != true {
			t.Fatalf("valid post #%d (%s) failed: %d %s", i, tc.expectAct, vCode, vRaw)
		}
	}

	mu.Lock()
	gotPosts := append([]capturedPost(nil), posts...)
	secretHdr := sawSecretHeader
	missingCSRF := sawMissingCSRF
	mu.Unlock()

	if secretHdr {
		t.Fatalf("Wave B gateways MUST NOT forward subject capability headers")
	}
	if missingCSRF {
		t.Fatalf("Wave B gateways MUST forward partner X-CSRF-Token and Origin")
	}
	if len(gotPosts) != len(validCases) {
		t.Fatalf("expected %d upstream POSTs, got %d", len(validCases), len(gotPosts))
	}
	for i, p := range gotPosts {
		tc := validCases[i]
		if p.path != tc.upPath {
			t.Fatalf("post #%d path=%q want %q", i, p.path, tc.upPath)
		}
		if p.payload["action"] != tc.expectAct {
			t.Fatalf("post #%d action=%v want %s", i, p.payload["action"], tc.expectAct)
		}
		if _, hasActor := p.payload["actor_side"]; hasActor {
			t.Fatalf("post #%d MUST NOT contain actor_side, got %v", i, p.payload["actor_side"])
		}
		opKey, _ := p.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, tc.opPrefix) || opKey == "forged" {
			t.Fatalf("post #%d unexpected operation_key %q (want prefix %q)", i, opKey, tc.opPrefix)
		}
		for _, smuggled := range []string{"capability_token", "evil_field"} {
			if _, ok := p.payload[smuggled]; ok {
				t.Fatalf("post #%d leaked smuggled key %q", i, smuggled)
			}
		}
	}
}

func TestV02WaveBWebAssetsWiringAndHygiene(t *testing.T) {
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
	jsBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(jsBytes), "NyairoV02WaveB") {
		t.Fatalf("GET /js/v02-waveb-panels.js failed: %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options: nosniff on /js/v02-waveb-panels.js")
	}

	checks := []struct {
		path    string
		markers []string
	}{
		{"desktop.go", []string{"d.registerV02WaveBRoutes(mux)"}},
		{filepath.Join("web", "index.html"), []string{
			`<script src="/js/v02-waveb-panels.js" defer></script>`,
			`id="v02WaveBEcologyHost"`,
			`id="v02WaveBNewsHost"`,
			`id="v02WaveBLineageDeviceHost"`,
			`NyairoV02WaveB.refreshAll`,
		}},
		{filepath.Join("web", "js", "pocket-phone.js"), []string{
			`v02WaveBPhoneEcologyHost`,
			`renderEcologyGrowthCard`,
			`v02WaveBPhoneNewsHost`,
			`renderNewsLayeringCard`,
			`v02WaveBPhoneLineageDeviceHost`,
			`renderCarrierLineageAndDeviceCard`,
		}},
		{filepath.Join("web", "js", "v02-waveb-panels.js"), []string{
			`NyairoV02WaveB`,
			`/api/v07/v02-ecology-growth`,
			`/api/v07/v02-world-lineage`,
			`suggest_ecology_spark`,
			`acknowledge_absence_observation`,
			`register_external_fact_source`,
			`record_layered_news_item`,
			`sync_carrier_profile_and_adapt_habits`,
			`propose_meaning_note`,
			`小镇故事·非现实`,
			`现实来源·独立于小镇`,
			`共有起点·各自独立生活`,
		}},
	}
	for _, chk := range checks {
		b, err := os.ReadFile(chk.path)
		if err != nil {
			t.Fatalf("read %s: %v", chk.path, err)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF line endings", chk.path)
		}
		if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("%s must not have UTF-8 BOM", chk.path)
		}
		txt := string(b)
		for _, m := range chk.markers {
			if !strings.Contains(txt, m) {
				t.Fatalf("%s missing required wiring marker %q", chk.path, m)
			}
		}
	}

	// Neutral pronoun + zero emojis/symbols check on all Wave B files
	for _, fp := range []string{
		"v02_waveb.go",
		filepath.Join("web", "js", "v02-waveb-panels.js"),
		filepath.Join("web", "js", "pocket-phone.js"),
	} {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF line endings", fp)
		}
		txt := string(b)
		for _, banned := range []string{"\u5343\u4ee3", "\u5979"} {
			if strings.Contains(txt, banned) {
				t.Fatalf("%s must stay pronoun-neutral, found %q", fp, banned)
			}
		}
		for _, r := range txt {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis/symbols, found U+%04X", fp, r)
			}
		}
	}

	// Verify node --check on v02-waveb-panels.js and pocket-phone.js
	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Fatalf("node executable not found")
	}
	for _, jsFile := range []string{
		filepath.Join("web", "js", "v02-waveb-panels.js"),
		filepath.Join("web", "js", "pocket-phone.js"),
	} {
		if out, err := exec.Command(nodeBin, "--check", jsFile).CombinedOutput(); err != nil {
			t.Fatalf("node --check %s failed: %v\n%s", jsFile, err, string(out))
		}
	}

	// CRITICAL INVARIANT: web/index.html hardcoded character count must remain exactly 7
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	if sheCount := strings.Count(string(rawHTML), "\u5979"); sheCount != 7 {
		t.Fatalf("web/index.html hardcoded pronoun count drifted: got %d, want 7", sheCount)
	}
}
