package main

// v08_emergent_echoes.go：0.8 默契说法、同看拾遗与新近回想（伴侣零凭据代理）
//   /api/v08/emergent-echoes  ->  /api/phone/v08/emergent-echoes
//
// 安全铁律：
//   - GET 零主体 capability 凭据头转发；上游离线或路由级 404 时优雅返回 200 unavailable:true；
//   - GET 输出统一经 scrubPartnerEmergentEchoes 深度脱敏：
//     future_self_questions / style_and_interest_sparks 只保留 visibility == "shared"，
//     memory_reinterpretations 只保留 shared_with_partner == true（剥离 prior_view_cn 与
//     revisions 历史，按白名单重建；局部保留字段照常带给伴侣，页码仅在 exact_page_known
//     为 true 时保留），
//     整条剥离 private_* / unshared_* / hidden_count / private_count 与任何匹配分数字段，
//     最后强制 view = "partner_default"、private_text_included = false；
//   - POST 严格使用 decodeStrictJSONObject 解析，只放行 4 个伴侣动作：
//     propose_shared_idiom / confirm_shared_idiom / fade_shared_idiom / partner_add_divergent_notice，
//     拒绝任何夹带 uid / actor_side / by / subject / capability / intimacy_score 的请求；
//   - 转发前从零重建干净请求体，绝不让伴侣端动作冒充主体动作。

import (
	"net/http"
	"strings"
	"time"
)

const v08EmergentEchoesUnavailReason = "默契说法与同看拾遗模块暂未连接"

// v08EmergentForbiddenFields 是伴侣端绝对不允许夹带的主体身份 / 凭据 / 关系分数字段。
var v08EmergentForbiddenFields = []string{
	"uid", "user_id", "owner_uid", "local_owner_uid",
	"actor_side", "by", "author_side", "subject",
	"capability", "has_subject_capability",
	"intimacy_score", "favorability",
}

// v08EmergentHasForbiddenField 检查请求顶层是否夹带主体身份 / 凭据 / 关系分数字段（大小写不敏感）。
func v08EmergentHasForbiddenField(raw map[string]any) string {
	for key := range raw {
		lk := strings.ToLower(strings.TrimSpace(key))
		for _, banned := range v08EmergentForbiddenFields {
			if lk == banned {
				return banned
			}
		}
	}
	return ""
}

// v08EmergentKeepSharedVisibility 只保留明确 visibility == "shared" 的条目；
// 缺失 visibility、private / subject_only / unshared 等一律整条剔除。
func v08EmergentKeepSharedVisibility(item any) (map[string]any, bool) {
	m, ok := item.(map[string]any)
	if !ok || m == nil {
		return nil, false
	}
	if v08IsPrivateEntry(m) {
		return nil, false
	}
	vis, _ := m["visibility"].(string)
	if !strings.EqualFold(strings.TrimSpace(vis), "shared") {
		return nil, false
	}
	return m, true
}

// v08EmergentFilterSharedVisibility 过滤数组，仅保留明确 visibility == "shared" 的条目：
//   - 剔除 private_* / hidden_* / unshared_* 键与私有计数；
//   - 保留清洗后的安全锚点字段 anchor_kind / anchor_ref / anchor_version_id / attached_side；
//   - 强制 has_red_dot = false（零红点、零催促角标）。
func v08EmergentFilterSharedVisibility(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(arr))
	for _, item := range arr {
		m, keep := v08EmergentKeepSharedVisibility(item)
		if !keep {
			continue
		}
		clean := make(map[string]any, len(m)+1)
		for k, val := range m {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "hidden_count" || lk == "private_count" || lk == "unshared_count" ||
				strings.HasPrefix(lk, "private_") || strings.HasPrefix(lk, "hidden_") || strings.HasPrefix(lk, "unshared_") {
				continue
			}
			clean[k] = val
		}
		for _, spec := range []struct {
			key      string
			maxRunes int
		}{
			{"anchor_kind", 48},
			{"anchor_ref", 96},
			{"anchor_version_id", 64},
			{"attached_side", 48},
		} {
			if rawVal, exists := m[spec.key]; exists {
				if s, isStr := rawVal.(string); isStr {
					s = strings.TrimSpace(s)
					if s != "" {
						clean[spec.key] = truncateRunes(s, spec.maxRunes)
					} else {
						delete(clean, spec.key)
					}
				} else {
					delete(clean, spec.key)
				}
			}
		}
		clean["has_red_dot"] = false
		kept = append(kept, clean)
	}
	return kept
}

// v08EmergentFilterActiveSharedLingeringThreads 过滤「余绪」：
// 只保留明确 visibility == "shared"、active_now == true 且 status == "active" 的条目；
// 过期、已淡掉、private、缺失可见性或缺失 active_now 的一律剔除，
// 既不会自动注入，也绝不泄露给伴侣端。
func v08EmergentFilterActiveSharedLingeringThreads(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(arr))
	for _, item := range arr {
		m, keep := v08EmergentKeepSharedVisibility(item)
		if !keep {
			continue
		}
		activeNow, hasActiveNow := m["active_now"].(bool)
		if !hasActiveNow || !activeNow {
			continue
		}
		status, _ := m["status"].(string)
		if !strings.EqualFold(strings.TrimSpace(status), "active") {
			continue
		}
		kept = append(kept, m)
	}
	return kept
}

// v08EmergentReinterpretationFields 是往事新解允许进入伴侣视野的字符串白名单。
// 主体私下的旧看法（prior_view_cn）与 revisions 历史一律不在此列，天然不外泄。
var v08EmergentReinterpretationFields = []struct {
	Key      string
	MaxRunes int
}{
	{"reinterpretation_id", 96},
	{"episode_ref", 96},
	{"episode_title_cn", 80},
	{"target_ref", 96},
	{"target_title_cn", 80},
	{"title_cn", 80},
	{"original_fact_cn", 180},
	{"current_view_cn", 180},
	{"new_view_cn", 180},
	{"reinterpretation_cn", 180},
	{"summary_cn", 180},
	{"latest_trigger_summary_cn", 160},
	{"trigger_summary_cn", 160},
	{"preserved_reservation_cn", 160},
	{"appreciation_facet_cn", 160},
	{"visibility", 24},
	{"created_at", 40},
	{"updated_at", 40},
}

// v08EmergentReinterpretationHypotheses 是允许出现在伴侣视野里的把握程度。
var v08EmergentReinterpretationHypotheses = map[string]bool{
	"open_question":          true,
	"revised_by_observation": true,
	"confirmed":              true,
}

// v08EmergentFilterSharedWithPartner 过滤往事新解：只保留 shared_with_partner == true，
// 删除主体私下的旧看法（prior_view_cn）与整段 revisions 历史，再从零重建安全白名单字段。
// 局部保留（preserved_reservation_cn / appreciation_facet_cn）与把握程度照常带给伴侣；
// 页码只在 exact_page_known 明确为 true 时才保留，否则连字段都不留，绝不补全猜测。
func v08EmergentFilterSharedWithPartner(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(arr))
	for _, item := range arr {
		m, isMap := item.(map[string]any)
		if !isMap || m == nil {
			continue
		}
		if v08IsPrivateEntry(m) {
			continue
		}
		shared, has := m["shared_with_partner"].(bool)
		if !has || !shared {
			continue
		}
		clean := make(map[string]any, 20)
		for _, f := range v08EmergentReinterpretationFields {
			s, isStr := m[f.Key].(string)
			if !isStr {
				continue
			}
			s = strings.TrimSpace(s)
			if s != "" {
				clean[f.Key] = truncateRunes(s, f.MaxRunes)
			}
		}
		if status, isStr := m["hypothesis_status"].(string); isStr {
			status = strings.ToLower(strings.TrimSpace(status))
			if v08EmergentReinterpretationHypotheses[status] {
				clean["hypothesis_status"] = status
			}
		}
		// 页码诚实铁律：只有上游明确 exact_page_known == true 才放行真实页码；
		// 其余情况只留已知标记 false，exact_page_ref 整个键都不出现。
		if pageKnown, _ := m["exact_page_known"].(bool); pageKnown {
			if ref, isStr := m["exact_page_ref"].(string); isStr {
				ref = strings.TrimSpace(ref)
				if ref != "" {
					clean["exact_page_ref"] = truncateRunes(ref, 24)
				}
			}
			clean["exact_page_known"] = true
		} else {
			clean["exact_page_known"] = false
		}
		clean["shared_with_partner"] = true
		kept = append(kept, clean)
	}
	return kept
}

// v08EmergentFilterSharedCraftGenealogy 过滤「攒下的顺手小办法」：
// 只保留明确 shared_tip_only == true 且非私有的条目，并从零重建为安全字段
// {genealogy_id, domain_tag, problem_pattern_cn, operation_cn, outcome,
//
//	mismatch_boundary_cn, shareable_tip_cn, updated_at}；
//
// source_work_ref（私人原稿引用）与任何 draft_* / private_* 键一律不进入伴侣视野。
func v08EmergentFilterSharedCraftGenealogy(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(arr))
	for _, item := range arr {
		m, isMap := item.(map[string]any)
		if !isMap || m == nil {
			continue
		}
		sharedTipOnly, has := m["shared_tip_only"].(bool)
		if !has || !sharedTipOnly {
			continue
		}
		if v08IsPrivateEntry(m) {
			continue
		}
		// 从零重建，只放行安全字段；source_work_ref / draft_* / private_* 天然被排除。
		clean := make(map[string]any, 8)
		for key, maxRunes := range map[string]int{
			"genealogy_id":         96,
			"domain_tag":           48,
			"problem_pattern_cn":   160,
			"operation_cn":         160,
			"outcome":              120,
			"mismatch_boundary_cn": 160,
			"shareable_tip_cn":     160,
			"updated_at":           40,
		} {
			s, isStr := m[key].(string)
			if !isStr {
				continue
			}
			s = strings.TrimSpace(s)
			if s != "" {
				clean[key] = truncateRunes(s, maxRunes)
			}
		}
		// 显式兜底：即便白名单将来扩项，也不许私人原稿引用或草稿/私有键混进来。
		delete(clean, "source_work_ref")
		for k := range clean {
			lk := strings.ToLower(strings.TrimSpace(k))
			if strings.HasPrefix(lk, "draft_") || strings.HasPrefix(lk, "private_") {
				delete(clean, k)
			}
		}
		if len(clean) == 0 {
			continue
		}
		kept = append(kept, clean)
	}
	return kept
}

// v08EmergentPersonalRitualStatuses 是允许出现在伴侣视野里的「小习惯与技法保留」状态。
var v08EmergentPersonalRitualStatuses = map[string]bool{
	"provisional_custom": true,
	"reused_variant":     true,
	"faded_quietly":      true,
	"technique_retained": true,
	"milestone_option":   true,
}

// v08EmergentFilterSharedPersonalRituals 过滤「小习惯与技法保留」：
// 只保留明确 visibility == "shared" 且通过隐私门禁的条目，private / 缺失可见性的一律整条剔除；
// 每条从零重建为安全白名单字段
// {ritual_id, title_cn, status, context_scope_cn, origin_trace_cn,
//
//	variant_note_cn, linked_genealogy_id, updated_at}。
//
// 省略不欠债：显式强制 omission_debt = 0、auto_declared_by_count = false；
// source_work_ref / streak_days / habit_score / private_* / draft_* 一律不进入伴侣视野。
func v08EmergentFilterSharedPersonalRituals(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(arr))
	for _, item := range arr {
		m, keep := v08EmergentKeepSharedVisibility(item)
		if !keep {
			continue
		}
		// 从零重建，只放行安全字段；source_work_ref / streak_days / habit_score / draft_* / private_* 天然被排除。
		clean := make(map[string]any, 10)
		for key, maxRunes := range map[string]int{
			"ritual_id":           96,
			"title_cn":            80,
			"context_scope_cn":    120,
			"origin_trace_cn":     160,
			"variant_note_cn":     160,
			"linked_genealogy_id": 96,
			"updated_at":          40,
		} {
			s, isStr := m[key].(string)
			if !isStr {
				continue
			}
			s = strings.TrimSpace(s)
			if s != "" {
				clean[key] = truncateRunes(s, maxRunes)
			}
		}
		if status, isStr := m["status"].(string); isStr {
			status = strings.ToLower(strings.TrimSpace(status))
			if v08EmergentPersonalRitualStatuses[status] {
				clean["status"] = status
			}
		}
		// 显式兜底：即便白名单将来扩项，也不许私人原稿引用、连续天数、习惯分或草稿/私有键混进来。
		for _, banned := range []string{"source_work_ref", "streak_days", "habit_score", "omission_debt", "auto_declared_by_count"} {
			delete(clean, banned)
		}
		for k := range clean {
			lk := strings.ToLower(strings.TrimSpace(k))
			if strings.HasPrefix(lk, "draft_") || strings.HasPrefix(lk, "private_") {
				delete(clean, k)
			}
		}
		// 省略不欠债：任何一条共享小习惯都不携带欠债或自动声明计数。
		clean["omission_debt"] = 0
		clean["auto_declared_by_count"] = false
		// 只剩欠债与计数占位、没有任何可展示内容的条目就不必出现。
		if len(clean) <= 2 {
			continue
		}
		kept = append(kept, clean)
	}
	return kept
}

// v08EmergentStripScoreKeysDeep 递归剔除任何匹配分数 / 好感度字段，避免伴侣端看到暗分。
func v08EmergentStripScoreKeysDeep(v any, depth int) any {
	if v == nil || depth > 48 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, sub := range val {
			lk := strings.ToLower(strings.TrimSpace(k))
			if strings.Contains(lk, "score") || lk == "favorability" || lk == "intimacy" || lk == "affinity" {
				continue
			}
			out[k] = v08EmergentStripScoreKeysDeep(sub, depth+1)
		}
		return out
	case []any:
		out := make([]any, 0, len(val))
		for _, elem := range val {
			out = append(out, v08EmergentStripScoreKeysDeep(elem, depth+1))
		}
		return out
	default:
		return v
	}
}

// scrubPartnerEmergentEchoes 深度隐私剥离：
//   - future_self_questions / style_and_interest_sparks 仅保留明确 visibility == "shared"；
//   - memory_reinterpretations 仅保留 shared_with_partner == true，并剥离主体私下旧看法；
//   - day_directions 仅保留 visibility == "shared"，lingering_threads 还须 active_now == true 且 status == "active"；
//   - 任意 private_* / unshared_* / hidden_* 计数键整条删除；
//   - 任何匹配分数 / 好感度字段递归剔除；
//   - 最后走 scrubPartnerMapDeep 剥离内部路径与敏感键，并强制伴侣视图标记。
func scrubPartnerEmergentEchoes(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := v08FilterPrivateDeepDepth(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}

	cleaned["future_self_questions"] = v08EmergentFilterSharedVisibility(cleaned["future_self_questions"])
	cleaned["style_and_interest_sparks"] = v08EmergentFilterSharedVisibility(cleaned["style_and_interest_sparks"])
	cleaned["memory_reinterpretations"] = v08EmergentFilterSharedWithPartner(cleaned["memory_reinterpretations"])

	// 今日粗略方向与此刻余绪：上游有才过滤，缺失 visibility 的一律按不共享处理；
	// 余绪还额外要求 active_now == true 且 status == "active"，过期/私密余绪绝不外泄。
	if _, present := cleaned["day_directions"]; present {
		cleaned["day_directions"] = v08EmergentFilterSharedVisibility(cleaned["day_directions"])
	}
	if _, present := cleaned["lingering_threads"]; present {
		cleaned["lingering_threads"] = v08EmergentFilterActiveSharedLingeringThreads(cleaned["lingering_threads"])
	}
	// 攒下的顺手小办法：只留明确共享技巧本身的条目，私人原稿引用与草稿字段绝不出门。
	if _, present := cleaned["craft_genealogy"]; present {
		cleaned["craft_genealogy"] = v08EmergentFilterSharedCraftGenealogy(cleaned["craft_genealogy"])
	}
	// 小习惯与技法保留：只留明确共享且通过门禁的条目；省略不欠债，淡了也不会白费。
	if _, present := cleaned["personal_rituals"]; present {
		cleaned["personal_rituals"] = v08EmergentFilterSharedPersonalRituals(cleaned["personal_rituals"])
	}

	scoreFree, _ := v08EmergentStripScoreKeysDeep(cleaned, 0).(map[string]any)
	if scoreFree == nil {
		scoreFree = map[string]any{}
	}

	scrubbed := scrubPartnerMapDeep(scoreFree)
	if scrubbed == nil {
		scrubbed = map[string]any{}
	}
	scrubbed["view"] = "partner_default"
	scrubbed["private_text_included"] = false
	return scrubbed
}

// v08EmergentEchoesWriteResult 转发 POST 结果：离线 / 5xx / 路由级 404 优雅降级；
// 上游明确拒绝（含业务级 IDIOM_NOT_FOUND 等）时如实透传中文 reason 与 reason_code。
func v08EmergentEchoesWriteResult(w http.ResponseWriter, upDoc map[string]any, upCode int, upErr error) {
	if upErr != nil || upCode >= 500 || upDoc == nil {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      v08EmergentEchoesUnavailReason,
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
			"reason":      v08EmergentEchoesUnavailReason,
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
	writePartnerV07JSON(w, http.StatusOK, v02BuildPartnerEnvelope(upDoc, "emergent_echoes", scrubPartnerEmergentEchoes))
}

// v08EmergentOptionalStr 读取可选字符串字段；缺省时返回 present=false。
func v08EmergentOptionalStr(rawReq map[string]any, key string, maxRunes int) (value string, present, valid bool) {
	raw, has := rawReq[key]
	if !has || raw == nil {
		return "", false, true
	}
	s, ok := v08CleanRequiredStr(raw, 1, maxRunes)
	if !ok {
		return "", true, false
	}
	return s, true, true
}

func (d *Desktop) registerV08EmergentEchoesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v08/emergent-echoes", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      v08EmergentEchoesUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v08/emergent-echoes", 5*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, v08EmergentEchoesUnavailReason, "emergent_echoes", scrubPartnerEmergentEchoes)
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
			if banned := v08EmergentHasForbiddenField(rawReq); banned != "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "INVALID_FIELDS",
				})
				return
			}

			var cleanPayload map[string]any
			switch act {
			case "propose_shared_idiom":
				phrase, phraseOK := v08CleanRequiredStr(rawReq["phrase"], 1, 24)
				meaningCN, meaningOK := v08CleanRequiredStr(rawReq["meaning_cn"], 1, 120)
				originCN, originOK := v08CleanRequiredStr(rawReq["origin_summary_cn"], 1, 140)
				if !phraseOK || !meaningOK || !originOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":            "propose_shared_idiom",
					"phrase":            phrase,
					"meaning_cn":        meaningCN,
					"origin_summary_cn": originCN,
					"operation_key":     mintOpKey("desk-echo"),
				}
				originRef, refPresent, refValid := v08EmergentOptionalStr(rawReq, "origin_ref", 96)
				if !refValid {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ORIGIN_REF"})
					return
				}
				if refPresent {
					cleanPayload["origin_ref"] = originRef
				}

			case "confirm_shared_idiom":
				idiomID, idOK := v08CleanRequiredStr(rawReq["idiom_id"], 1, 96)
				if !idOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "confirm_shared_idiom",
					"idiom_id":      idiomID,
					"operation_key": mintOpKey("desk-echo"),
				}

			case "fade_shared_idiom":
				idiomID, idOK := v08CleanRequiredStr(rawReq["idiom_id"], 1, 96)
				if !idOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "fade_shared_idiom",
					"idiom_id":      idiomID,
					"operation_key": mintOpKey("desk-echo"),
				}

			case "partner_add_divergent_notice":
				targetRef, refOK := v08CleanRequiredStr(rawReq["target_ref"], 1, 96)
				targetTitleCN, titleOK := v08CleanRequiredStr(rawReq["target_title_cn"], 1, 80)
				noticeCN, noticeOK := v08CleanRequiredStr(rawReq["notice_cn"], 1, 160)
				if !refOK || !titleOK || !noticeOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":          "partner_add_divergent_notice",
					"target_ref":      targetRef,
					"target_title_cn": targetTitleCN,
					"notice_cn":       noticeCN,
					"operation_key":   mintOpKey("desk-echo"),
				}

			case "curate_personal_ritual":
				// 小习惯与技法保留属于主体自发的生活实践，伴侣端只读，绝不代为整理或改状态。
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"error":  "SUBJECT_ONLY_ACTION",
					"reason": "SUBJECT_ONLY_ACTION",
				})
				return

			default:
				// 主体动作（plant_future_question / record_memory_reinterpretation /
				// record_cross_domain_spark / subject_add_divergent_notice 等）与未知动作一律拒绝。
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"})
				return
			}

			if intent, hasIntent, intentValid := v08EmergentOptionalStr(rawReq, "intent_fingerprint", 96); !intentValid {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_INTENT_FINGERPRINT"})
				return
			} else if hasIntent {
				cleanPayload["intent_fingerprint"] = intent
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      v08EmergentEchoesUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v08/emergent-echoes", cleanPayload, 5*time.Second)
			v08EmergentEchoesWriteResult(w, upDoc, upCode, upErr)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	})
}
