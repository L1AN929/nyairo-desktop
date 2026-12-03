package main

// rc1 数据源：只读已发布产品真实写出的文件。
//
// 刻意不依赖 components/phone —— 那是未提交的工作区代码。
// 这里全部读 v0.3.0-rc1 会写的东西：
//
//   <profile>/chiyo/runtime-status.json          模块状态（插件自报）
//   <profile>/chiyo/state/life/state/run/life_authority.json   活动权威
//   <profile>/chiyo/state/life/logs/audit/AUDIT_HEALTH.json    审计健康
//   <profile>/chiyo/state/life/logs/native_inbound_observations.jsonl  她收到过什么
//   <profile>/chiyo/state/memory/evidence.sqlite              她记得的事
//   <profile>/state/gateway.heartbeat                         她还活着吗
//
// 全部只读；SQLite 用只读模式打开，绝不建表、不写。

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Paths 是所有数据位的根。全部经 /mnt 映射到 WSL。
type Paths struct {
	Distro  string `json:"distro"`
	Runtime string `json:"runtime,omitempty"` // 原生模式下必须保留，否则查询会回落到 wsl.exe
	Root    string `json:"root"`              // /root/nyairo-rc1
	Profile string `json:"profile"`           // /root/.nyairo-rc1
	Port    int    `json:"port"`
}

// asConfig 让 Paths 也能走 pyExec（两者字段本来就一样）。
// Runtime 必须一起带过去：pyExec 的常驻 worker 与一次性回退都靠它判断原生/ WSL。
func (p Paths) asConfig() Config {
	return Config{Distro: p.Distro, Runtime: p.Runtime, Root: p.Root, Profile: p.Profile, Port: p.Port}
}

func (p Paths) unc(wslPath string) string {
	if filepath.VolumeName(wslPath) != "" {
		return filepath.Clean(wslPath)
	}
	s := strings.TrimPrefix(wslPath, "/")
	s = strings.ReplaceAll(s, "/", `\`)
	return fmt.Sprintf(`\\wsl.localhost\%s\%s`, p.Distro, s)
}

func (p Paths) uncProfile() string { return p.unc(p.Profile) }

// ── 快照：界面一次拿全 ──────────────────────────────────────────

type Snapshot struct {
	At        string       `json:"at"`
	Name      string       `json:"name"`
	Pronoun   string       `json:"pronoun"`
	Alive     bool         `json:"alive"`
	PID       int          `json:"pid"`
	Modules   ModuleState  `json:"modules"`
	Authority *Authority   `json:"authority"`
	Audit     *AuditHealth `json:"audit"`
	Memory    MemoryStats  `json:"memory"`
	Inbound   []Inbound    `json:"inbound"`
	Problems  []string     `json:"problems"`
}

type ModuleState struct {
	Memory        string `json:"memory"`
	Life          string `json:"life"`
	LifeState     string `json:"life_state"`
	Supply        string `json:"supply"`
	SupplyCount   int    `json:"supply_count"`
	WorldBody     string `json:"world_body"`
	WorldLocation string `json:"world_location"`
	WorldPose     string `json:"world_pose"`
	Source        string `json:"source"`
}

type Authority struct {
	PID       int    `json:"pid"`
	Instance  string `json:"instance"`
	Acquired  string `json:"acquired"`
	StoreRoot string `json:"store_root"`
}

type AuditHealth struct {
	State     string `json:"state"`
	At        string `json:"at"`
	WriterPID int    `json:"writer_pid"`
	Alive     bool   `json:"alive"`
	BeatAgeMs int64  `json:"beat_age_ms"`
	Committed int    `json:"records_committed"`
	Accepted  int    `json:"accepted"`
	Gaps      int    `json:"gap_events"`
}

type MemoryStats struct {
	Evidence       int    `json:"evidence"`
	Episodes       int    `json:"episodes"`
	Understandings int    `json:"understandings"`
	Recall         int    `json:"recall"`
	Controls       int    `json:"controls"`
	OpenEpisodes   int    `json:"open_episodes"`
	ClosedEpisodes int    `json:"closed_episodes"`
	LastDecision   string `json:"last_decision"`
	LastAt         string `json:"last_at"`
	LastText       string `json:"last_text"`
	DBError        string `json:"db_error"`
}

type Inbound struct {
	At       string `json:"at"`
	Source   string `json:"source"`
	Event    string `json:"event"`
	Outcome  string `json:"outcome"`
}

// ── 读取 ────────────────────────────────────────────────────────

func readJSONFile(path string, out any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (p Paths) Collect() Snapshot {
	prof := p.uncProfile()
	snap := Snapshot{At: time.Now().Format(time.RFC3339)}

	// 1) 插件自报的模块状态
	var rs struct {
		PID     int `json:"pid"`
		Modules struct {
			Memory string `json:"memory"`
			Life   struct {
				State     string `json:"state"`
				LifeState string `json:"life_state"`
			} `json:"life"`
			Supply struct {
				State            string `json:"state"`
				OpportunityCount int    `json:"opportunity_count"`
				Artifacts        []struct {
					ID    string `json:"id"`
					Title string `json:"title"`
				} `json:"artifacts"`
			} `json:"supply"`
			WorldBody struct {
				State    string          `json:"state"`
				Location json.RawMessage `json:"location"`
				Pose     string          `json:"pose"`
			} `json:"world_body"`
		} `json:"modules"`
		SourceFile string `json:"source_file"`
	}
	if err := readJSONFile(filepath.Join(prof, "chiyo", "runtime-status.json"), &rs); err == nil {
		snap.PID = rs.PID
		locStr := ""
		if len(rs.Modules.WorldBody.Location) > 0 && string(rs.Modules.WorldBody.Location) != "null" {
			var s string
			if json.Unmarshal(rs.Modules.WorldBody.Location, &s) == nil {
				locStr = s
			} else {
				var locObj struct {
					PlaceID string `json:"place_id"`
					AreaID  string `json:"area_id"`
					Name    string `json:"name"`
				}
				if json.Unmarshal(rs.Modules.WorldBody.Location, &locObj) == nil {
					if locObj.Name != "" {
						locStr = locObj.Name
					} else if locObj.PlaceID != "" && locObj.AreaID != "" {
						locStr = locObj.PlaceID + "/" + locObj.AreaID
					} else {
						locStr = locObj.PlaceID + locObj.AreaID
					}
				}
			}
		}
		supCnt := len(rs.Modules.Supply.Artifacts)
		if rs.Modules.Supply.OpportunityCount > supCnt {
			supCnt = rs.Modules.Supply.OpportunityCount
		}
		snap.Modules = ModuleState{
			Memory:        rs.Modules.Memory,
			Life:          rs.Modules.Life.State,
			LifeState:     rs.Modules.Life.LifeState,
			Supply:        rs.Modules.Supply.State,
			SupplyCount:   supCnt,
			WorldBody:     rs.Modules.WorldBody.State,
			WorldLocation: locStr,
			WorldPose:     rs.Modules.WorldBody.Pose,
			Source:        rs.SourceFile,
		}
	} else {
		snap.Problems = append(snap.Problems, "runtime-status 不可读："+shortErr(err))
	}

	// 2) 心跳 —— 判断"她活着"
	var hb struct {
		PID       int     `json:"pid"`
		UpdatedAt string  `json:"updated_at"`
	}
	if err := readJSONFile(filepath.Join(prof, "state", "gateway.heartbeat"), &hb); err == nil {
		snap.PID = hb.PID
		if t, err := time.Parse(time.RFC3339Nano, hb.UpdatedAt); err == nil {
			snap.Alive = time.Since(t) < 90*time.Second
		}
	} else {
		snap.Problems = append(snap.Problems, "heartbeat 不可读")
	}

	// 3) 活动权威
	var au struct {
		PID       int    `json:"pid"`
		Instance  string `json:"instance_id"`
		Acquired  string `json:"acquired_at"`
		StoreRoot string `json:"store_root"`
	}
	if err := readJSONFile(filepath.Join(prof, "chiyo/state/life/state/run/life_authority.json"), &au); err == nil {
		snap.Authority = &Authority{
			PID: au.PID, Instance: au.Instance,
			Acquired: au.Acquired, StoreRoot: au.StoreRoot,
		}
	}

	// 4) 审计健康
	var ah struct {
		State  string `json:"state"`
		At     string `json:"at"`
		Writer struct {
			PID    int   `json:"pid"`
			Alive  bool  `json:"alive"`
			BeatMs int64 `json:"beat_age_ms"`
		} `json:"writer"`
		Queue struct {
			Accepted int `json:"accepted"`
			Gaps     int `json:"gap_events"`
		} `json:"queue"`
		Counters struct {
			Committed int `json:"records_committed"`
		} `json:"counters"`
	}
	if err := readJSONFile(filepath.Join(prof, "chiyo/state/life/logs/audit/AUDIT_HEALTH.json"), &ah); err == nil {
		snap.Audit = &AuditHealth{
			State: ah.State, At: ah.At,
			WriterPID: ah.Writer.PID, Alive: ah.Writer.Alive,
			BeatAgeMs: ah.Writer.BeatMs,
			Committed: ah.Counters.Committed, Accepted: ah.Queue.Accepted,
			Gaps: ah.Queue.Gaps,
		}
	}

	// 5) 记忆
	snap.Memory = p.readMemory()

	// 6) 入站
	snap.Inbound = readInbound(
		filepath.Join(prof, "chiyo/state/life/logs/native_inbound_observations.jsonl"), 30)

	return snap
}

// readMemory 通过 WSL 侧的 python 查询，再把结果读回来。
//
// 为什么不用 Go 直接开 sqlite：
//   数据库在 WSL 文件系统里，经 \\wsl.localhost 用 SQLite 打开不可靠
//   （文件能 stat 到，但 SQLite 的 mmap/lock 在 9P 上会失败）。
//   WSL 侧读是唯一稳的方式，而且天然只读（mode=ro + 不建表）。
const memoryStatsReadScript = `
import base64, json, re, sqlite3
from pathlib import Path
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
base = Path(str(_IN.get("base") or ""))
out = {"evidence": 0, "episodes": 0, "understandings": 0,
       "recall": 0, "controls": 0, "open_episodes": 0,
       "closed_episodes": 0, "last_decision": "",
       "last_at": "", "last_text": "", "db_error": ""}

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

def count_one(db, sql):
    if not db.is_file():
        return 0
    try:
        con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
        try:
            return con.execute(sql).fetchone()[0]
        finally:
            con.close()
    except Exception:
        return 0

ev = base / "evidence.sqlite"
if ev.is_file():
    try:
        con = sqlite3.connect("file:%s?mode=ro" % ev, uri=True)
        try:
            out["evidence"] = con.execute("select count(*) from evidence_events").fetchone()[0]
            row = con.execute("select occurred_at, content from evidence_events "
                              "order by rowid desc limit 1").fetchone()
            if row:
                out["last_at"] = row[0] or ""
                out["last_text"] = _strip_env(row[1] or "")[:200]
        finally:
            con.close()
    except Exception as e:
        out["db_error"] = type(e).__name__

ep_db = base / "episodes.sqlite"
if ep_db.is_file():
    try:
        con = sqlite3.connect("file:%s?mode=ro" % ep_db, uri=True)
        try:
            try:
                out["episodes"] = con.execute("select count(*) from episodes").fetchone()[0]
            except Exception:
                out["episodes"] = 0
            if out["episodes"] == 0:
                try:
                    out["episodes"] = con.execute("select count(*) from episode_evidence").fetchone()[0]
                except Exception:
                    pass
            try:
                out["open_episodes"] = con.execute(
                    "select count(*) from episodes where status='OPEN'").fetchone()[0]
                out["closed_episodes"] = con.execute(
                    "select count(*) from episodes where status='CLOSED'").fetchone()[0]
            except Exception:
                pass
            try:
                row = con.execute(
                    "select decision_json from segment_decisions order by rowid desc limit 1"
                ).fetchone()
                if row and row[0]:
                    out["last_decision"] = (json.loads(row[0]) or {}).get("decision", "")
            except Exception:
                pass
        finally:
            con.close()
    except Exception:
        pass

out["understandings"] = count_one(base / "understandings.sqlite",
                                  "select count(*) from understandings")
out["recall"] = count_one(base / "recall.sqlite", "select count(*) from evaluations")
out["controls"] = count_one(base.parent / "memory-controls.sqlite",
                            "select count(*) from memory_controls")

print(json.dumps(out, ensure_ascii=False))
`

var (
	memStatsMu  sync.Mutex
	memStatsKey string
	memStatsAt  time.Time
	memStatsVal MemoryStats
)

func (p Paths) readMemory() MemoryStats {
	cacheKey := p.Distro + "|" + p.Profile
	memStatsMu.Lock()
	if memStatsKey == cacheKey && time.Since(memStatsAt) < 1500*time.Millisecond {
		cached := memStatsVal
		memStatsMu.Unlock()
		return cached
	}
	memStatsMu.Unlock()

	st := MemoryStats{}
	base := p.Profile + "/chiyo/state/memory"

	script := pyScriptWithInput(memoryStatsReadScript, map[string]any{
		"base": base,
	})

	res, err := pyExec(p.asConfig(), script, 25*time.Second)
	if err != nil {
		st.DBError = shortErr(err)
		return st
	}

	var doc struct {
		Evidence       int    `json:"evidence"`
		Episodes       int    `json:"episodes"`
		Understandings int    `json:"understandings"`
		Recall         int    `json:"recall"`
		Controls       int    `json:"controls"`
		OpenEpisodes   int    `json:"open_episodes"`
		ClosedEpisodes int    `json:"closed_episodes"`
		LastDecision   string `json:"last_decision"`
		LastAt         string `json:"last_at"`
		LastText       string `json:"last_text"`
		DBError        string `json:"db_error"`
	}
	if err := json.Unmarshal([]byte(res), &doc); err != nil {
		st.DBError = "解析失败"
		return st
	}
	st.Evidence = doc.Evidence
	st.Episodes = doc.Episodes
	st.Understandings = doc.Understandings
	st.Recall = doc.Recall
	st.Controls = doc.Controls
	st.OpenEpisodes = doc.OpenEpisodes
	st.ClosedEpisodes = doc.ClosedEpisodes
	st.LastDecision = doc.LastDecision
	st.LastAt = doc.LastAt
	st.LastText = stripInjectedTurnEnvelope(doc.LastText)
	st.DBError = doc.DBError

	memStatsMu.Lock()
	memStatsKey = cacheKey
	memStatsAt = time.Now()
	memStatsVal = st
	memStatsMu.Unlock()
	return st
}

// readInbound 读入站观察的尾部（仅读取文件末尾 64KB，避免随运行天数增长全表扫盘）；半写行跳过。
func readInbound(path string, limit int) []Inbound {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	const tailBytes int64 = 64 * 1024
	var b []byte
	if fi, sErr := f.Stat(); sErr == nil && fi.Size() > tailBytes {
		if _, seekErr := f.Seek(fi.Size()-tailBytes, io.SeekStart); seekErr == nil {
			raw, rErr := io.ReadAll(io.LimitReader(f, tailBytes+4096))
			if rErr != nil {
				return nil
			}
			// 丢掉截断的首行半截
			if nl := strings.IndexByte(string(raw), '\n'); nl >= 0 && nl+1 < len(raw) {
				b = raw[nl+1:]
			} else {
				b = raw
			}
		}
	}
	if b == nil {
		var rErr error
		b, rErr = io.ReadAll(io.LimitReader(f, 2<<20))
		if rErr != nil {
			return nil
		}
	}
	lines := strings.Split(string(b), "\n")
	out := make([]Inbound, 0, limit)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec struct {
			At       string `json:"occurred_at"`
			Source   string `json:"source"`
			Event    string `json:"event_type"`
			Outcome  string `json:"outcome"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue // 半写行
		}
		out = append(out, Inbound{At: rec.At, Source: rec.Source,
			Event: rec.Event, Outcome: rec.Outcome})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At })
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
