package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func v09Wave29FindNode() string {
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

func v09Wave29ReadCleanUTF8LF(t *testing.T, path string) string {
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

func TestV09Wave29DrawerJumpFoldsAndRoomDetailsLabel(t *testing.T) {
	roomJS := v09Wave29ReadCleanUTF8LF(t, "web/js/room-stage.js")
	indexHTML := v09Wave29ReadCleanUTF8LF(t, "web/index.html")

	// 1. applyHomeMode keeps "屋里细节" in stage mode rather than reverting to "经典列表"
	applyIdx := strings.Index(roomJS, "function applyHomeMode(")
	if applyIdx < 0 {
		t.Fatalf("room-stage.js missing applyHomeMode")
	}
	applyEnd := strings.Index(roomJS[applyIdx:], "window.v05ApplyHomeMode")
	if applyEnd < 0 {
		t.Fatalf("could not delimit applyHomeMode")
	}
	applyBody := roomJS[applyIdx : applyIdx+applyEnd]
	if !strings.Contains(applyBody, `next === "stage" ? "屋里细节" : "房间画布"`) {
		t.Fatalf("applyHomeMode must keep 屋里细节 when next === stage, got:\n%s", applyBody)
	}
	if strings.Contains(applyBody, "经典列表") {
		t.Fatalf("applyHomeMode must not revert button label to 经典列表")
	}

	// 2. v05OpenMappedDrawer closes #v05PocketPhoneModal and opens ancestor <details> folds
	openIdx := strings.Index(roomJS, "window.v05OpenMappedDrawer = function")
	if openIdx < 0 {
		t.Fatalf("room-stage.js missing window.v05OpenMappedDrawer")
	}
	openEnd := strings.Index(roomJS[openIdx:], "function updateAudioFilter(")
	if openEnd < 0 {
		t.Fatalf("could not delimit v05OpenMappedDrawer")
	}
	openBody := roomJS[openIdx : openIdx+openEnd]
	for _, want := range []string{
		`"v05PocketPhoneModal"`,
		`"btnV05ClosePhone"`,
		`phoneModal.classList.remove("open")`,
		`p.tagName === "DETAILS"`,
		`p.open = true`,
	} {
		if !strings.Contains(openBody, want) {
			t.Fatalf("v05OpenMappedDrawer missing required fold/modal navigation hook %q", want)
		}
	}

	// 3. applyHerCategoryFilter opens matching corner folds on non-featured filter clicks
	catIdx := strings.Index(indexHTML, "function applyHerCategoryFilter(")
	if catIdx < 0 {
		t.Fatalf("web/index.html missing applyHerCategoryFilter")
	}
	catEnd := strings.Index(indexHTML[catIdx:], "async function loadHerAutonomyQuickBar")
	if catEnd < 0 {
		t.Fatalf("could not delimit applyHerCategoryFilter")
	}
	catBody := indexHTML[catIdx : catIdx+catEnd]
	for _, want := range []string{
		`if(key !== 'featured')`,
		`'homeMoreCornersFold'`,
		`'homeAtelierCornersFold'`,
		`fold.open = true`,
		`window.setHerCategoryFilter = applyHerCategoryFilter`,
	} {
		if !strings.Contains(catBody, want) {
			t.Fatalf("applyHerCategoryFilter missing required fold-open hook %q", want)
		}
	}
}

func TestV09Wave29TopBarLLMStatusPropChipsAndFallbackClarity(t *testing.T) {
	dlJS := v09Wave29ReadCleanUTF8LF(t, "web/js/v09-daily-living.js")

	for _, want := range []string{
		"v09DlDirectorBar",
		"v09-dl-director-bar",
		"外接模型自主排程 · ",
		"本地规律轻兜底",
		"未配置外接模型",
		"前往模型设置",
		`data-dl-act="open_model_settings"`,
		`navGo("settings:model", "nav")`,
		`data-dl-prop-ref="`,
		`somatic: "homeSomaticDrawer"`,
		`kitchen: "homeV03EmbodiedDrawer"`,
		`neighborhood: "homeV04YardDrawer"`,
		`craft: "homeCurioTrioDrawer"`,
		`"#v09CardWorldShelf"`,
		`source === "llm"`,
		`source === "local_fallback"`,
		`data-dl-source="llm"`,
		`data-dl-source="local_fallback"`,
		`isCalmLlmFallbackResponse`,
		`status === 503`,
		`status === 429`,
		`.v09-dl-status.is-calm`,
	} {
		if !strings.Contains(dlJS, want) {
			t.Fatalf("web/js/v09-daily-living.js missing Wave 29 UX hook %q", want)
		}
	}

	// Top-bar director status must render above the collapsed <details class="v09-dl-fold">
	renderIdx := strings.Index(dlJS, "function render(skipCapture)")
	if renderIdx < 0 {
		t.Fatalf("missing render(skipCapture) in v09-daily-living.js")
	}
	renderBody := dlJS[renderIdx:]
	topBarPos := strings.Index(renderBody, "renderDirectorTopBar(doc, busy)")
	foldPos := strings.Index(renderBody, `<details class="v09-dl-fold"`)
	if topBarPos < 0 || foldPos < 0 || topBarPos > foldPos {
		t.Fatalf("renderDirectorTopBar must appear above <details class=\"v09-dl-fold\"> (topBar=%d fold=%d)", topBarPos, foldPos)
	}

	// Behavioral verification in Node (simulating DOM + fetch for top bar, prop chips, elastic badges, and 503/429 calm status)
	nodeBin := v09Wave29FindNode()
	if nodeBin == "" {
		t.Skip("node not available; skipping behavioral JS harness")
	}

	harness := `
const fs = require("fs");
const vm = require("vm");
const code = fs.readFileSync("web/js/v09-daily-living.js", "utf8");

let nextFetchResp = {
  status: 200,
  ok: true,
  body: {
    ok: true,
    state_exists: true,
    local_date: "2026-11-25",
    local_hhmm: "15:20",
    weekday_cn: "周三",
    current_activity: { kind: "focused_home", title_cn: "整理手边笔记", location_cn: "书桌", started_hm: "15:00", ends_hm: "16:00" },
    timeline_slots: [
      { slot_id: "s1", label_cn: "阳台吹风泡桂花茶", start_hhmm: "14:00", end_hhmm: "14:40", kind: "free_home", source: "llm", status: "done" },
      { slot_id: "s2", label_cn: "整理手边笔记", start_hhmm: "15:00", end_hhmm: "16:00", kind: "focused_home", source: "local_fallback", status: "active" }
    ],
    active_prop_affordances: [
      { prop_ref: "somatic:garment", summary_cn: "玄关挂着微潮外衣" },
      { prop_ref: "kitchen:dish", summary_cn: "厨房留着热汤" },
      { prop_ref: "world:commitment", summary_cn: "待办留意：旧书到店" }
    ],
    llm_control: { enabled: false, configured: false, model_available: "", calls_today: 0 }
  }
};

function makeEl(id, tag) {
  const listeners = {};
  const attrs = {};
  const classes = new Set();
  return {
    id: id || "",
    tagName: (tag || "DIV").toUpperCase(),
    innerHTML: "",
    textContent: "",
    hidden: false,
    open: false,
    offsetParent: {},
    style: {},
    classList: {
      add: (c) => classes.add(c),
      remove: (c) => classes.delete(c),
      contains: (c) => classes.has(c),
      toggle: (c, on) => { if (on === undefined) { classes.has(c) ? classes.delete(c) : classes.add(c); } else if (on) classes.add(c); else classes.delete(c); }
    },
    setAttribute: (k, v) => { attrs[k] = String(v); },
    getAttribute: (k) => attrs[k] || "",
    addEventListener: (ev, fn) => { (listeners[ev] = listeners[ev] || []).push(fn); },
    dispatch: (ev, payload) => { (listeners[ev] || []).forEach(fn => fn(payload)); },
    contains: () => false,
    querySelector: () => null,
    querySelectorAll: () => [],
    scrollIntoView: function () { this._scrolled = true; }
  };
}

const host = makeEl("v09DailyLivingStageHost", "DIV");
const statusEl = makeEl("v09DlStatus", "DIV");
const cornersBadge = makeEl("homeMoreCornersBadge", "SPAN");
const worldShelf = makeEl("v09CardWorldShelf", "ARTICLE");
const worldFold = makeEl("outerWorldFold", "DETAILS");
worldShelf.parentElement = worldFold;
const collapseBtn = makeEl("v09CollapseBtn", "BUTTON");
collapseBtn.setAttribute("aria-expanded", "false");
collapseBtn.click = function () { this._clicked = true; this.setAttribute("aria-expanded", "true"); };

host.querySelector = (sel) => {
  if (sel === ".v09-dl-fold:not(.is-mini)" || sel === ".v09-dl-fold.is-mini") return null;
  return null;
};

const els = {
  v09DailyLivingStageHost: host,
  v09DlStatus: statusEl,
  homeMoreCornersBadge: cornersBadge,
  v09CollapseBtn: collapseBtn,
  v09CardWorldShelf: worldShelf
};

const navCalls = [];
const openedDrawers = [];

const sandbox = {
  console,
  setTimeout,
  clearTimeout,
  setInterval: () => 1,
  clearInterval: () => {},
  CustomEvent: function (name, opts) { this.type = name; this.detail = opts && opts.detail; },
  document: {
    readyState: "complete",
    hidden: false,
    activeElement: null,
    head: { appendChild: () => {} },
    documentElement: { appendChild: () => {} },
    getElementById: (id) => els[id] || null,
    querySelector: (sel) => {
      if (sel === "#v09CardWorldShelf") return worldShelf;
      if (sel === 'meta[name="nyairo-csrf"]') return { getAttribute: () => "csrf-w29" };
      return null;
    },
    addEventListener: () => {},
    dispatchEvent: () => {},
    createElement: (tag) => makeEl("", tag)
  },
  navGo: (dest, src) => navCalls.push(dest + ":" + src),
  v05OpenMappedDrawer: (dr) => openedDrawers.push(dr),
  fetch: async (url, opts) => ({
    ok: nextFetchResp.ok,
    status: nextFetchResp.status,
    json: async () => JSON.parse(JSON.stringify(nextFetchResp.body))
  })
};
sandbox.window = sandbox;
sandbox.globalThis = sandbox;

vm.runInNewContext(code, sandbox);

(async () => {
  await new Promise(r => setTimeout(r, 30));
  if (!host.innerHTML.includes("未配置外接模型") || !host.innerHTML.includes("前往模型设置")) {
    throw new Error("expected unconfigured top-bar state and model settings button");
  }
  if (!host.innerHTML.includes('data-dl-source="llm"') || !host.innerHTML.includes('data-dl-source="local_fallback"')) {
    throw new Error("expected distinct llm and local_fallback badges on timeline");
  }

  // Click open_model_settings
  host.dispatch("click", {
    target: { closest: (sel) => sel === "[data-dl-act]" ? { getAttribute: (k) => k === "data-dl-act" ? "open_model_settings" : "" } : null }
  });
  if (navCalls[0] !== "settings:model:nav") {
    throw new Error("expected navGo settings:model, got " + JSON.stringify(navCalls));
  }

  // Click prop chips across prefixes
  for (const [ref, wantDrawer] of [
    ["somatic:garment", "homeSomaticDrawer"],
    ["kitchen:dish", "homeV03EmbodiedDrawer"],
    ["neighborhood:plant", "homeV04YardDrawer"],
    ["craft:work", "homeCurioTrioDrawer"]
  ]) {
    host.dispatch("click", {
      target: { closest: (sel) => sel === "[data-dl-prop-ref]" ? { getAttribute: () => ref } : null }
    });
    if (openedDrawers[openedDrawers.length - 1] !== wantDrawer) {
      throw new Error("prop " + ref + " mapped to " + openedDrawers[openedDrawers.length - 1] + ", want " + wantDrawer);
    }
  }
  host.dispatch("click", {
    target: { closest: (sel) => sel === "[data-dl-prop-ref]" ? { getAttribute: () => "world:commitment" } : null }
  });
  if (!collapseBtn._clicked || !worldFold.open || !worldShelf._scrolled) {
    throw new Error("world:* prop must expand collapsed strip/fold and scroll #v09CardWorldShelf");
  }

  // Configured + enabled top-bar state
  nextFetchResp = {
    status: 200,
    ok: true,
    body: Object.assign({}, nextFetchResp.body, {
      llm_control: { enabled: true, configured: true, model_available: "gpt-4o-mini", calls_today: 1 }
    })
  };
  host.dispatch("click", {
    target: { closest: (sel) => sel === "[data-dl-act]" ? { getAttribute: () => "toggle_llm_enabled" } : null }
  });
  await new Promise(r => setTimeout(r, 30));
  if (!host.innerHTML.includes("外接模型自主排程 · gpt-4o-mini")) {
    throw new Error("expected configured+enabled top-bar label with model name");
  }
  if (host.innerHTML.includes("前往模型设置")) {
    throw new Error("configured state must hide 前往模型设置 button");
  }

  // Manual replan 503 and 429 -> calm status (is-calm, not is-warn)
  for (const [httpCode, reasonCode] of [[503, "LLM_UNCONFIGURED"], [429, "LLM_COOLDOWN_ACTIVE"]]) {
    nextFetchResp = {
      status: httpCode,
      ok: false,
      body: { ok: false, reason_code: reasonCode }
    };
    host.dispatch("click", {
      target: { closest: (sel) => sel === "[data-dl-act]" ? { getAttribute: () => "llm_replan_now" } : null }
    });
    await new Promise(r => setTimeout(r, 30));
    if (!host.innerHTML.includes("v09-dl-status is-calm") || host.innerHTML.includes("v09-dl-status is-warn")) {
      throw new Error("expected calm status class for HTTP " + httpCode + ", got HTML snippet");
    }
  }
})().catch(e => { console.error(e); process.exit(1); });
`
	cmd := exec.Command(nodeBin, "-e", harness)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("v09-daily-living behavioral harness failed: %v\n%s", err, string(out))
	}
}

func TestV09Wave29AtomicIntimacyDeployerCheck(t *testing.T) {
	indexHTML := v09Wave29ReadCleanUTF8LF(t, "web/index.html")

	saveIdx := strings.Index(indexHTML, "if($('btnV03SaveIntimacyPrefs'))")
	if saveIdx < 0 {
		t.Fatalf("web/index.html missing #btnV03SaveIntimacyPrefs click handler")
	}
	saveBlock := indexHTML[saveIdx : saveIdx+4200]
	gatePos := strings.Index(saveBlock, `op: 'configure_adult_gate'`)
	bodyPos := strings.Index(saveBlock, `op: 'configure_body_profile'`)
	if gatePos < 0 || bodyPos < 0 {
		t.Fatalf("expected both configure_adult_gate and configure_body_profile in #btnV03SaveIntimacyPrefs handler")
	}
	if gatePos > bodyPos {
		t.Fatalf("configure_adult_gate (%d) must run BEFORE configure_body_profile (%d) so paired sessions fail atomically", gatePos, bodyPos)
	}

	// Verify Go gateway enforces requireLocalDeployer on configure_body_profile
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var mu sync.Mutex
	var upstreamOps []string

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf") {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_w29"})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/phone/intimacy/adult" {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			act, _ := b["action"].(string)
			mu.Lock()
			upstreamOps = append(upstreamOps, act)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied", "data": map[string]any{"action": act}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer phoneSrv.Close()

	cfg := defaultConfig()
	cfg.Profile = t.TempDir()
	cfg.DayRoot = t.TempDir()
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port

	d := NewDesktop(cfg, nil)
	addr, err := d.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = d.srv.Close() }()

	noRedirect := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	bootResp, err := noRedirect.Get(d.BootURL())
	if err != nil {
		t.Fatalf("GET BootURL: %v", err)
	}
	_ = bootResp.Body.Close()
	var localCookie *http.Cookie
	for _, ck := range bootResp.Cookies() {
		if ck.Name == "nyairo_session" {
			localCookie = ck
		}
	}
	if localCookie == nil {
		t.Fatalf("missing local nyairo_session cookie")
	}

	pairReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/v07/pair-access", strings.NewReader(`{"enable_tailscale":true}`))
	pairReq.Header.Set("Content-Type", "application/json")
	pairReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	pairReq.AddCookie(localCookie)
	pairResp, err := noRedirect.Do(pairReq)
	if err != nil {
		t.Fatalf("POST pair-access: %v", err)
	}
	var pairDoc map[string]any
	_ = json.NewDecoder(pairResp.Body).Decode(&pairDoc)
	_ = pairResp.Body.Close()
	pairURL, _ := pairDoc["local_pair_url"].(string)
	exchResp, err := noRedirect.Get(pairURL)
	if err != nil {
		t.Fatalf("GET pairURL: %v", err)
	}
	_ = exchResp.Body.Close()
	var pairedCookie *http.Cookie
	for _, ck := range exchResp.Cookies() {
		if ck.Name == "nyairo_session" {
			pairedCookie = ck
		}
	}
	if pairedCookie == nil {
		t.Fatalf("missing paired nyairo_session cookie")
	}

	// Paired session must get 403 DEPLOYER_LOCAL_ONLY with 0 upstream calls
	bodyPayload := `{"op":"configure_body_profile","preset":"neutral","clear_user_genitals":true}`
	pReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/v07/adult-intimacy", strings.NewReader(bodyPayload))
	pReq.Header.Set("Content-Type", "application/json")
	pReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	pReq.AddCookie(pairedCookie)
	pResp, err := noRedirect.Do(pReq)
	if err != nil {
		t.Fatalf("paired configure_body_profile: %v", err)
	}
	var pDoc map[string]any
	_ = json.NewDecoder(pResp.Body).Decode(&pDoc)
	_ = pResp.Body.Close()
	if pResp.StatusCode != http.StatusForbidden || pDoc["reason_code"] != "DEPLOYER_LOCAL_ONLY" {
		t.Fatalf("expected 403 DEPLOYER_LOCAL_ONLY for paired configure_body_profile, got %d %+v", pResp.StatusCode, pDoc)
	}
	mu.Lock()
	if len(upstreamOps) != 0 {
		mu.Unlock()
		t.Fatalf("paired configure_body_profile must not reach upstream, got %v", upstreamOps)
	}
	mu.Unlock()

	// Local deployer session succeeds with 200 ok:true
	lReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/v07/adult-intimacy", strings.NewReader(bodyPayload))
	lReq.Header.Set("Content-Type", "application/json")
	lReq.Header.Set("X-Nyairo-CSRF", d.csrfToken)
	lReq.AddCookie(localCookie)
	lResp, err := noRedirect.Do(lReq)
	if err != nil {
		t.Fatalf("local configure_body_profile: %v", err)
	}
	var lDoc map[string]any
	_ = json.NewDecoder(lResp.Body).Decode(&lDoc)
	_ = lResp.Body.Close()
	if lResp.StatusCode != http.StatusOK || lDoc["ok"] != true {
		t.Fatalf("expected 200 ok:true for local deployer configure_body_profile, got %d %+v", lResp.StatusCode, lDoc)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(upstreamOps) != 1 || upstreamOps[0] != "configure_body_profile" {
		t.Fatalf("expected 1 upstream configure_body_profile call, got %v", upstreamOps)
	}
}

func v09Wave29VerifyHTMLBalanceAndUniqueIDs(t *testing.T, htmlSrc string) int {
	t.Helper()
	voidTags := map[string]bool{
		"area": true, "base": true, "br": true, "col": true, "embed": true,
		"hr": true, "img": true, "input": true, "link": true, "meta": true,
		"param": true, "source": true, "track": true, "wbr": true,
	}

	type stackFrame struct {
		tag  string
		line int
	}
	var stack []stackFrame
	seenIDs := make(map[string]int, 1600)
	line := 1
	n := len(htmlSrc)
	i := 0

	advance := func(to int) {
		for i < to && i < n {
			if htmlSrc[i] == '\n' {
				line++
			}
			i++
		}
	}

	for i < n {
		if htmlSrc[i] != '<' {
			if htmlSrc[i] == '\n' {
				line++
			}
			i++
			continue
		}
		// Comment <!-- ... -->
		if strings.HasPrefix(htmlSrc[i:], "<!--") {
			end := strings.Index(htmlSrc[i+4:], "-->")
			if end < 0 {
				t.Fatalf("unclosed HTML comment starting at line %d", line)
			}
			advance(i + 4 + end + 3)
			continue
		}
		// Doctype / declaration <! ... >
		if strings.HasPrefix(htmlSrc[i:], "<!") {
			end := strings.IndexByte(htmlSrc[i+2:], '>')
			if end < 0 {
				t.Fatalf("unclosed declaration starting at line %d", line)
			}
			advance(i + 2 + end + 1)
			continue
		}
		if i+1 >= n {
			break
		}
		closing := htmlSrc[i+1] == '/'
		nameStart := i + 1
		if closing {
			nameStart++
		}
		if nameStart >= n || !((htmlSrc[nameStart] >= 'a' && htmlSrc[nameStart] <= 'z') || (htmlSrc[nameStart] >= 'A' && htmlSrc[nameStart] <= 'Z')) {
			i++
			continue
		}
		nameEnd := nameStart
		for nameEnd < n {
			ch := htmlSrc[nameEnd]
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == ':' {
				nameEnd++
			} else {
				break
			}
		}
		tagName := strings.ToLower(htmlSrc[nameStart:nameEnd])
		tagLine := line

		// Scan until unquoted '>' while extracting id="..." on opening tags
		j := nameEnd
		var quote byte
		for j < n {
			ch := htmlSrc[j]
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				j++
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				j++
				continue
			}
			if ch == '>' {
				break
			}
			if !closing && (ch == 'i' || ch == 'I') && j > nameEnd {
				prev := htmlSrc[j-1]
				if prev == ' ' || prev == '\t' || prev == '\n' || prev == '\r' {
					rest := htmlSrc[j:]
					if len(rest) >= 4 && strings.EqualFold(rest[:2], "id") {
						k := j + 2
						for k < n && (htmlSrc[k] == ' ' || htmlSrc[k] == '\t') {
							k++
						}
						if k < n && htmlSrc[k] == '=' {
							k++
							for k < n && (htmlSrc[k] == ' ' || htmlSrc[k] == '\t') {
								k++
							}
							if k < n && (htmlSrc[k] == '"' || htmlSrc[k] == '\'') {
								q := htmlSrc[k]
								valStart := k + 1
								valEnd := strings.IndexByte(htmlSrc[valStart:], q)
								if valEnd >= 0 {
									idVal := htmlSrc[valStart : valStart+valEnd]
									if idVal != "" {
										if prevLine, dup := seenIDs[idVal]; dup {
											t.Fatalf("duplicate HTML id=%q at line %d (first seen at line %d)", idVal, tagLine, prevLine)
										}
										seenIDs[idVal] = tagLine
									}
									j = valStart + valEnd + 1
									continue
								}
							}
						}
					}
				}
			}
			j++
		}
		if j >= n {
			t.Fatalf("unclosed tag <%s at line %d", tagName, tagLine)
		}
		selfClosing := j > nameStart && htmlSrc[j-1] == '/'
		advance(j + 1)

		if closing {
			if voidTags[tagName] {
				continue
			}
			if len(stack) == 0 {
				t.Fatalf("unexpected closing </%s> at line %d with empty stack", tagName, tagLine)
			}
			top := stack[len(stack)-1]
			if top.tag != tagName {
				t.Fatalf("mismatched closing </%s> at line %d; expected </%s> opened at line %d", tagName, tagLine, top.tag, top.line)
			}
			stack = stack[:len(stack)-1]
			continue
		}

		// Raw text elements: <script> and <style>
		if (tagName == "script" || tagName == "style") && !selfClosing {
			closePat := "</" + tagName
			searchFrom := i
			foundClose := -1
			for searchFrom < n {
				idx := strings.Index(strings.ToLower(htmlSrc[searchFrom:]), closePat)
				if idx < 0 {
					break
				}
				cand := searchFrom + idx
				after := cand + len(closePat)
				if after < n && (htmlSrc[after] == '>' || htmlSrc[after] == ' ' || htmlSrc[after] == '\t' || htmlSrc[after] == '\n') {
					endGt := strings.IndexByte(htmlSrc[after:], '>')
					if endGt >= 0 {
						foundClose = after + endGt + 1
						break
					}
				}
				searchFrom = cand + 2
			}
			if foundClose < 0 {
				t.Fatalf("unclosed <%s> opened at line %d", tagName, tagLine)
			}
			advance(foundClose)
			continue
		}

		if !selfClosing && !voidTags[tagName] {
			stack = append(stack, stackFrame{tag: tagName, line: tagLine})
		}
	}

	if len(stack) != 0 {
		top := stack[len(stack)-1]
		t.Fatalf("unclosed HTML tag <%s> opened at line %d (remaining stack=%d)", top.tag, top.line, len(stack))
	}
	return len(seenIDs)
}

func TestV09Wave29HTMLTagBalanceUniqueIDsAndHygiene(t *testing.T) {
	ownedFiles := []string{
		"web/js/room-stage.js",
		"web/js/v09-daily-living.js",
		"web/index.html",
		"v07_extra.go",
		"v09_wave29_ux_test.go",
	}
	for _, p := range ownedFiles {
		_ = v09Wave29ReadCleanUTF8LF(t, p)
	}

	femalePron := string(rune(0x5979))
	malePron := string(rune(0x4ED6))
	legacyName := string([]rune{0x5343, 0x4EE3})

	for _, cleanJS := range []string{"web/js/room-stage.js", "web/js/v09-daily-living.js", "v09_wave29_ux_test.go"} {
		txt := v09Wave29ReadCleanUTF8LF(t, cleanJS)
		for idx, r := range txt {
			if unicode.Is(unicode.So, r) {
				ln := 1 + strings.Count(txt[:idx], "\n")
				t.Fatalf("%s contains unicode.So rune U+%04X at line %d", cleanJS, r, ln)
			}
		}
		for _, banned := range []string{femalePron, malePron, legacyName} {
			if strings.Contains(txt, banned) {
				t.Fatalf("%s must not contain hardcoded pronoun/name %q", cleanJS, banned)
			}
		}
	}

	indexHTML := v09Wave29ReadCleanUTF8LF(t, "web/index.html")
	if cnt := strings.Count(indexHTML, femalePron); cnt > 7 {
		t.Fatalf("web/index.html 0x5979 count must remain <= 7, got %d", cnt)
	}
	if strings.Contains(indexHTML, legacyName) {
		t.Fatalf("web/index.html must not contain legacy name")
	}

	uniqueIDCount := v09Wave29VerifyHTMLBalanceAndUniqueIDs(t, indexHTML)
	if uniqueIDCount < 1400 {
		t.Fatalf("expected > 1400 unique HTML IDs in web/index.html, got %d", uniqueIDCount)
	}

	// Syntax check on modified JS files + inline script in web/index.html
	nodeBin := v09Wave29FindNode()
	if nodeBin == "" {
		return
	}
	for _, jsFile := range []string{"web/js/room-stage.js", "web/js/v09-daily-living.js"} {
		out, err := exec.Command(nodeBin, "--check", jsFile).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check %s failed: %v\n%s", jsFile, err, string(out))
		}
	}

	// Extract inline <script> (without src=) from web/index.html and syntax-check it
	tmpDir := t.TempDir()
	lowerHTML := strings.ToLower(indexHTML)
	pos := 0
	inlineIdx := 0
	for {
		sOpen := strings.Index(lowerHTML[pos:], "<script")
		if sOpen < 0 {
			break
		}
		sOpen += pos
		gt := strings.IndexByte(indexHTML[sOpen:], '>')
		if gt < 0 {
			break
		}
		tagHeader := lowerHTML[sOpen : sOpen+gt+1]
		bodyStart := sOpen + gt + 1
		sClose := strings.Index(lowerHTML[bodyStart:], "</script>")
		if sClose < 0 {
			break
		}
		scriptBody := indexHTML[bodyStart : bodyStart+sClose]
		pos = bodyStart + sClose + len("</script>")
		if strings.Contains(tagHeader, "src=") {
			continue
		}
		inlineIdx++
		tmpJS := filepath.Join(tmpDir, "inline.js")
		if err := os.WriteFile(tmpJS, []byte(scriptBody), 0o600); err != nil {
			t.Fatalf("write temp inline script: %v", err)
		}
		out, err := exec.Command(nodeBin, "--check", tmpJS).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check inline script #%d failed: %v\n%s", inlineIdx, err, string(out))
		}
	}
	if inlineIdx == 0 {
		t.Fatalf("expected at least 1 inline <script> block in web/index.html")
	}
}
