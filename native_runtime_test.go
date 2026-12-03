package main

// 原生后台支路的单元测试。
//
// 这些测试只碰临时目录里的假后端（空解释器/入口文件），绝不执行真实 Python、
// 不调用 wsl.exe、不读取当前用户档案或任何密钥；只验证命令组装、路径判断与
// 进程记录的安全边界。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withNativeCLI 临时设置“仅本次实验”的命令行覆盖值，测试结束自动还原。
func withNativeCLI(t *testing.T, root, profile string, flag bool) {
	t.Helper()
	oldRoot, oldProfile, oldFlag := gNativeCLIRoot, gNativeCLIProfile, gNativeCLIFlag
	gNativeCLIRoot, gNativeCLIProfile, gNativeCLIFlag = root, profile, flag
	t.Cleanup(func() {
		gNativeCLIRoot, gNativeCLIProfile, gNativeCLIFlag = oldRoot, oldProfile, oldFlag
	})
}

// makeNativeBackend 在带空格与中文的临时目录里铺一个“形状正确”的后端。
func makeNativeBackend(t *testing.T) (root, profile string) {
	t.Helper()
	base := filepath.Join(t.TempDir(), "后端 根 with space")
	root = filepath.Join(base, "backend root")
	profile = filepath.Join(base, "档案 dir")
	mustWrite := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	mustWrite(nativePythonPathFor(root))
	mustWrite(nativeGatewayEntryFor(root))
	mustWrite(filepath.Join(profile, "chiyo", "config.json"))
	return root, profile
}

func TestNativePathsWithSpacesAndChinese(t *testing.T) {
	withNativeCLI(t, "", "", false)
	root, profile := makeNativeBackend(t)
	cfg := Config{Runtime: "native", Root: root, Profile: profile, DayRoot: filepath.Join(profile, "day")}

	py, err := cfg.nativePythonExe()
	if err != nil {
		t.Fatalf("nativePythonExe: %v", err)
	}
	if want := filepath.Join(root, "vendor", "hermes", ".venv", "Scripts", "python.exe"); py != want {
		t.Fatalf("python path = %q, want %q", py, want)
	}
	if _, err := cfg.nativeGatewayEntry(); err != nil {
		t.Fatalf("nativeGatewayEntry: %v", err)
	}
	if !nativeInstalled(cfg) {
		t.Fatalf("nativeInstalled = false, want true for complete fake backend")
	}
	// 档案路径是 Windows 绝对路径时，uncProfile 必须直接返回本地路径而不是 UNC。
	if got, want := cfg.uncProfile(), filepath.Clean(profile); got != want {
		t.Fatalf("uncProfile = %q, want %q", got, want)
	}

	// 删掉网关入口后，就绪判断必须明确变为 false。
	if err := os.Remove(nativeGatewayEntryFor(root)); err != nil {
		t.Fatalf("remove gateway entry: %v", err)
	}
	if nativeInstalled(cfg) {
		t.Fatalf("nativeInstalled = true after gateway entry removed")
	}

	// 路径校验：相对路径、POSIX、UNC 与 .. 一律拒绝。
	for _, bad := range []string{"", "relative/path", "/root/.nyairo", `\\wsl.localhost\Ubuntu\root`, `C:\a\..\b`} {
		if err := validateNativePath("后端根", bad); err == nil {
			t.Fatalf("validateNativePath(%q) = nil, want error", bad)
		}
	}
	if !isWindowsAbsPath(root) {
		t.Fatalf("isWindowsAbsPath(%q) = false", root)
	}
}

func TestNativeGatewaySpecAndBootstrapArgs(t *testing.T) {
	withNativeCLI(t, "", "", false)
	root, profile := makeNativeBackend(t)
	cfg := Config{Runtime: "native", Root: root, Profile: profile}

	spec, err := nativeGatewaySpec(cfg)
	if err != nil {
		t.Fatalf("nativeGatewaySpec: %v", err)
	}
	if spec.Exe != nativePythonPathFor(root) {
		t.Fatalf("spec.Exe = %q", spec.Exe)
	}
	if spec.Dir != filepath.Clean(root) {
		t.Fatalf("spec.Dir = %q", spec.Dir)
	}
	wantArgs := []string{nativeGatewayEntryFor(root), "gateway", "--profile", filepath.Clean(profile)}
	if len(spec.Args) != len(wantArgs) {
		t.Fatalf("spec.Args = %#v, want %#v", spec.Args, wantArgs)
	}
	for i := range wantArgs {
		if spec.Args[i] != wantArgs[i] {
			t.Fatalf("spec.Args[%d] = %q, want %q", i, spec.Args[i], wantArgs[i])
		}
	}

	// 查询入口走同一解释器，argv 原样传入，不经过任何 shell 拼接。
	pspec, err := nativePythonSpec(cfg, []string{"-B", "-c", "print(1)"})
	if err != nil {
		t.Fatalf("nativePythonSpec: %v", err)
	}
	if pspec.Exe != spec.Exe || pspec.Dir != spec.Dir || strings.Join(pspec.Args, "|") != "-B|-c|print(1)" {
		t.Fatalf("unexpected python spec: %#v", pspec)
	}

	wantBoot := []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File",
		nativeBootstrapScriptFor(root), "-Profile", filepath.Clean(profile)}
	gotBoot := nativeBootstrapArgs(nativeBootstrapScriptFor(root), profile)
	if strings.Join(gotBoot, "|") != strings.Join(wantBoot, "|") {
		t.Fatalf("nativeBootstrapArgs = %#v, want %#v", gotBoot, wantBoot)
	}

	cmd, err := newNativePythonCmd(context.Background(), cfg, []string{"-c", "print(1)"},
		map[string]string{"NYAIRO_TEST_EXTRA": "yes"})
	if err != nil {
		t.Fatalf("newNativePythonCmd: %v", err)
	}
	if cmd.Dir != spec.Dir {
		t.Fatalf("cmd.Dir = %q, want %q", cmd.Dir, spec.Dir)
	}
	envText := strings.Join(cmd.Env, "\n")
	for _, want := range []string{
		"PYTHONPATH=" + filepath.Clean(root),
		"HERMES_HOME=" + filepath.Clean(profile),
		"NYAIRO_TEST_EXTRA=yes",
	} {
		if !strings.Contains(envText, want) {
			t.Fatalf("cmd.Env missing %q", want)
		}
	}
}

func TestNativeGatewayEnvUsesProfileKey(t *testing.T) {
	withNativeCLI(t, "", "", false)
	root, profile := makeNativeBackend(t)
	const fakeKey = "native-test-key-not-real"
	if err := os.WriteFile(filepath.Join(profile, ".env"), []byte("\nAPI_SERVER_KEY="+fakeKey+"\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	cfg := Config{Runtime: "native", Root: root, Profile: profile, Port: 8642}

	env, err := nativeGatewayEnv(cfg)
	if err != nil {
		t.Fatalf("nativeGatewayEnv: %v", err)
	}
	text := "\n" + strings.Join(env, "\n") + "\n"
	for _, want := range []string{
		"\nAPI_SERVER_KEY=" + fakeKey + "\n",
		"\nAPI_SERVER_PORT=8642\n",
		"\nNYAIRO_API_PORT=8642\n",
		"\nNYAIRO_ROOT=" + filepath.Clean(root) + "\n",
		"\nNYAIRO_PROFILE=" + filepath.Clean(profile) + "\n",
		"\nNO_PROXY=127.0.0.1,localhost,::1\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("env missing %q", strings.Trim(want, "\n"))
		}
	}

	// setEnvValue 必须按 Windows 语义（键名不区分大小写）替换，而不是重复追加。
	env2 := setEnvValue([]string{"PATH=C:\\x", "api_server_key=old"}, "API_SERVER_KEY", "new")
	hits := 0
	for _, kv := range env2 {
		if strings.HasPrefix(strings.ToUpper(kv), "API_SERVER_KEY=") {
			hits++
			if kv != "API_SERVER_KEY=new" {
				t.Fatalf("unexpected replaced value: %q", kv)
			}
		}
	}
	if hits != 1 {
		t.Fatalf("API_SERVER_KEY appears %d times, want 1", hits)
	}
}

func TestNativeConfigCLIOneShotNotPersisted(t *testing.T) {
	lad := t.TempDir()
	t.Setenv("LOCALAPPDATA", lad)
	t.Setenv("NYAIRO_RUNTIME", "")
	t.Setenv("NYAIRO_ROOT", "")
	t.Setenv("NYAIRO_PROFILE", "")
	t.Setenv("NYAIRO_DAY_ROOT", "")

	root, profile := makeNativeBackend(t)
	withNativeCLI(t, root, profile, true)

	cfg := loadConfig()
	if !cfg.isNative() {
		t.Fatalf("loadConfig did not select native runtime")
	}
	if cfg.Root != filepath.Clean(root) || cfg.Profile != filepath.Clean(profile) {
		t.Fatalf("CLI override not applied: root=%q profile=%q", cfg.Root, cfg.Profile)
	}
	if cfg.Distro != "" {
		t.Fatalf("native config kept WSL distro %q", cfg.Distro)
	}
	if want := filepath.Join(filepath.Dir(filepath.Clean(profile)), ".nyairo-day"); cfg.DayRoot != want {
		t.Fatalf("DayRoot = %q, want %q", cfg.DayRoot, want)
	}
	// 临时后端根/档案只对本次进程有效，绝不能落进用户的 config.json。
	if _, err := os.Stat(filepath.Join(appDataDir(), "config.json")); !os.IsNotExist(err) {
		t.Fatalf("CLI-only native run persisted config.json (err=%v)", err)
	}
}

func TestNativeConfigPersistsWindowsPaths(t *testing.T) {
	lad := t.TempDir()
	t.Setenv("LOCALAPPDATA", lad)
	t.Setenv("NYAIRO_RUNTIME", "")
	t.Setenv("NYAIRO_ROOT", "")
	t.Setenv("NYAIRO_PROFILE", "")
	t.Setenv("NYAIRO_DAY_ROOT", "")
	withNativeCLI(t, "", "", false)

	root, profile := makeNativeBackend(t)
	dayRoot := filepath.Join(filepath.Dir(profile), "day 档案")
	dir := appDataDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir appdata: %v", err)
	}
	raw := `{"distro":"Ubuntu","root":` + jsonString(root) + `,"profile":` + jsonString(profile) +
		`,"port":8642,"day_root":` + jsonString(dayRoot) + `,"day_port":3831,"editor_port":8766,` +
		`"close_to_tray":true,"auto_start_gateway":true,"runtime":"native"}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}

	cfg := loadConfig()
	if !cfg.isNative() || cfg.Root != filepath.Clean(root) || cfg.Profile != filepath.Clean(profile) || cfg.DayRoot != filepath.Clean(dayRoot) {
		t.Fatalf("native config not preserved: %#v", cfg)
	}
	// 已落盘的原生配置不应被 WSL 的默认路径迁移改写。
	out, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if !strings.Contains(string(out), `"runtime":"native"`) || !strings.Contains(string(out), "backend root") {
		t.Fatalf("persisted config lacks native paths: %s", out)
	}
}

func TestWSLDefaultConfigStaysNonNative(t *testing.T) {
	t.Setenv("NYAIRO_RUNTIME", "")
	withNativeCLI(t, "", "", false)

	def := defaultConfig()
	if def.isNative() || nativeRequested(def) {
		t.Fatalf("default config incorrectly treated as native")
	}
	// WSL 路径映射必须保持原样：POSIX 路径 -> \\wsl.localhost\<distro>\...
	cfg := Config{Distro: "Ubuntu", Root: "/root/nyairo-v051", Profile: "/root/.nyairo-rc1"}
	if got := cfg.uncProfile(); !strings.HasPrefix(got, `\\wsl.localhost\Ubuntu\`) {
		t.Fatalf("WSL uncProfile changed: %q", got)
	}
	if isWindowsAbsPath(cfg.Root) {
		t.Fatalf("POSIX path %q treated as Windows absolute", cfg.Root)
	}
}

func TestNativeSupervisorFailsWhenGatewayMissing(t *testing.T) {
	withNativeCLI(t, "", "", false)
	root, profile := makeNativeBackend(t)
	if err := os.Remove(nativeGatewayEntryFor(root)); err != nil {
		t.Fatalf("remove gateway entry: %v", err)
	}
	logDir := t.TempDir()
	cfg := Config{Runtime: "native", Root: root, Profile: profile, Port: 8642}
	sv := NewSupervisor(cfg, logDir)

	if ran := sv.runNativeOnce(1); ran != 0 {
		t.Fatalf("runNativeOnce = %d, want 0 on missing gateway entry", ran)
	}
	snap := sv.Snapshot()
	if len(snap.Services) == 0 {
		t.Fatalf("no service status reported")
	}
	st := snap.Services[0]
	if st.Status != "failed" || !strings.Contains(st.LastError, "NATIVE_RUNTIME_MISMATCH") {
		t.Fatalf("status=%q lastError=%q, want failed/NATIVE_RUNTIME_MISMATCH", st.Status, st.LastError)
	}
}

func TestNativeResidualProcessIgnoresUnrelatedPid(t *testing.T) {
	withNativeCLI(t, "", "", false)
	root, profile := makeNativeBackend(t)
	logDir := t.TempDir()
	cfg := Config{Runtime: "native", Root: root, Profile: profile, Port: 8642}

	// 先确认能读到自己的映像，保证下面的“不匹配”判断是真在比较路径。
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if !nativeProcessMatchesImage(os.Getpid(), self) {
		t.Fatalf("nativeProcessMatchesImage self = false")
	}
	if nativeProcessMatchesImage(os.Getpid(), filepath.Join(root, "not-python.exe")) {
		t.Fatalf("nativeProcessMatchesImage matched a foreign image")
	}

	// pid 记录指向当前测试进程、但映像不是后端解释器：必须判定为“不是己方网关”，
	// 既不返回残留，也绝不调用 taskkill 杀自己。
	writeNativePidRecord(logDir, nativePidRecord{PID: os.Getpid(), Python: filepath.Join(root, "not-python.exe")})
	sv := NewSupervisor(cfg, logDir)
	if got := sv.residualProcesses(); len(got) != 0 {
		t.Fatalf("residualProcesses = %v, want none", got)
	}
	if _, ok := readNativePidRecord(logDir); ok {
		t.Fatalf("mismatched pid record was not removed")
	}
}

// 原生模式下，Config.Paths() 生成的 Paths 必须把 Runtime 一起带过去。
// 否则 /api/snapshot、/api/history、/api/evidence 这类查询会用一份
// Runtime 为空的 Config 走 pyExec，把原生 sidecar 停掉并回落到 wsl.exe。
func TestNativePathsKeepRuntimeForQueryWorker(t *testing.T) {
	cfg := Config{Runtime: "native", Root: `C:\nyairo\backend`, Profile: `C:\nyairo\profile`, Port: 28642}
	p := cfg.Paths()
	if p.Runtime != "native" {
		t.Fatalf("Paths.Runtime = %q, want native", p.Runtime)
	}
	rt := p.asConfig()
	if !rt.isNative() {
		t.Fatalf("Paths.asConfig().isNative() = false, want true")
	}
	if rt.Root != cfg.Root || rt.Profile != cfg.Profile || rt.Port != cfg.Port || rt.Distro != cfg.Distro {
		t.Fatalf("Paths.asConfig() lost fields: %+v", rt)
	}

	// 默认 WSL 配置保持原行为：Runtime 为空，不能误判成原生。
	wsl := Config{Distro: "Ubuntu", Root: "/root/nyairo-v051", Profile: "/root/.nyairo-rc1"}
	if wsl.Paths().asConfig().isNative() {
		t.Fatalf("WSL Paths.asConfig().isNative() = true, want false")
	}
}

// 原生模式下 /api/env 不能去探测 WSL。
// 这里若能返回 current_ok=true 且不带错误，就说明 detectWSLEnv 走了原生短路，
// 没有调用 listDistros()（否则本机没装 WSL 时会返回 "调用 wsl.exe 失败"）。
func TestNativeDetectWSLEnvDoesNotProbe(t *testing.T) {
	env := detectWSLEnv(Config{Runtime: "native"})
	if !env.CurrentOK {
		t.Fatalf("detectWSLEnv(native).CurrentOK = false, want true")
	}
	if env.Error != "" {
		t.Fatalf("detectWSLEnv(native).Error = %q, want empty", env.Error)
	}
	if env.Available {
		t.Fatalf("detectWSLEnv(native).Available = true, want false (native uses no WSL)")
	}
}

// jsonString 给测试里手写 JSON 用。
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
