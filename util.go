package main

// 跨 WSL 调用的基础设施：启动脚本、bash、路径换算、端口探活。
//
// 这里集中处理所有"多层引号"问题。上次的教训：
//   - `exec VAR=val cmd` 不是合法 bash
//   - `wsl.exe bash -lc "长命令"` 会被 PowerShell + bash 两层剥引号
// 所以统一做法：把脚本写到文件，再让 wsl.exe 执行那个文件。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &windows.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}

// wslPath 把 Windows 路径转成 /mnt/... 形式。
func wslPath(p string) string {
	s := filepath.ToSlash(p)
	if len(s) >= 2 && s[1] == ':' {
		return "/mnt/" + strings.ToLower(string(s[0])) + "/" + strings.TrimPrefix(s[2:], "/")
	}
	return s
}

// cleanWSLOutputBytes 将 wsl.exe 可能输出的 UTF-16LE（带 \x00 或 BOM）解码为干净 UTF-8，并彻底剔除 \x00。
func cleanWSLOutputBytes(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if len(raw) >= 2 && len(raw)%2 == 0 && ((raw[0] == 0xff && raw[1] == 0xfe) || raw[1] == 0 || raw[len(raw)-1] == 0) {
		b := raw
		if b[0] == 0xff && b[1] == 0xfe {
			b = b[2:]
		}
		u16 := make([]uint16, len(b)/2)
		for i := 0; i < len(u16); i++ {
			u16[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		s = string(utf16.Decode(u16))
	} else {
		s = string(raw)
	}
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ReplaceAll(s, "\x00", "")
	return s
}

func cleanWSLString(s string) string {
	if s == "" {
		return ""
	}
	return cleanWSLOutputBytes([]byte(s))
}

// decodeStrictJSONObject 严格校验请求体必须是非空 JSON 对象 {...}，拒绝空包、字面量 null、数组或畸形 JSON。
func decodeStrictJSONObject(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) bool {
	return decodeJSONObjectBody(w, r, maxBytes, false, dst)
}

// decodeOptionalJSONObject 允许空请求体（io.EOF）或合法 JSON 对象 {...}，但拒绝字面量 null、数组或畸形 JSON。
func decodeOptionalJSONObject(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) bool {
	return decodeJSONObjectBody(w, r, maxBytes, true, dst)
}

func decodeJSONObjectBody(w http.ResponseWriter, r *http.Request, maxBytes int64, allowEmpty bool, dst any) bool {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	if r == nil || r.Body == nil {
		return allowEmpty
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if err != nil {
		return false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return allowEmpty
	}
	if trimmed[0] != '{' {
		return false
	}
	target := dst
	if target == nil {
		var tmp map[string]any
		target = &tmp
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(target); err != nil {
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return false
	}
	return true
}

// runBash 在 WSL 里跑一段 bash。脚本走 stdin，避免任何引号问题。
func runBash(distro, script string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	args := []string{"--", "bash", "-s"}
	if distro != "" {
		args = append([]string{"-d", distro}, args...)
	}
	cmd := exec.CommandContext(ctx, "wsl.exe", args...)
	cmd.WaitDelay = 500 * time.Millisecond
	hideWindow(cmd)
	cmd.Stdin = strings.NewReader(script)

	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("TIMEOUT")
	}
	cleanedOut := strings.TrimSpace(cleanWSLOutputBytes(out))
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			if stderrTxt := strings.TrimSpace(cleanWSLOutputBytes(exitErr.Stderr)); stderrTxt != "" {
				return cleanedOut, errors.New(stderrTxt)
			}
		}
		return cleanedOut, errors.New(strings.ReplaceAll(err.Error(), "\x00", ""))
	}
	return cleanedOut, nil
}

// buildLaunchScript 生成启动脚本：setsid 起独立会话，pgid 写文件。
// 环境变量必须单独 export —— `exec VAR=val cmd` 不合法。
func buildLaunchScript(name, cdTo string, exports map[string]string, argv []string) string {
	pgidPath := "/tmp/nyairo-supervisor/" + name + ".pgid"
	var b strings.Builder
	b.WriteString("mkdir -p /tmp/nyairo-supervisor\n")
	b.WriteString("rm -f " + pgidPath + "\n")
	b.WriteString("setsid bash -c 'echo $$ > " + pgidPath + "; ")

	keys := make([]string, 0, len(exports))
	for k := range exports {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j-1] > keys[j]; j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
		}
	}
	for _, k := range keys {
		b.WriteString("export " + k + "=" + shellQuote(exports[k]) + "; ")
	}
	if cdTo != "" {
		b.WriteString("cd " + shellQuote(cdTo) + " && ")
	}
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = shellQuote(a)
	}
	b.WriteString("exec " + strings.Join(parts, " ") + "' &\n")
	b.WriteString("wait\n")
	return b.String()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// portOpen 探一个本地端口。
func portOpen(port int) bool {
	return portOpenTimeout(port, 240*time.Millisecond)
}

func portOpenTimeout(port int, timeout time.Duration) bool {
	if port <= 0 {
		return false
	}
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), timeout)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(strings.ReplaceAll(err.Error(), "\x00", ""))
	if i := strings.LastIndexAny(s, `\/`); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	if rs := []rune(s); len(rs) > 160 {
		return string(rs[:160])
	}
	return s
}

// errText 给用户看的错误文本：完整信息，不截断路径。
// 与 shortErr 的区别：shortErr 适合"文件打不开"这类纯 OS 错误，
// errText 适合我们自己组装过的、已经可读的消息。
func errText(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(strings.ReplaceAll(err.Error(), "\x00", ""))
	if rs := []rune(s); len(rs) > 300 {
		return string(rs[:300]) + "…"
	}
	return s
}

func ensureDirs() error {
	for _, d := range []string{
		appDataDir(),
		filepath.Join(appDataDir(), "webview"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

var _ = unsafe.Pointer(nil)
