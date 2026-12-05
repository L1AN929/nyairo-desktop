/* v05-living-world.js — 0.5 立体活小镇、双人同行、心火/雾窗/藏页折条、以及床头手机局域网连接
 * 纯中文大白话、零表情符号、零内联 script、全部经 CSRF 受控伴侣网关访问。
 */
(function () {
  "use strict";

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function csrfHeaders() {
    const h = { "Content-Type": "application/json" };
    if (window.__nyairoCSRF) h["X-Nyairo-CSRF"] = String(window.__nyairoCSRF);
    return h;
  }

  async function apiGet(url) {
    const r = await fetch(url, { credentials: "same-origin" });
    return r.json();
  }

  async function apiPost(url, payload) {
    const r = await fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: csrfHeaders(),
      body: JSON.stringify(payload || {}),
    });
    const doc = await r.json().catch(() => ({ ok: false, reason: "返回解析失败" }));
    doc._httpStatus = r.status;
    return doc;
  }

  function findPhoneScrollContainer(host) {
    if (host && typeof host.closest === "function") {
      const nearest = host.closest("#v05PhoneContent");
      if (nearest) return nearest;
    }
    return (typeof document !== "undefined" && typeof document.getElementById === "function")
      ? document.getElementById("v05PhoneContent")
      : null;
  }

  function capturePhoneScrollTop(host, opts) {
    if (opts && typeof opts.preserveScrollTop === "number") {
      return opts.preserveScrollTop;
    }
    const sc = findPhoneScrollContainer(host);
    return sc ? sc.scrollTop : null;
  }

  function restorePhoneScrollTop(host, savedTop) {
    if (typeof savedTop !== "number" || savedTop <= 0) return;
    const sc = findPhoneScrollContainer(host);
    if (!sc) return;
    sc.scrollTop = savedTop;
    setTimeout(() => {
      const scLater = findPhoneScrollContainer(host);
      if (scLater) scLater.scrollTop = savedTop;
    }, 0);
  }

  function formatSpots(em) {
    if (Array.isArray(em)) return em;
    if (em && Array.isArray(em.spots)) return em.spots;
    return [];
  }

  function seasonCN(code) {
    return ({ spring: "春日", summer: "夏时", autumn: "秋意", winter: "冬景" }[String(code || "").toLowerCase()] || "");
  }

  const LEGACY_NON_VEG_RE = /(?:\u732a\u8089|\u725b\u8089|\u9e21\u8089|\u7f8a\u8089|\u9e2d\u8089|\u6392\u9aa8|\u57f9\u6839|\u706b\u817f|\u70e4\u9e2d|\u70b8\u9e21|\u725b\u8169|\u6d77\u9c9c|\u8089\u4e38|\u8089\u4e1d|\u8089\u677e|\u9999\u80a0|\u814a\u8089|\u7f8a\u6392|\u725b\u6392|\u9e21\u7fc5|\u9e21\u817f|\u8d1d\u7c7b|\u9c7c|\u867e|\u8783|\u87f9|\u9c7f|\u869d|\u86e4|\u6e14|\u0066\u0069\u0073\u0068)/i;
  const LEGACY_NON_VEG_MARKET_ID = "\u0066ish_market";

  const BASE_SPOT_LABEL_CN = {
    home: "家里",
    bakery_corner: "拐角面包房",
    old_bookshop: "旧书店",
    coin_laundromat: "投币烘衣房",
    hillside_overlook: "雾天望远镜坡",
    river_pier: "河岸渡口",
    blank_grove: "留白空坪",
  };

  const LEGACY_SPOT_FALLBACK_CN = {
    home: "家里",
    at_home: "家里",
    home_living: "家里",
    porch: "门廊",
    yard: "小院",
    room: "屋里",
    bakery: "街角面包房",
    bakery_corner: "拐角面包房",
    street_corner: "街角",
    slope_corner: "坡道转角",
    apothecary: "草药铺",
    cafe: "街角咖啡馆",
    diner: "小食堂",
    convenience_store: "街角便利店",
    convenience: "街角便利店",
    old_bookshop: "旧书店",
    bookstore: "旧书店",
    bookshop: "旧书店",
    library: "图书角",
    coin_laundromat: "投币烘衣房",
    laundromat: "投币烘衣房",
    hillside_overlook: "雾天望远镜坡",
    overlook: "半山观景台",
    viewpoint: "观景台",
    observatory: "观星台",
    park: "街心公园",
    river_pier: "河岸渡口",
    pier: "水岸栈桥",
    lakeside_pier: "湖畔栈桥",
    boat_landing: "渡船停靠点",
    riverside: "河岸漫步道",
    station: "铁路小站",
    beach: "海湾沙滩",
    lighthouse: "海岬灯塔",
    cape_lighthouse: "海岬灯塔",
    blank_grove: "留白空坪",
    grove: "留白空坪",
    shrine: "山坡神社",
    terrace_meadow: "坡地草坪",
    spring_pavilion: "泉畔凉亭",
    arcade_plaza: "骑楼小广场",
    crossing_terrace: "道口露台",
    arched_bridge_garden: "拱桥小园",
    canal_walk: "运河步道",
    hiking_trail: "林间步道",
    flower_shop: "街角花店",
    craft_shop: "手作工坊",
    home_goods_store: "生活杂货铺",
    general_store: "日用杂货店",
    barn_store: "谷仓杂货铺",
    coffee_stand: "街角咖啡亭",
    hot_spring: "温泉汤屋",
    onsen: "温泉汤屋",
    inn: "温泉旅舍",
    school: "学园",
    clinic: "诊疗所",
    town_office: "町役场",
    community_center: "社区活动馆",
    market: "朝市蔬果摊",
    farmers_market: "乡间早市",
  };

  const SPOT_TOPO_ALIAS_CANDIDATES = {
    home: ["home", "at_home", "home_living"],
    bakery_corner: ["bakery_corner", "bakery", "street_corner", "slope_corner", "cafe", "diner", "convenience_store", "convenience", "coffee_stand", "flower_shop", "craft_shop", "home_goods_store", "general_store", "barn_store"],
    old_bookshop: ["old_bookshop", "bookstore", "bookshop", "library"],
    coin_laundromat: ["coin_laundromat", "laundromat"],
    hillside_overlook: ["hillside_overlook", "overlook", "viewpoint", "observatory", "park", "hiking_trail"],
    river_pier: ["river_pier", "pier", "lakeside_pier", "boat_landing", "station", "riverside", "beach", "lighthouse", "cape_lighthouse", "canal_walk", "hot_spring", "onsen"],
    blank_grove: ["blank_grove", "grove", "terrace_meadow", "spring_pavilion", "shrine", "arcade_plaza", "crossing_terrace", "arched_bridge_garden"],
    market: ["market", LEGACY_NON_VEG_MARKET_ID, "farmers_market"],
    farmers_market: ["farmers_market", "market"],
  };

  const HOME_SPOT_IDS = {
    home: true,
    at_home: true,
    home_living: true,
    porch: true,
    yard: true,
    room: true,
  };

  const COMMERCIAL_KINDS = {
    store: true,
    shop: true,
    bakery: true,
    cafe: true,
    bookstore: true,
    bookshop: true,
    market: true,
    general_store: true,
    home_goods_store: true,
    convenience: true,
    convenience_store: true,
    flower_shop: true,
    craft_shop: true,
    laundromat: true,
    coin_laundromat: true,
    coffee_stand: true,
    barn_store: true,
    farmers_market: true,
  };

  const FALLBACK_PICKUP_SPOTS = [
    { value: "bakery_corner", label: "街角面包房" },
    { value: "old_bookshop", label: "旧书店" },
    { value: "river_pier", label: "河畔渡口" },
    { value: "coin_laundromat", label: "投币洗衣房" },
  ];

  const FALLBACK_PITFALL_SPOTS = [
    { value: "bakery_corner", label: "街角面包房" },
    { value: "old_bookshop", label: "旧书店" },
    { value: "river_pier", label: "河畔渡口" },
    { value: "coin_laundromat", label: "投币洗衣房" },
    { value: "hillside_overlook", label: "半山观景台" },
    { value: "blank_grove", label: "无名林地" },
  ];

  function getActiveWorldPkg() {
    if (typeof window !== "undefined" && window.cachedWorldPkg && window.cachedWorldPkg.topology) {
      return window.cachedWorldPkg;
    }
    try {
      if (typeof cachedWorldPkg !== "undefined" && cachedWorldPkg && cachedWorldPkg.topology) {
        return cachedWorldPkg;
      }
    } catch (_e) {}
    return null;
  }

  function getActiveTopologyLocations() {
    const pkg = getActiveWorldPkg();
    return (pkg && pkg.topology && Array.isArray(pkg.topology.locations)) ? pkg.topology.locations : [];
  }

  function isLegacyNonVegSpotId(id) {
    const k = String(id || "").trim().toLowerCase();
    return k === LEGACY_NON_VEG_MARKET_ID || /\u0066ish/.test(k);
  }

  function safeOutgoingSpotId(rawId) {
    const k = String(rawId || "").trim();
    if (!k) return "";
    if (isLegacyNonVegSpotId(k) || LEGACY_NON_VEG_RE.test(k)) return "market";
    return k;
  }

  function sanitizePlaceLabel(label, fallback) {
    const s = String(label == null ? "" : label).trim();
    if (!s) return fallback || "";
    if (LEGACY_NON_VEG_RE.test(s)) return fallback || "朝市蔬果摊";
    return s;
  }

  function findWorldLocation(rawId) {
    const locs = getActiveTopologyLocations();
    if (!locs.length) return null;
    const rawKey = String(rawId || "").trim().toLowerCase();
    if (!rawKey) return null;
    const baseKey = rawKey.split(/[/.]/)[0];

    const byId = Object.create(null);
    for (let i = 0; i < locs.length; i++) {
      const loc = locs[i];
      if (loc && loc.location_id) {
        byId[String(loc.location_id).trim().toLowerCase()] = loc;
      }
    }

    if (byId[rawKey]) return byId[rawKey];
    if (baseKey && byId[baseKey]) return byId[baseKey];

    if (isLegacyNonVegSpotId(rawKey) || rawKey === "market") {
      if (byId.market) return byId.market;
      if (byId[LEGACY_NON_VEG_MARKET_ID]) return byId[LEGACY_NON_VEG_MARKET_ID];
      for (let i = 0; i < locs.length; i++) {
        if (locs[i] && String(locs[i].kind || "").toLowerCase() === "market") return locs[i];
      }
    }

    const candidates = SPOT_TOPO_ALIAS_CANDIDATES[rawKey] || SPOT_TOPO_ALIAS_CANDIDATES[baseKey];
    if (candidates) {
      for (let i = 0; i < candidates.length; i++) {
        if (byId[candidates[i]]) return byId[candidates[i]];
      }
    }
    return null;
  }

  function resolveSpotName(id, preferMap, backendName) {
    const raw = String(id == null ? "" : id).trim();
    const key = raw.toLowerCase();
    if (!raw) return (preferMap && preferMap.default) || "镇上";

    const loc = findWorldLocation(raw);
    const nonVegFallback = (isLegacyNonVegSpotId(key) || key === "market")
      ? "朝市蔬果摊"
      : ((preferMap && preferMap[key]) || LEGACY_SPOT_FALLBACK_CN[key] || "镇上街角");

    if (loc && loc.name) {
      return sanitizePlaceLabel(loc.name, nonVegFallback);
    }
    if (isLegacyNonVegSpotId(key)) {
      return "朝市蔬果摊";
    }
    if (backendName) {
      return sanitizePlaceLabel(backendName, nonVegFallback);
    }
    if (preferMap && Object.prototype.hasOwnProperty.call(preferMap, raw)) {
      return preferMap[raw];
    }
    if (preferMap && Object.prototype.hasOwnProperty.call(preferMap, key)) {
      return preferMap[key];
    }
    if (Object.prototype.hasOwnProperty.call(BASE_SPOT_LABEL_CN, key)) {
      return BASE_SPOT_LABEL_CN[key];
    }
    if (Object.prototype.hasOwnProperty.call(LEGACY_SPOT_FALLBACK_CN, key)) {
      return LEGACY_SPOT_FALLBACK_CN[key];
    }
    const baseKey = key.split(/[/.]/)[0];
    if (baseKey && Object.prototype.hasOwnProperty.call(LEGACY_SPOT_FALLBACK_CN, baseKey)) {
      return LEGACY_SPOT_FALLBACK_CN[baseKey];
    }
    return sanitizePlaceLabel(raw, "朝市蔬果摊");
  }

  function buildDynamicSpotLabelMap(baseMap) {
    const out = {};
    const src = baseMap || BASE_SPOT_LABEL_CN;
    Object.keys(src).forEach(k => {
      out[k] = resolveSpotName(k, src);
    });
    getActiveTopologyLocations().forEach(loc => {
      if (!loc || !loc.location_id) return;
      const safeId = safeOutgoingSpotId(loc.location_id);
      if (safeId) out[safeId] = resolveSpotName(loc.location_id, src);
    });
    return out;
  }

  const SPOT_LABEL_CN = (typeof Proxy === "function")
    ? new Proxy(BASE_SPOT_LABEL_CN, {
        get: function (target, prop) {
          if (typeof prop !== "string" || (prop in Object.prototype) || prop === "then" || prop === "undefined") {
            return target[prop];
          }
          const k = prop.trim().toLowerCase();
          if (Object.prototype.hasOwnProperty.call(target, prop) ||
              Object.prototype.hasOwnProperty.call(target, k) ||
              Object.prototype.hasOwnProperty.call(LEGACY_SPOT_FALLBACK_CN, k) ||
              isLegacyNonVegSpotId(k) ||
              findWorldLocation(prop)) {
            return resolveSpotName(prop, target);
          }
          return undefined;
        },
        has: function (target, prop) {
          if (typeof prop !== "string") return prop in target;
          const k = prop.trim().toLowerCase();
          return (prop in target) || (k in target) || (k in LEGACY_SPOT_FALLBACK_CN) || isLegacyNonVegSpotId(k) || !!findWorldLocation(prop);
        },
        ownKeys: function (target) {
          return Object.keys(buildDynamicSpotLabelMap(target));
        },
        getOwnPropertyDescriptor: function (target, prop) {
          if (typeof prop !== "string") return Object.getOwnPropertyDescriptor(target, prop);
          const dyn = buildDynamicSpotLabelMap(target);
          if (Object.prototype.hasOwnProperty.call(dyn, prop)) {
            return { enumerable: true, configurable: true, value: dyn[prop] };
          }
          return undefined;
        },
      })
    : BASE_SPOT_LABEL_CN;

  function isHomeLocation(loc) {
    if (!loc) return false;
    const id = String(loc.location_id || "").trim().toLowerCase();
    const kind = String(loc.kind || "").trim().toLowerCase();
    if (!id) return true;
    return !!HOME_SPOT_IDS[id] || id.indexOf("home/") === 0 || id.indexOf("home.") === 0 || kind === "home";
  }

  function isStreetLocation(loc) {
    if (!loc) return false;
    const id = String(loc.location_id || "").trim().toLowerCase();
    const kind = String(loc.kind || "").trim().toLowerCase();
    return kind === "street" || /^(?:street_\d+|main_street|branch_street_)/.test(id);
  }

  function isCommercialLocation(loc) {
    if (!loc) return false;
    const id = String(loc.location_id || "").trim().toLowerCase();
    const kind = String(loc.kind || "").trim().toLowerCase();
    return !!COMMERCIAL_KINDS[kind] || !!COMMERCIAL_KINDS[id] || isLegacyNonVegSpotId(id);
  }

  function collectWorldPlaceOptions(mode) {
    const locs = getActiveTopologyLocations();
    const fallbacks = mode === "pickup" ? FALLBACK_PICKUP_SPOTS : FALLBACK_PITFALL_SPOTS;
    if (!locs.length) return fallbacks;

    const nonHome = locs.filter(loc => loc && loc.location_id && !isHomeLocation(loc));
    if (!nonHome.length) return fallbacks;

    let candidates = mode === "pickup"
      ? nonHome.filter(loc => !isStreetLocation(loc))
      : nonHome;
    if (!candidates.length) candidates = nonHome;

    const sorted = candidates.slice().sort((a, b) => {
      const aScore = isCommercialLocation(a) ? 0 : (isStreetLocation(a) ? 2 : 1);
      const bScore = isCommercialLocation(b) ? 0 : (isStreetLocation(b) ? 2 : 1);
      return aScore - bScore;
    });

    const seen = Object.create(null);
    const out = [];
    for (let i = 0; i < sorted.length; i++) {
      const loc = sorted[i];
      const val = safeOutgoingSpotId(loc.location_id);
      if (!val || seen[val]) continue;
      seen[val] = true;
      const lbl = resolveSpotName(loc.location_id, BASE_SPOT_LABEL_CN, loc.name);
      out.push({ value: val, label: lbl || val });
    }
    return out.length ? out : fallbacks;
  }

  function buildPlaceOptionsHtml(mode) {
    return collectWorldPlaceOptions(mode).map(opt =>
      '<option value="' + esc(opt.value) + '">' + esc(opt.label) + '</option>'
    ).join("");
  }

  function defaultPlaceOptionValue(mode) {
    const opts = collectWorldPlaceOptions(mode);
    return (opts[0] && opts[0].value) || "bakery_corner";
  }

  function notifyLivingWorldUpdated(endpoint, payload, res) {
    try {
      if (typeof window !== "undefined" &&
          window.NyairoVirtualWorld &&
          typeof window.NyairoVirtualWorld.invalidateLiveState === "function") {
        window.NyairoVirtualWorld.invalidateLiveState();
      }
    } catch (_e) {}
    const detail = {
      endpoint: String(endpoint || ""),
      action: String((payload && (payload.action || payload.op)) || ""),
      ok: true,
      response: res || null,
    };
    try {
      if (typeof CustomEvent === "function") {
        if (typeof document !== "undefined" && document && typeof document.dispatchEvent === "function") {
          document.dispatchEvent(new CustomEvent("nyairo:living-world-updated", { detail: detail, bubbles: true }));
        }
        if (typeof window !== "undefined" && window && typeof window.dispatchEvent === "function" && window !== document) {
          window.dispatchEvent(new CustomEvent("nyairo:living-world-updated", { detail: detail }));
        }
      }
    } catch (_e2) {}
  }

  const ZONE_LABEL_CN = {
    desk: "书桌一角",
    window_sill: "东窗窗台",
    bedside: "床头小几",
    hearth_table: "餐桌茶台",
    entryway_shelf: "玄关木架",
  };

  const ZONE_ORDER = ["desk", "window_sill", "bedside", "hearth_table", "entryway_shelf"];

  const EVENT_KIND_CN = {
    patina: "用出温润包浆",
    mended: "动手修补妥当",
    gifted: "留作纪念珍藏",
    retired_gently: "温柔收起告别",
  };

  const DECISION_LABEL_CN = {
    accept_as_proposed: "照这样摆",
    compromise_middle: "折中摆法",
    keep_current_gently: "还是先不动",
  };

  function companionName() {
    if (typeof window.getIdentityName === "function") {
      const n = String(window.getIdentityName() || "").trim();
      if (n) return n;
    }
    if (window.Ident && typeof window.Ident.name === "string" && window.Ident.name.trim()) {
      return window.Ident.name.trim();
    }
    return "TA";
  }

  function sideLabelCN(side) {
    const s = String(side || "").toLowerCase();
    if (s === "subject" || s === "ta") return companionName();
    if (s === "partner" || s === "user") return "我";
    if (s === "town" || s === "regular" || s === "neighbor" || s === "starter") return "镇上街坊";
    return s ? String(side) : "小镇访客";
  }

  function zoneLabelCN(zone) {
    return ZONE_LABEL_CN[String(zone || "")] || String(zone || "屋里一角");
  }

  function zoneOptionsHtml(selectedZone) {
    return ZONE_ORDER.map(z =>
      '<option value="' + esc(z) + '"' + (z === selectedZone ? ' selected' : '') + '>' + esc(ZONE_LABEL_CN[z] || z) + '</option>'
    ).join("");
  }

  function extractList(raw, keys) {
    if (Array.isArray(raw)) return raw;
    if (raw && typeof raw === "object") {
      for (let i = 0; i < keys.length; i++) {
        if (Array.isArray(raw[keys[i]])) return raw[keys[i]];
      }
    }
    return [];
  }

  function triggerPngDownloadFromBase64(b64, filename) {
    const clean = String(b64 || "").replace(/^data:image\/png;base64,/i, "").replace(/\s+/g, "");
    if (!clean) return false;
    try {
      const bin = window.atob(clean);
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      const blob = new Blob([bytes], { type: "image/png" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename || "nyairo-postcard.png";
      a.style.display = "none";
      document.body.appendChild(a);
      a.click();
      setTimeout(() => {
        try { document.body.removeChild(a); } catch (e) {}
        try { URL.revokeObjectURL(url); } catch (e) {}
      }, 1500);
      return true;
    } catch (e) {
      return false;
    }
  }

  function seasonalFrostDefaults(season) {
    switch (String(season || "").toLowerCase()) {
      case "winter":
        return { weather: "cold_crisp", temp_c: 5.5, hint: "冬景玻璃最易凝雾，哈气字迹留存更久" };
      case "autumn":
        return { weather: "breezy_cool", temp_c: 11.5, hint: "秋意傍晚微凉易起薄雾，留痕清透适中" };
      case "spring":
        return { weather: "morning_cool", temp_c: 11.0, hint: "春日清晨微凉时起薄雾，日出后散得轻快" };
      case "summer":
        return { weather: "rain", temp_c: 10.5, hint: "夏时多在雨后微凉时凝薄雾，晴日下散得更快" };
      default:
        return { weather: "breezy_cool", temp_c: 9.0, hint: "天凉或微雨时玻璃更容易凝起一层轻雾" };
    }
  }

  async function renderLivingTownCard(host, opts) {
    if (!host) return;
    const savedScroll = capturePhoneScrollTop(host, opts);
    if (host.dataset.v05CardRendered !== "1") {
      host.innerHTML = '<div class="v05-phone-item"><div class="v05-phone-item-t">立体小镇与双人同行</div><div class="v05-phone-item-b">正在读取小镇海拔、熟人街坊和位置...</div></div>';
    }
    let doc;
    try {
      doc = await apiGet("/api/v05/living-town");
    } catch (e) {
      doc = { ok: false, available: false, reason: "读取小镇近况失败" };
    }
    const scrollBeforeSwap = capturePhoneScrollTop(host, opts);
    const targetScroll = (typeof savedScroll === "number" && savedScroll > 0) ? savedScroll : scrollBeforeSwap;
    if (!doc || !doc.ok) {
      host.innerHTML =
        '<div class="v05-phone-item">' +
          '<div class="v05-phone-item-t">立体小镇与双人同行</div>' +
          '<div class="v05-phone-item-b">' + esc((doc && doc.reason) || "生活后台未连接，启动后就能看到海拔、熟人与巷口小猫。") + '</div>' +
        '</div>';
      host.dataset.v05CardRendered = "1";
      restorePhoneScrollTop(host, targetScroll);
      return;
    }

    const d = doc.data || doc;
    const spots = formatSpots(d.elevation_map);
    const pp = d.partner_presence || {};
    const tp = d.ta_presence || {};
    const kit = d.alley_kitten || {};
    const spec = d.rare_spectacle || null;
    const regs = Array.isArray(d.regulars) ? d.regulars : [];
    const cb = d.chalkboard_and_favors || {};
    const reunion = d.umbrella_reunion || {};
    const ss = d.season_solar || {};
    const st = ss.solar_term || {};
    const mc = ss.microclimate || {};
    const gs = d.ground_strata || {};
    const blankGrove = (d.third_spaces && d.third_spaces.blank_grove) || {};
    const regTweaks = ss.regular_seasonal_tweaks || {};
    const soundScentMap = extractList(d.sound_scent_map, ["spots", "items"]);
    const driftingBooks = extractList(d.drifting_bookbox, ["books", "items"]);
    const bulletinNotices = extractList(d.bulletin_followups, ["notices", "items"]);

    const sLabel = ss.season_label_cn || seasonCN(ss.season) || "当季";
    const termName = st.term_name_cn || cb.solar_term_name_cn || "";
    const termCountdown = st.is_term_day
      ? "今日交节"
      : ((st.next_term_name_cn && st.days_until_next_term != null) ? ("距" + st.next_term_name_cn + "还有 " + st.days_until_next_term + " 天") : "");
    const sunWin = mc.sunlight_window || "";
    const phenNote = st.phenology_note_cn || ss.compact_context_cue_cn || "";
    const groveTone = gs.seasonal_tone_cn || blankGrove.seasonal_tone_cn || mc.blank_grove_tone_cn || "";
    const dinerSpecial = cb.seasonal_special_cn || mc.diner_seasonal_special_cn || "";

    const seasonHeaderBlock = (termName || phenNote || sunWin || groveTone || dinerSpecial)
      ? ('<div class="v05-lw-callout" style="margin-bottom:8px">' +
          '<div><strong>今日时令与二十四节气：</strong>' + esc(sLabel) +
            (termName ? (' · ' + esc(termName)) : '') +
            (termCountdown ? ('（' + esc(termCountdown) + '）') : '') +
            (sunWin ? (' ｜ 日照 ' + esc(sunWin)) : '') +
          '</div>' +
          (phenNote ? ('<div class="v05-lw-muted" style="margin-top:2px">' + esc(phenNote) + '</div>') : '') +
          (groveTone ? ('<div class="v05-lw-muted" style="margin-top:2px">留白空坪：' + esc(groveTone) + '</div>') : '') +
          (dinerSpecial ? ('<div class="v05-lw-accent-warm" style="margin-top:2px">小食堂应季：' + esc(dinerSpecial) + '</div>') : '') +
        '</div>')
      : '';

    const activeSpotId = pp.location_id || tp.location_id || "home";
    const curSensory = soundScentMap.find(x => x && x.spot_id === activeSpotId) || soundScentMap[0] || null;
    const otherSensory = soundScentMap.filter(x => x && (!curSensory || x.spot_id !== curSensory.spot_id));
    const soundScentBlock = curSensory
      ? ('<div class="v05-lw-sensory">' +
          '<div><strong>闭眼听街景·声音与气味地图</strong>（此刻在' + esc(resolveSpotName(curSensory.spot_id, BASE_SPOT_LABEL_CN, curSensory.name_cn)) + '）</div>' +
          '<div style="margin-top:3px"><strong>闻到：</strong>' + esc(curSensory.scent_cn || "淡淡的微风气味") + '</div>' +
          '<div style="margin-top:2px"><strong>听到：</strong>' + esc(curSensory.sound_cn || "街巷安安静静的") + '</div>' +
          '<div class="v05-lw-muted" style="margin-top:2px"><strong>风感：</strong>' + esc(curSensory.tactile_air_cn || "空气舒爽柔和") + '</div>' +
          (otherSensory.length
            ? ('<details style="margin-top:5px">' +
                '<summary class="v05-lw-accent-sage" style="cursor:pointer">展开听听镇上另外 ' + otherSensory.length + ' 处街景</summary>' +
                '<div style="margin-top:4px">' +
                  otherSensory.map(sp =>
                    '<div class="v05-lw-row">' +
                      '<div><strong>' + esc(resolveSpotName(sp.spot_id, BASE_SPOT_LABEL_CN, sp.name_cn)) + '</strong></div>' +
                      '<div class="v05-lw-muted">气味：' + esc(sp.scent_cn || "") + '</div>' +
                      '<div class="v05-lw-muted">声音：' + esc(sp.sound_cn || "") + '</div>' +
                      '<div class="v05-lw-muted">空气：' + esc(sp.tactile_air_cn || "") + '</div>' +
                    '</div>'
                  ).join("") +
                '</div>' +
              '</details>')
            : '') +
        '</div>')
      : '';

    const spotNameMap = Object.assign({}, SPOT_LABEL_CN);
    spots.forEach(sp => {
      if (sp && sp.spot_id) {
        const safeSid = safeOutgoingSpotId(sp.spot_id) || sp.spot_id;
        spotNameMap[safeSid] = resolveSpotName(sp.spot_id, BASE_SPOT_LABEL_CN, sp.name_cn);
      }
    });
    const bookSpotOpts = Object.keys(spotNameMap).map(sid => {
      const safeSid = safeOutgoingSpotId(sid) || sid;
      return '<option value="' + esc(safeSid) + '"' + (safeSid === "old_bookshop" ? ' selected' : '') + '>' + esc(spotNameMap[sid]) + '</option>';
    }).join("");

    const bookRows = driftingBooks.length
      ? driftingBooks.slice(-6).map(bk => {
          const bid = String((bk && bk.book_id) || "");
          const borrowed = String((bk && bk.status) || "IN_BOX").toUpperCase() === "BORROWED";
          const mnotes = Array.isArray(bk && bk.margin_notes) ? bk.margin_notes : [];
          const mnotesHtml = mnotes.length
            ? ('<div class="v05-lw-quote">' +
                mnotes.slice(-3).map(mn => {
                  const txt = (typeof mn === "string") ? mn : (mn.margin_note_cn || mn.note_cn || mn.text || "");
                  const whoSide = (typeof mn === "object" && mn) ? (mn.author_side || mn.side || mn.reader_side || "") : "";
                  return '<div class="v05-lw-muted">页边批注' + (whoSide ? ('（' + esc(sideLabelCN(whoSide)) + '）') : '') + '：' + esc(txt) + '</div>';
                }).join("") +
              '</div>')
            : '';
          return '<div class="v05-lw-row">' +
            '<div><strong>《' + esc(bk.book_title || "无名小册") + '》</strong> · ' +
              esc(borrowed ? "已借走细读" : "安放书箱中") + ' · ' +
              esc(bk.spot_id ? resolveSpotName(bk.spot_id, spotNameMap) : "旧书店") +
              (bk.left_by_side ? ('（' + esc(sideLabelCN(bk.left_by_side)) + '留下）') : '') +
            '</div>' +
            (bk.slip_note_cn ? '<div class="v05-lw-muted" style="margin-top:2px">扉页小笺：' + esc(bk.slip_note_cn) + '</div>' : '') +
            mnotesHtml +
            (bid
              ? ('<div class="v05-lw-controls">' +
                  (!borrowed ? '<button type="button" class="v05-btn-sm" data-v05lt-book-borrow="' + esc(bid) + '">借走翻翻</button>' : '') +
                  '<input data-v05lt-book-note="' + esc(bid) + '" maxlength="160" placeholder="写一句轻悄悄的页边批注..." style="flex:1;min-width:120px">' +
                  '<button type="button" class="v05-btn-sm" data-v05lt-book-return="' + esc(bid) + '">' + (borrowed ? "还回书箱并留批注" : "留批注放回") + '</button>' +
                '</div>')
              : '') +
          '</div>';
        }).join("")
      : '<div class="v05-lw-muted" style="margin-top:3px">书箱里这会儿空着，可以放进一本旧书和扉页小笺。</div>';

    const noticeRows = bulletinNotices.length
      ? bulletinNotices.slice(-5).map(nt => {
          const fups = Array.isArray(nt && nt.followups) ? nt.followups : [];
          return '<div class="v05-lw-row">' +
            '<div><strong>' + esc(nt.title_cn || nt.notice_id || "镇上布告") + '</strong></div>' +
            (fups.length
              ? fups.slice(-4).map(fu => {
                  const txt = (typeof fu === "string") ? fu : (fu.followup_cn || fu.note_cn || fu.text || "");
                  const whoSide = (typeof fu === "object" && fu) ? (fu.author_side || fu.side || "") : "";
                  return '<div class="v05-lw-muted" style="margin-top:2px;padding-left:6px">- ' + (whoSide ? ('[' + esc(sideLabelCN(whoSide)) + '] ') : '') + esc(txt) + '</div>';
                }).join("")
              : '<div class="v05-lw-muted" style="margin-top:2px">还没有新后续，欢迎顺手贴一句。</div>') +
          '</div>';
        }).join("")
      : '<div class="v05-lw-muted" style="margin-top:3px">布告栏还没贴出新的街坊故事。</div>';

    const noticeOpts = bulletinNotices.map(nt =>
      '<option value="' + esc(nt.notice_id || "") + '">续写：' + esc(nt.title_cn || nt.notice_id || "布告") + '</option>'
    ).join("") + '<option value="__new__">新贴一条布告话题</option>';

    const spotOpts = spots.map(sp => {
      const sid = safeOutgoingSpotId(sp.spot_id) || sp.spot_id;
      const lbl = resolveSpotName(sp.spot_id, BASE_SPOT_LABEL_CN, sp.name_cn);
      return '<option value="' + esc(sid) + '"' + (sp.spot_id === pp.location_id ? ' selected' : '') + '>' +
        esc(lbl || sid) + '（海拔 ' + esc(sp.elevation_m || 0) + 'm）' +
      '</option>';
    }).join("");

    const ppLocLabel = (pp.location_id ? resolveSpotName(pp.location_id, BASE_SPOT_LABEL_CN, pp.location_name_cn) : sanitizePlaceLabel(pp.location_name_cn)) || "屋里";
    const tpLocLabel = (tp.location_id ? resolveSpotName(tp.location_id, BASE_SPOT_LABEL_CN, tp.location_name_cn) : sanitizePlaceLabel(tp.location_name_cn)) || "屋里";

    const regRows = regs.slice(0, 5).map(rg => {
      const seasonalItem = rg.seasonal_item_cn || regTweaks[rg.regular_id] || "";
      return '<div class="v05-lw-row">' +
        '<div><strong>' + esc(rg.name_cn) + '</strong> · ' + esc(rg.current_spot_name_cn || "镇上") +
        '（' + esc(rg.familiarity_status || "点头之交") + '）</div>' +
        '<div class="v05-lw-muted" style="margin-top:2px">' + esc(rg.living_scene_cn || rg.schedule_note_cn || "") + '</div>' +
        (seasonalItem ? '<div class="v05-lw-accent-sage" style="margin-top:2px">应季风物：' + esc(seasonalItem) + '</div>' : '') +
        (rg.unlocked_courtesy_cn ? '<div class="v05-lw-accent-warm" style="margin-top:2px">熟脸人情：' + esc(rg.unlocked_courtesy_cn) + '</div>' : '') +
        '<div style="margin-top:4px">' +
          '<button type="button" class="v05-btn-sm" data-v05lt-favor="' + esc(rg.regular_id) + '">顺手帮个忙 / 还伞</button>' +
        '</div>' +
      '</div>';
    }).join("");

    const who = companionName();
    host.innerHTML =
      '<div class="v05-phone-item" id="v05LivingTownCard">' +
        '<div class="v05-phone-item-t">立体活小镇 · 双人同行</div>' +
        '<div class="v05-phone-item-b">' +
          seasonHeaderBlock +
          '<div><strong>我在：</strong>' + esc(ppLocLabel) +
            '（' + esc(pp.status === "walking_together" ? ("正与 " + who + " 并肩同行") : (pp.status === "in_town" ? "在镇上散步" : "屋里")) + '）' +
            ' ｜ <strong>' + esc(who) + ' 在：</strong>' + esc(tpLocLabel) + '</div>' +
          (reunion.triggered ? '<div class="v05-lw-accent-warm" style="margin-top:3px">雨天半路撞伞汇合了：' + esc(reunion.note_cn || "撑着同一把伞往回走") + '</div>' : '') +
          (spec && spec.title_cn ? '<div class="v05-lw-accent-sage" style="margin-top:3px">今日偶遇奇景：<strong>' + esc(spec.title_cn) + '</strong> — ' + esc(spec.description_cn || "") + '</div>' : '<div class="v05-lw-muted" style="margin-top:3px">今天镇上安安静静的，没有罕见异象。</div>') +
          soundScentBlock +
          '<div class="v05-lw-controls" style="margin-top:8px">' +
            '<select id="v05LtSpotSel">' + spotOpts + '</select>' +
            '<label class="v05-lw-check"><input type="checkbox" id="v05LtUmbrella"' + (pp.bringing_umbrella ? ' checked' : '') + '> 带伞</label>' +
            '<button type="button" class="v05-btn-sm" id="v05LtMoveBtn">我过去这儿</button>' +
            '<button type="button" class="v05-btn-sm" id="v05LtInviteBtn">约 ' + esc(who) + ' 顺路同行</button>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>第三空间随便逛：</strong></div>' +
            '<div class="v05-lw-controls">' +
              '<button type="button" class="v05-btn-sm" data-v05lt-third="coin_laundromat">' + esc(resolveSpotName("coin_laundromat", BASE_SPOT_LABEL_CN)) + '</button>' +
              '<button type="button" class="v05-btn-sm" data-v05lt-third="hillside_overlook">' + esc(resolveSpotName("hillside_overlook", BASE_SPOT_LABEL_CN)) + '</button>' +
              '<button type="button" class="v05-btn-sm" data-v05lt-third="river_pier">' + esc(findWorldLocation("river_pier") ? resolveSpotName("river_pier", BASE_SPOT_LABEL_CN) : "河岸渡口长椅") + '</button>' +
              (cb.rainy_half_price_bag_available && !cb.surplus_bag_already_claimed_today
                ? '<button type="button" class="v05-btn-sm" id="v05LtSurplusBtn">领雨夜半价面包袋</button>' : '') +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>巷口小猫：</strong>' + esc(kit.nickname || kit.stage_label_cn || "巴掌大奶猫") +
              '（已喂 ' + esc(kit.feeding_count || 0) + ' 次 · 常在' + esc((kit.last_seen_spot ? resolveSpotName(kit.last_seen_spot, BASE_SPOT_LABEL_CN, kit.last_seen_spot_name_cn) : kit.last_seen_spot_name_cn) || "空坪") + '）</div>' +
            '<div class="v05-lw-muted">' + esc(kit.appearance_cn || "") + '</div>' +
            '<div class="v05-lw-controls">' +
              '<input id="v05LtKittenNick" placeholder="给小猫起个顺口名字（可选）" value="' + esc(kit.nickname || "") + '" style="flex:1;min-width:120px">' +
              '<button type="button" class="v05-btn-sm" id="v05LtFeedKittenBtn">喂小猫</button>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>小镇漂流书箱（' + driftingBooks.length + ' 本）：</strong></div>' +
            bookRows +
            '<div class="v05-lw-controls" style="margin-top:5px">' +
              '<input id="v05LtBookTitle" maxlength="60" placeholder="放进一本旧书（书名）" style="width:125px">' +
              '<select id="v05LtBookSpot">' + bookSpotOpts + '</select>' +
              '<input id="v05LtBookSlip" maxlength="160" placeholder="夹在扉页的小笺..." style="flex:1;min-width:120px">' +
              '<button type="button" class="v05-btn-sm" id="v05LtLeaveBookBtn">放进漂流书箱</button>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>小镇布告栏后续（' + bulletinNotices.length + ' 条故事）：</strong></div>' +
            noticeRows +
            '<div class="v05-lw-controls" style="margin-top:5px">' +
              '<select id="v05LtNoticeSel">' + noticeOpts + '</select>' +
              '<input id="v05LtNoticeTitle" maxlength="60" placeholder="新布告标题（续写可留空）" style="width:130px">' +
              '<input id="v05LtNoticeBody" maxlength="180" placeholder="贴一句温暖的街坊后续..." style="flex:1;min-width:130px">' +
              '<button type="button" class="v05-btn-sm" id="v05LtPostNoticeBtn">贴上后续</button>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>镇上熟人（' + regs.length + ' 位）：</strong></div>' +
            regRows +
          '</div>' +
          '<div id="v05LtWave46Mount"></div>' +
          '<div id="v05LtFeedback" class="v05-lw-feedback"></div>' +
        '</div>' +
      '</div>';
    if (window.NyairoV05LivingWorld && typeof window.NyairoV05LivingWorld._w46MountLivingTown === 'function') {
      host._w46LtPromise = window.NyairoV05LivingWorld._w46MountLivingTown({
        host: host,
        regs: regs,
        opts: opts,
        esc: esc,
        apiGet: apiGet,
        apiPost: apiPost,
        reload: function () { return renderLivingTownCard(host, opts); }
      });
    }

    host.dataset.v05CardRendered = "1";
    restorePhoneScrollTop(host, targetScroll);

    const fb = host.querySelector("#v05LtFeedback");
    const runAndReload = async (payload, okMsg) => {
      const prevTop = capturePhoneScrollTop(host);
      if (fb) fb.textContent = "正在记录...";
      const res = await apiPost("/api/v05/living-town", payload);
      if (!res || !res.ok) {
        if (fb) fb.textContent = "没办成：" + ((res && (res.reason || res.detail || res.error)) || "稍后再试");
        return;
      }
      notifyLivingWorldUpdated("/api/v05/living-town", payload, res);
      const rcpt = res.action_receipt || (res.data && res.data.action_receipt) || {};
      const msg = rcpt.reply_hint || rcpt.note_cn || rcpt.summary_cn || okMsg;
      await renderLivingTownCard(host, { preserveScrollTop: prevTop });
      const fb2 = host.querySelector("#v05LtFeedback");
      if (fb2) fb2.textContent = msg;
      restorePhoneScrollTop(host, prevTop);
    };

    const moveBtn = host.querySelector("#v05LtMoveBtn");
    if (moveBtn) moveBtn.addEventListener("click", () => {
      const sel = host.querySelector("#v05LtSpotSel");
      const umb = host.querySelector("#v05LtUmbrella");
      runAndReload({
        action: "move_partner_to_spot",
        target_spot_id: sel ? sel.value : "home",
        bringing_umbrella: !!(umb && umb.checked),
      }, "已更新你在镇上的落脚点。");
    });

    const invBtn = host.querySelector("#v05LtInviteBtn");
    if (invBtn) invBtn.addEventListener("click", () => {
      const sel = host.querySelector("#v05LtSpotSel");
      const umb = host.querySelector("#v05LtUmbrella");
      runAndReload({
        action: "invite_walk_together",
        target_spot_id: sel ? sel.value : "hillside_overlook",
        bringing_umbrella: !!(umb && umb.checked),
      }, "已向 " + who + " 发出顺路同行邀请。");
    });

    host.querySelectorAll("[data-v05lt-third]").forEach(btn => {
      btn.addEventListener("click", () => {
        runAndReload({
          action: "visit_third_space",
          spot_id: btn.getAttribute("data-v05lt-third"),
          note_cn: "顺路过来坐了一会儿",
        }, "去第三空间晃了一圈。");
      });
    });

    const surBtn = host.querySelector("#v05LtSurplusBtn");
    if (surBtn) surBtn.addEventListener("click", () => {
      runAndReload({ action: "claim_surplus_bag" }, "拎回一袋热乎的雨夜半价面包。");
    });

    const kitBtn = host.querySelector("#v05LtFeedKittenBtn");
    if (kitBtn) kitBtn.addEventListener("click", () => {
      const nickEl = host.querySelector("#v05LtKittenNick");
      const payload = { action: "greet_or_feed_kitten", interaction_kind: "feed", note_cn: "顺手给小猫留了口吃的" };
      if (nickEl && nickEl.value.trim()) payload.nickname = nickEl.value.trim();
      runAndReload(payload, "小猫过来蹭了蹭手背。");
    });

    const leaveBookBtn = host.querySelector("#v05LtLeaveBookBtn");
    if (leaveBookBtn) leaveBookBtn.addEventListener("click", () => {
      const title = ((host.querySelector("#v05LtBookTitle") || {}).value || "").trim();
      const slip = ((host.querySelector("#v05LtBookSlip") || {}).value || "").trim();
      const spot = ((host.querySelector("#v05LtBookSpot") || {}).value || "old_bookshop").trim();
      if (!title || !slip) {
        if (fb) fb.textContent = "先写好书名和夹在扉页的小笺吧。";
        return;
      }
      runAndReload({
        action: "leave_drifting_book",
        book_title: title,
        slip_note_cn: slip,
        spot_id: spot,
      }, "已经把《" + title + "》和扉页小笺放进漂流书箱了。");
    });

    host.querySelectorAll("[data-v05lt-book-borrow]").forEach(btn => {
      btn.addEventListener("click", () => {
        const bid = btn.getAttribute("data-v05lt-book-borrow") || "";
        if (!bid) return;
        runAndReload({
          action: "borrow_or_annotate_drifting_book",
          book_id: bid,
          op: "borrow",
        }, "从漂流书箱借走了这本书，慢慢翻看。");
      });
    });

    host.querySelectorAll("[data-v05lt-book-return]").forEach(btn => {
      btn.addEventListener("click", () => {
        const bid = btn.getAttribute("data-v05lt-book-return") || "";
        if (!bid) return;
        const inp = host.querySelector('[data-v05lt-book-note="' + bid.replace(/"/g, "") + '"]');
        const mnote = inp ? inp.value.trim() : "";
        const payload = {
          action: "borrow_or_annotate_drifting_book",
          book_id: bid,
          op: "return_with_note",
        };
        if (mnote) payload.margin_note_cn = mnote;
        runAndReload(payload, mnote ? "已把页边批注留在书里并放回书箱。" : "已经把书稳妥放回漂流书箱。");
      });
    });

    const postNoticeBtn = host.querySelector("#v05LtPostNoticeBtn");
    if (postNoticeBtn) postNoticeBtn.addEventListener("click", () => {
      const selVal = ((host.querySelector("#v05LtNoticeSel") || {}).value || "").trim();
      const title = ((host.querySelector("#v05LtNoticeTitle") || {}).value || "").trim();
      const body = ((host.querySelector("#v05LtNoticeBody") || {}).value || "").trim();
      if (!body) {
        if (fb) fb.textContent = "先写一句想贴在布告栏上的后续吧。";
        return;
      }
      const payload = { action: "post_bulletin_followup", followup_cn: body };
      if (selVal && selVal !== "__new__") {
        payload.notice_id = selVal;
      } else if (title) {
        payload.title_cn = title;
      }
      runAndReload(payload, "已经把新后续贴上小镇布告栏了。");
    });

    host.querySelectorAll("[data-v05lt-favor]").forEach(btn => {
      btn.addEventListener("click", () => {
        runAndReload({
          action: "log_neighbor_favor",
          regular_id: btn.getAttribute("data-v05lt-favor"),
          favor_kind: "return_umbrella",
          note_cn: "顺路搭了把手",
        }, "街坊笑着道了谢，人情又厚了一层。");
      });
    });
  }

  async function renderInnerSparkCard(host, opts) {
    if (!host) return;
    const savedScroll = capturePhoneScrollTop(host, opts);
    if (host.dataset.v05CardRendered !== "1") {
      host.innerHTML = '<div class="v05-phone-item"><div class="v05-phone-item-t">心火、雾窗留言与藏页折条</div><div class="v05-phone-item-b">正在读取屋里的小念想与伏笔...</div></div>';
    }
    let doc;
    try {
      doc = await apiGet("/api/v05/inner-spark");
    } catch (e) {
      doc = { ok: false, available: false, reason: "读取心火模块失败" };
    }
    const scrollBeforeSwap = capturePhoneScrollTop(host, opts);
    const targetScroll = (typeof savedScroll === "number" && savedScroll > 0) ? savedScroll : scrollBeforeSwap;
    if (!doc || !doc.ok) {
      host.innerHTML =
        '<div class="v05-phone-item">' +
          '<div class="v05-phone-item-t">心火、雾窗留言与藏页折条</div>' +
          '<div class="v05-phone-item-b">' + esc((doc && doc.reason) || "生活后台暂未连接。") + '</div>' +
        '</div>' +
        '<div id="v05HomeCraftSubHost" style="margin-top:8px"></div>';
      host.dataset.v05CardRendered = "1";
      await renderHomeCraftCard(host.querySelector("#v05HomeCraftSubHost"), null, { preserveScrollTop: targetScroll });
      restorePhoneScrollTop(host, targetScroll);
      return;
    }

    const d = doc.data || doc;
    const desires = (d.desires && Array.isArray(d.desires.items)) ? d.desires.items : [];
    const sw = d.sleep_wake_state || {};
    const md = sw.morning_dream || null;
    const wf = d.window_frost || null;
    const books = Array.isArray(d.foreshadow_books) ? d.foreshadow_books : [];
    const sparks = Array.isArray(d.recent_chemistry_sparks) ? d.recent_chemistry_sparks : [];
    const ss = d.season_solar || {};
    const st = ss.solar_term || {};
    const mc = ss.microclimate || {};
    const curSeason = ss.season || (wf && wf.season) || "";
    const frostDef = seasonalFrostDefaults(curSeason);
    const meltMul = (wf && wf.frost_melt_multiplier != null)
      ? wf.frost_melt_multiplier
      : (ss.frost_melt_multiplier != null ? ss.frost_melt_multiplier : mc.frost_melt_multiplier);
    const termLabel = (wf && wf.solar_term_name_cn) || ss.solar_term_name_cn || st.term_name_cn || "";
    const frostSeasonHint = frostDef.hint +
      (meltMul != null ? ("（消融速率约 " + Number(meltMul).toFixed(2) + "x）") : "") +
      (termLabel ? (" · 节气 " + termLabel) : "");
    const sparkSeasonNote = ss.seasonal_spark_note_cn || "";

    const who = companionName();
    const desireRows = desires.length
      ? desires.slice(-4).map(it =>
          '<div class="v05-lw-row">' +
            '<div>[' + esc(it.layer === "micro_craving" ? "微念" : (it.layer === "mid_itch" ? "近念" : "长念")) + '] ' + esc(it.text) + '</div>' +
            (it.partner_note ? '<div class="v05-lw-muted">我的回应：' + esc(it.partner_note) + '</div>' : '') +
            '<div class="v05-lw-controls">' +
              '<input data-v05sp-reply-in="' + esc(it.desire_id) + '" placeholder="轻轻搭一句（不替 ' + esc(who) + ' 做决定）" style="flex:1">' +
              '<button type="button" class="v05-btn-sm" data-v05sp-reply-btn="' + esc(it.desire_id) + '">回应</button>' +
            '</div>' +
          '</div>'
        ).join("")
      : '<div class="v05-lw-muted">' + esc(who) + ' 目前没有公开挂出来的小念想，安安静静过日子中。</div>';

    const bookRows = books.length
      ? books.slice(-3).map(bk => {
          const rev = Array.isArray(bk.revealed_notes) ? bk.revealed_notes : [];
          return '<div class="v05-lw-row">' +
            '<strong>《' + esc(bk.book_title) + '》</strong> 读到第 ' + esc(bk.current_page || 0) + ' 页' +
            (rev.length ? ' · 已翻出 ' + rev.length + ' 张折纸条：' + esc(rev[rev.length - 1].note_text || "") : ' · 后面还没翻到的页码保持防剧透') +
          '</div>';
        }).join("")
      : '<div class="v05-lw-muted">还没在书页里藏过折纸条。</div>';

    const frostDesc = (wf && !wf.melted && wf.text)
      ? ('玻璃上留着：「' + esc(wf.text) + '」（清晰度约 ' + Math.round((wf.visibility_ratio || 1) * 100) + '%，天亮回暖会自然化掉）')
      : '窗玻璃现在干干净净的，凉下来时可以哈口气写一句短话。';

    const dreamDesc = (md && md.fragment_cn && md.status !== "faded_by_noon")
      ? (esc(who) + ' 分享了今早一点零碎梦影：「' + esc(md.fragment_cn) + '」')
      : '今早睡得挺沉，没有分享出来的零碎梦。';

    host.innerHTML =
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-t">心火小愿望 · 雾窗 · 书页延迟伏笔</div>' +
        '<div class="v05-phone-item-b">' +
          (sparkSeasonNote ? '<div class="v05-lw-muted" style="margin-bottom:5px">' + esc(sparkSeasonNote) + '</div>' : '') +
          '<div><strong>晨梦余韵：</strong>' + dreamDesc + '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>雾窗哈气留言：</strong></div>' +
            '<div class="v05-lw-muted">' + frostDesc + '</div>' +
            '<div class="v05-lw-muted" style="font-size:11.5px;margin-top:2px">' + esc(frostSeasonHint) + '</div>' +
            '<div class="v05-lw-controls">' +
              '<input id="v05SpFrostInput" maxlength="40" placeholder="在雾气玻璃上写一句短话..." style="flex:1">' +
              '<button type="button" class="v05-btn-sm" id="v05SpFrostBtn">写上窗</button>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>书页延迟伏笔（翻到那一页才拆开）：</strong></div>' +
            bookRows +
            '<div class="v05-lw-controls" style="margin-top:5px">' +
              '<input id="v05SpBookTitle" placeholder="书名（如 海边旧书）" style="width:115px">' +
              '<input id="v05SpBookPage" type="number" min="1" value="36" style="width:62px">' +
              '<input id="v05SpBookNote" placeholder="悄悄藏一句话..." style="flex:1;min-width:110px">' +
              '<button type="button" class="v05-btn-sm" id="v05SpTuckBtn">夹进书页</button>' +
              '<button type="button" class="v05-btn-sm" id="v05SpAdvanceBtn">翻到这页</button>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>' + esc(who) + ' 公开的小念想：</strong>' +
              '<button type="button" class="v05-btn-sm" style="margin-left:6px" data-v05sp-chat="' + esc("今天在屋里有什么想做或想吃的吗？") + '">去聊天框问问</button>' +
            '</div>' +
            desireRows +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>日常小化学反应（零算力生活巧思）：</strong></div>' +
            '<div class="v05-lw-controls">' +
              '<button type="button" class="v05-btn-sm" data-v05sp-chem="hot_mug_ironing">热茶杯压平折纸</button>' +
              '<button type="button" class="v05-btn-sm" data-v05sp-chem="same_bag_condensation">冷饮热食同袋起水雾</button>' +
              '<button type="button" class="v05-btn-sm" data-v05sp-chem="half_tangerine_offering">放半只橘子不撤边界</button>' +
            '</div>' +
            (sparks.length ? '<div class="v05-lw-muted" style="margin-top:4px">最近一次：' + esc(sparks[sparks.length - 1].summary_cn || sparks[sparks.length - 1].kind || "") + '</div>' : '') +
          '</div>' +
          '<div id="v05SpFeedback" class="v05-lw-feedback"></div>' +
        '</div>' +
      '</div>' +
      '<div id="v05HomeCraftSubHost" style="margin-top:8px"></div>';

    host.dataset.v05CardRendered = "1";

    const fb = host.querySelector("#v05SpFeedback");
    const runSpark = async (payload, okMsg) => {
      const prevTop = capturePhoneScrollTop(host);
      if (fb) fb.textContent = "正在记录...";
      const res = await apiPost("/api/v05/inner-spark", payload);
      if (!res.ok) {
        if (fb) fb.textContent = "没办成：" + (res.reason || res.detail || res.error || "稍后再试");
        return;
      }
      await renderInnerSparkCard(host, { preserveScrollTop: prevTop });
      const fb2 = host.querySelector("#v05SpFeedback");
      if (fb2) fb2.textContent = okMsg;
      restorePhoneScrollTop(host, prevTop);
    };

    const frostBtn = host.querySelector("#v05SpFrostBtn");
    if (frostBtn) frostBtn.addEventListener("click", () => {
      const inp = host.querySelector("#v05SpFrostInput");
      const txt = inp ? inp.value.trim() : "";
      if (!txt) {
        if (fb) fb.textContent = "先写几个字再哈气留痕吧";
        if (typeof window.showToast === "function") window.showToast("先写几个字再哈气留痕吧");
        if (inp && typeof inp.focus === "function") inp.focus();
        return;
      }
      runSpark({
        action: "sketch_window_frost",
        text: txt,
        weather: frostDef.weather,
        temp_c: frostDef.temp_c
      }, "已经哈着气写在窗玻璃上了。");
      if (typeof window.nyairoEmitRoomPresenceEcho === "function") {
        try { window.nyairoEmitRoomPresenceEcho("window_frost", { text: txt }); } catch (_e) {}
      }
    });

    const tuckBtn = host.querySelector("#v05SpTuckBtn");
    if (tuckBtn) tuckBtn.addEventListener("click", () => {
      const title = (host.querySelector("#v05SpBookTitle") || {}).value || "海边旧书";
      const page = parseInt((host.querySelector("#v05SpBookPage") || {}).value || "36", 10) || 36;
      const note = (host.querySelector("#v05SpBookNote") || {}).value || "";
      if (!note.trim()) {
        if (fb) fb.textContent = "先写一句想藏进书页的话吧";
        return;
      }
      runSpark({ action: "tuck_page_note", book_title: title.trim(), target_page: page, note_text: note.trim() }, "已经悄悄夹进第 " + page + " 页了（翻到之前不剧透）。");
    });

    const advBtn = host.querySelector("#v05SpAdvanceBtn");
    if (advBtn) advBtn.addEventListener("click", () => {
      const title = (host.querySelector("#v05SpBookTitle") || {}).value || "海边旧书";
      const page = parseInt((host.querySelector("#v05SpBookPage") || {}).value || "36", 10) || 36;
      runSpark({ action: "advance_reading_page", book_title: title.trim(), new_page: page }, "翻到了第 " + page + " 页，看看有没有夹着的折纸条。");
    });

    host.querySelectorAll("[data-v05sp-reply-btn]").forEach(btn => {
      btn.addEventListener("click", () => {
        const did = btn.getAttribute("data-v05sp-reply-btn");
        const inp = host.querySelector('[data-v05sp-reply-in="' + did.replace(/"/g, "") + '"]');
        const note = inp ? inp.value.trim() : "";
        if (!note) {
          if (fb) fb.textContent = "先写一句轻轻回应的话吧";
          return;
        }
        runSpark({ action: "respond_to_desire", desire_id: did, partner_note: note }, "轻轻回应了 " + who + " 的小念想。");
      });
    });

    host.querySelectorAll("[data-v05sp-chem]").forEach(btn => {
      btn.addEventListener("click", () => {
        const kind = btn.getAttribute("data-v05sp-chem");
        runSpark({ action: "trigger_object_chemistry", kind: kind }, "屋里的小物件悄悄起了点生活变化。");
      });
    });

    host.querySelectorAll("[data-v05sp-chat]").forEach(btn => {
      btn.addEventListener("click", () => {
        const txt = btn.getAttribute("data-v05sp-chat") || "";
        if (typeof window.nyairoPrefillRoomChat === "function") {
          window.nyairoPrefillRoomChat(txt);
        }
      });
    });

    await renderHomeCraftCard(host.querySelector("#v05HomeCraftSubHost"), null, { preserveScrollTop: targetScroll });
    restorePhoneScrollTop(host, targetScroll);
  }

  async function renderHomeCraftCard(host, previewState, opts) {
    if (!host) return;
    const savedScroll = capturePhoneScrollTop(host, opts);
    if (host.dataset.v05CardRendered !== "1") {
      host.innerHTML = '<div class="v05-phone-item"><div class="v05-phone-item-t">活色生香的小家 · 物件、布置、纸箱与明信片</div><div class="v05-phone-item-b">正在翻开屋里的物件手账与明信片墙...</div></div>';
    }
    let doc;
    try {
      doc = await apiGet("/api/v05/home-craft");
    } catch (e) {
      doc = { ok: false, available: false, reason: "读取小家手艺模块失败" };
    }
    const scrollBeforeSwap = capturePhoneScrollTop(host, opts);
    const targetScroll = (typeof savedScroll === "number" && savedScroll > 0) ? savedScroll : scrollBeforeSwap;
    if (!doc || !doc.ok) {
      host.innerHTML =
        '<div class="v05-phone-item">' +
          '<div class="v05-phone-item-t">活色生香的小家 · 物件、布置、纸箱与明信片</div>' +
          '<div class="v05-phone-item-b">' + esc((doc && doc.reason) || "生活后台暂未连接，启动后可记物件包浆、商量摆设、拆搬家纸箱与收发明信片。") + '</div>' +
        '</div>';
      host.dataset.v05CardRendered = "1";
      restorePhoneScrollTop(host, targetScroll);
      return;
    }

    const d = doc.data || doc;
    const objects = extractList(d.object_patina, ["objects", "items"]);
    const proposals = extractList(d.home_arrangement, ["proposals", "items"]);
    let cartons = extractList(d.moving_carton, ["cartons", "items"]);
    if (!cartons.length && d.moving_carton && d.moving_carton.carton_id) {
      cartons = [d.moving_carton];
    }
    const ppWall = (d.parallel_postcards && typeof d.parallel_postcards === "object") ? d.parallel_postcards : {};
    const receivedCards = Array.isArray(ppWall.received) ? ppWall.received : [];
    const sentCards = Array.isArray(ppWall.sent) ? ppWall.sent : [];

    const activeObjects = objects.filter(o => o && !o.retired);
    const objOpts = (activeObjects.length ? activeObjects : objects).map(o =>
      '<option value="' + esc(o.object_id || "") + '">' +
        esc(o.name_cn || o.label_cn || o.object_id) + '（' + esc(zoneLabelCN(o.micro_zone || o.zone)) + '）' +
      '</option>'
    ).join("");

    const patinaRows = objects.length
      ? objects.map(obj => {
          const notes = Array.isArray(obj.patina_notes) ? obj.patina_notes : [];
          const notesHtml = notes.length
            ? ('<div class="v05-lw-quote">' +
                notes.slice(-3).map(n => {
                  if (typeof n === "string") return '<div class="v05-lw-muted">' + esc(n) + '</div>';
                  const ek = EVENT_KIND_CN[n.event_kind] || "";
                  const side = n.author_side || n.side || "";
                  return '<div class="v05-lw-muted">' +
                    (ek ? ('[' + esc(ek) + '] ') : '') +
                    esc(n.note_cn || n.text || "") +
                    (side ? ('（' + esc(sideLabelCN(side)) + '）') : '') +
                  '</div>';
                }).join("") +
              '</div>')
            : '<div class="v05-lw-muted" style="margin-top:2px">常用着顺手，还没写下新的包浆或修补小记。</div>';
          return '<div class="v05-lw-row">' +
            '<div><strong>' + esc(obj.name_cn || obj.label_cn || obj.object_id) + '</strong> · 放在' + esc(zoneLabelCN(obj.micro_zone || obj.zone)) +
              (obj.retired ? '（已温柔收起）' : '') +
            '</div>' +
            notesHtml +
          '</div>';
        }).join("")
      : '<div class="v05-lw-muted">屋里物件清单正在整理中。</div>';

    const openProposals = proposals.filter(p => p && String(p.status || "").toUpperCase() === "OPEN");
    const settledProposals = proposals.filter(p => p && String(p.status || "").toUpperCase() !== "OPEN").slice(-3);

    const openProposalRows = openProposals.length
      ? openProposals.map(p => {
          const pid = String(p.proposal_id || "");
          return '<div class="v05-lw-row">' +
            '<div><strong>' + esc(p.object_name_cn || p.object_id || "屋里物件") + '</strong>：从' +
              esc(zoneLabelCN(p.from_zone)) + ' -> ' + esc(zoneLabelCN(p.target_zone)) +
              (p.proposed_by ? ('（' + esc(sideLabelCN(p.proposed_by)) + '提议）') : '') +
            '</div>' +
            (p.reason_cn ? '<div class="v05-lw-muted" style="margin-top:2px">想法：' + esc(p.reason_cn) + '</div>' : '') +
            (pid
              ? ('<div class="v05-lw-controls">' +
                  '<select data-v05hc-comp-zone="' + esc(pid) + '">' + zoneOptionsHtml(p.target_zone || "hearth_table") + '</select>' +
                  '<input data-v05hc-comp-note="' + esc(pid) + '" maxlength="140" placeholder="附一句商量的话（可选）" style="flex:1;min-width:110px">' +
                '</div>' +
                '<div class="v05-lw-controls">' +
                  '<button type="button" class="v05-btn-sm" data-v05hc-resolve-id="' + esc(pid) + '" data-v05hc-resolve-dec="accept_as_proposed">照这样摆</button>' +
                  '<button type="button" class="v05-btn-sm" data-v05hc-resolve-id="' + esc(pid) + '" data-v05hc-resolve-dec="compromise_middle">折中摆法</button>' +
                  '<button type="button" class="v05-btn-sm" data-v05hc-resolve-id="' + esc(pid) + '" data-v05hc-resolve-dec="keep_current_gently">还是先不动</button>' +
                '</div>')
              : '') +
          '</div>';
        }).join("")
      : '<div class="v05-lw-muted" style="margin-top:3px">现在没有待商量的挪动提议，屋里摆设正好顺心。</div>';

    const settledProposalRows = settledProposals.length
      ? ('<div class="v05-lw-muted" style="margin-top:5px;font-size:11.5px">' +
          settledProposals.map(p =>
            '<div>已商定：' + esc(p.object_name_cn || p.object_id || "物件") + ' · ' +
              esc(DECISION_LABEL_CN[p.decision] || p.status || "已落定") +
              (p.resolution_note_cn ? ('（' + esc(p.resolution_note_cn) + '）') : '') +
            '</div>'
          ).join("") +
        '</div>')
      : '';

    const cartonRows = cartons.length
      ? cartons.slice(-3).map(ct => {
          const cid = String(ct.carton_id || "");
          const items = Array.isArray(ct.items) ? ct.items : [];
          const settled = String(ct.status || "").toUpperCase() === "ALL_SETTLED";
          const itemRows = items.map(it => {
            const iid = String(it.item_id || "");
            const key = cid + "::" + iid;
            if (it.unpacked) {
              return '<div class="v05-lw-muted" style="padding:3px 0">已拆出：<strong>' + esc(it.label_cn || "小物") + '</strong> -> 安放在' +
                esc(zoneLabelCN(it.placed_zone)) +
                (it.settle_note_cn ? ('（' + esc(it.settle_note_cn) + '）') : '') +
              '</div>';
            }
            return '<div class="v05-lw-row">' +
              '<div>待拆出：<strong>' + esc(it.label_cn || "旧居小物") + '</strong>' +
                (it.keepsake_note_cn ? (' — ' + esc(it.keepsake_note_cn)) : '') +
              '</div>' +
              (cid && iid
                ? ('<div class="v05-lw-controls">' +
                    '<select data-v05hc-unpack-zone="' + esc(key) + '">' + zoneOptionsHtml("window_sill") + '</select>' +
                    '<input data-v05hc-unpack-note="' + esc(key) + '" maxlength="140" placeholder="安放小记（可选）" style="flex:1;min-width:100px">' +
                    '<button type="button" class="v05-btn-sm" data-v05hc-unpack-btn="' + esc(key) + '" data-v05hc-cid="' + esc(cid) + '" data-v05hc-iid="' + esc(iid) + '">拆出来安放</button>' +
                  '</div>')
                : '') +
            '</div>';
          }).join("");
          return '<div class="v05-lw-row">' +
            '<div><strong>来自「' + esc(ct.origin_town_cn || "旧居小镇") + '」的玄关纸箱</strong>（' + (settled ? "已全部安放妥当" : "正在逐件拆箱") + '）</div>' +
            itemRows +
          '</div>';
        }).join("")
      : '<div class="v05-lw-muted" style="margin-top:3px">玄关目前没有待拆的搬家纸箱，可以封一箱旧居小物慢慢拆。</div>';

    const receivedRows = receivedCards.length
      ? receivedCards.slice(-6).reverse().map(card => {
          const meta = (card && card.metadata && typeof card.metadata === "object") ? card.metadata : (card || {});
          const greeting = card.greeting_cn || meta.greeting_cn || "远方问候";
          const town = card.town_name_cn || meta.town_name_cn || "平行小镇";
          const term = card.solar_term_name_cn || meta.solar_term_name_cn || "";
          const sn = seasonCN(card.season || meta.season) || "";
          const sender = card.sender_label_cn || meta.sender_label_cn || "远方朋友";
          const sentDate = card.sent_date || meta.sent_date || "";
          const friendNote = card.from_friend_note_cn || "";
          return '<div class="v05-lw-callout" style="margin-top:5px">' +
            '<div><strong>「' + esc(greeting) + '」</strong></div>' +
            '<div class="v05-lw-muted" style="margin-top:2px">来自 ' + esc(town) +
              (sn || term ? (' · ' + esc([sn, term].filter(Boolean).join(" / "))) : '') +
              ' · 落款：' + esc(sender) +
              (sentDate ? (' · ' + esc(sentDate)) : '') +
            '</div>' +
            (friendNote ? '<div class="v05-lw-accent-warm" style="margin-top:2px">随信小注：' + esc(friendNote) + '</div>' : '') +
          '</div>';
        }).join("")
      : '<div class="v05-lw-muted" style="margin-top:3px">漂流墙还没钉上朋友寄来的明信片，可以导入一张 PNG 明信片试试。</div>';

    const previewHtml = (previewState && previewState.pngBase64)
      ? ('<div id="v05HcMintPreview" class="v05-lw-callout" style="margin-top:6px;border-style:dashed">' +
          '<div>已生成可寄送明信片：<strong>' + esc(previewState.filename || "nyairo-postcard.png") + '</strong></div>' +
          '<img src="data:image/png;base64,' + esc(previewState.pngBase64) + '" alt="明信片预览" class="v05-lw-preview-img">' +
        '</div>')
      : '<div id="v05HcMintPreview"></div>';

    host.innerHTML =
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-t">活色生香的小家 · 包浆手账、商量摆设、搬家纸箱与明信片墙</div>' +
        '<div class="v05-phone-item-b">' +
          '<div>' +
            '<div><strong>物件包浆与修补手账（共 ' + objects.length + ' 件常伴小物）：</strong></div>' +
            patinaRows +
            '<div class="v05-lw-controls" style="margin-top:5px">' +
              '<select id="v05HcPatinaObj">' + objOpts + '</select>' +
              '<select id="v05HcPatinaKind">' +
                '<option value="patina">用出温润包浆</option>' +
                '<option value="mended">动手修补妥当</option>' +
                '<option value="gifted">留作纪念珍藏</option>' +
                '<option value="retired_gently">温柔收起告别</option>' +
              '</select>' +
              '<input id="v05HcPatinaNote" maxlength="160" placeholder="写一笔使用痕迹或修补手记..." style="flex:1;min-width:130px">' +
              '<button type="button" class="v05-btn-sm" id="v05HcPatinaBtn">记进包浆手账</button>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>小家布置与温柔商量：</strong></div>' +
            openProposalRows +
            settledProposalRows +
            '<div class="v05-lw-controls" style="margin-top:5px">' +
              '<select id="v05HcArrObj">' + objOpts + '</select>' +
              '<select id="v05HcArrZone">' + zoneOptionsHtml("window_sill") + '</select>' +
              '<input id="v05HcArrReason" maxlength="140" placeholder="说说想换个角落的原因..." style="flex:1;min-width:120px">' +
              '<button type="button" class="v05-btn-sm" id="v05HcArrProposeBtn">提议换个摆法</button>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>玄关搬家纸箱（逐件拆开安放）：</strong></div>' +
            cartonRows +
            '<div class="v05-lw-row" style="margin-top:6px">' +
              '<div class="v05-lw-muted">封一箱旧居搬家纸箱放玄关：</div>' +
              '<div class="v05-lw-controls">' +
                '<input id="v05HcCartonOrigin" maxlength="40" placeholder="旧居小镇名（如 海风旧屋）" style="width:140px">' +
                '<input id="v05HcCartonLabel1" maxlength="40" placeholder="第 1 件小物名称" style="width:115px">' +
                '<input id="v05HcCartonNote1" maxlength="140" placeholder="这件小物的旧居记忆" style="flex:1;min-width:120px">' +
              '</div>' +
              '<div class="v05-lw-controls">' +
                '<input id="v05HcCartonLabel2" maxlength="40" placeholder="第 2 件小物（可选）" style="width:140px">' +
                '<input id="v05HcCartonNote2" maxlength="140" placeholder="记忆小注（可选）" style="flex:1;min-width:120px">' +
                '<button type="button" class="v05-btn-sm" id="v05HcPackCartonBtn">封箱放玄关</button>' +
              '</div>' +
            '</div>' +
          '</div>' +
          '<div class="v05-lw-section">' +
            '<div><strong>跨电脑明信片漂流墙（收到 ' + receivedCards.length + ' 张 · 寄出 ' + sentCards.length + ' 张）：</strong></div>' +
            '<div class="v05-lw-controls" style="margin-top:5px">' +
              '<input id="v05HcPostcardGreeting" maxlength="120" placeholder="写一句给远方朋友的问候..." style="flex:1;min-width:150px">' +
              '<input id="v05HcPostcardSender" maxlength="30" placeholder="落款（可选）" style="width:95px">' +
              '<input id="v05HcPostcardTown" maxlength="30" placeholder="小镇名（可选）" style="width:95px">' +
              '<button type="button" class="v05-btn-sm" id="v05HcMintPostcardBtn">生成可寄送 PNG 明信片</button>' +
            '</div>' +
            previewHtml +
            '<div class="v05-lw-controls" style="margin-top:6px">' +
              '<input id="v05HcFriendNote" maxlength="120" placeholder="导入时给这张来信附一句小注（可选）" style="flex:1;min-width:150px">' +
              '<label class="v05-lw-file-label">' +
                '<span>导入朋友寄来的明信片 PNG</span>' +
                '<input type="file" id="v05HcImportFile" accept="image/png" style="font-size:11px;max-width:150px">' +
              '</label>' +
            '</div>' +
            receivedRows +
          '</div>' +
          '<div id="v05HcWave46Mount"></div>' +
          '<div id="v05HcFeedback" class="v05-lw-feedback"></div>' +
        '</div>' +
      '</div>';
    if (window.NyairoV05LivingWorld && typeof window.NyairoV05LivingWorld._w46MountHomeCraft === 'function') {
      host._w46HcPromise = window.NyairoV05LivingWorld._w46MountHomeCraft({
        host: host,
        previewState: previewState,
        opts: opts,
        esc: esc,
        apiGet: apiGet,
        apiPost: apiPost
      });
    }

    host.dataset.v05CardRendered = "1";
    restorePhoneScrollTop(host, targetScroll);

    const fb = host.querySelector("#v05HcFeedback");
    const runHomeCraft = async (payload, okMsg, nextPreview) => {
      const prevTop = capturePhoneScrollTop(host);
      if (fb) fb.textContent = "正在记录...";
      const res = await apiPost("/api/v05/home-craft", payload);
      if (!res || !res.ok) {
        if (fb) fb.textContent = "没办成：" + ((res && (res.reason || res.detail || res.error)) || "稍后再试");
        return null;
      }
      notifyLivingWorldUpdated("/api/v05/home-craft", payload, res);
      const rcpt = res.action_receipt || (res.data && res.data.action_receipt) || {};
      const msg = rcpt.reply_hint || rcpt.note_cn || rcpt.summary_cn || okMsg;
      const pv = typeof nextPreview === "function" ? nextPreview(res, rcpt) : nextPreview;
      await renderHomeCraftCard(host, pv || null, { preserveScrollTop: prevTop });
      const fb2 = host.querySelector("#v05HcFeedback");
      if (fb2) fb2.textContent = msg;
      restorePhoneScrollTop(host, prevTop);
      return res;
    };

    const patinaBtn = host.querySelector("#v05HcPatinaBtn");
    if (patinaBtn) patinaBtn.addEventListener("click", () => {
      const oid = ((host.querySelector("#v05HcPatinaObj") || {}).value || "").trim();
      const kind = ((host.querySelector("#v05HcPatinaKind") || {}).value || "patina").trim();
      const note = ((host.querySelector("#v05HcPatinaNote") || {}).value || "").trim();
      if (!oid || !note) {
        if (fb) fb.textContent = "请先选好物件并写一句手记。";
        return;
      }
      runHomeCraft({
        action: "log_object_patina_or_repair",
        object_id: oid,
        event_kind: kind,
        note_cn: note,
      }, "已把这笔包浆与修补手记写进手账。");
    });

    const arrBtn = host.querySelector("#v05HcArrProposeBtn");
    if (arrBtn) arrBtn.addEventListener("click", () => {
      const oid = ((host.querySelector("#v05HcArrObj") || {}).value || "").trim();
      const zone = ((host.querySelector("#v05HcArrZone") || {}).value || "window_sill").trim();
      const reason = ((host.querySelector("#v05HcArrReason") || {}).value || "").trim();
      if (!oid || !reason) {
        if (fb) fb.textContent = "请选好物件并写一句想挪动的理由。";
        return;
      }
      runHomeCraft({
        action: "propose_arrangement_change",
        object_id: oid,
        target_zone: zone,
        reason_cn: reason,
      }, "已发出温和的挪动提议，一起慢慢商量。");
    });

    host.querySelectorAll("[data-v05hc-resolve-id]").forEach(btn => {
      btn.addEventListener("click", () => {
        const pid = btn.getAttribute("data-v05hc-resolve-id") || "";
        const dec = btn.getAttribute("data-v05hc-resolve-dec") || "";
        if (!pid || !dec) return;
        const safePid = pid.replace(/"/g, "");
        const zEl = host.querySelector('[data-v05hc-comp-zone="' + safePid + '"]');
        const nEl = host.querySelector('[data-v05hc-comp-note="' + safePid + '"]');
        const payload = {
          action: "resolve_arrangement_compromise",
          proposal_id: pid,
          decision: dec,
        };
        if (dec === "compromise_middle" && zEl && zEl.value) {
          payload.compromise_zone = zEl.value;
        }
        if (nEl && nEl.value.trim()) {
          payload.note_cn = nEl.value.trim();
        }
        runHomeCraft(payload, "已经按「" + (DECISION_LABEL_CN[dec] || "商定结果") + "」妥善落定。");
      });
    });

    const packBtn = host.querySelector("#v05HcPackCartonBtn");
    if (packBtn) packBtn.addEventListener("click", () => {
      const origin = ((host.querySelector("#v05HcCartonOrigin") || {}).value || "").trim();
      const l1 = ((host.querySelector("#v05HcCartonLabel1") || {}).value || "").trim();
      const n1 = ((host.querySelector("#v05HcCartonNote1") || {}).value || "").trim();
      const l2 = ((host.querySelector("#v05HcCartonLabel2") || {}).value || "").trim();
      const n2 = ((host.querySelector("#v05HcCartonNote2") || {}).value || "").trim();
      if (!origin || !l1) {
        if (fb) fb.textContent = "请至少写好旧居小镇名和第 1 件搬家小物。";
        return;
      }
      const items = [{ label_cn: l1, keepsake_note_cn: n1 || "从旧居一起带过来的纪念小物" }];
      if (l2) items.push({ label_cn: l2, keepsake_note_cn: n2 || "打包时顺手放进来的旧物" });
      runHomeCraft({
        action: "pack_moving_carton",
        origin_town_cn: origin,
        items: items,
      }, "已经把搬家纸箱封好放在玄关了，有空逐件拆开安放。");
    });

    host.querySelectorAll("[data-v05hc-unpack-btn]").forEach(btn => {
      btn.addEventListener("click", () => {
        const key = btn.getAttribute("data-v05hc-unpack-btn") || "";
        const cid = btn.getAttribute("data-v05hc-cid") || "";
        const iid = btn.getAttribute("data-v05hc-iid") || "";
        if (!cid || !iid) return;
        const safeKey = key.replace(/"/g, "");
        const zEl = host.querySelector('[data-v05hc-unpack-zone="' + safeKey + '"]');
        const nEl = host.querySelector('[data-v05hc-unpack-note="' + safeKey + '"]');
        const payload = {
          action: "unpack_carton_item",
          carton_id: cid,
          item_id: iid,
          target_zone: (zEl && zEl.value) || "window_sill",
        };
        if (nEl && nEl.value.trim()) payload.settle_note_cn = nEl.value.trim();
        runHomeCraft(payload, "已经把这件旧居小物从纸箱拆出来安放妥当。");
      });
    });

    const mintBtn = host.querySelector("#v05HcMintPostcardBtn");
    if (mintBtn) mintBtn.addEventListener("click", () => {
      const greeting = ((host.querySelector("#v05HcPostcardGreeting") || {}).value || "").trim();
      const sender = ((host.querySelector("#v05HcPostcardSender") || {}).value || "").trim();
      const town = ((host.querySelector("#v05HcPostcardTown") || {}).value || "").trim();
      if (!greeting) {
        if (fb) fb.textContent = "先在明信片背面写一句问候语吧。";
        return;
      }
      const payload = { action: "mint_parallel_postcard", greeting_cn: greeting };
      if (sender) payload.sender_label_cn = sender;
      if (town) payload.town_name_cn = town;
      runHomeCraft(payload, "可寄送的 PNG 明信片已生成并开始下载。", (res, rcpt) => {
        const b64 = res.postcard_png_base64 ||
          (res.data && res.data.postcard_png_base64) ||
          rcpt.postcard_png_base64 || "";
        const pid = res.postcard_id ||
          (res.data && res.data.postcard_id) ||
          rcpt.postcard_id || "card";
        const fname = "nyairo-postcard-" + String(pid).replace(/[^a-zA-Z0-9_-]/g, "") + ".png";
        if (b64) {
          triggerPngDownloadFromBase64(b64, fname);
          return { pngBase64: b64, filename: fname };
        }
        return null;
      });
    });

    const impInput = host.querySelector("#v05HcImportFile");
    if (impInput) impInput.addEventListener("change", () => {
      const file = impInput.files && impInput.files[0];
      if (!file) return;
      if (file.size > 256 * 1024) {
        if (fb) fb.textContent = "这张图片超过 256KB，请挑选标准漂流明信片 PNG。";
        impInput.value = "";
        return;
      }
      const reader = new FileReader();
      reader.onload = async () => {
        try {
          const rawUrl = String(reader.result || "");
          const b64 = rawUrl.replace(/^data:image\/[^;]+;base64,/i, "").replace(/\s+/g, "");
          if (!b64) {
            if (fb) fb.textContent = "未能读取这张 PNG 图片，请重新选择。";
            return;
          }
          const fnote = ((host.querySelector("#v05HcFriendNote") || {}).value || "").trim();
          const payload = { action: "import_parallel_postcard", png_base64: b64 };
          if (fnote) payload.from_friend_note_cn = fnote;
          await runHomeCraft(payload, "已经读出朋友寄来的明信片，并钉上漂流墙了。");
        } finally {
          impInput.value = "";
        }
      };
      reader.onerror = () => {
        if (fb) fb.textContent = "读取本地明信片文件失败。";
        impInput.value = "";
      };
      reader.readAsDataURL(file);
    });
  }

  async function renderLanMobileCard(host, opts) {
    if (!host) return;
    const savedScroll = capturePhoneScrollTop(host, opts);
    if (host.dataset.v05CardRendered !== "1") {
      host.innerHTML = '<div class="v05-phone-item"><div class="v05-phone-item-t">床头手机连回屋里（局域网同屋窗）</div><div class="v05-phone-item-b">正在检查局域网开关状态...</div></div>';
    }
    let st;
    let loadError = "";
    try {
      st = await apiGet("/api/v05/lan-mobile");
      if (!st || st.ok === false) throw new Error((st && (st.reason || st.error)) || "无法读取连接状态");
    } catch (e) {
      st = { ok: false, enabled: false, available_lan_ips: [] };
      loadError = "读取连接状态失败，请刷新重试。";
    }
    const scrollBeforeSwap = capturePhoneScrollTop(host, opts);
    const targetScroll = (typeof savedScroll === "number" && savedScroll > 0) ? savedScroll : scrollBeforeSwap;
    const enabled = !!(st && st.enabled);
    const availableIPs = Array.isArray(st.available_lan_ips) ? st.available_lan_ips : [];
    const sessions = Array.isArray(st.active_session_ids) ? st.active_session_ids : [];
    host.innerHTML =
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-t">床头手机连回屋里（同 Wi-Fi 局域网）</div>' +
        '<div class="v05-phone-item-b">' +
          '<div>' + esc((st && st.privacy_note_cn) || "默认关闭；需要手机信任的 TLS 证书。") + '</div>' +
          (enabled
            ? '<div class="v05-lw-controls" style="margin-top:8px;gap:10px">' +
                '<div id="v05LanSvgWrap" class="v05-lw-qr-wrap" style="background:#fffdf8"></div>' +
                '<div style="flex:1;min-width:170px">' +
                  '<div><strong>状态：</strong>已开启（最近 15 分钟活跃设备 ' + esc(st.active_clients || 0) + ' 台）</div>' +
                  '<div><strong>已配对会话（24 小时有效）：</strong>' + (sessions.length ? sessions.map(function (id) { return '<span class="v05-lan-device" style="display:inline-flex;gap:4px;margin:3px"><code>' + esc(id) + '</code><button type="button" class="v05-btn-sm" data-v05-lan-revoke="' + esc(id) + '">撤销</button></span>'; }).join("") : "暂无") + '</div>' +
                  '<div><strong>一次性配对码（5 分钟有效）：</strong>' + (st.pairing_code ? esc(st.pairing_code) : '已使用或已过期，点击“添加设备配对码”生成新码。') + '</div>' +
                  '<div style="word-break:break-all;margin-top:3px"><strong>证书 SHA-256：</strong>' + esc(st.certificate_sha256 || "") + '</div>' +
                  '<div style="word-break:break-all;margin-top:3px"><code id="v05LanUrlText">' + esc(st.mobile_url || "") + '</code></div>' +
                  '<div class="v05-lw-controls" style="margin-top:6px">' +
                    '<button type="button" class="v05-btn-sm" id="v05LanCopyBtn">复制手机链接</button>' +
                    '<button type="button" class="v05-btn-sm" id="v05LanPairBtn">添加设备配对码</button><button type="button" id="v05LanRefreshBtn" class="v05-btn-sm">刷新设备列表</button>' +
                    '<button type="button" class="v05-btn-sm" id="v05LanRotateBtn">换码并撤销全部设备</button>' +
                    '<button type="button" class="v05-btn-sm" id="v05LanDisableBtn">立刻断开</button>' +
                  '</div>' +
                '</div>' +
              '</div>'
            : '<div style="margin-top:8px"><label for="v05LanBindIp">选择局域网 IPv4 网卡</label> <select id="v05LanBindIp">' +
                availableIPs.map(function (ip) { return '<option value="' + esc(ip) + '">' + esc(ip) + '</option>'; }).join("") +
                '</select> <button type="button" class="v05-btn-sm" id="v05LanEnableBtn"' + (availableIPs.length ? '' : ' disabled') + '>开启局域网手机连接</button>' +
                (!availableIPs.length && !loadError ? '<div>未找到可用的私有 IPv4 网卡，请连接 Wi-Fi 后刷新。</div>' : '') +
                '<button type="button" class="v05-btn-sm" id="v05LanRefreshBtn">刷新设备列表</button></div>') +
          '<div id="v05LanFeedback" class="v05-lw-feedback" role="status">' + esc(loadError) + '</div>' +
        '</div>' +
      '</div>';

    host.dataset.v05CardRendered = "1";
    restorePhoneScrollTop(host, targetScroll);

    if (enabled && st.pairing_svg) {
      const wrap = host.querySelector("#v05LanSvgWrap");
      if (wrap) wrap.innerHTML = st.pairing_svg;
    }

    const runLan = async (act, extra) => {
      const prevTop = capturePhoneScrollTop(host);
      host.querySelectorAll("button").forEach(function (button) { button.disabled = true; });
      let message;
      try {
        const res = await apiPost("/api/v05/lan-mobile", Object.assign({ action: act }, extra || {}));
        message = res.ok ? (act === "disable" ? "已经关闭端口，手机连接已全部断开。" : act === "new_pairing" ? "新设备配对码已生成，现有设备仍可使用。" : "局域网配对已更新。") : ("操作失败：" + (res.reason || res.error || "请重试"));
      } catch (e) {
        message = "请求失败，请检查连接状态后重试。";
      }
      await renderLanMobileCard(host, { preserveScrollTop: prevTop });
      const fb = host.querySelector("#v05LanFeedback");
      if (fb) fb.textContent = message + (fb.textContent ? " " + fb.textContent : "");
      restorePhoneScrollTop(host, prevTop);
    };

    const enBtn = host.querySelector("#v05LanEnableBtn");
    if (enBtn) enBtn.addEventListener("click", () => {
      const select = host.querySelector("#v05LanBindIp");
      runLan("enable", { bind_addr: select ? select.value + ":0" : "" });
    });
    const refreshBtn = host.querySelector("#v05LanRefreshBtn");
    if (refreshBtn) refreshBtn.addEventListener("click", () => renderLanMobileCard(host));
    const disBtn = host.querySelector("#v05LanDisableBtn");
    if (disBtn) disBtn.addEventListener("click", () => runLan("disable"));
    const rotBtn = host.querySelector("#v05LanRotateBtn");
    if (rotBtn) rotBtn.addEventListener("click", () => runLan("rotate_token"));
    const pairBtn = host.querySelector("#v05LanPairBtn");
    if (pairBtn) pairBtn.addEventListener("click", () => runLan("new_pairing"));
    host.querySelectorAll("[data-v05-lan-revoke]").forEach(function (button) {
      button.addEventListener("click", function () { runLan("revoke_device", { session_id: button.getAttribute("data-v05-lan-revoke") }); });
    });
    const copyBtn = host.querySelector("#v05LanCopyBtn");
    if (copyBtn) copyBtn.addEventListener("click", async () => {
      const txt = (st && st.mobile_url) || "";
      const fb = host.querySelector("#v05LanFeedback");
      try {
        if (!navigator.clipboard || !txt) throw new Error("剪贴板不可用");
        await navigator.clipboard.writeText(txt);
        if (fb) fb.textContent = "链接已复制。在同一 Wi-Fi 的手机浏览器打开，再输入上面的一次性配对码。";
      } catch (e) {
        if (fb) fb.textContent = "复制失败，请手动选中上方 HTTPS 链接，发到同一 Wi-Fi 的手机。";
      }
    });
  }

  window.NyairoV05LivingWorld = {
    renderLivingTownCard: renderLivingTownCard,
    renderInnerSparkCard: renderInnerSparkCard,
    renderHomeCraftCard: renderHomeCraftCard,
    renderLanMobileCard: renderLanMobileCard,
    _w46Helpers: {
      resolveSpotName: resolveSpotName,
      buildPlaceOptionsHtml: buildPlaceOptionsHtml,
      defaultPlaceOptionValue: defaultPlaceOptionValue,
      notifyLivingWorldUpdated: notifyLivingWorldUpdated,
    },
  };
})();

(function () {
  "use strict";
  var api = window.NyairoV05LivingWorld;
  if (!api) return;
  var helpers = api._w46Helpers || {};

  var COURTESY_LABELS = {
    under_counter_48h_book: "柜台下预留48小时新书",
    rainy_ginger_soup_bonus: "雨天热姜茶多舀一勺",
    drip_coffee_sample_pack: "挂耳咖啡试用小包",
    free_lamp_umbrella_repair: "免手尾修灯伞"
  };

  var THREAD_LABELS = {
    borrowed_umbrella_unreturned: "借出的伞未还",
    borrowed_book_unreturned: "借出的书未还",
    milk_bottle_unreturned: "牛奶玻璃瓶待还",
    lamp_repair_pending: "尾灯待修"
  };

  var SPOT_CN = {
    bakery_corner: "街角面包房",
    old_bookshop: "旧书店",
    river_pier: "河畔渡口",
    coin_laundromat: "投币洗衣房",
    hillside_overlook: "半山观景台",
    blank_grove: "无名林地",
    home: "小屋"
  };

  var PRESENCE_STATE_CN = {
    co_walking: "并肩同行中",
    walking_together: "并肩同行中",
    in_town: "镇上漫步",
    at_home: "在屋里",
    home: "在屋里"
  };

  var SMOKE_KNOB_CN = {
    offline_zero: "静默零耗",
    light_ink: "轻墨点缀",
    micro_amber: "微醺轻墨",
    local_small_model: "本机小模型"
  };

  var FAMILIARITY_CN = {
    nodding: "点头之交",
    familiar: "街坊熟脸",
    trusted: "知根知底",
    regular: "常客老友"
  };

  var SUPPLY_CN = {
    island_ferry_0900: "每日 09:00 早班渡船补给"
  };

  var BIORHYTHM_CN = {
    siesta_bamboo_curtain_13_15: "13:00-15:00 午歇落竹帘"
  };

  var ERRAND_STATUS_CN = {
    claimed: "已接下",
    relayed: "已转托",
    completed: "已办妥",
    open: "待接手"
  };

  var COURTESY_STATUS_CN = {
    active: "待享用",
    redeemed: "已领过",
    used: "已用完",
    expired: "已过时节"
  };

  var DELIVER_ZONE_CN = {
    table: "餐桌",
    kitchen: "厨房台面",
    porch: "玄关木柜",
    desk: "书桌角"
  };

  var ENCOUNTER_KIND_CN = {
    rain_shelter: "避雨经验",
    closing_early: "打烊提醒",
    step_caution: "路滑留意",
    shortcut: "顺路近道"
  };

  var ARCHIVE_WORRY_CN = {
    rain_slow_bread_footfall: "雨天面包店客流慢了些"
  };

  function spotName(id) {
    if (typeof helpers.resolveSpotName === "function") {
      return helpers.resolveSpotName(id, SPOT_CN);
    }
    return SPOT_CN[id] || String(id || "镇上");
  }

  function trimText(v, maxLen) {
    var s = String(v == null ? "" : v).trim();
    return maxLen && s.length > maxLen ? s.slice(0, maxLen) : s;
  }

  function setFeedback(el, msg, isErr) {
    if (!el) return;
    el.textContent = String(msg || "");
    el.style.color = isErr ? "#c96f6b" : "";
  }

  function renderLivingTownSection(ctx, ltDoc, ecoDoc) {
    var host = ctx.host;
    var esc = ctx.esc;
    var mount = host.querySelector("#v05LtWave46Mount");
    if (!mount) return;

    var d = (ltDoc && ltDoc.data) ? ltDoc.data : (ltDoc || {});
    var eco = (ecoDoc && ecoDoc.data) ? ecoDoc.data : (ecoDoc || {});
    var pp = d.partner_presence || {};
    var bylaws = d.town_bylaws || {};
    var bylawStatus = bylaws.live_status || {};
    var wd = d.world_director || {};
    var wdSheet = wd.daily_sheet || {};
    var fal = d.ferry_and_lamps || {};
    var ferry = fal.ferry_timetable || ((d.third_spaces && d.third_spaces.river_pier && d.third_spaces.river_pier.ferry_timetable) || {});
    var lampsBySpot = fal.by_spot || {};
    var coWalking = Boolean(d.co_walking || pp.dual_walk || pp.presence_state === "co_walking");
    var carryBag = Array.isArray(d.partner_carry_bag) ? d.partner_carry_bag : (Array.isArray(pp.partner_carry_slot) ? pp.partner_carry_slot : []);
    var rmov = d.regular_movements || {};
    var townErrands = Array.isArray(d.town_errands) ? d.town_errands : [];
    var heldErrand = pp.held_errand || null;
    var activeMovErrands = Array.isArray(rmov.active_errands) ? rmov.active_errands : [];
    var regs = Array.isArray(d.regulars) && d.regulars.length ? d.regulars : (Array.isArray(ctx.regs) ? ctx.regs : []);
    var stamp = d.station_stamp || ((d.third_spaces && d.third_spaces.station_stamp) || {});
    var strips = Array.isArray(d.photobooth_strips) ? d.photobooth_strips : ((d.third_spaces && Array.isArray(d.third_spaces.photobooth_strips)) ? d.third_spaces.photobooth_strips : []);
    var livelihood = eco.town_livelihood || d.town_livelihood || {};
    var courtesies = Array.isArray(livelihood.town_courtesies) ? livelihood.town_courtesies : [];

    var lampKeys = Object.keys(lampsBySpot);
    var litSpots = 0;
    var avgWarmup = 0;
    var hasFlicker = false;
    lampKeys.forEach(function (k) {
      var row = lampsBySpot[k] || {};
      if (row.state === "warm_amber" || row.state === "dim_orange_warmup_90s") litSpots += 1;
      avgWarmup += Number(row.warmup_progress || 0);
      if (row.has_flickering_tail_lamp) hasFlicker = true;
    });
    var warmupPct = lampKeys.length ? Math.round((avgWarmup / lampKeys.length) * 100) : 0;

    var chalkLine = (Array.isArray(wdSheet.chalkboard_lines) && wdSheet.chalkboard_lines[0]) || d.chalkboard_crossed_out || "今日清淡时蔬汤";
    var trustItem = bylawStatus.current_trust_item && bylawStatus.current_trust_item.name_cn ? bylawStatus.current_trust_item.name_cn : "当季鲜果";
    var ferryBadge = ferry.boarding_now ? "准点靠岸中 (:00/:30)" : (ferry.next_departure_minutes != null ? ("下一班约 " + ferry.next_departure_minutes + " 分钟 (:00/:30)") : "06:00-18:30 整半点");

    var bagRows = carryBag.length ? carryBag.map(function (it, idx) {
      var lbl = it.item_label_cn || it.label_cn || it.item_id || "顺手小物";
      var sp = it.spot_id ? spotName(it.spot_id) : "街角";
      return '<div class="v05-lw-chip-row" style="justify-content:space-between">' +
        '<span class="v05-lw-chip">' + esc(lbl) + ' · ' + esc(sp) + '</span>' +
        '<span class="v05-lw-inline-form" style="margin-top:0">' +
          '<select class="v05-lw-select" data-deliver-zone="' + idx + '">' +
            '<option value="table">餐桌</option><option value="kitchen">厨房台面</option><option value="porch">玄关木柜</option><option value="desk">书桌角</option>' +
          '</select>' +
          '<button class="v05-pill-btn" type="button" data-w46-deliver="' + idx + '" data-deliver-label="' + esc(lbl) + '">放回家里</button>' +
        '</span>' +
      '</div>';
    }).join("") : '<div class="v05-lw-muted">顺手拎物袋目前空着，回程路过可捎带 1-2 件。</div>';

    var regChipRows = regs.map(function (r) {
      var nb = r.thin_notebook || {};
      var tastes = Array.isArray(nb.known_taste_notes) ? nb.known_taste_notes : (Array.isArray(r.known_taste_notes) ? r.known_taste_notes : []);
      var thread = nb.open_thread || r.open_thread || "";
      var worry = nb.shop_worry_today || r.shop_worry_today || "";
      var worryCn = ARCHIVE_WORRY_CN[worry] || (/[一-龥]/.test(String(worry)) ? worry : "");
      var tierCn = FAMILIARITY_CN[r.familiarity_tier] || (/[一-龥]/.test(String(r.familiarity_tier || "")) ? r.familiarity_tier : "点头之交");
      var umbClass = thread === "borrowed_umbrella_unreturned" ? "v05-lw-pill is-active" : "v05-lw-pill";
      var movTxt = r.movement && r.movement.in_transit ? ("外出中 · " + (r.movement.wooden_sign_cn || "门口木牌留信")) : (r.shifted_open_hhmm ? ("今日开店 " + r.shifted_open_hhmm) : "在店");
      return '<div class="v05-lw-card-sub" style="margin-top:5px">' +
        '<div class="v05-lw-subhead"><span>' + esc(r.name_cn || r.regular_id) + ' · ' + esc(tierCn) + '</span><span class="v05-lw-muted">熟客薄本 · ' + esc(movTxt) + '</span></div>' +
        '<div class="v05-lw-chip-row">' +
          (tastes.length ? tastes.map(function (t) { return '<span class="v05-lw-chip">' + esc(t) + '</span>'; }).join("") : '<span class="v05-lw-muted">尚未记下口味</span>') +
          (thread ? '<span class="' + umbClass + '">' + esc(THREAD_LABELS[thread] || thread) + '</span>' : '') +
          (worryCn ? '<span class="v05-lw-pill">' + esc(worryCn) + '</span>' : '') +
        '</div>' +
      '</div>';
    }).join("");

    var regOptions = regs.map(function (r) {
      return '<option value="' + esc(r.regular_id || "") + '">' + esc(r.name_cn || r.regular_id || "") + '</option>';
    }).join("") || '<option value="auntie_lin">林阿姨</option>';

    var heldStatusCn = heldErrand ? (ERRAND_STATUS_CN[heldErrand.status] || "进行中") : "";
    var errandPreview = heldErrand
      ? ('当前手里委托：' + esc(heldErrand.title_cn || heldErrand.note_cn || "街坊顺路捎带") + (heldStatusCn ? ('（' + esc(heldStatusCn) + '）') : ""))
      : (townErrands.length ? ('镇上委办：' + esc(townErrands[0].title_cn || townErrands[0].note_cn || "街坊顺路捎带")) : (activeMovErrands.length ? ('街巷动向：' + esc(activeMovErrands[0].purpose_cn || activeMovErrands[0].wooden_sign_cn || "")) : "街口木牌暂无接下中的无偿委办。"));
    var defaultErrandId = (heldErrand && heldErrand.errand_id) || (townErrands[0] && townErrands[0].errand_id) || "errand_lozenge_slope";

    var stampLatest = stamp && stamp.latest ? stamp.latest : null;
    var stampDesc = stampLatest
      ? ('已盖 ' + esc(stamp.count || 0) + ' 枚 · 最新 ' + esc(stampLatest.moisture === "damp" ? ("墨迹未干(" + (stampLatest.seconds_until_dry || 0) + "s)") : "墨迹已干"))
      : ('已盖 ' + esc(stamp.count || 0) + ' 枚 · 左下角有旧磕缺');

    var latestStrip = strips.length ? strips[strips.length - 1] : null;
    var boothDesc = latestStrip
      ? ('已拍 ' + esc(strips.length) + ' 组四格 · ' + (latestStrip.developed ? "黑白底片已显影" : ("显影中 " + Math.round(Number(latestStrip.develop_progress || 0) * 100) + "%")))
      : "桥下红布帘四格黑白胶片亭";

    var courtesyHtml = courtesies.length ? courtesies.map(function (c) {
      var st = c.effective_status || c.status || "active";
      var cid = c.courtesy_id || c.id || "";
      var kind = c.courtesy_kind || "";
      var btn = (st === "active" && Number(c.remaining_uses || 0) > 0)
        ? '<button class="v05-pill-btn" type="button" data-w46-redeem-kind="' + esc(kind) + '" data-w46-redeem-id="' + esc(cid) + '">兑换心意</button>'
        : '<span class="v05-lw-muted">' + esc(COURTESY_STATUS_CN[st] || "已留意") + '</span>';
      return '<div class="v05-lw-chip-row" style="justify-content:space-between">' +
        '<span class="v05-lw-chip">' + esc(COURTESY_LABELS[kind] || c.item_title_cn || "街坊心意") + ' (余 ' + esc(c.remaining_uses || 0) + ')</span>' +
        btn +
      '</div>';
    }).join("") : '<div class="v05-lw-muted">暂无未使用的镇上非货币厚意（零金币）。</div>';

    var presLabel = coWalking ? "并肩同行中" : (PRESENCE_STATE_CN[pp.presence_state] || "各自活动中");
    var knobLabel = SMOKE_KNOB_CN[wd.smoke_knob] || "静默零耗";
    var supplyLabel = SUPPLY_CN[bylaws.supply_lifeline] || (/[一-龥]/.test(String(bylaws.supply_lifeline || "")) ? bylaws.supply_lifeline : "每日早班渡船补给");
    var bioLabel = BIORHYTHM_CN[bylaws.town_biorhythm] || (/[一-龥]/.test(String(bylaws.town_biorhythm || "")) ? bylaws.town_biorhythm : "13:00-15:00 午歇落竹帘");

    mount.innerHTML =
      '<div class="v05-lw-grid">' +
        '<div class="v05-lw-card-sub" id="v05LtCoWalkPill">' +
          '<div class="v05-lw-subhead"><span>同行状态 · 每日小黑板</span><span class="v05-lw-pill' + (coWalking ? ' is-active' : '') + '">' + esc(presLabel) + '</span></div>' +
          '<div class="v05-lw-chip-row">' +
            '<span class="v05-lw-chip">小黑板：' + esc(chalkLine) + '</span>' +
            '<span class="v05-lw-chip">烟火档：' + esc(knobLabel) + '</span>' +
            '<button class="v05-pill-btn" type="button" data-w46-chat-prefill="' + esc("走吧，我们去街上走走，顺便看看小黑板写了什么。") + '">去聊天框约散步</button>' +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05LtBylawsSection">' +
          '<div class="v05-lw-subhead"><span>小镇日常风俗与补给</span><span class="v05-lw-muted">' + esc(supplyLabel) + '</span></div>' +
          '<div class="v05-lw-chip-row">' +
            '<span class="v05-lw-chip">作息：' + esc(bioLabel) + '</span>' +
            (bylawStatus.bamboo_curtains_down_now ? '<span class="v05-lw-pill is-active">午歇竹帘落下</span>' : '') +
            (bylawStatus.free_ginger_tea_urn ? '<span class="v05-lw-pill is-active">渡口免费热姜茶</span>' : '') +
            (bylawStatus.covered_arcade_promenade_active ? '<span class="v05-lw-pill is-active">风雨骑楼穿行</span>' : '') +
            '<span class="v05-lw-chip">良心角：' + esc(trustItem) + '</span>' +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05LtFerryLampSection">' +
          '<div class="v05-lw-subhead"><span>整半点渡轮与暮色街灯</span><span class="v05-lw-pill' + (ferry.prep_whistle_active ? ' is-active' : '') + '">' + esc(ferryBadge) + '</span></div>' +
          '<div class="v05-lw-muted">' + esc(ferry.status_note_cn || '每整点与半点(:00/:30)准时鸣笛靠岸，18:25 末班三声归镇。') + '</div>' +
          '<div class="v05-lw-lamp-bar"><div class="v05-lw-lamp-fill" style="width:' + Math.max(4, warmupPct) + '%"></div></div>' +
          '<div class="v05-lw-chip-row">' +
            '<span class="v05-lw-chip">亮灯点位 ' + litSpots + '/' + (lampKeys.length || 6) + ' · 90s 暖橙预热 ' + warmupPct + '%</span>' +
            (hasFlicker ? '<span class="v05-lw-pill">巷尾一盏老钠灯微闪</span>' : '') +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05LtCarryBagSection">' +
          '<div class="v05-lw-subhead"><span>顺路捎带拎物袋</span><span>' + carryBag.length + '/2</span></div>' +
          bagRows +
          '<div class="v05-lw-inline-form">' +
            '<select class="v05-lw-select" id="v05LtPickupSpot">' +
              (typeof helpers.buildPlaceOptionsHtml === "function"
                ? helpers.buildPlaceOptionsHtml("pickup")
                : '<option value="bakery_corner">街角面包房</option><option value="old_bookshop">旧书店</option><option value="river_pier">河畔渡口</option><option value="coin_laundromat">投币洗衣房</option>') +
            '</select>' +
            '<input class="v05-lw-input" id="v05LtPickupItem" type="text" placeholder="顺手带回物件 (如 热盐卷)" />' +
            '<button class="v05-pill-btn" type="button" id="v05LtPickupBtn">放进拎物袋</button>' +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05LtErrandsSection">' +
          '<div class="v05-lw-subhead"><span>街坊顺路捎带</span><span>0 金币</span></div>' +
          '<div class="v05-lw-muted">' + errandPreview + '</div>' +
          '<div class="v05-lw-inline-form">' +
            '<input type="hidden" id="v05LtErrandId" value="' + esc(defaultErrandId) + '" />' +
            '<input class="v05-lw-input" id="v05LtErrandNote" type="text" placeholder="顺路备忘 (素食无负担)" />' +
            '<button class="v05-pill-btn" type="button" data-w46-errand="claim">揭下委办</button>' +
            '<button class="v05-pill-btn" type="button" data-w46-errand="relay_to_subject">转托接力</button>' +
            '<button class="v05-pill-btn" type="button" data-w46-errand="complete">回销办妥</button>' +
            '<button class="v05-pill-btn" type="button" data-w46-chat-prefill="' + esc("我刚在街口木牌看见一个顺路捎带的活，你要不要一起去？") + '">带去聊天框商量</button>' +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05LtRegularChips">' +
          '<div class="v05-lw-subhead"><span>街坊熟客口味薄本</span></div>' +
          regChipRows +
          '<div class="v05-lw-inline-form">' +
            '<select class="v05-lw-select" id="v05LtRegSelect">' + regOptions + '</select>' +
            '<input class="v05-lw-input" id="v05LtRegTaste" type="text" placeholder="记下偏爱口味 (如 少糖焙茶)" />' +
            '<label class="v05-lw-chip"><input type="checkbox" id="v05LtRegUmbrellaChk" /> 借出的伞未还</label>' +
            '<button class="v05-pill-btn" type="button" id="v05LtRegSaveBtn">写入薄本</button>' +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05LtStampBoothSection">' +
          '<div class="v05-lw-subhead"><span>缺角站台章与四格黑白照相亭</span></div>' +
          '<div class="v05-lw-chip-row"><span class="v05-lw-chip">' + stampDesc + '</span><span class="v05-lw-chip">' + boothDesc + '</span></div>' +
          '<div class="v05-lw-inline-form">' +
            '<select class="v05-lw-select" id="v05LtStampStrength"><option value="steady">稳压居中</option><option value="light">轻按浅痕</option><option value="heavy">重压浓墨</option></select>' +
            '<button class="v05-pill-btn" type="button" id="v05LtStampBtn">盖一枚站台邮戳</button>' +
            '<label class="v05-lw-chip"><input type="checkbox" id="v05LtBoothSplitChk" /> 撕分双份</label>' +
            '<button class="v05-pill-btn" type="button" id="v05LtBoothBtn">拍一组四格黑白照</button>' +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05LtCourtesySection">' +
          '<div class="v05-lw-subhead"><span>街坊熟脸心意</span><span>' + esc((livelihood.summary && livelihood.summary.active_courtesies_count) || 0) + ' 份待用</span></div>' +
          courtesyHtml +
          '<div class="v05-lw-inline-form">' +
            '<select class="v05-lw-select" id="v05LtCourtesyKind">' +
              '<option value="under_counter_48h_book">柜台下预留48h新书</option>' +
              '<option value="rainy_ginger_soup_bonus">雨天热姜茶多一勺</option>' +
              '<option value="drip_coffee_sample_pack">挂耳咖啡试饮包</option>' +
              '<option value="free_lamp_umbrella_repair">免礼修伞修灯</option>' +
            '</select>' +
            '<button class="v05-pill-btn" type="button" id="v05LtGrantCourtesyBtn">记一份非货币厚意</button>' +
          '</div>' +
        '</div>' +
      '</div>';

    bindLivingTownActions(ctx, mount);
  }

  function bindLivingTownActions(ctx, mount) {
    var host = ctx.host;
    var fb = host.querySelector("#v05LtFeedback");
    function pickW46ErrMsg(res, fallback) {
      if (!res) return fallback;
      var msg = res.reason || res.detail || res.reason_code;
      if (!msg && res.data && typeof res.data === "object") {
        msg = res.data.reason || res.data.detail || res.data.reason_code;
      }
      return msg || fallback;
    }
    function postAndHydrate(endpoint, payload, okText, errFallback) {
      return ctx.apiPost(endpoint, payload).then(function (res) {
        if (!res || res.ok === false || (res._httpStatus >= 400)) {
          setFeedback(fb, pickW46ErrMsg(res, errFallback || "操作未完成"), true);
          return res;
        }
        setFeedback(fb, okText || "已记下", false);
        if (typeof helpers.notifyLivingWorldUpdated === "function") {
          helpers.notifyLivingWorldUpdated(endpoint, payload, res);
        }
        return hydrateLivingTown(ctx);
      });
    }
    function postLt(payload, okText) {
      return postAndHydrate("/api/v05/living-town", payload, okText, "操作未完成");
    }

    var pickupBtn = mount.querySelector("#v05LtPickupBtn");
    if (pickupBtn) {
      pickupBtn.addEventListener("click", function () {
        var defSpot = (typeof helpers.defaultPlaceOptionValue === "function") ? helpers.defaultPlaceOptionValue("pickup") : "bakery_corner";
        var spot = (mount.querySelector("#v05LtPickupSpot") && mount.querySelector("#v05LtPickupSpot").value) || defSpot;
        var item = trimText(mount.querySelector("#v05LtPickupItem") && mount.querySelector("#v05LtPickupItem").value, 28) || "热盐卷";
        postLt({ action: "pick_up_on_way_home", spot_id: spot, item_label_cn: item, quantity: 1 }, "已装入顺手拎物袋");
      });
    }

    Array.prototype.forEach.call(mount.querySelectorAll("[data-w46-deliver]"), function (btn) {
      btn.addEventListener("click", function () {
        var idx = Number(btn.getAttribute("data-w46-deliver") || 0);
        var sel = mount.querySelector('[data-deliver-zone="' + idx + '"]');
        var zone = (sel && sel.value) || "table";
        var zoneCn = DELIVER_ZONE_CN[zone] || "家里";
        var lbl = btn.getAttribute("data-deliver-label") || "";
        var payload = { action: "deliver_carried_item", target_zone: zone, item_index: idx };
        if (lbl) payload.item_label_cn = lbl;
        postLt(payload, "已轻放到" + zoneCn).then(function (res) {
          if (res && res.ok !== false && typeof window.nyairoEmitRoomPresenceEcho === "function") {
            try { window.nyairoEmitRoomPresenceEcho("deliver_bag", { item: lbl, zone: zoneCn }); } catch (_e) {}
          }
        });
      });
    });

    Array.prototype.forEach.call(mount.querySelectorAll("[data-w46-chat-prefill]"), function (btn) {
      btn.addEventListener("click", function () {
        var txt = btn.getAttribute("data-w46-chat-prefill") || "";
        if (typeof window.nyairoPrefillRoomChat === "function") {
          window.nyairoPrefillRoomChat(txt);
        }
      });
    });

    Array.prototype.forEach.call(mount.querySelectorAll("[data-w46-errand]"), function (btn) {
      btn.addEventListener("click", function () {
        var op = btn.getAttribute("data-w46-errand");
        var eid = trimText(mount.querySelector("#v05LtErrandId") && mount.querySelector("#v05LtErrandId").value, 48) || "errand_lozenge_slope";
        var note = trimText(mount.querySelector("#v05LtErrandNote") && mount.querySelector("#v05LtErrandNote").value, 80);
        var payload = { action: "claim_or_relay_town_errand", op: op, errand_id: eid };
        if (note) payload.note_cn = note;
        postLt(payload, "委办状态已更新");
      });
    });

    var regBtn = mount.querySelector("#v05LtRegSaveBtn");
    if (regBtn) {
      regBtn.addEventListener("click", function () {
        var rid = (mount.querySelector("#v05LtRegSelect") && mount.querySelector("#v05LtRegSelect").value) || "auntie_lin";
        var taste = trimText(mount.querySelector("#v05LtRegTaste") && mount.querySelector("#v05LtRegTaste").value, 16) || "清淡素汤";
        var umb = Boolean(mount.querySelector("#v05LtRegUmbrellaChk") && mount.querySelector("#v05LtRegUmbrellaChk").checked);
        var payload = { action: "observe_regular_taste_note", regular_id: rid, taste_note_cn: taste };
        if (umb) payload.open_thread = "borrowed_umbrella_unreturned";
        postLt(payload, "薄本记录已更新");
      });
    }

    var stampBtn = mount.querySelector("#v05LtStampBtn");
    if (stampBtn) {
      stampBtn.addEventListener("click", function () {
        var strength = (mount.querySelector("#v05LtStampStrength") && mount.querySelector("#v05LtStampStrength").value) || "steady";
        postLt({ action: "stamp_station_postmark", spot_id: "river_pier", press_strength: strength, close_notebook_immediately: false }, "已加盖缺角站台章");
      });
    }

    var boothBtn = mount.querySelector("#v05LtBoothBtn");
    if (boothBtn) {
      boothBtn.addEventListener("click", function () {
        var split = Boolean(mount.querySelector("#v05LtBoothSplitChk") && mount.querySelector("#v05LtBoothSplitChk").checked);
        postLt({ action: "snap_four_frame_photobooth", split_mode: split }, "四格黑白底片曝光完成");
      });
    }

    var grantBtn = mount.querySelector("#v05LtGrantCourtesyBtn");
    if (grantBtn) {
      grantBtn.addEventListener("click", function () {
        var kind = (mount.querySelector("#v05LtCourtesyKind") && mount.querySelector("#v05LtCourtesyKind").value) || "under_counter_48h_book";
        postAndHydrate("/api/v07/v03-ecology", {
          action: "grant_or_redeem_town_courtesy",
          op: "grant",
          courtesy_kind: kind
        }, "已记下熟客非货币厚意", "记录厚意失败");
      });
    }

    Array.prototype.forEach.call(mount.querySelectorAll("[data-w46-redeem-kind]"), function (btn) {
      btn.addEventListener("click", function () {
        var kind = btn.getAttribute("data-w46-redeem-kind") || "";
        var cid = btn.getAttribute("data-w46-redeem-id") || "";
        var payload = { action: "grant_or_redeem_town_courtesy", op: "redeem", courtesy_kind: kind };
        if (cid) {
          payload.target_id = cid;
          payload.item_ref = cid;
        }
        postAndHydrate("/api/v07/v03-ecology", payload, "已领取熟客心意", "使用厚意失败");
      });
    });
  }

  function hydrateLivingTown(ctx) {
    return Promise.all([
      ctx.apiGet("/api/v05/living-town").catch(function () { return null; }),
      ctx.apiGet("/api/v07/v03-ecology").catch(function () { return null; })
    ]).then(function (pair) {
      renderLivingTownSection(ctx, pair[0], pair[1]);
      return pair[0];
    });
  }

  function renderHomeCraftSection(ctx, hcDoc) {
    var host = ctx.host;
    var esc = ctx.esc;
    var mount = host.querySelector("#v05HcWave46Mount");
    if (!mount) return;
    var d = (hcDoc && hcDoc.data) ? hcDoc.data : (hcDoc || {});
    var sw = d.shortwave_callsign || d.shortwave_station || {};
    var lunar = d.lunar_and_conch || d.lunar_pulse || {};
    var pulse = d.daily_distant_pulse || d.distant_pulse || {};
    var notes = Array.isArray(d.pitfall_map_notes) ? d.pitfall_map_notes : [];
    var cartons = (d.moving_carton && Array.isArray(d.moving_carton.cartons)) ? d.moving_carton.cartons : [];
    var activeCartons = cartons.filter(function (c) {
      if (!c) return false;
      if (String(c.status || "").toUpperCase() === "UNPACKING") return true;
      return Array.isArray(c.items) && c.items.some(function (it) { return it && !it.unpacked; });
    });

    var cartonHighlightHtml = activeCartons.length ? activeCartons.map(function (c) {
      var rem = Array.isArray(c.items) ? c.items.filter(function (it) { return it && !it.unpacked; }).length : 0;
      return '<div class="v05-hc-carton-highlight" id="v05HcCartonHighlight">' +
        '<strong>玄关搬家纸箱待拆 · 来自 ' + esc(c.origin_town_cn || "旧镇") + '</strong>' +
        '<div class="v05-lw-muted">尚余 ' + esc(rem) + ' 件贴身旧物正等待拆入日常角落。</div>' +
      '</div>';
    }).join("") : "";

    var notesHtml = notes.length ? notes.slice(-6).map(function (n) {
      var isPartnerBlue = (n.color_mode === "warm_blue_pen" || n.author_side === "partner" || n.actor_side === "partner");
      var encLabel = ENCOUNTER_KIND_CN[n.encounter_kind] || (/[一-龥]/.test(String(n.encounter_kind || "")) ? n.encounter_kind : "");
      return '<div class="v05-hc-pitfall-row">' +
        '<span><span class="v05-hc-pen-badge ' + (isPartnerBlue ? 'is-warm-blue' : 'is-gray-pencil') + '">' + (isPartnerBlue ? '温蓝笔' : '浅灰铅笔') + '</span> ' + esc(spotName(n.place_id)) + ' · ' + esc(n.note_cn || "") + '</span>' +
        '<span class="v05-lw-muted">' + esc(encLabel) + '</span>' +
      '</div>';
    }).join("") : '<div class="v05-lw-muted">尚未在手绘镇图记下双色笔避坑提醒。</div>';

    var callsignTxt = sw.callsign || "未签发 24 位呼号";
    var strengthPct = sw.callsign ? Math.round(Number(sw.strength == null ? 1 : sw.strength) * 100) : 0;
    var pulseTitle = pulse.label_cn || pulse.summary_cn || "海风微响";

    mount.innerHTML =
      '<div class="v05-lw-grid">' +
        cartonHighlightHtml +
        '<div class="v05-lw-card-sub" id="v05HcShortwaveSection">' +
          '<div class="v05-lw-subhead"><span>短波气象台呼号</span><span class="v05-lw-pill' + (sw.callsign && !sw.decayed_to_white_noise ? ' is-active' : '') + '">' + esc(callsignTxt) + '</span></div>' +
          '<div class="v05-lw-chip-row">' +
            '<span class="v05-lw-chip">清晰度 ' + esc(strengthPct) + '% · 48h 归于白噪音</span>' +
            (lunar.phase_label_cn ? '<span class="v05-lw-chip">月相：' + esc(lunar.phase_label_cn) + (lunar.low_tide_white_conch_available ? ' (白海螺已露)' : '') + '</span>' : '') +
            (pulse.active ? '<span class="v05-lw-pill is-active">远方三秒回响：' + esc(pulseTitle) + '</span>' : '') +
          '</div>' +
          '<div class="v05-lw-inline-form">' +
            '<button class="v05-pill-btn" type="button" id="v05HcMintCallsignBtn">签发此刻呼号</button>' +
            '<input class="v05-lw-input" id="v05HcCallsignInput" type="text" maxlength="24" placeholder="NY5-XXXX-XXXX-XXXX-XXXXX" />' +
            '<button class="v05-pill-btn" type="button" id="v05HcTuneCallsignBtn">调谐验证</button>' +
          '</div>' +
        '</div>' +

        '<div class="v05-lw-card-sub" id="v05HcPitfallSection">' +
          '<div class="v05-lw-subhead"><span>双色笔手绘街巷提醒</span><span>' + esc(notes.length) + '/24</span></div>' +
          notesHtml +
          '<div class="v05-lw-inline-form">' +
            '<select class="v05-lw-select" id="v05HcPitfallPlace">' +
              (typeof helpers.buildPlaceOptionsHtml === "function"
                ? helpers.buildPlaceOptionsHtml("pitfall")
                : '<option value="bakery_corner">街角面包房</option><option value="old_bookshop">旧书店</option><option value="river_pier">河畔渡口</option><option value="coin_laundromat">投币洗衣房</option><option value="hillside_overlook">半山观景台</option><option value="blank_grove">无名林地</option>') +
            '</select>' +
            '<input class="v05-lw-input" id="v05HcPitfallNote" type="text" maxlength="80" placeholder="写一句亲历遮雨/打烊提醒" />' +
            '<button class="v05-pill-btn" type="button" id="v05HcAddPitfallBtn">温蓝笔记一笔</button>' +
          '</div>' +
        '</div>' +
      '</div>';

    var fb = host.querySelector("#v05HcFeedback");
    function postHc(payload, okMsg) {
      return ctx.apiPost("/api/v05/home-craft", payload).then(function (res) {
        if (!res || res.ok === false || (res._httpStatus >= 400)) {
          var hcErr = (res && (res.reason || res.detail || res.reason_code)) ||
            (res && res.data && (res.data.reason || res.data.detail || res.data.reason_code)) || "操作未成功";
          setFeedback(fb, hcErr, true);
          return res;
        }
        setFeedback(fb, okMsg || "已保存", false);
        if (typeof helpers.notifyLivingWorldUpdated === "function") {
          helpers.notifyLivingWorldUpdated("/api/v05/home-craft", payload, res);
        }
        return ctx.apiGet("/api/v05/home-craft").then(function (fresh) {
          renderHomeCraftSection(ctx, fresh);
          return fresh;
        });
      });
    }

    var mintBtn = mount.querySelector("#v05HcMintCallsignBtn");
    if (mintBtn) {
      mintBtn.addEventListener("click", function () {
        postHc({ action: "mint_shortwave_callsign" }, "已签发 24 位短波气象呼号");
      });
    }

    var tuneBtn = mount.querySelector("#v05HcTuneCallsignBtn");
    if (tuneBtn) {
      tuneBtn.addEventListener("click", function () {
        var val = trimText(mount.querySelector("#v05HcCallsignInput") && mount.querySelector("#v05HcCallsignInput").value, 24).toUpperCase();
        postHc({ action: "tune_shortwave_callsign", callsign: val }, "已完成短波呼号校验");
      });
    }

    var pitBtn = mount.querySelector("#v05HcAddPitfallBtn");
    if (pitBtn) {
      pitBtn.addEventListener("click", function () {
        var defPlace = (typeof helpers.defaultPlaceOptionValue === "function") ? helpers.defaultPlaceOptionValue("pitfall") : "bakery_corner";
        var place = (mount.querySelector("#v05HcPitfallPlace") && mount.querySelector("#v05HcPitfallPlace").value) || defPlace;
        var note = trimText(mount.querySelector("#v05HcPitfallNote") && mount.querySelector("#v05HcPitfallNote").value, 80);
        if (!note) {
          setFeedback(fb, "请先写下一句实况提醒", true);
          return;
        }
        postHc({ action: "record_pitfall_map_note", place_id: place, note_cn: note, color_mode: "warm_blue_pen" }, "温蓝笔提醒已落图");
      });
    }
  }

  api._w46MountLivingTown = function (ctx) {
    renderLivingTownSection(ctx, { regulars: ctx.regs }, null);
    return hydrateLivingTown(ctx);
  };

  api._w46MountHomeCraft = function (ctx) {
    if (ctx.previewState) {
      renderHomeCraftSection(ctx, ctx.previewState);
      return Promise.resolve(ctx.previewState);
    }
    return ctx.apiGet("/api/v05/home-craft").then(function (fresh) {
      renderHomeCraftSection(ctx, fresh);
      return fresh;
    });
  };

  if (typeof api.renderLivingTownCard === "function") {
    var origRenderLt = api.renderLivingTownCard;
    api.renderLivingTownCard = function (host, opts) {
      return Promise.resolve(origRenderLt(host, opts)).then(function (res) {
        if (host && host._w46LtPromise) {
          return host._w46LtPromise.then(function () { return res; });
        }
        return res;
      });
    };
  }

  if (typeof api.renderHomeCraftCard === "function") {
    var origRenderHc = api.renderHomeCraftCard;
    api.renderHomeCraftCard = function (host, previewState, opts) {
      return Promise.resolve(origRenderHc(host, previewState, opts)).then(function (res) {
        if (host && host._w46HcPromise) {
          return host._w46HcPromise.then(function () { return res; });
        }
        return res;
      });
    };
  }
})();
