package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV08WaveZ2ElasticPlayPreservedWorkNotesScrub(t *testing.T) {
	raw := map[string]any{
		"private_concern": "不外露的顶层心事",
		"active_concerns": []any{"secret_concern_top"},
		"day_direction": map[string]any{
			"direction_stage":    "offline_paused",
			"offline_gap_notice": "昨晚关机休息了一整段，期间没有补造假日程。",
			"private_concern":    "只留给自己的顾虑",
			"active_concerns":    []any{"c_internal_01"},
			"optional_directions": []any{
				map[string]any{"title_cn": "去街角焙煎屋闻豆香", "shared_with_partner": true},
				map[string]any{"title_cn": "独自发呆的私密念头", "shared_with_partner": false},
			},
			"preserved_work_notes": []any{
				"裸字符串私密草稿必须整条剥掉",
				map[string]any{
					"note_cn": "还没想好要不要说的半句诗",
					"shared":  false,
					"author":  "subject",
				},
				map[string]any{
					"note_cn": "缺省未标共享的个人断点",
				},
				map[string]any{
					"note_cn":         "写到第三段窗边雨声时先搁笔了",
					"shared":          true,
					"author":          "subject",
					"private_concern": "内部心事不该跟着漏出",
					"active_concerns": []any{"c_hidden"},
				},
				map[string]any{
					"note_cn": "我帮你夹好书签的那一页",
					"shared":  false,
					"author":  "partner",
				},
			},
		},
	}

	cleaned := scrubPartnerV04ElasticPlay(raw)
	blobBytes, err := json.Marshal(cleaned)
	if err != nil {
		t.Fatalf("marshal scrubbed elastic play: %v", err)
	}
	blob := string(blobBytes)

	for _, leaked := range []string{
		"不外露的顶层心事",
		"secret_concern_top",
		"只留给自己的顾虑",
		"c_internal_01",
		"独自发呆的私密念头",
		"裸字符串私密草稿必须整条剥掉",
		"还没想好要不要说的半句诗",
		"缺省未标共享的个人断点",
		"内部心事不该跟着漏出",
		"c_hidden",
		"private_concern",
		"active_concerns",
	} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("scrubPartnerV04ElasticPlay leaked %q in %s", leaked, blob)
		}
	}

	dd, ok := cleaned["day_direction"].(map[string]any)
	if !ok {
		t.Fatalf("expected day_direction map, got %T", cleaned["day_direction"])
	}
	if dd["direction_stage"] != "offline_paused" {
		t.Fatalf("direction_stage = %#v, want offline_paused", dd["direction_stage"])
	}
	if dd["offline_gap_notice"] != "昨晚关机休息了一整段，期间没有补造假日程。" {
		t.Fatalf("offline_gap_notice = %#v", dd["offline_gap_notice"])
	}
	notes, ok := dd["preserved_work_notes"].([]any)
	if !ok || len(notes) != 2 {
		t.Fatalf("expected exactly 2 kept preserved_work_notes (shared + partner), got %#v", dd["preserved_work_notes"])
	}
	n0, _ := notes[0].(map[string]any)
	n1, _ := notes[1].(map[string]any)
	if n0["note_cn"] != "写到第三段窗边雨声时先搁笔了" || n1["note_cn"] != "我帮你夹好书签的那一页" {
		t.Fatalf("unexpected kept preserved_work_notes: %+v", notes)
	}
}

func TestV08WaveZ2NeighborhoodConcernShelfAndCafeResident(t *testing.T) {
	type capturedPost struct {
		path    string
		payload map[string]any
	}
	var (
		mu    sync.Mutex
		posts []capturedPost
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-z2-nb"}`))
			return
		}
		if r.URL.Path == "/api/phone/v04/neighborhood" && r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			posts = append(posts, capturedPost{path: r.URL.Path, payload: m})
			mu.Unlock()
			_, _ = w.Write([]byte(`{
				"ok": true,
				"status": "applied",
				"data": {
					"second_resident": {
						"display_name": "佐伯葵",
						"role_cn": "街角焙煎咖啡屋店主",
						"schedule_label_cn": "午后手冲与烘豆时段",
						"counter_note_cn": "今日拼配偏坚果可可香",
						"coaster_notes": [{"note_cn": "雨天烘焙香很好闻"}]
					}
				}
			}`))
			return
		}
		if r.URL.Path == "/api/phone/v04/neighborhood" && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"concern_tinted_shelf": {
						"active_concerns": ["怎么把潮声写得更自然"],
						"concern_id": "conc_99",
						"concern_text": "私下琢磨的句子节奏",
						"matched_concern_text": "句子节奏",
						"private_reason": "因为昨晚改稿卡住了",
						"shelf_books": [
							{
								"title": "海风与木窗手记",
								"display_note": "温井店主摆在靠窗第一格的散文小集",
								"concern_id": "conc_99",
								"concern_text": "私下琢磨的句子节奏",
								"matched_concern_text": "句子节奏",
								"private_reason": "内部匹配得分"
							},
							{
								"title_cn": "小城焙煎图鉴",
								"public_note_cn": "扉页夹着烘焙度色卡"
							}
						]
					},
					"second_resident": {
						"display_name": "佐伯葵",
						"role_cn": "街角焙煎咖啡屋店主",
						"schedule_label_cn": "午后手冲与烘豆时段",
						"counter_note_cn": "今日深烘曼特宁刚出炉",
						"weather_note_cn": "细雨天店门口借伞桶已摆出",
						"private_note": "店主自己的账本草稿"
					}
				}
			}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) GET /api/v07/v04-neighborhood：剥离所有 concern 私密键，保留展架公开书目与第二位独立居民
	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/v04-neighborhood", "")
	if codeG != http.StatusOK || docG["ok"] != true || docG["supported"] != true {
		t.Fatalf("GET v04-neighborhood expected 200 ok:true supported:true, got %d %s", codeG, rawG)
	}
	for _, leaked := range []string{
		"active_concerns",
		"concern_id",
		"concern_text",
		"matched_concern_text",
		"private_reason",
		"怎么把潮声写得更自然",
		"私下琢磨的句子节奏",
		"因为昨晚改稿卡住了",
		"内部匹配得分",
		"店主自己的账本草稿",
	} {
		if strings.Contains(rawG, leaked) {
			t.Fatalf("GET v04-neighborhood leaked private concern/resident field %q: %s", leaked, rawG)
		}
	}
	for _, kept := range []string{
		"海风与木窗手记",
		"温井店主摆在靠窗第一格的散文小集",
		"小城焙煎图鉴",
		"佐伯葵",
		"街角焙煎咖啡屋店主",
		"午后手冲与烘豆时段",
	} {
		if !strings.Contains(rawG, kept) {
			t.Fatalf("GET v04-neighborhood missing expected public field %q: %s", kept, rawG)
		}
	}

	// 2) POST /api/v07/v04-neighborhood interact_cafe_resident：非法请求先拦截，合法请求白名单转发
	for _, badBody := range []string{
		`{"action":"interact_cafe_resident","note":"   "}`,
		`{"action":"interact_cafe_resident","note":123}`,
		`{"action":"interact_cafe_resident","note":"想冒充主体","author_side":"subject"}`,
	} {
		bCode, bRaw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v04-neighborhood", badBody)
		if bCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on %s, got %d %s", badBody, bCode, bRaw)
		}
	}

	codeP, rawP, docP := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, "/api/v07/v04-neighborhood",
		`{"action":"interact_cafe_resident","note":"  雨天烘焙香\r\n很好闻  ","coaster_text":"多谢热咖啡","extra_untrusted":"drop_me"}`,
	)
	if codeP != http.StatusOK || docP["ok"] != true {
		t.Fatalf("interact_cafe_resident POST expected 200 ok:true, got %d %s", codeP, rawP)
	}

	mu.Lock()
	gotPosts := append([]capturedPost(nil), posts...)
	mu.Unlock()
	if len(gotPosts) != 1 {
		t.Fatalf("expected exactly 1 upstream POST, got %d", len(gotPosts))
	}
	up := gotPosts[0].payload
	if up["action"] != "interact_cafe_resident" || up["note"] != "雨天烘焙香 很好闻" || up["coaster_text"] != "多谢热咖啡" {
		t.Fatalf("unexpected upstream payload: %+v", up)
	}
	if _, hasExtra := up["extra_untrusted"]; hasExtra {
		t.Fatalf("upstream payload must strip unknown fields, got %+v", up)
	}
	if opKey, _ := up["operation_key"].(string); strings.TrimSpace(opKey) == "" {
		t.Fatalf("expected non-empty operation_key in %+v", up)
	}
}

func TestV08WaveZ2LivingTracesThreeWayStorageBoundary(t *testing.T) {
	raw := map[string]any{
		"matter_space_read_status": "UNAVAILABLE",
		"zone_boundary_states": []any{
			map[string]any{
				"zone_id":        "subject_private_drawer",
				"label_cn":       "书桌下层私人抽屉",
				"storage_status": "PRIVATE",
				"visibility":     "private",
				"is_private":     true,
				"item_count":     4,
				"secret_items":   []any{"日记本"},
			},
			map[string]any{
				"zone_id":        "home_desk",
				"label_cn":       "靠窗书桌",
				"storage_status": "EMPTY",
				"item_count":     0,
			},
		},
		"matter_space": map[string]any{
			"matter_space_read_status": "AVAILABLE",
			"zone_boundary_states": []any{
				map[string]any{
					"zone_id":        "subject_private_drawer",
					"label_cn":       "私人抽屉",
					"storage_status": "PRIVATE",
					"visibility":     "private",
					"item_count":     9,
				},
			},
		},
	}

	cleaned := scrubPartnerV08LivingTraces(raw)
	if cleaned["matter_space_read_status"] != "UNAVAILABLE" {
		t.Fatalf("top matter_space_read_status = %#v, want UNAVAILABLE", cleaned["matter_space_read_status"])
	}

	checkPrivateNilCount := func(where string, listVal any) {
		t.Helper()
		arr, ok := listVal.([]any)
		if !ok || len(arr) == 0 {
			t.Fatalf("%s: expected non-empty zone_boundary_states array, got %#v", where, listVal)
		}
		privRow, _ := arr[0].(map[string]any)
		if privRow["storage_status"] != "PRIVATE" {
			t.Fatalf("%s: expected PRIVATE boundary preserved, got %+v", where, privRow)
		}
		if cnt, exists := privRow["item_count"]; !exists || cnt != nil {
			t.Fatalf("%s: PRIVATE boundary must keep item_count=nil, got exists=%v val=%#v", where, exists, cnt)
		}
		if _, leaked := privRow["secret_items"]; leaked {
			t.Fatalf("%s: PRIVATE boundary leaked secret_items: %+v", where, privRow)
		}
	}

	checkPrivateNilCount("top-level", cleaned["zone_boundary_states"])
	ms, _ := cleaned["matter_space"].(map[string]any)
	if ms["matter_space_read_status"] != "AVAILABLE" {
		t.Fatalf("matter_space.matter_space_read_status = %#v, want AVAILABLE", ms["matter_space_read_status"])
	}
	checkPrivateNilCount("matter_space", ms["zone_boundary_states"])

	blob, _ := json.Marshal(cleaned)
	if strings.Contains(string(blob), "日记本") {
		t.Fatalf("scrubbed living_traces leaked private drawer contents: %s", string(blob))
	}
}

func TestV08WaveZ2StaticHTMLWiringAndSafety(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	requiredMarkers := []string{
		`id="v04DayDirectionBox"`,
		"顺手进行中",
		"中途搁下 · 无打卡债",
		"停机暂歇中 · 不补造假经历",
		"offline_gap_notice",
		"今日书店展架书目",
		"second_resident",
		"留杯垫便签",
		"interact_cafe_resident",
		"matter_space_read_status",
		"zone_boundary_states",
		"房间物态暂不可读（不冒充空置）",
		"私人空间 · 不对外展开",
		"migration_loss_manifest",
		"随箱带走：",
		"留在原机不跨机携带：",
		"接口密钥、运行态临时锁与私密许可",
		"capability_recheck_required",
	}
	for _, marker := range requiredMarkers {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected Wave Z2 marker %q in web/index.html", marker)
		}
	}

	extractSection := func(startAnchor, endAnchor string) string {
		i := strings.Index(html, startAnchor)
		if i < 0 {
			t.Fatalf("missing start anchor %q in web/index.html", startAnchor)
		}
		j := strings.Index(html[i:], endAnchor)
		if j <= 0 {
			t.Fatalf("missing end anchor %q after %q in web/index.html", endAnchor, startAnchor)
		}
		return html[i : i+j]
	}

	newBlocks := []string{
		extractSection("// waveW1 concern_tinted_shelf + second_resident", "// waveW1 concern_tinted_shelf + second_resident end"),
		extractSection("const ddObj = (ep.day_direction", "// 温和展示 offered / revealed 小惊喜"),
		extractSection("const SUIT_DOMAIN_CN = {", "if($('v02SourceFreshnessList')){"),
		extractSection("function renderV08MatterSpace(ms, ok, unavailableText, objectsMap, microzone, rootData){", "const zonesBox = $('v08MatterZonesList');"),
	}

	for idx, blk := range newBlocks {
		for _, banned := range []string{"千代", "她"} {
			if strings.Contains(blk, banned) {
				t.Fatalf("Wave Z2 block[%d] must stay pronoun-neutral, found %q", idx, banned)
			}
		}
		if strings.Contains(blk, "transform:") || strings.Contains(blk, "transform :") {
			t.Fatalf("Wave Z2 block[%d] must contain zero resting CSS transform", idx)
		}
		for _, r := range blk {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("Wave Z2 block[%d] must contain zero emojis/symbols, found %q (U+%04X)", idx, string(r), r)
			}
		}
	}

	if strings.Contains(html, "千代") {
		t.Fatalf("web/index.html must contain zero hardcoded 千代")
	}
	if sheCount := strings.Count(html, "她"); sheCount != 7 {
		t.Fatalf("web/index.html must not introduce new hardcoded 她 (got %d, want 7)", sheCount)
	}
}
