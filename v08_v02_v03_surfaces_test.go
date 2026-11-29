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

func TestV08EncountersOfflineAndUpstream404GracefulDegradation(t *testing.T) {
	// 找一个已关闭的空闲本地端口模拟上游完全离线
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)
	const route = "/api/v08/v03-encounters"

	validDrop := `{"action":"drop_shared_material","title_cn":"檐口旧笔记","excerpt_cn":"檐口挑出约一米时风压会明显变化"}`
	validWithdraw := `{"action":"withdraw_shared_material","material_id":"mat_01"}`

	codeG, rawG, docG := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, route, "")
	if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true || docG["supported"] != false {
		t.Fatalf("offline GET expected 200 ok:false unavailable:true, got %d %s", codeG, rawG)
	}
	if rsn, _ := docG["reason"].(string); strings.TrimSpace(rsn) == "" {
		t.Fatalf("offline GET expected non-empty Chinese reason, got %s", rawG)
	}

	for _, body := range []string{validDrop, validWithdraw} {
		codeP, rawP, docP := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodPost, route, body)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true {
			t.Fatalf("offline POST %s expected 200 unavailable:true, got %d %s", body, codeP, rawP)
		}
	}

	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		codeM, _, _ := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, method, route, "")
		if codeM != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, codeM)
		}
	}

	// 上游在线但路由级 404 时同样优雅降级为 200 unavailable:true
	mock404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"{{SECRET_enc404aa}}"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"error":"NOT_FOUND"}`))
	}))
	defer mock404.Close()

	d404, base404, sess404, client404 := startAuthedTestDesktop(t, v08TestPort(t, mock404))
	codeG, rawG, docG = doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodGet, route, "")
	if codeG != http.StatusOK || docG["ok"] != false || docG["unavailable"] != true {
		t.Fatalf("404 GET expected 200 unavailable:true, got %d %s", codeG, rawG)
	}
	for _, body := range []string{validDrop, validWithdraw} {
		codeP, rawP, docP := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodPost, route, body)
		if codeP != http.StatusOK || docP["ok"] != false || docP["unavailable"] != true {
			t.Fatalf("404 POST %s expected 200 unavailable:true, got %d %s", body, codeP, rawP)
		}
	}
}

func TestV08EncountersMalformedWhitelistAndStrictFields(t *testing.T) {
	var mu sync.Mutex
	upstreamPostCount := 0

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"{{SECRET_encstrict}}"}`))
			return
		}
		if r.Method == http.MethodPost {
			mu.Lock()
			upstreamPostCount++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/v03-encounters"

	// 1) 畸形 JSON、空包、null、数组、尾随垃圾与缺失 action 一律 400
	for _, bad := range []string{"", "null", "[1,2]", "{bad", `{"a":1}{"b":2}`, `{}`, `{"action":""}`, `{"action":123}`} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
		if code != http.StatusBadRequest || doc["ok"] != false || (doc["reason"] != "BAD_JSON" && doc["reason"] != "MISSING_ACTION") {
			t.Fatalf("malformed %q expected 400 ok:false, got %d %s", bad, code, raw)
		}
	}

	// 2) 只放行伴侣侧两种动作；主体动作一律 403 FORBIDDEN_PARTNER_ACTION
	for _, act := range []string{"record_first_glance", "revisit_with_question", "open_or_use_shared_material", "use_shared_material", "note_partial_disagreement"} {
		body := `{"action":"` + act + `","target_ref":"old_book_01"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("action %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", act, code, raw)
		}
	}

	// 3) 偷塞主体身份 / 可见性字段一律 400 INVALID_FIELDS
	for _, banned := range []string{"uid", "author_side", "by", "actor", "subject", "capability", "capability_token", "visibility"} {
		body := `{"action":"drop_shared_material","title_cn":"檐口旧笔记","excerpt_cn":"一小段摘录","` + banned + `":"partner"}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "INVALID_FIELDS" {
			t.Fatalf("forbidden field %q expected 400 INVALID_FIELDS, got %d %s", banned, code, raw)
		}
	}

	// 4) 标题 / 摘录长度、页码区间与话题标签严格校验
	overTitle := strings.Repeat("题", 81)
	overExcerpt := strings.Repeat("录", 601)
	for _, body := range []string{
		`{"action":"drop_shared_material","title_cn":"檐口旧笔记"}`,
		`{"action":"drop_shared_material","title_cn":"","excerpt_cn":"一段摘录"}`,
		`{"action":"drop_shared_material","title_cn":"檐口旧笔记","excerpt_cn":"   "}`,
		`{"action":"drop_shared_material","title_cn":"` + overTitle + `","excerpt_cn":"一段摘录"}`,
		`{"action":"drop_shared_material","title_cn":"檐口旧笔记","excerpt_cn":"` + overExcerpt + `"}`,
		`{"action":"drop_shared_material","title_cn":"檐口旧笔记","excerpt_cn":"一段摘录","topic_tag":""}`,
		`{"action":"withdraw_shared_material"}`,
		`{"action":"withdraw_shared_material","material_id":"   "}`,
		`{"action":"withdraw_shared_material","material_id":"` + strings.Repeat("m", 97) + `"}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false {
			t.Fatalf("invalid field body expected 400 ok:false, got %d %s", code, raw)
		}
	}

	// 5) page_count 严格 1..99 整数
	for _, pc := range []string{"0", "100", "true", `"abc"`, "5.5"} {
		body := `{"action":"drop_shared_material","title_cn":"檐口旧笔记","excerpt_cn":"一段摘录","page_count":` + pc + `}`
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["reason"] != "INVALID_PAGE_COUNT" {
			t.Fatalf("page_count %s expected 400 INVALID_PAGE_COUNT, got %d %s", pc, code, raw)
		}
	}

	mu.Lock()
	gotUpstream := upstreamPostCount
	mu.Unlock()
	if gotUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls on 400/403 rejections, got %d", gotUpstream)
	}
}

func TestV08EncountersPoisonedUpstreamZeroPrivacyLeak(t *testing.T) {
	mockPoisoned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/phone/v03/encounters" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"data": map[string]any{
				"encounters": []any{
					map[string]any{
						"encounter_id": "enc_pub", "target_ref": "old_book_01", "target_title_cn": "旧书与书页",
						"stage": "QUESTION_DRIVEN_REVISIT", "seen_pages": 12, "total_pages": 40,
						"unseen_pages_withheld": 28, "current_impression_cn": "比第一次看懂了不少",
						"active_question_cn": "檐口为什么总是向外挑", "noticed_detail_cn": "纸页边缘有旧水渍",
						"partial_disagreement_kept": true, "shared": true,
					},
					map[string]any{
						"encounter_id": "enc_priv_1", "target_title_cn": "LEAK_PRIVATE_ENCOUNTER",
						"stage": "FIRST_GLANCE", "shared": false,
					},
					map[string]any{
						"encounter_id": "enc_priv_2", "target_title_cn": "LEAK_VISIBLE_PRIVATE_ENCOUNTER",
						"stage": "NUANCED_RECOGNITION", "visibility": "private",
					},
					map[string]any{
						"encounter_id": "enc_priv_3", "target_title_cn": "LEAK_SUBJECT_ONLY_ENCOUNTER",
						"stage": "FIRST_GLANCE", "visibility": "subject_only",
					},
				},
				"shared_materials": []any{
					map[string]any{
						"material_id": "mat_pub", "title_cn": "檐口出挑比例旧笔记",
						"excerpt_cn": "檐口挑出约一米时风压会明显变化", "topic_tag": "木构与风",
						"page_count": 3, "status": "RECEIVED_UNOPENED", "opened_pages": 0,
					},
					map[string]any{
						"material_id": "mat_withdrawn", "title_cn": "LEAK_WITHDRAWN_MATERIAL",
						"excerpt_cn": "LEAK_WITHDRAWN_EXCERPT", "status": "WITHDRAWN",
					},
					map[string]any{
						"material_id": "mat_priv", "title_cn": "LEAK_PRIVATE_MATERIAL",
						"excerpt_cn": "LEAK_PRIVATE_EXCERPT", "status": "OPENED_PARTIAL", "private_only": true,
					},
				},
				"npc_errands_and_hearsay": []any{
					map[string]any{
						"entry_id": "npc_pub", "npc_id": "aunt_wang", "npc_label_cn": "王婶",
						"kind": "hearsay", "summary_cn": "听说码头那边要修新的木栈道",
						"hearsay_source_cn": "卖鱼的阿伯", "verified_in_person": false,
					},
					map[string]any{
						"entry_id": "npc_errand", "npc_id": "carpenter", "npc_label_cn": "木匠师傅",
						"kind": "ongoing_errand", "summary_cn": "正在刨一块老榆木板",
						"verified_in_person": true,
					},
					map[string]any{
						"entry_id": "npc_priv", "npc_label_cn": "LEAK_PRIVATE_NPC",
						"kind": "hearsay", "shared": false,
					},
				},
				"hidden_count":  7,
				"private_count": 3,
			},
		})
	}))
	defer mockPoisoned.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockPoisoned))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v08/v03-encounters", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET poisoned upstream failed: %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_", "hidden_count", "private_count", "unshared_count", "WITHDRAWN"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("v08 v03-encounters leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{"旧书与书页", "檐口为什么总是向外挑", "比第一次看懂了不少", "檐口出挑比例旧笔记", "王婶", "木匠师傅"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("v08 v03-encounters lost public item %q: %s", keep, raw)
		}
	}

	data, _ := doc["data"].(map[string]any)
	if enc, ok := data["encounters"].([]any); !ok || len(enc) != 1 {
		t.Fatalf("expected exactly 1 public encounter, got %+v", data["encounters"])
	}
	if mats, ok := data["shared_materials"].([]any); !ok || len(mats) != 1 {
		t.Fatalf("expected exactly 1 public shared material, got %+v", data["shared_materials"])
	}
	if npc, ok := data["npc_errands_and_hearsay"].([]any); !ok || len(npc) != 2 {
		t.Fatalf("expected exactly 2 public npc entries, got %+v", data["npc_errands_and_hearsay"])
	}
}

func TestV08EncountersPositiveProxyCleanPayloadAndNamedRefusals(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"{{SECRET_encpos}}"}`))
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
			if m["action"] == "withdraw_shared_material" && m["material_id"] == "mat_subject_owned" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"ok":false,"reason":"这页材料不是你放过去的","reason_code":"AUTHOR_MISMATCH"}`))
				return
			}
			if m["action"] == "withdraw_shared_material" && m["material_id"] == "mat_missing" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"ok":false,"reason":"这页材料已经安静收回了","reason_code":"MATERIAL_NOT_FOUND"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"applied_action":"` + m["action"].(string) + `"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/v03-encounters"

	fullDrop := `{"action":"drop_shared_material","title_cn":"  檐口旧笔记  ","excerpt_cn":"  檐口挑出约一米时风压会明显变化  ","topic_tag":"木构与风","page_count":2,"operation_key":"forged_key","extra_secret":"drop_me"}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, fullDrop)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("drop_shared_material expected 200 ok:true, got %d %s", code, raw)
	}

	minimalDrop := `{"action":"drop_shared_material","title_cn":"一阵风后的窗边记录","excerpt_cn":"窗框缝里落了些细灰"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, minimalDrop)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("minimal drop expected 200 ok:true, got %d %s", code, raw)
	}

	withdrawOwn := `{"action":"withdraw_shared_material","material_id":"mat_own","operation_key":"forged"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, withdrawOwn)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("withdraw own expected 200 ok:true, got %d %s", code, raw)
	}

	// 误收对方材料：409 AUTHOR_MISMATCH 如实透传
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, `{"action":"withdraw_shared_material","material_id":"mat_subject_owned"}`)
	if code != http.StatusOK || doc["ok"] != false || doc["reason_code"] != "AUTHOR_MISMATCH" || doc["unavailable"] == true {
		t.Fatalf("AUTHOR_MISMATCH expected honest ok:false passthrough, got %d %s", code, raw)
	}
	if rsn, _ := doc["reason"].(string); !strings.Contains(rsn, "不是") {
		t.Fatalf("expected friendly Chinese AUTHOR_MISMATCH reason, got %s", raw)
	}

	// 业务级 404 MATERIAL_NOT_FOUND 不吞
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, `{"action":"withdraw_shared_material","material_id":"mat_missing"}`)
	if code != http.StatusOK || doc["ok"] != false || doc["reason_code"] != "MATERIAL_NOT_FOUND" || doc["unavailable"] == true {
		t.Fatalf("MATERIAL_NOT_FOUND expected honest ok:false passthrough, got %d %s", code, raw)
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
	if len(gotCalls) != 5 {
		t.Fatalf("expected 5 upstream POST calls, got %d", len(gotCalls))
	}
	for _, c := range gotCalls {
		if c.path != "/api/phone/v03/encounters" {
			t.Fatalf("unexpected upstream path %q", c.path)
		}
	}

	c0 := gotCalls[0].payload
	if c0["action"] != "drop_shared_material" || c0["title_cn"] != "檐口旧笔记" ||
		c0["excerpt_cn"] != "檐口挑出约一米时风压会明显变化" || c0["topic_tag"] != "木构与风" ||
		c0["page_count"] != float64(2) {
		t.Fatalf("unexpected clean drop payload: %+v", c0)
	}
	opKey, _ := c0["operation_key"].(string)
	if !strings.HasPrefix(opKey, "desk-v08enc-") || opKey == "forged_key" {
		t.Fatalf("unexpected operation_key %q", opKey)
	}
	for _, banned := range []string{"extra_secret", "uid", "visibility", "author_side", "by", "actor", "subject", "capability"} {
		if _, leaked := c0[banned]; leaked {
			t.Fatalf("drop payload leaked forbidden field %q: %+v", banned, c0)
		}
	}
	if len(c0) != 6 {
		t.Fatalf("expected exactly 6 clean drop fields, got %+v", c0)
	}

	c1 := gotCalls[1].payload
	if c1["title_cn"] != "一阵风后的窗边记录" {
		t.Fatalf("unexpected minimal drop payload: %+v", c1)
	}
	if _, hasTopic := c1["topic_tag"]; hasTopic {
		t.Fatalf("minimal drop should not forward topic_tag, got %+v", c1)
	}
	if _, hasPages := c1["page_count"]; hasPages {
		t.Fatalf("minimal drop should not forward page_count, got %+v", c1)
	}
	if len(c1) != 4 {
		t.Fatalf("expected exactly 4 clean minimal fields, got %+v", c1)
	}

	c2 := gotCalls[2].payload
	if c2["action"] != "withdraw_shared_material" || c2["material_id"] != "mat_own" {
		t.Fatalf("unexpected withdraw payload: %+v", c2)
	}
	opKey2, _ := c2["operation_key"].(string)
	if !strings.HasPrefix(opKey2, "desk-v08enc-") || opKey2 == "forged" {
		t.Fatalf("unexpected withdraw operation_key %q", opKey2)
	}
	if len(c2) != 3 {
		t.Fatalf("expected exactly 3 clean withdraw fields, got %+v", c2)
	}
}

func TestV02DeepShareInquiryClueProxyAndValidation(t *testing.T) {
	type capturedCall struct {
		path    string
		payload map[string]any
	}
	var (
		mu    sync.Mutex
		calls []capturedCall
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"{{SECRET_inqclue}}"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{path: r.URL.Path, payload: m})
			mu.Unlock()
			if m["inquiry_id"] == "inq_missing" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"ok":false,"reason":"这条疑问已经合上了","reason_code":"INQUIRY_NOT_FOUND"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"inquiry_id":"` + m["inquiry_id"].(string) + `"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v07/v02-agency-depth"

	// 1) 缺 inquiry_id 或 clue_text 一律 400
	for _, body := range []string{
		`{"action":"share_inquiry_clue","clue_text":"只在雨天出现的车票"}`,
		`{"action":"share_inquiry_clue","inquiry_id":"inq_01"}`,
		`{"action":"share_inquiry_clue","inquiry_id":"","clue_text":"只在雨天出现的车票"}`,
		`{"action":"share_inquiry_clue","inquiry_id":"inq_01","clue_text":"   "}`,
		`{"action":"share_inquiry_clue","inquiry_id":"` + strings.Repeat("i", 97) + `","clue_text":"只在雨天出现的车票"}`,
		`{"action":"share_inquiry_clue","inquiry_id":"inq_01","clue_text":"` + strings.Repeat("线", 161) + `"}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "MISSING_REQUIRED_FIELDS" {
			t.Fatalf("invalid inquiry clue body expected 400 MISSING_REQUIRED_FIELDS, got %d %s", code, raw)
		}
	}

	// 2) 正常转发：从零组装干净载荷（裁剪空白、丢弃夹带字段、重置 operation_key）
	body := `{"action":"share_inquiry_clue","inquiry_id":"  inq_01  ","clue_text":"  旧书里夹着一张雨天车票  ","topic":"雨天阅读","uid":"forged","extra_secret":"drop_me"}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("share_inquiry_clue expected 200 ok:true, got %d %s", code, raw)
	}

	// 3) 业务级 404 INQUIRY_NOT_FOUND 如实透传
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, `{"action":"share_inquiry_clue","inquiry_id":"inq_missing","clue_text":"一条迟到的线索"}`)
	if code != http.StatusOK || doc["ok"] != false || doc["reason_code"] != "INQUIRY_NOT_FOUND" || doc["unavailable"] == true {
		t.Fatalf("INQUIRY_NOT_FOUND expected honest ok:false passthrough, got %d %s", code, raw)
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("expected 2 upstream POST calls, got %d", len(gotCalls))
	}
	c0 := gotCalls[0].payload
	if c0["action"] != "share_inquiry_clue" || c0["inquiry_id"] != "inq_01" || c0["clue_text"] != "旧书里夹着一张雨天车票" {
		t.Fatalf("unexpected clean inquiry clue payload: %+v", c0)
	}
	opKey, _ := c0["operation_key"].(string)
	if !strings.HasPrefix(opKey, "desk-v02ad-") {
		t.Fatalf("unexpected operation_key %q", opKey)
	}
	for _, banned := range []string{"uid", "extra_secret", "topic", "author_side", "visibility", "by", "actor", "subject", "capability"} {
		if _, leaked := c0[banned]; leaked {
			t.Fatalf("inquiry clue payload leaked forbidden field %q: %+v", banned, c0)
		}
	}
	if len(c0) != 4 {
		t.Fatalf("expected exactly 4 clean inquiry clue fields, got %+v", c0)
	}
}

func TestV02DeepAgencyAndRuntimeSurfacesPreservedAndScrubbed(t *testing.T) {
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"{{SECRET_agrt}}"}`))
			return
		}
		switch r.URL.Path {
		case "/api/phone/v02/agency-depth":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"inquiries": []any{
						map[string]any{
							"inquiry_id": "inq_pub", "question": "为什么雨前的风总从巷口来",
							"topic_tag": "天气", "status": "INVESTIGATING", "shared": true,
							"candidate_explanations": []any{
								map[string]any{"hypothesis_id": "h1", "summary_cn": "巷口更开阔", "stance": "supported"},
								map[string]any{"hypothesis_id": "h2", "summary_cn": "只是错觉", "stance": "ruled_out"},
							},
							"next_evidence_needed": "再记两次风向", "step_budget": 5, "steps_spent": 2,
							"partner_clues": []any{map[string]any{"clue_id": "c1", "clue_text": "晾衣绳老是往南偏", "at": "2026-11-16T09:00:00+08:00"}},
						},
						map[string]any{
							"inquiry_id": "inq_priv", "question": "LEAK_PRIVATE_INQUIRY",
							"status": "OPEN", "shared": false, "hidden_count": 2,
						},
					},
					"p12_autobiographical_narrative": map[string]any{
						"chapters":             []any{map[string]any{"title_cn": "搬进凪浦的第一个秋天", "summary_cn": "把窗边收拾出来", "private_note": "LEAK_CHAPTER_PRIVATE"}},
						"turning_points":       []any{"决定留下那本旧书"},
						"recurring_motifs":     []any{"雨前的风", "旧木头的味道"},
						"narrative_horizon":    "眼下只写到这个秋天",
						"attested_source_refs": []any{"letter_01"},
						"llm_calls":            0,
						"hidden_count":         4,
					},
					"hidden_count":  3,
					"private_count": 2,
				},
			})
		case "/api/phone/v02/runtime-migration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"annual_decay_matrix_22": map[string]any{
						"total_categories": 22,
						"categories_by_domain": map[string]any{
							"daily": 6, "craft": 5, "social": 6, "body": 5,
						},
						"entries": []any{
							map[string]any{"label_cn": "晚饭后的散步", "domain": "daily", "status": "active", "private_note": "LEAK_DECAY_NOTE"},
							map[string]any{"label_cn": "周末远行", "domain": "daily", "status": "quiet", "shared": false},
						},
						"summary":      map[string]any{"summary_cn": "大部分相处节奏仍然自然"},
						"hidden_count": 5,
					},
					"antipuppet_scorecard": map[string]any{
						"schema":                  "v1",
						"overall_risk":            "MEDIUM",
						"averaging_forbidden":     true,
						"hard_fail_triggers_high": true,
						"llm_calls":               0,
						"dimensions":              []any{map[string]any{"dim_id": "d1", "label_cn": "是否会替对方做决定", "risk": "LOW", "summary_cn": "多数时候会先问一句"}},
						"r0_r5_checks":            []any{map[string]any{"stage": "R0", "title_cn": "先问再动", "passed": true, "note_cn": "没有越界代劳"}},
						"private_note":            "LEAK_SCORECARD_PRIVATE",
						"hidden_count":            2,
					},
				},
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-agency-depth", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("agency-depth GET failed: %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_", "hidden_count", "private_count"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("agency-depth leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{"为什么雨前的风总从巷口来", "搬进凪浦的第一个秋天", "雨前的风", "晾衣绳老是往南偏"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("agency-depth lost public surface %q: %s", keep, raw)
		}
	}
	adData, _ := doc["data"].(map[string]any)
	if inq, ok := adData["inquiries"].([]any); !ok || len(inq) != 1 {
		t.Fatalf("expected exactly 1 shared inquiry, got %+v", adData["inquiries"])
	}
	if _, ok := adData["p12_autobiographical_narrative"].(map[string]any); !ok {
		t.Fatalf("expected p12_autobiographical_narrative preserved, got %+v", adData)
	}

	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("runtime-migration GET failed: %d %s", code, raw)
	}
	for _, leak := range []string{"LEAK_", "hidden_count", "private_note"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("runtime-migration leaked %q: %s", leak, raw)
		}
	}
	rmData, _ := doc["data"].(map[string]any)
	decay, ok := rmData["annual_decay_matrix_22"].(map[string]any)
	if !ok {
		t.Fatalf("expected annual_decay_matrix_22 preserved, got %+v", rmData)
	}
	if total := decay["total_categories"]; total != float64(22) {
		t.Fatalf("expected total_categories 22, got %+v", total)
	}
	for _, keep := range []string{"晚饭后的散步", "大部分相处节奏仍然自然"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("runtime-migration lost decay surface %q: %s", keep, raw)
		}
	}
	if strings.Contains(raw, "周末远行") {
		t.Fatalf("runtime-migration must drop unshared decay entry, got %s", raw)
	}
	scorecard, ok := rmData["antipuppet_scorecard"].(map[string]any)
	if !ok {
		t.Fatalf("expected antipuppet_scorecard preserved, got %+v", rmData)
	}
	if scorecard["overall_risk"] != "MEDIUM" {
		t.Fatalf("expected overall_risk MEDIUM, got %+v", scorecard["overall_risk"])
	}
	for _, keep := range []string{"是否会替对方做决定", "先问再动", "多数时候会先问一句"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("runtime-migration lost scorecard surface %q: %s", keep, raw)
		}
	}
}

func TestV02DeepCommonGroundRecallOfflineDegrade(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)
	for _, route := range []string{"/api/v07/v02-common-ground", "/api/v07/v02-recall-projection"} {
		code, raw, doc := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, route, "")
		if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true {
			t.Fatalf("offline GET %s expected 200 unavailable:true, got %d %s", route, code, raw)
		}
		codePut, _, _ := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodPut, route, "")
		if codePut != http.StatusMethodNotAllowed {
			t.Fatalf("PUT %s expected 405, got %d", route, codePut)
		}
	}
}

func TestV08V02V03SurfacesWebHTMLWiringPronounNeutral(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"homeV03EncountersStrip",
		"homeV03EncountersDrawer",
		"tileV03Encounters",
		"tileV03SharedMaterials",
		"tileV03NpcHearsay",
		"btnCloseV03EncountersDrawer",
		"v08EncountersList",
		"v08SharedMaterialsList",
		"v08NpcErrandsList",
		"v03MaterialTitle",
		"v03MaterialExcerpt",
		"v03MaterialPages",
		"btnV03DropSharedMaterial",
		"data-v08-withdraw-material",
		"loadV08Encounters",
		"/api/v08/v03-encounters",
		"drop_shared_material",
		"withdraw_shared_material",
		"v02InquiriesList",
		"v02P12NarrativeList",
		"v02CommonGroundList",
		"v02RecallProjectionList",
		"v02DecayMatrix22List",
		"v02AntipuppetScorecardList",
		"btnV02ShareInquiryClue",
		"v02InquiryClueTarget",
		"share_inquiry_clue",
		"/api/v07/v02-common-ground",
		"/api/v07/v02-recall-projection",
		"partner_clarify",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected new surface marker %q in web/index.html", marker)
		}
	}

	start := strings.Index(html, `id="homeV03EncountersStrip"`)
	if start < 0 {
		t.Fatalf("missing #homeV03EncountersStrip")
	}
	end := strings.Index(html[start:], `id="homeV02DeepStrip"`)
	if end <= 0 {
		t.Fatalf("missing end anchor #homeV02DeepStrip after encounters strip")
	}
	region := html[start : start+end]
	for _, banned := range []string{"她", "千代"} {
		if strings.Contains(region, banned) {
			t.Fatalf("v0.3 encounters region must stay pronoun-neutral, found hardcoded %q", banned)
		}
	}
	for _, code := range []string{"RECEIVED_UNOPENED", "NUANCED_RECOGNITION", "BUDGET_EXHAUSTED", "ruled_out", "FIRST_GLANCE", "QUESTION_DRIVEN_REVISIT"} {
		if strings.Contains(region, code) {
			t.Fatalf("encounters markup must not expose raw English code %q", code)
		}
	}
	if !strings.Contains(region, "data-pron-tpl=") || !strings.Contains(region, "{p}") {
		t.Fatalf("expected pronoun-neutral data-pron-tpl templates in encounters region")
	}

	// 新增中文白话状态标签必须存在于 JS（不得只剩英文枚举）
	for _, phrase := range []string{
		"第一次在柜台遇见", "带着疑问再走近", "比先前懂得更细",
		"刚放到手边、还没翻", "翻了一部分", "已经挪进创作里用",
		"像那么回事", "有根据", "已排除",
		"风险低", "多留意", "需调整",
		"手头正忙着的事", "只是听来的",
	} {
		if !strings.Contains(html, phrase) {
			t.Fatalf("expected plain Chinese label %q in web/index.html", phrase)
		}
	}
}
