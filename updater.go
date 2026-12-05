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
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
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
	Size      int64  `json:"size"`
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
		if seg == "" || strings.Trim(seg, "0123456789") != "" {
			return nil
		}
		n, err := strconv.Atoi(seg)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

const defaultUpdateManifestURL = "https://nyairo.com/downloads/latest.json"

// 正式构建默认检查官网。开发清单只能通过环境变量明确指定，避免本地
// latest.json 意外覆盖正式更新源。无发布公钥的开发构建默认不联网。
func manifestURL() string {
	if v := strings.TrimSpace(os.Getenv("NYAIRO_UPDATE_MANIFEST")); v != "" {
		return v
	}
	if updatePublisherKeyHex != "" {
		return defaultUpdateManifestURL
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

	raw, err := verifiedManifest(st.Source, updatePublisherKeyHex)
	if err != nil {
		st.Error = shortErr(err)
		return st
	}
	m, err := parseUpdateManifest(raw)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	if isWebUpdateSource(st.Source) {
		source, _ := url.Parse(st.Source)
		asset, err := url.Parse(m.URL)
		if err != nil || !isAllowedRemoteUpdateURL(m.URL) || (source.Scheme == "https" && asset.Scheme != "https") {
			st.Error = "远程清单需要安全的安装包地址"
			return st
		}
	}
	st.Checked = true
	st.Latest = m.Version
	st.Notes = m.Notes
	st.URL = m.URL
	st.SHA256 = m.SHA256
	st.Size = m.Size
	st.Mandatory = m.Mandatory
	st.Available = versionCompare(m.Version, current) > 0
	return st
}

// 接受官网的 windows 清单，并保留旧开发清单的扁平格式。
// windows 字段存在时必须完整有效，不能退回同一文档里的扁平字段。
func parseUpdateManifest(raw []byte) (UpdateManifest, error) {
	var feed struct {
		UpdateManifest
		Windows json.RawMessage `json:"windows"`
	}
	if err := json.Unmarshal(raw, &feed); err != nil {
		return UpdateManifest{}, fmt.Errorf("manifest 不是合法 JSON")
	}
	m := feed.UpdateManifest
	if len(splitVersion(m.Version)) == 0 {
		return UpdateManifest{}, fmt.Errorf("manifest 缺少有效的版本号")
	}
	if feed.Windows != nil {
		var windows struct {
			Version string `json:"version"`
			URL     string `json:"url"`
			SHA256  string `json:"sha256"`
			Size    int64  `json:"size_bytes"`
		}
		if err := json.Unmarshal(feed.Windows, &windows); err != nil ||
			len(splitVersion(windows.Version)) == 0 ||
			strings.TrimLeft(windows.Version, "vV") != strings.TrimLeft(m.Version, "vV") || windows.Size <= 0 {
			return UpdateManifest{}, fmt.Errorf("manifest 的 Windows 版本或安装包大小无效")
		}
		m.URL, m.SHA256, m.Size = windows.URL, windows.SHA256, windows.Size
	}
	m.URL = strings.TrimSpace(m.URL)
	m.SHA256 = strings.TrimSpace(m.SHA256)
	if m.URL == "" || !isValidSHA256Hex(m.SHA256) || m.Size < 0 {
		return UpdateManifest{}, fmt.Errorf("manifest 缺少下载地址、有效的 SHA256 校验值或安装包大小")
	}
	return m, nil
}

// Set by the publisher at build time. An unconfigured build cannot authorize updates.
var updatePublisherKeyHex string

func verifiedManifest(src, keyHex string) ([]byte, error) {
	if !isWebUpdateSource(src) && keyHex == "" {
		data, err := fetchManifest(src)
		return stripBOM(data), err
	}
	if _, err := parseUpdatePublisherKey(keyHex); err != nil {
		return nil, err
	}
	data, err := fetchManifest(src)
	if err != nil {
		return nil, err
	}
	sigSrc := src + ".sig"
	if isWebUpdateSource(src) {
		u, err := url.Parse(src)
		if err != nil {
			return nil, err
		}
		u.Path += ".sig"
		if u.RawPath != "" {
			u.RawPath += ".sig"
		}
		sigSrc = u.String()
	}
	signature, err := fetchManifest(sigSrc)
	if err != nil {
		return nil, fmt.Errorf("无法读取更新签名: %w", err)
	}
	if err := verifySignedManifest(data, signature, keyHex); err != nil {
		return nil, err
	}
	return stripBOM(data), nil
}

func verifySignedManifest(data, signature []byte, keyHex string) error {
	key, err := parseUpdatePublisherKey(keyHex)
	if err != nil {
		return err
	}
	if len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, data, signature) {
		return fmt.Errorf("更新清单发布签名无效")
	}
	return nil
}

func parseUpdatePublisherKey(keyHex string) (ed25519.PublicKey, error) {
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("客户端尚未配置有效的更新发布公钥")
	}
	return ed25519.PublicKey(key), nil
}

func isWebUpdateSource(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isAllowedRemoteUpdateURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || (u.Scheme == "http" && (strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()))
}

// newUpdateHTTPClient applies the transport policy to every redirect hop.
// The first URL is checked by the caller.  A redirect from an HTTPS source to
// plaintext HTTP is never followed, even when the HTTP endpoint is loopback.
// Local HTTP remains available for the offline development path when the
// update starts on loopback.
func newUpdateHTTPClient(timeout time.Duration) *http.Client {
	return newUpdateHTTPClientWithTransport(timeout, nil)
}

func newUpdateHTTPClientWithTransport(timeout time.Duration, transport http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("更新重定向次数过多")
			}
			if !isAllowedRemoteUpdateURL(req.URL.String()) {
				return fmt.Errorf("拒绝重定向到不受支持的更新地址")
			}
			if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") &&
				!strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("拒绝 HTTPS 更新源降级到明文 HTTP")
			}
			return nil
		},
	}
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
	return fetchManifestWithClient(src, newUpdateHTTPClient(20*time.Second))
}

func fetchManifestWithClient(src string, client *http.Client) ([]byte, error) {
	if !isWebUpdateSource(src) {
		b, err := os.ReadFile(cleanWinPath(src))
		if err != nil {
			return nil, err
		}
		return b, nil
	}
	if !isAllowedRemoteUpdateURL(src) {
		return nil, fmt.Errorf("拒绝明文 HTTP 更新源（远端必须使用 HTTPS）")
	}
	resp, err := client.Get(src)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 1<<20 {
		return nil, fmt.Errorf("更新清单过大")
	}
	return b, nil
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
	return downloadUpdateWithClient(m, onProgress, newUpdateHTTPClient(30*time.Minute))
}

func downloadUpdateWithClient(m UpdateManifest, onProgress func(done, total int64), client *http.Client) (string, error) {
	if m.URL == "" {
		return "", fmt.Errorf("manifest 里没有下载地址")
	}
	if m.Size < 0 {
		return "", fmt.Errorf("manifest 的安装包大小无效")
	}
	expectedSHA := strings.TrimSpace(m.SHA256)
	if !isValidSHA256Hex(expectedSHA) {
		return "", fmt.Errorf("manifest 缺少有效的 64 位 SHA256 校验值")
	}
	src := m.URL
	var r io.ReadCloser
	if isWebUpdateSource(src) {
		if !isAllowedRemoteUpdateURL(src) {
			return "", fmt.Errorf("拒绝通过明文 HTTP 下载安装包（远端必须使用 HTTPS）")
		}
		resp, err := client.Get(src)
		if err != nil {
			return "", err
		}
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			return "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
		}
		r = resp.Body
		if m.Size > 0 && resp.ContentLength >= 0 && resp.ContentLength != m.Size {
			r.Close()
			return "", fmt.Errorf("安装包大小与更新清单不符")
		}
		if m.Size == 0 {
			m.Size = resp.ContentLength
		}
	} else {
		f, err := os.Open(cleanWinPath(src))
		if err != nil {
			return "", err
		}
		r = f
		if st, err := f.Stat(); err == nil {
			if m.Size > 0 && st.Size() != m.Size {
				r.Close()
				return "", fmt.Errorf("安装包大小与更新清单不符")
			}
			if m.Size == 0 {
				m.Size = st.Size()
			}
		}
	}
	defer r.Close()

	updatesDir := filepath.Join(appDataDir(), "updates")
	if err := os.MkdirAll(updatesDir, 0o700); err != nil {
		return "", err
	}
	out, err := os.CreateTemp(updatesDir, "nyairo-update-*.exe")
	if err != nil {
		return "", err
	}
	tmp := out.Name()

	h := sha256.New()
	var done int64
	buf := make([]byte, 256*1024)
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			if m.Size > 0 && done+int64(n) > m.Size {
				out.Close()
				os.Remove(tmp)
				return "", fmt.Errorf("安装包大小超过更新清单")
			}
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
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if m.Size > 0 && done != m.Size {
		os.Remove(tmp)
		return "", fmt.Errorf("安装包大小与更新清单不符")
	}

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
//
//	安装包会处理卸载旧版、写注册表、更新卸载器，
//	自己覆盖 exe 会留下不一致的卸载记录。
//
// gUpdating 表示"正在安装更新"。此时窗口关闭不能被当成"留托盘"，
// 否则进程退不掉，安装器会一直判定关不掉而中止。
var gUpdating atomic.Bool

func verifyInstallerFile(path, expectedSHA string, expectedSize int64) error {
	f, err := os.Open(cleanWinPath(path))
	if err != nil {
		return fmt.Errorf("安装包不存在")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("安装包文件无效")
	}
	if expectedSize > 0 && st.Size() != expectedSize {
		return fmt.Errorf("安装包大小与已签名清单不符")
	}
	expectedSHA = strings.TrimSpace(expectedSHA)
	if expectedSHA != "" {
		if !isValidSHA256Hex(expectedSHA) {
			return fmt.Errorf("更新清单校验值无效")
		}
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		got := hex.EncodeToString(h.Sum(nil))
		if !strings.EqualFold(got, expectedSHA) {
			return fmt.Errorf("安装包在下载后被修改，已取消安装")
		}
	}
	return nil
}

func InstallUpdate(setupPath string) error {
	return InstallVerifiedUpdate(setupPath, "", 0)
}

func InstallVerifiedUpdate(setupPath, expectedSHA string, expectedSize int64) error {
	if err := verifyInstallerFile(setupPath, expectedSHA, expectedSize); err != nil {
		_ = os.Remove(setupPath)
		return err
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
	// 所以这里用 cmd 串三件事：等 3 秒（我们退出）→ 跑安装器 → 成功则清掉临时包 → 重新拉起程序。
	// 路径通过环境变量传递，不在 .bat 中做字符插值，防止特殊字符被批处理展开。
	dir := appDataDir()
	batPath := filepath.Join(dir, "apply-update.bat")
	if err := os.MkdirAll(filepath.Dir(batPath), 0o700); err != nil {
		return fmt.Errorf("创建更新目录失败：%w", err)
	}
	bat := `@echo off
rem 由 nyairo 的更新流程生成：等旧进程退出 → 跑安装器 → 成功则清理安装器 → 重新启动
rem 安装器的详细日志在 update-install.log，出问题时先看它
timeout /t 3 /nobreak >nul 2>&1
start "" /wait "%NYAIRO_UPD_SETUP%" /SILENT --silent-setup /SUPPRESSMSGBOXES /NORESTART /LOG="%NYAIRO_UPD_LOG%"
if not errorlevel 1 del /f /q "%NYAIRO_UPD_SETUP%" >nul 2>&1
start "" "%NYAIRO_UPD_SELF%"
del "%~f0" >nul 2>&1
`
	if err := os.WriteFile(batPath, []byte(bat), 0o600); err != nil {
		return fmt.Errorf("写更新脚本失败：%w", err)
	}

	cmd := exec.Command("cmd.exe", "/c", batPath)
	cmd.Env = append(os.Environ(),
		"NYAIRO_UPD_SETUP="+setupPath,
		"NYAIRO_UPD_SELF="+self,
		"NYAIRO_UPD_LOG="+filepath.Join(dir, "update-install.log"),
	)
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
