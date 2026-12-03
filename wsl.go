package main

// WSL 环境探测。
//
// 为什么要有：发行版名字原来写死成 "Ubuntu"。用户如果装的是
// "Ubuntu-22.04"、"Debian"、"Ubuntu Preview"，所有 wsl -d 调用都会失败，
// 而错误信息只会显示"命令失败"，没人能看出是发行版名不对。
//
// 这里做两件事：
//   1. 列出真实存在的发行版，选一个可用的
//   2. 报告 WSL 本身在不在（没装的话向导要明确说出来，而不是卡在某步）

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var wslHomeCache sync.Map

type WSLEnv struct {
	Available   bool     `json:"available"`
	Distros     []string `json:"distros"`
	Current     string   `json:"current"`      // 配置里现在用的
	CurrentOK   bool     `json:"current_ok"`   // 这个发行版真的存在吗
	Suggested   string   `json:"suggested"`    // 建议用哪个
	Default     string   `json:"default"`      // WSL 默认发行版
	Error       string   `json:"error"`
}

// listDistros 执行 wsl -l -q。
// 输出是 UTF-16 带 NUL 的，必须清掉，否则每个名字后面都挂着 \0。
func listDistros() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "wsl.exe", "-l", "-q")
	cmd.WaitDelay = 500 * time.Millisecond
	hideWindow(cmd)
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, errors.New("TIMEOUT")
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			if stderrTxt := strings.TrimSpace(cleanWSLOutputBytes(exitErr.Stderr)); stderrTxt != "" {
				return nil, errors.New(strings.ReplaceAll(stderrTxt, "\x00", ""))
			}
		}
		if outTxt := strings.TrimSpace(cleanWSLOutputBytes(out)); outTxt != "" {
			return nil, errors.New(strings.ReplaceAll(outTxt, "\x00", ""))
		}
		return nil, errors.New(strings.ReplaceAll(err.Error(), "\x00", ""))
	}

	// 清 NUL 和 BOM
	raw := cleanWSLOutputBytes(out)
	raw = strings.ReplaceAll(raw, "\x00", "")
	raw = strings.TrimPrefix(raw, "\ufeff")

	var names []string
	for _, line := range strings.Split(raw, "\n") {
		name := strings.TrimSpace(line)
		if name == "" || strings.HasPrefix(name, "Windows") {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

// detectWSLEnv 探测环境并与配置比对。
func detectWSLEnv(cfg Config) WSLEnv {
	env := WSLEnv{Current: cfg.Distro}

	// 原生 Windows 后台不使用 WSL：这里直接返回，绝不能为了“看一眼环境”
	// 去启动 wsl.exe（设置页每 60 秒刷新一次会持续泄漏 WSL 进程）。
	if cfg.isNative() {
		return WSLEnv{
			Available: false,
			Current:   "原生 Windows 后台",
			CurrentOK: true,
		}
	}

	names, err := listDistros()
	if err != nil {
		env.Error = "调用 wsl.exe 失败：" + shortErr(err)
		return env
	}
	if len(names) == 0 {
		env.Error = "没有找到任何 WSL 发行版"
		return env
	}

	env.Available = true
	env.Distros = names

	for _, n := range names {
		if strings.EqualFold(n, cfg.Distro) {
			env.CurrentOK = true
			break
		}
	}

	// 建议：优先名字里带 ubuntu 的（nyairo 的文档都按 Ubuntu 写的），
	// 否则就用第一个。
	for _, n := range names {
		if strings.Contains(strings.ToLower(n), "ubuntu") {
			env.Suggested = n
			break
		}
	}
	if env.Suggested == "" {
		env.Suggested = names[0]
	}

	// WSL 默认发行版（wsl -l -q 的第一个就是默认的）
	env.Default = names[0]

	return env
}

// checkWSL 供启动时使用：能连上就返回 true。
func checkWSL(distro string) bool {
	if distro == "" {
		return false
	}
	script := "echo ok"
	out, err := runBash(distro, script, 15*time.Second)
	return err == nil && strings.TrimSpace(out) == "ok"
}

func posixParent(p string) string {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	idx := strings.LastIndex(p, "/")
	if idx <= 0 {
		return "/root"
	}
	return p[:idx]
}

func resolveDefaultPathsForHome(home string) (root, profile, dayRoot string) {
	home = strings.TrimRight(strings.TrimSpace(home), "/")
	if home == "" || validateWSLPosixPath(home) != nil {
		home = "/root"
	}
	return home + "/nyairo-v051", home + "/.nyairo-rc1", home + "/.nyairo-day"
}

// detectWSLHome 探测指定 WSL 发行版默认登录用户的 $HOME（如 /home/alice 或 /root），并做进程内缓存。
func detectWSLHome(distro string) string {
	distro = strings.TrimSpace(distro)
	if distro == "" || validateWSLDistro(distro) != nil {
		return ""
	}
	if cached, ok := wslHomeCache.Load(distro); ok {
		if s, ok := cached.(string); ok {
			return s
		}
	}
	out, err := runBash(distro, `printf '%s' "$HOME"`, 6*time.Second)
	if err != nil {
		return ""
	}
	h := strings.TrimRight(strings.TrimSpace(out), "/")
	if h == "" || validateWSLPosixPath(h) != nil {
		return ""
	}
	wslHomeCache.Store(distro, h)
	return h
}
