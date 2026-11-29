package main

// v08_matter_stage_test.go：桌面端「屋里空间、餐厨冰箱与自由摆放」接线验收
//   - 3 个新伴侣动作的严格白名单、畸形请求 400、夹带身份字段 400；
//   - 禁止私人抽屉（INVALID_TARGET）与主体动作（403 FORBIDDEN_PARTNER_ACTION）；
//   - 业务级 404 / 409 携带 reason_code 时如实透传，路由级 404 与离线继续优雅降级；
//   - data.matter_space 的深层隐私剥离；
//   - web/index.html 新增控件接线与中性文案扫描。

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
	"unicode"
)

func TestV08MatterStagePartnerActionWhitelistAndGuard(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-mat-stage"}`))
			return
		}
		if r.Method == http.MethodPost {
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
	const route = "/api/v08/living-traces"

	rejectCases := []struct {
		body   string
		code   int
		reason string
	}{
		// 必填项缺失
		{`{"action":"partner_bring_item","item_kind":"ingredient","target_parent_id":"home_desk"}`, 400, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"partner_bring_item","label_cn":"草莓","target_parent_id":"home_desk"}`, 400, "INVALID_ITEM_KIND"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"bomb","target_parent_id":"home_desk"}`, 400, "INVALID_ITEM_KIND"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient"}`, 400, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"   "}`, 400, "MISSING_REQUIRED_FIELDS"},
		// 超长字段
		{`{"action":"partner_bring_item","label_cn":"` + strings.Repeat("莓", 61) + `","item_kind":"ingredient","target_parent_id":"home_desk"}`, 400, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"` + strings.Repeat("z", 81) + `"}`, 400, "MISSING_REQUIRED_FIELDS"},
		// 私人抽屉与私密目标一律 INVALID_TARGET
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"subject_private_drawer"}`, 400, "INVALID_TARGET"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"partner_private_shelf"}`, 400, "INVALID_TARGET"},
		{`{"action":"partner_move_shared_object","object_id":"pen_01","target_parent_id":"subject_private_drawer"}`, 400, "INVALID_TARGET"},
		{`{"action":"partner_move_shared_object","object_id":"pen_01","target_parent_id":"private_corner"}`, 400, "INVALID_TARGET"},
		// 可选字段严格校验
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_desk","portions":0}`, 400, "INVALID_PORTIONS"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_desk","portions":13}`, 400, "INVALID_PORTIONS"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_desk","portions":"two"}`, 400, "INVALID_PORTIONS"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_desk","cook_state":"microwaved"}`, 400, "INVALID_COOK_STATE"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_desk","thermal":"boiling"}`, 400, "INVALID_THERMAL"},
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_desk","lent_to_subject":"yes"}`, 400, "INVALID_LENT_TO_SUBJECT"},
		// 另外两个动作的必填项
		{`{"action":"partner_move_shared_object","object_id":"pen_01"}`, 400, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"partner_move_shared_object","object_id":"` + strings.Repeat("o", 97) + `","target_parent_id":"home_desk"}`, 400, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"partner_propose_use","object_id":"ceramic_cup_01"}`, 400, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"partner_propose_use","object_id":"ceramic_cup_01","proposed_use_cn":"   "}`, 400, "MISSING_REQUIRED_FIELDS"},
		// 夹带主体身份 / 可见性字段一律 400 INVALID_FIELDS
		{`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_desk","visibility":"shared"}`, 400, "INVALID_FIELDS"},
		{`{"action":"partner_move_shared_object","object_id":"pen_01","target_parent_id":"home_desk","subject":"self"}`, 400, "INVALID_FIELDS"},
		{`{"action":"partner_propose_use","object_id":"ceramic_cup_01","proposed_use_cn":"插画笔","author_side":"partner"}`, 400, "INVALID_FIELDS"},
		// 主体动作与未知动作一律 403
		{`{"action":"compose_open_act","intent_cn":"做顿饭"}`, 403, "FORBIDDEN_PARTNER_ACTION"},
		{`{"action":"respond_proposed_use","object_id":"ceramic_cup_01","decision":"adopt"}`, 403, "FORBIDDEN_PARTNER_ACTION"},
		{`{"action":"introduce_item","label_cn":"草莓"}`, 403, "FORBIDDEN_PARTNER_ACTION"},
	}
	for _, tc := range rejectCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, tc.body)
		if code != tc.code || doc["ok"] != false || doc["reason"] != tc.reason {
			t.Fatalf("body %s expected %d reason %s, got %d %s", tc.body, tc.code, tc.reason, code, raw)
		}
	}
	mu.Lock()
	rejectedUpstream := len(calls)
	mu.Unlock()
	if rejectedUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls on 400/403 rejections, got %d", rejectedUpstream)
	}

	// 合法的三类动作：从零重建干净荷载，绝不转发夹带字段，operation_key 必须重新铸造。
	validBodies := []string{
		`{"action":"partner_bring_item","label_cn":"  一小盒草莓  ","item_kind":"ingredient","target_parent_id":"home_fridge","portions":2,"cook_state":"raw","thermal":"cold","lent_to_subject":true,"operation_key":"forged","extra_secret":"drop_me"}`,
		`{"action":"partner_move_shared_object","object_id":"pen_01","target_parent_id":"home_staging_corner","operation_key":"forged"}`,
		`{"action":"partner_propose_use","object_id":"ceramic_cup_01","proposed_use_cn":"空杯可以临时插画笔","operation_key":"forged"}`,
	}
	for _, body := range validBodies {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid MATTER action expected 200 ok:true, got %d %s", code, raw)
		}
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 3 {
		t.Fatalf("expected 3 upstream POST calls, got %d", len(gotCalls))
	}
	for _, c := range gotCalls {
		if c.path != "/api/phone/v08/living-traces" {
			t.Fatalf("unexpected upstream path %q", c.path)
		}
	}

	c0 := gotCalls[0].payload
	if c0["action"] != "partner_bring_item" || c0["label_cn"] != "一小盒草莓" || c0["item_kind"] != "ingredient" ||
		c0["target_parent_id"] != "home_fridge" || c0["portions"] != float64(2) || c0["cook_state"] != "raw" ||
		c0["thermal"] != "cold" || c0["lent_to_subject"] != true {
		t.Fatalf("unexpected clean bring payload: %+v", c0)
	}
	opKey0, _ := c0["operation_key"].(string)
	if !strings.HasPrefix(opKey0, "desk-v08mat-") || opKey0 == "forged" {
		t.Fatalf("unexpected bring operation_key %q", opKey0)
	}
	for _, banned := range []string{"extra_secret", "uid", "visibility", "author_side", "by", "actor", "subject", "capability"} {
		if _, leaked := c0[banned]; leaked {
			t.Fatalf("bring payload leaked forbidden field %q: %+v", banned, c0)
		}
	}
	if len(c0) != 9 {
		t.Fatalf("expected exactly 9 clean bring fields, got %+v", c0)
	}

	c1 := gotCalls[1].payload
	if c1["action"] != "partner_move_shared_object" || c1["object_id"] != "pen_01" || c1["target_parent_id"] != "home_staging_corner" {
		t.Fatalf("unexpected clean move payload: %+v", c1)
	}
	opKey1, _ := c1["operation_key"].(string)
	if !strings.HasPrefix(opKey1, "desk-v08mat-") || opKey1 == "forged" {
		t.Fatalf("unexpected move operation_key %q", opKey1)
	}
	if len(c1) != 4 {
		t.Fatalf("expected exactly 4 clean move fields, got %+v", c1)
	}
	if _, leaked := c1["uid"]; leaked {
		t.Fatalf("move payload leaked forbidden field uid: %+v", c1)
	}

	c2 := gotCalls[2].payload
	if c2["action"] != "partner_propose_use" || c2["object_id"] != "ceramic_cup_01" || c2["proposed_use_cn"] != "空杯可以临时插画笔" {
		t.Fatalf("unexpected clean propose payload: %+v", c2)
	}
	opKey2, _ := c2["operation_key"].(string)
	if !strings.HasPrefix(opKey2, "desk-v08mat-") {
		t.Fatalf("unexpected propose operation_key %q", opKey2)
	}
	if len(c2) != 4 {
		t.Fatalf("expected exactly 4 clean propose fields, got %+v", c2)
	}
}

func TestV08MatterStageBusinessRejectionHonestPassthrough(t *testing.T) {
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-mat-stage"}`))
			return
		}
		if r.Method != http.MethodPost {
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		switch m["action"] {
		case "partner_bring_item":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason":"屋里找不到这件东西","reason_code":"OBJECT_NOT_FOUND"}`))
		case "partner_move_shared_object":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"reason":"那个位置已经放满了","reason_code":"CAPACITY_FULL"}`))
		case "partner_propose_use":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"reason":"桌面上还有油污，先擦一下","reason_code":"SURFACE_SOILED"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/living-traces"

	cases := []struct {
		body       string
		reasonCode string
		reasonPart string
	}{
		{`{"action":"partner_bring_item","label_cn":"过期草莓","item_kind":"ingredient","target_parent_id":"home_fridge"}`, "OBJECT_NOT_FOUND", "找不到"},
		{`{"action":"partner_move_shared_object","object_id":"pen_01","target_parent_id":"home_desk"}`, "CAPACITY_FULL", "放满"},
		{`{"action":"partner_propose_use","object_id":"ceramic_cup_01","proposed_use_cn":"临时插画笔"}`, "SURFACE_SOILED", "油污"},
	}
	for _, tc := range cases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, tc.body)
		if code != http.StatusOK || doc["ok"] != false || doc["reason_code"] != tc.reasonCode || doc["unavailable"] == true {
			t.Fatalf("business %s expected honest ok:false passthrough, got %d %s", tc.reasonCode, code, raw)
		}
		if rsn, _ := doc["reason"].(string); !strings.Contains(rsn, tc.reasonPart) {
			t.Fatalf("expected friendly Chinese reason containing %q, got %s", tc.reasonPart, raw)
		}
	}

	// 路由级 404（没有 reason_code）继续优雅降级为 200 unavailable:true
	mockRoute404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-mat-stage"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"error":"NOT_FOUND"}`))
	}))
	defer mockRoute404.Close()

	d404, base404, sess404, client404 := startAuthedTestDesktop(t, v08TestPort(t, mockRoute404))
	code, raw, doc := doAuthedDesktopReq(t, client404, base404, sess404, d404.csrfToken, http.MethodPost, route,
		`{"action":"partner_bring_item","label_cn":"草莓","item_kind":"ingredient","target_parent_id":"home_fridge"}`)
	if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true {
		t.Fatalf("route-level 404 expected graceful 200 unavailable:true, got %d %s", code, raw)
	}

	// 上游完全离线同样优雅降级
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)
	code, raw, doc = doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodPost, route,
		`{"action":"partner_move_shared_object","object_id":"pen_01","target_parent_id":"home_desk"}`)
	if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true {
		t.Fatalf("offline MATTER action expected graceful 200 unavailable:true, got %d %s", code, raw)
	}
}

func TestV08MatterStageScrubPrivateDrawerAndBrainState(t *testing.T) {
	mockMatter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/phone/v08/living-traces" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"data": map[string]any{
				"active_traces":          []any{},
				"routines":               []any{},
				"inscriptions_by_object": map[string]any{},
				"matter_space": map[string]any{
					"schema": "nyairo.v08.matter_space.v1",
					"zones": []any{
						map[string]any{
							"zone_id": "home_desk", "label_cn": "书桌台面", "ambient_zone": "room",
							"capacity_slots": 4, "visibility": "shared", "surface_cleanliness": "clean",
						},
						map[string]any{
							// 私人抽屉即便错误地标成 shared，也必须按 zone_id 剔除。
							"zone_id": "subject_private_drawer", "label_cn": "LEAK_PRIVATE_ZONE_LABEL",
							"ambient_zone": "room", "capacity_slots": 3, "visibility": "shared",
						},
						map[string]any{
							"zone_id": "home_window_shelf", "label_cn": "LEAK_UNSHARED_ZONE", "visibility": "unshared",
						},
					},
					"objects": []any{
						map[string]any{
							"object_id": "ceramic_cup_01", "label_cn": "白瓷杯", "item_kind": "vessel",
							"parent_id": "home_desk", "capacity_slots": 2, "derived_role_cn": "空置可用的容器",
							"subject_last_seen_parent": "home_desk", "impression_stale": false,
							"last_observed_at": "2026-11-16T09:00:00+08:00", "visibility": "shared",
						},
						map[string]any{
							// 私人抽屉里的甜点：没有显式 visibility，只能靠 parent_id 剔除。
							"object_id": "dessert_01", "label_cn": "LEAK_PRIVATE_DESSERT", "item_kind": "prepared_food",
							"parent_id": "subject_private_drawer", "derived_role_cn": "LEAK_DESSERT_ROLE",
						},
						map[string]any{
							"object_id": "private_note_01", "label_cn": "LEAK_PRIVATE_NOTE", "item_kind": "paper",
							"parent_id": "home_desk", "visibility": "private",
						},
					},
					"recent_acts": []any{
						map[string]any{
							"act_id": "act_pub_1", "intent_cn": "把杯子和笔收进桌角",
							"status": "applied", "steps_completed": 2, "steps_total": 2,
							"steps": []any{
								map[string]any{"op": "PLACE_OR_MOVE", "object_id": "pen_01", "target_parent_id": "home_desk", "status": "applied"},
							},
						},
						map[string]any{
							"act_id": "act_priv_1", "intent_cn": "LEAK_PRIVATE_ACT",
							"status": "applied", "object_id": "dessert_01",
						},
						map[string]any{
							"act_id": "act_priv_2", "intent_cn": "随手挪一下",
							"status": "applied",
							"steps": []any{
								map[string]any{"op": "PLACE_OR_MOVE", "object_id": "x", "target_parent_id": "subject_private_drawer"},
							},
						},
					},
					"hidden_count":  5,
					"private_count": 2,
				},
			},
		})
	}))
	defer mockMatter.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockMatter))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v08/living-traces", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET matter space failed: %d %s", code, raw)
	}
	for _, leak := range []string{
		"LEAK_", "subject_private_drawer", "hidden_count", "private_count", "unshared_count",
		"subject_last_seen_parent", "impression_stale", "last_observed_at", "children_ids",
	} {
		if strings.Contains(raw, leak) {
			t.Fatalf("matter_space leaked %q: %s", leak, raw)
		}
	}
	for _, keep := range []string{"书桌台面", "白瓷杯", "空置可用的容器", "把杯子和笔收进桌角", "pen_01", "home_desk"} {
		if !strings.Contains(raw, keep) {
			t.Fatalf("matter_space lost public item %q: %s", keep, raw)
		}
	}

	data, _ := doc["data"].(map[string]any)
	ms, _ := data["matter_space"].(map[string]any)
	if ms == nil {
		t.Fatalf("expected matter_space in scrubbed data, got %+v", data)
	}
	zones, _ := ms["zones"].([]any)
	if len(zones) != 1 {
		t.Fatalf("expected exactly 1 public zone, got %+v", ms["zones"])
	}
	objects, _ := ms["objects"].([]any)
	if len(objects) != 1 {
		t.Fatalf("expected exactly 1 public object, got %+v", ms["objects"])
	}
	firstObj, _ := objects[0].(map[string]any)
	for _, gone := range []string{"subject_last_seen_parent", "impression_stale", "last_observed_at", "children_ids"} {
		if _, exists := firstObj[gone]; exists {
			t.Fatalf("public object must not keep %q: %+v", gone, firstObj)
		}
	}
	acts, _ := ms["recent_acts"].([]any)
	if len(acts) != 1 {
		t.Fatalf("expected exactly 1 public act, got %+v", ms["recent_acts"])
	}
}

func TestV08MatterStagePreviewPlacement(t *testing.T) {
	type capturedCall struct {
		path    string
		payload map[string]any
	}
	var (
		mu            sync.Mutex
		calls         []capturedCall
		sawCapability bool
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, hk := range []string{"X-Phone-Capability", "X-Nyairo-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if r.Header.Get(hk) != "" {
				mu.Lock()
				sawCapability = true
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-mat-preview"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{path: r.URL.Path, payload: m})
			mu.Unlock()
			// 模拟上游只读预览结果：干净安全字段必须保留，私密引用与计数字段必须剥掉。
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"status": "previewed",
				"data": map[string]any{
					"can_place":            true,
					"target_parent_id":     "home_fridge",
					"target_label_cn":      "冰箱冷藏层",
					"capacity_slots":       6,
					"slots_used_before":    4,
					"slots_after":          5,
					"blocking_reason_cn":   "",
					"predicted_effects_cn": []any{"冷藏层会稍微满一点", "草莓记得尽快吃掉", "subject_private_drawer"},
					"mutated_state":        false,
					"private_count":        3,
					"hidden_count":         2,
				},
			})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/living-traces"

	rejectCases := []struct {
		body   string
		reason string
	}{
		{`{"action":"preview_placement","target_parent_id":"subject_private_drawer"}`, "INVALID_TARGET"},
		{`{"action":"preview_placement","target_parent_id":"partner_private_shelf"}`, "INVALID_TARGET"},
		{`{"action":"preview_placement"}`, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"preview_placement","target_parent_id":"   "}`, "MISSING_REQUIRED_FIELDS"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","item_kind":"bomb"}`, "INVALID_ITEM_KIND"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","paper_like":"yes"}`, "INVALID_PAPER_LIKE"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","shelf_life_hours":0}`, "INVALID_SHELF_LIFE"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","shelf_life_hours":-3}`, "INVALID_SHELF_LIFE"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","shelf_life_hours":"soon"}`, "INVALID_SHELF_LIFE"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","label_cn":"` + strings.Repeat("莓", 61) + `"}`, "INVALID_LABEL"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","object_id":"` + strings.Repeat("o", 97) + `"}`, "INVALID_OBJECT_ID"},
		{`{"action":"preview_placement","target_parent_id":"home_fridge","capability":"leak"}`, "INVALID_FIELDS"},
	}
	for _, tc := range rejectCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, tc.body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != tc.reason {
			t.Fatalf("preview body %s expected 400 reason %s, got %d %s", tc.body, tc.reason, code, raw)
		}
	}
	mu.Lock()
	rejectedUpstream := len(calls)
	mu.Unlock()
	if rejectedUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls on preview 400 rejections, got %d", rejectedUpstream)
	}

	// 合法只读预览：从零重建干净 JSON，绝不带 operation_key / 夹带字段 / 任何 capability 头。
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route,
		`{"action":"preview_placement","target_parent_id":"  home_fridge  ","object_id":"strawberry_box","label_cn":"  一小盒草莓  ","item_kind":"ingredient","paper_like":false,"shelf_life_hours":36,"operation_key":"forged","extra_secret":"drop_me"}`)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("valid preview expected 200 ok:true, got %d %s", code, raw)
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	capSeen := sawCapability
	mu.Unlock()
	if len(gotCalls) != 1 {
		t.Fatalf("expected 1 upstream POST call, got %d", len(gotCalls))
	}
	c := gotCalls[0]
	if c.path != "/api/phone/v08/living-traces" {
		t.Fatalf("unexpected upstream path %q", c.path)
	}
	if c.payload["action"] != "preview_placement" || c.payload["target_parent_id"] != "home_fridge" ||
		c.payload["object_id"] != "strawberry_box" || c.payload["label_cn"] != "一小盒草莓" ||
		c.payload["item_kind"] != "ingredient" || c.payload["paper_like"] != false ||
		c.payload["shelf_life_hours"] != float64(36) {
		t.Fatalf("unexpected clean preview payload: %+v", c.payload)
	}
	if _, has := c.payload["operation_key"]; has {
		t.Fatalf("read-only preview must not mint operation_key: %+v", c.payload)
	}
	for _, banned := range []string{"extra_secret", "uid", "visibility", "author_side", "by", "actor", "subject", "capability"} {
		if _, leaked := c.payload[banned]; leaked {
			t.Fatalf("preview payload leaked forbidden field %q: %+v", banned, c.payload)
		}
	}
	if len(c.payload) != 7 {
		t.Fatalf("expected exactly 7 clean preview fields, got %+v", c.payload)
	}
	if capSeen {
		t.Fatalf("preview proxy must forward zero capability headers")
	}

	// 安全预览字段必须完整保留，私密引用与私密计数必须剥掉。
	data, _ := doc["data"].(map[string]any)
	if data == nil {
		t.Fatalf("expected preview data envelope, got %s", raw)
	}
	if data["can_place"] != true || data["mutated_state"] != false {
		t.Fatalf("preview must keep can_place/mutated_state: %+v", data)
	}
	if data["target_parent_id"] != "home_fridge" || data["target_label_cn"] != "冰箱冷藏层" {
		t.Fatalf("preview must keep clean target fields: %+v", data)
	}
	if data["capacity_slots"] != float64(6) || data["slots_used_before"] != float64(4) || data["slots_after"] != float64(5) {
		t.Fatalf("preview must keep slot counters: %+v", data)
	}
	effects, _ := data["predicted_effects_cn"].([]any)
	if len(effects) != 2 || effects[0] != "冷藏层会稍微满一点" || effects[1] != "草莓记得尽快吃掉" {
		t.Fatalf("preview must keep clean predicted effects, got %+v", data["predicted_effects_cn"])
	}
	if _, has := data["blocking_reason_cn"]; has {
		t.Fatalf("empty blocking reason should be dropped, got %+v", data)
	}
	for _, leak := range []string{"subject_private_drawer", "private_count", "hidden_count", "operation_key"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("preview response leaked %q: %s", leak, raw)
		}
	}

	// 前端只读预览控件接线。
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)
	for _, marker := range []string{
		"btnV08MatterPreviewPlace",
		"v08MatterPreviewHint",
		"preview_placement",
		"先看看放这儿会怎样（不真放）",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected preview marker %q in web/index.html", marker)
		}
	}
}

func TestV08MatterStageScrubCraftFields(t *testing.T) {
	raw := map[string]any{
		"matter_space": map[string]any{
			"objects": []any{
				map[string]any{
					"object_id": "tea_box", "label_cn": "茶叶盒", "item_kind": "vessel",
					"parent_id": "home_desk", "visibility": "shared",
					"material_units":      6,
					"assembly_role":       "host_frame",
					"assembled_into_id":   "wood_rack",
					"assembled_parts_ids": []any{"tray_a", "tray_b", "subject_private_drawer"},
					"fit_status":          "oversized_unfitted",
					"wear_state":          "patched",
					"patch_note_cn":       "边角补过一块",
					"transcribed_source": map[string]any{
						"artifact_id":         "artifact_12",
						"version_id":          "v3",
						"snapshot_excerpt_cn": "那张写满字的信",
						"transcribed_at":      "2026-11-16T10:00:00+08:00",
						"draft_body":          "LEAK_DRAFT_BODY",
						"private_draft":       "LEAK_PRIVATE_DRAFT",
						"extra_key":           "LEAK_EXTRA",
					},
				},
				map[string]any{
					"object_id": "odd_box", "label_cn": "怪盒子", "item_kind": "everyday",
					"parent_id": "home_desk", "visibility": "shared",
					"material_units":      30,
					"assembly_role":       "weird_role",
					"assembled_into_id":   "subject_private_drawer",
					"assembled_parts_ids": []any{"subject_private_drawer"},
					"fit_status":          "warped",
					"wear_state":          "torn",
					"patch_note_cn":       123,
					"transcribed_source":  "not a map",
				},
			},
		},
	}
	out := scrubPartnerV08LivingTraces(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed craft output: %v", err)
	}
	for _, leak := range []string{"LEAK_DRAFT_BODY", "LEAK_PRIVATE_DRAFT", "LEAK_EXTRA", "subject_private_drawer"} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("craft scrub leaked %q: %s", leak, encoded)
		}
	}

	ms, _ := out["matter_space"].(map[string]any)
	if ms == nil {
		t.Fatalf("expected matter_space in scrubbed data")
	}
	objects, _ := ms["objects"].([]any)
	byID := make(map[string]map[string]any)
	for _, item := range objects {
		if om, ok := item.(map[string]any); ok {
			byID[v08MatterStringField(om, "object_id")] = om
		}
	}
	tea := byID["tea_box"]
	if tea == nil {
		t.Fatalf("shared craft object dropped: %+v", ms["objects"])
	}
	if n, ok := v08PreviewInt(tea["material_units"]); !ok || n != 6 {
		t.Fatalf("expected material_units=6, got %+v", tea["material_units"])
	}
	if tea["assembly_role"] != "host_frame" || tea["fit_status"] != "oversized_unfitted" || tea["wear_state"] != "patched" {
		t.Fatalf("expected clean craft enums kept, got %+v", tea)
	}
	if tea["assembled_into_id"] != "wood_rack" {
		t.Fatalf("expected assembled_into_id kept, got %+v", tea["assembled_into_id"])
	}
	if tea["patch_note_cn"] != "边角补过一块" {
		t.Fatalf("expected patch_note_cn kept, got %+v", tea["patch_note_cn"])
	}
	parts, _ := tea["assembled_parts_ids"].([]any)
	if len(parts) != 2 || parts[0] != "tray_a" || parts[1] != "tray_b" {
		t.Fatalf("expected private part id filtered out, got %+v", tea["assembled_parts_ids"])
	}
	src, _ := tea["transcribed_source"].(map[string]any)
	if src == nil {
		t.Fatalf("expected transcribed_source rebuilt, got %+v", tea["transcribed_source"])
	}
	if len(src) != 4 || src["version_id"] != "v3" || src["artifact_id"] != "artifact_12" ||
		src["snapshot_excerpt_cn"] != "那张写满字的信" || src["transcribed_at"] != "2026-11-16T10:00:00+08:00" {
		t.Fatalf("unexpected transcribed_source safe fields: %+v", src)
	}
	for _, gone := range []string{"draft_body", "private_draft", "extra_key"} {
		if _, exists := src[gone]; exists {
			t.Fatalf("transcribed_source must drop extra key %q: %+v", gone, src)
		}
	}

	odd := byID["odd_box"]
	if odd == nil {
		t.Fatalf("expected odd object kept without invalid craft fields: %+v", ms["objects"])
	}
	for _, gone := range []string{
		"material_units", "assembly_role", "assembled_into_id", "assembled_parts_ids",
		"fit_status", "wear_state", "patch_note_cn", "transcribed_source",
	} {
		if _, exists := odd[gone]; exists {
			t.Fatalf("invalid craft field %q must be deleted: %+v", gone, odd)
		}
	}
}

func TestV08MatterStageBringCraftFieldsValidation(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-mat-craft"}`))
			return
		}
		if r.Method == http.MethodPost {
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
	const route = "/api/v08/living-traces"

	rejectCases := []struct {
		body   string
		reason string
	}{
		{`{"action":"partner_bring_item","label_cn":"茶叶盒","item_kind":"vessel","target_parent_id":"home_desk","material_units":0}`, "INVALID_MATERIAL_UNITS"},
		{`{"action":"partner_bring_item","label_cn":"茶叶盒","item_kind":"vessel","target_parent_id":"home_desk","material_units":25}`, "INVALID_MATERIAL_UNITS"},
		{`{"action":"partner_bring_item","label_cn":"茶叶盒","item_kind":"vessel","target_parent_id":"home_desk","material_units":3.5}`, "INVALID_MATERIAL_UNITS"},
		{`{"action":"partner_bring_item","label_cn":"茶叶盒","item_kind":"vessel","target_parent_id":"home_desk","material_units":"6"}`, "INVALID_MATERIAL_UNITS"},
		{`{"action":"partner_bring_item","label_cn":"茶叶盒","item_kind":"vessel","target_parent_id":"home_desk","assembly_role":"weird_role"}`, "INVALID_ASSEMBLY_ROLE"},
		{`{"action":"partner_bring_item","label_cn":"茶叶盒","item_kind":"vessel","target_parent_id":"home_desk","assembly_role":3}`, "INVALID_ASSEMBLY_ROLE"},
	}
	for _, tc := range rejectCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, tc.body)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != tc.reason {
			t.Fatalf("craft body %s expected 400 reason %s, got %d %s", tc.body, tc.reason, code, raw)
		}
	}
	mu.Lock()
	rejectedUpstream := len(calls)
	mu.Unlock()
	if rejectedUpstream != 0 {
		t.Fatalf("expected 0 upstream POST calls on craft rejections, got %d", rejectedUpstream)
	}

	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route,
		`{"action":"partner_bring_item","label_cn":"茶叶盒","item_kind":"vessel","target_parent_id":"home_desk","material_units":6,"assembly_role":"host_frame","operation_key":"forged"}`)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("valid craft bring expected 200 ok:true, got %d %s", code, raw)
	}
	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 1 {
		t.Fatalf("expected 1 upstream POST call, got %d", len(gotCalls))
	}
	c := gotCalls[0]
	if c.path != "/api/phone/v08/living-traces" {
		t.Fatalf("unexpected upstream path %q", c.path)
	}
	if c.payload["material_units"] != float64(6) || c.payload["assembly_role"] != "host_frame" {
		t.Fatalf("expected clean craft fields forwarded, got %+v", c.payload)
	}
	opKey, _ := c.payload["operation_key"].(string)
	if !strings.HasPrefix(opKey, "desk-v08mat-") || opKey == "forged" {
		t.Fatalf("operation_key must be re-minted, got %+v", c.payload)
	}
}

func TestV08MatterStageCraftControlsWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)
	for _, marker := range []string{
		`id="selV08MatterBringUnits"`,
		`id="selV08MatterBringRole"`,
		"material_units",
		"assembly_role",
		"assembled_parts_ids",
		"transcribed_source",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected craft control marker %q in web/index.html", marker)
		}
	}
}

func TestV08MatterStageWebHTMLWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"v08MatterBlockD",
		"v08MatterZonesList",
		"v08MatterRecentActsList",
		"v08BringLabelInp",
		"v08BringKindSelect",
		"v08BringTargetSelect",
		"v08BringPortionsInp",
		"v08BringLentChk",
		"btnV08PartnerBringItem",
		"v08MoveObjSelect",
		"v08MoveTargetSelect",
		"btnV08PartnerMoveObj",
		"v08ProposeObjSelect",
		"v08ProposeUseInp",
		"btnV08PartnerProposeUse",
		"partner_bring_item",
		"partner_move_shared_object",
		"partner_propose_use",
		"data.matter_space",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected MATTER marker %q in web/index.html", marker)
		}
	}

	start := strings.Index(html, `id="v08MatterBlockD"`)
	if start < 0 {
		t.Fatalf("missing #v08MatterBlockD")
	}
	end := strings.Index(html[start:], `id="herDayStoryWrap"`)
	if end <= 0 {
		t.Fatalf("missing end anchor #herDayStoryWrap after matter block")
	}
	block := html[start : start+end]

	for _, banned := range []string{"她", "千代"} {
		if strings.Contains(block, banned) {
			t.Fatalf("matter block must stay pronoun-neutral, found hardcoded %q", banned)
		}
	}
	for _, code := range []string{
		"thermal_or_damp", "INSERT_EXTRACT", "TOGGLE_ADJUST", "subject_only",
		"subject_private_drawer", "raw", "cooked", "spoiled", "room", "cold",
		"heating", "used", "soiled",
	} {
		if strings.Contains(block, code) {
			t.Fatalf("matter markup must not expose raw English state %q", code)
		}
	}
	for _, r := range block {
		if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
			t.Fatalf("matter markup must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
		}
	}
}

func TestV08MatterStageScrubLoanMeta(t *testing.T) {
	raw := map[string]any{
		"matter_space": map[string]any{
			"objects": []any{
				map[string]any{
					"object_id": "borrowed_book", "label_cn": "旧诗集", "item_kind": "paper",
					"parent_id": "home_desk", "visibility": "shared",
					"loan_meta": map[string]any{
						"source_ring":         "bookstore",
						"lender_label_cn":     "街角旧书店",
						"return_target_id":    "bookstore_return_box",
						"due_at":              "2026-11-20T18:00:00+08:00",
						"loan_status":         "borrowed",
						"ownership_preserved": true,
						"shopkeeper_received": false,
						// 以下均为绝不允许带出的键：身份、原始路径、正文草稿。
						"owner_uid":        "uid_secret_owner",
						"identity_key":     "capability_secret",
						"raw_path":         `C:\Users\someone\Documents\ledger.json`,
						"file_path":        "/Users/someone/private/book.md",
						"draft_body":       "LEAK_LOAN_DRAFT",
						"private_notebook": "LEAK_LOAN_PRIVATE",
					},
				},
				map[string]any{
					"object_id": "pending_umbrella", "label_cn": "借来的伞", "item_kind": "everyday",
					"parent_id": "home_desk", "visibility": "shared",
					"loan_meta": map[string]any{
						"source_ring":         "shared_shelf",
						"return_target_id":    "bookstore_return_box",
						"loan_status":         "return_box_pending",
						"ownership_preserved": true,
						"shopkeeper_received": false,
					},
				},
				map[string]any{
					"object_id": "bad_loan_box", "label_cn": "归还盒", "item_kind": "everyday",
					"parent_id": "home_desk", "visibility": "shared",
					"loan_meta": map[string]any{
						"source_ring":         "Shared Shelf!",
						"lender_label_cn":     `D:\个人\私人\名单.txt`,
						"return_target_id":    "subject_private_drawer",
						"due_at":              "C:/ci/secret/ledger.json",
						"loan_status":         "lost",
						"ownership_preserved": "yes",
						"shopkeeper_received": 1,
						"owner_uid":           "uid_secret_owner",
					},
				},
				map[string]any{
					"object_id": "no_loan_cup", "label_cn": "杯子", "item_kind": "vessel",
					"parent_id": "home_desk", "visibility": "shared",
				},
			},
		},
	}

	out := scrubPartnerV08LivingTraces(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed loan output: %v", err)
	}
	for _, leak := range []string{
		"uid_secret_owner", "capability_secret", "ledger.json", "book.md", "名单.txt",
		"LEAK_LOAN_DRAFT", "LEAK_LOAN_PRIVATE", "subject_private_drawer",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("loan scrub leaked %q: %s", leak, encoded)
		}
	}

	ms, _ := out["matter_space"].(map[string]any)
	if ms == nil {
		t.Fatalf("expected matter_space in scrubbed data")
	}
	objects, _ := ms["objects"].([]any)
	byID := make(map[string]map[string]any)
	for _, item := range objects {
		if om, ok := item.(map[string]any); ok {
			byID[v08MatterStringField(om, "object_id")] = om
		}
	}

	book := byID["borrowed_book"]
	if book == nil {
		t.Fatalf("shared borrowed object dropped: %+v", ms["objects"])
	}
	bookLoan, _ := book["loan_meta"].(map[string]any)
	if bookLoan == nil {
		t.Fatalf("expected loan_meta rebuilt on borrowed book, got %+v", book["loan_meta"])
	}
	if len(bookLoan) != 7 {
		t.Fatalf("expected exactly 7 whitelisted loan fields, got %+v", bookLoan)
	}
	wantBook := map[string]any{
		"source_ring":         "bookstore",
		"lender_label_cn":     "街角旧书店",
		"return_target_id":    "bookstore_return_box",
		"due_at":              "2026-11-20T18:00:00+08:00",
		"loan_status":         "borrowed",
		"ownership_preserved": true,
		"shopkeeper_received": false,
	}
	for k, want := range wantBook {
		if got, exists := bookLoan[k]; !exists || got != want {
			t.Fatalf("loan field %q expected %#v, got %#v (exists=%v)", k, want, got, exists)
		}
	}
	for _, gone := range []string{"owner_uid", "identity_key", "raw_path", "file_path", "draft_body", "private_notebook"} {
		if _, exists := bookLoan[gone]; exists {
			t.Fatalf("loan scrub must drop non-whitelisted key %q: %+v", gone, bookLoan)
		}
	}

	umbrella := byID["pending_umbrella"]
	if umbrella == nil {
		t.Fatalf("pending-return object dropped: %+v", ms["objects"])
	}
	umbLoan, _ := umbrella["loan_meta"].(map[string]any)
	if umbLoan == nil || len(umbLoan) != 5 {
		t.Fatalf("expected 5 whitelisted fields for pending return, got %+v", umbrella["loan_meta"])
	}
	if umbLoan["loan_status"] != "return_box_pending" || umbLoan["source_ring"] != "shared_shelf" {
		t.Fatalf("unexpected pending-return loan fields: %+v", umbLoan)
	}
	if _, exists := umbLoan["lender_label_cn"]; exists {
		t.Fatalf("absent lender_label_cn must stay absent, got %+v", umbLoan)
	}

	bad := byID["bad_loan_box"]
	if bad == nil {
		t.Fatalf("expected bad loan object kept without loan_meta: %+v", ms["objects"])
	}
	if _, exists := bad["loan_meta"]; exists {
		t.Fatalf("invalid loan_meta must be deleted entirely: %+v", bad["loan_meta"])
	}

	cup := byID["no_loan_cup"]
	if cup == nil {
		t.Fatalf("expected object without loan_meta kept: %+v", ms["objects"])
	}
	if _, exists := cup["loan_meta"]; exists {
		t.Fatalf("object without loan_meta must not gain one: %+v", cup["loan_meta"])
	}

	// web/index.html：借还信息必须翻成干净中文，内部枚举只能做查找键，绝不能当 UI 文案。
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)
	for _, marker := range []string{
		"function v08MatterLoanText(obj)",
		"obj.loan_meta",
		"V08_LOAN_SOURCE_RING_CN",
		"V08_LOAN_STATUS_CN",
		"bookstore: '街角旧书店'",
		"shared_shelf: '街角共享架'",
		"borrowed: { text: '记得归还', pending: false }",
		"return_box_pending: { text: '已放进归还箱，等开门清点', pending: true }",
		"'从' + lender + '借来的'",
		"'，' + st.text",
		"'，记得在' + due + '前归还'",
		"const loan = v08MatterLoanText(obj);",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected loan render marker %q in web/index.html", marker)
		}
	}

	start := strings.Index(html, "function v08MatterLoanText(obj){")
	if start < 0 {
		t.Fatalf("could not locate v08MatterLoanText in web/index.html")
	}
	end := strings.Index(html[start:], "\n}")
	if end <= 0 {
		t.Fatalf("could not locate v08MatterLoanText body end")
	}
	body := html[start : start+end]
	for _, banned := range []string{
		"shared_shelf", "bookstore_return_box", "return_box_pending",
		"ownership_preserved", "shopkeeper_received", "loan_status", "source_ring", "loan_meta",
	} {
		if strings.Contains(body, "'"+banned+"'") || strings.Contains(body, `"`+banned+`"`) {
			t.Fatalf("loan render must not expose raw enum %q as UI text", banned)
		}
	}
	for _, r := range body {
		if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
			t.Fatalf("loan render must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
		}
	}
}

func TestV08MatterStageScrubPostureAssociationAndArrangements(t *testing.T) {
	raw := map[string]any{
		"matter_space": map[string]any{
			"zones": []any{
				map[string]any{"zone_id": "home_desk", "label_cn": "书桌台面", "visibility": "shared"},
			},
			"objects": []any{
				map[string]any{
					"object_id": "ceramic_vase", "label_cn": "青瓷花瓶", "item_kind": "vessel",
					"parent_id": "home_desk", "visibility": "shared",
				},
				map[string]any{
					"object_id": "paint_brush", "label_cn": "画笔", "item_kind": "tool",
					"parent_id": "ceramic_vase", "visibility": "shared",
					"placement_relation": "inside", "posture_tag": "upright",
					"subject_association": map[string]any{
						"by": "subject", "text": "以后拿它插画笔", "at": "2026-11-16T09:30:00+08:00",
						"extra_secret": "LEAK_ASSOC_EXTRA",
					},
				},
				map[string]any{
					"object_id": "dry_leaf", "label_cn": "干叶子", "item_kind": "everyday",
					"parent_id": "book_01", "visibility": "shared",
					"placement_relation": "tucked_in", "posture_tag": "half_showing", "anchor_page": 42,
				},
				map[string]any{
					"object_id": "book_01", "label_cn": "旧书", "item_kind": "paper",
					"parent_id": "home_desk", "visibility": "shared",
					"sealed": true, "anchor_page": 42,
					"subject_association": map[string]any{"by": "subject", "text": "LEAK_SEALED_ASSOC", "sealed": true},
				},
				map[string]any{
					"object_id": "coat_01", "label_cn": "外套", "item_kind": "everyday",
					"parent_id": "home_desk", "visibility": "shared",
					"placement_relation": "draped_on", "posture_tag": "casual_drape",
				},
				map[string]any{
					"object_id": "odd_01", "label_cn": "怪物件", "item_kind": "everyday",
					"parent_id": "home_desk", "visibility": "shared",
					"placement_relation": "glued_shut", "posture_tag": "sloppy", "anchor_page": 5000,
					"subject_association": map[string]any{"text": "", "by": "partner"},
				},
				map[string]any{
					"object_id": "private_pocket", "label_cn": "LEAK_PRIVATE_POCKET", "item_kind": "everyday",
					"parent_id": "ceramic_vase", "visibility": "private",
				},
			},
			"active_arrangements": []any{
				map[string]any{
					"arrangement_id": "arr_row", "zone_or_carrier_id": "home_desk", "pattern": "row",
					"member_ids": []any{"clip_1", "clip_2"},
					"subject_association": map[string]any{
						"by": "subject", "text": "排成一排像小鱼", "extra_secret": "LEAK_ARR_EXTRA",
					},
					"created_by": "subject",
				},
				map[string]any{
					"arrangement_id": "arr_carrier", "zone_or_carrier_id": "ceramic_vase", "pattern": "cluster",
					"member_ids": []any{"paint_brush"},
				},
				map[string]any{
					"arrangement_id": "arr_private_member", "zone_or_carrier_id": "home_desk", "pattern": "row",
					"member_ids": []any{"clip_1", "subject_private_drawer"},
				},
				map[string]any{
					"arrangement_id": "arr_bad_pattern", "zone_or_carrier_id": "home_desk", "pattern": "spiral",
					"member_ids": []any{"clip_9"},
				},
				map[string]any{
					"arrangement_id": "arr_hidden_target", "zone_or_carrier_id": "subject_private_drawer", "pattern": "stack",
					"member_ids": []any{"clip_3"},
				},
			},
		},
	}

	out := scrubPartnerV08LivingTraces(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed posture output: %v", err)
	}
	for _, leak := range []string{
		"LEAK_", "subject_private_drawer", "glued_shut", "sloppy", "spiral",
		"created_by", "extra_secret",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("posture scrub leaked %q: %s", leak, encoded)
		}
	}

	ms, _ := out["matter_space"].(map[string]any)
	if ms == nil {
		t.Fatalf("expected matter_space in scrubbed data")
	}
	objects, _ := ms["objects"].([]any)
	byID := make(map[string]map[string]any)
	for _, item := range objects {
		if om, ok := item.(map[string]any); ok {
			byID[v08MatterStringField(om, "object_id")] = om
		}
	}
	if _, leaked := byID["private_pocket"]; leaked {
		t.Fatalf("private nested object must be scrubbed: %+v", ms["objects"])
	}

	brush := byID["paint_brush"]
	if brush == nil {
		t.Fatalf("public nested container child dropped: %+v", ms["objects"])
	}
	if brush["placement_relation"] != "inside" || brush["posture_tag"] != "upright" {
		t.Fatalf("expected inside/upright preserved, got %+v", brush)
	}
	assoc, _ := brush["subject_association"].(map[string]any)
	if assoc == nil || assoc["by"] != "subject" || assoc["text"] != "以后拿它插画笔" ||
		assoc["at"] != "2026-11-16T09:30:00+08:00" || len(assoc) != 3 {
		t.Fatalf("unexpected scrubbed subject association: %+v", brush["subject_association"])
	}

	leaf := byID["dry_leaf"]
	if leaf == nil || leaf["placement_relation"] != "tucked_in" || leaf["posture_tag"] != "half_showing" {
		t.Fatalf("expected tucked_in/half_showing preserved, got %+v", leaf)
	}
	if page, ok := v08PreviewInt(leaf["anchor_page"]); !ok || page != 42 {
		t.Fatalf("expected anchor_page 42 preserved, got %+v", leaf["anchor_page"])
	}

	book := byID["book_01"]
	if book == nil {
		t.Fatalf("sealed book object itself should stay visible")
	}
	if _, exists := book["anchor_page"]; exists {
		t.Fatalf("sealed object must not keep anchor_page: %+v", book)
	}
	if _, exists := book["sealed"]; exists {
		t.Fatalf("sealed marker must not be forwarded verbatim: %+v", book)
	}
	if _, exists := book["subject_association"]; exists {
		t.Fatalf("sealed subject_association must be dropped: %+v", book)
	}

	coat := byID["coat_01"]
	if coat == nil || coat["placement_relation"] != "draped_on" || coat["posture_tag"] != "casual_drape" {
		t.Fatalf("expected draped_on/casual_drape preserved, got %+v", coat)
	}

	odd := byID["odd_01"]
	if odd == nil {
		t.Fatalf("object with invalid posture values should still be visible")
	}
	for _, gone := range []string{"placement_relation", "posture_tag", "anchor_page", "subject_association"} {
		if _, exists := odd[gone]; exists {
			t.Fatalf("invalid posture field %q must be deleted: %+v", gone, odd)
		}
	}

	arrAny, _ := ms["active_arrangements"].([]any)
	if len(arrAny) != 2 {
		t.Fatalf("expected exactly 2 clean arrangements, got %+v", ms["active_arrangements"])
	}
	arrByID := make(map[string]map[string]any)
	for _, item := range arrAny {
		if am, ok := item.(map[string]any); ok {
			arrByID[v08MatterStringField(am, "arrangement_id")] = am
		}
	}
	row := arrByID["arr_row"]
	if row == nil {
		t.Fatalf("clean row arrangement dropped: %+v", arrAny)
	}
	members, _ := row["member_ids"].([]any)
	if len(members) != 2 || members[0] != "clip_1" || members[1] != "clip_2" {
		t.Fatalf("unexpected arrangement members: %+v", row["member_ids"])
	}
	if row["pattern"] != "row" || row["zone_or_carrier_id"] != "home_desk" {
		t.Fatalf("unexpected arrangement target/pattern: %+v", row)
	}
	arrAssoc, _ := row["subject_association"].(map[string]any)
	if arrAssoc == nil || arrAssoc["text"] != "排成一排像小鱼" || arrAssoc["by"] != "subject" || len(arrAssoc) != 2 {
		t.Fatalf("unexpected arrangement association: %+v", row["subject_association"])
	}
	if _, exists := row["created_by"]; exists {
		t.Fatalf("arrangement must not forward created_by: %+v", row)
	}
	carrier := arrByID["arr_carrier"]
	if carrier == nil || carrier["zone_or_carrier_id"] != "ceramic_vase" || carrier["pattern"] != "cluster" {
		t.Fatalf("carrier-bound arrangement dropped or altered: %+v", arrAny)
	}
}

func TestV08MatterStageScrubContinuityFields(t *testing.T) {
	raw := map[string]any{
		"matter_space": map[string]any{
			"objects": []any{
				map[string]any{
					"object_id": "canvas_bag", "label_cn": "帆布袋", "item_kind": "everyday",
					"parent_id": "home_desk", "visibility": "shared",
					"effective_zone_id":        "home_desk",
					"effective_place_id":       "living_room",
					"effective_zone_label_cn":  "书桌台面",
					"effective_place_label_cn": "客厅",
					"carried_on_journey":       true,
					"carrier_chain":            []any{"home_desk", map[string]any{"object_id": "canvas_bag", "label_cn": "帆布袋", "extra_secret": "LEAK_CHAIN_EXTRA"}, "subject_private_drawer"},
					"subject_last_seen_parent": "LEAK_LAST_SEEN",
					"impression_stale":         true,
				},
				map[string]any{
					"object_id": "pen_01", "label_cn": "钢笔", "item_kind": "tool",
					"parent_id": "canvas_bag", "visibility": "shared",
					"effective_zone_id":  "subject_private_drawer",
					"effective_place_id": "private_corner",
					"carrier_chain":      []any{"subject_private_drawer", "private_pouch"},
					"carried_on_journey": "yes",
				},
			},
		},
	}

	out := scrubPartnerV08LivingTraces(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed continuity output: %v", err)
	}
	for _, leak := range []string{
		"LEAK_LAST_SEEN", "LEAK_CHAIN_EXTRA", "subject_private_drawer", "private_corner",
		"private_pouch", "subject_last_seen_parent", "impression_stale",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("continuity scrub leaked %q: %s", leak, encoded)
		}
	}

	ms, _ := out["matter_space"].(map[string]any)
	if ms == nil {
		t.Fatalf("expected matter_space in scrubbed data")
	}
	objects, _ := ms["objects"].([]any)
	byID := make(map[string]map[string]any)
	for _, item := range objects {
		if om, ok := item.(map[string]any); ok {
			byID[v08MatterStringField(om, "object_id")] = om
		}
	}

	bag := byID["canvas_bag"]
	if bag == nil {
		t.Fatalf("public carrier object dropped: %+v", ms["objects"])
	}
	if bag["effective_zone_id"] != "home_desk" || bag["effective_place_id"] != "living_room" {
		t.Fatalf("expected public effective ids kept, got %+v", bag)
	}
	if bag["effective_zone_label_cn"] != "书桌台面" || bag["effective_place_label_cn"] != "客厅" {
		t.Fatalf("expected public effective labels kept, got %+v", bag)
	}
	if bag["carried_on_journey"] != true {
		t.Fatalf("expected carried_on_journey kept, got %+v", bag["carried_on_journey"])
	}
	chain, _ := bag["carrier_chain"].([]any)
	if len(chain) != 2 || chain[0] != "home_desk" {
		t.Fatalf("expected private carrier entries filtered, got %+v", bag["carrier_chain"])
	}
	chainMap, _ := chain[1].(map[string]any)
	if chainMap == nil || chainMap["object_id"] != "canvas_bag" || chainMap["label_cn"] != "帆布袋" || len(chainMap) != 2 {
		t.Fatalf("expected carrier chain map rebuilt safely, got %+v", chain[1])
	}
	if _, exists := bag["subject_last_seen_parent"]; exists {
		t.Fatalf("subject_last_seen_parent must stay stripped: %+v", bag)
	}

	pen := byID["pen_01"]
	if pen == nil {
		t.Fatalf("expected public nested object kept: %+v", ms["objects"])
	}
	for _, gone := range []string{"effective_zone_id", "effective_place_id", "carrier_chain", "carried_on_journey"} {
		if _, exists := pen[gone]; exists {
			t.Fatalf("private/invalid continuity field %q must be deleted: %+v", gone, pen)
		}
	}
}

func TestV08MatterStageScrubNeighborhoodTransit(t *testing.T) {
	raw := map[string]any{
		"weather_and_ground": map[string]any{"weather": "clear", "airflow": "light"},
		"journey": map[string]any{
			"state":                  "in_transit",
			"transit_location_cn":    "石桥下",
			"active_route_sheltered": true,
			"private_note":           "LEAK_JOURNEY_PRIVATE",
			"moisture_pct":           42.5,
			"diary_ref":              "LEAK_DIARY_REF",
		},
		"craft_bench": map[string]any{"moisture_pct": 17.0, "private_count": 2, "note": "公开工作台"},
	}

	out := scrubPartnerV04Neighborhood(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed neighborhood output: %v", err)
	}
	for _, leak := range []string{"LEAK_JOURNEY_PRIVATE", "LEAK_DIARY_REF", "moisture_pct", "private_count"} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("neighborhood scrub leaked %q: %s", leak, encoded)
		}
	}
	if out["view"] != "partner_default" || out["private_text_included"] != false {
		t.Fatalf("expected partner default envelope, got %+v", out)
	}
	journey, _ := out["journey"].(map[string]any)
	if journey == nil {
		t.Fatalf("expected journey kept, got %+v", out)
	}
	if journey["transit_location_cn"] != "石桥下" {
		t.Fatalf("expected transit_location_cn kept, got %+v", journey["transit_location_cn"])
	}
	if journey["active_route_sheltered"] != true {
		t.Fatalf("expected active_route_sheltered kept, got %+v", journey["active_route_sheltered"])
	}

	// 非法类型必须剥掉：字符串不是位置、字符串不是布尔。
	bad := map[string]any{
		"journey": map[string]any{
			"transit_location_cn":    123,
			"active_route_sheltered": "yes",
		},
	}
	badOut := scrubPartnerV04Neighborhood(bad)
	badJourney, _ := badOut["journey"].(map[string]any)
	if badJourney == nil {
		t.Fatalf("expected journey kept for invalid fields, got %+v", badOut)
	}
	for _, gone := range []string{"transit_location_cn", "active_route_sheltered"} {
		if _, exists := badJourney[gone]; exists {
			t.Fatalf("invalid transit field %q must be deleted: %+v", gone, badJourney)
		}
	}
}

func TestV08MatterStageSpatialInspectorWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		`id="v08ZoneFilterPills"`,
		`id="v08TransitStrip"`,
		"全部角落",
		"出门带走",
		"点击展开看看里面",
		"收起里面",
		"目前随身带着在外面",
		"现在跟着在：",
		"data-v08-preview-object",
		"data-v08-pick-move",
		"data-v08-expand",
		"data-v08-zone-filter",
		"action: 'preview_placement'",
		"v08QuickPreviewPlacement",
		"renderV08TransitStrip",
		"v08JourneyTransitBits",
		"transit_location_cn",
		"active_route_sheltered",
		"carried_on_journey",
		"carrier_chain",
		"effective_zone_id",
		"effective_place_label_cn",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected spatial inspector marker %q in web/index.html", marker)
		}
	}

	// 新增的检查器脚本保持零 emoji / 符号图标。
	start := strings.Index(html, "function v08ZoneFilterPillHTML(value, label, count){")
	if start < 0 {
		t.Fatalf("could not locate v08ZoneFilterPillHTML in web/index.html")
	}
	end := strings.Index(html[start:], "function renderV08LivingTraces(doc){")
	if end <= 0 {
		t.Fatalf("could not locate end of spatial inspector helpers")
	}
	block := html[start : start+end]
	for _, r := range block {
		if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
			t.Fatalf("spatial inspector helpers must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
		}
	}
}

func TestV08MatterStageGenericNestedContainerWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	// 通用嵌套：前端不认任何具体容器名，只按 parent_id 关系递归。
	if strings.Contains(html, "ceramic_vase") {
		t.Fatalf("web/index.html must not special-case ceramic_vase")
	}
	for _, marker := range []string{
		"const V08_PLACEMENT_CN",
		"const V08_POSTURE_CN",
		"const V08_ARRANGE_PATTERN_CN",
		"'搭在上面'",
		"'靠在旁边'",
		"'贴在上面'",
		"'随手搭着'",
		"'叠好了'",
		"'露出一半'",
		"'竖着放'",
		"'斜靠着'",
		"function v08MatterAnchorPage(obj)",
		"function v08MatterPlacementBits(obj)",
		"'夹在第' + page + '页'",
		"'插在里面'",
		"childrenByParent",
		"depth >= 3",
		"nestedLines(o, 0, new Set())",
		"arrangementLines(zid, '')",
		"function v08MatterAssociationText(obj)",
		"'觉得：「'",
		"let who = 'TA';",
		"zone_or_carrier_id",
		"active_arrangements",
		"'排成一排'",
		"'摆成弧形'",
		"'叠放在一起'",
		"'聚在一块'",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected generic nested marker %q in web/index.html", marker)
		}
	}
}

// waveJ4: Ch.26 店主自主生活 / Ch.52&53 玩心范围 的脱敏、转发与接线验收。
func TestV08MatterStageScrubShopkeeperLife(t *testing.T) {
	raw := map[string]any{
		"bookstore": map[string]any{
			"shop_name": "街角旧书店",
			"shopkeeper_life": map[string]any{
				"shopkeeper_name":             "温井慎一",
				"current_task":                "shelving",
				"current_task_cn":             "把摄影集按书脊重新码回窗边的架子",
				"current_task_started_at":     "2026-11-16T09:00:00+08:00",
				"ambient_changes":             []any{"门口归还箱挪近了半尺", "柜台多了一小盆薄荷"},
				"privilege_boundary":          "public_counter_only",
				"warehouse_access":            false,
				"inventory_rewrite_authority": false,
				// 这些一律不进伴侣视图：公开外观的私密开关、私密草稿与 unshared_*。
				"private_room_knowledge": true,
				"private_card_draft":     "SECRET_SHOP_CARD_DRAFT",
				"unshared_note":          "SECRET_UNSHARED_NOTE",
				"unshared_draft_cn":      "SECRET_UNSHARED_DRAFT",
				"card_spot_suggestions": []any{
					map[string]any{
						"suggestion_id":     "sugg-1",
						"card_id":           "card_pub_1",
						"spot_note":         "靠窗那一格",
						"status":            "adopted",
						"outcome_reason_cn": "他按你当时指的位置摆在了靠窗那一格",
						"resolved_at":       "2026-11-16T10:00:00+08:00",
						"private_draft":     "SECRET_SUGGESTION_DRAFT",
					},
				},
				"heard_rumors": []any{
					map[string]any{
						"rumor_id":             "rumor-1",
						"source_name":          "阿岚",
						"claim_cn":             "河对岸要开一家只卖旧地图的小店",
						"verified_firsthand":   false,
						"refutation_note_cn":   "",
						"private_source_ref":   "SECRET_RUMOR_SOURCE",
						"verification_note_cn": "",
					},
				},
				"remembered_interactions": []any{
					map[string]any{"kind": "suggest_card_spot", "ref_id": "sugg-1", "note_cn": "指着靠窗那一格", "at": "2026-11-16T10:00:00+08:00"},
				},
			},
		},
	}

	out := scrubPartnerV04Neighborhood(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed neighborhood: %v", err)
	}
	for _, leak := range []string{
		"SECRET_", "private_room_knowledge", "unshared_note", "unshared_draft_cn",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("shopkeeper scrub leaked %q: %s", leak, encoded)
		}
	}

	bs, _ := out["bookstore"].(map[string]any)
	if bs == nil {
		t.Fatalf("expected bookstore kept, got %+v", out)
	}
	sl, _ := bs["shopkeeper_life"].(map[string]any)
	if sl == nil {
		t.Fatalf("expected bookstore.shopkeeper_life kept, got %+v", bs)
	}
	if sl["shopkeeper_name"] != "温井慎一" || sl["current_task_cn"] != "把摄影集按书脊重新码回窗边的架子" {
		t.Fatalf("expected public shopkeeper identity/task kept, got %+v", sl)
	}
	if sl["privilege_boundary"] != "public_counter_only" {
		t.Fatalf("expected privilege_boundary kept, got %+v", sl)
	}
	if _, exists := sl["private_room_knowledge"]; exists {
		t.Fatalf("private_room_knowledge must be withheld, got %+v", sl)
	}
	amb, _ := sl["ambient_changes"].([]any)
	if len(amb) != 2 {
		t.Fatalf("expected ambient_changes kept, got %+v", sl["ambient_changes"])
	}
	spots, _ := sl["card_spot_suggestions"].([]any)
	if len(spots) != 1 {
		t.Fatalf("expected one card spot suggestion, got %+v", sl["card_spot_suggestions"])
	}
	spot, _ := spots[0].(map[string]any)
	if spot["card_id"] != "card_pub_1" || spot["status"] != "adopted" || spot["outcome_reason_cn"] == "" {
		t.Fatalf("expected public card spot fields kept, got %+v", spot)
	}
	if _, leaked := spot["private_draft"]; leaked {
		t.Fatalf("private card draft must be withheld, got %+v", spot)
	}
	rumors, _ := sl["heard_rumors"].([]any)
	if len(rumors) != 1 {
		t.Fatalf("expected one heard rumor, got %+v", sl["heard_rumors"])
	}
	rumor, _ := rumors[0].(map[string]any)
	if rumor["source_name"] != "阿岚" || rumor["claim_cn"] != "河对岸要开一家只卖旧地图的小店" || rumor["verified_firsthand"] != false {
		t.Fatalf("expected attributed rumor kept, got %+v", rumor)
	}
	memories, _ := sl["remembered_interactions"].([]any)
	if len(memories) != 1 {
		t.Fatalf("expected remembered interaction kept, got %+v", sl["remembered_interactions"])
	}
}

func TestV08MatterStageElasticPlayPlayScopeForwarding(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []map[string]any
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-mat-stage"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, m)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"experiments":[{"experiment_id":"exp-1","status":"kept_both_unreplaced"}],"temporary_game":{"active":true,"status":"active","fictional_prop_object_id":"cup_01","fictional_role_cn":"这只杯子当小飞船","fantasy_scope_isolated":true}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v07/v04-elastic-play"

	for _, body := range []string{
		`{"op":"propose_or_respond_experiment","exp_op":"pause_keep_both","experiment_id":"exp-1","target_work_ref":"work-opening-line","divergence_memo_cn":"原版更含蓄，改版更清楚，先不替换"}`,
		`{"op":"play_temporary_game","game_op":"start","game_kind":"object_logbook","fictional_prop_object_id":"cup_01","fictional_role_cn":"这只杯子当小飞船"}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid play-scope body %s expected 200 ok:true, got %d %s", body, code, raw)
		}
	}

	mu.Lock()
	got := append([]map[string]any(nil), calls...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("expected 2 forwarded elastic-play payloads, got %d: %+v", len(got), got)
	}
	if got[0]["action"] != "propose_or_respond_experiment" || got[0]["exp_op"] != "pause_keep_both" {
		t.Fatalf("pause_keep_both not forwarded cleanly: %+v", got[0])
	}
	if got[0]["target_work_ref"] != "work-opening-line" || got[0]["divergence_memo_cn"] != "原版更含蓄，改版更清楚，先不替换" {
		t.Fatalf("expected target_work_ref & divergence_memo_cn forwarded: %+v", got[0])
	}
	if _, hasKey := got[0]["operation_key"]; !hasKey {
		t.Fatalf("expected operation_key attached to pause_keep_both: %+v", got[0])
	}
	if got[1]["action"] != "play_temporary_game" || got[1]["fictional_prop_object_id"] != "cup_01" || got[1]["fictional_role_cn"] != "这只杯子当小飞船" {
		t.Fatalf("expected fictional scope fields forwarded: %+v", got[1])
	}

	// 既有 400 校验必须完好，且非法请求绝不转发上游。
	for _, tc := range []struct {
		body   string
		reason string
	}{
		{`{"op":"propose_or_respond_experiment","exp_op":"score_winner"}`, "INVALID_EXP_OP"},
		{`{"op":"play_temporary_game","game_op":"start","game_kind":"rocket_race"}`, "INVALID_GAME_KIND"},
		{`{"op":"play_temporary_game","game_op":"start"}`, "MISSING_GAME_KIND"},
		{`{"op":"play_temporary_game","game_op":"play_turn"}`, "EMPTY_TURN_TEXT"},
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, tc.body)
		if code != http.StatusBadRequest || doc["reason"] != tc.reason {
			t.Fatalf("expected 400 %s for %s, got %d %s", tc.reason, tc.body, code, raw)
		}
	}
	mu.Lock()
	finalCalls := len(calls)
	mu.Unlock()
	if finalCalls != 2 {
		t.Fatalf("invalid requests must never be forwarded upstream, got %d calls", finalCalls)
	}
}

func TestV08MatterStageShopkeeperAndPlayScopeWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		`id="v04GameFictionalRole"`,
		`data-v04-pause-exp`,
		`先各自留着这版（不硬替换）`,
		`温井店主眼下：`,
		`店内小变化：`,
		`店里闲话：`,
		`未实地核实`,
		`已实地确认`,
		`采纳原位`,
		`店主改挪别处`,
		`等他整理看看`,
		`假想范围：仅本局算「`,
		`不改屋里真物件`,
		`两边都先留着，互不打分`,
		`exp_op: 'pause_keep_both'`,
		`fictional_role_cn`,
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected waveJ4 marker %q in web/index.html", marker)
		}
	}

	scanBlock := func(startMark, endMark string) string {
		i := strings.Index(html, startMark)
		if i < 0 {
			t.Fatalf("missing block start marker %q", startMark)
		}
		j := strings.Index(html[i:], endMark)
		if j < 0 {
			t.Fatalf("missing block end marker %q", endMark)
		}
		return html[i : i+j+len(endMark)]
	}
	for _, blk := range []string{
		scanBlock("// waveJ4 shopkeeper life", "// waveJ4 shopkeeper life end"),
		scanBlock("// waveJ4 play scope", "// waveJ4 play scope end"),
		scanBlock("// waveJ4 pause keep both", "// waveJ4 pause keep both end"),
		scanBlock("// waveJ4 fictional scope", "// waveJ4 fictional scope end"),
		scanBlock("// waveJ4 keepsake scope", "// waveJ4 keepsake scope end"),
	} {
		for _, r := range blk {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("waveJ4 UI block must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
			}
		}
	}
}

// TestV08MatterStageSeasonSwitchWhitelist 校验 /api/v07/v04-neighborhood 切季节白名单：
//   - season 省略 / "" 合法且不写入上游荷载；
//   - spring/summer/autumn/winter 合法并原样透传；
//   - 非白名单字符串、非字符串类型一律 400 INVALID_SEASON，且不触达上游。
func TestV08MatterStageSeasonSwitchWhitelist(t *testing.T) {
	var (
		mu    sync.Mutex
		posts []map[string]any
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-mat-stage"}`))
			return
		}
		if r.URL.Path == "/api/phone/v04/neighborhood" && r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			posts = append(posts, m)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v07/v04-neighborhood"

	lastPost := func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		if len(posts) == 0 {
			return nil
		}
		return posts[len(posts)-1]
	}
	postCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(posts)
	}

	// 合法四季 + 空串 + 省略。
	valid := []struct {
		body       string
		wantSeason string
	}{
		{`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":"spring"}`, "spring"},
		{`{"op":"set_local_weather","weather":"drizzle","airflow":"weak","season":"summer"}`, "summer"},
		{`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":"autumn"}`, "autumn"},
		{`{"op":"set_local_weather","weather":"rain","airflow":"strong","season":"winter"}`, "winter"},
		{`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":" SPRING "}`, "spring"},
		{`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":""}`, ""},
		{`{"op":"set_local_weather","weather":"clear","airflow":"medium"}`, ""},
	}
	for _, tc := range valid {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, tc.body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid season body %s expected 200 ok:true, got %d %s", tc.body, code, raw)
		}
		got := lastPost()
		if got == nil {
			t.Fatalf("expected upstream POST for %s", tc.body)
		}
		upSeason, hasSeason := got["season"]
		if tc.wantSeason == "" {
			if hasSeason {
				t.Fatalf("season must be omitted upstream for %s, got %+v", tc.body, got)
			}
			continue
		}
		if !hasSeason || upSeason != tc.wantSeason {
			t.Fatalf("expected upstream season %q for %s, got %+v", tc.wantSeason, tc.body, got)
		}
		if got["weather"] == nil || got["airflow"] == nil || got["operation_key"] == nil {
			t.Fatalf("expected clean upstream payload for %s, got %+v", tc.body, got)
		}
	}

	// 非法季节（含大小写合法化后仍非白名单）与非字符串类型：400 且不触达上游。
	before := postCount()
	for _, badBody := range []string{
		`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":"monsoon"}`,
		`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":"summer_winter"}`,
		`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":3}`,
		`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":true}`,
		`{"op":"set_local_weather","weather":"clear","airflow":"medium","season":["spring"]}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, badBody)
		if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "INVALID_SEASON" {
			t.Fatalf("invalid season body %s expected 400 INVALID_SEASON, got %d %s", badBody, code, raw)
		}
	}
	if after := postCount(); after != before {
		t.Fatalf("invalid season requests must not reach upstream, posts %d -> %d", before, after)
	}
}

// TestV08MatterStageScrubSeasonEcologyPassthrough 校验 scrubPartnerV04Neighborhood：
//   - environment.season_ecology / public_life.seasonal_festival 安全透传；
//   - potted_plant 的 leaf_count / seasonal_state / 新叶 / 恢复 / 代浇说明 / 复原次数透传；
//   - 私人键与私密引用继续被严厉剥离，非法季节与非法计数被丢弃。
func TestV08MatterStageScrubSeasonEcologyPassthrough(t *testing.T) {
	raw := map[string]any{
		"weather_and_ground": map[string]any{"weather": "clear", "airflow": "medium"},
		"environment": map[string]any{
			"season_ecology": map[string]any{
				"season":                "autumn",
				"season_summary_cn":     "秋风起，院子晾晒正好",
				"sunlight_window":       "07:10-17:40",
				"private_note":          "LEAK_ENV_PRIVATE",
				"diary_ref":             "LEAK_DIARY_REF",
				"internal_moisture_pct": 42.5,
			},
		},
		"public_life": map[string]any{
			"seasonal_festival": map[string]any{
				"phase":           "residual_traces",
				"title_cn":        "秋日市集",
				"location_cn":     "街角老槐树下",
				"residue_note_cn": "收摊后彩带与回收箱还在",
				"residue_objects": []any{"彩带", "回收箱", "private_badge"},
				"private_note":    "LEAK_FEST_PRIVATE",
			},
		},
		"potted_plant": map[string]any{
			"plant_id":             "porch_plant",
			"leaf_count":           12,
			"seasonal_state":       "winter_dormant",
			"new_leaf_note_cn":     "抽了两片新叶",
			"recovery_note_cn":     "微蔫浇水后已回挺",
			"public_care_note_cn":  "离家时街坊顺手代浇",
			"wilt_recovered_count": 3,
			"private_note":         "LEAK_PLANT_PRIVATE",
			"moisture_pct":         42.5,
		},
		"private_root": "LEAK_ROOT_PRIVATE",
	}

	out := scrubPartnerV04Neighborhood(raw)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal scrubbed neighborhood output: %v", err)
	}
	for _, leak := range []string{
		"LEAK_ENV_PRIVATE", "LEAK_DIARY_REF", "LEAK_FEST_PRIVATE",
		"LEAK_PLANT_PRIVATE", "LEAK_ROOT_PRIVATE",
		"moisture_pct", "private_note", "diary_ref", "private_badge",
	} {
		if strings.Contains(string(encoded), leak) {
			t.Fatalf("season scrub leaked %q: %s", leak, encoded)
		}
	}

	env, _ := out["environment"].(map[string]any)
	if env == nil {
		t.Fatalf("expected environment kept, got %+v", out)
	}
	se, _ := env["season_ecology"].(map[string]any)
	if se == nil {
		t.Fatalf("expected season_ecology kept, got %+v", env)
	}
	if se["season"] != "autumn" || se["season_summary_cn"] != "秋风起，院子晾晒正好" || se["sunlight_window"] != "07:10-17:40" {
		t.Fatalf("expected season_ecology passthrough, got %+v", se)
	}

	pub, _ := out["public_life"].(map[string]any)
	if pub == nil {
		t.Fatalf("expected public_life kept, got %+v", out)
	}
	fest, _ := pub["seasonal_festival"].(map[string]any)
	if fest == nil {
		t.Fatalf("expected seasonal_festival kept, got %+v", pub)
	}
	if fest["phase"] != "residual_traces" || fest["title_cn"] != "秋日市集" || fest["residue_note_cn"] != "收摊后彩带与回收箱还在" {
		t.Fatalf("expected festival passthrough, got %+v", fest)
	}
	residue, _ := fest["residue_objects"].([]any)
	if len(residue) != 2 || residue[0] != "彩带" || residue[1] != "回收箱" {
		t.Fatalf("expected residue_objects filtered to strings, got %+v", fest["residue_objects"])
	}

	potted, _ := out["potted_plant"].(map[string]any)
	if potted == nil {
		t.Fatalf("expected potted_plant kept, got %+v", out)
	}
	if potted["leaf_count"] != int64(12) {
		t.Fatalf("expected leaf_count=12, got %+v", potted["leaf_count"])
	}
	if potted["wilt_recovered_count"] != int64(3) {
		t.Fatalf("expected wilt_recovered_count=3, got %+v", potted["wilt_recovered_count"])
	}
	if potted["seasonal_state"] != "winter_dormant" || potted["new_leaf_note_cn"] != "抽了两片新叶" ||
		potted["recovery_note_cn"] != "微蔫浇水后已回挺" || potted["public_care_note_cn"] != "离家时街坊顺手代浇" {
		t.Fatalf("expected potted plant season fields passthrough, got %+v", potted)
	}
	if out["view"] != "partner_default" || out["private_text_included"] != false {
		t.Fatalf("expected partner default envelope, got %+v", out)
	}

	// 非法季节、私密引用与非法计数必须被丢弃，不得借季节通道复活。
	bad := map[string]any{
		"environment": map[string]any{
			"season_ecology": map[string]any{
				"season":            "monsoon",
				"season_summary_cn": "private_greenhouse 备忘",
			},
		},
		"public_life": map[string]any{
			"seasonal_festival": map[string]any{"phase": "ghost_market"},
		},
		"potted_plant": map[string]any{
			"leaf_count":     -2,
			"seasonal_state": "private_room",
		},
	}
	badOut := scrubPartnerV04Neighborhood(bad)
	badEnv, _ := badOut["environment"].(map[string]any)
	badSe, _ := badEnv["season_ecology"].(map[string]any)
	if _, exists := badSe["season"]; exists {
		t.Fatalf("invalid season must be dropped: %+v", badSe)
	}
	if _, exists := badSe["season_summary_cn"]; exists {
		t.Fatalf("private-referencing summary must be dropped: %+v", badSe)
	}
	badPub, _ := badOut["public_life"].(map[string]any)
	badFest, _ := badPub["seasonal_festival"].(map[string]any)
	if _, exists := badFest["phase"]; exists {
		t.Fatalf("invalid festival phase must be dropped: %+v", badFest)
	}
	badPotted, _ := badOut["potted_plant"].(map[string]any)
	for _, gone := range []string{"leaf_count", "seasonal_state"} {
		if _, exists := badPotted[gone]; exists {
			t.Fatalf("invalid potted field %q must be dropped: %+v", gone, badPotted)
		}
	}
}

// TestV08MatterStageSeasonControlsWiring 校验院子抽屉的四季切换按钮、时令/集市/盆栽徽标接线与零 emoji。
func TestV08MatterStageSeasonControlsWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		`data-v04-season="spring"`,
		`data-v04-season="summer"`,
		`data-v04-season="autumn"`,
		`data-v04-season="winter"`,
		`春·抽芽`,
		`夏·长昼`,
		`秋·晴明`,
		`冬·暖窗`,
		`season_ecology`,
		`seasonal_festival`,
		`season_summary_cn`,
		`sunlight_window`,
		`residual_traces`,
		`new_leaf_note_cn`,
		`recovery_note_cn`,
		`public_care_note_cn`,
		`wilt_recovered_count`,
		`叶片 `,
		`冬日休眠省水`,
		`现场在办`,
		`余痕仍在`,
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected season marker %q in web/index.html", marker)
		}
	}

	start := strings.Index(html, `id="homeV04YardDrawer"`)
	if start < 0 {
		t.Fatalf("missing #homeV04YardDrawer")
	}
	end := strings.Index(html[start:], `id="homeV04PublicDrawer"`)
	if end <= 0 {
		t.Fatalf("missing end anchor #homeV04PublicDrawer after yard drawer")
	}
	block := html[start : start+end]
	for _, r := range block {
		if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
			t.Fatalf("yard drawer markup must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
		}
	}
}

// TestV08MatterStageDistinctAnnotationValidationAndForwarding 校验 /api/v07/v04-elastic-play
// 的 share_distinct_annotation 分支：缺细节 / 缺页码 / 缺材料来源一律 400 INVALID_DISTINCT_ANNOTATION，
// 合法字段按限长透传上游，且非法的 shared_with_partner 类型绝不转发。
func TestV08MatterStageDistinctAnnotationValidationAndForwarding(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []map[string]any
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"test-csrf-token"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, m)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v07/v04-elastic-play"

	for _, body := range []string{
		`{"op":"share_distinct_annotation","material_title":"旧地图","page":12}`,
		`{"op":"share_distinct_annotation","material_title":"旧地图","noticed_detail_cn":"页脚画着一只小船"}`,
		`{"op":"share_distinct_annotation","page":12,"noticed_detail_cn":"页脚画着一只小船"}`,
		`{"op":"share_distinct_annotation","material_title":"旧地图","page":0,"noticed_detail_cn":"页脚画着一只小船"}`,
		`{"op":"share_distinct_annotation","material_title":"旧地图","page":100001,"noticed_detail_cn":"页脚画着一只小船"}`,
		`{"op":"share_distinct_annotation","material_title":"旧地图","page":"十二","noticed_detail_cn":"页脚画着一只小船"}`,
		`{"op":"share_distinct_annotation","material_title":"旧地图","page":12,"noticed_detail_cn":"   "}`,
	} {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusBadRequest || doc["reason"] != "INVALID_DISTINCT_ANNOTATION" {
			t.Fatalf("expected 400 INVALID_DISTINCT_ANNOTATION for %s, got %d %s", body, code, raw)
		}
	}
	mu.Lock()
	if n := len(calls); n != 0 {
		t.Fatalf("invalid distinct annotations must never reach upstream, got %d calls", n)
	}
	mu.Unlock()

	longDetail := strings.Repeat("潮", 300)
	longQuote := strings.Repeat("汐", 200)
	validBody := `{"op":"share_distinct_annotation","material_title":"旧地图","page":12,` +
		`"noticed_detail_cn":"` + longDetail + `","quote_excerpt_cn":"` + longQuote + `",` +
		`"annotation_ref":"ann-01","shared_with_partner":true}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, validBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("expected 200 ok:true for valid distinct annotation, got %d %s", code, raw)
	}

	aliasBody := `{"op":"share_distinct_annotation","source_ref":"lib://shelf-3/book-17","page":"8",` +
		`"noticed_detail_cn":"书脊里掉出一张旧车票","shared_with_partner":"yes"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, aliasBody)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("expected 200 ok:true for source_ref annotation, got %d %s", code, raw)
	}

	mu.Lock()
	got := append([]map[string]any(nil), calls...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("expected 2 forwarded payloads, got %d: %+v", len(got), got)
	}
	first := got[0]
	if first["action"] != "share_distinct_annotation" {
		t.Fatalf("expected action share_distinct_annotation, got %+v", first)
	}
	detail, _ := first["noticed_detail_cn"].(string)
	if len([]rune(detail)) != 240 {
		t.Fatalf("expected noticed_detail_cn truncated to 240 runes, got %d", len([]rune(detail)))
	}
	quote, _ := first["quote_excerpt_cn"].(string)
	if len([]rune(quote)) != 160 {
		t.Fatalf("expected quote_excerpt_cn truncated to 160 runes, got %d", len([]rune(quote)))
	}
	if first["material_title"] != "旧地图" || first["annotation_ref"] != "ann-01" || first["shared_with_partner"] != true {
		t.Fatalf("expected optional fields forwarded, got %+v", first)
	}
	if pg, _ := first["page"].(float64); pg != 12 {
		t.Fatalf("expected page 12 forwarded as number, got %#v", first["page"])
	}
	if _, hasKey := first["operation_key"]; !hasKey {
		t.Fatalf("expected operation_key attached, got %+v", first)
	}

	second := got[1]
	if second["action"] != "share_distinct_annotation" || second["source_ref"] != "lib://shelf-3/book-17" {
		t.Fatalf("expected source_ref forwarded, got %+v", second)
	}
	if pg, _ := second["page"].(float64); pg != 8 {
		t.Fatalf("expected numeric-string page coerced to 8, got %#v", second["page"])
	}
	if _, hasKey := second["shared_with_partner"]; hasKey {
		t.Fatalf("non-boolean shared_with_partner must not be forwarded, got %+v", second)
	}
	if _, hasKey := second["material_title"]; hasKey {
		t.Fatalf("absent material_title must not be synthesized, got %+v", second)
	}
}

// TestV08MatterStageScrubDistinctAnnotations 校验 scrubPartnerV04ElasticPlay：
//   - distinct_annotations 中 shared_with_partner != true 的条目整条剔除且不留私有计数；
//   - distinct_annotation_pairs 保留并剥离私人草稿字段、强制 comprehension_score_exists == false；
//   - private_two_phrasings 恒为空切片、withheld_private: true，imagined_reply_cn 绝不外泄。
func TestV08MatterStageScrubDistinctAnnotations(t *testing.T) {
	clean := scrubPartnerV04ElasticPlay(map[string]any{
		"distinct_annotations": []any{
			map[string]any{
				"annotation_ref":             "ann-shared",
				"material_title":             "旧地图",
				"page":                       12,
				"noticed_detail_cn":          "页脚画着一只小船",
				"quote_excerpt_cn":           "潮水退去",
				"shared_with_partner":        true,
				"private_draft_note_cn":      "我其实没读懂",
				"imagined_reply_cn":          "她大概会说这句话",
				"comprehension_score_exists": true,
			},
			map[string]any{
				"annotation_ref":      "ann-private",
				"material_title":      "旧地图",
				"page":                13,
				"noticed_detail_cn":   "只给自己看的念头",
				"shared_with_partner": false,
			},
			map[string]any{
				"annotation_ref":    "ann-unmarked",
				"material_title":    "旧地图",
				"page":              14,
				"noticed_detail_cn": "没有共享标记的条目",
			},
		},
		"distinct_annotation_count": 3,
		"distinct_annotation_pairs": []any{
			map[string]any{
				"pair_id":                    "pair-01",
				"material_title":             "旧地图",
				"page":                       12,
				"same_spot_resonance":        true,
				"comprehension_score_exists": true,
				"subject": map[string]any{
					"noticed_detail_cn":          "我停在页脚的小船",
					"quote_excerpt_cn":           "潮水退去",
					"private_draft_note_cn":      "私下草稿",
					"imagined_reply_cn":          "假想回应",
					"comprehension_score_exists": true,
				},
				"partner": map[string]any{
					"noticed_detail_cn": "我也停在页脚的小船",
					"annotation_ref":    "ann-shared",
				},
			},
			map[string]any{
				"pair_id": "pair-empty",
			},
		},
		"private_two_phrasings": map[string]any{
			"a": "私下说法甲",
			"b": "私下说法乙",
		},
		"imagined_reply": map[string]any{
			"imagined_reply_cn": "她也许会笑出声",
		},
	})
	if clean == nil {
		t.Fatalf("scrub returned nil")
	}

	anns, _ := clean["distinct_annotations"].([]any)
	if len(anns) != 1 {
		t.Fatalf("expected only shared annotation kept, got %d: %+v", len(anns), clean["distinct_annotations"])
	}
	ann, _ := anns[0].(map[string]any)
	if ann["material_title"] != "旧地图" || ann["noticed_detail_cn"] != "页脚画着一只小船" || ann["shared_with_partner"] != true {
		t.Fatalf("expected shared annotation public fields kept, got %+v", ann)
	}
	if ann["comprehension_score_exists"] != false {
		t.Fatalf("expected comprehension_score_exists forced false, got %+v", ann)
	}
	for _, k := range []string{"private_draft_note_cn", "imagined_reply_cn", "private_note"} {
		if _, leaked := ann[k]; leaked {
			t.Fatalf("private/imagined field %q leaked into partner view: %+v", k, ann)
		}
	}
	if _, leaked := clean["distinct_annotation_count"]; leaked {
		t.Fatalf("private annotation count must not be reported, got %+v", clean["distinct_annotation_count"])
	}

	pairs, _ := clean["distinct_annotation_pairs"].([]any)
	if len(pairs) != 1 {
		t.Fatalf("expected one complete pair kept, got %d: %+v", len(pairs), clean["distinct_annotation_pairs"])
	}
	pair, _ := pairs[0].(map[string]any)
	if pair["same_spot_resonance"] != true || pair["comprehension_score_exists"] != false {
		t.Fatalf("expected resonance kept and comprehension score disabled, got %+v", pair)
	}
	for _, sideKey := range []string{"subject", "partner"} {
		side, ok := pair[sideKey].(map[string]any)
		if !ok {
			t.Fatalf("expected pair side %q kept, got %+v", sideKey, pair)
		}
		if side["comprehension_score_exists"] != false {
			t.Fatalf("expected pair side %q comprehension_score_exists false, got %+v", sideKey, side)
		}
		if side["noticed_detail_cn"] == "" || side["noticed_detail_cn"] == nil {
			t.Fatalf("expected pair side %q detail kept, got %+v", sideKey, side)
		}
		if _, leaked := side["private_draft_note_cn"]; leaked {
			t.Fatalf("pair side %q leaked private draft", sideKey)
		}
		if _, leaked := side["imagined_reply_cn"]; leaked {
			t.Fatalf("pair side %q leaked imagined reply", sideKey)
		}
	}

	if p2, ok := clean["private_two_phrasings"].([]any); !ok || len(p2) != 0 {
		t.Fatalf("private_two_phrasings must stay an empty slice, got %#v", clean["private_two_phrasings"])
	}
	if clean["withheld_private"] != true {
		t.Fatalf("expected withheld_private true, got %#v", clean["withheld_private"])
	}

	blob, err := json.Marshal(clean)
	if err != nil {
		t.Fatalf("marshal cleaned payload: %v", err)
	}
	for _, secret := range []string{"私下说法", "假想回应", "她也许会笑出声", "我其实没读懂", "只给自己看的念头", "私下草稿"} {
		if strings.Contains(string(blob), secret) {
			t.Fatalf("partner scrub leaked private distinct-annotation text %q: %s", secret, blob)
		}
	}
}

// TestV08MatterStageDistinctAnnotationWiring 校验 web/index.html 的同读一页控件接线与零 emoji。
func TestV08MatterStageDistinctAnnotationWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		`id="homeV04PlayDrawer"`,
		`id="v04AnnMaterial"`,
		`id="v04AnnPage"`,
		`id="v04AnnDetail"`,
		`id="v04AnnQuote"`,
		`id="btnV04ShareDistinctAnnotation"`,
		`id="v04DistinctAnnotationsList"`,
		`记下我这一页注意到的`,
		`同读一页 · 各自带回不一样的注意（不打理解分）`,
		`share_distinct_annotation`,
		`distinct_annotation_pairs`,
		`正好撞见同一句`,
		`id="v04SharedNotebookList"`,
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected distinct annotation marker %q in web/index.html", marker)
		}
	}

	scanBlock := func(startMark, endMark string) string {
		i := strings.Index(html, startMark)
		if i < 0 {
			t.Fatalf("missing block start marker %q", startMark)
		}
		j := strings.Index(html[i:], endMark)
		if j < 0 {
			t.Fatalf("missing block end marker %q", endMark)
		}
		return html[i : i+j+len(endMark)]
	}
	for _, blk := range []string{
		scanBlock("<!-- waveW5 distinct annotation -->", "<!-- waveW5 distinct annotation end -->"),
		scanBlock("// waveW5 distinct annotation render", "// waveW5 distinct annotation render end"),
		scanBlock("// waveW5 distinct annotation wiring", "// waveW5 distinct annotation wiring end"),
	} {
		for _, r := range blk {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("waveW5 UI block must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
			}
		}
	}
}

// TestV08MatterStageScrubZoneNicknamesTeaAndBookmarks 校验角落小名硬纵深脱敏、
// 热茶等待与诚实书签的安全透传，以及私人隐藏物品仍然整条剔除。
func TestV08MatterStageScrubZoneNicknamesTeaAndBookmarks(t *testing.T) {
	raw := map[string]any{
		"matter_space": map[string]any{
			"zones": []any{
				map[string]any{"zone_id": "window_nook", "label_cn": "窗边角落", "visibility": "shared"},
				map[string]any{"zone_id": "desk_corner", "label_cn": "书桌角", "visibility": "shared"},
			},
			"zone_nicknames": map[string]any{
				"window_nook": map[string]any{
					"zone_id":             "window_nook",
					"nickname_cn":         "窗边小窝",
					"shared_with_partner": true,
					"private_note_cn":     "私藏称呼来源",
				},
				"desk_corner": map[string]any{
					"zone_id":             "desk_corner",
					"nickname_cn":         "偷偷叫它小破桌",
					"shared_with_partner": false,
				},
				"bed_nook": map[string]any{
					"zone_id":     "bed_nook",
					"nickname_cn": "没标记的称呼",
				},
			},
			"objects": []any{
				map[string]any{
					"object_id":             "hot_tea",
					"label_cn":              "热红茶",
					"item_kind":             "drink",
					"thermal":               "hot",
					"scalding_until_iso":    "2035-01-01T08:00:00Z",
					"scalding_wait_minutes": 6,
					"bookmark_page":         12,
					"revisit_offset":        -2,
					"parent_id":             "window_nook",
				},
				map[string]any{
					"object_id":      "sealed_letter",
					"label_cn":       "封好的信",
					"item_kind":      "paper",
					"sealed":         true,
					"bookmark_page":  41,
					"revisit_offset": -3,
					"parent_id":      "window_nook",
				},
				map[string]any{
					"object_id":      "secret_diary",
					"label_cn":       "私人日记",
					"item_kind":      "paper",
					"parent_id":      "subject_private_drawer",
					"bookmark_page":  7,
					"revisit_offset": -1,
				},
			},
		},
	}

	clean := scrubPartnerV08LivingTraces(raw)
	ms, ok := clean["matter_space"].(map[string]any)
	if !ok || ms == nil {
		t.Fatalf("expected matter_space kept, got %+v", clean["matter_space"])
	}

	nicks, ok := ms["zone_nicknames"].(map[string]any)
	if !ok {
		t.Fatalf("expected zone_nicknames kept, got %+v", ms["zone_nicknames"])
	}
	if len(nicks) != 1 {
		t.Fatalf("expected only shared nickname kept, got %d: %+v", len(nicks), nicks)
	}
	nick, ok := nicks["window_nook"].(map[string]any)
	if !ok {
		t.Fatalf("expected shared nickname under window_nook, got %+v", nicks)
	}
	if nick["zone_id"] != "window_nook" || nick["nickname_cn"] != "窗边小窝" || nick["shared_with_partner"] != true {
		t.Fatalf("expected shared nickname public fields kept, got %+v", nick)
	}
	if _, leaked := nick["private_note_cn"]; leaked {
		t.Fatalf("private nickname note leaked: %+v", nick)
	}
	for _, dropped := range []string{"desk_corner", "bed_nook"} {
		if _, leaked := nicks[dropped]; leaked {
			t.Fatalf("unshared nickname %q must be dropped, got %+v", dropped, nicks)
		}
	}

	objs, ok := ms["objects"].([]any)
	if !ok {
		t.Fatalf("expected objects kept, got %+v", ms["objects"])
	}
	byID := map[string]map[string]any{}
	for _, item := range objs {
		if om, isMap := item.(map[string]any); isMap {
			if id := v08MatterStringField(om, "object_id"); id != "" {
				byID[id] = om
			}
		}
	}
	if _, leaked := byID["secret_diary"]; leaked {
		t.Fatalf("private drawer object must be dropped entirely, got %+v", byID)
	}
	tea, found := byID["hot_tea"]
	if !found {
		t.Fatalf("expected hot tea object kept, got %+v", byID)
	}
	if tea["scalding_until_iso"] != "2035-01-01T08:00:00Z" {
		t.Fatalf("expected scalding_until_iso passthrough, got %+v", tea)
	}
	if tea["scalding_wait_minutes"] != 6 {
		t.Fatalf("expected scalding_wait_minutes passthrough, got %+v", tea)
	}
	if tea["bookmark_page"] != 12 || tea["revisit_offset"] != -2 {
		t.Fatalf("expected honest bookmark passthrough, got %+v", tea)
	}
	sealed, found := byID["sealed_letter"]
	if !found {
		t.Fatalf("expected sealed letter kept, got %+v", byID)
	}
	for _, key := range []string{"bookmark_page", "revisit_offset", "sealed"} {
		if _, leaked := sealed[key]; leaked {
			t.Fatalf("sealed object must not expose %q, got %+v", key, sealed)
		}
	}

	blob, err := json.Marshal(clean)
	if err != nil {
		t.Fatalf("marshal cleaned payload: %v", err)
	}
	for _, secret := range []string{"偷偷叫它小破桌", "没标记的称呼", "私藏称呼来源", "私人日记"} {
		if strings.Contains(string(blob), secret) {
			t.Fatalf("partner scrub leaked private nickname/object text %q: %s", secret, blob)
		}
	}
}

// TestV08MatterStageZoneNicknamesTeaBookmarksWiring 校验 web/index.html 的角落小名胶囊、
// 热茶与书签状态标识，以及情绪抽屉里更贴合原著人味的温和文案，并做零 emoji 扫描。
func TestV08MatterStageZoneNicknamesTeaBookmarksWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	for _, marker := range []string{
		"zone_nicknames",
		"叫作「",
		"scalding_until_iso",
		"scalding_wait_minutes",
		"刚泡好烫嘴 · 先晾几分钟",
		"bookmark_page",
		"revisit_offset",
		"夹在第 ",
		"回翻重看",
		"没来由的轻微低落（不是你的错）",
		"送礼或口头道歉不算翻篇 · 只看后续真实改动",
		"婉拒零亏欠 · 睡醒前不再问",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected matter/nickname marker %q in web/index.html", marker)
		}
	}

	start := strings.Index(html, "function renderV08MatterSpace")
	if start < 0 {
		t.Fatalf("missing renderV08MatterSpace")
	}
	end := strings.Index(html[start:], "async function loadV08LivingTraces")
	if end <= 0 {
		t.Fatalf("missing loadV08LivingTraces after renderV08MatterSpace")
	}
	renderBlock := html[start : start+end]
	for _, marker := range []string{"zone_nicknames", "叫作「", "刚泡好烫嘴 · 先晾几分钟", "夹在第 ", "回翻重看"} {
		if !strings.Contains(renderBlock, marker) {
			t.Fatalf("expected render marker %q inside renderV08MatterSpace", marker)
		}
	}

	for _, r := range renderBlock {
		if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
			t.Fatalf("matter render block must not contain emoji/symbol rune %q (U+%04X)", string(r), r)
		}
	}
}

// TestV08MatterStageScrubStagingCorner 校验 GET /api/v08/living-traces 的
// 顺手暂放角白名单投影：合法字段干净透传；obligation_debt 永为 0、messy_guilt
// 永为 false；混入 private / messy_score / attachment_score / item_ids 或超长
// 文本被严密剥离与截断；私人件名不出头；上游只给 zones/objects 时按可见集合推导。
func TestV08MatterStageScrubStagingCorner(t *testing.T) {
	longNote := strings.Repeat("整", 80)
	raw := map[string]any{
		"matter_space": map[string]any{
			"staging_corner": map[string]any{
				"zone_id":          "home_staging_corner",
				"label_cn":         "顺手暂放角",
				"capacity_slots":   4,
				"occupied_slots":   3,
				"free_slots":       1,
				"is_full":          false,
				"obligation_debt":  5,
				"messy_guilt":      true,
				"item_labels_cn":   []any{"折叠伞", "私人日记", "便签纸", "secret_box", "外套"},
				"note_cn":          longNote,
				"messy_score":      9,
				"attachment_score": 0.8,
				"item_ids":         []any{"secret_diary"},
				"unknown_future":   "不该透传",
			},
		},
	}
	clean := scrubPartnerV08LivingTraces(raw)
	ms, ok := clean["matter_space"].(map[string]any)
	if !ok || ms == nil {
		t.Fatalf("expected matter_space kept, got %+v", clean["matter_space"])
	}
	corner, ok := ms["staging_corner"].(map[string]any)
	if !ok || corner == nil {
		t.Fatalf("expected staging_corner kept, got %+v", ms["staging_corner"])
	}
	if corner["zone_id"] != "home_staging_corner" || corner["label_cn"] != "顺手暂放角" {
		t.Fatalf("expected safe identity fields kept, got %+v", corner)
	}
	if corner["capacity_slots"] != 4 || corner["occupied_slots"] != 3 || corner["free_slots"] != 1 || corner["is_full"] != false {
		t.Fatalf("expected slot counts kept, got %+v", corner)
	}
	if corner["obligation_debt"] != 0 {
		t.Fatalf("obligation_debt must always be 0, got %+v", corner["obligation_debt"])
	}
	if corner["messy_guilt"] != false {
		t.Fatalf("messy_guilt must always be false, got %+v", corner["messy_guilt"])
	}
	labels, ok := corner["item_labels_cn"].([]any)
	if !ok {
		t.Fatalf("expected item_labels_cn kept, got %+v", corner["item_labels_cn"])
	}
	if len(labels) != 3 || labels[0] != "折叠伞" || labels[1] != "便签纸" || labels[2] != "外套" {
		t.Fatalf("expected private-looking labels stripped, got %+v", labels)
	}
	note, _ := corner["note_cn"].(string)
	if runes := []rune(note); len(runes) != 60 {
		t.Fatalf("expected note_cn truncated to 60 runes, got %d: %q", len(runes), note)
	}
	for _, key := range []string{"private", "messy_score", "attachment_score", "item_ids", "unknown_future"} {
		if _, leaked := corner[key]; leaked {
			t.Fatalf("staging_corner must not leak %q, got %+v", key, corner)
		}
	}
	blob, err := json.Marshal(clean)
	if err != nil {
		t.Fatalf("marshal cleaned payload: %v", err)
	}
	for _, leaked := range []string{"secret_diary", "messy_score", "attachment_score", "私人日记", "secret_box"} {
		if strings.Contains(string(blob), leaked) {
			t.Fatalf("cleaned payload leaked %q: %s", leaked, blob)
		}
	}

	// 满格与越界占位：占位数被夹到容量上限，永不伪造“超载”压力。
	full := v08ScrubStagingCorner(map[string]any{
		"zone_id":        "home_staging_corner",
		"capacity_slots": 4,
		"occupied_slots": 9,
	}, nil)
	if full["occupied_slots"] != 4 || full["free_slots"] != 0 || full["is_full"] != true {
		t.Fatalf("expected full clamp at capacity, got %+v", full)
	}
	if full["obligation_debt"] != 0 || full["messy_guilt"] != false {
		t.Fatalf("expected zero-debt constants, got %+v", full)
	}

	// 其它区域或带私人标记的暂放角整条不留。
	if got := v08ScrubStagingCorner(map[string]any{"zone_id": "home_desk"}, nil); got != nil {
		t.Fatalf("non-staging zone must be dropped, got %+v", got)
	}
	if got := v08ScrubStagingCorner(map[string]any{
		"zone_id": "home_staging_corner", "private": true, "occupied_slots": 3,
	}, nil); got != nil {
		t.Fatalf("private staging corner must be dropped, got %+v", got)
	}

	// 上游只给 zones / objects 时，用清洗后的可见集合推导；私人件不计入占位。
	derivedRaw := map[string]any{
		"matter_space": map[string]any{
			"zones": []any{
				map[string]any{
					"zone_id":        "home_staging_corner",
					"label_cn":       "顺手暂放角",
					"capacity_slots": 4,
					"occupancy":      2,
					"visibility":     "shared",
				},
			},
			"objects": []any{
				map[string]any{"object_id": "umbrella", "label_cn": "折叠伞", "parent_id": "home_staging_corner"},
				map[string]any{"object_id": "note", "label_cn": "便签纸", "parent_id": "home_staging_corner"},
				map[string]any{"object_id": "diary", "label_cn": "私人日记", "parent_id": "home_staging_corner", "visibility": "private"},
				map[string]any{"object_id": "hidden_thing", "label_cn": "隐藏小物", "parent_id": "home_staging_corner", "private": true},
			},
		},
	}
	derivedClean := scrubPartnerV08LivingTraces(derivedRaw)
	dms, _ := derivedClean["matter_space"].(map[string]any)
	dCorner, ok := dms["staging_corner"].(map[string]any)
	if !ok || dCorner == nil {
		t.Fatalf("expected derived staging_corner, got %+v", dms["staging_corner"])
	}
	if dCorner["occupied_slots"] != 2 || dCorner["free_slots"] != 2 || dCorner["is_full"] != false {
		t.Fatalf("expected occupancy counted from visible objects only, got %+v", dCorner)
	}
	dLabels, _ := dCorner["item_labels_cn"].([]any)
	if len(dLabels) != 2 {
		t.Fatalf("expected only visible labels derived, got %+v", dLabels)
	}
	dBlob, err := json.Marshal(derivedClean)
	if err != nil {
		t.Fatalf("marshal derived payload: %v", err)
	}
	for _, leaked := range []string{"隐藏小物", "\"diary\"", "private\":true"} {
		if strings.Contains(string(dBlob), leaked) {
			t.Fatalf("derived payload leaked %q: %s", leaked, dBlob)
		}
	}
}
