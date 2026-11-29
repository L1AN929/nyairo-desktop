package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

func wave46RepoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return wd
}

func wave46FindNodeBinary(t *testing.T) string {
	t.Helper()
	for _, cand := range []string{"node", `D:\RUANJIAN\node.exe`, `C:\Program Files\nodejs\node.exe`} {
		if path, err := exec.LookPath(cand); err == nil {
			return path
		}
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	t.Skip("node binary not available")
	return ""
}

func TestV09Wave46UIWiring(t *testing.T) {
	root := wave46RepoRoot(t)

	ownedFiles := []string{
		filepath.Join("web", "js", "v05-living-world.js"),
		filepath.Join("web", "js", "room-stage.js"),
		filepath.Join("web", "js", "pocket-phone.js"),
		filepath.Join("web", "js", "v09-daily-living.js"),
		filepath.Join("web", "styles", "matte-apple.css"),
		"v09_wave46_ui_wiring_test.go",
	}

	forbiddenPronouns := []string{
		"\u5979",
		"\u4ed6",
		"\u5343\u4ee3",
	}

	forbiddenMeat := []string{
		"\u732a\u8089", "\u725b\u8089", "\u9e21\u8089", "\u9c7c", "\u867e", "\u8783",
		"\u57f9\u6839", "\u706b\u817f", "\u6392\u9aa8", "\u70e4\u9e2d", "\u7f8a\u8089",
		"\u70b8\u9e21", "\u725b\u8169", "\u6d77\u9c9c",
	}

	t.Run("HygieneAndIndexHTMLIntact", func(t *testing.T) {
		indexBytes, err := os.ReadFile(filepath.Join(root, "web", "index.html"))
		if err != nil {
			t.Fatalf("read web/index.html: %v", err)
		}
		if cnt := strings.Count(string(indexBytes), "\u5979"); cnt != 7 {
			t.Fatalf("expected web/index.html U+5979 count == 7 (frozen), got %d", cnt)
		}

		for _, rel := range ownedFiles {
			raw, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("read %s: %v", rel, err)
			}
			if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
				t.Fatalf("%s must not contain UTF-8 BOM", rel)
			}
			if bytes.Contains(raw, []byte("\r")) {
				t.Fatalf("%s must use pure LF line endings (found CR)", rel)
			}
			txt := string(raw)
			for _, r := range txt {
				if unicode.Is(unicode.So, r) {
					t.Fatalf("%s contains forbidden unicode.So symbol/emoji: %U", rel, r)
				}
			}
			if strings.HasSuffix(rel, ".go") {
				continue
			}
			for _, p := range forbiddenPronouns {
				if strings.Contains(txt, p) {
					t.Fatalf("%s contains forbidden raw pronoun", rel)
				}
			}
			for _, m := range forbiddenMeat {
				if strings.Contains(txt, m) {
					t.Fatalf("%s contains forbidden non-vegetarian token", rel)
				}
			}
		}
	})

	t.Run("CSSMatteAppleAndNoSteadyTransform", func(t *testing.T) {
		cssRaw, err := os.ReadFile(filepath.Join(root, "web", "styles", "matte-apple.css"))
		if err != nil {
			t.Fatalf("read matte-apple.css: %v", err)
		}
		cssText := string(cssRaw)
		for _, tok := range []string{
			"#101115",
			"#181a20",
			"#eceef2",
			"#f6f7f9",
			"#7da6db",
			"#365c91",
			"#v05ReceiptLine",
			"white-space: pre-line",
			"@keyframes v09CupConcentricRipple",
			"@media (prefers-reduced-motion: reduce)",
			".v09-cup-ripple-ring",
			".v09-dl-livelihood-pill",
			".v09-dl-sendoff-badge",
		} {
			if !strings.Contains(cssText, tok) {
				t.Fatalf("matte-apple.css missing required token %q", tok)
			}
		}
		marker := "/* ===== Wave 46 Matte-Apple UI Additions ===== */"
		idx := strings.Index(cssText, marker)
		if idx == -1 {
			t.Fatalf("matte-apple.css missing Wave 46 section marker")
		}
		w46Css := cssText[idx:]
		if strings.Contains(strings.ToLower(w46Css), "transform:") {
			t.Fatalf("Wave 46 CSS must not use steady transform on cards/containers")
		}
	})

	t.Run("SelectorsAndContractTokens", func(t *testing.T) {
		lwRaw, err := os.ReadFile(filepath.Join(root, "web", "js", "v05-living-world.js"))
		if err != nil {
			t.Fatalf("read v05-living-world.js: %v", err)
		}
		lwText := string(lwRaw)
		for _, tok := range []string{
			"v05LivingTownCard",
			"v05HomeCraftSubHost",
			"/api/v05/living-town",
			"/api/v05/home-craft",
			"/api/v07/v03-ecology",
			"town_bylaws",
			"world_director",
			"ferry_and_lamps",
			"regular_movements",
			"station_stamp",
			"photobooth_strips",
			"partner_carry_bag",
			"town_errands",
			"co_walking",
			"pick_up_on_way_home",
			"deliver_carried_item",
			"claim_or_relay_town_errand",
			"stamp_station_postmark",
			"snap_four_frame_photobooth",
			"observe_regular_taste_note",
			"borrowed_umbrella_unreturned",
			"grant_or_redeem_town_courtesy",
			"town_livelihood",
			"mint_shortwave_callsign",
			"tune_shortwave_callsign",
			"record_pitfall_map_note",
			"shortwave_callsign",
			"pitfall_map_notes",
			"moving_carton",
		} {
			if !strings.Contains(lwText, tok) {
				t.Fatalf("v05-living-world.js missing required token %q", tok)
			}
		}

		rsRaw, err := os.ReadFile(filepath.Join(root, "web", "js", "room-stage.js"))
		if err != nil {
			t.Fatalf("read room-stage.js: %v", err)
		}
		rsText := string(rsRaw)
		for _, tok := range []string{
			"v09RoomWarmCupIcon",
			"v05PopMetaList",
			"v05StreetSpotMeta",
			"v05StreetActions",
			"daily_distant_pulse",
			"lunar_and_conch",
			"prefers-reduced-motion: reduce",
			"is-lunar-moonbeam",
			"v09-cup-pulse-active",
			"moving_carton",
			"pitfall_map_notes",
			"weekly_evidence_chain",
			"low_tide_white_conch_available",
			"record_pitfall_map_note",
		} {
			if !strings.Contains(rsText, tok) {
				t.Fatalf("room-stage.js missing required token %q", tok)
			}
		}

		ppRaw, err := os.ReadFile(filepath.Join(root, "web", "js", "pocket-phone.js"))
		if err != nil {
			t.Fatalf("read pocket-phone.js: %v", err)
		}
		ppText := string(ppRaw)
		for _, tok := range []string{
			"v05PhoneContent",
			"v05ReceiptLine",
			"v05SmokeKnobGroup",
			"offline_zero",
			"light_ink",
			"local_small_model",
			"set_smoke_knob",
			"/api/v05/living-town",
			"archive_seasonal_volume",
			"seasonal_volumes",
			"/api/v07/long-companionship",
			`action: "preview"`,
			"preview_lines_cn",
			"target_world_id",
			"cross_world_move",
			"/api/v07/suitcase",
		} {
			if !strings.Contains(ppText, tok) {
				t.Fatalf("pocket-phone.js missing required token %q", tok)
			}
		}

		dlRaw, err := os.ReadFile(filepath.Join(root, "web", "js", "v09-daily-living.js"))
		if err != nil {
			t.Fatalf("read v09-daily-living.js: %v", err)
		}
		dlText := string(dlRaw)
		for _, tok := range []string{
			"renderWave38SparkPills",
			"renderActivePropsAndTraces",
			"\u7a3f\u8d39\u4fe1\u5c01",
			"\u4e66\u5e97\u5bc4\u5356\u6728\u76d2",
			"\u65e7\u7269\u7f6e\u6362\u56de\u97f3",
			"\u5b89\u5fc3\u53bb\u5fd9\u4f60\u7684\u4e8b",
			"partner_reality_sendoff",
			"partner_reality_busy_cue",
		} {
			if !strings.Contains(dlText, tok) {
				t.Fatalf("v09-daily-living.js missing required token %q", tok)
			}
		}
	})

	t.Run("NodeSyntaxAndRuntimeBehavior", func(t *testing.T) {
		node := wave46FindNodeBinary(t)
		for _, rel := range []string{
			filepath.Join("web", "js", "v05-living-world.js"),
			filepath.Join("web", "js", "room-stage.js"),
			filepath.Join("web", "js", "pocket-phone.js"),
			filepath.Join("web", "js", "v09-daily-living.js"),
		} {
			cmd := exec.Command(node, "--check", filepath.Join(root, rel))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("node --check %s failed: %v\n%s", rel, err, string(out))
			}
		}

		script := `
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const assert = require("assert");

const root = process.env.NYAIRO_REPO_ROOT;

function makeClassList(el) {
  const set = new Set();
  return {
    add: (...cls) => cls.forEach(c => set.add(c)),
    remove: (...cls) => cls.forEach(c => set.delete(c)),
    toggle: (c, force) => {
      if (force === true) { set.add(c); return true; }
      if (force === false) { set.delete(c); return false; }
      if (set.has(c)) { set.delete(c); return false; }
      set.add(c); return true;
    },
    contains: c => set.has(c),
    toArray: () => Array.from(set)
  };
}

function escAttr(v) {
  return String(v).replace(/&/g,"&amp;").replace(/"/g,"&quot;").replace(/</g,"&lt;").replace(/>/g,"&gt;");
}

function makeNode(tag, id) {
  const attrs = {};
  const listeners = {};
  const node = {
    tagName: String(tag || "div").toUpperCase(),
    id: id || "",
    dataset: {},
    value: "",
    checked: false,
    style: {},
    focus: () => {},
    blur: () => {},
    scrollIntoView: () => {},
    getBoundingClientRect: () => ({ top: 0, left: 0, width: 100, height: 100 }),
    children: [],
    parentNode: null,
    _text: "",
    _html: "",
    classList: null,
    set className(v) {
      node._className = String(v || "");
      node._className.split(/\s+/).filter(Boolean).forEach(c => node.classList.add(c));
    },
    get className() { return node.classList.toArray().join(" "); },
    set textContent(v) { node._text = String(v == null ? "" : v); node._html = escAttr(node._text); },
    get textContent() {
      if (node._text) return node._text;
      return node.children.map(c => c.textContent).join(" ");
    },
    set innerHTML(v) {
      node._html = String(v == null ? "" : v);
      node._text = "";
      node.children = [];
      const tagIdRe = /<([a-zA-Z0-9]+)([^>]*?\bid="([^"]+)"[^>]*)>/g;
      let m;
      while ((m = tagIdRe.exec(node._html)) !== null) {
        const ch = makeNode(m[1], m[3]);
        const valM = m[2].match(/\bvalue="([^"]*)"/);
        if (valM) ch.value = valM[1];
        ch.parentNode = node;
        node.children.push(ch);
      }
      const attrSpecs = [
        ["data-w46-deliver", "button"],
        ["data-deliver-zone", "select"],
        ["data-w46-errand", "button"],
        ["data-w46-redeem-kind", "button"],
        ["data-smoke-knob", "button"]
      ];
      for (const [attr, ctag] of attrSpecs) {
        const are = new RegExp(attr + '="([^"]*)"(?:[^>]*data-deliver-label="([^"]*)")?(?:[^>]*data-w46-redeem-id="([^"]*)")?', "g");
        let am;
        while ((am = are.exec(node._html)) !== null) {
          const ch = makeNode(ctag, "");
          ch.setAttribute(attr, am[1]);
          if (am[2]) ch.setAttribute("data-deliver-label", am[2]);
          if (am[3]) ch.setAttribute("data-w46-redeem-id", am[3]);
          ch.parentNode = node;
          node.children.push(ch);
        }
      }
    },
    get innerHTML() {
      if (node.children.length) {
        const parts = node.children.map(c => c._html || escAttr(c.textContent));
        return node._html + parts.join("");
      }
      return node._html;
    },
    setAttribute: (k, v) => {
      attrs[k] = String(v);
      if (k === "class") {
        node.className = String(v);
      } else if (k === "id") {
        node.id = String(v);
      }
    },
    getAttribute: k => (k in attrs ? attrs[k] : null),
    removeAttribute: k => { delete attrs[k]; },
    appendChild: ch => {
      ch.parentNode = node;
      node.children.push(ch);
      return ch;
    },
    insertBefore: (ch, ref) => {
      ch.parentNode = node;
      const idx = ref ? node.children.indexOf(ref) : -1;
      if (idx >= 0) node.children.splice(idx, 0, ch);
      else node.children.unshift(ch);
      return ch;
    },
    get firstChild() { return node.children[0] || null; },
    closest: () => null,
    remove: () => {
      if (node.parentNode) node.parentNode.removeChild(node);
    },
    contains: ch => ch === node || node.children.some(c => c.contains(ch)),
    removeChild: ch => {
      node.children = node.children.filter(x => x !== ch);
      ch.parentNode = null;
      return ch;
    },
    addEventListener: (ev, fn) => {
      listeners[ev] = listeners[ev] || [];
      listeners[ev].push(fn);
    },
    dispatchEvent: ev => {
      const list = listeners[ev.type || ev] || [];
      list.forEach(fn => fn(ev));
    },
    click: () => {
      (listeners.click || []).forEach(fn => fn({ type: "click", target: node }));
    },
    querySelector: sel => {
      if (!sel) return null;
      if (sel.startsWith("#")) return findById(node, sel.slice(1));
      const m = sel.match(/^\[([^\]=]+)="([^"]+)"\]$/);
      if (m) return findAllByAttr(node, m[1], m[2])[0] || null;
      if (sel.startsWith(".")) return findAllByClass(node, sel.slice(1))[0] || null;
      return null;
    },
    querySelectorAll: sel => {
      if (!sel) return [];
      const m = sel.match(/^\[([^\]=]+)(?:="([^"]+)")?\]$/);
      if (m) return findAllByAttr(node, m[1], m[2]);
      if (sel.startsWith(".")) return findAllByClass(node, sel.slice(1));
      return [];
    }
  };
  node.classList = makeClassList(node);
  return node;
}

function findById(rootNode, id) {
  if (!rootNode) return null;
  if (rootNode.id === id) return rootNode;
  for (const ch of rootNode.children || []) {
    const f = findById(ch, id);
    if (f) return f;
  }
  return null;
}

function findAllByAttr(rootNode, attr, val) {
  let res = [];
  if (!rootNode) return res;
  if (rootNode.getAttribute && rootNode.getAttribute(attr) !== null) {
    if (val === undefined || rootNode.getAttribute(attr) === val) res.push(rootNode);
  }
  for (const ch of rootNode.children || []) res = res.concat(findAllByAttr(ch, attr, val));
  return res;
}

function findAllByClass(rootNode, cls) {
  let res = [];
  if (!rootNode) return res;
  if (rootNode.classList && rootNode.classList.contains(cls)) res.push(rootNode);
  for (const ch of rootNode.children || []) res = res.concat(findAllByClass(ch, cls));
  return res;
}

async function runTests() {
  // 1. Test v05-living-world.js
  const docNodes = {};
  const postLog = [];
  const ltPayload = {
    ok: true,
    co_walking: true,
    town_bylaws: {
      supply_lifeline: "island_ferry_0900",
      town_biorhythm: "siesta_bamboo_curtain_13_15",
      live_status: { bamboo_curtains_down_now: true, free_ginger_tea_urn: true, covered_arcade_promenade_active: true, current_trust_item: { name_cn: "带白霜无花果" } }
    },
    world_director: { smoke_knob: "light_ink", daily_sheet: { chalkboard_lines: ["今日海带豆腐汤"] } },
    ferry_and_lamps: {
      ferry_timetable: { boarding_now: true, next_departure_minutes: 0, prep_whistle_active: true, status_note_cn: "绿白小渡轮正准点靠在木栈桥边。" },
      by_spot: { bakery_corner: { state: "dim_orange_warmup_90s", warmup_progress: 0.5, has_flickering_tail_lamp: true } }
    },
    partner_carry_bag: [{ spot_id: "bakery_corner", item_label_cn: "热盐卷" }],
    town_errands: [{ errand_id: "errand_lozenge_slope", status: "claimed", note_cn: "代买润喉糖" }],
    station_stamp: { chipped_corner: "bottom_left", count: 2, latest: { moisture: "damp", seconds_until_dry: 45 } },
    photobooth_strips: [{ developed: false, develop_progress: 0.4 }],
    regulars: [{
      regular_id: "auntie_lin",
      name_cn: "林阿姨",
      familiarity_tier: "familiar",
      thin_notebook: {
        known_taste_notes: ["少糖焙茶"],
        open_thread: "borrowed_umbrella_unreturned",
        shop_worry_today: "rain_slow_bread_footfall",
        compact_notebook_bytes: 94
      }
    }],
    partner_presence: { presence_state: "co_walking", dual_walk: true, partner_carry_slot: [{ spot_id: "bakery_corner", item_label_cn: "热盐卷" }] }
  };
  const hcPayload = {
    ok: true,
    moving_carton: { cartons: [{ carton_id: "mc_1", status: "UNPACKING", origin_town_cn: "雾港旧镇", items: [{ item_id: "i1", unpacked: false }] }] },
    shortwave_callsign: { callsign: "NY5-AAAA-BBBB-CCCC-DDDDD", strength: 0.85, decayed_to_white_noise: false },
    lunar_and_conch: { phase_label_cn: "满月", is_full_moon: true, is_night: true, lamp_on: false, floor_moonbeam_visible: true, low_tide_white_conch_available: true, white_conch_item_cn: "白海螺", shore_hint_cn: "石阶边静静搁着白海螺。" },
    daily_distant_pulse: { active: true, pulse_id: "night_train_passing", target_hhmm: "21:15", teacup_concentric_ripple: true, muted: false },
    pitfall_map_notes: [
      { place_id: "bakery_corner", note_cn: "<img src=x>雨天屋檐漏水", color_mode: "warm_blue_pen", author_side: "partner" },
      { place_id: "old_bookshop", note_cn: "周二午歇闭门", color_mode: "light_gray_pencil", author_side: "subject" }
    ],
    weekly_evidence_chain: {
      week_key: "2026-W47",
      stops: [{ store_role: "florist", store_name_cn: "坡上花店", active_now: true, evidence_item_cn: "浅黄包装纸", clue_cn: "花店木桶边留给咖啡馆的素纸签" }]
    }
  };
  const ecoPayload = {
    ok: true,
    data: {
      town_livelihood: {
        royalty_payouts: [{ booklet_title_cn: "小巷素茶手记" }],
        consignments: [{ title_cn: "阴雨栈桥明信片" }],
        trade_ins: [{ title_cn: "旧锡罐换素陶杯" }],
        town_courtesies: [{ courtesy_id: "ct_1", courtesy_kind: "rainy_ginger_soup_bonus", remaining_uses: 1, effective_status: "active" }],
        summary: { active_courtesies_count: 1, royalty_total_cents: 800, consignment_total_cents: 150, trade_in_total_cents: 450 }
      }
    }
  };

  function lookupEl(id) {
    if (docNodes[id]) return docNodes[id];
    for (const k of Object.keys(docNodes)) {
      const f = findById(docNodes[k], id);
      if (f) return f;
    }
    return null;
  }

  let reducedMotionMock = false;
  const twistsPayload = {
    ok: true,
    ink_dial_mode: "offline_zero",
    scorecard_receipt: "第1行：2 件物品都有真实来处，无瞬移稀有物。\n第2行：3 天清静日子，无路径外泄。\n第3行：共事书签无打分条，R2-WORKBENCH 全部完好。"
  };
  const lcPayload = {
    ok: true,
    seasonal_volumes: [
      { season_label: "2026-autumn", title_cn: "秋夜渡船轻合订", item_refs: ["town_postmark"] }
    ]
  };
  const rmPayload = {
    ok: true,
    antipuppet_scorecard: {
      plain_chinese_receipt: twistsPayload.scorecard_receipt,
      sixth_dim: { sixth_dim_receipt_cn: twistsPayload.scorecard_receipt }
    }
  };
  const suitcasePreviewResp = {
    ok: true,
    preview_lines_cn: [
      "打包日期：2026-11-26 · 旧镇：雾港小镇",
      "带走：记忆 12 条 · 共享小物 3 件 · 手稿 1 卷",
      "导入前自动备份当前状态，无明文密钥外泄"
    ]
  };

  async function mockGet(url) {
    if (url === "/api/v05/living-town") return ltPayload;
    if (url === "/api/v07/v03-ecology") return ecoPayload;
    if (url === "/api/v05/home-craft") return hcPayload;
    if (url === "/api/v08/living-traces") return { ok: true, objects: [{ object_id: "pot_1", label_cn: "茶壶", effective_zone_id: "kitchen", assembled_parts_ids: ["cloth_cozy"], cool_minutes: 40 }, { object_id: "note_1", label_cn: "折纸", effective_zone_id: "desk", posture_tag: "neat" }] };
    if (url === "/api/v05-stage/twists") return twistsPayload;
    if (url === "/api/v07/long-companionship") return lcPayload;
    if (url === "/api/v07/v02-runtime-migration") return rmPayload;
    if (url === "/api/v07/suitcase") return { ok: true, available: true };
    return { ok: true, data: {} };
  }

  async function mockPost(url, body) {
    postLog.push({ url, body });
    if (url === "/api/v07/suitcase" && body && body.action === "preview") return suitcasePreviewResp;
    if (url === "/api/v07/long-companionship" && body && body.op === "archive_seasonal_volume") return lcPayload;
    return { ok: true, data: {} };
  }

  const sb1 = {
    console,
    Date,
    Math,
    JSON,
    Promise,
    Set,
    Array,
    Object,
    Number,
    String,
    Boolean,
    RegExp,
    Error,
    encodeURIComponent,
    decodeURIComponent,
    URLSearchParams,
    setTimeout,
    clearTimeout,
    setInterval: () => 1,
    clearInterval: () => {},
    requestAnimationFrame: fn => { if (typeof fn === "function") fn(); return 1; },
    CustomEvent: function (name, opts) { this.type = name; this.detail = opts && opts.detail; },
    navigator: { userAgent: "node" },
    location: { search: "", href: "http://127.0.0.1/" },
    innerWidth: 1280,
    innerHeight: 800,
    outerWidth: 1280,
    outerHeight: 800,
    localStorage: { getItem: () => null, setItem: () => {} },
    matchMedia: q => ({ matches: q.includes("prefers-reduced-motion") ? reducedMotionMock : false }),
    toast: () => {},
    $: id => lookupEl(id),
    jget: async url => mockGet(url),
    jpost: async (url, body) => mockPost(url, body),
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => {},
    document: {
      readyState: "complete",
      body: makeNode("body", "body"),
      documentElement: makeNode("html", "html"),
      getElementById: id => lookupEl(id),
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener: () => {},
      dispatchEvent: () => {},
      createElement: tag => makeNode(tag, ""),
      createElementNS: (ns, tag) => makeNode(tag, ""),
      createTextNode: txt => { const n = makeNode("text", ""); n.textContent = txt; return n; }
    },
    fetch: async (url, init) => {
      const method = (init && init.method) ? init.method.toUpperCase() : "GET";
      if (method === "POST") {
        const res = await mockPost(url, JSON.parse(init.body));
        return { ok: true, status: 200, json: async () => res };
      }
      const res = await mockGet(url);
      return { ok: true, status: 200, json: async () => res };
    }
  };
  sb1.window = sb1;
  sb1.globalThis = sb1;

  vm.runInNewContext(fs.readFileSync(path.join(root, "web", "js", "v05-living-world.js"), "utf8"), sb1);
  const ltHost = makeNode("div", "v05LivingTownPhoneHost");
  await sb1.NyairoV05LivingWorld.renderLivingTownCard(ltHost);
  assert(ltHost.querySelector("#v05LivingTownCard"), "v05LivingTownCard must exist");
  const ltHtml = ltHost.querySelector("#v05LtWave46Mount").innerHTML;
  for (const exp of ["并肩同行中", "每日 09:00 早班渡船补给", "13:00-15:00 午歇落竹帘", ":00/:30", "热盐卷", "代买润喉糖", "借出的伞未还", "盖一枚站台邮戳", "拍一组四格黑白照", "街坊熟脸心意"]) {
    assert(ltHtml.includes(exp), "LivingTown HTML missing " + exp);
  }
  for (const bannedUiLeak of ["(town_bylaws)", "&lt;128B", "(stamp_station_postmark)", "(snap_four_frame_photobooth)"]) {
    assert(!ltHtml.includes(bannedUiLeak), "LivingTown HTML must not leak raw identifier " + bannedUiLeak);
  }
  ltHost.querySelector("#v05LtPickupBtn").click();
  ltHost.querySelector("#v05LtStampBtn").click();
  ltHost.querySelector("#v05LtBoothBtn").click();
  ltHost.querySelector("#v05LtGrantCourtesyBtn").click();
  await new Promise(r => setTimeout(r, 20));
  assert(postLog.some(p => p.url === "/api/v05/living-town" && p.body.action === "pick_up_on_way_home"));
  assert(postLog.some(p => p.url === "/api/v05/living-town" && p.body.action === "stamp_station_postmark"));
  assert(postLog.some(p => p.url === "/api/v05/living-town" && p.body.action === "snap_four_frame_photobooth" && typeof p.body.split_mode === "boolean"));
  assert(postLog.some(p => p.url === "/api/v07/v03-ecology" && p.body.action === "grant_or_redeem_town_courtesy"));

  const hcHost = makeNode("div", "v05HomeCraftSubHost");
  await sb1.NyairoV05LivingWorld.renderHomeCraftCard(hcHost, hcPayload);
  const hcHtml = hcHost.querySelector("#v05HcWave46Mount").innerHTML;
  assert(hcHtml.includes("NY5-AAAA-BBBB-CCCC-DDDDD"));
  assert(hcHtml.includes("v05HcCartonHighlight"));
  assert(hcHtml.includes("&lt;img src=x&gt;雨天屋檐漏水") && !hcHtml.includes("<img src=x>"), "Pitfall note must be HTML escaped");
  hcHost.querySelector("#v05HcMintCallsignBtn").click();
  await new Promise(r => setTimeout(r, 10));
  assert(postLog.some(p => p.url === "/api/v05/home-craft" && p.body.action === "mint_shortwave_callsign"));

  // 2. Test room-stage.js NyairoW46RoomStage
  docNodes.v05RoomLiveStage = makeNode("div", "v05RoomLiveStage");
  docNodes.v05RoomSvg = makeNode("svg", "v05RoomSvg");
  docNodes.v09RoomWarmCupIcon = makeNode("g", "v09RoomWarmCupIcon");
  docNodes.v09RoomWarmCupIcon.setAttribute("transform", "translate(352,226)");
  docNodes.v05PopMetaList = makeNode("div", "v05PopMetaList");
  docNodes.v05SpotPopover = makeNode("div", "v05SpotPopover");
  docNodes.v05StreetSpotMeta = makeNode("div", "v05StreetSpotMeta");
  docNodes.v05StreetActions = makeNode("div", "v05StreetActions");

  vm.runInNewContext(fs.readFileSync(path.join(root, "web", "js", "room-stage.js"), "utf8"), sb1);
  await sb1.NyairoW46RoomStage.refresh();
  assert(docNodes.v05RoomSvg.classList.contains("is-lunar-moonbeam"), "Moonbeam optic tint should be active");
  assert(docNodes.v09RoomWarmCupIcon.getAttribute("transform") === "translate(352,226)", "Cup SVG transform must stay intact");
  assert(docNodes.v09RoomWarmCupIcon.classList.contains("v09-cup-pulse-active"), "Cup pulse should activate");
  assert(docNodes.v09RoomWarmCupIcon.querySelectorAll(".v09-cup-ripple-ring").length === 2, "Should mount concentric ripple rings");

  reducedMotionMock = true;
  sb1.NyairoW46RoomStage.syncMoonbeamAndCup();
  assert(!docNodes.v09RoomWarmCupIcon.classList.contains("v09-cup-pulse-active"), "prefers-reduced-motion must suppress cup ripple");

  sb1.NyairoW46RoomStage.appendPopMetaCues(docNodes.v05PopMetaList, "kitchen");
  assert(docNodes.v05PopMetaList.textContent.includes("茶壶"), "Kitchen popover must show cozy physical cue");
  assert(docNodes.v05PopMetaList.textContent.includes("搬家纸箱待拆"), "Popover must show moving carton");
  assert(docNodes.v05StreetSpotMeta.textContent.includes("本周三站生活线索"), "Street meta must show weekly evidence chain");
  assert(docNodes.v05StreetSpotMeta.textContent.includes("白海螺"), "Street meta must show white conch on full moon low tide");

  // 2b. Test pocket-phone.js memories tab (smoke knob, seasonal archive, suitcase preview & import, 3-line receipt)
  docNodes.v05PocketPhoneModal = makeNode("div", "v05PocketPhoneModal");
  docNodes.v05PhoneContent = makeNode("div", "v05PhoneContent");
  docNodes.btnV05PocketPhone = makeNode("button", "btnV05PocketPhone");
  docNodes.btnV05ClosePhone = makeNode("button", "btnV05ClosePhone");
  docNodes.v05PhoneTabs = makeNode("div", "v05PhoneTabs");
  vm.runInNewContext(fs.readFileSync(path.join(root, "web", "js", "pocket-phone.js"), "utf8"), sb1);
  sb1.v05OpenPocketTab("memories");
  await new Promise(r => setTimeout(r, 40));

  const receiptEl = lookupEl("v05ReceiptLine");
  assert(receiptEl && receiptEl.textContent.includes("R2-WORKBENCH"), "Receipt line must render S05 6th-dim scorecard receipt");
  const smokeStatus = lookupEl("v05SmokeKnobStatus");
  assert(smokeStatus && smokeStatus.textContent === "轻墨点缀" && smokeStatus.getAttribute("data-smoke-knob-value") === "light_ink", "Smoke knob status must sync humanized label + attribute from living-town world_director");
  lookupEl("v05SmokeKnobLocalSmall").click();
  await new Promise(r => setTimeout(r, 15));
  assert(postLog.some(p => p.url === "/api/v05/living-town" && p.body.action === "set_smoke_knob" && p.body.smoke_knob === "local_small_model"));

  const archiveListEl = lookupEl("v05SeasonalArchiveList");
  assert(archiveListEl && archiveListEl.textContent.includes("秋夜渡船轻合订"), "Seasonal archive list must display existing seasonal_volumes");
  lookupEl("v05ArchiveTitleInput").value = "冬日小巷合订";
  lookupEl("v05ArchiveRefsInput").value = "cup_1,stamp_2";
  lookupEl("v05ArchiveSeasonalBtn").click();
  await new Promise(r => setTimeout(r, 15));
  assert(postLog.some(p => p.url === "/api/v07/long-companionship" && p.body.op === "archive_seasonal_volume" && p.body.title_cn === "冬日小巷合订" && Array.isArray(p.body.item_refs) && p.body.item_refs.length === 2));

  lookupEl("v05SuitcasePreviewBtn").click();
  await new Promise(r => setTimeout(r, 15));
  assert(postLog.some(p => p.url === "/api/v07/suitcase" && p.body.action === "preview"));
  const previewBox = lookupEl("v05SuitcasePreviewLines");
  assert(previewBox && previewBox.textContent.includes("无明文密钥外泄"), "Suitcase preview box must render 3-line preview_lines_cn");

  lookupEl("v05SuitcaseTargetWorldInput").value = "new_harbor";
  lookupEl("v05SuitcaseCrossWorldChk").checked = true;
  lookupEl("v05SuitcaseImportBtn").click();
  await new Promise(r => setTimeout(r, 15));
  assert(postLog.some(p => p.url === "/api/v07/suitcase" && p.body.action === "import" && p.body.target_world_id === "new_harbor" && p.body.cross_world_move === true));

  // 3. Test v09-daily-living.js Ch.129 calm pills & Ch.96 reality sendoff (helper unit + full script)
  const dlSrc = fs.readFileSync(path.join(root, "web", "js", "v09-daily-living.js"), "utf8");
  const idxFn = dlSrc.indexOf("var _w46LivelihoodCache");
  const idxWave38 = dlSrc.indexOf("function renderWave38SparkPills");
  assert(idxFn !== -1 && idxWave38 > idxFn);
  const dlUnitSlice = [
    "function escHtml(s){ return String(s==null?'':s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/\"/g,'&quot;'); }",
    "function safeEsc(s){ return escHtml(s); }",
    "function render(){}",
    dlSrc.slice(idxFn, idxWave38),
    "globalThis._testW46Build = w46BuildCalmPillsAndSendoff;"
  ].join("\n");
  const sbDl = { console, Date, Promise, Array, Object, Number, String, Boolean };
  sbDl.globalThis = sbDl;
  vm.runInNewContext(dlUnitSlice, sbDl);
  const pillsArrActive = sbDl._testW46Build({
    partner_reality_sendoff: { active: true, cue_label_cn: "<script>忙着考试</script>" },
    town_livelihood: ecoPayload.data.town_livelihood
  });
  const pillsHtmlActive = pillsArrActive.join("");
  for (const must of ["安心去忙你的事", "稿费信封", "书店寄卖木盒", "旧物置换回音"]) {
    assert(pillsHtmlActive.includes(must), "Daily living pills missing " + must);
  }
  assert(!pillsHtmlActive.includes("<script>"), "Sendoff note must be HTML escaped");
  const pillsHtmlInactive = sbDl._testW46Build({ partner_reality_sendoff: { active: false }, partner_reality_busy_cue: "" }).join("");
  assert(!pillsHtmlInactive.includes("安心去忙你的事"), "Inactive sendoff must not render badge");

  // Full script end-to-end render into #v09DailyLivingStageHost
  const dlHost = makeNode("div", "v09DailyLivingStageHost");
  const dlNodes = {
    v09DailyLivingStageHost: dlHost,
    v09DailyLivingStyle: null
  };
  let sendoffMode = true;
  const sbDlFull = {
    console, Date, Math, JSON, Promise, Set, Array, Object, Number, String, Boolean, RegExp, Error,
    setTimeout, clearTimeout,
    setInterval: () => 1,
    clearInterval: () => {},
    CustomEvent: function (n, o) { this.type = n; this.detail = o && o.detail; },
    document: {
      readyState: "complete",
      head: makeNode("head", "head"),
      body: makeNode("body", "body"),
      documentElement: makeNode("html", "html"),
      getElementById: id => dlNodes[id] || null,
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener: () => {},
      dispatchEvent: () => {},
      createElement: tag => {
        const el = makeNode(tag, "");
        if (String(tag).toLowerCase() === "style") dlNodes.v09DailyLivingStyle = el;
        return el;
      }
    },
    fetch: async url => {
      if (url === "/api/v09/daily-living") {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ok: true,
            data: {
              local_date: "2026-11-26",
              local_hhmm: "14:20",
              current_activity: { kind: "studying", label_cn: "桌前读书", detail_cn: "翻看旧手账" },
              vitals: { energy_band: "steady", mood_label_cn: "安稳" },
              timeline_slots: [],
              weekly_schedule: {},
              partner_reality_sendoff: sendoffMode ? { active: true, cue_label_cn: "在公司忙" } : { active: false },
              town_livelihood_summary: {
                royalty_count: 1,
                consignment_count: 1,
                trade_in_count: 1
              }
            }
          })
        };
      }
      if (url === "/api/v07/v03-ecology") return { ok: true, status: 200, json: async () => ecoPayload };
      return { ok: true, status: 200, json: async () => ({ ok: true, data: {} }) };
    }
  };
  sbDlFull.window = sbDlFull;
  sbDlFull.globalThis = sbDlFull;
  vm.runInNewContext(dlSrc, sbDlFull);
  await new Promise(r => setTimeout(r, 40));
  for (const must of ["安心去忙你的事", "稿费信封", "书店寄卖木盒", "旧物置换回音"]) {
    assert(dlHost.innerHTML.includes(must), "Full v09-daily-living.js render missing " + must);
  }
  assert(dlHost.innerHTML.includes("v09DlSparkPills"), "Full render must mount #v09DlSparkPills via renderWave38SparkPills / renderActivePropsAndTraces");
}

runTests().catch(err => { console.error(err); process.exit(1); });
`
		cmd := exec.Command(node, "-e", script)
		cmd.Env = append(os.Environ(), "NYAIRO_REPO_ROOT="+root)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Node VM runtime test failed: %v\n%s", err, string(out))
		}
		var _ = json.Valid
	})
}
