package main

// 原生离线迁移的单元测试。全部使用临时目录里的“旧 WSL 形状”假档案，
// 不执行 Python、不调用 wsl.exe、不读取真实档案或密钥。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// makeOldWSLShapedProfile 造一份旧版 WSL 形状的离线档案与 day 根。
func makeOldWSLShapedProfile(t *testing.T) (profile, dayRoot string) {
	t.Helper()
	base := filepath.Join(t.TempDir(), "旧档案 副本 with space")
	profile = filepath.Join(base, "profile 旧")
	dayRoot = filepath.Join(base, "day 旧")

	writeTestFile(t, filepath.Join(profile, ".nyairo-desktop.json"),
		`{"name":"阿澄","pronoun":"她","soul_hash":""}`)
	writeTestFile(t, filepath.Join(profile, "SOUL.md"),
		"# 阿澄\nFIRST-LINE-人格标记\n她喜欢雨天。\nAPI_KEY=sk-fakefakefakefakefake\nBearer abcdefghijklmnopqrstuvwxyz\n")
	writeTestFile(t, filepath.Join(profile, "state.db"),
		"SQLite format 3\x00-SESSION-DB-MARKER-阿澄")
	writeTestFile(t, filepath.Join(profile, ".nyairo-session.json"),
		`{"id":"nyairo-desktop","started_at":"2026-01-01T00:00:00Z"}`)
	writeTestFile(t, filepath.Join(profile, ".nyairo-sessions-meta.json"),
		`{"nyairo-desktop":"旧会话标题"}`)
	writeTestFile(t, filepath.Join(profile, "sessions", "s1.json"), `{"marker":"session-dir"}`)
	writeTestFile(t, filepath.Join(profile, "chiyo", "state", "memory", "evidence.sqlite"),
		"SQLITE-EVIDENCE-MARKER-长期记忆")
	writeTestFile(t, filepath.Join(profile, "memories", "2026-01-01.md"), "记忆片段：她记得那把伞。")

	// 这些文件必须被排除（凭据/通道/运行态）。
	writeTestFile(t, filepath.Join(profile, "config.yaml"),
		"model:\n  default: test\n  api_key: {{SECRET_zzzzzzzz}}\n")
	writeTestFile(t, filepath.Join(profile, ".env"), "API_SERVER_KEY={{SECRET_zzzzzzzz}}\n")
	writeTestFile(t, filepath.Join(profile, "channel_directory.json"), `{"secret":"x"}`)

	writeTestFile(t, filepath.Join(dayRoot, "data", "world", "world_state.json"),
		`{"initialized":true,"world_id":"shiomi_city","revision":7,"move_state":{"world_location_id":"convenience_store","world_scene_id":"convenience_store.shop"},"travel":{"status":"disabled"}}`)
	writeTestFile(t, filepath.Join(dayRoot, "data", "world", "world_timeline.json"),
		`[{"revision":7,"note":"旧世界时间线"}]`)
	writeTestFile(t, filepath.Join(dayRoot, "instance.json"), `{"pid":1234,"port":3831}`)
	return profile, dayRoot
}

func execTestSQLite(t *testing.T, path string, statements ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("exec %q on %s: %v", stmt, path, err)
		}
	}
}

func queryTestInt(t *testing.T, path, query string) int64 {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()
	var n int64
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("query %q on %s: %v", query, path, err)
	}
	return n
}

// makeRealV092Archive 造一份 v0.9.2 真实布局的旧档：
// day 世界在 one-day/world-home，M0/控制在 one-day/life/memory，
// authority 在 day 根同级的 day-memory-authority/。
func makeRealV092Archive(t *testing.T) (profile, dayRoot, authorityRoot string) {
	t.Helper()
	base := filepath.Join(t.TempDir(), "真实 v0.9.2 档 副本")
	profile = filepath.Join(base, "profile")
	dayRoot = filepath.Join(base, "day")
	authorityRoot = filepath.Join(base, "day-memory-authority")

	writeTestFile(t, filepath.Join(profile, "SOUL.md"), "# 角色设定\n\n我是迁移验收角色「凪浦信使」。\n")
	writeTestFile(t, filepath.Join(profile, "state.db"), "SQLite format 3\x00-WSL-V092-SESSION")
	writeTestFile(t, filepath.Join(profile, "sessions", "s.json"), `{"id":"native-migration-wsl-v092"}`)

	memDir := filepath.Join(dayRoot, "one-day", "life", "memory")
	execTestSQLite(t, filepath.Join(memDir, "evidence.db"),
		`CREATE TABLE evidence_events (event_id TEXT PRIMARY KEY, content TEXT NOT NULL, payload_erased INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO evidence_events(event_id,content,payload_erased) VALUES ('ev1','记忆迁移验收：海边旧日历 R7。',0)`)
	execTestSQLite(t, filepath.Join(memDir, "controls.db"),
		`CREATE TABLE memory_controls(operation_id TEXT PRIMARY KEY, owner TEXT NOT NULL, conversation TEXT NOT NULL, kind TEXT NOT NULL, target_event TEXT NOT NULL, replacement_event TEXT, fingerprint TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE memory_erasures(operation_id TEXT PRIMARY KEY, owner TEXT NOT NULL, conversation TEXT NOT NULL, event_ids_json TEXT NOT NULL, barrier_seq INTEGER NOT NULL, fingerprint TEXT NOT NULL, result_json TEXT NOT NULL, created_at TEXT NOT NULL)`)
	const headDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	execTestSQLite(t, filepath.Join(authorityRoot, "authority.db"),
		`CREATE TABLE authority_head(id INTEGER PRIMARY KEY CHECK(id=1), seq INTEGER NOT NULL, digest TEXT NOT NULL)`,
		`CREATE TABLE authority_records(seq INTEGER PRIMARY KEY, operation_id TEXT NOT NULL UNIQUE, owner TEXT NOT NULL, conversation TEXT NOT NULL, target_event TEXT NOT NULL, turn_id TEXT, blocked_event_ids TEXT NOT NULL, blocked_sources_json TEXT NOT NULL DEFAULT '[]', fingerprint TEXT NOT NULL, created_at TEXT NOT NULL, digest TEXT NOT NULL)`,
		fmt.Sprintf(`INSERT INTO authority_head(id,seq,digest) VALUES(1,2,'%s')`, headDigest))
	writeTestFile(t, filepath.Join(authorityRoot, "authority.db.floor.json"),
		fmt.Sprintf(`{"head_digest":%q,"seq":2,"updated_at":"2026-12-02T07:49:03Z"}`, headDigest))

	writeTestFile(t, filepath.Join(dayRoot, "one-day", "world-home", "data", "world", "world_state.json"),
		`{"facts":[],"location":{"area_id":"bar","place_id":"cafe"},"revision":5,"scene":{"revision":5,"scene_id":"cafe.bar"},"world_id":"daily_neighborhood_v1"}`)
	writeTestFile(t, filepath.Join(dayRoot, "one-day", "instance.json"), `{
  "environment": {
    "NYA02_MEMORY_DB": "/tmp/old/day/one-day/life/memory/evidence.db",
    "NYA02_MEMORY_CONTROLS_DB": "/tmp/old/day/one-day/life/memory/controls.db",
    "NYA02_MEMORY_AUTHORITY_DB": "/tmp/old/day-memory-authority/authority.db"
  },
  "pid": 4242,
  "port": 3831
}`)
	return profile, dayRoot, authorityRoot
}

func findMigrateObject(t *testing.T, objs []nativeMigrateObject, id string) nativeMigrateObject {
	t.Helper()
	for _, o := range objs {
		if o.ID == id {
			return o
		}
	}
	t.Fatalf("migration object %q not found", id)
	return nativeMigrateObject{}
}

func TestNativeMigrationPreviewZeroWrite(t *testing.T) {
	srcProfile, srcDay := makeOldWSLShapedProfile(t)
	dstProfile := filepath.Join(t.TempDir(), "新档案 目标")
	dstDay := filepath.Join(t.TempDir(), "新 day 目标")

	plan := buildNativeMigratePlan(srcProfile, srcDay, dstProfile, dstDay)
	if !plan.OK || !plan.CanApply {
		t.Fatalf("plan not applicable: %#v", plan)
	}
	if _, err := os.Stat(dstProfile); !os.IsNotExist(err) {
		t.Fatalf("preview created target profile (err=%v)", err)
	}
	if _, err := os.Stat(dstDay); !os.IsNotExist(err) {
		t.Fatalf("preview created target day root (err=%v)", err)
	}
	for _, id := range []string{"persona_identity", "persona_soul", "session_db", "memory_chiyo", "memory_hermes", "world_state"} {
		obj := findMigrateObject(t, plan.Objects, id)
		if !obj.Present || obj.Status != "ready" {
			t.Fatalf("%s not ready: %#v", id, obj)
		}
	}
	for _, k := range []string{"persona", "sessions", "memory", "world"} {
		found := false
		for _, c := range plan.Covered {
			if c == k {
				found = true
			}
		}
		if !found {
			t.Fatalf("covered missing %q: %v", k, plan.Covered)
		}
	}
}

func TestNativeMigrationApplyCopiesAllowedObjectsOnly(t *testing.T) {
	srcProfile, srcDay := makeOldWSLShapedProfile(t)
	dstProfile := filepath.Join(t.TempDir(), "新档案 目标")
	dstDay := filepath.Join(t.TempDir(), "新 day 目标")

	res := buildAndApplyNativeMigrate(srcProfile, srcDay, dstProfile, dstDay)
	if !res.OK || !res.Applied {
		b, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("apply failed: %s", b)
	}

	// 人设、会话、记忆、世界都能读回。
	for _, rel := range []string{
		".nyairo-desktop.json", "SOUL.md", "state.db", ".nyairo-session.json",
		".nyairo-sessions-meta.json", filepath.Join("sessions", "s1.json"),
		filepath.Join("chiyo", "state", "memory", "evidence.sqlite"),
		filepath.Join("memories", "2026-01-01.md"),
	} {
		p := filepath.Join(dstProfile, rel)
		fi, err := os.Stat(p)
		if err != nil || fi.Size() == 0 {
			t.Fatalf("expected migrated %s (err=%v)", rel, err)
		}
	}
	worldBytes, err := os.ReadFile(filepath.Join(dstDay, "data", "world", "world_state.json"))
	if err != nil {
		t.Fatalf("read migrated world: %v", err)
	}
	var world map[string]any
	if err := json.Unmarshal(worldBytes, &world); err != nil {
		t.Fatalf("migrated world json invalid: %v", err)
	}
	if world["world_id"] != "shiomi_city" || world["revision"].(float64) != 7 {
		t.Fatalf("world readback mismatch: %v", world)
	}
	if ms, ok := world["move_state"].(map[string]any); !ok || ms["world_location_id"] != "convenience_store" {
		t.Fatalf("world location not restored: %v", world)
	}

	// SOUL 已清洗：保留正文，去掉密钥行。
	soul, _ := os.ReadFile(filepath.Join(dstProfile, "SOUL.md"))
	if !strings.Contains(string(soul), "FIRST-LINE-人格标记") {
		t.Fatalf("SOUL content lost: %s", soul)
	}
	if strings.Contains(string(soul), "sk-fakefakefakefakefake") || strings.Contains(string(soul), "API_KEY=") {
		t.Fatalf("SOUL still contains secrets: %s", soul)
	}

	// 凭据、通道、旧运行态一律不复制。
	for _, rel := range []string{"config.yaml", ".env", "channel_directory.json"} {
		if _, err := os.Stat(filepath.Join(dstProfile, rel)); !os.IsNotExist(err) {
			t.Fatalf("credential/config %s was copied", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(dstDay, "instance.json")); !os.IsNotExist(err) {
		t.Fatalf("old day instance.json was copied")
	}

	for _, id := range []string{"persona_identity", "session_db", "world_state"} {
		obj := findMigrateObject(t, res.Objects, id)
		if obj.Status != "copied" || !obj.ReadbackOK {
			t.Fatalf("%s not copied/readback-ok: %#v", id, obj)
		}
	}
}

func TestNativeMigrationDoesNotOverwriteTarget(t *testing.T) {
	srcProfile, srcDay := makeOldWSLShapedProfile(t)
	dstProfile := filepath.Join(t.TempDir(), "新档案 目标")
	dstDay := filepath.Join(t.TempDir(), "新 day 目标")

	const keepSoul = "# 我自己写的人格\nKEEP-THIS-SOUL\n"
	writeTestFile(t, filepath.Join(dstProfile, "SOUL.md"), keepSoul)
	writeTestFile(t, filepath.Join(dstProfile, "chiyo", "state", "memory", "keep.txt"), "KEEP-MEMORY")
	writeTestFile(t, filepath.Join(dstDay, "data", "world", "world_state.json"), `{"world_id":"keep_mine","revision":99}`)

	res := buildAndApplyNativeMigrate(srcProfile, srcDay, dstProfile, dstDay)
	if !res.OK || !res.Applied {
		b, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("apply should still migrate absent objects: %s", b)
	}

	gotSOUL, _ := os.ReadFile(filepath.Join(dstProfile, "SOUL.md"))
	if string(gotSOUL) != keepSoul {
		t.Fatalf("target SOUL was overwritten: %q", gotSOUL)
	}
	if b, err := os.ReadFile(filepath.Join(dstProfile, "chiyo", "state", "memory", "keep.txt")); err != nil || string(b) != "KEEP-MEMORY" {
		t.Fatalf("target memory dir was overwritten (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(dstProfile, "chiyo", "state", "memory", "evidence.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("source memory copied into non-empty target dir")
	}
	gotWorld, _ := os.ReadFile(filepath.Join(dstDay, "data", "world", "world_state.json"))
	if !strings.Contains(string(gotWorld), "keep_mine") {
		t.Fatalf("target world overwritten: %s", gotWorld)
	}

	soulObj := findMigrateObject(t, res.Objects, "persona_soul")
	if soulObj.Status != "skipped_target_present" {
		t.Fatalf("persona_soul status = %q, want skipped_target_present", soulObj.Status)
	}
	memObj := findMigrateObject(t, res.Objects, "memory_chiyo")
	if memObj.Status != "skipped_target_present" {
		t.Fatalf("memory_chiyo status = %q, want skipped_target_present", memObj.Status)
	}
	// 目标已存在的世界状态也被跳过。
	if worldObj := findMigrateObject(t, res.Objects, "world_state"); worldObj.Status != "skipped_target_present" {
		t.Fatalf("world_state status = %q, want skipped_target_present", worldObj.Status)
	}

	// 第二次迁移：目标都已存在，不允许任何覆盖。
	before, _ := os.ReadFile(filepath.Join(dstProfile, "state.db"))
	res2 := buildAndApplyNativeMigrate(srcProfile, srcDay, dstProfile, dstDay)
	if res2.Applied {
		t.Fatalf("second apply reported applied")
	}
	after, _ := os.ReadFile(filepath.Join(dstProfile, "state.db"))
	if string(before) != string(after) {
		t.Fatalf("second apply modified state.db")
	}
}

func TestNativeMigrationReplacesStockDefaults(t *testing.T) {
	srcProfile, srcDay := makeOldWSLShapedProfile(t)
	dstProfile := filepath.Join(t.TempDir(), "bootstrap 出来的中性档案")
	// 模拟原生 bootstrap 写出的中性档案：出厂 SOUL + 默认身份。
	writeTestFile(t, filepath.Join(dstProfile, "SOUL.md"), renderSOUL(defaultName, "TA"))
	writeTestFile(t, filepath.Join(dstProfile, "chiyo", "config.json"), `{"owner":"local-owner"}`)
	os.MkdirAll(filepath.Join(dstProfile, "chiyo", "state", "memory"), 0o700)

	res := buildAndApplyNativeMigrate(srcProfile, srcDay, dstProfile, filepath.Join(t.TempDir(), "day"))
	if !res.OK || !res.Applied {
		b, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("apply over neutral bootstrap failed: %s", b)
	}
	soul, _ := os.ReadFile(filepath.Join(dstProfile, "SOUL.md"))
	if !strings.Contains(string(soul), "FIRST-LINE-人格标记") {
		t.Fatalf("stock SOUL was not replaced: %s", soul)
	}
	if _, err := os.Stat(filepath.Join(dstProfile, "chiyo", "state", "memory", "evidence.sqlite")); err != nil {
		t.Fatalf("memory not placed into empty bootstrap dir: %v", err)
	}
	// 中性 config.json 不属于迁移范围，保持原样。
	if b, err := os.ReadFile(filepath.Join(dstProfile, "chiyo", "config.json")); err != nil || !strings.Contains(string(b), "local-owner") {
		t.Fatalf("unrelated bootstrap config was touched (err=%v)", err)
	}
}

func TestNativeMigrationRejectsUnsafePaths(t *testing.T) {
	srcProfile, srcDay := makeOldWSLShapedProfile(t)
	dstProfile := filepath.Join(t.TempDir(), "target")

	cases := []struct {
		name       string
		srcP, srcD string
		dstP, dstD string
	}{
		{"relative source", "relative/profile", "", dstProfile, ""},
		{"relative target", srcProfile, "", "target/relative", ""},
		{"unc target", srcProfile, "", `\\server\share\profile`, ""},
		{"same dir", srcProfile, srcDay, srcProfile, ""},
		{"target inside source", srcProfile, srcDay, filepath.Join(srcProfile, "nested"), ""},
		{"day overlaps target", srcProfile, srcDay, dstProfile, srcDay},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan := buildNativeMigratePlan(c.srcP, c.srcD, c.dstP, c.dstD)
			if plan.OK || plan.CanApply {
				t.Fatalf("unsafe paths accepted: %#v", plan)
			}
			if plan.Error == "" {
				t.Fatalf("unsafe paths produced no error")
			}
		})
	}
}

func TestNativeMigrationOmitsMissingSourceObjects(t *testing.T) {
	srcProfile, _ := makeOldWSLShapedProfile(t)
	// 只保留人设，删掉会话/记忆/世界来源。
	_ = os.Remove(filepath.Join(srcProfile, "state.db"))
	_ = os.RemoveAll(filepath.Join(srcProfile, "chiyo", "state", "memory"))
	_ = os.RemoveAll(filepath.Join(srcProfile, "memories"))
	dstProfile := filepath.Join(t.TempDir(), "target")

	plan := buildNativeMigratePlan(srcProfile, "", dstProfile, "")
	if !plan.OK || !plan.CanApply {
		t.Fatalf("persona-only plan should be applicable: %#v", plan)
	}
	if obj := findMigrateObject(t, plan.Objects, "session_db"); obj.Status != "missing" {
		t.Fatalf("session_db status = %q, want missing", obj.Status)
	}
	foundUncovered := false
	for _, u := range plan.Uncovered {
		if strings.Contains(u, "config.yaml") {
			foundUncovered = true
		}
	}
	if !foundUncovered {
		t.Fatalf("uncovered fields do not mention credentials: %v", plan.Uncovered)
	}
}

func TestNativeMigrationRealV092MemoryGroup(t *testing.T) {
	srcProfile, srcDay, srcAuthority := makeRealV092Archive(t)
	dstProfile := filepath.Join(t.TempDir(), "目标档案")
	dstDay := filepath.Join(t.TempDir(), "目标 day")
	dstAuthority := filepath.Join(filepath.Dir(dstDay), "day-memory-authority")

	plan := buildNativeMigratePlan(srcProfile, srcDay, dstProfile, dstDay)
	if !plan.OK || !plan.CanApply {
		b, _ := json.MarshalIndent(plan, "", "  ")
		t.Fatalf("plan not applicable: %s", b)
	}
	for _, id := range nativeMigrateMemoryGroup {
		obj := findMigrateObject(t, plan.Objects, id)
		if !obj.Present || obj.Status != "ready" {
			t.Fatalf("%s not ready: %#v", id, obj)
		}
	}
	if obj := findMigrateObject(t, plan.Objects, "world_state"); obj.Rel != filepath.Join("one-day", "world-home", "data", "world", "world_state.json") {
		t.Fatalf("world_state did not use v0.9.2 fallback: %#v", obj)
	}

	res := buildAndApplyNativeMigrate(srcProfile, srcDay, dstProfile, dstDay)
	if !res.OK || !res.Applied {
		b, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("apply failed: %s", b)
	}
	if _, err := os.Stat(filepath.Join(dstDay, "one-day", "instance.json")); !os.IsNotExist(err) {
		t.Fatalf("old instance.json was copied")
	}
	if _, err := os.Stat(filepath.Join(srcAuthority, "authority.db")); err != nil {
		t.Fatalf("source authority vanished: %v", err)
	}

	evidence := filepath.Join(dstDay, "one-day", "life", "memory", "evidence.db")
	if n := queryTestInt(t, evidence, "SELECT count(*) FROM evidence_events"); n != 1 {
		t.Fatalf("evidence events = %d", n)
	}
	var content string
	db, err := sql.Open("sqlite", evidence)
	if err != nil {
		t.Fatalf("open migrated evidence: %v", err)
	}
	if err := db.QueryRow("SELECT content FROM evidence_events").Scan(&content); err != nil || !strings.Contains(content, "海边旧日历 R7") {
		t.Fatalf("evidence content lost (err=%v): %q", err, content)
	}
	db.Close()
	controls := filepath.Join(dstDay, "one-day", "life", "memory", "controls.db")
	if n := queryTestInt(t, controls, "SELECT count(*) FROM memory_erasures"); n != 0 {
		t.Fatalf("controls erasures = %d", n)
	}
	authority := filepath.Join(dstAuthority, "authority.db")
	var seq int64
	var digest string
	db2, err := sql.Open("sqlite", authority)
	if err != nil {
		t.Fatalf("open migrated authority: %v", err)
	}
	if err := db2.QueryRow("SELECT seq,digest FROM authority_head WHERE id=1").Scan(&seq, &digest); err != nil {
		t.Fatalf("read migrated authority head: %v", err)
	}
	db2.Close()
	if seq != 2 || !strings.HasPrefix(digest, "0123456789abcdef") {
		t.Fatalf("authority head = %d %s", seq, digest)
	}
	floorBytes, err := os.ReadFile(filepath.Join(dstAuthority, "authority.db.floor.json"))
	if err != nil || !strings.Contains(string(floorBytes), digest) {
		t.Fatalf("floor not migrated/mismatched (err=%v): %s", err, floorBytes)
	}

	worldBytes, _ := os.ReadFile(filepath.Join(dstDay, "one-day", "world-home", "data", "world", "world_state.json"))
	var world map[string]any
	if json.Unmarshal(worldBytes, &world) != nil || world["revision"].(float64) != 5 {
		t.Fatalf("migrated world mismatch: %s", worldBytes)
	}
	if loc, _ := world["location"].(map[string]any); loc == nil || loc["place_id"] != "cafe" {
		t.Fatalf("migrated world location mismatch: %s", worldBytes)
	}

	// 重复 apply：整组与档案保持不变。
	before := queryTestInt(t, evidence, "SELECT count(*) FROM evidence_events")
	res2 := buildAndApplyNativeMigrate(srcProfile, srcDay, dstProfile, dstDay)
	if res2.Applied || res2.OK {
		b, _ := json.MarshalIndent(res2, "", "  ")
		t.Fatalf("second apply accepted: %s", b)
	}
	if after := queryTestInt(t, evidence, "SELECT count(*) FROM evidence_events"); after != before {
		t.Fatalf("second apply changed evidence: %d -> %d", before, after)
	}
}

func TestNativeMigrationRejectsIncompleteMemoryGroup(t *testing.T) {
	srcProfile, srcDay, srcAuthority := makeRealV092Archive(t)
	_ = os.Remove(filepath.Join(srcAuthority, "authority.db.floor.json"))
	plan := buildNativeMigratePlan(srcProfile, srcDay, filepath.Join(t.TempDir(), "p"), filepath.Join(t.TempDir(), "d"))
	if plan.OK || plan.CanApply {
		t.Fatalf("incomplete memory group accepted: %#v", plan)
	}
	if !strings.Contains(plan.Error, "日常记忆组不完整") {
		t.Fatalf("unexpected error: %q", plan.Error)
	}

	// 只有证据、没有 authority 时同样拒绝，绝不只搬一半。
	srcProfile2, srcDay2, srcAuthority2 := makeRealV092Archive(t)
	_ = os.Remove(filepath.Join(srcAuthority2, "authority.db"))
	plan2 := buildNativeMigratePlan(srcProfile2, srcDay2, filepath.Join(t.TempDir(), "p2"), filepath.Join(t.TempDir(), "d2"))
	if plan2.OK || plan2.CanApply {
		t.Fatalf("evidence-only group accepted: %#v", plan2)
	}
}

func TestNativeMigrationDoesNotHalfFillTargetMemoryGroup(t *testing.T) {
	srcProfile, srcDay, _ := makeRealV092Archive(t)
	dstProfile := filepath.Join(t.TempDir(), "目标档案")
	dstDay := filepath.Join(t.TempDir(), "目标 day")
	existing := filepath.Join(dstDay, "one-day", "life", "memory", "evidence.db")
	writeTestFile(t, existing, "KEEP-EXISTING-EVIDENCE")

	res := buildAndApplyNativeMigrate(srcProfile, srcDay, dstProfile, dstDay)
	if res.OK || !res.Applied {
		b, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("partial target group should be reported as failure but keep other copies: %s", b)
	}
	if !strings.Contains(res.Error, "日常记忆组的目标不完整") {
		t.Fatalf("unexpected error: %q", res.Error)
	}
	if b, _ := os.ReadFile(existing); string(b) != "KEEP-EXISTING-EVIDENCE" {
		t.Fatalf("existing target evidence was overwritten: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dstDay, "one-day", "life", "memory", "controls.db")); !os.IsNotExist(err) {
		t.Fatalf("controls.db was placed into a partially populated group")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dstDay), "day-memory-authority", "authority.db")); !os.IsNotExist(err) {
		t.Fatalf("authority.db was placed into a partially populated group")
	}
}

func TestNativeMigrationRejectsWALAndInstanceMismatch(t *testing.T) {
	srcProfile, srcDay, _ := makeRealV092Archive(t)
	writeTestFile(t, filepath.Join(srcDay, "one-day", "life", "memory", "evidence.db-wal"), "pending")
	plan := buildNativeMigratePlan(srcProfile, srcDay, filepath.Join(t.TempDir(), "p"), filepath.Join(t.TempDir(), "d"))
	if plan.OK || plan.CanApply {
		t.Fatalf("live WAL source accepted: %#v", plan)
	}
	_ = os.Remove(filepath.Join(srcDay, "one-day", "life", "memory", "evidence.db-wal"))

	writeTestFile(t, filepath.Join(srcDay, "one-day", "instance.json"), `{
  "environment": {"NYA02_MEMORY_AUTHORITY_DB": "/tmp/old/day/other/authority.db"}
}`)
	plan2 := buildNativeMigratePlan(srcProfile, srcDay, filepath.Join(t.TempDir(), "p2"), filepath.Join(t.TempDir(), "d2"))
	if plan2.OK || plan2.CanApply || !strings.Contains(plan2.Error, "NYA02_MEMORY_AUTHORITY_DB") {
		t.Fatalf("instance path mismatch accepted: %#v", plan2)
	}
}
