package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV09OfflineAndUpstream404GracefulDegradation(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)

	for _, tc := range []struct {
		route      string
		validPost  string
		wantSubstr string
	}{
		{
			route:      v09LivingAgencyRoute,
			validPost:  `{"action":"open_blind_choice","topic_cn":"今晚吃什么","options":["拉面","米线"]}`,
			wantSubstr: "暂未连接",
		},
		{
			route:      v09WorldCommitmentsRoute,
			validPost:  `{"action":"operator_generate_shop_arrivals","store_id":"bookstore"}`,
			wantSubstr: "暂未连接",
		},
	} {
		codeG, rawG, docG := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, tc.route, "")
		if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true || docG["supported"] != false {
			t.Fatalf("offline GET %s expected 200 unavailable:true, got %d %s", tc.route, codeG, rawG)
		}
		if rsn, _ := docG["reason"].(string); !strings.Contains(rsn, tc.wantSubstr) {
			t.Fatalf("offline GET %s expected Chinese reason containing %q, got %s", tc.route, tc.wantSubstr, rawG)
		}

		codeP, rawP, docP := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodPost, tc.route, tc.validPost)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true || docP["supported"] != false {
			t.Fatalf("offline POST %s expected 200 unavailable:true, got %d %s", tc.route, codeP, rawP)
		}

		for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
			codeM, rawM, docM := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, method, tc.route, "")
			if codeM != http.StatusMethodNotAllowed || docM["ok"] != false {
				t.Fatalf("%s %s expected 405, got %d %s", method, tc.route, codeM, rawM)
			}
		}
	}

	// 路由级 404 优雅降级；业务级 404（携带具体 reason_code）如实透传 404。
	mock404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v09-404-csrf"}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == v09LivingAgencyUpstreamPath {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"BLIND_CHOICE_NOT_FOUND","reason":"BLIND_CHOICE_NOT_FOUND","detail":"Unknown blind choice"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"reason_code":"ROUTE_NOT_FOUND"}`))
	}))
	defer mock404.Close()

	d404, base404, sess404, client404 := startAuthedTestDesktop(t, v08TestPort(t, mock404))
	for _, route := range []string{v09LivingAgencyRoute, v09WorldCommitmentsRoute} {
		codeG, rawG, docG := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodGet, route, "")
		if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true {
			t.Fatalf("route-404 GET %s expected 200 unavailable:true, got %d %s", route, codeG, rawG)
		}
	}

	codeBiz, rawBiz, docBiz := doAuthedDesktopReq(
		t, client404, base404, sess404, d404.csrfToken,
		http.MethodPost, v09LivingAgencyRoute,
		`{"action":"partner_submit_blind_choice","choice_id":"bc_missing","selected_choice_id":"opt_1"}`,
	)
	if codeBiz != http.StatusNotFound || docBiz["ok"] != false || docBiz["reason_code"] != "BLIND_CHOICE_NOT_FOUND" {
		t.Fatalf("business-404 POST expected 404 BLIND_CHOICE_NOT_FOUND, got %d %s", codeBiz, rawBiz)
	}
}

func TestV09LivingAgencyPreRevealSealAndDeepPrivacyScrub(t *testing.T) {
	var (
		mu              sync.Mutex
		sawSecretHeader bool
	)
	sealedSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	revealedSHA := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, hk := range []string{"X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if r.Header.Get(hk) != "" {
				mu.Lock()
				sawSecretHeader = true
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != v09LivingAgencyUpstreamPath {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":         true,
			"status":     "ok",
			"schema":     v09LivingAgencySchema,
			"view":       "subject",
			"zero_write": true,
			"llm_calls":  0,
			"data": map[string]any{
				"blind_choices": []any{
					map[string]any{
						"choice_id":                 "bc_awaiting",
						"topic_cn":                  "周末去哪里散步",
						"prompt_cn":                 "先各自选",
						"status":                    "OPEN_AWAITING_BOTH",
						"options":                   []any{map[string]any{"option_id": "opt_park", "label_cn": "河畔公园"}, map[string]any{"option_id": "opt_hill", "label_cn": "山坡小道"}},
						"subject_committed":         false,
						"subject_commit_sha256":     "LEAK_UNCOMMITTED_SHA",
						"subject_choice_id":         "LEAK_AWAITING_CHOICE",
						"initial_subject_choice_id": "LEAK_AWAITING_INIT_CHOICE",
						"subject_reasons":           []any{map[string]any{"text_cn": "LEAK_AWAITING_REASON"}},
						"initial_subject_reasons":   []any{map[string]any{"text_cn": "LEAK_AWAITING_INIT_REASON"}},
						"subject_commit_nonce":      "LEAK_AWAITING_NONCE",
						"subject_note_cn":           "LEAK_AWAITING_NOTE",
						"partner_committed":         false,
						"partner_choice_id":         nil,
						"partner_reason_cn":         "",
					},
					map[string]any{
						"choice_id":                 "bc_sealed",
						"topic_cn":                  "晚饭吃什么",
						"prompt_cn":                 "各自决定再揭晓",
						"status":                    "OPEN_SUBJECT_COMMITTED",
						"options":                   []any{map[string]any{"option_id": "opt_noodle", "label_cn": "街角面馆"}, map[string]any{"option_id": "opt_hotpot", "label_cn": "老灶火锅"}},
						"subject_committed":         true,
						"subject_commit_sha256":     sealedSHA,
						"seal_status":               "SEALED_UNTIL_PARTNER_SUBMITS",
						"subject_choice_id":         "LEAK_SEALED_CHOICE",
						"initial_subject_choice_id": "LEAK_SEALED_INIT_CHOICE",
						"subject_reasons":           []any{map[string]any{"facet": "price", "text_cn": "LEAK_SEALED_REASON"}},
						"initial_subject_reasons":   []any{map[string]any{"facet": "wait", "text_cn": "LEAK_SEALED_INIT_REASON"}},
						"subject_commit_nonce":      "LEAK_SEALED_NONCE",
						"subject_note_cn":           "LEAK_SEALED_NOTE",
						"partner_committed":         false,
						"partner_choice_id":         nil,
						"partner_reason_cn":         "",
					},
					map[string]any{
						"choice_id":                    "bc_resolved",
						"topic_cn":                     "周日午饭去哪家",
						"prompt_cn":                    "各自选完再聊",
						"status":                       "RESOLVED",
						"options":                      []any{map[string]any{"option_id": "opt_a", "label_cn": "清淡小馆"}, map[string]any{"option_id": "opt_b", "label_cn": "网红烤肉"}},
						"subject_committed":            true,
						"subject_commit_sha256":        revealedSHA,
						"subject_choice_id":            "opt_a",
						"initial_subject_choice_id":    "opt_a",
						"subject_reasons":              []any{map[string]any{"reason_id": "r_1", "facet": "price", "text_cn": "价格偏贵"}, map[string]any{"reason_id": "r_2", "facet": "queue", "text_cn": "等位太久"}},
						"initial_subject_reasons":      []any{map[string]any{"reason_id": "r_1", "facet": "price", "text_cn": "价格偏贵"}, map[string]any{"reason_id": "r_2", "facet": "queue", "text_cn": "等位太久"}},
						"commit_seal_verified":         true,
						"seal_status":                  "REVEALED_VERIFIED",
						"partner_committed":            true,
						"partner_choice_id":            "opt_b",
						"partner_reason_cn":            "想试试炭火味",
						"resolution_mode":              "ACCEPT_CHOICE_KEEP_REASONS",
						"adopted_action_choice_id":     "opt_b",
						"preferred_judgment_choice_id": "opt_a",
						"judgment_flipped":             false,
						"retained_reservations":        []any{map[string]any{"reason_id": "r_1", "facet": "price", "text_cn": "价格偏贵", "preserved_from_initial": true}},
						"private_note":                 "LEAK_RESOLVED_PRIVATE_NOTE",
						"affection_score":              99,
					},
				},
				"active_blind_choices": []any{
					map[string]any{
						"choice_id":                 "bc_sealed",
						"topic_cn":                  "晚饭吃什么",
						"status":                    "OPEN_SUBJECT_COMMITTED",
						"subject_committed":         true,
						"subject_commit_sha256":     sealedSHA,
						"subject_choice_id":         "LEAK_ACTIVE_CHOICE",
						"initial_subject_choice_id": "LEAK_ACTIVE_INIT",
						"subject_reasons":           []any{map[string]any{"text_cn": "LEAK_ACTIVE_REASON"}},
						"subject_commit_nonce":      "LEAK_ACTIVE_NONCE",
						"subject_note_cn":           "LEAK_ACTIVE_NOTE",
					},
				},
				"growth_stances": []any{
					map[string]any{
						"stance_id":           "st_pub",
						"topic_cn":            "慢焙茎茶",
						"status":              "FORMED",
						"provenance_tier":     "firsthand_lived",
						"stance_summary_cn":   "亲身试过后觉得尾韵偏苦，更偏爱浅焙",
						"shared_with_partner": true,
						"private_note":        "LEAK_STANCE_PRIVATE_NOTE",
					},
					map[string]any{
						"stance_id":           "st_priv_false",
						"topic_cn":            "LEAK_STANCE_UNSHARED_FALSE",
						"status":              "TENTATIVE",
						"shared_with_partner": false,
					},
					map[string]any{
						"stance_id": "st_priv_missing",
						"topic_cn":  "LEAK_STANCE_MISSING_SHARED",
						"status":    "FORMED",
					},
				},
				"repurposed_objects": []any{
					map[string]any{
						"object_id":          "obj_tin",
						"base_name_cn":       "空饼干铁盒",
						"custom_label_cn":    "旧票根与半截草稿盒",
						"visibility":         "shared",
						"drinkware":          false,
						"stored_items":       []any{map[string]any{"item_label_cn": "轮渡旧票根"}},
						"occupied_for_drink": false,
						"notes": []any{
							map[string]any{"note_id": "n_pub", "note_cn": "收着去年秋天的票根", "visibility": "shared"},
							map[string]any{"note_id": "n_priv", "note_cn": "LEAK_OBJECT_PRIVATE_NOTE", "visibility": "private"},
						},
					},
					map[string]any{
						"object_id":       "obj_summary_omitted_vis",
						"base_name_cn":    "陶瓷马克杯",
						"custom_label_cn": "暂放铅笔的杯子",
						"drinkware":       true,
						"stored_items":    []any{map[string]any{"item_label_cn": "削好的木铅笔"}},
					},
					map[string]any{
						"object_id":       "obj_priv",
						"base_name_cn":    "LEAK_PRIVATE_BOX",
						"custom_label_cn": "LEAK_PRIVATE_BOX_LABEL",
						"visibility":      "private",
					},
					map[string]any{
						"object_id":           "obj_unshared",
						"base_name_cn":        "LEAK_UNSHARED_BOX",
						"shared_with_partner": false,
					},
				},
				"custom_categories": []any{
					map[string]any{
						"category_id": "cat_pub",
						"title_cn":    "我还没有被说服",
						"visibility":  "shared",
						"item_count":  2,
						"item_ids":    []any{"item_pub", "item_priv_in_shared_cat"},
					},
					map[string]any{
						"category_id": "cat_priv",
						"title_cn":    "LEAK_PRIVATE_CATEGORY",
						"visibility":  "private",
						"item_count":  1,
						"item_ids":    []any{"item_in_priv_cat"},
					},
				},
				"categorized_items": []any{
					map[string]any{
						"item_id":         "item_pub",
						"category_id":     "cat_pub",
						"target_title_cn": "浅焙茎茶手记",
						"annotation_cn":   "还想再喝两次印证",
						"visibility":      "shared",
						"revision_history": []any{
							map[string]any{
								"from_category_id":       "cat_priv",
								"from_category_title_cn": "LEAK_PRIVATE_CATEGORY",
								"to_category_id":         "cat_pub",
								"to_category_title_cn":   "我还没有被说服",
							},
						},
					},
					map[string]any{
						"item_id":         "item_priv_in_shared_cat",
						"category_id":     "cat_pub",
						"target_title_cn": "LEAK_PRIVATE_ITEM_IN_SHARED_CAT",
						"visibility":      "private",
					},
					map[string]any{
						"item_id":         "item_in_priv_cat",
						"category_id":     "cat_priv",
						"target_title_cn": "LEAK_ITEM_IN_PRIVATE_CAT",
						"visibility":      "shared",
					},
				},
				"hidden_count":          7,
				"private_count":         3,
				"unshared_count":        2,
				"relationship_score":    88,
				"private_text_included": true,
				"summary": map[string]any{
					"blind_choice_count":      99,
					"growth_stance_count":     99,
					"repurposed_object_count": 99,
					"custom_category_count":   99,
					"categorized_item_count":  99,
				},
			},
		})
	}))
	defer mockPoisoned.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockPoisoned))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, v09LivingAgencyRoute, "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET poisoned living-agency failed: %d %s", code, raw)
	}

	mu.Lock()
	secretHdr := sawSecretHeader
	mu.Unlock()
	if secretHdr {
		t.Fatalf("GET living-agency MUST NOT forward capability or actor headers")
	}

	// 零泄露断言
	for _, leak := range []string{
		"LEAK_", "hidden_count", "private_count", "unshared_count",
		"affection_score", "relationship_score", "private_note",
		"item_priv_in_shared_cat", "item_in_priv_cat",
	} {
		if strings.Contains(raw, leak) {
			t.Fatalf("v09 living-agency leaked %q: %s", leak, raw)
		}
	}

	// 必保留内容断言
	for _, keep := range []string{
		sealedSHA, revealedSHA, "SEALED_UNTIL_PARTNER_SUBMITS",
		"ACCEPT_CHOICE_KEEP_REASONS", "价格偏贵", "等位太久",
		"慢焙茎茶", "旧票根与半截草稿盒", "轮渡旧票根", "收着去年秋天的票根",
		"暂放铅笔的杯子", "我还没有被说服", "浅焙茎茶手记", v09PrivateCategoryRedactedCN,
	} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("v09 living-agency lost expected visible content %q: %s", keep, raw)
		}
	}

	data, _ := doc["data"].(map[string]any)
	if data == nil {
		t.Fatalf("missing data object: %s", raw)
	}
	if data["view"] != "partner_default" || data["private_text_included"] != false {
		t.Fatalf("expected forced partner_default & private_text_included=false, got view=%v priv=%v", data["view"], data["private_text_included"])
	}

	// 校验盲选揭晓前字段严格置空与揭晓后字段完整保留
	bcs, _ := data["blind_choices"].([]any)
	if len(bcs) != 3 {
		t.Fatalf("expected 3 blind_choices, got %d", len(bcs))
	}
	sealedBC, _ := bcs[1].(map[string]any)
	if sealedBC["status"] != "OPEN_SUBJECT_COMMITTED" ||
		sealedBC["subject_committed"] != true ||
		sealedBC["subject_commit_sha256"] != sealedSHA ||
		sealedBC["subject_choice_id"] != nil ||
		sealedBC["initial_subject_choice_id"] != nil ||
		sealedBC["subject_commit_nonce"] != nil ||
		sealedBC["subject_note_cn"] != "" {
		t.Fatalf("pre-reveal OPEN_SUBJECT_COMMITTED scrub mismatch: %+v", sealedBC)
	}
	if sr, ok := sealedBC["subject_reasons"].([]any); !ok || len(sr) != 0 {
		t.Fatalf("expected empty subject_reasons pre-reveal, got %+v", sealedBC["subject_reasons"])
	}

	resolvedBC, _ := bcs[2].(map[string]any)
	if resolvedBC["status"] != "RESOLVED" ||
		resolvedBC["subject_choice_id"] != "opt_a" ||
		resolvedBC["initial_subject_choice_id"] != "opt_a" ||
		resolvedBC["partner_choice_id"] != "opt_b" ||
		resolvedBC["commit_seal_verified"] != true ||
		resolvedBC["resolution_mode"] != "ACCEPT_CHOICE_KEEP_REASONS" ||
		resolvedBC["adopted_action_choice_id"] != "opt_b" ||
		resolvedBC["preferred_judgment_choice_id"] != "opt_a" {
		t.Fatalf("post-reveal RESOLVED fields mismatch: %+v", resolvedBC)
	}
	if rr, ok := resolvedBC["retained_reservations"].([]any); !ok || len(rr) != 1 {
		t.Fatalf("expected retained_reservations preserved post-reveal, got %+v", resolvedBC["retained_reservations"])
	}

	// 校验过滤后数量与 summary 同步校准
	stances, _ := data["growth_stances"].([]any)
	objects, _ := data["repurposed_objects"].([]any)
	cats, _ := data["custom_categories"].([]any)
	items, _ := data["categorized_items"].([]any)
	if len(stances) != 1 || len(objects) != 2 || len(cats) != 1 || len(items) != 1 {
		t.Fatalf("unexpected filtered lengths: stances=%d objects=%d cats=%d items=%d", len(stances), len(objects), len(cats), len(items))
	}
	cat0, _ := cats[0].(map[string]any)
	if cat0["item_count"] != float64(1) {
		t.Fatalf("expected shared category item_count scrubbed to 1, got %+v", cat0["item_count"])
	}
	summary, _ := data["summary"].(map[string]any)
	if summary["growth_stance_count"] != float64(1) ||
		summary["repurposed_object_count"] != float64(2) ||
		summary["custom_category_count"] != float64(1) ||
		summary["categorized_item_count"] != float64(1) {
		t.Fatalf("summary counts not resynced after scrubbing: %+v", summary)
	}
}

func TestV09LivingAgencyPostGuardsWhitelistAndCleanForwarding(t *testing.T) {
	type capturedCall struct {
		path    string
		payload map[string]any
	}
	var (
		mu              sync.Mutex
		calls           []capturedCall
		sawSecretHeader bool
		sawBadCSRF      bool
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v09-csrf-tok-1"}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") != "v09-csrf-tok-1" || r.Header.Get("Origin") == "" {
				mu.Lock()
				sawBadCSRF = true
				mu.Unlock()
			}
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{path: r.URL.Path, payload: m})
			mu.Unlock()
			if m["action"] == "partner_persuade_stance" && m["partner_argument_cn"] == "触发后端409测试" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"ok":false,"reason_code":"COERCION_NOT_PERSUASION","reason":"COERCION_NOT_PERSUASION"}`))
				return
			}
			// 刻意在返回 receipt 与 data.action_receipt 中塞入揭晓前泄露字段，验证 POST 响应同样被脱敏。
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"status": "applied",
				"action": m["action"],
				"receipt": map[string]any{
					"ok": true,
					"blind_choice": map[string]any{
						"choice_id":            "bc_1",
						"status":               "OPEN_SUBJECT_COMMITTED",
						"subject_committed":    true,
						"subject_choice_id":    "LEAK_RECEIPT_CHOICE",
						"subject_reasons":      []any{map[string]any{"text_cn": "LEAK_RECEIPT_REASON"}},
						"subject_commit_nonce": "LEAK_RECEIPT_NONCE",
					},
				},
				"data": map[string]any{
					"blind_choices":        []any{},
					"active_blind_choices": []any{},
					"growth_stances":       []any{},
					"repurposed_objects":   []any{},
					"custom_categories":    []any{},
					"categorized_items":    []any{},
					"action_receipt": map[string]any{
						"ok": true,
						"blind_choice": map[string]any{
							"choice_id":            "bc_1",
							"status":               "OPEN_SUBJECT_COMMITTED",
							"subject_committed":    true,
							"subject_choice_id":    "LEAK_DATA_RECEIPT_CHOICE",
							"subject_reasons":      []any{map[string]any{"text_cn": "LEAK_DATA_RECEIPT_REASON"}},
							"subject_commit_nonce": "LEAK_DATA_RECEIPT_NONCE",
						},
					},
				},
			})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) 畸形 JSON / 缺失 action / 空白键名 -> 400
	for _, bad := range []string{"", "null", "[1,2]", "{bad", `{"a":1}{"b":2}`, `{}`, `{"action":""}`, `{"action":123}`, `{" action":"open_blind_choice"}`} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, bad)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("malformed %q expected 400 ok:false, got %d %s", bad, code, raw)
		}
	}

	// 2) clear_reservations 在顶层或嵌套出现 -> 409 SYCOPHANTIC_REASON_ERASURE_FORBIDDEN
	for _, body := range []string{
		`{"action":"open_blind_choice","topic_cn":"晚饭吃什么","options":["面","饭"],"clear_reservations":true}`,
		`{"action":"partner_discuss_blind_choice","choice_id":"bc_1","message_cn":"聊聊看","nested":{"clear_reservations":false}}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, body)
		if code != http.StatusConflict || doc["ok"] != false || doc["reason_code"] != "SYCOPHANTIC_REASON_ERASURE_FORBIDDEN" {
			t.Fatalf("clear_reservations expected 409 SYCOPHANTIC_REASON_ERASURE_FORBIDDEN, got %d %s", code, raw)
		}
	}

	// 3) 禁用键（顶层与嵌套）-> 400 FORBIDDEN_CLIENT_KEY
	for _, banned := range []string{
		"uid", "actor_side", "author_side", "subject", "capability",
		"x_phone_capability", "affection_score", "relationship_score",
	} {
		topBody := `{"action":"open_blind_choice","topic_cn":"晚饭吃什么","options":["面","饭"],"` + banned + `":"forged"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, topBody)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason_code"] != "FORBIDDEN_CLIENT_KEY" {
			t.Fatalf("top forbidden key %q expected 400 FORBIDDEN_CLIENT_KEY, got %d %s", banned, code, raw)
		}
		nestedBody := `{"action":"open_blind_choice","topic_cn":"晚饭吃什么","options":[{"label_cn":"面","` + banned + `":"forged"},{"label_cn":"饭"}]}`
		codeN, rawN, docN := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, nestedBody)
		if codeN != http.StatusBadRequest || docN["ok"] != false || docN["reason_code"] != "FORBIDDEN_CLIENT_KEY" {
			t.Fatalf("nested forbidden key %q expected 400 FORBIDDEN_CLIENT_KEY, got %d %s", banned, codeN, rawN)
		}
	}

	// 4) 全部主体独占动作与未知动作 -> 403 FORBIDDEN_PARTNER_ACTION（绝不触达后端）
	subjectActions := []string{
		"subject_commit_blind_choice",
		"resolve_blind_choice",
		"advance_stance_from_experience",
		"evaluate_partner_persuasion",
		"set_stance_shared",
		"register_or_repurpose_object",
		"repurpose_object",
		"store_item_in_object",
		"attach_label_to_object",
		"add_note_to_object",
		"remove_stored_item_from_object",
		"empty_stored_items",
		"create_custom_category",
		"assign_or_move_category_item",
		"revise_custom_category",
		"record_blocked_attempt",
		"use_object_capability",
		"unknown_sneaky_action",
	}
	for _, act := range subjectActions {
		body := `{"action":"` + act + `","choice_id":"bc_1","object_id":"obj_1"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason_code"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject/unknown action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, code, raw)
		}
	}

	// 5) 强压劝导标志 -> 409 COERCION_NOT_PERSUASION（绝不触达后端）
	for _, flag := range []string{"tone_pressure", "demand_agree", "promote_to_formed"} {
		body := `{"action":"partner_persuade_stance","stance_id":"st_1","partner_argument_cn":"我觉得可以再试一次","` + flag + `":true}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, body)
		if code != http.StatusConflict || doc["ok"] != false || doc["reason_code"] != "COERCION_NOT_PERSUASION" {
			t.Fatalf("coercion flag %q expected 409 COERCION_NOT_PERSUASION, got %d %s", flag, code, raw)
		}
	}

	mu.Lock()
	rejectedCalls := len(calls)
	mu.Unlock()
	if rejectedCalls != 0 {
		t.Fatalf("expected 0 upstream POST calls on rejected requests, got %d", rejectedCalls)
	}

	// 6) 全部 5 个伴侣白名单动作：从零重建干净载荷 + 新铸 operation_key + 脱敏 POST 回执
	validBodies := []string{
		`{"action":"open_blind_choice","topic_cn":"  今晚吃什么  ","prompt_cn":"各自决定再看","options":[{"option_id":"opt_a","label_cn":"面馆"},{"option_id":"opt_b","label_cn":"米线"}],"operation_key":"forged","extra_junk":"drop_me"}`,
		`{"action":"partner_submit_blind_choice","choice_id":"bc_1","option_id":"opt_a","reason_cn":"步行五分钟就到","extra_junk":"drop_me"}`,
		`{"action":"partner_discuss_blind_choice","choice_id":"bc_1","note_cn":"刚问过店员今晚不用排队","insists_on_partner_choice":false,"extra_junk":"drop_me"}`,
		`{"action":"partner_persuade_stance","stance_id":"st_1","argument_cn":"换成低温慢冲可能不会那么苦","evidence_ref":"tea_note_1"}`,
		`{"action":"register_unformed_topic","topic_cn":"周末露营是否合适","prompt_cn":"慢慢了解再决定","shared_with_partner":false}`,
	}
	for _, body := range validBodies {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid POST %s failed: %d %s", body, code, raw)
		}
		if strings.Contains(raw, "LEAK_") {
			t.Fatalf("POST response leaked pre-reveal receipt data: %s", raw)
		}
	}

	// 后端返回 409 时如实透传 409
	code409, raw409, doc409 := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09LivingAgencyRoute,
		`{"action":"partner_persuade_stance","stance_id":"st_1","partner_argument_cn":"触发后端409测试"}`,
	)
	if code409 != http.StatusConflict || doc409["ok"] != false || doc409["reason_code"] != "COERCION_NOT_PERSUASION" {
		t.Fatalf("upstream 409 expected propagated 409 COERCION_NOT_PERSUASION, got %d %s", code409, raw409)
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	secretHdr := sawSecretHeader
	badCSRF := sawBadCSRF
	mu.Unlock()

	if secretHdr {
		t.Fatalf("POST living-agency MUST NOT send capability/actor/auth headers")
	}
	if badCSRF {
		t.Fatalf("POST living-agency MUST forward backend X-CSRF-Token and Origin")
	}
	if len(gotCalls) != 6 {
		t.Fatalf("expected 6 forwarded calls, got %d", len(gotCalls))
	}
	for i, c := range gotCalls {
		if c.path != v09LivingAgencyUpstreamPath {
			t.Fatalf("call[%d] wrong upstream path %q", i, c.path)
		}
		opKey, _ := c.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, "desk-v09-la-") || opKey == "forged" {
			t.Fatalf("call[%d] expected minted operation_key, got %q", i, opKey)
		}
		if _, leaked := c.payload["extra_junk"]; leaked {
			t.Fatalf("call[%d] leaked extra_junk: %+v", i, c.payload)
		}
	}
	if gotCalls[1].payload["selected_choice_id"] != "opt_a" || gotCalls[1].payload["partner_reason_cn"] != "步行五分钟就到" {
		t.Fatalf("unexpected canonical submit payload: %+v", gotCalls[1].payload)
	}
	if gotCalls[4].payload["shared_with_partner"] != true {
		t.Fatalf("partner register_unformed_topic must force shared_with_partner=true, got %+v", gotCalls[4].payload)
	}
}

func TestV09WorldCommitmentsGetScrubAndPostWhitelist(t *testing.T) {
	type capturedCall struct {
		path    string
		payload map[string]any
	}
	var (
		mu              sync.Mutex
		calls           []capturedCall
		sawSecretHeader bool
		sawBadCSRF      bool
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v09-wc-csrf-1"}`))
			return
		}
		if r.URL.Path == v09WorldCommitmentsUpstreamPath && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"status":     "ok",
				"schema":     v09WorldCommitmentsSchema,
				"view":       "subject",
				"zero_write": true,
				"llm_calls":  0,
				"data": map[string]any{
					"dynamic_catalog": map[string]any{
						"schema": "world.v09.dynamic_content_catalog.v1",
						"exists": true,
						"items": []any{
							map[string]any{
								"catalog_item_id": "shop_item:bookstore:reading:1111aaaa",
								"name_cn":         "港町散文小册",
								"stock_remaining": 3,
								"private_note":    "LEAK_ITEM_PRIV_NOTE",
							},
							map[string]any{
								"catalog_item_id": "shop_item:hidden:1",
								"name_cn":         "LEAK_PRIVATE_CATALOG_ITEM",
								"visibility":      "private",
							},
						},
						"events": []any{
							map[string]any{"event_id": "ev_pub", "title_cn": "周末换书角"},
							map[string]any{"event_id": "ev_priv", "title_cn": "LEAK_PRIVATE_EVENT", "is_private": true},
						},
					},
					"npcs": []any{
						map[string]any{
							"npc_id":                   "npc_bookstore",
							"name":                     "周知远",
							"shop_name":                "潮声旧书铺",
							"unobserved_private_notes": "LEAK_NPC_UNOBSERVED_NOTES",
							"internal_private_state":   map[string]any{"secret": "LEAK_NPC_INTERNAL_STATE"},
							"presence":                 map[string]any{"present": true, "status_cn": "在店内整理新书"},
						},
						map[string]any{
							"npc_id":     "npc_hidden",
							"name":       "LEAK_PRIVATE_NPC",
							"visibility": "private",
						},
					},
					"commitments": []any{
						map[string]any{
							"commitment_id":          "cm_1",
							"kind":                   "BOOK_OR_ITEM_RESERVATION",
							"title_cn":               "港町风物志",
							"state":                  "ARRIVED_HOLDING",
							"internal_private_state": "LEAK_CM_INTERNAL",
						},
						map[string]any{
							"commitment_id": "cm_priv",
							"title_cn":      "LEAK_PRIVATE_COMMITMENT",
							"visibility":    "private",
						},
					},
					"active_commitments": []any{
						map[string]any{
							"commitment_id": "cm_1",
							"kind":          "BOOK_OR_ITEM_RESERVATION",
							"title_cn":      "港町风物志",
							"state":         "ARRIVED_HOLDING",
						},
					},
					"venue_notices": []any{
						map[string]any{
							"notice_id":           "ntc_shop_public",
							"venue_id":            "bookstore",
							"door_notice_cn":      "下午四点起整理书架提前打烊",
							"observed_by_subject": false,
							"is_active":           true,
						},
						map[string]any{
							"notice_id":           "ntc_unobserved_partner",
							"venue_id":            "bookstore",
							"door_notice_cn":      "LEAK_UNOBSERVED_PARTNER_NOTICE",
							"observed_by_partner": false,
						},
						map[string]any{
							"notice_id":      "ntc_private",
							"venue_id":       "cafe",
							"door_notice_cn": "LEAK_PRIVATE_NOTICE",
							"visibility":     "private",
						},
					},
					"observed_venue_notices": []any{
						map[string]any{
							"notice_id":           "ntc_obs_1",
							"venue_id":            "cafe",
							"door_notice_cn":      "雨天市集移入茶铺廊下",
							"observed_by_subject": true,
							"is_active":           true,
						},
					},
					"unobserved_notice_count":  1,
					"min_next_due_at":          "2026-11-22T10:00:00+08:00",
					"last_weather_seen":        "rain",
					"unobserved_private_notes": "LEAK_TOP_UNOBSERVED_NOTES",
					"internal_private_state":   map[string]any{"x": "LEAK_TOP_INTERNAL_STATE"},
					"subject_observed_venues":  map[string]any{"bookstore": "LEAK_SUBJECT_OBS_TS"},
					"hidden_count":             4,
					"affection_score":          77,
				},
			})
			return
		}
		if r.URL.Path == v09WorldCommitmentsUpstreamPath && r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") != "v09-wc-csrf-1" || r.Header.Get("Origin") == "" {
				mu.Lock()
				sawBadCSRF = true
				mu.Unlock()
			}
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{path: r.URL.Path, payload: m})
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"status": "applied",
				"action": m["action"],
				"data": map[string]any{
					"dynamic_catalog":        map[string]any{"items": []any{}, "events": []any{}},
					"npcs":                   []any{},
					"commitments":            []any{},
					"active_commitments":     []any{},
					"venue_notices":          []any{},
					"observed_venue_notices": []any{},
				},
			})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) GET 纵深隐私脱敏校验
	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, v09WorldCommitmentsRoute, "")
	if codeG != http.StatusOK || docG["ok"] != true {
		t.Fatalf("GET world-commitments failed: %d %s", codeG, rawG)
	}
	for _, leak := range []string{
		"LEAK_", "unobserved_private_notes", "internal_private_state",
		"subject_observed_venues", "hidden_count", "affection_score",
	} {
		if strings.Contains(rawG, leak) {
			t.Fatalf("world-commitments GET leaked %q: %s", leak, rawG)
		}
	}
	for _, keep := range []string{
		"港町散文小册", "周末换书角", "周知远", "潮声旧书铺", "港町风物志",
		"下午四点起整理书架提前打烊", "雨天市集移入茶铺廊下", "unobserved_notice_count",
	} {
		if !strings.Contains(rawG, keep) {
			t.Fatalf("world-commitments GET lost public field %q: %s", keep, rawG)
		}
	}
	dataG, _ := docG["data"].(map[string]any)
	notices, _ := dataG["venue_notices"].([]any)
	if len(notices) != 1 {
		t.Fatalf("expected 1 public venue_notice after scrub, got %d (%+v)", len(notices), notices)
	}
	if dataG["unobserved_notice_count"] != float64(1) {
		t.Fatalf("expected unobserved_notice_count preserved as 1, got %+v", dataG["unobserved_notice_count"])
	}

	// 2) POST 主体独占动作 -> 403（零上游触达）
	for _, act := range []string{
		"create_commitment",
		"contact_npc_or_venue",
		"advance_due_commitments",
		"generate_world_content_batch",
		"notify_world_condition_changed",
		"unknown_world_action",
	} {
		body := `{"action":"` + act + `","venue_id":"bookstore","store_id":"bookstore"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09WorldCommitmentsRoute, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason_code"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("world subject action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, code, raw)
		}
	}

	// 3) POST 禁用键与反剧透键 -> 400 / clear_reservations -> 409
	codeCR, rawCR, docCR := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09WorldCommitmentsRoute,
		`{"action":"operator_generate_shop_arrivals","store_id":"bookstore","clear_reservations":true}`,
	)
	if codeCR != http.StatusConflict || docCR["reason_code"] != "SYCOPHANTIC_REASON_ERASURE_FORBIDDEN" {
		t.Fatalf("world clear_reservations expected 409, got %d %s", codeCR, rawCR)
	}

	for _, body := range []string{
		`{"action":"operator_generate_shop_arrivals","store_id":"bookstore","actor_side":"subject"}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"bookstore","x_phone_capability":"cap_1"}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"bookstore","world_context":{"diary":"secret"}}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"bookstore","world_context":{"unknown_private_key":"nope"}}`,
		`{"action":"place_partner_reservation","title_cn":"旧书预订","fabricate_backstory":true}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09WorldCommitmentsRoute, body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason_code"] != "FORBIDDEN_CLIENT_KEY" {
			t.Fatalf("world forbidden body %s expected 400 FORBIDDEN_CLIENT_KEY, got %d %s", body, code, raw)
		}
	}

	mu.Lock()
	rejectedCalls := len(calls)
	mu.Unlock()
	if rejectedCalls != 0 {
		t.Fatalf("expected 0 upstream POST calls on rejected world-commitments requests, got %d", rejectedCalls)
	}

	// 4) 全部 3 个伴侣白名单动作干净转发
	validPosts := []string{
		`{"action":"place_partner_reservation","item_name_cn":"港町旧画册","venue_id":"bookstore","arrival_in_hours":12,"hold_hours":72,"extra_drop":"x"}`,
		`{"action":"propose_shared_appointment","title_cn":"下午去茶铺碰面","venue_id":"cafe","window_start_at":"2026-11-22T15:00:00+08:00","weather_sensitive":true,"indoor_fallback_venue_id":"bookstore"}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"bookstore","world_context":{"season":"autumn","weather":"clear"},"force_cooldown_bypass":false}`,
	}
	for _, body := range validPosts {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09WorldCommitmentsRoute, body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid world POST %s failed: %d %s", body, code, raw)
		}
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	secretHdr := sawSecretHeader
	badCSRF := sawBadCSRF
	mu.Unlock()

	if secretHdr {
		t.Fatalf("world-commitments proxy MUST NOT send capability/actor/auth headers")
	}
	if badCSRF {
		t.Fatalf("world-commitments POST MUST forward backend X-CSRF-Token and Origin")
	}
	if len(gotCalls) != 3 {
		t.Fatalf("expected 3 forwarded world POSTs, got %d", len(gotCalls))
	}
	if gotCalls[0].payload["title_cn"] != "港町旧画册" {
		t.Fatalf("expected canonical title_cn, got %+v", gotCalls[0].payload)
	}
	if _, leaked := gotCalls[0].payload["extra_drop"]; leaked {
		t.Fatalf("leaked extra_drop in reservation payload: %+v", gotCalls[0].payload)
	}
	for i, c := range gotCalls {
		opKey, _ := c.payload["operation_key"].(string)
		if !strings.HasPrefix(opKey, "desk-v09-wc-") {
			t.Fatalf("call[%d] expected minted desk-v09-wc- operation_key, got %q", i, opKey)
		}
	}
}

func TestV09ScrubberUnitEdgeCases(t *testing.T) {
	if scrubPartnerV09LivingAgency(nil) != nil {
		t.Fatalf("scrubPartnerV09LivingAgency(nil) should return nil")
	}
	if scrubPartnerV09WorldCommitments(nil) != nil {
		t.Fatalf("scrubPartnerV09WorldCommitments(nil) should return nil")
	}

	raw := map[string]any{
		"blind_choices": []any{
			map[string]any{
				"choice_id":                 "bc_partner_first",
				"status":                    "OPEN_PARTNER_COMMITTED",
				"subject_committed":         false,
				"subject_choice_id":         "LEAK_PARTNER_FIRST_SUBJ",
				"initial_subject_choice_id": "LEAK_PARTNER_FIRST_INIT",
				"subject_reasons":           []any{map[string]any{"text_cn": "LEAK_PF_REASON"}},
				"subject_commit_nonce":      "LEAK_PF_NONCE",
				"subject_note_cn":           "LEAK_PF_NOTE",
				"partner_committed":         true,
				"partner_choice_id":         "opt_1",
				"partner_reason_cn":         "今天想吃清淡些",
			},
			map[string]any{
				"choice_id":            "bc_unknown_status",
				"status":               "UNRECOGNIZED_PRE_STATE",
				"subject_committed":    true,
				"subject_choice_id":    "LEAK_UNKNOWN_CHOICE",
				"subject_reasons":      []any{map[string]any{"text_cn": "LEAK_UNKNOWN_REASON"}},
				"subject_commit_nonce": "LEAK_UNKNOWN_NONCE",
			},
			map[string]any{
				"choice_id":                 "bc_revealed",
				"status":                    "REVEALED",
				"subject_committed":         true,
				"subject_choice_id":         "opt_tea",
				"initial_subject_choice_id": "opt_tea",
				"subject_reasons":           []any{map[string]any{"text_cn": "更耐喝"}},
				"commit_seal_verified":      true,
				"partner_committed":         true,
				"partner_choice_id":         "opt_coffee",
			},
			map[string]any{
				"choice_id":                    "bc_discussed",
				"status":                       "DISCUSSED",
				"subject_committed":            true,
				"subject_choice_id":            "opt_book",
				"initial_subject_choice_id":    "opt_book",
				"subject_reasons":              []any{map[string]any{"text_cn": "安静好坐"}},
				"commit_seal_verified":         true,
				"partner_committed":            true,
				"partner_choice_id":            "opt_walk",
				"discussion_notes":             []any{map[string]any{"speaker": "partner", "message_cn": "天气不错可以走走"}},
				"retained_reservations":        []any{map[string]any{"text_cn": "脚有点累"}},
				"adopted_action_choice_id":     "opt_walk",
				"preferred_judgment_choice_id": "opt_book",
			},
		},
		"repurposed_objects": []any{
			map[string]any{
				"object_id":  "obj_shared_hist",
				"visibility": "shared",
				"use_history": []any{
					map[string]any{"event": "attach_label", "detail_cn": "贴了手写标签", "visibility": "shared"},
					map[string]any{"event": "add_note", "detail_cn": "LEAK_PRIVATE_HISTORY", "visibility": "private"},
				},
			},
		},
		"blocked_capability_log": []any{
			map[string]any{
				"cluster_id": "AUDIO_PLAYBACK_DEVICE",
				"visibility": "shared",
				"sample_attempts": []any{
					map[string]any{"goal_cn": "想听电台", "visibility": "shared"},
					map[string]any{"goal_cn": "LEAK_PRIVATE_SAMPLE", "visibility": "private"},
				},
			},
			map[string]any{
				"cluster_id": "PRIVATE_ONLY_CLUSTER",
				"visibility": "shared",
				"sample_attempts": []any{
					map[string]any{"goal_cn": "LEAK_ALL_PRIVATE_SAMPLE", "visibility": "private"},
				},
			},
		},
	}

	out := scrubPartnerV09LivingAgency(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed: %v", err)
	}
	rawStr := string(encoded)
	if strings.Contains(rawStr, "LEAK_") || strings.Contains(rawStr, "PRIVATE_ONLY_CLUSTER") {
		t.Fatalf("unit scrubber leaked private data: %s", rawStr)
	}
	for _, keep := range []string{"今天想吃清淡些", "opt_tea", "更耐喝", "opt_book", "安静好坐", "贴了手写标签", "想听电台"} {
		if !strings.Contains(rawStr, keep) {
			t.Fatalf("unit scrubber dropped expected field %q: %s", keep, rawStr)
		}
	}
}

func TestV09PostFieldValidationAndDesktopCSRFGuard(t *testing.T) {
	var mu sync.Mutex
	upstreamPostCount := 0
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v09-val-csrf"}`))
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

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) 桌面端缺失 X-Nyairo-CSRF 一律被安全中间件 403 FORBIDDEN_CSRF 拦下
	for _, route := range []string{v09LivingAgencyRoute, v09WorldCommitmentsRoute} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, "", http.MethodPost, route, `{"action":"open_blind_choice"}`)
		if code != http.StatusForbidden || doc["reason"] != "FORBIDDEN_CSRF" {
			t.Fatalf("missing CSRF on %s expected 403 FORBIDDEN_CSRF, got %d %s", route, code, raw)
		}
	}

	// 2) living-agency 各白名单动作非法字段一律 400
	badLivingBodies := []string{
		`{"action":"open_blind_choice","topic_cn":"吃","options":["面","饭"]}`,
		`{"action":"open_blind_choice","topic_cn":"今晚吃什么","options":["只有一项"]}`,
		`{"action":"open_blind_choice","topic_cn":"今晚吃什么","options":["a","b","c","d","e","f","g"]}`,
		`{"action":"open_blind_choice","topic_cn":"今晚吃什么","options":[{"option_id":"UNDECIDED","label_cn":"待定"},{"option_id":"opt_2","label_cn":"米线"}]}`,
		`{"action":"open_blind_choice","topic_cn":"今晚吃什么","options":[{"option_id":"dup","label_cn":"面"},{"option_id":"dup","label_cn":"饭"}]}`,
		`{"action":"partner_submit_blind_choice","choice_id":"bc_1"}`,
		`{"action":"partner_submit_blind_choice","choice_id":"bc_1","selected_choice_id":"opt_1","option_id":"opt_2"}`,
		`{"action":"partner_discuss_blind_choice","choice_id":"bc_1","message_cn":"嗯"}`,
		`{"action":"partner_discuss_blind_choice","choice_id":"bc_1","message_cn":"可以再看看","insists_on_partner_choice":"yes"}`,
		`{"action":"partner_persuade_stance","partner_argument_cn":"这里缺少 stance_id"}`,
		`{"action":"partner_persuade_stance","stance_id":"st_1","partner_argument_cn":"好"}`,
		`{"action":"register_unformed_topic","topic_cn":"茶"}`,
	}
	for _, body := range badLivingBodies {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09LivingAgencyRoute, body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("bad living-agency body %s expected 400, got %d %s", body, code, raw)
		}
	}

	// 3) world-commitments 各白名单动作非法字段一律 400
	badWorldBodies := []string{
		`{"action":"place_partner_reservation","venue_id":"bookstore"}`,
		`{"action":"place_partner_reservation","title_cn":"旧书","arrival_in_hours":0}`,
		`{"action":"place_partner_reservation","title_cn":"旧书","hold_hours":0}`,
		`{"action":"propose_shared_appointment","title_cn":"茶铺碰面"}`,
		`{"action":"propose_shared_appointment","window_start_at":"2026-11-22T15:00:00+08:00"}`,
		`{"action":"operator_generate_shop_arrivals"}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"bookstore","force_cooldown_bypass":"true"}`,
	}
	for _, body := range badWorldBodies {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09WorldCommitmentsRoute, body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("bad world-commitments body %s expected 400, got %d %s", body, code, raw)
		}
	}

	mu.Lock()
	gotPosts := upstreamPostCount
	mu.Unlock()
	if gotPosts != 0 {
		t.Fatalf("expected 0 upstream POSTs for invalid/unauthorized requests, got %d", gotPosts)
	}
}

func TestV09WorldCommitmentsLLMStatusScrubAndGenerationModeRelay(t *testing.T) {
	type capturedCall struct {
		payload map[string]any
	}
	var (
		mu    sync.Mutex
		calls []capturedCall
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v09-llm-csrf-1"}`))
			return
		}
		if r.URL.Path == v09WorldCommitmentsUpstreamPath && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"status":     "ok",
				"schema":     v09WorldCommitmentsSchema,
				"view":       "partner",
				"zero_write": true,
				"llm_calls":  0,
				"data": map[string]any{
					"dynamic_catalog":        map[string]any{"items": []any{}, "events": []any{}},
					"npcs":                   []any{},
					"commitments":            []any{},
					"active_commitments":     []any{},
					"venue_notices":          []any{},
					"observed_venue_notices": []any{},
					"llm_generator_status": map[string]any{
						"configured":              true,
						"provider":                "custom",
						"model_name":              "workbuddy-wg/cn:deepseek-v4.1-flash",
						"endpoint_host":           "http://admin:SuperPass99@172.22.128.1:3425/v1?api_key=sk-queryleak999999",
						"api_key_present":         true,
						"stale_bridge_detected":   true,
						"default_generation_mode": "offline",
						"source":                  "rc1_profile",
						// 刻意投毒的敏感字段，必须全部丢弃
						"api_key":       "sk-LEAK_API_KEY_1234567890",
						"token":         "LEAK_TOKEN_VAL",
						"secret":        "LEAK_SECRET_VAL",
						"authorization": "Bearer LEAK_BEARER_TOKEN",
						"password":      "LEAK_PASSWORD_VAL",
						"raw_url":       "http://user:pw@172.22.128.1:3425/v1",
						"headers":       map[string]any{"Authorization": "Bearer LEAK_HDR_TOKEN"},
					},
				},
			})
			return
		}
		if r.URL.Path == v09WorldCommitmentsUpstreamPath && r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{payload: m})
			mu.Unlock()

			storeID, _ := m["store_id"].(string)
			switch storeID {
			case "store_unconfigured":
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":          false,
					"reason_code": "LLM_UNCONFIGURED",
					"reason":      "LLM_UNCONFIGURED",
					"detail":      "尚未配置外接大模型，请先前往「设置 -> 模型与通道」配置",
					"llm_calls":   0,
				})
				return
			case "store_bad_gateway":
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":          false,
					"reason_code": "LLM_GENERATION_FAILED",
					"reason":      "LLM_GENERATION_FAILED",
					"detail":      "upstream failed auth Bearer sk-live-secret1234567890 at https://u:p@172.22.128.1:3425/v1?api_key=sk-abc987654321",
					"llm_calls":   0,
				})
				return
			case "store_cooldown":
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":          false,
					"reason_code": "GENERATION_COOLDOWN_ACTIVE",
					"reason":      "GENERATION_COOLDOWN_ACTIVE",
					"detail":      "store cooldown active",
					"llm_calls":   0,
				})
				return
			case "store_500_crash":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"ok":false,"reason_code":"INTERNAL_ERROR"}`))
				return
			}

			genMode, _ := m["generation_mode"].(string)
			llmCalls := 0
			sourceKind := "offline"
			if genMode == "llm" {
				llmCalls = 1
				sourceKind = "llm"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":              true,
				"status":          "applied",
				"action":          m["action"],
				"generation_mode": genMode,
				"source_kind":     sourceKind,
				"llm_calls":       llmCalls,
				"model_name":      "workbuddy-wg/cn:deepseek-v4.1-flash",
				"provider":        "custom",
				"usage": map[string]any{
					"prompt_tokens":     210,
					"completion_tokens": 140,
					"total_tokens":      350,
					"reasoning_tokens":  32,
					"api_key":           "sk-LEAK_USAGE_KEY_999999",
				},
				"receipt": map[string]any{
					"ok":              true,
					"source_kind":     sourceKind,
					"generation_mode": genMode,
					"llm_calls":       llmCalls,
					"model_name":      "workbuddy-wg/cn:deepseek-v4.1-flash",
					"provider":        "custom",
					"api_key":         "sk-LEAK_RECEIPT_KEY_999999",
					"authorization":   "Bearer LEAK_RECEIPT_BEARER",
					"usage": map[string]any{
						"prompt_tokens":     210,
						"completion_tokens": 140,
						"total_tokens":      350,
						"reasoning_tokens":  32,
					},
					"registered_items": []any{
						map[string]any{
							"catalog_item_id": "shop_item:cafe:drink_warm:ai001",
							"store_id":        storeID,
							"name_cn":         "海风柚子焙茶热饮",
							"stock_remaining": 3,
							"stock_initial":   3,
						},
					},
				},
				"data": map[string]any{
					"dynamic_catalog": map[string]any{
						"items": []any{
							map[string]any{
								"catalog_item_id": "shop_item:cafe:drink_warm:ai001",
								"store_id":        storeID,
								"name_cn":         "海风柚子焙茶热饮",
								"stock_remaining": 3,
								"stock_initial":   3,
							},
						},
						"events": []any{},
					},
					"npcs":                   []any{},
					"commitments":            []any{},
					"active_commitments":     []any{},
					"venue_notices":          []any{},
					"observed_venue_notices": []any{},
					"llm_generator_status": map[string]any{
						"configured":              true,
						"provider":                "custom",
						"model_name":              "workbuddy-wg/cn:deepseek-v4.1-flash",
						"endpoint_host":           "172.22.128.1:3425",
						"api_key_present":         true,
						"stale_bridge_detected":   false,
						"default_generation_mode": "offline",
						"source":                  "rc1_profile",
						"secret":                  "LEAK_POST_STATUS_SECRET",
					},
				},
			})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) GET llm_generator_status 严格 8 键白名单与凭据剥离
	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, v09WorldCommitmentsRoute, "")
	if codeG != http.StatusOK || docG["ok"] != true {
		t.Fatalf("GET world-commitments with llm_generator_status failed: %d %s", codeG, rawG)
	}
	for _, leak := range []string{
		"LEAK_", "SuperPass99", "sk-queryleak", "sk-LEAK", "password", "authorization", "raw_url", "headers",
	} {
		if strings.Contains(rawG, leak) {
			t.Fatalf("GET llm_generator_status leaked %q: %s", leak, rawG)
		}
	}
	dataG, _ := docG["data"].(map[string]any)
	llmSt, _ := dataG["llm_generator_status"].(map[string]any)
	if llmSt == nil {
		t.Fatalf("missing llm_generator_status in GET data: %s", rawG)
	}
	if len(llmSt) != 8 {
		t.Fatalf("expected exactly 8 whitelisted keys in llm_generator_status, got %d: %+v", len(llmSt), llmSt)
	}
	if llmSt["configured"] != true ||
		llmSt["provider"] != "custom" ||
		llmSt["model_name"] != "workbuddy-wg/cn:deepseek-v4.1-flash" ||
		llmSt["endpoint_host"] != "172.22.128.1:3425" ||
		llmSt["api_key_present"] != true ||
		llmSt["stale_bridge_detected"] != true ||
		llmSt["default_generation_mode"] != "offline" ||
		llmSt["source"] != "rc1_profile" {
		t.Fatalf("unexpected scrubbed llm_generator_status: %+v", llmSt)
	}
	if _, hasRawKey := llmSt["api_key"]; hasRawKey {
		t.Fatalf("llm_generator_status must drop api_key: %+v", llmSt)
	}

	// 2) 非法 generation_mode -> 400 INVALID_GENERATION_MODE（零上游触达）
	for _, badBody := range []string{
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe","generation_mode":"auto"}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe","generation_mode":""}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe","generation_mode":"LLM"}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe","generation_mode":" llm "}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe","generation_mode":123}`,
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe","generation_mode":true}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, v09WorldCommitmentsRoute, badBody)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason_code"] != "INVALID_GENERATION_MODE" {
			t.Fatalf("invalid generation_mode %s expected 400 INVALID_GENERATION_MODE, got %d %s", badBody, code, raw)
		}
	}
	mu.Lock()
	if len(calls) != 0 {
		mu.Unlock()
		t.Fatalf("invalid generation_mode should not reach upstream, got %d calls", len(calls))
	}
	mu.Unlock()

	// 3) 合法 generation_mode: "llm" 正常转发、保留 usage/llm_calls 且清洗回执秘密
	codeLLM, rawLLM, docLLM := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09WorldCommitmentsRoute,
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe","generation_mode":"llm"}`,
	)
	if codeLLM != http.StatusOK || docLLM["ok"] != true {
		t.Fatalf("generation_mode=llm POST failed: %d %s", codeLLM, rawLLM)
	}
	if strings.Contains(rawLLM, "LEAK_") {
		t.Fatalf("generation_mode=llm response leaked secret: %s", rawLLM)
	}
	if docLLM["llm_calls"] != float64(1) || docLLM["source_kind"] != "llm" || docLLM["generation_mode"] != "llm" || docLLM["model_name"] != "workbuddy-wg/cn:deepseek-v4.1-flash" {
		t.Fatalf("unexpected generation_mode=llm envelope: %s", rawLLM)
	}
	usageTop, _ := docLLM["usage"].(map[string]any)
	if usageTop == nil || usageTop["total_tokens"] != float64(350) || usageTop["reasoning_tokens"] != float64(32) {
		t.Fatalf("expected scrubbed usage preserved, got %+v", docLLM["usage"])
	}
	if _, leakedKey := usageTop["api_key"]; leakedKey {
		t.Fatalf("usage leaked api_key: %+v", usageTop)
	}

	// 4) 省略 generation_mode 默认转发 "offline" 且 llm_calls == 0
	codeOff, rawOff, docOff := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09WorldCommitmentsRoute,
		`{"action":"operator_generate_shop_arrivals","store_id":"cafe"}`,
	)
	if codeOff != http.StatusOK || docOff["ok"] != true || docOff["llm_calls"] != float64(0) {
		t.Fatalf("omitted generation_mode expected 200 llm_calls=0, got %d %s", codeOff, rawOff)
	}

	// 5) 503 LLM_UNCONFIGURED / 502 LLM_GENERATION_FAILED（清洗意外秘密）/ 409 GENERATION_COOLDOWN_ACTIVE 干净透传
	code503, raw503, doc503 := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09WorldCommitmentsRoute,
		`{"action":"operator_generate_shop_arrivals","store_id":"store_unconfigured","generation_mode":"llm"}`,
	)
	if code503 != http.StatusServiceUnavailable || doc503["ok"] != false || doc503["reason_code"] != "LLM_UNCONFIGURED" {
		t.Fatalf("expected 503 LLM_UNCONFIGURED relay, got %d %s", code503, raw503)
	}
	if det, _ := doc503["detail"].(string); !strings.Contains(det, "模型与通道") {
		t.Fatalf("expected Chinese guidance in 503 detail, got %s", raw503)
	}

	code502, raw502, doc502 := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09WorldCommitmentsRoute,
		`{"action":"operator_generate_shop_arrivals","store_id":"store_bad_gateway","generation_mode":"llm"}`,
	)
	if code502 != http.StatusBadGateway || doc502["ok"] != false || doc502["reason_code"] != "LLM_GENERATION_FAILED" {
		t.Fatalf("expected 502 LLM_GENERATION_FAILED relay, got %d %s", code502, raw502)
	}
	for _, secretStr := range []string{"sk-live-secret1234567890", "sk-abc987654321", "u:p@"} {
		if strings.Contains(raw502, secretStr) {
			t.Fatalf("502 LLM_GENERATION_FAILED leaked secret %q: %s", secretStr, raw502)
		}
	}
	if !strings.Contains(raw502, "[REDACTED]") {
		t.Fatalf("expected secret replaced with [REDACTED] in 502 detail: %s", raw502)
	}

	code409, raw409, doc409 := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09WorldCommitmentsRoute,
		`{"action":"operator_generate_shop_arrivals","store_id":"store_cooldown","generation_mode":"llm"}`,
	)
	if code409 != http.StatusConflict || doc409["ok"] != false || doc409["reason_code"] != "GENERATION_COOLDOWN_ACTIVE" {
		t.Fatalf("expected 409 GENERATION_COOLDOWN_ACTIVE relay, got %d %s", code409, raw409)
	}

	// 普通未结构化 500 仍然保持优雅降级 200 unavailable:true
	code500, raw500, doc500 := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, v09WorldCommitmentsRoute,
		`{"action":"operator_generate_shop_arrivals","store_id":"store_500_crash","generation_mode":"offline"}`,
	)
	if code500 != http.StatusOK || doc500["ok"] != false || doc500["unavailable"] != true {
		t.Fatalf("generic 500 should still degrade to 200 unavailable:true, got %d %s", code500, raw500)
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 6 {
		t.Fatalf("expected 6 forwarded upstream calls, got %d", len(gotCalls))
	}
	if gotCalls[0].payload["generation_mode"] != "llm" {
		t.Fatalf("call[0] expected generation_mode=llm, got %+v", gotCalls[0].payload)
	}
	if gotCalls[1].payload["generation_mode"] != "offline" {
		t.Fatalf("call[1] expected default generation_mode=offline, got %+v", gotCalls[1].payload)
	}
}

func TestV09RejectsExcessiveJSONNestingDepth(t *testing.T) {
	upstreamCalled := 0
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		upstreamCalled++
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer srv.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, srv))

	nested := "leaf"
	var payloadBody string
	prefix := `{"action":"register_unformed_topic","topic_cn":"周末计划","extra":`
	var sb strings.Builder
	sb.WriteString(prefix)
	for i := 0; i < 35; i++ {
		sb.WriteString(`{"n":`)
	}
	sb.WriteString(`"` + nested + `"`)
	for i := 0; i < 35; i++ {
		sb.WriteString(`}`)
	}
	sb.WriteString(`}`)
	payloadBody = sb.String()

	for _, route := range []string{v09LivingAgencyRoute, v09WorldCommitmentsRoute} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, payloadBody)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason_code"] != "INVALID_FIELDS" {
			t.Fatalf("route %s deep nesting expected 400 INVALID_FIELDS, got %d %s", route, code, raw)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if upstreamCalled != 0 {
		t.Fatalf("deep nested JSON must fail closed before upstream, got %d calls", upstreamCalled)
	}
}

func TestV09DesktopGoHygiene(t *testing.T) {
	for _, file := range []string{"v09_living_agency.go", "v09_living_agency_test.go"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		if bytes.Contains(raw, []byte("\r")) {
			t.Fatalf("%s must use pure LF line endings (found CR)", file)
		}
		text := string(raw)
		for _, r := range text {
			if unicode.Is(unicode.So, r) {
				t.Fatalf("%s contains forbidden unicode.So emoji rune U+%04X", file, r)
			}
		}
		for _, forbidden := range []string{"\u5979", "\u4ed6", "\u5343\u4ee3"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("%s contains forbidden hardcoded pronoun/name %q", file, forbidden)
			}
		}
	}
}
