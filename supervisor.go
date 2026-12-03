package main

// 进程主管：只管一件事 —— 让 rc1 的网关活着，并且退出时不留残余。
//
// 关键教训（在上一版踩过，这里直接内建）：
//   1. kill wsl.exe 不会 kill Linux 进程树 → 必须按 cmdline 精确清理
//   2. Python 硬崩不会跑 finally → 写锁（fence/lock）会留在盘上
//   3. Restart 时旧 goroutine 会复活 → 用代次（generation）让过期者立即让位
//
// rc1 的网关只有一个进程（hermes gateway run），它自己管理 owner 子进程，
// 所以这里比之前简单，但那三条规则照旧。

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type SvcStatus struct {
	Name      string `json:"name"`
	Status    string `json:"status"` // stopped|starting|ready|degraded|failed
	PID       int    `json:"pid"`
	UptimeS   int    `json:"uptime_s"`
	Restarts  int    `json:"restarts"`
	LastError string `json:"last_error"`
}

type SupSnapshot struct {
	Stopping bool        `json:"stopping"`
	Config   Config      `json:"config"`
	Services []SvcStatus `json:"services"`
	At       string      `json:"at"`
}

type Supervisor struct {
	cfg    Config
	logDir string

	opMu     sync.Mutex
	mu       sync.RWMutex
	stopping bool
	started  bool
	gen      int64

	svc snapshotSvc
}

type snapshotSvc struct {
	mu       sync.Mutex
	status   string
	pid      int
	started  time.Time
	restarts int
	lastErr  string
}

func NewSupervisor(cfg Config, logDir string) *Supervisor {
	return &Supervisor{
		cfg:    cfg,
		logDir: logDir,
		svc:    snapshotSvc{status: "stopped"},
	}
}

func (sv *Supervisor) Start() {
	sv.mu.Lock()
	if sv.started {
		sv.mu.Unlock()
		return
	}
	sv.started = true
	sv.stopping = false
	sv.gen++
	gen := sv.gen
	sv.mu.Unlock()

	// 起之前先把上一代残留清干净（只清我们自己的）
	if left := sv.residualProcesses(); len(left) > 0 {
		sv.logf("start: found %d residual process(es), cleaning", len(left))
		sv.clean()
	}

	go guard("supervisor.watch", func() { sv.watch(gen) })
}

func (sv *Supervisor) watch(gen int64) {
	backoff := 3 * time.Second
	const maxBackoff = 30 * time.Second
	first := true

	for {
		sv.mu.RLock()
		stop, cur := sv.stopping, sv.gen
		sv.mu.RUnlock()
		if stop || cur != gen {
			return // 代次过期：让位给新的 watch
		}

		if !first {
			// 上一代确实已经退出，才清场；否则会杀掉刚起来的自己
			sv.clean()
		}
		first = false

		ran := sv.runOnce(gen)

		sv.mu.RLock()
		stop, cur = sv.stopping, sv.gen
		sv.mu.RUnlock()
		if stop || cur != gen {
			return
		}

		if ran > 0 {
			backoff = 3 * time.Second
		} else if backoff < maxBackoff {
			backoff *= 2
		}
		sv.bumpRestart()
		sv.logf("gateway exited; restarting in %s", backoff)
		time.Sleep(backoff)
	}
}

// runOnce 起一次，等端口就绪，然后等它退出。返回运行秒数。
func (sv *Supervisor) runOnce(gen int64) int {
	if sv.cfg.isNative() {
		return sv.runNativeOnce(gen)
	}
	ensureV05Runtime(sv.cfg, sv.logf)
	if sv.isStale(gen) {
		// 启动准备期间已经收到退出请求：别再拉起网关，交给 Stop 收尾。
		return 0
	}

	logPath := filepath.Join(sv.logDir, "gateway.log")
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		sv.setStatus("failed", "LOG_OPEN_FAILED")
		return 0
	}
	defer lf.Close()
	fmt.Fprintf(lf, "\n=== gateway start %s ===\n", time.Now().Format(time.RFC3339))

	script := buildLaunchScript("gateway", sv.cfg.Root, map[string]string{
		"HERMES_HOME": sv.cfg.Profile,
		"NO_PROXY":    "127.0.0.1,localhost,::1",
		"PYTHONPATH":  sv.cfg.Root,
		"no_proxy":    "127.0.0.1,localhost,::1",
	}, []string{
		sv.cfg.Root + "/vendor/hermes/.venv/bin/python",
		sv.cfg.Root + "/vendor/hermes/.venv/bin/hermes",
		"gateway",
		"run",
	})

	scriptPath := filepath.Join(sv.logDir, "gateway.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		sv.setStatus("failed", "SCRIPT_WRITE_FAILED")
		return 0
	}

	cmd := exec.Command("wsl.exe", "-d", sv.cfg.Distro, "--", "bash", wslPath(scriptPath))
	cmd.Stdout = lf
	cmd.Stderr = lf
	hideWindow(cmd)

	if err := cmd.Start(); err != nil {
		sv.setStatus("failed", "START_FAILED: "+shortErr(err))
		return 0
	}

	sv.svc.mu.Lock()
	sv.svc.status = "starting"
	sv.svc.pid = cmd.Process.Pid
	sv.svc.started = time.Now()
	sv.svc.mu.Unlock()

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	// 等 api_server 端口
	deadline := time.Now().Add(120 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			sv.setStatus("failed", "EXITED_BEFORE_READY")
			return 0
		default:
		}
		if portOpen(sv.cfg.Port) {
			ready = true
			break
		}
		time.Sleep(800 * time.Millisecond)
	}
	if !ready {
		sv.setStatus("degraded", "PORT_TIMEOUT")
		sv.clean()
		return 0
	}

	sv.setStatus("ready", "")
	sv.logf("gateway ready (wrapper pid %d, port %d)", cmd.Process.Pid, sv.cfg.Port)

	<-exited
	elapsed := int(time.Since(sv.svc.started).Seconds())
	if sv.isStale(gen) {
		return elapsed
	}
	sv.clean() // 它自己退了，可能还有 owner 子进程
	sv.setStatus("stopped", "")
	return elapsed
}

// nativeGatewayReadyTimeout 是原生网关就绪的上界，与 Hermes 自身 300s 的主启动
// 窗口对齐。干净 Windows 客体上一次真实的冷启动可在 204s 才监听（宿主新档约
// 5.91s、冷字节码约 16.9s）；原先固定的 120s 会把仍在正常启动的子进程判成超时
// 并重启。这个上界只延长仍在启动的子进程，提前退出/失败仍按原样报告，不包成 ready。
const nativeGatewayReadyTimeout = 300 * time.Second

// nativeGatewayReadyPollInterval 保持既有的 800ms 就绪探测周期。
const nativeGatewayReadyPollInterval = 800 * time.Millisecond

type nativeReadyState int

const (
	nativeReadyNo     nativeReadyState = iota // 到达上界仍未监听
	nativeReadyYes                            // 端口已就绪
	nativeReadyStale                          // 关窗/换代，本代已被放弃
	nativeReadyExited                         // 就绪前进程已退出
)

// waitNativeGatewayReady 按既有周期等待原生网关端口就绪。每个周期先看代次和提前
// 退出，再探测端口：关窗最多等一个周期就会返回 stale，不会等满上界；已经退出的
// 进程直接报 exited，绝不因为上界放宽而被当成 ready。
//
// 时间、休眠与探测都通过参数注入：生产路径传真实时间与 portOpen，测试用可控
// 时钟把“204s 才监听”推进到旧窗口之外，无需真的等待 300 秒。
func waitNativeGatewayReady(
	deadline time.Time,
	now func() time.Time,
	sleep func(time.Duration),
	probe func() bool,
	stale func() bool,
	exited func() bool,
) nativeReadyState {
	for now().Before(deadline) {
		if stale != nil && stale() {
			return nativeReadyStale
		}
		if exited != nil && exited() {
			return nativeReadyExited
		}
		if probe != nil && probe() {
			return nativeReadyYes
		}
		sleep(nativeGatewayReadyPollInterval)
	}
	return nativeReadyNo
}

// runNativeOnce 是原生后台的一次托管：前台跑 windows_runtime.py gateway，
// Go 负责父进程、端口健康检查与退出回收。协议仍是对外不变的本地 HTTP/SSE。
func (sv *Supervisor) runNativeOnce(gen int64) int {
	ensureV05RuntimeCtx(sv.cfg, sv.logf, func() bool { return sv.isStale(gen) })
	if sv.isStale(gen) {
		// Day 启动与退出交错：本次启动已被放弃或已由 Stop 负责回收，不再起网关。
		return 0
	}

	logPath := filepath.Join(sv.logDir, "gateway.log")
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		sv.setStatus("failed", "LOG_OPEN_FAILED")
		return 0
	}
	defer lf.Close()
	fmt.Fprintf(lf, "\n=== native gateway start %s ===\n", time.Now().Format(time.RFC3339))

	spec, specErr := nativeGatewaySpec(sv.cfg)
	if specErr != nil {
		sv.setStatus("failed", "NATIVE_RUNTIME_MISMATCH: "+shortErr(specErr))
		sv.logf("native gateway unavailable: %v", specErr)
		return 0
	}
	env, envErr := nativeGatewayEnv(sv.cfg)
	if envErr != nil {
		sv.setStatus("failed", "NATIVE_ENV_FAILED: "+shortErr(envErr))
		sv.logf("native gateway env failed: %v", envErr)
		return 0
	}

	cmd := exec.Command(spec.Exe, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = env
	cmd.Stdout = lf
	cmd.Stderr = lf
	hideWindow(cmd)

	if err := cmd.Start(); err != nil {
		sv.setStatus("failed", "START_FAILED: "+shortErr(err))
		return 0
	}
	pid := cmd.Process.Pid
	// 只记录己方进程；下次启动/退出按这条记录精确回收，绝不按名字扫描。
	writeNativePidRecord(sv.logDir, nativePidRecord{PID: pid, Python: spec.Exe})

	sv.svc.mu.Lock()
	sv.svc.status = "starting"
	sv.svc.pid = pid
	sv.svc.started = time.Now()
	sv.svc.mu.Unlock()

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	state := waitNativeGatewayReady(
		time.Now().Add(nativeGatewayReadyTimeout),
		time.Now,
		time.Sleep,
		func() bool { return portOpen(sv.cfg.Port) },
		func() bool { return sv.isStale(gen) },
		func() bool {
			select {
			case <-exited:
				return true
			default:
				return false
			}
		},
	)
	switch state {
	case nativeReadyStale:
		// 关窗/换代：Stop 已负责回收本代，这里不改写状态，也不碰别的入口。
		return 0
	case nativeReadyExited:
		if sv.isStale(gen) {
			return 0 // 等待与关窗交错：Stop 已回收，不把 stopped 改成 failed。
		}
		sv.setStatus("failed", "EXITED_BEFORE_READY")
		if rec, ok := readNativePidRecord(sv.logDir); ok && rec.PID == pid {
			removeNativePidRecord(sv.logDir)
		}
		return 0
	case nativeReadyNo:
		if sv.isStale(gen) {
			return 0 // 到达上界的同一刻关窗：同样交给 Stop 收尾。
		}
		sv.setStatus("degraded", "PORT_TIMEOUT")
		sv.clean()
		return 0
	}

	sv.setStatus("ready", "")
	sv.logf("native gateway ready (pid %d, port %d)", pid, sv.cfg.Port)

	<-exited
	if rec, ok := readNativePidRecord(sv.logDir); ok && rec.PID == pid {
		removeNativePidRecord(sv.logDir)
	}
	elapsed := int(time.Since(sv.svc.started).Seconds())
	if sv.isStale(gen) {
		return elapsed
	}
	sv.setStatus("stopped", "")
	return elapsed
}

// isStale 报告当前接入代次是否已被 Stop/Restart 作废（退出或换代）。
// 未 Start 过的 Supervisor 允许被直接调用一次（单元测试的 runNativeOnce 路径），
// 此时 started=false，不按代次判过期。
func (sv *Supervisor) isStale(gen int64) bool {
	sv.mu.RLock()
	defer sv.mu.RUnlock()
	if sv.stopping {
		return true
	}
	return sv.started && sv.gen != gen
}

func (sv *Supervisor) stopInternal(stopV05 bool) {
	sv.mu.Lock()
	sv.stopping = true
	sv.gen++ // 让在跑的 watch 立刻让位
	sv.mu.Unlock()
	sv.setStatus("stopped", "")

	sv.clean()
	if stopV05 {
		stopV05Runtime(sv.cfg, sv.logf)
	}
	sv.logf("supervisor stopped")
}

// Stop 干净收尾。
func (sv *Supervisor) Stop() {
	sv.opMu.Lock()
	defer sv.opMu.Unlock()
	sv.stopInternal(true)
}

// Restart 全量重启。
func (sv *Supervisor) Restart() {
	sv.opMu.Lock()
	defer sv.opMu.Unlock()
	sv.stopInternal(true)
	if gApp != nil && gApp.desk != nil {
		gApp.desk.invalidatePhoneCSRF()
	}
	sv.mu.Lock()
	sv.stopping = false
	sv.started = false
	sv.mu.Unlock()
	sv.Start()
}

// clean 按 cmdline 精确回收：网关 + 它 fork 的 owner 子进程。
//
// 关键：匹配串必须只命中"她的进程"，不能命中我们自己的启动脚本 ——
// 启动脚本的路径里也带 profile，如果只按 profile 匹配会把自己杀掉
// （表现为"刚 ready 就 exited; restarting"）。
//
// 所以用「hermes ... gateway run」这个更具体的组合做匹配。
func (sv *Supervisor) clean() {
	if sv.cfg.isNative() {
		// 只回收 pid 记录里、映像仍是后端解释器的那个进程树。
		reapNativeGatewayRecord(sv.logDir)
		return
	}
	hermes := sv.cfg.Root + "/vendor/hermes/.venv/bin/hermes gateway run"
	owner := sv.cfg.Profile + "/chiyo"
	p1 := shellQuote(hermes)
	p2 := shellQuote(owner)

	script := fmt.Sprintf(
		"pkill -TERM -f %s 2>/dev/null; pkill -TERM -f %s 2>/dev/null; "+
			"for i in $(seq 1 24); do "+
			"pgrep -f %s >/dev/null 2>&1 || pgrep -f %s >/dev/null 2>&1 || break; sleep 0.25; done; "+
			"pkill -KILL -f %s 2>/dev/null; pkill -KILL -f %s 2>/dev/null; sleep 0.3; "+
			"echo -n 'survivors='; (pgrep -f %s 2>/dev/null; pgrep -f %s 2>/dev/null) | wc -l",
		p1, p2, p1, p2, p1, p2, p1, p2)

	out, _ := runBash(sv.cfg.Distro, script, 25*time.Second)
	if out != "" {
		sv.logf("clean: %s", strings.TrimSpace(out))
	}
}

// residualProcesses 返回还活着的她的进程（启动前自检用）。
func (sv *Supervisor) residualProcesses() []string {
	if sv.cfg.isNative() {
		// 不扫描系统进程表；只看自己上次写下的 pid 记录，并且核对映像。
		rec, ok := readNativePidRecord(sv.logDir)
		if !ok {
			return nil
		}
		if nativeProcessMatchesImage(rec.PID, rec.Python) {
			return []string{fmt.Sprintf("native gateway pid=%d (%s)", rec.PID, rec.Python)}
		}
		removeNativePidRecord(sv.logDir)
		return nil
	}
	hermes := sv.cfg.Root + "/vendor/hermes/.venv/bin/hermes gateway run"
	out, _ := runBash(sv.cfg.Distro,
		"pgrep -af "+shellQuote(hermes)+" 2>/dev/null || echo NONE", 8*time.Second)
	if out == "NONE" || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func (sv *Supervisor) setStatus(status, lastErr string) {
	sv.svc.mu.Lock()
	sv.svc.status = status
	if lastErr != "" {
		sv.svc.lastErr = lastErr
	}
	sv.svc.mu.Unlock()
}

func (sv *Supervisor) bumpRestart() {
	sv.svc.mu.Lock()
	sv.svc.restarts++
	sv.svc.mu.Unlock()
}

func (sv *Supervisor) Snapshot() SupSnapshot {
	sv.mu.RLock()
	stopping := sv.stopping
	sv.mu.RUnlock()

	sv.svc.mu.Lock()
	st := SvcStatus{
		Name: "gateway", Status: sv.svc.status, PID: sv.svc.pid,
		Restarts: sv.svc.restarts, LastError: sv.svc.lastErr,
	}
	if sv.svc.status == "ready" && !sv.svc.started.IsZero() {
		st.UptimeS = int(time.Since(sv.svc.started).Seconds())
	}
	sv.svc.mu.Unlock()

	svcs := []SvcStatus{st}
	if v05Available(sv.cfg) {
		svcs = append(svcs, daySvcStatus(sv.cfg))
	}
	return SupSnapshot{
		Stopping: stopping, Config: sv.cfg,
		Services: svcs,
		At:       time.Now().Format(time.RFC3339),
	}
}

func (sv *Supervisor) logf(format string, args ...any) {
	f, err := os.OpenFile(filepath.Join(sv.logDir, "desktop.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s [sup] %s\n",
		time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// ── 状态导出给界面 ──────────────────────────────────────────────

func (sv *Supervisor) StatusJSON() SupSnapshot { return sv.Snapshot() }

func (sv *Supervisor) Setting() Config { return sv.cfg }

// Reconfigure 换配置（向导完成、修改名字/人格或模型配置时调用）。
func (sv *Supervisor) Reconfigure(cfg Config) {
	sv.opMu.Lock()
	defer sv.opMu.Unlock()
	sameV05 := sv.cfg.Distro == cfg.Distro &&
		sv.cfg.Root == cfg.Root &&
		sv.cfg.DayRoot == cfg.DayRoot &&
		sv.cfg.DayPort == cfg.DayPort &&
		portOpen(cfg.DayPort)
	sv.stopInternal(!sameV05)
	if !sameV05 && gApp != nil && gApp.desk != nil {
		gApp.desk.invalidatePhoneCSRF()
	}
	sv.mu.Lock()
	sv.cfg = cfg
	sv.stopping = false
	sv.started = false
	sv.mu.Unlock()
	sv.Start()
}

var _ = json.Marshal
