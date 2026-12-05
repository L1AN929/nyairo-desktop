package main

// 原生安装与安全卸载底层实现（零 Inno Setup 依赖）：
//   1. performNativeSetup       ：将自身（nyairo.exe）、内嵌引导脚本（dist/bootstrap.sh）与图标写入目标目录，
//                                 创建桌面/开始菜单快捷方式，并注册系统「已安装的应用」卸载入口（指向 --uninstall-ui）。
//   2. handleSilentSetup        ：供自动升级脚本（/SILENT）静默覆盖更新。
//   3. handleUninstall          ：静默或收尾卸载（停网关、清开机自启、清快捷方式与注册表、移除程序目录，100% 保留 WSL 内个人记忆档案）。

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

const uninstallRegKeyPath = `Software\Microsoft\Windows\CurrentVersion\Uninstall\{8F3A2C71-4D5E-4B9A-9C21-7E6D5B4A3F12}_is1`

func defaultInstallDir() string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstallRegKeyPath, registry.QUERY_VALUE); err == nil {
		val, _, verr := k.GetStringValue("InstallLocation")
		k.Close()
		val = strings.TrimSpace(val)
		if verr == nil && val != "" {
			return filepath.Clean(val)
		}
	}
	if lad := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); lad != "" {
		return filepath.Join(lad, "Programs", "nyairo")
	}
	if up := strings.TrimSpace(os.Getenv("USERPROFILE")); up != "" {
		return filepath.Join(up, "AppData", "Local", "Programs", "nyairo")
	}
	return `C:\nyairo`
}

func desktopShortcutPath() string {
	if up := strings.TrimSpace(os.Getenv("USERPROFILE")); up != "" {
		return filepath.Join(up, "Desktop", "nyairo.lnk")
	}
	return ""
}

func startMenuDirPath() string {
	if ad := strings.TrimSpace(os.Getenv("APPDATA")); ad != "" {
		return filepath.Join(ad, "Microsoft", "Windows", "Start Menu", "Programs", "nyairo")
	}
	return ""
}

func setAutostartForTarget(targetExe string, enabled bool) error {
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
	return key.SetStringValue(runValueName, `"`+targetExe+`" --hidden`)
}

func writeUninstallRegistry(installDir, targetExe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallRegKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	_ = k.SetStringValue("DisplayName", "nyairo")
	_ = k.SetStringValue("DisplayVersion", versionLabel)
	_ = k.SetStringValue("Publisher", "nyairo")
	_ = k.SetStringValue("DisplayIcon", targetExe)
	_ = k.SetStringValue("InstallLocation", installDir)
	_ = k.SetStringValue("UninstallString", `"`+targetExe+`" --uninstall-ui`)
	_ = k.SetStringValue("QuietUninstallString", `"`+targetExe+`" --uninstall`)
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	_ = k.SetDWordValue("EstimatedSize", 10500)
	return nil
}

func createSetupShortcuts(installDir, targetExe string, createDesktop bool) error {
	smDir := startMenuDirPath()
	if smDir != "" {
		_ = os.MkdirAll(smDir, 0o755)
	}
	deskLnk := desktopShortcutPath()
	if !createDesktop && deskLnk != "" {
		_ = os.Remove(deskLnk)
	}

	psQuote := func(s string) string {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}

	var sb strings.Builder
	sb.WriteString("$ErrorActionPreference = 'SilentlyContinue'\n")
	sb.WriteString("$ws = New-Object -ComObject WScript.Shell\n")
	if smDir != "" {
		mainLnk := filepath.Join(smDir, "nyairo.lnk")
		uninstLnk := filepath.Join(smDir, "卸载 nyairo.lnk")
		sb.WriteString(fmt.Sprintf("$s1 = $ws.CreateShortcut(%s); $s1.TargetPath = %s; $s1.WorkingDirectory = %s; $s1.IconLocation = %s; $s1.Description = 'nyairo · 凪浦日常陪伴桌面端'; $s1.Save()\n",
			psQuote(mainLnk), psQuote(targetExe), psQuote(installDir), psQuote(targetExe+",0")))
		sb.WriteString(fmt.Sprintf("$s2 = $ws.CreateShortcut(%s); $s2.TargetPath = %s; $s2.Arguments = '--uninstall-ui'; $s2.WorkingDirectory = %s; $s2.IconLocation = %s; $s2.Description = '安全卸载 nyairo'; $s2.Save()\n",
			psQuote(uninstLnk), psQuote(targetExe), psQuote(installDir), psQuote(targetExe+",0")))
	}
	if createDesktop && deskLnk != "" {
		sb.WriteString(fmt.Sprintf("$s3 = $ws.CreateShortcut(%s); $s3.TargetPath = %s; $s3.WorkingDirectory = %s; $s3.IconLocation = %s; $s3.Description = 'nyairo · 凪浦日常陪伴桌面端'; $s3.Save()\n",
			psQuote(deskLnk), psQuote(targetExe), psQuote(installDir), psQuote(targetExe+",0")))
	}

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", sb.String())
	hideWindow(cmd)
	_ = cmd.Run()
	return nil
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
	if strings.EqualFold(filepath.Clean(src), filepath.Clean(dst)) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	// 若目标文件已存在，先尝试改名为 .old（Windows 允许重命名正在运行或刚释放的 exe）
	oldPath := dst + ".old"
	_ = os.Remove(oldPath)
	if _, err := os.Stat(dst); err == nil {
		_ = os.Rename(dst, oldPath)
	}

	tmpPath := dst + ".tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Remove(oldPath)
	return nil
}

func performNativeSetup(installDir string, desktopShortcut, autostart bool) (string, error) {
	installDir = filepath.Clean(strings.TrimSpace(installDir))
	if installDir == "" || installDir == "." {
		installDir = defaultInstallDir()
	}
	if len(installDir) < 4 || installDir[1] != ':' || !filepath.IsAbs(installDir) {
		return "", errors.New("请选择有效的本地磁盘绝对路径（例如 C:\\Users\\...\\nyairo）")
	}
	low := strings.ToLower(installDir)
	if len(installDir) <= 3 || low == `c:\windows` || strings.HasPrefix(low, `c:\windows\`) || low == `c:\program files` || low == `c:\program files (x86)` {
		return "", errors.New("请勿直接安装在系统根目录或 Windows 系统目录中")
	}

	selfExe, err := os.Executable()
	if err != nil || selfExe == "" {
		return "", errors.New("无法定位当前安装程序路径")
	}
	targetExe := filepath.Join(installDir, "nyairo.exe")

	// 1. 停止除当前安装器外的其它 nyairo.exe 实例，释放文件占用
	killCmd := exec.Command("taskkill", "/F", "/IM", "nyairo.exe", "/FI", "PID ne "+itoa(os.Getpid()))
	hideWindow(killCmd)
	_ = killCmd.Run()
	time.Sleep(240 * time.Millisecond)

	// 2. 创建目标目录并清理旧版 Inno Setup 遗留文件（彻底告别复古卸载器）
	distDir := filepath.Join(installDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		return "", fmt.Errorf("创建安装目录失败：%w", err)
	}
	for _, legacy := range []string{"unins000.exe", "unins000.dat", "unins000.msg", "wizard-large.bmp", "wizard-small.bmp"} {
		_ = os.Remove(filepath.Join(installDir, legacy))
	}

	// 3. 写入主程序、引导脚本与图标
	if err := copyFileAtomic(selfExe, targetExe, 0o755); err != nil {
		return "", fmt.Errorf("写入主程序失败：%w", err)
	}
	if len(bootstrapScriptEmbedded) > 0 {
		_ = os.WriteFile(filepath.Join(distDir, "bootstrap.sh"), bootstrapScriptEmbedded, 0o700)
	}
	if len(trayIcon) > 0 {
		_ = os.WriteFile(filepath.Join(installDir, "icon.ico"), trayIcon, 0o644)
	}

	// 4. 配置快捷方式、开机自启与系统应用卸载注册表
	_ = setAutostartForTarget(targetExe, autostart)
	_ = createSetupShortcuts(installDir, targetExe, desktopShortcut)
	_ = writeUninstallRegistry(installDir, targetExe)

	return targetExe, nil
}

func handleSilentSetup() {
	defer func() {
		if r := recover(); r != nil {
			writePanic("silent-setup", r, nil)
		}
		os.Exit(0)
	}()
	autoOn := ReadAutostart().Enabled
	_, _ = performNativeSetup(defaultInstallDir(), true, autoOn)
}

func removeShortcutsAndUninstallRegistry() {
	if desk := desktopShortcutPath(); desk != "" {
		_ = os.Remove(desk)
	}
	if sm := startMenuDirPath(); sm != "" {
		_ = os.RemoveAll(sm)
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallRegKeyPath)
}

func isSafeToRemoveInstallDir(dir string) bool {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if len(dir) < 6 || dir[1] != ':' || !filepath.IsAbs(dir) {
		return false
	}
	// 保护开发者源码仓库：只要目录下存在 main.go 或 go.mod，绝不删除
	if _, err := os.Stat(filepath.Join(dir, "main.go")); err == nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
		return false
	}
	return true
}

func programDirCleanupCommand(dir string) (*exec.Cmd, error) {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if !isSafeToRemoveInstallDir(dir) {
		return nil, errors.New("拒绝清理不安全的安装目录")
	}
	// 路径仅作为 PowerShell 字符串数据传入。原生卸载只移除已知文件，
	// 用户保存的文件和非空目录保留；dist 链接也不能成为删除外部文件的入口。
	script := "$installDir = '" + strings.ReplaceAll(dir, "'", "''") + "'\n" + `
Start-Sleep -Seconds 2
$root = Get-Item -LiteralPath $installDir -Force -ErrorAction SilentlyContinue
if ($null -eq $root -or ($root.Attributes -band [IO.FileAttributes]::ReparsePoint)) { exit 0 }
if ([IO.File]::Exists([IO.Path]::Combine($installDir, 'main.go')) -or
    [IO.File]::Exists([IO.Path]::Combine($installDir, 'go.mod'))) { exit 0 }
$files = @(
    'nyairo.exe', 'nyairo.exe.old', 'nyairo.exe.tmp', 'icon.ico',
    'unins000.exe', 'unins000.dat', 'unins000.msg', 'wizard-large.bmp', 'wizard-small.bmp'
)
$dist = [IO.Path]::Combine($installDir, 'dist')
$distItem = Get-Item -LiteralPath $dist -Force -ErrorAction SilentlyContinue
if ($null -ne $distItem -and -not ($distItem.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
    try { [IO.File]::Delete([IO.Path]::Combine($dist, 'bootstrap.sh')) } catch {}
    try { [IO.Directory]::Delete($dist, $false) } catch {}
}
for ($attempt = 0; $attempt -lt 20; $attempt++) {
    $pending = $false
    foreach ($name in $files) {
        $path = [IO.Path]::Combine($installDir, $name)
        try { [IO.File]::Delete($path) } catch {}
        if ([IO.File]::Exists($path)) { $pending = $true }
    }
    if (-not $pending) { break }
    Start-Sleep -Milliseconds 250
}
try { [IO.Directory]::Delete($installDir, $false) } catch {}
exit 0
`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePowerShellUTF16LEBase64(script))
	hideWindow(cmd)
	return cmd, nil
}

func scheduleSelfDeleteProgramDir(dir string) {
	cmd, err := programDirCleanupCommand(dir)
	if err != nil {
		return
	}
	_ = cmd.Start()
}

func handleUninstall(removeProgram bool) {
	defer func() {
		if r := recover(); r != nil {
			writePanic("uninstall", r, nil)
		}
		os.Exit(0)
	}()

	cfg := loadConfig()

	// 1. 清开机自启与快捷方式/注册表
	_ = SetAutostart(false)
	removeShortcutsAndUninstallRegistry()

	// 2. 停网关
	hermes := cfg.Root + "/vendor/hermes/.venv/bin/hermes gateway run"
	script := "pkill -TERM -f " + shellQuote(hermes) + " 2>/dev/null; " +
		"for i in $(seq 1 24); do pgrep -f " + shellQuote(hermes) +
		" >/dev/null 2>&1 || break; sleep 0.25; done; " +
		"pkill -KILL -f " + shellQuote(hermes) + " 2>/dev/null; sleep 0.3; " +
		"echo -n 'left='; pgrep -f " + shellQuote(hermes) + " 2>/dev/null | wc -l"
	_, _ = runBash(cfg.Distro, script, 20*time.Second)
	stopV05Runtime(cfg, nil)

	// 3. 清桌面端运行时文件（窗口几何、WebView2 缓存），保留 WSL 个人档案
	_ = os.Remove(filepath.Join(appDataDir(), "window.json"))
	_ = os.RemoveAll(filepath.Join(appDataDir(), "webview"))
	_ = os.Remove(filepath.Join(appDataDir(), "panic.log"))

	// Inno 已在卸载中时只做后台收尾，由它移除跟踪的程序文件。
	if removeProgram {
		if exe, err := os.Executable(); err == nil && exe != "" {
			scheduleSelfDeleteProgramDir(filepath.Dir(exe))
		}
	}
}
