package main

// 原生网关就绪上界的窄回归。
//
// 背景（v0.9.2 原生候选）：干净 Windows 客体上已安装的 windows_runtime.py
// gateway 一次真实冷启动可在 204s 才监听（宿主新档约 5.91s、冷字节码约 16.9s），
// 而 Supervisor.runNativeOnce 原先把就绪上界固定为 120s，会在仍正常启动时判超时
// 并重启；Hermes 自身的主启动窗口是 300s。这里锁定：
//   · 上界与 Hermes 的 300s 对齐，覆盖旧 120s 之外、新窗口之内的就绪；
//   · 上界只延长仍在正常启动的子进程：进程提前退出仍是 failure，不会包成 ready；
//   · 就绪途中关窗/换代最多等一个 800ms 周期就返回，不会等满上界，也不改写 Stop
//     已经回收的状态；
//   · Stop 只回收自己记录的网关 PID，不误杀另一个入口的同类进程。
//
// 时间用可控时钟推进，测试不需要真的等待 300 秒；只有关窗集成用例用的是真实
// 短进程（测试二进制冒充 python.exe），时长同样有界。

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const fakeGatewayHelperEnv = "NYAIRO_TEST_FAKE_GATEWAY_HELPER"

// fakeGatewayHelperMain 是复制成 python.exe 的测试二进制分身：它代表一个已经
// 启动、但尚未监听端口的原生网关，保持存活直到被父进程按 PID 回收。
func fakeGatewayHelperMain() int {
	time.Sleep(60 * time.Second)
	return 0
}

// fakeClock 返回一对可注入的 now/sleep：sleep 只推进假时钟，不真正睡眠。
func fakeClock(start time.Time) (func() time.Time, func(time.Duration)) {
	cur := start
	return func() time.Time { return cur }, func(d time.Duration) { cur = cur.Add(d) }
}

func TestNativeGatewayReadyTimeoutAlignedWithHermesWindow(t *testing.T) {
	// Hermes 自己的主启动窗口是 300s；固定 120s 会误杀仍在正常启动的冷进程。
	if nativeGatewayReadyTimeout != 300*time.Second {
		t.Fatalf("native gateway ready timeout = %s, want 300s (Hermes window)", nativeGatewayReadyTimeout)
	}
	if nativeGatewayReadyTimeout <= 120*time.Second {
		t.Fatalf("native gateway ready timeout %s does not extend past the old 120s bound", nativeGatewayReadyTimeout)
	}
}

func TestNativeGatewayReadyWaitOutcomes(t *testing.T) {
	const oldWindow = 120 * time.Second
	cases := []struct {
		name    string
		readyAt time.Duration // 0 = 永不监听
		exitAt  time.Duration // 0 = 不提前退出
		staleAt time.Duration // 0 = 不关窗
		want    nativeReadyState
	}{
		// 204s 才监听：落在旧 120s 之外、新 300s 之内，必须能上线。
		{"slow cold start past old window", 204 * time.Second, 0, 0, nativeReadyYes},
		// 始终不监听：到上界就放弃，不能无限等，也不能算 ready。
		{"never ready stays bounded", 0, 0, 0, nativeReadyNo},
		// 就绪前进程退出：按失败返回，上界放宽不能把它包成 ready。
		{"exits before ready", 0, 90 * time.Second, 0, nativeReadyExited},
		// 启动途中关窗：一个周期内返回 stale，远早于旧 120s / 新 300s。
		{"window closes mid-start", 0, 0, 10 * time.Second, nativeReadyStale},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Unix(0, 0)
			now, sleep := fakeClock(start)
			elapsed := func() time.Duration { return now().Sub(start) }
			probe := func() bool { return tc.readyAt > 0 && elapsed() >= tc.readyAt }
			exited := func() bool { return tc.exitAt > 0 && elapsed() >= tc.exitAt }
			stale := func() bool { return tc.staleAt > 0 && elapsed() >= tc.staleAt }

			got := waitNativeGatewayReady(
				start.Add(nativeGatewayReadyTimeout), now, sleep, probe, stale, exited)

			if got != tc.want {
				t.Fatalf("state = %v, want %v (elapsed %s)", got, tc.want, elapsed())
			}
			switch tc.want {
			case nativeReadyYes:
				if elapsed() < oldWindow {
					t.Fatalf("ready resolved at %s, not beyond the old %s window", elapsed(), oldWindow)
				}
			case nativeReadyStale:
				if elapsed() >= oldWindow {
					t.Fatalf("stale took %s; early close must return within a poll cycle", elapsed())
				}
			case nativeReadyNo:
				if elapsed() < nativeGatewayReadyTimeout {
					t.Fatalf("gave up at %s before the %s upper bound", elapsed(), nativeGatewayReadyTimeout)
				}
			}
		})
	}
}

// TestNativeGatewayEarlyCloseCancelsPromptly 用真实短进程验证：启动途中关窗时，
// runNativeOnce 在一个轮询周期内返回；Stop 已把状态置为 stopped，不会被改写为
// EXITED_BEFORE_READY；只回收自己记录的网关 PID，另一个入口的同类进程不受影响。
func TestNativeGatewayEarlyCloseCancelsPromptly(t *testing.T) {
	withNativeCLI(t, "", "", false)
	root, profile := makeNativeBackend(t)

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	pyBytes, err := os.ReadFile(self)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if err := os.WriteFile(nativePythonPathFor(root), pyBytes, 0o700); err != nil {
		t.Fatalf("write fake python: %v", err)
	}
	t.Setenv(fakeGatewayHelperEnv, "1")

	// 另一个入口的“网关”：同映像、不同路径、不同 PID，退出时不得被误杀。
	decoyExe := filepath.Join(t.TempDir(), "other-entry-python.exe")
	if err := os.WriteFile(decoyExe, pyBytes, 0o700); err != nil {
		t.Fatalf("write decoy: %v", err)
	}
	decoy := exec.Command(decoyExe)
	decoy.Env = os.Environ()
	if err := decoy.Start(); err != nil {
		t.Fatalf("start decoy: %v", err)
	}
	decoyPID := decoy.Process.Pid
	t.Cleanup(func() {
		nativeKillProcessTree(decoyPID)
		_, _ = decoy.Process.Wait()
	})

	logDir := t.TempDir()
	cfg := Config{Runtime: "native", Root: root, Profile: profile, Port: freeTCPPort(t)}
	sv := NewSupervisor(cfg, logDir)

	done := make(chan int, 1)
	go func() { done <- sv.runNativeOnce(7) }()

	var pid int
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if rec, ok := readNativePidRecord(logDir); ok {
			pid = rec.PID
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("fake native gateway did not start")
	}
	if pid == decoyPID {
		t.Fatal("decoy shares the gateway PID")
	}

	closedAt := time.Now()
	sv.Stop()
	select {
	case ran := <-done:
		if ran != 0 {
			t.Fatalf("runNativeOnce = %d after close, want 0 (stale)", ran)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runNativeOnce did not return promptly after the window closed")
	}
	if waited := time.Since(closedAt); waited > 5*time.Second {
		t.Fatalf("close took %s; must not wait for the readiness bound", waited)
	}

	st := sv.Snapshot().Services[0]
	if st.Status != "stopped" {
		t.Fatalf("gateway status = %q (lastError=%q), want stopped after close", st.Status, st.LastError)
	}
	if _, ok := readNativePidRecord(logDir); ok {
		t.Fatal("gateway pid record was not removed after close")
	}
	waitFor := time.Now().Add(5 * time.Second)
	for time.Now().Before(waitFor) && nativeProcessImage(pid) != "" {
		time.Sleep(50 * time.Millisecond)
	}
	if nativeProcessImage(pid) != "" {
		t.Fatalf("own gateway pid %d survived close", pid)
	}
	if nativeProcessImage(decoyPID) == "" {
		t.Fatalf("other entry's process %d was killed by close", decoyPID)
	}
}
