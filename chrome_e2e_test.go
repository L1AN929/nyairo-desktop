package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRealChromeFullStackUI(t *testing.T) {
	if os.Getenv("NYAIRO_CHROME_E2E") != "1" {
		t.Skip("skipping real Headless Chrome full-stack UI E2E (set NYAIRO_CHROME_E2E=1 to run)")
	}
	helperWinPath := strings.TrimSpace(os.Getenv("NYAIRO_CHROME_E2E_HELPER"))
	auditMjsPath := strings.TrimSpace(os.Getenv("NYAIRO_CHROME_E2E_MJS"))
	if helperWinPath == "" || auditMjsPath == "" {
		t.Fatal("NYAIRO_CHROME_E2E_HELPER and NYAIRO_CHROME_E2E_MJS must be set")
	}
	nodeExe := strings.TrimSpace(os.Getenv("NYAIRO_NODE_EXE"))
	if nodeExe == "" {
		nodeExe = `D:\RUANJIAN\node.exe`
	}

	tempLocalAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tempLocalAppData)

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

	t0 := time.Now()
	setupOut := runHelper("setup")
	t.Logf("[0] WSL sandbox setup ready in %dms: %s", time.Since(t0).Milliseconds(), setupOut)

	envInt := func(key string, def int) int {
		if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
			var v int
			if _, err := fmt.Sscanf(raw, "%d", &v); err == nil && v > 0 {
				return v
			}
		}
		return def
	}
	sandbox := strings.TrimSpace(os.Getenv("NYAIRO_E2E_SANDBOX"))
	if sandbox == "" {
		sandbox = "/tmp/nyairo-chrome-e2e"
	}

	cfg := Config{
		Distro:           distro,
		Root:             "/root/nyairo-v051",
		Profile:          sandbox + "/profile",
		Port:             envInt("NYAIRO_E2E_PORT", 18652),
		DayRoot:          sandbox + "/day",
		DayPort:          envInt("NYAIRO_E2E_DAY_PORT", 13841),
		EditorPort:       envInt("NYAIRO_E2E_EDITOR_PORT", 18776),
		CloseToTray:      false,
		AutoStartGateway: false,
	}
	cfgDir := filepath.Join(tempLocalAppData, "nyairo")
	_ = os.MkdirAll(cfgDir, 0o700)
	if rawCfg, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(cfgDir, "config.json"), rawCfg, 0o600)
	}

	sup := NewSupervisor(cfg, t.TempDir())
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

	_, _ = gWorker.Exec(cfg, "pass", 15*time.Second)

	dayStart := time.Now()
	ensureV05Runtime(cfg, t.Logf)
	if !portOpen(cfg.DayPort) {
		t.Fatalf("nyairo_day failed to start on 127.0.0.1:%d", cfg.DayPort)
	}
	t.Logf("[1] Real nyairo_day (nagiura + lived_needs + room_living) ready on :%d in %dms",
		cfg.DayPort, time.Since(dayStart).Milliseconds())

	addr, err := desk.Listen()
	if err != nil {
		t.Fatalf("desk.Listen failed: %v", err)
	}
	bootURL := desk.BootURL()
	t.Logf("[2] Real Desktop mux listening at http://%s — launching Headless Chrome CDP click-through...", addr)

	chromeStart := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	auditCmd := exec.CommandContext(ctx, nodeExe, auditMjsPath, bootURL, fmt.Sprintf("%d", cfg.EditorPort), sandbox, fmt.Sprintf("%d", cfg.DayPort))
	auditOut, err := auditCmd.CombinedOutput()
	t.Logf("[3] Chrome CDP output (%dms):\n%s", time.Since(chromeStart).Milliseconds(), string(auditOut))
	if err != nil {
		t.Fatalf("Real Headless Chrome CDP audit FAILED: %v", err)
	}

	if strings.Contains(logBuf.String(), "Unsolicited response received on idle HTTP channel") {
		t.Fatalf("detected Unsolicited response on idle HTTP channel:\n%s", logBuf.String())
	}
}
