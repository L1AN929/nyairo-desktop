package main

// Win11 原生无边框一体式标题栏（Custom DWM Frame）。
//
// 采用与 Wails (Magpie)、WinUI / Wpf.Ui (A绘世启动器)、VS Code 相同的标准做法：
// 保留 WS_OVERLAPPEDWINDOW（含 WS_CAPTION / WS_THICKFRAME / WS_MINIMIZEBOX / WS_MAXIMIZEBOX / WS_SYSMENU），
// 通过子类化 WM_NCCALCSIZE 精确消去顶部原生标题栏与 6px 白边，同时完整保留：
//   · Win11 原生 DWM 圆角、阴影与 1px 边框着色
//   · 最小化 / 最大化 / 还原的流畅系统级 DWM 动画
//   · 左 / 右 / 底 / 四角原生缩放热区
//   · 最大化时精确贴合工作区（消除全屏溢出 8px 裁切问题）

import (
	"log"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	tbUser32 = windows.NewLazySystemDLL("user32.dll")
	tbDwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	procSetWindowLongPtr       = tbUser32.NewProc("SetWindowLongPtrW")
	procGetWindowLongPtr       = tbUser32.NewProc("GetWindowLongPtrW")
	procCallWindowProcW        = tbUser32.NewProc("CallWindowProcW")
	procSetWindowPos           = tbUser32.NewProc("SetWindowPos")
	procPostMessageW           = tbUser32.NewProc("PostMessageW")
	procIsZoomedTB             = tbUser32.NewProc("IsZoomed")
	procShowWindowTB           = tbUser32.NewProc("ShowWindow")
	procGetCursorPos           = tbUser32.NewProc("GetCursorPos")
	procGetAsyncKeyState       = tbUser32.NewProc("GetAsyncKeyState")
	procGetDpiForWindow        = tbUser32.NewProc("GetDpiForWindow")
	procGetSystemMetricsForDpi = tbUser32.NewProc("GetSystemMetricsForDpi")
	procDwmSetAttrTB           = tbDwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrame         = tbDwmapi.NewProc("DwmExtendFrameIntoClientArea")
)

const (
	gwlpWndProc = ^uintptr(3)  // -4 (GWLP_WNDPROC)
	gwlStyleTB  = ^uintptr(15) // -16 (GWL_STYLE)

	wsOverlappedWindow = 0x00CF0000

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	wmCloseTB      = 0x0010
	wmDestroyTB    = 0x0002
	wmNCCalcSize   = 0x0083
	wmExitSizeMove = 0x0232

	smCySizeFrame    = 33
	smCyPaddedBorder = 92

	swMinimize = 6
	swMaximize = 3
	swRestore  = 9

	dwmwaCornerPref = 33
	dwmcpRound      = 2

	vkLButton = 0x01
)

type pointTB struct{ X, Y int32 }
type dwmMargins struct{ Left, Right, Top, Bottom int32 }

var (
	wndProcOnce   sync.Once
	wndProcPtr    uintptr
	origProcsMu   sync.RWMutex
	origWndProcs  = map[uintptr]uintptr{}
)

func topResizeInset(hwnd uintptr) int32 {
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		dpi = 96
	}
	frameY, _, _ := procGetSystemMetricsForDpi.Call(smCySizeFrame, dpi)
	padY, _, _ := procGetSystemMetricsForDpi.Call(smCyPaddedBorder, dpi)
	if frameY == 0 {
		s := dpiScale()
		return int32(float64(8)*s + 0.5)
	}
	return int32(frameY + padY)
}

func framelessWndProc(hwnd, msg, wp uintptr, lp unsafe.Pointer) uintptr {
	origProcsMu.RLock()
	orig := origWndProcs[hwnd]
	origProcsMu.RUnlock()
	if orig == 0 {
		return 0
	}

	if msg == wmNCCalcSize && wp != 0 && lp != nil {
		// NCCALCSIZE_PARAMS 的首个字段即 rgrc[0] (RECT)。
		// 先记住窗口原始顶边，让默认过程算好左右底的透明缩放边与最大化工作区，
		// 再把顶边拉回窗口上沿（最大化时补偿系统外溢边框），彻底消除顶栏与白条。
		rc := (*rectT)(lp)
		origTop := rc.T
		ret, _, _ := procCallWindowProcW.Call(orig, hwnd, msg, wp, uintptr(lp))
		if z, _, _ := procIsZoomedTB.Call(hwnd); z != 0 {
			rc.T = origTop + topResizeInset(hwnd)
		} else {
			rc.T = origTop
		}
		return ret
	}

	ret, _, _ := procCallWindowProcW.Call(orig, hwnd, msg, wp, uintptr(lp))
	if msg == wmExitSizeMove {
		go notifyWindowRoofGeometryChanged(hwnd)
	}
	if msg == wmDestroyTB {
		origProcsMu.Lock()
		delete(origWndProcs, hwnd)
		origProcsMu.Unlock()
	}
	return ret
}

// makeFrameless 启用原生 DWM 无标题栏客户区扩展，保留完整 Win11 窗口语义。
func makeFrameless(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	h := uintptr(hwnd)

	wndProcOnce.Do(func() {
		wndProcPtr = windows.NewCallback(framelessWndProc)
	})

	origProcsMu.Lock()
	_, already := origWndProcs[h]
	if !already {
		prev, _, _ := procGetWindowLongPtr.Call(h, gwlpWndProc)
		if prev != 0 && prev != wndProcPtr {
			origWndProcs[h] = prev
			procSetWindowLongPtr.Call(h, gwlpWndProc, wndProcPtr)
		}
	}
	origProcsMu.Unlock()

	// 确保保留标准窗口能力（最小化/最大化动画、系统菜单、可缩放边框）
	if style, _, _ := procGetWindowLongPtr.Call(h, gwlStyleTB); style != 0 {
		want := style | wsOverlappedWindow
		if want != style {
			procSetWindowLongPtr.Call(h, gwlStyleTB, want)
		}
	}

	// DWM 1px 客户区阴影扩展 + Win11 原生圆角
	m := dwmMargins{Left: 0, Right: 0, Top: 1, Bottom: 0}
	procDwmExtendFrame.Call(h, uintptr(unsafe.Pointer(&m)))

	pref := int32(dwmcpRound)
	procDwmSetAttrTB.Call(h, uintptr(dwmwaCornerPref),
		uintptr(unsafe.Pointer(&pref)), unsafe.Sizeof(pref))

	procSetWindowPos.Call(h, 0, 0, 0, 0, 0,
		uintptr(swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged))
	log.Printf("titlebar: native DWM custom frame active (hwnd=0x%X)", h)
}

// ── 高刷跟手拖动 + 顶边贴靠最大化 ─────────────────────────────────

var (
	dragMu     sync.Mutex
	dragStop   chan struct{}
	dragActive bool
	dragHWND   uintptr
)

func dragBegin(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	h := uintptr(hwnd)

	dragMu.Lock()
	if dragActive {
		dragMu.Unlock()
		return
	}
	if dragStop != nil {
		close(dragStop)
	}
	stop := make(chan struct{})
	dragStop = stop
	dragActive = true
	dragHWND = h
	dragMu.Unlock()

	// 最大化时拖动自动还原，并按比例锚定光标位置
	if z, _, _ := procIsZoomedTB.Call(h); z != 0 {
		var pt pointTB
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		var maxRc rectT
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&maxRc)))
		maxW := maxRc.R - maxRc.L
		ratio := float64(0.5)
		if maxW > 0 {
			ratio = float64(pt.X-maxRc.L) / float64(maxW)
			if ratio < 0.15 {
				ratio = 0.15
			} else if ratio > 0.85 {
				ratio = 0.85
			}
		}
		procShowWindowTB.Call(h, swRestore)
		var rc rectT
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rc)))
		w := rc.R - rc.L
		nx := pt.X - int32(float64(w)*ratio)
		ny := pt.Y - int32(px(19))
		procSetWindowPos.Call(h, 0, uintptr(nx), uintptr(ny), 0, 0,
			uintptr(swpNoSize|swpNoZOrder|swpNoActivate))
	}

	var startPt pointTB
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&startPt)))
	var startRc rectT
	procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&startRc)))
	offX := startPt.X - startRc.L
	offY := startPt.Y - startRc.T
	lastX, lastY := startPt.X, startPt.Y
	moved := false

	go func() {
		tk := time.NewTicker(4 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
			}
			if down, _, _ := procGetAsyncKeyState.Call(vkLButton); int16(down) >= 0 {
				var endPt pointTB
				procGetCursorPos.Call(uintptr(unsafe.Pointer(&endPt)))
				dragMu.Lock()
				dragActive = false
				dragHWND = 0
				dragMu.Unlock()
				// 拖到屏幕最顶边松手：原生贴靠最大化
				if moved && endPt.Y <= 2 {
					procShowWindowTB.Call(h, swMaximize)
				}
				go notifyWindowRoofGeometryChanged(h)
				return
			}
			var pt pointTB
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			if pt.X == lastX && pt.Y == lastY {
				continue
			}
			lastX, lastY = pt.X, pt.Y
			moved = true
			procSetWindowPos.Call(h, 0,
				uintptr(int32(pt.X-offX)), uintptr(int32(pt.Y-offY)), 0, 0,
				uintptr(swpNoSize|swpNoZOrder|swpNoActivate))
		}
	}()
}

func dragEnd() {
	dragMu.Lock()
	wasActive := dragActive
	h := dragHWND
	if dragStop != nil {
		close(dragStop)
		dragStop = nil
	}
	dragActive = false
	dragHWND = 0
	dragMu.Unlock()
	if wasActive && h != 0 {
		go notifyWindowRoofGeometryChanged(h)
	}
}

func toggleMax(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	h := uintptr(hwnd)
	if z, _, _ := procIsZoomedTB.Call(h); z != 0 {
		procShowWindowTB.Call(h, swRestore)
	} else {
		procShowWindowTB.Call(h, swMaximize)
	}
}

func windowMinimize(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	procShowWindowTB.Call(uintptr(hwnd), swMinimize)
}

func windowClose(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	procPostMessageW.Call(uintptr(hwnd), wmCloseTB, 0, 0)
}

func isMaximized(hwnd unsafe.Pointer) bool {
	if hwnd == nil {
		return false
	}
	z, _, _ := procIsZoomedTB.Call(uintptr(hwnd))
	return z != 0
}

var _ = syscall.Getpid
