package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV08WaveZ3ProceduralWorldGenValidationAndScript(t *testing.T) {
	if !strings.Contains(v07WorldGenRunScript, `template_id = str(_IN.get("template") or "procedural").strip()`) {
		t.Fatalf("v07WorldGenRunScript must default empty template to procedural")
	}
	if !strings.Contains(v07WorldGenRunScript, `if template_id != "procedural":`) {
		t.Fatalf("v07WorldGenRunScript must bypass templates/*.json check for procedural theme")
	}
	if !strings.Contains(v07WorldGenRunScript, "generator.generate_world(seed=seed_val, theme=template_id, world_name=town_name or None)") {
		t.Fatalf("v07WorldGenRunScript must preserve generator.generate_world call")
	}

	cfg := defaultConfig()
	cfg.Distro = ""
	d := &Desktop{cfg: cfg}
	mux := http.NewServeMux()
	d.registerV07Routes(mux)

	for _, ep := range []string{"/api/v07/worldgen", "/api/v07/world/generate"} {
		// 1) 非法风貌仍被拦截
		recBad := httptest.NewRecorder()
		mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodPost, ep, strings.NewReader(`{"theme":"mars_colony","slug":"valid_slug"}`)))
		if !strings.Contains(recBad.Body.String(), "请选择有效的小镇风格模板") {
			t.Fatalf("%s expected invalid theme rejection, got %d %s", ep, recBad.Code, recBad.Body.String())
		}

		// 2) theme="procedural" 与空 theme 默认值均顺利通过风貌白名单（直达下一级 slug 校验，绝不报风貌错误）
		for _, body := range []string{
			`{"theme":"procedural","slug":"!"}`,
			`{"preset":"procedural","slug":"!"}`,
			`{"slug":"!"}`,
		} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, ep, strings.NewReader(body)))
			if strings.Contains(rec.Body.String(), "请选择有效的小镇风格模板") {
				t.Fatalf("%s rejected procedural/default theme for %s: %s", ep, body, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "小镇英文代号仅支持") {
				t.Fatalf("%s expected procedural theme to pass theme check and hit slug guard, got: %s", ep, rec.Body.String())
			}
		}
	}
}

func TestV08WaveZ3SuitcaseMultiMBWorldSlicesAndWorldPackageRoundtrip(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// 构造超过 3MB 的 world_slices + world_package + migration_loss_manifest JSON 载荷，
	// 验证超过旧 2MB 上限的搬家包在导出 -> ZIP 落盘 -> 下载 -> Base64 导入恢复全链路零截断、零丢键。
	largeBlob := strings.Repeat("海风与街巷生活切片记录_", 90000) // ~3.2 MB UTF-8
	var (
		mu             sync.Mutex
		importedBundle map[string]any
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-z3-suit"}`))
			return
		}
		if r.URL.Path == "/api/phone/v02/runtime-migration" && r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var req map[string]any
			_ = json.Unmarshal(raw, &req)
			switch req["action"] {
			case "export_suitcase":
				resp := map[string]any{
					"ok": true,
					"suitcase_bundle": map[string]any{
						"schema":        "nyairo.suitcase.bundle.v1",
						"bundle_sha256": "sha256_exact_preserve_test_001",
						"profile_mode":  "full_practice",
						"character_pack": map[string]any{
							"display_name": "雾岛凛",
							"pronoun":      "TA",
						},
						"world_slices": map[string]any{
							"matter_space_snapshot": largeBlob,
							"slice_version":         "v0.8",
						},
						"world_package": map[string]any{
							"world_id": "procedural_8801",
							"theme":    "procedural",
							"topology": map[string]any{
								"locations": []any{
									map[string]any{"location_id": "home", "name": "坡道住居", "kind": "residence"},
									map[string]any{"location_id": "cafe", "name": "街角焙煎屋", "kind": "cafe"},
								},
							},
						},
						"migration_loss_manifest": map[string]any{
							"carried_domains":              []any{"identity", "shared_memories", "world_objects"},
							"uncarried_host_only_domains":  []any{"api_keys", "runtime_locks", "private_grants"},
							"capability_recheck_required": []any{"vision_preview", "model_carrier"},
						},
					},
					"summary": map[string]any{
						"profile_mode": "full_practice",
					},
				}
				enc, _ := json.Marshal(resp)
				_, _ = w.Write(enc)
				return
			case "import_suitcase":
				b, _ := req["bundle"].(map[string]any)
				mu.Lock()
				importedBundle = b
				mu.Unlock()
				_, _ = w.Write([]byte(`{"ok":true,"import_receipt":{"status":"restored"}}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	d.cfg.Distro = ""

	// 1) 导出 >3MB 搬家包
	codeExp, rawExp, docExp := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, "/api/v07/suitcase",
		`{"action":"export","profile_mode":"full_practice","keep_practice":true}`,
	)
	if codeExp != http.StatusOK || docExp["ok"] != true {
		t.Fatalf("export multi-MB suitcase failed: %d %s", codeExp, rawExp)
	}
	fname, _ := docExp["file_name"].(string)
	if !strings.HasSuffix(fname, ".nyairo-suitcase.zip") {
		t.Fatalf("unexpected suitcase file_name: %q", fname)
	}

	// 2) 下载 ZIP 并核对内部 bundle.json 未降级为 local_fallback
	dlReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v07/suitcase?download="+fname, nil)
	dlReq.AddCookie(sess)
	dlResp, err := client.Do(dlReq)
	if err != nil {
		t.Fatalf("download suitcase: %v", err)
	}
	zipBytes, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || len(zipBytes) == 0 {
		t.Fatalf("expected 200 non-empty zip download, got %d (%d bytes)", dlResp.StatusCode, len(zipBytes))
	}

	// 3) 通过 Base64 重新导入该多 MB ZIP，核对上游收到完整 world_slices + world_package + migration_loss_manifest
	b64Zip := base64.StdEncoding.EncodeToString(zipBytes)
	impBody, _ := json.Marshal(map[string]any{
		"action":         "import",
		"archive_base64": b64Zip,
	})
	codeImp, rawImp, docImp := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, "/api/v07/suitcase",
		string(impBody),
	)
	if codeImp != http.StatusOK || docImp["ok"] != true {
		t.Fatalf("import multi-MB suitcase failed: %d %s", codeImp, rawImp)
	}

	mu.Lock()
	gotBundle := importedBundle
	mu.Unlock()
	if gotBundle == nil {
		t.Fatalf("upstream import_suitcase did not receive bundle")
	}
	if gotBundle["local_fallback"] == true {
		t.Fatalf("export silently truncated >2MB response and fell back to local_fallback!")
	}
	if gotBundle["bundle_sha256"] != "sha256_exact_preserve_test_001" {
		t.Fatalf("bundle_sha256 mismatch: %#v", gotBundle["bundle_sha256"])
	}
	ws, okWS := gotBundle["world_slices"].(map[string]any)
	if !okWS || ws["matter_space_snapshot"] != largeBlob {
		t.Fatalf("world_slices multi-MB snapshot not preserved intact")
	}
	wp, okWP := gotBundle["world_package"].(map[string]any)
	if !okWP || wp["world_id"] != "procedural_8801" || wp["theme"] != "procedural" {
		t.Fatalf("world_package not preserved: %#v", gotBundle["world_package"])
	}
	mlm, okMLM := gotBundle["migration_loss_manifest"].(map[string]any)
	if !okMLM || mlm == nil {
		t.Fatalf("migration_loss_manifest not preserved: %#v", gotBundle["migration_loss_manifest"])
	}

	// 4) 路径穿越 ZIP 条目依旧被严格拒绝
	var evilBuf bytes.Buffer
	zw := zip.NewWriter(&evilBuf)
	zf, _ := zw.Create("../evil.json")
	_, _ = zf.Write([]byte(`{}`))
	_ = zw.Close()
	if _, _, _, err := extractSuitcaseArchiveBytes(evilBuf.Bytes()); err == nil {
		t.Fatalf("expected path traversal zip entry to be rejected")
	}
}

func TestV08WaveZ3V03EcologyPartnerItemGiftEscrowAndAutonomyGuard(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-z3-eco"}`))
			return
		}
		if r.URL.Path == "/api/phone/v03/ecology" && r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedCall{payload: m})
			mu.Unlock()
			_, _ = w.Write([]byte(`{
				"ok": true,
				"status": "applied",
				"data": {
					"economy": {
						"item_gift_escrow_pending_count": 1,
						"item_gift_escrow": [
							{
								"gift_id": "gift_01",
								"item_label_cn": "海玻璃镇纸",
								"item_kind": "keepsake",
								"status": "OFFERED",
								"target_zone_id": "desk_surface",
								"note": "路过海边捡到的",
								"private_reason": "内部私密评估不该外露"
							}
						]
					}
				}
			}`))
			return
		}
		if r.URL.Path == "/api/phone/v03/ecology" && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"economy": {
						"available_balance_cents": 6800,
						"item_gift_escrow_pending_count": 1,
						"item_gift_escrow": [
							{
								"gift_id": "gift_01",
								"item_label_cn": "海玻璃镇纸",
								"item_kind": "keepsake",
								"status": "OFFERED",
								"offered_at": "2026-11-18T01:00:00Z",
								"expires_at": "2026-11-21T01:00:00Z",
								"target_zone_id": "desk_surface",
								"note": "路过海边捡到的",
								"private_reason": "不该外露的主体衡量"
							}
						]
					}
				}
			}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	d.cfg.Distro = ""
	const route = "/api/v07/v03-ecology"

	// 1) 主体拍板动作 decide_item_gift / accept_item_gift / decline_item_gift 严格 403 拦截
	for _, forbiddenAct := range []string{"decide_item_gift", "accept_item_gift", "decline_item_gift"} {
		fCode, fRaw, fDoc := doAuthedDesktopReq(
			t, client, baseURL, sess, d.csrfToken,
			http.MethodPost, route,
			`{"action":"`+forbiddenAct+`","gift_id":"gift_01","decision":"accept"}`,
		)
		if fCode != http.StatusForbidden || fDoc["ok"] != false || fDoc["reason"] != "SUBJECT_ECOLOGY_AUTONOMY_FORBIDDEN" {
			t.Fatalf("expected 403 SUBJECT_ECOLOGY_AUTONOMY_FORBIDDEN for %s, got %d %s", forbiddenAct, fCode, fRaw)
		}
	}

	// 2) 非法参数（空标签、非法类别、私人抽屉目标、夹带身份伪造字段）一律 400 拦截
	for _, badBody := range []string{
		`{"action":"offer_item_gift","item_label_cn":"   ","item_kind":"keepsake","target_zone_id":"desk_surface"}`,
		`{"action":"offer_item_gift","item_label_cn":"海玻璃镇纸","item_kind":"weapon","target_zone_id":"desk_surface"}`,
		`{"action":"offer_item_gift","item_label_cn":"海玻璃镇纸","item_kind":"keepsake","target_zone_id":"subject_private_drawer"}`,
		`{"action":"offer_item_gift","item_label_cn":"海玻璃镇纸","item_kind":"keepsake","author_side":"subject"}`,
		`{"action":"withdraw_item_gift","gift_id":"   "}`,
	} {
		bCode, bRaw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, badBody)
		if bCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d %s", badBody, bCode, bRaw)
		}
	}

	mu.Lock()
	preCalls := len(calls)
	mu.Unlock()
	if preCalls != 0 {
		t.Fatalf("expected 0 upstream calls on rejected requests, got %d", preCalls)
	}

	// 3) 合法 offer_item_gift 与 withdraw_item_gift 干净转发
	codeOffer, rawOffer, docOffer := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, route,
		`{"action":"offer_item_gift","item_label_cn":"  海玻璃镇纸  ","item_kind":"keepsake","estimated_jpy":650,"target_zone_id":"desk_surface","note":"路过海边捡到的","extra":"strip_me"}`,
	)
	if codeOffer != http.StatusOK || docOffer["ok"] != true {
		t.Fatalf("offer_item_gift expected 200 ok:true, got %d %s", codeOffer, rawOffer)
	}
	if strings.Contains(rawOffer, "内部私密评估不该外露") {
		t.Fatalf("offer_item_gift response leaked private_reason: %s", rawOffer)
	}

	codeWd, rawWd, docWd := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, route,
		`{"action":"withdraw_item_gift","gift_id":"gift_01"}`,
	)
	if codeWd != http.StatusOK || docWd["ok"] != true {
		t.Fatalf("withdraw_item_gift expected 200 ok:true, got %d %s", codeWd, rawWd)
	}

	mu.Lock()
	gotCalls := append([]capturedCall(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("expected 2 upstream calls, got %d", len(gotCalls))
	}
	c0 := gotCalls[0].payload
	if c0["action"] != "offer_item_gift" || c0["item_label_cn"] != "海玻璃镇纸" ||
		c0["item_kind"] != "keepsake" || c0["target_zone_id"] != "desk_surface" ||
		c0["estimated_jpy"] != float64(650) || c0["note"] != "路过海边捡到的" {
		t.Fatalf("unexpected offer_item_gift upstream payload: %+v", c0)
	}
	if _, hasExtra := c0["extra"]; hasExtra {
		t.Fatalf("offer_item_gift leaked unknown field: %+v", c0)
	}
	c1 := gotCalls[1].payload
	if c1["action"] != "withdraw_item_gift" || c1["gift_id"] != "gift_01" {
		t.Fatalf("unexpected withdraw_item_gift upstream payload: %+v", c1)
	}

	// 4) GET /api/v07/v03-ecology 透传 item_gift_escrow 并剥离 private_reason
	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
	if codeG != http.StatusOK || docG["ok"] != true || docG["supported"] != true {
		t.Fatalf("GET v03-ecology failed: %d %s", codeG, rawG)
	}
	if !strings.Contains(rawG, "海玻璃镇纸") || !strings.Contains(rawG, "item_gift_escrow_pending_count") {
		t.Fatalf("GET v03-ecology missing item_gift_escrow fields: %s", rawG)
	}
	if strings.Contains(rawG, "不该外露的主体衡量") || strings.Contains(rawG, "private_reason") {
		t.Fatalf("GET v03-ecology leaked private_reason: %s", rawG)
	}
}

func TestV08WaveZ3StaticHTMLWiringAndSafety(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	requiredMarkers := []string{
		`id="fWorldGenTheme"`,
		`<option value="procedural" selected>免选风貌 · 全随机专属小镇</option>`,
		`coastal_town`,
		`mountain_town`,
		`residential_town`,
		`rural_farming`,
		`procedural: '全随机专属小镇'`,
		`递一件实物小礼物（72h 待收托管 · 不买同意不记人情分）`,
		`日常摆件`,
		`现成点心`,
		`饮品茶水`,
		`手作材料`,
		`书桌台面 (desk_surface)`,
		`玄关小桌 (hallway_table)`,
		`递过去`,
		`offer_item_gift`,
		`withdraw_item_gift`,
		`待 TA 决定（72h 内有效）`,
		`已收下摆进屋里`,
		`已婉拒退回`,
		`超时自然退回`,
		`已主动撤回`,
	}
	for _, marker := range requiredMarkers {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected Wave Z3 marker %q in web/index.html", marker)
		}
	}

	extractSection := func(startAnchor, endAnchor string) string {
		i := strings.Index(html, startAnchor)
		if i < 0 {
			t.Fatalf("missing start anchor %q in web/index.html", startAnchor)
		}
		j := strings.Index(html[i:], endAnchor)
		if j <= 0 {
			t.Fatalf("missing end anchor %q after %q in web/index.html", endAnchor, startAnchor)
		}
		return html[i : i+j]
	}

	newBlocks := []string{
		extractSection(`id="v03ItemGiftEscrowSection"`, `<!-- 抽屉 B：厨房烟火与双手接触`),
		extractSection(`id="fWorldGenTheme"`, `<div class="hintline" id="worldGenHint"`),
		extractSection(`const V03_ITEM_GIFT_KIND_CN = {`, `function fmtV03Activity(raw){`),
		extractSection(`if($('v03ItemGiftEscrowList')){`, `// 2. 厨房烟火与双手接触`),
		extractSection(`if($('btnV03OfferItemGift')){`, `if($('btnV03SaveOutboundQuota')){`),
	}

	for idx, blk := range newBlocks {
		for _, banned := range []string{"千代", "她"} {
			if strings.Contains(blk, banned) {
				t.Fatalf("Wave Z3 block[%d] must stay pronoun-neutral, found %q", idx, banned)
			}
		}
		if strings.Contains(blk, "transform:") || strings.Contains(blk, "transform :") {
			t.Fatalf("Wave Z3 block[%d] must contain zero resting CSS transform", idx)
		}
		for _, r := range blk {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("Wave Z3 block[%d] must contain zero emojis/symbols, found %q (U+%04X)", idx, string(r), r)
			}
		}
	}

	if strings.Contains(html, "千代") {
		t.Fatalf("web/index.html must contain zero hardcoded 千代")
	}
	if sheCount := strings.Count(html, "她"); sheCount != 7 {
		t.Fatalf("web/index.html must not introduce new hardcoded 她 (got %d, want 7)", sheCount)
	}
}
