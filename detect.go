package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// installed 判断 rc1 是否已经装好。
//
// 注意：不要用 os.Stat 检查 venv 里的 python —— 它是符号链接，
// 且指向 WSL 内部路径，Windows 侧 stat 会失败。改用 WSL 侧的 test。
//
// 但这里有个坑（实测踩到）：WSL 冷启动时第一次调用可能超过 10 秒，
// 早先只给 10 秒超时，结果开机第一次启动被判成"未安装"，
// 网关压根不会起，界面停在引导页。之前测试时 WSL 都是热的，所以没暴露。
//
// 现在的策略：
//   1. profile 的 config.json 存在（经 UNC 可读）→ 基本可以认定装了
//   2. venv 探测给 45 秒，并重试 2 次
//   3. 探测本身失败（超时/报错）不等于没装 —— 让主管去起，它会重试并报错

func installed(cfg Config) bool {
	// 原生后台没有 WSL 可探测，按“解释器 + 网关入口 + 档案”三项落地判断。
	if cfg.isNative() {
		return nativeInstalled(cfg)
	}

	// 1. profile 必须有 config.json（这个经 UNC 能读，且是强证据）
	if _, err := os.Stat(filepath.Join(cfg.uncProfile(), "chiyo", "config.json")); err != nil {
		return false
	}

	// 2. venv 要在 WSL 里真的可执行
	target := shellQuote(cfg.Root + "/vendor/hermes/.venv/bin/python")
	script := "test -x " + target + " && echo yes || echo no"

	for attempt := 1; attempt <= 2; attempt++ {
		out, err := runBash(cfg.Distro, script, 45*time.Second)
		if err == nil {
			if out == "yes" {
				return true
			}
			log.Printf("installed: venv 不存在（探测正常返回 no）")
			return false
		}
		log.Printf("installed: venv 探测第 %d 次失败（%v），%s后重试",
			attempt, err, map[bool]string{true: "不再", false: "3 秒"}[attempt >= 2])
		if attempt < 2 {
			time.Sleep(3 * time.Second)
		}
	}

	// 两次都探不通：profile 在，就当装了，让主管去试并自己报错
	log.Printf("installed: WSL 探测失败，但 profile 存在，按已安装处理")
	return true
}

// nativeInstalled 是原生模式下的就绪判断：解释器、网关入口、档案配置都在才算装好。
// 任一缺失都明确返回 false，交给引导/日志报出缺哪一项。
func nativeInstalled(cfg Config) bool {
	if _, err := cfg.nativePythonExe(); err != nil {
		log.Printf("installed(native): %v", err)
		return false
	}
	if _, err := cfg.nativeGatewayEntry(); err != nil {
		log.Printf("installed(native): %v", err)
		return false
	}
	prof := filepath.Clean(strings.TrimSpace(cfg.Profile))
	cfgPath := filepath.Join(prof, "chiyo", "config.json")
	if _, err := os.Stat(cfgPath); err != nil {
		log.Printf("installed(native): 档案配置不存在：%s", cfgPath)
		return false
	}
	return true
}
