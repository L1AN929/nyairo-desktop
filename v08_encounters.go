package main

// v08_encounters.go：0.3 扩充「旧物与书页的三次改观 / 轻轻放一页材料 / 街坊手头事与听说」伴侣零凭据代理
//   /api/v08/v03-encounters  ->  /api/phone/v03/encounters
//
// 安全铁律：
//   - GET 零主体 capability 凭据头转发；上游离线或路由级 404 时优雅返回 200 unavailable:true；
//   - POST 严格使用 decodeStrictJSONObject 解析，只放行 drop_shared_material / withdraw_shared_material，
//     拒绝任何夹带 author_side / uid / by / actor / subject / capability 的请求；
//   - 转发前从零重建干净请求体，绝不让伴侣端动作冒充主体动作；
//   - GET / POST 输出统一经 scrubPartnerV03Encounters 深度脱敏：
//     整条删除 shared == false 的遇见、「已安静收回」的材料与隐藏计数，再走 scrubPartnerMapDeep。

import (
	"net/http"
	"strings"
	"time"
)

const v08V03EncountersUnavailReason = "三次遇见与随手材料模块暂未连接"

// scrubPartnerV03Encounters 深度隐私剥离：
//   - encounters 中 shared == false 的条目整条删除（绝不透露主语自己私藏的三次改观）；
//   - shared_materials 中状态为 WITHDRAWN 的材料不展示摘要，避免回收后仍被旁窥；
//   - 绝不保留 hidden_count / private_* / unshared_* 这类侧面泄漏计数字段；
//   - 最后统一经过 scrubPartnerMapDeep 剥离内部路径与敏感键。
func scrubPartnerV03Encounters(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	cleaned, _ := v08FilterPrivateDeepDepth(raw, 0).(map[string]any)
	if cleaned == nil {
		cleaned = map[string]any{}
	}
	if mats, ok := cleaned["shared_materials"].([]any); ok {
		kept := make([]any, 0, len(mats))
		for _, item := range mats {
			m, isMap := item.(map[string]any)
			if !isMap {
				continue
			}
			st, _ := m["status"].(string)
			if strings.EqualFold(strings.TrimSpace(st), "WITHDRAWN") {
				continue
			}
			kept = append(kept, m)
		}
		cleaned["shared_materials"] = kept
	}
	scrubbed := scrubPartnerMapDeep(cleaned)
	if scrubbed == nil {
		scrubbed = map[string]any{}
	}
	scrubbed["view"] = "partner_default"
	scrubbed["private_text_included"] = false
	return scrubbed
}

// v08V03EncountersWriteResult 转发 POST 结果：离线 / 5xx / 路由级 404 优雅降级；
// 上游明确拒绝（含业务级 MATERIAL_NOT_FOUND / ENCOUNTER_NOT_FOUND）时如实透传中文 reason 与 reason_code。
func v08V03EncountersWriteResult(w http.ResponseWriter, upDoc map[string]any, upCode int, upErr error) {
	if upErr != nil || upCode >= 500 || upDoc == nil {
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"unavailable": true,
			"supported":   false,
			"reason":      v08V03EncountersUnavailReason,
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
			"reason":      v08V03EncountersUnavailReason,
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
	writePartnerV07JSON(w, http.StatusOK, v02BuildPartnerEnvelope(upDoc, "v03_encounters", scrubPartnerV03Encounters))
}

func (d *Desktop) registerV08EncountersRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v08/v03-encounters", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"unavailable": true,
					"supported":   false,
					"reason":      v08V03EncountersUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v03/encounters", 5*time.Second)
			v02WriteUpstreamResult(w, upDoc, upCode, upErr, v08V03EncountersUnavailReason, "v03_encounters", scrubPartnerV03Encounters)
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
			switch act {
			case "drop_shared_material":
				titleCN, titleOK := v08CleanRequiredStr(rawReq["title_cn"], 1, 80)
				excerptCN, excerptOK := v08CleanRequiredStr(rawReq["excerpt_cn"], 1, 600)
				if !titleOK || !excerptOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "drop_shared_material",
					"title_cn":      titleCN,
					"excerpt_cn":    excerptCN,
					"operation_key": mintOpKey("desk-v08enc"),
				}
				if rawTopic, hasTopic := rawReq["topic_tag"]; hasTopic && rawTopic != nil {
					topic, topicOK := v08CleanRequiredStr(rawTopic, 1, 80)
					if !topicOK {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_TOPIC_TAG"})
						return
					}
					cleanPayload["topic_tag"] = topic
				}
				if rawPages, hasPages := rawReq["page_count"]; hasPages && rawPages != nil {
					pages, pagesOK := v02StrictIntRange(rawPages, 1, 99)
					if !pagesOK {
						writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_PAGE_COUNT"})
						return
					}
					cleanPayload["page_count"] = pages
				}

			case "withdraw_shared_material":
				materialID, idOK := v08CleanRequiredStr(rawReq["material_id"], 1, 96)
				if !idOK {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "MISSING_REQUIRED_FIELDS"})
					return
				}
				cleanPayload = map[string]any{
					"action":        "withdraw_shared_material",
					"material_id":   materialID,
					"operation_key": mintOpKey("desk-v08enc"),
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
					"reason":      v08V03EncountersUnavailReason,
				})
				return
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v03/encounters", cleanPayload, 8*time.Second)
			v08V03EncountersWriteResult(w, upDoc, upCode, upErr)
			return

		default:
			writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "METHOD_NOT_ALLOWED", "reason": "METHOD_NOT_ALLOWED"})
		}
	})
}
