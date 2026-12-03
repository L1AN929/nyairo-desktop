package main

// 原生 Day 早期关闭的确定性回归。
//
// 真实的 nyairo_day.py 是后台 detach + record/ready nonce 协议；这里把测试
// 二进制复制成后端的 python.exe，用环境变量做“可控门闩”模拟：
//   · start 进程进入后停在 release 门前（等价于“Day 尚未监听/ready 未落盘”）；
//   · 门闩放开后写入 record+ready 身份再退出（等价于“刚监听就就绪”）。
//
// 断言：关窗触发的 stop 在 start 未落定前不得调用核心 stop（否则旧代码会在这
// 个窗口里被 STOP_REFUSED 拒绝并漏掉 Day）；start 落定后，仅本进程拥有的 Day
// 会被停止；启动前外部已拥有的同根 Day 一律不动。

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

const (
	fakeDayHelperEnv = "NYAIRO_TEST_FAKE_DAY_HELPER"
	fakeDayEntered   = "NYAIRO_TEST_FAKE_DAY_ENTERED"
	fakeDayRelease   = "NYAIRO_TEST_FAKE_DAY_RELEASE"
	fakeDayStopped   = "NYAIRO_TEST_FAKE_DAY_STOPPED"
	fakeDayHoldStop  = "NYAIRO_TEST_FAKE_DAY_HOLD_STOP"
	fakeDayChildPid  = "NYAIRO_TEST_FAKE_DAY_CHILD_PID"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeDayHelperEnv) == "1" {
		os.Exit(fakeDayHelperMain())
	}
	if os.Getenv(fakeGatewayHelperEnv) == "1" {
		os.Exit(fakeGatewayHelperMain())
	}
	os.Exit(m.Run())
}

// fakeDayHelperMain 是复制成 python.exe 的测试二进制的分身。
// argv 形如：<script> start --root <day_root> --port N ...
func fakeDayHelperMain() int {
	args := os.Args[1:]
	action, root := "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--root":
			if i+1 < len(args) {
				root = args[i+1]
				i++
			}
		case "start", "stop", "hold", "spawn", "sleep":
			if action == "" {
				action = args[i]
			}
		}
	}
	if root == "" || action == "" {
		return 0
	}
	runDir := filepath.Join(root, "run")
	_ = os.MkdirAll(runDir, 0o700)

	writeIdentity := func(nonce string) {
		pid := os.Getpid()
		_ = os.WriteFile(filepath.Join(runDir, "nyairo-day.json"),
			[]byte(`{"pid":`+strconv.Itoa(pid)+`,"stop_nonce":"`+nonce+`","root":`+fakeJSONString(root)+`}`), 0o600)
		_ = os.WriteFile(filepath.Join(runDir, "nyairo-day.ready.json"),
			[]byte(`{"pid":`+strconv.Itoa(pid)+`,"nonce":"`+nonce+`","root":`+fakeJSONString(root)+`}`), 0o600)
	}

	switch action {
	case "start":
		// 模拟核心 start 的 already-running 语义：已有同一代活记录时只返回成功，
		// 不重写身份。这样 ensure 不能把外部入口已有的服务误认成己方。
		if rec, ok := readIdentityFile(filepath.Join(runDir, "nyairo-day.json")); ok {
			if ready, ok2 := readIdentityFile(filepath.Join(runDir, "nyairo-day.ready.json")); ok2 &&
				ready.PID == rec.PID && ready.Nonce == rec.StopNonce {
				return 0
			}
		}
		if p := os.Getenv(fakeDayEntered); p != "" {
			_ = os.WriteFile(p, []byte("entered"), 0o600)
		}
		if p := os.Getenv(fakeDayRelease); p != "" {
			if !waitForFile(p, 20*time.Second) {
				return 9
			}
		}
		writeIdentity("test-nonce")
		return 0
	case "hold":
		// 站在外部入口的位置：写下同一代身份并保持进程存活。
		writeIdentity("external-nonce")
		if p := os.Getenv(fakeDayHoldStop); p != "" {
			_ = waitForFile(p, 30*time.Second)
		} else {
			time.Sleep(30 * time.Second)
		}
		return 0
	case "spawn":
		// 拉起一个真实子进程并记录它的 pid，用来证明有界调用会收掉整棵进程树
		// （而不只是直接子进程）。
		self, err := os.Executable()
		if err != nil {
			return 8
		}
		child := exec.Command(self, "sleep", "--root", root)
		child.Env = os.Environ()
		if err := child.Start(); err != nil {
			return 7
		}
		if p := os.Getenv(fakeDayChildPid); p != "" {
			_ = os.WriteFile(p, []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		}
		time.Sleep(30 * time.Second)
		return 0
	case "sleep":
		time.Sleep(30 * time.Second)
		return 0
	case "stop":
		if p := os.Getenv(fakeDayStopped); p != "" {
			_ = os.WriteFile(p, []byte("stopped"), 0o600)
		}
		return 0
	}
	return 0
}

func fakeJSONString(s string) string { return strconv.Quote(s) }

func readIdentityFile(path string) (nativeDayIdentity, bool) {
	var id nativeDayIdentity
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &id) != nil {
		return nativeDayIdentity{}, false
	}
	return id, true
}

func waitForFile(path string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func resetNativeDayForTest(t *testing.T) {
	t.Helper()
	nativeDayMu.Lock()
	nativeDayOwned = false
	nativeDayOwnRoot = ""
	nativeDayMu.Unlock()
	t.Cleanup(func() {
		if nativeDayMu.TryLock() {
			nativeDayOwned = false
			nativeDayOwnRoot = ""
			nativeDayMu.Unlock()
		}
	})
}

// makeFakeNativeDayBackend 铺一个形状正确、可直接 exec 的假后端。
func makeFakeNativeDayBackend(t *testing.T) (cfg Config, release, entered, stopped string) {
	t.Helper()
	base := filepath.Join(t.TempDir(), "backend 根 with space")
	root := filepath.Join(base, "backend root")
	profile := filepath.Join(base, "档案 dir")
	dayRoot := filepath.Join(base, "day 根")

	pyPath := nativePythonPathFor(root)
	script := filepath.Join(root, "scripts", "nyairo_day.py")
	for _, p := range []string{pyPath, script} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	pyBytes, err := os.ReadFile(self)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if err := os.WriteFile(pyPath, pyBytes, 0o700); err != nil {
		t.Fatalf("write fake python: %v", err)
	}
	if err := os.WriteFile(script, []byte("# fake day entry\n"), 0o600); err != nil {
		t.Fatalf("write fake day script: %v", err)
	}

	stateDir := t.TempDir()
	release = filepath.Join(stateDir, "release.gate")
	entered = filepath.Join(stateDir, "entered.marker")
	stopped = filepath.Join(stateDir, "stopped.marker")

	t.Setenv(fakeDayHelperEnv, "1")
	t.Setenv(fakeDayRelease, release)
	t.Setenv(fakeDayEntered, entered)
	t.Setenv(fakeDayStopped, stopped)

	cfg = Config{
		Runtime: "native",
		Root:    root,
		Profile: profile,
		DayRoot: dayRoot,
		Port:    freeTCPPort(t),
		DayPort: freeTCPPort(t),
	}
	return cfg, release, entered, stopped
}

// TestNativeDayEarlyCloseWaitsForStartThenStopsOwnedDay 是整个缺口的回归：
// 关窗与 start 交错时，stop 必须等 start 的身份落定，然后按同一身份停掉它。
func TestNativeDayEarlyCloseWaitsForStartThenStopsOwnedDay(t *testing.T) {
	cfg, release, entered, stopped := makeFakeNativeDayBackend(t)
	resetNativeDayForTest(t)
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("go"), 0o600) })

	if _, err := os.Stat(stopped); err == nil {
		t.Fatalf("stop marker exists before test started")
	}

	ensureDone := make(chan struct{})
	go func() {
		defer close(ensureDone)
		ensureV05RuntimeCtx(cfg, nil, nil)
	}()

	if !waitForFile(entered, 10*time.Second) {
		t.Fatal("day start did not reach the controllable gate")
	}

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		stopV05Runtime(cfg, nil)
	}()

	// start 还被门闩挡着：stop 不能抢跑。
	select {
	case <-stopDone:
		t.Fatal("stop returned before the in-flight day start completed")
	case <-time.After(600 * time.Millisecond):
	}
	if _, err := os.Stat(stopped); err == nil {
		t.Fatal("stop invoked the core stop while day start was still in flight")
	}

	// 放开启动门闩：start 写 record+ready 后返回，stop 应当随后停止它。
	if err := os.WriteFile(release, []byte("go"), 0o600); err != nil {
		t.Fatalf("release start gate: %v", err)
	}
	select {
	case <-ensureDone:
	case <-time.After(20 * time.Second):
		t.Fatal("ensure did not finish after releasing the start gate")
	}
	select {
	case <-stopDone:
	case <-time.After(15 * time.Second):
		t.Fatal("stop did not finish after the day start landed")
	}
	if _, err := os.Stat(stopped); err != nil {
		t.Fatalf("owned day was not stopped after start landed: %v", err)
	}
	if nativeDayOwned {
		t.Fatal("ownership was not cleared after a successful stop")
	}
}

// TestNativeDayStopLeavesExternalSameRootUntouched 验证边界：启动前就由外部拥有
// 的同根 Day（已有 record/ready）在关窗时不被本入口停止。
func TestNativeDayStopLeavesExternalSameRootUntouched(t *testing.T) {
	cfg, _, _, stopped := makeFakeNativeDayBackend(t)
	resetNativeDayForTest(t)

	runDir := filepath.Join(cfg.DayRoot, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("mkdir run: %v", err)
	}
	// 模拟外部入口已启动并写下的同一代身份。
	pid := os.Getpid()
	record := `{"pid":` + strconv.Itoa(pid) + `,"stop_nonce":"external-nonce"}`
	ready := `{"pid":` + strconv.Itoa(pid) + `,"nonce":"external-nonce"}`
	if err := os.WriteFile(filepath.Join(runDir, "nyairo-day.json"), []byte(record), 0o600); err != nil {
		t.Fatalf("write record: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "nyairo-day.ready.json"), []byte(ready), 0o600); err != nil {
		t.Fatalf("write ready: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		stopV05Runtime(cfg, nil)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stop blocked on an externally owned day")
	}
	if _, err := os.Stat(stopped); err == nil {
		t.Fatal("stop invoked the core stop for an externally owned same-root day")
	}
}

// TestNativeDayEnsureDoesNotClaimExternalRunningDay 验证 start 路径的边界：
// Day 在桌面启动前已由外部入口拥有时，核心 start 只会返回 already running，
// 本进程不得因此把外部服务记成己方，退出时也不能去停它。
func TestNativeDayEnsureDoesNotClaimExternalRunningDay(t *testing.T) {
	cfg, _, _, stopped := makeFakeNativeDayBackend(t)
	resetNativeDayForTest(t)

	holdStop := filepath.Join(t.TempDir(), "hold.stop")
	t.Setenv(fakeDayHoldStop, holdStop)

	cmd := exec.Command(nativePythonPathFor(cfg.Root), "hold", "--root", cfg.DayRoot)
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start external hold: %v", err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(holdStop, []byte("stop"), 0o600)
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	if !waitForFile(nativeDayReadyPath(cfg.DayRoot), 10*time.Second) {
		t.Fatal("external day did not publish its identity")
	}

	ensureV05RuntimeCtx(cfg, nil, nil)
	if nativeDayOwnedFor(cfg) {
		t.Fatal("claimed an externally owned day just because start returned already running")
	}

	stopV05Runtime(cfg, nil)
	if _, err := os.Stat(stopped); err == nil {
		t.Fatal("stop invoked the core stop for an externally owned day")
	}
}

// TestNativeDayIdentityRequiresSameGeneration 锁定 record/ready 的同一代判断：
// pid 或 nonce 不一致都不能被当成可停止的己方身份。
func TestNativeDayIdentityRequiresSameGeneration(t *testing.T) {
	dayRoot := t.TempDir()
	runDir := filepath.Join(dayRoot, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(runDir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("nyairo-day.json", `{"pid":11,"stop_nonce":"n1"}`)
	write("nyairo-day.ready.json", `{"pid":11,"nonce":"n1"}`)
	if !nativeDayReadyOwned(dayRoot) {
		t.Fatal("matching pid+nonce should be treated as the same generation")
	}
	write("nyairo-day.ready.json", `{"pid":12,"nonce":"n1"}`)
	if nativeDayReadyOwned(dayRoot) {
		t.Fatal("pid mismatch must not match")
	}
	write("nyairo-day.ready.json", `{"pid":11,"nonce":"n2"}`)
	if nativeDayReadyOwned(dayRoot) {
		t.Fatal("nonce mismatch must not match")
	}
}
