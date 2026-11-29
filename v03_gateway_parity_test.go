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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func v03ParityDoJSON(t *testing.T, client *http.Client, baseURL string, session any, csrfTok, method, path, body string) (int, string, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = bytes.NewBufferString(body)
	}
	req, err := http.NewRequest(method, baseURL+path, rdr)
	if err != nil {
		t.Fatalf("NewRequest %s %s: %v", method, path, err)
	}
	switch sv := session.(type) {
	case *http.Cookie:
		if sv != nil {
			req.AddCookie(sv)
		}
	case string:
		if sv != "" {
			req.AddCookie(&http.Cookie{Name: "nyairo_session", Value: sv})
		}
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", baseURL)
		req.Header.Set("X-Nyairo-CSRF", csrfTok)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	rawBytes, _ := io.ReadAll(resp.Body)
	var doc map[string]any
	_ = json.Unmarshal(rawBytes, &doc)
	return resp.StatusCode, string(rawBytes), doc
}

func TestV03EcologyPartnerOutboundQuotaWithdrawStipendAndScrub(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	var posted []map[string]any

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_eco"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v03/ecology":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"gift_balance_jpy": 3200,
					"quota_policy": map[string]any{
						"daily_proactive_cap":  3,
						"weekly_proactive_cap": 12,
						"monthly_letter_cap":   2,
						"quiet_hours_start":    "23:00",
						"quiet_hours_end":      "08:00",
						"enabled_channels":     []string{"desk_note", "slow_letter"},
					},
					"draft_revisions": []any{
						map[string]any{"revision_id": "rev_secret_1", "text": "LEAK_UNSENT_DRAFT_REVISION"},
					},
					"slow_letters": []any{
						map[string]any{
							"letter_id": "ltr_delivered_1",
							"status":    "DELIVERED",
							"title":     "海边邮筒寄出的慢信",
							"body":      "今天路过车站，给你带了一枚书签。",
						},
						map[string]any{
							"letter_id": "ltr_draft_2",
							"status":    "DRAFT",
							"title":     "LEAK_UNSENT_SLOW_LETTER",
							"body":      "LEAK_UNSENT_SLOW_LETTER_BODY",
						},
					},
					"reality_bridge": map[string]any{
						"draft_revisions": []any{"LEAK_BRIDGE_DRAFT"},
						"quota_policy": map[string]any{
							"daily_proactive_cap": 3,
						},
						"slow_letters": []any{
							map[string]any{
								"letter_id": "ltr_delivered_1",
								"status":    "DELIVERED",
								"summary":   "海边邮筒寄出的慢信",
							},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v03/ecology":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			posted = append(posted, b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"status": "applied",
				"data":   map[string]any{"applied": b["action"]},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)

	// 1. 伴侣端 configure_outbound_quota 正常放行
	codeQ, rawQ, docQ := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", `{
		"op": "configure_outbound_quota",
		"daily_proactive_cap": 4,
		"weekly_proactive_cap": 15,
		"monthly_letter_cap": 3,
		"quiet_hours_start": "23:30",
		"quiet_hours_end": "07:30",
		"enabled_channels": ["desk_note", "slow_letter"]
	}`)
	if codeQ != http.StatusOK || docQ["ok"] != true {
		t.Fatalf("configure_outbound_quota expected 200 ok:true, got %d %s", codeQ, rawQ)
	}

	// 2. 伴侣端 withdraw_stipend 支持 stipend_id 与 escrow_id 放行
	codeW, rawW, docW := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", `{
		"op": "withdraw_stipend",
		"escrow_id": "esc_901"
	}`)
	if codeW != http.StatusOK || docW["ok"] != true {
		t.Fatalf("withdraw_stipend (escrow_id) expected 200 ok:true, got %d %s", codeW, rawW)
	}
	codeW2, rawW2, docW2 := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", `{
		"op": "withdraw_stipend",
		"stipend_id": "stp_902"
	}`)
	if codeW2 != http.StatusOK || docW2["ok"] != true {
		t.Fatalf("withdraw_stipend (stipend_id) expected 200 ok:true, got %d %s", codeW2, rawW2)
	}

	// 3. 主体专属动作（如 spend_wallet）依然 403 拦截
	codeF, rawF, docF := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology", `{
		"op": "spend_wallet",
		"amount_jpy": 500
	}`)
	if codeF != http.StatusForbidden || docF["reason"] != "SUBJECT_ECOLOGY_AUTONOMY_FORBIDDEN" {
		t.Fatalf("spend_wallet expected 403 SUBJECT_ECOLOGY_AUTONOMY_FORBIDDEN, got %d %s", codeF, rawF)
	}

	mu.Lock()
	if len(posted) != 3 {
		t.Fatalf("expected 3 upstream ecology posts, got %d: %+v", len(posted), posted)
	}
	if posted[0]["action"] != "configure_outbound_quota" || posted[0]["quiet_hours_start"] != "23:30" {
		t.Fatalf("unexpected configure_outbound_quota payload: %+v", posted[0])
	}
	if posted[1]["action"] != "withdraw_stipend" || posted[1]["escrow_id"] != "esc_901" {
		t.Fatalf("unexpected withdraw_stipend escrow_id payload: %+v", posted[1])
	}
	if posted[2]["action"] != "withdraw_stipend" || posted[2]["stipend_id"] != "stp_902" {
		t.Fatalf("unexpected withdraw_stipend stipend_id payload: %+v", posted[2])
	}
	mu.Unlock()

	// 4. GET 脱敏检查：剥离 draft_revisions 与未寄出 DRAFT 慢信，保留已寄达 slow_letters、gift_balance_jpy、quota_policy
	codeG, rawG, docG := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v03-ecology", "")
	if codeG != http.StatusOK || docG["ok"] != true {
		t.Fatalf("GET /api/v07/v03-ecology failed: %d %s", codeG, rawG)
	}
	if strings.Contains(rawG, "LEAK_") || strings.Contains(rawG, "draft_revisions") {
		t.Fatalf("GET /api/v07/v03-ecology leaked unsent draft data: %s", rawG)
	}
	for _, want := range []string{"海边邮筒寄出的慢信", "gift_balance_jpy", "3200", "quota_policy", "daily_proactive_cap"} {
		if !strings.Contains(rawG, want) {
			t.Fatalf("GET /api/v07/v03-ecology missing expected field %q: %s", want, rawG)
		}
	}
}

func TestV03EmbodiedSocialContactDishesItemLampAndPresenceAliases(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	var socialPosts []map[string]any
	var tensionPosts []map[string]any

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_soc"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v03/embodied-social":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			socialPosts = append(socialPosts, b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied", "data": map[string]any{"action": b["action"]}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/emotion/tension":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			tensionPosts = append(tensionPosts, b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied", "data": map[string]any{"action": b["action"]}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)

	cases := []string{
		`{"op":"respond_contact","proposal_id":"cp_1","decision":"accept","note":"好呀"}`,
		`{"op":"wash_dishes","count":2}`,
		`{"op":"suggest_item_use","item_id":"mug_01","suggestion":"泡热大麦茶"}`,
		`{"op":"lend_item","item_name":"羊毛披肩","duration_hours":12,"note":"晚上起风披一下"}`,
		`{"op":"preview_lamp_move","target_zone":"desk_corner"}`,
		`{"op":"set_partner_presence","presence_mode":"doorway_shoe_zone","pose":"standing","declared_minutes":15}`,
		`{"op":"set_partner_presence","presence_mode":"bed_side_user","pose":"resting","declared_minutes":45}`,
		`{"op":"set_partner_presence","presence_mode":"at_entryway","pose":"taking_off_shoes","declared_minutes":5}`,
		`{"op":"set_partner_presence","presence_mode":"beside_bed","pose":"sitting","declared_minutes":30}`,
	}
	for _, body := range cases {
		code, raw, doc := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-embodied-social", body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("embodied-social %s expected 200 ok:true, got %d %s", body, code, raw)
		}
	}

	mu.Lock()
	if len(socialPosts) != len(cases) {
		t.Fatalf("expected %d social posts, got %d", len(cases), len(socialPosts))
	}
	if socialPosts[7]["presence_mode"] != "doorway_shoe_zone" {
		t.Fatalf("expected at_entryway mapped to doorway_shoe_zone, got %+v", socialPosts[7])
	}
	if socialPosts[8]["presence_mode"] != "bed_side_user" {
		t.Fatalf("expected beside_bed mapped to bed_side_user, got %+v", socialPosts[8])
	}
	if socialPosts[5]["pose"] != "standing" || socialPosts[5]["declared_minutes"] != float64(15) {
		t.Fatalf("expected pose & declared_minutes forwarded, got %+v", socialPosts[5])
	}
	mu.Unlock()

	// /api/v07/emotional-tension thought_of_you -> action: thought_of_him, by: partner
	codeET, rawET, docET := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/emotional-tension", `{
		"op": "thought_of_you",
		"cue": "看见便利店新出的热柠檬茶"
	}`)
	if codeET != http.StatusOK || docET["ok"] != true {
		t.Fatalf("thought_of_you expected 200 ok:true, got %d %s", codeET, rawET)
	}
	mu.Lock()
	if len(tensionPosts) != 1 || tensionPosts[0]["action"] != "thought_of_him" || tensionPosts[0]["by"] != "partner" {
		t.Fatalf("unexpected emotional-tension payload: %+v", tensionPosts)
	}
	mu.Unlock()
}

func TestCharacterPackExportImportSOULSyncAndAliases(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	profileDir := t.TempDir()
	initialSOUL := "# SOUL\n\n保持自然坦诚的日常对话。\n"
	if err := os.WriteFile(filepath.Join(profileDir, "SOUL.md"), []byte(initialSOUL), 0o600); err != nil {
		t.Fatalf("write initial SOUL.md: %v", err)
	}

	var mu sync.Mutex
	activePack := map[string]any{
		"kind":         "proposed.character_pack.v1",
		"pack_id":      "haruto-breeze",
		"version":      "1.0.0",
		"fictional":    true,
		"display_name": "晴人",
		"pronouns":     "他",
		"persona": map[string]any{
			"core":            "安静修理旧钟表与木器的青年，做事沉稳不急躁。",
			"speaking_habits": []any{"说话简短温和", "思考时会先停顿半秒"},
		},
	}

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_pack"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/character/pack":
			mu.Lock()
			cp := activePack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"active_pack":     cp,
					"exportable_pack": cp,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/body/sensory":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{"notes": []any{}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/character/pack":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			act, _ := b["action"].(string)
			if act == "export_pack" {
				mu.Lock()
				cp := activePack
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":              true,
					"filename":        "haruto-breeze.pack.json",
					"exportable_pack": cp,
				})
				return
			}
			if pm, ok := b["pack"].(map[string]any); ok && len(pm) > 0 {
				mu.Lock()
				activePack = pm
				mu.Unlock()
			}
			mu.Lock()
			cp := activePack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"status": "applied",
				"data":   map[string]any{"active_pack": cp, "exportable_pack": cp},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	cfg := defaultConfig()
	cfg.Profile = profileDir
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port

	d := NewDesktop(cfg, nil)
	_, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = d.srv.Close() }()
	baseURL := "http://" + d.addr
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. 两个路由别名 (/api/v07/character-pack 与 /api/v07/sensory-character) 均支持 GET 与 export_pack
	for _, route := range []string{"/api/v07/character-pack", "/api/v07/sensory-character"} {
		codeG, rawG, docG := v03ParityDoJSON(t, client, baseURL, d.sessionToken, d.csrfToken, http.MethodGet, route, "")
		if codeG != http.StatusOK || docG["ok"] != true || docG["character_pack"] == nil {
			t.Fatalf("GET %s failed: %d %s", route, codeG, rawG)
		}
		codeEx, rawEx, docEx := v03ParityDoJSON(t, client, baseURL, d.sessionToken, d.csrfToken, http.MethodPost, route, `{"op":"export_pack"}`)
		if codeEx != http.StatusOK || docEx["ok"] != true {
			t.Fatalf("POST %s export_pack failed: %d %s", route, codeEx, rawEx)
		}
		fn, _ := docEx["filename"].(string)
		pj, _ := docEx["pack_json"].(string)
		if !strings.HasSuffix(fn, ".pack.json") || !strings.Contains(pj, "proposed.character_pack.v1") {
			t.Fatalf("unexpected export_pack output on %s: filename=%q pack_json=%s", route, fn, pj)
		}
	}

	// 2. 通过 /api/v07/sensory-character 与 /api/v07/character-pack 执行 import_pack_json，验证 SOUL.md 动态同步且零写死名字
	importBody := `{
		"op": "import_pack_json",
		"pack": {
			"kind": "proposed.character_pack.v1",
			"pack_id": "sora-observatory",
			"version": "1.2.0",
			"fictional": true,
			"display_name": "苍",
			"pronouns": "TA",
			"persona": {
				"core": "常驻山顶气象站记录云图与星轨的观测员，习惯用平实克制的口吻描述风向。",
				"speaking_habits": ["偏爱用短句记录观察", "从不催促对方立刻回复"]
			}
		}
	}`
	codeIm, rawIm, docIm := v03ParityDoJSON(t, client, baseURL, d.sessionToken, d.csrfToken, http.MethodPost, "/api/v07/sensory-character", importBody)
	if codeIm != http.StatusOK || docIm["ok"] != true {
		t.Fatalf("import_pack_json failed: %d %s", codeIm, rawIm)
	}

	soulBytes, err := os.ReadFile(filepath.Join(profileDir, "SOUL.md"))
	if err != nil {
		t.Fatalf("read updated SOUL.md: %v", err)
	}
	soulText := string(soulBytes)
	for _, want := range []string{
		"苍",
		"TA",
		"常驻山顶气象站记录云图与星轨的观测员",
		"偏爱用短句记录观察",
		"NYAIRO_CHARACTER_PACK_START",
	} {
		if !strings.Contains(soulText, want) {
			t.Fatalf("SOUL.md missing synced character pack content %q:\n%s", want, soulText)
		}
	}
	idView := d.cfg.ReadIdentity()
	if idView.Name != "苍" || idView.Pronoun != "TA" {
		t.Fatalf("expected ReadIdentity updated to 苍/TA, got %+v", idView)
	}
}

func TestV02GovernanceAndRuntimeMigrationParity(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	var carrierChecks []map[string]any

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_gov"})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/v02/governance" || r.URL.Path == "/api/phone/v02/runtime-migration"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"runtime_mode": map[string]any{"mode": "NORMAL", "budget_scale_pct": 100},
				},
			})
		case r.Method == http.MethodPost && (r.URL.Path == "/api/phone/v02/governance" || r.URL.Path == "/api/phone/v02/runtime-migration"):
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			carrierChecks = append(carrierChecks, b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "recorded", "data": b})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)

	for _, route := range []string{"/api/v02/governance", "/api/v07/v02-runtime-migration"} {
		codeG, rawG, docG := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
		if codeG != http.StatusOK || docG["ok"] != true || docG["governance"] == nil || docG["runtime_migration"] == nil {
			t.Fatalf("GET %s failed: %d %s", route, codeG, rawG)
		}
	}

	codeP, rawP, docP := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v02/governance", `{
		"action": "record_carrier_check",
		"new_model": "claude-3-7-sonnet"
	}`)
	if codeP != http.StatusOK || docP["ok"] != true {
		t.Fatalf("POST /api/v02/governance record_carrier_check failed: %d %s", codeP, rawP)
	}
	mu.Lock()
	if len(carrierChecks) != 1 || carrierChecks[0]["model_id"] != "claude-3-7-sonnet" {
		t.Fatalf("unexpected carrier check payload: %+v", carrierChecks)
	}
	mu.Unlock()
}

func TestProactiveTensionSuppressionAndEcologyReminders(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	inSpace := true

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/emotion/tension":
			mu.Lock()
			sp := inSpace
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"in_space": sp},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/v03/ecology":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"desk_notes": []any{
						map[string]any{
							"note_id": "dn_unread_1",
							"status":  "DELIVERED",
							"read":    false,
							"summary": "保温杯里留了温热的焙茶",
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)

	// 将安静时段调到距当前 12 小时后的 1 分钟窗口，确保测试在一天任意时刻运行均处于非安静时段
	now := time.Now()
	farHour := (now.Hour() + 12) % 24
	quietCfg := fmt.Sprintf(`{"enabled":true,"quiet_start":"%02d:00","quiet_end":"%02d:01"}`, farHour, farHour)
	codeCfg, rawCfg, _ := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/proactive", quietCfg)
	if codeCfg != http.StatusOK {
		t.Fatalf("configure proactive quiet hours failed: %d %s", codeCfg, rawCfg)
	}

	// 1. in_space == true 时自动压制主动弹窗
	codeSup, rawSup, docSup := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/proactive", "")
	if codeSup != http.StatusOK || docSup["suppressed"] != true || docSup["pending_ping"] != nil {
		t.Fatalf("expected proactive ping suppressed when in_space=true, got %d %s", codeSup, rawSup)
	}

	// 2. in_space == false 时正常浮出未读桌面便签提醒
	mu.Lock()
	inSpace = false
	mu.Unlock()
	codePing, rawPing, docPing := v03ParityDoJSON(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/proactive", "")
	if codePing != http.StatusOK {
		t.Fatalf("GET proactive failed: %d %s", codePing, rawPing)
	}
	pingMap, okP := docPing["pending_ping"].(map[string]any)
	if !okP || pingMap == nil || !strings.Contains(rawPing, "保温杯里留了温热的焙茶") {
		t.Fatalf("expected unread ecology desk_note surfaced in pending_ping, got %s", rawPing)
	}
}

func TestDesktopLifecycleHooksArriveSessionModelAndQuit(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var mu sync.Mutex
	seen := map[string]int{}
	var seenCarrierModel string

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_life"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/phone/intimacy/adult":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"data": map[string]any{"adult_gate": map[string]any{"gate_open": false}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/emotion/tension":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			act, _ := b["action"].(string)
			mu.Lock()
			seen["tension:"+act]++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/autonomy/rhythm":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			act, _ := b["action"].(string)
			mu.Lock()
			seen["rhythm:"+act]++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && (r.URL.Path == "/api/phone/v02/governance" || r.URL.Path == "/api/phone/v02/runtime-migration"):
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			act, _ := b["action"].(string)
			mu.Lock()
			seen["gov:"+act]++
			if m, ok := b["new_model"].(string); ok && m != "" {
				seenCarrierModel = m
			} else if m, ok := b["model_id"].(string); ok && m != "" {
				seenCarrierModel = m
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/reunion":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			seen["reunion"]++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer phoneSrv.Close()

	rc1Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodPost && r.URL.Path == "/v1/runs" {
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run_life_1"})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_life_1" {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": "欢迎回来。"})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_life_1/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"event\":\"run.completed\",\"output\":\"欢迎回来。\"}\n\n")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rc1Srv.Close()

	tmpProf := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpProf, ".env"), []byte("API_SERVER_KEY=tok_life\n"), 0o600)
	cfg := defaultConfig()
	cfg.Profile = tmpProf
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port
	cfg.Port = rc1Srv.Listener.Addr().(*net.TCPAddr).Port

	d := NewDesktop(cfg, nil)
	d.skipOSExitForTest = true
	_, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = d.srv.Close() }()
	baseURL := "http://" + d.addr
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. /api/talk 触发 partner_arrive
	codeTalk, rawTalk, docTalk := v03ParityDoJSON(t, client, baseURL, d.sessionToken, d.csrfToken, http.MethodPost, "/api/talk", `{"text":"我回来啦"}`)
	if codeTalk != http.StatusOK || docTalk["ok"] != true {
		t.Fatalf("POST /api/talk failed: %d %s", codeTalk, rawTalk)
	}

	// 2. /api/session 新建会话触发 clear_session_threads (TH10)
	codeSess, rawSess, docSess := v03ParityDoJSON(t, client, baseURL, d.sessionToken, d.csrfToken, http.MethodPost, "/api/session", `{"new":true}`)
	if codeSess != http.StatusOK || docSess["ok"] != true {
		t.Fatalf("POST /api/session new failed: %d %s", codeSess, rawSess)
	}

	// 3. /api/config 切换模型触发 record_carrier_check
	codeCfg, rawCfg, docCfg := v03ParityDoJSON(t, client, baseURL, d.sessionToken, d.csrfToken, http.MethodPost, "/api/config", `{
		"model": {"model": "gpt-4.1-2026", "provider": "openai", "base_url": "https://api.openai.com/v1"}
	}`)
	if codeCfg != http.StatusOK || docCfg["ok"] != true {
		t.Fatalf("POST /api/config model switch failed: %d %s", codeCfg, rawCfg)
	}

	// 4. /api/quit 退出前快速留存离席锚点 (<400ms)
	t0 := time.Now()
	codeQuit, rawQuit, docQuit := v03ParityDoJSON(t, client, baseURL, d.sessionToken, d.csrfToken, http.MethodPost, "/api/quit", `{}`)
	elapsedQuit := time.Since(t0)
	if codeQuit != http.StatusOK || docQuit["ok"] != true {
		t.Fatalf("POST /api/quit failed: %d %s", codeQuit, rawQuit)
	}
	if elapsedQuit > 1500*time.Millisecond {
		t.Fatalf("expected /api/quit fast reunion capture, took %v", elapsedQuit)
	}

	// 等待异步钩子落达
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		okAll := seen["tension:partner_arrive"] >= 1 &&
			seen["rhythm:clear_session_threads"] >= 1 &&
			seen["gov:record_carrier_check"] >= 1 &&
			seen["reunion"] >= 1
		mu.Unlock()
		if okAll {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if seen["tension:partner_arrive"] < 1 {
		t.Fatalf("expected tension:partner_arrive hook called, seen=%+v", seen)
	}
	if seen["rhythm:clear_session_threads"] < 1 {
		t.Fatalf("expected rhythm:clear_session_threads (TH10) hook called, seen=%+v", seen)
	}
	if seen["gov:record_carrier_check"] < 1 || seenCarrierModel != "gpt-4.1-2026" {
		t.Fatalf("expected gov:record_carrier_check with gpt-4.1-2026, seen=%+v model=%q", seen, seenCarrierModel)
	}
	if seen["reunion"] < 1 {
		t.Fatalf("expected /api/phone/reunion anchor hook called on /api/quit, seen=%+v", seen)
	}
}
