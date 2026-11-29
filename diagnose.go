package main

// 诊断包：把排障需要的东西打成一个 zip。
//
// 为什么要有：出了问题让用户去 %LOCALAPPDATA% 翻日志、去 WSL 里翻配置，
// 大部分人做不到。一键导出，发给开发者就能看。
//
// 安全：所有密钥一律打码。导出的是给人看的，不是备份。
//   · config.yaml 的 model.api_key
//   · .env 的 API_SERVER_KEY
//   · 其它任何看起来像密钥的键
//
// 包里放：
//   summary.json   版本、路径、模块状态、记忆链路、主管状态
//   config.yaml    密钥打码后的副本
//   chiyo.json     chiyo 配置（无密钥）
//   identity.json  称呼/代词（SOUL 指纹不含内容）
//   desktop.log    最后 300 行
//   gateway.log    最后 300 行
//   README.txt     这个包怎么用

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// redactSecrets 把看起来像密钥的值替换掉。
// 宁可多打码，也不要漏。
func redactSecrets(s string) string {
	// YAML/JSON 风格：  key: value   或   "key": "value"
	reKV := regexp.MustCompile(`(?i)^(\s*[-\s]*["']?)([A-Za-z0-9_.-]*(?:api[_-]?key|token|secret|password|passwd|bearer|credential)[A-Za-z0-9_.-]*)(["']?\s*[:=]\s*)(.+)$`)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if m := reKV.FindStringSubmatch(line); m != nil {
			val := strings.TrimSpace(m[4])
			if val != "" && val != "null" && val != `""` && val != "''" {
				lines[i] = m[1] + m[2] + m[3] + "<redacted len=" + fmt.Sprint(len(val)) + ">"
			}
			continue
		}
		// .env 风格： KEY=value
		if idx := strings.Index(line, "="); idx > 0 && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			name := strings.ToLower(line[:idx])
			if strings.Contains(name, "key") || strings.Contains(name, "token") ||
				strings.Contains(name, "secret") || strings.Contains(name, "password") {
				lines[i] = line[:idx+1] + "<redacted>"
			}
		}
	}
	return strings.Join(lines, "\n")
}

// sanitizeDiagnosticLogText 在诊断包导出日志时抹除含私密亲密路由或私密记忆载荷的敏感行（GAP-03）。
func sanitizeDiagnosticLogText(s string) string {
	if s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "/adult-intimacy") ||
			strings.Contains(lower, "/intimacy/adult") ||
			strings.Contains(lower, "adult_intimacy") ||
			strings.Contains(lower, "private_memories") ||
			strings.Contains(lower, "private_intimate") {
			cr := ""
			if strings.HasSuffix(line, "\r") {
				cr = "\r"
			}
			lines[i] = "[REDACTED_SENSITIVE_INTIMACY_LOG]" + cr
		}
	}
	return redactSecrets(strings.Join(lines, "\n"))
}

// buildDiagnostics 生成包，返回文件路径。
func (d *Desktop) buildDiagnostics() (string, error) {
	stamp := time.Now().Format("20060102-150405")
	out := filepath.Join(appDataDir(), "diagnose-"+stamp+".zip")

	f, err := os.Create(out)
	if err != nil {
		return "", err
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	defer zw.Close()

	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			return
		}
		_, _ = w.Write(data)
	}

	// ── summary.json ──
	snap := d.cfg.Paths().Collect()
	if id := d.cfg.ReadIdentity(); id.Name != "" {
		snap.Name = id.Name
		snap.Pronoun = id.Pronoun
	}
	var sup any
	if d.sup != nil {
		sup = d.sup.Snapshot()
	}
	idv := d.cfg.ReadIdentityView()
	ident := map[string]any{
		"name": idv.Name, "pronoun": idv.Pronoun,
		"has_name": idv.Name != defaultName,
		"soul_customized": idv.SOULCustomized,
	}
	sess := d.cfg.SessionInfoOf(d.cfg.CurrentSession())
	wiring := d.cfg.ReadWiring()
	auto := ReadAutostart()

	summary := map[string]any{
		"generated_at": time.Now().Format(time.RFC3339),
		"app": map[string]any{
			"version": versionLabel,
			"go":      runtime.Version(),
			"os":      runtime.GOOS + "/" + runtime.GOARCH,
			"hidden":  startHidden,
		},
		"paths": map[string]any{
			"appdata": appDataDir(),
			"root":    d.cfg.Root,
			"profile": d.cfg.Profile,
			"distro":  d.cfg.Distro,
			"port":    d.cfg.Port,
		},
		"supervisor": sup,
		"snapshot":   snap,
		"identity":   ident,
		"session":    sess,
		"wiring":     wiring,
		"autostart":  auto,
	}
	if b, err := json.MarshalIndent(summary, "", "  "); err == nil {
		add("summary.json", b)
	}

	// ── 配置（打码）──
	if b, err := os.ReadFile(filepath.Join(d.cfg.uncProfile(), "config.yaml")); err == nil {
		add("config.yaml", []byte(redactSecrets(string(b))))
	}
	if b, err := os.ReadFile(filepath.Join(d.cfg.uncProfile(), "chiyo", "config.json")); err == nil {
		add("chiyo.json", []byte(redactSecrets(string(b))))
	}
	if b, err := os.ReadFile(filepath.Join(d.cfg.uncProfile(), ".env")); err == nil {
		add("env.redacted.txt", []byte(redactSecrets(string(b))))
	}
	// 身份单独放，方便看 SOUL 是否被自定义过
	if b, err := json.MarshalIndent(idv, "", "  "); err == nil {
		add("identity.json", b)
	}
	// runtime-status 原样（不含密钥）
	if b, err := os.ReadFile(filepath.Join(d.cfg.uncProfile(), "chiyo", "runtime-status.json")); err == nil {
		add("runtime-status.json", []byte(sanitizeDiagnosticLogText(string(b))))
	}

	// ── 日志（敏感路由与私密载荷行脱敏抹除）──
	for _, name := range []string{"desktop", "gateway"} {
		lv := d.cfg.ReadLog(name, 300)
		if lv.Error == "" {
			add(name+".log", []byte(sanitizeDiagnosticLogText(lv.Text)))
		} else {
			add(name+".log", []byte("("+lv.Error+")\n"))
		}
	}
	// panic 日志
	if b, err := os.ReadFile(filepath.Join(appDataDir(), "panic.log")); err == nil {
		add("panic.log", []byte(sanitizeDiagnosticLogText(string(b))))
	}

	// ── 说明 ──
	readme := `nyairo 诊断包
==============

这个包用来排查问题。里面所有密钥都已经打码（redacted），
不包含对话内容，也不包含人格文件正文。

文件说明：
  summary.json          版本、路径、模块状态、记忆链路、主管状态
  config.yaml           配置（密钥打码）
  chiyo.json            主体行为开关和通道绑定
  env.redacted.txt      环境变量（密钥打码）
  identity.json         称呼/代词，以及 SOUL.md 是否被你自定义过
  runtime-status.json   插件自报的模块状态
  desktop.log           桌面端日志，最后 300 行
  gateway.log           后端网关日志，最后 300 行
  panic.log             （如果有）崩溃堆栈

把这些发给开发者就能定位大部分问题。
`
	add("README.txt", []byte(readme))

	return out, nil
}
