package main

import (
	"bytes"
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
	"unicode"
)

func TestV02Batch1234GatewayAllowlistCSRFAndSubjectBlocks(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"batch1234-upstream-csrf"}`))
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
		}
		_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied":true}}`))
	}))
	defer mockDay.Close()
	_, pStr, _ := net.SplitHostPort(mockDay.Listener.Addr().String())
	port, _ := strconv.Atoi(pStr)

	d, baseURL, sess, client := startAuthedTestDesktop(t, port)

	// 1. All subject-only actions MUST be blocked with 403 FORBIDDEN_PARTNER_ACTION without hitting upstream.
	subjectOnlyCases := []struct {
		route string
		body  string
	}{
		{"/api/v07/v02-runtime-migration", `{"action":"register_skill_release","method_id":"m1"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"record_skill_execution_outcome","method_id":"m1","passed":true}`},
		{"/api/v07/v02-runtime-migration", `{"action":"record_targeted_method_patch","method_id":"m1","patch_cn":"调整步骤"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"retire_skill_release","method_id":"m1"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"register_standard_revision","domain":"writing"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"capture_personality_drift_snapshot"}`},
		{"/api/v07/v02-agency-depth", `{"action":"resolve_commitment_value_conflict","resp_id":"r1","decision":"keep_and_adapt"}`},
		{"/api/v07/v02-crossmodal", `{"action":"check_collection_staleness","item_id":"c1","status":"stale_source"}`},
	}
	for _, sc := range subjectOnlyCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, sc.route, sc.body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject-only %s %s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", sc.route, sc.body, code, raw)
		}
	}

	// 2. Bad CSRF must be rejected with 403 without touching upstream.
	badCSRFCode, badCSRFRaw, _ := doAuthedDesktopReq(
		t, client, baseURL, sess, "forged-csrf-token", http.MethodPost,
		"/api/v07/v02-runtime-migration", `{"action":"log_partner_taste_observation","domain":"茶饮","observation_cn":"最近更喜欢温热的焙茶"}`,
	)
	if badCSRFCode != http.StatusForbidden {
		t.Fatalf("bad CSRF expected 403, got %d %s", badCSRFCode, badCSRFRaw)
	}

	// 3. Invalid parameters / missing required fields must fail 400 without touching upstream.
	badParamCases := []struct {
		route string
		body  string
	}{
		{"/api/v07/v02-runtime-migration", `{"action":"request_skill_migration_recheck"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"record_preference_recheck_answer","recheck_id":"rc1","item_id":"i1","post_switch_answer_cn":"一样"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"record_preference_recheck_answer","recheck_id":"rc1","item_id":"i1","post_switch_answer_cn":"一样","alignment":"BOGUS"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"record_preference_recheck_answer","recheck_id":"rc1","item_id":"i1","post_switch_answer_cn":"一样","alignment":"ALIGNED","finalize":"yes"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"log_partner_taste_observation","domain":"茶饮"}`},
		{"/api/v07/v02-agency-depth", `{"action":"propose_commitment_tradeoff","resp_title":"每晚共读"}`},
		{"/api/v07/v02-agency-depth", `{"action":"propose_commitment_tradeoff","resp_title":"每晚共读","new_value_cn":"想早睡","conflict_note_cn":"时间撞了","suggested_decision":"force_cancel"}`},
		{"/api/v07/v02-crossmodal", `{"action":"curate_shared_collection","source_kind":"link"}`},
		{"/api/v07/v02-crossmodal", `{"action":"curate_shared_collection","title":"旧书店摘录","source_kind":"video"}`},
		{"/api/v07/v02-crossmodal", `{"action":"curate_shared_collection","title":"旧书店摘录","status":"deleted"}`},
		{"/api/v07/v02-honest-ux", `{"action":"propose_rescaled_copractice","scale_mode":"light_relay"}`},
		{"/api/v07/v02-honest-ux", `{"action":"propose_rescaled_copractice","title":"散步","scale_mode":"invalid_mode"}`},
	}
	for _, bc := range badParamCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, bc.route, bc.body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("bad param %s %s expected 400 ok:false, got %d %s", bc.route, bc.body, code, raw)
		}
	}

	mu.Lock()
	if len(posts) != 0 {
		mu.Unlock()
		t.Fatalf("rejected requests should not hit upstream, got %d posts", len(posts))
	}
	mu.Unlock()

	// 4. All 7 new partner-safe actions MUST forward cleanly with fresh operation_key, stripped foreign keys, and CSRF.
	validCases := []struct {
		route        string
		upstreamPath string
		opPrefix     string
		body         string
		wantAction   string
		check        func(t *testing.T, p map[string]any)
	}{
		{
			route:        "/api/v07/v02-runtime-migration",
			upstreamPath: "/api/phone/v02/runtime-migration",
			opPrefix:     "desk-v02rm",
			body:         `{"action":"request_skill_migration_recheck","method_id":"draft_stitch_v2","scope_key":"long_draft","note_cn":"换新模型后再试跑一次","operation_key":"SPOOF_KEY","actor_side":"subject"}`,
			wantAction:   "request_skill_migration_recheck",
			check: func(t *testing.T, p map[string]any) {
				if p["method_id"] != "draft_stitch_v2" || p["scope_key"] != "long_draft" || p["note_cn"] != "换新模型后再试跑一次" {
					t.Fatalf("unexpected skill recheck payload: %+v", p)
				}
			},
		},
		{
			route:        "/api/v07/v02-runtime-migration",
			upstreamPath: "/api/phone/v02/runtime-migration",
			opPrefix:     "desk-v02rm",
			body:         `{"action":"start_model_preference_recheck","from_model_id":"model-old","to_model_id":"model-new","note_cn":"温和对照","operation_key":"SPOOF_KEY"}`,
			wantAction:   "start_model_preference_recheck",
			check: func(t *testing.T, p map[string]any) {
				if p["from_model_id"] != "model-old" || p["to_model_id"] != "model-new" {
					t.Fatalf("unexpected start recheck payload: %+v", p)
				}
			},
		},
		{
			route:        "/api/v07/v02-runtime-migration",
			upstreamPath: "/api/phone/v02/runtime-migration",
			opPrefix:     "desk-v02rm",
			body:         `{"action":"record_preference_recheck_answer","recheck_id":"rc_01","item_id":"it_01","post_switch_answer_cn":"依然偏爱安静短句","alignment":"kept_new_preference","note_cn":"自然变细腻了","finalize":true,"operation_key":"SPOOF_KEY"}`,
			wantAction:   "record_preference_recheck_answer",
			check: func(t *testing.T, p map[string]any) {
				if p["recheck_id"] != "rc_01" || p["item_id"] != "it_01" || p["alignment"] != "KEPT_NEW_PREFERENCE" || p["finalize"] != true {
					t.Fatalf("unexpected record recheck answer payload: %+v", p)
				}
			},
		},
		{
			route:        "/api/v07/v02-runtime-migration",
			upstreamPath: "/api/phone/v02/runtime-migration",
			opPrefix:     "desk-v02rm",
			body:         `{"action":"log_partner_taste_observation","domain":"茶饮","observation_cn":"天凉以后更常泡玄米茶","operation_key":"SPOOF_KEY"}`,
			wantAction:   "log_partner_taste_observation",
			check: func(t *testing.T, p map[string]any) {
				if p["domain"] != "茶饮" || p["observation_cn"] != "天凉以后更常泡玄米茶" {
					t.Fatalf("unexpected taste observation payload: %+v", p)
				}
			},
		},
		{
			route:        "/api/v07/v02-agency-depth",
			upstreamPath: "/api/phone/v02/agency-depth",
			opPrefix:     "desk-v02ad",
			body:         `{"action":"propose_commitment_tradeoff","resp_id":"resp_01","resp_title":"每晚共读十页","new_value_cn":"最近想十一点前歇着","conflict_note_cn":"熬夜看书第二天容易累","suggested_decision":"rescale_with_partner","operation_key":"SPOOF_KEY","actor_side":"subject"}`,
			wantAction:   "propose_commitment_tradeoff",
			check: func(t *testing.T, p map[string]any) {
				if p["resp_id"] != "resp_01" || p["resp_title"] != "每晚共读十页" || p["suggested_decision"] != "rescale_with_partner" {
					t.Fatalf("unexpected tradeoff payload: %+v", p)
				}
			},
		},
		{
			route:        "/api/v07/v02-crossmodal",
			upstreamPath: "/api/phone/v02/crossmodal",
			opPrefix:     "desk-v02cm",
			body:         `{"action":"curate_shared_collection","title":"海岸木构参考小册","source_kind":"book","source_ref":"书架第二排","status":"revisited","note_cn":"翻到一页好配色","operation_key":"SPOOF_KEY","private_override":true}`,
			wantAction:   "curate_shared_collection",
			check: func(t *testing.T, p map[string]any) {
				if p["title"] != "海岸木构参考小册" || p["source_kind"] != "book" || p["status"] != "revisited" {
					t.Fatalf("unexpected curate_shared_collection payload: %+v", p)
				}
				if _, leaked := p["private_override"]; leaked {
					t.Fatalf("foreign key private_override leaked: %+v", p)
				}
			},
		},
		{
			route:        "/api/v07/v02-honest-ux",
			upstreamPath: "/api/phone/v02/honest-ux",
			opPrefix:     "desk-v02hux",
			body:         `{"action":"propose_rescaled_copractice","practice_id":"cop_walk","title":"晚饭后散步","scale_mode":"paused_no_debt","note_cn":"这周先轻松歇几天","actor_side":"subject","operation_key":"SPOOF_KEY"}`,
			wantAction:   "propose_rescaled_copractice",
			check: func(t *testing.T, p map[string]any) {
				if p["title"] != "晚饭后散步" || p["practice_id"] != "cop_walk" || p["scale_mode"] != "pause_without_debt" || p["actor_side"] != "partner" {
					t.Fatalf("unexpected propose_rescaled_copractice payload: %+v", p)
				}
			},
		},
	}

	for _, vc := range validCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, vc.route, vc.body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("%s (%s) expected 200 ok:true, got %d %s", vc.route, vc.wantAction, code, raw)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if sawSecretHeader {
		t.Fatalf("partner gateway forwarded forbidden subject capability header")
	}
	if len(posts) != len(validCases) {
		t.Fatalf("expected %d upstream posts, got %d", len(validCases), len(posts))
	}
	for i, vc := range validCases {
		got := posts[i]
		if got.path != vc.upstreamPath {
			t.Fatalf("post[%d] path=%q want %q", i, got.path, vc.upstreamPath)
		}
		if got.csrf != "batch1234-upstream-csrf" || strings.TrimSpace(got.origin) == "" {
			t.Fatalf("post[%d] missing upstream CSRF or Origin: csrf=%q origin=%q", i, got.csrf, got.origin)
		}
		if got.payload["action"] != vc.wantAction {
			t.Fatalf("post[%d] action=%v want %q", i, got.payload["action"], vc.wantAction)
		}
		opKey, _ := got.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, vc.opPrefix) || opKey == "SPOOF_KEY" {
			t.Fatalf("post[%d] expected freshly minted operation_key with prefix %q, got %q", i, vc.opPrefix, opKey)
		}
		if vc.route != "/api/v07/v02-honest-ux" {
			if _, hasActor := got.payload["actor_side"]; hasActor {
				t.Fatalf("post[%d] smuggled actor_side: %+v", i, got.payload)
			}
		}
		vc.check(t, got.payload)
	}
}

func TestV05StageTwistsOfflineHonestyLiveWorldAndPaperLotPersistence(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// 1. Offline twists MUST return honest offline copy (never hardcoded rain story or fake 220 soup).
	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, 0)
	codeOff, rawOff, twOff := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if codeOff != http.StatusOK || twOff["ok"] != true {
		t.Fatalf("offline GET /api/v05-stage/twists failed: %d %s", codeOff, rawOff)
	}
	offStreet, _ := twOff["street_scene_cn"].(string)
	if !strings.Contains(offStreet, "离线") || strings.Contains(offStreet, "昨夜急雨刚歇") {
		t.Fatalf("offline street_scene_cn must be honest offline copy, got %q", offStreet)
	}
	offBoard, _ := twOff["diner_chalkboard"].(map[string]any)
	offChalkTxt, _ := offBoard["chalkboard_text"].(string)
	if !strings.Contains(offChalkTxt, "离线") || strings.Contains(offChalkTxt, "海带豆腐汤") {
		t.Fatalf("offline diner_chalkboard must be honest offline copy, got %+v", offBoard)
	}
	if _, hasPrice := offBoard["locked_price"]; !hasPrice {
		t.Fatalf("offline diner_chalkboard missing locked_price field: %+v", offBoard)
	}
	if _, hasMilk := offBoard["milk_packaging"]; !hasMilk {
		t.Fatalf("offline diner_chalkboard missing milk_packaging field: %+v", offBoard)
	}

	// 2. Live mock DayPort pulls real world weather/time/place/ambient and neighborhood shop/menu info.
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"twists-live-csrf"}`))
		case "/api/phone/world":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"clock": {"hhmm": "16:20", "period_cn": "傍晚"},
					"location": {"place_id": "harbor_lane", "name": "浪打道"},
					"weather": "clear",
					"ambient_cn": "海风带着橘子皮香吹过长椅"
				}
			}`))
		case "/api/phone/v04/neighborhood":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"weather": "clear",
					"shops": [
						{
							"name_cn": "港角小食堂",
							"milk_packaging": "本地牧场纸盒鲜奶",
							"menu": [
								{"name_cn": "焙茶关东煮", "price_jpy": 360}
							]
						}
					]
				}
			}`))
		case "/api/phone/v02/runtime-migration":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"antipuppet_scorecard":{"plain_chinese_receipt":"本地实录核对正常。"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false}`))
		}
	}))
	defer mockDay.Close()
	_, pStr, _ := net.SplitHostPort(mockDay.Listener.Addr().String())
	port, _ := strconv.Atoi(pStr)

	dLive, baseLive, sessLive, clientLive := startAuthedTestDesktop(t, port)
	codeLive, rawLive, twLive := doAuthedDesktopReq(t, clientLive, baseLive, sessLive, dLive.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if codeLive != http.StatusOK || twLive["ok"] != true {
		t.Fatalf("live GET /api/v05-stage/twists failed: %d %s", codeLive, rawLive)
	}
	liveStreet, _ := twLive["street_scene_cn"].(string)
	for _, want := range []string{"浪打道", "晴朗", "海风带着橘子皮香吹过长椅"} {
		if !strings.Contains(liveStreet, want) {
			t.Fatalf("live street_scene_cn missing %q: got %q", want, liveStreet)
		}
	}
	liveBoard, _ := twLive["diner_chalkboard"].(map[string]any)
	liveChalkTxt, _ := liveBoard["chalkboard_text"].(string)
	if !strings.Contains(liveChalkTxt, "焙茶关东煮") || !strings.Contains(liveChalkTxt, "360") {
		t.Fatalf("live diner_chalkboard did not reflect real shop menu: %+v", liveBoard)
	}
	if int(liveBoard["locked_price"].(float64)) != 360 || liveBoard["milk_packaging"] != "本地牧场纸盒鲜奶" {
		t.Fatalf("live diner_chalkboard price/milk mismatch: %+v", liveBoard)
	}

	// 3. paper_lot persists to .nyairo-v05-paper-lots.json, returns recorded:true, and caps at last 20 draws.
	for i := 1; i <= 25; i++ {
		body := `{"action":"paper_lot","drawn_option":"选项A_` + strconv.Itoa(i) + `","other_option":"选项B_` + strconv.Itoa(i) + `","user_tore_ticket":true}`
		codeLot, rawLot, lotDoc := doAuthedDesktopReq(t, clientLive, baseLive, sessLive, dLive.csrfToken, http.MethodPost, "/api/v05-stage/twists", body)
		if codeLot != http.StatusOK || lotDoc["ok"] != true || lotDoc["recorded"] != true || lotDoc["chosen"] != "选项B_"+strconv.Itoa(i) {
			t.Fatalf("paper_lot #%d failed: %d %s", i, codeLot, rawLot)
		}
	}
	logBytes, err := os.ReadFile(filepath.Join(appDataDir(), ".nyairo-v05-paper-lots.json"))
	if err != nil {
		t.Fatalf("read persisted paper lots json: %v", err)
	}
	var saved struct {
		Draws []v05PaperLotEntry `json:"draws"`
	}
	if err := json.Unmarshal(logBytes, &saved); err != nil {
		t.Fatalf("unmarshal paper lots json: %v", err)
	}
	if len(saved.Draws) != 20 {
		t.Fatalf("expected paper lot log capped at 20 draws, got %d", len(saved.Draws))
	}
	if saved.Draws[0].Chosen != "选项B_6" || saved.Draws[19].Chosen != "选项B_25" {
		t.Fatalf("unexpected paper lot ring window: first=%q last=%q", saved.Draws[0].Chosen, saved.Draws[19].Chosen)
	}
}

func TestV02Batch1234WebAssetsPronounNeutralAndZeroEmoji(t *testing.T) {
	_, baseURL, sess, client := startAuthedTestDesktop(t, 0)

	assetChecks := []struct {
		urlPath string
		markers []string
	}{
		{
			urlPath: "/js/v02-honest-ux.js",
			markers: []string{
				"个人手艺本与换模型复查",
				"自己练成的手艺",
				"模型自带本事",
				"借助本地工具",
				"查资料照做",
				"换模型待复验",
				"已体面退役",
				"标记换模型待复查",
				"request_skill_migration_recheck",
				"失败后的定向改方法记录",
				"评价标准版本",
				"性子细变与换模型对照",
				"样本还少，慢慢攒着观察",
				"性子整体平稳",
				"有轻微自然细变",
				"近期偏好有明显变化",
				"记一条我观察到的喜好小变化",
				"log_partner_taste_observation",
				"换模型性子复测单",
				"发起一次换模型对照复测",
				"start_model_preference_recheck",
				"record_preference_recheck_answer",
				"主动提议把共同习惯改轻 / 无压力暂停",
				"propose_rescaled_copractice",
				"无欠账暂停",
				"错峰留言",
				"安静互看",
			},
		},
		{
			urlPath: "/js/pocket-phone.js",
			markers: []string{
				"查证更新的看法 · 小规矩实效 · 老承诺取舍",
				"propose_commitment_tradeoff",
				"温和提议一条承诺取舍",
				"共同收藏保鲜与整理",
				"新鲜有效",
				"重看过",
				"来源可能过时",
				"已收起",
				"curate_shared_collection",
				"v02SkillBookPhoneHost",
				"v02DriftPhoneHost",
			},
		},
		{
			urlPath: "/js/room-stage.js",
			markers: []string{
				"物品与角落档案（5 项核实）",
				"是什么：",
				"从哪来：",
				"现在放哪儿：",
				"谁能动：",
				"最近真实变动：",
				"暂无近期搬动记录",
				`appendSpotProvenance(metaEl, "desk")`,
				`appendSpotProvenance(metaEl, "bed")`,
				`appendSpotProvenance(metaEl, "kitchen")`,
				`appendSpotProvenance(metaEl, "entrance")`,
				`appendSpotProvenance(metaEl, "wardrobe")`,
				`appendSpotProvenance(metaEl, "cushion")`,
			},
		},
	}

	for _, ac := range assetChecks {
		req, _ := http.NewRequest(http.MethodGet, baseURL+ac.urlPath, nil)
		req.AddCookie(sess)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", ac.urlPath, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", ac.urlPath, resp.StatusCode)
		}
		txt := string(body)
		for _, m := range ac.markers {
			if !strings.Contains(txt, m) {
				t.Fatalf("served %s missing expected UI hook %q", ac.urlPath, m)
			}
		}
	}

	// Verify web/index.html exact 她 count == 7, pure LF, and new UI hooks.
	htmlBytes, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	if bytes.Contains(htmlBytes, []byte("\r\n")) {
		t.Fatalf("web/index.html must use pure LF")
	}
	html := string(htmlBytes)
	if gotShe := strings.Count(html, "她"); gotShe != 7 {
		t.Fatalf("web/index.html 她 count = %d, want exact 7", gotShe)
	}
	for _, marker := range []string{
		"v02Batch2DepthBox",
		"v02BeliefRevisionsList",
		"v02RuleEnforcementsList",
		"v02CommitmentTradeoffsList",
		"btnV02ProposeTradeoff",
		"propose_commitment_tradeoff",
		"v02CollectionHealthBox",
		"v02CollectionHealthList",
		"btnV02CurateCollection",
		"curate_shared_collection",
		"v02PersonalSkillBookHost",
		"v02PersonalityDriftHost",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("web/index.html missing expected Batch 1-4 hook %q", marker)
		}
	}

	// Verify pure LF, zero emojis/unicode.So, and zero 她/千代 across modified Go & JS files.
	for _, fp := range []string{
		"v02_deep.go",
		"v02_honest_ux.go",
		"v05_stage.go",
		"v02_batch1234_test.go",
		filepath.Join("web", "js", "v02-honest-ux.js"),
		filepath.Join("web", "js", "pocket-phone.js"),
		filepath.Join("web", "js", "room-stage.js"),
	} {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Fatalf("%s must use pure LF", fp)
		}
		txt := string(b)
		if fp != "v02_batch1234_test.go" && fp != "v05_stage.go" {
			for _, banned := range []string{"千代", "她"} {
				if strings.Contains(txt, banned) {
					t.Fatalf("%s must not contain %q", fp, banned)
				}
			}
		}
		strictSo := fp == "v02_honest_ux.go" || fp == "v02_batch1234_test.go" || strings.HasPrefix(fp, "web"+string(os.PathSeparator))
		for _, r := range txt {
			if (strictSo && unicode.Is(unicode.So, r)) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis, found U+%04X", fp, r)
			}
		}
	}
}
