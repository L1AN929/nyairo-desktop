package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type safeLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *safeLogBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *safeLogBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestRealDesktopFullStackLive(t *testing.T) {
	if os.Getenv("NYAIRO_LIVE_E2E") != "1" {
		t.Skip("skipping real WSL full-stack live E2E test (set NYAIRO_LIVE_E2E=1 to run)")
	}
	helperWinPath := strings.TrimSpace(os.Getenv("NYAIRO_LIVE_E2E_HELPER"))
	if helperWinPath == "" {
		t.Fatal("NYAIRO_LIVE_E2E_HELPER must point to wsl_live_e2e_helper.py")
	}

	// Isolate Windows %LOCALAPPDATA% so config.json / desktop-session.json never touch live user files.
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// Capture Go standard logger output to verify zero "Unsolicited response received on idle HTTP channel".
	var logBuf safeLogBuffer
	origLogOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origLogOut)

	helperWSL := wslPath(helperWinPath)
	distro := "Ubuntu"

	runHelper := func(action string) string {
		cmd := exec.Command("wsl.exe", "-d", distro, "--",
			"/root/nyairo-v051/vendor/hermes/.venv/bin/python", helperWSL, action)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("helper %s failed: %v\noutput: %s", action, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	setupStart := time.Now()
	setupOut := runHelper("setup")
	t.Logf("[0] WSL sandbox setup ready in %dms: %s", time.Since(setupStart).Milliseconds(), setupOut)

	cfg := Config{
		Distro:           distro,
		Root:             "/tmp/nyairo-desk-e2e/root",
		Profile:          "/tmp/nyairo-desk-e2e/profile",
		Port:             18642,
		DayRoot:          "/tmp/nyairo-desk-e2e/day",
		DayPort:          13831,
		EditorPort:       18766,
		CloseToTray:      false,
		AutoStartGateway: false,
	}
	supLogDir := t.TempDir()
	sup := NewSupervisor(cfg, supLogDir)
	desk := NewDesktop(cfg, sup)

	defer func() {
		if desk.srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = desk.srv.Shutdown(ctx)
			cancel()
		}
		sup.Stop()
		stopV05Runtime(cfg, nil)
		gWorker.Close()
		cmd := exec.Command("wsl.exe", "-d", distro, "--",
			"/root/nyairo-v051/vendor/hermes/.venv/bin/python", helperWSL, "teardown")
		_ = cmd.Run()
	}()

	addr, err := desk.Listen()
	if err != nil {
		t.Fatalf("desk.Listen failed: %v", err)
	}
	baseURL := "http://" + addr

	// Dedicated client without auto-redirect to inspect /__nyairo_boot
	noRedirClient := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	apiClient := &http.Client{Timeout: 120 * time.Second}

	// ── 1. Security & Session Bootstrap ──────────────────────────────
	resp, err := apiClient.Get(baseURL + "/api/snapshot")
	if err != nil {
		t.Fatalf("unauth GET /api/snapshot err: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated /api/snapshot, got %d", resp.StatusCode)
	}

	badBoot, err := noRedirClient.Get(baseURL + "/__nyairo_boot?t=forged-token")
	if err != nil {
		t.Fatalf("bad boot err: %v", err)
	}
	_ = badBoot.Body.Close()
	if badBoot.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad boot token, got %d", badBoot.StatusCode)
	}

	goodBoot, err := noRedirClient.Get(desk.BootURL())
	if err != nil {
		t.Fatalf("valid boot err: %v", err)
	}
	_ = goodBoot.Body.Close()
	if goodBoot.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 from valid BootURL, got %d", goodBoot.StatusCode)
	}
	var sessCookie *http.Cookie
	for _, ck := range goodBoot.Cookies() {
		if ck.Name == "nyairo_session" {
			sessCookie = ck
			break
		}
	}
	if sessCookie == nil || !sessCookie.HttpOnly || sessCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("missing or insecure nyairo_session cookie: %+v", sessCookie)
	}

	reqIdx, _ := http.NewRequest(http.MethodGet, baseURL+"/", nil)
	reqIdx.AddCookie(sessCookie)
	idxResp, err := apiClient.Do(reqIdx)
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	idxHTMLBytes, _ := io.ReadAll(idxResp.Body)
	_ = idxResp.Body.Close()
	csrfMatch := regexp.MustCompile(`<meta name="nyairo-csrf" content="([0-9a-f]+)">`).FindStringSubmatch(string(idxHTMLBytes))
	if len(csrfMatch) < 2 {
		t.Fatalf("failed to extract nyairo-csrf meta tag from index.html")
	}
	csrfTok := csrfMatch[1]

	// POST without X-Nyairo-CSRF must be rejected with 403
	noCSRFReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v05/note", strings.NewReader(`{"title":"a","body":"b"}`))
	noCSRFReq.AddCookie(sessCookie)
	noCSRFReq.Header.Set("Content-Type", "application/json")
	noCSRFResp, err := apiClient.Do(noCSRFReq)
	if err != nil {
		t.Fatalf("noCSRF POST err: %v", err)
	}
	_ = noCSRFResp.Body.Close()
	if noCSRFResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without X-Nyairo-CSRF, got %d", noCSRFResp.StatusCode)
	}
	t.Logf("[1] Security perimeter verified (unauth=403, bad_boot=403, HttpOnly+Strict session, missing_csrf=403)")

	// Helpers for authenticated Desktop API calls
	doGetJSON := func(path string) (map[string]any, time.Duration) {
		t0 := time.Now()
		req, err := http.NewRequest(http.MethodGet, baseURL+path, nil)
		if err != nil {
			t.Fatalf("NewRequest GET %s: %v", path, err)
		}
		req.AddCookie(sessCookie)
		r, err := apiClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, r.StatusCode, string(b))
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatalf("GET %s invalid JSON: %v (%s)", path, err, truncate(string(b), 200))
		}
		return doc, time.Since(t0)
	}

	doPostJSON := func(path string, payload any) (map[string]any, time.Duration) {
		t0 := time.Now()
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("NewRequest POST %s: %v", path, err)
		}
		req.AddCookie(sessCookie)
		req.Header.Set("Origin", baseURL)
		req.Header.Set("X-Nyairo-CSRF", csrfTok)
		req.Header.Set("Content-Type", "application/json")
		r, err := apiClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s failed: %v", path, err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("POST %s status=%d body=%s", path, r.StatusCode, string(b))
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatalf("POST %s invalid JSON: %v (%s)", path, err, truncate(string(b), 200))
		}
		return doc, time.Since(t0)
	}

	// Warm sidecar worker just like runMain() does
	_, _ = gWorker.Exec(cfg, "pass", 15*time.Second)

	// ── 2. Snapshot Tail-Seek (900-line >80KB JSONL) & Memory Cache ──
	snapCold, snapColdDur := doGetJSON("/api/snapshot")
	snapWarm, snapWarmDur := doGetJSON("/api/snapshot")
	inb, _ := snapWarm["inbound"].([]any)
	if len(inb) != 30 {
		t.Fatalf("expected 30 tail inbound items from 900-line JSONL, got %d (snap=%v)", len(inb), snapCold["inbound"])
	}
	t.Logf("[2] /api/snapshot verified: 30/900 tail items read; cold=%dms, warm=%dms",
		snapColdDur.Milliseconds(), snapWarmDur.Milliseconds())

	// ── 3. Start Real nyairo_day + Overview + World Package ──────────
	dayStartDoc, dayStartDur := doPostJSON("/api/v05/world/action", map[string]any{"action": "day_start"})
	if dayStartDoc["day_online"] != true {
		t.Fatalf("day_start did not bring nyairo_day online: %+v", dayStartDoc)
	}
	ovCold, ovColdDur := doGetJSON("/api/v05/overview")
	ovWarm, ovWarmDur := doGetJSON("/api/v05/overview")
	if ovWarm["day_online"] != true {
		t.Fatalf("expected overview day_online=true, got %+v", ovWarm)
	}
	wpCold, wpColdDur := doGetJSON("/api/v05/world-package")
	_, wpWarmDur := doGetJSON("/api/v05/world-package")
	if wpCold["ok"] != true {
		t.Fatalf("world-package ok != true: %+v", wpCold)
	}
	topo, _ := wpCold["topology"].(map[string]any)
	locs, _ := topo["locations"].([]any)
	fps, _ := wpCold["floorplans"].(map[string]any)
	if len(locs) < 15 || len(fps) == 0 {
		t.Fatalf("unexpected world-package topology/floorplans: locs=%d floorplans=%d", len(locs), len(fps))
	}
	t.Logf("[3] nyairo_day started in %dms; /api/v05/overview cold=%dms warm=%dms; /api/v05/world-package (%d locs, %d SVGs) cold=%dms warm=%dms",
		dayStartDur.Milliseconds(), ovColdDur.Milliseconds(), ovWarmDur.Milliseconds(),
		len(locs), len(fps), wpColdDur.Milliseconds(), wpWarmDur.Milliseconds())
	_ = ovCold

	// ── 4. World Actions (POSE + Auto-Pivot + REST) + Cached CSRF ────
	pose1, pose1Dur := doPostJSON("/api/v05/world/action", map[string]any{
		"action": "POSE",
		"params": map[string]any{"pose": "seated", "orientation": "south"},
	})
	if pose1["ok"] != true {
		t.Fatalf("POSE seated south failed: %+v", pose1)
	}
	// Switching orientation in the same pose triggers auto-pivot in v05.go
	pose2, pose2Dur := doPostJSON("/api/v05/world/action", map[string]any{
		"action": "POSE",
		"params": map[string]any{"pose": "seated", "orientation": "east"},
	})
	if pose2["ok"] != true {
		t.Fatalf("POSE seated east (auto-pivot) failed: %+v", pose2)
	}
	restDoc, restDur := doPostJSON("/api/v05/world/action", map[string]any{
		"action": "REST",
		"params": map[string]any{"state": "start", "mode": "rest"},
	})
	if restDoc["ok"] != true && restDoc["reason_code"] != "RECOVERY_NOT_NEEDED" {
		t.Fatalf("REST start unexpected response: %+v", restDoc)
	}
	if restDoc["ok"] == true {
		_, _ = doPostJSON("/api/v05/world/action", map[string]any{
			"action": "REST",
			"params": map[string]any{"state": "stop"},
		})
	}
	moveDoc, moveDur := doPostJSON("/api/v05/world/action", map[string]any{
		"action": "MOVE",
		"params": map[string]any{"destination_location_id": "home/living"},
	})
	if moveDoc["ok"] != true {
		t.Fatalf("MOVE to home/living failed: %+v", moveDoc)
	}
	t.Logf("[4] World actions OK: POSE1=%dms, POSE2(auto-pivot)=%dms, REST=%dms (%v), MOVE=%dms",
		pose1Dur.Milliseconds(), pose2Dur.Milliseconds(), restDur.Milliseconds(), restDoc["reason_code"], moveDur.Milliseconds())

	// Force a stale phone CSRF token to prove transparent 403 auto-refresh works!
	desk.phoneCSRFMu.Lock()
	desk.phoneCSRFVal = "stale-expired-csrf-token"
	desk.phoneCSRFPort = cfg.DayPort
	desk.phoneCSRFMu.Unlock()

	noteDoc, noteDur := doPostJSON("/api/v05/note", map[string]any{
		"kind":  "note",
		"title": "海风备忘",
		"body":  "窗边的阳光刚刚好。",
	})
	if noteDoc["ok"] != true {
		t.Fatalf("POST /api/v05/note after stale CSRF failed: %+v", noteDoc)
	}

	// ── 5. Versioned Project + Bug #9 Keep-Alive Regression Check ────
	projDoc, projDur := doPostJSON("/api/v05/note", map[string]any{
		"kind":  "project",
		"title": "凪浦海岸观察手记",
		"body":  "第一版：下午四点的防波堤有海鸥停驻。",
	})
	if projDoc["ok"] != true {
		t.Fatalf("create project failed: %+v", projDoc)
	}
	projData, _ := projDoc["data"].(map[string]any)
	projObj, _ := projData["project"].(map[string]any)
	projID, _ := projObj["artifact_id"].(string)
	if projID == "" {
		projID, _ = projData["artifact_id"].(string)
	}
	headVer, _ := projObj["head_version_id"].(string)
	if headVer == "" {
		headVer, _ = projData["version_id"].(string)
	}
	if projID == "" {
		t.Fatalf("missing artifact_id from created project: %+v", projDoc)
	}

	// Fire 8 rapid keep-alive GET /api/v05/project requests (previously triggered double HTTP responses!)
	var totalProjRead time.Duration
	for i := 0; i < 8; i++ {
		gotProj, d := doGetJSON("/api/v05/project?id=" + url.QueryEscape(projID))
		totalProjRead += d
		if gotProj["ok"] != true {
			t.Fatalf("GET /api/v05/project iter %d failed: %+v", i, gotProj)
		}
	}
	time.Sleep(150 * time.Millisecond)
	if strings.Contains(logBuf.String(), "Unsolicited response received on idle HTTP channel") {
		t.Fatalf("REGRESSION: detected unsolicited duplicate HTTP response in transport log:\n%s", logBuf.String())
	}

	commitDoc, _ := doPostJSON("/api/v05/project/commit", map[string]any{
		"id":            projID,
		"content":       "第二版：傍晚涨潮时分，便利店门口亮起了暖灯。",
		"expected_head": headVer,
	})
	if commitDoc["ok"] != true {
		t.Fatalf("project commit failed: %+v", commitDoc)
	}
	versDoc, _ := doGetJSON("/api/v05/project/versions?id=" + url.QueryEscape(projID))
	if versDoc["ok"] != true {
		t.Fatalf("project versions failed: %+v", versDoc)
	}
	if headVer != "" {
		verCmp, _ := doGetJSON("/api/v05/project/version?id=" + url.QueryEscape(projID) + "&vid=" + url.QueryEscape(headVer))
		if verCmp["ok"] != true {
			t.Fatalf("project version compare failed: %+v", verCmp)
		}
	}
	t.Logf("[5] Notes & Projects verified (stale-CSRF auto-recovered in %dms; create=%dms; 8x keep-alive project GET avg=%dms; 0 unsolicited HTTP errors)",
		noteDur.Milliseconds(), projDur.Milliseconds(), (totalProjRead / 8).Milliseconds())

	// ── 6. Shop, Album PNG, Co-Reading Auto-Bind, Contact & Research ─
	if shopMap, ok := ovWarm["shop"].(map[string]any); ok {
		if shopData, ok := shopMap["data"].(map[string]any); ok {
			if items, ok := shopData["items"].([]any); ok && len(items) > 0 {
				if firstItem, ok := items[0].(map[string]any); ok {
					if cid, _ := firstItem["catalog_item_id"].(string); cid != "" {
						buyDoc, buyDur := doPostJSON("/api/v05/shop/buy", map[string]any{
							"channel":         "online",
							"catalog_item_id": cid,
						})
						if buyDoc["ok"] != true {
							t.Fatalf("shop buy %s failed: %+v", cid, buyDoc)
						}
						t.Logf("[6a] Online shop purchase (%s) succeeded in %dms", cid, buyDur.Milliseconds())
					}
				}
			}
		}
	}

	// Valid 1x1 transparent PNG
	onePxPNG := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	albDoc, _ := doPostJSON("/api/v05/album/import", map[string]any{
		"caption":      "黄昏窗景",
		"content_type": "image/png",
		"data":         onePxPNG,
	})
	if albDoc["ok"] != true {
		t.Fatalf("album import failed: %+v", albDoc)
	}
	albData, _ := albDoc["data"].(map[string]any)
	imgObj, _ := albData["image"].(map[string]any)
	imgID, _ := imgObj["artifact_id"].(string)
	if imgID == "" {
		imgID, _ = albData["artifact_id"].(string)
	}
	if imgID == "" {
		t.Fatalf("missing image artifact_id from album import: %+v", albDoc)
	}
	imgReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v05/album/image?id="+url.QueryEscape(imgID), nil)
	imgReq.AddCookie(sessCookie)
	imgResp, err := apiClient.Do(imgReq)
	if err != nil {
		t.Fatalf("GET album image err: %v", err)
	}
	imgBytes, _ := io.ReadAll(imgResp.Body)
	_ = imgResp.Body.Close()
	if imgResp.StatusCode != http.StatusOK || len(imgBytes) < 8 || string(imgBytes[1:4]) != "PNG" {
		t.Fatalf("invalid binary PNG from /api/v05/album/image: status=%d len=%d", imgResp.StatusCode, len(imgBytes))
	}

	// Co-reading auto-bind (restarts nyairo_day transparently and binds Supply artifact)
	readBindDoc, readBindDur := doPostJSON("/api/v05/reading/material", map[string]any{
		"title":   "海边小镇风物志",
		"content": "第一章：清晨的渔港与面包房香气。\n\n第二章：午后书店靠窗的木桌。",
	})
	if readBindDoc["ok"] != true {
		t.Fatalf("co-reading auto-bind failed: %+v", readBindDoc)
	}
	readPageDoc, _ := doGetJSON("/api/v05/reading?page=1")
	if readPageDoc["ok"] != true {
		t.Fatalf("GET /api/v05/reading?page=1 failed: %+v", readPageDoc)
	}
	if rData, ok := readPageDoc["data"].(map[string]any); ok {
		srcRev, _ := rData["source_revision"].(string)
		privHead, _ := rData["private_head"].(string)
		if srcRev != "" {
			posDoc, _ := doPostJSON("/api/v05/reading/position", map[string]any{
				"page":            1,
				"source_revision": srcRev,
				"expected_head":   privHead,
			})
			if posDoc["ok"] != true {
				t.Fatalf("reading position save failed: %+v", posDoc)
			}
			// Omit expected_head to also verify auto-head resolution in /api/v05/reading/annotation
			annDoc, _ := doPostJSON("/api/v05/reading/annotation", map[string]any{
				"kind":            "note",
				"page":            1,
				"source_revision": srcRev,
				"title":           "第一页感想",
				"body":            "清晨面包房的香气写得很细腻。",
			})
			if annDoc["ok"] != true {
				t.Fatalf("reading annotation save failed: %+v", annDoc)
			}
		}
	}

	// Contact message + Research material + Research topic
	contactDoc, _ := doPostJSON("/api/v05/contact", map[string]any{
		"event_kind": "LOCAL_MESSAGE",
		"text":       "今晚回来一起看书呀。",
	})
	if contactDoc["ok"] != true {
		t.Fatalf("POST /api/v05/contact failed: %+v", contactDoc)
	}
	matDoc, _ := doPostJSON("/api/v05/material/import", map[string]any{
		"title":       "潮汐时刻记录",
		"text":        "凪浦湾每日两次满潮，傍晚六点海风最轻。",
		"source_kind": "user_supplied",
	})
	if matDoc["ok"] != true {
		t.Fatalf("POST /api/v05/material/import failed: %+v", matDoc)
	}
	matData, _ := matDoc["data"].(map[string]any)
	matObj, _ := matData["material"].(map[string]any)
	if matObj == nil {
		matObj, _ = matData["artifact"].(map[string]any)
	}
	matID, _ := matObj["artifact_id"].(string)
	if matID == "" {
		matID, _ = matData["artifact_id"].(string)
	}
	matVer, _ := matObj["head_version_id"].(string)
	if matVer == "" {
		matVer, _ = matObj["version_id"].(string)
	}
	if matVer == "" {
		matVer, _ = matData["version_id"].(string)
	}
	if matVer == "" {
		matVer, _ = matData["head_version_id"].(string)
	}
	if matID != "" && matVer != "" {
		resDoc, _ := doPostJSON("/api/v05/research", map[string]any{
			"question": "傍晚几点最适合去海堤散步？",
			"title":    "散步时间小考",
			"source_refs": []map[string]string{
				{"artifact_id": matID, "source_revision": matVer},
			},
		})
		if resDoc["ok"] != true {
			t.Fatalf("POST /api/v05/research failed: %+v", resDoc)
		}
	}
	socDoc, socDur := doGetJSON("/api/v05/social")
	insDoc, insDur := doGetJSON("/api/v05/memory/insights")
	if socDoc["ok"] != true || insDoc["ok"] != true {
		t.Fatalf("social/insights failed")
	}
	t.Logf("[6b] Album PNG, Co-reading auto-bind (%dms), Contact, Material+Research, Social (%dms), Memory Insights (%dms) all OK",
		readBindDur.Milliseconds(), socDur.Milliseconds(), insDur.Milliseconds())

	// ── 7. Real Bounded Autonomous Living Window (AG-1 + Mock LLM) ───
	winStartDoc, _ := doPostJSON("/api/v05/living/control", map[string]any{
		"action":           "window",
		"duration_seconds": 15,
		"max_new_requests": 2,
	})
	if winStartDoc["ok"] != true {
		t.Fatalf("living window start failed: %+v", winStartDoc)
	}
	var lastCtrl map[string]any
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(1200 * time.Millisecond)
		cDoc, _ := doGetJSON("/api/v05/living/control")
		lastCtrl = cDoc
		if busy, _ := cDoc["window_busy"].(bool); !busy {
			break
		}
	}
	if busy, _ := lastCtrl["window_busy"].(bool); busy {
		t.Fatalf("living window did not finish within timeout: %+v", lastCtrl)
	}
	livMap, _ := lastCtrl["living"].(map[string]any)
	livData, _ := livMap["data"].(map[string]any)
	runMap, _ := livData["run"].(map[string]any)
	capMap, _ := runMap["capacity"].(map[string]any)
	if capMap == nil {
		capMap, _ = livData["capacity"].(map[string]any)
	}
	funcCap, _ := capMap["function_cap"].(float64)
	if int(funcCap) != 96 {
		t.Fatalf("expected living daily function_cap=96, got %v (living=%+v)", funcCap, livData)
	}

	mockHealthResp, err := apiClient.Get("http://127.0.0.1:18999/health")
	if err != nil {
		t.Fatalf("mock OpenAI health check failed: %v", err)
	}
	var mockHealth map[string]any
	_ = json.NewDecoder(mockHealthResp.Body).Decode(&mockHealth)
	_ = mockHealthResp.Body.Close()
	mockStats, _ := mockHealth["stats"].(map[string]any)
	mockCalls, _ := mockStats["calls"].(float64)
	staySeen, _ := mockStats["stay_seen"].([]any)
	if mockCalls < 1 || len(staySeen) < 1 {
		t.Fatalf("expected real AG-1 calls with world/stay candidates in prompt, got stats=%+v last_window=%+v",
			mockStats, lastCtrl["last_window"])
	}
	t.Logf("[7] Autonomous living window OK: cap=96, mock_llm_calls=%.0f, stay_activities_in_prompt=%v", mockCalls, staySeen)

	// ── 8. Built-in World Editor + Path Confinement Security ─────────
	openFalse := false
	edOpenDoc, edOpenDur := doPostJSON("/api/v05/world-editor/open", map[string]any{
		"open_browser": openFalse,
	})
	if edOpenDoc["ok"] != true {
		t.Fatalf("world-editor open failed: %+v", edOpenDoc)
	}
	firstPlaceID := "home"
	if len(locs) > 0 {
		if lm, ok := locs[0].(map[string]any); ok {
			if pid, _ := lm["location_id"].(string); pid != "" {
				firstPlaceID = pid
			}
		}
	}
	callEditorPerception := func(pkgDir string) (int, string) {
		b, _ := json.Marshal(map[string]any{
			"package_dir": pkgDir,
			"place_id":    firstPlaceID,
		})
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/nyairo/perception", cfg.EditorPort), bytes.NewReader(b))
		req.Host = fmt.Sprintf("127.0.0.1:%d", cfg.EditorPort)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nyairo-Editor", "1")
		r, err := apiClient.Do(req)
		if err != nil {
			t.Fatalf("editor perception call failed: %v", err)
		}
		defer r.Body.Close()
		rb, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(rb)
	}
	okCode, okBody := callEditorPerception(cfg.DayRoot + "/world-package")
	if okCode != http.StatusOK {
		t.Fatalf("expected 200 for allowed DayRoot/world-package in editor perception, got %d: %s", okCode, okBody)
	}
	denyCode, denyBody := callEditorPerception("/etc")
	if denyCode != http.StatusForbidden || !strings.Contains(denyBody, "PATH_FORBIDDEN") {
		t.Fatalf("expected 403 PATH_FORBIDDEN for /etc in editor perception, got %d: %s", denyCode, denyBody)
	}
	t.Logf("[8] World Editor launched in %dms: allowed DayRoot/world-package=200 OK, /etc=403 PATH_FORBIDDEN", edOpenDur.Milliseconds())

	// ── 9. Config Save (Binding Preservation) + Real Hermes Talk + M0 ─
	saveCfgDoc, _ := doPostJSON("/api/config", map[string]any{
		"model": map[string]any{
			"model":    "mock-v06",
			"provider": "custom",
			"base_url": "http://127.0.0.1:18999/v1",
		},
		"chiyo": map[string]any{
			"owner":            "local-owner",
			"memory":           true,
			"life":             true,
			"cognition_shadow": true,
		},
	})
	if saveCfgDoc["ok"] != true {
		t.Fatalf("POST /api/config failed: %+v", saveCfgDoc)
	}
	gotCfgDoc, _ := doGetJSON("/api/config")
	chiyoMap, _ := gotCfgDoc["chiyo"].(map[string]any)
	bindingsMap, _ := chiyoMap["gateway_bindings"].(map[string]any)
	for _, plat := range []string{"api_server", "weixin", "qqbot", "telegram"} {
		arr, _ := bindingsMap[plat].([]any)
		if len(arr) == 0 {
			t.Fatalf("REGRESSION: channel binding %q wiped after POST /api/config! bindings=%+v", plat, bindingsMap)
		}
	}

	// Wait for Supervisor (triggered by POST /api/config Reconfigure) to bring Hermes gateway ready on 18642
	gwDeadline := time.Now().Add(45 * time.Second)
	gwReady := false
	for time.Now().Before(gwDeadline) {
		supDoc, _ := doGetJSON("/api/sup/status")
		svcs, _ := supDoc["services"].([]any)
		for _, s := range svcs {
			sm, _ := s.(map[string]any)
			if sm["name"] == "gateway" && sm["status"] == "ready" {
				gwReady = true
				break
			}
		}
		if gwReady {
			break
		}
		time.Sleep(800 * time.Millisecond)
	}
	if !gwReady {
		supDoc, _ := doGetJSON("/api/sup/status")
		t.Fatalf("Hermes gateway did not reach ready on port %d: %+v", cfg.Port, supDoc)
	}

	// Real /api/talk conversation through Hermes gateway -> Chiyo plugin -> Mock OpenAI -> M0 evidence!
	talkDoc, talkColdDur := doPostJSON("/api/talk", map[string]any{
		"text": "千代，你现在在房间里做什么呀？",
	})
	if talkDoc["ok"] != true || strings.TrimSpace(fmt.Sprint(talkDoc["output"])) == "" {
		gwLog, _ := os.ReadFile(supLogDir + "/gateway.log")
		t.Fatalf("POST /api/talk (cold) failed: %+v\ngateway.log tail:\n%s", talkDoc, truncate(string(gwLog), 2500))
	}
	talkWarmDoc, talkWarmDur := doPostJSON("/api/talk", map[string]any{
		"text": "那本书好看吗？",
	})
	if talkWarmDoc["ok"] != true || strings.TrimSpace(fmt.Sprint(talkWarmDoc["output"])) == "" {
		t.Fatalf("POST /api/talk (warm) failed: %+v", talkWarmDoc)
	}

	// Verify M0 evidence written & test /api/v05/memory/control correction
	var evItems []any
	for i := 0; i < 10; i++ {
		evDoc, _ := doGetJSON("/api/evidence?limit=20")
		evItems, _ = evDoc["items"].([]any)
		if len(evItems) > 0 {
			break
		}
		time.Sleep(400 * time.Millisecond)
	}
	if len(evItems) == 0 {
		t.Fatalf("expected M0 evidence items after real /api/talk, got 0")
	}
	firstEv, _ := evItems[0].(map[string]any)
	evID, _ := firstEv["id"].(string)
	if evID != "" {
		mcDoc, _ := doPostJSON("/api/v05/memory/control", map[string]any{
			"action":   "correct",
			"event_id": evID,
			"text":     "千代，你刚才在书桌前看书呢。",
		})
		if mcDoc["ok"] != true {
			t.Fatalf("POST /api/v05/memory/control correct failed: %+v", mcDoc)
		}
	}

	// Final transport cleanliness assertion across the entire full-stack run
	if strings.Contains(logBuf.String(), "Unsolicited response received on idle HTTP channel") {
		t.Fatalf("detected Unsolicited response in HTTP log at end of run:\n%s", logBuf.String())
	}
	t.Logf("[9] Config bindings preserved (weixin/qqbot/telegram/api_server) + Real Hermes /api/talk (cold=%dms, warm=%dms, reply=%q) + M0 evidence (%d items) + Memory Control all OK!",
		talkColdDur.Milliseconds(), talkWarmDur.Milliseconds(), talkWarmDoc["output"], len(evItems))
}
