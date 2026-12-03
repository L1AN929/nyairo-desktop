package main

// 配置：读写的都是 v0.3.0-rc1 真实使用的文件。
//
//   <profile>/config.yaml      model / gateway.api_server / context.engine
//   <profile>/.env             API_SERVER_KEY（0600）
//   <profile>/chiyo/config.json  memory / life / cognition_shadow / gateway_bindings
//
// 原则：只改自己关心的键，其余原样保留（用 yaml round-trip，不重写整个文件）。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func stripUTF8BOM(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
}

type Config struct {
	Distro     string `json:"distro"`
	Root       string `json:"root"`        // /root/nyairo-v051
	Profile    string `json:"profile"`     // /root/.nyairo-rc1
	Port       int    `json:"port"`        // api_server 端口
	DayRoot    string `json:"day_root"`    // /root/.nyairo-day (v0.5 连续生活与世界实例)
	DayPort    int    `json:"day_port"`    // 伴侣世界本地端口 (默认 3831)
	EditorPort int    `json:"editor_port"` // 内置世界编辑器端口 (默认 8766)

	// 行为开关：这两个以前是写死的，用户没法选
	CloseToTray      bool `json:"close_to_tray"`      // 关窗口 → 留在托盘（否则退出）
	AutoStartGateway bool `json:"auto_start_gateway"` // 启动时自动拉起网关

	// 实验性 Windows 原生后台。空串/"wsl" 保持原有 WSL 行为；
	// "native" 时 Root / Profile / DayRoot 都是 Windows 本机绝对路径。
	Runtime string `json:"runtime,omitempty"`
}

func defaultConfig() Config {
	return Config{
		Distro:     "Ubuntu",
		Root:       "/root/nyairo-v051",
		Profile:    "/root/.nyairo-rc1",
		Port:       8642,
		DayRoot:    "/root/.nyairo-day",
		DayPort:    3831,
		EditorPort: 8766,
		// 旧配置文件里没有这两个键，反序列化后是 false ——
		// 但默认行为应该是"关窗口留托盘"和"自动起网关"，
		// 所以在 loadConfig 里做兼容（见下）。
		CloseToTray:      true,
		AutoStartGateway: true,
	}
}

func appDataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "nyairo")
}

func loadConfig() Config {
	cfg := defaultConfig()
	path := filepath.Join(appDataDir(), "config.json")

	freshInstall := false
	needWrite := false
	b, err := os.ReadFile(path)
	if err == nil {
		b = stripUTF8BOM(b)
	}
	if err != nil {
		freshInstall = true
		needWrite = true // 首次运行，或者文件不在了
	} else if json.Unmarshal(b, &cfg) != nil {
		// 配置被写坏（磁盘满、断电、手改错）：存档一份，然后用默认值
		_ = os.Rename(path, path+".broken")
		cfg = defaultConfig()
		freshInstall = true
		needWrite = true
	}

	// 旧版本的 config.json 没有这两个键。Go 的 json 解到 bool 会是 false，
	// 那会把"关窗口留托盘"误设成"关窗口退出"。用指针探测是否缺字段。
	if b != nil && !freshInstall {
		var probe struct {
			CloseToTray      *bool `json:"close_to_tray"`
			AutoStartGateway *bool `json:"auto_start_gateway"`
		}
		if json.Unmarshal(b, &probe) == nil {
			if probe.CloseToTray == nil {
				cfg.CloseToTray = true
			}
			if probe.AutoStartGateway == nil {
				cfg.AutoStartGateway = true
			}
			if probe.CloseToTray == nil || probe.AutoStartGateway == nil {
				needWrite = true
			}
		}
	}

	// 实验性原生 Windows 后台：只要显式选择，就不再走任何 WSL 探测/路径迁移。
	// 注意 CLI 入口是“仅本次实验”，绝不把临时后端根/档案写回用户的 config.json。
	if nativeRequested(cfg) {
		cliOnly := nativeCLIProvided()
		cfg = envOverride(cfg)
		cfg = applyNativeDefaults(cfg)
		if needWrite && !cliOnly {
			_ = os.MkdirAll(filepath.Dir(path), 0o700)
			if out, e := json.MarshalIndent(cfg, "", "  "); e == nil {
				_ = os.WriteFile(path, out, 0o600)
			}
		}
		log.Printf("runtime: native backend root=%s profile=%s (cli=%v)", cfg.Root, cfg.Profile, cliOnly)
		return cfg
	}

	// 首次运行或旧版遗留未落盘的 /root 默认值：自动适配非 root 普通用户的 WSL $HOME
	if freshInstall {
		env := detectWSLEnv(cfg)
		if !env.CurrentOK && env.Suggested != "" {
			cfg.Distro = env.Suggested
		}
		rootV051 := fmt.Sprintf(`\\wsl.localhost\%s\root\nyairo-v051\MANIFEST.json`, cfg.Distro)
		rootProf := fmt.Sprintf(`\\wsl.localhost\%s\root\.nyairo-rc1\chiyo\config.json`, cfg.Distro)
		_, errRootSrc := os.Stat(rootV051)
		_, errRootProf := os.Stat(rootProf)
		if errRootSrc != nil && errRootProf != nil {
			if home := detectWSLHome(cfg.Distro); home != "" {
				cfg.Root, cfg.Profile, cfg.DayRoot = resolveDefaultPathsForHome(home)
			}
		}
	} else if cfg.Root == "/root/nyairo-v051" && cfg.Profile == "/root/.nyairo-rc1" {
		rootV051 := fmt.Sprintf(`\\wsl.localhost\%s\root\nyairo-v051\MANIFEST.json`, cfg.Distro)
		rootProf := fmt.Sprintf(`\\wsl.localhost\%s\root\.nyairo-rc1\chiyo\config.json`, cfg.Distro)
		_, errRootSrc := os.Stat(rootV051)
		_, errRootProf := os.Stat(rootProf)
		if errRootSrc != nil && errRootProf != nil {
			if home := detectWSLHome(cfg.Distro); home != "" && home != "/root" {
				cfg.Root, cfg.Profile, cfg.DayRoot = resolveDefaultPathsForHome(home)
				needWrite = true
			}
		}
	}

	if cfg.DayRoot == "" {
		cfg.DayRoot = posixParent(cfg.Profile) + "/.nyairo-day"
		needWrite = true
	}
	if cfg.DayPort <= 0 {
		cfg.DayPort = 3831
		needWrite = true
	}
	if cfg.EditorPort <= 0 {
		cfg.EditorPort = 8766
		needWrite = true
	}
	// 平滑升级：若旧配置指向 .../nyairo-rc1 且同目录 nyairo-v051 已就位，自动切到 nyairo-v051
	if strings.HasSuffix(cfg.Root, "/nyairo-rc1") {
		candRoot := strings.TrimSuffix(cfg.Root, "/nyairo-rc1") + "/nyairo-v051"
		candUnc := Paths{Distro: cfg.Distro}.unc(candRoot + "/MANIFEST.json")
		if _, err := os.Stat(candUnc); err == nil {
			cfg.Root = candRoot
			needWrite = true
		}
	}

	// Backend in-WSL in-place upgrade writes install.json with current/previous.
	// Desktop still boots the old root (state.previous). Follow only when the
	// state is self-consistent and no explicit override is set; replace only cfg.Root.
	if newRoot, ok := followedCommittedRoot(cfg); ok && newRoot != cfg.Root {
		cfg.Root = newRoot
		needWrite = true
	}

	if needWrite {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		if out, e := json.MarshalIndent(cfg, "", "  "); e == nil {
			_ = os.WriteFile(path, out, 0o600)
		}
	}
	return envOverride(cfg)
}

func saveConfig(cfg Config) error {
	path := filepath.Join(appDataDir(), "config.json")
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o600)
}

func envOverride(cfg Config) Config {
	if v := strings.TrimSpace(os.Getenv("NYAIRO_DISTRO")); v != "" {
		cfg.Distro = v
	}
	if v := strings.TrimSpace(os.Getenv("NYAIRO_ROOT")); v != "" {
		cfg.Root = v
	}
	if v := strings.TrimSpace(os.Getenv("NYAIRO_PROFILE")); v != "" {
		cfg.Profile = v
	}
	if v := strings.TrimSpace(os.Getenv("NYAIRO_DAY_ROOT")); v != "" {
		cfg.DayRoot = v
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("NYAIRO_RUNTIME")), nativeRuntimeName) {
		cfg.Runtime = nativeRuntimeName
	}
	return cfg
}

func (c Config) Paths() Paths {
	return Paths{Distro: c.Distro, Runtime: c.Runtime, Root: c.Root, Profile: c.Profile, Port: c.Port}
}

// ── 模型配置（读/写 config.yaml 的 model 段）─────────────────────

type ModelSettings struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	HasKey   bool   `json:"has_key"`
	KeyEnv   string `json:"key_env"`
}

// pyExec 执行一段 python：优先走常驻查询进程（~几毫秒），
// 常驻进程不可用时退回一次性的 wsl.exe 调用（~150ms，但一定能跑）。
//
// 退回路径必须保留：sidecar 起不来（WSL 刚启动、python 路径变了）
// 不能让整个界面失去数据。
func pyExec(cfg Config, script string, timeout time.Duration) (string, error) {
	if out, err := gWorker.Exec(cfg, script, timeout); err == nil {
		return strings.TrimSpace(strings.ReplaceAll(out, "\x00", "")), nil
	}
	return runPyOnce(cfg, script, timeout)
}

// runPyOnce 是一次性调用（原来的路径），带超时保护并清洗 WSL UTF-16LE \x00 乱码。
func runPyOnce(cfg Config, script string, timeouts ...time.Duration) (string, error) {
	timeout := 15 * time.Second
	if len(timeouts) > 0 && timeouts[0] > 0 {
		timeout = timeouts[0]
	}
	// 原生后台：直接用后端自带的 Windows 解释器，工作目录与环境锁定在后端根。
	if cfg.isNative() {
		return runNativePython(cfg, []string{"-B", "-c", script}, timeout, nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", cfg.Distro, "--",
		cfg.Root+"/vendor/hermes/.venv/bin/python", "-B", "-c", script)
	cmd.WaitDelay = 500 * time.Millisecond
	hideWindow(cmd)

	// 用 CombinedOutput 而不是 Output：失败时要把 stderr 带出来，
	// 否则用户只看到 "exit status 1"，不知道 python 到底报了什么。
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return "", errors.New("TIMEOUT")
	}
	text := strings.TrimSpace(cleanWSLOutputBytes(out))
	text = strings.ReplaceAll(text, "\x00", "")
	if err != nil {
		if text != "" {
			if rs := []rune(text); len(rs) > 400 {
				text = string(rs[:400]) + "…"
			}
			return "", errors.New(text)
		}
		return "", errors.New(strings.ReplaceAll(err.Error(), "\x00", ""))
	}
	return text, nil
}

const modelReadScript = `
import base64, json, sys
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
try:
    import yaml
    with open(str(_IN.get("cfg") or ""), "r", encoding="utf-8") as _f:
        cfg = yaml.safe_load(_f) or {}
except Exception as e:
    print(json.dumps({"error": type(e).__name__})); sys.exit(0)
m = cfg.get("model") or {}
key = m.get("api_key") or ""
print(json.dumps({
    "model": m.get("default") or "",
    "provider": m.get("provider") or "",
    "base_url": m.get("base_url") or "",
    "has_key": bool(key),
    "key_env": "",
}, ensure_ascii=False))
`

const modelWriteScript = `
import base64, json, sys, os
import yaml
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
p = str(_IN.get("cfg") or "")
with open(p, "r", encoding="utf-8") as _rf:
    cfg = yaml.safe_load(_rf) or {}
m = dict(cfg.get("model") or {})
m["default"] = str(_IN.get("model") or "")
m["provider"] = str(_IN.get("provider") or "")
m["base_url"] = str(_IN.get("base_url") or "")
key = str(_IN.get("api_key") or "")
if key:
    m["api_key"] = key
cfg["model"] = m
tmp = p + ".tmp"
with open(tmp, "w", encoding="utf-8") as f:
    yaml.safe_dump(cfg, f, allow_unicode=True, sort_keys=False)
os.chmod(tmp, 0o600)
os.replace(tmp, p)
print("ok")
`

func (c Config) ReadModel() (ModelSettings, error) {
	script := pyScriptWithInput(modelReadScript, map[string]any{
		"cfg": c.Profile + "/config.yaml",
	})

	// 重试几次再报错。
	// 实测：WSL 冷启动时（比如刚开机、刚重启过应用）第一次调用可能失败，
	// 界面就会显示"配置读不了"，看着像坏了，其实过一秒就好。
	// 这种瞬时失败不该让用户看到红字。
	var out string
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		out, err = pyExec(c, script, 25*time.Second)
		if err == nil {
			break
		}
		log.Printf("ReadModel: 第 %d 次读取失败（%v）", attempt, err)
		if attempt < 3 {
			time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
		}
	}
	if err != nil {
		return ModelSettings{}, errors.New("读取失败：" + shortErr(err))
	}

	// 先看是不是配置文件本身坏了。
	// 早先这段直接把错误丢掉，结果"YAML 语法错"被当成"没配模型"，
	// 用户会以为重填一遍就好，其实文件是坏的。
	var probe struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal([]byte(out), &probe)
	if probe.Error != "" {
		return ModelSettings{}, errors.New("配置文件读不了（" + probe.Error +
			"）：" + c.Profile + "/config.yaml")
	}

	var ms ModelSettings
	if err := json.Unmarshal([]byte(out), &ms); err != nil {
		return ModelSettings{}, errors.New("解析失败")
	}
	return ms, nil
}

// WriteModel 只改 model 段，其余键原样保留。
func (c Config) WriteModel(ms ModelSettings, apiKey string) error {
	script := pyScriptWithInput(modelWriteScript, map[string]any{
		"cfg":      c.Profile + "/config.yaml",
		"model":    ms.Model,
		"provider": ms.Provider,
		"base_url": ms.BaseURL,
		"api_key":  apiKey,
	})

	out, err := pyExec(c, script, 25*time.Second)
	if err != nil || !strings.Contains(out, "ok") {
		return errors.New("写入失败：" + shortErr(err))
	}
	return nil
}

// ── 千代插件配置（chiyo/config.json）────────────────────────────

type ChiyoConfig struct {
	Owner           string              `json:"owner"`
	Memory          bool                `json:"memory"`
	Life            bool                `json:"life"`
	CognitionShadow bool                `json:"cognition_shadow"`
	MemoryToolPol   string              `json:"memory_tool_policy"`
	Bindings        map[string][]string `json:"gateway_bindings"`
}

func (c Config) ReadChiyo() (ChiyoConfig, error) {
	var cc ChiyoConfig
	b, err := os.ReadFile(filepath.Join(c.uncProfile(), "chiyo", "config.json"))
	if err != nil {
		return cc, err
	}
	err = json.Unmarshal(stripUTF8BOM(b), &cc)
	return cc, err
}

func (c Config) WriteChiyo(cc ChiyoConfig) error {
	path := filepath.Join(c.uncProfile(), "chiyo", "config.json")
	raw := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(stripUTF8BOM(b), &raw)
	}
	if raw == nil {
		raw = map[string]any{}
	}
	if cc.Owner != "" {
		raw["owner"] = cc.Owner
	} else if _, ok := raw["owner"]; !ok {
		raw["owner"] = "local-owner"
	}
	raw["memory"] = cc.Memory
	raw["life"] = cc.Life
	if !cc.Life {
		delete(raw, "life_supply_socket")
	}
	raw["cognition_shadow"] = cc.CognitionShadow
	if cc.MemoryToolPol != "" {
		raw["memory_tool_policy"] = cc.MemoryToolPol
	} else if _, ok := raw["memory_tool_policy"]; !ok {
		raw["memory_tool_policy"] = "restricted"
	}
	if len(cc.Bindings) > 0 {
		merged := map[string]any{}
		if existing, ok := raw["gateway_bindings"].(map[string]any); ok {
			for k, v := range existing {
				merged[k] = v
			}
		}
		for plat, keys := range cc.Bindings {
			merged[plat] = keys
		}
		raw["gateway_bindings"] = merged
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		wErr := os.WriteFile(path, out, 0o600)
		_ = os.Remove(tmp)
		return wErr
	}
	return nil
}

// uncProfile 把 WSL 路径映射成 Windows 可读的 UNC；若已是 Windows 本机绝对路径（如单测 TempDir）则直接返回。
func (c Config) uncProfile() string {
	if filepath.VolumeName(c.Profile) != "" {
		return filepath.Clean(c.Profile)
	}
	p := strings.TrimPrefix(c.Profile, "/")
	p = strings.ReplaceAll(p, "/", `\`)
	return fmt.Sprintf(`\\wsl.localhost\%s\%s`, c.Distro, p)
}

// APIKey 读 .env 里的 API_SERVER_KEY；找不到就生成一个。
func (c Config) APIKey() (string, error) {
	path := filepath.Join(c.uncProfile(), ".env")
	b, err := os.ReadFile(path)
	if err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "API_SERVER_KEY=") {
				v := strings.TrimPrefix(line, "API_SERVER_KEY=")
				if v != "" {
					return v, nil
				}
			}
		}
	}
	// 生成
	key, err := randomToken(24)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "\nAPI_SERVER_KEY=%s\n", key); err != nil {
		return "", err
	}
	return key, nil
}
