package main

// v08_living_traces.go：0.8 通用物件、房间动态贴纸、顺手小套路与屋里物质空间的伴侣零凭据代理
//   /api/v08/living-traces  ->  /api/phone/v08/living-traces
//
// 安全铁律：
//   - GET 零主体 capability 凭据头转发；上游离线或路由级 404 时优雅返回 200 unavailable:true；
//   - POST 严格使用 decodeStrictJSONObject 解析，只放行 6 个伴侣动作：
//     leave_partner_trace / clear_partner_trace / partner_bring_item /
//     partner_move_shared_object / partner_propose_use / preview_placement，
//     并拒绝任何夹带 author_side / visibility / uid / by / actor / subject / capability 的请求；
//   - 转发前从零重建干净请求体，绝不让伴侣端动作冒充主体动作或偷塞未公开可见性；
//   - 业务级 404 / 409 携带具体 reason_code 时如实透传 {ok:false, reason, reason_code}；
//   - GET / POST 输出统一经 scrubPartnerV08LivingTraces 深度脱敏：整条删除未公开贴纸、套路、铭文，
//     并对 data.matter_space 追加隐私剥离（私人抽屉整区不展示、角色脑内记忆延迟字段强制剥离）。

import (
	"math"
	"net/http"
	"strings"
	"time"
)

const v08LivingTracesUnavailReason = "房间动态痕迹模块暂未连接"

// v08LivingTracesForbiddenFields 是伴侣端绝对不允许夹带的主体身份 / 可见性字段。
var v08LivingTracesForbiddenFields = []string{
	"author_side", "visibility", "uid", "by", "actor", "subject", "capability", "capability_token",
}

// v08IsPrivateEntry 判断一条贴纸 / 套路 / 铭文 / 搭配是否为未公开条目。
func v08IsPrivateEntry(m map[string]any) bool {
	if m == nil {
		return false
	}
	if privOnly, _ := m["private_only"].(bool); privOnly {
		return true
	}
	if isPriv, _ := m["is_private"].(bool); isPriv {
		return true
	}
	if priv, _ := m["private"].(bool); priv {
		return true
	}
	if vis, ok := m["visibility"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(vis)) {
		case "private", "subject_only", "owner_only", "solo_only", "hidden", "unshared", "partner_hidden":
			return true
		}
	}
	if shared, has := m["shared"].(bool); has && !shared {
		return true
	}
	if shared, has := m["shared_with_partner"].(bool); has && !shared {
		return true
	}
	if pub, has := m["public"].(bool); has && !pub {
		return true
	}
	return false
}

// v08FilterPrivateDeepDepth 递归删除任何未公开条目与 hidden_* / private_* / unshared_* 计数键。
func v08FilterPrivateDeepDepth(v any, depth int) any {
	if v == nil || depth > 64 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, sub := range val {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "hidden_count" || lk == "private_count" || lk == "unshared_count" ||
				strings.HasPrefix(lk, "hidden_") || strings.HasPrefix(lk, "unshared_") {
				continue
			}
			if subMap, isMap := sub.(map[string]any); isMap && v08IsPrivateEntry(subMap) {
				continue
			}
			out[k] = v08FilterPrivateDeepDepth(sub, depth+1)
		}
		return out
	case []any:
		out := make([]any, 0, len(val))
		for _, elem := range val {
			if elemMap, isMap := elem.(map[string]any); isMap && v08IsPrivateEntry(elemMap) {
				continue
			}
			out = append(out, v08FilterPrivateDeepDepth(elem, depth+1))
		}
		return out
	default:
		return v
	}
}

// v08MatterStringField 读取并修剪 map 中的字符串字段。
func v08MatterStringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// v08MatterIDLooksPrivate 判断一个 id / 区域名是否指向主体的私人物品或私人抽屉。
func v08MatterIDLooksPrivate(id string) bool {
	lid := strings.ToLower(strings.TrimSpace(id))
	if lid == "" {
		return false
	}
	return lid == "subject_private_drawer" || strings.Contains(lid, "private") || strings.Contains(lid, "hidden")
}

// v08MatterRefsPrivateDrawer 判断一条区域 / 物件 / 动作是否直接引用了私人抽屉或私密 id。
func v08MatterRefsPrivateDrawer(m map[string]any) bool {
	if m == nil {
		return false
	}
	for _, key := range []string{
		"zone_id", "parent_id", "target_parent_id", "target_id", "object_id",
		"home_parent_id", "container_object_id", "proposed_for_object_id",
	} {
		if v08MatterIDLooksPrivate(v08MatterStringField(m, key)) {
			return true
		}
	}
	for _, key := range []string{"object_ids", "source_object_ids", "children_ids", "objects"} {
		if arr, ok := m[key].([]any); ok {
			for _, elem := range arr {
				if s, isStr := elem.(string); isStr && v08MatterIDLooksPrivate(s) {
					return true
				}
			}
		}
	}
	return false
}

// v08MatterContainsPrivateRef 递归扫描任意值中的私密引用字符串（用于 recent_acts 之类的
// 嵌套结构，确保私人抽屉里的动作文本 / 步骤不会从任何角落漏出）。
func v08MatterContainsPrivateRef(v any, depth int) bool {
	if v == nil || depth > 48 {
		return false
	}
	switch val := v.(type) {
	case string:
		return v08MatterIDLooksPrivate(val)
	case map[string]any:
		for _, sub := range val {
			if v08MatterContainsPrivateRef(sub, depth+1) {
				return true
			}
		}
	case []any:
		for _, elem := range val {
			if v08MatterContainsPrivateRef(elem, depth+1) {
				return true
			}
		}
	}
	return false
}

// v08MatterHiddenRefs 收集原始 matter_space 中所有私人区域 / 物件的 id，
// 供 recent_acts 逐条剔除“引用了私人抽屉或私密物件”的动作（深度过滤前的原文）。
func v08MatterHiddenRefs(v any) map[string]bool {
	hidden := map[string]bool{"subject_private_drawer": true}
	ms, ok := v.(map[string]any)
	if !ok {
		return hidden
	}
	noteHidden := func(m map[string]any, idKey string) {
		if m == nil {
			return
		}
		if v08MatterRefsPrivateDrawer(m) || v08IsPrivateEntry(m) || v08MatterIDLooksPrivate(v08MatterStringField(m, idKey)) {
			if id := strings.ToLower(v08MatterStringField(m, idKey)); id != "" {
				hidden[id] = true
			}
		}
	}
	if zones, ok := ms["zones"].([]any); ok {
		for _, item := range zones {
			zm, isMap := item.(map[string]any)
			if !isMap {
				continue
			}
			noteHidden(zm, "zone_id")
		}
	}
	if objects, ok := ms["objects"].([]any); ok {
		for _, item := range objects {
			om, isMap := item.(map[string]any)
			if !isMap {
				continue
			}
			noteHidden(om, "object_id")
		}
	}
	return hidden
}

// v08MatterContainsHiddenRef 递归判断任意值是否引用了已被隐私剥离的 id。
func v08MatterContainsHiddenRef(v any, hidden map[string]bool, depth int) bool {
	if v == nil || depth > 48 {
		return false
	}
	switch val := v.(type) {
	case string:
		s := strings.ToLower(strings.TrimSpace(val))
		return s != "" && (hidden[s] || v08MatterIDLooksPrivate(s))
	case map[string]any:
		for _, sub := range val {
			if v08MatterContainsHiddenRef(sub, hidden, depth+1) {
				return true
			}
		}
	case []any:
		for _, elem := range val {
			if v08MatterContainsHiddenRef(elem, hidden, depth+1) {
				return true
			}
		}
	}
	return false
}

// v08MatterRefersHidden 判断一个 id 是否指向已被隐私剥离的私密对象。
func v08MatterRefersHidden(id string, hidden map[string]bool) bool {
	lid := strings.ToLower(strings.TrimSpace(id))
	if lid == "" {
		return false
	}
	if hidden != nil && hidden[lid] {
		return true
	}
	return v08MatterIDLooksPrivate(lid)
}

// v08ScrubObjectCraftFields 清洗共享物件上新增的拼装 / 贴合 / 修补 / 誊写相关字段：
//   - material_units 仅保留 1..24 的整数，其它类型 / 越界值一律删除；
//   - assembly_role / fit_status / wear_state 仅保留白名单内的干净小写枚举；
//   - assembled_into_id / assembled_parts_ids 去掉任何指向私密对象的引用；
//   - patch_note_cn 只留可选短字符串（最多 120 字）；
//   - transcribed_source 只重建安全字段，绝不带出 draft_body / private_* 等任何额外键。
func v08ScrubObjectCraftFields(om map[string]any, hidden map[string]bool) {
	if om == nil {
		return
	}
	if n, ok := v08PreviewInt(om["material_units"]); ok && n >= 1 && n <= 24 {
		om["material_units"] = n
	} else {
		delete(om, "material_units")
	}
	for key, allowed := range map[string]map[string]bool{
		"assembly_role": v08MatterAssemblyRoles,
		"fit_status":    v08MatterFitStates,
		"wear_state":    v08MatterWearStates,
	} {
		if s := strings.ToLower(v08MatterStringField(om, key)); s != "" && allowed[s] {
			om[key] = s
		} else {
			delete(om, key)
		}
	}
	if id := v08MatterStringField(om, "assembled_into_id"); id != "" && !v08MatterRefersHidden(id, hidden) {
		om["assembled_into_id"] = truncateRunes(id, 96)
	} else {
		delete(om, "assembled_into_id")
	}
	if arr, ok := om["assembled_parts_ids"].([]any); ok {
		parts := make([]any, 0, len(arr))
		for _, elem := range arr {
			s, isStr := elem.(string)
			if !isStr {
				continue
			}
			s = strings.TrimSpace(s)
			if s == "" || v08MatterRefersHidden(s, hidden) {
				continue
			}
			parts = append(parts, truncateRunes(s, 96))
		}
		if len(parts) > 0 {
			om["assembled_parts_ids"] = parts
		} else {
			delete(om, "assembled_parts_ids")
		}
	} else {
		delete(om, "assembled_parts_ids")
	}
	if note, present, valid := v08CleanOptionalStr(om["patch_note_cn"], 120); present && valid {
		om["patch_note_cn"] = note
	} else {
		delete(om, "patch_note_cn")
	}
	if src, ok := om["transcribed_source"].(map[string]any); ok {
		clean := make(map[string]any, 4)
		if v := v08MatterStringField(src, "version_id"); v != "" {
			clean["version_id"] = truncateRunes(v, 64)
		}
		if v := v08MatterStringField(src, "snapshot_excerpt_cn"); v != "" {
			clean["snapshot_excerpt_cn"] = truncateRunes(v, 120)
		}
		if v := v08MatterStringField(src, "transcribed_at"); v != "" {
			clean["transcribed_at"] = truncateRunes(v, 40)
		}
		if v := v08MatterStringField(src, "artifact_id"); v != "" && !v08MatterIDLooksPrivate(v) {
			clean["artifact_id"] = truncateRunes(v, 80)
		}
		if len(clean) > 0 {
			om["transcribed_source"] = clean
		} else {
			delete(om, "transcribed_source")
		}
	} else {
		delete(om, "transcribed_source")
	}
}

// v08MatterCleanLoanToken 把借还信息里的 id / 来源归一成干净的小写 token：
// 只允许小写字母、数字、下划线与连字符，超长或含其它字符一律视为非法。
func v08MatterCleanLoanToken(s string, maxRunes int) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len([]rune(s)) > maxRunes {
		return ""
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return ""
	}
	return s
}

// v08MatterLooksLikeLoanPath 判断借还信息里的字符串是否像原始文件路径 / URI，
// 伴侣端绝不透出任何本地路径、盘符、协议前缀或家目录引用。
func v08MatterLooksLikeLoanPath(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if strings.ContainsAny(s, "/\\") || strings.Contains(s, "://") {
		return true
	}
	if strings.HasPrefix(s, "~") || strings.HasPrefix(s, ".") {
		return true
	}
	low := strings.ToLower(s)
	for _, marker := range []string{"c:", "%appdata%", "%userprofile%", "file:", `\\?\`} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

// v08ScrubObjectLoanMeta 清洗共享物件上的借还信息（借来的书 / 伞等）：
//   - 从零重建白名单字段：source_ring / lender_label_cn / return_target_id /
//     due_at / loan_status / ownership_preserved / shopkeeper_received；
//   - 任何额外键（owner_uid、身份键、原始路径、正文草稿等）一律不带出；
//   - 指向私密对象 / 私人抽屉的 return_target_id 直接丢弃；
//   - 其余字段类型不符、空值、疑似文件路径或非法枚举值一律删除。
func v08ScrubObjectLoanMeta(om map[string]any, hidden map[string]bool) {
	if om == nil {
		return
	}
	src, ok := om["loan_meta"].(map[string]any)
	if !ok || src == nil {
		delete(om, "loan_meta")
		return
	}
	clean := make(map[string]any, 7)
	if v := v08MatterCleanLoanToken(v08MatterStringField(src, "source_ring"), 32); v != "" {
		clean["source_ring"] = v
	}
	if v := v08MatterStringField(src, "lender_label_cn"); v != "" &&
		!v08MatterLooksLikeLoanPath(v) && !v08MatterIDLooksPrivate(v) {
		clean["lender_label_cn"] = truncateRunes(v, 40)
	}
	if v := v08MatterStringField(src, "return_target_id"); v != "" &&
		!v08MatterLooksLikeLoanPath(v) && !v08MatterRefersHidden(v, hidden) {
		if token := v08MatterCleanLoanToken(v, 96); token != "" {
			clean["return_target_id"] = token
		}
	}
	if v := v08MatterStringField(src, "due_at"); v != "" && !v08MatterLooksLikeLoanPath(v) {
		clean["due_at"] = truncateRunes(v, 40)
	}
	if v := strings.ToLower(v08MatterStringField(src, "loan_status")); v != "" && v08MatterLoanStatuses[v] {
		clean["loan_status"] = v
	}
	if b, isBool := src["ownership_preserved"].(bool); isBool {
		clean["ownership_preserved"] = b
	}
	if b, isBool := src["shopkeeper_received"].(bool); isBool {
		clean["shopkeeper_received"] = b
	}
	if len(clean) > 0 {
		om["loan_meta"] = clean
	} else {
		delete(om, "loan_meta")
	}
}

// v08ScrubFamiliarAbsenceCues 只保留「熟悉空位」提示里明确 witnessed_empty 且零责备的条目：
// 丢弃任何引用私密区域 / 物件的记录，并从零重建为 safe 字段
// {label_cn, expected_zone_id, cue_cn, epistemic_state, zero_blame}。
func v08ScrubFamiliarAbsenceCues(v any, hidden map[string]bool) []any {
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
		if strings.ToLower(v08MatterStringField(m, "epistemic_state")) != "witnessed_empty" {
			continue
		}
		if zeroBlame, has := m["zero_blame"].(bool); !has || !zeroBlame {
			continue
		}
		if v08IsPrivateEntry(m) || v08MatterContainsHiddenRef(m, hidden, 0) || v08MatterRefsPrivateDrawer(m) {
			continue
		}
		clean := map[string]any{
			"epistemic_state": "witnessed_empty",
			"zero_blame":      true,
		}
		if s := v08MatterStringField(m, "label_cn"); s != "" {
			clean["label_cn"] = truncateRunes(s, 80)
		}
		if s := v08MatterStringField(m, "expected_zone_id"); s != "" && !v08MatterRefersHidden(s, hidden) {
			clean["expected_zone_id"] = truncateRunes(s, 96)
		}
		if s := v08MatterStringField(m, "cue_cn"); s != "" {
			clean["cue_cn"] = truncateRunes(s, 120)
		}
		kept = append(kept, clean)
	}
	return kept
}

// v08ScrubWorkspaceScaffolds 只保留「顺手工作台」提示的干净字段：
// 丢弃引用私密表面 / 区域的条目，并从零重建为 {zone_id, ready_domain, startup_ease, summary_cn}。
func v08ScrubWorkspaceScaffolds(v any, hidden map[string]bool) []any {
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
		if v08IsPrivateEntry(m) || v08MatterRefsPrivateDrawer(m) {
			continue
		}
		zoneID := v08MatterStringField(m, "zone_id")
		if zoneID != "" && v08MatterRefersHidden(zoneID, hidden) {
			continue
		}
		clean := make(map[string]any, 4)
		if zoneID != "" {
			clean["zone_id"] = truncateRunes(zoneID, 96)
		}
		if s := v08MatterStringField(m, "ready_domain"); s != "" {
			clean["ready_domain"] = truncateRunes(s, 40)
		}
		if s := v08MatterStringField(m, "startup_ease"); s != "" {
			clean["startup_ease"] = truncateRunes(s, 32)
		}
		if s := v08MatterStringField(m, "summary_cn"); s != "" {
			clean["summary_cn"] = truncateRunes(s, 120)
		}
		if len(clean) > 0 {
			kept = append(kept, clean)
		}
	}
	return kept
}

// v08ScrubZoneNicknames 对 matter_space.zone_nicknames 做硬纵深脱敏：
//   - 只保留明确 shared_with_partner=true 且不是私人条目的角落小名；
//   - 每条从零重建为 {zone_id, nickname_cn, shared_with_partner}，其它键（私有备注、
//     未分享总数、身份字段等）一律不带出；
//   - 引用私人抽屉 / 私密 id 的条目整条剔除，绝不留任何未分享称呼的计数；
//   - 最终没有任何可公开共享的小名时返回 nil，由调用方整键删除。
func v08ScrubZoneNicknames(raw any, hidden map[string]bool) map[string]any {
	in, ok := raw.(map[string]any)
	if !ok || in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, val := range in {
		entry, isMap := val.(map[string]any)
		if !isMap || entry == nil {
			continue
		}
		// 硬纵深：必须显式声明共享，缺省 / false 一律视为私人称呼整条剔除。
		shared, hasShared := entry["shared_with_partner"].(bool)
		if !hasShared || !shared {
			continue
		}
		if v08IsPrivateEntry(entry) || v08MatterRefsPrivateDrawer(entry) {
			continue
		}
		zoneID := v08MatterStringField(entry, "zone_id")
		if zoneID == "" {
			zoneID = strings.TrimSpace(key)
		}
		if zoneID == "" || v08MatterRefersHidden(zoneID, hidden) || v08MatterIDLooksPrivate(zoneID) {
			continue
		}
		nickname := v08MatterStringField(entry, "nickname_cn")
		if nickname == "" || v08MatterIDLooksPrivate(nickname) {
			continue
		}
		out[zoneID] = map[string]any{
			"zone_id":             truncateRunes(zoneID, 96),
			"nickname_cn":         truncateRunes(nickname, 80),
			"shared_with_partner": true,
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// v08ScrubObjectTeaBookmarkFields 清洗共享物件上的热饮等待与诚实书签字段：
//   - scalding_until_iso 只保留可解析的 RFC3339 字符串（是否过期交给前端按真实时间判断）；
//   - scalding_wait_minutes 只保留 1..240 的整数；
//   - bookmark_page 只保留 1..2000 的整数，revisit_offset 只保留 -2000..2000 的整数；
//   - 物件被 sealed / read_withheld / anchor_page_withheld 标记时，书签页码与回翻偏移一律剥掉；
//   - 绝不伪造任何 "understood" 之类的理解状态，也绝不透传额外键。
func v08ScrubObjectTeaBookmarkFields(om map[string]any, hidden map[string]bool) {
	if om == nil {
		return
	}
	sealed := false
	for _, key := range []string{"sealed", "read_withheld", "anchor_page_withheld"} {
		if b, isBool := om[key].(bool); isBool && b {
			sealed = true
		}
	}
	if s := v08MatterStringField(om, "scalding_until_iso"); s != "" &&
		!v08MatterLooksLikeLoanPath(s) && !v08MatterIDLooksPrivate(s) {
		if _, err := time.Parse(time.RFC3339, s); err == nil {
			om["scalding_until_iso"] = truncateRunes(s, 40)
		} else {
			delete(om, "scalding_until_iso")
		}
	} else {
		delete(om, "scalding_until_iso")
	}
	if n, ok := v08PreviewInt(om["scalding_wait_minutes"]); ok && n >= 1 && n <= 240 {
		om["scalding_wait_minutes"] = n
	} else {
		delete(om, "scalding_wait_minutes")
	}
	if sealed {
		delete(om, "bookmark_page")
		delete(om, "revisit_offset")
		return
	}
	if page, ok := v08PreviewInt(om["bookmark_page"]); ok && page >= 1 && page <= 2000 {
		om["bookmark_page"] = page
	} else {
		delete(om, "bookmark_page")
	}
	if off, ok := v08PreviewInt(om["revisit_offset"]); ok && off >= -2000 && off <= 2000 {
		om["revisit_offset"] = off
	} else {
		delete(om, "revisit_offset")
	}
}

// v08StagingCornerZoneID 是唯一会被投影成“顺手暂放角”胶囊的分区 id。
const v08StagingCornerZoneID = "home_staging_corner"

// v08StagingCornerPrivateWords 是物件名里绝不允许出现在暂放角胶囊上的字眼。
// 暂放角只是一个平实的物理角落，不是待办清单，更不是私人物品的计数窗口。
var v08StagingCornerPrivateWords = []string{
	"private", "secret", "hidden", "私密", "私人", "隐私", "秘密", "日记", "隐藏", "抽屉",
}

// v08StagingCornerLabelBlocked 判断一条物件名是否因含私人词 / 被屏蔽名而不该出头。
func v08StagingCornerLabelBlocked(label string, hidden map[string]bool) bool {
	lower := strings.ToLower(strings.TrimSpace(label))
	if lower == "" {
		return true
	}
	if hidden != nil && hidden[lower] {
		return true
	}
	if v08MatterIDLooksPrivate(lower) {
		return true
	}
	for _, word := range v08StagingCornerPrivateWords {
		if strings.Contains(lower, strings.ToLower(word)) {
			return true
		}
	}
	return false
}

// v08ScrubStagingCorner 对 matter_space.staging_corner 做白名单重建：
//   - zone_id 只认 home_staging_corner，其它任何区域整条丢弃；
//   - 只保留 label_cn / capacity_slots(1..12) / occupied_slots(>=0) / free_slots /
//     is_full / item_labels_cn(最多 8 条) / note_cn(最多 60 字)；
//   - obligation_debt 永远固定为 0、messy_guilt 永远固定为 false——顺手暂放角零打卡债、
//     零愧疚，任何上游混入的评分 / 私有键 / item_ids 一律剥掉；
//   - item_labels_cn 剔除任何含私人词、被屏蔽名或私密 id 的条目；
//   - 占位数绝不越过容量上限，避免伪造“满了”的压力。
func v08ScrubStagingCorner(raw any, hidden map[string]bool) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	if strings.ToLower(strings.TrimSpace(v08MatterStringField(m, "zone_id"))) != v08StagingCornerZoneID {
		return nil
	}
	// 带任何私人标记的暂放角整条不留：私人角落绝不出头，也不留计数。
	if v08IsPrivateEntry(m) {
		return nil
	}
	out := map[string]any{"zone_id": v08StagingCornerZoneID}
	if s := v08MatterStringField(m, "label_cn"); s != "" {
		out["label_cn"] = truncateRunes(s, 24)
	}
	capacity := 0
	if n, ok := v08PreviewInt(m["capacity_slots"]); ok && n >= 1 && n <= 12 {
		capacity = n
		out["capacity_slots"] = n
	}
	occupied := 0
	if n, ok := v08PreviewInt(m["occupied_slots"]); ok && n >= 0 && n <= 96 {
		occupied = n
	}
	if capacity > 0 && occupied > capacity {
		occupied = capacity
	}
	out["occupied_slots"] = occupied
	if capacity > 0 {
		free := capacity - occupied
		if free < 0 {
			free = 0
		}
		out["free_slots"] = free
		out["is_full"] = occupied >= capacity
	} else {
		if free, ok := v08PreviewInt(m["free_slots"]); ok && free >= 0 && free <= 96 {
			out["free_slots"] = free
		}
		if full, isBool := m["is_full"].(bool); isBool {
			out["is_full"] = full
		}
	}
	// 零打卡债、零愧疚：无论上游写什么，都只吐固定零值。
	out["obligation_debt"] = 0
	out["messy_guilt"] = false
	if arr, isArr := m["item_labels_cn"].([]any); isArr {
		labels := make([]any, 0, 8)
		for _, item := range arr {
			label, isStr := item.(string)
			if !isStr || v08StagingCornerLabelBlocked(label, hidden) {
				continue
			}
			labels = append(labels, truncateRunes(label, 24))
			if len(labels) >= 8 {
				break
			}
		}
		if len(labels) > 0 {
			out["item_labels_cn"] = labels
		}
	}
	if s := v08MatterStringField(m, "note_cn"); s != "" {
		out["note_cn"] = truncateRunes(s, 60)
	}
	return out
}

// v08DeriveStagingCorner 在上游只给 zones / objects 时，用已经清洗后的可见集合
// 重建暂放角投影。它绝不复用原始 zone occupancy（那会把私人件的数量侧漏出来），
// 只数保留下来的物件，再统一交给 v08ScrubStagingCorner 走白名单。
func v08DeriveStagingCorner(rawZones, rawObjects any) map[string]any {
	zones, _ := rawZones.([]any)
	var zoneRow map[string]any
	for _, item := range zones {
		zm, isMap := item.(map[string]any)
		if !isMap || zm == nil {
			continue
		}
		if strings.ToLower(strings.TrimSpace(v08MatterStringField(zm, "zone_id"))) == v08StagingCornerZoneID {
			zoneRow = zm
			break
		}
	}
	if zoneRow == nil {
		return nil
	}
	raw := map[string]any{"zone_id": v08StagingCornerZoneID}
	if s := v08MatterStringField(zoneRow, "label_cn"); s != "" {
		raw["label_cn"] = s
	}
	if n, ok := v08PreviewInt(zoneRow["capacity_slots"]); ok {
		raw["capacity_slots"] = n
	}
	occupied := 0
	labels := make([]any, 0, 8)
	if objects, ok := rawObjects.([]any); ok {
		for _, item := range objects {
			om, isMap := item.(map[string]any)
			if !isMap || om == nil {
				continue
			}
			if strings.ToLower(strings.TrimSpace(v08MatterStringField(om, "parent_id"))) != v08StagingCornerZoneID {
				continue
			}
			occupied++
			if label := v08MatterStringField(om, "label_cn"); label != "" && len(labels) < 8 {
				labels = append(labels, label)
			}
		}
	}
	raw["occupied_slots"] = occupied
	if len(labels) > 0 {
		raw["item_labels_cn"] = labels
	}
	return v08ScrubStagingCorner(raw, nil)
}

// v08ScrubMatterSpace 对 data.matter_space 追加伴侣视角隐私剥离：
//   - zones：剔除私人抽屉（subject_private_drawer）与任何非公开区域；
//   - zone_nicknames：硬纵深脱敏，只留 shared_with_partner=true 的公开角落小名
//     （zone_id / nickname_cn / shared_with_partner），未分享的私人称呼整条剔除且不留计数；
//   - objects：剔除 parent_id 指向私人抽屉、object_id 含私密标记或非公开的物件，
//     并强制剥掉 subject_last_seen_parent / impression_stale / last_observed_at
//     （伴侣端绝不偷窥主体脑内记忆延迟与视线记录），同时丢掉 children_ids 等可侧面计数的字段；
//   - objects[*].loan_meta：借来的共享物件只留白名单借还字段，原始路径 / 身份键 / 私密目标一律剥掉；
//   - staging_corner：顺手暂放角只走白名单投影，零打卡债、零愧疚，私人件名与评分键一律剥掉；
//   - recent_acts：剔除任何私密动作（含嵌套步骤里引用私人抽屉或已剥离 id 的动作）；
//   - 绝不保留任何 hidden_* / private_* / unshared_* 泄漏计数字段。
func v08ScrubMatterSpace(ms map[string]any, hidden map[string]bool) map[string]any {
	if ms == nil {
		return nil
	}
	if hidden == nil {
		hidden = map[string]bool{"subject_private_drawer": true}
	}
	out := make(map[string]any, len(ms))
	for k, v := range ms {
		out[k] = v
	}

	if zones, ok := out["zones"].([]any); ok {
		kept := make([]any, 0, len(zones))
		for _, item := range zones {
			zm, isMap := item.(map[string]any)
			if !isMap {
				continue
			}
			if v08MatterRefsPrivateDrawer(zm) || v08IsPrivateEntry(zm) || v08MatterIDLooksPrivate(v08MatterStringField(zm, "zone_id")) {
				if zid := strings.ToLower(v08MatterStringField(zm, "zone_id")); zid != "" {
					hidden[zid] = true
				}
				continue
			}
			kept = append(kept, zm)
		}
		out["zones"] = kept
	}

	// 角落小名硬纵深：未分享的私人称呼整条剔除，绝不留任何私有总数。
	if nicknames, present := out["zone_nicknames"]; present {
		if clean := v08ScrubZoneNicknames(nicknames, hidden); clean != nil {
			out["zone_nicknames"] = clean
		} else {
			delete(out, "zone_nicknames")
		}
	}

	if objects, ok := out["objects"].([]any); ok {
		kept := make([]any, 0, len(objects))
		for _, item := range objects {
			om, isMap := item.(map[string]any)
			if !isMap {
				continue
			}
			if v08MatterRefsPrivateDrawer(om) || v08IsPrivateEntry(om) || v08MatterIDLooksPrivate(v08MatterStringField(om, "object_id")) {
				if oid := strings.ToLower(v08MatterStringField(om, "object_id")); oid != "" {
					hidden[oid] = true
				}
				continue
			}
			delete(om, "subject_last_seen_parent")
			delete(om, "impression_stale")
			delete(om, "last_observed_at")
			delete(om, "children_ids")
			// 共享物件上的纸条铭文与清晰度可以保留给伴侣看，但必须干净：
			// 只接受字符串、去除首尾空白、最多 120 字，缺失或非法类型一律剥掉。
			if inscribed := v08MatterStringField(om, "inscribed_text_cn"); inscribed != "" {
				if runes := []rune(inscribed); len(runes) > 120 {
					inscribed = string(runes[:120])
				}
				om["inscribed_text_cn"] = inscribed
			} else {
				delete(om, "inscribed_text_cn")
			}
			if legibility := strings.ToLower(v08MatterStringField(om, "note_legibility")); legibility != "" {
				om["note_legibility"] = legibility
			} else {
				delete(om, "note_legibility")
			}
			// 拼装 / 贴合 / 修补 / 誊写字段同样只留干净值，绝不带出私密引用或多余正文。
			v08ScrubObjectCraftFields(om, hidden)
			// 借来的共享物件只带出安全的借还信息，原始路径与身份键一律不带。
			v08ScrubObjectLoanMeta(om, hidden)
			// 热茶等待与诚实书签只透传安全字段；私人隐藏物品已在上方整条剔除。
			// 必须在姿态清洗前执行，以便读到 sealed / withheld 标记后一并剥掉书签。
			v08ScrubObjectTeaBookmarkFields(om, hidden)
			// 载体贴合关系 / 姿态 / 页签 / 个人联想只留干净白名单字段。
			v08ScrubObjectPostureFields(om, hidden)
			// 经由容器 / 随身携带推导出的实际位置与载体链只留公开干净的字段。
			v08ScrubObjectContinuityFields(om, hidden)
			kept = append(kept, om)
		}
		out["objects"] = kept
	}

	// 熟悉空位提示与顺手工作台：剥离任何引用私密区域 / 物件的记录，只留干净安全字段。
	if cues, present := out["familiar_absence_cues"]; present {
		out["familiar_absence_cues"] = v08ScrubFamiliarAbsenceCues(cues, hidden)
	}
	if scaffolds, present := out["workspace_scaffolds"]; present {
		out["workspace_scaffolds"] = v08ScrubWorkspaceScaffolds(scaffolds, hidden)
	}
	// 成组摆放必须由仍然真实的成员组成；引用私密物件 / 未知样式的整组不留。
	if arrangements, present := out["active_arrangements"]; present {
		out["active_arrangements"] = v08ScrubActiveArrangements(arrangements, hidden)
	}

	// 顺手暂放角：只投影这一块的安全字段。上游已经给出 staging_corner 时走白名单清洗；
	// 只给 zones / objects 时，用清洗后的可见集合重新推导，绝不复用原始 zone occupancy。
	if rawCorner, present := out["staging_corner"]; present {
		if clean := v08ScrubStagingCorner(rawCorner, hidden); clean != nil {
			out["staging_corner"] = clean
		} else {
			delete(out, "staging_corner")
		}
	} else if derived := v08DeriveStagingCorner(out["zones"], out["objects"]); derived != nil {
		out["staging_corner"] = derived
	}

	if acts, ok := out["recent_acts"].([]any); ok {
		kept := make([]any, 0, len(acts))
		for _, item := range acts {
			am, isMap := item.(map[string]any)
			if !isMap {
				continue
			}
			if v08IsPrivateEntry(am) || v08MatterContainsHiddenRef(am, hidden, 0) || v08MatterContainsPrivateRef(am, 0) {
				continue
			}
			kept = append(kept, am)
		}
		out["recent_acts"] = kept
	}

	// 只读摆放预览可能挂在 matter_space 顶层，单独保留并清洗其中的安全字段。
	v08ScrubPreviewPlacement(out)

	return out
}

// scrubV08MicrozoneEcology 只保留伴侣可安全旁观的房间微气候字段：
//   - 天气、窗与灯状态、气味与声响提示、安静背景标识，以及每处座位 / 桌角的光线、
//     穿堂风与潲雨情况（spots 内仅保留 label_cn / light_quality / draft_state / shelter_exposure）；
//   - 主体工作时留下的 preserved_work_ref / preserved_breakpoint_cn / continuity_preserved
//     属于私人断点，只有该条目明确 visibility=shared 且不是私有时才保留，其它情况一律剥掉；
//   - 任何类型不符、空白或超长的字段直接丢弃，绝不原样透传。
func scrubV08MicrozoneEcology(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	out := make(map[string]any, 12)
	if s := v08MatterStringField(m, "weather"); s != "" {
		out["weather"] = truncateRunes(s, 40)
	}
	if s := v08MatterStringField(m, "window_state"); s != "" {
		out["window_state"] = truncateRunes(s, 16)
	}
	if b, isBool := m["lamp_on"].(bool); isBool {
		out["lamp_on"] = b
	}
	if s := v08MatterStringField(m, "lamp_angle"); s != "" {
		out["lamp_angle"] = truncateRunes(s, 24)
	}
	if s := v08MatterStringField(m, "aroma_cue_cn"); s != "" {
		out["aroma_cue_cn"] = truncateRunes(s, 60)
	}
	if s := v08MatterStringField(m, "sound_cue_cn"); s != "" {
		out["sound_cue_cn"] = truncateRunes(s, 60)
	}
	if reasons := v08PreviewEffects(m["salient_reasons"]); len(reasons) > 0 {
		out["salient_reasons"] = reasons
	}
	if b, isBool := m["is_quiet_background"].(bool); isBool {
		out["is_quiet_background"] = b
	}
	if spots, isMap := m["spots"].(map[string]any); isMap {
		cleanSpots := make(map[string]any, len(spots))
		for spotID, spotRaw := range spots {
			spot, isSpot := spotRaw.(map[string]any)
			if !isSpot || spot == nil {
				continue
			}
			clean := make(map[string]any, 4)
			for _, key := range []string{"light_quality", "draft_state", "shelter_exposure"} {
				if s := v08MatterStringField(spot, key); s != "" {
					clean[key] = truncateRunes(s, 32)
				}
			}
			if s := v08MatterStringField(spot, "label_cn"); s != "" {
				clean["label_cn"] = truncateRunes(s, 60)
			}
			if len(clean) > 0 {
				cleanSpots[spotID] = clean
			}
		}
		if len(cleanSpots) > 0 {
			out["spots"] = cleanSpots
		}
	}
	// 工作断点只在明确公开的共享微气候里保留，缺省或任何非 shared 可见性一律剥掉。
	visibility := strings.ToLower(strings.TrimSpace(v08MatterStringField(m, "visibility")))
	if visibility == "shared" && !v08IsPrivateEntry(m) {
		if s := v08MatterStringField(m, "preserved_work_ref"); s != "" {
			out["preserved_work_ref"] = truncateRunes(s, 96)
		}
		if s := v08MatterStringField(m, "preserved_breakpoint_cn"); s != "" {
			out["preserved_breakpoint_cn"] = truncateRunes(s, 120)
		}
		if b, isBool := m["continuity_preserved"].(bool); isBool {
			out["continuity_preserved"] = b
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// scrubPartnerV08LivingTraces 深度隐私剥离：
//   - active_traces / routines / combinations 以及 inscriptions_by_object 内的任意条目，
//     只要标记了 visibility=private（或其它未公开可见性）就整条删除；
//   - data.matter_space 另行做房间/物件/动作级剥离，私人抽屉零展示、脑内记忆延迟字段强制剥掉；
//   - zone_nicknames 只留公开共享的角落小名，未分享的私人称呼整条剔除且不留计数；
//   - 共享物件上的 scalding_until_iso / scalding_wait_minutes 与 bookmark_page / revisit_offset
//     作为安全热茶等待与诚实书签透传，私人隐藏物品仍按 hiddenRefs 整条剔除；
//   - microzone_ecology（顶层或 data 内）只留安全的光线/风/气味字段，私人工作断点强制剥掉；
//   - 绝不保留 hidden_count / private_* / unshared_* 这类侧面泄漏计数字段；
//   - 最后统一经过 scrubPartnerMapDeep 剥离内部路径与敏感键。
// v08ScrubMatterReadStatus 清洗房间物态可读性三态标记（AVAILABLE / EMPTY / UNAVAILABLE 等）。
func v08ScrubMatterReadStatus(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	up := strings.ToUpper(strings.TrimSpace(s))
	switch up {
	case "AVAILABLE", "OK", "READY", "EMPTY", "UNAVAILABLE":
		return up, true
	}
	return "", false
}

// v08ScrubZoneBoundaryStates 清洗三向存储边界（PRIVATE / EMPTY / UNAVAILABLE 等）：
//   - 当 storage_status == "PRIVATE"（或 "UNAVAILABLE"）时，强制保持 item_count = nil，严禁泄漏件数或私密条目；
//   - 即使边界条目自身带有 visibility=private 标记，也保留安全边界外壳供前端如实呈现「私人空间 · 不对外展开」。
func v08ScrubZoneBoundaryStates(raw any) any {
	cleanEntry := func(fallbackZoneID string, em map[string]any) (map[string]any, bool) {
		if em == nil {
			return nil, false
		}
		st := strings.ToUpper(v08MatterStringField(em, "storage_status"))
		if st == "" {
			st = strings.ToUpper(v08MatterStringField(em, "status"))
		}
		switch st {
		case "PRIVATE", "EMPTY", "OCCUPIED", "AVAILABLE", "UNAVAILABLE":
		default:
			return nil, false
		}
		zid := v08MatterStringField(em, "zone_id")
		if zid == "" {
			zid = strings.TrimSpace(fallbackZoneID)
		}
		lbl := v08MatterStringField(em, "label_cn")
		if lbl == "" && st == "PRIVATE" {
			lbl = "私人抽屉"
		}
		row := map[string]any{
			"storage_status": st,
		}
		if zid != "" {
			row["zone_id"] = truncateRunes(zid, 80)
		}
		if lbl != "" {
			row["label_cn"] = truncateRunes(lbl, 60)
		}
		if st == "PRIVATE" || st == "UNAVAILABLE" {
			row["item_count"] = nil
		} else if cnt, ok := v08PreviewInt(em["item_count"]); ok && cnt >= 0 {
			row["item_count"] = cnt
		} else if st == "EMPTY" {
			row["item_count"] = 0
		} else {
			row["item_count"] = nil
		}
		return row, true
	}

	switch val := raw.(type) {
	case []any:
		out := make([]any, 0, len(val))
		for _, elem := range val {
			em, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			if row, ok := cleanEntry("", em); ok {
				out = append(out, row)
			}
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, elem := range val {
			em, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			if row, ok := cleanEntry(k, em); ok {
				out[k] = row
			}
		}
		return out
	default:
		return nil
	}
}

func scrubPartnerV08LivingTraces(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	rawTopReadStatus, hasTopReadStatus := raw["matter_space_read_status"]
	rawTopBoundaries, hasTopBoundaries := raw["zone_boundary_states"]
	var (
		rawMSReadStatus any
		hasMSReadStatus bool
		rawMSBoundaries any
		hasMSBoundaries bool
	)
	if rawMS, ok := raw["matter_space"].(map[string]any); ok && rawMS != nil {
		if v, exists := rawMS["matter_space_read_status"]; exists {
			rawMSReadStatus, hasMSReadStatus = v, true
		} else if v, exists := rawMS["read_status"]; exists {
			rawMSReadStatus, hasMSReadStatus = v, true
		}
		if v, exists := rawMS["zone_boundary_states"]; exists {
			rawMSBoundaries, hasMSBoundaries = v, true
		}
	}

	cleaned, _ := v08FilterPrivateDeepDepth(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	if ms, ok := cleaned["matter_space"].(map[string]any); ok {
		hiddenRefs := v08MatterHiddenRefs(raw["matter_space"])
		cleaned["matter_space"] = v08ScrubMatterSpace(ms, hiddenRefs)
	}
	// 房间微气候既可能挂在顶层，也可能挂在 data 内；两处都只留安全的氛围字段。
	if mz, present := cleaned["microzone_ecology"]; present {
		if safe := scrubV08MicrozoneEcology(mz); safe != nil {
			cleaned["microzone_ecology"] = safe
		} else {
			delete(cleaned, "microzone_ecology")
		}
	}
	if dataMap, ok := cleaned["data"].(map[string]any); ok && dataMap != nil {
		if mz, present := dataMap["microzone_ecology"]; present {
			if safe := scrubV08MicrozoneEcology(mz); safe != nil {
				dataMap["microzone_ecology"] = safe
			} else {
				delete(dataMap, "microzone_ecology")
			}
		}
	}
	// 只读摆放预览也可能直接挂在 data 顶层；同样只保留安全字段。
	v08ScrubPreviewPlacement(cleaned)
	if ins, ok := cleaned["inscriptions_by_object"].(map[string]any); ok {
		kept := make(map[string]any, len(ins))
		for objectID, rows := range ins {
			switch rowsVal := rows.(type) {
			case []any:
				if len(rowsVal) > 0 {
					kept[objectID] = rowsVal
				}
			default:
				if rowsVal != nil {
					kept[objectID] = rowsVal
				}
			}
		}
		cleaned["inscriptions_by_object"] = kept
	}
	scrubbed := scrubPartnerMapDeep(cleaned)
	if scrubbed == nil {
		scrubbed = map[string]any{}
	}
	if hasTopReadStatus {
		if rs, ok := v08ScrubMatterReadStatus(rawTopReadStatus); ok {
			scrubbed["matter_space_read_status"] = rs
		} else {
			delete(scrubbed, "matter_space_read_status")
		}
	}
	if hasTopBoundaries {
		if zb := v08ScrubZoneBoundaryStates(rawTopBoundaries); zb != nil {
			scrubbed["zone_boundary_states"] = zb
		} else {
			delete(scrubbed, "zone_boundary_states")
		}
	}
	if outMS, ok := scrubbed["matter_space"].(map[string]any); ok && outMS != nil {
		if hasMSReadStatus {
			if rs, ok := v08ScrubMatterReadStatus(rawMSReadStatus); ok {
				outMS["matter_space_read_status"] = rs
			} else {
				delete(outMS, "matter_space_read_status")
			}
		} else {
			delete(outMS, "matter_space_read_status")
		}
		if hasMSBoundaries {
			if zb := v08ScrubZoneBoundaryStates(rawMSBoundaries); zb != nil {
				outMS["zone_boundary_states"] = zb
			} else {
				delete(outMS, "zone_boundary_states")
			}
		} else {
			delete(outMS, "zone_boundary_states")
		}
	}
	scrubbed["view"] = "partner_default"
	scrubbed["private_text_included"] = false
	return scrubbed
}

// v08HasForbiddenPartnerField 检查请求顶层是否夹带主体身份 / 可见性字段（大小写不敏感）。
func v08HasForbiddenPartnerField(raw map[string]any) string {
	for key := range raw {
		lk := strings.ToLower(strings.TrimSpace(key))
		for _, banned := range v08LivingTracesForbiddenFields {
			if lk == banned {
				return banned
			}
		}
	}
	return ""
}

// v08CleanRequiredStr 去除首尾空白后按字符数校验必填字符串。
func v08CleanRequiredStr(v any, minRunes, maxRunes int) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	n := len([]rune(s))
	if n < minRunes || n > maxRunes {
		return "", false
	}
	return s, true
}

// v08MatterItemKinds 是伴侣带入物件时允许的通用物品类别白名单。
var v08MatterItemKinds = map[string]bool{
	"ingredient": true, "prepared_food": true, "drink": true, "vessel": true,
	"tool": true, "paper": true, "keepsake": true, "everyday": true,
}

// v08MatterCookStates / v08MatterThermalStates 是熟度与热态的合法取值。
var v08MatterCookStates = map[string]bool{"none": true, "raw": true, "cooked": true}
var v08MatterThermalStates = map[string]bool{
	"frozen": true, "cold": true, "cool": true, "room": true, "warm": true, "hot": true,
}

// v08MatterAssemblyRoles / v08MatterFitStates / v08MatterWearStates 是拼装角色、
// 贴合状态与磨损状态的合法取值（伴侣端只透传干净的小写枚举，展示时再翻成中文）。
var v08MatterAssemblyRoles = map[string]bool{"none": true, "host_frame": true, "insert_part": true}
var v08MatterFitStates = map[string]bool{"none": true, "fitted": true, "oversized_unfitted": true}
var v08MatterWearStates = map[string]bool{"intact": true, "loose_edge": true, "patched": true}

// v08MatterLoanStatuses 是共享物件借还状态的合法取值（伴侣端只透传干净小写枚举，
// 展示时再翻成中文）：borrowed 表示还借着，return_box_pending 表示已放进归还箱待清点。
var v08MatterLoanStatuses = map[string]bool{"borrowed": true, "return_box_pending": true}

// v08MatterPlacementRelations / v08MatterPostureTags / v08MatterArrangePatterns 是
// 载体贴合关系、姿态标签与成组摆放样式的合法取值。伴侣端只透传干净的小写枚举，
// 展示时再由前端翻成中文，绝不原样露出内部 token。
var v08MatterPlacementRelations = map[string]bool{
	"on": true, "inside": true, "draped_on": true,
	"tucked_in": true, "leaning_on": true, "attached_to": true,
}
var v08MatterPostureTags = map[string]bool{
	"neat": true, "casual_drape": true, "folded": true,
	"half_showing": true, "upright": true, "tilted": true,
}
var v08MatterArrangePatterns = map[string]bool{
	"row": true, "arc": true, "stack": true, "cluster": true,
}

// v08ScrubSubjectAssociation 只从零重建主体对物件的个人联想 {by, text, at}：
//   - 未公开 / sealed / withheld 的联想整条丢弃，绝不反向解锁被遮蔽的内容；
//   - text 必须是干净短字符串，引用私密抽屉或超长的一律丢弃；
//   - by 只接受主体 / 伴侣两侧，未知侧别不猜，交给前端显示 TA。
func v08ScrubSubjectAssociation(v any, hidden map[string]bool) map[string]any {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	if v08IsPrivateEntry(m) {
		return nil
	}
	if sealed, isBool := m["sealed"].(bool); isBool && sealed {
		return nil
	}
	if withheld, isBool := m["withheld"].(bool); isBool && withheld {
		return nil
	}
	text := v08MatterStringField(m, "text")
	if text == "" || v08MatterRefersHidden(text, hidden) {
		return nil
	}
	clean := map[string]any{"text": truncateRunes(text, 120)}
	switch strings.ToLower(v08MatterStringField(m, "by")) {
	case "subject", "self", "owner", "subject_side":
		clean["by"] = "subject"
	case "partner", "partner_side":
		clean["by"] = "partner"
	}
	if at := v08MatterStringField(m, "at"); at != "" && !v08MatterLooksLikeLoanPath(at) {
		clean["at"] = truncateRunes(at, 40)
	}
	return clean
}

// v08ScrubObjectPostureFields 清洗共享物件上的载体贴合字段：
//   - placement_relation / posture_tag 只保留白名单内的干净小写枚举；
//   - anchor_page 只保留 1..2000 的整数，sealed / withheld 的物件页签一律剥掉；
//   - subject_association 从零重建白名单字段，绝不带出任何额外键。
func v08ScrubObjectPostureFields(om map[string]any, hidden map[string]bool) {
	if om == nil {
		return
	}
	if relation := strings.ToLower(v08MatterStringField(om, "placement_relation")); relation != "" && v08MatterPlacementRelations[relation] {
		om["placement_relation"] = relation
	} else {
		delete(om, "placement_relation")
	}
	if posture := strings.ToLower(v08MatterStringField(om, "posture_tag")); posture != "" && v08MatterPostureTags[posture] {
		om["posture_tag"] = posture
	} else {
		delete(om, "posture_tag")
	}
	sealed := false
	for _, key := range []string{"sealed", "read_withheld", "anchor_page_withheld"} {
		if b, isBool := om[key].(bool); isBool && b {
			sealed = true
		}
	}
	if page, ok := v08PreviewInt(om["anchor_page"]); ok && page >= 1 && page <= 2000 && !sealed {
		om["anchor_page"] = page
	} else {
		delete(om, "anchor_page")
	}
	delete(om, "sealed")
	delete(om, "read_withheld")
	delete(om, "anchor_page_withheld")
	if assoc := v08ScrubSubjectAssociation(om["subject_association"], hidden); assoc != nil {
		om["subject_association"] = assoc
	} else {
		delete(om, "subject_association")
	}
}

// v08ScrubObjectContinuityFields 清洗共享物件上的空间连续性字段：
//   - effective_zone_id / effective_place_id 只保留不指向私密区域的干净 id；
//   - carrier_chain 逐项剔除私密引用，只保留 1..8 个干净载体 id（或 {object_id,label_cn} 结构）；
//   - carried_on_journey 只保留布尔值；
//   - effective_zone_label_cn / effective_place_label_cn 只留可选短字符串；
//   - 任何类型不符、空值或引用私人抽屉的值一律删除，绝不在伴侣端带出。
func v08ScrubObjectContinuityFields(om map[string]any, hidden map[string]bool) {
	if om == nil {
		return
	}
	for _, key := range []string{"effective_zone_id", "effective_place_id"} {
		if id := v08MatterStringField(om, key); id != "" && !v08MatterRefersHidden(id, hidden) {
			om[key] = truncateRunes(id, 96)
		} else {
			delete(om, key)
		}
	}
	if carried, ok := om["carried_on_journey"].(bool); ok {
		om["carried_on_journey"] = carried
	} else {
		delete(om, "carried_on_journey")
	}
	for _, key := range []string{"effective_zone_label_cn", "effective_place_label_cn"} {
		if s := v08MatterStringField(om, key); s != "" && !v08MatterIDLooksPrivate(s) {
			om[key] = truncateRunes(s, 80)
		} else {
			delete(om, key)
		}
	}
	if chain, ok := om["carrier_chain"].([]any); ok {
		clean := make([]any, 0, len(chain))
		for _, elem := range chain {
			switch item := elem.(type) {
			case string:
				s := strings.TrimSpace(item)
				if s == "" || v08MatterRefersHidden(s, hidden) {
					continue
				}
				clean = append(clean, truncateRunes(s, 96))
			case map[string]any:
				sub := make(map[string]any, 2)
				if id := v08MatterStringField(item, "object_id"); id != "" && !v08MatterRefersHidden(id, hidden) {
					sub["object_id"] = truncateRunes(id, 96)
				}
				if label := v08MatterStringField(item, "label_cn"); label != "" && !v08MatterIDLooksPrivate(label) {
					sub["label_cn"] = truncateRunes(label, 80)
				}
				if len(sub) > 0 {
					clean = append(clean, sub)
				}
			}
			if len(clean) >= 8 {
				break
			}
		}
		if len(clean) > 0 {
			om["carrier_chain"] = clean
		} else {
			delete(om, "carrier_chain")
		}
	} else {
		delete(om, "carrier_chain")
	}
}

// v08ScrubActiveArrangements 只保留仍由真实成员组成的成组摆放：
//   - 引用私人抽屉 / 私密物件的整组丢弃；
//   - zone_or_carrier_id 与 pattern 必须是干净值，member_ids 逐条剔除私密引用；
//   - 组上的个人联想同样从零重建；成员为空或样式未知的组不展示。
func v08ScrubActiveArrangements(v any, hidden map[string]bool) []any {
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
		if v08IsPrivateEntry(m) || v08MatterRefsPrivateDrawer(m) {
			continue
		}
		target := v08MatterStringField(m, "zone_or_carrier_id")
		if target == "" || v08MatterRefersHidden(target, hidden) {
			continue
		}
		pattern := strings.ToLower(v08MatterStringField(m, "pattern"))
		if !v08MatterArrangePatterns[pattern] {
			continue
		}
		ids, ok := m["member_ids"].([]any)
		if !ok || len(ids) == 0 {
			continue
		}
		// 成组摆放要整组真实：只要有任一成员被隐私剥离 / 不在公开视野里，整组不展示，
		// 绝不把残缺成员硬凑成「还排着」的假象。
		members := make([]any, 0, len(ids))
		broken := false
		for _, elem := range ids {
			s, isStr := elem.(string)
			if !isStr {
				broken = true
				break
			}
			s = strings.TrimSpace(s)
			if s == "" || v08MatterRefersHidden(s, hidden) {
				broken = true
				break
			}
			members = append(members, truncateRunes(s, 96))
			if len(members) >= 32 {
				break
			}
		}
		if broken || len(members) == 0 {
			continue
		}
		clean := map[string]any{
			"zone_or_carrier_id": truncateRunes(target, 96),
			"pattern":            pattern,
			"member_ids":         members,
		}
		if id := v08MatterStringField(m, "arrangement_id"); id != "" && !v08MatterRefersHidden(id, hidden) {
			clean["arrangement_id"] = truncateRunes(id, 96)
		}
		if assoc := v08ScrubSubjectAssociation(m["subject_association"], hidden); assoc != nil {
			clean["subject_association"] = assoc
		}
		kept = append(kept, clean)
	}
	return kept
}

// v08MicrozoneWindowStates / v08MicrozoneLampAngles 是伴侣可顺手调节的窗与灯状态白名单：
// 伴侣只能动公共房间的窗和灯，动不到主体的座位、姿态与工作断点。
var v08MicrozoneWindowStates = map[string]bool{"closed": true, "ajar": true, "open": true}
var v08MicrozoneLampAngles = map[string]bool{"direct": true, "soft_side": true}

// v08CleanOptionalStr 校验可选字符串：未携带或修剪后为空时视为缺省（present=false）；
// 类型不是字符串或超过 maxRunes 个字符时 valid=false，由调用方决定是否拒绝。
func v08CleanOptionalStr(v any, maxRunes int) (value string, present, valid bool) {
	if v == nil {
		return "", false, true
	}
	s, ok := v.(string)
	if !ok {
		return "", true, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false, true
	}
	if maxRunes > 0 && len([]rune(s)) > maxRunes {
		return "", true, false
	}
	return s, true, true
}

// v08CleanOptionalEnum 校验可选枚举字符串；present 表示请求里是否真的带了该字段。
func v08CleanOptionalEnum(v any, allowed map[string]bool) (value string, present, valid bool) {
	if v == nil {
		return "", false, true
	}
	s, ok := v.(string)
	if !ok {
		return "", true, false
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if !allowed[s] {
		return "", true, false
	}
	return s, true, true
}

// v08MatterPrivateTarget 判断伴侣动作目标是否是主体私人抽屉或任何含私密标记的区域。
func v08MatterPrivateTarget(target string) bool {
	return v08MatterIDLooksPrivate(target)
}

// v08CleanOptionalPositiveFloat 校验可选正数（有限且 > 0）：
// 未携带视为缺省（present=false）；类型不对、NaN/Inf 或 <= 0 时 valid=false。
func v08CleanOptionalPositiveFloat(v any) (value float64, present, valid bool) {
	if v == nil {
		return 0, false, true
	}
	switch val := v.(type) {
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
			return 0, true, false
		}
		return val, true, true
	case int:
		if val <= 0 {
			return 0, true, false
		}
		return float64(val), true, true
	case int64:
		if val <= 0 {
			return 0, true, false
		}
		return float64(val), true, true
	default:
		return 0, true, false
	}
}

// v08PreviewInt 把只读预览里的格子计数归一成非负整数；类型不符或非整数时返回 false。
func v08PreviewInt(v any) (int, bool) {
	switch val := v.(type) {
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) || math.Trunc(val) != val {
			return 0, false
		}
		return int(val), true
	case int:
		return val, true
	case int64:
		return int(val), true
	default:
		return 0, false
	}
}

// v08PreviewEffects 把预测影响列表整理成干净的公开中文提示：
// 只保留字符串、去首尾空白、最多 6 条、每条最多 120 字，剥掉任何引用私密区域的条目。
func v08PreviewEffects(v any) []any {
	var raw []any
	switch val := v.(type) {
	case []any:
		raw = val
	case []string:
		raw = make([]any, 0, len(val))
		for _, s := range val {
			raw = append(raw, s)
		}
	case string:
		raw = []any{val}
	default:
		return nil
	}
	out := make([]any, 0, 6)
	for _, item := range raw {
		s, isStr := item.(string)
		if !isStr {
			continue
		}
		s = truncateRunes(s, 120)
		if s == "" || v08MatterIDLooksPrivate(s) {
			continue
		}
		out = append(out, s)
		if len(out) >= 6 {
			break
		}
	}
	return out
}

// v08ScrubPreviewPlacement 清理 preview_placement 只读预览返回中的安全字段：
// 保留类型正确的 can_place / target_parent_id / target_label_cn / capacity_slots /
// slots_used_before / slots_after / blocking_reason_cn / predicted_effects_cn / mutated_state；
// 剥掉指向私密区域的 target_parent_id、类型不符或超长的值，以及任何私密引用。
func v08ScrubPreviewPlacement(m map[string]any) {
	if m == nil {
		return
	}
	_, hasCanPlace := m["can_place"]
	_, hasMutated := m["mutated_state"]
	if !hasCanPlace && !hasMutated {
		return
	}
	if b, ok := m["can_place"].(bool); ok {
		m["can_place"] = b
	} else {
		delete(m, "can_place")
	}
	if b, ok := m["mutated_state"].(bool); ok {
		m["mutated_state"] = b
	} else {
		delete(m, "mutated_state")
	}
	if target := v08MatterStringField(m, "target_parent_id"); target != "" && !v08MatterPrivateTarget(target) {
		m["target_parent_id"] = target
	} else {
		delete(m, "target_parent_id")
	}
	if label := v08MatterStringField(m, "target_label_cn"); label != "" {
		m["target_label_cn"] = truncateRunes(label, 80)
	} else {
		delete(m, "target_label_cn")
	}
	if reason := v08MatterStringField(m, "blocking_reason_cn"); reason != "" {
		m["blocking_reason_cn"] = truncateRunes(reason, 160)
	} else {
		delete(m, "blocking_reason_cn")
	}
	for _, key := range []string{"capacity_slots", "slots_used_before", "slots_after"} {
		if n, ok := v08PreviewInt(m[key]); ok && n >= 0 {
			m[key] = n
		} else {
			delete(m, key)
		}
	}
	if effects := v08PreviewEffects(m["predicted_effects_cn"]); len(effects) > 0 {
		m["predicted_effects_cn"] = effects
	} else {
		delete(m, "predicted_effects_cn")
	}
}

// v08WriteActionResult 转发 POST 结果：离线 / 5xx 优雅降级；上游明确拒绝时如实透传中文 reason 与 reason_code。
func v08WriteActionResult(w http.ResponseWriter, upDoc map[string]any, upCode int, upErr error, scrubFn func(map[string]any) map[string]any) {
	if upErr != nil || upCode >= 500 || upDoc == nil {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      v08LivingTracesUnavailReason,
		})
		return
	}
	// 上游路由级 404（没有这个接口）优雅降级；但凡携带具体业务 reason_code
	// （TRACE_NOT_FOUND / OBJECT_NOT_FOUND / …）的 404 必须如实透传，不能假装离线。
	upReasonCode, _ := upDoc["reason_code"].(string)
	upReasonCode = strings.TrimSpace(upReasonCode)
	lrc := strings.ToUpper(upReasonCode)
	if upCode == http.StatusNotFound && (lrc == "" || lrc == "NOT_FOUND" || lrc == "ROUTE_NOT_FOUND") {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      v08LivingTracesUnavailReason,
		})
		return
	}
	if okFlag, hasOk := upDoc["ok"].(bool); (hasOk && !okFlag) || (upCode >= 400 && upCode < 500) {
		reason, _ := upDoc["reason"].(string)
		reason = strings.TrimSpace(reason)
		reasonCode, _ := upDoc["reason_code"].(string)
		reasonCode = strings.TrimSpace(reasonCode)
		if reason == "" {
			reason = reasonCode
		}
		if reason == "" {
			reason = "操作未完成"
		}
		out := map[string]any{"ok": false, "reason": reason}
		if reasonCode != "" {
			out["reason_code"] = reasonCode
		}
		writePartnerV07JSON(w, http.StatusOK, out)
		return
	}
	writePartnerV07JSON(w, http.StatusOK, v02BuildPartnerEnvelope(upDoc, "living_traces", scrubFn))
}

func (d *Desktop) registerV08LivingTracesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v08/living-traces", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      v08LivingTracesUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v08/living-traces", 5*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, v08LivingTracesUnavailReason, "living_traces", scrubPartnerV08LivingTraces)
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
			if banned := v08HasForbiddenPartnerField(rawReq); banned != "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "INVALID_FIELDS",
				})
				return
			}

			var cleanPayload map[string]any
			previewPlacement := false
			switch act {
			case "leave_partner_trace":
				objectID, objOK := v08CleanRequiredStr(rawReq["object_id"], 1, 80)
				gestureCN, gestureOK := v08CleanRequiredStr(rawReq["gesture_cn"], 1, 48)
				stickerCN, stickerOK := v08CleanRequiredStr(rawReq["state_sticker_cn"], 1, 80)
				if !objOK || !gestureOK || !stickerOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}

				fadeMode := "timed"
				if rawFade, hasFade := rawReq["fade_mode"]; hasFade && rawFade != nil {
					fadeStr, isStr := rawFade.(string)
					if !isStr {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FADE_MODE"})
						return
					}
					fadeMode = strings.ToLower(strings.TrimSpace(fadeStr))
					if fadeMode != "timed" && fadeMode != "until_touched" {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FADE_MODE"})
						return
					}
				}

				ttlMinutes := 60
				if rawTTL, hasTTL := rawReq["ttl_minutes"]; hasTTL && rawTTL != nil {
					ttl, ttlOK := v02StrictIntRange(rawTTL, 5, 1440)
					if !ttlOK {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TTL"})
						return
					}
					ttlMinutes = ttl
				}

				cleanPayload = map[string]any{
					"action":           "leave_partner_trace",
					"object_id":        objectID,
					"gesture_cn":       gestureCN,
					"state_sticker_cn": stickerCN,
					"fade_mode":        fadeMode,
					"operation_key":    mintOpKey("desk-v08lt"),
				}
				if fadeMode == "timed" {
					cleanPayload["ttl_minutes"] = ttlMinutes
				}

			case "clear_partner_trace":
				traceID, idOK := v08CleanRequiredStr(rawReq["trace_id"], 1, 96)
				if !idOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "clear_partner_trace",
					"trace_id":      traceID,
					"operation_key": mintOpKey("desk-v08lt"),
				}

			case "partner_bring_item":
				labelCN, labelOK := v08CleanRequiredStr(rawReq["label_cn"], 1, 60)
				kindRaw, kindHas := rawReq["item_kind"]
				itemKind := ""
				if kindStr, isStr := kindRaw.(string); isStr {
					itemKind = strings.ToLower(strings.TrimSpace(kindStr))
				}
				if !kindHas || !v08MatterItemKinds[itemKind] {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ITEM_KIND"})
					return
				}
				targetParent, targetOK := v08CleanRequiredStr(rawReq["target_parent_id"], 1, 80)
				if v08MatterPrivateTarget(targetParent) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TARGET"})
					return
				}
				if !labelOK || !targetOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":           "partner_bring_item",
					"label_cn":         labelCN,
					"item_kind":        itemKind,
					"target_parent_id": targetParent,
					"operation_key":    mintOpKey("desk-v08mat"),
				}
				if rawPortions, hasPortions := rawReq["portions"]; hasPortions && rawPortions != nil {
					portions, portionsOK := v02StrictIntRange(rawPortions, 1, 12)
					if !portionsOK {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PORTIONS"})
						return
					}
					cleanPayload["portions"] = portions
				}
				if cookState, present, valid := v08CleanOptionalEnum(rawReq["cook_state"], v08MatterCookStates); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_COOK_STATE"})
						return
					}
					cleanPayload["cook_state"] = cookState
				}
				if thermal, present, valid := v08CleanOptionalEnum(rawReq["thermal"], v08MatterThermalStates); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_THERMAL"})
						return
					}
					cleanPayload["thermal"] = thermal
				}
				if rawLent, hasLent := rawReq["lent_to_subject"]; hasLent && rawLent != nil {
					lent, lentOK := rawLent.(bool)
					if !lentOK {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_LENT_TO_SUBJECT"})
						return
					}
					cleanPayload["lent_to_subject"] = lent
				}
				if inscribed, present, valid := v08CleanOptionalStr(rawReq["inscribed_text_cn"], 120); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_INSCRIBED_TEXT"})
						return
					}
					cleanPayload["inscribed_text_cn"] = inscribed
				}
				if rawUnits, hasUnits := rawReq["material_units"]; hasUnits && rawUnits != nil {
					if _, isStr := rawUnits.(string); isStr {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_MATERIAL_UNITS"})
						return
					}
					units, unitsOK := v02StrictIntRange(rawUnits, 1, 24)
					if !unitsOK {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_MATERIAL_UNITS"})
						return
					}
					cleanPayload["material_units"] = units
				}
				if role, present, valid := v08CleanOptionalEnum(rawReq["assembly_role"], v08MatterAssemblyRoles); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ASSEMBLY_ROLE"})
						return
					}
					cleanPayload["assembly_role"] = role
				}

			case "partner_move_shared_object":
				objectID, objOK := v08CleanRequiredStr(rawReq["object_id"], 1, 96)
				targetParent, targetOK := v08CleanRequiredStr(rawReq["target_parent_id"], 1, 80)
				if v08MatterPrivateTarget(targetParent) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TARGET"})
					return
				}
				if !objOK || !targetOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":           "partner_move_shared_object",
					"object_id":        objectID,
					"target_parent_id": targetParent,
					"operation_key":    mintOpKey("desk-v08mat"),
				}

			case "partner_propose_use":
				objectID, objOK := v08CleanRequiredStr(rawReq["object_id"], 1, 96)
				proposedUseCN, useOK := v08CleanRequiredStr(rawReq["proposed_use_cn"], 1, 80)
				if !objOK || !useOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":          "partner_propose_use",
					"object_id":       objectID,
					"proposed_use_cn": proposedUseCN,
					"operation_key":   mintOpKey("desk-v08mat"),
				}

			case "preview_placement":
				// 纯只读预览：不提供 operation_key，也绝不转发任何主体凭据头。
				targetParent, targetOK := v08CleanRequiredStr(rawReq["target_parent_id"], 1, 80)
				if targetOK && v08MatterPrivateTarget(targetParent) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TARGET"})
					return
				}
				if !targetOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":           "preview_placement",
					"target_parent_id": targetParent,
				}
				if objectID, present, valid := v08CleanOptionalStr(rawReq["object_id"], 96); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_OBJECT_ID"})
						return
					}
					cleanPayload["object_id"] = objectID
				}
				if labelCN, present, valid := v08CleanOptionalStr(rawReq["label_cn"], 60); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_LABEL"})
						return
					}
					cleanPayload["label_cn"] = labelCN
				}
				if itemKind, present, valid := v08CleanOptionalEnum(rawReq["item_kind"], v08MatterItemKinds); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ITEM_KIND"})
						return
					}
					cleanPayload["item_kind"] = itemKind
				}
				if rawPaper, hasPaper := rawReq["paper_like"]; hasPaper && rawPaper != nil {
					paper, paperOK := rawPaper.(bool)
					if !paperOK {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PAPER_LIKE"})
						return
					}
					cleanPayload["paper_like"] = paper
				}
				if hours, present, valid := v08CleanOptionalPositiveFloat(rawReq["shelf_life_hours"]); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SHELF_LIFE"})
						return
					}
					cleanPayload["shelf_life_hours"] = hours
				}
				previewPlacement = true

			case "adjust_microzone_comfort":
				// 伴侣位只能在公共房间里顺手调窗与灯：座位、姿态和主体工作断点一律不听不碰。
				for _, banned := range []string{"target_spot_id", "posture_cn", "preserve_work_ref", "preserve_breakpoint_cn"} {
					if _, has := rawReq[banned]; has {
						writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
							"ok":          false,
							"reason":      "FORBIDDEN_PARTNER_ACTION",
							"reason_code": "FORBIDDEN_PARTNER_ACTION",
						})
						return
					}
				}
				windowState, hasWindow, windowOK := v08CleanOptionalEnum(rawReq["window_state"], v08MicrozoneWindowStates)
				if !windowOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_WINDOW_STATE"})
					return
				}
				lampOn := false
				hasLampOn := false
				if rawLamp, has := rawReq["lamp_on"]; has {
					b, isBool := rawLamp.(bool)
					if !isBool {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_LAMP_ON"})
						return
					}
					lampOn, hasLampOn = b, true
				}
				lampAngle, hasAngle, angleOK := v08CleanOptionalEnum(rawReq["lamp_angle"], v08MicrozoneLampAngles)
				if !angleOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_LAMP_ANGLE"})
					return
				}
				if !hasWindow && !hasLampOn && !hasAngle {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "adjust_microzone_comfort",
					"operation_key": mintOpKey("desk-v08mz"),
				}
				if hasWindow {
					cleanPayload["window_state"] = windowState
				}
				if hasLampOn {
					cleanPayload["lamp_on"] = lampOn
				}
				if hasAngle {
					cleanPayload["lamp_angle"] = lampAngle
				}
				if note, present, valid := v08CleanOptionalStr(rawReq["note_cn"], 80); present {
					if !valid {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_NOTE"})
						return
					}
					cleanPayload["note_cn"] = note
				}

			default:
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"})
				return
			}

			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      v08LivingTracesUnavailReason,
				})
				return
			}
			var upDoc map[string]any
			var upCode int
			var upErr error
			if previewPlacement {
				// 只读预览同样走伴侣 CSRF 代理，且不附带任何 capability 凭据头。
				upDoc, upCode, upErr = d.phonePostPartnerCSRFJSON("/api/phone/v08/living-traces", cleanPayload, 5*time.Second)
			} else {
				upDoc, upCode, upErr = d.phonePostJSON("/api/phone/v08/living-traces", cleanPayload, 8*time.Second)
			}
			v08WriteActionResult(w, upDoc, upCode, upErr, scrubPartnerV08LivingTraces)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	})
}
