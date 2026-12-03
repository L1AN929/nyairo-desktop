package main

// 实验性「Windows 原生后台」支路。
//
// 默认仍是 WSL（Config.Runtime 为空/"wsl"），这条支路只在用户显式选择时启用：
//   · config.json 里 runtime = "native"
//   · 环境变量 NYAIRO_RUNTIME=native
//   · 命令行 --native-backend/--native-root + --native-profile（仅本次运行）
//
// 原生模式下 Config.Root / Profile / DayRoot 都是 Windows 本机绝对路径，
// 解释器固定为 <后端根>\vendor\hermes\.venv\Scripts\python.exe，
// 网关通过 <后端根>\scripts\windows_runtime.py gateway --profile <profile> 前台启动。
// 所有进程调用都直接用 exec，不经 wsl.exe / bash / cmd / PowerShell 拼 Linux 命令。
//
// 关键约束：已有的 WSL 配置解析、设置、升级与数据保留不受影响；
// 这里只新增分支，不改任何既有 WSL 路径的默认行为。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const nativeRuntimeName = "native"

// 仅本次实验入口使用的命令行覆盖值（main.go 负责解析）。
var (
	gNativeCLIRoot    string
	gNativeCLIProfile string
	gNativeCLIFlag    bool
)

func (c Config) isNative() bool {
	return strings.EqualFold(strings.TrimSpace(c.Runtime), nativeRuntimeName)
}

func nativeCLIProvided() bool {
	return gNativeCLIFlag ||
		strings.TrimSpace(gNativeCLIRoot) != "" ||
		strings.TrimSpace(gNativeCLIProfile) != ""
}

// nativeRequested 判断本次运行是否走原生支路。只认显式选择，绝不根据路径形状猜。
func nativeRequested(cfg Config) bool {
	if nativeCLIProvided() {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Runtime), nativeRuntimeName) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(os.Getenv("NYAIRO_RUNTIME")), nativeRuntimeName)
}

func nativeRootDir(root string) string {
	return filepath.Clean(strings.TrimSpace(root))
}

func nativePythonPathFor(root string) string {
	return filepath.Join(nativeRootDir(root), "vendor", "hermes", ".venv", "Scripts", "python.exe")
}

func nativeGatewayEntryFor(root string) string {
	return filepath.Join(nativeRootDir(root), "scripts", "windows_runtime.py")
}

func nativeBootstrapScriptFor(root string) string {
	return filepath.Join(nativeRootDir(root), "scripts", "bootstrap_windows.ps1")
}

// nativePythonExe 返回并校验原生解释器路径。文件不存在时给出可读错误，
// 让界面/日志能直接看出缺的是后端材料，而不是只报一个 exit status。
func (c Config) nativePythonExe() (string, error) {
	if !c.isNative() {
		return "", errors.New("当前不是原生后台模式")
	}
	root := strings.TrimSpace(c.Root)
	if err := validateNativePath("后端根", root); err != nil {
		return "", err
	}
	p := nativePythonPathFor(root)
	st, err := os.Stat(p)
	if err != nil || st == nil || st.IsDir() {
		return "", fmt.Errorf("原生解释器不存在：%s", p)
	}
	return p, nil
}

func (c Config) nativeGatewayEntry() (string, error) {
	root := strings.TrimSpace(c.Root)
	if err := validateNativePath("后端根", root); err != nil {
		return "", err
	}
	p := nativeGatewayEntryFor(root)
	st, err := os.Stat(p)
	if err != nil || st == nil || st.IsDir() {
		return "", fmt.Errorf("原生网关入口不存在：%s", p)
	}
	return p, nil
}

// validateNativePath 只接受本机盘符绝对路径（如 C:\Users\...）。
// 拒绝相对路径、UNC（\\server\share）与带 ".." 的路径，避免把后台指到别处。
func validateNativePath(label, p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return fmt.Errorf("%s不能为空", label)
	}
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("%s包含非法字符", label)
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return fmt.Errorf("%s必须是本机绝对路径，不支持 UNC：%s", label, p)
	}
	if filepath.VolumeName(p) == "" || !filepath.IsAbs(p) {
		return fmt.Errorf("%s必须是 Windows 绝对路径（如 C:\\nyairo-backend）：%s", label, p)
	}
	// 在原始串上检查，不要先 Clean —— Clean 会把 ".." 解析掉，反而漏检。
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' }) {
		if seg == ".." {
			return fmt.Errorf("%s不能包含 ..：%s", label, p)
		}
	}
	return nil
}

func isWindowsAbsPath(p string) bool {
	p = strings.TrimSpace(p)
	return p != "" && validateNativePath("路径", p) == nil
}

func nativeDefaultDayRoot(profile string) string {
	profile = strings.TrimSpace(profile)
	if profile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Clean(profile)), ".nyairo-day")
}

// applyNativeDefaults 把配置补齐成可用的原生形态。不会覆盖显式 NYAIRO_DAY_ROOT。
func applyNativeDefaults(cfg Config) Config {
	cfg.Runtime = nativeRuntimeName
	if r := strings.TrimSpace(gNativeCLIRoot); r != "" {
		cfg.Root = filepath.Clean(r)
	}
	if p := strings.TrimSpace(gNativeCLIProfile); p != "" {
		cfg.Profile = filepath.Clean(p)
	}
	// 原生模式不使用 WSL 发行版；留着只会在诊断里误导。
	cfg.Distro = ""
	if envDay := strings.TrimSpace(os.Getenv("NYAIRO_DAY_ROOT")); envDay != "" {
		cfg.DayRoot = envDay
	} else if nativeCLIProvided() || !isWindowsAbsPath(cfg.DayRoot) {
		// CLI 实验入口使用临时 profile：day 实例也跟着放到 profile 同级，避免碰真实档案。
		if d := nativeDefaultDayRoot(cfg.Profile); d != "" {
			cfg.DayRoot = d
		}
	}
	if cfg.DayPort <= 0 {
		cfg.DayPort = 3831
	}
	if cfg.EditorPort <= 0 {
		cfg.EditorPort = 8766
	}
	return cfg
}

// ── 环境变量 ────────────────────────────────────────────────────

// setEnvValue 以 Windows 语义（键名不区分大小写）替换/追加一个环境变量。
func setEnvValue(env []string, key, value string) []string {
	prefix := strings.ToUpper(key) + "="
	for i, kv := range env {
		up := strings.ToUpper(kv)
		if strings.HasPrefix(up, prefix) {
			env[i] = key + "=" + value
			return env
		}
	}
	return append(env, key+"="+value)
}

// nativeEnv 是查询/日服务/gateway 共用的基础环境：固定当前用户路径，不再交给 WSL。
func nativeEnv(cfg Config, extra map[string]string) []string {
	env := os.Environ()
	env = setEnvValue(env, "PYTHONPATH", nativeRootDir(cfg.Root))
	env = setEnvValue(env, "HERMES_HOME", filepath.Clean(strings.TrimSpace(cfg.Profile)))
	// Windows 环境变量键名不区分大小写，只设一份即可；Python 侧按大小写都能读到。
	env = setEnvValue(env, "NO_PROXY", "127.0.0.1,localhost,::1")
	env = setEnvValue(env, "PYTHONUTF8", "1")
	env = setEnvValue(env, "PYTHONIOENCODING", "utf-8")
	for k, v := range extra {
		env = setEnvValue(env, k, v)
	}
	return env
}

// nativeGatewayEnv 在基础环境上带上桌面当前使用的端口与密钥，
// 让 windows_runtime.py 启动的 Hermes 网关继续监听同一端口、用同一密钥鉴权。
func nativeGatewayEnv(cfg Config) ([]string, error) {
	extra := map[string]string{
		"NYAIRO_ROOT":     nativeRootDir(cfg.Root),
		"NYAIRO_PROFILE":  filepath.Clean(strings.TrimSpace(cfg.Profile)),
		"NYAIRO_API_PORT": itoa(cfg.Port),
	}
	if cfg.Port > 0 {
		extra["API_SERVER_PORT"] = itoa(cfg.Port)
	}
	key, err := cfg.APIKey()
	if err != nil {
		return nil, err
	}
	if key != "" {
		extra["API_SERVER_KEY"] = key
	}
	return nativeEnv(cfg, extra), nil
}

// ── 启动命令组装（供执行与单测共用）────────────────────────────

type nativeLaunchSpec struct {
	Exe  string
	Args []string
	Dir  string
}

func nativePythonSpec(cfg Config, args []string) (nativeLaunchSpec, error) {
	py, err := cfg.nativePythonExe()
	if err != nil {
		return nativeLaunchSpec{}, err
	}
	return nativeLaunchSpec{Exe: py, Args: append([]string(nil), args...), Dir: nativeRootDir(cfg.Root)}, nil
}

func nativeGatewaySpec(cfg Config) (nativeLaunchSpec, error) {
	entry, err := cfg.nativeGatewayEntry()
	if err != nil {
		return nativeLaunchSpec{}, err
	}
	py, err := cfg.nativePythonExe()
	if err != nil {
		return nativeLaunchSpec{}, err
	}
	profile := filepath.Clean(strings.TrimSpace(cfg.Profile))
	if err := validateNativePath("档案目录", profile); err != nil {
		return nativeLaunchSpec{}, err
	}
	return nativeLaunchSpec{
		Exe:  py,
		Args: []string{entry, "gateway", "--profile", profile},
		Dir:  nativeRootDir(cfg.Root),
	}, nil
}

func nativeBootstrapArgs(script, profile string) []string {
	return []string{
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-File", script,
		"-Profile", profile,
	}
}

// ── 执行 ────────────────────────────────────────────────────────

func newNativePythonCmd(ctx context.Context, cfg Config, args []string, extra map[string]string) (*exec.Cmd, error) {
	py, err := cfg.nativePythonExe()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, py, args...)
	cmd.Dir = nativeRootDir(cfg.Root)
	cmd.Env = nativeEnv(cfg, extra)
	cmd.WaitDelay = 500 * time.Millisecond
	hideWindow(cmd)
	return cmd, nil
}

func cleanNativeOutput(out []byte) string {
	s := strings.ReplaceAll(string(out), "\x00", "")
	return strings.TrimSpace(s)
}

// runNativePython 直接在原生解释器里跑一段脚本/入口，工作目录与环境固定在后端根。
func runNativePython(cfg Config, args []string, timeout time.Duration, extra map[string]string) (string, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd, err := newNativePythonCmd(ctx, cfg, args, extra)
	if err != nil {
		return "", err
	}
	out, runErr := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return "", errors.New("TIMEOUT")
	}
	text := cleanNativeOutput(out)
	if runErr != nil {
		if text != "" {
			if rs := []rune(text); len(rs) > 400 {
				text = string(rs[:400]) + "…"
			}
			return "", errors.New(text)
		}
		return "", runErr
	}
	return text, nil
}

// runNativePythonBounded 与 runNativePython 相同的直接 argv 调用，但：(1) 在
// 超时或调用方请求中止时终止**整个子进程树**，而不是只杀直接子进程；(2) 每
// 200ms 观察一次 abort，使关窗不必等完整段启动预算。
//
// 首次 Day prepare 会 detach Supply/World 子进程。exec.CommandContext 只终止
// 直接子进程，孤儿会占住新实例目录，让下一次启动无法重试（ROOT_NOT_EMPTY）；
// taskkill /T 把这次启动连同它已经拉起的 owner 一起收掉，退出不留孤儿。
func runNativePythonBounded(cfg Config, args []string, timeout time.Duration,
	extra map[string]string, abort func() bool) (string, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd, err := newNativePythonCmd(ctx, cfg, args, extra)
	if err != nil {
		return "", err
	}
	// CommandContext 默认在 ctx 到期时只杀直接子进程；这里由本函数先按进程树
	// 回收，不能让 exec 抢先杀掉父进程、把已 detach 的孙进程留成孤儿。
	cmd.Cancel = func() error { return nil }
	cmd.WaitDelay = 0
	var buf bytes.Buffer
	// 同一个 writer：os/exec 只起一个复制协程，CombinedOutput 的语义不变。
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		return "", err
	}
	pid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	terminate := func(reason string) (string, error) {
		nativeKillProcessTree(pid)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			// taskkill 已返回却仍未 Wait 到：不再无限等待退出流程。
		}
		return "", errors.New(reason)
	}

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case runErr := <-done:
			text := cleanNativeOutput(buf.Bytes())
			if ctx.Err() == context.DeadlineExceeded {
				return "", errors.New("TIMEOUT")
			}
			if runErr != nil {
				if text != "" {
					if rs := []rune(text); len(rs) > 400 {
						text = string(rs[:400]) + "…"
					}
					return "", errors.New(text)
				}
				return "", runErr
			}
			return text, nil
		case <-ctx.Done():
			return terminate("TIMEOUT")
		case <-ticker.C:
			if abort != nil && abort() {
				return terminate("ABORTED")
			}
		}
	}
}

// ── 进程记录 ────────────────────────────────────────────────────

type nativePidRecord struct {
	PID    int    `json:"pid"`
	Python string `json:"python"`
}

func nativePidRecordPath(logDir string) string {
	return filepath.Join(logDir, "gateway-native.pid")
}

func writeNativePidRecord(logDir string, rec nativePidRecord) {
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	_ = os.MkdirAll(logDir, 0o700)
	_ = os.WriteFile(nativePidRecordPath(logDir), raw, 0o600)
}

func readNativePidRecord(logDir string) (nativePidRecord, bool) {
	var rec nativePidRecord
	b, err := os.ReadFile(nativePidRecordPath(logDir))
	if err != nil {
		return rec, false
	}
	if json.Unmarshal(b, &rec) != nil || rec.PID <= 0 || rec.Python == "" {
		return nativePidRecord{}, false
	}
	return rec, true
}

func removeNativePidRecord(logDir string) {
	_ = os.Remove(nativePidRecordPath(logDir))
}

// reapNativeGatewayRecord 只清理自己记录在案、且进程映像仍是那个解释器的进程。
// 测试与卸载收尾共用；绝不按名字扫描或杀别人的进程。
func reapNativeGatewayRecord(logDir string) {
	rec, ok := readNativePidRecord(logDir)
	if !ok {
		return
	}
	defer removeNativePidRecord(logDir)
	if nativeProcessMatchesImage(rec.PID, rec.Python) {
		nativeKillProcessTree(rec.PID)
	}
}

// ── Day 生命周期所有权 ──────────────────────────────────────────
//
// nyairo_day.py start 会在后台 detach 一个 serve 子进程，然后把 pid + stop_nonce
// 写进 <day_root>/run/nyairo-day.json；serve 自己就绪时再把同一代身份写进
// nyairo-day.ready.json。stop 只在 record 与 ready 身份一致时才接受停止请求
// （STOP_REFUSED 是核心的既有边界）。
//
// 桌面若在 start 尚未落盘 ready 时关窗，直接调用 stop 会被拒绝，从而漏掉刚起的
// Day。这里用一把锁把本进程发起的 start 与退出时的 stop 串起来，并在 stop 前
// 等核心的身份落盘；同时只停止“本进程确实发起过 start”的 Day，外部已拥有的同根
// 服务一律不动。
var (
	nativeDayMu      sync.Mutex
	nativeDayOwned   bool
	nativeDayOwnRoot string
)

func nativeRootEqual(a, b string) bool {
	return strings.EqualFold(
		filepath.Clean(strings.TrimSpace(a)),
		filepath.Clean(strings.TrimSpace(b)))
}

// nativeDayIdentity 镜像核心 run/ 下的启动身份文件。record 用 stop_nonce，
// ready 用 nonce；两者必须指向同一代进程。
type nativeDayIdentity struct {
	PID       int    `json:"pid"`
	StopNonce string `json:"stop_nonce"`
	Nonce     string `json:"nonce"`
	Root      string `json:"root"`
}

func nativeDayRecordPath(dayRoot string) string {
	return filepath.Join(filepath.Clean(strings.TrimSpace(dayRoot)), "run", "nyairo-day.json")
}

func nativeDayReadyPath(dayRoot string) string {
	return filepath.Join(filepath.Clean(strings.TrimSpace(dayRoot)), "run", "nyairo-day.ready.json")
}

func readNativeDayIdentity(path string) (nativeDayIdentity, bool) {
	var id nativeDayIdentity
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &id) != nil || id.PID <= 0 {
		return nativeDayIdentity{}, false
	}
	return id, true
}

// nativeDayReadyOwned 用核心写下的 record(pid, stop_nonce) 与 serve 自己写的
// ready(pid, nonce) 核对是否是同一代。只有两者一致，stop 才会被核心接受。
func nativeDayReadyOwned(dayRoot string) bool {
	rec, ok := readNativeDayIdentity(nativeDayRecordPath(dayRoot))
	if !ok || rec.StopNonce == "" {
		return false
	}
	ready, ok := readNativeDayIdentity(nativeDayReadyPath(dayRoot))
	if !ok {
		return false
	}
	return rec.PID == ready.PID && rec.StopNonce == ready.Nonce
}

// waitNativeDayReady 等核心把 serve 的 ready 身份写完。start 返回时端口可能已经
// 应答、但 on_ready 的写盘还差一拍；这正是“刚监听就关窗”要覆盖的窗口。
func waitNativeDayReady(dayRoot string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if nativeDayReadyOwned(dayRoot) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// nativeDayRecordAlive 报告核心是否已写下一个属于本 DayRoot 且进程仍活着的 serve
// 记录。仅用于 start 超时/失败后认领“已经 detach 出去”的子进程，避免漏回收。
//
// 这里核对 record 里的 root 而不是进程映像：Windows 的 venv python.exe 是启动器，
// 真正运行的 serve 映像可能是基础解释器路径，按 venv 路径比对会永远失败。
func nativeDayRecordAlive(cfg Config) bool {
	rec, ok := readNativeDayIdentity(nativeDayRecordPath(cfg.DayRoot))
	if !ok || (rec.Root != "" && !nativeRootEqual(rec.Root, cfg.DayRoot)) {
		return false
	}
	return nativeProcessImage(rec.PID) != ""
}

// nativeDayLiveIdentity 返回核心当前记录的、同一代且进程仍活着的 Day 身份。
// start 前先取一次，用来区分“本入口真正拉起的 Day”与“启动前已由外部入口拥有、
// 核心 start 只会返回 already running 的同根服务”。
func nativeDayLiveIdentity(cfg Config) (nativeDayIdentity, bool) {
	rec, ok := readNativeDayIdentity(nativeDayRecordPath(cfg.DayRoot))
	if !ok || !nativeDayReadyOwned(cfg.DayRoot) {
		return nativeDayIdentity{}, false
	}
	// record 必须指向本目录，且该 PID 仍是一个可查询的活进程。停止动作本身仍交给
	// 核心按同一 record/ready 身份完成，这里只用于判断“启动前是否已有外部服务”。
	if rec.Root != "" && !nativeRootEqual(rec.Root, cfg.DayRoot) {
		return nativeDayIdentity{}, false
	}
	if nativeProcessImage(rec.PID) == "" {
		return nativeDayIdentity{}, false
	}
	return rec, true
}

func nativeSameDayGeneration(a, b nativeDayIdentity) bool {
	return a.PID == b.PID && a.StopNonce != "" && a.StopNonce == b.StopNonce
}

func markNativeDayOwned(cfg Config) {
	nativeDayOwned = true
	nativeDayOwnRoot = filepath.Clean(strings.TrimSpace(cfg.DayRoot))
}

func clearNativeDayOwned() {
	nativeDayOwned = false
	nativeDayOwnRoot = ""
}

func nativeDayOwnedFor(cfg Config) bool {
	return nativeDayOwned && nativeRootEqual(nativeDayOwnRoot, cfg.DayRoot)
}
