package main

// v0.5.1 真实能力桥接：世界与身体、随笔与作品、记忆纠正/停止召回、世界编辑器。
//
// 严格遵循 v0.5.1 的真实性铁律：
//   - 所有世界状态、街区地点、家具、姿态、身体需求、钱包、随笔与作品均来自本地真实的
//     nyairo_day / PhoneHTTPServer / Supply / World-Body owner；绝不伪造或填零。
//   - 严守隐私边界：绝不代理或读取 diary_entry 私密日记正文。
//   - 记忆控制通过 v0.5.1 原生的 ConfiguredBridge + MemoryControlLedger 追加控制记录，
//     保持 M0 append-only 与幂等审计一致。

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var allowedFloorplanSVGTags = map[string]bool{
	"svg": true, "g": true, "path": true, "rect": true, "circle": true,
	"ellipse": true, "line": true, "polyline": true, "polygon": true,
	"text": true, "tspan": true, "defs": true, "lineargradient": true,
	"radialgradient": true, "stop": true, "clippath": true, "pattern": true,
	"title": true, "desc": true,
}

var allowedFloorplanSVGAttrs = map[string]bool{
	"viewbox": true, "xmlns": true, "width": true, "height": true,
	"id": true, "class": true, "x": true, "y": true, "x1": true, "y1": true,
	"x2": true, "y2": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true,
	"d": true, "points": true, "fill": true, "fill-opacity": true, "fill-rule": true,
	"stroke": true, "stroke-width": true, "stroke-opacity": true, "stroke-dasharray": true,
	"stroke-linecap": true, "stroke-linejoin": true, "opacity": true, "transform": true,
	"text-anchor": true, "dominant-baseline": true, "font-size": true, "font-family": true,
	"font-weight": true, "letter-spacing": true, "offset": true, "stop-color": true,
	"stop-opacity": true, "gradientunits": true, "gradienttransform": true,
	"patternunits": true, "clip-path": true, "preserveaspectratio": true,
	"aria-label": true, "role": true,
}

// sanitizeFloorplanSVG 解析并重构 SVG，严禁 DOCTYPE/ENTITY、<script>/<foreignObject>、
// on* 事件属性及外部/javascript:/data: URL，防止导入第三方世界包时触发 WebView2 XSS。
func sanitizeFloorplanSVG(raw string) string {
	lowCheck := strings.ToLower(raw)
	if strings.Contains(lowCheck, "<!doctype") || strings.Contains(lowCheck, "<!entity") {
		return ""
	}
	dec := xml.NewDecoder(strings.NewReader(raw))
	dec.Strict = true
	dec.Entity = map[string]string{}

	var buf bytes.Buffer
	enc := xml.NewEncoder(&buf)
	skipDepth := 0
	sawRoot := false

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ""
		}
		switch t := tok.(type) {
		case xml.Directive, xml.ProcInst, xml.Comment:
			continue
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			tagLow := strings.ToLower(t.Name.Local)
			if !sawRoot {
				if tagLow != "svg" {
					return ""
				}
				sawRoot = true
			}
			if !allowedFloorplanSVGTags[tagLow] {
				skipDepth = 1
				continue
			}
			var cleanAttrs []xml.Attr
			hasClass := false
			for _, a := range t.Attr {
				ak := strings.ToLower(a.Name.Local)
				if a.Name.Space != "" && strings.ToLower(a.Name.Space) != "xmlns" && ak != "xmlns" {
					continue
				}
				if strings.HasPrefix(ak, "on") {
					continue
				}
				if !allowedFloorplanSVGAttrs[ak] && !strings.HasPrefix(ak, "data-") {
					continue
				}
				valLow := strings.ToLower(strings.TrimSpace(a.Value))
				if strings.Contains(valLow, "javascript:") || strings.Contains(valLow, "vbscript:") ||
					strings.Contains(valLow, "data:") || strings.Contains(valLow, "http:") || strings.Contains(valLow, "https:") {
					continue
				}
				if (ak == "fill" || ak == "stroke" || ak == "clip-path") && strings.Contains(valLow, "url(") && !strings.HasPrefix(valLow, "url(#") {
					continue
				}
				if tagLow == "svg" && ak == "class" {
					hasClass = true
					a.Value = "indoor-svg"
				}
				cleanAttrs = append(cleanAttrs, xml.Attr{Name: xml.Name{Local: a.Name.Local}, Value: a.Value})
			}
			if tagLow == "svg" && !hasClass {
				cleanAttrs = append(cleanAttrs, xml.Attr{Name: xml.Name{Local: "class"}, Value: "indoor-svg"})
			}
			if err := enc.EncodeToken(xml.StartElement{Name: xml.Name{Local: t.Name.Local}, Attr: cleanAttrs}); err != nil {
				return ""
			}
		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if err := enc.EncodeToken(xml.EndElement{Name: xml.Name{Local: t.Name.Local}}); err != nil {
				return ""
			}
		case xml.CharData:
			if skipDepth > 0 {
				continue
			}
			if err := enc.EncodeToken(t); err != nil {
				return ""
			}
		}
	}
	if !sawRoot {
		return ""
	}
	if err := enc.Flush(); err != nil {
		return ""
	}
	return buf.String()
}

var (
	worldPkgMu    sync.Mutex
	worldPkgRoot  string
	worldPkgStamp string
	worldPkgData  map[string]any
	rePreviewCard = regexp.MustCompile(`<h2>([^<]+)<span[^>]*>[^<]*</span></h2>(<svg viewBox="0 0 100 100"[\s\S]*?</svg>)`)
	reSvgStyle    = regexp.MustCompile(`\s+style="[^"]*"`)
)

func invalidateWorldPackageCache() {
	worldPkgMu.Lock()
	worldPkgRoot = ""
	worldPkgStamp = ""
	worldPkgData = nil
	worldPkgMu.Unlock()
}

func computeWorldPackageStamp(pkgDir string) string {
	files := []string{
		"world.json", "topology.json", "rules.json", "content.json",
		"npcs.json", "ambient.json", "objects.json", "scene.json", "preview.html",
	}
	var b strings.Builder
	anyFound := false
	for _, name := range files {
		st, err := os.Stat(filepath.Join(pkgDir, name))
		if err == nil && st != nil {
			anyFound = true
			fmt.Fprintf(&b, "%s:%d:%d;", name, st.ModTime().UnixNano(), st.Size())
		} else {
			fmt.Fprintf(&b, "%s:-;", name)
		}
	}
	if !anyFound {
		return ""
	}
	return b.String()
}

func isPathWithinBase(target, base string) bool {
	if strings.TrimSpace(target) == "" || strings.TrimSpace(base) == "" {
		return false
	}
	cleanTarget := filepath.Clean(target)
	cleanBase := filepath.Clean(base)
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil {
		return false
	}
	rel = filepath.Clean(rel)
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func hasPathTraversalSegment(raw string) bool {
	for _, seg := range strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isRealWorldPackageDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if lst, err := os.Lstat(dir); err == nil && lst != nil && lst.Mode()&os.ModeSymlink != 0 {
		return false
	}
	st, err := os.Stat(dir)
	if err != nil || st == nil || !st.IsDir() {
		return false
	}
	for _, marker := range []string{"topology.json", "world.json"} {
		mst, merr := os.Stat(filepath.Join(dir, marker))
		if merr == nil && mst != nil && !mst.IsDir() {
			return true
		}
	}
	return false
}

func extractInstanceWorldPackageRawPaths(instFile string) []string {
	var doc map[string]any
	if err := readJSONFile(instFile, &doc); err != nil || doc == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	addStr := func(raw string) {
		s := strings.TrimSpace(raw)
		if s == "" || strings.ContainsAny(s, "\x00\r\n") || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, key := range []string{"world_package_dir", "world_package"} {
		val, exists := doc[key]
		if !exists || val == nil {
			continue
		}
		switch typed := val.(type) {
		case string:
			addStr(typed)
		case map[string]any:
			for _, subKey := range []string{"world_package_dir", "package_dir", "path", "dir", "root"} {
				if s, ok := typed[subKey].(string); ok {
					addStr(s)
				}
			}
		}
	}
	return out
}

// resolveWorldPackageDir 按优先级解析世界静态包目录：
//  1. <DayRoot>/instance.json 与 <DayRoot>/one-day/instance.json 中的 world_package / world_package_dir（校验安全路径与真实包结构）
//  2. <DayRoot>/one-day/world-package（nyairo_day.py init 默认写入位置）
//  3. <DayRoot>/world-package（旧版兼容位置）
//  4. <DayRoot>/one-day/world-home/world-package（额外回退位置）
func resolveWorldPackageDir(cfg Config) string {
	dayRoot := strings.TrimSpace(cfg.DayRoot)
	if dayRoot == "" {
		return ""
	}
	p := cfg.Paths()
	dayRootIsWin := filepath.VolumeName(dayRoot) != ""
	dayRootUNC := p.unc(dayRoot)
	joinDay := func(rel string) string {
		if dayRootIsWin {
			return filepath.Join(dayRootUNC, filepath.FromSlash(rel))
		}
		return p.unc(strings.TrimRight(dayRoot, "/") + "/" + strings.TrimLeft(rel, "/"))
	}

	// 1) instance.json 与 one-day/instance.json 中的显式配置
	type instSpec struct {
		filePath string
		baseDir  string
	}
	instSpecs := []instSpec{
		{filePath: joinDay("instance.json"), baseDir: dayRootUNC},
		{filePath: joinDay("one-day/instance.json"), baseDir: joinDay("one-day")},
	}
	for _, spec := range instSpecs {
		for _, raw := range extractInstanceWorldPackageRawPaths(spec.filePath) {
			if hasPathTraversalSegment(raw) {
				continue
			}
			var candidates []string
			if filepath.VolumeName(raw) != "" {
				candidates = append(candidates, filepath.Clean(raw))
			} else if strings.HasPrefix(raw, "/") {
				if !dayRootIsWin {
					candidates = append(candidates, p.unc(raw))
				}
			} else {
				relFromDay := joinDay(raw)
				if isPathWithinBase(relFromDay, dayRootUNC) {
					candidates = append(candidates, relFromDay)
				}
				if spec.baseDir != dayRootUNC {
					relFromInst := filepath.Join(spec.baseDir, filepath.FromSlash(raw))
					if isPathWithinBase(relFromInst, dayRootUNC) {
						candidates = append(candidates, relFromInst)
					}
				}
			}
			for _, cand := range candidates {
				if isRealWorldPackageDir(cand) {
					return cand
				}
			}
		}
	}

	// 2) nyairo_day.py init 默认路径 -> 3) 旧版路径 -> 4) world-home 回退路径
	for _, rel := range []string{
		"one-day/world-package",
		"world-package",
		"one-day/world-home/world-package",
	} {
		cand := joinDay(rel)
		if isRealWorldPackageDir(cand) {
			return cand
		}
	}
	return joinDay("world-package")
}

func loadWorldPackageBundle(cfg Config) map[string]any {
	pkgDir := resolveWorldPackageDir(cfg)
	stamp := computeWorldPackageStamp(pkgDir)

	worldPkgMu.Lock()
	if worldPkgData != nil && worldPkgRoot == pkgDir && worldPkgStamp == stamp && stamp != "" {
		cached := worldPkgData
		worldPkgMu.Unlock()
		return cached
	}
	worldPkgMu.Unlock()

	readObj := func(name string) map[string]any {
		m := map[string]any{}
		_ = readJSONFile(filepath.Join(pkgDir, name), &m)
		return m
	}

	worldDoc := readObj("world.json")
	topoDoc := readObj("topology.json")
	rulesDoc := readObj("rules.json")
	contentDoc := readObj("content.json")
	npcsDoc := readObj("npcs.json")
	ambientDoc := readObj("ambient.json")
	objectsDoc := readObj("objects.json")
	sceneDoc := readObj("scene.json")

	nameToID := map[string]string{}
	if locs, ok := topoDoc["locations"].([]any); ok {
		for _, item := range locs {
			if lm, ok := item.(map[string]any); ok {
				id, _ := lm["location_id"].(string)
				nm, _ := lm["name"].(string)
				if id != "" && nm != "" {
					nameToID[strings.TrimSpace(nm)] = id
				}
			}
		}
	}

	floorplans := map[string]string{}
	if rawHTML, err := os.ReadFile(filepath.Join(pkgDir, "preview.html")); err == nil {
		matches := rePreviewCard.FindAllStringSubmatch(string(rawHTML), -1)
		for _, m := range matches {
			if len(m) < 3 {
				continue
			}
			nm := strings.TrimSpace(m[1])
			svg := sanitizeFloorplanSVG(reSvgStyle.ReplaceAllString(m[2], ` class="indoor-svg"`))
			if svg == "" {
				continue
			}
			floorplans[nm] = svg
			if id, ok := nameToID[nm]; ok && id != "" {
				floorplans[id] = svg
			}
		}
	}

	navMap, _ := sceneDoc["navigation"].(map[string]any)
	if navMap == nil {
		navMap = map[string]any{}
	}

	bundle := map[string]any{
		"ok":         len(topoDoc) > 0,
		"world":      worldDoc,
		"topology":   topoDoc,
		"rules":      rulesDoc,
		"content":    contentDoc,
		"npcs":       npcsDoc["npcs"],
		"ambient":    ambientDoc["templates"],
		"objects":    objectsDoc["objects"],
		"navigation": navMap,
		"floorplans": floorplans,
	}

	worldPkgMu.Lock()
	worldPkgRoot = pkgDir
	worldPkgStamp = stamp
	worldPkgData = bundle
	worldPkgMu.Unlock()
	return bundle
}

type dayInstanceMeta struct {
	ArtifactGrantID string `json:"artifact_grant_id"`
	ProfileHome     string `json:"profile_home"`
	Root            string `json:"root"`
	Subject         string `json:"subject"`
	SupplySocket    string `json:"supply_socket"`
	WorldBodySocket string `json:"world_body_socket"`
	WorldID         string `json:"world_id"`
	WorldPackage    string `json:"world_package"`
}

func v05Available(cfg Config) bool {
	if cfg.DayRoot == "" || cfg.DayPort <= 0 {
		return false
	}
	scriptUNC := cfg.Paths().unc(cfg.Root + "/scripts/nyairo_day.py")
	_, err := os.Stat(scriptUNC)
	return err == nil
}

func mintOpKey(prefix string) string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixMilli(), hex.EncodeToString(b))
}

func copyFileIfChanged(src, dst string, mode os.FileMode) error {
	sb, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if db, err := os.ReadFile(dst); err == nil && bytes.Equal(sb, db) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, sb, mode); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// runV05Python 执行 day/编辑器辅助脚本。
// WSL 模式保持原来的 bash 命令；原生模式直接用后端解释器 + argv，不经任何 shell。
func runV05Python(cfg Config, script string, args []string, timeout time.Duration, noProxy bool) (string, error) {
	if cfg.isNative() {
		extra := map[string]string{}
		if noProxy {
			extra["NO_PROXY"] = "127.0.0.1,localhost,::1"
			extra["no_proxy"] = "127.0.0.1,localhost,::1"
		}
		full := append([]string{script}, args...)
		return runNativePython(cfg, full, timeout, extra)
	}
	var b strings.Builder
	if noProxy {
		b.WriteString("NO_PROXY=127.0.0.1,localhost,::1 no_proxy=127.0.0.1,localhost,::1 ")
	}
	b.WriteString("PYTHONPATH=" + shellQuote(cfg.Root) + " " +
		shellQuote(cfg.Root+"/vendor/hermes/.venv/bin/python") + " " + shellQuote(script))
	for _, a := range args {
		b.WriteString(" " + shellQuote(a))
	}
	return runBash(cfg.Distro, b.String(), timeout)
}

// runV05PythonBounded 是原生 Day 启动用的有界调用：超时/中止时连子进程树一起
// 收掉。WSL 分支保持原样（bash 命令本身由 runBash 的 timeout 约束）。
func runV05PythonBounded(cfg Config, script string, args []string, timeout time.Duration,
	noProxy bool, abort func() bool) (string, error) {
	if cfg.isNative() {
		extra := map[string]string{}
		if noProxy {
			extra["NO_PROXY"] = "127.0.0.1,localhost,::1"
			extra["no_proxy"] = "127.0.0.1,localhost,::1"
		}
		return runNativePythonBounded(cfg, append([]string{script}, args...), timeout, extra, abort)
	}
	return runV05Python(cfg, script, args, timeout, noProxy)
}

// 原生 Day 启动预算与核心自己的内部调用对齐，而不是比它更短：
//
//	· 首次 prepare 会同步起 Supply（core 的 CHILD_READY_TIMEOUT = 60s），
//	  再准备 World/Body，最后 start 还要等 serve 的 READY_TIMEOUT_SECONDS = 90s；
//	· 已有实例只走同一条 90s seek-ready，不动世界/身体数据。
//
// 两者都是有界上限：正常机器在 start 返回时立即继续，关窗时 abort 每 200ms 生效。
const (
	nativeDayFirstStartTimeout = 5 * time.Minute
	nativeDayRestartTimeout    = 2 * time.Minute
)

func nativeDayStartTimeout(firstStart bool) time.Duration {
	if firstStart {
		return nativeDayFirstStartTimeout
	}
	return nativeDayRestartTimeout
}

// v05SkipLegacyInit 报告是否跳过独立的 init 子命令。原生 Windows 上核心的
// `init` 仍只认 POSIX（会直接返回 PLATFORM_UNSUPPORTED）；而 `start` 自身的
// _ensure_instance 会在根不存在时幂等地准备同一实例，所以创建交给 start。
func v05SkipLegacyInit(cfg Config) bool { return cfg.isNative() }

// v05DayStartArgs 组装 start 的 argv。原生模式首次启动（instMissing）时，
// 把被跳过的 init 原本负责的创建选项一并交给 start。
func v05DayStartArgs(cfg Config, instMissing bool) []string {
	args := []string{
		"start", "--root", cfg.DayRoot, "--port", itoa(cfg.DayPort),
		"--room-living", "--world-actions", "--ambient-events", "--json",
	}
	if instMissing && cfg.isNative() {
		args = append(args, "--world-package", "nagiura", "--lived-needs")
	}
	return args
}

// ensureV05Runtime 在启动 hermes gateway 之前，确保：
//  1. <profile>/plugins/chiyo 已同步为 v0.5.1 插件（首次保留 .bak-rc1 备份）
//  2. <day_root> 已初始化并拉起 nyairo_day（世界与身体 + Supply + 伴侣本地端）
//  3. <profile>/chiyo/config.json 已写入真实的 world_body_socket / life_supply_socket / phone 桥接
func ensureV05Runtime(cfg Config, logf func(string, ...any)) {
	ensureV05RuntimeCtx(cfg, logf, nil)
}

// ensureV05RuntimeCtx 在 ensureV05Runtime 基础上接受一个 abort 判定。主管在退出
// 途中调用时，原生的 Day start 会在拿到生命周期锁后重新检查：关窗发生在启动
// 之前就不起，发生在启动途中就让 stop 等这次 start 落定。
func ensureV05RuntimeCtx(cfg Config, logf func(string, ...any), abort func() bool) {
	if !v05Available(cfg) {
		return
	}
	p := cfg.Paths()
	profUNC := p.uncProfile()

	// 1) 备份并同步 chiyo 插件到 v0.5.1
	chiyoCfgPath := filepath.Join(profUNC, "chiyo", "config.json")
	bakCfgPath := chiyoCfgPath + ".bak-rc1"
	if _, err := os.Stat(bakCfgPath); os.IsNotExist(err) {
		if b, err := os.ReadFile(chiyoCfgPath); err == nil {
			_ = os.WriteFile(bakCfgPath, b, 0o600)
		}
	}

	for _, name := range []string{"__init__.py", "plugin.yaml"} {
		src := p.unc(cfg.Root + "/plugins/chiyo/" + name)
		dst := filepath.Join(profUNC, "plugins", "chiyo", name)
		bak := dst + ".bak-rc1"
		if _, err := os.Stat(bak); os.IsNotExist(err) {
			if b, err := os.ReadFile(dst); err == nil {
				_ = os.WriteFile(bak, b, 0o600)
			}
		}
		if err := copyFileIfChanged(src, dst, 0o644); err != nil && logf != nil {
			logf("v05 sync plugin %s: %v", name, err)
		}
	}

	// 2) 确保 day 实例已初始化并运行
	dayScript := cfg.Root + "/scripts/nyairo_day.py"
	instUNC := p.unc(cfg.DayRoot + "/instance.json")

	instMissing := false
	if _, err := os.Stat(instUNC); os.IsNotExist(err) {
		instMissing = true
	}
	if instMissing && v05SkipLegacyInit(cfg) {
		if logf != nil {
			logf("v05 day native: skip init, start prepares %s", cfg.DayRoot)
		}
	} else if instMissing {
		initArgs := []string{"init", "--root", cfg.DayRoot, "--world-package", "nagiura", "--lived-needs", "--json"}
		if out, err := runV05Python(cfg, dayScript, initArgs, 45*time.Second, false); err != nil {
			if logf != nil {
				logf("v05 day init failed: %s (%s)", shortErr(err), truncate(strings.ReplaceAll(out, "\x00", ""), 200))
			}
			return
		} else if logf != nil {
			logf("v05 day initialized at %s", cfg.DayRoot)
		}
	}

	needStart := !portOpen(cfg.DayPort)
	if !needStart {
		var probe dayInstanceMeta
		if readJSONFile(instUNC, &probe) == nil {
			if probe.SupplySocket == "" || probe.WorldBodySocket == "" {
				needStart = true
			} else {
				if _, err := os.Stat(p.unc(probe.SupplySocket)); err != nil {
					needStart = true
				}
				if _, err := os.Stat(p.unc(probe.WorldBodySocket)); err != nil {
					needStart = true
				}
			}
		}
		var runDoc map[string]any
		if !needStart && readJSONFile(p.unc(cfg.DayRoot+"/run/nyairo-day.json"), &runDoc) == nil {
			if amb, _ := runDoc["ambient_events"].(bool); !amb {
				stopV05Runtime(cfg, logf)
				needStart = true
			}
		}
	}

	if needStart {
		startArgs := v05DayStartArgs(cfg, instMissing)
		if cfg.isNative() {
			// 原生 Day 会 detach 出 serve 子进程；start 与退出时的 stop 共用一把锁，
			// 保证关窗不会抢在 ready 身份落盘前被 STOP_REFUSED 拒掉。
			ensureNativeDayStart(cfg, logf, abort, dayScript, startArgs, instMissing)
		} else {
			out, err := runV05Python(cfg, dayScript, startArgs, 45*time.Second, true)
			if err != nil {
				if logf != nil {
					logf("v05 day start warning: %s (%s)", shortErr(err), truncate(strings.ReplaceAll(out, "\x00", ""), 240))
				}
			} else {
				for i := 0; i < 14 && !portOpen(cfg.DayPort); i++ {
					time.Sleep(250 * time.Millisecond)
				}
				if logf != nil {
					logf("v05 day started on 127.0.0.1:%d", cfg.DayPort)
				}
			}
		}
	}

	// 3) 读取最新的 instance.json 并合并进 <profile>/chiyo/config.json
	var inst dayInstanceMeta
	if err := readJSONFile(instUNC, &inst); err != nil {
		if logf != nil {
			logf("v05 read instance.json: %v", err)
		}
		return
	}

	raw := map[string]any{}
	if b, err := os.ReadFile(chiyoCfgPath); err == nil {
		_ = json.Unmarshal(b, &raw)
	}
	if raw == nil {
		raw = map[string]any{}
	}
	if _, ok := raw["owner"]; !ok {
		raw["owner"] = "local-owner"
	}
	lifeOn := true
	if v, ok := raw["life"].(bool); ok {
		lifeOn = v
	} else {
		raw["life"] = true
	}
	if _, ok := raw["memory"]; !ok {
		raw["memory"] = true
	}
	if _, ok := raw["memory_tool_policy"]; !ok {
		raw["memory_tool_policy"] = "restricted"
	}

	if inst.WorldBodySocket != "" {
		raw["world_body_socket"] = inst.WorldBodySocket
	}
	subj := inst.Subject
	if subj == "" {
		subj = "chiyo"
	}
	raw["life_supply_subject"] = subj
	if inst.ArtifactGrantID != "" {
		raw["life_supply_artifact_grant"] = inst.ArtifactGrantID
	}
	if lifeOn && inst.SupplySocket != "" {
		raw["life_supply_socket"] = inst.SupplySocket
	} else if !lifeOn {
		delete(raw, "life_supply_socket")
	}

	profHome := inst.ProfileHome
	if profHome == "" {
		profHome = cfg.DayRoot
	}
	privArtifacts := true
	if prevPhone, ok := raw["phone"].(map[string]any); ok {
		if pa, ok := prevPhone["private_artifacts"].(bool); ok {
			privArtifacts = pa
		}
	}
	raw["phone"] = map[string]any{
		"enabled":           true,
		"write_enabled":     true,
		"private_artifacts": privArtifacts,
		"base_url":          fmt.Sprintf("http://127.0.0.1:%d", cfg.DayPort),
		"day_root":          cfg.DayRoot,
		"profile_home":      profHome,
		"capability_file":   cfg.DayRoot + "/run/phone-capability.json",
	}

	if out, err := json.MarshalIndent(raw, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(chiyoCfgPath), 0o700)
		tmp := chiyoCfgPath + ".tmp"
		if os.WriteFile(tmp, out, 0o600) == nil {
			if os.Rename(tmp, chiyoCfgPath) != nil {
				_ = os.WriteFile(chiyoCfgPath, out, 0o600)
				_ = os.Remove(tmp)
			}
		}
	}

	// 4) 若 <profile>/config.yaml 曾显式写入 platform_toolsets / disabled_toolsets，确保全渠道补齐 chiyo_world
	if cfgYAML, err := os.ReadFile(filepath.Join(profUNC, "config.yaml")); err == nil {
		if bytes.Contains(cfgYAML, []byte("platform_toolsets")) || bytes.Contains(cfgYAML, []byte("disabled_toolsets")) {
			fixScript := cfg.Root + "/scripts/fix_platform_world_move.py"
			if _, stErr := os.Stat(p.unc(fixScript)); stErr == nil {
				fixArgs := []string{"--root", cfg.Root, "--profile", cfg.Profile, "--apply", "--json"}
				if _, fixErr := runV05Python(cfg, fixScript, fixArgs, 15*time.Second, false); fixErr != nil && logf != nil {
					logf("v05 fix_platform_world_move warning: %s", shortErr(fixErr))
				}
			}
		}
	}

	// 5) 若 DayPort 已就绪且 Python 侧角色包仍为默认未配置态（revision == 0），推送本地 Identity（update_identity）消除首启漂移
	if cfg.DayPort > 0 && portOpen(cfg.DayPort) {
		id := cfg.ReadIdentity()
		_, idFileErr := os.Stat(cfg.identityPath())
		if idFileErr == nil || (id.Name != "" && id.Name != defaultName) || (id.Pronoun != "" && id.Pronoun != "TA") {
			tmpDesk := &Desktop{cfg: cfg}
			if cpDoc, cpCode, cpErr := tmpDesk.phoneGetJSON("/api/phone/character/pack", 2500*time.Millisecond); cpErr == nil && cpCode == http.StatusOK && cpDoc != nil {
				dMap, _ := cpDoc["data"].(map[string]any)
				if dMap == nil {
					dMap = cpDoc
				}
				rev, hasRev := asInt64Value(dMap["revision"])
				if !hasRev {
					rev = 0
				}
				if rev == 0 {
					_, _, _ = tmpDesk.phonePostJSON("/api/phone/character/pack", map[string]any{
						"action":       "update_identity",
						"display_name": id.Name,
						"pronouns":     id.Pronoun,
					}, 3*time.Second)
				}
			}
		}
	}
}

// ensureNativeDayStart 在原生模式下启动 Day。整段持 nativeDayMu，使并发的退出
// stop 只能等这次 start 落定后再按核心的 record+ready 身份停止，而不会在
// “端口刚监听、ready 还没写盘”的窗口里被拒绝。
func ensureNativeDayStart(cfg Config, logf func(string, ...any), abort func() bool,
	dayScript string, startArgs []string, firstStart bool) {
	nativeDayMu.Lock()
	defer nativeDayMu.Unlock()

	if abort != nil && abort() {
		if logf != nil {
			logf("v05 day start skipped: shutdown in progress")
		}
		return
	}

	// 核心 start 在发现已有同一代服务时只返回 already running，不会再写新身份。
	// 先记下启动前的活身份，避免把外部入口已有的同根 Day 误认成己方。
	pre, preOK := nativeDayLiveIdentity(cfg)

	// 首次 prepare 与后续 seek-ready 用同一个有界上限，但首次要覆盖核心自己的
	// Supply CHILD_READY_TIMEOUT(60s) + serve READY_TIMEOUT_SECONDS(90s) 和
	// World/Body 准备；旧版固定 45s 在慢盘/TCG 上会抢先把 start 杀掉。
	timeout := nativeDayStartTimeout(firstStart)
	if logf != nil {
		phase := "existing"
		if firstStart {
			phase = "first prepare"
		}
		logf("v05 day native: %s start (bounded wait %s)", phase, timeout)
	}
	out, err := runV05PythonBounded(cfg, dayScript, startArgs, timeout, true, abort)
	if err != nil {
		if logf != nil {
			logf("v05 day start warning: %s (%s)", shortErr(err), truncate(strings.ReplaceAll(out, "\x00", ""), 240))
		}
		// 有界调用在超时/关窗时会终结这次 start 的整棵进程树（含已 detach 的
		// Supply/serve），所以正常不会留孤儿。若仍有 serve 在 taskkill 之后存活，
		// 按同一代身份认领，退出时仍可停止；启动前外部入口拥有的同根服务不动。
		switch shortErr(err) {
		case "ABORTED":
			if logf != nil {
				logf("v05 day start aborted by shutdown; start process tree terminated")
			}
		case "TIMEOUT":
			if logf != nil {
				logf("v05 day start exceeded %s; start process tree terminated", timeout)
			}
		}
		if cur, ok := nativeDayLiveIdentity(cfg); ok && !(preOK && nativeSameDayGeneration(pre, cur)) {
			markNativeDayOwned(cfg)
			if logf != nil {
				logf("v05 day start did not return cleanly; adopted live serve record")
			}
		} else if nativeDayRecordAlive(cfg) && !preOK {
			markNativeDayOwned(cfg)
			if logf != nil {
				logf("v05 day start did not return cleanly; adopted live serve record")
			}
		}
		return
	}

	if !waitNativeDayReady(cfg.DayRoot, 5*time.Second) && logf != nil {
		logf("v05 day start returned but ready identity not confirmed yet")
	}
	if cur, ok := nativeDayLiveIdentity(cfg); preOK && ok && nativeSameDayGeneration(pre, cur) {
		// 启动前后是同一代活服务：它是外部入口的，本进程不认领，退出时也不动它。
		if logf != nil {
			logf("v05 day already running under another entry; leaving it untouched")
		}
		return
	}

	// 本进程确实发起了这次 start：从此刻起由本进程负责退出时停止它。
	markNativeDayOwned(cfg)
	for i := 0; i < 14 && !portOpen(cfg.DayPort); i++ {
		time.Sleep(250 * time.Millisecond)
	}
	if logf != nil {
		logf("v05 day started on 127.0.0.1:%d", cfg.DayPort)
	}
}

// stopV05Runtime 干净停止 nyairo_day 与世界编辑器进程，退出不留孤儿。
func stopV05Runtime(cfg Config, logf func(string, ...any)) {
	if cfg.isNative() {
		nativeDayMu.Lock()
		defer nativeDayMu.Unlock()
		stopNativeDayLocked(cfg, logf)
		return
	}
	if cfg.Distro == "" {
		return
	}
	pyBin := cfg.Root + "/vendor/hermes/.venv/bin/python"
	dayScript := cfg.Root + "/scripts/nyairo_day.py"
	edPattern := "components/world-editor/server.py"
	if cfg.EditorPort > 0 {
		edPattern = fmt.Sprintf("components/world-editor/server.py --port %d", cfg.EditorPort)
	}
	stopCmd := fmt.Sprintf(
		"PYTHONPATH=%s %s %s stop --root %s >/dev/null 2>&1 || true; "+
			"pkill -TERM -f %s 2>/dev/null || true",
		shellQuote(cfg.Root), shellQuote(pyBin), shellQuote(dayScript), shellQuote(cfg.DayRoot), shellQuote(edPattern))
	if _, err := runBash(cfg.Distro, stopCmd, 20*time.Second); err != nil && logf != nil {
		logf("v05 stop warning: %s", shortErr(err))
	}
	if cfg.DayPort > 0 {
		for i := 0; i < 12 && portOpen(cfg.DayPort); i++ {
			time.Sleep(250 * time.Millisecond)
		}
	}
}

// stopNativeDayLocked 调用方必须持有 nativeDayMu。只停止本进程发起过 start 的
// Day；启动前就由外部拥有的同根服务保持原样（不按端口/名字猜测、不误杀）。
func stopNativeDayLocked(cfg Config, logf func(string, ...any)) {
	if !nativeDayOwnedFor(cfg) {
		if logf != nil {
			logf("v05 stop: day not started by this entry; leaving it untouched")
		}
		return
	}
	dayScript := cfg.Root + "/scripts/nyairo_day.py"
	if _, err := os.Stat(dayScript); err == nil {
		// 用核心既有的 record(pid, stop_nonce) + ready(pid, nonce) 身份：
		// 等这一代 ready 落盘后再请求停止，避免“刚监听就关”被 STOP_REFUSED。
		waitNativeDayReady(cfg.DayRoot, 5*time.Second)
		if _, err := runNativePython(cfg, []string{dayScript, "stop", "--root", cfg.DayRoot}, 20*time.Second, nil); err != nil {
			if logf != nil {
				logf("v05 stop warning: %s", shortErr(err))
			}
		} else {
			clearNativeDayOwned()
		}
	}
	if cfg.DayPort > 0 {
		for i := 0; i < 12 && portOpen(cfg.DayPort); i++ {
			time.Sleep(250 * time.Millisecond)
		}
	}
}

// daySvcStatus 返回 nyairo_day 服务的实时状态供主管快照展示。
func daySvcStatus(cfg Config) SvcStatus {
	st := SvcStatus{Name: "day", Status: "stopped"}
	if cfg.DayPort <= 0 {
		return st
	}
	if portOpen(cfg.DayPort) {
		st.Status = "ready"
	}
	return st
}

// ── Phone HTTP 客户端（遵守 loopback Host + X-CSRF-Token 契约）──

// handleBodyHealth 把本地日服务的健康档位与精力范围原样转给前端。
// 只读：不写盘、不触发任何动作；连不上时如实说不可用，不编一个“健康”。
func (d *Desktop) handleBodyHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	doc, _, err := d.phoneGetJSON("/api/phone/body/health", 1800*time.Millisecond)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        false,
			"available": false,
			"error":     err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (d *Desktop) phoneBaseURL() string {
	port := d.cfg.DayPort
	if port <= 0 {
		port = 3831
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func (d *Desktop) phoneGetRaw(path string, timeout time.Duration) ([]byte, string, int, error) {
	u := d.phoneBaseURL() + path
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, "", 0, err
	}
	req.Host = fmt.Sprintf("127.0.0.1:%d", d.cfg.DayPort)
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		return nil, "", 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, resp.Header.Get("Content-Type"), resp.StatusCode, err
	}
	return b, resp.Header.Get("Content-Type"), resp.StatusCode, nil
}

func (d *Desktop) phoneGetJSON(path string, timeout time.Duration) (map[string]any, int, error) {
	u := d.phoneBaseURL() + path
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Host = fmt.Sprintf("127.0.0.1:%d", d.cfg.DayPort)
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, resp.StatusCode, err
	}
	return doc, resp.StatusCode, nil
}

func (d *Desktop) invalidatePhoneCSRF() {
	d.phoneCSRFMu.Lock()
	d.phoneCSRFVal = ""
	d.phoneCSRFPort = 0
	d.phoneCSRFMu.Unlock()
}

func (d *Desktop) phoneCSRF(forceRefresh bool) (string, error) {
	port := d.cfg.DayPort
	if port <= 0 {
		port = 3831
	}
	if !forceRefresh {
		d.phoneCSRFMu.Lock()
		cached := d.phoneCSRFVal
		cachedPort := d.phoneCSRFPort
		d.phoneCSRFMu.Unlock()
		if cached != "" && cachedPort == port {
			return cached, nil
		}
	}
	doc, _, err := d.phoneGetJSON("/api/phone/state", 4*time.Second)
	if err != nil {
		return "", err
	}
	if tok, ok := doc["csrf_token"].(string); ok && tok != "" {
		d.phoneCSRFMu.Lock()
		d.phoneCSRFVal = tok
		d.phoneCSRFPort = port
		d.phoneCSRFMu.Unlock()
		return tok, nil
	}
	return "", errors.New("未获取到 CSRF 令牌")
}

func (d *Desktop) phonePostJSON(path string, payload map[string]any, timeout time.Duration) (map[string]any, int, error) {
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
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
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

func openBrowserURL(rawURL string) error {
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", rawURL)
	hideWindow(cmd)
	return cmd.Start()
}

const v05MemoryControlScript = `
import base64, hashlib, json, os, sys, uuid
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
prof = Path(str(_IN.get("prof") or ""))
owner = str(_IN.get("owner") or "local-owner")
act = str(_IN.get("act") or "")
eid = str(_IN.get("eid") or "")
new_txt = str(_IN.get("txt") or "")

for p in [root / "vendor/hermes", root / "components/native", root / "components/native/src", root / "components/native/adapters"]:
    sys.path.insert(0, str(p))

state = prof / "chiyo/state"
cfg_dir = state / "config"
mem_dir = state / "memory"
ctrl_db = state / "memory-controls.sqlite"
ev_db = mem_dir / "evidence.sqlite"

env = dict(os.environ)
env.update({
    "CHIYO_IDENTITY_ENV": str(cfg_dir / "identity.env"),
    "CHIYO_PARTICIPANTS_FILE": str(cfg_dir / "participants.json"),
    "CHIYO_M3_CONFIG": str(cfg_dir / "m3.json"),
    "CHIYO_NATIVE_MEMORY_RUNTIME_ROOT": str(root / "components/native"),
    "CHIYO_NATIVE_MEMORY_CONTEXT_CONFIG": str(cfg_dir / "memory-wiring.json"),
    "CHIYO_NATIVE_MEMORY_OWNER_USER_IDS": owner,
    "CHIYO_ORIGINAL_M0_DB": str(ev_db),
    "CHIYO_MEMORY_CONTROL_DB": str(ctrl_db),
})

try:
    import m37_m0_bridge as bridge
    from memory_control import MemoryControlLedger
    from telegram_adapter import utc_now

    b = bridge.ConfiguredBridge(env)
    binding = b.load_binding()
    cmd_text = ("/memory delete " + eid) if act == "delete" else ("/memory correct " + eid + " " + new_txt)
    turn = uuid.uuid4().hex
    ref = "telegram:" + owner + ":" + str(int(turn[:15], 16))
    receipt = b.write_user_event(
        conversation_id=binding["conversation_id"],
        user_text=cmd_text,
        source_ref=ref,
        turn_id=turn,
        occurred_at=utc_now(),
        source_kind="hermes_personal_input",
        source_context="hermes:api_server:" + hashlib.sha256(b"agent:main:api_server:dm:local-owner").hexdigest(),
    )
    if receipt.get("status") not in ("inserted", "duplicate"):
        print(json.dumps({"ok": False, "reason": "记忆控制事件未入库"}, ensure_ascii=False))
        raise SystemExit

    ledger = MemoryControlLedger(ctrl_db, ev_db, owner=owner, conversation=binding["conversation_id"])
    if not ctrl_db.exists():
        ledger.initialize()
    reply = ledger.command(cmd_text, ref)
    try:
        from app.m1 import M0EvidenceReader, EpisodeStore, EpisodeWorker, ConservativeBoundaryJudge
        EpisodeWorker(M0EvidenceReader(str(ev_db)), EpisodeStore(str(mem_dir / "episodes.sqlite")), ConservativeBoundaryJudge()).process_once()
    except Exception:
        pass
    print(json.dumps({"ok": True, "reply": reply}, ensure_ascii=False))
except Exception as e:
    print(json.dumps({"ok": False, "reason": f"{type(e).__name__}: {e}"}, ensure_ascii=False))
`

const v05EditorLaunchScript = `
import base64, json, os, re, signal, socket, subprocess, time
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = str(_IN.get("root") or "")
prof = str(_IN.get("prof") or "")
day_root = str(_IN.get("day_root") or "")
data_dir = Path(str(_IN.get("data_dir") or ""))
log_path = Path(str(_IN.get("log_file") or ""))
port_num = int(_IN.get("port") or 8766)
port = str(port_num)
restart = bool(_IN.get("restart"))

def _port_listening(p: int) -> bool:
    try:
        with socket.create_connection(("127.0.0.1", p), timeout=0.25):
            return True
    except OSError:
        return False

if restart or _port_listening(port_num):
    killed_pids = []
    try:
        _proc_entries = list(Path("/proc").iterdir())
    except OSError:
        _proc_entries = []
    for proc_dir in _proc_entries:
        if not proc_dir.name.isdigit():
            continue
        pid = int(proc_dir.name)
        if pid == os.getpid():
            continue
        try:
            raw_cmd = (proc_dir / "cmdline").read_bytes().decode("utf-8", errors="ignore")
            parts = [x for x in raw_cmd.split("\x00") if x]
            joined = " ".join(parts)
            if "world-editor/server.py" in joined and f"--port {port}" in joined:
                os.kill(pid, signal.SIGTERM)
                killed_pids.append(pid)
        except Exception:
            continue
    if killed_pids:
        dl = time.time() + 1.5
        while time.time() < dl and _port_listening(port_num):
            time.sleep(0.08)
        if _port_listening(port_num):
            for pid in killed_pids:
                try:
                    os.kill(pid, signal.SIGKILL)
                except Exception:
                    pass
            dl2 = time.time() + 0.8
            while time.time() < dl2 and _port_listening(port_num):
                time.sleep(0.06)

def _resolve_world_pkg_dir(dp):
    cands = []
    for inst_rel in ("instance.json", "one-day/instance.json"):
        try:
            doc = json.loads((dp / inst_rel).read_text(encoding="utf-8"))
            if isinstance(doc, dict):
                for key in ("world_package_dir", "world_package"):
                    val = doc.get(key)
                    raw_list = []
                    if isinstance(val, str):
                        raw_list.append(val)
                    elif isinstance(val, dict):
                        for sk in ("world_package_dir", "package_dir", "path", "dir", "root"):
                            if isinstance(val.get(sk), str):
                                raw_list.append(val[sk])
                    for raw in raw_list:
                        s = raw.strip()
                        if not s or ".." in Path(s).parts:
                            continue
                        p_cand = Path(s) if Path(s).is_absolute() else (dp / s)
                        cands.append(p_cand)
        except Exception:
            pass
    cands.extend([
        dp / "one-day" / "world-package",
        dp / "world-package",
        dp / "one-day" / "world-home" / "world-package",
    ])
    for c in cands:
        try:
            if c.is_dir() and not c.is_symlink() and ((c / "topology.json").is_file() or (c / "world.json").is_file()):
                return c
        except Exception:
            continue
    return dp / "world-package"

active_slug = ""
resolved_wp_dir = None
if day_root:
    dp = Path(day_root)
    resolved_wp_dir = _resolve_world_pkg_dir(dp)
    try:
        aw = json.loads((dp / "nyairo-active-world.json").read_text(encoding="utf-8"))
        cand = str(aw.get("slug") or "").strip()
        if cand and cand != "world-package":
            active_slug = cand
    except Exception:
        pass
    if not active_slug and resolved_wp_dir is not None:
        try:
            cw = json.loads((resolved_wp_dir / "world.json").read_text(encoding="utf-8"))
            cand = str(cw.get("world_id") or cw.get("id") or cw.get("slug") or "").strip()
            if cand and cand != "world-package":
                active_slug = cand
        except Exception:
            pass
active_slug = re.sub(r"[^a-zA-Z0-9_\-]", "_", active_slug).strip("_") or "default"
actual_data_dir = data_dir / active_slug

py_bin = str(_IN.get("python") or (root + "/vendor/hermes/.venv/bin/python"))
ed_script = root + "/components/world-editor/server.py"
actual_data_dir.mkdir(parents=True, exist_ok=True)
log_path.parent.mkdir(parents=True, exist_ok=True)
log_f = open(log_path, "ab")
env = dict(os.environ)
env["PYTHONPATH"] = root
worlds_dir = str(Path(day_root).parent / ".nyairo-worlds") if day_root else ""
allowed = [x for x in (day_root, worlds_dir, prof, str(data_dir), str(actual_data_dir)) if x]
if allowed:
    env["NYAIRO_EDITOR_ALLOWED_ROOTS"] = os.pathsep.join(allowed)

cmd_args = [py_bin, ed_script, "--port", port, "--data-dir", str(actual_data_dir)]
if day_root:
    wp_dir = resolved_wp_dir if resolved_wp_dir is not None else (Path(day_root) / "world-package")
    if (wp_dir / "world.json").is_file() and not wp_dir.is_symlink() and not actual_data_dir.is_symlink():
        active_wid = active_slug
        try:
            wdoc = json.loads((wp_dir / "world.json").read_text(encoding="utf-8"))
            if isinstance(wdoc, dict):
                cand_wid = str(wdoc.get("world_id") or wdoc.get("id") or wdoc.get("slug") or "").strip()
                if cand_wid:
                    active_wid = cand_wid
        except Exception:
            pass
        beacon_file = actual_data_dir / "active_world_beacon.json"
        if not beacon_file.is_symlink():
            beacon_doc = {
                "schema": "nyairo.world_editor.active_world_beacon.v1",
                "slug": active_slug,
                "world_id": active_wid,
                "active_world_dir": str(wp_dir),
                "world_package_dir": str(wp_dir),
                "package_dir": str(wp_dir),
                "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            }
            beacon_tmp = actual_data_dir / f".active_world_beacon.json.{os.getpid()}.tmp"
            beacon_bytes = (json.dumps(beacon_doc, ensure_ascii=False, indent=2) + "\n").encode("utf-8")
            beacon_tmp.write_bytes(beacon_bytes)
            try:
                os.chmod(beacon_tmp, 0o600)
            except Exception:
                pass
            os.replace(beacon_tmp, beacon_file)
        env["NYAIRO_EDITOR_WORLD_PACKAGE"] = str(wp_dir)
        try:
            ed_src = Path(ed_script).read_text(encoding="utf-8", errors="ignore")
            if "--world-package" in ed_src:
                cmd_args.extend(["--world-package", str(wp_dir)])
        except Exception:
            pass

subprocess.Popen(
    cmd_args,
    stdin=subprocess.DEVNULL,
    stdout=log_f,
    stderr=subprocess.STDOUT,
    start_new_session=True,
    env=env,
)
print("started")
`

func editorHTTPReady(port int) bool {
	if port <= 0 {
		return false
	}
	u := fmt.Sprintf("http://127.0.0.1:%d/", port)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	resp, err := httpClient(800 * time.Millisecond).Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (d *Desktop) editorMatchesCurrentWorld(port int) bool {
	if port <= 0 || strings.TrimSpace(d.cfg.DayRoot) == "" {
		return true
	}
	bundle := loadWorldPackageBundle(d.cfg)
	wmap, _ := bundle["world"].(map[string]any)
	if wmap == nil {
		return true
	}
	wantWID, _ := wmap["world_id"].(string)
	if wantWID == "" {
		wantWID, _ = wmap["id"].(string)
	}
	wantName, _ := wmap["name"].(string)
	wantWID = strings.TrimSpace(wantWID)
	wantName = strings.TrimSpace(wantName)
	if wantWID == "" && wantName == "" {
		return true
	}
	u := fmt.Sprintf("http://127.0.0.1:%d/api/bootstrap", port)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	resp, err := httpClient(900 * time.Millisecond).Do(req)
	if err != nil {
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var boot map[string]any
	if json.Unmarshal(raw, &boot) != nil {
		return false
	}
	gotActiveID, _ := boot["active_world_id"].(string)
	gotActiveID = strings.TrimSpace(gotActiveID)
	var draftID, draftName string
	if dr, ok := boot["draft"].(map[string]any); ok {
		if pkg, ok := dr["package"].(map[string]any); ok {
			if meta, ok := pkg["meta"].(map[string]any); ok {
				draftID, _ = meta["id"].(string)
				draftName, _ = meta["name"].(string)
				draftID = strings.TrimSpace(draftID)
				draftName = strings.TrimSpace(draftName)
			}
		}
	}
	if wantWID != "" && gotActiveID != "" && gotActiveID != wantWID {
		return false
	}
	if draftID == "cafe_sample" && (wantWID != "" || wantName != "") {
		return false
	}
	if wantWID != "" && draftID != "" && draftID != wantWID && wantName != "" && draftName != wantName {
		return false
	}
	return true
}

var reWorldEditorSafeSlug = regexp.MustCompile(`[^a-zA-Z0-9_\-]`)

func resolveWorldEditorBeaconTarget(cfg Config) (actualDataDir string, beaconPath string, editorPkgDir string, slug string, worldID string, ok bool) {
	dayRoot := strings.TrimSpace(cfg.DayRoot)
	if dayRoot == "" {
		return "", "", "", "", "", false
	}
	wpLocal := resolveWorldPackageDir(cfg)
	if !isRealWorldPackageDir(wpLocal) {
		return "", "", "", "", "", false
	}
	wfInfo, wfErr := os.Lstat(filepath.Join(wpLocal, "world.json"))
	if wfErr != nil || wfInfo == nil || wfInfo.IsDir() || wfInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", "", "", "", false
	}
	var wdoc map[string]any
	_ = readJSONFile(filepath.Join(wpLocal, "world.json"), &wdoc)

	p := cfg.Paths()
	dayRootIsWin := filepath.VolumeName(dayRoot) != ""
	var activeFile string
	if dayRootIsWin {
		activeFile = filepath.Join(filepath.Clean(dayRoot), "nyairo-active-world.json")
	} else {
		activeFile = p.unc(strings.TrimRight(dayRoot, "/") + "/nyairo-active-world.json")
	}
	var awDoc map[string]any
	if readJSONFile(activeFile, &awDoc) == nil && awDoc != nil {
		if cand, _ := awDoc["slug"].(string); strings.TrimSpace(cand) != "" && strings.TrimSpace(cand) != "world-package" {
			slug = strings.TrimSpace(cand)
		}
	}
	for _, k := range []string{"world_id", "id", "slug"} {
		if s, _ := wdoc[k].(string); strings.TrimSpace(s) != "" {
			if worldID == "" {
				worldID = strings.TrimSpace(s)
			}
			if slug == "" && strings.TrimSpace(s) != "world-package" {
				slug = strings.TrimSpace(s)
			}
		}
	}
	cleanSlug := strings.Trim(reWorldEditorSafeSlug.ReplaceAllString(slug, "_"), "_")
	if cleanSlug == "" {
		cleanSlug = "default"
	}
	if worldID == "" {
		worldID = cleanSlug
	}

	if dayRootIsWin {
		baseDataDir := filepath.Join(filepath.Dir(filepath.Clean(dayRoot)), ".nyairo-world-editor")
		actualDataDir = filepath.Join(baseDataDir, cleanSlug)
		editorPkgDir = filepath.Clean(wpLocal)
	} else {
		editorHome := posixParent(dayRoot)
		actualDataDir = p.unc(editorHome + "/.nyairo-world-editor/" + cleanSlug)
		dayRootUNC := filepath.Clean(p.unc(dayRoot))
		cleanWP := filepath.Clean(wpLocal)
		if rel, rErr := filepath.Rel(dayRootUNC, cleanWP); rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if rel == "." {
				editorPkgDir = strings.TrimRight(dayRoot, "/")
			} else {
				editorPkgDir = strings.TrimRight(dayRoot, "/") + "/" + filepath.ToSlash(rel)
			}
		} else {
			editorPkgDir = strings.TrimRight(dayRoot, "/") + "/world-package"
		}
	}
	beaconPath = filepath.Join(actualDataDir, "active_world_beacon.json")
	return actualDataDir, beaconPath, editorPkgDir, cleanSlug, worldID, true
}

// writeWorldEditorActiveBeacon 将活跃世界包信标原子写入 <actual_data_dir>/active_world_beacon.json，
// 严格对齐 components/world-editor/server.py 的 _read_active_world_beacon 读取契约。
func writeWorldEditorActiveBeacon(cfg Config) (string, map[string]any, error) {
	actualDataDir, beaconPath, editorPkgDir, slug, worldID, ok := resolveWorldEditorBeaconTarget(cfg)
	if !ok {
		return "", nil, nil
	}
	parentDir := filepath.Dir(actualDataDir)
	if lst, err := os.Lstat(parentDir); err == nil && lst != nil && lst.Mode()&os.ModeSymlink != 0 {
		return "", nil, errors.New("editor data parent directory cannot be a symlink")
	}
	if lst, err := os.Lstat(actualDataDir); err == nil && lst != nil && lst.Mode()&os.ModeSymlink != 0 {
		return "", nil, errors.New("actual_data_dir cannot be a symlink")
	}
	if err := os.MkdirAll(actualDataDir, 0o700); err != nil {
		return "", nil, err
	}
	if lst, err := os.Lstat(beaconPath); err == nil && lst != nil && lst.Mode()&os.ModeSymlink != 0 {
		return "", nil, errors.New("active_world_beacon.json cannot be a symlink")
	}
	doc := map[string]any{
		"schema":            "nyairo.world_editor.active_world_beacon.v1",
		"slug":              slug,
		"world_id":          worldID,
		"active_world_dir":  editorPkgDir,
		"world_package_dir": editorPkgDir,
		"package_dir":       editorPkgDir,
		"updated_at":        time.Now().UTC().Format(time.RFC3339),
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", nil, err
	}
	raw = bytes.ReplaceAll(append(raw, '\n'), []byte("\r\n"), []byte("\n"))
	tmpPath := fmt.Sprintf("%s.%d.tmp", beaconPath, time.Now().UnixNano())
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return "", nil, err
	}
	if err := os.Rename(tmpPath, beaconPath); err != nil {
		if wErr := os.WriteFile(beaconPath, raw, 0o600); wErr != nil {
			_ = os.Remove(tmpPath)
			return "", nil, wErr
		}
		_ = os.Remove(tmpPath)
	}
	return beaconPath, doc, nil
}

func (d *Desktop) ensureWorldEditorRunning() (string, int, error) {
	return d.ensureWorldEditorRunningOpts(false)
}

func (d *Desktop) ensureWorldEditorRunningOpts(forceRestart bool) (string, int, error) {
	_, _, _ = writeWorldEditorActiveBeacon(d.cfg)
	port := d.cfg.EditorPort
	if port <= 0 {
		port = 8766
	}
	editorURL := fmt.Sprintf("http://127.0.0.1:%d/", port)
	needLaunch := forceRestart || !editorHTTPReady(port)
	if !needLaunch && !d.editorMatchesCurrentWorld(port) {
		needLaunch = true
		forceRestart = true
	}
	if needLaunch {
		editorHome := posixParent(d.cfg.DayRoot)
		if d.cfg.DayRoot == "" {
			editorHome = posixParent(d.cfg.Profile)
		}
		dataDir := editorHome + "/.nyairo-world-editor"
		logFile := editorHome + "/.nyairo-world-editor.log"
		editorPython := d.cfg.Root + "/vendor/hermes/.venv/bin/python"
		if d.cfg.isNative() {
			if p, err := d.cfg.nativePythonExe(); err == nil {
				editorPython = p
			}
		}
		launchPy := pyScriptWithInput(v05EditorLaunchScript, map[string]any{
			"root":     d.cfg.Root,
			"prof":     d.cfg.Profile,
			"day_root": d.cfg.DayRoot,
			"data_dir": dataDir,
			"log_file": logFile,
			"port":     port,
			"restart":  forceRestart,
			"python":   editorPython,
		})
		if _, err := pyExec(d.cfg, launchPy, 10*time.Second); err != nil {
			return editorURL, port, fmt.Errorf("启动世界编辑器失败：%s", shortErr(err))
		}
		deadline := time.Now().Add(7 * time.Second)
		for time.Now().Before(deadline) {
			if editorHTTPReady(port) {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	if !editorHTTPReady(port) {
		return editorURL, port, errors.New("世界编辑器端口未就绪")
	}
	return editorURL, port, nil
}

func extractWorldLocAndRoutes(wDoc map[string]any) (placeID string, areaID string, places []any) {
	if wDoc == nil {
		return "", "", nil
	}
	data, _ := wDoc["data"].(map[string]any)
	if data == nil {
		data = wDoc
	}
	if loc, ok := data["location"].(map[string]any); ok {
		placeID, _ = loc["place_id"].(string)
		if placeID == "" {
			placeID, _ = loc["location_id"].(string)
		}
		areaID, _ = loc["area_id"].(string)
	}
	if dests, ok := data["destinations"].(map[string]any); ok {
		places, _ = dests["places"].([]any)
	}
	if len(places) == 0 {
		places, _ = data["places"].([]any)
	}
	return strings.TrimSpace(placeID), strings.TrimSpace(areaID), places
}

func isWorldTravelInProgress(doc map[string]any) bool {
	if doc == nil {
		return false
	}
	if st, _ := doc["status"].(string); strings.EqualFold(st, "in_progress") || strings.EqualFold(st, "traveling") {
		return true
	}
	checkTravelMap := func(m map[string]any) bool {
		if m == nil {
			return false
		}
		if act, _ := m["active"].(bool); act {
			return true
		}
		if ip, _ := m["in_progress"].(bool); ip {
			return true
		}
		if st, _ := m["status"].(string); strings.EqualFold(st, "in_progress") || strings.EqualFold(st, "moving") || strings.EqualFold(st, "traveling") {
			return true
		}
		return false
	}
	if tm, ok := doc["travel"].(map[string]any); ok && checkTravelMap(tm) {
		return true
	}
	if dm, ok := doc["data"].(map[string]any); ok {
		if tm, ok := dm["travel"].(map[string]any); ok && checkTravelMap(tm) {
			return true
		}
	}
	return false
}

const v05SettleTravelScript = `
import base64, json, sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

_IN = json.loads(base64.b64decode("__NYAIRO_B64__").decode("utf-8"))
root = Path(str(_IN.get("root") or ""))
day_root = Path(str(_IN.get("day_root") or ""))
od_file = day_root / "one-day" / "instance.json"
if not od_file.is_file():
    print(json.dumps({"ok": True, "settled": False}))
    raise SystemExit

for p in [root, root / "components", root / "components/world/scripts"]:
    sys.path.insert(0, str(p))

import world_travel_delivery as wtd
import world_timeline as wt

od = json.loads(od_file.read_text(encoding="utf-8"))
env_map = {str(k): str(v) for k, v in (od.get("environment") or {}).items()}
world_home = Path(env_map.get("CHIYO_WORLD_HOME") or env_map.get("HERMES_HOME") or str(day_root / "one-day" / "world-home"))
travel_path = wtd.state_path(world_home)
world_path = wtd.world_state_path(world_home)
if not travel_path.is_file():
    print(json.dumps({"ok": True, "settled": False}))
    raise SystemExit

updated_tid = ""
new_start_iso = ""
new_end_iso = ""
with wtd._world_lock(world_path):
    with wtd._lock(travel_path):
        state = wtd._load(travel_path, env_map)
        if state:
            new_travels = []
            changed = False
            for item in state.get("travels", []):
                tr = dict(item)
                if not changed and tr.get("status") == wtd.TRAVEL_STATUS_IN_PROGRESS:
                    dur = max(1, int(tr.get("route_duration_seconds") or 30))
                    end_dt = datetime.now(timezone.utc) - timedelta(seconds=2)
                    start_dt = end_dt - timedelta(seconds=dur)
                    new_start_iso = wtd._timestamp(start_dt, "started_at")
                    new_end_iso = wtd._timestamp(end_dt, "expected_arrival_at")
                    tr["started_at"] = new_start_iso
                    tr["expected_arrival_at"] = new_end_iso
                    updated_tid = str(tr.get("travel_id") or "")
                    changed = True
                new_travels.append(tr)
            if changed:
                updated = dict(state)
                updated["revision"] = int(state.get("revision") or 1) + 1
                updated["travels"] = new_travels
                wtd._save(travel_path, updated, env_map)

if updated_tid:
    try:
        tl_path = wtd.timeline_path(world_home)
        if tl_path.is_file() and getattr(wtd, "fcntl", None) is not None:
            pid = wtd._timeline_process_id(updated_tid)
            lk = tl_path.with_name(tl_path.name + ".travel.lock")
            with lk.open("a+") as h:
                wtd.fcntl.flock(h.fileno(), wtd.fcntl.LOCK_EX)
                try:
                    st = wt.WorldTimelineStore(tl_path)
                    tl = st.load()
                    if tl:
                        procs = []
                        t_chg = False
                        for pr in tl.get("processes", []):
                            p2 = dict(pr)
                            if p2.get("process_id") == pid:
                                p2["starts_at"] = new_start_iso
                                p2["expected_end_at"] = new_end_iso
                                t_chg = True
                            procs.append(p2)
                        if t_chg:
                            utl = dict(tl)
                            utl["revision"] = int(tl.get("revision") or 1) + 1
                            utl["processes"] = procs
                            st.save(utl, expected_revision=utl["revision"])
                finally:
                    wtd.fcntl.flock(h.fileno(), wtd.fcntl.LOCK_UN)
    except Exception:
        pass

print(json.dumps({"ok": True, "settled": bool(updated_tid), "travel_id": updated_tid}))
`

func (d *Desktop) settleActiveWorldTravel() map[string]any {
	if strings.TrimSpace(d.cfg.DayRoot) == "" || strings.TrimSpace(d.cfg.Root) == "" {
		return nil
	}
	py := pyScriptWithInput(v05SettleTravelScript, map[string]any{
		"root":     d.cfg.Root,
		"day_root": d.cfg.DayRoot,
	})
	_, _ = pyExec(d.cfg, py, 6*time.Second)
	var latest map[string]any
	for i := 0; i < 14; i++ {
		wDoc, _, err := d.phoneGetJSON("/api/phone/world", 4*time.Second)
		if err == nil && wDoc != nil {
			latest = wDoc
			if !isWorldTravelInProgress(wDoc) {
				return wDoc
			}
		}
		time.Sleep(85 * time.Millisecond)
	}
	return latest
}

// ── 共同说法本 / 给未来自己的问题 / 对话真实动作回执（与 chiyo_bundle/companion_extras.py 同构存储）──

var companionStoreMu sync.Mutex

type sharedPhraseEntry struct {
	ID        string `json:"id"`
	Phrase    string `json:"phrase"`
	Meaning   string `json:"meaning"`
	Origin    string `json:"origin"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type futureQuestionEntry struct {
	ID            string `json:"id"`
	ArtifactID    string `json:"artifact_id"`
	ArtifactTitle string `json:"artifact_title"`
	VersionID     string `json:"version_id"`
	VersionNumber int    `json:"version_number"`
	Question      string `json:"question"`
	Reflection    string `json:"reflection"`
	ReflectedAt   string `json:"reflected_at"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type actionReceiptEntry struct {
	ID           string `json:"id"`
	RecordedAt   string `json:"recorded_at"`
	EpochMs      int64  `json:"epoch_ms"`
	Tool         string `json:"tool"`
	Kind         string `json:"kind"`
	Label        string `json:"label"`
	Detail       string `json:"detail"`
	NavTarget    string `json:"nav_target"`
	OperationKey string `json:"operation_key,omitempty"`
}

func mintShortHex(prefix string) string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s_%s", prefix, hex.EncodeToString(b))
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		return string(r[:max])
	}
	return string(r)
}

func writeAtomicCompanionJSON(dst string, doc any) error {
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		if wErr := os.WriteFile(dst, out, 0o600); wErr != nil {
			_ = os.Remove(tmp)
			return wErr
		}
		_ = os.Remove(tmp)
	}
	return nil
}

func (d *Desktop) chiyoStoreFile(name string) string {
	return filepath.Join(d.cfg.Paths().uncProfile(), "chiyo", name)
}

func (d *Desktop) listSharedPhrases() []sharedPhraseEntry {
	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	return d.readSharedPhrasesUnlocked()
}

func (d *Desktop) readSharedPhrasesUnlocked() []sharedPhraseEntry {
	var doc struct {
		Items []sharedPhraseEntry `json:"items"`
	}
	b, err := os.ReadFile(d.chiyoStoreFile("shared_phrases.json"))
	if err != nil {
		return []sharedPhraseEntry{}
	}
	if json.Unmarshal(stripUTF8BOM(b), &doc) != nil || doc.Items == nil {
		return []sharedPhraseEntry{}
	}
	out := make([]sharedPhraseEntry, 0, len(doc.Items))
	for _, it := range doc.Items {
		if strings.TrimSpace(it.Phrase) != "" && strings.TrimSpace(it.Meaning) != "" {
			out = append(out, it)
		}
	}
	return out
}

func (d *Desktop) upsertSharedPhrase(phraseID, phrase, meaning, origin string) (sharedPhraseEntry, error) {
	pClean := truncateRunes(phrase, 48)
	mClean := truncateRunes(meaning, 240)
	oClean := truncateRunes(origin, 120)
	if pClean == "" || mClean == "" {
		return sharedPhraseEntry{}, errors.New("说法词条与约定含义都不能为空")
	}
	now := time.Now().UTC().Format(time.RFC3339)

	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	items := d.readSharedPhrasesUnlocked()
	targetID := strings.TrimSpace(phraseID)
	pLow := strings.ToLower(pClean)

	for i, it := range items {
		if (targetID != "" && it.ID == targetID) || strings.ToLower(strings.TrimSpace(it.Phrase)) == pLow {
			it.Phrase = pClean
			it.Meaning = mClean
			if strings.TrimSpace(origin) != "" || targetID != "" {
				it.Origin = oClean
			}
			it.UpdatedAt = now
			if it.CreatedAt == "" {
				it.CreatedAt = now
			}
			items[i] = it
			err := writeAtomicCompanionJSON(d.chiyoStoreFile("shared_phrases.json"), map[string]any{
				"schema": "nyairo.shared_phrases.v1",
				"items":  items,
			})
			return it, err
		}
	}
	if len(items) >= 64 {
		return sharedPhraseEntry{}, errors.New("共同说法本最多保存 64 条，请先整理旧词条")
	}
	entry := sharedPhraseEntry{
		ID:        mintShortHex("phr"),
		Phrase:    pClean,
		Meaning:   mClean,
		Origin:    oClean,
		CreatedAt: now,
		UpdatedAt: now,
	}
	items = append([]sharedPhraseEntry{entry}, items...)
	err := writeAtomicCompanionJSON(d.chiyoStoreFile("shared_phrases.json"), map[string]any{
		"schema": "nyairo.shared_phrases.v1",
		"items":  items,
	})
	return entry, err
}

func (d *Desktop) deleteSharedPhrase(key string) bool {
	k := strings.TrimSpace(key)
	if k == "" {
		return false
	}
	kLow := strings.ToLower(k)

	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	items := d.readSharedPhrasesUnlocked()
	kept := make([]sharedPhraseEntry, 0, len(items))
	removed := false
	for _, it := range items {
		if it.ID == k || strings.ToLower(strings.TrimSpace(it.Phrase)) == kLow {
			removed = true
			continue
		}
		kept = append(kept, it)
	}
	if removed {
		_ = writeAtomicCompanionJSON(d.chiyoStoreFile("shared_phrases.json"), map[string]any{
			"schema": "nyairo.shared_phrases.v1",
			"items":  kept,
		})
	}
	return removed
}

func (d *Desktop) readFutureQuestionsUnlocked() []futureQuestionEntry {
	var doc struct {
		Items []futureQuestionEntry `json:"items"`
	}
	b, err := os.ReadFile(d.chiyoStoreFile("future_questions.json"))
	if err != nil {
		return []futureQuestionEntry{}
	}
	if json.Unmarshal(stripUTF8BOM(b), &doc) != nil || doc.Items == nil {
		return []futureQuestionEntry{}
	}
	out := make([]futureQuestionEntry, 0, len(doc.Items))
	for _, it := range doc.Items {
		if strings.TrimSpace(it.ArtifactID) != "" && strings.TrimSpace(it.Question) != "" {
			out = append(out, it)
		}
	}
	return out
}

func (d *Desktop) listFutureQuestions(artifactID string) []futureQuestionEntry {
	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	items := d.readFutureQuestionsUnlocked()
	aid := strings.TrimSpace(artifactID)
	if aid == "" {
		return items
	}
	filtered := make([]futureQuestionEntry, 0, 4)
	for _, it := range items {
		if it.ArtifactID == aid {
			filtered = append(filtered, it)
		}
	}
	return filtered
}

func (d *Desktop) upsertFutureQuestion(qid, artifactID, title, versionID string, versionNum int, question string) (futureQuestionEntry, error) {
	aid := truncateRunes(artifactID, 180)
	qClean := truncateRunes(question, 300)
	if aid == "" || qClean == "" {
		return futureQuestionEntry{}, errors.New("作品 ID 与留给未来的问题不能为空")
	}
	if versionNum < 1 {
		versionNum = 1
	}
	ttl := truncateRunes(title, 120)
	vid := truncateRunes(versionID, 180)
	now := time.Now().UTC().Format(time.RFC3339)

	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	items := d.readFutureQuestionsUnlocked()
	targetID := strings.TrimSpace(qid)

	for i, it := range items {
		if (targetID != "" && it.ID == targetID) || (targetID == "" && vid != "" && it.ArtifactID == aid && it.VersionID == vid && it.Question == qClean) {
			it.Question = qClean
			if ttl != "" {
				it.ArtifactTitle = ttl
			}
			if vid != "" {
				it.VersionID = vid
			}
			it.VersionNumber = versionNum
			it.UpdatedAt = now
			items[i] = it
			err := writeAtomicCompanionJSON(d.chiyoStoreFile("future_questions.json"), map[string]any{
				"schema": "nyairo.future_questions.v1",
				"items":  items,
			})
			return it, err
		}
	}
	entry := futureQuestionEntry{
		ID:            mintShortHex("fq"),
		ArtifactID:    aid,
		ArtifactTitle: ttl,
		VersionID:     vid,
		VersionNumber: versionNum,
		Question:      qClean,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	items = append([]futureQuestionEntry{entry}, items...)
	if len(items) > 120 {
		items = items[:120]
	}
	err := writeAtomicCompanionJSON(d.chiyoStoreFile("future_questions.json"), map[string]any{
		"schema": "nyairo.future_questions.v1",
		"items":  items,
	})
	return entry, err
}

func (d *Desktop) answerFutureQuestion(qid, reflection string) (futureQuestionEntry, error) {
	targetID := strings.TrimSpace(qid)
	rClean := truncateRunes(reflection, 500)
	if targetID == "" {
		return futureQuestionEntry{}, errors.New("缺少问题 ID")
	}
	now := time.Now().UTC().Format(time.RFC3339)

	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	items := d.readFutureQuestionsUnlocked()
	for i, it := range items {
		if it.ID == targetID {
			it.Reflection = rClean
			if rClean != "" {
				it.ReflectedAt = now
			} else {
				it.ReflectedAt = ""
			}
			it.UpdatedAt = now
			items[i] = it
			err := writeAtomicCompanionJSON(d.chiyoStoreFile("future_questions.json"), map[string]any{
				"schema": "nyairo.future_questions.v1",
				"items":  items,
			})
			return it, err
		}
	}
	return futureQuestionEntry{}, errors.New("未找到这条版本问题")
}

func (d *Desktop) deleteFutureQuestion(qid string) bool {
	targetID := strings.TrimSpace(qid)
	if targetID == "" {
		return false
	}
	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	items := d.readFutureQuestionsUnlocked()
	kept := make([]futureQuestionEntry, 0, len(items))
	removed := false
	for _, it := range items {
		if it.ID == targetID {
			removed = true
			continue
		}
		kept = append(kept, it)
	}
	if removed {
		_ = writeAtomicCompanionJSON(d.chiyoStoreFile("future_questions.json"), map[string]any{
			"schema": "nyairo.future_questions.v1",
			"items":  kept,
		})
	}
	return removed
}

func (d *Desktop) listActionReceipts(sinceMs int64, limit int) []actionReceiptEntry {
	companionStoreMu.Lock()
	defer companionStoreMu.Unlock()
	var doc struct {
		Items []actionReceiptEntry `json:"items"`
	}
	b, err := os.ReadFile(d.chiyoStoreFile("chat_action_receipts.json"))
	if err != nil {
		return []actionReceiptEntry{}
	}
	if json.Unmarshal(stripUTF8BOM(b), &doc) != nil || doc.Items == nil {
		return []actionReceiptEntry{}
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 80 {
		limit = 80
	}
	out := make([]actionReceiptEntry, 0, len(doc.Items))
	for _, it := range doc.Items {
		if strings.TrimSpace(it.Label) == "" {
			continue
		}
		if sinceMs > 0 && it.EpochMs < sinceMs {
			continue
		}
		out = append(out, it)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func extractArtifactMetaFromDoc(doc map[string]any) (aid string, vid string, vnum int) {
	vnum = 1
	if doc == nil {
		return
	}
	cands := []map[string]any{doc}
	for _, k := range []string{"data", "project", "artifact", "commit", "version"} {
		if sub, ok := doc[k].(map[string]any); ok && sub != nil {
			cands = append(cands, sub)
			for _, sk := range []string{"project", "artifact", "commit", "version"} {
				if sub2, ok2 := sub[sk].(map[string]any); ok2 && sub2 != nil {
					cands = append(cands, sub2)
				}
			}
		}
	}
	for _, m := range cands {
		if aid == "" {
			if s, _ := m["artifact_id"].(string); s != "" {
				aid = s
			} else if s, _ := m["id"].(string); s != "" {
				aid = s
			}
		}
		if vid == "" {
			if s, _ := m["version_id"].(string); s != "" {
				vid = s
			} else if s, _ := m["head_version_id"].(string); s != "" {
				vid = s
			}
		}
		if f, ok := m["version_number"].(float64); ok && int(f) >= 1 {
			vnum = int(f)
		}
	}
	return
}

// ── HTTP 路由注册 ───────────────────────────────────────────────

func (d *Desktop) registerV05Routes(mux *http.ServeMux) {
	// 1) v0.5.1 全景读取（世界、身体、街区、钱包、库存、随笔、作品、今日时间线）
	mux.HandleFunc("/api/v05/overview", func(w http.ResponseWriter, r *http.Request) {
		worldMeta := map[string]any{}
		if pkgDir := resolveWorldPackageDir(d.cfg); pkgDir != "" {
			_ = readJSONFile(filepath.Join(pkgDir, "world.json"), &worldMeta)
		}

		var dayOnline, editorOnline bool
		var probeWG sync.WaitGroup
		probeWG.Add(2)
		go func() {
			defer probeWG.Done()
			dayOnline = portOpenTimeout(d.cfg.DayPort, 160*time.Millisecond)
		}()
		go func() {
			defer probeWG.Done()
			editorOnline = d.cfg.EditorPort > 0 && portOpenTimeout(d.cfg.EditorPort, 120*time.Millisecond)
		}()
		probeWG.Wait()

		out := map[string]any{
			"ok":            true,
			"available":     v05Available(d.cfg),
			"day_online":    dayOnline,
			"day_port":      d.cfg.DayPort,
			"editor_online": editorOnline,
			"editor_port":   d.cfg.EditorPort,
			"world_meta":    worldMeta,
		}
		if !dayOnline {
			writeJSON(w, 200, out)
			return
		}

		endpoints := map[string]string{
			"living":       "/api/phone/living",
			"world":        "/api/phone/world",
			"wallet":       "/api/phone/wallet",
			"shop":         "/api/phone/shop",
			"store":        "/api/phone/store",
			"inventory":    "/api/phone/inventory",
			"notes":        "/api/phone/notes",
			"projects":     "/api/phone/projects",
			"timeline":     "/api/phone/today/timeline",
			"arrangements": "/api/phone/today/arrangements",
			"album":        "/api/phone/album",
			"reading":      "/api/phone/reading/material",
			"memory":       "/api/phone/memory",
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for key, ep := range endpoints {
			wg.Add(1)
			go func(k, path string) {
				defer wg.Done()
				if doc, _, err := d.phoneGetJSON(path, 4*time.Second); err == nil {
					mu.Lock()
					out[k] = doc
					mu.Unlock()
				}
			}(key, ep)
		}
		wg.Wait()
		writeJSON(w, 200, out)
	})

	// 2) 读取单个私人作品正文与版本历史（严禁代理日记正文，此处仅限 ManagedArtifact 作品）
	mux.HandleFunc("/api/v05/project", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" || strings.Contains(id, "/") || strings.Contains(id, "..") {
			writeJSON(w, 400, map[string]any{"ok": false, "reason": "INVALID_ARTIFACT_ID"})
			return
		}
		doc, code, err := d.phoneGetJSON("/api/phone/projects/"+url.PathEscape(id), 5*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		if doc != nil {
			doc["future_questions"] = d.listFutureQuestions(id)
		}
		writeJSON(w, 200, doc)
	})

	// 3) 保存随笔备忘或新建版本化作品
	mux.HandleFunc("/api/v05/note", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Kind           string `json:"kind"` // "note" (默认) | "project"
			Title          string `json:"title"`
			Body           string `json:"body"`
			NoteID         string `json:"note_id"`
			ExpectedHead   string `json:"expected_head"`
			FutureQuestion string `json:"future_question"`
		}
		if !decodeStrictJSONObject(w, r, 128*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		title := strings.TrimSpace(req.Title)
		body := strings.TrimSpace(req.Body)
		if title == "" || body == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "标题和正文不能为空"})
			return
		}

		if req.Kind == "project" {
			doc, code, err := d.phonePostJSON("/api/phone/projects", map[string]any{
				"title":         title,
				"content":       body,
				"operation_key": mintOpKey("desk-proj"),
			}, 8*time.Second)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
				return
			}
			if doc != nil && strings.TrimSpace(req.FutureQuestion) != "" {
				okFlag, _ := doc["ok"].(bool)
				stStr, _ := doc["status"].(string)
				if okFlag || stStr == "applied" {
					aid, vid, vnum := extractArtifactMetaFromDoc(doc)
					if aid != "" {
						if fq, fqErr := d.upsertFutureQuestion("", aid, title, vid, vnum, req.FutureQuestion); fqErr == nil {
							doc["saved_future_question"] = fq
						}
					}
				}
			}
			writeJSON(w, 200, doc)
			return
		}

		payload := map[string]any{
			"title":         title,
			"body":          body,
			"operation_key": mintOpKey("desk-note"),
		}
		if strings.TrimSpace(req.NoteID) != "" {
			payload["note_id"] = strings.TrimSpace(req.NoteID)
		}
		if strings.TrimSpace(req.ExpectedHead) != "" {
			payload["expected_head"] = strings.TrimSpace(req.ExpectedHead)
		}
		doc, code, err := d.phonePostJSON("/api/phone/notes", payload, 8*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// 4) 世界与身体动作（换姿势 POSE、移动 MOVE、休息 REST，以及启停 nyairo_day）
	mux.HandleFunc("/api/v05/world/action", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Action string         `json:"action"`
			Params map[string]any `json:"params"`
		}
		if !decodeStrictJSONObject(w, r, 128*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		act := strings.TrimSpace(req.Action)
		if act == "day_start" {
			d.invalidatePhoneCSRF()
			ensureV05Runtime(d.cfg, nil)
			writeJSON(w, 200, map[string]any{"ok": portOpen(d.cfg.DayPort), "day_online": portOpen(d.cfg.DayPort)})
			return
		}
		if act == "day_stop" {
			d.invalidatePhoneCSRF()
			stopV05Runtime(d.cfg, nil)
			writeJSON(w, 200, map[string]any{"ok": true, "day_online": portOpen(d.cfg.DayPort)})
			return
		}

		verb := strings.ToUpper(act)
		switch verb {
		case "POSE", "MOVE", "REST", "TOGGLE_FIXTURE", "TOILET", "PICK_UP", "PLACE", "ARRANGE":
		default:
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "不支持的世界动作：" + act})
			return
		}
		params := req.Params
		if params == nil {
			params = map[string]any{}
		}
		multiHop, _ := params["multi_hop"].(bool)
		if !multiHop {
			if mhStr, ok := params["multi_hop"].(string); ok && (mhStr == "true" || mhStr == "1") {
				multiHop = true
			}
		}
		cleanParams := make(map[string]any, len(params))
		for k, v := range params {
			if k == "multi_hop" {
				continue
			}
			cleanParams[k] = v
		}
		var moveDest string
		if verb == "MOVE" {
			for _, k := range []string{"destination_location_id", "location_id", "destination", "place_id", "to"} {
				if s, ok := cleanParams[k].(string); ok && strings.TrimSpace(s) != "" {
					moveDest = strings.TrimSpace(s)
					break
				}
			}
			if moveDest != "" {
				if _, has := cleanParams["destination_location_id"]; !has {
					cleanParams["destination_location_id"] = moveDest
				}
			}
		}

		// 多跳步行直达（如从家里卧室一路走到浜道具店）：沿真实路网最多推进 8 步
		if verb == "MOVE" && multiHop && moveDest != "" {
			if wDoc, _, wErr := d.phoneGetJSON("/api/phone/world", 4*time.Second); wErr == nil && wDoc != nil {
				if isWorldTravelInProgress(wDoc) {
					if settled := d.settleActiveWorldTravel(); settled != nil {
						wDoc = settled
					}
				}
				curPlace, curArea, _ := extractWorldLocAndRoutes(wDoc)
				if curPlace == moveDest || (curArea != "" && curPlace+"/"+curArea == moveDest) {
					writeJSON(w, 200, map[string]any{"ok": true, "already_here": true, "data": wDoc["data"]})
					return
				}
				if curPlace == "home" && curArea != "" && curArea != "living" && curArea != "genkan" && curArea != "home" &&
					moveDest != "home" && !strings.HasPrefix(moveDest, "home/") {
					preDoc, _, _ := d.phonePostJSON("/api/phone/world/actions", map[string]any{
						"action":        "MOVE",
						"params":        map[string]any{"destination_location_id": "home/living"},
						"operation_key": mintOpKey("desk-world-pre"),
					}, 8*time.Second)
					if isWorldTravelInProgress(preDoc) {
						_ = d.settleActiveWorldTravel()
					}
				}
			}

			var lastDoc map[string]any
			for step := 0; step < 8; step++ {
				wDoc, _, wErr := d.phoneGetJSON("/api/phone/world", 4*time.Second)
				if wErr == nil && isWorldTravelInProgress(wDoc) {
					if settled := d.settleActiveWorldTravel(); settled != nil {
						wDoc = settled
					}
				}
				curPlace, curArea, places := extractWorldLocAndRoutes(wDoc)
				if wErr == nil && (curPlace == moveDest || (curArea != "" && curPlace+"/"+curArea == moveDest)) {
					if lastDoc != nil {
						writeJSON(w, 200, lastDoc)
					} else {
						writeJSON(w, 200, map[string]any{"ok": true, "already_here": true, "data": wDoc["data"]})
					}
					return
				}
				nextHop := moveDest
				for _, rawP := range places {
					pm, ok := rawP.(map[string]any)
					if !ok {
						continue
					}
					lid, _ := pm["location_id"].(string)
					if lid == "" {
						lid, _ = pm["place_id"].(string)
					}
					if strings.TrimSpace(lid) != moveDest {
						continue
					}
					if route, ok := pm["route"].([]any); ok && len(route) > 0 {
						r0, _ := route[0].(string)
						r0 = strings.TrimSpace(r0)
						if r0 == curPlace && len(route) > 1 {
							if r1, _ := route[1].(string); strings.TrimSpace(r1) != "" {
								r0 = strings.TrimSpace(r1)
							}
						}
						if r0 != "" {
							nextHop = r0
						}
					}
					break
				}
				hopDoc, hopCode, hopErr := d.phonePostJSON("/api/phone/world/actions", map[string]any{
					"action":        "MOVE",
					"params":        map[string]any{"destination_location_id": nextHop},
					"operation_key": mintOpKey("desk-world-hop"),
				}, 10*time.Second)
				if hopErr != nil {
					writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(hopErr), "http_status": hopCode})
					return
				}
				lastDoc = hopDoc
				if okFlag, hasOK := hopDoc["ok"].(bool); hasOK && !okFlag {
					writeJSON(w, 200, hopDoc)
					return
				}
				if isWorldTravelInProgress(hopDoc) {
					if settled := d.settleActiveWorldTravel(); settled != nil && !isWorldTravelInProgress(settled) {
						hopDoc = settled
						lastDoc = settled
					} else {
						writeJSON(w, 200, hopDoc)
						return
					}
				}
				newPlace, newArea, _ := extractWorldLocAndRoutes(hopDoc)
				if newPlace == moveDest || (newArea != "" && newPlace+"/"+newArea == moveDest) {
					writeJSON(w, 200, hopDoc)
					return
				}
			}
			if lastDoc != nil {
				writeJSON(w, 200, lastDoc)
				return
			}
		}

		doc, code, err := d.phonePostJSON("/api/phone/world/actions", map[string]any{
			"action":        verb,
			"params":        cleanParams,
			"operation_key": mintOpKey("desk-world"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		// 若在同一姿势下仅切换室内朝向触发 already_in_pose，自动经由站立/坐下微转身完成朝向更新
		if verb == "POSE" {
			rc, _ := doc["reason_code"].(string)
			ori, _ := params["orientation"].(string)
			poseStr, _ := params["pose"].(string)
			if rc == "already_in_pose" && strings.TrimSpace(ori) != "" && poseStr != "" {
				pivot := "standing"
				if poseStr == "standing" {
					pivot = "seated"
				}
				_, _, _ = d.phonePostJSON("/api/phone/world/actions", map[string]any{
					"action":        "POSE",
					"params":        map[string]any{"pose": pivot},
					"operation_key": mintOpKey("desk-world-piv"),
				}, 6*time.Second)
				if doc2, _, err2 := d.phonePostJSON("/api/phone/world/actions", map[string]any{
					"action":        "POSE",
					"params":        cleanParams,
					"operation_key": mintOpKey("desk-world-ori"),
				}, 6*time.Second); err2 == nil && doc2 != nil {
					doc = doc2
				}
			}
		}
		writeJSON(w, 200, doc)
	})

	// 5) 记忆纠正与停止召回（直接走 v0.5.1 原生 ConfiguredBridge + MemoryControlLedger）
	mux.HandleFunc("/api/v05/memory/control", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Action  string `json:"action"` // "correct" | "delete"
			EventID string `json:"event_id"`
			Text    string `json:"text"`
		}
		if !decodeStrictJSONObject(w, r, 128*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(req.Action))
		eid := strings.TrimSpace(req.EventID)
		txt := strings.TrimSpace(req.Text)
		if eid == "" || strings.ContainsAny(eid, " \t\r\n") {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "缺少有效的记忆 ID"})
			return
		}
		if act != "delete" && act != "correct" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "不支持的操作"})
			return
		}
		if act == "correct" && txt == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "纠正内容不能为空"})
			return
		}

		cc, _ := d.cfg.ReadChiyo()
		owner := cc.Owner
		if owner == "" {
			owner = "local-owner"
		}

		pyScript := pyScriptWithInput(v05MemoryControlScript, map[string]any{
			"root":  d.cfg.Root,
			"prof":  d.cfg.Profile,
			"owner": owner,
			"act":   act,
			"eid":   eid,
			"txt":   txt,
		})

		res, err := pyExec(d.cfg, pyScript, 20*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err)})
			return
		}
		var doc map[string]any
		if json.Unmarshal([]byte(res), &doc) != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "解析结果失败"})
			return
		}
		writeJSON(w, 200, doc)
	})

	// 6) 一键启动并打开内置「世界编辑器」(components/world-editor/server.py)
	mux.HandleFunc("/api/v05/world-editor/open", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		openBrowser := false
		var req struct {
			OpenBrowser *bool `json:"open_browser"`
		}
		if !decodeOptionalJSONObject(w, r, 16*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		if req.OpenBrowser != nil {
			openBrowser = *req.OpenBrowser
		}

		editorURL, port, edErr := d.ensureWorldEditorRunning()
		if edErr != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": edErr.Error()})
			return
		}
		if openBrowser {
			_ = openBrowserURL(editorURL)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "url": editorURL, "port": port})
	})

	// 7) 伴侣本地 HTTP 服务就绪探测（内嵌桌面体验，忽略 open_browser 绝不弹外部手机旧网页）
	mux.HandleFunc("/api/v05/companion-web/open", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			OpenBrowser *bool `json:"open_browser"`
		}
		if !decodeOptionalJSONObject(w, r, 16*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			ensureV05Runtime(d.cfg, nil)
		}
		u := d.phoneBaseURL() + "/"
		if !portOpen(d.cfg.DayPort) {
			writeJSON(w, 200, map[string]any{"ok": false, "day_online": false, "embedded": true, "reason": "伴侣本地服务尚未就绪"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "day_online": true, "embedded": true, "url": u})
	})

	// 8) 世界静态包与室内平面图聚合（17 地点拓扑、风物文本、公共角色排班、声景模板、室内 SVG）
	mux.HandleFunc("/api/v05/world-package", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, loadWorldPackageBundle(d.cfg))
	})

	// 9) 商店购买：线上 24h 商店 (/api/phone/purchases) 与实体店柜台 (/api/phone/store/purchases)
	mux.HandleFunc("/api/v05/shop/buy", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			Channel       string `json:"channel"` // "online" (默认) | "store"
			CatalogItemID string `json:"catalog_item_id"`
			ItemName      string `json:"item_name"`
		}
		if !decodeStrictJSONObject(w, r, 128*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		itemID := strings.TrimSpace(req.CatalogItemID)
		if itemID == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "缺少商品 ID"})
			return
		}
		itemName := strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(req.ItemName)
		itemName = strings.Join(strings.Fields(itemName), " ")
		if runes := []rune(itemName); len(runes) > 40 {
			itemName = strings.TrimSpace(string(runes[:40]))
		}
		channel := strings.ToLower(strings.TrimSpace(req.Channel))
		apiPath := "/api/phone/purchases"
		prefix := "desk-shop"
		if channel == "store" {
			apiPath = "/api/phone/store/purchases"
			prefix = "desk-store"
		}
		payload := map[string]any{
			"catalog_item_id": itemID,
			"operation_key":   mintOpKey(prefix),
		}
		if channel == "store" && itemName != "" {
			payload["item_name"] = itemName
		}
		doc, code, err := d.phonePostJSON(apiPath, payload, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// 10) 使用随身或房间物品 (/api/phone/items/use)
	mux.HandleFunc("/api/v05/item/use", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var req struct {
			ItemInstanceID string `json:"item_instance_id"`
		}
		if !decodeStrictJSONObject(w, r, 128*1024, &req) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
			return
		}
		instID := strings.TrimSpace(req.ItemInstanceID)
		if instID == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": "缺少物品实例 ID"})
			return
		}
		doc, code, err := d.phonePostJSON("/api/phone/items/use", map[string]any{
			"item_instance_id": instID,
			"operation_key":    mintOpKey("desk-use"),
		}, 10*time.Second)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "reason": shortErr(err), "http_status": code})
			return
		}
		writeJSON(w, 200, doc)
	})

	// 11+) 扩展模块路由（自主生活控制、相册相机、共读工作台、作品版本、经验记忆与认知、来访与共同实践）
	d.registerV05ExtraRoutes(mux)
	// 12+) v0.7 房间陈设架、主动搭话提醒、随机专属小镇生成与一键备份搬家
	d.registerV07Routes(mux)
	d.registerV02DeepRoutes(mux)
	// 13) v0.8 通用物件、房间动态贴纸与顺手小套路（伴侣零凭据代理）
	d.registerV08LivingTracesRoutes(mux)
	// 14) v0.3 三次遇见、轻放材料与街坊听说边界（伴侣零凭据代理）
	d.registerV08EncountersRoutes(mux)
	// 15) v0.8 默契说法、同看拾遗与新近回想（伴侣零凭据代理）
	d.registerV08EmergentEchoesRoutes(mux)
	// 16) v0.8 日常身体照应（伴侣零凭据代理）
	d.registerV08ComposableBodyRoutes(mux)
	// 17) v0.5 Step 2 房间/街角活画布快照与静态模块资源
	d.registerV05StageRoutes(mux)
	// 18) v0.2 诚实 UX 与伴侣边界网关 (/api/v07/v02-honest-ux)
	d.registerV02HonestUXRoutes(mux)
	// 19) v0.9 真立场、盲选、旧物新用与街坊未完约定（伴侣零凭据代理）
	d.registerV09LivingAgencyRoutes(mux)
}
