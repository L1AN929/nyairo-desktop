package main

// v09_daily_living.go：v0.3 可见的日常起居与开放式日程 / 可选自主调度伴侣零凭据代理
//   1. GET  /api/v09/daily-living -> /api/phone/v09/daily-living
//   2. POST /api/v09/daily-living -> /api/phone/v09/daily-living
//
// 安全铁律：
//   - 全程同源 + X-Nyairo-CSRF 双校验；不携带任何主体 capability 凭据头，
//     POST 统一走 phonePostPartnerCSRFJSON，由后端拉取 Loopback Origin 与 CSRF 令牌；
//   - POST 仅放行伴侣可做的 14 个温和动作：带份吃的、留睡觉小纸条、留回来再看小纸条、
//     留出门提醒、安静陪伴、调整每周安排/作息/单日例外、设置可选自主调度开关及触发；
//     任何主体独占动作与未知动作在触达后端前即被拒绝；
//   - 上游离线、5xx 或路由级 404 时返回 200 {ok:false, unavailable:true, supported:false}；
//     业务级 400 / 403 / 404 / 409 / 429 与结构化模型未配置/失败状态（503/502）如实透传；
//   - 请求体严格解析、限制深度、拦截任意层级的身份/凭据/暗分/反剧透键，
//     放行动作从零重建干净载荷并新铸 operation_key。

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	v09DailyLivingRoute              = "/api/v09/daily-living"
	v09DailyLivingUpstreamPath       = "/api/phone/v09/daily-living"
	v09DailyLivingSchema             = "phone.v09.daily_living.v1"
	v09DailyLivingUnavailReason      = "今日起居与日程模块暂未连接"
	v09DailyLivingMaxCoursesPerDay   = 6
	v09DailyLivingMaxBlocksPerDay    = 8
	v09DailyLivingMaxBlockSpanMin    = 16 * 60
	v09DailyLivingMaxBodyBytes       = 64 * 1024
	v09DailyLivingMaxNestedDepth     = 24
	v09DailyLivingMaxNoteRunes       = 80
	v09DailyLivingMaxTreatRunes      = 40
	v09DailyLivingMaxCourseTitleRune = 40
	v09DailyLivingMaxPlaceRunes      = 40
)

// v09DailyLivingPartnerActions 是 /api/v09/daily-living 伴侣端唯一放行的 14 个动作。
var v09DailyLivingPartnerActions = map[string]bool{
	"bring_meal_treat":       true,
	"leave_sleep_note":       true,
	"leave_return_note":      true,
	"leave_after_class_note": true,
	"quiet_company":          true,
	"quiet_study_company":    true,
	"update_schedule":        true,
	"update_timetable":       true,
	"upsert_date_override":   true,
	"update_sleep_rhythm":    true,
	"leave_outing_note":      true,
	"update_llm_control":     true,
	"llm_plan_today":         true,
	"llm_replan_now":         true,
}

// v09DailyLivingSubjectOnlyActions 显式列明主体独占的起居动作，仅用于审计与单测校验。
var v09DailyLivingSubjectOnlyActions = map[string]bool{
	"start_activity":   true,
	"finish_activity":  true,
	"skip_block":       true,
	"start_meal":       true,
	"finish_meal":      true,
	"start_sleep":      true,
	"wake_up":          true,
	"attend_class":     true,
	"start_study":      true,
	"finish_study":     true,
	"take_nap":         true,
	"skip_meal":        true,
	"leave_class":      true,
	"go_to_campus":     true,
	"back_from_class":  true,
	"go_to_library":    true,
	"attend_club":      true,
	"go_errand_outing": true,
	"prepare_meal":     true,
	"take_shower":      true,
}

var v09DailyLivingClockRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
var v09DailyLivingDateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

var v09DailyLivingAllowedBlockPrimitives = map[string]bool{
	"engaged_away": true,
	"casual_away":  true,
	"focused_home": true,
	"free_home":    true,
	"napping":      true,
}

var v09DailyLivingAllowedBlockKinds = map[string]bool{
	"in_class":      true,
	"studying":      true,
	"library_study": true,
	"club_activity": true,
	"errand_outing": true,
	"afternoon_nap": true,
	"engaged_away":  true,
	"casual_away":   true,
	"focused_home":  true,
	"free_home":     true,
	"napping":       true,
}

var v09DailyLivingAllowedRoomZones = map[string]bool{
	"bed":     true,
	"desk":    true,
	"kitchen": true,
	"entry":   true,
	"window":  true,
	"sofa":    true,
}

var v09DailyLivingWeekdays = []string{"周一", "周二", "周三", "周四", "周五", "周六", "周日"}

func (d *Desktop) registerV09DailyLivingRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc(v09DailyLivingRoute, d.handleV09DailyLiving)
}

// v09DailyLivingSameOriginCSRFOK 对写请求执行同源与 CSRF 双校验（纵深防御，网关已有一层）。
func v09DailyLivingSameOriginCSRFOK(d *Desktop, r *http.Request) bool {
	if d == nil || r == nil {
		return false
	}
	csrf := strings.TrimSpace(r.Header.Get("X-Nyairo-CSRF"))
	if csrf == "" || !constantTimeEq(csrf, d.csrfToken) {
		return false
	}
	orig := strings.TrimSpace(r.Header.Get("Origin"))
	if orig == "" {
		return false
	}
	if r.Host == d.addr {
		return orig == "http://"+d.addr || orig == "https://"+d.addr
	}
	if d.isAllowedTailscaleHost(r.Host) {
		return orig == "https://"+r.Host || orig == "http://"+r.Host
	}
	return false
}

func v09DailyLivingOffline(w http.ResponseWriter) {
	writePartnerV07JSON(w, http.StatusOK, map[string]any{
		"ok":          false,
		"unavailable": true,
		"supported":   false,
		"reason":      v09DailyLivingUnavailReason,
		"llm_calls":   0,
	})
}

// scrubPartnerV09DailyLiving 对起居快照执行伴侣视角纵深脱敏。
// 安全放行的伴侣可见字段：today_meals（今日餐食）、weather_outfit（天气与穿搭）、
// daily_journal（今日生活手账）、yesterday_journal_summary（昨日手账小结）；
// 它们不含私密原文、暗分或计数泄漏，经三层清洗后原样保留给伴侣端渲染。
func scrubPartnerV09DailyLiving(raw map[string]any) map[string]any {
	if raw == nil {
		raw = map[string]any{}
	}
	cleaned, _ := v09StripSensitiveKeysDeep(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	if scrubbed, ok := v09ScrubSecretsInValue(cleaned, 0).(map[string]any); ok && scrubbed != nil {
		cleaned = scrubbed
	}
	out := scrubPartnerMapDeep(cleaned)
	if out == nil {
		out = map[string]any{}
	}
	out["view"] = "partner_default"
	out["private_text_included"] = false
	out["llm_calls"] = 0
	return out
}

func (d *Desktop) handleV09DailyLiving(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if !portOpen(d.cfg.DayPort) {
			v09DailyLivingOffline(w)
			return
		}
		upDoc, upCode, upErr := d.phoneGetJSON(v09DailyLivingUpstreamPath, 4*time.Second)
		v09WriteUpstreamResult(
			w, upDoc, upCode, upErr,
			v09DailyLivingUnavailReason,
			"daily_living",
			v09DailyLivingSchema,
			scrubPartnerV09DailyLiving,
			nil,
		)
		return

	case http.MethodPost:
		if !v09DailyLivingSameOriginCSRFOK(d, r) {
			v09WritePartnerError(w, http.StatusForbidden, "FORBIDDEN_CSRF", nil)
			return
		}

		var rawReq map[string]any
		if !decodeStrictJSONObject(w, r, v09DailyLivingMaxBodyBytes, &rawReq) {
			v09WritePartnerError(w, http.StatusBadRequest, "BAD_JSON", nil)
			return
		}
		if v09HasBlankOrPaddedTopKey(rawReq) {
			v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
			return
		}
		if v09ExceedsMaxDepth(rawReq, v09DailyLivingMaxNestedDepth, 0) {
			v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
			return
		}
		if hit := v09ScanKeyRecursive(rawReq, func(lk string) bool { return lk == "clear_reservations" }, 0); hit != "" {
			v09WritePartnerError(w, http.StatusConflict, "SYCOPHANTIC_REASON_ERASURE_FORBIDDEN", nil)
			return
		}
		if banned := v09ScanKeyRecursive(rawReq, func(lk string) bool { return v09ForbiddenClientKeys[lk] }, 0); banned != "" {
			v09WritePartnerError(w, http.StatusBadRequest, "FORBIDDEN_CLIENT_KEY", map[string]any{"field": banned})
			return
		}

		act := v09DailyLivingExtractAction(rawReq)
		if act == "" {
			v09WritePartnerError(w, http.StatusBadRequest, "MISSING_ACTION", nil)
			return
		}
		if v09DailyLivingSubjectOnlyActions[act] {
			v09WritePartnerError(w, http.StatusForbidden, "FORBIDDEN_PARTNER_ACTION", nil)
			return
		}
		if !v09DailyLivingPartnerActions[act] {
			v09WritePartnerError(w, http.StatusBadRequest, "UNKNOWN_ACTION", nil)
			return
		}

		cleanPayload := map[string]any{
			"action":        act,
			"operation_key": mintOpKey("desk-v09-dl"),
		}

		switch act {
		case "bring_meal_treat":
			treat, treatOK := v08CleanRequiredStr(v09DailyLivingFirst(rawReq, "treat_cn", "meal_cn", "treat_label_cn"), 1, v09DailyLivingMaxTreatRunes)
			if !treatOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			cleanPayload["treat_cn"] = treat
			if note, present, valid := v08CleanOptionalStr(v09DailyLivingFirst(rawReq, "note_cn", "message_cn"), v09DailyLivingMaxNoteRunes); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["note_cn"] = note
			}

		case "leave_sleep_note":
			note, noteOK := v08CleanRequiredStr(v09DailyLivingFirst(rawReq, "note_cn", "message_cn", "body_cn"), 1, v09DailyLivingMaxNoteRunes)
			if !noteOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			cleanPayload["note_cn"] = note
			if rawTuck, has := v09DailyLivingLookup(rawReq, "tuck_blanket"); has && rawTuck != nil {
				tuck, ok := v09StrictBool(rawTuck)
				if !ok {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				cleanPayload["tuck_blanket"] = tuck
			}

		case "leave_return_note", "leave_after_class_note":
			note, noteOK := v08CleanRequiredStr(v09DailyLivingFirst(rawReq, "note_cn", "message_cn", "body_cn"), 1, v09DailyLivingMaxNoteRunes)
			if !noteOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			cleanPayload["note_cn"] = note

		case "quiet_company", "quiet_study_company":
			if rawDur, hasDur := v09DailyLivingLookup(rawReq, "duration_minutes", "minutes"); hasDur && rawDur != nil {
				dur, ok := v02StrictIntRange(rawDur, 5, 180)
				if !ok {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				cleanPayload["duration_minutes"] = dur
			}
			if note, present, valid := v08CleanOptionalStr(v09DailyLivingFirst(rawReq, "note_cn", "message_cn"), v09DailyLivingMaxNoteRunes); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["note_cn"] = note
			}

		case "leave_outing_note":
			note, noteOK := v08CleanRequiredStr(v09DailyLivingFirst(rawReq, "note_cn", "message_cn", "body_cn"), 1, v09DailyLivingMaxNoteRunes)
			if !noteOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			cleanPayload["note_cn"] = note
			if rawVal, has := v09DailyLivingLookup(rawReq, "remind_umbrella"); has && rawVal != nil {
				remind, ok := v09StrictBool(rawVal)
				if !ok {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				cleanPayload["remind_umbrella"] = remind
			}

		case "update_timetable":
			weekday, ok := v09DailyLivingCleanWeekday(v09DailyLivingFirst(rawReq, "weekday", "weekday_cn", "day"))
			if !ok {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_WEEKDAY", nil)
				return
			}
			courses, coursesOK := v09DailyLivingCleanCourses(v09DailyLivingLookupValue(rawReq, "courses"))
			if !coursesOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_COURSES", nil)
				return
			}
			cleanPayload["weekday"] = weekday
			cleanPayload["courses"] = courses

		case "update_schedule":
			weekday, ok := v09DailyLivingCleanWeekday(v09DailyLivingFirst(rawReq, "weekday", "weekday_cn", "day"))
			if !ok {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_WEEKDAY", nil)
				return
			}
			rawBlocks := v09DailyLivingLookupValue(rawReq, "blocks")
			if rawBlocks == nil {
				rawBlocks = v09DailyLivingLookupValue(rawReq, "courses")
			}
			blocks, blocksOK := v09DailyLivingCleanBlocks(rawBlocks)
			if !blocksOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_BLOCKS", nil)
				return
			}
			cleanPayload["weekday"] = weekday
			cleanPayload["blocks"] = blocks

		case "upsert_date_override":
			rawDate, _ := v09DailyLivingLookupValue(rawReq, "local_date").(string)
			dateStr := strings.TrimSpace(rawDate)
			if !v09DailyLivingDateRe.MatchString(dateStr) {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			if _, err := time.Parse("2006-01-02", dateStr); err != nil {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			rawMode, _ := v09DailyLivingLookupValue(rawReq, "mode").(string)
			mode := strings.TrimSpace(rawMode)
			switch mode {
			case "day_off", "clear":
				cleanPayload["local_date"] = dateStr
				cleanPayload["mode"] = mode
			case "replace":
				blocks, blocksOK := v09DailyLivingCleanBlocks(v09DailyLivingLookupValue(rawReq, "blocks"))
				if !blocksOK {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_BLOCKS", nil)
					return
				}
				cleanPayload["local_date"] = dateStr
				cleanPayload["mode"] = mode
				cleanPayload["blocks"] = blocks
			default:
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}

		case "update_sleep_rhythm":
			sent := 0
			for _, spec := range []struct {
				canonical string
				aliases   []string
			}{
				{canonical: "wake_hhmm", aliases: []string{"wake_hhmm", "wake_hm"}},
				{canonical: "sleep_hhmm", aliases: []string{"sleep_hhmm", "sleep_hm"}},
				{canonical: "weekend_wake_hhmm", aliases: []string{"weekend_wake_hhmm", "weekend_wake_hm"}},
			} {
				rawVal, has := v09DailyLivingLookup(rawReq, spec.aliases...)
				if !has || rawVal == nil {
					continue
				}
				clock, ok := v09DailyLivingCleanClock(rawVal)
				if !ok {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				cleanPayload[spec.canonical] = clock
				sent++
			}
			if sent == 0 {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			// 起床与睡觉是同一个时刻时，作息表会自我塌陷，直接以 400 拒绝（含周末起床时刻）。
			wakeClock, hasWake := cleanPayload["wake_hhmm"].(string)
			weekendClock, hasWeekend := cleanPayload["weekend_wake_hhmm"].(string)
			sleepClock, hasSleep := cleanPayload["sleep_hhmm"].(string)
			if hasSleep && ((hasWake && wakeClock == sleepClock) || (hasWeekend && weekendClock == sleepClock)) {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_TIME_RANGE", nil)
				return
			}

		case "update_llm_control":
			sent := 0
			for _, bField := range []string{"enabled", "auto_daily_plan", "veg_friendly_default"} {
				if rawVal, has := v09DailyLivingLookup(rawReq, bField); has && rawVal != nil {
					bv, ok := v09StrictBool(rawVal)
					if !ok {
						v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
						return
					}
					cleanPayload[bField] = bv
					sent++
				}
			}
			if rawCD, has := v09DailyLivingLookup(rawReq, "cooldown_minutes"); has && rawCD != nil {
				cd, ok := v02StrictIntRange(rawCD, 15, 720)
				if !ok {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				cleanPayload["cooldown_minutes"] = cd
				sent++
			}
			if sent == 0 {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}

		case "llm_plan_today", "llm_replan_now":
			// 仅透传干净的 action + operation_key，禁止客户端代写提示词、模型名或私人上下文。
		}

		if !portOpen(d.cfg.DayPort) {
			v09DailyLivingOffline(w)
			return
		}
		isLLMDirector := act == "llm_plan_today" || act == "llm_replan_now"
		timeout := 5 * time.Second
		if isLLMDirector {
			timeout = 30 * time.Second
		}
		upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON(v09DailyLivingUpstreamPath, cleanPayload, timeout)
		v09WriteUpstreamResultWithOptions(
			w, upDoc, upCode, upErr,
			v09DailyLivingUnavailReason,
			"daily_living",
			v09DailyLivingSchema,
			scrubPartnerV09DailyLiving,
			nil,
			isLLMDirector,
		)
		return

	default:
		v09WritePartnerError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", nil)
	}
}

// v09DailyLivingExtractAction 接受 action 或 op 字段，返回去空白后的动作名。
func v09DailyLivingExtractAction(rawReq map[string]any) string {
	if rawReq == nil {
		return ""
	}
	for _, key := range []string{"action", "op"} {
		raw, has := rawReq[key]
		if !has || raw == nil {
			continue
		}
		s, ok := raw.(string)
		if !ok {
			return ""
		}
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// v09StrictBool 只接受真正的布尔值，字符串 "true" / 数字 1 等一律视为非法类型。
func v09StrictBool(v any) (bool, bool) {
	b, ok := v.(bool)
	if !ok {
		return false, false
	}
	return b, true
}

func v09DailyLivingLookup(rawReq map[string]any, keys ...string) (any, bool) {
	for _, key := range keys {
		if v, has := rawReq[key]; has {
			return v, true
		}
	}
	return nil, false
}

func v09DailyLivingLookupValue(rawReq map[string]any, key string) any {
	v, _ := v09DailyLivingLookup(rawReq, key)
	return v
}

// v09DailyLivingFirst 依次返回第一个存在且为字符串的字段值，供清洗函数统一校验。
func v09DailyLivingFirst(rawReq map[string]any, keys ...string) any {
	for _, key := range keys {
		if v, has := rawReq[key]; has && v != nil {
			return v
		}
	}
	return nil
}

func v09DailyLivingCleanClock(raw any) (string, bool) {
	s, ok := raw.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	if !v09DailyLivingClockRe.MatchString(s) {
		return "", false
	}
	return s, true
}

// v09DailyLivingCleanWeekday 接受「周一」..「周日」或 1..7，统一归一成中文星期。
func v09DailyLivingCleanWeekday(raw any) (string, bool) {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		for _, day := range v09DailyLivingWeekdays {
			if s == day {
				return day, true
			}
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 7 {
			return v09DailyLivingWeekdays[n-1], true
		}
		return "", false
	case float64:
		if v != float64(int(v)) {
			return "", false
		}
		n := int(v)
		if n < 1 || n > 7 {
			return "", false
		}
		return v09DailyLivingWeekdays[n-1], true
	default:
		return "", false
	}
}

// v09DailyLivingCleanCourses 校验并且只重建课表允许的字段，最多 12 门。
func v09DailyLivingCleanCourses(raw any) ([]any, bool) {
	if raw == nil {
		return nil, false
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	if len(items) > v09DailyLivingMaxCoursesPerDay {
		return nil, false
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		node, ok := item.(map[string]any)
		if !ok || node == nil {
			return nil, false
		}
		title, titleOK := v08CleanRequiredStr(v09DailyLivingFirst(node, "title_cn", "course_title_cn", "title", "name_cn"), 1, v09DailyLivingMaxCourseTitleRune)
		if !titleOK {
			return nil, false
		}
		start, startOK := v09DailyLivingCleanClock(v09DailyLivingFirst(node, "start_hhmm", "start", "begin_hhmm"))
		if !startOK {
			return nil, false
		}
		end, endOK := v09DailyLivingCleanClock(v09DailyLivingFirst(node, "end_hhmm", "end", "finish_hhmm"))
		if !endOK {
			return nil, false
		}
		if !v09DailyLivingClockBefore(start, end) {
			return nil, false
		}
		course := map[string]any{
			"title_cn":   title,
			"start_hhmm": start,
			"end_hhmm":   end,
		}
		if cid, present, valid := v09CleanIDToken(node["course_id"], false); !valid {
			return nil, false
		} else if present {
			course["course_id"] = cid
		}
		if place, present, valid := v08CleanOptionalStr(v09DailyLivingFirst(node, "place_cn", "location_cn", "room_cn"), v09DailyLivingMaxPlaceRunes); !valid {
			return nil, false
		} else if present {
			course["place_cn"] = place
		}
		out = append(out, course)
	}
	return out, true
}

// v09DailyLivingCleanBlocks 校验并从零重建开放式日程块，支持跨午夜（1 分钟 .. 16 小时），每日最多 8 项。
func v09DailyLivingCleanBlocks(raw any) ([]any, bool) {
	if raw == nil {
		return nil, false
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	if len(items) > v09DailyLivingMaxBlocksPerDay {
		return nil, false
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		node, ok := item.(map[string]any)
		if !ok || node == nil {
			return nil, false
		}
		title, titleOK := v08CleanRequiredStr(v09DailyLivingFirst(node, "title_cn", "title", "label_cn", "name_cn"), 1, v09DailyLivingMaxCourseTitleRune)
		if !titleOK {
			return nil, false
		}
		start, startOK := v09DailyLivingCleanClock(v09DailyLivingFirst(node, "start_hm", "start_hhmm", "start", "begin_hhmm"))
		if !startOK {
			return nil, false
		}
		end, endOK := v09DailyLivingCleanClock(v09DailyLivingFirst(node, "end_hm", "end_hhmm", "end", "finish_hhmm"))
		if !endOK {
			return nil, false
		}
		if !v09DailyLivingSpanValid(start, end) {
			return nil, false
		}
		blk := map[string]any{
			"title_cn": title,
			"start_hm": start,
			"end_hm":   end,
		}
		if rawPrim, has := node["primitive"]; has && rawPrim != nil {
			ps, isStr := rawPrim.(string)
			ps = strings.TrimSpace(ps)
			if !isStr || !v09DailyLivingAllowedBlockPrimitives[ps] {
				return nil, false
			}
			blk["primitive"] = ps
		}
		if rawKind, has := node["kind"]; has && rawKind != nil {
			ks, isStr := rawKind.(string)
			ks = strings.TrimSpace(ks)
			if !isStr || !v09DailyLivingAllowedBlockKinds[ks] {
				return nil, false
			}
			blk["kind"] = ks
		}
		if loc, present, valid := v08CleanOptionalStr(v09DailyLivingFirst(node, "location_cn", "place_cn", "room_cn"), v09DailyLivingMaxPlaceRunes); !valid {
			return nil, false
		} else if present {
			blk["location_cn"] = loc
		}
		if rawZone, has := node["room_zone"]; has && rawZone != nil {
			zs, isStr := rawZone.(string)
			zs = strings.TrimSpace(zs)
			if !isStr || (zs != "" && !v09DailyLivingAllowedRoomZones[zs]) {
				return nil, false
			}
			if zs != "" {
				blk["room_zone"] = zs
			}
		}
		if rawAway, has := node["away_from_home"]; has && rawAway != nil {
			away, ok := v09StrictBool(rawAway)
			if !ok {
				return nil, false
			}
			blk["away_from_home"] = away
		}
		if detail, present, valid := v08CleanOptionalStr(v09DailyLivingFirst(node, "detail_cn"), v09DailyLivingMaxNoteRunes); !valid {
			return nil, false
		} else if present {
			blk["detail_cn"] = detail
		}
		out = append(out, blk)
	}
	return out, true
}

// v09DailyLivingSpanValid 校验 [start, end) 时长（支持跨午夜，需在 1 分钟到 16 小时之间）。
func v09DailyLivingSpanValid(a, b string) bool {
	ah, am := v09DailyLivingClockParts(a)
	bh, bm := v09DailyLivingClockParts(b)
	sMin := ah*60 + am
	eMin := bh*60 + bm
	span := (eMin - sMin + 1440) % 1440
	return span >= 1 && span <= v09DailyLivingMaxBlockSpanMin
}

// v09DailyLivingClockBefore 比较两个已通过正则的 HH:MM 时刻。
func v09DailyLivingClockBefore(a, b string) bool {
	ah, am := v09DailyLivingClockParts(a)
	bh, bm := v09DailyLivingClockParts(b)
	return ah*60+am < bh*60+bm
}

func v09DailyLivingClockParts(clock string) (int, int) {
	h, _ := strconv.Atoi(clock[0:2])
	m, _ := strconv.Atoi(clock[3:5])
	return h, m
}
