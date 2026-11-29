package main

// 清理孤儿 WebView2 进程。
//
// 问题：nyairo 被强杀（任务管理器、崩溃、Stop-Process）时，
// WebView2 的子进程不会跟着退出，它们继续持有
// %LOCALAPPDATA%\nyairo\webview 这个用户数据目录。
// 下一次启动时新实例要等锁，表现是"窗口迟迟不出来"甚至一直不出来。
//
// 实测踩到过：机器上堆了 12 个 msedgewebview2，6 个是上一轮留下的。
//
// 做法：单实例互斥保证此刻只有我们在跑，所以凡是命令行里指向我们
// 数据目录的 msedgewebview2，都是孤儿，可以安全结束。
// 只杀命令行匹配的，不碰其它用 WebView2 的程序。
//
// 失败不致命：清理不掉最多是启动慢一点。

import (
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// cleanOrphanWebView 结束指向我们数据目录的孤儿 WebView2 进程。
func cleanOrphanWebView() {
	dir := filepath.Join(appDataDir(), "webview")
	// 命令行里出现这个片段的就是我们拉起来的
	needle := `nyairo\webview`

	script := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
$procs = Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'"
$n = 0
foreach ($p in $procs) {
  if ($p.CommandLine -and $p.CommandLine -like '*%s*') {
    Stop-Process -Id $p.ProcessId -Force -ErrorAction SilentlyContinue
    $n++
  }
}
if ($n -gt 0) { Write-Output ("killed=" + $n) }
`, needle)

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-Command", script)
	hideWindow(cmd)

	done := make(chan string, 1)
	go func() {
		out, err := cmd.Output()
		if err != nil {
			done <- ""
			return
		}
		done <- strings.TrimSpace(string(out))
	}()

	select {
	case out := <-done:
		if out != "" {
			log.Printf("webview: cleaned orphans from %s (%s)", dir, out)
		} else {
			log.Printf("webview: no orphan processes")
		}
	case <-time.After(8 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		log.Printf("webview: orphan cleanup timed out")
	}
}
