package main

// 临时诊断：监视窗口的可视状态变化，定位"窗口自己变成最小化"的原因。
// 定位完成后可以降到低频或移除。

import (
	"fmt"
	"log"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procIsIconicD    = user32.NewProc("IsIconic")
	procIsWindowVis  = user32.NewProc("IsWindowVisible")
	procGetWindowLong = user32.NewProc("GetWindowLongPtrW")
	diagMu           sync.Mutex
	diagHWND         uintptr
	diagStop         chan struct{}
)

const gwStyle = ^uintptr(15) // -16，取 GWL_STYLE

// startWindowWatch 每秒检查一次窗口状态，变化时记日志。
func startWindowWatch(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	diagMu.Lock()
	diagHWND = uintptr(hwnd)
	if diagStop != nil {
		close(diagStop)
	}
	stop := make(chan struct{})
	diagStop = stop
	diagMu.Unlock()

	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()

		var lastIconic, lastVis uintptr = 0xFFFF, 0xFFFF
		var lastStyle uintptr

		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}

			ic, _, _ := procIsIconicD.Call(diagHWND)
			vi, _, _ := procIsWindowVis.Call(diagHWND)
			st, _, _ := procGetWindowLong.Call(diagHWND, gwStyle)

			var rc rectT
			procGetWindowRect.Call(diagHWND, uintptr(unsafe.Pointer(&rc)))
			w := rc.R - rc.L
			hh := rc.B - rc.T

			if ic != lastIconic || vi != lastVis {
				log.Printf("watch: iconic=%d visible=%d style=0x%08X rect=%dx%d at %d,%d",
					ic, vi, st, w, hh, rc.L, rc.T)
				lastIconic, lastVis = ic, vi
			}
			if lastStyle != 0 && st != lastStyle {
				log.Printf("watch: style changed 0x%08X -> 0x%08X", lastStyle, st)
			}
			lastStyle = st
		}
	}()
}

// windowSnapshot 给诊断用：把当前几个状态拼成一行。
func windowSnapshot(h uintptr) string {
	ic, _, _ := procIsIconicD.Call(h)
	vi, _, _ := procIsWindowVis.Call(h)
	st, _, _ := procGetWindowLong.Call(h, gwStyle)
	return fmt.Sprintf("iconic=%d visible=%d style=0x%08X", ic, vi, st)
}

var _ = windows.Handle(0)
