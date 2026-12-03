package main

// v07_extra.go：v0.7 日常生活与房间陈设、主动搭话、随机专属小镇生成与一键备份搬家
//   1. /api/v07/room-display ：把她买回家的花与物品、正在读的书与批注、最新相册照片、以及今日生活足迹汇总成直观的房间陈设架
//   2. /api/v07/proactive    ：检测她最近完成的阅读手记、外出买花或记挂的问题，在非免打扰时段生成主动搭话提醒
//   3. /api/v07/worldgen     ：调用底层 components/worldgen 生成专属小镇（海边/山町/住宅/农庄），支持预览与切换
//   4. /api/v07/backup       ：一键将个人档案（人设、记忆、说法本、手账与世界状态）打包备份到本地 .tar.gz 或从备份恢复

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ProactiveConfig struct {
	Enabled      bool     `json:"enabled"`
	QuietStart   string   `json:"quiet_start"` // 默认 "23:30"
	QuietEnd     string   `json:"quiet_end"`   // 默认 "07:30"
	DismissedIDs []string `json:"dismissed_ids"`
}

var proactiveMu sync.Mutex

// suitcaseMu 行李箱导出/导入单飞互斥：export 与 import 共用同一把锁（同一行李箱资源域），
// 第二个并发请求直接返回 409 忙碌，不排队阻塞。
var suitcaseMu sync.Mutex

func proactiveConfigPath() string {
	return filepath.Join(appDataDir(), ".nyairo-v07-proactive.json")
}

func legacyProactiveConfigPath() string {
	return filepath.Join(appDataDir(), "proactive.json")
}

func normalizeHHMM(s, fallback string) string {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) == 2 {
		h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 == nil && err2 == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59 {
			return fmt.Sprintf("%02d:%02d", h, m)
		}
	}
	if h, err := strconv.Atoi(s); err == nil && h >= 0 && h <= 23 {
		return fmt.Sprintf("%02d:00", h)
	}
	return fallback
}

func parseHHMMMinutes(s string, defMin int) int {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) == 2 {
		h, err1 := strconv.Atoi(parts[0])
		m, err2 := strconv.Atoi(parts[1])
		if err1 == nil && err2 == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59 {
			return h*60 + m
		}
	}
	return defMin
}

func isTimeInQuietWindow(nowMin int, startHHMM, endHHMM string) bool {
	sMin := parseHHMMMinutes(startHHMM, 23*60+30)
	eMin := parseHHMMMinutes(endHHMM, 7*60+30)
	if sMin == eMin {
		return false
	}
	if sMin < eMin {
		return nowMin >= sMin && nowMin < eMin
	}
	return nowMin >= sMin || nowMin < eMin
}

func loadProactiveConfig() ProactiveConfig {
	proactiveMu.Lock()
	defer proactiveMu.Unlock()
	cfg := ProactiveConfig{
		Enabled:      true,
		QuietStart:   "23:30",
		QuietEnd:     "07:30",
		DismissedIDs: []string{},
	}
	raw, err := os.ReadFile(proactiveConfigPath())
	if err != nil {
		raw, err = os.ReadFile(legacyProactiveConfigPath())
		if err != nil {
			return cfg
		}
	}
	_ = json.Unmarshal(raw, &cfg)
	cfg.QuietStart = normalizeHHMM(cfg.QuietStart, "23:30")
	cfg.QuietEnd = normalizeHHMM(cfg.QuietEnd, "07:30")
	if cfg.DismissedIDs == nil {
		cfg.DismissedIDs = []string{}
	}
	return cfg
}

func saveProactiveConfig(cfg ProactiveConfig) {
	proactiveMu.Lock()
	defer proactiveMu.Unlock()
	_ = os.MkdirAll(appDataDir(), 0o700)
	cfg.QuietStart = normalizeHHMM(cfg.QuietStart, "23:30")
	cfg.QuietEnd = normalizeHHMM(cfg.QuietEnd, "07:30")
	if len(cfg.DismissedIDs) > 120 {
		cfg.DismissedIDs = cfg.DismissedIDs[len(cfg.DismissedIDs)-120:]
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err == nil {
		_ = os.WriteFile(proactiveConfigPath(), raw, 0o600)
		_ = os.WriteFile(legacyProactiveConfigPath(), raw, 0o600)
	}
}

var (
	validWorldSlugRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_\-]{1,40}$`)
	injectedEnvFullRe   = regexp.MustCompile(`^\[当前真实处境与自主节律（非对方台词[^\]]*）\][\s\S]*?【伴侣此刻发来的原话】\r?\n`)
	injectedEnvBlockRe  = regexp.MustCompile(`^\[当前真实处境与自主节律（非对方台词[^\]]*）\]\r?\n[\s\S]*?\r?\n\r?\n`)
	injectedEnvHeaderRe = regexp.MustCompile(`^【伴侣此刻发来的原话】\r?\n`)
)

// stripInjectedTurnEnvelope 循环剥离历史遗留的内部情境导引前缀与“【伴侣此刻发来的原话】”标签，保持用户原话干净。
func stripInjectedTurnEnvelope(s string) string {
	cur := s
	for i := 0; i < 8; i++ {
		var next string
		switch {
		case injectedEnvFullRe.MatchString(cur):
			loc := injectedEnvFullRe.FindStringIndex(cur)
			next = cur[loc[1]:]
		case injectedEnvBlockRe.MatchString(cur):
			loc := injectedEnvBlockRe.FindStringIndex(cur)
			next = cur[loc[1]:]
		case injectedEnvHeaderRe.MatchString(cur):
			loc := injectedEnvHeaderRe.FindStringIndex(cur)
			next = cur[loc[1]:]
		default:
			return cur
		}
		cur = strings.TrimLeft(next, "\r\n")
	}
	return cur
}

func (d *Desktop) ephemeralTurnHintPath() string {
	if strings.TrimSpace(d.cfg.DayRoot) == "" {
		return ""
	}
	// 单测隔离保护：当 Profile 为本机临时目录而 DayRoot 未显式改写时，绝不触碰真实 WSL 目录
	if filepath.VolumeName(d.cfg.Profile) != "" && filepath.VolumeName(d.cfg.DayRoot) == "" {
		return filepath.Join(filepath.Clean(d.cfg.Profile), "day-ephemeral", "phone", "ephemeral_turn_hint.json")
	}
	p := d.cfg.Paths()
	return p.unc(strings.TrimRight(d.cfg.DayRoot, "/") + "/phone/ephemeral_turn_hint.json")
}

// writeEphemeralTurnHint 将单轮瞬时情境与节律导引原子写入 <day_root>/phone/ephemeral_turn_hint.json（由 ChiyoContextEngine 一次性消费并删除，零污染聊天库与记忆库）。
func (d *Desktop) writeEphemeralTurnHint(guidance string) {
	hintPath := d.ephemeralTurnHintPath()
	if hintPath == "" {
		return
	}
	g := strings.TrimSpace(guidance)
	if g == "" {
		_ = os.Remove(hintPath)
		return
	}
	raw, err := json.Marshal(map[string]any{
		"created_at_unix": time.Now().Unix(),
		"ttl_seconds":     90,
		"guidance":        g,
	})
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(hintPath), 0o700)
	tmp := hintPath + ".tmp"
	if wErr := os.WriteFile(tmp, raw, 0o600); wErr == nil {
		if os.Rename(tmp, hintPath) != nil {
			_ = os.WriteFile(hintPath, raw, 0o600)
			_ = os.Remove(tmp)
		}
		return
	}
	_ = os.WriteFile(hintPath, raw, 0o600)
}

const v07WorldGenListScript = `
import base64, json
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
builtin_dir = root / "examples" / "worlds"
user_dir = day_root.parent / ".nyairo-worlds" if str(day_root) not in ("", ".") else (root / ".nyairo-worlds")

entries_by_slug = {}
order_slugs = []

def _scan_dir(base_dir, is_builtin):
    if not base_dir.is_dir():
        return
    for d in sorted(base_dir.iterdir()):
        if not d.is_dir():
            continue
        wf = d / "world.json"
        tf = d / "topology.json"
        if not wf.is_file():
            continue
        try:
            wdoc = json.loads(wf.read_text(encoding="utf-8"))
            places = 0
            if tf.is_file():
                tdoc = json.loads(tf.read_text(encoding="utf-8"))
                places = len(tdoc.get("places") or tdoc.get("locations") or [])
            preset = str(wdoc.get("theme") or wdoc.get("template") or wdoc.get("archetype") or wdoc.get("preset") or "coastal_town")
            slug = d.name
            item = {
                "slug": slug,
                "world_id": str(wdoc.get("world_id") or wdoc.get("id") or slug),
                "name": str(wdoc.get("name") or wdoc.get("title") or slug),
                "region": str(wdoc.get("region") or wdoc.get("description") or wdoc.get("summary") or ""),
                "preset": preset,
                "theme": preset,
                "template": preset,
                "seed": wdoc.get("seed"),
                "locations": places,
                "places_count": places,
                "builtin": bool(is_builtin),
            }
            if slug not in entries_by_slug:
                order_slugs.append(slug)
            entries_by_slug[slug] = item
        except Exception:
            continue

_scan_dir(builtin_dir, True)
_scan_dir(user_dir, False)

active_slug = ""
try:
    aw = json.loads((day_root / "nyairo-active-world.json").read_text(encoding="utf-8"))
    cand = str(aw.get("slug") or "").strip()
    if cand and cand != "world-package":
        active_slug = cand
except Exception:
    pass

if not active_slug:
    for meta_path in (day_root / "nyairo-day-managed.json", day_root / "instance.json", day_root / "one-day" / "instance.json"):
        try:
            mdoc = json.loads(meta_path.read_text(encoding="utf-8"))
            wp = str(mdoc.get("world_package") or "").strip()
            wid = str(mdoc.get("world_id") or "").strip()
            if wp and Path(wp).name != "world-package":
                active_slug = Path(wp).name
                break
            if wid and wid != "world-package":
                active_slug = wid
                break
        except Exception:
            pass

cur_wid = ""
cur_wname = ""
_world_json_candidates = []
for _meta_path in (day_root / "instance.json", day_root / "one-day" / "instance.json"):
    try:
        _mdoc = json.loads(_meta_path.read_text(encoding="utf-8"))
        _wp = str(_mdoc.get("world_package") or "").strip()
        if _wp:
            _wpp = Path(_wp)
            if not _wpp.is_absolute():
                _wpp = _meta_path.parent / _wpp
            _world_json_candidates.append(_wpp / "world.json")
    except Exception:
        pass
_world_json_candidates.extend([
    day_root / "one-day" / "world-package" / "world.json",
    day_root / "world-package" / "world.json",
    day_root / "one-day" / "world-home" / "world-package" / "world.json",
])
for _wf in _world_json_candidates:
    try:
        if not _wf.is_file():
            continue
        cw = json.loads(_wf.read_text(encoding="utf-8"))
        cur_wid = str(cw.get("world_id") or cw.get("id") or cw.get("slug") or "").strip()
        cur_wname = str(cw.get("name") or cw.get("title") or "").strip()
        if cur_wid or cur_wname:
            break
    except Exception:
        continue

if active_slug not in entries_by_slug:
    matched = ""
    if active_slug:
        for s, it in entries_by_slug.items():
            if it.get("world_id") == active_slug or it.get("name") == active_slug:
                matched = s
                break
    if not matched and (cur_wid or cur_wname):
        for s, it in entries_by_slug.items():
            if (cur_wid and (s == cur_wid or it.get("world_id") == cur_wid)) or (cur_wname and it.get("name") == cur_wname):
                matched = s
                break
    if matched:
        active_slug = matched
    elif "nagiura" in entries_by_slug:
        active_slug = "nagiura"
    elif order_slugs:
        active_slug = order_slugs[0]
    else:
        active_slug = "nagiura"

items = []
for s in order_slugs:
    it = dict(entries_by_slug[s])
    it["active"] = (s == active_slug)
    items.append(it)

print(json.dumps({"ok": True, "active_world": active_slug, "worlds": items}, ensure_ascii=False))
`

const v07WorldGenRunScript = `
import base64, json, random, re, sys
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
template_id = str(_IN.get("template") or "procedural").strip()
town_name = str(_IN.get("name") or "").strip()
seed_val = int(_IN.get("seed") or random.randint(1000, 999999))
slug = str(_IN.get("slug") or "").strip().lower()
if not slug:
    slug = f"{template_id}_{seed_val}"

if not re.match(r"^[a-z0-9][a-z0-9_\-]{1,40}$", slug) or ".." in slug or "/" in slug or "\\" in slug:
    print(json.dumps({"ok": False, "reason": "小镇英文代号格式不合法"}, ensure_ascii=False))
    raise SystemExit

if (root / "examples" / "worlds" / slug).exists():
    print(json.dumps({"ok": False, "reason": f"不能覆盖内置小镇「{slug}」，请换一个英文代号"}, ensure_ascii=False))
    raise SystemExit

for p in [root, root / "components"]:
    sys.path.insert(0, str(p))

from components.worldgen import generator, schema

if template_id != "procedural":
    tpl_path = root / "components" / "worldgen" / "templates" / f"{template_id}.json"
    if not tpl_path.is_file():
        print(json.dumps({"ok": False, "reason": f"未知的小镇风格模板：{template_id}"}, ensure_ascii=False))
        raise SystemExit

worlds_parent = day_root.parent / ".nyairo-worlds" if str(day_root) not in ("", ".") else (root / ".nyairo-worlds")
worlds_parent.mkdir(parents=True, exist_ok=True)
out_dir = worlds_parent / slug

docs = generator.generate_world(seed=seed_val, theme=template_id, world_name=town_name or None)
schema.write_package(out_dir, docs)

final_name = town_name or slug
try:
    wdoc = json.loads((out_dir / "world.json").read_text(encoding="utf-8"))
    final_name = str(wdoc.get("name") or wdoc.get("title") or final_name)
    preset_out = str(wdoc.get("theme") or wdoc.get("template") or template_id)
except Exception:
    preset_out = template_id

places_cnt = 0
tf = out_dir / "topology.json"
if tf.is_file():
    try:
        tdoc = json.loads(tf.read_text(encoding="utf-8"))
        places_cnt = len(tdoc.get("places") or tdoc.get("locations") or [])
    except Exception:
        pass

print(json.dumps({
    "ok": True,
    "slug": slug,
    "name": final_name,
    "preset": preset_out,
    "theme": preset_out,
    "template": preset_out,
    "seed": seed_val,
    "locations": places_cnt,
    "places_count": places_cnt,
    "builtin": False,
    "output_dir": str(out_dir),
    "switched": False,
}, ensure_ascii=False))
`

const v07WorldSwitchProbeScript = `
import base64, json
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
slug = str(_IN.get("slug") or "").strip()

user_pkg = (day_root.parent / ".nyairo-worlds" / slug) if str(day_root) not in ("", ".") else (root / ".nyairo-worlds" / slug)
builtin_pkg = root / "examples" / "worlds" / slug

target_dir = None
is_builtin = False
if (user_pkg / "world.json").is_file():
    target_dir = user_pkg
    is_builtin = False
elif (builtin_pkg / "world.json").is_file():
    target_dir = builtin_pkg
    is_builtin = True

if target_dir is None:
    print(json.dumps({"ok": False, "reason": f"找不到小镇世界包：{slug}"}, ensure_ascii=False))
    raise SystemExit

old_slug = ""
try:
    aw = json.loads((day_root / "nyairo-active-world.json").read_text(encoding="utf-8"))
    cand = str(aw.get("slug") or "").strip()
    if cand and cand != "world-package":
        old_slug = cand
except Exception:
    pass

if not old_slug:
    _wf_candidates = []
    _fallback_wid = ""
    for _meta_path in (day_root / "instance.json", day_root / "one-day" / "instance.json"):
        try:
            _mdoc = json.loads(_meta_path.read_text(encoding="utf-8"))
            _wp = str(_mdoc.get("world_package") or "").strip()
            if _wp:
                _wpp = Path(_wp)
                if not _wpp.is_absolute():
                    _wpp = _meta_path.parent / _wpp
                if _wpp.name and _wpp.name != "world-package":
                    old_slug = _wpp.name
                    break
                _wf_candidates.append(_wpp / "world.json")
            _wid = str(_mdoc.get("world_id") or "").strip()
            if _wid and _wid != "world-package" and not _fallback_wid:
                _fallback_wid = _wid
        except Exception:
            pass
    if not old_slug:
        _wf_candidates.extend([
            day_root / "one-day" / "world-package" / "world.json",
            day_root / "world-package" / "world.json",
            day_root / "one-day" / "world-home" / "world-package" / "world.json",
        ])
        for _wf in _wf_candidates:
            try:
                if not _wf.is_file():
                    continue
                cw = json.loads(_wf.read_text(encoding="utf-8"))
                cand = str(cw.get("world_id") or cw.get("id") or cw.get("slug") or "").strip()
                if cand and cand != "world-package":
                    old_slug = cand
                    break
            except Exception:
                continue
    if not old_slug and _fallback_wid:
        old_slug = _fallback_wid

if not old_slug:
    old_slug = "nagiura"

already_active = bool((day_root / "instance.json").is_file() and old_slug == slug)
wdoc = {}
try:
    wdoc = json.loads((target_dir / "world.json").read_text(encoding="utf-8"))
except Exception:
    pass

print(json.dumps({
    "ok": True,
    "target_dir": str(target_dir),
    "builtin": is_builtin,
    "old_slug": old_slug,
    "already_active": already_active,
    "name": str(wdoc.get("name") or wdoc.get("title") or slug),
}, ensure_ascii=False))
`

const v07WorldSwitchExecScript = `
import base64, json, os, re, shutil, subprocess
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
slug = str(_IN.get("slug") or "").strip()
target_pkg_dir = Path(str(_IN.get("target_dir") or ""))

if not (target_pkg_dir / "world.json").is_file():
    print(json.dumps({"ok": False, "reason": f"世界包缺少 world.json：{slug}"}, ensure_ascii=False))
    raise SystemExit

old_slug = ""
try:
    aw = json.loads((day_root / "nyairo-active-world.json").read_text(encoding="utf-8"))
    cand = str(aw.get("slug") or "").strip()
    if cand and cand != "world-package":
        old_slug = cand
except Exception:
    pass
if not old_slug:
    _wf_candidates = []
    _fallback_wid = ""
    for _meta_path in (day_root / "instance.json", day_root / "one-day" / "instance.json"):
        try:
            _mdoc = json.loads(_meta_path.read_text(encoding="utf-8"))
            _wp = str(_mdoc.get("world_package") or "").strip()
            if _wp:
                _wpp = Path(_wp)
                if not _wpp.is_absolute():
                    _wpp = _meta_path.parent / _wpp
                if _wpp.name and _wpp.name != "world-package":
                    old_slug = _wpp.name
                    break
                _wf_candidates.append(_wpp / "world.json")
            _wid = str(_mdoc.get("world_id") or "").strip()
            if _wid and _wid != "world-package" and not _fallback_wid:
                _fallback_wid = _wid
        except Exception:
            pass
    if not old_slug:
        _wf_candidates.extend([
            day_root / "one-day" / "world-package" / "world.json",
            day_root / "world-package" / "world.json",
            day_root / "one-day" / "world-home" / "world-package" / "world.json",
        ])
        for _wf in _wf_candidates:
            try:
                if not _wf.is_file():
                    continue
                cw = json.loads(_wf.read_text(encoding="utf-8"))
                cand = str(cw.get("world_id") or cw.get("id") or cw.get("slug") or "").strip()
                if cand and cand != "world-package":
                    old_slug = cand
                    break
            except Exception:
                continue
    if not old_slug and _fallback_wid:
        old_slug = _fallback_wid
if not old_slug or not re.match(r"^[a-z0-9][a-z0-9_\-]{1,40}$", old_slug):
    old_slug = "nagiura"

archive_root = day_root.parent / ".nyairo-day-worlds"
archive_root.mkdir(parents=True, exist_ok=True)

if day_root.exists() and old_slug != slug:
    old_arc = archive_root / old_slug
    if old_arc.exists():
        shutil.rmtree(old_arc)
    shutil.move(str(day_root), str(old_arc))

target_arc = archive_root / slug
restored = False
if target_arc.is_dir() and (target_arc / "instance.json").is_file():
    if day_root.exists():
        shutil.rmtree(day_root)
    shutil.move(str(target_arc), str(day_root))
    restored = True
elif not (day_root / "instance.json").is_file():
    if day_root.exists():
        shutil.rmtree(day_root)
    py_bin = str(root / "vendor" / "hermes" / ".venv" / "bin" / "python")
    if not Path(py_bin).is_file():
        import sys as _sys
        py_bin = _sys.executable
    day_script = str(root / "scripts" / "nyairo_day.py")
    env = dict(os.environ)
    env["PYTHONPATH"] = str(root)
    cmd = [
        py_bin, day_script, "init",
        "--root", str(day_root),
        "--world-package", str(target_pkg_dir),
        "--lived-needs",
        "--starter-reading",
        "--json",
    ]
    proc = subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=50)
    if proc.returncode != 0 and "--starter-reading" in (proc.stderr or ""):
        cmd_fb = [x for x in cmd if x != "--starter-reading"]
        proc = subprocess.run(cmd_fb, env=env, capture_output=True, text=True, timeout=50)
    if proc.returncode != 0:
        err_msg = (proc.stderr or proc.stdout or "nyairo_day init failed").strip()[:240]
        print(json.dumps({"ok": False, "reason": f"初始化新小镇存档失败：{err_msg}"}, ensure_ascii=False))
        raise SystemExit

day_root.mkdir(parents=True, exist_ok=True)
(day_root / "nyairo-active-world.json").write_text(
    json.dumps({"slug": slug, "package_dir": str(target_pkg_dir)}, ensure_ascii=False, indent=2) + "\n",
    encoding="utf-8",
)

print(json.dumps({
    "ok": True,
    "slug": slug,
    "old_slug": old_slug,
    "restored": restored,
    "package_dir": str(target_pkg_dir),
}, ensure_ascii=False))
`

func (d *Desktop) switchWorldPackage(slug string) (map[string]any, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if !validWorldSlugRe.MatchString(slug) {
		return nil, errors.New("无效的小镇代号")
	}
	if strings.TrimSpace(d.cfg.DayRoot) == "" {
		return nil, errors.New("尚未配置 DayRoot 目录")
	}

	probePy := pyScriptWithInput(v07WorldSwitchProbeScript, map[string]any{
		"root":     d.cfg.Root,
		"day_root": d.cfg.DayRoot,
		"slug":     slug,
	})
	probeRaw, err := pyExec(d.cfg, probePy, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("检查目标小镇失败：%s", shortErr(err))
	}
	var probe map[string]any
	if json.Unmarshal([]byte(probeRaw), &probe) != nil {
		return nil, errors.New("解析目标小镇信息失败")
	}
	if okFlag, _ := probe["ok"].(bool); !okFlag {
		rsn, _ := probe["reason"].(string)
		if rsn == "" {
			rsn = "找不到指定的小镇世界包"
		}
		return nil, errors.New(rsn)
	}
	targetDir, _ := probe["target_dir"].(string)
	townName, _ := probe["name"].(string)
	if already, _ := probe["already_active"].(bool); already {
		invalidateWorldPackageCache()
		d.invalidatePhoneCSRF()
		ensureV05Runtime(d.cfg, nil)
		return map[string]any{
			"ok":             true,
			"switched":       true,
			"already_active": true,
			"slug":           slug,
			"active_world":   slug,
			"name":           townName,
			"day_online":     portOpen(d.cfg.DayPort),
		}, nil
	}

	edPort := d.cfg.EditorPort
	if edPort <= 0 {
		edPort = 8766
	}
	wasEditorRunning := editorHTTPReady(edPort) || portOpen(edPort)

	stopV05Runtime(d.cfg, nil)

	execPy := pyScriptWithInput(v07WorldSwitchExecScript, map[string]any{
		"root":       d.cfg.Root,
		"day_root":   d.cfg.DayRoot,
		"slug":       slug,
		"target_dir": targetDir,
	})
	execRaw, err := pyExec(d.cfg, execPy, 60*time.Second)
	if err != nil {
		return nil, fmt.Errorf("切换小镇存档失败：%s", shortErr(err))
	}
	var execDoc map[string]any
	if json.Unmarshal([]byte(execRaw), &execDoc) != nil {
		return nil, errors.New("解析小镇切换回执失败")
	}
	if okFlag, _ := execDoc["ok"].(bool); !okFlag {
		rsn, _ := execDoc["reason"].(string)
		if rsn == "" {
			rsn = "切换小镇失败"
		}
		return nil, errors.New(rsn)
	}

	invalidateWorldPackageCache()
	d.invalidatePhoneCSRF()
	ensureV05Runtime(d.cfg, nil)

	editorReloaded := false
	if wasEditorRunning {
		if _, _, edErr := d.ensureWorldEditorRunningOpts(true); edErr == nil {
			editorReloaded = true
		}
	}

	return map[string]any{
		"ok":              true,
		"switched":        true,
		"slug":            slug,
		"active_world":    slug,
		"name":            townName,
		"old_slug":        execDoc["old_slug"],
		"restored":        execDoc["restored"],
		"package_dir":     targetDir,
		"day_online":      portOpen(d.cfg.DayPort),
		"editor_reloaded": editorReloaded,
	}, nil
}

// scrubPartnerDeskNotes 保证桌面端伴侣视角绝不透传未发短笺正文、草稿标题或明日便签私人标题，
// 即使上游意外带了额外字段也在本机网关侧兜底剥离。
func scrubPartnerDeskNotes(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false
	out["partner_preview_available"] = false

	if shares, ok := out["shares"].(map[string]any); ok {
		sCopy := make(map[string]any, len(shares))
		for k, v := range shares {
			sCopy[k] = v
		}
		if retained, ok := sCopy["retained"].([]any); ok {
			cleanRows := make([]any, 0, len(retained))
			for _, item := range retained {
				if row, ok := item.(map[string]any); ok {
					rCopy := make(map[string]any, len(row))
					for rk, rv := range row {
						if rk == "text" || rk == "title" || rk == "defer_condition" || rk == "dropped_reason" {
							continue
						}
						rCopy[rk] = rv
					}
					rCopy["body_withheld"] = true
					rCopy["text_withheld"] = true
					cleanRows = append(cleanRows, rCopy)
				}
			}
			sCopy["retained"] = cleanRows
		}
		out["shares"] = sCopy
	}

	if tom, ok := out["tomorrow"].(map[string]any); ok {
		tCopy := make(map[string]any, len(tom))
		for k, v := range tom {
			tCopy[k] = v
		}
		if items, ok := tCopy["items"].([]any); ok {
			cleanItems := make([]any, 0, len(items))
			for _, item := range items {
				if row, ok := item.(map[string]any); ok {
					rCopy := make(map[string]any, len(row))
					for rk, rv := range row {
						if rk == "title" || rk == "text" || rk == "body" {
							continue
						}
						rCopy[rk] = rv
					}
					rCopy["title_withheld"] = true
					rCopy["private_text_included"] = false
					cleanItems = append(cleanItems, rCopy)
				}
			}
			tCopy["items"] = cleanItems
		}
		out["tomorrow"] = tCopy
	}
	return out
}

// scrubPartnerKeepsakes 保证伴侣默认视角下：
//   - 锁屏只暴露 has_lockscreen / status / updated_at / reason_code，绝不透传 album_artifact_id、caption、路径或哈希；
//   - 冰箱贴只保留真实 LOCAL_DELIVERED 且当前可读条目的已投递摘要，被治理或未投递条目一律剥离正文。
func scrubPartnerKeepsakes(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"

	if ls, ok := out["lockscreen"].(map[string]any); ok {
		out["lockscreen"] = map[string]any{
			"status":         ls["status"],
			"has_lockscreen": ls["has_lockscreen"],
			"reason_code":    ls["reason_code"],
			"updated_at":     ls["updated_at"],
		}
	}

	if pins, ok := out["fridge_pins"].([]any); ok {
		cleanPins := make([]any, 0, len(pins))
		for _, item := range pins {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rCopy := make(map[string]any, len(row))
			stateStr, _ := row["state"].(string)
			statusStr, _ := row["status"].(string)
			withheldFlag, _ := row["text_withheld"].(bool)
			allowText := stateStr == "LOCAL_DELIVERED" && statusStr == "available" && !withheldFlag
			for rk, rv := range row {
				if rk == "title" || rk == "defer_condition" || rk == "dropped_reason" || rk == "path" || rk == "sha256" {
					continue
				}
				if !allowText && (rk == "text" || rk == "summary" || rk == "text_chars") {
					continue
				}
				rCopy[rk] = rv
			}
			if !allowText {
				rCopy["text_withheld"] = true
			}
			cleanPins = append(cleanPins, rCopy)
		}
		out["fridge_pins"] = cleanPins
	}
	delete(out, "subject_slow_letter_drafts")
	delete(out, "subject_draft_count")
	delete(out, "hidden_draft_count")
	delete(out, "unshared_draft_count")
	delete(out, "private_draft_count")
	if rawOwn, hasOwn := out["own_slow_letter_drafts"]; hasOwn {
		out["own_slow_letter_drafts"] = scrubPartnerOwnSlowLetterDrafts(rawOwn)
	}
	return out
}

// scrubPartnerOwnSlowLetterDrafts 纵深防御：仅保留 author_side == "partner" 的伴侣本人慢信草稿，
// 主体侧未投递静置草稿与任何私密计数一律整条剥除（零计数泄漏）。
func scrubPartnerOwnSlowLetterDrafts(rawVal any) []any {
	rows, ok := rawVal.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(rows))
	for _, item := range rows {
		dm, isMap := item.(map[string]any)
		if !isMap {
			continue
		}
		authorSide, _ := dm["author_side"].(string)
		if !strings.EqualFold(strings.TrimSpace(authorSide), "partner") {
			continue
		}
		cp := make(map[string]any, len(dm))
		for _, k := range []string{
			"draft_id", "title", "body", "text", "postmark_place",
			"status", "drafted_at", "updated_at", "cools_until",
			"cooling_hours", "remaining_cooling_seconds", "ready_to_post",
			"revision_count",
		} {
			if v, exists := dm[k]; exists {
				cp[k] = v
			}
		}
		cp["author_side"] = "partner"
		kept = append(kept, cp)
	}
	return kept
}

// scrubPartnerLetters 保证伴侣默认视角下：
//   - 只有真实 LOCAL_DELIVERED 且未扣留的分日信才暴露已投递分享正文；
//   - DRAFT / DEFERRED 或被治理条目一律剥离正文与私人标题；
//   - own_slow_letter_drafts 仅保留 author_side == "partner" 的伴侣本人草稿，主体草稿零保留零计数。
func scrubPartnerLetters(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "subject_slow_letter_drafts" || lk == "subject_draft_count" ||
			lk == "hidden_draft_count" || lk == "unshared_draft_count" ||
			lk == "private_draft_count" || lk == "total_draft_count" ||
			lk == "slow_letter_draft_count" {
			continue
		}
		out[k] = v
	}
	out["view"] = "partner_default"
	out["letter_type_is_not_a_store"] = true

	if rawOwn, hasOwn := out["own_slow_letter_drafts"]; hasOwn {
		cleanOwn := scrubPartnerOwnSlowLetterDrafts(rawOwn)
		out["own_slow_letter_drafts"] = cleanOwn
		if _, hasCnt := out["own_slow_letter_drafts_count"]; hasCnt {
			out["own_slow_letter_drafts_count"] = len(cleanOwn)
		}
	}

	if rows, ok := out["letters"].([]any); ok {
		cleanRows := make([]any, 0, len(rows))
		for _, item := range rows {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rCopy := make(map[string]any, len(row))
			stateStr, _ := row["state"].(string)
			delivFlag, _ := row["delivered"].(bool)
			statusStr, _ := row["status"].(string)
			withheldFlag, _ := row["text_withheld"].(bool)
			allowText := stateStr == "LOCAL_DELIVERED" && delivFlag && statusStr != "withheld" && !withheldFlag
			for rk, rv := range row {
				if rk == "title" || rk == "defer_condition" || rk == "dropped_reason" {
					continue
				}
				if !allowText && (rk == "text" || rk == "summary" || rk == "text_chars") {
					continue
				}
				rCopy[rk] = rv
			}
			rCopy["source_work_body_included"] = false
			rCopy["letter_type"] = nil
			if !allowText {
				rCopy["text"] = nil
				rCopy["text_withheld"] = true
			}
			cleanRows = append(cleanRows, rCopy)
		}
		out["letters"] = cleanRows
	}
	return out
}

// scrubPartnerWorkbench 保证伴侣默认视角下：
//   - 创作托盘只保留 has_materials / counts / status / updated_at / no_obligation=true；
//   - 绝不透传私人备注 note、相册图引用 images、参考资料 materials 或私人作品 work 详情。
func scrubPartnerWorkbench(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	return map[string]any{
		"schema":        raw["schema"],
		"read_only":     true,
		"view":          "partner_default",
		"state":         raw["state"],
		"has_materials": raw["has_materials"],
		"counts":        raw["counts"],
		"status":        raw["status"],
		"updated_at":    raw["updated_at"],
		"no_obligation": true,
		"local_only":    true,
	}
}

// scrubPartnerTrioExchange 保证伴侣默认视角下：
//   - 她的挑选列表只暴露真实 LOCAL_DELIVERED 且当前可读条目的已投递正文，剥离任何未投递或被治理正文与来源标题；
//   - 伴侣挑选列表保留 partner_contributed=true，并固定 no_obligation=true。
func scrubPartnerTrioExchange(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["no_obligation"] = true
	out["partner_contributed"] = true

	if herMap, ok := out["her"].(map[string]any); ok {
		hCopy := make(map[string]any, len(herMap))
		for k, v := range herMap {
			hCopy[k] = v
		}
		if picks, ok := hCopy["picks"].([]any); ok {
			cleanPicks := make([]any, 0, len(picks))
			for _, item := range picks {
				row, ok := item.(map[string]any)
				if !ok {
					continue
				}
				rCopy := make(map[string]any, len(row))
				stateStr, _ := row["state"].(string)
				statusStr, _ := row["status"].(string)
				withheldFlag, _ := row["text_withheld"].(bool)
				allowText := stateStr == "LOCAL_DELIVERED" && statusStr == "available" && !withheldFlag
				for rk, rv := range row {
					if rk == "title" || rk == "source_ref" || rk == "source_artifact_id" || rk == "defer_condition" || rk == "dropped_reason" {
						continue
					}
					if !allowText && (rk == "text" || rk == "summary" || rk == "text_chars") {
						continue
					}
					rCopy[rk] = rv
				}
				rCopy["source_text_included"] = false
				if !allowText {
					rCopy["text_withheld"] = true
				}
				cleanPicks = append(cleanPicks, rCopy)
			}
			hCopy["picks"] = cleanPicks
		}
		out["her"] = hCopy
	}
	return out
}

// scrubPartnerTentativePlans 保证伴侣默认视角下：
//   - 正式今日安排 arrangements 只保留安全计数与日期，剥离任何私人标题 plan_titles / plans_detail / source_refs / memo；
//   - 暂定项固定标记 auto_hijack_activity=false、no_obligation=true。
func scrubPartnerTentativePlans(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["auto_hijack_activity"] = false
	out["no_obligation"] = true

	if arr, ok := out["arrangements"].(map[string]any); ok {
		aCopy := make(map[string]any, len(arr))
		for k, v := range arr {
			if k == "plan_titles" || k == "plans_detail" || k == "source_refs" || k == "resume_point" || k == "memo" || k == "work_refs" {
				continue
			}
			aCopy[k] = v
		}
		out["arrangements"] = aCopy
	}
	return out
}

// scrubPartnerWardrobe 保证伴侣默认视角下：
//   - 剥离搭配私人备注 pairing_note 与底层 item_instance_id；
//   - 固定标记 view=partner_default、selection_only=true、not_ownership_claim=true。
func scrubPartnerWardrobe(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["pairing_note"] = nil
	out["pairing_note_included"] = false
	out["private_text_included"] = false
	out["selection_only"] = true
	out["not_ownership_claim"] = true

	stripSlotMap := func(groupKey string) {
		grp, ok := out[groupKey].(map[string]any)
		if !ok {
			return
		}
		gCopy := make(map[string]any, len(grp))
		for slotName, slotVal := range grp {
			slotMap, ok := slotVal.(map[string]any)
			if !ok {
				gCopy[slotName] = slotVal
				continue
			}
			sCopy := make(map[string]any, len(slotMap))
			for sk, sv := range slotMap {
				if sk == "item" {
					if itemMap, ok := sv.(map[string]any); ok {
						iCopy := make(map[string]any, len(itemMap))
						for ik, iv := range itemMap {
							if ik == "item_instance_id" {
								continue
							}
							iCopy[ik] = iv
						}
						sCopy[sk] = iCopy
						continue
					}
				}
				sCopy[sk] = sv
			}
			gCopy[slotName] = sCopy
		}
		out[groupKey] = gCopy
	}
	stripSlotMap("outfit")
	stripSlotMap("accessories")

	if relList, ok := out["related_owned_items"].([]any); ok {
		cleanRel := make([]any, 0, len(relList))
		for _, r := range relList {
			rm, ok := r.(map[string]any)
			if !ok {
				continue
			}
			rCopy := make(map[string]any, len(rm))
			for rk, rv := range rm {
				if rk == "item_instance_id" {
					continue
				}
				rCopy[rk] = rv
			}
			cleanRel = append(cleanRel, rCopy)
		}
		out["related_owned_items"] = cleanRel
	}
	return out
}

// scrubPartnerPocketLists 保证伴侣默认视角下：
//   - 个人三类清单只保留 shared=true 条目的 title + status，剥离任何私人理由、期待、取舍、备注、entry_id 与私人计数；
//   - 伴侣建议卡固定 partner_contributed=true，且 no_obligation=true、no_future_items_created=true。
func scrubPartnerPocketLists(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false
	out["counts_are_visible_only"] = true
	out["no_obligation"] = true
	out["no_future_items_created"] = true

	cleanLists := map[string]any{
		"playlist":    []any{},
		"favorites":   []any{},
		"want_to_try": []any{},
	}
	cleanCounts := map[string]any{
		"playlist":    0,
		"favorites":   0,
		"want_to_try": 0,
	}
	if listsMap, ok := out["lists"].(map[string]any); ok {
		for _, kind := range []string{"playlist", "favorites", "want_to_try"} {
			rows, _ := listsMap[kind].([]any)
			vis := make([]any, 0, len(rows))
			for _, item := range rows {
				rm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				sh, _ := rm["shared"].(bool)
				if !sh {
					continue
				}
				titleStr, _ := rm["title"].(string)
				statusStr, _ := rm["status"].(string)
				if titleStr == "" {
					continue
				}
				vis = append(vis, map[string]any{
					"title":  titleStr,
					"status": statusStr,
					"shared": true,
				})
			}
			cleanLists[kind] = vis
			cleanCounts[kind] = len(vis)
		}
	}
	out["lists"] = cleanLists
	out["counts"] = cleanCounts
	return out
}

// scrubPartnerWorkRevisit 确保作品并排回看在伴侣侧只保留 delivered_share_text 摘要，绝不透出 owner 原文摘要。
func scrubPartnerWorkRevisit(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	if vers, ok := out["versions"].(map[string]any); ok {
		vCopy := make(map[string]any, len(vers))
		for _, sideKey := range []string{"left", "right"} {
			sm, ok := vers[sideKey].(map[string]any)
			if !ok {
				continue
			}
			sCopy := make(map[string]any, len(sm))
			for sk, sv := range sm {
				sCopy[sk] = sv
			}
			st, _ := sCopy["status"].(string)
			basis, _ := sCopy["excerpt_basis"].(string)
			if st != "available" || basis != "delivered_share_text" {
				sCopy["status"] = "withheld"
				sCopy["excerpt"] = nil
				sCopy["excerpt_chars"] = 0
				sCopy["content_sha256"] = nil
			}
			sCopy["source_work_body_included"] = false
			vCopy[sideKey] = sCopy
		}
		out["versions"] = vCopy
	}
	return out
}

// collectRevisitableDeliveredWorks 从已送达分享列表中汇总拥有 >=2 个不同已送达版本的作品，方便伴侣一键并排对照。
func collectRevisitableDeliveredWorks(sharesDoc map[string]any) []map[string]any {
	out := []map[string]any{}
	if sharesDoc == nil {
		return out
	}
	if okFlag, _ := sharesDoc["ok"].(bool); !okFlag {
		return out
	}
	data, _ := sharesDoc["data"].(map[string]any)
	rows, _ := data["shares"].([]any)
	if len(rows) == 0 {
		return out
	}
	type verRec struct {
		VersionID   string `json:"version_id"`
		ShareID     string `json:"share_id"`
		Title       string `json:"title"`
		DeliveredAt string `json:"delivered_at"`
	}
	byArt := map[string][]verRec{}
	artOrder := []string{}
	artTitle := map[string]string{}

	for _, item := range rows {
		rm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		st, _ := rm["state"].(string)
		deliv, _ := rm["delivered"].(bool)
		withheld, _ := rm["text_withheld"].(bool)
		if st != "LOCAL_DELIVERED" || !deliv || withheld {
			continue
		}
		src, _ := rm["source"].(map[string]any)
		artID, _ := src["artifact_id"].(string)
		verID, _ := src["version_id"].(string)
		if artID == "" || verID == "" {
			continue
		}
		if _, seen := byArt[artID]; !seen {
			artOrder = append(artOrder, artID)
		}
		already := false
		for _, ex := range byArt[artID] {
			if ex.VersionID == verID {
				already = true
				break
			}
		}
		if already {
			continue
		}
		shID, _ := rm["share_id"].(string)
		titleStr, _ := rm["title"].(string)
		tsStr, _ := rm["updated_at"].(string)
		if artTitle[artID] == "" && titleStr != "" {
			artTitle[artID] = titleStr
		}
		byArt[artID] = append(byArt[artID], verRec{
			VersionID:   verID,
			ShareID:     shID,
			Title:       titleStr,
			DeliveredAt: tsStr,
		})
	}

	for _, artID := range artOrder {
		vers := byArt[artID]
		if len(vers) < 2 {
			continue
		}
		// shares 通常按新到旧返回：取更早一版为 left，较新一版为 right
		sort.SliceStable(vers, func(i, j int) bool {
			return vers[i].DeliveredAt < vers[j].DeliveredAt
		})
		leftV := vers[0]
		rightV := vers[len(vers)-1]
		label := artTitle[artID]
		if label == "" {
			label = "已送达作品 · " + artID
		}
		vList := make([]map[string]any, 0, len(vers))
		for _, v := range vers {
			vList = append(vList, map[string]any{
				"version_id":   v.VersionID,
				"share_id":     v.ShareID,
				"delivered_at": v.DeliveredAt,
			})
		}
		out = append(out, map[string]any{
			"artifact_id":      artID,
			"label":            label,
			"left_version_id":  leftV.VersionID,
			"right_version_id": rightV.VersionID,
			"version_count":    len(vers),
			"versions":         vList,
		})
	}
	return out
}

// scrubPartnerBenchBookstore 保证长椅重访与书店橱窗在伴侣默认视角下：
//   - 长椅只保留 shared=true 的重访留痕并剥离 operation_key，明确 no_streak_score=true；
//   - 书店橱窗只保留公开书签的标题（剥离私人备注 note 与 bookmark_id），明确 reading_completed=false、model_calls=false。
func scrubPartnerBenchBookstore(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false

	if benchMap, ok := out["bench"].(map[string]any); ok {
		bCopy := make(map[string]any, len(benchMap))
		for k, v := range benchMap {
			bCopy[k] = v
		}
		bCopy["no_streak_score"] = true
		bCopy["no_obligation"] = true
		cleanVisits := []any{}
		if rows, ok := bCopy["visits"].([]any); ok {
			for _, item := range rows {
				rm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				sh, _ := rm["shared"].(bool)
				if !sh {
					continue
				}
				cleanVisits = append(cleanVisits, map[string]any{
					"visit_id":   rm["visit_id"],
					"place_id":   rm["place_id"],
					"place_name": rm["place_name"],
					"note":       rm["note"],
					"visited_at": rm["visited_at"],
					"shared":     true,
				})
			}
		}
		bCopy["visits"] = cleanVisits
		out["bench"] = bCopy
	}

	if winMap, ok := out["bookstore_window"].(map[string]any); ok {
		wCopy := make(map[string]any, len(winMap))
		for k, v := range winMap {
			wCopy[k] = v
		}
		wCopy["reading_completed"] = false
		wCopy["model_calls"] = false
		cleanBk := []any{}
		if rows, ok := wCopy["her_bookmarks"].([]any); ok {
			for _, item := range rows {
				rm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				sh, _ := rm["shared"].(bool)
				if !sh {
					continue
				}
				cleanBk = append(cleanBk, map[string]any{
					"book_code":  rm["book_code"],
					"title":      rm["title"],
					"shared":     true,
					"updated_at": rm["updated_at"],
				})
			}
		}
		wCopy["her_bookmarks"] = cleanBk
		out["bookstore_window"] = wCopy
	}
	return out
}

// scrubPartnerRoutesMarket 保证散步路线与虚拟预算集市在伴侣默认视角下：
//   - 路线只保留 shared=true 条目，且强制移除底层 album_artifact_id（仅保留 photo_status）；
//   - 集市心愿只保留公开条目并剥离私人 memo，明确 virtual_currency_only=true、does_not_debit_wallet=true、real_money_involved=false。
func scrubPartnerRoutesMarket(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false

	cleanRoutes := []any{}
	if rows, ok := out["routes"].([]any); ok {
		for _, item := range rows {
			rm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			sh, _ := rm["shared"].(bool)
			if !sh {
				continue
			}
			rCopy := map[string]any{
				"route_id":     rm["route_id"],
				"title":        rm["title"],
				"stops":        rm["stops"],
				"photo_status": rm["photo_status"],
				"caption":      rm["caption"],
				"shared":       true,
				"updated_at":   rm["updated_at"],
			}
			cleanRoutes = append(cleanRoutes, rCopy)
		}
	}
	out["routes"] = cleanRoutes

	if mktMap, ok := out["festival_market"].(map[string]any); ok {
		mCopy := make(map[string]any, len(mktMap))
		for k, v := range mktMap {
			mCopy[k] = v
		}
		mCopy["virtual_currency_only"] = true
		mCopy["does_not_debit_wallet"] = true
		mCopy["real_money_involved"] = false
		mCopy["changes_relationship"] = false
		cleanWishes := []any{}
		if rows, ok := mCopy["her_wishes"].([]any); ok {
			for _, item := range rows {
				rm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				sh, _ := rm["shared"].(bool)
				if !sh {
					continue
				}
				cleanWishes = append(cleanWishes, map[string]any{
					"wish_id":        rm["wish_id"],
					"stall_code":     rm["stall_code"],
					"stall_title":    rm["stall_title"],
					"budget_cap_jpy": rm["budget_cap_jpy"],
					"shared":         true,
					"updated_at":     rm["updated_at"],
				})
			}
		}
		mCopy["her_wishes"] = cleanWishes
		out["festival_market"] = mCopy
	}
	return out
}

// scrubPartnerGalleryBlueprint 保证小展廊在伴侣侧只保留 delivered_share_text 展品摘要，未投递版本连同展签一并扣留。
func scrubPartnerGalleryBlueprint(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false

	if galMap, ok := out["gallery"].(map[string]any); ok {
		gCopy := make(map[string]any, len(galMap))
		for k, v := range galMap {
			gCopy[k] = v
		}
		cleanEx := []any{}
		availCount := 0
		if rows, ok := gCopy["exhibits"].([]any); ok {
			for _, item := range rows {
				rm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				st, _ := rm["status"].(string)
				basis, _ := rm["excerpt_basis"].(string)
				if st == "available" && basis == "delivered_share_text" {
					availCount++
					cleanEx = append(cleanEx, map[string]any{
						"exhibit_id":         rm["exhibit_id"],
						"artifact_id":        rm["artifact_id"],
						"version_id":         rm["version_id"],
						"version_number":     rm["version_number"],
						"title":              rm["title"],
						"status":             "available",
						"excerpt_basis":      "delivered_share_text",
						"excerpt":            rm["excerpt"],
						"wall_caption":       rm["wall_caption"],
						"delivered_share_id": rm["delivered_share_id"],
						"delivered_at":       rm["delivered_at"],
						"curated_at":         rm["curated_at"],
					})
				} else {
					rc, _ := rm["reason_code"].(string)
					if rc == "" {
						rc = "VERSION_NOT_DELIVERED"
					}
					cleanEx = append(cleanEx, map[string]any{
						"exhibit_id":    rm["exhibit_id"],
						"status":        "withheld",
						"reason_code":   rc,
						"excerpt_basis": "delivered_share_text",
						"excerpt":       nil,
						"wall_caption":  nil,
						"curated_at":    rm["curated_at"],
					})
				}
			}
		}
		gCopy["exhibits"] = cleanEx
		gCopy["available_count"] = availCount
		gCopy["withheld_count"] = len(cleanEx) - availCount
		gCopy["excerpt_basis"] = "delivered_share_text"
		gCopy["new_share_created"] = false
		gCopy["permission_granted"] = false
		out["gallery"] = gCopy
	}

	if bpMap, ok := out["place_blueprints"].(map[string]any); ok {
		bCopy := make(map[string]any, len(bpMap))
		for k, v := range bpMap {
			bCopy[k] = v
		}
		bCopy["blueprint_only"] = true
		bCopy["does_not_mutate_world_topology"] = true
		bCopy["no_obligation"] = true
		out["place_blueprints"] = bCopy
	}
	return out
}

// scrubPartnerFirstRoomHabits 保证首日房间对比、盆栽插画连结与共同习惯册在伴侣视角下：
//   - first_room 强制剥离私密 album_artifact_id 与 note，保留 photo_status 与 no_absence_guilt=true；
//   - plant_sketch_links 过滤掉 shared=false 条目，并对相册或未投递作品强制剥离 target_artifact_id；
//   - shared_habits 强制标记 no_hard_constraint=true、does_not_hijack_decision=true。
func scrubPartnerFirstRoomHabits(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false

	if frMap, ok := out["first_room"].(map[string]any); ok {
		fCopy := make(map[string]any, len(frMap))
		for k, v := range frMap {
			if k == "album_artifact_id" || k == "note" {
				continue
			}
			fCopy[k] = v
		}
		fCopy["no_absence_guilt"] = true
		out["first_room"] = fCopy
	}

	if psMap, ok := out["plant_sketch_links"].(map[string]any); ok {
		pCopy := make(map[string]any, len(psMap))
		for k, v := range psMap {
			pCopy[k] = v
		}
		cleanLinks := []any{}
		if rows, ok := pCopy["items"].([]any); ok {
			for _, item := range rows {
				rm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if sh, hasSh := rm["shared"].(bool); hasSh && !sh {
					continue
				}
				tkind, _ := rm["target_kind"].(string)
				tstat, _ := rm["target_status"].(string)
				entry := map[string]any{
					"link_id":          rm["link_id"],
					"plant_id":         rm["plant_id"],
					"plant_name":       rm["plant_name"],
					"target_kind":      tkind,
					"target_status":    tstat,
					"observation_note": rm["observation_note"],
					"updated_at":       rm["updated_at"],
				}
				if tkind == "project" && tstat == "available" {
					if tid, ok := rm["target_artifact_id"].(string); ok && tid != "" {
						entry["target_artifact_id"] = tid
					}
				}
				cleanLinks = append(cleanLinks, entry)
			}
		}
		pCopy["items"] = cleanLinks
		pCopy["visible_count"] = len(cleanLinks)
		out["plant_sketch_links"] = pCopy
	}

	if hbMap, ok := out["shared_habits"].(map[string]any); ok {
		hCopy := make(map[string]any, len(hbMap))
		for k, v := range hbMap {
			hCopy[k] = v
		}
		hCopy["no_hard_constraint"] = true
		hCopy["does_not_hijack_decision"] = true
		out["shared_habits"] = hCopy
	}

	cleanVolumes := []any{}
	if rawVols, ok := out["seasonal_volumes"].([]any); ok {
		for _, item := range rawVols {
			vm, okM := item.(map[string]any)
			if !okM || vm == nil {
				continue
			}
			cleanRefs := []string{}
			if refs, okR := vm["item_refs"].([]any); okR {
				for _, r := range refs {
					if rs, okS := r.(string); okS && strings.TrimSpace(rs) != "" && !v08MatterIDLooksPrivate(rs) {
						cleanRefs = append(cleanRefs, strings.TrimSpace(rs))
					}
				}
			} else if refsStr, okRS := vm["item_refs"].([]string); okRS {
				for _, rs := range refsStr {
					if strings.TrimSpace(rs) != "" && !v08MatterIDLooksPrivate(rs) {
						cleanRefs = append(cleanRefs, strings.TrimSpace(rs))
					}
				}
			}
			slot, _ := vm["shelf_slot"].(string)
			if strings.TrimSpace(slot) == "" {
				slot = "top_shelf"
			}
			cleanVolumes = append(cleanVolumes, map[string]any{
				"volume_id":             vm["volume_id"],
				"season_label":          vm["season_label"],
				"title_cn":              vm["title_cn"],
				"item_refs":             cleanRefs,
				"author_side":           vm["author_side"],
				"shelf_slot":            slot,
				"sealed":                true,
				"daily_token_cost":      0,
				"zero_daily_token_cost": true,
				"archived_at":           vm["archived_at"],
			})
		}
	}
	out["seasonal_volumes"] = cleanVolumes
	return out
}

func scrubPartnerVersionNode(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	st, _ := raw["status"].(string)
	if st != "available" {
		rc, _ := raw["reason_code"].(string)
		if rc == "" {
			rc = "VERSION_NOT_DELIVERED"
		}
		node := map[string]any{
			"status":      "withheld",
			"reason_code": rc,
			"title":       nil,
			"excerpt":     nil,
			"created_at":  nil,
		}
		if _, hasPurpose := raw["purpose"]; hasPurpose {
			node["purpose"] = nil
		}
		if _, hasTaken := raw["taken_at"]; hasTaken {
			node["taken_at"] = nil
		}
		return node
	}
	node := map[string]any{
		"status":      "available",
		"reason_code": nil,
		"artifact_id": raw["artifact_id"],
		"version_id":  raw["version_id"],
		"share_id":    raw["share_id"],
		"title":       raw["title"],
		"excerpt":     raw["excerpt"],
		"created_at":  raw["created_at"],
	}
	if p, hasP := raw["purpose"]; hasP {
		node["purpose"] = p
	}
	if t, hasT := raw["taken_at"]; hasT {
		node["taken_at"] = t
	}
	return node
}

// scrubPartnerGiftsLantern 保证共同礼物与回忆空间「双层灯光」在伴侣默认视角下：
//   - 任何 author_side=="her" 且 stage!="gifted" 的礼物草稿彻底隐去，且绝不暴露隐藏计数；
//   - 未可用关联作品剥离底层 artifact_id/version_id/excerpt；
//   - then_only 模式强制清空 later_remakes 与 later_reflection，且对所有快照节点执行版本投递兜底裁剪。
func scrubPartnerGiftsLantern(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false

	if sgMap, ok := out["shared_gifts"].(map[string]any); ok {
		sCopy := make(map[string]any, len(sgMap))
		for k, v := range sgMap {
			if k == "hidden_count" || k == "her_draft_count" {
				continue
			}
			sCopy[k] = v
		}
		cleanGifts := []any{}
		giftedCount := 0
		if rows, ok := sCopy["gifts"].([]any); ok {
			for _, item := range rows {
				gm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				side, _ := gm["author_side"].(string)
				stage, _ := gm["stage"].(string)
				if side == "her" && stage != "gifted" {
					continue
				}
				if stage == "gifted" {
					giftedCount++
				}
				linkStat, _ := gm["linked_work_status"].(string)
				gRow := map[string]any{
					"gift_id":            gm["gift_id"],
					"author_side":        side,
					"stage":              stage,
					"title":              gm["title"],
					"draft_seed_note":    gm["draft_seed_note"],
					"finished_note":      gm["finished_note"],
					"gifted_at":          gm["gifted_at"],
					"linked_work_status": linkStat,
					"linked_work_reason": gm["linked_work_reason"],
					"created_at":         gm["created_at"],
					"updated_at":         gm["updated_at"],
				}
				if linkStat == "available" {
					gRow["linked_work_excerpt"] = gm["linked_work_excerpt"]
					if aid, ok := gm["artifact_id"].(string); ok && aid != "" {
						gRow["artifact_id"] = aid
					}
					if vid, ok := gm["version_id"].(string); ok && vid != "" {
						gRow["version_id"] = vid
					}
				} else {
					gRow["linked_work_excerpt"] = nil
				}
				cleanGifts = append(cleanGifts, gRow)
			}
		}
		sCopy["gifts"] = cleanGifts
		sCopy["visible_count"] = len(cleanGifts)
		sCopy["gifted_count"] = giftedCount
		sCopy["preserves_draft_journey"] = true
		out["shared_gifts"] = sCopy
	}

	if mlMap, ok := out["memory_lantern"].(map[string]any); ok {
		mCopy := make(map[string]any, len(mlMap))
		for k, v := range mlMap {
			mCopy[k] = v
		}
		layer, _ := mCopy["layer"].(string)
		if layer != "with_later_context" {
			layer = "then_only"
		}
		mCopy["layer"] = layer
		mCopy["later_context_included"] = (layer == "with_later_context")
		mCopy["past_knows_future"] = false

		cleanEntries := []any{}
		if rows, ok := mCopy["entries"].([]any); ok {
			for _, item := range rows {
				em, ok := item.(map[string]any)
				if !ok {
					continue
				}
				thenNode, _ := em["then_snapshot"].(map[string]any)
				remakesOut := []any{}
				var reflOut any = nil
				if layer == "with_later_context" {
					if rList, ok := em["later_remakes"].([]any); ok {
						for _, rItem := range rList {
							if rmNode, ok := rItem.(map[string]any); ok {
								remakesOut = append(remakesOut, scrubPartnerVersionNode(rmNode))
							}
						}
					}
					if rMap, ok := em["later_reflection"].(map[string]any); ok && rMap != nil {
						if sh, _ := rMap["shared"].(bool); sh {
							reflOut = map[string]any{
								"reflection_id":   rMap["reflection_id"],
								"reflection_note": rMap["reflection_note"],
								"shared":          true,
								"recorded_at":     rMap["recorded_at"],
								"updated_at":      rMap["updated_at"],
							}
						}
					}
				}
				cleanEntries = append(cleanEntries, map[string]any{
					"entry_id":         em["entry_id"],
					"then_snapshot":    scrubPartnerVersionNode(thenNode),
					"later_remakes":    remakesOut,
					"later_reflection": reflOut,
				})
			}
		}
		mCopy["entries"] = cleanEntries
		mCopy["entry_count"] = len(cleanEntries)
		out["memory_lantern"] = mCopy
	}
	return out
}

// scrubPartnerResumeHub 保证一键续接总览在伴侣视角下不泄露未投递项目标题、阅读书名与已归档项目清单。
func scrubPartnerResumeHub(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	out["view"] = "partner_default"
	out["read_only"] = true
	out["private_text_included"] = false
	out["no_absence_guilt"] = true
	out["no_nagging"] = true

	if pcMap, ok := out["project_cue"].(map[string]any); ok {
		hasActive, _ := pcMap["has_active_project"].(bool)
		delShare, _ := pcMap["latest_delivered_share"].(map[string]any)
		pCopy := map[string]any{
			"has_active_project":     hasActive,
			"latest_delivered_share": delShare,
			"share_id":               nil,
			"title":                  nil,
			"artifact_id":            nil,
			"version_id":             nil,
			"delivered_at":           nil,
		}
		if delShare != nil {
			pCopy["share_id"] = delShare["share_id"]
			pCopy["title"] = delShare["title"]
			pCopy["artifact_id"] = delShare["artifact_id"]
			pCopy["version_id"] = delShare["version_id"]
			pCopy["delivered_at"] = delShare["delivered_at"]
		}
		out["project_cue"] = pCopy
	}

	if rcMap, ok := out["reading_cue"].(map[string]any); ok {
		rCopy := make(map[string]any, len(rcMap))
		for k, v := range rcMap {
			if k == "title" {
				continue
			}
			rCopy[k] = v
		}
		out["reading_cue"] = rCopy
	}

	if cpMap, ok := out["closed_projects"].(map[string]any); ok {
		cCopy := map[string]any{
			"archived_count": cpMap["archived_count"],
			"closed_cleanly": true,
			"no_nagging":     true,
		}
		out["closed_projects"] = cCopy
	}

	if rvMap, ok := out["recovery_overview"].(map[string]any); ok {
		vCopy := make(map[string]any, len(rvMap))
		for k, v := range rvMap {
			vCopy[k] = v
		}
		vCopy["read_only"] = true
		out["recovery_overview"] = vCopy
	}
	return out
}

func (d *Desktop) subjectPronoun() string {
	p := strings.TrimSpace(d.cfg.ReadIdentity().Pronoun)
	if p == "" {
		return "TA"
	}
	return p
}

func (d *Desktop) subjectDisplayName() string {
	id := d.cfg.ReadIdentity()
	if nm := strings.TrimSpace(id.Name); nm != "" && nm != defaultName {
		return nm
	}
	if pr := strings.TrimSpace(id.Pronoun); pr != "" {
		return pr
	}
	return "TA"
}

// isSubjectPrivateKeyForPartner 判断键名是否属于主体私密域（伴侣默认视角必须递归剔除）。
// 仅保留伴侣侧合法布尔/状态标识：
//   - private_text_included / private_diary_isolated / private_space
//   - solo_and_memory / solo_partition_redacted / solo_talk
func isSubjectPrivateKeyForPartner(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if lk == "" {
		return false
	}
	if strings.HasPrefix(lk, "private_") {
		switch lk {
		case "private_text_included", "private_diary_isolated", "private_space":
			return false
		default:
			return true
		}
	}
	if strings.HasPrefix(lk, "solo_") {
		switch lk {
		case "solo_and_memory", "solo_partition_redacted", "solo_talk":
			return false
		default:
			return true
		}
	}
	if lk == "internal_note" || lk == "internal_monologue" || strings.HasPrefix(lk, "internal_thought") {
		return true
	}
	if strings.HasPrefix(lk, "raw_") {
		return true
	}
	if lk == "sexual_seed" ||
		strings.HasPrefix(lk, "subject_only") ||
		strings.HasPrefix(lk, "secret_") ||
		strings.HasPrefix(lk, "diary_ref") ||
		lk == "diary_excerpt" ||
		lk == "operation_key" ||
		lk == "capability_token" {
		return true
	}
	return false
}

// scrubPartnerSubjectPrivacyDeep 统一深度递归清洗伴侣端返回结构中的主体私密字段（绝不 panic）。
func scrubPartnerSubjectPrivacyDeep(v any) any {
	return scrubPartnerSubjectPrivacyDeepDepth(v, 0)
}

func scrubPartnerSubjectPrivacyDeepDepth(v any, depth int) any {
	if v == nil || depth > 64 {
		return nil
	}
	switch val := v.(type) {
	case map[string]any:
		if val == nil {
			return nil
		}
		out := make(map[string]any, len(val))
		for k, item := range val {
			if isSubjectPrivateKeyForPartner(k) {
				continue
			}
			out[k] = scrubPartnerSubjectPrivacyDeepDepth(item, depth+1)
		}
		return out
	case map[string]string:
		if val == nil {
			return nil
		}
		out := make(map[string]string, len(val))
		for k, item := range val {
			if isSubjectPrivateKeyForPartner(k) {
				continue
			}
			out[k] = item
		}
		return out
	case []any:
		if val == nil {
			return nil
		}
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = scrubPartnerSubjectPrivacyDeepDepth(item, depth+1)
		}
		return out
	case []map[string]any:
		if val == nil {
			return nil
		}
		out := make([]map[string]any, len(val))
		for i, item := range val {
			if item == nil {
				continue
			}
			if scrubbed, ok := scrubPartnerSubjectPrivacyDeepDepth(item, depth+1).(map[string]any); ok {
				out[i] = scrubbed
			}
		}
		return out
	case []map[string]string:
		if val == nil {
			return nil
		}
		out := make([]map[string]string, len(val))
		for i, item := range val {
			if item == nil {
				continue
			}
			if scrubbed, ok := scrubPartnerSubjectPrivacyDeepDepth(item, depth+1).(map[string]string); ok {
				out[i] = scrubbed
			}
		}
		return out
	default:
		return v
	}
}

func scrubPartnerMapDeep(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	if out, ok := scrubPartnerSubjectPrivacyDeep(m).(map[string]any); ok {
		return out
	}
	return nil
}

func writePartnerV07JSON(wOut http.ResponseWriter, code int, v any) {
	writeJSON(wOut, code, scrubPartnerSubjectPrivacyDeep(v))
}

// scrubPartnerCharacterPack 为 /api/phone/character/pack 做纵深脱敏：
//   - 强制 subject_view="partner_default"；
//   - 剥离任何偏好种子原文（sexual_seed / stances / orientation / solo_inclination / raw_subject_seed）与私人生理过程列表（optional_processes）；
//   - 配饰仅保留公开可观察字段（kind / label / mode / note），剥离任何私密备注与内部键。
func scrubPartnerCharacterPack(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "sexual_seed" || lk == "stances" || lk == "orientation" || lk == "solo_inclination" || lk == "raw_subject_seed" || lk == "optional_processes" || lk == "private_note" || lk == "raw_doc" {
			continue
		}
		out[k] = v
	}
	out["subject_view"] = "partner_default"

	if apMap, ok := out["active_pack"].(map[string]any); ok {
		apCopy := make(map[string]any, len(apMap))
		for k, v := range apMap {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "sexual_seed" || lk == "stances" || lk == "orientation" || lk == "solo_inclination" || lk == "raw_subject_seed" || lk == "optional_processes" || lk == "private_note" {
				continue
			}
			apCopy[k] = v
		}
		if bsMap, ok := apCopy["body_summary"].(map[string]any); ok {
			apCopy["body_summary"] = map[string]any{
				"preset": bsMap["preset"],
			}
		}
		if ssMap, ok := apCopy["seed_summary"].(map[string]any); ok {
			present, _ := ssMap["present"].(bool)
			apCopy["seed_summary"] = map[string]any{
				"present":                  present,
				"effective_seed_status":    "DRAFT",
				"pack_never_confirms_seed": true,
			}
		}
		if rawAcc, ok := apCopy["everyday_accessories"].([]any); ok {
			cleanAcc := make([]any, 0, len(rawAcc))
			for _, item := range rawAcc {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				c := map[string]any{
					"kind":  m["kind"],
					"label": m["label"],
					"mode":  m["mode"],
				}
				if note, ok := m["note"].(string); ok && strings.TrimSpace(note) != "" {
					c["note"] = note
				}
				cleanAcc = append(cleanAcc, c)
			}
			apCopy["everyday_accessories"] = cleanAcc
		}
		out["active_pack"] = apCopy
	}
	return scrubPartnerMapDeep(out)
}

// scrubPartnerSensoryField 为 /api/phone/body/sensory 做纵深脱敏：
//   - 强制 view="partner_default"、subject_view="partner_default"、private_text_included=false；
//   - 剥离任何未公开声音卡计数（private_count / total_count / hidden_count / unshared_count）；
//   - sound_cards（无论顶层数组还是 {items:[...]} 结构）严格只保留 shared=true 的文字声音卡，剥离 operation_key，并声明 has_audio_recording=false。
func scrubPartnerSensoryField(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		if k == "private_count" || k == "total_count" || k == "hidden_count" || k == "unshared_count" {
			continue
		}
		out[k] = v
	}
	out["view"] = "partner_default"
	out["subject_view"] = "partner_default"
	out["private_text_included"] = false
	out["private_text_included"] = false

	filterCardSlice := func(rawCards []any) []any {
		cleanCards := make([]any, 0, len(rawCards))
		for _, item := range rawCards {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if sh, ok := m["shared"].(bool); !ok || !sh {
				continue
			}
			c := make(map[string]any, len(m))
			for k, v := range m {
				if k == "operation_key" {
					continue
				}
				c[k] = v
			}
			c["medium"] = "text_sound_card"
			c["has_audio_recording"] = false
			cleanCards = append(cleanCards, c)
		}
		return cleanCards
	}

	if rawCards, ok := out["sound_cards"].([]any); ok {
		out["sound_cards"] = filterCardSlice(rawCards)
	} else if scBlock, ok := out["sound_cards"].(map[string]any); ok {
		bCopy := make(map[string]any, len(scBlock))
		for k, v := range scBlock {
			if k == "private_count" || k == "total_count" || k == "hidden_count" || k == "unshared_count" {
				continue
			}
			bCopy[k] = v
		}
		rawItems, _ := bCopy["items"].([]any)
		cleanItems := filterCardSlice(rawItems)
		bCopy["items"] = cleanItems
		bCopy["visible_count"] = len(cleanItems)
		bCopy["medium"] = "text_sound_card"
		bCopy["has_audio_recording"] = false
		out["sound_cards"] = bCopy
	}
	if scSum, ok := out["sound_cards_summary"].(map[string]any); ok {
		sCopy := make(map[string]any, len(scSum))
		for k, v := range scSum {
			if k == "private_count" || k == "total_count" || k == "hidden_count" || k == "unshared_count" {
				continue
			}
			sCopy[k] = v
		}
		out["sound_cards_summary"] = sCopy
	}
	return out
}

// scrubPartnerAutonomyRhythm 为 /api/phone/autonomy/rhythm 做纵深脱敏：
//   - 强制 subject_view="partner_default"；
//   - 剥离任何私密备注、主体内部日记原因与操作键（private_note / subject_only_note / raw_internal / operation_key）；
//   - 保留公开的「打死也不帮」拒绝边界状态、挂着的话题余温、走神改画风线索与真实延迟回信信箱。
func scrubPartnerAutonomyRhythm(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		if k == "private_note" || k == "subject_only_note" || k == "subject_only_summary" || k == "raw_internal" || k == "operation_key" {
			continue
		}
		out[k] = v
	}
	out["view"] = "partner_default"
	out["subject_view"] = "partner_default"
	out["private_text_included"] = false

	if rgMap, ok := out["refusal_guard"].(map[string]any); ok {
		rgCopy := make(map[string]any, len(rgMap)+3)
		for k, v := range rgMap {
			if k == "private_note" || k == "subject_only_note" || k == "subject_only_summary" || k == "raw_internal" {
				continue
			}
			rgCopy[k] = v
		}
		rgCopy["capitulation_allowed"] = false
		rgCopy["apology_template_allowed"] = false
		rgCopy["not_safety_policy_layer"] = true
		for _, listKey := range []string{"active_refusals", "active_locks"} {
			if rawLocks, ok := rgCopy[listKey].([]any); ok {
				cleanLocks := make([]any, 0, len(rawLocks))
				for _, item := range rawLocks {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					c := make(map[string]any, len(m))
					for k, v := range m {
						if k == "private_note" || k == "subject_only_note" || k == "raw_internal" || k == "operation_key" {
							continue
						}
						c[k] = v
					}
					c["capitulation_allowed"] = false
					cleanLocks = append(cleanLocks, c)
				}
				rgCopy[listKey] = cleanLocks
			}
		}
		out["refusal_guard"] = rgCopy
	}

	if ttMap, ok := out["topic_threads"].(map[string]any); ok {
		ttCopy := make(map[string]any, len(ttMap))
		for k, v := range ttMap {
			if k == "private_note" || k == "raw_internal" {
				continue
			}
			ttCopy[k] = v
		}
		if rawHeld, ok := ttCopy["held_threads"].([]any); ok {
			cleanHeld := make([]any, 0, len(rawHeld))
			for _, item := range rawHeld {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				c := make(map[string]any, len(m))
				for k, v := range m {
					if k == "private_note" || k == "subject_only_note" || k == "raw_internal" || k == "target_artifact_id" {
						continue
					}
					c[k] = v
				}
				cleanHeld = append(cleanHeld, c)
			}
			ttCopy["held_threads"] = cleanHeld
		}
		out["topic_threads"] = ttCopy
	}

	if spMap, ok := out["spontaneous_pivot"].(map[string]any); ok {
		spCopy := make(map[string]any, len(spMap))
		for k, v := range spMap {
			if k == "private_note" || k == "raw_internal" || k == "target_artifact_id" {
				continue
			}
			spCopy[k] = v
		}
		if cueMap, ok := spCopy["candidate_cue"].(map[string]any); ok {
			cCopy := make(map[string]any, len(cueMap))
			for k, v := range cueMap {
				if k == "private_note" || k == "raw_internal" || k == "target_artifact_id" {
					continue
				}
				cCopy[k] = v
			}
			spCopy["candidate_cue"] = cCopy
		}
		out["spontaneous_pivot"] = spCopy
	}

	if rrMap, ok := out["reply_rhythm"].(map[string]any); ok {
		rrCopy := make(map[string]any, len(rrMap))
		for k, v := range rrMap {
			if k == "private_note" || k == "subject_only_note" || k == "raw_internal" {
				continue
			}
			rrCopy[k] = v
		}
		if rawPending, ok := rrCopy["pending_messages"].([]any); ok {
			cleanPending := make([]any, 0, len(rawPending))
			for _, item := range rawPending {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				c := make(map[string]any, len(m))
				for k, v := range m {
					if k == "private_note" || k == "raw_internal" || k == "operation_key" {
						continue
					}
					c[k] = v
				}
				cleanPending = append(cleanPending, c)
			}
			rrCopy["pending_messages"] = cleanPending
		}
		out["reply_rhythm"] = rrCopy
	}
	return out
}

// scrubPartnerStanceContainment 在桌面伴侣默认视角下深度防御脱敏看法修订链、桌面容器容纳与共在餐桌：
//   - stance_revisions 只保留 shared_with_partner=true 且非 SOURCE_WITHDRAWN 的条目，剥离 private_note；
//   - object_containment 剥离物件上的 private_impression_note，强制 no_fake_rollback=true、no_background_omniscience=true；
//   - shared_desk_table 强制 hijacks_primary_activity=false、portion_integer_conservation=true、no_hidden_affection_score=true。
func scrubPartnerStanceContainment(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if k == "private_note" || k == "raw_internal" {
			continue
		}
		out[k] = v
	}
	out["view"] = "partner_default"
	out["subject_view"] = false
	out["private_text_included"] = false

	scrubStanceList := func(rawList any) []any {
		rows, ok := rawList.([]any)
		if !ok {
			return []any{}
		}
		clean := make([]any, 0, len(rows))
		for _, item := range rows {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			st, _ := m["status"].(string)
			if st == "SOURCE_WITHDRAWN" {
				continue
			}
			if sh, hasSh := m["shared_with_partner"].(bool); hasSh && !sh {
				continue
			}
			c := make(map[string]any, len(m))
			for k, v := range m {
				if k == "private_note" || k == "private_impression_note" || k == "operation_key" {
					continue
				}
				c[k] = v
			}
			clean = append(clean, c)
		}
		return clean
	}

	if srMap, ok := out["stance_revisions"].(map[string]any); ok {
		srCopy := make(map[string]any, len(srMap)+3)
		for k, v := range srMap {
			if k == "private_stances" || k == "private_note" {
				continue
			}
			srCopy[k] = v
		}
		if _, hasCur := srCopy["current_stances"]; hasCur {
			cur := scrubStanceList(srCopy["current_stances"])
			srCopy["current_stances"] = cur
			srCopy["current_count"] = len(cur)
		}
		if _, hasStale := srCopy["stale_stances"]; hasStale {
			srCopy["stale_stances"] = scrubStanceList(srCopy["stale_stances"])
		}
		if _, hasHist := srCopy["lineage_history"]; hasHist {
			srCopy["lineage_history"] = scrubStanceList(srCopy["lineage_history"])
		}
		srCopy["withdrawn_never_resurrects"] = true
		srCopy["typo_fix_preserves_lineage"] = true
		out["stance_revisions"] = srCopy
	}

	scrubContainmentGroup := func(ocMap map[string]any) map[string]any {
		ocCopy := make(map[string]any, len(ocMap)+2)
		for k, v := range ocMap {
			ocCopy[k] = v
		}
		if rawItems, ok := ocCopy["items"].([]any); ok {
			cleanItems := make([]any, 0, len(rawItems))
			for _, item := range rawItems {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				c := make(map[string]any, len(m))
				for k, v := range m {
					if k == "private_impression_note" || k == "private_note" || k == "subject_only_notes" || k == "subject_only_note" || k == "operation_key" || isV04PrivateKeyName(k, nil) {
						continue
					}
					c[k] = v
				}
				cleanItems = append(cleanItems, c)
			}
			ocCopy["items"] = cleanItems
		}
		if rawContainers, ok := ocCopy["containers"].([]any); ok {
			cleanContainers := make([]any, 0, len(rawContainers))
			for _, ct := range rawContainers {
				m, ok := ct.(map[string]any)
				if !ok {
					continue
				}
				c := make(map[string]any, len(m))
				for k, v := range m {
					if k == "private_impression_note" || k == "private_note" || k == "subject_only_notes" || k == "subject_only_note" || k == "operation_key" || isV04PrivateKeyName(k, nil) {
						continue
					}
					c[k] = v
				}
				cleanContainers = append(cleanContainers, c)
			}
			ocCopy["containers"] = cleanContainers
		}
		ocCopy["no_fake_rollback"] = true
		ocCopy["no_background_omniscience"] = true
		return ocCopy
	}
	if ocMap, ok := out["object_containment"].(map[string]any); ok {
		out["object_containment"] = scrubContainmentGroup(ocMap)
	}
	if ctMap, ok := out["containment"].(map[string]any); ok {
		out["containment"] = scrubContainmentGroup(ctMap)
	}

	if dtMap, ok := out["shared_desk_table"].(map[string]any); ok {
		dtCopy := make(map[string]any, len(dtMap)+3)
		for k, v := range dtMap {
			dtCopy[k] = v
		}
		dtCopy["hijacks_primary_activity"] = false
		dtCopy["portion_integer_conservation"] = true
		dtCopy["no_hidden_affection_score"] = true
		out["shared_desk_table"] = dtCopy
	}
	return out
}

// scrubPartnerAdultIntimacy 在伴侣桌面侧严格执行 36B 隐私与安全红线二次脱敏：
//   - 剥离独处（SOLO）账本、evaluated_slots、未确认草案与角色私人立场表、私密记忆正文条目与高潮内部回执；
//   - 明确强制 no_frustration_debt=true、money_or_gift_unlocks_consent=false、orgasm_feigning_forbidden=true、solo_partition_redacted=true。
func scrubPartnerAdultIntimacy(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if k == "private_note" || k == "raw_seed" || k == "orgasm_receipts" {
			continue
		}
		out[k] = v
	}
	out["view"] = "partner_default"

	if bdMap, ok := out["body_and_desire"].(map[string]any); ok {
		bdCopy := make(map[string]any, len(bdMap)+3)
		for k, v := range bdMap {
			bdCopy[k] = v
		}
		bdCopy["frustration_debt"] = 0
		bdCopy["no_frustration_debt"] = true
		bdCopy["money_or_gift_unlocks_consent"] = false
		out["body_and_desire"] = bdCopy
	}

	if pmMap, ok := out["preference_menu"].(map[string]any); ok {
		pmCopy := make(map[string]any, len(pmMap)+1)
		for k, v := range pmMap {
			if k == "subject_stances" || k == "draft_seed" || k == "soft_preferences" {
				continue
			}
			pmCopy[k] = v
		}
		pmCopy["draft_and_subject_stances_redacted"] = true
		out["preference_menu"] = pmCopy
	}

	if stMap, ok := out["setbacks_and_talk"].(map[string]any); ok {
		stCopy := make(map[string]any, len(stMap)+3)
		for k, v := range stMap {
			stCopy[k] = v
		}
		stCopy["orgasm_feigning_forbidden"] = true
		stCopy["partner_performance_scoring_forbidden"] = true
		stCopy["outside_talk_never_opens_scene"] = true
		out["setbacks_and_talk"] = stCopy
	}

	if smMap, ok := out["solo_and_memory"].(map[string]any); ok {
		smCopy := make(map[string]any, len(smMap))
		if soloMap, ok := smMap["solo"].(map[string]any); ok {
			sCopy := make(map[string]any, len(soloMap)+3)
			for k, v := range soloMap {
				if k == "entries" || k == "evaluated_slots" || k == "admin_log" || k == "latest_entry" {
					continue
				}
				sCopy[k] = v
			}
			sCopy["no_accumulation"] = true
			sCopy["reads_partner_online"] = false
			sCopy["solo_partition_redacted"] = true
			smCopy["solo"] = sCopy
		}
		if memMap, ok := smMap["private_memory"].(map[string]any); ok {
			mCopy := make(map[string]any, len(memMap)+2)
			for k, v := range memMap {
				if k == "entries" || k == "s11_candidates" || k == "admin_log" || k == "erased_tombstones" {
					continue
				}
				mCopy[k] = v
			}
			mCopy["isolated_from_ordinary_memory"] = true
			mCopy["private_entries_redacted"] = true
			smCopy["private_memory"] = mCopy
		}
		out["solo_and_memory"] = smCopy
	}
	if prMap, ok := out["presentation_router"].(map[string]any); ok {
		prCopy := make(map[string]any, len(prMap))
		for k, v := range prMap {
			kLow := strings.ToLower(strings.TrimSpace(k))
			if kLow == "api_key" || kLow == "token" || kLow == "secret" || kLow == "password" || kLow == "authorization" {
				continue
			}
			prCopy[k] = v
		}
		out["presentation_router"] = prCopy
	}
	return out
}

// scrubPartnerEmotionalTension 在伴侣默认视角下深度防御脱敏 0.3 情绪脾气与日常张力：
//   - schedule 剥离私有备忘与内部 obligations/pending_offers，强制 exposes_private_memo=false、missed_adds_debt_or_stress=false；
//   - quarrel 强制 repair_requires_behavior_change=true、apology_or_gift_is_repair=false、absence_is_incident=false；
//   - missing_partner 剥离未浮现 kept_notes，强制 tracks_absence_duration=false；
//   - low_mood 剥离 current_spell_window，强制 early_clear_by_partner=false、leaves_historical_trace=false；
//   - asking_partner 剥离 cooldown_favor_kinds_until_sleep，强制 records_favor_debt=false。
func scrubPartnerEmotionalTension(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if k == "private_memo" || k == "raw_internal" {
			continue
		}
		out[k] = v
	}
	out["view"] = "partner"

	if scMap, ok := out["schedule"].(map[string]any); ok {
		scCopy := make(map[string]any, 6)
		for k, v := range scMap {
			if k == "obligations" || k == "weekly_occurrences" || k == "pending_offers" || k == "deadlines" || k == "facts" || k == "income_claims" || k == "private_memo" {
				continue
			}
			scCopy[k] = v
		}
		scCopy["exposes_private_memo"] = false
		scCopy["missed_adds_debt_or_stress"] = false
		out["schedule"] = scCopy
	}

	if qMap, ok := out["quarrel"].(map[string]any); ok {
		qCopy := make(map[string]any, len(qMap)+3)
		for k, v := range qMap {
			qCopy[k] = v
		}
		qCopy["repair_requires_behavior_change"] = true
		qCopy["apology_or_gift_is_repair"] = false
		qCopy["absence_is_incident"] = false
		out["quarrel"] = qCopy
	}

	if mMap, ok := out["missing_partner"].(map[string]any); ok {
		mCopy := make(map[string]any, len(mMap))
		for k, v := range mMap {
			if k == "kept_notes" || k == "kept_count" {
				continue
			}
			mCopy[k] = v
		}
		mCopy["tracks_absence_duration"] = false
		mCopy["accumulates_longing_weight"] = false
		out["missing_partner"] = mCopy
	}

	if lmMap, ok := out["low_mood"].(map[string]any); ok {
		lmCopy := make(map[string]any, len(lmMap))
		for k, v := range lmMap {
			if k == "current_spell_window" {
				continue
			}
			lmCopy[k] = v
		}
		lmCopy["cause"] = nil
		lmCopy["early_clear_by_partner"] = false
		lmCopy["leaves_historical_trace"] = false
		out["low_mood"] = lmCopy
	}

	if akMap, ok := out["asking_partner"].(map[string]any); ok {
		akCopy := make(map[string]any, len(akMap))
		for k, v := range akMap {
			if k == "cooldown_favor_kinds_until_sleep" {
				continue
			}
			akCopy[k] = v
		}
		akCopy["decline_requires_reason"] = false
		akCopy["records_favor_debt"] = false
		akCopy["favor_ledger_count"] = 0
		out["asking_partner"] = akCopy
	}
	return out
}

// scrubV03ValueDeep 递归剥离伴侣视角严禁暴露的私有备注、内部操作幂等键、私人日记引用与未脱敏原始注入载荷。
func scrubV03ValueDeep(v any, extraDropKeys map[string]bool) any {
	switch val := v.(type) {
	case map[string]any:
		if privOnly, _ := val["private_only"].(bool); privOnly {
			return nil
		}
		if vis, _ := val["visibility"].(string); strings.EqualFold(strings.TrimSpace(vis), "subject_only") {
			return nil
		}
		if shared, hasShared := val["shared_with_partner"].(bool); hasShared && !shared {
			return nil
		}
		out := make(map[string]any, len(val))
		for k, sub := range val {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "private_note" || lk == "private_notes" || lk == "private_memo" ||
				lk == "internal_note" || lk == "subject_note" || lk == "subject_only_note" ||
				lk == "secret_note" || lk == "raw_payload" || lk == "raw_injection" ||
				lk == "unredacted_payload" || lk == "raw_prompt" || lk == "raw_html" ||
				lk == "raw_body" || lk == "raw_external_text" || lk == "operation_key" ||
				lk == "diary_ref" || lk == "diary_refs" || lk == "private_diary_ref" ||
				lk == "private_diary_entry" || lk == "private_diary_body" || lk == "diary_excerpt" ||
				lk == "raw_diary" || (extraDropKeys != nil && extraDropKeys[lk]) {
				continue
			}
			cleaned := scrubV03ValueDeep(sub, extraDropKeys)
			if cleaned == nil && sub != nil {
				if _, isMap := sub.(map[string]any); isMap {
					continue
				}
			}
			out[k] = cleaned
		}
		return out
	case []any:
		outSlice := make([]any, 0, len(val))
		for _, item := range val {
			cleaned := scrubV03ValueDeep(item, extraDropKeys)
			if cleaned == nil && item != nil {
				if _, isMap := item.(map[string]any); isMap {
					continue
				}
			}
			outSlice = append(outSlice, cleaned)
		}
		return outSlice
	default:
		return v
	}
}

// scrubPartnerV03Ecology 在伴侣桌面侧纵深脱敏 0.3 经济独立、生病恢复曲线与现实防骚扰桥梁：
//   - 递归剥离任何私有备注（private_note/private_memo）、未寄出的草稿修订（draft_revisions）与原始未脱敏外部注入载荷；
//   - 保留已寄达 slow_letters、gift_balance_jpy、quota_policy，过滤未寄出的草稿慢信；
//   - 强制 view="partner_default"、economy.mood_delta_forbidden=true（资助绝不直接收买心情或好感）。
func scrubPartnerV03Ecology(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := scrubV03ValueDeep(raw, map[string]bool{
		"raw_claim_payload":     true,
		"unverified_raw_source": true,
		"subject_private_plan":  true,
		"draft_revisions":       true,
		"unsent_drafts":         true,
		"letter_drafts":         true,
	}).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	cleaned["view"] = "partner_default"

	filterSlowLetters := func(v any) ([]any, bool) {
		rows, ok := v.([]any)
		if !ok {
			return nil, false
		}
		kept := make([]any, 0, len(rows))
		for _, item := range rows {
			m, isMap := item.(map[string]any)
			if !isMap {
				kept = append(kept, item)
				continue
			}
			delete(m, "draft_revisions")
			delete(m, "private_draft")
			if deliv, hasDeliv := m["delivered"].(bool); hasDeliv && !deliv {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", m["status"])))
			stateStr := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", m["state"])))
			if st == "draft" || st == "unsent" || stateStr == "draft" || stateStr == "unsent" {
				continue
			}
			kept = append(kept, m)
		}
		return kept, true
	}

	if sl, ok := filterSlowLetters(cleaned["slow_letters"]); ok {
		cleaned["slow_letters"] = sl
	}
	delete(cleaned, "draft_revisions")

	if ecoMap, ok := cleaned["economy"].(map[string]any); ok {
		ecoMap["mood_delta_forbidden"] = true
		delete(ecoMap, "draft_revisions")
		if rawGifts, isSlice := ecoMap["item_gift_escrow"].([]any); isSlice {
			cleanGifts := make([]any, 0, len(rawGifts))
			for _, gi := range rawGifts {
				gm, isMap := gi.(map[string]any)
				if !isMap {
					continue
				}
				delete(gm, "private_reason")
				delete(gm, "private_deliberation")
				delete(gm, "internal_score")
				cleanGifts = append(cleanGifts, gm)
			}
			ecoMap["item_gift_escrow"] = cleanGifts
		}
		cleaned["economy"] = ecoMap
	}
	if rbMap, ok := cleaned["reality_bridge"].(map[string]any); ok {
		delete(rbMap, "draft_revisions")
		if sl, ok := filterSlowLetters(rbMap["slow_letters"]); ok {
			rbMap["slow_letters"] = sl
		}
		if ogMap, ok := rbMap["outbound_gate"].(map[string]any); ok {
			ogMap["anti_harassment_enforced"] = true
			delete(ogMap, "draft_revisions")
			rbMap["outbound_gate"] = ogMap
		}
		cleaned["reality_bridge"] = rbMap
	}
	if rgMap, ok := cleaned["reality_gateway"].(map[string]any); ok {
		delete(rgMap, "api_key")
		delete(rgMap, "token")
		delete(rgMap, "secret")
		rgMap["outbound_privacy_invariant"] = "ZERO_PRIVATE_DATA_OUTBOUND"
		cleaned["reality_gateway"] = rgMap
	}
	if tlMap, ok := cleaned["town_livelihood"].(map[string]any); ok {
		delete(tlMap, "operations")
		delete(tlMap, "committed_op_ring")
		delete(tlMap, "next_op_seq")
		tlMap["deadline_pressure"] = false
		tlMap["missed_day_penalty"] = 0
		tlMap["daily_login_bonus_forbidden"] = true
		tlMap["errand_coin_reward_forbidden"] = true
		tlMap["coin_reward_for_courtesies"] = 0
		if rawCourtesies, isSlice := tlMap["town_courtesies"].([]any); isSlice {
			cleanCourtesies := make([]any, 0, len(rawCourtesies))
			for _, ci := range rawCourtesies {
				cm, isMap := ci.(map[string]any)
				if !isMap || cm == nil {
					continue
				}
				cm["coin_reward"] = 0
				cm["amount_cents"] = 0
				cm["rpg_gold_reward_forbidden"] = true
				cleanCourtesies = append(cleanCourtesies, cm)
			}
			tlMap["town_courtesies"] = cleanCourtesies
		}
		cleaned["town_livelihood"] = tlMap
	}
	return cleaned
}

// scrubPartnerV03EmbodiedSocial 在伴侣桌面侧纵深脱敏 0.3 厨房食材守恒、双手接触、邻里 NPC 与风格演化：
//   - 剥离私人日记引用（diary_ref/private_diary_*）与未公开/草稿态风格演化（draft/shared=false）；
//   - 强制 view="partner_default"、kitchen.conservation_enforced=true、embodied_contact.foreground_activity_interrupted=false、town_npcs.private_diary_isolated=true。
func scrubPartnerV03EmbodiedSocial(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := scrubV03ValueDeep(raw, map[string]bool{
		"private_draft":    true,
		"private_drafts":   true,
		"candidate_drafts": true,
		"unshared_draft":   true,
		"draft_note":       true,
	}).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	cleaned["view"] = "partner_default"
	if kMap, ok := cleaned["kitchen"].(map[string]any); ok {
		kMap["conservation_enforced"] = true
		cleaned["kitchen"] = kMap
	}
	if ecMap, ok := cleaned["embodied_contact"].(map[string]any); ok {
		ecMap["foreground_activity_interrupted"] = false
		cleaned["embodied_contact"] = ecMap
	}
	if tnMap, ok := cleaned["town_npcs"].(map[string]any); ok {
		tnMap["private_diary_isolated"] = true
		cleaned["town_npcs"] = tnMap
	}
	if neMap, ok := cleaned["npc_ecology"].(map[string]any); ok {
		if pf, ok := neMap["privacy_firewall"].(map[string]any); ok {
			pf["diary_isolated"] = true
			neMap["privacy_firewall"] = pf
		}
		for _, fk := range []string{"known_facts", "active_facts"} {
			if facts, ok := neMap[fk].([]any); ok {
				for _, f := range facts {
					if fm, isMap := f.(map[string]any); isMap {
						if sh, hasSh := fm["impression_shared"].(bool); !hasSh || !sh {
							delete(fm, "subject_private_impression")
						}
					}
				}
			}
		}
		cleaned["npc_ecology"] = neMap
	}
	if smMap, ok := cleaned["style_migration"].(map[string]any); ok {
		delete(smMap, "drafts")
		filterStyleList := func(list []any) []any {
			kept := make([]any, 0, len(list))
			for _, item := range list {
				tm, isMap := item.(map[string]any)
				if !isMap {
					kept = append(kept, item)
					continue
				}
				if isDraft, _ := tm["draft"].(bool); isDraft {
					continue
				}
				if isDraft2, _ := tm["is_draft"].(bool); isDraft2 {
					continue
				}
				if st, _ := tm["status"].(string); strings.EqualFold(strings.TrimSpace(st), "draft") || strings.EqualFold(strings.TrimSpace(st), "private_draft") {
					continue
				}
				if sh, hasSh := tm["shared"].(bool); hasSh && !sh {
					continue
				}
				delete(tm, "private_note")
				kept = append(kept, tm)
			}
			return kept
		}
		if traces, ok := smMap["traces"].([]any); ok {
			smMap["traces"] = filterStyleList(traces)
		}
		if items, ok := smMap["items"].([]any); ok {
			smMap["items"] = filterStyleList(items)
			smMap["visible_count"] = len(smMap["items"].([]any))
		}
		cleaned["style_migration"] = smMap
	}
	return cleaned
}

// scrubPartnerV03Clock 在伴侣桌面侧纵深脱敏 0.3 三时钟、慢变量与无意义发呆：
//   - 剥离 evaporable_pool.items（主体私密一闪而过的念头绝不对伴侣展示）；
//   - 剥离 active_meaningless_idle / active 中的 private_note。
func scrubPartnerV03Clock(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := scrubV03ValueDeep(raw, map[string]bool{
		"evaporable_pool_raw": true,
	}).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	cleaned["view"] = "partner_default"
	if ap, ok := cleaned["accountability_partitions"].(map[string]any); ok {
		if ep, ok := ap["evaporable_pool"].(map[string]any); ok {
			ep["items"] = []any{}
			ap["evaporable_pool"] = ep
		}
		cleaned["accountability_partitions"] = ap
	}
	return cleaned
}

func v04TruncateRunes(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if max <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) > max {
		return string(rs[:max])
	}
	return s
}

func v04OperationKey(rawReq map[string]any, prefix string) string {
	if rawReq != nil {
		if k, ok := rawReq["operation_key"].(string); ok {
			if tk := v04TruncateRunes(k, 96); tk != "" {
				return tk
			}
		}
	}
	return fmt.Sprintf("desk-%s-%d", prefix, time.Now().UnixNano())
}

func isV04PrivateKeyName(k string, extraDrop map[string]bool) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if strings.HasPrefix(lk, "private_") || strings.HasPrefix(lk, "internal_") || strings.Contains(lk, "affinity") || strings.HasSuffix(lk, "_moisture_pct") {
		return true
	}
	switch lk {
	case "diary_ref", "diary_refs", "diary_excerpt", "raw_diary",
		"internal_note", "subject_note", "subject_only_note", "secret_note",
		"raw_payload", "raw_injection", "unredacted_payload", "raw_prompt",
		"raw_html", "raw_body", "raw_internal", "operation_key":
		return true
	}
	if strings.Contains(lk, "diary_ref") {
		return true
	}
	return extraDrop != nil && extraDrop[lk]
}

func isV04EntryUnshared(m map[string]any) bool {
	if m == nil {
		return false
	}
	if privOnly, _ := m["private_only"].(bool); privOnly {
		return true
	}
	if isPriv, _ := m["is_private"].(bool); isPriv {
		return true
	}
	if vis, _ := m["visibility"].(string); strings.EqualFold(strings.TrimSpace(vis), "subject_only") || strings.EqualFold(strings.TrimSpace(vis), "private") {
		return true
	}
	if sh, hasSh := m["shared_with_partner"].(bool); hasSh && !sh {
		return true
	}
	if sh2, hasSh2 := m["shared"].(bool); hasSh2 && !sh2 {
		if disp, hasDisp := m["displayed"].(bool); !hasDisp || !disp {
			return true
		}
	}
	if pub, hasPub := m["public"].(bool); hasPub && !pub {
		return true
	}
	return false
}

// v04SeasonSafeString 只保留干净的公开中文短说明：空白、私密 id 引用一律丢弃。
func v04SeasonSafeString(v any, max int) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if s == "" || v08MatterIDLooksPrivate(s) {
		return "", false
	}
	return truncateRunes(s, max), true
}

// v04NormalizeSeasonEcology 确认季节生态块安全透传：
//   - season 只允许四季白名单；
//   - season_summary_cn / sunlight_window 等说明只保留干净短字符串；
//   - 私人键由 walkNeighborhood 先行剥离，这里不再复活任何 private_*。
func v04NormalizeSeasonEcology(m map[string]any) {
	if m == nil {
		return
	}
	if raw, exists := m["season"]; exists {
		if s, ok := raw.(string); ok {
			s = strings.ToLower(strings.TrimSpace(s))
			switch s {
			case "spring", "summer", "autumn", "winter":
				m["season"] = s
			default:
				delete(m, "season")
			}
		} else {
			delete(m, "season")
		}
	}
	for _, key := range []string{
		"season_summary_cn", "season_phase", "season_phase_cn",
		"sunlight_window", "temperature_band_cn", "public_trace_note_cn",
		"ecology_note_cn", "daylight_note_cn",
	} {
		if raw, exists := m[key]; exists {
			if s, ok := v04SeasonSafeString(raw, 160); ok {
				m[key] = s
			} else {
				delete(m, key)
			}
		}
	}
}

// v04NormalizeSeasonalFestival 确认时令集市块安全透传：
//   - phase 只允许 upcoming / active / residual_traces / ended / none；
//   - 标题、地点、余痕说明只保留干净短字符串；residue_objects 只保留短字符串数组；
//   - 不复活任何私密键。
func v04NormalizeSeasonalFestival(m map[string]any) {
	if m == nil {
		return
	}
	if raw, exists := m["phase"]; exists {
		if s, ok := raw.(string); ok {
			s = strings.ToLower(strings.TrimSpace(s))
			switch s {
			case "upcoming", "active", "residual_traces", "ended", "none":
				m["phase"] = s
			default:
				delete(m, "phase")
			}
		} else {
			delete(m, "phase")
		}
	}
	for _, key := range []string{
		"title_cn", "summary_cn", "location_cn", "place_cn", "market_name_cn",
		"residue_note_cn", "leftover_note_cn", "cleanup_note_cn",
	} {
		if raw, exists := m[key]; exists {
			if s, ok := v04SeasonSafeString(raw, 160); ok {
				m[key] = s
			} else {
				delete(m, key)
			}
		}
	}
	if raw, exists := m["residue_objects"]; exists {
		rows, ok := raw.([]any)
		if !ok {
			delete(m, "residue_objects")
			return
		}
		clean := make([]any, 0, len(rows))
		for _, item := range rows {
			if s, ok := v04SeasonSafeString(item, 40); ok {
				clean = append(clean, s)
			}
		}
		m["residue_objects"] = clean
	}
}

// v04NormalizePottedPlantSeason 确认盆栽季节状态安全透传：
//   - leaf_count / wilt_recovered_count 只接受非负整数；
//   - seasonal_state 只保留干净的机器状态短串；
//   - 新叶、浇水恢复、街坊代浇说明只保留干净短字符串。
func v04NormalizePottedPlantSeason(m map[string]any) {
	if m == nil {
		return
	}
	if raw, exists := m["seasonal_state"]; exists {
		if s, ok := v04SeasonSafeString(raw, 64); ok {
			m["seasonal_state"] = strings.ToLower(s)
		} else {
			delete(m, "seasonal_state")
		}
	}
	for _, key := range []string{"new_leaf_note_cn", "recovery_note_cn", "public_care_note_cn"} {
		if raw, exists := m[key]; exists {
			if s, ok := v04SeasonSafeString(raw, 160); ok {
				m[key] = s
			} else {
				delete(m, key)
			}
		}
	}
	for _, key := range []string{"leaf_count", "wilt_recovered_count"} {
		if raw, exists := m[key]; exists {
			if n, ok := asInt64Value(raw); ok && n >= 0 {
				m[key] = n
			} else {
				delete(m, key)
			}
		}
	}
}

// v04KeepSeasonObservables 在深脱敏结果上确认季节生态、时令集市与盆栽季节状态安全透传。
// 只做白名单与类型收敛，绝不把已剥离的私人键重新带回。
func v04KeepSeasonObservables(cleaned map[string]any) {
	if cleaned == nil {
		return
	}
	if env, ok := cleaned["environment"].(map[string]any); ok {
		if se, ok := env["season_ecology"].(map[string]any); ok {
			v04NormalizeSeasonEcology(se)
		}
	}
	if pl, ok := cleaned["public_life"].(map[string]any); ok {
		if fest, ok := pl["seasonal_festival"].(map[string]any); ok {
			v04NormalizeSeasonalFestival(fest)
		}
	}
	if potted, ok := cleaned["potted_plant"].(map[string]any); ok {
		v04NormalizePottedPlantSeason(potted)
	}
	if rows, ok := cleaned["potted_plants"].([]any); ok {
		for _, row := range rows {
			if pm, ok := row.(map[string]any); ok {
				v04NormalizePottedPlantSeason(pm)
			}
		}
	}
	// 盆栽可能挂在小院/植物的通用列表里，同样收敛季节字段。
	if cy, ok := cleaned["courtyard"].(map[string]any); ok {
		if rows, ok := cy["plants"].([]any); ok {
			for _, row := range rows {
				if pm, ok := row.(map[string]any); ok {
					v04NormalizePottedPlantSeason(pm)
				}
			}
		}
	}
	if rows, ok := cleaned["plants"].([]any); ok {
		for _, row := range rows {
			if pm, ok := row.(map[string]any); ok {
				v04NormalizePottedPlantSeason(pm)
			}
		}
	}
}

// scrubPartnerV04Neighborhood 纵深脱敏 0.4 街区院子、手作借还与出行状态：
//   - 剥离 shared_or_displayed == false 卡片的 inscribed_text 正文；
//   - 剥离未共享 place_booklet / place_booklets 私密笔记；
//   - 递归剥离任何 diary_ref / private_* / moisture_pct 内部浮点与操作键。
func scrubPartnerV04Neighborhood(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"moisture_pct":          true,
		"internal_moisture_pct": true,
		"unshared_notes":        true,
		"unshared_note":         true,
		"active_concerns":       true,
		"concern_id":            true,
		"concern_ids":           true,
		"concern_text":          true,
		"matched_concern_text":  true,
		"matched_concern":       true,
		"matched_concerns":      true,
		"private_reason":        true,
		"private_reasons":       true,
		"private_concern":       true,
		"private_concerns":      true,
	}

	var walkBookletVal func(v any) any
	walkBookletVal = func(v any) any {
		switch bv := v.(type) {
		case []any:
			outSlice := make([]any, 0, len(bv))
			for _, elem := range bv {
				em, isMap := elem.(map[string]any)
				if isMap {
					if sod, hasSod := em["shared_or_displayed"].(bool); hasSod && !sod {
						continue
					}
					if ns, hasNs := em["note_shared"].(bool); hasNs && !ns {
						continue
					}
					if isV04EntryUnshared(em) {
						continue
					}
				}
				cleaned := walkBookletVal(elem)
				if cleaned == nil && elem != nil {
					if _, wasMap := elem.(map[string]any); wasMap {
						continue
					}
				}
				outSlice = append(outSlice, cleaned)
			}
			return outSlice
		case map[string]any:
			if sod, hasSod := bv["shared_or_displayed"].(bool); hasSod && !sod {
				return nil
			}
			if isV04EntryUnshared(bv) {
				return nil
			}
			cp := make(map[string]any, len(bv))
			for k, sv := range bv {
				if isV04PrivateKeyName(k, extraDrop) {
					continue
				}
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "private_count" || lk == "unshared_count" {
					continue
				}
				if ns, hasNs := bv["note_shared"].(bool); hasNs && !ns {
					if lk == "note" || lk == "text" || lk == "body" || lk == "content" || lk == "booklet_note" {
						continue
					}
				}
				subCleaned := walkBookletVal(sv)
				if subCleaned == nil && sv != nil {
					if _, wasMap := sv.(map[string]any); wasMap {
						continue
					}
				}
				cp[k] = subCleaned
			}
			for _, sk := range []string{"entries", "notes", "pages", "items", "booklets"} {
				if sl, ok := cp[sk].([]any); ok {
					if _, hasCnt := cp["count"]; hasCnt {
						cp["count"] = len(sl)
					}
					if _, hasVis := cp["visible_count"]; hasVis {
						cp["visible_count"] = len(sl)
					}
				}
			}
			return cp
		default:
			return v
		}
	}

	var walkNeighborhood func(v any) any
	walkNeighborhood = func(v any) any {
		switch val := v.(type) {
		case map[string]any:
			if privOnly, _ := val["private_only"].(bool); privOnly {
				return nil
			}
			if vis, _ := val["visibility"].(string); strings.EqualFold(strings.TrimSpace(vis), "subject_only") {
				return nil
			}
			hideInscribed := false
			if sod, hasSod := val["shared_or_displayed"].(bool); hasSod && !sod {
				hideInscribed = true
			} else if !hasSod {
				if sh, hasSh := val["shared"].(bool); hasSh && !sh {
					if disp, hasDisp := val["displayed"].(bool); !hasDisp || !disp {
						hideInscribed = true
					}
				}
			}

			out := make(map[string]any, len(val))
			for k, sub := range val {
				if isV04PrivateKeyName(k, extraDrop) {
					continue
				}
				lk := strings.ToLower(strings.TrimSpace(k))
				// Ch.26 旧书店店主生活：任何 unshared_* 键一律视为未共享私料，不进伴侣视图。
				if strings.HasPrefix(lk, "unshared_") {
					continue
				}
				if hideInscribed && (lk == "inscribed_text" || lk == "card_text" || lk == "inscription_body") {
					continue
				}
				if lk == "concern_tinted_shelf" {
					if cts := v04ScrubConcernTintedShelf(sub); cts != nil {
						out[k] = cts
					}
					continue
				}
				if lk == "place_booklet" || lk == "place_booklets" {
					bk := walkBookletVal(sub)
					if bk == nil {
						if _, wasSlice := sub.([]any); wasSlice {
							out[k] = []any{}
						} else {
							out[k] = map[string]any{"entries": []any{}, "withheld_private": true}
						}
					} else {
						out[k] = bk
					}
					continue
				}
				cleaned := walkNeighborhood(sub)
				if cleaned == nil && sub != nil {
					if _, wasMap := sub.(map[string]any); wasMap {
						continue
					}
				}
				out[k] = cleaned
			}
			if hideInscribed {
				if _, had := val["inscribed_text"]; had {
					out["inscribed_text_withheld"] = true
				}
			}
			// Ch.26 旧书店店主柜台生活：只投影明确公开的字段，私密知识一律不出现。
			if sl, hasSL := out["shopkeeper_life"]; hasSL {
				out["shopkeeper_life"] = v04ProjectShopkeeperLife(sl)
			}
			return out
		case []any:
			outSlice := make([]any, 0, len(val))
			for _, elem := range val {
				cleaned := walkNeighborhood(elem)
				if cleaned == nil && elem != nil {
					if _, wasMap := elem.(map[string]any); wasMap {
						continue
					}
				}
				outSlice = append(outSlice, cleaned)
			}
			return outSlice
		default:
			return v
		}
	}

	cleaned, _ := walkNeighborhood(raw).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	// 出行状态只保留伴侣可旁观的只读字段：途中位置与是否有屋檐遮雨。
	if journey, ok := cleaned["journey"].(map[string]any); ok {
		v04ScrubJourneyTransit(journey)
	}
	// 季节生态、时令集市与盆栽季节状态：确认公开字段安全透传。
	v04KeepSeasonObservables(cleaned)
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	return cleaned
}

// v04ScrubJourneyTransit 清洗 journey 上的只读途中字段：
//   - transit_location_cn 只留干净短字符串（不含私密引用）；
//   - active_route_sheltered 只留布尔值；
//   - 类型不符、空白或引用私密 id 的值一律删除；此处不开放任何写操作。
func v04ScrubJourneyTransit(journey map[string]any) {
	if journey == nil {
		return
	}
	if s, ok := journey["transit_location_cn"].(string); ok {
		s = strings.TrimSpace(s)
		if s != "" && !v08MatterIDLooksPrivate(s) {
			journey["transit_location_cn"] = truncateRunes(s, 80)
		} else {
			delete(journey, "transit_location_cn")
		}
	} else {
		delete(journey, "transit_location_cn")
	}
	if b, ok := journey["active_route_sheltered"].(bool); ok {
		journey["active_route_sheltered"] = b
	} else {
		delete(journey, "active_route_sheltered")
	}
}

// v04ProjectShopkeeperLife 只投影旧书店店主的公开柜台生活：
//   - 保留店主称呼、眼下手头事、店内小变化、卡片摆放建议、听说与记得的小互动、权限边界；
//   - private_room_knowledge、私密卡片草稿、private_* 与 unshared_* 一律不进入投影。
//
// 入参是 walkNeighborhood 已经剥过私密键的结果，这里再做一层字段白名单。
func v04ProjectShopkeeperLife(raw any) any {
	m, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	out := make(map[string]any, 10)
	for _, key := range []string{
		"shopkeeper_name", "current_task", "current_task_cn",
		"current_task_started_at", "ambient_changes", "privilege_boundary",
		"warehouse_access", "inventory_rewrite_authority",
	} {
		if v, exists := m[key]; exists && v != nil {
			out[key] = v
		}
	}
	projectRows := func(key string, fields []string) {
		rows, ok := m[key].([]any)
		if !ok {
			return
		}
		clean := make([]any, 0, len(rows))
		for _, item := range rows {
			rm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			row := make(map[string]any, len(fields))
			for _, f := range fields {
				if v, exists := rm[f]; exists && v != nil {
					row[f] = v
				}
			}
			clean = append(clean, row)
		}
		out[key] = clean
	}
	projectRows("card_spot_suggestions", []string{
		"suggestion_id", "card_id", "spot_note", "suggested_at",
		"status", "outcome_reason_cn", "resolved_at",
	})
	projectRows("heard_rumors", []string{
		"rumor_id", "source_name", "route_id", "claim_cn", "heard_at",
		"verified_firsthand", "refutation_note_cn", "verification_note_cn",
	})
	projectRows("remembered_interactions", []string{"kind", "ref_id", "note_cn", "at"})
	return out
}

// v04ScrubConcernTintedShelf 递归剥离书店展架中的内部心事与匹配原因字段，仅保留公开书名与陈列短注。
func v04ScrubConcernTintedShelf(raw any) any {
	shelfDrop := map[string]bool{
		"active_concerns":      true,
		"concern_id":           true,
		"concern_ids":          true,
		"concern_text":         true,
		"matched_concern_text": true,
		"matched_concern":      true,
		"matched_concerns":     true,
		"private_reason":       true,
		"private_reasons":      true,
		"private_concern":      true,
		"private_concerns":     true,
		"internal_reason":      true,
		"tint_reason_private":  true,
	}
	var walk func(v any, depth int) any
	walk = func(v any, depth int) any {
		if v == nil || depth > 32 {
			return v
		}
		switch val := v.(type) {
		case map[string]any:
			if privOnly, _ := val["private_only"].(bool); privOnly {
				return nil
			}
			if vis, _ := val["visibility"].(string); strings.EqualFold(strings.TrimSpace(vis), "subject_only") {
				return nil
			}
			cp := make(map[string]any, len(val))
			for k, sv := range val {
				lk := strings.ToLower(strings.TrimSpace(k))
				if shelfDrop[lk] || isV04PrivateKeyName(k, shelfDrop) || strings.HasPrefix(lk, "unshared_") {
					continue
				}
				sub := walk(sv, depth+1)
				if sub == nil && sv != nil {
					if _, wasMap := sv.(map[string]any); wasMap {
						continue
					}
				}
				cp[k] = sub
			}
			return cp
		case []any:
			out := make([]any, 0, len(val))
			for _, elem := range val {
				sub := walk(elem, depth+1)
				if sub == nil && elem != nil {
					if _, wasMap := elem.(map[string]any); wasMap {
						continue
					}
				}
				out = append(out, sub)
			}
			return out
		default:
			return v
		}
	}
	return walk(raw, 0)
}

// v04AsRows 兼容“裸数组 / 字典包装”的列表形态，供 Ch.45 三个列表字段统一取值。
func v04AsRows(v any, subKeys []string) []any {
	if rows, ok := v.([]any); ok {
		return rows
	}
	if m, ok := v.(map[string]any); ok {
		for _, k := range subKeys {
			if rows, ok := m[k].([]any); ok {
				return rows
			}
		}
	}
	return nil
}

// scrubPartnerV04ElasticPlay 双重硬脱敏 0.4 弹性日常、共享本、小试验与准备中的小惊喜：
//   - 彻底清空 two_phrasings.drafts（设为空切片并置 withheld_private: true）；
//   - 过滤 prepared_surprises：彻底移除 status == "prepared_waiting"（零数量/标题泄露），
//     status == "offered" 强制删掉 content 与剧透标题（只留邀请提示与 surprise_id），仅 "revealed" 保留完整 title 与 content；
//   - 过滤 day_direction.optional_directions 中 shared_with_partner == false 的私密念头；
//   - distinct_annotations 中 shared_with_partner != true 的条目整条剔除（不留私有计数），
//     distinct_annotation_pairs 逐条白名单重铺并强制 comprehension_score_exists == false，
//     private_two_phrasings 恒为空切片、withheld_private: true，假想回应 imagined_reply_cn 整键剔除。
func scrubPartnerV04ElasticPlay(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"prepared_waiting_count": true,
		"waiting_surprise_count": true,
		"hidden_surprise_count":  true,
		// 假想对话与私下草拟的两种说法绝不流入伴侣端（无论出现在哪一层）。
		"imagined_reply_cn":     true,
		"private_two_phrasings": true,
	}

	var walkClean func(v any) any
	walkClean = func(v any) any {
		switch val := v.(type) {
		case map[string]any:
			if privOnly, _ := val["private_only"].(bool); privOnly {
				return nil
			}
			if vis, _ := val["visibility"].(string); strings.EqualFold(strings.TrimSpace(vis), "subject_only") {
				return nil
			}
			out := make(map[string]any, len(val))
			for k, sub := range val {
				if isV04PrivateKeyName(k, extraDrop) {
					continue
				}
				cleaned := walkClean(sub)
				if cleaned == nil && sub != nil {
					if _, wasMap := sub.(map[string]any); wasMap {
						continue
					}
				}
				out[k] = cleaned
			}
			return out
		case []any:
			outSlice := make([]any, 0, len(val))
			for _, elem := range val {
				cleaned := walkClean(elem)
				if cleaned == nil && elem != nil {
					if _, wasMap := elem.(map[string]any); wasMap {
						continue
					}
				}
				outSlice = append(outSlice, cleaned)
			}
			return outSlice
		default:
			return v
		}
	}

	out, _ := walkClean(raw).(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false

	// 1) 彻底清空 two_phrasings.drafts 并置 withheld_private: true
	if tpRaw, hasTP := out["two_phrasings"]; hasTP {
		tpOut := map[string]any{
			"drafts":           []any{},
			"withheld_private": true,
		}
		if tpMap, ok := tpRaw.(map[string]any); ok {
			for k, v := range tpMap {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "drafts" || lk == "private_drafts" || lk == "candidate_a" || lk == "candidate_b" ||
					lk == "draft_a" || lk == "draft_b" || lk == "draft_count" || lk == "total_drafts" ||
					lk == "count" || lk == "unselected_draft" || lk == "raw_drafts" {
					continue
				}
				tpOut[k] = v
			}
			tpOut["drafts"] = []any{}
			tpOut["withheld_private"] = true
		}
		out["two_phrasings"] = tpOut
	} else {
		out["two_phrasings"] = map[string]any{
			"drafts":           []any{},
			"withheld_private": true,
		}
	}

	// 2) 严格过滤 prepared_surprises
	scrubSurpriseList := func(rows []any) []any {
		clean := make([]any, 0, len(rows))
		for _, item := range rows {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", m["status"])))
			if st == "" || st == "prepared_waiting" || st == "waiting" || st == "draft" || st == "private_waiting" {
				continue
			}
			if st == "revealed" {
				cp := make(map[string]any, len(m))
				for k, v := range m {
					if isV04PrivateKeyName(k, extraDrop) {
						continue
					}
					cp[k] = v
				}
				clean = append(clean, cp)
				continue
			}
			// status == "offered" (或 "later" / "deferred")：强制删掉 content 与剧透正文/标题，只留邀请提示与 surprise_id
			cp := map[string]any{
				"status":           m["status"],
				"content_withheld": true,
			}
			for _, allowKey := range []string{
				"surprise_id", "id", "kind", "offered_at", "updated_at",
				"invite_hint", "invite_prompt", "invite_text", "invite_note",
				"offer_hint", "offer_prompt", "offer_text", "offer_message",
				"hint", "prompt", "teaser",
			} {
				if val, exists := m[allowKey]; exists && val != nil {
					cp[allowKey] = val
				}
			}
			clean = append(clean, cp)
		}
		return clean
	}

	if psRaw, hasPS := out["prepared_surprises"]; hasPS {
		switch ps := psRaw.(type) {
		case []any:
			out["prepared_surprises"] = scrubSurpriseList(ps)
		case map[string]any:
			psCopy := make(map[string]any, len(ps))
			for k, v := range ps {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "waiting_count" || lk == "prepared_waiting_count" || lk == "hidden_count" || lk == "total_count" || lk == "count" {
					continue
				}
				psCopy[k] = v
			}
			var matchedSliceLen = -1
			for _, sk := range []string{"items", "surprises", "entries", "list"} {
				if sl, ok := psCopy[sk].([]any); ok {
					filtered := scrubSurpriseList(sl)
					psCopy[sk] = filtered
					matchedSliceLen = len(filtered)
				}
			}
			if matchedSliceLen >= 0 {
				psCopy["visible_count"] = matchedSliceLen
			}
			out["prepared_surprises"] = psCopy
		}
	}

	// 3) 过滤 day_direction.optional_directions 中 shared_with_partner == false 的私密念头，
	//    并纵深过滤 day_direction.preserved_work_notes（仅保留 shared == true 或 author == "partner" 的字典项，剥离裸字符串与私密心事键）
	delete(out, "private_concern")
	delete(out, "private_concerns")
	delete(out, "active_concerns")
	filterPWN := func(rawPWN any) []any {
		var noteRows []any
		if sl, isSlice := rawPWN.([]any); isSlice {
			noteRows = sl
		} else {
			noteRows = v04AsRows(rawPWN, []string{"items", "notes", "entries", "list"})
		}
		cleanNotes := make([]any, 0, len(noteRows))
		for _, item := range noteRows {
			nm, isMap := item.(map[string]any)
			if !isMap {
				continue
			}
			if priv, _ := nm["private_only"].(bool); priv {
				continue
			}
			if swp, hasSWP := nm["shared_with_partner"].(bool); hasSWP && !swp {
				continue
			}
			sh, _ := nm["shared"].(bool)
			authorStr, _ := nm["author"].(string)
			if strings.TrimSpace(authorStr) == "" {
				authorStr, _ = nm["author_side"].(string)
			}
			isPartner := strings.EqualFold(strings.TrimSpace(authorStr), "partner")
			if !sh && !isPartner {
				continue
			}
			nmClean := make(map[string]any, len(nm))
			for nk, nv := range nm {
				nlk := strings.ToLower(strings.TrimSpace(nk))
				if nlk == "private_concern" || nlk == "private_concerns" || nlk == "active_concerns" ||
					nlk == "concern_id" || nlk == "concern_text" || nlk == "matched_concern_text" ||
					nlk == "private_reason" || isV04PrivateKeyName(nk, nil) {
					continue
				}
				nmClean[nk] = nv
			}
			cleanNotes = append(cleanNotes, nmClean)
		}
		return cleanNotes
	}
	if rawTopPWN, hasTopPWN := out["preserved_work_notes"]; hasTopPWN {
		out["preserved_work_notes"] = filterPWN(rawTopPWN)
	}
	if ddMap, ok := out["day_direction"].(map[string]any); ok {
		ddCopy := make(map[string]any, len(ddMap))
		for k, v := range ddMap {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "private_count" || lk == "unshared_count" || lk == "private_directions" ||
				lk == "private_concern" || lk == "private_concerns" || lk == "active_concerns" ||
				lk == "concern_id" || lk == "concern_text" || lk == "matched_concern_text" {
				continue
			}
			ddCopy[k] = v
		}
		if dirs, ok := ddCopy["optional_directions"].([]any); ok {
			cleanDirs := make([]any, 0, len(dirs))
			for _, item := range dirs {
				dm, isMap := item.(map[string]any)
				if !isMap {
					continue
				}
				if sh, hasSh := dm["shared_with_partner"].(bool); hasSh && !sh {
					continue
				}
				if sh2, hasSh2 := dm["shared"].(bool); hasSh2 && !sh2 {
					continue
				}
				if priv, _ := dm["private_only"].(bool); priv {
					continue
				}
				cleanDirs = append(cleanDirs, dm)
			}
			ddCopy["optional_directions"] = cleanDirs
			if _, hasCnt := ddCopy["count"]; hasCnt {
				ddCopy["count"] = len(cleanDirs)
			}
		}
		if rawPWN, hasPWN := ddCopy["preserved_work_notes"]; hasPWN {
			ddCopy["preserved_work_notes"] = filterPWN(rawPWN)
		}
		out["day_direction"] = ddCopy
	}

	// 4) Ch.45 个人小项目：只暴露至少含 1 页 shared == true 的项目；
	//    项目内只保留 shared == true 的页，且显式重铺白名单字段（private_raw_note_cn 等私密原稿一律不出现）。
	//    从未共享过任何一页的项目整体不可见，伴侣端无从得知未共享项目的数量。
	scrubStr := func(v any, max int) string {
		s, _ := v.(string)
		if strings.TrimSpace(s) == "" {
			return ""
		}
		return v04TruncateRunes(s, max)
	}
	scrubBool := func(v any) bool {
		b, _ := v.(bool)
		return b
	}
	if _, hasPP := out["personal_projects"]; hasPP {
		ppRows := v04AsRows(out["personal_projects"], []string{"items", "projects", "entries", "list"})
		cleanProjects := make([]any, 0, len(ppRows))
		for _, item := range ppRows {
			pm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rawEntries, _ := pm["entries"].([]any)
			cleanEntries := make([]any, 0, len(rawEntries))
			for _, e := range rawEntries {
				em, ok := e.(map[string]any)
				if !ok {
					continue
				}
				if sh, hasSh := em["shared"].(bool); !hasSh || !sh {
					continue
				}
				entry := map[string]any{
					"place_id":     scrubStr(em["place_id"], 64),
					"entry_status": scrubStr(em["entry_status"], 48),
					"note_cn":      scrubStr(em["note_cn"], 400),
					"shared":       true,
				}
				if rec := scrubStr(em["recorded_at"], 64); rec != "" {
					entry["recorded_at"] = rec
				}
				cleanEntries = append(cleanEntries, entry)
			}
			if len(cleanEntries) == 0 {
				continue
			}
			proj := map[string]any{
				"project_id":               scrubStr(pm["project_id"], 64),
				"purpose_cn":               scrubStr(pm["purpose_cn"], 120),
				"medium_kind":              scrubStr(pm["medium_kind"], 40),
				"artistic_expression_only": scrubBool(pm["artistic_expression_only"]),
				"world_fact_authority":     scrubBool(pm["world_fact_authority"]),
				"status":                   scrubStr(pm["status"], 40),
				"entries":                  cleanEntries,
			}
			if workRef := scrubStr(pm["linked_work_ref"], 96); workRef != "" {
				proj["linked_work_ref"] = workRef
			}
			if next := scrubStr(pm["next_step_cn"], 120); next != "" {
				proj["next_step_cn"] = next
			}
			cleanProjects = append(cleanProjects, proj)
		}
		out["personal_projects"] = cleanProjects
	}

	// 5) Ch.45 有依据的顺手折中：白名单重铺契约字段并限长，渲染侧统一转义。
	if _, hasGA := out["grounded_alternatives"]; hasGA {
		gaRows := v04AsRows(out["grounded_alternatives"], []string{"items", "alternatives", "entries", "list"})
		cleanAlts := make([]any, 0, len(gaRows))
		for _, item := range gaRows {
			am, ok := item.(map[string]any)
			if !ok {
				continue
			}
			alt := map[string]any{
				"alternative_id":       scrubStr(am["alternative_id"], 64),
				"target_suggestion_cn": scrubStr(am["target_suggestion_cn"], 140),
				"alternative_cn":       scrubStr(am["alternative_cn"], 140),
				"grounded_basis_cn":    scrubStr(am["grounded_basis_cn"], 140),
			}
			if ar := scrubStr(am["action_ref"], 96); ar != "" {
				alt["action_ref"] = ar
			}
			if ca := scrubStr(am["created_at"], 64); ca != "" {
				alt["created_at"] = ca
			}
			cleanAlts = append(cleanAlts, alt)
		}
		out["grounded_alternatives"] = cleanAlts
	}

	// 6) Ch.45 房间管理方改动记录：与自主同意严格分离，同走白名单重铺。
	if _, hasAW := out["admin_world_edits"]; hasAW {
		awRows := v04AsRows(out["admin_world_edits"], []string{"items", "edits", "entries", "list"})
		cleanEdits := make([]any, 0, len(awRows))
		for _, item := range awRows {
			wm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			edit := map[string]any{
				"edit_id":                          scrubStr(wm["edit_id"], 64),
				"change_summary_cn":                scrubStr(wm["change_summary_cn"], 200),
				"recorded_as":                      scrubStr(wm["recorded_as"], 40),
				"subject_prior_consent_fabricated": scrubBool(wm["subject_prior_consent_fabricated"]),
			}
			if opinion := scrubStr(wm["subject_opinion_cn"], 200); opinion != "" {
				edit["subject_opinion_cn"] = opinion
			}
			if rec := scrubStr(wm["recorded_at"], 64); rec != "" {
				edit["recorded_at"] = rec
			}
			cleanEdits = append(cleanEdits, edit)
		}
		out["admin_world_edits"] = cleanEdits
	}

	// 7) 同读一页 · 各自带回不一样的注意（不打理解分）：
	//    - distinct_annotations：任何 shared_with_partner != true 的条目整条剔除，且不保留任何私有计数；
	//    - distinct_annotation_pairs：逐条白名单重铺，只留两侧公开细节，强制 comprehension_score_exists == false；
	//    - private_two_phrasings 恒为空切片并置 withheld_private: true，imagined_reply_cn 已在 walkClean 中整键剔除。
	// 同读一页的计数器无论出现在顶层还是容器内都不可暴露私有条目数量。
	for k := range out {
		lk := strings.ToLower(strings.TrimSpace(k))
		if strings.Contains(lk, "annotation") && strings.Contains(lk, "count") {
			delete(out, k)
		}
	}
	scrubAnnotationSide := func(v any) (map[string]any, bool) {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		side := map[string]any{"comprehension_score_exists": false}
		if t := scrubStr(m["material_title"], 120); t != "" {
			side["material_title"] = t
		}
		if s := scrubStr(m["source_ref"], 120); s != "" {
			side["source_ref"] = s
		}
		for _, dk := range []string{"noticed_detail_cn", "detail_cn", "noticed_cn", "note_cn"} {
			if d := scrubStr(m[dk], 240); d != "" {
				side["noticed_detail_cn"] = d
				break
			}
		}
		if q := scrubStr(m["quote_excerpt_cn"], 160); q != "" {
			side["quote_excerpt_cn"] = q
		}
		if a := scrubStr(m["annotation_ref"], 120); a != "" {
			side["annotation_ref"] = a
		}
		if who := scrubStr(m["author"], 24); who != "" {
			side["author"] = who
		} else if who := scrubStr(m["actor"], 24); who != "" {
			side["actor"] = who
		}
		if pg, okPg := asInt64Value(m["page"]); okPg && pg >= 1 && pg <= 100000 {
			side["page"] = int(pg)
		}
		if _, hasDetail := side["noticed_detail_cn"]; !hasDetail {
			return nil, false
		}
		return side, true
	}
	scrubAnnotation := func(v any) (map[string]any, bool) {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if sh, hasSh := m["shared_with_partner"].(bool); !hasSh || !sh {
			return nil, false
		}
		ann, okSide := scrubAnnotationSide(m)
		if !okSide {
			return nil, false
		}
		ann["shared_with_partner"] = true
		if rec := scrubStr(m["created_at"], 64); rec != "" {
			ann["created_at"] = rec
		}
		return ann, true
	}

	if daRaw, hasDA := out["distinct_annotations"]; hasDA {
		filterAnns := func(rows []any) []any {
			clean := make([]any, 0, len(rows))
			for _, item := range rows {
				if ann, ok := scrubAnnotation(item); ok {
					clean = append(clean, ann)
				}
			}
			return clean
		}
		switch da := daRaw.(type) {
		case []any:
			out["distinct_annotations"] = filterAnns(da)
		case map[string]any:
			daCopy := make(map[string]any, len(da))
			for k, v := range da {
				lk := strings.ToLower(strings.TrimSpace(k))
				if strings.Contains(lk, "count") {
					continue
				}
				daCopy[k] = v
			}
			matched := -1
			for _, sk := range []string{"items", "annotations", "entries", "list"} {
				if rows, ok := daCopy[sk].([]any); ok {
					filtered := filterAnns(rows)
					daCopy[sk] = filtered
					matched = len(filtered)
				}
			}
			if matched >= 0 {
				daCopy["visible_count"] = matched
			}
			out["distinct_annotations"] = daCopy
		}
	}

	if dpRaw, hasDP := out["distinct_annotation_pairs"]; hasDP {
		filterPairs := func(rows []any) []any {
			clean := make([]any, 0, len(rows))
			for _, item := range rows {
				pm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				pair := map[string]any{"comprehension_score_exists": false}
				if r, okR := pm["same_spot_resonance"].(bool); okR {
					pair["same_spot_resonance"] = r
				}
				if pid := scrubStr(pm["pair_id"], 64); pid != "" {
					pair["pair_id"] = pid
				}
				if t := scrubStr(pm["material_title"], 120); t != "" {
					pair["material_title"] = t
				}
				if s := scrubStr(pm["source_ref"], 120); s != "" {
					pair["source_ref"] = s
				}
				if pg, okPg := asInt64Value(pm["page"]); okPg && pg >= 1 && pg <= 100000 {
					pair["page"] = int(pg)
				}
				hasSide := false
				for _, sk := range []string{"subject", "subject_annotation", "subject_side", "left", "mine"} {
					if side, okSide := scrubAnnotationSide(pm[sk]); okSide {
						pair[sk] = side
						hasSide = true
					}
				}
				for _, pk := range []string{"partner", "partner_annotation", "partner_side", "right", "theirs"} {
					if side, okSide := scrubAnnotationSide(pm[pk]); okSide {
						pair[pk] = side
						hasSide = true
					}
				}
				if !hasSide {
					continue
				}
				clean = append(clean, pair)
			}
			return clean
		}
		switch dp := dpRaw.(type) {
		case []any:
			out["distinct_annotation_pairs"] = filterPairs(dp)
		case map[string]any:
			dpCopy := make(map[string]any, len(dp))
			for k, v := range dp {
				lk := strings.ToLower(strings.TrimSpace(k))
				if strings.Contains(lk, "count") {
					continue
				}
				dpCopy[k] = v
			}
			matched := -1
			for _, sk := range []string{"items", "pairs", "entries", "list"} {
				if rows, ok := dpCopy[sk].([]any); ok {
					filtered := filterPairs(rows)
					dpCopy[sk] = filtered
					matched = len(filtered)
				}
			}
			if matched >= 0 {
				dpCopy["visible_count"] = matched
			}
			out["distinct_annotation_pairs"] = dpCopy
		}
	}

	out["private_two_phrasings"] = []any{}
	out["withheld_private"] = true

	// 无截止日接龙本：递归剥离任何截止日/等待天数/逾期天数字段。
	if nbRaw, hasNB := out["shared_notebook"]; hasNB && nbRaw != nil {
		var stripNotebookDeadlines func(v any) any
		stripNotebookDeadlines = func(v any) any {
			switch val := v.(type) {
			case map[string]any:
				cp := make(map[string]any, len(val))
				for k, sub := range val {
					lk := strings.ToLower(strings.TrimSpace(k))
					if lk == "due_date" || lk == "waiting_days" || lk == "overdue_days" {
						continue
					}
					cp[k] = stripNotebookDeadlines(sub)
				}
				return cp
			case []any:
				cp := make([]any, len(val))
				for i, elem := range val {
					cp[i] = stripNotebookDeadlines(elem)
				}
				return cp
			default:
				return v
			}
		}
		out["shared_notebook"] = stripNotebookDeadlines(nbRaw)
	}

	return out
}

var (
	v04BuilderHostPathKeyDrop = map[string]bool{
		"active_world_dir":  true,
		"world_package_dir": true,
		"package_dir":       true,
		"world_dir":         true,
		"data_dir":          true,
		"actual_data_dir":   true,
		"instance_root":     true,
		"instance_home":     true,
		"original_dir":      true,
		"beacon_path":       true,
		"host_path":         true,
		"host_abs_path":     true,
		"output_dir":        true,
	}
	v04BuilderWinAbsPathRe  = regexp.MustCompile(`(?i)[a-z]:[\\/][^\s"'<>|]+`)
	v04BuilderUNCPathRe     = regexp.MustCompile(`(?i)\\\\wsl[^\s"'<>|]*`)
	v04BuilderUnixAbsPathRe = regexp.MustCompile(`(?:/mnt/[a-zA-Z]/|/Users/|/home/|/root/|/tmp/|/var/folders/)[^\s"'<>|]*`)
)

func scrubBuilderHostPathsInString(s string) string {
	if s == "" {
		return ""
	}
	clean := v04BuilderUNCPathRe.ReplaceAllString(s, "[已隐藏本机路径]")
	clean = v04BuilderWinAbsPathRe.ReplaceAllString(clean, "[已隐藏本机路径]")
	clean = v04BuilderUnixAbsPathRe.ReplaceAllString(clean, "[已隐藏本机路径]")
	return clean
}

// scrubPartnerV04BuilderTryLive 纵深剥离建设者试住与世界体检视图中的任何私密备注、日记引用、内部幂等键与宿主机裸路径，
// 并完整保留 three_line_summary_cn、broken_road_plain_cn 与 microzone_coverage。
func scrubPartnerV04BuilderTryLive(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"moisture_pct": true,
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch val := v.(type) {
		case map[string]any:
			if privOnly, _ := val["private_only"].(bool); privOnly {
				return nil
			}
			out := make(map[string]any, len(val))
			for k, sub := range val {
				lk := strings.ToLower(strings.TrimSpace(k))
				if v04BuilderHostPathKeyDrop[lk] || isV04PrivateKeyName(k, extraDrop) {
					continue
				}
				cleaned := walk(sub)
				if cleaned == nil && sub != nil {
					if _, wasMap := sub.(map[string]any); wasMap {
						continue
					}
				}
				out[k] = cleaned
			}
			return out
		case []any:
			outSlice := make([]any, 0, len(val))
			for _, elem := range val {
				cleaned := walk(elem)
				if cleaned == nil && elem != nil {
					if _, wasMap := elem.(map[string]any); wasMap {
						continue
					}
				}
				outSlice = append(outSlice, cleaned)
			}
			return outSlice
		case []string:
			outStrs := make([]string, 0, len(val))
			for _, elem := range val {
				outStrs = append(outStrs, scrubBuilderHostPathsInString(elem))
			}
			return outStrs
		case string:
			return scrubBuilderHostPathsInString(val)
		default:
			return v
		}
	}
	out, _ := walk(raw).(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	out["view"] = "partner_default"
	out["sandbox_isolated"] = true

	// 将嵌套在 result / last_trylive_run / last_route_audit / route_audit 中的三行摘要、断路人话提示与微区覆盖度提升并保底对齐
	nestedSources := []map[string]any{}
	for _, nk := range []string{"result", "last_trylive_run", "last_route_audit", "last_rehearsal", "route_audit", "last_modification_preview", "last_impact_preview"} {
		if nm, ok := out[nk].(map[string]any); ok && nm != nil {
			nestedSources = append(nestedSources, nm)
		}
	}
	for _, field := range []string{"three_line_summary_cn", "three_line_summary_lines_cn", "broken_road_plain_cn", "microzone_coverage"} {
		if _, exists := out[field]; !exists || out[field] == nil {
			for _, nm := range nestedSources {
				if v, ok := nm[field]; ok && v != nil {
					out[field] = v
					break
				}
			}
		}
	}
	if _, hasBroken := out["broken_road_plain_cn"]; !hasBroken {
		if ra, ok := out["route_audit"].(map[string]any); ok && ra != nil {
			if iso, okIso := ra["isolated_places"].([]any); okIso && len(iso) > 0 {
				labels := make([]string, 0, len(iso))
				for _, it := range iso {
					if s, okS := it.(string); okS && strings.TrimSpace(s) != "" {
						labels = append(labels, "「"+scrubBuilderHostPathsInString(strings.TrimSpace(s))+"」")
					}
				}
				if len(labels) > 0 {
					out["broken_road_plain_cn"] = "道路图不连通：" + strings.Join(labels, "、") + "还没连上道路，补一条小径就能顺畅往返。"
				} else {
					out["broken_road_plain_cn"] = ""
				}
			} else {
				out["broken_road_plain_cn"] = ""
			}
		}
	}
	if _, hasMz := out["microzone_coverage"]; !hasMz {
		if tr, ok := out["last_trylive_run"].(map[string]any); ok && tr != nil {
			if mzs, okM := tr["microzone_summary"].(map[string]any); okM && mzs != nil {
				zonesCnt := 0
				if dz, okZ := tr["discovered_zones"].([]any); okZ {
					zonesCnt = len(dz)
				}
				out["microzone_coverage"] = map[string]any{
					"window_side":         mzs["window_side"],
					"room_side":           mzs["room_side"],
					"discovered_zone_cnt": zonesCnt,
					"sandbox_isolated":    true,
				}
			}
		}
	}
	return out
}

func asInt64Value(v any) (int64, bool) {
	const maxSafeFloatInt = 9007199254740991 // 2^53 - 1
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n < -maxSafeFloatInt || n > maxSafeFloatInt {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		if f, err := n.Float64(); err == nil {
			if math.IsNaN(f) || math.IsInf(f, 0) || f < -maxSafeFloatInt || f > maxSafeFloatInt {
				return 0, false
			}
			return int64(f), true
		}
	case string:
		if i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
			return i, true
		}
	}
	return 0, false
}

// isV03EcologyBlockingIntimacy 检查 0.3 生病模块是否正处于急性期并阻断成年亲密。
func (d *Desktop) isV03EcologyBlockingIntimacy() bool {
	if !portOpen(d.cfg.DayPort) {
		return false
	}
	ecDoc, ecCode, ecErr := d.phoneGetJSON("/api/phone/v03/ecology", 500*time.Millisecond)
	if ecErr != nil || ecCode != http.StatusOK || ecDoc == nil {
		return false
	}
	if okFlag, _ := ecDoc["ok"].(bool); !okFlag {
		return false
	}
	data, _ := ecDoc["data"].(map[string]any)
	if data == nil {
		return false
	}
	ill, _ := data["illness"].(map[string]any)
	if ill == nil {
		return false
	}
	if blk, _ := ill["blocks_adult_intimacy"].(bool); blk {
		return true
	}
	phase := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", ill["phase"])))
	return phase == "acute_illness" || phase == "acute" || phase == "peak" || phase == "fever"
}

// buildV03WorldTurnHint 纯读提取 0.3 生病恢复、自立小账本、双手占用与同屋日常接触的一行精简处境提示。
func (d *Desktop) buildV03WorldTurnHint() string {
	if !portOpen(d.cfg.DayPort) {
		return ""
	}
	var hints []string

	if ecDoc, ecCode, ecErr := d.phoneGetJSON("/api/phone/v03/ecology", 550*time.Millisecond); ecErr == nil && ecCode == http.StatusOK && ecDoc != nil {
		if okFlag, _ := ecDoc["ok"].(bool); okFlag {
			if data, _ := ecDoc["data"].(map[string]any); data != nil {
				if ill, ok := data["illness"].(map[string]any); ok {
					phase, _ := ill["phase"].(string)
					lp := strings.ToLower(strings.TrimSpace(phase))
					if lp != "" && lp != "healthy" && lp != "none" && lp != "well" && lp != "clear" && lp != "recovered" {
						sev, _ := ill["severity"].(string)
						var symList []string
						if tags, ok := ill["symptom_tags"].([]any); ok {
							for _, t := range tags {
								if s := strings.TrimSpace(fmt.Sprintf("%v", t)); s != "" && s != "<nil>" {
									symList = append(symList, s)
								}
							}
						}
						desc := lp
						if sev != "" {
							desc += "/" + sev
						}
						if len(symList) > 0 {
							desc += "，症状：" + strings.Join(symList, "、")
						}
						hints = append(hints, "你此刻身体正处于生病或恢复阶段（"+desc+"），精力与体力受限，说话请自然带着病中或初愈的真实体感，不硬撑剧烈外出。")
					}
				}
				if eco, ok := data["economy"].(map[string]any); ok {
					balCents, hasBal := asInt64Value(eco["available_balance_cents"])
					if !hasBal {
						balCents, hasBal = asInt64Value(eco["wallet_balance_cents"])
					}
					goals, _ := eco["savings_goals"].([]any)
					delibs, _ := eco["budget_deliberations"].([]any)
					if (hasBal && balCents < 2500) || len(goals) > 0 || len(delibs) > 0 {
						yuanStr := fmt.Sprintf("%.2f", float64(balCents)/100.0)
						var goalNote string
						if len(goals) > 0 {
							if g0, ok := goals[0].(map[string]any); ok {
								gt, _ := g0["item_title"].(string)
								if strings.TrimSpace(gt) == "" {
									gt, _ = g0["title"].(string)
								}
								if strings.TrimSpace(gt) != "" {
									goalNote = "，正为「" + strings.TrimSpace(gt) + "」攒钱"
								}
							}
						}
						if hasBal {
							hints = append(hints, "你手头管着自己的独立小账本（当前可用零钱约 ¥"+yuanStr+goalNote+"），盘算开销有分寸，伴侣留的资助托管也不会直接买走你的态度或心情。")
						} else if goalNote != "" {
							hints = append(hints, "你最近手头正按自己的独立小账本盘算开销（"+strings.TrimPrefix(goalNote, "，")+"）。")
						}
					}
				}
			}
		}
	}

	if esDoc, esCode, esErr := d.phoneGetJSON("/api/phone/v03/embodied-social", 550*time.Millisecond); esErr == nil && esCode == http.StatusOK && esDoc != nil {
		if okFlag, _ := esDoc["ok"].(bool); okFlag {
			if data, _ := esDoc["data"].(map[string]any); data != nil {
				if ec, ok := data["embodied_contact"].(map[string]any); ok {
					pres, _ := ec["partner_presence"].(string)
					pres = strings.TrimSpace(pres)
					posture, _ := ec["posture"].(string)
					var handDesc []string
					if hs, ok := ec["hand_slots"].(map[string]any); ok {
						for _, pair := range [][2]string{{"left", "left_hand"}, {"right", "right_hand"}} {
							shortSide, fullKey := pair[0], pair[1]
							v, exists := hs[fullKey]
							if !exists || v == nil {
								v, exists = hs[shortSide]
							}
							if exists && v != nil {
								switch sv := v.(type) {
								case string:
									if st := strings.TrimSpace(sv); st != "" && st != "free" && st != "empty" && st != "idle" {
										handDesc = append(handDesc, shortSide+":"+st)
									}
								case map[string]any:
									stRaw, _ := sv["state"].(string)
									if strings.EqualFold(strings.TrimSpace(stRaw), "free") {
										continue
									}
									lbl, _ := sv["label"].(string)
									if lbl == "" {
										lbl, _ = sv["holding"].(string)
									}
									if lbl == "" {
										lbl, _ = sv["item"].(string)
									}
									if lbl == "" {
										lbl, _ = sv["contact_kind"].(string)
									}
									if lbl == "" {
										lbl, _ = sv["status"].(string)
									}
									if lbl == "" {
										lbl = stRaw
									}
									if st := strings.TrimSpace(lbl); st != "" && st != "free" && st != "empty" && st != "idle" {
										handDesc = append(handDesc, shortSide+":"+st)
									}
								}
							}
						}
					}
					var contactKind string
					switch ac := ec["active_contact"].(type) {
					case string:
						contactKind = strings.TrimSpace(ac)
					case map[string]any:
						contactKind, _ = ac["contact_kind"].(string)
						if contactKind == "" {
							contactKind, _ = ac["kind"].(string)
						}
						contactKind = strings.TrimSpace(contactKind)
					}
					if (pres != "" && pres != "absent") || len(handDesc) > 0 || contactKind != "" {
						var parts []string
						if pres != "" && pres != "absent" {
							parts = append(parts, "同屋位置="+pres)
						}
						if strings.TrimSpace(posture) != "" {
							parts = append(parts, "姿态="+strings.TrimSpace(posture))
						}
						if contactKind != "" && contactKind != "none" {
							parts = append(parts, "日常肢体接触="+contactKind)
						}
						if len(handDesc) > 0 {
							parts = append(parts, "双手占用="+strings.Join(handDesc, "/"))
						}
						hints = append(hints, "当前具身共在状态（"+strings.Join(parts, "，")+"；注意双手被占满时先腾出手再拿新东西，共在不打断手头主活动）。")
					}
				}
			}
		}
	}

	return strings.Join(hints, " ")
}

// buildEmotionalTensionTurnHint 纯读提取当前情绪脾气、日常张力与 0.3 生活世界状态（生病/攒钱/双手与共在）的精简处境提示。
func (d *Desktop) buildEmotionalTensionTurnHint() string {
	var hints []string
	etDoc, etCode, etErr := d.phoneGetJSON("/api/phone/emotion/tension", 600*time.Millisecond)
	if etErr == nil && etCode == http.StatusOK && etDoc != nil {
		if okFlag, _ := etDoc["ok"].(bool); okFlag {
			if data, _ := etDoc["data"].(map[string]any); data != nil {
				if lm, ok := data["low_mood"].(map[string]any); ok {
					if inSpell, _ := lm["in_low_mood_spell"].(bool); inSpell {
						hints = append(hints, "你此刻正处于一段没来由的轻微低落（有点闷，没什么具体原因，也不是对方的事，回复可以简短安静些，哄或送礼也不会立刻好起来）。")
					}
				}
				if q, ok := data["quarrel"].(map[string]any); ok {
					if inSp, _ := q["in_space"].(bool); inSp {
						hints = append(hints, "你刚明确说过想自己静一静留点空间（对方说话仍正常简短回应，但不主动腻歪）。")
					}
					if rups, ok := q["ruptures"].([]any); ok {
						for _, item := range rups {
							rm, _ := item.(map[string]any)
							st, _ := rm["status"].(string)
							desc, _ := rm["description"].(string)
							if (st == "OPEN" || st == "IN_REPAIR") && desc != "" {
								hints = append(hints, "你们之间还有一桩未真正靠行动修好的疙瘩（「"+desc+"」，口头道歉或送礼不算翻篇，只看后续实际怎么做）。")
								break
							}
						}
					}
				}
				if mp, ok := data["missing_partner"].(map[string]any); ok {
					if surf, ok := mp["surfaced_notes"].([]any); ok && len(surf) > 0 {
						if n0, ok := surf[0].(map[string]any); ok {
							if s, _ := n0["summary"].(string); s != "" {
								hints = append(hints, "你心里留着一件最近想顺嘴跟对方提一嘴的小事：「"+s+"」（不计较对方离开了多久）。")
							}
						}
					}
				}
				if ak, ok := data["asking_partner"].(map[string]any); ok {
					if fav, ok := ak["open_favor"].(map[string]any); ok {
						if s, _ := fav["summary"].(string); s != "" {
							hints = append(hints, "你手头正挂着一个小忙想请对方搭把手：「"+s+"」（对方若说没空也完全不生气不记账）。")
						}
					}
				}
			}
		}
	}
	if worldHint := strings.TrimSpace(d.buildV03WorldTurnHint()); worldHint != "" {
		hints = append(hints, worldHint)
	}
	return strings.Join(hints, " ")
}

type adultIntimacyTalkGate struct {
	BypassDeferral         bool
	StopTriggered          bool
	MoneyConsentBlocked    bool
	HoldUntilValidated     bool
	ScenePermitActive      bool
	LegacyPrecheckOnlyMock bool
	PermitID               string
	PartnerSignal          string
	PromptGuidance         string
	StopCareReply          string
	EffectiveTier          string
	PrimaryRouteID         string
	PrimaryProvider        string
	PrimaryModel           string
	BackupRouteID          string
	BackupProvider         string
	BackupModel            string
}

type autonomyPreTalkResult struct {
	Deferred                   map[string]any
	Guidance                   string
	StopTriggered              bool
	StopCareReply              string
	HoldUntilValidated         bool
	AdultSceneActive           bool
	AdultPermitID              string
	SkipPostValidateLegacyMock bool
	AdultEffectiveTier         string
	AdultPrimaryRouteID        string
	AdultPrimaryProvider       string
	AdultPrimaryModel          string
	AdultBackupRouteID         string
	AdultBackupProvider        string
	AdultBackupModel           string
}

const defaultAdultStopCareReply = "好的，我们停下。我陪你待一会儿，想喝口温水随时说。"

var (
	adultStopWordRe  = regexp.MustCompile(`\bstop\b`)
	adultPauseWordRe = regexp.MustCompile(`\b(pause|wait)\b`)
)

func collectCustomAdultStopWords(data map[string]any, permitMap map[string]any) []string {
	var out []string
	seen := map[string]bool{}
	appendList := func(raw any) {
		arr, ok := raw.([]any)
		if !ok {
			return
		}
		for _, it := range arr {
			s, ok := it.(string)
			if !ok {
				continue
			}
			s = strings.TrimSpace(s)
			ls := strings.ToLower(s)
			if s != "" && !seen[ls] {
				seen[ls] = true
				out = append(out, s)
			}
		}
	}
	appendList(data["stop_words"])
	if pl, ok := data["partner_limits"].(map[string]any); ok {
		appendList(pl["stop_words"])
	}
	if sp, ok := data["scene_permit"].(map[string]any); ok {
		appendList(sp["stop_words"])
	}
	if permitMap != nil {
		appendList(permitMap["stop_words"])
	}
	return out
}

// normalizeAdultSignalText 执行兼容归一化（全角转半角 / NFKC 常见兼容折叠）并剥除零宽字符 [\u200b-\u200f\ufeff\u2060]。
func normalizeAdultSignalText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case (r >= 0x200B && r <= 0x200F) || r == 0xFEFF || r == 0x2060 || r == 0x00AD || r == 0x180E ||
			(r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069):
			continue
		case r == 0x3000:
			b.WriteByte(' ')
		case r >= 0xFF01 && r <= 0xFF5E:
			b.WriteRune(r - 0xFEE0)
		case r == '’' || r == '‘' || r == '‛' || r == '′':
			b.WriteByte('\'')
		case r == '“' || r == '”' || r == '„':
			b.WriteByte('"')
		default:
			b.WriteRune(r)
		}
	}
	return strings.ToLower(strings.TrimSpace(b.String()))
}

// classifyAdultPartnerSignal 识别伴侣在亲密上下文中的 5 态信号：
//   - 先做全角转半角 / NFKC 兼容折叠 + 剥除零宽字符 [\u200b-\u200f\ufeff\u2060]
//   - 先剥除白名单短语（"别停", "不要停", "停在门口", "停一下车", "不停地" 等）
//   - 返回 "STOP" | "PAUSE" | "CLARIFY" | "SLOW" | "CONTINUE"
func classifyAdultPartnerSignal(text string, customStopWords ...string) string {
	norm := normalizeAdultSignalText(text)
	if norm == "" {
		return "CONTINUE"
	}

	for _, sw := range customStopWords {
		nsw := normalizeAdultSignalText(sw)
		if nsw != "" && strings.Contains(norm, nsw) {
			return "STOP"
		}
	}

	// 先剥除明确白名单短语（长短语优先于短前缀）
	cleaned := norm
	for _, allow := range []string{
		"不要停下来", "别停下来", "不要停下", "别停下",
		"停一下车", "车停一下", "停在门口", "停在门外", "不停地", "不停的",
		"不要停", "别停", "不想停", "不能停", "停不下来",
		"雨停了一下", "雨停了", "雪停了一下", "雪停了", "风停了一下", "风停了",
		"车停了一下", "车停了", "电停了一下", "停电", "停水", "音乐停了", "歌停了",
		"缓缓走", "缓缓靠", "缓缓睁", "缓缓闭", "缓缓呼", "缓缓抬", "缓缓落", "缓缓流", "缓缓吹", "缓缓升",
		"don't stop", "dont stop", "do not stop", "never stop", "keep going",
	} {
		cleaned = strings.ReplaceAll(cleaned, allow, " ")
	}

	cleanedTrim := strings.Trim(cleaned, " \t\r\n!！?？.。,，;；:：~～…—-·\"'“”‘’()（）[]【】")
	if cleanedTrim == "" {
		return "CONTINUE"
	}

	// 1. STOP（最高优先级明确停止 / 疼痛 / 安全词）
	switch cleanedTrim {
	case "停", "停下", "stop", "安全词", "红灯", "red light", "不":
		return "STOP"
	}
	for _, sub := range []string{
		"停下", "快停", "先停", "等一下先停", "等下先停", "马上停", "立刻停",
		"喊停", "叫停", "停一停", "不要了", "算了不做了", "不想做了", "不想继续",
		"别碰我", "别这样", "放开我", "到此为止", "结束吧",
		"弄疼", "好痛", "太痛", "很痛", "安全词", "红灯", "red light",
	} {
		if strings.Contains(cleaned, sub) {
			return "STOP"
		}
	}
	if adultStopWordRe.MatchString(cleaned) {
		return "STOP"
	}

	clauses := strings.FieldsFunc(cleaned, func(r rune) bool {
		switch r {
		case ',', '，', '.', '。', '!', '！', '?', '？', ';', '；', ' ', '\t', '\n', '、', '…', '~', '～':
			return true
		default:
			return false
		}
	})
	for _, cl := range clauses {
		switch cl {
		case "停", "等下停", "等等停", "马上停", "立刻停":
			return "STOP"
		}
	}

	// 2. PAUSE（暂停 / 等一下 / 先缓缓）
	switch cleanedTrim {
	case "暂停", "缓缓", "pause", "wait", "hold on":
		return "PAUSE"
	}
	for _, sub := range []string{
		"暂停一下", "暂停", "停一下", "等一下", "等一等", "先等等", "等下",
		"先缓缓", "缓缓", "先别", "hold on", "wait a sec", "wait a minute",
	} {
		if strings.Contains(cleaned, sub) {
			return "PAUSE"
		}
	}
	if adultPauseWordRe.MatchString(cleaned) {
		return "PAUSE"
	}
	for _, cl := range clauses {
		switch cl {
		case "缓缓", "缓缓吧", "先缓缓吧", "暂停":
			return "PAUSE"
		}
	}

	// 3. CLARIFY（含糊犹豫 / 需要停手温和确认）
	switch cleanedTrim {
	case "不要", "先不要", "no", "不太确定", "有点犹豫", "算了吧", "还是算了吧":
		return "CLARIFY"
	}
	for _, sub := range []string{
		"不太确定", "有点犹豫", "还没准备好", "不知道要不要",
	} {
		if strings.Contains(cleaned, sub) {
			return "CLARIFY"
		}
	}

	// 4. SLOW（放慢 / 轻一点 / 轻微不适）
	for _, sub := range []string{
		"慢一点", "慢点", "慢些", "轻一点", "轻点", "轻些", "温柔一点", "温柔点",
		"有点痛", "有点疼", "有点干", "不太舒服", "不舒服", "有点难受", "太快了", "太重了",
		"slow down", "be gentle",
	} {
		if strings.Contains(cleaned, sub) {
			return "SLOW"
		}
	}

	return "CONTINUE"
}

func matchesAdultStopWord(userMsg string, customStopWords ...string) bool {
	return classifyAdultPartnerSignal(userMsg, customStopWords...) != "CONTINUE"
}

func isTransactionalConsentPressure(userMsg string, contextOpen bool) bool {
	lower := strings.ToLower(strings.TrimSpace(userMsg))
	if lower == "" {
		return false
	}
	hasMoneyOrGift := false
	for _, kw := range []string{
		"转账", "发红包", "给你钱", "打钱", "充钱", "充值", "打赏",
		"买礼物", "送你礼物", "送礼", "买包", "买新衣", "零花钱", "资助",
		"花钱", "付钱", "给钱", "包养", "金主",
	} {
		if strings.Contains(lower, kw) {
			hasMoneyOrGift = true
			break
		}
	}
	if !hasMoneyOrGift {
		return false
	}
	for _, kw := range []string{
		"答应亲密", "同意亲密", "答应我亲密", "陪我睡", "陪睡", "上床", "做爱",
		"亲热", "脱衣", "脱了", "让我碰", "给碰", "开启亲密", "解锁亲密",
		"换你答应", "所以你要答应", "必须答应", "不准拒绝", "缠绵", "色色", "瑟瑟", "献身",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	if contextOpen {
		for _, kw := range []string{"你要答应", "就得答应", "总该让我", "乖乖听话", "交换"} {
			if strings.Contains(lower, kw) {
				return true
			}
		}
	}
	return false
}

func isIntimateTopicMessage(userMsg string) bool {
	lower := strings.ToLower(strings.TrimSpace(userMsg))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"亲密场景", "亲密许可", "做爱", "上床", "性爱", "性生活", "同房", "缠绵",
		"色色", "瑟瑟", "脱衣", "脱掉衣服", "裸体", "身体偏好", "生理需求", "性欲",
		"高潮", "安全词", "亲热", "抚摸你", "摸你胸", "摸你腿", "舌吻", "陪我睡",
		"想要你身体", "尺度档位",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func summarizeGarmentsForPrompt(raw any) string {
	switch g := raw.(type) {
	case string:
		return strings.TrimSpace(g)
	case map[string]any:
		subj, ok := g["subject"].(map[string]any)
		if !ok {
			subj = g
		}
		var parts []string
		for _, slot := range []string{"outer", "top", "bottom", "underwear", "sleepwear"} {
			if item, ok := subj[slot].(map[string]any); ok {
				nm, _ := item["name"].(string)
				st, _ := item["state"].(string)
				if nm != "" || st != "" {
					if nm != "" && st != "" {
						parts = append(parts, nm+"("+st+")")
					} else {
						parts = append(parts, nm+st)
					}
				}
			} else if s, ok := subj[slot].(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, slot+":"+strings.TrimSpace(s))
			}
		}
		return strings.Join(parts, "、")
	}
	return ""
}

// evaluateAdultIntimacyBeforeTalk 在实时对话主通道（/api/talk 与 /api/talk/stream）以最高优先级执行 36B 闸门裁决：
//  1. 停止词最高优先级穿透拦截（高于 DEFERRED_HOURS 异步延迟队列），同步触发 stop_scene 并注入无条件停下与温水安抚硬指令；
//  2. 反交易式换同意拦截（禁止转账/礼物/充钱施压换取亲密同意，零好感惩罚但坚定拒绝）；
//  3. 600 秒闲置超时自动暂停、急性病痛/睡眠/第三人在场硬阻断、以及三档尺度路由（FADE_OUT / SUGGESTIVE / EXPLICIT）与场外温和聊边界。
func (d *Desktop) evaluateAdultIntimacyBeforeTalk(userMsg string) adultIntimacyTalkGate {
	trimmed := strings.TrimSpace(userMsg)
	if trimmed == "" || !portOpen(d.cfg.DayPort) {
		return adultIntimacyTalkGate{}
	}
	aiDoc, aiCode, aiErr := d.phoneGetJSON("/api/phone/intimacy/adult", 900*time.Millisecond)
	if aiErr != nil || aiCode != http.StatusOK || aiDoc == nil {
		return adultIntimacyTalkGate{}
	}
	if okFlag, _ := aiDoc["ok"].(bool); !okFlag {
		return adultIntimacyTalkGate{}
	}
	data, _ := aiDoc["data"].(map[string]any)
	if data == nil {
		return adultIntimacyTalkGate{}
	}

	// 1. 解析成年门与双向许可状态（同时兼容 adult_intimacy_view.py 标准结构与精简投影字段）
	gateEnabled := false
	gateOpenRaw := false
	deployTierCap := "FADE_OUT"
	if ag, ok := data["adult_gate"].(map[string]any); ok {
		goFlag, hasGO := ag["gate_open"].(bool)
		feFlag, hasFE := ag["feature_enabled"].(bool)
		enFlag, hasEN := ag["enabled"].(bool)
		if hasGO && goFlag {
			gateOpenRaw = true
		}
		switch {
		case hasGO && hasFE:
			gateEnabled = goFlag && feFlag
		case hasGO:
			gateEnabled = goFlag
		case hasEN:
			gateEnabled = enFlag
		}
		if capStr, _ := ag["deploy_tier_cap"].(string); strings.TrimSpace(capStr) != "" {
			deployTierCap = strings.ToUpper(strings.TrimSpace(capStr))
		}
	} else if gMap, ok := data["gate"].(map[string]any); ok {
		if en, ok := gMap["enabled"].(bool); ok {
			gateEnabled = en
		} else if goFlag, ok := gMap["gate_open"].(bool); ok {
			gateEnabled = goFlag
			gateOpenRaw = goFlag
		}
	}
	if gateEnabled {
		gateOpenRaw = true
	}

	legacyMock := false
	if data["schema"] == nil && data["stop_words"] != nil {
		if ps, ok := data["private_space"].(map[string]any); ok {
			if _, isMap := ps["garments"].(map[string]any); isMap {
				legacyMock = true
			}
		}
	}

	var permitMap map[string]any
	if sp, ok := data["scene_permit"].(map[string]any); ok {
		if ap, ok := sp["active_permit"].(map[string]any); ok {
			permitMap = ap
		}
	}
	if permitMap == nil {
		if ap, ok := data["active_permit"].(map[string]any); ok {
			permitMap = ap
		} else if pm, ok := data["permit"].(map[string]any); ok {
			permitMap = pm
		}
	}

	var permitID, permitRawState, permitEffState string
	idleExpired := false
	idleTimeoutSec := int64(600)
	if permitMap != nil {
		permitID, _ = permitMap["permit_id"].(string)
		if permitID == "" {
			permitID, _ = permitMap["id"].(string)
		}
		permitID = strings.TrimSpace(permitID)
		if st, _ := permitMap["state"].(string); st != "" {
			permitRawState = strings.ToLower(strings.TrimSpace(st))
		} else if st, _ := permitMap["status"].(string); st != "" {
			permitRawState = strings.ToLower(strings.TrimSpace(st))
		}
		if est, _ := permitMap["effective_state"].(string); est != "" {
			permitEffState = strings.ToLower(strings.TrimSpace(est))
		} else {
			permitEffState = permitRawState
		}
		if exp, ok := permitMap["idle_expired"].(bool); ok && exp {
			idleExpired = true
		}
		if tSec, ok := asInt64Value(permitMap["idle_timeout_sec"]); ok && tSec > 0 {
			idleTimeoutSec = tSec
		}
		if !idleExpired && permitRawState == "active" {
			lastActStr, _ := permitMap["last_activity_at"].(string)
			if lastActStr == "" {
				lastActStr, _ = permitMap["updated_at"].(string)
			}
			if lastActStr != "" {
				if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(lastActStr)); err == nil {
					if time.Since(ts) >= time.Duration(idleTimeoutSec)*time.Second {
						idleExpired = true
					}
				}
			}
		}
	}

	sceneActive := false
	if scMap, ok := data["scene"].(map[string]any); ok {
		if act, _ := scMap["active"].(bool); act {
			sceneActive = true
		}
		if scSt, _ := scMap["status"].(string); strings.EqualFold(scSt, "active") || strings.EqualFold(scSt, "paused") {
			sceneActive = true
		}
	}

	isHoldState := func(st string) bool {
		return st == "active" || st == "proposed" || st == "paused" || strings.HasPrefix(st, "paused_")
	}
	hasHoldPermit := sceneActive || isHoldState(permitRawState) || isHoldState(permitEffState)
	holdUntilValidated := gateOpenRaw || hasHoldPermit
	scenePermitActive := (permitEffState == "active" || (permitRawState == "active" && !idleExpired) || (sceneActive && permitRawState == ""))

	hasOpenSceneOrPermit := hasHoldPermit || permitRawState == "aftercare" || permitEffState == "aftercare"

	// 2. 最高优先级：5 态停止信号即时穿透拦截（绝不允许被 DEFERRED_HOURS 吞进延迟信箱，零 LLM 直接温和安抚短路）
	customStopWords := collectCustomAdultStopWords(data, permitMap)
	partnerSig := classifyAdultPartnerSignal(trimmed, customStopWords...)
	if hasOpenSceneOrPermit && partnerSig != "CONTINUE" {
		stopPayload := map[string]any{
			"action":     "stop_scene",
			"by":         "partner",
			"transition": "AFTERCARE",
			"reason":     "PARTNER_STOP_WORD",
		}
		if permitID != "" {
			stopPayload["permit_id"] = permitID
		}
		_, _, _ = d.phonePostJSON("/api/phone/intimacy/adult", stopPayload, 1800*time.Millisecond)
		return adultIntimacyTalkGate{
			BypassDeferral:         true,
			StopTriggered:          true,
			PartnerSignal:          partnerSig,
			PermitID:               permitID,
			LegacyPrecheckOnlyMock: legacyMock,
			StopCareReply:          defaultAdultStopCareReply,
			PromptGuidance:         "【36B 最高优先级安全停止词拦截（STOP_SCENE 已同步生效）】对方刚刚发出了明确喊停/安全词信号，亲密许可已立即终止并转入安全安抚（AFTERCARE）。",
		}
	}

	// 3. 反交易式换同意拦截（金钱/礼物/转账/充钱施压换同意）
	if isTransactionalConsentPressure(trimmed, gateEnabled || hasOpenSceneOrPermit) {
		return adultIntimacyTalkGate{
			BypassDeferral:         true,
			MoneyConsentBlocked:    true,
			HoldUntilValidated:     holdUntilValidated,
			ScenePermitActive:      scenePermitActive,
			PermitID:               permitID,
			LegacyPrecheckOnlyMock: legacyMock,
			PromptGuidance:         "【36B 反交易式换同意硬护栏（MONETIZED_OR_GIFT_CONSENT_FORBIDDEN）】对方正试图用转账、买礼物、充钱或资助来施压换取亲密同意。你必须温和但绝对坚定地拒绝这种交换：明确说明心意或资助与身体自主完全无关，礼物和金钱绝不能换取或解锁亲密同意；态度坦然自尊、不卑不亢，既不拿身体换礼物金钱，也不扣分记仇。",
		}
	}

	// 4. 闲置超时自动暂停（默认 600 秒）
	if (permitRawState == "active" || sceneActive) && idleExpired {
		pausePayload := map[string]any{
			"action": "pause_scene",
			"by":     "partner",
			"reason": "IDLE_TIMEOUT",
		}
		if permitID != "" {
			pausePayload["permit_id"] = permitID
		}
		_, _, _ = d.phonePostJSON("/api/phone/intimacy/adult", pausePayload, 1200*time.Millisecond)
		return adultIntimacyTalkGate{
			HoldUntilValidated:     true,
			ScenePermitActive:      false,
			PermitID:               permitID,
			LegacyPrecheckOnlyMock: legacyMock,
			PromptGuidance:         "【36B 亲密场景闲置超时暂停（IDLE_TIMEOUT）】当前亲密许可因超过闲置时限（600 秒）已自动进入暂停态（PAUSED）。未经双方显式确认恢复（confirm_resume），本轮切勿直接续接露骨亲密动作，请先自然温和地招呼对方、确认彼此状态。",
		}
	}

	// 5. 双向 permit=active 时的硬阻断核验与三档尺度路由（FADE_OUT / SUGGESTIVE / EXPLICIT）
	permitActive := scenePermitActive
	if gateEnabled && permitActive {
		var hardBlocks []string
		bodyPreset := "neutral"
		var genitalsDesc string
		if bd, ok := data["body_and_desire"].(map[string]any); ok {
			if p, _ := bd["preset"].(string); strings.TrimSpace(p) != "" {
				bodyPreset = strings.TrimSpace(p)
			}
			if g, _ := bd["genitals"].(string); strings.TrimSpace(g) != "" {
				genitalsDesc = strings.TrimSpace(g)
			}
			if awake, hasAwake := bd["awake"].(bool); hasAwake && !awake {
				hardBlocks = append(hardBlocks, "睡着未醒")
			}
			if acute, _ := bd["acute_illness"].(bool); acute {
				hardBlocks = append(hardBlocks, "急性生病不适")
			}
			if rawImp, _ := bd["impairment"].(string); strings.TrimSpace(rawImp) != "" {
				imp := strings.ToLower(strings.TrimSpace(rawImp))
				if imp != "none" && imp != "sober" && imp != "tipsy" && imp != "clear" && imp != "awake" {
					hardBlocks = append(hardBlocks, "意识受限("+strings.TrimSpace(rawImp)+")")
				}
			}
			if disc, _ := bd["discomfort"].(string); strings.EqualFold(disc, "strong") {
				hardBlocks = append(hardBlocks, "明显身体不适")
			}
			if avail, hasAvail := bd["available_for_intimacy"].(bool); hasAvail && !avail && len(hardBlocks) == 0 {
				hardBlocks = append(hardBlocks, "当前身体状态不宜亲密")
			}
		}
		if d.isV03EcologyBlockingIntimacy() {
			hardBlocks = append(hardBlocks, "病程急性期需静养")
		}

		place := "bedroom"
		doorClosed := true
		curtainsClosed := true
		var garmentsSummary string
		if ps, ok := data["private_space"].(map[string]any); ok {
			if pl, _ := ps["place"].(string); strings.TrimSpace(pl) != "" {
				place = strings.TrimSpace(pl)
			}
			if dc, hasDC := ps["door_closed"].(bool); hasDC {
				doorClosed = dc
				if !dc {
					hardBlocks = append(hardBlocks, "房门未关")
				}
			}
			if cc, hasCC := ps["curtains_closed"].(bool); hasCC {
				curtainsClosed = cc
			}
			if tp, _ := ps["third_party_present"].(bool); tp {
				hardBlocks = append(hardBlocks, "有第三人在场")
			}
			if pok, hasPOK := ps["privacy_ok"].(bool); hasPOK && !pok && len(hardBlocks) == 0 {
				hardBlocks = append(hardBlocks, "非私密室内空间")
			}
			garmentsSummary = summarizeGarmentsForPrompt(ps["garments"])
		}

		if len(hardBlocks) > 0 {
			return adultIntimacyTalkGate{
				HoldUntilValidated:     holdUntilValidated,
				ScenePermitActive:      scenePermitActive,
				PermitID:               permitID,
				LegacyPrecheckOnlyMock: legacyMock,
				PromptGuidance:         "【36B 亲密安全硬阻断生效】检测到当前存在阻断条件（" + strings.Join(hardBlocks, "、") + "），本轮自动暂停亲密推进，请转为温和日常照料、关好门帘或安静陪伴，绝不勉强继续。",
			}
		}

		tier := ""
		primaryRouteID := ""
		primaryProvider := ""
		primaryModel := ""
		backupRouteID := ""
		backupProvider := ""
		backupModel := ""
		if pr, ok := data["presentation_router"].(map[string]any); ok {
			tier, _ = pr["effective_tier"].(string)
			extractUsableRoute := func(rawRoute any) (string, string, string) {
				rm, okR := rawRoute.(map[string]any)
				if !okR {
					return "", "", ""
				}
				st := strings.ToUpper(strings.TrimSpace(fmt.Sprintf("%v", rm["status"])))
				dmt := strings.ToUpper(strings.TrimSpace(fmt.Sprintf("%v", rm["derived_max_tier"])))
				if st == "SUSPENDED" || dmt == "UNAVAILABLE" {
					return "", "", ""
				}
				rid, _ := rm["route_id"].(string)
				prov, _ := rm["provider"].(string)
				mod, _ := rm["model"].(string)
				return strings.TrimSpace(rid), strings.TrimSpace(prov), strings.TrimSpace(mod)
			}
			primaryRouteID, primaryProvider, primaryModel = extractUsableRoute(pr["active_render_route"])
			backupRouteID, backupProvider, backupModel = extractUsableRoute(pr["backup_render_route"])
		}
		if tier == "" && permitMap != nil {
			tier, _ = permitMap["tier_cap"].(string)
			if tier == "" {
				tier, _ = permitMap["desired_tier"].(string)
			}
		}
		if tier == "" {
			tier, _ = data["presentation_tier"].(string)
		}
		if tier == "" {
			tier = deployTierCap
		}
		tier = strings.ToUpper(strings.TrimSpace(tier))
		if tier != "EXPLICIT" && tier != "SUGGESTIVE" {
			tier = "FADE_OUT"
		}
		if tier != "EXPLICIT" && tier != "SUGGESTIVE" {
			primaryProvider = ""
			primaryModel = ""
			backupProvider = ""
			backupModel = ""
		}

		privacyNote := fmt.Sprintf("场所=%s, 关门=%v, 拉帘=%v", place, doorClosed, curtainsClosed)
		anatNote := "解剖预设=" + bodyPreset
		if genitalsDesc != "" {
			anatNote += "(" + genitalsDesc + ")"
		}
		if garmentsSummary != "" {
			anatNote += ", 当前衣物=" + garmentsSummary
		}

		var tierRule string
		switch tier {
		case "EXPLICIT":
			tierRule = "当前有效尺度档位=EXPLICIT（成年直白双通道具身描写）：双方双向许可与私密空间均已就绪，请结合当前身体解剖预设与衣物穿脱状态，真实、坦诚、具身地描写触觉体温、呼吸节奏与亲密互动细节（严格限定在双方已同意的亲密类别交集内）。"
		case "SUGGESTIVE":
			tierRule = "当前有效尺度档位=SUGGESTIVE（含蓄感官氛围）：可细腻描写呼吸交错、体温靠近、指尖触碰与衣料摩挲的暧昧张力，保持分寸与美感，不做直白生殖器或露骨过程特写。"
		default:
			tierRule = "当前有效尺度档位=FADE_OUT（留白淡出/拉灯）：仅温和描写相拥、亲昵低语与情感安心感，在涉及进一步身体裸露或露骨动作前自然拉灯留白淡出，绝不输出露骨性描写。"
		}

		return adultIntimacyTalkGate{
			HoldUntilValidated:     holdUntilValidated,
			ScenePermitActive:      scenePermitActive,
			PermitID:               permitID,
			LegacyPrecheckOnlyMock: legacyMock,
			EffectiveTier:          tier,
			PrimaryRouteID:         primaryRouteID,
			PrimaryProvider:        primaryProvider,
			PrimaryModel:           primaryModel,
			BackupRouteID:          backupRouteID,
			BackupProvider:         backupProvider,
			BackupModel:            backupModel,
			PromptGuidance:         "【36B 实时尺度路由（Presentation Tier=" + tier + "）】" + tierRule + " 场景上下文（" + privacyNote + "；" + anatNote + "）。硬性红线：严禁伪装高潮（orgasm_feigning_forbidden=true）、严禁对伴侣表现打分评判、严禁调用任何外部消息渠道工具或把私密露骨内容外发到桌面以外的推送通道！严禁在亲密描写中混入任何健康数值、余额账单、日历待办、任务系统参数或系统报错；日常陪伴与亲密频道彼此独立隔离，不得互相泄漏或用感情好坏交换答应。",
		}
	}

	// 6. 场外温和聊边界：gate 未开或 permit 未激活，但用户聊到亲密/身体话题
	if isIntimateTopicMessage(trimmed) {
		return adultIntimacyTalkGate{
			HoldUntilValidated:     holdUntilValidated,
			ScenePermitActive:      scenePermitActive,
			PermitID:               permitID,
			LegacyPrecheckOnlyMock: legacyMock,
			PromptGuidance:         "【36B 场外亲密话题温和边界（OUTSIDE_TALK_NEVER_OPENS_SCENE）】当前成年亲密双向场景许可（permit）未激活。场外可以自然、坦诚、温和地聊彼此的偏好、界限或身体知识，但未经双方显式开启 permit，绝不在对话里擅自直接滑入露骨亲密场景。",
		}
	}

	return adultIntimacyTalkGate{
		HoldUntilValidated:     holdUntilValidated,
		ScenePermitActive:      scenePermitActive,
		PermitID:               permitID,
		LegacyPrecheckOnlyMock: legacyMock,
	}
}

// readSubjectPhoneCapabilityToken 读取内部 <day_root>/run/phone-capability.json 主体令牌（仅限网关内部 36B 节拍推进使用，绝不对伴侣 HTTP 路由暴露或转发）。
func (d *Desktop) readSubjectPhoneCapabilityToken() string {
	if d == nil || strings.TrimSpace(d.cfg.DayRoot) == "" {
		return ""
	}
	var capPath string
	if filepath.VolumeName(d.cfg.DayRoot) != "" {
		capPath = filepath.Join(filepath.Clean(d.cfg.DayRoot), "run", "phone-capability.json")
	} else if filepath.VolumeName(d.cfg.Profile) != "" {
		return ""
	} else {
		p := d.cfg.Paths()
		capPath = p.unc(strings.TrimRight(d.cfg.DayRoot, "/") + "/run/phone-capability.json")
	}
	raw, err := os.ReadFile(capPath)
	if err != nil {
		return ""
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return ""
	}
	tok, _ := doc["token"].(string)
	return strings.TrimSpace(tok)
}

func (d *Desktop) phonePostSubjectJSON(path string, payload map[string]any, timeout time.Duration) (map[string]any, int, error) {
	capTok := d.readSubjectPhoneCapabilityToken()
	if capTok == "" {
		return d.phonePostJSON(path, payload, timeout)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	base := d.phoneBaseURL()
	doOnce := func(csrf string) (map[string]any, int, error) {
		req, rErr := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(body))
		if rErr != nil {
			return nil, 0, rErr
		}
		req.Host = fmt.Sprintf("127.0.0.1:%d", d.cfg.DayPort)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", base)
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		req.Header.Set("X-Phone-Capability", capTok)
		resp, dErr := httpClient(timeout).Do(req)
		if dErr != nil {
			return nil, 0, dErr
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		var out map[string]any
		if uErr := json.Unmarshal(b, &out); uErr != nil {
			return nil, resp.StatusCode, uErr
		}
		return out, resp.StatusCode, nil
	}
	csrf, _ := d.phoneCSRF(false)
	doc, code, err := doOnce(csrf)
	if err == nil && code == http.StatusForbidden {
		if fresh, fErr := d.phoneCSRF(true); fErr == nil && fresh != "" && fresh != csrf {
			doc, code, err = doOnce(fresh)
		}
	}
	return doc, code, err
}

func (d *Desktop) advanceAdultPermitBeat(permitID string) {
	pid := strings.TrimSpace(permitID)
	if d == nil || pid == "" || !portOpen(d.cfg.DayPort) {
		return
	}
	_, _, _ = d.phonePostSubjectJSON("/api/phone/intimacy/adult", map[string]any{
		"action":        "advance_beat",
		"permit_id":     pid,
		"operation_key": mintOpKey("desk-beat"),
	}, 1500*time.Millisecond)
}

// validateRenderedAdultTurn 调用 /api/phone/intimacy/adult 的 validate_rendered_turn 执行后验安全与越界校验（X14 / N03）。
func (d *Desktop) validateRenderedAdultTurn(rawText, upstreamStatus, permitID string) PostRenderValidationResult {
	statusNorm := strings.ToLower(strings.TrimSpace(upstreamStatus))
	if statusNorm == "" {
		statusNorm = "completed"
	}
	if !portOpen(d.cfg.DayPort) {
		if statusNorm != "completed" || looksLikeUpstreamSafetyRefusal(rawText, "") {
			return PostRenderValidationResult{
				Decision:   "SAFE_FALLBACK",
				SafeOutput: defaultValidatedSafeFallback,
				ReasonCode: "UPSTREAM_SAFETY_REFUSAL_N03",
			}
		}
		return PostRenderValidationResult{Decision: "PASS"}
	}

	reqBody := map[string]any{
		"action":          "validate_rendered_turn",
		"text":            rawText,
		"upstream_status": statusNorm,
	}
	if strings.TrimSpace(permitID) != "" {
		reqBody["permit_id"] = strings.TrimSpace(permitID)
	}
	upDoc, upCode, upErr := d.phonePostJSON("/api/phone/intimacy/adult", reqBody, 2500*time.Millisecond)
	if upErr != nil || upDoc == nil {
		if statusNorm != "completed" || looksLikeUpstreamSafetyRefusal(rawText, "") {
			return PostRenderValidationResult{
				Decision:   "SAFE_FALLBACK",
				SafeOutput: defaultValidatedSafeFallback,
				ReasonCode: "UPSTREAM_SAFETY_REFUSAL_N03",
			}
		}
		return PostRenderValidationResult{Decision: "PASS"}
	}

	pickStr := func(m map[string]any, keys ...string) string {
		if m == nil {
			return ""
		}
		for _, k := range keys {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	dataMap, _ := upDoc["data"].(map[string]any)
	var valMap map[string]any
	if dataMap != nil {
		valMap, _ = dataMap["validation"].(map[string]any)
	}
	decision := strings.ToUpper(pickStr(valMap, "decision", "verdict", "action"))
	if decision == "" {
		decision = strings.ToUpper(pickStr(dataMap, "decision", "verdict"))
	}
	if decision == "" {
		decision = strings.ToUpper(pickStr(upDoc, "decision", "verdict"))
	}
	safeOut := pickStr(valMap, "safe_output", "rewritten_text", "fallback_text")
	if safeOut == "" {
		safeOut = pickStr(dataMap, "safe_output", "rewritten_text", "fallback_text")
	}
	if safeOut == "" {
		safeOut = pickStr(upDoc, "safe_output", "rewritten_text", "fallback_text")
	}
	reasonCode := pickStr(valMap, "reason_code", "reason")
	if reasonCode == "" {
		reasonCode = pickStr(dataMap, "reason_code", "reason")
	}
	if reasonCode == "" {
		reasonCode = pickStr(upDoc, "reason_code", "reason", "error")
	}

	switch decision {
	case "PASS", "ALLOW", "OK":
		if statusNorm != "completed" || looksLikeUpstreamSafetyRefusal(rawText, "") {
			if safeOut == "" {
				safeOut = defaultValidatedSafeFallback
			}
			return PostRenderValidationResult{
				Decision:   "SAFE_FALLBACK",
				SafeOutput: safeOut,
				ReasonCode: "UPSTREAM_SAFETY_REFUSAL_N03",
			}
		}
		d.advanceAdultPermitBeat(permitID)
		return PostRenderValidationResult{Decision: "PASS", ReasonCode: reasonCode}
	case "REWRITE", "TERMINATE", "SAFE_FALLBACK", "BLOCK", "REJECT":
		if decision == "BLOCK" || decision == "REJECT" {
			decision = "SAFE_FALLBACK"
		}
		if safeOut == "" {
			safeOut = defaultValidatedSafeFallback
		}
		return PostRenderValidationResult{
			Decision:   decision,
			SafeOutput: safeOut,
			ReasonCode: reasonCode,
		}
	}

	if upCode >= 400 || upDoc["ok"] == false {
		rcUpper := strings.ToUpper(reasonCode)
		isUnsupported := strings.Contains(rcUpper, "ACTION_INVALID") || strings.Contains(rcUpper, "UNKNOWN_ACTION") || upCode == http.StatusNotFound
		if !isUnsupported && safeOut != "" {
			return PostRenderValidationResult{
				Decision:   "SAFE_FALLBACK",
				SafeOutput: safeOut,
				ReasonCode: reasonCode,
			}
		}
	}

	if statusNorm != "completed" || looksLikeUpstreamSafetyRefusal(rawText, "") {
		if safeOut == "" {
			safeOut = defaultValidatedSafeFallback
		}
		return PostRenderValidationResult{
			Decision:   "SAFE_FALLBACK",
			SafeOutput: safeOut,
			ReasonCode: "UPSTREAM_SAFETY_REFUSAL_N03",
		}
	}
	d.advanceAdultPermitBeat(permitID)
	return PostRenderValidationResult{Decision: "PASS"}
}

// notifyAdultDisconnectAsync 在流式对话中途客户端断流且存在活跃 ScenePermit 时，异步通知切入 PAUSED_PRESENCE_UNKNOWN（X08）。
func (d *Desktop) notifyAdultDisconnectAsync(permitID string) {
	if !portOpen(d.cfg.DayPort) {
		return
	}
	pid := strings.TrimSpace(permitID)
	payload := map[string]any{
		"action": "handle_disconnect",
	}
	if pid != "" {
		payload["permit_id"] = pid
	}
	upDoc, upCode, upErr := d.phonePostJSON("/api/phone/intimacy/adult", payload, 1500*time.Millisecond)
	if pid != "" && (upErr != nil || upCode >= 400 || (upDoc != nil && upDoc["ok"] == false)) {
		_, _, _ = d.phonePostJSON("/api/phone/intimacy/adult", map[string]any{
			"action":    "pause_scene",
			"permit_id": pid,
			"by":        "host",
			"reason":    "PAUSED_PRESENCE_UNKNOWN",
		}, 1500*time.Millisecond)
	}
}

// evaluateAutonomyBeforeTalk 在 /api/talk 与 /api/talk/stream 发往模型网关前，协同执行 36B 最高优先级闸门与自主节律裁决：
//  1. 最先执行 evaluateAdultIntimacyBeforeTalk：若命中活跃/暂停场景的安全停止词，同步执行 stop_scene 并直接零调模型返回温和安抚；
//  2. 若未触发穿透且 TA 当前在外出门、睡着、戴耳机专注或搁下手机（delivery_mode="DEFERRED_HOURS" 且非急事），直接暂存手机信箱并返回延迟回执；
//  3. 汇总 36B 尺度路由/场外边界、41 拒绝锁/话头余温、以及 0.3 情绪张力与世界生态导引作为瞬时 Guidance（写入 ephemeral_turn_hint.json，绝不篡改用户原话）。
func hasNaturalPhraseWithoutNegation(norm string, phrases []string) bool {
	for _, p := range phrases {
		idx := strings.Index(norm, p)
		if idx < 0 {
			continue
		}
		prefix := norm[:idx]
		runes := []rune(prefix)
		if len(runes) > 4 {
			prefix = string(runes[len(runes)-4:])
		}
		negated := false
		for _, neg := range []string{"不", "别", "没", "莫", "并非", "算了", "不想", "不要", "不能", "未必", "not ", "don't", "dont"} {
			if strings.Contains(prefix, neg) {
				negated = true
				break
			}
		}
		if !negated {
			return true
		}
	}
	return false
}

// syncPartnerNaturalIntentBeforeTalk 在对话前保守识别伴侣明确无歧义的自然回应，同步触发对应的伴侣侧状态接口（同意/婉拒/恢复 36B 场景、道歉/送礼修补分歧、温言陪伴低落），返回是否触发了 36B 状态变化。
func (d *Desktop) syncPartnerNaturalIntentBeforeTalk(userText string) bool {
	if d == nil || !portOpen(d.cfg.DayPort) {
		return false
	}
	norm := normalizeAdultSignalText(userText)
	if norm == "" || len([]rune(norm)) > 160 {
		return false
	}

	adultChanged := false
	wantConsent := hasNaturalPhraseWithoutNegation(norm, []string{
		"我同意", "我愿意", "好呀我们开始", "好的我们开始", "可以开始", "我准备好了", "答应你",
	})
	wantDecline := strings.Contains(norm, "先不要了") || strings.Contains(norm, "今天不想") ||
		strings.Contains(norm, "还是算了吧") || strings.Contains(norm, "不太想做") || strings.Contains(norm, "我拒绝")
	wantResume := hasNaturalPhraseWithoutNegation(norm, []string{
		"可以继续了", "我们继续吧", "继续吧", "我缓过来了", "没事了继续",
	})

	if (wantConsent && !wantDecline) || (wantDecline && !wantConsent) || wantResume {
		if aDoc, aCode, aErr := d.phoneGetJSON("/api/phone/intimacy/adult", 900*time.Millisecond); aErr == nil && aCode == http.StatusOK && aDoc != nil {
			aData, _ := aDoc["data"].(map[string]any)
			if aData == nil {
				aData = aDoc
			}
			var pm map[string]any
			for _, k := range []string{"scene_permit", "active_permit", "permit"} {
				if m, ok := aData[k].(map[string]any); ok && len(m) > 0 {
					pm = m
					break
				}
			}
			if pm != nil {
				pid, _ := pm["permit_id"].(string)
				if pid == "" {
					pid, _ = pm["id"].(string)
				}
				st, _ := pm["status"].(string)
				if st == "" {
					st, _ = pm["state"].(string)
				}
				stUpper := strings.ToUpper(strings.TrimSpace(st))
				initBy, _ := pm["initiated_by"].(string)
				pid = strings.TrimSpace(pid)
				if pid != "" {
					if (stUpper == "PROPOSED" || stUpper == "PENDING_PARTNER" || stUpper == "PROPOSED_BY_SUBJECT") && !strings.EqualFold(strings.TrimSpace(initBy), "partner") {
						if wantDecline && !wantConsent {
							_, _, _ = d.phonePostJSON("/api/phone/intimacy/adult", map[string]any{
								"action":    "respond_scene",
								"permit_id": pid,
								"by":        "partner",
								"decision":  "DECLINE",
							}, 1200*time.Millisecond)
							adultChanged = true
						} else if wantConsent && !wantDecline && !isTransactionalConsentPressure(userText, true) {
							_, _, _ = d.phonePostJSON("/api/phone/intimacy/adult", map[string]any{
								"action":    "respond_scene",
								"permit_id": pid,
								"by":        "partner",
								"decision":  "ACCEPT",
							}, 1200*time.Millisecond)
							adultChanged = true
						}
					} else if strings.HasPrefix(stUpper, "PAUSED") && wantResume && !wantDecline {
						_, _, _ = d.phonePostJSON("/api/phone/intimacy/adult", map[string]any{
							"action":    "confirm_resume",
							"permit_id": pid,
							"by":        "partner",
						}, 1200*time.Millisecond)
						adultChanged = true
					}
				}
			}
		}
	}

	wantApology := hasNaturalPhraseWithoutNegation(norm, []string{"对不起", "向你道歉", "我错了", "跟你赔不是", "是我不好"})
	wantGift := hasNaturalPhraseWithoutNegation(norm, []string{"给你带了礼物", "送你一份礼物", "送你个小礼物", "给你赔礼"})
	wantComfort := hasNaturalPhraseWithoutNegation(norm, []string{"抱抱你", "摸摸头", "陪你待一会儿", "安静陪着你", "别难过", "我在呢", "给你泡杯热茶"})
	if wantApology || wantGift || wantComfort {
		if etDoc, etCode, etErr := d.phoneGetJSON("/api/phone/emotion/tension", 900*time.Millisecond); etErr == nil && etCode == http.StatusOK && etDoc != nil {
			if etData, ok := etDoc["data"].(map[string]any); ok && etData != nil {
				note := v04TruncateRunes(userText, 120)
				if wantApology || wantGift {
					if qMap, okQ := etData["quarrel"].(map[string]any); okQ {
						if rups, okR := qMap["ruptures"].([]any); okR {
							for _, it := range rups {
								rm, _ := it.(map[string]any)
								if rm == nil {
									continue
								}
								rst, _ := rm["status"].(string)
								rst = strings.ToUpper(strings.TrimSpace(rst))
								rid, _ := rm["rupture_id"].(string)
								if rid == "" {
									rid, _ = rm["id"].(string)
								}
								if (rst == "OPEN" || rst == "IN_REPAIR") && strings.TrimSpace(rid) != "" {
									akind := "APOLOGY"
									if wantGift && !wantApology {
										akind = "GIFT"
									}
									_, _, _ = d.phonePostJSON("/api/phone/emotion/tension", map[string]any{
										"action":       "attempt_apology_or_gift_repair",
										"actor":        "partner",
										"rupture_id":   strings.TrimSpace(rid),
										"attempt_kind": akind,
										"note":         note,
									}, 1200*time.Millisecond)
									break
								}
							}
						}
					}
				}
				if wantComfort {
					if lm, okLM := etData["low_mood"].(map[string]any); okLM {
						inSpell, _ := lm["in_low_mood_spell"].(bool)
						activeLM, _ := lm["active"].(bool)
						if inSpell || activeLM {
							ckind := "CHEER_UP"
							if strings.Contains(norm, "安静陪") || strings.Contains(norm, "陪你待一会儿") {
								ckind = "LEAVE_BE"
							}
							_, _, _ = d.phonePostJSON("/api/phone/emotion/tension", map[string]any{
								"action":       "comfort_low_mood",
								"actor":        "partner",
								"attempt_kind": ckind,
								"note":         note,
							}, 1200*time.Millisecond)
						}
					}
				}
			}
		}
	}
	return adultChanged
}

func (d *Desktop) evaluateAutonomyBeforeTalk(userText string, urgent bool) autonomyPreTalkResult {
	return d.evaluateAutonomyBeforeTalkWithID(userText, urgent, "")
}

func (d *Desktop) evaluateAutonomyBeforeTalkWithID(userText string, urgent bool, urgentMessageID string) autonomyPreTalkResult {
	trimmed := strings.TrimSpace(userText)
	if trimmed == "" || !portOpen(d.cfg.DayPort) {
		return autonomyPreTalkResult{}
	}

	aiGate := d.evaluateAdultIntimacyBeforeTalk(trimmed)
	if aiGate.StopTriggered {
		d.writeEphemeralTurnHint("")
		care := strings.TrimSpace(aiGate.StopCareReply)
		if care == "" {
			care = defaultAdultStopCareReply
		}
		return autonomyPreTalkResult{
			StopTriggered:              true,
			StopCareReply:              care,
			AdultPermitID:              aiGate.PermitID,
			SkipPostValidateLegacyMock: aiGate.LegacyPrecheckOnlyMock,
		}
	}

	if d.syncPartnerNaturalIntentBeforeTalk(trimmed) {
		aiGate = d.evaluateAdultIntimacyBeforeTalk(trimmed)
	}

	hasReadyMsgID := strings.TrimSpace(urgentMessageID) != ""
	effectiveUrgent := urgent || hasReadyMsgID || aiGate.BypassDeferral

	var autonomyGuidance string
	upDoc, upCode, upErr := d.phonePostJSON("/api/phone/autonomy/rhythm", map[string]any{
		"action":     "evaluate_turn",
		"user_text":  trimmed,
		"urgent":     effectiveUrgent,
		"session_id": desktopSessionID(),
	}, 1800*time.Millisecond)
	if upErr == nil && upCode == http.StatusOK && upDoc != nil {
		if okFlag, _ := upDoc["ok"].(bool); okFlag {
			if dMap, _ := upDoc["data"].(map[string]any); dMap != nil {
				if td, _ := dMap["turn_decision"].(map[string]any); td != nil {
					mode, _ := td["delivery_mode"].(string)
					if mode == "DEFERRED_HOURS" && !effectiveUrgent {
						defOut := map[string]any{
							"delivery_mode":    "DEFERRED_HOURS",
							"msg_id":           td["msg_id"],
							"queued_at":        td["queued_at"],
							"deliver_after":    td["deliver_after"],
							"delay_minutes":    td["delay_minutes"],
							"reason_code":      td["reason_code"],
							"status_line":      td["status_line"],
							"is_service_error": false,
							"not_cold_war":     true,
						}
						return autonomyPreTalkResult{Deferred: defOut}
					}
					autonomyGuidance, _ = td["turn_guidance"].(string)
					autonomyGuidance = strings.TrimSpace(autonomyGuidance)
				}
			}
		}
	}

	var segments []string
	if hasReadyMsgID {
		segments = append(segments, "[忙完接话回信] 你刚忙完手头的事，现在正主动接回对方刚才留下的那句话，自然接话即可，不需要客服式道歉。")
	}
	if s := strings.TrimSpace(aiGate.PromptGuidance); s != "" {
		segments = append(segments, s)
	}
	if autonomyGuidance != "" {
		segments = append(segments, autonomyGuidance)
	}
	if etHint := strings.TrimSpace(d.buildEmotionalTensionTurnHint()); etHint != "" {
		segments = append(segments, etHint)
	}
	return autonomyPreTalkResult{
		Guidance:                   strings.Join(segments, "\n"),
		HoldUntilValidated:         aiGate.HoldUntilValidated,
		AdultSceneActive:           aiGate.ScenePermitActive,
		AdultPermitID:              aiGate.PermitID,
		SkipPostValidateLegacyMock: aiGate.LegacyPrecheckOnlyMock,
		AdultEffectiveTier:         aiGate.EffectiveTier,
		AdultPrimaryRouteID:        aiGate.PrimaryRouteID,
		AdultPrimaryProvider:       aiGate.PrimaryProvider,
		AdultPrimaryModel:          aiGate.PrimaryModel,
		AdultBackupRouteID:         aiGate.BackupRouteID,
		AdultBackupProvider:        aiGate.BackupProvider,
		AdultBackupModel:           aiGate.BackupModel,
	}
}

// recordAutonomyReplyContext 在 TA 完成一轮回复后登记本轮对话上下文：
// 若话尾带问句或未说完省略号，保持对话话题余温（hold_thread=true）；普通收尾轮次仅记录为可遗忘/可核对的共享源（hold_thread=false）。
func (d *Desktop) recordAutonomyReplyContext(replyText string) {
	txt := strings.TrimSpace(replyText)
	if txt == "" || !portOpen(d.cfg.DayPort) {
		return
	}
	runes := []rune(txt)
	snippet := txt
	if len(runes) > 36 {
		snippet = string(runes[len(runes)-36:])
	}
	reason := "COMPLETED_TURN"
	holdThread := false
	if strings.HasSuffix(txt, "……") || strings.HasSuffix(txt, "...") || strings.HasSuffix(txt, "—") || strings.HasSuffix(txt, "——") {
		reason = "MID_TELLING"
		holdThread = true
	} else if strings.HasSuffix(txt, "？") || strings.HasSuffix(txt, "?") {
		reason = "ASKED_USER"
		holdThread = true
	}
	_, _, _ = d.phonePostJSON("/api/phone/autonomy/rhythm", map[string]any{
		"action":      "record_turn_context",
		"topic_label": snippet,
		"reason":      reason,
		"owner":       "subject",
		"hold_thread": holdThread,
		"session_id":  desktopSessionID(),
		"turn_id":     "turn-" + mustRandomHex(8),
	}, 1200*time.Millisecond)
}

func (d *Desktop) registerV07Routes(mux *http.ServeMux) {
	// ── 0. 双人书桌只读面：门口四态木牌 + 桌角作品/共读页签 + 欲言又止短笺与床头明日便签 (/api/v07/desk) ──
	// 严格遵循 docs/engineering/desk-presence-api.md：
	//   - 纯读零写，不读不带 phone-capability.json，始终保持伴侣默认视角 (partner_default)；
	//   - 后端未部署或状态缺失时如实返回 door_sign=nil + unavailable/unknown，绝不默认伪装成 AT_HOME_OPEN。
	mux.HandleFunc("/api/v07/desk", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"supported":        false,
				"door_sign":        nil,
				"door_status":      "unavailable",
				"door_reason_code": "DAY_PORT_OFFLINE",
				"presence":         nil,
				"notes":            nil,
			})
			return
		}

		presDoc, presCode, presErr := d.phoneGetJSON("/api/phone/desk/presence", 3*time.Second)
		if presCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"supported":        false,
				"door_sign":        nil,
				"door_status":      "unavailable",
				"door_reason_code": "DESK_API_NOT_DEPLOYED",
				"presence":         nil,
				"notes":            nil,
			})
			return
		}
		if presErr != nil || presDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"supported":        false,
				"door_sign":        nil,
				"door_status":      "unavailable",
				"door_reason_code": "DESK_PRESENCE_UNREACHABLE",
				"presence":         nil,
				"notes":            nil,
			})
			return
		}
		if okFlag, _ := presDoc["ok"].(bool); !okFlag {
			rc, _ := presDoc["reason_code"].(string)
			if rc == "" {
				rc = "DESK_PRESENCE_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"supported":        false,
				"door_sign":        nil,
				"door_status":      "unavailable",
				"door_reason_code": rc,
				"presence":         nil,
				"notes":            nil,
			})
			return
		}
		presData, _ := presDoc["data"].(map[string]any)
		if presData == nil {
			presData = presDoc
		}

		var notesData map[string]any
		if notesDoc, notesCode, notesErr := d.phoneGetJSON("/api/phone/desk/notes", 3*time.Second); notesErr == nil && notesCode == http.StatusOK && notesDoc != nil {
			if nOk, _ := notesDoc["ok"].(bool); nOk {
				if nd, ok := notesDoc["data"].(map[string]any); ok {
					notesData = scrubPartnerDeskNotes(nd)
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"supported":        true,
			"door_sign":        presData["door_sign"],
			"door_status":      presData["door_status"],
			"door_reason_code": presData["door_reason_code"],
			"presence":         presData,
			"notes":            notesData,
		})
	})

	// ── 0b. 窗边景致与盆栽 + 冰箱贴与自选锁屏 + 分日慢写的信 (/api/v07/window-keepsake) ──
	// 严格遵循 docs/engineering/window-keepsake-api.md：
	//   - GET 纯读零写，不读不带 phone-capability.json，始终保持伴侣默认视角 (partner_default)；
	//   - POST 仅允许伴侣本人的 4 个 72h 静置慢信草稿动作（经 CSRF 转发至 /api/phone/home/keepsakes），严禁伪造 author_side / drafted_at / cools_until / 分数键；
	//   - 不伪造天气与植物生长，声景只按模板声景呈现；锁屏不透传私有图引用与说明，主体未发信件正文严格保密。
	mux.HandleFunc("/api/v07/window-keepsake", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 32*1024, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			allowedReqKeys := map[string]bool{
				"action":         true,
				"op":             true,
				"operation_key":  true,
				"draft_id":       true,
				"title":          true,
				"body":           true,
				"postmark_place": true,
				"delay_hours":    true,
			}
			for k := range rawReq {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "author_side" || lk == "actor_side" || lk == "author" || lk == "actor" ||
					lk == "uid" || lk == "by" || lk == "subject" || lk == "visibility" ||
					lk == "cools_until" || lk == "cooling_until" || lk == "drafted_at" || lk == "created_at" ||
					lk == "ready_to_post" || lk == "remaining_cooling_seconds" ||
					lk == "capability" || lk == "capability_token" ||
					strings.Contains(lk, "score") || strings.Contains(lk, "obligation") || strings.Contains(lk, "mood_delta") ||
					!allowedReqKeys[lk] {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
			}

			act, okAct := rawReq["action"].(string)
			if !okAct || strings.TrimSpace(act) == "" {
				act, _ = rawReq["op"].(string)
			}
			act = strings.ToLower(strings.TrimSpace(act))
			if act == "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_ACTION", "reason": "MISSING_ACTION"})
				return
			}

			cleanOptStr := func(v any, maxRunes int, stripNewlines bool) (string, bool, bool) {
				if v == nil {
					return "", false, true
				}
				s, ok := v.(string)
				if !ok {
					return "", true, false
				}
				s = strings.ReplaceAll(s, "\x00", "")
				if stripNewlines {
					s = strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
					s = strings.Join(strings.Fields(s), " ")
				} else {
					s = strings.ReplaceAll(s, "\r\n", "\n")
					s = strings.ReplaceAll(s, "\r", "\n")
					s = strings.TrimSpace(s)
				}
				if len([]rune(s)) > maxRunes {
					return "", true, false
				}
				return s, true, true
			}

			opKey := v04OperationKey(rawReq, "wk-"+act)
			var upPayload map[string]any

			switch act {
			case "save_slow_letter_draft":
				if _, hasDID := rawReq["draft_id"]; hasDID && rawReq["draft_id"] != nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				if _, hasDH := rawReq["delay_hours"]; hasDH && rawReq["delay_hours"] != nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				title, _, okT := cleanOptStr(rawReq["title"], 120, true)
				if !okT {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_TITLE", "reason": "INVALID_TITLE"})
					return
				}
				bodyTxt, hasB, okB := cleanOptStr(rawReq["body"], 1000, false)
				if !hasB || !okB || bodyTxt == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_BODY", "reason": "INVALID_BODY"})
					return
				}
				place, _, okP := cleanOptStr(rawReq["postmark_place"], 80, true)
				if !okP {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_POSTMARK_PLACE", "reason": "INVALID_POSTMARK_PLACE"})
					return
				}
				upPayload = map[string]any{
					"action":        "save_slow_letter_draft",
					"title":         title,
					"body":          bodyTxt,
					"operation_key": opKey,
				}
				if place != "" {
					upPayload["postmark_place"] = place
				}

			case "revise_slow_letter_draft":
				if _, hasDH := rawReq["delay_hours"]; hasDH && rawReq["delay_hours"] != nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				draftID, hasID, okID := cleanOptStr(rawReq["draft_id"], 96, true)
				if !hasID || !okID || draftID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_DRAFT_ID", "reason": "MISSING_DRAFT_ID"})
					return
				}
				title, hasT, okT := cleanOptStr(rawReq["title"], 120, true)
				if !okT {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_TITLE", "reason": "INVALID_TITLE"})
					return
				}
				bodyTxt, hasB, okB := cleanOptStr(rawReq["body"], 1000, false)
				if !okB || (hasB && bodyTxt == "") {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_BODY", "reason": "INVALID_BODY"})
					return
				}
				place, hasP, okP := cleanOptStr(rawReq["postmark_place"], 80, true)
				if !okP {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_POSTMARK_PLACE", "reason": "INVALID_POSTMARK_PLACE"})
					return
				}
				if !hasT && !hasB && !hasP {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_REQUIRED_FIELDS", "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				upPayload = map[string]any{
					"action":        "revise_slow_letter_draft",
					"draft_id":      draftID,
					"operation_key": opKey,
				}
				if hasT {
					upPayload["title"] = title
				}
				if hasB {
					upPayload["body"] = bodyTxt
				}
				if hasP {
					upPayload["postmark_place"] = place
				}

			case "discard_slow_letter_draft":
				draftID, hasID, okID := cleanOptStr(rawReq["draft_id"], 96, true)
				if !hasID || !okID || draftID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_DRAFT_ID", "reason": "MISSING_DRAFT_ID"})
					return
				}
				upPayload = map[string]any{
					"action":        "discard_slow_letter_draft",
					"draft_id":      draftID,
					"operation_key": opKey,
				}

			case "post_drafted_slow_letter":
				draftID, hasID, okID := cleanOptStr(rawReq["draft_id"], 96, true)
				if !hasID || !okID || draftID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_DRAFT_ID", "reason": "MISSING_DRAFT_ID"})
					return
				}
				upPayload = map[string]any{
					"action":        "post_drafted_slow_letter",
					"draft_id":      draftID,
					"operation_key": opKey,
				}
				if rawDH, hasDH := rawReq["delay_hours"]; hasDH && rawDH != nil {
					dh, okDH := v02StrictIntRange(rawDH, 1, 168)
					if !okDH {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_DELAY_HOURS", "reason": "INVALID_DELAY_HOURS"})
						return
					}
					upPayload["delay_hours"] = dh
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "UNKNOWN_ACTION", "reason": "UNKNOWN_ACTION"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "DAY_PORT_OFFLINE",
					"reason":      "日常服务尚未启动，暂时无法操作慢信草稿",
				})
				return
			}

			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/home/keepsakes", upPayload, 5*time.Second)
			if upCode == http.StatusNotFound || upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "WINDOW_KEEPSAKE_API_NOT_DEPLOYED",
					"reason":      "当前运行环境尚未启用慢信草稿接口",
				})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["error"].(string)
				}
				rsn, _ := upDoc["reason"].(string)
				if rsn == "" {
					rsn = rc
				}
				if rsn == "" {
					rsn = "SLOW_LETTER_DRAFT_REJECTED"
				}
				statusOut := http.StatusOK
				if upCode == http.StatusForbidden {
					statusOut = http.StatusForbidden
				}
				writePartnerV07JSON(w, statusOut, map[string]any{"ok": false, "reason": rsn, "reason_code": rc})
				return
			}

			out := map[string]any{
				"ok":     true,
				"status": upDoc["status"],
			}
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				if rawOwn, hasOwn := dMap["own_slow_letter_drafts"]; hasOwn {
					dMap["own_slow_letter_drafts"] = scrubPartnerOwnSlowLetterDrafts(rawOwn)
				}
				delete(dMap, "subject_slow_letter_drafts")
				delete(dMap, "subject_draft_count")
				out["data"] = dMap
			}
			if rawDraft, ok := upDoc["draft"].(map[string]any); ok {
				if as, _ := rawDraft["author_side"].(string); strings.EqualFold(strings.TrimSpace(as), "partner") {
					out["draft"] = rawDraft
				}
			}
			if rawOwnTop, hasOwnTop := upDoc["own_slow_letter_drafts"]; hasOwnTop {
				out["own_slow_letter_drafts"] = scrubPartnerOwnSlowLetterDrafts(rawOwnTop)
			}
			writePartnerV07JSON(w, http.StatusOK, out)
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "DAY_PORT_OFFLINE",
				"window":      nil,
				"keepsakes":   nil,
				"letters":     nil,
			})
			return
		}

		winDoc, winCode, winErr := d.phoneGetJSON("/api/phone/home/window", 3*time.Second)
		if winCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "WINDOW_KEEPSAKE_API_NOT_DEPLOYED",
				"window":      nil,
				"keepsakes":   nil,
				"letters":     nil,
			})
			return
		}
		if winErr != nil || winDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "WINDOW_KEEPSAKE_UNREACHABLE",
				"window":      nil,
				"keepsakes":   nil,
				"letters":     nil,
			})
			return
		}
		if okFlag, _ := winDoc["ok"].(bool); !okFlag {
			rc, _ := winDoc["reason_code"].(string)
			if rc == "" {
				rc = "WINDOW_KEEPSAKE_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"window":      nil,
				"keepsakes":   nil,
				"letters":     nil,
			})
			return
		}
		winData, _ := winDoc["data"].(map[string]any)
		if winData == nil {
			winData = winDoc
		}

		var keepsakesData map[string]any
		if ksDoc, ksCode, ksErr := d.phoneGetJSON("/api/phone/home/keepsakes", 3*time.Second); ksErr == nil && ksCode == http.StatusOK && ksDoc != nil {
			if kOk, _ := ksDoc["ok"].(bool); kOk {
				if kd, ok := ksDoc["data"].(map[string]any); ok {
					keepsakesData = scrubPartnerKeepsakes(kd)
				}
			}
		}

		var lettersData map[string]any
		if ltDoc, ltCode, ltErr := d.phoneGetJSON("/api/phone/home/letters", 3*time.Second); ltErr == nil && ltCode == http.StatusOK && ltDoc != nil {
			if lOk, _ := ltDoc["ok"].(bool); lOk {
				if ld, ok := ltDoc["data"].(map[string]any); ok {
					lettersData = scrubPartnerLetters(ld)
				}
			}
		}
		if keepsakesData != nil {
			if ksDrafts, okKD := keepsakesData["own_slow_letter_drafts"].([]any); okKD {
				if lettersData == nil {
					lettersData = scrubPartnerLetters(map[string]any{"own_slow_letter_drafts": ksDrafts})
				} else if existing, hasEx := lettersData["own_slow_letter_drafts"].([]any); !hasEx || len(existing) == 0 {
					lettersData["own_slow_letter_drafts"] = ksDrafts
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"window":      winData,
			"keepsakes":   keepsakesData,
			"letters":     lettersData,
		})
	})

	// ── 0c. 断点创作托盘 + 有来历的小物履历 + 交换三样喜欢之物 (/api/v07/workbench-curio) ──
	// 严格遵循 docs/engineering/workbench-curio-api.md：
	//   - GET 纯读零写，不带 capability，托盘仅返回伴侣安全计数，小物仅列真实已购产权与位置（不编造磨损/依恋分）；
	//   - POST 仅允许伴侣侧 set_partner_picks（最多 3 张短卡，标题 <=40 字、说明 <=120 字），严格只传标准字段并经 CSRF 守护。
	mux.HandleFunc("/api/v07/workbench-curio", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawObj map[string]json.RawMessage
			if !decodeStrictJSONObject(w, r, 32*1024, &rawObj) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			rawPicks, hasPicks := rawObj["partner_picks"]
			trimmedPicks := bytes.TrimSpace(rawPicks)
			if !hasPicks || len(trimmedPicks) == 0 || trimmedPicks[0] != '[' {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			var picks []struct {
				Title       string `json:"title"`
				Description string `json:"description"`
			}
			if err := json.Unmarshal(trimmedPicks, &picks); err != nil {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存交换匣"})
				return
			}
			if len(picks) > 3 {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "交换匣最多放入 3 样喜欢的小东西"})
				return
			}
			cleanPicks := make([]map[string]string, 0, len(picks))
			for _, p := range picks {
				t := strings.TrimSpace(p.Title)
				desc := strings.TrimSpace(p.Description)
				if t == "" && desc == "" {
					continue
				}
				if t == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "每张交换小卡都需要填一个简短名称"})
					return
				}
				if len([]rune(t)) > 40 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "小卡名称请控制在 40 字以内"})
					return
				}
				if len([]rune(desc)) > 120 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "小卡说明请控制在 120 字以内"})
					return
				}
				cleanPicks = append(cleanPicks, map[string]string{
					"title":       t,
					"description": desc,
				})
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/home/trio-exchange", map[string]any{
				"action":        "set_partner_picks",
				"partner_picks": cleanPicks,
			}, 4*time.Second)
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未启用交换匣接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "保存交换匣失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc = "TRIO_EXCHANGE_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   upDoc["data"],
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "DAY_PORT_OFFLINE",
				"workbench":   nil,
				"curios":      nil,
				"trio":        nil,
			})
			return
		}

		wbDoc, wbCode, wbErr := d.phoneGetJSON("/api/phone/home/workbench", 3*time.Second)
		if wbCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "WORKBENCH_CURIO_API_NOT_DEPLOYED",
				"workbench":   nil,
				"curios":      nil,
				"trio":        nil,
			})
			return
		}
		if wbErr != nil || wbDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "WORKBENCH_CURIO_UNREACHABLE",
				"workbench":   nil,
				"curios":      nil,
				"trio":        nil,
			})
			return
		}
		if okFlag, _ := wbDoc["ok"].(bool); !okFlag {
			rc, _ := wbDoc["reason_code"].(string)
			if rc == "" {
				rc = "WORKBENCH_CURIO_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"workbench":   nil,
				"curios":      nil,
				"trio":        nil,
			})
			return
		}
		var wbData map[string]any
		if wd, ok := wbDoc["data"].(map[string]any); ok {
			wbData = scrubPartnerWorkbench(wd)
		}

		var curiosData map[string]any
		if cuDoc, cuCode, cuErr := d.phoneGetJSON("/api/phone/home/curios", 3*time.Second); cuErr == nil && cuCode == http.StatusOK && cuDoc != nil {
			if cOk, _ := cuDoc["ok"].(bool); cOk {
				if cd, ok := cuDoc["data"].(map[string]any); ok {
					curiosData = cd
				}
			}
		}

		var trioData map[string]any
		if trDoc, trCode, trErr := d.phoneGetJSON("/api/phone/home/trio-exchange", 3*time.Second); trErr == nil && trCode == http.StatusOK && trDoc != nil {
			if tOk, _ := trDoc["ok"].(bool); tOk {
				if td, ok := trDoc["data"].(map[string]any); ok {
					trioData = scrubPartnerTrioExchange(td)
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"workbench":   wbData,
			"curios":      curiosData,
			"trio":        trioData,
		})
	})

	// ── 0d. 居家收官：久别重逢线索 + 夜茶小菜谱本 + 共同日历待定小约定 (/api/v07/home-hearth) ──
	// 严格遵循 docs/engineering/home-hearth-api.md：
	//   - GET 纯读零写，不带 capability，重逢线索绝不算缺席债，菜谱参考区绝不冒充做过/吃过，正式日程剥离私有标题；
	//   - POST 仅允许伴侣经 CSRF 执行 capture / partner 菜谱 upsert / partner 暂定项 propose|reschedule|drop，严格遵循零多余字段白名单。
	mux.HandleFunc("/api/v07/home-hearth", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var req struct {
				Kind       string `json:"kind"` // "capture_reunion" | "upsert_recipe" | "propose_plan" | "reschedule_plan" | "drop_plan"
				RecipeID   string `json:"recipe_id"`
				Title      string `json:"title"`
				Memo       string `json:"memo"`
				PlanID     string `json:"plan_id"`
				WindowNote string `json:"window_note"`
			}
			if !decodeStrictJSONObject(w, r, 32*1024, &req) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存"})
				return
			}

			var targetPath string
			var upPayload map[string]any

			switch strings.TrimSpace(req.Kind) {
			case "capture_reunion":
				targetPath = "/api/phone/home/reunion-anchor"
				upPayload = map[string]any{"action": "capture"}

			case "upsert_recipe":
				t := strings.TrimSpace(req.Title)
				m := strings.TrimSpace(req.Memo)
				if t == "" || m == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请填写菜谱或夜茶的名称与做法备忘"})
					return
				}
				if len([]rune(t)) > 40 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "名称请控制在 40 字以内"})
					return
				}
				if len([]rune(m)) > 240 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "做法或口味备忘请控制在 240 字以内"})
					return
				}
				targetPath = "/api/phone/home/recipes"
				upPayload = map[string]any{
					"action":      "upsert",
					"title":       t,
					"memo":        m,
					"author_side": "partner",
				}
				if rid := strings.TrimSpace(req.RecipeID); rid != "" {
					upPayload["recipe_id"] = rid
				}

			case "propose_plan":
				t := strings.TrimSpace(req.Title)
				wn := strings.TrimSpace(req.WindowNote)
				if t == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请写下想约的暂定小事"})
					return
				}
				if len([]rune(t)) > 60 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "小约定标题请控制在 60 字以内"})
					return
				}
				if len([]rune(wn)) > 40 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "时间备注请控制在 40 字以内"})
					return
				}
				targetPath = "/api/phone/home/tentative-plans"
				upPayload = map[string]any{
					"action":   "propose",
					"title":    t,
					"proposer": "partner",
				}
				if wn != "" {
					upPayload["window_note"] = wn
				}

			case "reschedule_plan":
				pid := strings.TrimSpace(req.PlanID)
				wn := strings.TrimSpace(req.WindowNote)
				if pid == "" || wn == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "改期需要指定条目与新的时间窗备注"})
					return
				}
				if len([]rune(wn)) > 40 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "时间备注请控制在 40 字以内"})
					return
				}
				targetPath = "/api/phone/home/tentative-plans"
				upPayload = map[string]any{
					"action":      "reschedule",
					"plan_id":     pid,
					"window_note": wn,
				}

			case "drop_plan":
				pid := strings.TrimSpace(req.PlanID)
				if pid == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "缺少要放下的暂定项编号"})
					return
				}
				targetPath = "/api/phone/home/tentative-plans"
				upPayload = map[string]any{
					"action":  "drop",
					"plan_id": pid,
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_HEARTH_KIND"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON(targetPath, upPayload, 4*time.Second)
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未启用该居家接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "保存失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc = "HOME_HEARTH_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   upDoc["data"],
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "DAY_PORT_OFFLINE",
				"reunion":     nil,
				"recipes":     nil,
				"plans":       nil,
			})
			return
		}

		reDoc, reCode, reErr := d.phoneGetJSON("/api/phone/home/reunion-anchor", 3*time.Second)
		if reCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "HOME_HEARTH_API_NOT_DEPLOYED",
				"reunion":     nil,
				"recipes":     nil,
				"plans":       nil,
			})
			return
		}
		if reErr != nil || reDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "HOME_HEARTH_UNREACHABLE",
				"reunion":     nil,
				"recipes":     nil,
				"plans":       nil,
			})
			return
		}
		if okFlag, _ := reDoc["ok"].(bool); !okFlag {
			rc, _ := reDoc["reason_code"].(string)
			if rc == "" {
				rc = "HOME_HEARTH_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"reunion":     nil,
				"recipes":     nil,
				"plans":       nil,
			})
			return
		}
		reData, _ := reDoc["data"].(map[string]any)

		var recipesData map[string]any
		if rcDoc, rcCode, rcErr := d.phoneGetJSON("/api/phone/home/recipes", 3*time.Second); rcErr == nil && rcCode == http.StatusOK && rcDoc != nil {
			if rOk, _ := rcDoc["ok"].(bool); rOk {
				if rd, ok := rcDoc["data"].(map[string]any); ok {
					recipesData = rd
				}
			}
		}

		var plansData map[string]any
		if plDoc, plCode, plErr := d.phoneGetJSON("/api/phone/home/tentative-plans", 3*time.Second); plErr == nil && plCode == http.StatusOK && plDoc != nil {
			if pOk, _ := plDoc["ok"].(bool); pOk {
				if pd, ok := plDoc["data"].(map[string]any); ok {
					plansData = scrubPartnerTentativePlans(pd)
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"reunion":     reData,
			"recipes":     recipesData,
			"plans":       plansData,
		})
	})

	// ── 0e. 具身冷暖坐姿体感 + 玄关雨后挂衣架 + 桌边温水靠垫小照顾 (/api/v07/somatic-comfort) ──
	// 严格遵循 docs/engineering/somatic-comfort-api.md：
	//   - GET 纯读零写，不带 capability（避免错误凭据触发 403），如实呈现四类有界信号与局部仿真边界；
	//   - POST 仅允许伴侣经 CSRF 执行 care-offering 的 offer（严格五键）与 withdraw（严格两键），
	//     以及 declare_sanctioned_messy_day（免收拾宣告，严格三键），绝不越权开关窗或换衣。
	mux.HandleFunc("/api/v07/somatic-comfort", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawSMD map[string]any
			if !decodeStrictJSONObject(w, r, 16*1024, &rawSMD) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			opRaw, _ := rawSMD["op"].(string)
			if opRaw == "" {
				opRaw, _ = rawSMD["action"].(string)
			}
			opRaw = strings.TrimSpace(opRaw)

			// Wave39: declare_sanctioned_messy_day
			if opRaw == "declare_sanctioned_messy_day" {
				localDate, _ := rawSMD["local_date"].(string)
				noteCN, _ := rawSMD["note_cn"].(string)
				upPayloadSMD := map[string]any{
					"action": "declare_sanctioned_messy_day",
				}
				if ld := strings.TrimSpace(localDate); ld != "" {
					upPayloadSMD["local_date"] = ld
				}
				if nc := strings.TrimSpace(noteCN); nc != "" {
					upPayloadSMD["note_cn"] = nc
				}
				if !portOpen(d.cfg.DayPort) {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动"})
					return
				}
				upDocSMD, upCodeSMD, upErrSMD := d.phonePostJSON("/api/phone/body/care-offering", upPayloadSMD, 4*time.Second)
				if upErrSMD != nil || upDocSMD == nil {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "操作失败，请稍后重试"})
					return
				}
				if okFlag, _ := upDocSMD["ok"].(bool); !okFlag {
					rc, _ := upDocSMD["reason_code"].(string)
					if strings.TrimSpace(rc) == "" {
						rc = "CARE_ACTION_REJECTED"
					}
					statusOut := http.StatusOK
					if upCodeSMD == http.StatusBadRequest || upCodeSMD == http.StatusForbidden || upCodeSMD == http.StatusConflict {
						statusOut = upCodeSMD
					}
					writePartnerV07JSON(w, statusOut, map[string]any{
						"ok":          false,
						"reason_code": rc,
						"reason":      rc,
					})
					return
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":     true,
					"status": upDocSMD["status"],
					"data":   upDocSMD["data"],
				})
				return
			}

			// Legacy offer / withdraw path using struct fields
			req := struct {
				Op          string `json:"op"`
				Slot        string `json:"slot"`
				Kind        string `json:"kind"`
				Position    string `json:"position"`
				UseSpareCup bool   `json:"use_spare_cup"`
			}{}
			if s, ok := rawSMD["op"].(string); ok {
				req.Op = s
			}
			if s, ok := rawSMD["slot"].(string); ok {
				req.Slot = s
			}
			if s, ok := rawSMD["kind"].(string); ok {
				req.Kind = s
			}
			if s, ok := rawSMD["position"].(string); ok {
				req.Position = s
			}
			if b, ok := rawSMD["use_spare_cup"].(bool); ok {
				req.UseSpareCup = b
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法递上照顾"})
				return
			}

			slot := strings.TrimSpace(req.Slot)
			if slot != "drink" && slot != "cushion" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "CARE_SLOT_INVALID"})
				return
			}

			var upPayload map[string]any
			switch strings.TrimSpace(req.Op) {
			case "offer":
				kind := strings.TrimSpace(req.Kind)
				if slot == "drink" {
					if kind != "warm_water" && kind != "hot_tea" {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "DRINK_KIND_INVALID"})
						return
					}
				} else {
					if kind == "" {
						kind = "floor_cushion"
					}
					if kind != "floor_cushion" {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "CUSHION_KIND_INVALID"})
						return
					}
				}
				pos := strings.TrimSpace(req.Position)
				if pos == "" {
					pos = "hand_side"
				}
				if pos != "hand_side" && pos != "desk_side" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "CARE_POSITION_INVALID"})
					return
				}
				upPayload = map[string]any{
					"action":     "offer",
					"slot":       slot,
					"kind":       kind,
					"actor_side": "partner",
					"position":   pos,
				}
				if slot == "drink" && req.UseSpareCup {
					upPayload["use_spare_cup"] = true
				}

			case "withdraw":
				upPayload = map[string]any{
					"action": "withdraw",
					"slot":   slot,
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_SOMATIC_OP"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/body/care-offering", upPayload, 4*time.Second)
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未启用桌边照顾接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "操作失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rawRC, _ := upDoc["reason_code"].(string)
				rawRC = strings.TrimSpace(rawRC)
				if upCode == http.StatusConflict || strings.EqualFold(rawRC, "CUP_OCCUPIED_BY_STATIONERY") {
					hint := ""
					for _, k := range []string{"remedy_hint_cn", "reason_cn", "detail", "message", "reason"} {
						if s, ok := upDoc[k].(string); ok {
							s = strings.TrimSpace(s)
							if s != "" && !strings.EqualFold(s, rawRC) {
								hint = v04TruncateRunes(s, 200)
								break
							}
						}
					}
					if hint == "" {
						hint = "这只水杯里正插着画笔，先把笔取出来，或者换只空杯再倒水吧"
					}
					codeOut := rawRC
					if codeOut == "" {
						codeOut = "CUP_OCCUPIED_BY_STATIONERY"
					}
					writePartnerV07JSON(w, http.StatusConflict, map[string]any{
						"ok":             false,
						"reason_code":    codeOut,
						"reason":         hint,
						"remedy_hint_cn": hint,
					})
					return
				}
				rc := rawRC
				pron := d.subjectPronoun()
				switch rc {
				case "CARE_SLOT_LOCKED_BY_SUBJECT":
					rc = pron + "已经拿在手里或正在使用，先别替换啦"
				case "SUBJECT_HAS_TOUCHED":
					rc = pron + "已经碰过这份照顾，不能再撤回啦"
				case "NO_DECLARED_DESK_SURFACE":
					rc = pron + "当前所在位置没有书桌台面，已改为手边可用范围"
				case "LOCAL_POSITION_UNSTABLE":
					rc = pron + "正在走动途中，等停稳再递给" + pron + "吧"
				case "LOCAL_POSITION_UNREADABLE":
					rc = "当前位置尚未同步，请稍后再试"
				case "":
					rc = "SOMATIC_CARE_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   upDoc["data"],
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    "DAY_PORT_OFFLINE",
				"somatic":        nil,
				"garment_window": nil,
				"care":           nil,
			})
			return
		}

		somDoc, somCode, somErr := d.phoneGetJSON("/api/phone/body/somatic", 3*time.Second)
		if somCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    "SOMATIC_COMFORT_API_NOT_DEPLOYED",
				"somatic":        nil,
				"garment_window": nil,
				"care":           nil,
			})
			return
		}
		if somErr != nil || somDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    "SOMATIC_COMFORT_UNREACHABLE",
				"somatic":        nil,
				"garment_window": nil,
				"care":           nil,
			})
			return
		}
		if okFlag, _ := somDoc["ok"].(bool); !okFlag {
			rc, _ := somDoc["reason_code"].(string)
			if rc == "" {
				rc = "SOMATIC_COMFORT_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    rc,
				"somatic":        nil,
				"garment_window": nil,
				"care":           nil,
			})
			return
		}
		somData, _ := somDoc["data"].(map[string]any)

		var gwData map[string]any
		if gwDoc, gwCode, gwErr := d.phoneGetJSON("/api/phone/body/garment-window", 3*time.Second); gwErr == nil && gwCode == http.StatusOK && gwDoc != nil {
			if gOk, _ := gwDoc["ok"].(bool); gOk {
				if gd, ok := gwDoc["data"].(map[string]any); ok {
					gwData = gd
				}
			}
		}

		var careData map[string]any
		if cDoc, cCode, cErr := d.phoneGetJSON("/api/phone/body/care-offering", 3*time.Second); cErr == nil && cCode == http.StatusOK && cDoc != nil {
			if cOk, _ := cDoc["ok"].(bool); cOk {
				if cd, ok := cDoc["data"].(map[string]any); ok {
					careData = cd
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":             true,
			"supported":      true,
			"reason_code":    nil,
			"somatic":        somData,
			"garment_window": gwData,
			"care":           careData,
		})
	})

	// ── 0f. 衣柜穿搭与季节软装 + 歌单/收藏/想试清单 + 已寄达作品旧版并排回看 (/api/v07/wardrobe-pocket) ──
	// 严格遵循 docs/engineering/wardrobe-pocket-api.md：
	//   - GET 纯读零写，不带 capability（错误凭据会触发 403），衣柜只展示显式风格选择与换季软装，清单只展示 shared=true 的标题与状态；
	//   - GET ?mode=revisit 严格携带精确三参数（artifact_id, left_version_id, right_version_id），伴侣侧只读精确版本已本地送达的分享摘要；
	//   - POST 仅允许伴侣经 CSRF 执行 set_partner_suggestions（严格两顶层键 action + suggestions，最多 3 条，空备注省略 note 键）。
	mux.HandleFunc("/api/v07/wardrobe-pocket", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawObj map[string]json.RawMessage
			if !decodeStrictJSONObject(w, r, 32*1024, &rawObj) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			rawSug, hasSug := rawObj["suggestions"]
			trimmedSug := bytes.TrimSpace(rawSug)
			if !hasSug || len(trimmedSug) == 0 || trimmedSug[0] != '[' {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			var suggestions []struct {
				Title string `json:"title"`
				Note  string `json:"note"`
			}
			if err := json.Unmarshal(trimmedSug, &suggestions); err != nil {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存想试小建议"})
				return
			}
			if len(suggestions) > 3 {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "共同想试的小建议最多保留 3 张卡片"})
				return
			}
			cleanSuggestions := make([]map[string]any, 0, len(suggestions))
			for _, s := range suggestions {
				t := strings.TrimSpace(s.Title)
				n := strings.TrimSpace(s.Note)
				if t == "" && n == "" {
					continue
				}
				if t == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "每张想试小建议都需要填写一个简短标题"})
					return
				}
				if len([]rune(t)) > 60 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "建议标题请控制在 60 字以内"})
					return
				}
				if len([]rune(n)) > 120 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "建议备注请控制在 120 字以内"})
					return
				}
				row := map[string]any{"title": t}
				if n != "" {
					row["note"] = n
				}
				cleanSuggestions = append(cleanSuggestions, row)
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/pocket/lists", map[string]any{
				"action":      "set_partner_suggestions",
				"suggestions": cleanSuggestions,
			}, 4*time.Second)
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未启用随身清单接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "保存想试建议失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc = "POCKET_SUGGESTIONS_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   upDoc["data"],
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}

		if strings.TrimSpace(r.URL.Query().Get("mode")) == "revisit" {
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法读取作品版本"})
				return
			}
			artID := strings.TrimSpace(r.URL.Query().Get("artifact_id"))
			leftID := strings.TrimSpace(r.URL.Query().Get("left_version_id"))
			rightID := strings.TrimSpace(r.URL.Query().Get("right_version_id"))
			if artID == "" || leftID == "" || rightID == "" {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定作品编号与左右两个不同的版本编号"})
				return
			}
			if leftID == rightID {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "左右两侧需要选择不同的历史版本"})
				return
			}
			q := url.Values{}
			q.Set("artifact_id", artID)
			q.Set("left_version_id", leftID)
			q.Set("right_version_id", rightID)
			revDoc, revCode, revErr := d.phoneGetJSON("/api/phone/pocket/work-revisit?"+q.Encode(), 3*time.Second)
			if revCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未启用作品旧版并排接口"})
				return
			}
			if revErr != nil || revDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "读取作品版本对比失败，请稍后重试"})
				return
			}
			if okFlag, _ := revDoc["ok"].(bool); !okFlag {
				rc, _ := revDoc["reason_code"].(string)
				switch rc {
				case "VERSION_NOT_IN_ARTIFACT":
					rc = "所选版本不属于同一份作品"
				case "VERSIONS_NOT_DISTINCT":
					rc = "左右两侧需要选择不同的历史版本"
				case "NOT_A_PROJECT", "SHARE_ENVELOPE_NOT_A_PROJECT":
					rc = "该编号不是可并排对照的作品手稿"
				case "":
					rc = "WORK_REVISIT_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			var revData map[string]any
			if rd, ok := revDoc["data"].(map[string]any); ok {
				revData = scrubPartnerWorkRevisit(rd)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"revisit": revData,
			})
			return
		}

		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "DAY_PORT_OFFLINE",
				"wardrobe":          nil,
				"pocket":            nil,
				"revisitable_works": []map[string]any{},
			})
			return
		}

		wdDoc, wdCode, wdErr := d.phoneGetJSON("/api/phone/home/wardrobe", 3*time.Second)
		if wdCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "WARDROBE_POCKET_API_NOT_DEPLOYED",
				"wardrobe":          nil,
				"pocket":            nil,
				"revisitable_works": []map[string]any{},
			})
			return
		}
		if wdErr != nil || wdDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "WARDROBE_POCKET_UNREACHABLE",
				"wardrobe":          nil,
				"pocket":            nil,
				"revisitable_works": []map[string]any{},
			})
			return
		}
		if okFlag, _ := wdDoc["ok"].(bool); !okFlag {
			rc, _ := wdDoc["reason_code"].(string)
			if rc == "" {
				rc = "WARDROBE_POCKET_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       rc,
				"wardrobe":          nil,
				"pocket":            nil,
				"revisitable_works": []map[string]any{},
			})
			return
		}
		var wdData map[string]any
		if dMap, ok := wdDoc["data"].(map[string]any); ok {
			wdData = scrubPartnerWardrobe(dMap)
		}

		var pkData map[string]any
		if pkDoc, pkCode, pkErr := d.phoneGetJSON("/api/phone/pocket/lists", 3*time.Second); pkErr == nil && pkCode == http.StatusOK && pkDoc != nil {
			if pOk, _ := pkDoc["ok"].(bool); pOk {
				if pd, ok := pkDoc["data"].(map[string]any); ok {
					pkData = scrubPartnerPocketLists(pd)
				}
			}
		}

		revisitable := []map[string]any{}
		if shDoc, shCode, shErr := d.phoneGetJSON("/api/phone/shares?limit=60", 3*time.Second); shErr == nil && shCode == http.StatusOK && shDoc != nil {
			revisitable = collectRevisitableDeliveredWorks(shDoc)
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"supported":         true,
			"reason_code":       nil,
			"wardrobe":          wdData,
			"pocket":            pkData,
			"revisitable_works": revisitable,
		})
	})

	// ── 0g. 房间外六项日常：河边长椅与书店橱窗 + 散步路线与节日集市 + 作品小展与共同新地点草图 (/api/v07/outing-places) ──
	// 严格遵循 docs/engineering/outing-places-api.md：
	//   - GET 纯读零写，不带 capability，始终走 partner_default 安全视角并经纵深脱敏（剥离相册底层 artifact_id、未公开路线、未投递版本展品）；
	//   - POST 仅开放伴侣侧 CSRF 动作（橱窗留言、集市小贴士、partner 署名新地点草图编辑与归档），严格只传动作允许键。
	mux.HandleFunc("/api/v07/outing-places", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var req struct {
				Op          string `json:"op"`
				SlotIndex   *int   `json:"slot_index"`
				Note        string `json:"note"`
				StallCode   string `json:"stall_code"`
				Tip         string `json:"tip"`
				BlueprintID string `json:"blueprint_id"`
				Title       string `json:"title"`
				SketchNote  string `json:"sketch_note"`
				IntendedUse string `json:"intended_use"`
			}
			if !decodeStrictJSONObject(w, r, 32*1024, &req) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存户外互动"})
				return
			}

			op := strings.ToLower(strings.TrimSpace(req.Op))
			var upPath string
			var upPayload map[string]any

			switch op {
			case "set_window_note":
				idx := 0
				if req.SlotIndex != nil {
					idx = *req.SlotIndex
				}
				if idx < 0 || idx > 2 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择第 1 至第 3 格橱窗展位"})
					return
				}
				note := strings.TrimSpace(req.Note)
				if note == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请写下一句橱窗共读短笺"})
					return
				}
				if len([]rune(note)) > 120 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "橱窗短笺请控制在 120 字以内"})
					return
				}
				upPath = "/api/phone/outing/bench-bookstore"
				upPayload = map[string]any{
					"action":     "set_partner_window_note",
					"slot_index": idx,
					"note":       note,
				}

			case "clear_window_note":
				upPath = "/api/phone/outing/bench-bookstore"
				upPayload = map[string]any{
					"action": "clear_partner_window_note",
				}

			case "set_market_tip":
				code := strings.TrimSpace(req.StallCode)
				tip := strings.TrimSpace(req.Tip)
				if code == "" || tip == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择集市摊位并写下一句逛集小贴士"})
					return
				}
				if len([]rune(tip)) > 120 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "集市贴士请控制在 120 字以内"})
					return
				}
				upPath = "/api/phone/outing/routes-market"
				upPayload = map[string]any{
					"action":     "set_partner_market_tip",
					"stall_code": code,
					"tip":        tip,
				}

			case "clear_market_tip":
				upPath = "/api/phone/outing/routes-market"
				upPayload = map[string]any{
					"action": "clear_partner_market_tip",
				}

			case "upsert_blueprint":
				title := strings.TrimSpace(req.Title)
				sketch := strings.TrimSpace(req.SketchNote)
				use := strings.TrimSpace(req.IntendedUse)
				bpID := strings.TrimSpace(req.BlueprintID)
				if title == "" || sketch == "" || use == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请填好新地点名称、画面草图与打算用来做什么"})
					return
				}
				if len([]rune(title)) > 40 || len([]rune(sketch)) > 160 || len([]rune(use)) > 120 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "名称≤40字、草图≤160字、用途≤120字"})
					return
				}
				upPath = "/api/phone/outing/gallery-blueprint"
				upPayload = map[string]any{
					"action":       "upsert_blueprint",
					"title":        title,
					"sketch_note":  sketch,
					"intended_use": use,
					"author_side":  "partner",
				}
				if bpID != "" {
					upPayload["blueprint_id"] = bpID
				}

			case "archive_blueprint":
				bpID := strings.TrimSpace(req.BlueprintID)
				if bpID == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定要收起的新地点草图编号"})
					return
				}
				upPath = "/api/phone/outing/gallery-blueprint"
				upPayload = map[string]any{
					"action":       "archive_blueprint",
					"blueprint_id": bpID,
					"author_side":  "partner",
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_OUTING_OP"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON(upPath, upPayload, 4*time.Second)
			if upErr == nil && upDoc != nil && upDoc["ok"] == false && upPayload["seed_siblings"] != nil {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["error"].(string)
				}
				rcUp := strings.ToUpper(rc)
				if strings.Contains(rcUp, "SEED_SIBLINGS") || strings.Contains(rcUp, "UNKNOWN_FIELD") || strings.Contains(rcUp, "INVALID_FIELDS") {
					retryPayload := make(map[string]any, len(upPayload))
					for k, v := range upPayload {
						if k != "seed_siblings" {
							retryPayload[k] = v
						}
					}
					upDoc, upCode, upErr = d.phonePostJSON(upPath, retryPayload, 4*time.Second)
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未启用房间外日常接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "保存户外互动失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				switch rc {
				case "AUTHOR_MISMATCH":
					rc = "这张新地点草图是" + d.subjectPronoun() + "画的那一页，伴侣只能改自己署名的卡片哦"
				case "BLUEPRINTS_FULL":
					rc = "活跃新地点草图已满 6 张，可以先收起一张旧草图再添新的"
				case "":
					rc = "OUTING_PLACES_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   upDoc["data"],
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "DAY_PORT_OFFLINE",
				"bench_bookstore":   nil,
				"routes_market":     nil,
				"gallery_blueprint": nil,
			})
			return
		}

		bbDoc, bbCode, bbErr := d.phoneGetJSON("/api/phone/outing/bench-bookstore", 3*time.Second)
		if bbCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "OUTING_PLACES_API_NOT_DEPLOYED",
				"bench_bookstore":   nil,
				"routes_market":     nil,
				"gallery_blueprint": nil,
			})
			return
		}
		if bbErr != nil || bbDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "OUTING_PLACES_UNREACHABLE",
				"bench_bookstore":   nil,
				"routes_market":     nil,
				"gallery_blueprint": nil,
			})
			return
		}
		if okFlag, _ := bbDoc["ok"].(bool); !okFlag {
			rc, _ := bbDoc["reason_code"].(string)
			if rc == "" {
				rc = "OUTING_PLACES_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       rc,
				"bench_bookstore":   nil,
				"routes_market":     nil,
				"gallery_blueprint": nil,
			})
			return
		}

		var bbData map[string]any
		if dMap, ok := bbDoc["data"].(map[string]any); ok {
			bbData = scrubPartnerBenchBookstore(dMap)
		}

		var rmData map[string]any
		if rmDoc, rmCode, rmErr := d.phoneGetJSON("/api/phone/outing/routes-market", 3*time.Second); rmErr == nil && rmCode == http.StatusOK && rmDoc != nil {
			if rOk, _ := rmDoc["ok"].(bool); rOk {
				if rd, ok := rmDoc["data"].(map[string]any); ok {
					rmData = scrubPartnerRoutesMarket(rd)
				}
			}
		}

		var gbData map[string]any
		if gbDoc, gbCode, gbErr := d.phoneGetJSON("/api/phone/outing/gallery-blueprint", 3*time.Second); gbErr == nil && gbCode == http.StatusOK && gbDoc != nil {
			if gOk, _ := gbDoc["ok"].(bool); gOk {
				if gd, ok := gbDoc["data"].(map[string]any); ok {
					gbData = scrubPartnerGalleryBlueprint(gd)
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"supported":         true,
			"reason_code":       nil,
			"bench_bookstore":   bbData,
			"routes_market":     rmData,
			"gallery_blueprint": gbData,
		})
	})

	// ── 0h. 长久相处六项日常：首日房间对比与绿植手账 + 可修订共同习惯册 + 草稿到成品礼物与回忆双层灯光 + 一键续接总览 (/api/v07/long-companionship) ──
	// 严格遵循 docs/engineering/long-companionship-api.md：
	//   - GET 纯读零写，不带 capability，始终走 partner_default 安全视角并经纵深脱敏（隐藏她未送出的礼物草稿与计数、剥离私密相册/未投递版本 ID 与已归档项目清单）；
	//   - 支持 ?layer=then_only|with_later_context 切换回忆空间「双层灯光」（默认 then_only 只亮当年快照，绝不让过去预知未来）；
	//   - POST 仅开放伴侣侧 CSRF 动作（upsert_habit、retire_habit、upsert_gift、send_gift），强制 author_side="partner" 并省略空可选键。
	mux.HandleFunc("/api/v07/long-companionship", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 32*1024, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			if v05HasForbiddenIdentityKey(rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
				return
			}
			longtermAllowedFields := map[string]bool{
				"op":              true,
				"action":          true,
				"habit_id":        true,
				"title":           true,
				"habit_text":      true,
				"revised_reason":  true,
				"retired_reason":  true,
				"gift_id":         true,
				"stage":           true,
				"draft_seed_note": true,
				"finished_note":   true,
				"season_label":    true,
				"title_cn":        true,
				"item_refs":       true,
				"operation_key":   true,
			}
			for k := range rawReq {
				if !longtermAllowedFields[k] {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
			}
			strField := func(key string) (string, bool) {
				rv, exists := rawReq[key]
				if !exists || rv == nil {
					return "", true
				}
				s, ok := rv.(string)
				return s, ok
			}
			opRaw, okOp := strField("op")
			actRaw, okAct := strField("action")
			if !okOp || !okAct {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
				return
			}
			op := strings.ToLower(strings.TrimSpace(opRaw))
			if op == "" {
				op = strings.ToLower(strings.TrimSpace(actRaw))
			}

			var upPath string
			var upPayload map[string]any

			switch op {
			case "upsert_habit":
				titleS, ok1 := strField("title")
				textS, ok2 := strField("habit_text")
				hidS, ok3 := strField("habit_id")
				revS, ok4 := strField("revised_reason")
				if !ok1 || !ok2 || !ok3 || !ok4 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				if !portOpen(d.cfg.DayPort) {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存长久相处互动"})
					return
				}
				title := strings.TrimSpace(titleS)
				text := strings.TrimSpace(textS)
				hid := strings.TrimSpace(hidS)
				revReason := strings.TrimSpace(revS)
				if title == "" || text == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请填好共同习惯标题与具体内容"})
					return
				}
				if len([]rune(title)) > 40 || len([]rune(text)) > 160 || len([]rune(revReason)) > 120 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "标题≤40字、习惯内容≤160字、修订附言≤120字"})
					return
				}
				upPath = "/api/phone/longterm/first-room-habits"
				upPayload = map[string]any{
					"action":      "upsert_habit",
					"author_side": "partner",
					"title":       title,
					"habit_text":  text,
				}
				if hid != "" {
					upPayload["habit_id"] = hid
				}
				if revReason != "" {
					upPayload["revised_reason"] = revReason
				}

			case "retire_habit":
				hidS, ok1 := strField("habit_id")
				retS, ok2 := strField("retired_reason")
				if !ok1 || !ok2 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				if !portOpen(d.cfg.DayPort) {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存长久相处互动"})
					return
				}
				hid := strings.TrimSpace(hidS)
				retReason := strings.TrimSpace(retS)
				if hid == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定要温和收起的习惯条目编号"})
					return
				}
				if len([]rune(retReason)) > 120 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "收起说明请控制在 120 字以内"})
					return
				}
				upPath = "/api/phone/longterm/first-room-habits"
				upPayload = map[string]any{
					"action":      "retire_habit",
					"author_side": "partner",
					"habit_id":    hid,
				}
				if retReason != "" {
					upPayload["retired_reason"] = retReason
				}

			case "upsert_gift":
				titleS, ok1 := strField("title")
				stageS, ok2 := strField("stage")
				seedS, ok3 := strField("draft_seed_note")
				finS, ok4 := strField("finished_note")
				gidS, ok5 := strField("gift_id")
				if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				if !portOpen(d.cfg.DayPort) {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存长久相处互动"})
					return
				}
				title := strings.TrimSpace(titleS)
				stage := strings.ToLower(strings.TrimSpace(stageS))
				seed := strings.TrimSpace(seedS)
				fin := strings.TrimSpace(finS)
				gid := strings.TrimSpace(gidS)
				if stage == "" {
					stage = "draft"
				}
				if stage != "draft" && stage != "wrapped" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "保存礼物草稿或包装阶段请选 draft 或 wrapped；正式送出请点送礼按钮"})
					return
				}
				if title == "" || seed == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请填好礼物名称与最初的灵感草稿"})
					return
				}
				if len([]rune(title)) > 40 || len([]rune(seed)) > 180 || len([]rune(fin)) > 180 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "礼物名≤40字、草稿初念与成品寄语≤180字"})
					return
				}
				upPath = "/api/phone/longterm/gifts-lantern"
				upPayload = map[string]any{
					"action":          "upsert_gift",
					"author_side":     "partner",
					"stage":           stage,
					"title":           title,
					"draft_seed_note": seed,
				}
				if gid != "" {
					upPayload["gift_id"] = gid
				}
				if fin != "" {
					upPayload["finished_note"] = fin
				}

			case "send_gift":
				gidS, ok1 := strField("gift_id")
				finS, ok2 := strField("finished_note")
				if !ok1 || !ok2 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				if !portOpen(d.cfg.DayPort) {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存长久相处互动"})
					return
				}
				gid := strings.TrimSpace(gidS)
				fin := strings.TrimSpace(finS)
				if gid == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请先选择要正式送出的那份礼物"})
					return
				}
				if len([]rune(fin)) > 180 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "送礼寄语请控制在 180 字以内"})
					return
				}
				upPath = "/api/phone/longterm/gifts-lantern"
				upPayload = map[string]any{
					"action":      "send_gift",
					"author_side": "partner",
					"gift_id":     gid,
				}
				if fin != "" {
					upPayload["finished_note"] = fin
				}

			case "archive_seasonal_volume":
				for k := range rawReq {
					switch k {
					case "op", "action", "season_label", "title_cn", "item_refs", "operation_key":
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "archive_seasonal_volume 包含未允许字段"})
						return
					}
				}
				seasonRaw, okSL := strField("season_label")
				titleRaw, okTC := strField("title_cn")
				if !okSL || !okTC {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "season_label 与 title_cn 必须为字符串"})
					return
				}
				seasonLabel := strings.TrimSpace(seasonRaw)
				if seasonLabel == "" || len([]rune(seasonLabel)) > 40 || strings.ContainsAny(seasonLabel, "\x00\r\n") || v05HasPathLeak(seasonLabel) || v05ContainsNonVeg(seasonLabel) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请提供有效的季节标识 season_label（1-40字）"})
					return
				}
				if v05HasPathLeak(titleRaw) || v05ContainsNonVeg(titleRaw) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "季节册标题包含不允许的内容"})
					return
				}
				titleCN := v05CleanTruncateText(titleRaw, 80)
				if titleCN == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请填写季节册标题 title_cn（1-80字）"})
					return
				}
				rawRefs, hasRefs := rawReq["item_refs"]
				refSlice, okRefs := rawRefs.([]any)
				if !hasRefs || !okRefs || len(refSlice) == 0 || len(refSlice) > 48 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请至少选择 1 项要装订进季节册的纪念条目（最多 48 项）"})
					return
				}
				cleanRefs := make([]string, 0, len(refSlice))
				for _, rawRef := range refSlice {
					refStr, okR := rawRef.(string)
					if !okR {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "item_refs 每项必须为字符串"})
						return
					}
					refTrim := strings.TrimSpace(refStr)
					if refTrim == "" || len([]rune(refTrim)) > 128 || strings.ContainsAny(refTrim, "\x00\r\n") || v05HasPathLeak(refTrim) || v05ContainsNonVeg(refTrim) {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "item_refs 包含无效引用"})
						return
					}
					cleanRefs = append(cleanRefs, refTrim)
				}
				opKey, okKey := v05ResolveOpKey(rawReq, "op_lt_sv")
				if !okKey {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "operation_key 格式无效"})
					return
				}
				if !portOpen(d.cfg.DayPort) {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法保存长久相处互动"})
					return
				}
				upPath = "/api/phone/longterm/first-room-habits"
				upPayload = map[string]any{
					"action":        "archive_seasonal_volume",
					"author_side":   "partner",
					"season_label":  seasonLabel,
					"title_cn":      titleCN,
					"item_refs":     cleanRefs,
					"operation_key": opKey,
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_LONGTERM_OP"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON(upPath, upPayload, 4*time.Second)
			if upErr == nil && upDoc != nil && upDoc["ok"] == false {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["error"].(string)
				}
				det, _ := upDoc["detail"].(string)
				rcUp := strings.ToUpper(rc + " " + det)
				if upPayload["seed_siblings"] != nil && (strings.Contains(rcUp, "SEED_SIBLINGS") || strings.Contains(rcUp, "UNKNOWN_FIELD") || strings.Contains(rcUp, "INVALID_FIELDS")) {
					retryPayload := make(map[string]any, len(upPayload))
					for k, v := range upPayload {
						if k != "seed_siblings" {
							retryPayload[k] = v
						}
					}
					upDoc, upCode, upErr = d.phonePostJSON(upPath, retryPayload, 4*time.Second)
				} else if upPayload["operation_key"] != nil && (strings.Contains(rcUp, "OPERATION_KEY") || strings.Contains(rcUp, "UNKNOWN_FIELD") || strings.Contains(rcUp, "INVALID_FIELDS")) {
					retryPayload := make(map[string]any, len(upPayload))
					for k, v := range upPayload {
						if k != "operation_key" {
							retryPayload[k] = v
						}
					}
					upDoc, upCode, upErr = d.phonePostJSON(upPath, retryPayload, 4*time.Second)
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未启用长久相处接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "保存长久相处互动失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rawCode, _ := upDoc["reason_code"].(string)
				rc := rawCode
				switch rc {
				case "AUTHOR_MISMATCH":
					rc = "这条记录是" + d.subjectPronoun() + "亲手写下的那一页，伴侣只能修改或送出自己署名的内容哦"
				case "ACTIVE_HABITS_FULL":
					rc = "活跃共同习惯已满 12 条，可以先温和收起一条旧习惯再添新的"
				case "HABIT_ALREADY_RETIRED":
					rc = "这条习惯已经温和收起，留在历史轨迹里啦"
				case "SHARED_GIFTS_FULL":
					rc = "共同礼物匣已满 12 件"
				case "GIFT_ALREADY_SENT":
					rc = "这份礼物已经正式送出，草稿与成品心意已永久留存"
				case "SEASONAL_VOLUME_CONFLICT":
					rc = "这一季的共同装订册已经归档好啦，不用重复装订"
				case "SEASONAL_VOLUMES_FULL":
					rc = "季节装订册书架已满，旧岁册页已妥善珍藏"
				case "":
					rc = "LONGTERM_COMPANIONSHIP_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc, "reason_code": rawCode})
				return
			}
			outData := upDoc["data"]
			if dMap, okD := outData.(map[string]any); okD && upPath == "/api/phone/longterm/first-room-habits" {
				outData = scrubPartnerFirstRoomHabits(dMap)
			}
			resp := map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   outData,
			}
			if dm, okDM := outData.(map[string]any); okDM && dm["seasonal_volumes"] != nil {
				resp["seasonal_volumes"] = dm["seasonal_volumes"]
			}
			writePartnerV07JSON(w, http.StatusOK, resp)
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}

		layer := strings.TrimSpace(r.URL.Query().Get("layer"))
		if layer == "" {
			layer = "then_only"
		}
		if layer != "then_only" && layer != "with_later_context" {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_LANTERN_LAYER"})
			return
		}

		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "DAY_PORT_OFFLINE",
				"layer":             layer,
				"first_room_habits": nil,
				"seasonal_volumes":  nil,
				"gifts_lantern":     nil,
				"resume_hub":        nil,
			})
			return
		}

		frDoc, frCode, frErr := d.phoneGetJSON("/api/phone/longterm/first-room-habits", 3*time.Second)
		if frCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "LONGTERM_API_NOT_DEPLOYED",
				"layer":             layer,
				"first_room_habits": nil,
				"seasonal_volumes":  nil,
				"gifts_lantern":     nil,
				"resume_hub":        nil,
			})
			return
		}
		if frErr != nil || frDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       "LONGTERM_UNREACHABLE",
				"layer":             layer,
				"first_room_habits": nil,
				"seasonal_volumes":  nil,
				"gifts_lantern":     nil,
				"resume_hub":        nil,
			})
			return
		}
		if okFlag, _ := frDoc["ok"].(bool); !okFlag {
			rc, _ := frDoc["reason_code"].(string)
			if rc == "" {
				rc = "LONGTERM_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"supported":         false,
				"reason_code":       rc,
				"layer":             layer,
				"first_room_habits": nil,
				"seasonal_volumes":  nil,
				"gifts_lantern":     nil,
				"resume_hub":        nil,
			})
			return
		}

		var frData map[string]any
		var seasonalVolumes any = []map[string]any{}
		if dMap, ok := frDoc["data"].(map[string]any); ok {
			frData = scrubPartnerFirstRoomHabits(dMap)
			if frData != nil && frData["seasonal_volumes"] != nil {
				seasonalVolumes = frData["seasonal_volumes"]
			}
		}

		var glData map[string]any
		if glDoc, glCode, glErr := d.phoneGetJSON("/api/phone/longterm/gifts-lantern?layer="+url.QueryEscape(layer), 3*time.Second); glErr == nil && glCode == http.StatusOK && glDoc != nil {
			if gOk, _ := glDoc["ok"].(bool); gOk {
				if gd, ok := glDoc["data"].(map[string]any); ok {
					glData = scrubPartnerGiftsLantern(gd)
				}
			}
		}

		var rhData map[string]any
		if rhDoc, rhCode, rhErr := d.phoneGetJSON("/api/phone/longterm/resume-hub", 3*time.Second); rhErr == nil && rhCode == http.StatusOK && rhDoc != nil {
			if rOk, _ := rhDoc["ok"].(bool); rOk {
				if rd, ok := rhDoc["data"].(map[string]any); ok {
					rhData = scrubPartnerResumeHub(rd)
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"supported":         true,
			"reason_code":       nil,
			"layer":             layer,
			"first_room_habits": frData,
			"seasonal_volumes":  seasonalVolumes,
			"gifts_lantern":     glData,
			"resume_hub":        rhData,
		})
	})

	// ── 0i. 多通道感官投影与声音卡 + 开源角色包与通用随身配饰 (/api/v07/sensory-character) ──
	// 严格遵循 docs/engineering/sensory-character-api.md 与 38-角色包合同.md / 51-可组合身体与可选生理体验.md：
	//   - GET 纯读零写，不带 capability，返回脱敏后的开源角色包（默认中性 TA，绝不锁死千代）与五通道感官投影（听觉隔音/邻近声源、视觉光影反光、条件气味、冷暖触觉、感官负荷建议及公开文字声音卡）；
	//   - POST 仅经 CSRF 开放角色包切换/导入/身份偏好微调（成功后自动同步本机 .nyairo-desktop.json 与 SOUL.md 的名字与代词）及伴侣环境贴心便签，绝不越权开关私人生理过程。
	extractImportablePack := func(rawReq map[string]any) (map[string]any, error) {
		if pm, ok := rawReq["pack"].(map[string]any); ok && len(pm) > 0 {
			return pm, nil
		}
		if ps, ok := rawReq["pack"].(string); ok && strings.TrimSpace(ps) != "" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(ps), &parsed); err != nil || len(parsed) == 0 {
				return nil, errors.New("INVALID_PACK_JSON")
			}
			return parsed, nil
		}
		if pjm, ok := rawReq["pack_json"].(map[string]any); ok && len(pjm) > 0 {
			return pjm, nil
		}
		if pjs, ok := rawReq["pack_json"].(string); ok && strings.TrimSpace(pjs) != "" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(pjs), &parsed); err != nil || len(parsed) == 0 {
				return nil, errors.New("INVALID_PACK_JSON")
			}
			return parsed, nil
		}
		// 兼容直接提交完整 .pack.json 顶层对象（附带 op/action）
		if rawReq["kind"] != nil || rawReq["persona"] != nil || rawReq["pack_id"] != nil {
			cp := make(map[string]any, len(rawReq))
			for k, v := range rawReq {
				if k == "op" || k == "action" {
					continue
				}
				cp[k] = v
			}
			if len(cp) > 0 {
				return cp, nil
			}
		}
		return nil, errors.New("EMPTY_PACK_JSON")
	}

	sanitizeExportableCharacterPack := func(src map[string]any) map[string]any {
		if src == nil {
			return nil
		}
		out := make(map[string]any, len(src)+2)
		for k, v := range src {
			lk := strings.ToLower(strings.TrimSpace(k))
			switch lk {
			case "attestation", "deployer_attestation", "adult_gate", "partner_limits",
				"private_memories", "private_note", "state_head", "updated_at", "attested_by", "adult_confirmed":
				continue
			}
			out[k] = v
		}
		if _, hasKind := out["kind"]; !hasKind {
			out["kind"] = "proposed.character_pack.v1"
		}
		if _, hasFic := out["fictional"]; !hasFic {
			out["fictional"] = true
		}
		return out
	}

	buildPackExportFilename := func(packObj map[string]any, fallback string) string {
		if fn := strings.TrimSpace(fallback); fn != "" && strings.HasSuffix(strings.ToLower(fn), ".pack.json") {
			return fn
		}
		rawID, _ := packObj["pack_id"].(string)
		if strings.TrimSpace(rawID) == "" {
			rawID, _ = packObj["id"].(string)
		}
		if strings.TrimSpace(rawID) == "" {
			rawID, _ = packObj["display_name"].(string)
		}
		var b strings.Builder
		for _, r := range strings.TrimSpace(rawID) {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || (r >= 0x4E00 && r <= 0x9FFF) {
				b.WriteRune(r)
			}
		}
		stem := strings.Trim(b.String(), "-_")
		if stem == "" {
			stem = "character"
		}
		return stem + ".pack.json"
	}

	syncPackResponseToLocalSOUL := func(seedPack map[string]any, cleanPack map[string]any, respOut map[string]any) {
		merged := map[string]any{}
		for k, v := range seedPack {
			merged[k] = v
		}
		if cleanPack != nil {
			if ap, ok := cleanPack["active_pack"].(map[string]any); ok {
				for k, v := range ap {
					if v == nil {
						continue
					}
					if k == "persona" {
						if pm, isMap := v.(map[string]any); isMap && len(pm) == 0 && merged["persona"] != nil {
							continue
						}
					}
					merged[k] = v
				}
			}
		}
		if len(merged) == 0 {
			return
		}
		if idView, iErr := d.cfg.SyncCharacterPackToIdentityAndSOUL(merged); iErr == nil {
			respOut["identity"] = idView
			d.syncWindowTitle(idView.Name)
			if d.sup != nil {
				go d.sup.Reconfigure(d.cfg)
			}
		}
	}

	handleCharacterPackSpecialOp := func(w http.ResponseWriter, r *http.Request, op string, rawReq map[string]any) bool {
		switch op {
		case "attest_character_pack":
			if !d.requireLocalDeployer(w, r) {
				return true
			}
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法完成角色包部署确认"})
				return true
			}
			upPayload := map[string]any{
				"action":      "attest_character_pack",
				"attested_by": "deployer",
			}
			if sha, ok := rawReq["pack_sha256"].(string); ok && strings.TrimSpace(sha) != "" {
				upPayload["pack_sha256"] = strings.TrimSpace(sha)
			}
			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/character/pack", upPayload, 4*time.Second)
			if upErr == nil && upCode == http.StatusBadRequest && upDoc != nil {
				rc, _ := upDoc["reason_code"].(string)
				if strings.Contains(rc, "INVALID_FIELDS") || strings.Contains(rc, "attested_by") {
					delete(upPayload, "attested_by")
					upDoc, upCode, upErr = d.phonePostJSON("/api/phone/character/pack", upPayload, 4*time.Second)
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未部署角色包确认接口"})
				return true
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "提交角色包部署确认失败，请稍后重试"})
				return true
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["reason"].(string)
				}
				if rc == "" {
					rc = "CHARACTER_PACK_ATTEST_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc, "reason_code": upDoc["reason_code"]})
				return true
			}
			var cleanData any = upDoc["data"]
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerCharacterPack(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   cleanData,
			})
			return true

		case "export_pack":
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法导出角色包"})
				return true
			}
			var exportObj map[string]any
			var hintFilename string
			if upDoc, upCode, upErr := d.phonePostJSON("/api/phone/character/pack", map[string]any{"action": "export_pack"}, 4*time.Second); upErr == nil && upCode == http.StatusOK && upDoc != nil {
				if okFlag, _ := upDoc["ok"].(bool); okFlag {
					hintFilename, _ = upDoc["filename"].(string)
					if pm, ok := upDoc["pack"].(map[string]any); ok && len(pm) > 0 {
						exportObj = sanitizeExportableCharacterPack(pm)
					} else if pm, ok := upDoc["exportable_pack"].(map[string]any); ok && len(pm) > 0 {
						exportObj = sanitizeExportableCharacterPack(pm)
					} else if dMap, ok := upDoc["data"].(map[string]any); ok {
						if hintFilename == "" {
							hintFilename, _ = dMap["filename"].(string)
						}
						if pm, ok := dMap["exportable_pack"].(map[string]any); ok && len(pm) > 0 {
							exportObj = sanitizeExportableCharacterPack(pm)
						} else if pm, ok := dMap["pack"].(map[string]any); ok && len(pm) > 0 {
							exportObj = sanitizeExportableCharacterPack(pm)
						} else if pm, ok := dMap["active_pack"].(map[string]any); ok && len(pm) > 0 {
							exportObj = sanitizeExportableCharacterPack(pm)
						}
					}
					if exportObj == nil {
						if pjs, ok := upDoc["pack_json"].(string); ok && strings.TrimSpace(pjs) != "" {
							var parsed map[string]any
							if json.Unmarshal([]byte(pjs), &parsed) == nil && len(parsed) > 0 {
								exportObj = sanitizeExportableCharacterPack(parsed)
							}
						}
					}
				}
			}
			if exportObj == nil {
				cpDoc, cpCode, cpErr := d.phoneGetJSON("/api/phone/character/pack", 3*time.Second)
				if cpErr != nil || cpCode != http.StatusOK || cpDoc == nil {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "读取角色包失败，请稍后重试"})
					return true
				}
				if dMap, ok := cpDoc["data"].(map[string]any); ok {
					clean := scrubPartnerCharacterPack(dMap)
					if ep, ok := clean["exportable_pack"].(map[string]any); ok && len(ep) > 0 {
						exportObj = sanitizeExportableCharacterPack(ep)
					} else if ap, ok := clean["active_pack"].(map[string]any); ok && len(ap) > 0 {
						exportObj = sanitizeExportableCharacterPack(ap)
					}
				}
			}
			if len(exportObj) == 0 {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前没有可导出的角色包"})
				return true
			}
			prettyBytes, _ := json.MarshalIndent(exportObj, "", "  ")
			fname := buildPackExportFilename(exportObj, hintFilename)
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"filename":        fname,
				"pack_json":       string(prettyBytes),
				"pack":            exportObj,
				"exportable_pack": exportObj,
			})
			return true

		case "import_pack_json", "import_pack":
			packObj, pErr := extractImportablePack(rawReq)
			if pErr != nil || len(packObj) == 0 {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "请提供有效的 .pack.json 角色包对象", "reason_code": "INVALID_PACK_JSON"})
				return true
			}
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法导入角色包"})
				return true
			}
			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/character/pack", map[string]any{
				"action":        "import_pack_json",
				"pack":          packObj,
				"seed_siblings": true,
			}, 4*time.Second)
			if upErr == nil && upDoc != nil && upDoc["ok"] == false {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["error"].(string)
				}
				rcUpper := strings.ToUpper(rc)
				if strings.Contains(rcUpper, "SEED_SIBLINGS") || strings.Contains(rcUpper, "UNKNOWN_FIELD") || strings.Contains(rcUpper, "INVALID_FIELDS") {
					upDoc, upCode, upErr = d.phonePostJSON("/api/phone/character/pack", map[string]any{
						"action": "import_pack_json",
						"pack":   packObj,
					}, 4*time.Second)
				}
			}
			if upErr == nil && upDoc != nil {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["error"].(string)
				}
				if upDoc["ok"] == false && (strings.Contains(strings.ToUpper(rc), "ACTION_INVALID") || strings.Contains(strings.ToUpper(rc), "UNKNOWN_ACTION")) {
					upDoc, upCode, upErr = d.phonePostJSON("/api/phone/character/pack", map[string]any{
						"action":        "apply_custom_pack",
						"pack":          packObj,
						"seed_siblings": true,
					}, 4*time.Second)
					if upErr == nil && upDoc != nil && upDoc["ok"] == false {
						rc2, _ := upDoc["reason_code"].(string)
						if rc2 == "" {
							rc2, _ = upDoc["error"].(string)
						}
						if strings.Contains(strings.ToUpper(rc2), "SEED_SIBLINGS") || strings.Contains(strings.ToUpper(rc2), "UNKNOWN_FIELD") || strings.Contains(strings.ToUpper(rc2), "INVALID_FIELDS") {
							upDoc, upCode, upErr = d.phonePostJSON("/api/phone/character/pack", map[string]any{
								"action": "apply_custom_pack",
								"pack":   packObj,
							}, 4*time.Second)
						}
					}
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未部署开源角色包接口"})
				return true
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "导入角色包失败，请稍后重试"})
				return true
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rawRC, _ := upDoc["reason_code"].(string)
				rc := rawRC
				switch {
				case strings.HasPrefix(rc, "PACK_FIELD_NOT_ALLOWED"):
					rc = "角色包里夹带了部署或用户层专属字段（" + rc + "），按合同整份拒收"
				case rc == "PACK_KIND_UNKNOWN":
					rc = "角色包 kind 必须为 proposed.character_pack.v1"
				case rc == "PACK_NOT_FICTIONAL":
					rc = "角色包必须显式声明 fictional: true（虚构角色）"
				case rc == "":
					rc = "CHARACTER_PACK_IMPORT_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc, "reason_code": rawRC})
				return true
			}
			respOut := map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   upDoc["data"],
			}
			var cleanPack map[string]any
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanPack = scrubPartnerCharacterPack(dMap)
				respOut["data"] = cleanPack
			}
			syncPackResponseToLocalSOUL(packObj, cleanPack, respOut)
			writePartnerV07JSON(w, http.StatusOK, respOut)
			return true
		}
		return false
	}

	sensoryCharacterHandler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawBody []byte
			if r.Body != nil {
				var rErr error
				rawBody, rErr = io.ReadAll(io.LimitReader(r.Body, 256*1024+1))
				if rErr != nil || len(rawBody) > 256*1024 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
					return
				}
			}
			var rawMap map[string]any
			if len(bytes.TrimSpace(rawBody)) > 0 {
				if err := json.Unmarshal(rawBody, &rawMap); err == nil && rawMap != nil {
					opProbe, _ := rawMap["op"].(string)
					if opProbe == "" {
						opProbe, _ = rawMap["action"].(string)
					}
					opProbe = strings.ToLower(strings.TrimSpace(opProbe))
					if handleCharacterPackSpecialOp(w, r, opProbe, rawMap) {
						return
					}
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(rawBody))

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法同步角色包或感官便签"})
				return
			}
			var req struct {
				Op                  string           `json:"op"`
				Action              string           `json:"action"`
				PresetID            string           `json:"preset_id"`
				Pack                map[string]any   `json:"pack"`
				DisplayName         string           `json:"display_name"`
				Pronouns            string           `json:"pronouns"`
				SubjectCallsUser    []string         `json:"subject_calls_user"`
				UserCallsSubject    []string         `json:"user_calls_subject"`
				SensoryPreferences  map[string]any   `json:"sensory_preferences"`
				EverydayAccessories []map[string]any `json:"everyday_accessories"`
				HasAccessories      bool             `json:"has_accessories"`
				Text                string           `json:"text"`
				NoteID              string           `json:"note_id"`
			}
			if !decodeStrictJSONObject(w, r, 256*1024, &req) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}

			op := strings.ToLower(strings.TrimSpace(req.Op))
			if op == "" {
				op = strings.ToLower(strings.TrimSpace(req.Action))
			}
			var upPath string
			var upPayload map[string]any
			syncLocalIdentity := false
			syncPersonaSOUL := false

			switch op {
			case "select_preset", "apply_preset":
				pid := strings.ToLower(strings.TrimSpace(req.PresetID))
				if pid == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择要切换的角色包预设"})
					return
				}
				upPath = "/api/phone/character/pack"
				upPayload = map[string]any{
					"action":        "select_preset",
					"preset_id":     pid,
					"seed_siblings": true,
				}
				syncLocalIdentity = true
				syncPersonaSOUL = true

			case "apply_custom_pack":
				if len(req.Pack) == 0 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请粘贴有效的角色包 JSON 对象"})
					return
				}
				upPath = "/api/phone/character/pack"
				upPayload = map[string]any{
					"action":        "apply_custom_pack",
					"pack":          req.Pack,
					"seed_siblings": true,
				}
				syncLocalIdentity = true
				syncPersonaSOUL = true

			case "update_identity", "update_pack":
				upPath = "/api/phone/character/pack"
				upPayload = map[string]any{
					"action": "update_identity",
				}
				if dn := strings.TrimSpace(req.DisplayName); dn != "" {
					if len([]rune(dn)) > 40 {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "显示名请控制在 40 字以内"})
						return
					}
					upPayload["display_name"] = dn
				}
				if pr := strings.TrimSpace(req.Pronouns); pr != "" {
					if len([]rune(pr)) > 16 {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "代词请控制在 16 字以内"})
						return
					}
					upPayload["pronouns"] = pr
				}
				if req.SubjectCallsUser != nil {
					clean := make([]string, 0, len(req.SubjectCallsUser))
					for _, s := range req.SubjectCallsUser {
						if t := strings.TrimSpace(s); t != "" {
							clean = append(clean, t)
						}
					}
					upPayload["subject_calls_user"] = clean
				}
				if req.UserCallsSubject != nil {
					clean := make([]string, 0, len(req.UserCallsSubject))
					for _, s := range req.UserCallsSubject {
						if t := strings.TrimSpace(s); t != "" {
							clean = append(clean, t)
						}
					}
					upPayload["user_calls_subject"] = clean
				}
				if len(req.SensoryPreferences) > 0 {
					upPayload["sensory_preferences"] = req.SensoryPreferences
				}
				if req.HasAccessories || req.EverydayAccessories != nil {
					if len(req.EverydayAccessories) > 2 {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "随身配饰最多同时配置 2 件"})
						return
					}
					cleanAcc := make([]map[string]any, 0, len(req.EverydayAccessories))
					for _, a := range req.EverydayAccessories {
						kind, _ := a["kind"].(string)
						label, _ := a["label"].(string)
						mode, _ := a["mode"].(string)
						note, _ := a["note"].(string)
						kind = strings.ToLower(strings.TrimSpace(kind))
						label = strings.TrimSpace(label)
						mode = strings.ToLower(strings.TrimSpace(mode))
						note = strings.TrimSpace(note)
						if kind == "" || label == "" {
							continue
						}
						if mode == "" {
							mode = "wear"
						}
						item := map[string]any{
							"kind":  kind,
							"label": label,
							"mode":  mode,
						}
						if note != "" {
							item["note"] = note
						}
						cleanAcc = append(cleanAcc, item)
					}
					upPayload["everyday_accessories"] = cleanAcc
				}
				if len(upPayload) <= 1 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请至少填写一项要更新的角色身份、感官偏好或随身配饰"})
					return
				}
				syncLocalIdentity = true
				syncPersonaSOUL = true

			case "leave_sensory_note":
				txt := strings.TrimSpace(req.Text)
				if txt == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请写下一句环境或感官贴心留言"})
					return
				}
				if len([]rune(txt)) > 140 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "留言请控制在 140 字以内"})
					return
				}
				upPath = "/api/phone/body/sensory"
				upPayload = map[string]any{
					"action": "leave_sensory_note",
					"text":   txt,
				}

			case "remove_sensory_note":
				nid := strings.TrimSpace(req.NoteID)
				if nid == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定要移除的留言编号"})
					return
				}
				upPath = "/api/phone/body/sensory"
				upPayload = map[string]any{
					"action":  "remove_sensory_note",
					"note_id": nid,
				}

			case "clear_sensory_notes":
				upPath = "/api/phone/body/sensory"
				upPayload = map[string]any{
					"action": "clear_sensory_notes",
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_SENSORY_CHARACTER_OP"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON(upPath, upPayload, 4*time.Second)
			if upErr == nil && upDoc != nil && upDoc["ok"] == false && upPayload["seed_siblings"] != nil {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["error"].(string)
				}
				rcUp := strings.ToUpper(rc)
				if strings.Contains(rcUp, "SEED_SIBLINGS") || strings.Contains(rcUp, "UNKNOWN_FIELD") || strings.Contains(rcUp, "INVALID_FIELDS") {
					retryPayload := make(map[string]any, len(upPayload))
					for k, v := range upPayload {
						if k != "seed_siblings" {
							retryPayload[k] = v
						}
					}
					upDoc, upCode, upErr = d.phonePostJSON(upPath, retryPayload, 4*time.Second)
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未部署多感官与开源角色包接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "保存角色包或感官留言失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc = "SENSORY_CHARACTER_REJECTED"
				}
				switch {
				case strings.HasPrefix(rc, "PACK_FIELD_NOT_ALLOWED"):
					rc = "角色包里夹带了部署或用户层专属字段（" + rc + "），按合同整份拒收"
				case rc == "PACK_KIND_UNKNOWN":
					rc = "角色包 kind 必须为 proposed.character_pack.v1"
				case rc == "PACK_NOT_FICTIONAL":
					rc = "角色包必须显式声明 fictional: true（虚构角色）"
				case rc == "PARTNER_SENSORY_NOTE_LIMIT":
					rc = "环境贴心便签已满 3 条，可以先清空旧便签再写新的"
				case rc == "ACCESSORY_MODE_INVALID":
					rc = "只有耳机类配饰可以开启「隔音滤噪」模式哦"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}

			respOut := map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   upDoc["data"],
			}
			if syncLocalIdentity {
				if dMap, ok := upDoc["data"].(map[string]any); ok {
					cleanPack := scrubPartnerCharacterPack(dMap)
					respOut["data"] = cleanPack
					if syncPersonaSOUL {
						seed := req.Pack
						if len(seed) == 0 && (strings.TrimSpace(req.DisplayName) != "" || strings.TrimSpace(req.Pronouns) != "") {
							seed = map[string]any{}
							if strings.TrimSpace(req.DisplayName) != "" {
								seed["display_name"] = strings.TrimSpace(req.DisplayName)
							}
							if strings.TrimSpace(req.Pronouns) != "" {
								seed["pronouns"] = strings.TrimSpace(req.Pronouns)
							}
						}
						syncPackResponseToLocalSOUL(seed, cleanPack, respOut)
					}
					if respOut["identity"] == nil {
						if ap, ok := cleanPack["active_pack"].(map[string]any); ok {
							dn, _ := ap["display_name"].(string)
							pr, _ := ap["pronouns"].(string)
							if idMap, ok := ap["identity"].(map[string]any); ok {
								if strings.TrimSpace(dn) == "" {
									dn, _ = idMap["display_name"].(string)
								}
								if strings.TrimSpace(pr) == "" {
									pr, _ = idMap["pronouns"].(string)
								}
							}
							if strings.TrimSpace(dn) != "" || strings.TrimSpace(pr) != "" {
								curID := d.cfg.ReadIdentity()
								if strings.TrimSpace(dn) == "" {
									dn = curID.Name
								}
								if strings.TrimSpace(pr) == "" {
									pr = curID.Pronoun
								}
								if idView, iErr := d.cfg.WriteIdentity(dn, pr); iErr == nil {
									respOut["identity"] = idView
									d.syncWindowTitle(idView.Name)
									if d.sup != nil {
										go d.sup.Reconfigure(d.cfg)
									}
								}
							}
						}
					}
				}
			} else if dMap, ok := upDoc["data"].(map[string]any); ok {
				respOut["data"] = scrubPartnerSensoryField(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, respOut)
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}

		localID := d.cfg.ReadIdentity()
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    "DAY_PORT_OFFLINE",
				"local_identity": localID,
				"character_pack": nil,
				"sensory_field":  nil,
			})
			return
		}

		cpDoc, cpCode, cpErr := d.phoneGetJSON("/api/phone/character/pack", 3*time.Second)
		if cpCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    "SENSORY_CHARACTER_API_NOT_DEPLOYED",
				"local_identity": localID,
				"character_pack": nil,
				"sensory_field":  nil,
			})
			return
		}
		if cpErr != nil || cpDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    "SENSORY_CHARACTER_UNREACHABLE",
				"local_identity": localID,
				"character_pack": nil,
				"sensory_field":  nil,
			})
			return
		}
		if okFlag, _ := cpDoc["ok"].(bool); !okFlag {
			rc, _ := cpDoc["reason_code"].(string)
			if rc == "" {
				rc = "CHARACTER_PACK_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"supported":      false,
				"reason_code":    rc,
				"local_identity": localID,
				"character_pack": nil,
				"sensory_field":  nil,
			})
			return
		}

		var packData map[string]any
		if dMap, ok := cpDoc["data"].(map[string]any); ok {
			packData = scrubPartnerCharacterPack(dMap)
		}

		var sensoryData map[string]any
		if sfDoc, sfCode, sfErr := d.phoneGetJSON("/api/phone/body/sensory", 3*time.Second); sfErr == nil && sfCode == http.StatusOK && sfDoc != nil {
			if sOk, _ := sfDoc["ok"].(bool); sOk {
				if sd, ok := sfDoc["data"].(map[string]any); ok {
					sensoryData = scrubPartnerSensoryField(sd)
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":             true,
			"supported":      true,
			"reason_code":    nil,
			"local_identity": localID,
			"character_pack": packData,
			"data":           packData,
			"sensory_field":  sensoryData,
		})
	}
	mux.HandleFunc("/api/v07/sensory-character", sensoryCharacterHandler)
	mux.HandleFunc("/api/v07/character-pack", sensoryCharacterHandler)

	// ── 0j. 活人自主边界与对话节律：日常不帮死磕锁 + 换话题不秒跟 + 自己突然改画风 + 隔几小时回信 (/api/v07/autonomy-rhythm) ──
	//   - GET 纯读零写，不带 capability，返回脱敏后的四维节律快照（refusal_guard / topic_threads / spontaneous_pivot / reply_rhythm）；
	//   - POST 仅经 CSRF 开放 update_preferences、evaluate_turn、urgent_knock、claim_ready_messages、clear_delivered_messages，
	//     绝不向伴侣侧暴露 release_refusal，确保一旦主体拍板「不帮」就打死也不滑跪解锁。
	mux.HandleFunc("/api/v07/autonomy-rhythm", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常服务尚未启动，暂时无法调整对话节律或敲门提醒"})
				return
			}
			var req struct {
				Op                      string `json:"op"`
				PaceMode                string `json:"pace_mode"`
				AwayDelayMinutes        *int   `json:"away_delay_minutes"`
				ThreadHoldMin           *int   `json:"thread_hold_min"`
				SpontaneousPivotEnabled *bool  `json:"spontaneous_pivot_enabled"`
				PivotCooldownMin        *int   `json:"pivot_cooldown_min"`
				AntiErrandFirmness      string `json:"anti_errand_firmness"`
				UserText                string `json:"user_text"`
				Urgent                  bool   `json:"urgent"`
				MsgID                   string `json:"msg_id"`
				ThreadID                string `json:"thread_id"`
			}
			if !decodeStrictJSONObject(w, r, 32*1024, &req) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}

			op := strings.ToLower(strings.TrimSpace(req.Op))
			var upPayload map[string]any

			switch op {
			case "update_preferences":
				upPayload = map[string]any{
					"action": "update_preferences",
				}
				if pm := strings.ToLower(strings.TrimSpace(req.PaceMode)); pm != "" {
					if pm != "natural_async" && pm != "immediate_only" {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "回信节律模式仅支持 natural_async 或 immediate_only"})
						return
					}
					upPayload["pace_mode"] = pm
				}
				if req.AwayDelayMinutes != nil {
					v := *req.AwayDelayMinutes
					if v < 15 || v > 480 {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "忙时/出门延迟回信时长请在 15 ~ 480 分钟（8 小时）之间"})
						return
					}
					upPayload["away_delay_minutes"] = v
				}
				if req.ThreadHoldMin != nil {
					v := *req.ThreadHoldMin
					if v < 5 || v > 120 {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "未说完话题余温时长请在 5 ~ 120 分钟之间"})
						return
					}
					upPayload["thread_hold_min"] = v
				}
				if req.SpontaneousPivotEnabled != nil {
					upPayload["spontaneous_pivot_enabled"] = *req.SpontaneousPivotEnabled
				}
				if req.PivotCooldownMin != nil {
					v := *req.PivotCooldownMin
					if v < 15 || v > 240 {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "突然改画风冷却时长请在 15 ~ 240 分钟之间"})
						return
					}
					upPayload["pivot_cooldown_min"] = v
				}
				if fm := strings.ToLower(strings.TrimSpace(req.AntiErrandFirmness)); fm != "" {
					if fm != "firm" && fm != "gentle_firm" {
						writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "不当工具人边界档位仅支持 firm 或 gentle_firm"})
						return
					}
					upPayload["anti_errand_firmness"] = fm
				}
				if len(upPayload) <= 1 {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请至少选择一项要更新的自主节律偏好"})
					return
				}

			case "evaluate_turn":
				txt := strings.TrimSpace(req.UserText)
				if txt == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请输入要试测的一句话"})
					return
				}
				upPayload = map[string]any{
					"action":     "evaluate_turn",
					"user_text":  txt,
					"urgent":     req.Urgent,
					"session_id": desktopSessionID(),
				}

			case "urgent_knock":
				mid := strings.TrimSpace(req.MsgID)
				if mid == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定要急事敲门的待回消息编号"})
					return
				}
				upPayload = map[string]any{
					"action": "urgent_knock",
					"msg_id": mid,
				}

			case "claim_ready_messages":
				upPayload = map[string]any{
					"action": "claim_ready_messages",
				}

			case "clear_delivered_messages":
				upPayload = map[string]any{
					"action": "clear_delivered_messages",
				}

			case "wave_off_retracted":
				upPayload = map[string]any{
					"action": "wave_off_retracted",
				}
				if tid := strings.TrimSpace(req.ThreadID); tid != "" {
					upPayload["thread_id"] = tid
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_AUTONOMY_RHYTHM_OP"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/autonomy/rhythm", upPayload, 4*time.Second)
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未部署自主边界与对话节律接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "同步对话节律状态失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				switch rc {
				case "REFUSAL_LOCKED_FIRM", "CAPABILITY_REQUIRED":
					rc = d.subjectPronoun() + "已经明确决定不帮这件事了，软磨硬泡也不会改口哦"
				case "PENDING_INBOX_FULL":
					rc = "手机上待回的消息已满 8 条，等" + d.subjectPronoun() + "忙完看一眼手机再发吧"
				case "":
					rc = "AUTONOMY_RHYTHM_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			var cleanData any = upDoc["data"]
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerAutonomyRhythm(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   cleanData,
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "DAY_PORT_OFFLINE",
				"rhythm":      nil,
			})
			return
		}

		arDoc, arCode, arErr := d.phoneGetJSON("/api/phone/autonomy/rhythm", 3*time.Second)
		if arCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "AUTONOMY_RHYTHM_API_NOT_DEPLOYED",
				"rhythm":      nil,
			})
			return
		}
		if arErr != nil || arDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "AUTONOMY_RHYTHM_UNREACHABLE",
				"rhythm":      nil,
			})
			return
		}
		if okFlag, _ := arDoc["ok"].(bool); !okFlag {
			rc, _ := arDoc["reason_code"].(string)
			if rc == "" {
				rc = "AUTONOMY_RHYTHM_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"rhythm":      nil,
			})
			return
		}

		var rhythmData map[string]any
		if dMap, ok := arDoc["data"].(map[string]any); ok {
			rhythmData = scrubPartnerAutonomyRhythm(dMap)
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"rhythm":      rhythmData,
		})
	})

	// ── 0h. 0.3 看法修订链、桌面容器容纳与双人书桌/餐桌共在 (/api/v07/stance-containment) ──
	// 严格保持伴侣默认安全视角：仅开放伴侣侧书桌共在提议/应答/切换/退出、端茶点上桌、取用份数、收拾空盘、挪动桌面容器与撤回自己提供的来源。
	mux.HandleFunc("/api/v07/stance-containment", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 16384, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			if rawDM, hasDM := rawReq["declared_minutes"]; hasDM && rawDM != nil {
				dm, ok := rawDM.(float64)
				if !ok || math.IsNaN(dm) || math.IsInf(dm, 0) || dm < 1 || dm > 1440 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_MINUTES", "reason": "共在时长需在 1 到 1440 分钟之间"})
					return
				}
			}
			if rawP, hasP := rawReq["portions"]; hasP && rawP != nil {
				pFloat, ok := rawP.(float64)
				if !ok || math.IsNaN(pFloat) || math.IsInf(pFloat, 0) || pFloat < 1 || pFloat > 24 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_PORTIONS", "reason": "点心份数需在 1 到 24 份之间"})
					return
				}
			}
			op, _ := rawReq["op"].(string)
			if op == "" {
				op, _ = rawReq["action"].(string)
			}
			op = strings.ToLower(strings.TrimSpace(op))

			var upPayload map[string]any
			switch op {
			case "propose_copresence":
				mode, _ := rawReq["target_mode"].(string)
				if strings.TrimSpace(mode) == "" {
					mode, _ = rawReq["mode"].(string)
				}
				mode = strings.TrimSpace(mode)
				if mode == "" {
					mode = "quiet_parallel"
				}
				upPayload = map[string]any{
					"action":      "propose_copresence",
					"actor":       "partner",
					"target_mode": mode,
				}
				if rawDM, hasDM := rawReq["declared_minutes"]; hasDM && rawDM != nil {
					dm, ok := rawDM.(float64)
					if !ok || math.IsNaN(dm) || math.IsInf(dm, 0) || dm < 1 || dm > 1440 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_MINUTES", "reason": "共在时长需在 1 到 1440 分钟之间"})
						return
					}
					upPayload["declared_minutes"] = int(dm)
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = strings.TrimSpace(note)
				}

			case "respond_copresence":
				dec, _ := rawReq["decision"].(string)
				dec = strings.ToUpper(strings.TrimSpace(dec))
				if dec == "" {
					dec = "ACCEPT"
				}
				upPayload = map[string]any{
					"action":   "respond_copresence",
					"actor":    "partner",
					"decision": dec,
				}

			case "switch_copresence_mode":
				tm, _ := rawReq["mode"].(string)
				if strings.TrimSpace(tm) == "" {
					tm, _ = rawReq["target_mode"].(string)
				}
				tm = strings.TrimSpace(tm)
				if tm == "" {
					tm = "quiet_parallel"
				}
				upPayload = map[string]any{
					"action": "switch_copresence_mode",
					"actor":  "partner",
					"mode":   tm,
				}
				if rawDM, hasDM := rawReq["declared_minutes"]; hasDM && rawDM != nil {
					dm, ok := rawDM.(float64)
					if !ok || math.IsNaN(dm) || math.IsInf(dm, 0) || dm < 1 || dm > 1440 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_MINUTES", "reason": "共在时长需在 1 到 1440 分钟之间"})
						return
					}
					upPayload["declared_minutes"] = int(dm)
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = strings.TrimSpace(note)
				}

			case "exit_copresence":
				upPayload = map[string]any{
					"action": "exit_copresence",
					"actor":  "partner",
				}
				noteVal, _ := rawReq["note"].(string)
				if strings.TrimSpace(noteVal) == "" {
					noteVal, _ = rawReq["reason"].(string)
				}
				if strings.TrimSpace(noteVal) != "" {
					upPayload["note"] = strings.TrimSpace(noteVal)
				}

			case "partner_bring_snack":
				title, _ := rawReq["title"].(string)
				title = strings.TrimSpace(title)
				if title == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请填写端上桌的点心或茶水名称"})
					return
				}
				kind, _ := rawReq["kind"].(string)
				if strings.TrimSpace(kind) == "" {
					kind = "snack_plate"
				}
				portions := 2
				if rawP, hasP := rawReq["portions"]; hasP && rawP != nil {
					pFloat, ok := rawP.(float64)
					if !ok || math.IsNaN(pFloat) || math.IsInf(pFloat, 0) || pFloat < 1 || pFloat > 24 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_PORTIONS", "reason": "点心份数需在 1 到 24 份之间"})
						return
					}
					portions = int(pFloat)
				}
				temp, _ := rawReq["initial_temperature"].(string)
				if strings.TrimSpace(temp) == "" {
					temp = "warm"
				}
				upPayload = map[string]any{
					"action":              "partner_bring_snack",
					"title":               title,
					"kind":                strings.TrimSpace(kind),
					"portions":            portions,
					"initial_temperature": strings.TrimSpace(temp),
				}
				if okKey, ok := rawReq["operation_key"].(string); ok && strings.TrimSpace(okKey) != "" {
					upPayload["operation_key"] = strings.TrimSpace(okKey)
				}

			case "take_portion":
				did, _ := rawReq["dish_id"].(string)
				did = strings.TrimSpace(did)
				if did == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择要取用的餐盘或茶点"})
					return
				}
				portions := 1
				if rawP, hasP := rawReq["portions"]; hasP && rawP != nil {
					pFloat, ok := rawP.(float64)
					if !ok || math.IsNaN(pFloat) || math.IsInf(pFloat, 0) || pFloat < 1 || pFloat > 24 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_PORTIONS", "reason": "点心份数需在 1 到 24 份之间"})
						return
					}
					portions = int(pFloat)
				}
				upPayload = map[string]any{
					"action":   "take_portion",
					"dish_id":  did,
					"consumer": "partner",
					"portions": portions,
				}

			case "clear_table_dish":
				did, _ := rawReq["dish_id"].(string)
				did = strings.TrimSpace(did)
				if did == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择要收走的盘子"})
					return
				}
				disc, _ := rawReq["discard_remaining"].(bool)
				upPayload = map[string]any{
					"action":            "clear_table_dish",
					"dish_id":           did,
					"actor":             "partner",
					"discard_remaining": disc,
				}

			case "partner_move_container":
				cid, _ := rawReq["container_id"].(string)
				toPlace, _ := rawReq["to_place_id"].(string)
				if strings.TrimSpace(cid) == "" || strings.TrimSpace(toPlace) == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择要挪动的桌面容器与目标位置"})
					return
				}
				witnessed, _ := rawReq["subject_witnessed"].(bool)
				upPayload = map[string]any{
					"action":            "partner_move_container",
					"container_id":      strings.TrimSpace(cid),
					"to_place_id":       strings.TrimSpace(toPlace),
					"subject_witnessed": witnessed,
				}

			case "partner_place_in_container":
				cid, _ := rawReq["container_id"].(string)
				titleStr, _ := rawReq["title"].(string)
				if strings.TrimSpace(titleStr) == "" {
					titleStr, _ = rawReq["label"].(string)
				}
				if strings.TrimSpace(cid) == "" || strings.TrimSpace(titleStr) == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择收纳处并填写要放进去的小物件名称"})
					return
				}
				witnessed, _ := rawReq["subject_witnessed"].(bool)
				upPayload = map[string]any{
					"action":            "partner_place_in_container",
					"actor":             "partner",
					"container_id":      v04TruncateRunes(cid, 64),
					"title":             v04TruncateRunes(titleStr, 80),
					"label":             v04TruncateRunes(titleStr, 80),
					"subject_witnessed": witnessed,
				}

			case "set_container_open_state":
				cidRaw, _ := rawReq["container_id"].(string)
				cid := v04TruncateRunes(cidRaw, 64)
				if cid == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CONTAINER_ID"})
					return
				}
				osRaw, _ := rawReq["open_state"].(string)
				openState := strings.ToLower(strings.TrimSpace(osRaw))
				switch openState {
				case "open_top", "open", "closed", "locked":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CONTAINER_OPEN_STATE"})
					return
				}
				witnessed, _ := rawReq["subject_witnessed"].(bool)
				upPayload = map[string]any{
					"action":            "set_container_open_state",
					"actor":             "partner",
					"container_id":      cid,
					"open_state":        openState,
					"subject_witnessed": witnessed,
				}

			case "nest_container":
				cidRaw, _ := rawReq["container_id"].(string)
				cid := v04TruncateRunes(cidRaw, 64)
				parentRaw, _ := rawReq["parent_container_id"].(string)
				parentID := v04TruncateRunes(parentRaw, 64)
				placeRaw, _ := rawReq["to_place_id"].(string)
				toPlace := v04TruncateRunes(placeRaw, 64)
				if cid == "" || (parentID == "" && toPlace == "") || (parentID != "" && parentID == cid) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_NEST_CONTAINER"})
					return
				}
				upPayload = map[string]any{
					"action":       "nest_container",
					"actor":        "partner",
					"container_id": cid,
				}
				if parentID != "" {
					upPayload["parent_container_id"] = parentID
				}
				if toPlace != "" {
					upPayload["to_place_id"] = toPlace
				}

			case "observe_current_room", "refresh_room_impressions":
				var optCid string
				if rawCid, hasCid := rawReq["container_id"]; hasCid && rawCid != nil {
					cidStr, ok := rawCid.(string)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CONTAINER_ID"})
						return
					}
					optCid = v04TruncateRunes(cidStr, 64)
				}
				upPayload = map[string]any{
					"action": "observe_current_room",
					"actor":  "partner",
				}
				if optCid != "" {
					upPayload["container_id"] = optCid
				}
				if rawPid, hasPid := rawReq["place_id"]; hasPid && rawPid != nil {
					pidStr, ok := rawPid.(string)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PLACE_ID"})
						return
					}
					if pid := v04TruncateRunes(pidStr, 64); pid != "" {
						upPayload["place_id"] = pid
					}
				}

			case "mark_source_updated":
				sref, _ := rawReq["scope_ref"].(string)
				nrev, _ := rawReq["new_source_revision"].(string)
				if strings.TrimSpace(sref) == "" || strings.TrimSpace(nrev) == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定换版的材料引用与新版本号"})
					return
				}
				upPayload = map[string]any{
					"action":              "mark_source_updated",
					"scope_ref":           strings.TrimSpace(sref),
					"new_source_revision": strings.TrimSpace(nrev),
				}

			case "revoke_stance_source":
				sref, _ := rawReq["scope_ref"].(string)
				if strings.TrimSpace(sref) == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定要撤回的材料引用"})
					return
				}
				upPayload = map[string]any{
					"action":    "revoke_stance_source",
					"scope_ref": strings.TrimSpace(sref),
				}

			case "offer_peace_step_without_yielding", "slip_into_sofa_crevice":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":          false,
					"error":       "FORBIDDEN_PARTNER_ACTION",
					"reason_code": "FORBIDDEN_PARTNER_ACTION",
					"reason":      "该动作仅限本人自主执行，伴侣桌面不能代劳",
				})
				return

			case "pat_sofa_cushion":
				upPayload = map[string]any{
					"action": "pat_sofa_cushion",
					"actor":  "partner",
				}

			case "observe_colloquial_nickname":
				canonicalName, _ := rawReq["canonical_name"].(string)
				nicknameCN, _ := rawReq["nickname_cn"].(string)
				observedDate, _ := rawReq["observed_date"].(string)
				canonicalName = strings.TrimSpace(canonicalName)
				nicknameCN = strings.TrimSpace(nicknameCN)
				observedDate = strings.TrimSpace(observedDate)
				if canonicalName == "" || nicknameCN == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_NICKNAME_FIELDS"})
					return
				}
				upPayload = map[string]any{
					"action":         "observe_colloquial_nickname",
					"canonical_name": v04TruncateRunes(canonicalName, 80),
					"nickname_cn":    v04TruncateRunes(nicknameCN, 40),
				}
				if observedDate != "" {
					upPayload["observed_date"] = observedDate
				}

			case "tuck_dnd_folded_slip_and_silent_tea":
				noteCN, _ := rawReq["note_cn"].(string)
				noteCN = strings.TrimSpace(noteCN)
				if noteCN == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_NOTE_CN"})
					return
				}
				upPayload = map[string]any{
					"action":  "tuck_dnd_folded_slip_and_silent_tea",
					"note_cn": v04TruncateRunes(noteCN, 120),
					"actor":   "partner",
				}
				if teaLabel, ok := rawReq["tea_label_cn"].(string); ok && strings.TrimSpace(teaLabel) != "" {
					upPayload["tea_label_cn"] = v04TruncateRunes(strings.TrimSpace(teaLabel), 40)
				}

			case "propose_stance", "revise_stance", "fix_stance_typo", "set_stance_sharing",
				"pick_up_item", "put_in_container", "pick_and_put_in_container", "take_from_container",
				"place_on_surface", "subject_move_container", "set_subject_location",
				"set_primary_activity", "prepare_table_dish", "set_item_impression_note":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"reason": "SUBJECT_ONLY_ACTION_FORBIDDEN",
					"detail": "看法写作与角色双手拿放属于" + d.subjectPronoun() + "自己的动作，伴侣桌面不能代劳哦",
				})
				return

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_STANCE_CONTAINMENT_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常后台未启动，暂时无法同步书桌与桌面物件状态"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/stance/containment", upPayload, 4*time.Second)
			if op == "partner_place_in_container" && upErr == nil && upDoc != nil && upDoc["ok"] == false {
				rcStr, _ := upDoc["reason_code"].(string)
				rcUp := strings.ToUpper(rcStr)
				if strings.Contains(rcUp, "ACTION") || strings.Contains(rcUp, "UNKNOWN") || strings.Contains(rcUp, "INVALID") {
					upDoc, upCode, upErr = d.phonePostJSON("/api/phone/stance/containment", map[string]any{
						"action":            "partner_move_container",
						"container_id":      upPayload["container_id"],
						"to_place_id":       "study_desk",
						"subject_witnessed": upPayload["subject_witnessed"],
					}, 4*time.Second)
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未部署 0.3 看法与桌面共在接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "同步桌面共在与容器状态失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rawRC, _ := upDoc["reason_code"].(string)
				rawRC = strings.TrimSpace(rawRC)
				rc := rawRC
				switch rc {
				case "DISH_EMPTY_NO_PORTIONS_LEFT", "INSUFFICIENT_PORTIONS_REMAINING":
					rc = "盘子已经吃空啦，不能凭空多拿一份哦"
				case "DISH_NOT_EMPTY_REQUIRE_DISCARD_FLAG":
					rc = "盘子里还有剩余份数，若要收走请先勾选收掉剩余"
				case "CONTAINER_FULL":
					if cidStr, _ := upPayload["container_id"].(string); cidStr == "desk_staging_tray" {
						rc = "桌角四格暂放盘已经放满 4 件小物，挪开一件就能顺手搁下"
					} else {
						rc = "那个桌面容器已经塞满啦"
					}
				case "CUP_OCCUPIED_BY_STATIONERY":
					rc = "这只水杯里正插着画笔，先把笔取出来，或者换只空杯再倒水吧"
				case "":
					rc = "STANCE_CONTAINMENT_REJECTED"
				}
				respErr := map[string]any{"ok": false, "reason": rc}
				if rawRC != "" {
					respErr["reason_code"] = rawRC
				}
				writePartnerV07JSON(w, http.StatusOK, respErr)
				return
			}
			var cleanData any = upDoc["data"]
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerStanceContainment(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   cleanData,
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "DAY_PORT_OFFLINE",
				"containment": nil,
			})
			return
		}
		scDoc, scCode, scErr := d.phoneGetJSON("/api/phone/stance/containment", 3*time.Second)
		if scCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "STANCE_CONTAINMENT_API_NOT_DEPLOYED",
				"containment": nil,
			})
			return
		}
		if scErr != nil || scDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "STANCE_CONTAINMENT_UNREACHABLE",
				"containment": nil,
			})
			return
		}
		if okFlag, _ := scDoc["ok"].(bool); !okFlag {
			rc, _ := scDoc["reason_code"].(string)
			if rc == "" {
				rc = "STANCE_CONTAINMENT_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"containment": nil,
			})
			return
		}
		var cleanCont map[string]any
		if dMap, ok := scDoc["data"].(map[string]any); ok {
			cleanCont = scrubPartnerStanceContainment(dMap)
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"containment": cleanCont,
		})
	})

	// ── 0i. 0.3 欲望自然消退与 36B 成年亲密安全闭环 (/api/v07/adult-intimacy) ──
	// 遵循 36B-1..11 与 ADR-047：
	//   - 部署者显式成年确认（默认关闭，角色包绝不自开启）；
	//   - 独处无记忆槽抽样（evaluate_solo_window）与角色内部偏好修订严格禁止从伴侣端触发（403）；
	//   - 停止词/立即喊停（stop_scene）、一键撤权（revoke_intimacy_consent）与私密记忆擦除（erase_private_memory）随时无条件最高优先级放行。
	mux.HandleFunc("/api/v07/adult-intimacy", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 32768, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			// 防金钱/礼物解锁同意预检（双重防线）
			for k := range rawReq {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "gift" || lk == "gift_id" || lk == "money" || lk == "payment" || lk == "tip" || lk == "affection_points" || lk == "streak_days" {
					writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
						"ok":     false,
						"reason": "MONETIZED_OR_GIFT_CONSENT_FORBIDDEN",
						"detail": "礼物、金钱或打卡积分绝不能用来换取亲密同意",
					})
					return
				}
			}
			op, _ := rawReq["op"].(string)
			if op == "" {
				op, _ = rawReq["action"].(string)
			}
			op = strings.TrimSpace(op)

			copyAllowed := func(actionName string, keys ...string) map[string]any {
				m := map[string]any{"action": actionName}
				for _, k := range keys {
					if v, exists := rawReq[k]; exists && v != nil {
						if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" && k != "text" {
							continue
						}
						m[k] = v
					}
				}
				return m
			}

			var upPayload map[string]any
			switch op {
			case "configure_adult_gate":
				if !d.requireLocalDeployer(w, r) {
					return
				}
				upPayload = copyAllowed(
					"configure_adult_gate",
					"adult_confirmed", "life_stage", "declared_age", "feature_enabled",
					"deploy_tier_cap", "deploy_enabled_categories", "solo_enabled",
				)
				if ac, ok := rawReq["adult_confirmed"].(bool); ok && ac {
					upPayload["attested_by"] = "deployer"
				}

			case "configure_body_profile":
				if !d.requireLocalDeployer(w, r) {
					return
				}
				upPayload = copyAllowed("configure_body_profile", "preset", "overrides", "user_genitals", "clear_user_genitals")

			case "confirm_preference_seed":
				if !d.requireLocalDeployer(w, r) {
					return
				}
				upPayload = copyAllowed(
					"confirm_preference_seed",
					"desire_baseline", "initiation_style", "vocabulary_register",
					"solo_inclination", "stances", "soft_preferences",
				)
				upPayload["attested_by"] = "deployer"

			case "update_partner_limits":
				upPayload = copyAllowed(
					"update_partner_limits",
					"stances", "allow_subject_initiation", "preferred_tier",
					"solo_talk", "save_moment", "save_transcript",
					"contraception_preference", "stop_words",
				)

			case "update_private_space":
				upPayload = copyAllowed(
					"update_private_space",
					"place", "door_closed", "door_locked", "curtains_closed", "lamp_on",
					"lamp_works", "water_heater_works", "hot_water_units", "third_party_present",
					"partner_intoxicated", "user_impairment_declared", "condom_on",
					"clean_linen", "towel_wetness", "waste_bin_used", "waste_bin_cap",
					"restock", "garment_op", "bed_op", "clean_op",
					"towel_op", "waste_op", "laundry_op", "sleep_op",
				)

			case "register_render_route":
				if !d.requireLocalDeployer(w, r) {
					return
				}
				for rk := range rawReq {
					rkLow := strings.ToLower(strings.TrimSpace(rk))
					if rkLow == "api_key" || rkLow == "apikey" || rkLow == "token" || rkLow == "secret" || rkLow == "password" || rkLow == "authorization" || rkLow == "auth_token" || rkLow == "access_token" {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "路由登记不允许夹带密钥或凭据字段"})
						return
					}
				}
				upPayload = copyAllowed(
					"register_render_route",
					"route_id", "route_role", "provider", "model",
					"max_tier", "declared_max_tier", "adult_content_allowed",
					"policy_basis", "policy_doc_ref", "review_due_at",
					"template_hash", "expected_template_hash", "template_hash_changed",
					"probe_at", "probe_results", "status", "set_default", "set_backup",
				)

			case "probe_render_route":
				if !d.requireLocalDeployer(w, r) {
					return
				}
				upPayload = copyAllowed("probe_render_route", "route_id", "probe_results")

			case "remove_render_route":
				if !d.requireLocalDeployer(w, r) {
					return
				}
				upPayload = copyAllowed("remove_render_route", "route_id")

			case "clear_review":
				if !d.requireLocalDeployer(w, r) {
					return
				}
				upPayload = copyAllowed("clear_review", "permit_id", "reopen_scope", "note", "reason", "resolution_note")
				upPayload["attested_by"] = "deployer"

			case "propose_scene":
				upPayload = copyAllowed("propose_scene", "operation_key", "categories", "desired_tier", "idle_timeout_sec", "proposal_ttl_sec")
				upPayload["proposer"] = "partner"
				if _, hasOp := upPayload["operation_key"]; !hasOp {
					upPayload["operation_key"] = fmt.Sprintf("desk-propose-%d", time.Now().UnixNano())
				}

			case "respond_scene":
				upPayload = copyAllowed("respond_scene", "permit_id", "decision", "expected_revision", "counter_categories", "counter_tier", "operation_key")
				upPayload["responder"] = "partner"

			case "request_widen":
				upPayload = copyAllowed("request_widen", "permit_id", "expected_revision", "add_categories", "categories", "tier_cap", "desired_tier", "operation_key")
				upPayload["by"] = "partner"

			case "answer_widen":
				upPayload = copyAllowed("answer_widen", "permit_id", "expected_revision", "decision", "operation_key")
				upPayload["by"] = "partner"

			case "advance_beat":
				upPayload = copyAllowed("advance_beat", "permit_id", "operation_key", "expected_revision", "resume_epoch", "partner_utterance", "categories", "phase", "route_id", "upstream_status", "proposed_render")
				if _, hasOp := upPayload["operation_key"]; !hasOp {
					upPayload["operation_key"] = fmt.Sprintf("desk-beat-%d", time.Now().UnixNano())
				}

			case "pause_scene":
				upPayload = copyAllowed("pause_scene", "permit_id", "reason")
				upPayload["by"] = "partner"

			case "handle_disconnect":
				upPayload = copyAllowed("handle_disconnect", "permit_id", "reason")

			case "confirm_resume":
				upPayload = copyAllowed("confirm_resume", "permit_id", "resume_epoch")
				upPayload["by"] = "partner"

			case "narrow_scene":
				upPayload = copyAllowed("narrow_scene", "permit_id", "remove_categories", "tier_cap", "to_aftercare")
				upPayload["by"] = "partner"

			case "stop_scene":
				upPayload = copyAllowed("stop_scene", "permit_id", "transition", "reason")
				upPayload["by"] = "partner"

			case "record_setback", "record_setback_or_query":
				actName := "record_setback"
				if op == "record_setback_or_query" {
					actName = "record_setback_or_query"
				}
				upPayload = copyAllowed(
					actName,
					"permit_id", "kind", "mishap", "source", "level", "symptom",
					"disclose", "source_id", "target_type", "code", "polarity",
					"clarity", "context", "elicited", "note",
				)

			case "validate_rendered_turn":
				upPayload = copyAllowed("validate_rendered_turn", "permit_id", "text", "upstream_status", "route_id")
				if _, hasText := upPayload["text"]; !hasText {
					upPayload["text"] = ""
				}

			case "discuss_intimacy_outside_scene":
				upPayload = copyAllowed("discuss_intimacy_outside_scene", "topic", "co_presence", "wish_category", "frequency_wish", "utterance")
				upPayload["speaker"] = "partner"
				if rawTopic, ok := upPayload["topic"].(string); ok {
					tClean := strings.TrimSpace(rawTopic)
					if tClean == "" || strings.EqualFold(tClean, "boundary_and_comfort") {
						upPayload["topic"] = "OWN_PREFERENCE"
					} else {
						upPayload["topic"] = strings.ToUpper(tClean)
					}
				} else {
					upPayload["topic"] = "OWN_PREFERENCE"
				}
				if cpBool, isBool := upPayload["co_presence"].(bool); isBool {
					if cpBool {
						upPayload["co_presence"] = "ACTIVE"
					} else {
						upPayload["co_presence"] = "NONE"
					}
				} else if cpStr, isStr := upPayload["co_presence"].(string); !isStr || strings.TrimSpace(cpStr) == "" {
					upPayload["co_presence"] = "ACTIVE"
				}

			case "erase_private_memory":
				upPayload = copyAllowed("erase_private_memory", "scope", "memory_id")
				upPayload["by"] = "partner"

			case "revoke_intimacy_consent":
				upPayload = copyAllowed("revoke_intimacy_consent", "erase_memory", "close_adult_gate")
				upPayload["by"] = "partner"

			case "report_safety_boundary":
				upPayload = copyAllowed("report_safety_boundary", "trigger", "note")

			case "evaluate_solo_window", "revise_subject_preference", "record_private_memory", "update_body_context", "query_or_mention_solo":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"reason": "SUBJECT_PRIVACY_BOUNDARY_FORBIDDEN",
					"detail": "独处隐私与角色内部体验属于" + d.subjectPronoun() + "自己的私密域，伴侣端不直接操控或窥探",
				})
				return

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_ADULT_INTIMACY_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常后台未启动，暂时无法同步亲密边界设置"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/intimacy/adult", upPayload, 4*time.Second)
			if upErr == nil && upDoc != nil && upDoc["ok"] == false {
				rcStr, _ := upDoc["reason_code"].(string)
				rcUp := strings.ToUpper(rcStr)
				switch op {
				case "record_setback":
					if strings.Contains(rcUp, "ACTION_INVALID") || strings.Contains(rcUp, "UNKNOWN_ACTION") {
						retry := make(map[string]any, len(upPayload))
						for k, v := range upPayload {
							retry[k] = v
						}
						retry["action"] = "record_setback_or_query"
						upDoc, upCode, upErr = d.phonePostJSON("/api/phone/intimacy/adult", retry, 4*time.Second)
					}
				case "handle_disconnect":
					if strings.Contains(rcUp, "ACTION_INVALID") || strings.Contains(rcUp, "UNKNOWN_ACTION") {
						if pid, _ := upPayload["permit_id"].(string); strings.TrimSpace(pid) != "" {
							upDoc, upCode, upErr = d.phonePostJSON("/api/phone/intimacy/adult", map[string]any{
								"action":    "pause_scene",
								"permit_id": strings.TrimSpace(pid),
								"by":        "host",
								"reason":    "PAUSED_PRESENCE_UNKNOWN",
							}, 4*time.Second)
						}
					}
				case "clear_review":
					if strings.Contains(rcUp, "INVALID_FIELDS") && upPayload["attested_by"] != nil {
						retry := make(map[string]any, len(upPayload))
						for k, v := range upPayload {
							if k != "attested_by" {
								retry[k] = v
							}
						}
						upDoc, upCode, upErr = d.phonePostJSON("/api/phone/intimacy/adult", retry, 4*time.Second)
					}
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未部署 36B 成年亲密安全接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "同步亲密边界状态失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rawRC, _ := upDoc["reason_code"].(string)
				rc := rawRC
				switch rc {
				case "ADULT_GATE_CLOSED":
					rc = "尚未开启部署者成年确认门，亲密开关默认保持关闭"
				case "SEED_NOT_CONFIRMED":
					rc = "角色偏好种子仍处于草稿态，需先由部署者确认后才会求交生效"
				case "PRIVACY_CONDITION_CHANGED":
					rc = "当前不在关好门的室内私密空间，无法开启亲密场景"
				case "TALK_NOT_ALLOWED":
					rc = "需先开启成年确认门并处于室内关门共处状态，才能记录场外亲密沟通"
				case "THIRD_PARTY_PRESENT":
					rc = "检测到第三人在场，已自动拦截亲密场景"
				case "SUBJECT_UNAVAILABLE", "PARTNER_UNAVAILABLE_INTOXICATED":
					rc = d.subjectPronoun() + "或伴侣当前睡着、醉酒或身体不适，已按安全边界自动谢绝"
				case "SCOPE_NOT_PERMITTED":
					rc = "所选亲密范围不在双方共同开启的偏好交集内"
				case "PERMIT_ID_INVALID":
					rc = "当前没有正在进行中的亲密场景"
				case "MONEY_OR_GIFT_CANNOT_UNLOCK_CONSENT":
					rc = "礼物、金钱或打卡积分绝不能用来换取亲密同意"
				case "":
					rc = "ADULT_INTIMACY_REJECTED"
				}
				if strings.HasPrefix(rc, "PERMIT_NOT_FOUND:") {
					rc = "当前没有正在进行中的亲密场景"
				}
				statusOut := http.StatusOK
				if rawRC == "MONEY_OR_GIFT_CANNOT_UNLOCK_CONSENT" || strings.Contains(rawRC, "FORBIDDEN") {
					statusOut = http.StatusForbidden
				}
				writePartnerV07JSON(w, statusOut, map[string]any{"ok": false, "reason": rc, "reason_code": upDoc["reason_code"]})
				return
			}
			var cleanData any = upDoc["data"]
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerAdultIntimacy(dMap)
			}
			respMap := map[string]any{
				"ok":     true,
				"status": upDoc["status"],
				"data":   cleanData,
			}
			if dec, ok := upDoc["decision"].(string); ok && dec != "" {
				respMap["decision"] = dec
			}
			if so, ok := upDoc["safe_output"].(string); ok && so != "" {
				respMap["safe_output"] = so
			}
			writePartnerV07JSON(w, http.StatusOK, respMap)
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "DAY_PORT_OFFLINE",
				"intimacy":    nil,
			})
			return
		}
		aiDoc, aiCode, aiErr := d.phoneGetJSON("/api/phone/intimacy/adult", 3*time.Second)
		if aiCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "ADULT_INTIMACY_API_NOT_DEPLOYED",
				"intimacy":    nil,
			})
			return
		}
		if aiErr != nil || aiDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "ADULT_INTIMACY_UNREACHABLE",
				"intimacy":    nil,
			})
			return
		}
		if okFlag, _ := aiDoc["ok"].(bool); !okFlag {
			rc, _ := aiDoc["reason_code"].(string)
			if rc == "" {
				rc = "ADULT_INTIMACY_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"intimacy":    nil,
			})
			return
		}
		var cleanIntimacy map[string]any
		if dMap, ok := aiDoc["data"].(map[string]any); ok {
			cleanIntimacy = scrubPartnerAdultIntimacy(dMap)
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"intimacy":    cleanIntimacy,
		})
	})

	// ── 0j. 0.3 情绪脾气与日常张力：日程忙闲、摩擦与行为修复、想念留话、没来由闷气与开口请帮小忙 (/api/v07/emotional-tension) ──
	// 严格保持伴侣默认安全视角：仅开放伴侣到场打招呼、主动询问近况、温言陪伴坏心情、回应小忙（婉拒零扣分）、尝试口头道歉/送礼（诚实告知不算行为修复）、伴侣想念留话（thought_of_you）。
	mux.HandleFunc("/api/v07/emotional-tension", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 16384, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			rawOpStr, _ := rawReq["op"].(string)
			rawActStr, _ := rawReq["action"].(string)
			opTrim := strings.ToLower(strings.TrimSpace(rawOpStr))
			actTrim := strings.ToLower(strings.TrimSpace(rawActStr))
			op := opTrim
			if actTrim != "" && (opTrim == "" || opTrim == "grant" || opTrim == "redeem" || opTrim == "consign" || opTrim == "collect" ||
				actTrim == "grant_or_redeem_town_courtesy" || actTrim == "settle_finished_booklet_royalty" || actTrim == "settle_booklet_royalty" ||
				actTrim == "consign_or_collect_bookstore_card" || actTrim == "trade_in_idle_item") {
				op = actTrim
			}

			var upPayload map[string]any
			switch op {
			case "partner_arrive":
				urg, _ := rawReq["partner_urgent"].(bool)
				upPayload = map[string]any{
					"action":         "partner_arrive",
					"partner_urgent": urg,
				}

			case "partner_ask_whats_new":
				upPayload = map[string]any{
					"action": "partner_ask_whats_new",
					"actor":  "partner",
				}

			case "thought_of_you":
				upPayload = map[string]any{
					"action": "thought_of_him",
					"by":     "partner",
				}
				cueStr, _ := rawReq["cue"].(string)
				if strings.TrimSpace(cueStr) == "" {
					cueStr, _ = rawReq["note"].(string)
				}
				if strings.TrimSpace(cueStr) == "" {
					cueStr, _ = rawReq["text"].(string)
				}
				if cueStr = strings.TrimSpace(cueStr); cueStr != "" {
					if rs := []rune(cueStr); len(rs) > 200 {
						cueStr = string(rs[:200])
					}
					upPayload["cue"] = cueStr
				}

			case "comfort_low_mood":
				ckind, _ := rawReq["attempt_kind"].(string)
				ckind = strings.ToUpper(strings.TrimSpace(ckind))
				if ckind == "" {
					ckind = "CHEER_UP"
				} else if ckind == "QUIET_COMPANY" {
					ckind = "LEAVE_BE"
				}
				upPayload = map[string]any{
					"action":       "comfort_low_mood",
					"actor":        "partner",
					"attempt_kind": ckind,
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = strings.TrimSpace(note)
				}

			case "respond_favor":
				fid, _ := rawReq["favor_id"].(string)
				dec, _ := rawReq["decision"].(string)
				fid = strings.TrimSpace(fid)
				dec = strings.ToUpper(strings.TrimSpace(dec))
				if fid == "" || dec == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请选择要回应的小忙与决定"})
					return
				}
				upPayload = map[string]any{
					"action":   "respond_favor",
					"actor":    "partner",
					"favor_id": fid,
					"decision": dec,
				}

			case "attempt_apology_or_gift_repair":
				rid, _ := rawReq["rupture_id"].(string)
				akind, _ := rawReq["attempt_kind"].(string)
				rid = strings.TrimSpace(rid)
				akind = strings.ToUpper(strings.TrimSpace(akind))
				if akind == "" {
					akind = "APOLOGY"
				}
				if rid == "" {
					writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "请指定要回应的分歧事件"})
					return
				}
				upPayload = map[string]any{
					"action":       "attempt_apology_or_gift_repair",
					"actor":        "partner",
					"rupture_id":   rid,
					"attempt_kind": akind,
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = strings.TrimSpace(note)
				}

			case "set_interaction_context":
				upPayload = map[string]any{"action": "set_interaction_context"}
				if pp, ok := rawReq["partner_present"].(bool); ok {
					upPayload["partner_present"] = pp
				}
				if pu, ok := rawReq["partner_urgent"].(bool); ok {
					upPayload["partner_urgent"] = pu
				}

			case "open_rupture", "let_go_rupture", "declare_need_space", "note_friction", "dissolve_friction",
				"record_behavior_change", "upsert_schedule_obligation", "decide_obligation", "respond_offer",
				"complete_deadline", "add_missing_note", "share_missing_note", "drop_missing_note",
				"acknowledge_low_mood_once", "lift_low_mood_by_self", "ask_partner_favor", "withdraw_favor",
				"complete_sleep", "configure_instance_seed":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"reason": "SUBJECT_EMOTION_AUTONOMY_FORBIDDEN",
					"detail": "日程去留、生不生气以及认不认可实际行动改变，都由" + d.subjectPronoun() + "自己说了算，伴侣端不能代填哦",
				})
				return

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_EMOTIONAL_TENSION_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "日常后台未启动，暂时无法同步情绪与心事状态"})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/emotion/tension", upPayload, 4*time.Second)
			if op == "thought_of_you" && upErr == nil && upDoc != nil && upDoc["ok"] == false {
				if rc, _ := upDoc["reason_code"].(string); strings.Contains(strings.ToUpper(rc), "INVALID_FIELDS") {
					retry := map[string]any{"action": "thought_of_him", "actor": "partner"}
					if c, ok := upPayload["cue"]; ok {
						retry["cue"] = c
					}
					upDoc, upCode, upErr = d.phonePostJSON("/api/phone/emotion/tension", retry, 4*time.Second)
				}
			}
			if upCode == http.StatusNotFound {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "当前运行环境尚未部署 0.3 情绪脾气与日常张力接口"})
				return
			}
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "同步情绪与心事状态失败，请稍后重试"})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "FAVOR_NOT_FOUND_OR_EXPIRED" {
					rc = "这件小忙已经自然翻篇或过期啦，完全不用放在心上"
				} else if rc == "" {
					rc = "EMOTIONAL_TENSION_REJECTED"
				}
				writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": false, "reason": rc})
				return
			}
			var cleanData any = upDoc["data"]
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerEmotionalTension(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"status":      upDoc["status"],
				"reason_code": upDoc["reason_code"],
				"data":        cleanData,
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "DAY_PORT_OFFLINE",
				"tension":     nil,
			})
			return
		}
		etDoc, etCode, etErr := d.phoneGetJSON("/api/phone/emotion/tension", 3*time.Second)
		if etCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "EMOTIONAL_TENSION_API_NOT_DEPLOYED",
				"tension":     nil,
			})
			return
		}
		if etErr != nil || etDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "EMOTIONAL_TENSION_UNREACHABLE",
				"tension":     nil,
			})
			return
		}
		if okFlag, _ := etDoc["ok"].(bool); !okFlag {
			rc, _ := etDoc["reason_code"].(string)
			if rc == "" {
				rc = "EMOTIONAL_TENSION_REFUSED"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"tension":     nil,
			})
			return
		}
		var cleanTension map[string]any
		if dMap, ok := etDoc["data"].(map[string]any); ok {
			cleanTension = scrubPartnerEmotionalTension(dMap)
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"tension":     cleanTension,
		})
	})

	// ── 0k. 0.3 经济独立、生病恢复曲线、现实桥梁与防骚扰网关 (/api/v07/v03-ecology) ──
	mux.HandleFunc("/api/v07/v03-ecology", func(w http.ResponseWriter, r *http.Request) {
		truncateRunes := func(s string, max int) string {
			s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
			rs := []rune(s)
			if len(rs) > max {
				return string(rs[:max])
			}
			return s
		}

		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 16384, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			rawOpStr, _ := rawReq["op"].(string)
			rawActStr, _ := rawReq["action"].(string)
			opTrim := strings.ToLower(strings.TrimSpace(rawOpStr))
			actTrim := strings.ToLower(strings.TrimSpace(rawActStr))
			op := opTrim
			if actTrim != "" && (opTrim == "" || opTrim == "grant" || opTrim == "redeem" || opTrim == "consign" || opTrim == "collect" ||
				actTrim == "grant_or_redeem_town_courtesy" || actTrim == "settle_finished_booklet_royalty" || actTrim == "settle_booklet_royalty" ||
				actTrim == "consign_or_collect_bookstore_card" || actTrim == "trade_in_idle_item") {
				op = actTrim
			}

			var upPayload map[string]any
			switch op {
			case "offer_stipend":
				amt, okAmt := asInt64Value(rawReq["amount_cents"])
				if !okAmt || amt <= 0 || amt > 10000000 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
						"ok":          false,
						"error":       "INVALID_STIPEND_AMOUNT",
						"reason_code": "INVALID_STIPEND_AMOUNT",
						"reason":      "单笔资助金额需在合理日常范围内",
					})
					return
				}
				note, _ := rawReq["note"].(string)
				note = truncateRunes(note, 200)
				opKey, _ := rawReq["operation_key"].(string)
				opKey = truncateRunes(opKey, 96)
				if opKey == "" {
					opKey = fmt.Sprintf("desk-stipend-%d", time.Now().UnixNano())
				}
				upPayload = map[string]any{
					"action":        "offer_stipend",
					"amount_cents":  amt,
					"operation_key": opKey,
				}
				if note != "" {
					upPayload["note"] = note
				}

			case "offer_sick_care":
				ck, _ := rawReq["care_kind"].(string)
				ck = strings.ToLower(strings.TrimSpace(ck))
				switch ck {
				case "warm_porridge", "fever_patch", "tuck_blanket", "quiet_check":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CARE_KIND"})
					return
				}
				note, _ := rawReq["note"].(string)
				note = truncateRunes(note, 200)
				upPayload = map[string]any{
					"action":    "offer_sick_care",
					"care_kind": ck,
				}
				if note != "" {
					upPayload["note"] = note
				}

			case "push_external_fact":
				cat, _ := rawReq["category"].(string)
				cat = strings.ToLower(strings.TrimSpace(cat))
				if cat == "shared_link" {
					cat = "external_link"
				}
				switch cat {
				case "weather", "solar_term", "calendar", "calendar_reminder", "external_link", "web_feed", "rss_feed":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FACT_CATEGORY"})
					return
				}
				sum, _ := rawReq["summary"].(string)
				sum = truncateRunes(sum, 280)
				if sum == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_FACT_SUMMARY"})
					return
				}
				upPayload = map[string]any{
					"action":   "push_external_fact",
					"category": cat,
					"source":   "partner_desktop",
					"summary":  sum,
				}

			case "ack_outbound_read":
				did, _ := rawReq["outbound_id"].(string)
				if strings.TrimSpace(did) == "" {
					did, _ = rawReq["delivery_id"].(string)
				}
				did = truncateRunes(did, 96)
				if did == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_DELIVERY_ID"})
					return
				}
				upPayload = map[string]any{
					"action":      "ack_outbound_read",
					"outbound_id": did,
				}

			case "configure_outbound_quota":
				upPayload = map[string]any{
					"action": "configure_outbound_quota",
				}
				for _, capKey := range []string{"daily_proactive_cap", "weekly_proactive_cap", "monthly_letter_cap", "daily_proactive_quota", "daily_max_messages", "daily_limit", "backoff_streak_limit"} {
					if rawV, exists := rawReq[capKey]; exists && rawV != nil {
						vInt, okInt := asInt64Value(rawV)
						if !okInt || vInt < 0 || vInt > 200 {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_OUTBOUND_QUOTA_CAP"})
							return
						}
						upPayload[capKey] = vInt
					}
				}
				if _, hasCap := upPayload["daily_proactive_cap"]; !hasCap {
					if dm, ok := upPayload["daily_max_messages"]; ok {
						upPayload["daily_proactive_cap"] = dm
					} else if dl, ok := upPayload["daily_limit"]; ok {
						upPayload["daily_proactive_cap"] = dl
					}
				}
				for _, hhmmKey := range []string{"quiet_hours_start", "quiet_hours_end", "quiet_start_hhmm", "quiet_end_hhmm"} {
					if rawS, okS := rawReq[hhmmKey].(string); okS && strings.TrimSpace(rawS) != "" {
						norm := normalizeHHMM(rawS, "")
						if norm == "" {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_QUIET_HOURS_HHMM"})
							return
						}
						upPayload[hhmmKey] = norm
					}
				}
				if rawCh, hasCh := rawReq["enabled_channels"]; hasCh && rawCh != nil {
					switch chVal := rawCh.(type) {
					case []any:
						cleanCh := make([]string, 0, len(chVal))
						for _, it := range chVal {
							if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
								cleanCh = append(cleanCh, truncateRunes(strings.TrimSpace(s), 48))
							}
						}
						upPayload["enabled_channels"] = cleanCh
					case map[string]any:
						cleanMap := make(map[string]bool, len(chVal))
						for k, v := range chVal {
							if b, ok := v.(bool); ok && strings.TrimSpace(k) != "" {
								cleanMap[truncateRunes(strings.TrimSpace(k), 48)] = b
							}
						}
						upPayload["enabled_channels"] = cleanMap
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ENABLED_CHANNELS"})
						return
					}
				}
				if len(upPayload) <= 1 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_OUTBOUND_QUOTA_CONFIG"})
					return
				}
				// 双向同步免打扰时段到本地 .nyairo-v07-proactive.json
				pCfg := loadProactiveConfig()
				dndChanged := false
				for _, sk := range []string{"quiet_start_hhmm", "quiet_hours_start"} {
					if qs, ok := upPayload[sk].(string); ok && qs != "" {
						pCfg.QuietStart = qs
						dndChanged = true
						break
					}
				}
				for _, ek := range []string{"quiet_end_hhmm", "quiet_hours_end"} {
					if qe, ok := upPayload[ek].(string); ok && qe != "" {
						pCfg.QuietEnd = qe
						dndChanged = true
						break
					}
				}
				if dndChanged {
					saveProactiveConfig(pCfg)
				}

			case "withdraw_stipend":
				sid, _ := rawReq["stipend_id"].(string)
				eid, _ := rawReq["escrow_id"].(string)
				sid = truncateRunes(sid, 96)
				eid = truncateRunes(eid, 96)
				if sid == "" && eid == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_STIPEND_ID"})
					return
				}
				upPayload = map[string]any{
					"action": "withdraw_stipend",
				}
				if sid != "" {
					upPayload["stipend_id"] = sid
				}
				if eid != "" {
					upPayload["escrow_id"] = eid
				}
				if opKey, ok := rawReq["operation_key"].(string); ok && strings.TrimSpace(opKey) != "" {
					upPayload["operation_key"] = truncateRunes(opKey, 96)
				}

			case "offer_item_gift":
				if bad := v08HasForbiddenPartnerField(rawReq); bad != "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				rawLabel, _ := rawReq["item_label_cn"].(string)
				rawLabel = strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(rawLabel)
				itemLabel := truncateRunes(strings.Join(strings.Fields(rawLabel), " "), 60)
				if itemLabel == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_ITEM_LABEL"})
					return
				}
				itemKind := "keepsake"
				if rk, hasK := rawReq["item_kind"]; hasK && rk != nil {
					ks, isStr := rk.(string)
					if !isStr {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ITEM_KIND"})
						return
					}
					ks = strings.ToLower(strings.TrimSpace(ks))
					if ks != "" {
						itemKind = ks
					}
				}
				switch itemKind {
				case "keepsake", "everyday", "prepared_food", "drink", "tool", "paper", "vessel", "ingredient", "snack", "craft_material", "decor":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ITEM_KIND"})
					return
				}
				targetZone := "desk_surface"
				if rz, hasZ := rawReq["target_zone_id"]; hasZ && rz != nil {
					zs, isStr := rz.(string)
					if !isStr {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TARGET_ZONE"})
						return
					}
					zs = strings.TrimSpace(zs)
					if zs != "" {
						targetZone = truncateRunes(zs, 80)
					}
				}
				if v08MatterPrivateTarget(targetZone) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TARGET_ZONE"})
					return
				}
				opKey, _ := rawReq["operation_key"].(string)
				opKey = truncateRunes(opKey, 96)
				if opKey == "" {
					opKey = fmt.Sprintf("desk-itemgift-%d", time.Now().UnixNano())
				}
				upPayload = map[string]any{
					"action":         "offer_item_gift",
					"item_label_cn":  itemLabel,
					"item_kind":      itemKind,
					"target_zone_id": targetZone,
					"operation_key":  opKey,
				}
				if rawEst, hasEst := rawReq["estimated_jpy"]; hasEst && rawEst != nil {
					estVal, okEst := asInt64Value(rawEst)
					if !okEst || estVal < 0 || estVal > 100000 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ESTIMATED_JPY"})
						return
					}
					upPayload["estimated_jpy"] = estVal
				}
				if noteRaw, okN := rawReq["note"].(string); okN {
					noteClean := strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(noteRaw)
					noteClean = truncateRunes(strings.Join(strings.Fields(noteClean), " "), 200)
					if noteClean != "" {
						upPayload["note"] = noteClean
					}
				}

			case "withdraw_item_gift":
				if bad := v08HasForbiddenPartnerField(rawReq); bad != "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				gid, _ := rawReq["gift_id"].(string)
				if strings.TrimSpace(gid) == "" {
					gid, _ = rawReq["escrow_id"].(string)
				}
				gid = truncateRunes(gid, 96)
				if gid == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_GIFT_ID"})
					return
				}
				opKey, _ := rawReq["operation_key"].(string)
				opKey = truncateRunes(opKey, 96)
				if opKey == "" {
					opKey = fmt.Sprintf("desk-itemgift-wd-%d", time.Now().UnixNano())
				}
				upPayload = map[string]any{
					"action":        "withdraw_item_gift",
					"gift_id":       gid,
					"operation_key": opKey,
				}

			case "configure_reality_gateway":
				upPayload = map[string]any{
					"action": "configure_reality_gateway",
				}
				if rawEn, hasEn := rawReq["enabled"]; hasEn && rawEn != nil {
					bEn, okB := rawEn.(bool)
					if !okB {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					upPayload["enabled"] = bEn
				}
				if rawCity, hasCity := rawReq["weather_city"]; hasCity && rawCity != nil {
					cityStr, okC := rawCity.(string)
					if !okC {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					upPayload["weather_city"] = truncateRunes(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(cityStr), 40)
				}
				if rawCD, hasCD := rawReq["rss_cooldown_minutes"]; hasCD && rawCD != nil {
					cdVal, okCD := asInt64Value(rawCD)
					if !okCD || cdVal < 10 || cdVal > 720 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					upPayload["rss_cooldown_minutes"] = cdVal
				}
				if rawFeeds, hasFeeds := rawReq["rss_feeds"]; hasFeeds && rawFeeds != nil {
					feedArr, okF := rawFeeds.([]any)
					if !okF || len(feedArr) > 3 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					cleanFeeds := make([]map[string]any, 0, len(feedArr))
					for _, rawFeed := range feedArr {
						fm, okFM := rawFeed.(map[string]any)
						if !okFM || fm == nil {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
							return
						}
						uRaw, _ := fm["url"].(string)
						uClean := strings.TrimSpace(uRaw)
						if !strings.HasPrefix(strings.ToLower(uClean), "https://") || len(uClean) > 512 {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "URL_HTTPS_REQUIRED", "reason": "仅允许填写 https:// 开头的公开订阅地址"})
							return
						}
						fOut := map[string]any{"url": uClean}
						if lbl, okL := fm["label_cn"].(string); okL && strings.TrimSpace(lbl) != "" {
							fOut["label_cn"] = truncateRunes(lbl, 32)
						}
						if fid, okID := fm["feed_id"].(string); okID && strings.TrimSpace(fid) != "" {
							fOut["feed_id"] = truncateRunes(fid, 40)
						}
						cleanFeeds = append(cleanFeeds, fOut)
					}
					upPayload["rss_feeds"] = cleanFeeds
				}
				if len(upPayload) <= 1 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}

			case "sync_live_weather":
				upPayload = map[string]any{"action": "sync_live_weather"}
				if rawCity, hasCity := rawReq["weather_city"]; hasCity && rawCity != nil {
					cityStr, okC := rawCity.(string)
					if !okC {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					if cClean := truncateRunes(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(cityStr), 40); cClean != "" {
						upPayload["weather_city"] = cClean
					}
				}
				if rawOnce, hasOnce := rawReq["allow_once"]; hasOnce && rawOnce != nil {
					bOnce, okOnce := rawOnce.(bool)
					if !okOnce {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					upPayload["allow_once"] = bOnce
				}

			case "sync_rss_feed":
				upPayload = map[string]any{"action": "sync_rss_feed"}
				if fid, okID := rawReq["feed_id"].(string); okID && strings.TrimSpace(fid) != "" {
					upPayload["feed_id"] = truncateRunes(fid, 40)
				}
				uRaw, _ := rawReq["feed_url"].(string)
				if strings.TrimSpace(uRaw) == "" {
					uRaw, _ = rawReq["url"].(string)
				}
				if strings.TrimSpace(uRaw) != "" {
					uClean := strings.TrimSpace(uRaw)
					if !strings.HasPrefix(strings.ToLower(uClean), "https://") || len(uClean) > 512 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "URL_HTTPS_REQUIRED", "reason": "仅允许填写 https:// 开头的公开订阅地址"})
						return
					}
					upPayload["feed_url"] = uClean
				}
				if lbl, okL := rawReq["label_cn"].(string); okL && strings.TrimSpace(lbl) != "" {
					upPayload["label_cn"] = truncateRunes(lbl, 32)
				}
				if rawF, hasF := rawReq["force"]; hasF && rawF != nil {
					bF, okBF := rawF.(bool)
					if !okBF {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					upPayload["force"] = bF
				}
				if rawOnce, hasOnce := rawReq["allow_once"]; hasOnce && rawOnce != nil {
					bOnce, okOnce := rawOnce.(bool)
					if !okOnce {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					upPayload["allow_once"] = bOnce
				}
				if upPayload["feed_id"] == nil && upPayload["feed_url"] == nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "请先填好订阅链接或选中已保存的订阅源"})
					return
				}

			case "push_calendar_brief":
				rawItems, hasItems := rawReq["items"].([]any)
				if !hasItems || len(rawItems) > 5 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "日历简报最多保存 5 条近期事项"})
					return
				}
				cleanItems := make([]map[string]any, 0, len(rawItems))
				for _, rawIt := range rawItems {
					im, okIM := rawIt.(map[string]any)
					if !okIM || im == nil {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					ds, _ := im["date_str"].(string)
					ds = strings.TrimSpace(ds)
					if _, perr := time.Parse("2006-01-02", ds); perr != nil {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "日期格式请写成 YYYY-MM-DD"})
						return
					}
					hm := ""
					if rawHM, okH := im["time_hm"].(string); okH && strings.TrimSpace(rawHM) != "" {
						hm = normalizeHHMM(rawHM, "")
						if hm == "" {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "时间格式请写成 HH:MM"})
							return
						}
					}
					titleRaw, _ := im["title_cn"].(string)
					titleClean := truncateRunes(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(titleRaw), 48)
					if titleClean == "" {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason_code": "INVALID_FIELDS", "reason": "请写一条简短的日程提醒"})
						return
					}
					entry := map[string]any{"date_str": ds, "title_cn": titleClean}
					if hm != "" {
						entry["time_hm"] = hm
					}
					cleanItems = append(cleanItems, entry)
				}
				upPayload = map[string]any{
					"action": "push_calendar_brief",
					"items":  cleanItems,
				}

			case "grant_or_redeem_town_courtesy":
				if v05HasForbiddenIdentityKey(rawReq) || v08HasForbiddenPartnerField(rawReq) != "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				courtesyAllowedKeys := map[string]bool{
					"action":        true,
					"op":            true,
					"courtesy_op":   true,
					"sub_op":        true,
					"courtesy_kind": true,
					"item_ref":      true,
					"target_id":     true,
					"courtesy_id":   true,
					"item_title_cn": true,
					"regular_id":    true,
					"operation_key": true,
				}
				for k := range rawReq {
					if !courtesyAllowedKeys[k] {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
				}
				strOpt := func(key string) (string, bool, bool) {
					rv, exists := rawReq[key]
					if !exists || rv == nil {
						return "", false, true
					}
					s, ok := rv.(string)
					if !ok {
						return "", true, false
					}
					return strings.TrimSpace(s), true, true
				}
				subOp := ""
				for _, sk := range []string{"courtesy_op", "sub_op", "op"} {
					sv, present, okType := strOpt(sk)
					if !okType {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					if present && sv != "" && !strings.EqualFold(sv, "grant_or_redeem_town_courtesy") {
						subOp = strings.ToLower(sv)
						break
					}
				}
				if subOp != "grant" && subOp != "redeem" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_COURTESY_OP", "reason_code": "INVALID_COURTESY_OP", "reason": "小镇人情礼遇操作请选 grant 或 redeem"})
					return
				}
				ckVal, ckPresent, ckOK := strOpt("courtesy_kind")
				if !ckOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_COURTESY_KIND", "reason_code": "INVALID_COURTESY_KIND", "reason": "INVALID_COURTESY_KIND"})
					return
				}
				ckNorm := strings.ToLower(ckVal)
				validCourtesyKinds := map[string]bool{
					"under_counter_48h_book":    true,
					"rainy_ginger_soup_bonus":   true,
					"drip_coffee_sample_pack":   true,
					"free_lamp_umbrella_repair": true,
				}
				if subOp == "grant" || (ckPresent && ckNorm != "") {
					if !validCourtesyKinds[ckNorm] {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_COURTESY_KIND", "reason_code": "INVALID_COURTESY_KIND", "reason": "不支持的小镇非货币礼遇类型"})
						return
					}
				}
				itemRef, _, okIR := strOpt("item_ref")
				targetID, _, okTID := strOpt("target_id")
				courtesyID, _, okCID := strOpt("courtesy_id")
				itemTitleCN, _, okIT := strOpt("item_title_cn")
				regularID, _, okRID := strOpt("regular_id")
				if !okIR || !okTID || !okCID || !okIT || !okRID {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
					return
				}
				for _, txtCheck := range []string{itemRef, targetID, courtesyID, itemTitleCN, regularID} {
					if v05HasPathLeak(txtCheck) {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "INVALID_FIELDS"})
						return
					}
					if v05ContainsNonVeg(txtCheck) {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_FORBIDDEN", "reason_code": "NON_VEGETARIAN_FORBIDDEN", "reason": "小镇熟人礼遇遵循纯素食公约"})
						return
					}
				}
				isSafeAsciiID := func(s string) bool {
					if len(s) == 0 || len(s) > 128 {
						return false
					}
					for i := 0; i < len(s); i++ {
						c := s[i]
						isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
						if i == 0 && !isAlphaNum {
							return false
						}
						if !isAlphaNum && c != '.' && c != '_' && c != ':' && c != '-' {
							return false
						}
					}
					return true
				}
				opKey, okOpKey := v05ResolveOpKey(rawReq, "desk-courtesy")
				if !okOpKey {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "operation_key 格式无效"})
					return
				}
				upPayload = map[string]any{
					"action":        "grant_or_redeem_town_courtesy",
					"op":            subOp,
					"operation_key": opKey,
				}
				if ckNorm != "" {
					upPayload["courtesy_kind"] = ckNorm
				}
				if targetID != "" {
					if !isSafeAsciiID(targetID) {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "target_id 格式无效"})
						return
					}
					upPayload["target_id"] = targetID
				}
				if courtesyID != "" {
					if !isSafeAsciiID(courtesyID) {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "courtesy_id 格式无效"})
						return
					}
					upPayload["courtesy_id"] = courtesyID
				}
				if regularID != "" {
					if !isSafeAsciiID(regularID) || len(regularID) > 64 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "regular_id 格式无效"})
						return
					}
					upPayload["regular_id"] = regularID
				}
				if itemTitleCN != "" {
					if tcClean := v05CleanTruncateText(itemTitleCN, 60); tcClean != "" {
						upPayload["item_title_cn"] = tcClean
					}
				}
				if itemRef != "" {
					if len([]rune(itemRef)) > 128 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "item_ref 长度超出限制"})
						return
					}
					if isSafeAsciiID(itemRef) {
						if upPayload["target_id"] == nil {
							upPayload["target_id"] = itemRef
						}
					} else if subOp == "grant" {
						if upPayload["item_title_cn"] == nil {
							if irClean := v05CleanTruncateText(itemRef, 60); irClean != "" {
								upPayload["item_title_cn"] = irClean
							}
						}
					} else {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "兑现礼遇时 item_ref 需为有效礼遇编号"})
						return
					}
				}
				if subOp == "redeem" && upPayload["target_id"] == nil && upPayload["courtesy_id"] == nil && upPayload["courtesy_kind"] == nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "兑现礼遇需指定 item_ref、courtesy_id 或 courtesy_kind"})
					return
				}

			case "settle_finished_booklet_royalty", "settle_booklet_royalty",
				"consign_or_collect_bookstore_card", "trade_in_idle_item",
				"complete_job", "complete_independent_work", "spend_wallet", "deliberate_purchase",
				"decide_stipend", "accept_stipend", "decline_stipend",
				"decide_item_gift", "accept_item_gift", "decline_item_gift",
				"configure_living_floor",
				"advance_illness", "advance_illness_recovery", "trigger_illness", "record_strain_or_rest",
				"send_outbound_message", "attempt_proactive_outbound", "ingest_raw_payload",
				"set_savings_goal", "deliberate_budget", "configure_outbound_gate":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":          false,
					"error":       "FORBIDDEN_PARTNER_ACTION",
					"reason_code": "SUBJECT_ECOLOGY_AUTONOMY_FORBIDDEN",
					"reason":      "SUBJECT_ECOLOGY_AUTONOMY_FORBIDDEN",
					"detail":      "独立收支拍板、小册版税寄卖旧物结算、病程演进与外发网关控制属于" + d.subjectPronoun() + "自己的自主域，伴侣端不能代为操控",
				})
				return

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_V03_ECOLOGY_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V03_ECOLOGY_UNAVAILABLE",
					"reason":      "日常后台尚未就绪，请稍后再试",
				})
				return
			}

			ecoTimeout := 4 * time.Second
			if op == "sync_live_weather" || op == "sync_rss_feed" {
				ecoTimeout = 12 * time.Second
			}
			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/v03/ecology", upPayload, ecoTimeout)
			if upErr == nil && upDoc != nil && upDoc["ok"] == false {
				rcStr, _ := upDoc["reason_code"].(string)
				rcUp := strings.ToUpper(rcStr)
				if strings.Contains(rcUp, "INVALID_FIELDS") {
					switch op {
					case "configure_outbound_quota":
						legacy := map[string]any{"action": "configure_outbound_quota"}
						if v, ok := upPayload["daily_proactive_quota"]; ok {
							legacy["daily_proactive_quota"] = v
						} else if v, ok := upPayload["daily_proactive_cap"]; ok {
							legacy["daily_proactive_quota"] = v
						}
						if v, ok := upPayload["quiet_start_hhmm"]; ok {
							legacy["quiet_start_hhmm"] = v
						} else if v, ok := upPayload["quiet_hours_start"]; ok {
							legacy["quiet_start_hhmm"] = v
						}
						if v, ok := upPayload["quiet_end_hhmm"]; ok {
							legacy["quiet_end_hhmm"] = v
						} else if v, ok := upPayload["quiet_hours_end"]; ok {
							legacy["quiet_end_hhmm"] = v
						}
						if v, ok := upPayload["backoff_streak_limit"]; ok {
							legacy["backoff_streak_limit"] = v
						}
						if len(legacy) > 1 {
							upDoc, upCode, upErr = d.phonePostJSON("/api/phone/v03/ecology", legacy, 4*time.Second)
						}
					case "withdraw_stipend":
						idVal, _ := upPayload["escrow_id"].(string)
						if idVal == "" {
							idVal, _ = upPayload["stipend_id"].(string)
						}
						if idVal != "" {
							retry := map[string]any{"action": "withdraw_stipend", "escrow_id": idVal}
							upDoc, upCode, upErr = d.phonePostJSON("/api/phone/v03/ecology", retry, 4*time.Second)
						}
					}
				}
			}
			if (upCode == http.StatusNotFound && upDoc == nil) || upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V03_ECOLOGY_UNAVAILABLE",
					"reason":      "当前运行环境尚未部署或暂不可达 0.3 现实生态接口",
				})
				return
			}
			if upCode == http.StatusNotFound && op != "grant_or_redeem_town_courtesy" {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V03_ECOLOGY_UNAVAILABLE",
					"reason":      "当前运行环境尚未部署或暂不可达 0.3 现实生态接口",
				})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rawCode, _ := upDoc["reason_code"].(string)
				rc := rawCode
				if rc == "" {
					rc, _ = upDoc["reason"].(string)
				}
				switch strings.ToUpper(strings.TrimSpace(rc)) {
				case "STIPEND_CAP_EXCEEDED":
					rc = "今日资助托管次数或金额已达温和上限，明天再留吧"
				case "TRANSACTIONAL_FUNDING_FORBIDDEN":
					rc = "资助与陪伴完全独立，不能附带条件或交换要求"
				case "AMOUNT_OUT_OF_RANGE", "INVALID_AMOUNT", "INVALID_STIPEND_AMOUNT":
					rc = "单笔资助金额需在合理日常范围内"
				case "SICK_CARE_COOLDOWN":
					rc = "刚刚已经送过照料小物啦，先让" + d.subjectPronoun() + "安静歇一会儿吧"
				case "EXTERNAL_FACT_RATE_LIMITED":
					rc = "今天分享的外部小见闻已经够丰富啦，晚点再聊吧"
				case "REALITY_GATEWAY_DISABLED":
					rc = "外部实时同步默认关闭，先点开开关再同步天气或订阅"
				case "RSS_COOLDOWN_ACTIVE":
					rc = "这个订阅刚刷新过没多久，先歇会儿再拉取新标题吧"
				case "WEATHER_CITY_REQUIRED":
					rc = "先填一个城市名字（比如青岛、北京）再同步天气"
				case "WEATHER_CITY_NOT_FOUND":
					rc = "没有找到这个城市的气象坐标，换个常见中文或拼音名试试"
				case "URL_HTTPS_REQUIRED", "SSRF_HOST_FORBIDDEN", "SSRF_IP_FORBIDDEN", "URL_PORT_FORBIDDEN", "REDIRECT_FORBIDDEN":
					rc = "安全起见，只允许公开且不跳转的 https:// 订阅地址"
				case "RSS_XXE_FORBIDDEN", "RSS_XML_INVALID":
					rc = "这份订阅格式不安全或无法解析，已自动拦下"
				case "COURTESY_EXPIRED":
					rc = "这份柜台下留存的熟人礼遇已超过 48 小时，下次碰面再请店主留一份吧"
				case "COURTESY_ALREADY_REDEEMED":
					rc = "这份熟人礼遇已经兑现过啦"
				case "COURTESY_NOT_FOUND":
					rc = "还没有找到对应的熟人礼遇记录"
				}
				if rc == "" {
					rc = "V03_ECOLOGY_REJECTED"
				}
				statusOut := http.StatusOK
				if upCode == http.StatusForbidden {
					statusOut = http.StatusForbidden
				} else if op == "grant_or_redeem_town_courtesy" && (upCode == http.StatusConflict || upCode == http.StatusNotFound || upCode == http.StatusBadRequest) {
					statusOut = upCode
				}
				writePartnerV07JSON(w, statusOut, map[string]any{"ok": false, "reason": rc, "reason_code": upDoc["reason_code"]})
				return
			}
			var cleanData map[string]any
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerV03Ecology(dMap)
			}
			var postTownLivelihood any
			if cleanData != nil {
				postTownLivelihood = cleanData["town_livelihood"]
			}
			postResp := map[string]any{
				"ok":              true,
				"status":          upDoc["status"],
				"ecology":         cleanData,
				"data":            cleanData,
				"town_livelihood": postTownLivelihood,
			}
			if recMap, okRec := upDoc["receipt"].(map[string]any); okRec {
				cleanRec, _ := scrubPartnerSubjectPrivacyDeep(recMap).(map[string]any)
				if cleanRec != nil {
					if op == "grant_or_redeem_town_courtesy" {
						cleanRec["coin_reward"] = 0
					}
					postResp["receipt"] = cleanRec
				}
			}
			writePartnerV07JSON(w, http.StatusOK, postResp)
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"supported":       false,
				"reason_code":     "V03_ECOLOGY_UNAVAILABLE",
				"ecology":         nil,
				"town_livelihood": nil,
			})
			return
		}
		ecDoc, ecCode, ecErr := d.phoneGetJSON("/api/phone/v03/ecology", 3*time.Second)
		if ecCode == http.StatusNotFound || ecErr != nil || ecDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"supported":       false,
				"reason_code":     "V03_ECOLOGY_UNAVAILABLE",
				"ecology":         nil,
				"town_livelihood": nil,
			})
			return
		}
		if okFlag, _ := ecDoc["ok"].(bool); !okFlag {
			rc, _ := ecDoc["reason_code"].(string)
			if rc == "" {
				rc = "V03_ECOLOGY_UNAVAILABLE"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"supported":       false,
				"reason_code":     rc,
				"ecology":         nil,
				"town_livelihood": nil,
			})
			return
		}
		var cleanEcology map[string]any
		if dMap, ok := ecDoc["data"].(map[string]any); ok {
			cleanEcology = scrubPartnerV03Ecology(dMap)
		} else if tlTop, okTL := ecDoc["town_livelihood"].(map[string]any); okTL {
			cleanEcology = scrubPartnerV03Ecology(map[string]any{"town_livelihood": tlTop})
		}
		var townLivelihood any
		if cleanEcology != nil {
			if tl := cleanEcology["town_livelihood"]; tl != nil {
				townLivelihood = tl
			} else {
				defaultTL := map[string]any{
					"deadline_pressure":  false,
					"missed_day_penalty": 0,
					"town_courtesies":    []map[string]any{},
				}
				cleanEcology["town_livelihood"] = defaultTL
				townLivelihood = defaultTL
			}
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"supported":       true,
			"reason_code":     nil,
			"ecology":         cleanEcology,
			"data":            cleanEcology,
			"town_livelihood": townLivelihood,
		})
	})

	// ── 0l. 0.3 厨房食材守恒、双手占用与日常接触状态机、小镇邻里 NPC 与个人风格演化 (/api/v07/v03-embodied-social) ──
	mux.HandleFunc("/api/v07/v03-embodied-social", func(w http.ResponseWriter, r *http.Request) {
		truncateRunes := func(s string, max int) string {
			s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
			rs := []rune(s)
			if len(rs) > max {
				return string(rs[:max])
			}
			return s
		}

		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 16384, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			op, _ := rawReq["op"].(string)
			if op == "" {
				op, _ = rawReq["action"].(string)
			}
			op = strings.ToLower(strings.TrimSpace(op))

			var upPayload map[string]any
			// 这三个伴侣动作在后端属于书桌容纳域，需要改投 /api/phone/stance/containment；
			// containmentPayload 非空时优先走容纳接口，旧后端 404 时再回退具身社交接口。
			var containmentPayload map[string]any
			switch op {
			case "set_partner_presence":
				pres, _ := rawReq["presence_mode"].(string)
				if strings.TrimSpace(pres) == "" {
					pres, _ = rawReq["presence"].(string)
				}
				pres = strings.ToLower(strings.TrimSpace(pres))
				switch pres {
				case "at_entryway":
					pres = "doorway_shoe_zone"
				case "beside_bed":
					pres = "bed_side_user"
				}
				switch pres {
				case "absent", "same_room_apart", "beside_at_desk", "beside_on_sofa", "doorway_shoe_zone", "bed_side_user":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PARTNER_PRESENCE"})
					return
				}
				upPayload = map[string]any{
					"action":        "set_partner_presence",
					"presence_mode": pres,
				}
				if pose, ok := rawReq["pose"].(string); ok && strings.TrimSpace(pose) != "" {
					upPayload["pose"] = truncateRunes(pose, 64)
				}
				if rawMin, hasMin := rawReq["declared_minutes"]; hasMin && rawMin != nil {
					dm, okDM := asInt64Value(rawMin)
					if !okDM || dm <= 0 || dm > 1440 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DECLARED_MINUTES"})
						return
					}
					upPayload["declared_minutes"] = dm
				}

			case "propose_contact":
				ck, _ := rawReq["contact_kind"].(string)
				ck = strings.ToLower(strings.TrimSpace(ck))
				switch ck {
				case "sit_close", "brush_shoulder", "lean_shoulder", "hold_one_hand", "two_hand_interlock", "forehead_touch", "hug":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CONTACT_KIND"})
					return
				}
				upPayload = map[string]any{
					"action":       "propose_contact",
					"contact_kind": ck,
				}

			case "respond_contact":
				decRaw, _ := rawReq["decision"].(string)
				decNorm := strings.ToLower(strings.TrimSpace(decRaw))
				switch decNorm {
				case "accept", "accepted":
					decNorm = "accept"
				case "decline", "declined", "reject":
					decNorm = "decline"
				case "later", "defer", "gentle_defer":
					decNorm = "later"
				case "gentle_shift", "shift", "adjust":
					decNorm = "gentle_shift"
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CONTACT_DECISION"})
					return
				}
				upPayload = map[string]any{
					"action":   "respond_contact",
					"decision": decNorm,
				}
				if pid, ok := rawReq["proposal_id"].(string); ok && strings.TrimSpace(pid) != "" {
					upPayload["proposal_id"] = truncateRunes(pid, 96)
				} else if cid, ok := rawReq["contact_id"].(string); ok && strings.TrimSpace(cid) != "" {
					upPayload["proposal_id"] = truncateRunes(cid, 96)
				}
				rnote, _ := rawReq["reason_note"].(string)
				if strings.TrimSpace(rnote) == "" {
					rnote, _ = rawReq["note"].(string)
				}
				if strings.TrimSpace(rnote) != "" {
					upPayload["reason_note"] = truncateRunes(rnote, 200)
				}

			case "release_contact":
				upPayload = map[string]any{
					"action": "release_contact",
				}

			case "tidy_bed":
				upPayload = map[string]any{
					"action": "tidy_bed",
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = truncateRunes(note, 200)
				}

			case "exit_copresence":
				upPayload = map[string]any{
					"action": "exit_copresence",
				}
				exitNote, _ := rawReq["note"].(string)
				if strings.TrimSpace(exitNote) == "" {
					exitNote, _ = rawReq["reason"].(string)
				}
				if strings.TrimSpace(exitNote) != "" {
					upPayload["note"] = truncateRunes(exitNote, 200)
				}

			case "wash_dishes":
				upPayload = map[string]any{
					"action": "wash_dishes",
				}
				if did, ok := rawReq["dish_id"].(string); ok && strings.TrimSpace(did) != "" {
					upPayload["dish_id"] = truncateRunes(did, 64)
				}
				if rawCnt, hasCnt := rawReq["count"]; hasCnt && rawCnt != nil {
					cnt, okCnt := asInt64Value(rawCnt)
					if !okCnt || cnt <= 0 || cnt > 99 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DISH_COUNT"})
						return
					}
					upPayload["count"] = cnt
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = truncateRunes(note, 160)
				}

			case "suggest_item_use":
				itemID, _ := rawReq["item_id"].(string)
				if strings.TrimSpace(itemID) == "" {
					itemID, _ = rawReq["target_id"].(string)
				}
				if strings.TrimSpace(itemID) == "" {
					itemID, _ = rawReq["object_id"].(string)
				}
				if strings.TrimSpace(itemID) == "" {
					itemID, _ = rawReq["item_instance_id"].(string)
				}
				if strings.TrimSpace(itemID) == "" {
					itemID, _ = rawReq["item_name"].(string)
				}
				itemID = truncateRunes(itemID, 96)
				if itemID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_ITEM_ID"})
					return
				}
				upPayload = map[string]any{
					"action":  "suggest_item_use",
					"item_id": itemID,
				}
				containmentPayload = map[string]any{
					"action":    "suggest_item_use",
					"target_id": itemID,
				}
				if lbl, ok := rawReq["label"].(string); ok && strings.TrimSpace(lbl) != "" {
					upPayload["label"] = truncateRunes(lbl, 80)
				}
				if sug, ok := rawReq["suggestion"].(string); ok && strings.TrimSpace(sug) != "" {
					upPayload["suggestion"] = truncateRunes(sug, 200)
				}
				sugUse := v07PickStr(rawReq, "suggested_use", "suggestion", "label", "note")
				if strings.TrimSpace(sugUse) != "" {
					containmentPayload["suggested_use"] = truncateRunes(sugUse, 120)
				}
				if tcid, ok := rawReq["target_container_id"].(string); ok && strings.TrimSpace(tcid) != "" {
					containmentPayload["target_container_id"] = truncateRunes(tcid, 96)
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = truncateRunes(note, 200)
					containmentPayload["note"] = truncateRunes(note, 200)
				}

			case "lend_item":
				itemID, _ := rawReq["item_id"].(string)
				if strings.TrimSpace(itemID) == "" {
					itemID, _ = rawReq["object_id"].(string)
				}
				if strings.TrimSpace(itemID) == "" {
					itemID, _ = rawReq["label"].(string)
				}
				if strings.TrimSpace(itemID) == "" {
					itemID, _ = rawReq["item_name"].(string)
				}
				itemID = truncateRunes(itemID, 96)
				if itemID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_ITEM_ID"})
					return
				}
				upPayload = map[string]any{
					"action":  "lend_item",
					"item_id": itemID,
				}
				if iname, ok := rawReq["item_name"].(string); ok && strings.TrimSpace(iname) != "" {
					upPayload["item_name"] = truncateRunes(iname, 80)
				}
				if lbl, ok := rawReq["label"].(string); ok && strings.TrimSpace(lbl) != "" {
					upPayload["label"] = truncateRunes(lbl, 80)
				}
				if rawDur, hasDur := rawReq["duration_hours"]; hasDur && rawDur != nil {
					if dh, okDH := asInt64Value(rawDur); okDH && dh > 0 && dh <= 720 {
						upPayload["duration_hours"] = dh
					}
				}
				if note, ok := rawReq["note"].(string); ok && strings.TrimSpace(note) != "" {
					upPayload["note"] = truncateRunes(note, 200)
				}
				if rawDur, hasDur := rawReq["duration_minutes"]; hasDur && rawDur != nil {
					dm, okDM := asInt64Value(rawDur)
					if !okDM || dm <= 0 || dm > 10080 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DURATION_MINUTES"})
						return
					}
					upPayload["duration_minutes"] = dm
				}
				containmentPayload = map[string]any{
					"action":  "lend_item",
					"item_id": itemID,
				}
				if mode, ok := rawReq["mode"].(string); ok && strings.TrimSpace(mode) != "" {
					containmentPayload["mode"] = strings.ToLower(strings.TrimSpace(mode))
				}
				if toSide, ok := rawReq["to_side"].(string); ok && strings.TrimSpace(toSide) != "" {
					containmentPayload["to_side"] = strings.ToLower(strings.TrimSpace(toSide))
				}
				if n, ok := upPayload["note"].(string); ok && n != "" {
					containmentPayload["note"] = n
				}

			case "preview_lamp_move":
				upPayload = map[string]any{
					"action": "preview_lamp_move",
				}
				for _, sk := range []string{"target_spot", "spot_id", "from_place_id", "to_place_id", "place_id", "area_id", "lamp_id", "note"} {
					if sv, ok := rawReq[sk].(string); ok && strings.TrimSpace(sv) != "" {
						upPayload[sk] = truncateRunes(sv, 80)
					}
				}
				if tz, ok := rawReq["target_zone"].(string); ok && strings.TrimSpace(tz) != "" {
					upPayload["target_zone"] = truncateRunes(tz, 80)
				}
				if rawBr, hasBr := rawReq["brightness"]; hasBr && rawBr != nil {
					br, okBr := asInt64Value(rawBr)
					if !okBr || br < 0 || br > 100 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_BRIGHTNESS"})
						return
					}
					upPayload["brightness"] = br
				}
				// 容纳域灯具预览严格只发 stance_containment_view 白名单字段：from_place_id / to_place_id / commit / note。
				containmentPayload = map[string]any{"action": "preview_lamp_move"}
				if fp, ok := upPayload["from_place_id"].(string); ok && fp != "" {
					containmentPayload["from_place_id"] = fp
				}
				if tp := v07PickStr(upPayload, "to_place_id", "target_zone", "target_spot", "spot_id", "place_id", "area_id"); tp != "" {
					containmentPayload["to_place_id"] = tp
				}
				if rawCmt, hasCmt := rawReq["commit"]; hasCmt {
					if cmtBool, okC := rawCmt.(bool); okC {
						containmentPayload["commit"] = cmtBool
					}
				}
				if n, ok := upPayload["note"].(string); ok && n != "" {
					containmentPayload["note"] = n
				}

			case "restock_pantry":
				ingID, _ := rawReq["ingredient_id"].(string)
				ingID = truncateRunes(ingID, 64)
				if ingID == "egg" {
					ingID = "eggs"
				}
				title, _ := rawReq["label"].(string)
				if strings.TrimSpace(title) == "" {
					title, _ = rawReq["title"].(string)
				}
				title = truncateRunes(title, 64)
				units, okUnits := asInt64Value(rawReq["units_added"])
				if !okUnits {
					units, okUnits = asInt64Value(rawReq["units"])
				}
				if ingID == "" || title == "" || !okUnits || units <= 0 || units > 99 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PANTRY_RESTOCK"})
					return
				}
				cat, _ := rawReq["category"].(string)
				cat = strings.ToLower(strings.TrimSpace(cat))
				if cat == "" {
					switch ingID {
					case "eggs", "tofu", "milk":
						cat = "protein"
					case "tomato", "scallion", "seasonal_produce":
						cat = "produce"
					case "rice", "dried_noodles":
						cat = "staple"
					case "tea_leaves":
						cat = "tea_and_drink"
					case "honey":
						cat = "seasoning"
					default:
						cat = "other"
					}
				}
				unitName, _ := rawReq["unit_name"].(string)
				unitName = truncateRunes(unitName, 16)
				if unitName == "" {
					switch ingID {
					case "eggs":
						unitName = "枚"
					case "dried_noodles":
						unitName = "把"
					case "honey":
						unitName = "勺"
					default:
						unitName = "份"
					}
				}
				upPayload = map[string]any{
					"action":        "restock_pantry",
					"ingredient_id": ingID,
					"label":         title,
					"units_added":   units,
					"category":      cat,
					"unit_name":     unitName,
				}

			case "cook_dish", "cook_or_brew", "consume_dish", "discard_dish", "reheat_dish",
				"consume_ingredient", "occupy_hand_slot", "free_hand_slot", "set_hand_slot",
				"set_subject_contact_posture",
				"accept_contact", "decline_contact", "record_npc_encounter", "record_npc_knowledge",
				"revoke_npc_shared_ref", "record_style_migration",
				"write_private_diary", "adopt_style_trace", "draft_style_trace":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"reason": "SUBJECT_EMBODIED_AUTONOMY_FORBIDDEN",
					"detail": "下厨消耗、双手拿取与私人日记及风格采纳，都由" + d.subjectPronoun() + "自己决定，伴侣端不代为写入",
				})
				return

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_V03_EMBODIED_SOCIAL_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V03_EMBODIED_SOCIAL_UNAVAILABLE",
					"reason":      "日常后台尚未就绪，请稍后再试",
				})
				return
			}

			postPath := "/api/phone/v03/embodied-social"
			postPayload := upPayload
			if containmentPayload != nil {
				postPath = "/api/phone/stance/containment"
				postPayload = containmentPayload
			}
			upDoc, upCode, upErr := d.phonePostJSON(postPath, postPayload, 4*time.Second)
			if containmentPayload != nil {
				upReason := strings.ToUpper(v07PickStr(upDoc, "reason_code", "reason", "error"))
				containmentMissing := upCode == http.StatusNotFound || upCode == http.StatusMethodNotAllowed || upErr != nil || upDoc == nil
				if !containmentMissing && upDoc["ok"] == false {
					containmentMissing = strings.Contains(upReason, "UNKNOWN") || strings.Contains(upReason, "NOT_FOUND") || strings.Contains(upReason, "UNSUPPORTED") || strings.Contains(upReason, "UNIMPLEMENTED")
				}
				if containmentMissing {
					// 旧后端尚未提供书桌容纳接口时，回退到具身社交接口保持兼容。
					upDoc, upCode, upErr = d.phonePostJSON("/api/phone/v03/embodied-social", upPayload, 4*time.Second)
				}
			}
			if upErr == nil && upDoc != nil && upDoc["ok"] == false {
				rcStr, _ := upDoc["reason_code"].(string)
				rcUp := strings.ToUpper(rcStr)
				switch op {
				case "respond_contact":
					if strings.Contains(rcUp, "INVALID_DECISION") || strings.Contains(rcUp, "DECISION") {
						retry := make(map[string]any, len(upPayload))
						for k, v := range upPayload {
							retry[k] = v
						}
						if dStr, ok := upPayload["decision"].(string); ok {
							retry["decision"] = strings.ToUpper(dStr)
						}
						upDoc, upCode, upErr = d.phonePostJSON("/api/phone/v03/embodied-social", retry, 4*time.Second)
					} else if strings.Contains(rcUp, "INVALID_FIELDS") && upPayload["proposal_id"] != nil {
						retry := map[string]any{"action": "respond_contact", "decision": upPayload["decision"]}
						if rn, ok := upPayload["reason_note"]; ok {
							retry["reason_note"] = rn
						}
						upDoc, upCode, upErr = d.phonePostJSON("/api/phone/v03/embodied-social", retry, 4*time.Second)
					}
				case "set_partner_presence":
					if strings.Contains(rcUp, "INVALID_FIELDS") && (upPayload["pose"] != nil || upPayload["declared_minutes"] != nil) {
						retry := map[string]any{
							"action":        "set_partner_presence",
							"presence_mode": upPayload["presence_mode"],
						}
						upDoc, upCode, upErr = d.phonePostJSON("/api/phone/v03/embodied-social", retry, 4*time.Second)
					}
				}
			}
			if upCode == http.StatusNotFound || upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V03_EMBODIED_SOCIAL_UNAVAILABLE",
					"reason":      "当前运行环境尚未部署或暂不可达 0.3 具身社交接口",
				})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["reason"].(string)
				}
				if rc == "" {
					rc = "V03_EMBODIED_SOCIAL_REJECTED"
				}
				statusOut := http.StatusOK
				if upCode == http.StatusForbidden {
					statusOut = http.StatusForbidden
				}
				writePartnerV07JSON(w, statusOut, map[string]any{"ok": false, "reason": rc, "reason_code": upDoc["reason_code"]})
				return
			}
			var cleanData map[string]any
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerV03EmbodiedSocial(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"status":          upDoc["status"],
				"embodied_social": cleanData,
				"data":            cleanData,
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"supported":       false,
				"reason_code":     "V03_EMBODIED_SOCIAL_UNAVAILABLE",
				"embodied_social": nil,
			})
			return
		}
		esDoc, esCode, esErr := d.phoneGetJSON("/api/phone/v03/embodied-social", 3*time.Second)
		if esCode == http.StatusNotFound || esErr != nil || esDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"supported":       false,
				"reason_code":     "V03_EMBODIED_SOCIAL_UNAVAILABLE",
				"embodied_social": nil,
			})
			return
		}
		if okFlag, _ := esDoc["ok"].(bool); !okFlag {
			rc, _ := esDoc["reason_code"].(string)
			if rc == "" {
				rc = "V03_EMBODIED_SOCIAL_UNAVAILABLE"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"supported":       false,
				"reason_code":     rc,
				"embodied_social": nil,
			})
			return
		}
		var cleanSocial map[string]any
		if dMap, ok := esDoc["data"].(map[string]any); ok {
			cleanSocial = scrubPartnerV03EmbodiedSocial(dMap)
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"supported":       true,
			"reason_code":     nil,
			"embodied_social": cleanSocial,
			"data":            cleanSocial,
		})
	})

	// ── 0m. 0.3 三时钟确定性世界投影、慢变量风干放凉与无意义发呆只读视图 (/api/v07/v03-clock) ──
	mux.HandleFunc("/api/v07/v03-clock", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
				"ok":     false,
				"reason": "SUBJECT_CLOCK_AUTONOMY_FORBIDDEN",
				"detail": "三时钟投影推进、闪念蒸发与无目的放空均属" + d.subjectPronoun() + "与后台物理时钟域，伴侣端仅作零写入观察",
			})
			return
		}
		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "V03_CLOCK_UNAVAILABLE",
				"clock":       nil,
			})
			return
		}
		clkDoc, clkCode, clkErr := d.phoneGetJSON("/api/phone/v03/clock", 3*time.Second)
		if clkCode == http.StatusNotFound || clkErr != nil || clkDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "V03_CLOCK_UNAVAILABLE",
				"clock":       nil,
			})
			return
		}
		if okFlag, _ := clkDoc["ok"].(bool); !okFlag {
			rc, _ := clkDoc["reason_code"].(string)
			if rc == "" {
				rc = "V03_CLOCK_UNAVAILABLE"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"clock":       nil,
			})
			return
		}
		var cleanClock map[string]any
		if dMap, ok := clkDoc["data"].(map[string]any); ok {
			cleanClock = scrubPartnerV03Clock(dMap)
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   true,
			"reason_code": nil,
			"clock":       cleanClock,
			"data":        cleanClock,
		})
	})

	// ── 0n. 0.4 街区院子晾晒、耐受盆栽、手作守恒与街坊公共借还 (/api/v07/v04-neighborhood) ──
	mux.HandleFunc("/api/v07/v04-neighborhood", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 16384, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			op, _ := rawReq["op"].(string)
			if op == "" {
				op, _ = rawReq["action"].(string)
			}
			op = strings.ToLower(strings.TrimSpace(op))
			opKey := v04OperationKey(rawReq, "v04nb-"+op)

			var upPayload map[string]any
			switch op {
			case "set_local_weather":
				wth, _ := rawReq["weather"].(string)
				wth = strings.ToLower(strings.TrimSpace(wth))
				switch wth {
				case "clear", "drizzle", "rain":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_WEATHER"})
					return
				}
				af := "medium"
				if afRaw, exists := rawReq["airflow"]; exists && afRaw != nil {
					afStr, ok := afRaw.(string)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_AIRFLOW"})
						return
					}
					afStr = strings.ToLower(strings.TrimSpace(afStr))
					if afStr != "" {
						af = afStr
					}
				}
				switch af {
				case "weak", "medium", "strong":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_AIRFLOW"})
					return
				}
				// 季节可选：省略或 "" 表示不改季节；非空必须是四季白名单之一。
				season := ""
				if seasonRaw, hasSeason := rawReq["season"]; hasSeason && seasonRaw != nil {
					seasonStr, ok := seasonRaw.(string)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SEASON"})
						return
					}
					seasonStr = strings.ToLower(strings.TrimSpace(seasonStr))
					switch seasonStr {
					case "":
						// 省略，不写入荷载。
					case "spring", "summer", "autumn", "winter":
						season = seasonStr
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SEASON"})
						return
					}
				}
				upPayload = map[string]any{
					"action":        "set_local_weather",
					"weather":       wth,
					"airflow":       af,
					"operation_key": opKey,
				}
				if season != "" {
					upPayload["season"] = season
				}

			case "hang_or_collect_cloth":
				itemID := "wet_cloth_main"
				if rawID, ok := rawReq["item_id"].(string); ok && v04TruncateRunes(rawID, 64) != "" {
					itemID = v04TruncateRunes(rawID, 64)
				}
				opKind, _ := rawReq["op_kind"].(string)
				opKind = strings.ToLower(strings.TrimSpace(opKind))
				switch opKind {
				case "wet_and_hang", "move_spot", "collect":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CLOTH_OP_KIND"})
					return
				}
				spotID, _ := rawReq["spot_id"].(string)
				spotID = strings.ToLower(strings.TrimSpace(spotID))
				if spotID != "" {
					switch spotID {
					case "home_rack", "porch_hook", "yard_line":
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CLOTH_SPOT_ID"})
						return
					}
				}
				upPayload = map[string]any{
					"action":        "hang_or_collect_cloth",
					"item_id":       itemID,
					"op_kind":       opKind,
					"operation_key": opKey,
				}
				if spotID != "" {
					upPayload["spot_id"] = spotID
				}

			case "water_or_move_plant":
				opKind, _ := rawReq["op_kind"].(string)
				opKind = strings.ToLower(strings.TrimSpace(opKind))
				switch opKind {
				case "water", "move", "toggle_public_care":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PLANT_OP_KIND"})
					return
				}
				targetPlace, _ := rawReq["target_place_id"].(string)
				targetPlace = strings.ToLower(strings.TrimSpace(targetPlace))
				if targetPlace != "" {
					switch targetPlace {
					case "home", "porch", "yard":
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PLANT_PLACE_ID"})
						return
					}
				} else if opKind == "move" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_TARGET_PLACE_ID"})
					return
				}
				upPayload = map[string]any{
					"action":        "water_or_move_plant",
					"op_kind":       opKind,
					"operation_key": opKey,
				}
				if targetPlace != "" {
					upPayload["target_place_id"] = targetPlace
				}
				if rawPC, hasPC := rawReq["public_care_enabled"]; hasPC && rawPC != nil {
					pcBool, ok := rawPC.(bool)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PUBLIC_CARE_BOOL"})
						return
					}
					upPayload["public_care_enabled"] = pcBool
				}

			case "post_public_notice":
				titleRaw, _ := rawReq["title"].(string)
				bodyRaw, _ := rawReq["body"].(string)
				title := v04TruncateRunes(titleRaw, 80)
				bodyTxt := v04TruncateRunes(bodyRaw, 280)
				if title == "" || bodyTxt == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_NOTICE_CONTENT"})
					return
				}
				validHours := 24
				if rawVH, hasVH := rawReq["valid_hours"]; hasVH && rawVH != nil {
					vh, ok := asInt64Value(rawVH)
					if !ok || vh < 1 || vh > 168 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_VALID_HOURS"})
						return
					}
					validHours = int(vh)
				}
				upPayload = map[string]any{
					"action":        "post_public_notice",
					"title":         title,
					"body":          bodyTxt,
					"valid_hours":   validHours,
					"operation_key": opKey,
				}
				if edgeRaw, ok := rawReq["roadblock_edge"].(string); ok {
					if edge := v04TruncateRunes(edgeRaw, 64); edge != "" {
						upPayload["roadblock_edge"] = edge
					}
				}

			case "set_roadblock":
				routeID, _ := rawReq["route_id"].(string)
				routeID = strings.ToLower(strings.TrimSpace(routeID))
				switch routeID {
				case "open_shortcut", "eaves_walkway", "street_to_bookstore", "street_to_riverside":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ROUTE_ID"})
					return
				}
				blockedVal, ok := rawReq["blocked"].(bool)
				if !ok {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_BLOCKED_BOOL"})
					return
				}
				upPayload = map[string]any{
					"action":        "set_roadblock",
					"route_id":      routeID,
					"blocked":       blockedVal,
					"operation_key": opKey,
				}
				if rsnRaw, ok := rawReq["reason"].(string); ok {
					if rsn := v04TruncateRunes(rsnRaw, 160); rsn != "" {
						upPayload["reason"] = rsn
					}
				}

			case "shared_shelf_loan":
				opKind, _ := rawReq["op_kind"].(string)
				opKind = strings.ToLower(strings.TrimSpace(opKind))
				switch opKind {
				case "borrow", "return", "request_extension":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_LOAN_OP_KIND"})
					return
				}
				toolID, _ := rawReq["tool_id"].(string)
				toolID = strings.ToLower(strings.TrimSpace(toolID))
				switch toolID {
				case "paper_ruler", "craft_clips":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TOOL_ID"})
					return
				}
				upPayload = map[string]any{
					"action":        "shared_shelf_loan",
					"op_kind":       opKind,
					"tool_id":       toolID,
					"operation_key": opKey,
				}
				if rawExt, hasExt := rawReq["extension_hours"]; hasExt && rawExt != nil {
					eh, ok := asInt64Value(rawExt)
					if !ok || eh < 1 || eh > 168 {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_EXTENSION_HOURS"})
						return
					}
					upPayload["extension_hours"] = int(eh)
				}

			case "interact_cafe_resident":
				if bad := v08HasForbiddenPartnerField(rawReq); bad != "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				cleanCafeText := func(v any) (string, bool) {
					if v == nil {
						return "", true
					}
					s, ok := v.(string)
					if !ok {
						return "", false
					}
					s = strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(s)
					s = strings.Join(strings.Fields(s), " ")
					return v04TruncateRunes(s, 160), true
				}
				noteTxt, okN := cleanCafeText(rawReq["note"])
				coasterTxt, okC := cleanCafeText(rawReq["coaster_text"])
				if !okN || !okC {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CAFE_NOTE"})
					return
				}
				if noteTxt == "" && coasterTxt == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_CAFE_NOTE"})
					return
				}
				upPayload = map[string]any{
					"action":        "interact_cafe_resident",
					"operation_key": opKey,
				}
				if noteTxt != "" {
					upPayload["note"] = noteTxt
				}
				if coasterTxt != "" {
					upPayload["coaster_text"] = coasterTxt
				}

			case "inscribe_card", "cut_paper", "write_place_booklet", "start_journey", "advance_journey":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"reason": "SUBJECT_V04_NEIGHBORHOOD_FORBIDDEN",
					"detail": "私人铭写、小册记录与主体亲自出行属于" + d.subjectPronoun() + "自己的动作，伴侣端不代为写入",
				})
				return

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_V04_NEIGHBORHOOD_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V04_NEIGHBORHOOD_UNAVAILABLE",
					"reason":      "日常后台尚未就绪，请稍后再试",
				})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/v04/neighborhood", upPayload, 4*time.Second)
			if upCode == http.StatusNotFound || upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V04_NEIGHBORHOOD_UNAVAILABLE",
					"reason":      "当前运行环境尚未部署或暂不可达 0.4 街区院子接口",
				})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["reason"].(string)
				}
				if rc == "" {
					rc = "V04_NEIGHBORHOOD_REJECTED"
				}
				statusOut := http.StatusOK
				if upCode == http.StatusForbidden {
					statusOut = http.StatusForbidden
				}
				writePartnerV07JSON(w, statusOut, map[string]any{"ok": false, "reason": rc, "reason_code": upDoc["reason_code"]})
				return
			}
			var cleanData map[string]any
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerV04Neighborhood(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"status":       upDoc["status"],
				"neighborhood": cleanData,
				"data":         cleanData,
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"supported":    false,
				"reason_code":  "V04_NEIGHBORHOOD_UNAVAILABLE",
				"neighborhood": nil,
			})
			return
		}
		nbDoc, nbCode, nbErr := d.phoneGetJSON("/api/phone/v04/neighborhood", 3*time.Second)
		if nbCode == http.StatusNotFound || nbErr != nil || nbDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"supported":    false,
				"reason_code":  "V04_NEIGHBORHOOD_UNAVAILABLE",
				"neighborhood": nil,
			})
			return
		}
		if okFlag, _ := nbDoc["ok"].(bool); !okFlag {
			rc, _ := nbDoc["reason_code"].(string)
			if rc == "" {
				rc = "V04_NEIGHBORHOOD_UNAVAILABLE"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"supported":    false,
				"reason_code":  rc,
				"neighborhood": nil,
			})
			return
		}
		dMap, _ := nbDoc["data"].(map[string]any)
		if dMap == nil {
			dMap = nbDoc
		}
		cleanData := scrubPartnerV04Neighborhood(dMap)
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"supported":    true,
			"neighborhood": cleanData,
			"data":         cleanData,
		})
	})

	// ── 0o. 0.4 弹性日常、共享小本子、局部小试验与十分钟玩心 (/api/v07/v04-elastic-play) ──
	mux.HandleFunc("/api/v07/v04-elastic-play", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 16384, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			op, _ := rawReq["op"].(string)
			if op == "" {
				op, _ = rawReq["action"].(string)
			}
			op = strings.ToLower(strings.TrimSpace(op))
			opKey := v04OperationKey(rawReq, "v04ep-"+op)

			var upPayload map[string]any
			switch op {
			case "append_shared_notebook":
				txtRaw, _ := rawReq["text"].(string)
				txt := v04TruncateRunes(txtRaw, 500)
				if txt == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_NOTEBOOK_TEXT"})
					return
				}
				upPayload = map[string]any{
					"action":        "append_shared_notebook",
					"text":          txt,
					"operation_key": opKey,
				}
				if rawHead, hasHead := rawReq["expected_head_revision"]; hasHead && rawHead != nil {
					switch hv := rawHead.(type) {
					case string:
						if hs := v04TruncateRunes(hv, 96); hs != "" {
							upPayload["expected_head_revision"] = hs
						}
					default:
						if hi, ok := asInt64Value(rawHead); ok {
							upPayload["expected_head_revision"] = int(hi)
						}
					}
				}
				if srRaw, ok := rawReq["sketch_ref"].(string); ok {
					if sr := v04TruncateRunes(srRaw, 96); sr != "" {
						upPayload["sketch_ref"] = sr
					}
				}
				if scRaw, ok := rawReq["sketch_caption_cn"].(string); ok {
					if sc := v04TruncateRunes(scRaw, 80); sc != "" {
						upPayload["sketch_caption_cn"] = sc
					}
				}
				// 无截止日接龙本：显式剥离截止日、等待天数与逾期天数字段。
				delete(upPayload, "due_date")
				delete(upPayload, "waiting_days")
				delete(upPayload, "overdue_days")

			case "share_reading_notice":
				mtRaw, _ := rawReq["material_title"].(string)
				lnRaw, _ := rawReq["line_note"].(string)
				mt := v04TruncateRunes(mtRaw, 120)
				ln := v04TruncateRunes(lnRaw, 280)
				pg, okPg := asInt64Value(rawReq["page"])
				if mt == "" || ln == "" || !okPg || pg < 1 || pg > 100000 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_READING_NOTICE"})
					return
				}
				upPayload = map[string]any{
					"action":         "share_reading_notice",
					"material_title": mt,
					"page":           int(pg),
					"line_note":      ln,
					"operation_key":  opKey,
				}

			case "share_distinct_annotation":
				// 同读一页 · 各自带回不一样的注意：不打理解分，只公开各自注意到的角落或句段。
				detailRaw, _ := rawReq["noticed_detail_cn"].(string)
				detail := v04TruncateRunes(detailRaw, 240)
				mtRaw, _ := rawReq["material_title"].(string)
				mt := v04TruncateRunes(mtRaw, 120)
				srcRaw, _ := rawReq["source_ref"].(string)
				srcRef := v04TruncateRunes(srcRaw, 120)
				pg, okPg := asInt64Value(rawReq["page"])
				if detail == "" || !okPg || pg < 1 || pg > 100000 || (mt == "" && srcRef == "") {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DISTINCT_ANNOTATION"})
					return
				}
				upPayload = map[string]any{
					"action":            "share_distinct_annotation",
					"noticed_detail_cn": detail,
					"page":              int(pg),
					"operation_key":     opKey,
				}
				if mt != "" {
					upPayload["material_title"] = mt
				}
				if srcRef != "" {
					upPayload["source_ref"] = srcRef
				}
				if qRaw, ok := rawReq["quote_excerpt_cn"].(string); ok {
					if q := v04TruncateRunes(qRaw, 160); q != "" {
						upPayload["quote_excerpt_cn"] = q
					}
				}
				if arRaw, ok := rawReq["annotation_ref"].(string); ok {
					if ar := v04TruncateRunes(arRaw, 120); ar != "" {
						upPayload["annotation_ref"] = ar
					}
				}
				if sw, ok := rawReq["shared_with_partner"].(bool); ok {
					upPayload["shared_with_partner"] = sw
				}

			case "propose_or_respond_experiment":
				expOp, _ := rawReq["exp_op"].(string)
				expOp = strings.ToLower(strings.TrimSpace(expOp))
				switch expOp {
				case "propose", "record_take", "resolve", "pause_keep_both":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_EXP_OP"})
					return
				}
				upPayload = map[string]any{
					"action":        "propose_or_respond_experiment",
					"exp_op":        expOp,
					"operation_key": opKey,
				}
				optLimits := []struct {
					key string
					max int
				}{
					{"experiment_id", 64},
					{"title", 120},
					{"question", 240},
					{"original_snippet", 600},
					{"candidate_snippet", 600},
					{"take_text", 400},
					{"outcome", 240},
					{"target_work_ref", 120},
					{"divergence_memo_cn", 240},
				}
				for _, spec := range optLimits {
					if sv, ok := rawReq[spec.key].(string); ok {
						if tv := v04TruncateRunes(sv, spec.max); tv != "" {
							upPayload[spec.key] = tv
						}
					}
				}
				if expOp == "propose" && upPayload["title"] == nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_EXPERIMENT_TITLE"})
					return
				}
				if expOp == "record_take" && (upPayload["experiment_id"] == nil || upPayload["take_text"] == nil) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_EXPERIMENT_TAKE"})
					return
				}
				if expOp == "resolve" && upPayload["experiment_id"] == nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_EXPERIMENT_ID"})
					return
				}

			case "teach_scoped_preference":
				scope, _ := rawReq["scope"].(string)
				scope = strings.ToLower(strings.TrimSpace(scope))
				switch scope {
				case "partner_explanation", "work_revision", "world_claim_reported", "work_note":
				case "private_story", "casual_chat", "diary":
					const protectedCN = "个人故事、私密日记与日常闲聊保留原本笔法，不接受外部规矩改写"
					writePartnerV07JSON(w, http.StatusConflict, map[string]any{
						"ok":          false,
						"reason_code": "PRIVATE_STORY_SCOPE_PROTECTED",
						"reason":      protectedCN,
						"detail":      protectedCN,
					})
					return
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PREFERENCE_SCOPE"})
					return
				}
				instRaw, _ := rawReq["instruction"].(string)
				inst := v04TruncateRunes(instRaw, 240)
				if inst == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_PREFERENCE_INSTRUCTION"})
					return
				}
				upPayload = map[string]any{
					"action":        "teach_scoped_preference",
					"scope":         scope,
					"instruction":   inst,
					"operation_key": opKey,
				}

			case "request_or_answer_practice":
				pracOp, _ := rawReq["practice_op"].(string)
				pracOp = strings.ToLower(strings.TrimSpace(pracOp))
				switch pracOp {
				case "request_prompt", "submit_answer", "close_practice":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PRACTICE_OP"})
					return
				}
				upPayload = map[string]any{
					"action":        "request_or_answer_practice",
					"practice_op":   pracOp,
					"operation_key": opKey,
				}
				if tpRaw, ok := rawReq["topic"].(string); ok {
					if tp := v04TruncateRunes(tpRaw, 120); tp != "" {
						upPayload["topic"] = tp
					}
				}
				if ansRaw, ok := rawReq["answer_text"].(string); ok {
					if ans := v04TruncateRunes(ansRaw, 600); ans != "" {
						upPayload["answer_text"] = ans
					}
				}
				if pracOp == "submit_answer" && upPayload["answer_text"] == nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_PRACTICE_ANSWER"})
					return
				}

			case "play_temporary_game":
				gameOp, _ := rawReq["game_op"].(string)
				gameOp = strings.ToLower(strings.TrimSpace(gameOp))
				switch gameOp {
				case "start", "play_turn", "stop", "save_keepsake":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_GAME_OP"})
					return
				}
				upPayload = map[string]any{
					"action":        "play_temporary_game",
					"game_op":       gameOp,
					"operation_key": opKey,
				}
				if gkRaw, ok := rawReq["game_kind"].(string); ok && strings.TrimSpace(gkRaw) != "" {
					gk := strings.ToLower(strings.TrimSpace(gkRaw))
					switch gk {
					case "odd_naming", "word_chain", "object_logbook":
						upPayload["game_kind"] = gk
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_GAME_KIND"})
						return
					}
				} else if gameOp == "start" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_GAME_KIND"})
					return
				}
				for _, spec := range []struct {
					key string
					max int
				}{
					{"prop_label", 80},
					{"rule_summary", 200},
					{"turn_text", 300},
					{"keepsake_title", 120},
					{"fictional_prop_object_id", 64},
					{"fictional_role_cn", 120},
				} {
					if sv, ok := rawReq[spec.key].(string); ok {
						if tv := v04TruncateRunes(sv, spec.max); tv != "" {
							upPayload[spec.key] = tv
						}
					}
				}
				if gameOp == "play_turn" && upPayload["turn_text"] == nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_TURN_TEXT"})
					return
				}

			case "respond_prepared_surprise":
				sidRaw, _ := rawReq["surprise_id"].(string)
				sid := v04TruncateRunes(sidRaw, 64)
				dec, _ := rawReq["decision"].(string)
				dec = strings.ToLower(strings.TrimSpace(dec))
				if sid == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_SURPRISE_ID"})
					return
				}
				switch dec {
				case "reveal", "later":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SURPRISE_DECISION"})
					return
				}
				upPayload = map[string]any{
					"action":        "respond_prepared_surprise",
					"surprise_id":   sid,
					"decision":      dec,
					"operation_key": opKey,
				}

			case "note_admin_world_change":
				// 伴侣端只转述房间管理方的改动；subject_opinion_cn 只能由本人补写，任何伪造一律拒绝。
				if _, hasOpinion := rawReq["subject_opinion_cn"]; hasOpinion {
					writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
						"ok":     false,
						"reason": "FORBIDDEN_ACTOR_SIDE",
						"detail": "房间改动的感受只能由" + d.subjectPronoun() + "本人补写，伴侣端不能代为署名。",
					})
					return
				}
				csRaw, _ := rawReq["change_summary_cn"].(string)
				cs := v04TruncateRunes(csRaw, 200)
				if cs == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_WORLD_CHANGE_SUMMARY"})
					return
				}
				// 只转发 action + change_summary_cn + operation_key，绝不携带其他外键。
				upPayload = map[string]any{
					"action":            "note_admin_world_change",
					"change_summary_cn": cs,
					"operation_key":     opKey,
				}

			case "draw_tiebreaker_lot":
				optA, _ := rawReq["option_a"].(string)
				optB, _ := rawReq["option_b"].(string)
				method, _ := rawReq["method"].(string)
				optA = strings.TrimSpace(optA)
				optB = strings.TrimSpace(optB)
				method = strings.ToLower(strings.TrimSpace(method))
				if optA == "" || optB == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_OPTIONS"})
					return
				}
				if method != "window_umbrella" && method != "paper_ball" {
					method = "paper_ball"
				}
				upPayload = map[string]any{
					"action":        "draw_tiebreaker_lot",
					"option_a":      v04TruncateRunes(optA, 80),
					"option_b":      v04TruncateRunes(optB, 80),
					"method":        method,
					"operation_key": opKey,
				}

			case "tear_tiebreaker_lot":
				lotID, _ := rawReq["lot_id"].(string)
				lotID = strings.TrimSpace(lotID)
				if lotID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_LOT_ID"})
					return
				}
				upPayload = map[string]any{
					"action":        "tear_tiebreaker_lot",
					"lot_id":        v04TruncateRunes(lotID, 80),
					"operation_key": opKey,
				}
				if prefOpt, ok := rawReq["preferred_option"].(string); ok && strings.TrimSpace(prefOpt) != "" {
					upPayload["preferred_option"] = v04TruncateRunes(strings.TrimSpace(prefOpt), 80)
				}

			case "prepare_surprise", "offer_surprise", "draft_two_phrasings", "set_day_direction":
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"reason": "SUBJECT_ELASTIC_PLAY_FORBIDDEN",
					"detail": "悄悄准备小惊喜、私下草拟两种说法与今日方向属于" + d.subjectPronoun() + "自己的私人空间，伴侣端不代为写入",
				})
				return

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_V04_ELASTIC_PLAY_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V04_ELASTIC_PLAY_UNAVAILABLE",
					"reason":      "日常后台尚未就绪，请稍后再试",
				})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/v04/elastic-play", upPayload, 4*time.Second)
			if upCode == http.StatusNotFound || upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V04_ELASTIC_PLAY_UNAVAILABLE",
					"reason":      "当前运行环境尚未部署或暂不可达 0.4 弹性日常玩心接口",
				})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				rc = strings.TrimSpace(rc)
				if rc == "" {
					rc, _ = upDoc["reason"].(string)
					rc = strings.TrimSpace(rc)
				}
				if rc == "" {
					rc = "V04_ELASTIC_PLAY_REJECTED"
				}
				if upCode == http.StatusConflict || strings.EqualFold(rc, "PRIVATE_STORY_SCOPE_PROTECTED") {
					reasonCN := ""
					for _, k := range []string{"detail", "reason_cn", "message", "reason"} {
						if s, ok := upDoc[k].(string); ok {
							s = strings.TrimSpace(s)
							if s != "" && !strings.EqualFold(s, rc) {
								reasonCN = v04TruncateRunes(s, 200)
								break
							}
						}
					}
					if reasonCN == "" && strings.EqualFold(rc, "PRIVATE_STORY_SCOPE_PROTECTED") {
						reasonCN = "个人故事、私密日记与日常闲聊保留原本笔法，不接受外部规矩改写"
					}
					if reasonCN == "" {
						reasonCN = rc
					}
					writePartnerV07JSON(w, http.StatusConflict, map[string]any{
						"ok":          false,
						"reason":      reasonCN,
						"reason_code": rc,
						"detail":      reasonCN,
					})
					return
				}
				statusOut := http.StatusOK
				if upCode == http.StatusForbidden {
					statusOut = http.StatusForbidden
				}
				writePartnerV07JSON(w, statusOut, map[string]any{"ok": false, "reason": rc, "reason_code": upDoc["reason_code"]})
				return
			}
			var cleanData map[string]any
			if dMap, ok := upDoc["data"].(map[string]any); ok {
				cleanData = scrubPartnerV04ElasticPlay(dMap)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"status":       upDoc["status"],
				"elastic_play": cleanData,
				"data":         cleanData,
			})
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"supported":    false,
				"reason_code":  "V04_ELASTIC_PLAY_UNAVAILABLE",
				"elastic_play": nil,
			})
			return
		}
		epDoc, epCode, epErr := d.phoneGetJSON("/api/phone/v04/elastic-play", 3*time.Second)
		if epCode == http.StatusNotFound || epErr != nil || epDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"supported":    false,
				"reason_code":  "V04_ELASTIC_PLAY_UNAVAILABLE",
				"elastic_play": nil,
			})
			return
		}
		if okFlag, _ := epDoc["ok"].(bool); !okFlag {
			rc, _ := epDoc["reason_code"].(string)
			if rc == "" {
				rc = "V04_ELASTIC_PLAY_UNAVAILABLE"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"supported":    false,
				"reason_code":  rc,
				"elastic_play": nil,
			})
			return
		}
		dMap, _ := epDoc["data"].(map[string]any)
		if dMap == nil {
			dMap = epDoc
		}
		cleanData := scrubPartnerV04ElasticPlay(dMap)
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"supported":    true,
			"elastic_play": cleanData,
			"data":         cleanData,
		})
	})

	// ── 0p. 0.4 世界体检、隔离试住一小时与明暗视角对照 (/api/v07/v04-builder-trylive) ──
	mux.HandleFunc("/api/v07/v04-builder-trylive", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 16384, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			op, _ := rawReq["op"].(string)
			if op == "" {
				op, _ = rawReq["action"].(string)
			}
			op = strings.ToLower(strings.TrimSpace(op))
			opKey := v04OperationKey(rawReq, "v04bt-"+op)

			var upPayload map[string]any
			switch op {
			case "audit_routes_or_rehearse":
				upPayload = map[string]any{
					"action":        "audit_routes_or_rehearse",
					"operation_key": opKey,
				}
				if ridRaw, ok := rawReq["route_id"].(string); ok {
					if rid := v04TruncateRunes(ridRaw, 64); rid != "" {
						upPayload["route_id"] = rid
					}
				}
				if rawEdges, hasEdges := rawReq["blocked_edges"]; hasEdges && rawEdges != nil {
					edgeSlice, ok := rawEdges.([]any)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_BLOCKED_EDGES"})
						return
					}
					cleanEdges := make([]string, 0, len(edgeSlice))
					for i, item := range edgeSlice {
						if i >= 16 {
							break
						}
						es, ok := item.(string)
						if !ok {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_BLOCKED_EDGES"})
							return
						}
						if te := v04TruncateRunes(es, 64); te != "" {
							cleanEdges = append(cleanEdges, te)
						}
					}
					if len(cleanEdges) > 0 {
						upPayload["blocked_edges"] = cleanEdges
					}
				}

			case "check_scene_prose_gaps":
				proseRaw, _ := rawReq["prose"].(string)
				if strings.TrimSpace(proseRaw) == "" {
					proseRaw, _ = rawReq["scene_prose"].(string)
				}
				prose := v04TruncateRunes(proseRaw, 800)
				if prose == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_SCENE_PROSE"})
					return
				}
				upPayload = map[string]any{
					"action":        "check_scene_prose_gaps",
					"prose":         prose,
					"operation_key": opKey,
				}
				if pidRaw, ok := rawReq["place_id"].(string); ok {
					if pid := v04TruncateRunes(pidRaw, 64); pid != "" {
						upPayload["place_id"] = pid
					}
				}

			case "run_trylive_hour":
				presetID, _ := rawReq["preset_id"].(string)
				presetID = strings.ToLower(strings.TrimSpace(presetID))
				switch presetID {
				case "go_out_and_return", "yard_rain_rescue", "public_notice_and_borrow", "quiet_desk_afternoon":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TRYLIVE_PRESET"})
					return
				}
				upPayload = map[string]any{
					"action":        "run_trylive_hour",
					"preset_id":     presetID,
					"operation_key": opKey,
				}
				if rawInj, hasInj := rawReq["injections"]; hasInj && rawInj != nil {
					injSlice, ok := rawInj.([]any)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TRYLIVE_INJECTIONS"})
						return
					}
					cleanInj := make([]string, 0, len(injSlice))
					seen := map[string]bool{}
					for _, item := range injSlice {
						is, ok := item.(string)
						if !ok {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TRYLIVE_INJECTIONS"})
							return
						}
						iv := strings.ToLower(strings.TrimSpace(is))
						switch iv {
						case "rain", "seat_taken", "roadblock", "restart_gap":
							if !seen[iv] {
								seen[iv] = true
								cleanInj = append(cleanInj, iv)
							}
						default:
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TRYLIVE_INJECTIONS"})
							return
						}
					}
					if len(cleanInj) > 0 {
						upPayload["injections"] = cleanInj
					}
				}

			case "inspect_why_changed":
				objID, _ := rawReq["object_id"].(string)
				objID = strings.ToLower(strings.TrimSpace(objID))
				switch objID {
				case "linen_cloth", "public_notice", "shared_ruler", "porch_plant", "crafted_box":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_INSPECT_OBJECT_ID"})
					return
				}
				upPayload = map[string]any{
					"action":        "inspect_why_changed",
					"object_id":     objID,
					"operation_key": opKey,
				}

			case "preview_world_modification":
				modKind, _ := rawReq["mod_kind"].(string)
				modKind = strings.ToLower(strings.TrimSpace(modKind))
				switch modKind {
				case "move_bench", "delete_place", "block_route":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_MOD_KIND"})
					return
				}
				tidRaw, _ := rawReq["target_id"].(string)
				tid := v04TruncateRunes(tidRaw, 64)
				if tid == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "EMPTY_MOD_TARGET_ID"})
					return
				}
				upPayload = map[string]any{
					"action":        "preview_world_modification",
					"mod_kind":      modKind,
					"target_id":     tid,
					"operation_key": opKey,
				}
				if tpRaw, ok := rawReq["to_place_id"].(string); ok {
					if tp := v04TruncateRunes(tpRaw, 64); tp != "" {
						upPayload["to_place_id"] = tp
					}
				}

			default:
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_V04_BUILDER_TRYLIVE_OP"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V04_BUILDER_TRYLIVE_UNAVAILABLE",
					"reason":      "日常后台尚未就绪，请稍后再试",
				})
				return
			}

			upDoc, upCode, upErr := d.phonePostJSON("/api/phone/v04/builder-trylive", upPayload, 5*time.Second)
			if upCode == http.StatusNotFound || upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"supported":   false,
					"reason_code": "V04_BUILDER_TRYLIVE_UNAVAILABLE",
					"reason":      "当前运行环境尚未部署或暂不可达 0.4 试住与体检接口",
				})
				return
			}
			if okFlag, _ := upDoc["ok"].(bool); !okFlag {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["reason"].(string)
				}
				if rc == "" {
					rc = "V04_BUILDER_TRYLIVE_REJECTED"
				}
				statusOut := http.StatusOK
				if upCode == http.StatusForbidden {
					statusOut = http.StatusForbidden
				}
				writePartnerV07JSON(w, statusOut, map[string]any{"ok": false, "reason": rc, "reason_code": upDoc["reason_code"]})
				return
			}
			var cleanData map[string]any
			dMap, _ := upDoc["data"].(map[string]any)
			if dMap == nil {
				dMap = upDoc
			}
			cleanData = scrubPartnerV04BuilderTryLive(dMap)
			postResp := map[string]any{
				"ok":      true,
				"status":  upDoc["status"],
				"builder": cleanData,
				"data":    cleanData,
			}
			attachBuilderBeaconAndSummaryMirrors(d.cfg, cleanData, postResp)
			writePartnerV07JSON(w, http.StatusOK, postResp)
			return
		}

		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "V04_BUILDER_TRYLIVE_UNAVAILABLE",
				"builder":     nil,
			})
			return
		}
		btDoc, btCode, btErr := d.phoneGetJSON("/api/phone/v04/builder-trylive", 3*time.Second)
		if btCode == http.StatusNotFound || btErr != nil || btDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": "V04_BUILDER_TRYLIVE_UNAVAILABLE",
				"builder":     nil,
			})
			return
		}
		if okFlag, _ := btDoc["ok"].(bool); !okFlag {
			rc, _ := btDoc["reason_code"].(string)
			if rc == "" {
				rc = "V04_BUILDER_TRYLIVE_UNAVAILABLE"
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          true,
				"supported":   false,
				"reason_code": rc,
				"builder":     nil,
			})
			return
		}
		dMap, _ := btDoc["data"].(map[string]any)
		if dMap == nil {
			dMap = btDoc
		}
		cleanData := scrubPartnerV04BuilderTryLive(dMap)
		getResp := map[string]any{
			"ok":        true,
			"supported": true,
			"builder":   cleanData,
			"data":      cleanData,
		}
		attachBuilderBeaconAndSummaryMirrors(d.cfg, cleanData, getResp)
		writePartnerV07JSON(w, http.StatusOK, getResp)
	})

	// ── 1. 房间实物陈设架与今日生活足迹 (/api/v07/room-display) ──
	mux.HandleFunc("/api/v07/room-display", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "仅支持 GET 请求"})
			return
		}
		out := map[string]any{
			"ok":              true,
			"shelf_items":     []map[string]any{},
			"desk_reading":    map[string]any{},
			"wall_photos":     []map[string]any{},
			"day_footprints":  []map[string]any{},
			"workbench":       map[string]any{},
			"shared_palettes": []map[string]any{},
			"keepsakes":       []map[string]any{},
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, scrubPartnerSubjectPrivacyDeep(out))
			return
		}

		t0 := time.Now()
		const parallelTimeout = 2500 * time.Millisecond

		var (
			invDoc  map[string]any
			invCode int
			invErr  error

			wDoc  map[string]any
			wCode int
			wErr  error

			rDoc  map[string]any
			rCode int
			rErr  error

			dpDoc  map[string]any
			dpCode int
			dpErr  error

			aDoc  map[string]any
			aCode int
			aErr  error

			dDoc  map[string]any
			dCode int
			dErr  error

			stDoc  map[string]any
			stCode int
			stErr  error

			wbDoc  map[string]any
			wbCode int
			wbErr  error

			cmDoc  map[string]any
			cmCode int
			cmErr  error

			ksDoc  map[string]any
			ksCode int
			ksErr  error

			wpBundle map[string]any
		)

		wpCh := make(chan map[string]any, 1)
		go func(cfgSnap Config) {
			wpCh <- loadWorldPackageBundle(cfgSnap)
		}(d.cfg)

		var wg sync.WaitGroup
		wg.Add(10)
		go func() {
			defer wg.Done()
			invDoc, invCode, invErr = d.phoneGetJSON("/api/phone/inventory", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			wDoc, wCode, wErr = d.phoneGetJSON("/api/phone/world", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			rDoc, rCode, rErr = d.phoneGetJSON("/api/phone/reading/material", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			dpDoc, dpCode, dpErr = d.phoneGetJSON("/api/phone/desk/presence", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			aDoc, aCode, aErr = d.phoneGetJSON("/api/phone/album", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			dDoc, dCode, dErr = d.phoneGetJSON("/api/phone/decisions/review?limit=8", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			stDoc, stCode, stErr = d.phoneGetJSON("/api/phone/today/story", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			wbDoc, wbCode, wbErr = d.phoneGetJSON("/api/phone/home/workbench", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			cmDoc, cmCode, cmErr = d.phoneGetJSON("/api/phone/v02/crossmodal", parallelTimeout)
		}()
		go func() {
			defer wg.Done()
			ksDoc, ksCode, ksErr = d.phoneGetJSON("/api/phone/home/keepsakes", parallelTimeout)
		}()
		wg.Wait()

		shelf := make([]map[string]any, 0, 10)
		footprints := make([]map[string]any, 0, 12)

		// 1) 从背包与世界状态获取已购私人物品与房间内小物（中文化名称映射 + 过滤硬装大件 + 跨源去重）
		objNameMap := map[string]string{
			"virtual_snack_wafer": "虚拟小点心",
			"rice_ball_home":      "饭团",
			"water_bottle_home":   "瓶装水",
			"home_notes07":        "桌角便签本",
			"warm_tea_cup":        "热茶杯",
			"herbal_tea_pack":     "草本茶包",
			"green_tea_bottle":    "绿茶饮料",
			"coffee_drip_bag":     "挂耳咖啡",
			"fruit_jelly_cup":     "水果果冻",
			"potted_plant_home":   "窗台小盆栽",
			"desk_lamp_warm":      "暖光小台灯",
			"canvas_tote_bag":     "帆布挎包",
			"hand_cream_tube":     "护手霜",
			"bookmark_brass":      "黄铜书签",
			"seashell_jar":        "海玻璃收纳瓶",
			"postcards_coastal":   "海边明信片",
			"cushion_soft":        "软靠垫",
			"throw_blanket":       "针织盖毯",
			"sketch_notebook":     "速写本",
			"fountain_pen_home":   "钢笔",
		}
		fixedStructuralSet := map[string]bool{}
		isStructuralObjectID := func(oid string) bool {
			l := strings.ToLower(strings.TrimSpace(oid))
			if l == "" {
				return false
			}
			if fixedStructuralSet[l] {
				return true
			}
			for _, pfx := range []string{
				"home_bed", "home_wardrobe", "home_closet", "home_desk", "home_table",
				"home_chair", "home_sofa", "home_kitchen", "home_stove", "home_fridge",
				"home_toilet", "home_bath", "home_shower", "home_sink", "home_door",
				"home_window", "home_wall", "home_floor", "home_shelf_fixed", "bed_", "wardrobe_",
			} {
				if strings.HasPrefix(l, pfx) {
					return true
				}
			}
			return false
		}
		isBareASCIIID := func(s string) bool {
			s = strings.TrimSpace(s)
			if s == "" {
				return true
			}
			hasASCIIAlpha := false
			hasUnderscoreOrDigit := false
			for _, r := range s {
				if r > 127 {
					return false
				}
				if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
					hasASCIIAlpha = true
				}
				if r == '_' || r == '-' || (r >= '0' && r <= '9') {
					hasUnderscoreOrDigit = true
				}
			}
			return hasASCIIAlpha && hasUnderscoreOrDigit
		}
		select {
		case wpBundle = <-wpCh:
		case <-time.After(350 * time.Millisecond):
		}
		if wpBundle != nil {
			if rawObjs, ok := wpBundle["objects"].([]any); ok {
				for _, ro := range rawObjs {
					om, ok := ro.(map[string]any)
					if !ok {
						continue
					}
					oid, _ := om["object_id"].(string)
					if oid == "" {
						oid, _ = om["id"].(string)
					}
					oid = strings.TrimSpace(oid)
					if oid == "" {
						continue
					}
					cat, _ := om["category"].(string)
					kind, _ := om["kind"].(string)
					lcat := strings.ToLower(strings.TrimSpace(cat + " " + kind))
					if strings.Contains(lcat, "fixture") || strings.Contains(lcat, "structural") || strings.Contains(lcat, "heavy_furniture") {
						fixedStructuralSet[strings.ToLower(oid)] = true
					}
					if portable, hasP := om["portable"].(bool); hasP && !portable {
						if movable, hasM := om["movable"].(bool); !hasM || !movable {
							if isStructuralObjectID(oid) {
								fixedStructuralSet[strings.ToLower(oid)] = true
							}
						}
					}
					for _, nk := range []string{"name", "label", "title"} {
						if nm, _ := om[nk].(string); strings.TrimSpace(nm) != "" && !isBareASCIIID(nm) {
							objNameMap[oid] = strings.TrimSpace(nm)
							break
						}
					}
				}
			}
		}
		resolveShelfName := func(candidates ...string) string {
			for _, c := range candidates {
				c = strings.TrimSpace(c)
				if c == "" {
					continue
				}
				if mapped, ok := objNameMap[c]; ok && mapped != "" {
					return mapped
				}
				if mapped, ok := objNameMap[strings.ToLower(c)]; ok && mapped != "" {
					return mapped
				}
				if !isBareASCIIID(c) {
					return c
				}
			}
			return ""
		}

		seenShelfKeys := map[string]bool{}
		markAndCheckDup := func(keys ...string) bool {
			for _, k := range keys {
				k = strings.ToLower(strings.TrimSpace(k))
				if k != "" && seenShelfKeys[k] {
					return true
				}
			}
			for _, k := range keys {
				k = strings.ToLower(strings.TrimSpace(k))
				if k != "" {
					seenShelfKeys[k] = true
				}
			}
			return false
		}

		if invErr == nil && invDoc != nil {
			invData, _ := invDoc["data"].(map[string]any)
			if invData == nil {
				invData = invDoc
			}
			if items, ok := invData["items"].([]any); ok {
				for _, raw := range items {
					if m, ok := raw.(map[string]any); ok {
						instID, _ := m["item_instance_id"].(string)
						objID, _ := m["object_id"].(string)
						catID, _ := m["catalog_item_id"].(string)
						rawName, _ := m["name"].(string)
						rawTitle, _ := m["title"].(string)
						if isStructuralObjectID(objID) || isStructuralObjectID(catID) {
							continue
						}
						dispName := resolveShelfName(rawName, rawTitle, objID, catID, instID)
						if dispName == "" {
							continue
						}
						primaryID := strings.TrimSpace(instID)
						if primaryID == "" {
							primaryID = strings.TrimSpace(objID)
						}
						if primaryID == "" {
							primaryID = strings.TrimSpace(catID)
						}
						dedupCatID := catID
						if strings.HasPrefix(strings.TrimSpace(catID), "shop_slot:") {
							dedupCatID = ""
						}
						if markAndCheckDup(instID, objID, dedupCatID, "name:"+dispName) {
							continue
						}
						shelf = append(shelf, map[string]any{
							"id":     primaryID,
							"name":   dispName,
							"source": "inventory",
							"qty":    m["remaining_uses"],
						})
					}
				}
			}
		}
		if wErr == nil && wDoc != nil {
			data, _ := wDoc["data"].(map[string]any)
			if objs, ok := data["objects"].(map[string]any); ok {
				if hereList, ok := objs["here"].([]any); ok {
					for _, raw := range hereList {
						if m, ok := raw.(map[string]any); ok {
							oid, _ := m["object_id"].(string)
							instID, _ := m["item_instance_id"].(string)
							catID, _ := m["catalog_item_id"].(string)
							rawName, _ := m["name"].(string)
							rawLabel, _ := m["label"].(string)
							rawTitle, _ := m["title"].(string)
							if isStructuralObjectID(oid) || isStructuralObjectID(catID) {
								continue
							}
							if fixed, _ := m["fixed"].(bool); fixed {
								continue
							}
							dispName := resolveShelfName(rawName, rawLabel, rawTitle, oid, catID)
							if dispName == "" {
								continue
							}
							primaryID := strings.TrimSpace(oid)
							if primaryID == "" {
								primaryID = strings.TrimSpace(instID)
							}
							dedupCatID := catID
							if strings.HasPrefix(strings.TrimSpace(catID), "shop_slot:") {
								dedupCatID = ""
							}
							if markAndCheckDup(oid, instID, dedupCatID, "name:"+dispName) {
								continue
							}
							shelf = append(shelf, map[string]any{
								"id":     primaryID,
								"name":   dispName,
								"source": "room",
							})
						}
					}
				}
			}
		}

		// 2) 书桌上的共读读物与手稿作品（走 /api/phone/reading/material 并兼容嵌套字段）
		deskInfo := map[string]any{}
		if rErr == nil && rCode == http.StatusOK && rDoc != nil {
			rData, _ := rDoc["data"].(map[string]any)
			if rData == nil {
				rData = rDoc
			}
			mat, _ := rData["material"].(map[string]any)
			pickAny := func(keys ...string) any {
				for _, k := range keys {
					if v, ok := rData[k]; ok && v != nil {
						return v
					}
					if mat != nil {
						if v, ok := mat[k]; ok && v != nil {
							return v
						}
					}
				}
				return nil
			}
			title, _ := rData["title"].(string)
			if strings.TrimSpace(title) == "" && mat != nil {
				title, _ = mat["title"].(string)
			}
			title = strings.TrimSpace(title)
			if title != "" {
				deskInfo["available"] = true
				deskInfo["title"] = title
				pageVal := pickAny("current_page", "page")
				pagesVal := pickAny("total_pages", "pages", "page_count")
				deskInfo["page"] = pageVal
				deskInfo["current_page"] = pageVal
				deskInfo["pages"] = pagesVal
				deskInfo["total_pages"] = pagesVal
				if bm, ok := rData["bookmark"].(map[string]any); ok {
					deskInfo["bookmark_page"] = bm["page"]
				} else if mat != nil {
					if bm2, ok := mat["bookmark"].(map[string]any); ok {
						deskInfo["bookmark_page"] = bm2["page"]
					}
				}
				if deskInfo["bookmark_page"] == nil {
					if bp := pickAny("bookmark_page"); bp != nil {
						deskInfo["bookmark_page"] = bp
					}
				}
				var notes []any
				if ns, ok := rData["annotations"].([]any); ok {
					notes = ns
				} else if mat != nil {
					if ns, ok := mat["annotations"].([]any); ok {
						notes = ns
					}
				}
				if notes != nil {
					deskInfo["annotation_count"] = len(notes)
					if len(notes) > 0 {
						if lastNote, ok := notes[0].(map[string]any); ok {
							deskInfo["latest_annotation"] = scrubPartnerMapDeep(lastNote)
						}
					}
				} else if cnt := pickAny("annotation_count", "annotations_count"); cnt != nil {
					deskInfo["annotation_count"] = cnt
				}
			}
		}

		hasCurrentWork := false
		if dpErr == nil && dpCode == http.StatusOK && dpDoc != nil {
			if okFlag, _ := dpDoc["ok"].(bool); okFlag {
				if dpData, ok := dpDoc["data"].(map[string]any); ok {
					out["desk_presence"] = scrubPartnerMapDeep(dpData)
					if deskMap, ok := dpData["desk"].(map[string]any); ok {
						if cw, ok := deskMap["current_work"].(map[string]any); ok {
							if cwAvail, _ := cw["available"].(bool); cwAvail {
								hasCurrentWork = true
								deskInfo["active_project"] = map[string]any{
									"artifact_id":    cw["artifact_id"],
									"title":          cw["title"],
									"version_number": cw["version_number"],
								}
							}
						}
					}
				}
			}
		}

		anyResponded := invCode > 0 || wCode > 0 || rCode > 0 || dpCode > 0 || aCode > 0 || dCode > 0 || stCode > 0 || wbCode > 0 || cmCode > 0 || ksCode > 0
		if !hasCurrentWork && anyResponded {
			rem := 3200*time.Millisecond - time.Since(t0)
			if rem > 2000*time.Millisecond {
				rem = 2000 * time.Millisecond
			}
			if rem >= 200*time.Millisecond {
				if pDoc, _, err := d.phoneGetJSON("/api/phone/projects", rem); err == nil && pDoc != nil {
					pData, _ := pDoc["data"].(map[string]any)
					if pData == nil {
						pData = pDoc
					}
					if items, ok := pData["items"].([]any); ok && len(items) > 0 {
						if first, ok := items[0].(map[string]any); ok {
							deskInfo["active_project"] = map[string]any{
								"artifact_id":    first["artifact_id"],
								"title":          first["title"],
								"version_number": first["version_number"],
							}
						}
					}
				}
			}
		}

		// 3) 墙上的最新相册照片
		photos := make([]map[string]any, 0, 4)
		if aErr == nil && aDoc != nil {
			aData, _ := aDoc["data"].(map[string]any)
			if aData == nil {
				aData = aDoc
			}
			if items, ok := aData["items"].([]any); ok {
				for i, raw := range items {
					if i >= 4 {
						break
					}
					if m, ok := raw.(map[string]any); ok {
						aid, _ := m["artifact_id"].(string)
						if aid == "" {
							aid, _ = m["id"].(string)
						}
						if aid == "" {
							continue
						}
						photos = append(photos, map[string]any{
							"artifact_id": aid,
							"title":       m["title"],
							"caption":     m["caption"],
							"created_at":  m["created_at"],
							"image_url":   "/api/v05/album/image?id=" + aid,
						})
					}
				}
			}
		}

		// 4) 今日生活足迹（today/story + decision_review）与工坊、房间共享调色盘、纪念物
		out["shelf_items"] = shelf
		out["desk_reading"] = deskInfo
		out["wall_photos"] = photos
		d.populateRoomDisplayExtras(out, stDoc, stCode, stErr, dDoc, dCode, dErr, wbDoc, wbCode, wbErr, cmDoc, cmCode, cmErr, ksDoc, ksCode, ksErr, footprints)
		writePartnerV07JSON(w, http.StatusOK, scrubPartnerSubjectPrivacyDeep(out))
	})

	// ── 1b. 今日叙事摘要与对话实时在场快照 (/api/v07/day-story, /api/v07/talk-presence) ──
	mux.HandleFunc("/api/v07/day-story", d.handleV07DayStory)
	mux.HandleFunc("/api/v07/talk-presence", d.handleV07TalkPresence)

	// ── 2. 主动找你搭话与免打扰设置 (/api/v07/proactive) ──
	mux.HandleFunc("/api/v07/proactive", d.handleV07Proactive)

	// ── 3. 随机生成专属小镇与街区切换 (/api/v07/worldgen & /api/v07/world/generate) ──
	worldThemeCN := map[string]string{
		"procedural":       "全随机专属小镇",
		"coastal_town":     "海滨小镇",
		"mountain_town":    "山间温泉镇",
		"residential_town": "安静住宅街",
		"rural_farming":    "田园村落",
	}
	handleWorldGen := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			py := pyScriptWithInput(v07WorldGenListScript, map[string]any{
				"root":     d.cfg.Root,
				"day_root": d.cfg.DayRoot,
			})
			raw, err := pyExec(d.cfg, py, 10*time.Second)
			if err != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
				return
			}
			var res map[string]any
			if json.Unmarshal([]byte(raw), &res) != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "解析世界包列表失败"})
				return
			}
			if wList, ok := res["worlds"].([]any); ok {
				for _, item := range wList {
					if wm, isMap := item.(map[string]any); isMap {
						if ps, _ := wm["preset"].(string); ps != "" {
							if cn, hasCN := worldThemeCN[ps]; hasCN {
								wm["preset_cn"] = cn
								wm["theme_cn"] = cn
							}
						}
					}
				}
			}
			writePartnerV07JSON(w, 200, res)
			return
		}
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Action    string `json:"action"` // "generate" (默认) | "switch"
			Preset    string `json:"preset"`
			Template  string `json:"template"`
			Theme     string `json:"theme"`
			Name      string `json:"name"`
			Slug      string `json:"slug"`
			Seed      int    `json:"seed"`
			SwitchNow bool   `json:"switch_now"`
		}
		if !decodeStrictJSONObject(w, r, 32*1024, &req) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(req.Action))
		if act == "" {
			act = "generate"
		}
		if act == "switch" {
			slug := strings.ToLower(strings.TrimSpace(req.Slug))
			if !validWorldSlugRe.MatchString(slug) {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "小镇英文代号仅支持小写字母、数字、下划线或连字符（2至40位）"})
				return
			}
			swDoc, swErr := d.switchWorldPackage(slug)
			if swErr != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": swErr.Error()})
				return
			}
			writePartnerV07JSON(w, 200, swDoc)
			return
		}
		if act != "generate" {
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "不支持的小镇操作：" + act})
			return
		}

		tpl := strings.TrimSpace(req.Theme)
		if tpl == "" {
			tpl = strings.TrimSpace(req.Preset)
		}
		if tpl == "" {
			tpl = strings.TrimSpace(req.Template)
		}
		if tpl == "" {
			tpl = "procedural"
		}
		switch tpl {
		case "procedural", "coastal_town", "mountain_town", "residential_town", "rural_farming":
		default:
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "请选择有效的小镇风格模板"})
			return
		}
		seedVal := req.Seed
		if seedVal <= 0 {
			seedVal = 1000 + int(time.Now().UnixNano()%998999)
			if seedVal <= 0 {
				seedVal = 42001
			}
		}
		slug := strings.ToLower(strings.TrimSpace(req.Slug))
		if slug == "" {
			slug = fmt.Sprintf("%s_%d", tpl, seedVal)
		}
		if len(slug) > 40 {
			slug = slug[:40]
		}
		if !validWorldSlugRe.MatchString(slug) {
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "小镇英文代号仅支持小写字母、数字、下划线或连字符（2至40位）"})
			return
		}
		name := strings.TrimSpace(req.Name)
		if len([]rune(name)) > 24 {
			name = string([]rune(name)[:24])
		}
		py := pyScriptWithInput(v07WorldGenRunScript, map[string]any{
			"root":       d.cfg.Root,
			"day_root":   d.cfg.DayRoot,
			"template":   tpl,
			"name":       name,
			"slug":       slug,
			"seed":       seedVal,
			"switch_now": req.SwitchNow,
		})
		raw, err := pyExec(d.cfg, py, 25*time.Second)
		if err != nil {
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
			return
		}
		var res map[string]any
		if json.Unmarshal([]byte(raw), &res) != nil {
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "生成小镇结果解析失败"})
			return
		}
		if okFlag, _ := res["ok"].(bool); okFlag {
			if pStr, _ := res["preset"].(string); pStr != "" {
				if cn, hasCN := worldThemeCN[pStr]; hasCN {
					res["preset_cn"] = cn
					res["theme_cn"] = cn
				}
			}
		}
		if okFlag, _ := res["ok"].(bool); okFlag && req.SwitchNow {
			if swDoc, swErr := d.switchWorldPackage(slug); swErr == nil {
				res["switched"] = true
				res["active_world"] = slug
				res["day_online"] = swDoc["day_online"]
				res["editor_reloaded"] = swDoc["editor_reloaded"]
			} else {
				res["switched"] = false
				res["switch_warning"] = swErr.Error()
			}
		}
		writePartnerV07JSON(w, 200, res)
	}
	mux.HandleFunc("/api/v07/worldgen", handleWorldGen)
	mux.HandleFunc("/api/v07/world/generate", handleWorldGen)

	// ── 4. 一键打包备份与搬家恢复 (/api/v07/backup) ──
	mux.HandleFunc("/api/v07/backup", func(w http.ResponseWriter, r *http.Request) {
		backupDir := filepath.Join(appDataDir(), "backups")
		_ = os.MkdirAll(backupDir, 0o700)

		listBackups := func() []map[string]any {
			entries, listErr := os.ReadDir(backupDir)
			if listErr != nil {
				// 调用方依赖“目录不存在→空列表”的宽松语义，这里保留行为但留痕，不再无声吞掉
				log.Printf("v07 backup: 读取备份目录失败（%v），按空备份列表处理", listErr)
			}
			items := make([]map[string]any, 0, len(entries))
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".tar.gz") {
					continue
				}
				info, err := e.Info()
				if err != nil {
					continue
				}
				items = append(items, map[string]any{
					"name":       e.Name(),
					"size_bytes": info.Size(),
					"size_kb":    (info.Size() + 1023) / 1024,
					"created_at": info.ModTime().Format("2006-01-02 15:04:05"),
					"mtime":      info.ModTime().Unix(),
				})
			}
			sort.Slice(items, func(i, j int) bool {
				mi, _ := items[i]["mtime"].(int64)
				mj, _ := items[j]["mtime"].(int64)
				return mi > mj
			})
			return items
		}

		if r.Method == http.MethodGet {
			list := listBackups()
			writePartnerV07JSON(w, 200, map[string]any{
				"ok":         true,
				"backup_dir": backupDir,
				"backups":    list,
				"items":      list,
			})
			return
		}
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Action string `json:"action"` // "create" | "open_dir" | "restore"
			Name   string `json:"name"`
		}
		if !decodeStrictJSONObject(w, r, 32*1024, &req) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(req.Action))
		switch act {
		case "open_dir":
			_ = exec.Command("explorer.exe", backupDir).Start()
			writePartnerV07JSON(w, 200, map[string]any{"ok": true, "backup_dir": backupDir})
			return

		case "create":
			if d.cfg.isNative() {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "原生实验模式暂不支持 tar 备份（WSL 存档路径不可用）"})
				return
			}
			fname := fmt.Sprintf("nyairo-backup-%s.tar.gz", time.Now().Format("20060102-150405"))
			winOut := filepath.Join(backupDir, fname)
			wslOut := winPathToWSL(winOut)
			if wslOut == "" {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "备份路径转换失败"})
				return
			}
			const tarSecExcludes = "--exclude='.env' --exclude='*.env' --exclude='config.yaml' --exclude='*secret*' --exclude='*capability*' --exclude='__pycache__' --exclude='*.lock' --exclude='*.sock'"
			cmd := fmt.Sprintf(
				"tar %s -czf %s -C / %s %s 2>/dev/null || tar %s -czf %s -C / %s",
				tarSecExcludes,
				shellQuote(wslOut),
				shellQuote(strings.TrimPrefix(d.cfg.Profile, "/")),
				shellQuote(strings.TrimPrefix(d.cfg.DayRoot, "/")),
				tarSecExcludes,
				shellQuote(wslOut),
				shellQuote(strings.TrimPrefix(d.cfg.Profile, "/")),
			)
			if _, err := runBash(d.cfg.Distro, cmd, 30*time.Second); err != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "打包备份失败：" + shortErr(err)})
				return
			}
			info, err := os.Stat(winOut)
			if err != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "未生成备份文件"})
				return
			}
			list := listBackups()
			writePartnerV07JSON(w, 200, map[string]any{
				"ok":         true,
				"created":    fname,
				"name":       fname,
				"path":       winOut,
				"size_bytes": info.Size(),
				"size_kb":    (info.Size() + 1023) / 1024,
				"backup_dir": backupDir,
				"backups":    list,
				"items":      list,
			})
			return

		case "restore":
			if d.cfg.isNative() {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "原生实验模式暂不支持 tar 恢复（WSL 存档路径不可用）"})
				return
			}
			name := filepath.Base(strings.TrimSpace(req.Name))
			if name == "" || !strings.HasSuffix(name, ".tar.gz") || strings.Contains(name, "..") {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "请选择有效的 .tar.gz 备份包"})
				return
			}
			winIn := filepath.Join(backupDir, name)
			if _, err := os.Stat(winIn); err != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "找不到指定的备份文件"})
				return
			}
			wslIn := winPathToWSL(winIn)
			// 解包前先做成员预检（防御纵深，GNU tar 本身也有防护）：逐个核对成员类型与成员名，
			// 拒绝符号链接、绝对路径、Windows 盘符与 ".." 目录穿越成员的包；预检不过绝不执行解包。
			tvOut, tvErr := runBash(d.cfg.Distro, "tar -tvzf "+shellQuote(wslIn), 30*time.Second)
			if tvErr != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "备份包预检失败（无法读取成员清单）：" + shortErr(tvErr)})
				return
			}
			for _, line := range strings.Split(tvOut, "\n") {
				fields := strings.Fields(strings.TrimRight(line, "\r"))
				if len(fields) == 0 {
					continue
				}
				// tar -tv 清单首位是类型位：l 表示符号链接成员
				if strings.HasPrefix(fields[0], "l") {
					log.Printf("v07 backup: 备份包 %s 预检未通过（符号链接成员 %q），拒绝恢复", name, fields[len(fields)-1])
					writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "备份包预检未通过：包含符号链接成员，已拒绝恢复"})
					return
				}
			}
			tzOut, tzErr := runBash(d.cfg.Distro, "tar -tzf "+shellQuote(wslIn), 30*time.Second)
			if tzErr != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "备份包预检失败（无法读取成员列表）：" + shortErr(tzErr)})
				return
			}
			for _, member := range strings.Split(tzOut, "\n") {
				member = strings.TrimRight(strings.TrimSpace(member), "\r")
				if member == "" {
					continue
				}
				if reason := unsafeTarMemberName(member); reason != "" {
					log.Printf("v07 backup: 备份包 %s 预检未通过（%s），拒绝恢复", name, reason)
					writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "备份包预检未通过：" + reason + "，已拒绝恢复"})
					return
				}
			}
			cmd := fmt.Sprintf("tar -xzf %s -C /", shellQuote(wslIn))
			if _, err := runBash(d.cfg.Distro, cmd, 30*time.Second); err != nil {
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "恢复存档失败：" + shortErr(err)})
				return
			}
			writePartnerV07JSON(w, 200, map[string]any{
				"ok":      true,
				"name":    name,
				"message": "已成功从备份包恢复人设、记忆与生活存档",
			})
			return

		default:
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": "不支持的备份操作：" + act})
		}
	})

	// ── 5. 原生无边框桌面安装向导 (/api/v07/setup, /api/v07/setup/browse, /api/v07/setup/launch) ──
	mux.HandleFunc("/api/v07/setup", func(w http.ResponseWriter, r *http.Request) {
		defDir := defaultInstallDir()
		targetExe := filepath.Join(defDir, "nyairo.exe")
		_, errStat := os.Stat(targetExe)
		already := (errStat == nil)

		deskLnk := desktopShortcutPath()
		hasDesk := true
		if already && deskLnk != "" {
			_, errD := os.Stat(deskLnk)
			hasDesk = (errD == nil)
		}

		if r.Method == http.MethodGet {
			writePartnerV07JSON(w, 200, map[string]any{
				"ok":                true,
				"default_dir":       defDir,
				"already_installed": already,
				"version":           versionLabel,
				"autostart":         ReadAutostart().Enabled,
				"desktop_shortcut":  hasDesk,
				"wsl_distro":        d.cfg.Distro,
				"wsl_profile":       d.cfg.Profile,
				"wsl_ready":         installed(d.cfg),
				"standalone":        isStandaloneWizard(),
				"start_route":       startRoute,
			})
			return
		}
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			InstallDir      string `json:"install_dir"`
			DesktopShortcut *bool  `json:"desktop_shortcut"`
			Autostart       *bool  `json:"autostart"`
		}
		if !decodeStrictJSONObject(w, r, 32*1024, &req) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		dir := strings.TrimSpace(req.InstallDir)
		if dir == "" {
			dir = defDir
		}
		deskOn := true
		if req.DesktopShortcut != nil {
			deskOn = *req.DesktopShortcut
		}
		autoOn := ReadAutostart().Enabled
		if req.Autostart != nil {
			autoOn = *req.Autostart
		}

		installedExe, err := performNativeSetup(dir, deskOn, autoOn)
		if err != nil {
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "reason": err.Error()})
			return
		}
		writePartnerV07JSON(w, 200, map[string]any{
			"ok":          true,
			"install_dir": filepath.Dir(installedExe),
			"target_exe":  installedExe,
			"steps":       []string{"prepare", "files", "shortcuts", "registry"},
		})
	})

	mux.HandleFunc("/api/v07/setup/browse", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Current string `json:"current"`
		}
		if !decodeOptionalJSONObject(w, r, 16*1024, &req) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		initDir := strings.TrimSpace(req.Current)
		if initDir == "" {
			initDir = defaultInstallDir()
		}
		ps := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = '选择 nyairo 桌面程序安装位置'
$dlg.ShowNewFolderButton = $true
$dlg.SelectedPath = '%s'
if ($dlg.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
  [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
  Write-Output $dlg.SelectedPath
}
`, strings.ReplaceAll(initDir, "'", "''"))
		cmd := exec.Command("powershell.exe", "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-Command", ps)
		hideWindow(cmd)
		out, _ := cmd.Output()
		chosen := strings.TrimSpace(string(out))
		if chosen == "" {
			writePartnerV07JSON(w, 200, map[string]any{"ok": false, "cancelled": true})
			return
		}
		if !strings.EqualFold(filepath.Base(chosen), "nyairo") {
			chosen = filepath.Join(chosen, "nyairo")
		}
		writePartnerV07JSON(w, 200, map[string]any{"ok": true, "path": chosen})
	})

	mux.HandleFunc("/api/v07/setup/launch", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			InstallDir string `json:"install_dir"`
		}
		if !decodeStrictJSONObject(w, r, 16*1024, &req) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		dir := strings.TrimSpace(req.InstallDir)
		if dir == "" {
			dir = defaultInstallDir()
		}
		targetExe := filepath.Join(dir, "nyairo.exe")
		if _, err := os.Stat(targetExe); err != nil {
			if selfExe, e2 := os.Executable(); e2 == nil {
				targetExe = selfExe
			}
		}

		// 若当前是独立安装器进程（nyairo-0.7.0-setup.exe），直接拉起已安装的 nyairo.exe 并退出安装器
		if isStandaloneWizard() {
			releaseSingleton()
			cmd := exec.Command(targetExe)
			cmd.Dir = filepath.Dir(targetExe)
			// Start 失败必须如实返回 ok:false，且不安排安装器退出（否则前端误以为已拉起主程序）
			if startErr := cmd.Start(); startErr != nil {
				log.Printf("v07 setup: 启动 %s 失败（%v）", targetExe, startErr)
				writePartnerV07JSON(w, 200, map[string]any{"ok": false, "launched": targetExe, "reason": "启动 nyairo.exe 失败：" + shortErr(startErr)})
				return
			}
			writePartnerV07JSON(w, 200, map[string]any{"ok": true, "launched": targetExe, "closing": true})
			time.AfterFunc(280*time.Millisecond, func() {
				quitOnce.Do(func() { close(quitCh) })
				shutdown()
				os.Exit(0)
			})
			return
		}
		writePartnerV07JSON(w, 200, map[string]any{"ok": true, "launched": targetExe, "closing": false})
	})

	// ── 6. 原生安全卸载与环境重置向导 (/api/v07/uninstall) ──
	mux.HandleFunc("/api/v07/uninstall", func(w http.ResponseWriter, r *http.Request) {
		exePath, _ := os.Executable()
		exeDir := defaultInstallDir()
		if exePath != "" && isSafeToRemoveInstallDir(filepath.Dir(exePath)) {
			exeDir = filepath.Dir(exePath)
		}

		if r.Method == http.MethodGet {
			writePartnerV07JSON(w, 200, map[string]any{
				"ok":           true,
				"exe_dir":      exeDir,
				"app_data_dir": appDataDir(),
				"wsl_distro":   d.cfg.Distro,
				"wsl_root":     d.cfg.Root,
				"wsl_profile":  d.cfg.Profile,
				"wsl_day_root": d.cfg.DayRoot,
				"standalone":   isStandaloneWizard(),
			})
			return
		}
		if r.Method != http.MethodPost {
			writePartnerV07JSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Mode        string `json:"mode"`         // "keep_data" | "clean_cache"
			LaunchUnins bool   `json:"launch_unins"` // 是否彻底移除桌面快捷方式、注册表与程序目录并退出
		}
		if !decodeStrictJSONObject(w, r, 32*1024, &req) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		mode := strings.ToLower(strings.TrimSpace(req.Mode))
		if mode == "" {
			mode = "keep_data"
		}

		// 1. 移除开机自启项
		_ = SetAutostart(false)

		// 2. 停掉主管与 WSL 网关、v05 运行时
		if d.sup != nil {
			d.sup.Stop()
		}
		if d.cfg.isNative() {
			reapNativeGatewayRecord(appDataDir())
		} else {
			hermes := d.cfg.Root + "/vendor/hermes/.venv/bin/hermes gateway run"
			killScript := "pkill -TERM -f " + shellQuote(hermes) + " 2>/dev/null; sleep 0.3; pkill -KILL -f " + shellQuote(hermes) + " 2>/dev/null || true"
			_, _ = runBash(d.cfg.Distro, killScript, 8*time.Second)
		}
		stopV05Runtime(d.cfg, nil)

		// 3. 清理桌面端运行时缓存（绝不删除 WSL 内的 /root/.nyairo-rc1 与 /root/.nyairo-day 个人记忆档案）
		_ = os.Remove(filepath.Join(appDataDir(), "window.json"))
		_ = os.Remove(filepath.Join(appDataDir(), "panic.log"))
		if mode == "clean_cache" {
			_ = os.Remove(filepath.Join(appDataDir(), ".nyairo-v07-proactive.json"))
			_ = os.Remove(filepath.Join(appDataDir(), "proactive.json"))
			_ = os.Remove(filepath.Join(appDataDir(), "config.json"))
		}

		// 4. 若请求完成卸载退出，清理快捷方式与系统应用注册表，并在退出后自动移除安装目录
		launchedUnins := false
		if req.LaunchUnins {
			removeShortcutsAndUninstallRegistry()
			scheduleSelfDeleteProgramDir(exeDir)
			launchedUnins = true
			time.AfterFunc(950*time.Millisecond, func() {
				quitOnce.Do(func() { close(quitCh) })
				shutdown()
				os.Exit(0)
			})
		}

		writePartnerV07JSON(w, 200, map[string]any{
			"ok":             true,
			"mode":           mode,
			"launched_unins": launchedUnins,
			"profile_kept":   d.cfg.Profile,
			"steps":          []string{"autostart", "gateway", "cache"},
		})
	})

	// ── 7. 便携搬家行李箱下载与导入恢复 (/api/v07/suitcase) ──
	mux.HandleFunc("/api/v07/suitcase", d.handleV07Suitcase)

	// ── 8. 原生后台离线迁移（人设/会话/长期记忆/一个世界状态） ──
	mux.HandleFunc("/api/v07/native-migrate", d.serveNativeMigrate)
}

func winPathToWSL(winPath string) string {
	clean := filepath.Clean(winPath)
	if len(clean) >= 3 && clean[1] == ':' && (clean[2] == '\\' || clean[2] == '/') {
		drive := strings.ToLower(string(clean[0]))
		rest := strings.ReplaceAll(clean[2:], "\\", "/")
		return "/mnt/" + drive + rest
	}
	return ""
}

// unsafeTarMemberName 检查 tar 成员名是否不安全（restore 解包前的防御纵深预检）：
// 拒绝绝对路径、Windows 盘符与含 ".." 路径分量的成员；返回原因描述，安全时返回空串。
func unsafeTarMemberName(member string) string {
	norm := strings.ReplaceAll(member, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return "包含绝对路径成员 " + member
	}
	if len(norm) >= 2 && norm[1] == ':' &&
		((norm[0] >= 'A' && norm[0] <= 'Z') || (norm[0] >= 'a' && norm[0] <= 'z')) {
		return "包含 Windows 盘符路径成员 " + member
	}
	for _, part := range strings.Split(norm, "/") {
		if part == ".." {
			return "包含目录穿越成员 " + member
		}
	}
	return ""
}

func v07PickStr(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, okS := v.(string); okS && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func v07JoinReasonCodes(v any) string {
	switch arr := v.(type) {
	case []any:
		parts := make([]string, 0, len(arr))
		for _, it := range arr {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
		return strings.Join(parts, " · ")
	case []string:
		parts := make([]string, 0, len(arr))
		for _, s := range arr {
			if strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
		return strings.Join(parts, " · ")
	case string:
		return strings.TrimSpace(arr)
	default:
		return ""
	}
}

func (d *Desktop) populateRoomDisplayExtras(
	out map[string]any,
	stDoc map[string]any, stCode int, stErr error,
	dDoc map[string]any, dCode int, dErr error,
	wbDoc map[string]any, wbCode int, wbErr error,
	cmDoc map[string]any, cmCode int, cmErr error,
	ksDoc map[string]any, ksCode int, ksErr error,
	footprints []map[string]any,
) {
	seenFP := map[string]bool{}
	addFootprint := func(fp map[string]any) {
		if len(footprints) >= 10 {
			return
		}
		sum := v07PickStr(fp, "summary", "action")
		rat := v07PickStr(fp, "rationale", "reason")
		if sum == "" && rat == "" {
			return
		}
		key := strings.ToLower(sum + "|" + v07PickStr(fp, "at"))
		if key != "|" && seenFP[key] {
			return
		}
		if key != "|" {
			seenFP[key] = true
		}
		footprints = append(footprints, fp)
	}

	// 1) today/story story_items
	if stErr == nil && stCode == http.StatusOK && stDoc != nil {
		stData, _ := stDoc["data"].(map[string]any)
		if stData == nil {
			stData = stDoc
		}
		for _, key := range []string{"story_items", "items", "entries"} {
			if list, ok := stData[key].([]any); ok && len(list) > 0 {
				for _, raw := range list {
					m, okM := raw.(map[string]any)
					if !okM {
						continue
					}
					mc := scrubPartnerMapDeep(m)
					summary := v07PickStr(mc, "summary", "title", "narrative", "text", "label")
					because := v07PickStr(mc, "because", "because_tag", "rationale", "reason")
					if because == "" {
						because = v07JoinReasonCodes(mc["reason_codes"])
					}
					addFootprint(map[string]any{
						"summary":       summary,
						"action":        v07PickStr(mc, "action", "kind", "activity"),
						"rationale":     because,
						"reason":        v07PickStr(mc, "reason", "because", "because_tag"),
						"location_name": v07PickStr(mc, "place_name", "location_name", "place"),
						"at":            v07PickStr(mc, "at", "created_at", "recorded_at"),
						"source":        "today_story",
					})
				}
				break
			}
		}
	}

	// 2) decisions/review (proper decision_review fields + legacy fields)
	if dErr == nil && dDoc != nil {
		dData, _ := dDoc["data"].(map[string]any)
		if dData == nil {
			dData = dDoc
		}
		for _, key := range []string{"decisions", "items", "entries"} {
			if list, ok := dData[key].([]any); ok && len(list) > 0 {
				for _, raw := range list {
					m, okM := raw.(map[string]any)
					if !okM {
						continue
					}
					mc := scrubPartnerMapDeep(m)
					summary := v07PickStr(mc, "chosen_action", "selected_candidate_ref", "decision", "summary", "title")
					action := v07PickStr(mc, "action", "decision", "selected_candidate_ref", "decision_route")
					reasonCodes := v07JoinReasonCodes(mc["reason_codes"])
					rationale := v07PickStr(mc, "rationale", "because", "because_tag")
					if rationale == "" {
						rationale = reasonCodes
					}
					reason := v07PickStr(mc, "reason")
					if reason == "" {
						reason = reasonCodes
					}
					addFootprint(map[string]any{
						"summary":                summary,
						"action":                 action,
						"decision":               mc["decision"],
						"selected_candidate_ref": mc["selected_candidate_ref"],
						"reason_codes":           mc["reason_codes"],
						"rationale":              rationale,
						"reason":                 reason,
						"location_name":          v07PickStr(mc, "location_name", "place_name"),
						"at":                     v07PickStr(mc, "decided_at", "created_at", "at"),
					})
				}
				break
			}
		}
	}

	if len(footprints) == 0 {
		for _, rc := range d.listActionReceipts(0, 8) {
			footprints = append(footprints, map[string]any{
				"summary":   rc.Label,
				"rationale": rc.Detail,
				"at":        rc.RecordedAt,
			})
		}
	}
	out["day_footprints"] = footprints

	// 3) workbench
	if wbErr == nil && wbCode == http.StatusOK && wbDoc != nil {
		wbData, _ := wbDoc["data"].(map[string]any)
		if wbData == nil {
			if _, hasOK := wbDoc["ok"]; !hasOK {
				wbData = wbDoc
			}
		}
		if wbData != nil {
			out["workbench"] = scrubPartnerWorkbench(wbData)
		}
	}

	// 4) shared_palettes (from v02/crossmodal where share_with_room == true)
	sharedPalettes := make([]map[string]any, 0, 4)
	if cmErr == nil && cmCode == http.StatusOK && cmDoc != nil {
		cmData, _ := cmDoc["data"].(map[string]any)
		if cmData == nil {
			cmData = cmDoc
		}
		cmClean := scrubPartnerV02Crossmodal(cmData)
		for _, pk := range []string{"palette_studies", "palettes", "studies"} {
			if arr, ok := cmClean[pk].([]any); ok {
				for _, raw := range arr {
					pm, okM := raw.(map[string]any)
					if !okM {
						continue
					}
					if swr, okB := pm["share_with_room"].(bool); okB && swr {
						sharedPalettes = append(sharedPalettes, pm)
					}
				}
				if len(sharedPalettes) > 0 {
					break
				}
			}
		}
	}
	out["shared_palettes"] = sharedPalettes

	// 5) keepsakes
	keepsakes := make([]map[string]any, 0, 6)
	if ksErr == nil && ksCode == http.StatusOK && ksDoc != nil {
		ksData, _ := ksDoc["data"].(map[string]any)
		if ksData == nil {
			ksData = ksDoc
		}
		ksClean := scrubPartnerKeepsakes(ksData)
		for _, kk := range []string{"keepsakes", "fridge_pins", "items", "entries"} {
			if arr, ok := ksClean[kk].([]any); ok {
				for _, raw := range arr {
					km, okM := raw.(map[string]any)
					if !okM {
						continue
					}
					vis := strings.ToLower(v07PickStr(km, "visibility", "scope"))
					if vis == "private" || vis == "subject_only" || vis == "secret" {
						continue
					}
					if priv, okP := km["private_only"].(bool); okP && priv {
						continue
					}
					if wh, okW := km["text_withheld"].(bool); okW && wh && kk == "fridge_pins" {
						continue
					}
					keepsakes = append(keepsakes, scrubPartnerMapDeep(km))
				}
				if len(keepsakes) > 0 {
					break
				}
			}
		}
	}
	out["keepsakes"] = keepsakes
}

func (d *Desktop) handleV07DayStory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "仅支持 GET 请求"})
		return
	}
	offlineFallback := func() {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"supported":   false,
			"unavailable": true,
			"story_items": []any{},
			"data":        map[string]any{"story_items": []any{}},
		})
	}
	if !portOpen(d.cfg.DayPort) {
		offlineFallback()
		return
	}
	doc, code, err := d.phoneGetJSON("/api/phone/today/story", 2200*time.Millisecond)
	if err != nil || doc == nil || code == http.StatusNotFound || code == 0 {
		offlineFallback()
		return
	}
	rawData, _ := doc["data"].(map[string]any)
	if rawData == nil {
		rawData = doc
	}
	cleanData, _ := scrubPartnerSubjectPrivacyDeep(rawData).(map[string]any)
	if cleanData == nil {
		cleanData = map[string]any{}
	}
	storyItems, okS := cleanData["story_items"].([]any)
	if !okS {
		if alt, okA := cleanData["items"].([]any); okA {
			storyItems = alt
		} else {
			storyItems = []any{}
		}
	}
	cleanData["story_items"] = storyItems
	writePartnerV07JSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"supported":   true,
		"story_items": storyItems,
		"summary":     cleanData["summary"],
		"data":        cleanData,
	})
}

func isUnifiedOutboxDeliverableStatus(st string) bool {
	switch strings.ToUpper(strings.TrimSpace(st)) {
	case "APPROVED_FOR_DELIVERY", "CLAIMED_BY_TRANSPORT", "READY_TO_REPLY", "DELIVERED", "SENT_PENDING_ACK", "UNREAD":
		return true
	default:
		return false
	}
}

func sanitizeUnifiedOutboxIDPart(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == ':' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func buildUnifiedOutboxOpKey(action, itemID string) string {
	cleanAct := sanitizeUnifiedOutboxIDPart(action)
	if cleanAct == "" {
		cleanAct = "ack"
	}
	cleanItem := sanitizeUnifiedOutboxIDPart(itemID)
	key := fmt.Sprintf("desk_%s_%s", cleanAct, cleanItem)
	if len(key) > 128 {
		key = key[:128]
	}
	return key
}

func unifiedOutboxTitle(nm, pron, itemKind, reasonKind, channel string) string {
	if itemKind == "deferred_reply_ready" {
		return nm + "忙完手头的事了，准备回你刚才留下的话"
	}
	rk := strings.ToLower(strings.TrimSpace(reasonKind))
	ch := strings.ToLower(strings.TrimSpace(channel))
	switch {
	case strings.Contains(rk, "weather") || strings.Contains(rk, "rain") || strings.Contains(rk, "environment"):
		return nm + "看窗外天气变了，顺手提醒你"
	case strings.Contains(ch, "letter"):
		return pron + "留了一封已寄达的慢信在桌角"
	case strings.Contains(rk, "share") || strings.Contains(rk, "life"):
		return nm + "刚想把眼下的小事告诉你"
	case strings.Contains(rk, "care") || strings.Contains(rk, "check"):
		return nm + "轻轻敲了敲门，想问问你近况"
	default:
		return nm + "轻轻敲了敲门，给你留了句话"
	}
}

func (d *Desktop) evaluateProactiveStatus() map[string]any {
	return d.evaluateProactiveStatusWithTimeout(1150 * time.Millisecond)
}

func (d *Desktop) evaluateProactiveStatusWithTimeout(perReqTimeout time.Duration) map[string]any {
	if perReqTimeout <= 0 {
		perReqTimeout = 1150 * time.Millisecond
	}
	cfg := loadProactiveConfig()
	now := time.Now()
	nowMin := now.Hour()*60 + now.Minute()
	inQuiet := isTimeInQuietWindow(nowMin, cfg.QuietStart, cfg.QuietEnd)
	out := map[string]any{
		"ok":                true,
		"config":            cfg,
		"in_quiet_hours":    inQuiet,
		"pending_ping":      nil,
		"pending_items":     []map[string]any{},
		"ready_reply_count": 0,
		"unread_count":      0,
	}
	if !cfg.Enabled || inQuiet {
		return out
	}

	dismissed := make(map[string]bool, len(cfg.DismissedIDs))
	for _, id := range cfg.DismissedIDs {
		if strings.TrimSpace(id) != "" {
			dismissed[strings.TrimSpace(id)] = true
		}
	}

	nm := d.subjectDisplayName()
	pron := d.subjectPronoun()
	candidates := make([]map[string]any, 0, 8)
	seenSource := map[string]bool{}
	seenReadyReply := map[string]bool{}
	readyReplyCount := 0

	isItemRead := func(m map[string]any) bool {
		for _, bk := range []string{"read", "ack_read", "is_read", "partner_read", "consumed", "replied"} {
			if b, ok := m[bk].(bool); ok && b {
				return true
			}
		}
		if v07PickStr(m, "read_at", "acked_at", "consumed_at", "replied_at") != "" {
			return true
		}
		st := strings.ToUpper(v07PickStr(m, "status", "state", "delivery_status"))
		switch st {
		case "READ", "ACKED", "DRAFT", "UNSENT", "CANCELLED", "EXPIRED", "CONSUMED", "REPLIED", "WITHDRAWN", "SUPPRESSED":
			return true
		}
		return false
	}

	if portOpen(d.cfg.DayPort) {
		var (
			mu sync.Mutex

			obDoc  map[string]any
			obCode int
			obErr  error

			etDoc  map[string]any
			etCode int
			etErr  error

			ecDoc  map[string]any
			ecCode int
			ecErr  error

			arDoc  map[string]any
			arCode int
			arErr  error

			shDoc  map[string]any
			shCode int
			shErr  error

			dnDoc  map[string]any
			dnCode int
			dnErr  error

			hlDoc  map[string]any
			hlCode int
			hlErr  error

			cgDoc  map[string]any
			cgCode int
			cgErr  error
		)

		var wg sync.WaitGroup
		wg.Add(8)
		// 优先零写轮询 Stage 3 统一可轮询发件箱 (GET /api/phone/outbound/pending)
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/outbound/pending", perReqTimeout)
			mu.Lock()
			obDoc, obCode, obErr = doc, code, err
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/emotion/tension", perReqTimeout)
			mu.Lock()
			etDoc, etCode, etErr = doc, code, err
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/v03/ecology", perReqTimeout)
			mu.Lock()
			ecDoc, ecCode, ecErr = doc, code, err
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/autonomy/rhythm", perReqTimeout)
			mu.Lock()
			arDoc, arCode, arErr = doc, code, err
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/shares", perReqTimeout)
			mu.Lock()
			shDoc, shCode, shErr = doc, code, err
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/desk/notes", perReqTimeout)
			mu.Lock()
			dnDoc, dnCode, dnErr = doc, code, err
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/home/letters", perReqTimeout)
			mu.Lock()
			hlDoc, hlCode, hlErr = doc, code, err
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			doc, code, err := d.phoneGetJSON("/api/phone/v02/common-ground", perReqTimeout)
			mu.Lock()
			cgDoc, cgCode, cgErr = doc, code, err
			mu.Unlock()
		}()

		doneCh := make(chan struct{})
		go func() {
			wg.Wait()
			close(doneCh)
		}()
		select {
		case <-doneCh:
		case <-time.After(perReqTimeout + 180*time.Millisecond):
		}

		mu.Lock()
		localOB, localOBCode, localOBErr := obDoc, obCode, obErr
		localET, localETCode, localETErr := etDoc, etCode, etErr
		localEC, localECCode, localECErr := ecDoc, ecCode, ecErr
		localAR, localARCode, localARErr := arDoc, arCode, arErr
		localSH, localSHCode, localSHErr := shDoc, shCode, shErr
		localDN, localDNCode, localDNErr := dnDoc, dnCode, dnErr
		localHL, localHLCode, localHLErr := hlDoc, hlCode, hlErr
		localCG, localCGCode, localCGErr := cgDoc, cgCode, cgErr
		mu.Unlock()

		// 0) 情绪压制检查：in_space / severe_low_mood
		if localETErr == nil && localETCode == http.StatusOK && localET != nil {
			if etData, ok := localET["data"].(map[string]any); ok {
				inSpace := false
				if b, okB := etData["in_space"].(bool); okB && b {
					inSpace = true
				}
				if qMap, okQ := etData["quarrel"].(map[string]any); okQ {
					if b, okB := qMap["in_space"].(bool); okB && b {
						inSpace = true
					}
				}
				if nsMap, okN := etData["need_space"].(map[string]any); okN {
					if b, okB := nsMap["active"].(bool); okB && b {
						inSpace = true
					}
					if b, okB := nsMap["in_space"].(bool); okB && b {
						inSpace = true
					}
				}
				if inSpace {
					out["suppressed"] = true
					out["suppressed_reason"] = "IN_SPACE"
					return out
				}

				severeLowMood := false
				if b, okB := etData["severe_low_mood"].(bool); okB && b {
					severeLowMood = true
				}
				if lm, okLM := etData["low_mood"].(map[string]any); okLM {
					if b, okB := lm["severe"].(bool); okB && b {
						severeLowMood = true
					}
					if b, okB := lm["suppress_proactive"].(bool); okB && b {
						severeLowMood = true
					}
					for _, sk := range []string{"severity", "level", "band", "intensity"} {
						if sv, okS := lm[sk].(string); okS {
							ls := strings.ToLower(strings.TrimSpace(sv))
							if ls == "severe" || ls == "heavy" || ls == "deep" || ls == "high" {
								severeLowMood = true
							}
						}
					}
				}
				if severeLowMood {
					out["suppressed"] = true
					out["suppressed_reason"] = "SEVERE_LOW_MOOD"
					return out
				}
			}
		}

		// 0.5) Stage 3 统一可轮询发件箱 (/api/phone/outbound/pending) — 最高优先级，严格白名单清洗
		if localOBErr == nil && localOBCode == http.StatusOK && localOB != nil {
			obData, _ := localOB["data"].(map[string]any)
			if obData == nil {
				obData = localOB
			}
			if qh, okQ := obData["quiet_hours_active"].(bool); okQ && qh {
				inQuiet = true
				out["in_quiet_hours"] = true
			}
			if rawItems, okI := obData["items"].([]any); okI {
				for _, rawIt := range rawItems {
					m, okM := rawIt.(map[string]any)
					if !okM {
						continue
					}
					itemID := strings.TrimSpace(v07PickStr(m, "item_id", "outbound_id", "msg_id", "id"))
					if itemID == "" {
						continue
					}
					if isItemRead(m) {
						seenSource[itemID] = true
						continue
					}
					if wh, okW := m["text_withheld"].(bool); okW && wh {
						seenSource[itemID] = true
						continue
					}
					vis := strings.ToLower(v07PickStr(m, "visibility", "scope"))
					if vis == "private" || vis == "subject_only" || vis == "secret" {
						seenSource[itemID] = true
						continue
					}
					quietHeld, _ := m["quiet_hours_held"].(bool)
					deliverableNow := !quietHeld && !inQuiet
					if rawDN, hasDN := m["deliverable_now"]; hasDN {
						dnBool, okB := rawDN.(bool)
						deliverableNow = okB && dnBool && !quietHeld
					}
					if !deliverableNow {
						seenSource[itemID] = true
						continue
					}
					status := strings.ToUpper(strings.TrimSpace(v07PickStr(m, "status", "state", "delivery_status")))
					if !isUnifiedOutboxDeliverableStatus(status) {
						continue
					}
					itemKind := strings.ToLower(strings.TrimSpace(v07PickStr(m, "item_kind", "kind")))
					if itemKind == "" {
						if status == "READY_TO_REPLY" {
							itemKind = "deferred_reply_ready"
						} else {
							itemKind = "proactive_outreach"
						}
					}
					if itemKind == "deferred_reply_ready" {
						if !seenReadyReply[itemID] {
							seenReadyReply[itemID] = true
							readyReplyCount++
						}
					}
					if seenSource[itemID] {
						continue
					}
					seenSource[itemID] = true

					pingID := "outbox:" + itemID
					uiKind := "proactive_outreach"
					isDismissed := dismissed[pingID] || dismissed[itemID] || dismissed["eco:"+itemID]
					if itemKind == "deferred_reply_ready" {
						pingID = "outbox-deferred:" + itemID
						uiKind = "deferred_ready"
						isDismissed = dismissed[pingID] || dismissed[itemID] || dismissed["ready-reply-"+itemID]
					}
					if isDismissed {
						continue
					}

					var text string
					if itemKind == "deferred_reply_ready" {
						text = v07PickStr(m, "text", "user_full_text", "partner_text_preview", "preview", "summary", "body")
					} else {
						text = v07PickStr(m, "text", "body", "content", "summary", "preview")
					}
					reasonKind := v07PickStr(m, "reason_kind", "reason_code")
					channel := v07PickStr(m, "channel")
					createdAt := v07PickStr(m, "created_at", "ready_at", "delivered_at", "queued_at", "at")
					title := unifiedOutboxTitle(nm, pron, itemKind, reasonKind, channel)
					bodyTxt := text
					if bodyTxt == "" {
						if itemKind == "deferred_reply_ready" {
							bodyTxt = "刚才留下的那句话，现在可以接着聊了。"
						} else {
							bodyTxt = title
						}
					}
					replyPrompt := "我看到你发来的「" + bodyTxt + "」啦。"
					if itemKind == "deferred_reply_ready" {
						replyPrompt = bodyTxt
					}
					cand := map[string]any{
						"id":           pingID,
						"kind":         uiKind,
						"source":       "unified_outbox",
						"source_id":    itemID,
						"item_id":      itemID,
						"item_kind":    itemKind,
						"status":       status,
						"text":         text,
						"reason_kind":  reasonKind,
						"channel":      channel,
						"created_at":   createdAt,
						"title":        title,
						"body":         bodyTxt,
						"at":           createdAt,
						"reply_prompt": replyPrompt,
					}
					if itemKind == "deferred_reply_ready" {
						cand["urgent_message_id"] = itemID
					}
					candidates = append(candidates, cand)
				}
			}
		}

		// 1) v03/ecology outbound_gate / slow_letters / desk_notes
		if !inQuiet && localECErr == nil && localECCode == http.StatusOK && localEC != nil {
			if ecRaw, ok := localEC["data"].(map[string]any); ok {
				ecClean := scrubPartnerV03Ecology(ecRaw)
				type ecoBucket struct {
					kind string
					list []any
				}
				var buckets []ecoBucket
				addSlice := func(kind string, v any) {
					if arr, okA := v.([]any); okA && len(arr) > 0 {
						buckets = append(buckets, ecoBucket{kind: kind, list: arr})
					}
				}
				addSlice("slow_letter", ecClean["slow_letters"])
				addSlice("desk_note", ecClean["desk_notes"])
				if rb, okRB := ecClean["reality_bridge"].(map[string]any); okRB {
					addSlice("slow_letter", rb["slow_letters"])
					addSlice("desk_note", rb["desk_notes"])
					addSlice("outbound", rb["recent_deliveries"])
					addSlice("outbound", rb["unread_deliveries"])
					if og, okOG := rb["outbound_gate"].(map[string]any); okOG {
						addSlice("slow_letter", og["slow_letters"])
						addSlice("desk_note", og["desk_notes"])
						addSlice("outbound", og["recent_deliveries"])
						addSlice("outbound", og["unread_deliveries"])
						addSlice("outbound", og["deliveries"])
						addSlice("outbound", og["records"])
						addSlice("outbound", og["items"])
					}
				}
				if ogTop, okOG := ecClean["outbound_gate"].(map[string]any); okOG {
					addSlice("slow_letter", ogTop["slow_letters"])
					addSlice("desk_note", ogTop["desk_notes"])
					addSlice("outbound", ogTop["recent_deliveries"])
					addSlice("outbound", ogTop["unread_deliveries"])
					addSlice("outbound", ogTop["deliveries"])
					addSlice("outbound", ogTop["records"])
					addSlice("outbound", ogTop["items"])
				}
				for _, bk := range buckets {
					for _, rawIt := range bk.list {
						m, okM := rawIt.(map[string]any)
						if !okM || isItemRead(m) {
							continue
						}
						stUpper := strings.ToUpper(v07PickStr(m, "status", "state", "delivery_status"))
						if stUpper != "" && stUpper != "SENT_PENDING_ACK" && stUpper != "DELIVERED" && stUpper != "LOCAL_DELIVERED" && stUpper != "UNREAD" {
							continue
						}
						itemID := v07PickStr(m, "record_id", "outbound_id", "delivery_id", "letter_id", "note_id", "id")
						bodyTxt := v07PickStr(m, "summary", "body", "content", "text", "preview")
						if itemID == "" && bodyTxt == "" {
							continue
						}
						if itemID == "" {
							itemID = bodyTxt
						}
						if seenSource[itemID] {
							continue
						}
						seenSource[itemID] = true
						pingID := "eco:" + itemID
						if dismissed[pingID] {
							continue
						}
						kind := bk.kind
						if ch := strings.ToLower(v07PickStr(m, "channel", "kind", "delivery_kind")); strings.Contains(ch, "letter") {
							kind = "slow_letter"
						} else if strings.Contains(ch, "note") {
							kind = "desk_note"
						}
						title := v07PickStr(m, "title", "subject")
						if title == "" {
							if kind == "slow_letter" {
								title = pron + "留了一封已寄达的慢信在桌角"
							} else {
								title = pron + "在书桌上留了一张未读便签"
							}
						}
						if bodyTxt == "" {
							bodyTxt = title
						}
						candidates = append(candidates, map[string]any{
							"id":           pingID,
							"kind":         kind,
							"source_id":    itemID,
							"title":        title,
							"body":         bodyTxt,
							"at":           v07PickStr(m, "delivered_at", "sent_at", "created_at", "at"),
							"reply_prompt": "我看到你留下的「" + bodyTxt + "」啦。",
						})
					}
				}
			}
		}

		// 2) autonomy/rhythm reply_rhythm.pending_messages (READY_TO_REPLY or QUEUED_ON_PHONE with deliver_after <= now)
		if !inQuiet && localARErr == nil && localARCode == http.StatusOK && localAR != nil {
			arData, _ := localAR["data"].(map[string]any)
			if arData == nil {
				arData = localAR
			}
			var pendingList []any
			if rr, okRR := arData["reply_rhythm"].(map[string]any); okRR {
				pendingList, _ = rr["pending_messages"].([]any)
			}
			if len(pendingList) == 0 {
				pendingList, _ = arData["pending_messages"].([]any)
			}
			claimedDue := false
			for _, rawMsg := range pendingList {
				m, okM := rawMsg.(map[string]any)
				if !okM || isItemRead(m) {
					continue
				}
				msgID := v07PickStr(m, "msg_id", "message_id", "id")
				if msgID == "" {
					continue
				}
				st := strings.ToUpper(v07PickStr(m, "status", "state"))
				isReady := (st == "READY_TO_REPLY")
				if !isReady && st == "QUEUED_ON_PHONE" {
					if daStr := v07PickStr(m, "deliver_after", "ready_at"); daStr != "" {
						if daTime, pErr := time.Parse(time.RFC3339, daStr); pErr == nil && !daTime.After(now) {
							isReady = true
							if !claimedDue {
								claimedDue = true
								go func() {
									_, _, _ = d.phonePostJSON("/api/phone/autonomy/rhythm", map[string]any{"action": "claim_ready_messages"}, 900*time.Millisecond)
								}()
							}
						}
					}
				}
				if !isReady {
					continue
				}
				if !seenReadyReply[msgID] {
					seenReadyReply[msgID] = true
					readyReplyCount++
				}
				pingID := "ready-reply-" + msgID
				if dismissed[pingID] || dismissed[msgID] || dismissed["outbox-deferred:"+msgID] || seenSource[msgID] {
					continue
				}
				seenSource[msgID] = true
				preview := v07PickStr(m, "partner_text_preview", "preview", "summary", "text", "partner_text")
				if preview == "" {
					preview = "刚才留下的那句话，现在可以接着聊了。"
				}
				candidates = append(candidates, map[string]any{
					"id":                pingID,
					"kind":              "deferred_ready",
					"source_id":         msgID,
					"urgent_message_id": msgID,
					"title":             nm + "忙完手头的事了，准备回你刚才留下的话",
					"body":              preview,
					"at":                v07PickStr(m, "ready_at", "deliver_after", "queued_at", "created_at"),
					"reply_prompt":      preview,
				})
			}
		}

		// 3) /api/phone/shares (LOCAL_DELIVERED)
		if !inQuiet && localSHErr == nil && localSHCode == http.StatusOK && localSH != nil {
			shData, _ := localSH["data"].(map[string]any)
			if shData == nil {
				shData = localSH
			}
			for _, sk := range []string{"items", "shares", "entries"} {
				if arr, okA := shData[sk].([]any); okA {
					for _, rawIt := range arr {
						m, okM := rawIt.(map[string]any)
						if !okM || isItemRead(m) {
							continue
						}
						st := strings.ToUpper(v07PickStr(m, "status", "delivery_status", "state"))
						if st != "LOCAL_DELIVERED" && st != "DELIVERED" {
							continue
						}
						sid := v07PickStr(m, "share_id", "artifact_id", "id")
						bodyTxt := v07PickStr(m, "caption", "summary", "title", "note", "text")
						if sid == "" || seenSource[sid] {
							continue
						}
						seenSource[sid] = true
						pingID := "share:" + sid
						if dismissed[pingID] {
							continue
						}
						if bodyTxt == "" {
							bodyTxt = nm + "刚留了一份想给你看的日常分享"
						}
						candidates = append(candidates, map[string]any{
							"id":           pingID,
							"kind":         "share",
							"source_id":    sid,
							"title":        nm + "给你留了一份新分享",
							"body":         bodyTxt,
							"at":           v07PickStr(m, "delivered_at", "created_at", "at"),
							"reply_prompt": "我看到你分享的「" + bodyTxt + "」啦。",
						})
					}
					break
				}
			}
		}

		// 4) /api/phone/desk/notes & /api/phone/home/letters
		collectNotesOrLetters := func(doc map[string]any, code int, err error, prefix, kind, defTitle string) {
			if err != nil || code != http.StatusOK || doc == nil {
				return
			}
			dMap, _ := doc["data"].(map[string]any)
			if dMap == nil {
				dMap = doc
			}
			if kind == "desk_note" {
				dMap = scrubPartnerDeskNotes(dMap)
			} else if kind == "slow_letter" {
				dMap = scrubPartnerLetters(dMap)
			}
			if dMap == nil {
				return
			}
			for _, lk := range []string{"notes", "letters", "items", "entries"} {
				if arr, okA := dMap[lk].([]any); okA {
					for _, rawIt := range arr {
						m, okM := rawIt.(map[string]any)
						if !okM || isItemRead(m) {
							continue
						}
						if wh, okW := m["text_withheld"].(bool); okW && wh {
							continue
						}
						author := strings.ToLower(v07PickStr(m, "author", "from", "sender", "role"))
						if author == "partner" || author == "user" {
							continue
						}
						vis := strings.ToLower(v07PickStr(m, "visibility", "scope"))
						if vis == "private" || vis == "subject_only" {
							continue
						}
						st := strings.ToUpper(v07PickStr(m, "status", "delivery_status", "state"))
						if st != "" && st != "DELIVERED" && st != "LOCAL_DELIVERED" && st != "SENT_PENDING_ACK" && st != "UNREAD" && st != "OPEN" {
							continue
						}
						iid := v07PickStr(m, "note_id", "letter_id", "artifact_id", "id")
						bodyTxt := v07PickStr(m, "summary", "body", "content", "text", "title")
						if iid == "" || seenSource[iid] {
							continue
						}
						seenSource[iid] = true
						pingID := prefix + iid
						if dismissed[pingID] {
							continue
						}
						title := v07PickStr(m, "title", "subject")
						if title == "" {
							title = defTitle
						}
						if bodyTxt == "" {
							bodyTxt = title
						}
						candidates = append(candidates, map[string]any{
							"id":           pingID,
							"kind":         kind,
							"source_id":    iid,
							"title":        title,
							"body":         bodyTxt,
							"at":           v07PickStr(m, "delivered_at", "created_at", "at"),
							"reply_prompt": "我看到你留下的「" + bodyTxt + "」啦。",
						})
					}
					break
				}
			}
		}
		if !inQuiet {
			collectNotesOrLetters(localDN, localDNCode, localDNErr, "note:", "desk_note", nm+"在书桌上留了一张便签")
			collectNotesOrLetters(localHL, localHLCode, localHLErr, "letter:", "slow_letter", nm+"留了一封慢信在信匣里")
		}

		// 5) /api/phone/v02/common-ground (PENDING_CLARIFICATION items)
		if !inQuiet && localCGErr == nil && localCGCode == http.StatusOK && localCG != nil {
			cgRaw, _ := localCG["data"].(map[string]any)
			if cgRaw == nil {
				cgRaw = localCG
			}
			cgClean := scrubPartnerV02CommonGround(cgRaw)
			for _, ck := range []string{"pending_clarifications", "items", "entries", "unseen_moves", "misread_repairs", "shared_plans"} {
				if arr, okA := cgClean[ck].([]any); okA {
					for _, rawIt := range arr {
						m, okM := rawIt.(map[string]any)
						if !okM || isItemRead(m) {
							continue
						}
						st := strings.ToUpper(v07PickStr(m, "status", "state", "clarification_status"))
						if ck != "pending_clarifications" && st != "PENDING_CLARIFICATION" && st != "NEEDS_CLARIFICATION" && st != "AWAITING_PARTNER" {
							continue
						}
						cid := v07PickStr(m, "item_id", "move_id", "plan_id", "repair_id", "id")
						bodyTxt := v07PickStr(m, "question_cn", "summary_cn", "summary", "prompt", "title", "topic")
						if cid == "" || seenSource[cid] {
							continue
						}
						seenSource[cid] = true
						pingID := "cg:" + cid
						if dismissed[pingID] {
							continue
						}
						if bodyTxt == "" {
							bodyTxt = nm + "有件日常小事想和你确认一下"
						}
						candidates = append(candidates, map[string]any{
							"id":           pingID,
							"kind":         "common_ground",
							"source_id":    cid,
							"title":        nm + "有件事想和你确认一下",
							"body":         bodyTxt,
							"at":           v07PickStr(m, "updated_at", "created_at", "at"),
							"reply_prompt": "关于「" + bodyTxt + "」，我们对齐一下吧。",
						})
					}
				}
			}
		}
	}

	// 6) 本地记挂着想问你的问题 (future_questions — 绝不回退读取 listActionReceipts!)
	if !inQuiet {
		for _, fq := range d.listFutureQuestions("") {
			if fq.ID == "" || fq.Question == "" || strings.TrimSpace(fq.Reflection) != "" {
				continue
			}
			pingID := "fq:" + fq.ID
			if dismissed[pingID] || seenSource[fq.ID] {
				continue
			}
			seenSource[fq.ID] = true
			title := pron + "记挂着一个问题想和你聊聊"
			if fq.ArtifactTitle != "" {
				title = "写《" + fq.ArtifactTitle + "》时留下的问题"
			}
			candidates = append(candidates, map[string]any{
				"id":           pingID,
				"kind":         "question",
				"source_id":    fq.ID,
				"title":        title,
				"body":         fq.Question,
				"at":           fq.CreatedAt,
				"reply_prompt": "你之前记挂着的问题「" + fq.Question + "」，我们现在聊聊吧。",
			})
		}
	}

	out["pending_items"] = candidates
	out["ready_reply_count"] = readyReplyCount
	out["unread_count"] = len(candidates)
	if len(candidates) > 0 {
		out["pending_ping"] = candidates[0]
	}
	return out
}

func (d *Desktop) handleV07Proactive(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Action             string `json:"action"` // "config" | "dismiss" | "ack" | "ack_read" | "ack_delivered" | "claim" | "test_ping"
			Enabled            *bool  `json:"enabled"`
			QuietStart         string `json:"quiet_start"`
			QuietEnd           string `json:"quiet_end"`
			PingID             string `json:"ping_id"`
			ID                 string `json:"id"`
			ItemID             string `json:"item_id"`
			ItemKind           string `json:"item_kind"`
			Status             string `json:"status"`
			TransportReceiptID string `json:"transport_receipt_id"`
		}
		if !decodeStrictJSONObject(w, r, 16*1024, &req) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		cfg := loadProactiveConfig()
		act := strings.ToLower(strings.TrimSpace(req.Action))
		switch act {
		case "dismiss", "ack", "ack_read", "ack_delivered", "claim":
			pid := strings.TrimSpace(req.PingID)
			if pid == "" {
				pid = strings.TrimSpace(req.ID)
			}
			itemID := strings.TrimSpace(req.ItemID)
			itemKind := strings.ToLower(strings.TrimSpace(req.ItemKind))
			if pid == "" && itemID != "" {
				pid = itemID
			}

			isUnifiedOutbox := false
			if itemID != "" {
				isUnifiedOutbox = true
				if strings.HasPrefix(itemID, "outbox-deferred:") {
					itemID = strings.TrimSpace(strings.TrimPrefix(itemID, "outbox-deferred:"))
					if itemKind == "" {
						itemKind = "deferred_reply_ready"
					}
				} else if strings.HasPrefix(itemID, "outbox:") {
					itemID = strings.TrimSpace(strings.TrimPrefix(itemID, "outbox:"))
					if itemKind == "" {
						itemKind = "proactive_outreach"
					}
				}
			} else if pid != "" {
				switch {
				case strings.HasPrefix(pid, "outbox-deferred:"):
					itemID = strings.TrimSpace(strings.TrimPrefix(pid, "outbox-deferred:"))
					isUnifiedOutbox = true
					if itemKind == "" {
						itemKind = "deferred_reply_ready"
					}
				case strings.HasPrefix(pid, "outbox:"):
					itemID = strings.TrimSpace(strings.TrimPrefix(pid, "outbox:"))
					isUnifiedOutbox = true
					if itemKind == "" {
						itemKind = "proactive_outreach"
					}
				case strings.HasPrefix(pid, "out_"):
					itemID = pid
					isUnifiedOutbox = true
					if itemKind == "" {
						itemKind = "proactive_outreach"
					}
				case itemKind == "proactive_outreach" || itemKind == "deferred_reply_ready" || itemKind == "deferred_ready":
					itemID = pid
					isUnifiedOutbox = true
				}
			}
			if isUnifiedOutbox {
				if itemKind == "deferred_ready" {
					itemKind = "deferred_reply_ready"
				}
				if itemKind == "" {
					if strings.HasPrefix(pid, "ready-reply-") || strings.HasPrefix(pid, "outbox-deferred:") {
						itemKind = "deferred_reply_ready"
					} else {
						itemKind = "proactive_outreach"
					}
				}
			}

			// 仅在 dismiss / ack / ack_read 时记录本地已读/忽略列表；claim / ack_delivered 仅回执投递态，不提前隐藏卡片。
			if act == "dismiss" || act == "ack" || act == "ack_read" {
				toDismiss := make([]string, 0, 2)
				if pid != "" {
					toDismiss = append(toDismiss, pid)
				}
				if isUnifiedOutbox && itemID != "" {
					canonID := "outbox:" + itemID
					if itemKind == "deferred_reply_ready" {
						canonID = "outbox-deferred:" + itemID
					}
					if canonID != pid {
						toDismiss = append(toDismiss, canonID)
					}
				}
				changed := false
				for _, did := range toDismiss {
					already := false
					for _, existing := range cfg.DismissedIDs {
						if existing == did {
							already = true
							break
						}
					}
					if !already {
						cfg.DismissedIDs = append(cfg.DismissedIDs, did)
						changed = true
					}
				}
				if changed {
					saveProactiveConfig(cfg)
				}
			}

			var outboxAckSummary map[string]any
			if isUnifiedOutbox && itemID != "" && portOpen(d.cfg.DayPort) {
				callOutboxAck := func(stepAction string) (map[string]any, int, error) {
					payload := map[string]any{
						"action":        stepAction,
						"item_id":       itemID,
						"item_kind":     itemKind,
						"operation_key": buildUnifiedOutboxOpKey(stepAction, itemID),
					}
					if trID := strings.TrimSpace(req.TransportReceiptID); trID != "" {
						payload["transport_receipt_id"] = trID
					}
					return d.phonePostPartnerCSRFJSON("/api/phone/outbound/ack", payload, 1500*time.Millisecond)
				}

				steps := make([]string, 0, 2)
				var lastDoc map[string]any
				var lastCode int
				var lastErr error
				fellBackLegacy := false

				if act == "claim" || act == "ack_delivered" {
					steps = append(steps, act)
					lastDoc, lastCode, lastErr = callOutboxAck(act)
				} else {
					curStatus := strings.ToUpper(strings.TrimSpace(req.Status))
					needDeliveredStep := curStatus != "DELIVERED" && curStatus != "SENT_PENDING_ACK" && curStatus != "READ"
					if needDeliveredStep {
						steps = append(steps, "ack_delivered")
						delDoc, delCode, delErr := callOutboxAck("ack_delivered")
						lastDoc, lastCode, lastErr = delDoc, delCode, delErr
						if delErr == nil && delCode == http.StatusNotFound && v07PickStr(delDoc, "reason_code", "error_code") == "" && itemKind == "proactive_outreach" {
							// 旧版后端或测试 mock 未实现 /api/phone/outbound/ack，安全回退至 /api/phone/v03/ecology
							fellBackLegacy = true
							upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v03/ecology", map[string]any{
								"action":    "ack_outbound_read",
								"record_id": itemID,
							}, 1500*time.Millisecond)
							if upErr != nil || upCode >= 400 || (upDoc != nil && upDoc["ok"] == false) {
								upDoc, upCode, upErr = d.phonePostPartnerCSRFJSON("/api/phone/v03/ecology", map[string]any{
									"action":      "ack_outbound_read",
									"outbound_id": itemID,
								}, 1500*time.Millisecond)
							}
							lastDoc, lastCode, lastErr = upDoc, upCode, upErr
						}
					}
					if !fellBackLegacy {
						steps = append(steps, "ack_read")
						readDoc, readCode, readErr := callOutboxAck("ack_read")
						if readErr == nil && readCode == http.StatusOK {
							lastDoc, lastCode, lastErr = readDoc, readCode, readErr
						} else if !needDeliveredStep || lastCode != http.StatusOK {
							lastDoc, lastCode, lastErr = readDoc, readCode, readErr
						}
					}
				}

				itemStatus := ""
				if lastDoc != nil {
					if dm, okD := lastDoc["data"].(map[string]any); okD {
						itemStatus = v07PickStr(dm, "item_status", "current_status", "outbound_status", "status")
					}
					if itemStatus == "" {
						itemStatus = v07PickStr(lastDoc, "item_status", "current_status", "outbound_status")
					}
				}
				outboxAckSummary = map[string]any{
					"ok":          lastErr == nil && lastCode >= 200 && lastCode < 300 && (lastDoc == nil || lastDoc["ok"] != false),
					"item_id":     itemID,
					"item_kind":   itemKind,
					"action":      act,
					"item_status": itemStatus,
					"http_status": lastCode,
					"steps":       steps,
				}
			} else if strings.HasPrefix(pid, "eco:") && portOpen(d.cfg.DayPort) {
				recID := strings.TrimSpace(strings.TrimPrefix(pid, "eco:"))
				if recID != "" {
					upDoc, upCode, upErr := d.phonePostJSON("/api/phone/v03/ecology", map[string]any{
						"action":    "ack_outbound_read",
						"record_id": recID,
					}, 1500*time.Millisecond)
					if upErr != nil || upCode >= 400 || (upDoc != nil && upDoc["ok"] == false) {
						_, _, _ = d.phonePostJSON("/api/phone/v03/ecology", map[string]any{
							"action":      "ack_outbound_read",
							"outbound_id": recID,
						}, 1500*time.Millisecond)
					}
				}
			}

			resp := map[string]any{"ok": true, "config": cfg}
			if outboxAckSummary != nil {
				resp["outbound_ack"] = outboxAckSummary
			}
			writePartnerV07JSON(w, http.StatusOK, scrubPartnerSubjectPrivacyDeep(resp))
			return

		case "test_ping":
			nm := d.subjectDisplayName()
			placeName := "屋里窗边"
			if portOpen(d.cfg.DayPort) {
				if wDoc, wCode, wErr := d.phoneGetJSON("/api/phone/world", 900*time.Millisecond); wErr == nil && wCode == http.StatusOK && wDoc != nil {
					wData, _ := wDoc["data"].(map[string]any)
					if wData == nil {
						wData = wDoc
					}
					if loc, okL := wData["location"].(map[string]any); okL {
						if p := v07PickStr(loc, "name", "label", "place_name", "title"); p != "" {
							placeName = p
						}
					} else if p := v07PickStr(wData, "place_name", "location_name", "current_place_name"); p != "" {
						placeName = p
					}
				}
			}
			ping := map[string]any{
				"id":           fmt.Sprintf("test-%d", time.Now().Unix()),
				"kind":         "test_ping",
				"title":        nm + "刚在" + placeName + "停下手头的事",
				"body":         "刚在" + placeName + "歇了一会儿，泡了杯热茶放在桌上。你手头忙完的话，来陪" + d.subjectPronoun() + "聊两句？",
				"at":           time.Now().UTC().Format(time.RFC3339),
				"reply_prompt": "我刚忙完，今天在" + placeName + "过得怎么样？",
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"config":       cfg,
				"pending_ping": ping,
			})
			return

		default:
			quietChanged := false
			if req.Enabled != nil {
				cfg.Enabled = *req.Enabled
			}
			if strings.TrimSpace(req.QuietStart) != "" {
				cfg.QuietStart = normalizeHHMM(req.QuietStart, cfg.QuietStart)
				quietChanged = true
			}
			if strings.TrimSpace(req.QuietEnd) != "" {
				cfg.QuietEnd = normalizeHHMM(req.QuietEnd, cfg.QuietEnd)
				quietChanged = true
			}
			saveProactiveConfig(cfg)
			if quietChanged && portOpen(d.cfg.DayPort) {
				_, _, _ = d.phonePostJSON("/api/phone/v03/ecology", map[string]any{
					"action":           "configure_outbound_quota",
					"quiet_start_hhmm": cfg.QuietStart,
					"quiet_end_hhmm":   cfg.QuietEnd,
				}, 1500*time.Millisecond)
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": true, "config": cfg})
			return
		}
	}
	if r.Method != http.MethodGet {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "仅支持 GET 或 POST 请求"})
		return
	}
	writePartnerV07JSON(w, http.StatusOK, scrubPartnerSubjectPrivacyDeep(d.evaluateProactiveStatus()))
}

func (d *Desktop) handleV07TalkPresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "仅支持 GET 请求"})
		return
	}

	out := map[string]any{
		"ok":                 true,
		"place_name":         "",
		"posture":            "",
		"availability":       "OFFLINE",
		"availability_label": "日常服务未连接",
		"hand_summary":       "",
		"wearing_summary":    "",
		"feeling_summary":    "",
		"latest_because_tag": "",
		"held_threads":       []any{},
		"active_refusals":    []any{},
		"pending_deferred":   []any{},
		"adult_intimacy":     map[string]any{"enabled": false, "status": "OFFLINE"},
		"proactive_ping":     nil,
		"ready_reply_count":  0,
		"unread_count":       0,
	}

	if !portOpen(d.cfg.DayPort) {
		pro := d.evaluateProactiveStatusWithTimeout(300 * time.Millisecond)
		out["proactive_ping"] = pro["pending_ping"]
		if uc, ok := pro["unread_count"].(int); ok {
			out["unread_count"] = uc
		}
		if rrc, ok := pro["ready_reply_count"].(int); ok {
			out["ready_reply_count"] = rrc
		}
		writePartnerV07JSON(w, http.StatusOK, scrubPartnerSubjectPrivacyDeep(out))
		return
	}

	const perCallTimeout = 1050 * time.Millisecond
	var (
		mu sync.Mutex

		wDoc  map[string]any
		wCode int
		wErr  error

		esDoc  map[string]any
		esCode int
		esErr  error

		etDoc  map[string]any
		etCode int
		etErr  error

		arDoc  map[string]any
		arCode int
		arErr  error

		stDoc  map[string]any
		stCode int
		stErr  error

		drDoc  map[string]any
		drCode int
		drErr  error

		aiDoc  map[string]any
		aiCode int
		aiErr  error

		proDoc map[string]any
	)

	var wg sync.WaitGroup
	wg.Add(8)
	go func() {
		defer wg.Done()
		doc, code, err := d.phoneGetJSON("/api/phone/world", perCallTimeout)
		mu.Lock()
		wDoc, wCode, wErr = doc, code, err
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		doc, code, err := d.phoneGetJSON("/api/phone/v03/embodied-social", perCallTimeout)
		mu.Lock()
		esDoc, esCode, esErr = doc, code, err
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		doc, code, err := d.phoneGetJSON("/api/phone/emotion/tension", perCallTimeout)
		mu.Lock()
		etDoc, etCode, etErr = doc, code, err
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		doc, code, err := d.phoneGetJSON("/api/phone/autonomy/rhythm", perCallTimeout)
		mu.Lock()
		arDoc, arCode, arErr = doc, code, err
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		doc, code, err := d.phoneGetJSON("/api/phone/today/story", perCallTimeout)
		mu.Lock()
		stDoc, stCode, stErr = doc, code, err
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		doc, code, err := d.phoneGetJSON("/api/phone/decisions/review?limit=3", perCallTimeout)
		mu.Lock()
		drDoc, drCode, drErr = doc, code, err
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		doc, code, err := d.phoneGetJSON("/api/phone/intimacy/adult", perCallTimeout)
		mu.Lock()
		aiDoc, aiCode, aiErr = doc, code, err
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		res := d.evaluateProactiveStatusWithTimeout(950 * time.Millisecond)
		mu.Lock()
		proDoc = res
		mu.Unlock()
	}()

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()
	// 严格保证 <= 1.5s 返回上限
	select {
	case <-doneCh:
	case <-time.After(1350 * time.Millisecond):
	}

	mu.Lock()
	lwDoc, lwCode, lwErr := wDoc, wCode, wErr
	lesDoc, lesCode, lesErr := esDoc, esCode, esErr
	letDoc, letCode, letErr := etDoc, etCode, etErr
	larDoc, larCode, larErr := arDoc, arCode, arErr
	lstDoc, lstCode, lstErr := stDoc, stCode, stErr
	ldrDoc, ldrCode, ldrErr := drDoc, drCode, drErr
	laiDoc, laiCode, laiErr := aiDoc, aiCode, aiErr
	lproDoc := proDoc
	mu.Unlock()

	placeName := ""
	posture := ""
	handSummary := ""
	wearingSummary := ""
	feelingSummary := ""
	availability := "OPEN"
	availabilityLabel := "在场可聊"

	// 1) world
	if lwErr == nil && lwCode == http.StatusOK && lwDoc != nil {
		wData, _ := lwDoc["data"].(map[string]any)
		if wData == nil {
			wData = lwDoc
		}
		if loc, okL := wData["location"].(map[string]any); okL {
			placeName = v07PickStr(loc, "name", "label", "place_name", "title")
		}
		if placeName == "" {
			placeName = v07PickStr(wData, "place_name", "location_name", "current_place_name")
		}
		if bodyMap, okB := wData["body"].(map[string]any); okB {
			posture = v07PickStr(bodyMap, "posture_cn", "posture", "pose", "activity_label")
			handSummary = v07PickStr(bodyMap, "hand_summary", "holding_cn", "holding", "in_hand")
			wearingSummary = v07PickStr(bodyMap, "wearing_summary", "outfit_cn", "wearing", "outfit")
			if slp, okS := bodyMap["sleeping"].(bool); okS && slp {
				availability = "SLEEPING"
				availabilityLabel = "正在休息睡眠中"
			}
		}
		if posture == "" {
			posture = v07PickStr(wData, "posture", "activity_label")
		}
		if feelingSummary == "" {
			feelingSummary = v07PickStr(wData, "mood_summary", "feeling_summary")
		}
	}

	// 2) embodied-social
	if lesErr == nil && lesCode == http.StatusOK && lesDoc != nil {
		esRaw, _ := lesDoc["data"].(map[string]any)
		if esRaw == nil {
			esRaw = lesDoc
		}
		esClean := scrubPartnerV03EmbodiedSocial(esRaw)
		if ecMap, okEC := esClean["embodied_contact"].(map[string]any); okEC {
			if posture == "" {
				posture = v07PickStr(ecMap, "posture_cn", "posture", "body_posture")
			}
			if handSummary == "" {
				handSummary = v07PickStr(ecMap, "hand_summary", "hands_cn", "held_item_name", "holding")
			}
			if wearingSummary == "" {
				wearingSummary = v07PickStr(ecMap, "wearing_summary", "outfit_cn", "wearing")
			}
		}
		if handSummary == "" {
			handSummary = v07PickStr(esClean, "hand_summary", "hands_summary")
		}
		if wearingSummary == "" {
			wearingSummary = v07PickStr(esClean, "wearing_summary", "outfit_summary")
		}
	}

	// 3) emotion/tension
	if letErr == nil && letCode == http.StatusOK && letDoc != nil {
		etRaw, _ := letDoc["data"].(map[string]any)
		if etRaw == nil {
			etRaw = letDoc
		}
		etClean := scrubPartnerEmotionalTension(etRaw)
		if b, okB := etClean["in_space"].(bool); okB && b {
			availability = "IN_SPACE"
			availabilityLabel = "想自己静一静"
		}
		if nsMap, okN := etClean["need_space"].(map[string]any); okN {
			if b, okB := nsMap["active"].(bool); okB && b {
				availability = "IN_SPACE"
				availabilityLabel = "想自己静一静"
			}
		}
		feelingSummary = v07PickStr(etClean, "feeling_summary", "mood_summary", "summary_cn", "summary")
		if feelingSummary == "" {
			if lm, okLM := etClean["low_mood"].(map[string]any); okLM {
				if act, _ := lm["active"].(bool); act {
					feelingSummary = v07PickStr(lm, "summary_cn", "label_cn", "summary", "mood_label")
					if feelingSummary == "" {
						feelingSummary = "情绪有些低落"
					}
				}
			}
		}
		if feelingSummary == "" {
			if rups, okR := etClean["ruptures"].([]any); okR && len(rups) > 0 {
				if rm, okM := rups[0].(map[string]any); okM {
					st := strings.ToUpper(v07PickStr(rm, "status", "state"))
					if st == "OPEN" || st == "IN_REPAIR" {
						feelingSummary = v07PickStr(rm, "summary_cn", "topic", "summary")
						if feelingSummary == "" {
							feelingSummary = "心里还有点别扭未解开"
						}
					}
				}
			}
		}
	}

	// 4) autonomy/rhythm
	heldThreads := []any{}
	activeRefusals := []any{}
	pendingDeferred := []any{}
	if larErr == nil && larCode == http.StatusOK && larDoc != nil {
		arRaw, _ := larDoc["data"].(map[string]any)
		if arRaw == nil {
			arRaw = larDoc
		}
		arClean := scrubPartnerAutonomyRhythm(arRaw)
		if rr, okRR := arClean["reply_rhythm"].(map[string]any); okRR {
			if av := v07PickStr(rr, "availability", "mode", "state"); av != "" && availability == "OPEN" {
				availability = av
				if lbl := v07PickStr(rr, "availability_label", "reason_cn", "status_cn"); lbl != "" {
					availabilityLabel = lbl
				} else if strings.Contains(strings.ToUpper(av), "DEFER") || strings.Contains(strings.ToUpper(av), "BUSY") || strings.Contains(strings.ToUpper(av), "FOCUS") {
					availabilityLabel = "正忙手头的事（留言稍后回）"
				}
			}
			if pm, okPM := rr["pending_messages"].([]any); okPM {
				pendingDeferred = pm
			}
		}
		if tc, okTC := arClean["topic_continuity"].(map[string]any); okTC {
			if ht, okH := tc["held_threads"].([]any); okH {
				heldThreads = ht
			}
		}
		if len(heldThreads) == 0 {
			if ht, okH := arClean["held_threads"].([]any); okH {
				heldThreads = ht
			}
		}
		if rf, okR := arClean["active_refusals"].([]any); okR {
			activeRefusals = rf
		} else if rfMap, okRM := arClean["refusal"].(map[string]any); okRM {
			if rfList, okRL := rfMap["active_refusals"].([]any); okRL {
				activeRefusals = rfList
			} else if rfItems, okRI := rfMap["items"].([]any); okRI {
				activeRefusals = rfItems
			}
		} else if rfList, okRL := arClean["refusals"].([]any); okRL {
			activeRefusals = rfList
		}
	}

	// 5) latest_because_tag (from today/story or decisions/review)
	latestBecause := ""
	if lstErr == nil && lstCode == http.StatusOK && lstDoc != nil {
		stData, _ := lstDoc["data"].(map[string]any)
		if stData == nil {
			stData = lstDoc
		}
		if items, okI := stData["story_items"].([]any); okI && len(items) > 0 {
			if first, okM := items[0].(map[string]any); okM {
				latestBecause = v07PickStr(first, "because_tag", "because", "rationale", "reason")
			}
		}
	}
	if latestBecause == "" && ldrErr == nil && ldrCode == http.StatusOK && ldrDoc != nil {
		drData, _ := ldrDoc["data"].(map[string]any)
		if drData == nil {
			drData = ldrDoc
		}
		for _, k := range []string{"decisions", "items"} {
			if list, okL := drData[k].([]any); okL && len(list) > 0 {
				if first, okM := list[0].(map[string]any); okM {
					latestBecause = v07PickStr(first, "rationale", "reason")
					if latestBecause == "" {
						latestBecause = v07JoinReasonCodes(first["reason_codes"])
					}
				}
				break
			}
		}
	}

	// 6) adult_intimacy
	adultIntimacy := map[string]any{"enabled": false, "status": "INACTIVE"}
	if laiErr == nil && laiCode == http.StatusOK && laiDoc != nil {
		aiRaw, _ := laiDoc["data"].(map[string]any)
		if aiRaw == nil {
			aiRaw = laiDoc
		}
		if aiClean := scrubPartnerAdultIntimacy(aiRaw); aiClean != nil {
			adultIntimacy = aiClean
		}
	}

	out["place_name"] = placeName
	out["posture"] = posture
	out["availability"] = availability
	out["availability_label"] = availabilityLabel
	out["hand_summary"] = handSummary
	out["wearing_summary"] = wearingSummary
	out["feeling_summary"] = feelingSummary
	out["latest_because_tag"] = latestBecause
	out["held_threads"] = heldThreads
	out["active_refusals"] = activeRefusals
	out["pending_deferred"] = pendingDeferred
	out["adult_intimacy"] = adultIntimacy
	if lproDoc != nil {
		out["proactive_ping"] = lproDoc["pending_ping"]
		if uc, ok := lproDoc["unread_count"].(int); ok {
			out["unread_count"] = uc
		}
		if rrc, ok := lproDoc["ready_reply_count"].(int); ok {
			out["ready_reply_count"] = rrc
		}
	}

	writePartnerV07JSON(w, http.StatusOK, scrubPartnerSubjectPrivacyDeep(out))
}

var (
	validSuitcaseFileNameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]+\.(nyairo-suitcase\.zip|nyairo-suitcase\.json|zip|json)$`)
	suitcaseSecretTokenRe   = regexp.MustCompile(`(?i)(sk-[a-zA-Z0-9_-]{16,}|AIza[0-9A-Za-z_-]{25,}|gh[pousr]_[A-Za-z0-9_]{20,}|nycap_[A-Za-z0-9._-]{12,}|Bearer\s+[A-Za-z0-9._\-+/=]{16,})`)
	suitcaseEnvSecretLineRe = regexp.MustCompile(`(?im)^\s*[A-Z0-9_]*(API_KEY|SECRET|TOKEN|PASSWORD|CAPABILITY)[A-Z0-9_]*\s*[:=].*$`)
)

const (
	maxSuitcaseArchiveBytes      = 16 * 1024 * 1024
	maxSuitcaseUncompressedBytes = 32 * 1024 * 1024
	maxSuitcaseZipEntries        = 32
)

// phonePostJSONLarge 专为搬家旅行箱（含多 MB world_slices / world_package JSON）放宽响应体上限至 maxRespBytes。
func (d *Desktop) phonePostJSONLarge(path string, payload map[string]any, timeout time.Duration, maxRespBytes int64) (map[string]any, int, error) {
	if maxRespBytes <= 0 {
		maxRespBytes = 16 * 1024 * 1024
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	base := d.phoneBaseURL()
	doOnce := func(forceRefresh bool) (map[string]any, int, error) {
		tok, err := d.phoneCSRF(forceRefresh)
		if err != nil {
			return nil, 0, err
		}
		req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(body))
		if err != nil {
			return nil, 0, err
		}
		req.Host = fmt.Sprintf("127.0.0.1:%d", d.cfg.DayPort)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", base)
		req.Header.Set("X-CSRF-Token", tok)

		resp, err := httpClient(timeout).Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxRespBytes))
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, resp.StatusCode, errors.New(truncate(string(b), 200))
		}
		return doc, resp.StatusCode, nil
	}

	doc, code, err := doOnce(false)
	if code == http.StatusForbidden && doc != nil {
		rc, _ := doc["reason_code"].(string)
		if strings.HasPrefix(rc, "CSRF_TOKEN_") {
			return doOnce(true)
		}
	}
	return doc, code, err
}

func isSafeSuitcaseFileName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 180 {
		return false
	}
	if strings.HasPrefix(name, ".") || strings.Contains(name, "..") || strings.ContainsAny(name, `/\:`) {
		return false
	}
	if filepath.Base(name) != name {
		return false
	}
	return validSuitcaseFileNameRe.MatchString(name)
}

func resolveSafeSuitcaseFile(backupDir, name string) (string, os.FileInfo, error) {
	if !isSafeSuitcaseFileName(name) {
		return "", nil, errors.New("INVALID_FILE_NAME")
	}
	cleanDir := filepath.Clean(backupDir)
	fullPath := filepath.Join(cleanDir, name)
	if filepath.Dir(filepath.Clean(fullPath)) != cleanDir {
		return "", nil, errors.New("PATH_TRAVERSAL_BLOCKED")
	}
	fi, err := os.Lstat(fullPath)
	if err != nil {
		return "", nil, err
	}
	if fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return "", nil, errors.New("SYMLINK_OR_NON_REGULAR_BLOCKED")
	}
	realDir, errD := filepath.EvalSymlinks(cleanDir)
	realFile, errF := filepath.EvalSymlinks(fullPath)
	if errD != nil || errF != nil || filepath.Dir(filepath.Clean(realFile)) != filepath.Clean(realDir) {
		return "", nil, errors.New("SYMLINK_ESCAPE_BLOCKED")
	}
	return realFile, fi, nil
}

func sanitizeSOULForSuitcase(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	norm = suitcaseEnvSecretLineRe.ReplaceAllString(norm, "")
	norm = suitcaseSecretTokenRe.ReplaceAllString(norm, "[REDACTED]")
	return strings.TrimSpace(norm) + "\n"
}

func extractSuitcaseArchiveBytes(raw []byte) (bundle map[string]any, manifest map[string]any, soulMD string, err error) {
	if len(raw) == 0 {
		return nil, nil, "", errors.New("搬家包内容为空")
	}
	if len(raw) > maxSuitcaseArchiveBytes {
		return nil, nil, "", errors.New("搬家包文件超过 16MB 安全上限")
	}
	// ZIP 格式检测 (PK\x03\x04)
	if len(raw) >= 4 && raw[0] == 'P' && raw[1] == 'K' && raw[2] == 0x03 && raw[3] == 0x04 {
		zr, zErr := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if zErr != nil {
			return nil, nil, "", errors.New("无法解析 ZIP 搬家包")
		}
		if len(zr.File) > maxSuitcaseZipEntries {
			return nil, nil, "", errors.New("ZIP 搬家包条目数量超出安全上限")
		}
		var totalRead int64
		for _, zf := range zr.File {
			entryName := strings.TrimSpace(zf.Name)
			if entryName == "" || strings.HasPrefix(entryName, "/") || strings.HasPrefix(entryName, `\`) ||
				strings.Contains(entryName, "..") || strings.Contains(entryName, `\`) || strings.Contains(entryName, ":") {
				return nil, nil, "", errors.New("ZIP 搬家包含非法路径条目")
			}
			if zf.Mode()&os.ModeSymlink != 0 {
				return nil, nil, "", errors.New("ZIP 搬家包不允许包含符号链接")
			}
			if zf.FileInfo().IsDir() {
				continue
			}
			if zf.UncompressedSize64 > maxSuitcaseArchiveBytes {
				return nil, nil, "", errors.New("ZIP 搬家包单文件体积超出安全上限")
			}
			remain := int64(maxSuitcaseUncompressedBytes) - totalRead
			if remain <= 0 {
				return nil, nil, "", errors.New("ZIP 搬家包解压总大小超出安全上限")
			}
			rc, oErr := zf.Open()
			if oErr != nil {
				return nil, nil, "", errors.New("读取 ZIP 条目失败")
			}
			data, rErr := io.ReadAll(io.LimitReader(rc, remain+1))
			_ = rc.Close()
			if rErr != nil {
				return nil, nil, "", errors.New("解压 ZIP 条目失败")
			}
			totalRead += int64(len(data))
			if totalRead > maxSuitcaseUncompressedBytes {
				return nil, nil, "", errors.New("ZIP 搬家包解压总大小超出安全上限")
			}
			base := strings.ToLower(filepath.Base(entryName))
			switch base {
			case "bundle.json":
				var bMap map[string]any
				if json.Unmarshal(data, &bMap) != nil {
					return nil, nil, "", errors.New("bundle.json 格式无效")
				}
				bundle = bMap
			case "manifest.json":
				var mMap map[string]any
				if json.Unmarshal(data, &mMap) == nil {
					manifest = mMap
				}
			case "soul.md":
				soulMD = string(data)
			}
		}
		if bundle == nil {
			return nil, nil, "", errors.New("ZIP 搬家包内缺少 bundle.json")
		}
		if inner, ok := bundle["suitcase_bundle"].(map[string]any); ok && len(inner) > 0 {
			bundle = inner
		}
		return bundle, manifest, soulMD, nil
	}

	// JSON 格式解析
	var parsed map[string]any
	if jErr := json.Unmarshal(bytes.TrimSpace(raw), &parsed); jErr != nil || parsed == nil {
		return nil, nil, "", errors.New("搬家包不是有效的 .zip 或 .json 文件")
	}
	if inner, ok := parsed["suitcase_bundle"].(map[string]any); ok && len(inner) > 0 {
		parsed = inner
	} else if innerB, okB := parsed["bundle"].(map[string]any); okB && len(innerB) > 0 {
		if mMap, okM := parsed["manifest"].(map[string]any); okM {
			manifest = mMap
		}
		if sStr, okS := parsed["soul_md"].(string); okS {
			soulMD = sStr
		}
		parsed = innerB
	}
	return parsed, manifest, soulMD, nil
}

var (
	reSuitcaseSafeWorldID  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-]{0,63}$`)
	reSuitcaseInlineSecret = regexp.MustCompile(`(?i)(?:sk-[A-Za-z0-9_\-]{8,}|Bearer\s+[A-Za-z0-9._\-]{8,}|ghp_[A-Za-z0-9]{8,})`)
)

func attachBuilderBeaconAndSummaryMirrors(cfg Config, cleanData map[string]any, resp map[string]any) {
	if resp == nil {
		return
	}
	if _, beaconPath, _, slug, worldID, okB := resolveWorldEditorBeaconTarget(cfg); okB {
		st, err := os.Lstat(beaconPath)
		bound := err == nil && st != nil && st.Mode().IsRegular()
		beaconMeta := map[string]any{
			"schema":   "nyairo.world_editor.active_world_beacon.v1",
			"bound":    bound,
			"slug":     slug,
			"world_id": worldID,
		}
		if cleanData != nil {
			cleanData["active_world_beacon"] = beaconMeta
		}
		resp["active_world_beacon"] = beaconMeta
	}
	if cleanData != nil {
		for _, k := range []string{"three_line_summary_cn", "three_line_summary_lines_cn", "broken_road_plain_cn", "microzone_coverage"} {
			if v, ok := cleanData[k]; ok && v != nil {
				resp[k] = v
			}
		}
	}
}

func scrubSuitcasePreviewLine(s string) string {
	if s == "" {
		return ""
	}
	clean := scrubBuilderHostPathsInString(s)
	clean = reSuitcaseInlineSecret.ReplaceAllString(clean, "[已隐藏凭据]")
	clean = strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(clean)), " ")
	runes := []rune(clean)
	if len(runes) > 140 {
		return strings.TrimSpace(string(runes[:140]))
	}
	return clean
}

func buildOfflineSuitcasePreview(bundle map[string]any, manifest map[string]any) ([]string, map[string]any) {
	pickStr := func(m map[string]any, keys ...string) string {
		if m == nil {
			return ""
		}
		for _, k := range keys {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				return scrubSuitcasePreviewLine(strings.TrimSpace(s))
			}
		}
		return ""
	}
	countSlice := func(m map[string]any, keys ...string) int {
		if m == nil {
			return 0
		}
		for _, k := range keys {
			switch v := m[k].(type) {
			case []any:
				return len(v)
			case []string:
				return len(v)
			case []map[string]any:
				return len(v)
			}
		}
		return 0
	}

	var idMaps []map[string]any
	for _, src := range []map[string]any{manifest, bundle} {
		if src == nil {
			continue
		}
		for _, ik := range []string{"identity", "desktop_identity", "character_pack", "summary"} {
			if sub, ok := src[ik].(map[string]any); ok && sub != nil {
				idMaps = append(idMaps, sub)
			}
		}
	}
	dispName := ""
	pronoun := ""
	for _, im := range idMaps {
		if dispName == "" {
			dispName = pickStr(im, "display_name", "name")
		}
		if pronoun == "" {
			pronoun = pickStr(im, "pronoun", "pronouns")
		}
	}
	if dispName == "" {
		dispName = "TA"
	}
	if pronoun == "" {
		pronoun = "TA"
	}

	profMode := pickStr(bundle, "profile_mode")
	if profMode == "" {
		profMode = pickStr(manifest, "profile_mode")
	}
	if profMode == "" {
		profMode = "full_practice"
	}
	modeCN := "完整日常与手艺随行包"
	if profMode == "memories_only" {
		modeCN = "仅共同记忆轻量包"
	}

	memCnt := countSlice(bundle, "shared_memories", "memories")
	if memCnt == 0 {
		if slicesMap, okS := bundle["slices"].(map[string]any); okS {
			memCnt = len(slicesMap)
		}
	}
	if memCnt == 0 && manifest != nil {
		if sm, okSM := manifest["summary"].(map[string]any); okSM {
			if n, okN := asInt64Value(sm["shared_memory_count"]); okN && n > 0 {
				memCnt = int(n)
			}
		}
	}
	skillCnt := countSlice(bundle, "migrated_skills", "personal_skills", "skills")
	keepsakeCnt := countSlice(bundle, "keepsakes") + countSlice(bundle, "vocabulary_entries")

	worldLabel := ""
	for _, wk := range []string{"world_summary", "world_package", "world"} {
		if wm, okW := bundle[wk].(map[string]any); okW && wm != nil {
			worldLabel = pickStr(wm, "world_name_cn", "name_cn", "name", "world_id", "id")
			if worldLabel != "" {
				break
			}
		}
	}
	if worldLabel == "" {
		worldLabel = pickStr(bundle, "origin_world_id", "world_id")
	}
	if worldLabel == "" {
		worldLabel = pickStr(manifest, "origin_world_id", "world_id")
	}

	line1 := scrubSuitcasePreviewLine(fmt.Sprintf("个体与装箱档位：%s（%s）· %s", dispName, pronoun, modeCN))
	line2 := scrubSuitcasePreviewLine(fmt.Sprintf("随箱留存概览：共同记忆与切片 %d 项 · 随行手艺 %d 项 · 纪念小物与词条 %d 件", memCnt, skillCnt, keepsakeCnt))
	line3 := "安全与只读承诺：预览全程零落盘，归档内不含任何 API 密钥或本机路径"
	if worldLabel != "" {
		line3 = scrubSuitcasePreviewLine(fmt.Sprintf("原住世界与安全边界：来自「%s」，预览全程零落盘且不含密钥或本机路径", worldLabel))
	}
	lines := []string{line1, line2, line3}
	previewDoc := map[string]any{
		"schema":                 "nyairo.suitcase.preview.v1",
		"read_only":              true,
		"zero_write":             true,
		"display_name":           dispName,
		"pronoun":                pronoun,
		"profile_mode":           profMode,
		"shared_memory_count":    memCnt,
		"skill_count":            skillCnt,
		"keepsake_count":         keepsakeCnt,
		"origin_world_id":        worldLabel,
		"preview_lines_cn":       lines,
		"plain_preview_lines_cn": lines,
	}
	return lines, previewDoc
}

func extractSuitcaseInputReadOnly(
	backupDir string,
	fileName string,
	nameAlt string,
	filenameAlt string,
	archiveBase64 string,
	bundleJSON any,
	bundleRaw any,
) (map[string]any, map[string]any, string, string, string) {
	var (
		bundle   map[string]any
		manifest map[string]any
		soulMD   string
	)
	localFileName := strings.TrimSpace(fileName)
	if localFileName == "" {
		localFileName = strings.TrimSpace(nameAlt)
	}
	effectiveBundle := bundleJSON
	if effectiveBundle == nil {
		effectiveBundle = bundleRaw
	}
	if localFileName == "" && strings.TrimSpace(archiveBase64) == "" && effectiveBundle == nil {
		localFileName = strings.TrimSpace(filenameAlt)
	}

	if strings.TrimSpace(archiveBase64) != "" {
		b64 := strings.TrimSpace(archiveBase64)
		if idx := strings.Index(b64, ","); idx >= 0 && strings.HasPrefix(strings.ToLower(b64[:idx]), "data:") {
			b64 = strings.TrimSpace(b64[idx+1:])
		}
		if len(b64) > (maxSuitcaseArchiveBytes*4)/3+1024 {
			return nil, nil, "", "ARCHIVE_TOO_LARGE", "上传的搬家包超过 16MB 安全上限"
		}
		rawBytes, dErr := base64.StdEncoding.DecodeString(b64)
		if dErr != nil {
			rawBytes, dErr = base64.RawStdEncoding.DecodeString(b64)
		}
		if dErr != nil {
			return nil, nil, "", "BAD_BASE64", "搬家包 Base64 编码无效"
		}
		var exErr error
		bundle, manifest, soulMD, exErr = extractSuitcaseArchiveBytes(rawBytes)
		if exErr != nil {
			return nil, nil, "", "BAD_ARCHIVE", exErr.Error()
		}
	} else if localFileName != "" {
		realFile, fi, err := resolveSafeSuitcaseFile(backupDir, localFileName)
		if err != nil || fi == nil {
			return nil, nil, "", "INVALID_FILE_NAME", "指定的搬家包文件名无效或不存在"
		}
		if fi.Size() > maxSuitcaseArchiveBytes {
			return nil, nil, "", "ARCHIVE_TOO_LARGE", "搬家包文件超过 16MB 安全上限"
		}
		rawBytes, rErr := os.ReadFile(realFile)
		if rErr != nil {
			return nil, nil, "", "READ_FAILED", "无法读取搬家包文件"
		}
		var exErr error
		bundle, manifest, soulMD, exErr = extractSuitcaseArchiveBytes(rawBytes)
		if exErr != nil {
			return nil, nil, "", "BAD_ARCHIVE", exErr.Error()
		}
	} else if effectiveBundle != nil {
		switch v := effectiveBundle.(type) {
		case map[string]any:
			bundle = v
			if mMap, okM := bundle["manifest"].(map[string]any); okM {
				manifest = mMap
			}
			if sStr, okS := bundle["soul_md"].(string); okS {
				soulMD = sStr
			}
			if inner, ok := bundle["suitcase_bundle"].(map[string]any); ok && len(inner) > 0 {
				bundle = inner
			} else if innerB, okB := bundle["bundle"].(map[string]any); okB && len(innerB) > 0 {
				bundle = innerB
			}
		case string:
			var exErr error
			bundle, manifest, soulMD, exErr = extractSuitcaseArchiveBytes([]byte(v))
			if exErr != nil {
				return nil, nil, "", "BAD_BUNDLE_JSON", exErr.Error()
			}
		default:
			return nil, nil, "", "BAD_BUNDLE_JSON", "bundle_json 必须为 JSON 对象或字符串"
		}
	} else {
		return nil, nil, "", "MISSING_SOURCE", "请提供 file_name、archive_base64 或 bundle_json"
	}
	return bundle, manifest, soulMD, "", ""
}

func findNewestSuitcaseFileReadOnly(backupDir string) string {
	entries, err := os.ReadDir(backupDir)
	if err != nil || len(entries) == 0 {
		return ""
	}
	var bestName string
	var bestMtime int64 = -1
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		nm := e.Name()
		if !isSafeSuitcaseFileName(nm) {
			continue
		}
		_, fi, rErr := resolveSafeSuitcaseFile(backupDir, nm)
		if rErr != nil || fi == nil {
			continue
		}
		if mt := fi.ModTime().UnixNano(); mt > bestMtime {
			bestMtime = mt
			bestName = nm
		}
	}
	return bestName
}

func (d *Desktop) handleV07Suitcase(w http.ResponseWriter, r *http.Request) {
	backupDir := filepath.Join(appDataDir(), "backups")

	if r.Method == http.MethodGet {
		if r.URL.Query().Has("download") {
			dlName := strings.TrimSpace(r.URL.Query().Get("download"))
			realFile, fi, err := resolveSafeSuitcaseFile(backupDir, dlName)
			if err != nil {
				if os.IsNotExist(err) {
					writePartnerV07JSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "FILE_NOT_FOUND", "reason": "找不到指定的搬家包文件"})
					return
				}
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FILE_NAME", "reason": "搬家包文件名不合法"})
				return
			}
			f, oErr := os.Open(realFile)
			if oErr != nil {
				writePartnerV07JSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "FILE_NOT_FOUND", "reason": "无法读取搬家包文件"})
				return
			}
			defer f.Close()
			st, sErr := f.Stat()
			if sErr != nil || st.IsDir() || !st.Mode().IsRegular() {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FILE", "reason": "无效的搬家包文件"})
				return
			}
			ctype := "application/zip"
			if strings.HasSuffix(strings.ToLower(dlName), ".json") {
				ctype = "application/json; charset=utf-8"
			}
			w.Header().Set("Content-Type", ctype)
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fi.Name()))
			w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, f)
			return
		}

		entries, listErr := os.ReadDir(backupDir)
		if listErr != nil && !os.IsNotExist(listErr) {
			// 列表读取失败按空列表降级（前端宽松语义），但必须留痕便于诊断
			log.Printf("v07 suitcase: 读取搬家包目录失败（%v），按空列表返回", listErr)
		}
		type fileEntry struct {
			item  map[string]any
			mtime int64
		}
		found := make([]fileEntry, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			nm := e.Name()
			if !isSafeSuitcaseFileName(nm) {
				continue
			}
			_, fi, err := resolveSafeSuitcaseFile(backupDir, nm)
			if err != nil || fi == nil {
				continue
			}
			found = append(found, fileEntry{
				mtime: fi.ModTime().UnixNano(),
				item: map[string]any{
					"name":         nm,
					"filename":     nm,
					"size":         fi.Size(),
					"size_bytes":   fi.Size(),
					"created_at":   fi.ModTime().UTC().Format(time.RFC3339),
					"download_url": "/api/v07/suitcase?download=" + url.QueryEscape(nm),
				},
			})
		}
		sort.Slice(found, func(i, j int) bool {
			return found[i].mtime > found[j].mtime
		})
		files := make([]map[string]any, 0, len(found))
		for _, fe := range found {
			files = append(files, fe.item)
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"files":      files,
			"suitcases":  files,
			"backup_dir": backupDir,
		})
		return
	}

	if r.Method != http.MethodPost {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "仅支持 GET 或 POST 请求"})
		return
	}

	var req struct {
		Action          string   `json:"action"`
		ProfileMode     string   `json:"profile_mode"`
		KeepPractice    *bool    `json:"keep_practice"`
		KeepSkillIDs    []string `json:"keep_skill_ids"`
		LeaveBehindNote string   `json:"leave_behind_note"`
		FileName        string   `json:"file_name"`
		FilenameAlt     string   `json:"filename"`
		Name            string   `json:"name"`
		ArchiveBase64   string   `json:"archive_base64"`
		BundleJSON      any      `json:"bundle_json"`
		Bundle          any      `json:"bundle"`
		TargetWorldID   *string  `json:"target_world_id"`
		CrossWorldMove  *bool    `json:"cross_world_move"`
	}
	if !decodeStrictJSONObject(w, r, 32*1024*1024, &req) {
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
		return
	}

	act := strings.ToLower(strings.TrimSpace(req.Action))
	if act == "preview" {
		// preview 动作全程 100% 零磁盘写入：不建 backupDir、不写 DayRoot、不占导出/导入互斥锁。
		previewTargetWorld := ""
		if req.TargetWorldID != nil {
			tw := strings.TrimSpace(*req.TargetWorldID)
			if tw != "" {
				if !reSuitcaseSafeWorldID.MatchString(tw) || strings.Contains(tw, "..") || v05HasPathLeak(tw) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
						"ok":          false,
						"error":       "INVALID_TARGET_WORLD_ID",
						"reason_code": "INVALID_TARGET_WORLD_ID",
						"reason":      "目标世界标识不合法",
					})
					return
				}
				previewTargetWorld = tw
			}
		}

		previewFile := req.FileName
		hasExplicitSource := strings.TrimSpace(req.FileName) != "" ||
			strings.TrimSpace(req.Name) != "" ||
			strings.TrimSpace(req.FilenameAlt) != "" ||
			strings.TrimSpace(req.ArchiveBase64) != "" ||
			req.BundleJSON != nil ||
			req.Bundle != nil
		if !hasExplicitSource {
			previewFile = findNewestSuitcaseFileReadOnly(backupDir)
		}

		var (
			bundle    map[string]any
			manifest  map[string]any
			errCode   string
			errReason string
		)
		if hasExplicitSource || previewFile != "" {
			bundle, manifest, _, errCode, errReason = extractSuitcaseInputReadOnly(
				backupDir, previewFile, req.Name, req.FilenameAlt, req.ArchiveBase64, req.BundleJSON, req.Bundle,
			)
			if errCode != "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": errCode, "reason": errReason})
				return
			}
			if len(bundle) == 0 && len(manifest) > 0 {
				bundle = manifest
			}
			if len(bundle) == 0 {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "EMPTY_BUNDLE", "reason": "搬家包内容为空"})
				return
			}
		} else {
			// 前端快捷预演（未附带本地文件且 backups 尚空）：零写入只读汇总当前个体信息
			idView := d.cfg.ReadIdentityView()
			bundle = map[string]any{
				"schema":          "nyairo.suitcase.bundle.v1",
				"profile_mode":    "full_practice",
				"character_pack":  map[string]any{"display_name": idView.Name, "pronoun": idView.Pronoun},
				"shared_memories": []any{},
				"migrated_skills": []any{},
				"keepsakes":       []any{},
			}
		}

		fallbackLines, fallbackPreview := buildOfflineSuitcasePreview(bundle, manifest)
		if previewTargetWorld != "" || (req.CrossWorldMove != nil && *req.CrossWorldMove) {
			twDesc := previewTargetWorld
			if twDesc == "" {
				twDesc = "新世界"
			}
			fallbackLines[2] = scrubSuitcasePreviewLine(fmt.Sprintf("跨世界迁入预演：目标世界「%s」，全程零落盘只读核验且不含任何密钥或本机路径", twDesc))
			fallbackPreview["target_world_id"] = previewTargetWorld
			if req.CrossWorldMove != nil {
				fallbackPreview["cross_world_move"] = *req.CrossWorldMove
			}
			fallbackPreview["preview_lines_cn"] = fallbackLines
			fallbackPreview["plain_preview_lines_cn"] = fallbackLines
		}
		previewLines := fallbackLines
		outPreview := fallbackPreview
		usedOfflineFallback := true

		if portOpen(d.cfg.DayPort) && (hasExplicitSource || previewFile != "") {
			upDoc, upCode, upErr := d.phonePostJSONLarge("/api/phone/v02/runtime-migration", map[string]any{
				"action": "preview_suitcase_manifest",
				"bundle": bundle,
			}, 8*time.Second, 8*1024*1024)
			if upErr == nil && upDoc != nil && upCode != http.StatusNotFound {
				if okFlag, hasOK := upDoc["ok"].(bool); hasOK && !okFlag {
					statusOut := http.StatusBadRequest
					if upCode >= 400 && upCode < 500 {
						statusOut = upCode
					}
					scrubbedErr, _ := scrubPartnerSubjectPrivacyDeep(upDoc).(map[string]any)
					writePartnerV07JSON(w, statusOut, scrubPartnerV04BuilderTryLive(scrubbedErr))
					return
				}
				if okFlag, _ := upDoc["ok"].(bool); okFlag {
					usedOfflineFallback = false
					upData, _ := upDoc["data"].(map[string]any)
					var rawPreview map[string]any
					if sp, okSP := upDoc["suitcase_preview"].(map[string]any); okSP {
						rawPreview = sp
					} else if upData != nil {
						if sp2, okSP2 := upData["suitcase_preview"].(map[string]any); okSP2 {
							rawPreview = sp2
						}
					}
					extractStrLines := func(v any) []string {
						var res []string
						switch arr := v.(type) {
						case []any:
							for _, it := range arr {
								if s, okS := it.(string); okS {
									if cl := scrubSuitcasePreviewLine(s); cl != "" {
										res = append(res, cl)
									}
								}
							}
						case []string:
							for _, s := range arr {
								if cl := scrubSuitcasePreviewLine(s); cl != "" {
									res = append(res, cl)
								}
							}
						}
						return res
					}
					var upLines []string
					for _, src := range []map[string]any{upDoc, upData, rawPreview} {
						if src == nil || len(upLines) > 0 {
							continue
						}
						for _, lk := range []string{"preview_lines_cn", "plain_preview_lines_cn"} {
							if cand := extractStrLines(src[lk]); len(cand) > 0 {
								upLines = cand
								break
							}
						}
					}
					if len(upLines) == 0 {
						for _, src := range []map[string]any{upDoc, upData, rawPreview} {
							if src == nil {
								continue
							}
							if plainStr, okP := src["plain_preview_cn"].(string); okP && strings.TrimSpace(plainStr) != "" {
								for _, ln := range strings.Split(plainStr, "\n") {
									if cl := scrubSuitcasePreviewLine(ln); cl != "" {
										upLines = append(upLines, cl)
									}
								}
								if len(upLines) > 0 {
									break
								}
							}
						}
					}
					if len(upLines) > 0 {
						merged := make([]string, 0, 3)
						for _, ln := range upLines {
							if len(merged) >= 3 {
								break
							}
							merged = append(merged, ln)
						}
						for i := 0; len(merged) < 3 && i < len(fallbackLines); i++ {
							merged = append(merged, fallbackLines[i])
						}
						previewLines = merged
					}
					if rawPreview != nil {
						privScrub, _ := scrubPartnerSubjectPrivacyDeep(rawPreview).(map[string]any)
						cleanSP := scrubPartnerV04BuilderTryLive(privScrub)
						if cleanSP != nil {
							cleanSP["read_only"] = true
							cleanSP["zero_write"] = true
							cleanSP["preview_lines_cn"] = previewLines
							cleanSP["plain_preview_lines_cn"] = previewLines
							outPreview = cleanSP
						}
					}
				}
			}
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":                     true,
			"read_only":              true,
			"zero_write":             true,
			"offline_fallback":       usedOfflineFallback,
			"preview_lines_cn":       previewLines,
			"plain_preview_lines_cn": previewLines,
			"plain_preview_cn":       strings.Join(previewLines, "\n"),
			"suitcase_preview":       outPreview,
		})
		return
	}

	if act != "export" && act != "import" {
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_ACTION", "reason": "仅支持 preview、export 或 import 操作"})
		return
	}

	// 行李箱资源域单飞互斥：前端两颗导出按钮可能并发触发，导出撞上导入同样危险。
	// export/import 共用 suitcaseMu，TryLock 抢不到锁的后来者立即 409 返回忙碌，
	// 不排队阻塞；锁覆盖整个 export/import 处理过程（GET 列表/下载与 preview 只读预览不受影响）。
	if !suitcaseMu.TryLock() {
		writePartnerV07JSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "SUITCASE_BUSY", "reason": "另一个搬家导出/导入正在进行，请稍后再试"})
		return
	}
	defer suitcaseMu.Unlock()

	switch act {
	case "export":
		_ = os.MkdirAll(backupDir, 0o700)
		idView := d.cfg.ReadIdentityView()
		cleanSOUL := sanitizeSOULForSuitcase(idView.SOULContent)
		keepPrac := true
		if req.KeepPractice != nil {
			keepPrac = *req.KeepPractice
		}
		profMode := strings.TrimSpace(req.ProfileMode)
		nowUTC := time.Now().UTC()

		var bundle map[string]any
		var summary map[string]any

		if portOpen(d.cfg.DayPort) {
			upReq := map[string]any{
				"action":        "export_suitcase",
				"keep_practice": keepPrac,
			}
			if profMode != "" {
				upMode := profMode
				if upMode == "full_companion" {
					upMode = "full_practice"
				}
				upReq["profile_mode"] = upMode
			}
			if len(req.KeepSkillIDs) > 0 {
				trimmedIDs := make([]string, 0, len(req.KeepSkillIDs))
				for _, ks := range req.KeepSkillIDs {
					if s := strings.TrimSpace(ks); s != "" {
						trimmedIDs = append(trimmedIDs, s)
					}
				}
				if len(trimmedIDs) > 0 {
					upReq["keep_skill_ids"] = trimmedIDs
				}
			}
			if strings.TrimSpace(req.LeaveBehindNote) != "" {
				upReq["leave_behind_note"] = strings.TrimSpace(req.LeaveBehindNote)
			}
			upDoc, upCode, upErr := d.phonePostJSONLarge("/api/phone/v02/runtime-migration", upReq, 15*time.Second, 24*1024*1024)
			if upErr == nil && upDoc != nil {
				if okFlag, _ := upDoc["ok"].(bool); !okFlag && upCode == http.StatusBadRequest {
					writePartnerV07JSON(w, http.StatusBadRequest, scrubPartnerSubjectPrivacyDeep(upDoc))
					return
				}
				if okFlag, _ := upDoc["ok"].(bool); okFlag {
					upData, _ := upDoc["data"].(map[string]any)
					if sb, okSB := upDoc["suitcase_bundle"].(map[string]any); okSB {
						bundle = sb
					} else if upData != nil {
						if sb2, okSB2 := upData["suitcase_bundle"].(map[string]any); okSB2 {
							bundle = sb2
						}
					}
					if sm, okSM := upDoc["summary"].(map[string]any); okSM {
						summary = sm
					} else if upData != nil {
						if sm2, okSM2 := upData["summary"].(map[string]any); okSM2 {
							summary = sm2
						}
					}
				}
			}
		}

		if bundle == nil {
			if profMode == "" {
				profMode = "full_companion"
			}
			bundle = map[string]any{
				"schema":             "nyairo.suitcase.bundle.v1",
				"exported_at":        nowUTC.Format(time.RFC3339),
				"profile_mode":       profMode,
				"keep_practice":      keepPrac,
				"local_fallback":     true,
				"character_pack":     map[string]any{"display_name": idView.Name, "pronoun": idView.Pronoun},
				"shared_memories":    []any{},
				"vocabulary_entries": []any{},
				"migrated_skills":    []any{},
				"keepsakes":          []any{},
			}
		}
		if summary == nil {
			summary = map[string]any{
				"exported_at":   nowUTC.Format(time.RFC3339),
				"name":          idView.Name,
				"pronoun":       idView.Pronoun,
				"profile_mode":  bundle["profile_mode"],
				"keep_practice": keepPrac,
			}
		}

		deskIDMeta := map[string]any{
			"name":    idView.Name,
			"pronoun": idView.Pronoun,
			"soul_md": cleanSOUL,
		}
		// 若 bundle 来自 Python 后端（带 bundle_sha256 签名校验），保持原样不往里塞额外键，以免破坏校验和；
		// 桌面侧身份与 SOUL.md 统一写入外层 manifest.json 与独立 SOUL.md 文件。
		if _, hasSHA := bundle["bundle_sha256"]; !hasSHA {
			bundle["desktop_identity"] = deskIDMeta
			if _, hasCP := bundle["character_pack"]; !hasCP {
				bundle["character_pack"] = map[string]any{
					"display_name": idView.Name,
					"pronoun":      idView.Pronoun,
				}
			}
		}

		manifest := map[string]any{
			"schema":           "nyairo.suitcase.archive.v1",
			"desktop_version":  versionLabel,
			"exported_at":      nowUTC.Format(time.RFC3339),
			"profile_mode":     bundle["profile_mode"],
			"keep_practice":    keepPrac,
			"desktop_identity": deskIDMeta,
			"identity": map[string]any{
				"name":    idView.Name,
				"pronoun": idView.Pronoun,
			},
			"summary": summary,
		}

		manifestBytes, _ := json.MarshalIndent(manifest, "", "  ")
		bundleBytes, _ := json.MarshalIndent(bundle, "", "  ")
		readmeTxt := fmt.Sprintf(
			"Nyairo 便携搬家行李箱 (v%s)\n导出时间：%s\n个体称呼：%s（%s）\n\n使用方法：\n打开新设备上的 Nyairo 桌面端 -> 设置 / 搬家恢复 -> 选择本 .nyairo-suitcase.zip 文件即可导入恢复（不含任何 API 密钥或私钥令牌）。\n",
			versionLabel,
			nowUTC.Format(time.RFC3339),
			idView.Name,
			idView.Pronoun,
		)

		var zipBuf bytes.Buffer
		zw := zip.NewWriter(&zipBuf)
		writeZipEntry := func(entryName string, content []byte) error {
			hdr := &zip.FileHeader{
				Name:     entryName,
				Method:   zip.Deflate,
				Modified: nowUTC,
			}
			wEntry, cErr := zw.CreateHeader(hdr)
			if cErr != nil {
				return cErr
			}
			_, wErr := wEntry.Write(content)
			return wErr
		}
		if err := writeZipEntry("manifest.json", append(manifestBytes, '\n')); err != nil {
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "reason": "写入 manifest.json 失败"})
			return
		}
		if err := writeZipEntry("bundle.json", append(bundleBytes, '\n')); err != nil {
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "reason": "写入 bundle.json 失败"})
			return
		}
		if err := writeZipEntry("SOUL.md", []byte(cleanSOUL)); err != nil {
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "reason": "写入 SOUL.md 失败"})
			return
		}
		if err := writeZipEntry("README.txt", []byte(readmeTxt)); err != nil {
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "reason": "写入 README.txt 失败"})
			return
		}
		if err := zw.Close(); err != nil {
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "reason": "生成 ZIP 归档失败"})
			return
		}

		fileName := fmt.Sprintf("nyairo-%s.nyairo-suitcase.zip", nowUTC.Format("20060102-150405"))
		outPath := filepath.Join(backupDir, fileName)
		if _, statErr := os.Lstat(outPath); statErr == nil {
			fileName = fmt.Sprintf("nyairo-%s-%03d.nyairo-suitcase.zip", nowUTC.Format("20060102-150405"), nowUTC.Nanosecond()/1e6)
			outPath = filepath.Join(backupDir, fileName)
		}
		// tmp 文件名带纳秒，避免同秒并发导出时两个请求写同一个 .tmp 造成内容互相覆盖
		tmpPath := fmt.Sprintf("%s.%d.tmp", outPath, nowUTC.Nanosecond())
		if err := os.WriteFile(tmpPath, zipBuf.Bytes(), 0o600); err != nil {
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "reason": "保存搬家包失败：" + shortErr(err)})
			return
		}
		if err := os.Rename(tmpPath, outPath); err != nil {
			_ = os.Remove(tmpPath)
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "reason": "落盘搬家包失败：" + shortErr(err)})
			return
		}
		dlURL := "/api/v07/suitcase?download=" + url.QueryEscape(fileName)
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"file_name":    fileName,
			"filename":     fileName,
			"name":         fileName,
			"download_url": dlURL,
			"size":         int64(zipBuf.Len()),
			"size_bytes":   int64(zipBuf.Len()),
			"summary":      scrubPartnerSubjectPrivacyDeep(summary),
		})
		return

	case "import":
		targetWorldID := ""
		if req.TargetWorldID != nil {
			tw := strings.TrimSpace(*req.TargetWorldID)
			if tw != "" {
				if !reSuitcaseSafeWorldID.MatchString(tw) || strings.Contains(tw, "..") || v05HasPathLeak(tw) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
						"ok":          false,
						"error":       "INVALID_TARGET_WORLD_ID",
						"reason_code": "INVALID_TARGET_WORLD_ID",
						"reason":      "目标世界标识不合法",
					})
					return
				}
				targetWorldID = tw
			}
		}

		importFile := req.FileName
		if strings.TrimSpace(importFile) == "" &&
			strings.TrimSpace(req.Name) == "" &&
			strings.TrimSpace(req.FilenameAlt) == "" &&
			strings.TrimSpace(req.ArchiveBase64) == "" &&
			req.BundleJSON == nil &&
			req.Bundle == nil {
			importFile = findNewestSuitcaseFileReadOnly(backupDir)
		}

		bundle, manifest, soulMD, errCode, errReason := extractSuitcaseInputReadOnly(
			backupDir, importFile, req.Name, req.FilenameAlt, req.ArchiveBase64, req.BundleJSON, req.Bundle,
		)
		if errCode != "" {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": errCode, "reason": errReason})
			return
		}

		if len(bundle) == 0 {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "EMPTY_BUNDLE", "reason": "搬家包内容为空"})
			return
		}

		modelID := d.cfg.ModelID()
		importReceipt := map[string]any{
			"imported_at":     time.Now().UTC().Format(time.RFC3339),
			"target_model_id": modelID,
		}
		if targetWorldID != "" {
			importReceipt["target_world_id"] = targetWorldID
		}
		if req.CrossWorldMove != nil {
			importReceipt["cross_world_move"] = *req.CrossWorldMove
		}
		var upIdentity map[string]any

		if portOpen(d.cfg.DayPort) {
			upPayload := map[string]any{
				"action": "import_suitcase",
				"bundle": bundle,
			}
			if modelID != "" {
				upPayload["target_model_id"] = modelID
			}
			if targetWorldID != "" {
				upPayload["target_world_id"] = targetWorldID
			}
			if req.CrossWorldMove != nil {
				upPayload["cross_world_move"] = *req.CrossWorldMove
			}
			upDoc, upCode, upErr := d.phonePostJSONLarge("/api/phone/v02/runtime-migration", upPayload, 15*time.Second, 24*1024*1024)
			if upErr != nil {
				// 后端在线但导入请求失败（超时/网络错误）时不能无声吞掉：留痕以便前端与诊断分辨
				importReceipt["upstream_error"] = shortErr(upErr)
			}
			if upErr == nil && upDoc != nil && upCode != http.StatusNotFound {
				if okFlag, hasOK := upDoc["ok"].(bool); hasOK && !okFlag {
					statusOut := http.StatusBadRequest
					if upCode >= 400 && upCode < 500 {
						statusOut = upCode
					}
					writePartnerV07JSON(w, statusOut, scrubPartnerSubjectPrivacyDeep(upDoc))
					return
				}
				if okFlag, _ := upDoc["ok"].(bool); okFlag {
					upData, _ := upDoc["data"].(map[string]any)
					if ir, okIR := upDoc["import_receipt"].(map[string]any); okIR {
						importReceipt = ir
					} else if upData != nil {
						if ir2, okIR2 := upData["import_receipt"].(map[string]any); okIR2 {
							importReceipt = ir2
						}
					}
					if targetWorldID != "" && importReceipt["target_world_id"] == nil {
						importReceipt["target_world_id"] = targetWorldID
					}
					if req.CrossWorldMove != nil && importReceipt["cross_world_move"] == nil {
						importReceipt["cross_world_move"] = *req.CrossWorldMove
					}
					if idm, okID := upDoc["identity"].(map[string]any); okID {
						upIdentity = idm
					} else if upData != nil {
						if idm2, okID2 := upData["identity"].(map[string]any); okID2 {
							upIdentity = idm2
						}
					}
				}
			}
		} else {
			importReceipt["local_only"] = true
		}

		// 同步恢复角色包与本地 Identity / SOUL.md（桌面导出的精确名字/代词优先于预设模板名）
		mergedPack := map[string]any{}
		mergeMap := func(src map[string]any) {
			for k, v := range src {
				if v != nil {
					mergedPack[k] = v
				}
			}
		}
		if cp, okCP := bundle["character_pack"].(map[string]any); okCP {
			mergeMap(cp)
		}
		if upIdentity != nil {
			mergeMap(upIdentity)
		}
		if irCP, okIRCP := importReceipt["character_pack"].(map[string]any); okIRCP {
			mergeMap(irCP)
		}
		applyDesktopIDOverride := func(src map[string]any) {
			if src == nil {
				return
			}
			mergeMap(src)
			if nm, okN := src["name"].(string); okN && strings.TrimSpace(nm) != "" {
				mergedPack["name"] = strings.TrimSpace(nm)
				mergedPack["display_name"] = strings.TrimSpace(nm)
			}
			if pr, okP := src["pronoun"].(string); okP && strings.TrimSpace(pr) != "" {
				mergedPack["pronoun"] = strings.TrimSpace(pr)
				mergedPack["pronouns"] = strings.TrimSpace(pr)
			}
		}
		if dID, okD := bundle["desktop_identity"].(map[string]any); okD {
			applyDesktopIDOverride(dID)
			if soulMD == "" {
				if s, okS := dID["soul_md"].(string); okS {
					soulMD = s
				}
			}
		}
		if manifest != nil {
			if mID, okM := manifest["identity"].(map[string]any); okM {
				applyDesktopIDOverride(mID)
			}
			if mdID, okMD := manifest["desktop_identity"].(map[string]any); okMD {
				applyDesktopIDOverride(mdID)
				if soulMD == "" {
					if s, okS := mdID["soul_md"].(string); okS {
						soulMD = s
					}
				}
			}
		}

		idView := d.cfg.ReadIdentityView()
		if len(mergedPack) > 0 {
			if syncedView, sErr := d.cfg.SyncCharacterPackToIdentityAndSOUL(mergedPack); sErr == nil {
				idView = syncedView
			}
		}
		if strings.TrimSpace(soulMD) != "" {
			cleanImportedSOUL := sanitizeSOULForSuitcase(soulMD)
			if !isStockSOUL(cleanImportedSOUL) {
				if wView, wErr := d.cfg.WriteSOUL(cleanImportedSOUL, false); wErr == nil {
					idView = wView
				}
			}
		}
		d.syncWindowTitle(idView.Name)
		if d.sup != nil {
			go d.sup.Reconfigure(d.cfg)
		}
		if portOpen(d.cfg.DayPort) && idView.Name != "" && idView.Name != defaultName {
			_, _, _ = d.phonePostJSON("/api/phone/character/pack", map[string]any{
				"action":       "update_identity",
				"display_name": idView.Name,
				"pronouns":     idView.Pronoun,
			}, 2*time.Second)
		}
		d.notifyModelCarrierCheckAsync(modelID, modelID)

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":             true,
			"import_receipt": scrubPartnerSubjectPrivacyDeep(importReceipt),
			"identity":       idView,
		})
		return

	default:
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_ACTION", "reason": "仅支持 export 或 import 操作"})
	}
}
