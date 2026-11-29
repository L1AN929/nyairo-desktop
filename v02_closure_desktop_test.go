package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func v02ClosureTestPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	_, pStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	p, err := strconv.Atoi(pStr)
	if err != nil {
		t.Fatalf("Atoi port: %v", err)
	}
	return p
}

func TestV02ClosureSubjectOnlyActionsBlocked403WithoutUpstream(t *testing.T) {
	var (
		mu                sync.Mutex
		upstreamPostCount int
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v02-closure-403-csrf"}`))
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

	d, baseURL, sess, client := startAuthedTestDesktop(t, v02ClosureTestPort(t, mockDay))

	blockedCases := []struct {
		route string
		body  string
	}{
		{"/api/v07/v02-agency-depth", `{"action":"place_memory_cue","title_cn":"窗台铜铃"}`},
		{"/api/v07/v02-agency-depth", `{"action":"curate_info_source","source_id":"rss_1"}`},
		{"/api/v07/v02-agency-depth", `{"action":"create_future_capsule","title_cn":"给明年春天"}`},
		{"/api/v07/v02-agency-depth", `{"action":"resolve_future_capsule","capsule_id":"cap_1"}`},
		{"/api/v07/v02-agency-depth", `{"action":"set_optional_next_gesture","title_cn":"留一盏灯"}`},
		{"/api/v07/v02-agency-depth", `{"action":"peek_optional_next_gesture","gesture_id":"g_1"}`},
		{"/api/v07/v02-agency-depth", `{"action":"act_or_archive_gesture","gesture_id":"g_1"}`},
		{"/api/v07/v02-agency-depth", `{"action":"settle_legacy_tool","tool_id":"tool_1"}`},
		{"/api/v07/v02-agency-depth", `{"action":"review_gentle_responsibility","review_id":"rev_1"}`},
		{"/api/v07/v02-crossmodal", `{"action":"curate_unshown_box_item","item_id":"work_1"}`},
		{"/api/v07/v02-crossmodal", `{"action":"withdraw_box_show_intent","item_id":"work_1"}`},
		{"/api/v07/v02-common-ground", `{"action":"acknowledge_missed_moment_catchup","moment_id":"mom_1"}`},
		{"/api/v07/v02-common-ground", `{"action":"resolve_async_contribution","contrib_id":"c_1"}`},
		{"/api/v07/v02-common-ground", `{"action":"revise_own_decision_rationale","decision_id":"dec_1","new_rationale_cn":"篡改主体理由","actor_side":"subject"}`},
		{"/api/v07/v02-common-ground", `{"action":"revise_own_decision_rationale","decision_id":"dec_1","new_rationale_cn":"篡改主体理由","target_side":"subject"}`},
		{"/api/v07/v02-common-ground", `{"action":"revise_own_decision_rationale","decision_id":"dec_1","new_rationale_cn":"篡改主体理由","rationale_side":"subject"}`},
		{"/api/v07/v02-common-ground", `{"action":"revise_own_decision_rationale","decision_id":"dec_1","new_rationale_cn":"篡改主体理由","side":"owner"}`},
		{"/api/v07/v02-common-ground", `{"action":"revise_own_decision_rationale","decision_id":"dec_1","new_rationale_cn":"篡改主体理由","subject_rationale_cn":"偷写"}`},
		{"/api/v07/v02-common-ground", `{"action":"revise_own_decision_rationale","decision_id":"dec_1","subject_only":true}`},
		{"/api/v07/v02-runtime-migration", `{"action":"reconcile_backup_restore","backup_id":"bk_1"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"claim_device_presence_lease","device_id":"dev_1"}`},
		{"/api/v07/v02-runtime-migration", `{"action":"handoff_device_presence_lease","device_id":"dev_1"}`},
	}

	for _, tc := range blockedCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, tc.route, tc.body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("%s with %s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", tc.route, tc.body, code, raw)
		}
	}

	mu.Lock()
	gotUpstream := upstreamPostCount
	mu.Unlock()
	if gotUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls for blocked subject-only actions, got %d", gotUpstream)
	}
}

func TestV02ClosureCommonGroundPartnerActionsAllowlistAndActorSide(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v02-cg-partner-csrf"}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") != "v02-cg-partner-csrf" || r.Header.Get("Origin") == "" {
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

	d, baseURL, sess, client := startAuthedTestDesktop(t, v02ClosureTestPort(t, mockDay))
	const route = "/api/v07/v02-common-ground"

	// 1) 缺必填字段或类型非法 -> 400 且不触达上游
	badCases := []string{
		`{"action":"supply_missed_moment_material","moment_id":"m_1"}`,
		`{"action":"supply_missed_moment_material","material_note_cn":"窗台收来的干花"}`,
		`{"action":"supply_missed_moment_material","moment_id":"   ","material_note_cn":"干花"}`,
		`{"action":"supply_missed_moment_material","moment_id":"m_1","material_note_cn":"干花","material_ref":123}`,
		`{"action":"revise_own_decision_rationale","decision_id":"dec_1"}`,
		`{"action":"revise_own_decision_rationale","new_rationale_cn":"想先休息两天"}`,
		`{"action":"revise_own_decision_rationale","decision_id":"dec_1","new_rationale_cn":"   "}`,
		`{"action":"revise_own_decision_rationale","decision_id":"dec_1","new_rationale_cn":"想法","actor_side":123}`,
		`{"action":"submit_async_coauthor_contribution","work_ref":"draft_1"}`,
		`{"action":"submit_async_coauthor_contribution","diff_summary_cn":"补写一段结语"}`,
		`{"action":"submit_async_coauthor_contribution","work_ref":"draft_1","diff_summary_cn":"补写","contrib_id":99}`,
	}
	for _, body := range badCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("bad body %s expected 400 ok:false, got %d %s", body, code, raw)
		}
	}

	mu.Lock()
	if len(calls) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 upstream calls on 400 validation errors, got %d", len(calls))
	}
	mu.Unlock()

	// 2) 合法伴侣请求：剥离夹带未知键、强制 actor_side="partner"（以及 author_id="partner" / is_simulated=false）、重铸 operation_key
	validPosts := []string{
		`{"action":"supply_missed_moment_material","moment_id":"  mom_01  ","material_note_cn":"  下午收进来的晒干洋甘菊  ","material_ref":"  window_jar_02  ","actor_side":"subject","capability_token":"forged_cap","operation_key":"forged_key","evil_drop":1}`,
		`{"action":"supply_missed_moment_material","moment_id":"mom_02","material_note_cn":"晚饭后的路灯合照","material_ref":"   "}`,
		`{"action":"revise_own_decision_rationale","decision_id":"  dec_01  ","new_rationale_cn":"  还是想先把窗边桌角留白  ","actor_side":"partner","operation_key":"forged","unknown_x":"drop"}`,
		`{"action":"revise_own_decision_rationale","decision_id":"dec_02","new_rationale_cn":"周日再去海边散步","unknown_y":true}`,
		`{"action":"submit_async_coauthor_contribution","contrib_id":"  c_09  ","work_ref":"  draft_02  ","author_id":"subject","author_label_cn":"  我  ","is_simulated":true,"diff_summary_cn":"  加了一句雨后屋檐的细节  ","actor_side":"subject","operation_key":"forged","evil_flag":true}`,
	}
	for i, body := range validPosts {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid post #%d expected 200 ok:true, got %d %s", i, code, raw)
		}
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	secretHdr := sawSecretHeader
	missingCSRF := sawMissingCSRF
	mu.Unlock()

	if secretHdr {
		t.Fatalf("gateway MUST NOT forward subject capability headers")
	}
	if missingCSRF {
		t.Fatalf("gateway MUST send Partner X-CSRF-Token and Origin")
	}
	if len(gotCalls) != len(validPosts) {
		t.Fatalf("expected %d upstream POST calls, got %d", len(validPosts), len(gotCalls))
	}

	for i, c := range gotCalls {
		if c.path != "/api/phone/v02/common-ground" {
			t.Fatalf("call #%d path = %q", i, c.path)
		}
		if c.payload["actor_side"] != "partner" {
			t.Fatalf("call #%d actor_side = %v, want partner", i, c.payload["actor_side"])
		}
		opKey, _ := c.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, "desk-v02cg-") || opKey == "forged_key" || opKey == "forged" {
			t.Fatalf("call #%d unexpected operation_key %q", i, opKey)
		}
		for _, banned := range []string{"capability_token", "evil_drop", "unknown_x", "unknown_y", "evil_flag"} {
			if _, leaked := c.payload[banned]; leaked {
				t.Fatalf("call #%d leaked unknown field %q: %+v", i, banned, c.payload)
			}
		}
	}

	// 验证 supply_missed_moment_material 可选 material_ref 清洗与空值省略
	if gotCalls[0].payload["moment_id"] != "mom_01" ||
		gotCalls[0].payload["material_note_cn"] != "下午收进来的晒干洋甘菊" ||
		gotCalls[0].payload["material_ref"] != "window_jar_02" {
		t.Fatalf("unexpected cleaned supply payload #0: %+v", gotCalls[0].payload)
	}
	if _, hasBlankRef := gotCalls[1].payload["material_ref"]; hasBlankRef {
		t.Fatalf("expected blank material_ref omitted, got %+v", gotCalls[1].payload)
	}

	// 验证 revise_own_decision_rationale 字段白名单
	if gotCalls[2].payload["decision_id"] != "dec_01" || gotCalls[2].payload["new_rationale_cn"] != "还是想先把窗边桌角留白" {
		t.Fatalf("unexpected cleaned rationale payload #2: %+v", gotCalls[2].payload)
	}
	if len(gotCalls[2].payload) != 5 || len(gotCalls[3].payload) != 5 {
		t.Fatalf("expected exact 5 allowlisted fields for revise_own_decision_rationale, got %+v / %+v", gotCalls[2].payload, gotCalls[3].payload)
	}

	// 验证 submit_async_coauthor_contribution 强制 author_id="partner" & is_simulated=false
	c4 := gotCalls[4].payload
	if c4["contrib_id"] != "c_09" || c4["work_ref"] != "draft_02" || c4["author_id"] != "partner" ||
		c4["author_label_cn"] != "我" || c4["is_simulated"] != false || c4["diff_summary_cn"] != "加了一句雨后屋檐的细节" {
		t.Fatalf("unexpected cleaned coauthor payload #4: %+v", c4)
	}
}

func TestV02ClosurePoisonedUpstreamZeroPrivacyLeak(t *testing.T) {
	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v02-closure-scrub-csrf"}`))
			return
		}
		switch r.URL.Path {
		case "/api/phone/v02/runtime-migration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"chatless_life_review": map[string]any{
						"works_and_versions": []any{
							map[string]any{"title_cn": "窗边防波堤草图 v2", "private_note": "LEAK_CLR_WORK_PRIV", "raw_chat": "LEAK_CLR_WORK_CHAT"},
							map[string]any{"title_cn": "LEAK_CLR_UNSHARED_WORK", "shared": false},
						},
						"room_layout_traces": []any{
							map[string]any{"title_cn": "书桌左角新摆了青瓷小碟", "hidden_count": 3},
						},
						"reading_bookmarks": []any{
							map[string]any{"book_title": "木构与海风", "page": 22},
						},
						"methods_and_endings": []any{
							map[string]any{"title_cn": "旧画笔已清洗收盒"},
						},
						"closed_and_waiting_items": []any{
							map[string]any{"title_cn": "周六去旧书店已收尾"},
						},
						"verified_deliveries": []any{
							map[string]any{"title_cn": "周三慢信已送达"},
						},
						"subject_private_drawer": map[string]any{
							"present":      true,
							"visibility":   "private",
							"item_count":   7,
							"items":        []any{"LEAK_DRAWER_ITEM_1"},
							"private_note": "LEAK_DRAWER_NOTE",
							"summary_cn":   "LEAK_DRAWER_SUMMARY",
						},
						"raw_chat":      []any{"LEAK_RAW_CHAT"},
						"chat_history":  []any{"LEAK_CHAT_HISTORY"},
						"chat_messages": []any{"LEAK_CHAT_MESSAGES"},
						"messages":      []any{"LEAK_MESSAGES"},
						"dialogue":      "LEAK_DIALOGUE",
						"transcript":    "LEAK_TRANSCRIPT",
						"private_notes": []any{"LEAK_PRIV_NOTES"},
						"hidden_count":  9,
						"total_count":   19,
					},
				},
			})

		case "/api/phone/v02/crossmodal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"unshown_work_box": map[string]any{
						"visible_items": []any{
							map[string]any{
								"item_id":        "box_pub_1",
								"title_cn":       "港口晨雾小稿",
								"summary_cn":     "愿意放到展角给你看看",
								"curation_state": "selected_to_show",
								"invalidated":    false,
								"private_note":   "LEAK_BOX_PUB_PRIV_NOTE",
								"source_path":    "/root/.nyairo-day/LEAK_BOX_PATH.md",
							},
							map[string]any{
								"item_id":        "box_leak_kept",
								"title_cn":       "LEAK_KEPT_IN_VISIBLE",
								"curation_state": "kept",
							},
							map[string]any{
								"item_id":        "box_leak_inv",
								"title_cn":       "LEAK_INVALIDATED_BOX",
								"curation_state": "selected_to_show",
								"invalidated":    true,
							},
							map[string]any{
								"item_id":        "box_leak_unshared",
								"title_cn":       "LEAK_UNSHARED_BOX",
								"curation_state": "selected_to_show",
								"shared":         false,
							},
						},
						"kept":        []any{map[string]any{"title_cn": "LEAK_KEPT_LIST"}},
						"shelved":     []any{map[string]any{"title_cn": "LEAK_SHELVED_LIST"}},
						"dropped":     []any{map[string]any{"title_cn": "LEAK_DROPPED_LIST"}},
						"total_count": 12,
						"hidden_count": 11,
					},
				},
			})

		case "/api/phone/v02/agency-depth":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"placed_memory_cues": []any{
						map[string]any{"cue_id": "cue_pub", "title_cn": "窗台小铜铃", "shared": true, "private_note": "LEAK_CUE_PRIV"},
						map[string]any{"cue_id": "cue_false", "title_cn": "LEAK_CUE_FALSE", "shared": false},
						map[string]any{"cue_id": "cue_noflag", "title_cn": "LEAK_CUE_NOFLAG"},
					},
					"info_environment_curations": []any{
						map[string]any{"curation_id": "cur_pub", "title_cn": "海风潮汐订阅", "shared": true, "internal_note": "LEAK_CUR_INT"},
						map[string]any{"curation_id": "cur_noflag", "title_cn": "LEAK_CUR_NOFLAG"},
					},
					"future_self_capsules": []any{
						map[string]any{"capsule_id": "cap_pub", "title_cn": "明年春天的海边茶约", "shared": true, "status": "SEALED", "sealed_content": "LEAK_SEALED_CONTENT"},
						map[string]any{"capsule_id": "cap_priv", "title_cn": "LEAK_CAP_PRIV", "shared": false},
						map[string]any{"capsule_id": "cap_noflag", "title_cn": "LEAK_CAP_NOFLAG"},
					},
					"optional_next_gestures": []any{
						map[string]any{"gesture_id": "ges_pub", "title_cn": "晚饭后一起晾茶巾", "shared": true, "private_reason": "LEAK_GES_PRIV"},
						map[string]any{"gesture_id": "ges_noflag", "title_cn": "LEAK_GES_NOFLAG"},
					},
					"legacy_tool_endings": []any{
						map[string]any{"tool_id": "tl_pub", "tool_name_cn": "旧日手写记事本", "ending_cn": "整齐放进书柜底层", "shared": true, "private_memo": "LEAK_TL_PRIV"},
						map[string]any{"tool_id": "tl_noflag", "tool_name_cn": "LEAK_TL_NOFLAG"},
					},
					"gentle_responsibility_reviews": []any{
						map[string]any{"review_id": "rv_pub", "title_cn": "这周别勉强熬夜", "shared": true, "internal_thought": "LEAK_RV_INT"},
						map[string]any{"review_id": "rv_priv", "title_cn": "LEAK_RV_PRIV", "shared": false},
					},
					"hidden_count":  6,
					"private_count": 4,
				},
			})

		case "/api/phone/v02/common-ground":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"dual_rationale_decisions": []any{
						map[string]any{
							"decision_id":          "dec_pub",
							"title_cn":             "周末留半天在家整理书架",
							"subject_rationale_cn": "想把旧画册按季节归位",
							"partner_rationale_cn": "顺便晒一晒阳台上的靠垫",
							"private_rationale_cn": "LEAK_PRIV_RATIONALE",
							"shared":               true,
						},
						map[string]any{
							"decision_id": "dec_priv",
							"title_cn":    "LEAK_UNSHARED_DECISION",
							"shared":      false,
						},
					},
					"missed_moment_reconnections": []any{
						map[string]any{
							"moment_id":    "mom_pub",
							"title_cn":     "傍晚门口那阵小雨",
							"status":       "MISSED_UNSEEN",
							"private_note": "LEAK_MOMENT_PRIV",
						},
						map[string]any{
							"moment_id":    "mom_priv",
							"title_cn":     "LEAK_PRIV_MOMENT",
							"private_only": true,
						},
					},
					"async_coauthor_contributions": []any{
						map[string]any{
							"contrib_id":      "cb_pub",
							"work_ref":        "draft_01",
							"author_id":       "partner",
							"author_label_cn": "我",
							"is_simulated":    false,
							"diff_summary_cn": "在末尾加了一段潮声描写",
							"private_note":    "LEAK_CB_PRIV",
						},
						map[string]any{
							"contrib_id": "cb_priv",
							"work_ref":   "LEAK_PRIV_CB",
							"shared":     false,
						},
					},
					"contact_directory": map[string]any{
						"paired_channels": []any{
							map[string]any{
								"contact_id":   "ch_qq",
								"channel":      "qq",
								"label_cn":     "常用联络号",
								"status":       "ACTIVE",
								"secret_token": "LEAK_CONTACT_SECRET",
								"bot_token":    "LEAK_BOT_TOKEN",
								"phone_number": "LEAK_PHONE_NUM",
								"private_note": "LEAK_CONTACT_PRIV",
							},
							map[string]any{
								"contact_id": "ch_priv",
								"label_cn":   "LEAK_PRIV_CHANNEL",
								"visibility": "private",
							},
						},
						"simulated_residents": []any{
							map[string]any{
								"contact_id": "npc_baker",
								"label_cn":   "码头面包房阿婆",
								"role_cn":    "街区熟人",
								"api_key":    "LEAK_NPC_API_KEY",
							},
						},
					},
					"hidden_count": 5,
				},
			})

		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockPoisoned.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v02ClosureTestPort(t, mockPoisoned))

	// 1) chatless_life_review 零泄漏 + subject_private_drawer.item_count == nil
	codeRM, rawRM, docRM := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if codeRM != http.StatusOK || docRM["ok"] != true {
		t.Fatalf("runtime-migration GET failed: %d %s", codeRM, rawRM)
	}
	for _, leak := range []string{"LEAK_", "raw_chat", "chat_history", "chat_messages", "private_notes", "hidden_count", "total_count"} {
		if strings.Contains(rawRM, leak) {
			t.Fatalf("runtime-migration chatless_life_review leaked %q: %s", leak, rawRM)
		}
	}
	for _, keep := range []string{"窗边防波堤草图 v2", "书桌左角新摆了青瓷小碟", "木构与海风", "旧画笔已清洗收盒", "周六去旧书店已收尾", "周三慢信已送达"} {
		if !strings.Contains(rawRM, keep) {
			t.Fatalf("chatless_life_review lost public evidence %q: %s", keep, rawRM)
		}
	}
	rmData, _ := docRM["data"].(map[string]any)
	clr, okCLR := rmData["chatless_life_review"].(map[string]any)
	if !okCLR {
		t.Fatalf("expected chatless_life_review map in runtime-migration data, got %+v", rmData)
	}
	drawer, okDrawer := clr["subject_private_drawer"].(map[string]any)
	if !okDrawer {
		t.Fatalf("expected subject_private_drawer preserved as stub, got %+v", clr)
	}
	if cntVal, hasKey := drawer["item_count"]; !hasKey || cntVal != nil {
		t.Fatalf("expected subject_private_drawer.item_count == nil, got hasKey=%v val=%v", hasKey, cntVal)
	}

	// 2) unshown_work_box 仅保留 selected_to_show 且未失效条目，零 kept/shelved/dropped/counts
	codeCM, rawCM, docCM := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-crossmodal", "")
	if codeCM != http.StatusOK || docCM["ok"] != true {
		t.Fatalf("crossmodal GET failed: %d %s", codeCM, rawCM)
	}
	for _, leak := range []string{"LEAK_", `"kept"`, `"shelved"`, `"dropped"`, `"total_count"`, `"hidden_count"`} {
		if strings.Contains(rawCM, leak) {
			t.Fatalf("crossmodal unshown_work_box leaked %q: %s", leak, rawCM)
		}
	}
	if !strings.Contains(rawCM, "港口晨雾小稿") {
		t.Fatalf("crossmodal unshown_work_box lost visible selected_to_show item: %s", rawCM)
	}
	cmData, _ := docCM["data"].(map[string]any)
	ub, okUB := cmData["unshown_work_box"].(map[string]any)
	if !okUB {
		t.Fatalf("expected unshown_work_box map, got %+v", cmData)
	}
	if vis, okVis := ub["visible_items"].([]any); !okVis || len(vis) != 1 {
		t.Fatalf("expected exactly 1 visible item in unshown_work_box, got %+v", ub["visible_items"])
	}

	// 3) agency-depth 新增闭环表面仅保留 shared == true
	codeAD, rawAD, docAD := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-agency-depth", "")
	if codeAD != http.StatusOK || docAD["ok"] != true {
		t.Fatalf("agency-depth GET failed: %d %s", codeAD, rawAD)
	}
	for _, leak := range []string{"LEAK_", "sealed_content", "hidden_count", "private_count"} {
		if strings.Contains(rawAD, leak) {
			t.Fatalf("agency-depth closure leaked %q: %s", leak, rawAD)
		}
	}
	adData, _ := docAD["data"].(map[string]any)
	for _, arrKey := range []string{
		"placed_memory_cues",
		"info_environment_curations",
		"future_self_capsules",
		"optional_next_gestures",
		"legacy_tool_endings",
		"gentle_responsibility_reviews",
	} {
		sl, okSl := adData[arrKey].([]any)
		if !okSl || len(sl) != 1 {
			t.Fatalf("expected exactly 1 shared==true entry in %s, got %+v", arrKey, adData[arrKey])
		}
	}

	// 4) common-ground 闭环表面脱敏 + contact_directory is_simulated 明确
	codeCG, rawCG, docCG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-common-ground", "")
	if codeCG != http.StatusOK || docCG["ok"] != true {
		t.Fatalf("common-ground GET failed: %d %s", codeCG, rawCG)
	}
	for _, leak := range []string{"LEAK_", "secret_token", "bot_token", "phone_number", "hidden_count"} {
		if strings.Contains(rawCG, leak) {
			t.Fatalf("common-ground closure leaked %q: %s", leak, rawCG)
		}
	}
	for _, keep := range []string{"周末留半天在家整理书架", "想把旧画册按季节归位", "顺便晒一晒阳台上的靠垫", "傍晚门口那阵小雨", "在末尾加了一段潮声描写", "常用联络号", "码头面包房阿婆"} {
		if !strings.Contains(rawCG, keep) {
			t.Fatalf("common-ground closure lost public item %q: %s", keep, rawCG)
		}
	}
	cgData, _ := docCG["data"].(map[string]any)
	cd, okCD := cgData["contact_directory"].(map[string]any)
	if !okCD {
		t.Fatalf("expected contact_directory map, got %+v", cgData)
	}
	paired, _ := cd["paired_channels"].([]any)
	simRes, _ := cd["simulated_residents"].([]any)
	if len(paired) != 1 || len(simRes) != 1 {
		t.Fatalf("expected 1 paired channel & 1 simulated resident, got paired=%+v sim=%+v", paired, simRes)
	}
	if paired[0].(map[string]any)["is_simulated"] != false {
		t.Fatalf("expected paired channel is_simulated=false, got %+v", paired[0])
	}
	if simRes[0].(map[string]any)["is_simulated"] != true {
		t.Fatalf("expected simulated resident is_simulated=true, got %+v", simRes[0])
	}
}

func TestV02ClosureUnitScrubbers(t *testing.T) {
	if scrubPartnerV02ChatlessReview(nil) != nil {
		t.Fatalf("expected nil chatless review on nil input")
	}
	if scrubPartnerV02UnshownBox(nil) != nil {
		t.Fatalf("expected nil unshown box on nil input")
	}
	scrubPartnerV02AgencyClosure(nil)
	scrubPartnerV02CommonGroundClosure(nil)

	clrOut, ok := scrubPartnerV02ChatlessReview(map[string]any{
		"works_and_versions":     []any{map[string]any{"title_cn": "素描本"}},
		"subject_private_drawer": map[string]any{"item_count": 3, "items": []any{"LEAK_ITEM"}},
		"raw_chat":               []any{"LEAK_RAW"},
	}).(map[string]any)
	if !ok {
		t.Fatalf("expected map result from scrubPartnerV02ChatlessReview")
	}
	if _, hasChat := clrOut["raw_chat"]; hasChat {
		t.Fatalf("expected raw_chat removed")
	}
	if dr, _ := clrOut["subject_private_drawer"].(map[string]any); dr["item_count"] != nil {
		t.Fatalf("expected item_count == nil, got %+v", dr)
	}

	boxOut, ok := scrubPartnerV02UnshownBox(map[string]any{
		"visible_items": []any{
			map[string]any{"title_cn": "好作品", "curation_state": "selected_to_show", "invalidated": false},
			map[string]any{"title_cn": "LEAK_SHELVED", "curation_state": "shelved"},
		},
		"kept":        []any{"LEAK_K"},
		"total_count": 5,
	}).(map[string]any)
	if !ok {
		t.Fatalf("expected map result from scrubPartnerV02UnshownBox")
	}
	if _, hasKept := boxOut["kept"]; hasKept {
		t.Fatalf("expected kept dropped from unshown box")
	}
	if _, hasTotal := boxOut["total_count"]; hasTotal {
		t.Fatalf("expected total_count dropped from unshown box")
	}
	if vi, _ := boxOut["visible_items"].([]any); len(vi) != 1 {
		t.Fatalf("expected 1 visible item, got %+v", vi)
	}
}

func TestV02ClosureWebHTMLDOMAndNodeSyntaxCheck(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	requiredMarkers := []string{
		// 保留原有 0.2 抽屉与容器 ID 不被破坏
		"homeV02AgencyDepthDrawer",
		"homeV02CrossmodalDrawer",
		"homeV02RuntimeMigrationDrawer",
		"v02CommonGroundList",
		"v02RecallProjectionList",
		"v02InquiriesList",
		"v02P12NarrativeList",
		"v02DecayMatrix22List",
		"v02AntipuppetScorecardList",
		// 0.2 完结闭环新增 DOM ID 与关键中文标签
		"v02ChatlessReviewBox",
		"btnV02ToggleChatlessReview",
		"v02ChatlessReviewList",
		"隐去聊天 · 只看生活物证",
		"作品与版本",
		"房间与摆设痕迹",
		"阅读书签",
		"工具与做法",
		"已收尾与待办",
		"已送达共知",
		"v02UnshownBoxPublic",
		"v02UnshownBoxList",
		"v02DualRationaleBox",
		"v02DualRationaleList",
		"v02MissedMomentBox",
		"v02MissedMomentList",
		"btnV02SupplyMissedMoment",
		"补发错过的小事材料",
		"v02AsyncCoauthorBox",
		"btnV02SubmitCoauthor",
		"v02ContactDirectoryBox",
		"v02ContactDirectoryList",
		"街区熟人 · 模拟居民",
		"v02AgencyClosureBox",
		"v02AgencyClosureList",
		"getIdentityName",
		"supply_missed_moment_material",
		"revise_own_decision_rationale",
		"submit_async_coauthor_contribution",
	}
	for _, marker := range requiredMarkers {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected marker %q in web/index.html", marker)
		}
	}

	// 验证新增 HTML 卡片区块绝不含硬编码「千代」或「她」以及 emoji
	emojiRe := regexp.MustCompile(`[\x{1F300}-\x{1FAFF}\x{2600}-\x{27BF}]`)
	for _, blockID := range []string{
		`id="v02DualRationaleBox"`,
		`id="v02MissedMomentBox"`,
		`id="v02AsyncCoauthorBox"`,
		`id="v02ContactDirectoryBox"`,
		`id="v02AgencyClosureBox"`,
		`id="v02UnshownBoxPublic"`,
		`id="v02ChatlessReviewBox"`,
	} {
		idx := strings.Index(html, blockID)
		if idx < 0 {
			t.Fatalf("missing HTML block %s", blockID)
		}
		end := idx + 1200
		if end > len(html) {
			end = len(html)
		}
		snippet := html[idx:end]
		if cut := strings.Index(snippet, "<!-- 抽屉"); cut > 0 {
			snippet = snippet[:cut]
		}
		for _, banned := range []string{"千代", "她"} {
			if strings.Contains(snippet, banned) {
				t.Fatalf("HTML block %s must stay persona-neutral, found %q", blockID, banned)
			}
		}
		if emojiRe.MatchString(snippet) {
			t.Fatalf("HTML block %s must contain zero emojis", blockID)
		}
	}

	// 对 web/index.html 内联 <script> 运行 node --check 语法核验
	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Fatalf("node executable not found for web/index.html script syntax check")
	}

	scriptRe := regexp.MustCompile(`(?s)<script([^>]*)>(.*?)</script>`)
	matches := scriptRe.FindAllStringSubmatch(html, -1)
	if len(matches) == 0 {
		t.Fatalf("expected inline <script> block in web/index.html")
	}
	tmpDir := t.TempDir()
	checked := 0
	for i, m := range matches {
		if strings.Contains(strings.ToLower(m[1]), "src=") {
			continue
		}
		checked++
		jsPath := filepath.Join(tmpDir, "inline_"+strconv.Itoa(i+1)+".js")
		if err := os.WriteFile(jsPath, []byte(m[2]), 0o600); err != nil {
			t.Fatalf("write extracted script: %v", err)
		}
		out, err := exec.Command(nodeBin, "--check", jsPath).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check failed on inline script #%d: %v\n%s", i+1, err, string(out))
		}
	}
	if checked == 0 {
		t.Fatalf("expected at least one inline <script> block without src=")
	}
}
