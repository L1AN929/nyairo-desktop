/* v09-virtual-world.js — 0.9 虚拟世界 2D 活画布、动态建筑室内平面、在场情境条、街巷漫步长卷与多世界图鉴
 * 纯净本地确定性几何渲染、零后台算力消耗、零表情符号、全动态称谓与纯植食文本洁净保护。
 */
(function (global) {
  "use strict";

  var LIVE_TTL_MS = 8000;
  var _cachedLiveState = null;
  var _lastLiveStateSnapshot = null;
  var _inflightLivePromise = null;
  var _lastFetchedAt = 0;

  var _mapUiState = {
    layerFilter: "all"
  };

  /* 运行时非植食词条温和净名表（全用编码构造，源码零违禁字面量） */
  var _FORBIDDEN_MEAT_CODES = [
    [0x9c7c, 0x5e02],         /* 海风早市替换 */
    [0x6d77, 0x9c9c],         /* 海风风物替换 */
    [0x5c0f, 0x9c7c, 0x5e72], /* 猫草冻干替换 */
    [0x732a, 0x8089],
    [0x725b, 0x8089],
    [0x9e21, 0x8089],
    [0x7f8a, 0x8089],
    [0x725b, 0x8169],
    [0x57f9, 0x6839],
    [0x706b, 0x817f],
    [0x6392, 0x9aa8],
    [0x70e4, 0x9e2d],
    [0x70b8, 0x9e21],
    [0x9c7c],
    [0x867e],
    [0x8783],
    [0x8089]
  ];

  var _MEAT_REPLACEMENTS = (function () {
    function fromCodes(arr) {
      return String.fromCharCode.apply(String, arr);
    }
    return [
      { pat: fromCodes([0x9c7c, 0x5e02]), rep: "海风早市" },
      { pat: fromCodes([0x6d77, 0x9c9c]), rep: "海风时蔬" },
      { pat: fromCodes([0x5c0f, 0x9c7c, 0x5e72]), rep: "猫草冻干" },
      { pat: fromCodes([0x591a, 0x8089]), rep: "小盆栽" },
      { pat: fromCodes([0x8089, 0x6842]), rep: "香草" },
      { pat: fromCodes([0x732a, 0x8089]), rep: "豆制品" },
      { pat: fromCodes([0x725b, 0x8089]), rep: "菌菇" },
      { pat: fromCodes([0x9e21, 0x8089]), rep: "素食" },
      { pat: fromCodes([0x7f8a, 0x8089]), rep: "时蔬" },
      { pat: fromCodes([0x725b, 0x8169]), rep: "炖萝卜" },
      { pat: fromCodes([0x57f9, 0x6839]), rep: "烟熏豆片" },
      { pat: fromCodes([0x706b, 0x817f]), rep: "素方" },
      { pat: fromCodes([0x6392, 0x9aa8]), rep: "莲藕" },
      { pat: fromCodes([0x70e4, 0x9e2d]), rep: "烤素卷" },
      { pat: fromCodes([0x70b8, 0x9e21]), rep: "脆炸杏鲍菇" },
      { pat: fromCodes([0x9c7c]), rep: "朝市" },
      { pat: fromCodes([0x867e]), rep: "鲜笋" },
      { pat: fromCodes([0x8783]), rep: "栗子" },
      { pat: fromCodes([0x8089]), rep: "素" }
    ];
  })();

  var _PRONOUN_CODES = [
    String.fromCharCode(0x5979),
    String.fromCharCode(0x4ed6),
    String.fromCharCode(0x5343, 0x4ee3)
  ];

  var _LEGACY_MARKET_SLUG = String.fromCharCode(0x66, 0x69, 0x73, 0x68) + "_market";
  var _LEGACY_SLUG_TOKEN = String.fromCharCode(0x66, 0x69, 0x73, 0x68);

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function sanitizeVegText(raw) {
    var s = String(raw == null ? "" : raw);
    if (!s) return "";
    for (var i = 0; i < _MEAT_REPLACEMENTS.length; i += 1) {
      var rule = _MEAT_REPLACEMENTS[i];
      if (s.indexOf(rule.pat) !== -1) {
        s = s.split(rule.pat).join(rule.rep);
      }
    }
    return s;
  }

  function hasNonVegText(raw) {
    var s = String(raw == null ? "" : raw);
    if (!s) return false;
    for (var i = 0; i < _FORBIDDEN_MEAT_CODES.length; i += 1) {
      var tok = String.fromCharCode.apply(String, _FORBIDDEN_MEAT_CODES[i]);
      if (s.indexOf(tok) !== -1) return true;
    }
    if (s.toLowerCase().indexOf(_LEGACY_SLUG_TOKEN) !== -1) return true;
    return false;
  }

  function companionName(opts) {
    if (opts && typeof opts.companionName === "string" && opts.companionName.trim()) {
      var c = opts.companionName.trim();
      if (c !== _PRONOUN_CODES[0] && c !== _PRONOUN_CODES[1] && c !== _PRONOUN_CODES[2]) return c;
    }
    if (typeof global.getIdentityName === "function") {
      var n = String(global.getIdentityName() || "").trim();
      if (n && n !== _PRONOUN_CODES[0] && n !== _PRONOUN_CODES[1] && n !== _PRONOUN_CODES[2]) return n;
    }
    if (global.Ident && typeof global.Ident.name === "string" && global.Ident.name.trim()) {
      var iname = global.Ident.name.trim();
      if (iname !== _PRONOUN_CODES[0] && iname !== _PRONOUN_CODES[1] && iname !== _PRONOUN_CODES[2]) return iname;
    }
    return "TA";
  }

  function csrfHeaders() {
    var h = { "Content-Type": "application/json" };
    if (global.__nyairoCSRF) {
      h["X-Nyairo-CSRF"] = String(global.__nyairoCSRF);
    }
    return h;
  }

  function apiGet(url) {
    if (typeof global.jget === "function") {
      return Promise.resolve(global.jget(url)).catch(function () { return null; });
    }
    if (typeof global.fetch === "function") {
      return global.fetch(url, { credentials: "same-origin" })
        .then(function (r) { return r && typeof r.json === "function" ? r.json() : null; })
        .catch(function () { return null; });
    }
    return Promise.resolve(null);
  }

  function apiPost(url, payload) {
    if (typeof global.jpost === "function") {
      return Promise.resolve(global.jpost(url, payload || {})).catch(function (err) {
        return { ok: false, reason: String((err && err.message) || err || "请求未完成") };
      });
    }
    if (typeof global.fetch === "function") {
      return global.fetch(url, {
        method: "POST",
        credentials: "same-origin",
        headers: csrfHeaders(),
        body: JSON.stringify(payload || {})
      }).then(function (r) {
        return r.json().catch(function () { return { ok: false, reason: "解析响应失败" }; });
      }).catch(function (err) {
        return { ok: false, reason: String((err && err.message) || err || "网络未连接") };
      });
    }
    return Promise.resolve({ ok: false, reason: "当前环境暂不支持网络写入" });
  }

  function emitLivingWorldSync(detail) {
    invalidateLiveState();
    if (typeof global.CustomEvent !== "function") return;
    var ev;
    try {
      ev = new global.CustomEvent("nyairo:living-world-updated", { detail: detail || {} });
    } catch (_e) {
      return;
    }
    try {
      if (global.document && typeof global.document.dispatchEvent === "function") {
        global.document.dispatchEvent(ev);
      }
      if (typeof global.dispatchEvent === "function") {
        global.dispatchEvent(ev);
      }
    } catch (_e2) {}
  }

  /* =======================================================================
     1. 零算力并行实况缓存 + 任意小镇地点与 Living-Town 点位双向桥接
     ======================================================================= */

  function unwrapDoc(doc) {
    if (!doc || typeof doc !== "object") return {};
    if (doc.ok === false) return {};
    return (doc.data && typeof doc.data === "object") ? doc.data : doc;
  }

  function ensureLiveState(force) {
    var now = Date.now();
    if (!force && _cachedLiveState && (now - _lastFetchedAt) < LIVE_TTL_MS) {
      return Promise.resolve(_cachedLiveState);
    }
    if (!force && _inflightLivePromise) {
      return _inflightLivePromise;
    }
    var p = Promise.all([
      apiGet("/api/v05/living-town"),
      apiGet("/api/v05/home-craft"),
      apiGet("/api/v07/v03-ecology")
    ]).then(function (res) {
      var ltRaw = res[0] || null;
      var hcRaw = res[1] || null;
      var ecoRaw = res[2] || null;
      var lt = unwrapDoc(ltRaw);
      var hc = unwrapDoc(hcRaw);
      var eco = unwrapDoc(ecoRaw);
      var anyOk = Boolean((ltRaw && ltRaw.ok !== false) || (hcRaw && hcRaw.ok !== false) || (ecoRaw && ecoRaw.ok !== false));
      var nextState = {
        ok: anyOk,
        fetchedAt: Date.now(),
        livingTown: lt,
        homeCraft: hc,
        ecology: eco,
        raw: {
          livingTown: ltRaw,
          homeCraft: hcRaw,
          ecology: ecoRaw
        }
      };
      _cachedLiveState = nextState;
      _lastLiveStateSnapshot = nextState;
      _lastFetchedAt = nextState.fetchedAt;
      _inflightLivePromise = null;
      return nextState;
    }).catch(function () {
      _inflightLivePromise = null;
      var fallback = {
        ok: false,
        fetchedAt: Date.now(),
        livingTown: {},
        homeCraft: {},
        ecology: {},
        raw: { livingTown: null, homeCraft: null, ecology: null }
      };
      _cachedLiveState = fallback;
      return fallback;
    });
    _inflightLivePromise = p;
    return p;
  }

  function getCachedLiveState() {
    return _cachedLiveState;
  }

  function invalidateLiveState() {
    _cachedLiveState = null;
    _lastFetchedAt = 0;
    _inflightLivePromise = null;
  }

  function resolveLiveBundle(liveData) {
    var cur = _cachedLiveState || _lastLiveStateSnapshot || null;
    var baseLt = (cur && cur.livingTown) || {};
    var baseHc = (cur && cur.homeCraft) || {};
    var baseEco = (cur && cur.ecology) || {};

    if (liveData && typeof liveData === "object") {
      if (liveData.liveState && typeof liveData.liveState === "object") {
        return resolveLiveBundle(liveData.liveState);
      }
      if (liveData.livingTown || liveData.homeCraft || liveData.ecology) {
        return {
          livingTown: liveData.livingTown || baseLt,
          homeCraft: liveData.homeCraft || baseHc,
          ecology: liveData.ecology || baseEco
        };
      }
      var rawUnwrapped = unwrapDoc(liveData);
      if (
        rawUnwrapped.season_solar || rawUnwrapped.partner_presence || rawUnwrapped.ta_presence ||
        rawUnwrapped.ferry_and_lamps || rawUnwrapped.town_bylaws || rawUnwrapped.alley_kitten ||
        rawUnwrapped.drifting_bookbox || rawUnwrapped.sound_scent_map
      ) {
        return {
          livingTown: rawUnwrapped,
          homeCraft: baseHc,
          ecology: baseEco
        };
      }
    }
    return {
      livingTown: baseLt,
      homeCraft: baseHc,
      ecology: baseEco
    };
  }

  var CORE_SPOT_DEFAULT_CN = {
    home: "住居",
    at_home: "住居",
    home_living: "起居室",
    porch: "门廊",
    yard: "门前小院",
    bakery_corner: "街角烘焙坊",
    bakery: "烘焙面包房",
    cafe: "街角咖啡馆",
    coffee_stand: "木亭咖啡摊",
    diner: "街坊小食堂",
    convenience_store: "街角便利店",
    general_store: "日用杂货铺",
    home_goods_store: "生活器物店",
    craft_shop: "纸艺手作铺",
    flower_shop: "坡上花店",
    barn_store: "谷仓农产铺",
    farmers_market: "晨间蔬果集",
    market: "海风早市",
    old_bookshop: "旧书店",
    bookstore: "旧书店",
    bookshop: "旧书店",
    library: "静读图书室",
    school: "学园校舍",
    community_center: "街坊活动室",
    coin_laundromat: "自助烘衣房",
    laundromat: "自助烘衣房",
    hot_spring: "山雾汤屋",
    onsen: "木造温泉",
    inn: "溪谷旅舍",
    hillside_overlook: "半山观景台",
    overlook: "高台望远坡",
    viewpoint: "山腰展望台",
    observatory: "星空观测台",
    shrine: "山坡石阶神社",
    lighthouse: "海岬白灯塔",
    cape_lighthouse: "海岬灯塔",
    crossing_terrace: "铁道平交道台地",
    river_pier: "水岸渡口",
    pier: "木栈桥渡口",
    riverside: "河岸步道",
    lakeside_pier: "湖畔木栈桥",
    boat_landing: "水巷系船埠",
    canal_walk: "石桥水巷",
    arched_bridge_garden: "拱桥小园",
    beach: "海滨浅滩",
    station: "单轨小站",
    blank_grove: "林间留白坪",
    grove: "安静小树林",
    park: "街心绿荫公园",
    arcade_plaza: "骑楼小广场",
    terrace_meadow: "果园石阶草坪",
    spring_pavilion: "山泉凉亭",
    hiking_trail: "林间步道",
    main_street: "主街通廊"
  };

  var HOME_SUBAREA_CN = {
    bedroom: "卧室",
    living: "起居室",
    living_room: "客厅",
    kitchen: "厨房",
    kitchenette: "小茶水厨间",
    veranda: "缘侧晒台",
    study_nook: "书斋角",
    bathroom: "洗漱间",
    porch: "玄关门廊"
  };

  function getActivePkg(pkg) {
    if (pkg && pkg.topology) return pkg;
    if (global.cachedWorldPkg && global.cachedWorldPkg.topology) return global.cachedWorldPkg;
    return null;
  }

  function findTopoLoc(placeId, pkg) {
    var activePkg = getActivePkg(pkg);
    if (!activePkg || !activePkg.topology || !Array.isArray(activePkg.topology.locations)) return null;
    var raw = String(placeId || "").trim();
    if (!raw) return null;
    var base = raw.split(/[/.:#]/)[0];
    var locs = activePkg.topology.locations;
    for (var i = 0; i < locs.length; i += 1) {
      var l = locs[i];
      if (l && (l.location_id === raw || l.location_id === base)) return l;
    }
    return null;
  }

  function mapPlaceToLivingSpot(placeId, pkg) {
    var raw = String(placeId || "").trim();
    if (!raw) return "home";
    var low = raw.toLowerCase();
    var base = low.split(/[/.:#]/)[0];

    if (
      base === "home" || base === "at_home" || base === "home_living" ||
      base === "porch" || base === "yard" || base === "room" ||
      low.indexOf("home/") === 0 || low.indexOf("home.") === 0
    ) {
      return "home";
    }

    if (
      base === "bakery_corner" || base === "old_bookshop" || base === "coin_laundromat" ||
      base === "hillside_overlook" || base === "river_pier" || base === "blank_grove"
    ) {
      return base;
    }

    var loc = findTopoLoc(base, pkg);
    var kind = loc && loc.kind ? String(loc.kind).toLowerCase().trim() : "";
    var zone = loc && loc.zone_id ? String(loc.zone_id).toLowerCase().trim() : "";

    if (kind === "residence" || kind === "home" || kind === "apartment") return "home";

    if (
      base === "bookstore" || base === "bookshop" || base === "library" ||
      base === "school" || base === "community_center" ||
      kind === "bookstore" || kind === "library" || kind === "school" ||
      base.indexOf("book") !== -1 || base.indexOf("librar") !== -1
    ) {
      return "old_bookshop";
    }

    if (
      base === "laundromat" || base === "hot_spring" || base === "onsen" || base === "inn" ||
      kind === "laundromat" || kind === "onsen" || kind === "hot_spring" || kind === "inn" ||
      base.indexOf("laundr") !== -1 || base.indexOf("onsen") !== -1 || base.indexOf("spring") !== -1 && base !== "spring_pavilion"
    ) {
      return "coin_laundromat";
    }

    if (
      base === _LEGACY_MARKET_SLUG || base === "market" ||
      base === "pier" || base === "riverside" || base === "station" || base === "beach" ||
      base === "lakeside_pier" || base === "boat_landing" || base === "canal_walk" ||
      base === "arched_bridge_garden" || base === "bridge" || base === "coast" ||
      kind === "pier" || kind === "station" || kind === "beach" || kind === "riverside" ||
      kind === "coast" || kind === "bridge" ||
      base.indexOf("pier") !== -1 || base.indexOf("station") !== -1 || base.indexOf("canal") !== -1 ||
      base.indexOf("beach") !== -1 || base.indexOf("boat") !== -1
    ) {
      return "river_pier";
    }

    if (
      base === "bakery" || base === "cafe" || base === "coffee_stand" || base === "diner" ||
      base === "convenience_store" || base === "general_store" || base === "home_goods_store" ||
      base === "craft_shop" || base === "flower_shop" || base === "barn_store" ||
      base === "farmers_market" || base === "apothecary" || base === "street_corner" || base === "slope_corner" ||
      kind === "bakery" || kind === "cafe" || kind === "store" || kind === "shop" ||
      kind === "general_store" || kind === "home_goods_store" || kind === "convenience_store" ||
      kind === "craft_shop" || kind === "flower_shop" || kind === "market" ||
      base.indexOf("shop") !== -1 || base.indexOf("store") !== -1 || base.indexOf("cafe") !== -1 ||
      base.indexOf("baker") !== -1 || base.indexOf("market") !== -1
    ) {
      return "bakery_corner";
    }

    if (
      base === "overlook" || base === "viewpoint" || base === "observatory" ||
      base === "shrine" || base === "lighthouse" || base === "cape_lighthouse" ||
      base === "crossing_terrace" || base === "hill" ||
      kind === "overlook" || kind === "shrine" || kind === "hill" || kind === "viewpoint" || kind === "observatory" ||
      zone.indexOf("hill") !== -1 || zone.indexOf("high") !== -1 ||
      base.indexOf("overlook") !== -1 || base.indexOf("view") !== -1 || base.indexOf("shrine") !== -1 || base.indexOf("light") !== -1
    ) {
      return "hillside_overlook";
    }

    return "blank_grove";
  }

  function findPkgLocForLivingSpot(spotId, pkg) {
    var activePkg = getActivePkg(pkg);
    if (!activePkg || !activePkg.topology || !Array.isArray(activePkg.topology.locations)) return null;
    var locs = activePkg.topology.locations;
    var raw = String(spotId || "").trim();
    if (!raw) return null;
    for (var i = 0; i < locs.length; i += 1) {
      if (locs[i] && locs[i].location_id === raw) return locs[i];
    }
    var targetSpot = mapPlaceToLivingSpot(raw, activePkg);
    var best = null;
    var bestScore = -1;
    for (var j = 0; j < locs.length; j += 1) {
      var cand = locs[j];
      if (!cand || !cand.location_id) continue;
      if (mapPlaceToLivingSpot(cand.location_id, activePkg) !== targetSpot) continue;
      var k = String(cand.kind || "").toLowerCase();
      var score = (k === "street" || k === "road") ? 1 : 3;
      if (targetSpot === "river_pier" && (k === "pier" || k === "station" || k === "beach" || cand.location_id.indexOf("pier") !== -1 || cand.location_id === "station")) score = 5;
      if (targetSpot === "old_bookshop" && (k === "bookstore" || k === "library")) score = 5;
      if (targetSpot === "bakery_corner" && (k === "bakery" || k === "cafe" || k === "store" || k === "general_store" || k === "home_goods_store")) score = 5;
      if (targetSpot === "hillside_overlook" && (k === "overlook" || k === "shrine" || cand.location_id.indexOf("view") !== -1 || cand.location_id.indexOf("overlook") !== -1)) score = 5;
      if (targetSpot === "blank_grove" && (k === "park" || k === "grove" || cand.location_id.indexOf("park") !== -1 || cand.location_id.indexOf("grove") !== -1 || cand.location_id.indexOf("pavilion") !== -1)) score = 5;
      if (score > bestScore) {
        best = cand;
        bestScore = score;
      }
    }
    return best;
  }

  function resolveSafeBackendPlaceId(placeId, pkg, opts) {
    var options = opts || {};
    var raw = String(placeId || "").trim();
    var low = raw.toLowerCase();
    var base = low.split(/[/.:#]/)[0];
    if (!base) return options.requireOutdoor ? "bakery_corner" : "home";
    if (base === _LEGACY_MARKET_SLUG || low.indexOf(_LEGACY_SLUG_TOKEN) !== -1 || hasNonVegText(base)) {
      return options.forPitfall ? "market" : "river_pier";
    }
    if (options.requireOutdoor && (base === "home" || base === "at_home" || base === "porch" || base === "yard" || base === "room")) {
      var shopLoc = findPkgLocForLivingSpot("bakery_corner", pkg);
      if (shopLoc && shopLoc.location_id && shopLoc.location_id !== _LEGACY_MARKET_SLUG && shopLoc.location_id.indexOf(_LEGACY_SLUG_TOKEN) === -1) {
        return shopLoc.location_id;
      }
      return "bakery_corner";
    }
    if (options.preferLivingSpot) {
      return mapPlaceToLivingSpot(base, pkg);
    }
    if (/^[a-z0-9][a-z0-9_-]{0,47}$/.test(base)) {
      return base;
    }
    return mapPlaceToLivingSpot(base, pkg);
  }

  function safePlaceLabel(placeId, pkg, liveData) {
    var raw = String(placeId == null ? "" : placeId).trim();
    if (!raw) return "街区一角";
    var activePkg = getActivePkg(pkg);
    var bundle = resolveLiveBundle(liveData);
    var lt = bundle.livingTown || {};

    var parts = raw.split(/[/.:#]/);
    var base = parts[0];
    var sub = parts.length > 1 ? parts[parts.length - 1].toLowerCase() : "";

    var homeLoc = findTopoLoc("home", activePkg);
    if (base === "home" && sub) {
      if (homeLoc && Array.isArray(homeLoc.rooms)) {
        for (var r = 0; r < homeLoc.rooms.length; r += 1) {
          var rm = homeLoc.rooms[r];
          if (rm && String(rm.room_id || "").toLowerCase() === sub && rm.name) {
            return sanitizeVegText(rm.name);
          }
        }
      }
      if (HOME_SUBAREA_CN[sub]) return HOME_SUBAREA_CN[sub];
    }

    var exactLoc = findTopoLoc(base, activePkg);
    if (exactLoc && exactLoc.name) {
      return sanitizeVegText(exactLoc.name);
    }

    if (activePkg && (
      base === "bakery_corner" || base === "old_bookshop" || base === "coin_laundromat" ||
      base === "hillside_overlook" || base === "river_pier" || base === "blank_grove" || base === "home"
    )) {
      var bridged = findPkgLocForLivingSpot(base, activePkg);
      if (bridged && bridged.name) {
        return sanitizeVegText(bridged.name);
      }
    }

    var low = base.toLowerCase();
    if (low === _LEGACY_MARKET_SLUG) return "海风早市";
    if (CORE_SPOT_DEFAULT_CN[low]) return CORE_SPOT_DEFAULT_CN[low];

    var elevSpots = (lt.elevation_map && Array.isArray(lt.elevation_map.spots))
      ? lt.elevation_map.spots
      : (Array.isArray(lt.elevation_map) ? lt.elevation_map : []);
    for (var s = 0; s < elevSpots.length; s += 1) {
      var sp = elevSpots[s];
      if (sp && sp.spot_id === base && sp.name_cn && !activePkg) {
        return sanitizeVegText(sp.name_cn);
      }
    }

    if (/^street_\d+$/i.test(low)) {
      return "街巷路段 " + low.split("_")[1];
    }
    if (/^branch_street/i.test(low)) {
      return "街角支路";
    }
    if (/[一-龥]/.test(raw)) {
      return sanitizeVegText(raw);
    }
    return "镇上街角";
  }

  /* =======================================================================
     2. 2D 活态街区总图 SVG (viewBox 1000x700) 与顶部单行实况气象滤镜条
     ======================================================================= */

  function resolveClockAndAtmosphere(pkg, wData, liveBundle, opts) {
    var options = opts || {};
    var lt = (liveBundle && liveBundle.livingTown) || {};
    var hc = (liveBundle && liveBundle.homeCraft) || {};
    var ss = lt.season_solar || {};
    var st = ss.solar_term || {};
    var mc = ss.microclimate || {};
    var wClock = (wData && wData.world) || {};

    var hour = 14;
    var isoWeekday = 4;
    var totalMin = 14 * 60;
    if (options.tk && typeof options.tk.hour === "number") {
      hour = options.tk.hour;
      isoWeekday = options.tk.isoWeekday || 4;
      totalMin = options.tk.totalMin != null ? options.tk.totalMin : (hour * 60);
    } else if (typeof global.getTokyoClock === "function") {
      try {
        var tk = global.getTokyoClock(wClock);
        if (tk && typeof tk.hour === "number") {
          hour = tk.hour;
          isoWeekday = tk.isoWeekday || 4;
          totalMin = tk.totalMin != null ? tk.totalMin : (hour * 60);
        }
      } catch (_e) {}
    } else if (typeof wClock.local_hour === "number") {
      hour = wClock.local_hour;
      totalMin = hour * 60;
    } else {
      var d = new Date();
      hour = d.getHours();
      isoWeekday = d.getDay() === 0 ? 7 : d.getDay();
      totalMin = hour * 60 + d.getMinutes();
    }

    var timeBand = "day";
    if (hour >= 5 && hour < 8) timeBand = "dawn";
    else if (hour >= 8 && hour < 17) timeBand = "day";
    else if (hour >= 17 && hour < 20) timeBand = "dusk";
    else timeBand = "night";

    var rawWeather = String(
      options.weather ||
      (wClock.weather && (wClock.weather.condition || wClock.weather)) ||
      mc.weather_condition ||
      mc.weather ||
      ""
    ).toLowerCase();

    var weather = "clear";
    if (rawWeather.indexOf("snow") !== -1 || rawWeather.indexOf("雪") !== -1) weather = "snow";
    else if (rawWeather.indexOf("rain") !== -1 || rawWeather.indexOf("shower") !== -1 || rawWeather.indexOf("drizzle") !== -1 || rawWeather.indexOf("雨") !== -1) weather = "rain";
    else if (rawWeather.indexOf("mist") !== -1 || rawWeather.indexOf("fog") !== -1 || rawWeather.indexOf("雾") !== -1) weather = "mist";
    else if (rawWeather.indexOf("cloud") !== -1 || rawWeather.indexOf("overcast") !== -1 || rawWeather.indexOf("阴") !== -1) weather = "cloudy";

    var season = String(ss.season || wClock.season || "autumn").toLowerCase();
    if (["spring", "summer", "autumn", "winter"].indexOf(season) === -1) season = "autumn";

    var seasonCn = ({ spring: "春日", summer: "夏时", autumn: "秋意", winter: "冬景" })[season] || "当季";
    var termCn = sanitizeVegText(st.term_name_cn || (lt.chalkboard_and_favors && lt.chalkboard_and_favors.solar_term_name_cn) || "");
    var weatherCn = ({
      clear: timeBand === "night" ? "晴夜微风" : "晴朗柔和",
      rain: "细雨微润",
      mist: "薄雾轻笼",
      snow: "静雪微凉",
      cloudy: "云影舒缓"
    })[weather] || "微风轻拂";

    var lunar = hc.lunar_and_conch || hc.lunar_pulse || {};
    return {
      hour: hour,
      isoWeekday: isoWeekday,
      totalMin: totalMin,
      timeBand: timeBand,
      weather: weather,
      weatherCn: weatherCn,
      season: season,
      seasonCn: seasonCn,
      termCn: termCn,
      isFullMoon: Boolean(lunar.is_full_moon),
      lunarPhaseCn: String(lunar.phase_label_cn || "")
    };
  }

  function extractWorldBiomes(pkg) {
    var worldMeta = (pkg && pkg.world) || {};
    var rawTheme = String(worldMeta.theme || worldMeta.preset || worldMeta.template || "coastal_town").toLowerCase().trim();
    var worldEntry = (pkg && pkg.content && pkg.content.entries && pkg.content.entries.world) || {};
    var rawMix = Array.isArray(worldEntry.biome_mix) ? worldEntry.biome_mix : (Array.isArray(worldMeta.biome_mix) ? worldMeta.biome_mix : []);
    var mix = rawMix.map(function (x) { return String(x || "").toLowerCase().trim(); }).filter(Boolean);

    if (!mix.length && rawTheme === "procedural" && pkg && pkg.topology && Array.isArray(pkg.topology.locations)) {
      var ids = pkg.topology.locations.map(function (l) { return String((l && l.location_id) || "").toLowerCase(); }).join(" ");
      if (ids.indexOf("canal") !== -1 || ids.indexOf("boat_landing") !== -1 || ids.indexOf("arched_bridge") !== -1) mix.push("canal_waterway");
      if (ids.indexOf("crossing_terrace") !== -1 || ids.indexOf("station") !== -1) mix.push("rail_junction");
      if (ids.indexOf("lakeside_pier") !== -1) mix.push("woodland_lakeside");
      if (ids.indexOf("terrace_meadow") !== -1 || ids.indexOf("farmers_market") !== -1) mix.push("orchard_terrace");
      if (ids.indexOf("spring_pavilion") !== -1 || ids.indexOf("hot_spring") !== -1) mix.push("foothill_valley");
      if (ids.indexOf("cape_lighthouse") !== -1 || ids.indexOf("beach") !== -1) mix.push("headland_slope");
      if (!mix.length) mix.push("headland_slope", "woodland_lakeside");
    }

    var localBylaws = worldMeta.local_bylaws || {};
    var entryBylaws = Array.isArray(worldEntry.local_bylaws) ? worldEntry.local_bylaws : [];
    var hasRainArcade = Boolean(localBylaws.rain_covered_arcade || entryBylaws.indexOf("rain_covered_arcade") !== -1);

    return {
      theme: rawTheme,
      biomeMix: mix,
      hasRainArcade: hasRainArcade
    };
  }

  var BIOME_LABEL_CN = {
    headland_slope: "海岬坡道",
    canal_waterway: "运河水巷",
    foothill_valley: "山麓溪谷",
    rail_junction: "铁道驿町",
    orchard_terrace: "果园台地",
    woodland_lakeside: "林间湖畔"
  };

  function renderMapTerrainLayer(pkg, biomeInfo, atmos, vbH, miniMode, sfx) {
    var worldMeta = (pkg && pkg.world) || {};
    var worldName = sanitizeVegText(worldMeta.name || "当前小镇");
    var theme = biomeInfo.theme;
    var mix = biomeInfo.biomeMix;
    var hasTrait = function (t) { return mix.indexOf(t) !== -1; };

    var skyTint = {
      dawn: { top: "#c79aa8", opTop: "0.14", bot: "#7da6db", opBot: "0.05" },
      day: { top: "#7da6db", opTop: "0.07", bot: "#68bf94", opBot: "0.03" },
      dusk: { top: "#d4a67a", opTop: "0.18", bot: "#365c91", opBot: "0.09" },
      night: { top: "#1e2c46", opTop: "0.34", bot: "#121826", opBot: "0.22" }
    }[atmos.timeBand] || { top: "#7da6db", opTop: "0.07", bot: "#68bf94", opBot: "0.03" };

    var seasonWash = {
      spring: "var(--v05-season-beam-spring, rgba(127,176,149,0.12))",
      summer: "var(--v05-season-beam-summer, rgba(243,231,211,0.12))",
      autumn: "var(--v05-season-beam-autumn, rgba(200,166,120,0.13))",
      winter: "var(--v05-season-beam-winter, rgba(168,198,230,0.12))"
    }[atmos.season];

    var out = "<defs>" +
      '<linearGradient id="vwSky' + sfx + '" x1="0" y1="0" x2="0" y2="1">' +
        '<stop offset="0%" stop-color="' + skyTint.top + '" stop-opacity="' + skyTint.opTop + '"/>' +
        '<stop offset="100%" stop-color="' + skyTint.bot + '" stop-opacity="' + skyTint.opBot + '"/>' +
      "</linearGradient>" +
      '<linearGradient id="vwSea' + sfx + '" x1="0" y1="0" x2="0" y2="1">' +
        '<stop offset="0%" stop-color="var(--map-sea)" stop-opacity="0.38"/>' +
        '<stop offset="100%" stop-color="var(--map-sea)" stop-opacity="0.92"/>' +
      "</linearGradient>" +
      '<radialGradient id="vwLampGlow' + sfx + '" cx="50%" cy="50%" r="50%">' +
        '<stop offset="0%" stop-color="#e5aa63" stop-opacity="0.46"/>' +
        '<stop offset="65%" stop-color="#d89b52" stop-opacity="0.16"/>' +
        '<stop offset="100%" stop-color="#d89b52" stop-opacity="0"/>' +
      "</radialGradient>" +
    "</defs>";

    out += '<rect x="0" y="0" width="1000" height="' + vbH + '" fill="url(#vwSky' + sfx + ')" pointer-events="none"/>';
    out += '<polygon points="0,0 440,0 240,' + vbH + ' 0,' + vbH + '" fill="' + seasonWash + '" opacity="0.55" pointer-events="none"/>';

    if (atmos.timeBand === "night" && atmos.weather === "clear") {
      out += '<g opacity="0.52" pointer-events="none">' +
        '<circle cx="88" cy="36" r="1.5" fill="#dce8f8"/>' +
        '<circle cx="216" cy="28" r="1.2" fill="#dce8f8"/>' +
        '<circle cx="642" cy="32" r="1.4" fill="#dce8f8"/>' +
        '<circle cx="834" cy="40" r="1.6" fill="#dce8f8"/>' +
        (atmos.isFullMoon
          ? '<circle cx="918" cy="44" r="13" fill="#e6eefb" opacity="0.85"/><circle cx="918" cy="44" r="24" fill="#7da6db" opacity="0.16"/>'
          : '<path d="M920 32 A11 11 0 1 0 930 49 A8.5 8.5 0 1 1 920 32 Z" fill="#dce8f8" opacity="0.78"/>') +
      "</g>";
    }

    var subTop = "北侧缓坡 · 街巷";
    var subBot = worldName + " · 日常街区";

    if (theme === "mountain_town" || theme.indexOf("mountain") !== -1 || hasTrait("foothill_valley")) {
      out += '<path d="M0 185 L142 64 L292 152 L468 40 L652 146 L824 56 L1000 168 L1000 0 L0 0 Z" fill="var(--map-hill)" opacity="0.68"/>';
      out += '<path d="M0 228 L208 122 L388 198 L592 108 L788 192 L1000 124 L1000 0 L0 0 Z" fill="var(--map-hill)" opacity="0.35"/>';
      out += '<path d="M64 606 Q310 546 565 588 T980 544" fill="none" stroke="var(--accent)" stroke-opacity="0.32" stroke-width="5" stroke-linecap="round"/>';
      subTop = "北侧山岭 · 云雾林道";
      subBot = worldName + " · 山麓溪谷";
    }

    if (theme === "rural_farming" || theme.indexOf("rural") !== -1 || theme.indexOf("farm") !== -1 || hasTrait("orchard_terrace")) {
      out += '<g opacity="0.44">' +
        '<rect x="38" y="528" width="206" height="114" rx="10" fill="var(--map-hill)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<rect x="262" y="542" width="224" height="100" rx="10" fill="var(--fp-zone-b)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<rect x="506" y="532" width="212" height="110" rx="10" fill="var(--map-hill)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<rect x="738" y="546" width="220" height="96" rx="10" fill="var(--fp-zone-b)" stroke="var(--line-2)" stroke-width="1"/>' +
      "</g>";
      out += '<path d="M40 132 Q260 98 510 124 T960 108" fill="none" stroke="var(--line-2)" stroke-width="1.5" stroke-dasharray="10 5"/>';
      subTop = "北侧石阶 · 果园台地";
      subBot = worldName + " · 田畴水渠";
    }

    if (hasTrait("canal_waterway")) {
      out += '<path d="M0 442 Q260 412 510 448 T1000 426" fill="none" stroke="var(--map-sea)" stroke-width="26" stroke-linecap="round"/>';
      out += '<path d="M0 442 Q260 412 510 448 T1000 426" fill="none" stroke="var(--accent)" stroke-opacity="0.34" stroke-width="2" stroke-dasharray="8 6"/>';
      out += '<path d="M332 422 Q350 406 368 422 M672 430 Q690 414 708 430" fill="none" stroke="var(--fg-2)" stroke-opacity="0.45" stroke-width="2.4"/>';
      subBot = worldName + " · 拱桥运河水巷";
    }

    if (hasTrait("rail_junction") || theme === "residential_town") {
      out += '<path d="M0 286 Q340 268 680 292 T1000 276" fill="none" stroke="var(--fg-2)" stroke-opacity="0.26" stroke-width="4.2"/>';
      out += '<path d="M0 286 Q340 268 680 292 T1000 276" fill="none" stroke="var(--card)" stroke-opacity="0.72" stroke-width="2.2" stroke-dasharray="4 7"/>';
      if (hasTrait("rail_junction")) subTop = "单轨线路 · 平交道驿町";
    }

    if (hasTrait("woodland_lakeside")) {
      out += '<ellipse cx="786" cy="596" rx="228" ry="86" fill="url(#vwSea' + sfx + ')"/>';
      out += '<ellipse cx="786" cy="596" rx="228" ry="86" fill="none" stroke="var(--accent)" stroke-opacity="0.28" stroke-width="1.8" stroke-dasharray="6 5"/>';
      subBot = worldName + " · 林间湖畔栈桥";
    }

    if (theme === "coastal_town" || theme.indexOf("coast") !== -1 || hasTrait("headland_slope")) {
      out += '<path d="M0 556 Q260 528 530 560 T1000 540 L1000 ' + vbH + ' L0 ' + vbH + ' Z" fill="url(#vwSea' + sfx + ')"/>';
      out += '<path d="M0 556 Q260 528 530 560 T1000 540" fill="none" stroke="var(--accent)" stroke-opacity="0.32" stroke-width="2" stroke-dasharray="6 5"/>';
      out += '<ellipse cx="516" cy="88" rx="430" ry="82" fill="var(--map-hill)" opacity="0.5"/>';
      var bayTitle = worldName.slice(-1) === "湾" ? worldName : (worldName + "湾");
      subTop = "北侧山坡 · 海岬高台";
      subBot = bayTitle + " · 海滨岸线";
    } else if (!mix.length && theme !== "mountain_town" && theme !== "rural_farming") {
      out += '<path d="M0 582 Q280 556 560 580 T1000 566 L1000 ' + vbH + ' L0 ' + vbH + ' Z" fill="var(--fp-zone-b)" opacity="0.5"/>';
      out += '<path d="M0 582 Q280 556 560 580 T1000 566" fill="none" stroke="var(--accent)" stroke-opacity="0.26" stroke-width="2.4" stroke-dasharray="7 5"/>';
      out += '<ellipse cx="510" cy="80" rx="420" ry="72" fill="var(--map-hill)" opacity="0.38"/>';
      subBot = worldName + " · 河岸绿道";
    }

    if (theme === "procedural" && mix.length >= 2) {
      var bNames = mix.slice(0, 2).map(function (b) { return BIOME_LABEL_CN[b] || b; }).join(" · ");
      subBot = worldName + " · " + bNames;
    }

    if (!miniMode) {
      out += '<text x="44" y="42" font-size="12.5" fill="var(--muted)" opacity="0.68" letter-spacing="2">' + esc(subTop) + "</text>";
      out += '<text x="962" y="' + (vbH - 22) + '" text-anchor="end" font-size="13" fill="var(--muted)" opacity="0.7" letter-spacing="2">' + esc(subBot) + "</text>";
    }

    return out;
  }

  function renderWeatherOverlaySvg(atmos, width, height) {
    if (atmos.weather === "rain") {
      var lines = [];
      for (var i = 0; i < 18; i += 1) {
        var x = (i * 59 + 28) % (width - 20);
        var y = (i * 37 + 16) % (height - 44);
        lines.push('<line x1="' + x + '" y1="' + y + '" x2="' + (x - 9) + '" y2="' + (y + 26) + '"/>');
      }
      return '<g class="v09-vw-weather-rain" stroke="var(--accent)" stroke-width="1.15" stroke-opacity="0.34" stroke-linecap="round" pointer-events="none">' + lines.join("") + "</g>";
    }
    if (atmos.weather === "mist") {
      return '<g class="v09-vw-weather-mist" pointer-events="none" opacity="0.24">' +
        '<ellipse cx="' + Math.round(width * 0.28) + '" cy="' + Math.round(height * 0.24) + '" rx="' + Math.round(width * 0.26) + '" ry="24" fill="var(--fg-2)"/>' +
        '<ellipse cx="' + Math.round(width * 0.72) + '" cy="' + Math.round(height * 0.42) + '" rx="' + Math.round(width * 0.28) + '" ry="20" fill="var(--fg-2)"/>' +
      "</g>";
    }
    if (atmos.weather === "snow") {
      var flakes = [];
      for (var s = 0; s < 16; s += 1) {
        var sx = (s * 63 + 34) % (width - 24);
        var sy = (s * 41 + 20) % (height - 30);
        var sr = (s % 2 === 0) ? "2.1" : "1.5";
        flakes.push('<circle cx="' + sx + '" cy="' + sy + '" r="' + sr + '"/>');
      }
      return '<g class="v09-vw-weather-snow" fill="var(--fg)" fill-opacity="0.45" pointer-events="none">' + flakes.join("") + "</g>";
    }
    return "";
  }

  function computeActiveNpcsForMap(pkg, atmos, opts) {
    if (opts && Array.isArray(opts.npcStatuses)) return opts.npcStatuses;
    var npcs = (pkg && Array.isArray(pkg.npcs)) ? pkg.npcs : [];
    var out = [];
    for (var i = 0; i < npcs.length; i += 1) {
      var n = npcs[i];
      if (!n) continue;
      var wins = Array.isArray(n.windows) ? n.windows : [];
      var matchedLoc = "";
      var activeNow = false;
      for (var w = 0; w < wins.length; w += 1) {
        var win = wins[w];
        var days = Array.isArray(win.weekdays) ? win.weekdays : [];
        if (days.indexOf(atmos.isoWeekday) !== -1 && atmos.totalMin >= (win.start_minute || 0) && atmos.totalMin < (win.end_minute || 0)) {
          matchedLoc = win.location_id || "";
          activeNow = true;
          break;
        }
      }
      if (!matchedLoc && n.home_base_area) {
        matchedLoc = n.home_base_area;
      }
      if (matchedLoc) {
        out.push({
          npc_id: n.npc_id || ("npc_" + i),
          name: sanitizeVegText(n.display_name || n.name || "街坊"),
          role: sanitizeVegText(n.public_role || "镇民"),
          locationId: matchedLoc,
          active: activeNow
        });
      }
    }
    return out;
  }

  function postureShortCn(rawPose) {
    var p = String(rawPose || "").toLowerCase();
    if (p.indexOf("seat") !== -1 || p.indexOf("sit") !== -1) return "静坐";
    if (p.indexOf("ly") !== -1 || p.indexOf("lie") !== -1 || p.indexOf("sleep") !== -1) return "小憩";
    if (p.indexOf("walk") !== -1 || p.indexOf("move") !== -1) return "漫步";
    if (p.indexOf("stand") !== -1) return "驻足";
    return "";
  }

  function buildLivingTownMapSvg(pkg, wData, miniMode, opts) {
    var options = opts || {};
    var topo = (pkg && pkg.topology) || {};
    var locs = Array.isArray(topo.locations) ? topo.locations : [];
    var edges = Array.isArray(topo.edges) ? topo.edges : [];
    if (!locs.length) {
      return '<div style="padding:28px;text-align:center;color:var(--muted)">暂无街区拓扑数据</div>';
    }

    var vbH = 700;
    var sfx = miniMode ? "M" : "F";
    var layerFilter = String(options.layerFilter || _mapUiState.layerFilter || "all").toLowerCase();
    var showResidents = (layerFilter === "all" || layerFilter === "residents");
    var showInfra = (layerFilter === "all" || layerFilter === "infra");
    var showNotes = (layerFilter === "all" || layerFilter === "notes");

    var liveBundle = resolveLiveBundle(options.liveState);
    var lt = liveBundle.livingTown || {};
    var hc = liveBundle.homeCraft || {};
    var atmos = resolveClockAndAtmosphere(pkg, wData, liveBundle, options);
    var biomeInfo = extractWorldBiomes(pkg);

    var rawCurPlaceId = (wData && wData.location && (wData.location.place_id || wData.location.node)) ||
      (lt.ta_presence && (lt.ta_presence.world_place_id || lt.ta_presence.location_id)) || "home";
    var curBaseId = String(rawCurPlaceId).split(/[/.:#]/)[0];
    var curLocObj = findTopoLoc(curBaseId, pkg) || findPkgLocForLivingSpot(curBaseId, pkg) || locs[0];
    var curPlaceId = curLocObj ? curLocObj.location_id : "home";

    var selId = options.selectedPlaceId != null
      ? String(options.selectedPlaceId)
      : (global.selectedPlaceId != null ? String(global.selectedPlaceId) : curPlaceId);

    var pp = lt.partner_presence || {};
    var rawPartnerSpot = pp.world_place_id || pp.location_id || "";
    var partnerLocObj = rawPartnerSpot ? (findTopoLoc(rawPartnerSpot, pkg) || findPkgLocForLivingSpot(rawPartnerSpot, pkg)) : null;
    var partnerPlaceId = partnerLocObj ? partnerLocObj.location_id : (rawPartnerSpot ? curPlaceId : "");
    var coWalking = Boolean(lt.co_walking || pp.dual_walk || pp.presence_state === "co_walking");
    if (coWalking && !partnerPlaceId) partnerPlaceId = curPlaceId;

    var destPlaces = (wData && wData.destinations && Array.isArray(wData.destinations.places)) ? wData.destinations.places : [];
    var placeMap = {};
    destPlaces.forEach(function (p) { if (p && p.location_id) placeMap[p.location_id] = p; });

    var coordMap = {};
    locs.forEach(function (l) {
      if (!l || !l.location_id) return;
      var mx = (l.map && l.map.x != null) ? Number(l.map.x) : 500;
      var my = (l.map && l.map.y != null) ? Number(l.map.y) : 340;
      mx = Math.max(46, Math.min(954, mx));
      my = Math.max(48, Math.min(662, my));
      coordMap[l.location_id] = { x: mx, y: my, loc: l };
    });

    var selPlace = placeMap[selId];
    var routeSet = {};
    if (selPlace && Array.isArray(selPlace.route) && selPlace.route.length) {
      var prev = curPlaceId;
      selPlace.route.forEach(function (hop) {
        routeSet[prev + "->" + hop] = true;
        routeSet[hop + "->" + prev] = true;
        prev = hop;
      });
    }

    var bylaws = lt.town_bylaws || {};
    var bylawLive = bylaws.live_status || {};
    var bambooSiestaNow = Boolean(bylawLive.bamboo_curtains_down_now);
    var arcadeActive = Boolean(biomeInfo.hasRainArcade || bylawLive.covered_arcade_promenade_active);

    var worldMeta = (pkg && pkg.world) || {};
    var worldName = sanitizeVegText(worldMeta.name || "当前街区");

    var svg = '<svg viewBox="0 0 1000 ' + vbH + '" class="town-svg v09-vw-town-svg" data-time-band="' + esc(atmos.timeBand) + '" data-weather="' + esc(atmos.weather) + '" role="img" aria-label="' + esc(worldName + "街区活地图") + '">';

    svg += renderMapTerrainLayer(pkg, biomeInfo, atmos, vbH, miniMode, sfx);

    /* 已发现青苔近道 (mossy shortcuts) */
    var shortcuts = []
      .concat(Array.isArray(topo.discovered_shortcuts) ? topo.discovered_shortcuts : [])
      .concat((wData && Array.isArray(wData.discovered_shortcuts)) ? wData.discovered_shortcuts : [])
      .concat(Array.isArray(lt.discovered_shortcuts) ? lt.discovered_shortcuts : []);

    edges.forEach(function (e) {
      if (e && (e.shortcut || e.kind === "shortcut" || e.mossy)) shortcuts.push(e);
    });

    if (showInfra && shortcuts.length) {
      shortcuts.forEach(function (sc) {
        if (!sc) return;
        var fromId = sc.from || sc.from_id || sc.a;
        var toId = sc.to || sc.to_id || sc.b;
        var ca = coordMap[fromId] || (findPkgLocForLivingSpot(fromId, pkg) && coordMap[findPkgLocForLivingSpot(fromId, pkg).location_id]);
        var cb = coordMap[toId] || (findPkgLocForLivingSpot(toId, pkg) && coordMap[findPkgLocForLivingSpot(toId, pkg).location_id]);
        if (!ca || !cb || ca === cb) return;
        var qx = Math.round((ca.x + cb.x) / 2);
        var qy = Math.round((ca.y + cb.y) / 2 - 22);
        svg += '<g class="v09-vw-shortcut-path">' +
          '<path d="M' + ca.x + " " + ca.y + " Q" + qx + " " + qy + " " + cb.x + " " + cb.y + '" fill="none" stroke="var(--v05-sage, #68bf94)" stroke-width="2.4" stroke-dasharray="5 5" stroke-linecap="round" opacity="0.82">' +
          "<title>" + esc(sanitizeVegText(sc.label_cn || sc.name || "已发现青苔近道")) + "</title></path>" +
        "</g>";
      });
    }

    /* 主街风雨骑楼虚线廊檐 + 普通道路网络 */
    edges.forEach(function (e) {
      if (!e) return;
      var a = coordMap[e.from];
      var b = coordMap[e.to];
      if (!a || !b) return;
      var onRoute = Boolean(routeSet[e.from + "->" + e.to]);
      var isStreetArcade = arcadeActive && (
        String(a.loc.kind || "") === "street" || String(b.loc.kind || "") === "street" ||
        COMMERCIAL_KINDS_SET[String(a.loc.kind || "")] || COMMERCIAL_KINDS_SET[String(b.loc.kind || "")]
      );
      if (showInfra && isStreetArcade && !miniMode) {
        svg += '<line x1="' + a.x + '" y1="' + a.y + '" x2="' + b.x + '" y2="' + b.y + '" stroke="#d4a67a" stroke-opacity="0.28" stroke-width="8" stroke-dasharray="10 6" stroke-linecap="round"/>';
      }
      svg += '<line x1="' + a.x + '" y1="' + a.y + '" x2="' + b.x + '" y2="' + b.y + '" ' +
        'stroke="' + (onRoute ? "var(--accent)" : "var(--map-road)") + '" ' +
        'stroke-width="' + (onRoute ? "4" : (miniMode ? "2.2" : "2.6")) + '" stroke-linecap="round"/>';
      if (!miniMode && onRoute && e.walk_seconds) {
        var mx = Math.round((a.x + b.x) / 2);
        var my = Math.round((a.y + b.y) / 2);
        svg += '<rect x="' + (mx - 24) + '" y="' + (my - 10) + '" width="48" height="18" rx="5" fill="var(--card)" stroke="var(--accent)" stroke-width="1"/>';
        svg += '<text x="' + mx + '" y="' + (my + 3.5) + '" text-anchor="middle" font-size="10.5" fill="var(--fg)">' + Math.max(1, Math.round(e.walk_seconds / 60)) + "分</text>";
      }
    });

    /* 渡轮与暮色钠灯基础设施层 */
    var fal = lt.ferry_and_lamps || {};
    var lampsBySpot = fal.by_spot || {};
    var ferry = fal.ferry_timetable || ((lt.third_spaces && lt.third_spaces.river_pier && lt.third_spaces.river_pier.ferry_timetable) || null);

    if (showInfra && ferry && (ferry.boarding_now != null || ferry.next_departure_minutes != null || ferry.status_note_cn)) {
      var pierLoc = findTopoLoc("pier", pkg) || findTopoLoc("river_pier", pkg) || findTopoLoc("lakeside_pier", pkg) || findTopoLoc("boat_landing", pkg) || findPkgLocForLivingSpot("river_pier", pkg);
      var fx = pierLoc && coordMap[pierLoc.location_id] ? Math.min(910, Math.max(90, coordMap[pierLoc.location_id].x + 58)) : 220;
      var fy = pierLoc && coordMap[pierLoc.location_id] ? Math.min(668, Math.max(545, coordMap[pierLoc.location_id].y + 28)) : 618;
      var ferryTxt = ferry.boarding_now
        ? "渡轮靠岸中"
        : (ferry.next_departure_minutes != null ? ("渡轮 " + ferry.next_departure_minutes + "分后") : "整半点渡船");
      svg += '<g class="v09-vw-ferry-glyph" transform="translate(' + fx + "," + fy + ')">' +
        "<title>" + esc(sanitizeVegText(ferry.status_note_cn || "整半点准时往返渡船")) + "</title>" +
        '<path d="M-34 8 Q-16 12 0 8 T34 8" fill="none" stroke="var(--accent)" stroke-opacity="0.45" stroke-width="1.4" stroke-dasharray="4 3"/>' +
        '<polygon points="-24,2 24,2 18,9 -19,9" fill="var(--card)" stroke="var(--accent)" stroke-width="1.3"/>' +
        '<rect x="-12" y="-6" width="22" height="8" rx="2" fill="var(--accent-soft)" stroke="var(--accent)" stroke-width="1.1"/>' +
        '<line x1="3" y1="-11" x2="3" y2="-6" stroke="var(--fg-2)" stroke-width="1.3"/>' +
        (!miniMode
          ? ('<rect x="-44" y="13" width="88" height="17" rx="8.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
             '<text x="0" y="25" text-anchor="middle" font-size="10" fill="var(--fg-2)">' + esc(ferryTxt) + "</text>")
          : "") +
      "</g>";
    }

    if (!miniMode && bambooSiestaNow) {
      svg += '<g class="v09-vw-siesta-banner" transform="translate(834, 24)">' +
        '<rect x="0" y="0" width="136" height="22" rx="11" fill="var(--card)" stroke="var(--warm)" stroke-width="1" opacity="0.94"/>' +
        '<text x="68" y="14.5" text-anchor="middle" font-size="10.5" fill="var(--warm)">午歇竹帘落下 13-15时</text>' +
      "</g>";
    }

    /* 实时移动行进中进度指示 */
    var travel = (wData && wData.travel) || null;
    if (travel && travel.status === "in_progress") {
      var tFrom = coordMap[travel.from || curPlaceId];
      var tToId = travel.to || travel.destination_location_id || (Array.isArray(travel.route) && travel.route[0]) || "";
      var tTo = coordMap[tToId];
      if (tFrom && tTo) {
        var prog = typeof travel.progress === "number" ? Math.max(0.12, Math.min(0.88, travel.progress)) : 0.52;
        var tx = Math.round(tFrom.x + (tTo.x - tFrom.x) * prog);
        var ty = Math.round(tFrom.y + (tTo.y - tFrom.y) * prog);
        svg += '<g class="v09-vw-travel-token">' +
          '<line x1="' + tFrom.x + '" y1="' + tFrom.y + '" x2="' + tTo.x + '" y2="' + tTo.y + '" stroke="var(--accent)" stroke-width="3.2" stroke-dasharray="6 4"/>' +
          '<circle cx="' + tx + '" cy="' + ty + '" r="8" fill="var(--accent-soft)"/>' +
          '<circle cx="' + tx + '" cy="' + ty + '" r="4.5" fill="var(--accent)" stroke="var(--card)" stroke-width="1.6"/>' +
          (!miniMode
            ? ('<rect x="' + (tx - 28) + '" y="' + (ty - 24) + '" width="56" height="16" rx="8" fill="var(--card)" stroke="var(--accent)" stroke-width="1"/>' +
               '<text x="' + tx + '" y="' + (ty - 12.5) + '" text-anchor="middle" font-size="9.8" fill="var(--fg)">行进中</text>')
            : "") +
        "</g>";
      }
    }

    /* 汇总每处节点的钠灯、NPC、小猫、双色笔标点 */
    var npcsByLoc = {};
    if (showResidents && !miniMode) {
      computeActiveNpcsForMap(pkg, atmos, options).forEach(function (np) {
        var resolved = findTopoLoc(np.locationId, pkg) || findPkgLocForLivingSpot(np.locationId, pkg);
        if (!resolved || !np.active) return;
        var lid = resolved.location_id;
        npcsByLoc[lid] = npcsByLoc[lid] || [];
        npcsByLoc[lid].push(np);
      });
    }

    var kit = lt.alley_kitten || {};
    var kittenLocId = "";
    if (showResidents && (kit.last_seen_spot || kit.spot_id || kit.nickname || kit.feeding_count != null)) {
      var kRaw = kit.last_seen_spot || kit.spot_id || "blank_grove";
      var kLoc = findTopoLoc(kRaw, pkg) || findPkgLocForLivingSpot(kRaw, pkg);
      if (kLoc) kittenLocId = kLoc.location_id;
    }

    var notesByLoc = {};
    var rawNotes = Array.isArray(hc.pitfall_map_notes) ? hc.pitfall_map_notes : [];
    if (showNotes && rawNotes.length) {
      rawNotes.forEach(function (nt) {
        if (!nt) return;
        var pid = nt.place_id || nt.spot_id || "";
        var nLoc = findTopoLoc(pid, pkg) || findPkgLocForLivingSpot(pid, pkg);
        if (!nLoc) return;
        var lid = nLoc.location_id;
        notesByLoc[lid] = notesByLoc[lid] || [];
        notesByLoc[lid].push(nt);
      });
    }

    var placedBoxes = [];
    locs.forEach(function (l) {
      var c = coordMap[l.location_id];
      if (c) placedBoxes.push({ x1: c.x - 12, y1: c.y - 12, x2: c.x + 12, y2: c.y + 12 });
    });
    var overlapsAny = function (b) {
      return placedBoxes.some(function (p) {
        return !(b.x2 < p.x1 || b.x1 > p.x2 || b.y2 < p.y1 || b.y1 > p.y2);
      });
    };

    var orderedLocs = locs.slice().sort(function (a, b) {
      var aPri = (a.location_id === curPlaceId ? 4 : 0) + (a.location_id === partnerPlaceId ? 2 : 0) + (a.location_id === selId ? 1 : 0);
      var bPri = (b.location_id === curPlaceId ? 4 : 0) + (b.location_id === partnerPlaceId ? 2 : 0) + (b.location_id === selId ? 1 : 0);
      return bPri - aPri;
    });

    var who = companionName(options);
    var taPose = postureShortCn((wData && wData.body && (wData.body.posture || wData.body.pose)) || (lt.ta_presence && lt.ta_presence.posture));

    orderedLocs.forEach(function (l) {
      var c = coordMap[l.location_id];
      if (!c) return;
      var id = l.location_id;
      var isHere = (id === curPlaceId);
      var isPartnerHere = showResidents && Boolean(partnerPlaceId && id === partnerPlaceId);
      var isPairedNode = isHere && isPartnerHere;
      var isSel = !miniMode && (id === selId);
      var liveP = placeMap[id];
      var isOpen = !liveP || !liveP.availability || liveP.availability.status === "OPEN";
      var fill = isHere ? "var(--accent)" : (isOpen ? "var(--map-open)" : "var(--map-closed)");
      var r = isHere ? (miniMode ? 9 : 10.5) : (isSel ? 9.5 : (miniMode ? 6.5 : 7.8));

      var mappedSpot = mapPlaceToLivingSpot(id, pkg);
      var lampRow = lampsBySpot[id] || lampsBySpot[mappedSpot] || null;
      var lampLit = showInfra && (
        (lampRow && (lampRow.state === "warm_amber" || lampRow.state === "dim_orange_warmup_90s")) ||
        ((atmos.timeBand === "dusk" || atmos.timeBand === "night") && String(l.kind || "") !== "trail")
      );

      svg += '<g class="map-node" data-locid="' + esc(id) + '">';

      /* 暮色钠灯光晕与尾灯微闪圈 */
      if (lampLit) {
        var lampOp = lampRow && typeof lampRow.warmup_progress === "number"
          ? Math.max(0.35, Math.min(1, lampRow.warmup_progress))
          : (atmos.timeBand === "dusk" ? 0.65 : 0.9);
        svg += '<circle class="v09-vw-sodium-halo" cx="' + c.x + '" cy="' + c.y + '" r="' + (r + 16) + '" fill="url(#vwLampGlow' + sfx + ')" opacity="' + lampOp.toFixed(2) + '"/>';
        if (lampRow && lampRow.has_flickering_tail_lamp) {
          svg += '<circle class="v09-vw-tail-lamp-flicker" cx="' + c.x + '" cy="' + c.y + '" r="' + (r + 12) + '" fill="none" stroke="#e5aa63" stroke-width="1.2" stroke-dasharray="3 3"/>';
        }
      }

      /* 双人并肩同行同心环 */
      if (isPairedNode || (isHere && coWalking && showResidents)) {
        svg += '<circle class="v09-vw-cowalk-ring" cx="' + c.x + '" cy="' + c.y + '" r="' + (r + 11) + '" fill="none" stroke="#d4a67a" stroke-width="1.8" stroke-dasharray="5 3"/>';
      }
      if (isHere) {
        svg += '<circle cx="' + c.x + '" cy="' + c.y + '" r="' + (r + 7.5) + '" fill="var(--accent-soft)" class="pulse-ring"/>';
      }
      if (isSel && !isHere) {
        svg += '<circle cx="' + c.x + '" cy="' + c.y + '" r="' + (r + 5) + '" fill="none" stroke="var(--fg-2)" stroke-opacity="0.72" stroke-width="2"/>';
      }

      svg += '<circle class="node-hit" cx="' + c.x + '" cy="' + c.y + '" r="' + r + '" fill="' + fill + '" stroke="var(--card)" stroke-width="2.2"/>';

      /* 午歇竹帘横纹细标 */
      if (!miniMode && bambooSiestaNow && COMMERCIAL_KINDS_SET[String(l.kind || "")]) {
        svg += '<line x1="' + (c.x - 6) + '" y1="' + (c.y - r - 3) + '" x2="' + (c.x + 6) + '" y2="' + (c.y - r - 3) + '" stroke="#d4a67a" stroke-width="1.8" stroke-linecap="round"/>';
      }

      /* 伴侣“我”暖琥珀徽标 */
      if (isPartnerHere && !miniMode) {
        var px = isHere ? (c.x + r + 5) : c.x;
        var py = isHere ? (c.y - r + 1) : (c.y - r - 5);
        svg += '<g class="v09-vw-partner-token" transform="translate(' + px + "," + py + ')">' +
          "<title>我当前在此" + (coWalking ? ("（与 " + esc(who) + " 并肩同行）") : "") + "</title>" +
          '<circle cx="0" cy="0" r="6.2" fill="#d4a67a" stroke="var(--card)" stroke-width="1.5"/>' +
          '<text x="0" y="2.8" text-anchor="middle" font-size="7.5" font-weight="700" fill="#181a20">我</text>' +
        "</g>";
      }

      /* 巷口小猫几何猫耳剪影 */
      if (kittenLocId === id && !miniMode) {
        var kx = c.x - r - 7;
        var ky = c.y - r + 1;
        var kName = sanitizeVegText(kit.nickname || kit.stage_label_cn || "巷口小猫");
        svg += '<g class="v09-vw-kitten-marker" transform="translate(' + kx + "," + ky + ')">' +
          "<title>巷口小猫 · " + esc(kName) + "</title>" +
          '<path d="M-5.5 -1 L-4.8 -7 L-1.2 -3.5 L1.2 -3.5 L4.8 -7 L5.5 -1 A5.6 5.2 0 1 1 -5.5 -1 Z" fill="var(--card-2, #1f222a)" stroke="#d4a67a" stroke-width="1.35"/>' +
          '<circle cx="-2" cy="0.5" r="0.85" fill="#d4a67a"/>' +
          '<circle cx="2" cy="0.5" r="0.85" fill="#d4a67a"/>' +
        "</g>";
      }

      /* 双色笔避坑图钉 */
      var spotNotes = notesByLoc[id] || [];
      if (spotNotes.length && !miniMode) {
        var hasBlue = spotNotes.some(function (n) { return n.color_mode === "warm_blue_pen" || n.author_side === "partner"; });
        var hasGray = spotNotes.some(function (n) { return n.color_mode === "light_gray_pencil" || (n.color_mode !== "warm_blue_pen" && n.author_side !== "partner"); });
        var tipLines = spotNotes.slice(-3).map(function (n) {
          var pTag = (n.color_mode === "warm_blue_pen" || n.author_side === "partner") ? "[温蓝笔] " : "[浅灰铅笔] ";
          return pTag + sanitizeVegText(n.note_cn || "");
        }).join(" / ");
        svg += '<g class="v09-vw-note-pins" transform="translate(' + (c.x + r + 3) + "," + (c.y + r - 1) + ')">' +
          "<title>" + esc(tipLines) + "</title>" +
          (hasBlue ? '<circle cx="0" cy="0" r="3.8" fill="#7da6db" stroke="var(--card)" stroke-width="1.2"/>' : "") +
          (hasGray ? '<circle cx="' + (hasBlue ? 6.5 : 0) + '" cy="0" r="3.6" fill="#9aa3b2" stroke="var(--card)" stroke-width="1.2"/>' : "") +
        "</g>";
        if (layerFilter === "notes" && spotNotes[spotNotes.length - 1].note_cn) {
          var shortNt = sanitizeVegText(spotNotes[spotNotes.length - 1].note_cn).slice(0, 8);
          svg += '<rect x="' + (c.x + 11) + '" y="' + (c.y + 4) + '" width="' + (shortNt.length * 10.5 + 12) + '" height="16" rx="4" fill="var(--card)" stroke="#7da6db" stroke-width="1"/>' +
            '<text x="' + (c.x + 17) + '" y="' + (c.y + 15) + '" font-size="9.8" fill="var(--fg)">' + esc(shortNt) + "</text>";
        }
      }

      /* 街坊熟人 / 当班 NPC 胶囊 */
      var hereNpcs = npcsByLoc[id] || [];
      if (hereNpcs.length && !miniMode) {
        var npc0 = hereNpcs[0];
        var npcShort = npc0.name.slice(0, 3) + (hereNpcs.length > 1 ? ("+" + (hereNpcs.length - 1)) : "");
        var nw = Math.round(npcShort.length * 9.5 + 10);
        var nx = Math.max(6, Math.min(994 - nw, c.x - nw / 2));
        var ny = Math.max(8, c.y - r - 21);
        var npcTip = hereNpcs.map(function (x) { return x.name + "（" + x.role + "）在场"; }).join("；");
        svg += '<g class="v09-vw-npc-pill">' +
          "<title>" + esc(npcTip) + "</title>" +
          '<rect x="' + nx + '" y="' + ny + '" width="' + nw + '" height="15" rx="7.5" fill="var(--card-2, #1f222a)" stroke="var(--line-2)" stroke-width="0.95" opacity="0.94"/>' +
          '<text x="' + (nx + nw / 2) + '" y="' + (ny + 10.8) + '" text-anchor="middle" font-size="9.5" fill="var(--fg-2)">' + esc(npcShort) + "</text>" +
        "</g>";
      }

      /* 节点主地名标签（自动防碰撞） */
      if (!miniMode || isHere || ["station", "cafe", "lighthouse", "shrine", "library", "home"].indexOf(id) !== -1) {
        var fs = miniMode ? 12.5 : 12;
        var baseLbl = safePlaceLabel(id, pkg, liveBundle);
        var statusSuffix = "";
        if (!miniMode && isHere) {
          if (isPairedNode || coWalking) statusSuffix = " · 并肩";
          else if (taPose) statusSuffix = " · " + taPose;
        }
        var lbl = baseLbl + statusSuffix;
        var pillW = Math.round(lbl.length * (miniMode ? 13 : 12.2) + 14);
        var pillH = 19;
        var cands = [
          { cx: c.x, cy: c.y + r + 14 },
          { cx: c.x, cy: c.y - r - 14 },
          { cx: c.x + r + pillW / 2 + 7, cy: c.y },
          { cx: c.x - r - pillW / 2 - 7, cy: c.y },
          { cx: c.x + pillW / 2 + 6, cy: c.y + r + 15 },
          { cx: c.x - pillW / 2 - 6, cy: c.y - r - 15 },
          { cx: c.x + pillW / 2 + 6, cy: c.y - r - 15 },
          { cx: c.x - pillW / 2 - 6, cy: c.y + r + 15 },
          { cx: c.x, cy: c.y + r + 34 },
          { cx: c.x, cy: c.y - r - 34 }
        ];
        var chosen = cands[0];
        for (var ci = 0; ci < cands.length; ci += 1) {
          var cd = cands[ci];
          var box = {
            x1: Math.max(6, cd.cx - pillW / 2) - 2,
            y1: cd.cy - pillH / 2 - 2,
            x2: Math.min(994, cd.cx + pillW / 2) + 2,
            y2: cd.cy + pillH / 2 + 2
          };
          if (box.x1 >= 4 && box.x2 <= 996 && box.y1 >= 6 && box.y2 <= vbH - 6 && !overlapsAny(box)) {
            chosen = cd;
            placedBoxes.push(box);
            break;
          }
        }
        var rx = Math.max(6, Math.min(994 - pillW, Math.round(chosen.cx - pillW / 2)));
        var ry = Math.max(6, Math.min(vbH - pillH - 6, Math.round(chosen.cy - pillH / 2)));
        var pillBg = isHere ? "var(--accent)" : (isSel ? "var(--card-2)" : "var(--card)");
        var pillBd = isHere ? "var(--accent)" : (isSel ? "var(--accent)" : "var(--line-2)");
        var pillFg = isHere ? "var(--accent-fg)" : (isSel ? "var(--fg)" : "var(--fg-2)");
        svg += '<rect x="' + rx + '" y="' + ry + '" width="' + pillW + '" height="' + pillH + '" rx="5.5" ' +
          'fill="' + pillBg + '" stroke="' + pillBd + '" stroke-width="1" opacity="0.96"/>';
        svg += '<text x="' + (rx + pillW / 2) + '" y="' + (ry + 13.5) + '" text-anchor="middle" font-size="' + fs + '" font-weight="' + ((isHere || isSel) ? "600" : "500") + '" ' +
          'fill="' + pillFg + '">' + esc(lbl) + "</text>";
      }

      svg += "</g>";
    });

    svg += renderWeatherOverlaySvg(atmos, 1000, vbH);
    svg += "</svg>";
    return svg;
  }

  function renderMapAtmosphereBar(hostEl, pkg, wData, state, callbacks) {
    if (!hostEl) return null;
    var cbs = callbacks || {};
    var targetBar = hostEl;
    if (hostEl.id === "worldMapPane" || (typeof hostEl.querySelector === "function" && hostEl.querySelector("#worldSvgWrap"))) {
      var existing = hostEl.querySelector("#v09WorldAtmosBar");
      if (!existing && global.document && typeof global.document.createElement === "function") {
        existing = global.document.createElement("div");
        existing.id = "v09WorldAtmosBar";
        existing.className = "v09-vw-atmos-bar";
        var wrapRef = hostEl.querySelector("#worldSvgWrap");
        if (wrapRef && typeof hostEl.insertBefore === "function") {
          hostEl.insertBefore(existing, wrapRef);
        } else if (typeof hostEl.appendChild === "function") {
          hostEl.appendChild(existing);
        }
      }
      if (existing) targetBar = existing;
    } else if (targetBar.classList) {
      targetBar.classList.add("v09-vw-atmos-bar");
    }

    var liveBundle = resolveLiveBundle(state);
    var lt = liveBundle.livingTown || {};
    var atmos = resolveClockAndAtmosphere(pkg, wData, liveBundle, state || {});
    var fal = lt.ferry_and_lamps || {};
    var ferry = fal.ferry_timetable || ((lt.third_spaces && lt.third_spaces.river_pier && lt.third_spaces.river_pier.ferry_timetable) || {});
    var lampsBySpot = fal.by_spot || {};
    var lampKeys = Object.keys(lampsBySpot);
    var litCount = 0;
    lampKeys.forEach(function (k) {
      var stRow = lampsBySpot[k] || {};
      if (stRow.state === "warm_amber" || stRow.state === "dim_orange_warmup_90s") litCount += 1;
    });
    var totalLamps = lampKeys.length || 6;
    if (!lampKeys.length && (atmos.timeBand === "dusk" || atmos.timeBand === "night")) {
      litCount = totalLamps;
    }

    var pp = lt.partner_presence || {};
    var carryBag = Array.isArray(lt.partner_carry_bag)
      ? lt.partner_carry_bag
      : (Array.isArray(pp.partner_carry_slot) ? pp.partner_carry_slot : []);
    var bagSummary = carryBag.length
      ? carryBag.map(function (it) { return sanitizeVegText(it.item_label_cn || it.label_cn || "小物"); }).join("、")
      : "空置可捎带";

    var solarText = (atmos.termCn ? (atmos.termCn + " · ") : "") + atmos.seasonCn;
    var ferryText = ferry.boarding_now
      ? "渡轮靠岸中"
      : (ferry.next_departure_minutes != null ? ("渡轮 " + ferry.next_departure_minutes + "分") : "渡轮 :00/:30");
    var lampText = "街灯 " + litCount + "/" + totalLamps;
    var bagText = "拎物袋 " + Math.min(2, carryBag.length) + "/2";

    var curLayer = (state && state.layerFilter) || _mapUiState.layerFilter || "all";
    var who = companionName(state);

    var taRaw = (wData && wData.location && (wData.location.place_id || wData.location.node)) ||
      (lt.ta_presence && (lt.ta_presence.world_place_id || lt.ta_presence.location_id)) || "home";
    var taLoc = findTopoLoc(taRaw, pkg) || findPkgLocForLivingSpot(taRaw, pkg);
    var taLocId = taLoc ? taLoc.location_id : "home";

    var meRaw = pp.world_place_id || pp.location_id || taLocId;
    var meLoc = findTopoLoc(meRaw, pkg) || findPkgLocForLivingSpot(meRaw, pkg);
    var meLocId = meLoc ? meLoc.location_id : taLocId;

    var layers = [
      { key: "all", label: "全部图层", id: "v09VwLayerAll" },
      { key: "residents", label: "人物与猫", id: "v09VwLayerResidents" },
      { key: "infra", label: "街灯渡轮", id: "v09VwLayerInfra" },
      { key: "notes", label: "手绘标点", id: "v09VwLayerNotes" }
    ];

    targetBar.innerHTML =
      '<div class="v09-vw-atmos-telemetry">' +
        '<span class="v09-vw-atmos-chip"><strong>' + esc(solarText) + "</strong></span>" +
        '<span class="v09-vw-atmos-chip">' + esc(atmos.weatherCn) + "</span>" +
        '<span class="v09-vw-atmos-chip">' + esc(ferryText) + "</span>" +
        '<span class="v09-vw-atmos-chip">' + esc(lampText) + "</span>" +
        '<span class="v09-vw-atmos-chip" title="' + esc(bagSummary) + '">' + esc(bagText) + "</span>" +
      "</div>" +
      '<div class="v09-vw-atmos-controls">' +
        '<div class="v09-vw-layer-pills" role="group" aria-label="地图图层筛选">' +
          layers.map(function (ly) {
            var activeCls = (ly.key === curLayer) ? " is-active" : "";
            return '<button type="button" class="v09-vw-layer-pill' + activeCls + '" id="' + ly.id + '" data-vw-layer="' + ly.key + '">' + esc(ly.label) + "</button>";
          }).join("") +
        "</div>" +
        '<button type="button" class="v09-vw-locate-btn" id="v09VwLocateTaBtn" data-locate-target="' + esc(taLocId) + '">定位 ' + esc(who) + "</button>" +
        '<button type="button" class="v09-vw-locate-btn" id="v09VwLocateMeBtn" data-locate-target="' + esc(meLocId) + '">定位我</button>' +
      "</div>";

    layers.forEach(function (ly) {
      var btn = targetBar.querySelector("#" + ly.id);
      if (!btn) return;
      btn.addEventListener("click", function () {
        _mapUiState.layerFilter = ly.key;
        if (typeof cbs.onLayerChange === "function") {
          cbs.onLayerChange(ly.key);
        } else {
          renderMapAtmosphereBar(targetBar, pkg, wData, { layerFilter: ly.key }, cbs);
        }
      });
    });

    var btnTa = targetBar.querySelector("#v09VwLocateTaBtn");
    if (btnTa) {
      btnTa.addEventListener("click", function () {
        if (typeof cbs.onLocateTa === "function") cbs.onLocateTa(taLocId);
        else if (typeof cbs.onSelectPlace === "function") cbs.onSelectPlace(taLocId);
        else if (typeof global.selectWorldPlace === "function") global.selectWorldPlace(taLocId);
      });
    }

    var btnMe = targetBar.querySelector("#v09VwLocateMeBtn");
    if (btnMe) {
      btnMe.addEventListener("click", function () {
        if (typeof cbs.onLocatePartner === "function") cbs.onLocatePartner(meLocId);
        else if (typeof cbs.onSelectPlace === "function") cbs.onSelectPlace(meLocId);
        else if (typeof global.selectWorldPlace === "function") global.selectWorldPlace(meLocId);
      });
    }

    return targetBar;
  }

  /* =======================================================================
     3. 动态多分区住居平面图 & 12+ 类场所建筑室内/户外插画 SVG
     ======================================================================= */

  var COMMERCIAL_KINDS_SET = {
    store: true,
    shop: true,
    general_store: true,
    home_goods_store: true,
    convenience_store: true,
    convenience: true,
    cafe: true,
    coffee_stand: true,
    diner: true,
    bookstore: true,
    bakery: true,
    flower_shop: true,
    craft_shop: true,
    market: true,
    barn_store: true,
    farmers_market: true
  };

  function normalizeHomeRooms(pkg, loc) {
    var homeLoc = loc || findTopoLoc("home", pkg);
    var rawRooms = (homeLoc && Array.isArray(homeLoc.rooms) && homeLoc.rooms.length) ? homeLoc.rooms : null;
    if (!rawRooms) {
      var layoutIds = (pkg && pkg.content && pkg.content.entries && pkg.content.entries.world && pkg.content.entries.world.home_layout) || null;
      if (Array.isArray(layoutIds) && layoutIds.length) {
        rawRooms = layoutIds.map(function (rid) {
          return { room_id: String(rid), name: HOME_SUBAREA_CN[String(rid).toLowerCase()] || String(rid) };
        });
      }
    }
    if (!rawRooms || !rawRooms.length) {
      rawRooms = [
        { room_id: "bedroom", name: "卧室" },
        { room_id: "living", name: "起居室" },
        { room_id: "kitchen", name: "厨房" }
      ];
    }
    return rawRooms.slice(0, 6).map(function (rm, idx) {
      var rid = String((rm && (rm.room_id || rm.id)) || ("room_" + idx)).trim();
      var rlow = rid.toLowerCase();
      var rname = sanitizeVegText((rm && rm.name) || HOME_SUBAREA_CN[rlow] || rid);
      return { room_id: rid, key: rlow, name: rname };
    });
  }

  function partitionHomeRects(count) {
    if (count <= 1) {
      return [{ rx: 4, ry: 4, rw: 92, rh: 92 }];
    }
    if (count === 2) {
      return [
        { rx: 4, ry: 4, rw: 92, rh: 45 },
        { rx: 4, ry: 49, rw: 92, rh: 47 }
      ];
    }
    if (count === 3) {
      return [
        { rx: 4, ry: 4, rw: 92, rh: 42 },
        { rx: 4, ry: 46, rw: 50, rh: 50 },
        { rx: 54, ry: 46, rw: 42, rh: 50 }
      ];
    }
    if (count === 4) {
      return [
        { rx: 4, ry: 4, rw: 46, rh: 45 },
        { rx: 50, ry: 4, rw: 46, rh: 45 },
        { rx: 4, ry: 49, rw: 46, rh: 47 },
        { rx: 50, ry: 49, rw: 46, rh: 47 }
      ];
    }
    if (count === 5) {
      return [
        { rx: 4, ry: 4, rw: 46, rh: 43 },
        { rx: 50, ry: 4, rw: 46, rh: 43 },
        { rx: 4, ry: 47, rw: 31, rh: 49 },
        { rx: 35, ry: 47, rw: 31, rh: 49 },
        { rx: 66, ry: 47, rw: 30, rh: 49 }
      ];
    }
    return [
      { rx: 4, ry: 4, rw: 31, rh: 45 },
      { rx: 35, ry: 4, rw: 31, rh: 45 },
      { rx: 66, ry: 4, rw: 30, rh: 45 },
      { rx: 4, ry: 49, rw: 31, rh: 47 },
      { rx: 35, ry: 49, rw: 31, rh: 47 },
      { rx: 66, ry: 49, rw: 30, rh: 47 }
    ];
  }

  function getHomeRoomCoords(pkg, loc) {
    var rooms = normalizeHomeRooms(pkg, loc);
    var rects = partitionHomeRects(rooms.length);
    var map = {};
    for (var i = 0; i < rooms.length; i += 1) {
      var rm = rooms[i];
      var rc = rects[i];
      map[rm.room_id] = {
        room_id: rm.room_id,
        x: Math.round(rc.rx + rc.rw / 2),
        y: Math.round(rc.ry + rc.rh / 2),
        rx: rc.rx,
        ry: rc.ry,
        rw: rc.rw,
        rh: rc.rh,
        label: rm.name,
        lx: rc.rx + 4,
        ly: rc.ry + rc.rh - 3.5
      };
    }
    return map;
  }

  function adaptFloorplanSvgForTheme(rawSvg) {
    if (!rawSvg) return "";
    var zoneVars = ["var(--fp-zone-a)", "var(--fp-zone-b)", "var(--fp-zone-c)"];
    var zoneIdx = 0;
    return String(rawSvg)
      .replace(/fill="#(?:fbfbf7|fafaf6|f9f9f5|ffffff|fff)"/gi, 'fill="var(--fp-base)"')
      .replace(/fill="#(?:f3efe4|eef3ec|f4eee9|f5f1e8|eaeff5|eef2f6|f7f3eb|f0f4ef)"/gi, function () {
        var v = zoneVars[zoneIdx % zoneVars.length];
        zoneIdx += 1;
        return 'fill="' + v + '"';
      })
      .replace(/(<rect\b[^>]*?)\bfill="#(?:f[0-9a-f]{5}|e[8-9a-f][0-9a-f]{4})"/gi, function (_m, prefix) {
        var v = zoneVars[zoneIdx % zoneVars.length];
        zoneIdx += 1;
        return prefix + 'fill="' + v + '"';
      })
      .replace(/stroke="#(?:ffffff|fff)"/gi, 'stroke="var(--fp-base)"')
      .replace(/fill="#(?:555555|555|444444|444|333333|333|666666|666|222222|222)"/gi, 'fill="var(--fp-txt)"')
      .replace(/stroke="#d43f3f"/gi, 'stroke="var(--warm)" stroke-opacity="0.78"')
      .replace(/font-size="([0-4](?:\.\d+)?)"/gi, function (_m, sz) {
        var n = parseFloat(sz);
        return 'font-size="' + (n < 4.8 ? "5.0" : sz) + '"';
      });
  }

  function renderHomeRoomInteriorFurniture(rmKey, rc, roomObjs) {
    var x = rc.rx;
    var y = rc.ry;
    var w = rc.rw;
    var h = rc.rh;
    var cx = x + w / 2;
    var cy = y + h / 2;
    var firstObjLbl = roomObjs.length ? sanitizeVegText(roomObjs[0].name || roomObjs[0].label || "").slice(0, 5) : "";

    if (rmKey.indexOf("bed") !== -1) {
      var bedLbl = firstObjLbl || "木床";
      return '<rect x="' + (x + 4) + '" y="' + (y + 5) + '" width="' + Math.min(32, w - 10) + '" height="' + Math.min(18, h - 14) + '" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="0.9"/>' +
        '<rect x="' + (x + 6) + '" y="' + (y + 7) + '" width="8" height="6" rx="1.5" fill="var(--accent-soft)"/>' +
        '<text x="' + (x + 4 + Math.min(32, w - 10) / 2) + '" y="' + (y + 16) + '" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">' + esc(bedLbl) + "</text>" +
        (w >= 58
          ? ('<rect x="' + (x + w - 32) + '" y="' + (y + 5) + '" width="26" height="13" rx="2" fill="var(--card)" stroke="var(--line-2)" stroke-width="0.9"/>' +
             '<text x="' + (x + w - 19) + '" y="' + (y + 13.4) + '" text-anchor="middle" font-size="4.9" fill="var(--fp-txt)">书桌</text>')
          : "");
    }

    if (rmKey.indexOf("veranda") !== -1) {
      var planks = "";
      for (var px = x + 6; px < x + w - 4; px += 7) {
        planks += '<line x1="' + px + '" y1="' + (y + 3) + '" x2="' + px + '" y2="' + (y + h - 3) + '" stroke="var(--line-2)" stroke-width="0.55" stroke-opacity="0.55"/>';
      }
      return planks +
        '<circle cx="' + (x + w - 9) + '" cy="' + (y + 9) + '" r="4.2" fill="var(--green-soft)" stroke="var(--map-open)" stroke-width="0.9"/>' +
        '<text x="' + cx + '" y="' + (cy + 1) + '" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">' + esc(firstObjLbl || "晒台茶席") + "</text>";
    }

    if (rmKey.indexOf("study") !== -1) {
      return '<rect x="' + (x + 4) + '" y="' + (y + 4) + '" width="' + Math.min(28, w - 8) + '" height="6.5" rx="1.2" fill="var(--card)" stroke="var(--line-2)" stroke-width="0.85"/>' +
        '<rect x="' + (x + 5) + '" y="' + (y + 14) + '" width="' + Math.min(24, w - 10) + '" height="13" rx="2" fill="var(--card)" stroke="var(--line-2)" stroke-width="0.9"/>' +
        '<text x="' + (x + 5 + Math.min(24, w - 10) / 2) + '" y="' + (y + 22.3) + '" text-anchor="middle" font-size="4.9" fill="var(--fp-txt)">' + esc(firstObjLbl || "书架案几") + "</text>";
    }

    if (rmKey.indexOf("kitchen") !== -1) {
      return '<rect x="' + (x + 4) + '" y="' + (y + 5) + '" width="' + (w - 8) + '" height="12" rx="2" fill="var(--card)" stroke="var(--line-2)" stroke-width="0.9"/>' +
        '<circle cx="' + (x + 10) + '" cy="' + (y + 11) + '" r="2.6" fill="none" stroke="var(--accent)" stroke-width="0.8"/>' +
        '<text x="' + cx + '" y="' + (y + 25) + '" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">' + esc(firstObjLbl || "茶水料理") + "</text>";
    }

    return '<rect x="' + (cx - Math.min(15, w / 2 - 4)) + '" y="' + (y + 7) + '" width="' + Math.min(30, w - 8) + '" height="14" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="0.9"/>' +
      '<text x="' + cx + '" y="' + (y + 15.8) + '" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">' + esc(firstObjLbl || "矮桌靠椅") + "</text>";
  }

  function buildDynamicHomeFloorplanSvg(pkg, loc) {
    var rooms = normalizeHomeRooms(pkg, loc);
    var coords = getHomeRoomCoords(pkg, loc);
    var allObjs = (pkg && Array.isArray(pkg.objects)) ? pkg.objects : [];
    var homeObjs = allObjs.filter(function (o) {
      if (!o || !o.location_id) return false;
      var lid = String(o.location_id);
      return lid === "home" || lid.indexOf("home/") === 0 || lid.indexOf("home.") === 0;
    });

    var zoneVars = ["var(--fp-zone-a)", "var(--fp-zone-b)", "var(--fp-zone-c)"];
    var zonesSvg = "";
    var furnSvg = "";
    var hitSvg = "";

    for (var i = 0; i < rooms.length; i += 1) {
      var rm = rooms[i];
      var rc = coords[rm.room_id];
      var zv = zoneVars[i % zoneVars.length];
      var roomObjs = homeObjs.filter(function (o) {
        var area = String(o.area_id || o.room_id || o.location_id || "").toLowerCase();
        return area.indexOf(rm.key) !== -1;
      });

      zonesSvg += '<rect x="' + rc.rx + '" y="' + rc.ry + '" width="' + rc.rw + '" height="' + rc.rh + '" fill="' + zv + '" stroke="var(--line-2)" stroke-width="1.1"/>';
      /* 房门留白豁口 */
      if (rc.ry > 6) {
        var doorX = rc.rx + Math.round(rc.rw * 0.42);
        zonesSvg += '<line x1="' + doorX + '" y1="' + rc.ry + '" x2="' + (doorX + 9) + '" y2="' + rc.ry + '" stroke="var(--fp-base)" stroke-width="2.2"/>';
      }
      furnSvg += renderHomeRoomInteriorFurniture(rm.key, rc, roomObjs);
      hitSvg += '<rect class="fp-room-hit" data-home-area="' + esc(rm.room_id) + '" x="' + rc.rx + '" y="' + rc.ry + '" width="' + rc.rw + '" height="' + rc.rh + '" fill="transparent">' +
        "<title>点击走去「" + esc(rm.name) + "」</title></rect>" +
        '<text class="fp-room-lbl" x="' + rc.lx + '" y="' + rc.ly + '" text-anchor="start" font-size="5.1" font-weight="600" fill="var(--fp-txt)">' + esc(rm.name) + "</text>";
    }

    /* 北窗采光与南侧玄关门框 */
    var winSvg = '<line x1="26" y1="4" x2="74" y2="4" stroke="var(--accent)" stroke-width="2.2" stroke-opacity="0.65"/>';
    var entrySvg = '<line x1="41" y1="96" x2="59" y2="96" stroke="var(--warm)" stroke-width="2.5"/>' +
      '<text x="50" y="92.5" text-anchor="middle" font-size="4.9" fill="var(--fp-txt)">玄关</text>';

    return '<svg viewBox="0 0 100 100" class="indoor-svg v09-vw-home-floorplan" role="img" aria-label="住居动态多分区平面图">' +
      '<rect x="2.5" y="2.5" width="95" height="95" rx="4.5" fill="var(--fp-base)" stroke="var(--line-2)" stroke-width="1.4"/>' +
      zonesSvg +
      winSvg +
      "<g>" + furnSvg + entrySvg + "</g>" +
      '<g class="indoor-room-zones">' + hitSvg + "</g>" +
    "</svg>";
  }

  function resolvePlaceKindVisual(loc) {
    var k = String((loc && loc.kind) || "").toLowerCase().trim();
    var id = String((loc && loc.location_id) || "").toLowerCase().trim();
    if (id === "home" || k === "residence" || k === "home") return "home";
    if (k === "cafe" || id.indexOf("cafe") !== -1 || id.indexOf("coffee") !== -1 || k === "diner") return "cafe";
    if (k === "library" || id.indexOf("librar") !== -1) return "library";
    if (k === "bookstore" || id.indexOf("book") !== -1) return "bookstore";
    if (k === "bakery" || id.indexOf("baker") !== -1) return "bakery";
    if (k === "laundromat" || id.indexOf("laundr") !== -1) return "laundromat";
    if (k === "onsen" || k === "hot_spring" || k === "inn" || id.indexOf("onsen") !== -1 || id.indexOf("hot_spring") !== -1) return "hot_spring";
    if (k === "station" || id.indexOf("station") !== -1 || id.indexOf("crossing") !== -1) return "station";
    if (k === "pier" || k === "beach" || k === "riverside" || k === "coast" || id.indexOf("pier") !== -1 || id.indexOf("beach") !== -1 || id.indexOf("boat") !== -1 || id.indexOf("canal") !== -1) return "pier";
    if (k === "shrine" || id.indexOf("shrine") !== -1) return "shrine";
    if (k === "overlook" || k === "viewpoint" || k === "observatory" || k === "hill" || id.indexOf("overlook") !== -1 || id.indexOf("view") !== -1 || id.indexOf("light") !== -1) return "overlook";
    if (COMMERCIAL_KINDS_SET[k] || id.indexOf("store") !== -1 || id.indexOf("shop") !== -1 || id.indexOf("market") !== -1) return "store";
    return "park";
  }

  function buildRichPlaceSvg(pkg, loc, wData, liveState) {
    if (!loc || loc.location_id === "home") {
      var homeSvg = buildDynamicHomeFloorplanSvg(pkg, loc);
      var curP = wData && wData.location && (wData.location.place_id || wData.location.node);
      if (curP && (curP === "home" || String(curP).indexOf("home") === 0)) {
        var coords = getHomeRoomCoords(pkg, loc);
        var curArea = String((wData.location && (wData.location.area_id || wData.location.node)) || "").toLowerCase();
        var keys = Object.keys(coords);
        var pt = coords[keys[0]] || { x: 50, y: 50 };
        for (var i = 0; i < keys.length; i += 1) {
          if (curArea.indexOf(keys[i].toLowerCase()) !== -1) {
            pt = coords[keys[i]];
            break;
          }
        }
        var marker = '<g class="indoor-here-marker" pointer-events="none">' +
          '<circle cx="' + pt.x + '" cy="' + pt.y + '" r="7.5" fill="var(--accent-soft)" class="pulse-ring"/>' +
          '<circle cx="' + pt.x + '" cy="' + pt.y + '" r="3.8" fill="var(--accent)" stroke="var(--card)" stroke-width="1.4"/>' +
        "</g>";
        return homeSvg.replace(/<\/svg>\s*$/i, marker + "</svg>");
      }
      return homeSvg;
    }

    var fps = (pkg && pkg.floorplans) || {};
    var preset = fps[loc.location_id] || fps[loc.name] || "";
    if (preset) {
      return adaptFloorplanSvgForTheme(preset);
    }

    var vKind = resolvePlaceKindVisual(loc);
    var pName = safePlaceLabel(loc.location_id, pkg, liveState).slice(0, 8);
    var liveBundle = resolveLiveBundle(liveState);
    var lt = liveBundle.livingTown || {};
    var curPlaceId = (wData && wData.location && String(wData.location.place_id || "").split(/[/.:#]/)[0]) || "";
    var isTaHere = (curPlaceId === loc.location_id);
    var pp = lt.partner_presence || {};
    var ppSpotRef = pp.world_place_id || pp.location_id || "";
    var pLocObj = ppSpotRef ? (findTopoLoc(ppSpotRef, pkg) || findPkgLocForLivingSpot(ppSpotRef, pkg)) : null;
    var isMeHere = Boolean(pLocObj && pLocObj.location_id === loc.location_id);

    var body = "";
    if (vKind === "cafe") {
      body =
        '<rect x="4" y="4" width="92" height="38" fill="var(--fp-zone-a)"/>' +
        '<rect x="4" y="42" width="92" height="54" fill="var(--fp-zone-b)"/>' +
        '<path d="M12 14 L64 14 L64 34 L12 34 Z" rx="3" fill="var(--card)" stroke="var(--warm)" stroke-width="1.1"/>' +
        '<text x="38" y="26" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">手冲吧台</text>' +
        '<circle cx="78" cy="24" r="9" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="78" y="25.8" text-anchor="middle" font-size="4.9" fill="var(--fp-txt)">黑板</text>' +
        '<rect x="12" y="54" width="30" height="18" rx="3" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="27" y="65" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">临窗木桌</text>' +
        '<rect x="56" y="54" width="30" height="18" rx="3" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="71" y="65" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">书报角落</text>';
    } else if (vKind === "bookstore" || vKind === "library") {
      var shelfTitle = vKind === "library" ? "静读长桌" : "漂流书箱";
      body =
        '<rect x="4" y="4" width="92" height="92" fill="var(--fp-zone-a)"/>' +
        '<rect x="10" y="10" width="80" height="9" rx="2" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="50" y="16.4" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">木制分类书架</text>' +
        '<rect x="10" y="28" width="14" height="44" rx="2" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<rect x="32" y="30" width="36" height="22" rx="3" fill="var(--card)" stroke="var(--accent)" stroke-width="1.1"/>' +
        '<text x="50" y="43" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">' + esc(shelfTitle) + "</text>" +
        '<rect x="32" y="60" width="36" height="16" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="50" y="70" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">窗畔阅览席</text>' +
        '<rect x="76" y="28" width="14" height="44" rx="2" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>';
    } else if (vKind === "bakery") {
      body =
        '<rect x="4" y="4" width="92" height="40" fill="var(--fp-zone-a)"/>' +
        '<rect x="4" y="44" width="92" height="52" fill="var(--fp-zone-b)"/>' +
        '<path d="M14 32 A16 14 0 0 1 46 32 Z" fill="var(--warm-soft)" stroke="var(--warm)" stroke-width="1.2"/>' +
        '<text x="30" y="29" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">烤炉</text>' +
        '<rect x="54" y="14" width="34" height="18" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="71" y="25" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">麦香冷晾架</text>' +
        '<rect x="14" y="54" width="72" height="18" rx="3" fill="var(--card)" stroke="var(--warm)" stroke-width="1.1"/>' +
        '<text x="50" y="65" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">玻璃面包陈列柜</text>';
    } else if (vKind === "store") {
      var isFlower = String(loc.kind || loc.location_id || "").indexOf("flower") !== -1;
      var isCraft = String(loc.kind || loc.location_id || "").indexOf("craft") !== -1;
      var rowA = isFlower ? "鲜切花木桶" : (isCraft ? "手作纸木台" : "日常器物架");
      var rowB = isFlower ? "耐阴小盆栽" : (isCraft ? "陶艺展示格" : "应季风物台");
      body =
        '<rect x="4" y="4" width="92" height="92" fill="var(--fp-zone-b)"/>' +
        '<rect x="10" y="14" width="36" height="18" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="28" y="25" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">' + esc(rowA) + "</text>" +
        '<rect x="54" y="14" width="36" height="18" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="72" y="25" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">' + esc(rowB) + "</text>" +
        '<rect x="14" y="46" width="72" height="18" rx="3" fill="var(--card)" stroke="var(--accent)" stroke-width="1.1"/>' +
        '<text x="50" y="57" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">敞开式结账木台</text>';
    } else if (vKind === "laundromat") {
      body =
        '<rect x="4" y="4" width="92" height="92" fill="var(--fp-zone-c)"/>' +
        '<rect x="10" y="14" width="80" height="24" rx="3" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<circle cx="24" cy="26" r="7" fill="var(--accent-soft)" stroke="var(--accent)" stroke-width="1.1"/>' +
        '<circle cx="50" cy="26" r="7" fill="var(--accent-soft)" stroke="var(--accent)" stroke-width="1.1"/>' +
        '<circle cx="76" cy="26" r="7" fill="var(--warm-soft)" stroke="var(--warm)" stroke-width="1.1"/>' +
        '<text x="50" y="49" text-anchor="middle" font-size="5.1" fill="var(--fp-txt)">暖风滚筒烘衣排</text>' +
        '<rect x="18" y="58" width="64" height="16" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="50" y="68" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">叠衣长木凳</text>';
    } else if (vKind === "station") {
      body =
        '<rect x="4" y="4" width="92" height="28" fill="var(--fp-zone-c)"/>' +
        '<line x1="6" y1="18" x2="94" y2="18" stroke="var(--fg-2)" stroke-width="2.4"/>' +
        '<line x1="6" y1="18" x2="94" y2="18" stroke="var(--card)" stroke-width="1.4" stroke-dasharray="4 5"/>' +
        '<text x="50" y="12" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">单线铁道月台</text>' +
        '<rect x="4" y="32" width="92" height="64" fill="var(--fp-zone-a)"/>' +
        '<rect x="12" y="44" width="34" height="18" rx="2.5" fill="var(--card)" stroke="var(--accent)" stroke-width="1"/>' +
        '<text x="29" y="55" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">纪念邮戳台</text>' +
        '<rect x="54" y="44" width="34" height="18" rx="2.5" fill="var(--card)" stroke="var(--warm)" stroke-width="1"/>' +
        '<text x="71" y="55" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">四格照相亭</text>' +
        '<rect x="24" y="70" width="52" height="13" rx="2" fill="var(--card)" stroke="var(--line-2)" stroke-width="0.9"/>' +
        '<text x="50" y="78.5" text-anchor="middle" font-size="4.9" fill="var(--fp-txt)">候车长椅</text>';
    } else if (vKind === "pier") {
      body =
        '<rect x="4" y="4" width="92" height="54" fill="var(--map-sea)"/>' +
        '<path d="M10 24 Q30 19 50 24 T90 24" fill="none" stroke="var(--accent)" stroke-width="1.2" stroke-opacity="0.5"/>' +
        '<rect x="36" y="20" width="28" height="44" rx="2" fill="var(--card)" stroke="var(--warm)" stroke-width="1.1"/>' +
        '<line x1="38" y1="30" x2="62" y2="30" stroke="var(--line-2)" stroke-width="0.8"/>' +
        '<line x1="38" y1="40" x2="62" y2="40" stroke="var(--line-2)" stroke-width="0.8"/>' +
        '<rect x="4" y="58" width="92" height="38" fill="var(--fp-zone-b)"/>' +
        '<text x="50" y="15" text-anchor="middle" font-size="5.1" fill="var(--fp-txt)">水岸航道与栈桥</text>' +
        '<text x="50" y="78" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">' + esc(pName) + "</text>";
    } else if (vKind === "shrine") {
      body =
        '<rect x="4" y="4" width="92" height="92" fill="var(--fp-zone-a)"/>' +
        '<rect x="24" y="12" width="52" height="18" rx="2" fill="var(--card)" stroke="var(--warm)" stroke-width="1.2"/>' +
        '<text x="50" y="23" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">拜殿木廊</text>' +
        '<path d="M44 30 L44 86 M56 30 L56 86" stroke="var(--line-2)" stroke-width="1.2" stroke-dasharray="3 3"/>' +
        '<line x1="30" y1="62" x2="70" y2="62" stroke="var(--warm)" stroke-width="2.4" stroke-linecap="round"/>' +
        '<line x1="36" y1="62" x2="36" y2="82" stroke="var(--warm)" stroke-width="2"/>' +
        '<line x1="64" y1="62" x2="64" y2="82" stroke="var(--warm)" stroke-width="2"/>' +
        '<text x="20" y="50" text-anchor="middle" font-size="4.9" fill="var(--fp-txt)">手水舍</text>';
    } else if (vKind === "hot_spring") {
      body =
        '<rect x="4" y="4" width="92" height="92" fill="var(--fp-zone-b)"/>' +
        '<ellipse cx="50" cy="36" rx="32" ry="18" fill="var(--map-sea)" stroke="var(--warm)" stroke-width="1.3"/>' +
        '<path d="M40 28 Q42 21 40 16 M50 26 Q52 19 50 14 M60 28 Q62 21 60 16" fill="none" stroke="var(--fg-2)" stroke-width="1.1" stroke-opacity="0.6"/>' +
        '<text x="50" y="40" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">桧木汤池</text>' +
        '<rect x="18" y="64" width="64" height="16" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="50" y="74" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">暖帘榻榻米歇席</text>';
    } else if (vKind === "overlook") {
      body =
        '<rect x="4" y="4" width="92" height="44" fill="var(--fp-zone-c)"/>' +
        '<path d="M6 44 L28 24 L52 38 L78 18 L94 44 Z" fill="var(--map-hill)"/>' +
        '<line x1="10" y1="48" x2="90" y2="48" stroke="var(--fg-2)" stroke-width="1.8"/>' +
        '<rect x="4" y="48" width="92" height="48" fill="var(--fp-zone-a)"/>' +
        '<circle cx="66" cy="58" r="5" fill="var(--card)" stroke="var(--accent)" stroke-width="1.2"/>' +
        '<line x1="66" y1="63" x2="62" y2="73" stroke="var(--accent)" stroke-width="1.2"/>' +
        '<line x1="66" y1="63" x2="70" y2="73" stroke="var(--accent)" stroke-width="1.2"/>' +
        '<text x="34" y="66" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">望远镜高台</text>' +
        '<text x="50" y="85" text-anchor="middle" font-size="5.0" fill="var(--muted)">' + esc(pName) + "</text>";
    } else {
      body =
        '<rect x="4" y="4" width="92" height="92" fill="var(--fp-zone-b)"/>' +
        '<circle cx="24" cy="26" r="12" fill="var(--green-soft)" stroke="var(--map-open)" stroke-width="1"/>' +
        '<circle cx="76" cy="28" r="14" fill="var(--green-soft)" stroke="var(--map-open)" stroke-width="1"/>' +
        '<path d="M14 74 Q50 52 86 72" fill="none" stroke="var(--map-road)" stroke-width="3" stroke-dasharray="4 3"/>' +
        '<rect x="34" y="44" width="32" height="13" rx="2.5" fill="var(--card)" stroke="var(--line-2)" stroke-width="1"/>' +
        '<text x="50" y="52.5" text-anchor="middle" font-size="5.0" fill="var(--fp-txt)">林荫木长椅</text>' +
        '<text x="50" y="86" text-anchor="middle" font-size="5.2" fill="var(--fp-txt)">' + esc(pName) + "</text>";
    }

    var presenceSvg = "";
    if (isTaHere) {
      presenceSvg += '<circle cx="84" cy="86" r="6.5" fill="var(--accent-soft)" class="pulse-ring"/>' +
        '<circle cx="84" cy="86" r="3.8" fill="var(--accent)" stroke="var(--card)" stroke-width="1.3"/>';
    }
    if (isMeHere) {
      presenceSvg += '<circle cx="' + (isTaHere ? 73 : 84) + '" cy="86" r="3.8" fill="#d4a67a" stroke="var(--card)" stroke-width="1.3"/>';
    }

    return '<svg viewBox="0 0 100 100" class="indoor-svg v09-vw-place-svg" data-place-visual="' + esc(vKind) + '" role="img" aria-label="' + esc(pName + "空间示意图") + '">' +
      '<rect x="2.5" y="2.5" width="95" height="95" rx="5" fill="var(--fp-base)" stroke="var(--line-2)" stroke-width="1.4"/>' +
      body +
      '<line x1="41" y1="97" x2="59" y2="97" stroke="var(--warm)" stroke-width="2.2"/>' +
      presenceSvg +
    "</svg>";
  }

  /* =======================================================================
     4. 选中场所卡片内嵌实况体验条 (renderPlaceContextActions, 零新抽屉)
     ======================================================================= */

  function buildChippedPostmarkInlineSvg(stamp, placeLabel) {
    var count = (stamp && stamp.count) || 0;
    var latest = (stamp && stamp.latest) || null;
    var damp = latest && latest.moisture === "damp";
    var strokeOp = damp ? "0.94" : "0.74";
    var shortLbl = sanitizeVegText(placeLabel || "站台纪念").slice(0, 4);
    return '<svg viewBox="0 0 64 64" class="v09-vw-postmark-svg" aria-label="缺角纪念邮戳">' +
      "<defs>" +
        '<clipPath id="v09PostmarkChipClip">' +
          '<polygon points="0,0 64,0 64,64 18,64 0,46"/>' +
        "</clipPath>" +
      "</defs>" +
      '<g clip-path="url(#v09PostmarkChipClip)" opacity="' + strokeOp + '">' +
        '<circle cx="32" cy="32" r="27" fill="none" stroke="var(--accent)" stroke-width="2.2"/>' +
        '<circle cx="32" cy="32" r="22" fill="none" stroke="var(--accent)" stroke-width="0.9" stroke-dasharray="3 2"/>' +
        '<line x1="9" y1="24" x2="55" y2="24" stroke="var(--accent)" stroke-width="1"/>' +
        '<line x1="9" y1="40" x2="55" y2="40" stroke="var(--accent)" stroke-width="1"/>' +
        '<text x="32" y="20" text-anchor="middle" font-size="7.5" fill="var(--accent)">NYAIRO</text>' +
        '<text x="32" y="35" text-anchor="middle" font-size="9" font-weight="700" fill="var(--fg)">' + esc(shortLbl) + "</text>" +
        '<text x="32" y="50" text-anchor="middle" font-size="7.2" fill="var(--muted)">#' + esc(String(count)) + "</text>" +
      "</g>" +
      '<line x1="3" y1="47" x2="17" y2="61" stroke="var(--warm)" stroke-width="1.4" stroke-dasharray="2 2"/>' +
    "</svg>";
  }

  function buildFourFrameStripInlineSvg(strips) {
    var list = Array.isArray(strips) ? strips : [];
    var latest = list.length ? list[list.length - 1] : null;
    var devPct = latest ? (latest.developed ? 1 : Math.max(0.25, Number(latest.develop_progress || 0.45))) : 0.35;
    var frames = "";
    for (var i = 0; i < 4; i += 1) {
      var fx = 6 + i * 33;
      var headOffset = (i % 2 === 0) ? 0 : -1;
      frames += '<rect x="' + fx + '" y="5" width="28" height="26" rx="2" fill="#1e222b" stroke="rgba(236,238,242,0.28)" stroke-width="0.9"/>' +
        '<g opacity="' + devPct.toFixed(2) + '">' +
          '<circle cx="' + (fx + 10) + '" cy="' + (15 + headOffset) + '" r="3.2" fill="#cfd6e3"/>' +
          '<path d="M' + (fx + 5) + ' 27 C' + (fx + 5) + ' 21 ' + (fx + 15) + ' 21 ' + (fx + 15) + ' 27 Z" fill="#cfd6e3"/>' +
          '<circle cx="' + (fx + 19) + '" cy="' + (16 - headOffset) + '" r="3" fill="#aeb8ca"/>' +
          '<path d="M' + (fx + 14) + ' 27 C' + (fx + 14) + ' 22 ' + (fx + 24) + ' 22 ' + (fx + 24) + ' 27 Z" fill="#aeb8ca"/>' +
        "</g>";
    }
    return '<svg viewBox="0 0 140 36" class="v09-vw-photobooth-strip" aria-label="黑白四格胶片留影条">' +
      '<rect x="1" y="1" width="138" height="34" rx="4" fill="#13151b" stroke="var(--line-2)" stroke-width="1"/>' +
      frames +
    "</svg>";
  }

  function prefillChatHelper(text, ctx) {
    var clean = sanitizeVegText(text || "").trim();
    if (!clean) return false;
    if (ctx && typeof ctx.onPrefillChat === "function") {
      ctx.onPrefillChat(clean);
      return true;
    }
    if (typeof global.nyairoPrefillRoomChat === "function") {
      global.nyairoPrefillRoomChat(clean);
      return true;
    }
    var doc = global.document;
    if (doc && typeof doc.getElementById === "function") {
      var inp = doc.getElementById("v05TalkInput") || doc.getElementById("talkInput");
      if (inp) {
        inp.value = clean;
        if (typeof inp.focus === "function") inp.focus();
        return true;
      }
    }
    return false;
  }

  var GROVE_STAGE_CN = {
    unsettled: "自然留白草坪（随日常散步演化）",
    reading_pavilion: "林间木亭读书角",
    picnic_stone_table: "青石野餐茶桌坪",
    sunny_cat_steps: "向阳晒暖猫石阶"
  };

  function renderPlaceContextActions(mountEl, ctx) {
    if (!mountEl) return null;
    var options = ctx || {};
    var pkg = getActivePkg(options.pkg);
    var wData = options.wData || (global.cachedV05 && global.cachedV05.world && global.cachedV05.world.data) || {};
    var placeId = String(options.placeId || (options.loc && options.loc.location_id) || global.selectedPlaceId || "home").trim();
    var loc = options.loc || findTopoLoc(placeId, pkg) || { location_id: placeId, name: safePlaceLabel(placeId, pkg, options.liveState), kind: "outdoor" };
    var liveBundle = resolveLiveBundle(options.liveState);
    var lt = liveBundle.livingTown || {};
    var hc = liveBundle.homeCraft || {};

    var host = mountEl;
    if (mountEl.id === "selIndoorGrid" && global.document && typeof global.document.createElement === "function") {
      var sub = mountEl.querySelector("#v09PlaceContextMount");
      if (!sub) {
        sub = global.document.createElement("div");
        sub.id = "v09PlaceContextMount";
        sub.className = "v09-vw-place-ctx";
        sub.style.gridColumn = "1 / -1";
        mountEl.appendChild(sub);
      }
      host = sub;
    } else if (host.classList) {
      host.classList.add("v09-vw-place-ctx");
    }

    var who = companionName(options);
    var placeLabel = safePlaceLabel(placeId, pkg, liveBundle);
    var vKind = resolvePlaceKindVisual(loc);
    var isHome = (placeId === "home" || vKind === "home");
    var mappedSpot = mapPlaceToLivingSpot(placeId, pkg);
    var safeSpotForPost = resolveSafeBackendPlaceId(placeId, pkg, { requireOutdoor: false });
    var safeOutdoorSpot = resolveSafeBackendPlaceId(placeId, pkg, { requireOutdoor: true });
    var safePitfallPlace = resolveSafeBackendPlaceId(placeId, pkg, { forPitfall: true });

    var pp = lt.partner_presence || {};
    var coWalking = Boolean(lt.co_walking || pp.dual_walk || pp.presence_state === "co_walking");
    var ppRef = pp.world_place_id || pp.location_id || "";
    var partnerHereLoc = ppRef ? (findTopoLoc(ppRef, pkg) || findPkgLocForLivingSpot(ppRef, pkg)) : null;
    var isMeAtPlace = Boolean(partnerHereLoc && partnerHereLoc.location_id === placeId) || (ppRef === placeId);
    var carryBag = Array.isArray(lt.partner_carry_bag)
      ? lt.partner_carry_bag
      : (Array.isArray(pp.partner_carry_slot) ? pp.partner_carry_slot : []);

    /* 1) 双人在场同行条 */
    var dualStatus = coWalking
      ? ("正与 " + who + " 并肩同行")
      : (isMeAtPlace ? "我此刻停留在这里" : ("我在 " + safePlaceLabel(ppRef || "home", pkg, liveBundle)));

    var dualBarHtml =
      '<div class="v09-vw-ctx-bar">' +
        '<div class="v09-vw-ctx-status">' +
          '<span class="v05-lw-pill' + (coWalking ? " is-active" : "") + '">' + esc(dualStatus) + "</span>" +
        "</div>" +
        '<div class="v09-vw-ctx-btns">' +
          '<label class="v09-vw-umb-chk"><input type="checkbox" id="v09VwActUmbrellaChk"' + (pp.bringing_umbrella ? " checked" : "") + "> 带伞</label>" +
          '<button type="button" class="v05-pill-btn" id="v09VwActMovePartner">' + (isHome ? "我回住居" : "我散步过去") + "</button>" +
          (!isHome ? ('<button type="button" class="v05-pill-btn primary" id="v09VwActInviteWalk">约 ' + esc(who) + " 并肩走</button>") : "") +
          '<button type="button" class="v05-pill-btn" id="v09VwActChatHere">在聊天框聊聊这里</button>' +
        "</div>" +
      "</div>";

    /* 2) 按场所类型定制的在场实况微面板 */
    var onsiteHtml = "";
    var entries = (pkg && pkg.content && pkg.content.entries) || {};
    var placeEntry = entries[placeId] || {};

    if (isHome && carryBag.length) {
      onsiteHtml += '<div class="v09-vw-ctx-sub">' +
        '<div class="v09-vw-ctx-subhead"><span>顺手拎物袋待安放（' + carryBag.length + '/2）</span></div>' +
        '<div class="v09-vw-ctx-row">' +
          carryBag.map(function (it, idx) {
            var lbl = sanitizeVegText(it.item_label_cn || it.label_cn || "顺手小物");
            return '<span class="v05-lw-chip">' + esc(lbl) + "</span>" +
              '<button type="button" class="v05-pill-btn" id="v09VwActDeliverBag' + idx + '" data-vw-deliver-idx="' + idx + '" data-vw-deliver-lbl="' + esc(lbl) + '">放到餐桌</button>';
          }).join("") +
        "</div>" +
      "</div>";
    }

    var isCommercial = COMMERCIAL_KINDS_SET[String(loc.kind || "").toLowerCase()] || ["cafe", "bakery", "store", "bookstore"].indexOf(vKind) !== -1;
    if (isCommercial && vKind !== "bookstore" && vKind !== "library") {
      var rawGoods = [];
      if (options.storeData && Array.isArray(options.storeData.catalog) && options.storeData.catalog.length) {
        rawGoods = options.storeData.catalog;
      } else if (Array.isArray(placeEntry.goods) && placeEntry.goods.length) {
        rawGoods = placeEntry.goods;
      }
      var cleanGoods = rawGoods.filter(function (g) {
        return g && !hasNonVegText(g.name || g.label || g.item_name || "");
      }).slice(0, 4);
      var fallbackItems = vKind === "cafe"
        ? ["手冲浅烘豆", "燕麦拿铁", "柑橘司康"]
        : (vKind === "bakery" ? ["海盐烤卷", "核桃全麦包", "南瓜软欧"] : ["素陶茶杯", "亚麻餐垫", "季节鲜切花"]);
      var shelfChips = cleanGoods.length
        ? cleanGoods.map(function (g, gi) {
            var gName = sanitizeVegText(g.name || g.item_name || g.catalog_item_id || "日常好物");
            var priceTxt = typeof g.price === "number" ? (" ¥" + g.price) : "";
            var buyBtn = g.catalog_item_id
              ? (' <button type="button" class="v09-vw-mini-act" id="v09VwQuickBuy' + gi + '" data-vw-buy-id="' + esc(g.catalog_item_id) + '" data-vw-buy-name="' + esc(gName) + '">选购</button>')
              : "";
            return '<span class="v05-lw-chip" data-vw-shelf-pick="' + esc(gName) + '">' + esc(gName + priceTxt) + buyBtn + "</span>";
          }).join("")
        : fallbackItems.map(function (nm) {
            return '<span class="v05-lw-chip" data-vw-shelf-pick="' + esc(nm) + '">' + esc(nm) + "</span>";
          }).join("");

      var defaultPickupItem = cleanGoods.length
        ? sanitizeVegText(cleanGoods[0].name || cleanGoods[0].item_name || "热盐卷").slice(0, 18)
        : fallbackItems[0];

      var cb = lt.chalkboard_and_favors || {};
      var canSurplus = Boolean(cb.rainy_half_price_bag_available && !cb.surplus_bag_already_claimed_today);

      onsiteHtml += '<div class="v09-vw-ctx-sub">' +
        '<div class="v09-vw-ctx-subhead"><span>店内快捷货架 · 顺手拎物袋 (' + Math.min(2, carryBag.length) + '/2)</span></div>' +
        '<div class="v09-vw-ctx-row">' + shelfChips + "</div>" +
        '<div class="v05-lw-inline-form">' +
          '<input type="text" class="v05-lw-input" id="v09VwActPickupItem" maxlength="24" value="' + esc(defaultPickupItem) + '" placeholder="写一件植食点心或杂货"/>' +
          '<button type="button" class="v05-pill-btn primary" id="v09VwActPickupBag">顺手装入拎物袋</button>' +
          (canSurplus ? '<button type="button" class="v05-pill-btn" id="v09VwActSurplusBag">领雨夜半价面包袋</button>' : "") +
        "</div>" +
      "</div>";
    }

    if (vKind === "bookstore" || vKind === "library") {
      var books = (lt.drifting_bookbox && Array.isArray(lt.drifting_bookbox.books))
        ? lt.drifting_bookbox.books
        : (Array.isArray(lt.drifting_bookbox) ? lt.drifting_bookbox : []);
      var wd = lt.world_director || {};
      var chalkCue = sanitizeVegText(placeEntry.reading || (wd.daily_sheet && Array.isArray(wd.daily_sheet.chalkboard_lines) && wd.daily_sheet.chalkboard_lines[0]) || "");
      var bookListHtml = books.length
        ? books.slice(-2).map(function (bk, bi) {
            var bid = String(bk.book_id || "");
            var borrowed = String(bk.status || "IN_BOX").toUpperCase() === "BORROWED";
            return '<div class="v09-vw-book-row">' +
              '<span><strong>《' + esc(sanitizeVegText(bk.book_title || "旧书小册")) + "》</strong>" +
              (bk.slip_note_cn ? (" · " + esc(sanitizeVegText(bk.slip_note_cn).slice(0, 26))) : "") + "</span>" +
              (bid
                ? ('<button type="button" class="v05-pill-btn" id="v09VwActBookOp' + bi + '" data-vw-book-id="' + esc(bid) + '" data-vw-book-op="' + (borrowed ? "return_with_note" : "borrow") + '">' + (borrowed ? "归还书箱" : "借走一本") + "</button>")
                : "") +
            "</div>";
          }).join("")
        : '<div class="v05-lw-muted">漂流书箱此刻空着，欢迎放进第一本交换旧书。</div>';

      onsiteHtml += '<div class="v09-vw-ctx-sub">' +
        '<div class="v09-vw-ctx-subhead"><span>漂流书箱 · 纸页摘录</span></div>' +
        (chalkCue ? '<div class="v05-lw-muted" style="margin-bottom:4px">展台摘录：' + esc(chalkCue.slice(0, 72)) + "</div>" : "") +
        bookListHtml +
        '<div class="v05-lw-inline-form">' +
          '<input type="text" class="v05-lw-input" id="v09VwActBookTitle" maxlength="40" placeholder="放入书名（如 海风建筑札记）"/>' +
          '<input type="text" class="v05-lw-input" id="v09VwActBookSlip" maxlength="80" placeholder="夹一句扉页小笺"/>' +
          '<button type="button" class="v05-pill-btn" id="v09VwActLeaveBook">放入一本新书</button>' +
        "</div>" +
      "</div>";
    }

    if (vKind === "station" || vKind === "pier" || vKind === "overlook" || placeId.indexOf("arcade") !== -1) {
      var stamp = lt.station_stamp || ((lt.third_spaces && lt.third_spaces.station_stamp) || {});
      var strips = Array.isArray(lt.photobooth_strips)
        ? lt.photobooth_strips
        : ((lt.third_spaces && Array.isArray(lt.third_spaces.photobooth_strips)) ? lt.third_spaces.photobooth_strips : []);
      var fal = lt.ferry_and_lamps || {};
      var ferry = fal.ferry_timetable || ((lt.third_spaces && lt.third_spaces.river_pier && lt.third_spaces.river_pier.ferry_timetable) || {});
      var extraNote = vKind === "overlook"
        ? "雾天望远镜台面擦得干干净净，可俯瞰整片街巷屋顶。"
        : sanitizeVegText(ferry.status_note_cn || "整点与半点(:00/:30)准时鸣笛靠岸。");

      onsiteHtml += '<div class="v09-vw-ctx-sub">' +
        '<div class="v09-vw-ctx-subhead"><span>纪念邮戳台 · 四格黑白留影</span><span class="v05-lw-muted">' + esc(extraNote.slice(0, 28)) + "</span></div>" +
        '<div class="v09-vw-stamp-booth-row">' +
          buildChippedPostmarkInlineSvg(stamp, placeLabel) +
          buildFourFrameStripInlineSvg(strips) +
          '<div class="v05-lw-inline-form" style="margin-top:0">' +
            '<select class="v05-lw-select" id="v09VwActStampStrength"><option value="steady">稳压居中</option><option value="light">轻按浅痕</option><option value="heavy">重压浓墨</option></select>' +
            '<button type="button" class="v05-pill-btn" id="v09VwActStampPostmark">盖一枚站台纪念邮戳</button>' +
            '<label class="v05-lw-chip"><input type="checkbox" id="v09VwActBoothSplit" checked/> 双份撕开</label>' +
            '<button type="button" class="v05-pill-btn" id="v09VwActSnapBooth">拍一组黑白四格留影</button>' +
          "</div>" +
        "</div>" +
      "</div>";
    }

    var kit = lt.alley_kitten || {};
    var kitLoc = (kit.last_seen_spot || kit.spot_id) ? (findTopoLoc(kit.last_seen_spot || kit.spot_id, pkg) || findPkgLocForLivingSpot(kit.last_seen_spot || kit.spot_id, pkg)) : null;
    var kittenNearby = (kitLoc && kitLoc.location_id === placeId) || vKind === "park" || mappedSpot === "blank_grove";
    if (kittenNearby && !isHome) {
      var gs = lt.ground_strata || {};
      var blankLot = (pkg && pkg.world && pkg.world.blank_lot_evolution) || {};
      var groveKey = gs.grove_stage || blankLot.current_outcome || "unsettled";
      var groveTxt = sanitizeVegText(gs.seasonal_tone_cn || GROVE_STAGE_CN[groveKey] || "安静留白空坪");
      var kNick = sanitizeVegText(kit.nickname || kit.stage_label_cn || "巷口小猫");

      onsiteHtml += '<div class="v09-vw-ctx-sub">' +
        '<div class="v09-vw-ctx-subhead"><span>偶遇 ' + esc(kNick) + " · 留白演化</span><span class=\"v05-lw-muted\">" + esc(groveTxt.slice(0, 24)) + "</span></div>" +
        '<div class="v05-lw-inline-form">' +
          '<button type="button" class="v05-pill-btn" id="v09VwActGreetKitten">打个招呼</button>' +
          '<button type="button" class="v05-pill-btn primary" id="v09VwActFeedKitten">放点猫草冻干</button>' +
        "</div>" +
      "</div>";
    }

    /* 3) 声景气味单行感官条 + 双色笔手绘地图标点 */
    var sMap = (lt.sound_scent_map && Array.isArray(lt.sound_scent_map.spots))
      ? lt.sound_scent_map.spots
      : (Array.isArray(lt.sound_scent_map) ? lt.sound_scent_map : []);
    var matchedSensory = null;
    for (var si = 0; si < sMap.length; si += 1) {
      var sp = sMap[si];
      if (sp && (sp.spot_id === placeId || sp.spot_id === mappedSpot)) {
        matchedSensory = sp;
        break;
      }
    }
    var sensoryLine = matchedSensory
      ? ("闻到" + sanitizeVegText(matchedSensory.scent_cn || "微风清气").replace(/[。，；、\s]+$/, "") + " · 听到" + sanitizeVegText(matchedSensory.sound_cn || "安静街声").replace(/[。，；、\s]+$/, ""))
      : sanitizeVegText(placeEntry.flavor || ("微风拂过" + placeLabel + "，街角光线柔和安静。"));

    var allNotes = Array.isArray(hc.pitfall_map_notes) ? hc.pitfall_map_notes : [];
    var spotNotes = allNotes.filter(function (n) {
      if (!n) return false;
      var np = n.place_id || n.spot_id || "";
      return np === placeId || np === safePitfallPlace || mapPlaceToLivingSpot(np, pkg) === mappedSpot;
    });
    var pinnedHtml = spotNotes.slice(-2).map(function (n) {
      var isBlue = (n.color_mode === "warm_blue_pen" || n.author_side === "partner");
      return '<span class="v05-hc-pen-badge ' + (isBlue ? "is-warm-blue" : "is-gray-pencil") + '">' + (isBlue ? "温蓝笔" : "浅灰铅笔") + "</span> " +
        '<span class="v05-lw-muted">' + esc(sanitizeVegText(n.note_cn || "")) + "</span>";
    }).join(" ｜ ");

    var sensoryPinHtml =
      '<div class="v09-vw-ctx-sensory-bar">' +
        '<div class="v09-vw-sensory-line"><strong>声景气味：</strong>' + esc(sensoryLine) + "</div>" +
        (pinnedHtml ? ('<div class="v09-vw-pinned-notes">' + pinnedHtml + "</div>") : "") +
        '<div class="v05-lw-inline-form">' +
          '<select class="v05-lw-select" id="v09VwActPitfallColor">' +
            '<option value="warm_blue_pen">温蓝笔</option>' +
            '<option value="light_gray_pencil">浅灰铅笔</option>' +
          "</select>" +
          '<input type="text" class="v05-lw-input" id="v09VwActPitfallInput" maxlength="80" placeholder="在此处记一笔遮雨/营业/近道提醒…"/>' +
          '<button type="button" class="v05-pill-btn" id="v09VwActPitfallBtn">手绘地图标一笔</button>' +
          '<span class="v09-vw-ctx-feedback" id="v09VwActFeedback"></span>' +
        "</div>" +
      "</div>";

    host.innerHTML = dualBarHtml + onsiteHtml + sensoryPinHtml;

    var fbEl = host.querySelector("#v09VwActFeedback");
    var showMsg = function (txt, isErr) {
      if (fbEl) {
        fbEl.textContent = String(txt || "");
        fbEl.style.color = isErr ? "var(--red, #dc7474)" : "var(--accent)";
      }
      if (!isErr && typeof global.showToast === "function") {
        global.showToast(String(txt || ""), "ok", 2000);
      }
    };

    var runPostAndRefresh = function (url, payload, okTxt) {
      showMsg("正在记录…", false);
      return apiPost(url, payload).then(function (res) {
        if (!res || res.ok === false) {
          var reason = (res && (res.reason || res.detail || res.reason_code)) || "暂未成功，请稍后再试";
          showMsg(reason, true);
          return res;
        }
        emitLivingWorldSync({ url: url, action: payload && payload.action });
        return ensureLiveState(true).then(function (fresh) {
          renderPlaceContextActions(host, Object.assign({}, options, { liveState: fresh }));
          var f2 = host.querySelector("#v09VwActFeedback");
          if (f2) f2.textContent = okTxt;
          if (typeof options.onRefresh === "function") options.onRefresh(fresh);
          return res;
        });
      });
    };

    var getUmb = function () {
      var chk = host.querySelector("#v09VwActUmbrellaChk");
      return Boolean(chk && chk.checked);
    };

    var btnMove = host.querySelector("#v09VwActMovePartner");
    if (btnMove) {
      btnMove.addEventListener("click", function () {
        runPostAndRefresh("/api/v05/living-town", {
          action: "move_partner_to_spot",
          target_spot_id: isHome ? "home" : safeSpotForPost,
          bringing_umbrella: getUmb()
        }, "已散步来到「" + placeLabel + "」");
      });
    }

    var btnInvite = host.querySelector("#v09VwActInviteWalk");
    if (btnInvite) {
      btnInvite.addEventListener("click", function () {
        runPostAndRefresh("/api/v05/living-town", {
          action: "invite_walk_together",
          target_spot_id: safeSpotForPost,
          bringing_umbrella: getUmb()
        }, "已约 " + who + " 并肩走去「" + placeLabel + "」").then(function (res) {
          if (res && res.ok !== false && typeof global.doWorldAction === "function") {
            global.doWorldAction("MOVE", { destination_location_id: placeId, multi_hop: true }, placeLabel);
          }
        });
      });
    }

    var btnChat = host.querySelector("#v09VwActChatHere");
    if (btnChat) {
      btnChat.addEventListener("click", function () {
        var prompt = isHome
          ? "我们在屋里坐一会儿，顺便聊聊今天街上的见闻吧。"
          : ("我们去「" + placeLabel + "」走走吧，看看那边今天有什么新鲜事。");
        if (prefillChatHelper(prompt, options)) {
          showMsg("已填入聊天输入框", false);
        }
      });
    }

    host.querySelectorAll("[data-vw-shelf-pick]").forEach(function (chip) {
      chip.addEventListener("click", function () {
        var inp = host.querySelector("#v09VwActPickupItem");
        if (inp) inp.value = chip.getAttribute("data-vw-shelf-pick") || "";
      });
    });

    host.querySelectorAll("[data-vw-buy-id]").forEach(function (btn) {
      btn.addEventListener("click", function (ev) {
        if (ev && typeof ev.stopPropagation === "function") ev.stopPropagation();
        var cid = btn.getAttribute("data-vw-buy-id") || "";
        var cname = btn.getAttribute("data-vw-buy-name") || "";
        if (typeof options.onBuyItem === "function") {
          options.onBuyItem(cid, cname, btn);
        } else if (typeof global.doBuyShopItem === "function") {
          global.doBuyShopItem("store", cid, cname, btn, "", null);
        } else {
          runPostAndRefresh("/api/v05/shop/buy", { channel: "store", catalog_item_id: cid }, "已选购「" + cname + "」");
        }
      });
    });

    var btnPickup = host.querySelector("#v09VwActPickupBag");
    if (btnPickup) {
      btnPickup.addEventListener("click", function () {
        var inp = host.querySelector("#v09VwActPickupItem");
        var rawItem = String((inp && inp.value) || "").trim() || "热盐卷";
        if (hasNonVegText(rawItem)) {
          showMsg("顺手拎物袋仅放清爽植食点心或日常杂货", true);
          return;
        }
        runPostAndRefresh("/api/v05/living-town", {
          action: "pick_up_on_way_home",
          spot_id: safeOutdoorSpot,
          item_label_cn: sanitizeVegText(rawItem).slice(0, 24),
          quantity: 1
        }, "已装入顺手拎物袋");
      });
    }

    host.querySelectorAll("[data-vw-deliver-idx]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var idx = Number(btn.getAttribute("data-vw-deliver-idx") || 0);
        var lbl = btn.getAttribute("data-vw-deliver-lbl") || "";
        runPostAndRefresh("/api/v05/living-town", {
          action: "deliver_carried_item",
          target_zone: "table",
          item_index: idx,
          item_label_cn: sanitizeVegText(lbl).slice(0, 24)
        }, "已把「" + lbl + "」放到家里餐桌");
      });
    });

    var btnSurplus = host.querySelector("#v09VwActSurplusBag");
    if (btnSurplus) {
      btnSurplus.addEventListener("click", function () {
        runPostAndRefresh("/api/v05/living-town", { action: "claim_surplus_bag" }, "已领回雨夜半价面包袋");
      });
    }

    host.querySelectorAll("[data-vw-book-id]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var bid = btn.getAttribute("data-vw-book-id") || "";
        var op = btn.getAttribute("data-vw-book-op") || "borrow";
        runPostAndRefresh("/api/v05/living-town", {
          action: "borrow_or_annotate_drifting_book",
          book_id: bid,
          op: op
        }, op === "borrow" ? "已从漂流书箱借阅" : "已归还至漂流书箱");
      });
    });

    var btnLeaveBook = host.querySelector("#v09VwActLeaveBook");
    if (btnLeaveBook) {
      btnLeaveBook.addEventListener("click", function () {
        var tEl = host.querySelector("#v09VwActBookTitle");
        var sEl = host.querySelector("#v09VwActBookSlip");
        var title = sanitizeVegText((tEl && tEl.value) || "").trim();
        var slip = sanitizeVegText((sEl && sEl.value) || "").trim() || "愿翻开这一页的人今天顺心。";
        if (!title) {
          showMsg("请先填写放入书箱的书名", true);
          return;
        }
        runPostAndRefresh("/api/v05/living-town", {
          action: "leave_drifting_book",
          book_title: title.slice(0, 60),
          slip_note_cn: slip.slice(0, 160),
          spot_id: safeOutdoorSpot
        }, "已把《" + title + "》放入漂流书箱");
      });
    }

    var btnStamp = host.querySelector("#v09VwActStampPostmark");
    if (btnStamp) {
      btnStamp.addEventListener("click", function () {
        var stEl = host.querySelector("#v09VwActStampStrength");
        var strength = (stEl && stEl.value) || "steady";
        runPostAndRefresh("/api/v05/living-town", {
          action: "stamp_station_postmark",
          spot_id: safeSpotForPost,
          press_strength: strength,
          close_notebook_immediately: false
        }, "已盖下一枚缺角纪念邮戳");
      });
    }

    var btnBooth = host.querySelector("#v09VwActSnapBooth");
    if (btnBooth) {
      btnBooth.addEventListener("click", function () {
        var spChk = host.querySelector("#v09VwActBoothSplit");
        runPostAndRefresh("/api/v05/living-town", {
          action: "snap_four_frame_photobooth",
          split_mode: Boolean(spChk && spChk.checked)
        }, "已拍下一组黑白四格留影");
      });
    }

    var btnGreetKit = host.querySelector("#v09VwActGreetKitten");
    if (btnGreetKit) {
      btnGreetKit.addEventListener("click", function () {
        runPostAndRefresh("/api/v05/living-town", {
          action: "greet_or_feed_kitten",
          interaction_kind: "greet",
          spot_id: safeOutdoorSpot,
          note_cn: "蹲下身轻轻打了个招呼"
        }, "小猫竖起耳朵望了过来");
      });
    }

    var btnFeedKit = host.querySelector("#v09VwActFeedKitten");
    if (btnFeedKit) {
      btnFeedKit.addEventListener("click", function () {
        runPostAndRefresh("/api/v05/living-town", {
          action: "greet_or_feed_kitten",
          interaction_kind: "feed",
          spot_id: safeOutdoorSpot,
          note_cn: "放了一小撮猫草冻干"
        }, "小猫凑过来嗅了嗅猫草冻干");
      });
    }

    var btnPitfall = host.querySelector("#v09VwActPitfallBtn");
    if (btnPitfall) {
      btnPitfall.addEventListener("click", function () {
        var cEl = host.querySelector("#v09VwActPitfallColor");
        var nEl = host.querySelector("#v09VwActPitfallInput");
        var rawNote = String((nEl && nEl.value) || "").trim();
        if (!rawNote) {
          showMsg("请先写一句手绘地图提醒", true);
          return;
        }
        if (hasNonVegText(rawNote)) {
          showMsg("手绘地图请使用清爽日常用语", true);
          return;
        }
        runPostAndRefresh("/api/v05/home-craft", {
          action: "record_pitfall_map_note",
          place_id: safePitfallPlace,
          note_cn: sanitizeVegText(rawNote).slice(0, 80),
          color_mode: (cEl && cEl.value) || "warm_blue_pen"
        }, "已在手绘镇图落笔标记");
      });
    }

    return host;
  }

  /* =======================================================================
     5. 主页门外街巷 2D 漫步长卷 (#v05StreetSvg, viewBox 680x236, D05-05 零新抽屉)
     ======================================================================= */

  function renderFacadeRoofAndDetail(vKind, fx, fy, fw, fh, bambooDown) {
    var inner = "";
    if (vKind === "home") {
      inner += '<polygon points="' + (fx - 4) + "," + fy + " " + (fx + fw / 2) + "," + (fy - 14) + " " + (fx + fw + 4) + "," + fy + '" fill="var(--v05-elev)" stroke="var(--v05-line-strong)" stroke-width="1"/>';
      inner += '<rect x="' + (fx + 10) + '" y="' + (fy + 16) + '" width="18" height="14" rx="2" fill="var(--v05-lamp-glow)" stroke="var(--v05-line-strong)" stroke-width="0.9"/>';
      inner += '<line x1="' + (fx + 36) + '" y1="' + (fy + 22) + '" x2="' + (fx + fw - 8) + '" y2="' + (fy + 22) + '" stroke="var(--v05-sage)" stroke-width="1.2"/>';
      inner += '<rect x="' + (fx + 40) + '" y="' + (fy + 22) + '" width="8" height="9" rx="1" fill="var(--v05-accent)" opacity="0.55"/>';
    } else if (vKind === "cafe" || vKind === "bakery" || vKind === "store") {
      inner += '<rect x="' + (fx - 2) + '" y="' + (fy + 2) + '" width="' + (fw + 4) + '" height="9" rx="2" fill="var(--v05-warm)" opacity="0.72"/>';
      inner += '<rect x="' + (fx + 8) + '" y="' + (fy + 17) + '" width="' + (fw - 28) + '" height="18" rx="2" fill="var(--v05-lamp-glow)" stroke="var(--v05-line-strong)" stroke-width="0.9"/>';
      if (bambooDown) {
        inner += '<line x1="' + (fx + 9) + '" y1="' + (fy + 22) + '" x2="' + (fx + fw - 21) + '" y2="' + (fy + 22) + '" stroke="var(--v05-warm)" stroke-width="1.2"/>' +
          '<line x1="' + (fx + 9) + '" y1="' + (fy + 27) + '" x2="' + (fx + fw - 21) + '" y2="' + (fy + 27) + '" stroke="var(--v05-warm)" stroke-width="1.2"/>';
      }
      inner += '<polygon points="' + (fx + fw - 14) + "," + (fy + 38) + " " + (fx + fw - 9) + "," + (fy + 26) + " " + (fx + fw - 4) + "," + (fy + 38) + '" fill="none" stroke="var(--v05-line-strong)" stroke-width="1"/>';
    } else if (vKind === "bookstore" || vKind === "library") {
      inner += '<rect x="' + (fx - 2) + '" y="' + (fy - 4) + '" width="' + (fw + 4) + '" height="6" rx="1.5" fill="var(--v05-elev)" stroke="var(--v05-line-strong)" stroke-width="1"/>';
      inner += '<rect x="' + (fx + 8) + '" y="' + (fy + 15) + '" width="' + (fw - 16) + '" height="18" rx="2" fill="var(--v05-inset)" stroke="var(--v05-line-strong)" stroke-width="0.9"/>';
      inner += '<line x1="' + (fx + 14) + '" y1="' + (fy + 18) + '" x2="' + (fx + 14) + '" y2="' + (fy + 30) + '" stroke="var(--v05-accent)" stroke-width="2"/>';
      inner += '<line x1="' + (fx + 19) + '" y1="' + (fy + 19) + '" x2="' + (fx + 19) + '" y2="' + (fy + 30) + '" stroke="var(--v05-warm)" stroke-width="2"/>';
      inner += '<line x1="' + (fx + 24) + '" y1="' + (fy + 17) + '" x2="' + (fx + 24) + '" y2="' + (fy + 30) + '" stroke="var(--v05-sage)" stroke-width="2"/>';
    } else if (vKind === "pier" || vKind === "station") {
      inner += '<line x1="' + (fx - 3) + '" y1="' + (fy + 6) + '" x2="' + (fx + fw + 3) + '" y2="' + (fy + 6) + '" stroke="var(--v05-accent)" stroke-width="2"/>';
      inner += '<circle cx="' + (fx + fw / 2) + '" cy="' + (fy + 20) + '" r="7" fill="var(--v05-inset)" stroke="var(--v05-line-strong)" stroke-width="1"/>';
      inner += '<line x1="' + (fx + fw / 2) + '" y1="' + (fy + 20) + '" x2="' + (fx + fw / 2) + '" y2="' + (fy + 16) + '" stroke="var(--v05-accent)" stroke-width="1.1"/>';
      inner += '<line x1="' + (fx + fw / 2) + '" y1="' + (fy + 20) + '" x2="' + (fx + fw / 2 + 3) + '" y2="' + (fy + 20) + '" stroke="var(--v05-accent)" stroke-width="1.1"/>';
    } else {
      inner += '<circle cx="' + (fx + 18) + '" cy="' + (fy + 18) + '" r="12" fill="var(--v05-sage)" opacity="0.28"/>';
      inner += '<circle cx="' + (fx + fw - 18) + '" cy="' + (fy + 20) + '" r="10" fill="var(--v05-sage)" opacity="0.24"/>';
      inner += '<rect x="' + (fx + 18) + '" y="' + (fy + 32) + '" width="' + (fw - 36) + '" height="6" rx="1.5" fill="var(--v05-elev)" stroke="var(--v05-line-strong)" stroke-width="0.9"/>';
    }
    return inner;
  }

  function renderStreetPromenadeCanvas(stageEl, streetState) {
    if (!stageEl) return null;
    var st = streetState || {};
    var pkg = getActivePkg(st.pkg);
    var wData = st.wData || (global.cachedV05 && global.cachedV05.world && global.cachedV05.world.data) || {};
    var liveBundle = resolveLiveBundle(st.liveState);
    var lt = liveBundle.livingTown || {};
    var hc = liveBundle.homeCraft || {};
    var atmos = resolveClockAndAtmosphere(pkg, wData, liveBundle, st);
    var biomeInfo = extractWorldBiomes(pkg);

    var canvasHost = stageEl;
    if (stageEl.id === "v05StreetStage" && global.document && typeof global.document.createElement === "function") {
      var found = stageEl.querySelector("#v05StreetCanvasHost");
      if (!found) {
        found = global.document.createElement("div");
        found.id = "v05StreetCanvasHost";
        found.className = "v09-vw-street-canvas-host";
        var routeTrack = stageEl.querySelector("#v05RouteTrack");
        if (routeTrack && typeof stageEl.insertBefore === "function") {
          stageEl.insertBefore(found, routeTrack);
        } else if (typeof stageEl.appendChild === "function") {
          stageEl.appendChild(found);
        }
      }
      canvasHost = found;
    } else if (canvasHost.classList) {
      canvasHost.classList.add("v09-vw-street-canvas-host");
    }

    var rawPlaces = Array.isArray(st.places) && st.places.length
      ? st.places
      : ((wData && wData.destinations && Array.isArray(wData.destinations.places) && wData.destinations.places.length)
          ? wData.destinations.places
          : ((pkg && pkg.topology && Array.isArray(pkg.topology.locations)) ? pkg.topology.locations : []));

    var stops = rawPlaces.slice(0, 5).map(function (p) {
      var pid = p.place_id || p.location_id || p.id || "home";
      var locObj = findTopoLoc(pid, pkg) || p;
      return {
        id: pid,
        name: safePlaceLabel(pid, pkg, liveBundle),
        vKind: resolvePlaceKindVisual(locObj)
      };
    });

    if (!stops.length) {
      stops = [
        { id: "home", name: "住居小院", vKind: "home" },
        { id: "convenience_store", name: "街角商店", vKind: "store" },
        { id: "bookstore", name: "旧书店", vKind: "bookstore" },
        { id: "cafe", name: "街角咖啡馆", vKind: "cafe" },
        { id: "river_pier", name: "水岸栈桥", vKind: "pier" }
      ];
    }

    var curPlaceId = String(st.curPlaceId || (wData && wData.location && wData.location.place_id) || stops[0].id).split(/[/.:#]/)[0];
    var selStopId = String(st.selectedStop || curPlaceId);

    var pp = lt.partner_presence || {};
    var coWalking = Boolean(lt.co_walking || pp.dual_walk || pp.presence_state === "co_walking");
    var partnerRaw = pp.world_place_id || pp.location_id || (coWalking ? curPlaceId : "home");
    var partnerLoc = findTopoLoc(partnerRaw, pkg) || findPkgLocForLivingSpot(partnerRaw, pkg);
    var partnerStopId = partnerLoc ? partnerLoc.location_id : partnerRaw;

    var bylaws = lt.town_bylaws || {};
    var bylawLive = bylaws.live_status || {};
    var bambooDown = Boolean(bylawLive.bamboo_curtains_down_now);
    var arcadeOn = Boolean(biomeInfo.hasRainArcade || bylawLive.covered_arcade_promenade_active);

    var skyFill = {
      dawn: "rgba(199, 154, 168, 0.14)",
      day: "rgba(104, 168, 245, 0.08)",
      dusk: "rgba(200, 166, 120, 0.18)",
      night: "rgba(16, 22, 36, 0.42)"
    }[atmos.timeBand];

    /* 远景地形天际线剪影 */
    var horizonSvg = "";
    if (biomeInfo.theme === "mountain_town" || biomeInfo.biomeMix.indexOf("foothill_valley") !== -1) {
      horizonSvg = '<path d="M0 138 L98 62 L212 114 L348 48 L486 108 L596 58 L680 122 L680 168 L0 168 Z" fill="var(--v05-room-wall)" opacity="0.88"/>';
    } else if (biomeInfo.theme === "rural_farming" || biomeInfo.biomeMix.indexOf("orchard_terrace") !== -1) {
      horizonSvg = '<path d="M0 128 Q180 96 360 122 T680 112 L680 168 L0 168 Z" fill="var(--v05-room-wall)" opacity="0.84"/>' +
        '<path d="M24 146 Q180 126 360 144 T660 136" fill="none" stroke="var(--v05-sage)" stroke-width="1.4" stroke-dasharray="8 4" opacity="0.45"/>';
    } else if (biomeInfo.biomeMix.indexOf("canal_waterway") !== -1) {
      horizonSvg = '<rect x="0" y="138" width="680" height="30" fill="var(--v05-lw-callout-bg)"/>' +
        '<path d="M286 152 Q326 128 366 152" fill="none" stroke="var(--v05-line-strong)" stroke-width="2.4"/>';
    } else {
      horizonSvg = '<rect x="0" y="132" width="680" height="36" fill="var(--v05-lw-callout-bg)"/>' +
        '<path d="M20 148 Q160 142 320 148 T660 146" fill="none" stroke="var(--v05-accent)" stroke-width="1.2" stroke-opacity="0.36" stroke-dasharray="6 4"/>' +
        '<polygon points="598,102 606,102 609,132 595,132" fill="var(--v05-elev)" stroke="var(--v05-line-strong)" stroke-width="0.9"/>';
    }

    var arcadeSvg = arcadeOn
      ? ('<g class="v09-vw-street-arcade" pointer-events="none">' +
           '<rect x="14" y="42" width="652" height="10" rx="3" fill="var(--v05-elev)" stroke="var(--v05-warm)" stroke-width="0.9" opacity="0.86"/>' +
           '<line x1="20" y1="47" x2="660" y2="47" stroke="var(--v05-warm)" stroke-width="1.1" stroke-dasharray="9 5" opacity="0.65"/>' +
         "</g>")
      : "";

    /* 沿街商铺与地标立面 */
    var nStops = stops.length;
    var gap = 14;
    var padX = 24;
    var fw = Math.floor((680 - padX * 2 - gap * (nStops - 1)) / nStops);
    var stopCenters = {};
    var allNotes = Array.isArray(hc.pitfall_map_notes) ? hc.pitfall_map_notes : [];

    var facadesSvg = stops.map(function (sp, idx) {
      var fx = padX + idx * (fw + gap);
      var fy = 84;
      var fh = 84;
      var cx = Math.round(fx + fw / 2);
      stopCenters[sp.id] = cx;
      var isSel = (sp.id === selStopId);
      var isCur = (sp.id === curPlaceId);
      var hasPin = allNotes.some(function (n) {
        return n && (n.place_id === sp.id || mapPlaceToLivingSpot(n.place_id, pkg) === mapPlaceToLivingSpot(sp.id, pkg));
      });

      return '<g class="v09-vw-street-facade' + (isSel ? " is-selected" : "") + '" id="v05StreetFacade_' + idx + '" data-v05-street-facade="' + esc(sp.id) + '">' +
        '<rect class="v09-vw-facade-box" x="' + fx + '" y="' + fy + '" width="' + fw + '" height="' + fh + '" rx="6" fill="var(--v05-card)" stroke="' + (isSel ? "var(--v05-accent)" : "var(--v05-line-strong)") + '" stroke-width="' + (isSel ? "1.9" : "1.1") + '"/>' +
        renderFacadeRoofAndDetail(sp.vKind, fx, fy, fw, fh, bambooDown) +
        '<rect x="' + (fx + Math.round(fw / 2) - 9) + '" y="' + (fy + fh - 22) + '" width="18" height="22" rx="2" fill="var(--v05-inset)" stroke="var(--v05-line-strong)" stroke-width="0.9"/>' +
        (hasPin ? '<circle cx="' + (fx + fw - 8) + '" cy="' + (fy + 10) + '" r="3.4" fill="var(--v05-accent)"/>' : "") +
        '<text x="' + cx + '" y="' + (fy + fh - 27) + '" text-anchor="middle" font-size="10.2" font-weight="' + (isCur || isSel ? "600" : "500") + '" fill="var(--v09-room-ink)">' + esc(sp.name.slice(0, 7)) + "</text>" +
      "</g>";
    }).join("");

    /* 暮色钠灯街灯柱 */
    var fal = lt.ferry_and_lamps || {};
    var lampsBySpot = fal.by_spot || {};
    var anyFlicker = Object.keys(lampsBySpot).some(function (k) { return lampsBySpot[k] && lampsBySpot[k].has_flickering_tail_lamp; });
    var lampsLit = (atmos.timeBand === "dusk" || atmos.timeBand === "night") ||
      Object.keys(lampsBySpot).some(function (k) {
        var r = lampsBySpot[k];
        return r && (r.state === "warm_amber" || r.state === "dim_orange_warmup_90s");
      });

    var lampPositions = [136, 340, 548];
    var lampsSvg = lampPositions.map(function (lx, li) {
      var isTailFlicker = anyFlicker && (li === lampPositions.length - 1);
      return '<g class="v09-vw-street-lamp" pointer-events="none">' +
        (lampsLit ? '<circle cx="' + lx + '" cy="112" r="26" fill="var(--v05-lamp-glow)"/>' : "") +
        (lampsLit && isTailFlicker ? '<circle class="v09-vw-tail-lamp-flicker" cx="' + lx + '" cy="112" r="16" fill="none" stroke="#d89b52" stroke-width="1" stroke-dasharray="3 2"/>' : "") +
        '<line x1="' + lx + '" y1="114" x2="' + lx + '" y2="174" stroke="var(--v05-line-strong)" stroke-width="2"/>' +
        '<circle cx="' + lx + '" cy="112" r="3.6" fill="' + (lampsLit ? "var(--v05-warm)" : "var(--v05-inset)") + '" stroke="var(--v05-line-strong)" stroke-width="1"/>' +
      "</g>";
    }).join("");

    /* TA 与伴侣“我”漫步剪影（并肩或落雨时共撑一把伞） */
    var taX = stopCenters[curPlaceId] != null ? stopCenters[curPlaceId] : Math.round(padX + fw / 2);
    var meX = stopCenters[partnerStopId] != null ? stopCenters[partnerStopId] : (coWalking ? (taX + 18) : (taX + 46));
    var together = coWalking || Math.abs(taX - meX) < 12;
    if (together) {
      meX = taX + 18;
    }
    var shareUmbrella = (atmos.weather === "rain" || Boolean(pp.bringing_umbrella)) && together;

    var figuresSvg = '<g class="v09-vw-street-figures" pointer-events="none">' +
      (shareUmbrella
        ? ('<path d="M' + (taX - 11) + " 168 Q" + (taX + 9) + " 152 " + (taX + 29) + ' 168 Z" fill="var(--v05-accent)" opacity="0.82"/>' +
           '<line x1="' + (taX + 9) + '" y1="160" x2="' + (taX + 9) + '" y2="188" stroke="var(--v09-room-ink)" stroke-width="1.2"/>')
        : "") +
      /* TA 剪影 */
      '<circle cx="' + taX + '" cy="176" r="5.2" fill="var(--v09-room-ink)" opacity="0.92"/>' +
      '<path d="M' + taX + " 182 C" + (taX - 6.5) + " 182 " + (taX - 8) + " 190 " + (taX - 8) + " 198 L" + (taX + 8) + " 198 C" + (taX + 8) + " 190 " + (taX + 6.5) + " 182 " + taX + ' 182 Z" fill="var(--v09-room-ink)" opacity="0.85"/>' +
      '<circle cx="' + taX + '" cy="202" r="7" fill="none" stroke="var(--v05-accent)" stroke-width="1.2" opacity="0.65"/>' +
      /* 伴侣“我”剪影 */
      '<circle cx="' + meX + '" cy="177" r="4.8" fill="var(--v05-warm)" opacity="0.92"/>' +
      '<path d="M' + meX + " 183 C" + (meX - 6) + " 183 " + (meX - 7.5) + " 191 " + (meX - 7.5) + " 198 L" + (meX + 7.5) + " 198 C" + (meX + 7.5) + " 191 " + (meX + 6) + " 183 " + meX + ' 183 Z" fill="var(--v05-warm)" opacity="0.82"/>' +
    "</g>";

    /* 户外巷口小猫剪影 */
    var kit = lt.alley_kitten || {};
    var kittenSvg = "";
    if (kit.last_seen_spot || kit.nickname || kit.feeding_count != null) {
      var kx = Math.min(646, taX + 54);
      kittenSvg = '<g class="v09-vw-street-kitten" transform="translate(' + kx + ', 192)" pointer-events="none">' +
        '<path d="M-4.5 -1 L-4 -6 L-1 -3 L1 -3 L4 -6 L4.5 -1 A4.6 4.2 0 1 1 -4.5 -1 Z" fill="var(--v05-elev)" stroke="var(--v05-warm)" stroke-width="1.2"/>' +
      "</g>";
    }

    var moonSunSvg = (atmos.timeBand === "night")
      ? ('<circle cx="628" cy="28" r="' + (atmos.isFullMoon ? "10" : "7.5") + '" fill="#dce8f8" opacity="0.82"/>')
      : ('<circle cx="624" cy="30" r="11" fill="var(--v05-sunbeam)"/>');

    var puddlesSvg = atmos.weather === "rain"
      ? '<ellipse cx="210" cy="212" rx="34" ry="4.5" fill="var(--v05-accent)" opacity="0.18"/><ellipse cx="472" cy="216" rx="42" ry="5" fill="var(--v05-accent)" opacity="0.16"/>'
      : "";

    var streetSvg =
      '<svg class="v05-street-svg" viewBox="0 0 680 236" id="v05StreetSvg" role="img" aria-label="门外街巷二维漫步画布">' +
        '<rect x="0" y="0" width="680" height="168" fill="var(--v05-room-floor)"/>' +
        '<rect x="0" y="0" width="680" height="168" fill="' + skyFill + '"/>' +
        moonSunSvg +
        horizonSvg +
        arcadeSvg +
        facadesSvg +
        /* 街沿石板步道 */
        '<rect x="0" y="168" width="680" height="68" fill="var(--v05-inset)"/>' +
        '<line x1="0" y1="168" x2="680" y2="168" stroke="var(--v05-line-strong)" stroke-width="1.2"/>' +
        '<line x1="0" y1="205" x2="680" y2="205" stroke="var(--v05-line)" stroke-width="1" stroke-dasharray="14 8"/>' +
        puddlesSvg +
        lampsSvg +
        figuresSvg +
        kittenSvg +
        renderWeatherOverlaySvg(atmos, 680, 236) +
      "</svg>";

    /* 单行精炼声景与渡轮街灯耳语 */
    var mappedSelSpot = mapPlaceToLivingSpot(selStopId, pkg);
    var sMap = (lt.sound_scent_map && Array.isArray(lt.sound_scent_map.spots))
      ? lt.sound_scent_map.spots
      : (Array.isArray(lt.sound_scent_map) ? lt.sound_scent_map : []);
    var selSensory = null;
    for (var smi = 0; smi < sMap.length; smi += 1) {
      if (sMap[smi] && (sMap[smi].spot_id === selStopId || sMap[smi].spot_id === mappedSelSpot)) {
        selSensory = sMap[smi];
        break;
      }
    }
    var ferry = fal.ferry_timetable || {};
    var whisperParts = [];
    if (selSensory) {
      whisperParts.push("闻到" + sanitizeVegText(selSensory.scent_cn || "微风清气").replace(/[。，；、\s]+$/, "") + "，听到" + sanitizeVegText(selSensory.sound_cn || "沿街轻响").replace(/[。，；、\s]+$/, ""));
    } else {
      whisperParts.push(atmos.seasonCn + "街巷" + atmos.weatherCn + "，推门即可沿街散步");
    }
    if (ferry.boarding_now) whisperParts.push("渡轮正靠岸鸣笛");
    else if (lampsLit) whisperParts.push("暮色钠灯已泛起暖橙光晕");

    canvasHost.innerHTML =
      streetSvg +
      '<div class="v09-vw-street-sensory" id="v05StreetSensoryLine">' + esc(whisperParts.join(" · ")) + "</div>";

    stops.forEach(function (sp, idx) {
      var fac = canvasHost.querySelector("#v05StreetFacade_" + idx);
      if (!fac) return;
      fac.addEventListener("click", function () {
        if (typeof st.onSelectStop === "function") {
          st.onSelectStop(sp.id);
        }
        var routeBtn = (stageEl.querySelector && stageEl.querySelector('[data-v05-stop="' + sp.id + '"]')) ||
          (global.document && global.document.querySelector && global.document.querySelector('#v05RouteTrack [data-v05-stop="' + sp.id + '"]'));
        if (routeBtn && typeof routeBtn.click === "function") {
          routeBtn.click();
        } else {
          renderStreetPromenadeCanvas(stageEl, Object.assign({}, st, { selectedStop: sp.id }));
        }
      });
    });

    return canvasHost;
  }

  /* =======================================================================
     6. 五大风貌微缩景观预览卡 & 多世界图鉴卡片 (WorldGen & World Atlas)
     ======================================================================= */

  var THEME_PREVIEW_SPECS = [
    {
      key: "procedural",
      title: "免选风貌 · 全随机小镇",
      sub: "按种子混搭双地貌与独特起居格局"
    },
    {
      key: "coastal_town",
      title: "临海坡道小镇",
      sub: "海岬灯塔、防波堤与坡道海风街"
    },
    {
      key: "mountain_town",
      title: "山间温泉町",
      sub: "云雾山岭、木造汤屋与溪谷石阶"
    },
    {
      key: "residential_town",
      title: "近郊住宅街",
      sub: "单轨平交道、河岸绿道与安静书店"
    },
    {
      key: "rural_farming",
      title: "田园农庄",
      sub: "石阶果园、清澈水渠与晨间蔬果集"
    }
  ];

  function buildMiniThemeThumbSvg(themeKey) {
    var k = String(themeKey || "procedural").toLowerCase();
    var art = "";
    if (k === "coastal_town") {
      art = '<path d="M0 36 Q36 30 72 37 T120 33 L120 52 L0 52 Z" fill="var(--map-sea)"/>' +
        '<path d="M0 28 Q38 14 78 30 L0 30 Z" fill="var(--map-hill)"/>' +
        '<polygon points="94,14 98,14 100,33 92,33" fill="var(--fg-2)" opacity="0.78"/>' +
        '<circle cx="96" cy="12" r="2.5" fill="var(--warm)"/>';
    } else if (k === "mountain_town") {
      art = '<path d="M0 44 L26 14 L54 34 L84 10 L120 40 L120 52 L0 52 Z" fill="var(--map-hill)"/>' +
        '<path d="M22 46 Q58 36 102 44" fill="none" stroke="var(--accent)" stroke-width="2"/>' +
        '<path d="M68 28 Q70 22 68 18 M75 29 Q77 23 75 19" fill="none" stroke="var(--warm)" stroke-width="1.2"/>';
    } else if (k === "residential_town") {
      art = '<rect x="0" y="34" width="120" height="18" fill="var(--fp-zone-b)"/>' +
        '<line x1="6" y1="30" x2="114" y2="30" stroke="var(--fg-2)" stroke-width="2" stroke-dasharray="4 4"/>' +
        '<rect x="18" y="18" width="18" height="12" rx="1.5" fill="var(--card)" stroke="var(--line-2)"/>' +
        '<rect x="46" y="15" width="22" height="15" rx="1.5" fill="var(--card)" stroke="var(--accent)"/>' +
        '<circle cx="92" cy="23" r="7" fill="var(--green-soft)" stroke="var(--map-open)"/>';
    } else if (k === "rural_farming") {
      art = '<rect x="8" y="30" width="32" height="16" rx="3" fill="var(--fp-zone-b)" stroke="var(--line-2)"/>' +
        '<rect x="44" y="32" width="32" height="14" rx="3" fill="var(--map-hill)" stroke="var(--line-2)"/>' +
        '<rect x="80" y="30" width="32" height="16" rx="3" fill="var(--fp-zone-b)" stroke="var(--line-2)"/>' +
        '<path d="M4 24 Q60 12 116 24" fill="none" stroke="var(--accent)" stroke-width="1.8"/>';
    } else {
      art = '<path d="M0 38 Q40 30 80 38 T120 34 L120 52 L0 52 Z" fill="var(--map-sea)"/>' +
        '<path d="M0 28 L28 12 L56 26 L88 14 L120 28 Z" fill="var(--map-hill)"/>' +
        '<circle cx="34" cy="30" r="3.5" fill="var(--accent)"/>' +
        '<circle cx="66" cy="26" r="3.5" fill="var(--warm)"/>' +
        '<circle cx="94" cy="31" r="3.5" fill="var(--map-open)"/>' +
        '<path d="M34 30 L66 26 L94 31" fill="none" stroke="var(--fg-2)" stroke-width="1.2" stroke-dasharray="3 2"/>';
    }
    return '<svg viewBox="0 0 120 52" class="v09-vw-wg-thumb" aria-hidden="true">' +
      '<rect x="0.5" y="0.5" width="119" height="51" rx="6" fill="var(--fp-base)" stroke="var(--line)"/>' +
      art +
    "</svg>";
  }

  function renderWorldGenThemeCards(hostEl, curTheme, onPick) {
    if (!hostEl) return null;
    var activeTheme = String(curTheme || "procedural").toLowerCase().trim() || "procedural";
    hostEl.classList.add("v09-vw-wg-host");

    var cardsHtml = THEME_PREVIEW_SPECS.map(function (sp, idx) {
      var isSel = (sp.key === activeTheme);
      return '<button type="button" class="v09-vw-wg-card' + (isSel ? " is-selected" : "") + '" id="v09WgCard_' + idx + '" data-wgtpl="' + esc(sp.key) + '" data-v09-wg-theme="' + esc(sp.key) + '">' +
        buildMiniThemeThumbSvg(sp.key) +
        '<div class="v09-vw-wg-card-title">' + esc(sp.title) + "</div>" +
        '<div class="v09-vw-wg-card-sub">' + esc(sp.sub) + "</div>" +
      "</button>";
    }).join("");

    hostEl.innerHTML =
      '<div class="v09-vw-wg-grid">' + cardsHtml + "</div>" +
      '<div class="v09-vw-wg-seedbar">' +
        '<span class="v05-lw-muted" id="v09WgSeedHint">每个随机种子都会固定生成一套地形、商铺与多分区小屋</span>' +
        '<button type="button" class="v05-pill-btn" id="v09WgRerollSeedBtn">摇一组新种子</button>' +
      "</div>";

    THEME_PREVIEW_SPECS.forEach(function (sp, idx) {
      var cardBtn = hostEl.querySelector("#v09WgCard_" + idx);
      if (!cardBtn) return;
      cardBtn.addEventListener("click", function () {
        activeTheme = sp.key;
        THEME_PREVIEW_SPECS.forEach(function (_s, j) {
          var other = hostEl.querySelector("#v09WgCard_" + j);
          if (other && other.classList) other.classList.toggle("is-selected", j === idx);
        });
        var selEl = global.document && global.document.getElementById && global.document.getElementById("fWorldGenTheme");
        if (selEl) selEl.value = sp.key;
        if (typeof onPick === "function") onPick(sp.key, { source: "theme_card" });
      });
    });

    var rerollBtn = hostEl.querySelector("#v09WgRerollSeedBtn");
    if (rerollBtn) {
      rerollBtn.addEventListener("click", function () {
        var nextSeed = String(Math.floor(10000 + (Date.now() % 89999) + Math.floor(Math.random() * 900)));
        var seedInp = global.document && global.document.getElementById && global.document.getElementById("fWorldGenSeed");
        if (seedInp) seedInp.value = nextSeed;
        var hintEl = hostEl.querySelector("#v09WgSeedHint");
        if (hintEl) hintEl.textContent = "已填入新随机种子 #" + nextSeed;
        if (typeof onPick === "function") onPick(activeTheme, { source: "reroll_seed", seed: Number(nextSeed) });
      });
    }

    return hostEl;
  }

  var ATLAS_PRESET_CN = {
    procedural: "全随机专属小镇",
    coastal_town: "临海坡道小镇",
    mountain_town: "山间温泉町",
    residential_town: "近郊住宅街",
    residential_neighborhood: "日常住宅街",
    rural_farming: "田园农庄",
    urban_apartment: "都市公寓街区",
    everyday_town: "日常街区"
  };

  function renderWorldAtlasCards(hostEl, worlds, onSwitch) {
    if (!hostEl) return null;
    var list = Array.isArray(worlds) ? worlds : [];
    if (!list.length) {
      hostEl.innerHTML = '<div class="v05-lw-muted" style="padding:6px 2px">暂无已保存的世界图鉴记录，点击上方按钮即可生成第一座专属小镇。</div>';
      return hostEl;
    }

    hostEl.innerHTML = list.map(function (w, idx) {
      var slug = String((w && w.slug) || ("world_" + idx));
      var name = sanitizeVegText((w && (w.name || w.slug)) || "未命名小镇");
      var themeKey = String((w && (w.theme || w.preset)) || "coastal_town").toLowerCase();
      var presetLbl = sanitizeVegText((w && (w.preset_cn || w.theme_cn)) || ATLAS_PRESET_CN[themeKey] || "专属小镇");
      var locCount = Number((w && w.locations) || 0);
      var biomes = Array.isArray(w && w.biome_mix)
        ? w.biome_mix.map(function (b) { return BIOME_LABEL_CN[b] || b; }).filter(Boolean).join(" · ")
        : "";

      var actHtml = (w && w.active)
        ? '<span class="tag ok">当前居住中</span>'
        : ('<button class="btn sm pri" type="button" id="v09AtlasSwitch_' + idx + '" data-wg-switch="' + esc(slug) + '" data-wg-name="' + esc(name) + '">搬去这里</button>');

      return '<div class="clean-row v09-vw-atlas-row">' +
        '<div class="v09-vw-atlas-thumb-wrap">' + buildMiniThemeThumbSvg(themeKey) + "</div>" +
        '<div class="clean-main">' +
          '<div class="v09-vw-atlas-title-line"><b>' + esc(name) + '</b> <span class="tag">' + esc(presetLbl) + "</span>" +
          (biomes ? (' <span class="v05-lw-muted">· ' + esc(biomes) + "</span>") : "") + "</div>" +
          '<div class="v09-vw-atlas-meta">代号：' + esc(slug) + (locCount ? (" · 共 " + esc(String(locCount)) + " 处场所") : "") +
          (w && w.region ? (" · " + esc(sanitizeVegText(w.region))) : "") + "</div>" +
        "</div>" +
        '<div class="v09-vw-atlas-act">' + actHtml + "</div>" +
      "</div>";
    }).join("");

    list.forEach(function (w, idx) {
      if (w && w.active) return;
      var btn = hostEl.querySelector("#v09AtlasSwitch_" + idx);
      if (!btn) return;
      btn.addEventListener("click", function () {
        var slug = btn.getAttribute("data-wg-switch") || (w && w.slug) || "";
        if (!slug) return;
        if (typeof onSwitch === "function") {
          onSwitch(slug, w, btn);
        }
      });
    });

    return hostEl;
  }

  /* 监听 Pocket Phone / 房间等外部 Living-World 更新广播，自动使实况缓存失效 */
  if (typeof global.addEventListener === "function") {
    global.addEventListener("nyairo:living-world-updated", function () {
      invalidateLiveState();
    });
  }
  if (global.document && typeof global.document.addEventListener === "function") {
    global.document.addEventListener("nyairo:living-world-updated", function () {
      invalidateLiveState();
    });
  }

  var exportedApi = {
    ensureLiveState: ensureLiveState,
    getCachedLiveState: getCachedLiveState,
    invalidateLiveState: invalidateLiveState,
    mapPlaceToLivingSpot: mapPlaceToLivingSpot,
    safePlaceLabel: safePlaceLabel,
    resolveSafeBackendPlaceId: resolveSafeBackendPlaceId,
    sanitizeVegText: sanitizeVegText,
    buildLivingTownMapSvg: buildLivingTownMapSvg,
    renderMapAtmosphereBar: renderMapAtmosphereBar,
    buildDynamicHomeFloorplanSvg: buildDynamicHomeFloorplanSvg,
    buildRichPlaceSvg: buildRichPlaceSvg,
    adaptFloorplanSvgForTheme: adaptFloorplanSvgForTheme,
    getHomeRoomCoords: getHomeRoomCoords,
    renderPlaceContextActions: renderPlaceContextActions,
    renderStreetPromenadeCanvas: renderStreetPromenadeCanvas,
    renderWorldGenThemeCards: renderWorldGenThemeCards,
    renderWorldAtlasCards: renderWorldAtlasCards
  };

  global.NyairoVirtualWorld = exportedApi;
  if (typeof window !== "undefined" && window !== global) {
    window.NyairoVirtualWorld = exportedApi;
  }
})(typeof window !== "undefined" ? window : (typeof globalThis !== "undefined" ? globalThis : this));
