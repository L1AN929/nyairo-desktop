package main

// v05_extra.go：v0.5.1 扩展能力桥接
//   - 自主生活运行控制（受控窗口、暂停/继续、停止）
//   - 相册真实字节流图片读取、本地图片/场景留影导入、AI 场景相机拍照
//   - 共读工作台（读物导入/首次自动绑定 Supply、翻页读取、保存书签停点、写笔记与标疑问）
//   - 作品版本推进（续写新版本、历史版本列表、版本正文与差异对比、归档）
//   - 经验记忆、M1/M2 固化摘要、决策脉络与世界认知核验
//   - 本地来访邀约、分享收件箱、研究资料库与共同实践工作台
//
// 严格遵守 v0.5.1 契约：
//   1. 所有请求体严格按 PhoneHTTPServer 字段白名单构造，绝不夹带未知键或客户端身份字段。
//   2. 绝不代理或暴露 diary_entry 私密日记正文。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var safeProtoIDRe = regexp.MustCompile(`^[A-Za-z0-9._:\-]{1,200}$`)

var (
	livingWinMu   sync.Mutex
	livingWinBusy bool
	livingWinLast map[string]any
)

const v05LivingPauseScript = `
import base64, json, sys
from pathlib import Path
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
paused = bool(_IN.get("paused"))
for p in [root, root / "components", root / "components/life/scripts"]:
    sys.path.insert(0, str(p))
from components.phone import living
res = living.set_paused(day_root, paused)
print(json.dumps(res, ensure_ascii=False))
`

const v05LivingWindowScript = `
import base64, json, os, sys
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
prof = Path(str(_IN.get("prof") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
dur = int(_IN.get("dur") or 90)
max_req = int(_IN.get("max_req") or 1)
for p in [root, root / "components", root / "components/life/scripts"]:
    sys.path.insert(0, str(p))

try:
    import profile_model_config as pmc
    loaded = pmc.load_profile_model_env(prof)
    if isinstance(loaded, dict):
        for k, v in (loaded.get("env") or loaded).items():
            if isinstance(k, str) and isinstance(v, str) and v:
                os.environ.setdefault(k, v)
except Exception:
    pass

env_file = prof / ".env"
if env_file.is_file():
    for line in env_file.read_text(encoding="utf-8", errors="ignore").splitlines():
        s = line.strip()
        if not s or s.startswith("#") or "=" not in s:
            continue
        k, _, v = s.partition("=")
        k, v = k.strip(), v.strip().strip('"').strip("'")
        if k and v:
            os.environ.setdefault(k, v)

os.environ.setdefault("WORLD_BODY_INTENT_MUTATION_GATE", "canonical")

from components.phone import living
rep = living.run_bounded_window(day_root, duration_seconds=dur, max_new_requests=max_req)
print(json.dumps(rep, ensure_ascii=False))
`

const v05ReadingBindScript = `
import base64, json, os, sys
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
title = str(_IN.get("title") or "共读读物")
content = str(_IN.get("content") or "")
op_key = str(_IN.get("op_key") or "")
rebind = bool(_IN.get("rebind"))

for p in [root, root / "components", root / "components/life/scripts"]:
    sys.path.insert(0, str(p))

import one_day_life as odl

inst_file = day_root / "instance.json"
if not inst_file.is_file():
    print(json.dumps({"ok": False, "reason": "INSTANCE_MISSING"}, ensure_ascii=False))
    raise SystemExit
inst = json.loads(inst_file.read_text(encoding="utf-8"))
if inst.get("reading_artifact_id") and not rebind:
    print(json.dumps({"ok": True, "already_bound": True, "artifact_id": inst["reading_artifact_id"]}, ensure_ascii=False))
    raise SystemExit

sock = inst["supply_socket"]
grant_id = inst["artifact_grant_id"]
subj = inst.get("subject") or "chiyo"
ws_id = inst["workspace_id"]

res = odl.supply_call(sock, {
    "op": "create_artifact",
    "grant_id": grant_id,
    "operation_key": op_key,
    "artifact": {
        "subject_id": subj,
        "workspace_id": ws_id,
        "title": title,
        "content": content,
    },
})
if str(res.get("status")) != "OK" or not res.get("artifact_id"):
    print(json.dumps({"ok": False, "reason": str(res.get("detail") or res.get("status") or "SUPPLY_REFUSED")}, ensure_ascii=False))
    raise SystemExit

aid = str(res["artifact_id"])
inst["reading_artifact_id"] = aid
tmp = inst_file.with_name(inst_file.name + ".tmp")
tmp.write_text(json.dumps(inst, ensure_ascii=False, sort_keys=True, indent=2), encoding="utf-8")
os.replace(tmp, inst_file)

od_file = day_root / "one-day" / "instance.json"
if od_file.is_file():
    od = json.loads(od_file.read_text(encoding="utf-8"))
    od["reading_artifact_id"] = aid
    env_map = dict(od.get("env") or {})
    env_map["CHIYO_LIFE_READING_ARTIFACT_ID"] = aid
    od["env"] = env_map
    otmp = od_file.with_name(od_file.name + ".tmp")
    otmp.write_text(json.dumps(od, ensure_ascii=False, sort_keys=True, indent=2), encoding="utf-8")
    os.replace(otmp, od_file)

print(json.dumps({"ok": True, "bound": True, "artifact_id": aid, "version_id": res.get("version_id")}, ensure_ascii=False))
`

const v05DisclosureGrantScript = `
import base64, json, os, sys
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
src_aid = str(_IN.get("source_artifact_id") or "").strip()
src_vid = str(_IN.get("source_version_id") or "").strip()
op_key = str(_IN.get("op_key") or "").strip()

if not src_aid or not src_vid:
    print(json.dumps({"ok": True, "skipped": True, "reason": "NO_SOURCE_IDS"}, ensure_ascii=False))
    raise SystemExit

for p in [root, root / "components", root / "components/supply", root / "components/life/scripts"]:
    sys.path.insert(0, str(p))

inst_file = day_root / "instance.json"
if not inst_file.is_file():
    print(json.dumps({"ok": True, "skipped": True, "reason": "INSTANCE_MISSING"}, ensure_ascii=False))
    raise SystemExit

inst = json.loads(inst_file.read_text(encoding="utf-8"))
sock = str(inst.get("supply_socket") or "").strip()
subj = str(inst.get("subject") or inst.get("subject_id") or "chiyo").strip()
if not sock or not os.path.exists(sock):
    print(json.dumps({"ok": True, "skipped": True, "reason": "SOCKET_MISSING"}, ensure_ascii=False))
    raise SystemExit

import one_day_life as odl
from lifesupply.governance.authority import (
    DISCLOSE_CAPABILITY,
    DISCLOSURE_TARGET_LOCAL_OWNER,
    disclosure_scope,
)

res = odl.supply_call(sock, {
    "op": "issue_grant",
    "grant": {
        "subject": subj,
        "capability": DISCLOSE_CAPABILITY,
        "scope": disclosure_scope(src_aid, src_vid),
        "target": DISCLOSURE_TARGET_LOCAL_OWNER,
        "operation_id": op_key,
        "use_mode": "ONE_SHOT",
        "max_uses": 1,
    },
})
st = str(res.get("status") or "")
print(json.dumps({
    "ok": st in ("ALLOW", "OK"),
    "status": st,
    "grant_id": res.get("grant_id"),
    "reason": str(res.get("reason") or res.get("detail") or "")[:120],
}, ensure_ascii=False))
`

const v05ConsolidatedMemScript = `
import base64, json, sqlite3
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
mem_dir = Path(str(_IN.get("prof") or "")) / "chiyo/state/memory"
res = {"episodes": [], "understandings": []}

def dump_db(fname, limit=15):
    p = mem_dir / fname
    if not p.is_file():
        return []
    rows_out = []
    try:
        con = sqlite3.connect("file:%s?mode=ro" % p, uri=True)
        con.row_factory = sqlite3.Row
        tables = [r[0] for r in con.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").fetchall()]
        for tb in tables:
            if "meta" in tb or "schema" in tb or "cursor" in tb:
                continue
            try:
                rows = con.execute(f"SELECT * FROM {tb} ORDER BY rowid DESC LIMIT ?", (limit,)).fetchall()
            except Exception:
                continue
            for r in rows:
                d = {k: r[k] for k in r.keys() if r[k] is not None and not isinstance(r[k], (bytes, bytearray))}
                if d:
                    d["_table"] = tb
                    rows_out.append(d)
            if rows_out:
                break
        con.close()
    except Exception:
        pass
    return rows_out

res["episodes"] = dump_db("episodes.sqlite", 15)
res["understandings"] = dump_db("understandings.sqlite", 15)
print(json.dumps(res, ensure_ascii=False))
`

func validProtoID(s string) bool {
	return safeProtoIDRe.MatchString(s) && !strings.Contains(s, "..") && !strings.Contains(s, "/")
}

func (d *Desktop) registerV05ExtraRoutes(mux *http.ServeMux) {
	// ── A. 自主生活受控运行（暂停/继续、启动有限窗口、停止窗口、查询窗口状态）──
	mux.HandleFunc("/api/v05/living/control", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			livingWinMu.Lock()
			busy := livingWinBusy
			last := livingWinLast
			livingWinMu.Unlock()
			out := map[string]any{"ok": true, "window_busy": busy, "last_window": last}
			if portOpen(d.cfg.DayPort) {
				if doc, _, err := d.phoneGetJSON("/api/phone/living", 4*time.Second); err == nil {
					out["living"] = doc
				}
			}
			writeJSON(w, 200, out)
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Action          string `json:"action"` // "pause" | "resume" | "window" | "stop"
			DurationSeconds int    `json:"duration_seconds"`
			MaxNewRequests  int    `json:"max_new_requests"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(req.Action))
		if !portOpen(d.cfg.DayPort) {
			ensureV05Runtime(d.cfg, nil)
		}

		switch act {
		case "pause", "resume":
			paused := act == "pause"
			doc, _, err := d.phonePostJSON("/api/phone/living/pause", map[string]any{
				"paused":        paused,
				"operation_key": mintOpKey("desk-live-pause"),
			}, 6*time.Second)
			if err == nil && doc != nil {
				if okFlag, _ := doc["ok"].(bool); okFlag {
					writeJSON(w, 200, doc)
					return
				}
				if rc, _ := doc["reason_code"].(string); rc != "SUPERVISOR_UNAVAILABLE" {
					writeJSON(w, 200, doc)
					return
				}
			}
			// nyairo_day start 未挂内置 supervisor 时，调用官方 components.phone.living.set_paused
			py := pyScriptWithInput(v05LivingPauseScript, map[string]any{
				"root":     d.cfg.Root,
				"day_root": d.cfg.DayRoot,
				"paused":   paused,
			})
			raw, pyErr := pyExec(d.cfg, py, 10*time.Second)
			if pyErr != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(pyErr)})
				return
			}
			var res map[string]any
			if json.Unmarshal([]byte(raw), &res) != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "解析暂停结果失败"})
				return
			}
			writeJSON(w, 200, res)

		case "stop":
			doc, _, err := d.phonePostJSON("/api/phone/living/stop", map[string]any{
				"operation_key": mintOpKey("desk-live-stop"),
			}, 6*time.Second)
			if err == nil && doc != nil {
				if okFlag, _ := doc["ok"].(bool); okFlag {
					writeJSON(w, 200, doc)
					return
				}
			}
			var out string
			if d.cfg.isNative() {
				out, _ = runV05Python(d.cfg, d.cfg.Root+"/scripts/usable_day.py",
					[]string{"stop", "--root", d.cfg.DayRoot}, 10*time.Second, false)
			} else {
				stopCmd := fmt.Sprintf(
					"PYTHONPATH=%s %s %s stop --root %s 2>/dev/null || true",
					shellQuote(d.cfg.Root),
					shellQuote(d.cfg.Root+"/vendor/hermes/.venv/bin/python"),
					shellQuote(d.cfg.Root+"/scripts/usable_day.py"),
					shellQuote(d.cfg.DayRoot),
				)
				out, _ = runBash(d.cfg.Distro, stopCmd, 10*time.Second)
			}
			var res map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(out)), &res) == nil && res != nil {
				writeJSON(w, 200, res)
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "status": "stopped"})

		case "window":
			dur := req.DurationSeconds
			if dur <= 0 {
				dur = 90
			}
			if dur > 1800 {
				dur = 1800
			}
			maxReq := req.MaxNewRequests
			if maxReq <= 0 {
				maxReq = 1
			}
			if maxReq > 12 {
				maxReq = 12
			}

			livingWinMu.Lock()
			if livingWinBusy {
				livingWinMu.Unlock()
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "已有自主生活窗口正在运行中，请稍候查看结果"})
				return
			}
			livingWinBusy = true
			livingWinLast = map[string]any{
				"started_at":       time.Now().Format(time.RFC3339),
				"duration_seconds": dur,
				"max_new_requests": maxReq,
				"status":           "running",
			}
			livingWinMu.Unlock()

			cfgSnap := d.cfg
			go func() {
				defer func() {
					livingWinMu.Lock()
					livingWinBusy = false
					livingWinMu.Unlock()
				}()
				winPy := pyScriptWithInput(v05LivingWindowScript, map[string]any{
					"root":     cfgSnap.Root,
					"prof":     cfgSnap.Profile,
					"day_root": cfgSnap.DayRoot,
					"dur":      dur,
					"max_req":  maxReq,
				})

				var out string
				var runErr error
				if cfgSnap.isNative() {
					out, runErr = runNativePython(cfgSnap, []string{"-c", winPy},
						time.Duration(dur+45)*time.Second, map[string]string{
							"NO_PROXY": "127.0.0.1,localhost,::1",
							"no_proxy": "127.0.0.1,localhost,::1",
						})
				} else {
					pyBin := cfgSnap.Root + "/vendor/hermes/.venv/bin/python"
					cmd := fmt.Sprintf("NO_PROXY=127.0.0.1,localhost,::1 no_proxy=127.0.0.1,localhost,::1 PYTHONPATH=%s %s -c %s",
						shellQuote(cfgSnap.Root), shellQuote(pyBin), shellQuote(winPy))
					out, runErr = runBash(cfgSnap.Distro, cmd, time.Duration(dur+45)*time.Second)
				}

				res := map[string]any{"finished_at": time.Now().Format(time.RFC3339)}
				lines := strings.Split(strings.TrimSpace(out), "\n")
				parsed := false
				for i := len(lines) - 1; i >= 0; i-- {
					var m map[string]any
					if json.Unmarshal([]byte(strings.TrimSpace(lines[i])), &m) == nil && m != nil {
						for k, v := range m {
							res[k] = v
						}
						parsed = true
						break
					}
				}
				if !parsed {
					if runErr != nil {
						res["ok"] = false
						res["reason"] = shortErr(runErr)
					} else {
						res["ok"] = true
					}
				}
				livingWinMu.Lock()
				livingWinLast = res
				livingWinMu.Unlock()
			}()

			writeJSON(w, 200, map[string]any{
				"ok":               true,
				"accepted":         true,
				"window_busy":      true,
				"duration_seconds": dur,
				"max_new_requests": maxReq,
			})

		default:
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "不支持的自主生活操作：" + act})
		}
	})

	// ── B. 相册真实图片流、图片导入与相机拍照 ──
	mux.HandleFunc("/api/v05/album/image", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if !validProtoID(id) {
			http.Error(w, "invalid artifact id", http.StatusBadRequest)
			return
		}
		raw, ct, code, err := d.phoneGetRaw("/api/phone/album/"+url.PathEscape(id)+"/image", 8*time.Second)
		if err != nil || code != http.StatusOK || len(raw) == 0 {
			if code <= 0 {
				code = http.StatusBadGateway
			}
			http.Error(w, "image unavailable", code)
			return
		}
		if ct != "image/png" && ct != "image/jpeg" {
			ct = "image/png"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})

	mux.HandleFunc("/api/v05/album/import", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Caption     string `json:"caption"`
			ContentType string `json:"content_type"`
			Data        string `json:"data"`
			DataURL     string `json:"data_url"`
		}
		if !decodeStrictJSONObject(w, r, 12<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		ct := strings.ToLower(strings.TrimSpace(req.ContentType))
		b64 := strings.TrimSpace(req.Data)
		if b64 == "" {
			b64 = strings.TrimSpace(req.DataURL)
		}
		if idx := strings.Index(b64, ";base64,"); idx >= 0 && strings.HasPrefix(b64, "data:") {
			if ct == "" {
				ct = strings.TrimPrefix(b64[:idx], "data:")
			}
			b64 = b64[idx+len(";base64,"):]
		}
		if ct == "image/jpg" {
			ct = "image/jpeg"
		}
		if ct != "image/png" && ct != "image/jpeg" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "仅支持 PNG 或 JPEG 格式图片"})
			return
		}
		if b64 == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "图片数据为空"})
			return
		}
		capTxt := strings.TrimSpace(req.Caption)
		if len([]rune(capTxt)) > 200 {
			capTxt = string([]rune(capTxt)[:200])
		}
		doc, code, err := d.phonePostJSON("/api/phone/album/images", map[string]any{
			"caption":       capTxt,
			"content_type":  ct,
			"data":          b64,
			"operation_key": mintOpKey("desk-album"),
		}, 15*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/camera", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Scene   string `json:"scene"`
			Caption string `json:"caption"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		scene := strings.TrimSpace(req.Scene)
		if scene == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "请填写想要拍摄的场景描述"})
			return
		}
		if len([]rune(scene)) > 800 {
			scene = string([]rune(scene)[:800])
		}
		capTxt := strings.TrimSpace(req.Caption)
		if len([]rune(capTxt)) > 200 {
			capTxt = string([]rune(capTxt)[:200])
		}
		doc, code, err := d.phonePostJSON("/api/phone/camera", map[string]any{
			"scene":         scene,
			"caption":       capTxt,
			"operation_key": mintOpKey("desk-cam"),
		}, 480*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// ── C. 共读工作台（阅读读物读取、首次自动建档绑定/替换导入、保存停点、写笔记与疑问）──
	mux.HandleFunc("/api/v05/reading", func(w http.ResponseWriter, r *http.Request) {
		ep := "/api/phone/reading/material"
		if pg := strings.TrimSpace(r.URL.Query().Get("page")); pg != "" {
			if n, err := strconv.Atoi(pg); err == nil && n >= 1 && n <= 64 {
				ep = fmt.Sprintf("/api/phone/reading/material?page=%d", n)
			}
		}
		doc, code, err := d.phoneGetJSON(ep, 6*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/reading/material", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Title            string `json:"title"`
			Content          string `json:"content"`
			ExpectedRevision string `json:"expected_revision"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		content := strings.ReplaceAll(req.Content, "\r\n", "\n")
		content = strings.ReplaceAll(content, "\r", "\n")
		if strings.TrimSpace(content) == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "读物正文不能为空"})
			return
		}
		if len([]byte(content)) > 24000 {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "读物正文超过 24000 字节上限，请分段导入"})
			return
		}

		// 先读取当前共读状态，若实例尚未绑定 reading_artifact_id（READING_UNBOUND），
		// 则通过官方 Supply owner (one_day_life.supply_call) 创建首个共读读物并绑定到实例
		curDoc, _, _ := d.phoneGetJSON("/api/phone/reading/material", 5*time.Second)
		curRC, _ := curDoc["reason_code"].(string)
		curData, _ := curDoc["data"].(map[string]any)
		rev := strings.TrimSpace(req.ExpectedRevision)
		if rev == "" && curData != nil {
			rev, _ = curData["source_revision"].(string)
		}

		curTitle := ""
		if curData != nil {
			curTitle, _ = curData["title"].(string)
			if curTitle == "" {
				if mat, ok := curData["material"].(map[string]any); ok {
					curTitle, _ = mat["title"].(string)
				}
			}
		}
		cleanBookTitle := func(s string) string {
			s = strings.TrimSpace(s)
			for _, pair := range [][2]string{{"《", "》"}, {"「", "」"}, {"『", "』"}} {
				if strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) {
					s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, pair[0]), pair[1]))
				}
			}
			return s
		}
		reqCleanTitle := cleanBookTitle(req.Title)
		curCleanTitle := cleanBookTitle(curTitle)
		needRebindTitle := reqCleanTitle != "" && curCleanTitle != "" && reqCleanTitle != curCleanTitle && strings.TrimSpace(d.cfg.DayRoot) != ""
		needInitBind := curRC == "READING_UNBOUND" || (rev == "" && (curData == nil || curData["available"] != true))

		if needInitBind || needRebindTitle {
			title := reqCleanTitle
			if title == "" {
				title = "共读读物"
			}
			if len([]rune(title)) > 80 {
				title = string([]rune(title)[:80])
			}
			bindPy := pyScriptWithInput(v05ReadingBindScript, map[string]any{
				"root":     d.cfg.Root,
				"day_root": d.cfg.DayRoot,
				"title":    title,
				"content":  content,
				"op_key":   mintOpKey("desk-read-init"),
				"rebind":   needRebindTitle,
			})

			raw, pyErr := pyExec(d.cfg, bindPy, 15*time.Second)
			if pyErr != nil {
				if !needRebindTitle {
					writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(pyErr)})
					return
				}
			} else {
				var bindRes map[string]any
				if json.Unmarshal([]byte(raw), &bindRes) != nil || bindRes["ok"] != true {
					if !needRebindTitle {
						reason, _ := bindRes["reason"].(string)
						if reason == "" {
							reason = "创建共读读物失败"
						}
						writeJSON(w, 200, map[string]any{"ok": false, "reason": reason})
						return
					}
				} else if bindRes["bound"] == true {
					// 首次绑定或换书重绑，重启 nyairo_day 使其加载新的 reading_artifact_id 与新书名
					d.invalidatePhoneCSRF()
					stopV05Runtime(d.cfg, nil)
					ensureV05Runtime(d.cfg, nil)
					for i := 0; i < 12; i++ {
						fresh, _, err := d.phoneGetJSON("/api/phone/reading/material", 4*time.Second)
						if err == nil && fresh != nil {
							writeJSON(w, 200, fresh)
							return
						}
						time.Sleep(250 * time.Millisecond)
					}
				}
			}
			// 若原本其实已绑定且未换书，重读 source_revision 后走标准 replace
			curDoc, _, _ = d.phoneGetJSON("/api/phone/reading/material", 5*time.Second)
			if cd, ok := curDoc["data"].(map[string]any); ok {
				rev, _ = cd["source_revision"].(string)
			}
		}

		if rev == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "缺少当前读物版本号（expected_revision），请刷新后重试"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/reading/material", map[string]any{
			"content":           content,
			"expected_revision": rev,
			"operation_key":     mintOpKey("desk-read-imp"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/reading/position", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Page           int    `json:"page"`
			SourceRevision string `json:"source_revision"`
			ExpectedHead   string `json:"expected_head"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		if req.Page < 1 || req.Page > 64 {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "无效的页码"})
			return
		}
		expHead := strings.TrimSpace(req.ExpectedHead)
		if expHead == "" {
			if rDoc, _, err := d.phoneGetJSON("/api/phone/reading/material", 4*time.Second); err == nil {
				if rd, ok := rDoc["data"].(map[string]any); ok {
					expHead, _ = rd["private_head"].(string)
				}
			}
		}
		doc, code, err := d.phonePostJSON("/api/phone/reading/positions", map[string]any{
			"page":            req.Page,
			"source_revision": strings.TrimSpace(req.SourceRevision),
			"expected_head":   expHead,
			"operation_key":   mintOpKey("desk-read-pos"),
		}, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/reading/annotation", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Kind           string `json:"kind"` // "note" | "unclear"
			Page           int    `json:"page"`
			SourceRevision string `json:"source_revision"`
			ExpectedHead   string `json:"expected_head"`
			Title          string `json:"title"`
			Body           string `json:"body"`
			Note           string `json:"note"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		kind := strings.ToLower(strings.TrimSpace(req.Kind))
		if kind == "question" {
			kind = "unclear"
		}
		if kind != "note" && kind != "unclear" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "批注类型必须是笔记（note）或疑问（unclear）"})
			return
		}
		expHead := strings.TrimSpace(req.ExpectedHead)
		if expHead == "" {
			if rDoc, _, err := d.phoneGetJSON("/api/phone/reading/material", 4*time.Second); err == nil {
				if rd, ok := rDoc["data"].(map[string]any); ok {
					expHead, _ = rd["private_head"].(string)
				}
			}
		}
		payload := map[string]any{
			"kind":            kind,
			"page":            req.Page,
			"source_revision": strings.TrimSpace(req.SourceRevision),
			"expected_head":   expHead,
			"operation_key":   mintOpKey("desk-read-ann"),
		}
		if kind == "note" {
			t := strings.TrimSpace(req.Title)
			b := strings.TrimSpace(req.Body)
			if t == "" || b == "" {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "阅读笔记需要填写标题与正文"})
				return
			}
			payload["title"] = t
			payload["body"] = b
		} else {
			n := strings.TrimSpace(req.Note)
			if n == "" {
				n = strings.TrimSpace(req.Body)
			}
			if n == "" {
				n = strings.TrimSpace(req.Title)
			}
			if n == "" {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "请写明哪里还不理解"})
				return
			}
			payload["note"] = n
		}
		doc, code, err := d.phonePostJSON("/api/phone/reading/annotations", payload, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// ── D. 私人作品版本推进（续写提交、历史版本列表、版本对比、归档、给未来自己的问题）──
	mux.HandleFunc("/api/v05/project/commit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			ID             string `json:"id"`
			Title          string `json:"title"`
			Content        string `json:"content"`
			ExpectedHead   string `json:"expected_head"`
			FutureQuestion string `json:"future_question"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		id := strings.TrimSpace(req.ID)
		if !validProtoID(id) {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "无效的作品 ID"})
			return
		}
		if strings.TrimSpace(req.Content) == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "新版本正文不能为空"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/projects/"+url.PathEscape(id)+"/commits", map[string]any{
			"content":       req.Content,
			"expected_head": strings.TrimSpace(req.ExpectedHead),
			"operation_key": mintOpKey("desk-proj-commit"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		if doc != nil && strings.TrimSpace(req.FutureQuestion) != "" {
			okFlag, _ := doc["ok"].(bool)
			stStr, _ := doc["status"].(string)
			if okFlag || stStr == "applied" {
				_, vid, vnum := extractArtifactMetaFromDoc(doc)
				if fq, fqErr := d.upsertFutureQuestion("", id, req.Title, vid, vnum, req.FutureQuestion); fqErr == nil {
					doc["saved_future_question"] = fq
				}
			}
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/project/questions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if id != "" && !validProtoID(id) {
				writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_ARTIFACT_ID"})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "items": d.listFutureQuestions(id)})
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Action        string `json:"action"` // "upsert" | "answer" | "delete"
			QuestionID    string `json:"question_id"`
			ArtifactID    string `json:"artifact_id"`
			ArtifactTitle string `json:"artifact_title"`
			VersionID     string `json:"version_id"`
			VersionNumber int    `json:"version_number"`
			Question      string `json:"question"`
			Reflection    string `json:"reflection"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(req.Action))
		if act == "" {
			act = "upsert"
		}
		aid := strings.TrimSpace(req.ArtifactID)
		switch act {
		case "upsert":
			if !validProtoID(aid) {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "无效的作品 ID"})
				return
			}
			entry, uErr := d.upsertFutureQuestion(req.QuestionID, aid, req.ArtifactTitle, req.VersionID, req.VersionNumber, req.Question)
			if uErr != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": uErr.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "entry": entry, "items": d.listFutureQuestions(aid)})
		case "answer":
			entry, aErr := d.answerFutureQuestion(req.QuestionID, req.Reflection)
			if aErr != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": aErr.Error()})
				return
			}
			if aid == "" {
				aid = entry.ArtifactID
			}
			writeJSON(w, 200, map[string]any{"ok": true, "entry": entry, "items": d.listFutureQuestions(aid)})
		case "delete":
			removed := d.deleteFutureQuestion(req.QuestionID)
			writeJSON(w, 200, map[string]any{"ok": removed, "items": d.listFutureQuestions(aid)})
		default:
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "不支持的版本问题操作"})
		}
	})

	mux.HandleFunc("/api/v05/project/close", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			ID               string `json:"id"`
			ExpectedRevision int    `json:"expected_revision"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		id := strings.TrimSpace(req.ID)
		if !validProtoID(id) || req.ExpectedRevision < 1 {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "参数无效"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/projects/"+url.PathEscape(id)+"/close", map[string]any{
			"expected_revision": req.ExpectedRevision,
			"operation_key":     mintOpKey("desk-proj-close"),
		}, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/project/versions", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if !validProtoID(id) {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_ARTIFACT_ID"})
			return
		}
		doc, code, err := d.phoneGetJSON("/api/phone/projects/"+url.PathEscape(id)+"/versions", 6*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/project/version", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		vid := strings.TrimSpace(r.URL.Query().Get("vid"))
		if !validProtoID(id) || !validProtoID(vid) {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_VERSION_ARGS"})
			return
		}
		var verDoc, cmpDoc map[string]any
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			verDoc, _, _ = d.phoneGetJSON("/api/phone/projects/"+url.PathEscape(id)+"/versions/"+url.PathEscape(vid), 6*time.Second)
		}()
		go func() {
			defer wg.Done()
			cmpDoc, _, _ = d.phoneGetJSON("/api/phone/projects/"+url.PathEscape(id)+"/versions/"+url.PathEscape(vid)+"/compare", 6*time.Second)
		}()
		wg.Wait()
		writeJSON(w, 200, map[string]any{"ok": true, "version": verDoc, "compare": cmpDoc})
	})

	// ── E. 经验记忆、M1/M2 固化摘要、决策脉络与认知核验 ──
	mux.HandleFunc("/api/v05/memory/insights", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("query"))
		if q == "" {
			q = strings.TrimSpace(r.URL.Query().Get("q"))
		}
		if len([]rune(q)) > 80 {
			q = string([]rune(q)[:80])
		}
		dayOnline := portOpenTimeout(d.cfg.DayPort, 160*time.Millisecond)
		out := map[string]any{"ok": true, "day_online": dayOnline}

		var mu sync.Mutex
		var wg sync.WaitGroup

		if dayOnline {
			expPath := "/api/phone/memory/experiences?limit=20"
			if q != "" {
				expPath += "&query=" + url.QueryEscape(q)
			}
			phoneCalls := map[string]string{
				"memory":      "/api/phone/memory",
				"experiences": expPath,
				"decisions":   "/api/phone/decisions/review?limit=15",
				"claims":      "/api/phone/claims",
			}
			for k, ep := range phoneCalls {
				wg.Add(1)
				go func(key, path string) {
					defer wg.Done()
					if doc, _, err := d.phoneGetJSON(path, 5*time.Second); err == nil {
						mu.Lock()
						out[key] = doc
						mu.Unlock()
					}
				}(k, ep)
			}
		}

		// 同时只读查询 <profile>/chiyo/state/memory 下的 M1 episodes 与 M2 understandings
		wg.Add(1)
		go func() {
			defer wg.Done()
			py := pyScriptWithInput(v05ConsolidatedMemScript, map[string]any{
				"prof": d.cfg.Profile,
			})
			if raw, err := pyExec(d.cfg, py, 10*time.Second); err == nil {
				var sqliteDoc map[string]any
				if json.Unmarshal([]byte(raw), &sqliteDoc) == nil && sqliteDoc != nil {
					mu.Lock()
					out["consolidated"] = sqliteDoc
					out["m1_episodes"] = sqliteDoc["episodes"]
					out["m2_understandings"] = sqliteDoc["understandings"]
					mu.Unlock()
				}
			}
		}()

		wg.Wait()
		writeJSON(w, 200, out)
	})

	mux.HandleFunc("/api/v05/memory/enable", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		if !decodeOptionalJSONObject(w, r, 16*1024, nil) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/memory/enable", map[string]any{
			"operation_key": mintOpKey("desk-mem-en"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/claims/observe", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		if !decodeOptionalJSONObject(w, r, 16*1024, nil) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/claims/observations", map[string]any{
			"operation_key": mintOpKey("desk-claim-obs"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// ── F. 共处与实践（来访邀约、分享收件箱、研究资料库、共同实践工作台、彼此懂的说法）──
	mux.HandleFunc("/api/v05/social", func(w http.ResponseWriter, r *http.Request) {
		dayOnline := portOpenTimeout(d.cfg.DayPort, 160*time.Millisecond)
		out := map[string]any{
			"ok":             true,
			"day_online":     dayOnline,
			"shared_phrases": d.listSharedPhrases(),
		}
		if !dayOnline {
			writeJSON(w, 200, out)
			return
		}
		endpoints := map[string]string{
			"contact":         "/api/phone/contact",
			"contact_events":  "/api/phone/contact/events?limit=20",
			"shares":          "/api/phone/shares",
			"share_sources":   "/api/phone/shares/sources",
			"shared_practice": "/api/phone/shared-practice",
			"materials":       "/api/phone/materials",
			"research":        "/api/phone/research?limit=20",
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for k, ep := range endpoints {
			wg.Add(1)
			go func(key, path string) {
				defer wg.Done()
				if doc, _, err := d.phoneGetJSON(path, 5*time.Second); err == nil {
					mu.Lock()
					out[key] = doc
					mu.Unlock()
				}
			}(k, ep)
		}
		wg.Wait()
		writeJSON(w, 200, out)
	})

	mux.HandleFunc("/api/v05/contact", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			ref := strings.TrimSpace(r.URL.Query().Get("ref"))
			if !validProtoID(ref) {
				writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_EVENT_REF"})
				return
			}
			doc, code, err := d.phoneGetJSON("/api/phone/contact/events/"+ref, 5*time.Second)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
				return
			}
			writeJSON(w, 200, doc)
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			EventKind       string `json:"event_kind"` // "LOCAL_MESSAGE" | "CO_PRESENCE_INVITATION" | "CO_PRESENCE_END"
			Kind            string `json:"kind"`
			Text            string `json:"text"`
			Scope           string `json:"scope"`
			ExpiresAfterS   int    `json:"expires_after_s"`
			DurationSeconds int    `json:"duration_seconds"`
			InvitationID    string `json:"invitation_id"`
			Reason          string `json:"reason"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		rawKind := strings.TrimSpace(req.EventKind)
		if rawKind == "" {
			rawKind = strings.TrimSpace(req.Kind)
		}
		kind := strings.ToUpper(rawKind)
		payload := map[string]any{
			"event_kind":    kind,
			"operation_key": mintOpKey("contact_op:desk"),
		}
		switch kind {
		case "LOCAL_MESSAGE":
			txt := strings.TrimSpace(req.Text)
			if txt == "" {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "来话正文不能为空"})
				return
			}
			payload["text"] = txt
		case "CO_PRESENCE_INVITATION":
			scope := strings.Join(strings.Fields(req.Scope), " ")
			if scope == "" {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "请写明邀约范围（想一起做什么）"})
				return
			}
			payload["scope"] = scope
			if strings.TrimSpace(req.Text) != "" {
				payload["text"] = strings.TrimSpace(req.Text)
			}
			if req.ExpiresAfterS >= 60 {
				payload["expires_after_s"] = req.ExpiresAfterS
			}
			if req.DurationSeconds > 0 {
				payload["duration_seconds"] = req.DurationSeconds
			}
		case "CO_PRESENCE_END":
			inv := strings.TrimSpace(req.InvitationID)
			if inv == "" {
				if cDoc, _, err := d.phoneGetJSON("/api/phone/contact", 4*time.Second); err == nil {
					if cd, ok := cDoc["data"].(map[string]any); ok {
						for _, k := range []string{"co_presence", "session", "active_session", "active_invitation"} {
							if sm, ok := cd[k].(map[string]any); ok {
								if s, _ := sm["invitation_id"].(string); s != "" {
									inv = s
									break
								}
								if s, _ := sm["id"].(string); s != "" {
									inv = s
									break
								}
							}
						}
					}
				}
			}
			if inv == "" {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "当前没有进行中的共同时间邀约"})
				return
			}
			payload["invitation_id"] = inv
			payload["explicit_end"] = true
			rsn := strings.TrimSpace(req.Reason)
			if rsn == "" {
				rsn = strings.TrimSpace(req.Text)
			}
			if rsn != "" {
				payload["reason"] = rsn
			}
		default:
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "不支持的来访事件类型"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/contact/events", payload, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/share", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if !validProtoID(id) {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_SHARE_ID"})
			return
		}
		doc, code, err := d.phoneGetJSON("/api/phone/shares/"+url.PathEscape(id), 5*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/share/prepare", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			SourceArtifactID string `json:"source_artifact_id"`
			ShareText        string `json:"share_text"`
			Summary          string `json:"summary"`
			Title            string `json:"title"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		src := strings.TrimSpace(req.SourceArtifactID)
		txt := strings.TrimSpace(req.ShareText)
		if txt == "" {
			txt = strings.TrimSpace(req.Summary)
		}
		if src == "" || txt == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "请选择来源作品并填写分享摘录内容"})
			return
		}
		payload := map[string]any{
			"source_artifact_id": src,
			"share_text":         txt,
			"operation_key":      mintOpKey("desk-share-prep"),
		}
		if ttl := strings.TrimSpace(req.Title); ttl != "" {
			payload["title"] = ttl
		}
		doc, code, err := d.phonePostJSON("/api/phone/shares", payload, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/share/action", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			ID             string `json:"id"`
			Action         string `json:"action"` // "send_local" | "defer" | "drop"
			ExpectedHead   string `json:"expected_head"`
			DeferCondition string `json:"defer_condition"`
			Reason         string `json:"reason"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		id := strings.TrimSpace(req.ID)
		act := strings.TrimSpace(req.Action)
		if act == "deliver" {
			act = "send_local"
		}
		if !validProtoID(id) || (act != "send_local" && act != "defer" && act != "drop") {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "无效的分享操作"})
			return
		}
		expHead := strings.TrimSpace(req.ExpectedHead)
		srcArtifactID := ""
		srcVersionID := ""
		extractHeadFromMap := func(m map[string]any) string {
			if m == nil {
				return ""
			}
			for _, k := range []string{"head_version_id", "current_head_version_id", "head", "state_head", "expected_head", "revision", "source_version_id"} {
				switch v := m[k].(type) {
				case string:
					if strings.TrimSpace(v) != "" {
						return strings.TrimSpace(v)
					}
				case float64:
					return strconv.FormatInt(int64(v), 10)
				case int:
					return strconv.Itoa(v)
				}
			}
			return ""
		}
		extractSourceFromShare := func(m map[string]any) (string, string) {
			if m == nil {
				return "", ""
			}
			if srcMap, ok := m["source"].(map[string]any); ok {
				aid, _ := srcMap["artifact_id"].(string)
				if strings.TrimSpace(aid) == "" {
					aid, _ = srcMap["source_artifact_id"].(string)
				}
				vid, _ := srcMap["version_id"].(string)
				if strings.TrimSpace(vid) == "" {
					vid, _ = srcMap["source_version_id"].(string)
				}
				if strings.TrimSpace(aid) != "" && strings.TrimSpace(vid) != "" {
					return strings.TrimSpace(aid), strings.TrimSpace(vid)
				}
			}
			aid, _ := m["source_artifact_id"].(string)
			vid, _ := m["source_version_id"].(string)
			return strings.TrimSpace(aid), strings.TrimSpace(vid)
		}
		if expHead == "" || act == "send_local" {
			// 优先查单条分享详情 /api/phone/shares/<id>（确保拿到单条 CAS Head 与披露源版本）
			if oneDoc, _, err := d.phoneGetJSON("/api/phone/shares/"+url.PathEscape(id), 4*time.Second); err == nil && oneDoc != nil {
				if sd, ok := oneDoc["data"].(map[string]any); ok {
					if sh, ok := sd["share"].(map[string]any); ok {
						if expHead == "" {
							expHead = extractHeadFromMap(sh)
						}
						if srcArtifactID == "" || srcVersionID == "" {
							srcArtifactID, srcVersionID = extractSourceFromShare(sh)
						}
					}
					if expHead == "" {
						expHead = extractHeadFromMap(sd)
					}
				}
				if expHead == "" {
					expHead = extractHeadFromMap(oneDoc)
				}
			}
			// 兜底查 /api/phone/shares 列表中的匹配条目或列表 head
			if expHead == "" || (act == "send_local" && (srcArtifactID == "" || srcVersionID == "")) {
				if sDoc, _, err := d.phoneGetJSON("/api/phone/shares", 4*time.Second); err == nil && sDoc != nil {
					if sd, ok := sDoc["data"].(map[string]any); ok {
						for _, listKey := range []string{"items", "shares"} {
							if arr, ok := sd[listKey].([]any); ok {
								for _, rawIt := range arr {
									if im, ok := rawIt.(map[string]any); ok {
										sid, _ := im["id"].(string)
										if sid == "" {
											sid, _ = im["share_id"].(string)
										}
										if strings.TrimSpace(sid) == id {
											if expHead == "" {
												if h := extractHeadFromMap(im); h != "" {
													expHead = h
												}
											}
											if srcArtifactID == "" || srcVersionID == "" {
												srcArtifactID, srcVersionID = extractSourceFromShare(im)
											}
											break
										}
									}
								}
							}
							if expHead != "" && (act != "send_local" || (srcArtifactID != "" && srcVersionID != "")) {
								break
							}
						}
						if expHead == "" {
							expHead = extractHeadFromMap(sd)
						}
					}
				}
			}
		}
		if act == "send_local" && srcArtifactID != "" && srcVersionID != "" && strings.TrimSpace(d.cfg.DayRoot) != "" && strings.TrimSpace(d.cfg.Root) != "" {
			discPy := pyScriptWithInput(v05DisclosureGrantScript, map[string]any{
				"root":               d.cfg.Root,
				"day_root":           d.cfg.DayRoot,
				"source_artifact_id": srcArtifactID,
				"source_version_id":  srcVersionID,
				"op_key":             mintOpKey("desk-disc"),
			})
			_, _ = pyExec(d.cfg, discPy, 8*time.Second)
		}
		payload := map[string]any{
			"action":        act,
			"expected_head": expHead,
			"operation_key": mintOpKey("desk-share-act"),
		}
		if act == "defer" {
			cond := strings.TrimSpace(req.DeferCondition)
			if cond == "" {
				cond = "稍后空闲时再看"
			}
			payload["defer_condition"] = cond
		}
		if rsn := strings.TrimSpace(req.Reason); rsn != "" {
			payload["reason"] = rsn
		}
		doc, code, err := d.phonePostJSON("/api/phone/shares/"+url.PathEscape(id)+"/actions", payload, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/material/import", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Title      string `json:"title"`
			Text       string `json:"text"`
			SourceKind string `json:"source_kind"` // "user_supplied" | "fictional"
			Origin     string `json:"origin"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		ttl := strings.TrimSpace(req.Title)
		txt := strings.TrimSpace(req.Text)
		if ttl == "" || txt == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "资料标题与正文不能为空"})
			return
		}
		sk := strings.TrimSpace(req.SourceKind)
		if sk != "fictional" {
			sk = "user_supplied"
		}
		org := strings.TrimSpace(req.Origin)
		if org == "" {
			org = "使用者在桌面端提供"
		}
		doc, code, err := d.phonePostJSON("/api/phone/materials", map[string]any{
			"title":         ttl,
			"text":          txt,
			"source_kind":   sk,
			"origin":        org,
			"operation_key": mintOpKey("desk-mat"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/shared-practice/work", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if !validProtoID(id) {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_WORK_ID"})
			return
		}
		doc, code, err := d.phoneGetJSON("/api/phone/shared-practice/works/"+url.PathEscape(id), 6*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/shared-practice/open", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			SourceArtifactID string `json:"source_artifact_id"`
			SourceVersionID  string `json:"source_version_id"`
			Title            string `json:"title"`
			Text             string `json:"text"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		ttl := strings.TrimSpace(req.Title)
		txt := strings.TrimSpace(req.Text)
		if ttl == "" || txt == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "请填写共同实践标题与首段内容"})
			return
		}
		srcID := strings.TrimSpace(req.SourceArtifactID)
		srcVer := strings.TrimSpace(req.SourceVersionID)

		extractMatIDAndVer := func(m map[string]any) (string, string) {
			if m == nil {
				return "", ""
			}
			var aid, ver string
			for _, k := range []string{"artifact_id", "source_artifact_id", "material_id", "id"} {
				if s, _ := m[k].(string); strings.TrimSpace(s) != "" {
					aid = strings.TrimSpace(s)
					break
				}
			}
			for _, k := range []string{"version_id", "head_version_id", "source_version_id", "source_revision", "latest_version_id", "head"} {
				if s, _ := m[k].(string); strings.TrimSpace(s) != "" {
					ver = strings.TrimSpace(s)
					break
				}
			}
			if ver == "" {
				if vers, ok := m["versions"].([]any); ok && len(vers) > 0 {
					if v0, ok := vers[0].(map[string]any); ok {
						for _, k := range []string{"version_id", "id", "revision"} {
							if s, _ := v0[k].(string); strings.TrimSpace(s) != "" {
								ver = strings.TrimSpace(s)
								break
							}
						}
					}
				}
			}
			return aid, ver
		}

		// 若未传关联资料，自动用当前标题与正文导入创建一份研究资料并绑定真实 (artifact_id, version_id)
		if srcID == "" {
			if mDoc, _, mErr := d.phonePostJSON("/api/phone/materials", map[string]any{
				"title":         ttl,
				"text":          txt,
				"source_kind":   "user_supplied",
				"origin":        "使用者在桌面端提供",
				"operation_key": mintOpKey("desk-sp-mat"),
			}, 8*time.Second); mErr == nil && mDoc != nil {
				if dm, ok := mDoc["data"].(map[string]any); ok {
					for _, subKey := range []string{"material", "artifact", "source", "item"} {
						if sm, ok := dm[subKey].(map[string]any); ok {
							a, v := extractMatIDAndVer(sm)
							if srcID == "" {
								srcID = a
							}
							if srcVer == "" {
								srcVer = v
							}
						}
					}
					if a, v := extractMatIDAndVer(dm); a != "" || v != "" {
						if srcID == "" {
							srcID = a
						}
						if srcVer == "" {
							srcVer = v
						}
					}
				}
				if srcID == "" || srcVer == "" {
					a, v := extractMatIDAndVer(mDoc)
					if srcID == "" {
						srcID = a
					}
					if srcVer == "" {
						srcVer = v
					}
				}
			}
		}

		// 若已传关联资料 ID 但未带版本号，自动查询 /api/phone/materials/<id> 与 /api/phone/shares/sources 补全
		if srcID != "" && srcVer == "" {
			if mDoc, _, mErr := d.phoneGetJSON("/api/phone/materials/"+url.PathEscape(srcID), 4*time.Second); mErr == nil && mDoc != nil {
				if dm, ok := mDoc["data"].(map[string]any); ok {
					for _, subKey := range []string{"material", "artifact", "source", "item"} {
						if sm, ok := dm[subKey].(map[string]any); ok {
							if _, v := extractMatIDAndVer(sm); v != "" {
								srcVer = v
								break
							}
						}
					}
					if srcVer == "" {
						_, srcVer = extractMatIDAndVer(dm)
					}
				}
				if srcVer == "" {
					_, srcVer = extractMatIDAndVer(mDoc)
				}
			}
		}
		if srcID != "" && srcVer == "" {
			if sDoc, _, sErr := d.phoneGetJSON("/api/phone/shares/sources", 4*time.Second); sErr == nil && sDoc != nil {
				if sd, ok := sDoc["data"].(map[string]any); ok {
					for _, listKey := range []string{"sources", "items", "materials"} {
						if arr, ok := sd[listKey].([]any); ok {
							for _, rawIt := range arr {
								if im, ok := rawIt.(map[string]any); ok {
									aid, ver := extractMatIDAndVer(im)
									if aid == srcID && ver != "" {
										srcVer = ver
										break
									}
								}
							}
						}
						if srcVer != "" {
							break
						}
					}
				}
			}
		}

		if srcID == "" || srcVer == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "请选择一份参考资料并填写共同实践标题与首段内容"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/shared-practice", map[string]any{
			"source_artifact_id": srcID,
			"source_version_id":  srcVer,
			"title":              ttl,
			"text":               txt,
			"operation_key":      mintOpKey("contact_op:sp-open"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/shared-practice/action", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			ID           string `json:"id"`
			Action       string `json:"action"` // "submit" | "modify" | "pause" | "end"
			ExpectedHead string `json:"expected_head"`
			Text         string `json:"text"`
			Reason       string `json:"reason"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		id := strings.TrimSpace(req.ID)
		act := strings.TrimSpace(req.Action)
		if !validProtoID(id) {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "无效的共同实践 ID"})
			return
		}
		payload := map[string]any{
			"action":        act,
			"operation_key": mintOpKey("contact_op:sp-act"),
		}
		switch act {
		case "submit", "modify":
			txt := strings.TrimSpace(req.Text)
			if txt == "" {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": "提交或修改的内容不能为空"})
				return
			}
			payload["text"] = txt
			if h := strings.TrimSpace(req.ExpectedHead); h != "" {
				payload["expected_head"] = h
			}
		case "pause", "end":
			if h := strings.TrimSpace(req.ExpectedHead); h != "" {
				payload["expected_head"] = h
			}
			if rsn := strings.TrimSpace(req.Reason); rsn != "" {
				payload["reason"] = rsn
			}
		default:
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "不支持的共同实践操作：" + act})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/shared-practice/works/"+url.PathEscape(id)+"/actions", payload, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// ── G. 受管研究课题工作台（基于参考资料的课题创建、版本推进、引文核验与归档）──
	mux.HandleFunc("/api/v05/research", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if id == "" {
				doc, code, err := d.phoneGetJSON("/api/phone/research?limit=20", 6*time.Second)
				if err != nil {
					writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
					return
				}
				writeJSON(w, 200, doc)
				return
			}
			if !validProtoID(id) {
				writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_RESEARCH_ID"})
				return
			}
			doc, code, err := d.phoneGetJSON("/api/phone/research/"+url.PathEscape(id), 6*time.Second)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
				return
			}
			writeJSON(w, 200, doc)
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Question    string `json:"question"`
			Title       string `json:"title"`
			Scope       string `json:"scope"`
			Uncertainty string `json:"uncertainty"`
			SourceRefs  []struct {
				ArtifactID     string `json:"artifact_id"`
				SourceRevision string `json:"source_revision"`
			} `json:"source_refs"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		q := strings.TrimSpace(req.Question)
		if q == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "请填写研究问题"})
			return
		}
		refs := make([]map[string]string, 0, len(req.SourceRefs))
		for _, sr := range req.SourceRefs {
			aid := strings.TrimSpace(sr.ArtifactID)
			if !validProtoID(aid) {
				continue
			}
			refs = append(refs, map[string]string{
				"artifact_id":     aid,
				"source_revision": strings.TrimSpace(sr.SourceRevision),
			})
		}
		if len(refs) == 0 {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "请至少选择一份参考资料作为研究依据"})
			return
		}
		payload := map[string]any{
			"question":      q,
			"source_refs":   refs,
			"operation_key": mintOpKey("desk-res-new"),
		}
		if ttl := strings.TrimSpace(req.Title); ttl != "" {
			payload["title"] = ttl
		}
		if sc := strings.TrimSpace(req.Scope); sc != "" {
			payload["scope"] = sc
		}
		if unc := strings.TrimSpace(req.Uncertainty); unc != "" {
			payload["uncertainty"] = unc
		}
		doc, code, err := d.phonePostJSON("/api/phone/research", payload, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/research/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			ID           string `json:"id"`
			Content      string `json:"content"`
			ExpectedHead string `json:"expected_head"`
			Scope        string `json:"scope"`
			Uncertainty  string `json:"uncertainty"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		id := strings.TrimSpace(req.ID)
		if !validProtoID(id) {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "无效的研究课题 ID"})
			return
		}
		content := strings.TrimSpace(req.Content)
		if content == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "研究笔记正文不能为空"})
			return
		}
		expHead := strings.TrimSpace(req.ExpectedHead)
		if expHead == "" {
			if rDoc, _, err := d.phoneGetJSON("/api/phone/research/"+url.PathEscape(id), 5*time.Second); err == nil {
				if rd, ok := rDoc["data"].(map[string]any); ok {
					if pm, ok := rd["project"].(map[string]any); ok {
						expHead, _ = pm["head_version_id"].(string)
					}
					if expHead == "" {
						expHead, _ = rd["head_version_id"].(string)
					}
				}
			}
		}
		if expHead == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "缺少当前研究版本号（expected_head），请重新打开后再试"})
			return
		}
		payload := map[string]any{
			"content":       req.Content,
			"expected_head": expHead,
			"operation_key": mintOpKey("desk-res-upd"),
		}
		if sc := strings.TrimSpace(req.Scope); sc != "" {
			payload["scope"] = sc
		}
		if unc := strings.TrimSpace(req.Uncertainty); unc != "" {
			payload["uncertainty"] = unc
		}
		doc, code, err := d.phonePostJSON("/api/phone/research/"+url.PathEscape(id)+"/updates", payload, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	mux.HandleFunc("/api/v05/research/close", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			ID               string `json:"id"`
			ExpectedRevision int    `json:"expected_revision"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		id := strings.TrimSpace(req.ID)
		if !validProtoID(id) || req.ExpectedRevision < 1 {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "参数无效"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/research/"+url.PathEscape(id)+"/close", map[string]any{
			"expected_revision": req.ExpectedRevision,
			"operation_key":     mintOpKey("desk-res-close"),
		}, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// ── H. 只有彼此懂的说法（共同说法本 CRUD，平时 0 上下文开销、聊到才精准唤起）──
	mux.HandleFunc("/api/v05/phrases", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSON(w, 200, map[string]any{"ok": true, "items": d.listSharedPhrases()})
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Action  string `json:"action"` // "upsert" (默认) | "delete"
			ID      string `json:"id"`
			Phrase  string `json:"phrase"`
			Meaning string `json:"meaning"`
			Origin  string `json:"origin"`
		}
		if !decodeStrictJSONObject(w, r, 4<<20, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(req.Action))
		if act == "delete" {
			key := strings.TrimSpace(req.ID)
			if key == "" {
				key = strings.TrimSpace(req.Phrase)
			}
			removed := d.deleteSharedPhrase(key)
			writeJSON(w, 200, map[string]any{"ok": removed, "items": d.listSharedPhrases()})
			return
		}
		entry, err := d.upsertSharedPhrase(req.ID, req.Phrase, req.Meaning, req.Origin)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "entry": entry, "items": d.listSharedPhrases()})
	})

	// ── I. 对话真实动作回执（供聊天气泡与首页速聊渲染可点击跳转胶囊）──
	mux.HandleFunc("/api/v05/action-receipts", func(w http.ResponseWriter, r *http.Request) {
		var sinceMs int64
		if s := strings.TrimSpace(r.URL.Query().Get("since_ms")); s != "" {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
				sinceMs = n
			}
		}
		limit := 20
		if l := strings.TrimSpace(r.URL.Query().Get("limit")); l != "" {
			if n, err := strconv.Atoi(l); err == nil && n > 0 {
				limit = n
			}
		}
		writeJSON(w, 200, map[string]any{
			"ok":    true,
			"items": d.listActionReceipts(sinceMs, limit),
		})
	})

	// ── J. 模型连接一键测试（支持用输入框临时值或已存密钥直接发起连通性探测）──
	mux.HandleFunc("/api/v05/model/test", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Model   string `json:"model"`
			BaseURL string `json:"base_url"`
			APIKey  string `json:"api_key"`
		}
		if !decodeOptionalJSONObject(w, r, 32*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		script := pyScriptWithInput(`
import base64, json, sys, time, urllib.request, urllib.error
_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
cfg_path = str(_IN.get("cfg") or "")
saved = {}
try:
    import yaml
    with open(cfg_path, "r", encoding="utf-8") as f:
        doc = yaml.safe_load(f) or {}
        saved = doc.get("model") or {}
except Exception:
    pass
model = str(_IN.get("model") or saved.get("default") or "").strip()
base_url = str(_IN.get("base_url") or saved.get("base_url") or "").strip().rstrip("/")
api_key = str(_IN.get("api_key") or saved.get("api_key") or "").strip()
if not model:
    print(json.dumps({"ok": False, "reason": "请先填写模型名称（Model ID）"}, ensure_ascii=False)); sys.exit(0)
if not base_url:
    print(json.dumps({"ok": False, "reason": "请先填写接口地址（Base URL）"}, ensure_ascii=False)); sys.exit(0)
if not api_key and not base_url.startswith("http://127.0.0.1") and not base_url.startswith("http://localhost"):
    print(json.dumps({"ok": False, "reason": "尚未填写 API 密钥"}, ensure_ascii=False)); sys.exit(0)

url = base_url + "/chat/completions"
payload = json.dumps({
    "model": model,
    "messages": [{"role": "user", "content": "ping"}],
    "max_tokens": 4,
}).encode("utf-8")
headers = {"Content-Type": "application/json", "User-Agent": str(_IN.get("user_agent") or "nyairo-desktop/` + versionLabel + `")}
if api_key:
    headers["Authorization"] = "Bearer " + api_key
req = urllib.request.Request(url, data=payload, headers=headers, method="POST")
t0 = time.time()
try:
    with urllib.request.urlopen(req, timeout=12) as resp:
        ms = int((time.time() - t0) * 1000)
        body = json.loads(resp.read().decode("utf-8", errors="replace") or "{}")
        rm = body.get("model") or model
        print(json.dumps({"ok": True, "latency_ms": ms, "model": rm, "message": "连接成功（%d ms）· 模型 %s 已响应" % (ms, rm)}, ensure_ascii=False))
except urllib.error.HTTPError as e:
    code = int(getattr(e, "code", 0) or 0)
    raw = ""
    try:
        raw = e.read().decode("utf-8", errors="replace")[:160]
    except Exception:
        pass
    if code in (401, 403):
        msg = "HTTP %d：API 密钥无效或无权限" % code
    elif code == 404:
        msg = "HTTP 404：找不到接口或模型（请检查接口地址是否漏了 /v1，或模型名是否正确）"
    elif code == 429:
        msg = "HTTP 429：额度不足或请求过于频繁"
    else:
        msg = "HTTP %d：%s" % (code, raw or "服务端返回错误")
    print(json.dumps({"ok": False, "reason": msg}, ensure_ascii=False))
except Exception as e:
    print(json.dumps({"ok": False, "reason": "无法连接到接口地址（%s）" % type(e).__name__}, ensure_ascii=False))
`, map[string]any{
			"cfg":        d.cfg.Profile + "/config.yaml",
			"model":      strings.TrimSpace(req.Model),
			"base_url":   strings.TrimSpace(req.BaseURL),
			"api_key":    strings.TrimSpace(req.APIKey),
			"user_agent": "nyairo-desktop/" + versionLabel,
		})
		out, err := pyExec(d.cfg, script, 16*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
			return
		}
		var res map[string]any
		if json.Unmarshal([]byte(out), &res) != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "解析测试结果失败"})
			return
		}
		writeJSON(w, 200, res)
	})
}
