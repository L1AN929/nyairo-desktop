package main

// 原生后台的离线迁移入口。
//
// 背景：现有「旅行箱」导出/导入以后端 /api/phone/v02/runtime-migration 为准。
// 原生日常服务尚未提供时，旅行箱只能导出/导入桌面身份（内存、会话、世界为空），
// 覆盖不了本工单要求的同一人设、会话、长期记忆与一个世界状态。
//
// 因此在桌面仓库补一条独立的离线迁移能力：
//   · 源：已停止的旧版 WSL 形状档案目录 + 旧 day 根（必须是本机绝对路径的离线副本，
//     不接受 UNC 实时挂载，避免误读正在运行的 WSL 档案）；
//   · 目标：当前原生 bootstrap 使用的 profile / day root；
//   · 只复制业务端确实识别、能读回的少量对象（人设、会话、长期记忆、一个世界状态），
//     以及 v0.9.2 的日常 M0 证据/控制账本与同级 day-memory-authority 授权底账；
//   · 先全部复制到目标同级的暂存目录并核对，成功后才就位；任何目标已有非默认内容都不覆盖；
//   · 不复制 config.yaml / .env / 通道 / 插件 / 缓存 / 锁 / 旧 instance.json，模型与通道凭据默认不带。
//
// 这里的路径全部是 Windows 本机绝对路径；不执行任何 WSL、bash 或 PowerShell。

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	nativeMigrateMaxFileBytes  = 64 * 1024 * 1024 // 单个对象上限
	nativeMigrateMaxFiles      = 512              // 单个目录对象文件数上限
	nativeMigrateMaxTotalBytes = 128 * 1024 * 1024
)

// 仅本次 CLI 迁移使用的参数（main.go 的 parseNativeArgs 负责填充）。
var (
	gNativeMigrateMode          bool
	gNativeMigrateApply         bool
	gNativeMigrateJSON          bool
	gNativeMigrateSourceProfile string
	gNativeMigrateSourceDayRoot string
	gNativeMigrateTargetProfile string
	gNativeMigrateTargetDayRoot string
)

func runNativeMigrateCLI() int {
	usage := func(msg string) int {
		out := map[string]any{"ok": false, "error": msg}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return 2
	}
	if strings.TrimSpace(gNativeMigrateSourceProfile) == "" {
		return usage("需要 --migrate-source-profile <已停止的旧档案绝对路径>")
	}
	if strings.TrimSpace(gNativeMigrateTargetProfile) == "" {
		return usage("需要 --migrate-target-profile <目标原生档案绝对路径>")
	}

	var out any
	if gNativeMigrateApply {
		res := buildAndApplyNativeMigrate(gNativeMigrateSourceProfile, gNativeMigrateSourceDayRoot,
			gNativeMigrateTargetProfile, gNativeMigrateTargetDayRoot)
		out = res
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		if res.OK && res.Applied {
			return 0
		}
		return 1
	}
	plan := buildNativeMigratePlan(gNativeMigrateSourceProfile, gNativeMigrateSourceDayRoot,
		gNativeMigrateTargetProfile, gNativeMigrateTargetDayRoot)
	out = plan
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
	if plan.OK {
		return 0
	}
	return 2
}

// 迁移对象：只列举业务端会读的固定相对路径，绝不接受调用方传入任意路径。
type nativeMigrateSpec struct {
	ID       string
	Kind     string // persona / sessions / memory / world
	Label    string
	Rel      string   // 相对 profile 或 day root 的固定路径
	AltRels  []string // 旧版布局的等价回退路径（同一目标位置按源实际相对路径落位）
	Scope    string   // profile / day / authority
	Dir      bool
	Required bool
}

// 日常 M0 证据、控制账本与独立 authority ledger 必须整组迁移：
// authority 是擦除/纠错的独立底账，丢了它或只复制一半都会让旧决定失效。
var nativeMigrateMemoryGroup = []string{
	"day_memory_evidence",
	"day_memory_controls",
	"day_memory_authority",
	"day_memory_authority_floor",
}

func nativeMigrateMemoryGroupSet() map[string]bool {
	set := make(map[string]bool, len(nativeMigrateMemoryGroup))
	for _, id := range nativeMigrateMemoryGroup {
		set[id] = true
	}
	return set
}

func nativeMigrateSpecs() []nativeMigrateSpec {
	return []nativeMigrateSpec{
		{ID: "persona_identity", Kind: "persona", Label: "个体称呼与代词", Rel: ".nyairo-desktop.json", Scope: "profile"},
		{ID: "persona_soul", Kind: "persona", Label: "人格 SOUL.md", Rel: "SOUL.md", Scope: "profile"},
		{ID: "session_db", Kind: "sessions", Label: "会话消息库 state.db", Rel: "state.db", Scope: "profile"},
		{ID: "session_current", Kind: "sessions", Label: "当前会话指针", Rel: ".nyairo-session.json", Scope: "profile"},
		{ID: "session_titles", Kind: "sessions", Label: "会话标题", Rel: ".nyairo-sessions-meta.json", Scope: "profile"},
		{ID: "session_dir", Kind: "sessions", Label: "Hermes 会话目录", Rel: "sessions", Scope: "profile", Dir: true},
		{ID: "memory_chiyo", Kind: "memory", Label: "Chiyo 长期记忆", Rel: filepath.Join("chiyo", "state", "memory"), Scope: "profile", Dir: true},
		{ID: "memory_hermes", Kind: "memory", Label: "Hermes 长期记忆", Rel: "memories", Scope: "profile", Dir: true},
		// v0.9.2 真实 day 根：M0 证据与控制账本在 one-day/life/memory/，
		// authority 底账在 day 根同级的 day-memory-authority/。四件一起迁移。
		{ID: "day_memory_evidence", Kind: "memory", Label: "日常 M0 证据库 evidence.db", Rel: filepath.Join("one-day", "life", "memory", "evidence.db"), Scope: "day"},
		{ID: "day_memory_controls", Kind: "memory", Label: "记忆控制账本 controls.db", Rel: filepath.Join("one-day", "life", "memory", "controls.db"), Scope: "day"},
		{ID: "day_memory_authority", Kind: "memory", Label: "独立记忆授权底账 authority.db", Rel: "authority.db", Scope: "authority"},
		{ID: "day_memory_authority_floor", Kind: "memory", Label: "授权底账当日水位 floor.json", Rel: "authority.db.floor.json", Scope: "authority"},
		{ID: "world_state", Kind: "world", Label: "世界状态", Rel: filepath.Join("data", "world", "world_state.json"), AltRels: []string{filepath.Join("one-day", "world-home", "data", "world", "world_state.json")}, Scope: "day", Required: true},
		{ID: "world_timeline", Kind: "world", Label: "世界时间线", Rel: filepath.Join("data", "world", "world_timeline.json"), AltRels: []string{filepath.Join("one-day", "world-home", "data", "world", "world_timeline.json")}, Scope: "day"},
		{ID: "world_journey", Kind: "world", Label: "世界旅途记录", Rel: filepath.Join("data", "world", "world_journey.json"), AltRels: []string{filepath.Join("one-day", "world-home", "data", "world", "world_journey.json")}, Scope: "day"},
	}
}

type nativeMigrateObject struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Label         string `json:"label"`
	Scope         string `json:"scope"`
	Rel           string `json:"rel"`
	SourcePath    string `json:"source_path"`
	TargetPath    string `json:"target_path"`
	IsDir         bool   `json:"is_dir"`
	Required      bool   `json:"required"`
	Present       bool   `json:"present"`
	Bytes         int64  `json:"bytes"`
	FileCount     int    `json:"file_count,omitempty"`
	TargetPresent bool   `json:"target_present"`
	Status        string `json:"status"`
	Note          string `json:"note,omitempty"`
	ReadbackOK    bool   `json:"readback_ok,omitempty"`
	Readback      any    `json:"readback,omitempty"`
}

type nativeMigratePlan struct {
	OK            bool                  `json:"ok"`
	Action        string                `json:"action"`
	SourceProfile string                `json:"source_profile"`
	SourceDayRoot string                `json:"source_day_root"`
	TargetProfile string                `json:"target_profile"`
	TargetDayRoot string                `json:"target_day_root"`
	Objects       []nativeMigrateObject `json:"objects"`
	Covered       []string              `json:"covered"`
	Uncovered     []string              `json:"uncovered"`
	Warnings      []string              `json:"warnings"`
	CanApply      bool                  `json:"can_apply"`
	Error         string                `json:"error,omitempty"`
}

type nativeMigrateResult struct {
	nativeMigratePlan
	Applied    bool     `json:"applied"`
	AppliedAt  string   `json:"applied_at,omitempty"`
	Verified   []string `json:"verified"`
	StagingDir string   `json:"staging_dir,omitempty"`
}

var nativeMigrateUncovered = []string{
	"config.yaml 与模型设置：不复制，需在新设备按当前原生配置重新填写",
	" .env / auth / channel_directory 等凭据与通道：不复制，避免携带真实密钥",
	"plugins / cache / logs / locks：运行时生成，不复制",
	"day 的 instance.json / 端口 / pid / 授权凭据：旧实例运行态，不复制；迁移后由原生重新初始化并重新授权",
	"生活、供应与编辑器运行状态：不在本迁移范围，需原生 day 服务另行恢复",
	"日常 M0 证据、控制账本与 authority 只在源四件齐全时整组迁移；缺一即拒绝，绝不只搬证据或丢掉底账",
}

func nativeMigratePath(label, p string) (string, error) {
	p = strings.TrimSpace(p)
	if err := validateNativePath(label, p); err != nil {
		return "", err
	}
	return filepath.Clean(p), nil
}

func nativeMigrateOverlap(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if strings.EqualFold(a, b) {
		return true
	}
	inside := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		if err != nil {
			return false
		}
		return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
	}
	return inside(a, b) || inside(b, a)
}

func nativeMigrateLstatRegular(p string) (os.FileInfo, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("源包含符号链接，已拒绝")
	}
	return fi, nil
}

func nativeMigrateDirStats(dir string) (files int, bytes int64, err error) {
	walkErr := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return iErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("源包含符号链接，已拒绝")
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if nativeMigrateSkipRuntimeFile(d.Name()) {
			return nil
		}
		files++
		bytes += info.Size()
		if files > nativeMigrateMaxFiles || bytes > nativeMigrateMaxTotalBytes {
			return errors.New("源目录文件数或体积超出迁移上限")
		}
		return nil
	})
	return files, bytes, walkErr
}

func nativeMigrateSkipRuntimeFile(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".lock") || strings.HasSuffix(lower, ".pid") ||
		lower == "gateway.pid" || lower == ".nyairo-gateway.lock"
}

// authority 底账按 v0.9.2 约定放在 day 根同级的 day-memory-authority/，
// 属于独立 retained 目录，不能塞回 day 实例的备份集里。
func nativeMigrateAuthorityRoot(dayRoot string) string {
	dayRoot = strings.TrimSpace(dayRoot)
	if dayRoot == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Clean(dayRoot)), "day-memory-authority")
}

func nativeMigrateIsSQLiteID(id string) bool {
	switch id {
	case "day_memory_evidence", "day_memory_controls", "day_memory_authority":
		return true
	}
	return false
}

// 源仍带 -wal/-shm 说明可能有未合并事务或进程仍持有它；这种源不足以当作已停止的离线档。
func nativeMigrateRejectLiveSQLite(obj *nativeMigrateObject) {
	if !nativeMigrateIsSQLiteID(obj.ID) {
		return
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(obj.SourcePath + suffix); err == nil {
			obj.Status = "invalid"
			obj.Note = "源数据库旁存在 " + suffix + "，疑似仍在运行或未完全落盘，拒绝迁移"
			return
		}
	}
}

// 选第一条实际存在的固定相对路径；旧版 day 把世界放在 one-day/world-home 下。
func nativeMigrateResolveSource(spec nativeMigrateSpec, srcRoot string) (rel, path string, fi os.FileInfo, err error) {
	rels := append([]string{spec.Rel}, spec.AltRels...)
	var firstErr error
	for _, r := range rels {
		p := filepath.Join(srcRoot, r)
		info, lErr := nativeMigrateLstatRegular(p)
		if lErr == nil {
			return r, p, info, nil
		}
		if firstErr == nil {
			firstErr = lErr
		}
		if !os.IsNotExist(lErr) {
			// 符号链接/权限等异常不继续回退，按该路径报错。
			return r, p, nil, lErr
		}
	}
	return spec.Rel, filepath.Join(srcRoot, spec.Rel), nil, firstErr
}

// 读旧 day 的 one-day/instance.json，确认它引用的 M0/控制/authority 正是我们迁移的固定位置。
// 只做后缀核对：绝不采用文件里的 WSL 绝对路径、端口、pid 或授权凭据。
func nativeMigrateCheckInstancePaths(dayRoot string) error {
	if strings.TrimSpace(dayRoot) == "" {
		return nil
	}
	path := filepath.Join(dayRoot, "one-day", "instance.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("读取 %s 失败：%s", path, shortErr(err))
	}
	var doc struct {
		Environment map[string]string `json:"environment"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("one-day/instance.json 不是合法 JSON：%s", shortErr(err))
	}
	checks := []struct {
		key      string
		wantTail string
	}{
		{"NYA02_MEMORY_DB", "/one-day/life/memory/evidence.db"},
		{"NYA02_MEMORY_CONTROLS_DB", "/one-day/life/memory/controls.db"},
		{"NYA02_MEMORY_AUTHORITY_DB", "/day-memory-authority/authority.db"},
	}
	for _, c := range checks {
		value := strings.TrimSpace(doc.Environment[c.key])
		if value == "" {
			continue
		}
		norm := strings.ReplaceAll(value, "\\", "/")
		if !strings.HasSuffix(norm, c.wantTail) {
			return fmt.Errorf("%s 指向 %q，与 v0.9.2 固定布局 %q 不一致，拒绝按猜测迁移", c.key, value, c.wantTail)
		}
	}
	return nil
}

// 从固定白名单里找出实际要用的源/目标根。authority 使用 day 根的同级目录。
func nativeMigrateScopeRoots(scope, srcProfile, srcDay, dstProfile, dstDay string) (string, string) {
	switch scope {
	case "profile":
		return srcProfile, dstProfile
	case "day":
		return srcDay, dstDay
	case "authority":
		return nativeMigrateAuthorityRoot(srcDay), nativeMigrateAuthorityRoot(dstDay)
	}
	return "", ""
}

func nativeMigrateTargetFileReplaceable(id, path string) (bool, string) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, ""
	}
	if fi.IsDir() {
		return false, ""
	}
	switch id {
	case "persona_soul":
		b, rErr := os.ReadFile(path)
		if rErr != nil {
			return false, ""
		}
		if strings.TrimSpace(string(b)) == "" || isStockSOUL(string(b)) {
			return true, "目标只有出厂 SOUL.md，可安全替换"
		}
	case "persona_identity":
		b, rErr := os.ReadFile(path)
		if rErr != nil {
			return false, ""
		}
		var idn Identity
		if json.Unmarshal(b, &idn) == nil {
			if strings.TrimSpace(idn.Name) == "" || (idn.Name == defaultName && strings.TrimSpace(idn.SOULHash) == "") {
				return true, "目标只有默认称呼，可安全替换"
			}
		}
	}
	return false, ""
}

func nativeMigrateTargetDirReplaceable(path string) (bool, string) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, ""
	}
	if !fi.IsDir() {
		return false, ""
	}
	entries, rErr := os.ReadDir(path)
	if rErr == nil && len(entries) == 0 {
		return true, "目标目录为空，可安全就位"
	}
	return false, ""
}

func scanNativeMigrateObject(spec nativeMigrateSpec, srcRoot, dstRoot string) nativeMigrateObject {
	obj := nativeMigrateObject{
		ID: spec.ID, Kind: spec.Kind, Label: spec.Label, Scope: spec.Scope,
		Rel: spec.Rel, IsDir: spec.Dir, Required: spec.Required,
	}
	if srcRoot == "" {
		obj.Status = "missing"
		obj.Note = "未提供源目录"
		return obj
	}
	rel, srcPath, fi, err := nativeMigrateResolveSource(spec, srcRoot)
	obj.Rel = rel
	obj.SourcePath = srcPath
	obj.TargetPath = filepath.Join(dstRoot, rel)
	if err != nil {
		obj.Status = "missing"
		if !os.IsNotExist(err) {
			obj.Status = "invalid"
			obj.Note = shortErr(err)
		}
		return obj
	}
	if spec.Dir != fi.IsDir() {
		obj.Status = "invalid"
		obj.Note = "源对象类型与预期不符"
		return obj
	}
	obj.Present = true
	if !spec.Dir {
		nativeMigrateRejectLiveSQLite(&obj)
		if obj.Status == "invalid" {
			return obj
		}
	}
	if spec.Dir {
		files, bytes, dErr := nativeMigrateDirStats(obj.SourcePath)
		if dErr != nil {
			obj.Status = "invalid"
			obj.Note = shortErr(dErr)
			return obj
		}
		obj.FileCount = files
		obj.Bytes = bytes
		if files == 0 {
			obj.Status = "missing"
			obj.Note = "源目录没有可迁移文件"
			return obj
		}
	} else {
		obj.Bytes = fi.Size()
		if fi.Size() == 0 {
			obj.Status = "missing"
			obj.Note = "源文件为空"
			return obj
		}
	}

	// 目标已有非默认内容：标记不覆盖。
	if spec.Dir {
		if replaceable, note := nativeMigrateTargetDirReplaceable(obj.TargetPath); replaceable {
			obj.Note = note
		} else if _, tErr := os.Lstat(obj.TargetPath); tErr == nil {
			obj.TargetPresent = true
		}
	} else {
		if replaceable, note := nativeMigrateTargetFileReplaceable(spec.ID, obj.TargetPath); replaceable {
			obj.Note = note
		} else if _, tErr := os.Lstat(obj.TargetPath); tErr == nil {
			obj.TargetPresent = true
		}
	}

	if obj.TargetPresent {
		obj.Status = "target_present"
		obj.Note = "目标已有内容，保持不覆盖"
	} else {
		obj.Status = "ready"
	}
	return obj
}

func buildNativeMigratePlan(sourceProfile, sourceDayRoot, targetProfile, targetDayRoot string) nativeMigratePlan {
	plan := nativeMigratePlan{
		Action:        "preview",
		SourceProfile: sourceProfile,
		SourceDayRoot: sourceDayRoot,
		TargetProfile: targetProfile,
		TargetDayRoot: targetDayRoot,
		Covered:       []string{},
		Uncovered:     append([]string(nil), nativeMigrateUncovered...),
		Warnings:      []string{},
	}
	fail := func(msg string) nativeMigratePlan {
		plan.OK = false
		plan.Error = msg
		plan.CanApply = false
		return plan
	}

	sp, err := nativeMigratePath("源档案目录", sourceProfile)
	if err != nil {
		return fail(err.Error())
	}
	tp, err := nativeMigratePath("目标档案目录", targetProfile)
	if err != nil {
		return fail(err.Error())
	}
	if nativeMigrateOverlap(sp, tp) {
		return fail("源档案与目标档案不能是同一目录或互相包含")
	}
	if fi, err := os.Stat(sp); err != nil || !fi.IsDir() {
		return fail("源档案目录不存在或不是目录：" + sp)
	}
	plan.SourceProfile, plan.TargetProfile = sp, tp

	sd := ""
	if strings.TrimSpace(sourceDayRoot) != "" {
		sd, err = nativeMigratePath("源 day 根", sourceDayRoot)
		if err != nil {
			return fail(err.Error())
		}
		if nativeMigrateOverlap(sd, tp) || nativeMigrateOverlap(sd, sp) {
			return fail("源 day 根不能与源/目标档案目录互相包含")
		}
		if fi, sErr := os.Stat(sd); sErr != nil || !fi.IsDir() {
			return fail("源 day 根不存在或不是目录：" + sd)
		}
		plan.SourceDayRoot = sd
	}
	td := ""
	if strings.TrimSpace(targetDayRoot) != "" {
		td, err = nativeMigratePath("目标 day 根", targetDayRoot)
		if err != nil {
			return fail(err.Error())
		}
		if nativeMigrateOverlap(td, tp) {
			return fail("目标 day 根不能与目标档案目录互相包含")
		}
		plan.TargetDayRoot = td
	}
	if sd != "" && td != "" && nativeMigrateOverlap(sd, td) {
		return fail("源 day 根与目标 day 根不能是同一目录或互相包含")
	}
	if sd != "" && td != "" {
		sa := nativeMigrateAuthorityRoot(sd)
		ta := nativeMigrateAuthorityRoot(td)
		if nativeMigrateOverlap(sa, ta) {
			return fail("源 authority 与目标 authority 不能是同一目录或互相包含")
		}
		for _, other := range []string{sp, tp, sd, td, nativeMigrateAuthorityRoot(td)} {
			if other != "" && nativeMigrateOverlap(sa, other) {
				return fail("源 authority 目录不能与源/目标档案或 day 目录互相包含")
			}
		}
		for _, other := range []string{sp, tp, sd, td} {
			if other != "" && nativeMigrateOverlap(ta, other) {
				return fail("目标 authority 目录不能与源/目标档案或 day 目录互相包含")
			}
		}
	}
	if sd == "" {
		plan.Warnings = append(plan.Warnings, "未提供源 day 根：世界状态与日常记忆不会迁移")
	}
	if td == "" {
		plan.Warnings = append(plan.Warnings, "未提供目标 day 根：世界状态与日常记忆不会迁移")
	}
	if err := nativeMigrateCheckInstancePaths(sd); err != nil {
		return fail(err.Error())
	}

	ready := 0
	kindSeen := map[string]bool{}
	byID := map[string]nativeMigrateObject{}
	for _, spec := range nativeMigrateSpecs() {
		srcRoot, dstRoot := nativeMigrateScopeRoots(spec.Scope, sp, sd, tp, td)
		if srcRoot == "" || dstRoot == "" {
			obj := nativeMigrateObject{ID: spec.ID, Kind: spec.Kind, Label: spec.Label, Scope: spec.Scope, Rel: spec.Rel, IsDir: spec.Dir, Required: spec.Required, Status: "missing", Note: "未提供对应目录"}
			plan.Objects = append(plan.Objects, obj)
			byID[spec.ID] = obj
			continue
		}
		obj := scanNativeMigrateObject(spec, srcRoot, dstRoot)
		plan.Objects = append(plan.Objects, obj)
		byID[obj.ID] = obj
		if obj.Status == "ready" {
			ready++
			kindSeen[obj.Kind] = true
		}
		if obj.Status == "invalid" {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s：%s", obj.Label, obj.Note))
		}
		if obj.Required && !obj.Present {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("必需对象缺失：%s", obj.Label))
		}
	}
	for _, k := range []string{"persona", "sessions", "memory", "world"} {
		if kindSeen[k] {
			plan.Covered = append(plan.Covered, k)
		}
	}

	// M0 证据、控制账本、authority 底账与 floor 必须整组存在。
	// 部分存在说明旧档不完整或路径被改过：拒绝，而不是只搬一半后声称完整。
	if sd != "" && td != "" {
		present := 0
		for _, id := range nativeMigrateMemoryGroup {
			if byID[id].Present {
				present++
			}
		}
		if present > 0 && present < len(nativeMigrateMemoryGroup) {
			missing := []string{}
			for _, id := range nativeMigrateMemoryGroup {
				if !byID[id].Present {
					missing = append(missing, byID[id].Label)
				}
			}
			return fail("日常记忆组不完整，拒绝迁移：缺少 " + strings.Join(missing, "、"))
		}
		for _, id := range nativeMigrateMemoryGroup {
			if byID[id].Status == "invalid" {
				return fail("日常记忆组不可用，拒绝迁移：" + byID[id].Label + "：" + byID[id].Note)
			}
		}
	}

	plan.OK = true
	plan.CanApply = ready > 0
	if ready == 0 {
		plan.Warnings = append(plan.Warnings, "没有可迁移对象（源档案为空或目标均已存在）")
	}
	return plan
}

func nativeMigrateRandomSuffix(now time.Time) string {
	return fmt.Sprintf("%d-%d", now.UnixNano(), os.Getpid())
}

func nativeMigrateCopyFile(src, dst string, maxBytes int64) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return 0, err
	}
	if fi.Size() > maxBytes {
		return 0, errors.New("文件超过迁移上限")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	n, cpErr := io.Copy(out, io.LimitReader(in, maxBytes+1))
	closeErr := out.Close()
	if cpErr != nil {
		return n, cpErr
	}
	if closeErr != nil {
		return n, closeErr
	}
	if n > maxBytes {
		return n, errors.New("文件超过迁移上限")
	}
	return n, nil
}

func nativeMigrateCopyTree(srcDir, stageDir string) (int, int64, error) {
	files := 0
	var total int64
	err := filepath.WalkDir(srcDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return iErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("源包含符号链接，已拒绝")
		}
		if !info.Mode().IsRegular() || nativeMigrateSkipRuntimeFile(d.Name()) {
			return nil
		}
		rel, rErr := filepath.Rel(srcDir, p)
		if rErr != nil {
			return rErr
		}
		n, cErr := nativeMigrateCopyFile(p, filepath.Join(stageDir, rel), nativeMigrateMaxFileBytes)
		if cErr != nil {
			return cErr
		}
		files++
		total += n
		if files > nativeMigrateMaxFiles || total > nativeMigrateMaxTotalBytes {
			return errors.New("源目录文件数或体积超出迁移上限")
		}
		return nil
	})
	return files, total, err
}

func nativeMigrateStageObject(obj nativeMigrateObject, stagePath string) (int64, int, error) {
	if obj.IsDir {
		files, total, err := nativeMigrateCopyTree(obj.SourcePath, stagePath)
		if err != nil {
			return total, files, err
		}
		if files != obj.FileCount {
			return total, files, fmt.Errorf("暂存文件数与源不一致：%d/%d", files, obj.FileCount)
		}
		return total, files, nil
	}
	if obj.ID == "persona_soul" {
		raw, err := os.ReadFile(obj.SourcePath)
		if err != nil {
			return 0, 0, err
		}
		clean := sanitizeSOULForSuitcase(string(raw))
		if strings.TrimSpace(clean) == "" {
			return 0, 0, errors.New("清洗后的 SOUL.md 为空")
		}
		if err := os.MkdirAll(filepath.Dir(stagePath), 0o700); err != nil {
			return 0, 0, err
		}
		if err := os.WriteFile(stagePath, []byte(clean), 0o600); err != nil {
			return 0, 0, err
		}
		return int64(len(clean)), 1, nil
	}
	n, err := nativeMigrateCopyFile(obj.SourcePath, stagePath, nativeMigrateMaxFileBytes)
	if err != nil {
		return n, 0, err
	}
	if n != obj.Bytes {
		return n, 0, fmt.Errorf("暂存大小与源不一致：%d/%d", n, obj.Bytes)
	}
	return n, 1, nil
}

func nativeMigratePlaceFile(staged, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.nyairo-migrate-tmp-%d", dest, os.Getpid())
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := nativeMigrateCopyFile(staged, tmp, nativeMigrateMaxFileBytes); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		// Windows 上目标可能仍存在（库存默认文件）；显式移除后重试一次。
		if rmErr := os.Remove(dest); rmErr == nil {
			if retry := os.Rename(tmp, dest); retry == nil {
				return nil
			}
		}
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func nativeMigratePlaceDir(staged, dest string) error {
	if fi, err := os.Lstat(dest); err == nil {
		if !fi.IsDir() {
			return errors.New("目标路径不是目录")
		}
		entries, rErr := os.ReadDir(dest)
		if rErr != nil || len(entries) > 0 {
			return errors.New("目标目录已有内容")
		}
		if rmErr := os.Remove(dest); rmErr != nil {
			return rmErr
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	if err := os.Rename(staged, dest); err == nil {
		return nil
	}
	// 跨卷兜底：逐文件复制后再落位。
	if _, _, err := nativeMigrateCopyTree(staged, dest); err != nil {
		return err
	}
	return nil
}

func nativeMigrateOpenReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA query_only=ON"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func nativeMigrateQueryInt(db *sql.DB, query string) (int64, error) {
	var n int64
	if err := db.QueryRow(query).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func nativeMigrateAuthorityHead(db *sql.DB) (seq int64, digest string, err error) {
	err = db.QueryRow("SELECT seq, digest FROM authority_head WHERE id=1").Scan(&seq, &digest)
	return seq, digest, err
}

type nativeMigrateFloor struct {
	Seq        int64  `json:"seq"`
	HeadDigest string `json:"head_digest"`
}

func nativeMigrateReadback(obj nativeMigrateObject) (bool, any) {
	fi, err := os.Lstat(obj.TargetPath)
	if err != nil {
		return false, nil
	}
	if obj.IsDir {
		files, bytes, dErr := nativeMigrateDirStats(obj.TargetPath)
		if dErr != nil || files == 0 {
			return false, nil
		}
		return true, map[string]any{"files": files, "bytes": bytes}
	}
	if !fi.Mode().IsRegular() || fi.Size() == 0 {
		return false, nil
	}
	info := map[string]any{"bytes": fi.Size()}
	switch obj.ID {
	case "persona_identity":
		if b, rErr := os.ReadFile(obj.TargetPath); rErr == nil {
			var idn Identity
			if json.Unmarshal(b, &idn) == nil {
				info["name"] = idn.Name
				info["pronoun"] = idn.Pronoun
			}
		}
	case "persona_soul":
		if b, rErr := os.ReadFile(obj.TargetPath); rErr == nil {
			line := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
			info["first_line"] = truncateRunes(line, 80)
			info["sanitized"] = true
		}
	case "day_memory_evidence", "day_memory_controls", "day_memory_authority":
		db, oErr := nativeMigrateOpenReadOnly(obj.TargetPath)
		if oErr != nil {
			info["sqlite_error"] = shortErr(oErr)
			return false, info
		}
		defer db.Close()
		switch obj.ID {
		case "day_memory_evidence":
			events, qErr := nativeMigrateQueryInt(db, "SELECT count(*) FROM evidence_events")
			if qErr != nil {
				info["sqlite_error"] = shortErr(qErr)
				return false, info
			}
			erased, _ := nativeMigrateQueryInt(db, "SELECT count(*) FROM evidence_events WHERE payload_erased=1")
			info["events"] = events
			info["erased"] = erased
		case "day_memory_controls":
			controls, qErr := nativeMigrateQueryInt(db, "SELECT count(*) FROM memory_controls")
			if qErr != nil {
				info["sqlite_error"] = shortErr(qErr)
				return false, info
			}
			erasures, _ := nativeMigrateQueryInt(db, "SELECT count(*) FROM memory_erasures")
			info["controls"] = controls
			info["erasures"] = erasures
		case "day_memory_authority":
			seq, digest, qErr := nativeMigrateAuthorityHead(db)
			if qErr != nil {
				info["sqlite_error"] = shortErr(qErr)
				return false, info
			}
			records, _ := nativeMigrateQueryInt(db, "SELECT count(*) FROM authority_records")
			info["seq"] = seq
			info["head_digest"] = digest
			info["records"] = records
		}
	case "day_memory_authority_floor":
		b, rErr := os.ReadFile(obj.TargetPath)
		if rErr != nil {
			return false, info
		}
		var floor nativeMigrateFloor
		if json.Unmarshal(b, &floor) != nil {
			info["floor_error"] = "floor.json 不是合法 JSON"
			return false, info
		}
		info["floor_seq"] = floor.Seq
		info["floor_digest"] = floor.HeadDigest
		authorityPath := filepath.Join(filepath.Dir(obj.TargetPath), "authority.db")
		db, oErr := nativeMigrateOpenReadOnly(authorityPath)
		if oErr != nil {
			info["authority_error"] = shortErr(oErr)
			return false, info
		}
		defer db.Close()
		seq, digest, qErr := nativeMigrateAuthorityHead(db)
		if qErr != nil {
			info["authority_error"] = shortErr(qErr)
			return false, info
		}
		info["head_seq"] = seq
		info["head_digest"] = digest
		if floor.Seq < seq || (floor.HeadDigest != "" && !strings.EqualFold(floor.HeadDigest, digest)) {
			info["group_mismatch"] = "floor 低于或不同于 authority head"
			return false, info
		}
	case "world_state":
		if b, rErr := os.ReadFile(obj.TargetPath); rErr == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				info["world_id"] = m["world_id"]
				info["revision"] = m["revision"]
				if loc, ok := m["location"].(map[string]any); ok {
					info["place_id"] = loc["place_id"]
					info["area_id"] = loc["area_id"]
				}
				if ms, ok := m["move_state"].(map[string]any); ok {
					info["location_id"] = ms["world_location_id"]
					info["scene_id"] = ms["world_scene_id"]
				}
			} else {
				return false, info
			}
		}
	}
	return true, info
}

func applyNativeMigratePlan(plan nativeMigratePlan, now time.Time) nativeMigrateResult {
	res := nativeMigrateResult{nativeMigratePlan: plan, Verified: []string{}}
	res.Action = "apply"
	// 预览里用的是 target_present / missing；apply 结果明确写成 skipped_*。
	for i := range res.Objects {
		switch res.Objects[i].Status {
		case "target_present":
			res.Objects[i].Status = "skipped_target_present"
		case "missing":
			res.Objects[i].Status = "skipped_missing"
		}
	}
	if !plan.CanApply {
		res.OK = false
		if res.Error == "" {
			res.Error = "没有可迁移对象"
		}
		return res
	}

	suffix := nativeMigrateRandomSuffix(now)
	stageProfile := filepath.Join(filepath.Dir(plan.TargetProfile), ".nyairo-migrate-profile-"+suffix)
	stageDay := ""
	stageAuthority := ""
	if plan.TargetDayRoot != "" {
		stageDay = filepath.Join(filepath.Dir(plan.TargetDayRoot), ".nyairo-migrate-day-"+suffix)
		stageAuthority = filepath.Join(filepath.Dir(plan.TargetDayRoot), ".nyairo-migrate-authority-"+suffix)
	}
	staged := map[string]string{}
	cleanup := func() {
		_ = os.RemoveAll(stageProfile)
		if stageDay != "" {
			_ = os.RemoveAll(stageDay)
		}
		if stageAuthority != "" {
			_ = os.RemoveAll(stageAuthority)
		}
	}
	defer cleanup()

	// 1) 先把所有 ready 对象完整复制到暂存目录；任何一步失败都不动目标。
	for i := range res.Objects {
		obj := &res.Objects[i]
		if obj.Status != "ready" {
			continue
		}
		stageRoot := stageProfile
		switch obj.Scope {
		case "day":
			stageRoot = stageDay
		case "authority":
			stageRoot = stageAuthority
		}
		stagePath := filepath.Join(stageRoot, obj.ID)
		_, _, err := nativeMigrateStageObject(*obj, stagePath)
		if err != nil {
			res.OK = false
			res.Error = fmt.Sprintf("暂存 %s 失败：%s", obj.Label, shortErr(err))
			obj.Status = "failed"
			obj.Note = res.Error
			return res // 目标尚未动过
		}
		staged[obj.ID] = stagePath
	}

	// 2) 暂存全部成功后才逐个就位；目标已有非默认内容一律跳过。
	group := nativeMigrateMemoryGroupSet()
	groupBlocked := false
	for i := range res.Objects {
		if group[res.Objects[i].ID] && res.Objects[i].Status != "ready" {
			groupBlocked = true
			break
		}
	}
	if groupBlocked {
		blockedReady := false
		for i := range res.Objects {
			if group[res.Objects[i].ID] && res.Objects[i].Status == "ready" {
				res.Objects[i].Status = "skipped_group_incomplete"
				res.Objects[i].Note = "日常记忆组的目标不完整（部分已存在），整组保持不覆盖"
				blockedReady = true
			}
		}
		if blockedReady {
			res.OK = false
			res.Error = "日常记忆组的目标不完整（部分已存在），整组未覆盖"
		}
	}

	placedGroup := []string{}
	rollbackGroup := func() {
		for _, id := range placedGroup {
			for i := range res.Objects {
				if res.Objects[i].ID != id {
					continue
				}
				if rmErr := os.Remove(res.Objects[i].TargetPath); rmErr == nil || os.IsNotExist(rmErr) {
					res.Objects[i].Status = "rolled_back"
					res.Objects[i].Note = "同组另一件就位失败，已撤回本件"
				}
			}
		}
		placedGroup = nil
	}

	for i := range res.Objects {
		obj := &res.Objects[i]
		stagePath, ok := staged[obj.ID]
		if !ok || obj.Status != "ready" {
			continue
		}
		// 就位前再核一次目标：预览之后新出现的内容同样不覆盖。
		if obj.IsDir {
			if fi, statErr := os.Lstat(obj.TargetPath); statErr == nil && fi.IsDir() {
				if entries, rErr := os.ReadDir(obj.TargetPath); rErr != nil || len(entries) > 0 {
					obj.Status = "skipped_target_present"
					obj.Note = "目标目录已有内容，保持不覆盖"
					continue
				}
			}
		} else if _, statErr := os.Lstat(obj.TargetPath); statErr == nil {
			if replaceable, _ := nativeMigrateTargetFileReplaceable(obj.ID, obj.TargetPath); !replaceable {
				obj.Status = "skipped_target_present"
				obj.Note = "目标文件已存在，保持不覆盖"
				continue
			}
		}
		var placeErr error
		if obj.IsDir {
			placeErr = nativeMigratePlaceDir(stagePath, obj.TargetPath)
		} else {
			placeErr = nativeMigratePlaceFile(stagePath, obj.TargetPath)
		}
		if placeErr != nil {
			obj.Status = "failed"
			obj.Note = shortErr(placeErr)
			res.OK = false
			if group[obj.ID] {
				rollbackGroup()
			}
			if res.Error == "" {
				res.Error = fmt.Sprintf("就位 %s 失败：%s", obj.Label, shortErr(placeErr))
			}
			continue
		}
		obj.Status = "copied"
		obj.Note = "已暂存核对后就位"
		if group[obj.ID] {
			placedGroup = append(placedGroup, obj.ID)
		}
	}
	for i := range res.Objects {
		if res.Objects[i].Status == "copied" {
			res.Applied = true
			break
		}
	}

	// 3) 读回校验（只看业务端实际会读的内容）。
	for i := range res.Objects {
		obj := &res.Objects[i]
		if obj.Status != "copied" {
			continue
		}
		ok, detail := nativeMigrateReadback(*obj)
		obj.ReadbackOK = ok
		obj.Readback = detail
		if ok {
			res.Verified = append(res.Verified, obj.ID)
		} else {
			res.OK = false
			if res.Error == "" {
				res.Error = fmt.Sprintf("读回校验失败：%s", obj.Label)
			}
		}
	}
	sort.Strings(res.Verified)
	if len(res.Verified) > 0 {
		res.AppliedAt = now.UTC().Format(time.RFC3339)
		res.StagingDir = stageProfile // 仅用于报告；函数返回前已清理
	}
	return res
}

func buildAndApplyNativeMigrate(sourceProfile, sourceDayRoot, targetProfile, targetDayRoot string) nativeMigrateResult {
	plan := buildNativeMigratePlan(sourceProfile, sourceDayRoot, targetProfile, targetDayRoot)
	if plan.Error != "" && !plan.CanApply {
		return nativeMigrateResult{nativeMigratePlan: plan}
	}
	return applyNativeMigratePlan(plan, time.Now())
}

// ── HTTP 入口：/api/v07/native-migrate ────────────────────────────
//
// GET  ?source_profile=...&source_day_root=...&target_profile=...&target_day_root=...
// POST {action:"preview"|"apply", source_profile, source_day_root, target_profile, target_day_root}
func (d *Desktop) serveNativeMigrate(w http.ResponseWriter, r *http.Request) {
	sourceProfile := strings.TrimSpace(r.URL.Query().Get("source_profile"))
	sourceDay := strings.TrimSpace(r.URL.Query().Get("source_day_root"))
	targetProfile := strings.TrimSpace(r.URL.Query().Get("target_profile"))
	targetDay := strings.TrimSpace(r.URL.Query().Get("target_day_root"))
	action := "preview"

	if r.Method == http.MethodPost {
		var req struct {
			Action        string `json:"action"`
			SourceProfile string `json:"source_profile"`
			SourceDayRoot string `json:"source_day_root"`
			TargetProfile string `json:"target_profile"`
			TargetDayRoot string `json:"target_day_root"`
		}
		if !decodeStrictJSONObject(w, r, 256*1024, &req) {
			writePartnerV07JSON(w, 400, map[string]any{"ok": false, "error": "BAD_JSON"})
			return
		}
		action = strings.ToLower(strings.TrimSpace(req.Action))
		sourceProfile = strings.TrimSpace(req.SourceProfile)
		sourceDay = strings.TrimSpace(req.SourceDayRoot)
		targetProfile = strings.TrimSpace(req.TargetProfile)
		targetDay = strings.TrimSpace(req.TargetDayRoot)
	} else if r.Method != http.MethodGet {
		writePartnerV07JSON(w, 405, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED"})
		return
	}
	if action == "" {
		action = "preview"
	}
	if action != "preview" && action != "apply" {
		writePartnerV07JSON(w, 400, map[string]any{"ok": false, "error": "INVALID_ACTION", "reason": "仅支持 preview 或 apply"})
		return
	}
	// 目标缺省时使用当前原生配置；源必须显式给出，避免猜旧档案位置。
	if targetProfile == "" {
		targetProfile = d.cfg.Profile
	}
	if targetDay == "" {
		targetDay = d.cfg.DayRoot
	}
	if sourceProfile == "" {
		writePartnerV07JSON(w, 400, map[string]any{"ok": false, "error": "MISSING_SOURCE", "reason": "请提供已停止的旧档案目录 source_profile"})
		return
	}

	if action == "preview" {
		plan := buildNativeMigratePlan(sourceProfile, sourceDay, targetProfile, targetDay)
		writePartnerV07JSON(w, 200, plan)
		return
	}
	res := buildAndApplyNativeMigrate(sourceProfile, sourceDay, targetProfile, targetDay)
	code := 200
	if !res.OK {
		code = 409
	}
	writePartnerV07JSON(w, code, res)
}
