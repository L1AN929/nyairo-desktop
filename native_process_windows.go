package main

// 原生 Windows 后端的进程控制。
//
// 只处理自己记录过的 PID：
//   · nativeProcessMatchesImage 先核对 PID 的进程映像确实是我们的解释器，
//     避免 PID 复用后误杀无关进程；
//   · nativeKillProcessTree 用 taskkill /T /PID 回收该 PID 的子进程树。
// 不对系统做任何按名字扫描。

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func nativeProcessImage(pid int) string {
	if pid <= 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	const maxPath = 32768
	buf := make([]uint16, maxPath)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func nativeProcessMatchesImage(pid int, wantExe string) bool {
	wantExe = strings.TrimSpace(wantExe)
	if wantExe == "" {
		return false
	}
	got := nativeProcessImage(pid)
	if got == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(got), filepath.Clean(wantExe))
}

// nativeKillProcessTree 终止指定 PID 及其子进程。调用方必须先确认这是己方进程。
func nativeKillProcessTree(pid int) {
	if pid <= 0 {
		return
	}
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	cmd.WaitDelay = 500 * time.Millisecond // 避免 taskkill 卡住退出流程
	hideWindow(cmd)
	_ = cmd.Run()
}
