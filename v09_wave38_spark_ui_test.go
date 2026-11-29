package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func v09Wave38FindNode() string {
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

func v09Wave38ReadCleanUTF8LF(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !utf8.Valid(raw) {
		t.Fatalf("%s must be valid UTF-8", path)
	}
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) || bytes.Contains(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("%s must not contain UTF-8 BOM", path)
	}
	if bytes.Contains(raw, []byte("\r\n")) || bytes.Contains(raw, []byte("\r")) {
		t.Fatalf("%s must use pure LF line endings (found CR)", path)
	}
	return string(raw)
}

func v09Wave38AssertNoSymbolOtherOrEmoji(t *testing.T, path, text string) {
	t.Helper()
	for idx, r := range text {
		if unicode.Is(unicode.So, r) ||
			(r >= 0x1F000 && r <= 0x1FAFF) ||
			(r >= 0x2600 && r <= 0x27BF) ||
			(r >= 0xFE00 && r <= 0xFE0F) {
			line := 1 + strings.Count(text[:idx], "\n")
			t.Fatalf("%s contains disallowed unicode.So/emoji rune U+%04X at line %d", path, r, line)
		}
	}
}

func v09Wave38AssertNoPronounsOrMeat(t *testing.T, path, text string) {
	t.Helper()
	bannedPronouns := []string{
		string(rune(0x5979)),
		string(rune(0x4ED6)),
		string([]rune{0x5343, 0x4EE3}),
	}
	for _, bad := range bannedPronouns {
		if strings.Contains(text, bad) {
			t.Fatalf("%s must not contain hardcoded pronoun/name %q", path, bad)
		}
	}
	bannedMeat := [][]rune{
		{0x732A, 0x8089},
		{0x725B, 0x8089},
		{0x9E21, 0x8089},
		{0x9C7C},
		{0x867E},
		{0x87F9},
		{0x57F9, 0x6839},
		{0x706B, 0x817F},
		{0x6392, 0x9AA8},
		{0x70E4, 0x9E2D},
		{0x7F8A, 0x8089},
		{0x70B8, 0x9E21},
		{0x725B, 0x8169},
	}
	for _, seq := range bannedMeat {
		w := string(seq)
		if strings.Contains(text, w) {
			t.Fatalf("%s must not contain meat/seafood word %q", path, w)
		}
	}
}

func TestWave38SparkUIFileHygieneAndContract(t *testing.T) {
	js := v09Wave38ReadCleanUTF8LF(t, "web/js/v09-daily-living.js")
	testSrc := v09Wave38ReadCleanUTF8LF(t, "v09_wave38_spark_ui_test.go")

	v09Wave38AssertNoSymbolOtherOrEmoji(t, "web/js/v09-daily-living.js", js)
	v09Wave38AssertNoSymbolOtherOrEmoji(t, "v09_wave38_spark_ui_test.go", testSrc)
	v09Wave38AssertNoPronounsOrMeat(t, "web/js/v09-daily-living.js", js)
	v09Wave38AssertNoPronounsOrMeat(t, "v09_wave38_spark_ui_test.go", testSrc)

	requiredHooks := []string{
		"function escHtml(",
		"function openEcologyDrawer(",
		"function extractActiveLifeArcs(",
		"function normalizeMorningDreamEcho(",
		"function normalizeTownChalkboardNotice(",
		"function renderWave38SparkPills(",
		"v09-dl-spark-bar",
		"v09-dl-spark-pill",
		"is-rainy-bag",
		"v09-dl-spark-tag",
		"var(--surface-",
		"var(--text-",
		"homeV03EcologyDrawer",
		"morning_dream_echo",
		"town_chalkboard_notice",
		"rainy_half_price_bag_available",
		"chalkboard_crossed_out",
		"近几日惦记",
		"晨起余韵",
		"今日小黑板",
		"雨夜半价袋",
		`data-dl-open-drawer="homeV03EcologyDrawer"`,
	}
	for _, hook := range requiredHooks {
		if !strings.Contains(js, hook) {
			t.Fatalf("web/js/v09-daily-living.js missing Wave 38 hook %q", hook)
		}
	}

	// Verify matte-Apple visual hygiene on the Wave 38 spark styles.
	cssStart := strings.Index(js, "var sparkCss = [")
	cssEnd := strings.Index(js, "var css = darkCss.concat(lightCss, sparkCss)")
	if cssStart < 0 || cssEnd <= cssStart {
		t.Fatalf("web/js/v09-daily-living.js missing sparkCss block")
	}
	sparkCssBlock := strings.ToLower(js[cssStart:cssEnd])
	for _, banned := range []string{"#ffffff", "transform:", "backdrop-filter: blur"} {
		if strings.Contains(sparkCssBlock, banned) {
			t.Fatalf("Wave 38 sparkCss must not contain %q", banned)
		}
	}
}

func TestWave38SparkUINodeSyntaxAndDOMBehavior(t *testing.T) {
	nodeBin := v09Wave38FindNode()
	if nodeBin == "" {
		t.Skip("node executable not found; skipping syntax and DOM behavior test")
	}

	// 1) Syntax validation via node --check
	chkOut, err := exec.Command(nodeBin, "--check", "web/js/v09-daily-living.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node --check web/js/v09-daily-living.js failed: %v\n%s", err, string(chkOut))
	}

	// 2) Full IIFE boot, fetch, render, XSS escape, and click-drawer DOM behavior in Node VM
	harness := `
const assert = require("assert");
const fs = require("fs");
const vm = require("vm");

const src = fs.readFileSync("web/js/v09-daily-living.js", "utf8");

function makeClassList(initial) {
  const set = new Set(initial || []);
  return {
    add(c) { set.add(c); },
    remove(c) { set.delete(c); },
    contains(c) { return set.has(c); }
  };
}

function makeEl(id, tag, parent) {
  const listeners = {};
  const attrs = {};
  let html = "";
  let buttons = [];
  const el = {
    id: id || "",
    tagName: (tag || "DIV").toUpperCase(),
    parentElement: parent || null,
    children: [],
    style: {},
    textContent: "",
    value: "",
    hidden: false,
    open: false,
    offsetParent: {},
    scrolled: 0,
    classList: makeClassList(),
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return k in attrs ? attrs[k] : null; },
    hasAttribute(k) { return k in attrs; },
    addEventListener(ev, fn) { (listeners[ev] = listeners[ev] || []).push(fn); },
    appendChild(child) { child.parentElement = el; el.children.push(child); return child; },
    contains() { return false; },
    scrollIntoView() { el.scrolled += 1; },
    querySelector(sel) {
      if (sel === ".v09-dl-fold:not(.is-mini)" || sel === ".v09-dl-fold.is-mini") return null;
      return null;
    },
    querySelectorAll() { return []; },
    clickChild(target) {
      const ev = { target };
      for (const fn of (listeners.click || [])) fn(ev);
    },
    getButtons() { return buttons; }
  };

  Object.defineProperty(el, "innerHTML", {
    get() { return html; },
    set(val) {
      html = String(val == null ? "" : val);
      buttons = [];
      const btnRe = /<button\b([^>]*)>([\s\S]*?)<\/button>/gi;
      let m;
      while ((m = btnRe.exec(html)) !== null) {
        const b = makeEl("", "BUTTON", el);
        b.textContent = m[2];
        const attrRe = /([a-zA-Z0-9_:-]+)="([^"]*)"/g;
        let am;
        while ((am = attrRe.exec(m[1])) !== null) {
          b.setAttribute(am[1], am[2]);
          if (am[1] === "class") am[2].split(/\s+/).filter(Boolean).forEach(c => b.classList.add(c));
        }
        b.closest = function (sel) {
          const attrM = /^\[([a-zA-Z0-9_:-]+)\]$/.exec(sel);
          if (attrM && b.hasAttribute(attrM[1])) return b;
          return null;
        };
        buttons.push(b);
      }
    }
  });
  return el;
}

async function bootWithDoc(mockDoc, opts) {
  const options = opts || {};
  const els = {};
  const head = makeEl("head", "HEAD", null);
  const host = makeEl("v09DailyLivingStageHost", "DIV", null);
  els[host.id] = host;

  let drawerDetails = null;
  let drawer = null;
  if (options.withDrawer) {
    drawerDetails = makeEl("homeMoreCornersFold", "DETAILS", null);
    drawerDetails.classList.add("her-cat-hidden");
    drawer = makeEl("homeV03EcologyDrawer", "DIV", drawerDetails);
    els[drawer.id] = drawer;
  }

  let mappedDrawerCalls = [];
  let fetchCalls = [];
  let postCalls = [];
  let timers = [];

  const docObj = {
    readyState: "complete",
    hidden: false,
    activeElement: null,
    head,
    documentElement: head,
    getElementById(id) {
      if (id === "v09DailyLivingStyle") {
        return head.children.find(c => c.id === "v09DailyLivingStyle") || null;
      }
      return els[id] || null;
    },
    querySelector() { return null; },
    createElement(tag) { return makeEl("", tag, null); },
    addEventListener() {},
    dispatchEvent() {}
  };

  const sandbox = {
    document: docObj,
    CustomEvent: function (name, init) { this.type = name; this.detail = init && init.detail; },
    setInterval(fn) { timers.push(fn); return timers.length; },
    clearInterval() {},
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    JSON,
    RegExp,
    parseInt,
    isFinite,
    isNaN,
    console,
    fetch: async (url, init) => {
      fetchCalls.push({ url, method: (init && init.method) || "GET" });
      if (init && init.method === "POST") postCalls.push(init.body);
      return {
        ok: true,
        status: 200,
        async json() { return mockDoc; }
      };
    }
  };
  if (options.withMappedOpener) {
    sandbox.v05OpenMappedDrawer = function (drawerId) {
      mappedDrawerCalls.push(drawerId);
    };
  }
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  vm.runInNewContext(src, sandbox, { filename: "web/js/v09-daily-living.js" });
  await new Promise(resolve => setTimeout(resolve, 25));

  return { host, head, drawer, drawerDetails, mappedDrawerCalls, fetchCalls, postCalls };
}

(async () => {
  // Case 1: Empty / absent Wave 38 fields render no spark bar
  {
    const res = await bootWithDoc({
      ok: true,
      state_exists: true,
      local_hhmm: "10:15",
      current_activity: { kind: "free", title_cn: "自由生活中" }
    });
    assert.ok(!res.host.innerHTML.includes("v09DlSparkPills"), "should not render spark bar when Wave 38 fields are absent");
    const styleEl = res.head.children.find(c => c.id === "v09DailyLivingStyle");
    assert.ok(styleEl, "should inject #v09DailyLivingStyle");
    assert.ok(styleEl.textContent.includes(".v09-dl-spark-pill"), "injected style must include .v09-dl-spark-pill");
    assert.ok(styleEl.textContent.includes("var(--surface-"), "injected style must reference var(--surface-...)");
    assert.ok(styleEl.textContent.includes("var(--text-"), "injected style must reference var(--text-...)");
    assert.ok(styleEl.textContent.includes(':root[data-theme="light"] #v09DailyLivingStageHost .v09-dl-spark-pill'), "injected style must support light theme parity");
  }

  // Case 2: Array life_arcs + object morning_dream_echo + rainy town_chalkboard_notice + click drawer open
  {
    const res = await bootWithDoc({
      ok: true,
      state_exists: true,
      local_hhmm: "09:20",
      current_activity: { kind: "free", title_cn: "自由生活中" },
      life_arcs: [
        { title_cn: "学烤桂花小饼", done_steps: 2, total_steps: 4, current_step_cn: "备好干桂花与低筋粉" },
        { title_cn: "已完结旧事", done_steps: 3, total_steps: 3, status: "completed" }
      ],
      morning_dream_echo: {
        mood_tag_cn: "微暖",
        echo_cn: "梦见旧站台风铃轻响"
      },
      town_chalkboard_notice: {
        notice_cn: "烘焙角新出桂花米糕",
        chalkboard_crossed_out: ["奶油酥"],
        rainy_half_price_bag_available: true
      }
    }, { withDrawer: true, withMappedOpener: true });

    const html = res.host.innerHTML;
    assert.ok(html.includes('id="v09DlSparkPills"'), "should render #v09DlSparkPills");
    assert.ok(html.includes("近几日惦记 · 《学烤桂花小饼》(2/4)"), "missing active life_arc pill text: " + html);
    assert.ok(!html.includes("已完结旧事"), "completed arc must not be rendered as active pill");
    assert.ok(html.includes("晨起余韵 · 微暖 · 梦见旧站台风铃轻响"), "missing morning_dream_echo badge: " + html);
    assert.ok(html.includes("今日小黑板 · 烘焙角新出桂花米糕 · 今日划掉：奶油酥"), "missing town_chalkboard_notice badge: " + html);
    assert.ok(html.includes("雨夜半价袋"), "missing rainy half-price bag highlight tag");
    assert.ok(html.includes("is-rainy-bag") && html.includes('data-dl-rainy-bag="1"'), "missing rainy half-price bag highlight classes/attrs");

    const arcBtn = res.host.getButtons().find(b => b.getAttribute("data-dl-spark") === "life_arc");
    assert.ok(arcBtn, "must find clickable life_arc pill button");
    assert.strictEqual(arcBtn.getAttribute("data-dl-open-drawer"), "homeV03EcologyDrawer");

    res.host.clickChild(arcBtn);
    assert.strictEqual(res.drawer.classList.contains("open"), true, "clicking arc pill must open #homeV03EcologyDrawer");
    assert.strictEqual(res.drawerDetails.open, true, "clicking arc pill must expand ancestor <details>");
    assert.strictEqual(res.drawerDetails.classList.contains("her-cat-hidden"), false, "clicking arc pill must clear her-cat-hidden");
    assert.strictEqual(res.drawer.scrolled, 1, "clicking arc pill should scroll drawer into view");
    assert.deepStrictEqual(res.mappedDrawerCalls, ["homeV03EcologyDrawer"], "should call v05OpenMappedDrawer when present");
    assert.strictEqual(res.postCalls.length, 0, "clicking arc pill must not fire POST requests");
  }

  // Case 3: Safe null check when #homeV03EcologyDrawer is absent from DOM
  {
    const res = await bootWithDoc({
      ok: true,
      state_exists: true,
      life_arcs: {
        active: [
          {
            title_cn: "修补窗边木架",
            milestones: [{ status: "done" }, { status: "pending" }, { status: "pending" }]
          }
        ]
      },
      morning_dream_echo: "窗外下过一阵细雨",
      town_chalkboard_notice: "雨夜半价袋已挂在面包铺门边"
    }, { withDrawer: false, withMappedOpener: false });

    const html = res.host.innerHTML;
    assert.ok(html.includes("近几日惦记 · 《修补窗边木架》(1/3)"), "nested life_arcs.active + milestones must compute (1/3)");
    assert.ok(html.includes("晨起余韵 · 窗外下过一阵细雨"), "string morning_dream_echo must render");
    assert.ok(html.includes("今日小黑板 · 雨夜半价袋已挂在面包铺门边"), "string town_chalkboard_notice must render");
    assert.ok(html.includes("is-rainy-bag"), "string rainy half-price notice must trigger rainy highlight");

    const arcBtn = res.host.getButtons().find(b => b.getAttribute("data-dl-spark") === "life_arc");
    assert.ok(arcBtn, "must find arc button");
    assert.doesNotThrow(() => res.host.clickChild(arcBtn), "clicking arc pill with missing #homeV03EcologyDrawer must not throw");
  }

  // Case 4: Faded morning_dream_echo omitted + XSS payloads escaped via escHtml
  {
    const res = await bootWithDoc({
      ok: true,
      state_exists: true,
      life_arcs: [
        { title_cn: '<img src=x onerror=alert(1)>木盒', done_steps: 1, total_steps: 2 }
      ],
      morning_dream_echo: {
        mood_tag_cn: '" onmouseover="evil()',
        echo_cn: "<script>bad()</script>薄雾",
        faded: false
      },
      town_chalkboard_notice: {
        notice_cn: "<svg onload=evil()>黑板字",
        rainy_half_price_bag_available: false
      }
    });

    const html = res.host.innerHTML;
    assert.ok(!html.includes("<img"), "raw <img tag must be escaped");
    assert.ok(!html.includes("<script>"), "raw <script> tag must be escaped");
    assert.ok(!html.includes("<svg"), "raw <svg tag must be escaped");
    assert.ok(!html.includes('" onmouseover="'), "raw attribute breakout must be escaped");
    assert.ok(html.includes("&lt;img src=x onerror=alert(1)&gt;木盒"), "escaped life_arc text missing");
    assert.ok(html.includes("&lt;script&gt;bad()&lt;/script&gt;薄雾"), "escaped dream echo text missing");
    assert.ok(html.includes("&lt;svg onload=evil()&gt;黑板字"), "escaped chalkboard text missing");
    assert.ok(!html.includes("is-rainy-bag"), "non-rainy chalkboard must not carry is-rainy-bag");
  }

  // Case 5: Faded morning_dream_echo must not render
  {
    const res = await bootWithDoc({
      ok: true,
      state_exists: true,
      morning_dream_echo: { echo_cn: "已散去的晨梦", faded: true }
    });
    assert.ok(!res.host.innerHTML.includes("已散去的晨梦"), "faded morning_dream_echo must not render");
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	out, err := exec.Command(nodeBin, "-e", harness).CombinedOutput()
	if err != nil {
		t.Fatalf("Wave 38 spark UI Node VM DOM test failed: %v\n%s", err, string(out))
	}
}
