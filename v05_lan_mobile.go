package main

// v05_lan_mobile.go: 0.5 第 93 章「躺床上用手机连回屋里 · 局域网同屋窗与多设备分寸」
//
// 安全设计：
//   1. 默认严格关闭（enabled=false，绝不自动监听 0.0.0.0），只有用户本人在桌面端显式开启才启动独立局域网端口；
//   2. 每次开启或换口令都会用 crypto/rand 生成高熵 32 位十六进制配对口令，并支持随时一键断开立即释放端口；
//   3. 手机端访问 /mobile 必须携带有效配对口令或已下发的 HttpOnly SameSite=Strict 会话 Cookie，
//      所有未认证请求一律返回 401 UNAUTHORIZED；
//   4. 手机端仅暴露安全伴侣只读快照与轻互动（看屋里近况、改自己所在镇上位置、写雾窗哈气留言、喂巷口小猫），
//      绝不暴露主体凭据、绝不暴露桌面端 CSRF、绝不开放文件或配置修改权限；
//   5. 零外部 CDN / 零第三方库依赖：本地生成紧凑视觉配对码 SVG 与自包含响应式手机网页。

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	v05LanMobileControlRoute = "/api/v05/lan-mobile"
	v05LanCookieName         = "nyairo_lan_pair"
)

type v05LanMobileBridge struct {
	mu           sync.Mutex
	enabled      bool
	token        string
	port         int
	lanIP        string
	startedAt    string
	lastClientIP string
	lastSeenAt   string
	clientCount  int
	seenClients  map[string]time.Time
	ln           net.Listener
	srv          *http.Server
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
		b = &v05LanMobileBridge{seenClients: map[string]time.Time{}}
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

func generateV05LanToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("nyairo-lan-%d", time.Now().UnixNano())))
		return hex.EncodeToString(sum[:16])
	}
	return hex.EncodeToString(buf)
}

func detectPrivateLanIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	fallback := ""
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			s := ip4.String()
			if strings.HasPrefix(s, "192.168.") {
				return s
			}
			if fallback == "" && (strings.HasPrefix(s, "10.") || strings.HasPrefix(s, "172.")) {
				fallback = s
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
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
	for ip, ts := range b.seenClients {
		if now.Sub(ts) <= 15*time.Minute {
			activeClients++
		} else {
			delete(b.seenClients, ip)
		}
	}
	b.clientCount = activeClients

	url := ""
	shortCode := ""
	svg := ""
	if b.enabled && b.port > 0 && b.token != "" {
		host := b.lanIP
		if host == "" {
			host = "127.0.0.1"
		}
		url = fmt.Sprintf("http://%s:%d/mobile?pair=%s", host, b.port, b.token)
		if len(b.token) >= 8 {
			shortCode = strings.ToUpper(b.token[:4] + "-" + b.token[4:8])
		}
		svg = buildLocalPairingMatrixSVG(url)
	}
	return map[string]any{
		"ok":               true,
		"enabled":          b.enabled,
		"lan_ip":           b.lanIP,
		"port":             b.port,
		"mobile_url":       url,
		"pairing_code":     shortCode,
		"pairing_svg":      svg,
		"started_at":       b.startedAt,
		"active_clients":   b.clientCount,
		"last_client_ip":   b.lastClientIP,
		"last_seen_at":     b.lastSeenAt,
		"privacy_note_cn":  "仅限同一 Wi-Fi 局域网内访问；关闭开关或退出桌面程序后端口立刻释放，绝不暴露主体私密凭据。",
		"llm_calls":        0,
	}
}

func (b *v05LanMobileBridge) checkAuth(r *http.Request) (bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.enabled || b.token == "" {
		return false, false
	}
	expected := []byte(b.token)
	if q := strings.TrimSpace(r.URL.Query().Get("pair")); q != "" {
		if subtle.ConstantTimeCompare([]byte(q), expected) == 1 {
			b.recordClientLocked(r)
			return true, true
		}
		return false, false
	}
	if h := strings.TrimSpace(r.Header.Get("X-Nyairo-Mobile-Token")); h != "" {
		if subtle.ConstantTimeCompare([]byte(h), expected) == 1 {
			b.recordClientLocked(r)
			return true, false
		}
		return false, false
	}
	if c, err := r.Cookie(v05LanCookieName); err == nil && c != nil {
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(c.Value)), expected) == 1 {
			b.recordClientLocked(r)
			return true, false
		}
	}
	return false, false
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
	b.seenClients[host] = now
	b.lastClientIP = host
	b.lastSeenAt = now.Format(time.RFC3339)
}

func (d *Desktop) buildLanMobileMux(b *v05LanMobileBridge) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("/mobile", func(w http.ResponseWriter, r *http.Request) {
		ok, viaQuery := b.checkAuth(r)
		if !ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("未配对或口令已失效，请在电脑端重新开启床头手机连接。"))
			return
		}
		if viaQuery {
			b.mu.Lock()
			tok := b.token
			b.mu.Unlock()
			http.SetCookie(w, &http.Cookie{
				Name:     v05LanCookieName,
				Value:    tok,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(renderV05MobileCompanionHTML(b.lanIP)))
	})

	mux.HandleFunc("/mobile/api/glance", func(w http.ResponseWriter, r *http.Request) {
		ok, _ := b.checkAuth(r)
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
		ok, _ := b.checkAuth(r)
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
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "0.0.0.0:0"
	}
	ln, err := net.Listen("tcp", bindAddr)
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
	b.lanIP = detectPrivateLanIPv4()
	if strings.HasPrefix(bindAddr, "127.0.0.1:") {
		b.lanIP = "127.0.0.1"
	}
	b.token = generateV05LanToken()
	b.startedAt = time.Now().Format(time.RFC3339)
	b.enabled = true
	srv := &http.Server{
		Handler:           d.buildLanMobileMux(b),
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
	b.port = 0
	b.startedAt = ""
	b.seenClients = map[string]time.Time{}
	b.clientCount = 0
	srv := b.srv
	ln := b.ln
	b.srv = nil
	b.ln = nil
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (d *Desktop) handleV05LanMobileControl(w http.ResponseWriter, r *http.Request) {
	b := d.lanMobileBridge()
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
			Action   string `json:"action"`
			BindAddr string `json:"bind_addr"`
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
			bindAddr := "0.0.0.0:0"
			if strings.HasPrefix(strings.TrimSpace(req.BindAddr), "127.0.0.1:") {
				bindAddr = strings.TrimSpace(req.BindAddr)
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
		case "rotate_token":
			if !b.enabled {
				writePartnerV07JSON(w, http.StatusConflict, map[string]any{
					"ok":     false,
					"error":  "NOT_ENABLED",
					"reason": "请先开启局域网手机连接",
				})
				return
			}
			b.token = generateV05LanToken()
			b.seenClients = map[string]time.Time{}
			b.clientCount = 0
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
