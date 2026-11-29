package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func v09Wave35FindNode() string {
	candidates := []string{
		`D:\RUANJIAN\node.exe`,
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	return ""
}

func v09Wave35ReadCleanUTF8LF(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) || bytes.Contains(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("%s must not contain UTF-8 BOM", path)
	}
	if bytes.Contains(raw, []byte("\r\n")) || bytes.Contains(raw, []byte("\r")) {
		t.Fatalf("%s must use pure LF line endings (found CR)", path)
	}
	return string(raw)
}

func TestV09Wave35ProxyEmergentEchoesFadeAndFutureQuestions(t *testing.T) {
	// 1) Direct unit check on v08EmergentFilterSharedVisibility
	filtered := v08EmergentFilterSharedVisibility([]any{
		map[string]any{
			"question_id":       "fq_shared_work",
			"question_cn":       "下回翻到这一稿，还会不会喜欢这句收尾",
			"visibility":        "shared",
			"anchor_kind":       "  work  ",
			"anchor_ref":        "art_sea_wall_01",
			"anchor_version_id": "v2_draft",
			"attached_side":     "work_back_face",
			"has_red_dot":       true,
			"private_count":     4,
			"private_note":      "LEAK_DIRECT_NOTE",
		},
		map[string]any{
			"question_id": "fq_priv",
			"question_cn": "LEAK_DIRECT_PRIVATE",
			"visibility":  "private",
		},
		map[string]any{
			"question_id": "fq_missing_vis",
			"question_cn": "LEAK_DIRECT_MISSING",
		},
	})
	if len(filtered) != 1 {
		t.Fatalf("expected 1 shared future_self_question, got %d (%+v)", len(filtered), filtered)
	}
	fq0, _ := filtered[0].(map[string]any)
	if fq0["anchor_kind"] != "work" || fq0["anchor_ref"] != "art_sea_wall_01" ||
		fq0["anchor_version_id"] != "v2_draft" || fq0["attached_side"] != "work_back_face" {
		t.Fatalf("safe anchor fields lost or untrimmed: %+v", fq0)
	}
	if fq0["has_red_dot"] != false {
		t.Fatalf("expected forced has_red_dot=false, got %+v", fq0["has_red_dot"])
	}
	if _, hasPriv := fq0["private_note"]; hasPriv {
		t.Fatalf("private_note leaked in v08EmergentFilterSharedVisibility: %+v", fq0)
	}
	if _, hasPrivCnt := fq0["private_count"]; hasPrivCnt {
		t.Fatalf("private_count leaked in v08EmergentFilterSharedVisibility: %+v", fq0)
	}

	// 2) Full HTTP proxy check: GET scrubbing + POST fade_shared_idiom validation & forwarding
	type capturedPost struct {
		path    string
		payload map[string]any
	}
	var (
		mu              sync.Mutex
		posts           []capturedPost
		sawSecretHeader bool
		sawBadCSRF      bool
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, hk := range []string{"X-Phone-Capability", "X-Chiyo-Capability", "X-Phone-Actor", "Authorization"} {
			if r.Header.Get(hk) != "" {
				mu.Lock()
				sawSecretHeader = true
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-w35-echo"}`))
			return
		}
		if r.URL.Path == "/api/phone/v08/emergent-echoes" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"future_self_questions": []any{
						map[string]any{
							"question_id":       "fq_pub_1",
							"question_cn":       "等到冬天再看这页素描会想到什么",
							"visibility":        "shared",
							"anchor_kind":       "work",
							"anchor_ref":        "work_sketch_07",
							"anchor_version_id": "ver_03",
							"attached_side":     "work_back_face",
							"has_red_dot":       true,
						},
						map[string]any{
							"question_id": "fq_priv_1",
							"question_cn": "LEAK_PRIVATE_FQ",
							"visibility":  "private",
							"anchor_kind": "work",
							"anchor_ref":  "work_sketch_07",
						},
					},
					"private_count":  5,
					"hidden_count":   3,
					"unshared_count": 2,
				},
			})
			return
		}
		if r.URL.Path == "/api/phone/v08/emergent-echoes" && r.Method == http.MethodPost {
			if r.Header.Get("X-CSRF-Token") == "" || r.Header.Get("Origin") == "" {
				mu.Lock()
				sawBadCSRF = true
				mu.Unlock()
			}
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			posts = append(posts, capturedPost{path: r.URL.Path, payload: m})
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v08/emergent-echoes"

	// GET check
	codeG, rawG, docG := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
	if codeG != http.StatusOK || docG["ok"] != true {
		t.Fatalf("GET emergent-echoes failed: %d %s", codeG, rawG)
	}
	for _, leak := range []string{"LEAK_PRIVATE_FQ", "private_count", "hidden_count", "unshared_count"} {
		if strings.Contains(rawG, leak) {
			t.Fatalf("GET emergent-echoes leaked %q: %s", leak, rawG)
		}
	}
	dataG, _ := docG["data"].(map[string]any)
	fqs, _ := dataG["future_self_questions"].([]any)
	if len(fqs) != 1 {
		t.Fatalf("expected 1 shared future_self_question via HTTP GET, got %+v", fqs)
	}
	fqHTTP, _ := fqs[0].(map[string]any)
	if fqHTTP["anchor_kind"] != "work" || fqHTTP["anchor_ref"] != "work_sketch_07" ||
		fqHTTP["anchor_version_id"] != "ver_03" || fqHTTP["attached_side"] != "work_back_face" ||
		fqHTTP["has_red_dot"] != false {
		t.Fatalf("unexpected scrubbed future_self_question: %+v", fqHTTP)
	}

	// POST fade_shared_idiom rejections (0 upstream calls)
	overLongID := strings.Repeat("i", 97)
	for _, bad := range []string{
		`{"action":"fade_shared_idiom","idiom_id":""}`,
		`{"action":"fade_shared_idiom","idiom_id":"   "}`,
		`{"action":"fade_shared_idiom","idiom_id":"` + overLongID + `"}`,
		`{"action":"fade_shared_idiom","idiom_id":"idiom_1","uid":"forged"}`,
		`{"action":"fade_shared_idiom","idiom_id":"idiom_1","actor_side":"subject"}`,
	} {
		cBad, rBad, dBad := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, bad)
		if cBad != http.StatusBadRequest || dBad["ok"] != false {
			t.Fatalf("invalid fade_shared_idiom %s expected 400 ok:false, got %d %s", bad, cBad, rBad)
		}
	}
	mu.Lock()
	if len(posts) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 upstream posts on invalid fade_shared_idiom, got %d", len(posts))
	}
	mu.Unlock()

	// POST fade_shared_idiom valid clean forwarding
	validFade := `{"action":"fade_shared_idiom","idiom_id":"  idiom_harbor_01  ","operation_key":"forged_op","extra_drop":"nope","intent_fingerprint":"fp_fade_1"}`
	cOK, rOK, dOK := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, validFade)
	if cOK != http.StatusOK || dOK["ok"] != true {
		t.Fatalf("valid fade_shared_idiom expected 200 ok:true, got %d %s", cOK, rOK)
	}
	mu.Lock()
	gotPosts := append([]capturedPost(nil), posts...)
	secretHdr := sawSecretHeader
	badCSRF := sawBadCSRF
	mu.Unlock()
	if secretHdr || badCSRF {
		t.Fatalf("header hygiene failed: secretHdr=%v badCSRF=%v", secretHdr, badCSRF)
	}
	if len(gotPosts) != 1 || gotPosts[0].path != "/api/phone/v08/emergent-echoes" {
		t.Fatalf("unexpected fade upstream posts: %+v", gotPosts)
	}
	p0 := gotPosts[0].payload
	if p0["action"] != "fade_shared_idiom" || p0["idiom_id"] != "idiom_harbor_01" || p0["intent_fingerprint"] != "fp_fade_1" {
		t.Fatalf("unexpected clean fade payload: %+v", p0)
	}
	if opKey, _ := p0["operation_key"].(string); !strings.HasPrefix(opKey, "desk-echo-") || opKey == "forged_op" {
		t.Fatalf("unexpected minted operation_key: %+v", p0["operation_key"])
	}
	if _, leaked := p0["extra_drop"]; leaked || len(p0) != 4 {
		t.Fatalf("expected strictly 4 clean keys in fade payload, got %+v", p0)
	}
}

func TestV09Wave35ProxyElasticPlayNotebookAndWorkNoteScope(t *testing.T) {
	var (
		mu          sync.Mutex
		posts       []map[string]any
		forceUp409  bool
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-w35-elastic"}`))
			return
		}
		if r.URL.Path == "/api/phone/v04/elastic-play" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"shared_notebook": map[string]any{
						"due_date":     "2026-12-01",
						"waiting_days": 9,
						"overdue_days": 3,
						"entries": []any{
							map[string]any{
								"entry_id":          "nb_1",
								"text":              "傍晚听见堤岸风铃响了两声",
								"sketch_ref":        "sketch_bell_01",
								"sketch_caption_cn": "窗台风铃小速写",
								"due_date":          "2026-12-02",
								"waiting_days":      4,
								"overdue_days":      1,
							},
						},
					},
				},
			})
			return
		}
		if r.URL.Path == "/api/phone/v04/elastic-play" && r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			posts = append(posts, m)
			send409 := forceUp409
			mu.Unlock()
			if send409 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":          false,
					"reason_code": "PRIVATE_STORY_SCOPE_PROTECTED",
					"detail":      "个人故事、私密日记与日常闲聊保留原本笔法，不接受外部规矩改写",
				})
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	const route = "/api/v07/v04-elastic-play"

	// 1) GET strips due_date / waiting_days / overdue_days from shared_notebook while preserving sketch fields
	cG, rawG, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, route, "")
	if cG != http.StatusOK {
		t.Fatalf("GET v04-elastic-play failed: %d %s", cG, rawG)
	}
	for _, banned := range []string{"due_date", "waiting_days", "overdue_days"} {
		if strings.Contains(rawG, banned) {
			t.Fatalf("GET v04-elastic-play leaked %q: %s", banned, rawG)
		}
	}
	if !strings.Contains(rawG, "sketch_bell_01") || !strings.Contains(rawG, "窗台风铃小速写") {
		t.Fatalf("GET v04-elastic-play lost sketch fields: %s", rawG)
	}

	// 2) append_shared_notebook passes cleaned sketch_ref (<=96) & sketch_caption_cn (<=80), strips deadline fields
	longRef := strings.Repeat("s", 110)
	longCap := strings.Repeat("画", 95)
	nbBody := `{"op":"append_shared_notebook","text":"海堤旁捡到一枚白贝壳","sketch_ref":"` + longRef + `","sketch_caption_cn":"` + longCap + `","due_date":"2026-12-01","waiting_days":7,"overdue_days":2}`
	cNB, rNB, dNB := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, nbBody)
	if cNB != http.StatusOK || dNB["ok"] != true {
		t.Fatalf("append_shared_notebook failed: %d %s", cNB, rNB)
	}
	mu.Lock()
	if len(posts) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 upstream post for append_shared_notebook, got %d", len(posts))
	}
	nbPost := posts[0]
	mu.Unlock()
	if sr, _ := nbPost["sketch_ref"].(string); len([]rune(sr)) != 96 {
		t.Fatalf("expected sketch_ref truncated to 96 runes, got len=%d (%q)", len([]rune(sr)), sr)
	}
	if sc, _ := nbPost["sketch_caption_cn"].(string); len([]rune(sc)) != 80 {
		t.Fatalf("expected sketch_caption_cn truncated to 80 runes, got len=%d (%q)", len([]rune(sc)), sc)
	}
	for _, stripped := range []string{"due_date", "waiting_days", "overdue_days"} {
		if _, found := nbPost[stripped]; found {
			t.Fatalf("append_shared_notebook must strip %q, got %+v", stripped, nbPost)
		}
	}

	// 3) teach_scoped_preference allows work_note
	workNoteBody := `{"op":"teach_scoped_preference","scope":"work_note","instruction":"整理会议纪要时先列三条行动项"}`
	cWN, rWN, dWN := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, workNoteBody)
	if cWN != http.StatusOK || dWN["ok"] != true {
		t.Fatalf("teach_scoped_preference(work_note) failed: %d %s", cWN, rWN)
	}
	mu.Lock()
	wnPost := posts[len(posts)-1]
	countAfterWN := len(posts)
	mu.Unlock()
	if wnPost["action"] != "teach_scoped_preference" || wnPost["scope"] != "work_note" {
		t.Fatalf("unexpected work_note upstream payload: %+v", wnPost)
	}

	// 4) Direct protected private scopes return 409 PRIVATE_STORY_SCOPE_PROTECTED without hitting upstream
	for _, protScope := range []string{"private_story", "casual_chat", "diary"} {
		body := `{"op":"teach_scoped_preference","scope":"` + protScope + `","instruction":"改成公文体"}`
		cP, rP, dP := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, body)
		if cP != http.StatusConflict || dP["ok"] != false || dP["reason_code"] != "PRIVATE_STORY_SCOPE_PROTECTED" {
			t.Fatalf("protected scope %q expected 409 PRIVATE_STORY_SCOPE_PROTECTED, got %d %s", protScope, cP, rP)
		}
		if rsn, _ := dP["reason"].(string); !strings.Contains(rsn, "保留原本笔法") {
			t.Fatalf("protected scope %q expected gentle Chinese reason, got %s", protScope, rP)
		}
	}
	mu.Lock()
	if len(posts) != countAfterWN {
		mu.Unlock()
		t.Fatalf("protected direct scopes must not hit upstream")
	}
	forceUp409 = true
	mu.Unlock()

	// 5) Upstream 409 PRIVATE_STORY_SCOPE_PROTECTED passes through cleanly as 409 (never 500)
	cUp409, rUp409, dUp409 := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, route, workNoteBody)
	if cUp409 != http.StatusConflict || dUp409["ok"] != false || dUp409["reason_code"] != "PRIVATE_STORY_SCOPE_PROTECTED" {
		t.Fatalf("upstream 409 expected clean 409 pass-through, got %d %s", cUp409, rUp409)
	}
	if rsn, _ := dUp409["reason"].(string); !strings.Contains(rsn, "不接受外部规矩改写") {
		t.Fatalf("upstream 409 missing gentle Chinese explanation: %s", rUp409)
	}
}

func TestV09Wave35ProxySomaticCupOccupiedAndStagingTray(t *testing.T) {
	var (
		mu             sync.Mutex
		lastCareBody   map[string]any
		cupHasBrush    = true
	)
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-w35-cup"}`))
			return
		}
		if r.URL.Path == "/api/phone/body/care-offering" && r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			lastCareBody = m
			occupied := cupHasBrush
			mu.Unlock()
			spare, _ := m["use_spare_cup"].(bool)
			if occupied && !spare {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":             false,
					"reason_code":    "CUP_OCCUPIED_BY_STATIONERY",
					"remedy_hint_cn": "粗陶马克杯里还插着笔，先把笔拿出来，或者换备用空杯倒水吧",
				})
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"status":"applied","data":{"drink":{"state":"available","kind":"warm_water"}}}`))
			return
		}
		if r.URL.Path == "/api/phone/stance/containment" && r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"ok":false,"reason_code":"CONTAINER_FULL"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) Normal drink offer triggers 409 CUP_OCCUPIED_BY_STATIONERY pass-through with strictly 5 upstream keys
	c409, r409, d409 := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/somatic-comfort", `{"op":"offer","slot":"drink","kind":"warm_water","position":"hand_side"}`)
	if c409 != http.StatusConflict || d409["ok"] != false || d409["reason_code"] != "CUP_OCCUPIED_BY_STATIONERY" {
		t.Fatalf("expected 409 CUP_OCCUPIED_BY_STATIONERY, got %d %s", c409, r409)
	}
	if hint, _ := d409["remedy_hint_cn"].(string); !strings.Contains(hint, "插着笔") {
		t.Fatalf("expected gentle cup remedy_hint_cn, got %s", r409)
	}
	mu.Lock()
	if len(lastCareBody) != 5 {
		mu.Unlock()
		t.Fatalf("normal offer must keep strictly 5 keys, got %+v", lastCareBody)
	}
	mu.Unlock()

	// 2) Retry with use_spare_cup:true forwards cleanly and succeeds
	cSpare, rSpare, dSpare := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/somatic-comfort", `{"op":"offer","slot":"drink","kind":"warm_water","position":"hand_side","use_spare_cup":true}`)
	if cSpare != http.StatusOK || dSpare["ok"] != true {
		t.Fatalf("spare cup offer expected 200 ok:true, got %d %s", cSpare, rSpare)
	}
	mu.Lock()
	if lastCareBody["use_spare_cup"] != true {
		mu.Unlock()
		t.Fatalf("expected use_spare_cup=true forwarded upstream, got %+v", lastCareBody)
	}
	mu.Unlock()

	// 3) stance-containment CONTAINER_FULL on desk_staging_tray preserves reason_code + friendly tray copy
	cTray, rTray, dTray := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost,
		"/api/v07/stance-containment", `{"op":"partner_place_in_container","container_id":"desk_staging_tray","title":"橡皮","subject_witnessed":true}`)
	if cTray != http.StatusOK || dTray["ok"] != false || dTray["reason_code"] != "CONTAINER_FULL" {
		t.Fatalf("expected CONTAINER_FULL reason_code, got %d %s", cTray, rTray)
	}
	if rsn, _ := dTray["reason"].(string); rsn != "桌角四格暂放盘已经放满 4 件小物，挪开一件就能顺手搁下" {
		t.Fatalf("unexpected desk_staging_tray full message: %q", rsn)
	}
}

func TestV09Wave35ProxyRoomStageAndTalkWorkbenchBehavior(t *testing.T) {
	nodeBin := v09Wave35FindNode()
	if nodeBin == "" {
		t.Fatalf("node executable not found for Wave 35 JS behavioral tests")
	}

	harness := `
const assert = require("assert");
const fs = require("fs");
const vm = require("vm");

function makeEl(id, tag) {
  const classes = new Set();
  const attrs = {};
  const listeners = {};
  const el = {
    id: id || "",
    tagName: (tag || "DIV").toUpperCase(),
    innerHTML: "",
    textContent: "",
    value: "",
    hidden: false,
    disabled: false,
    open: false,
    dataset: {},
    style: {},
    children: [],
    parentNode: null,
    nextSibling: null,
    firstChild: null,
    className: "",
    classList: {
      add: c => classes.add(c),
      remove: c => classes.delete(c),
      contains: c => classes.has(c),
      toggle: (c, on) => {
        if (on === undefined) classes.has(c) ? classes.delete(c) : classes.add(c);
        else if (on) classes.add(c);
        else classes.delete(c);
      }
    },
    setAttribute: (k, v) => { attrs[k] = String(v); },
    getAttribute: k => attrs[k] || "",
    removeAttribute: k => { delete attrs[k]; if (k === "id") el.id = ""; },
    addEventListener: (ev, fn) => { (listeners[ev] = listeners[ev] || []).push(fn); },
    dispatchClick: async () => {
      for (const fn of (listeners.click || [])) await fn({ target: el, preventDefault() {} });
    },
    appendChild: child => {
      child.parentNode = el;
      el.children.push(child);
      if (!el.firstChild) el.firstChild = child;
      return child;
    },
    insertBefore: (child, ref) => {
      child.parentNode = el;
      const idx = el.children.indexOf(ref);
      if (idx >= 0) el.children.splice(idx, 0, child);
      else el.children.push(child);
      el.firstChild = el.children[0] || null;
      return child;
    },
    querySelector: sel => {
      if (el._subButtons && el._subButtons[sel]) return el._subButtons[sel];
      return null;
    },
    querySelectorAll: () => [],
    closest: () => null,
    focus: () => {},
    scrollIntoView: () => {},
    getBoundingClientRect: () => ({ width: 800, height: 420 })
  };
  return el;
}

async function testRoomStage() {
  const code = fs.readFileSync("web/js/room-stage.js", "utf8");
  const rootParent = makeEl("v09RoomRoot", "DIV");
  const stripEl = makeEl("v09Room03Strip", "DIV");
  const deskCard = makeEl("v09DeskContainersCard", "DETAILS");
  const deskBody = makeEl("v09DeskContainersBody", "DIV");
  const deskMeta = makeEl("v09DeskContainersMeta", "SPAN");
  rootParent.appendChild(stripEl);
  rootParent.appendChild(deskCard);

  const createdById = {};
  const els = {
    v09Room03Strip: stripEl,
    v09DeskContainersCard: deskCard,
    v09DeskContainersBody: deskBody,
    v09DeskContainersMeta: deskMeta
  };

  // Wire synthetic sub-buttons on created guide & strip elements
  const origMakeEl = makeEl;
  function makeSmartEl(id, tag) {
    const e = origMakeEl(id, tag);
    let htmlVal = "";
    Object.defineProperty(e, "innerHTML", {
      get() { return htmlVal; },
      set(v) {
        htmlVal = String(v || "");
        e._subButtons = {};
        if (htmlVal.includes('id="btnV09Room03WarmWater"')) {
          const wb = origMakeEl("btnV09Room03WarmWater", "BUTTON");
          els.btnV09Room03WarmWater = wb;
        }
        if (htmlVal.includes('data-v09-cup-act="spare-cup"')) {
          e._subButtons['[data-v09-cup-act="spare-cup"]'] = origMakeEl("spareBtn", "BUTTON");
          e._subButtons['[data-v09-cup-act="goto-desk"]'] = origMakeEl("deskBtn", "BUTTON");
          e._subButtons['[data-v09-cup-act="dismiss"]'] = origMakeEl("dismissBtn", "BUTTON");
        }
      }
    });
    return e;
  }

  els.v09Room03StripInner = makeSmartEl("v09Room03StripInner", "DIV");

  const toasts = [];
  const posts = [];
  let cupOccupiedMode = true;

  const containmentPayload = {
    ok: true,
    data: {
      containers: [
        {
          container_id: "desk_staging_tray",
          label: "桌角四格暂放盘",
          place_id: "study_desk",
          open_state: "open_top",
          capacity: 4,
          occupied_slots: 2,
          drinkware: false,
          items: [
            { item_id: "it_1", label: "圆规" },
            { item_id: "it_2", label: "草稿夹" }
          ]
        },
        {
          container_id: "ceramic_mug",
          label: "粗陶马克杯",
          place_id: "study_desk",
          open_state: "open_top",
          capacity: 3,
          drinkware: true,
          occupied_for_drink: true,
          items: [
            { item_id: "it_brush", label: "狼毫画笔", item_class: "writing_tool" }
          ]
        },
        {
          container_id: "glass_cup_alt",
          label: "透明玻璃杯",
          place_id: "study_desk",
          open_state: "open_top",
          capacity: 2,
          drinkware: true,
          items: [
            { item_id: "it_pencil", label: "铅笔", item_class: "stationery" }
          ]
        },
        {
          container_id: "spare_empty_cup",
          label: "备用素白空杯",
          place_id: "kitchen_counter",
          open_state: "open_top",
          capacity: 1,
          drinkware: true,
          occupied_for_drink: false,
          items: []
        }
      ],
      items: []
    }
  };

  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    setInterval: () => 1,
    clearInterval: () => {},
    requestAnimationFrame: fn => { fn(); return 1; },
    cancelAnimationFrame: () => {},
    Date,
    Number,
    String,
    Array,
    Object,
    Promise,
    Math,
    innerWidth: 1200,
    innerHeight: 800,
    localStorage: { getItem: () => null, setItem: () => {} },
    CustomEvent: function (name, opts) { this.type = name; this.detail = opts && opts.detail; },
    $: id => els[id] || createdById[id] || null,
    showToast: (msg, kind) => { toasts.push({ msg, kind: kind || "" }); },
    jget: async url => {
      if (url === "/api/v07/stance-containment") return containmentPayload;
      if (url === "/api/v07/v03-embodied-social") return { ok: true, data: {} };
      if (url === "/api/v07/somatic-comfort") return { ok: true, care: {}, somatic: {} };
      if (url === "/api/v07/desk") return { ok: true, desk: {} };
      if (url === "/api/v07/home-hearth") return { ok: true };
      if (url === "/api/v08/v03-encounters") return { ok: true, data: {} };
      return { ok: true, stage: { online: true, location: {}, lighting: {}, weather: {}, hotspots: {}, surfaces: {} } };
    },
    jpost: async (url, body) => {
      posts.push({ url, body });
      if (url === "/api/v07/somatic-comfort" && body && body.op === "offer" && body.slot === "drink") {
        if (cupOccupiedMode && !body.use_spare_cup) {
          const err = new Error("HTTP 409: CUP_OCCUPIED_BY_STATIONERY");
          err.http_status = 409;
          err.reason_code = "CUP_OCCUPIED_BY_STATIONERY";
          err.payload = {
            ok: false,
            reason_code: "CUP_OCCUPIED_BY_STATIONERY",
            remedy_hint_cn: "这只水杯里正插着画笔，先把笔取出来，或者换只空杯再倒水吧"
          };
          throw err;
        }
        return { ok: true, status: "applied" };
      }
      return { ok: true };
    },
    document: {
      readyState: "loading",
      hidden: false,
      body: makeEl("body", "BODY"),
      documentElement: makeEl("html", "HTML"),
      addEventListener: () => {},
      dispatchEvent: () => {},
      querySelector: () => null,
      querySelectorAll: () => [],
      createElement: tag => {
        const el = makeSmartEl("", tag);
        let _id = "";
        Object.defineProperty(el, "id", {
          get() { return _id; },
          set(v) { _id = String(v || ""); if (_id) createdById[_id] = el; }
        });
        return el;
      }
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.window.addEventListener = () => {};

  let domReadyCb = null;
  sandbox.document.addEventListener = (ev, fn) => { if (ev === "DOMContentLoaded") domReadyCb = fn; };
  vm.runInNewContext(code, sandbox);

  // 1. v09ContainmentReasonCN mappings
  assert.strictEqual(
    sandbox.v09ContainmentReasonCN("CUP_OCCUPIED_BY_STATIONERY"),
    "这只水杯里正插着画笔，先把笔取出来，或者换只空杯再倒水吧"
  );
  assert.strictEqual(
    sandbox.v09ContainmentReasonCN("CONTAINER_FULL", "desk_staging_tray"),
    "桌角四格暂放盘已经放满 4 件小物，挪开一件就能顺手搁下"
  );
  assert.strictEqual(
    sandbox.v09ContainmentReasonCN("CONTAINER_FULL", "pen_holder"),
    "这只收纳已经放满了"
  );

  // 2. renderV09DeskContainersCard rendering
  await sandbox.v09LoadLivingPanels(true);
  const deskHtml = deskBody.innerHTML;
  assert.ok(deskHtml.includes("暂放 2/4 格 · 不算乱"), "missing desk_staging_tray matte tag: " + deskHtml);
  const occupiedCount = deskHtml.split("正插着笔 · 不可直接倒水").length - 1;
  assert.strictEqual(occupiedCount, 2, "expected occupied capsule on ceramic_mug & glass_cup_alt only, got " + occupiedCount);
  assert.ok(!/transform\s*:/i.test(deskHtml), "desk containers card must have zero static transform CSS");

  // Verify empty spare cup did NOT get the occupied capsule
  const spareIdx = deskHtml.indexOf('data-cid="spare_empty_cup"');
  assert.ok(spareIdx >= 0, "spare_empty_cup should render");
  assert.ok(!deskHtml.slice(spareIdx).includes("正插着笔 · 不可直接倒水"), "empty drinkware cup must not show occupied badge");

  // 3. 409 CUP_OCCUPIED_BY_STATIONERY on warm water button -> toast + matte guide + spare cup retry
  if (domReadyCb) domReadyCb();
  await new Promise(r => setTimeout(r, 30));
  assert.ok(els.btnV09Room03WarmWater, "expected btnV09Room03WarmWater to be rendered in room strip");
  await els.btnV09Room03WarmWater.dispatchClick();
  await new Promise(r => setTimeout(r, 20));

  assert.ok(toasts.some(t => t.msg.includes("正插着画笔")), "expected gentle toast on 409 CUP_OCCUPIED_BY_STATIONERY");
  const guide = createdById.v09CupOccupiedGuide;
  assert.ok(guide && !guide.hidden, "expected visible #v09CupOccupiedGuide on 409 conflict");
  assert.ok(guide.innerHTML.includes("换备用空杯倒水") && guide.innerHTML.includes("去书桌腾笔"), "guide missing spare-cup or goto-desk actions");
  assert.ok(!/transform\s*:/i.test(guide.innerHTML) && !guide.style.transform, "cup occupied guide must have zero static transform");

  // Test goto-desk button opens #v09DeskContainersCard
  await guide.querySelector('[data-v09-cup-act="goto-desk"]').dispatchClick();
  assert.strictEqual(deskCard.open, true, "goto-desk button must open #v09DeskContainersCard");

  // Re-trigger conflict and click spare-cup button -> retries with use_spare_cup:true and succeeds
  await els.btnV09Room03WarmWater.dispatchClick();
  await new Promise(r => setTimeout(r, 20));
  assert.strictEqual(guide.hidden, false, "guide should reappear on second conflict");
  await guide.querySelector('[data-v09-cup-act="spare-cup"]').dispatchClick();
  await new Promise(r => setTimeout(r, 20));
  assert.ok(
    posts.some(p => p.url === "/api/v07/somatic-comfort" && p.body && p.body.use_spare_cup === true),
    "clicking spare cup button must POST use_spare_cup:true"
  );
  assert.strictEqual(guide.hidden, true, "guide should hide after spare cup succeeds");
}

async function testTalkWorkbench() {
  const code = fs.readFileSync("web/js/talk-workbench.js", "utf8");
  const bodyHost = makeEl("v05TalkBody", "DIV");
  const pill = makeEl("v05ContextPill", "DIV");
  const msgList = makeEl("v05TalkMsgList", "DIV");
  const input = makeEl("v05TalkInput", "INPUT");
  const sendBtn = makeEl("v05TalkSend", "BUTTON");
  const stopBtn = makeEl("v05TalkStop", "BUTTON");
  const panel = makeEl("v05TalkWorkbench", "SECTION");
  bodyHost.appendChild(pill);
  bodyHost.appendChild(msgList);

  const createdById = {};
  const els = {
    v05ContextPill: pill,
    v05ContextTitle: makeEl("v05ContextTitle", "STRONG"),
    v05ContextDesc: makeEl("v05ContextDesc", "DIV"),
    v05TalkHeaderTitle: makeEl("v05TalkHeaderTitle", "SPAN"),
    v05TalkMsgList: msgList,
    v05TalkInput: input,
    v05TalkSend: sendBtn,
    v05TalkStop: stopBtn,
    v05TalkWorkbench: panel,
    v05IdiomBar: makeEl("v05IdiomBar", "DIV")
  };

  let nextStreamBehavior = "error_429";
  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    setInterval: () => 1,
    clearInterval: () => {},
    requestAnimationFrame: fn => { fn(); return 1; },
    cancelAnimationFrame: () => {},
    Date,
    Number,
    String,
    Array,
    Object,
    Promise,
    $: id => els[id] || createdById[id] || null,
    jget: async () => ({ ok: true, messages: [], data: {} }),
    jpost: async () => ({ ok: true }),
    streamTalkTurn: async (_text, cbs) => {
      if (nextStreamBehavior === "error_429") {
        cbs.onError("HTTP 429 rate_limit exceeded", "");
      } else if (nextStreamBehavior === "error_xss") {
        cbs.onError("<script>alert(1)</script> run.failed", "");
      } else {
        cbs.onDone("已经恢复连接");
      }
    },
    document: {
      readyState: "complete",
      addEventListener: () => {},
      dispatchEvent: () => {},
      querySelector: () => null,
      querySelectorAll: () => [],
      createElement: tag => {
        const el = makeEl("", tag);
        let _id = "";
        Object.defineProperty(el, "id", {
          get() { return _id; },
          set(v) { _id = String(v || ""); if (_id) createdById[_id] = el; }
        });
        return el;
      }
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.window.addEventListener = () => {};

  vm.runInNewContext(code, sandbox);

  const fn = sandbox.formatHonestTransportNotice;
  assert.strictEqual(typeof fn, "function", "formatHonestTransportNotice must be exported");

  const expectedText = "外接模型响应超时或暂歇，已停在本地安静兜底，并非 TA 冷淡或闹脾气";
  const cases = [
    ["HTTP 429 Too Many Requests", "rate_limited"],
    ["request timeout after 30s", "timeout"],
    ["TypeError: Failed to fetch", "offline"],
    ["连接提前结束", "offline"],
    ["run.failed: upstream error", "run_failed"]
  ];
  for (const [raw, wantKind] of cases) {
    const out = fn(raw);
    assert.strictEqual(out.kind, wantKind, "wrong kind for " + raw + ": " + out.kind);
    assert.strictEqual(out.text_cn, expectedText, "wrong calm copy for " + raw);
    assert.strictEqual(String(out), expectedText, "toString should return calm copy");
  }

  // Trigger send -> 429 onError -> renders matte banner before v05ContextPill
  input.value = "帮我看一眼日志";
  await sendBtn.dispatchClick();
  await new Promise(r => setTimeout(r, 15));

  const bar = createdById.v05TransportNoticeBar;
  assert.ok(bar && !bar.hidden, "expected visible #v05TransportNoticeBar at top of workbench");
  assert.strictEqual(bodyHost.children[0], bar, "banner must render at top of workbench body before context pill");
  assert.strictEqual(bar.dataset.transportKind, "rate_limited");
  assert.ok(bar.innerHTML.includes(expectedText), "banner missing calm transport notice text");
  assert.ok(!/transform\s*:/i.test(bar.innerHTML) && !bar.style.transform, "banner must have zero static transform");

  // XSS input must never inject raw script tags
  nextStreamBehavior = "error_xss";
  input.value = "再试一次";
  await sendBtn.dispatchClick();
  await new Promise(r => setTimeout(r, 15));
  assert.ok(!bar.innerHTML.includes("<script>"), "transport banner must escape HTML");

  // Subsequent success clears the banner
  nextStreamBehavior = "ok";
  input.value = "连上了吗";
  await sendBtn.dispatchClick();
  await new Promise(r => setTimeout(r, 15));
  assert.strictEqual(bar.hidden, true, "banner must clear after a successful reply");
}

(async () => {
  await testRoomStage();
  await testTalkWorkbench();
})().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	cmd := exec.Command(nodeBin, "-e", harness)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Wave 35 JS Node VM harness failed: %v\n%s", err, string(out))
	}
}

func TestV09Wave35ProxyHygieneAndSyntax(t *testing.T) {
	owned := []string{
		"v08_emergent_echoes.go",
		"v07_extra.go",
		"web/js/room-stage.js",
		"web/js/talk-workbench.js",
		"v09_wave35_proxy_and_stage_test.go",
	}
	for _, p := range owned {
		_ = v09Wave35ReadCleanUTF8LF(t, p)
	}

	femalePron := string(rune(0x5979))
	malePron := string(rune(0x4ED6))
	legacyName := string([]rune{0x5343, 0x4EE3})

	strictClean := []string{
		"web/js/room-stage.js",
		"web/js/talk-workbench.js",
		"v09_wave35_proxy_and_stage_test.go",
	}
	for _, p := range strictClean {
		txt := v09Wave35ReadCleanUTF8LF(t, p)
		for idx, r := range txt {
			if unicode.Is(unicode.So, r) ||
				(r >= 0x1F000 && r <= 0x1FAFF) ||
				(r >= 0x2600 && r <= 0x27BF) ||
				(r >= 0xFE00 && r <= 0xFE0F) {
				ln := 1 + strings.Count(txt[:idx], "\n")
				t.Fatalf("%s contains disallowed unicode.So/emoji rune U+%04X at line %d", p, r, ln)
			}
		}
		for _, banned := range []string{femalePron, malePron, legacyName} {
			if strings.Contains(txt, banned) {
				t.Fatalf("%s must not contain hardcoded pronoun/name %q", p, banned)
			}
		}
	}

	nodeBin := v09Wave35FindNode()
	if nodeBin == "" {
		t.Fatalf("node executable not found for syntax check")
	}
	for _, jsPath := range []string{"web/js/room-stage.js", "web/js/talk-workbench.js"} {
		out, err := exec.Command(nodeBin, "--check", jsPath).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check %s failed: %v\n%s", jsPath, err, string(out))
		}
	}
}
