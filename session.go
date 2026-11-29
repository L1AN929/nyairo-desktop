package main

// 会话控制。
//
// 产品现实：
//   长期记忆固化在 v0.3.0-rc1 里是断的（分段判定被写死成保守型，永不给段划界），
//   所以"过一天还记得"实际靠的是【会话历史】—— 同一个 session_id 下，
//   rc1 会把整段对话带进上下文。
//
//   实测：nyairo-desktop 会话积累 20+ 条消息后，她能准确说出最早那几轮的内容。
//
// 因此软件必须给使用者一个显式的"换一段对话"的开关，
// 而不是假装长期记忆在自动工作。
//
// session id 存在 profile 里（跟她的数据一起走），卸载重装不丢。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type sessionFile struct {
	ID        string `json:"id"`
	StartedAt string `json:"started_at"`
}

var validSessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_:@.\-]{1,120}$`)

func (c Config) sessionPath() string {
	return filepath.Join(c.uncProfile(), ".nyairo-session.json")
}

func (c Config) sessionTitlesPath() string {
	return filepath.Join(c.uncProfile(), ".nyairo-sessions-meta.json")
}

func (c Config) readSessionTitles() map[string]string {
	m := map[string]string{}
	b, err := os.ReadFile(c.sessionTitlesPath())
	if err != nil {
		return m
	}
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]string{}
	}
	return m
}

func (c Config) writeSessionTitles(m map[string]string) error {
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	dst := c.sessionTitlesPath()
	_ = os.MkdirAll(filepath.Dir(dst), 0o700)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		wErr := os.WriteFile(dst, out, 0o600)
		_ = os.Remove(tmp)
		return wErr
	}
	return nil
}

// CurrentSession 返回当前会话 id；没有就建一个并落盘。
func (c Config) CurrentSession() string {
	b, err := os.ReadFile(c.sessionPath())
	if err == nil {
		var sf sessionFile
		if json.Unmarshal(b, &sf) == nil && strings.TrimSpace(sf.ID) != "" {
			return sf.ID
		}
	}
	// 首次：沿用固定 id，保持和旧版本兼容
	return c.ensureSession("nyairo-desktop")
}

func (c Config) ensureSession(id string) string {
	sf := sessionFile{ID: id, StartedAt: time.Now().Format(time.RFC3339)}
	out, _ := json.MarshalIndent(sf, "", "  ")
	dst := c.sessionPath()
	_ = os.MkdirAll(filepath.Dir(dst), 0o700)
	tmp := dst + ".tmp"
	if os.WriteFile(tmp, out, 0o600) == nil {
		if os.Rename(tmp, dst) != nil {
			_ = os.WriteFile(dst, out, 0o600)
			_ = os.Remove(tmp)
		}
	}
	return id
}

// NewSession 开一段新对话，返回新 id。
func (c Config) NewSession() string {
	id := fmt.Sprintf("nyairo-%s", time.Now().Format("20060102-150405"))
	return c.ensureSession(id)
}

// SessionInfo 给界面看。
type SessionInfo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	StartedAt string `json:"started_at"`
	UpdatedAt string `json:"updated_at"`
	Messages  int    `json:"messages"`
	Preview   string `json:"preview"`
	Current   bool   `json:"current"`
}

func (c Config) SessionInfoOf(id string) SessionInfo {
	titles := c.readSessionTitles()
	cur := c.CurrentSession()
	info := SessionInfo{ID: id, Title: titles[id], Current: id == cur}
	if b, err := os.ReadFile(c.sessionPath()); err == nil {
		var sf sessionFile
		if json.Unmarshal(b, &sf) == nil && sf.ID == id {
			info.StartedAt = sf.StartedAt
		}
	}
	hist := c.Paths().readHistory(id, 500)
	info.Messages = len(hist.Messages)
	if n := len(hist.Messages); n > 0 {
		last := hist.Messages[n-1]
		info.UpdatedAt = last.At
		cleanLast := stripInjectedTurnEnvelope(last.Text)
		r := []rune(strings.Join(strings.Fields(cleanLast), " "))
		if len(r) > 48 {
			info.Preview = string(r[:48]) + "…"
		} else {
			info.Preview = string(r)
		}
		if info.Title == "" {
			for _, m := range hist.Messages {
				cleanTxt := strings.TrimSpace(stripInjectedTurnEnvelope(m.Text))
				if m.Role == "user" && cleanTxt != "" {
					tr := []rune(strings.Join(strings.Fields(cleanTxt), " "))
					if len(tr) > 18 {
						info.Title = string(tr[:18]) + "…"
					} else {
						info.Title = string(tr)
					}
					break
				}
			}
		}
	}
	if info.Title == "" {
		if id == "nyairo-desktop" {
			info.Title = "默认对话"
		} else {
			info.Title = id
		}
	}
	return info
}

// SwitchSession 切换当前桌面会话到指定 session_id。
func (c Config) SwitchSession(id string) (SessionInfo, error) {
	id = strings.TrimSpace(id)
	if !validSessionIDRe.MatchString(id) {
		return SessionInfo{}, errors.New("无效的会话标识")
	}
	c.ensureSession(id)
	return c.SessionInfoOf(id), nil
}

// RenameSession 为某个会话设置自定义标题（空串表示清除自定义标题）。
func (c Config) RenameSession(id, title string) error {
	id = strings.TrimSpace(id)
	if !validSessionIDRe.MatchString(id) {
		return errors.New("无效的会话标识")
	}
	title = strings.TrimSpace(title)
	if len([]rune(title)) > 40 {
		return errors.New("会话名称最多 40 个字")
	}
	titles := c.readSessionTitles()
	if title == "" {
		delete(titles, id)
	} else {
		titles[id] = title
	}
	return c.writeSessionTitles(titles)
}

const listSessionsScript = `
import base64, json, re, sqlite3, datetime
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
db = Path(str(_IN.get("prof") or "")) / "state.db"
limit = int(_IN.get("limit") or 40)
out = {"sessions": []}
if not db.is_file():
    print(json.dumps(out, ensure_ascii=False)); raise SystemExit

_ENV_RE_1 = re.compile(r"^\[当前真实处境与自主节律（非对方台词[^\]]*）\][\s\S]*?【伴侣此刻发来的原话】\r?\n")
_ENV_RE_2 = re.compile(r"^\[当前真实处境与自主节律（非对方台词[^\]]*）\]\r?\n[\s\S]*?\r?\n\r?\n")
_ENV_RE_3 = re.compile(r"^【伴侣此刻发来的原话】\r?\n")

def _strip_env(s):
    s = str(s or "")
    for _ in range(8):
        nxt = _ENV_RE_1.sub("", s, count=1)
        if nxt == s:
            nxt = _ENV_RE_2.sub("", s, count=1)
        if nxt == s:
            nxt = _ENV_RE_3.sub("", s, count=1)
        if nxt == s:
            break
        s = nxt.lstrip("\r\n")
    return s

def ts(v):
    try:
        return datetime.datetime.fromtimestamp(float(v), datetime.timezone.utc).isoformat()
    except Exception:
        return ""

try:
    con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
    con.row_factory = sqlite3.Row
    rows = con.execute("""
        SELECT session_id,
               COUNT(*) AS cnt,
               MIN(timestamp) AS min_ts,
               MAX(timestamp) AS max_ts
        FROM messages
        WHERE active = 1 AND role IN ('user', 'assistant') AND TRIM(COALESCE(content, '')) != '' AND session_id IS NOT NULL AND session_id != ''
        GROUP BY session_id
        ORDER BY max_ts DESC
        LIMIT ?
    """, (limit,)).fetchall()
    for r in rows:
        sid = r["session_id"]
        last = con.execute(
            "SELECT content FROM messages WHERE session_id = ? AND active = 1 AND role IN ('user','assistant') AND TRIM(COALESCE(content, '')) != '' ORDER BY id DESC LIMIT 1",
            (sid,)
        ).fetchone()
        first_u = con.execute(
            "SELECT content FROM messages WHERE session_id = ? AND active = 1 AND role = 'user' ORDER BY id ASC LIMIT 1",
            (sid,)
        ).fetchone()
        last_clean = _strip_env((last["content"] if last else "") or "")
        first_clean = _strip_env((first_u["content"] if first_u else "") or "")
        preview = " ".join(last_clean.split())[:60]
        first_txt = " ".join(first_clean.split())[:24]
        out["sessions"].append({
            "id": sid,
            "messages": int(r["cnt"] or 0),
            "started_at": ts(r["min_ts"]),
            "updated_at": ts(r["max_ts"]),
            "preview": preview,
            "auto_title": first_txt,
        })
    con.close()
except Exception:
    pass
print(json.dumps(out, ensure_ascii=False))
`

// ListSessions 聚合 state.db 中的全部活跃会话与当前活跃会话。
func (c Config) ListSessions(limit int) []SessionInfo {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	cur := c.CurrentSession()
	titles := c.readSessionTitles()

	script := pyScriptWithInput(listSessionsScript, map[string]any{
		"prof":  c.Profile,
		"limit": limit,
	})

	type rowDoc struct {
		ID        string `json:"id"`
		Messages  int    `json:"messages"`
		StartedAt string `json:"started_at"`
		UpdatedAt string `json:"updated_at"`
		Preview   string `json:"preview"`
		AutoTitle string `json:"auto_title"`
	}
	var parsed struct {
		Sessions []rowDoc `json:"sessions"`
	}
	if raw, err := pyExec(c, script, 15*time.Second); err == nil {
		_ = json.Unmarshal([]byte(raw), &parsed)
	}

	seen := map[string]bool{}
	var result []SessionInfo
	for _, r := range parsed.Sessions {
		if r.ID == "" || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		autoClean := strings.TrimSpace(stripInjectedTurnEnvelope(r.AutoTitle))
		prevClean := strings.TrimSpace(stripInjectedTurnEnvelope(r.Preview))
		ttl := titles[r.ID]
		if ttl == "" {
			if autoClean != "" {
				ar := []rune(autoClean)
				if len(ar) > 18 {
					ttl = string(ar[:18]) + "…"
				} else {
					ttl = string(ar)
				}
			} else if r.ID == "nyairo-desktop" {
				ttl = "默认对话"
			} else {
				ttl = r.ID
			}
		}
		result = append(result, SessionInfo{
			ID:        r.ID,
			Title:     ttl,
			StartedAt: r.StartedAt,
			UpdatedAt: r.UpdatedAt,
			Messages:  r.Messages,
			Preview:   prevClean,
			Current:   r.ID == cur,
		})
	}

	if cur != "" && !seen[cur] {
		ttl := titles[cur]
		if ttl == "" {
			if cur == "nyairo-desktop" {
				ttl = "默认对话"
			} else {
				ttl = "新对话"
			}
		}
		var started string
		if b, err := os.ReadFile(c.sessionPath()); err == nil {
			var sf sessionFile
			if json.Unmarshal(b, &sf) == nil && sf.ID == cur {
				started = sf.StartedAt
			}
		}
		result = append([]SessionInfo{{
			ID:        cur,
			Title:     ttl,
			StartedAt: started,
			Messages:  0,
			Preview:   "尚未发送消息",
			Current:   true,
		}}, result...)
	}
	return result
}
