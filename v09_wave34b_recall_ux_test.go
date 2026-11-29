package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode"
)

func v09Wave34BFindNode() string {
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

func v09Wave34BReadCleanUTF8LF(t *testing.T, path string) string {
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

func TestV09Wave34BRecallProjectionCardBehavior(t *testing.T) {
	nodeBin := v09Wave34BFindNode()
	if nodeBin == "" {
		t.Fatalf("node executable not found for Wave 34B behavioral recall card test")
	}

	harness := `
const assert = require("assert");
const fs = require("fs");
const vm = require("vm");

const code = fs.readFileSync("web/js/pocket-phone.js", "utf8");

function makeEl(id, tag) {
  const classes = new Set();
  const attrs = {};
  return {
    id: id || "",
    tagName: (tag || "DIV").toUpperCase(),
    innerHTML: "",
    textContent: "",
    value: "",
    dataset: {},
    style: {},
    classList: {
      add: c => classes.add(c),
      remove: c => classes.delete(c),
      contains: c => classes.has(c),
      toggle: (c, on) => {
        if (on === undefined) {
          classes.has(c) ? classes.delete(c) : classes.add(c);
        } else if (on) {
          classes.add(c);
        } else {
          classes.delete(c);
        }
      }
    },
    setAttribute: (k, v) => { attrs[k] = String(v); },
    getAttribute: k => attrs[k] || "",
    addEventListener: () => {},
    querySelector: () => null,
    querySelectorAll: () => [],
    focus: () => {}
  };
}

async function renderRecallCard(rpDoc) {
  const els = {
    v05PocketPhoneModal: makeEl("v05PocketPhoneModal", "DIV"),
    v05PhoneContent: makeEl("v05PhoneContent", "DIV"),
    btnV05PocketPhone: makeEl("btnV05PocketPhone", "BUTTON"),
    btnV05ClosePhone: makeEl("btnV05ClosePhone", "BUTTON"),
    v05PhoneTabs: makeEl("v05PhoneTabs", "DIV")
  };
  const postCalls = [];
  const getCalls = [];

  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    encodeURIComponent,
    Date,
    Number,
    String,
    Array,
    Object,
    Promise,
    CustomEvent: function (name, opts) { this.type = name; this.detail = opts && opts.detail; },
    $: id => els[id] || null,
    jget: async url => {
      getCalls.push(url);
      if (url === "/api/v07/v02-recall-projection") return rpDoc;
      return { ok: true, data: {} };
    },
    jpost: async (url, body) => {
      postCalls.push({ url, body });
      return { ok: true };
    },
    document: {
      readyState: "complete",
      addEventListener: () => {},
      dispatchEvent: () => {},
      querySelector: () => null,
      querySelectorAll: () => [],
      createElement: tag => makeEl("", tag)
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  vm.runInNewContext(code, sandbox);
  sandbox.v05OpenPocketTab("memories");
  await new Promise(r => setTimeout(r, 25));

  assert.strictEqual(postCalls.length, 0, "recall projection rendering must remain 100% read-only with 0 POST calls");
  assert.ok(getCalls.includes("/api/v07/v02-recall-projection"), "memories tab must query /api/v07/v02-recall-projection");

  const fullHtml = els.v05PhoneContent.innerHTML;
  const start = fullHtml.indexOf('<div class="v05-phone-item" id="v05PhoneRecallProjection">');
  assert.ok(start >= 0, "missing #v05PhoneRecallProjection card in rendered HTML");
  const nextCard = fullHtml.indexOf('<div class="v05-phone-item">', start + 1);
  const cardHtml = nextCard > start ? fullHtml.slice(start, nextCard) : fullHtml.slice(start);
  assert.ok(!/transform\s*:/i.test(cardHtml), "recall card must not use static transform CSS");
  return cardHtml;
}

(async () => {
  // 1. Unavailable / missing states
  const unavailDefault = await renderRecallCard(null);
  assert.ok(unavailDefault.includes("记忆清晰度与忘记状态"), "missing heading in null state");
  assert.ok(unavailDefault.includes("回忆清晰度模块暂未连接，稍后自动投影。"), "missing default unavailable reason");
  assert.ok(!unavailDefault.includes("刚翻过旧手账/相册"), "unavailable card must not show archive badge");

  const unavailCustom = await renderRecallCard({ ok: false, unavailable: true, reason: "回忆投影暂未就绪" });
  assert.ok(unavailCustom.includes("回忆投影暂未就绪"), "custom unavailable reason not rendered");

  const emptyDoc = await renderRecallCard({ ok: true, data: {} });
  assert.ok(emptyDoc.includes("超过两周的小事平时只留大概时节与印象；翻看旧手账或相册后才核对准日子"), "default two-stage policy note missing on empty valid doc");
  assert.ok(emptyDoc.includes("眼下没有可展示的清晰度分布，如实留白。"), "empty distribution fallback missing");

  // 2. Bucketed RANGE + GIST + archive-checked (attribution, attribution_mode, archive_provenance_cn) + string sample
  const bucketedHtml = await renderRecallCard({
    ok: true,
    data: {
      held_count: 2,
      buckets: [
        {
          level: "RANGE",
          count: 2,
          samples: [
            {
              clarity: "RANGE",
              title_cn: "巷口买桂花糕",
              exact_date: "2026-10-12",
              fuzzy_date_range: { period_label: "10月上中旬" },
              attribution_mode: "SPONTANEOUS_MEMORY"
            },
            "秋末一起整理过阳台花盆"
          ]
        },
        {
          level: "GIST",
          count: 1,
          samples: [
            {
              clarity: "GIST",
              summary_cn: "隐约记得雨后散过一次步",
              exact_date: "2026-09-03",
              fuzzy_date_range: { period_label: "9月上旬" },
              attribution_mode: "SPONTANEOUS_MEMORY"
            }
          ]
        },
        {
          level: "EXACT",
          count: 3,
          samples: [
            {
              clarity: "EXACT",
              title_cn: "翻出借书卡记着10月12日借过诗集",
              attribution: "CHECKED_RECORD_NOT_SPONTANEOUS_MEMORY"
            },
            {
              clarity: "EXACT",
              summary_cn: "对上老相片里的码头风车",
              attribution_mode: "CHECKED_RECORD_NOT_SPONTANEOUS_MEMORY",
              archive_provenance_cn: "刚翻过旧相册核对"
            },
            {
              clarity: "EXACT",
              title_cn: "账本里夹着旧书店票根",
              archive_provenance_cn: "刚翻过旧手账"
            }
          ]
        }
      ]
    }
  });
  assert.ok(bucketedHtml.includes("超过两周的小事平时只留大概时节与印象；翻看旧手账或相册后才核对准日子"), "default policy note missing");
  assert.ok(bucketedHtml.includes("已守护 2 段，暂时不会被忘记。"), "held count line missing");
  assert.ok(bucketedHtml.includes("10月上中旬") && bucketedHtml.includes("巷口买桂花糕"), "RANGE period_label + title missing");
  assert.ok(!bucketedHtml.includes("2026-10-12"), "RANGE must NOT hard-concatenate exact_date");
  assert.ok(bucketedHtml.includes("秋末一起整理过阳台花盆"), "plain string sample compatibility broken");
  assert.ok(bucketedHtml.includes("隐约记得雨后散过一次步"), "GIST sample text missing");
  assert.ok(!bucketedHtml.includes("2026-09-03"), "GIST must NOT leak exact_date");
  assert.ok(!bucketedHtml.includes("9月上旬"), "GIST must NOT display fuzzy_date_range.period_label when clarity !== RANGE");
  assert.ok(bucketedHtml.includes('class="v09-phone-clock-badge"'), "archive capsule missing .v09-phone-clock-badge");
  assert.ok(bucketedHtml.includes("var(--accent)") && bucketedHtml.includes("var(--accent-soft)"), "archive capsule missing coastal matte accent vars");
  assert.ok(bucketedHtml.includes(">刚翻过旧手账/相册</span>"), "default archive capsule copy missing for attribution=CHECKED_RECORD_NOT_SPONTANEOUS_MEMORY");
  assert.ok(bucketedHtml.includes(">刚翻过旧相册核对</span>"), "custom archive_provenance_cn missing for attribution_mode");
  assert.ok(bucketedHtml.includes(">刚翻过旧手账</span>"), "archive_provenance_cn-only trigger missing");

  // 3. Flat direct_recall_items + clarity_counts + custom two_stage_policy_note_cn (real backend shape)
  const flatHtml = await renderRecallCard({
    ok: true,
    data: {
      two_stage_policy_note_cn: "两周前的旧事默认保留时节印象，查过手账再核准具体日子。",
      clarity_counts: { EXACT: 1, RANGE: 1, GIST: 1, UNAVAILABLE: 1 },
      direct_recall_items: [
        {
          memory_id: "m_ex",
          clarity: "EXACT",
          attribution_mode: "CHECKED_RECORD_NOT_SPONTANEOUS_MEMORY",
          archive_provenance_cn: "刚翻过旧手账核对",
          projected_text: "10月14日去巷口取过修好的伞"
        },
        {
          memory_id: "m_rg",
          clarity: "RANGE",
          attribution_mode: "SPONTANEOUS_MEMORY",
          fuzzy_date_range: { period_label: "10月中旬" },
          projected_text: "大约在10月中旬：一起挑过手冲滤纸"
        },
        {
          memory_id: "m_gs",
          clarity: "GIST",
          attribution_mode: "SPONTANEOUS_MEMORY",
          gist_summary: "记得曾提过想试新烤的肉桂卷"
        },
        {
          memory_id: "m_un",
          clarity: "UNAVAILABLE",
          projected_text: "SHOULD_NOT_SURFACE_UNAVAILABLE_TEXT"
        }
      ]
    }
  });
  assert.ok(flatHtml.includes("两周前的旧事默认保留时节印象，查过手账再核准具体日子。"), "custom two_stage_policy_note_cn must override default");
  assert.ok(!flatHtml.includes("超过两周的小事平时只留大概时节与印象"), "default policy note should not duplicate when custom note is set");
  assert.ok(flatHtml.includes("刚翻过旧手账核对"), "flat direct_recall_items archive badge missing");
  assert.ok(flatHtml.includes("大约在10月中旬：一起挑过手冲滤纸"), "flat RANGE projected_text missing");
  assert.strictEqual(flatHtml.split("10月中旬").length - 1, 1, "period_label already in projected_text must not stutter twice");
  assert.ok(flatHtml.includes("记得曾提过想试新烤的肉桂卷"), "flat GIST text missing");
  assert.ok(flatHtml.includes("已经记不起来了") && flatHtml.includes("1 段"), "flat UNAVAILABLE count missing");
  assert.ok(!flatHtml.includes("SHOULD_NOT_SURFACE_UNAVAILABLE_TEXT"), "UNAVAILABLE item text must not surface");

  // 4. XSS defense across every user/backend string field
  const xssUnavailable = await renderRecallCard({
    ok: false,
    unavailable: true,
    reason: '<img src=x onerror="alert(1)">'
  });
  assert.ok(!xssUnavailable.includes("<img"), "unescaped <img in unavailable reason");
  assert.ok(xssUnavailable.includes("&lt;img"), "expected escaped reason");

  const xssCard = await renderRecallCard({
    ok: true,
    data: {
      two_stage_policy_note_cn: '<script>evilPolicy()</script>',
      buckets: [
        {
          level: "CUSTOM_XSS",
          label_cn: '<img src=x onerror="evilLabel()">',
          count: 2,
          samples: [
            {
              clarity: "RANGE",
              title_cn: '<script>evilSample()</script>',
              fuzzy_date_range: { period_label: '10月" onmouseover="evilPeriod()' },
              archive_provenance_cn: '<svg onload=evilBadge()>'
            },
            "<b onclick='evilStr()'>raw</b>"
          ]
        }
      ]
    }
  });
  for (const forbidden of ["<script>", "<img", "<svg", "<b onclick", "onmouseover=\"evilPeriod"]) {
    assert.ok(!xssCard.includes(forbidden), "XSS payload leaked unescaped: " + forbidden);
  }
  assert.ok(xssCard.includes("&lt;script&gt;evilPolicy()&lt;/script&gt;"), "policy note XSS not escaped");
  assert.ok(xssCard.includes("&lt;script&gt;evilSample()&lt;/script&gt;"), "sample text XSS not escaped");
  assert.ok(xssCard.includes("&quot; onmouseover=&quot;evilPeriod()"), "period_label quote XSS not escaped");
  assert.ok(xssCard.includes("&lt;svg onload=evilBadge()&gt;"), "archive_provenance_cn XSS not escaped");
  assert.ok(xssCard.includes("&#39;evilStr()&#39;"), "single-quote XSS not escaped");
})().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	cmd := exec.Command(nodeBin, "-e", harness)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Wave 34B recall card Node VM harness failed: %v\n%s", err, string(out))
	}
}

func TestV09Wave34BRecallUXHygieneAndSyntax(t *testing.T) {
	femalePron := string(rune(0x5979))
	malePron := string(rune(0x4ED6))
	legacyName := string([]rune{0x5343, 0x4EE3})

	owned := []string{
		"web/js/pocket-phone.js",
		"v09_wave34b_recall_ux_test.go",
	}
	for _, path := range owned {
		txt := v09Wave34BReadCleanUTF8LF(t, path)
		for idx, r := range txt {
			if unicode.Is(unicode.So, r) ||
				(r >= 0x1F000 && r <= 0x1FAFF) ||
				(r >= 0x2600 && r <= 0x27BF) ||
				(r >= 0xFE00 && r <= 0xFE0F) {
				ln := 1 + strings.Count(txt[:idx], "\n")
				t.Fatalf("%s contains disallowed unicode.So/emoji rune U+%04X at line %d", path, r, ln)
			}
		}
		for _, banned := range []string{femalePron, malePron, legacyName} {
			if strings.Contains(txt, banned) {
				t.Fatalf("%s must not contain hardcoded gendered pronoun or legacy name %q", path, banned)
			}
		}
	}

	// Verify recallProjectionPhoneCardHtml block stays 100% read-only with zero static transform
	phoneJS := v09Wave34BReadCleanUTF8LF(t, "web/js/pocket-phone.js")
	start := strings.Index(phoneJS, "function normalizeRecallTier(")
	end := strings.Index(phoneJS, "function renderMemoriesTab(")
	if start < 0 || end <= start {
		t.Fatalf("could not locate recall projection helper block in web/js/pocket-phone.js")
	}
	block := phoneJS[start:end]
	for _, forbidden := range []string{"jpost(", "fetch(", "transform:"} {
		if strings.Contains(block, forbidden) {
			t.Fatalf("recall projection block must not contain %q", forbidden)
		}
	}

	// Syntax verification with node --check
	nodeBin := v09Wave34BFindNode()
	if nodeBin == "" {
		t.Fatalf("node executable not found for syntax check")
	}
	out, err := exec.Command(nodeBin, "--check", "web/js/pocket-phone.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node --check web/js/pocket-phone.js failed: %v\n%s", err, string(out))
	}
}
