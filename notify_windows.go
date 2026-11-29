package main

// notify_windows.go：Windows 原生托盘静默气泡通知（WinRT Toast Notification）
// 安全红线：
//   - 标题与正文先移除控制字符并强制 XML 实体转义（escapeToastXML），绝无 XML 注入；
//   - 完整 XML 通过 Base64 传入，且整段 PowerShell 脚本经 UTF-16LE Base64 -EncodedCommand 调用，零命令注入、零变量拼接；
//   - 强制走 hideWindow(cmd)（CREATE_NO_WINDOW）+ 异步超时保护，绝不弹出黑框或阻塞托盘消息循环。

import (
	"context"
	"encoding/base64"
	"os/exec"
	"strings"
	"time"
	"unicode/utf16"
)

func sanitizeToastText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\r':
			continue
		case r == '\n' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7F:
			continue
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.TrimSpace(b.String())
	if maxRunes > 0 {
		rs := []rune(clean)
		if len(rs) > maxRunes {
			clean = string(rs[:maxRunes]) + "…"
		}
	}
	return clean
}

func escapeToastXML(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

func buildToastXML(title, body string) string {
	cleanTitle := escapeToastXML(sanitizeToastText(title, 64))
	cleanBody := escapeToastXML(sanitizeToastText(body, 180))
	if cleanTitle == "" {
		cleanTitle = "nyairo"
	}
	if cleanBody == "" {
		cleanBody = "收到一条新的日常留言"
	}
	return `<toast><visual><binding template="ToastGeneric"><text>` + cleanTitle + `</text><text>` + cleanBody + `</text></binding></visual><audio silent="true"/></toast>`
}

func encodePowerShellUTF16LEBase64(script string) string {
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// triggerWindowsToastAsync 在窗口已最小化/关闭驻留托盘时触发静默非阻塞 Windows 原生通知。
func triggerWindowsToastAsync(title, body string) {
	xmlPayload := buildToastXML(title, body)
	xmlB64 := base64.StdEncoding.EncodeToString([]byte(xmlPayload))
	psScript := `$ErrorActionPreference = 'SilentlyContinue'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
$xmlStr = [System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('` + xmlB64 + `'))
$doc = New-Object Windows.Data.Xml.Dom.XmlDocument
$doc.LoadXml($xmlStr)
$toast = [Windows.UI.Notifications.ToastNotification]::new($doc)
try {
  [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('nyairo').Show($toast)
} catch {
  [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show($toast)
}
`
	encCmd := encodePowerShellUTF16LEBase64(psScript)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		cmd := exec.CommandContext(
			ctx,
			"powershell.exe",
			"-NoProfile",
			"-NonInteractive",
			"-WindowStyle", "Hidden",
			"-ExecutionPolicy", "Bypass",
			"-EncodedCommand", encCmd,
		)
		hideWindow(cmd)
		_ = cmd.Run()
	}()
}
