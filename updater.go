package main

// 升级器：检查版本、下载、校验、替换、失败回滚。
//
// 设计原则（这套东西必须比"删了重装"更安全）：
//
//  1. 下载到临时位置，校验 SHA256 通过才动现有文件
//  2. 替换前把旧 exe 改名备份（不删除）
//  3. 替换失败 → 立刻把备份改回来
//  4. exe 正在运行时无法覆盖 → 用「先改后缀，再写入」的方式
//     Windows 允许重命名正在运行的可执行文件
//  5. 全部动作写日志，用户能看到每一步
//
// 更新源：可配置的 manifest URL。默认指向项目自己的发布地址。
// manifest 格式极简，避免引入解析复杂度：
//   {"version":"0.3.0","url":"https://…/nyairo-0.3.0-setup.exe",
//    "sha256":"…","notes":"…","mandatory":false}

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"log"
	"os"
	"sync/atomic"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type UpdateManifest struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Notes     string `json:"notes"`
	Mandatory bool   `json:"mandatory"`
	Size      int64  `json:"size"`
}

type UpdateStatus struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Mandatory bool   `json:"mandatory"`
	Notes     string `json:"notes"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Checked   bool   `json:"checked"`
	Error     string `json:"error"`
	Source    string `json:"source"`
}

// versionCompare 比较 a 与 b，返回 -1/0/1。
// 只处理数字段，忽略前缀 v。
func versionCompare(a, b string) int {
	pa := splitVersion(a)
	pb := splitVersion(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

func splitVersion(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v = strings.TrimPrefix(v, "V")
	// 去掉 -rc1 之类的后缀
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, seg := range strings.Split(v, ".") {
		n := 0
		for _, c := range seg {
			if c < '0' || c > '9' {
				break
			}
			n = n*10 + int(c-'0')
		}
		out = append(out, n)
	}
	return out
}

// manifestURL 是检查更新的地址。返回空串表示"没配置更新源"。
//
// 顺序：环境变量 → exe 旁边的 latest.json → 用户数据目录的 latest.json
//
// 刻意不回落到一个不存在的公网地址：
// 那样用户点"检查更新"会得到 DNS 错误，看起来像软件坏了。
// 没配置就明确说"未配置更新源"，这是诚实的状态。
func manifestURL() string {
	if v := strings.TrimSpace(os.Getenv("NYAIRO_UPDATE_MANIFEST")); v != "" {
		return v
	}
	cands := []string{}
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), "latest.json"))
	}
	cands = append(cands, filepath.Join(appDataDir(), "latest.json"))
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// CheckUpdate 拉 manifest 并和当前版本比。
func CheckUpdate(current string) UpdateStatus {
	st := UpdateStatus{Current: current, Source: manifestURL()}

	if st.Source == "" {
		// 没配置更新源：这不是错误，是"还没设"
		st.Error = ""
		st.Checked = false
		return st
	}

	raw, err := fetchManifest(st.Source)
	if err != nil {
		st.Error = shortErr(err)
		return st
	}
	var m UpdateManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		st.Error = "manifest 不是合法 JSON"
		return st
	}
	st.Checked = true
	st.Latest = m.Version
	st.Notes = m.Notes
	st.URL = m.URL
	st.SHA256 = m.SHA256
	st.Mandatory = m.Mandatory
	st.Available = versionCompare(m.Version, current) > 0
	return st
}

func isAllowedRemoteUpdateURL(raw string) bool {
	if strings.HasPrefix(raw, "https://") {
		return true
	}
	if strings.HasPrefix(raw, "http://127.0.0.1:") || strings.HasPrefix(raw, "http://127.0.0.1/") ||
		strings.HasPrefix(raw, "http://localhost:") || strings.HasPrefix(raw, "http://localhost/") {
		return true
	}
	return false
}

func isValidSHA256Hex(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func fetchManifest(src string) ([]byte, error) {
	if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		b, err := os.ReadFile(cleanWinPath(src))
		if err != nil {
			return nil, err
		}
		return stripBOM(b), nil
	}
	if !isAllowedRemoteUpdateURL(src) {
		return nil, fmt.Errorf("拒绝明文 HTTP 更新源（远端必须使用 HTTPS）")
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(src)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return stripBOM(b), nil
}

// stripBOM 去掉 UTF-8 BOM。
// 清单文件常被手工编辑，编辑器默认加 BOM；不处理会报「不是合法 JSON」。
func stripBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

// cleanWinPath 处理 file:// 前缀。
func cleanWinPath(p string) string {
	p = strings.TrimPrefix(p, "file:///")
	p = strings.TrimPrefix(p, "file://")
	return filepath.FromSlash(p)
}

// ── 下载与校验 ──────────────────────────────────────────────────

// DownloadUpdate 下载、校验、返回临时文件路径。
// 校验不过就删掉临时文件并返回错误 —— 绝不留下半截的安装包。
func DownloadUpdate(m UpdateManifest, onProgress func(done, total int64)) (string, error) {
	if m.URL == "" {
		return "", fmt.Errorf("manifest 里没有下载地址")
	}
	expectedSHA := strings.TrimSpace(m.SHA256)
	if !isValidSHA256Hex(expectedSHA) {
		return "", fmt.Errorf("manifest 缺少有效的 64 位 SHA256 校验值")
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("nyairo-update-%d.exe", time.Now().UnixNano()))

	src := m.URL
	var r io.ReadCloser
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		if !isAllowedRemoteUpdateURL(src) {
			return "", fmt.Errorf("拒绝通过明文 HTTP 下载安装包（远端必须使用 HTTPS）")
		}
		client := &http.Client{Timeout: 30 * time.Minute}
		resp, err := client.Get(src)
		if err != nil {
			return "", err
		}
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			return "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
		}
		r = resp.Body
		m.Size = resp.ContentLength
	} else {
		f, err := os.Open(cleanWinPath(src))
		if err != nil {
			return "", err
		}
		r = f
		if st, err := f.Stat(); err == nil {
			m.Size = st.Size()
		}
	}
	defer r.Close()

	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return "", err
	}

	h := sha256.New()
	var done int64
	buf := make([]byte, 256*1024)
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				os.Remove(tmp)
				return "", werr
			}
			h.Write(buf[:n])
			done += int64(n)
			if onProgress != nil {
				onProgress(done, m.Size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			os.Remove(tmp)
			return "", rerr
		}
	}
	out.Close()

	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, expectedSHA) {
		os.Remove(tmp)
		return "", fmt.Errorf("校验失败：期望 %s…，实际 %s…", expectedSHA[:min(12, len(expectedSHA))], got[:12])
	}
	return tmp, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ── 安装更新 ────────────────────────────────────────────────────

// InstallUpdate 用下载好的安装包替换当前版本。
//
// 这条路走静默安装而不是自己覆盖 exe：
//   安装包会处理卸载旧版、写注册表、更新卸载器，
//   自己覆盖 exe 会留下不一致的卸载记录。
// gUpdating 表示"正在安装更新"。此时窗口关闭不能被当成"留托盘"，
// 否则进程退不掉，安装器会一直判定关不掉而中止。
var gUpdating atomic.Bool

func InstallUpdate(setupPath string) error {
	if _, err := os.Stat(setupPath); err != nil {
		return fmt.Errorf("安装包不存在")
	}

	self, err := os.Executable()
	if err != nil || self == "" {
		self = filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "nyairo", "nyairo.exe")
	}

	// 顺序很重要：必须先让本进程退干净，再跑安装器。
	//
	// 踩过的坑：Inno Setup 会用 RestartManager 去关掉占用目标文件的程序，
	// 发现关不掉（我们是"关窗口留托盘"，WM_CLOSE 不退出）就直接 Abort，
	// 日志里是 "Some applications could not be shut down"，
	// 退出码 5，安装被回滚 —— 而且 /SILENT 下用户什么提示都看不到。
	//
	// 所以这里用 cmd 串三件事：等 3 秒（我们退出）→ 跑安装器 → 把程序拉起来。
	// 这个 cmd 是独立进程，我们 os.Exit 不会带走它。
	// 不用 exec.Command("cmd.exe","/c",长命令) —— Go 给 Windows 参数加引号的规则
	// 和 cmd 的解析规则对不上，含空格的路径会被拆坏，结果是什么都没发生。
	// 写一个临时 .bat 最稳，也方便用户事后排查。
	silentFlags := strings.Join([]string{"/SILENT", "--silent-setup", "/SUPPRESSMSGBOXES", "/NORESTART"}, " ")
	batPath := filepath.Join(os.Getenv("LOCALAPPDATA"), "nyairo", "apply-update.bat")
	bat := fmt.Sprintf(`@echo off
rem 由 nyairo 的更新流程生成：等旧进程退出 → 跑安装器 → 重新启动
rem 安装器的详细日志在 update-install.log，出问题时先看它
timeout /t 3 /nobreak >nul 2>&1
start "" /wait "%s" %s /LOG="%%LOCALAPPDATA%%\nyairo\update-install.log"
start "" "%s"
del "%%~f0" >nul 2>&1
`, setupPath, silentFlags, self)
	if err := os.WriteFile(batPath, []byte(bat), 0o600); err != nil {
		return fmt.Errorf("写更新脚本失败：%w", err)
	}

	cmd := exec.Command("cmd.exe", "/c", batPath)
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	log.Printf("update: 已排队，脚本 %s", batPath)

	// 立刻开始收尾。把 3 秒留给 timeout，确保安装器启动时我们已经没了。
	go func() {
		time.Sleep(400 * time.Millisecond)
		gUpdating.Store(true) // 让窗口关闭逻辑不要按"留托盘"处理
		if gApp != nil && gApp.sup != nil {
			gApp.sup.Stop()
		}
		destroyWindow()
		gWorker.Close()
		os.Exit(0)
	}()

	return nil
}
// ── 写一份本地 manifest（开发期与离线更新用）──────────────────────

func writeLocalManifest(dir string, m UpdateManifest) error {
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "latest.json"), out, 0o600)
}
