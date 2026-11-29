package main

// 记忆明细：把证据库里的条目逐条读出来。
//
// 为什么要有：只显示"23 条证据"等于看不到。使用者应该能翻她到底记住了什么。
//
// 数据源仍是 WSL 侧的 evidence.sqlite，只读。
//
// 一个诚实的事实：这些 evidence 的 speaker 全是 user ——
// rc1 的设计是「生成不等于送达」，没有平台送达回执就不给她自己写 assistant 证据。
// 所以这里如实标出来源，不假装她记录了自己的话。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type EvidenceItem struct {
	ID         string `json:"id"`
	At         string `json:"at"`
	Speaker    string `json:"speaker"`
	Origin     string `json:"origin"`
	Epistemic  string `json:"epistemic"`
	Status     string `json:"status"`
	Text       string `json:"text"`
	Corrected  bool   `json:"corrected"`
	Suppressed bool   `json:"suppressed"`
}

type EvidencePage struct {
	Total int            `json:"total"`
	Shown int            `json:"shown"`
	Items []EvidenceItem `json:"items"`
	Error string         `json:"error"`
}

const evidenceReadScript = `
import base64, json, re, sqlite3
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
prof = Path(str(_IN.get("prof") or ""))
limit = int(_IN.get("limit") or 100)
db = prof / "chiyo/state/memory/evidence.sqlite"
ctrl_db = prof / "chiyo/state/memory-controls.sqlite"
res = {"total": 0, "items": [], "error": ""}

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
    print(json.dumps(res, ensure_ascii=False)); raise SystemExit

blocked_events = set()
corrected_map = {}

try:
    con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
    res["total"] = con.execute("select count(*) from evidence_events").fetchone()[0]
    if ctrl_db.is_file():
        try:
            cc = sqlite3.connect("file:%s?mode=ro" % ctrl_db, uri=True)
            crows = cc.execute(
                "select kind, target_event, replacement_event from memory_controls order by rowid"
            ).fetchall()
            cc.close()
            for kind, target_id, repl_id in crows:
                trow = con.execute(
                    "select turn_id, conversation_id from evidence_events where event_id=?",
                    (target_id,)
                ).fetchone()
                if trow:
                    sibs = con.execute(
                        "select event_id from evidence_events where conversation_id=? and turn_id=?",
                        (trow[1], trow[0])
                    ).fetchall()
                    for (sid,) in sibs:
                        blocked_events.add(str(sid))
                else:
                    blocked_events.add(str(target_id))
                if kind == "CORRECT" and repl_id:
                    rrow = con.execute(
                        "select content from evidence_events where event_id=?",
                        (repl_id,)
                    ).fetchone()
                    if rrow and rrow[0]:
                        parts = str(rrow[0]).split(maxsplit=3)
                        txt = parts[3] if (len(parts) == 4 and parts[0] in ("/memory", "/chiyo_memory") and parts[1] == "correct") else str(rrow[0])
                        corrected_map[str(repl_id)] = txt
        except Exception:
            pass

    rows = con.execute(
        "select event_id, occurred_at, speaker, source_origin, epistemic_role, "
        "delivery_status, content from evidence_events "
        "order by rowid desc limit ?", (limit,)).fetchall()
    con.close()
except Exception as e:
    res["error"] = type(e).__name__
    print(json.dumps(res, ensure_ascii=False)); raise SystemExit

for r in rows:
    eid = str(r[0] or "")
    raw_txt = str(r[6] or "")
    corrected = False
    if eid in corrected_map and eid not in blocked_events:
        txt = corrected_map[eid]
        corrected = True
    else:
        txt = raw_txt
    txt = _strip_env(txt)
    clean_raw = _strip_env(raw_txt)
    is_cmd = raw_txt.startswith("/memory ") or raw_txt.startswith("/chiyo_memory ") or clean_raw.startswith("/memory ") or clean_raw.startswith("/chiyo_memory ")
    suppressed = (eid in blocked_events) or (is_cmd and not corrected)
    res["items"].append({
        "id": eid,
        "at": r[1] or "",
        "speaker": r[2] or "",
        "origin": r[3] or "",
        "epistemic": r[4] or "",
        "status": r[5] or "",
        "text": txt[:400],
        "corrected": corrected,
        "suppressed": suppressed,
    })

print(json.dumps(res, ensure_ascii=False))
`

// readEvidence 读最近 limit 条证据（时间倒序），并投影 memory-controls.sqlite 的纠正与停止召回状态。
func (p Paths) readEvidence(limit int) EvidencePage {
	out := EvidencePage{Items: []EvidenceItem{}}
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	if _, stErr := os.Stat(filepath.Join(p.uncProfile(), "chiyo", "state", "memory", "evidence.sqlite")); os.IsNotExist(stErr) {
		return out
	}

	script := pyScriptWithInput(evidenceReadScript, map[string]any{
		"prof":  p.Profile,
		"limit": limit,
	})

	res, err := pyExec(p.asConfig(), script, 25*time.Second)
	if err != nil {
		out.Error = shortErr(err)
		return out
	}

	var doc struct {
		Total int            `json:"total"`
		Items []EvidenceItem `json:"items"`
		Error string         `json:"error"`
	}
	if err := json.Unmarshal([]byte(res), &doc); err != nil {
		out.Error = "解析失败"
		return out
	}
	items := doc.Items
	if items == nil {
		items = []EvidenceItem{}
	}
	for i := range items {
		items[i].Text = stripInjectedTurnEnvelope(items[i].Text)
	}
	out.Total = doc.Total
	out.Items = items
	out.Shown = len(items)
	out.Error = doc.Error
	return out
}
