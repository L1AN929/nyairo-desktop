package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"
)

// v09DailyLivingLocalPost 在本机网关下发起一次带 CSRF 的 POST。
func v09DailyLivingLocalPost(t *testing.T, d *Desktop, base string, sess *http.Cookie, client *http.Client, body string) (int, string, map[string]any) {
	t.Helper()
	return doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodPost, v09DailyLivingRoute, body)
}

func TestV09DailyLivingRouteRegistrationAndOfflineGET(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, base, sess, client := startAuthedTestDesktop(t, closedPort)

	code, raw, doc := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodGet, v09DailyLivingRoute, "")
	if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true || doc["supported"] != false {
		t.Fatalf("offline GET expected 200 unavailable:true, got %d %s", code, raw)
	}
	if reason, _ := doc["reason"].(string); !strings.Contains(reason, "暂未连接") {
		t.Fatalf("offline GET expected calm Chinese reason, got %s", raw)
	}

	codeM, rawM, docM := doAuthedDesktopReq(t, client, base, sess, d.csrfToken, http.MethodDelete, v09DailyLivingRoute, "")
	if codeM != http.StatusMethodNotAllowed || docM["ok"] != false {
		t.Fatalf("DELETE expected 405, got %d %s", codeM, rawM)
	}
}

func TestV09DailyLivingBlocksSubjectOnlyActions(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, base, sess, client := startAuthedTestDesktop(t, closedPort)

	subjectOnly := []string{"start_meal", "finish_meal", "start_sleep", "wake_up", "attend_class", "start_study", "finish_study", "take_nap"}
	for _, action := range subjectOnly {
		if !v09DailyLivingSubjectOnlyActions[action] {
			t.Fatalf("%q must be declared subject-only", action)
		}
		if !v09DailyLivingSubjectOnlyActions[action] || v09DailyLivingPartnerActions[action] {
			t.Fatalf("%q must never be a partner action", action)
		}
		body, _ := json.Marshal(map[string]any{"action": action})
		code, raw, doc := v09DailyLivingLocalPost(t, d, base, sess, client, string(body))
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason_code"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject-only %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", action, code, raw)
		}
	}

	// op 字段与 action 字段应被同等对待，仍不能放行主体独占动作。
	codeOp, rawOp, docOp := v09DailyLivingLocalPost(t, d, base, sess, client, `{"op":"start_sleep"}`)
	if codeOp != http.StatusForbidden || docOp["reason_code"] != "FORBIDDEN_PARTNER_ACTION" {
		t.Fatalf("op=start_sleep expected 403, got %d %s", codeOp, rawOp)
	}
}

func TestV09DailyLivingPartnerAllowlist(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, base, sess, client := startAuthedTestDesktop(t, closedPort)

	allowed := map[string]string{
		"bring_meal_treat":       `{"action":"bring_meal_treat","treat_cn":"热奶茶","note_cn":"放在桌边，趁热喝"}`,
		"leave_sleep_note":       `{"action":"leave_sleep_note","note_cn":"醒来再看，今天也辛苦了"}`,
		"leave_after_class_note": `{"action":"leave_after_class_note","note_cn":"下课后慢慢走，不着急"}`,
		"quiet_study_company":    `{"action":"quiet_study_company","duration_minutes":30}`,
		"update_timetable":       `{"action":"update_timetable","weekday":"周二","courses":[{"title_cn":"现代视觉与设计史","start_hhmm":"10:00","end_hhmm":"11:35","place_cn":"教学楼 302"}]}`,
		"update_sleep_rhythm":    `{"action":"update_sleep_rhythm","wake_hhmm":"07:00","sleep_hhmm":"23:10","weekend_wake_hhmm":"08:20"}`,
	}
	for action, body := range allowed {
		if !v09DailyLivingPartnerActions[action] {
			t.Fatalf("%q must be a partner action", action)
		}
		if v09DailyLivingSubjectOnlyActions[action] {
			t.Fatalf("%q must not also be subject-only", action)
		}
		code, raw, doc := v09DailyLivingLocalPost(t, d, base, sess, client, body)
		// 后端离线时放行动作应优雅降级为 200 unavailable:true，而不是被本地拦截。
		if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true {
			t.Fatalf("allowed %q expected 200 unavailable:true, got %d %s", action, code, raw)
		}
	}

	// 未知动作必须在触达后端前返回 400。
	codeUnknown, rawUnknown, docUnknown := v09DailyLivingLocalPost(t, d, base, sess, client, `{"action":"make_breakfast_for_ta"}`)
	if codeUnknown != http.StatusBadRequest || docUnknown["reason_code"] != "UNKNOWN_ACTION" {
		t.Fatalf("unknown action expected 400 UNKNOWN_ACTION, got %d %s", codeUnknown, rawUnknown)
	}

	// 缺少动作字段。
	codeMissing, rawMissing, docMissing := v09DailyLivingLocalPost(t, d, base, sess, client, `{"note_cn":"只有一句话"}`)
	if codeMissing != http.StatusBadRequest || docMissing["reason_code"] != "MISSING_ACTION" {
		t.Fatalf("missing action expected 400 MISSING_ACTION, got %d %s", codeMissing, rawMissing)
	}

	// 缺少 CSRF 时由本机校验直接拒绝。
	req, err := http.NewRequest(http.MethodPost, base+v09DailyLivingRoute, strings.NewReader(allowed["bring_meal_treat"]))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.AddCookie(sess)
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST without CSRF: %v", err)
	}
	rawNoCSRF, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST without CSRF expected 403, got %d %s", resp.StatusCode, string(rawNoCSRF))
	}
}

func TestV09DailyLivingPresenceAnchorsAndCopy(t *testing.T) {
	indexRaw, err := os.ReadFile("web/index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	index := string(indexRaw)

	for _, anchor := range []string{
		`id="v09DailyLivingStageHost"`,
		`id="v09RoomCampusBadge"`,
		`id="v09RoomCampusBadgeText"`,
		`id="v09RoomSubjectPresence"`,
		`src="/js/v09-daily-living.js"`,
		`出门在外 · 稍后回来`,
	} {
		if !strings.Contains(index, anchor) {
			t.Fatalf("web/index.html missing anchor %s", anchor)
		}
	}
	if strings.Index(index, `id="v09DailyLivingStageHost"`) > strings.Index(index, `id="v09DeskContainersCard"`) {
		t.Fatalf("daily living stage host must be mounted above the desk containers card")
	}
	// 既有静态人称模板共 7 处（5 行），本模块不得新增任何硬编码人称字符。
	bannedPronoun := string(rune(0x5979))
	if strings.Count(index, bannedPronoun) > 7 {
		t.Fatalf("web/index.html must not gain new hardcoded pronoun characters, count=%d", strings.Count(index, bannedPronoun))
	}

	jsRaw, err := os.ReadFile("web/js/v09-daily-living.js")
	if err != nil {
		t.Fatalf("read web/js/v09-daily-living.js: %v", err)
	}
	js := string(jsRaw)
	for _, want := range []string{
		"v09DailyLivingStageHost",
		"v09DailyLivingStyle",
		"24 小时今日作息时间轨",
		"timeline_slots",
		"每周常规安排、作息与自主调度",
		"update_schedule",
		"upsert_date_override",
		"update_llm_control",
		"llm_plan_today",
		"llm_replan_now",
		"update_sleep_rhythm",
		"bring_meal_treat",
		"leave_sleep_note",
		"leave_return_note",
		"quiet_company",
		"nyairo:daily-living-updated",
		"__nyairoDailyLivingState",
		"给 TA 带份吃的",
		"轻手轻脚掖被角 / 留句醒来再看",
		"回来再看的小纸条",
		"安静陪一会儿",
		"大模型自主生活微调",
		"让 TA 规划今天空档",
		"此刻随心换件事",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/v09-daily-living.js missing %q", want)
		}
	}

	roomRaw, err := os.ReadFile("web/js/room-stage.js")
	if err != nil {
		t.Fatalf("read web/js/room-stage.js: %v", err)
	}
	room := string(roomRaw)
	for _, want := range []string{
		"nyairo:daily-living-updated",
		"v09RoomCampusBadge",
		"v09DailyLivingKind",
		"外出上课中",
		"盖着被子安静睡着了",
	} {
		if !strings.Contains(room, want) {
			t.Fatalf("web/js/room-stage.js missing %q", want)
		}
	}
}

func TestV09DailyLivingNoSymbolOtherCharacters(t *testing.T) {
	for _, path := range []string{
		"v09_daily_living.go",
		"web/js/v09-daily-living.js",
		"v09_daily_living_test.go",
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for idx, r := range string(raw) {
			if unicode.Is(unicode.So, r) {
				line := 1 + strings.Count(string(raw)[:idx], "\n")
				t.Fatalf("%s contains unicode.So symbol %q at line %d", path, string(r), line)
			}
		}
	}
}

// TestV09DailyLivingLeaveOutingNote 校验新的伴侣动作「出门贴心提醒」的放行与字段校验。
func TestV09DailyLivingLeaveOutingNote(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, base, sess, client := startAuthedTestDesktop(t, closedPort)

	if !v09DailyLivingPartnerActions["leave_outing_note"] {
		t.Fatalf("leave_outing_note must be a partner action")
	}
	if v09DailyLivingSubjectOnlyActions["leave_outing_note"] {
		t.Fatalf("leave_outing_note must not be subject-only")
	}

	// 合法请求（带布尔 remind_umbrella）→ 后端离线时优雅降级为 200 unavailable:true。
	valid, _ := json.Marshal(map[string]any{
		"action":          "leave_outing_note",
		"note_cn":         "出门记得带伞，路上慢慢走",
		"remind_umbrella": true,
	})
	code, raw, doc := v09DailyLivingLocalPost(t, d, base, sess, client, string(valid))
	if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true {
		t.Fatalf("valid leave_outing_note expected 200 unavailable:true, got %d %s", code, raw)
	}

	// 不带 remind_umbrella 也应当放行。
	noRemind, _ := json.Marshal(map[string]any{
		"action":  "leave_outing_note",
		"note_cn": "晚点回来也没关系",
	})
	code2, raw2, doc2 := v09DailyLivingLocalPost(t, d, base, sess, client, string(noRemind))
	if code2 != http.StatusOK || doc2["unavailable"] != true {
		t.Fatalf("leave_outing_note without umbrella expected 200 unavailable:true, got %d %s", code2, raw2)
	}

	// 缺 note_cn → 400 MISSING_REQUIRED_FIELDS。
	missing, _ := json.Marshal(map[string]any{"action": "leave_outing_note", "remind_umbrella": true})
	code3, raw3, doc3 := v09DailyLivingLocalPost(t, d, base, sess, client, string(missing))
	if code3 != http.StatusBadRequest || doc3["reason_code"] != "MISSING_REQUIRED_FIELDS" {
		t.Fatalf("missing note_cn expected 400 MISSING_REQUIRED_FIELDS, got %d %s", code3, raw3)
	}

	// note_cn 不是字符串 → 400。
	notStr, _ := json.Marshal(map[string]any{"action": "leave_outing_note", "note_cn": 42})
	code4, raw4, doc4 := v09DailyLivingLocalPost(t, d, base, sess, client, string(notStr))
	if code4 != http.StatusBadRequest {
		t.Fatalf("non-string note_cn expected 400, got %d %s", code4, raw4)
	}
	if doc4["reason_code"] != "MISSING_REQUIRED_FIELDS" && doc4["reason_code"] != "INVALID_FIELDS" {
		t.Fatalf("non-string note_cn expected calm validation reason, got %v", doc4["reason_code"])
	}

	// 超长 note_cn（301 字符）→ 400。
	tooLong, _ := json.Marshal(map[string]any{"action": "leave_outing_note", "note_cn": strings.Repeat("嘱", 301)})
	code5, raw5, _ := v09DailyLivingLocalPost(t, d, base, sess, client, string(tooLong))
	if code5 != http.StatusBadRequest {
		t.Fatalf("overlong note_cn expected 400, got %d %s", code5, raw5)
	}

	// remind_umbrella 非布尔 → 400 INVALID_FIELDS。
	badBool, _ := json.Marshal(map[string]any{
		"action":          "leave_outing_note",
		"note_cn":         "带伞",
		"remind_umbrella": "yes",
	})
	code6, raw6, doc6 := v09DailyLivingLocalPost(t, d, base, sess, client, string(badBool))
	if code6 != http.StatusBadRequest || doc6["reason_code"] != "INVALID_FIELDS" {
		t.Fatalf("non-bool remind_umbrella expected 400 INVALID_FIELDS, got %d %s", code6, raw6)
	}

	badNum, _ := json.Marshal(map[string]any{
		"action":          "leave_outing_note",
		"note_cn":         "带伞",
		"remind_umbrella": 1,
	})
	code7, raw7, doc7 := v09DailyLivingLocalPost(t, d, base, sess, client, string(badNum))
	if code7 != http.StatusBadRequest || doc7["reason_code"] != "INVALID_FIELDS" {
		t.Fatalf("numeric remind_umbrella expected 400 INVALID_FIELDS, got %d %s", code7, raw7)
	}
}

// TestV09DailyLivingNewSubjectOnlyActions 校验 5 个新增主体独占动作仍在触达后端前被拒。
func TestV09DailyLivingNewSubjectOnlyActions(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, base, sess, client := startAuthedTestDesktop(t, closedPort)

	for _, action := range []string{"go_to_library", "attend_club", "go_errand_outing", "prepare_meal", "take_shower"} {
		if !v09DailyLivingSubjectOnlyActions[action] {
			t.Fatalf("%q must be declared subject-only", action)
		}
		if v09DailyLivingPartnerActions[action] {
			t.Fatalf("%q must never be a partner action", action)
		}
		body, _ := json.Marshal(map[string]any{"action": action})
		code, raw, doc := v09DailyLivingLocalPost(t, d, base, sess, client, string(body))
		if code != http.StatusForbidden || doc["reason_code"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject-only %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", action, code, raw)
		}
	}
}

// TestV09DailyLivingWave4BackendLimits 校验 Wave 4 收紧后的后端上限：
// 每天最多 6 门课、留言最多 80 个字符、起床与睡觉不能是同一时刻。
func TestV09DailyLivingWave4BackendLimits(t *testing.T) {
	if v09DailyLivingMaxCoursesPerDay != 6 {
		t.Fatalf("v09DailyLivingMaxCoursesPerDay must be 6, got %d", v09DailyLivingMaxCoursesPerDay)
	}
	if v09DailyLivingMaxNoteRunes != 80 {
		t.Fatalf("v09DailyLivingMaxNoteRunes must be 80, got %d", v09DailyLivingMaxNoteRunes)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	d, base, sess, client := startAuthedTestDesktop(t, closedPort)

	courses := make([]map[string]any, 0, 7)
	for i := 0; i < 7; i++ {
		courses = append(courses, map[string]any{
			"title_cn":   "课程" + strconv.Itoa(i+1),
			"start_hhmm": "08:00",
			"end_hhmm":   "08:45",
		})
	}
	tooMany, _ := json.Marshal(map[string]any{
		"action":  "update_timetable",
		"weekday": "周一",
		"courses": courses,
	})
	code, raw, doc := v09DailyLivingLocalPost(t, d, base, sess, client, string(tooMany))
	if code != http.StatusBadRequest || doc["reason_code"] != "INVALID_COURSES" {
		t.Fatalf("7 courses expected 400 INVALID_COURSES, got %d %s", code, raw)
	}

	sixCourses := courses[:6]
	okSix, _ := json.Marshal(map[string]any{
		"action":  "update_timetable",
		"weekday": "周一",
		"courses": sixCourses,
	})
	codeSix, rawSix, docSix := v09DailyLivingLocalPost(t, d, base, sess, client, string(okSix))
	if codeSix != http.StatusOK || docSix["unavailable"] != true {
		t.Fatalf("6 courses expected 200 unavailable:true, got %d %s", codeSix, rawSix)
	}

	longNote, _ := json.Marshal(map[string]any{
		"action":  "leave_sleep_note",
		"note_cn": strings.Repeat("嘱", 81),
	})
	codeLong, rawLong, docLong := v09DailyLivingLocalPost(t, d, base, sess, client, string(longNote))
	if codeLong != http.StatusBadRequest || docLong["reason_code"] != "MISSING_REQUIRED_FIELDS" {
		t.Fatalf("81-rune note expected 400 MISSING_REQUIRED_FIELDS, got %d %s", codeLong, rawLong)
	}

	eightyNote, _ := json.Marshal(map[string]any{
		"action":  "leave_sleep_note",
		"note_cn": strings.Repeat("嘱", 80),
	})
	codeEighty, rawEighty, docEighty := v09DailyLivingLocalPost(t, d, base, sess, client, string(eightyNote))
	if codeEighty != http.StatusOK || docEighty["unavailable"] != true {
		t.Fatalf("80-rune note expected 200 unavailable:true, got %d %s", codeEighty, rawEighty)
	}

	sameClock, _ := json.Marshal(map[string]any{
		"action":     "update_sleep_rhythm",
		"wake_hhmm":  "07:30",
		"sleep_hhmm": "07:30",
	})
	codeSame, rawSame, docSame := v09DailyLivingLocalPost(t, d, base, sess, client, string(sameClock))
	if codeSame != http.StatusBadRequest || docSame["reason_code"] != "INVALID_TIME_RANGE" {
		t.Fatalf("wake==sleep expected 400 INVALID_TIME_RANGE, got %d %s", codeSame, rawSame)
	}

	weekendSameClock, _ := json.Marshal(map[string]any{
		"action":            "update_sleep_rhythm",
		"weekend_wake_hhmm": "08:30",
		"sleep_hhmm":        "08:30",
	})
	codeWknd, rawWknd, docWknd := v09DailyLivingLocalPost(t, d, base, sess, client, string(weekendSameClock))
	if codeWknd != http.StatusBadRequest || docWknd["reason_code"] != "INVALID_TIME_RANGE" {
		t.Fatalf("weekend_wake==sleep expected 400 INVALID_TIME_RANGE, got %d %s", codeWknd, rawWknd)
	}

	onlyWake, _ := json.Marshal(map[string]any{
		"action":    "update_sleep_rhythm",
		"wake_hhmm": "07:30",
	})
	codeOne, rawOne, docOne := v09DailyLivingLocalPost(t, d, base, sess, client, string(onlyWake))
	if codeOne != http.StatusOK || docOne["unavailable"] != true {
		t.Fatalf("single wake clock expected 200 unavailable:true, got %d %s", codeOne, rawOne)
	}
}

// TestV09DailyLivingWave4JSContract 校验前端补齐了服务端时钟、数组随身物、草稿清理与错误码文案。
func TestV09DailyLivingWave4JSContract(t *testing.T) {
	js := v09VisibleRead(t, "web/js/v09-daily-living.js")

	for _, want := range []string{
		"serverNowMinutes",
		"local_hhmm",
		"clock_hm",
		"progress_pct",
		"remaining_minutes",
		"Array.isArray(arr)",
		"parts.join(\"、\")",
		"hasServerDoc",
		"clearDraftFields",
		"TIMETABLE_LIMIT",
		"INVALID_TIME_RANGE",
		"INVALID_TIME_FORMAT",
		"每天最多排 6 门课",
		"起床时间和睡觉时间不能选成同一个时刻",
		"这一段刚满，即将切换",
		"#v09DailyLivingStageHost input[data-dl-field=\"custom_treat\"]",
		"SIGNATURE_VOLATILE_KEYS",
		"hostHasActiveField",
		"block_place",
		"maxlength=\"80\"",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("web/js/v09-daily-living.js missing Wave 4 hook %q", want)
		}
	}
	if strings.Contains(js, `maxlength="300"`) {
		t.Fatalf("web/js/v09-daily-living.js must align note inputs to maxlength 80")
	}
}

// TestV09LivingPanelsDeadlinesDeclared 校验 renderSchedule 在严格模式下声明了 deadlines 数组。
func TestV09LivingPanelsDeadlinesDeclared(t *testing.T) {
	js := v09VisibleRead(t, "web/js/v09-living-panels.js")
	if !strings.Contains(js, "const deadlines = [];") {
		t.Fatalf("web/js/v09-living-panels.js must declare const deadlines = []")
	}
}

// TestV09DailyLivingRichFieldsSurviveScrub 校验伴侣可见的穿搭 / 餐食 / 手账字段不被脱敏误删。
func TestV09DailyLivingRichFieldsSurviveScrub(t *testing.T) {
	raw := map[string]any{
		"today_meals": []any{
			map[string]any{"slot_cn": "早", "dish_cn": "豆浆油条", "status": "done"},
			map[string]any{"slot_cn": "午", "dish_cn": "番茄鸡蛋面", "flavor_note_cn": "微酸开胃", "status": "active"},
		},
		"weather_outfit": map[string]any{
			"weather_cn":          "小雨",
			"temperature_band_cn": "13 到 19 度",
			"outfit_cn":           "薄外套加长裤",
			"carry_items_cn":      "折叠伞、帆布袋",
			"umbrella_needed":     true,
		},
		"daily_journal": []any{
			map[string]any{"time_hm": "08:10", "title_cn": "起床洗漱", "detail_cn": "拉开窗帘，外面有点阴"},
		},
		"yesterday_journal_summary": "昨天在图书馆待到傍晚，回来煮了碗面。",
		"affection_score":           88,
		"private_note":              "不该出现的私密原文",
	}
	out := scrubPartnerV09DailyLiving(raw)
	if out == nil {
		t.Fatalf("scrub must return a document")
	}
	if _, ok := out["today_meals"].([]any); !ok {
		t.Fatalf("today_meals must survive partner scrub, got %T", out["today_meals"])
	}
	if wo, ok := out["weather_outfit"].(map[string]any); !ok || wo["umbrella_needed"] != true {
		t.Fatalf("weather_outfit must survive with umbrella_needed, got %#v", out["weather_outfit"])
	}
	if _, ok := out["daily_journal"].([]any); !ok {
		t.Fatalf("daily_journal must survive partner scrub, got %T", out["daily_journal"])
	}
	if s, _ := out["yesterday_journal_summary"].(string); s == "" {
		t.Fatalf("yesterday_journal_summary must survive partner scrub")
	}
	if _, has := out["affection_score"]; has {
		t.Fatalf("affection_score must be stripped for partner view")
	}
	if _, has := out["private_note"]; has {
		t.Fatalf("private_note must be stripped for partner view")
	}
	if out["view"] != "partner_default" || out["private_text_included"] != false {
		t.Fatalf("partner view guards must be present, got %#v", out)
	}
}

// TestV09DailyLivingWave6ScrubPreservesNextActivityAndHabits 校验 Wave 6 新增的
// 下一段预告与作息习惯在伴侣脱敏后原样保留，同时私密备注仍被剥掉。
func TestV09DailyLivingWave6ScrubPreservesNextActivityAndHabits(t *testing.T) {
	raw := map[string]any{
		"next_activity": map[string]any{
			"kind":          "eating",
			"start_hm":      "12:00",
			"label_cn":      "午饭",
			"place_cn":      "房间",
			"minutes_until": 105,
			"is_tomorrow":   false,
		},
		"rhythm_habits": map[string]any{
			"study_streak_days": 3,
			"favorite_treat_cn": "红豆包",
			"meals_regular_cn":  "三餐规律",
		},
		"private_note": "不该出现的私密原文",
	}
	out := scrubPartnerV09DailyLiving(raw)
	if out == nil {
		t.Fatalf("scrub must return a document")
	}
	na, ok := out["next_activity"].(map[string]any)
	if !ok {
		t.Fatalf("next_activity must survive partner scrub, got %T", out["next_activity"])
	}
	if na["start_hm"] != "12:00" || na["kind"] != "eating" {
		t.Fatalf("next_activity fields must survive intact, got %#v", na)
	}
	rh, ok := out["rhythm_habits"].(map[string]any)
	if !ok {
		t.Fatalf("rhythm_habits must survive partner scrub, got %T", out["rhythm_habits"])
	}
	if rh["favorite_treat_cn"] != "红豆包" || rh["meals_regular_cn"] != "三餐规律" {
		t.Fatalf("rhythm_habits fields must survive intact, got %#v", rh)
	}
	if _, has := out["private_note"]; has {
		t.Fatalf("private_note must still be stripped for partner view")
	}
	if out["view"] != "partner_default" || out["private_text_included"] != false {
		t.Fatalf("partner view guards must be present, got %#v", out)
	}
}

// TestV09DailyLivingRichSurfaceEmbeddedJS 校验三个前端文件都落地了新的起居种类与手账/穿搭渲染，
// 且保持纯 LF、无表情符号、无额外轮询请求。
func TestV09DailyLivingRichSurfaceEmbeddedJS(t *testing.T) {
	newKinds := []string{"cooking_prep", "evening_shower", "library_study", "club_activity", "errand_outing"}

	files := map[string][]string{
		"web/js/v09-daily-living.js": append([]string{
			"leave_outing_note", "today_meals", "weather_outfit", "daily_journal",
			"yesterday_journal_summary", "出门贴心提醒", "今日生活手账", "今日穿搭与餐食",
			"remind_umbrella", "outing_note",
		}, newKinds...),
		"web/js/room-stage.js": append([]string{
			"在馆自习中", "社团活动中", "出门采购中", "外出上课中",
		}, newKinds...),
		"web/js/pocket-phone.js": append([]string{
			"__nyairoDailyLivingState", "today_meals", "weather_outfit", "daily_journal",
			"生活起居与手账",
		}, newKinds...),
	}

	for path, wants := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		if strings.Contains(text, "\r\n") {
			t.Fatalf("%s must stay pure LF", path)
		}
		for idx, r := range text {
			if unicode.Is(unicode.So, r) {
				line := 1 + strings.Count(text[:idx], "\n")
				t.Fatalf("%s contains unicode.So symbol %q at line %d", path, string(r), line)
			}
		}
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing %q", path, want)
			}
		}
	}

	// 无硬编码人称。
	for _, path := range []string{"web/js/v09-daily-living.js", "v09_daily_living.go"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		badWords := []string{string(rune(0x5979)), string(rune(0x4ED6)), string([]rune{0x5343, 0x4EE3})}
		for _, bad := range badWords {
			if strings.Contains(string(raw), bad) {
				t.Fatalf("%s must not hardcode pronoun/name %q", path, bad)
			}
		}
	}

	// 随身小手机绝不额外请求起居接口，只读共享缓存。
	phoneRaw, err := os.ReadFile("web/js/pocket-phone.js")
	if err != nil {
		t.Fatalf("read pocket-phone.js: %v", err)
	}
	if strings.Contains(string(phoneRaw), "/api/v09/daily-living") {
		t.Fatalf("pocket-phone.js must not fetch /api/v09/daily-living directly")
	}
	if !strings.Contains(string(phoneRaw), "window.__nyairoDailyLivingState") {
		t.Fatalf("pocket-phone.js must read the shared window.__nyairoDailyLivingState cache")
	}
}

// TestV09DailyLivingOpenScheduleAndLLMDirector 校验开放日程、跨午夜时段、大模型调度与上游错误透传。
func TestV09DailyLivingOpenScheduleAndLLMDirector(t *testing.T) {
	if len(v09DailyLivingPartnerActions) != 14 {
		t.Fatalf("expected 14 partner actions, got %d", len(v09DailyLivingPartnerActions))
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)

	// 14 个放行动作在后端离线时均通过本机校验并降级为 200 unavailable:true。
	all14 := map[string]string{
		"bring_meal_treat":       `{"action":"bring_meal_treat","treat_cn":"热抹茶豆乳","note_cn":"放在台灯旁边"}`,
		"leave_sleep_note":       `{"action":"leave_sleep_note","note_cn":"好好补觉","tuck_blanket":true}`,
		"leave_return_note":      `{"action":"leave_return_note","note_cn":"回来记得喝口温水"}`,
		"leave_after_class_note": `{"action":"leave_after_class_note","note_cn":"慢慢走回来"}`,
		"quiet_company":          `{"action":"quiet_company","duration_minutes":25}`,
		"quiet_study_company":    `{"action":"quiet_study_company","duration_minutes":30}`,
		"update_schedule":        `{"action":"update_schedule","weekday":"周一","blocks":[{"title_cn":"夜班值守","start_hm":"21:00","end_hm":"06:00","location_cn":"值班室","away_from_home":true,"primitive":"engaged_away"}]}`,
		"update_timetable":       `{"action":"update_timetable","weekday":"周二","courses":[{"title_cn":"研讨工作坊","start_hhmm":"10:00","end_hhmm":"11:30","place_cn":"三楼会议室"}]}`,
		"upsert_date_override":   `{"action":"upsert_date_override","local_date":"2026-11-25","mode":"day_off"}`,
		"update_sleep_rhythm":    `{"action":"update_sleep_rhythm","wake_hm":"17:00","sleep_hm":"09:00","weekend_wake_hhmm":"17:30"}`,
		"leave_outing_note":      `{"action":"leave_outing_note","note_cn":"早晚起风了，外套带好","remind_umbrella":true}`,
		"update_llm_control":     `{"action":"update_llm_control","enabled":true,"auto_daily_plan":false,"veg_friendly_default":true}`,
		"llm_plan_today":         `{"action":"llm_plan_today"}`,
		"llm_replan_now":         `{"action":"llm_replan_now"}`,
	}
	for action, body := range all14 {
		if !v09DailyLivingPartnerActions[action] {
			t.Fatalf("%q must be allowed in v09DailyLivingPartnerActions", action)
		}
		code, raw, doc := v09DailyLivingLocalPost(t, dOff, baseOff, sessOff, clientOff, body)
		if code != http.StatusOK || doc["ok"] != false || doc["unavailable"] != true {
			t.Fatalf("allowed action %q offline expected 200 unavailable:true, got %d %s", action, code, raw)
		}
	}

	// override replace & clear 也应放行。
	for _, body := range []string{
		`{"action":"upsert_date_override","local_date":"2026-11-26","mode":"replace","blocks":[{"title_cn":"咖啡馆画画","start_hm":"14:00","end_hm":"16:30","location_cn":"转角咖啡馆","away_from_home":true,"primitive":"casual_away"}]}`,
		`{"action":"upsert_date_override","local_date":"2026-11-26","mode":"clear"}`,
	} {
		code, raw, doc := v09DailyLivingLocalPost(t, dOff, baseOff, sessOff, clientOff, body)
		if code != http.StatusOK || doc["unavailable"] != true {
			t.Fatalf("override %s expected 200 unavailable:true, got %d %s", body, code, raw)
		}
	}

	// 新增仅本人可执行动作返回 403 FORBIDDEN_PARTNER_ACTION。
	for _, subjectOnly := range []string{"start_activity", "finish_activity", "skip_block"} {
		code, raw, doc := v09DailyLivingLocalPost(t, dOff, baseOff, sessOff, clientOff, `{"action":"`+subjectOnly+`"}`)
		if code != http.StatusForbidden || doc["reason_code"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("subject-only %q expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", subjectOnly, code, raw)
		}
	}

	// update_schedule 校验：起止相同、超过 16 小时、超过 8 段、非法日期、非布尔 llm_control 均被拦截返回 400。
	badBlocksPayloads := []string{
		`{"action":"update_schedule","weekday":"周一","blocks":[{"title_cn":"空转","start_hm":"21:00","end_hm":"21:00"}]}`,
		`{"action":"update_schedule","weekday":"周一","blocks":[{"title_cn":"太长班次","start_hm":"08:00","end_hm":"02:00"}]}`,
	}
	nineBlocks := make([]map[string]any, 0, 9)
	for i := 0; i < 9; i++ {
		nineBlocks = append(nineBlocks, map[string]any{
			"title_cn": "片段" + strconv.Itoa(i+1),
			"start_hm": "09:00",
			"end_hm":   "09:30",
		})
	}
	nineRaw, _ := json.Marshal(map[string]any{
		"action":  "update_schedule",
		"weekday": "周三",
		"blocks":  nineBlocks,
	})
	badBlocksPayloads = append(badBlocksPayloads, string(nineRaw))
	for _, badBody := range badBlocksPayloads {
		code, raw, doc := v09DailyLivingLocalPost(t, dOff, baseOff, sessOff, clientOff, badBody)
		if code != http.StatusBadRequest || doc["reason_code"] != "INVALID_BLOCKS" {
			t.Fatalf("invalid schedule %s expected 400 INVALID_BLOCKS, got %d %s", badBody, code, raw)
		}
	}

	badFieldPayloads := []string{
		`{"action":"upsert_date_override","local_date":"2026/11/25","mode":"day_off"}`,
		`{"action":"upsert_date_override","local_date":"2026-11-25","mode":"unknown_mode"}`,
		`{"action":"update_llm_control","enabled":"yes"}`,
	}
	for _, badBody := range badFieldPayloads {
		code, raw, doc := v09DailyLivingLocalPost(t, dOff, baseOff, sessOff, clientOff, badBody)
		if code != http.StatusBadRequest || doc["reason_code"] != "INVALID_FIELDS" {
			t.Fatalf("invalid fields %s expected 400 INVALID_FIELDS, got %d %s", badBody, code, raw)
		}
	}
	codeEmptyLLM, rawEmptyLLM, docEmptyLLM := v09DailyLivingLocalPost(t, dOff, baseOff, sessOff, clientOff, `{"action":"update_llm_control"}`)
	if codeEmptyLLM != http.StatusBadRequest || docEmptyLLM["reason_code"] != "MISSING_REQUIRED_FIELDS" {
		t.Fatalf("empty update_llm_control expected 400 MISSING_REQUIRED_FIELDS, got %d %s", codeEmptyLLM, rawEmptyLLM)
	}

	// 实时回环 Mock：验证 503 LLM_UNCONFIGURED 透传、POST 成功透传 llm_calls=1、GET 强制 llm_calls=0 及字段保留。
	var mu sync.Mutex
	llmConfigured := false
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"v09-open-csrf"}`))
			return
		}
		if r.URL.Path != v09DailyLivingUpstreamPath {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"ROUTE_NOT_FOUND"}`))
			return
		}
		if r.Method == http.MethodPost {
			mu.Lock()
			cfg := llmConfigured
			mu.Unlock()
			if !cfg {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"ok":false,"reason_code":"LLM_UNCONFIGURED","reason":"LLM_UNCONFIGURED","detail":"No model configured"}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"ok": true,
				"llm_calls": 1,
				"current_state": {"primitive":"engaged_away","title_cn":"产品设计梳理","location_cn":"公司工位","is_away":true},
				"weekly_schedule": {"mon":[{"title_cn":"夜班值守","start_hm":"21:00","end_hm":"06:00"}]},
				"llm_control": {"enabled":true,"configured":true,"calls_today":1,"last_decision_cn":"下午空档安排了半小时散步"},
				"llm_day_plan": {"date":"2026-11-24","thought_cn":"趁晴天出去透口气"}
			}`))
			return
		}
		// GET 返回即便后端误带非零 llm_calls 与敏感键也必须被桌面代理脱敏。
		_, _ = w.Write([]byte(`{
			"ok": true,
			"llm_calls": 9,
			"current_state": {"primitive":"free","title_cn":"在家休息","location_cn":"客厅","is_away":false},
			"weekly_schedule": {"mon":[{"title_cn":"夜班值守","start_hm":"21:00","end_hm":"06:00"}]},
			"llm_control": {"enabled":true,"configured":true,"calls_today":1,"last_decision_cn":"先泡杯热饮再看看书"},
			"llm_day_plan": {"date":"2026-11-24","thought_cn":"午后节奏可以慢一点"},
			"api_key": "sk-should-be-stripped"
		}`))
	}))
	defer mockDay.Close()

	dLive, baseLive, sessLive, clientLive := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	code503, raw503, doc503 := v09DailyLivingLocalPost(t, dLive, baseLive, sessLive, clientLive, `{"action":"llm_plan_today"}`)
	if code503 != http.StatusServiceUnavailable || doc503["ok"] != false || doc503["reason_code"] != "LLM_UNCONFIGURED" {
		t.Fatalf("unconfigured llm_plan_today expected 503 LLM_UNCONFIGURED, got %d %s", code503, raw503)
	}

	mu.Lock()
	llmConfigured = true
	mu.Unlock()

	code200, raw200, doc200 := v09DailyLivingLocalPost(t, dLive, baseLive, sessLive, clientLive, `{"action":"llm_plan_today"}`)
	if code200 != http.StatusOK || doc200["ok"] != true {
		t.Fatalf("configured llm_plan_today expected 200 ok:true, got %d %s", code200, raw200)
	}
	if calls, _ := doc200["llm_calls"].(float64); calls != 1 {
		t.Fatalf("configured llm_plan_today expected llm_calls=1, got %v in %s", doc200["llm_calls"], raw200)
	}

	codeGet, rawGet, docGet := doAuthedDesktopReq(t, clientLive, baseLive, sessLive, dLive.csrfToken, http.MethodGet, v09DailyLivingRoute, "")
	if codeGet != http.StatusOK || docGet["ok"] != true {
		t.Fatalf("live GET expected 200 ok:true, got %d %s", codeGet, rawGet)
	}
	if calls, _ := docGet["llm_calls"].(float64); calls != 0 {
		t.Fatalf("GET must force llm_calls=0, got %v in %s", docGet["llm_calls"], rawGet)
	}
	dlNested, ok := docGet["daily_living"].(map[string]any)
	if !ok {
		t.Fatalf("expected daily_living map in GET response: %s", rawGet)
	}
	for _, keepKey := range []string{"weekly_schedule", "llm_control", "llm_day_plan"} {
		if _, exists := dlNested[keepKey]; !exists {
			t.Fatalf("scrubPartnerV09DailyLiving stripped %q in %s", keepKey, rawGet)
		}
	}
	if strings.Contains(rawGet, "sk-should-be-stripped") {
		t.Fatalf("sensitive api_key leaked through scrubPartnerV09DailyLiving: %s", rawGet)
	}
}
