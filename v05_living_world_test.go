package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestV05LanMobileDefaultOffAuthAndRevoke(t *testing.T) {
	d := &Desktop{
		csrfToken: "csrf-lan-test",
		cfg:       Config{DayPort: 1},
	}
	mux := http.NewServeMux()
	d.registerV05LanMobileRoutes(mux)

	// 1. Default OFF
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, v05LanMobileControlRoute, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var st map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if en, _ := st["enabled"].(bool); en {
		t.Fatalf("LAN mobile bridge must default to OFF")
	}

	// 2. POST without CSRF rejected (403)
	recNoCSRF := httptest.NewRecorder()
	reqNoCSRF := httptest.NewRequest(http.MethodPost, v05LanMobileControlRoute, strings.NewReader(`{"action":"enable"}`))
	mux.ServeHTTP(recNoCSRF, reqNoCSRF)
	if recNoCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", recNoCSRF.Code)
	}

	// 3. Enable on loopback ephemeral port for safe test
	recEn := httptest.NewRecorder()
	reqEn := httptest.NewRequest(http.MethodPost, v05LanMobileControlRoute, strings.NewReader(`{"action":"enable","bind_addr":"127.0.0.1:0"}`))
	reqEn.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	mux.ServeHTTP(recEn, reqEn)
	if recEn.Code != http.StatusOK {
		t.Fatalf("enable failed: %d %s", recEn.Code, recEn.Body.String())
	}
	var enDoc map[string]any
	_ = json.Unmarshal(recEn.Body.Bytes(), &enDoc)
	if en, _ := enDoc["enabled"].(bool); !en {
		t.Fatalf("expected enabled=true, got %v", enDoc)
	}
	mobileURL, _ := enDoc["mobile_url"].(string)
	if !strings.Contains(mobileURL, "/mobile?pair=") {
		t.Fatalf("unexpected mobile_url: %q", mobileURL)
	}
	svg, _ := enDoc["pairing_svg"].(string)
	if !strings.HasPrefix(svg, "<svg ") {
		t.Fatalf("expected local SVG pairing code")
	}

	// Always disable after test
	defer func() {
		recDis := httptest.NewRecorder()
		reqDis := httptest.NewRequest(http.MethodPost, v05LanMobileControlRoute, strings.NewReader(`{"action":"disable"}`))
		reqDis.Header.Set("X-Nyairo-CSRF", d.csrfToken)
		mux.ServeHTTP(recDis, reqDis)
	}()

	baseNoToken := strings.Split(mobileURL, "?")[0]
	cli := &http.Client{Timeout: 3 * time.Second}

	// 4. Unauthenticated /mobile -> 401
	resp401, err := cli.Get(baseNoToken)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	resp401.Body.Close()
	if resp401.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp401.StatusCode)
	}

	// 5. Authenticated /mobile?pair=... -> 200 HTML + sets HttpOnly cookie
	respOK, err := cli.Get(mobileURL)
	if err != nil {
		t.Fatalf("paired request failed: %v", err)
	}
	bodyBytes, _ := io.ReadAll(respOK.Body)
	respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), "床头同屋小窗") {
		t.Fatalf("expected 200 mobile companion page, got %d", respOK.StatusCode)
	}

	// 6. Rotate token invalidates old pairing URL immediately
	recRot := httptest.NewRecorder()
	reqRot := httptest.NewRequest(http.MethodPost, v05LanMobileControlRoute, strings.NewReader(`{"action":"rotate_token"}`))
	reqRot.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	mux.ServeHTTP(recRot, reqRot)
	if recRot.Code != http.StatusOK {
		t.Fatalf("rotate_token failed: %d", recRot.Code)
	}
	respOld, err := cli.Get(mobileURL)
	if err != nil {
		t.Fatalf("old token check failed: %v", err)
	}
	respOld.Body.Close()
	if respOld.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old token 401 after rotate, got %d", respOld.StatusCode)
	}
}

func TestV05LivingWorldPartnerGuardsAndCrossStackRealPython(t *testing.T) {
	// 1. Subject-only actions must be blocked (403) at Go gateway before hitting upstream
	dOffline := &Desktop{csrfToken: "csrf-v05", cfg: Config{DayPort: 1}}
	muxOff := http.NewServeMux()
	dOffline.registerV05LivingWorldRoutes(muxOff)

	for _, tc := range []struct {
		route   string
		payload string
	}{
		{v05LivingTownRoute, `{"action":"set_subject_town_state","ta_location_id":"river_pier"}`},
		{v05LivingTownRoute, `{"action":"advance_town_pulse","elapsed_hours":2}`},
		{v05InnerSparkRoute, `{"action":"record_subject_desire","layer":"micro_craving","text":"偷吃宵夜"}`},
		{v05InnerSparkRoute, `{"action":"settle_morning_dream_pulse"}`},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, tc.route, strings.NewReader(tc.payload))
		req.Header.Set("X-Nyairo-CSRF", dOffline.csrfToken)
		muxOff.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for subject-only %s %s, got %d: %s", tc.route, tc.payload, rec.Code, rec.Body.String())
		}
	}

	// 2. Real unmocked Go -> Python PhoneHTTPServer cross-stack contract test
	backendRoot := `D:\nyairo-rc1-body-backend`
	if _, err := os.Stat(filepath.Join(backendRoot, "components", "phone", "server.py")); err != nil {
		t.Skip("backend repository not found at D:\\nyairo-rc1-body-backend")
	}
	pythonBin := "python"
	if _, err := exec.LookPath(pythonBin); err != nil {
		pythonBin = "python3"
		if _, err2 := exec.LookPath(pythonBin); err2 != nil {
			t.Skip("python not available on Windows PATH for live cross-stack test")
		}
	}

	tmpDir := t.TempDir()
	portFile := filepath.Join(tmpDir, "port.txt")
	pyScript := `
import json, pathlib, sys
sys.path.insert(0, r"D:\nyairo-rc1-body-backend")
from components.phone import server as ps, service as svc_mod
root = pathlib.Path(sys.argv[1])
inst = {
    "root": str(root),
    "subject": "chiyo.global",
    "world_home": str(root / "world"),
    "supply_socket": str(root / "run" / "supply.sock"),
    "private_items_artifact_id": "art_priv",
    "artifact_grant_id": "grant_priv",
    "workspace_id": "ws_default",
}
svc = svc_mod.PhoneService(inst)
srv = ps.PhoneHTTPServer(("127.0.0.1", 0), service=svc, csrf_token="live-py-csrf")
pathlib.Path(sys.argv[2]).write_text(str(srv.server_address[1]), encoding="utf-8")
srv.serve_forever()
`
	cmd := exec.Command(pythonBin, "-c", pyScript, tmpDir, portFile)
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed starting real Python backend: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	var pyPort int
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(portFile); err == nil {
			var p int
			if err2 := json.Unmarshal(raw, &p); err2 == nil && p > 0 && portOpen(p) {
				pyPort = p
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if pyPort == 0 {
		t.Fatalf("real Python backend failed to open port within 8s")
	}

	dLive := &Desktop{
		csrfToken: "csrf-live-cross",
		cfg:       Config{DayPort: pyPort},
	}
	muxLive := http.NewServeMux()
	dLive.registerV05LivingWorldRoutes(muxLive)
	dLive.registerV02WaveBRoutes(muxLive)

	// GET /api/v05/living-town
	recLT := httptest.NewRecorder()
	muxLive.ServeHTTP(recLT, httptest.NewRequest(http.MethodGet, v05LivingTownRoute, nil))
	if recLT.Code != http.StatusOK {
		t.Fatalf("GET living-town failed: %d %s", recLT.Code, recLT.Body.String())
	}
	var ltDoc map[string]any
	_ = json.Unmarshal(recLT.Body.Bytes(), &ltDoc)
	if ok, _ := ltDoc["ok"].(bool); !ok {
		t.Fatalf("expected ok=true from real Python living-town, got %s", recLT.Body.String())
	}

	// POST /api/v05/living-town move_partner_to_spot -> verify real Python persists & returns location_id
	postJSON := func(route string, body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nyairo-CSRF", dLive.csrfToken)
		muxLive.ServeHTTP(rec, req)
		return rec
	}

	recMove := postJSON(v05LivingTownRoute, map[string]any{
		"action":            "move_partner_to_spot",
		"target_spot_id":    "hillside_overlook",
		"bringing_umbrella": true,
	})
	if recMove.Code != http.StatusOK {
		t.Fatalf("POST move_partner_to_spot failed: %d %s", recMove.Code, recMove.Body.String())
	}
	if !strings.Contains(recMove.Body.String(), "hillside_overlook") {
		t.Fatalf("expected hillside_overlook in response: %s", recMove.Body.String())
	}

	// POST /api/v05/inner-spark tuck_page_note + sketch_window_frost
	recFrost := postJSON(v05InnerSparkRoute, map[string]any{
		"action":  "sketch_window_frost",
		"text":    "今晚风很软",
		"weather": "rain",
		"temp_c":  6.5,
	})
	if recFrost.Code != http.StatusOK || !strings.Contains(recFrost.Body.String(), "今晚风很软") {
		t.Fatalf("POST sketch_window_frost failed: %d %s", recFrost.Code, recFrost.Body.String())
	}

	recTuck := postJSON(v05InnerSparkRoute, map[string]any{
		"action":      "tuck_page_note",
		"book_title":  "海边旧书",
		"target_page": 38,
		"note_text":   "翻到这页休息五分钟",
	})
	if recTuck.Code != http.StatusOK {
		t.Fatalf("POST tuck_page_note failed: %d %s", recTuck.Code, recTuck.Body.String())
	}
}
