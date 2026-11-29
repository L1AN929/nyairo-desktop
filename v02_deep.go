package main

// v02_deep.go：0.2 深水区三大模块桌面安全网关代理与纵深隐私脱敏
//   1. /api/v07/v02-agency-depth       -> /api/phone/v02/agency-depth
//   2. /api/v07/v02-crossmodal         -> /api/phone/v02/crossmodal
//   3. /api/v07/v02-runtime-migration  -> /api/phone/v02/runtime-migration
//
// 安全铁律：
//   - GET 零主体 capability 凭据头转发；上游离线或 404 时优雅返回 200 unavailable:true；
//   - POST 严格使用 decodeStrictJSONObject 解析，仅放行伴侣/桌面侧动作白名单并从零构造干净请求体，彻底剥离外籍字段；
//   - 全部响应强制经模块专项脱敏 + writePartnerV07JSON 深度递归剥离 private_* / regret_reflections / 未共享条目与私有路径。

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	validV02HexColorRe           = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	validV02SafePartnerAlbumIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:-]{0,95}$`)
	validV02RequestAlbumIDRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	validV02SHA256HexRe          = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	validV02HHMMRe               = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	validV02SafeIDRe             = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,95}$`)
)

func isSafePartnerAlbumID(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "..") || !validV02SafePartnerAlbumIDRe.MatchString(s) {
		return "", false
	}
	ls := strings.ToLower(s)
	if strings.Contains(ls, "leak") || strings.Contains(ls, "private") || strings.Contains(ls, "secret") {
		return "", false
	}
	return s, true
}

func sanitizeCrossmodalAlbumIDs(v any) {
	switch node := v.(type) {
	case map[string]any:
		if rawAlb, exists := node["album_id"]; exists {
			if cleanAlb, ok := isSafePartnerAlbumID(rawAlb); ok {
				node["album_id"] = cleanAlb
			} else {
				delete(node, "album_id")
			}
		}
		for _, sub := range node {
			sanitizeCrossmodalAlbumIDs(sub)
		}
	case []any:
		for _, elem := range node {
			sanitizeCrossmodalAlbumIDs(elem)
		}
	}
}

// phonePostPartnerCSRFJSON 仅附带伴侣侧 Loopback Origin 与 X-CSRF-Token 发起 POST，绝不携带任何主体 capability 凭据头。
func (d *Desktop) phonePostPartnerCSRFJSON(path string, payload map[string]any, timeout time.Duration) (map[string]any, int, error) {
	return d.phonePostJSON(path, payload, timeout)
}

func v02StrictIntRange(v any, minVal, maxVal int64) (int, bool) {
	if v == nil {
		return 0, false
	}
	var n int64
	switch val := v.(type) {
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) || math.Trunc(val) != val {
			return 0, false
		}
		if val < float64(minVal) || val > float64(maxVal) {
			return 0, false
		}
		n = int64(val)
	case json.Number:
		parsed, err := val.Int64()
		if err != nil {
			return 0, false
		}
		n = parsed
	case int:
		n = int64(val)
	case int64:
		n = val
	case string:
		ts := strings.TrimSpace(val)
		if ts == "" {
			return 0, false
		}
		parsed, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			return 0, false
		}
		n = parsed
	default:
		return 0, false
	}
	if n < minVal || n > maxVal {
		return 0, false
	}
	return int(n), true
}

func v02CleanStr(v any, maxRunes int) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return v04TruncateRunes(s, maxRunes)
}

func v02OptStr(rawReq map[string]any, key string, maxRunes int) (string, bool) {
	raw, exists := rawReq[key]
	if !exists || raw == nil {
		return "", true
	}
	s, ok := raw.(string)
	if !ok {
		return "", false
	}
	return v04TruncateRunes(s, maxRunes), true
}

func v02StrictFloatRange(v any, minVal, maxVal float64) (float64, bool) {
	if v == nil {
		return 0, false
	}
	var f float64
	switch val := v.(type) {
	case float64:
		f = val
	case int:
		f = float64(val)
	case int64:
		f = float64(val)
	case json.Number:
		parsed, err := val.Float64()
		if err != nil {
			return 0, false
		}
		f = parsed
	case string:
		ts := strings.TrimSpace(val)
		if ts == "" {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(ts, 64)
		if err != nil {
			return 0, false
		}
		f = parsed
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f < minVal || f > maxVal {
		return 0, false
	}
	return f, true
}

func v02OptBool(rawReq map[string]any, key string) (bool, bool, bool) {
	raw, exists := rawReq[key]
	if !exists || raw == nil {
		return false, false, true
	}
	b, ok := raw.(bool)
	if !ok {
		return false, true, false
	}
	return b, true, true
}

func v02CleanSafeID(raw any, maxRunes int) (string, bool) {
	s, ok := v08CleanRequiredStr(raw, 1, maxRunes)
	if !ok || strings.Contains(s, "..") || !validV02SafeIDRe.MatchString(s) {
		return "", false
	}
	return s, true
}

var v02BatchSubjectOnlyActions = map[string]bool{
	"register_skill_release":             true,
	"record_skill_execution_outcome":     true,
	"record_targeted_method_patch":       true,
	"retire_skill_release":               true,
	"register_standard_revision":         true,
	"capture_personality_drift_snapshot": true,
	"resolve_commitment_value_conflict":  true,
	"check_collection_staleness":         true,
}

var v02FinalClosureSubjectOnlyActions = map[string]bool{
	"enqueue_proactive_message":         true,
	"record_self_claim":                 true,
	"issue_representation_lease":        true,
	"rebuild_projection_from_canonical": true,
	"observe_external_edit":             true,
}

func isV02DeepSubjectOnlyAction(act string) bool {
	norm := strings.ToLower(strings.TrimSpace(act))
	return isV02ClosureSubjectOnlyAction(norm) || v02BatchSubjectOnlyActions[norm] || v02FinalClosureSubjectOnlyActions[norm]
}

// buildV02IngestAudioNotePayload 为 F-025 声音便笺留痕从零构建严格白名单载荷（绝不夹带 actor_side）。
func buildV02IngestAudioNotePayload(rawReq map[string]any) (map[string]any, int, map[string]any) {
	titleCN, titleOK := v08CleanRequiredStr(rawReq["title_cn"], 1, 80)
	durSec, durOK := v02StrictFloatRange(rawReq["duration_seconds"], 0.5, 600.0)
	if !titleOK || !durOK {
		return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
	}

	audioFmt := "voice_memo"
	if rawFmt, hasFmt := rawReq["audio_format"]; hasFmt && rawFmt != nil {
		fmtStr, ok := rawFmt.(string)
		if !ok {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_AUDIO_FORMAT"}
		}
		fmtNorm := strings.ToLower(strings.TrimSpace(fmtStr))
		if fmtNorm != "" {
			switch fmtNorm {
			case "wav", "ogg", "mp3", "m4a", "webm", "voice_memo":
				audioFmt = fmtNorm
			default:
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_AUDIO_FORMAT"}
			}
		}
	}

	srcKind := "ambient_memo"
	if rawKind, hasKind := rawReq["source_kind"]; hasKind && rawKind != nil {
		kindStr, ok := rawKind.(string)
		if !ok {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SOURCE_KIND"}
		}
		kindNorm := strings.ToLower(strings.TrimSpace(kindStr))
		if kindNorm != "" {
			switch kindNorm {
			case "mic_capture", "local_file", "ambient_memo":
				srcKind = kindNorm
			default:
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SOURCE_KIND"}
			}
		}
	}

	shaHex := ""
	if rawSha, hasSha := rawReq["sha256_hex"]; hasSha && rawSha != nil {
		s, ok := rawSha.(string)
		if !ok {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SHA256_HEX"}
		}
		s = strings.TrimSpace(s)
		if s != "" {
			if !validV02SHA256HexRe.MatchString(s) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SHA256_HEX"}
			}
			shaHex = strings.ToLower(s)
		}
	}

	transcriptCN, transOK := v02OptStr(rawReq, "transcript_cn", 240)
	ambientTagCN, ambOK := v02OptStr(rawReq, "ambient_tag_cn", 40)
	sharedVal, sharedPresent, sharedOK := v02OptBool(rawReq, "shared")
	if !transOK || !ambOK || !sharedOK {
		return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
	}
	if !sharedPresent {
		sharedVal = true
	}

	clean := map[string]any{
		"action":           "ingest_audio_note",
		"title_cn":         titleCN,
		"duration_seconds": durSec,
		"audio_format":     audioFmt,
		"source_kind":      srcKind,
		"shared":           sharedVal,
		"operation_key":    mintOpKey("desk-v02cm"),
	}
	if shaHex != "" {
		clean["sha256_hex"] = shaHex
	}
	if transcriptCN != "" {
		clean["transcript_cn"] = transcriptCN
	}
	if ambientTagCN != "" {
		clean["ambient_tag_cn"] = ambientTagCN
	}
	return clean, 0, nil
}

// buildV02RuntimeClosurePayload 为 F-113 / F-148 / 表征租约收回动作从零构建严格白名单载荷（绝不夹带 actor_side）。
func buildV02RuntimeClosurePayload(act string, rawReq map[string]any) (map[string]any, int, map[string]any) {
	switch act {
	case "configure_proactive_outbound":
		clean := map[string]any{
			"action":        "configure_proactive_outbound",
			"operation_key": mintOpKey("desk-v02rm"),
		}
		configured := 0
		enabledVal, enabledPresent, enabledOK := v02OptBool(rawReq, "enabled")
		if !enabledOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
		}
		if enabledPresent {
			clean["enabled"] = enabledVal
			configured++
		}
		for _, hmKey := range []string{"quiet_start_hm", "quiet_end_hm"} {
			if rawHM, hasHM := rawReq[hmKey]; hasHM && rawHM != nil {
				s, ok := rawHM.(string)
				if !ok {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_QUIET_HOURS"}
				}
				s = strings.TrimSpace(s)
				if !validV02HHMMRe.MatchString(s) {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_QUIET_HOURS"}
				}
				clean[hmKey] = s
				configured++
			}
		}
		if rawCap, hasCap := rawReq["daily_cap"]; hasCap && rawCap != nil {
			capVal, ok := v02StrictIntRange(rawCap, 1, 6)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DAILY_CAP"}
			}
			clean["daily_cap"] = capVal
			configured++
		}
		if rawCD, hasCD := rawReq["min_cooldown_minutes"]; hasCD && rawCD != nil {
			cdVal, ok := v02StrictIntRange(rawCD, 30, 1440)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_COOLDOWN_MINUTES"}
			}
			clean["min_cooldown_minutes"] = cdVal
			configured++
		}
		if configured == 0 {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		return clean, 0, nil

	case "acknowledge_or_cancel_proactive_message":
		msgID, idOK := v02CleanSafeID(rawReq["message_id"], 96)
		if !idOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		rawDec, hasDec := rawReq["decision"]
		if !hasDec || rawDec == nil {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DECISION"}
		}
		decStr, ok := rawDec.(string)
		if !ok {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DECISION"}
		}
		decNorm := strings.ToLower(strings.TrimSpace(decStr))
		if decNorm != "acknowledge" && decNorm != "cancel" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_DECISION"}
		}
		return map[string]any{
			"action":        "acknowledge_or_cancel_proactive_message",
			"message_id":    msgID,
			"decision":      decNorm,
			"operation_key": mintOpKey("desk-v02rm"),
		}, 0, nil

	case "prepare_dignified_retirement":
		reasonCN, reasonOK := v02OptStr(rawReq, "reason_cn", 240)
		farewellCN, farewellOK := v02OptStr(rawReq, "farewell_note_cn", 400)
		if !reasonOK || !farewellOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
		}
		clean := map[string]any{
			"action":        "prepare_dignified_retirement",
			"operation_key": mintOpKey("desk-v02rm"),
		}
		if reasonCN != "" {
			clean["reason_cn"] = reasonCN
		}
		if farewellCN != "" {
			clean["farewell_note_cn"] = farewellCN
		}
		return clean, 0, nil

	case "cancel_dignified_retirement":
		return map[string]any{
			"action":        "cancel_dignified_retirement",
			"operation_key": mintOpKey("desk-v02rm"),
		}, 0, nil

	case "confirm_dignified_retirement":
		phrase, phraseOK := v08CleanRequiredStr(rawReq["confirmation_phrase"], 1, 120)
		if !phraseOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_CONFIRMATION_PHRASE"}
		}
		farewellCN, farewellOK := v02OptStr(rawReq, "farewell_note_cn", 400)
		if !farewellOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
		}
		clean := map[string]any{
			"action":              "confirm_dignified_retirement",
			"confirmation_phrase": phrase,
			"operation_key":       mintOpKey("desk-v02rm"),
		}
		if farewellCN != "" {
			clean["farewell_note_cn"] = farewellCN
		}
		return clean, 0, nil

	case "revoke_representation_lease":
		scope, scopeOK := v02CleanSafeID(rawReq["scope"], 96)
		if !scopeOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		var leaseID string
		if rawLID, hasLID := rawReq["lease_id"]; hasLID && rawLID != nil {
			lidStr, ok := rawLID.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			if trimmed := strings.TrimSpace(lidStr); trimmed != "" {
				cleanLID, lidOK := v02CleanSafeID(trimmed, 96)
				if !lidOK {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
				}
				leaseID = cleanLID
			}
		}
		reasonCN, reasonOK := v02OptStr(rawReq, "reason_cn", 240)
		if !reasonOK {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
		}
		clean := map[string]any{
			"action":        "revoke_representation_lease",
			"scope":         scope,
			"operation_key": mintOpKey("desk-v02rm"),
		}
		if leaseID != "" {
			clean["lease_id"] = leaseID
		}
		if reasonCN != "" {
			clean["reason_cn"] = reasonCN
		}
		return clean, 0, nil

	default:
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}
}

func v02CleanImageBase64(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if idx := strings.Index(s, ";base64,"); idx >= 0 && strings.HasPrefix(strings.ToLower(s), "data:") {
		s = strings.TrimSpace(s[idx+len(";base64,"):])
	}
	if len(s) == 0 || len(s) > 6<<20 {
		return ""
	}
	return s
}

func isV02MapUnshared(m map[string]any) bool {
	if m == nil {
		return false
	}
	if privOnly, _ := m["private_only"].(bool); privOnly {
		return true
	}
	if isPriv, _ := m["is_private"].(bool); isPriv {
		return true
	}
	if sh, hasSh := m["shared"].(bool); hasSh && !sh {
		return true
	}
	if swr, hasSwr := m["share_with_room"].(bool); hasSwr && !swr {
		return true
	}
	if swp, hasSwp := m["shared_with_partner"].(bool); hasSwp && !swp {
		return true
	}
	if vis, ok := m["visibility"].(string); ok {
		lv := strings.ToLower(strings.TrimSpace(vis))
		if lv == "subject_only" || lv == "private" || lv == "owner_only" || lv == "solo_only" {
			return true
		}
	}
	return false
}

func v02WalkScrub(v any, extraDrop map[string]bool, dropPathLike bool, depth int) any {
	if v == nil || depth > 64 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		if isV02MapUnshared(val) {
			return nil
		}
		out := make(map[string]any, len(val))
		for k, sub := range val {
			lk := strings.ToLower(strings.TrimSpace(k))
			if isSubjectPrivateKeyForPartner(k) || isV04PrivateKeyName(k, extraDrop) {
				continue
			}
			if dropPathLike && (strings.HasSuffix(lk, "_path") || strings.HasSuffix(lk, "_filepath") || lk == "path" || lk == "filepath") {
				continue
			}
			cleaned := v02WalkScrub(sub, extraDrop, dropPathLike, depth+1)
			if cleaned == nil && sub != nil {
				if _, wasMap := sub.(map[string]any); wasMap {
					continue
				}
			}
			out[k] = cleaned
		}
		for _, sk := range []string{
			"items", "entries", "list", "preferences", "parked_conflicts",
			"open_incubations", "second_order_rules", "palette_studies",
			"reading_uncertainty_marks", "studies", "marks", "options",
		} {
			if sl, ok := out[sk].([]any); ok {
				if _, hasCnt := out["count"]; hasCnt {
					out["count"] = len(sl)
				}
				if _, hasVis := out["visible_count"]; hasVis {
					out["visible_count"] = len(sl)
				}
			}
		}
		return out
	case []any:
		outSlice := make([]any, 0, len(val))
		for _, elem := range val {
			if em, isMap := elem.(map[string]any); isMap && isV02MapUnshared(em) {
				continue
			}
			cleaned := v02WalkScrub(elem, extraDrop, dropPathLike, depth+1)
			if cleaned == nil && elem != nil {
				if _, wasMap := elem.(map[string]any); wasMap {
					continue
				}
			}
			outSlice = append(outSlice, cleaned)
		}
		return outSlice
	default:
		return v
	}
}

// scrubPartnerV02AgencyDepth 强制清空任何残余 regret_reflections / private_* 字段，并过滤未共享的主体私密条目。
func scrubPartnerV02AgencyDepth(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"regret_reflections":  true,
		"regret_reflection":   true,
		"regret_notes":        true,
		"regret_note":         true,
		"regret_count":        true,
		"hidden_regret_count": true,
		"unshared_regrets":    true,
		"private_regrets":     true,
		"hidden_count":        true,
		"private_count":       true,
		"unshared_count":      true,
	}
	cleaned, _ := v02WalkScrub(raw, extraDrop, false, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	cleaned["regret_reflections"] = []any{}
	cleaned["regret_reflections_withheld"] = true
	scrubPartnerV02AgencyClosure(cleaned)
	return scrubPartnerMapDeep(cleaned)
}

// scrubPartnerV02Crossmodal 过滤任何 shared == false 条目，保留经格式校验的共享相册 album_id，并彻底剥离私有路径与原图字节。
func scrubPartnerV02Crossmodal(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"album_artifact_id":  true,
		"private_album_id":   true,
		"source_album_id":    true,
		"album_path":         true,
		"image_path":         true,
		"source_path":        true,
		"file_path":          true,
		"storage_path":       true,
		"local_path":         true,
		"disk_path":          true,
		"artifact_path":      true,
		"raw_path":           true,
		"path":               true,
		"image_base64":       true,
		"raw_image":          true,
		"image_bytes":        true,
		"sha256":             true,
		"regret_reflections": true,
		"hidden_count":       true,
		"private_count":      true,
		"unshared_count":     true,
	}
	cleaned, _ := v02WalkScrub(raw, extraDrop, true, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	for _, boxKey := range []string{"unshown_work_box", "unshown_box"} {
		if rawBox, hasBox := raw[boxKey]; hasBox && rawBox != nil {
			if cleanBox := scrubPartnerV02UnshownBox(rawBox); cleanBox != nil {
				cleaned[boxKey] = cleanBox
			} else {
				delete(cleaned, boxKey)
			}
		}
	}
	sanitizeCrossmodalAlbumIDs(cleaned)
	if notes, ok := cleaned["audio_notes"].([]any); ok {
		cleaned["audio_note_count"] = len(notes)
	}
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	return scrubPartnerMapDeep(cleaned)
}

// scrubPartnerV02CommonGround 清洗共同认知与未目睹挪物投影，彻底移除 PRIVATE_UNSHARED 条目、cognition_summary 与主体内部日志。
func scrubPartnerV02CommonGround(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"private_unshared":   true,
		"cognition_summary":  true,
		"unseen_move_log":    true,
		"regret_reflections": true,
		"hidden_count":       true,
		"private_count":      true,
		"unshared_count":     true,
	}
	cleaned, _ := v02WalkScrub(raw, extraDrop, true, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	if items, ok := cleaned["items"].([]any); ok {
		kept := make([]any, 0, len(items))
		for _, it := range items {
			m, isMap := it.(map[string]any)
			if !isMap {
				continue
			}
			gs, _ := m["ground_status"].(string)
			if strings.EqualFold(strings.TrimSpace(gs), "PRIVATE_UNSHARED") {
				continue
			}
			kept = append(kept, m)
		}
		cleaned["items"] = kept
	}
	scrubPartnerV02CommonGroundClosure(cleaned)
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	return scrubPartnerMapDeep(cleaned)
}

// scrubPartnerV02RecallProjection 清洗回忆清晰度投影，剔除 UNAVAILABLE 原始细节、内部归档路径与私密备注。
func scrubPartnerV02RecallProjection(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"cognition_summary":  true,
		"raw_verbatim":       true,
		"verbatim_text":      true,
		"archive_path":       true,
		"regret_reflections": true,
		"hidden_count":       true,
		"private_count":      true,
		"unshared_count":     true,
	}
	cleaned, _ := v02WalkScrub(raw, extraDrop, true, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	return scrubPartnerMapDeep(cleaned)
}

// scrubPartnerV02RuntimeMigration 纵深清洗运行节奏与迁居旅行箱数据，剥离任何私密备注、密钥或内部路径。
func scrubPartnerV02RuntimeMigration(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	extraDrop := map[string]bool{
		"api_key":            true,
		"secret_key":         true,
		"access_token":       true,
		"private_path":       true,
		"raw_path":           true,
		"regret_reflections": true,
		"hidden_count":       true,
		"private_count":      true,
		"unshared_count":     true,
	}
	cleaned, _ := v02WalkScrub(raw, extraDrop, true, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	// 22 类一年观察与 R0–R5 五维体检属于公开只读投影，明确保留（仅做深度脱敏，不整块丢弃）。
	for _, keepKey := range []string{"annual_decay_matrix_22", "antipuppet_scorecard"} {
		if _, hasClean := cleaned[keepKey]; hasClean {
			continue
		}
		keepMap, isMap := raw[keepKey].(map[string]any)
		if !isMap || isV02MapUnshared(keepMap) {
			continue
		}
		if sub := scrubPartnerMapDeep(keepMap); sub != nil {
			cleaned[keepKey] = sub
		}
	}
	if rawCLR, hasCLR := raw["chatless_life_review"]; hasCLR && rawCLR != nil {
		if cleanCLR := scrubPartnerV02ChatlessReview(rawCLR); cleanCLR != nil {
			cleaned["chatless_life_review"] = cleanCLR
		} else {
			delete(cleaned, "chatless_life_review")
		}
	}
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	return scrubPartnerMapDeep(cleaned)
}

func v02BuildPartnerEnvelope(upDoc map[string]any, aliasKey string, scrubFn func(map[string]any) map[string]any) map[string]any {
	hasDataMap := false
	var rawData map[string]any
	if d, ok := upDoc["data"].(map[string]any); ok && d != nil {
		rawData = d
		hasDataMap = true
	} else {
		cp := make(map[string]any, len(upDoc))
		for k, v := range upDoc {
			if k == "ok" || k == "unavailable" || k == "supported" {
				continue
			}
			cp[k] = v
		}
		rawData = cp
	}
	cleanData := scrubFn(rawData)
	out := map[string]any{
		"ok":          true,
		"unavailable": false,
		"supported":   true,
		"view":        "partner_default",
		"data":        cleanData,
		aliasKey:      cleanData,
	}
	if !hasDataMap {
		for k, v := range cleanData {
			if _, exists := out[k]; !exists {
				out[k] = v
			}
		}
	}
	if st, ok := upDoc["status"].(string); ok && strings.TrimSpace(st) != "" {
		out["status"] = strings.TrimSpace(st)
	}
	return out
}

func v02WriteUpstreamResult(
	w http.ResponseWriter,
	upDoc map[string]any,
	upCode int,
	upErr error,
	unavailReason string,
	aliasKey string,
	scrubFn func(map[string]any) map[string]any,
) {
	if upErr != nil || upCode >= 500 || upDoc == nil {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      unavailReason,
		})
		return
	}
	// 路由级 404（没有这个接口）优雅降级；但业务级 404（带明确 reason_code）必须如实透传。
	if upCode == http.StatusNotFound {
		routeRC, _ := upDoc["reason_code"].(string)
		lrc := strings.ToUpper(strings.TrimSpace(routeRC))
		if lrc == "" || lrc == "NOT_FOUND" || lrc == "ROUTE_NOT_FOUND" {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          false,
				"unavailable": true,
				"supported":   false,
				"reason":      unavailReason,
			})
			return
		}
	}
	if okFlag, hasOk := upDoc["ok"].(bool); hasOk && !okFlag {
		rc, _ := upDoc["reason"].(string)
		if strings.TrimSpace(rc) == "" {
			rc, _ = upDoc["reason_code"].(string)
		}
		if strings.TrimSpace(rc) == "" {
			rc = "UPSTREAM_REJECTED"
		}
		statusOut := http.StatusOK
		if upCode == http.StatusBadRequest || upCode == http.StatusForbidden || upCode == http.StatusConflict || upCode == http.StatusTooManyRequests {
			statusOut = upCode
		}
		errOut := map[string]any{
			"ok":     false,
			"reason": rc,
		}
		if rcode, ok := upDoc["reason_code"].(string); ok && strings.TrimSpace(rcode) != "" {
			errOut["reason_code"] = strings.TrimSpace(rcode)
		}
		writePartnerV07JSON(w, statusOut, scrubFn(errOut))
		return
	}
	writePartnerV07JSON(w, http.StatusOK, v02BuildPartnerEnvelope(upDoc, aliasKey, scrubFn))
}

func v02ExtractAction(rawReq map[string]any) (string, bool) {
	rawAct, exists := rawReq["action"]
	if !exists || rawAct == nil {
		return "", true
	}
	actStr, ok := rawAct.(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(actStr), true
}

func (d *Desktop) registerV02DeepRoutes(mux *http.ServeMux) {
	// -- 1. 0.2 品味饱和、搁置拉扯、开放孵化与二阶小规矩 (/api/v07/v02-agency-depth) --
	const agencyUnavailReason = "品味与心事模块暂未连接"
	mux.HandleFunc("/api/v07/v02-agency-depth", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      agencyUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v02/agency-depth", 5*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, agencyUnavailReason, "agency_depth", scrubPartnerV02AgencyDepth)
			return

		case http.MethodPost:
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 128*1024, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			act, typeOK := v02ExtractAction(rawReq)
			if !typeOK || act == "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_ACTION", "reason": "MISSING_ACTION"})
				return
			}
			if isV02DeepSubjectOnlyAction(act) {
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"})
				return
			}

			var cleanPayload map[string]any
			switch act {
			case "offer_low_cost_option":
				domain := v02CleanStr(rawReq["domain"], 80)
				optTitle := v02CleanStr(rawReq["option_title"], 160)
				if domain == "" || optTitle == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "offer_low_cost_option",
					"domain":        domain,
					"option_title":  optTitle,
					"operation_key": mintOpKey("desk-v02ad"),
				}
				if note := v02CleanStr(rawReq["note"], 300); note != "" {
					cleanPayload["note"] = note
				}

			case "propose_shared_gentle_rule":
				title := v02CleanStr(rawReq["title"], 160)
				trigWin := v02CleanStr(rawReq["trigger_window"], 120)
				if title == "" || trigWin == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":         "propose_shared_gentle_rule",
					"title":          title,
					"trigger_window": trigWin,
					"operation_key":  mintOpKey("desk-v02ad"),
				}
				if rsn := v02CleanStr(rawReq["reason_cn"], 300); rsn != "" {
					cleanPayload["reason_cn"] = rsn
				}

			case "share_incubation_clue":
				clueText := v02CleanStr(rawReq["clue_text"], 400)
				if clueText == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "share_incubation_clue",
					"clue_text":     clueText,
					"operation_key": mintOpKey("desk-v02ad"),
				}
				if qid := v02CleanStr(rawReq["question_id"], 96); qid != "" {
					cleanPayload["question_id"] = qid
				}
				if topic := v02CleanStr(rawReq["topic"], 160); topic != "" {
					cleanPayload["topic"] = topic
				}

			case "share_inquiry_clue":
				inquiryID, idOK := v08CleanRequiredStr(rawReq["inquiry_id"], 1, 96)
				clueText, clueOK := v08CleanRequiredStr(rawReq["clue_text"], 1, 160)
				if !idOK || !clueOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "share_inquiry_clue",
					"inquiry_id":    inquiryID,
					"clue_text":     clueText,
					"operation_key": mintOpKey("desk-v02ad"),
				}

			case "withdraw_partner_option":
				optID := v02CleanStr(rawReq["option_id"], 96)
				if optID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "withdraw_partner_option",
					"option_id":     optID,
					"operation_key": mintOpKey("desk-v02ad"),
				}

			case "propose_commitment_tradeoff":
				respID, respIDOK := v02OptStr(rawReq, "resp_id", 96)
				if !respIDOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				respTitle, rtOK := v08CleanRequiredStr(rawReq["resp_title"], 1, 160)
				newValCN, nvOK := v08CleanRequiredStr(rawReq["new_value_cn"], 1, 240)
				conflictNoteCN, cnOK := v08CleanRequiredStr(rawReq["conflict_note_cn"], 1, 320)
				if !rtOK || !nvOK || !cnOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				suggestedDecision := "rescale_with_partner"
				if rawDec, hasDec := rawReq["suggested_decision"]; hasDec && rawDec != nil {
					decStr, ok := rawDec.(string)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SUGGESTED_DECISION"})
						return
					}
					decNorm := strings.ToLower(strings.TrimSpace(decStr))
					switch decNorm {
					case "keep_and_adapt", "rescale_with_partner", "hand_off_and_retire":
						suggestedDecision = decNorm
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SUGGESTED_DECISION"})
						return
					}
				}
				cleanPayload = map[string]any{
					"action":             "propose_commitment_tradeoff",
					"resp_title":         respTitle,
					"new_value_cn":       newValCN,
					"conflict_note_cn":   conflictNoteCN,
					"suggested_decision": suggestedDecision,
					"operation_key":      mintOpKey("desk-v02ad"),
				}
				if respID != "" {
					cleanPayload["resp_id"] = respID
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
					"reason":      agencyUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v02/agency-depth", cleanPayload, 6*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, agencyUnavailReason, "agency_depth", scrubPartnerV02AgencyDepth)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	})

	// -- 2. 0.2 真读图像素取色板、双人试色窗与阅读存疑标记 (/api/v07/v02-crossmodal) --
	const crossmodalUnavailReason = "跨模态色板与试色窗模块暂未连接"
	mux.HandleFunc("/api/v07/v02-crossmodal", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      crossmodalUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v02/crossmodal", 5*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, crossmodalUnavailReason, "crossmodal", scrubPartnerV02Crossmodal)
			return

		case http.MethodPost:
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 6<<20, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			act, typeOK := v02ExtractAction(rawReq)
			if !typeOK || act == "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_ACTION", "reason": "MISSING_ACTION"})
				return
			}
			if isV02DeepSubjectOnlyAction(act) {
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"})
				return
			}

			var cleanPayload map[string]any
			switch act {
			case "analyze_image_palette":
				title := v02CleanStr(rawReq["title"], 160)
				imgB64 := v02CleanImageBase64(rawReq["image_base64"])
				albumID := v02CleanStr(rawReq["album_id"], 128)
				if albumID != "" && (!validV02RequestAlbumIDRe.MatchString(albumID) || strings.Contains(albumID, "..")) {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ALBUM_ID"})
					return
				}
				if title == "" || (imgB64 == "" && albumID == "") {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":          "analyze_image_palette",
					"title":           title,
					"share_with_room": true,
					"operation_key":   mintOpKey("desk-v02cm"),
				}
				if imgB64 != "" {
					cleanPayload["image_base64"] = imgB64
				}
				if albumID != "" {
					cleanPayload["album_id"] = albumID
				}
				if workID := v02CleanStr(rawReq["work_id"], 96); workID != "" {
					cleanPayload["work_id"] = workID
				}

			case "try_color_swatches":
				rawSw, ok := rawReq["swatches"].([]any)
				if !ok || len(rawSw) < 1 || len(rawSw) > 3 {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SWATCHES"})
					return
				}
				cleanSwatches := make([]string, 0, len(rawSw))
				for _, item := range rawSw {
					switch sv := item.(type) {
					case string:
						hexVal := strings.TrimSpace(sv)
						if !validV02HexColorRe.MatchString(hexVal) {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SWATCH_HEX"})
							return
						}
						cleanSwatches = append(cleanSwatches, strings.ToUpper(hexVal))
					case map[string]any:
						hexVal := v02CleanStr(sv["hex"], 16)
						if hexVal == "" {
							hexVal = v02CleanStr(sv["color"], 16)
						}
						if !validV02HexColorRe.MatchString(hexVal) {
							writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SWATCH_HEX"})
							return
						}
						if rawLbl, hasLbl := sv["label"]; hasLbl && rawLbl != nil {
							if _, isStr := rawLbl.(string); !isStr {
								writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SWATCH_LABEL"})
								return
							}
						}
						cleanSwatches = append(cleanSwatches, strings.ToUpper(hexVal))
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SWATCHES"})
						return
					}
				}
				cleanPayload = map[string]any{
					"action":        "try_color_swatches",
					"swatches":      cleanSwatches,
					"operation_key": mintOpKey("desk-v02cm"),
				}
				if noteCN := v02CleanStr(rawReq["note_cn"], 240); noteCN != "" {
					cleanPayload["note_cn"] = noteCN
				}

			case "clear_color_trial_pad":
				cleanPayload = map[string]any{
					"action":        "clear_color_trial_pad",
					"operation_key": mintOpKey("desk-v02cm"),
				}

			case "mark_reading_uncertain":
				bookTitle := v02CleanStr(rawReq["book_title"], 160)
				passageHint := v02CleanStr(rawReq["passage_hint"], 300)
				pageVal, pageOK := v02StrictIntRange(rawReq["page"], 1, 100000)
				if bookTitle == "" || passageHint == "" || !pageOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_OR_INVALID_READING_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "mark_reading_uncertain",
					"book_title":    bookTitle,
					"passage_hint":  passageHint,
					"page":          pageVal,
					"operation_key": mintOpKey("desk-v02cm"),
				}
				if markID := v02CleanStr(rawReq["mark_id"], 96); markID != "" {
					cleanPayload["mark_id"] = markID
				}
				if st := v02CleanStr(rawReq["state"], 48); st != "" {
					cleanPayload["state"] = st
				}

			case "curate_shared_collection":
				itemID, itemIDOK := v02OptStr(rawReq, "item_id", 96)
				title, titleOK := v02OptStr(rawReq, "title", 160)
				srcRef, srcRefOK := v02OptStr(rawReq, "source_ref", 240)
				noteCN, noteOK := v02OptStr(rawReq, "note_cn", 200)
				if !itemIDOK || !titleOK || !srcRefOK || !noteOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				if itemID == "" && title == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "curate_shared_collection",
					"operation_key": mintOpKey("desk-v02cm"),
				}
				if itemID != "" {
					cleanPayload["item_id"] = itemID
				}
				if title != "" {
					cleanPayload["title"] = title
				}
				if rawKind, hasKind := rawReq["source_kind"]; hasKind && rawKind != nil {
					kindStr, ok := rawKind.(string)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SOURCE_KIND"})
						return
					}
					kindNorm := strings.ToLower(strings.TrimSpace(kindStr))
					switch kindNorm {
					case "link", "article", "image", "song", "album_media", "note", "book", "photo":
						cleanPayload["source_kind"] = kindNorm
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SOURCE_KIND"})
						return
					}
				}
				if srcRef != "" {
					cleanPayload["source_ref"] = srcRef
				}
				if rawStatus, hasStatus := rawReq["status"]; hasStatus && rawStatus != nil {
					stStr, ok := rawStatus.(string)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_COLLECTION_STATUS"})
						return
					}
					stNorm := strings.ToLower(strings.TrimSpace(stStr))
					switch stNorm {
					case "fresh", "revisited", "stale_source", "resting", "archived":
						cleanPayload["status"] = stNorm
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_COLLECTION_STATUS"})
						return
					}
				}
				if noteCN != "" {
					cleanPayload["note_cn"] = noteCN
				}

			case "ingest_audio_note":
				var errCode int
				var errDoc map[string]any
				cleanPayload, errCode, errDoc = buildV02IngestAudioNotePayload(rawReq)
				if errDoc != nil {
					writePartnerV07JSON(w, errCode, errDoc)
					return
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
					"reason":      crossmodalUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v02/crossmodal", cleanPayload, 8*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, crossmodalUnavailReason, "crossmodal", scrubPartnerV02Crossmodal)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	})

	// -- 3. 0.2 省电休眠、唤醒合并、今日能力与迁居旅行箱 (/api/v07/v02-runtime-migration & /api/v02/governance) --
	const runtimeUnavailReason = "运行节律与迁居模块暂未连接"
	writeRuntimeGovernanceResult := func(w http.ResponseWriter, upDoc map[string]any, upCode int, upErr error) {
		if upErr != nil || upCode >= 500 || upDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          false,
				"unavailable": true,
				"supported":   false,
				"reason":      runtimeUnavailReason,
			})
			return
		}
		// 路由级 404（没有这个接口）优雅降级；业务级 404（带具体 reason_code 如 RECHECK_PACK_NOT_FOUND）如实透传 404。
		if upCode == http.StatusNotFound {
			routeRC, _ := upDoc["reason_code"].(string)
			lrc := strings.ToUpper(strings.TrimSpace(routeRC))
			if lrc == "" || lrc == "NOT_FOUND" || lrc == "ROUTE_NOT_FOUND" {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      runtimeUnavailReason,
				})
				return
			}
			rc, _ := upDoc["reason"].(string)
			if strings.TrimSpace(rc) == "" {
				rc = strings.TrimSpace(routeRC)
			}
			errOut := map[string]any{
				"ok":          false,
				"reason":      rc,
				"reason_code": strings.TrimSpace(routeRC),
			}
			writePartnerV07JSON(w, http.StatusNotFound, scrubPartnerV02RuntimeMigration(errOut))
			return
		}
		if okFlag, hasOk := upDoc["ok"].(bool); hasOk && !okFlag {
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, runtimeUnavailReason, "runtime_migration", scrubPartnerV02RuntimeMigration)
			return
		}
		out := v02BuildPartnerEnvelope(upDoc, "runtime_migration", scrubPartnerV02RuntimeMigration)
		out["governance"] = out["data"]
		writePartnerV07JSON(w, http.StatusOK, out)
	}

	runtimeMigrationAndGovernanceHandler := func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      runtimeUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v02/runtime-migration", 5*time.Second)
			writeRuntimeGovernanceResult(w, upDoc, upCode, upErr)
			return

		case http.MethodPost:
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 128*1024, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			act, typeOK := v02ExtractAction(rawReq)
			if !typeOK || act == "" {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_ACTION", "reason": "MISSING_ACTION"})
				return
			}
			if isV02DeepSubjectOnlyAction(act) {
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"})
				return
			}

			var cleanPayload map[string]any
			switch act {
			case "set_budget_mode":
				modeRaw := v02CleanStr(rawReq["mode"], 48)
				mode := strings.ToUpper(modeRaw)
				switch mode {
				case "NORMAL", "LOW_BUDGET_CONSERVATION", "DORMANT_NO_COGNITION":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_BUDGET_MODE"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "set_budget_mode",
					"mode":          mode,
					"operation_key": mintOpKey("desk-v02rm"),
				}
				if rawPct, hasPct := rawReq["budget_scale_pct"]; hasPct && rawPct != nil {
					pct, ok := v02StrictIntRange(rawPct, 1, 100)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_BUDGET_SCALE_PCT"})
						return
					}
					cleanPayload["budget_scale_pct"] = pct
				}
				if rsn := v02CleanStr(rawReq["reason_cn"], 240); rsn != "" {
					cleanPayload["reason_cn"] = rsn
				}

			case "record_carrier_check":
				modelID := v02CleanStr(rawReq["model_id"], 160)
				if modelID == "" {
					modelID = v02CleanStr(rawReq["new_model"], 160)
				}
				if modelID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_MODEL_ID"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "record_carrier_check",
					"model_id":      modelID,
					"operation_key": mintOpKey("desk-v02rm"),
				}
				if cname := v02CleanStr(rawReq["carrier_name"], 120); cname != "" {
					cleanPayload["carrier_name"] = cname
				}
				if rawPrev, hasPrev := rawReq["preview_available"]; hasPrev && rawPrev != nil {
					pv, ok := rawPrev.(bool)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PREVIEW_AVAILABLE"})
						return
					}
					cleanPayload["preview_available"] = pv
				}

			case "pack_selective_suitcase":
				pm := strings.ToLower(v02CleanStr(rawReq["profile_mode"], 48))
				switch pm {
				case "records_only", "records_and_objects", "full_practice", "selective_practice":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PROFILE_MODE"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "pack_selective_suitcase",
					"profile_mode":  pm,
					"operation_key": mintOpKey("desk-v02rm"),
				}
				if rawKS, hasKS := rawReq["keep_skill_ids"]; hasKS && rawKS != nil {
					var cleanSkills []string
					seen := map[string]bool{}
					switch kv := rawKS.(type) {
					case []any:
						for i, item := range kv {
							if i >= 32 {
								break
							}
							s, ok := item.(string)
							if !ok {
								writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_KEEP_SKILL_IDS"})
								return
							}
							if ts := v04TruncateRunes(s, 80); ts != "" && !seen[ts] {
								seen[ts] = true
								cleanSkills = append(cleanSkills, ts)
							}
						}
					case string:
						for _, part := range strings.FieldsFunc(kv, func(r rune) bool {
							return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n'
						}) {
							if ts := v04TruncateRunes(part, 80); ts != "" && !seen[ts] {
								seen[ts] = true
								cleanSkills = append(cleanSkills, ts)
							}
							if len(cleanSkills) >= 32 {
								break
							}
						}
					default:
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_KEEP_SKILL_IDS"})
						return
					}
					if len(cleanSkills) > 0 {
						cleanPayload["keep_skill_ids"] = cleanSkills
					}
				}
				if lbn := v02CleanStr(rawReq["leave_behind_note"], 300); lbn != "" {
					cleanPayload["leave_behind_note"] = lbn
				}

			case "coalesce_probe":
				fam := v02CleanStr(rawReq["family"], 80)
				sumCN := v02CleanStr(rawReq["summary_cn"], 240)
				if fam == "" || sumCN == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "coalesce_probe",
					"family":        fam,
					"summary_cn":    sumCN,
					"operation_key": mintOpKey("desk-v02rm"),
				}
				if rawCtrl, hasCtrl := rawReq["is_control"]; hasCtrl && rawCtrl != nil {
					cv, ok := rawCtrl.(bool)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_IS_CONTROL"})
						return
					}
					cleanPayload["is_control"] = cv
				}

			case "request_skill_migration_recheck":
				methodID, midOK := v08CleanRequiredStr(rawReq["method_id"], 1, 96)
				scopeKey, scopeOK := v02OptStr(rawReq, "scope_key", 160)
				noteCN, noteOK := v02OptStr(rawReq, "note_cn", 300)
				if !scopeOK || !noteOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				if !midOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "request_skill_migration_recheck",
					"method_id":     methodID,
					"operation_key": mintOpKey("desk-v02rm"),
				}
				if scopeKey != "" {
					cleanPayload["scope_key"] = scopeKey
				}
				if noteCN != "" {
					cleanPayload["note_cn"] = noteCN
				}

			case "start_model_preference_recheck":
				fromModel, fromOK := v02OptStr(rawReq, "from_model_id", 160)
				toModel, toOK := v02OptStr(rawReq, "to_model_id", 160)
				noteCN, noteOK := v02OptStr(rawReq, "note_cn", 300)
				if !fromOK || !toOK || !noteOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "start_model_preference_recheck",
					"operation_key": mintOpKey("desk-v02rm"),
				}
				if fromModel != "" {
					cleanPayload["from_model_id"] = fromModel
				}
				if toModel != "" {
					cleanPayload["to_model_id"] = toModel
				}
				if noteCN != "" {
					cleanPayload["note_cn"] = noteCN
				}

			case "record_preference_recheck_answer":
				recheckID, ridOK := v08CleanRequiredStr(rawReq["recheck_id"], 1, 96)
				itemID, iidOK := v08CleanRequiredStr(rawReq["item_id"], 1, 96)
				ansCN, ansOK := v08CleanRequiredStr(rawReq["post_switch_answer_cn"], 1, 400)
				noteCN, noteOK := v02OptStr(rawReq, "note_cn", 300)
				if !noteOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"})
					return
				}
				if !ridOK || !iidOK || !ansOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				rawAlign, hasAlign := rawReq["alignment"]
				if !hasAlign || rawAlign == nil {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				alignStr, alignIsStr := rawAlign.(string)
				if !alignIsStr {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ALIGNMENT"})
					return
				}
				alignNorm := strings.ToUpper(strings.TrimSpace(alignStr))
				switch alignNorm {
				case "ALIGNED", "SHIFTED", "KEPT_NEW_PREFERENCE":
				default:
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ALIGNMENT"})
					return
				}
				cleanPayload = map[string]any{
					"action":                "record_preference_recheck_answer",
					"recheck_id":            recheckID,
					"item_id":               itemID,
					"post_switch_answer_cn": ansCN,
					"alignment":             alignNorm,
					"operation_key":         mintOpKey("desk-v02rm"),
				}
				if noteCN != "" {
					cleanPayload["note_cn"] = noteCN
				}
				if rawFin, hasFin := rawReq["finalize"]; hasFin && rawFin != nil {
					finBool, ok := rawFin.(bool)
					if !ok {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FINALIZE"})
						return
					}
					cleanPayload["finalize"] = finBool
				}

			case "log_partner_taste_observation":
				domain, domOK := v08CleanRequiredStr(rawReq["domain"], 1, 80)
				obsCN, obsOK := v08CleanRequiredStr(rawReq["observation_cn"], 1, 360)
				if !domOK || !obsOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":         "log_partner_taste_observation",
					"domain":         domain,
					"observation_cn": obsCN,
					"operation_key":  mintOpKey("desk-v02rm"),
				}

			case "configure_proactive_outbound",
				"acknowledge_or_cancel_proactive_message",
				"prepare_dignified_retirement",
				"cancel_dignified_retirement",
				"confirm_dignified_retirement",
				"revoke_representation_lease":
				var errCode int
				var errDoc map[string]any
				cleanPayload, errCode, errDoc = buildV02RuntimeClosurePayload(act, rawReq)
				if errDoc != nil {
					writePartnerV07JSON(w, errCode, errDoc)
					return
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
					"reason":      runtimeUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v02/runtime-migration", cleanPayload, 6*time.Second)
			writeRuntimeGovernanceResult(w, upDoc, upCode, upErr)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	}
	mux.HandleFunc("/api/v07/v02-runtime-migration", runtimeMigrationAndGovernanceHandler)
	mux.HandleFunc("/api/v02/governance", runtimeMigrationAndGovernanceHandler)
	mux.HandleFunc("/api/v07/v02-governance", runtimeMigrationAndGovernanceHandler)

	// -- 4. 0.2 共同认知账本与未目睹挪物伴侣澄清 (/api/v07/v02-common-ground) --
	const commonGroundUnavailReason = "共同认知模块暂未连接"
	mux.HandleFunc("/api/v07/v02-common-ground", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      commonGroundUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v02/common-ground", 5*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, commonGroundUnavailReason, "common_ground", scrubPartnerV02CommonGround)
			return

		case http.MethodPost:
			var rawReq map[string]any
			if !decodeStrictJSONObject(w, r, 64*1024, &rawReq) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "BAD_JSON", "reason": "BAD_JSON"})
				return
			}
			act, typeOK := v02ExtractAction(rawReq)
			if !typeOK {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "MISSING_ACTION", "reason": "MISSING_ACTION"})
				return
			}
			if act == "" {
				act = "partner_clarify"
			}
			if isV02ClosureSubjectOnlyAction(act) {
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"})
				return
			}

			var primaryPayload map[string]any
			var fallbackPayload map[string]any

			switch act {
			case "supply_missed_moment_material", "revise_own_decision_rationale", "submit_async_coauthor_contribution":
				var errCode int
				var errDoc map[string]any
				primaryPayload, errCode, errDoc = buildV02ClosureCommonGroundPayload(act, rawReq)
				if errDoc != nil {
					writePartnerV07JSON(w, errCode, errDoc)
					return
				}

			case "partner_clarify":
				itemID := v02CleanStr(rawReq["item_id"], 96)
				objectID := v02CleanStr(rawReq["object_id"], 96)
				spot := v02CleanStr(rawReq["partner_told_spot"], 160)
				if spot == "" {
					spot = v02CleanStr(rawReq["spot"], 160)
				}
				if spot == "" {
					spot = v02CleanStr(rawReq["new_spot"], 160)
				}
				revisedSummary := v02CleanStr(rawReq["revised_summary"], 400)
				if revisedSummary == "" {
					revisedSummary = v02CleanStr(rawReq["clarification"], 400)
				}
				note := v02CleanStr(rawReq["note"], 400)
				deliveryState := strings.ToUpper(v02CleanStr(rawReq["delivery_state"], 48))
				if deliveryState == "" {
					deliveryState = "AGREED"
				}
				if itemID == "" && objectID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				primaryPayload = map[string]any{
					"action": "partner_clarify",
				}
				if itemID != "" {
					primaryPayload["item_id"] = itemID
				}
				if objectID != "" {
					primaryPayload["object_id"] = objectID
				}
				if spot != "" {
					primaryPayload["partner_told_spot"] = spot
				}
				if revisedSummary != "" {
					primaryPayload["revised_summary"] = revisedSummary
				}
				if note != "" {
					primaryPayload["note"] = note
				}
				primaryPayload["delivery_state"] = deliveryState

				if objectID != "" && spot != "" {
					fallbackPayload = map[string]any{
						"action":            "resolve_unseen_move_with_partner",
						"object_id":         objectID,
						"partner_told_spot": spot,
					}
				} else if itemID != "" && revisedSummary != "" {
					fallbackPayload = map[string]any{
						"action":          "revise_shared_plan",
						"item_id":         itemID,
						"revised_summary": revisedSummary,
					}
				} else if itemID != "" {
					fallbackPayload = map[string]any{
						"action":         "advance_communication_receipt",
						"item_id":        itemID,
						"delivery_state": deliveryState,
					}
				}

			case "resolve_unseen_move_with_partner":
				objectID := v02CleanStr(rawReq["object_id"], 96)
				spot := v02CleanStr(rawReq["partner_told_spot"], 160)
				if spot == "" {
					spot = v02CleanStr(rawReq["spot"], 160)
				}
				if objectID == "" || spot == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				primaryPayload = map[string]any{
					"action":            "resolve_unseen_move_with_partner",
					"object_id":         objectID,
					"partner_told_spot": spot,
				}

			case "advance_communication_receipt":
				itemID := v02CleanStr(rawReq["item_id"], 96)
				deliveryState := strings.ToUpper(v02CleanStr(rawReq["delivery_state"], 48))
				if deliveryState == "" {
					deliveryState = "AGREED"
				}
				if itemID == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				primaryPayload = map[string]any{
					"action":         "advance_communication_receipt",
					"item_id":        itemID,
					"delivery_state": deliveryState,
				}

			case "revise_shared_plan":
				itemID := v02CleanStr(rawReq["item_id"], 96)
				revSum := v02CleanStr(rawReq["revised_summary"], 400)
				if itemID == "" || revSum == "" {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				primaryPayload = map[string]any{
					"action":          "revise_shared_plan",
					"item_id":         itemID,
					"revised_summary": revSum,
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
					"reason":      commonGroundUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v02/common-ground", primaryPayload, 5*time.Second)
			if fallbackPayload != nil && upErr == nil && upDoc != nil && upDoc["ok"] == false {
				rc, _ := upDoc["reason_code"].(string)
				if rc == "" {
					rc, _ = upDoc["error_code"].(string)
				}
				if strings.Contains(strings.ToUpper(rc), "UNKNOWN") || upCode == http.StatusBadRequest {
					upDoc, upCode, upErr = d.phonePostPartnerCSRFJSON("/api/phone/v02/common-ground", fallbackPayload, 5*time.Second)
				}
			}
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, commonGroundUnavailReason, "common_ground", scrubPartnerV02CommonGround)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	})

	// -- 5. 0.2 四级回忆清晰度只读投影 (/api/v07/v02-recall-projection) --
	const recallProjUnavailReason = "回忆清晰度投影模块暂未连接"
	mux.HandleFunc("/api/v07/v02-recall-projection", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
			return
		}
		if !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":          false,
				"unavailable": true,
				"supported":   false,
				"reason":      recallProjUnavailReason,
			})
			return
		}
		upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v02/recall-projection", 5*time.Second)
		v02WriteUpstreamResult(w, upDoc, upCode, upErr, recallProjUnavailReason, "recall_projection", scrubPartnerV02RecallProjection)
	})
}
