package main

// 对话历史：从 rc1 自己的会话库读，界面打开时恢复上次聊到哪。
//
// 数据在 <profile>/state.db 的 messages 表（不是 memory 库）。
// 和记忆一样，经 WSL 侧 Python 查询再读 JSON —— UNC 上开 SQLite 不可靠。
//
// 只读。不改任何东西。

import (
	"encoding/json"
	"strings"
	"time"
)

type ChatMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
	At   string `json:"at"`
}

type ChatHistory struct {
	Session  string        `json:"session"`
	Messages []ChatMessage `json:"messages"`
	Error    string        `json:"error"`
}

const historyReadScript = `
import base64, json, re, sqlite3, datetime
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
db = Path(str(_IN.get("prof") or "")) / "state.db"
sid = str(_IN.get("sid") or "")
limit = int(_IN.get("limit") or 80)
res = {"messages": [], "error": ""}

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

if not db.is_file():
    res["error"] = "没有会话库"
    print(json.dumps(res, ensure_ascii=False)); raise SystemExit

try:
    con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
    con.row_factory = sqlite3.Row
    rows = con.execute(
        "select role, content, timestamp from messages "
        "where session_id = ? and active = 1 "
        "and role in ('user','assistant') "
        "and trim(coalesce(content, '')) != '' "
        "order by id desc limit ?", (sid, limit)).fetchall()
    con.close()
except Exception as e:
    res["error"] = type(e).__name__
    print(json.dumps(res, ensure_ascii=False)); raise SystemExit

def ts(v):
    try:
        return datetime.datetime.fromtimestamp(float(v), datetime.timezone.utc).isoformat()
    except Exception:
        return ""

for r in reversed(rows):
    txt = _strip_env(r["content"] or "").strip()
    if not txt:
        continue
    res["messages"].append({"role": r["role"], "text": txt, "at": ts(r["timestamp"])})

print(json.dumps(res, ensure_ascii=False))
`

// readHistory 取某个会话最近 limit 条消息（按时间正序返回）。
func (p Paths) readHistory(sessionID string, limit int) ChatHistory {
	out := ChatHistory{Session: sessionID}

	script := pyScriptWithInput(historyReadScript, map[string]any{
		"prof":  p.Profile,
		"sid":   sessionID,
		"limit": limit,
	})

	res, err := pyExec(p.asConfig(), script, 25*time.Second)
	if err != nil {
		out.Error = shortErr(err)
		return out
	}

	var doc struct {
		Messages []ChatMessage `json:"messages"`
		Error    string        `json:"error"`
	}
	if err := json.Unmarshal([]byte(res), &doc); err != nil {
		out.Error = "解析失败"
		return out
	}
	cleaned := make([]ChatMessage, 0, len(doc.Messages))
	for _, m := range doc.Messages {
		m.Text = strings.TrimSpace(stripInjectedTurnEnvelope(m.Text))
		if m.Text == "" {
			continue
		}
		cleaned = append(cleaned, m)
	}
	out.Messages = cleaned
	out.Error = doc.Error
	return out
}
