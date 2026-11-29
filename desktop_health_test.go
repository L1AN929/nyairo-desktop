package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fetchWithSession boots the local session cookie and performs one GET.
func fetchWithSession(t *testing.T, d *Desktop, addr, path string) (int, map[string]any) {
	t.Helper()
	noRedirect := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	bootResp, err := noRedirect.Get(d.BootURL())
	if err != nil {
		t.Fatalf("GET BootURL: %v", err)
	}
	_ = bootResp.Body.Close()
	var cookie *http.Cookie
	for _, ck := range bootResp.Cookies() {
		if ck.Name == "nyairo_session" {
			cookie = ck
		}
	}
	if cookie == nil {
		t.Fatalf("expected session cookie from boot")
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
	req.AddCookie(cookie)
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); _ = resp.Body.Close() }()
	var doc map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&doc)
	return resp.StatusCode, doc
}

func TestBodyHealthProxyPassesTheRealView(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/phone/body/health" {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":            true,
			"status":        "applied",
			"health_status": "ACUTE_ILLNESS",
			"capacity": map[string]any{
				"index": 0.35, "candidate_cap": 4, "creative_block": true,
				"max_plan_steps": 2, "state": "LIMITED",
			},
			"energy": map[string]any{"fatigue_band": "high", "range": []int{5, 20}},
		})
	}))
	defer phoneSrv.Close()

	cfg := defaultConfig()
	cfg.Profile = t.TempDir()
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port

	d := NewDesktop(cfg, nil)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	defer func() { _ = d.srv.Close() }()

	code, doc := fetchWithSession(t, d, addr, "/api/health")
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if doc["health_status"] != "ACUTE_ILLNESS" {
		t.Fatalf("expected the real health status to pass through, got %+v", doc)
	}
	capDoc, _ := doc["capacity"].(map[string]any)
	if capDoc == nil || capDoc["creative_block"] != true {
		t.Fatalf("expected creative_block to pass through, got %+v", doc["capacity"])
	}
}

func TestBodyHealthProxySaysUnavailableWhenTheDayServiceIsDown(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfg := defaultConfig()
	cfg.Profile = t.TempDir()
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = deadPort

	d := NewDesktop(cfg, nil)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	defer func() { _ = d.srv.Close() }()

	code, doc := fetchWithSession(t, d, addr, "/api/health")
	if code != http.StatusOK {
		t.Fatalf("expected 200 with an honest unavailable body, got %d", code)
	}
	if doc["available"] != false || doc["ok"] != false {
		t.Fatalf("expected available:false when the day service is down, got %+v", doc)
	}
}
