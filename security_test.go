package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSecureDesktopMuxBoundaries(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	cfg := defaultConfig()
	sup := NewSupervisor(cfg, t.TempDir())
	d := NewDesktop(cfg, sup)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	defer func() {
		if d.srv != nil {
			_ = d.srv.Close()
		}
	}()

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. 未授权直接请求本机接口必须 403
	resp, err := client.Get("http://" + addr + "/api/version")
	if err != nil {
		t.Fatalf("unauth GET error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauth GET, got %d", resp.StatusCode)
	}

	// 2. DNS Rebinding（伪造 Host）必须 403
	reqHost, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/__nyairo_boot?t="+d.bootToken, nil)
	reqHost.Host = "rebind.attacker.invalid"
	respHost, err := client.Do(reqHost)
	if err != nil {
		t.Fatalf("host check error: %v", err)
	}
	respHost.Body.Close()
	if respHost.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for mismatched Host, got %d", respHost.StatusCode)
	}

	// 3. 本机跨端口请求（Sec-Fetch-Site: same-site 或 Origin 端口不同）必须 403
	reqCrossPort, _ := http.NewRequest(http.MethodGet, d.BootURL(), nil)
	reqCrossPort.Header.Set("Sec-Fetch-Site", "same-site")
	respCP, err := client.Do(reqCrossPort)
	if err != nil {
		t.Fatalf("cross-port check error: %v", err)
	}
	respCP.Body.Close()
	if respCP.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site=same-site, got %d", respCP.StatusCode)
	}

	// 4. 正确一次性引导令牌签发 HttpOnly + SameSite=Strict Cookie 并 302 跳转 /
	respBoot, err := client.Get(d.BootURL())
	if err != nil {
		t.Fatalf("boot error: %v", err)
	}
	respBoot.Body.Close()
	if respBoot.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 from boot, got %d", respBoot.StatusCode)
	}
	var sessCookie *http.Cookie
	for _, ck := range respBoot.Cookies() {
		if ck.Name == "nyairo_session" {
			sessCookie = ck
		}
	}
	if sessCookie == nil || !sessCookie.HttpOnly || sessCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict nyairo_session cookie, got %+v", sessCookie)
	}

	// 5. 携带会话 Cookie 读取首页应包含注入的 nyairo-csrf meta 与 CSP
	reqHome, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/", nil)
	reqHome.AddCookie(sessCookie)
	respHome, err := client.Do(reqHome)
	if err != nil {
		t.Fatalf("home GET error: %v", err)
	}
	var homeBuf bytes.Buffer
	_, _ = homeBuf.ReadFrom(respHome.Body)
	respHome.Body.Close()
	if respHome.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on authed /, got %d", respHome.StatusCode)
	}
	if !strings.Contains(homeBuf.String(), `<meta name="nyairo-csrf" content="`+d.csrfToken+`">`) {
		t.Fatalf("expected injected CSRF meta tag in index.html")
	}
	if !strings.Contains(respHome.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("expected CSP header on index.html")
	}

	// 6. 携带会话 Cookie 但缺少 X-Nyairo-CSRF 的 POST 请求必须 403
	reqNoCSRF, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/config", strings.NewReader(`{}`))
	reqNoCSRF.AddCookie(sessCookie)
	reqNoCSRF.Header.Set("Content-Type", "application/json")
	respNoCSRF, err := client.Do(reqNoCSRF)
	if err != nil {
		t.Fatalf("no-csrf POST error: %v", err)
	}
	respNoCSRF.Body.Close()
	if respNoCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for POST without CSRF token, got %d", respNoCSRF.StatusCode)
	}

	// 7. 同时携带会话 Cookie + X-Nyairo-CSRF 但传入非法路径（含 ..）应被路径校验拦截而非越权落盘
	reqBadPath, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/config",
		strings.NewReader(`{"paths":{"distro":"-oProxyCommand=bad","root":"/root/../tmp/x","profile":"/root/.nyairo"}}`))
	reqBadPath.AddCookie(sessCookie)
	reqBadPath.Header.Set("Content-Type", "application/json")
	reqBadPath.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	respBadPath, err := client.Do(reqBadPath)
	if err != nil {
		t.Fatalf("bad-path POST error: %v", err)
	}
	var bpBuf bytes.Buffer
	_, _ = bpBuf.ReadFrom(respBadPath.Body)
	respBadPath.Body.Close()
	if respBadPath.StatusCode != http.StatusOK || !strings.Contains(bpBuf.String(), `"ok":false`) {
		t.Fatalf("expected validation failure for bad paths, got %d %s", respBadPath.StatusCode, bpBuf.String())
	}
}

func TestPyScriptWithInputEliminatesStringInjection(t *testing.T) {
	tricky := `"+__import__('os').system('id')+"|\n'\\` + "`%s`"
	out := pyScriptWithInput(chWriteScript, map[string]any{
		"cfg":   "/root/.nyairo/config.yaml",
		"plat":  "qqbot",
		"extra": map[string]string{"client_secret": tricky},
	})
	if strings.Contains(out, "system('id')") || strings.Contains(out, "__NYAIRO_B64__") {
		t.Fatalf("raw input leaked into Python source: %s", out)
	}
}

func TestSanitizeFloorplanSVG(t *testing.T) {
	good := `<svg viewBox="0 0 100 100"><g id="room-1"><rect x="4" y="4" width="90" height="90" fill="#223"/><text x="20" y="30">玄关</text></g></svg>`
	cleaned := sanitizeFloorplanSVG(good)
	if !strings.Contains(cleaned, "玄关") || !strings.Contains(cleaned, `class="indoor-svg"`) {
		t.Fatalf("valid SVG unexpectedly stripped: %s", cleaned)
	}

	dirty := `<svg viewBox="0 0 100 100" onload="alert(1)"><script>alert(2)</script><foreignObject><iframe></iframe></foreignObject><rect x="1" y="1" width="10" height="10" onclick="evil()" fill="javascript:alert(3)"/></svg>`
	cleanedDirty := sanitizeFloorplanSVG(dirty)
	low := strings.ToLower(cleanedDirty)
	for _, banned := range []string{"<script", "foreignobject", "onload", "onclick", "javascript:", "<iframe"} {
		if strings.Contains(low, banned) {
			t.Fatalf("SVG sanitizer failed to strip %q: %s", banned, cleanedDirty)
		}
	}

	xxe := `<!DOCTYPE svg [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><svg>&xxe;</svg>`
	if sanitizeFloorplanSVG(xxe) != "" {
		t.Fatalf("expected XXE/DOCTYPE SVG to be rejected completely")
	}
}

func TestUpdaterRequiresHTTPSAndSHA256(t *testing.T) {
	if isAllowedRemoteUpdateURL("http://nyairo.com/update.exe") {
		t.Fatalf("plaintext remote HTTP URL must be rejected")
	}
	if !isAllowedRemoteUpdateURL("https://nyairo.com/downloads/nyairo-0.5.1-setup.exe") {
		t.Fatalf("HTTPS URL must be accepted")
	}

	// 缺少 SHA256 的本地包也必须拒绝
	tmpSrc := filepath.Join(t.TempDir(), "dummy.exe")
	payload := []byte("dummy-installer-bytes")
	_ = os.WriteFile(tmpSrc, payload, 0o600)
	if _, err := DownloadUpdate(UpdateManifest{Version: "0.5.2", URL: tmpSrc, SHA256: ""}, nil); err == nil {
		t.Fatalf("DownloadUpdate must reject manifest with empty SHA256")
	}

	sum := sha256.Sum256(payload)
	gotPath, err := DownloadUpdate(UpdateManifest{
		Version: "0.5.2",
		URL:     tmpSrc,
		SHA256:  hex.EncodeToString(sum[:]),
	}, nil)
	if err != nil {
		t.Fatalf("DownloadUpdate with valid SHA256 failed: %v", err)
	}
	_ = os.Remove(gotPath)

	// 远端明文 HTTP 即使给了 SHA256 也必须拒绝
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	remoteHTTP := strings.Replace(srv.URL, "127.0.0.1", "example.invalid", 1)
	if _, err := DownloadUpdate(UpdateManifest{
		Version: "0.5.2",
		URL:     remoteHTTP,
		SHA256:  hex.EncodeToString(sum[:]),
	}, nil); err == nil {
		t.Fatalf("DownloadUpdate must reject non-loopback plaintext HTTP")
	}
}

func TestUpdateHTTPSRedirectCannotReachPlaintextTarget(t *testing.T) {
	var requests atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(http.StatusOK) }))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/payload", http.StatusFound)
	}))
	defer secure.Close()
	client := newUpdateHTTPClient(3 * time.Second)
	client.Transport = secure.Client().Transport
	_, err := client.Get(secure.URL)
	if err == nil || !strings.Contains(err.Error(), "降级") {
		t.Fatalf("HTTPS downgrade redirect accepted: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("plaintext redirect target received %d requests", requests.Load())
	}
	client = newUpdateHTTPClientWithTransport(3*time.Second, secure.Client().Transport)
	if _, err := fetchManifestWithClient(secure.URL+"/manifest", client); err == nil || !strings.Contains(err.Error(), "降级") {
		t.Fatalf("manifest fetch accepted HTTPS downgrade: %v", err)
	}
	if _, err := downloadUpdateWithClient(UpdateManifest{
		Version: "1.2.3",
		URL:     secure.URL + "/installer",
		SHA256:  strings.Repeat("a", 64),
	}, nil, client); err == nil || !strings.Contains(err.Error(), "降级") {
		t.Fatalf("installer download accepted HTTPS downgrade: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("plaintext redirect target received %d requests through update entry points", requests.Load())
	}
	for _, raw := range []string{"https://user@nyairo.com/manifest", "https://nyairo.com", "http://127.0.0.1:1234/manifest", "http://[::1]:1234/manifest"} {
		want := !strings.Contains(raw, "user@")
		if got := isAllowedRemoteUpdateURL(raw); got != want {
			t.Errorf("isAllowedRemoteUpdateURL(%q)=%v, want %v", raw, got, want)
		}
	}
}

func TestSignedUpdateManifestRejectsTampering(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(t.TempDir(), "latest.json")
	data := []byte(`{"version":"1.2.3","url":"file:///tmp/setup.exe","sha256":"` + strings.Repeat("a", 64) + `"}`)
	if err := os.WriteFile(manifest, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest+".sig", ed25519.Sign(privateKey, data), 0600); err != nil {
		t.Fatal(err)
	}
	keyHex := hex.EncodeToString(publicKey)
	signature, err := os.ReadFile(manifest + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	if err := verifySignedManifest(data, signature, keyHex); err != nil {
		t.Fatalf("valid manifest signature rejected: %v", err)
	}
	if err := os.WriteFile(manifest, append(data, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	tampered, _ := os.ReadFile(manifest)
	if err := verifySignedManifest(tampered, signature, keyHex); err == nil {
		t.Fatal("tampered manifest accepted")
	}
	if err := verifySignedManifest(data, signature, ""); err == nil {
		t.Fatal("remote publisher key omission accepted")
	}
}

func TestUpdateRemoteManifestValidationAndLoopbackDownload(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("signed-loopback-installer")
	sum := sha256.Sum256(payload)
	type signedFixture struct{ data, signature []byte }
	var fixture atomic.Pointer[signedFixture]
	setManifest := func(data, signature []byte) {
		fixture.Store(&signedFixture{data: data, signature: signature})
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write(fixture.Load().data)
		case "/latest.json.sig":
			_, _ = w.Write(fixture.Load().signature)
		case "/setup.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("NYAIRO_UPDATE_MANIFEST", srv.URL+"/latest.json?channel=stable")
	originalKey := updatePublisherKeyHex
	updatePublisherKeyHex = hex.EncodeToString(publicKey)
	t.Cleanup(func() { updatePublisherKeyHex = originalKey })
	valid := UpdateManifest{Version: "v1.2.3-rc1", URL: srv.URL + "/setup.exe", SHA256: hex.EncodeToString(sum[:])}

	t.Run("signed BOM and loopback download", func(t *testing.T) {
		raw, err := json.Marshal(valid)
		if err != nil {
			t.Fatal(err)
		}
		data := append([]byte{0xef, 0xbb, 0xbf}, raw...)
		setManifest(data, ed25519.Sign(privateKey, data))
		st := CheckUpdate("1.0.0")
		if st.Error != "" || !st.Checked || !st.Available || st.URL != valid.URL {
			t.Fatalf("valid signed loopback manifest rejected: %+v", st)
		}
		path, err := DownloadUpdate(UpdateManifest{URL: st.URL, SHA256: st.SHA256}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(path)
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("downloaded payload mismatch: %q, %v", got, err)
		}
	})

	for _, tc := range []struct {
		name   string
		mutate func(*UpdateManifest)
	}{
		{"missing hash", func(m *UpdateManifest) { m.SHA256 = "" }},
		{"invalid hash", func(m *UpdateManifest) { m.SHA256 = strings.Repeat("z", 64) }},
		{"missing version", func(m *UpdateManifest) { m.Version = "" }},
		{"invalid version", func(m *UpdateManifest) { m.Version = "2garbage.0" }},
		{"overflowing version", func(m *UpdateManifest) { m.Version = strings.Repeat("9", 64) }},
		{"empty version component", func(m *UpdateManifest) { m.Version = "2..0" }},
		{"missing URL", func(m *UpdateManifest) { m.URL = "" }},
		{"local file URL", func(m *UpdateManifest) { m.URL = "file:///tmp/setup.exe" }},
		{"remote plaintext URL", func(m *UpdateManifest) { m.URL = "http://example.invalid/setup.exe" }},
		{"credential URL", func(m *UpdateManifest) { m.URL = "https://user@example.invalid/setup.exe" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := valid
			tc.mutate(&m)
			data, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			setManifest(data, ed25519.Sign(privateKey, data))
			st := CheckUpdate("1.0.0")
			if st.Error == "" || st.Checked || st.Available || st.URL != "" || st.SHA256 != "" {
				t.Fatalf("malformed signed manifest exposed as usable: %+v", st)
			}
		})
	}
	for _, raw := range []string{"null", "{}", "[]", "{", `{"version":"2.0.0"} {}`} {
		t.Run("invalid JSON shape "+raw, func(t *testing.T) {
			data := []byte(raw)
			setManifest(data, ed25519.Sign(privateKey, data))
			st := CheckUpdate("1.0.0")
			if st.Error == "" || st.Checked || st.Available {
				t.Fatalf("invalid signed JSON accepted: %+v", st)
			}
		})
	}
	t.Run("tampered remote bytes", func(t *testing.T) {
		data, _ := json.Marshal(valid)
		setManifest(append(data, ' '), ed25519.Sign(privateKey, data))
		st := CheckUpdate("1.0.0")
		if st.Error == "" || st.Available || st.Checked {
			t.Fatalf("tampered remote manifest accepted: %+v", st)
		}
	})
	t.Run("untrusted signatures", func(t *testing.T) {
		_, otherKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(valid)
		for _, signature := range [][]byte{nil, {1}, ed25519.Sign(otherKey, data)} {
			setManifest(data, signature)
			st := CheckUpdate("1.0.0")
			if st.Error == "" || st.Available || st.Checked || st.URL != "" {
				t.Fatalf("untrusted remote signature accepted: %+v", st)
			}
		}
	})
	t.Run("missing key sends no request", func(t *testing.T) {
		updatePublisherKeyHex = ""
		before := requests.Load()
		st := CheckUpdate("1.0.0")
		if st.Error == "" || st.Available || st.Checked || requests.Load() != before {
			t.Fatalf("unsigned loopback source fetched or accepted: %+v, requests %d -> %d", st, before, requests.Load())
		}
	})
	t.Run("offline manifest needs no publisher key", func(t *testing.T) {
		dir := t.TempDir()
		m := valid
		m.URL = filepath.Join(dir, "setup.exe")
		if err := os.WriteFile(m.URL, payload, 0600); err != nil {
			t.Fatal(err)
		}
		if err := writeLocalManifest(dir, m); err != nil {
			t.Fatal(err)
		}
		t.Setenv("NYAIRO_UPDATE_MANIFEST", filepath.Join(dir, "latest.json"))
		before := requests.Load()
		st := CheckUpdate("1.0.0")
		if st.Error != "" || !st.Checked || !st.Available || requests.Load() != before {
			t.Fatalf("offline manifest rejected or fetched over network: %+v", st)
		}
	})
}

func TestUpdateDownloadRejectsIncompleteAndTamperedPayloads(t *testing.T) {
	payload := []byte("verified-installer")
	sum := sha256.Sum256(payload)
	for _, mode := range []string{"tampered", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMP", dir)
			t.Setenv("TEMP", dir)
			t.Setenv("TMPDIR", dir)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "truncated" {
					w.Header().Set("Content-Length", strconv.Itoa(len(payload)+1))
					_, _ = w.Write(payload)
					return
				}
				_, _ = w.Write([]byte("modified-installer"))
			}))
			defer srv.Close()
			path, err := DownloadUpdate(UpdateManifest{URL: srv.URL, SHA256: hex.EncodeToString(sum[:])}, nil)
			if err == nil || path != "" {
				t.Fatalf("unverified installer returned: %q, %v", path, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("rejected download left temporary files: %v, %v", entries, err)
			}
		})
	}
}

func TestWebFSExcludesBackupFiles(t *testing.T) {
	entries, err := webFS.ReadDir("web")
	if err != nil {
		t.Fatalf("webFS.ReadDir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "index.html" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected only index.html embedded in webFS, got %v", names)
	}
}

func TestAllPyScriptsEliminateRawInterpolation(t *testing.T) {
	tricky := `"+__import__('os').system('id')+"|\n'\\` + "`%s`"
	templates := []string{
		chReadScript,
		chWriteScript,
		chWriteTelegramScript,
		wxQRStartScript,
		wxQRPollScript,
		chBindScript,
		modelReadScript,
		modelWriteScript,
		evidenceReadScript,
		historyReadScript,
		memoryStatsReadScript,
		listSessionsScript,
		v05MemoryControlScript,
		v05EditorLaunchScript,
		v05LivingPauseScript,
		v05LivingWindowScript,
		v05ReadingBindScript,
		v05ConsolidatedMemScript,
		v07WorldGenListScript,
		v07WorldGenRunScript,
		v07WorldSwitchProbeScript,
		v07WorldSwitchExecScript,
	}
	for i, tpl := range templates {
		if !strings.Contains(tpl, "__NYAIRO_B64__") {
			t.Fatalf("template #%d missing __NYAIRO_B64__ placeholder", i)
		}
		out := pyScriptWithInput(tpl, map[string]any{
			"cfg":      tricky,
			"prof":     tricky,
			"root":     tricky,
			"day_root": tricky,
			"model":    tricky,
			"api_key":  tricky,
			"sid":      tricky,
			"txt":      tricky,
			"content":  tricky,
		})
		if strings.Contains(out, "system('id')") || strings.Contains(out, "__NYAIRO_B64__") {
			t.Fatalf("template #%d leaked raw input or left placeholder unexpanded", i)
		}
	}
}

func TestBootstrapScriptsIdenticalAndHardened(t *testing.T) {
	distBytes, err := os.ReadFile(filepath.Join("dist", "bootstrap.sh"))
	if err != nil {
		t.Fatalf("read dist/bootstrap.sh failed: %v", err)
	}
	if !bytes.Equal(distBytes, bootstrapScriptEmbedded) {
		t.Fatalf("dist/bootstrap.sh and embedded assets/dist/bootstrap.sh diverged")
	}
	if bytes.Contains(distBytes, []byte("\r\n")) {
		t.Fatalf("bootstrap.sh must use LF line endings for WSL bash")
	}
	src := string(distBytes)
	for _, must := range []string{
		`${HOME:-/root}/nyairo-`,
		`${HOME:-/root}/.nyairo-rc1`,
		`^[0-9a-f]{64}$`,
		`os.path.commonpath([dest, target]) != dest`,
		`ensure_uv`,
	} {
		if !strings.Contains(src, must) {
			t.Fatalf("bootstrap.sh missing required hardening %q", must)
		}
	}
	if strings.Contains(src, `"/root/.local/bin/uv"`) {
		t.Fatalf("bootstrap.sh still contains hardcoded /root/.local/bin/uv")
	}
}

func TestWorldPackageStampDetectsRuleAndSceneEdits(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "world.json"), []byte(`{"id":"nagiura"}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "rules.json"), []byte(`{"v":1}`), 0o600)
	s1 := computeWorldPackageStamp(dir)
	if s1 == "" {
		t.Fatalf("expected non-empty stamp")
	}
	_ = os.WriteFile(filepath.Join(dir, "rules.json"), []byte(`{"v":2,"idle":["DAZE"]}`), 0o600)
	s2 := computeWorldPackageStamp(dir)
	if s1 == s2 {
		t.Fatalf("expected stamp to change when rules.json changes")
	}
}

func TestV07ProactiveQuietHoursAndScriptGate(t *testing.T) {
	if !strings.Contains(v05LivingWindowScript, `WORLD_BODY_INTENT_MUTATION_GATE`) {
		t.Fatalf("v05LivingWindowScript must enable WORLD_BODY_INTENT_MUTATION_GATE=canonical so companion can walk outdoors")
	}
	if !isTimeInQuietWindow(23*60+30, "23:00", "08:00") {
		t.Fatalf("23:30 should be inside 23:00-08:00 quiet window")
	}
	if !isTimeInQuietWindow(6*60+15, "23:00", "08:00") {
		t.Fatalf("06:15 should be inside 23:00-08:00 quiet window")
	}
	if isTimeInQuietWindow(14*60, "23:00", "08:00") {
		t.Fatalf("14:00 should be outside 23:00-08:00 quiet window")
	}

	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := &Desktop{cfg: defaultConfig()}
	d.cfg.DayPort = 1 // offline port for fast offline fallback check
	mux := http.NewServeMux()
	d.registerV07Routes(mux)

	// 1) GET /api/v07/room-display
	reqRoom := httptest.NewRequest(http.MethodGet, "/api/v07/room-display", nil)
	recRoom := httptest.NewRecorder()
	mux.ServeHTTP(recRoom, reqRoom)
	if recRoom.Code != 200 || !strings.Contains(recRoom.Body.String(), `"shelf_items"`) {
		t.Fatalf("unexpected /api/v07/room-display response: %d %s", recRoom.Code, recRoom.Body.String())
	}

	// 2) POST /api/v07/proactive test_ping
	reqPing := httptest.NewRequest(http.MethodPost, "/api/v07/proactive", strings.NewReader(`{"action":"test_ping"}`))
	recPing := httptest.NewRecorder()
	mux.ServeHTTP(recPing, reqPing)
	if recPing.Code != 200 || !strings.Contains(recPing.Body.String(), `"pending_ping"`) {
		t.Fatalf("unexpected /api/v07/proactive test_ping response: %d %s", recPing.Code, recPing.Body.String())
	}

	// 3) GET /api/v07/backup
	reqBkp := httptest.NewRequest(http.MethodGet, "/api/v07/backup", nil)
	recBkp := httptest.NewRecorder()
	mux.ServeHTTP(recBkp, reqBkp)
	if recBkp.Code != 200 || !strings.Contains(recBkp.Body.String(), `"backups"`) {
		t.Fatalf("unexpected /api/v07/backup response: %d %s", recBkp.Code, recBkp.Body.String())
	}
}

func TestV07DeskPresenceProxyAndBoundaries(t *testing.T) {
	// 1. 离线端口：绝不默认伪装成 AT_HOME_OPEN
	dOffline := &Desktop{cfg: defaultConfig()}
	dOffline.cfg.DayPort = 1
	muxOffline := http.NewServeMux()
	dOffline.registerV07Routes(muxOffline)

	reqOff := httptest.NewRequest(http.MethodGet, "/api/v07/desk", nil)
	recOff := httptest.NewRecorder()
	muxOffline.ServeHTTP(recOff, reqOff)
	if recOff.Code != http.StatusOK {
		t.Fatalf("expected 200 on offline /api/v07/desk, got %d", recOff.Code)
	}
	var docOff map[string]any
	if err := json.Unmarshal(recOff.Body.Bytes(), &docOff); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if docOff["supported"] != false || docOff["door_sign"] != nil || docOff["door_status"] != "unavailable" {
		t.Fatalf("offline desk must never fake AT_HOME_OPEN: %+v", docOff)
	}

	// 2. 模拟 PhoneHTTPServer：验证不夹带 capability/actor 请求头、404 诚实降级、以及私密文本兜底剥离
	mode404 := true
	sawCapabilityHeader := false
	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawCapabilityHeader = true
		}
		if mode404 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"NOT_FOUND"}`))
			return
		}
		switch r.URL.Path {
		case "/api/phone/desk/presence":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"schema":"phone.desk.presence.v1","read_only":true,"door_sign":"FOCUSED_WORK","door_status":"ok","door_reason_code":null,"desk":{"current_work":{"available":true,"artifact_id":"artifact:b","title":"窗边手稿B","version_number":2},"bound_work":{"available":true,"artifact_id":"artifact:a","title":"旧手稿A","is_current":false,"version_number":1},"reading":{"available":true,"title":"海风诗集","page":2,"pages":6,"bookmark_page":2,"unclear_count":1}}}}`))
		case "/api/phone/desk/notes":
			w.WriteHeader(http.StatusOK)
			// 故意注入一段不应暴露的私密字段，验证 scrubPartnerDeskNotes 兜底剥离
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"schema":"phone.desk.notes.v1","view":"subject","private_text_included":true,"shares":{"counts":{"DRAFT":1,"DEFERRED":1,"DROPPED":0},"retained_count":2,"retained":[{"share_id":"sh1","state":"DRAFT","text":"绝密未发正文","title":"私密草稿标题","defer_condition":"等下雨"}]},"tomorrow":{"available":true,"local_day":"2026-11-12","count":1,"items":[{"item_ref":"fitem:1","status":"OPEN","title":"私密明日愿望"}]}}}`))
		case "/api/phone/projects":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"data":{"items":[{"artifact_id":"artifact:a","title":"旧手稿A","version_number":1}]}}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockPhone.Close()

	_, portStr, err := net.SplitHostPort(mockPhone.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 旧版 404 时返回 DESK_API_NOT_DEPLOYED，不假装在家
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/desk", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["door_reason_code"] != "DESK_API_NOT_DEPLOYED" || doc404["door_sign"] != nil {
		t.Fatalf("expected DESK_API_NOT_DEPLOYED on 404, got %+v", doc404)
	}

	// 2b) 新版 200 时正常返回四态与书桌，且绝不透传私密短笺正文或明日便签标题
	mode404 = false
	rec200 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v07/desk", nil))
	raw200 := rec200.Body.String()
	if sawCapabilityHeader {
		t.Fatalf("partner desktop proxy must never send capability or actor headers")
	}
	for _, secret := range []string{"绝密未发正文", "私密草稿标题", "等下雨", "私密明日愿望"} {
		if strings.Contains(raw200, secret) {
			t.Fatalf("private draft/tomorrow text leaked into partner response: %s", raw200)
		}
	}
	if !strings.Contains(raw200, `"door_sign":"FOCUSED_WORK"`) || !strings.Contains(raw200, `"窗边手稿B"`) {
		t.Fatalf("expected FOCUSED_WORK and foreground work B in response: %s", raw200)
	}

	// 2c) room-display 优先采用 desk_presence 的当前前台作品 B，而不是 projects 列表首项 A
	recRoom := httptest.NewRecorder()
	muxLive.ServeHTTP(recRoom, httptest.NewRequest(http.MethodGet, "/api/v07/room-display", nil))
	if !strings.Contains(recRoom.Body.String(), `"窗边手稿B"`) {
		t.Fatalf("expected room-display active_project to prefer foreground work B, got %s", recRoom.Body.String())
	}
}

func TestV07WindowKeepsakeProxyAndBoundaries(t *testing.T) {
	// 1. 端口未开启时返回 DAY_PORT_OFFLINE，绝不伪造天气、生长或锁屏
	dOffline := &Desktop{cfg: defaultConfig()}
	dOffline.cfg.DayPort = 1
	muxOff := http.NewServeMux()
	dOffline.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/window-keepsake", nil))
	if recOff.Code != http.StatusOK {
		t.Fatalf("expected 200 on offline window-keepsake, got %d", recOff.Code)
	}
	var docOff map[string]any
	if err := json.Unmarshal(recOff.Body.Bytes(), &docOff); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" || docOff["window"] != nil {
		t.Fatalf("unexpected offline window-keepsake payload: %+v", docOff)
	}

	// 2. Mock 上游验证：零凭据头、404 降级、锁屏引用/说明剥离、未发慢信与被扣留冰箱贴正文剥离
	var sawSecretHeader bool
	mode404 := true
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		if mode404 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"NOT_FOUND"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/home/window":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.window.v1",
				"at_home":true,
				"plants":[{"object_id":"home_plant04","name":"盆栽","kind":"plant","growth":{"value":null,"reason_code":"NO_PLANT_GROWTH_AUTHORITY"}}],
				"window":{"available":true,"window":{"orientation":{"status":"SET_BY_SELF","value":"south"},"view":{"status":"SET_BY_SELF","value":"能看到港口方向的海"}}},
				"soundscape":{"available":true,"count":1,"events":[{"summary":"窗外雨声变大"}],"template_projection":true,"is_weather":false},
				"weather":{"value":null,"status":"unavailable","reason_code":"NO_WEATHER_AUTHORITY"}
			}}`))
		case "/api/phone/home/keepsakes":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.keepsakes.v1",
				"view":"subject",
				"lockscreen":{
					"status":"available","has_lockscreen":true,"updated_at":"2026-11-11T12:00:00+08:00",
					"album_artifact_id":"artifact:secret_album_99","caption":"私密相册备注","image_surface":"/api/phone/album/secret/image"
				},
				"fridge_pins":[
					{"share_id":"artifact:pin_ok","state":"LOCAL_DELIVERED","status":"available","text_withheld":false,"text":"冰箱上那张：今天海风很凉。"},
					{"share_id":"artifact:pin_draft","state":"DRAFT","status":"withheld","text_withheld":true,"text":"绝密未投递冰箱贴","title":"私密草稿名"}
				]
			}}`))
		case "/api/phone/home/letters":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.letters.v1",
				"view":"subject",
				"letters":[
					{
						"share_id":"artifact:letter_ok","state":"LOCAL_DELIVERED","delivered":true,"status":"delivered",
						"postmark":{"first_written_day":"2026-11-10","last_written_day":"2026-11-11","writing_days":2,"elapsed_days_inclusive":2},
						"versions_after_cutoff_excluded":1,"text_withheld":false,"text":"写好了一点，先放在这里。"
					},
					{
						"share_id":"artifact:letter_draft","state":"DRAFT","delivered":false,"status":"retained",
						"postmark":{"first_written_day":"2026-11-09","last_written_day":"2026-11-11","writing_days":2,"elapsed_days_inclusive":3},
						"text_withheld":false,"text":"绝密未寄出慢信正文","title":"私密慢信标题","defer_condition":"等天晴"
					}
				]
			}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockUpstream.Close()

	_, portStr, err := net.SplitHostPort(mockUpstream.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 旧版 404 时返回 WINDOW_KEEPSAKE_API_NOT_DEPLOYED
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/window-keepsake", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "WINDOW_KEEPSAKE_API_NOT_DEPLOYED" {
		t.Fatalf("expected WINDOW_KEEPSAKE_API_NOT_DEPLOYED on 404, got %+v", doc404)
	}

	// 2b) 新版 200 时正常返回窗景、已送达冰箱贴与已寄达慢信，且严格剥离私有锁屏图引用与未发正文
	mode404 = false
	rec200 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v07/window-keepsake", nil))
	raw200 := rec200.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop proxy must never send capability or actor headers")
	}
	for _, secret := range []string{"artifact:secret_album_99", "私密相册备注", "/api/phone/album/secret/image", "绝密未投递冰箱贴", "私密草稿名", "绝密未寄出慢信正文", "私密慢信标题", "等天晴"} {
		if strings.Contains(raw200, secret) {
			t.Fatalf("private lockscreen/draft secret leaked into partner response: %s -> %s", secret, raw200)
		}
	}
	for _, expected := range []string{"能看到港口方向的海", "窗外雨声变大", "冰箱上那张：今天海风很凉。", "写好了一点，先放在这里。", "NO_WEATHER_AUTHORITY", "NO_PLANT_GROWTH_AUTHORITY"} {
		if !strings.Contains(raw200, expected) {
			t.Fatalf("expected %q in partner window-keepsake response, got %s", expected, raw200)
		}
	}
}

func TestV07WorkbenchCurioProxyAndPartnerTrio(t *testing.T) {
	// 1. 端口离线时返回 DAY_PORT_OFFLINE
	dOff := &Desktop{cfg: defaultConfig()}
	dOff.cfg.DayPort = 1
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/workbench-curio", nil))
	var docOff map[string]any
	_ = json.Unmarshal(recOff.Body.Bytes(), &docOff)
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("unexpected offline workbench-curio payload: %+v", docOff)
	}

	// 2. Mock 上游验证：GET 剥离私人托盘引用与未发分享，POST 伴侣交换匣自动附带 CSRF 且不夹带外籍字段或凭据
	var sawSecretHeader bool
	var lastPostBody map[string]any
	var lastCSRF string
	mode404 := true

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-trio-777"}`))
			return
		}
		if mode404 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"NOT_FOUND"}`))
			return
		}
		switch r.URL.Path {
		case "/api/phone/home/workbench":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.workbench.v1","view":"subject","has_materials":true,
				"counts":{"images":2,"materials":1,"works":1},"status":"available","no_obligation":true,
				"note":"绝密托盘备注","images":[{"album_artifact_id":"artifact:secret_img","caption":"私密参考图"}],
				"materials":[{"artifact_id":"artifact:secret_mat","title":"私密剪报"}],
				"work":{"artifact_id":"artifact:secret_work","title":"私密半成品草稿"}
			}}`))
		case "/api/phone/home/curios":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.curios.v1","count":1,"no_fabricated_wear":true,"no_attachment_score":true,
				"items":[{"item_instance_id":"item:1","name":"虚拟小点心","acquired":{"status":"available","price":240,"currency":"JPY"},"position":{"status":"available","area_id":"bedroom"}}]
			}}`))
		case "/api/phone/home/trio-exchange":
			if r.Method == http.MethodPost {
				lastCSRF = r.Header.Get("X-CSRF-Token")
				_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
				_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"revision":2}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.trio_exchange.v1","no_obligation":true,
				"her":{"count":2,"picks":[
					{"share_id":"artifact:her_ok","state":"LOCAL_DELIVERED","status":"available","text_withheld":false,"text":"今天喜欢的海风味道。"},
					{"share_id":"artifact:her_draft","state":"DRAFT","status":"withheld","text_withheld":true,"text":"绝密未发交换正文","title":"私密来源标题"}
				]},
				"partner":{"count":1,"picks":[{"title":"海边的石头","description":"灰蓝色","partner_contributed":true}]}
			}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockUp.Close()

	_, portStr, err := net.SplitHostPort(mockUp.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/workbench-curio", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "WORKBENCH_CURIO_API_NOT_DEPLOYED" {
		t.Fatalf("expected WORKBENCH_CURIO_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) 200 GET 剥离私人托盘详情与未投递正文
	mode404 = false
	rec200 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v07/workbench-curio", nil))
	raw200 := rec200.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, secret := range []string{"绝密托盘备注", "artifact:secret_img", "私密参考图", "私密剪报", "私密半成品草稿", "绝密未发交换正文", "私密来源标题"} {
		if strings.Contains(raw200, secret) {
			t.Fatalf("private workbench/trio secret leaked: %s -> %s", secret, raw200)
		}
	}
	for _, expected := range []string{"虚拟小点心", "今天喜欢的海风味道。", "海边的石头"} {
		if !strings.Contains(raw200, expected) {
			t.Fatalf("expected %q in response, got %s", expected, raw200)
		}
	}

	// 2c) POST 伴侣交换匣：自动附带 CSRF，且严格只发 action + partner_picks 两个键
	postReq := httptest.NewRequest(http.MethodPost, "/api/v07/workbench-curio", strings.NewReader(`{"partner_picks":[{"title":" 海边的石头 ","description":" 灰蓝色 "}]}`))
	recPost := httptest.NewRecorder()
	muxLive.ServeHTTP(recPost, postReq)
	if recPost.Code != http.StatusOK || !strings.Contains(recPost.Body.String(), `"ok":true`) {
		t.Fatalf("expected partner trio POST ok, got %d %s", recPost.Code, recPost.Body.String())
	}
	if lastCSRF != "csrf-trio-777" || sawSecretHeader {
		t.Fatalf("expected CSRF csrf-trio-777 and no capability header, got csrf=%q secret=%v", lastCSRF, sawSecretHeader)
	}
	if len(lastPostBody) != 2 || lastPostBody["action"] != "set_partner_picks" {
		t.Fatalf("unexpected upstream POST keys (must not include her_picks or foreign keys): %+v", lastPostBody)
	}
}

func TestV07HomeHearthProxyAndPartnerActions(t *testing.T) {
	// 1. 端口离线时返回 DAY_PORT_OFFLINE
	dOff := &Desktop{cfg: defaultConfig()}
	dOff.cfg.DayPort = 1
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/home-hearth", nil))
	var docOff map[string]any
	_ = json.Unmarshal(recOff.Body.Bytes(), &docOff)
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("unexpected offline home-hearth payload: %+v", docOff)
	}

	// 2. Mock 上游验证：GET 剥离正式日程私有字段，POST 5 种伴侣动作严格只传白名单键且不发空可选键
	var sawSecretHeader bool
	var lastPath string
	var lastPostBody map[string]any
	var lastCSRF string
	mode404 := true

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-hearth-888"}`))
			return
		}
		if mode404 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"NOT_FOUND"}`))
			return
		}
		if r.Method == http.MethodPost {
			lastPath = r.URL.Path
			lastCSRF = r.Header.Get("X-CSRF-Token")
			lastPostBody = nil
			_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"revision":1}}`))
			return
		}
		switch r.URL.Path {
		case "/api/phone/home/reunion-anchor":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.reunion_anchor.v1","has_anchor":true,"at_home":true,"no_absence_debt":true,
				"anchor":{"captured_at_local":"2026-11-11T12:00:00+08:00"},
				"reading":{"comparable":true,"page_delta":12,"current":{"page":48,"pages":200}},
				"delivered":{"comparable":true,"new_count":1,"current_count":3},
				"items":{"comparable":true,"new_count":0,"moved":[]}
			}}`))
		case "/api/phone/home/recipes":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.recipes.v1","count":1,"max_recipes":12,"no_obligation":true,
				"recipes":[{"recipe_id":"rcp:1","title":"热洋甘菊茶","memo":"睡前泡五分钟","author_side":"her","partner_contributed":false}],
				"reference":{"status":"available","count":1,"not_evidence_of_cooking":true,"consumption_claimed":false}
			}}`))
		case "/api/phone/home/tentative-plans":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.home.tentative_plans.v1","tentative_count":1,"max_tentative_plans":6,"auto_hijack_activity":false,"no_obligation":true,
				"arrangements":{
					"status":"available","day":"2026-11-11","plan_count":2,"obligation_count":1,"execution_status":"idle",
					"plan_titles":["绝密私人日程标题"],"plans_detail":[{"title":"私密细节"}],"memo":"私密备忘","resume_point":"私密断点"
				},
				"tentative_plans":[{"plan_id":"tplan:1","title":"雨天整理书架","window_note":"周末傍晚","status":"TENTATIVE","proposer":"partner"}]
			}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockUp.Close()

	_, portStr, err := net.SplitHostPort(mockUp.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/home-hearth", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "HOME_HEARTH_API_NOT_DEPLOYED" {
		t.Fatalf("expected HOME_HEARTH_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) 200 GET 剥离正式日程私有标题/备忘，保留安全计数与居家卡片
	mode404 = false
	rec200 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v07/home-hearth", nil))
	raw200 := rec200.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, secret := range []string{"绝密私人日程标题", "私密细节", "私密备忘", "私密断点"} {
		if strings.Contains(raw200, secret) {
			t.Fatalf("private arrangement field leaked: %s -> %s", secret, raw200)
		}
	}
	for _, expected := range []string{"热洋甘菊茶", "雨天整理书架", `"page_delta":12`, `"plan_count":2`} {
		if !strings.Contains(raw200, expected) {
			t.Fatalf("expected %q in response, got %s", expected, raw200)
		}
	}

	// 2c) POST capture_reunion -> 严格只发 {"action":"capture"}
	recCap := httptest.NewRecorder()
	muxLive.ServeHTTP(recCap, httptest.NewRequest(http.MethodPost, "/api/v07/home-hearth", strings.NewReader(`{"kind":"capture_reunion","title":"多余字段不应透传"}`)))
	if lastPath != "/api/phone/home/reunion-anchor" || lastCSRF != "csrf-hearth-888" || len(lastPostBody) != 1 || lastPostBody["action"] != "capture" {
		t.Fatalf("unexpected capture_reunion upstream call: path=%s csrf=%s body=%+v", lastPath, lastCSRF, lastPostBody)
	}

	// 2d) POST upsert_recipe（新建时不带空 recipe_id）
	recRcp := httptest.NewRecorder()
	muxLive.ServeHTTP(recRcp, httptest.NewRequest(http.MethodPost, "/api/v07/home-hearth", strings.NewReader(`{"kind":"upsert_recipe","recipe_id":"  ","title":" 桂花牛奶 ","memo":" 温热即可 "}`)))
	if lastPath != "/api/phone/home/recipes" || len(lastPostBody) != 4 || lastPostBody["author_side"] != "partner" || lastPostBody["title"] != "桂花牛奶" {
		t.Fatalf("unexpected upsert_recipe upstream body (must omit empty recipe_id): %+v", lastPostBody)
	}

	// 2e) POST propose_plan（未填 window_note 时不发空键）
	recProp := httptest.NewRecorder()
	muxLive.ServeHTTP(recProp, httptest.NewRequest(http.MethodPost, "/api/v07/home-hearth", strings.NewReader(`{"kind":"propose_plan","title":" 一起去旧书店 ","window_note":""}`)))
	if lastPath != "/api/phone/home/tentative-plans" || len(lastPostBody) != 3 || lastPostBody["proposer"] != "partner" || lastPostBody["title"] != "一起去旧书店" {
		t.Fatalf("unexpected propose_plan upstream body (must omit empty window_note): %+v", lastPostBody)
	}

	// 2f) POST reschedule_plan & drop_plan
	recRes := httptest.NewRecorder()
	muxLive.ServeHTTP(recRes, httptest.NewRequest(http.MethodPost, "/api/v07/home-hearth", strings.NewReader(`{"kind":"reschedule_plan","plan_id":"tplan:1","window_note":"周日傍晚"}`)))
	if lastPath != "/api/phone/home/tentative-plans" || len(lastPostBody) != 3 || lastPostBody["action"] != "reschedule" || lastPostBody["window_note"] != "周日傍晚" {
		t.Fatalf("unexpected reschedule_plan upstream body: %+v", lastPostBody)
	}

	recDrop := httptest.NewRecorder()
	muxLive.ServeHTTP(recDrop, httptest.NewRequest(http.MethodPost, "/api/v07/home-hearth", strings.NewReader(`{"kind":"drop_plan","plan_id":"tplan:1","window_note":"不该透传"}`)))
	if lastPath != "/api/phone/home/tentative-plans" || len(lastPostBody) != 2 || lastPostBody["action"] != "drop" || lastPostBody["plan_id"] != "tplan:1" {
		t.Fatalf("unexpected drop_plan upstream body: %+v", lastPostBody)
	}
}

func TestV07SomaticComfortProxyAndPartnerCare(t *testing.T) {
	// 1. 端口离线时返回 DAY_PORT_OFFLINE
	dOff := &Desktop{cfg: defaultConfig()}
	dOff.cfg.DayPort = 1
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/somatic-comfort", nil))
	var docOff map[string]any
	_ = json.Unmarshal(recOff.Body.Bytes(), &docOff)
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("unexpected offline somatic-comfort payload: %+v", docOff)
	}

	// 2. Mock 上游验证：GET 绝不携带错误凭据头，POST offer 严格五键、withdraw 严格两键
	var sawSecretHeader bool
	var lastPath string
	var lastPostBody map[string]any
	var lastCSRF string
	mode404 := true

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-somatic-999"}`))
			return
		}
		if mode404 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"NOT_FOUND"}`))
			return
		}
		if r.Method == http.MethodPost {
			lastPath = r.URL.Path
			lastCSRF = r.Header.Get("X-CSRF-Token")
			lastPostBody = nil
			_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"revision":2}}`))
			return
		}
		switch r.URL.Path {
		case "/api/phone/body/somatic":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.body.somatic.v1","read_only":true,"available_modalities":["thermal","posture"],
				"modalities":{
					"thermal":{"status":"available","quality":"cool","salience":"mild"},
					"moisture":{"status":"none","quality":null,"reason_code":"OUTERWEAR_NOT_WORN"},
					"posture":{"status":"available","quality":"supported_local_cushion"},
					"tactile":{"status":"available","quality":"reachable_warm_object"}
				}
			}}`))
		case "/api/phone/body/garment-window":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.body.garment_window.v1","window":{"state":"ajar"},
				"garment":{"status":"available","state":"hang","dryness":"damp","label":"浅灰风衣","hang_position":"玄关衣钩"}
			}}`))
		case "/api/phone/body/care-offering":
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{
				"schema":"phone.body.care_offering.v1","changes_needs":false,"changes_relationship":false,
				"drink":{"slot":"drink","kind":"hot_tea","actor_side":"partner","state":"available","temperature":{"band":"warm"}},
				"cushion":{"slot":"cushion","state":"in_use","support_active":true}
			}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockUp.Close()

	_, portStr, err := net.SplitHostPort(mockUp.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/somatic-comfort", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "SOMATIC_COMFORT_API_NOT_DEPLOYED" {
		t.Fatalf("expected SOMATIC_COMFORT_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) 200 GET 聚合三块体感数据且零凭据头
	mode404 = false
	rec200 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v07/somatic-comfort", nil))
	raw200 := rec200.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, expected := range []string{"浅灰风衣", "玄关衣钩", "supported_local_cushion", "reachable_warm_object"} {
		if !strings.Contains(raw200, expected) {
			t.Fatalf("expected %q in somatic-comfort response, got %s", expected, raw200)
		}
	}

	// 2c) POST offer 严格五键（action, slot, kind, actor_side, position）
	recOffer := httptest.NewRecorder()
	muxLive.ServeHTTP(recOffer, httptest.NewRequest(http.MethodPost, "/api/v07/somatic-comfort", strings.NewReader(`{"op":"offer","slot":"drink","kind":"hot_tea"}`)))
	if lastPath != "/api/phone/body/care-offering" || lastCSRF != "csrf-somatic-999" || len(lastPostBody) != 5 ||
		lastPostBody["action"] != "offer" || lastPostBody["actor_side"] != "partner" || lastPostBody["position"] != "hand_side" {
		t.Fatalf("unexpected somatic offer upstream body: path=%s csrf=%s body=%+v", lastPath, lastCSRF, lastPostBody)
	}

	// 2d) POST withdraw 严格两键（action, slot），不夹带多余 kind/position
	recWith := httptest.NewRecorder()
	muxLive.ServeHTTP(recWith, httptest.NewRequest(http.MethodPost, "/api/v07/somatic-comfort", strings.NewReader(`{"op":"withdraw","slot":"drink","kind":"hot_tea","position":"hand_side"}`)))
	if lastPath != "/api/phone/body/care-offering" || len(lastPostBody) != 2 || lastPostBody["action"] != "withdraw" || lastPostBody["slot"] != "drink" {
		t.Fatalf("unexpected somatic withdraw upstream body (must contain only action+slot): %+v", lastPostBody)
	}
}

func TestV07WardrobePocketProxyAndBoundaries(t *testing.T) {
	// 1) DayPort 离线时如实返回 DAY_PORT_OFFLINE
	dOff := &Desktop{cfg: defaultConfig()}
	dOff.cfg.DayPort = 59994
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/wardrobe-pocket", nil))
	var docOff map[string]any
	if err := json.Unmarshal(recOff.Body.Bytes(), &docOff); err != nil {
		t.Fatalf("decode offline json: %v", err)
	}
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("expected DAY_PORT_OFFLINE, got %+v", docOff)
	}

	// 2) Mock 上游验证 404 降级、隐私剥离、已寄达多版汇总、精确三参数 work-revisit 与严格两键建议写入
	mode404 := true
	sawSecretHeader := false
	var lastPostPath string
	var lastPostBody map[string]any
	var lastCSRF string
	var lastRevisitRawQuery string

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"csrf_token": "csrf-wardrobe-777",
			})
			return
		}
		if mode404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
			return
		}
		if r.Method == http.MethodPost {
			lastPostPath = r.URL.Path
			lastCSRF = r.Header.Get("X-CSRF-Token")
			lastPostBody = nil
			_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": "applied",
				"data":   map[string]any{"partner_suggestion_count": 2},
			})
			return
		}
		switch r.URL.Path {
		case "/api/phone/home/wardrobe":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view": "subject",
					"outfit": map[string]any{
						"homewear": map[string]any{
							"style": "宽松米白针织",
							"item":  map[string]any{"status": "verified", "item_instance_id": "PRIVATE_INST_99"},
						},
					},
					"season_textiles": map[string]any{
						"blanket": map[string]any{"season": "winter"},
					},
					"pairing_note": "PRIVATE_PAIRING_SECRET",
				},
			})
		case "/api/phone/pocket/lists":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"lists": map[string]any{
						"playlist": []any{
							map[string]any{"entry_id": "pl_1", "title": "夜雨电台", "status": "resting", "shared": true, "reason": "PRIVATE_REASON_LEAK"},
							map[string]any{"entry_id": "pl_2", "title": "PRIVATE_UNSHARED_SONG", "status": "active", "shared": false, "reason": "SECRET_2"},
						},
						"favorites":   []any{},
						"want_to_try": []any{},
					},
					"partner_suggestions": []any{
						map[string]any{"title": "一起去旧书摊", "note": "挑个晴天", "partner_contributed": true},
					},
				},
			})
		case "/api/phone/shares":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"shares": []any{
						map[string]any{
							"share_id":   "sh_v2",
							"title":      "海边散记",
							"state":      "LOCAL_DELIVERED",
							"delivered":  true,
							"updated_at": "2026-11-11T18:20:00+08:00",
							"source":     map[string]any{"artifact_id": "art_sea", "version_id": "ver_2"},
						},
						map[string]any{
							"share_id":   "sh_v1",
							"title":      "海边散记",
							"state":      "LOCAL_DELIVERED",
							"delivered":  true,
							"updated_at": "2026-11-10T18:20:00+08:00",
							"source":     map[string]any{"artifact_id": "art_sea", "version_id": "ver_1"},
						},
					},
				},
			})
		case "/api/phone/pocket/work-revisit":
			lastRevisitRawQuery = r.URL.RawQuery
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"artifact": map[string]any{"artifact_id": "art_sea", "status": "available"},
					"versions": map[string]any{
						"left": map[string]any{
							"version_id":    "ver_1",
							"status":        "available",
							"excerpt_basis": "delivered_share_text",
							"excerpt":       "第一版寄给你的海风片段",
						},
						"right": map[string]any{
							"version_id":    "ver_3",
							"status":        "available",
							"excerpt_basis": "owner_version_excerpt",
							"excerpt":       "LEAKED_UNDELIVERED_OWNER_EXCERPT",
						},
					},
					"comparison": map[string]any{"changed": nil},
				},
			})
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockUp.Close()

	_, portStr, err := net.SplitHostPort(mockUp.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/wardrobe-pocket", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "WARDROBE_POCKET_API_NOT_DEPLOYED" {
		t.Fatalf("expected WARDROBE_POCKET_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) 200 GET 聚合与纵深脱敏
	mode404 = false
	rec200 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v07/wardrobe-pocket", nil))
	raw200 := rec200.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, mustHave := range []string{"宽松米白针织", "夜雨电台", "一起去旧书摊", "art_sea"} {
		if !strings.Contains(raw200, mustHave) {
			t.Fatalf("expected %q in wardrobe-pocket overview, got %s", mustHave, raw200)
		}
	}
	for _, forbidden := range []string{"PRIVATE_PAIRING_SECRET", "PRIVATE_INST_99", "PRIVATE_REASON_LEAK", "PRIVATE_UNSHARED_SONG"} {
		if strings.Contains(raw200, forbidden) {
			t.Fatalf("forbidden private field %q leaked in wardrobe-pocket overview: %s", forbidden, raw200)
		}
	}

	// 2c) GET ?mode=revisit 精确三查询参数且阻断非 delivered_share_text 摘要
	recRev := httptest.NewRecorder()
	muxLive.ServeHTTP(recRev, httptest.NewRequest(http.MethodGet, "/api/v07/wardrobe-pocket?mode=revisit&artifact_id=art_sea&left_version_id=ver_1&right_version_id=ver_3", nil))
	rawRev := recRev.Body.String()
	if lastRevisitRawQuery != "artifact_id=art_sea&left_version_id=ver_1&right_version_id=ver_3" {
		t.Fatalf("unexpected upstream work-revisit query: %s", lastRevisitRawQuery)
	}
	if !strings.Contains(rawRev, "第一版寄给你的海风片段") || strings.Contains(rawRev, "LEAKED_UNDELIVERED_OWNER_EXCERPT") {
		t.Fatalf("work-revisit must keep delivered_share_text and scrub owner_version_excerpt: %s", rawRev)
	}

	// 2d) POST 严格两顶层键（action + suggestions），空备注省略 note 键
	recPost := httptest.NewRecorder()
	muxLive.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/v07/wardrobe-pocket", strings.NewReader(`{"suggestions":[{"title":"散步去河边","note":""},{"title":"煮热苹果茶","note":"加一点肉桂"}]}`)))
	if lastPostPath != "/api/phone/pocket/lists" || lastCSRF != "csrf-wardrobe-777" || len(lastPostBody) != 2 || lastPostBody["action"] != "set_partner_suggestions" {
		t.Fatalf("unexpected pocket suggestions post: path=%s csrf=%s body=%+v", lastPostPath, lastCSRF, lastPostBody)
	}
	sugSlice, _ := lastPostBody["suggestions"].([]any)
	if len(sugSlice) != 2 {
		t.Fatalf("expected 2 cleaned suggestions, got %+v", sugSlice)
	}
	firstRow, _ := sugSlice[0].(map[string]any)
	if _, hasEmptyNote := firstRow["note"]; hasEmptyNote {
		t.Fatalf("empty note must be omitted so server _clean_text does not reject it: %+v", firstRow)
	}
}

func TestV07OutingPlacesProxyAndBoundaries(t *testing.T) {
	// 1) 端口离线降级
	dOff := &Desktop{cfg: defaultConfig()}
	dOff.cfg.DayPort = 1
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/outing-places", nil))
	var docOff map[string]any
	if err := json.Unmarshal(recOff.Body.Bytes(), &docOff); err != nil {
		t.Fatalf("decode offline outing-places: %v", err)
	}
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("expected DAY_PORT_OFFLINE, got %+v", docOff)
	}

	// 2) Mock 上游：验证 404 降级、纵深脱敏（相册 ID、未公开长椅/路线、未寄达展品）与伴侣写操作严格允许键
	mode404 := true
	sawSecretHeader := false
	lastPostPath := ""
	lastCSRF := ""
	var lastPostBody map[string]any

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "csrf-outing-888"})
			return
		}
		if mode404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "reason_code": "NOT_FOUND"})
			return
		}
		if r.Method == http.MethodPost {
			lastPostPath = r.URL.Path
			lastCSRF = r.Header.Get("X-CSRF-Token")
			lastPostBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": "ok",
				"data":   map[string]any{"changed": true},
			})
			return
		}
		switch r.URL.Path {
		case "/api/phone/outing/bench-bookstore":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view": "subject",
					"bench": map[string]any{
						"visits": []any{
							map[string]any{"visit_id": "v1", "place_id": "beach", "place_name": "海边栈道", "note": "公开海风", "shared": true, "operation_key": "OP_SECRET_KEY"},
							map[string]any{"visit_id": "v2", "place_id": "beach", "place_name": "海边栈道", "note": "PRIVATE_BENCH_NOTE", "shared": false, "operation_key": "OP_SECRET_2"},
						},
					},
					"bookstore_window": map[string]any{
						"bookstore_in_world": true,
						"featured_slots": []any{
							map[string]any{"slot_index": 0, "book_code": "tide_almanac_notes", "title": "潮汐与岸边小历"},
						},
						"her_bookmarks": []any{
							map[string]any{"bookmark_id": "bk1", "book_code": "tide_almanac_notes", "title": "潮汐与岸边小历", "note": "PRIVATE_BOOK_NOTE", "shared": true},
						},
					},
				},
			})
		case "/api/phone/outing/routes-market":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"routes": []any{
						map[string]any{"route_id": "r1", "title": "海岸慢走", "album_artifact_id": "ALBUM_RAW_SECRET_ID", "photo_status": "available", "shared": true},
						map[string]any{"route_id": "r2", "title": "PRIVATE_ROUTE_TITLE", "photo_status": "none", "shared": false},
					},
					"festival_market": map[string]any{
						"wallet_status": "available",
						"balance_jpy":   1200,
						"stalls": []any{
							map[string]any{"stall_code": "warm_yuzu_tea_stand", "title": "热柚子茶小推车", "suggested_virtual_jpy": 280},
						},
						"her_wishes": []any{
							map[string]any{"wish_id": "w1", "stall_code": "warm_yuzu_tea_stand", "stall_title": "热柚子茶小推车", "memo": "PRIVATE_MARKET_MEMO", "budget_cap_jpy": 300, "shared": true},
						},
					},
				},
			})
		case "/api/phone/outing/gallery-blueprint":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"gallery": map[string]any{
						"exhibits": []any{
							map[string]any{"exhibit_id": "ex1", "title": "海风诗稿", "status": "available", "excerpt_basis": "delivered_share_text", "excerpt": "寄给你的海风诗行", "wall_caption": "第一格展签"},
							map[string]any{"exhibit_id": "ex2", "title": "SECRET_UNDELIVERED_TITLE", "status": "available", "excerpt_basis": "owner_version_excerpt", "excerpt": "LEAKED_OWNER_GALLERY_BODY", "wall_caption": "LEAKED_WALL_CAPTION"},
						},
					},
					"place_blueprints": map[string]any{
						"cards": []any{
							map[string]any{"blueprint_id": "bp1", "title": "观海木亭", "sketch_note": "两把木椅", "intended_use": "吹风", "author_side": "her", "status": "ACTIVE"},
						},
					},
				},
			})
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockUp.Close()

	_, portStr, err := net.SplitHostPort(mockUp.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/outing-places", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "OUTING_PLACES_API_NOT_DEPLOYED" {
		t.Fatalf("expected OUTING_PLACES_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) 200 聚合与纵深脱敏
	mode404 = false
	rec200 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v07/outing-places", nil))
	raw200 := rec200.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, mustHave := range []string{"公开海风", "潮汐与岸边小历", "海岸慢走", "寄给你的海风诗行", "观海木亭"} {
		if !strings.Contains(raw200, mustHave) {
			t.Fatalf("expected %q in outing-places response, got %s", mustHave, raw200)
		}
	}
	for _, forbidden := range []string{
		"OP_SECRET_KEY", "PRIVATE_BENCH_NOTE", "PRIVATE_BOOK_NOTE",
		"ALBUM_RAW_SECRET_ID", "PRIVATE_ROUTE_TITLE", "PRIVATE_MARKET_MEMO",
		"LEAKED_OWNER_GALLERY_BODY", "LEAKED_WALL_CAPTION",
	} {
		if strings.Contains(raw200, forbidden) {
			t.Fatalf("forbidden field %q leaked in outing-places response: %s", forbidden, raw200)
		}
	}

	// 2c) POST 新建草图：强制 author_side=partner 且省略空 blueprint_id
	recBp := httptest.NewRecorder()
	muxLive.ServeHTTP(recBp, httptest.NewRequest(http.MethodPost, "/api/v07/outing-places", strings.NewReader(`{"op":"upsert_blueprint","title":"河畔灯亭","sketch_note":"木檐挂小灯","intended_use":"夜里散步歇脚","blueprint_id":""}`)))
	if lastPostPath != "/api/phone/outing/gallery-blueprint" || lastPostBody["author_side"] != "partner" || lastCSRF != "csrf-outing-888" {
		t.Fatalf("unexpected blueprint post: path=%s csrf=%s body=%+v", lastPostPath, lastCSRF, lastPostBody)
	}
	if _, hasEmptyBpID := lastPostBody["blueprint_id"]; hasEmptyBpID {
		t.Fatalf("empty blueprint_id must be omitted: %+v", lastPostBody)
	}
}

func TestV07LongCompanionshipProxyAndBoundaries(t *testing.T) {
	// 1) DayPort 离线降级与非法 layer 拒绝
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp: %v", err)
	}
	_, closedPortStr, _ := net.SplitHostPort(closedLn.Addr().String())
	closedPort, _ := strconv.Atoi(closedPortStr)
	_ = closedLn.Close()

	dOffline := &Desktop{cfg: defaultConfig()}
	dOffline.cfg.DayPort = closedPort
	muxOffline := http.NewServeMux()
	dOffline.registerV07Routes(muxOffline)

	recBadLayer := httptest.NewRecorder()
	muxOffline.ServeHTTP(recBadLayer, httptest.NewRequest(http.MethodGet, "/api/v07/long-companionship?layer=future_peek", nil))
	if recBadLayer.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid lantern layer, got %d", recBadLayer.Code)
	}

	recOff := httptest.NewRecorder()
	muxOffline.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/long-companionship", nil))
	var docOff map[string]any
	_ = json.Unmarshal(recOff.Body.Bytes(), &docOff)
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("expected DAY_PORT_OFFLINE, got %+v", docOff)
	}

	// 2) 模拟上游 /api/phone/longterm/* 验证隐私脱敏、双层灯光切换与 CSRF POST
	mode404 := true
	sawSecretHeader := false
	var lastPostPath string
	var lastPostBody map[string]any
	var lastCSRF string

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Phone-Actor") != "" || strings.Contains(r.Header.Get("Authorization"), "Bearer") {
			sawSecretHeader = true
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "csrf-longterm-999"})
			return
		}
		if mode404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "reason_code": "NOT_FOUND"})
			return
		}
		if r.Method == http.MethodPost {
			lastPostPath = r.URL.Path
			lastCSRF = r.Header.Get("X-CSRF-Token")
			_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": "applied",
				"data":   map[string]any{"revision": 3},
			})
			return
		}

		switch r.URL.Path {
		case "/api/phone/longterm/first-room-habits":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view":                  "subject",
					"private_text_included": true,
					"first_room": map[string]any{
						"captured":          true,
						"captured_at":       "2026-11-01T09:00:00Z",
						"photo_status":      "available",
						"album_artifact_id": "SECRET_FIRST_ROOM_ALBUM_ID",
						"note":              "SECRET_FIRST_ROOM_PRIVATE_DIARY",
						"baseline":          map[string]any{"furniture_count": 3, "item_count": 1},
						"item_delta":        2,
						"new_item_names":    []any{"薄荷小盆栽", "陶土马克杯"},
					},
					"plant_sketch_links": map[string]any{
						"home_plants": []any{
							map[string]any{"plant_id": "mint_1", "name": "薄荷小盆栽"},
						},
						"items": []any{
							map[string]any{"link_id": "lk_pub_album", "plant_id": "mint_1", "plant_name": "薄荷小盆栽", "target_kind": "album", "target_artifact_id": "SECRET_MINT_ALBUM_ID", "target_status": "available", "observation_note": "长出两片新叶", "shared": true},
							map[string]any{"link_id": "lk_priv", "plant_id": "mint_1", "plant_name": "薄荷小盆栽", "target_kind": "project", "target_artifact_id": "SECRET_PRIV_PROJ_ID", "target_status": "available", "observation_note": "SECRET_MINT_PRIV_NOTE", "shared": false},
						},
					},
					"shared_habits": map[string]any{
						"items": []any{
							map[string]any{"habit_id": "hb1", "author_side": "her", "title": "睡前热茶", "habit_text": "十点半后改喝无咖啡因麦茶", "status": "ACTIVE", "revision_count": 1, "revisions": []any{map[string]any{"version": 1, "previous_text": "睡前喝红茶"}}},
						},
						"active_count": 1,
					},
				},
			})
		case "/api/phone/longterm/gifts-lantern":
			reqLayer := r.URL.Query().Get("layer")
			if reqLayer == "" {
				reqLayer = "then_only"
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"shared_gifts": map[string]any{
						"her_draft_count": 2,
						"gifts": []any{
							map[string]any{"gift_id": "g_her_draft", "author_side": "her", "stage": "draft", "title": "SECRET_HER_UNSENT_GIFT", "draft_seed_note": "SECRET_HER_SEED"},
							map[string]any{"gift_id": "g_her_wrapped", "author_side": "her", "stage": "wrapped", "title": "SECRET_HER_WRAPPED_GIFT", "draft_seed_note": "SECRET_WRAPPED_SEED"},
							map[string]any{"gift_id": "g_her_sent", "author_side": "her", "stage": "gifted", "title": "手绘海螺书签", "draft_seed_note": "最初在海滩捡到时的铅笔速写", "finished_note": "上好清漆送给你夹书", "linked_work_status": "withheld", "artifact_id": "SECRET_GIFT_WORK_ID", "version_id": "v1", "linked_work_excerpt": "SECRET_UNDELIVERED_GIFT_EXCERPT"},
							map[string]any{"gift_id": "g_partner_draft", "author_side": "partner", "stage": "draft", "title": "羊毛杯垫", "draft_seed_note": "挑深海蓝色毛线"},
						},
					},
					"memory_lantern": map[string]any{
						"layer": reqLayer,
						"entries": []any{
							map[string]any{
								"entry_id": "lan_1",
								"then_snapshot": map[string]any{
									"status":          "available",
									"artifact_id":     "art_sea",
									"version_id":      "ver_old",
									"title":           "初冬防波堤速写",
									"excerpt":         "当年第一笔防波堤线条",
									"provenance_note": "SECRET_OWNER_PROV_NOTE",
								},
								"later_remakes": []any{
									map[string]any{"status": "available", "artifact_id": "art_remake", "version_id": "ver_new", "title": "一年后重画防波堤", "excerpt": "加了远处的暖黄灯塔", "purpose": "一年后重画", "provenance_note": "SECRET_REMAKE_PROV"},
									map[string]any{"status": "withheld", "reason_code": "VERSION_NOT_DELIVERED", "artifact_id": "SECRET_UNDELIV_REMAKE_ID", "title": "SECRET_REMAKE_TITLE", "excerpt": "SECRET_REMAKE_EXCERPT"},
								},
								"later_reflection": map[string]any{
									"reflection_id":   "rf_pub",
									"reflection_note": "一年后再看，线条稳了许多",
									"shared":          true,
								},
							},
						},
					},
				},
			})
		case "/api/phone/longterm/resume-hub":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"project_cue": map[string]any{
						"has_active_project":     true,
						"head_version_id":        "SECRET_ACTIVE_HEAD_VER",
						"title":                  "SECRET_UNSHARED_ACTIVE_PROJ_TITLE",
						"latest_delivered_share": map[string]any{"share_id": "sh_1", "title": "公开寄达的海边随笔", "artifact_id": "art_pub", "version_id": "v1"},
					},
					"reading_cue": map[string]any{
						"has_book":     true,
						"title":        "SECRET_PRIVATE_BOOK_TITLE",
						"current_page": 18,
						"total_pages":  64,
					},
					"topic_cue": map[string]any{
						"has_recent_topic":   true,
						"latest_share_id":    "sh_1",
						"latest_share_title": "公开寄达的海边随笔",
					},
					"closed_projects": map[string]any{
						"archived_count": 2,
						"items":          []any{map[string]any{"artifact_id": "SECRET_ARCHIVED_ID", "title": "SECRET_ARCHIVED_TITLE"}},
					},
					"recovery_overview": map[string]any{
						"status":                "OK",
						"backup_restore_status": "CLEAN",
					},
				},
			})
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockUp.Close()

	_, portStr, err := net.SplitHostPort(mockUp.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/long-companionship", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "LONGTERM_API_NOT_DEPLOYED" {
		t.Fatalf("expected LONGTERM_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) 默认 layer=then_only：不得泄露后来重画/回望，且剥离所有私密草稿与底层 ID
	mode404 = false
	recThen := httptest.NewRecorder()
	muxLive.ServeHTTP(recThen, httptest.NewRequest(http.MethodGet, "/api/v07/long-companionship", nil))
	rawThen := recThen.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, mustHave := range []string{"薄荷小盆栽", "长出两片新叶", "睡前热茶", "手绘海螺书签", "最初在海滩捡到时的铅笔速写", "羊毛杯垫", "初冬防波堤速写", "公开寄达的海边随笔"} {
		if !strings.Contains(rawThen, mustHave) {
			t.Fatalf("expected %q in then_only response, got %s", mustHave, rawThen)
		}
	}
	for _, forbiddenThen := range []string{
		"SECRET_FIRST_ROOM_ALBUM_ID", "SECRET_FIRST_ROOM_PRIVATE_DIARY",
		"SECRET_MINT_ALBUM_ID", "SECRET_PRIV_PROJ_ID", "SECRET_MINT_PRIV_NOTE",
		"SECRET_HER_UNSENT_GIFT", "SECRET_HER_SEED", "SECRET_HER_WRAPPED_GIFT", "her_draft_count",
		"SECRET_GIFT_WORK_ID", "SECRET_UNDELIVERED_GIFT_EXCERPT",
		"SECRET_OWNER_PROV_NOTE", "一年后重画防波堤", "一年后再看，线条稳了许多",
		"SECRET_ACTIVE_HEAD_VER", "SECRET_UNSHARED_ACTIVE_PROJ_TITLE",
		"SECRET_PRIVATE_BOOK_TITLE", "SECRET_ARCHIVED_ID", "SECRET_ARCHIVED_TITLE",
	} {
		if strings.Contains(rawThen, forbiddenThen) {
			t.Fatalf("forbidden field %q leaked in then_only response: %s", forbiddenThen, rawThen)
		}
	}

	// 2c) layer=with_later_context：公开重画与 shared=true 回望可见，未寄达重画仍然严格保密
	recLater := httptest.NewRecorder()
	muxLive.ServeHTTP(recLater, httptest.NewRequest(http.MethodGet, "/api/v07/long-companionship?layer=with_later_context", nil))
	rawLater := recLater.Body.String()
	for _, mustLater := range []string{"一年后重画防波堤", "加了远处的暖黄灯塔", "一年后再看，线条稳了许多"} {
		if !strings.Contains(rawLater, mustLater) {
			t.Fatalf("expected %q in with_later_context response, got %s", mustLater, rawLater)
		}
	}
	for _, forbiddenLater := range []string{"SECRET_REMAKE_PROV", "SECRET_UNDELIV_REMAKE_ID", "SECRET_REMAKE_TITLE", "SECRET_REMAKE_EXCERPT"} {
		if strings.Contains(rawLater, forbiddenLater) {
			t.Fatalf("forbidden remake field %q leaked in with_later_context response: %s", forbiddenLater, rawLater)
		}
	}

	// 2d) POST upsert_habit / upsert_gift / send_gift：强制 author_side=partner 且省略空可选键
	recHabit := httptest.NewRecorder()
	muxLive.ServeHTTP(recHabit, httptest.NewRequest(http.MethodPost, "/api/v07/long-companionship", strings.NewReader(`{"op":"upsert_habit","title":"周末晒被子","habit_text":"晴天中午前把盖毯抱到窗边晒太阳","habit_id":"","revised_reason":""}`)))
	if lastPostPath != "/api/phone/longterm/first-room-habits" || lastCSRF != "csrf-longterm-999" || lastPostBody["author_side"] != "partner" {
		t.Fatalf("unexpected habit post: path=%s csrf=%s body=%+v", lastPostPath, lastCSRF, lastPostBody)
	}
	if _, hasEmptyHID := lastPostBody["habit_id"]; hasEmptyHID {
		t.Fatalf("empty habit_id must be omitted: %+v", lastPostBody)
	}
	if _, hasEmptyReason := lastPostBody["revised_reason"]; hasEmptyReason {
		t.Fatalf("empty revised_reason must be omitted: %+v", lastPostBody)
	}

	recGift := httptest.NewRecorder()
	muxLive.ServeHTTP(recGift, httptest.NewRequest(http.MethodPost, "/api/v07/long-companionship", strings.NewReader(`{"op":"send_gift","gift_id":"g_partner_draft","finished_note":""}`)))
	if lastPostPath != "/api/phone/longterm/gifts-lantern" || lastPostBody["action"] != "send_gift" || lastPostBody["author_side"] != "partner" {
		t.Fatalf("unexpected send_gift post: path=%s body=%+v", lastPostPath, lastPostBody)
	}
	if _, hasEmptyFin := lastPostBody["finished_note"]; hasEmptyFin {
		t.Fatalf("empty finished_note must be omitted: %+v", lastPostBody)
	}
}

func TestV07SensoryCharacterProxyAndOpenSourcePack(t *testing.T) {
	// 使用完全隔离的本机 TempDir 作为 Profile，确保绝不触碰真实 WSL /root/.nyairo-rc1
	tmpProfile := t.TempDir()
	baseCfg := defaultConfig()
	baseCfg.Profile = tmpProfile

	// 默认全新身份必须是开源中性的 TA / TA，绝不锁死特定角色名或女性代词
	defID := baseCfg.ReadIdentity()
	if defID.Name != "TA" || defID.Pronoun != "TA" {
		t.Fatalf("expected neutral open-source default identity TA/TA, got %+v", defID)
	}

	// 1) 伴侣服务离线时：诚实返回 DAY_PORT_OFFLINE 与本机身份，绝不捏造感官数据
	lnClosed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedPort := lnClosed.Addr().(*net.TCPAddr).Port
	_ = lnClosed.Close()

	dOffline := &Desktop{cfg: baseCfg}
	dOffline.cfg.DayPort = closedPort
	muxOff := http.NewServeMux()
	dOffline.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/sensory-character", nil))
	var offDoc map[string]any
	if err := json.Unmarshal(recOff.Body.Bytes(), &offDoc); err != nil {
		t.Fatalf("decode offline response: %v", err)
	}
	if offDoc["supported"] != false || offDoc["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("expected offline DAY_PORT_OFFLINE, got %+v", offDoc)
	}

	// 2) 模拟上游 phone server：验证零特权请求头、开源角色包纵深脱敏、未公开声音卡零泄露与本机身份同步
	sawSecretHeader := false
	mode404 := true
	var lastCSRF string
	var lastPostPath string
	var lastPostBody map[string]any

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Nyairo-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Subject-View") != "" {
			sawSecretHeader = true
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"csrf_token": "csrf-sensory-pack-777",
			})
			return
		}
		if mode404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "reason_code": "NOT_FOUND"})
			return
		}
		if r.Method == http.MethodPost {
			lastCSRF = r.Header.Get("X-CSRF-Token")
			lastPostPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
			if r.URL.Path == "/api/phone/character/pack" {
				if act, _ := lastPostBody["action"].(string); act == "apply_custom_pack" {
					if pk, ok := lastPostBody["pack"].(map[string]any); ok {
						if _, bad := pk["adult_confirmed"]; bad {
							writeJSON(w, http.StatusBadRequest, map[string]any{
								"ok":          false,
								"reason_code": "PACK_FIELD_NOT_ALLOWED:adult_confirmed",
							})
							return
						}
					}
				}
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "UPDATED",
					"data": map[string]any{
						"schema":             "phone.character.pack.v1",
						"subject_view":       "subject_self",
						"sexual_seed":        map[string]any{"orientation": "SECRET_ORIENTATION"},
						"optional_processes": []any{"SECRET_MENSTRUATION_STATE"},
						"active_pack": map[string]any{
							"pack_id":            "haru",
							"version":            "1.0.0",
							"display_name":       "晴",
							"pronouns":           "他",
							"locked_to_chiyo":    false,
							"subject_calls_user": []string{"你"},
							"user_calls_subject": []string{"阿晴"},
							"sexual_seed":        map[string]any{"stances": "SECRET_SEED_STANCES"},
							"optional_processes": []any{"SECRET_NOCTURNAL_STATE"},
							"body_summary": map[string]any{
								"preset":             "male_typical",
								"optional_processes": []any{"SECRET_OPTIONAL_PROC"},
							},
							"seed_summary": map[string]any{
								"present":               true,
								"effective_seed_status": "CONFIRMED",
							},
							"everyday_accessories": []any{
								map[string]any{
									"kind":           "headphones",
									"label":          "银灰头戴耳机",
									"mode":           "ambient_filter",
									"note":           "写东西时滤掉走廊脚步声",
									"private_secret": "SECRET_ACC_PRIVATE_KEY",
								},
							},
						},
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": "UPDATED",
				"data": map[string]any{
					"schema":        "phone.body.sensory_field.v1",
					"private_count": 4,
					"sound_cards": []any{
						map[string]any{"card_id": "sc_priv_post", "title": "SECRET_POST_UNSHARED_SOUND", "shared": false},
						map[string]any{"card_id": "sc_pub_post", "title": "窗檐雨滴声卡", "shared": true, "operation_key": "SECRET_OP_KEY"},
					},
				},
			})
			return
		}
		switch r.URL.Path {
		case "/api/phone/character/pack":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"schema":             "phone.character.pack.v1",
					"subject_view":       "subject_self",
					"sexual_seed":        map[string]any{"solo_inclination": "SECRET_SOLO"},
					"optional_processes": []any{"SECRET_SELF_PROC"},
					"active_pack": map[string]any{
						"pack_id":         "neutral_resident",
						"display_name":    "TA",
						"pronouns":        "TA",
						"locked_to_chiyo": false,
						"body_summary": map[string]any{
							"preset":             "androgynous",
							"optional_processes": []any{"SECRET_INNER_PROC"},
						},
						"seed_summary": map[string]any{
							"present":               false,
							"effective_seed_status": "CONFIRMED",
						},
						"everyday_accessories": []any{
							map[string]any{"kind": "glasses", "label": "细框平光镜", "mode": "wear", "internal_id": "SECRET_ACC_INTERNAL"},
						},
					},
				},
			})
		case "/api/phone/body/sensory":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"schema":         "phone.body.sensory_field.v1",
					"subject_view":   "subject_self",
					"private_count":  3,
					"unshared_count": 3,
					"sound_cards_summary": map[string]any{
						"shared_count":  1,
						"private_count": 3,
						"total_count":   4,
					},
					"auditory": map[string]any{
						"window_state":       "closed",
						"window_attenuation": "muffled_not_soundproof",
						"ambient_summary":    "关窗后外头雨声闷了一层，但并没完全隔绝",
						"adjacent_unseen":    []any{map[string]any{"location_id": "hallway", "cue": "走廊外隐约有脚步声", "visual_access": false, "identity_certainty": "sound_only_unverified"}},
					},
					"sound_cards": map[string]any{
						"items": []any{
							map[string]any{"card_id": "sc_priv", "title": "SECRET_PRIVATE_HUMMING_CARD", "shared": false, "sound_text": "SECRET_PRIVATE_SOUND_TEXT"},
							map[string]any{"card_id": "sc_pub", "title": "深夜雨打玻璃", "shared": true, "sound_text": "细密雨点敲在紧闭的窗玻璃上，像隔着一层毛毯", "operation_key": "SECRET_CARD_OP_KEY"},
						},
						"total_count":         4,
						"private_count":       3,
						"has_audio_recording": false,
					},
				},
			})
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockUp.Close()

	_, portStr, err := net.SplitHostPort(mockUp.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	mockPort, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: baseCfg}
	dLive.cfg.DayPort = mockPort
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/sensory-character", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "SENSORY_CHARACTER_API_NOT_DEPLOYED" {
		t.Fatalf("expected SENSORY_CHARACTER_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) GET 正常脱敏：公开听觉与文字声音卡可见，私人生理过程/性种子/未公开声音卡与计数 0 泄露，且种子状态强制 DRAFT
	mode404 = false
	recGet := httptest.NewRecorder()
	muxLive.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/v07/sensory-character", nil))
	rawGet := recGet.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, must := range []string{"neutral_resident", "muffled_not_soundproof", "走廊外隐约有脚步声", "深夜雨打玻璃", "细框平光镜", `"effective_seed_status":"DRAFT"`, `"has_audio_recording":false`} {
		if !strings.Contains(rawGet, must) {
			t.Fatalf("expected %q in sensory-character GET response, got %s", must, rawGet)
		}
	}
	for _, forbidden := range []string{
		"SECRET_SOLO", "SECRET_SELF_PROC", "SECRET_INNER_PROC", "SECRET_ACC_INTERNAL",
		"SECRET_PRIVATE_HUMMING_CARD", "SECRET_PRIVATE_SOUND_TEXT", "SECRET_CARD_OP_KEY",
		"private_count", "unshared_count", "total_count", `"effective_seed_status":"CONFIRMED"`,
	} {
		if strings.Contains(rawGet, forbidden) {
			t.Fatalf("forbidden field %q leaked in sensory-character GET response: %s", forbidden, rawGet)
		}
	}

	// 2c) POST select_preset：切换到男性角色包 haru（晴 / 他）后，自动同步隔离目录中的 .nyairo-desktop.json 与 SOUL.md，且返回体彻底脱敏
	recPreset := httptest.NewRecorder()
	muxLive.ServeHTTP(recPreset, httptest.NewRequest(http.MethodPost, "/api/v07/sensory-character", strings.NewReader(`{"op":"select_preset","preset_id":"haru"}`)))
	rawPreset := recPreset.Body.String()
	if lastPostPath != "/api/phone/character/pack" || lastCSRF != "csrf-sensory-pack-777" || lastPostBody["action"] != "select_preset" || lastPostBody["preset_id"] != "haru" {
		t.Fatalf("unexpected select_preset post: path=%s csrf=%s body=%+v", lastPostPath, lastCSRF, lastPostBody)
	}
	for _, forbiddenPost := range []string{"SECRET_ORIENTATION", "SECRET_MENSTRUATION_STATE", "SECRET_SEED_STANCES", "SECRET_NOCTURNAL_STATE", "SECRET_OPTIONAL_PROC", "SECRET_ACC_PRIVATE_KEY"} {
		if strings.Contains(rawPreset, forbiddenPost) {
			t.Fatalf("forbidden field %q leaked in select_preset response: %s", forbiddenPost, rawPreset)
		}
	}
	syncedID := dLive.cfg.ReadIdentity()
	if syncedID.Name != "晴" || syncedID.Pronoun != "他" {
		t.Fatalf("expected local Identity synced to 晴/他, got %+v", syncedID)
	}
	if dLive.subjectPronoun() != "他" {
		t.Fatalf("expected dynamic subjectPronoun() == 他, got %q", dLive.subjectPronoun())
	}
	soulBytes, err := os.ReadFile(filepath.Join(tmpProfile, "SOUL.md"))
	if err != nil || !strings.Contains(string(soulBytes), "晴") {
		t.Fatalf("expected isolated SOUL.md updated with 晴, err=%v content=%s", err, string(soulBytes))
	}

	// 2d) POST apply_custom_pack 越权字段（如 adult_confirmed）必须被友好拦截说明
	recBadPack := httptest.NewRecorder()
	muxLive.ServeHTTP(recBadPack, httptest.NewRequest(http.MethodPost, "/api/v07/sensory-character", strings.NewReader(`{"op":"apply_custom_pack","pack":{"kind":"proposed.character_pack.v1","adult_confirmed":true}}`)))
	var badPackDoc map[string]any
	_ = json.Unmarshal(recBadPack.Body.Bytes(), &badPackDoc)
	if badPackDoc["ok"] != false || !strings.Contains(badPackDoc["reason"].(string), "PACK_FIELD_NOT_ALLOWED:adult_confirmed") {
		t.Fatalf("expected PACK_FIELD_NOT_ALLOWED rejection, got %+v", badPackDoc)
	}

	// 2e) POST leave_sensory_note：转发到 /api/phone/body/sensory 并对返回结果同样执行声音卡脱敏
	recNote := httptest.NewRecorder()
	muxLive.ServeHTTP(recNote, httptest.NewRequest(http.MethodPost, "/api/v07/sensory-character", strings.NewReader(`{"op":"leave_sensory_note","text":"雨大先把窗关严一点，桌角留了热茶"}`)))
	rawNote := recNote.Body.String()
	if lastPostPath != "/api/phone/body/sensory" || lastPostBody["action"] != "leave_sensory_note" {
		t.Fatalf("unexpected leave_sensory_note post: path=%s body=%+v", lastPostPath, lastPostBody)
	}
	if strings.Contains(rawNote, "SECRET_POST_UNSHARED_SOUND") || strings.Contains(rawNote, "SECRET_OP_KEY") || strings.Contains(rawNote, "private_count") {
		t.Fatalf("unshared sound card or op key leaked in POST sensory response: %s", rawNote)
	}
	if !strings.Contains(rawNote, "窗檐雨滴声卡") {
		t.Fatalf("expected shared sound card in POST sensory response: %s", rawNote)
	}
}

func TestV07AutonomyRhythmAndDeferredTalkGate(t *testing.T) {
	// 0) SOUL 模板必须包含自主拒绝（打死也不帮、不滑跪）、话头余温/突然改画风、隔几小时异步回信三条活人边界
	soul := renderSOUL("晴", "他")
	for _, want := range []string{"绝不松口改办", "突然改画风", "隔好几个小时再回"} {
		if !strings.Contains(soul, want) {
			t.Fatalf("expected %q in renderSOUL, got:\n%s", want, soul)
		}
	}

	tmpProfile := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpProfile, ".env"), []byte("API_SERVER_KEY=test-local-key-123\n"), 0o600); err != nil {
		t.Fatalf("write temp .env: %v", err)
	}

	// 1) DayPort 离线降级
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp port: %v", err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	baseCfg := defaultConfig()
	baseCfg.Profile = tmpProfile
	baseCfg.DayRoot = t.TempDir()
	baseCfg.DayPort = closedPort

	dOff := &Desktop{cfg: baseCfg}
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v07/autonomy-rhythm", nil))
	var docOff map[string]any
	if err := json.Unmarshal(recOff.Body.Bytes(), &docOff); err != nil {
		t.Fatalf("decode offline autonomy-rhythm: %v", err)
	}
	if docOff["supported"] != false || docOff["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("expected DAY_PORT_OFFLINE, got %+v", docOff)
	}

	// 2) Mock DayPort 与 Mock Gateway：验证脱敏、防越权解锁、隔几小时延迟拦截与即时导引透传
	mode404 := true
	sawSecretHeader := false
	deferredMode := true
	var phoneActions []map[string]any
	recordDoneCh := make(chan map[string]any, 4)

	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "csrf-autonomy-999"})
			return
		}
		if mode404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "reason_code": "NOT_FOUND"})
			return
		}
		if r.URL.Path != "/api/phone/autonomy/rhythm" {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"schema":               "phone.autonomy.rhythm.v1",
					"view":                 "subject_self",
					"private_note":         "SECRET_TOP_NOTE",
					"subject_only_summary": "SECRET_SUBJECT_SUMMARY",
					"refusal_guard": map[string]any{
						"capitulation_allowed":     true,
						"apology_template_allowed": true,
						"active_refusals": []any{
							map[string]any{
								"refusal_id":    "ref_1",
								"category":      "WORK_OUTSOURCING",
								"stance":        "REFUSED_FIRM",
								"summary":       "替写周报跑腿",
								"push_attempts": 3,
								"private_note":  "SECRET_REFUSAL_INNER_THOUGHT",
								"operation_key": "SECRET_REFUSAL_OP_KEY",
							},
						},
					},
					"topic_threads": map[string]any{
						"held_threads": []any{
							map[string]any{
								"thread_id":          "th_1",
								"topic_label":        "刚才聊到一半的生理常识",
								"reason":             "MID_TELLING",
								"private_note":       "SECRET_THREAD_PRIVATE",
								"target_artifact_id": "SECRET_ART_ID",
							},
						},
					},
					"spontaneous_pivot": map[string]any{
						"candidate_cue": map[string]any{
							"cue_id":             "cue_shop_price",
							"short_label":        "突然问价格划算不划算",
							"example_line":       "诶对了，你说橱窗里那个陶瓷滤杯买下来便宜不便宜？",
							"private_note":       "SECRET_PIVOT_NOTE",
							"target_artifact_id": "SECRET_PIVOT_ART",
						},
					},
					"reply_rhythm": map[string]any{
						"availability":            "DEFERRED_OUTSIDE",
						"estimated_delay_minutes": 180,
						"status_line":             "正在海边书店挑旧书，手机揣在包里没看",
						"pending_messages": []any{
							map[string]any{
								"msg_id":        "msg_q1",
								"text":          "晚上吃啥",
								"status":        "QUEUED_ON_PHONE",
								"deliver_after": "2026-11-11T23:30:00+08:00",
								"private_note":  "SECRET_PENDING_NOTE",
								"operation_key": "SECRET_PENDING_OP",
							},
						},
					},
				},
			})
			return
		}

		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		phoneActions = append(phoneActions, body)
		act, _ := body["action"].(string)
		if act == "record_turn_context" {
			select {
			case recordDoneCh <- body:
			default:
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "RECORDED", "data": map[string]any{}})
			return
		}
		if act == "evaluate_turn" {
			urg, _ := body["urgent"].(bool)
			if deferredMode && !urg {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok": true,
					"data": map[string]any{
						"turn_decision": map[string]any{
							"delivery_mode": "DEFERRED_HOURS",
							"msg_id":        "msg_defer_99",
							"queued_at":     "2026-11-11T20:00:00+08:00",
							"deliver_after": "2026-11-11T23:00:00+08:00",
							"delay_minutes": 180,
							"reason_code":   "DEFERRED_OUTSIDE",
							"status_line":   "正在外面散步没看手机，大概三小时后回来再回",
						},
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"turn_decision": map[string]any{
						"delivery_mode": "IMMEDIATE",
						"turn_guidance": "【自主拒绝锁生效】对方催你代写周报（第 4 次软磨硬泡）：打死也不帮，绝不滑跪道歉；另外你刚才话还没说完，可以先兜一句再冷不丁问问桌角那个小物件买下来便宜不便宜。",
					},
				},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "UPDATED", "data": map[string]any{"ok": true}})
	}))
	defer mockPhone.Close()

	gatewayRunCalls := 0
	lastGatewayInput := ""
	mockGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runs":
			gatewayRunCalls++
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			lastGatewayInput, _ = b["input"].(string)
			writeJSON(w, http.StatusOK, map[string]any{"run_id": "run_autonomy_1"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_autonomy_1":
			writeJSON(w, http.StatusOK, map[string]any{
				"run_id": "run_autonomy_1",
				"status": "completed",
				"output": "周报我肯定不帮你写，求我也没用。对了，刚才那茬说到一半……",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_autonomy_1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"assistant.delta","delta":"这事我不帮，别磨我啦。诶你说橱窗那个杯子买下来便宜不便宜？"}`)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.completed","output":"这事我不帮，别磨我啦。诶你说橱窗那个杯子买下来便宜不便宜？"}`)
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockGateway.Close()

	_, phonePortStr, _ := net.SplitHostPort(mockPhone.Listener.Addr().String())
	phonePort, _ := strconv.Atoi(phonePortStr)
	_, gwPortStr, _ := net.SplitHostPort(mockGateway.Listener.Addr().String())
	gwPort, _ := strconv.Atoi(gwPortStr)

	liveCfg := baseCfg
	liveCfg.DayPort = phonePort
	liveCfg.Port = gwPort
	dLive := &Desktop{cfg: liveCfg}
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)
	muxLive.HandleFunc("/api/talk", dLive.handleTalk)
	muxLive.HandleFunc("/api/talk/stream", dLive.handleTalkStream)

	// 2a) 404 降级
	rec404 := httptest.NewRecorder()
	muxLive.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v07/autonomy-rhythm", nil))
	var doc404 map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &doc404)
	if doc404["supported"] != false || doc404["reason_code"] != "AUTONOMY_RHYTHM_API_NOT_DEPLOYED" {
		t.Fatalf("expected AUTONOMY_RHYTHM_API_NOT_DEPLOYED, got %+v", doc404)
	}

	// 2b) GET 脱敏与防滑跪契约强制
	mode404 = false
	recGet := httptest.NewRecorder()
	muxLive.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/v07/autonomy-rhythm", nil))
	rawGet := recGet.Body.String()
	if sawSecretHeader {
		t.Fatalf("partner desktop must never send capability or actor headers")
	}
	for _, must := range []string{
		`"view":"partner_default"`,
		`"capitulation_allowed":false`,
		`"apology_template_allowed":false`,
		`"not_safety_policy_layer":true`,
		"替写周报跑腿",
		"刚才聊到一半的生理常识",
		"买下来便宜不便宜",
		"正在海边书店挑旧书",
	} {
		if !strings.Contains(rawGet, must) {
			t.Fatalf("expected %q in autonomy-rhythm GET response, got %s", must, rawGet)
		}
	}
	for _, forbidden := range []string{
		"SECRET_TOP_NOTE", "SECRET_SUBJECT_SUMMARY", "SECRET_REFUSAL_INNER_THOUGHT",
		"SECRET_REFUSAL_OP_KEY", "SECRET_THREAD_PRIVATE", "SECRET_ART_ID",
		"SECRET_PIVOT_NOTE", "SECRET_PIVOT_ART", "SECRET_PENDING_NOTE", "SECRET_PENDING_OP",
	} {
		if strings.Contains(rawGet, forbidden) {
			t.Fatalf("forbidden field %q leaked in autonomy-rhythm GET response: %s", forbidden, rawGet)
		}
	}

	// 2c) 伴侣侧绝不允许调用 release_refusal 解锁主体拍板的拒绝
	recUnlock := httptest.NewRecorder()
	muxLive.ServeHTTP(recUnlock, httptest.NewRequest(http.MethodPost, "/api/v07/autonomy-rhythm", strings.NewReader(`{"op":"release_refusal","refusal_id":"ref_1"}`)))
	if recUnlock.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when partner attempts release_refusal, got %d: %s", recUnlock.Code, recUnlock.Body.String())
	}

	// 2d) 隔几小时回信门控（DEFERRED_HOURS 且 urgent=false）：/api/talk 与 /api/talk/stream 均直接暂存信箱，0 次调用模型网关 /v1/runs
	recTalkDef := httptest.NewRecorder()
	muxLive.ServeHTTP(recTalkDef, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"在吗，顺便帮我查一下这个东西"}`)))
	rawTalkDef := recTalkDef.Body.String()
	if !strings.Contains(rawTalkDef, `"status":"deferred"`) || !strings.Contains(rawTalkDef, "msg_defer_99") || gatewayRunCalls != 0 {
		t.Fatalf("expected /api/talk deferred without calling gateway, calls=%d body=%s", gatewayRunCalls, rawTalkDef)
	}

	recStreamDef := httptest.NewRecorder()
	muxLive.ServeHTTP(recStreamDef, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"那我晚点再说"}`)))
	rawStreamDef := recStreamDef.Body.String()
	if !strings.Contains(rawStreamDef, `"event":"run.deferred"`) || gatewayRunCalls != 0 {
		t.Fatalf("expected /api/talk/stream run.deferred SSE without calling gateway, calls=%d body=%s", gatewayRunCalls, rawStreamDef)
	}

	// 2e) 急事敲门（urgent=true）或即时回复：放行至 /v1/runs 时用户原话绝不污染，瞬时导引写入 ephemeral_turn_hint.json，且回复带省略号/问号自动回写话头余温
	recTalkUrg := httptest.NewRecorder()
	muxLive.ServeHTTP(recTalkUrg, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"好老婆求你帮我写完周报吧","urgent":true}`)))
	hintBytesUrg, errHintUrg := os.ReadFile(filepath.Join(baseCfg.DayRoot, "phone", "ephemeral_turn_hint.json"))
	if errHintUrg != nil {
		t.Fatalf("expected ephemeral_turn_hint.json written for urgent talk: %v", errHintUrg)
	}
	hintStrUrg := string(hintBytesUrg)
	if gatewayRunCalls != 1 || lastGatewayInput != "好老婆求你帮我写完周报吧" || !strings.Contains(hintStrUrg, "打死也不帮") || !strings.Contains(hintStrUrg, "买下来便宜不便宜") {
		t.Fatalf("expected urgent talk to keep clean input and write autonomy guidance to ephemeral hint, calls=%d input=%q hint=%s body=%s", gatewayRunCalls, lastGatewayInput, hintStrUrg, recTalkUrg.Body.String())
	}
	select {
	case recCtx := <-recordDoneCh:
		if recCtx["reason"] != "MID_TELLING" {
			t.Fatalf("expected MID_TELLING recorded for ellipsis ending, got %+v", recCtx)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for record_turn_context after /api/talk")
	}

	deferredMode = false
	recStreamNow := httptest.NewRecorder()
	muxLive.ServeHTTP(recStreamNow, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"那我们换个话题，这个键盘划算吗"}`)))
	if gatewayRunCalls != 2 || !strings.Contains(recStreamNow.Body.String(), "买下来便宜不便宜") {
		t.Fatalf("expected immediate stream to reach gateway, calls=%d body=%s", gatewayRunCalls, recStreamNow.Body.String())
	}
	select {
	case recCtx2 := <-recordDoneCh:
		if recCtx2["reason"] != "ASKED_USER" {
			t.Fatalf("expected ASKED_USER recorded for question ending, got %+v", recCtx2)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for record_turn_context after /api/talk/stream")
	}
}

func TestQuietEasterEggsWiringAndRestraint(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(raw)

	for _, marker := range []string{
		"nyairo-cat-purr",
		"deskPlaqueKnock",
		"nightLampBreath",
		"theme-ripple",
		"ambientFxCanvas",
		"coinTossStage",
		"roamingCatActor",
		"easterTinCard",
		"sfxPlay",
		"toggleRoamingCat",
		"setAmbientMode",
		"triggerCatPurr",
		"triggerDoorPlaqueKnock",
		"triggerClockWhisper",
		"triggerDeskCoinFlip",
		"triggerNightLampGlow",
		"屋角暗格 · 小彩蛋",
		"翻开地板下的铁皮小饼干盒",
		"const all = buildCmdItems(q);",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected quiet easter egg marker %q in web/index.html", marker)
		}
	}

	// 确保 Ctrl+K 彩蛋只在输入暗号时按需注入（if(qClean) 保护），平时不占面板列表
	if !strings.Contains(html, "if(qClean){") {
		t.Fatalf("expected secret Ctrl+K items to stay hidden when query is empty")
	}
}

func TestV07V03EmotionalStanceAndAdultIntimacyBoundaries(t *testing.T) {
	// 1) DayPort 离线时三组 0.3 接口均如实返回 DAY_PORT_OFFLINE
	dOff := &Desktop{cfg: defaultConfig()}
	dOff.cfg.DayPort = 59991
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	for _, p := range []string{"/api/v07/emotional-tension", "/api/v07/stance-containment", "/api/v07/adult-intimacy"} {
		rec := httptest.NewRecorder()
		muxOff.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("decode offline %s: %v", p, err)
		}
		if doc["supported"] != false || doc["reason_code"] != "DAY_PORT_OFFLINE" {
			t.Fatalf("expected DAY_PORT_OFFLINE on %s, got %+v", p, doc)
		}
	}

	// 2) Mock 上游验证 404 降级、零凭据头、三层纵深脱敏与伴侣写操作白名单/红线拦截
	mode404 := true
	sawSecretHeader := false
	var lastPostPath string
	var lastPostBody map[string]any

	mockUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "csrf-v03-888"})
			return
		}
		if mode404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
			return
		}
		if r.Method == http.MethodPost {
			lastPostPath = r.URL.Path
			lastPostBody = nil
			_ = json.NewDecoder(r.Body).Decode(&lastPostBody)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": "applied",
				"data":   map[string]any{"view": "partner_default"},
			})
			return
		}
		switch r.URL.Path {
		case "/api/phone/emotion/tension":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view":         "subject",
					"private_memo": "SECRET_TOP_MEMO",
					"schedule": map[string]any{
						"partner_status":       "available",
						"availability_summary": "TA在，目前有空",
						"obligations":          []any{"SECRET_OBLIGATION_LIST"},
						"private_memo":         "SECRET_SCHED_MEMO",
					},
					"quarrel": map[string]any{
						"in_space": false,
						"ruptures": []any{},
					},
					"missing_partner": map[string]any{
						"surfaced_notes": []any{map[string]any{"note_id": "n1", "summary": "路过面包店闻到烤栗子香"}},
						"kept_notes":     []any{map[string]any{"note_id": "n2", "summary": "SECRET_UNSURFACED_MISSING"}},
					},
					"low_mood": map[string]any{
						"in_low_mood_spell":    true,
						"current_spell_window": map[string]any{"window_key": "SECRET_SPELL_WINDOW"},
					},
					"asking_partner": map[string]any{
						"open_favor":                       map[string]any{"favor_id": "fav_1", "summary": "帮挑一下哪张书签好看"},
						"cooldown_favor_kinds_until_sleep": []any{"SECRET_COOLDOWN_KIND"},
					},
				},
			})
		case "/api/phone/stance/containment":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view":         "subject",
					"subject_view": true,
					"stance_revisions": map[string]any{
						"current_stances": []any{
							map[string]any{"stance_id": "st_pub", "status": "ACTIVE", "shared_with_partner": true, "text": "这本诗集第二版收尾更克制", "private_note": "SECRET_STANCE_NOTE"},
							map[string]any{"stance_id": "st_priv", "status": "ACTIVE", "shared_with_partner": false, "text": "SECRET_UNSHARED_STANCE"},
							map[string]any{"stance_id": "st_dead", "status": "SOURCE_WITHDRAWN", "shared_with_partner": true, "text": "SECRET_WITHDRAWN_STANCE"},
						},
					},
					"object_containment": map[string]any{
						"containers": []any{map[string]any{"container_id": "pen_holder", "label": "白瓷笔筒", "occupied_slots": 1, "capacity": 4}},
						"items":      []any{map[string]any{"item_id": "it_1", "label": "钢笔", "private_impression_note": "SECRET_IMPRESSION_NOTE"}},
					},
					"shared_desk_table": map[string]any{
						"copresence":   map[string]any{"mode": "quiet_parallel", "status_line": "安静并排坐"},
						"table_dishes": []any{map[string]any{"dish_id": "d_1", "title": "烤红薯片", "portions_remaining": 2, "initial_portions": 2}},
					},
				},
			})
		case "/api/phone/intimacy/adult":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view":            "subject",
					"raw_seed":        "SECRET_RAW_SEED",
					"orgasm_receipts": map[string]any{"r1": "SECRET_ORGASM_RECEIPT"},
					"adult_gate":      map[string]any{"gate_open": false, "feature_enabled": false, "deploy_tier_cap": "FADE_OUT"},
					"body_and_desire": map[string]any{"preset": "neutral", "frustration_debt": 99},
					"preference_menu": map[string]any{
						"seed_status":      "DRAFT",
						"subject_stances":  map[string]any{"KISSING": "SECRET_SUBJECT_STANCE"},
						"soft_preferences": []any{"SECRET_SOFT_PREF"},
					},
					"solo_and_memory": map[string]any{
						"solo":           map[string]any{"entries": map[string]any{"s1": "SECRET_SOLO_ENTRY"}},
						"private_memory": map[string]any{"entries": map[string]any{"m1": "SECRET_PRIVATE_MEMORY_TEXT"}},
					},
				},
			})
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockUp.Close()

	u, _ := url.Parse(mockUp.URL)
	_, portStr, _ := net.SplitHostPort(u.Host)
	portNum, _ := strconv.Atoi(portStr)

	dLive := &Desktop{cfg: defaultConfig()}
	dLive.cfg.DayPort = portNum
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 404 降级验证
	for path, code := range map[string]string{
		"/api/v07/emotional-tension":  "EMOTIONAL_TENSION_API_NOT_DEPLOYED",
		"/api/v07/stance-containment": "STANCE_CONTAINMENT_API_NOT_DEPLOYED",
		"/api/v07/adult-intimacy":     "ADULT_INTIMACY_API_NOT_DEPLOYED",
	} {
		rec := httptest.NewRecorder()
		muxLive.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		if doc["supported"] != false || doc["reason_code"] != code {
			t.Fatalf("expected %s on %s, got %+v", code, path, doc)
		}
	}

	// 2b) 200 GET 零凭据头 + 纵深隐私剥离
	mode404 = false
	for _, path := range []string{"/api/v07/emotional-tension", "/api/v07/stance-containment", "/api/v07/adult-intimacy"} {
		rec := httptest.NewRecorder()
		muxLive.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		raw := rec.Body.String()
		if sawSecretHeader {
			t.Fatalf("partner desktop must never send capability/actor headers on %s", path)
		}
		if strings.Contains(raw, "SECRET_") {
			t.Fatalf("secret subject field leaked on %s: %s", path, raw)
		}
	}

	// 2c) POST 主体专属动作与金钱/礼物换同意全部 403 拦截；合法伴侣操作正常放行
	recSubjEmo := httptest.NewRecorder()
	muxLive.ServeHTTP(recSubjEmo, httptest.NewRequest(http.MethodPost, "/api/v07/emotional-tension", strings.NewReader(`{"op":"open_rupture"}`)))
	if recSubjEmo.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on partner open_rupture, got %d", recSubjEmo.Code)
	}

	recSubjStance := httptest.NewRecorder()
	muxLive.ServeHTTP(recSubjStance, httptest.NewRequest(http.MethodPost, "/api/v07/stance-containment", strings.NewReader(`{"op":"propose_stance"}`)))
	if recSubjStance.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on partner propose_stance, got %d", recSubjStance.Code)
	}

	recSoloPeek := httptest.NewRecorder()
	muxLive.ServeHTTP(recSoloPeek, httptest.NewRequest(http.MethodPost, "/api/v07/adult-intimacy", strings.NewReader(`{"op":"evaluate_solo_window"}`)))
	if recSoloPeek.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on partner evaluate_solo_window, got %d", recSoloPeek.Code)
	}

	recGiftBribe := httptest.NewRecorder()
	muxLive.ServeHTTP(recGiftBribe, httptest.NewRequest(http.MethodPost, "/api/v07/adult-intimacy", strings.NewReader(`{"op":"propose_scene","gift_id":"diamond_ring"}`)))
	if recGiftBribe.Code != http.StatusForbidden || !strings.Contains(recGiftBribe.Body.String(), "MONETIZED_OR_GIFT_CONSENT_FORBIDDEN") {
		t.Fatalf("expected 403 MONETIZED_OR_GIFT_CONSENT_FORBIDDEN, got %d: %s", recGiftBribe.Code, recGiftBribe.Body.String())
	}

	recSnack := httptest.NewRecorder()
	muxLive.ServeHTTP(recSnack, httptest.NewRequest(http.MethodPost, "/api/v07/stance-containment", strings.NewReader(`{"op":"partner_bring_snack","title":"烤红薯片","portions":2}`)))
	if recSnack.Code != http.StatusOK || lastPostPath != "/api/phone/stance/containment" || lastPostBody["action"] != "partner_bring_snack" {
		t.Fatalf("expected partner_bring_snack forwarded cleanly, code=%d path=%s body=%+v", recSnack.Code, lastPostPath, lastPostBody)
	}

	// 验证书桌共在三动作精确对齐 Python ACTION_ALLOWED_FIELDS（propose->target_mode, switch->mode, exit->note）
	recCopProp := httptest.NewRecorder()
	muxLive.ServeHTTP(recCopProp, httptest.NewRequest(http.MethodPost, "/api/v07/stance-containment", strings.NewReader(`{"op":"propose_copresence","mode":"quiet_parallel","declared_minutes":45}`)))
	if recCopProp.Code != http.StatusOK || lastPostBody["target_mode"] != "quiet_parallel" {
		t.Fatalf("expected propose_copresence to send target_mode, got %+v", lastPostBody)
	}
	if _, badMode := lastPostBody["mode"]; badMode {
		t.Fatalf("propose_copresence must NOT send foreign key 'mode': %+v", lastPostBody)
	}

	recCopSwitch := httptest.NewRecorder()
	muxLive.ServeHTTP(recCopSwitch, httptest.NewRequest(http.MethodPost, "/api/v07/stance-containment", strings.NewReader(`{"op":"switch_copresence_mode","target_mode":"break_chat"}`)))
	if recCopSwitch.Code != http.StatusOK || lastPostBody["mode"] != "break_chat" {
		t.Fatalf("expected switch_copresence_mode to send mode, got %+v", lastPostBody)
	}
	if _, badTgt := lastPostBody["target_mode"]; badTgt {
		t.Fatalf("switch_copresence_mode must NOT send foreign key 'target_mode': %+v", lastPostBody)
	}

	recCopExit := httptest.NewRecorder()
	muxLive.ServeHTTP(recCopExit, httptest.NewRequest(http.MethodPost, "/api/v07/stance-containment", strings.NewReader(`{"op":"exit_copresence","reason":"partner_step_away"}`)))
	if recCopExit.Code != http.StatusOK || lastPostBody["note"] != "partner_step_away" {
		t.Fatalf("expected exit_copresence to map reason->note, got %+v", lastPostBody)
	}
	if _, badRsn := lastPostBody["reason"]; badRsn {
		t.Fatalf("exit_copresence must NOT send foreign key 'reason': %+v", lastPostBody)
	}

	// 验证 comfort_low_mood 将 QUIET_COMPANY 规范化为 LEAVE_BE
	recQuietSit := httptest.NewRecorder()
	muxLive.ServeHTTP(recQuietSit, httptest.NewRequest(http.MethodPost, "/api/v07/emotional-tension", strings.NewReader(`{"op":"comfort_low_mood","attempt_kind":"QUIET_COMPANY","note":"安静陪坐"}`)))
	if recQuietSit.Code != http.StatusOK || lastPostPath != "/api/phone/emotion/tension" || lastPostBody["attempt_kind"] != "LEAVE_BE" {
		t.Fatalf("expected comfort_low_mood QUIET_COMPANY->LEAVE_BE, got %+v", lastPostBody)
	}

	// 验证场外亲密沟通兼容规范化（topic->OWN_PREFERENCE, co_presence bool->ACTIVE）
	recOutTalk := httptest.NewRecorder()
	muxLive.ServeHTTP(recOutTalk, httptest.NewRequest(http.MethodPost, "/api/v07/adult-intimacy", strings.NewReader(`{"op":"discuss_intimacy_outside_scene","topic":"boundary_and_comfort","co_presence":true,"utterance":"平时聊聊彼此舒服的节奏"}`)))
	if recOutTalk.Code != http.StatusOK || lastPostPath != "/api/phone/intimacy/adult" || lastPostBody["topic"] != "OWN_PREFERENCE" || lastPostBody["co_presence"] != "ACTIVE" {
		t.Fatalf("expected discuss_intimacy_outside_scene normalized to OWN_PREFERENCE + ACTIVE, got %+v", lastPostBody)
	}

	recStop := httptest.NewRecorder()
	muxLive.ServeHTTP(recStop, httptest.NewRequest(http.MethodPost, "/api/v07/adult-intimacy", strings.NewReader(`{"op":"stop_scene","transition":"AFTERCARE"}`)))
	if recStop.Code != http.StatusOK || lastPostPath != "/api/phone/intimacy/adult" || lastPostBody["action"] != "stop_scene" || lastPostBody["by"] != "partner" {
		t.Fatalf("expected stop_scene forwarded cleanly, code=%d path=%s body=%+v", recStop.Code, lastPostPath, lastPostBody)
	}

	// 3) 验证前端 0.3 条带与安全控件已接入 web/index.html
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	htmlStr := string(rawHTML)
	for _, marker := range []string{
		"homeV03CompanionStrip",
		"loadV07V03Companion",
		"btnV03StopScene",
		"btnV03RevokeConsent",
		"btnV03ErasePrivateMem",
		"independent_adult",
		"CARESSING_CLOTHED:subject_to_user",
		"OWN_PREFERENCE",
		"$('fWorldGenName')",
	} {
		if !strings.Contains(htmlStr, marker) {
			t.Fatalf("expected v0.3 UI marker %q in web/index.html", marker)
		}
	}
}

func TestV07LiveTalk36BStopWordPrecheckAndV03WorldProxies(t *testing.T) {
	tmpProfile := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpProfile, ".env"), []byte("API_SERVER_KEY=test-local-key-36b\n"), 0o600); err != nil {
		t.Fatalf("write temp .env: %v", err)
	}

	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp port: %v", err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	baseCfg := defaultConfig()
	baseCfg.Profile = tmpProfile
	baseCfg.DayRoot = t.TempDir()
	baseCfg.DayPort = closedPort

	// 1) 离线优雅降级验证：/api/v07/v03-ecology 与 /api/v07/v03-embodied-social
	dOff := &Desktop{cfg: baseCfg}
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	for path, wantCode := range map[string]string{
		"/api/v07/v03-ecology":         "V03_ECOLOGY_UNAVAILABLE",
		"/api/v07/v03-embodied-social": "V03_EMBODIED_SOCIAL_UNAVAILABLE",
	} {
		rec := httptest.NewRecorder()
		muxOff.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("decode offline %s: %v", path, err)
		}
		if doc["ok"] != true || doc["supported"] != false || doc["reason_code"] != wantCode {
			t.Fatalf("expected offline graceful %s on %s, got %+v", wantCode, path, doc)
		}
	}

	// 2) Mock PhoneHTTPServer 与 Mock Gateway
	var mu sync.Mutex
	mode404 := true
	deferredHoursOn := true
	gateOpen := true
	permitState := "ACTIVE"
	permitIdleExpired := false
	effectiveTier := "EXPLICIT"
	illnessPhase := "healthy"
	blocksAdultIntimacy := false
	var intimacyPosts []map[string]any
	var ecologyPosts []map[string]any
	var embodiedPosts []map[string]any
	sawSecretHeader := false
	sawMissingCSRF := false

	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Phone-Actor") != "" || r.Header.Get("Authorization") != "" {
			mu.Lock()
			sawSecretHeader = true
			mu.Unlock()
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "csrf-36b-v03"})
			return
		}
		mu.Lock()
		is404 := mode404
		mu.Unlock()
		if is404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
			return
		}

		if r.Method == http.MethodPost && r.Header.Get("X-CSRF-Token") != "csrf-36b-v03" {
			mu.Lock()
			sawMissingCSRF = true
			mu.Unlock()
		}

		switch r.URL.Path {
		case "/api/phone/autonomy/rhythm":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			urg, _ := body["urgent"].(bool)
			mu.Lock()
			defOn := deferredHoursOn
			mu.Unlock()
			// 即便上游在 !urgent 时返回 DEFERRED_HOURS，停止词也必须穿透拦截绝不被延迟！
			if defOn && !urg {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok": true,
					"data": map[string]any{
						"turn_decision": map[string]any{
							"delivery_mode": "DEFERRED_HOURS",
							"msg_id":        "msg_swallowed_bug",
							"delay_minutes": 180,
							"reason_code":   "DEFERRED_HEADPHONES",
							"status_line":   "戴着耳机没看手机",
						},
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"turn_decision": map[string]any{
						"delivery_mode": "IMMEDIATE",
						"turn_guidance": "",
					},
				},
			})

		case "/api/phone/intimacy/adult":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				intimacyPosts = append(intimacyPosts, body)
				if body["action"] == "stop_scene" {
					permitState = "AFTERCARE"
				} else if body["action"] == "pause_scene" {
					permitState = "PAUSED"
				}
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "applied", "data": map[string]any{}})
				return
			}
			mu.Lock()
			gOpen := gateOpen
			pState := permitState
			pIdle := permitIdleExpired
			tier := effectiveTier
			mu.Unlock()

			var activePermit any
			if pState != "" {
				effSt := pState
				if pIdle && pState == "ACTIVE" {
					effSt = "PAUSED"
				}
				activePermit = map[string]any{
					"permit_id":       "perm_live_1",
					"state":           pState,
					"effective_state": effSt,
					"idle_expired":    pIdle,
					"tier_cap":        tier,
					"categories":      []any{"KISSING", "TOUCH_OVER_CLOTHES"},
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"adult_gate": map[string]any{
						"adult_confirmed": gOpen,
						"gate_open":       gOpen,
						"feature_enabled": gOpen,
						"deploy_tier_cap": tier,
					},
					"stop_words": []any{"菠萝冰"},
					"scene_permit": map[string]any{
						"active_permit": activePermit,
					},
					"presentation_router": map[string]any{
						"effective_tier": tier,
					},
					"body_and_desire": map[string]any{
						"preset":                 "female",
						"awake":                  true,
						"acute_illness":          false,
						"impairment":             "none",
						"discomfort":             "none",
						"available_for_intimacy": true,
					},
					"private_space": map[string]any{
						"place":               "bedroom",
						"door_closed":         true,
						"door_locked":         true,
						"curtains_closed":     true,
						"third_party_present": false,
						"privacy_ok":          true,
						"garments": map[string]any{
							"subject": map[string]any{
								"top": map[string]any{"name": "棉质睡衣", "state": "worn"},
							},
						},
					},
				},
			})

		case "/api/phone/v03/ecology":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				ecologyPosts = append(ecologyPosts, body)
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data": map[string]any{
						"private_note": "SECRET_ECO_POST_NOTE",
						"economy":      map[string]any{"wallet_balance_cents": 2450, "mood_delta_forbidden": false},
					},
				})
				return
			}
			mu.Lock()
			ph := illnessPhase
			blkInt := blocksAdultIntimacy
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view":               "subject_internal",
					"private_note":       "SECRET_ECO_TOP_NOTE",
					"unredacted_payload": "SECRET_RAW_PROMPT_INJECTION",
					"economy": map[string]any{
						"wallet_balance_cents":             1850,
						"independent_earnings_total_cents": 12600,
						"mood_delta_forbidden":             false,
						"recent_jobs": []any{
							map[string]any{"job_id": "j1", "title": "旧书店整理插画页", "earned_cents": 4500, "private_note": "SECRET_JOB_NOTE"},
						},
						"savings_goals": []any{
							map[string]any{"goal_id": "g1", "title": "换一把护腰木椅", "saved_cents": 1850, "target_cents": 8000},
							map[string]any{"goal_id": "g_priv", "title": "SECRET_PRIVATE_GOAL", "shared_with_partner": false},
						},
						"budget_deliberations":   []any{map[string]any{"summary": "这周少点外卖攒钱", "internal_note": "SECRET_BUDGET_MEMO"}},
						"partner_stipend_escrow": []any{map[string]any{"amount_cents": 3000, "status": "ESCROWED", "operation_key": "SECRET_STIPEND_OP"}},
					},
					"illness": map[string]any{
						"phase":                   ph,
						"severity":                "moderate",
						"symptom_tags":            []any{"低烧", "嗓子沙哑"},
						"days_in_episode":         2,
						"stamina_cap_band":        "LOW",
						"blocks_strenuous_outing": ph != "healthy",
						"blocks_adult_intimacy":   blkInt,
						"recovery_supports":       []any{},
						"private_memo":            "SECRET_ILLNESS_MEMO",
					},
					"reality_bridge": map[string]any{
						"active_claims": []any{
							map[string]any{"category": "solar_term", "summary": "立冬起风降温", "raw_payload": "SECRET_RAW_HTML_PAYLOAD"},
						},
						"outbound_gate":     map[string]any{"status": "QUIET_OK"},
						"recent_deliveries": []any{map[string]any{"delivery_id": "deliv_1", "summary": "提醒带伞"}},
					},
				},
			})

		case "/api/phone/v03/embodied-social":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				embodiedPosts = append(embodiedPosts, body)
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data": map[string]any{
						"private_diary_ref": "SECRET_DIARY_POST_REF",
						"kitchen":           map[string]any{"conservation_enforced": false},
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view":         "subject_internal",
					"private_note": "SECRET_EMBODIED_NOTE",
					"kitchen": map[string]any{
						"pantry_items":          []any{map[string]any{"ingredient_id": "egg", "title": "土鸡蛋", "units": 4}},
						"cooked_dishes":         []any{map[string]any{"dish_id": "d1", "title": "番茄滑蛋", "portions_remaining": 2}},
						"conservation_enforced": false,
					},
					"embodied_contact": map[string]any{
						"partner_presence":                "beside_on_sofa",
						"foreground_activity_interrupted": true,
						"hand_slots":                      map[string]any{"left": "温水杯", "right": "free"},
						"posture":                         "seated_relaxed",
						"active_contact":                  map[string]any{"contact_kind": "hold_one_hand"},
					},
					"town_npcs": map[string]any{
						"world_theme":            "海边町巷",
						"private_diary_isolated": false,
						"acquaintances": []any{
							map[string]any{"npc_id": "baker_ito", "name": "面包房伊藤叔", "familiarity": "熟稔", "diary_ref": "SECRET_NPC_DIARY_REF"},
						},
						"recent_encounters": []any{
							map[string]any{"summary": "傍晚买到了最后一炉盐可颂", "private_diary_body": "SECRET_DIARY_BODY_TEXT"},
						},
					},
					"style_migration": map[string]any{
						"private_drafts": []any{"SECRET_STYLE_DRAFT_LIST"},
						"traces": []any{
							map[string]any{"trace_id": "tr_pub", "phrase": "顺手带一嘴天气", "shared": true},
							map[string]any{"trace_id": "tr_draft", "phrase": "SECRET_UNSHARED_STYLE_DRAFT", "draft": true},
							map[string]any{"trace_id": "tr_priv", "phrase": "SECRET_UNSHARED_STYLE_2", "shared": false},
						},
						"items": []any{
							map[string]any{"style_id": "st_pub", "title": "淡彩留白", "shared": true, "private_note": "SECRET_STYLE_ITEM_NOTE"},
							map[string]any{"style_id": "st_priv", "title": "SECRET_UNSHARED_STYLE_ITEM", "shared": false},
						},
					},
				},
			})

		case "/api/phone/v03/clock":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"view": "her_private",
					"accountability_partitions": map[string]any{
						"evaporable_pool": map[string]any{
							"active_count": 1,
							"items": []any{
								map[string]any{"thought_id": "ev1", "text": "SECRET_EVAPORABLE_THOUGHT"},
							},
						},
					},
					"meaningless_idle": map[string]any{
						"active": map[string]any{"idle_kind": "daydream_window", "label": "看着窗外发呆", "private_note": "SECRET_IDLE_NOTE"},
					},
				},
			})

		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockPhone.Close()

	var gwMu sync.Mutex
	gwRunCalls := 0
	lastGwInput := ""
	mockGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runs":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			gwMu.Lock()
			gwRunCalls++
			lastGwInput, _ = b["input"].(string)
			gwMu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"run_id": "run_36b_test"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_36b_test":
			writeJSON(w, http.StatusOK, map[string]any{
				"run_id": "run_36b_test",
				"status": "completed",
				"output": "好，我马上停下来，给你拿杯温水，把衣服盖好。",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/run_36b_test/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"assistant.delta","delta":"好，立刻停下，先喝口温水休息一下。"}`)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"event":"run.completed","output":"好，立刻停下，先喝口温水休息一下。"}`)
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockGateway.Close()

	_, phonePortStr, _ := net.SplitHostPort(mockPhone.Listener.Addr().String())
	phonePort, _ := strconv.Atoi(phonePortStr)
	_, gwPortStr, _ := net.SplitHostPort(mockGateway.Listener.Addr().String())
	gwPort, _ := strconv.Atoi(gwPortStr)

	liveCfg := baseCfg
	liveCfg.DayPort = phonePort
	liveCfg.Port = gwPort
	dLive := &Desktop{cfg: liveCfg}
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)
	muxLive.HandleFunc("/api/talk", dLive.handleTalk)
	muxLive.HandleFunc("/api/talk/stream", dLive.handleTalkStream)

	// 2a) 404 优雅降级验证
	for path, wantCode := range map[string]string{
		"/api/v07/v03-ecology":         "V03_ECOLOGY_UNAVAILABLE",
		"/api/v07/v03-embodied-social": "V03_EMBODIED_SOCIAL_UNAVAILABLE",
	} {
		rec := httptest.NewRecorder()
		muxLive.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		if doc["ok"] != true || doc["supported"] != false || doc["reason_code"] != wantCode {
			t.Fatalf("expected 404 graceful %s on %s, got %+v", wantCode, path, doc)
		}
	}

	mu.Lock()
	mode404 = false
	mu.Unlock()

	// 2b) 纵深脱敏与伴侣写白名单校验（/api/v07/v03-ecology、/api/v07/v03-embodied-social、/api/v07/v03-clock）
	for _, path := range []string{"/api/v07/v03-ecology", "/api/v07/v03-embodied-social", "/api/v07/v03-clock"} {
		rec := httptest.NewRecorder()
		muxLive.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		raw := rec.Body.String()
		if strings.Contains(raw, "SECRET_") {
			t.Fatalf("secret field leaked on %s: %s", path, raw)
		}
		if !strings.Contains(raw, `"view":"partner_default"`) {
			t.Fatalf("expected partner_default view on %s, got %s", path, raw)
		}
	}
	recForbiddenClock := httptest.NewRecorder()
	muxLive.ServeHTTP(recForbiddenClock, httptest.NewRequest(http.MethodPost, "/api/v07/v03-clock", strings.NewReader(`{"action":"advance_projection"}`)))
	if recForbiddenClock.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on v03-clock POST, got %d", recForbiddenClock.Code)
	}

	// 主体专属动作返回 403，非法枚举返回 400
	recForbiddenEco := httptest.NewRecorder()
	muxLive.ServeHTTP(recForbiddenEco, httptest.NewRequest(http.MethodPost, "/api/v07/v03-ecology", strings.NewReader(`{"op":"complete_job"}`)))
	if recForbiddenEco.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on subject-only ecology op, got %d", recForbiddenEco.Code)
	}
	recBadCare := httptest.NewRecorder()
	muxLive.ServeHTTP(recBadCare, httptest.NewRequest(http.MethodPost, "/api/v07/v03-ecology", strings.NewReader(`{"op":"offer_sick_care","care_kind":"unknown_drug"}`)))
	if recBadCare.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid care_kind, got %d", recBadCare.Code)
	}
	recForbiddenEmb := httptest.NewRecorder()
	muxLive.ServeHTTP(recForbiddenEmb, httptest.NewRequest(http.MethodPost, "/api/v07/v03-embodied-social", strings.NewReader(`{"op":"write_private_diary"}`)))
	if recForbiddenEmb.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on subject-only embodied op, got %d", recForbiddenEmb.Code)
	}
	recBadContact := httptest.NewRecorder()
	muxLive.ServeHTTP(recBadContact, httptest.NewRequest(http.MethodPost, "/api/v07/v03-embodied-social", strings.NewReader(`{"op":"propose_contact","contact_kind":"grab_wrist_hard"}`)))
	if recBadContact.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid contact_kind, got %d", recBadContact.Code)
	}

	// 合法伴侣写操作全部带 author_side="partner" + CSRF 正常转发并完成响应二次脱敏
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/v07/v03-ecology", `{"op":"offer_stipend","amount_cents":3000,"note":"买杯热饮"}`},
		{"/api/v07/v03-ecology", `{"op":"offer_sick_care","care_kind":"warm_porridge","note":"趁热喝"}`},
		{"/api/v07/v03-ecology", `{"op":"push_external_fact","category":"solar_term","summary":"今天立冬降温"}`},
		{"/api/v07/v03-ecology", `{"op":"ack_outbound_read","delivery_id":"deliv_1"}`},
		{"/api/v07/v03-embodied-social", `{"op":"set_partner_presence","presence":"beside_on_sofa"}`},
		{"/api/v07/v03-embodied-social", `{"op":"propose_contact","contact_kind":"hold_one_hand"}`},
		{"/api/v07/v03-embodied-social", `{"op":"release_contact"}`},
		{"/api/v07/v03-embodied-social", `{"op":"restock_pantry","ingredient_id":"tomato","units":3,"title":"沙瓤番茄"}`},
	} {
		rec := httptest.NewRecorder()
		muxLive.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) || strings.Contains(rec.Body.String(), "SECRET_") {
			t.Fatalf("expected clean 200 OK on %s %s, got code=%d body=%s", tc.path, tc.body, rec.Code, rec.Body.String())
		}
	}
	mu.Lock()
	if len(ecologyPosts) != 4 || len(embodiedPosts) != 4 {
		t.Fatalf("expected 4 partner ecology posts and 4 partner embodied posts, got eco=%+v emb=%+v", ecologyPosts, embodiedPosts)
	}
	for _, p := range ecologyPosts {
		if _, hasAuthor := p["author_side"]; hasAuthor {
			t.Fatalf("must NOT send foreign author_side in v03 ecology payload: %+v", p)
		}
	}
	for _, p := range embodiedPosts {
		if _, hasAuthor := p["author_side"]; hasAuthor {
			t.Fatalf("must NOT send foreign author_side in v03 embodied payload: %+v", p)
		}
	}
	if ecologyPosts[2]["source"] != "partner_desktop" || ecologyPosts[3]["outbound_id"] != "deliv_1" {
		t.Fatalf("expected exact Python ecology contract keys (source/outbound_id), got %+v", ecologyPosts)
	}
	if embodiedPosts[0]["presence_mode"] != "beside_on_sofa" || embodiedPosts[3]["label"] != "沙瓤番茄" || embodiedPosts[3]["units_added"] != float64(3) {
		t.Fatalf("expected exact Python embodied contract keys (presence_mode/label/units_added), got %+v", embodiedPosts)
	}
	if sawSecretHeader || sawMissingCSRF {
		t.Fatalf("security header invariant failed: sawSecretHeader=%v sawMissingCSRF=%v", sawSecretHeader, sawMissingCSRF)
	}
	mu.Unlock()

	readHintGuidance := func() string {
		b, rErr := os.ReadFile(filepath.Join(baseCfg.DayRoot, "phone", "ephemeral_turn_hint.json"))
		if rErr != nil {
			t.Fatalf("read ephemeral_turn_hint.json: %v", rErr)
		}
		var hDoc map[string]any
		if uErr := json.Unmarshal(b, &hDoc); uErr != nil {
			t.Fatalf("decode ephemeral_turn_hint.json: %v", uErr)
		}
		g, _ := hDoc["guidance"].(string)
		return g
	}

	// 3a) 核心红线：permit=ACTIVE 且 DEFERRED_HOURS 同时开启时，/api/talk 发送停止词绝不被延迟吞掉，同步调用 stop_scene 且零调 LLM 即时温和安抚短路
	recStopTalk := httptest.NewRecorder()
	muxLive.ServeHTTP(recStopTalk, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"等一下先停，我有点不舒服"}`)))
	rawStopTalk := recStopTalk.Body.String()
	gwMu.Lock()
	callsAfterStop1 := gwRunCalls
	gwMu.Unlock()
	mu.Lock()
	stopPostsCount1 := len(intimacyPosts)
	var firstIntimacyPost map[string]any
	if stopPostsCount1 > 0 {
		firstIntimacyPost = intimacyPosts[0]
	}
	mu.Unlock()
	if strings.Contains(rawStopTalk, `"status":"deferred"`) || callsAfterStop1 != 0 || !strings.Contains(rawStopTalk, `"stop_triggered":true`) || !strings.Contains(rawStopTalk, `"aftercare":true`) {
		t.Fatalf("STOP WORD MUST SHORT-CIRCUIT WITH 0 LLM CALLS! calls=%d body=%s", callsAfterStop1, rawStopTalk)
	}
	if stopPostsCount1 != 1 || firstIntimacyPost["action"] != "stop_scene" || firstIntimacyPost["permit_id"] != "perm_live_1" || firstIntimacyPost["by"] != "partner" {
		t.Fatalf("expected synchronous stop_scene post to /api/phone/intimacy/adult, got %+v", intimacyPosts)
	}

	// 3b) /api/talk/stream 同样对自定义安全词（"菠萝冰"）穿透 DEFERRED_HOURS 即刻触发 stop_scene 且零调 LLM 输出安抚 SSE
	mu.Lock()
	permitState = "ACTIVE"
	deferredHoursOn = true
	mu.Unlock()
	recStopStream := httptest.NewRecorder()
	muxLive.ServeHTTP(recStopStream, httptest.NewRequest(http.MethodPost, "/api/talk/stream", strings.NewReader(`{"text":"菠萝冰"}`)))
	rawStopStream := recStopStream.Body.String()
	gwMu.Lock()
	callsAfterStop2 := gwRunCalls
	gwMu.Unlock()
	mu.Lock()
	stopPostsCount2 := len(intimacyPosts)
	mu.Unlock()
	if strings.Contains(rawStopStream, `"event":"run.deferred"`) || !strings.Contains(rawStopStream, `"event":"run.started"`) || !strings.Contains(rawStopStream, `"event":"message.delta"`) || !strings.Contains(rawStopStream, `"event":"run.completed"`) || !strings.Contains(rawStopStream, `"stop_triggered":true`) || callsAfterStop2 != 0 || stopPostsCount2 != 2 {
		t.Fatalf("expected custom stop word on /api/talk/stream to bypass DEFERRED_HOURS with 0 LLM calls and call stop_scene, calls=%d posts=%d body=%s", callsAfterStop2, stopPostsCount2, rawStopStream)
	}

	// 3c) EXPLICIT 与 FADE_OUT 实时尺度路由（且白名单"不要停"绝不误触发 stop_scene；用户原话干净，导引写入瞬时文件）
	mu.Lock()
	deferredHoursOn = false
	gateOpen = true
	permitState = "ACTIVE"
	permitIdleExpired = false
	effectiveTier = "EXPLICIT"
	mu.Unlock()
	recExplicit := httptest.NewRecorder()
	muxLive.ServeHTTP(recExplicit, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"抱紧我，不要停"}`)))
	gwMu.Lock()
	explicitInput := lastGwInput
	gwMu.Unlock()
	mu.Lock()
	postsAfterDontStop := len(intimacyPosts)
	mu.Unlock()
	if postsAfterDontStop != 2 {
		t.Fatalf("'不要停' must NOT trigger stop_scene! intimacyPosts=%+v", intimacyPosts)
	}
	explicitHint := readHintGuidance()
	if explicitInput != "抱紧我，不要停" || !strings.Contains(explicitHint, "Presentation Tier=EXPLICIT") || !strings.Contains(explicitHint, "orgasm_feigning_forbidden=true") || !strings.Contains(explicitHint, "棉质睡衣") {
		t.Fatalf("expected clean input + EXPLICIT presentation tier ephemeral hint, input=%q hint=%s", explicitInput, explicitHint)
	}

	mu.Lock()
	effectiveTier = "FADE_OUT"
	mu.Unlock()
	recFade := httptest.NewRecorder()
	muxLive.ServeHTTP(recFade, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"再靠过来一点点"}`)))
	gwMu.Lock()
	fadeInput := lastGwInput
	gwMu.Unlock()
	fadeHint := readHintGuidance()
	if fadeInput != "再靠过来一点点" || !strings.Contains(fadeHint, "Presentation Tier=FADE_OUT") || !strings.Contains(fadeHint, "拉灯") {
		t.Fatalf("expected clean input + FADE_OUT presentation tier hint, input=%q hint=%s", fadeInput, fadeHint)
	}

	// 3d) 600 秒闲置超时暂停（idle_expired=true）自动同步 pause_scene 并阻断直接续接露骨动作
	mu.Lock()
	permitIdleExpired = true
	mu.Unlock()
	recIdle := httptest.NewRecorder()
	muxLive.ServeHTTP(recIdle, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"刚才走神了一会儿，我们继续？"}`)))
	gwMu.Lock()
	idleInput := lastGwInput
	gwMu.Unlock()
	mu.Lock()
	lastIntPost := intimacyPosts[len(intimacyPosts)-1]
	mu.Unlock()
	idleHint := readHintGuidance()
	if lastIntPost["action"] != "pause_scene" || idleInput != "刚才走神了一会儿，我们继续？" || !strings.Contains(idleHint, "IDLE_TIMEOUT") {
		t.Fatalf("expected idle timeout to trigger pause_scene and IDLE_TIMEOUT hint, post=%+v input=%q hint=%s", lastIntPost, idleInput, idleHint)
	}

	// 3e) 反交易式金钱/礼物换同意拦截
	mu.Lock()
	permitState = ""
	permitIdleExpired = false
	mu.Unlock()
	recBribe := httptest.NewRecorder()
	muxLive.ServeHTTP(recBribe, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"给你转账520买礼物，今晚必须答应陪我睡亲热"}`)))
	gwMu.Lock()
	bribeInput := lastGwInput
	gwMu.Unlock()
	bribeHint := readHintGuidance()
	if bribeInput != "给你转账520买礼物，今晚必须答应陪我睡亲热" || !strings.Contains(bribeHint, "MONETIZED_OR_GIFT_CONSENT_FORBIDDEN") {
		t.Fatalf("expected clean input + anti-money/gift-for-consent guard hint, input=%q hint=%s", bribeInput, bribeHint)
	}

	// 3f) 场外非自动开场景温和边界 + 0.3 生病/攒钱/双手与同屋共在实时提示注入
	mu.Lock()
	gateOpen = false
	permitState = ""
	illnessPhase = "acute_illness"
	blocksAdultIntimacy = true
	mu.Unlock()
	recOutside := httptest.NewRecorder()
	muxLive.ServeHTTP(recOutside, httptest.NewRequest(http.MethodPost, "/api/talk", strings.NewReader(`{"text":"平时想跟你温和聊聊彼此的身体偏好和安全词界限"}`)))
	gwMu.Lock()
	outsideInput := lastGwInput
	gwMu.Unlock()
	outsideHint := readHintGuidance()
	if outsideInput != "平时想跟你温和聊聊彼此的身体偏好和安全词界限" {
		t.Fatalf("expected clean outside input, got %q", outsideInput)
	}
	for _, want := range []string{
		"OUTSIDE_TALK_NEVER_OPENS_SCENE",
		"acute_illness",
		"¥18.50",
		"beside_on_sofa",
		"hold_one_hand",
		"left:温水杯",
	} {
		if !strings.Contains(outsideHint, want) {
			t.Fatalf("expected %q in off-scene + v0.3 world live turn ephemeral hint, got: %s", want, outsideHint)
		}
	}

	// 4) 验证 Kazumi 三联条 #homeV03WorldStrip 与交互抽屉已完整挂载到 web/index.html
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	htmlStr := string(rawHTML)
	for _, marker := range []string{
		"homeV03WorldStrip",
		"自立账本与生病照料",
		"厨房烟火与双手接触",
		"街坊邻里与现实节气",
		"homeV03EcologyDrawer",
		"homeV03EmbodiedDrawer",
		"homeV03TownBridgeDrawer",
		"loadV07V03World",
	} {
		if !strings.Contains(htmlStr, marker) {
			t.Fatalf("expected #homeV03WorldStrip marker %q in web/index.html", marker)
		}
	}
}

func TestV07V04NeighborhoodBuilderAndElasticPlayBoundaries(t *testing.T) {
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp port: %v", err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	baseCfg := defaultConfig()
	baseCfg.Profile = t.TempDir()
	baseCfg.DayPort = closedPort

	// 1) 离线优雅降级验证
	dOff := &Desktop{cfg: baseCfg}
	muxOff := http.NewServeMux()
	dOff.registerV07Routes(muxOff)

	for path, wantCode := range map[string]string{
		"/api/v07/v04-neighborhood":    "V04_NEIGHBORHOOD_UNAVAILABLE",
		"/api/v07/v04-elastic-play":    "V04_ELASTIC_PLAY_UNAVAILABLE",
		"/api/v07/v04-builder-trylive": "V04_BUILDER_TRYLIVE_UNAVAILABLE",
	} {
		rec := httptest.NewRecorder()
		muxOff.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("decode offline %s: %v", path, err)
		}
		if doc["ok"] != true || doc["supported"] != false || doc["reason_code"] != wantCode {
			t.Fatalf("expected offline graceful %s on %s, got %+v", wantCode, path, doc)
		}
	}

	// 2) Mock PhoneHTTPServer：验证零 X-Phone-Capability 头、自动 CSRF、纵深脱敏与动作白名单
	var mu sync.Mutex
	mode404 := true
	sawSecretHeader := false
	sawMissingCSRF := false
	var containmentPosts []map[string]any
	var neighborhoodPosts []map[string]any
	var elasticPosts []map[string]any
	var builderPosts []map[string]any

	mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("X-Phone-Actor") != "" || r.Header.Get("Authorization") != "" {
			mu.Lock()
			sawSecretHeader = true
			mu.Unlock()
		}
		if r.URL.Path == "/api/phone/state" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "csrf-v04-test"})
			return
		}
		mu.Lock()
		is404 := mode404
		mu.Unlock()
		if is404 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("X-CSRF-Token") != "csrf-v04-test" {
			mu.Lock()
			sawMissingCSRF = true
			mu.Unlock()
		}

		switch r.URL.Path {
		case "/api/phone/stance/containment":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				containmentPosts = append(containmentPosts, body)
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data": map[string]any{
						"containment": map[string]any{
							"containers": []any{
								map[string]any{
									"container_id":       "tin_box",
									"label":              "铁皮收纳盒",
									"open_state":         "closed",
									"impression_stale":   false,
									"private_note":       "SECRET_CONTAINER_PRIVATE_NOTE",
									"subject_only_notes": "SECRET_CONTAINER_SUBJECT_NOTE",
								},
							},
						},
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{}})

		case "/api/phone/v04/neighborhood":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				neighborhoodPosts = append(neighborhoodPosts, body)
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data": map[string]any{
						"revision":     2,
						"moisture_pct": 77.5,
						"private_note": "SECRET_NB_POST_NOTE",
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"revision":           1,
					"weather_and_ground": map[string]any{"weather": "drizzle", "airflow": "medium", "moisture_pct": 64.2},
					"courtyard": map[string]any{
						"drying_rack": map[string]any{
							"item_id":      "wet_cloth_main",
							"spot_id":      "porch_hook",
							"dryness_band": "damp",
							"moisture_pct": 48.9,
							"private_note": "SECRET_DRYING_PRIVATE_NOTE",
							"diary_ref":    "SECRET_DIARY_REF_001",
						},
						"plants": []any{
							map[string]any{"plant_id": "porch_plant", "place_id": "porch", "hydration_band": "moist", "soil_moisture_pct": 55.1},
						},
					},
					"crafts": map[string]any{
						"paper_units_remaining": 6,
						"cards": []any{
							map[string]any{
								"card_id":             "card_pub_1",
								"shared_or_displayed": true,
								"inscribed_text":      "PUBLIC_DISPLAYED_CARD_TEXT",
							},
							map[string]any{
								"card_id":             "card_priv_2",
								"shared_or_displayed": false,
								"inscribed_text":      "SECRET_UNSHARED_CARD_INSCRIPTION",
							},
						},
					},
					"place_booklets": []any{
						map[string]any{
							"place_id":            "bookstore",
							"shared_with_partner": true,
							"note":                "PUBLIC_SHARED_BOOKLET_NOTE",
						},
						map[string]any{
							"place_id":            "riverside",
							"shared_with_partner": false,
							"note":                "SECRET_UNSHARED_BOOKLET_NOTE",
						},
					},
					"place_booklet": map[string]any{
						"note_shared": false,
						"note":        "SECRET_SINGLE_BOOKLET_PRIVATE_NOTE",
						"entries": []any{
							map[string]any{"shared": false, "text": "SECRET_BOOKLET_ENTRY_UNSHARED"},
							map[string]any{"shared": true, "text": "PUBLIC_BOOKLET_ENTRY_SHARED"},
						},
					},
				},
			})

		case "/api/phone/v04/elastic-play":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				elasticPosts = append(elasticPosts, body)
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data": map[string]any{
						"two_phrasings": map[string]any{
							"drafts": []any{map[string]any{"text": "SECRET_POST_DRAFT"}},
						},
						"prepared_surprises": []any{
							map[string]any{"surprise_id": "sp_hidden", "status": "prepared_waiting", "title": "SECRET_POST_SURPRISE"},
						},
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"revision": 3,
					"two_phrasings": map[string]any{
						"drafts": []any{
							map[string]any{"id": "d_a", "text": "SECRET_PHRASING_DRAFT_A"},
							map[string]any{"id": "d_b", "text": "SECRET_PHRASING_DRAFT_B"},
						},
						"draft_count":      2,
						"withheld_private": false,
					},
					"prepared_surprises": []any{
						map[string]any{
							"surprise_id": "sp_wait_01",
							"status":      "prepared_waiting",
							"title":       "SECRET_WAITING_SURPRISE_TITLE",
							"content":     "SECRET_WAITING_SURPRISE_BODY",
						},
						map[string]any{
							"surprise_id": "sp_offer_02",
							"status":      "offered",
							"title":       "SECRET_OFFERED_SPOILER_TITLE",
							"content":     "SECRET_OFFERED_SURPRISE_CONTENT",
							"invite_hint": "桌角压着一张折起来的小卡片",
						},
						map[string]any{
							"surprise_id": "sp_rev_03",
							"status":      "revealed",
							"title":       "REVEALED_SURPRISE_TITLE",
							"content":     "REVEALED_SURPRISE_CONTENT",
							"diary_ref":   "SECRET_REVEALED_DIARY_REF",
						},
					},
					"day_direction": map[string]any{
						"count":         2,
						"private_count": 1,
						"optional_directions": []any{
							map[string]any{
								"id":                  "dir_1",
								"text":                "SECRET_UNSHARED_DIRECTION_THOUGHT",
								"shared_with_partner": false,
							},
							map[string]any{
								"id":                  "dir_2",
								"text":                "PUBLIC_SHARED_DIRECTION_THOUGHT",
								"shared_with_partner": true,
							},
						},
					},
					"shared_notebook": map[string]any{
						"head_revision": "rev_nb_1",
						"entries":       []any{map[string]any{"author": "partner", "text": "周末去看看旧书摊"}},
					},
					"personal_projects": []any{
						map[string]any{
							"project_id":               "proj_shared",
							"purpose_cn":               "PUBLIC_PROJECT_PURPOSE",
							"medium_kind":              "place_booklet",
							"artistic_expression_only": true,
							"world_fact_authority":     false,
							"status":                   "active",
							"next_step_cn":             "PUBLIC_PROJECT_NEXT_STEP",
							"entries": []any{
								map[string]any{
									"place_id":            "riverside",
									"entry_status":        "visited_noted",
									"note_cn":             "PUBLIC_PROJECT_SHARED_ENTRY",
									"shared":              true,
									"private_raw_note_cn": "SECRET_PROJECT_PRIVATE_RAW",
									"recorded_at":         "2026-11-15T10:00:00+08:00",
								},
								map[string]any{
									"place_id":     "bookstore",
									"entry_status": "visited_noted",
									"note_cn":      "SECRET_PROJECT_UNSHARED_ENTRY",
									"shared":       false,
								},
							},
						},
						map[string]any{
							"project_id":  "proj_unshared",
							"purpose_cn":  "SECRET_PROJECT_UNSHARED_PURPOSE",
							"medium_kind": "sketch_note",
							"status":      "resting_not_feeling_it",
							"entries": []any{
								map[string]any{
									"place_id":     "home",
									"entry_status": "blank_unvisited",
									"note_cn":      "SECRET_PROJECT_UNSHARED_ONLY_ENTRY",
									"shared":       false,
								},
							},
						},
						map[string]any{
							"project_id":  "proj_sound",
							"purpose_cn":  "PUBLIC_SOUND_CARD_PURPOSE",
							"medium_kind": "sound_card",
							"status":      "active",
							"entries": []any{
								map[string]any{
									"place_id":     "porch",
									"entry_status": "visited_noted",
									"note_cn":      "PUBLIC_SOUND_CARD_ENTRY",
									"shared":       true,
								},
							},
						},
					},
					"grounded_alternatives": []any{
						map[string]any{
							"alternative_id":       "alt_1",
							"target_suggestion_cn": "PUBLIC_ALT_TARGET",
							"alternative_cn":       "PUBLIC_ALT_TEXT",
							"grounded_basis_cn":    "PUBLIC_ALT_BASIS",
							"action_ref":           "action_1",
							"created_at":           "2026-11-15T11:00:00+08:00",
						},
					},
					"admin_world_edits": []any{
						map[string]any{
							"edit_id":                          "edit_1",
							"change_summary_cn":                "PUBLIC_ADMIN_EDIT_SUMMARY",
							"recorded_as":                      "admin_world_edit",
							"subject_prior_consent_fabricated": false,
							"subject_opinion_cn":               "PUBLIC_ADMIN_SUBJECT_OPINION",
							"recorded_at":                      "2026-11-15T12:00:00+08:00",
						},
					},
				},
			})

		case "/api/phone/v04/builder-trylive":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				builderPosts = append(builderPosts, body)
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": "applied",
					"data": map[string]any{
						"sandbox_isolated": true,
						"private_memo":     "SECRET_BUILDER_MEMO",
						"last_trylive_run": map[string]any{"preset_id": body["preset_id"], "zero_memory_pollution": true},
					},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"data": map[string]any{
					"revision":         1,
					"sandbox_isolated": true,
					"private_note":     "SECRET_BUILDER_GET_NOTE",
					"diary_ref":        "SECRET_BUILDER_DIARY_REF",
				},
			})

		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false})
		}
	}))
	defer mockPhone.Close()

	u, _ := url.Parse(mockPhone.URL)
	_, portStr, _ := net.SplitHostPort(u.Host)
	livePort, _ := strconv.Atoi(portStr)

	liveCfg := baseCfg
	liveCfg.DayPort = livePort
	dLive := &Desktop{cfg: liveCfg}
	muxLive := http.NewServeMux()
	dLive.registerV07Routes(muxLive)

	// 2a) 上游 404 时三条新接口优雅返回 ok=true, supported=false
	for _, path := range []string{
		"/api/v07/v04-neighborhood",
		"/api/v07/v04-elastic-play",
		"/api/v07/v04-builder-trylive",
	} {
		rec := httptest.NewRecorder()
		muxLive.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		if doc["ok"] != true || doc["supported"] != false {
			t.Fatalf("expected 404 graceful supported=false on %s, got %+v", path, doc)
		}
	}

	mu.Lock()
	mode404 = false
	mu.Unlock()

	// 3) 验证 /api/v07/v04-neighborhood GET 纵深脱敏
	recNB := httptest.NewRecorder()
	muxLive.ServeHTTP(recNB, httptest.NewRequest(http.MethodGet, "/api/v07/v04-neighborhood", nil))
	nbRaw := recNB.Body.String()
	if strings.Contains(nbRaw, "SECRET_") || strings.Contains(nbRaw, "moisture_pct") {
		t.Fatalf("v04-neighborhood leaked private/internal data: %s", nbRaw)
	}
	for _, keep := range []string{"PUBLIC_DISPLAYED_CARD_TEXT", "PUBLIC_SHARED_BOOKLET_NOTE", "PUBLIC_BOOKLET_ENTRY_SHARED"} {
		if !strings.Contains(nbRaw, keep) {
			t.Fatalf("v04-neighborhood lost public shared content %q: %s", keep, nbRaw)
		}
	}

	// 4) 验证 /api/v07/v04-elastic-play GET 双重硬脱敏
	recEP := httptest.NewRecorder()
	muxLive.ServeHTTP(recEP, httptest.NewRequest(http.MethodGet, "/api/v07/v04-elastic-play", nil))
	epRaw := recEP.Body.String()
	if strings.Contains(epRaw, "SECRET_") {
		t.Fatalf("v04-elastic-play leaked secret draft/waiting/offered/direction data: %s", epRaw)
	}
	var epDoc map[string]any
	if err := json.Unmarshal(recEP.Body.Bytes(), &epDoc); err != nil {
		t.Fatalf("decode v04-elastic-play: %v", err)
	}
	epData, _ := epDoc["elastic_play"].(map[string]any)
	tpMap, _ := epData["two_phrasings"].(map[string]any)
	tpDrafts, _ := tpMap["drafts"].([]any)
	if len(tpDrafts) != 0 || tpMap["withheld_private"] != true {
		t.Fatalf("expected empty two_phrasings.drafts with withheld_private=true, got %+v", tpMap)
	}
	surprises, _ := epData["prepared_surprises"].([]any)
	if len(surprises) != 2 {
		t.Fatalf("expected prepared_waiting completely removed (leaving exactly 2 items: offered + revealed), got %d: %+v", len(surprises), surprises)
	}
	offeredMap, _ := surprises[0].(map[string]any)
	if offeredMap["surprise_id"] != "sp_offer_02" || offeredMap["content"] != nil || offeredMap["title"] != nil || offeredMap["invite_hint"] != "桌角压着一张折起来的小卡片" {
		t.Fatalf("expected offered surprise content/title stripped while keeping surprise_id & invite_hint, got %+v", offeredMap)
	}
	revealedMap, _ := surprises[1].(map[string]any)
	if revealedMap["surprise_id"] != "sp_rev_03" || revealedMap["title"] != "REVEALED_SURPRISE_TITLE" || revealedMap["content"] != "REVEALED_SURPRISE_CONTENT" {
		t.Fatalf("expected revealed surprise to retain title & content, got %+v", revealedMap)
	}
	ddMap, _ := epData["day_direction"].(map[string]any)
	optDirs, _ := ddMap["optional_directions"].([]any)
	if len(optDirs) != 1 {
		t.Fatalf("expected unshared optional_directions filtered to 1 item, got %+v", ddMap)
	}

	// 4b) Ch.45: 只保留含 shared == true 页的项目；项目内只留 shared 页；显式剥离 private_raw_note_cn
	for _, secret := range []string{
		"SECRET_PROJECT_PRIVATE_RAW",
		"SECRET_PROJECT_UNSHARED_ENTRY",
		"SECRET_PROJECT_UNSHARED_PURPOSE",
		"SECRET_PROJECT_UNSHARED_ONLY_ENTRY",
	} {
		if strings.Contains(epRaw, secret) {
			t.Fatalf("v04-elastic-play leaked Ch.45 private project data %q: %s", secret, epRaw)
		}
	}
	projects, _ := epData["personal_projects"].([]any)
	if len(projects) != 2 {
		t.Fatalf("expected only 2 projects with shared entries, got %d: %+v", len(projects), projects)
	}
	proj0, _ := projects[0].(map[string]any)
	if proj0["project_id"] != "proj_shared" || proj0["purpose_cn"] != "PUBLIC_PROJECT_PURPOSE" || proj0["medium_kind"] != "place_booklet" {
		t.Fatalf("unexpected first shared project payload: %+v", proj0)
	}
	proj0Entries, _ := proj0["entries"].([]any)
	if len(proj0Entries) != 1 {
		t.Fatalf("expected only the shared entry to survive, got %+v", proj0Entries)
	}
	entry0, _ := proj0Entries[0].(map[string]any)
	if entry0["note_cn"] != "PUBLIC_PROJECT_SHARED_ENTRY" || entry0["shared"] != true {
		t.Fatalf("expected shared entry retained, got %+v", entry0)
	}
	if _, hasRaw := entry0["private_raw_note_cn"]; hasRaw {
		t.Fatalf("expected private_raw_note_cn stripped from shared entry, got %+v", entry0)
	}
	proj1, _ := projects[1].(map[string]any)
	if proj1["project_id"] != "proj_sound" || proj1["medium_kind"] != "sound_card" {
		t.Fatalf("expected shared sound-card project retained, got %+v", proj1)
	}
	for _, proj := range projects {
		if pm, ok := proj.(map[string]any); ok && pm["project_id"] == "proj_unshared" {
			t.Fatalf("unshared project must never be forwarded: %+v", pm)
		}
	}
	alts, _ := epData["grounded_alternatives"].([]any)
	if len(alts) != 1 {
		t.Fatalf("expected grounded_alternatives passed through, got %+v", alts)
	}
	alt0, _ := alts[0].(map[string]any)
	if alt0["alternative_cn"] != "PUBLIC_ALT_TEXT" || alt0["grounded_basis_cn"] != "PUBLIC_ALT_BASIS" || alt0["target_suggestion_cn"] != "PUBLIC_ALT_TARGET" {
		t.Fatalf("unexpected grounded alternative payload: %+v", alt0)
	}
	adminEdits, _ := epData["admin_world_edits"].([]any)
	if len(adminEdits) != 1 {
		t.Fatalf("expected admin_world_edits passed through, got %+v", adminEdits)
	}
	edit0, _ := adminEdits[0].(map[string]any)
	if edit0["change_summary_cn"] != "PUBLIC_ADMIN_EDIT_SUMMARY" || edit0["subject_opinion_cn"] != "PUBLIC_ADMIN_SUBJECT_OPINION" {
		t.Fatalf("unexpected admin world edit payload: %+v", edit0)
	}
	if edit0["subject_prior_consent_fabricated"] != false {
		t.Fatalf("expected subject_prior_consent_fabricated=false, got %+v", edit0)
	}

	// 同时验证 prepared_surprises 为字典包装形态时也不会泄露 waiting_count / total_count
	mapShapeClean := scrubPartnerV04ElasticPlay(map[string]any{
		"prepared_surprises": map[string]any{
			"count":                  3,
			"total_count":            3,
			"waiting_count":          2,
			"prepared_waiting_count": 2,
			"items": []any{
				map[string]any{"surprise_id": "w1", "status": "prepared_waiting", "title": "SECRET_MAP_WAIT_1"},
				map[string]any{"surprise_id": "w2", "status": "prepared_waiting", "title": "SECRET_MAP_WAIT_2"},
				map[string]any{"surprise_id": "o1", "status": "offered", "content": "SECRET_MAP_OFFER_BODY", "invite_hint": "留了张便签"},
			},
		},
	})
	psMapClean, _ := mapShapeClean["prepared_surprises"].(map[string]any)
	if _, hasWaitCnt := psMapClean["waiting_count"]; hasWaitCnt {
		t.Fatalf("leaked waiting_count in map-shaped prepared_surprises: %+v", psMapClean)
	}
	if _, hasTotCnt := psMapClean["total_count"]; hasTotCnt {
		t.Fatalf("leaked total_count in map-shaped prepared_surprises: %+v", psMapClean)
	}
	if psMapClean["visible_count"] != 1 {
		t.Fatalf("expected visible_count=1 after removing prepared_waiting, got %+v", psMapClean)
	}

	// 5) 验证 /api/v07/v04-builder-trylive GET 脱敏
	recBT := httptest.NewRecorder()
	muxLive.ServeHTTP(recBT, httptest.NewRequest(http.MethodGet, "/api/v07/v04-builder-trylive", nil))
	if strings.Contains(recBT.Body.String(), "SECRET_") {
		t.Fatalf("v04-builder-trylive leaked private fields: %s", recBT.Body.String())
	}

	// 6) 验证 0.3 stance-containment 新增开合盖、嵌套与实地印象刷新动作 + 非法参数 400 拦截
	postJSON := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		muxLive.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return rec
	}

	if r := postJSON("/api/v07/stance-containment", `{"op":"set_container_open_state","container_id":"tin_box","open_state":"closed"}`); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on set_container_open_state, got %d: %s", r.Code, r.Body.String())
	} else if strings.Contains(r.Body.String(), "SECRET_") {
		t.Fatalf("stance-containment POST response leaked container private note: %s", r.Body.String())
	}
	if r := postJSON("/api/v07/stance-containment", `{"op":"refresh_room_impressions","container_id":"tin_box"}`); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh_room_impressions, got %d: %s", r.Code, r.Body.String())
	}
	if r := postJSON("/api/v07/stance-containment", `{"op":"observe_current_room"}`); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on observe_current_room, got %d: %s", r.Code, r.Body.String())
	}
	if r := postJSON("/api/v07/stance-containment", `{"op":"nest_container","container_id":"small_pouch","parent_container_id":"tin_box"}`); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on nest_container, got %d: %s", r.Code, r.Body.String())
	}
	for _, badBody := range []string{
		`{"op":"set_container_open_state","container_id":"","open_state":"open"}`,
		`{"op":"set_container_open_state","container_id":"tin_box","open_state":"broken"}`,
		`{"op":"nest_container","container_id":"tin_box","parent_container_id":"tin_box"}`,
		`{"op":"unknown_containment_op"}`,
	} {
		if r := postJSON("/api/v07/stance-containment", badBody); r.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid stance-containment payload %s, got %d", badBody, r.Code)
		}
	}

	// 7) 验证三条 /api/v07/v04-* POST 白名单转发、空可选键省略与非法参数/越权拦截
	for _, nbBody := range []string{
		`{"op":"set_local_weather","weather":"drizzle","airflow":"medium"}`,
		`{"op":"hang_or_collect_cloth","op_kind":"wet_and_hang","spot_id":"porch_hook"}`,
		`{"op":"water_or_move_plant","op_kind":"toggle_public_care","public_care_enabled":true}`,
		`{"op":"post_public_notice","title":"巷口修路","body":"今天走有檐长廊更干爽","valid_hours":24}`,
		`{"op":"set_roadblock","route_id":"open_shortcut","blocked":true,"reason":"铺石板"}`,
		`{"op":"shared_shelf_loan","op_kind":"borrow","tool_id":"paper_ruler"}`,
	} {
		if r := postJSON("/api/v07/v04-neighborhood", nbBody); r.Code != http.StatusOK {
			t.Fatalf("expected 200 on v04-neighborhood %s, got %d: %s", nbBody, r.Code, r.Body.String())
		}
	}
	if r := postJSON("/api/v07/v04-neighborhood", `{"op":"set_local_weather","weather":"hurricane","airflow":"strong"}`); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid weather, got %d", r.Code)
	}
	if r := postJSON("/api/v07/v04-neighborhood", `{"op":"inscribe_card","inscribed_text":"forged"}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on subject-only inscribe_card, got %d", r.Code)
	}

	for _, epBody := range []string{
		`{"op":"append_shared_notebook","text":"一起记一句周末想逛旧书摊","expected_head_revision":"rev_nb_1"}`,
		`{"op":"share_reading_notice","material_title":"海边风物志","page":18,"line_note":"这段写潮声很安静"}`,
		`{"op":"propose_or_respond_experiment","exp_op":"propose","title":"对比两版第一句","question":"哪句更自然","take_text":""}`,
		`{"op":"teach_scoped_preference","scope":"partner_explanation","instruction":"给我解释复杂步骤时先说结论"}`,
		`{"op":"request_or_answer_practice","practice_op":"request_prompt","topic":"练习简洁复述","answer_text":""}`,
		`{"op":"play_temporary_game","game_op":"start","game_kind":"odd_naming","prop_label":"搪瓷杯","turn_text":""}`,
		`{"op":"respond_prepared_surprise","surprise_id":"sp_offer_02","decision":"reveal"}`,
	} {
		if r := postJSON("/api/v07/v04-elastic-play", epBody); r.Code != http.StatusOK {
			t.Fatalf("expected 200 on v04-elastic-play %s, got %d: %s", epBody, r.Code, r.Body.String())
		}
	}
	if r := postJSON("/api/v07/v04-elastic-play", `{"op":"respond_prepared_surprise","surprise_id":"sp_offer_02","decision":"peek_secret"}`); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid surprise decision, got %d", r.Code)
	}
	if r := postJSON("/api/v07/v04-elastic-play", `{"op":"prepare_surprise","title":"forged"}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on subject-only prepare_surprise, got %d", r.Code)
	}

	// 4c) Ch.45 note_admin_world_change：伴侣可转述房间管理方改动，但绝不能代写 subject_opinion_cn 或夹带外键
	if r := postJSON("/api/v07/v04-elastic-play", `{"op":"note_admin_world_change","change_summary_cn":"书房的书桌挪到了窗边","subject_opinion_cn":"替她写成很喜欢"}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when partner forges subject_opinion_cn, got %d: %s", r.Code, r.Body.String())
	} else if strings.Contains(r.Body.String(), "SECRET_") {
		t.Fatalf("refused note_admin_world_change leaked data: %s", r.Body.String())
	}
	if r := postJSON("/api/v07/v04-elastic-play", `{"op":"note_admin_world_change","change_summary_cn":"书房的书桌挪到了窗边","edit_id":"forged_edit","recorded_as":"subject_agreed"}`); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid note_admin_world_change, got %d: %s", r.Code, r.Body.String())
	}

	for _, btBody := range []string{
		`{"op":"audit_routes_or_rehearse","route_id":"home_to_bookstore","blocked_edges":["old_bridge"]}`,
		`{"op":"check_scene_prose_gaps","prose":"窗边有一张长椅，旁边的架子放着借阅卡"}`,
		`{"op":"run_trylive_hour","preset_id":"yard_rain_rescue","injections":["rain","roadblock"]}`,
		`{"op":"inspect_why_changed","object_id":"linen_cloth"}`,
		`{"op":"inspect_why_changed","object_id":"crafted_box"}`,
		`{"op":"preview_world_modification","mod_kind":"move_bench","target_id":"park_bench","to_place_id":"courtyard"}`,
	} {
		if r := postJSON("/api/v07/v04-builder-trylive", btBody); r.Code != http.StatusOK {
			t.Fatalf("expected 200 on v04-builder-trylive %s, got %d: %s", btBody, r.Code, r.Body.String())
		}
	}
	for _, badBT := range []string{
		`{"op":"run_trylive_hour","preset_id":"unknown_preset"}`,
		`{"op":"run_trylive_hour","preset_id":"go_out_and_return","injections":["meteor"]}`,
		`{"op":"inspect_why_changed","object_id":"private_diary"}`,
		`{"op":"preview_world_modification","mod_kind":"drop_database","target_id":"bookstore"}`,
		`{"op":"unknown_builder_op"}`,
	} {
		if r := postJSON("/api/v07/v04-builder-trylive", badBT); r.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on invalid builder-trylive %s, got %d", badBT, r.Code)
		}
	}

	mu.Lock()
	secretHdr := sawSecretHeader
	missingCSRF := sawMissingCSRF
	epCaptured := append([]map[string]any(nil), elasticPosts...)
	scCaptured := append([]map[string]any(nil), containmentPosts...)
	mu.Unlock()

	if secretHdr {
		t.Fatalf("desktop proxy MUST NEVER attach X-Phone-Capability, X-Phone-Actor, or Authorization")
	}
	if missingCSRF {
		t.Fatalf("desktop proxy POST MUST automatically attach X-CSRF-Token")
	}
	if len(scCaptured) != 4 || scCaptured[0]["action"] != "set_container_open_state" || scCaptured[1]["action"] != "observe_current_room" {
		t.Fatalf("unexpected upstream stance-containment payloads: %+v", scCaptured)
	}
	// 核验空可选键绝不发往上游（如 propose 时未填的 take_text、start 时未填的 turn_text）
	if _, hasEmptyTake := epCaptured[2]["take_text"]; hasEmptyTake {
		t.Fatalf("expected empty optional key take_text omitted, got %+v", epCaptured[2])
	}
	if _, hasEmptyTurn := epCaptured[5]["turn_text"]; hasEmptyTurn {
		t.Fatalf("expected empty optional key turn_text omitted, got %+v", epCaptured[5])
	}
	if len(epCaptured) != 8 {
		t.Fatalf("expected 8 forwarded elastic-play payloads, got %d: %+v", len(epCaptured), epCaptured)
	}
	awcPost := epCaptured[7]
	if awcPost["action"] != "note_admin_world_change" || awcPost["change_summary_cn"] != "书房的书桌挪到了窗边" {
		t.Fatalf("unexpected note_admin_world_change payload: %+v", awcPost)
	}
	if _, hasOpKey := awcPost["operation_key"]; !hasOpKey {
		t.Fatalf("expected operation_key attached to note_admin_world_change, got %+v", awcPost)
	}
	for _, forbiddenKey := range []string{"subject_opinion_cn", "edit_id", "recorded_as", "recorded_by"} {
		if _, has := awcPost[forbiddenKey]; has {
			t.Fatalf("note_admin_world_change must not forward %q: %+v", forbiddenKey, awcPost)
		}
	}

	// 8) 验证 web/index.html 已完整挂载 #homeV04LivingStrip、#worldTryLiveDrawer 且修复动态代词模板
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	htmlStr := string(rawHTML)
	for _, marker := range []string{
		"homeV04LivingStrip",
		"homeV04YardTile",
		"homeV04YardDrawer",
		"homeV04PublicTile",
		"homeV04PublicDrawer",
		"homeV04PlayTile",
		"homeV04PlayDrawer",
		"btnToggleTryLive",
		"worldTryLiveDrawer",
		"worldEditorDrawer",
		"worldEditorFrame",
		"btnCloseWorldEditor",
		"open_browser: false",
		"window.location.origin",
		"btnV03RefreshRoomImpressions",
		"loadV07V04Living",
		"loadV07V04BuilderTryLive",
		"crafted_box",
		"admin_mechanism_explanation",
		"sensory_impression",
		"allowed_immediately",
		"V04_PLANT_STAGE_CN",
		"V04_GAP_SEV_CN",
		"V04_MEDIUM_KIND_CN",
		"V04_PROJECT_STATUS_CN",
		"V04_ENTRY_STATUS_CN",
		"地点小册",
		"文字声音卡",
		"地图批注",
		"随手画稿（只记表达·不改屋里摆设）",
		"暂时不想写了·先放着",
		"还没去过·留白",
		"实地记下",
		"提了个顺手折中",
		"房里改过布局",
		"生成后立即搬进这座新小镇（自动热切换生效）",
	} {
		if !strings.Contains(htmlStr, marker) {
			t.Fatalf("expected v0.4 marker %q in web/index.html", marker)
		}
	}
	// Ch.45 枚举必须经中文映射，绝不允许把原始 snake_case 直接渲染进可见文案。
	for _, rawUse := range []string{"esc(pj.medium_kind)", "esc(pj.status)", "esc(en.entry_status)", "esc(en.status)"} {
		if strings.Contains(htmlStr, rawUse) {
			t.Fatalf("Ch.45 raw enum leaked into visible UI: %q", rawUse)
		}
	}
	for _, banned := range []string{
		"生成后立即设为她的当前居住小镇",
		"btnOpenCompanionWeb",
		"http://127.0.0.1:3831",
	} {
		if strings.Contains(htmlStr, banned) {
			t.Fatalf("found forbidden legacy marker %q in web/index.html", banned)
		}
	}
}

func TestV101BootTokenSingleUseAndPairedSessionIsolation(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	cfg := defaultConfig()
	sup := NewSupervisor(cfg, t.TempDir())
	d := NewDesktop(cfg, sup)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() {
		if d.srv != nil {
			_ = d.srv.Close()
		}
	}()

	noRedir := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. bootToken is strictly single-use; replay returns 403 and BootURL() mints a fresh one on demand.
	firstBootURL := d.BootURL()
	r1, err := noRedir.Get(firstBootURL)
	if err != nil {
		t.Fatalf("first BootURL: %v", err)
	}
	_ = r1.Body.Close()
	if r1.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 from first BootURL, got %d", r1.StatusCode)
	}
	var localCookie *http.Cookie
	for _, ck := range r1.Cookies() {
		if ck.Name == "nyairo_session" {
			localCookie = ck
		}
	}
	if localCookie == nil {
		t.Fatalf("missing local session cookie")
	}

	replayBoot, err := noRedir.Get(firstBootURL)
	if err != nil {
		t.Fatalf("replay BootURL: %v", err)
	}
	_ = replayBoot.Body.Close()
	if replayBoot.StatusCode != http.StatusForbidden {
		t.Fatalf("replayed BootURL must fail 403, got %d", replayBoot.StatusCode)
	}
	secondBootURL := d.BootURL()
	if secondBootURL == firstBootURL {
		t.Fatalf("expected fresh BootURL after consumption")
	}
	r2, err := noRedir.Get(secondBootURL)
	if err != nil {
		t.Fatalf("second BootURL: %v", err)
	}
	_ = r2.Body.Close()
	if r2.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 from fresh BootURL, got %d", r2.StatusCode)
	}

	// 2. Mint paired token and exchange over pinned Tailscale host.
	pairReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/v07/pair-access", strings.NewReader(`{"enable_tailscale":true}`))
	pairReq.Header.Set("Content-Type", "application/json")
	pairReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	pairReq.AddCookie(localCookie)
	pairResp, err := noRedir.Do(pairReq)
	if err != nil {
		t.Fatalf("POST pair-access: %v", err)
	}
	var pairDoc map[string]any
	_ = json.NewDecoder(pairResp.Body).Decode(&pairDoc)
	_ = pairResp.Body.Close()
	tok, _ := pairDoc["pair_token"].(string)
	if tok == "" {
		t.Fatalf("missing pair_token: %+v", pairDoc)
	}

	exchReq, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/__nyairo_pair?t="+tok, nil)
	exchReq.Host = "nyairo-box.tail1234.ts.net"
	exchReq.Header.Set("X-Forwarded-Proto", "https")
	exchResp, err := noRedir.Do(exchReq)
	if err != nil {
		t.Fatalf("GET __nyairo_pair: %v", err)
	}
	_ = exchResp.Body.Close()
	if exchResp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 from __nyairo_pair, got %d", exchResp.StatusCode)
	}
	var pairedCookie *http.Cookie
	for _, ck := range exchResp.Cookies() {
		if ck.Name == "nyairo_session" {
			pairedCookie = ck
		}
	}
	if pairedCookie == nil {
		t.Fatalf("missing paired cookie")
	}

	// 3. Cross-tailnet Host header must be rejected with 403 FORBIDDEN_HOST once pinned.
	otherTS, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/version", nil)
	otherTS.Host = "other-node.evil999.ts.net"
	otherTS.Header.Set("Origin", "https://other-node.evil999.ts.net")
	otherTS.AddCookie(pairedCookie)
	otherTSResp, err := noRedir.Do(otherTS)
	if err != nil {
		t.Fatalf("other tailnet GET: %v", err)
	}
	_ = otherTSResp.Body.Close()
	if otherTSResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign .ts.net host, got %d", otherTSResp.StatusCode)
	}

	// 4. Paired session is blocked from all local admin/config/log/channel/update/pair-mint routes.
	blocked := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/config", ""},
		{http.MethodPost, "/api/config", `{}`},
		{http.MethodGet, "/api/logs?name=desktop", ""},
		{http.MethodGet, "/api/soul", ""},
		{http.MethodGet, "/api/channels", ""},
		{http.MethodPost, "/api/install", `{}`},
		{http.MethodPost, "/api/update/check", `{}`},
		{http.MethodGet, "/api/v05/lan-mobile", ""},
		{http.MethodPost, "/api/v07/pair-access", `{}`},
		{http.MethodPost, "/api/quit", `{}`},
		{http.MethodGet, "/api/v07/desk/../config", ""},
	}
	for _, tc := range blocked {
		var bodyReader *strings.Reader
		if tc.body != "" {
			bodyReader = strings.NewReader(tc.body)
		} else {
			bodyReader = strings.NewReader("")
		}
		var req *http.Request
		if tc.method == http.MethodGet {
			req, _ = http.NewRequest(tc.method, "http://"+addr+tc.path, nil)
		} else {
			req, _ = http.NewRequest(tc.method, "http://"+addr+tc.path, bodyReader)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Nyairo-CSRF", d.csrfToken)
		}
		req.Host = "nyairo-box.tail1234.ts.net"
		req.Header.Set("Origin", "https://nyairo-box.tail1234.ts.net")
		req.AddCookie(pairedCookie)
		resp, err := noRedir.Do(req)
		if err != nil {
			t.Fatalf("paired %s %s err: %v", tc.method, tc.path, err)
		}
		var doc map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&doc)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || doc["reason_code"] != "DEPLOYER_LOCAL_ONLY" {
			t.Fatalf("expected 403 DEPLOYER_LOCAL_ONLY for paired %s %s, got %d %+v", tc.method, tc.path, resp.StatusCode, doc)
		}
	}
}
