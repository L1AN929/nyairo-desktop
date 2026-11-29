package main

// v08_crossstack_wavej_to_n_test.go：Waves K–N 桌面网关跨栈综合联动验收。
//
// 全部用例都通过真实 NewDesktop + startAuthedTestDesktop + 真实模拟上游手机 HTTP 服务，
// 走完整 Session Cookie / Origin / X-Nyairo-CSRF 链路，覆盖：
//   - Wave K：/api/v07/v04-neighborhood 季节天气透传、INVALID_SEASON 桌面硬拦截、
//     季节生态 / 时令集市 / 盆栽观测白名单纯净保留且不放行私人字段；
//   - Wave L：/api/v07/v04-elastic-play 双侧旁注转发、target_work_ref 与 pairs 保留、
//     imagined_reply_cn / 私分字段剥离，缺失会话与伪造 CSRF 一律拒绝；
//   - Wave M：/api/v08/living-traces 热饮/书签字段转发与只读透传、私有角落小名与
//     私人隐藏物件深剥离、主体动作在伴侣门直接 403 且并发 GET 不触发写请求；
//   - Wave N：/api/v08/emergent-echoes 的 curate_personal_ritual 主体门禁（403，
//     不触达上游）、personal_rituals 仅保留公开项并清除私有项与计分字段、并发安全。
//
// 上游服务被故意投毒：所有泄漏标记统一使用 LEAK_ 前缀，最终响应中必须零出现。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type v08CrossCall struct {
	path    string
	method  string
	payload map[string]any
}

// v08CrossStackRequest 不依赖 testing.T，供并发 goroutine 安全复用；
// 返回状态码、原始响应体与网络错误，调用方自行判定。
func v08CrossStackRequest(client *http.Client, baseURL string, sess *http.Cookie, csrf, method, path, body string) (int, string, error) {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, baseURL+path, rdr)
	if err != nil {
		return 0, "", err
	}
	if sess != nil {
		req.AddCookie(sess)
	}
	req.Header.Set("Origin", baseURL)
	if method != http.MethodGet && method != http.MethodHead {
		if csrf != "" {
			req.Header.Set("X-Nyairo-CSRF", csrf)
		}
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), nil
}

func TestV08CrossStackWaveJToN(t *testing.T) {
	var (
		mu                 sync.Mutex
		calls              []v08CrossCall
		postCounts         = map[string]int{}
		getCounts          = map[string]int{}
		sawSecretHeader    bool
		sawMissingUpstream bool
	)

	record := func(r *http.Request) map[string]any {
		for _, hk := range []string{"X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if strings.TrimSpace(r.Header.Get(hk)) != "" {
				mu.Lock()
				sawSecretHeader = true
				mu.Unlock()
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if strings.TrimSpace(r.Header.Get("X-CSRF-Token")) == "" || strings.TrimSpace(r.Header.Get("Origin")) == "" {
				mu.Lock()
				sawMissingUpstream = true
				mu.Unlock()
			}
		}
		var m map[string]any
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &m)
			}
		}
		mu.Lock()
		calls = append(calls, v08CrossCall{path: r.URL.Path, method: r.Method, payload: m})
		if r.Method == http.MethodPost {
			postCounts[r.URL.Path]++
		} else if r.Method == http.MethodGet {
			getCounts[r.URL.Path]++
		}
		mu.Unlock()
		return m
	}
	postCount := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return postCounts[path]
	}
	lastPost := func(path string) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		for i := len(calls) - 1; i >= 0; i-- {
			if calls[i].path == path && calls[i].method == http.MethodPost {
				return calls[i].payload
			}
		}
		return nil
	}
	writeJSONDoc := func(w http.ResponseWriter, doc map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	}

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/phone/state" {
			writeJSONDoc(w, map[string]any{"ok": true, "csrf_token": "crossstack-phone-csrf"})
			return
		}
		record(r)

		switch r.URL.Path {
		case "/api/phone/v04/neighborhood":
			if r.Method == http.MethodPost {
				writeJSONDoc(w, map[string]any{"ok": true, "status": "applied", "data": map[string]any{}})
				return
			}
			// 投毒上游：季节观测可公开，私人引用与隐藏计数绝不该外泄。
			writeJSONDoc(w, map[string]any{
				"ok": true,
				"data": map[string]any{
					"weather_and_ground": map[string]any{"weather": "drizzle", "airflow": "weak"},
					"environment": map[string]any{
						"season_ecology": map[string]any{
							"season":                "autumn",
							"season_summary_cn":     "秋风起，院子晾晒正好",
							"sunlight_window":       "07:10-17:40",
							"private_note":          "LEAK_ENV_PRIVATE",
							"diary_ref":             "LEAK_DIARY_REF",
							"internal_moisture_pct": 42.5,
						},
					},
					"public_life": map[string]any{
						"seasonal_festival": map[string]any{
							"phase":           "residual_traces",
							"title_cn":        "秋日市集",
							"location_cn":     "街角老槐树下",
							"residue_note_cn": "收摊后彩带与回收箱还在",
							"residue_objects": []any{"彩带", "回收箱", "private_badge"},
							"private_note":    "LEAK_FEST_PRIVATE",
						},
					},
					"potted_plant": map[string]any{
						"plant_id":             "porch_plant",
						"leaf_count":           12,
						"seasonal_state":       "autumn_growing",
						"new_leaf_note_cn":     "抽了两片新叶",
						"recovery_note_cn":     "微蔫浇水后已回挺",
						"public_care_note_cn":  "离家时街坊顺手代浇",
						"wilt_recovered_count": 3,
						"private_note":         "LEAK_PLANT_PRIVATE",
						"moisture_pct":         42.5,
					},
					"private_root": "LEAK_ROOT_PRIVATE",
				},
			})
			return

		case "/api/phone/v04/elastic-play":
			if r.Method == http.MethodPost {
				writeJSONDoc(w, map[string]any{"ok": true, "status": "applied", "data": map[string]any{}})
				return
			}
			writeJSONDoc(w, map[string]any{
				"ok": true,
				"data": map[string]any{
					"target_work_ref": "work_ref_crossstack",
					"distinct_annotations": []any{
						map[string]any{
							"annotation_ref":             "ann-shared",
							"material_title":             "旧地图",
							"page":                       12,
							"noticed_detail_cn":          "页脚画着一只小船",
							"quote_excerpt_cn":           "潮水退去",
							"shared_with_partner":        true,
							"created_at":                 "2026-11-16T10:00:00+08:00",
							"imagined_reply_cn":          "LEAK_IMAGINED_REPLY",
							"private_draft_note_cn":      "LEAK_PRIVATE_DRAFT",
							"score":                      87,
							"comprehension_score_exists": true,
						},
						map[string]any{
							"annotation_ref":      "ann-private",
							"material_title":      "旧地图",
							"page":                13,
							"noticed_detail_cn":   "LEAK_UNSHARED_ANNOTATION",
							"shared_with_partner": false,
						},
					},
					"distinct_annotation_pairs": []any{
						map[string]any{
							"pair_id":                    "pair-01",
							"material_title":             "旧地图",
							"page":                       12,
							"same_spot_resonance":        true,
							"comprehension_score_exists": true,
							"subject": map[string]any{
								"noticed_detail_cn": "我停在页脚的小船",
								"quote_excerpt_cn":  "潮水退去",
								"imagined_reply_cn": "LEAK_PAIR_IMAGINED",
								"score":             91,
							},
							"partner": map[string]any{
								"noticed_detail_cn": "我也停在页脚的小船",
								"annotation_ref":    "ann-shared",
							},
						},
					},
					"imagined_reply": map[string]any{
						"imagined_reply_cn": "LEAK_TOP_IMAGINED",
					},
					"private_two_phrasings": map[string]any{
						"a": "LEAK_PHRASING_A",
						"b": "LEAK_PHRASING_B",
					},
				},
			})
			return

		case "/api/phone/v08/living-traces":
			if r.Method == http.MethodPost {
				writeJSONDoc(w, map[string]any{"ok": true, "status": "applied", "data": map[string]any{}})
				return
			}
			writeJSONDoc(w, map[string]any{
				"ok": true,
				"data": map[string]any{
					"hidden_count":  5,
					"private_count": 2,
					"matter_space": map[string]any{
						"zones": []any{
							map[string]any{"zone_id": "window_nook", "label_cn": "窗边角落", "visibility": "shared"},
							map[string]any{"zone_id": "desk_corner", "label_cn": "书桌角", "visibility": "shared"},
						},
						"zone_nicknames": map[string]any{
							"window_nook": map[string]any{
								"zone_id":             "window_nook",
								"nickname_cn":         "窗边小窝",
								"shared_with_partner": true,
								"private_note_cn":     "LEAK_NICKNOTE",
							},
							"desk_corner": map[string]any{
								"zone_id":             "desk_corner",
								"nickname_cn":         "偷偷叫它小破桌",
								"shared_with_partner": false,
							},
							"bed_nook": map[string]any{
								"zone_id":     "bed_nook",
								"nickname_cn": "没标记的称呼",
							},
						},
						"objects": []any{
							map[string]any{
								"object_id":             "hot_tea",
								"label_cn":              "热红茶",
								"item_kind":             "drink",
								"thermal":               "hot",
								"scalding_until_iso":    "2035-01-01T08:00:00Z",
								"scalding_wait_minutes": 6,
								"bookmark_page":         12,
								"revisit_offset":        -2,
								"parent_id":             "window_nook",
							},
							map[string]any{
								"object_id":      "sealed_letter",
								"label_cn":       "封好的信",
								"item_kind":      "paper",
								"sealed":         true,
								"bookmark_page":  41,
								"revisit_offset": -3,
								"parent_id":      "window_nook",
							},
							map[string]any{
								"object_id":      "private_diary",
								"label_cn":       "LEAK_PRIVATE_OBJECT",
								"item_kind":      "paper",
								"parent_id":      "subject_private_drawer",
								"bookmark_page":  7,
								"revisit_offset": -1,
							},
						},
					},
				},
			})
			return

		case "/api/phone/v08/emergent-echoes":
			if r.Method == http.MethodPost {
				writeJSONDoc(w, map[string]any{"ok": true, "status": "applied", "data": map[string]any{}})
				return
			}
			writeJSONDoc(w, map[string]any{
				"ok": true,
				"data": map[string]any{
					"affinity_score": 91,
					"intimacy":       3,
					"personal_rituals": []any{
						map[string]any{
							"ritual_id":           "ritual_public",
							"title_cn":            "睡前把窗缝留一指",
							"visibility":          "shared",
							"status":              "provisional_custom",
							"context_scope_cn":    "临睡前",
							"origin_trace_cn":     "怕屋里太闷",
							"variant_note_cn":     "风大时只留半指",
							"linked_genealogy_id": "gen-01",
							"updated_at":          "2026-11-16T22:00:00+08:00",
							"source_work_ref":     "LEAK_SOURCE_REF",
							"streak_days":         9,
							"habit_score":         88,
							"private_note_cn":     "LEAK_RITUAL_NOTE",
						},
						map[string]any{
							"ritual_id":  "ritual_private",
							"title_cn":   "LEAK_PRIVATE_RITUAL",
							"visibility": "private",
							"status":     "provisional_custom",
							"updated_at": "2026-11-16T22:00:00+08:00",
						},
						map[string]any{
							"ritual_id":  "ritual_unmarked",
							"title_cn":   "LEAK_UNMARKED_RITUAL",
							"status":     "provisional_custom",
							"updated_at": "2026-11-16T22:00:00+08:00",
						},
					},
				},
			})
			return
		}

		writeJSONDoc(w, map[string]any{"ok": true, "data": map[string]any{}})
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	const (
		routeNeighborhood = "/api/v07/v04-neighborhood"
		routeElasticPlay  = "/api/v07/v04-elastic-play"
		routeLivingTraces = "/api/v08/living-traces"
		routeEmergent     = "/api/v08/emergent-echoes"
	)
	upNeighborhood := "/api/phone/v04/neighborhood"
	upElasticPlay := "/api/phone/v04/elastic-play"
	upLivingTraces := "/api/phone/v08/living-traces"
	upEmergent := "/api/phone/v08/emergent-echoes"

	// ─────────────────────────────────────────────────────────────
	// Wave K：季节天气透传 + 桌面季节白名单拦截 + 季节观测保留
	// ─────────────────────────────────────────────────────────────
	validSeason := `{"op":"set_local_weather","weather":"drizzle","airflow":"weak","season":"autumn"}`
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, routeNeighborhood, validSeason)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("Wave K valid season expected 200 ok:true, got %d %s", code, raw)
	}
	upK := lastPost(upNeighborhood)
	if upK == nil {
		t.Fatalf("Wave K valid season did not reach upstream")
	}
	if upK["action"] != "set_local_weather" || upK["weather"] != "drizzle" || upK["airflow"] != "weak" || upK["season"] != "autumn" {
		t.Fatalf("Wave K upstream payload must carry clean season/weather/airflow, got %+v", upK)
	}
	if opKey, _ := upK["operation_key"].(string); strings.TrimSpace(opKey) == "" {
		t.Fatalf("Wave K upstream payload missing operation_key: %+v", upK)
	}

	beforeK := postCount(upNeighborhood)
	badSeason := `{"op":"set_local_weather","weather":"clear","airflow":"medium","season":"monsoon"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, routeNeighborhood, badSeason)
	if code != http.StatusBadRequest || doc["ok"] != false || doc["reason"] != "INVALID_SEASON" {
		t.Fatalf("Wave K invalid season expected 400 INVALID_SEASON, got %d %s", code, raw)
	}
	if after := postCount(upNeighborhood); after != beforeK {
		t.Fatalf("Wave K invalid season must never reach upstream, posts %d -> %d", beforeK, after)
	}

	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, routeNeighborhood, "")
	if code != http.StatusOK || doc["ok"] != true || doc["supported"] != true {
		t.Fatalf("Wave K neighborhood GET expected 200 ok:true supported:true, got %d %s", code, raw)
	}
	nb, _ := doc["neighborhood"].(map[string]any)
	if nb == nil {
		t.Fatalf("Wave K neighborhood GET missing neighborhood map: %s", raw)
	}
	env, _ := nb["environment"].(map[string]any)
	se, _ := env["season_ecology"].(map[string]any)
	if se == nil || se["season"] != "autumn" ||
		se["season_summary_cn"] != "秋风起，院子晾晒正好" || se["sunlight_window"] != "07:10-17:40" {
		t.Fatalf("Wave K season_ecology observables must be preserved, got %+v", se)
	}
	pub, _ := nb["public_life"].(map[string]any)
	fest, _ := pub["seasonal_festival"].(map[string]any)
	if fest == nil || fest["phase"] != "residual_traces" || fest["title_cn"] != "秋日市集" || fest["residue_note_cn"] != "收摊后彩带与回收箱还在" {
		t.Fatalf("Wave K seasonal_festival must be preserved, got %+v", fest)
	}
	if residue, _ := fest["residue_objects"].([]any); len(residue) != 2 {
		t.Fatalf("Wave K residue_objects must drop non-string entries, got %+v", fest["residue_objects"])
	}
	potted, _ := nb["potted_plant"].(map[string]any)
	if potted == nil || potted["leaf_count"] != float64(12) || potted["wilt_recovered_count"] != float64(3) ||
		potted["public_care_note_cn"] != "离家时街坊顺手代浇" || potted["seasonal_state"] != "autumn_growing" {
		t.Fatalf("Wave K potted plant season observables must be preserved, got %+v", potted)
	}
	for _, leak := range []string{"LEAK_", "private_note", "diary_ref", "moisture_pct", "private_root"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("Wave K neighborhood leak %q: %s", leak, raw)
		}
	}

	// ─────────────────────────────────────────────────────────────
	// Wave L：双侧旁注转发 + 假想回复/私分剥离 + 凭据/CSRF 门禁
	// ─────────────────────────────────────────────────────────────
	beforeL := postCount(upElasticPlay)
	annotation := `{"op":"share_distinct_annotation","material_title":"旧地图","page":12,` +
		`"noticed_detail_cn":"页脚画着一只小船","quote_excerpt_cn":"潮水退去","shared_with_partner":true}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, routeElasticPlay, annotation)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("Wave L share_distinct_annotation expected 200 ok:true, got %d %s", code, raw)
	}
	upL := lastPost(upElasticPlay)
	if upL == nil || upL["action"] != "share_distinct_annotation" ||
		upL["material_title"] != "旧地图" || upL["noticed_detail_cn"] != "页脚画着一只小船" ||
		upL["quote_excerpt_cn"] != "潮水退去" || upL["shared_with_partner"] != true {
		t.Fatalf("Wave L upstream distinct annotation payload unexpected: %+v", upL)
	}
	if pg, _ := upL["page"].(float64); pg != 12 {
		t.Fatalf("Wave L upstream page must be 12, got %#v", upL["page"])
	}

	// 伪造 CSRF：必须 403 FORBIDDEN_CSRF，且不触达上游。
	status, body, err := v08CrossStackRequest(client, baseURL, sess, "forged-csrf", http.MethodPost, routeElasticPlay, annotation)
	if err != nil {
		t.Fatalf("Wave L forged CSRF request error: %v", err)
	}
	if status != http.StatusForbidden || !strings.Contains(body, "FORBIDDEN_CSRF") {
		t.Fatalf("Wave L forged CSRF expected 403 FORBIDDEN_CSRF, got %d %s", status, body)
	}
	// 无会话凭据：即使 CSRF 正确也必须拒绝。
	status, body, err = v08CrossStackRequest(client, baseURL, nil, d.csrfToken, http.MethodPost, routeElasticPlay, annotation)
	if err != nil {
		t.Fatalf("Wave L no-session request error: %v", err)
	}
	if status != http.StatusForbidden || !strings.Contains(body, "UNAUTHORIZED_LOCAL_SESSION") {
		t.Fatalf("Wave L no-session expected 403 UNAUTHORIZED_LOCAL_SESSION, got %d %s", status, body)
	}
	if after := postCount(upElasticPlay); after != beforeL+1 {
		t.Fatalf("Wave L rejected requests must not reach upstream, posts %d -> %d", beforeL, after)
	}

	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, routeElasticPlay, "")
	if code != http.StatusOK || doc["ok"] != true || doc["supported"] != true {
		t.Fatalf("Wave L elastic-play GET expected 200 ok:true, got %d %s", code, raw)
	}
	ep, _ := doc["elastic_play"].(map[string]any)
	if ep == nil || ep["target_work_ref"] != "work_ref_crossstack" {
		t.Fatalf("Wave L target_work_ref must be preserved, got %+v", ep)
	}
	anns, _ := ep["distinct_annotations"].([]any)
	if len(anns) != 1 {
		t.Fatalf("Wave L expected exactly 1 shared annotation, got %+v", ep["distinct_annotations"])
	}
	ann, _ := anns[0].(map[string]any)
	if ann["annotation_ref"] != "ann-shared" || ann["noticed_detail_cn"] != "页脚画着一只小船" ||
		ann["quote_excerpt_cn"] != "潮水退去" || ann["shared_with_partner"] != true {
		t.Fatalf("Wave L shared annotation public fields must be preserved, got %+v", ann)
	}
	if ann["comprehension_score_exists"] != false {
		t.Fatalf("Wave L comprehension_score_exists must be forced false, got %+v", ann)
	}
	for _, banned := range []string{"imagined_reply_cn", "private_draft_note_cn", "score"} {
		if _, leaked := ann[banned]; leaked {
			t.Fatalf("Wave L annotation leaked %q: %+v", banned, ann)
		}
	}
	pairs, _ := ep["distinct_annotation_pairs"].([]any)
	if len(pairs) != 1 {
		t.Fatalf("Wave L expected exactly 1 pair, got %+v", ep["distinct_annotation_pairs"])
	}
	pair, _ := pairs[0].(map[string]any)
	if pair["comprehension_score_exists"] != false || pair["same_spot_resonance"] != true {
		t.Fatalf("Wave L pair must keep resonance and disable score, got %+v", pair)
	}
	for _, sideKey := range []string{"subject", "partner"} {
		side, _ := pair[sideKey].(map[string]any)
		if side == nil || side["noticed_detail_cn"] == nil {
			t.Fatalf("Wave L pair side %q missing public detail: %+v", sideKey, pair)
		}
		if _, leaked := side["imagined_reply_cn"]; leaked {
			t.Fatalf("Wave L pair side %q leaked imagined reply: %+v", sideKey, side)
		}
		if _, leaked := side["score"]; leaked {
			t.Fatalf("Wave L pair side %q leaked score: %+v", sideKey, side)
		}
	}
	for _, leak := range []string{"LEAK_", "imagined_reply_cn", "\"score\""} {
		if strings.Contains(raw, leak) {
			t.Fatalf("Wave L elastic-play leak %q: %s", leak, raw)
		}
	}

	// ─────────────────────────────────────────────────────────────
	// Wave M：热饮/书签转发、主体动作伴侣门禁、私有小名/隐藏物件剥离
	// ─────────────────────────────────────────────────────────────
	hotDrink := `{"action":"partner_bring_item","label_cn":"热红茶","item_kind":"drink",` +
		`"target_parent_id":"home_desk","thermal":"hot","portions":1}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, routeLivingTraces, hotDrink)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("Wave M partner_bring_item hot drink expected 200 ok:true, got %d %s", code, raw)
	}
	upM := lastPost(upLivingTraces)
	if upM == nil || upM["action"] != "partner_bring_item" || upM["label_cn"] != "热红茶" ||
		upM["item_kind"] != "drink" || upM["thermal"] != "hot" || upM["target_parent_id"] != "home_desk" {
		t.Fatalf("Wave M upstream hot drink payload unexpected: %+v", upM)
	}

	beforeRejected := postCount(upLivingTraces)
	for _, body := range []string{
		`{"action":"compose_open_act","intent_cn":"烧水泡壶热茶"}`,
		`{"action":"name_personal_corner","zone_id":"window_nook","nickname_cn":"窗边小窝"}`,
	} {
		code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, routeLivingTraces, body)
		if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "FORBIDDEN_PARTNER_ACTION" {
			t.Fatalf("Wave M subject-only body %s expected 403 FORBIDDEN_PARTNER_ACTION, got %d %s", body, code, raw)
		}
	}
	if after := postCount(upLivingTraces); after != beforeRejected {
		t.Fatalf("Wave M subject-only actions must never reach upstream, posts %d -> %d", beforeRejected, after)
	}

	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, routeLivingTraces, "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("Wave M living-traces GET expected 200 ok:true, got %d %s", code, raw)
	}
	lt, _ := doc["living_traces"].(map[string]any)
	if lt == nil {
		t.Fatalf("Wave M living-traces GET missing living_traces map: %s", raw)
	}
	if lt["private_text_included"] != false {
		t.Fatalf("Wave M partner view must exclude private text: %+v", lt)
	}
	ms, _ := lt["matter_space"].(map[string]any)
	if ms == nil {
		t.Fatalf("Wave M living-traces GET missing matter_space: %s", raw)
	}
	nicks, _ := ms["zone_nicknames"].(map[string]any)
	if len(nicks) != 1 {
		t.Fatalf("Wave M expected only shared nickname kept, got %+v", ms["zone_nicknames"])
	}
	nick, _ := nicks["window_nook"].(map[string]any)
	if nick == nil || nick["zone_id"] != "window_nook" || nick["nickname_cn"] != "窗边小窝" || nick["shared_with_partner"] != true {
		t.Fatalf("Wave M shared nickname must be preserved cleanly, got %+v", nicks)
	}
	if _, leaked := nick["private_note_cn"]; leaked {
		t.Fatalf("Wave M private nickname note leaked: %+v", nick)
	}
	for _, dropped := range []string{"desk_corner", "bed_nook"} {
		if _, leaked := nicks[dropped]; leaked {
			t.Fatalf("Wave M unshared nickname %q must be dropped, got %+v", dropped, nicks)
		}
	}

	objs, _ := ms["objects"].([]any)
	byID := map[string]map[string]any{}
	for _, item := range objs {
		if om, isMap := item.(map[string]any); isMap {
			if id, _ := om["object_id"].(string); id != "" {
				byID[id] = om
			}
		}
	}
	tea := byID["hot_tea"]
	if tea == nil {
		t.Fatalf("Wave M hot tea object must be preserved, got %+v", byID)
	}
	if tea["scalding_until_iso"] != "2035-01-01T08:00:00Z" || tea["scalding_wait_minutes"] != float64(6) ||
		tea["bookmark_page"] != float64(12) || tea["revisit_offset"] != float64(-2) {
		t.Fatalf("Wave M tea scalding/bookmark fields must pass through, got %+v", tea)
	}
	if sealed := byID["sealed_letter"]; sealed == nil {
		t.Fatalf("Wave M sealed letter must be preserved, got %+v", byID)
	} else if _, leaked := sealed["bookmark_page"]; leaked {
		t.Fatalf("Wave M sealed letter must not expose bookmark_page: %+v", sealed)
	}
	if _, leaked := byID["private_diary"]; leaked {
		t.Fatalf("Wave M private hidden object must be dropped, got %+v", byID)
	}
	for _, leak := range []string{"LEAK_", "hidden_count", "private_count", "偷偷叫它小破桌", "没标记的称呼"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("Wave M living-traces leak %q: %s", leak, raw)
		}
	}

	// 并发只读 GET：全部 200，且绝不产生额外写请求。
	beforeConcurrentM := postCount(upLivingTraces)
	const mGETs = 6
	mResults := make(chan struct {
		code int
		body string
		err  error
	}, mGETs)
	var mWG sync.WaitGroup
	for i := 0; i < mGETs; i++ {
		mWG.Add(1)
		go func() {
			defer mWG.Done()
			c, b, e := v08CrossStackRequest(client, baseURL, sess, "", http.MethodGet, routeLivingTraces, "")
			mResults <- struct {
				code int
				body string
				err  error
			}{c, b, e}
		}()
	}
	mWG.Wait()
	close(mResults)
	for res := range mResults {
		if res.err != nil {
			t.Fatalf("Wave M concurrent GET error: %v", res.err)
		}
		if res.code != http.StatusOK || !strings.Contains(res.body, `"ok":true`) {
			t.Fatalf("Wave M concurrent GET expected 200 ok:true, got %d %s", res.code, res.body)
		}
	}
	if after := postCount(upLivingTraces); after != beforeConcurrentM {
		t.Fatalf("Wave M read-only GETs must not issue upstream writes, posts %d -> %d", beforeConcurrentM, after)
	}

	// ─────────────────────────────────────────────────────────────
	// Wave N：个人小习惯主体门禁 + 伴侣过滤 + 并发安全
	// ─────────────────────────────────────────────────────────────
	beforeN := postCount(upEmergent)
	curate := `{"action":"curate_personal_ritual","ritual_id":"ritual_private","status":"technique_retained"}`
	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, routeEmergent, curate)
	if code != http.StatusForbidden || doc["ok"] != false || doc["reason"] != "SUBJECT_ONLY_ACTION" {
		t.Fatalf("Wave N curate_personal_ritual expected 403 SUBJECT_ONLY_ACTION, got %d %s", code, raw)
	}
	if after := postCount(upEmergent); after != beforeN {
		t.Fatalf("Wave N subject-only ritual curation must never reach upstream, posts %d -> %d", beforeN, after)
	}

	// 并发混合：主体门禁 POST 恒 403，只读 GET 恒 200，均不触达上游写。
	const nWorkers = 8
	nResults := make(chan struct {
		kind string
		code int
		body string
		err  error
	}, nWorkers)
	var nWG sync.WaitGroup
	for i := 0; i < nWorkers; i++ {
		nWG.Add(1)
		go func(i int) {
			defer nWG.Done()
			if i%2 == 0 {
				c, b, e := v08CrossStackRequest(client, baseURL, sess, d.csrfToken, http.MethodPost, routeEmergent, curate)
				nResults <- struct {
					kind string
					code int
					body string
					err  error
				}{"post", c, b, e}
				return
			}
			c, b, e := v08CrossStackRequest(client, baseURL, sess, "", http.MethodGet, routeEmergent, "")
			nResults <- struct {
				kind string
				code int
				body string
				err  error
			}{"get", c, b, e}
		}(i)
	}
	nWG.Wait()
	close(nResults)
	for res := range nResults {
		if res.err != nil {
			t.Fatalf("Wave N concurrent %s error: %v", res.kind, res.err)
		}
		if res.kind == "post" {
			if res.code != http.StatusForbidden || !strings.Contains(res.body, "SUBJECT_ONLY_ACTION") {
				t.Fatalf("Wave N concurrent POST expected 403 SUBJECT_ONLY_ACTION, got %d %s", res.code, res.body)
			}
			continue
		}
		if res.code != http.StatusOK || !strings.Contains(res.body, `"ok":true`) {
			t.Fatalf("Wave N concurrent GET expected 200 ok:true, got %d %s", res.code, res.body)
		}
	}
	if after := postCount(upEmergent); after != beforeN {
		t.Fatalf("Wave N concurrent gate must not issue upstream writes, posts %d -> %d", beforeN, after)
	}

	code, raw, doc = doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, routeEmergent, "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("Wave N emergent-echoes GET expected 200 ok:true, got %d %s", code, raw)
	}
	ee, _ := doc["emergent_echoes"].(map[string]any)
	if ee == nil {
		t.Fatalf("Wave N emergent-echoes GET missing emergent_echoes map: %s", raw)
	}
	rituals, _ := ee["personal_rituals"].([]any)
	if len(rituals) != 1 {
		t.Fatalf("Wave N expected exactly 1 public ritual, got %+v", ee["personal_rituals"])
	}
	rit, _ := rituals[0].(map[string]any)
	if rit["ritual_id"] != "ritual_public" || rit["title_cn"] != "睡前把窗缝留一指" ||
		rit["status"] != "provisional_custom" || rit["context_scope_cn"] != "临睡前" {
		t.Fatalf("Wave N public ritual fields must be preserved, got %+v", rit)
	}
	if rit["omission_debt"] != float64(0) || rit["auto_declared_by_count"] != false {
		t.Fatalf("Wave N omission debt must be zeroed, got %+v", rit)
	}
	for _, banned := range []string{"source_work_ref", "streak_days", "habit_score", "private_note_cn"} {
		if _, leaked := rit[banned]; leaked {
			t.Fatalf("Wave N ritual leaked private/scoring field %q: %+v", banned, rit)
		}
	}
	for _, leak := range []string{"LEAK_", "streak_days", "habit_score", "affinity_score", "intimacy"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("Wave N emergent-echoes leak %q: %s", leak, raw)
		}
	}

	// 全链路上游边界：绝不携带主体凭据头，所有转发 POST 必须带伴侣 CSRF 与 Origin。
	mu.Lock()
	secret := sawSecretHeader
	missing := sawMissingUpstream
	totalCalls := len(calls)
	mu.Unlock()
	if secret {
		t.Fatalf("cross-stack gateway MUST NOT send subject capability/actor/auth headers upstream")
	}
	if missing {
		t.Fatalf("cross-stack gateway MUST send Partner X-CSRF-Token and Origin headers upstream")
	}
	if totalCalls == 0 {
		t.Fatalf("expected upstream calls to be exercised")
	}
}
