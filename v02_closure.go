package main

// v02_closure.go：0.2 完结闭环桌面伴侣网关校验、纵深脱敏与只读规范化
//   - 伴侣侧主体动作严格 403 拦截（不触达上游）；
//   - /api/v07/v02-common-ground 新增伴侣动作从零重建干净载荷并强制 actor_side="partner"；
//   - 隐去聊天只看生活物证 (chatless_life_review)、不主动展示作品盒 (unshown_work_box)、
//     D09/§10.C/§10.D/§10.H/信物与信息策展 (agency-depth closure)、
//     双理由决定/错过小事/异步共创/联系名录 (common-ground closure) 纵深隐私脱敏。

import (
	"net/http"
	"strings"
)

// v02ClosureSubjectOnlyActions 列出 0.2 完结闭环中仅限主体端执行的动作；
// 伴侣桌面网关必须在转发上游前直接 403 拦截。
var v02ClosureSubjectOnlyActions = map[string]bool{
	"place_memory_cue":                  true,
	"curate_info_source":                true,
	"create_future_capsule":             true,
	"resolve_future_capsule":            true,
	"set_optional_next_gesture":         true,
	"peek_optional_next_gesture":        true,
	"act_or_archive_gesture":            true,
	"settle_legacy_tool":                true,
	"review_gentle_responsibility":      true,
	"curate_unshown_box_item":           true,
	"withdraw_box_show_intent":          true,
	"acknowledge_missed_moment_catchup": true,
	"resolve_async_contribution":        true,
	"reconcile_backup_restore":          true,
	"claim_device_presence_lease":       true,
	"handoff_device_presence_lease":     true,
}

// isV02ClosureSubjectOnlyAction 判断动作是否属于必须由桌面伴侣网关 403 拦截的主体独占动作。
func isV02ClosureSubjectOnlyAction(action string) bool {
	return v02ClosureSubjectOnlyActions[strings.ToLower(strings.TrimSpace(action))]
}

// isV02ClosureSubjectRationaleAttempt 检查 revise_own_decision_rationale 请求是否企图修改主体理由。
// 返回 (isSubjectAttempt, hasInvalidFieldType)。
func isV02ClosureSubjectRationaleAttempt(rawReq map[string]any) (bool, bool) {
	if rawReq == nil {
		return false, false
	}
	for _, flagKey := range []string{"subject_only", "owner_only"} {
		if b, ok := rawReq[flagKey].(bool); ok && b {
			return true, false
		}
	}
	for _, subjKey := range []string{"subject_rationale_cn", "subject_rationale", "owner_rationale_cn", "owner_rationale"} {
		if rawVal, exists := rawReq[subjKey]; exists && rawVal != nil {
			if s, ok := rawVal.(string); !ok || strings.TrimSpace(s) != "" {
				return true, false
			}
		}
	}
	sideKeys := []string{
		"actor_side", "target_side", "rationale_side", "author_side",
		"owner_side", "side", "whose", "actor", "by", "target", "role",
	}
	for _, key := range sideKeys {
		rawVal, exists := rawReq[key]
		if !exists || rawVal == nil {
			continue
		}
		s, ok := rawVal.(string)
		if !ok {
			return false, true
		}
		clean := strings.ToLower(strings.TrimSpace(s))
		if clean != "" && clean != "partner" {
			return true, false
		}
	}
	return false, false
}

// buildV02ClosureCommonGroundPayload 为 /api/v07/v02-common-ground 新增伴侣动作做严格校验并从零构建载荷。
func buildV02ClosureCommonGroundPayload(act string, rawReq map[string]any) (map[string]any, int, map[string]any) {
	switch act {
	case "supply_missed_moment_material":
		momentID, idOK := v08CleanRequiredStr(rawReq["moment_id"], 1, 96)
		noteCN, noteOK := v08CleanRequiredStr(rawReq["material_note_cn"], 1, 400)
		if !idOK || !noteOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		var matRef string
		if rawRef, exists := rawReq["material_ref"]; exists && rawRef != nil {
			refStr, ok := rawRef.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			matRef = v04TruncateRunes(refStr, 160)
		}
		clean := map[string]any{
			"action":           "supply_missed_moment_material",
			"moment_id":        momentID,
			"material_note_cn": noteCN,
			"actor_side":       "partner",
			"operation_key":    mintOpKey("desk-v02cg"),
		}
		if matRef != "" {
			clean["material_ref"] = matRef
		}
		return clean, 0, nil

	case "revise_own_decision_rationale":
		subjAttempt, badType := isV02ClosureSubjectRationaleAttempt(rawReq)
		if subjAttempt {
			return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
		}
		if badType {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
		}
		decisionID, idOK := v08CleanRequiredStr(rawReq["decision_id"], 1, 96)
		newRationale, ratOK := v08CleanRequiredStr(rawReq["new_rationale_cn"], 1, 400)
		if !idOK || !ratOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		clean := map[string]any{
			"action":           "revise_own_decision_rationale",
			"decision_id":      decisionID,
			"new_rationale_cn": newRationale,
			"actor_side":       "partner",
			"operation_key":    mintOpKey("desk-v02cg"),
		}
		return clean, 0, nil

	case "submit_async_coauthor_contribution":
		workRef, workOK := v08CleanRequiredStr(rawReq["work_ref"], 1, 96)
		diffCN, diffOK := v08CleanRequiredStr(rawReq["diff_summary_cn"], 1, 400)
		if !workOK || !diffOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		contribID := mintOpKey("contrib")
		if rawCID, exists := rawReq["contrib_id"]; exists && rawCID != nil {
			cidStr, ok := rawCID.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			if trimmed := v04TruncateRunes(cidStr, 96); trimmed != "" {
				contribID = trimmed
			}
		}
		authorLabel := "我"
		if rawLbl, exists := rawReq["author_label_cn"]; exists && rawLbl != nil {
			lblStr, ok := rawLbl.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			if trimmed := v04TruncateRunes(lblStr, 60); trimmed != "" {
				authorLabel = trimmed
			}
		}
		clean := map[string]any{
			"action":          "submit_async_coauthor_contribution",
			"contrib_id":      contribID,
			"work_ref":        workRef,
			"author_id":       "partner",
			"author_label_cn": authorLabel,
			"is_simulated":    false,
			"diff_summary_cn": diffCN,
			"actor_side":      "partner",
			"operation_key":   mintOpKey("desk-v02cg"),
		}
		return clean, 0, nil

	default:
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}
}

func isV02ClosureHiddenCountKey(lk string) bool {
	switch lk {
	case "hidden_count", "private_count", "unshared_count", "unshown_count", "total_count",
		"kept_count", "shelved_count", "dropped_count", "raw_count",
		"chat_count", "message_count", "turn_count", "item_count":
		return true
	}
	if strings.HasSuffix(lk, "_count") {
		if strings.HasPrefix(lk, "hidden_") ||
			strings.HasPrefix(lk, "private_") ||
			strings.HasPrefix(lk, "unshared_") ||
			strings.HasPrefix(lk, "unshown_") ||
			strings.HasPrefix(lk, "kept_") ||
			strings.HasPrefix(lk, "shelved_") ||
			strings.HasPrefix(lk, "dropped_") {
			return true
		}
	}
	return strings.HasSuffix(lk, "_hidden_count") ||
		strings.HasSuffix(lk, "_private_count") ||
		strings.HasSuffix(lk, "_unshared_count") ||
		strings.HasSuffix(lk, "_total_count")
}

func isV02ClosureChatKey(lk string) bool {
	switch lk {
	case "chat_excluded", "chat_omitted", "chatless_mode":
		return false
	case "raw_chat", "chat_log", "chat_logs", "chat_history", "chat_messages",
		"chat_turns", "chat_excerpts", "chat_snippets", "chat_transcript",
		"chat_records", "chat_summary", "chat_body", "chat_text",
		"messages", "message_list", "turns", "dialogue", "dialogues",
		"conversation", "conversations", "conversation_log", "conversation_history",
		"transcript", "transcripts", "verbatim", "verbatim_chat", "verbatim_text":
		return true
	}
	return strings.HasPrefix(lk, "chat_") ||
		strings.HasPrefix(lk, "dialogue_") ||
		strings.HasPrefix(lk, "conversation_") ||
		strings.HasPrefix(lk, "transcript_") ||
		strings.HasPrefix(lk, "verbatim_")
}

func isV02ClosureSensitiveKey(k string, dropChatKeys, dropPathLike bool) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if lk == "" {
		return false
	}
	if isSubjectPrivateKeyForPartner(k) || isV04PrivateKeyName(k, nil) || isV02ClosureHiddenCountKey(lk) {
		return true
	}
	if dropChatKeys && isV02ClosureChatKey(lk) {
		return true
	}
	if dropPathLike && (strings.HasSuffix(lk, "_path") || strings.HasSuffix(lk, "_filepath") || lk == "path" || lk == "filepath") {
		return true
	}
	switch lk {
	case "private_note", "private_notes", "private_memo", "hidden_notes",
		"kept_notes", "sealed_content", "sealed_payload", "sealed_private_note",
		"unopened_body", "private_letter_body", "private_rationale_cn", "subject_rationale_private":
		return true
	}
	return false
}

func v02ClosureScrubValue(v any, dropChatKeys, dropPathLike bool, depth int) any {
	if v == nil || depth > 64 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		if isV02MapUnshared(val) || v08IsPrivateEntry(val) {
			return nil
		}
		out := make(map[string]any, len(val))
		for k, sub := range val {
			if isV02ClosureSensitiveKey(k, dropChatKeys, dropPathLike) {
				continue
			}
			cleaned := v02ClosureScrubValue(sub, dropChatKeys, dropPathLike, depth+1)
			if cleaned == nil && sub != nil {
				if _, wasMap := sub.(map[string]any); wasMap {
					continue
				}
			}
			out[k] = cleaned
		}
		return out
	case []any:
		out := make([]any, 0, len(val))
		for _, elem := range val {
			if em, isMap := elem.(map[string]any); isMap && (isV02MapUnshared(em) || v08IsPrivateEntry(em)) {
				continue
			}
			cleaned := v02ClosureScrubValue(elem, dropChatKeys, dropPathLike, depth+1)
			if cleaned == nil && elem != nil {
				if _, wasMap := elem.(map[string]any); wasMap {
					continue
				}
			}
			out = append(out, cleaned)
		}
		return out
	default:
		return v
	}
}

func scrubPartnerV02PrivateDrawerStub(raw any) map[string]any {
	stub := map[string]any{
		"item_count": nil,
		"withheld":   true,
	}
	if m, ok := raw.(map[string]any); ok && m != nil {
		if pres, hasPres := m["present"].(bool); hasPres {
			stub["present"] = pres
		}
	}
	return stub
}

// scrubPartnerV02ChatlessReview 脱敏「隐去聊天 · 只看生活物证」审查投影：
//   - 剥离私密备注、隐藏计数与原始对话键；
//   - 保留 6 类非语言物证摘要（works_and_versions / room_layout_traces / reading_bookmarks /
//     methods_and_endings / closed_and_waiting_items / verified_deliveries）；
//   - 保留 subject_private_drawer 但强制 item_count == nil。
func scrubPartnerV02ChatlessReview(raw any) any {
	if raw == nil {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	if isV02MapUnshared(m) || v08IsPrivateEntry(m) {
		return nil
	}

	out := make(map[string]any, len(m))
	for k, sub := range m {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "subject_private_drawer" {
			continue
		}
		if isV02ClosureSensitiveKey(k, true, true) {
			continue
		}
		cleaned := v02ClosureScrubValue(sub, true, true, 1)
		if cleaned == nil && sub != nil {
			if _, wasMap := sub.(map[string]any); wasMap {
				continue
			}
		}
		out[k] = cleaned
	}

	evidenceKeys := []string{
		"works_and_versions",
		"room_layout_traces",
		"reading_bookmarks",
		"methods_and_endings",
		"closed_and_waiting_items",
		"verified_deliveries",
	}
	for _, ek := range evidenceKeys {
		rawBucket, exists := m[ek]
		if !exists || rawBucket == nil {
			continue
		}
		if _, already := out[ek]; !already {
			if arr, isArr := rawBucket.([]any); isArr {
				out[ek] = v02ClosureScrubValue(arr, true, true, 1)
			}
		}
		if bMap, isMap := out[ek].(map[string]any); isMap {
			delete(bMap, "total_count")
			delete(bMap, "hidden_count")
			delete(bMap, "private_count")
			delete(bMap, "unshared_count")
			if items, okItems := bMap["items"].([]any); okItems {
				if _, hasVis := bMap["visible_count"]; hasVis {
					bMap["visible_count"] = len(items)
				}
			}
		}
	}

	if rawDrawer, hasDrawer := m["subject_private_drawer"]; hasDrawer && rawDrawer != nil {
		out["subject_private_drawer"] = scrubPartnerV02PrivateDrawerStub(rawDrawer)
	}
	out["view"] = "partner_default"
	out["chat_excluded"] = true
	out["private_text_included"] = false
	return scrubPartnerMapDeep(out)
}

func isV02UnshownBoxItemPublic(m map[string]any) bool {
	if m == nil || isV02MapUnshared(m) || v08IsPrivateEntry(m) {
		return false
	}
	cs, _ := m["curation_state"].(string)
	if !strings.EqualFold(strings.TrimSpace(cs), "selected_to_show") {
		return false
	}
	for _, flagKey := range []string{"invalidated", "is_invalidated", "source_removed", "origin_deleted", "withdrawn", "disabled"} {
		if b, ok := m[flagKey].(bool); ok && b {
			return false
		}
	}
	if invAt, ok := m["invalidated_at"].(string); ok && strings.TrimSpace(invAt) != "" {
		return false
	}
	if st, ok := m["status"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(st)) {
		case "invalidated", "withdrawn", "removed", "deleted", "shelved", "dropped", "kept", "private", "hidden", "disabled":
			return false
		}
	}
	return true
}

// scrubPartnerV02UnshownBox 脱敏不主动展示作品盒：
//   - 仅保留 visible_items 中 curation_state == "selected_to_show" 且未失效的条目；
//   - 彻底丢弃 kept / shelved / dropped / total_count / hidden_count 等任何暗示未展品存在或数量的字段。
func scrubPartnerV02UnshownBox(raw any) any {
	if raw == nil {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	if isV02MapUnshared(m) || v08IsPrivateEntry(m) {
		return nil
	}

	var candSlice []any
	if vi, okVI := m["visible_items"].([]any); okVI {
		candSlice = vi
	} else if items, okIt := m["items"].([]any); okIt {
		candSlice = items
	}

	visible := make([]any, 0, len(candSlice))
	for _, rawItem := range candSlice {
		itemMap, isMap := rawItem.(map[string]any)
		if !isMap || !isV02UnshownBoxItemPublic(itemMap) {
			continue
		}
		if cleaned, okClean := v02ClosureScrubValue(itemMap, false, true, 1).(map[string]any); okClean && cleaned != nil {
			visible = append(visible, cleaned)
		}
	}

	out := map[string]any{
		"visible_items":           visible,
		"view":                    "partner_default",
		"private_text_included":   false,
		"unshown_counts_withheld": true,
	}
	for _, safeKey := range []string{"title_cn", "box_title_cn", "summary_cn"} {
		if s, okS := m[safeKey].(string); okS {
			if cleanS := v04TruncateRunes(s, 200); cleanS != "" {
				out[safeKey] = cleanS
			}
		}
	}
	return scrubPartnerMapDeep(out)
}

func filterV02AgencyClosureSlice(rawList []any) []any {
	kept := make([]any, 0, len(rawList))
	for _, rawItem := range rawList {
		itemMap, isMap := rawItem.(map[string]any)
		if !isMap || itemMap == nil {
			continue
		}
		if isV02MapUnshared(itemMap) || v08IsPrivateEntry(itemMap) {
			continue
		}
		sh, hasSh := itemMap["shared"].(bool)
		if !hasSh || !sh {
			continue
		}
		if cleaned, okClean := v02ClosureScrubValue(itemMap, true, true, 1).(map[string]any); okClean && cleaned != nil {
			cleaned["shared"] = true
			kept = append(kept, cleaned)
		}
	}
	return kept
}

// scrubPartnerV02AgencyClosure 对 agency-depth 新增闭环数组做严格 shared == true 过滤与私密剥离。
func scrubPartnerV02AgencyClosure(m map[string]any) {
	if m == nil {
		return
	}
	closureKeys := []string{
		"placed_memory_cues",
		"info_environment_curations",
		"future_self_capsules",
		"optional_next_gestures",
		"legacy_tool_endings",
		"gentle_responsibility_reviews",
	}
	for _, key := range closureKeys {
		rawVal, exists := m[key]
		if !exists || rawVal == nil {
			continue
		}
		switch typed := rawVal.(type) {
		case []any:
			m[key] = filterV02AgencyClosureSlice(typed)
		case map[string]any:
			if isV02MapUnshared(typed) || v08IsPrivateEntry(typed) {
				delete(m, key)
				continue
			}
			var rawItems []any
			for _, ik := range []string{"items", "entries", "list"} {
				if sl, ok := typed[ik].([]any); ok {
					rawItems = sl
					break
				}
			}
			kept := filterV02AgencyClosureSlice(rawItems)
			m[key] = map[string]any{
				"items":         kept,
				"visible_count": len(kept),
			}
		default:
			delete(m, key)
		}
	}
	for k := range m {
		if isV02ClosureHiddenCountKey(strings.ToLower(strings.TrimSpace(k))) {
			delete(m, k)
		}
	}
}

func scrubV02CommonGroundClosureSlice(rawList []any, normalizeSim bool) []any {
	kept := make([]any, 0, len(rawList))
	for _, rawItem := range rawList {
		itemMap, isMap := rawItem.(map[string]any)
		if !isMap || itemMap == nil {
			continue
		}
		if isV02MapUnshared(itemMap) || v08IsPrivateEntry(itemMap) {
			continue
		}
		if cleaned, okClean := v02ClosureScrubValue(itemMap, true, true, 1).(map[string]any); okClean && cleaned != nil {
			if normalizeSim {
				if _, hasSim := cleaned["is_simulated"].(bool); !hasSim {
					cleaned["is_simulated"] = inferV02SimulatedFlag(cleaned, false)
				}
			}
			kept = append(kept, cleaned)
		}
	}
	return kept
}

func inferV02SimulatedFlag(m map[string]any, defaultSim bool) bool {
	if m == nil {
		return defaultSim
	}
	if b, ok := m["is_simulated"].(bool); ok {
		return b
	}
	for _, k := range []string{"channel", "channel_kind", "kind", "category", "origin", "author_id", "source"} {
		if s, ok := m[k].(string); ok {
			ls := strings.ToLower(strings.TrimSpace(s))
			if strings.Contains(ls, "simulat") || strings.Contains(ls, "npc") || strings.Contains(ls, "town_resident") {
				return true
			}
		}
	}
	return defaultSim
}

func scrubV02ContactDirectoryEntry(rawItem any, defaultSim bool) (map[string]any, bool) {
	itemMap, isMap := rawItem.(map[string]any)
	if !isMap || itemMap == nil || isV02MapUnshared(itemMap) || v08IsPrivateEntry(itemMap) {
		return nil, false
	}
	cleaned, okClean := v02ClosureScrubValue(itemMap, true, true, 1).(map[string]any)
	if !okClean || cleaned == nil {
		return nil, false
	}
	for k := range cleaned {
		lk := strings.ToLower(strings.TrimSpace(k))
		if strings.Contains(lk, "token") ||
			strings.Contains(lk, "secret") ||
			strings.Contains(lk, "password") ||
			strings.Contains(lk, "credential") ||
			strings.Contains(lk, "webhook") ||
			strings.HasSuffix(lk, "_key") ||
			lk == "api_key" ||
			lk == "phone_number" ||
			lk == "email" ||
			lk == "address_raw" {
			delete(cleaned, k)
		}
	}
	cleaned["is_simulated"] = inferV02SimulatedFlag(cleaned, defaultSim)
	return cleaned, true
}

func scrubV02ContactDirectory(raw any) any {
	switch typed := raw.(type) {
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			if c, ok := scrubV02ContactDirectoryEntry(item, false); ok {
				out = append(out, c)
			}
		}
		return out
	case map[string]any:
		if typed == nil || isV02MapUnshared(typed) || v08IsPrivateEntry(typed) {
			return nil
		}
		out := make(map[string]any, len(typed))
		for k, sub := range typed {
			lk := strings.ToLower(strings.TrimSpace(k))
			if isV02ClosureSensitiveKey(k, true, true) {
				continue
			}
			switch lk {
			case "paired_channels", "real_channels", "channels":
				if sl, ok := sub.([]any); ok {
					arr := make([]any, 0, len(sl))
					for _, item := range sl {
						if c, okC := scrubV02ContactDirectoryEntry(item, false); okC {
							c["is_simulated"] = false
							arr = append(arr, c)
						}
					}
					out[k] = arr
				}
			case "simulated_residents", "simulated_acquaintances", "town_residents", "npcs":
				if sl, ok := sub.([]any); ok {
					arr := make([]any, 0, len(sl))
					for _, item := range sl {
						if c, okC := scrubV02ContactDirectoryEntry(item, true); okC {
							c["is_simulated"] = true
							arr = append(arr, c)
						}
					}
					out[k] = arr
				}
			case "items", "entries", "contacts", "list":
				if sl, ok := sub.([]any); ok {
					arr := make([]any, 0, len(sl))
					for _, item := range sl {
						if c, okC := scrubV02ContactDirectoryEntry(item, false); okC {
							arr = append(arr, c)
						}
					}
					out[k] = arr
				}
			default:
				cleaned := v02ClosureScrubValue(sub, true, true, 1)
				if cleaned != nil || sub == nil {
					out[k] = cleaned
				}
			}
		}
		return scrubPartnerMapDeep(out)
	default:
		return nil
	}
}

// scrubPartnerV02CommonGroundClosure 清洗 0.2 完结闭环共同认知新增表面：
// dual_rationale_decisions / missed_moment_reconnections / async_coauthor_contributions / contact_directory。
func scrubPartnerV02CommonGroundClosure(m map[string]any) {
	if m == nil {
		return
	}
	for _, key := range []string{"dual_rationale_decisions", "missed_moment_reconnections", "async_coauthor_contributions"} {
		rawVal, exists := m[key]
		if !exists || rawVal == nil {
			continue
		}
		normalizeSim := (key == "async_coauthor_contributions")
		switch typed := rawVal.(type) {
		case []any:
			m[key] = scrubV02CommonGroundClosureSlice(typed, normalizeSim)
		case map[string]any:
			if isV02MapUnshared(typed) || v08IsPrivateEntry(typed) {
				delete(m, key)
				continue
			}
			var rawItems []any
			for _, ik := range []string{"items", "entries", "list"} {
				if sl, ok := typed[ik].([]any); ok {
					rawItems = sl
					break
				}
			}
			kept := scrubV02CommonGroundClosureSlice(rawItems, normalizeSim)
			m[key] = map[string]any{
				"items":         kept,
				"visible_count": len(kept),
			}
		default:
			delete(m, key)
		}
	}

	if rawCD, hasCD := m["contact_directory"]; hasCD && rawCD != nil {
		if cleanedCD := scrubV02ContactDirectory(rawCD); cleanedCD != nil {
			m["contact_directory"] = cleanedCD
		} else {
			delete(m, "contact_directory")
		}
	}

	for k := range m {
		if isV02ClosureHiddenCountKey(strings.ToLower(strings.TrimSpace(k))) {
			delete(m, k)
		}
	}
}
