package main

// v02_waveb.go：0.2 Wave B（P3-P4）伴侣安全网关与纵深隐私脱敏
//   1. /api/v07/v02-ecology-growth -> /api/phone/v02/ecology-growth
//   2. /api/v07/v02-world-lineage  -> /api/phone/v02/world-lineage
//
// 安全约束：
//   - GET：零主体 capability 凭据头转发；上游离线或 404 时如实返回 200 unavailable（绝不伪造 ok:true）；
//     深度剥离未共享条目、主体私密草稿、内部路径与敏感密钥字段。
//   - POST：强制校验 X-Nyairo-CSRF；严格使用 decodeStrictJSONObject 解析；
//     拦截全部主体独占动作及伴侣伪造 LOCAL_WORLD_NEWS（403 FORBIDDEN_PARTNER_ACTION）；
//     仅放行白名单伴侣动作，从零重建干净请求体（不夹带 actor_side，由上游依据无 capability 头判定伴侣身份）并新铸 operation_key。

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	v02EcologyGrowthRoute         = "/api/v07/v02-ecology-growth"
	v02EcologyGrowthUpstreamPath  = "/api/phone/v02/ecology-growth"
	v02EcologyGrowthUnavailReason = "房间生态与日常成长模块暂未连接"

	v02WorldLineageRoute         = "/api/v07/v02-world-lineage"
	v02WorldLineageUpstreamPath  = "/api/phone/v02/world-lineage"
	v02WorldLineageUnavailReason = "世界分层与载体谱系模块暂未连接"
)

var v02EcologyGrowthSubjectOnlyActions = map[string]bool{
	"snapshot_room_expectations":         true,
	"record_absence_observation":         true,
	"record_ecology_chain_link":          true,
	"record_practice_standard_evolution": true,
}

var v02EcologyGrowthAllowedLinkedKinds = map[string]bool{
	"reading": true,
	"inquiry": true,
	"craft":   true,
	"outing":  true,
	"share":   true,
}

var v02WorldLineageSubjectOnlyActions = map[string]bool{
	"record_body_history_entry": true,
	"record_meaning_version":    true,
	"record_lineage_branch":     true,
}

var v02WorldLineageAllowedSourceKinds = map[string]bool{
	"article":     true,
	"book":        true,
	"website":     true,
	"person_note": true,
	"rss":         true,
}

var v02WorldLineageAllowedTrustTiers = map[string]bool{
	"PRIMARY_RECORD":     true,
	"TRUSTED_REFERENCE":  true,
	"UNVERIFIED_HEARSAY": true,
}

var v02WorldLineageAllowedCarrierKinds = map[string]bool{
	"desktop_gui":   true,
	"pocket_web":    true,
	"headless_cli":  true,
	"mobile_bridge": true,
}

// registerV02WaveBRoutes 注册 0.2 Wave B 伴侣安全网关路由。
func (d *Desktop) registerV02WaveBRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc(v02EcologyGrowthRoute, d.handleV02EcologyGrowth)
	mux.HandleFunc(v02WorldLineageRoute, d.handleV02WorldLineage)
}

func isV02WaveBPrivateKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if lk == "" || lk == "step_kinds_path" {
		return false
	}
	if isV02HonestUXPrivateKey(k) {
		return true
	}
	switch lk {
	case "unshared_items",
		"private_observations",
		"private_body_notes",
		"private_meaning_notes",
		"unshared_lineage_notes",
		"internal_backup_path",
		"backup_path",
		"storage_path",
		"local_path",
		"file_path",
		"raw_path",
		"api_key",
		"secret_key",
		"access_token",
		"regret_reflections":
		return true
	}
	return false
}

func scrubV02WaveBValue(v any, depth int) any {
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
			if isV02WaveBPrivateKey(k) {
				continue
			}
			cleaned := scrubV02WaveBValue(sub, depth+1)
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
				if isV02MapUnshared(em) || v08IsPrivateEntry(em) {
					continue
				}
			}
			cleaned := scrubV02WaveBValue(elem, depth+1)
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

// scrubPartnerV02WaveB 对 Wave B 上游响应执行伴侣视角纵深隐私脱敏。
func scrubPartnerV02WaveB(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := scrubV02WaveBValue(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	cleaned["view"] = "partner_default"
	cleaned["private_text_included"] = false
	return scrubPartnerMapDeep(cleaned)
}

func v02WaveBUnavailablePayload(reason string) map[string]any {
	return map[string]any{
		"ok":               false,
		"unavailable":      true,
		"read_failed":      false,
		"supported":        false,
		"status":           "unavailable",
		"epistemic_status": "UNKNOWN",
		"reason":           reason,
	}
}

func v02WaveBReadFailedPayload(reasonCode string) map[string]any {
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

func v02WaveBWriteResult(w http.ResponseWriter, upDoc map[string]any, upCode int, upErr error, unavailReason, aliasKey string) {
	if upErr != nil && upCode == 0 {
		writePartnerV07JSON(w, http.StatusOK, v02WaveBUnavailablePayload(unavailReason))
		return
	}
	if upDoc == nil && upCode >= 400 && upCode < 500 {
		if upCode == http.StatusNotFound {
			writePartnerV07JSON(w, http.StatusOK, v02WaveBUnavailablePayload(unavailReason))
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
		writePartnerV07JSON(w, http.StatusOK, v02WaveBReadFailedPayload("UPSTREAM_READ_FAILED"))
		return
	}
	if upCode == http.StatusNotFound {
		routeRC, _ := upDoc["reason_code"].(string)
		lrc := strings.ToUpper(strings.TrimSpace(routeRC))
		if lrc == "" || lrc == "NOT_FOUND" || lrc == "ROUTE_NOT_FOUND" {
			writePartnerV07JSON(w, http.StatusOK, v02WaveBUnavailablePayload(unavailReason))
			return
		}
	}
	if unavail, hasUnavail := upDoc["unavailable"].(bool); hasUnavail && unavail {
		out := v02WaveBUnavailablePayload(unavailReason)
		if rsn, ok := upDoc["reason"].(string); ok && strings.TrimSpace(rsn) != "" {
			out["reason"] = v04TruncateRunes(rsn, 160)
		}
		writePartnerV07JSON(w, http.StatusOK, out)
		return
	}
	if st, ok := upDoc["status"].(string); ok && strings.EqualFold(strings.TrimSpace(st), "unavailable") {
		writePartnerV07JSON(w, http.StatusOK, v02WaveBUnavailablePayload(unavailReason))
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
		writePartnerV07JSON(w, statusOut, scrubPartnerV02WaveB(errOut))
		return
	}
	writePartnerV07JSON(w, http.StatusOK, v02BuildPartnerEnvelope(upDoc, aliasKey, scrubPartnerV02WaveB))
}

func v02WaveBRequiredStr(rawReq map[string]any, key string, maxRunes int) (string, int, map[string]any) {
	raw, exists := rawReq[key]
	if !exists || raw == nil {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
	}
	s, isStr := raw.(string)
	if !isStr {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
	}
	if len([]rune(trimmed)) > maxRunes {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
	}
	return trimmed, 0, nil
}

func v02WaveBOptStr(rawReq map[string]any, key string, maxRunes int) (string, int, map[string]any) {
	raw, exists := rawReq[key]
	if !exists || raw == nil {
		return "", 0, nil
	}
	s, isStr := raw.(string)
	if !isStr {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", 0, nil
	}
	if len([]rune(trimmed)) > maxRunes {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
	}
	return trimmed, 0, nil
}

func v02WaveBSafeID(rawReq map[string]any, key string, maxRunes int, required bool) (string, int, map[string]any) {
	raw, exists := rawReq[key]
	if !exists || raw == nil {
		if required {
			return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		return "", 0, nil
	}
	s, isStr := raw.(string)
	if !isStr {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		if required {
			return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"}
		}
		return "", 0, nil
	}
	if len([]rune(trimmed)) > maxRunes || strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, `/\`) {
		return "", http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
	}
	return trimmed, 0, nil
}

// buildV02EcologyGrowthPartnerPayload 校验生态成长伴侣动作白名单并从零重建干净请求体。
func buildV02EcologyGrowthPartnerPayload(act string, rawReq map[string]any) (map[string]any, int, map[string]any) {
	normAct := strings.ToLower(strings.TrimSpace(act))
	if v02EcologyGrowthSubjectOnlyActions[normAct] {
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}

	switch normAct {
	case "suggest_ecology_spark":
		themeCN, code, body := v02WaveBRequiredStr(rawReq, "theme_cn", 80)
		if code != 0 {
			return nil, code, body
		}
		sparkCN, code, body := v02WaveBRequiredStr(rawReq, "spark_text_cn", 240)
		if code != 0 {
			return nil, code, body
		}
		linkedRaw, code, body := v02WaveBOptStr(rawReq, "linked_kind", 32)
		if code != 0 {
			return nil, code, body
		}
		clean := map[string]any{
			"action":        "suggest_ecology_spark",
			"theme_cn":      themeCN,
			"spark_text_cn": sparkCN,
			"operation_key": mintOpKey("desk-v02eco"),
		}
		if linkedRaw != "" {
			lk := strings.ToLower(linkedRaw)
			if !v02EcologyGrowthAllowedLinkedKinds[lk] {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_LINKED_KIND"}
			}
			clean["linked_kind"] = lk
		}
		return clean, 0, nil

	case "acknowledge_absence_observation":
		obsID, code, body := v02WaveBSafeID(rawReq, "observation_id", 96, true)
		if code != 0 {
			return nil, code, body
		}
		noteCN, code, body := v02WaveBOptStr(rawReq, "note_cn", 240)
		if code != 0 {
			return nil, code, body
		}
		clean := map[string]any{
			"action":         "acknowledge_absence_observation",
			"observation_id": obsID,
			"operation_key":  mintOpKey("desk-v02eco"),
		}
		if noteCN != "" {
			clean["note_cn"] = noteCN
		}
		return clean, 0, nil

	default:
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}
}

// buildV02WorldLineagePartnerPayload 校验世界分层与载体谱系伴侣动作白名单并从零重建干净请求体。
func buildV02WorldLineagePartnerPayload(act string, rawReq map[string]any) (map[string]any, int, map[string]any) {
	normAct := strings.ToLower(strings.TrimSpace(act))
	if v02WorldLineageSubjectOnlyActions[normAct] {
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}

	switch normAct {
	case "register_external_fact_source":
		titleCN, code, body := v02WaveBRequiredStr(rawReq, "title_cn", 120)
		if code != 0 {
			return nil, code, body
		}
		kindRaw, code, body := v02WaveBRequiredStr(rawReq, "source_kind", 32)
		if code != 0 {
			return nil, code, body
		}
		kindNorm := strings.ToLower(kindRaw)
		if !v02WorldLineageAllowedSourceKinds[kindNorm] {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_SOURCE_KIND"}
		}
		sourceRef, code, body := v02WaveBRequiredStr(rawReq, "source_ref", 240)
		if code != 0 {
			return nil, code, body
		}
		tierRaw, code, body := v02WaveBOptStr(rawReq, "trust_tier", 32)
		if code != 0 {
			return nil, code, body
		}
		clean := map[string]any{
			"action":        "register_external_fact_source",
			"title_cn":      titleCN,
			"source_kind":   kindNorm,
			"source_ref":    sourceRef,
			"operation_key": mintOpKey("desk-v02wl"),
		}
		if tierRaw != "" {
			tierNorm := strings.ToUpper(tierRaw)
			if !v02WorldLineageAllowedTrustTiers[tierNorm] {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TRUST_TIER"}
			}
			clean["trust_tier"] = tierNorm
		}
		return clean, 0, nil

	case "record_layered_news_item":
		layerRaw, code, body := v02WaveBRequiredStr(rawReq, "layer", 48)
		if code != 0 {
			return nil, code, body
		}
		layerNorm := strings.ToUpper(layerRaw)
		if layerNorm == "LOCAL_WORLD_NEWS" {
			return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
		}
		if layerNorm != "EXTERNAL_REAL_FACT" && layerNorm != "UNVERIFIED_HEARSAY" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_NEWS_LAYER"}
		}
		titleCN, code, body := v02WaveBRequiredStr(rawReq, "title_cn", 120)
		if code != 0 {
			return nil, code, body
		}
		summaryCN, code, body := v02WaveBRequiredStr(rawReq, "summary_cn", 300)
		if code != 0 {
			return nil, code, body
		}
		sourceRef, code, body := v02WaveBOptStr(rawReq, "source_ref", 240)
		if code != 0 {
			return nil, code, body
		}
		sourceID, code, body := v02WaveBSafeID(rawReq, "source_id", 96, false)
		if code != 0 {
			return nil, code, body
		}
		if layerNorm == "EXTERNAL_REAL_FACT" && sourceRef == "" && sourceID == "" {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"reason":      "MISSING_FACT_SOURCE",
				"reason_code": "MISSING_FACT_SOURCE",
			}
		}
		clean := map[string]any{
			"action":        "record_layered_news_item",
			"layer":         layerNorm,
			"title_cn":      titleCN,
			"summary_cn":    summaryCN,
			"operation_key": mintOpKey("desk-v02wl"),
		}
		if sourceRef != "" {
			clean["source_ref"] = sourceRef
		}
		if sourceID != "" {
			clean["source_id"] = sourceID
		}
		return clean, 0, nil

	case "sync_carrier_profile_and_adapt_habits":
		carrierRaw, code, body := v02WaveBRequiredStr(rawReq, "carrier_kind", 32)
		if code != 0 {
			return nil, code, body
		}
		carrierNorm := strings.ToLower(carrierRaw)
		if !v02WorldLineageAllowedCarrierKinds[carrierNorm] {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_CARRIER_KIND"}
		}
		clean := map[string]any{
			"action":        "sync_carrier_profile_and_adapt_habits",
			"carrier_kind":  carrierNorm,
			"operation_key": mintOpKey("desk-v02wl"),
		}
		for _, bk := range []string{"visual_preview", "audio_output", "desk_stage", "camera_input"} {
			if rawVal, exists := rawReq[bk]; exists && rawVal != nil {
				bVal, ok := rawVal.(bool)
				if !ok {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_FIELDS"}
				}
				clean[bk] = bVal
			}
		}
		return clean, 0, nil

	case "propose_meaning_note":
		subjTitleCN, code, body := v02WaveBRequiredStr(rawReq, "subject_title_cn", 120)
		if code != 0 {
			return nil, code, body
		}
		noteCN, code, body := v02WaveBRequiredStr(rawReq, "note_cn", 240)
		if code != 0 {
			return nil, code, body
		}
		subjRef, code, body := v02WaveBSafeID(rawReq, "subject_ref", 96, false)
		if code != 0 {
			return nil, code, body
		}
		clean := map[string]any{
			"action":           "propose_meaning_note",
			"subject_title_cn": subjTitleCN,
			"note_cn":          noteCN,
			"operation_key":    mintOpKey("desk-v02wl"),
		}
		if subjRef != "" {
			clean["subject_ref"] = subjRef
		}
		return clean, 0, nil

	default:
		return nil, http.StatusForbidden, map[string]any{"ok": false, "reason": "FORBIDDEN_PARTNER_ACTION"}
	}
}

func (d *Desktop) handleV02WaveBEndpoint(
	w http.ResponseWriter,
	r *http.Request,
	upstreamPath string,
	unavailReason string,
	aliasKey string,
	buildFn func(string, map[string]any) (map[string]any, int, map[string]any),
) {
	switch r.Method {
	case http.MethodGet:
		if d == nil || !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, v02WaveBUnavailablePayload(unavailReason))
			return
		}
		upDoc, upCode, upErr := d.phoneGetJSON(upstreamPath, 5*time.Second)
		v02WaveBWriteResult(w, upDoc, upCode, upErr, unavailReason, aliasKey)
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

		cleanPayload, errCode, errBody := buildFn(act, rawReq)
		if errCode != 0 {
			writePartnerV07JSON(w, errCode, errBody)
			return
		}

		if d == nil || !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, v02WaveBUnavailablePayload(unavailReason))
			return
		}
		upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON(upstreamPath, cleanPayload, 6*time.Second)
		v02WaveBWriteResult(w, upDoc, upCode, upErr, unavailReason, aliasKey)
		return

	default:
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":     false,
			"error":  "METHOD_NOT_ALLOWED",
			"reason": "METHOD_NOT_ALLOWED",
		})
	}
}

// handleV02EcologyGrowth 提供 /api/v07/v02-ecology-growth 伴侣网关处理器。
func (d *Desktop) handleV02EcologyGrowth(w http.ResponseWriter, r *http.Request) {
	d.handleV02WaveBEndpoint(
		w,
		r,
		v02EcologyGrowthUpstreamPath,
		v02EcologyGrowthUnavailReason,
		"ecology_growth",
		buildV02EcologyGrowthPartnerPayload,
	)
}

// handleV02WorldLineage 提供 /api/v07/v02-world-lineage 伴侣网关处理器。
func (d *Desktop) handleV02WorldLineage(w http.ResponseWriter, r *http.Request) {
	d.handleV02WaveBEndpoint(
		w,
		r,
		v02WorldLineageUpstreamPath,
		v02WorldLineageUnavailReason,
		"world_lineage",
		buildV02WorldLineagePartnerPayload,
	)
}
