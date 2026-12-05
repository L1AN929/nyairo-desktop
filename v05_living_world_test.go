package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestV05LanMobileDefaultOffAuthAndRevoke(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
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

	roots := installLANTestCertificate(t)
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
	if strings.Contains(mobileURL, "?") || !strings.HasSuffix(mobileURL, "/mobile") {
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

	baseNoToken := mobileURL
	untrusted := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()}}
	defer untrusted.CloseIdleConnections()
	if resp, err := (&http.Client{Timeout: 3 * time.Second, Transport: untrusted}).Get(mobileURL); err == nil {
		resp.Body.Close()
		t.Fatal("phone client accepted an untrusted LAN certificate")
	}
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Timeout: 3 * time.Second, Jar: jar, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}

	// 4. Unauthenticated /mobile -> 401
	resp401, err := cli.Get(baseNoToken)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	resp401.Body.Close()
	if resp401.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp401.StatusCode)
	}

	// 5. The page first shows a pairing form. Pairing is a one-time POST.
	respOK, err := cli.Get(mobileURL)
	if err != nil {
		t.Fatalf("paired request failed: %v", err)
	}
	bodyBytes, _ := io.ReadAll(respOK.Body)
	respOK.Body.Close()
	if respOK.StatusCode != http.StatusUnauthorized || !strings.Contains(string(bodyBytes), "一次性配对码") {
		t.Fatalf("expected pairing page, got %d", respOK.StatusCode)
	}
	code, _ := enDoc["pairing_code"].(string)
	pairBody := strings.NewReader(`{"code":"` + code + `"}`)
	pairReq, _ := http.NewRequest(http.MethodPost, baseNoToken+"/api/pair", pairBody)
	pairReq.Header.Set("Content-Type", "application/json")
	pairResp, err := cli.Do(pairReq)
	if err != nil || pairResp.StatusCode != http.StatusOK {
		t.Fatalf("pairing failed: %v status=%v", err, pairResp.StatusCode)
	}
	cookies := pairResp.Cookies()
	if len(cookies) != 1 || cookies[0].Name != v05LanCookieName || !cookies[0].Secure || !cookies[0].HttpOnly ||
		cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].MaxAge != 24*60*60 || cookies[0].Path != "/" {
		t.Fatalf("pairing cookie lacks session security attributes: %v", cookies)
	}
	pairResp.Body.Close()
	respAuthed, err := cli.Get(mobileURL)
	if err != nil || respAuthed.StatusCode != http.StatusOK {
		t.Fatalf("authenticated mobile page failed: %v status=%v", err, respAuthed.StatusCode)
	}
	respAuthed.Body.Close()

	// A second one-time pairing code keeps the first device session active.
	recAdd := httptest.NewRecorder()
	addReq := httptest.NewRequest(http.MethodPost, v05LanMobileControlRoute, strings.NewReader(`{"action":"new_pairing"}`))
	addReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	mux.ServeHTTP(recAdd, addReq)
	if recAdd.Code != http.StatusOK {
		t.Fatalf("new pairing failed: %d", recAdd.Code)
	}
	var addDoc map[string]any
	if err := json.Unmarshal(recAdd.Body.Bytes(), &addDoc); err != nil {
		t.Fatal(err)
	}
	deviceIDs, _ := addDoc["active_session_ids"].([]any)
	if len(deviceIDs) != 1 {
		t.Fatalf("expected one independently revocable device id, got %v", deviceIDs)
	}
	respRetained, err := cli.Get(mobileURL)
	if err != nil || respRetained.StatusCode != http.StatusOK {
		t.Fatalf("adding a device revoked the first: %v status=%v", err, respRetained.StatusCode)
	}
	respRetained.Body.Close()
	revokeBody, _ := json.Marshal(map[string]any{"action": "revoke_device", "session_id": deviceIDs[0]})
	revokeReq := httptest.NewRequest(http.MethodPost, v05LanMobileControlRoute, bytes.NewReader(revokeBody))
	revokeReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	revokeResp := httptest.NewRecorder()
	mux.ServeHTTP(revokeResp, revokeReq)
	if revokeResp.Code != http.StatusOK {
		t.Fatalf("per-device revoke failed: %d", revokeResp.Code)
	}
	respRevoked, err := cli.Get(mobileURL)
	if err != nil || respRevoked.StatusCode != http.StatusUnauthorized {
		t.Fatalf("device session survived revocation: %v status=%v", err, respRevoked.StatusCode)
	}
	respRevoked.Body.Close()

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

func installLANTestCertificate(t *testing.T) *x509.CertPool {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	serverPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err = x509.CreateCertificate(rand.Reader, leaf, ca, &serverPriv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(serverPriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDataDir(), 0700); err != nil {
		t.Fatal(err)
	}
	for file, block := range map[string]*pem.Block{"lan-mobile.crt": {Type: "CERTIFICATE", Bytes: der}, "lan-mobile.key": {Type: "PRIVATE KEY", Bytes: key}} {
		if err := os.WriteFile(filepath.Join(appDataDir(), file), pem.EncodeToMemory(block), 0600); err != nil {
			t.Fatal(err)
		}
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return roots
}

func TestLanRequiresConfiguredCertificateForSelectedIP(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if _, _, err := newV05LanTLSConfig("127.0.0.1"); err == nil {
		t.Fatal("missing certificate accepted")
	}
	installLANTestCertificate(t)
	if _, _, err := newV05LanTLSConfig("192.168.1.15"); err == nil {
		t.Fatal("wrong IP certificate accepted")
	}
}

func TestV05PairingCodeExpiresAtDeadline(t *testing.T) {
	bridge := &v05LanMobileBridge{
		enabled:      true,
		token:        "single-use-code",
		pairingUntil: time.Now(),
		sessions:     map[string]v05LanSession{},
	}
	request := httptest.NewRequest(http.MethodPost, "/mobile/api/pair", nil)
	if _, ok := bridge.consumePairing("single-use-code", request); ok {
		t.Fatal("pairing code was accepted at its expiry deadline")
	}
}

func TestV05LanPairingConcurrentSingleRedemption(t *testing.T) {
	bridge := &v05LanMobileBridge{
		enabled: true, token: "single-use-code", pairingUntil: time.Now().Add(time.Minute),
		sessions: map[string]v05LanSession{},
	}
	d := &Desktop{cfg: Config{DayPort: 1}}
	mux := d.buildLanMobileMux(bridge, "127.0.0.1")
	const clients = 32
	start := make(chan struct{})
	results := make(chan int, clients)
	var group sync.WaitGroup
	for range clients {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			req := httptest.NewRequest(http.MethodPost, "https://127.0.0.1:9876/mobile/api/pair", strings.NewReader(`{"code":"single-use-code"}`))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			results <- rec.Code
		}()
	}
	close(start)
	group.Wait()
	close(results)
	succeeded := 0
	for status := range results {
		switch status {
		case http.StatusOK:
			succeeded++
		case http.StatusUnauthorized:
		default:
			t.Fatalf("unexpected concurrent pairing response: %d", status)
		}
	}
	if succeeded != 1 || len(bridge.sessions) != 1 || bridge.token != "" {
		t.Fatalf("one code yielded %d successes and %d sessions, token=%q", succeeded, len(bridge.sessions), bridge.token)
	}
}

func TestV05LanBrowserOriginGuards(t *testing.T) {
	for _, route := range []string{"pair", "action"} {
		for _, browser := range []struct {
			name   string
			origin string
			site   string
			status int
		}{
			{"same-origin", "https://127.0.0.1:9876", "same-origin", http.StatusOK},
			{"native-client", "", "", http.StatusOK},
			{"other-port", "https://127.0.0.1:9877", "", http.StatusForbidden},
			{"same-site-metadata", "", "same-site", http.StatusForbidden},
			{"cross-site-metadata", "", "cross-site", http.StatusForbidden},
			{"other-scheme", "http://127.0.0.1:9876", "", http.StatusForbidden},
			{"opaque-origin", "null", "", http.StatusForbidden},
		} {
			t.Run(route+"/"+browser.name, func(t *testing.T) {
				bridge := &v05LanMobileBridge{
					enabled: true, token: "single-use-code", pairingUntil: time.Now().Add(time.Minute),
					sessions: map[string]v05LanSession{"device-cookie": {PublicID: "device", ExpiresAt: time.Now().Add(time.Hour)}},
				}
				d := &Desktop{cfg: Config{DayPort: 1}}
				body := `{"code":"single-use-code"}`
				if route == "action" {
					body = `{"surface":"living_town","action":"move_partner_to_spot","target_spot_id":"home","bringing_umbrella":false}`
				}
				req := httptest.NewRequest(http.MethodPost, "https://127.0.0.1:9876/mobile/api/"+route, strings.NewReader(body))
				// A simple browser request can carry JSON as text/plain without a CORS preflight.
				req.Header.Set("Content-Type", "text/plain")
				req.Header.Set("Origin", browser.origin)
				req.Header.Set("Sec-Fetch-Site", browser.site)
				req.AddCookie(&http.Cookie{Name: v05LanCookieName, Value: "device-cookie"})
				rec := httptest.NewRecorder()
				d.buildLanMobileMux(bridge, "127.0.0.1").ServeHTTP(rec, req)
				if rec.Code != browser.status {
					t.Fatalf("expected %d, got %d: %s", browser.status, rec.Code, rec.Body.String())
				}
				if browser.status == http.StatusForbidden && (bridge.token != "single-use-code" || !bridge.sessions["device-cookie"].LastSeen.IsZero()) {
					t.Fatal("rejected browser request changed pairing or session state")
				}
			})
		}
	}
}

func TestV05LanSessionExpiryRevocationRotationDisable(t *testing.T) {
	for _, action := range []string{"expiry", "revoke_device", "rotate_token", "disable"} {
		t.Run(action, func(t *testing.T) {
			d := &Desktop{csrfToken: "session-test-csrf", cfg: Config{DayPort: 1}}
			bridge := d.lanMobileBridge()
			bridge.enabled = true
			bridge.token = "old-pairing-code"
			bridge.pairingUntil = time.Now().Add(time.Minute)
			bridge.sessions = map[string]v05LanSession{
				"first-cookie":  {PublicID: "first-device", ExpiresAt: time.Now().Add(time.Hour)},
				"second-cookie": {PublicID: "second-device", ExpiresAt: time.Now().Add(time.Hour)},
			}
			if action == "expiry" {
				session := bridge.sessions["first-cookie"]
				session.ExpiresAt = time.Now()
				bridge.sessions["first-cookie"] = session
			} else {
				req := httptest.NewRequest(http.MethodPost, v05LanMobileControlRoute, strings.NewReader(`{"action":"`+action+`","session_id":"first-device"}`))
				req.Header.Set("X-Nyairo-CSRF", d.csrfToken)
				rec := httptest.NewRecorder()
				d.handleV05LanMobileControl(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("control failed: %d %s", rec.Code, rec.Body.String())
				}
			}
			mux := d.buildLanMobileMux(bridge, "127.0.0.1")
			for _, token := range []string{"first-cookie", "second-cookie"} {
				req := httptest.NewRequest(http.MethodGet, "https://127.0.0.1:9876/mobile", nil)
				req.AddCookie(&http.Cookie{Name: v05LanCookieName, Value: token})
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				want := http.StatusUnauthorized
				if token == "second-cookie" && (action == "expiry" || action == "revoke_device") {
					want = http.StatusOK
				}
				if rec.Code != want {
					t.Fatalf("%s after %s: expected %d, got %d", token, action, want, rec.Code)
				}
			}
			if action == "rotate_token" || action == "disable" {
				if _, ok := bridge.consumePairing("old-pairing-code", httptest.NewRequest(http.MethodPost, "/mobile/api/pair", nil)); ok {
					t.Fatal("old pairing code survived rotation or disable")
				}
			}
		})
	}
}

func TestV05LanRealChromeSecurity(t *testing.T) {
	if os.Getenv("NYAIRO_LAN_CHROME_E2E") != "1" {
		t.Skip("set NYAIRO_LAN_CHROME_E2E=1 to run the isolated real Chrome LAN test")
	}
	chromePath := os.Getenv("NYAIRO_CHROME_EXE")
	if chromePath == "" {
		chromePath = `C:\Program Files\Google\Chrome\Application\chrome.exe`
	}
	if _, err := os.Stat(chromePath); err != nil {
		t.Fatal(err)
	}
	nodePath := os.Getenv("NYAIRO_NODE_EXE")
	if nodePath == "" {
		var err error
		nodePath, err = exec.LookPath("node")
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	installLANTestCertificate(t)
	tlsConfig, _, err := newV05LanTLSConfig("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(tlsConfig.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	spki := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	var upstreamMu sync.Mutex
	upstreamGets, upstreamPosts := 0, 0
	validPartnerRequest := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = io.WriteString(w, `{"ok":true,"csrf_token":"lan-browser-upstream-csrf"}`)
			return
		}
		upstreamMu.Lock()
		defer upstreamMu.Unlock()
		switch r.URL.Path {
		case v05LivingTownUpstreamPath:
			if r.Method == http.MethodPost {
				upstreamPosts++
				var payload map[string]any
				decodeErr := json.NewDecoder(r.Body).Decode(&payload)
				validPartnerRequest = decodeErr == nil && payload["action"] == "move_partner_to_spot" && payload["target_spot_id"] == "home" &&
					r.Header.Get("X-CSRF-Token") == "lan-browser-upstream-csrf" && r.Header.Get("Origin") == "http://"+r.Host
				for _, header := range []string{"Authorization", "X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor"} {
					validPartnerRequest = validPartnerRequest && r.Header.Get(header) == ""
				}
				_, _ = io.WriteString(w, `{"ok":true,"applied_action":"move_partner_to_spot"}`)
				return
			}
			upstreamGets++
			_, _ = io.WriteString(w, `{"ok":true,"ta_presence":{"location_name_cn":"浏览器测试小屋"}}`)
		case v05InnerSparkUpstreamPath:
			upstreamGets++
			_, _ = io.WriteString(w, `{"ok":true,"window_frost":{"melted":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	d := &Desktop{csrfToken: mustRandomHex(16), cfg: Config{DayPort: upstream.Listener.Addr().(*net.TCPAddr).Port}}
	bridge := d.lanMobileBridge()
	bridge.mu.Lock()
	err = d.enableV05LanMobileLocked(bridge, "127.0.0.1:0")
	initialStatus := bridge.statusSnapshotLocked()
	bridge.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		bridge.mu.Lock()
		bridge.disableLocked()
		bridge.mu.Unlock()
	}()
	control := httptest.NewServer(http.HandlerFunc(d.handleV05LanMobileControl))
	defer control.Close()
	mobileURL := initialStatus["mobile_url"].(string)
	// The attack page shares the certificate/IP but has a different HTTPS port.
	attack := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		target, _ := json.Marshal(strings.TrimSuffix(mobileURL, "/mobile") + "/mobile/api/action")
		_, _ = io.WriteString(w, `<!doctype html><button id="attack">Send cross-port request</button><script>
document.getElementById('attack').onclick=async()=>{
 try { await fetch(`+string(target)+`,{method:'POST',credentials:'include',headers:{'Content-Type':'text/plain'},body:JSON.stringify({surface:'living_town',action:'move_partner_to_spot',target_spot_id:'home'})}); }
 catch (error) { window.attackError=error.name; }
 finally { window.attackDone=true; }
};</script>`)
	}))
	attack.TLS = tlsConfig.Clone()
	attack.StartTLS()
	defer attack.Close()
	config, err := json.Marshal(map[string]any{
		"chromePath": chromePath, "profilePath": t.TempDir(), "mobileURL": mobileURL,
		"pairingCode": initialStatus["pairing_code"], "spki": base64.StdEncoding.EncodeToString(spki[:]),
		"controlURL": control.URL, "controlCSRF": d.csrfToken, "attackURL": attack.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, nodePath, filepath.Join("testdata", "lan_mobile_chrome.mjs"))
	cmd.Stdin = bytes.NewReader(config)
	output, err := cmd.CombinedOutput()
	t.Logf("Real Chrome LAN result\n%s", output)
	if err != nil {
		t.Fatalf("Chrome LAN security test failed: %v", err)
	}
	upstreamMu.Lock()
	defer upstreamMu.Unlock()
	if upstreamGets < 2 || upstreamPosts != 1 || !validPartnerRequest {
		t.Fatalf("unexpected upstream traffic: GETs=%d POSTs=%d valid-partner-request=%v", upstreamGets, upstreamPosts, validPartnerRequest)
	}
	t.Log("Synthetic upstream received authenticated glance and exactly one allowed partner action with CSRF/Origin and no subject credentials")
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
