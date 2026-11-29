package main

// 开机自启。
//
// 写 HKCU\Software\Microsoft\Windows\CurrentVersion\Run，
// 带 --hidden 参数 —— 开机时只在托盘，绝不弹窗。
//
// 用 HKCU 不用 HKLM：不需要管理员权限，也符合"装到用户目录"的整体设计。
//
// 值不存在 = 关闭；值与我们期望的不一致 = 用户改过，如实报告而不是覆盖。

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
const runValueName = "nyairo"

type AutostartState struct {
	Enabled  bool   `json:"enabled"`
	Command  string `json:"command"`   // 已写入的命令
	Expected string `json:"expected"`  // 我们期望的命令
	Mismatch bool   `json:"mismatch"`  // 注册表里是别的命令（用户手动改过）
	Error    string `json:"error"`
}

// expectedAutostartCommand 生成期望的启动命令：exe 路径 + --hidden。
func expectedAutostartCommand() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return `"` + exe + `" --hidden`
}

func ReadAutostart() AutostartState {
	st := AutostartState{Expected: expectedAutostartCommand()}

	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		st.Error = shortErr(err)
		return st
	}
	defer key.Close()

	val, _, err := key.GetStringValue(runValueName)
	if err != nil {
		// 值不存在是正常状态（未开启），不算错误
		return st
	}
	st.Command = val
	st.Enabled = true
	st.Mismatch = st.Expected != "" && !strings.EqualFold(strings.TrimSpace(val), strings.TrimSpace(st.Expected))
	return st
}

func SetAutostart(enabled bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	if !enabled {
		err := key.DeleteValue(runValueName)
		if err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}

	cmd := expectedAutostartCommand()
	if cmd == "" {
		return os.ErrNotExist
	}
	return key.SetStringValue(runValueName, cmd)
}
