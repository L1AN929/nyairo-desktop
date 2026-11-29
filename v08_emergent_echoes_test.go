package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestV08EmergentEchoesOfflineGracefulDegradation(t *testing.T) {
	// 找一个已关闭的空闲本地端口模拟上游完全离线
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, closedPort)
	const route = "/api/v08/emergent-echoes"

	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
	if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true || docG["supported"] != false {
		t.Fatalf("offline GET expected 200 ok:false unavailable:true, got %d %s", codeG, rawG)
	}
	if rsn, _ := docG["reason"].(string); !strings.Contains(rsn, "暂未连接") {
		t.Fatalf("offline GET expected friendly Chinese reason, got %s", rawG)
	}

	for _, body := range []string{
		`{"action":"propose_shared_idiom","phrase":"檐下那口茶","meaning_cn":"忙里偷个闲","origin_summary_cn":"一起避雨那次"}`,
		`{"action":"confirm_shared_idiom","idiom_id":"idiom_01"}`,
		`{"action":"partner_add_divergent_notice","target_ref":"home_desk","target_title_cn":"桌角旧痕","notice_cn":"像一枚浅浅的月牙"}`,
	} {
		codeP, rawP, docP := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true {
			t.Fatalf("offline POST %s expected 200 unavailable:true, got %d %s", body, codeP, rawP)
		}
	}

	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		codeM, _, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, method, route, "")
		if codeM != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, codeM)
		}
	}
}

func TestV08EmergentEchoesGetStripsPrivateAndForcesPartnerView(t *testing.T) {
	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/phone/v08/emergent-echoes" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"data": map[string]any{
				"shared_idioms": []any{
					map[string]any{
						"idiom_id": "idiom_pub", "phrase": "檐下那口茶", "meaning_cn": "忙里偷个闲",
						"origin_summary_cn": "一起避雨那次", "status": "confirmed", "visibility": "shared",
						"direct_side": "partner",
					},
					map[string]any{
						"idiom_id": "idiom_priv", "phrase": "LEAK_IDIOM_PHRASE", "visibility": "private",
					},
					map[string]any{
						"idiom_id": "idiom_unshared", "phrase": "LEAK_UNSHARED_IDIOM", "shared": false,
					},
					map[string]any{
						"idiom_id": "idiom_note", "phrase": "桌边那盏灯", "visibility": "shared",
						"private_note": "LEAK_IDIOM_PRIVATE_NOTE",
					},
				},
				"divergent_notices": []any{
					map[string]any{
						"notice_id": "dn_pub", "target_ref": "home_desk", "target_title_cn": "桌角那道旧痕",
						"subject_notice_cn": "像一枚浅浅的月牙", "partner_notice_cn": "像一道细细的浪",
						"match_score": 97, "visibility": "shared", "shared_with_partner": true,
					},
					map[string]any{
						"notice_id": "dn_priv", "target_title_cn": "LEAK_NOTICE_TITLE",
						"notice_cn": "LEAK_NOTICE_BODY", "visibility": "private",
					},
				},
				"memory_reinterpretations": []any{
					map[string]any{
						"target_title_cn": "那张旧木桌", "new_view_cn": "当时只觉得旧，现在觉得安稳",
						"prior_view_cn": "LEAK_PRIOR_VIEW", "shared_with_partner": true, "visibility": "shared",
					},
					map[string]any{
						"target_title_cn": "LEAK_MEMORY_TITLE", "new_view_cn": "LEAK_MEMORY_BODY",
						"shared_with_partner": false, "visibility": "shared",
					},
					map[string]any{
						"target_title_cn": "LEAK_MEMORY_MISSING", "new_view_cn": "LEAK_MEMORY_MISSING_BODY",
						"visibility": "shared",
					},
				},
				"future_self_questions": []any{
					map[string]any{"question_cn": "会不会有一天去海边住一阵", "visibility": "shared"},
					map[string]any{"question_cn": "LEAK_FQ_PRIVATE", "visibility": "private"},
					map[string]any{"question_cn": "LEAK_FQ_MISSING"},
				},
				"style_and_interest_sparks": []any{
					map[string]any{"title_cn": "旧木头晒过太阳的味道", "visibility": "shared"},
					map[string]any{"title_cn": "LEAK_SPARK_UNSHARED", "shared_with_partner": false, "visibility": "shared"},
					map[string]any{"title_cn": "LEAK_SPARK_MISSING"},
				},
				"hidden_count":             9,
				"private_count":            4,
				"unshared_count":           2,
				"private_note":             "LEAK_TOP_PRIVATE",
				"private_text_included":    true,
				"partner_view_allow_score": true,
			},
		})
	}))
	defer mockPoisoned.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockPoisoned))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v08/emergent-echoes", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET poisoned upstream failed: %d %s", code, raw)
	}
	for _, leak := range []string{
		"LEAK_", "hidden_count", "private_count", "unshared_count",
		"match_score", "prior_view_cn", "private_note",
	} {
		if strings.Contains(raw, leak) {
			t.Fatalf("v08 emergent-echoes leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{
		"檐下那口茶", "忙里偷个闲", "桌角那道旧痕", "像一枚浅浅的月牙", "像一道细细的浪",
		"当时只觉得旧，现在觉得安稳", "会不会有一天去海边住一阵", "旧木头晒过太阳的味道",
	} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("v08 emergent-echoes lost shared item %q: %s", keep, raw)
		}
	}

	data, _ := doc["data"].(map[string]any)
	if data == nil {
		t.Fatalf("missing data object: %s", raw)
	}
	if data["view"] != "partner_default" {
		t.Fatalf("expected forced partner_default view, got %+v", data["view"])
	}
	if data["private_text_included"] != false {
		t.Fatalf("expected forced private_text_included=false, got %+v", data["private_text_included"])
	}

	checkLen := func(key string, want int) {
		t.Helper()
		arr, ok := data[key].([]any)
		if !ok {
			t.Fatalf("expected %s array, got %+v", key, data[key])
		}
		if len(arr) != want {
			t.Fatalf("expected %d shared %s entries, got %d (%+v)", want, key, len(arr), arr)
		}
	}
	checkLen("shared_idioms", 2)
	checkLen("divergent_notices", 1)
	checkLen("memory_reinterpretations", 1)
	checkLen("future_self_questions", 1)
	checkLen("style_and_interest_sparks", 1)
}

func TestV08EmergentEchoesPostRejectsAndForwardsCleanPayload(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-unit-token-1"}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") == "" || r.Header.Get("Origin") == "" {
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
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/emergent-echoes"

	// 1) 畸形 JSON / 缺失 action 一律 400
	for _, bad := range []string{"", "null", "[1,2]", "{bad", `{"a":1}{"b":2}`, `{}`, `{"action":""}`, `{"action":123}`} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("malformed %q expected 400 ok:false, got %d %s", bad, code, raw)
		}
	}

	// 2) 主体专属动作一律 403，且绝不转发上游
	for _, act := range []string{
		"plant_future_question",
		"revisit_future_question",
		"record_memory_reinterpretation",
		"share_memory_reinterpretation",
		"record_cross_domain_spark",
		"settle_spark_attempt",
		"subject_add_divergent_notice",
	} {
		body := `{"action":"` + act + `","target_ref":"home_desk","notice_cn":"不该出现"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject-only action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, code, raw)
		}
	}

	// 3) 夹带主体身份 / 凭据 / 关系分数字段一律 400，且绝不转发上游
	for _, banned := range v08EmergentForbiddenFields {
		body := `{"action":"propose_shared_idiom","phrase":"檐下那口茶","meaning_cn":"忙里偷个闲","origin_summary_cn":"一起避雨那次","` + banned + `":"forged"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "INVALID_FIELDS" {
			t.Fatalf("forbidden field %q expected 400 INVALID_FIELDS, got %d %s", banned, code, raw)
		}
	}

	// 4) 必填项缺失 / 超长一律 400
	overLongPhrase := strings.Repeat("话", 25)
	overLongMeaning := strings.Repeat("意", 121)
	overLongOrigin := strings.Repeat("事", 141)
	overLongRef := strings.Repeat("r", 97)
	for _, body := range []string{
		`{"action":"propose_shared_idiom","phrase":"","meaning_cn":"忙里偷个闲","origin_summary_cn":"一起避雨那次"}`,
		`{"action":"propose_shared_idiom","phrase":"` + overLongPhrase + `","meaning_cn":"忙里偷个闲","origin_summary_cn":"一起避雨那次"}`,
		`{"action":"propose_shared_idiom","phrase":"檐下那口茶","meaning_cn":"` + overLongMeaning + `","origin_summary_cn":"一起避雨那次"}`,
		`{"action":"propose_shared_idiom","phrase":"檐下那口茶","meaning_cn":"忙里偷个闲","origin_summary_cn":"` + overLongOrigin + `"}`,
		`{"action":"propose_shared_idiom","phrase":"檐下那口茶","meaning_cn":"忙里偷个闲","origin_summary_cn":"一起避雨那次","origin_ref":"   "}`,
		`{"action":"confirm_shared_idiom","idiom_id":"   "}`,
		`{"action":"confirm_shared_idiom","idiom_id":"` + overLongRef + `"}`,
		`{"action":"partner_add_divergent_notice","target_ref":"home_desk","target_title_cn":"","notice_cn":"像一枚浅浅的月牙"}`,
		`{"action":"partner_add_divergent_notice","target_ref":"home_desk","target_title_cn":"桌角旧痕","notice_cn":"` + strings.Repeat("细", 161) + `"}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("invalid body expected 400 ok:false, got %d %s", code, raw)
		}
	}

	mu.Lock()
	gotBefore := len(calls)
	mu.Unlock()
	if gotBefore != 0 {
		t.Fatalf("expected 0 upstream POST calls on rejected requests, got %d", gotBefore)
	}

	// 5) 白名单动作从零重建干净请求体
	proposeBody := `{"action":"propose_shared_idiom","phrase":"  檐下那口茶  ","meaning_cn":"忙里偷个闲","origin_summary_cn":"一起避雨那次","origin_ref":"memory_01","operation_key":"forged_key","extra_secret":"drop_me","intent_fingerprint":"fp_123"}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, proposeBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("propose_shared_idiom expected 200 ok:true, got %d %s", code, raw)
	}

	confirmBody := `{"action":"confirm_shared_idiom","idiom_id":"idiom_01","operation_key":"forged"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, confirmBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("confirm_shared_idiom expected 200 ok:true, got %d %s", code, raw)
	}

	noticeBody := `{"action":"partner_add_divergent_notice","target_ref":"home_desk","target_title_cn":"桌角那道旧痕","notice_cn":"像一枚浅浅的月牙","extra":"drop_me"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, noticeBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("partner_add_divergent_notice expected 200 ok:true, got %d %s", code, raw)
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	secretHdr := sawSecretHeader
	badCSRF := sawBadCSRF
	mu.Unlock()
	if secretHdr {
		t.Fatalf("gateway MUST NOT send subject capability/actor/auth headers")
	}
	if badCSRF {
		t.Fatalf("gateway MUST send Partner X-CSRF-Token and Origin headers")
	}
	if len(gotCalls) != 3 {
		t.Fatalf("expected 3 upstream POST calls, got %d", len(gotCalls))
	}
	for _, c := range gotCalls {
		if c.path != "/api/phone/v08/emergent-echoes" {
			t.Fatalf("unexpected upstream path %q", c.path)
		}
	}

	c0 := gotCalls[0].payload
	if c0["action"] != "propose_shared_idiom" || c0["phrase"] != "檐下那口茶" ||
		c0["meaning_cn"] != "忙里偷个闲" || c0["origin_summary_cn"] != "一起避雨那次" ||
		c0["origin_ref"] != "memory_01" || c0["intent_fingerprint"] != "fp_123" {
		t.Fatalf("unexpected clean propose payload: %+v", c0)
	}
	opKey, _ := c0["operation_key"].(string)
	if !strings.HasPrefix(opKey, "desk-echo-") || opKey == "forged_key" {
		t.Fatalf("unexpected operation_key %q", opKey)
	}
	if len(c0) != 7 {
		t.Fatalf("expected exactly 7 clean propose fields, got %+v", c0)
	}
	for _, banned := range append(append([]string{}, v08EmergentForbiddenFields...), "extra_secret") {
		if _, leaked := c0[banned]; leaked {
			t.Fatalf("propose payload leaked forbidden field %q: %+v", banned, c0)
		}
	}

	c1 := gotCalls[1].payload
	if c1["action"] != "confirm_shared_idiom" || c1["idiom_id"] != "idiom_01" {
		t.Fatalf("unexpected clean confirm payload: %+v", c1)
	}
	if len(c1) != 3 {
		t.Fatalf("expected exactly 3 clean confirm fields, got %+v", c1)
	}

	c2 := gotCalls[2].payload
	if c2["action"] != "partner_add_divergent_notice" || c2["target_ref"] != "home_desk" ||
		c2["target_title_cn"] != "桌角那道旧痕" || c2["notice_cn"] != "像一枚浅浅的月牙" {
		t.Fatalf("unexpected clean notice payload: %+v", c2)
	}
	if len(c2) != 5 {
		t.Fatalf("expected exactly 5 clean notice fields, got %+v", c2)
	}
	for _, banned := range append(append([]string{}, v08EmergentForbiddenFields...), "extra") {
		if _, leaked := c2[banned]; leaked {
			t.Fatalf("notice payload leaked forbidden field %q: %+v", banned, c2)
		}
	}
}

func TestV08LivingTracesPartnerBringPaperNote(t *testing.T) {
	var (
		mu    sync.Mutex
		posts []map[string]any
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"{{SECRET_ec31np8r}}"}`))
			return
		case "/api/phone/v08/living-traces":
			if r.Method == http.MethodPost {
				raw, _ := io.ReadAll(r.Body)
				var m map[string]any
				_ = json.Unmarshal(raw, &m)
				mu.Lock()
				posts = append(posts, m)
				mu.Unlock()
				_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"active_traces":          []any{},
					"reachable_objects":      []any{},
					"routines":               []any{},
					"inscriptions_by_object": map[string]any{},
					"matter_space": map[string]any{
						"zones": []any{
							map[string]any{
								"zone_id": "home_fridge", "label_cn": "冰箱门",
								"capacity_slots": 4, "visibility": "shared",
							},
						},
						"objects": []any{
							map[string]any{
								"object_id": "obj_note", "parent_id": "home_fridge",
								"label_cn": "一张便签", "item_kind": "paper",
								"inscribed_text_cn": "  明天记得买茶叶  ", "note_legibility": "SMUDGED",
								"visibility": "shared", "shared_with_partner": true,
							},
							map[string]any{
								"object_id": "obj_priv", "parent_id": "subject_private_drawer",
								"label_cn": "LEAK_PRIVATE_PAPER", "item_kind": "paper",
								"inscribed_text_cn": "LEAK_PRIVATE_INSCRIBED", "note_legibility": "smudged",
								"visibility": "private",
							},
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
	const route = "/api/v08/living-traces"

	// 1) 超长 / 非法类型的纸条文字必须在桌面端就被 400 拒绝，绝不转发上游。
	overLong := strings.Repeat("字", 121)
	for _, body := range []string{
		`{"action":"partner_bring_item","label_cn":"一张便签","item_kind":"paper","target_parent_id":"home_fridge","inscribed_text_cn":"` + overLong + `"}`,
		`{"action":"partner_bring_item","label_cn":"一张便签","item_kind":"paper","target_parent_id":"home_fridge","inscribed_text_cn":123}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "INVALID_INSCRIBED_TEXT" {
			t.Fatalf("invalid inscribed_text_cn expected 400 INVALID_INSCRIBED_TEXT, got %d %s", code, raw)
		}
	}

	// 2) 合法的纸条文字去空白后原样转发，空白输入不夹带字段。
	bringBody := `{"action":"partner_bring_item","label_cn":"一张便签","item_kind":"paper","target_parent_id":"home_fridge","inscribed_text_cn":"  明天记得买茶叶  "}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bringBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("valid inscribed_text_cn expected 200 ok:true, got %d %s", code, raw)
	}
	blankBody := `{"action":"partner_bring_item","label_cn":"一支笔","item_kind":"tool","target_parent_id":"home_fridge","inscribed_text_cn":"   "}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, blankBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("blank inscribed_text_cn expected 200 ok:true, got %d %s", code, raw)
	}

	mu.Lock()
	gotPosts := append([]map[string]any(nil), posts...)
	mu.Unlock()
	if len(gotPosts) != 2 {
		t.Fatalf("expected exactly 2 upstream POST calls, got %d", len(gotPosts))
	}
	c0 := gotPosts[0]
	if c0["action"] != "partner_bring_item" || c0["label_cn"] != "一张便签" ||
		c0["item_kind"] != "paper" || c0["target_parent_id"] != "home_fridge" ||
		c0["inscribed_text_cn"] != "明天记得买茶叶" {
		t.Fatalf("unexpected clean bring payload: %+v", c0)
	}
	if len(c0) != 6 {
		t.Fatalf("expected exactly 6 clean bring fields with note, got %+v", c0)
	}
	if _, leaked := gotPosts[1]["inscribed_text_cn"]; leaked {
		t.Fatalf("blank note must not be forwarded: %+v", gotPosts[1])
	}

	// 3) GET 必须保留共享物件上的纸条铭文与清晰度，私人抽屉里的纸条绝不出现。
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET expected 200 ok:true, got %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_", "subject_private_drawer"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("v08 living-traces leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{"明天记得买茶叶", "smudged", "冰箱门", "一张便签"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("v08 living-traces lost %q: %s", keep, raw)
		}
	}
	data, _ := doc["data"].(map[string]any)
	ms, _ := data["matter_space"].(map[string]any)
	objects, _ := ms["objects"].([]any)
	if len(objects) != 1 {
		t.Fatalf("expected exactly 1 shared object, got %+v", objects)
	}
	obj, _ := objects[0].(map[string]any)
	if obj["inscribed_text_cn"] != "明天记得买茶叶" || obj["note_legibility"] != "smudged" {
		t.Fatalf("shared note fields not preserved cleanly: %+v", obj)
	}
}

func TestV08WebPaperNoteAndIdiomChipsWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"inpV08MatterBringNote",
		"talkIdiomChips",
		"renderV08IdiomChips",
		"data-v08-idiom-phrase",
		"inscribed_text_cn",
		"被水汽洇花，晾干后会看清",
		"纸条或便签上写的字（选填，放在冰箱门或桌面上）",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected paper-note / idiom-chip marker %q in web/index.html", marker)
		}
	}

	// 新加的纸条输入区块保持称呼中性与纯中文展示。
	start := strings.Index(html, `id="v08MatterBlockD"`)
	if start < 0 {
		t.Fatalf("missing #v08MatterBlockD")
	}
	end := strings.Index(html[start:], `id="herDayStoryWrap"`)
	if end <= 0 {
		t.Fatalf("missing end anchor #herDayStoryWrap after matter block")
	}
	matterRegion := html[start : start+end]
	for _, banned := range []string{"她", "千代"} {
		if strings.Contains(matterRegion, banned) {
			t.Fatalf("matter paper-note block must stay pronoun-neutral, found hardcoded %q", banned)
		}
	}

	// 默契胶囊区块同样不暴露英文代码与硬编码称呼。
	chipStart := strings.Index(html, `id="talkIdiomChips"`)
	if chipStart < 0 {
		t.Fatalf("missing #talkIdiomChips")
	}
	chipEnd := strings.Index(html[chipStart:], `class="chat-compose composer"`)
	if chipEnd <= 0 {
		t.Fatalf("missing chat composer after #talkIdiomChips")
	}
	chipRegion := html[chipStart : chipStart+chipEnd]
	for _, banned := range []string{"她", "千代", "shared_idioms"} {
		if strings.Contains(chipRegion, banned) {
			t.Fatalf("talk idiom chips region must stay clean, found %q", banned)
		}
	}
}

func TestV08EmergentEchoesWebHTMLWiringPronounNeutral(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"homeEmergentEchoesStrip",
		"homeEmergentEchoesDrawer",
		"tileV08EmergentIdioms",
		"tileV08DivergentNotices",
		"tileV08SharedEchoes",
		"btnCloseEmergentEchoesDrawer",
		"v08SharedIdiomsList",
		"v08DivergentNoticesList",
		"v08SharedEchoesList",
		"v08IdiomPhrase",
		"v08IdiomMeaning",
		"v08IdiomOrigin",
		"v08NoticeTarget",
		"v08NoticeTitle",
		"v08NoticeContent",
		"btnV08ProposeIdiom",
		"btnV08AddDivergentNotice",
		"data-v08-confirm-idiom",
		"loadV08EmergentEchoes",
		"/api/v08/emergent-echoes",
		"propose_shared_idiom",
		"confirm_shared_idiom",
		"partner_add_divergent_notice",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected v0.8 emergent-echoes marker %q in web/index.html", marker)
		}
	}

	start := strings.Index(html, `id="homeEmergentEchoesStrip"`)
	if start < 0 {
		t.Fatalf("missing #homeEmergentEchoesStrip")
	}
	end := strings.Index(html[start:], `id="homeV02DeepStrip"`)
	if end <= 0 {
		t.Fatalf("missing end anchor #homeV02DeepStrip after emergent echoes strip")
	}
	region := html[start : start+end]
	for _, banned := range []string{"她", "千代"} {
		if strings.Contains(region, banned) {
			t.Fatalf("emergent echoes region must stay pronoun-neutral, found hardcoded %q", banned)
		}
	}
	for _, code := range []string{"shared_idioms", "divergent_notices", "memory_reinterpretations", "private_"} {
		if strings.Contains(region, code) {
			t.Fatalf("emergent echoes markup must not expose raw English code %q", code)
		}
	}

	if !strings.Contains(html, "loadV08EmergentEchoes(!!force)") {
		t.Fatalf("expected loadV08EmergentEchoes hooked into the refresh path")
	}
}

func TestV08EmergentEchoesFiltersLingeringThreadsAndDayDirections(t *testing.T) {
	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/phone/v08/emergent-echoes" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"data": map[string]any{
				"lingering_threads": []any{
					map[string]any{
						"thread_id": "lt_keep", "thread_cn": "傍晚那阵风还没散",
						"visibility": "shared", "active_now": true, "status": "active",
					},
					map[string]any{
						"thread_id": "lt_priv", "thread_cn": "LEAK_LINGER_PRIVATE",
						"visibility": "private", "active_now": true, "status": "active",
					},
					map[string]any{
						"thread_id": "lt_expired", "thread_cn": "LEAK_LINGER_EXPIRED",
						"visibility": "shared", "active_now": false, "status": "active",
					},
					map[string]any{
						"thread_id": "lt_faded", "thread_cn": "LEAK_LINGER_FADED",
						"visibility": "shared", "active_now": true, "status": "expired",
					},
					map[string]any{
						"thread_id": "lt_missing_vis", "thread_cn": "LEAK_LINGER_MISSING_VIS",
						"active_now": true, "status": "active",
					},
					map[string]any{
						"thread_id": "lt_missing_active", "thread_cn": "LEAK_LINGER_MISSING_ACTIVE",
						"visibility": "shared", "status": "active",
					},
				},
				"day_directions": []any{
					map[string]any{
						"direction_id": "dd_keep", "label_cn": "把阳台的花挪到窗边", "visibility": "shared",
					},
					map[string]any{
						"direction_id": "dd_priv", "label_cn": "LEAK_DIRECTION_PRIVATE", "visibility": "private",
					},
					map[string]any{
						"direction_id": "dd_missing", "label_cn": "LEAK_DIRECTION_MISSING",
					},
				},
			},
		})
	}))
	defer mockPoisoned.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockPoisoned))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v08/emergent-echoes", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET lingering-threads upstream failed: %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("v08 emergent-echoes leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{"傍晚那阵风还没散", "把阳台的花挪到窗边"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("v08 emergent-echoes lost shared entry %q: %s", keep, raw)
		}
	}

	data, _ := doc["data"].(map[string]any)
	if data == nil {
		t.Fatalf("missing data object: %s", raw)
	}
	threads, _ := data["lingering_threads"].([]any)
	if len(threads) != 1 {
		t.Fatalf("expected exactly 1 active shared lingering thread, got %+v", threads)
	}
	thread, _ := threads[0].(map[string]any)
	if thread["thread_id"] != "lt_keep" || thread["status"] != "active" || thread["active_now"] != true {
		t.Fatalf("unexpected lingering thread kept: %+v", thread)
	}
	dirs, _ := data["day_directions"].([]any)
	if len(dirs) != 1 {
		t.Fatalf("expected exactly 1 shared day direction, got %+v", dirs)
	}
	dir, _ := dirs[0].(map[string]any)
	if dir["direction_id"] != "dd_keep" {
		t.Fatalf("unexpected day direction kept: %+v", dir)
	}
}

func TestV08EmergentScrubCraftGenealogyStripsPrivateAndSourceRef(t *testing.T) {
	raw := map[string]any{
		"craft_genealogy": []any{
			map[string]any{
				"genealogy_id":         "cg_keep",
				"domain_tag":           "厨房收纳",
				"problem_pattern_cn":   "台面总是堆满",
				"operation_cn":         "先立再平",
				"outcome":              "稳定下来",
				"mismatch_boundary_cn": "赶时间就不适合慢慢摆",
				"shareable_tip_cn":     "把常用的先立在浅篮里，再收其余的",
				"updated_at":           "2026-11-15",
				"shared_tip_only":      true,
				"visibility":           "shared",
				"source_work_ref":      "LEAK_SOURCE_WORK_REF",
				"draft_body_cn":        "LEAK_DRAFT_BODY",
				"private_note":         "LEAK_PRIVATE_NOTE",
			},
			map[string]any{
				"genealogy_id": "cg_unshared", "shareable_tip_cn": "LEAK_UNSHARED_TIP",
				"shared_tip_only": false, "visibility": "shared",
			},
			map[string]any{
				"genealogy_id": "cg_private", "shareable_tip_cn": "LEAK_PRIVATE_TIP",
				"shared_tip_only": true, "visibility": "private",
			},
		},
	}

	scrubbed := scrubPartnerEmergentEchoes(raw)
	encoded, err := json.Marshal(scrubbed)
	if err != nil {
		t.Fatalf("marshal scrubbed echoes: %v", err)
	}
	for _, leak := range []string{
		"LEAK_", "source_work_ref", "draft_body_cn", "private_note", "shared_tip_only",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("scrubbed craft genealogy leaked %q: %s", leak, encoded)
		}
	}

	arr, ok := scrubbed["craft_genealogy"].([]any)
	if !ok {
		t.Fatalf("expected craft_genealogy array, got %+v", scrubbed["craft_genealogy"])
	}
	if len(arr) != 1 {
		t.Fatalf("expected exactly 1 shared craft tip, got %d (%+v)", len(arr), arr)
	}
	item, _ := arr[0].(map[string]any)
	if item["genealogy_id"] != "cg_keep" || item["shareable_tip_cn"] != "把常用的先立在浅篮里，再收其余的" {
		t.Fatalf("unexpected kept craft tip: %+v", item)
	}
	for _, forbidden := range []string{"source_work_ref", "draft_body_cn", "private_note", "shared_tip_only"} {
		if _, present := item[forbidden]; present {
			t.Fatalf("kept craft tip must not carry %q: %+v", forbidden, item)
		}
	}
}

func TestV08EmergentFilterSharedWithPartnerKeepsWhitelistAndPageHonesty(t *testing.T) {
	raw := map[string]any{
		"memory_reinterpretations": []any{
			map[string]any{
				"reinterpretation_id":      "mr_partial",
				"episode_title_cn":         "那本讲窑变的书",
				"original_fact_cn":         "前半本读得有点烦",
				"new_view_cn":              "第三章讲缩尺的那段其实很有意思",
				"prior_view_cn":            "LEAK_PRIOR_VIEW",
				"preserved_reservation_cn": "前半本絮叨还是不太喜欢",
				"appreciation_facet_cn":    "第三章讲窑变缩尺的那段其实很有意思",
				"hypothesis_status":        "revised_by_observation",
				// 未知道页码：即便上游夹带了一个 ref，也绝不能保留或补全。
				"exact_page_known": false,
				"exact_page_ref":   "LEAK_PAGE_GUESS_12",
				"revisions": []any{
					map[string]any{"prior_view_cn": "LEAK_REVISION_PRIOR", "new_view_cn": "旧体会"},
				},
				"shared_with_partner": true,
				"visibility":          "shared",
			},
			map[string]any{
				"reinterpretation_id": "mr_page_known",
				"episode_title_cn":    "记在页边的一行",
				"new_view_cn":         "那天原来是特意绕路",
				"hypothesis_status":   "confirmed",
				"exact_page_known":    true,
				"exact_page_ref":      "p.34",
				"shared_with_partner": true,
				"visibility":          "shared",
			},
			map[string]any{
				"reinterpretation_id": "mr_bad_hypothesis",
				"episode_title_cn":    "不该出现的把握",
				"new_view_cn":         "只是一次普通回想",
				"hypothesis_status":   "LEAK_HYPOTHESIS_STATUS",
				"shared_with_partner": true,
				"visibility":          "shared",
			},
			map[string]any{
				"reinterpretation_id": "mr_unshared",
				"episode_title_cn":    "LEAK_UNSHARED_TITLE",
				"new_view_cn":         "LEAK_UNSHARED_BODY",
				"shared_with_partner": false,
				"visibility":          "shared",
			},
		},
	}

	scrubbed := scrubPartnerEmergentEchoes(raw)
	arr, ok := scrubbed["memory_reinterpretations"].([]any)
	if !ok {
		t.Fatalf("expected memory_reinterpretations array, got %+v", scrubbed["memory_reinterpretations"])
	}
	if len(arr) != 3 {
		t.Fatalf("expected 3 shared reinterpretations, got %d (%+v)", len(arr), arr)
	}
	encoded, err := json.Marshal(arr)
	if err != nil {
		t.Fatalf("marshal memory_reinterpretations: %v", err)
	}
	for _, leak := range []string{
		"LEAK_PRIOR_VIEW", "LEAK_REVISION_PRIOR", "LEAK_PAGE_GUESS_12",
		"LEAK_HYPOTHESIS_STATUS", "LEAK_UNSHARED", "prior_view_cn", "revisions",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("filtered reinterpretations leaked %q: %s", leak, encoded)
		}
	}

	partial, _ := arr[0].(map[string]any)
	if partial["preserved_reservation_cn"] != "前半本絮叨还是不太喜欢" {
		t.Fatalf("expected kept reservation, got %+v", partial)
	}
	if partial["appreciation_facet_cn"] != "第三章讲窑变缩尺的那段其实很有意思" {
		t.Fatalf("expected kept appreciation facet, got %+v", partial)
	}
	if partial["hypothesis_status"] != "revised_by_observation" {
		t.Fatalf("expected kept hypothesis status, got %+v", partial)
	}
	if partial["exact_page_known"] != false {
		t.Fatalf("expected exact_page_known=false, got %+v", partial)
	}
	if _, present := partial["exact_page_ref"]; present {
		t.Fatalf("unknown page must not keep exact_page_ref: %+v", partial)
	}

	pageKnown, _ := arr[1].(map[string]any)
	if pageKnown["exact_page_known"] != true || pageKnown["exact_page_ref"] != "p.34" {
		t.Fatalf("known page should keep its real ref, got %+v", pageKnown)
	}

	badHypo, _ := arr[2].(map[string]any)
	if _, present := badHypo["hypothesis_status"]; present {
		t.Fatalf("unrecognized hypothesis status must be dropped: %+v", badHypo)
	}
}

func TestV08EmergentEchoesRefusesCraftGenealogyPartnerActions(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, closedPort)
	const route = "/api/v08/emergent-echoes"
	for _, act := range []string{"record_craft_genealogy_step", "toggle_share_craft_tip"} {
		body := `{"action":"` + act + `","genealogy_id":"cg_01"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("partner craft action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, code, raw)
		}
	}
}

func TestV08CraftGenealogyAndScaffoldHintsWebWiringClean(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"v08CraftGenealogyBlock",
		"v08CraftGenealogyList",
		"renderV08CraftGenealogy",
		"攒下的顺手小办法",
		"什么时候不这么用",
		"v08ScaffoldAndAbsenceHints",
		"renderV08ScaffoldAndAbsenceHints",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected craft/scaffold wiring marker %q in web/index.html", marker)
		}
	}

	regionOf := func(startMarker, endMarker string) string {
		start := strings.Index(html, startMarker)
		if start < 0 {
			t.Fatalf("missing start marker %q", startMarker)
		}
		end := strings.Index(html[start:], endMarker)
		if end <= 0 {
			t.Fatalf("missing end marker %q after %q", endMarker, startMarker)
		}
		return html[start : start+end]
	}

	craftRegion := regionOf(`id="v08CraftGenealogyBlock"`, `id="v08DayDirectionsBlock"`)
	for _, banned := range []string{
		"她", "千代", "source_work_ref", "draft_", "private_", "shared_tip_only",
		"ready_at_hand", "witnessed_empty", "🙂", "✨", "🫶",
	} {
		if strings.Contains(craftRegion, banned) {
			t.Fatalf("craft genealogy markup must stay clean, found %q", banned)
		}
	}

	hintRegion := regionOf(`id="v08ScaffoldAndAbsenceHints"`, `id="v08MatterZonesList"`)
	for _, banned := range []string{
		"她", "千代", "ready_at_hand", "stowed_away", "witnessed_empty",
		"workspace_scaffolds", "familiar_absence_cues", "startup_ease", "🙂", "✨", "🫶",
	} {
		if strings.Contains(hintRegion, banned) {
			t.Fatalf("scaffold/absence hint markup must stay clean, found %q", banned)
		}
	}
}

func TestV08WorldSwitchAndEditorCloseRefreshMatterAndLingeringThreadsUI(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	// 搬家成功与收起世界编辑器都必须主动刷新主页物什区。
	refreshSnippet := "if (typeof loadV08LivingTraces === 'function') loadV08LivingTraces();"
	if strings.Count(html, refreshSnippet) < 2 {
		t.Fatalf("expected loadV08LivingTraces refresh hooked into both world switch and editor close, found %d", strings.Count(html, refreshSnippet))
	}

	closeStart := strings.Index(html, "if($('btnCloseWorldEditor') && $('worldEditorDrawer'))")
	if closeStart < 0 {
		t.Fatalf("missing btnCloseWorldEditor handler")
	}
	closeEnd := strings.Index(html[closeStart:], "/* ── 随笔二次修订")
	if closeEnd <= 0 {
		t.Fatalf("missing end anchor after world editor close handler")
	}
	closeRegion := html[closeStart : closeStart+closeEnd]
	if !strings.Contains(closeRegion, refreshSnippet) {
		t.Fatalf("world editor close handler must refresh the matter list via loadV08LivingTraces")
	}

	swStart := strings.Index(html, "async function refreshAfterWorldSwitch(){")
	if swStart < 0 {
		t.Fatalf("missing refreshAfterWorldSwitch")
	}
	swEnd := strings.Index(html[swStart:], "async function loadV07WorldGen(){")
	if swEnd <= 0 {
		t.Fatalf("missing end anchor after refreshAfterWorldSwitch")
	}
	swRegion := html[swStart : swStart+swEnd]
	if !strings.Contains(swRegion, refreshSnippet) {
		t.Fatalf("world switch refresh path must refresh the matter list via loadV08LivingTraces")
	}

	// 余绪区块只在有共享、仍活跃条目时出现，空时整块隐藏。
	for _, marker := range []string{
		"v08LingeringThreadsBlock",
		"v08LingeringThreadsList",
		"renderV08LingeringThreads",
		"此刻还没散掉的一缕余绪",
		"data.lingering_threads",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected lingering-threads marker %q in web/index.html", marker)
		}
	}

	lStart := strings.Index(html, `id="v08LingeringThreadsBlock"`)
	if lStart < 0 {
		t.Fatalf("missing #v08LingeringThreadsBlock")
	}
	lEnd := strings.Index(html[lStart:], `id="homeOrdinaryBodyCareBox"`)
	if lEnd <= 0 {
		t.Fatalf("missing end anchor #homeOrdinaryBodyCareBox after lingering threads block")
	}
	lingerRegion := html[lStart : lStart+lEnd]
	for _, banned := range []string{"她", "千代", "lingering_threads", "active_now", "🙂", "✨"} {
		if strings.Contains(lingerRegion, banned) {
			t.Fatalf("lingering threads markup must stay clean, found %q", banned)
		}
	}
}

func TestV08EmergentScrubPersonalRitualsStripsPrivateAndKeepsTechniqueRetained(t *testing.T) {
	raw := map[string]any{
		"personal_rituals": []any{
			map[string]any{
				"ritual_id":              "rit_keep",
				"title_cn":               "泡茶前先温一下杯",
				"status":                 "technique_retained",
				"visibility":             "shared",
				"context_scope_cn":       "周末慢一点的时候",
				"origin_trace_cn":        "一起在窗边喝过一次",
				"variant_note_cn":        "换成玻璃杯也顺手",
				"linked_genealogy_id":    "cg_01",
				"updated_at":             "2026-11-16",
				"omission_debt":          7,
				"auto_declared_by_count": true,
				"source_work_ref":        "LEAK_SOURCE_WORK_REF",
				"streak_days":            12,
				"habit_score":            88,
				"private_note":           "LEAK_PRIVATE_NOTE",
				"draft_body_cn":          "LEAK_DRAFT_BODY",
				"hidden_count":           3,
				"private_count":          2,
			},
			map[string]any{
				"ritual_id": "rit_private", "title_cn": "LEAK_PRIVATE_RITUAL",
				"status": "provisional_custom", "visibility": "private", "omission_debt": 5,
			},
			map[string]any{
				"ritual_id": "rit_missing_vis", "title_cn": "LEAK_MISSING_VIS",
				"status": "faded_quietly",
			},
			map[string]any{
				"ritual_id": "rit_unshared", "title_cn": "LEAK_UNSHARED_RITUAL",
				"status": "reused_variant", "visibility": "shared", "shared": false,
			},
			map[string]any{
				"ritual_id": "rit_faded", "title_cn": "早起先拉开窗帘",
				"status": "faded_quietly", "visibility": "shared",
				"variant_note_cn": "天气冷时晚十分钟",
			},
		},
	}

	scrubbed := scrubPartnerEmergentEchoes(raw)
	encoded, err := json.Marshal(scrubbed)
	if err != nil {
		t.Fatalf("marshal scrubbed echoes: %v", err)
	}
	for _, leak := range []string{
		"LEAK_", "source_work_ref", "streak_days", "habit_score",
		"private_note", "draft_body_cn", "hidden_count", "private_count",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("scrubbed personal rituals leaked %q: %s", leak, encoded)
		}
	}

	arr, ok := scrubbed["personal_rituals"].([]any)
	if !ok {
		t.Fatalf("expected personal_rituals array, got %+v", scrubbed["personal_rituals"])
	}
	if len(arr) != 2 {
		t.Fatalf("expected exactly 2 shared personal rituals, got %d (%+v)", len(arr), arr)
	}

	byID := map[string]map[string]any{}
	for _, item := range arr {
		m, _ := item.(map[string]any)
		id, _ := m["ritual_id"].(string)
		byID[id] = m
	}
	kept, ok := byID["rit_keep"]
	if !ok {
		t.Fatalf("expected shared technique_retained ritual to survive, got %+v", arr)
	}
	if kept["status"] != "technique_retained" || kept["title_cn"] != "泡茶前先温一下杯" {
		t.Fatalf("shared technique_retained ritual lost core fields: %+v", kept)
	}
	if kept["context_scope_cn"] != "周末慢一点的时候" || kept["variant_note_cn"] != "换成玻璃杯也顺手" ||
		kept["origin_trace_cn"] != "一起在窗边喝过一次" || kept["linked_genealogy_id"] != "cg_01" ||
		kept["updated_at"] != "2026-11-16" {
		t.Fatalf("shared ritual lost whitelisted detail fields: %+v", kept)
	}
	if kept["omission_debt"] != 0 {
		t.Fatalf("omission_debt must be forced to 0, got %+v", kept["omission_debt"])
	}
	if kept["auto_declared_by_count"] != false {
		t.Fatalf("auto_declared_by_count must be forced false, got %+v", kept["auto_declared_by_count"])
	}
	for _, forbidden := range []string{
		"source_work_ref", "streak_days", "habit_score", "private_note", "draft_body_cn",
		"hidden_count", "private_count", "visibility",
	} {
		if _, present := kept[forbidden]; present {
			t.Fatalf("kept ritual must not carry %q: %+v", forbidden, kept)
		}
	}
	faded, ok := byID["rit_faded"]
	if !ok || faded["status"] != "faded_quietly" || faded["variant_note_cn"] != "天气冷时晚十分钟" {
		t.Fatalf("expected faded_quietly shared ritual kept cleanly, got %+v", arr)
	}
	if faded["omission_debt"] != 0 || faded["auto_declared_by_count"] != false {
		t.Fatalf("faded ritual must carry zero debt markers: %+v", faded)
	}
	for _, gone := range []string{"rit_private", "rit_missing_vis", "rit_unshared"} {
		if _, still := byID[gone]; still {
			t.Fatalf("private/missing/unshared ritual %q must be dropped entirely, got %+v", gone, arr)
		}
	}
}

func TestV08EmergentEchoesRefusesCuratePersonalRitualPartnerAction(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, closedPort)
	const route = "/api/v08/emergent-echoes"
	for _, body := range []string{
		`{"action":"curate_personal_ritual","ritual_id":"rit_01"}`,
		`{"action":"curate_personal_ritual","ritual_id":"rit_01","status":"technique_retained"}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "SUBJECT_ONLY_ACTION" {
			t.Fatalf("partner curate_personal_ritual expected 403 SUBJECT_ONLY_ACTION, got %d %s", code, raw)
		}
	}
}

func v08TestContainsEmoji(s string) bool {
	for _, r := range s {
		switch {
		case r >= 0x1F000 && r <= 0x1FAFF,
			r >= 0x2600 && r <= 0x27BF,
			r >= 0x2B00 && r <= 0x2BFF,
			r == 0xFE0F, r == 0x20E3, r == 0x200D:
			return true
		}
	}
	return false
}

func TestV08PersonalRitualsWebWiringClean(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"v08PersonalRitualsBlock",
		"v08PersonalRitualsList",
		"renderV08PersonalRituals",
		"小习惯与技法保留（省略不欠债 · 淡了也不会白费）",
		"临时顺手做法",
		"跨场景变体复用",
		"平静淡出 · 零欠债",
		"兴趣淡了但做法仍在",
		"只提供一次考虑机会",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected personal-rituals wiring marker %q in web/index.html", marker)
		}
	}

	regionOf := func(startMarker, endMarker string) string {
		start := strings.Index(html, startMarker)
		if start < 0 {
			t.Fatalf("missing start marker %q", startMarker)
		}
		end := strings.Index(html[start:], endMarker)
		if end <= 0 {
			t.Fatalf("missing end marker %q after %q", endMarker, startMarker)
		}
		return html[start : start+end]
	}

	// 区块必须紧贴 #v08CraftGenealogyBlock 之后、#v08DayDirectionsBlock 之前。
	craftPos := strings.Index(html, `id="v08CraftGenealogyBlock"`)
	ritualPos := strings.Index(html, `id="v08PersonalRitualsBlock"`)
	dayPos := strings.Index(html, `id="v08DayDirectionsBlock"`)
	if !(craftPos >= 0 && ritualPos > craftPos && dayPos > ritualPos) {
		t.Fatalf("personal-rituals block must sit directly below craft genealogy block")
	}
	blockRegion := regionOf(`id="v08PersonalRitualsBlock"`, `id="v08DayDirectionsBlock"`)
	if !strings.Contains(blockRegion, "v08PersonalRitualsList") {
		t.Fatalf("personal-rituals block missing list mount")
	}
	for _, banned := range []string{
		"她", "千代", "source_work_ref", "streak_days", "habit_score",
		"private_", "draft_", "🙂", "✨", "🫶", "😊", "💡",
	} {
		if strings.Contains(blockRegion, banned) {
			t.Fatalf("personal-rituals markup must stay clean, found %q", banned)
		}
	}
	if v08TestContainsEmoji(blockRegion) {
		t.Fatalf("personal-rituals markup must contain zero emoji: %s", blockRegion)
	}

	funcRegion := regionOf("function renderV08PersonalRituals(items){", "function renderV08EmergentEchoes(doc){")
	if !strings.Contains(funcRegion, "v08PersonalRitualsBlock") || !strings.Contains(funcRegion, "v08PersonalRitualsList") {
		t.Fatalf("renderV08PersonalRituals must wire block and list ids")
	}
	if !strings.Contains(funcRegion, "'shared'") {
		t.Fatalf("renderV08PersonalRituals must guard on shared visibility")
	}
	if v08TestContainsEmoji(funcRegion) {
		t.Fatalf("renderV08PersonalRituals must contain zero emoji")
	}
	if !strings.Contains(html, "renderV08PersonalRituals(ok ? rituals : [])") {
		t.Fatalf("renderV08EmergentEchoes must invoke renderV08PersonalRituals")
	}
	if !strings.Contains(html, "data.personal_rituals") {
		t.Fatalf("expected personal_rituals source read in web/index.html")
	}
}
