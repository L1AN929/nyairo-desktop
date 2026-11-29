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
	ensureV05Runtime(sv.cfg, sv.logf)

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
	sv.mu.RLock()
	stale := sv.stopping || sv.gen != gen
	sv.mu.RUnlock()
	if stale {
		return elapsed
	}
	sv.clean() // 它自己退了，可能还有 owner 子进程
	sv.setStatus("stopped", "")
	return elapsed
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
