package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"unicode"
)

func v09VisibleRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if bytes.Contains(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("%s must be UTF-8 without BOM", path)
	}
	if bytes.Contains(raw, []byte("\r\n")) {
		t.Fatalf("%s must use pure LF", path)
	}
	return string(raw)
}

// 第 39 / 30 / 38 章的桌面面板必须真实落在三个宿主里，并直接使用伴侣零凭据网关。
func TestV09VisibleLivingPanelsContract(t *testing.T) {
	js := v09VisibleRead(t, "web/js/v09-living-panels.js")

	for _, want := range []string{
		"v09Ch39ScheduleHost",
		"v09StanceRevisionsHost",
		"v09CharacterPackHost",
		"wsec-social",
		"wsec-notes",
		"ssec-identity",
		"/api/v07/emotional-tension",
		"/api/v07/autonomy-rhythm",
		"/api/v07/stance-containment",
		"/api/v07/character-pack",
		"今日日程与手头安排",
		"重读时的看法变化",
		"角色性格包与偏好设置",
		"早先想法",
		"后来修订",
		"还没有重读改口的新记录",
		"导出角色包 JSON",
		"update_identity",
		"select_preset",
		"export_pack",
		"v09LivingPanelsStyle",
		"IntersectionObserver",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/v09-living-panels.js missing required hook %q", want)
		}
	}

	// 面板只走脱敏网关，绝不可绕过 /api/v07 直连 /api/phone。
	if strings.Contains(js, "/api/phone/") {
		t.Fatalf("web/js/v09-living-panels.js must not call /api/phone directly")
	}

	// 日程去留属于主体自主域，伴侣侧只能看，不能代填。
	for _, forbidden := range []string{"decide_obligation", "upsert_schedule_obligation"} {
		if strings.Contains(js, forbidden) {
			t.Fatalf("web/js/v09-living-panels.js must not attempt subject-only action %q", forbidden)
		}
	}

	// 明确不渲染任何私密备注字段。
	if strings.Contains(js, "private_note") {
		t.Fatalf("web/js/v09-living-panels.js must not reference private_note")
	}
}

// 后端必须继续白名单放行安全的角色包预设切换、身份微调与导出动作。
func TestV09VisibleCharacterPackSafeActionsStillAllowed(t *testing.T) {
	backend := v09VisibleRead(t, "v07_extra.go")
	for _, want := range []string{
		`case "select_preset", "apply_preset":`,
		`case "update_identity", "update_pack":`,
		`case "export_pack":`,
		`scrubPartnerCharacterPack`,
		`sanitizeExportableCharacterPack`,
	} {
		if !strings.Contains(backend, want) {
			t.Fatalf("v07_extra.go missing safe character-pack action %q", want)
		}
	}
}

// 随身小手机的备忘页要复用已经抓到的 emotional-tension / autonomy-rhythm，
// 以三条日常话给出今日日程与手头安排的一瞥，不发额外请求。
func TestV09VisiblePocketMemoDayGlance(t *testing.T) {
	js := v09VisibleRead(t, "web/js/pocket-phone.js")

	for _, want := range []string{
		"memoDayGlanceHtml",
		"memoDayGlanceHtml(d.et, d.ar)",
		"今日日程与手头安排",
		"手头",
		"节律",
		"visible_obligations",
		"upcoming_deadlines",
		"quiet_hours_start",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/pocket-phone.js missing memo day glance hook %q", want)
		}
	}

	// 备忘页只读取 cache.memo 里已经抓好的两份数据，不再自行发起网络请求。
	glanceStart := strings.Index(js, "function memoDayGlanceHtml")
	if glanceStart < 0 {
		t.Fatalf("web/js/pocket-phone.js must define memoDayGlanceHtml")
	}
	glanceEnd := strings.Index(js[glanceStart:], "function renderMemoTab")
	if glanceEnd < 0 {
		t.Fatalf("memoDayGlanceHtml must sit next to renderMemoTab")
	}
	glanceBody := js[glanceStart : glanceStart+glanceEnd]
	for _, forbidden := range []string{"fetch(", "jget(", "jpost("} {
		if strings.Contains(glanceBody, forbidden) {
			t.Fatalf("memoDayGlanceHtml must reuse cached data, found %q", forbidden)
		}
	}
}

// 视觉清洁：新面板、随身小手机与测试自身都不含 unicode.So 装饰符号或表情。
func TestV09VisibleNoSoSymbols(t *testing.T) {
	for _, path := range []string{
		"web/js/v09-living-panels.js",
		"web/js/v09-daily-living.js",
		"web/js/pocket-phone.js",
		"v09_visible_and_unified_test.go",
	} {
		text := v09VisibleRead(t, path)
		for _, r := range text {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) ||
				(r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis or unicode.So symbols, found U+%04X", path, r)
			}
		}
	}
}

// 中性称呼：自有文件里不出现硬编码的女性第三人称与旧角色名。
func TestV09VisibleNeutralPronoun(t *testing.T) {
	for _, path := range []string{
		"web/js/v09-living-panels.js",
		"web/js/v09-daily-living.js",
		"web/js/pocket-phone.js",
		"v09_visible_and_unified_test.go",
	} {
		text := v09VisibleRead(t, path)
		bannedName := string(rune(0x5343)) + string(rune(0x4EE3))
		if strings.Contains(text, bannedName) {
			t.Fatalf("%s must not contain the banned legacy character name", path)
		}
		bannedPronoun := string(rune(0x5979))
		if strings.Contains(text, bannedPronoun) {
			t.Fatalf("%s must not contain the hard-coded third-person pronoun", path)
		}
		bannedMale := string(rune(0x4ED6))
		if strings.Contains(text, bannedMale) {
			t.Fatalf("%s must not contain the hard-coded male third-person pronoun", path)
		}
	}
}

// 浅色 / 樱花 / 海洋主题必须真正接管两块面板：雾面卡面 #f6f7f9、柔和墨色 #1d222c，
// 而不是把深色板块直接压在浅色底上，也不能用刺眼纯白或霓虹光晕。
func TestV09VisibleLightThemeParity(t *testing.T) {
	files := map[string]string{
		"web/js/v09-daily-living.js":  `:root[data-theme="light"] #v09DailyLivingStageHost`,
		"web/js/v09-living-panels.js": `:root[data-theme="light"] .v09-lp-panel`,
	}
	for path, lightScope := range files {
		js := v09VisibleRead(t, path)

		for _, sel := range []string{
			`:root[data-theme="light"]`,
			`:root[data-theme="sakura"]`,
			`:root[data-theme="ocean"]`,
		} {
			if !strings.Contains(js, sel) {
				t.Fatalf("%s must scope light-theme parity rules with %s", path, sel)
			}
		}
		if !strings.Contains(js, lightScope) {
			t.Fatalf("%s must scope light-theme rules under %s", path, lightScope)
		}
		for _, token := range []string{"#1d222c", "#f6f7f9", "#365c91"} {
			if !strings.Contains(js, token) {
				t.Fatalf("%s light themes must use matte-apple token %s", path, token)
			}
		}
		if strings.Contains(js, "#ffffff") {
			t.Fatalf("%s must avoid harsh #ffffff glare in light themes", path)
		}
	}
}

// Wave 4 视觉与主题：全屏灯箱与屋里近况条必须能被 [hidden] 真正隐藏；
// 房间剪影与暖杯改用主题墨色变量；校园徽标加宽到 206；睡眠柔暗改走 data 属性。
func TestV09Wave4VisibilityAndThemePolish(t *testing.T) {
	index := v09VisibleRead(t, "web/index.html")
	for _, want := range []string{
		".v09-lightbox[hidden] { display: none; }",
		".v09-room03-strip[hidden] { display: none; }",
		"var(--v09-room-ink, #eceef2)",
		`width="206"`,
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("web/index.html missing Wave 4 visibility/theme hook %q", want)
		}
	}
	if strings.Contains(index, `width="154"`) {
		t.Fatalf("web/index.html campus badge must be widened past width 154")
	}
	if strings.Count(index, string(rune(0x5979))) > 7 {
		t.Fatalf("web/index.html must not gain new hardcoded pronoun characters, count=%d", strings.Count(index, string(rune(0x5979))))
	}

	css := v09VisibleRead(t, "web/styles/matte-apple.css")
	for _, want := range []string{
		"--v09-room-ink: #eceef2;",
		"--v09-room-ink: #2b3445;",
		`[data-v09-sleep-dim="1"] .v05-room-svg`,
		"filter: brightness(0.9) saturate(0.92);",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("web/styles/matte-apple.css missing Wave 4 theme hook %q", want)
		}
	}
}

// Wave 4 纯文本卫生：所有被改动的运行时文件保持纯 UTF-8 LF、无 BOM、零表情符号、
// 零硬编码人称与旧角色名。
func TestV09Wave4FileHygiene(t *testing.T) {
	runtimeFiles := []string{
		"v09_daily_living.go",
		"web/js/v09-daily-living.js",
		"web/js/v09-living-panels.js",
		"web/js/pocket-phone.js",
		"web/js/room-stage.js",
		"web/styles/matte-apple.css",
	}
	bannedPronoun := string(rune(0x5979))
	bannedMale := string(rune(0x4ED6))
	bannedName := string(rune(0x5343)) + string(rune(0x4EE3))
	for _, path := range runtimeFiles {
		text := v09VisibleRead(t, path)
		for _, r := range text {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) ||
				(r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis or unicode.So symbols, found U+%04X", path, r)
			}
		}
		for _, bad := range []string{bannedPronoun, bannedMale, bannedName} {
			if strings.Contains(text, bad) {
				t.Fatalf("%s must not hardcode pronoun/name %q", path, bad)
			}
		}
	}
}

// Wave 4 随身小手机：备忘页只在吃饭 / 备饭或有明确进行中的餐食时才挂菜名，
// 重新打开同一页 8 秒内不重复请求，起居更新事件只重绘不再额外拉取。
func TestV09Wave4PocketPhoneMemoGuards(t *testing.T) {
	js := v09VisibleRead(t, "web/js/pocket-phone.js")

	for _, want := range []string{
		"TAB_TTL_MS",
		"inFlightTabs",
		"tabFetchedAt",
		"nyairo:daily-living-updated",
		`actKind === "eating" || actKind === "cooking_prep"`,
		`st === "in_progress"`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/pocket-phone.js missing Wave 4 memo guard %q", want)
		}
	}
	if strings.Contains(js, "/api/v09/daily-living") {
		t.Fatalf("pocket-phone.js must not fetch /api/v09/daily-living directly")
	}

	// 起居更新监听只重绘，不再触发任何请求。
	idx := strings.Index(js, `addEventListener("nyairo:daily-living-updated"`)
	if idx < 0 {
		t.Fatalf("pocket-phone.js must listen for nyairo:daily-living-updated")
	}
	block := js[idx : idx+320]
	if strings.Contains(block, "fetchBookData") {
		t.Fatalf("daily-living update listener must not fire another request")
	}
}

// 日常起居新增自定义带饭输入与 7 天课表速览条，并保持素食友好的预设与既有交互链路。
func TestV09DailyLivingCustomTreatAndWeekStrip(t *testing.T) {
	js := v09VisibleRead(t, "web/js/v09-daily-living.js")

	for _, want := range []string{
		`data-dl-field="custom_treat"`,
		`maxlength="30"`,
		"或自己写想带的吃的，如热豆浆",
		"custom_treat",
		"v09-dl-weekbar",
		`role="tablist"`,
		"[data-dl-weekday]",
		`data-dl-weekday="`,
		"留白",
		"BLOCK_PRESETS",
		"桂花红豆汤",
		"草莓酸奶碗",
		"烤红薯",
		"热奶茶",
		"红豆包",
		"番茄鸡蛋面",
		"v09DailyLivingStageHost",
		"v09DlWeekday",
		"v09DlStatus",
		"state.weekdayUserPicked",
		"weekdayOfNow()",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/v09-daily-living.js missing daily-living UX hook %q", want)
		}
	}

	// 旧的非素食预设必须被替换掉。
	if strings.Contains(js, "水果切盒") {
		t.Fatalf("web/js/v09-daily-living.js must drop the old non-vegetarian preset")
	}

	// 三餐统计优先级保持 meals_today 在前。
	mealsToday := strings.Index(js, `"meals_today"`)
	mealsCount := strings.Index(js, `"meals_count"`)
	if mealsToday < 0 || mealsCount < 0 || mealsToday > mealsCount {
		t.Fatalf("meals priority must keep meals_today before meals_count (today=%d count=%d)", mealsToday, mealsCount)
	}

	// 自定义输入胜出、预设兜底的提交顺序必须写进 bring_meal 分支。
	branch := js[strings.Index(js, `act === "bring_meal"`):]
	if !strings.Contains(branch, "customTreat || state.preset") {
		t.Fatalf("bring_meal must prefer the custom treat and fall back to the preset")
	}

	// 点选星期必须保留草稿并立即重绘。
	dayBranchIdx := strings.Index(js, `closest("[data-dl-weekday]")`)
	if dayBranchIdx < 0 {
		t.Fatalf("onHostClick must handle [data-dl-weekday]")
	}
	dayBranch := js[dayBranchIdx : dayBranchIdx+600]
	for _, want := range []string{"captureDraft(host)", "state.weekday = day", "state.weekdayUserPicked = true", "render()"} {
		if !strings.Contains(dayBranch, want) {
			t.Fatalf("weekday switch must include %q", want)
		}
	}
}

// TestV09Wave6ScrollMarginAndNightSkyCSS 校验 Wave 6 修掉的两处视觉小问题：
// 滚动后的标题给吸顶工具条让位，以及夜间窗外星空下东窗文字在浅色主题里保持可读。
func TestV09Wave6ScrollMarginAndNightSkyCSS(t *testing.T) {
	css := v09VisibleRead(t, "web/styles/matte-apple.css")

	for _, want := range []string{
		"scroll-margin-top: 68px;",
		"#v09DailyLivingStageHost,",
		"#v05RoomLiveStage,",
		"#v09DeskContainersCard,",
		"#v09DailyLivingStageHost .v09-dl-acts,",
		"#v09DailyLivingStageHost .v09-dl-fold {",
		`#v05RoomLiveStage[data-v05-night-sky="1"] #v05HsBedLabel`,
		`#v05RoomLiveStage[data-v05-night-sky="1"] #v05HsBedSub`,
		"fill: #eceef2;",
		"fill: rgba(236, 238, 242, 0.84);",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("web/styles/matte-apple.css missing Wave 6 visual rule %q", want)
		}
	}

	// 夜间星空开关必须由房间舞台 JS 写到 #v05RoomLiveStage 上。
	stage := v09VisibleRead(t, "web/js/room-stage.js")
	if !strings.Contains(stage, `setAttribute("data-v05-night-sky"`) {
		t.Fatalf("web/js/room-stage.js must toggle data-v05-night-sky on the live stage")
	}
}

// TestV09Wave6TalkWorkbenchCoPresence 校验小聊天条复用起居快照同步上下文，
// 事件监听零额外请求，且不写死任何人称或角色名。
func TestV09Wave6TalkWorkbenchCoPresence(t *testing.T) {
	js := v09VisibleRead(t, "web/js/talk-workbench.js")

	for _, want := range []string{
		"__nyairoDailyLivingState",
		"dailyLivingCoPresence",
		"away_from_home",
		"at_campus",
		"library_study",
		"club_activity",
		"errand_outing",
		"此刻外出中",
		"轻声同屋",
		"同屋片刻",
		`window.addEventListener("nyairo:daily-living-updated", updateContextPill)`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/talk-workbench.js missing Wave 6 co-presence hook %q", want)
		}
	}

	badWords := []string{string(rune(0x5979)), string(rune(0x4ED6)), string([]rune{0x5343, 0x4EE3})}
	for _, bad := range badWords {
		if strings.Contains(js, bad) {
			t.Fatalf("web/js/talk-workbench.js must not hardcode pronoun/name %q", bad)
		}
	}
	for idx, r := range js {
		if unicode.Is(unicode.So, r) {
			line := 1 + strings.Count(js[:idx], "\n")
			t.Fatalf("web/js/talk-workbench.js contains unicode.So symbol %q at line %d", string(r), line)
		}
	}
}

// TestV09Wave6DailyLivingPreviewHabitsPresets 校验下一段预告、安静习惯、自习留言与
// 快捷课程预设都落在起居面板里，且保持纯 LF、无 BOM、无表情符号、无写死人称。
func TestV09Wave6DailyLivingPreviewHabitsPresets(t *testing.T) {
	js := v09VisibleRead(t, "web/js/v09-daily-living.js")

	for _, want := range []string{
		"v09-dl-next",
		"nextActivityOf",
		"下一段",
		"rhythm_habits",
		"连续规律作息 ",
		"常带点心 ",
		"三餐规律",
		"study_note",
		"轻声留一句（选填，如：我在旁边陪着）",
		"data-dl-block-preset",
		"上班办公",
		"在家专心忙活",
		"夜班值守",
		"出门逛街散步",
		"公司工位",
		"港湾便利店",
		"companyPayload.note_cn = studyNote",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/v09-daily-living.js missing Wave 6 daily-living hook %q", want)
		}
	}

	// 快捷安排预设只在本地填表单，点击处理里不得发起请求。
	presetIdx := strings.Index(js, `closest("[data-dl-block-preset]")`)
	if presetIdx < 0 {
		t.Fatalf("onHostClick must handle [data-dl-block-preset]")
	}
	presetEnd := strings.Index(js[presetIdx:], `closest("[data-dl-slot-idx]")`)
	if presetEnd < 0 {
		t.Fatalf("block preset handler must sit before [data-dl-slot-idx] dispatch")
	}
	presetBlock := js[presetIdx : presetIdx+presetEnd]
	for _, want := range []string{"captureDraft(host)", "state.draft[fk] = fills[fk]", "fel.value = fills[fk]"} {
		if !strings.Contains(presetBlock, want) {
			t.Fatalf("course preset handler must include %q", want)
		}
	}
	for _, forbidden := range []string{"fetch(", "submit("} {
		if strings.Contains(presetBlock, forbidden) {
			t.Fatalf("course preset must stay purely ergonomic, found %q", forbidden)
		}
	}

	badWords := []string{string(rune(0x5979)), string(rune(0x4ED6)), string([]rune{0x5343, 0x4EE3})}
	for _, bad := range badWords {
		if strings.Contains(js, bad) {
			t.Fatalf("web/js/v09-daily-living.js must not hardcode pronoun/name %q", bad)
		}
	}
	for idx, r := range js {
		if unicode.Is(unicode.So, r) {
			line := 1 + strings.Count(js[:idx], "\n")
			t.Fatalf("web/js/v09-daily-living.js contains unicode.So symbol %q at line %d", string(r), line)
		}
	}
}

// TestV09Wave7RoomKitchenAndUmbrellaHotspots 校验 2D 房间现场把雨天备伞透到玄关角标、
// 把正在做饭/吃饭时的真实菜名透到小餐厨角标，并在非用餐时段自然恢复原台面提示。
func TestV09Wave7RoomKitchenAndUmbrellaHotspots(t *testing.T) {
	rs := v09VisibleRead(t, "web/js/room-stage.js")
	for _, want := range []string{
		"umbrellaNeed",
		"门口备好晴雨伞",
		`setSvgText("v05HsEntSub"`,
		`dlKind === "cooking_prep" || dlKind === "eating"`,
		"备饭 · ",
		"正吃 · ",
		`setSvgText("v05HsKitSub"`,
		"entBase",
		"kitBase",
	} {
		if !strings.Contains(rs, want) {
			t.Fatalf("web/js/room-stage.js missing Wave 7 hotspot hook %q", want)
		}
	}
	for _, bad := range []string{string(rune(0x5979)), string(rune(0x4ED6)), string([]rune{0x5343, 0x4EE3})} {
		if strings.Contains(rs, bad) {
			t.Fatalf("web/js/room-stage.js must stay pronoun-free, found %q", bad)
		}
	}
	for idx, r := range rs {
		if unicode.Is(unicode.So, r) {
			line := 1 + strings.Count(rs[:idx], "\n")
			t.Fatalf("web/js/room-stage.js contains unicode.So %q at line %d", string(r), line)
		}
	}
}

// TestV09Wave8KitchenAnchorSidebarSyncAndSlotInspector 校验厨房小人靠右下角避让菜名角标、
// 左下角边栏状态联动日常作息，以及 24 小时时间轨槽位可零请求展开收起详情卡。
func TestV09Wave8KitchenAnchorSidebarSyncAndSlotInspector(t *testing.T) {
	rs := v09VisibleRead(t, "web/js/room-stage.js")
	if !strings.Contains(rs, "kitchen: { x: 632, y: 204") {
		t.Fatalf("web/js/room-stage.js must anchor kitchen silhouette at x:632 y:204 to avoid covering #v05HsKitSub")
	}
	if !strings.Contains(rs, "__nyairoSyncSidebarFromDailyLiving") {
		t.Fatalf("web/js/room-stage.js must invoke __nyairoSyncSidebarFromDailyLiving from v09RenderRoomLiving")
	}

	dl := v09VisibleRead(t, "web/js/v09-daily-living.js")
	for _, want := range []string{
		"syncSidebarCompanion",
		"#sideClockText",
		"#sidePoseSub",
		"data-dl-slot-idx",
		"v09-dl-slot-detail",
		"selectedSlotIdx",
	} {
		if !strings.Contains(dl, want) {
			t.Fatalf("web/js/v09-daily-living.js missing Wave 8 hook %q", want)
		}
	}
	idx := strings.Index(dl, `closest("[data-dl-slot-idx]")`)
	if idx < 0 {
		t.Fatalf("onHostClick must handle [data-dl-slot-idx]")
	}
	endIdx := strings.Index(dl[idx:], `closest("[data-dl-act]")`)
	if endIdx < 0 {
		t.Fatalf("slot inspector click branch must precede [data-dl-act]")
	}
	slotBlock := dl[idx : idx+endIdx]
	for _, forbidden := range []string{"fetch(", "submit("} {
		if strings.Contains(slotBlock, forbidden) {
			t.Fatalf("slot inspector toggle must fire 0 HTTP calls, found %q", forbidden)
		}
	}
}

// TestV09Wave9LightRoomThemeAwayHotspotRainAndGrid 校验 Wave 9 四项视觉与语义收敛：
// 浅色/樱花/海洋主题接管房间状态条与校园角标、外出/睡眠状态同步左下在场热区、
// 雨天联动窗扇雨丝、以及 5 张陪伴交互卡采用 2+3 均衡 6 列网格无孤立尾卡。
func TestV09Wave9LightRoomThemeAwayHotspotRainAndGrid(t *testing.T) {
	css := v09VisibleRead(t, "web/styles/matte-apple.css")
	for _, want := range []string{
		`:root[data-theme="light"] .v09-room-presence-caption`,
		`:root[data-theme="sakura"] .v09-room03-strip`,
		`:root[data-theme="ocean"] #v09RoomCampusBadge rect`,
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("web/styles/matte-apple.css missing Wave 9 theme override %q", want)
		}
	}

	rs := v09VisibleRead(t, "web/js/room-stage.js")
	idx := strings.Index(rs, "function v09RenderRoomLiving()")
	if idx < 0 {
		t.Fatalf("web/js/room-stage.js missing v09RenderRoomLiving")
	}
	endIdx := strings.Index(rs[idx:], "function v09ContainerLabel(")
	if endIdx < 0 {
		t.Fatalf("web/js/room-stage.js missing v09ContainerLabel after v09RenderRoomLiving")
	}
	fn := rs[idx : idx+endIdx]
	for _, want := range []string{
		"v05HsCshLabel",
		"外出中",
		"休息中",
		"v05RainLines",
		"dlRain",
	} {
		if !strings.Contains(fn, want) {
			t.Fatalf("v09RenderRoomLiving missing Wave 9 sync hook %q", want)
		}
	}
	for _, bad := range []string{string(rune(0x5979)), string(rune(0x4ED6)), string([]rune{0x5343, 0x4EE3})} {
		if strings.Contains(fn, bad) {
			t.Fatalf("v09RenderRoomLiving must stay pronoun-free, found %q", bad)
		}
	}

	dl := v09VisibleRead(t, "web/js/v09-daily-living.js")
	for _, want := range []string{
		"repeat(6,minmax(0,1fr))",
		"grid-column:span 3",
		"grid-column:span 2",
	} {
		if !strings.Contains(dl, want) {
			t.Fatalf("web/js/v09-daily-living.js missing Wave 9 balanced grid rule %q", want)
		}
	}
}

// TestV09Wave10AuditFixesContract 校验 Wave 10 桌面端深查修复的静态结构与主题契约：
// 随身小手机强制刷新与局部原地补丁、作息轮询 reqSeq 竞态与自由时段防误亮、
// 共处横幅语法拼接、性格包编辑器失焦保护、桌前收纳按钮恢复、浅色高对比度及校园角标避让。
func TestV09Wave10AuditFixesContract(t *testing.T) {
	pp := v09VisibleRead(t, "web/js/pocket-phone.js")
	for _, want := range []string{
		`fetchBookData("memo", undefined, true)`,
		`fetchBookData("mailbox", undefined, true)`,
		"function patchDailyLivingGlanceCard()",
		`if (!dish && (actKind === "eating" || actKind === "cooking_prep"))`,
	} {
		if !strings.Contains(pp, want) {
			t.Fatalf("web/js/pocket-phone.js missing Wave 10 fix %q", want)
		}
	}

	dl := v09VisibleRead(t, "web/js/v09-daily-living.js")
	for _, want := range []string{
		"reqSeq: 0",
		"renderPending: false",
		`if (!hasActive && !given && kind !== "free")`,
		`host.addEventListener("focusout"`,
		`if (!key || key === "wake_hhmm" || key === "sleep_hhmm" || key === "weekend_wake_hhmm") continue;`,
		`clockMinutes(weekend) === clockMinutes(sleep)`,
		`overflow-wrap:anywhere`,
	} {
		if !strings.Contains(dl, want) {
			t.Fatalf("web/js/v09-daily-living.js missing Wave 10 fix %q", want)
		}
	}

	tw := v09VisibleRead(t, "web/js/talk-workbench.js")
	for _, want := range []string{"detailCn", `dl.doc.local_hhmm`} {
		if !strings.Contains(tw, want) {
			t.Fatalf("web/js/talk-workbench.js missing Wave 10 fix %q", want)
		}
	}

	lp := v09VisibleRead(t, "web/js/v09-living-panels.js")
	if !strings.Contains(lp, "function packEditorFocused()") {
		t.Fatalf("web/js/v09-living-panels.js missing Wave 10 packEditorFocused guard")
	}

	rs := v09VisibleRead(t, "web/js/room-stage.js")
	if !strings.Contains(rs, "if (triggerBtn) triggerBtn.disabled = false;") {
		t.Fatalf("web/js/room-stage.js missing Wave 10 triggerBtn recovery")
	}

	css := v09VisibleRead(t, "web/styles/matte-apple.css")
	for _, want := range []string{
		`.v05-hotspot[data-spot="bed"] .v05-hs-box`,
		`:root[data-theme="light"] .v09-dcc-badge,`,
		`:root[data-theme="sakura"] .v09-first-meet-card,`,
		`:root[data-theme="ocean"] .v09-return-canvas-bar`,
		`:root[data-theme="light"] .v09-diff-box,`,
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("web/styles/matte-apple.css missing Wave 10 contrast fix %q", want)
		}
	}

	html := v09VisibleRead(t, "web/index.html")
	for _, want := range []string{
		`id="v09RoomCampusBadge" transform="translate(219,100)"`,
		`if($('v09ImageLightbox') && !$('v09ImageLightbox').hidden){`,
		`closeV09Lightbox();`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("web/index.html missing Wave 10 fix %q", want)
		}
	}
}
