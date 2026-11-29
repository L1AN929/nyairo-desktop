package main

import (
	"os"
	"strings"
	"testing"
	"unicode"
)

func v09ClosureRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

// 0.2 收尾：治理别名直接走 runtime-migration，后端不再被不存在的接口探出 404。
func TestV09ClosureNoStrayGovernanceProbes(t *testing.T) {
	deep := v09ClosureRead(t, "v02_deep.go")
	if strings.Contains(deep, "/api/phone/v02/governance") {
		t.Fatalf("v02_deep.go must not call the nonexistent /api/phone/v02/governance endpoint")
	}
	if !strings.Contains(deep, `mux.HandleFunc("/api/v02/governance", runtimeMigrationAndGovernanceHandler)`) {
		t.Fatalf("v02_deep.go should keep /api/v02/governance routed to the runtime migration handler")
	}
	if !strings.Contains(deep, `d.phoneGetJSON("/api/phone/v02/runtime-migration"`) {
		t.Fatalf("v02_deep.go should forward governance aliases directly to /api/phone/v02/runtime-migration")
	}

	html := v09ClosureRead(t, "web/index.html")
	for _, bad := range []string{
		"jget('/api/v02/governance')",
		`jget("/api/v02/governance")`,
		"jpost('/api/v02/governance'",
		`jpost("/api/v02/governance"`,
		"api/v07/v02-governance",
	} {
		if strings.Contains(html, bad) {
			t.Fatalf("web/index.html must use /api/v07/v02-runtime-migration directly, found %q", bad)
		}
	}
}

// 0.2 私人作品：行级版本差异对比与一键载入续写。
func TestV09ClosureNotesVersionDiffAndRestore(t *testing.T) {
	html := v09ClosureRead(t, "web/index.html")
	for _, want := range []string{
		`id="wsec-notes"`,
		`id="v05ProjectReader"`,
		"v09LineDiffOps",
		"v09RenderLineDiff",
		"v09FetchProjectVersionText",
		"v09LoadVersionIntoComposer",
		`id="projDiffA"`,
		`id="projDiffB"`,
		"按此版本载入续写",
		"v09ProjectRestoreTarget",
		"v09-diff-box",
		"diff-add",
		"diff-del",
		"fNoteTitle",
		"fNoteBody",
		"fNoteFutureQ",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("web/index.html missing notes diff/restore hook %q", want)
		}
	}
}

// 0.3 随身手机：三时钟节律卡与第 39-44 章的克制一键小条。
func TestV09ClosurePocketPhoneLivingSurfaces(t *testing.T) {
	js := v09ClosureRead(t, "web/js/pocket-phone.js")
	for _, want := range []string{
		`jget("/api/v07/v03-clock")`,
		"clockCardHtml",
		"三时钟",
		"livingChipsHtml",
		"runLivingChip",
		"comfort_low_mood",
		"partner_ask_whats_new",
		"respond_favor",
		"return_to_thread",
		`jpost("/api/v07/autonomy-rhythm"`,
		"安静陪坐一会儿",
		"最近怎么样",
		"帮这个忙",
		"先婉拒",
		"接着上次那段聊",
		"host_gap",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/pocket-phone.js missing 0.3 living surface %q", want)
		}
	}
}

// 0.3 房间现场：屋里近况细条与顺手递温水。
func TestV09ClosureRoomStageStatusStrip(t *testing.T) {
	html := v09ClosureRead(t, "web/index.html")
	for _, want := range []string{
		`id="v09Room03Strip"`,
		`id="v09Room03StripInner"`,
		"屋里近况",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("web/index.html missing room stage strip hook %q", want)
		}
	}

	js := v09ClosureRead(t, "web/js/room-stage.js")
	for _, want := range []string{
		"v09Room03Strip",
		"renderV09Room03Strip",
		"loadV09Room03Strip",
		"btnV09Room03WarmWater",
		`"/api/v07/somatic-comfort"`,
		"顺手递杯温水",
		"v05OpenMappedDrawer",
		"homeV03EncountersDrawer",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/room-stage.js missing room stage 0.3 hook %q", want)
		}
	}
}

// 0.3 设置：亲密边界与随时叫停卡片。
func TestV09ClosureIntimacyBoundaryCard(t *testing.T) {
	html := v09ClosureRead(t, "web/index.html")
	for _, want := range []string{
		`id="ssec-boundaries"`,
		`id="v09IntimacyBoundaryCard"`,
		"亲密边界与随时叫停",
		`id="btnV09StopScene"`,
		`id="btnV09RevokeIntimacy"`,
		"立刻安静叫停并退回普通陪伴",
		"撤回亲密许可",
		`id="v09IntimacyGateTag"`,
		`id="v09IntimacyDesc"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("web/index.html missing intimacy boundary hook %q", want)
		}
	}

	js := v09ClosureRead(t, "web/js/v09-ux-polish.js")
	for _, want := range []string{
		`INTIMACY_ENDPOINT = "/api/v07/adult-intimacy"`,
		"loadIntimacyBoundary",
		"stopSceneNow",
		"revokeIntimacyConsent",
		"stop_scene",
		"revoke_intimacy_consent",
		"FADE_OUT",
		"SUGGESTIVE",
		"EXPLICIT",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/v09-ux-polish.js missing intimacy boundary hook %q", want)
		}
	}
}

// 视觉克规则：新写的三个文件不引入任何 unicode.So 符号（表情、装饰框线等）。
func TestV09ClosureNoSoSymbols(t *testing.T) {
	for _, path := range []string{
		"web/js/v09-ux-polish.js",
		"web/js/pocket-phone.js",
		"v09_02_03_closure_test.go",
	} {
		text := v09ClosureRead(t, path)
		for _, r := range text {
			if unicode.Is(unicode.So, r) {
				t.Fatalf("%s contains decorative unicode.So symbol %q (U+%04X)", path, string(r), r)
			}
		}
	}
}
