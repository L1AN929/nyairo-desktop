package main

// 首次 Day 启动的有界等待与早退出回归。
//
// 背景（v0.9.2 候选）：Go 侧对 nyairo_day.py start 用固定 45s deadline。首次
// prepare 里 Supply 自己允许 60s，后面还有 Day serve 初始化；慢盘/TCG 上 45s
// 会先把 start 杀掉，留下没有 instance.json 的半成品目录，下一次永久
// ROOT_NOT_EMPTY。这里锁定：
//   · 首次/常规启动的上限覆盖核心自己的内部预算，且不再小于被替代的 45s；
//   · 关窗中止在 200ms 轮询内生效，不会整段同步阻塞；
//   · 超时/中止会收掉整棵子进程树，不把 detach 的 owner 留成孤儿。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 核心自己声明的两个上限：Supply 子进程 CHILD_READY_TIMEOUT=60s，
// serve 的 READY_TIMEOUT_SECONDS=90s。首次启动至少要覆盖两者之和。
const (
	coreSupplyReadyTimeout = 60 * time.Second
	coreServeReadyTimeout  = 90 * time.Second
)

func TestNativeDayStartTimeoutCoversInternalBudgets(t *testing.T) {
	first := nativeDayStartTimeout(true)
	if first < coreSupplyReadyTimeout+coreServeReadyTimeout {
		t.Fatalf("first-start timeout %s < supply(%s)+ready(%s)",
			first, coreSupplyReadyTimeout, coreServeReadyTimeout)
	}
	if first <= 45*time.Second {
		t.Fatalf("first-start timeout %s still shorter than the old fixed 45s deadline", first)
	}
	restart := nativeDayStartTimeout(false)
	if restart <= coreServeReadyTimeout {
		t.Fatalf("restart timeout %s does not cover the serve ready budget %s", restart, coreServeReadyTimeout)
	}
	if restart >= first {
		t.Fatalf("restart timeout %s must be shorter than first-start %s", restart, first)
	}
}

// TestNativeDayStartAbortsWithinBoundOnEarlyClose 模拟关窗发生在 start 途中：
// abort 一旦为真，有界调用必须尽快返回并收掉这次 start 的进程树，而不是等满
// 完整启动预算。
func TestNativeDayStartAbortsWithinBoundOnEarlyClose(t *testing.T) {
	cfg, release, entered, stopped := makeFakeNativeDayBackend(t)
	resetNativeDayForTest(t)
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("go"), 0o600) })

	abort := func() bool {
		_, err := os.Stat(entered)
		return err == nil
	}

	start := time.Now()
	ensureV05RuntimeCtx(cfg, nil, abort)
	elapsed := time.Since(start)

	if elapsed > 10*time.Second {
		t.Fatalf("aborted start waited %s; early exit must be bounded and prompt", elapsed)
	}
	if nativeDayOwnedFor(cfg) {
		t.Fatal("an aborted start must not claim ownership of a serve it did not publish")
	}
	if _, err := os.Stat(stopped); err == nil {
		t.Fatal("aborted start invoked the core stop")
	}
}

// TestNativeDayBoundedStartKillsWholeTreeOnTimeout 证明有界调用在超时时终止的是
// 整棵进程树：直接子进程拉起的孙进程也必须一起消失，否则它会占住新实例目录。
func TestNativeDayBoundedStartKillsWholeTreeOnTimeout(t *testing.T) {
	cfg, _, _, _ := makeFakeNativeDayBackend(t)
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	t.Setenv(fakeDayChildPid, pidFile)

	script := filepath.Join(cfg.Root, "scripts", "nyairo_day.py")
	// 先空跑一次把刚复制出来的测试二进制预热：首次执行要过系统扫描/加载，
	// 把这段冷启动算进 2s 预算会让有界调用在 helper 落 pid 之前就超时。
	warm := exec.Command(nativePythonPathFor(cfg.Root), script, "stop", "--root", cfg.DayRoot)
	warm.Env = nativeEnv(cfg, nil)
	warm.Dir = cfg.Root
	if err := warm.Run(); err != nil {
		t.Fatalf("warm the fake day binary: %v", err)
	}

	start := time.Now()
	_, err := runNativePythonBounded(cfg, []string{script, "spawn", "--root", cfg.DayRoot},
		2*time.Second, nil, nil)
	elapsed := time.Since(start)

	if err == nil || shortErr(err) != "TIMEOUT" {
		t.Fatalf("runNativePythonBounded err = %v, want TIMEOUT", err)
	}
	if elapsed > 15*time.Second {
		t.Fatalf("timeout kill took %s, want a bounded return", elapsed)
	}

	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("grandchild pid file missing: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("bad grandchild pid %q: %v", raw, convErr)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && nativeProcessImage(pid) != "" {
		time.Sleep(100 * time.Millisecond)
	}
	if nativeProcessImage(pid) != "" {
		t.Fatalf("grandchild pid %d survived the bounded timeout kill", pid)
	}
}
