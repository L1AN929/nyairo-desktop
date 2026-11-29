package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const liveCrossStackPythonScript = `import sys
from pathlib import Path

repo = Path(sys.argv[1])
day_root = Path(sys.argv[2])
csrf_tok = sys.argv[3]
cap_tok = sys.argv[4]

for p in (
    repo,
    repo / "components",
    repo / "components" / "life" / "scripts",
    repo / "components" / "world" / "scripts",
):
    sp = str(p)
    if sp not in sys.path:
        sys.path.insert(0, sp)

from components.phone import capability as phone_capability
from components.phone import server as phone_server
from components.phone import service as phone_service

day_root.mkdir(parents=True, exist_ok=True)
inst = {
    "root": str(day_root),
    "subject": "nyairo_live_test_subject",
    "world_home": str(day_root / "world"),
    "supply_socket": str(day_root / "supply.sock"),
    "private_items_artifact_id": "art_private_crossstack",
    "artifact_grant_id": "grant_crossstack",
    "workspace_id": "ws_crossstack",
}
svc = phone_service.PhoneService(inst, life_state_root=day_root)
cap = phone_capability.Capability(
    token=cap_tok,
    subject="nyairo_live_test_subject",
    endpoint="http://127.0.0.1:1",
    issued_at="2026-11-19T09:00:00+08:00",
)
srv = phone_server.create_server(svc, csrf_token=csrf_tok, port=0, capability=cap)
print(f"READY {srv.server_address[1]}", flush=True)
try:
    srv.serve_forever()
finally:
    srv.server_close()
`

func findLivePythonAndRepo(t *testing.T) (string, string) {
	t.Helper()
	repoDir := filepath.FromSlash("D:/nyairo-rc1-body-backend")
	serverPy := filepath.Join(repoDir, "components", "phone", "server.py")
	if _, err := os.Stat(serverPy); err != nil {
		t.Skipf("real Python backend not found at %s: %v", serverPy, err)
	}
	for _, bin := range []string{"python", "python3"} {
		if p, err := exec.LookPath(bin); err == nil {
			return p, repoDir
		}
	}
	t.Skip("python executable not available on PATH")
	return "", ""
}

func startRealPythonPhoneServer(t *testing.T, pyBin, repoDir, dayRoot, csrfTok, capTok string) int {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "run_real_phone_server.py")
	if err := os.WriteFile(scriptPath, []byte(liveCrossStackPythonScript), 0o600); err != nil {
		t.Fatalf("write launcher script: %v", err)
	}
	cmd := exec.Command(pyBin, "-u", scriptPath, repoDir, dayRoot, csrfTok, capTok)
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		t.Fatalf("start real Python server: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "READY ") {
				readyCh <- strings.TrimSpace(strings.TrimPrefix(line, "READY "))
				return
			}
		}
		if err := sc.Err(); err != nil {
			errCh <- err
			return
		}
		errCh <- fmt.Errorf("python server exited before READY; stderr=%s", stderrBuf.String())
	}()

	select {
	case portStr := <-readyCh:
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 {
			t.Fatalf("invalid READY port %q: %v", portStr, err)
		}
		return port
	case err := <-errCh:
		t.Fatalf("real Python server failed to start: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatalf("timeout waiting for real Python server READY; stderr=%s", stderrBuf.String())
	}
	return 0
}

func doRealPythonSubjectPost(t *testing.T, pyPort int, csrfTok, capTok, path, body string) (int, string, map[string]any) {
	t.Helper()
	urlStr := fmt.Sprintf("http://127.0.0.1:%d%s", pyPort, path)
	req, err := http.NewRequest(http.MethodPost, urlStr, strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", fmt.Sprintf("http://127.0.0.1:%d", pyPort))
	req.Header.Set("X-CSRF-Token", csrfTok)
	req.Header.Set("X-Phone-Capability", capTok)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("subject POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	rawBytes, _ := io.ReadAll(resp.Body)
	raw := string(rawBytes)
	var doc map[string]any
	_ = json.Unmarshal(rawBytes, &doc)
	return resp.StatusCode, raw, doc
}

func TestV02RealGoToPythonCrossStackContracts(t *testing.T) {
	pyBin, repoDir := findLivePythonAndRepo(t)
	dayRoot := filepath.Join(t.TempDir(), "day_root")
	const (
		pyCSRF = "live-crossstack-py-csrf"
		pyCap  = "live-crossstack-subject-cap-20261119"
	)

	pyPort := startRealPythonPhoneServer(t, pyBin, repoDir, dayRoot, pyCSRF, pyCap)
	d, baseURL, sess, client := startAuthedTestDesktop(t, pyPort)

	// 1. Seed minimal subject records directly against real Python (Desktop Go NEVER gets pyCap!)
	//    so we can verify real skill recheck, absence ack, and step_kinds_path scrubbing end-to-end.
	seedSkillCode, seedSkillRaw, _ := doRealPythonSubjectPost(
		t, pyPort, pyCSRF, pyCap,
		"/api/phone/v02/runtime-migration",
		`{"action":"register_skill_release","method_id":"watercolor_wash_live","tool_version":"1.0","model_id":"local_base","scope":"cotton_paper_a5","domain":"watercolor","title_cn":"水彩平涂铺底","attribution":"PRACTICED_MASTERY","criteria_id":"crit_wc_wash","standard_revision":"r1","trials":4,"successes":3,"operation_key":"seed-skill-01"}`,
	)
	if seedSkillCode != http.StatusOK {
		t.Fatalf("seed register_skill_release failed: %d %s", seedSkillCode, seedSkillRaw)
	}

	seedAbsCode, seedAbsRaw, _ := doRealPythonSubjectPost(
		t, pyPort, pyCSRF, pyCap,
		"/api/phone/v02/ecology-growth",
		`{"action":"record_absence_observation","observation_id":"obs_live_cup","item_id":"cup_01","title_cn":"窗台绿釉杯","kind":"MOVED_OBJECT","expected_place_cn":"书桌左角","observed_place_cn":"窗台边","summary_cn":"早上没在老位置看到绿釉杯","shared":true,"operation_key":"seed-abs-01"}`,
	)
	if seedAbsCode != http.StatusOK {
		t.Fatalf("seed record_absence_observation failed: %d %s", seedAbsCode, seedAbsRaw)
	}

	seedChainCode, seedChainRaw, _ := doRealPythonSubjectPost(
		t, pyPort, pyCSRF, pyCap,
		"/api/phone/v02/ecology-growth",
		`{"action":"record_ecology_chain_link","chain_id":"chain_live_01","theme_cn":"草木染试色","step_kind":"reading","ref_id":"book_dye_01","title_cn":"翻看草木染图鉴","shared":true,"operation_key":"seed-chain-01"}`,
	)
	if seedChainCode != http.StatusOK {
		t.Fatalf("seed record_ecology_chain_link failed: %d %s", seedChainCode, seedChainRaw)
	}

	// 2. GET /api/v07/v02-runtime-migration -> personal_skill_book.entries & counts_by_attribution & personality_drift_and_recheck
	rmCode, rmRaw, rmDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if rmCode != http.StatusOK || rmDoc["ok"] != true {
		t.Fatalf("live GET /api/v07/v02-runtime-migration failed: %d %s", rmCode, rmRaw)
	}
	rmData, _ := rmDoc["data"].(map[string]any)
	sb, _ := rmData["personal_skill_book"].(map[string]any)
	if sb == nil {
		t.Fatalf("missing personal_skill_book in live runtime-migration: %s", rmRaw)
	}
	entries, okEntries := sb["entries"].([]any)
	if !okEntries || len(entries) < 1 {
		t.Fatalf("expected personal_skill_book.entries with seeded skill, got %v (%s)", sb["entries"], rmRaw)
	}
	if _, okCounts := sb["counts_by_attribution"].(map[string]any); !okCounts {
		t.Fatalf("expected personal_skill_book.counts_by_attribution map, got %T (%s)", sb["counts_by_attribution"], rmRaw)
	}
	if _, okDrift := rmData["personality_drift_and_recheck"].(map[string]any); !okDrift {
		t.Fatalf("expected personality_drift_and_recheck map in live runtime-migration: %s", rmRaw)
	}

	// 3. POST /api/v07/v02-runtime-migration: request_skill_migration_recheck (valid + business 404 pass-through!)
	firstEntry, _ := entries[0].(map[string]any)
	seededScopeKey, _ := firstEntry["scope_key"].(string)
	recheckPayload := `{"action":"request_skill_migration_recheck","method_id":"watercolor_wash_live","note_cn":"换模型后请先试跑水彩平涂"}`
	if strings.TrimSpace(seededScopeKey) != "" {
		recheckPayload = fmt.Sprintf(`{"action":"request_skill_migration_recheck","method_id":"watercolor_wash_live","scope_key":%q,"note_cn":"换模型后请先试跑水彩平涂"}`, seededScopeKey)
	}
	recSkillCode, recSkillRaw, recSkillDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-runtime-migration",
		recheckPayload,
	)
	if recSkillCode != http.StatusOK || recSkillDoc["ok"] != true {
		t.Fatalf("live request_skill_migration_recheck failed: %d %s", recSkillCode, recSkillRaw)
	}

	// Business 404 (RECHECK_PACK_NOT_FOUND) MUST pass through as HTTP 404 with ok:false and reason_code (P2-2)
	b404Code, b404Raw, b404Doc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-runtime-migration",
		`{"action":"record_preference_recheck_answer","recheck_id":"recheck_nonexistent_999","item_id":"item_01","post_switch_answer_cn":"测试不存在的复测单","alignment":"ALIGNED"}`,
	)
	if b404Code != http.StatusNotFound || b404Doc["ok"] != false || b404Doc["reason_code"] != "RECHECK_PACK_NOT_FOUND" {
		t.Fatalf("expected business 404 RECHECK_PACK_NOT_FOUND pass-through, got %d %s", b404Code, b404Raw)
	}

	// 4. POST /api/v07/v02-runtime-migration: start_model_preference_recheck WITH EMPTY from_model_id/to_model_id
	startRcCode, startRcRaw, startRcDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-runtime-migration",
		`{"action":"start_model_preference_recheck"}`,
	)
	if startRcCode != http.StatusOK || startRcDoc["ok"] != true {
		t.Fatalf("live start_model_preference_recheck (empty model ids) failed: %d %s", startRcCode, startRcRaw)
	}
	// Extract real recheck_id and first item_id from GET /api/v07/v02-runtime-migration
	_, rmAfterRcRaw, rmAfterRcDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	rmAfterData, _ := rmAfterRcDoc["data"].(map[string]any)
	pdAfter, _ := rmAfterData["personality_drift_and_recheck"].(map[string]any)
	packs, _ := pdAfter["recheck_packs"].([]any)
	if len(packs) == 0 {
		t.Fatalf("expected at least 1 recheck_pack after start_model_preference_recheck: %s", rmAfterRcRaw)
	}
	latestPack, _ := packs[len(packs)-1].(map[string]any)
	recheckID, _ := latestPack["recheck_id"].(string)
	packItems, _ := latestPack["items"].([]any)
	if recheckID == "" || len(packItems) == 0 {
		t.Fatalf("recheck_pack missing recheck_id or items: %s", rmAfterRcRaw)
	}
	firstItem, _ := packItems[0].(map[string]any)
	itemID, _ := firstItem["item_id"].(string)
	if itemID == "" {
		t.Fatalf("recheck_pack.items[0] missing item_id: %s", rmAfterRcRaw)
	}

	ansCode, ansRaw, ansDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-runtime-migration",
		fmt.Sprintf(`{"action":"record_preference_recheck_answer","recheck_id":%q,"item_id":%q,"post_switch_answer_cn":"依然先问对方今天想不想聊，分寸很稳","alignment":"ALIGNED","finalize":true}`, recheckID, itemID),
	)
	if ansCode != http.StatusOK || ansDoc["ok"] != true {
		t.Fatalf("live record_preference_recheck_answer failed: %d %s", ansCode, ansRaw)
	}

	// 5. POST /api/v07/v02-runtime-migration: log_partner_taste_observation
	obsCode, obsRaw, obsDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-runtime-migration",
		`{"action":"log_partner_taste_observation","domain":"茶饮","observation_cn":"最近晚上更常喝焙茶而不是咖啡"}`,
	)
	if obsCode != http.StatusOK || obsDoc["ok"] != true {
		t.Fatalf("live log_partner_taste_observation failed: %d %s", obsCode, obsRaw)
	}
	_, rmObsRaw, rmObsDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-runtime-migration", "")
	if !strings.Contains(rmObsRaw, "partner_observation") || !strings.Contains(rmObsRaw, "最近晚上更常喝焙茶而不是咖啡") {
		t.Fatalf("expected partner_observation & new_stance_cn in GET runtime-migration: %s", rmObsRaw)
	}
	if rmObsData, _ := rmObsDoc["data"].(map[string]any); rmObsData != nil {
		if pdMap, _ := rmObsData["personality_drift_and_recheck"].(map[string]any); pdMap != nil {
			if pks, _ := pdMap["recheck_packs"].([]any); len(pks) > 0 {
				lastPk, _ := pks[len(pks)-1].(map[string]any)
				if strings.TrimSpace(fmt.Sprint(lastPk["plain_chinese_verdict"])) == "" {
					t.Fatalf("expected plain_chinese_verdict on finalized recheck pack: %s", rmObsRaw)
				}
			}
		}
	}

	// 6. POST /api/v07/v02-agency-depth: propose_commitment_tradeoff
	tfCode, tfRaw, tfDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-agency-depth",
		`{"action":"propose_commitment_tradeoff","resp_title":"每晚共读十页","new_value_cn":"最近想早点熄灯休息","conflict_note_cn":"硬撑读完反而精神不好","suggested_decision":"rescale_with_partner"}`,
	)
	if tfCode != http.StatusOK || tfDoc["ok"] != true {
		t.Fatalf("live propose_commitment_tradeoff failed: %d %s", tfCode, tfRaw)
	}
	adCode, adRaw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-agency-depth", "")
	if adCode != http.StatusOK || !strings.Contains(adRaw, "每晚共读十页") || !strings.Contains(adRaw, "tradeoff_decision") {
		t.Fatalf("live GET /api/v07/v02-agency-depth missing commitment tradeoff keys: %d %s", adCode, adRaw)
	}

	// 7. POST /api/v07/v02-honest-ux: propose_rescaled_copractice
	cpCode, cpRaw, cpDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-honest-ux",
		`{"action":"propose_rescaled_copractice","title":"周末共读随笔","scale_mode":"light_relay","note_cn":"这周先各看一小段就好"}`,
	)
	if cpCode != http.StatusOK || cpDoc["ok"] != true {
		t.Fatalf("live propose_rescaled_copractice failed: %d %s", cpCode, cpRaw)
	}
	huxCode, huxRaw, huxDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-honest-ux", "")
	if huxCode != http.StatusOK || huxDoc["ok"] != true {
		t.Fatalf("live GET /api/v07/v02-honest-ux failed: %d %s", huxCode, huxRaw)
	}
	huxData, _ := huxDoc["data"].(map[string]any)
	if rcList, okRC := huxData["rescaled_copractices"].([]any); !okRC || len(rcList) == 0 || !strings.Contains(huxRaw, "周末共读随笔") {
		t.Fatalf("live GET /api/v07/v02-honest-ux missing rescaled_copractices: %s", huxRaw)
	}

	// 8. POST /api/v07/v02-crossmodal: curate_shared_collection
	ccCode, ccRaw, ccDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-crossmodal",
		`{"action":"curate_shared_collection","title":"海边木构建筑小册","source_kind":"article","source_ref":"https://example.org/wood-craft","status":"fresh","note_cn":"翻到一页窗框比例很好看"}`,
	)
	if ccCode != http.StatusOK || ccDoc["ok"] != true {
		t.Fatalf("live curate_shared_collection failed: %d %s", ccCode, ccRaw)
	}
	cmCode, cmRaw, cmDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-crossmodal", "")
	if cmCode != http.StatusOK || cmDoc["ok"] != true {
		t.Fatalf("live GET /api/v07/v02-crossmodal failed: %d %s", cmCode, cmRaw)
	}
	cmData, _ := cmDoc["data"].(map[string]any)
	chMap, _ := cmData["collection_health"].(map[string]any)
	chItems, _ := chMap["items"].([]any)
	if len(chItems) == 0 || !strings.Contains(cmRaw, "https://example.org/wood-craft") {
		t.Fatalf("live GET /api/v07/v02-crossmodal missing collection_health.items / source_ref: %s", cmRaw)
	}

	// 9. Wave B1 (/api/v07/v02-ecology-growth): suggest_ecology_spark & acknowledge_absence_observation (ZERO actor_side!)
	spCode, spRaw, spDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-ecology-growth",
		`{"action":"suggest_ecology_spark","theme_cn":"雨天茶具","spark_text_cn":"顺手给绿釉杯配张草木染杯垫","linked_kind":"craft"}`,
	)
	if spCode != http.StatusOK || spDoc["ok"] != true {
		t.Fatalf("live suggest_ecology_spark failed: %d %s", spCode, spRaw)
	}
	ackCode, ackRaw, ackDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-ecology-growth",
		`{"action":"acknowledge_absence_observation","observation_id":"obs_live_cup","note_cn":"早上帮着挪到窗边晾干了"}`,
	)
	if ackCode != http.StatusOK || ackDoc["ok"] != true {
		t.Fatalf("live acknowledge_absence_observation failed: %d %s", ackCode, ackRaw)
	}
	ecoCode, ecoRaw, ecoDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-ecology-growth", "")
	if ecoCode != http.StatusOK || ecoDoc["ok"] != true {
		t.Fatalf("live GET /api/v07/v02-ecology-growth failed: %d %s", ecoCode, ecoRaw)
	}
	if !strings.Contains(ecoRaw, "acknowledged_by_partner") || !strings.Contains(ecoRaw, "step_kinds_path") || !strings.Contains(ecoRaw, "雨天茶具") {
		t.Fatalf("live GET /api/v07/v02-ecology-growth missing expected keys (acknowledged_by_partner / step_kinds_path): %s", ecoRaw)
	}

	// 10. Wave B2 (/api/v07/v02-world-lineage): all 4 partner POST actions + MISSING_FACT_SOURCE check + exact nested GET keys
	srcCode, srcRaw, srcDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-world-lineage",
		`{"action":"register_external_fact_source","title_cn":"陶瓷博物馆官网","source_kind":"website","source_ref":"https://example.org/ceramics","trust_tier":"PRIMARY_RECORD"}`,
	)
	if srcCode != http.StatusOK || srcDoc["ok"] != true {
		t.Fatalf("live register_external_fact_source failed: %d %s", srcCode, srcRaw)
	}

	// Missing source on EXTERNAL_REAL_FACT must return 400 MISSING_FACT_SOURCE
	mfCode, mfRaw, mfDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-world-lineage",
		`{"action":"record_layered_news_item","layer":"EXTERNAL_REAL_FACT","title_cn":"无出处新闻","summary_cn":"应当被拦下"}`,
	)
	if mfCode != http.StatusBadRequest || mfDoc["reason_code"] != "MISSING_FACT_SOURCE" {
		t.Fatalf("live EXTERNAL_REAL_FACT without source expected 400 MISSING_FACT_SOURCE, got %d %s", mfCode, mfRaw)
	}

	newsCode, newsRaw, newsDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-world-lineage",
		`{"action":"record_layered_news_item","layer":"EXTERNAL_REAL_FACT","title_cn":"秋季青瓷特展开幕","summary_cn":"本月底前均可凭预约参观","source_ref":"https://example.org/ceramics/autumn"}`,
	)
	if newsCode != http.StatusOK || newsDoc["ok"] != true {
		t.Fatalf("live record_layered_news_item failed: %d %s", newsCode, newsRaw)
	}

	carCode, carRaw, carDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-world-lineage",
		`{"action":"sync_carrier_profile_and_adapt_habits","carrier_kind":"headless_cli","visual_preview":false,"audio_output":false,"desk_stage":false,"camera_input":false}`,
	)
	if carCode != http.StatusOK || carDoc["ok"] != true {
		t.Fatalf("live sync_carrier_profile_and_adapt_habits failed: %d %s", carCode, carRaw)
	}

	mnCode, mnRaw, mnDoc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/v02-world-lineage",
		`{"action":"propose_meaning_note","subject_title_cn":"旧陶杯","note_cn":"现在每次看到它都会想起去年下雨的傍晚"}`,
	)
	if mnCode != http.StatusOK || mnDoc["ok"] != true {
		t.Fatalf("live propose_meaning_note failed: %d %s", mnCode, mnRaw)
	}

	wlCode, wlRaw, wlDoc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v02-world-lineage", "")
	if wlCode != http.StatusOK || wlDoc["ok"] != true {
		t.Fatalf("live GET /api/v07/v02-world-lineage failed: %d %s", wlCode, wlRaw)
	}
	wlData, _ := wlDoc["data"].(map[string]any)
	lnMap, _ := wlData["layered_news"].(map[string]any)
	extFacts, _ := lnMap["external_real_facts"].([]any)
	if len(extFacts) == 0 {
		t.Fatalf("live GET world-lineage missing data.layered_news.external_real_facts: %s", wlRaw)
	}
	fact0, _ := extFacts[0].(map[string]any)
	if fact0["headline_cn"] != "秋季青瓷特展开幕" {
		t.Fatalf("expected layered_news.external_real_facts[0].headline_cn='秋季青瓷特展开幕', got %v (%s)", fact0["headline_cn"], wlRaw)
	}
	caMap, _ := wlData["carrier_adaptation"].(map[string]any)
	adapts, _ := caMap["active_adaptations"].([]any)
	if len(adapts) == 0 {
		t.Fatalf("live GET world-lineage missing data.carrier_adaptation.active_adaptations: %s", wlRaw)
	}
	adapt0, _ := adapts[0].(map[string]any)
	if strings.TrimSpace(fmt.Sprint(adapt0["habit_adjustment_cn"])) == "" {
		t.Fatalf("expected carrier_adaptation.active_adaptations[0].habit_adjustment_cn, got %v (%s)", adapt0, wlRaw)
	}
	if !strings.Contains(wlRaw, "旧陶杯") {
		t.Fatalf("live GET world-lineage missing partner meaning note: %s", wlRaw)
	}
}

func TestV05GuardChalkboardInkZeroPriceAndTwistTimeoutHonesty(t *testing.T) {
	// P2-4: lockedPriceJPY <= 0 must NOT reject descriptions containing numbers like hours "10:00"
	got := guardChalkboardInk("街角面包房 10:00 出炉热吐司", 0, "街角餐馆今日黑板待更新")
	if got != "街角面包房 10:00 出炉热吐司" {
		t.Fatalf("guardChalkboardInk with lockedPriceJPY=0 wiped valid description: got %q", got)
	}
	// Still reject banned words even when lockedPriceJPY == 0
	if bad := guardChalkboardInk("今日免费赠送热汤", 0, "街角餐馆今日黑板待更新"); bad != "街角餐馆今日黑板待更新" {
		t.Fatalf("guardChalkboardInk failed to reject banned word when price=0: got %q", bad)
	}
	// Still reject mismatched price numbers when lockedPriceJPY > 0
	if badPrice := guardChalkboardInk("咖喱饭 999 日元", 680, "今日供应 680"); badPrice != "今日供应 680" {
		t.Fatalf("guardChalkboardInk failed to reject mismatched price: got %q", badPrice)
	}

	// P2-4: online DayPort whose runtime-migration returns 500/empty must report timeout/read-retry copy (distinct from offline copy)
	mockFailRM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"ok":false}`))
	}))
	defer mockFailRM.Close()
	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockFailRM))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v05-stage/twists", "")
	if code != http.StatusOK || doc["scorecard_receipt"] != "真实度回执读取超时，请稍后再试" {
		t.Fatalf("online failed runtime-migration twists expected honest timeout receipt, got %d %s", code, raw)
	}
}
