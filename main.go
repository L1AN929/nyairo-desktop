package main

// 窗口与托盘。WebView2 必须由同一条 OS 线程创建并跑消息循环，
// 所以窗口在主 goroutine，托盘和 HTTP 各在自己的 goroutine。

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/getlantern/systray"
	webview2 "github.com/jchv/go-webview2"
)

var (
	versionLabel = "0.9.2"
	startHidden  bool   // --hidden：只驻留托盘，不弹窗
	startRoute   string // setup / uninstall / install：启动时直达对应原生向导视图

	gApp         *appCtx
	gWin         webview2.WebView
	gWinMu       sync.Mutex
	winOpenCh    = make(chan string, 1)
	quitCh       = make(chan struct{})
	quitOnce     sync.Once
	shutdownOnce sync.Once
)

func isStandaloneWizard() bool {
	return startRoute == "setup" || startRoute == "uninstall"
}

type appCtx struct {
	cfg  Config
	sup  *Supervisor
	desk *Desktop
	url  string
}

func runUI(url string) {
	if isStandaloneWizard() {
		showWindowBlocking(url, nil)
		quitOnce.Do(func() { close(quitCh) })
		shutdown()
		return
	}
	if startHidden {
		// 静默模式：只在托盘待着，绝不主动弹窗
		log.Printf("hidden mode: tray only, no window")
		go guard("tray", func() { runTray(url) })
		// 等托盘请求开窗，或等退出
		select {
		case <-quitCh:
		case next := <-winOpenCh:
			windowLoop(next)
		}
		quitOnce.Do(func() { close(quitCh) })
		shutdown()
		return
	}
	go guard("tray", func() { runTray(url) })
	windowLoop(url)
	quitOnce.Do(func() { close(quitCh) })
	shutdown()
}

func windowLoop(url string) {
	cur := url
	for {
		closed := make(chan struct{})
		showWindowBlocking(cur, func() { close(closed) })

		select {
		case <-quitCh:
			return
		case next := <-winOpenCh:
			cur = next
		case <-closed:
			select {
			case <-quitCh:
				return
			case next := <-winOpenCh:
				cur = next
			}
		}
	}
}

// showWindowBlocking 创建窗口并阻塞到关闭。
func showWindowBlocking(url string, onClose func()) {
	standalone := isStandaloneWizard()
	winTitle := "nyairo"
	if standalone {
		if startRoute == "uninstall" {
			winTitle = "nyairo · 安全卸载向导"
		} else {
			winTitle = "nyairo · 安装向导"
		}
	} else if gApp != nil {
		if id := gApp.cfg.ReadIdentity(); id.Name != "" {
			winTitle = "nyairo · " + id.Name
		}
	}
	reqW := px(1180)
	reqH := px(830)
	wvDataPath := appDataDir() + `\webview`
	if standalone {
		reqW = px(540)
		reqH = px(420)
		wvDataPath = filepath.Join(os.TempDir(), fmt.Sprintf("nyairo-wizard-wv-%d", os.Getpid()))
		defer func() { _ = os.RemoveAll(wvDataPath) }()
	}
	// WebView2 内容提交前默认用 #141417 深色底，消除启动瞬间的纯白闪烁
	_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "FF141417")
	log.Printf("window: requested %dx%d (standalone=%v, scale %.2f)", reqW, reqH, standalone, dpiScale())
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:    false,
		DataPath: wvDataPath,
		WindowOptions: webview2.WindowOptions{
			Title:  winTitle,
			Width:  uint(reqW),
			Height: uint(reqH),
			Center: true,
			IconId: 1,
		},
	})
	if w == nil {
		log.Printf("WebView2 不可用，回退到默认浏览器")
		_ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url).Start()
		if onClose != nil {
			onClose()
		}
		return
	}

	gWinMu.Lock()
	gWin = w
	gWinMu.Unlock()

	// 先锁定深色外观、最小尺寸与原生无边框几何，再加载页面，避免白框跳变
	applyDarkTitleBar(w.Window())
	if standalone {
		w.SetSize(px(480), px(360), webview2.HintMin)
		makeFrameless(w.Window())
		centerWindowSize(w.Window(), reqW, reqH)
	} else {
		w.SetSize(px(minWinW), px(minWinH), webview2.HintMin)
		makeFrameless(w.Window())
		applyWindowState(w.Window())
	}
	startWindowWatch(w.Window())

	// 界面可以调这些；全部转给主管，不让界面直接动进程
	_ = w.Bind("nyairoRestart", func() string {
		go gApp.sup.Restart()
		return "accepted"
	})
	_ = w.Bind("nyairoQuit", func() string {
		go func() {
			time.Sleep(150 * time.Millisecond)
			quitOnce.Do(func() { close(quitCh) })
		}()
		return "ok"
	})
	_ = w.Bind("nyairoVersion", func() string { return versionLabel })

	w.Navigate(url)

	w.Run()

	// 关闭前记住这次的几何（独立安装/卸载向导不覆盖主窗口几何）
	if !standalone {
		if st := captureWindowState(w.Window()); st.Valid {
			saveWindowState(st)
		}
	}

	gWinMu.Lock()
	gWin = nil
	gWinMu.Unlock()

	if standalone {
		quitOnce.Do(func() { close(quitCh) })
		if onClose != nil {
			onClose()
		}
		return
	}

	// 关窗口行为：设成"退出"就真的退，否则留在托盘。
	// 正在装更新时无论如何都要退 —— 否则安装器关不掉我们。
	if gUpdating.Load() {
		log.Printf("window closed while updating -> quitting")
		quitOnce.Do(func() { close(quitCh) })
		return
	}
	if gApp != nil && !gApp.cfg.CloseToTray {
		log.Printf("window closed, close_to_tray=false -> quitting")
		quitOnce.Do(func() { close(quitCh) })
	}

	if onClose != nil {
		onClose()
	}
}

func reopenWindow(url string) {
	navigateWindow(url, "")
}

func navigateWindow(url, hash string) {
	gWinMu.Lock()
	w := gWin
	gWinMu.Unlock()
	if w != nil {
		js := "window.focus();"
		if hash != "" {
			js += "location.hash='" + hash + "';"
		}
		js += "void 0;"
		w.Dispatch(func() { w.Eval(js) })
		return
	}
	target := url
	if hash != "" {
		target = url + "#" + hash
	}
	select {
	case winOpenCh <- target:
	default:
	}
}

func destroyWindow() {
	gWinMu.Lock()
	w := gWin
	gWinMu.Unlock()
	if w != nil {
		w.Terminate()
		w.Destroy()
	}
}

func shutdown() {
	shutdownOnce.Do(func() {
		log.Printf("shutting down")
		systray.Quit()
		destroyWindow()
		if gApp != nil && gApp.sup != nil {
			gApp.sup.Stop()
		}
		gWorker.Close()
		log.Printf("bye")
	})
}

// ── 托盘 ────────────────────────────────────────────────────────

func runTray(url string) {
	systray.Run(func() { trayReady(url) }, func() {})
}

func trayReady(url string) {
	systray.SetIcon(trayIcon)
	systray.SetTooltip("nyairo")

	mOpen := systray.AddMenuItem("打开主界面", "")
	mTalk := systray.AddMenuItem("去和 TA 对话", "")
	mWorld := systray.AddMenuItem("街区与房间", "")
	mMedia := systray.AddMenuItem("相册与共读", "")
	systray.AddSeparator()
	mStatus := systray.AddMenuItem("状态：读取中…", "")
	mStatus.Disable()
	mCompanion := systray.AddMenuItem("凪浦世界：等待同步…", "")
	mCompanion.Disable()
	mWakeWorld := systray.AddMenuItem("唤醒凪浦世界", "")
	mRestart := systray.AddMenuItem("重启网关", "")
	systray.AddSeparator()
	mLogs := systray.AddMenuItem("打开日志目录", "")
	mQuit := systray.AddMenuItem("退出", "")

	var (
		trayPingMu         sync.Mutex
		lastNotifiedPingID string
		hasUnreadTrayPing  bool
	)

	go func() {
		t := time.NewTicker(4 * time.Second)
		defer t.Stop()
		poseMap := map[string]string{"standing": "站立", "seated": "坐着", "lying": "躺卧", "transitioning": "移动中"}
		for {
			select {
			case <-quitCh:
				return
			case <-t.C:
				if gApp == nil {
					continue
				}
				id := gApp.cfg.ReadIdentity()
				nm := id.Name
				if nm == "" {
					nm = "TA"
				}
				snap := gApp.sup.Snapshot()
				if len(snap.Services) == 0 {
					mStatus.SetTitle("网关：未启动")
				} else {
					s := snap.Services[0]
					switch s.Status {
					case "ready":
						mStatus.SetTitle("网关：" + nm + " 在线")
					case "starting":
						mStatus.SetTitle("网关：启动中…")
					case "degraded", "failed":
						mStatus.SetTitle("网关：异常（" + s.LastError + "）")
					default:
						mStatus.SetTitle("网关：已停止")
					}
				}
				trayPingMu.Lock()
				unreadActive := hasUnreadTrayPing
				trayPingMu.Unlock()
				if gApp.desk != nil && portOpen(gApp.cfg.DayPort) {
					if doc, _, err := gApp.desk.phoneGetJSON("/api/phone/world", 1800*time.Millisecond); err == nil {
						data, _ := doc["data"].(map[string]any)
						loc, _ := data["location"].(map[string]any)
						body, _ := data["body"].(map[string]any)
						placeName, _ := loc["place_name"].(string)
						areaName, _ := loc["area_name"].(string)
						poseRaw, _ := body["pose"].(string)
						where := placeName
						if areaName != "" && areaName != placeName {
							where = placeName + "·" + areaName
						}
						if where == "" {
							where = "凪浦町"
						}
						pz := poseMap[poseRaw]
						if pz == "" {
							pz = poseRaw
						}
						line := "位置：" + where
						if pz != "" {
							line += " · " + pz
						}
						mCompanion.SetTitle(line)
						if unreadActive {
							systray.SetTooltip("nyairo · " + nm + "（有新来信）")
						} else {
							systray.SetTooltip("nyairo · " + nm + "（" + where + "）")
						}
					}
				} else {
					mCompanion.SetTitle("凪浦世界：未开启")
					if unreadActive {
						systray.SetTooltip("nyairo · " + nm + "（有新来信）")
					} else {
						systray.SetTooltip("nyairo · " + nm)
					}
				}
			}
		}
	}()

	// 25s 后台轮询未读主动来信（免打扰时段外，且同一条 ping 仅提醒一次）
	go func() {
		pt := time.NewTicker(25 * time.Second)
		defer pt.Stop()
		for {
			select {
			case <-quitCh:
				return
			case <-pt.C:
				if gApp == nil || gApp.desk == nil {
					continue
				}
				st := gApp.desk.evaluateProactiveStatus()
				inQuiet, _ := st["in_quiet_hours"].(bool)
				suppressed, _ := st["suppressed"].(bool)
				ping, _ := st["pending_ping"].(map[string]any)
				id := gApp.cfg.ReadIdentity()
				nm := strings.TrimSpace(id.Name)
				if nm == "" {
					nm = "TA"
				}
				if inQuiet || suppressed || ping == nil {
					trayPingMu.Lock()
					wasUnread := hasUnreadTrayPing
					hasUnreadTrayPing = false
					trayPingMu.Unlock()
					if wasUnread {
						mTalk.SetTitle("去和 TA 对话")
					}
					continue
				}
				pingID, _ := ping["id"].(string)
				pingID = strings.TrimSpace(pingID)
				if pingID == "" {
					continue
				}
				title, _ := ping["title"].(string)
				// GAP-03 R-PV-4：锁屏通知只放隐私中性的提示，绝不把可能敏感的正文带到系统通知里。
				outboxItemID, _ := ping["item_id"].(string)
				outboxItemID = strings.TrimSpace(outboxItemID)
				if outboxItemID == "" {
					outboxItemID, _ = ping["outbox_item_id"].(string)
					outboxItemID = strings.TrimSpace(outboxItemID)
				}
				outboxItemKind, _ := ping["item_kind"].(string)
				outboxItemKind = strings.TrimSpace(outboxItemKind)
				pingSource, _ := ping["source"].(string)
				isUnifiedOutbox := strings.EqualFold(strings.TrimSpace(pingSource), "unified_outbox") || outboxItemID != ""
				if outboxItemKind == "" {
					outboxItemKind = "proactive_outreach"
				}

				trayPingMu.Lock()
				hasUnreadTrayPing = true
				alreadyNotified := (pingID == lastNotifiedPingID)
				if !alreadyNotified {
					lastNotifiedPingID = pingID
				}
				trayPingMu.Unlock()

				if !alreadyNotified {
					systray.SetTooltip("nyairo · " + nm + "（有新来信）")
					mTalk.SetTitle("去和 TA 对话（有新消息）")
					gWinMu.Lock()
					winHidden := (gWin == nil)
					gWinMu.Unlock()
					if winHidden {
						triggerWindowsToastAsync(title, "收到一条新的日常留言，打开桌面查看")
						if isUnifiedOutbox && outboxItemID != "" && gApp != nil && gApp.desk != nil && portOpen(gApp.desk.cfg.DayPort) {
							desk := gApp.desk
							ackItemID := outboxItemID
							ackItemKind := outboxItemKind
							go func() {
								_, _, _ = desk.phonePostPartnerCSRFJSON("/api/phone/outbound/ack", map[string]any{
									"action":               "ack_delivered",
									"item_id":              ackItemID,
									"item_kind":            ackItemKind,
									"operation_key":        buildUnifiedOutboxOpKey("ack_delivered", ackItemID),
									"transport_receipt_id": "win_toast_" + ackItemID,
								}, 1500*time.Millisecond)
							}()
						}
					}
				}
			}
		}
	}()

	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				navigateWindow(url, "her")
			case <-mTalk.ClickedCh:
				trayPingMu.Lock()
				hasUnreadTrayPing = false
				trayPingMu.Unlock()
				mTalk.SetTitle("去和 TA 对话")
				navigateWindow(url, "talk")
			case <-mWorld.ClickedCh:
				navigateWindow(url, "world:map")
			case <-mMedia.ClickedCh:
				navigateWindow(url, "world:media")
			case <-mWakeWorld.ClickedCh:
				if gApp != nil {
					go ensureV05Runtime(gApp.cfg, nil)
				}
			case <-mRestart.ClickedCh:
				if gApp != nil && gApp.sup != nil {
					go gApp.sup.Restart()
				}
			case <-mLogs.ClickedCh:
				_ = exec.Command("explorer.exe", appDataDir()).Start()
			case <-mQuit.ClickedCh:
				systray.Quit()
				quitOnce.Do(func() { close(quitCh) })
				shutdown()
				return
			}
		}
	}()
}

// parseNativeArgs 解析仅本次实验使用的原生后端入口：
//
//	--native                              显式选择原生模式（路径仍来自 config/env）
//	--native-backend <abs> / --native-root <abs>   后端根（Windows 绝对路径）
//	--native-profile <abs>                临时档案（Windows 绝对路径）
//
// 这些值只在本次进程内生效，不会写回用户 config.json。
func parseNativeArgs(args []string) {
	take := func(i *int) (string, bool) {
		if *i+1 >= len(args) {
			return "", false
		}
		*i++
		return args[*i], true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--native":
			gNativeCLIFlag = true
		case a == "--native-backend" || a == "--native-root":
			if v, ok := take(&i); ok {
				gNativeCLIRoot = v
			}
		case strings.HasPrefix(a, "--native-backend="):
			gNativeCLIRoot = strings.TrimPrefix(a, "--native-backend=")
		case strings.HasPrefix(a, "--native-root="):
			gNativeCLIRoot = strings.TrimPrefix(a, "--native-root=")
		case a == "--native-profile":
			if v, ok := take(&i); ok {
				gNativeCLIProfile = v
			}
		case strings.HasPrefix(a, "--native-profile="):
			gNativeCLIProfile = strings.TrimPrefix(a, "--native-profile=")
		case a == "--native-migrate":
			gNativeMigrateMode = true
		case a == "--native-migrate-apply":
			gNativeMigrateMode = true
			gNativeMigrateApply = true
		case a == "--migrate-source-profile":
			if v, ok := take(&i); ok {
				gNativeMigrateSourceProfile = v
			}
		case strings.HasPrefix(a, "--migrate-source-profile="):
			gNativeMigrateSourceProfile = strings.TrimPrefix(a, "--migrate-source-profile=")
		case a == "--migrate-source-day":
			if v, ok := take(&i); ok {
				gNativeMigrateSourceDayRoot = v
			}
		case strings.HasPrefix(a, "--migrate-source-day="):
			gNativeMigrateSourceDayRoot = strings.TrimPrefix(a, "--migrate-source-day=")
		case a == "--migrate-target-profile":
			if v, ok := take(&i); ok {
				gNativeMigrateTargetProfile = v
			}
		case strings.HasPrefix(a, "--migrate-target-profile="):
			gNativeMigrateTargetProfile = strings.TrimPrefix(a, "--migrate-target-profile=")
		case a == "--migrate-target-day":
			if v, ok := take(&i); ok {
				gNativeMigrateTargetDayRoot = v
			}
		case strings.HasPrefix(a, "--migrate-target-day="):
			gNativeMigrateTargetDayRoot = strings.TrimPrefix(a, "--migrate-target-day=")
		}
	}
}

func main() {
	// 必须在创建任何窗口之前声明 DPI 感知，否则 125%/150% 屏幕上
	// 整个界面会被位图拉伸，文字发虚。
	enableDPIAwareness()

	parseNativeArgs(os.Args[1:])

	// 离线迁移是纯命令行入口：不创建窗口、不碰单实例、不启动网关。
	if gNativeMigrateMode {
		os.Exit(runNativeMigrateCLI())
	}

	// 若当前文件名本身是安装包（如 nyairo-0.7.0-setup.exe），默认进入原生无边框安装向导
	if exe, err := os.Executable(); err == nil {
		base := strings.ToLower(filepath.Base(exe))
		if strings.Contains(base, "setup") || strings.Contains(base, "install") {
			startRoute = "setup"
		}
	}

	// 命令行模式解析：
	//   --uninstall                ：静默后台卸载收尾
	//   /SILENT | /VERYSILENT      ：静默安装/覆盖升级（供自动升级脚本调用）
	//   --setup                    ：原生无边框 Kazumi 风格安装向导窗口
	//   --uninstall-ui             ：原生无边框 Kazumi 风格安全卸载向导窗口
	//   --install-ui               ：直达 WSL 环境六步部署向导
	for _, a := range os.Args[1:] {
		al := strings.ToLower(strings.TrimSpace(a))
		switch al {
		case "--uninstall":
			handleUninstall()
			return
		case "/silent", "/verysilent", "--silent-install", "--silent-setup":
			handleSilentSetup()
			return
		case "--setup":
			startRoute = "setup"
		case "--uninstall-ui":
			startRoute = "uninstall"
		case "--install-ui":
			startRoute = "install"
		}
	}

	// 单实例：
	//   · 独立安装向导（startRoute == "setup"）允许随时打开预览，在点击「立即安装」时再自动停靠旧实例
	//   · 其它模式下已有实例在跑就退出（若是 --uninstall-ui / --install-ui 则先停掉后台旧实例）
	if startRoute != "setup" {
		if !acquireSingleton() {
			if startRoute != "" {
				_ = exec.Command("taskkill", "/F", "/IM", "nyairo.exe", "/FI", "PID ne "+itoa(os.Getpid())).Run()
				for i := 0; i < 12; i++ {
					time.Sleep(150 * time.Millisecond)
					if acquireSingleton() {
						break
					}
				}
			}
			if singletonHandle == 0 {
				log.Printf("已有 nyairo 实例在运行，本进程退出")
				os.Exit(0)
			}
		}
		defer releaseSingleton()
	}

	// --hidden / --tray：启动时不显示窗口，只留托盘
	for _, a := range os.Args[1:] {
		if a == "--hidden" || a == "--tray" || a == "-h" {
			if startRoute == "" {
				startHidden = true
			}
			break
		}
	}

	runMain()
}
