package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

func TestV09VirtualWorldStaticAssetAndWiring(t *testing.T) {
	root := wave46RepoRoot(t)

	vwFiles := []string{
		filepath.Join("web", "js", "v09-virtual-world.js"),
		filepath.Join("web", "js", "room-stage.js"),
		filepath.Join("web", "styles", "matte-apple.css"),
		"v09_virtual_world_test.go",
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

	t.Run("HygieneAndScriptLoadOrder", func(t *testing.T) {
		indexBytes, err := os.ReadFile(filepath.Join(root, "web", "index.html"))
		if err != nil {
			t.Fatalf("read web/index.html: %v", err)
		}
		if bytes.HasPrefix(indexBytes, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("web/index.html must not contain UTF-8 BOM")
		}
		if bytes.Contains(indexBytes, []byte("\r")) {
			t.Fatalf("web/index.html must use pure LF line endings")
		}
		indexText := string(indexBytes)
		if cnt := strings.Count(indexText, "\u5979"); cnt != 7 {
			t.Fatalf("expected web/index.html U+5979 count == 7, got %d", cnt)
		}

		vwScript := `<script src="/js/v09-virtual-world.js" defer></script>`
		v05Script := `<script src="/js/v05-living-world.js" defer></script>`
		roomScript := `<script src="/js/room-stage.js" defer></script>`
		vwIdx := strings.Index(indexText, vwScript)
		v05Idx := strings.Index(indexText, v05Script)
		roomIdx := strings.Index(indexText, roomScript)
		if vwIdx == -1 || v05Idx == -1 || roomIdx == -1 {
			t.Fatalf("missing script tags in index.html: vw=%d v05=%d room=%d", vwIdx, v05Idx, roomIdx)
		}
		if vwIdx > v05Idx || vwIdx > roomIdx {
			t.Fatalf("v09-virtual-world.js (%d) must load before v05-living-world.js (%d) and room-stage.js (%d)", vwIdx, v05Idx, roomIdx)
		}

		for _, tok := range []string{
			"buildLivingTownMapSvg",
			"renderMapAtmosphereBar",
			"renderPlaceContextActions",
			"renderWorldGenThemeCards",
			"renderWorldAtlasCards",
			"getHomeRoomCoords",
			"worldGenThemeCardsMount",
		} {
			if !strings.Contains(indexText, tok) {
				t.Fatalf("web/index.html missing Virtual World wiring token %q", tok)
			}
		}

		roomBytes, err := os.ReadFile(filepath.Join(root, "web", "js", "room-stage.js"))
		if err != nil {
			t.Fatalf("read web/js/room-stage.js: %v", err)
		}
		roomText := string(roomBytes)
		for _, tok := range []string{
			"renderStreetPromenadeCanvas",
			"resolveSafeBackendPlaceId",
			"multi_hop",
			"invite_walk_together",
		} {
			if !strings.Contains(roomText, tok) {
				t.Fatalf("web/js/room-stage.js missing Virtual World wiring token %q", tok)
			}
		}

		cssBytes, err := os.ReadFile(filepath.Join(root, "web", "styles", "matte-apple.css"))
		if err != nil {
			t.Fatalf("read web/styles/matte-apple.css: %v", err)
		}
		cssText := string(cssBytes)
		for _, tok := range []string{
			".v09-vw-town-svg",
			".v09-vw-atmos-bar",
			".v09-vw-place-ctx",
			"#v05StreetSvg",
		} {
			if !strings.Contains(cssText, tok) {
				t.Fatalf("web/styles/matte-apple.css missing CSS token %q", tok)
			}
		}
		marker := "/* ===== Wave 46 Matte-Apple UI Additions ===== */"
		idx := strings.Index(cssText, marker)
		if idx == -1 {
			t.Fatalf("matte-apple.css missing Wave 46 marker")
		}
		if strings.Contains(strings.ToLower(cssText[idx:]), "transform:") {
			t.Fatalf("matte-apple.css must not use transform: after Wave 46 marker")
		}

		for _, rel := range vwFiles {
			raw, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("read %s: %v", rel, err)
			}
			if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
				t.Fatalf("%s must not contain UTF-8 BOM", rel)
			}
			if bytes.Contains(raw, []byte("\r")) {
				t.Fatalf("%s must use pure LF line endings", rel)
			}
			txt := string(raw)
			for _, r := range txt {
				if unicode.Is(unicode.So, r) {
					t.Fatalf("%s contains forbidden unicode.So symbol %U", rel, r)
				}
			}
			if strings.HasSuffix(rel, ".go") {
				continue
			}
			for _, p := range forbiddenPronouns {
				if strings.Contains(txt, p) {
					t.Fatalf("%s contains forbidden pronoun", rel)
				}
			}
			for _, m := range forbiddenMeat {
				if strings.Contains(txt, m) {
					t.Fatalf("%s contains forbidden non-vegetarian token", rel)
				}
			}
		}
	})

	t.Run("ServesVirtualWorldJSOverHTTP", func(t *testing.T) {
		_, baseURL, sess, client := startAuthedTestDesktop(t, 0)
		req, err := http.NewRequest(http.MethodGet, baseURL+"/js/v09-virtual-world.js", nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.AddCookie(sess)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET /js/v09-virtual-world.js failed: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected HTTP 200, got %d (%s)", resp.StatusCode, string(body))
		}
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if !strings.Contains(ct, "javascript") && !strings.Contains(ct, "ecmascript") {
			t.Fatalf("expected JavaScript content-type, got %q", ct)
		}
		if !strings.Contains(string(body), "NyairoVirtualWorld") {
			t.Fatalf("served v09-virtual-world.js missing NyairoVirtualWorld export")
		}
	})
}

func TestV09VirtualWorldNodeVM(t *testing.T) {
	nodeBin := wave46FindNodeBinary(t)
	root := wave46RepoRoot(t)
	vwJSPath := filepath.Join(root, "web", "js", "v09-virtual-world.js")

	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const vwPath = process.env.NYAIRO_VW_JS;
const vwCode = fs.readFileSync(vwPath, "utf8");

function makeMockEl(tag, id) {
  const attrs = {};
  const classes = new Set();
  const children = [];
  let _innerHTML = "";
  const listeners = {};
  const el = {
    tagName: String(tag || "DIV").toUpperCase(),
    id: id || "",
    className: "",
    style: {},
    dataset: {},
    value: "",
    checked: false,
    hidden: false,
    children,
    parentNode: null,
    classList: {
      add: (c) => classes.add(c),
      remove: (c) => classes.delete(c),
      toggle: (c, force) => {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c);
          else classes.add(c);
        } else if (force) {
          classes.add(c);
        } else {
          classes.delete(c);
        }
      },
      contains: (c) => classes.has(c) || el.className.split(/\s+/).includes(c)
    },
    setAttribute: (k, v) => {
      attrs[k] = String(v);
      if (k === "id") el.id = String(v);
      if (k === "class") el.className = String(v);
      if (k.startsWith("data-")) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        el.dataset[camel] = String(v);
      }
    },
    getAttribute: (k) => (k in attrs ? attrs[k] : (k === "id" ? el.id : null)),
    appendChild: (ch) => {
      if (ch) {
        ch.parentNode = el;
        children.push(ch);
      }
      return ch;
    },
    insertBefore: (newEl, refEl) => {
      if (!newEl) return newEl;
      newEl.parentNode = el;
      const idx = children.indexOf(refEl);
      if (idx === -1) children.push(newEl);
      else children.splice(idx, 0, newEl);
      return newEl;
    },
    removeChild: (ch) => {
      const idx = children.indexOf(ch);
      if (idx >= 0) children.splice(idx, 1);
      return ch;
    },
    addEventListener: (ev, fn) => {
      if (!listeners[ev]) listeners[ev] = [];
      listeners[ev].push(fn);
    },
    querySelector: (sel) => {
      const list = el.querySelectorAll(sel);
      return list.length ? list[0] : null;
    },
    querySelectorAll: (sel) => {
      const out = [];
      const matchesOne = (node, s) => {
        if (!node) return false;
        if (s.startsWith("#")) return node.id === s.slice(1);
        if (s.startsWith(".")) return node.classList.contains(s.slice(1));
        const mAttr = s.match(/^\[([^=\]]+)(?:="([^"]*)")?\]$/);
        if (mAttr) {
          const val = node.getAttribute(mAttr[1]);
          return mAttr[2] !== undefined ? val === mAttr[2] : val !== null;
        }
        return false;
      };
      const walk = (n) => {
        for (const ch of (n.children || [])) {
          if (matchesOne(ch, sel)) out.push(ch);
          walk(ch);
        }
      };
      walk(el);
      if (!out.length && _innerHTML) {
        const mId = sel.match(/^#([A-Za-z0-9_-]+)$/);
        if (mId && _innerHTML.includes('id="' + mId[1] + '"')) {
          out.push(makeMockEl("div", mId[1]));
        }
        const mCls = sel.match(/^\.([A-Za-z0-9_-]+)$/);
        if (mCls && _innerHTML.includes(mCls[1])) {
          const matches = _innerHTML.match(new RegExp('class="(?:[^"]*\\s)?' + mCls[1] + '(?=\\s|")', "g")) || [];
          const count = matches.length;
          for (let mi = 0; mi < count; mi += 1) {
            const stub = makeMockEl("div", "");
            stub.className = mCls[1];
            out.push(stub);
          }
        }
      }
      return out;
    },
    set innerHTML(val) {
      _innerHTML = String(val || "");
      children.length = 0;
    },
    get innerHTML() {
      return _innerHTML + children.map((c) => {
        const attrStr = Object.entries({ id: c.id, class: c.className }).filter(([, v]) => v).map(([k, v]) => k + '="' + v + '"').join(" ");
        return "<" + c.tagName.toLowerCase() + (attrStr ? " " + attrStr : "") + ">" + c.innerHTML + "</" + c.tagName.toLowerCase() + ">";
      }).join("");
    },
    set textContent(val) {
      _innerHTML = String(val || "");
    },
    get textContent() {
      return _innerHTML;
    }
  };
  return el;
}

const byId = {};
const registerEl = (el) => {
  if (el && el.id) byId[el.id] = el;
  return el;
};

const documentMock = {
  documentElement: { getAttribute: () => "dark" },
  getElementById: (id) => byId[id] || null,
  querySelector: (sel) => (sel.startsWith("#") ? (byId[sel.slice(1)] || null) : null),
  createElement: (tag) => makeMockEl(tag, ""),
  addEventListener: () => {},
  dispatchEvent: () => true
};

const windowMock = {
  document: documentMock,
  addEventListener: () => {},
  dispatchEvent: () => true,
  CustomEvent: function(name, opts) { this.type = name; this.detail = opts && opts.detail; },
  location: { origin: "http://127.0.0.1:18766" },
  Ident: { name: "\u661f\u91ce\u96e8", partner_name: "\u4f19\u4f34" }
};

const sandbox = {
  window: windowMock,
  document: documentMock,
  CustomEvent: windowMock.CustomEvent,
  fetch: () => Promise.resolve({ ok: true, json: () => Promise.resolve({ ok: true, data: {} }) }),
  setTimeout,
  clearTimeout,
  console,
  Math,
  Date,
  JSON,
  Array,
  Object,
  String,
  Number,
  Set,
  Map
};
vm.createContext(sandbox);
vm.runInContext(vwCode, sandbox);

const VW = sandbox.window.NyairoVirtualWorld;
assert(VW && typeof VW.buildLivingTownMapSvg === "function", "missing NyairoVirtualWorld.buildLivingTownMapSvg");

const coastalPkg = {
  world: {
    name: "\u6d77\u89d2\u5c0f\u9547",
    template: "coastal_town",
    locations: []
  },
  topology: {
    locations: [
      { location_id: "home", name: "\u6d77\u8fb9\u5c0f\u5c4b", kind: "home", map: { x: 180, y: 220 }, neighbors: ["bakery_corner", "river_pier"], rooms: [{ room_id: "bedroom" }, { room_id: "living" }, { room_id: "kitchen" }] },
      { location_id: "bakery_corner", name: "\u6893\u5ddd\u70d8\u7119\u5c4b", kind: "cafe", map: { x: 420, y: 280 }, neighbors: ["home", "old_bookshop"] },
      { location_id: "old_bookshop", name: "\u706f\u4e0b\u65e7\u4e66\u5e97", kind: "shop", map: { x: 640, y: 310 }, neighbors: ["bakery_corner", "hillside_overlook"] },
      { location_id: "river_pier", name: "\u6cb3\u53e3\u6e21\u53e3", kind: "pier", map: { x: 260, y: 560 }, neighbors: ["home"] },
      { location_id: "hillside_overlook", name: "\u5c71\u5761\u773a\u671b\u53f0", kind: "park", map: { x: 820, y: 460 }, neighbors: ["old_bookshop"] }
    ],
    edges: [
      { from: "home", to: "bakery_corner" },
      { from: "bakery_corner", to: "old_bookshop" },
      { from: "home", to: "river_pier" },
      { from: "old_bookshop", to: "hillside_overlook" }
    ]
  }
};

const procPkg = {
  world: {
    name: "\u9752\u77f3\u6e2f\u9547",
    template: "procedural",
    biome_mix: ["canal_waterway", "orchard_terrace"]
  },
  content: {
    entries: {
      world: {
        home_layout: ["bedroom", "veranda", "study_nook"]
      }
    }
  },
  topology: {
    locations: [
      { location_id: "home", name: "\u9752\u77f3\u9601\u697c", kind: "home", map: { x: 210, y: 240 }, rooms: [{ room_id: "bedroom" }, { room_id: "veranda" }, { room_id: "study_nook" }] },
      { location_id: "bakery_stall", name: "\u679c\u6811\u9762\u5305\u644a", kind: "cafe", map: { x: 460, y: 300 } },
      { location_id: "harbor_ferry_pier", name: "\u77f3\u6865\u6e21\u8239\u7801\u5934", kind: "pier", map: { x: 700, y: 610 } },
      { location_id: "fish_market", name: "\u5929\u5e02\u65e9\u8d27\u644a", kind: "market", map: { x: 540, y: 490 } }
    ],
    edges: [
      { from: "home", to: "bakery_stall" },
      { from: "bakery_stall", to: "fish_market" },
      { from: "fish_market", to: "harbor_ferry_pier" }
    ]
  }
};

const liveState = {
  livingTown: {
    ferry_and_lamps: {
      ferry_status: "boarding",
      by_spot: {
        bakery_corner: { lit: true, has_flickering_tail_lamp: true },
        river_pier: { lit: true, has_flickering_tail_lamp: false }
      }
    },
    partner_presence: { location_id: "bakery_corner", co_walking: true },
    co_walking: true,
    alley_kitten: { last_seen_spot: "old_bookshop", trust: 4 },
    regular_movements: {
      slots: { bakery_corner: "auntie_lin", old_bookshop: "uncle_mori" }
    },
    third_spaces: {
      station_stamp: { stamp_count: 3, last_spot_id: "river_pier" },
      photobooth_strips: [{ strip_id: "strip_01", frame_count: 4, caption: "\u6674\u65e5\u6d77\u98ce" }]
    },
    drifting_bookbox: {
      available_books: [{ id: "b1", title_cn: "\u79cb\u65e5\u6c14\u8c61\u5fd7" }]
    },
    partner_carry_bag: [{ item_label_cn: "\u9ea6\u82bd\u7cd6", spot_id: "bakery_corner" }]
  },
  homeCraft: {
    pitfall_map_notes: [
      { spot_id: "bakery_corner", note_cn: "\u8f6c\u89d2\u5348\u540e\u4f1a\u6709\u98ce\u94c3\u58f0", color_mode: "warm_blue_pen" }
    ],
    sound_scent_map: {
      bakery_corner: "\u521a\u51fa\u7089\u7684\u8c37\u7269\u9999\u5473",
      river_pier: "\u6cb3\u9762\u4e0e\u6728\u6808\u7684\u6e05\u51c9\u6c14\u606f"
    }
  },
  ecology: {
    solar_term: "\u7acb\u79cb",
    microclimate: "\u8f7b\u98ce\u6674\u6717",
    npcs: [{ id: "auntie_lin", name_cn: "\u6797\u59e8", location_id: "bakery_corner" }]
  }
};

const wData = {
  location: { place_id: "bakery_corner", node: "bakery_corner", location_id: "bakery_corner", area_id: "bakery_corner", area_name_cn: "\u6893\u5ddd\u70d8\u7119\u5c4b" },
  weather: "clear",
  world: {
    name: "\u6d77\u89d2\u5c0f\u9547",
    weather: "clear",
    clock_iso: "2026-11-26T18:10:00+09:00"
  }
};

// 1. Living Town Map SVG checks
const mapSvg = VW.buildLivingTownMapSvg(coastalPkg, wData, false, {
  selectedPlaceId: "bakery_corner",
  layerFilter: "all",
  liveState
});
assert(mapSvg.includes('viewBox="0 0 1000 700"'), "map SVG missing 1000x700 viewBox");
assert(mapSvg.includes("map-node") && mapSvg.includes("data-locid="), "map SVG missing interactive .map-node[data-locid]");
assert(mapSvg.includes("v09-vw-tail-lamp-flicker") || mapSvg.includes("radialGradient"), "map SVG missing warm lamp glow/flicker");
assert(mapSvg.includes("\u5e76\u80a9\u540c\u884c"), "map SVG missing co_walking indicator");
assert(mapSvg.includes("\u5df7\u53e3\u5c0f\u732b") || mapSvg.includes("kitten"), "map SVG missing alley kitten marker");

// 2. Procedural Home floorplan & coords checks
const procCoords = VW.getHomeRoomCoords(procPkg);
assert(procCoords.veranda && procCoords.study_nook, "getHomeRoomCoords must include procedural veranda and study_nook");
const procHomeSvg = VW.buildDynamicHomeFloorplanSvg(procPkg, procPkg.topology.locations[0]);
assert(procHomeSvg.includes('data-home-area="veranda"') && procHomeSvg.includes('data-home-area="study_nook"'), "procedural floorplan SVG missing room hotspots");

// 3. Rich Place SVG across 5 distinct spot kinds
const placeSvgs = [
  VW.buildRichPlaceSvg(procPkg, procPkg.topology.locations[0], wData, liveState),
  VW.buildRichPlaceSvg(coastalPkg, coastalPkg.topology.locations[1], wData, liveState),
  VW.buildRichPlaceSvg(coastalPkg, coastalPkg.topology.locations[2], wData, liveState),
  VW.buildRichPlaceSvg(coastalPkg, coastalPkg.topology.locations[3], wData, liveState),
  VW.buildRichPlaceSvg(coastalPkg, coastalPkg.topology.locations[4], wData, liveState)
];
assert(placeSvgs.every((s) => typeof s === "string" && s.includes("<svg") && s.length > 200), "every rich place SVG must be non-empty SVG");
assert(new Set(placeSvgs).size === 5, "each spot kind must render distinct rich SVG artwork");

// 4. Contextual Action Strip inside #selIndoorGrid
const indoorGrid = registerEl(makeMockEl("div", "selIndoorGrid"));
VW.renderPlaceContextActions(indoorGrid, {
  pkg: coastalPkg,
  wData,
  placeId: "bakery_corner",
  loc: coastalPkg.topology.locations[1],
  liveState,
  onRefresh: () => {},
  onPrefillChat: () => {}
});
const ctxMount = byId["v09PlaceContextMount"] || indoorGrid.querySelector("#v09PlaceContextMount");
assert(ctxMount && indoorGrid.innerHTML.includes("v09-vw-place-ctx"), "renderPlaceContextActions failed to mount .v09-vw-place-ctx");

// 5. Street Promenade Canvas inside #v05StreetStage
const streetStage = registerEl(makeMockEl("div", "v05StreetStage"));
const routeTrack = registerEl(makeMockEl("div", "v05RouteTrack"));
streetStage.appendChild(routeTrack);
VW.renderStreetPromenadeCanvas(streetStage, {
  pkg: coastalPkg,
  wData,
  places: coastalPkg.topology.locations.map((l) => ({ place_id: l.location_id, id: l.location_id, name: l.name, kind: l.kind })),
  curPlaceId: "bakery_corner",
  selectedStop: "old_bookshop",
  liveState,
  weather: "clear",
  onSelectStop: () => {}
});
assert(streetStage.innerHTML.includes("v05StreetSvg") && streetStage.innerHTML.includes("v05StreetSensoryLine"), "renderStreetPromenadeCanvas failed to render #v05StreetSvg and sensory line");

// 6. WorldGen Theme Cards & World Atlas Cards
const fTheme = registerEl(makeMockEl("select", "fWorldGenTheme"));
fTheme.value = "procedural";
const fSeed = registerEl(makeMockEl("input", "fWorldGenSeed"));
const wgMount = registerEl(makeMockEl("div", "worldGenThemeCardsMount"));
VW.renderWorldGenThemeCards(wgMount, "procedural", () => {});
assert(wgMount.innerHTML.includes("v09-vw-wg-card") && wgMount.querySelectorAll(".v09-vw-wg-card").length === 5, "renderWorldGenThemeCards must render 5 theme cards");

const atlasHost = registerEl(makeMockEl("div", "v07WorldGenList"));
VW.renderWorldAtlasCards(atlasHost, [
  { slug: "qing_shi", name: "\u9752\u77f3\u6e2f\u9547", theme: "procedural", active: true, locations: 8 },
  { slug: "shan_xi", name: "\u5c71\u6eaa\u6e29\u6cc9\u753a", theme: "mountain_town", active: false, locations: 9 }
], () => {});
assert(atlasHost.innerHTML.includes("v09-vw-atlas-row") && atlasHost.innerHTML.includes("data-wg-switch"), "renderWorldAtlasCards failed to render atlas row and switch button");

// 7. Sanitization of legacy "fish_market" slug in procedural packages
const scrubbedLabel = VW.safePlaceLabel("fish_market", { world: { name: "\u9752\u77f3\u6e2f\u9547" }, topology: { locations: [] } }, liveState);
assert(typeof scrubbedLabel === "string" && scrubbedLabel.length > 0, "safePlaceLabel returned empty");
assert(!scrubbedLabel.toLowerCase().includes("fish") && !scrubbedLabel.includes("\u9c7c"), "safePlaceLabel leaked forbidden token: " + scrubbedLabel);

console.log("VW_NODE_VM_OK");
`

	tmpDir := t.TempDir()
	runnerPath := filepath.Join(tmpDir, "run_vw_vm.js")
	if err := os.WriteFile(runnerPath, []byte(script), 0o644); err != nil {
		t.Fatalf("write runner js: %v", err)
	}
	cmd := exec.Command(nodeBin, runnerPath)
	cmd.Env = append(os.Environ(), "NYAIRO_VW_JS="+vwJSPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node VM suite failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "VW_NODE_VM_OK") {
		t.Fatalf("Node VM did not emit VW_NODE_VM_OK:\n%s", string(out))
	}
}

func TestV09VirtualWorldGeneratedSpotCompatibilityAndSecurity(t *testing.T) {
	t.Run("AllowedGeneratedAndBlockedSpotsUnit", func(t *testing.T) {
		topoSpots := map[string]bool{
			"tea_pavilion":      true,
			"canal_lock":        true,
			"station_plaza":     true,
			"village_square":    true,
			"moss_courtyard_99": true,
		}
		for _, okSpot := range []string{"tea_pavilion", "canal_lock", "station_plaza", "village_square", "moss_courtyard_99"} {
			if !v05IsAllowedOutdoorSpot(okSpot, topoSpots) {
				t.Fatalf("expected v05IsAllowedOutdoorSpot(%q) == true", okSpot)
			}
		}
		for _, badSpot := range []string{"", "home", "bedroom", "../etc/passwd", "chiyo_mood"} {
			if v05IsAllowedOutdoorSpot(badSpot, topoSpots) {
				t.Fatalf("expected v05IsAllowedOutdoorSpot(%q) == false", badSpot)
			}
		}
	})

	t.Run("HTTPProxyGeneratedSpotsAndRejections", func(t *testing.T) {
		mockPhone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/phone/state":
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": "phone-csrf-vw"})
			case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v05/living-town":
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":   true,
					"data": map[string]any{"applied_action": body["action"], "spot_id": body["spot_id"]},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer mockPhone.Close()

		dayPort := w46LoopbackPort(t, mockPhone.URL)
		d, baseURL, sess, client := startAuthedTestDesktop(t, dayPort)

		dayRoot := t.TempDir()
		pkgDir := filepath.Join(dayRoot, "one-day", "world-package")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatalf("mkdir world-package: %v", err)
		}
		topoJSON := `{"locations":[` +
			`{"location_id":"home","kind":"home","name":"Home"},` +
			`{"location_id":"tea_pavilion","kind":"cafe","name":"Tea Pavilion"},` +
			`{"location_id":"canal_lock","kind":"pier","name":"Canal Lock"},` +
			`{"location_id":"station_plaza","kind":"plaza","name":"Station Plaza"},` +
			`{"location_id":"village_square","kind":"plaza","name":"Village Square"}` +
			`]}`
		if err := os.WriteFile(filepath.Join(pkgDir, "topology.json"), []byte(topoJSON), 0o644); err != nil {
			t.Fatalf("write topology.json: %v", err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, "world.json"), []byte(`{"name":"Test Town","template":"procedural"}`), 0o644); err != nil {
			t.Fatalf("write world.json: %v", err)
		}
		d.cfg.DayRoot = dayRoot

		for _, spot := range []string{"tea_pavilion", "canal_lock", "station_plaza", "village_square"} {
			payload := `{"action":"pick_up_on_way_home","spot_id":"` + spot + `","item_label_cn":"\u9ea6\u82bd\u7cd6","quantity":1}`
			code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/living-town", payload)
			if code != http.StatusOK || doc["ok"] != true {
				t.Fatalf("expected spot %q accepted with 200 OK, got %d %s", spot, code, raw)
			}
		}

		rejectCases := []struct {
			name string
			body string
		}{
			{
				name: "RejectHomeOnPickup",
				body: `{"action":"pick_up_on_way_home","spot_id":"home","item_label_cn":"\u9ea6\u82bd\u7cd6","quantity":1}`,
			},
			{
				name: "RejectPathTraversal",
				body: `{"action":"pick_up_on_way_home","spot_id":"../etc/passwd","item_label_cn":"\u9ea6\u82bd\u7cd6","quantity":1}`,
			},
			{
				name: "RejectIdentitySpoofKey",
				body: `{"action":"pick_up_on_way_home","spot_id":"tea_pavilion","item_label_cn":"\u9ea6\u82bd\u7cd6","chiyo_mood":"calm"}`,
			},
		}
		for _, tc := range rejectCases {
			code, raw, _ := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v05/living-town", tc.body)
			if code != http.StatusBadRequest {
				t.Fatalf("%s: expected HTTP 400, got %d (%s)", tc.name, code, raw)
			}
		}
	})
}
