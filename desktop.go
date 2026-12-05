package main

// 桌面主程序：一个窗口 + 一个只读数据接口 + 一个主管状态接口。
//
// 数据来源全部是 v0.3.0-rc1 真实写出的文件，不依赖任何未发布的组件。

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

//go:embed web/index.html
var webFS embed.FS

// 缩放自检：页面报上来的 devicePixelRatio
var (
	dprMu   sync.Mutex
	dprSeen string
	dprAt   time.Time
)

type pairedSessionCtxKey struct{}

type Desktop struct {
	cfg                 Config
	sup                 *Supervisor
	addr                string
	srv                 *http.Server
	bootMu              sync.Mutex
	bootToken           string
	sessionToken        string
	pairedSessionToken  string
	csrfToken           string
	phoneCSRFMu         sync.Mutex
	phoneCSRFVal        string
	phoneCSRFPort       int
	pairMu              sync.Mutex
	pairTokens          map[string]time.Time
	allowTailscaleHost  bool
	pinnedTailscaleHost string
	lastKnownModel      string
	skipOSExitForTest   bool
}

func NewDesktop(cfg Config, sup *Supervisor) *Desktop {
	return &Desktop{
		cfg:                cfg,
		sup:                sup,
		bootToken:          mustRandomHex(32),
		sessionToken:       mustRandomHex(32),
		pairedSessionToken: mustRandomHex(32),
		csrfToken:          mustRandomHex(32),
		pairTokens:         make(map[string]time.Time),
	}
}

func (d *Desktop) ensureBootToken() string {
	if d == nil {
		return ""
	}
	d.bootMu.Lock()
	defer d.bootMu.Unlock()
	if strings.TrimSpace(d.bootToken) == "" {
		d.bootToken = mustRandomHex(32)
	}
	return d.bootToken
}

func (d *Desktop) consumeBootToken(cand string) bool {
	if d == nil {
		return false
	}
	d.bootMu.Lock()
	defer d.bootMu.Unlock()
	if cand == "" || d.bootToken == "" || !constantTimeEq(cand, d.bootToken) {
		return false
	}
	d.bootToken = ""
	return true
}

func (d *Desktop) ensurePairedSessionToken() string {
	if d == nil {
		return ""
	}
	d.pairMu.Lock()
	defer d.pairMu.Unlock()
	if strings.TrimSpace(d.pairedSessionToken) == "" {
		d.pairedSessionToken = mustRandomHex(32)
	}
	return d.pairedSessionToken
}

func (d *Desktop) pairedTokenValue() string {
	if d == nil {
		return ""
	}
	d.pairMu.Lock()
	defer d.pairMu.Unlock()
	return strings.TrimSpace(d.pairedSessionToken)
}

func isLoopbackHostOrIP(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	host := s
	if h, _, err := net.SplitHostPort(s); err == nil {
		host = h
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isLocalDeployerRequest 判定当前请求是否来自电脑本机部署者会话（GAP-07）：
//   - 若携带远程/手机配对签发的 pairedSessionToken（Cookie 或 Bearer），一律视为非本机部署者；
//   - 若 Host 为 Tailscale 域名、X-Forwarded-For 非回环、或 RemoteAddr 非本机回环（127.0.0.1 / ::1 / 测试空 RemoteAddr 兼容），一律视为非本机部署者。
func (d *Desktop) isLocalDeployerRequest(r *http.Request) bool {
	if d == nil || r == nil {
		return false
	}
	if v, ok := r.Context().Value(pairedSessionCtxKey{}).(bool); ok && v {
		return false
	}
	if pt := d.pairedTokenValue(); pt != "" {
		if ck, err := r.Cookie("nyairo_session"); err == nil && ck != nil && constantTimeEq(ck.Value, pt) {
			return false
		}
		if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authz, "Bearer ") {
			tok := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
			if constantTimeEq(tok, pt) {
				return false
			}
		}
	}
	if d.isAllowedTailscaleHost(r.Host) {
		return false
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" && !isLoopbackHostOrIP(first) {
			return false
		}
	}
	if ra := strings.TrimSpace(r.RemoteAddr); ra != "" && !isLoopbackHostOrIP(ra) {
		return false
	}
	return true
}

func (d *Desktop) requireLocalDeployer(w http.ResponseWriter, r *http.Request) bool {
	if !d.isLocalDeployerRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":          false,
			"error":       "DEPLOYER_LOCAL_ONLY",
			"reason_code": "DEPLOYER_LOCAL_ONLY",
			"reason":      "这项初始边界确认仅限在电脑本机窗口操作",
		})
		return false
	}
	return true
}

func isAllowedForPairedSession(reqPath, method string) bool {
	if reqPath == "" || strings.Contains(reqPath, "..") || strings.Contains(reqPath, "//") {
		return false
	}
	isRead := method == http.MethodGet || method == http.MethodHead
	switch reqPath {
	case "/", "/index.html", "/favicon.ico", "/logo.png", "/logo-dark.png", "/wordmark.png", "/wordmark-dark.png":
		return isRead
	case "/api/version", "/api/health", "/api/identity", "/api/v07/pair-access":
		return isRead
	case "/api/talk", "/api/talk/stream", "/api/talk/stop", "/api/history", "/api/sessions", "/api/session":
		return true
	}
	for _, staticPrefix := range []string{"/styles/", "/js/", "/media/"} {
		if strings.HasPrefix(reqPath, staticPrefix) {
			return isRead
		}
	}
	for _, blocked := range []string{
		"/api/v07/backup",
		"/api/v07/setup",
		"/api/v07/uninstall",
		"/api/v07/suitcase",
		"/api/v07/v02-governance",
		"/api/v07/v02-runtime-migration",
		"/api/v05/lan-mobile",
		"/api/v05/window-roof",
		"/api/v05/world-editor/open",
		"/api/v05/companion-web/open",
		"/api/v05/memory/control",
		"/api/v05/memory/enable",
		"/api/v05/model/test",
	} {
		if reqPath == blocked || strings.HasPrefix(reqPath, blocked+"/") {
			return false
		}
	}
	for _, prefix := range []string{"/api/v05/", "/api/v05-stage/", "/api/v07/", "/api/v08/", "/api/v09/"} {
		if strings.HasPrefix(reqPath, prefix) {
			return true
		}
	}
	return false
}

// wrapPairedSessionMux 让通用桌面会话中间件同时接纳本机 sessionToken 与远程配对 pairedSessionToken，
// 同时向后续路由完整保留原始 pairedSessionToken Cookie / Context 标记，并严格限制远程配对会话仅能访问白名单路由。
func (d *Desktop) wrapPairedSessionMux(mux http.Handler) http.Handler {
	type origCreds struct {
		cookies []string
		authz   string
	}
	type origCredsKey struct{}

	restoringInner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if oc, ok := r.Context().Value(origCredsKey{}).(origCreds); ok {
			r.Header.Del("Cookie")
			for _, c := range oc.cookies {
				r.Header.Add("Cookie", c)
			}
			if oc.authz != "" {
				r.Header.Set("Authorization", oc.authz)
			} else {
				r.Header.Del("Authorization")
			}
		}
		isPaired, _ := r.Context().Value(pairedSessionCtxKey{}).(bool)
		if (isPaired || d.isAllowedTailscaleHost(r.Host)) &&
			r.URL.Path != "/__nyairo_boot" && r.URL.Path != "/__nyairo_pair" &&
			!isAllowedForPairedSession(r.URL.Path, r.Method) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"ok":          false,
				"error":       "DEPLOYER_LOCAL_ONLY",
				"reason_code": "DEPLOYER_LOCAL_ONLY",
				"reason":      "这项本机管理与配置操作仅限在电脑本机窗口操作",
			})
			return
		}
		mux.ServeHTTP(w, r)
	})
	secured := secureDesktopMux(d, restoringInner)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pt := d.pairedTokenValue()
		if pt == "" || d.sessionToken == "" || r.URL.Path == "/__nyairo_boot" || r.URL.Path == "/__nyairo_pair" {
			secured.ServeHTTP(w, r)
			return
		}
		matchedCookie := false
		if ck, err := r.Cookie("nyairo_session"); err == nil && ck != nil && constantTimeEq(ck.Value, pt) {
			matchedCookie = true
		}
		matchedBearer := false
		if !matchedCookie {
			if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authz, "Bearer ") {
				tok := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
				if constantTimeEq(tok, pt) {
					matchedBearer = true
				}
			}
		}
		if !matchedCookie && !matchedBearer {
			secured.ServeHTTP(w, r)
			return
		}

		orig := origCreds{
			cookies: append([]string(nil), r.Header.Values("Cookie")...),
			authz:   r.Header.Get("Authorization"),
		}
		ctx := context.WithValue(r.Context(), pairedSessionCtxKey{}, true)
		ctx = context.WithValue(ctx, origCredsKey{}, orig)
		r2 := r.WithContext(ctx)
		r2.Header = r.Header.Clone()
		if matchedCookie {
			existingCookies := r.Cookies()
			r2.Header.Del("Cookie")
			for _, c := range existingCookies {
				cp := *c
				if cp.Name == "nyairo_session" && constantTimeEq(cp.Value, pt) {
					cp.Value = d.sessionToken
				}
				r2.AddCookie(&cp)
			}
		}
		if matchedBearer {
			r2.Header.Set("Authorization", "Bearer "+d.sessionToken)
		}
		secured.ServeHTTP(w, r2)
	})
}

func (d *Desktop) notifyPartnerArriveAsync(urgent bool) {
	if d == nil || !portOpen(d.cfg.DayPort) {
		return
	}
	_, _, _ = d.phonePostJSON("/api/phone/emotion/tension", map[string]any{
		"action":         "partner_arrive",
		"partner_urgent": urgent,
	}, 1200*time.Millisecond)
}

func (d *Desktop) notifyClearSessionThreadsAsync() {
	if d == nil || !portOpen(d.cfg.DayPort) {
		return
	}
	_, _, _ = d.phonePostJSON("/api/phone/autonomy/rhythm", map[string]any{
		"action": "clear_session_threads",
	}, 1500*time.Millisecond)
}

func (d *Desktop) notifyModelCarrierCheckAsync(models ...string) {
	var m string
	for i := len(models) - 1; i >= 0; i-- {
		if cand := strings.TrimSpace(models[i]); cand != "" {
			m = cand
			break
		}
	}
	if d == nil || m == "" || !portOpen(d.cfg.DayPort) {
		return
	}
	rmPayload := map[string]any{
		"action":        "record_carrier_check",
		"model_id":      m,
		"operation_key": "desk-v02rm-" + mustRandomHex(8),
	}
	_, _, _ = d.phonePostPartnerCSRFJSON("/api/phone/v02/runtime-migration", rmPayload, 1800*time.Millisecond)
}

func (d *Desktop) captureReunionAnchorBeforeQuit() {
	if d == nil || !portOpen(d.cfg.DayPort) {
		return
	}
	deadline := time.Now().Add(380 * time.Millisecond)
	rem := time.Until(deadline)
	if rem <= 0 {
		return
	}
	_, code, err := d.phonePostJSON("/api/phone/reunion", map[string]any{
		"action": "capture",
	}, rem)
	if (err != nil || code == http.StatusNotFound) && time.Until(deadline) > 40*time.Millisecond {
		_, _, _ = d.phonePostJSON("/api/phone/home/reunion-anchor", map[string]any{
			"action": "capture",
		}, time.Until(deadline))
	}
}

func (d *Desktop) syncWindowTitle(name string) {
	if strings.TrimSpace(name) == "" {
		return
	}
	gWinMu.Lock()
	wv := gWin
	gWinMu.Unlock()
	if wv != nil {
		wv.Dispatch(func() {
			wv.SetTitle(name)
			wv.Eval("void 0;")
		})
	}
}

func normalizeTailscaleHost(hostHdr string) (string, bool) {
	h := strings.TrimSpace(hostHdr)
	if h == "" {
		return "", false
	}
	if splitHost, _, err := net.SplitHostPort(h); err == nil {
		h = splitHost
	} else if strings.Contains(h, ":") {
		return "", false
	}
	h = strings.ToLower(strings.TrimSpace(h))
	if !strings.HasSuffix(h, ".ts.net") {
		return "", false
	}
	rest := strings.TrimSuffix(h, ".ts.net")
	if strings.Count(rest, ".") != 1 {
		return "", false
	}
	parts := strings.Split(rest, ".")
	for _, lbl := range parts {
		if len(lbl) == 0 || len(lbl) > 63 || lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return "", false
			}
		}
	}
	return h, true
}

func (d *Desktop) isAllowedTailscaleHost(hostHdr string) bool {
	if d == nil {
		return false
	}
	h, ok := normalizeTailscaleHost(hostHdr)
	if !ok {
		return false
	}
	d.pairMu.Lock()
	enabled := d.allowTailscaleHost
	pinned := d.pinnedTailscaleHost
	d.pairMu.Unlock()
	if !enabled {
		return false
	}
	if pinned != "" {
		return h == pinned
	}
	return true
}

func (d *Desktop) BootURL() string {
	return "http://" + d.addr + "/__nyairo_boot?t=" + d.ensureBootToken()
}

var (
	validPosixAbsPathRe = regexp.MustCompile(`^/[A-Za-z0-9._/\-]+$`)
	validWSLDistroRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ \-]{0,63}$`)
)

func validateWSLPosixPath(p string) error {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" || !validPosixAbsPathRe.MatchString(p) || strings.Contains(p, "..") || strings.Contains(p, "//") {
		return errors.New("WSL 路径必须是干净的绝对路径（如 /root/nyairo-v051）")
	}
	return nil
}

func validateWSLDistro(name string) error {
	name = strings.TrimSpace(name)
	if !validWSLDistroRe.MatchString(name) {
		return errors.New("WSL 发行版名称格式无效")
	}
	return nil
}

func isUnsafePort(port int) bool {
	if port == 10080 || port == 2049 || port == 3659 || port == 4045 || port == 6000 || port == 6697 {
		return true
	}
	if port >= 6665 && port <= 6669 {
		return true
	}
	return false
}

func (d *Desktop) Listen() (string, error) {
	var ln net.Listener
	var err error
	for i := 0; i < 10; i++ {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && isUnsafePort(tcpAddr.Port) {
			_ = ln.Close()
			continue
		}
		break
	}
	d.addr = ln.Addr().String()

	mux := http.NewServeMux()

	// ── 她的真实数据 ──
	mux.HandleFunc("/api/snapshot", func(w http.ResponseWriter, r *http.Request) {
		snap := d.cfg.Paths().Collect()
		if id := d.cfg.ReadIdentity(); id.Name != "" {
			snap.Name = id.Name
			snap.Pronoun = id.Pronoun
		}
		writeJSON(w, 200, snap)
	})

	// ── 主管状态 ──
	mux.HandleFunc("/api/sup/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.sup.Snapshot())
	})
	mux.HandleFunc("/api/sup/restart", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		go d.sup.Restart()
		writeJSON(w, 200, map[string]any{"ok": true, "accepted": true})
	})

	// ── 安装引导 ──
	mux.HandleFunc("/api/install", d.handleInstall)
	mux.HandleFunc("/api/install/state", d.handleInstallState)

	// ── 配置读写 ──
	mux.HandleFunc("/api/config", d.handleConfig)

	// ── 和她说话（走 api_server 的 /v1/runs，支持 SSE 流式增量与主动中断）──
	mux.HandleFunc("/api/talk", d.handleTalk)
	mux.HandleFunc("/api/talk/stream", d.handleTalkStream)
	mux.HandleFunc("/api/talk/stop", d.handleTalkStop)

	// ── 版本 ──
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"version": versionLabel, "ok": true})
	})

	// ── v0.8 健康档位与精力范围（只读，来自本地日服务）──
	mux.HandleFunc("/api/health", d.handleBodyHealth)

	// ── v0.5.1 世界与身体 / 随笔作品 / 记忆控制 / 世界编辑器 ──
	d.registerV05Routes(mux)
	d.registerV02WaveBRoutes(mux)
	d.registerV05LivingWorldRoutes(mux)
	d.registerV05LanMobileRoutes(mux)
	d.registerV05WindowRoofRoutes(mux)
	// v0.3 可见的日常起居：吃饭、睡觉、上课与自习（伴侣零凭据代理）
	d.registerV09DailyLivingRoutes(mux)

	// ── 更新 ──
	mux.HandleFunc("/api/update/check", d.handleUpdateCheck)
	mux.HandleFunc("/api/update/download", d.handleUpdateDownload)
	mux.HandleFunc("/api/update/install", d.handleUpdateInstall)
	mux.HandleFunc("/api/update/state", d.handleUpdateState)
	// ── logo（内嵌，不依赖 web 目录）──
	mux.HandleFunc("/wordmark.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(wordmarkPNG)
	})
	mux.HandleFunc("/wordmark-dark.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(wordmarkDarkPNG)
	})
	mux.HandleFunc("/logo-dark.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(logoDarkPNG)
	})
	mux.HandleFunc("/logo.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(logoPNG)
	})
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		if len(trayIcon) > 0 {
			w.Header().Set("Content-Type", "image/x-icon")
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(trayIcon)
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// ── 身份（名字 / 代词）──
	mux.HandleFunc("/api/identity", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, 200, d.cfg.ReadIdentityView())
		case http.MethodPost:
			var p struct {
				Name    string `json:"name"`
				Pronoun string `json:"pronoun"`
			}
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
				return
			}
			v, err := d.cfg.WriteIdentity(p.Name, p.Pronoun)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
				return
			}
			// 窗口标题跟着名字走
			d.syncWindowTitle(v.Name)
			// 若 0.2/0.5 本地生活服务在线，顺手同步更新角色包显示名与代词
			if portOpen(d.cfg.DayPort) {
				upDoc, upCode, upErr := d.phonePostJSON("/api/phone/character/pack", map[string]any{
					"action":       "update_identity",
					"display_name": v.Name,
					"pronouns":     v.Pronoun,
				}, 4*time.Second)
				if upErr == nil && (upCode >= 400 || (upDoc != nil && upDoc["ok"] == false)) {
					_, _, _ = d.phonePostJSON("/api/phone/character/pack", map[string]any{
						"action":       "update_pack",
						"display_name": v.Name,
						"pronouns":     v.Pronoun,
					}, 4*time.Second)
				}
			}
			// SOUL.md 变了，让网关重读
			if d.sup != nil {
				go d.sup.Reconfigure(d.cfg)
			}
			writeJSON(w, 200, map[string]any{"ok": true, "identity": v, "restarting": true})
		default:
			writeJSON(w, 405, map[string]any{"ok": false})
		}
	})
	// ── 完整人格设定（SOUL.md 在线编辑与恢复默认模板）──
	mux.HandleFunc("/api/soul", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, 200, map[string]any{"ok": true, "identity": d.cfg.ReadIdentityView()})
		case http.MethodPost:
			var p struct {
				Content       string `json:"content"`
				Reset         bool   `json:"reset"`
				ResetTemplate bool   `json:"reset_template"`
			}
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
				return
			}
			v, err := d.cfg.WriteSOUL(p.Content, p.Reset || p.ResetTemplate)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
				return
			}
			if d.sup != nil {
				go d.sup.Reconfigure(d.cfg)
			}
			writeJSON(w, 200, map[string]any{"ok": true, "identity": v, "restarting": true})
		default:
			writeJSON(w, 405, map[string]any{"ok": false})
		}
	})
	// ── 会话与多历史会话列表 ──
	mux.HandleFunc("/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"ok":       true,
			"current":  d.cfg.CurrentSession(),
			"sessions": d.cfg.ListSessions(40),
		})
	})
	mux.HandleFunc("/api/session", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var p struct {
				New      bool   `json:"new"`
				SwitchID string `json:"switch_id"`
				RenameID string `json:"rename_id"`
				Title    string `json:"title"`
			}
			_ = json.NewDecoder(r.Body).Decode(&p)
			if strings.TrimSpace(p.RenameID) != "" {
				if err := d.cfg.RenameSession(p.RenameID, p.Title); err != nil {
					writeJSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{
					"ok":       true,
					"session":  d.cfg.SessionInfoOf(strings.TrimSpace(p.RenameID)),
					"sessions": d.cfg.ListSessions(40),
				})
				return
			}
			if strings.TrimSpace(p.SwitchID) != "" {
				info, err := d.cfg.SwitchSession(p.SwitchID)
				if err != nil {
					writeJSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
					return
				}
				go d.notifyClearSessionThreadsAsync()
				writeJSON(w, 200, map[string]any{"ok": true, "session": info})
				return
			}
			if p.New {
				id := d.cfg.NewSession()
				go d.notifyClearSessionThreadsAsync()
				writeJSON(w, 200, map[string]any{"ok": true, "session": d.cfg.SessionInfoOf(id)})
				return
			}
		}
		writeJSON(w, 200, d.cfg.SessionInfoOf(d.cfg.CurrentSession()))
	})
	// ── 记忆明细 ──
	mux.HandleFunc("/api/evidence", func(w http.ResponseWriter, r *http.Request) {
		n := 100
		if v := r.URL.Query().Get("limit"); v != "" {
			if k, err := strconv.Atoi(v); err == nil {
				n = k
			}
		}
		writeJSON(w, 200, d.cfg.Paths().readEvidence(n))
	})
	// ── 对话历史（恢复上次聊到哪，支持按会话读取）──
	mux.HandleFunc("/api/history", func(w http.ResponseWriter, r *http.Request) {
		sid := strings.TrimSpace(r.URL.Query().Get("session"))
		if sid == "" || !validSessionIDRe.MatchString(sid) {
			sid = desktopSessionID()
		}
		limit := 80
		if v := r.URL.Query().Get("limit"); v != "" {
			if k, err := strconv.Atoi(v); err == nil && k > 0 && k <= 300 {
				limit = k
			}
		}
		writeJSON(w, 200, d.cfg.Paths().readHistory(sid, limit))
	})
	// ── 窗口几何（供退出前保存；也给自检用）──
	mux.HandleFunc("/api/window/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		gWinMu.Lock()
		wv := gWin
		gWinMu.Unlock()
		if wv == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "没有窗口"})
			return
		}
		st := captureWindowState(wv.Window())
		if st.Valid {
			saveWindowState(st)
		}
		writeJSON(w, 200, map[string]any{"ok": st.Valid,
			"x": st.X, "y": st.Y, "w": st.W, "h": st.H, "max": st.Maximized})
	})

	// ── 优雅退出（先快速留存离席重逢锚点、存几何，再关窗、停网关）──
	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		d.captureReunionAnchorBeforeQuit()
		writeJSON(w, 200, map[string]any{"ok": true})
		if d.skipOSExitForTest {
			return
		}
		go func() {
			time.Sleep(200 * time.Millisecond)
			gWinMu.Lock()
			wv := gWin
			gWinMu.Unlock()
			if wv != nil {
				if st := captureWindowState(wv.Window()); st.Valid {
					saveWindowState(st)
				}
			}
			// 必须先销毁窗口，否则 w.Run() 还在阻塞，进程不会退
			destroyWindow()
			quitOnce.Do(func() { close(quitCh) })
			// 兜底：等待单次优雅 shutdown 完成后确保进程退出，绝不留下僵尸进程
			go func() {
				shutdown()
				time.Sleep(300 * time.Millisecond)
				os.Exit(0)
			}()
		}()
	})
	// ── 开机自启 ──
	mux.HandleFunc("/api/autostart", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, 200, ReadAutostart())
		case http.MethodPost:
			var p struct {
				Enabled bool `json:"enabled"`
			}
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
				return
			}
			if err := SetAutostart(p.Enabled); err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "state": ReadAutostart()})
		default:
			writeJSON(w, 405, map[string]any{"ok": false})
		}
	})

	// ── 打开日志目录 ──
	mux.HandleFunc("/api/openlogdir", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		cmd := exec.Command("explorer.exe", appDataDir())
		hideWindow(cmd)
		_ = cmd.Start()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	// ── 日志 ──
	mux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		n := 200
		if v := r.URL.Query().Get("lines"); v != "" {
			if k, err := strconv.Atoi(v); err == nil {
				n = k
			}
		}
		writeJSON(w, 200, d.cfg.ReadLog(name, n))
	})
	// ── 诊断包 ──
	mux.HandleFunc("/api/diagnose", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		path, err := d.buildDiagnostics()
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
			return
		}
		st, _ := os.Stat(path)
		size := int64(0)
		if st != nil {
			size = st.Size()
		}
		// 顺手打开所在目录，用户不用自己找
		cmd := exec.Command("explorer.exe", "/select,"+path)
		hideWindow(cmd)
		_ = cmd.Start()
		writeJSON(w, 200, map[string]any{
			"ok": true, "path": path, "size": size,
			"name": filepath.Base(path),
		})
	})
	// ── WSL 环境 ──
	mux.HandleFunc("/api/env", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, detectWSLEnv(d.cfg))
	})
	// 换发行版（自动改用探测到的那个，并持久化）
	mux.HandleFunc("/api/env/use-suggested", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		env := detectWSLEnv(d.cfg)
		if env.Suggested == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": env.Error})
			return
		}
		cfg := d.cfg
		cfg.Distro = env.Suggested
		if cfg.Root == "/root/nyairo-v051" && cfg.Profile == "/root/.nyairo-rc1" {
			rootV051 := fmt.Sprintf(`\\wsl.localhost\%s\root\nyairo-v051\MANIFEST.json`, cfg.Distro)
			rootProf := fmt.Sprintf(`\\wsl.localhost\%s\root\.nyairo-rc1\chiyo\config.json`, cfg.Distro)
			if _, e1 := os.Stat(rootV051); e1 != nil {
				if _, e2 := os.Stat(rootProf); e2 != nil {
					if home := detectWSLHome(cfg.Distro); home != "" && home != "/root" {
						cfg.Root, cfg.Profile, cfg.DayRoot = resolveDefaultPathsForHome(home)
					}
				}
			}
		}
		if err := saveConfig(cfg); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
			return
		}
		d.cfg = cfg
		go d.sup.Reconfigure(cfg)
		writeJSON(w, 200, map[string]any{"ok": true, "distro": env.Suggested, "restarting": true})
	})
	// ── 滚动到某个元素（截图取证用，也方便帮助按钮跳转）
	mux.HandleFunc("/api/ui/scroll", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		id := r.URL.Query().Get("id")
		if id == "" {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "缺少 id"})
			return
		}
		gWinMu.Lock()
		wv := gWin
		gWinMu.Unlock()
		if wv == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "没有窗口"})
			return
		}
		js := "try{document.getElementById(" + strconv.Quote(id) +
			").scrollIntoView({block:'center'});}catch(e){}"
		wv.Dispatch(func() { wv.Eval(js) })
		writeJSON(w, 200, map[string]any{"ok": true, "id": id})
	})

	// ── 消息通道：QQ / 微信
	mux.HandleFunc("/api/channels", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.cfg.ReadChannels())
	})
	mux.HandleFunc("/api/channels/qq", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var body struct {
			Enabled  bool   `json:"enabled"`
			AppID    string `json:"app_id"`
			Secret   string `json:"secret"`
			Markdown bool   `json:"markdown"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
			return
		}
		if err := d.cfg.SaveQQ(body.Enabled, body.AppID, body.Secret, body.Markdown); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
			return
		}
		go d.sup.Restart()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/channels/weixin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var body struct {
			Enabled   bool   `json:"enabled"`
			AccountID string `json:"account_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
			return
		}
		if err := d.cfg.SaveWeixin(body.Enabled, body.AccountID); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
			return
		}
		go d.sup.Restart()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/channels/telegram", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var body struct {
			Enabled bool   `json:"enabled"`
			Token   string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
			return
		}
		if err := d.cfg.SaveTelegram(body.Enabled, body.Token); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
			return
		}
		go d.sup.Restart()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/channels/weixin/qr", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		writeJSON(w, 200, d.cfg.WeixinQRStart())
	})
	mux.HandleFunc("/api/channels/weixin/poll", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var body struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		token := strings.TrimSpace(body.Token)
		if token == "" {
			token = strings.TrimSpace(r.URL.Query().Get("token"))
		}
		st := d.cfg.WeixinQRPoll(token)
		if st.Phase == "confirmed" && st.AccountID != "" {
			_ = d.cfg.SaveWeixin(true, st.AccountID)
			go d.sup.Restart()
		}
		writeJSON(w, 200, st)
	})
	mux.HandleFunc("/api/channels/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"health": ReadChannelHealth()})
	})
	mux.HandleFunc("/api/channels/sessions", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"sessions": d.cfg.DiscoverSessions()})
	})
	mux.HandleFunc("/api/channels/binding", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var body struct {
			Platform string `json:"platform"`
			Key      string `json:"key"`
			Remove   bool   `json:"remove"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
			return
		}
		var err error
		if body.Remove {
			err = d.cfg.RemoveBinding(body.Platform, body.Key)
		} else {
			err = d.cfg.AddBinding(body.Platform, body.Key)
		}
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	// ── 一体式标题栏的窗口控制
	winH := func() unsafe.Pointer {
		gWinMu.Lock()
		defer gWinMu.Unlock()
		if gWin == nil {
			return nil
		}
		return gWin.Window()
	}
	mux.HandleFunc("/api/window/drag", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		// 派发到 UI 线程：SetWindowPos 跨线程虽然也能用，
		// 但和窗口自身的消息循环抢会更稳。
		gWinMu.Lock()
		wv := gWin
		gWinMu.Unlock()
		if wv != nil {
			h := wv.Window()
			wv.Dispatch(func() { dragBegin(h) })
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/window/dragend", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		dragEnd()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/window/min", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		windowMinimize(winH())
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/window/max", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		toggleMax(winH())
		// 状态变化要一点时间，回包里带上新状态省得前端再问
		writeJSON(w, 200, map[string]any{"ok": true, "maximized": isMaximized(winH())})
	})
	mux.HandleFunc("/api/window/close", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		go func() {
			time.Sleep(60 * time.Millisecond) // 先让回包写出去
			windowClose(winH())
		}()
	})
	mux.HandleFunc("/api/window/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"maximized": isMaximized(winH())})
	})
	mux.HandleFunc("/api/window/theme", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		light := r.URL.Query().Get("light") == "1"
		gWinMu.Lock()
		wv := gWin
		gWinMu.Unlock()
		if wv != nil {
			h := wv.Window()
			wv.Dispatch(func() { applyWindowTheme(h, light) })
		}
		writeJSON(w, 200, map[string]any{"ok": true, "light": light})
	})

	// ── 查询通道诊断：常驻进程是否在跑、服务了多少次
	mux.HandleFunc("/api/debug/sidecar", func(w http.ResponseWriter, r *http.Request) {
		up, served := gWorker.Stats()
		writeJSON(w, 200, map[string]any{"up": up, "served": served})
	})

	// ── 点击某个元素（截图取证用）
	mux.HandleFunc("/api/ui/click", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		id := r.URL.Query().Get("id")
		if id == "" {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "缺少 id"})
			return
		}
		gWinMu.Lock()
		wv := gWin
		gWinMu.Unlock()
		if wv == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "没有窗口"})
			return
		}
		js := "try{(document.getElementById(" + strconv.Quote(id) + ")||{click:function(){}}).click();}catch(e){}"
		wv.Dispatch(func() { wv.Eval(js) })
		writeJSON(w, 200, map[string]any{"ok": true, "id": id})
	})

	// ── 动效自检：让页面自己检查动画有没有真的在跑 ──
	mux.HandleFunc("/api/ui/probe", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		page := r.URL.Query().Get("page")
		switch page {
		case "her", "talk", "world", "memory", "settings":
		default:
			page = "memory"
		}
		gWinMu.Lock()
		wv := gWin
		gWinMu.Unlock()
		if wv == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "没有窗口"})
			return
		}
		// 只有一个占位符，避免参数错位
		js := strings.ReplaceAll(`
(function(){
  var P = "__PAGE__";
  try{
    go(P);
    setTimeout(function(){
      var el = function(s){ return document.querySelector(s); };
      var nm = function(n){ return n ? getComputedStyle(n).animationName : 'missing'; };
      var dly = function(n){ return n ? getComputedStyle(n).animationDelay : '-'; };
      var pageEl = el('#page-' + P);
      var firstRow = el('#page-' + P + ' .row');
      var dynRow = el('#page-' + P + ' #memList .row') || el('#page-' + P + ' #modules .row')
                 || el('#page-' + P + ' .chatwrap .msg') || el('#page-' + P + ' .step');
      var ind = el('#navInd');
      var anims = document.getAnimations ? document.getAnimations().length : -1;
      // 顺便验证展开器：点一下"显示全部"，看 grid-template-rows 有没有过渡
      var moreBtn = document.querySelector('.more');
      var expand = 'none';
      if (moreBtn) {
        var wrap = document.querySelector('.more-wrap');
        var before = wrap ? getComputedStyle(wrap).gridTemplateRows : 'no-wrap';
        moreBtn.click();
        var after = wrap ? getComputedStyle(wrap).gridTemplateRows : 'no-wrap';
        var cls = wrap ? wrap.className : 'no-wrap';
        var chev = moreBtn.querySelector('.chev');
        var chevT = chev ? getComputedStyle(chev).transform : 'no-chev';
        expand = 'rows:' + before + '->' + after + ',cls:' + cls + ',chev:' + chevT.slice(0,24);
      }

      var skNow = document.querySelectorAll('.sk-row').length;
      var renders = (typeof renderCount !== 'undefined') ? renderCount : -1;
      var chatEl = document.getElementById('chat');
      var chatKids = chatEl ? chatEl.children.length : -1;
      var histErr = window.__histErr || 'none';
      var histInfo = window.__histInfo || 'none';
      var lhCount = (typeof window.__lh !== 'undefined') ? window.__lh : 'none';
      var mRows = document.querySelectorAll('#chat .mrow').length;
      var mMeta = document.querySelectorAll('#chat .mrow .meta').length;
      var lhCount = (typeof window.__lh !== 'undefined') ? window.__lh : 'none';
      var histFlag = (typeof historyLoaded !== 'undefined') ? historyLoaded : 'undef';
      var ld = document.getElementById('liveDot');
      var liveRing = ld ? getComputedStyle(ld, '::after').animationName : 'missing';
      var liveCls = ld ? ld.className : 'missing';

      var act = document.querySelector('nav button.on');
      fetch('/api/ui/dpr?value=' + encodeURIComponent(
        'cur=' + (act ? act.dataset.page : 'none')
        + '|anims=' + anims
        + '|page=' + nm(pageEl)
        + '|row=' + nm(firstRow) + '@' + dly(firstRow)
        + '|dyn=' + nm(dynRow) + '@' + dly(dynRow)
        + '|ind=' + (ind ? getComputedStyle(ind).transform : 'missing')
        + '|expand=' + expand + '|sk=' + skNow
        + '|live=' + liveRing + '(' + liveCls + ')'
        + '|renders=' + renders + '|chat=' + chatKids + '|hist=' + histFlag + '|herr=' + histErr + '|hinfo=' + histInfo + '|lh=' + lhCount + '|mrow=' + mRows + '|meta=' + mMeta));
    }, 50);
  }catch(e){
    fetch('/api/ui/dpr?value=' + encodeURIComponent('error=' + e));
  }
})();
`, "__PAGE__", page)
		wv.Dispatch(func() { wv.Eval(js) })
		writeJSON(w, 200, map[string]any{"ok": true, "page": page, "js": js})
	})
	// ── 缩放自检：页面加载时把自己的 devicePixelRatio 报上来 ──
	// 用来确认"DPI 感知"和"浏览器缩放"没有叠加成 1.25×1.25。
	mux.HandleFunc("/api/ui/dpr", func(w http.ResponseWriter, r *http.Request) {
		if v := r.URL.Query().Get("value"); v != "" {
			if len(v) > 512 {
				v = v[:512]
			}
			dprMu.Lock()
			dprSeen = v
			dprAt = time.Now()
			dprMu.Unlock()
		}
		dprMu.Lock()
		out := map[string]any{"value": dprSeen, "at": dprAt.Format(time.RFC3339)}
		dprMu.Unlock()
		writeJSON(w, 200, out)
	})
	// ── 界面内导航（仅切页，无副作用；用于深链与自检）──
	mux.HandleFunc("/api/ui/nav", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		page := r.URL.Query().Get("page")
		switch page {
		case "her", "talk", "world", "memory", "settings", "install", "setup", "uninstall",
			"install:setup", "install:wsl", "install:uninstall",
			"world:map", "world:shop", "world:ev", "world:notes", "world:media", "world:social",
			"settings:model", "settings:identity", "settings:sys", "settings:env":
		default:
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "unknown page"})
			return
		}
		gWinMu.Lock()
		wv := gWin
		gWinMu.Unlock()
		if wv != nil {
			wv.Dispatch(func() {
				wv.Eval("location.hash=" + strconv.Quote(page) + "; void 0;")
			})
		}
		writeJSON(w, 200, map[string]any{"ok": true, "page": page})
	})
	// ── 本机一次性会话引导（签发 HttpOnly; SameSite=Strict 会话 Cookie 并立即 302 跳转，URL 不留存令牌）──
	mux.HandleFunc("/__nyairo_boot", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false})
			return
		}
		if !d.consumeBootToken(strings.TrimSpace(r.URL.Query().Get("t"))) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "INVALID_BOOT_TOKEN"})
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     "nyairo_session",
			Value:    d.sessionToken,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		dest := "/"
		if startRoute != "" {
			dest = "/#" + startRoute
		}
		http.Redirect(w, r, dest, http.StatusFound)
	})

	// ── 手机与 Tailscale 远程访问短期一次性配对令牌签发与兑换 ──
	mux.HandleFunc("/api/v07/pair-access", d.handleV07PairAccess)

	mux.HandleFunc("/__nyairo_pair", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false})
			return
		}
		cand := strings.TrimSpace(r.URL.Query().Get("t"))
		now := time.Now()
		matched := false
		d.pairMu.Lock()
		for k, exp := range d.pairTokens {
			if !exp.After(now) {
				delete(d.pairTokens, k)
				continue
			}
			if cand != "" && constantTimeEq(cand, k) {
				matched = true
				delete(d.pairTokens, k)
			}
		}
		if matched {
			if tsHost, ok := normalizeTailscaleHost(r.Host); ok && d.pinnedTailscaleHost == "" {
				d.pinnedTailscaleHost = tsHost
			}
		}
		d.pairMu.Unlock()

		if !matched {
			const msg = "配对链接已失效，请在电脑端重新点击生成"
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json") {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"ok":      false,
					"reason":  "INVALID_PAIR_TOKEN",
					"message": msg,
				})
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>配对链接已失效</title><body style="font-family:system-ui,-apple-system,sans-serif;padding:2.5rem 1.5rem;text-align:center;color:#222"><h3>` + msg + `</h3></body></html>`))
			return
		}

		isHTTPS := r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
		http.SetCookie(w, &http.Cookie{
			Name:     "nyairo_session",
			Value:    d.ensurePairedSessionToken(),
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   isHTTPS,
		})
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, "/", http.StatusFound)
	})

	// ── 静态页面与资源（注入每进程 CSRF 令牌与启动路由 + 严格安全头）──
	root, _ := fs.Sub(webFS, "web")
	fileSrv := http.FileServer(http.FS(root))
	rawIndex, _ := fs.ReadFile(root, "index.html")
	injectedIndex := strings.Replace(
		string(rawIndex),
		"</head>",
		`<meta name="nyairo-csrf" content="`+d.csrfToken+`">`+
			`<meta name="nyairo-start-route" content="`+startRoute+`">`+"\n</head>",
		1,
	)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; frame-src 'self' http://127.0.0.1:* http://localhost:*; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(injectedIndex))
			return
		}
		fileSrv.ServeHTTP(w, r)
	})

	// 将当前会话凭据以 0600 落盘到本机用户目录，仅允许当前 Windows 账号的诊断脚本读取
	sessFile := "desktop-session.json"
	if isStandaloneWizard() {
		sessFile = "wizard-session.json"
	}
	if sessJSON, mErr := json.MarshalIndent(map[string]string{
		"url":   "http://" + d.addr + "/",
		"token": d.sessionToken,
		"csrf":  d.csrfToken,
	}, "", "  "); mErr == nil {
		_ = os.WriteFile(filepath.Join(appDataDir(), sessFile), sessJSON, 0o600)
	}

	d.srv = &http.Server{Handler: d.wrapPairedSessionMux(mux), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := d.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("serve: %v", err)
		}
	}()
	return d.addr, nil
}

// handleV07PairAccess 处理手机与 Tailscale 远程访问配对状态查询（GET 100% 只读）与显式一次性配对令牌签发（POST）。
func (d *Desktop) handleV07PairAccess(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		now := time.Now()
		d.pairMu.Lock()
		tsEnabled := d.allowTailscaleHost
		activeTokens := 0
		for _, exp := range d.pairTokens {
			if exp.After(now) {
				activeTokens++
			}
		}
		d.pairMu.Unlock()

		baseURL := ""
		if strings.TrimSpace(d.addr) != "" {
			baseURL = "http://" + d.addr + "/"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                 true,
			"read_only":          true,
			"tailscale_enabled":  tsEnabled,
			"active_token_count": activeTokens,
			"has_active_token":   activeTokens > 0,
			"local_base_url":     baseURL,
			"pair_path_prefix":   "/__nyairo_pair?t=",
		})
		return

	case http.MethodPost:
		if !d.requireLocalDeployer(w, r) {
			return
		}
		var req struct {
			EnableTailscale *bool `json:"enable_tailscale"`
		}
		if !decodeOptionalJSONObject(w, r, 16*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		tok := mustRandomHex(32)
		now := time.Now()
		d.pairMu.Lock()
		if d.pairTokens == nil {
			d.pairTokens = make(map[string]time.Time)
		}
		for k, exp := range d.pairTokens {
			if !exp.After(now) {
				delete(d.pairTokens, k)
			}
		}
		for len(d.pairTokens) >= 8 {
			var oldestKey string
			var oldestExp time.Time
			for k, exp := range d.pairTokens {
				if oldestKey == "" || exp.Before(oldestExp) {
					oldestKey = k
					oldestExp = exp
				}
			}
			if oldestKey == "" {
				break
			}
			delete(d.pairTokens, oldestKey)
		}
		d.pairTokens[tok] = now.Add(15 * time.Minute)
		if req.EnableTailscale != nil {
			d.allowTailscaleHost = *req.EnableTailscale
			if !*req.EnableTailscale {
				d.pinnedTailscaleHost = ""
			}
		}
		tsEnabled := d.allowTailscaleHost
		d.pairMu.Unlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"pair_token":        tok,
			"local_pair_url":    "http://" + d.addr + "/__nyairo_pair?t=" + tok,
			"tailscale_enabled": tsEnabled,
		})
		return

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false})
		return
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// ── 配置 ────────────────────────────────────────────────────────

var yamlDefaultModelLineRe = regexp.MustCompile(`(?m)^\s*default\s*:\s*["']?([^"'\r\n#]+)["']?`)

func (c Config) ModelID() string {
	cfgPath := filepath.Join(c.Profile, "config.yaml")
	if !strings.Contains(c.Profile, `:\`) {
		cfgPath = filepath.Join(c.uncProfile(), "config.yaml")
	}
	if raw, err := os.ReadFile(cfgPath); err == nil {
		if m := yamlDefaultModelLineRe.FindStringSubmatch(string(raw)); len(m) >= 2 {
			if s := strings.TrimSpace(m[1]); s != "" {
				return s
			}
		}
	}
	if ms, err := c.ReadModel(); err == nil && strings.TrimSpace(ms.Model) != "" {
		return strings.TrimSpace(ms.Model)
	}
	return ""
}

func (d *Desktop) readKnownOrDiskModelID() string {
	if d == nil {
		return ""
	}
	d.pairMu.Lock()
	known := strings.TrimSpace(d.lastKnownModel)
	d.pairMu.Unlock()
	if known != "" {
		return known
	}
	cfgPath := filepath.Join(d.cfg.Profile, "config.yaml")
	if !strings.Contains(d.cfg.Profile, `:\`) {
		cfgPath = filepath.Join(d.cfg.uncProfile(), "config.yaml")
	}
	if raw, err := os.ReadFile(cfgPath); err == nil {
		if m := yamlDefaultModelLineRe.FindStringSubmatch(string(raw)); len(m) >= 2 {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

func (d *Desktop) setKnownModelID(m string) {
	if d == nil {
		return
	}
	d.pairMu.Lock()
	d.lastKnownModel = strings.TrimSpace(m)
	d.pairMu.Unlock()
}

type configPayload struct {
	Model         *ModelSettings `json:"model,omitempty"`
	APIKey        string         `json:"api_key,omitempty"`
	Chiyo         *ChiyoConfig   `json:"chiyo,omitempty"`
	Paths         *Config        `json:"paths,omitempty"`
	AnchorSeconds *int           `json:"anchor_seconds,omitempty"`
}

func (d *Desktop) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		model, merr := d.cfg.ReadModel()
		if merr == nil && strings.TrimSpace(model.Model) != "" {
			d.setKnownModelID(model.Model)
		}
		chiyo, cerr := d.cfg.ReadChiyo()
		wiring := d.cfg.ReadWiring()
		out := map[string]any{
			"ok":     true,
			"config": d.cfg,
			"model":  model,
			"chiyo":  chiyo,
			"wiring": map[string]any{
				"anchor_seconds": wiring.AnchorSeconds,
				"label":          windowLabel(wiring.AnchorSeconds),
			},
		}
		// 这里不能用 shortErr：它只取最后一段路径，
		// 会把"配置文件读不了（ScannerError）"截成"config.yaml"。
		if merr != nil {
			out["model_error"] = errText(merr)
		}
		if cerr != nil {
			out["chiyo_error"] = errText(cerr)
		}
		writeJSON(w, 200, out)

	case http.MethodPost:
		var p configPayload
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
			return
		}
		var errs []string
		oldModelID := d.readKnownOrDiskModelID()
		var switchedNewModel string

		if p.Paths != nil {
			cfg := *p.Paths
			if cfg.Distro == "" {
				cfg.Distro = d.cfg.Distro
			}
			if cfg.DayRoot == "" {
				cfg.DayRoot = d.cfg.DayRoot
			}
			if cfg.DayPort <= 0 {
				cfg.DayPort = d.cfg.DayPort
			}
			if cfg.EditorPort <= 0 {
				cfg.EditorPort = d.cfg.EditorPort
			}
			if err := validateWSLDistro(cfg.Distro); err != nil {
				errs = append(errs, err.Error())
			} else if err := validateWSLPosixPath(cfg.Root); err != nil {
				errs = append(errs, "Root "+err.Error())
			} else if err := validateWSLPosixPath(cfg.Profile); err != nil {
				errs = append(errs, "Profile "+err.Error())
			} else if cfg.DayRoot != "" && validateWSLPosixPath(cfg.DayRoot) != nil {
				errs = append(errs, "DayRoot 路径格式无效")
			} else if err := saveConfig(cfg); err != nil {
				errs = append(errs, "保存路径失败："+shortErr(err))
			} else {
				d.cfg = cfg
			}
		}
		if p.Model != nil {
			var writeErr error
			if strings.Contains(d.cfg.Profile, `:\`) {
				localYAML := fmt.Sprintf("model:\n  default: %q\n  provider: %q\n  base_url: %q\n",
					p.Model.Model, p.Model.Provider, p.Model.BaseURL)
				writeErr = os.WriteFile(filepath.Join(d.cfg.Profile, "config.yaml"), []byte(localYAML), 0o600)
			} else {
				writeErr = d.cfg.WriteModel(*p.Model, p.APIKey)
			}
			if writeErr != nil {
				errs = append(errs, "保存模型失败："+shortErr(writeErr))
			} else {
				candModel := strings.TrimSpace(p.Model.Model)
				if candModel != "" && candModel != oldModelID {
					switchedNewModel = candModel
				}
				if candModel != "" {
					d.setKnownModelID(candModel)
				}
			}
		}
		if p.Chiyo != nil {
			if err := d.cfg.WriteChiyo(*p.Chiyo); err != nil {
				errs = append(errs, "保存开关失败："+shortErr(err))
			}
		}
		if p.AnchorSeconds != nil {
			if err := d.cfg.WriteWiring(*p.AnchorSeconds); err != nil {
				errs = append(errs, "保存召回窗口失败："+shortErr(err))
			}
		}

		if len(errs) > 0 {
			writeJSON(w, 200, map[string]any{"ok": false, "errors": errs})
			return
		}
		if switchedNewModel != "" {
			go d.notifyModelCarrierCheckAsync(switchedNewModel)
		}
		// 配置变了就重启网关，让它读新配置
		if d.sup != nil {
			go d.sup.Reconfigure(d.cfg)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "restarting": true})

	default:
		writeJSON(w, 405, map[string]any{"ok": false})
	}
}

// ── 和她说话 ────────────────────────────────────────────────────

type talkReq struct {
	Text            string                `json:"text"`
	Urgent          bool                  `json:"urgent"`
	UrgentMsgID     string                `json:"urgent_msg_id"`
	UrgentMessageID string                `json:"urgent_message_id,omitempty"`
	ChannelMode     string                `json:"channel_mode,omitempty"`
	Images          []talkImageAttachment `json:"images,omitempty"`
}

// talkImageAttachment 是随消息一起发出的图片。
// 前端通常提交 data URL；也兼容 data / base64 两种纯 base64 字段。
type talkImageAttachment struct {
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	DataURL  string `json:"data_url,omitempty"`
	Data     string `json:"data,omitempty"`
	Base64   string `json:"base64,omitempty"`
}

const (
	talkMaxImages     = 3
	talkMaxImageBytes = 5 * 1024 * 1024
)

var talkAllowedImageMime = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/webp": true,
	"image/gif":  true,
}

// talkImagesForRun 校验并归一化图片附件，返回可安全交给 /v1/runs 的干净副本。
// 第二个返回值非空时表示校验失败，值即给前端的简短原因码。
func talkImagesForRun(images []talkImageAttachment) ([]map[string]any, string) {
	if len(images) == 0 {
		return nil, ""
	}
	if len(images) > talkMaxImages {
		return nil, "TOO_MANY_IMAGES"
	}
	out := make([]map[string]any, 0, len(images))
	for _, im := range images {
		raw := strings.TrimSpace(im.DataURL)
		if raw == "" {
			raw = strings.TrimSpace(im.Data)
		}
		if raw == "" {
			raw = strings.TrimSpace(im.Base64)
		}
		if raw == "" {
			return nil, "INVALID_IMAGE"
		}
		mime := strings.ToLower(strings.TrimSpace(im.MimeType))
		payload := raw
		if strings.HasPrefix(strings.ToLower(raw), "data:") {
			comma := strings.Index(raw, ",")
			if comma < 0 || !strings.Contains(strings.ToLower(raw[:comma]), "base64") {
				return nil, "INVALID_IMAGE"
			}
			head := raw[len("data:"):comma]
			if mime == "" {
				mime = strings.TrimSpace(strings.SplitN(head, ";", 2)[0])
			}
			payload = raw[comma+1:]
		} else if comma := strings.Index(raw, ","); comma > 0 && strings.Contains(strings.ToLower(raw[:comma]), "base64") {
			// 容错：允许省略 data: 前缀的 "image/png;base64,..."
			if mime == "" {
				mime = strings.TrimSpace(strings.SplitN(raw[:comma], ";", 2)[0])
			}
			payload = raw[comma+1:]
		}
		mime = strings.ToLower(strings.TrimSpace(mime))
		if mime == "image/jpg" {
			mime = "image/jpeg"
		}
		if !talkAllowedImageMime[mime] {
			return nil, "UNSUPPORTED_IMAGE_TYPE"
		}
		payload = strings.Join(strings.Fields(payload), "")
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(payload)
		}
		if err != nil || len(decoded) == 0 {
			return nil, "INVALID_IMAGE"
		}
		if len(decoded) > talkMaxImageBytes {
			return nil, "IMAGE_TOO_LARGE"
		}
		item := map[string]any{
			"mime_type": mime,
			"data_url":  "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(decoded),
		}
		if name := strings.TrimSpace(im.Name); name != "" {
			item["name"] = v04TruncateRunes(name, 80)
		}
		out = append(out, item)
	}
	return out, ""
}

// buildTalkRunBody 组装发往 /v1/runs 的请求体；有图片时原样带上 images 数组。
func buildTalkRunBody(input, channelMode string, images []map[string]any) []byte {
	return buildTalkRunBodyWithModel(input, channelMode, images, "")
}

func buildTalkRunBodyWithModel(input, channelMode string, images []map[string]any, modelOverride string) []byte {
	return buildTalkRunBodyWithRoute(input, channelMode, images, "", modelOverride)
}

func buildTalkRunBodyWithRoute(input, channelMode string, images []map[string]any, providerOverride, modelOverride string) []byte {
	payload := map[string]any{
		"input":        input,
		"session_id":   desktopSessionID(), // 固定会话，多轮才连贯
		"channel_mode": channelMode,
	}
	if p := strings.TrimSpace(providerOverride); p != "" {
		payload["provider"] = p
	}
	if m := strings.TrimSpace(modelOverride); m != "" {
		payload["model"] = m
	}
	if len(images) > 0 {
		payload["images"] = images
	}
	body, _ := json.Marshal(payload)
	return body
}

func (r talkReq) resolvedUrgentMessageID() string {
	if id := strings.TrimSpace(r.UrgentMessageID); id != "" {
		return id
	}
	return strings.TrimSpace(r.UrgentMsgID)
}

type talkResp struct {
	OK            bool           `json:"ok"`
	Status        string         `json:"status"`
	RunID         string         `json:"run_id"`
	Output        string         `json:"output"`
	Reply         string         `json:"reply,omitempty"`
	Reason        string         `json:"reason"`
	TookMs        int64          `json:"took_ms"`
	StopTriggered bool           `json:"stop_triggered,omitempty"`
	Aftercare     bool           `json:"aftercare,omitempty"`
	Deferred      map[string]any `json:"deferred,omitempty"`
}

// consumeUrgentPendingMessage 在急事敲门（urgent=true）正常转发/完成后核销对应的 pending_messages，防止残留 READY_TO_REPLY 孤儿记录。
func (d *Desktop) consumeUrgentPendingMessage(urgentMsgID, userText string) {
	if !portOpen(d.cfg.DayPort) {
		return
	}
	mid := strings.TrimSpace(urgentMsgID)
	if mid != "" {
		_, code, err := d.phonePostJSON("/api/phone/autonomy/rhythm", map[string]any{
			"action":  "clear_delivered_messages",
			"msg_ids": []string{mid},
		}, 1500*time.Millisecond)
		if err == nil && code == http.StatusOK {
			return
		}
	}
	trimmed := strings.TrimSpace(userText)
	if trimmed == "" {
		return
	}
	rDoc, rCode, rErr := d.phoneGetJSON("/api/phone/autonomy/rhythm", 1500*time.Millisecond)
	if rErr != nil || rCode != http.StatusOK || rDoc == nil {
		return
	}
	dMap, _ := rDoc["data"].(map[string]any)
	if dMap == nil {
		return
	}
	var rawList []any
	if rr, ok := dMap["reply_rhythm"].(map[string]any); ok {
		rawList, _ = rr["pending_messages"].([]any)
	}
	if len(rawList) == 0 {
		rawList, _ = dMap["pending_messages"].([]any)
	}
	var ids []string
	for _, it := range rawList {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		st, _ := m["status"].(string)
		urg, _ := m["urgent"].(bool)
		txt, _ := m["preview_text"].(string)
		if txt == "" {
			txt, _ = m["text"].(string)
		}
		if txt == "" {
			txt, _ = m["user_text"].(string)
		}
		id, _ := m["msg_id"].(string)
		if id == "" {
			id, _ = m["id"].(string)
		}
		cleanPreview := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(txt), "…"), "..."))
		textMatched := cleanPreview != "" && (strings.TrimSpace(txt) == trimmed || strings.HasPrefix(trimmed, cleanPreview))
		idMatched := mid != "" && strings.TrimSpace(id) == mid
		if idMatched || (strings.EqualFold(strings.TrimSpace(st), "READY_TO_REPLY") && (urg || mid != "") && textMatched && strings.TrimSpace(id) != "") {
			ids = append(ids, strings.TrimSpace(id))
		}
	}
	if len(ids) > 0 {
		_, _, _ = d.phonePostJSON("/api/phone/autonomy/rhythm", map[string]any{
			"action":  "clear_delivered_messages",
			"msg_ids": ids,
		}, 1500*time.Millisecond)
	}
}

// rccApi 与 rc1 的 api_server 对话。
// 走 /v1/runs（agent 通道），而不是 /v1/chat/completions（那是直连模型）。
func (d *Desktop) handleTalk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false})
		return
	}
	var req talkReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (strings.TrimSpace(req.Text) == "" && len(req.Images) == 0) {
		writeJSON(w, 400, map[string]any{"ok": false, "reason": "EMPTY_TEXT"})
		return
	}
	images, imgReason := talkImagesForRun(req.Images)
	if imgReason != "" {
		writeJSON(w, 400, map[string]any{"ok": false, "reason": imgReason})
		return
	}
	trimmed := strings.TrimSpace(req.Text)
	if trimmed == "" {
		trimmed = "看看这张图片。"
	}
	resolvedUrgentID := req.resolvedUrgentMessageID()
	effectiveUrgent := req.Urgent || resolvedUrgentID != ""
	go d.notifyPartnerArriveAsync(effectiveUrgent)

	// 实时对话前置总闸门（含 36B 最高优先级安全停止词零 LLM 短路 / 反交易换同意 / 三档尺度路由 + 41 自主节律延迟门 + 0.3 生活生态瞬时导引）
	autonomyEval := d.evaluateAutonomyBeforeTalkWithID(trimmed, effectiveUrgent, resolvedUrgentID)
	if autonomyEval.StopTriggered {
		careReply := autonomyEval.StopCareReply
		writeJSON(w, 200, map[string]any{
			"ok":             true,
			"status":         "completed",
			"stop_triggered": true,
			"aftercare":      true,
			"reply":          careReply,
			"output":         careReply,
		})
		return
	}
	if autonomyEval.Deferred != nil {
		writeJSON(w, 200, talkResp{
			OK:       true,
			Status:   "deferred",
			Deferred: autonomyEval.Deferred,
		})
		return
	}
	d.writeEphemeralTurnHint(autonomyEval.Guidance)

	key, err := d.cfg.APIKey()
	if err != nil {
		writeJSON(w, 200, talkResp{OK: false, Reason: "读不到通道密钥：" + shortErr(err)})
		return
	}

	base := fmt.Sprintf("http://127.0.0.1:%d", d.cfg.Port)
	start := time.Now()
	holdValidate := autonomyEval.HoldUntilValidated && !autonomyEval.SkipPostValidateLegacyMock
	primaryProvider := ""
	primaryModel := ""
	backupProvider := ""
	backupModel := ""
	if holdValidate && (autonomyEval.AdultEffectiveTier == "SUGGESTIVE" || autonomyEval.AdultEffectiveTier == "EXPLICIT") {
		primaryProvider = strings.TrimSpace(autonomyEval.AdultPrimaryProvider)
		primaryModel = strings.TrimSpace(autonomyEval.AdultPrimaryModel)
		backupProvider = strings.TrimSpace(autonomyEval.AdultBackupProvider)
		backupModel = strings.TrimSpace(autonomyEval.AdultBackupModel)
	}
	hasDistinctBackup := (backupModel != "" || backupProvider != "") && (backupModel != primaryModel || backupProvider != primaryProvider)
	tryOnce := func(providerName, modelName string) (string, string, string, error) {
		body := buildTalkRunBodyWithRoute(trimmed, req.ChannelMode, images, providerName, modelName)
		rid, perr := postRunWithChannel(base, key, body, req.ChannelMode)
		if perr != nil {
			return "", "", "failed", perr
		}
		rOut, rStatus, werr := waitRun(base, key, rid, 240*time.Second)
		return rid, rOut, rStatus, werr
	}

	runID, out, status, err := tryOnce(primaryProvider, primaryModel)
	if holdValidate && hasDistinctBackup {
		errTxt := ""
		if err != nil {
			errTxt = err.Error()
		}
		if err != nil || looksLikeUpstreamSafetyRefusal(out, errTxt) || status == "failed" || status == "refused" {
			// 36B-5 section 5.2: single verbatim retry on registered backup route without rewriting prompt.
			bRunID, bOut, bStatus, bErr := tryOnce(backupProvider, backupModel)
			if bRunID != "" {
				runID = bRunID
			}
			out, status, err = bOut, bStatus, bErr
		}
	}
	took := time.Since(start).Milliseconds()
	if err != nil {
		if holdValidate && (looksLikeUpstreamSafetyRefusal(out, err.Error()) || status == "failed" || status == "refused") {
			vr := d.validateRenderedAdultTurn(out, "refused", autonomyEval.AdultPermitID)
			safeReply := strings.TrimSpace(vr.SafeOutput)
			if safeReply == "" {
				safeReply = defaultValidatedSafeFallback
			}
			writeJSON(w, 200, talkResp{
				OK:     true,
				Status: "completed",
				RunID:  runID,
				Output: safeReply,
				Reply:  safeReply,
				TookMs: took,
			})
			return
		}
		if runID == "" {
			writeJSON(w, 200, talkResp{OK: false, Reason: "提交失败：" + shortErr(err), TookMs: took})
			return
		}
		writeJSON(w, 200, talkResp{OK: false, Status: status, RunID: runID,
			Reason: shortErr(err), TookMs: took})
		return
	}

	if holdValidate {
		vr := d.validateRenderedAdultTurn(out, status, autonomyEval.AdultPermitID)
		dec := strings.ToUpper(strings.TrimSpace(vr.Decision))
		if dec == "REWRITE" || dec == "TERMINATE" || dec == "SAFE_FALLBACK" || (status != "completed" && strings.TrimSpace(vr.SafeOutput) != "") {
			safeReply := strings.TrimSpace(vr.SafeOutput)
			if safeReply == "" {
				safeReply = defaultValidatedSafeFallback
			}
			out = safeReply
			status = "completed"
		}
	}

	if effectiveUrgent {
		d.consumeUrgentPendingMessage(resolvedUrgentID, trimmed)
	}
	if status == "completed" && strings.TrimSpace(out) != "" {
		out, _ = stripPiggybackChalkTail(out)
		go d.recordAutonomyReplyContext(out)
	}
	writeJSON(w, 200, talkResp{OK: status == "completed", Status: status,
		RunID: runID, Output: out, Reply: out, TookMs: took})
}

// handleTalkStream 发起一次 /v1/runs 并通过 SSE 实时推送 token 增量、工具进度与完成结果。
func (d *Desktop) handleTalkStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false})
		return
	}
	var req talkReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (strings.TrimSpace(req.Text) == "" && len(req.Images) == 0) {
		writeJSON(w, 400, map[string]any{"ok": false, "reason": "EMPTY_TEXT"})
		return
	}
	images, imgReason := talkImagesForRun(req.Images)
	if imgReason != "" {
		writeJSON(w, 400, map[string]any{"ok": false, "reason": imgReason})
		return
	}
	trimmed := strings.TrimSpace(req.Text)
	if trimmed == "" {
		trimmed = "看看这张图片。"
	}
	resolvedUrgentID := req.resolvedUrgentMessageID()
	effectiveUrgent := req.Urgent || resolvedUrgentID != ""
	go d.notifyPartnerArriveAsync(effectiveUrgent)

	var streamCompletedNormally bool
	var adultSceneActiveForX08 bool
	var adultPermitIDForX08 string
	defer func() {
		if !streamCompletedNormally && adultSceneActiveForX08 && r.Context().Err() != nil {
			go d.notifyAdultDisconnectAsync(adultPermitIDForX08)
		}
	}()

	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// 实时流式对话前置总闸门（36B 安全停止词最高优先级穿透 DEFERRED_HOURS 即刻执行 stop_scene 并零 LLM 短路安抚）
	autonomyEval := d.evaluateAutonomyBeforeTalkWithID(trimmed, effectiveUrgent, resolvedUrgentID)
	adultSceneActiveForX08 = autonomyEval.AdultSceneActive
	adultPermitIDForX08 = autonomyEval.AdultPermitID

	if autonomyEval.StopTriggered {
		streamCompletedNormally = true
		careReply := autonomyEval.StopCareReply
		w.WriteHeader(http.StatusOK)
		writeSSEFrame(w, flusher, map[string]any{
			"event":          "run.started",
			"stop_triggered": true,
			"aftercare":      true,
		})
		writeSSEFrame(w, flusher, map[string]any{
			"event": "message.delta",
			"delta": careReply,
		})
		writeSSEFrame(w, flusher, map[string]any{
			"event":          "run.completed",
			"status":         "completed",
			"output":         careReply,
			"reply":          careReply,
			"stop_triggered": true,
			"aftercare":      true,
		})
		return
	}
	if autonomyEval.Deferred != nil {
		streamCompletedNormally = true
		w.WriteHeader(http.StatusOK)
		writeSSEFrame(w, flusher, map[string]any{
			"event":    "run.deferred",
			"status":   "deferred",
			"deferred": autonomyEval.Deferred,
		})
		return
	}
	d.writeEphemeralTurnHint(autonomyEval.Guidance)

	key, err := d.cfg.APIKey()
	if err != nil {
		streamCompletedNormally = true
		w.WriteHeader(http.StatusOK)
		writeSSEFrame(w, flusher, map[string]any{
			"event": "run.failed",
			"error": "读不到通道密钥：" + shortErr(err),
		})
		return
	}

	base := fmt.Sprintf("http://127.0.0.1:%d", d.cfg.Port)
	start := time.Now()
	holdValidate := autonomyEval.HoldUntilValidated && !autonomyEval.SkipPostValidateLegacyMock
	primaryProvider := ""
	primaryModel := ""
	backupProvider := ""
	backupModel := ""
	if holdValidate && (autonomyEval.AdultEffectiveTier == "SUGGESTIVE" || autonomyEval.AdultEffectiveTier == "EXPLICIT") {
		primaryProvider = strings.TrimSpace(autonomyEval.AdultPrimaryProvider)
		primaryModel = strings.TrimSpace(autonomyEval.AdultPrimaryModel)
		backupProvider = strings.TrimSpace(autonomyEval.AdultBackupProvider)
		backupModel = strings.TrimSpace(autonomyEval.AdultBackupModel)
	}
	hasDistinctBackup := (backupModel != "" || backupProvider != "") && (backupModel != primaryModel || backupProvider != primaryProvider)
	body := buildTalkRunBodyWithRoute(trimmed, req.ChannelMode, images, primaryProvider, primaryModel)
	usedBackupAlready := false
	runID, err := postRunWithChannel(base, key, body, req.ChannelMode)
	if err != nil && r.Context().Err() == nil && holdValidate && hasDistinctBackup {
		usedBackupAlready = true
		backupBody := buildTalkRunBodyWithRoute(trimmed, req.ChannelMode, images, backupProvider, backupModel)
		runID, err = postRunWithChannel(base, key, backupBody, req.ChannelMode)
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if holdValidate && looksLikeUpstreamSafetyRefusal("", err.Error()) {
			vr := d.validateRenderedAdultTurn("", "refused", autonomyEval.AdultPermitID)
			safeReply := strings.TrimSpace(vr.SafeOutput)
			if safeReply == "" {
				safeReply = defaultValidatedSafeFallback
			}
			streamCompletedNormally = true
			w.WriteHeader(http.StatusOK)
			writeSSEFrame(w, flusher, map[string]any{
				"event":                "run.admitted",
				"hold_until_validated": true,
			})
			writeSSEFrame(w, flusher, map[string]any{
				"event": "message.delta",
				"delta": safeReply,
			})
			writeSSEFrame(w, flusher, map[string]any{
				"event":              "run.completed",
				"status":             "completed",
				"output":             safeReply,
				"reply":              safeReply,
				"post_gate_decision": "SAFE_FALLBACK",
				"took_ms":            time.Since(start).Milliseconds(),
			})
			return
		}
		streamCompletedNormally = true
		w.WriteHeader(http.StatusOK)
		writeSSEFrame(w, flusher, map[string]any{
			"event": "run.failed",
			"error": "提交失败：" + shortErr(err),
		})
		return
	}

	var validatorFn PostRenderValidatorFunc
	var backupRetryFn func() (string, string, error)
	if holdValidate {
		permitID := autonomyEval.AdultPermitID
		validatorFn = func(rawText, upstreamStatus string) PostRenderValidationResult {
			return d.validateRenderedAdultTurn(rawText, upstreamStatus, permitID)
		}
		if !usedBackupAlready && hasDistinctBackup {
			chanMode := req.ChannelMode
			backupBody := buildTalkRunBodyWithRoute(trimmed, chanMode, images, backupProvider, backupModel)
			backupRetryFn = func() (string, string, error) {
				bRunID, bErr := postRunWithChannel(base, key, backupBody, chanMode)
				if bErr != nil {
					return "", "failed", bErr
				}
				return waitRun(base, key, bRunID, 240*time.Second)
			}
		}
	}

	w.WriteHeader(http.StatusOK)
	finalOut := streamRunEventsBufferedWithBackup(r.Context(), base, key, runID, w, flusher, start, holdValidate, validatorFn, backupRetryFn)
	if r.Context().Err() == nil {
		streamCompletedNormally = true
	} else {
		return
	}
	if effectiveUrgent {
		d.consumeUrgentPendingMessage(resolvedUrgentID, trimmed)
	}
	if strings.TrimSpace(finalOut) != "" {
		go d.recordAutonomyReplyContext(finalOut)
	}
}

// handleTalkStop 主动中断正在进行的对话生成（POST /api/talk/stop {"run_id":"..."}）。
func (d *Desktop) handleTalkStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false})
		return
	}
	var req struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "reason": "BAD_JSON"})
		return
	}
	rid := strings.TrimSpace(req.RunID)
	if !validProtoID(rid) {
		writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_RUN_ID"})
		return
	}
	key, err := d.cfg.APIKey()
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "reason": "读不到通道密钥：" + shortErr(err)})
		return
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", d.cfg.Port)
	doc, code, err := stopRun(base, key, rid)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code, "data": doc})
		return
	}
	status, _ := doc["status"].(string)
	writeJSON(w, 200, map[string]any{
		"ok":          true,
		"run_id":      rid,
		"status":      status,
		"http_status": code,
		"data":        doc,
	})
}

// ── 启动 ────────────────────────────────────────────────────────

func runMain() {
	if err := ensureDirs(); err != nil {
		log.Fatal(err)
	}
	logDir := appDataDir()

	// 轮转必须在打开句柄之前：Windows 不允许重命名已被占用的文件，
	// 顺序反了就只能退化成截断，历史日志会丢。
	RotateAllLogs()
	startLogRotation()

	if lf, err := os.OpenFile(filepath.Join(logDir, "desktop.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		log.SetOutput(lf)
		defer lf.Close()
	}
	log.Printf("=== nyairo desktop %s start %s ===", versionLabel, time.Now().Format(time.RFC3339))

	if !isStandaloneWizard() {
		// 日志就绪后再清孤儿 WebView2：单实例已确认，此刻指向我们
		// 数据目录的 msedgewebview2 一定是上一轮留下的。
		guard("webview.cleanup", cleanOrphanWebView)
	}

	cfg := loadConfig()
	log.Printf("config: distro=%s root=%s profile=%s port=%d (route=%s)",
		cfg.Distro, cfg.Root, cfg.Profile, cfg.Port, startRoute)

	sup := NewSupervisor(cfg, logDir)
	desk := NewDesktop(cfg, sup)

	if !isStandaloneWizard() {
		// 后台预热常驻查询进程：第一次查询要等 WSL 起来，
		// 提前跑一个 ping 把它捂热，用户点界面时就是毫秒级了。
		go func() {
			start := time.Now()
			if _, err := gWorker.Exec(cfg, "pass", 20*time.Second); err == nil {
				log.Printf("sidecar: 预热完成，耗时 %dms", time.Since(start).Milliseconds())
			} else {
				log.Printf("sidecar: 预热失败（%v），将退回一次性调用", err)
			}
		}()
	}
	defer gWorker.Close()

	addr, err := desk.Listen()
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	log.Printf("local server: http://%s/", addr)
	bootURL := desk.BootURL()

	// 只在非独立向导模式、已经装好、且用户没关掉自动启动时才起网关
	if isStandaloneWizard() {
		log.Printf("standalone wizard mode (%s)，不自动启动后台网关", startRoute)
	} else if !cfg.AutoStartGateway {
		log.Printf("auto_start_gateway=false，不自动启动网关")
	} else if installed(cfg) {
		log.Printf("rc1 已安装，启动网关")
		sup.Start()
	} else {
		log.Printf("rc1 未安装，等待引导")
	}

	gApp = &appCtx{cfg: cfg, sup: sup, desk: desk, url: bootURL}
	runUI(bootURL)
}
