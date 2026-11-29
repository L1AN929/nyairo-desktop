package main

// v08_composable_body.go：0.8 日常身体照应（伴侣零凭据代理）
//   /api/v08/composable-body  ->  /api/phone/v08/composable-body
//
// 安全铁律：
//   - GET 零主体 capability 凭据头转发；上游离线或路由级 404 时优雅返回 200 unavailable:true；
//   - GET 输出统一经 scrubPartnerComposableBody 深度脱敏：
//     只保留共享照应提示（shared_care_hint）、对方主动递来的照应记录（recent_partner_care）
//     与今日粗略方向（day_directions 中明确共享的条目），
//     强制删除 packs / 周期 / 睡眠 / 衣着待照应等内部身体包字段与任何 hidden_* / private_* 键，
//     最后统一走 scrubPartnerMapDeep，并强制 view = "partner_default"、private_text_included = false；
//   - POST 严格使用 decodeStrictJSONObject 解析，只放行 offer_ordinary_care 一个伴侣动作，
//     拒绝任何夹带 uid / actor_side / by / subject / capability / intimacy_score 的请求；
//     主体独占动作（配置身体包 / 使用周期用品 / 绑定睡眠活动 / 结算睡眠 / 处理衣着 / 分享提示 / 清空历史）
//     一律 403，绝不转发上游；
//   - 转发前从零重建干净请求体（action / care_kind / 可选 note_cn / 新铸 operation_key）。

import (
	"net/http"
	"strings"
	"time"
)

const v08ComposableBodyUnavailReason = "日常身体照应模块暂未连接"

// v08ComposableBodyForbiddenFields 是伴侣端绝对不允许夹带的主体身份 / 凭据 / 关系分数字段。
var v08ComposableBodyForbiddenFields = []string{
	"uid", "user_id", "owner_uid", "local_owner_uid",
	"actor_side", "by", "author_side", "subject",
	"capability", "has_subject_capability",
	"intimacy_score", "affection_score", "favorability",
}

// v08ComposableBodyCareKinds 是伴侣端允许递出的四类日常照应。
var v08ComposableBodyCareKinds = map[string]bool{
	"warm_pad":       true,
	"warm_drink":     true,
	"fresh_supplies": true,
	"quiet_space":    true,
}

// v08ComposableBodyPackFields 是主体私下的身体包字段，伴侣端一律强制删除（不会出现在输出里）。
var v08ComposableBodyPackFields = []string{
	"packs", "menstrual_cycle", "nocturnal_emission",
	"cycle_length_days", "active_days", "day_in_cycle", "in_active_window",
	"discomfort_profile", "pre_symptom_enabled", "probability_permille",
	"sleep_activities", "pending_garment_care", "needs_supply_change",
	"current_feeling_cn",
}

// v08ComposableBodyDirectionStatuses 是今日粗略方向的合法状态。
var v08ComposableBodyDirectionStatuses = map[string]bool{
	"direction_only":       true,
	"in_progress":          true,
	"paused_at_breakpoint": true,
	"completed":            true,
	"faded":                true,
}

// v08ComposableBodySubjectOnlyActions 是只属于主体、伴侣端一律 403 的动作。
var v08ComposableBodySubjectOnlyActions = map[string]bool{
	"configure_body_pack":        true,
	"use_cycle_supply":           true,
	"bind_sleep_activity":        true,
	"settle_sleep_wake":          true,
	"resolve_garment_care":       true,
	"share_body_care_hint_once":  true,
	"clear_private_body_history": true,
}

// v08ComposableBodyHasForbiddenField 检查请求顶层是否夹带主体身份 / 凭据 / 关系分数字段（大小写不敏感）。
func v08ComposableBodyHasForbiddenField(raw map[string]any) string {
	for key := range raw {
		lk := strings.ToLower(strings.TrimSpace(key))
		for _, banned := range v08ComposableBodyForbiddenFields {
			if lk == banned {
				return banned
			}
		}
	}
	return ""
}

// v08ComposableBodyIsPackField 判断一个键是否为内部身体包字段或 hidden_* / private_* 键。
func v08ComposableBodyIsPackField(key string) bool {
	lk := strings.ToLower(strings.TrimSpace(key))
	if strings.HasPrefix(lk, "hidden_") || strings.HasPrefix(lk, "private_") {
		return true
	}
	for _, banned := range v08ComposableBodyPackFields {
		if lk == banned {
			return true
		}
	}
	return false
}

// v08ComposableBodyStripPackDeep 递归强制删除内部身体包字段与 hidden_* / private_* 键。
func v08ComposableBodyStripPackDeep(v any, depth int) any {
	if v == nil || depth > 64 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, sub := range val {
			if v08ComposableBodyIsPackField(k) {
				continue
			}
			out[k] = v08ComposableBodyStripPackDeep(sub, depth+1)
		}
		return out
	case []any:
		out := make([]any, 0, len(val))
		for _, elem := range val {
			out = append(out, v08ComposableBodyStripPackDeep(elem, depth+1))
		}
		return out
	default:
		return v
	}
}

// v08ComposableBodyPartnerOffered 判断一条照应记录是否确由对方递出、而不是主体私下操作。
func v08ComposableBodyPartnerOffered(m map[string]any) bool {
	for _, key := range []string{"actor_side", "by", "author_side", "offered_by", "actor"} {
		raw, has := m[key]
		if !has || raw == nil {
			continue
		}
		s, ok := raw.(string)
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "subject", "subject_side", "owner", "user", "self", "local_owner":
			return false
		}
	}
	return true
}

// v08ComposableBodyFilterCare 只保留对方主动递来的照应记录，并为每条记录做字段白名单，
// 避免任何私下备注、隐藏计数或内部身体包字段随记录一起泄漏。
func v08ComposableBodyFilterCare(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(arr))
	for _, item := range arr {
		m, isMap := item.(map[string]any)
		if !isMap || m == nil || v08IsPrivateEntry(m) {
			continue
		}
		if !v08ComposableBodyPartnerOffered(m) {
			continue
		}
		entry := map[string]any{}
		for _, key := range []string{"care_id", "care_kind", "note_cn", "created_at", "offered_at"} {
			if s, ok := m[key].(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					entry[key] = s
				}
			}
		}
		if len(entry) == 0 {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// v08ComposableBodyFilterDirections 只保留明确共享的今日粗略方向，并做字段白名单；
// 状态不在白名单内则整条略过，保证 UI 永远不会显示原始英文代码。
func v08ComposableBodyFilterDirections(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(arr))
	for _, item := range arr {
		m, isMap := item.(map[string]any)
		if !isMap || m == nil || v08IsPrivateEntry(m) {
			continue
		}
		entry := map[string]any{}
		for _, key := range []string{"direction_id", "label_cn", "title_cn", "summary_cn", "note_cn", "shared_at"} {
			if s, ok := m[key].(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					entry[key] = s
				}
			}
		}
		if st, ok := m["status"].(string); ok {
			st = strings.ToLower(strings.TrimSpace(st))
			if v08ComposableBodyDirectionStatuses[st] {
				entry["status"] = st
			}
		}
		if len(entry) == 0 {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// scrubPartnerComposableBody 深度隐私剥离：
//   - 只保留 shared_care_hint（非空字符串或对象）与 recent_partner_care（对方递出的照应记录）；
//   - day_directions 仅保留明确共享的条目（粗略方向，不当作承诺）；
//   - 强制删除所有内部身体包字段（packs / 周期 / 睡眠 / 衣着待照应等）与 hidden_* / private_* 键；
//   - 保留上游回显所需的 ok / reason / reason_code 与安全的 schema / status 元数据；
//   - 最后统一走 scrubPartnerMapDeep，并强制伴侣视图标记。
func scrubPartnerComposableBody(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := v08FilterPrivateDeepDepth(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	packFree, _ := v08ComposableBodyStripPackDeep(cleaned, 0).(map[string]any)
	if packFree == nil {
		packFree = map[string]any{}
	}

	out := map[string]any{}

	// 上游回显与安全元数据
	for _, key := range []string{"reason", "reason_code"} {
		if s, ok := packFree[key].(string); ok && strings.TrimSpace(s) != "" {
			out[key] = strings.TrimSpace(s)
		}
	}
	if okFlag, has := packFree["ok"].(bool); has {
		out["ok"] = okFlag
	}
	for _, key := range []string{"schema", "status"} {
		if s, ok := packFree[key].(string); ok && strings.TrimSpace(s) != "" {
			out[key] = strings.TrimSpace(s)
		}
	}

	// 共享的日常照应提示：字符串直接保留，对象则再走一遍深度脱敏。
	switch hint := packFree["shared_care_hint"].(type) {
	case string:
		if s := strings.TrimSpace(hint); s != "" {
			out["shared_care_hint"] = s
		}
	case map[string]any:
		if sub, ok := v08ComposableBodyStripPackDeep(hint, 0).(map[string]any); ok && sub != nil {
			if cleanSub := scrubPartnerMapDeep(sub); cleanSub != nil && len(cleanSub) > 0 {
				out["shared_care_hint"] = cleanSub
			}
		}
	}

	out["recent_partner_care"] = v08ComposableBodyFilterCare(packFree["recent_partner_care"])
	if dirs := v08ComposableBodyFilterDirections(packFree["day_directions"]); len(dirs) > 0 {
		out["day_directions"] = dirs
	}

	scrubbed := scrubPartnerMapDeep(out)
	if scrubbed == nil {
		scrubbed = map[string]any{}
	}
	// 二次兜底：任何脱敏过程重新引入的身体包字段都强制清掉。
	if again, ok := v08ComposableBodyStripPackDeep(scrubbed, 0).(map[string]any); ok && again != nil {
		scrubbed = again
	}
	scrubbed["view"] = "partner_default"
	scrubbed["private_text_included"] = false
	return scrubbed
}

// v08ComposableBodyWriteResult 转发 POST 结果：离线 / 5xx / 路由级 404 优雅降级；
// 上游明确拒绝时如实透传中文 reason 与 reason_code。
func v08ComposableBodyWriteResult(w http.ResponseWriter, upDoc map[string]any, upCode int, upErr error) {
	if upErr != nil || upCode >= 500 || upDoc == nil {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      v08ComposableBodyUnavailReason,
		})
		return
	}
	upReasonCode, _ := upDoc["reason_code"].(string)
	upReasonCode = strings.TrimSpace(upReasonCode)
	lrc := strings.ToUpper(upReasonCode)
	if upCode == http.StatusNotFound && (lrc == "" || lrc == "NOT_FOUND" || lrc == "ROUTE_NOT_FOUND") {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      v08ComposableBodyUnavailReason,
		})
		return
	}
	if okFlag, hasOk := upDoc["ok"].(bool); hasOk && !okFlag {
		reason, _ := upDoc["reason"].(string)
		reason = strings.TrimSpace(reason)
		if reason == "" {
			reason = upReasonCode
		}
		if reason == "" {
			reason = "操作未完成"
		}
		out := map[string]any{"ok": false, "reason": reason}
		if upReasonCode != "" {
			out["reason_code"] = upReasonCode
		}
		writePartnerV07JSON(w, http.StatusOK, out)
		return
	}
	writePartnerV07JSON(w, http.StatusOK, v02BuildPartnerEnvelope(upDoc, "composable_body", scrubPartnerComposableBody))
}

// v08ComposableBodyOptionalNote 读取可选的照应附言：缺省 / 空白视为未提供；
// 非字符串或超过 maxRunes 字符一律判为非法（由调用方返回 400）。
func v08ComposableBodyOptionalNote(rawReq map[string]any) (value string, present, valid bool) {
	raw, has := rawReq["note_cn"]
	if !has || raw == nil {
		return "", false, true
	}
	s, isStr := raw.(string)
	if !isStr {
		return "", true, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false, true
	}
	if len([]rune(s)) > 100 {
		return "", true, false
	}
	return s, true, true
}

func (d *Desktop) registerV08ComposableBodyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v08/composable-body", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      v08ComposableBodyUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v08/composable-body", 5*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, v08ComposableBodyUnavailReason, "composable_body", scrubPartnerComposableBody)
			return

		case http.MethodPost:
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 64*1024, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			act, typeOK := v02ExtractAction(rawReq)
			if !typeOK || act == "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_ACTION", "reason": "MISSING_ACTION"})
				return
			}
			if banned := v08ComposableBodyHasForbiddenField(rawReq); banned != "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "INVALID_FIELDS",
				})
				return
			}

			var cleanPayload map[string]any
			switch act {
			case "offer_ordinary_care":
				kindRaw, hasKind := rawReq["care_kind"]
				if !hasKind {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				kindStr, kindIsStr := kindRaw.(string)
				kindStr = strings.ToLower(strings.TrimSpace(kindStr))
				if !kindIsStr || !v08ComposableBodyCareKinds[kindStr] {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CARE_KIND"})
					return
				}
				note, notePresent, noteValid := v08ComposableBodyOptionalNote(rawReq)
				if !noteValid {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_NOTE"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "offer_ordinary_care",
					"care_kind":     kindStr,
					"operation_key": mintOpKey("desk-body"),
				}
				if notePresent {
					cleanPayload["note_cn"] = note
				}

			default:
				// 主体独占动作（配置身体包 / 使用周期用品 / 睡眠与衣着结算 / 分享提示 / 清空历史）
				// 与任何未知动作一律 403，绝不转发上游。
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      v08ComposableBodyUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v08/composable-body", cleanPayload, 5*time.Second)
			v08ComposableBodyWriteResult(w, upDoc, upCode, upErr)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	})
}
