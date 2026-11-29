package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode"
)

func v09Wave35UIFindNode() string {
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

func v09Wave35UIReadCleanUTF8LF(t *testing.T, path string) string {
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

func v09Wave35UIAssertNoSymbolOtherOrEmoji(t *testing.T, label, s string) {
	t.Helper()
	for idx, r := range s {
		if unicode.Is(unicode.So, r) ||
			(r >= 0x1F000 && r <= 0x1FAFF) ||
			(r >= 0x2600 && r <= 0x27BF) ||
			(r >= 0xFE00 && r <= 0xFE0F) {
			ln := 1 + strings.Count(s[:idx], "\n")
			t.Fatalf("%s contains disallowed unicode.So/emoji rune U+%04X at relative line %d", label, r, ln)
		}
	}
}

func TestV09Wave35CompanionshipUIStaticRedlinesAndMarkup(t *testing.T) {
	html := v09Wave35UIReadCleanUTF8LF(t, "web/index.html")
	testSrc := v09Wave35UIReadCleanUTF8LF(t, "v09_wave35_companionship_ui_test.go")

	// 1) Test file itself: 0 unicode.So, 0 hardcoded gendered pronouns
	v09Wave35UIAssertNoSymbolOtherOrEmoji(t, "v09_wave35_companionship_ui_test.go", testSrc)
	femPron := string(rune(0x5979))
	if strings.Contains(testSrc, femPron) {
		t.Fatalf("v09_wave35_companionship_ui_test.go must not contain literal U+5979")
	}

	// 2) web/index.html U+5979 count must remain <= 7 (zero new U+5979 added)
	femCount := strings.Count(html, femPron)
	if femCount > 7 {
		t.Fatalf("web/index.html U+5979 count exceeded 7: got %d", femCount)
	}

	// 3) Required HTML/CSS/JS markers across all 6 Wave 35 features
	requiredMarkers := []string{
		`<option value="work_note">仅限整理工作笔记/纪要（绝不改日常闲聊与个人故事）</option>`,
		`work_note: '仅工作笔记域'`,
		`日常闲聊与个人创作原样保留`,
		`「原版片段」`,
		`「试改片段」`,
		`留一句读感`,
		`exp_op: 'record_take'`,
		`先各自留着这版（不硬替换）`,
		`温和收束`,
		`同页并发留字 · 两侧完整保留`,
		`自然淡出`,
		`action: 'fade_shared_idiom'`,
		`只作彼此心照不宣的小暗号，不强迫照演，也不会传给街坊`,
		`「留在这一版背面的话」`,
		`id="talkHonestTransportBar"`,
		`id="homeHonestTransportBar"`,
		`id="homeCupOccupiedGuide"`,
		`id="talkCupOccupiedGuide"`,
		`CUP_OCCUPIED_BY_STATIONERY`,
		`杯里正插着笔`,
	}
	for _, m := range requiredMarkers {
		if !strings.Contains(html, m) {
			t.Fatalf("web/index.html missing required Wave 35 marker: %s", m)
		}
	}

	// 4) Verify talkHonestTransportBar sits directly above .chat-compose (#msgInput)
	barIdx := strings.Index(html, `id="talkHonestTransportBar"`)
	composeIdx := strings.Index(html, `<div class="chat-compose composer">`)
	msgInpIdx := strings.Index(html, `id="msgInput"`)
	if !(barIdx > 0 && composeIdx > barIdx && composeIdx-barIdx < 360 && msgInpIdx > composeIdx) {
		t.Fatalf("talkHonestTransportBar must be placed directly above .chat-compose/#msgInput (bar=%d compose=%d msg=%d)", barIdx, composeIdx, msgInpIdx)
	}

	// 5) Check every Wave 35 added CSS/HTML/JS region has 0 unicode.So, 0 U+5979, 0 static transform, 0 neon blur
	sliceBetween := func(startAnchor, endAnchor string) string {
		s := strings.Index(html, startAnchor)
		if s < 0 {
			t.Fatalf("missing start anchor %q", startAnchor)
		}
		e := strings.Index(html[s:], endAnchor)
		if e <= 0 {
			t.Fatalf("missing end anchor %q after %q", endAnchor, startAnchor)
		}
		return html[s : s+e]
	}

	wave35Regions := map[string]string{
		"wave35-css":             sliceBetween("/* Wave 35: slow companionship", "</style>"),
		"wave35-pref-scope-html": sliceBetween(`<select id="v04PrefScope"`, `<div class="clean-list" id="v04ScopedPrefsList">`),
		"wave35-honest-stream":   sliceBetween("function formatMainTalkHonestStatus(", "async function streamTalkTurn("),
		"wave35-cup-guide":       sliceBetween("function isCupOccupiedByStationery(", "async function sendPartnerCareOffer("),
		"wave35-work-back-note":  sliceBetween("function matchSharedWorkBackQuestions(", "function toggleWardrobePocketDrawer("),
		"wave35-notebook-js":     sliceBetween("if($('v04SharedNotebookList')){", "// Ch.45 共享出来的个人小项目页面"),
		"wave35-exp-snippets-js": sliceBetween("// wave35: snippet side-by-side cards", "// waveJ4 play scope end"),
		"wave35-exp-take-js":     sliceBetween("// wave35: take record handler", "if($('v04TempGameList')){"),
		"wave35-idiom-fade-js":   sliceBetween("// A. 共同默契与只有彼此懂的说法", "// B. 同看一件事的不同注意"),
	}

	for name, reg := range wave35Regions {
		v09Wave35UIAssertNoSymbolOtherOrEmoji(t, name, reg)
		if strings.Contains(reg, femPron) {
			t.Fatalf("Wave 35 region %s must contain 0 U+5979", name)
		}
		if strings.Contains(strings.ToLower(reg), "transform:") || strings.Contains(strings.ToLower(reg), "backdrop-filter: blur") {
			t.Fatalf("Wave 35 region %s must not introduce static transform or neon blur", name)
		}
	}
}

func TestV09Wave35CompanionshipUIBehaviorInNodeVM(t *testing.T) {
	nodeBin := v09Wave35UIFindNode()
	if nodeBin == "" {
		t.Fatalf("node executable not found for Wave 35 companionship UI behavioral tests")
	}

	harness := `
const assert = require("assert");
const fs = require("fs");
const vm = require("vm");

const html = fs.readFileSync("web/index.html", "utf8");

// 1) Compile all inline <script> blocks to verify zero JS syntax regressions
const scriptRe = /<script\b[^>]*>([\s\S]*?)<\/script>/gi;
let sm, mainScript = "", scriptCount = 0;
while ((sm = scriptRe.exec(html)) !== null) {
  scriptCount++;
  const startLine = html.slice(0, sm.index).split("\n").length;
  new vm.Script(sm[1], { filename: "web/index.html#script" + scriptCount, lineOffset: startLine - 1 });
  if (sm[1].length > mainScript.length) mainScript = sm[1];
}
assert.ok(scriptCount >= 1 && mainScript.length > 100000, "expected main inline script in web/index.html");

function extractBetween(src, startAnchor, endAnchor) {
  const s = src.indexOf(startAnchor);
  assert.ok(s >= 0, "missing startAnchor: " + startAnchor);
  const e = src.indexOf(endAnchor, s);
  assert.ok(e > s, "missing endAnchor: " + endAnchor + " after " + startAnchor);
  return src.slice(s, e);
}

// Minimal DOM element mock supporting querySelector/querySelectorAll for buttons & inputs
function makeEl(id, tag) {
  const listeners = {};
  const attrs = {};
  const classes = new Set();
  let _html = "";
  let _subEls = [];

  function parseInteractiveChildren(markup) {
    _subEls = [];
    const tagRe = /<button\b([^>]*)>([\s\S]*?)<\/button>|<input\b([^>]*)>/gi;
    let m;
    while ((m = tagRe.exec(markup)) !== null) {
      const isBtn = m[1] !== undefined;
      const attrStr = isBtn ? m[1] : m[3];
      const text = isBtn ? m[2] : "";
      const child = makeEl("", isBtn ? "BUTTON" : "INPUT");
      child.textContent = text.replace(/<[^>]+>/g, "");
      const attrPairRe = /([a-zA-Z0-9_:-]+)="([^"]*)"/g;
      let am;
      while ((am = attrPairRe.exec(attrStr)) !== null) {
        const k = am[1];
        const v = am[2];
        child.setAttribute(k, v);
        if (k === "id") child.id = v;
        if (k === "class") v.split(/\s+/).filter(Boolean).forEach(c => child.classList.add(c));
        if (k.startsWith("data-")) {
          const camel = k.slice(5).replace(/-([a-z0-9])/g, (_, ch) => ch.toUpperCase());
          child.dataset[camel] = v;
        }
      }
      _subEls.push(child);
    }
  }

  function matchesSelector(child, sel) {
    // Support patterns like:
    // button[data-v35-take-submit]
    // .v35-take-input[data-v35-take-eid="exp_1"]
    // [data-v35-cup-act="spare-cup"]
    // button[data-v08-fade-idiom]
    const s = sel.trim();
    const tagM = s.match(/^(button|input)/i);
    if (tagM && child.tagName !== tagM[1].toUpperCase()) return false;
    const clsM = s.match(/\.([a-zA-Z0-9_-]+)/);
    if (clsM && !child.classList.contains(clsM[1])) return false;
    const attrRe = /\[([a-zA-Z0-9_:-]+)(?:="([^"]*)")?\]/g;
    let m;
    while ((m = attrRe.exec(s)) !== null) {
      const hasAttr = child.hasAttribute(m[1]);
      if (!hasAttr) return false;
      if (m[2] !== undefined && child.getAttribute(m[1]) !== m[2]) return false;
    }
    return true;
  }

  const el = {
    id: id || "",
    tagName: (tag || "DIV").toUpperCase(),
    textContent: "",
    value: "",
    hidden: false,
    disabled: false,
    open: false,
    dataset: {},
    style: {},
    children: [],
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
    getAttribute: k => (k in attrs ? attrs[k] : null),
    hasAttribute: k => (k in attrs),
    addEventListener: (ev, fn) => { (listeners[ev] = listeners[ev] || []).push(fn); },
    dispatchClick: async () => {
      for (const fn of (listeners.click || [])) {
        await fn({ target: el, preventDefault() {} });
      }
    },
    appendChild: child => { el.children.push(child); return child; },
    remove: () => { el._removed = true; },
    focus: () => {},
    scrollIntoView: () => {},
    querySelector: sel => _subEls.find(c => matchesSelector(c, sel)) || null,
    querySelectorAll: sel => _subEls.filter(c => matchesSelector(c, sel))
  };

  Object.defineProperty(el, "innerHTML", {
    get() { return _html; },
    set(v) {
      _html = String(v == null ? "" : v);
      parseInteractiveChildren(_html);
    }
  });
  return el;
}

// Extract the target slices from web/index.html main script
const v04FullBlock = extractBetween(mainScript, "let _v04LatestNotebookHead = null;", "\n}\n\ndocument.querySelectorAll('button[data-v04-weather]')") + "\n}\n";
const v04ButtonsCode = extractBetween(mainScript, "if($('btnV04AppendNotebook')){", "document.querySelectorAll('button[data-v04-game-start]')");
const v08EchoesCode = extractBetween(mainScript, "const V08_EMERGENT_IDIOM_STATUS_CN =", "function toggleV08EmergentEchoesDrawer(");
const wardrobeCode = extractBetween(mainScript, "let v07LastWardrobePocketAt = 0;", "let _herActiveCat = 'featured';");
const careCupCode = extractBetween(mainScript, "function isCupOccupiedByStationery(", "if($('homeCareSlotsList')){");
const honestTalkCode = extractBetween(mainScript, "function formatMainTalkHonestStatus(", "function formatDeferredHoursSummary(");
const v07ReasonCode = extractBetween(mainScript, "const V07_REASON_CODE_CN = {", "function fmtV03RoomPlace(");

(async () => {
  const els = {};
  const ensureEl = (id, tag) => {
    if (!els[id]) els[id] = makeEl(id, tag);
    return els[id];
  };
  [
    "v04SharedNotebookList", "v04SharedNotebookInput", "v04SharedNotebookSketch", "btnV04AppendNotebook",
    "v04ExperimentsList", "v04ScopedPrefsList", "v04PrefScope", "v04PrefInstruction", "btnV04TeachScopedPref",
    "v08SharedIdiomsList", "v08DivergentNoticesList", "v08SharedEchoesList", "talkIdiomChips",
    "homeWardrobeTile", "homeWardrobeSlotsList", "homePocketSharedList", "homeRevisitableWorksList",
    "btnOfferWarmWater", "btnOfferHotTea", "btnOfferCushion", "homeCupOccupiedGuide", "talkCupOccupiedGuide",
    "v09DeskContainersCard", "talkHonestTransportBar", "homeHonestTransportBar"
  ].forEach(id => ensureEl(id, id.startsWith("btn") ? "BUTTON" : "DIV"));

  const getCalls = [];
  const postCalls = [];
  const toasts = [];
  let mockElasticDoc = { ok: true, supported: true, elastic_play: {} };
  let mockWardrobeDoc = { ok: true, supported: true, wardrobe: {}, pocket: {}, revisitable_works: [] };
  let mockEchoesDoc = { ok: true, data: {} };
  let cupOccupied = true;
  let nextFetchMode = "sse_failed";

  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    AbortController,
    TextDecoder,
    Date,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Set,
    Map,
    Promise,
    Math,
    JSON,
    Ident: { name: "伴侣", pronoun: "TA" },
    activeTalkRun: null,
    _v04JourneyData: null,
    renderV08TransitStrip: () => {},
    $: id => els[id] || null,
    esc: s => String(s == null ? "" : s).replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    pron: () => sandbox.Ident.pronoun || "TA",
    adaptPronounText: s => String(s || ""),
    setText: (id, txt) => { ensureEl(id, "SPAN").textContent = String(txt == null ? "" : txt); },
    setHTML: (id, h) => { ensureEl(id, "DIV").innerHTML = String(h == null ? "" : h); },
    showToast: (msg, kind) => { toasts.push({ msg: String(msg || ""), kind: kind || "" }); },
    v08Safe: (v, fb) => (v != null && String(v).trim() ? String(v).trim() : (fb || "")),
    v02SafeText: (v, fb) => (v != null && String(v).trim() ? String(v).trim() : (fb || "")),
    v02FmtReason: (r, fb) => String(r || fb || ""),
    v08SpotChatBtn: () => "",
    renderV08CraftGenealogy: () => {},
    renderV08PersonalRituals: () => {},
    renderV08DayDirections: () => {},
    renderV08LingeringThreads: () => {},
    v04PlaceName: (id, fb) => id || fb || "",
    v04RouteName: (id, fb) => id || fb || "",
    v04EntityNameCn: (id, fb) => id || fb || "",
    v04BilingualText: s => String(s || ""),
    fmtV04ShortDueTime: s => String(s || ""),
    populateWorkAndModelDropdowns: () => {},
    loadV07SomaticComfort: async () => {},
    describeToolStep: name => String(name || ""),
    document: {
      activeElement: null,
      addEventListener: () => {},
      querySelectorAll: () => [],
      createElement: tag => makeEl("", tag)
    },
    fetch: async () => {
      if (nextFetchMode === "http_429") {
        return { ok: false, status: 429, body: null };
      }
      if (nextFetchMode === "network_throw") {
        throw new Error("TypeError: Failed to fetch");
      }
      const chunks = nextFetchMode === "sse_ok"
        ? ['data: {"event":"assistant.delta","delta":"你好呀"}\n\n', 'data: {"event":"run.completed","output":"你好呀"}\n\n']
        : ['data: {"event":"run.failed","reason":"upstream timeout 504"}\n\n'];
      let idx = 0;
      const enc = new TextEncoder();
      return {
        ok: true,
        status: 200,
        body: {
          getReader() {
            return {
              async read() {
                if (idx >= chunks.length) return { done: true, value: undefined };
                return { done: false, value: enc.encode(chunks[idx++]) };
              }
            };
          }
        }
      };
    },
    jget: async url => {
      getCalls.push(url);
      if (url === "/api/v07/v04-elastic-play") return mockElasticDoc;
      if (url === "/api/v07/v04-neighborhood") return { ok: false };
      if (url === "/api/v07/wardrobe-pocket") return mockWardrobeDoc;
      if (url === "/api/v08/emergent-echoes") return mockEchoesDoc;
      return { ok: true };
    },
    jpost: async (url, body) => {
      postCalls.push({ url, body });
      if (url === "/api/v07/somatic-comfort" && body && body.op === "offer" && body.slot === "drink") {
        if (cupOccupied && !body.use_spare_cup) {
          const err = new Error("HTTP 409: CUP_OCCUPIED_BY_STATIONERY");
          err.http_status = 409;
          err.reason_code = "CUP_OCCUPIED_BY_STATIONERY";
          err.payload = {
            ok: false,
            reason_code: "CUP_OCCUPIED_BY_STATIONERY",
            remedy_hint_cn: "粗陶马克杯里还插着笔，先把笔拿出来，或者换备用空杯倒水吧"
          };
          throw err;
        }
        return { ok: true, status: "applied" };
      }
      if (url === "/api/v07/v04-elastic-play" && body && body.op === "teach_scoped_preference" && body.scope === "private_story") {
        const err = new Error("HTTP 409: PRIVATE_STORY_SCOPE_PROTECTED");
        err.http_status = 409;
        err.reason_code = "PRIVATE_STORY_SCOPE_PROTECTED";
        err.payload = {
          ok: false,
          reason_code: "PRIVATE_STORY_SCOPE_PROTECTED",
          reason: "个人故事、私密日记与日常闲聊保留原本笔法，不接受外部规矩改写"
        };
        throw err;
      }
      return { ok: true };
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  const combined = [
    v07ReasonCode,
    v04FullBlock,
    v04ButtonsCode,
    v08EchoesCode,
    wardrobeCode,
    careCupCode,
    honestTalkCode
  ].join("\n;\n");
  vm.runInNewContext(combined, sandbox);

  // -- Check 1 & 2 & 3: Experiments snippets + record_take, Shared Notebook branches + sketch_pill + zero deadline, work_note scope --
  mockElasticDoc = {
    ok: true,
    supported: true,
    elastic_play: {
      shared_notebook: {
        head_revision: 5,
        due_date: "2099-01-01",
        waiting_days: 14,
        overdue_days: 6,
        branches: [
          {
            author: "subject",
            text: "雨停后去海堤看云（已等9天）",
            sketch_caption_cn: "海堤晚云小速写",
            sketch_ref: "sk_cloud_01",
            waiting_days: 9
          },
          {
            author: "partner",
            text: "顺路带两块热司康（逾期3天）",
            sketch_ref: "sk_scone_02",
            overdue_days: 3
          }
        ],
        entries: [
          {
            author: "partner",
            text: "把晒干的书签夹回第三页",
            sketch_caption_cn: "银杏叶书签速写",
            sketch_ref: "sk_leaf_03",
            waiting_days: 5,
            due_date: "2026-12-09"
          }
        ]
      },
      experiments: [
        {
          experiment_id: "exp_sea_01",
          title: "收尾句的呼吸感",
          question: "哪一句更像夜里散步回来？",
          original_snippet: "门廊的灯还亮着，风停在台阶外。",
          candidate_snippet: "推门前先抖落伞尖的雨珠，屋里灯是暖的。<img src=x onerror=1>",
          winner_score: 99,
          takes: [
            { author: "subject", take_text: "第二句伞尖那一下很顺手", score: 10 },
            { author: "partner", take_text: "原版也安静，都不急着删", score: 10 }
          ]
        }
      ],
      scoped_preferences: [
        {
          scope: "work_note",
          instruction: "整理工作纪要时按结论和待办两段排开"
        }
      ]
    }
  };

  await sandbox.loadV07V04Living(false);

  // Check #v04ExperimentsList
  const expHtml = els.v04ExperimentsList.innerHTML;
  assert.ok(expHtml.includes("「原版片段」") && expHtml.includes("「试改片段」"), "missing side-by-side snippet headers");
  assert.ok(expHtml.includes("display:flex;gap:8px;flex-wrap:wrap"), "missing flex side-by-side layout");
  assert.ok(expHtml.includes("1px solid var(--line)"), "missing 1px solid var(--line) card border");
  assert.ok(expHtml.includes("第二句伞尖那一下很顺手") && expHtml.includes("原版也安静，都不急着删"), "missing recorded takes");
  assert.ok(!expHtml.includes("99") && !expHtml.includes("winner_score"), "must never display win/lose score");
  assert.ok(!expHtml.includes("<img"), "XSS in snippet must be escaped");
  assert.ok(expHtml.includes("先各自留着这版（不硬替换）") && expHtml.includes("温和收束"), "must preserve pause_keep_both and resolve buttons");

  const takeInp = els.v04ExperimentsList.querySelector('.v35-take-input[data-v35-take-eid="exp_sea_01"]');
  const takeBtn = els.v04ExperimentsList.querySelector('button[data-v35-take-submit]');
  assert.ok(takeInp && takeBtn, "missing take input or submit button");
  takeInp.value = "读出声的时候试改版更自然";
  await takeBtn.dispatchClick();
  const takePost = postCalls.find(p => p.url === "/api/v07/v04-elastic-play" && p.body && p.body.exp_op === "record_take");
  assert.ok(takePost, "clicking 留一句读感 must POST record_take");
  assert.deepStrictEqual(JSON.parse(JSON.stringify(takePost.body)), {
    op: "propose_or_respond_experiment",
    exp_op: "record_take",
    experiment_id: "exp_sea_01",
    take_text: "读出声的时候试改版更自然"
  });

  // Check #v04SharedNotebookList
  const nbHtml = els.v04SharedNotebookList.innerHTML;
  assert.ok(nbHtml.includes("同页并发留字 · 两侧完整保留"), "missing concurrent dual-branch label");
  assert.ok(nbHtml.includes("海堤晚云小速写") && nbHtml.includes("sk_scone_02") && nbHtml.includes("银杏叶书签速写"), "missing sketch pills on branches/entries");
  assert.ok(nbHtml.includes('class="postmark-pill"'), "sketch tag must use .postmark-pill");
  assert.ok(!nbHtml.includes("已等") && !nbHtml.includes("逾期") && !nbHtml.includes("2099-01-01") && !nbHtml.includes("2026-12-09"), "notebook must strictly forbid waiting-days/deadline text");

  // Check #btnV04AppendNotebook with sketch_caption_cn
  els.v04SharedNotebookInput.value = "周末去书店还木尺";
  els.v04SharedNotebookSketch.value = "木尺小速写";
  await els.btnV04AppendNotebook.dispatchClick();
  const nbPost = postCalls.find(p => p.url === "/api/v07/v04-elastic-play" && p.body && p.body.op === "append_shared_notebook");
  assert.ok(nbPost && nbPost.body.sketch_caption_cn === "木尺小速写", "append_shared_notebook should forward sketch_caption_cn");

  // Check #v04ScopedPrefsList & work_note
  const prefHtml = els.v04ScopedPrefsList.innerHTML;
  assert.ok(prefHtml.includes("仅工作笔记域"), "V04_SCOPE_CN[work_note] must render 仅工作笔记域");
  assert.ok(prefHtml.includes("日常闲聊与个人创作原样保留"), "scoped prefs list must state 日常闲聊与个人创作原样保留");

  els.v04PrefScope.value = "work_note";
  els.v04PrefInstruction.value = "会议纪要先列行动项";
  await els.btnV04TeachScopedPref.dispatchClick();
  const wnPost = postCalls.find(p => p.url === "/api/v07/v04-elastic-play" && p.body && p.body.op === "teach_scoped_preference" && p.body.scope === "work_note");
  assert.ok(wnPost, "teaching work_note preference must POST scope:work_note");

  // Protected scope 409 toast
  els.v04PrefScope.value = "private_story";
  els.v04PrefInstruction.value = "改写日记";
  await els.btnV04TeachScopedPref.dispatchClick();
  assert.ok(toasts.some(t => t.msg.includes("保留原本笔法")), "409 PRIVATE_STORY_SCOPE_PROTECTED must surface gentle Chinese toast");

  // -- Check 4: #v08SharedIdiomsList fade_shared_idiom + sub-hint --
  mockEchoesDoc = {
    ok: true,
    data: {
      shared_idioms: [
        { idiom_id: "id_tea_1", phrase: "檐下那口茶", meaning_cn: "忙里歇五分钟", origin_summary_cn: "秋雨避雨", status: "confirmed" },
        { idiom_id: "id_old_2", phrase: "旧暗号", status: "faded" }
      ],
      future_self_questions: [
        { question_id: "fq_ok", visibility: "shared", anchor_kind: "work", anchor_ref: "art_poem_01", question_cn: "冬天重读这一版还会喜欢第三行吗" },
        { question_id: "fq_priv", visibility: "private", anchor_kind: "work", anchor_ref: "art_poem_01", question_cn: "SECRET_PRIVATE_BACK_NOTE" },
        { question_id: "fq_place", visibility: "shared", anchor_kind: "place", anchor_ref: "art_poem_01", question_cn: "WRONG_ANCHOR_KIND_NOTE" },
        { question_id: "fq_other", visibility: "shared", anchor_kind: "work", anchor_ref: "art_other_99", question_cn: "OTHER_WORK_NOTE" }
      ]
    }
  };

  sandbox.renderV08EmergentEchoes(mockEchoesDoc);
  const idiomHtml = els.v08SharedIdiomsList.innerHTML;
  assert.ok(idiomHtml.includes("自然淡出"), "missing 自然淡出 button on active shared idiom");
  assert.ok(idiomHtml.includes("只作彼此心照不宣的小暗号，不强迫照演，也不会传给街坊"), "missing obligation-free & neighborhood-isolated sub-hint");
  const openDivs = (idiomHtml.match(/<div\b/g) || []).length;
  const closeDivs = (idiomHtml.match(/<\/div>/g) || []).length;
  assert.strictEqual(openDivs, closeDivs, "balanced <div> tags required in #v08SharedIdiomsList");

  const fadeBtns = els.v08SharedIdiomsList.querySelectorAll("button[data-v08-fade-idiom]");
  assert.strictEqual(fadeBtns.length, 1, "only non-faded idiom should render active fade button");
  await fadeBtns[0].dispatchClick();
  const fadePost = postCalls.find(p => p.url === "/api/v08/emergent-echoes" && p.body && p.body.action === "fade_shared_idiom");
  assert.deepStrictEqual(JSON.parse(JSON.stringify(fadePost.body)), { action: "fade_shared_idiom", idiom_id: "id_tea_1" });

  // -- Check 5: #homeRevisitableWorksList zero-write work back-face question surfacing --
  const postCountBeforeWardrobe = postCalls.length;
  mockWardrobeDoc = {
    ok: true,
    supported: true,
    wardrobe: {},
    pocket: {},
    revisitable_works: [
      { artifact_id: "art_poem_01", label: "海雾短诗集", version_count: 3, left_version_id: "v1", right_version_id: "v3" },
      { artifact_id: "art_sketch_02", label: "河岸速写", version_count: 2, left_version_id: "v1", right_version_id: "v2" }
    ]
  };
  await sandbox.loadV07WardrobePocket(true);
  assert.strictEqual(postCalls.length, postCountBeforeWardrobe, "loadV07WardrobePocket + back-note matching must perform 0 POST writes");

  const worksHtml = els.homeRevisitableWorksList.innerHTML;
  assert.ok(worksHtml.includes("「留在这一版背面的话」"), "matched work card must show 「留在这一版背面的话」");
  assert.ok(worksHtml.includes("冬天重读这一版还会喜欢第三行吗"), "matched shared work question text missing");
  assert.ok(!worksHtml.includes("SECRET_PRIVATE_BACK_NOTE"), "private future_self_question must never surface");
  assert.ok(!worksHtml.includes("WRONG_ANCHOR_KIND_NOTE"), "non-work anchor_kind must never surface");
  assert.ok(!worksHtml.includes("OTHER_WORK_NOTE"), "mismatched anchor_ref must never surface");
  assert.ok(!worksHtml.includes("未读") && !worksHtml.includes("red-dot") && !worksHtml.includes("unread"), "back-note must have zero unread/red-dot markers");
  assert.strictEqual((worksHtml.match(/v35-work-back-note/g) || []).length, 1, "only art_poem_01 should carry the back-note tag");

  // -- Check 6A: streamTalkTurn honest status bar on run.failed / 429 / network catch, cleared on success --
  for (const mode of ["sse_failed", "http_429", "network_throw"]) {
    nextFetchMode = mode;
    sandbox.clearMainTalkHonestStatus();
    let gotErr = "";
    await sandbox.streamTalkTurn("在吗", {
      onDelta() {},
      onDone() { assert.fail("should not succeed in mode " + mode); },
      onCancelled() {},
      onError(r) { gotErr = r; }
    }, {});
    assert.ok(gotErr, "expected onError for " + mode);
    assert.strictEqual(els.talkHonestTransportBar.hidden, false, "talkHonestTransportBar should be visible on " + mode);
    assert.strictEqual(els.homeHonestTransportBar.hidden, false, "homeHonestTransportBar should be visible on " + mode);
    assert.ok(
      els.talkHonestTransportBar.innerHTML.includes("网络或模型接口暂歇（非 TA 情绪冷淡），稍后可重试"),
      "honest transport bar missing required calm copy on " + mode + ": " + els.talkHonestTransportBar.innerHTML
    );
  }

  nextFetchMode = "sse_ok";
  let doneOut = "";
  await sandbox.streamTalkTurn("现在连上了", {
    onDelta() {},
    onDone(out) { doneOut = out; },
    onCancelled() {},
    onError(r) { assert.fail("unexpected error: " + r); }
  }, {});
  assert.strictEqual(doneOut, "你好呀");
  assert.strictEqual(els.talkHonestTransportBar.hidden, true, "honest transport bar must hide after run.completed");

  // -- Check 6B: 409 CUP_OCCUPIED_BY_STATIONERY gentle guide & spare-cup retry --
  cupOccupied = true;
  toasts.length = 0;
  await els.btnOfferWarmWater.dispatchClick();
  assert.ok(toasts.some(t => t.msg.includes("杯里正插着笔")), "409 CUP_OCCUPIED_BY_STATIONERY must show gentle 杯里正插着笔 toast");
  assert.strictEqual(els.homeCupOccupiedGuide.hidden, false, "homeCupOccupiedGuide must appear on 409");
  assert.ok(els.homeCupOccupiedGuide.innerHTML.includes("杯里正插着笔"), "cup guide must explain 杯里正插着笔");

  const spareBtn = els.homeCupOccupiedGuide.querySelector('[data-v35-cup-act="spare-cup"]');
  assert.ok(spareBtn, "cup guide must offer spare-cup action button");
  await spareBtn.dispatchClick();
  const sparePost = postCalls.find(p => p.url === "/api/v07/somatic-comfort" && p.body && p.body.use_spare_cup === true);
  assert.ok(sparePost, "clicking spare-cup button must retry with use_spare_cup:true");
  assert.strictEqual(els.homeCupOccupiedGuide.hidden, true, "cup guide must hide after spare-cup succeeds");
})().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	cmd := exec.Command(nodeBin, "-e", harness)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Wave 35 companionship UI Node VM harness failed: %v\n%s", err, string(out))
	}
}
