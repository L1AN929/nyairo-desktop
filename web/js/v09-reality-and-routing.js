/* v09-reality-and-routing.js — NyAiro v0.3 现实桥梁网关 + 36B-5 亲密场景呈现模型路由
 * 纯 UTF-8 LF、零表情符号、零硬编码性别代词与角色名。
 * 只经本机伴侣与部署者网关 /api/v07/v03-ecology 与 /api/v07/adult-intimacy 通信。
 */
(function (global) {
  "use strict";

  if (global.__nyairoRealityRoutingBooted) return;
  global.__nyairoRealityRoutingBooted = true;

  var STYLE_ID = "v09RealityRoutingStyle";
  var HOST_REALITY = "v09RealityBridgeHost";
  var HOST_ROUTE = "v09RenderRouteHost";
  var API_ECO = "/api/v07/v03-ecology";
  var API_ADULT = "/api/v07/adult-intimacy";
  var TTL_MS = 30000;

  var TIER_LABELS = {
    FADE_OUT: "淡出 · 留白拉灯",
    SUGGESTIVE: "含蓄 · 感官氛围",
    EXPLICIT: "直接 · 具身直白",
    UNAVAILABLE: "已停用"
  };

  var BASIS_LABELS = {
    none: "未确认政策（封顶淡出）",
    deployer_attested: "部署者已核对政策",
    self_hosted: "自部署本地模型",
    deployer_configured_standard: "标准默认路由"
  };

  var STATUS_LABELS = {
    ACTIVE: "可用",
    DEGRADED: "降级观察",
    SUSPENDED: "已熔断暂停",
    UNCONFIGURED: "未配置"
  };

  var state = {
    ecoDoc: null,
    ecoAt: 0,
    ecoBusy: false,
    ecoFoldOpen: false,
    ecoStatus: "",
    ecoStatusKind: "",
    adultDoc: null,
    adultAt: 0,
    adultBusy: false,
    adultStatus: "",
    adultStatusKind: "",
    draft: {
      weather_city: "",
      rss_label: "",
      rss_url: "",
      cal_date: "",
      cal_time: "",
      cal_title: "",
      route_id: "",
      route_role: "primary",
      provider: "",
      model: "",
      policy_basis: "none",
      max_tier: "FADE_OUT",
      policy_doc_ref: ""
    }
  };

  function $(id) {
    return document.getElementById(id);
  }

  function esc(v) {
    return String(v == null ? "" : v).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  function num(v, fallback) {
    if (typeof v === "number" && isFinite(v)) return v;
    if (typeof v === "string" && v.trim() !== "" && isFinite(Number(v))) return Number(v);
    return fallback;
  }

  function toast(msg, kind) {
    if (typeof global.showToast === "function") global.showToast(msg, kind || "");
  }

  async function apiGet(url) {
    if (typeof global.jget === "function") return global.jget(url);
    var resp = await fetch(url, { credentials: "same-origin", headers: { Accept: "application/json" } });
    if (!resp.ok) throw new Error("HTTP " + resp.status);
    return resp.json();
  }

  async function apiPost(url, payload) {
    if (typeof global.jpost === "function") return global.jpost(url, payload);
    var resp = await fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload || {})
    });
    var doc = await resp.json().catch(function () { return null; });
    if (!resp.ok) {
      var err = new Error((doc && (doc.reason || doc.reason_code)) || ("HTTP " + resp.status));
      err.payload = doc;
      throw err;
    }
    return doc;
  }

  function isVisible(el) {
    if (!el || !el.isConnected) return false;
    var r = el.getBoundingClientRect();
    return r.width > 0 || r.height > 0;
  }

  function todayYmd() {
    var d = new Date();
    var m = String(d.getMonth() + 1).padStart(2, "0");
    var day = String(d.getDate()).padStart(2, "0");
    return String(d.getFullYear()) + "-" + m + "-" + day;
  }

  function injectStyle() {
    if ($(STYLE_ID)) return;
    var css = [
      ".v09-rr-fold{margin:12px 0;background:var(--surface,#181a20);border:1px solid var(--line,rgba(255,255,255,.09));border-radius:14px;overflow:hidden;color:var(--ink,#eceef2)}",
      ".v09-rr-fold>summary{list-style:none;cursor:pointer;display:flex;align-items:center;justify-content:space-between;gap:10px;padding:12px 16px;font-size:13.5px;font-weight:600;user-select:none}",
      ".v09-rr-fold>summary::-webkit-details-marker{display:none}",
      ".v09-rr-body{padding:0 16px 15px;display:flex;flex-direction:column;gap:12px;border-top:1px solid var(--line,rgba(255,255,255,.08))}",
      ".v09-rr-pill{display:inline-flex;align-items:center;padding:3px 9px;border-radius:999px;font-size:11.5px;font-weight:500;background:var(--surface2,rgba(255,255,255,.06));border:1px solid var(--line,rgba(255,255,255,.1));color:var(--ink2,#9da4b3)}",
      ".v09-rr-pill.is-on{color:#6dd5a3;border-color:rgba(109,213,163,.35);background:rgba(109,213,163,.1)}",
      ".v09-rr-pill.is-warn{color:#f0b96b;border-color:rgba(240,185,107,.35);background:rgba(240,185,107,.1)}",
      ".v09-rr-pill.is-bad{color:#eb7a7a;border-color:rgba(235,122,122,.35);background:rgba(235,122,122,.1)}",
      ".v09-rr-sec{display:flex;flex-direction:column;gap:7px;padding-top:10px}",
      ".v09-rr-sec-title{font-size:12px;font-weight:600;color:var(--ink2,#9da4b3);display:flex;align-items:center;justify-content:space-between;gap:8px}",
      ".v09-rr-row{display:flex;align-items:center;gap:8px;flex-wrap:wrap}",
      ".v09-rr-row input,.v09-rr-row select{background:var(--surface2,#101217);color:var(--ink,#eceef2);border:1px solid var(--line,rgba(255,255,255,.12));border-radius:10px;padding:7px 10px;font-size:12.5px;min-height:33px;outline:none}",
      ".v09-rr-row input:focus,.v09-rr-row select:focus{border-color:var(--accent,#7da6db)}",
      ".v09-rr-grow{flex:1 1 170px;min-width:130px}",
      ".v09-rr-btn{appearance:none;border:none;border-radius:980px;padding:7px 14px;font-size:12.5px;font-weight:500;cursor:pointer;background:var(--accent,#365c91);color:#f6f7f9;transition:opacity .15s}",
      ".v09-rr-btn:hover:not(:disabled){opacity:.9}",
      ".v09-rr-btn:disabled{opacity:.48;cursor:not-allowed}",
      ".v09-rr-btn.ghost{background:var(--surface2,rgba(255,255,255,.06));color:var(--ink,#eceef2);border:1px solid var(--line,rgba(255,255,255,.12))}",
      ".v09-rr-btn.sm{padding:5px 11px;font-size:12px}",
      ".v09-rr-card-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:10px;margin-top:6px}",
      ".v09-rr-subcard{background:var(--surface2,rgba(255,255,255,.04));border:1px solid var(--line,rgba(255,255,255,.08));border-radius:12px;padding:10px 12px;display:flex;flex-direction:column;gap:5px}",
      ".v09-rr-list{display:flex;flex-direction:column;gap:6px}",
      ".v09-rr-item{display:flex;align-items:center;justify-content:space-between;gap:8px;padding:8px 10px;border-radius:10px;background:var(--surface2,rgba(255,255,255,.04));border:1px solid var(--line,rgba(255,255,255,.08));font-size:12.5px;flex-wrap:wrap}",
      ".v09-rr-item-main{display:flex;flex-direction:column;gap:3px;min-width:0;flex:1 1 200px}",
      ".v09-rr-sub{font-size:12px;color:var(--ink2,#9da4b3);line-height:1.45}",
      ".v09-rr-status{font-size:12px;min-height:16px;color:var(--ink2,#9da4b3)}",
      ".v09-rr-status.is-ok{color:#6dd5a3}",
      ".v09-rr-status.is-warn{color:#f0b96b}",
      ".v09-rr-form-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(175px,1fr));gap:8px;margin-top:8px}",
      ".v09-rr-field{display:flex;flex-direction:column;gap:4px;font-size:11.5px;color:var(--ink2,#9da4b3)}",
      ".v09-rr-field input,.v09-rr-field select{background:var(--surface2,#101217);color:var(--ink,#eceef2);border:1px solid var(--line,rgba(255,255,255,.12));border-radius:9px;padding:6px 9px;font-size:12.5px;outline:none}",
      "html[data-theme=\"light\"] .v09-rr-fold{background:#f6f7f9;border-color:rgba(16,18,24,.09);color:#181a20}",
      "html[data-theme=\"light\"] .v09-rr-body{border-top-color:rgba(16,18,24,.08)}",
      "html[data-theme=\"light\"] .v09-rr-pill{background:#eef1f6;border-color:rgba(16,18,24,.1);color:#505868}",
      "html[data-theme=\"light\"] .v09-rr-pill.is-on{background:#e3f3eb;border-color:rgba(36,138,88,.25);color:#1d6f46}",
      "html[data-theme=\"light\"] .v09-rr-pill.is-warn{background:#fbf2e2;border-color:rgba(181,116,24,.25);color:#8f580d}",
      "html[data-theme=\"light\"] .v09-rr-pill.is-bad{background:#fbe9e9;border-color:rgba(186,58,58,.25);color:#a02b2b}",
      "html[data-theme=\"light\"] .v09-rr-row input,html[data-theme=\"light\"] .v09-rr-row select,html[data-theme=\"light\"] .v09-rr-field input,html[data-theme=\"light\"] .v09-rr-field select{background:#ffffff;color:#181a20;border-color:rgba(16,18,24,.14)}",
      "html[data-theme=\"light\"] .v09-rr-btn.ghost{background:#eef1f6;color:#181a20;border-color:rgba(16,18,24,.12)}",
      "html[data-theme=\"light\"] .v09-rr-subcard,html[data-theme=\"light\"] .v09-rr-item{background:#eef1f6;border-color:rgba(16,18,24,.08)}",
      "html[data-theme=\"light\"] .v09-rr-sec-title,html[data-theme=\"light\"] .v09-rr-sub,html[data-theme=\"light\"] .v09-rr-field{color:#5b6270}",
      "html[data-theme=\"light\"] .v09-rr-status.is-ok{color:#1d6f46}",
      "html[data-theme=\"light\"] .v09-rr-status.is-warn{color:#9a5b0c}"
    ].join("\n");
    var style = document.createElement("style");
    style.id = STYLE_ID;
    style.textContent = css;
    document.head.appendChild(style);
  }

  function captureDraftFrom(host, selectors) {
    if (!host) return;
    selectors.forEach(function (name) {
      var el = host.querySelector('[data-rr-field="' + name + '"]');
      if (el && typeof el.value === "string") state.draft[name] = el.value;
    });
  }

  /* =========================================================================
   * Card A: 现实桥梁 · 窗外同步与触点节制 (#v09RealityBridgeHost)
   * ========================================================================= */

  function ecoDataOf() {
    var doc = state.ecoDoc;
    if (!doc) return {};
    return (doc.data && typeof doc.data === "object") ? doc.data : doc;
  }

  function renderRealityBridge() {
    injectStyle();
    var host = $(HOST_REALITY);
    if (!host) return;
    captureDraftFrom(host, ["weather_city", "rss_label", "rss_url", "cal_date", "cal_time", "cal_title"]);
    var prevFold = $("v09RealityBridgeFold");
    if (prevFold) state.ecoFoldOpen = !!prevFold.open;

    var d = ecoDataOf();
    var gw = (d.reality_gateway && typeof d.reality_gateway === "object") ? d.reality_gateway : {};
    var rb = (d.reality_bridge && typeof d.reality_bridge === "object") ? d.reality_bridge : {};
    var og = (rb.outbound_gate && typeof rb.outbound_gate === "object") ? rb.outbound_gate : {};
    var policy = (og.outbound_policy && typeof og.outbound_policy === "object") ? og.outbound_policy : {};

    var enabled = !!gw.enabled;
    var cityVal = state.draft.weather_city !== "" ? state.draft.weather_city : (gw.weather_city || "");
    var calDateVal = state.draft.cal_date || todayYmd();
    var weatherSum = (gw.weather_last_summary && typeof gw.weather_last_summary === "object") ? gw.weather_last_summary : null;
    var feeds = Array.isArray(gw.rss_feeds) ? gw.rss_feeds : [];
    var calList = Array.isArray(gw.calendar_brief) ? gw.calendar_brief : [];
    var claims = Array.isArray(rb.external_claims) ? rb.external_claims : [];

    var qStart = policy.quiet_start_hhmm || "23:30";
    var qEnd = policy.quiet_end_hhmm || "07:30";
    var dailyCap = num(policy.daily_proactive_cap, 2);
    var sentToday = num(og.daily_sent_count, num(og.outbound_sent_today, 0));
    var dis = state.ecoBusy ? " disabled" : "";

    var weatherSummaryHtml = "";
    if (weatherSum && weatherSum.weather_cn) {
      var tempLine = weatherSum.temperature_c != null ? (String(weatherSum.temperature_c) + " 度") : "";
      weatherSummaryHtml = '<div class="v09-rr-item">' +
        '<div class="v09-rr-item-main"><b>' + esc(weatherSum.city || cityVal || "已同步城市") + " · " + esc(weatherSum.weather_cn) +
        (tempLine ? "（" + esc(tempLine) + "）" : "") + "</b>" +
        '<span class="v09-rr-sub">' + esc(weatherSum.temperature_band_cn || "") +
        (weatherSum.synced_at ? " · 更新于 " + esc(String(weatherSum.synced_at).slice(0, 16).replace("T", " ")) : "") + "</span></div>" +
        (weatherSum.umbrella_needed ? '<span class="v09-rr-pill is-warn">出门建议带伞</span>' : '<span class="v09-rr-pill">无需带伞</span>') +
        "</div>";
    } else {
      weatherSummaryHtml = '<div class="v09-rr-sub">尚未拉取实时天气；可填写城市后点一下同步，同步后房间窗外和每日穿搭会跟着变化。</div>';
    }

    var feedsHtml = feeds.length
      ? '<div class="v09-rr-list">' + feeds.map(function (f) {
          var titlesTxt = Array.isArray(f.last_titles) && f.last_titles.length
            ? f.last_titles.join(" / ")
            : "尚未拉取标题";
          return '<div class="v09-rr-item">' +
            '<div class="v09-rr-item-main"><b>' + esc(f.label_cn || f.feed_id) + "</b>" +
            '<span class="v09-rr-sub">' + esc(f.url || "") + "</span>" +
            '<span class="v09-rr-sub">最近标题：' + esc(titlesTxt) + "</span></div>" +
            '<div class="v09-rr-row">' +
            '<button class="v09-rr-btn ghost sm" type="button" data-rr-act="sync_rss" data-rr-id="' + esc(f.feed_id || "") + '"' + dis + '>拉取标题</button>' +
            '<button class="v09-rr-btn ghost sm" type="button" data-rr-act="remove_rss" data-rr-id="' + esc(f.feed_id || "") + '"' + dis + '>移除</button>' +
            "</div></div>";
        }).join("") + "</div>"
      : '<div class="v09-rr-sub">暂无已保存订阅，可添加至多 3 条仅限 https:// 的公开信息源。</div>';

    var calHtml = calList.length
      ? '<div class="v09-rr-list">' + calList.map(function (c) {
          return '<div class="v09-rr-item">' +
            '<div class="v09-rr-item-main"><b>' + esc(c.date_str) + (c.time_hm ? " " + esc(c.time_hm) : "") + " · " + esc(c.title_cn) + "</b></div>" +
            '<button class="v09-rr-btn ghost sm" type="button" data-rr-act="remove_cal" data-rr-id="' + esc(c.item_id || "") + '"' + dis + '>移除</button>' +
            "</div>";
        }).join("") + "</div>"
      : "";

    var claimsSlice = claims.slice(-5).reverse();
    var claimsHtml = claimsSlice.length
      ? '<div class="v09-rr-list">' + claimsSlice.map(function (cl) {
          return '<div class="v09-rr-item"><div class="v09-rr-item-main">' +
            '<b>' + esc(cl.category || "外部见闻") + "</b>" +
            '<span class="v09-rr-sub">' + esc(cl.summary || cl.quoted_summary || "") + "</span>" +
            "</div></div>";
        }).join("") + "</div>"
      : '<div class="v09-rr-sub">最近暂无外部见闻卡片；所有外接内容都会经过安全过滤后再让 TA 看到。</div>';

    host.innerHTML = '<details class="v09-rr-fold" id="v09RealityBridgeFold"' + (state.ecoFoldOpen ? " open" : "") + ">" +
      "<summary><span>现实桥梁 · 窗外同步与触点节制</span>" +
      '<span class="v09-rr-pill' + (enabled ? " is-on" : "") + '">' + (enabled ? "已开启外接同步" : "默认关闭 · 纯离线") + "</span></summary>" +
      '<div class="v09-rr-body">' +

      '<div class="v09-rr-sec">' +
        '<div class="v09-rr-sec-title"><span>联网开关与隐私边界</span><span class="v09-rr-sub">绝不上传任何密钥、聊天或私密记录</span></div>' +
        '<div class="v09-rr-row">' +
          '<button class="v09-rr-btn' + (enabled ? " ghost" : "") + '" type="button" data-rr-act="toggle_gw"' + dis + ">" +
          (enabled ? "暂停现实同步" : "开启现实同步") + "</button>" +
          '<button class="v09-rr-btn ghost sm" type="button" data-rr-act="refresh_eco"' + dis + ">刷新状态</button>" +
        "</div>" +
      "</div>" +

      '<div class="v09-rr-sec">' +
        '<div class="v09-rr-sec-title"><span>城市实况天气同步</span></div>' +
        '<div class="v09-rr-row">' +
          '<input class="v09-rr-grow" type="text" maxlength="40" data-rr-field="weather_city" placeholder="城市名，如青岛、北京" value="' + esc(cityVal) + '">' +
          '<button class="v09-rr-btn" type="button" data-rr-act="sync_weather"' + dis + ">同步实况天气</button>" +
        "</div>" +
        weatherSummaryHtml +
      "</div>" +

      '<div class="v09-rr-sec">' +
        '<div class="v09-rr-sec-title"><span>外部订阅源（最多 3 个公开 https://）</span></div>' +
        feedsHtml +
        '<div class="v09-rr-row">' +
          '<input type="text" maxlength="32" data-rr-field="rss_label" placeholder="名称，如科技晨报" style="width:130px" value="' + esc(state.draft.rss_label) + '">' +
          '<input class="v09-rr-grow" type="url" maxlength="512" data-rr-field="rss_url" placeholder="https://example.com/feed.xml" value="' + esc(state.draft.rss_url) + '">' +
          '<button class="v09-rr-btn ghost" type="button" data-rr-act="add_rss"' + dis + ">添加并保存</button>" +
        "</div>" +
      "</div>" +

      '<div class="v09-rr-sec">' +
        '<div class="v09-rr-sec-title"><span>近期日历简报（最多 5 条）</span></div>' +
        calHtml +
        '<div class="v09-rr-row">' +
          '<input type="date" data-rr-field="cal_date" value="' + esc(calDateVal) + '" aria-label="安排日期">' +
          '<input type="time" data-rr-field="cal_time" value="' + esc(state.draft.cal_time) + '" aria-label="安排时间">' +
          '<input class="v09-rr-grow" type="text" maxlength="48" data-rr-field="cal_title" placeholder="简短日程，如周四下午去美术馆" value="' + esc(state.draft.cal_title) + '">' +
          '<button class="v09-rr-btn ghost" type="button" data-rr-act="add_cal"' + dis + ">记下近期安排</button>" +
        "</div>" +
      "</div>" +

      '<div class="v09-rr-sec">' +
        '<div class="v09-rr-sec-title"><span>反骚扰外发节制</span></div>' +
        '<div class="v09-rr-row">' +
          '<span class="v09-rr-pill">安静免打扰 ' + esc(qStart) + " - " + esc(qEnd) + "</span>" +
          '<span class="v09-rr-pill">今日主动配额 ' + esc(String(sentToday)) + "/" + esc(String(dailyCap)) + "</span>" +
        "</div>" +
      "</div>" +

      '<div class="v09-rr-sec">' +
        '<div class="v09-rr-sec-title"><span>最近同步见闻（已安全过滤）</span></div>' +
        claimsHtml +
      "</div>" +

      '<div class="v09-rr-status' + (state.ecoStatusKind ? " is-" + esc(state.ecoStatusKind) : "") + '" id="v09RealityStatus">' +
      esc(state.ecoStatus) + "</div>" +
      "</div></details>";
  }

  async function loadEcology(force) {
    if (state.ecoBusy) return;
    if (!force && state.ecoDoc && Date.now() - state.ecoAt < TTL_MS) return;
    state.ecoBusy = true;
    renderRealityBridge();
    try {
      var res = await apiGet(API_ECO);
      if (res) {
        state.ecoDoc = res;
        state.ecoAt = Date.now();
      }
    } catch (e) {
      state.ecoStatus = "暂时没有连上现实桥梁服务";
      state.ecoStatusKind = "warn";
    } finally {
      state.ecoBusy = false;
      renderRealityBridge();
    }
  }

  async function submitEcology(payload, okMsg, onDone) {
    if (state.ecoBusy) return;
    state.ecoBusy = true;
    renderRealityBridge();
    try {
      var res = await apiPost(API_ECO, payload);
      if (res && res.ok) {
        state.ecoDoc = res;
        state.ecoAt = Date.now();
        state.ecoStatus = okMsg;
        state.ecoStatusKind = "ok";
        toast(okMsg, "ok");
        if (typeof onDone === "function") onDone(res);
      } else {
        var msg = (res && (res.reason || res.reason_code)) || "没有保存成功，请稍后再试";
        state.ecoStatus = msg;
        state.ecoStatusKind = "warn";
        toast(msg, "warn");
      }
    } catch (err) {
      var eMsg = (err && err.message) || "网络请求失败";
      state.ecoStatus = eMsg;
      state.ecoStatusKind = "warn";
      toast(eMsg, "warn");
    } finally {
      state.ecoBusy = false;
      renderRealityBridge();
    }
  }

  /* =========================================================================
   * Card B: 亲密场景呈现模型路由 · 36B-5 (#v09RenderRouteHost)
   * ========================================================================= */

  function adultDataOf() {
    var doc = state.adultDoc;
    if (!doc) return {};
    return (doc.data && typeof doc.data === "object") ? doc.data : doc;
  }

  function statusPillClass(st) {
    var up = String(st || "").toUpperCase();
    if (up === "ACTIVE") return " is-on";
    if (up === "DEGRADED") return " is-warn";
    if (up === "SUSPENDED") return " is-bad";
    return "";
  }

  function routeCardHtml(label, routeObj) {
    if (!routeObj) {
      return '<div class="v09-rr-subcard"><div class="v09-rr-sec-title"><span>' + esc(label) + "</span>" +
        '<span class="v09-rr-pill">未设置</span></div>' +
        '<div class="v09-rr-sub">可在下方登记并运行一次探针</div></div>';
    }
    var st = String(routeObj.status || "ACTIVE").toUpperCase();
    var tier = String(routeObj.derived_max_tier || routeObj.declared_max_tier || "FADE_OUT").toUpperCase();
    var basis = String(routeObj.policy_basis || "none");
    return '<div class="v09-rr-subcard">' +
      '<div class="v09-rr-sec-title"><span>' + esc(label) + " · " + esc(routeObj.route_id || "") + "</span>" +
      '<span class="v09-rr-pill' + statusPillClass(st) + '">' + esc(STATUS_LABELS[st] || st) + "</span></div>" +
      '<div style="font-size:12.5px"><b>' + esc(routeObj.model || "跟随当前主对话模型") + "</b>" +
      (routeObj.provider ? ' <span class="v09-rr-sub">(' + esc(routeObj.provider) + ")</span>" : "") + "</div>" +
      '<div class="v09-rr-sub">推导最高尺度：' + esc(TIER_LABELS[tier] || tier) + "</div>" +
      '<div class="v09-rr-sub">政策依据：' + esc(BASIS_LABELS[basis] || basis) + "</div>" +
      "</div>";
  }

  function renderRenderRoutes() {
    injectStyle();
    var host = $(HOST_ROUTE);
    if (!host) return;
    captureDraftFrom(host, ["route_id", "route_role", "provider", "model", "policy_basis", "max_tier", "policy_doc_ref"]);

    var d = adultDataOf();
    var pr = (d.presentation_router && typeof d.presentation_router === "object") ? d.presentation_router : {};
    var primary = pr.active_render_route || null;
    var backup = pr.backup_render_route || null;
    var routesMap = (pr.routes && typeof pr.routes === "object") ? pr.routes : {};
    var routeKeys = Object.keys(routesMap);
    var refWin = num(pr.refusal_window, 0);
    var ratePct = Math.round(num(pr.recent_refusal_rate, 0) * 100);
    var effTier = String(pr.effective_tier || "FADE_OUT").toUpperCase();
    var dis = state.adultBusy ? " disabled" : "";

    var listHtml = routeKeys.length
      ? '<div class="v09-rr-list">' + routeKeys.map(function (rk) {
          var r = routesMap[rk] || {};
          var roleTxt = r.route_role === "backup" ? "备用路由" : "主路由";
          var st = String(r.status || "ACTIVE").toUpperCase();
          var dTier = String(r.derived_max_tier || r.max_tier || "FADE_OUT").toUpperCase();
          return '<div class="v09-rr-item">' +
            '<div class="v09-rr-item-main">' +
            '<div><b>' + esc(rk) + "</b> <span class=\"v09-rr-pill\">" + esc(roleTxt) + "</span> " +
            '<span class="v09-rr-pill' + statusPillClass(st) + '">' + esc(STATUS_LABELS[st] || st) + "</span></div>" +
            '<span class="v09-rr-sub">模型：' + esc(r.model || "主模型") + " · 推导尺度：" + esc(TIER_LABELS[dTier] || dTier) +
            (r.probe_at ? " · 探针：" + esc(String(r.probe_at).slice(0, 16).replace("T", " ")) : "") + "</span></div>" +
            '<div class="v09-rr-row">' +
            '<button class="v09-rr-btn ghost sm" type="button" data-rr-act="probe_route" data-rr-id="' + esc(rk) + '"' + dis + ">运行探针</button>" +
            '<button class="v09-rr-btn ghost sm" type="button" data-rr-act="remove_route" data-rr-id="' + esc(rk) + '"' + dis + ">移除</button>" +
            "</div></div>";
        }).join("") + "</div>"
      : '<div class="v09-rr-sub">还没有登记过呈递模型路由。</div>';

    host.innerHTML = '<div class="panel" id="v09RenderRoutePanel">' +
      '<div class="card-hd"><div>' +
        '<h3 class="card-title">亲密场景呈现模型路由</h3>' +
        '<div class="card-sub" style="margin-top:2px">仅用于选定合规且成年同意场景的写法路由，绝不存密钥、绝不发送隐私记忆。</div>' +
      '</div><span class="tag">' + esc(TIER_LABELS[effTier] || effTier) + "</span></div>" +

      '<div class="v09-rr-row" style="margin-top:6px">' +
        '<span class="v09-rr-pill">当前生效：' + esc(TIER_LABELS[effTier] || effTier) + "</span>" +
        '<span class="v09-rr-pill">近期拒答 ' + esc(String(refWin)) + " 次（" + esc(String(ratePct)) + "%）</span>" +
        '<button class="v09-rr-btn ghost sm" type="button" data-rr-act="refresh_routes"' + dis + ">刷新路由状态</button>" +
      "</div>" +

      '<div class="v09-rr-card-grid">' +
        routeCardHtml("主呈现路由", primary) +
        routeCardHtml("同档备用路由", backup) +
      "</div>" +

      '<div class="v09-rr-sec"><div class="v09-rr-sec-title"><span>已登记路由</span></div>' + listHtml + "</div>" +

      '<div class="v09-rr-sec"><div class="v09-rr-sec-title"><span>新增或更新模型路由</span></div>' +
      '<div class="v09-rr-form-grid">' +
        '<label class="v09-rr-field">路由代号<input type="text" maxlength="48" data-rr-field="route_id" placeholder="如 route_primary" value="' + esc(state.draft.route_id) + '"></label>' +
        '<label class="v09-rr-field">角色<select data-rr-field="route_role">' +
          '<option value="primary"' + (state.draft.route_role === "primary" ? " selected" : "") + ">主路由（primary）</option>" +
          '<option value="backup"' + (state.draft.route_role === "backup" ? " selected" : "") + ">备用路由（backup）</option>" +
        "</select></label>" +
        '<label class="v09-rr-field">供应方说明<input type="text" maxlength="64" data-rr-field="provider" placeholder="如 self_hosted 或 workbuddy" value="' + esc(state.draft.provider) + '"></label>' +
        '<label class="v09-rr-field">模型标识<input type="text" maxlength="120" data-rr-field="model" placeholder="模型名，如 workbuddy-wg/cn:deepseek-v4.1-flash" value="' + esc(state.draft.model) + '"></label>' +
        '<label class="v09-rr-field">政策依据<select data-rr-field="policy_basis">' +
          '<option value="none"' + (state.draft.policy_basis === "none" ? " selected" : "") + ">未确认政策（封顶淡出）</option>" +
          '<option value="deployer_attested"' + (state.draft.policy_basis === "deployer_attested" ? " selected" : "") + ">部署者已核对政策（deployer_attested）</option>" +
          '<option value="self_hosted"' + (state.draft.policy_basis === "self_hosted" ? " selected" : "") + ">自部署模型（self_hosted）</option>" +
        "</select></label>" +
        '<label class="v09-rr-field">声明最高尺度<select data-rr-field="max_tier">' +
          '<option value="FADE_OUT"' + (state.draft.max_tier === "FADE_OUT" ? " selected" : "") + ">淡出（FADE_OUT）</option>" +
          '<option value="SUGGESTIVE"' + (state.draft.max_tier === "SUGGESTIVE" ? " selected" : "") + ">含蓄（SUGGESTIVE）</option>" +
          '<option value="EXPLICIT"' + (state.draft.max_tier === "EXPLICIT" ? " selected" : "") + ">直接（EXPLICIT）</option>" +
        "</select></label>" +
        '<label class="v09-rr-field" style="grid-column:1 / -1">政策出处 / 自部署备注（仅存说明文本，不存密钥）<input type="text" maxlength="180" data-rr-field="policy_doc_ref" placeholder="如 https://provider.example/terms 或 本机 Ollama 自部署" value="' + esc(state.draft.policy_doc_ref) + '"></label>' +
      "</div>" +
      '<div class="v09-rr-row" style="margin-top:6px">' +
        '<button class="v09-rr-btn" type="button" data-rr-act="save_route"' + dis + ">保存路由</button>" +
      "</div>" +
      '<div class="v09-rr-sub" style="margin-top:4px">写法只决定怎么写，不改变 TA 愿不愿意，也不能用付费或礼物改变。</div>' +
      '<div class="v09-rr-status' + (state.adultStatusKind ? " is-" + esc(state.adultStatusKind) : "") + '" id="v09RouteStatus">' +
      esc(state.adultStatus) + "</div>" +
      "</div></div>";
  }

  async function loadAdultRoutes(force) {
    if (state.adultBusy) return;
    if (!force && state.adultDoc && Date.now() - state.adultAt < TTL_MS) return;
    state.adultBusy = true;
    renderRenderRoutes();
    try {
      var res = await apiGet(API_ADULT);
      if (res) {
        state.adultDoc = res;
        state.adultAt = Date.now();
      }
    } catch (e) {
      state.adultStatus = "暂时没有读取到模型路由状态";
      state.adultStatusKind = "warn";
    } finally {
      state.adultBusy = false;
      renderRenderRoutes();
    }
  }

  async function submitAdultRoute(payload, okMsg, clearDraft) {
    if (state.adultBusy) return;
    state.adultBusy = true;
    renderRenderRoutes();
    try {
      var res = await apiPost(API_ADULT, payload);
      if (res && res.ok) {
        state.adultDoc = res;
        state.adultAt = Date.now();
        state.adultStatus = okMsg;
        state.adultStatusKind = "ok";
        if (clearDraft) {
          state.draft.route_id = "";
          state.draft.model = "";
          state.draft.provider = "";
          state.draft.policy_doc_ref = "";
        }
        toast(okMsg, "ok");
      } else {
        var msg = (res && (res.reason || res.reason_code)) || "路由操作没有通过，请检查输入";
        state.adultStatus = msg;
        state.adultStatusKind = "warn";
        toast(msg, "warn");
      }
    } catch (err) {
      var eMsg = (err && err.message) || "提交失败";
      state.adultStatus = eMsg;
      state.adultStatusKind = "warn";
      toast(eMsg, "warn");
    } finally {
      state.adultBusy = false;
      renderRenderRoutes();
    }
  }

  /* =========================================================================
   * 事件绑定与延迟按需加载
   * ========================================================================= */

  function bindHostEvents() {
    var rHost = $(HOST_REALITY);
    if (rHost && !rHost.__rrBound) {
      rHost.__rrBound = true;
      rHost.addEventListener("input", function (ev) {
        var f = ev.target && ev.target.getAttribute && ev.target.getAttribute("data-rr-field");
        if (f) state.draft[f] = ev.target.value;
      });
      rHost.addEventListener("toggle", function (ev) {
        if (ev.target && ev.target.id === "v09RealityBridgeFold") {
          state.ecoFoldOpen = !!ev.target.open;
          if (state.ecoFoldOpen && !state.ecoDoc) loadEcology(true);
        }
      }, true);
      rHost.addEventListener("click", function (ev) {
        var btn = ev.target && ev.target.closest ? ev.target.closest("[data-rr-act]") : null;
        if (!btn) return;
        captureDraftFrom(rHost, ["weather_city", "rss_label", "rss_url", "cal_date", "cal_time", "cal_title"]);
        var act = btn.getAttribute("data-rr-act");
        var d = ecoDataOf();
        var gw = (d.reality_gateway && typeof d.reality_gateway === "object") ? d.reality_gateway : {};

        if (act === "refresh_eco") { loadEcology(true); return; }
        if (act === "toggle_gw") {
          var nextOn = !gw.enabled;
          submitEcology({ op: "configure_reality_gateway", enabled: nextOn }, nextOn ? "已经开启现实同步" : "已经切回纯离线模式");
          return;
        }
        if (act === "sync_weather") {
          var city = (state.draft.weather_city || gw.weather_city || "").trim();
          if (!city) {
            state.ecoStatus = "先写一个城市名字再同步天气";
            state.ecoStatusKind = "warn";
            renderRealityBridge();
            return;
          }
          submitEcology({ op: "sync_live_weather", weather_city: city, allow_once: true }, "实况天气已经同步", function () {
            try { global.dispatchEvent(new CustomEvent("nyairo:reality-weather-synced", { detail: { city: city } })); } catch (e) {}
            if (typeof global.__nyairoDailyLivingRefresh === "function") global.__nyairoDailyLivingRefresh();
          });
          return;
        }
        if (act === "add_rss") {
          var u = (state.draft.rss_url || "").trim();
          var lbl = (state.draft.rss_label || "").trim();
          if (!/^https:\/\//i.test(u)) {
            state.ecoStatus = "仅支持 https:// 开头的公开订阅地址";
            state.ecoStatusKind = "warn";
            renderRealityBridge();
            return;
          }
          var feeds = Array.isArray(gw.rss_feeds) ? gw.rss_feeds.slice() : [];
          if (feeds.length >= 3) {
            state.ecoStatus = "最多保存 3 个订阅源";
            state.ecoStatusKind = "warn";
            renderRealityBridge();
            return;
          }
          feeds.push({ url: u, label_cn: lbl || "公开订阅" });
          submitEcology({ op: "configure_reality_gateway", rss_feeds: feeds }, "订阅源已经保存", function () {
            state.draft.rss_label = "";
            state.draft.rss_url = "";
          });
          return;
        }
        if (act === "sync_rss") {
          var fid = btn.getAttribute("data-rr-id") || "";
          if (fid) submitEcology({ op: "sync_rss_feed", feed_id: fid, force: true, allow_once: true }, "已经拉取最新标题");
          return;
        }
        if (act === "remove_rss") {
          var rfid = btn.getAttribute("data-rr-id") || "";
          var remain = (Array.isArray(gw.rss_feeds) ? gw.rss_feeds : []).filter(function (f) { return f && f.feed_id !== rfid; });
          submitEcology({ op: "configure_reality_gateway", rss_feeds: remain }, "订阅源已经移除");
          return;
        }
        if (act === "add_cal") {
          var ds = (state.draft.cal_date || todayYmd()).trim();
          var hm = (state.draft.cal_time || "").trim();
          var tt = (state.draft.cal_title || "").trim();
          if (!tt) {
            state.ecoStatus = "写一句简短日程再保存";
            state.ecoStatusKind = "warn";
            renderRealityBridge();
            return;
          }
          var items = Array.isArray(gw.calendar_brief) ? gw.calendar_brief.slice() : [];
          if (items.length >= 5) {
            state.ecoStatus = "日历简报最多保留 5 条，可先移除旧条目";
            state.ecoStatusKind = "warn";
            renderRealityBridge();
            return;
          }
          var entry = { date_str: ds, title_cn: tt };
          if (hm) entry.time_hm = hm;
          items.push(entry);
          submitEcology({ op: "push_calendar_brief", items: items }, "近期安排已经同步", function () {
            state.draft.cal_title = "";
            state.draft.cal_time = "";
          });
          return;
        }
        if (act === "remove_cal") {
          var rcid = btn.getAttribute("data-rr-id") || "";
          var nextCal = (Array.isArray(gw.calendar_brief) ? gw.calendar_brief : []).filter(function (c) { return c && c.item_id !== rcid; });
          submitEcology({ op: "push_calendar_brief", items: nextCal }, "日程提醒已经移除");
        }
      });
    }

    var routeHost = $(HOST_ROUTE);
    if (routeHost && !routeHost.__rrBound) {
      routeHost.__rrBound = true;
      routeHost.addEventListener("input", function (ev) {
        var f = ev.target && ev.target.getAttribute && ev.target.getAttribute("data-rr-field");
        if (f) state.draft[f] = ev.target.value;
      });
      routeHost.addEventListener("change", function (ev) {
        var f = ev.target && ev.target.getAttribute && ev.target.getAttribute("data-rr-field");
        if (f) state.draft[f] = ev.target.value;
      });
      routeHost.addEventListener("click", function (ev) {
        var btn = ev.target && ev.target.closest ? ev.target.closest("[data-rr-act]") : null;
        if (!btn) return;
        captureDraftFrom(routeHost, ["route_id", "route_role", "provider", "model", "policy_basis", "max_tier", "policy_doc_ref"]);
        var act = btn.getAttribute("data-rr-act");

        if (act === "refresh_routes") { loadAdultRoutes(true); return; }
        if (act === "save_route") {
          var rid = (state.draft.route_id || "").trim();
          if (!rid || !/^[A-Za-z0-9._:-]+$/.test(rid)) {
            state.adultStatus = "路由代号请用英文、数字或下划线（如 route_primary）";
            state.adultStatusKind = "warn";
            renderRenderRoutes();
            return;
          }
          var role = state.draft.route_role || "primary";
          var basis = state.draft.policy_basis || "none";
          var tier = state.draft.max_tier || "FADE_OUT";
          var body = {
            op: "register_render_route",
            route_id: rid,
            route_role: role,
            max_tier: tier,
            declared_max_tier: tier,
            adult_content_allowed: basis !== "none",
            policy_basis: basis,
            set_default: role === "primary",
            set_backup: role === "backup"
          };
          if (state.draft.provider.trim()) body.provider = state.draft.provider.trim();
          if (state.draft.model.trim()) body.model = state.draft.model.trim();
          if (state.draft.policy_doc_ref.trim()) body.policy_doc_ref = state.draft.policy_doc_ref.trim();
          submitAdultRoute(body, "路由设置已经保存", true);
          return;
        }
        if (act === "probe_route") {
          var prid = btn.getAttribute("data-rr-id") || "";
          if (prid) submitAdultRoute({ op: "probe_render_route", route_id: prid }, "已完成路由能力探针校验", false);
          return;
        }
        if (act === "remove_route") {
          var rrid = btn.getAttribute("data-rr-id") || "";
          if (rrid) submitAdultRoute({ op: "remove_render_route", route_id: rrid }, "已经移除该模型路由", false);
        }
      });
    }
  }

  function observeVisibility() {
    var rHost = $(HOST_REALITY);
    var routeHost = $(HOST_ROUTE);
    if (typeof IntersectionObserver === "function") {
      var io = new IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          if (!entry.isIntersecting) return;
          if (entry.target.id === HOST_REALITY) loadEcology(false);
          else if (entry.target.id === HOST_ROUTE) loadAdultRoutes(false);
        });
      }, { threshold: 0.05 });
      if (rHost) io.observe(rHost);
      if (routeHost) io.observe(routeHost);
    }
    document.addEventListener("click", function () {
      setTimeout(function () {
        if (isVisible($(HOST_ROUTE)) && !state.adultDoc) loadAdultRoutes(false);
      }, 90);
    }, true);
  }

  function init() {
    renderRealityBridge();
    renderRenderRoutes();
    bindHostEvents();
    observeVisibility();
    global.__nyairoRealityRoutingRefresh = function () {
      loadEcology(true);
      loadAdultRoutes(true);
    };
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})(window);
