package main

// 窗口几何记忆：下次打开回到上次的位置和大小。
//
// 真软件都会记住这个。实现要点：
//   · go-webview2 的 WindowOptions 只给 Width/Height，不给坐标
//     → 创建后用 SetWindowPos 摆到上次的位置
//   · 关闭前用 GetWindowRect 读回来存盘
//   · 最大化状态单独记（IsZoomed），还原时要恢复原尺寸而不是最大化尺寸
//   · 存盘位置在 %LOCALAPPDATA%\nyairo\window.json
//
// 全部是"能记住更好，记不住也能用"的软功能：任何一步失败都不影响启动。

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var _ = windows.Handle(0)

type WindowState struct {
	X, Y, W, H int
	Maximized  bool
	Valid      bool
}

var (
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procSetWindowPosW     = user32.NewProc("SetWindowPos")
	procIsZoomed          = user32.NewProc("IsZoomed")
	procIsIconic          = user32.NewProc("IsIconic")
	procGetSystemMetric   = user32.NewProc("GetSystemMetrics")
	procMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
)

type rectT struct{ L, T, R, B int32 }

type monitorInfoW struct {
	CbSize    uint32
	RcMonitor rectT
	RcWork    rectT
	DwFlags   uint32 // 0x1 == MONITORINFOF_PRIMARY
}

const (
	monitorDefaultToNearest = 2
	monitorInfoPrimaryFlag  = 0x1
)

// 最小尺寸：允许缩窄至 320px 窄窗探头模式，同时记忆正常双栏桌面尺寸 (>= 680px)
const (
	minWinW           = 320
	normalDesktopMinW = 680
	minWinH           = 620
)

var (
	narrowPreMu    sync.Mutex
	narrowPreState WindowState
)

func recordNormalDesktopState(st WindowState) {
	if !st.Valid || st.Maximized || st.W < px(normalDesktopMinW) || st.H < px(minWinH) {
		return
	}
	if st.X < -10000 || st.Y < -10000 {
		return
	}
	narrowPreMu.Lock()
	narrowPreState = st
	narrowPreMu.Unlock()
}

func getPreNarrowState() WindowState {
	narrowPreMu.Lock()
	defer narrowPreMu.Unlock()
	return narrowPreState
}

// SetPreNarrowStateForTest 供单测确定性设置进入窄窗前的正常桌面几何。
func SetPreNarrowStateForTest(st WindowState) {
	narrowPreMu.Lock()
	narrowPreState = st
	narrowPreMu.Unlock()
}

// queryOwnWindowMonitorRect 只查询本窗口自身 HWND 的矩形与所在显示器工作区（零轮询、零扫描其他进程）。
func queryOwnWindowMonitorRect(hwnd uintptr) (winRc rectT, workRc rectT, hMon uintptr, isPrimary bool, ok bool) {
	if hwnd == 0 {
		return rectT{}, rectT{}, 0, true, false
	}
	r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&winRc)))
	if r == 0 {
		return rectT{}, rectT{}, 0, true, false
	}
	hMon, _, _ = procMonitorFromWindow.Call(hwnd, uintptr(monitorDefaultToNearest))
	if hMon != 0 {
		var mi monitorInfoW
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if mr, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); mr != 0 {
			workRc = mi.RcWork
			isPrimary = (mi.DwFlags & monitorInfoPrimaryFlag) != 0
			return winRc, workRc, hMon, isPrimary, true
		}
	}
	sw := screenSize()
	workRc = rectT{L: 0, T: 0, R: int32(sw.x), B: int32(sw.y)}
	return winRc, workRc, hMon, true, true
}

func windowStatePath() string {
	return filepath.Join(appDataDir(), "window.json")
}

func loadWindowState() WindowState {
	var st WindowState
	b, err := os.ReadFile(windowStatePath())
	if err != nil {
		return st
	}
	if json.Unmarshal(b, &st) != nil {
		return WindowState{}
	}
	// 校验：必须在某块屏幕可见范围内且达到正常桌面宽度，绝不以窄窗模式启动
	if st.W < px(normalDesktopMinW) || st.H < px(minWinH) {
		return WindowState{}
	}
	sw := screenSize()
	if st.X < -st.W+80 || st.Y < -40 || sw.x > 0 && st.X > sw.x-80 {
		return WindowState{}
	}
	// 哨兵坐标兜底：任何小于 -10000 的坐标都当无效
	if st.X < -10000 || st.Y < -10000 {
		return WindowState{}
	}
	st.Valid = true
	return st
}

func saveWindowState(st WindowState) {
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(appDataDir(), 0o700)
	tmp := windowStatePath() + ".tmp"
	if os.WriteFile(tmp, out, 0o600) == nil {
		_ = os.Rename(tmp, windowStatePath())
	}
}

type sizeT struct{ x, y int }

func screenSize() sizeT {
	const smCXScreen, smCYScreen = 0, 1
	cx, _, _ := procGetSystemMetric.Call(smCXScreen)
	cy, _, _ := procGetSystemMetric.Call(smCYScreen)
	return sizeT{int(cx), int(cy)}
}

// applyWindowState 把窗口摆到上次的位置；没有记录就居中。
func applyWindowState(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	h := uintptr(hwnd)

	st := loadWindowState()
	if !st.Valid {
		// 居中
		sw := screenSize()
		if sw.x > 0 && sw.y > 0 {
			w := px(1180)
			hh := px(830)
			x := (sw.x - w) / 2
			y := (sw.y - hh) / 2
			if y < 0 {
				y = 0
			}
			const swpNoZ = 0x0004
			procSetWindowPosW.Call(h, 0, uintptr(int32(x)), uintptr(int32(y)),
				uintptr(int32(w)), uintptr(int32(hh)), swpNoZ)
			showNormally(h, false)
			recordNormalDesktopState(WindowState{X: x, Y: y, W: w, H: hh, Maximized: false, Valid: true})
			ObserveWindowRoofMoveResize(h)
			log.Printf("window: centered at %d,%d", x, y)
		}
		return
	}

	const swpNoZ = 0x0004
	procSetWindowPosW.Call(h, 0,
		uintptr(int32(st.X)), uintptr(int32(st.Y)),
		uintptr(int32(st.W)), uintptr(int32(st.H)), swpNoZ)

	showNormally(h, st.Maximized)
	recordNormalDesktopState(WindowState{X: st.X, Y: st.Y, W: st.W, H: st.H, Maximized: false, Valid: true})
	ObserveWindowRoofMoveResize(h)
	log.Printf("window: restored %dx%d at %d,%d max=%v", st.W, st.H, st.X, st.Y, st.Maximized)
}

func centerWindowSize(hwnd unsafe.Pointer, w, h int) {
	if hwnd == nil {
		return
	}
	hh := uintptr(hwnd)
	sw := screenSize()
	if sw.x > 0 && sw.y > 0 {
		x := (sw.x - w) / 2
		y := (sw.y - h) / 2
		if y < 0 {
			y = 0
		}
		const swpNoZ = 0x0004
		procSetWindowPosW.Call(hh, 0, uintptr(int32(x)), uintptr(int32(y)),
			uintptr(int32(w)), uintptr(int32(h)), swpNoZ)
		showNormally(hh, false)
	}
}

// showNormally 明确把窗口置为正常（或最大化）显示。
//
// 为什么必须显式做：如果进程是从一个隐藏/最小化的父进程启动的，
// Windows 会把 STARTUPINFO 的 wShowWindow 传给第一个顶层窗口，
// 结果窗口一创建就是最小化的。用户双击不会遇到，但被脚本、
// 计划任务、开机自启拉起时可能遇到 —— 那不是我们想要的状态。
func showNormally(h uintptr, maximized bool) {
	procShow := user32.NewProc("ShowWindow")
	const (
		swShowNormal   = 1
		swShowMaximize = 3
	)
	if maximized {
		procShow.Call(h, swShowMaximize)
	} else {
		procShow.Call(h, swShowNormal)
	}
}

// CaptureWindowStateFromRect 依据窗口矩形与最大化标记安全收敛保存几何：
//   1. 优先保留小伴窗退出前的 preMiniState；
//   2. 若当前处于 < 680px 窄窗探头态，绝不覆盖 window.json，改回退至 narrowPreState / 上次正常存档 / 1180x830 默认尺寸。
func CaptureWindowStateFromRect(rc rectT, maximized bool) WindowState {
	if active, saved := getMiniModePreState(); active && saved.Valid {
		return saved
	}
	st := WindowState{
		X:         int(rc.L),
		Y:         int(rc.T),
		W:         int(rc.R - rc.L),
		H:         int(rc.B - rc.T),
		Maximized: maximized,
	}
	// 哨兵坐标兜底：任何小于 -10000 的坐标都当无效
	if st.X < -10000 || st.Y < -10000 {
		return WindowState{}
	}

	// 最大化时 GetWindowRect 给的是全屏尺寸；保留上次正常尺寸
	if st.Maximized {
		prev := loadWindowState()
		if prev.Valid {
			st.W, st.H = prev.W, prev.H
		} else if saved := getPreNarrowState(); saved.Valid && saved.W >= px(normalDesktopMinW) {
			st.W, st.H = saved.W, saved.H
		}
	}

	// 窄窗探头态 (< 680px) 关闭时不破坏持久化的正常桌面尺寸
	if !st.Maximized && st.W < px(normalDesktopMinW) {
		if saved := getPreNarrowState(); saved.Valid && saved.W >= px(normalDesktopMinW) {
			return saved
		}
		if prev := loadWindowState(); prev.Valid && prev.W >= px(normalDesktopMinW) {
			return prev
		}
		h := st.H
		if h < px(830) {
			h = px(830)
		}
		return WindowState{
			X:         st.X,
			Y:         st.Y,
			W:         px(1180),
			H:         h,
			Maximized: false,
			Valid:     true,
		}
	}

	if st.W < px(normalDesktopMinW) {
		st.W = px(normalDesktopMinW)
	}
	if st.H < px(minWinH) {
		st.H = px(minWinH)
	}
	st.Valid = true
	return st
}

// captureWindowState 关闭前读取当前几何。
//
// 关键：窗口最小化时 GetWindowRect 会返回 (-32000, -32000) 这种哨兵坐标，
// 直接存下来会让下次启动把窗口放到屏幕外（或直接以最小化状态出现）。
// 所以最小化时保留上一次的有效记录，不覆盖。
func captureWindowState(hwnd unsafe.Pointer) WindowState {
	if active, saved := getMiniModePreState(); active && saved.Valid {
		return saved
	}
	if hwnd == nil {
		return WindowState{}
	}
	h := uintptr(hwnd)

	iconic, _, _ := procIsIconic.Call(h)
	if iconic != 0 {
		prev := loadWindowState()
		if prev.Valid {
			return prev
		}
		if saved := getPreNarrowState(); saved.Valid && saved.W >= px(normalDesktopMinW) {
			return saved
		}
		return WindowState{} // 没有可用的旧值，就不记
	}

	zoomed, _, _ := procIsZoomed.Call(h)

	var rc rectT
	r, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rc)))
	if r == 0 {
		return WindowState{}
	}
	return CaptureWindowStateFromRect(rc, zoomed != 0)
}
