package main

// 安装引导：把 dist/bootstrap.sh 的六步包装成 HTTP，界面据此显示进度。
//
// 为什么用脚本而不是在 Go 里重写：
//   那六步（导出/装依赖/建 profile/配通道/起网关/验证）已经跑通过实测，
//   把它们原样保留，Go 只负责调用与报告，避免两套实现漂移。

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type installState struct {
	mu      sync.Mutex
	running bool
	step    string
	status  string // idle|running|ok|fail
	detail  string
	steps   map[string]string // 步骤 -> ok|fail|running|pending
	order   []string
	err     string
	started time.Time
}

var gInstall = &installState{
	steps: map[string]string{},
	order: []string{"source", "deps", "profile", "binding", "start", "verify"},
}

func (s *installState) snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]string, 0, len(s.order))
	for _, k := range s.order {
		st := s.steps[k]
		if st == "" {
			st = "pending"
		}
		out = append(out, map[string]string{"id": k, "status": st})
	}
	return map[string]any{
		"running": s.running,
		"step":    s.step,
		"status":  s.status,
		"detail":  s.detail,
		"error":   s.err,
		"steps":   out,
		"elapsed": int(time.Since(s.started).Seconds()),
	}
}

func (s *installState) set(step, st, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.step = step
	s.status = st
	s.detail = detail
	if st != "running" {
		s.steps[step] = st
	} else {
		s.steps[step] = "running"
	}
}

// bootstrapScript 找到随程序带的 bootstrap.sh。
// 优先用 exe 旁边的 dist/，其次用嵌入的副本（写到临时文件）。
func bootstrapScript(cfg Config) (string, error) {
	cands := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		cands = append(cands,
			filepath.Join(dir, "dist", "bootstrap.sh"),
			filepath.Join(dir, "bootstrap.sh"))
	}
	cands = append(cands, filepath.Join(appDataDir(), "bootstrap.sh"))

	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}

	// 最后兜底：用嵌入的副本写到本地
	out := filepath.Join(appDataDir(), "bootstrap.sh")
	if err := os.WriteFile(out, bootstrapScriptEmbedded, 0o700); err != nil {
		return "", err
	}
	return out, nil
}

func (d *Desktop) handleInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false})
		return
	}

	gInstall.mu.Lock()
	if gInstall.running {
		gInstall.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": false, "reason": "已在安装中", "state": gInstall.snapshot()})
		return
	}
	gInstall.running = true
	gInstall.status = "running"
	gInstall.err = ""
	gInstall.started = time.Now()
	gInstall.steps = map[string]string{}
	gInstall.mu.Unlock()

	go d.runInstall()

	writeJSON(w, 200, map[string]any{"ok": true, "started": true})
}

// runInstall 逐步执行 bootstrap，把每一步的结果写进 gInstall。
func (d *Desktop) runInstall() {
	if d.cfg.isNative() {
		d.runInstallNative()
		return
	}
	script, err := bootstrapScript(d.cfg)
	if err != nil {
		gInstall.mu.Lock()
		gInstall.running = false
		gInstall.status = "fail"
		gInstall.err = "找不到安装脚本：" + shortErr(err)
		gInstall.mu.Unlock()
		return
	}

	env := map[string]string{
		"NYAIRO_ROOT":            d.cfg.Root,
		"NYAIRO_PROFILE":         d.cfg.Profile,
		// 装的是官方发布包，不是某个 git 标签：
		// 标签只在"从本地仓库导出"时用，普通用户走不到那条路。
		"NYAIRO_RELEASE_VERSION": "v0.9.2",
		"NYAIRO_API_PORT":        itoa(d.cfg.Port),
	}

	failed := ""
	for _, step := range gInstall.order {
		gInstall.set(step, "running", "执行中…")
		out, err := runBootstrapStep(d.cfg.Distro, script, step, env)
		if err != nil || strings.Contains(out, `"status":"fail"`) {
			gInstall.set(step, "fail", firstLineOr(out, shortErr(err)))
			failed = step
			break
		}
		gInstall.set(step, "ok", firstLineOr(out, "完成"))
	}

	gInstall.mu.Lock()
	gInstall.running = false
	if failed == "" {
		gInstall.status = "ok"
		gInstall.detail = "全部完成"
	} else {
		gInstall.status = "fail"
		gInstall.err = "步骤 " + failed + " 失败"
	}
	gInstall.mu.Unlock()

	if failed == "" {
		// 装好了：重启网关并让主管接管
		go d.sup.Reconfigure(d.cfg)
	}
}

// runInstallNative 用核心提供的 bootstrap_windows.ps1 准备原生解释器与中性档案。
// 只调用 PowerShell 脚本本身；不把任何 Linux shell 命令交给 cmd/PowerShell。
func (d *Desktop) runInstallNative() {
	fail := func(step, detail string) {
		gInstall.set(step, "fail", detail)
		gInstall.mu.Lock()
		gInstall.running = false
		gInstall.status = "fail"
		gInstall.err = "步骤 " + step + " 失败"
		gInstall.mu.Unlock()
	}

	script := nativeBootstrapScriptFor(d.cfg.Root)
	if st, err := os.Stat(script); err != nil || st.IsDir() {
		fail("source", "找不到 bootstrap_windows.ps1："+script+"（原生后端尚未提供）")
		return
	}
	ps, err := exec.LookPath("powershell.exe")
	if err != nil {
		ps, err = exec.LookPath("pwsh.exe")
	}
	if err != nil || ps == "" {
		fail("source", "找不到 PowerShell（powershell.exe / pwsh.exe）")
		return
	}

	gInstall.set("source", "running", "准备原生解释器与配置…")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ps, nativeBootstrapArgs(script, d.cfg.Profile)...)
	cmd.Dir = nativeRootDir(d.cfg.Root)
	cmd.Env = nativeEnv(d.cfg, map[string]string{
		"NYAIRO_ROOT":     nativeRootDir(d.cfg.Root),
		"NYAIRO_PROFILE":  filepath.Clean(strings.TrimSpace(d.cfg.Profile)),
		"NYAIRO_API_PORT": itoa(d.cfg.Port),
	})
	hideWindow(cmd)
	out, runErr := cmd.CombinedOutput()
	text := cleanNativeOutput(out)
	if runErr != nil || ctx.Err() == context.DeadlineExceeded {
		reason := firstLineOr(text, shortErr(runErr))
		if ctx.Err() == context.DeadlineExceeded {
			reason = "准备超时（15 分钟）"
		}
		fail("source", reason)
		return
	}

	// 这一步脚本一次完成解释器/依赖/档案/绑定；逐项标记为完成，保持界面进度语义不变。
	for _, step := range []string{"source", "deps", "profile", "binding"} {
		gInstall.set(step, "ok", "由 bootstrap_windows.ps1 完成")
	}

	gInstall.set("start", "running", "启动原生网关…")
	if d.sup != nil {
		d.sup.Reconfigure(d.cfg)
	}
	ready := false
	for i := 0; i < 120; i++ {
		if portOpen(d.cfg.Port) {
			ready = true
			break
		}
		time.Sleep(750 * time.Millisecond)
	}
	if !ready {
		fail("start", "端口 "+itoa(d.cfg.Port)+" 未就绪")
		return
	}
	gInstall.set("start", "ok", "原生网关已就绪")

	gInstall.set("verify", "running", "检查档案…")
	if _, err := os.Stat(filepath.Join(filepath.Clean(strings.TrimSpace(d.cfg.Profile)), "chiyo", "config.json")); err != nil {
		fail("verify", "档案配置不存在")
		return
	}
	gInstall.set("verify", "ok", "完成")

	gInstall.mu.Lock()
	gInstall.running = false
	gInstall.status = "ok"
	gInstall.detail = "全部完成"
	gInstall.mu.Unlock()
}

func runBootstrapStep(distro, script, step string, env map[string]string) (string, error) {
	var b strings.Builder
	b.WriteString("export ")
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j-1] > keys[j]; j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
		}
	}
	for i, k := range keys {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(k + "=" + shellQuote(env[k]))
	}
	b.WriteString("\n")
	b.WriteString("bash " + shellQuote(wslPath(script)) + " " + step + "\n")

	return runBash(distro, b.String(), 15*time.Minute)
}

func firstLineOr(s, fallback string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(line), &doc) == nil {
			if d, ok := doc["detail"].(string); ok && d != "" {
				return d
			}
		}
		if len(line) > 160 {
			line = line[:160]
		}
		return line
	}
	return fallback
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// handleInstallState 让界面轮询进度。
func (d *Desktop) handleInstallState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, gInstall.snapshot())
}
