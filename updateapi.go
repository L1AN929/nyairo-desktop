package main

// 升级的 HTTP 接口。
//
// 状态机：idle → checking → available/uptodate → downloading → ready → installing
// 每一步都能被界面查询，失败带原因。

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type updState struct {
	mu sync.Mutex

	phase    string // idle|checking|available|uptodate|downloading|ready|installing|error
	status   UpdateStatus
	progress int // 0-100
	detail   string
	err      string
	ready    string // 下载好的安装包路径

	// 下载进度可能超出 100（服务端没给 Content-Length），用"已下载字节"另报
	doneBytes  int64
	totalBytes int64
}

var gUpd = &updState{phase: "idle"}

func (u *updState) snap() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return map[string]any{
		"phase":       u.phase,
		"current":     u.status.Current,
		"latest":      u.status.Latest,
		"available":   u.status.Available,
		"mandatory":   u.status.Mandatory,
		"notes":       u.status.Notes,
		"source":      u.status.Source,
		"progress":    u.progress,
		"detail":      u.detail,
		"error":       u.err,
		"ready":       u.ready != "",
		"done_bytes":  u.doneBytes,
		"total_bytes": u.totalBytes,
	}
}

func (u *updState) set(phase, detail string) {
	u.mu.Lock()
	u.phase = phase
	u.detail = detail
	u.mu.Unlock()
}

// handleUpdateCheck 检查更新（仅允许 POST，配合本机 CSRF 守卫防止外部触发出站请求）。
func (d *Desktop) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false})
		return
	}
	gUpd.mu.Lock()
	if gUpd.phase == "checking" || gUpd.phase == "downloading" || gUpd.phase == "installing" {
		gUpd.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": false, "reason": "正在进行中"})
		return
	}
	gUpd.phase = "checking"
	gUpd.detail = "正在检查…"
	gUpd.mu.Unlock()
	go func() {
		st := CheckUpdate(versionLabel)
		gUpd.mu.Lock()
		gUpd.status = st
		gUpd.err = st.Error
		if gUpd.ready != "" {
			_ = os.Remove(gUpd.ready)
		}
		if stale, globErr := filepath.Glob(filepath.Join(appDataDir(), "updates", "nyairo-update-*.exe")); globErr == nil {
			for _, f := range stale {
				_ = os.Remove(f)
			}
		}
		gUpd.ready = "" // 每次检查都丢掉上次下载好的包，避免装到旧东西
		gUpd.progress = 0
		gUpd.doneBytes, gUpd.totalBytes = 0, 0
		switch {
		case st.Source == "":
			// 没配更新源：这不是"已是最新"，也不是错误，是"还没设"
			gUpd.phase = "unconfigured"
			gUpd.detail = "未配置更新源"
		case st.Error != "":
			gUpd.phase = "error"
			gUpd.detail = st.Error
		case st.Available:
			gUpd.phase = "available"
			gUpd.detail = "有新版本 " + st.Latest
		default:
			gUpd.phase = "uptodate"
			gUpd.detail = "已是最新版本"
		}
		gUpd.mu.Unlock()
	}()
	writeJSON(w, 200, map[string]any{"ok": true, "started": true})
}

// handleUpdateDownload 下载并校验。
func (d *Desktop) handleUpdateDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false})
		return
	}

	gUpd.mu.Lock()
	if gUpd.phase == "checking" || gUpd.phase == "downloading" || gUpd.phase == "installing" || gUpd.phase == "ready" {
		gUpd.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": false, "reason": "正在进行中"})
		return
	}
	if !gUpd.status.Available {
		gUpd.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": false, "reason": "没有可用更新，请先检查"})
		return
	}
	m := UpdateManifest{
		Version: gUpd.status.Latest,
		URL:     gUpd.status.URL,
		SHA256:  gUpd.status.SHA256,
		Size:    gUpd.status.Size,
		Notes:   gUpd.status.Notes,
	}
	gUpd.phase = "downloading"
	gUpd.progress = 0
	gUpd.doneBytes, gUpd.totalBytes = 0, m.Size
	gUpd.detail = "正在下载…"
	gUpd.err = ""
	gUpd.mu.Unlock()

	go func() {
		path, err := DownloadUpdate(m, func(done, total int64) {
			gUpd.mu.Lock()
			gUpd.doneBytes = done
			gUpd.totalBytes = total
			if total > 0 {
				p := int(done * 100 / total)
				if p > 99 {
					p = 99
				}
				gUpd.progress = p
			}
			gUpd.mu.Unlock()
		})
		gUpd.mu.Lock()
		defer gUpd.mu.Unlock()
		if err != nil {
			gUpd.phase = "error"
			gUpd.err = shortErr(err)
			gUpd.detail = "下载或校验失败"
			gUpd.ready = ""
			return
		}
		gUpd.phase = "ready"
		gUpd.progress = 100
		gUpd.detail = "已下载并校验通过"
		gUpd.ready = path
	}()

	writeJSON(w, 200, map[string]any{"ok": true, "started": true})
}

// handleUpdateInstall 安装（会退出本进程让安装器接管）。
func (d *Desktop) handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false})
		return
	}
	gUpd.mu.Lock()
	path := gUpd.ready
	phase := gUpd.phase
	expectedSHA := gUpd.status.SHA256
	expectedSize := gUpd.status.Size

	if phase != "ready" || path == "" {
		gUpd.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": false, "reason": "还没有下载好的更新"})
		return
	}

	gUpd.phase = "installing"
	gUpd.detail = "正在安装，程序会自动重启…"
	gUpd.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true, "installing": true})

	if err := InstallVerifiedUpdate(path, expectedSHA, expectedSize); err != nil {
		gUpd.mu.Lock()
		gUpd.phase = "error"
		gUpd.ready = ""
		gUpd.err = shortErr(err)
		gUpd.mu.Unlock()
	}
}

// handleUpdateState 查询进度。
func (d *Desktop) handleUpdateState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, gUpd.snap())
}

// ── 启动时静默检查 ──────────────────────────────────────────────

// startUpdatePolling 在启动后延迟检查一次；不打扰用户，只在有新版本时标记。
func startUpdatePolling() {
	go guard("update.poll", func() {
		time.Sleep(20 * time.Second)
		st := CheckUpdate(versionLabel)
		gUpd.mu.Lock()
		if st.Error == "" && st.Available && gUpd.phase == "idle" {
			gUpd.status = st
			gUpd.phase = "available"
			gUpd.detail = "有新版本 " + st.Latest
		}
		gUpd.mu.Unlock()
	})
}

// 让 JSON 编解码器能识别 manifest（供开发期生成 latest.json）
var _ = json.Marshal
var _ = os.Remove
