package main

// v02_honest_ux.go：0.2 诚实界面与伴侣侧边界网关 (/api/v07/v02-honest-ux -> /api/phone/v02/honest-ux)
//   - GET：零主体凭据读取上游；离线或 404 时如实返回 unavailable（绝不伪造 ok:true）；
//     深度剥离 private_drafts / raw_secret_text / internal_lease_token / 未共享时期与废料碎片等主体隐私。
//   - POST：强制校验 X-Nyairo-CSRF；严格拦截主体独占动作（403 FORBIDDEN_PARTNER_ACTION）；
//     仅放行 4 个伴侣安全动作，从零重建载荷并强制 actor_side="partner" 与新铸 operation_key。

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	v02HonestUXRoute         = "/api/v07/v02-honest-ux"
	v02HonestUXUpstreamPath  = "/api/phone/v02/honest-ux"
	v02HonestUXUnavailReason = "诚实状态与边界模块暂未连接"
)

// v02HonestUXSubjectOnlyActions 列出必须由伴侣桌面网关直接 403 拦截的主体独占动作。
var v02HonestUXSubjectOnlyActions = map[string]bool{
	"explicit_import_representation": true,
	"approve_pending_forget_hold":    true,
	"record_period_snapshot":         true,
	"salvage_work_scrap":             true,
	"simplify_personal_tool":         true,
}

var v02HonestUXAllowedScaleModes = map[string]bool{
	"light_relay":        true,
	"co_presence":        true,
	"async_checkin":      true,
	"pause_without_debt": true,
	"paused_no_debt":     true,
	"quiet_checkin":      true,
}

var v02HonestUXAllowedTargetDomains = map[string]bool{
	"episode":      true,
	"period":       true,
	"draft":        true,
	"conversation": true,
	"all_derived":  true,
	"unsure":       true,
}

var v02HonestUXAllowedForgetScopeChoices = map[string]bool{
	"last_turn":               true,
	"single_turn":             true,
	"current_topic":           true,
	"whole_topic":             true,
	"session_segment":         true,
	"time_window":             true,
	"all_related_derivations": true,
	"cancel_hold":             true,
}

var v02HonestUXAllowedRepStates = map[string]bool{
	"CURRENT":  true,
	"MISSING":  true,
	"DIVERGED": true,
	"UNBOUND":  true,
}

// registerV02HonestUXRoutes 注册 0.2 诚实 UX 伴侣网关路由。
func (d *Desktop) registerV02HonestUXRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc(v02HonestUXRoute, d.handleV02HonestUX)
}

// isV02HonestUXPrivateKey 判断键名是否属于主体私密、内部租约或敏感原文回显字段。
func isV02HonestUXPrivateKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if lk == "" {
		return false
	}
	if isV02ClosureSensitiveKey(k, true, true) {
		return true
	}
	switch lk {
	case "private_drafts",
		"raw_secret_text",
		"internal_lease_token",
		"lease_token",
		"unshared_periods",
		"unshared_scraps",
		"private_periods",
		"private_scraps",
		"sensitive_content",
		"secret_text",
		"deleted_excerpt",
		"tombstone_plaintext",
		"original_text",
		"matched_quote":
		return true
	}
	return strings.HasSuffix(lk, "_lease_token") ||
		strings.HasSuffix(lk, "_secret_text") ||
		strings.Contains(lk, "lease_token") ||
		strings.Contains(lk, "raw_secret")
}

// isV02HonestUXItemShared 判断 period / scrap 等列表项是否显式授权伴侣可见。
// 必须显式 shared == true（或 shared_with_partner == true），且未命中任何未共享/私密标记。
func isV02HonestUXItemShared(m map[string]any) bool {
	if m == nil || isV02MapUnshared(m) || v08IsPrivateEntry(m) {
		return false
	}
	if sh, ok := m["shared"].(bool); ok {
		return sh
	}
	if swp, ok := m["shared_with_partner"].(bool); ok {
		return swp
	}
	return false
}

// scrubV02HonestUXValue 递归清理响应值中的主体私密字段、本地路径与未共享条目。
func scrubV02HonestUXValue(v any, requireExplicitShared bool, depth int) any {
	if v == nil || depth > 64 {
		return nil
	}
	switch val := v.(type) {
	case map[string]any:
		if isV02MapUnshared(val) || v08IsPrivateEntry(val) {
			return nil
		}
		out := make(map[string]any, len(val))
		for k, sub := range val {
			lk := strings.ToLower(strings.TrimSpace(k))
			if isV02HonestUXPrivateKey(k) {
				continue
			}
			childRequireShared := requireExplicitShared
			switch lk {
			case "periods", "period_snapshots", "p12_periods", "scraps", "work_scraps", "salvaged_scraps", "salvaged_scrap_folder", "personal_tools":
				childRequireShared = true
			}
			cleaned := scrubV02HonestUXValue(sub, childRequireShared, depth+1)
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
			if em, isMap := elem.(map[string]any); isMap {
				if requireExplicitShared {
					if !isV02HonestUXItemShared(em) {
						continue
					}
				} else if isV02MapUnshared(em) || v08IsPrivateEntry(em) {
					continue
				}
			}
			cleaned := scrubV02HonestUXValue(elem, false, depth+1)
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

// scrubPartnerV02HonestUX 对上游返回的诚实 UX 数据做伴侣视角纵深脱敏。
func scrubPartnerV02HonestUX(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := scrubV02HonestUXValue(raw, false, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	for _, k := range []string{
		"private_drafts",
		"raw_secret_text",
		"internal_lease_token",
		"unshared_periods",
		"unshared_scraps",
		"private_periods",
		"private_scraps",
		"active_unknown_reservation_ids",
	} {
		delete(cleaned, k)
	}
	if _, hasCrash := cleaned["crash_reconciler_summary"]; hasCrash {
		cleaned["crash_reconciler_summary"] = map[string]any{
			"perspective_redacted":      true,
			"db_exists":                 false,
			"total_actions":             0,
			"unknown_actions":           0,
			"quiesced_unresolved":       0,
			"pending_actions":           0,
			"succeeded_actions":         0,
			"failed_actions":            0,
			"partial_compound_actions":  0,
			"active_writer_epoch":       0,
		}
	}
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	return scrubPartnerMapDeep(cleaned)
}

func v02HonestUXUnavailablePayload() map[string]any {
	return map[string]any{
		"ok":               false,
		"unavailable":      true,
		"read_failed":      false,
		"supported":        false,
		"status":           "unavailable",
		"epistemic_status": "UNKNOWN",
		"reason":           v02HonestUXUnavailReason,
	}
}

func v02HonestUXReadFailedPayload(reasonCode string) map[string]any {
	rc := strings.TrimSpace(reasonCode)
	if rc == "" {
		rc = "UPSTREAM_READ_FAILED"
	}
	return map[string]any{
		"ok":               false,
		"unavailable":      false,
		"read_failed":      true,
		"supported":        true,
		"status":           "read_failed",
		"epistemic_status": "UNVERIFIED",
		"reason_code":      rc,
		"reason":           "状态读取未完成，暂无法核实",
	}
}

func v02HonestUXWriteResult(w http.ResponseWriter, upDoc map[string]any, upCode int, upErr error) {
	if upErr != nil && upCode == 0 {
		writePartnerV07JSON(w, http.StatusOK, v02HonestUXUnavailablePayload())
		return
	}
	if upDoc == nil && upCode >= 400 && upCode < 500 {
		if upCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, v02HonestUXUnavailablePayload())
			return
		}
		statusOut := upCode
		if statusOut != http.StatusBadRequest && statusOut != http.StatusForbidden && statusOut != http.StatusConflict {
			statusOut = http.StatusBadRequest
		}
		rc := fmt.Sprintf("HTTP_%d", upCode)
		writePartnerV07JSON(w, statusOut, map[string]any{
			"ok":          false,
			"http_status": upCode,
			"reason_code": rc,
			"reason":      rc,
		})
		return
	}
	if upErr != nil || upCode >= 500 || upDoc == nil {
		writePartnerV07JSON(w, http.StatusOK, v02HonestUXReadFailedPayload("UPSTREAM_READ_FAILED"))
		return
	}
	if upCode == http.StatusNotFound {
		routeRC, _ := upDoc["reason_code"].(string)
		lrc := strings.ToUpper(strings.TrimSpace(routeRC))
		if lrc == "" || lrc == "NOT_FOUND" || lrc == "ROUTE_NOT_FOUND" {
			writePartnerV07JSON(w, http.StatusOK, v02HonestUXUnavailablePayload())
			return
		}
	}
	if unavail, hasUnavail := upDoc["unavailable"].(bool); hasUnavail && unavail {
		out := v02HonestUXUnavailablePayload()
		if rsn, ok := upDoc["reason"].(string); ok && strings.TrimSpace(rsn) != "" {
			out["reason"] = v04TruncateRunes(rsn, 160)
		}
		writePartnerV07JSON(w, http.StatusOK, out)
		return
	}
	if st, ok := upDoc["status"].(string); ok && strings.EqualFold(strings.TrimSpace(st), "unavailable") {
		writePartnerV07JSON(w, http.StatusOK, v02HonestUXUnavailablePayload())
		return
	}
	if okFlag, hasOk := upDoc["ok"].(bool); !hasOk || !okFlag {
		rc, _ := upDoc["reason"].(string)
		if strings.TrimSpace(rc) == "" {
			rc, _ = upDoc["reason_code"].(string)
		}
		if strings.TrimSpace(rc) == "" {
			rc, _ = upDoc["error_code"].(string)
		}
		if strings.TrimSpace(rc) == "" {
			rc = "UPSTREAM_REJECTED"
		}
		statusOut := http.StatusOK
		if upCode == http.StatusBadRequest || upCode == http.StatusForbidden || upCode == http.StatusConflict {
			statusOut = upCode
		}
		errOut := map[string]any{
			"ok":     false,
			"reason": rc,
		}
		if rcode, ok := upDoc["reason_code"].(string); ok && strings.TrimSpace(rcode) != "" {
			errOut["reason_code"] = strings.TrimSpace(rcode)
		} else if ecode, ok := upDoc["error_code"].(string); ok && strings.TrimSpace(ecode) != "" {
			errOut["reason_code"] = strings.TrimSpace(ecode)
		}
		writePartnerV07JSON(w, statusOut, scrubPartnerV02HonestUX(errOut))
		return
	}
	writePartnerV07JSON(w, http.StatusOK, v02BuildPartnerEnvelope(upDoc, "honest_ux", scrubPartnerV02HonestUX))
}

func v02HonestUXCleanSafeID(raw any, maxRunes int) (string, bool, bool) {
	if raw == nil {
		return "", false, false
	}
	s, ok := raw.(string)
	if !ok {
		return "", true, false
	}
	clean := v04TruncateRunes(s, maxRunes)
	if clean == "" {
		return "", false, false
	}
	if strings.Contains(clean, "..") || strings.ContainsAny(clean, `/\`) {
		return "", true, false
	}
	return clean, true, true
}

// buildV02HonestUXPartnerPayload 校验伴侣动作白名单与字段合法性，并从零重建干净请求体。
func buildV02HonestUXPartnerPayload(act string, rawReq map[string]any) (map[string]any, int, map[string]any) {
	normAct := strings.ToLower(strings.TrimSpace(act))
	if v02HonestUXSubjectOnlyActions[normAct] {
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}

	switch normAct {
	case "propose_rescaled_copractice":
		title, titleOK := v08CleanRequiredStr(rawReq["title"], 1, 160)
		if !titleOK {
			if rawT, exists := rawReq["title"]; exists && rawT != nil {
				if _, isStr := rawT.(string); !isStr {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
				}
			}
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}

		scaleMode := "light_relay"
		if rawMode, exists := rawReq["scale_mode"]; exists && rawMode != nil {
			modeStr, ok := rawMode.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			scaleMode = strings.ToLower(strings.TrimSpace(modeStr))
			if !v02HonestUXAllowedScaleModes[scaleMode] {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SCALE_MODE"}
			}
			if scaleMode == "paused_no_debt" {
				scaleMode = "pause_without_debt"
			}
		}

		clean := map[string]any{
			"action":        "propose_rescaled_copractice",
			"title":         title,
			"scale_mode":    scaleMode,
			"actor_side":    "partner",
			"operation_key": mintOpKey("desk-v02hux"),
		}
		if rawPID, exists := rawReq["practice_id"]; exists && rawPID != nil {
			pid, pres, valid := v02HonestUXCleanSafeID(rawPID, 96)
			if pres && !valid {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			if pid != "" {
				clean["practice_id"] = pid
			}
		}
		if rawNote, exists := rawReq["note_cn"]; exists && rawNote != nil {
			noteStr, ok := rawNote.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			if note := v04TruncateRunes(noteStr, 200); note != "" {
				clean["note_cn"] = note
			}
		}
		return clean, 0, nil

	case "confirm_rescaled_copractice":
		var practiceID string
		var hasID bool
		if rawPID, ok := rawReq["practice_id"]; ok && rawPID != nil {
			s, pidOK := v08CleanRequiredStr(rawPID, 1, 96)
			if !pidOK {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			practiceID = s
			hasID = true
		} else if rawCID, ok := rawReq["copractice_id"]; ok && rawCID != nil {
			s, cidOK := v08CleanRequiredStr(rawCID, 1, 96)
			if !cidOK {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			practiceID = s
			hasID = true
		}
		if !hasID || practiceID == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}

		scaleMode := "light_relay"
		if rawMode, exists := rawReq["scale_mode"]; exists && rawMode != nil {
			modeStr, ok := rawMode.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			scaleMode = strings.ToLower(strings.TrimSpace(modeStr))
			if !v02HonestUXAllowedScaleModes[scaleMode] {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SCALE_MODE"}
			}
			if scaleMode == "paused_no_debt" {
				scaleMode = "pause_without_debt"
			}
		}

		confirmed := true
		if rawConf, exists := rawReq["confirmed"]; exists && rawConf != nil {
			b, ok := rawConf.(bool)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			confirmed = b
		}

		clean := map[string]any{
			"action":        "confirm_rescaled_copractice",
			"practice_id":   practiceID,
			"scale_mode":    scaleMode,
			"confirmed":     confirmed,
			"actor_side":    "partner",
			"operation_key": mintOpKey("desk-v02hux"),
		}
		if rawNote, exists := rawReq["note_cn"]; exists && rawNote != nil {
			noteStr, ok := rawNote.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			if note := v04TruncateRunes(noteStr, 200); note != "" {
				clean["note_cn"] = note
			}
		}
		return clean, 0, nil

	case "request_forget_scope_hold":
		scopeHint, hintOK := v08CleanRequiredStr(rawReq["scope_hint"], 1, 64)
		if !hintOK {
			if rawHint, exists := rawReq["scope_hint"]; exists && rawHint != nil {
				if _, isStr := rawHint.(string); !isStr {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
				}
			}
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}

		clean := map[string]any{
			"action":        "request_forget_scope_hold",
			"scope_hint":    scopeHint,
			"hold_only":     true,
			"no_echo":       true,
			"actor_side":    "partner",
			"operation_key": mintOpKey("desk-v02hux"),
		}
		if rawCID, exists := rawReq["case_id"]; exists && rawCID != nil {
			cid, cidOK := v08CleanRequiredStr(rawCID, 1, 96)
			if !cidOK {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			clean["case_id"] = cid
		}
		if rawConv, exists := rawReq["conversation_id"]; exists && rawConv != nil {
			convID, convPres, convValid := v02HonestUXCleanSafeID(rawConv, 96)
			if convPres && !convValid {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			if convID != "" {
				clean["conversation_id"] = convID
			}
		}
		if rawDom, exists := rawReq["target_domain"]; exists && rawDom != nil {
			domStr, ok := rawDom.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			dom := strings.ToLower(strings.TrimSpace(domStr))
			if !v02HonestUXAllowedTargetDomains[dom] {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TARGET_DOMAIN"}
			}
			clean["target_domain"] = dom
		}
		return clean, 0, nil

	case "clarify_forget_scope":
		caseID, cidOK := v08CleanRequiredStr(rawReq["case_id"], 1, 96)
		scopeRaw, hasScope := rawReq["scope_choice"]
		if !cidOK || !hasScope || scopeRaw == nil {
			if rawCID, exists := rawReq["case_id"]; exists && rawCID != nil {
				if _, isStr := rawCID.(string); !isStr {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
				}
			}
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		scopeStr, ok := scopeRaw.(string)
		if !ok {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
		}
		scopeChoice := strings.ToLower(strings.TrimSpace(scopeStr))
		if scopeChoice == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		if !v02HonestUXAllowedForgetScopeChoices[scopeChoice] {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SCOPE_CHOICE"}
		}

		clean := map[string]any{
			"action":        "clarify_forget_scope",
			"case_id":       caseID,
			"scope_choice":  scopeChoice,
			"no_echo":       true,
			"actor_side":    "partner",
			"operation_key": mintOpKey("desk-v02hux"),
		}
		if rawWin, exists := rawReq["window_minutes"]; exists && rawWin != nil {
			winMin, winOK := v02StrictIntRange(rawWin, 1, 1440)
			if !winOK {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_WINDOW_MINUTES"}
			}
			clean["window_minutes"] = winMin
		}
		return clean, 0, nil

	case "mark_representation_divergence_seen":
		artID, present, valid := v02HonestUXCleanSafeID(rawReq["artifact_id"], 96)
		if !present {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		if !valid || artID == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_ARTIFACT_ID"}
		}

		clean := map[string]any{
			"action":        "mark_representation_divergence_seen",
			"artifact_id":   artID,
			"actor_side":    "partner",
			"operation_key": mintOpKey("desk-v02hux"),
		}
		if rawHash, exists := rawReq["observed_head_hash"]; exists && rawHash != nil {
			h, hOK := v08CleanRequiredStr(rawHash, 1, 128)
			if !hOK {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			clean["observed_head_hash"] = h
		}
		if rawState, exists := rawReq["representation_state"]; exists && rawState != nil {
			stStr, ok := rawState.(string)
			if !ok {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
			}
			st := strings.ToUpper(strings.TrimSpace(stStr))
			if !v02HonestUXAllowedRepStates[st] {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_REPRESENTATION_STATE"}
			}
			clean["representation_state"] = st
		}
		return clean, 0, nil

	default:
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}
}

// handleV02HonestUX 提供独立可测的 /api/v07/v02-honest-ux 伴侣网关处理器。
func (d *Desktop) handleV02HonestUX(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if d == nil || !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, v02HonestUXUnavailablePayload())
			return
		}
		upDoc, upCode, upErr := d.phoneGetJSON(v02HonestUXUpstreamPath, 5*time.Second)
		v02HonestUXWriteResult(w, upDoc, upCode, upErr)
		return

	case http.MethodPost:
		if d != nil && strings.TrimSpace(d.csrfToken) != "" {
			csrf := strings.TrimSpace(r.Header.Get("X-Nyairo-CSRF"))
			if !constantTimeEq(csrf, d.csrfToken) {
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"error":  "FORBIDDEN_CSRF",
					"reason": "FORBIDDEN_CSRF",
				})
				return
			}
		}

		var rawReq map[string]any
		if !decodeStrictJSONObject(w, r, 128*1024, &rawReq) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "BAD_JSON",
				"reason": "BAD_JSON",
			})
			return
		}
		act, typeOK := v02ExtractAction(rawReq)
		if !typeOK || act == "" {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "MISSING_ACTION",
				"reason": "MISSING_ACTION",
			})
			return
		}

		cleanPayload, errCode, errBody := buildV02HonestUXPartnerPayload(act, rawReq)
		if errCode != 0 {
			writePartnerV07JSON(w, errCode, errBody)
			return
		}

		if d == nil || !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, v02HonestUXUnavailablePayload())
			return
		}
		upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON(v02HonestUXUpstreamPath, cleanPayload, 6*time.Second)
		v02HonestUXWriteResult(w, upDoc, upCode, upErr)
		return

	default:
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":     false,
			"error":  "METHOD_NOT_ALLOWED",
			"reason": "METHOD_NOT_ALLOWED",
		})
	}
}
