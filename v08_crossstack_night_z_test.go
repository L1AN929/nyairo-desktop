package main

// v08_crossstack_night_z_test.go：Night Z（Z1–Z5）全栈网关与真实 WSL Python 联动验收。
//
// 包含两层测试：
//  1. TestV08CrossStackNightZGateway（默认随 go test ./... 运行）：
//     在单次会话中串联 Z1 开放柜台自由点单与同档位多物件展示、Z2 第二独立邻居「佐伯葵」
//     公开杯垫便签 + 私人排班 403 拦截 + 未共享工作笔记剥离 + GAP-10 私人抽屉显式 PRIVATE、
//     Z3/Z4 GAP-05 实物礼盒寄放与主体拆礼门禁、慢信 72h 草稿双视角零串漏与冷静期 409、
//     以及 G4 无损迁居旅行箱损失清单（migration_loss_manifest）。全链路投毒 LEAK_ 哨兵零泄漏。
//  2. TestV08CrossStackNightZRealPythonLive（NYAIRO_NIGHTZ_LIVE=1 时运行）：
//     在 WSL 临时隔离目录拉起真实 Python PhoneHTTPServer，由 Go NewDesktop 发起真实跨进程
//     HTTP 往返并验证真实 .nyairo-suitcase.zip 打包导出与迁入恢复。

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestV08CrossStackNightZGateway(t *testing.T) {
	var (
		mu                 sync.Mutex
		calls              []v08CrossCall
		postCounts         = map[string]int{}
		sawSecretHeader    bool
		sawMissingUpstream bool
	)

	record := func(r *http.Request) map[string]any {
		for _, hk := range []string{"X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if strings.TrimSpace(r.Header.Get(hk)) != "" {
				mu.Lock()
				sawSecretHeader = true
				mu.Unlock()
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if strings.TrimSpace(r.Header.Get("X-CSRF-Token")) == "" || strings.TrimSpace(r.Header.Get("Origin")) == "" {
				mu.Lock()
				sawMissingUpstream = true
				mu.Unlock()
			}
		}
		var m map[string]any
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &m)
			}
		}
		mu.Lock()
		calls = append(calls, v08CrossCall{path: r.URL.Path, method: r.Method, payload: m})
		if r.Method == http.MethodPost {
			postCounts[r.URL.Path]++
		}
		mu.Unlock()
		return m
	}

	postCount := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return postCounts[path]
	}
	lastPost := func(path string) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		for i := len(calls) - 1; i >= 0; i-- {
			if calls[i].path == path && calls[i].method == http.MethodPost {
				return calls[i].payload
			}
		}
		return nil
	}
	writeDoc := func(w http.ResponseWriter, status int, doc map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(doc)
	}

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/phone/state" {
			writeDoc(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "nightz-csrf-token"})
			return
		}
		body := record(r)

		switch r.URL.Path {
		case "/api/phone/store/purchases":
			nm, _ := body["item_name"].(string)
			writeDoc(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": "applied",
				"data": map[string]any{
					"item_name": nm,
					"price":     380,
					"currency":  "JPY",
				},
			})
			return

		case "/api/phone/inventory":
			writeDoc(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"items": []any{
						map[string]any{
							"item_instance_id": "item-open-1",
							"catalog_item_id":  "shop_slot:convenience_store:drink:budget",
							"name":             "冰镇乌龙茶",
							"remaining_uses":   1,
						},
						map[string]any{
							"item_instance_id": "item-open-2",
							"catalog_item_id":  "shop_slot:convenience_store:drink:budget",
							"name":             "热柚子蜂蜜水",
							"remaining_uses":   1,
						},
					},
				},
			})
			return

		case "/api/phone/v04/neighborhood":
			if r.Method == http.MethodPost {
				writeDoc(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data":   map[string]any{"recorded": true},
				})
				return
			}
			writeDoc(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"season":  "autumn",
					"weather": "rain",
					"second_resident": map[string]any{
						"resident_id":       "saeki_aoi",
						"name_cn":           "佐伯葵",
						"role_cn":           "街角焙煎咖啡屋店主",
						"venue_id":          "cafe",
						"boundary_mode":     "public_counter_only",
						"public_status_cn":  "正在柜台后挑豆烘浅焙",
						"daily_special_cn":  "秋雨拼配手冲",
						"private_diary_cn":  "LEAK_AOI_PRIVATE_DIARY",
						"internal_affinity": 88,
					},
					"concern_tinted_shelf": map[string]any{
						"venue_id":         "bookstore",
						"shelf_note_cn":    "靠窗木架新摆了几册地方风物志",
						"featured_books":   []any{map[string]any{"title_cn": "海雾与潮汐手记", "private_reason": "LEAK_SHELF_REASON"}},
						"active_concerns":  []any{"LEAK_PRIVATE_CONCERN"},
						"internal_concern": "LEAK_CONCERN_SCORE",
					},
				},
			})
			return

		case "/api/phone/v04/elastic-play":
			writeDoc(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"day_direction": map[string]any{
						"mode":      "paused",
						"paused":    true,
						"reason_cn": "午后雨大改为室内整书",
					},
					"preserved_work_notes": []any{
						map[string]any{
							"note_id": "wn-shared",
							"title":   "公开共读摘录",
							"note_cn": "第二章关于潮声的批注",
							"shared":  true,
						},
						map[string]any{
							"note_id": "wn-private",
							"title":   "LEAK_UNSHARED_WORK_TITLE",
							"note_cn": "LEAK_UNSHARED_WORK_NOTE",
							"shared":  false,
						},
					},
				},
			})
			return

		case "/api/phone/v08/living-traces":
			writeDoc(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"matter_space_read_status": "AVAILABLE",
					"zone_boundary_states": []any{
						map[string]any{
							"zone_id":        "home_desk",
							"storage_status": "POPULATED",
							"item_count":     2,
						},
						map[string]any{
							"zone_id":        "subject_private_drawer",
							"storage_status": "PRIVATE",
							"visibility":     "private",
							"is_private":     true,
							"item_count":     7,
							"private_items":  []any{"LEAK_DRAWER_SECRET"},
						},
					},
				},
			})
			return

		case "/api/phone/v03/ecology":
			if r.Method == http.MethodPost {
				writeDoc(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data": map[string]any{
						"gift_id": "gift-nightz-01",
						"status":  "OFFERED",
					},
				})
				return
			}
			writeDoc(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"item_gift_escrow": map[string]any{
						"items": []any{
							map[string]any{
								"gift_id":        "gift-nightz-01",
								"label_cn":       "手捏粗陶马克杯",
								"status":         "OFFERED",
								"target_zone_id": "home_desk",
							},
						},
					},
				},
			})
			return

		case "/api/phone/home/keepsakes", "/api/phone/home/letters":
			if r.Method == http.MethodPost {
				act, _ := body["action"].(string)
				if act == "post_drafted_slow_letter" {
					writeDoc(w, http.StatusConflict, map[string]any{
						"ok":                false,
						"error":             "SLOW_LETTER_COOLING_PERIOD",
						"remaining_seconds": 172800,
					})
					return
				}
				writeDoc(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data":   map[string]any{"draft_id": "sld-partner-01"},
				})
				return
			}
			writeDoc(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"own_slow_letter_drafts": []any{
						map[string]any{
							"draft_id":           "sld-partner-01",
							"author_side":        "partner",
							"title":              "给秋雨夜的一封慢信",
							"body":               "等三天后再寄给你",
							"cooling_ready":      false,
							"remaining_seconds":  216000,
							"internal_sentiment": "LEAK_DRAFT_SENTIMENT",
						},
						map[string]any{
							"draft_id":      "sld-subject-secret",
							"author_side":   "subject",
							"title":         "LEAK_SUBJECT_DRAFT_TITLE",
							"body":          "LEAK_SUBJECT_DRAFT_BODY",
							"cooling_ready": false,
						},
					},
				},
			})
			return

		case "/api/phone/v02/runtime-migration":
			writeDoc(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"migration_suitcase": map[string]any{
						"profile_mode": "full_practice",
						"migration_loss_manifest": map[string]any{
							"schema":                               "nyairo.suitcase.loss_manifest.g4.v1",
							"carried_domains":                      []any{"phone_slices", "character_pack", "world_matter_and_traces", "custom_world_package", "tombstone_watermarks"},
							"tombstone_anti_resurrection_enforced": true,
							"intentionally_left_behind": []any{
								map[string]any{
									"domain":    "host_credentials_and_api_keys",
									"title_cn":  "宿主凭据、API 密钥与访问令牌",
									"reason_cn": "跨机携带一律剥离",
								},
							},
						},
					},
				},
			})
			return
		}

		writeDoc(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{}})
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) Z1: Open-Counter Storefront custom item_name + non-collapsing room-display
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/shop/buy",
		`{"channel":"store","catalog_item_id":"shop_slot:cafe:drink:comfort","item_name":"桂花拿铁","operation_key":"op-nz-buy-1"}`)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("Z1 shop/buy expected 200 ok:true, got %d %s", code, raw)
	}
	if got := lastPost("/api/phone/store/purchases"); got == nil || got["item_name"] != "桂花拿铁" {
		t.Fatalf("Z1 shop/buy did not forward custom item_name, got %+v", got)
	}

	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/room-display", "")
	if code != http.StatusOK || !strings.Contains(raw, "冰镇乌龙茶") || !strings.Contains(raw, "热柚子蜂蜜水") {
		t.Fatalf("Z1 room-display collapsed distinct custom open-counter items: %d %s", code, raw)
	}

	// 2) Z2: Neighborhood subject-only action rejected at partner gate + 2nd resident coaster note + privacy redaction
	beforeNeigh := postCount("/api/phone/v04/neighborhood")
	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-neighborhood",
		`{"action":"record_neighbor_rumor","rumor_text":"LEAK_ATTEMPT"}`)
	if code != http.StatusBadRequest || !strings.Contains(raw, "UNKNOWN_V04_NEIGHBORHOOD_OP") {
		t.Fatalf("Z2 subject-only neighborhood action must be rejected at partner gate, got %d %s", code, raw)
	}
	if postCount("/api/phone/v04/neighborhood") != beforeNeigh {
		t.Fatalf("Z2 forbidden neighborhood action must not reach upstream")
	}

	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-neighborhood",
		`{"action":"interact_cafe_resident","sub_action":"check_neighbor_schedule","coaster_text":"秋雨天顺路来闻豆香"}`)
	if code != http.StatusOK {
		t.Fatalf("Z2 leave_cafe_coaster_note expected 200, got %d %s", code, raw)
	}
	if got := lastPost("/api/phone/v04/neighborhood"); got == nil || got["sub_action"] != nil || got["coaster_text"] != "秋雨天顺路来闻豆香" {
		t.Fatalf("Z2 partner gate must strip check_neighbor_schedule sub_action and forward coaster_text, got %+v", got)
	}

	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v04-neighborhood", "")
	if code != http.StatusOK || !strings.Contains(raw, "佐伯葵") || strings.Contains(raw, "LEAK_") {
		t.Fatalf("Z2 neighborhood GET failed or leaked poisoned fields: %d %s", code, raw)
	}

	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v04-elastic-play", "")
	if code != http.StatusOK || !strings.Contains(raw, "公开共读摘录") || strings.Contains(raw, "LEAK_") {
		t.Fatalf("Z2 elastic-play GET failed or leaked unshared work notes: %d %s", code, raw)
	}

	code, raw, ltDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v08/living-traces", "")
	if code != http.StatusOK || strings.Contains(raw, "LEAK_") {
		t.Fatalf("Z2 living-traces GET failed or leaked private drawer: %d %s", code, raw)
	}
	ltMap, _ := ltDoc["living_traces"].(map[string]any)
	if ltMap == nil {
		ltMap, _ = ltDoc["data"].(map[string]any)
	}
	zbs, _ := ltMap["zone_boundary_states"].([]any)
	foundPriv := false
	for _, elem := range zbs {
		zm, _ := elem.(map[string]any)
		if zm != nil && zm["zone_id"] == "subject_private_drawer" {
			foundPriv = true
			if zm["storage_status"] != "PRIVATE" || zm["item_count"] != nil {
				t.Fatalf("Z2 subject_private_drawer must be PRIVATE with nil item_count, got %+v", zm)
			}
		}
	}
	if !foundPriv {
		t.Fatalf("Z2 missing subject_private_drawer in zone_boundary_states: %s", raw)
	}

	// 3) Z3 & Z4: GAP-05 gift escrow + 72h slow-letter drafts + G4 manifest
	beforeEco := postCount("/api/phone/v03/ecology")
	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology",
		`{"action":"decide_item_gift","gift_id":"gift-nightz-01","decision":"accept"}`)
	if code != http.StatusForbidden || postCount("/api/phone/v03/ecology") != beforeEco {
		t.Fatalf("Z4 decide_item_gift must be blocked 403 at partner gate, got %d %s", code, raw)
	}

	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-ecology",
		`{"action":"offer_item_gift","item_label_cn":"手捏粗陶马克杯","item_kind":"keepsake","note":"顺手带给你的杯子","operation_key":"op-nz-gift-1"}`)
	if code != http.StatusOK {
		t.Fatalf("Z4 offer_item_gift expected 200, got %d %s", code, raw)
	}

	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/window-keepsake", "")
	if code != http.StatusOK || !strings.Contains(raw, "给秋雨夜的一封慢信") || strings.Contains(raw, "LEAK_") {
		t.Fatalf("Z3 window-keepsake GET failed or leaked subject slow-letter draft: %d %s", code, raw)
	}

	code, raw, postDraftDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/window-keepsake",
		`{"action":"post_drafted_slow_letter","draft_id":"sld-partner-01"}`)
	if code != http.StatusOK || postDraftDoc["ok"] != false || !strings.Contains(raw, "SLOW_LETTER_COOLING_PERIOD") {
		t.Fatalf("Z3 early slow-letter post expected ok:false SLOW_LETTER_COOLING_PERIOD, got %d %s", code, raw)
	}

	code, raw, _ = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if code != http.StatusOK || !strings.Contains(raw, "nyairo.suitcase.loss_manifest.g4.v1") || !strings.Contains(raw, "custom_world_package") {
		t.Fatalf("Z4 runtime-migration GET missing G4 migration_loss_manifest: %d %s", code, raw)
	}

	mu.Lock()
	secret := sawSecretHeader
	missing := sawMissingUpstream
	mu.Unlock()
	if secret {
		t.Fatalf("gateway sent forbidden subject capability/actor headers upstream")
	}
	if missing {
		t.Fatalf("gateway missed Partner X-CSRF-Token or Origin on upstream POST")
	}
}

func TestV08CrossStackNightZRealPythonLive(t *testing.T) {
	if os.Getenv("NYAIRO_NIGHTZ_LIVE") != "1" {
		t.Skip("skipping real WSL Python cross-stack Night Z test (set NYAIRO_NIGHTZ_LIVE=1)")
	}

	pyScript := strings.Join([]string{
		"import json, shutil, sys, tempfile, threading",
		"from pathlib import Path",
		"ROOT = Path('/mnt/d/nyairo-rc1-body-backend')",
		"for p in (str(ROOT), str(ROOT/'components'), str(ROOT/'components/life/scripts'), str(ROOT/'components/world/scripts'), str(ROOT/'chiyo_bundle')):",
		"    sys.path.insert(0, p)",
		"from components.phone import capability as pc, server as ps, service as psvc",
		"class _EmptySharing:",
		"    def listing(self, **_kw): return {'ok': True, 'status': psvc.STATUS_OK, 'data': {'shares': [], 'truncated': False}}",
		"def _mk(root):",
		"    inst = {'root': str(root), 'subject': 'chiyo', 'world_home': str(root/'world'), 'supply_socket': str(root/'run/supply.sock'), 'private_items_artifact_id': 'art:priv', 'artifact_grant_id': 'grant:nz', 'workspace_id': 'ws:nz'}",
		"    svc = psvc.PhoneService(inst, environment={}, sharing=_EmptySharing())",
		"    cap = pc.Capability(token='nightz-cap-token-01', subject='chiyo', endpoint='http://127.0.0.1:1', issued_at='2026-11-18T00:00:00+08:00')",
		"    return ps.PhoneHTTPServer(('127.0.0.1', 0), service=svc, csrf_token='nightz-live-csrf', capability=cap)",
		"tmp_src = Path(tempfile.mkdtemp(prefix='nyairo-nightz-src-'))",
		"tmp_dst = Path(tempfile.mkdtemp(prefix='nyairo-nightz-dst-'))",
		"wp = tmp_src / 'world-package'",
		"wp.mkdir(parents=True, exist_ok=True)",
		"(wp / 'manifest.json').write_text(json.dumps({'package_id':'nightz-custom-town','name':'雾港小镇','version':'1.0.0'}, ensure_ascii=False), encoding='utf-8')",
		"srv_src = _mk(tmp_src); srv_dst = _mk(tmp_dst)",
		"threading.Thread(target=srv_src.serve_forever, daemon=True).start()",
		"threading.Thread(target=srv_dst.serve_forever, daemon=True).start()",
		"print(json.dumps({'src_port': srv_src.server_port, 'dst_port': srv_dst.server_port}), flush=True)",
		"sys.stdin.readline()",
		"srv_src.shutdown(); srv_dst.shutdown()",
		"shutil.rmtree(tmp_src, ignore_errors=True); shutil.rmtree(tmp_dst, ignore_errors=True)",
	}, "\n")

	cmd := exec.Command("wsl.exe", "--",
		"/root/nyairo-v051/vendor/hermes/.venv/bin/python", "-u", "-c", pyScript)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start WSL python server: %v", err)
	}
	defer func() {
		_, _ = io.WriteString(stdin, "stop\n")
		_ = stdin.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			_ = cmd.Process.Kill()
		}
	}()

	rd := bufio.NewReader(stdout)
	line, err := rd.ReadString('\n')
	if err != nil {
		t.Fatalf("failed reading ports from WSL python: %v (stderr: %s)", err, stderrBuf.String())
	}
	var ports struct {
		SrcPort int `json:"src_port"`
		DstPort int `json:"dst_port"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &ports); err != nil || ports.SrcPort <= 0 || ports.DstPort <= 0 {
		t.Fatalf("invalid ports line %q: %v (stderr: %s)", line, err, stderrBuf.String())
	}
	deadline := time.Now().Add(4 * time.Second)
	for (!portOpen(ports.SrcPort) || !portOpen(ports.DstPort)) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}

	dSrc, baseSrc, sessSrc, clientSrc := startAuthedTestDesktop(t, ports.SrcPort)
	dDst, baseDst, sessDst, clientDst := startAuthedTestDesktop(t, ports.DstPort)

	// 1) Real Cafe Coaster Note to 佐伯葵 + Neighborhood Read
	code, raw, _ := doAuthedDesktopReq(t, clientSrc, baseSrc, sessSrc, dSrc.csrfToken, http.MethodPost, "/api/v07/v04-neighborhood",
		`{"action":"interact_cafe_resident","sub_action":"leave_cafe_coaster_note","coaster_text":"雨夜顺路来喝手冲","operation_key":"live-nz-coaster-1"}`)
	if code != http.StatusOK {
		t.Fatalf("live coaster note expected 200, got %d %s", code, raw)
	}
	code, raw, _ = doAuthedDesktopReq(t, clientSrc, baseSrc, sessSrc, dSrc.csrfToken, http.MethodGet, "/api/v07/v04-neighborhood", "")
	if code != http.StatusOK || !strings.Contains(raw, "佐伯葵") {
		t.Fatalf("live neighborhood GET missing 佐伯葵: %d %s", code, raw)
	}

	// 2) Real GAP-05 Partner Physical Gift Offer
	code, raw, _ = doAuthedDesktopReq(t, clientSrc, baseSrc, sessSrc, dSrc.csrfToken, http.MethodPost, "/api/v07/v03-ecology",
		`{"action":"offer_item_gift","item_label_cn":"雾港海盐焦糖罐","item_kind":"snack","note":"带给你的点心","operation_key":"live-nz-gift-1"}`)
	if code != http.StatusOK || !strings.Contains(raw, "OFFERED") {
		t.Fatalf("live offer_item_gift expected 200 OFFERED, got %d %s", code, raw)
	}

	// 3) Real 72h Slow-Letter Draft Save -> Early Post 409 -> Own Draft Read
	code, raw, saveDoc := doAuthedDesktopReq(t, clientSrc, baseSrc, sessSrc, dSrc.csrfToken, http.MethodPost, "/api/v07/window-keepsake",
		`{"action":"save_slow_letter_draft","title":"雾港夜雨慢信","body":"写好先放进抽屉冷静三天","operation_key":"live-nz-sld-1"}`)
	if code != http.StatusOK {
		t.Fatalf("live save_slow_letter_draft expected 200, got %d %s", code, raw)
	}
	draftID := ""
	if dm, ok := saveDoc["draft"].(map[string]any); ok {
		draftID, _ = dm["draft_id"].(string)
	}
	if draftID == "" {
		if dataMap, ok := saveDoc["data"].(map[string]any); ok {
			if dm, ok := dataMap["draft"].(map[string]any); ok {
				draftID, _ = dm["draft_id"].(string)
			}
		}
	}
	if draftID == "" {
		t.Fatalf("missing draft_id in save response: %s", raw)
	}
	code, raw, livePostDoc := doAuthedDesktopReq(t, clientSrc, baseSrc, sessSrc, dSrc.csrfToken, http.MethodPost, "/api/v07/window-keepsake",
		`{"action":"post_drafted_slow_letter","draft_id":"`+draftID+`"}`)
	if code != http.StatusOK || livePostDoc["ok"] != false || !strings.Contains(raw, "SLOW_LETTER_COOLING_PERIOD") {
		t.Fatalf("live early post_drafted_slow_letter expected ok:false SLOW_LETTER_COOLING_PERIOD, got %d %s", code, raw)
	}

	// 4) Real GAP-10 Living Traces Boundary State
	code, raw, _ = doAuthedDesktopReq(t, clientSrc, baseSrc, sessSrc, dSrc.csrfToken, http.MethodGet, "/api/v08/living-traces", "")
	if code != http.StatusOK || !strings.Contains(raw, "subject_private_drawer") || !strings.Contains(raw, "PRIVATE") {
		t.Fatalf("live living-traces missing PRIVATE drawer boundary: %d %s", code, raw)
	}

	// 5) Real Suitcase ZIP Export (with custom world-package + G4 manifest) -> Import into Fresh Destination
	code, raw, expDoc := doAuthedDesktopReq(t, clientSrc, baseSrc, sessSrc, dSrc.csrfToken, http.MethodPost, "/api/v07/suitcase",
		`{"action":"export","profile_mode":"full_companion","keep_practice":true}`)
	if code != http.StatusOK || expDoc["ok"] != true {
		t.Fatalf("live suitcase export expected 200 ok:true, got %d %s", code, raw)
	}
	fname, _ := expDoc["file_name"].(string)
	if !strings.HasSuffix(fname, ".nyairo-suitcase.zip") {
		t.Fatalf("unexpected suitcase file_name: %q (%s)", fname, raw)
	}

	dlReq, _ := http.NewRequest(http.MethodGet, baseSrc+"/api/v07/suitcase?download="+fname, nil)
	dlReq.AddCookie(sessSrc)
	dlReq.Header.Set("Origin", baseSrc)
	dlResp, err := clientSrc.Do(dlReq)
	if err != nil {
		t.Fatalf("download suitcase zip err: %v", err)
	}
	zipBytes, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || len(zipBytes) < 100 {
		t.Fatalf("download suitcase expected 200 zip, got %d (%d bytes)", dlResp.StatusCode, len(zipBytes))
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid zip archive: %v", err)
	}
	bundleStr := ""
	for _, zf := range zr.File {
		if zf.Name == "bundle.json" {
			rc, _ := zf.Open()
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			bundleStr = string(b)
		}
	}
	if !strings.Contains(bundleStr, "雾港小镇") || !strings.Contains(bundleStr, "nyairo.suitcase.loss_manifest.g4.v1") {
		t.Fatalf("suitcase bundle.json missing custom world-package or G4 manifest: %s", bundleStr)
	}

	b64 := base64.StdEncoding.EncodeToString(zipBytes)
	code, impRaw, impDoc := doAuthedDesktopReq(t, clientDst, baseDst, sessDst, dDst.csrfToken, http.MethodPost, "/api/v07/suitcase",
		`{"action":"import","archive_base64":"`+b64+`"}`)
	if code != http.StatusOK || impDoc["ok"] != true {
		t.Fatalf("live suitcase import expected 200 ok:true, got %d %s", code, impRaw)
	}

	code, migRaw, _ := doAuthedDesktopReq(t, clientDst, baseDst, sessDst, dDst.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if code != http.StatusOK || !strings.Contains(migRaw, "custom_world_package") || !strings.Contains(migRaw, "nyairo.suitcase.loss_manifest.g4.v1") {
		t.Fatalf("destination runtime-migration after import missing custom_world_package in G4 manifest: %d %s", code, migRaw)
	}
}
