package main

// DPI 感知。
//
// 为什么必须做：进程如果不声明 DPI 感知，Windows 会按 96 DPI 让程序渲染，
// 然后再把整个窗口位图拉伸到实际缩放比例。125% 缩放就是 1.25 倍插值放大 ——
// 界面上所有文字和线条都会糊，字号越小越明显。
//
// 实测：修之前 GetProcessDpiAwareness 返回 0（UNAWARE），显示器是 125%。
// 这就是"字体看不清"的直接原因。
//
// 做法：在创建任何窗口之前声明 Per-Monitor V2。
// 声明之后，窗口尺寸单位变成物理像素，所以要按缩放比例换算，
// 否则 125% 屏幕上窗口会显得偏小。

import (
	"log"
	"sync"

	"golang.org/x/sys/windows"
)

var (
	shcore                    = windows.NewLazySystemDLL("shcore.dll")
	procSetProcessDpiAwareness = shcore.NewProc("SetProcessDpiAwareness")
	procGetDpiForSystem       = user32.NewProc("GetDpiForSystem")
	procSetDpiAwarenessCtx    = user32.NewProc("SetProcessDpiAwarenessContext")
)

const (
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	dpiAwarenessPerMonitorV2 = ^uintptr(3) // 以 uintptr 表示的 -4
)

var (
	scaleOnce  sync.Once
	scaleCache float64 = 1.0
)

// enableDPIAwareness 必须在 main 的最开始调用，早于任何窗口创建。
func enableDPIAwareness() {
	// Win10 1703+：优先 Per-Monitor V2
	if r, _, err := procSetDpiAwarenessCtx.Call(dpiAwarenessPerMonitorV2); r != 0 {
		log.Printf("dpi: per-monitor-v2 awareness enabled")
		return
	} else {
		log.Printf("dpi: SetProcessDpiAwarenessContext failed: %v", err)
	}

	// 退一步：Per-Monitor（Win8.1+）
	const processPerMonitorDpiAware = 2
	if r, _, err := procSetProcessDpiAwareness.Call(processPerMonitorDpiAware); r == 0 {
		log.Printf("dpi: per-monitor awareness enabled")
		return
	} else {
		log.Printf("dpi: SetProcessDpiAwareness failed: %v", err)
	}

	// 再退：系统级
	const processSystemDpiAware = 1
	procSetProcessDpiAwareness.Call(processSystemDpiAware)
	log.Printf("dpi: fell back to system awareness")
}

// dpiScale 返回当前缩放比例（1.0 = 100%）。
// 用于把"逻辑像素"换算成窗口需要的物理像素。
func dpiScale() float64 {
	scaleOnce.Do(func() {
		dpi, _, _ := procGetDpiForSystem.Call()
		if dpi == 0 {
			// 老系统没有 GetDpiForSystem，用 96 当作 100%
			scaleCache = 1.0
			return
		}
		scaleCache = float64(dpi) / 96.0
		log.Printf("dpi: system dpi=%d scale=%.3f", dpi, scaleCache)
	})
	return scaleCache
}

// px 把逻辑像素换算成物理像素。
func px(logical int) int {
	s := dpiScale()
	v := int(float64(logical)*s + 0.5)
	if v < 1 {
		v = 1
	}
	return v
}
