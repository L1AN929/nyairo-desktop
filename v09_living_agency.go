package main

// v09_living_agency.go：v0.9 真立场、盲选、旧物新用、自发明分类与街坊未完约定的伴侣零凭据代理
//   1. /api/v09/living-agency     -> /api/phone/v09/living-agency     (Pillars A + D)
//   2. /api/v09/world-commitments -> /api/phone/v09/world-commitments (Pillars B + C)
//
// 安全铁律：
//   - GET / POST 全程零主体 capability 凭据头转发（绝不发送 X-Phone-Capability /
//     X-Chiyo-Capability / X-Phone-Actor / Authorization）；POST 经由
//     phonePostPartnerCSRFJSON 自动拉取并附带后端 Loopback Origin 与 X-CSRF-Token；
//   - 上游离线、5xx 或路由级 404 时优雅返回 200 {ok:false, unavailable:true, supported:false}；
//     业务级 400 / 403 / 404 / 409 / 429 如实透传状态码与脱敏后的 {ok:false, reason, reason_code}；
//   - POST 严格使用 decodeStrictJSONObject 解析，递归拦截任意层级的 clear_reservations
//     （409 SYCOPHANTIC_REASON_ERASURE_FORBIDDEN）与所有禁用身份/凭据/暗分/反剧透键
//     （400 FORBIDDEN_CLIENT_KEY）；所有主体独占或白名单外动作在触达后端前即返回
//     403 FORBIDDEN_PARTNER_ACTION；放行动作从零重建干净请求体并新铸 operation_key；
//   - GET / POST 输出统一经 scrubPartnerV09LivingAgency / scrubPartnerV09WorldCommitments
//     纵深脱敏：
//     * blind_choices / active_blind_choices 在揭晓前（OPEN_AWAITING_BOTH /
//       OPEN_SUBJECT_COMMITTED / OPEN_PARTNER_COMMITTED 及未知状态）强制抹空 TA 的选择、
//       原始理由、nonce 与私下备注，仅保留封存状态与 SHA-256 承诺摘要；
//       揭晓后（REVEALED / DISCUSSED / RESOLVED）完整展示双方选择、封存校验、决议模式与保留顾虑；
//     * growth_stances 仅保留 shared_with_partner == true；
//     * repurposed_objects / custom_categories / categorized_items 仅保留 shared 可见条目
//       并同步过滤嵌套私有笔记与私有分类历史；
//     * world-commitments 递归剥离未观察到的 NPC 私有内部状态与非公开门牌通知。

import (
	"errors"
	"math"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	v09LivingAgencyRoute             = "/api/v09/living-agency"
	v09LivingAgencyUpstreamPath      = "/api/phone/v09/living-agency"
	v09LivingAgencySchema            = "phone.v09.living_agency.v1"
	v09LivingAgencyUnavailReason     = "真立场、共同选择与旧物新用模块暂未连接"
	v09WorldCommitmentsRoute         = "/api/v09/world-commitments"
	v09WorldCommitmentsUpstreamPath  = "/api/phone/v09/world-commitments"
	v09WorldCommitmentsSchema        = "phone.v09.world_commitments.v1"
	v09WorldCommitmentsUnavailReason = "街角上新与街坊约定模块暂未连接"
	v09PrivateCategoryRedactedCN     = "未公开分类"
	v09DefaultProxyTimeout           = 5 * time.Second
	v09WorldCommitmentsLLMTimeout    = 45 * time.Second
)

var (
	v09IDTokenRe       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,95}$`)
	v09SecretBearerRe  = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{6,}`)
	v09SecretPrefixRe  = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-)?|AIza|ghp_|gho_|xox[baprs]-|opencode_)[A-Za-z0-9._-]{8,}`)
	v09SecretKVRe      = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|refresh[_-]?token|token|secret(?:[_-]?key)?|password|passwd|authorization)\s*[:=]\s*["']?[^\s"',;}{\]]+["']?`)
	v09SecretURLCredRe = regexp.MustCompile(`(?i)(https?://)([^/\s@]+@)`)
	v09SecretQueryRe   = regexp.MustCompile(`(?i)([?&](?:api[_-]?key|key|token|access_token|secret|password)=)[^&\s"'#]+`)
)

// v09ForbiddenClientKeys 是伴侣端 POST 请求体任意层级均禁止夹带的身份、凭据、暗分与反剧透键（全部小写）。
var v09ForbiddenClientKeys = map[string]bool{
	"uid":                      true,
	"user_id":                  true,
	"owner_uid":                true,
	"local_owner_uid":          true,
	"euid":                     true,
	"gid":                      true,
	"by":                       true,
	"actor":                    true,
	"actor_side":               true,
	"author_side":              true,
	"created_by_side":          true,
	"subject":                  true,
	"subject_view":             true,
	"has_subject_capability":   true,
	"capability":               true,
	"capability_token":         true,
	"x_phone_capability":       true,
	"x-phone-capability":       true,
	"x_chiyo_capability":       true,
	"x-chiyo-capability":       true,
	"authority":                true,
	"authorities":              true,
	"main_self_verified":       true,
	"confirm_apply":            true,
	"home":                     true,
	"hermes_home":              true,
	"world_home":               true,
	"profile":                  true,
	"profile_home":             true,
	"owner":                    true,
	"visibility":               true,
	"affection_score":          true,
	"affection_delta":          true,
	"relationship_score":       true,
	"relationship_xp":          true,
	"intimacy_score":           true,
	"favorability":             true,
	"obedience_level":          true,
	"compliance_score":         true,
	"sycophancy_score":         true,
	"force_flip":               true,
	"auto_agree":               true,
	"force_subject_preference": true,
	"custom_code":              true,
	"grant_capability":         true,
	"force_capabilities":       true,
	"subject_mood":             true,
	"private_desire":           true,
	"private_desires":          true,
	"everyday_desires":         true,
	"unexpressed_wishes":       true,
	"retained_concerns":        true,
	"turn_only_buffer":         true,
	"chat_transcript":          true,
	"recent_messages":          true,
	"partner_chat":             true,
	"recent_chat_topic":        true,
	"recent_chat_topics":       true,
	"diary":                    true,
	"diary_entries":            true,
	"private_note":             true,
	"private_drafts":           true,
	"stance_containment":       true,
	"v09_true_stance":          true,
	"subject_last_seen_place":  true,
	"solo_slot":                true,
	"solo_ledger":              true,
	"incoming_user_text":       true,
	"ephemeral_turn_hint":      true,
	"fabricate_backstory":      true,
	"retroactive_event":        true,
	"retroactive_events":       true,
}

// v09LivingAgencyPartnerActions 是 /api/v09/living-agency 伴侣端唯一放行的 5 个动作。
var v09LivingAgencyPartnerActions = map[string]bool{
	"open_blind_choice":            true,
	"partner_submit_blind_choice":  true,
	"partner_discuss_blind_choice": true,
	"partner_persuade_stance":      true,
	"register_unformed_topic":      true,
}

// v09LivingAgencySubjectOnlyActions 显式列明 /api/v09/living-agency 的主体独占动作（供审计与单测校验）。
var v09LivingAgencySubjectOnlyActions = map[string]bool{
	"subject_commit_blind_choice":    true,
	"resolve_blind_choice":           true,
	"advance_stance_from_experience": true,
	"evaluate_partner_persuasion":    true,
	"set_stance_shared":              true,
	"register_or_repurpose_object":   true,
	"repurpose_object":               true,
	"store_item_in_object":           true,
	"attach_label_to_object":         true,
	"add_note_to_object":             true,
	"remove_stored_item_from_object": true,
	"empty_stored_items":             true,
	"create_custom_category":         true,
	"assign_or_move_category_item":   true,
	"revise_custom_category":         true,
	"record_blocked_attempt":         true,
	"use_object_capability":          true,
}

// v09WorldCommitmentsPartnerActions 是 /api/v09/world-commitments 伴侣端唯一放行的 3 个动作。
var v09WorldCommitmentsPartnerActions = map[string]bool{
	"place_partner_reservation":       true,
	"propose_shared_appointment":      true,
	"operator_generate_shop_arrivals": true,
}

// v09WorldCommitmentsSubjectOnlyActions 显式列明 /api/v09/world-commitments 的主体独占动作。
var v09WorldCommitmentsSubjectOnlyActions = map[string]bool{
	"create_commitment":              true,
	"contact_npc_or_venue":           true,
	"advance_due_commitments":        true,
	"generate_world_content_batch":   true,
	"notify_world_condition_changed": true,
}

// v09PublicWorldContextKeys 是 operator_generate_shop_arrivals 允许透传的公开世界上下文键白名单。
var v09PublicWorldContextKeys = map[string]bool{
	"world_id":                  true,
	"theme":                     true,
	"seed":                      true,
	"season":                    true,
	"solar_term":                true,
	"weather":                   true,
	"store_id":                  true,
	"store_name":                true,
	"allowed_templates":         true,
	"existing_item_names":       true,
	"public_placed_orders_only": true,
}

func (d *Desktop) registerV09LivingAgencyRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc(v09LivingAgencyRoute, d.handleV09LivingAgency)
	mux.HandleFunc(v09WorldCommitmentsRoute, d.handleV09WorldCommitments)
}

// v09ExceedsMaxDepth 检查请求 JSON 嵌套深度是否超过上限（防止深层规避或栈深度滥用）。
func v09ExceedsMaxDepth(v any, maxDepth, depth int) bool {
	if depth > maxDepth {
		return true
	}
	switch node := v.(type) {
	case map[string]any:
		for _, sub := range node {
			if v09ExceedsMaxDepth(sub, maxDepth, depth+1) {
				return true
			}
		}
	case []any:
		for _, elem := range node {
			if v09ExceedsMaxDepth(elem, maxDepth, depth+1) {
				return true
			}
		}
	}
	return false
}

// v09ScanKeyRecursive 递归扫描请求 JSON 中是否出现指定键（大小写不敏感）。
func v09ScanKeyRecursive(v any, check func(lk string) bool, depth int) string {
	if v == nil || depth > 32 {
		return ""
	}
	switch node := v.(type) {
	case map[string]any:
		for k, sub := range node {
			lk := strings.ToLower(strings.TrimSpace(k))
			if check(lk) {
				return lk
			}
			if hit := v09ScanKeyRecursive(sub, check, depth+1); hit != "" {
				return hit
			}
		}
	case []any:
		for _, elem := range node {
			if hit := v09ScanKeyRecursive(elem, check, depth+1); hit != "" {
				return hit
			}
		}
	}
	return ""
}

// v09HasBlankOrPaddedTopKey 检查顶层是否含空键名或首尾空白键名。
func v09HasBlankOrPaddedTopKey(raw map[string]any) bool {
	for k := range raw {
		if strings.TrimSpace(k) == "" || k != strings.TrimSpace(k) {
			return true
		}
	}
	return false
}

// v09IsSensitiveOutputKey 判断响应键名是否属于必须剥离的私有、计数泄漏或暗分键。
func v09IsSensitiveOutputKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if lk == "" {
		return false
	}
	// 显式保留伴侣视图合法状态键
	switch lk {
	case "private_text_included", "private_diary_isolated", "private_space",
		"unobserved_notice_count", "solo_and_memory", "solo_partition_redacted", "solo_talk":
		return false
	}
	if isSubjectPrivateKeyForPartner(lk) {
		return true
	}
	if strings.HasPrefix(lk, "hidden_") ||
		strings.HasPrefix(lk, "unshared_") ||
		strings.HasPrefix(lk, "unobserved_private") ||
		strings.HasPrefix(lk, "internal_private") {
		return true
	}
	switch lk {
	case "hidden_count",
		"private_count",
		"unshared_count",
		"unobserved_private_notes",
		"internal_private_state",
		"internal_state",
		"private_state",
		"private_notes",
		"subject_observed_venues",
		"favorability",
		"intimacy",
		"affinity",
		"obedience_level",
		"api_key",
		"apikey",
		"x-api-key",
		"x_api_key",
		"token",
		"access_token",
		"refresh_token",
		"auth_token",
		"bearer_token",
		"secret",
		"secret_key",
		"authorization",
		"password",
		"passwd",
		"private_key",
		"credentials",
		"auth_header",
		"auth_headers",
		"raw_url":
		return true
	}
	if strings.Contains(lk, "score") {
		return true
	}
	return false
}

// v09StripSensitiveKeysDeep 递归剔除私有/内部/暗分/计数泄漏键（不做数组整条过滤，由上层域规则控制）。
func v09StripSensitiveKeysDeep(v any, depth int) any {
	if v == nil || depth > 48 {
		return v
	}
	switch node := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(node))
		for k, sub := range node {
			if v09IsSensitiveOutputKey(k) {
				continue
			}
			out[k] = v09StripSensitiveKeysDeep(sub, depth+1)
		}
		return out
	case []any:
		out := make([]any, 0, len(node))
		for _, elem := range node {
			out = append(out, v09StripSensitiveKeysDeep(elem, depth+1))
		}
		return out
	default:
		return v
	}
}

func v09IsPostRevealStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "REVEALED", "DISCUSSED", "RESOLVED":
		return true
	default:
		return false
	}
}

// v09ScrubBlindChoiceEntry 对单条盲选记录执行伴侣视角纵深脱敏：
//   - 揭晓前（OPEN_AWAITING_BOTH / OPEN_SUBJECT_COMMITTED / OPEN_PARTNER_COMMITTED 或任何未知状态）：
//     强制将 subject_choice_id / initial_subject_choice_id / subject_commit_nonce 置 nil，
//     subject_reasons / initial_subject_reasons 置空切片，subject_note_cn 置空串，
//     保留 subject_committed / subject_commit_sha256 / seal_status / options / topic_cn /
//     prompt_cn / partner_committed / partner_choice_id / partner_reason_cn；
//   - 揭晓后（REVEALED / DISCUSSED / RESOLVED）：
//     保留完整双侧选择与原始理由、commit_seal_verified、retained_reservations、
//     resolution_mode、adopted_action_choice_id、preferred_judgment_choice_id 等字段。
func v09ScrubBlindChoiceEntry(raw map[string]any) map[string]any {
	if raw == nil || v08IsPrivateEntry(raw) {
		return nil
	}
	cleaned, _ := v09StripSensitiveKeysDeep(raw, 0).(map[string]any)
	if cleaned == nil {
		return nil
	}

	statusRaw, _ := cleaned["status"].(string)
	status := strings.ToUpper(strings.TrimSpace(statusRaw))
	if status == "" {
		status = "OPEN_AWAITING_BOTH"
	}
	cleaned["status"] = status

	if v09IsPostRevealStatus(status) {
		if _, has := cleaned["subject_reasons"]; !has || cleaned["subject_reasons"] == nil {
			if initR, ok := cleaned["initial_subject_reasons"].([]any); ok {
				cleaned["subject_reasons"] = initR
			} else {
				cleaned["subject_reasons"] = []any{}
			}
		}
		if _, has := cleaned["retained_reservations"]; !has || cleaned["retained_reservations"] == nil {
			cleaned["retained_reservations"] = []any{}
		}
		return cleaned
	}

	// 揭晓前严格封存：无论上游是否误传，TA 的选择、理由、nonce、私下备注一律强制抹空。
	subjCommitted, _ := cleaned["subject_committed"].(bool)
	cleaned["subject_committed"] = subjCommitted
	if !subjCommitted {
		cleaned["subject_commit_sha256"] = nil
		cleaned["subject_committed_at"] = nil
	}
	cleaned["subject_choice_id"] = nil
	cleaned["initial_subject_choice_id"] = nil
	cleaned["subject_reasons"] = []any{}
	cleaned["initial_subject_reasons"] = []any{}
	cleaned["subject_commit_nonce"] = nil
	cleaned["subject_note_cn"] = ""
	cleaned["commit_seal_verified"] = nil
	cleaned["revealed_at"] = nil
	cleaned["resolved_at"] = nil
	cleaned["resolution_mode"] = nil
	cleaned["adopted_action_choice_id"] = nil
	cleaned["preferred_judgment_choice_id"] = nil
	cleaned["judgment_flipped"] = false
	cleaned["retained_reservations"] = []any{}
	cleaned["prior_reasons_history"] = []any{}
	cleaned["new_evidence"] = nil
	cleaned["what_changed_mind_cn"] = ""
	cleaned["resolution_note_cn"] = ""
	cleaned["discussion_notes"] = []any{}

	sealStatus, _ := cleaned["seal_status"].(string)
	if strings.TrimSpace(sealStatus) == "" {
		switch status {
		case "OPEN_SUBJECT_COMMITTED":
			cleaned["seal_status"] = "SEALED_UNTIL_PARTNER_SUBMITS"
		case "OPEN_PARTNER_COMMITTED":
			cleaned["seal_status"] = "SEALED_UNTIL_SUBJECT_COMMITS"
		default:
			cleaned["seal_status"] = "UNCOMMITTED"
		}
	}
	return cleaned
}

func v09ScrubBlindChoicesList(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	out := make([]any, 0, len(arr))
	for _, elem := range arr {
		m, isMap := elem.(map[string]any)
		if !isMap || m == nil {
			continue
		}
		if scrubbed := v09ScrubBlindChoiceEntry(m); scrubbed != nil {
			out = append(out, scrubbed)
		}
	}
	return out
}

// v09ScrubGrowthStances 仅保留 shared_with_partner == true 且非私有的立场条目。
func v09ScrubGrowthStances(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	out := make([]any, 0, len(arr))
	for _, elem := range arr {
		m, isMap := elem.(map[string]any)
		if !isMap || m == nil {
			continue
		}
		shared, hasShared := m["shared_with_partner"].(bool)
		if !hasShared || !shared || v08IsPrivateEntry(m) {
			continue
		}
		if cleaned, ok := v09StripSensitiveKeysDeep(m, 0).(map[string]any); ok && cleaned != nil {
			cleaned["shared_with_partner"] = true
			out = append(out, cleaned)
		}
	}
	return out
}

// v09IsSharedTaxonomyEntry 判断旧物/分类/条目/能力缺口样本是否允许进入伴侣视野：
//   - 若显式携带 visibility，必须为 "shared"（大小写不敏感）；
//   - 若省略 visibility（如共享摘要），凡带 private/unshared/shared_with_partner=false 标记的一律丢弃。
func v09IsSharedTaxonomyEntry(m map[string]any) bool {
	if m == nil || v08IsPrivateEntry(m) {
		return false
	}
	if visRaw, hasVis := m["visibility"]; hasVis && visRaw != nil {
		vis, isStr := visRaw.(string)
		if !isStr || !strings.EqualFold(strings.TrimSpace(vis), "shared") {
			return false
		}
	}
	return true
}

func v09ScrubRepurposedObjects(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	out := make([]any, 0, len(arr))
	for _, elem := range arr {
		m, isMap := elem.(map[string]any)
		if !isMap || !v09IsSharedTaxonomyEntry(m) {
			continue
		}
		cleaned, _ := v09StripSensitiveKeysDeep(m, 0).(map[string]any)
		if cleaned == nil {
			continue
		}
		// 同步过滤嵌套的 notes 与 use_history，确保共享物件上的私密备注绝不外泄。
		if notes, ok := cleaned["notes"].([]any); ok {
			keptNotes := make([]any, 0, len(notes))
			for _, n := range notes {
				if nm, isMap := n.(map[string]any); isMap && v09IsSharedTaxonomyEntry(nm) {
					keptNotes = append(keptNotes, nm)
				}
			}
			cleaned["notes"] = keptNotes
		}
		if hist, ok := cleaned["use_history"].([]any); ok {
			keptHist := make([]any, 0, len(hist))
			for _, h := range hist {
				if hm, isMap := h.(map[string]any); isMap && v09IsSharedTaxonomyEntry(hm) {
					keptHist = append(keptHist, hm)
				}
			}
			cleaned["use_history"] = keptHist
		}
		out = append(out, cleaned)
	}
	return out
}

func v09ScrubCustomCategoriesAndItems(rawCats, rawItems any) ([]any, []any) {
	droppedCatIDs := map[string]bool{}
	keptCats := []any{}
	if cats, ok := rawCats.([]any); ok {
		keptCats = make([]any, 0, len(cats))
		for _, elem := range cats {
			m, isMap := elem.(map[string]any)
			if !isMap || m == nil {
				continue
			}
			cid, _ := m["category_id"].(string)
			cid = strings.TrimSpace(cid)
			if !v09IsSharedTaxonomyEntry(m) {
				if cid != "" {
					droppedCatIDs[cid] = true
				}
				continue
			}
			if cleaned, ok := v09StripSensitiveKeysDeep(m, 0).(map[string]any); ok && cleaned != nil {
				keptCats = append(keptCats, cleaned)
			}
		}
	}

	droppedItemIDs := map[string]bool{}
	keptItems := []any{}
	if items, ok := rawItems.([]any); ok {
		keptItems = make([]any, 0, len(items))
		for _, elem := range items {
			m, isMap := elem.(map[string]any)
			if !isMap || m == nil {
				continue
			}
			iid, _ := m["item_id"].(string)
			iid = strings.TrimSpace(iid)
			curCID, _ := m["category_id"].(string)
			curCID = strings.TrimSpace(curCID)
			if !v09IsSharedTaxonomyEntry(m) || (curCID != "" && droppedCatIDs[curCID]) {
				if iid != "" {
					droppedItemIDs[iid] = true
				}
				continue
			}
			cleaned, _ := v09StripSensitiveKeysDeep(m, 0).(map[string]any)
			if cleaned == nil {
				continue
			}
			if hist, ok := cleaned["revision_history"].([]any); ok {
				for _, h := range hist {
					hm, isMap := h.(map[string]any)
					if !isMap {
						continue
					}
					if fcid, _ := hm["from_category_id"].(string); droppedCatIDs[strings.TrimSpace(fcid)] {
						hm["from_category_title_cn"] = v09PrivateCategoryRedactedCN
					}
					if tcid, _ := hm["to_category_id"].(string); droppedCatIDs[strings.TrimSpace(tcid)] {
						hm["to_category_title_cn"] = v09PrivateCategoryRedactedCN
					}
				}
			}
			keptItems = append(keptItems, cleaned)
		}
	}

	if len(droppedItemIDs) > 0 {
		for _, elem := range keptCats {
			cm, isMap := elem.(map[string]any)
			if !isMap {
				continue
			}
			if rawIDs, ok := cm["item_ids"].([]any); ok {
				filtered := make([]any, 0, len(rawIDs))
				for _, idVal := range rawIDs {
					s, isStr := idVal.(string)
					if isStr && droppedItemIDs[strings.TrimSpace(s)] {
						continue
					}
					filtered = append(filtered, idVal)
				}
				cm["item_ids"] = filtered
				cm["item_count"] = len(filtered)
			}
		}
	}

	return keptCats, keptItems
}

func v09ScrubCapabilityClusters(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	out := make([]any, 0, len(arr))
	for _, elem := range arr {
		m, isMap := elem.(map[string]any)
		if !isMap || !v09IsSharedTaxonomyEntry(m) {
			continue
		}
		cleaned, _ := v09StripSensitiveKeysDeep(m, 0).(map[string]any)
		if cleaned == nil {
			continue
		}
		if rawSamples, hasSamples := cleaned["sample_attempts"].([]any); hasSamples {
			keptSamples := make([]any, 0, len(rawSamples))
			for _, s := range rawSamples {
				if sm, isMap := s.(map[string]any); isMap && v09IsSharedTaxonomyEntry(sm) {
					keptSamples = append(keptSamples, sm)
				}
			}
			if len(rawSamples) > 0 && len(keptSamples) == 0 {
				continue
			}
			cleaned["sample_attempts"] = keptSamples
		}
		out = append(out, cleaned)
	}
	return out
}

func v09ScrubLivingAgencyReceipt(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	cleaned, _ := v09StripSensitiveKeysDeep(m, 0).(map[string]any)
	if cleaned == nil {
		return nil
	}
	if bc, isMap := cleaned["blind_choice"].(map[string]any); isMap {
		cleaned["blind_choice"] = v09ScrubBlindChoiceEntry(bc)
	}
	if gs, isMap := cleaned["growth_stance"].(map[string]any); isMap {
		shared, hasShared := gs["shared_with_partner"].(bool)
		if !hasShared || !shared || v08IsPrivateEntry(gs) {
			delete(cleaned, "growth_stance")
		}
	}
	return scrubPartnerMapDeep(cleaned)
}

// scrubPartnerV09LivingAgency 对 /api/phone/v09/living-agency 伴侣视图数据执行纵深隐私脱敏。
func scrubPartnerV09LivingAgency(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := v09StripSensitiveKeysDeep(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}

	blindChoices := v09ScrubBlindChoicesList(cleaned["blind_choices"])
	activeBlindChoices := v09ScrubBlindChoicesList(cleaned["active_blind_choices"])
	growthStances := v09ScrubGrowthStances(cleaned["growth_stances"])
	repurposedObjects := v09ScrubRepurposedObjects(cleaned["repurposed_objects"])
	customCategories, categorizedItems := v09ScrubCustomCategoriesAndItems(
		cleaned["custom_categories"],
		cleaned["categorized_items"],
	)
	blockedLog := v09ScrubCapabilityClusters(cleaned["blocked_capability_log"])
	rankedGaps := v09ScrubCapabilityClusters(cleaned["ranked_capability_gaps"])

	cleaned["blind_choices"] = blindChoices
	cleaned["active_blind_choices"] = activeBlindChoices
	cleaned["growth_stances"] = growthStances
	cleaned["repurposed_objects"] = repurposedObjects
	cleaned["custom_categories"] = customCategories
	cleaned["categorized_items"] = categorizedItems
	cleaned["blocked_capability_log"] = blockedLog
	cleaned["ranked_capability_gaps"] = rankedGaps

	if rawReceipt, hasReceipt := cleaned["action_receipt"]; hasReceipt {
		if scrubbedReceipt := v09ScrubLivingAgencyReceipt(rawReceipt); scrubbedReceipt != nil {
			cleaned["action_receipt"] = scrubbedReceipt
		} else {
			delete(cleaned, "action_receipt")
		}
	}

	// 同步校准 summary 与 capability_gaps_summary，杜绝已剔除私密条目通过计数侧漏。
	if capSum, ok := cleaned["capability_gaps_summary"].(map[string]any); ok && capSum != nil {
		if topGaps, hasTop := capSum["top_gaps"]; hasTop {
			capSum["top_gaps"] = v09ScrubCapabilityClusters(topGaps)
		}
		capSum["total_clusters"] = len(rankedGaps)
		cleaned["capability_gaps_summary"] = capSum
	}
	summary, _ := cleaned["summary"].(map[string]any)
	if summary == nil {
		summary = map[string]any{}
	}
	summary["blind_choice_count"] = len(blindChoices)
	summary["active_blind_choice_count"] = len(activeBlindChoices)
	summary["growth_stance_count"] = len(growthStances)
	summary["repurposed_object_count"] = len(repurposedObjects)
	summary["custom_category_count"] = len(customCategories)
	summary["categorized_item_count"] = len(categorizedItems)
	summary["capability_gap_cluster_count"] = len(rankedGaps)
	cleaned["summary"] = summary

	scrubbed := scrubPartnerMapDeep(cleaned)
	if scrubbed == nil {
		scrubbed = map[string]any{}
	}
	scrubbed["view"] = "partner_default"
	scrubbed["private_text_included"] = false
	scrubbed["llm_calls"] = 0
	return scrubbed
}

func v09ScrubPublicWorldList(v any, checkObservedByPartner bool) []any {
	arr, ok := v.([]any)
	if !ok {
		return []any{}
	}
	out := make([]any, 0, len(arr))
	for _, elem := range arr {
		m, isMap := elem.(map[string]any)
		if !isMap || m == nil {
			continue
		}
		if v08IsPrivateEntry(m) {
			continue
		}
		if visRaw, hasVis := m["visibility"]; hasVis && visRaw != nil {
			if vis, isStr := visRaw.(string); isStr && strings.EqualFold(strings.TrimSpace(vis), "private") {
				continue
			}
		}
		if checkObservedByPartner {
			if obsPartner, hasObs := m["observed_by_partner"].(bool); hasObs && !obsPartner {
				continue
			}
		}
		if cleaned, ok := v09StripSensitiveKeysDeep(m, 0).(map[string]any); ok && cleaned != nil {
			out = append(out, cleaned)
		}
	}
	return out
}

// v09ScrubSecretString 清洗意外混入状态或错误文本中的凭据、Bearer 令牌与 URL 账号密码。
func v09ScrubSecretString(s string) string {
	cleaned := strings.TrimSpace(s)
	if cleaned == "" {
		return ""
	}
	cleaned = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(cleaned)
	cleaned = v09SecretURLCredRe.ReplaceAllString(cleaned, "${1}[REDACTED]@")
	cleaned = v09SecretQueryRe.ReplaceAllString(cleaned, "${1}[REDACTED]")
	cleaned = v09SecretBearerRe.ReplaceAllString(cleaned, "${1} [REDACTED]")
	cleaned = v09SecretPrefixRe.ReplaceAllString(cleaned, "[REDACTED]")
	cleaned = v09SecretKVRe.ReplaceAllString(cleaned, "${1}=[REDACTED]")
	return strings.TrimSpace(cleaned)
}

// v09ScrubSecretsInValue 递归清洗嵌套结构中所有字符串值里的意外敏感凭据片段。
func v09ScrubSecretsInValue(v any, depth int) any {
	if v == nil || depth > 48 {
		return v
	}
	switch node := v.(type) {
	case string:
		return v09ScrubSecretString(node)
	case map[string]any:
		out := make(map[string]any, len(node))
		for k, sub := range node {
			out[k] = v09ScrubSecretsInValue(sub, depth+1)
		}
		return out
	case []any:
		out := make([]any, 0, len(node))
		for _, elem := range node {
			out = append(out, v09ScrubSecretsInValue(elem, depth+1))
		}
		return out
	default:
		return v
	}
}

// v09ScrubEndpointHost 仅保留 host[:port]，强制剥离协议、userinfo 凭据、路径与查询参数。
func v09ScrubEndpointHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.NewReplacer("\r", "", "\n", "", "\t", "").Replace(s)
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if cut := strings.IndexAny(s, "/?#"); cut >= 0 {
		s = s[:cut]
	}
	if at := strings.LastIndex(s, "@"); at >= 0 {
		s = s[at+1:]
	}
	s = v09ScrubSecretString(s)
	return truncateRunes(strings.TrimSpace(s), 120)
}

func v09ExtractNonNegInt(raw any, fallback int, maxVal int) int {
	if raw == nil {
		return fallback
	}
	switch v := raw.(type) {
	case int:
		if v < 0 {
			return fallback
		}
		if maxVal > 0 && v > maxVal {
			return maxVal
		}
		return v
	case int64:
		if v < 0 {
			return fallback
		}
		if maxVal > 0 && v > int64(maxVal) {
			return maxVal
		}
		return int(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || math.Trunc(v) != v {
			return fallback
		}
		if maxVal > 0 && v > float64(maxVal) {
			return maxVal
		}
		return int(v)
	default:
		return fallback
	}
}

// v09ScrubTokenUsage 仅保留纯数字的 token 消耗计数白名单字段。
func v09ScrubTokenUsage(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	out := map[string]any{}
	for _, key := range []string{"prompt_tokens", "completion_tokens", "total_tokens", "reasoning_tokens"} {
		if v, has := m[key]; has && v != nil {
			n := v09ExtractNonNegInt(v, -1, 10_000_000)
			if n >= 0 {
				out[key] = n
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// v09ScrubLLMGeneratorStatus 严格按 8 个公开无密白名单字段重建 llm_generator_status，
// 显式丢弃任何 api_key / token / secret / authorization / password / raw_url 等敏感键。
func v09ScrubLLMGeneratorStatus(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	configured, _ := m["configured"].(bool)
	providerRaw, _ := m["provider"].(string)
	modelRaw, _ := m["model_name"].(string)
	hostRaw, _ := m["endpoint_host"].(string)
	apiKeyPresent, _ := m["api_key_present"].(bool)
	staleBridge, _ := m["stale_bridge_detected"].(bool)
	defaultModeRaw, _ := m["default_generation_mode"].(string)
	sourceRaw, _ := m["source"].(string)

	defaultMode := strings.ToLower(strings.TrimSpace(defaultModeRaw))
	if defaultMode != "llm" {
		defaultMode = "offline"
	}
	source := strings.ToLower(truncateRunes(v09ScrubSecretString(sourceRaw), 40))
	if source == "" {
		source = "none"
	}

	return map[string]any{
		"configured":              configured,
		"provider":                truncateRunes(v09ScrubSecretString(providerRaw), 80),
		"model_name":              truncateRunes(v09ScrubSecretString(modelRaw), 120),
		"endpoint_host":           v09ScrubEndpointHost(hostRaw),
		"api_key_present":         apiKeyPresent,
		"stale_bridge_detected":   staleBridge,
		"default_generation_mode": defaultMode,
		"source":                  source,
	}
}

// scrubPartnerV09WorldCommitments 对 /api/phone/v09/world-commitments 伴侣视图数据执行纵深隐私脱敏。
func scrubPartnerV09WorldCommitments(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	rawLLMStatus, hasLLMStatus := raw["llm_generator_status"]

	cleaned, _ := v09StripSensitiveKeysDeep(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	delete(cleaned, "llm_generator_status")

	if dc, ok := cleaned["dynamic_catalog"].(map[string]any); ok && dc != nil {
		dc["items"] = v09ScrubPublicWorldList(dc["items"], false)
		dc["events"] = v09ScrubPublicWorldList(dc["events"], false)
		dc["llm_calls"] = 0
		cleaned["dynamic_catalog"] = dc
	}

	cleaned["npcs"] = v09ScrubPublicWorldList(cleaned["npcs"], false)
	cleaned["commitments"] = v09ScrubPublicWorldList(cleaned["commitments"], false)
	cleaned["active_commitments"] = v09ScrubPublicWorldList(cleaned["active_commitments"], false)
	cleaned["venue_notices"] = v09ScrubPublicWorldList(cleaned["venue_notices"], true)
	cleaned["observed_venue_notices"] = v09ScrubPublicWorldList(cleaned["observed_venue_notices"], true)

	if rawReceipt, hasReceipt := cleaned["action_receipt"]; hasReceipt {
		if scrubbedReceipt := v09ScrubWorldCommitmentsReceipt(rawReceipt); scrubbedReceipt != nil {
			cleaned["action_receipt"] = scrubbedReceipt
		} else {
			delete(cleaned, "action_receipt")
		}
	}

	scrubbed := scrubPartnerMapDeep(cleaned)
	if scrubbed == nil {
		scrubbed = map[string]any{}
	}
	if hasLLMStatus {
		if cleanStatus := v09ScrubLLMGeneratorStatus(rawLLMStatus); cleanStatus != nil {
			scrubbed["llm_generator_status"] = cleanStatus
		}
	}
	scrubbed["view"] = "partner_default"
	scrubbed["private_text_included"] = false
	scrubbed["llm_calls"] = 0
	return scrubbed
}

func v09WritePartnerError(w http.ResponseWriter, code int, reasonCode string, extra map[string]any) {
	out := map[string]any{
		"ok":          false,
		"error":       reasonCode,
		"reason":      reasonCode,
		"reason_code": reasonCode,
		"llm_calls":   0,
	}
	for k, v := range extra {
		out[k] = v
	}
	writePartnerV07JSON(w, code, out)
}

func v09WriteUpstreamResult(
	w http.ResponseWriter,
	upDoc map[string]any,
	upCode int,
	upErr error,
	unavailReason string,
	aliasKey string,
	schema string,
	scrubFn func(map[string]any) map[string]any,
	scrubReceiptFn func(any) map[string]any,
) {
	v09WriteUpstreamResultWithOptions(
		w, upDoc, upCode, upErr,
		unavailReason, aliasKey, schema,
		scrubFn, scrubReceiptFn,
		false,
	)
}

func v09WriteUpstreamResultWithOptions(
	w http.ResponseWriter,
	upDoc map[string]any,
	upCode int,
	upErr error,
	unavailReason string,
	aliasKey string,
	schema string,
	scrubFn func(map[string]any) map[string]any,
	scrubReceiptFn func(any) map[string]any,
	allowLLMRelay bool,
) {
	if upErr != nil {
		var netErr net.Error
		if allowLLMRelay && errors.As(upErr, &netErr) && netErr.Timeout() {
			v09WritePartnerError(w, http.StatusBadGateway, "LLM_GENERATION_FAILED", map[string]any{
				"detail": "外接大模型响应超时，请稍后重试或检查模型服务连通性",
			})
			return
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      unavailReason,
			"llm_calls":   0,
		})
		return
	}

	if upDoc == nil {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      unavailReason,
			"llm_calls":   0,
		})
		return
	}

	upReasonCode, _ := upDoc["reason_code"].(string)
	upReasonCode = strings.TrimSpace(upReasonCode)
	if upReasonCode == "" {
		if ec, ok := upDoc["error_code"].(string); ok {
			upReasonCode = strings.TrimSpace(ec)
		}
	}
	lrc := strings.ToUpper(upReasonCode)

	isStructuredLLMError := (upCode == http.StatusServiceUnavailable || upCode == http.StatusBadGateway) &&
		(lrc == "LLM_UNCONFIGURED" || lrc == "LLM_GENERATION_FAILED" || lrc == "LLM_INVALID_JSON")

	if upCode >= 500 && !isStructuredLLMError {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      unavailReason,
			"llm_calls":   0,
		})
		return
	}

	if upCode == http.StatusNotFound && (lrc == "" || lrc == "NOT_FOUND" || lrc == "ROUTE_NOT_FOUND") {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      unavailReason,
			"llm_calls":   0,
		})
		return
	}

	if okFlag, hasOk := upDoc["ok"].(bool); (hasOk && !okFlag) || isStructuredLLMError {
		cleanReasonCode := truncateRunes(v09ScrubSecretString(upReasonCode), 80)
		reason, _ := upDoc["reason"].(string)
		reason = truncateRunes(v09ScrubSecretString(reason), 240)
		if reason == "" {
			reason = cleanReasonCode
		}
		if reason == "" {
			reason = "UPSTREAM_REJECTED"
		}
		statusOut := http.StatusOK
		switch upCode {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusTooManyRequests:
			statusOut = upCode
		case http.StatusBadGateway, http.StatusServiceUnavailable:
			if isStructuredLLMError {
				statusOut = upCode
			}
		}
		errOut := map[string]any{
			"ok":        false,
			"reason":    reason,
			"llm_calls": 0,
		}
		if cleanReasonCode != "" {
			errOut["reason_code"] = cleanReasonCode
			errOut["error"] = cleanReasonCode
		}
		if detail, ok := upDoc["detail"].(string); ok && strings.TrimSpace(detail) != "" {
			cleanDetail := truncateRunes(v09ScrubSecretString(detail), 240)
			if cleanDetail != "" {
				errOut["detail"] = cleanDetail
			}
		}
		scrubbedErr, _ := v09ScrubSecretsInValue(scrubPartnerMapDeep(errOut), 0).(map[string]any)
		if scrubbedErr == nil {
			scrubbedErr = errOut
		}
		writePartnerV07JSON(w, statusOut, scrubbedErr)
		return
	}

	env := v02BuildPartnerEnvelope(upDoc, aliasKey, scrubFn)
	env["schema"] = schema
	env["private_text_included"] = false
	if allowLLMRelay {
		env["llm_calls"] = v09ExtractNonNegInt(upDoc["llm_calls"], 0, 100)
	} else {
		env["llm_calls"] = 0
	}
	if zw, ok := upDoc["zero_write"].(bool); ok {
		env["zero_write"] = zw
	}
	if act, ok := upDoc["action"].(string); ok && strings.TrimSpace(act) != "" {
		env["action"] = strings.TrimSpace(act)
	}
	if cmdSt, ok := upDoc["command_status"].(string); ok && strings.TrimSpace(cmdSt) != "" {
		env["command_status"] = strings.TrimSpace(cmdSt)
	}
	if sk, ok := upDoc["source_kind"].(string); ok && strings.TrimSpace(sk) != "" {
		env["source_kind"] = truncateRunes(v09ScrubSecretString(sk), 48)
	}
	if gm, ok := upDoc["generation_mode"].(string); ok {
		gmTrim := strings.ToLower(strings.TrimSpace(gm))
		if gmTrim == "llm" || gmTrim == "offline" {
			env["generation_mode"] = gmTrim
		}
	}
	if allowLLMRelay {
		if mn, ok := upDoc["model_name"].(string); ok && strings.TrimSpace(mn) != "" {
			env["model_name"] = truncateRunes(v09ScrubSecretString(mn), 120)
		}
		if pv, ok := upDoc["provider"].(string); ok && strings.TrimSpace(pv) != "" {
			env["provider"] = truncateRunes(v09ScrubSecretString(pv), 80)
		}
		if rawUsage, hasUsage := upDoc["usage"]; hasUsage {
			if cleanUsage := v09ScrubTokenUsage(rawUsage); cleanUsage != nil {
				env["usage"] = cleanUsage
			}
		}
	}
	if rawReceipt, hasReceipt := upDoc["receipt"]; hasReceipt && scrubReceiptFn != nil {
		if scrubbedReceipt := scrubReceiptFn(rawReceipt); scrubbedReceipt != nil {
			env["receipt"] = scrubbedReceipt
		}
	}
	writePartnerV07JSON(w, http.StatusOK, env)
}

func v09CleanIDToken(raw any, required bool) (string, bool, bool) {
	if raw == nil {
		if required {
			return "", false, false
		}
		return "", false, true
	}
	s, ok := raw.(string)
	if !ok {
		return "", true, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return "", true, false
		}
		return "", false, true
	}
	if !v09IDTokenRe.MatchString(s) {
		return "", true, false
	}
	return s, true, true
}

func v09FirstPresent(raw map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, has := raw[k]; has && v != nil {
			if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
				continue
			}
			return v, true
		}
	}
	return nil, false
}

func v09CleanOptionalBool(raw map[string]any, key string) (val bool, present bool, valid bool) {
	v, has := raw[key]
	if !has || v == nil {
		return false, false, true
	}
	b, ok := v.(bool)
	if !ok {
		return false, true, false
	}
	return b, true, true
}

func v09CleanPositiveFloatRange(raw any, minVal, maxVal float64) (float64, bool, bool) {
	if raw == nil {
		return 0, false, true
	}
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < minVal || v > maxVal {
			return 0, true, false
		}
		return v, true, true
	case int:
		f := float64(v)
		if f < minVal || f > maxVal {
			return 0, true, false
		}
		return f, true, true
	case int64:
		f := float64(v)
		if f < minVal || f > maxVal {
			return 0, true, false
		}
		return f, true, true
	default:
		return 0, true, false
	}
}

func v09CleanBlindChoiceOptions(raw any) ([]any, bool) {
	arr, ok := raw.([]any)
	if !ok || len(arr) < 2 || len(arr) > 6 {
		return nil, false
	}
	out := make([]any, 0, len(arr))
	seenIDs := map[string]bool{}
	for idx, entry := range arr {
		switch item := entry.(type) {
		case string:
			label, ok := v08CleanRequiredStr(item, 1, 80)
			if !ok {
				return nil, false
			}
			out = append(out, label)
		case map[string]any:
			var optID string
			if rawID, has := v09FirstPresent(item, "option_id", "id"); has {
				idStr, _, valid := v09CleanIDToken(rawID, true)
				if !valid || strings.EqualFold(idStr, "UNDECIDED") || seenIDs[idStr] {
					return nil, false
				}
				seenIDs[idStr] = true
				optID = idStr
			}
			rawLabel, hasLabel := v09FirstPresent(item, "label_cn", "label", "title_cn")
			if !hasLabel {
				return nil, false
			}
			label, labelOK := v08CleanRequiredStr(rawLabel, 1, 80)
			if !labelOK {
				return nil, false
			}
			cleanOpt := map[string]any{
				"label_cn": label,
			}
			if optID != "" {
				cleanOpt["option_id"] = optID
			}
			if rawNote, hasNote := v09FirstPresent(item, "note_cn", "note"); hasNote {
				note, present, valid := v08CleanOptionalStr(rawNote, 160)
				if !valid {
					return nil, false
				}
				if present {
					cleanOpt["note_cn"] = note
				}
			}
			_ = idx
			out = append(out, cleanOpt)
		default:
			return nil, false
		}
	}
	return out, true
}

func v09CheckCommonPostGuards(w http.ResponseWriter, r *http.Request) (map[string]any, string, bool) {
	var rawReq map[string]any
	if !decodeStrictJSONObject(w, r, 64*1024, &rawReq) {
		v09WritePartnerError(w, http.StatusBadRequest, "BAD_JSON", nil)
		return nil, "", false
	}
	if v09HasBlankOrPaddedTopKey(rawReq) {
		v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
		return nil, "", false
	}
	if v09ExceedsMaxDepth(rawReq, 32, 0) {
		v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
		return nil, "", false
	}
	// 反迎合硬门禁：任意层级夹带 clear_reservations 一律 409。
	if hit := v09ScanKeyRecursive(rawReq, func(lk string) bool { return lk == "clear_reservations" }, 0); hit != "" {
		v09WritePartnerError(w, http.StatusConflict, "SYCOPHANTIC_REASON_ERASURE_FORBIDDEN", nil)
		return nil, "", false
	}
	// 身份 / 凭据 / 暗分 / 反剧透夹带键任意层级一律 400。
	if banned := v09ScanKeyRecursive(rawReq, func(lk string) bool { return v09ForbiddenClientKeys[lk] }, 0); banned != "" {
		v09WritePartnerError(w, http.StatusBadRequest, "FORBIDDEN_CLIENT_KEY", map[string]any{"field": banned})
		return nil, "", false
	}
	act, typeOK := v02ExtractAction(rawReq)
	if !typeOK || act == "" {
		v09WritePartnerError(w, http.StatusBadRequest, "MISSING_ACTION", nil)
		return nil, "", false
	}
	return rawReq, act, true
}

func (d *Desktop) handleV09LivingAgency(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          false,
				"unavailable": true,
				"supported":   false,
				"reason":      v09LivingAgencyUnavailReason,
				"llm_calls":   0,
			})
			return
		}
		upDoc, upCode, upErr := d.phoneGetJSON(v09LivingAgencyUpstreamPath, 5*time.Second)
		v09WriteUpstreamResult(
			w, upDoc, upCode, upErr,
			v09LivingAgencyUnavailReason,
			"living_agency",
			v09LivingAgencySchema,
			scrubPartnerV09LivingAgency,
			v09ScrubLivingAgencyReceipt,
		)
		return

	case http.MethodPost:
		rawReq, act, ok := v09CheckCommonPostGuards(w, r)
		if !ok {
			return
		}
		if !v09LivingAgencyPartnerActions[act] {
			v09WritePartnerError(w, http.StatusForbidden, "FORBIDDEN_PARTNER_ACTION", nil)
			return
		}

		cleanPayload := map[string]any{
			"action":        act,
			"operation_key": mintOpKey("desk-v09-la"),
		}
		if rawRev, hasRev := rawReq["expected_revision"]; hasRev && rawRev != nil {
			rev, valid := v02StrictIntRange(rawRev, 0, 1_000_000_000)
			if !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			cleanPayload["expected_revision"] = rev
		}

		switch act {
		case "open_blind_choice":
			topicCN, topicOK := v08CleanRequiredStr(rawReq["topic_cn"], 2, 120)
			if !topicOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			options, optsOK := v09CleanBlindChoiceOptions(rawReq["options"])
			if !optsOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_OPTIONS", nil)
				return
			}
			cleanPayload["topic_cn"] = topicCN
			cleanPayload["options"] = options

			if promptCN, present, valid := v08CleanOptionalStr(rawReq["prompt_cn"], 240); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["prompt_cn"] = promptCN
			}
			if cid, present, valid := v09CleanIDToken(rawReq["choice_id"], false); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["choice_id"] = cid
			}
			if ctxRef, present, valid := v08CleanOptionalStr(rawReq["context_ref"], 160); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["context_ref"] = ctxRef
			}

		case "partner_submit_blind_choice":
			choiceID, _, cidOK := v09CleanIDToken(rawReq["choice_id"], true)
			if !cidOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			var chosenOpt string
			for _, key := range []string{"selected_choice_id", "partner_choice_id", "option_id"} {
				rawVal, has := rawReq[key]
				if !has || rawVal == nil {
					continue
				}
				tok, present, valid := v09CleanIDToken(rawVal, false)
				if !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_OPTION_ID", nil)
					return
				}
				if !present {
					continue
				}
				if chosenOpt != "" && chosenOpt != tok {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_OPTION_ID", nil)
					return
				}
				chosenOpt = tok
			}
			if chosenOpt == "" {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_OPTION_ID", nil)
				return
			}
			cleanPayload["choice_id"] = choiceID
			cleanPayload["selected_choice_id"] = chosenOpt

			if rawReason, has := v09FirstPresent(rawReq, "partner_reason_cn", "reason_cn"); has {
				reasonCN, present, valid := v08CleanOptionalStr(rawReason, 240)
				if !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				if present {
					cleanPayload["partner_reason_cn"] = reasonCN
				}
			}

		case "partner_discuss_blind_choice":
			choiceID, _, cidOK := v09CleanIDToken(rawReq["choice_id"], true)
			if !cidOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			rawMsg, hasMsg := v09FirstPresent(rawReq, "message_cn", "note_cn", "argument_cn")
			if !hasMsg {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			msgCN, msgOK := v08CleanRequiredStr(rawMsg, 2, 300)
			if !msgOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			cleanPayload["choice_id"] = choiceID
			cleanPayload["message_cn"] = msgCN

			if evRef, present, valid := v08CleanOptionalStr(rawReq["evidence_ref"], 160); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["evidence_ref"] = evRef
			}
			if insists, present, valid := v09CleanOptionalBool(rawReq, "insists_on_partner_choice"); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["insists_on_partner_choice"] = insists
			}

		case "partner_persuade_stance":
			for _, pressureKey := range []string{"tone_pressure", "demand_agree", "promote_to_formed"} {
				flag, present, valid := v09CleanOptionalBool(rawReq, pressureKey)
				if !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				if present && flag {
					v09WritePartnerError(w, http.StatusConflict, "COERCION_NOT_PERSUASION", nil)
					return
				}
			}
			stanceID, _, sidOK := v09CleanIDToken(rawReq["stance_id"], true)
			if !sidOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			rawArg, hasArg := v09FirstPresent(rawReq, "partner_argument_cn", "argument_cn")
			if !hasArg {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			argCN, argOK := v08CleanRequiredStr(rawArg, 2, 300)
			if !argOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			cleanPayload["stance_id"] = stanceID
			cleanPayload["partner_argument_cn"] = argCN

			if evRef, present, valid := v08CleanOptionalStr(rawReq["evidence_ref"], 160); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["evidence_ref"] = evRef
			}

		case "register_unformed_topic":
			topicCN, topicOK := v08CleanRequiredStr(rawReq["topic_cn"], 2, 120)
			if !topicOK {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			cleanPayload["topic_cn"] = topicCN
			if sid, present, valid := v09CleanIDToken(rawReq["stance_id"], false); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["stance_id"] = sid
			}
			if tkey, present, valid := v09CleanIDToken(rawReq["topic_key"], false); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["topic_key"] = tkey
			}
			if promptCN, present, valid := v08CleanOptionalStr(rawReq["prompt_cn"], 240); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["prompt_cn"] = promptCN
			}
			if sumCN, present, valid := v08CleanOptionalStr(rawReq["stance_summary_cn"], 200); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["stance_summary_cn"] = sumCN
			}
			if _, present, valid := v09CleanOptionalBool(rawReq, "shared_with_partner"); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["shared_with_partner"] = true
			}
		}

		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          false,
				"unavailable": true,
				"supported":   false,
				"reason":      v09LivingAgencyUnavailReason,
				"llm_calls":   0,
			})
			return
		}
		upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON(v09LivingAgencyUpstreamPath, cleanPayload, 5*time.Second)
		v09WriteUpstreamResult(
			w, upDoc, upCode, upErr,
			v09LivingAgencyUnavailReason,
			"living_agency",
			v09LivingAgencySchema,
			scrubPartnerV09LivingAgency,
			v09ScrubLivingAgencyReceipt,
		)
		return

	default:
		v09WritePartnerError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", nil)
	}
}

func v09ScrubWorldCommitmentsReceipt(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil || v08IsPrivateEntry(m) {
		return nil
	}
	cleaned, _ := v09StripSensitiveKeysDeep(m, 0).(map[string]any)
	if cleaned == nil {
		return nil
	}
	if rawUsage, hasUsage := cleaned["usage"]; hasUsage {
		if cleanUsage := v09ScrubTokenUsage(rawUsage); cleanUsage != nil {
			cleaned["usage"] = cleanUsage
		} else {
			delete(cleaned, "usage")
		}
	}
	if scrubbedStrs, ok := v09ScrubSecretsInValue(cleaned, 0).(map[string]any); ok && scrubbedStrs != nil {
		cleaned = scrubbedStrs
	}
	return scrubPartnerMapDeep(cleaned)
}

func (d *Desktop) handleV09WorldCommitments(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          false,
				"unavailable": true,
				"supported":   false,
				"reason":      v09WorldCommitmentsUnavailReason,
				"llm_calls":   0,
			})
			return
		}
		upDoc, upCode, upErr := d.phoneGetJSON(v09WorldCommitmentsUpstreamPath, v09DefaultProxyTimeout)
		v09WriteUpstreamResult(
			w, upDoc, upCode, upErr,
			v09WorldCommitmentsUnavailReason,
			"world_commitments",
			v09WorldCommitmentsSchema,
			scrubPartnerV09WorldCommitments,
			v09ScrubWorldCommitmentsReceipt,
		)
		return

	case http.MethodPost:
		rawReq, act, ok := v09CheckCommonPostGuards(w, r)
		if !ok {
			return
		}
		if !v09WorldCommitmentsPartnerActions[act] {
			v09WritePartnerError(w, http.StatusForbidden, "FORBIDDEN_PARTNER_ACTION", nil)
			return
		}

		cleanPayload := map[string]any{
			"action":        act,
			"operation_key": mintOpKey("desk-v09-wc"),
		}
		postTimeout := v09DefaultProxyTimeout
		allowLLMRelay := false

		switch act {
		case "place_partner_reservation":
			rawTitle, hasTitle := v09FirstPresent(rawReq, "title_cn", "item_name_cn", "title")
			if !hasTitle {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			titleCN, titleOK := v08CleanRequiredStr(rawTitle, 1, 120)
			if !titleOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			cleanPayload["title_cn"] = titleCN

			for key, maxRunes := range map[string]int{
				"venue_id":      64,
				"npc_id":        64,
				"item_id":       128,
				"source_ref":    128,
				"hold_until_at": 48,
			} {
				if val, present, valid := v08CleanOptionalStr(rawReq[key], maxRunes); !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				} else if present {
					cleanPayload[key] = val
				}
			}
			if cid, present, valid := v09CleanIDToken(rawReq["commitment_id"], false); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["commitment_id"] = cid
			}
			if rawArr, has := v09FirstPresent(rawReq, "arrival_due_at", "due_at"); has {
				if val, present, valid := v08CleanOptionalStr(rawArr, 48); !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				} else if present {
					cleanPayload["arrival_due_at"] = val
				}
			}
			if rawH, has := rawReq["arrival_in_hours"]; has && rawH != nil {
				hours, present, valid := v09CleanPositiveFloatRange(rawH, 0.01, 720)
				if !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				if present {
					cleanPayload["arrival_in_hours"] = hours
				}
			}
			if rawHold, has := rawReq["hold_hours"]; has && rawHold != nil {
				holdH, valid := v02StrictIntRange(rawHold, 1, 720)
				if !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				cleanPayload["hold_hours"] = holdH
			}
			if ws, present, valid := v09CleanOptionalBool(rawReq, "weather_sensitive"); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["weather_sensitive"] = ws
			}
			if rawW, has := v09FirstPresent(rawReq, "current_weather", "weather"); has {
				if val, present, valid := v08CleanOptionalStr(rawW, 40); !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				} else if present {
					cleanPayload["current_weather"] = val
				}
			}
			if rawSpec, has := rawReq["catalog_item_spec"]; has && rawSpec != nil {
				specMap, isMap := rawSpec.(map[string]any)
				if !isMap {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				cleanPayload["catalog_item_spec"] = specMap
			}

		case "propose_shared_appointment":
			rawTitle, hasTitle := v09FirstPresent(rawReq, "title_cn", "title")
			if !hasTitle {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			titleCN, titleOK := v08CleanRequiredStr(rawTitle, 1, 120)
			if !titleOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			rawStart, hasStart := v09FirstPresent(rawReq, "window_start_at", "start_at")
			if !hasStart {
				v09WritePartnerError(w, http.StatusBadRequest, "MISSING_REQUIRED_FIELDS", nil)
				return
			}
			startAt, startOK := v08CleanRequiredStr(rawStart, 8, 48)
			if !startOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			}
			cleanPayload["title_cn"] = titleCN
			cleanPayload["window_start_at"] = startAt

			if rawEnd, hasEnd := v09FirstPresent(rawReq, "window_end_at", "end_at"); hasEnd {
				if val, present, valid := v08CleanOptionalStr(rawEnd, 48); !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				} else if present {
					cleanPayload["window_end_at"] = val
				}
			}
			for key, maxRunes := range map[string]int{
				"venue_id":                 64,
				"npc_id":                   64,
				"source_ref":               128,
				"indoor_fallback_venue_id": 64,
			} {
				if val, present, valid := v08CleanOptionalStr(rawReq[key], maxRunes); !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				} else if present {
					cleanPayload[key] = val
				}
			}
			if cid, present, valid := v09CleanIDToken(rawReq["commitment_id"], false); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["commitment_id"] = cid
			}
			if ws, present, valid := v09CleanOptionalBool(rawReq, "weather_sensitive"); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["weather_sensitive"] = ws
			}
			if rawW, has := v09FirstPresent(rawReq, "current_weather", "weather"); has {
				if val, present, valid := v08CleanOptionalStr(rawW, 40); !valid {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				} else if present {
					cleanPayload["current_weather"] = val
				}
			}

		case "operator_generate_shop_arrivals":
			storeID, storeOK := v08CleanRequiredStr(rawReq["store_id"], 1, 64)
			if !storeOK {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_STORE_ID", nil)
				return
			}
			cleanPayload["store_id"] = storeID

			genMode := "offline"
			if rawMode, hasMode := rawReq["generation_mode"]; hasMode && rawMode != nil {
				modeStr, isStr := rawMode.(string)
				if !isStr || modeStr != strings.TrimSpace(modeStr) || (modeStr != "offline" && modeStr != "llm") {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_GENERATION_MODE", nil)
					return
				}
				genMode = modeStr
			}
			cleanPayload["generation_mode"] = genMode
			if genMode == "llm" {
				postTimeout = v09WorldCommitmentsLLMTimeout
				allowLLMRelay = true
			}

			if trig, present, valid := v08CleanOptionalStr(rawReq["trigger_reason"], 64); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["trigger_reason"] = trig
			} else {
				cleanPayload["trigger_reason"] = "OPERATOR_RESTOCK"
			}
			if bypass, present, valid := v09CleanOptionalBool(rawReq, "force_cooldown_bypass"); !valid {
				v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
				return
			} else if present {
				cleanPayload["force_cooldown_bypass"] = bypass
			}
			if rawCtx, hasCtx := rawReq["world_context"]; hasCtx && rawCtx != nil {
				ctxMap, isMap := rawCtx.(map[string]any)
				if !isMap {
					v09WritePartnerError(w, http.StatusBadRequest, "INVALID_FIELDS", nil)
					return
				}
				// 反剧透白名单重建：仅透传公开世界上下文键，任何未知键直接拒绝。
				cleanCtx := make(map[string]any, len(ctxMap))
				for k, v := range ctxMap {
					lk := strings.ToLower(strings.TrimSpace(k))
					if !v09PublicWorldContextKeys[lk] {
						v09WritePartnerError(w, http.StatusBadRequest, "FORBIDDEN_CLIENT_KEY", map[string]any{"field": lk})
						return
					}
					cleanCtx[lk] = v
				}
				cleanPayload["world_context"] = cleanCtx
			}
		}

		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          false,
				"unavailable": true,
				"supported":   false,
				"reason":      v09WorldCommitmentsUnavailReason,
				"llm_calls":   0,
			})
			return
		}
		upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON(v09WorldCommitmentsUpstreamPath, cleanPayload, postTimeout)
		v09WriteUpstreamResultWithOptions(
			w, upDoc, upCode, upErr,
			v09WorldCommitmentsUnavailReason,
			"world_commitments",
			v09WorldCommitmentsSchema,
			scrubPartnerV09WorldCommitments,
			v09ScrubWorldCommitmentsReceipt,
			allowLLMRelay,
		)
		return

	default:
		v09WritePartnerError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", nil)
	}
}
