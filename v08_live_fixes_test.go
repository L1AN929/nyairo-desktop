package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestV08LiveUnifiedOutboxProactivePollAndAck(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	type ackCall struct {
		Action       string
		ItemID       string
		ItemKind     string
		OperationKey string
		StatusCode   int
	}

	var mu sync.Mutex
	itemStatus := "APPROVED_FOR_DELIVERY"
	includeLegacyNote := false
	includeDeferred := false
	quietHoursActive := false
	sawForbiddenHeader := false
	seenOpKeys := map[string]string{}
	ackCalls := make([]ackCall, 0, 8)
	allowedAckKeys := map[string]bool{
		"action":               true,
		"item_id":              true,
		"item_kind":            true,
		"operation_key":        true,
		"transport_receipt_id": true,
	}

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Actor") != "" {
			mu.Lock()
			sawForbiddenHeader = true
			mu.Unlock()
		}

		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_outbox_live"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/outbound/pending":
			mu.Lock()
			st := itemStatus
			qh := quietHoursActive
			withDef := includeDeferred
			mu.Unlock()

			items := []any{}
			if st == "APPROVED_FOR_DELIVERY" || st == "CLAIMED_BY_TRANSPORT" {
				items = append(items, map[string]any{
					"item_id":          "out_1125f18739066d6d",
					"item_kind":        "proactive_outreach",
					"channel":          "desktop_note",
					"status":           st,
					"reason_kind":      "weather_or_environment_shift",
					"text":             "外头突然落雨起风了，出门的话记得顺手带把伞。",
					"created_at":       "2026-11-21T09:10:00+08:00",
					"quiet_hours_held": qh,
					"deliverable_now":  !qh,
					// 模拟私密或内部字段，验证伴侣视角严格剥离
					"private_note":     "SECRET_PRIVATE_SHOULD_NEVER_LEAK",
					"raw_draft":        "SECRET_RAW_DRAFT",
					"capability_token": "nycap_secret_leak",
				})
				// 静默时段扣留项绝不可被当成可投递提醒
				items = append(items, map[string]any{
					"item_id":          "out_held_quiet_01",
					"item_kind":        "proactive_outreach",
					"channel":          "desktop_note",
					"status":           "APPROVED_FOR_DELIVERY",
					"reason_kind":      "care_check_in",
					"text":             "这条应当被安静时段扣留",
					"created_at":       "2026-11-21T09:11:00+08:00",
					"quiet_hours_held": true,
					"deliverable_now":  false,
				})
			}
			if withDef && !qh {
				items = append(items, map[string]any{
					"item_id":          "msg_def_99",
					"item_kind":        "deferred_reply_ready",
					"channel":          "session_reply",
					"status":           "READY_TO_REPLY",
					"user_full_text":   "刚才问你的晚饭安排，现在可以聊啦。",
					"ready_at":         "2026-11-21T09:12:00+08:00",
					"quiet_hours_held": false,
					"deliverable_now":  true,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"status":     "ok",
				"zero_write": true,
				"data": map[string]any{
					"schema":             "phone.outbound.pending.v1",
					"quiet_hours_active": qh,
					"pending_count":      len(items),
					"items":              items,
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v03/ecology":
			mu.Lock()
			st := itemStatus
			withLeg := includeLegacyNote
			mu.Unlock()
			records := []any{}
			if st == "APPROVED_FOR_DELIVERY" || st == "DELIVERED" {
				// 与统一发件箱同 item_id，验证合并时绝不重复计数
				records = append(records, map[string]any{
					"outbound_id": "out_1125f18739066d6d",
					"status":      "DELIVERED",
					"text":        "外头突然落雨起风了，出门的话记得顺手带把伞。",
				})
			}
			deskNotes := []any{}
			if withLeg {
				deskNotes = append(deskNotes, map[string]any{
					"note_id": "dn_legacy_merge_1",
					"status":  "DELIVERED",
					"summary": "玄关柜上放着新配的钥匙扣",
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"desk_notes": deskNotes,
					"reality_bridge": map[string]any{
						"outbound_gate": map[string]any{
							"records": records,
						},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/autonomy/rhythm":
			mu.Lock()
			withDef := includeDeferred
			mu.Unlock()
			pending := []any{}
			if withDef {
				// 与统一发件箱同 msg_id，验证 ready_reply_count 不重复计数
				pending = append(pending, map[string]any{
					"msg_id":               "msg_def_99",
					"status":               "READY_TO_REPLY",
					"partner_text_preview": "刚才问你的晚饭安排，现在可以聊啦。",
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"reply_rhythm": map[string]any{
						"pending_messages": pending,
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/outbound/ack":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "reason_code": "BAD_JSON"})
				return
			}
			for k := range body {
				if !allowedAckKeys[k] {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "reason_code": "INVALID_FIELDS"})
					return
				}
			}
			act, _ := body["action"].(string)
			iid, _ := body["item_id"].(string)
			ikind, _ := body["item_kind"].(string)
			opKey, _ := body["operation_key"].(string)
			if act == "" || iid == "" || ikind == "" || opKey == "" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "reason_code": "MISSING_REQUIRED_FIELD"})
				return
			}

			mu.Lock()
			if prevSt, dup := seenOpKeys[opKey]; dup {
				ackCalls = append(ackCalls, ackCall{Action: act, ItemID: iid, ItemKind: ikind, OperationKey: opKey, StatusCode: http.StatusOK})
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":              true,
					"already_applied": true,
					"command_status":  "DUPLICATE",
					"data":            map[string]any{"item_status": prevSt},
				})
				return
			}
			code := http.StatusOK
			switch act {
			case "claim":
				if itemStatus != "APPROVED_FOR_DELIVERY" && itemStatus != "CLAIMED_BY_TRANSPORT" {
					code = http.StatusConflict
				} else {
					itemStatus = "CLAIMED_BY_TRANSPORT"
				}
			case "ack_delivered":
				if itemStatus != "APPROVED_FOR_DELIVERY" && itemStatus != "CLAIMED_BY_TRANSPORT" {
					code = http.StatusConflict
				} else {
					itemStatus = "DELIVERED"
				}
			case "ack_read":
				// 严格校验状态机：仅 DELIVERED / READ 允许 ack_read，未 DELIVERED 直接 409！
				if itemStatus != "DELIVERED" && itemStatus != "READ" {
					code = http.StatusConflict
				} else {
					itemStatus = "READ"
				}
			default:
				code = http.StatusBadRequest
			}
			curSt := itemStatus
			if code == http.StatusOK {
				seenOpKeys[opKey] = curSt
			}
			ackCalls = append(ackCalls, ackCall{Action: act, ItemID: iid, ItemKind: ikind, OperationKey: opKey, StatusCode: code})
			mu.Unlock()

			w.WriteHeader(code)
			if code != http.StatusOK {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "reason_code": "OUTBOUND_STATE_CONFLICT"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":             true,
				"command_status": "APPLIED",
				"data": map[string]any{
					"item_id":     iid,
					"item_kind":   ikind,
					"action":      act,
					"item_status": curSt,
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)

	// 避开当前本地时刻设置安静时段，保证全天稳定运行
	now := time.Now()
	farHour := (now.Hour() + 12) % 24
	quietCfg := fmt.Sprintf(`{"enabled":true,"quiet_start":"%02d:00","quiet_end":"%02d:01"}`, farHour, farHour)
	codeCfg, rawCfg, _ := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", quietCfg)
	if codeCfg != http.StatusOK {
		t.Fatalf("configure proactive failed: %d %s", codeCfg, rawCfg)
	}

	// 1. 单条 APPROVED_FOR_DELIVERY 雨天提醒 -> pending_ping 非空，unread_count == 1，且无私密泄漏
	code1, raw1, doc1 := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/proactive", "")
	if code1 != http.StatusOK || doc1["ok"] != true {
		t.Fatalf("GET /api/v07/proactive failed: %d %s", code1, raw1)
	}
	for _, secret := range []string{"SECRET_PRIVATE", "SECRET_RAW_DRAFT", "nycap_secret_leak", "out_held_quiet_01"} {
		if strings.Contains(raw1, secret) {
			t.Fatalf("GET /api/v07/proactive leaked forbidden/held content %q: %s", secret, raw1)
		}
	}
	if int(doc1["unread_count"].(float64)) != 1 {
		t.Fatalf("expected unread_count=1 (deduped against v03/ecology), got %v raw=%s", doc1["unread_count"], raw1)
	}
	if doc1["in_quiet_hours"] != false {
		t.Fatalf("expected in_quiet_hours=false, got %v", doc1["in_quiet_hours"])
	}
	ping1, okP := doc1["pending_ping"].(map[string]any)
	if !okP || ping1 == nil {
		t.Fatalf("expected pending_ping != nil, got %s", raw1)
	}
	if ping1["item_id"] != "out_1125f18739066d6d" ||
		ping1["item_kind"] != "proactive_outreach" ||
		ping1["status"] != "APPROVED_FOR_DELIVERY" ||
		ping1["source"] != "unified_outbox" ||
		ping1["reason_kind"] != "weather_or_environment_shift" ||
		ping1["text"] != "外头突然落雨起风了，出门的话记得顺手带把伞。" {
		t.Fatalf("unexpected pending_ping fields: %+v", ping1)
	}
	if items1, okI := doc1["pending_items"].([]any); !okI || len(items1) != 1 {
		t.Fatalf("expected pending_items len=1, got %+v", doc1["pending_items"])
	}

	// 2. 合并 deferred_reply_ready 与旧版 desk_note 时去重且 ready_reply_count == 1
	mu.Lock()
	includeLegacyNote = true
	includeDeferred = true
	mu.Unlock()
	code2, raw2, doc2 := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/proactive", "")
	if code2 != http.StatusOK {
		t.Fatalf("GET proactive merge failed: %d %s", code2, raw2)
	}
	if int(doc2["unread_count"].(float64)) != 3 {
		t.Fatalf("expected unread_count=3 (rain + deferred + legacy note, no double-count), got %v raw=%s", doc2["unread_count"], raw2)
	}
	if int(doc2["ready_reply_count"].(float64)) != 1 {
		t.Fatalf("expected ready_reply_count=1 (no double-count with autonomy/rhythm), got %v raw=%s", doc2["ready_reply_count"], raw2)
	}

	// 3. 上游 quiet_hours_active == true 时尊重安静时段
	mu.Lock()
	quietHoursActive = true
	mu.Unlock()
	codeQ, rawQ, docQ := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/proactive", "")
	if codeQ != http.StatusOK || docQ["in_quiet_hours"] != true || docQ["pending_ping"] != nil || int(docQ["unread_count"].(float64)) != 0 {
		t.Fatalf("expected upstream quiet_hours_active honored, got %d %s", codeQ, rawQ)
	}
	mu.Lock()
	quietHoursActive = false
	includeLegacyNote = false
	includeDeferred = false
	mu.Unlock()

	// 4. POST /api/v07/proactive ack：自动完成 APPROVED_FOR_DELIVERY -> DELIVERED -> READ 且零 409！
	ackBody := `{"action":"ack","item_id":"out_1125f18739066d6d","item_kind":"proactive_outreach"}`
	codeAck, rawAck, docAck := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", ackBody)
	if codeAck != http.StatusOK || docAck["ok"] != true {
		t.Fatalf("POST /api/v07/proactive ack failed: %d %s", codeAck, rawAck)
	}
	obAck, _ := docAck["outbound_ack"].(map[string]any)
	if obAck == nil || obAck["ok"] != true || obAck["item_status"] != "READ" {
		t.Fatalf("expected outbound_ack ok=true item_status=READ, got %s", rawAck)
	}

	mu.Lock()
	callsSnap := append([]ackCall(nil), ackCalls...)
	finalStatus := itemStatus
	forbiddenHdr := sawForbiddenHeader
	mu.Unlock()

	if forbiddenHdr {
		t.Fatalf("desktop forwarded forbidden subject capability/auth header to /api/phone/outbound/*")
	}
	if finalStatus != "READ" {
		t.Fatalf("expected backend item status READ, got %q", finalStatus)
	}
	if len(callsSnap) != 2 {
		t.Fatalf("expected exactly 2 state transitions (ack_delivered -> ack_read), got %+v", callsSnap)
	}
	if callsSnap[0].Action != "ack_delivered" || callsSnap[0].OperationKey != "desk_ack_delivered_out_1125f18739066d6d" || callsSnap[0].StatusCode != http.StatusOK {
		t.Fatalf("unexpected step 1 ack call: %+v", callsSnap[0])
	}
	if callsSnap[1].Action != "ack_read" || callsSnap[1].OperationKey != "desk_ack_read_out_1125f18739066d6d" || callsSnap[1].StatusCode != http.StatusOK {
		t.Fatalf("unexpected step 2 ack call: %+v", callsSnap[1])
	}

	// 5. 确认已读后再次 GET /api/v07/proactive 返回空
	codeAfter, rawAfter, docAfter := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/proactive", "")
	if codeAfter != http.StatusOK || docAfter["pending_ping"] != nil || int(docAfter["unread_count"].(float64)) != 0 {
		t.Fatalf("expected empty proactive after ack, got %d %s", codeAfter, rawAfter)
	}
}

func TestV08LiveUnifiedOutboxClaimDefaultKindAndLegacyFallback(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	t.Run("ClaimAndDefaultProactiveKindForOutPrefix", func(t *testing.T) {
		t.Setenv("LOCALAPPDATA", t.TempDir())
		var mu sync.Mutex
		st := "APPROVED_FOR_DELIVERY"
		var seen []map[string]any

		phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			switch {
			case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_claim_test"})
			case r.Method == http.MethodPost && r.URL.Path == "/api/phone/outbound/ack":
				var b map[string]any
				_ = json.NewDecoder(r.Body).Decode(&b)
				act, _ := b["action"].(string)
				mu.Lock()
				seen = append(seen, b)
				switch act {
				case "claim":
					st = "CLAIMED_BY_TRANSPORT"
				case "ack_delivered":
					st = "DELIVERED"
				case "ack_read":
					st = "READ"
				}
				cur := st
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":   true,
					"data": map[string]any{"item_status": cur},
				})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer phoneSrv.Close()

		d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)

		// 1) claim with only item_id starting with out_ (item_kind omitted -> defaults to proactive_outreach)
		codeC, rawC, docC := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", `{"action":"claim","item_id":"out_default_kind_1"}`)
		if codeC != http.StatusOK || docC["ok"] != true {
			t.Fatalf("claim failed: %d %s", codeC, rawC)
		}
		// 2) ack_delivered
		codeD, rawD, _ := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", `{"action":"ack_delivered","item_id":"out_default_kind_1"}`)
		if codeD != http.StatusOK {
			t.Fatalf("ack_delivered failed: %d %s", codeD, rawD)
		}
		// 3) dismiss with bare ping_id="out_default_kind_1" + status="DELIVERED" -> direct ack_read
		codeR, rawR, _ := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", `{"action":"dismiss","ping_id":"out_default_kind_1","status":"DELIVERED"}`)
		if codeR != http.StatusOK {
			t.Fatalf("dismiss failed: %d %s", codeR, rawR)
		}

		mu.Lock()
		got := append([]map[string]any(nil), seen...)
		mu.Unlock()
		if len(got) != 3 {
			t.Fatalf("expected 3 ack calls (claim, ack_delivered, ack_read), got %+v", got)
		}
		if got[0]["action"] != "claim" || got[0]["item_kind"] != "proactive_outreach" || got[0]["operation_key"] != "desk_claim_out_default_kind_1" {
			t.Fatalf("unexpected claim call: %+v", got[0])
		}
		if got[1]["action"] != "ack_delivered" || got[1]["item_kind"] != "proactive_outreach" || got[1]["operation_key"] != "desk_ack_delivered_out_default_kind_1" {
			t.Fatalf("unexpected ack_delivered call: %+v", got[1])
		}
		if got[2]["action"] != "ack_read" || got[2]["item_kind"] != "proactive_outreach" || got[2]["operation_key"] != "desk_ack_read_out_default_kind_1" {
			t.Fatalf("unexpected ack_read call: %+v", got[2])
		}
	})

	t.Run("LegacyEcologyOnlyFallbackStillWorks", func(t *testing.T) {
		t.Setenv("LOCALAPPDATA", t.TempDir())
		var mu sync.Mutex
		var ecoAckedID string

		phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			switch {
			case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_leg"})
			case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v03/ecology":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"data": map[string]any{
						"desk_notes": []any{
							map[string]any{
								"note_id": "leg_note_77",
								"status":  "DELIVERED",
								"summary": "旧版接口上的桌边便签",
							},
						},
					},
				})
			case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v03/ecology":
				var b map[string]any
				_ = json.NewDecoder(r.Body).Decode(&b)
				if b["action"] == "ack_outbound_read" {
					mu.Lock()
					ecoAckedID, _ = b["record_id"].(string)
					mu.Unlock()
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			default:
				// 不提供 /api/phone/outbound/pending 或 /api/phone/outbound/ack
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer phoneSrv.Close()

		d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)
		now := time.Now()
		farHour := (now.Hour() + 12) % 24
		quietCfg := fmt.Sprintf(`{"enabled":true,"quiet_start":"%02d:00","quiet_end":"%02d:01"}`, farHour, farHour)
		_, _, _ = v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", quietCfg)

		codeG, rawG, docG := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/proactive", "")
		if codeG != http.StatusOK || docG["pending_ping"] == nil || !strings.Contains(rawG, "旧版接口上的桌边便签") {
			t.Fatalf("legacy ecology GET fallback failed: %d %s", codeG, rawG)
		}
		codeP, rawP, _ := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", `{"action":"dismiss","ping_id":"eco:leg_note_77"}`)
		if codeP != http.StatusOK {
			t.Fatalf("legacy ecology dismiss failed: %d %s", codeP, rawP)
		}
		mu.Lock()
		acked := ecoAckedID
		mu.Unlock()
		if acked != "leg_note_77" {
			t.Fatalf("expected legacy /api/phone/v03/ecology ack_outbound_read for leg_note_77, got %q", acked)
		}
	})
}

func writeTestWorldPackage(t *testing.T, pkgDir, worldID, worldName, placeID, placeName string) {
	t.Helper()
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir world package %s: %v", pkgDir, err)
	}
	writeJSON := func(name string, v any) {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, name), b, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	writeJSON("world.json", map[string]any{
		"world_id": worldID,
		"name":     worldName,
	})
	writeJSON("topology.json", map[string]any{
		"locations": []any{
			map[string]any{
				"location_id": placeID,
				"name":        placeName,
				"kind":        "home",
			},
		},
		"edges": []any{},
	})
	writeJSON("objects.json", map[string]any{
		"objects": []any{
			map[string]any{
				"object_id":   "desk_lamp",
				"name":        "台灯",
				"location_id": placeID,
			},
		},
	})
	previewHTML := fmt.Sprintf(`<html><body><h2>%s<span>indoor</span></h2><svg viewBox="0 0 100 100"><rect x="10" y="10" width="80" height="80" fill="#eee"/></svg></body></html>`, placeName)
	if err := os.WriteFile(filepath.Join(pkgDir, "preview.html"), []byte(previewHTML), 0o644); err != nil {
		t.Fatalf("write preview.html: %v", err)
	}
}

func TestV08LiveWorldPackagePathResolution(t *testing.T) {
	// 1) 默认 nyairo_day.py init 布局：<DayRoot>/one-day/world-package
	t.Run("DefaultOneDayWorldPackage", func(t *testing.T) {
		invalidateWorldPackageCache()
		dayRoot := t.TempDir()
		writeTestWorldPackage(t, filepath.Join(dayRoot, "one-day", "world-package"), "nagiura_default", "凪浦", "home", "临海的住居")

		cfg := defaultConfig()
		cfg.DayRoot = dayRoot
		bundle := loadWorldPackageBundle(cfg)
		if bundle["ok"] != true {
			t.Fatalf("expected loadWorldPackageBundle ok=true for one-day/world-package, got %+v", bundle)
		}
		worldDoc, _ := bundle["world"].(map[string]any)
		if worldDoc["world_id"] != "nagiura_default" {
			t.Fatalf("expected world_id=nagiura_default, got %+v", worldDoc)
		}
		topoDoc, _ := bundle["topology"].(map[string]any)
		locs, _ := topoDoc["locations"].([]any)
		if len(locs) != 1 {
			t.Fatalf("expected 1 topology location, got %+v", topoDoc)
		}
		objs, _ := bundle["objects"].([]any)
		if len(objs) != 1 {
			t.Fatalf("expected 1 furnishing/object, got %+v", objs)
		}
		fps, _ := bundle["floorplans"].(map[string]string)
		if fps["home"] == "" || fps["临海的住居"] == "" {
			t.Fatalf("expected sanitized floorplans for home, got %+v", fps)
		}

		// 同时验证 HTTP 路由 GET /api/v05/world-package
		d := &Desktop{cfg: cfg}
		mux := http.NewServeMux()
		d.registerV05Routes(mux)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v05/world-package", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v05/world-package status=%d", rec.Code)
		}
		var httpDoc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &httpDoc); err != nil {
			t.Fatalf("decode world-package json: %v", err)
		}
		if httpDoc["ok"] != true {
			t.Fatalf("expected HTTP /api/v05/world-package ok=true, got %s", rec.Body.String())
		}
	})

	// 2) instance.json 指定 world_package_dir 优先于 one-day/world-package
	t.Run("InstanceJSONPriorityAndTraversalRejection", func(t *testing.T) {
		invalidateWorldPackageCache()
		dayRoot := t.TempDir()
		writeTestWorldPackage(t, filepath.Join(dayRoot, "one-day", "world-package"), "fallback_one_day", "回退小镇", "home", "小屋")
		writeTestWorldPackage(t, filepath.Join(dayRoot, "custom-pkg"), "custom_from_inst", "自定义海港", "harbor", "港口住居")

		instBytes, _ := json.Marshal(map[string]any{"world_package": "custom-pkg"})
		if err := os.WriteFile(filepath.Join(dayRoot, "instance.json"), instBytes, 0o644); err != nil {
			t.Fatalf("write instance.json: %v", err)
		}

		cfg := defaultConfig()
		cfg.DayRoot = dayRoot
		bundle := loadWorldPackageBundle(cfg)
		worldDoc, _ := bundle["world"].(map[string]any)
		if bundle["ok"] != true || worldDoc["world_id"] != "custom_from_inst" {
			t.Fatalf("expected instance.json world_package to win, got %+v", bundle)
		}

		// 恶意路径穿越 ../../etc 必须被拒绝并安全回退至 one-day/world-package
		invalidateWorldPackageCache()
		badInst, _ := json.Marshal(map[string]any{"world_package_dir": "../../etc"})
		if err := os.WriteFile(filepath.Join(dayRoot, "instance.json"), badInst, 0o644); err != nil {
			t.Fatalf("write malicious instance.json: %v", err)
		}
		bundleSafe := loadWorldPackageBundle(cfg)
		worldSafe, _ := bundleSafe["world"].(map[string]any)
		if bundleSafe["ok"] != true || worldSafe["world_id"] != "fallback_one_day" {
			t.Fatalf("expected traversal path rejected and fallback to one-day/world-package, got %+v", bundleSafe)
		}
	})

	// 3) one-day/instance.json、legacy world-package 与 one-day/world-home/world-package 回退
	t.Run("OneDayInstanceAndFallbacks", func(t *testing.T) {
		// 3a) one-day/instance.json
		invalidateWorldPackageCache()
		dayRootA := t.TempDir()
		writeTestWorldPackage(t, filepath.Join(dayRootA, "one-day", "alt-pkg"), "alt_nested", "内嵌小镇", "room", "书房")
		instNested, _ := json.Marshal(map[string]any{
			"world_package": map[string]any{"path": "alt-pkg"},
		})
		if err := os.WriteFile(filepath.Join(dayRootA, "one-day", "instance.json"), instNested, 0o644); err != nil {
			t.Fatalf("write one-day/instance.json: %v", err)
		}
		cfgA := defaultConfig()
		cfgA.DayRoot = dayRootA
		bA := loadWorldPackageBundle(cfgA)
		if bA["ok"] != true || bA["world"].(map[string]any)["world_id"] != "alt_nested" {
			t.Fatalf("expected one-day/instance.json object path resolved, got %+v", bA)
		}

		// 3b) legacy <DayRoot>/world-package
		invalidateWorldPackageCache()
		dayRootB := t.TempDir()
		writeTestWorldPackage(t, filepath.Join(dayRootB, "world-package"), "legacy_root", "旧版小镇", "home", "旧屋")
		cfgB := defaultConfig()
		cfgB.DayRoot = dayRootB
		bB := loadWorldPackageBundle(cfgB)
		if bB["ok"] != true || bB["world"].(map[string]any)["world_id"] != "legacy_root" {
			t.Fatalf("expected legacy world-package fallback, got %+v", bB)
		}

		// 3c) <DayRoot>/one-day/world-home/world-package
		invalidateWorldPackageCache()
		dayRootC := t.TempDir()
		writeTestWorldPackage(t, filepath.Join(dayRootC, "one-day", "world-home", "world-package"), "world_home_pkg", "深层小镇", "home", "院落")
		cfgC := defaultConfig()
		cfgC.DayRoot = dayRootC
		bC := loadWorldPackageBundle(cfgC)
		if bC["ok"] != true || bC["world"].(map[string]any)["world_id"] != "world_home_pkg" {
			t.Fatalf("expected one-day/world-home/world-package fallback, got %+v", bC)
		}
	})
}

func TestV08LiveFaviconNot404(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	_, baseURL, sess, client := startAuthedTestDesktop(t, 1)

	req, err := http.NewRequest(http.MethodGet, baseURL+"/favicon.ico", nil)
	if err != nil {
		t.Fatalf("NewRequest GET /favicon.ico: %v", err)
	}
	req.AddCookie(sess)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /favicon.ico: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 200 or 204 for GET /favicon.ico (never 404), got %d", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusOK {
		if len(body) < 4 {
			t.Fatalf("expected non-empty favicon bytes, got len=%d", len(body))
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "icon") && !strings.Contains(ct, "svg") && !strings.Contains(ct, "png") {
			t.Fatalf("unexpected Content-Type for /favicon.ico: %q", ct)
		}
	}

	headReq, _ := http.NewRequest(http.MethodHead, baseURL+"/favicon.ico", nil)
	headReq.AddCookie(sess)
	headResp, err := client.Do(headReq)
	if err != nil {
		t.Fatalf("HEAD /favicon.ico: %v", err)
	}
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK && headResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 200 or 204 for HEAD /favicon.ico, got %d", headResp.StatusCode)
	}
}

func TestV08LivePairAccessGetIsStrictlyReadOnly(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d, baseURL, sess, client := startAuthedTestDesktop(t, 1)

	// 初始状态：allowTailscaleHost == false，无活跃配对令牌
	d.pairMu.Lock()
	if d.allowTailscaleHost || len(d.pairTokens) != 0 {
		d.pairMu.Unlock()
		t.Fatalf("expected initial allowTailscaleHost=false and 0 tokens")
	}
	d.pairMu.Unlock()

	// 连续多次 GET /api/v07/pair-access（模拟反复切换设置页）必须 100% 只读
	for i := 0; i < 3; i++ {
		code, raw, doc := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/pair-access", "")
		if code != http.StatusOK || doc["ok"] != true || doc["read_only"] != true {
			t.Fatalf("GET /api/v07/pair-access #%d failed: %d %s", i+1, code, raw)
		}
		if doc["tailscale_enabled"] != false {
			t.Fatalf("GET /api/v07/pair-access #%d unexpectedly reported tailscale_enabled=%v", i+1, doc["tailscale_enabled"])
		}
		if _, leaked := doc["pair_token"]; leaked {
			t.Fatalf("GET /api/v07/pair-access must never mint or return pair_token: %s", raw)
		}
	}

	d.pairMu.Lock()
	tsAfterGet := d.allowTailscaleHost
	tokCountAfterGet := len(d.pairTokens)
	d.pairMu.Unlock()
	if tsAfterGet {
		t.Fatalf("GET /api/v07/pair-access mutated allowTailscaleHost=true!")
	}
	if tokCountAfterGet != 0 {
		t.Fatalf("GET /api/v07/pair-access unexpectedly minted %d pair tokens!", tokCountAfterGet)
	}

	// 验证 .ts.net 仍被严格拦截 403 FORBIDDEN_HOST
	reqTS, _ := http.NewRequest(http.MethodGet, baseURL+"/api/version", nil)
	reqTS.Host = "nyairo-test.tail9999.ts.net"
	reqTS.AddCookie(sess)
	respTS, err := client.Do(reqTS)
	if err != nil {
		t.Fatalf("GET with ts.net host: %v", err)
	}
	_ = respTS.Body.Close()
	if respTS.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 FORBIDDEN_HOST after read-only GET pair-access, got %d", respTS.StatusCode)
	}

	// 显式 POST /api/v07/pair-access 才允许开启 Tailscale 并签发令牌
	codePost, rawPost, docPost := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/pair-access", `{"enable_tailscale":true}`)
	if codePost != http.StatusOK || docPost["ok"] != true || docPost["tailscale_enabled"] != true {
		t.Fatalf("explicit POST /api/v07/pair-access failed: %d %s", codePost, rawPost)
	}
	if tok, _ := docPost["pair_token"].(string); len(tok) != 64 {
		t.Fatalf("expected 64-char hex pair_token from POST, got %q", tok)
	}

	// 开启后再次 GET /api/v07/pair-access 只读反映最新状态，且不签发额外令牌
	codeAfter, rawAfter, docAfter := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/pair-access", "")
	if codeAfter != http.StatusOK || docAfter["tailscale_enabled"] != true || int(docAfter["active_token_count"].(float64)) != 1 || docAfter["has_active_token"] != true {
		t.Fatalf("unexpected GET /api/v07/pair-access after POST: %d %s", codeAfter, rawAfter)
	}
	if _, leaked := docAfter["pair_token"]; leaked {
		t.Fatalf("GET /api/v07/pair-access leaked pair_token after POST: %s", rawAfter)
	}
	d.pairMu.Lock()
	finalTokCount := len(d.pairTokens)
	d.pairMu.Unlock()
	if finalTokCount != 1 {
		t.Fatalf("expected token count to remain 1 after GET, got %d", finalTokCount)
	}
}

func TestV08LiveSeasonExplicitFalseNeverOverridesSolarTermWinter(t *testing.T) {
	dtNov21 := time.Date(2026, 11, 21, 11, 0, 0, 0, v05SeasonTZ)

	// 1) revision=664 + season_explicit=false (top-level & environment) must NOT override live 立冬 -> winter
	liveRoot := map[string]any{
		"revision":        664,
		"season":          nil,
		"season_explicit": false,
		"environment": map[string]any{
			"season":          "autumn",
			"season_explicit": false,
			"updated_at":      "2026-11-21T09:00:00+08:00",
			"season_ecology": map[string]any{
				"season":          "autumn",
				"sunlight_window": "06:30-18:00",
			},
		},
	}
	if isNeighborhoodSeasonPersisted(liveRoot) {
		t.Fatalf("isNeighborhoodSeasonPersisted must be false when season_explicit=false even with revision=664")
	}
	pLive := resolveStageSeasonPulse(dtNov21, liveRoot, "clear")
	if stageStr(pLive, "season") != "winter" || stageStr(pLive, "season_source") != "calendar_live" {
		t.Fatalf("expected calendar_live winter on 2026-11-21 with season_explicit=false, got season=%q source=%q",
			stageStr(pLive, "season"), stageStr(pLive, "season_source"))
	}
	if sw := stageStr(stageMap(pLive, "microclimate"), "sunlight_window"); sw != "07:45-16:30" {
		t.Fatalf("expected winter sunlight_window 07:45-16:30, got %q", sw)
	}

	// 2) season_explicit=true MUST honor user-pinned override
	pinnedSpring := map[string]any{
		"revision": 665,
		"season":   "spring",
		"environment": map[string]any{
			"season":          "spring",
			"season_explicit": true,
			"updated_at":      "2026-11-21T09:05:00+08:00",
		},
	}
	if !isNeighborhoodSeasonPersisted(pinnedSpring) {
		t.Fatalf("isNeighborhoodSeasonPersisted must be true when season_explicit=true")
	}
	pPinned := resolveStageSeasonPulse(dtNov21, pinnedSpring, "clear")
	if stageStr(pPinned, "season") != "spring" || stageStr(pPinned, "season_source") != "world_state_override" {
		t.Fatalf("expected world_state_override spring when season_explicit=true, got season=%q source=%q",
			stageStr(pPinned, "season"), stageStr(pPinned, "season_source"))
	}
}
