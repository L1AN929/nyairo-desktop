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

func TestV08WaveZ3EScrubPartnerLettersOwnDraftsIsolation(t *testing.T) {
	raw := map[string]any{
		"subject_slow_letter_drafts": []any{
			map[string]any{"draft_id": "subj_secret_01", "body": "绝不能漏出的主体私下慢信草稿"},
		},
		"subject_draft_count":          2,
		"hidden_draft_count":           2,
		"unshared_draft_count":         2,
		"total_draft_count":            3,
		"slow_letter_draft_count":      3,
		"own_slow_letter_drafts_count": 3,
		"own_slow_letter_drafts": []any{
			map[string]any{
				"draft_id":                  "d_partner_cooling",
				"author_side":               "partner",
				"title":                     "海风起时的信",
				"body":                      "等静置满三天再寄给你",
				"postmark_place":            "海边邮筒",
				"ready_to_post":             false,
				"remaining_cooling_seconds": 172800,
				"private_internal_debug":    "strip_this_key",
			},
			map[string]any{
				"draft_id":       "d_subject_cooling",
				"author_side":    "subject",
				"title":          "主体未寄出的信",
				"body":           "主体还在静置犹豫的正文绝不能出现在伴侣端",
				"ready_to_post":  false,
			},
			map[string]any{
				"draft_id": "d_missing_side",
				"body":     "缺省无 author_side 的草稿也一律剥除",
			},
		},
	}

	cleaned := scrubPartnerLetters(raw)
	blobBytes, err := json.Marshal(cleaned)
	if err != nil {
		t.Fatalf("marshal scrubPartnerLetters: %v", err)
	}
	blob := string(blobBytes)

	for _, leaked := range []string{
		"subj_secret_01",
		"绝不能漏出的主体私下慢信草稿",
		"d_subject_cooling",
		"主体未寄出的信",
		"主体还在静置犹豫的正文绝不能出现在伴侣端",
		"d_missing_side",
		"缺省无 author_side 的草稿也一律剥除",
		"subject_slow_letter_drafts",
		"subject_draft_count",
		"hidden_draft_count",
		"unshared_draft_count",
		"total_draft_count",
		"slow_letter_draft_count",
		"strip_this_key",
	} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("scrubPartnerLetters leaked %q in %s", leaked, blob)
		}
	}

	own, ok := cleaned["own_slow_letter_drafts"].([]any)
	if !ok || len(own) != 1 {
		t.Fatalf("expected exactly 1 partner draft preserved, got %#v", cleaned["own_slow_letter_drafts"])
	}
	if cnt := cleaned["own_slow_letter_drafts_count"]; cnt != 1 {
		t.Fatalf("own_slow_letter_drafts_count = %#v, want 1 (zero subject count leak)", cnt)
	}
	d0, _ := own[0].(map[string]any)
	if d0["draft_id"] != "d_partner_cooling" || d0["author_side"] != "partner" || d0["title"] != "海风起时的信" {
		t.Fatalf("unexpected preserved partner draft: %+v", d0)
	}
}

func TestV08WaveZ3EWindowKeepsakeSlowLetterDraftPostProxyAndGuards(t *testing.T) {
	type capturedPost struct {
		path    string
		csrf    string
		payload map[string]any
	}
	var (
		mu    sync.Mutex
		posts []capturedPost
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-z3e-slow"}`))
		case "/api/phone/home/window":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"at_home":true,"plants":[]}}`))
		case "/api/phone/home/keepsakes":
			if r.Method == http.MethodPost {
				raw, _ := io.ReadAll(r.Body)
				var m map[string]any
				_ = json.Unmarshal(raw, &m)
				mu.Lock()
				posts = append(posts, capturedPost{
					path:    r.URL.Path,
					csrf:    r.Header.Get("X-CSRF-Token"),
					payload: m,
				})
				mu.Unlock()
				_, _ = w.Write([]byte(`{
					"ok": true,
					"status": "applied",
					"data": {
						"own_slow_letter_drafts": [
							{"draft_id": "sd_01", "author_side": "partner", "title": "坡道邮筒", "body": "静置三天", "ready_to_post": false, "remaining_cooling_seconds": 259200},
							{"draft_id": "sd_subj_leak", "author_side": "subject", "body": "主体未投递草稿"}
						]
					}
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"fridge_pins": [],
					"own_slow_letter_drafts": [
						{"draft_id": "sd_01", "author_side": "partner", "title": "坡道邮筒", "body": "静置三天", "ready_to_post": true, "remaining_cooling_seconds": 0},
						{"draft_id": "sd_subj_leak", "author_side": "subject", "body": "主体未投递草稿"}
					]
				}
			}`))
		case "/api/phone/home/letters":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"letters":[]}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	d.cfg.Distro = ""
	const route = "/api/v07/window-keepsake"

	// 1) 伪造字段、分数键、未知动作与越界参数一律 400 拒绝且零上游请求
	badBodies := []string{
		`{"action":"save_slow_letter_draft","body":"想冒充主体","author_side":"subject"}`,
		`{"action":"save_slow_letter_draft","body":"想篡改时间","drafted_at":"2020-01-01T00:00:00Z"}`,
		`{"action":"save_slow_letter_draft","body":"想跳过静置","cools_until":"2020-01-01T00:00:00Z"}`,
		`{"action":"save_slow_letter_draft","body":"想刷好感分","affection_score":99}`,
		`{"action":"save_slow_letter_draft","body":"想塞 actor_side","actor_side":"subject"}`,
		`{"action":"save_slow_letter_draft","body":"想塞 uid","uid":"u_root"}`,
		`{"action":"save_slow_letter_draft","body":"   "}`,
		`{"action":"save_slow_letter_draft","body":"` + strings.Repeat("信", 1001) + `"}`,
		`{"action":"save_slow_letter_draft","title":"` + strings.Repeat("题", 121) + `","body":"正常正文"}`,
		`{"action":"save_slow_letter_draft","postmark_place":"` + strings.Repeat("地", 81) + `","body":"正常正文"}`,
		`{"action":"revise_slow_letter_draft","draft_id":"","body":"改一句"}`,
		`{"action":"discard_slow_letter_draft","draft_id":""}`,
		`{"action":"post_drafted_slow_letter","draft_id":"sd_01","delay_hours":0}`,
		`{"action":"post_drafted_slow_letter","draft_id":"sd_01","delay_hours":169}`,
		`{"action":"force_deliver_now","draft_id":"sd_01"}`,
	}
	for _, bad := range badBodies {
		bCode, bRaw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
		if bCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d %s", bad, bCode, bRaw)
		}
	}

	mu.Lock()
	rejectedPosts := len(posts)
	mu.Unlock()
	if rejectedPosts != 0 {
		t.Fatalf("expected 0 upstream POSTs on rejected payloads, got %d", rejectedPosts)
	}

	// 2) 4 个合法慢信草稿动作带 CSRF 干净转发至 /api/phone/home/keepsakes
	validCases := []string{
		`{"action":"save_slow_letter_draft","title":"雨后坡道","body":"想把今天看到的海鸥写给你","postmark_place":"海边邮筒"}`,
		`{"action":"revise_slow_letter_draft","draft_id":"sd_01","title":"雨后坡道（二稿）","body":"添一句傍晚的潮声","postmark_place":"灯塔邮筒"}`,
		`{"action":"post_drafted_slow_letter","draft_id":"sd_01","delay_hours":24}`,
		`{"action":"discard_slow_letter_draft","draft_id":"sd_02"}`,
	}
	for _, body := range validCases {
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("valid slow-letter action %s expected 200 ok:true, got %d %s", body, code, raw)
		}
		if strings.Contains(raw, "sd_subj_leak") || strings.Contains(raw, "主体未投递草稿") {
			t.Fatalf("POST response leaked subject draft: %s", raw)
		}
	}

	mu.Lock()
	gotPosts := append([]capturedPost(nil), posts...)
	mu.Unlock()
	if len(gotPosts) != 4 {
		t.Fatalf("expected 4 upstream POSTs, got %d", len(gotPosts))
	}
	wantActs := []string{
		"save_slow_letter_draft",
		"revise_slow_letter_draft",
		"post_drafted_slow_letter",
		"discard_slow_letter_draft",
	}
	for i, wantAct := range wantActs {
		if gotPosts[i].path != "/api/phone/home/keepsakes" {
			t.Fatalf("post[%d] path = %q, want /api/phone/home/keepsakes", i, gotPosts[i].path)
		}
		if gotPosts[i].csrf != "csrf-z3e-slow" {
			t.Fatalf("post[%d] missing CSRF header: %q", i, gotPosts[i].csrf)
		}
		if gotPosts[i].payload["action"] != wantAct {
			t.Fatalf("post[%d] action = %#v, want %q", i, gotPosts[i].payload["action"], wantAct)
		}
		if opKey, _ := gotPosts[i].payload["operation_key"].(string); strings.TrimSpace(opKey) == "" {
			t.Fatalf("post[%d] missing operation_key: %+v", i, gotPosts[i].payload)
		}
	}
	if gotPosts[2].payload["delay_hours"] != float64(24) {
		t.Fatalf("post_drafted_slow_letter delay_hours = %#v, want 24", gotPosts[2].payload["delay_hours"])
	}

	// 3) GET /api/v07/window-keepsake 返回伴侣草稿并隔离主体草稿
	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
	if codeG != http.StatusOK || docG["ok"] != true || docG["supported"] != true {
		t.Fatalf("GET window-keepsake failed: %d %s", codeG, rawG)
	}
	if !strings.Contains(rawG, "坡道邮筒") || strings.Contains(rawG, "主体未投递草稿") {
		t.Fatalf("GET window-keepsake draft isolation failed: %s", rawG)
	}
}

func TestV08WaveZ3EStaticHTMLWiringAndSafety(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	requiredMarkers := []string{
		`id="v07SlowLetterDraftSection"`,
		`写一封慢信草稿（静置满 72 小时后方可投递邮筒 · 随时可改可撤无负担）`,
		`placeholder="信件小标题（可留空）"`,
		`placeholder="邮戳地点（如：海边邮筒）"`,
		`placeholder="写下想慢慢寄出的话，存进信封静置三天…"`,
		`存为慢信草稿`,
		`已静置满 72h · 可投递`,
		`投进邮筒寄出`,
		`静置沉淀中 · 约剩 `,
		`未满 72h 暂缓寄出`,
		`放下草稿`,
		`save_slow_letter_draft`,
		`revise_slow_letter_draft`,
		`discard_slow_letter_draft`,
		`post_drafted_slow_letter`,
	}
	for _, marker := range requiredMarkers {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected Wave Z3E marker %q in web/index.html", marker)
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
		extractSection(`id="v07SlowLetterDraftSection"`, `<!-- 0.8 通用物件`),
		extractSection(`let _v07EditingSlowDraftId = '';`, `function toggleHomeKeepsakeDrawer(forceOpen){`),
	}

	for idx, blk := range newBlocks {
		for _, banned := range []string{"千代", "她"} {
			if strings.Contains(blk, banned) {
				t.Fatalf("Wave Z3E block[%d] must stay pronoun-neutral, found %q", idx, banned)
			}
		}
		if strings.Contains(blk, "transform:") || strings.Contains(blk, "transform :") {
			t.Fatalf("Wave Z3E block[%d] must contain zero resting CSS transform", idx)
		}
		for _, r := range blk {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("Wave Z3E block[%d] must contain zero emojis/symbols, found %q (U+%04X)", idx, string(r), r)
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
