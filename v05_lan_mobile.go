package main

// LAN access requires a selected interface, a trusted certificate and a device session.

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	v05LanMobileControlRoute = "/api/v05/lan-mobile"
	v05LanCookieName         = "nyairo_lan_session"
)

type v05LanMobileBridge struct {
	mu              sync.Mutex
	enabled         bool
	token           string
	pairingUntil    time.Time
	sessions        map[string]v05LanSession
	port            int
	lanIP           string
	certFingerprint string
	startedAt       string
	lastClientIP    string
	lastSeenAt      string
	ln              net.Listener
	srv             *http.Server
}

type v05LanSession struct {
	ExpiresAt time.Time
	PublicID  string
	LastSeen  time.Time
}

var (
	v05LanBridgesMu sync.Mutex
	v05LanBridges   = map[*Desktop]*v05LanMobileBridge{}
)

func (d *Desktop) lanMobileBridge() *v05LanMobileBridge {
	v05LanBridgesMu.Lock()
	defer v05LanBridgesMu.Unlock()
	b, ok := v05LanBridges[d]
	if !ok {
		b = &v05LanMobileBridge{sessions: map[string]v05LanSession{}}
		v05LanBridges[d] = b
	}
	return b
}

func (d *Desktop) registerV05LanMobileRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc(v05LanMobileControlRoute, d.handleV05LanMobileControl)
}

func availablePrivateLanIPv4() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			cidr, ok := addr.(*net.IPNet)
			if !ok || cidr.IP == nil {
				continue
			}
			ip := cidr.IP.To4()
			if ip == nil || !ip.IsPrivate() {
				continue
			}
			out = append(out, ip.String())
		}
	}
	return out
}

// buildLocalPairingMatrixSVG 零外部依赖本地生成紧凑 15x15 视觉核对码 SVG（配合短口令与局域网网址使用）。
func buildLocalPairingMatrixSVG(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	const cells = 15
	const scale = 8
	const pad = 8
	size := cells*scale + pad*2
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-label="局域网配对码">`, size, size, size, size)
	fmt.Fprintf(&sb, `<rect x="0" y="0" width="%d" height="%d" rx="8" fill="#fffdf8"/>`, size, size)
	drawFinder := func(ox, oy int) {
		for dy := 0; dy < 5; dy++ {
			for dx := 0; dx < 5; dx++ {
				border := dx == 0 || dx == 4 || dy == 0 || dy == 4
				center := dx == 2 && dy == 2
				if border || center {
					fmt.Fprintf(&sb, `<rect x="%d" y="%d" width="%d" height="%d" rx="1" fill="#2e2924"/>`, pad+(ox+dx)*scale, pad+(oy+dy)*scale, scale-1, scale-1)
				}
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(cells-5, 0)
	drawFinder(0, cells-5)

	bitIdx := 0
	for y := 0; y < cells; y++ {
		for x := 0; x < cells; x++ {
			if (x < 6 && y < 6) || (x >= cells-6 && y < 6) || (x < 6 && y >= cells-6) {
				continue
			}
			b := sum[(bitIdx/8)%len(sum)]
			on := ((b >> uint(bitIdx%8)) & 1) == 1
			bitIdx++
			if on {
				fmt.Fprintf(&sb, `<rect x="%d" y="%d" width="%d" height="%d" rx="1" fill="#4b3f35"/>`, pad+x*scale, pad+y*scale, scale-1, scale-1)
			}
		}
	}
	sb.WriteString(`</svg>`)
	return sb.String()
}

func (b *v05LanMobileBridge) statusSnapshotLocked() map[string]any {
	now := time.Now()
	activeClients := 0
	if !now.Before(b.pairingUntil) {
		b.token = ""
	}
	url := ""
	shortCode := ""
	svg := ""
	if b.enabled && b.port > 0 {
		host := b.lanIP
		if host == "" {
			host = "127.0.0.1"
		}
		url = fmt.Sprintf("https://%s:%d/mobile", host, b.port)
		if b.token != "" {
			shortCode = b.token
		}
		svg = buildLocalPairingMatrixSVG(url + "#" + b.certFingerprint + ":" + b.token)
	}
	ids := make([]string, 0, len(b.sessions))
	for token, session := range b.sessions {
		if !now.Before(session.ExpiresAt) {
			delete(b.sessions, token)
			continue
		}
		ids = append(ids, session.PublicID)
		if now.Sub(session.LastSeen) <= 15*time.Minute {
			activeClients++
		}
	}
	slices.Sort(ids)
	return map[string]any{
		"ok":                 true,
		"enabled":            b.enabled,
		"lan_ip":             b.lanIP,
		"port":               b.port,
		"mobile_url":         url,
		"pairing_code":       shortCode,
		"pairing_expires_at": b.pairingUntil.Format(time.RFC3339),
		"certificate_sha256": b.certFingerprint,

		"available_lan_ips":  availablePrivateLanIPv4(),
		"active_session_ids": ids,
		"pairing_svg":        svg,
		"started_at":         b.startedAt,
		"active_clients":     activeClients,
		"last_client_ip":     b.lastClientIP,
		"last_seen_at":       b.lastSeenAt,
		"privacy_note_cn":    "选择 Wi-Fi 网卡。开启前，在 %LOCALAPPDATA%\\nyairo 放入覆盖所选 IP 的服务器证书链 lan-mobile.crt 和私钥 lan-mobile.key。手机需信任签发证书的 CA。",
		"llm_calls":          0,
	}
}

func (b *v05LanMobileBridge) checkAuth(r *http.Request) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.enabled {
		return false
	}
	if c, err := r.Cookie(v05LanCookieName); err == nil && c != nil {
		token := strings.TrimSpace(c.Value)
		if session, ok := b.sessions[token]; ok && time.Now().Before(session.ExpiresAt) {
			b.recordClientLocked(r)
			session.LastSeen = time.Now()
			b.sessions[token] = session
			return true
		}
	}
	return false
}

func (b *v05LanMobileBridge) consumePairing(code string, r *http.Request) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.enabled || b.token == "" || !time.Now().Before(b.pairingUntil) ||
		subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(b.token)) != 1 {
		return "", false
	}
	b.token = ""
	b.pairingUntil = time.Time{}
	session := mustRandomHex(32)
	b.sessions[session] = v05LanSession{PublicID: mustRandomHex(8), ExpiresAt: time.Now().Add(24 * time.Hour), LastSeen: time.Now()}
	b.recordClientLocked(r)
	return session, true
}

func newV05LanTLSConfig(host string) (*tls.Config, string, error) {
	dir := appDataDir()
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "lan-mobile.crt"), filepath.Join(dir, "lan-mobile.key"))
	if err != nil {
		return nil, "", fmt.Errorf("请在 %s 配置 lan-mobile.crt（服务器证书链）和 lan-mobile.key（对应私钥）", dir)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, "", err
	}
	now := time.Now()
	if leaf.IsCA || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) || leaf.VerifyHostname(host) != nil {
		return nil, "", fmt.Errorf("服务器证书须在有效期内，IP SAN 须包含 %s", host)
	}
	if len(leaf.ExtKeyUsage) > 0 && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny) {
		return nil, "", fmt.Errorf("证书不支持 TLS 服务器认证")
	}
	fingerprint := sha256.Sum256(pair.Certificate[0])
	return &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}, hex.EncodeToString(fingerprint[:]), nil
}

func (b *v05LanMobileBridge) recordClientLocked(r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if host == "" {
		host = "lan-device"
	}
	now := time.Now()
	b.lastClientIP = host
	b.lastSeenAt = now.Format(time.RFC3339)
}

// SameSite cookies also travel between ports on the same host.
func v05LanSameOriginRequest(r *http.Request) bool {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && origin != "https://"+r.Host {
		return false
	}
	site := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	return site == "" || site == "same-origin" || site == "none"
}

func (d *Desktop) buildLanMobileMux(b *v05LanMobileBridge, host string) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("/mobile", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED"})
			return
		}
		if !b.checkAuth(r) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(renderV05PairingHTML()))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(renderV05MobileCompanionHTML(host)))
	})
	mux.HandleFunc("/mobile/api/pair", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED"})
			return
		}
		if !v05LanSameOriginRequest(r) {
			writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "FORBIDDEN_ORIGIN"})
			return
		}
		var req struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON"})
			return
		}
		session, ok := b.consumePairing(req.Code, r)
		if !ok {
			writePartnerV07JSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "PAIRING_REJECTED"})
			return
		}
		http.SetCookie(w, &http.Cookie{Name: v05LanCookieName, Value: session, Path: "/", HttpOnly: true, Secure: true,
			SameSite: http.SameSiteStrictMode, MaxAge: int((24 * time.Hour).Seconds())})
		writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	mux.HandleFunc("/mobile/api/glance", func(w http.ResponseWriter, r *http.Request) {
		ok := b.checkAuth(r)
		if !ok {
			writePartnerV07JSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "UNAUTHORIZED"})
			return
		}
		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED"})
			return
		}
		out := map[string]any{
			"ok":          true,
			"connected":   d != nil && portOpen(d.cfg.DayPort),
			"living_town": map[string]any{},
			"inner_spark": map[string]any{},
			"llm_calls":   0,
		}
		if d != nil && portOpen(d.cfg.DayPort) {
			if doc, code, err := d.phoneGetJSON(v05LivingTownUpstreamPath, 3*time.Second); err == nil && code == http.StatusOK && doc != nil {
				out["living_town"] = v05DeepSanitize(doc)
			}
			if doc, code, err := d.phoneGetJSON(v05InnerSparkUpstreamPath, 3*time.Second); err == nil && code == http.StatusOK && doc != nil {
				out["inner_spark"] = v05DeepSanitize(doc)
			}
		}
		writePartnerV07JSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("/mobile/api/action", func(w http.ResponseWriter, r *http.Request) {
		if !v05LanSameOriginRequest(r) {
			writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "FORBIDDEN_ORIGIN"})
			return
		}
		ok := b.checkAuth(r)
		if !ok {
			writePartnerV07JSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "UNAUTHORIZED"})
			return
		}
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED"})
			return
		}
		var raw map[string]any
		if !decodeStrictJSONObject(w, r, 64*1024, &raw) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON"})
			return
		}
		surface := strings.TrimSpace(v05Str(raw, "surface"))
		act := strings.TrimSpace(v05Str(raw, "action"))
		var (
			cleanPayload map[string]any
			errCode      int
			errBody      map[string]any
			upstreamPath string
		)
		switch surface {
		case "living_town":
			cleanPayload, errCode, errBody = buildV05LivingTownPartnerPayload(act, raw)
			upstreamPath = v05LivingTownUpstreamPath
		case "inner_spark":
			cleanPayload, errCode, errBody = buildV05InnerSparkPartnerPayload(act, raw)
			upstreamPath = v05InnerSparkUpstreamPath
		default:
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_SURFACE"})
			return
		}
		if errCode != 0 {
			writePartnerV07JSON(w, errCode, errBody)
			return
		}
		if d == nil || !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload("本地生活后台暂未启动"))
			return
		}
		upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON(upstreamPath, cleanPayload, 5*time.Second)
		if upErr != nil || upDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload("本地生活后台响应超时"))
			return
		}
		sanitized, _ := v05DeepSanitize(upDoc).(map[string]any)
		writePartnerV07JSON(w, upCode, sanitized)
	})

	return mux
}

func (d *Desktop) enableV05LanMobileLocked(b *v05LanMobileBridge, bindAddr string) error {
	if b.enabled && b.srv != nil {
		return nil
	}
	host, _, _ := net.SplitHostPort(bindAddr)
	tlsConfig, fingerprint, err := newV05LanTLSConfig(host)
	if err != nil {
		return err
	}
	ln, err := tls.Listen("tcp", bindAddr, tlsConfig)
	if err != nil {
		return err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return fmt.Errorf("unexpected listener address")
	}
	b.ln = ln
	b.port = tcpAddr.Port
	b.lanIP = host
	b.token = mustRandomHex(12)
	b.pairingUntil = time.Now().Add(5 * time.Minute)
	b.sessions = map[string]v05LanSession{}
	b.certFingerprint = fingerprint
	b.startedAt = time.Now().Format(time.RFC3339)
	b.enabled = true
	srv := &http.Server{
		Handler:           d.buildLanMobileMux(b, host),
		ReadHeaderTimeout: 5 * time.Second,
	}
	b.srv = srv
	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

func (b *v05LanMobileBridge) disableLocked() {
	b.enabled = false
	b.token = ""
	b.pairingUntil = time.Time{}
	b.sessions = map[string]v05LanSession{}
	b.certFingerprint = ""
	b.port = 0
	b.startedAt = ""
	b.lanIP, b.lastClientIP, b.lastSeenAt = "", "", ""
	srv := b.srv
	ln := b.ln
	b.srv = nil
	b.ln = nil
	if srv != nil {
		_ = srv.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (d *Desktop) handleV05LanMobileControl(w http.ResponseWriter, r *http.Request) {
	b := d.lanMobileBridge()
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		b.mu.Lock()
		snap := b.statusSnapshotLocked()
		b.mu.Unlock()
		writePartnerV07JSON(w, http.StatusOK, snap)
		return

	case http.MethodPost:
		if d != nil && strings.TrimSpace(d.csrfToken) != "" {
			if strings.TrimSpace(r.Header.Get("X-Nyairo-CSRF")) != d.csrfToken {
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"error":  "FORBIDDEN_CSRF",
					"reason": "FORBIDDEN_CSRF",
				})
				return
			}
		}
		var req struct {
			Action    string `json:"action"`
			BindAddr  string `json:"bind_addr"`
			SessionID string `json:"session_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(req.Action))
		b.mu.Lock()
		defer b.mu.Unlock()
		switch act {
		case "enable":
			bindAddr := strings.TrimSpace(req.BindAddr)
			host, _, splitErr := net.SplitHostPort(bindAddr)
			if splitErr != nil || (host != "127.0.0.1" && !slices.Contains(availablePrivateLanIPv4(), host)) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "LAN_BIND_ADDRESS_REQUIRED"})
				return
			}
			if err := d.enableV05LanMobileLocked(b, bindAddr); err != nil {
				writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{
					"ok":     false,
					"error":  "LAN_BIND_FAILED",
					"reason": err.Error(),
				})
				return
			}
		case "disable":
			b.disableLocked()
		case "rotate_token", "new_pairing":
			if !b.enabled {
				writePartnerV07JSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "NOT_ENABLED"})
				return
			}
			if act == "rotate_token" {
				clear(b.sessions)
			}
			b.token = mustRandomHex(12)
			b.pairingUntil = time.Now().Add(5 * time.Minute)
		case "revoke_device":
			if req.SessionID == "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "SESSION_ID_REQUIRED"})
				return
			}
			for token, session := range b.sessions {
				if session.PublicID == strings.TrimSpace(req.SessionID) {
					delete(b.sessions, token)
				}
			}
		default:
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_ACTION"})
			return
		}
		writePartnerV07JSON(w, http.StatusOK, b.statusSnapshotLocked())
		return

	default:
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED"})
	}
}

func renderV05PairingHTML() string {
	return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Nyairo 配对</title>
<style>body{font-family:system-ui;margin:2rem;background:#f8f4ec;color:#2e2924}main{max-width:25rem;margin:auto;background:#fffdf8;padding:1.5rem;border-radius:1rem}input,button{font:inherit;padding:.7rem;border-radius:.6rem}input{width:12rem;border:1px solid #cbb}button{background:#4b3f35;color:white;border:0}button:disabled{opacity:.6;cursor:wait}</style>
</head>
<body>
<main>
<h1>床头同屋小窗</h1>
<p>请输入桌面端显示的一次性配对码。每个配对码只能使用一次。</p>
<form id="pairingForm">
<input id="pairingCode" autocomplete="one-time-code" aria-label="一次性配对码" autocapitalize="none" spellcheck="false" required>
<button id="pairingSubmit" type="submit">配对</button>
</form>
<p id="pairingStatus" role="status" aria-live="polite" aria-atomic="true"></p>
</main>
<script>
const pairingForm = document.getElementById('pairingForm');
const pairingCode = document.getElementById('pairingCode');
const pairingSubmit = document.getElementById('pairingSubmit');
const pairingStatus = document.getElementById('pairingStatus');
let submitting = false;
pairingForm.addEventListener('submit', async event => {
  event.preventDefault();
  if (submitting) return;
  submitting = true;
  pairingSubmit.disabled = true;
  pairingForm.setAttribute('aria-busy', 'true');
  pairingStatus.textContent = '正在配对，请稍候…';
  try {
    const response = await fetch('/mobile/api/pair', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({code: pairingCode.value})
    });
    if (response.ok) {
      pairingStatus.textContent = '配对成功，正在打开小窗…';
      window.location.reload();
    } else if (response.status === 401) {
      pairingStatus.textContent = '配对码无效或已过期，请回桌面端换新。';
    } else {
      pairingStatus.textContent = '电脑端暂时无法完成配对，请稍后重试。';
    }
  } catch (error) {
    pairingStatus.textContent = '网络连接失败，请确认手机与电脑连接同一 Wi-Fi 后重试。';
  } finally {
    submitting = false;
    pairingSubmit.disabled = false;
    pairingForm.removeAttribute('aria-busy');
  }
});
</script>
</body>
</html>`
}

func renderV05MobileCompanionHTML(lanIP string) string {
	safeIP := html.EscapeString(lanIP)
	return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1">
<title>Nyairo · 床头同屋小窗</title>
<style>
  body{margin:0;padding:16px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;background:#f8f4ec;color:#2e2924;line-height:1.55}
  .wrap{max-width:480px;margin:0 auto}
  .card{background:#fffdf8;border:1px solid #e6dccd;border-radius:14px;padding:14px 16px;margin-bottom:12px;box-shadow:0 2px 8px rgba(46,41,36,.04)}
  h1{font-size:18px;margin:0 0 4px}
  h2{font-size:14px;margin:0 0 8px;color:#5a4c3e}
  .muted{font-size:12px;color:#7a6f64}
  .row{display:flex;gap:8px;flex-wrap:wrap;margin-top:8px}
  button{background:#4b3f35;color:#fffdf8;border:none;border-radius:10px;padding:8px 12px;font-size:13px;cursor:pointer}
  button.sec{background:#efe7da;color:#2e2924}
  input{flex:1;min-width:140px;border:1px solid #d7cbb8;border-radius:10px;padding:8px 10px;font-size:14px;background:#fff}
  .pill{display:inline-block;padding:3px 9px;border-radius:99px;background:#efe7da;font-size:12px;margin:2px 4px 2px 0}
</style>
</head>
<body>
<div class="wrap">
  <div class="card">
    <h1>床头同屋小窗</h1>
    <div class="muted">局域网直连（` + safeIP + `）· 仅看屋里与镇上近况，不碰私密配置</div>
  </div>
  <div class="card" id="glanceCard">
    <h2>屋里与镇上此刻</h2>
    <div id="glanceText" class="muted">正在读取近况...</div>
    <div class="row">
      <button class="sec" onclick="refreshGlance()">刷新近况</button>
      <button class="sec" onclick="quickMove('home')">我回屋了</button>
      <button class="sec" onclick="quickMove('river_pier')">去河边吹风</button>
      <button class="sec" onclick="feedKitten()">喂巷口小猫</button>
    </div>
  </div>
  <div class="card">
    <h2>往雾窗上哈气写一句</h2>
    <div id="frostState" class="muted">加载中...</div>
    <div class="row">
      <input id="frostInput" maxlength="40" placeholder="写一句晚安或明早见（天亮会慢慢化掉）">
      <button onclick="sendFrost()">写上去</button>
    </div>
  </div>
  <div id="msgTip" class="muted"></div>
</div>
<script>
async function refreshGlance(){
  try{
    const r=await fetch('/mobile/api/glance');
    const d=await r.json();
    const lt=d.living_town||{};
    const sp=d.inner_spark||{};
    const pp=lt.partner_presence||{};
    const tp=lt.ta_presence||{};
    const kit=lt.alley_kitten||{};
    const spec=lt.rare_spectacle&&lt.rare_spectacle.title_cn?(' · 今日奇景：'+lt.rare_spectacle.title_cn):'';
    document.getElementById('glanceText').textContent=
      'TA 位置：'+(tp.location_name_cn||tp.location_id||'屋里')+
      ' | 我的落脚点：'+(pp.location_name_cn||pp.location_id||'屋里')+
      ' | 巷口猫：'+(kit.nickname||kit.stage_label_cn||'小奶猫')+spec;
    const wf=sp.window_frost;
    document.getElementById('frostState').textContent=(wf&&!wf.melted&&wf.text)?('玻璃上留着：「'+wf.text+'」'):'玻璃现在干干净净的，晚上凉了可以写一句。';
  }catch(e){
    document.getElementById('glanceText').textContent='暂时连不上电脑端，请确认电脑没休眠。';
  }
}

async function postAct(payload){
  const r=await fetch('/mobile/api/action',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(payload)});
  const d=await r.json();
  document.getElementById('msgTip').textContent=d.ok?'已经同步回屋里了。':('没发出去：'+(d.reason||d.error||'稍后再试'));
  refreshGlance();
}
function quickMove(spot){postAct({surface:'living_town',action:'move_partner_to_spot',target_spot_id:spot,bringing_umbrella:false});}
function feedKitten(){postAct({surface:'living_town',action:'greet_or_feed_kitten',interaction_kind:'feed',note_cn:'睡前从手机顺手留点猫粮'});}
function sendFrost(){
  const v=(document.getElementById('frostInput').value||'').trim();
  if(!v)return;
  document.getElementById('frostInput').value='';
  postAct({surface:'inner_spark',action:'sketch_window_frost',text:v,weather:'breezy_cool',temp_c:7.0});
}
refreshGlance();
</script>
</body>
</html>`
}
