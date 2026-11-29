/* v09-daily-living.js — NyAiro v0.3 开放式日常起居、不限职业作息与可选自主调度
 * 纯 UTF-8 LF、零表情符号、零硬编码性别/人称/角色名。
 * 数据经伴侣零凭据网关 /api/v09/daily-living 读写；所有写动作都只做温和陪伴，
 * 绝不预设单一身份模板，也不替 TA 决定何时吃饭、睡觉、忙碌或结束手头的事。
 */
(function (global) {
  "use strict";

  if (global.__nyairoDailyLivingBooted) return;
  global.__nyairoDailyLivingBooted = true;

  var API = "/api/v09/daily-living";
  var HOST_ID = "v09DailyLivingStageHost";
  var STYLE_ID = "v09DailyLivingStyle";
  var REFRESH_MS = 30000;
  var WEEKDAYS = ["周一", "周二", "周三", "周四", "周五", "周六", "周日"];
  // 全部为素食 / 蛋奶友好，给桌边留一点不冒犯任何饮食习惯的暖意。
  var MEAL_PRESETS = ["热奶茶", "红豆包", "番茄鸡蛋面", "桂花红豆汤", "烤红薯", "草莓酸奶碗"];

  // 开放式常见安排快填：覆盖通勤上班、居家专注、跨午夜夜班与轻松出门，不绑定特定职业。
  var BLOCK_PRESETS = [
    { title: "上班办公", primitive: "engaged_away", place: "公司工位", start: "09:30", end: "18:00" },
    { title: "在家专心忙活", primitive: "focused_home", place: "书桌", start: "14:00", end: "16:30" },
    { title: "夜班值守", primitive: "engaged_away", place: "港湾便利店", start: "21:00", end: "06:00" },
    { title: "出门逛街散步", primitive: "casual_away", place: "老街公园", start: "15:00", end: "16:30" }
  ];

  var PRIMITIVE_LABELS = {
    engaged_away: "外出忙碌",
    casual_away: "出门轻出行",
    focused_home: "在家专注",
    napping: "在家小憩",
    free_home: "自在留白"
  };

  var ACTIVITY_META = {
    engaged_away: { headline: "正在外面忙自己的事", location: "外面", tone: "accent" },
    casual_away: { headline: "出门轻轻松松逛一圈", location: "外面", tone: "neutral" },
    focused_home: { headline: "正在屋里专心忙活", location: "书桌", tone: "accent" },
    free_home: { headline: "自由生活中", location: "屋里", tone: "neutral" },
    in_class: { headline: "正在上课", location: "教学楼教室", tone: "accent" },
    eating: { headline: "正在吃饭", location: "餐桌", tone: "warm" },
    studying: { headline: "正在书桌自习", location: "书桌", tone: "accent" },
    sleeping: { headline: "正在睡觉 · 安静休息中", location: "卧室床边", tone: "calm" },
    afternoon_nap: { headline: "小憩休息中 · 轻手轻脚", location: "卧室床边", tone: "calm" },
    morning_wash: { headline: "正在洗漱", location: "玄关洗漱台", tone: "neutral" },
    evening_wash: { headline: "睡前洗漱", location: "玄关洗漱台", tone: "neutral" },
    free: { headline: "自由生活中", location: "屋里", tone: "neutral" },
    cooking_prep: { headline: "正在准备餐食", location: "厨房", tone: "warm" },
    evening_shower: { headline: "正在洗热水澡", location: "洗手间", tone: "calm" },
    library_study: { headline: "正在图书馆自习", location: "图书馆三楼", tone: "accent" },
    club_activity: { headline: "正在社团活动", location: "画室社团工坊", tone: "accent" },
    errand_outing: { headline: "出门跑腿采购", location: "街角便利店与书街", tone: "neutral" }
  };

  // AWAY_KINDS 标记需要「出门在外」角标的活动：不在屋里，但仍要显示自己在做什么。
  var AWAY_KINDS = {
    engaged_away: 1,
    casual_away: 1,
    in_class: 1,
    library_study: 1,
    club_activity: 1,
    errand_outing: 1
  };

  // 离线尚未接到服务端数据时展示的中性生理基线，不含任何职业或课表臆测。
  var DEFAULT_SLOTS = [
    { slot_id: "morning_wash", label_cn: "晨间洗漱", start_hhmm: "07:30", end_hhmm: "07:55", kind: "morning_wash" },
    { slot_id: "breakfast", label_cn: "早饭", start_hhmm: "07:55", end_hhmm: "08:20", kind: "eating" },
    { slot_id: "lunch", label_cn: "午饭", start_hhmm: "12:00", end_hhmm: "12:40", kind: "eating" },
    { slot_id: "prep_dinner", label_cn: "准备餐食", start_hhmm: "17:50", end_hhmm: "18:10", kind: "cooking_prep" },
    { slot_id: "dinner", label_cn: "晚饭", start_hhmm: "18:10", end_hhmm: "18:50", kind: "eating" },
    { slot_id: "evening_shower", label_cn: "洗热水澡", start_hhmm: "22:00", end_hhmm: "22:30", kind: "evening_shower" },
    { slot_id: "evening_wash", label_cn: "睡前洗漱", start_hhmm: "22:30", end_hhmm: "23:15", kind: "evening_wash" },
    { slot_id: "sleep", label_cn: "睡觉", start_hhmm: "23:15", end_hhmm: "07:30", kind: "sleeping" }
  ];

  var state = {
    doc: null,
    offline: false,
    hasServerDoc: false,
    loadedAt: 0,
    loading: false,
    inFlight: false,
    weekday: "",
    weekdayUserPicked: false,
    preset: MEAL_PRESETS[0],
    draft: {},
    status: "",
    statusKind: "",
    sig: "",
    masterOpen: false,
    foldOpen: false,
    journalOpen: false,
    busy: "",
    selectedSlotIdx: -1,
    dayKey: "",
    reqSeq: 0,
    renderPending: false
  };

  var refreshTimer = 0;

  /* ---------- 基础工具 ---------- */

  function $(id) {
    if (typeof document === "undefined" || typeof document.getElementById !== "function") return null;
    return document.getElementById(id);
  }

  function safeEsc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function hasCN(s) {
    return /[一-龥]/.test(String(s || ""));
  }

  function str(v) {
    return typeof v === "string" ? v.trim() : "";
  }

  function firstStr(obj, keys) {
    if (!obj || typeof obj !== "object") return "";
    for (var i = 0; i < keys.length; i++) {
      var v = obj[keys[i]];
      if (typeof v === "string" && v.trim()) return v.trim();
    }
    return "";
  }

  function num(v, fallback) {
    var n = Number(v);
    if (!isFinite(n)) return fallback;
    return n;
  }

  function clamp(n, lo, hi) {
    if (!isFinite(n)) return lo;
    if (n < lo) return lo;
    if (n > hi) return hi;
    return n;
  }

  function pctText(n) {
    return Math.round(clamp(num(n, 0), 0, 100)) + "%";
  }

  function clockMinutes(raw) {
    var m = /^(\d{1,2}):(\d{2})$/.exec(str(raw));
    if (!m) return -1;
    var h = parseInt(m[1], 10);
    var mm = parseInt(m[2], 10);
    if (h < 0 || h > 23 || mm < 0 || mm > 59) return -1;
    return h * 60 + mm;
  }

  function nowMinutes() {
    var d = new Date();
    return d.getHours() * 60 + d.getMinutes();
  }

  // serverNowMinutes 以服务端下发的本地时钟为锚点，叠加页面载入后流过的整分钟数，
  // 让进度条与「还剩多久」跟随后端作息，而不是浏览器所在时区的墙上时钟。
  function serverNowMinutes(doc) {
    var raw = str(doc && (doc.local_hhmm || doc.clock_hm));
    var base = -1;
    if (raw) {
      var head = /^(\d{1,2}):(\d{2})/.exec(raw);
      if (head) base = clockMinutes(head[1] + ":" + head[2]);
    }
    if (base < 0) return nowMinutes();
    var elapsed = 0;
    if (state.loadedAt > 0) {
      elapsed = Math.floor((Date.now() - state.loadedAt) / 60000);
      if (!isFinite(elapsed) || elapsed < 0) elapsed = 0;
    }
    return ((base + elapsed) % 1440 + 1440) % 1440;
  }

  function minutesToClock(min) {
    var v = ((Math.round(min) % 1440) + 1440) % 1440;
    var h = Math.floor(v / 60);
    var m = v % 60;
    return (h < 10 ? "0" : "") + h + ":" + (m < 10 ? "0" : "") + m;
  }

  function weekdayOfNow() {
    var idx = new Date().getDay();
    return WEEKDAYS[(idx + 6) % 7];
  }

  function toast(msg, kind) {
    if (typeof global.showToast === "function") {
      try { global.showToast(msg, kind || ""); } catch (e) {}
    }
  }

  function readCSRFToken() {
    if (typeof document !== "undefined" && document.querySelector) {
      var meta = document.querySelector('meta[name="nyairo-csrf"]');
      if (meta) {
        var tok = String(meta.getAttribute("content") || "").trim();
        if (tok) return tok;
      }
    }
    if (global.__nyairoCSRF) return String(global.__nyairoCSRF).trim();
    return "";
  }

  async function apiGet() {
    try {
      var resp = await global.fetch(API, {
        credentials: "same-origin",
        headers: { Accept: "application/json" }
      });
      var doc = await resp.json().catch(function () { return null; });
      if (doc && typeof doc === "object") {
        if (!resp.ok && doc.ok !== false) doc.ok = false;
        doc._httpStatus = resp.status;
        return doc;
      }
      return { ok: false, unavailable: resp.status >= 500, reason_code: "HTTP_" + resp.status };
    } catch (e) {
      return { ok: false, unavailable: true, reason_code: "DAILY_LIVING_UNAVAILABLE" };
    }
  }

  async function apiPost(payload) {
    var headers = { "Content-Type": "application/json", Accept: "application/json" };
    var csrf = readCSRFToken();
    if (csrf) headers["X-Nyairo-CSRF"] = csrf;
    try {
      var resp = await global.fetch(API, {
        method: "POST",
        credentials: "same-origin",
        headers: headers,
        body: JSON.stringify(payload || {})
      });
      var doc = await resp.json().catch(function () { return null; });
      if (doc && typeof doc === "object") {
        if (!resp.ok && doc.ok !== false) doc.ok = false;
        doc._httpStatus = resp.status;
        return doc;
      }
      return { ok: false, _httpStatus: resp.status, reason_code: "HTTP_" + resp.status };
    } catch (e) {
      return { ok: false, unavailable: true, reason_code: "DAILY_LIVING_UNAVAILABLE" };
    }
  }

  function isCalmLlmFallbackResponse(doc, action) {
    var code = String((doc && (doc.reason_code || doc.reason)) || "").toUpperCase();
    var status = num(doc && doc._httpStatus, 0);
    var isLlmAct = action === "llm_plan_today" || action === "llm_replan_now";
    if (status === 503 || status === 429) return true;
    if (code === "LLM_UNCONFIGURED" || code === "LLM_DAILY_CAP_REACHED" || code === "LLM_COOLDOWN_ACTIVE" ||
        code === "REQUEST_BUDGET_DAILY_TOKEN_BUDGET" || code === "BUDGET_EXCEEDED") {
      return true;
    }
    if (isLlmAct && (code.indexOf("BUDGET") >= 0 || code.indexOf("LIMIT") >= 0 || code.indexOf("COOLDOWN") >= 0)) {
      return true;
    }
    return false;
  }

  function reasonText(doc, action) {
    var code = String((doc && (doc.reason_code || doc.reason)) || "").toUpperCase();
    var status = num(doc && doc._httpStatus, 0);
    var isLlmAct = action === "llm_plan_today" || action === "llm_replan_now";
    if (doc && doc.unavailable) return "今日起居还在同步，等日常后台醒来再看。";
    if (code === "FORBIDDEN_PARTNER_ACTION") return "这件事只由 TA 自己决定，我们安静等一会儿就好。";
    if (code === "FORBIDDEN_CSRF" || code === "FORBIDDEN_ORIGIN") return "这次请求没有通过本机校验，刷新页面再试一次。";
    if (code === "LLM_UNCONFIGURED") return "尚未配置外接模型，眼下继续按本地规律轻兜底自然生活；想启用可点「前往模型设置」。";
    if (code === "LLM_DAILY_CAP_REACHED") return "今天已经调整过几次生活节奏，剩下的时间顺着本地规律慢慢过吧。";
    if (code === "LLM_COOLDOWN_ACTIVE") return "刚刚才理过一次安排，先顺着当前节奏待一会儿吧。";
    if (code === "REQUEST_BUDGET_DAILY_TOKEN_BUDGET" || code === "BUDGET_EXCEEDED") return "今日大模型请求额度已经用完，接下来按本地规律轻兜底安稳度过就好。";
    if (status === 429 && isLlmAct) return "今日自主排程次数已够用，接下来按本地规律轻兜底自然度过就好。";
    if (status === 503 && isLlmAct) return "外接模型通道暂时休息中，眼下继续按本地规律轻兜底自然推进。";
    if (code === "LLM_GENERATION_FAILED" || code === "LLM_INVALID_JSON") return "这次大模型没有顺利给出安排，先按原先节奏继续过。";
    if (code === "MISSING_REQUIRED_FIELDS" || code === "INVALID_FIELDS" || code === "INVALID_COURSES" || code === "INVALID_WEEKDAY") {
      return "内容还没填齐，检查一下再提交。";
    }
    if (code === "INVALID_BLOCKS") return "每天最多排 8 项安排，且每段时长需在 1 分钟到 16 小时之间。";
    if (code === "MISSING_ACTION") return "没有认出这次要做的事，刷新页面再试试。";
    if (code === "TIMETABLE_LIMIT") return "每天最多排 6 门课。";
    if (code === "INVALID_TIME_RANGE") return "时间范围不合法，或起床和睡觉时间选成了同一时刻。";
    if (code === "INVALID_TIME_FORMAT") return "时间格式不对，请选 HH:MM。";
    if (status === 429) return "刚刚操作稍微有点密，缓一缓再试就好。";
    if (status === 503) return "日常服务正在整理状态，眼下先按本地规律安稳显示。";
    if (hasCN(doc && (doc.detail || doc.reason))) return String(doc.detail || doc.reason);
    return "这一会儿没对上，稍后再试一次。";
  }

  /* ---------- 数据归一 ---------- */

  function activityObj(doc) {
    return (doc && doc.current_activity && typeof doc.current_activity === "object") ? doc.current_activity : null;
  }

  function docPayload(raw) {
    if (!raw || typeof raw !== "object") return {};
    if (raw.data && typeof raw.data === "object") return raw.data;
    if (raw.daily_living && typeof raw.daily_living === "object") return raw.daily_living;
    return raw;
  }

  function normalizeKind(rawKind) {
    var k = String(rawKind || "").toLowerCase().replace(/[\s-]+/g, "_");
    if (!k) return "";
    if (k === "engaged_away" || k === "casual_away" || k === "focused_home") return k;
    if (k === "free_home" || k === "free_living") return "free";
    if (k === "in_class" || k === "attending_class" || k === "class" || k === "at_campus" || k === "campus" || k === "going_to_class") return "in_class";
    if (k === "eating" || k === "meal" || k === "having_meal" || k === "breakfast" || k === "lunch" || k === "dinner") return "eating";
    if (k === "studying" || k === "study" || k === "self_study" || k === "at_desk") return "studying";
    if (k === "sleeping" || k === "sleep" || k === "in_bed" || k === "asleep") return "sleeping";
    if (k === "afternoon_nap" || k === "napping" || k === "nap" || k === "resting") return "afternoon_nap";
    if (k === "evening_wash") return "evening_wash";
    if (k === "morning_wash" || k === "washing") return "morning_wash";
    if (k === "cooking_prep" || k === "prepare_meal" || k === "cooking" || k === "meal_prep") return "cooking_prep";
    if (k === "evening_shower" || k === "shower" || k === "bathing") return "evening_shower";
    if (k === "library_study" || k === "library" || k === "at_library") return "library_study";
    if (k === "club_activity" || k === "club" || k === "club_workshop") return "club_activity";
    if (k === "errand_outing" || k === "outing" || k === "errand") return "errand_outing";
    // 后端偶尔直接回中文字样，这里补一层温和兜底，避免把真实活动塌缩成 free。
    if (/图书/.test(k)) return "library_study";
    if (/社团/.test(k)) return "club_activity";
    if (/跑腿|采购|出门买/.test(k)) return "errand_outing";
    if (/准备.*饭|做饭|下厨/.test(k)) return "cooking_prep";
    if (/洗澡|淋浴/.test(k)) return "evening_shower";
    return "free";
  }

  function isAwayNow(doc, kind) {
    var act = activityObj(doc);
    if (act && act.away_from_home === true) return true;
    if (doc && doc.away_from_home === true) return true;
    var prim = String((act && act.primitive) || "").trim();
    if (prim === "engaged_away" || prim === "casual_away") return true;
    return !!AWAY_KINDS[kind];
  }

  function kindFromSlot(slot) {
    var id = String((slot && (slot.slot_id || slot.id || slot.kind)) || "").toLowerCase();
    if (!id) return "";
    if (/library/.test(id)) return "library_study";
    if (/club|workshop/.test(id)) return "club_activity";
    if (/outing|errand/.test(id)) return "errand_outing";
    if (/cook|prepare_meal|meal_prep/.test(id)) return "cooking_prep";
    if (/shower|bath/.test(id)) return "evening_shower";
    if (/class|lecture|course/.test(id)) return "in_class";
    if (/meal|breakfast|lunch|dinner|eat/.test(id)) return "eating";
    if (/study|self_study/.test(id)) return "studying";
    if (/napl|nap/.test(id)) return "afternoon_nap";
    if (/sleep|bed/.test(id)) return "sleeping";
    if (/wash/.test(id)) return /evening|night/.test(id) ? "evening_wash" : "morning_wash";
    if (/wake/.test(id)) return "morning_wash";
    return "";
  }

  function slotsOf(doc) {
    var raw = doc && (doc.timeline_slots || doc.timeline || doc.day_slots);
    if (!Array.isArray(raw) || !raw.length) return null;
    var out = [];
    for (var i = 0; i < raw.length; i++) {
      var s = raw[i];
      if (!s || typeof s !== "object") continue;
      var label = firstStr(s, ["label_cn", "label", "title_cn", "title", "name_cn"]);
      var start = firstStr(s, ["start_hhmm", "start_hm", "start", "begin_hhmm"]);
      var end = firstStr(s, ["end_hhmm", "end_hm", "end", "finish_hhmm"]);
      if (!label || clockMinutes(start) < 0 || clockMinutes(end) < 0) continue;
      out.push({
        slot_id: firstStr(s, ["slot_id", "id", "key"]) || ("slot_" + i),
        label_cn: label,
        start_hhmm: start,
        end_hhmm: end,
        kind: normalizeKind(firstStr(s, ["kind", "activity_kind", "type"])),
        status: str(s.status).toLowerCase(),
        source: str(s.source).toLowerCase(),
        detail_cn: firstStr(s, ["detail_cn", "note_cn"]),
        location_cn: firstStr(s, ["location_cn", "place_cn", "classroom_cn", "location_label_cn"]),
        course_title: firstStr(s, ["course_title", "course_title_cn", "course_name_cn"])
      });
    }
    return out.length ? out : null;
  }

  function slotState(slot, nowMin) {
    var start = clockMinutes(slot.start_hhmm);
    var end = clockMinutes(slot.end_hhmm);
    if (start < 0 || end < 0) return "upcoming";
    var overnight = end <= start;
    if (overnight) {
      return (nowMin >= start || nowMin < end) ? "active" : "upcoming";
    }
    if (nowMin >= start && nowMin < end) return "active";
    if (nowMin >= end) return "done";
    return "upcoming";
  }

  function resolveTimeline(doc, kind) {
    var given = slotsOf(doc);
    var slots = given || DEFAULT_SLOTS;
    var nowMin = serverNowMinutes(doc);
    var out = [];
    var hasActive = false;
    for (var i = 0; i < slots.length; i++) {
      var s = slots[i];
      var st = s.status;
      if (st !== "done" && st !== "active" && st !== "upcoming") st = slotState(s, nowMin);
      if (st === "active") hasActive = true;
      out.push({ slot: s, status: st });
    }
    if (!hasActive && !given && kind !== "free") {
      for (var j = 0; j < out.length; j++) {
        if (out[j].status === "upcoming") { out[j].status = "active"; break; }
      }
    }
    return { items: out, fromServer: !!given, kind: kind };
  }

  function resolveKind(doc, timeline) {
    var act = activityObj(doc);
    var rawKind = (act && firstStr(act, ["kind", "primitive", "activity_kind", "state"])) ||
      firstStr(doc, ["activity_kind", "current_activity", "activity", "state"]);
    var explicit = normalizeKind(rawKind);
    if (explicit && explicit !== "free") return explicit;
    if (act && act.primitive) {
      var primKind = normalizeKind(act.primitive);
      if (primKind && primKind !== "free") return primKind;
    }
    if ((act && act.at_campus === true) || (doc && doc.at_campus === true)) return "in_class";
    if (explicit) return explicit;
    if (timeline) {
      for (var i = 0; i < timeline.items.length; i++) {
        if (timeline.items[i].status === "active") {
          var k = timeline.items[i].slot.kind || kindFromSlot(timeline.items[i].slot);
          if (k) return k;
        }
      }
    }
    return "free";
  }

  function resolveWindow(doc, timeline, kind) {
    var act = activityObj(doc);
    var start = (act && firstStr(act, ["started_hm", "started_hhmm", "start_hm", "start_hhmm"])) ||
      firstStr(doc, ["window_start_hhmm", "start_hhmm", "activity_start_hhmm"]);
    var end = (act && firstStr(act, ["ends_hm", "end_hm", "end_hhmm"])) ||
      firstStr(doc, ["window_end_hhmm", "end_hhmm", "activity_end_hhmm"]);
    if (clockMinutes(start) >= 0 && clockMinutes(end) >= 0) {
      return { start: start, end: end };
    }
    if (timeline) {
      for (var i = 0; i < timeline.items.length; i++) {
        var it = timeline.items[i];
        if (it.status === "active") return { start: it.slot.start_hhmm, end: it.slot.end_hhmm };
      }
    }
    if (kind === "sleeping") return { start: "23:00", end: "07:00" };
    return { start: "", end: "" };
  }

  function windowProgress(win, doc) {
    var act = activityObj(doc);
    if (!state.offline && act && typeof act.progress_pct === "number" && isFinite(act.progress_pct)) {
      return clamp(act.progress_pct / 100, 0, 1);
    }
    var s = clockMinutes(win.start);
    var e = clockMinutes(win.end);
    if (s < 0 || e < 0) return -1;
    var now = serverNowMinutes(doc);
    var span = e - s;
    if (span <= 0) span += 1440;
    var elapsed = now - s;
    if (elapsed < 0) elapsed += 1440;
    if (elapsed > span) return 1;
    return clamp(elapsed / span, 0, 1);
  }

  function windowRemainText(win, doc) {
    var act = activityObj(doc);
    if (!state.offline && act && typeof act.remaining_minutes === "number" && isFinite(act.remaining_minutes)) {
      var rem = Math.round(act.remaining_minutes);
      if (rem <= 0) return "这一段刚满，即将切换";
      if (rem >= 60) {
        var rh = Math.floor(rem / 60);
        var rm = rem % 60;
        return rm > 0 ? ("还剩 " + rh + " 小时 " + rm + " 分钟") : ("还剩 " + rh + " 小时");
      }
      return "还剩 " + rem + " 分钟";
    }
    var s = clockMinutes(win.start);
    var e = clockMinutes(win.end);
    if (s < 0 || e < 0) return "";
    var span = e - s;
    if (span <= 0) span += 1440;
    var elapsed = serverNowMinutes(doc) - s;
    if (elapsed < 0) elapsed += 1440;
    if (elapsed >= span) return "这一段已经结束";
    var left = span - elapsed;
    if (left >= 60) {
      var h = Math.floor(left / 60);
      var m = left % 60;
      return m > 0 ? ("还剩 " + h + " 小时 " + m + " 分钟") : ("还剩 " + h + " 小时");
    }
    return "还剩 " + left + " 分钟";
  }

  function resolveHeadline(doc, kind) {
    var act = activityObj(doc);
    var meta = ACTIVITY_META[kind] || ACTIVITY_META.free;
    var dish = (act && firstStr(act, ["dish_cn"])) || firstStr(doc, ["dish_cn", "meal_title_cn", "meal_cn"]);
    if ((kind === "eating" || kind === "cooking_prep") && dish && dish !== meta.headline) {
      return meta.headline + " · " + dish;
    }
    var titleCn = act ? firstStr(act, ["title_cn", "label_cn"]) : "";
    if (kind === "sleeping" && titleCn === "白天补觉") return "白天补觉 · 安静休息中";
    if (kind === "morning_wash" && titleCn === "醒后洗漱") return "醒后洗漱 · 慢慢清醒";
    if (kind === "engaged_away" || kind === "casual_away" || kind === "focused_home") {
      if (titleCn) return titleCn;
    }
    var detail = "";
    if (kind === "in_class") {
      detail = (act && firstStr(act, ["course_title", "course_title_cn", "detail_cn"])) ||
        firstStr(doc, ["course_title", "course_title_cn", "course_name_cn", "activity_title_cn", "activity_detail_cn"]);
    } else if (kind === "eating") {
      detail = (act && firstStr(act, ["detail_cn", "label_cn"])) ||
        firstStr(doc, ["meal_title_cn", "dish_cn", "meal_label_cn", "meal_cn", "activity_title_cn", "activity_detail_cn"]);
    } else if (kind === "studying" || kind === "library_study" || kind === "club_activity" || kind === "errand_outing") {
      detail = (act && firstStr(act, ["detail_cn"])) ||
        firstStr(doc, ["study_subject_cn", "subject_cn", "activity_title_cn", "activity_detail_cn"]);
    } else {
      detail = (act && firstStr(act, ["detail_cn", "headline_cn"])) ||
        firstStr(doc, ["activity_title_cn", "activity_detail_cn", "headline_cn"]);
    }
    if (detail === meta.headline || (dish && detail === dish)) detail = "";
    if (detail && kind !== "sleeping" && kind !== "free") {
      return meta.headline + " · " + detail;
    }
    return meta.headline;
  }

  function resolveLocation(doc, kind) {
    var act = activityObj(doc);
    var explicit = (act && firstStr(act, ["location_cn", "place_cn", "classroom_cn"])) ||
      firstStr(doc, ["location_label_cn", "location_cn", "place_cn", "place_label_cn"]);
    if (explicit) return explicit;
    if (kind === "in_class") return firstStr(doc, ["classroom_cn", "campus_place_cn"]) || "教学楼教室";
    return (ACTIVITY_META[kind] || ACTIVITY_META.free).location;
  }

  // SIDEBAR_KIND_PHRASE 把长期的起居类型收敛成底部左侧伴侣状态条上的一句短话，
  // 与房间里的在场小人与时间轨保持同一套口径，不额外造新词。
  var SIDEBAR_KIND_PHRASE = {
    engaged_away: "外出忙碌",
    casual_away: "出门逛逛",
    focused_home: "专心忙活",
    free_home: "自在休息",
    in_class: "上课中",
    library_study: "自习中",
    club_activity: "社团活动",
    errand_outing: "出门采购",
    eating: "正在吃饭",
    cooking_prep: "准备餐食",
    studying: "自习中",
    sleeping: "休息中",
    afternoon_nap: "小憩中",
    evening_shower: "洗澡中",
    morning_wash: "洗漱中",
    evening_wash: "洗漱中"
  };

  // syncSidebarCompanion 只在拿到真实起居快照时，才轻轻改写底部左侧的钟点与状态文案。
  // 离线、未同步（state_exists !== true）或节点不存在时一律不碰 DOM，保留原有提示。
  function syncSidebarCompanion(doc) {
    var d = (doc && typeof doc === "object") ? doc : (state.doc || {});
    if (!d || d.state_exists !== true) return;
    var clockEl = document.querySelector("#sideClockText");
    var hhmm = firstStr(d, ["local_hhmm", "clock_hm"]);
    if (clockEl && /^\d{2}:\d{2}$/.test(hhmm)) clockEl.textContent = hhmm;
    var poseEl = document.querySelector("#sidePoseSub");
    if (!poseEl) return;
    var kind = resolveKind(d, state.timeline);
    var loc = resolveLocation(d, kind);
    var act = activityObj(d);
    var titleCn = act ? firstStr(act, ["title_cn", "label_cn"]) : "";
    var phrase = (kind === "engaged_away" || kind === "casual_away" || kind === "focused_home") && titleCn
      ? titleCn
      : (SIDEBAR_KIND_PHRASE[kind] || "自在休息");
    poseEl.textContent = loc + " · " + phrase;
  }
  global.__nyairoSyncSidebarFromDailyLiving = syncSidebarCompanion;

  function nextActivityOf(doc) {
    var n = (doc && doc.next_activity && typeof doc.next_activity === "object") ? doc.next_activity : null;
    return n;
  }

  // nextActivityDelayText 把「还有多久」写成人话；不足一分钟就说得柔和一点。
  function nextActivityDelayText(mins) {
    var m = Math.round(num(mins, -1));
    if (!isFinite(m) || m < 0) return "";
    if (m < 1) return "马上就到";
    if (m >= 60) {
      var h = Math.floor(m / 60);
      var r = m % 60;
      return r > 0 ? ("约 " + h + " 小时 " + r + " 分钟后") : ("约 " + h + " 小时后");
    }
    return "约 " + m + " 分钟后";
  }

  // renderNextActivity 在进度条下面安静提一句下一段要去做什么，只读展示、不可点击。
  function renderNextActivity(doc) {
    var n = nextActivityOf(doc);
    if (!n) return "";
    var start = firstStr(n, ["start_hm", "start_hhmm"]);
    var kind = normalizeKind(firstStr(n, ["kind", "primitive", "activity_kind"]));
    if (!start || clockMinutes(start) < 0 || !kind) return "";
    var meta = ACTIVITY_META[kind] || ACTIVITY_META.free;
    var label = firstStr(n, ["title_cn", "label_cn", "headline_cn"]) || meta.headline;
    label = label.replace(/^正在/, "");
    var place = firstStr(n, ["place_cn", "location_cn", "classroom_cn"]) || meta.location;
    var course = kind === "in_class" ? firstStr(n, ["course_title", "course_title_cn"]) : "";
    var mins = typeof n.minutes_until === "number" ? n.minutes_until : -1;
    if (!(mins >= 0)) {
      var now = serverNowMinutes(doc);
      var delta = clockMinutes(start) - now;
      if (delta < 0) delta += 1440;
      mins = delta;
    }
    var head = "下一段 · " + (n.is_tomorrow === true ? "明天 · " : "") + start + " " + label;
    if (course && label.indexOf(course) < 0) head += "《" + course + "》";
    var delay = nextActivityDelayText(mins);
    return '<div class="v09-dl-next">' + safeEsc(head) + "（" + safeEsc(place) +
      (delay ? " · " + safeEsc(delay) : "") + "）</div>";
  }

  function vitalsOf(doc) {
    var vit = (doc && doc.vitals && typeof doc.vitals === "object") ? doc.vitals : {};
    function pick(keys, fallback) {
      for (var i = 0; i < keys.length; i++) {
        if (doc && doc[keys[i]] != null) return doc[keys[i]];
        if (vit && vit[keys[i]] != null) return vit[keys[i]];
      }
      return fallback;
    }
    return {
      fullness: pick(["fullness_pct", "fullness"], null),
      fullness_cn: firstStr(vit, ["fullness_cn"]) || firstStr(doc, ["fullness_cn"]),
      energy: pick(["energy_pct", "energy"], null),
      sleepiness: pick(["sleepiness_pct", "sleepiness"], null),
      sleepiness_cn: firstStr(vit, ["sleepiness_cn"]) || firstStr(doc, ["sleepiness_cn"]),
      meals: pick(["meals_today", "meals_today_count", "meals_count"], 0),
      study: pick(["study_minutes_today", "study_minutes"], null),
      study_count: pick(["study_done_today"], null),
      blocks_done: pick(["blocks_done_today"], null),
      blocks_total: pick(["blocks_total_today"], null),
      classes: pick(["classes_today_count", "classes_count", "classes_done_today"], 0),
      treats: pick(["treats_today"], null)
    };
  }

  var NOTE_KIND_CN = {
    treat: "带的吃的",
    sleep_note: "枕边留言",
    return_note: "回来再看",
    after_class_note: "回来再看",
    study_company: "桌边陪伴",
    outing_note: "出门提醒"
  };

  /* ---------- 今日穿搭、餐食与生活手账 ---------- */

  var MEAL_SLOT_CN = {
    breakfast: "早", morning: "早",
    lunch: "午", noon: "午",
    dinner: "晚", evening: "晚", supper: "晚",
    snack: "点心", tea: "点心", dessert: "点心"
  };

  function mealSlotCN(raw) {
    var k = String(raw || "").trim();
    if (!k) return "";
    if (/早餐|早饭/.test(k)) return "早";
    if (/午餐|午饭|中饭/.test(k)) return "午";
    if (/晚餐|晚饭/.test(k)) return "晚";
    if (/点心|加餐|夜宵|下午茶/.test(k)) return "点心";
    return MEAL_SLOT_CN[k.toLowerCase()] || "";
  }

  // carryItemsCN 兼容后端把随身物品下发成字符串数组的情况，
  // 用顿号拼成一行；数组为空或只有空白时再回落到普通字符串字段。
  function carryItemsCN(w) {
    var arr = w && w.carry_items_cn;
    if (Array.isArray(arr)) {
      var parts = [];
      for (var i = 0; i < arr.length; i++) {
        var item = str(arr[i]);
        if (item) parts.push(item);
      }
      if (parts.length) return parts.join("、");
    }
    return firstStr(w, ["carry_items_cn", "items_cn", "carry_cn"]);
  }

  function weatherOutfitOf(doc) {
    var w = (doc && doc.weather_outfit && typeof doc.weather_outfit === "object") ? doc.weather_outfit : null;
    if (!w) {
      var alt = (doc && doc.weather && typeof doc.weather === "object") ? doc.weather : null;
      if (alt) w = alt;
    }
    if (!w || typeof w !== "object") return null;
    var out = {
      weather_cn: firstStr(w, ["weather_cn", "condition_cn", "summary_cn", "weather"]),
      temperature_band_cn: firstStr(w, ["temperature_band_cn", "temp_band_cn", "temperature_cn", "temp_cn"]),
      outfit_cn: firstStr(w, ["outfit_cn", "clothes_cn", "wear_cn", "outfit"]),
      carry_items_cn: carryItemsCN(w),
      umbrella_needed: w.umbrella_needed === true || w.need_umbrella === true || w.umbrella === true
    };
    if (!out.weather_cn && !out.temperature_band_cn && !out.outfit_cn && !out.carry_items_cn && !out.umbrella_needed) {
      return null;
    }
    return out;
  }

  function todayMealsOf(doc) {
    var raw = doc && (doc.today_meals || doc.meals_today_list || (doc.meals && doc.meals.today));
    if (!Array.isArray(raw)) return [];
    var out = [];
    for (var i = 0; i < raw.length && out.length < 6; i++) {
      var m = raw[i];
      if (typeof m === "string") {
        var plain = m.trim();
        if (plain) out.push({ slot: "", dish_cn: plain, flavor_note_cn: "", status: "" });
        continue;
      }
      if (!m || typeof m !== "object") continue;
      var slot = mealSlotCN(firstStr(m, ["slot_cn", "slot", "meal_slot", "period_cn"])) ||
        mealSlotCN(firstStr(m, ["meal_cn", "label_cn", "kind"]));
      var dish = firstStr(m, ["dish_cn", "title_cn", "name_cn", "meal_cn", "label_cn"]);
      if (!dish) continue;
      out.push({
        slot: slot,
        dish_cn: dish,
        flavor_note_cn: firstStr(m, ["flavor_note_cn", "note_cn", "taste_cn", "flavor_cn"]),
        status: String((m.status || m.state || "")).toLowerCase()
      });
    }
    return out;
  }

  function journalOf(doc) {
    var raw = doc && (doc.daily_journal || doc.journal_today);
    if (raw && typeof raw === "object" && !Array.isArray(raw)) {
      raw = raw.entries || raw.items || raw.rows;
    }
    if (!Array.isArray(raw)) return [];
    var out = [];
    // 取最近 8 条：晚饭、点心与晚间记录都在末尾，按 index 0 切会把它们全部漏掉。
    var start = Math.max(0, raw.length - 8);
    for (var i = start; i < raw.length && out.length < 8; i++) {
      var e = raw[i];
      if (!e || typeof e !== "object") continue;
      var title = firstStr(e, ["title_cn", "label_cn", "headline_cn", "summary_cn"]);
      var detail = firstStr(e, ["detail_cn", "note_cn", "body_cn"]);
      if (!title && !detail) continue;
      out.push({
        time: firstStr(e, ["time_hm", "time_cn", "at_hm", "time"]),
        title_cn: title,
        detail_cn: detail
      });
    }
    return out;
  }

  function yesterdaySummaryOf(doc) {
    var v = doc && (doc.yesterday_journal_summary ||
      (doc.daily_journal && typeof doc.daily_journal === "object" ? doc.daily_journal.yesterday_summary : ""));
    if (typeof v === "string") return v.trim();
    if (v && typeof v === "object") return firstStr(v, ["summary_cn", "text_cn", "detail_cn"]);
    return "";
  }

  function shortClock(raw) {
    var s = str(raw);
    if (!s) return "";
    if (/^\d{1,2}:\d{2}$/.test(s)) return s;
    var m = /T(\d{2}:\d{2})/.exec(s);
    return m ? m[1] : s;
  }

  function notesOf(doc) {
    var raw = doc && (doc.partner_notes || doc.recent_notes || doc.notes);
    if (!Array.isArray(raw)) return [];
    var out = [];
    for (var i = 0; i < raw.length && out.length < 6; i++) {
      var n = raw[i];
      if (!n || typeof n !== "object") continue;
      var text = firstStr(n, ["text_cn", "note_cn", "body_cn", "message_cn", "content"]);
      var extra = firstStr(n, ["note_cn"]);
      if (text && extra && extra !== text) text = text + "（" + extra + "）";
      else if (!text && n.kind === "study_company") text = "桌边安静陪着自习";
      if (!text) continue;
      var rawKind = firstStr(n, ["kind_cn", "label_cn", "kind"]);
      var kindLabel = NOTE_KIND_CN[rawKind] || rawKind || "小纸条";
      out.push({
        kind: kindLabel,
        text: text,
        at: shortClock(firstStr(n, ["created_at_cn", "at_cn", "time_cn", "created_at", "recorded_at"]))
      });
    }
    return out;
  }

  function scheduleOf(doc) {
    var tt = (doc && doc.timetable && typeof doc.timetable === "object") ? doc.timetable : {};
    var week = (doc && (doc.weekly_schedule || doc.weekly_timetable || doc.timetable_week)) || tt.week || tt.days;
    var out = {};
    if (week && typeof week === "object" && !Array.isArray(week)) {
      for (var i = 0; i < WEEKDAYS.length; i++) {
        var day = WEEKDAYS[i];
        var arr = week[day] || week[String(i + 1)] || week[i + 1] || [];
        out[day] = cleanBlockList(arr);
      }
    } else if (Array.isArray(tt.courses)) {
      var wd = firstStr(tt, ["weekday_cn", "weekday"]) || state.weekday || weekdayOfNow();
      out[wd] = cleanBlockList(tt.courses);
    }
    for (var j = 0; j < WEEKDAYS.length; j++) {
      if (!out[WEEKDAYS[j]]) out[WEEKDAYS[j]] = [];
    }
    return out;
  }

  function cleanBlockList(arr) {
    var out = [];
    if (!Array.isArray(arr)) return out;
    for (var i = 0; i < arr.length; i++) {
      var c = arr[i];
      if (!c || typeof c !== "object") continue;
      var title = firstStr(c, ["title_cn", "course_title_cn", "title", "label_cn", "name_cn"]);
      var start = firstStr(c, ["start_hm", "start_hhmm", "start", "begin_hhmm"]);
      var end = firstStr(c, ["end_hm", "end_hhmm", "end", "finish_hhmm"]);
      if (!title) continue;
      var rawPrim = firstStr(c, ["primitive"]);
      var prim = PRIMITIVE_LABELS[rawPrim] ? rawPrim : (c.away_from_home === false ? "focused_home" : "engaged_away");
      out.push({
        course_id: firstStr(c, ["course_id", "block_id", "id", "key"]) || ("b_" + i),
        title_cn: title,
        start_hm: start,
        end_hm: end,
        primitive: prim,
        kind: firstStr(c, ["kind"]) || prim,
        location_cn: firstStr(c, ["location_cn", "place_cn", "room_cn"]),
        room_zone: firstStr(c, ["room_zone"]),
        source: str(c.source).toLowerCase(),
        away_from_home: c.away_from_home != null ? !!c.away_from_home : (prim === "engaged_away" || prim === "casual_away")
      });
    }
    return out;
  }

  function spanValid(start, end) {
    var s = clockMinutes(start);
    var e = clockMinutes(end);
    if (s < 0 || e < 0) return false;
    var span = ((e - s) + 1440) % 1440;
    return span >= 1 && span <= 16 * 60;
  }

  function llmControlOf(doc) {
    var ctl = (doc && doc.llm_control && typeof doc.llm_control === "object") ? doc.llm_control : {};
    return {
      enabled: !!ctl.enabled,
      auto_daily_plan: ctl.auto_daily_plan !== false,
      veg_friendly_default: ctl.veg_friendly_default !== false,
      configured: !!ctl.configured,
      model_available: firstStr(ctl, ["model_available", "last_model"]),
      last_decision_cn: firstStr(ctl, ["last_decision_cn"]),
      last_error_cn: firstStr(ctl, ["last_error_cn"]),
      calls_today: num(ctl.calls_today, 0)
    };
  }

  function rhythmOf(doc) {
    var r = (doc && doc.sleep_rhythm && typeof doc.sleep_rhythm === "object") ? doc.sleep_rhythm : {};
    return {
      wake_hhmm: firstStr(r, ["wake_hhmm", "wake_hm", "wake", "wake_up_hhmm"]) || "07:30",
      sleep_hhmm: firstStr(r, ["sleep_hhmm", "sleep_hm", "sleep", "bed_hhmm"]) || "23:15",
      weekend_wake_hhmm: firstStr(r, ["weekend_wake_hhmm", "weekend_wake_hm", "weekend_wake"]) || "08:30"
    };
  }

  /* ---------- 样式 ---------- */

  function ensureStyle() {
    if ($(STYLE_ID)) return;
    var darkCss = [
      "#v09DailyLivingStageHost{display:block;margin:12px 0 14px;}",
      "#v09DailyLivingStageHost .v09-dl-wrap{display:flex;flex-direction:column;gap:12px;color:#eceef2;font-size:13px;line-height:1.55;}",
      "#v09DailyLivingStageHost .v09-dl-card{background:#181a20;border:1px solid rgba(236,238,242,.08);border-radius:16px;padding:14px 16px;}",
      "#v09DailyLivingStageHost .v09-dl-eyebrow{font-size:11px;letter-spacing:.08em;color:#949aa6;text-transform:uppercase;}",
      "#v09DailyLivingStageHost .v09-dl-director-bar{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;background:#181a20;border:1px solid rgba(236,238,242,.08);border-radius:13px;padding:8px 14px;font-size:12px;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-main{display:flex;align-items:center;gap:8px;flex-wrap:wrap;min-width:0;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-dot{width:7px;height:7px;border-radius:50%;background:#6f7681;flex:none;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-dot.is-active{background:#7da6db;box-shadow:0 0 0 3px rgba(125,166,219,.16);}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-dot.is-fallback{background:#8fa3bd;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-dot.is-unconfigured{background:#8b93a0;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-state{font-weight:500;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-sub{font-size:11px;color:#8b93a0;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-actions{display:flex;align-items:center;gap:6px;flex-wrap:wrap;}",
      "#v09DailyLivingStageHost .v09-dl-dirbar-btn{padding:4px 10px;font-size:11px;border-radius:8px;}",
      "#v09DailyLivingStageHost .v09-dl-director-tag{display:inline-flex;align-items:center;margin-left:8px;font-size:10.5px;letter-spacing:.02em;color:#8b93a0;background:#20232b;border:1px solid rgba(236,238,242,.08);border-radius:999px;padding:1px 8px;text-transform:none;vertical-align:middle;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-director-tag.is-llm{color:#b9c8dd;background:rgba(54,92,145,.22);border-color:rgba(125,166,219,.26);}",
      "#v09DailyLivingStageHost .v09-dl-props-row{display:flex;flex-wrap:wrap;align-items:center;gap:6px;margin-top:10px;}",
      "#v09DailyLivingStageHost .v09-dl-props-lead{font-size:10.5px;letter-spacing:.06em;color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-prop-chip{font:inherit;font-size:11px;line-height:1.4;color:#b9c0ca;background:#15171c;border:1px solid rgba(236,238,242,.08);border-radius:999px;padding:2px 10px;white-space:nowrap;cursor:pointer;appearance:none;-webkit-appearance:none;transition:border-color .15s ease,background .15s ease;}",
      "#v09DailyLivingStageHost .v09-dl-prop-chip:hover{color:#eceef2;border-color:rgba(125,166,219,.42);background:rgba(54,92,145,.2);}",
      "#v09DailyLivingStageHost .v09-dl-src-badge{display:inline-flex;align-items:center;font-style:normal;font-size:10px;line-height:1.35;border-radius:999px;padding:1px 7px;white-space:nowrap;border:1px solid rgba(236,238,242,.08);color:#949aa6;background:#20232b;}",
      "#v09DailyLivingStageHost .v09-dl-src-badge.is-llm{color:#b9c8dd;background:rgba(54,92,145,.24);border-color:rgba(125,166,219,.3);}",
      "#v09DailyLivingStageHost .v09-dl-src-badge.is-fallback{color:#9ca8b8;background:rgba(148,154,166,.12);border-color:rgba(148,154,166,.22);}",
      "#v09DailyLivingStageHost .v09-dl-elastic-list{display:flex;flex-direction:column;gap:5px;}",
      "#v09DailyLivingStageHost .v09-dl-elastic-row{display:flex;align-items:center;gap:8px;flex-wrap:wrap;font-size:11.5px;color:#c8cdd6;padding:5px 9px;background:#181a20;border:1px solid rgba(236,238,242,.06);border-radius:8px;}",
      "#v09DailyLivingStageHost .v09-dl-elastic-row em{font-style:normal;font-size:10.5px;color:#949aa6;font-variant-numeric:tabular-nums;}",
      "#v09DailyLivingStageHost .v09-dl-elastic-row b{font-weight:500;color:#eceef2;flex:1;min-width:80px;}",
      "#v09DailyLivingStageHost .v09-dl-traces-row{display:flex;align-items:baseline;gap:8px;flex-wrap:wrap;margin-top:8px;padding-top:8px;border-top:1px solid rgba(236,238,242,.06);font-size:11px;color:#8b93a0;}",
      "#v09DailyLivingStageHost .v09-dl-traces-lead{flex:none;font-size:10.5px;letter-spacing:.06em;color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-traces-text{color:#b9c0ca;overflow-wrap:anywhere;}",
      "#v09DailyLivingStageHost .v09-dl-hero-top{display:flex;align-items:flex-start;justify-content:space-between;gap:12px;}",
      "#v09DailyLivingStageHost .v09-dl-headline{font-size:17px;font-weight:600;letter-spacing:.01em;margin-top:4px;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-loc{flex:none;font-size:11.5px;color:#b9c8dd;background:rgba(54,92,145,.22);border:1px solid rgba(125,166,219,.22);border-radius:999px;padding:3px 10px;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-window{display:flex;align-items:center;gap:10px;margin-top:12px;}",
      "#v09DailyLivingStageHost .v09-dl-window-time{font-size:12px;color:#c8cdd6;font-variant-numeric:tabular-nums;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-bar{flex:1;height:4px;border-radius:999px;background:rgba(236,238,242,.08);overflow:hidden;min-width:80px;}",
      "#v09DailyLivingStageHost .v09-dl-bar-fill{height:100%;border-radius:999px;background:linear-gradient(90deg,#365c91,#7da6db);transition:width .6s ease;}",
      "#v09DailyLivingStageHost .v09-dl-window-note{font-size:11.5px;color:#949aa6;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-next{margin-top:8px;font-size:11.5px;color:#949aa6;letter-spacing:.01em;font-variant-numeric:tabular-nums;line-height:1.5;}",
      "#v09DailyLivingStageHost .v09-dl-vitals{display:flex;flex-wrap:wrap;gap:7px;margin-top:12px;}",
      "#v09DailyLivingStageHost .v09-dl-pill{font-size:11.5px;color:#c8cdd6;background:#20232b;border:1px solid rgba(236,238,242,.06);border-radius:999px;padding:4px 10px;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-pill b{color:#eceef2;font-weight:600;}",
      "#v09DailyLivingStageHost .v09-dl-strip{margin-top:11px;padding-top:10px;border-top:1px solid rgba(236,238,242,.06);display:flex;flex-direction:column;gap:8px;}",
      "#v09DailyLivingStageHost .v09-dl-strip-row{display:flex;align-items:baseline;gap:8px;flex-wrap:wrap;font-size:11.5px;color:#b9c0ca;}",
      "#v09DailyLivingStageHost .v09-dl-strip-label{flex:none;font-size:10.5px;letter-spacing:.06em;color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-strip-text{color:#c8cdd6;}",
      "#v09DailyLivingStageHost .v09-dl-umbrella{flex:none;font-size:10.5px;color:#d8c7a3;background:rgba(201,166,107,.12);border:1px solid rgba(201,166,107,.24);border-radius:999px;padding:2px 8px;}",
      "#v09DailyLivingStageHost .v09-dl-meals{display:flex;flex-wrap:wrap;gap:6px;}",
      "#v09DailyLivingStageHost .v09-dl-meal{display:inline-flex;align-items:baseline;gap:5px;font-size:11.5px;color:#b9c0ca;background:#15171c;border:1px solid rgba(236,238,242,.06);border-radius:8px;padding:4px 9px;}",
      "#v09DailyLivingStageHost .v09-dl-meal i{font-style:normal;font-size:10.5px;color:#949aa6;background:rgba(236,238,242,.06);border-radius:5px;padding:0 5px;}",
      "#v09DailyLivingStageHost .v09-dl-meal b{font-weight:500;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-meal em{font-style:normal;font-size:10.5px;color:#8b93a0;}",
      "#v09DailyLivingStageHost .v09-dl-meal.is-active{border-color:rgba(125,166,219,.42);background:rgba(54,92,145,.26);}",
      "#v09DailyLivingStageHost .v09-dl-meal.is-done{border-color:rgba(125,166,219,.18);background:rgba(54,92,145,.12);}",
      "#v09DailyLivingStageHost .v09-dl-check{display:inline-flex;align-items:center;gap:6px;font-size:11.5px;color:#b9c0ca;cursor:pointer;}",
      "#v09DailyLivingStageHost .v09-dl-check input{width:14px;height:14px;margin:0;padding:0;border:none;background:none;accent-color:#365c91;flex:none;}",
      "#v09DailyLivingStageHost .v09-dl-journal{display:flex;flex-direction:column;gap:5px;}",
      "#v09DailyLivingStageHost .v09-dl-journal-row{display:flex;align-items:baseline;gap:8px;font-size:11.5px;color:#c8cdd6;padding:4px 8px;background:#15171c;border-radius:8px;}",
      "#v09DailyLivingStageHost .v09-dl-journal-row em{font-style:normal;flex:none;font-size:10.5px;color:#949aa6;font-variant-numeric:tabular-nums;}",
      "#v09DailyLivingStageHost .v09-dl-journal-row b{font-weight:500;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-journal-detail{margin-left:6px;color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-yesterday{font-size:11px;color:#8b93a0;padding:2px 2px 0;}",
      "#v09DailyLivingStageHost .v09-dl-track-head{display:flex;align-items:baseline;justify-content:space-between;margin-top:14px;font-size:11px;color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-track{display:flex;gap:6px;overflow-x:auto;padding:8px 2px 4px;scrollbar-width:thin;}",
      "#v09DailyLivingStageHost .v09-dl-chip{flex:none;display:flex;flex-direction:column;gap:1px;min-width:64px;padding:6px 9px;border-radius:10px;border:1px solid rgba(236,238,242,.06);background:#15171c;color:#7f8590;font:inherit;text-align:left;cursor:pointer;appearance:none;-webkit-appearance:none;}",
      "#v09DailyLivingStageHost .v09-dl-chip b{font-size:11.5px;font-weight:500;color:inherit;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-chip em{font-style:normal;font-size:10px;color:inherit;opacity:.8;font-variant-numeric:tabular-nums;}",
      "#v09DailyLivingStageHost .v09-dl-chip.is-done{color:#8fa3bd;background:rgba(54,92,145,.14);}",
      "#v09DailyLivingStageHost .v09-dl-chip.is-active{color:#eceef2;background:rgba(54,92,145,.42);border-color:rgba(125,166,219,.5);box-shadow:0 0 0 1px rgba(125,166,219,.14) inset;}",
      "#v09DailyLivingStageHost .v09-dl-chip.is-upcoming{color:#6f7681;}",
      "#v09DailyLivingStageHost .v09-dl-chip[aria-pressed=\"true\"]{border-color:rgba(125,166,219,.75);box-shadow:0 0 0 1px rgba(125,166,219,.28);}",
      "#v09DailyLivingStageHost .v09-dl-slot-detail{margin-top:8px;display:flex;flex-direction:column;gap:5px;background:#15171c;border:1px solid rgba(236,238,242,.06);border-radius:12px;padding:10px 12px;}",
      "#v09DailyLivingStageHost .v09-dl-slot-detail-top{display:flex;align-items:center;justify-content:space-between;gap:10px;}",
      "#v09DailyLivingStageHost .v09-dl-slot-time{font-size:12px;color:#c8cdd6;font-variant-numeric:tabular-nums;}",
      "#v09DailyLivingStageHost .v09-dl-slot-badge{flex:none;font-size:10.5px;border-radius:999px;padding:2px 8px;background:rgba(236,238,242,.06);color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-slot-badge.is-active{color:#eceef2;background:rgba(54,92,145,.42);}",
      "#v09DailyLivingStageHost .v09-dl-slot-badge.is-done{color:#8fa3bd;background:rgba(54,92,145,.14);}",
      "#v09DailyLivingStageHost .v09-dl-slot-label{font-size:13px;font-weight:600;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-slot-row{display:flex;align-items:baseline;gap:8px;font-size:11.5px;color:#b9c0ca;}",
      "#v09DailyLivingStageHost .v09-dl-slot-row i{flex:none;font-style:normal;font-size:10.5px;color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-slot-row b{font-weight:500;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-sec-title{font-size:12px;font-weight:600;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-sec-hint{font-size:11px;color:#949aa6;margin-top:2px;}",
      "#v09DailyLivingStageHost .v09-dl-acts{display:grid;grid-template-columns:repeat(6,minmax(0,1fr));gap:10px;margin-top:10px;}",
      "#v09DailyLivingStageHost .v09-dl-acts>.v09-dl-act:nth-child(1),#v09DailyLivingStageHost .v09-dl-acts>.v09-dl-act:nth-child(2){grid-column:span 3;}",
      "#v09DailyLivingStageHost .v09-dl-acts>.v09-dl-act:nth-child(n+3){grid-column:span 2;}",
      "#v09DailyLivingStageHost .v09-dl-act{background:#15171c;border:1px solid rgba(236,238,242,.06);border-radius:13px;padding:11px 12px;display:flex;flex-direction:column;gap:8px;}",
      "#v09DailyLivingStageHost .v09-dl-act.is-primary{border-color:rgba(125,166,219,.34);background:#191d25;}",
      "#v09DailyLivingStageHost .v09-dl-act-head{display:flex;align-items:baseline;justify-content:space-between;flex-wrap:wrap;gap:4px 8px;}",
      "#v09DailyLivingStageHost .v09-dl-act-title{font-size:12.5px;font-weight:600;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-act-hint{font-size:10.5px;color:#949aa6;text-align:right;}",
      "#v09DailyLivingStageHost .v09-dl-presets{display:flex;flex-wrap:wrap;gap:6px;}",
      "#v09DailyLivingStageHost .v09-dl-preset{font:inherit;font-size:11.5px;color:#c8cdd6;background:#20232b;border:1px solid rgba(236,238,242,.07);border-radius:999px;padding:4px 10px;cursor:pointer;}",
      "#v09DailyLivingStageHost .v09-dl-preset[aria-pressed='true']{color:#eceef2;background:rgba(54,92,145,.5);border-color:rgba(125,166,219,.5);}",
      "#v09DailyLivingStageHost .v09-dl-preset.is-course{color:#8f97a4;background:transparent;border-style:dashed;border-color:rgba(236,238,242,.14);}",
      "#v09DailyLivingStageHost .v09-dl-preset.is-course:hover{color:#c8cdd6;border-color:rgba(125,166,219,.4);}",
      "#v09DailyLivingStageHost .v09-dl-row{display:flex;gap:6px;align-items:center;flex-wrap:wrap;}",
      "#v09DailyLivingStageHost input,#v09DailyLivingStageHost select{font:inherit;font-size:12px;color:#eceef2;background:#101115;border:1px solid rgba(236,238,242,.1);border-radius:9px;padding:6px 8px;min-width:0;outline:none;}",
      "#v09DailyLivingStageHost input:focus,#v09DailyLivingStageHost select:focus{border-color:rgba(125,166,219,.55);}",
      "#v09DailyLivingStageHost input[type='time']{width:104px;font-variant-numeric:tabular-nums;}",
      "#v09DailyLivingStageHost .v09-dl-grow{flex:1;min-width:96px;}",
      "#v09DailyLivingStageHost .v09-dl-btn{font:inherit;font-size:11.5px;color:#eceef2;background:rgba(54,92,145,.45);border:1px solid rgba(125,166,219,.4);border-radius:9px;padding:6px 12px;cursor:pointer;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-btn:hover{background:rgba(54,92,145,.62);}",
      "#v09DailyLivingStageHost .v09-dl-btn:disabled{opacity:.5;cursor:default;}",
      "#v09DailyLivingStageHost .v09-dl-btn.ghost{background:#20232b;border-color:rgba(236,238,242,.08);color:#c8cdd6;}",
      "#v09DailyLivingStageHost .v09-dl-btn.ghost:hover{background:#262a33;}",
      "#v09DailyLivingStageHost .v09-dl-notes{display:flex;flex-direction:column;gap:6px;margin-top:8px;}",
      "#v09DailyLivingStageHost .v09-dl-note{display:flex;gap:8px;align-items:baseline;font-size:11.5px;color:#c8cdd6;background:#15171c;border-left:2px solid rgba(125,166,219,.45);border-radius:0 8px 8px 0;padding:6px 10px;}",
      "#v09DailyLivingStageHost .v09-dl-note span{overflow-wrap:anywhere;}",
      "#v09DailyLivingStageHost .v09-dl-note em{font-style:normal;color:#949aa6;font-size:10.5px;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-empty{font-size:11.5px;color:#7f8590;padding:2px 0;}",
      "#v09DailyLivingStageHost .v09-dl-fold{margin-top:2px;background:#181a20;border:1px solid rgba(236,238,242,.08);border-radius:16px;}",
      "#v09DailyLivingStageHost .v09-dl-fold>summary{list-style:none;cursor:pointer;padding:12px 16px;display:flex;align-items:center;justify-content:space-between;gap:10px;font-size:12.5px;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-fold>summary::-webkit-details-marker{display:none;}",
      "#v09DailyLivingStageHost .v09-dl-fold-meta{font-size:11px;color:#949aa6;}",
      "#v09DailyLivingStageHost .v09-dl-fold-body{padding:0 16px 14px;display:flex;flex-direction:column;gap:12px;}",
      "#v09DailyLivingStageHost .v09-dl-fold.is-mini{margin-top:8px;background:#15171c;border-color:rgba(236,238,242,.06);border-radius:12px;}",
      "#v09DailyLivingStageHost .v09-dl-fold.is-mini>summary{padding:9px 12px;font-size:12px;}",
      "#v09DailyLivingStageHost .v09-dl-fold.is-mini .v09-dl-fold-body{padding:0 12px 12px;gap:8px;}",
      "#v09DailyLivingStageHost .v09-dl-sub{font-size:11px;color:#949aa6;margin-bottom:6px;}",
      "#v09DailyLivingStageHost .v09-dl-course{display:flex;flex-wrap:wrap;align-items:center;gap:8px;font-size:12px;color:#c8cdd6;padding:6px 8px;background:#15171c;border-radius:9px;margin-bottom:5px;}",
      "#v09DailyLivingStageHost .v09-dl-course span:nth-child(2){flex:1;color:#eceef2;}",
      "#v09DailyLivingStageHost .v09-dl-course em{font-style:normal;font-size:10.5px;color:#949aa6;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-prim-badge{font-size:10px;color:#b9c8dd;background:rgba(54,92,145,.22);border:1px solid rgba(125,166,219,.24);border-radius:999px;padding:1px 7px;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-pill.is-sick{color:#e6c79c;background:rgba(201,166,107,.14);border-color:rgba(201,166,107,.32);}",
      "#v09DailyLivingStageHost .v09-dl-llm-box{background:#15171c;border:1px solid rgba(236,238,242,.08);border-radius:12px;padding:10px 12px;display:flex;flex-direction:column;gap:8px;}",
      "#v09DailyLivingStageHost .v09-dl-llm-head{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:6px 10px;}",
      "#v09DailyLivingStageHost .v09-dl-llm-badges{display:flex;flex-wrap:wrap;gap:6px;align-items:center;}",
      "#v09DailyLivingStageHost .v09-dl-badge{font-size:10.5px;color:#949aa6;background:#20232b;border:1px solid rgba(236,238,242,.08);border-radius:999px;padding:2px 8px;}",
      "#v09DailyLivingStageHost .v09-dl-badge.is-on{color:#b9d4c4;background:rgba(52,115,82,.26);border-color:rgba(125,196,158,.32);}",
      "#v09DailyLivingStageHost .v09-dl-llm-thought{font-size:11.5px;color:#c8cdd6;background:rgba(54,92,145,.14);border-left:2px solid rgba(125,166,219,.45);border-radius:0 8px 8px 0;padding:5px 9px;}",
      "#v09DailyLivingStageHost .v09-dl-status{min-height:16px;font-size:11.5px;color:#949aa6;padding:0 2px;}",
      "#v09DailyLivingStageHost .v09-dl-status.is-calm{color:#9fb0c7;}",
      "#v09DailyLivingStageHost .v09-dl-status.is-warn{color:#c9a66b;}",
      "#v09DailyLivingStageHost .v09-dl-status.is-ok{color:#8fb7a3;}",
      "#v09DailyLivingStageHost .v09-dl-weekbar{display:flex;gap:6px;overflow-x:auto;padding:6px 2px 8px;margin:-2px 0 8px;scrollbar-width:thin;}",
      "#v09DailyLivingStageHost .v09-dl-weekday{flex:none;display:flex;flex-direction:column;align-items:center;gap:1px;min-width:46px;padding:5px 8px;border-radius:10px;border:1px solid rgba(236,238,242,.07);background:#15171c;color:#7f8590;font:inherit;line-height:1.25;cursor:pointer;}",
      "#v09DailyLivingStageHost .v09-dl-weekday b{font-size:12px;font-weight:600;color:inherit;}",
      "#v09DailyLivingStageHost .v09-dl-weekday em{font-style:normal;font-size:10px;color:inherit;opacity:.82;font-variant-numeric:tabular-nums;}",
      "#v09DailyLivingStageHost .v09-dl-weekday i{font-style:normal;font-size:9.5px;color:inherit;opacity:.7;}",
      "#v09DailyLivingStageHost .v09-dl-weekday.is-selected{color:#eceef2;background:rgba(54,92,145,.42);border-color:rgba(125,166,219,.5);}",
      "@media (max-width:959px){#v09DailyLivingStageHost .v09-dl-acts{grid-template-columns:repeat(2,minmax(0,1fr));}#v09DailyLivingStageHost .v09-dl-acts>.v09-dl-act:nth-child(1){grid-column:1/-1;}#v09DailyLivingStageHost .v09-dl-acts>.v09-dl-act:nth-child(n+2){grid-column:span 1;}}",
      "@media (max-width:720px){#v09DailyLivingStageHost .v09-dl-headline{font-size:15px;}#v09DailyLivingStageHost .v09-dl-acts{grid-template-columns:1fr;}#v09DailyLivingStageHost .v09-dl-acts>.v09-dl-act:nth-child(n){grid-column:auto;}}"
    ];

    // 浅色 / 樱花 / 海洋主题：用 matte-apple 的雾面卡面与柔和墨色接管，
    // 避免整块深色面板突兀地压在浅色底上，也彻底避开刺眼的纯白与霓虹光晕。
    var themedHosts = [
      ':root[data-theme="light"] #v09DailyLivingStageHost ',
      ':root[data-theme="sakura"] #v09DailyLivingStageHost ',
      ':root[data-theme="ocean"] #v09DailyLivingStageHost '
    ];
    function themed(sel, body) {
      return themedHosts.map(function (p) { return p + sel; }).join(",") + "{" + body + "}";
    }
    var lightCss = [
      themed(".v09-dl-wrap", "color:#1d222c;"),
      themed(".v09-dl-card", "background:#f6f7f9;border:1px solid rgba(29,34,44,.10);"),
      themed(".v09-dl-eyebrow", "color:#5b6472;"),
      themed(".v09-dl-headline", "color:#1d222c;"),
      themed(".v09-dl-loc", "color:#365c91;background:rgba(54,92,145,.10);border:1px solid rgba(54,92,145,.22);"),
      themed(".v09-dl-window-time", "color:#5b6472;"),
      themed(".v09-dl-bar", "background:rgba(29,34,44,.08);"),
      themed(".v09-dl-bar-fill", "background:linear-gradient(90deg,#365c91,#7396c2);"),
      themed(".v09-dl-window-note", "color:#5b6472;"),
      themed(".v09-dl-next", "color:#5b6472;"),
      themed(".v09-dl-pill", "background:#e9edf3;border:1px solid rgba(29,34,44,.08);color:#5b6472;"),
      themed(".v09-dl-pill b", "color:#1d222c;"),
      themed(".v09-dl-strip", "border-top:1px solid rgba(29,34,44,.08);"),
      themed(".v09-dl-strip-row", "color:#5b6472;"),
      themed(".v09-dl-strip-label", "color:#5b6472;"),
      themed(".v09-dl-strip-text", "color:#1d222c;"),
      themed(".v09-dl-umbrella", "color:#8c6239;background:rgba(166,123,77,.10);border:1px solid rgba(166,123,77,.26);"),
      themed(".v09-dl-meal", "background:#e9edf3;border:1px solid rgba(29,34,44,.08);color:#5b6472;"),
      themed(".v09-dl-meal i", "color:#5b6472;background:rgba(29,34,44,.06);"),
      themed(".v09-dl-meal b", "color:#1d222c;"),
      themed(".v09-dl-meal em", "color:#7a828f;"),
      themed(".v09-dl-meal.is-active", "background:#dde7f5;border-color:rgba(54,92,145,.34);"),
      themed(".v09-dl-meal.is-done", "background:#e6ecf6;border-color:rgba(54,92,145,.18);"),
      themed(".v09-dl-check", "color:#5b6472;"),
      themed(".v09-dl-journal-row", "background:#e9edf3;color:#1d222c;"),
      themed(".v09-dl-journal-row em", "color:#5b6472;"),
      themed(".v09-dl-journal-row b", "color:#1d222c;"),
      themed(".v09-dl-journal-detail", "color:#5b6472;"),
      themed(".v09-dl-yesterday", "color:#5b6472;"),
      themed(".v09-dl-track-head", "color:#5b6472;"),
      themed(".v09-dl-chip", "background:#e9edf3;border:1px solid rgba(29,34,44,.08);color:#5b6472;"),
      themed(".v09-dl-chip.is-done", "color:#365c91;background:#e2e9f4;"),
      themed(".v09-dl-chip.is-active", "color:#1d222c;background:#d7e3f3;border-color:rgba(54,92,145,.34);box-shadow:none;"),
      themed(".v09-dl-chip.is-upcoming", "color:#7a828f;"),
      themed(".v09-dl-chip[aria-pressed='true']", "border-color:#365c91;box-shadow:0 0 0 1px rgba(54,92,145,.24);"),
      themed(".v09-dl-slot-detail", "background:#e9edf3;border:1px solid rgba(29,34,44,.08);"),
      themed(".v09-dl-slot-time", "color:#5b6472;"),
      themed(".v09-dl-slot-badge", "background:rgba(29,34,44,.06);color:#5b6472;"),
      themed(".v09-dl-slot-badge.is-active", "color:#1d222c;background:#d7e3f3;"),
      themed(".v09-dl-slot-badge.is-done", "color:#365c91;background:#e2e9f4;"),
      themed(".v09-dl-slot-label", "color:#1d222c;"),
      themed(".v09-dl-slot-row", "color:#5b6472;"),
      themed(".v09-dl-slot-row i", "color:#7a828f;"),
      themed(".v09-dl-slot-row b", "color:#1d222c;"),
      themed(".v09-dl-sec-title", "color:#1d222c;"),
      themed(".v09-dl-sec-hint", "color:#5b6472;"),
      themed(".v09-dl-act", "background:#e9edf3;border:1px solid rgba(29,34,44,.10);"),
      themed(".v09-dl-act.is-primary", "background:#eef2f8;border-color:rgba(54,92,145,.28);"),
      themed(".v09-dl-act-title", "color:#1d222c;"),
      themed(".v09-dl-act-hint", "color:#5b6472;"),
      themed(".v09-dl-preset", "background:#f6f7f9;border:1px solid rgba(29,34,44,.12);color:#3b4350;"),
      themed(".v09-dl-preset[aria-pressed='true']", "background:#365c91;border-color:#365c91;color:#f4f7fc;"),
      themed(".v09-dl-preset.is-course", "background:transparent;border:1px dashed rgba(29,34,44,.16);color:#5b6472;"),
      themed("input", "color:#1d222c;background:#f6f7f9;border:1px solid rgba(29,34,44,.14);"),
      themed("select", "color:#1d222c;background:#f6f7f9;border:1px solid rgba(29,34,44,.14);"),
      themed("input:focus", "border-color:rgba(54,92,145,.55);"),
      themed("select:focus", "border-color:rgba(54,92,145,.55);"),
      themed(".v09-dl-btn", "color:#f4f7fc;background:#365c91;border:1px solid #365c91;"),
      themed(".v09-dl-btn:hover", "background:#2c4d7c;border-color:#2c4d7c;"),
      themed(".v09-dl-btn.ghost", "background:#f6f7f9;border-color:rgba(29,34,44,.14);color:#3b4350;"),
      themed(".v09-dl-btn.ghost:hover", "background:#e9edf3;"),
      themed(".v09-dl-note", "background:#e9edf3;color:#1d222c;border-left:2px solid #365c91;"),
      themed(".v09-dl-note em", "color:#5b6472;"),
      themed(".v09-dl-empty", "color:#7a828f;"),
      themed(".v09-dl-fold", "background:#f6f7f9;border:1px solid rgba(29,34,44,.10);"),
      themed(".v09-dl-fold>summary", "color:#1d222c;"),
      themed(".v09-dl-fold-meta", "color:#5b6472;"),
      themed(".v09-dl-fold.is-mini", "background:#eef1f6;border-color:rgba(29,34,44,.08);"),
      themed(".v09-dl-sub", "color:#5b6472;"),
      themed(".v09-dl-course", "background:#e9edf3;color:#5b6472;"),
      themed(".v09-dl-course span:nth-child(2)", "color:#1d222c;"),
      themed(".v09-dl-course em", "color:#5b6472;"),
      themed(".v09-dl-prim-badge", "color:#365c91;background:rgba(54,92,145,.10);border-color:rgba(54,92,145,.22);"),
      themed(".v09-dl-pill.is-sick", "color:#8c6239;background:rgba(166,123,77,.12);border-color:rgba(166,123,77,.28);"),
      themed(".v09-dl-llm-box", "background:#eef1f6;border-color:rgba(29,34,44,.10);"),
      themed(".v09-dl-badge", "color:#5b6472;background:#f6f7f9;border-color:rgba(29,34,44,.10);"),
      themed(".v09-dl-badge.is-on", "color:#2f6e52;background:#dfefe6;border-color:rgba(47,110,82,.28);"),
      themed(".v09-dl-llm-thought", "color:#1d222c;background:#e4ebf5;border-left:2px solid #365c91;"),
      themed(".v09-dl-status", "color:#5b6472;"),
      themed(".v09-dl-status.is-calm", "color:#4a607a;"),
      themed(".v09-dl-status.is-warn", "color:#9a671f;"),
      themed(".v09-dl-status.is-ok", "color:#2f6e52;"),
      themed(".v09-dl-weekbar", "background:#eef1f6;border:1px solid rgba(29,34,44,.08);border-radius:12px;padding:6px;"),
      themed(".v09-dl-weekday", "background:#f6f7f9;border:1px solid rgba(29,34,44,.10);color:#3b4350;"),
      themed(".v09-dl-weekday.is-selected", "background:#365c91;border-color:#365c91;color:#f4f7fc;"),
      themed(".v09-dl-director-bar", "background:#f6f7f9;border:1px solid rgba(29,34,44,.10);color:#1d222c;"),
      themed(".v09-dl-dirbar-dot", "background:#7a828f;"),
      themed(".v09-dl-dirbar-dot.is-active", "background:#365c91;box-shadow:0 0 0 3px rgba(54,92,145,.14);"),
      themed(".v09-dl-dirbar-dot.is-fallback", "background:#64748b;"),
      themed(".v09-dl-dirbar-state", "color:#1d222c;"),
      themed(".v09-dl-dirbar-sub", "color:#5b6472;"),
      themed(".v09-dl-director-tag", "color:#5b6472;background:#e9edf3;border:1px solid rgba(29,34,44,.10);"),
      themed(".v09-dl-director-tag.is-llm", "color:#365c91;background:rgba(54,92,145,.10);border-color:rgba(54,92,145,.22);"),
      themed(".v09-dl-props-lead", "color:#5b6472;"),
      themed(".v09-dl-prop-chip", "color:#3b4350;background:#e9edf3;border:1px solid rgba(29,34,44,.10);"),
      themed(".v09-dl-prop-chip:hover", "color:#1d222c;background:#dde7f5;border-color:rgba(54,92,145,.34);"),
      themed(".v09-dl-src-badge", "color:#5b6472;background:#e9edf3;border:1px solid rgba(29,34,44,.10);"),
      themed(".v09-dl-src-badge.is-llm", "color:#365c91;background:rgba(54,92,145,.12);border-color:rgba(54,92,145,.26);"),
      themed(".v09-dl-src-badge.is-fallback", "color:#4b5563;background:rgba(100,116,139,.10);border-color:rgba(100,116,139,.22);"),
      themed(".v09-dl-elastic-row", "background:#f6f7f9;border:1px solid rgba(29,34,44,.08);color:#5b6472;"),
      themed(".v09-dl-elastic-row em", "color:#5b6472;"),
      themed(".v09-dl-elastic-row b", "color:#1d222c;"),
      themed(".v09-dl-traces-row", "border-top:1px solid rgba(29,34,44,.08);color:#5b6472;"),
      themed(".v09-dl-traces-lead", "color:#5b6472;"),
      themed(".v09-dl-traces-text", "color:#1d222c;")
    ];

    var sparkCss = [
      "#v09DailyLivingStageHost .v09-dl-spark-bar{display:flex;flex-wrap:wrap;align-items:center;gap:6px;margin-top:10px;}",
      "#v09DailyLivingStageHost .v09-dl-spark-pill{display:inline-flex;align-items:center;gap:5px;max-width:100%;font:inherit;font-size:11px;line-height:1.45;color:var(--text-2,var(--fg-2,#c8cdd6));background:var(--surface-2,var(--card-2,#1f222a));border:1px solid var(--border-subtle,var(--line,rgba(236,238,242,.09)));border-radius:999px;padding:3px 10px;overflow-wrap:anywhere;text-align:left;}",
      "#v09DailyLivingStageHost .v09-dl-spark-pill b{font-weight:500;color:var(--text-1,var(--fg,#eceef2));}",
      "#v09DailyLivingStageHost .v09-dl-spark-pill.is-arc{cursor:pointer;appearance:none;-webkit-appearance:none;color:var(--text-1,var(--fg,#d8e4f5));background:rgba(54,92,145,.18);border-color:rgba(125,166,219,.26);transition:border-color .15s ease,background .15s ease,color .15s ease;}",
      "#v09DailyLivingStageHost .v09-dl-spark-pill.is-arc:hover{color:#eceef2;background:rgba(54,92,145,.30);border-color:rgba(125,166,219,.46);}",
      "#v09DailyLivingStageHost .v09-dl-spark-pill.is-dream{color:#c5d0e0;background:rgba(125,166,219,.10);border-color:rgba(125,166,219,.20);}",
      "#v09DailyLivingStageHost .v09-dl-spark-pill.is-chalk{color:var(--text-2,var(--fg-2,#c8cdd6));background:var(--surface-1,var(--card,#15171c));border-color:var(--border-subtle,var(--line,rgba(236,238,242,.09)));}",
      "#v09DailyLivingStageHost .v09-dl-spark-pill.is-chalk.is-rainy-bag{color:#e6cfa8;background:rgba(201,166,107,.14);border-color:rgba(201,166,107,.34);}",
      "#v09DailyLivingStageHost .v09-dl-spark-tag{display:inline-flex;align-items:center;font-size:10px;line-height:1.3;border-radius:999px;padding:1px 6px;color:#e6cfa8;background:rgba(201,166,107,.18);border:1px solid rgba(201,166,107,.32);white-space:nowrap;}",
      themed(".v09-dl-spark-pill", "color:var(--text-2,var(--fg-2,#4a5363));background:var(--surface-2,var(--card-2,#e9edf3));border:1px solid var(--border-subtle,var(--line,rgba(29,34,44,.10)));"),
      themed(".v09-dl-spark-pill b", "color:var(--text-1,var(--fg,#1d222c));"),
      themed(".v09-dl-spark-pill.is-arc", "color:#2c4d7c;background:rgba(54,92,145,.09);border-color:rgba(54,92,145,.24);"),
      themed(".v09-dl-spark-pill.is-arc:hover", "color:#1d222c;background:rgba(54,92,145,.16);border-color:rgba(54,92,145,.40);"),
      themed(".v09-dl-spark-pill.is-dream", "color:#365070;background:rgba(54,92,145,.07);border-color:rgba(54,92,145,.18);"),
      themed(".v09-dl-spark-pill.is-chalk", "color:var(--text-2,var(--fg-2,#4a5363));background:var(--surface-1,var(--card,#f6f7f9));border-color:var(--border-subtle,var(--line,rgba(29,34,44,.10)));"),
      themed(".v09-dl-spark-pill.is-chalk.is-rainy-bag", "color:#8c6239;background:rgba(166,123,77,.12);border-color:rgba(166,123,77,.30);"),
      themed(".v09-dl-spark-tag", "color:#8c6239;background:rgba(166,123,77,.14);border-color:rgba(166,123,77,.28);"),
      "#v09DailyLivingStageHost .v09-dl-compact-head{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;background:#181a20;border:1px solid rgba(236,238,242,.08);border-radius:14px;padding:10px 14px;}",
      "#v09DailyLivingStageHost .v09-dl-compact-copy{display:flex;align-items:baseline;gap:8px;flex-wrap:wrap;min-width:0;flex:1 1 260px;}",
      "#v09DailyLivingStageHost .v09-dl-compact-copy strong{font-size:12px;font-weight:600;color:#eceef2;white-space:nowrap;}",
      "#v09DailyLivingStageHost .v09-dl-compact-copy span{font-size:12px;color:#b9c0ca;overflow-wrap:anywhere;}",
      "#v09DailyLivingStageHost .v09-dl-master-body{display:none;flex-direction:column;gap:12px;}",
      "#v09DailyLivingStageHost .v09-dl-master-body.is-open{display:flex;}",
      themed(".v09-dl-compact-head", "background:#f6f7f9;border:1px solid rgba(29,34,44,.10);"),
      themed(".v09-dl-compact-copy strong", "color:#1d222c;"),
      themed(".v09-dl-compact-copy span", "color:#4a5363;")
    ];

    var css = darkCss.concat(lightCss, sparkCss).join("\n");
    var style = document.createElement("style");
    style.id = STYLE_ID;
    style.textContent = css;
    (document.head || document.documentElement).appendChild(style);
  }

  /* ---------- 渲染 ---------- */

  function captureDraft(host) {
    // 服务端真实作息还没到达前，页面里只有 07:00 / 23:00 的本地兜底，
    // 此时绝不能把兜底值写回草稿；已到达后也只从 onHostInput 捕获用户改过的作息时刻。
    if (!host || !state.hasServerDoc) return;
    var fields = host.querySelectorAll("[data-dl-field]");
    for (var i = 0; i < fields.length; i++) {
      var f = fields[i];
      var key = f.getAttribute("data-dl-field");
      if (!key || key === "wake_hhmm" || key === "sleep_hhmm" || key === "weekend_wake_hhmm") continue;
      if (f.type === "checkbox") state.draft[key] = f.checked ? "1" : "";
      else state.draft[key] = f.value;
    }
  }

  function draftVal(key, fallback) {
    var v = state.draft[key];
    return (typeof v === "string" && v !== "") ? v : (fallback || "");
  }

  function elasticSourceKind(rawSource) {
    var source = str(rawSource).toLowerCase();
    if (source === "llm" || source === "llm_plan" || source === "llm_replan") return "llm";
    if (source === "local_fallback") return "local_fallback";
    return "";
  }

  function renderElasticSourceBadge(rawSource) {
    var source = elasticSourceKind(rawSource);
    if (source === "llm") {
      return '<span class="v09-dl-src-badge is-llm" data-dl-source="llm">外接自主</span>';
    }
    if (source === "local_fallback") {
      return '<span class="v09-dl-src-badge is-fallback" data-dl-source="local_fallback">本地轻兜底</span>';
    }
    return "";
  }

  function renderTrack(items) {
    var html = "";
    for (var i = 0; i < items.length; i++) {
      var it = items[i];
      var s = it.slot;
      var tipExtra = s.detail_cn || s.location_cn || "";
      var tip = s.start_hhmm + " - " + s.end_hhmm + (tipExtra ? " · " + tipExtra : "");
      var srcBadge = renderElasticSourceBadge(s.source);
      html += '<button type="button" class="v09-dl-chip is-' + safeEsc(it.status) + '" data-dl-slot-idx="' + i +
        '" aria-pressed="' + (state.selectedSlotIdx === i ? "true" : "false") + '" title="' +
        safeEsc(tip) + '">' +
        "<b>" + safeEsc(s.label_cn) + "</b><em>" + safeEsc(s.start_hhmm) + "</em>" +
        srcBadge + "</button>";
    }
    return html;
  }

  function slotStatusText(status) {
    if (status === "done") return "已过";
    if (status === "active") return "此刻进行中";
    return "稍后安排";
  }

  // mealForSlot 把时间轨上的早饭 / 午饭 / 晚饭对到今日餐食里的真实菜品；
  // 没有同名时段时优先取正在进行的一份，再退到晚饭或最后一份，保证详情不空着。
  function mealForSlot(doc, slot) {
    var meals = todayMealsOf(doc);
    if (!meals.length) return null;
    var label = String((slot && slot.label_cn) || "");
    var want = "";
    if (/早/.test(label)) want = "早";
    else if (/午/.test(label) && !/午休/.test(label)) want = "午";
    else if (/晚|夜/.test(label)) want = "晚";
    var i;
    if (want) {
      for (i = 0; i < meals.length; i++) {
        if (meals[i].slot === want) return meals[i];
      }
    }
    for (i = 0; i < meals.length; i++) {
      if (meals[i].status === "active") return meals[i];
    }
    for (i = meals.length - 1; i >= 0; i--) {
      if (meals[i].slot === "晚") return meals[i];
    }
    return meals[meals.length - 1];
  }

  function mealDishText(m) {
    if (!m || !m.dish_cn) return "";
    return m.flavor_note_cn ? (m.dish_cn + "（" + m.flavor_note_cn + "）") : m.dish_cn;
  }

  // renderSlotDetail 在时间轨下方展开被选中的那一段：时间段、状态、地点、课程与对应餐食，
  // 全部来自已经拿到的快照，不发起任何额外请求。
  function renderSlotDetail(doc) {
    var items = (state.timeline && state.timeline.items) || [];
    var idx = state.selectedSlotIdx;
    if (idx < 0 || idx >= items.length) return "";
    var it = items[idx] || {};
    var s = it.slot || {};
    var status = it.status || "upcoming";
    var srcBadge = renderElasticSourceBadge(s.source);
    var html = '<div class="v09-dl-slot-detail" aria-live="polite">' +
      '<div class="v09-dl-slot-detail-top">' +
      '<span class="v09-dl-slot-time">' + safeEsc(String(s.start_hhmm || "") + " - " + String(s.end_hhmm || "")) + "</span>" +
      '<span style="display:inline-flex;align-items:center;gap:6px">' + srcBadge +
      '<span class="v09-dl-slot-badge is-' + safeEsc(status) + '">' + safeEsc(slotStatusText(status)) + "</span></span></div>" +
      '<div class="v09-dl-slot-label">' + safeEsc(s.label_cn || "这一段安排") + "</div>";
    if (s.location_cn) {
      html += '<div class="v09-dl-slot-row"><i>地点</i><b>' + safeEsc(s.location_cn) + "</b></div>";
    }
    if (s.course_title) {
      html += '<div class="v09-dl-slot-row"><i>课程</i><b>《' + safeEsc(s.course_title) + "》</b></div>";
    }
    if (s.kind === "eating" || s.kind === "cooking_prep") {
      var dish = mealDishText(mealForSlot(doc, s));
      if (dish) {
        html += '<div class="v09-dl-slot-row"><i>餐食</i><b>' + safeEsc(dish) + "</b></div>";
      }
    }
    html += "</div>";
    return html;
  }

  // habitPills 只把长期作息里温和可见的几件事写成小胶囊，
  // 不显示任何分数、等级或催促式提醒。
  function habitPills(doc) {
    var h = (doc && doc.rhythm_habits && typeof doc.rhythm_habits === "object") ? doc.rhythm_habits : null;
    if (!h) return "";
    var html = "";
    var streak = num(h.active_streak_days, 0) || num(h.study_streak_days, 0);
    if (streak >= 2) html += '<span class="v09-dl-pill is-habit">连续规律作息 ' + safeEsc(String(Math.round(streak))) + " 天</span>";
    var treat = firstStr(h, ["favorite_treat_cn"]);
    if (treat) html += '<span class="v09-dl-pill is-habit">常带点心 ' + safeEsc(treat) + "</span>";
    if (firstStr(h, ["meals_regular_cn"]) === "三餐规律") html += '<span class="v09-dl-pill is-habit">三餐规律</span>';
    return html;
  }

  function renderVitals(v, doc) {
    var fullnessText = v.fullness != null ? pctText(v.fullness) : (v.fullness_cn || "适中");
    var treatsCount = num(v.treats, 0);
    var energyHtml = v.energy != null
      ? ('<span class="v09-dl-pill">精力 <b>' + safeEsc(pctText(v.energy)) + "</b></span>")
      : (treatsCount > 0 ? ('<span class="v09-dl-pill">今日带吃的 <b>' + safeEsc(String(treatsCount)) + " 次</b></span>") : "");
    var sleepText = v.sleepiness != null ? pctText(v.sleepiness) : (v.sleepiness_cn || "清醒");
    var blkDone = num(v.blocks_done, 0);
    var blkTotal = num(v.blocks_total, 0);
    var schedText = blkTotal > 0 ? (String(blkDone) + "/" + String(blkTotal) + " 项") : "今日留白";
    var sickHtml = (doc && doc.sick_leave_rest === true)
      ? '<span class="v09-dl-pill is-sick">病假休养中 · 免出门安排</span>'
      : "";
    return '<span class="v09-dl-pill">饱腹感 <b>' + safeEsc(fullnessText) + "</b></span>" +
      energyHtml +
      '<span class="v09-dl-pill">困意 <b>' + safeEsc(sleepText) + "</b></span>" +
      '<span class="v09-dl-pill">今日三餐 <b>' + safeEsc(String(num(v.meals, 0))) + "/3</b></span>" +
      '<span class="v09-dl-pill">安排进度 <b>' + safeEsc(schedText) + "</b></span>" +
      sickHtml +
      habitPills(doc);
  }

  function renderOutfitMeals(doc) {
    var weather = weatherOutfitOf(doc);
    var meals = todayMealsOf(doc);
    if (!weather && !meals.length) return "";
    var html = '<div class="v09-dl-strip" aria-label="今日穿搭与餐食">';
    if (weather) {
      var bits = [];
      if (weather.weather_cn) bits.push(weather.weather_cn);
      if (weather.temperature_band_cn) bits.push(weather.temperature_band_cn);
      if (weather.outfit_cn) bits.push(weather.outfit_cn);
      var line = bits.join(" · ");
      if (weather.carry_items_cn) line += (line ? " · " : "") + "随身：" + weather.carry_items_cn;
      html += '<div class="v09-dl-strip-row"><span class="v09-dl-strip-label">今日穿搭</span>' +
        '<span class="v09-dl-strip-text">' + safeEsc(line || "穿得刚刚好") + "</span>";
      if (weather.umbrella_needed) html += '<span class="v09-dl-umbrella">记得带伞</span>';
      html += "</div>";
    }
    if (meals.length) {
      html += '<div class="v09-dl-strip-row"><span class="v09-dl-strip-label">今日餐食</span></div>' +
        '<div class="v09-dl-meals">';
      for (var i = 0; i < meals.length; i++) {
        var m = meals[i];
        var cls = "v09-dl-meal";
        if (m.status === "active") cls += " is-active";
        else if (m.status === "done") cls += " is-done";
        html += '<span class="' + cls + '">' +
          (m.slot ? "<i>" + safeEsc(m.slot) + "</i>" : "") +
          "<b>" + safeEsc(m.dish_cn) + "</b>" +
          (m.flavor_note_cn ? "<em>" + safeEsc(m.flavor_note_cn) + "</em>" : "") +
          "</span>";
      }
      html += "</div>";
    }
    html += "</div>";
    return html;
  }

  function renderJournal(doc) {
    var rows = journalOf(doc);
    var yest = yesterdaySummaryOf(doc);
    if (!rows.length && !yest) return "";
    var body = "";
    if (rows.length) {
      var lines = [];
      for (var i = 0; i < rows.length; i++) {
        var r = rows[i];
        lines.push('<div class="v09-dl-journal-row">' +
          (r.time ? "<em>" + safeEsc(r.time) + "</em>" : "") +
          "<span><b>" + safeEsc(r.title_cn || r.detail_cn) + "</b>" +
          (r.title_cn && r.detail_cn ? '<span class="v09-dl-journal-detail">' + safeEsc(r.detail_cn) + "</span>" : "") +
          "</span></div>");
      }
      body += '<div class="v09-dl-journal">' + lines.join("") + "</div>";
    } else {
      body += '<div class="v09-dl-empty">今天的手账还没写下来。</div>';
    }
    if (yest) body += '<div class="v09-dl-yesterday">昨天 · ' + safeEsc(yest) + "</div>";
    return '<details class="v09-dl-fold is-mini"' + (state.journalOpen ? " open" : "") + ">" +
      '<summary><span>今日生活手账</span><span class="v09-dl-fold-meta">' +
      safeEsc(String(rows.length)) + " 条记录</span></summary>" +
      '<div class="v09-dl-fold-body">' + body + "</div></details>";
  }

  function actionCard(opts) {
    var cls = "v09-dl-act" + (opts.primary ? " is-primary" : "");
    return '<section class="' + cls + '" data-dl-card="' + safeEsc(opts.key) + '">' +
      '<div class="v09-dl-act-head"><span class="v09-dl-act-title">' + safeEsc(opts.title) + "</span>" +
      '<span class="v09-dl-act-hint">' + safeEsc(opts.hint) + "</span></div>" +
      opts.body + "</section>";
  }

  function noteInput(key, placeholder) {
    return '<input class="v09-dl-grow" type="text" maxlength="80" data-dl-field="' + key + '" placeholder="' +
      safeEsc(placeholder) + '" value="' + safeEsc(draftVal(key, "")) + '">';
  }

  function renderActions(kind, busy) {
    var dis = busy ? " disabled" : "";
    var doc = state.doc || {};
    var weather = weatherOutfitOf(doc);
    var umbrellaNeeded = !!(weather && weather.umbrella_needed);
    var awayNow = isAwayNow(doc, kind);
    var outingPrimary = umbrellaNeeded || awayNow;

    var meal = actionCard({
      key: "meal",
      title: "给 TA 带份吃的",
      hint: "放在桌边就走，不打扰",
      primary: kind !== "sleeping" && kind !== "afternoon_nap",
      body:
        '<div class="v09-dl-presets">' +
        MEAL_PRESETS.map(function (p) {
          return '<button class="v09-dl-preset" type="button" data-dl-preset="' + safeEsc(p) + '" aria-pressed="' +
            (state.preset === p ? "true" : "false") + '">' + safeEsc(p) + "</button>";
        }).join("") +
        "</div>" +
        '<div class="v09-dl-row"><input class="v09-dl-grow" type="text" maxlength="30" data-dl-field="custom_treat" placeholder="或自己写想带的吃的，如热豆浆" value="' +
        safeEsc(draftVal("custom_treat", "")) + '"></div>' +
        '<div class="v09-dl-row">' + noteInput("meal_note", "想附带的一句话，可以不写") +
        '<button class="v09-dl-btn" type="button" data-dl-act="bring_meal"' + dis + ">带过去</button></div>"
    });

    var outing = actionCard({
      key: "outing",
      title: "出门贴心提醒",
      hint: outingPrimary ? "出门前或正忙着时留一句，方便看" : "等 TA 要出门时能看到",
      primary: outingPrimary,
      body:
        '<div class="v09-dl-row">' + noteInput("outing_note", "叮嘱一句带伞、添衣或慢慢走") + "</div>" +
        '<div class="v09-dl-row">' +
        '<label class="v09-dl-check"><input type="checkbox" data-dl-field="remind_umbrella"' +
        (draftVal("remind_umbrella", "") === "1" ? " checked" : "") + ">顺便提醒带伞</label>" +
        '<button class="v09-dl-btn" type="button" data-dl-act="outing_note"' + dis + ">留句提醒</button></div>"
    });

    var sleep = actionCard({
      key: "sleep",
      title: "轻手轻脚掖被角 / 留句醒来再看",
      hint: kind === "sleeping" || kind === "afternoon_nap" ? "TA 正睡着，不会吵醒" : "等 TA 醒来会看到",
      primary: kind === "sleeping" || kind === "afternoon_nap",
      body:
        '<div class="v09-dl-row">' + noteInput("sleep_note", "写一句醒来再看的话") +
        '<button class="v09-dl-btn" type="button" data-dl-act="sleep_note"' + dis + ">留在枕边</button></div>"
    });

    var returnCard = actionCard({
      key: "class",
      title: "回来再看的小纸条",
      hint: awayNow ? "忙完回来进门会看到" : "放到桌面显眼处",
      primary: awayNow,
      body:
        '<div class="v09-dl-row">' + noteInput("return_note", "写一句回来或忙完再看的话") +
        '<button class="v09-dl-btn" type="button" data-dl-act="return_note"' + dis + ">留在桌上</button></div>"
    });

    var company = actionCard({
      key: "study",
      title: "安静陪一会儿",
      hint: kind === "focused_home" || kind === "studying" || kind === "library_study" ? "不出声，只把热饮放在旁边" : "等 TA 坐下来时安静陪着",
      primary: kind === "focused_home" || kind === "studying" || kind === "library_study",
      body:
        '<div class="v09-dl-row">' +
        '<select data-dl-field="study_duration" aria-label="陪伴时长">' +
        [20, 30, 45, 60].map(function (m) {
          var cur = draftVal("study_duration", "30");
          return '<option value="' + m + '"' + (String(m) === String(cur) ? " selected" : "") + ">" + m + " 分钟</option>";
        }).join("") +
        "</select>" +
        '<button class="v09-dl-btn" type="button" data-dl-act="quiet_company"' + dis + ">安静陪着</button></div>" +
        '<div class="v09-dl-row">' + noteInput("study_note", "轻声留一句（选填，如：我在旁边陪着）") + "</div>"
    });

    var order = [meal, outing, returnCard, company, sleep];
    if (kind === "sleeping" || kind === "afternoon_nap") order = [sleep, outing, meal, company, returnCard];
    else if (awayNow) order = [outing, returnCard, meal, company, sleep];
    else if (kind === "focused_home" || kind === "studying") order = [company, outing, meal, sleep, returnCard];
    return order.join("");
  }

  function renderNotes(notes) {
    if (!notes.length) return '<div class="v09-dl-notes"><div class="v09-dl-empty">还没有留过小纸条，想说的话可以从上面开始。</div></div>';
    return '<div class="v09-dl-notes">' + notes.map(function (n) {
      return '<div class="v09-dl-note"><span>' + safeEsc(n.text) + "</span>" +
        "<em>" + safeEsc(n.kind) + (n.at ? " · " + safeEsc(n.at) : "") + "</em></div>";
    }).join("") + "</div>";
  }

  // 一周 7 天的开放式速览条：只统计真实安排与留白，不贴学生默认角标。
  function renderWeekBar(week, weekday) {
    var html = '<div class="v09-dl-weekbar" role="tablist" aria-label="每周安排速览">';
    for (var i = 0; i < WEEKDAYS.length; i++) {
      var day = WEEKDAYS[i];
      var count = (week[day] || []).length;
      var selected = day === weekday;
      html += '<button class="v09-dl-weekday' + (selected ? " is-selected" : "") + '" type="button" role="tab" data-dl-weekday="' +
        safeEsc(day) + '" aria-pressed="' + (selected ? "true" : "false") + '" aria-selected="' + (selected ? "true" : "false") + '">' +
        "<b>" + safeEsc(day.slice(1)) + "</b>" +
        "<em>" + (count ? safeEsc(count + "项") : "留白") + "</em>" +
        "</button>";
    }
    return html + "</div>";
  }

  function renderSchedule(week, weekday, busy) {
    var dis = busy ? " disabled" : "";
    var blocks = week[weekday] || [];
    var list = blocks.length
      ? blocks.map(function (b, idx) {
        var time = (b.start_hm || "") + (b.end_hm ? " - " + b.end_hm : "");
        var primLabel = PRIMITIVE_LABELS[b.primitive] || "日程安排";
        var srcBadge = renderElasticSourceBadge(b.source);
        return '<div class="v09-dl-course"><em>' + safeEsc(time || "待定") + "</em>" +
          "<span>" + safeEsc(b.title_cn) + "</span>" +
          srcBadge +
          '<span class="v09-dl-prim-badge">' + safeEsc(primLabel) + "</span>" +
          "<em>" + safeEsc(b.location_cn || "地点待定") + "</em>" +
          '<button class="v09-dl-btn ghost" type="button" data-dl-act="remove_block" data-block-idx="' + idx + '"' + dis + ">移除</button></div>";
      }).join("")
      : '<div class="v09-dl-empty">这一天默认自在留白，想加固定班次、专注工作或出门安排可以随时添上。</div>';

    var curPrim = draftVal("block_primitive", "engaged_away");
    return '<div>' + renderWeekBar(week, weekday) +
      '<div class="v09-dl-sub">每周常规安排（完全开放，支持夜班跨午夜时段，也允许某几天全天留白）</div>' +
      '<div class="v09-dl-row" style="margin-bottom:8px">' +
      '<select data-dl-field="weekday" id="v09DlWeekday" aria-label="选择星期">' +
      WEEKDAYS.map(function (d) {
        return '<option value="' + d + '"' + (d === weekday ? " selected" : "") + ">" + d + "</option>";
      }).join("") +
      "</select>" +
      '<span class="v09-dl-sub" style="margin:0">共 ' + blocks.length + " 项</span>" +
      '<button class="v09-dl-btn ghost" type="button" data-dl-act="day_off_today"' + dis + '>今日临时放假</button>' +
      '<button class="v09-dl-btn ghost" type="button" data-dl-act="clear_override_today"' + dis + '>恢复常规安排</button>' +
      "</div>" + list +
      '<div class="v09-dl-presets" aria-label="常用日程快填">' +
      BLOCK_PRESETS.map(function (p, idx) {
        return '<button class="v09-dl-preset is-course" type="button" data-dl-block-preset="' + idx + '">' +
          safeEsc(p.title) + "</button>";
      }).join("") +
      "</div>" +
      '<div class="v09-dl-row" style="margin-top:6px">' +
      '<input class="v09-dl-grow" type="text" maxlength="40" data-dl-field="block_title" placeholder="做什么（如上班办公、画稿、夜班、练琴）" value="' + safeEsc(draftVal("block_title", "")) + '">' +
      '<select data-dl-field="block_primitive" aria-label="活动场景">' +
      Object.keys(PRIMITIVE_LABELS).map(function (pk) {
        return '<option value="' + safeEsc(pk) + '"' + (curPrim === pk ? " selected" : "") + ">" + safeEsc(PRIMITIVE_LABELS[pk]) + "</option>";
      }).join("") +
      "</select>" +
      '<input type="time" data-dl-field="block_start" value="' + safeEsc(draftVal("block_start", "09:30")) + '" aria-label="开始时间">' +
      '<input type="time" data-dl-field="block_end" value="' + safeEsc(draftVal("block_end", "18:00")) + '" aria-label="结束时间">' +
      '<input type="text" maxlength="40" data-dl-field="block_place" placeholder="地点" style="width:96px" value="' + safeEsc(draftVal("block_place", "")) + '">' +
      '<button class="v09-dl-btn" type="button" data-dl-act="add_block"' + dis + ">添加安排</button></div></div>";
  }

  function renderRhythm(rhythm, busy) {
    var dis = busy ? " disabled" : "";
    return '<div><div class="v09-dl-sub">作息习惯（支持晚睡或夜班白天补觉，如 09:00 睡、17:00 起）</div><div class="v09-dl-row">' +
      '<label class="v09-dl-sub" style="margin:0">起床</label>' +
      '<input type="time" data-dl-field="wake_hhmm" value="' + safeEsc(draftVal("wake_hhmm", rhythm.wake_hhmm)) + '" aria-label="工作日起床时间">' +
      '<label class="v09-dl-sub" style="margin:0">睡觉</label>' +
      '<input type="time" data-dl-field="sleep_hhmm" value="' + safeEsc(draftVal("sleep_hhmm", rhythm.sleep_hhmm)) + '" aria-label="睡觉时间">' +
      '<label class="v09-dl-sub" style="margin:0">周末起床</label>' +
      '<input type="time" data-dl-field="weekend_wake_hhmm" value="' + safeEsc(draftVal("weekend_wake_hhmm", rhythm.weekend_wake_hhmm)) + '" aria-label="周末起床时间">' +
      '<button class="v09-dl-btn" type="button" data-dl-act="save_rhythm"' + dis + ">保存作息</button>" +
      "</div></div>";
  }

  var PROP_DRAWER_BY_PREFIX = {
    somatic: "homeSomaticDrawer",
    kitchen: "homeV03EmbodiedDrawer",
    neighborhood: "homeV04YardDrawer",
    craft: "homeCurioTrioDrawer",
    workbench: "homeCurioTrioDrawer",
    ecology: "homeV03EcologyDrawer",
    tension: "homeEmotionTensionDrawer"
  };

  function openModelSettingsNav() {
    if (typeof global.navGo === "function") {
      global.navGo("settings:model", "nav");
      return;
    }
    if (typeof document !== "undefined" && document.querySelector) {
      var subBtn = document.querySelector('[data-subnav="settings:model"]');
      if (subBtn && typeof subBtn.click === "function") {
        subBtn.click();
      }
    }
  }

  function openPropTarget(propRef) {
    var ref = str(propRef).toLowerCase();
    var prefix = ref.indexOf(":") >= 0 ? ref.split(":")[0] : ref;
    if (prefix === "world") {
      var colBtn = $("v09CollapseBtn");
      if (colBtn && colBtn.getAttribute("aria-expanded") === "false") {
        try { colBtn.click(); } catch (e) {}
      }
      var shelf = document.querySelector("#v09CardWorldShelf") || $("homeV09LivingAgencyStrip");
      if (shelf) {
        var sp = shelf.parentElement;
        while (sp) {
          if (sp.tagName === "DETAILS") sp.open = true;
          sp = sp.parentElement;
        }
        if (shelf.scrollIntoView) {
          try { shelf.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch (e) {}
        }
      }
      return;
    }
    var drawerId = PROP_DRAWER_BY_PREFIX[prefix] || "homeLivingTracesDrawer";
    if (typeof global.v05OpenMappedDrawer === "function") {
      global.v05OpenMappedDrawer(drawerId);
      return;
    }
    var dr = $(drawerId);
    if (dr) {
      dr.classList.add("open");
      var p = dr.parentElement;
      while (p) {
        if (p.tagName === "DETAILS") p.open = true;
        p = p.parentElement;
      }
      if (dr.scrollIntoView) {
        try { dr.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch (e) {}
      }
    }
  }

  function humanizeModelSlug(raw) {
    var s = str(raw);
    if (!s) return "";
    if (/^(open-director-qa|mock[-_]|test[-_]|qa[-_]|dummy[-_]|local[-_]fallback)/i.test(s)) {
      return "";
    }
    return s;
  }

  function renderDirectorTopBar(doc, busy) {
    var dis = busy ? " disabled" : "";
    var ctl = llmControlOf(doc);
    var cleanModel = humanizeModelSlug(ctl.model_available);
    var dotCls = "v09-dl-dirbar-dot";
    var stateText = "";
    var subText = "";
    if (!ctl.configured) {
      dotCls += " is-unconfigured";
      stateText = "未配置外接模型";
      subText = "本地规律轻兜底";
    } else if (ctl.enabled) {
      dotCls += " is-active";
      var modelName = cleanModel || "已就绪";
      stateText = "外接模型自主排程 · " + modelName;
      subText = String(ctl.calls_today) + "/3 次今日额度";
    } else {
      dotCls += " is-fallback";
      stateText = "本地规律轻兜底";
      subText = cleanModel ? ("已配 " + cleanModel) : "自主微调已暂停";
    }
    var toggleLabel = ctl.enabled ? "暂停自主排程" : "启用自主排程";
    var settingsBtn = !ctl.configured
      ? '<button class="v09-dl-btn ghost v09-dl-dirbar-btn" type="button" data-dl-act="open_model_settings">前往模型设置</button>'
      : "";
    return '<div class="v09-dl-director-bar" id="v09DlDirectorBar" role="region" aria-label="自主日程调度状态">' +
      '<div class="v09-dl-dirbar-main">' +
        '<span class="' + dotCls + '" aria-hidden="true"></span>' +
        '<span class="v09-dl-dirbar-state">' + safeEsc(stateText) + "</span>" +
        (subText ? '<span class="v09-dl-dirbar-sub">' + safeEsc(subText) + "</span>" : "") +
      "</div>" +
      '<div class="v09-dl-dirbar-actions">' +
        '<button class="v09-dl-btn ghost v09-dl-dirbar-btn" type="button" data-dl-act="toggle_llm_enabled"' + dis + ">" +
          safeEsc(toggleLabel) + "</button>" +
        settingsBtn +
      "</div>" +
    "</div>";
  }

  function renderElasticScheduleRows(doc) {
    var rows = [];
    var seen = {};
    var items = (state.timeline && state.timeline.items) || [];
    var i;
    for (i = 0; i < items.length; i++) {
      var s = items[i] && items[i].slot;
      if (!s) continue;
      var sk = elasticSourceKind(s.source);
      if (!sk) continue;
      var key = s.start_hhmm + "|" + s.end_hhmm + "|" + s.label_cn;
      if (seen[key]) continue;
      seen[key] = 1;
      rows.push({
        start: s.start_hhmm,
        end: s.end_hhmm,
        label: s.label_cn,
        place: s.location_cn || "",
        source: sk
      });
    }
    var dayPlan = (doc && doc.llm_day_plan && typeof doc.llm_day_plan === "object") ? doc.llm_day_plan : {};
    var planBlocks = Array.isArray(dayPlan.blocks) ? dayPlan.blocks : [];
    for (i = 0; i < planBlocks.length; i++) {
      var pb = planBlocks[i];
      if (!pb || typeof pb !== "object") continue;
      var pTitle = firstStr(pb, ["title_cn", "label_cn", "title"]);
      var pStart = firstStr(pb, ["start_hm", "start_hhmm", "start"]);
      var pEnd = firstStr(pb, ["end_hm", "end_hhmm", "end"]);
      if (!pTitle || !pStart) continue;
      var pKey = pStart + "|" + pEnd + "|" + pTitle;
      if (seen[pKey]) continue;
      seen[pKey] = 1;
      rows.push({
        start: pStart,
        end: pEnd,
        label: pTitle,
        place: firstStr(pb, ["location_cn", "place_cn"]),
        source: elasticSourceKind(pb.source) || "llm"
      });
    }
    if (!rows.length) return "";
    return '<div class="v09-dl-elastic-list" aria-label="今日弹性日程片段">' +
      rows.map(function (r) {
        var span = r.start + (r.end ? " - " + r.end : "");
        return '<div class="v09-dl-elastic-row">' +
          "<em>" + safeEsc(span) + "</em>" +
          "<b>" + safeEsc(r.label) + "</b>" +
          (r.place ? "<em>" + safeEsc(r.place) + "</em>" : "") +
          renderElasticSourceBadge(r.source) +
          "</div>";
      }).join("") +
      "</div>";
  }

  function renderLlmDirector(doc, busy) {
    var dis = busy ? " disabled" : "";
    var ctl = llmControlOf(doc);
    var dayPlan = (doc && doc.llm_day_plan && typeof doc.llm_day_plan === "object") ? doc.llm_day_plan : {};
    var thought = ctl.last_decision_cn || firstStr(dayPlan, ["thought_cn"]);
    var cleanModel = humanizeModelSlug(ctl.model_available);
    var modelLabel = ctl.configured ? (cleanModel || "已配置外接模型") : "未配置外接模型";
    var jumpBtn = !ctl.configured
      ? '<button class="v09-dl-btn ghost" type="button" data-dl-act="open_model_settings">前往模型设置</button>'
      : "";
    return '<div class="v09-dl-llm-box" aria-label="自主生活微调调度">' +
      '<div class="v09-dl-llm-head">' +
        '<div><div class="v09-dl-sub" style="margin:0">大模型自主生活微调（可选开关 · 绝不读取私密记录）</div></div>' +
        '<div class="v09-dl-llm-badges">' +
          '<span class="v09-dl-badge' + (ctl.enabled ? " is-on" : "") + '">' + (ctl.enabled ? "已开启自主微调" : "默认关闭 · 纯本地作息") + "</span>" +
          '<span class="v09-dl-badge">' + safeEsc(modelLabel) + "</span>" +
          '<span class="v09-dl-badge">' + safeEsc(String(ctl.calls_today) + "/3 次今日额度") + "</span>" +
        "</div>" +
      "</div>" +
      '<div class="v09-dl-row">' +
        '<button class="v09-dl-btn' + (ctl.enabled ? " ghost" : "") + '" type="button" data-dl-act="toggle_llm_enabled"' + dis + ">" +
          (ctl.enabled ? "暂停大模型调度" : "开启大模型调度") + "</button>" +
        jumpBtn +
        '<label class="v09-dl-check"><input type="checkbox" data-dl-act="toggle_llm_auto"' +
          (ctl.auto_daily_plan ? " checked" : "") + dis + ">每天自动在空档里微调一次</label>" +
        '<label class="v09-dl-check"><input type="checkbox" data-dl-act="toggle_llm_veg"' +
          (ctl.veg_friendly_default ? " checked" : "") + dis + ">餐饮默认偏素食 / 蛋奶</label>" +
      "</div>" +
      '<div class="v09-dl-row">' +
        '<button class="v09-dl-btn ghost" type="button" data-dl-act="llm_plan_today"' + dis + '>让 TA 规划今天空档</button>' +
        '<button class="v09-dl-btn ghost" type="button" data-dl-act="llm_replan_now"' + dis + '>此刻随心换件事</button>' +
      '</div>' +
      renderElasticScheduleRows(doc) +
      (thought ? '<div class="v09-dl-llm-thought"><b>今日随想 · </b>' + safeEsc(thought) + "</div>" : "") +
      (ctl.last_error_cn ? '<div class="v09-dl-status is-calm">' + safeEsc(ctl.last_error_cn) + "</div>" : "") +
      "</div>";
  }

  function renderDirectorBadge(doc) {
    var ctl = (doc && doc.llm_control && typeof doc.llm_control === "object") ? doc.llm_control : {};
    var on = !!(ctl.enabled && ctl.configured);
    var text = on ? "外接大模型导演已启用" : "本地人设节律";
    return '<span class="v09-dl-director-tag' + (on ? " is-llm" : "") + '">' + text + "</span>";
  }

  function propLabelOf(p) {
    if (typeof p === "string") return str(p);
    if (p && typeof p === "object") {
      return firstStr(p, ["label_cn", "title_cn", "name_cn", "label", "title", "name", "summary_cn", "detail_cn"]);
    }
    return "";
  }

  function propRefOf(p) {
    if (p && typeof p === "object") {
      return firstStr(p, ["prop_ref", "ref", "id", "kind"]);
    }
    return "";
  }

  function traceLabelOf(tr) {
    if (typeof tr === "string") return str(tr);
    if (tr && typeof tr === "object") {
      return firstStr(tr, ["summary_cn", "text_cn", "title_cn", "label_cn", "summary", "text", "title", "label", "detail_cn"]);
    }
    return "";
  }

  function escHtml(s) {
    return safeEsc(s);
  }

  function openEcologyDrawer() {
    var dr = (typeof document !== "undefined" && document.getElementById)
      ? document.getElementById("homeV03EcologyDrawer")
      : null;
    if (!dr) return false;
    if (typeof global.v05OpenMappedDrawer === "function") {
      try { global.v05OpenMappedDrawer("homeV03EcologyDrawer"); } catch (e) {}
    }
    if (dr.classList && typeof dr.classList.add === "function") {
      dr.classList.add("open");
    }
    if ("open" in dr && String(dr.tagName || "").toUpperCase() === "DETAILS") {
      dr.open = true;
    }
    var p = dr.parentElement;
    while (p) {
      if (String(p.tagName || "").toUpperCase() === "DETAILS") p.open = true;
      if (p.classList && typeof p.classList.remove === "function") {
        p.classList.remove("her-cat-hidden");
      }
      p = p.parentElement;
    }
    if (typeof dr.scrollIntoView === "function") {
      try { dr.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch (e) {}
    }
    return true;
  }

  function extractActiveLifeArcs(doc) {
    if (!doc || typeof doc !== "object") return [];
    var raw = null;
    if (Array.isArray(doc.life_arcs)) raw = doc.life_arcs;
    else if (doc.life_arcs && typeof doc.life_arcs === "object" && Array.isArray(doc.life_arcs.active)) raw = doc.life_arcs.active;
    else if (Array.isArray(doc.active_life_arcs)) raw = doc.active_life_arcs;
    if (!Array.isArray(raw) || !raw.length) return [];

    var out = [];
    for (var i = 0; i < raw.length && out.length < 3; i++) {
      var item = raw[i];
      if (!item || typeof item !== "object") continue;
      var st = str(item.status).toLowerCase();
      if (item.completed === true || st === "completed" || st === "done" || st === "archived" || st === "faded") continue;
      var title = firstStr(item, ["title_cn", "title", "label_cn", "name_cn"]);
      if (!title) continue;
      var ms = Array.isArray(item.milestones) ? item.milestones : [];
      var doneN = NaN;
      if (item.done_steps != null) doneN = parseInt(item.done_steps, 10);
      else if (item.done != null) doneN = parseInt(item.done, 10);
      else if (item.completed_steps != null) doneN = parseInt(item.completed_steps, 10);
      else if (ms.length) {
        doneN = 0;
        for (var mi = 0; mi < ms.length; mi++) {
          if (ms[mi] && str(ms[mi].status).toLowerCase() === "done") doneN++;
        }
      }
      if (isNaN(doneN) || doneN < 0) doneN = 0;

      var totN = NaN;
      if (item.total_steps != null) totN = parseInt(item.total_steps, 10);
      else if (item.total != null) totN = parseInt(item.total, 10);
      else if (item.steps_total != null) totN = parseInt(item.steps_total, 10);
      else if (ms.length) totN = ms.length;
      if (isNaN(totN) || totN < 1) totN = Math.max(doneN, 3);
      if (doneN > totN) totN = doneN;

      out.push({
        title: title,
        done: doneN,
        total: totN,
        current_step_cn: firstStr(item, ["current_step_cn", "next_step_cn", "why_cn"])
      });
    }
    return out;
  }

  function normalizeMorningDreamEcho(doc) {
    var raw = doc && doc.morning_dream_echo;
    if (!raw) return null;
    if (typeof raw === "string") {
      var plain = raw.trim();
      return plain ? { mood: "", echo: plain, text: plain } : null;
    }
    if (typeof raw === "object") {
      if (raw.faded === true || raw.expired === true || raw.visible === false || raw.after_noon === true) {
        return null;
      }
      var mood = firstStr(raw, ["mood_tag_cn", "mood_cn", "tone_cn"]);
      var echo = firstStr(raw, ["echo_cn", "summary_cn", "text_cn", "note_cn", "label_cn"]);
      if (!mood && !echo) return null;
      var text = (mood && echo && echo.indexOf(mood) < 0) ? (mood + " · " + echo) : (echo || mood);
      return { mood: mood, echo: echo, text: text };
    }
    return null;
  }

  function normalizeTownChalkboardNotice(doc) {
    var raw = doc && doc.town_chalkboard_notice;
    if (!raw) return null;
    var rainyRe = /雨夜|半价袋|半价余粮|余粮袋/;
    if (typeof raw === "string") {
      var plain = raw.trim();
      if (!plain) return null;
      return { text: plain, rainyBag: rainyRe.test(plain) };
    }
    if (typeof raw === "object") {
      var rainyBag = raw.rainy_half_price_bag_available === true ||
        raw.rainy_half_price === true ||
        raw.half_price_bag === true ||
        raw.surplus_available === true;
      var mainText = firstStr(raw, [
        "notice_cn", "cue_cn", "summary_cn", "text_cn", "label_cn",
        "headline_cn", "diner_special", "seasonal_special_cn", "bakery_extra"
      ]);
      var bagNote = rainyBag ? firstStr(raw, ["rainy_half_price_notice_cn", "rainy_bag_cn", "surplus_bag_note_cn"]) : "";
      var crossed = "";
      if (typeof raw.chalkboard_crossed_out === "string") {
        crossed = raw.chalkboard_crossed_out.trim();
      } else if (Array.isArray(raw.chalkboard_crossed_out)) {
        var cParts = [];
        for (var ci = 0; ci < raw.chalkboard_crossed_out.length; ci++) {
          var cs = str(raw.chalkboard_crossed_out[ci]);
          if (cs) cParts.push(cs);
        }
        crossed = cParts.join("、");
      }
      var keeperNote = "";
      if (typeof raw.keeper_reserved_notices === "string") {
        keeperNote = raw.keeper_reserved_notices.trim();
      } else if (Array.isArray(raw.keeper_reserved_notices)) {
        for (var ki = 0; ki < raw.keeper_reserved_notices.length; ki++) {
          var kn = raw.keeper_reserved_notices[ki];
          var ks = typeof kn === "string" ? str(kn) : firstStr(kn, ["notice_cn", "title_cn", "label_cn"]);
          if (ks) { keeperNote = ks; break; }
        }
      }
      var parts = [];
      if (mainText) parts.push(mainText);
      if (bagNote && mainText.indexOf(bagNote) < 0 && !rainyRe.test(mainText)) parts.push(bagNote);
      if (crossed && parts.join(" ").indexOf(crossed) < 0) parts.push("今日划掉：" + crossed);
      if (!parts.length && keeperNote) parts.push(keeperNote);
      if (rainyBag && !parts.length) parts.push("面包铺门边留有雨夜半价袋");
      if (!parts.length) return null;
      var joined = parts.join(" · ");
      if (!rainyBag && rainyRe.test(joined)) rainyBag = true;
      return { text: joined, rainyBag: rainyBag };
    }
    return null;
  }

  var _w46LivelihoodCache = null;
  var _w46LivelihoodFetchedAt = 0;
  var _w46LivelihoodInflight = false;

  function w46EnsureTownLivelihoodFetch(rerenderFn) {
    if (typeof fetch !== "function" || _w46LivelihoodInflight) return;
    var nowMs = Date.now();
    if (_w46LivelihoodFetchedAt && (nowMs - _w46LivelihoodFetchedAt) < 15000) return;
    _w46LivelihoodInflight = true;
    _w46LivelihoodFetchedAt = nowMs;
    Promise.resolve(fetch("/api/v07/v03-ecology", { credentials: "same-origin" }))
      .then(function (r) { return (r && r.ok) ? r.json() : null; })
      .then(function (j) {
        if (!j) return;
        var d = j.data || j;
        if (d && d.town_livelihood) {
          _w46LivelihoodCache = d.town_livelihood;
          if (typeof rerenderFn === "function") rerenderFn();
        }
      })
      .catch(function () {})
      .then(function () { _w46LivelihoodInflight = false; });
  }

  function w46IsRealitySendoffActive(doc) {
    if (!doc || typeof doc !== "object") return { active: false, note: "" };
    var rs = doc.partner_reality_sendoff || (doc.partner_presence && doc.partner_presence.reality_sendoff);
    var busy = doc.partner_reality_busy_cue;
    var act = false;
    var note = "";
    if (typeof rs === "boolean") {
      act = rs;
    } else if (typeof rs === "string" && rs.trim()) {
      act = true;
      note = rs.trim();
    } else if (rs && typeof rs === "object") {
      act = Boolean(rs.active || rs.busy || rs.cue || rs.kind || rs.badge_cn || rs.calm_note_cn || rs.note_cn);
      note = String(rs.calm_note_cn || rs.note_cn || rs.cue_label_cn || rs.badge_cn || "").trim();
    }
    if (!act && busy) {
      if (typeof busy === "boolean") act = busy;
      else if (typeof busy === "string" && busy.trim()) {
        act = true;
        note = note || busy.trim();
      } else if (typeof busy === "object" && (busy.active || busy.cue || busy.cue_label_cn || busy.note_cn)) {
        act = true;
        note = note || String(busy.calm_note_cn || busy.cue_label_cn || busy.note_cn || "").trim();
      }
    } else if (act && !note && typeof busy === "string" && busy.trim()) {
      note = busy.trim();
    }
    return { active: act, note: note };
  }

  function w46BuildCalmPillsAndSendoff(doc) {
    var out = [];
    var sendoff = w46IsRealitySendoffActive(doc);
    if (sendoff.active) {
      var label = "安心去忙你的事";
      if (sendoff.note && sendoff.note !== label) {
        out.push('<span class="v09-dl-sendoff-badge" data-sendoff-active="true">' + escHtml(label + " · " + sendoff.note) + '</span>');
      } else {
        out.push('<span class="v09-dl-sendoff-badge" data-sendoff-active="true">' + escHtml(label) + '</span>');
      }
    }
    var liv = (doc && (doc.town_livelihood || doc.town_livelihood_summary)) || _w46LivelihoodCache;
    if (!liv && typeof render === "function") {
      w46EnsureTownLivelihoodFetch(render);
    }
    if (liv && typeof liv === "object") {
      var royalties = Array.isArray(liv.royalty_payouts) ? liv.royalty_payouts : [];
      var consigns = Array.isArray(liv.consignments) ? liv.consignments : (Array.isArray(liv.consigned_postcards) ? liv.consigned_postcards : []);
      var trades = Array.isArray(liv.trade_ins) ? liv.trade_ins : [];
      var rCount = royalties.length || Number(liv.royalty_count || 0);
      var cCount = consigns.length || Number(liv.consignment_count || 0);
      var tCount = trades.length || Number(liv.trade_in_count || 0);
      var sum = liv.summary || {};
      var rCents = Number(sum.royalty_total_cents != null ? sum.royalty_total_cents : (liv.royalty_total_cents || 0));
      var cCents = Number(sum.consignment_total_cents != null ? sum.consignment_total_cents : (liv.consignment_total_cents || 0));
      var tCents = Number(sum.trade_in_total_cents != null ? sum.trade_in_total_cents : (liv.trade_in_total_cents || 0));
      if (rCount > 0 || rCents > 0 || liv.latest_royalty_cn) {
        var rTitle = (royalties[0] && royalties[0].booklet_title_cn) ? (" · " + royalties[0].booklet_title_cn) : "";
        var rBase = liv.latest_royalty_cn || ("稿费信封" + rTitle);
        out.push('<span class="v09-dl-livelihood-pill" data-livelihood="royalty">' + escHtml(rBase + (rCount ? " (" + rCount + ")" : "")) + '</span>');
      }
      if (cCount > 0 || cCents > 0 || liv.latest_consignment_cn) {
        var cTitle = (consigns[0] && consigns[0].title_cn) ? (" · " + consigns[0].title_cn) : "";
        var cBase = liv.latest_consignment_cn || ("书店寄卖木盒" + cTitle);
        out.push('<span class="v09-dl-livelihood-pill" data-livelihood="consignment">' + escHtml(cBase + (cCount ? " (" + cCount + ")" : "")) + '</span>');
      }
      if (tCount > 0 || tCents > 0 || liv.latest_trade_in_cn) {
        var tTitle = (trades[0] && trades[0].title_cn) ? (" · " + trades[0].title_cn) : "";
        var tBase = liv.latest_trade_in_cn || ("旧物置换回音" + tTitle);
        out.push('<span class="v09-dl-livelihood-pill" data-livelihood="trade_in">' + escHtml(tBase + (tCount ? " (" + tCount + ")" : "")) + '</span>');
      }
    }
    return out;
  }

  function renderWave38SparkPills(doc) {
    var extraPills = w46BuildCalmPillsAndSendoff(doc);
    var pills = [];
    var activeArcs = extractActiveLifeArcs(doc);
    for (var a = 0; a < activeArcs.length; a++) {
      var arc = activeArcs[a];
      var arcLabel = "近几日惦记 · 《" + arc.title + "》(" + arc.done + "/" + arc.total + ")";
      var arcTip = arc.current_step_cn ? ("当前进度：" + arc.current_step_cn) : "点击查看小账本与心愿";
      pills.push(
        '<button type="button" class="v09-dl-spark-pill is-arc" data-dl-spark="life_arc" data-dl-open-drawer="homeV03EcologyDrawer" title="' +
        escHtml(arcTip) + '">' + escHtml(arcLabel) + "</button>"
      );
    }
    var dream = normalizeMorningDreamEcho(doc);
    if (dream) {
      pills.push(
        '<span class="v09-dl-spark-pill is-dream" data-dl-spark="morning_dream_echo" role="status">' +
        escHtml("晨起余韵 · " + dream.text) + "</span>"
      );
    }
    var chalk = normalizeTownChalkboardNotice(doc);
    if (chalk) {
      var chalkCls = "v09-dl-spark-pill is-chalk" + (chalk.rainyBag ? " is-rainy-bag" : "");
      var tagHtml = (chalk.rainyBag && chalk.text.indexOf("雨夜半价袋") < 0)
        ? '<span class="v09-dl-spark-tag">雨夜半价袋</span>'
        : "";
      pills.push(
        '<span class="' + chalkCls + '" data-dl-spark="town_chalkboard_notice"' +
        (chalk.rainyBag ? ' data-dl-rainy-bag="1"' : "") + ' role="status">' +
        tagHtml + escHtml("今日小黑板 · " + chalk.text) + "</span>"
      );
    }
    if (extraPills && extraPills.length) pills = pills.concat(extraPills);
    if (!pills.length) return "";
    return '<div class="v09-dl-spark-bar" id="v09DlSparkPills" role="region" aria-label="近几日惦记与小镇余韵">' +
      pills.join("") + "</div>";
  }

  function renderActivePropsAndTraces(doc) {
    var html = "";
    var props = (doc && Array.isArray(doc.active_prop_affordances)) ? doc.active_prop_affordances : [];
    var chips = "";
    var shown = 0;
    for (var i = 0; i < props.length && shown < 3; i++) {
      var label = propLabelOf(props[i]);
      if (!label) continue;
      var pref = propRefOf(props[i]);
      chips += '<button type="button" class="v09-dl-prop-chip" data-dl-prop-ref="' + safeEsc(pref) + '" title="点击查看对应角落">' +
        safeEsc(label) + "</button>";
      ++shown;
    }
    if (chips) {
      html += '<div class="v09-dl-props-row"><span class="v09-dl-props-lead">屋里留意</span>' + chips + "</div>";
    }

    html += renderWave38SparkPills(doc);

    var settled = (doc && doc.today_settled_summary && typeof doc.today_settled_summary === "object" &&
      Array.isArray(doc.today_settled_summary.traces)) ? doc.today_settled_summary.traces : [];
    var traces = [];
    for (var j = 0; j < settled.length; j++) {
      var txt = traceLabelOf(settled[j]);
      if (txt) traces.push(txt);
    }
    if (traces.length) {
      var latest = traces.slice(-2);
      html += '<div class="v09-dl-traces-row"><span class="v09-dl-traces-lead">今日刚落定</span>' +
        '<span class="v09-dl-traces-text">' + safeEsc(latest.join(" · ")) + "</span></div>";
    }
    return html;
  }

  function buildBreathSummaryText(doc, kind, headline, location, win) {
    var clock = firstStr(doc, ["local_hhmm", "clock_hm"]) || minutesToClock(serverNowMinutes(doc));
    var remain = windowRemainText(win, doc);
    var nextAct = nextActivityOf(doc);
    var nextLabel = nextAct ? (firstStr(nextAct, ["title_cn", "label_cn", "headline_cn"]) || "").replace(/^正在/, "") : "";
    var wo = weatherOutfitOf(doc);
    var outfit = wo ? (wo.outfit_cn || wo.weather_cn || "") : "";
    var parts = [clock, headline];
    if (location && headline.indexOf(location) < 0) parts.push(location);
    var detailParts = [];
    if (remain) detailParts.push(remain);
    if (nextLabel) detailParts.push("下一段" + nextLabel);
    var base = parts.join(" · ");
    if (detailParts.length) base += "（" + detailParts.join(" · ") + "）";
    if (outfit) base += " · " + outfit;
    return base;
  }

  function syncBreathStrip(doc, summaryText) {
    var strip = $("v09DlBreathStrip");
    if (!strip) return;
    if (!strip.__v09BreathBound) {
      strip.__v09BreathBound = true;
      strip.addEventListener("click", function (ev) {
        if (!ev || !ev.target || !ev.target.closest) return;
        var toggleBtn = ev.target.closest("[data-dl-toggle-master]");
        if (toggleBtn) {
          var hostEl = $(HOST_ID);
          captureDraft(hostEl);
          state.masterOpen = !state.masterOpen;
          render(true);
          if (state.masterOpen && hostEl && hostEl.scrollIntoView) {
            try { hostEl.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch (e) {}
          }
          return;
        }
        var careBtn = ev.target.closest("[data-dl-breath-care]");
        if (careBtn) {
          var hostCare = $(HOST_ID);
          captureDraft(hostCare);
          state.masterOpen = true;
          render(true);
          if (hostCare) {
            if (hostCare.scrollIntoView) {
              try { hostCare.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch (e) {}
            }
            var treatEl = hostCare.querySelector('input[data-dl-field="custom_treat"]') || hostCare.querySelector('input[data-dl-field="meal_note"]');
            if (treatEl && typeof treatEl.focus === "function") {
              try { treatEl.focus(); } catch (e) {}
            }
          }
        }
      });
    }
    var btnLabel = state.masterOpen ? "收起作息与带饭" : "展开今日作息与带饭";
    strip.innerHTML =
      '<div class="v09-dl-breath-main">' +
        '<span class="v09-dl-breath-dot" aria-hidden="true"></span>' +
        '<span class="v09-dl-breath-text">' + safeEsc(summaryText) + '</span>' +
      '</div>' +
      '<div class="v09-dl-breath-actions">' +
        '<button class="v05-pill-btn" type="button" data-dl-breath-care="1">带杯热饮/点心</button>' +
        '<button class="v05-pill-btn" type="button" id="btnV09DlToggleMaster" data-dl-toggle-master="1" aria-expanded="' + (state.masterOpen ? "true" : "false") + '">' + btnLabel + '</button>' +
      '</div>';
  }

  function render(skipCapture) {
    ensureStyle();
    var host = $(HOST_ID);
    if (!host) return;
    if (!skipCapture) captureDraft(host);
    var prevFold = host.querySelector(".v09-dl-fold:not(.is-mini)");
    if (prevFold) state.foldOpen = !!prevFold.open;
    var prevJournal = host.querySelector(".v09-dl-fold.is-mini");
    if (prevJournal) state.journalOpen = !!prevJournal.open;

    var doc = state.doc || {};
    var kind;
    if (state.offline) {
      kind = "free";
      state.timeline = resolveTimeline(doc, kind);
    } else {
      kind = resolveKind(doc, state.timeline);
      state.timeline = resolveTimeline(doc, kind);
      kind = resolveKind(doc, state.timeline);
    }

    var win = resolveWindow(doc, state.timeline, kind);
    // 跨过午夜或换了新的一天时，把时间轨上选中的那一段自然收起，避免详情对错日期。
    var dayKey = firstStr(doc, ["local_date", "date", "today_date", "day_key"]);
    if (dayKey && state.dayKey && dayKey !== state.dayKey) state.selectedSlotIdx = -1;
    if (dayKey) state.dayKey = dayKey;
    if (state.selectedSlotIdx >= state.timeline.items.length) state.selectedSlotIdx = -1;
    var progress = windowProgress(win, doc);
    var headline = resolveHeadline(doc, kind);
    var location = resolveLocation(doc, kind);
    var vitals = vitalsOf(doc);
    var notes = notesOf(doc);
    var week = scheduleOf(doc);
    var rhythm = rhythmOf(doc);

    // 星期几默认跟随后端与真实日期滚动：未手动选择时，跨过午夜会自动从周一切到周二。
    if (!state.weekdayUserPicked || WEEKDAYS.indexOf(state.weekday) < 0) {
      var wdPick = firstStr(doc, ["weekday_cn", "weekday"]);
      if (WEEKDAYS.indexOf(wdPick) < 0 && doc && doc.weekday != null) {
        var wdIdx = parseInt(String(doc.weekday), 10);
        if (wdIdx >= 1 && wdIdx <= 7) wdPick = WEEKDAYS[wdIdx - 1];
      }
      state.weekday = WEEKDAYS.indexOf(wdPick) >= 0 ? wdPick : weekdayOfNow();
    }
    var weekday = state.weekday;

    var windowText = (win.start && win.end && clockMinutes(win.end) >= 0)
      ? (win.start + " - " + win.end)
      : (state.offline ? "今日起居还在同步" : "此刻没有固定时段");
    var progressHtml = progress >= 0
      ? '<div class="v09-dl-bar"><div class="v09-dl-bar-fill" style="width:' + Math.round(progress * 100) + '%"></div></div>' +
        '<span class="v09-dl-window-note">' + safeEsc(windowRemainText(win, doc)) + "</span>"
      : '<div class="v09-dl-bar"><div class="v09-dl-bar-fill" style="width:0%"></div></div>' +
        '<span class="v09-dl-window-note">自由安排</span>';

    var trackFrom = state.timeline.fromServer ? "今日真实作息" : "本地参考作息";
    var busy = !!state.busy;
    var breathText = buildBreathSummaryText(doc, kind, headline, location, win);
    syncBreathStrip(doc, breathText);

    var compactHeadHtml = '<div class="v09-dl-compact-head">' +
      '<div class="v09-dl-compact-copy"><strong>此刻起居详情</strong><span>' + safeEsc(breathText) + '</span></div>' +
      '<button class="v09-dl-btn ghost" type="button" data-dl-act="toggle_master_panel" aria-expanded="' + (state.masterOpen ? "true" : "false") + '">' +
        (state.masterOpen ? "收起详情" : "展开今日作息与带饭") +
      "</button></div>";

    var html = '<div class="v09-dl-wrap">' +
      compactHeadHtml +
      '<div class="v09-dl-master-body' + (state.masterOpen ? " is-open" : "") + '" id="v09DlMasterBody">' +
      renderDirectorTopBar(doc, busy) +
      '<section class="v09-dl-card" aria-label="此刻生活实况">' +
      '<div class="v09-dl-hero-top"><div><div class="v09-dl-eyebrow">此刻生活实况' + renderDirectorBadge(doc) + '</div>' +
      '<div class="v09-dl-headline">' + safeEsc(headline) + "</div></div>" +
      '<span class="v09-dl-loc">' + safeEsc(location) + "</span></div>" +
      '<div class="v09-dl-window"><span class="v09-dl-window-time">' + safeEsc(windowText) + "</span>" +
      progressHtml + "</div>" +
      renderNextActivity(doc) +
      '<div class="v09-dl-vitals">' + renderVitals(vitals, doc) + "</div>" +
      renderOutfitMeals(doc) +
      renderActivePropsAndTraces(doc) +
      '<div class="v09-dl-track-head"><span>24 小时今日作息时间轨</span><span>' + safeEsc(trackFrom) + "</span></div>" +
      '<div class="v09-dl-track" role="list">' + renderTrack(state.timeline.items) + "</div>" +
      renderSlotDetail(doc) +
      "</section>" +

      '<section class="v09-dl-card" aria-label="陪伴互动">' +
      '<div class="v09-dl-sec-title">自然温暖的陪伴互动</div>' +
      '<div class="v09-dl-sec-hint">只做轻轻的一点点，不替 TA 决定什么时候吃饭、睡觉或怎么安排手头的事。</div>' +
      '<div class="v09-dl-acts">' + renderActions(kind, busy) + "</div>" +
      renderNotes(notes) +
      renderJournal(doc) +
      "</section>" +

      '<details class="v09-dl-fold"' + (state.foldOpen ? " open" : "") + ">" +
      '<summary><span>每周常规安排、作息与自主调度</span><span class="v09-dl-fold-meta">' +
      safeEsc(weekday) + " · " + (week[weekday] && week[weekday].length ? (week[weekday].length + " 项安排") : "留白") + "</span></summary>" +
      '<div class="v09-dl-fold-body">' +
      renderSchedule(week, weekday, busy) +
      renderRhythm(rhythm, busy) +
      renderLlmDirector(doc, busy) +
      "</div></details>" +

      '<div class="v09-dl-status' + (state.statusKind ? " is-" + safeEsc(state.statusKind) : "") + '" id="v09DlStatus">' +
      safeEsc(state.status) + "</div>" +
      "</div></div>";

    host.innerHTML = html;

    var propCount = (doc && Array.isArray(doc.active_prop_affordances)) ? doc.active_prop_affordances.length : 0;
    var cornersBadge = $("homeMoreCornersBadge");
    if (cornersBadge) {
      if (propCount > 0) {
        cornersBadge.textContent = propCount + " 项留意";
        cornersBadge.hidden = false;
      } else {
        cornersBadge.textContent = "";
        cornersBadge.hidden = true;
      }
    }

    var sel = $("v09DlWeekday");
    if (sel) {
      sel.value = weekday;
      sel.addEventListener("change", function () {
        state.weekday = sel.value;
        state.weekdayUserPicked = true;
        state.status = "";
        render();
      });
    }
    syncSidebarCompanion(doc);
  }

  /* ---------- 交互 ---------- */

  function setStatus(msg, kind) {
    state.status = msg || "";
    state.statusKind = kind || "";
    var el = $("v09DlStatus");
    if (el) {
      el.textContent = state.status;
      el.className = "v09-dl-status" + (state.statusKind ? " is-" + state.statusKind : "");
    }
  }

  function setBusy(on) {
    state.busy = on ? "working" : "";
    render();
  }

  async function submit(payload, okMsg) {
    if (state.inFlight) return;
    state.inFlight = true;
    setBusy(true);
    try {
      var doc = await apiPost(payload);
      if (doc && doc.ok) {
        ++state.reqSeq;
        state.status = okMsg;
        state.statusKind = "ok";
        toast(okMsg, "ok");
        if (typeof global.nyairoEmitRoomPresenceEcho === "function") {
          try {
            var echoAct = payload && payload.action;
            if (echoAct === "bring_meal_treat" || echoAct === "leave_sleep_note" || echoAct === "leave_return_note" ||
                echoAct === "leave_outing_note" || echoAct === "quiet_company") {
              global.nyairoEmitRoomPresenceEcho(echoAct, {
                treat: (payload && payload.treat_cn) || "",
                note: (payload && payload.note_cn) || "",
                minutes: (payload && payload.duration_minutes) || 30
              });
            }
          } catch (_e) {}
        }
        clearDraftFor(payload.action);
        var nextDoc = docPayload(doc);
        var hasFreshData = !!(nextDoc && typeof nextDoc === "object" && (
          nextDoc.current_activity || nextDoc.timeline_slots || nextDoc.weekly_schedule ||
          nextDoc.weekly_timetable || nextDoc.sleep_rhythm || nextDoc.llm_control
        ));
        if (hasFreshData) {
          state.doc = nextDoc;
          state.offline = false;
          state.hasServerDoc = true;
          state.loadedAt = Date.now();
          state.renderPending = false;
          state.busy = "";
          state.sig = signatureOf();
          render(true);
          publish();
        } else {
          await load(true, true);
        }
      } else {
        var actName = payload ? payload.action : "";
        var calm = isCalmLlmFallbackResponse(doc, actName);
        setStatus(reasonText(doc, actName), calm ? "calm" : "warn");
      }
    } finally {
      var wasBusy = !!state.busy;
      state.inFlight = false;
      if (wasBusy) setBusy(false);
    }
  }

  function clearDraftFor(action) {
    var keys = [];
    if (action === "bring_meal_treat") keys = ["meal_note", "custom_treat"];
    else if (action === "leave_sleep_note") keys = ["sleep_note"];
    else if (action === "leave_return_note" || action === "leave_after_class_note") keys = ["return_note"];
    else if (action === "leave_outing_note") keys = ["outing_note", "remind_umbrella"];
    else if (action === "quiet_company" || action === "quiet_study_company") keys = ["study_note"];
    else if (action === "update_schedule" || action === "update_timetable") keys = ["block_title", "block_place"];
    else if (action === "update_sleep_rhythm") keys = ["wake_hhmm", "sleep_hhmm", "weekend_wake_hhmm"];
    clearDraftFields(keys);
  }

  // clearDraftFields 同时清空内存草稿与页面上对应的输入框，
  // 避免提交成功后重绘又把旧的输入值抓回草稿、复活成下一次提交的内容。
  function clearDraftFields(keys) {
    var host = $(HOST_ID);
    for (var i = 0; i < keys.length; i++) {
      var key = keys[i];
      state.draft[key] = "";
      if (!host || !host.querySelectorAll) continue;
      var els = host.querySelectorAll('[data-dl-field="' + key + '"]');
      for (var j = 0; j < els.length; j++) {
        var el = els[j];
        if (!el) continue;
        if (el.type === "checkbox") el.checked = false;
        else el.value = "";
      }
    }
  }

  function currentWeekBlocks() {
    var week = scheduleOf(state.doc || {});
    return week[state.weekday] || [];
  }

  function payloadBlocks(list) {
    return list.map(function (b) {
      var item = {
        title_cn: b.title_cn,
        start_hm: b.start_hm,
        end_hm: b.end_hm,
        primitive: b.primitive || "engaged_away",
        away_from_home: !!b.away_from_home
      };
      if (b.kind) item.kind = b.kind;
      if (b.location_cn) item.location_cn = b.location_cn;
      if (b.room_zone) item.room_zone = b.room_zone;
      return item;
    });
  }

  function onHostClick(ev) {
    var host = $(HOST_ID);
    if (!host || !ev || !ev.target) return;
    var presetBtn = ev.target.closest("[data-dl-preset]");
    if (presetBtn) {
      state.preset = presetBtn.getAttribute("data-dl-preset") || MEAL_PRESETS[0];
      // 点了预设就代表这一次要送这个预设，清掉残留的自定义文本，
      // 否则 custom_treat 会在提交时抢先生效、把预设压住。
      state.draft.custom_treat = "";
      var customInput = document.querySelector('#v09DailyLivingStageHost input[data-dl-field="custom_treat"]') ||
        host.querySelector('input[data-dl-field="custom_treat"]');
      if (customInput) customInput.value = "";
      captureDraft(host);
      render();
      return;
    }
    var dayBtn = ev.target.closest("[data-dl-weekday]");
    if (dayBtn) {
      var day = dayBtn.getAttribute("data-dl-weekday");
      if (WEEKDAYS.indexOf(day) >= 0) {
        captureDraft(host);
        state.weekday = day;
        state.weekdayUserPicked = true;
        state.status = "";
        render();
      }
      return;
    }
    var blockPresetBtn = ev.target.closest("[data-dl-block-preset]");
    if (blockPresetBtn) {
      var bpIdx = parseInt(blockPresetBtn.getAttribute("data-dl-block-preset"), 10);
      var bp = BLOCK_PRESETS[bpIdx];
      if (!bp) return;
      captureDraft(host);
      var fills = {
        block_title: bp.title,
        block_primitive: bp.primitive,
        block_place: bp.place,
        block_start: bp.start,
        block_end: bp.end
      };
      for (var fk in fills) {
        if (!Object.prototype.hasOwnProperty.call(fills, fk)) continue;
        state.draft[fk] = fills[fk];
        var fel = host.querySelector('[data-dl-field="' + fk + '"]');
        if (fel) fel.value = fills[fk];
      }
      return;
    }
    // 时间轨上的每一段都可点开查看详情：只切换本地选中态并重绘，绝不发起请求。
    var slotBtn = ev.target.closest("[data-dl-slot-idx]");
    if (slotBtn) {
      var slotIdx = parseInt(slotBtn.getAttribute("data-dl-slot-idx"), 10);
      if (isFinite(slotIdx) && slotIdx >= 0) {
        state.selectedSlotIdx = (state.selectedSlotIdx === slotIdx) ? -1 : slotIdx;
      }
      captureDraft(host);
      render(true);
      return;
    }
    var drawerBtn = ev.target.closest("[data-dl-open-drawer]");
    if (drawerBtn) {
      if (drawerBtn.getAttribute("data-dl-open-drawer") === "homeV03EcologyDrawer") {
        openEcologyDrawer();
      }
      return;
    }
    var propBtn = ev.target.closest("[data-dl-prop-ref]");
    if (propBtn) {
      openPropTarget(propBtn.getAttribute("data-dl-prop-ref") || "");
      return;
    }
    var btn = ev.target.closest("[data-dl-act]");
    if (!btn) return;
    var act = btn.getAttribute("data-dl-act");
    if (act === "toggle_master_panel") {
      captureDraft(host);
      state.masterOpen = !state.masterOpen;
      render(true);
      return;
    }
    if (act === "open_model_settings") {
      openModelSettingsNav();
      return;
    }
    captureDraft(host);

    if (act === "bring_meal") {
      var customTreat = draftVal("custom_treat", "").trim();
      var treat = customTreat || state.preset;
      submit({ action: "bring_meal_treat", treat_cn: treat, note_cn: draftVal("meal_note", "") },
        "已经把" + treat + "轻轻放在桌边");
      return;
    }
    if (act === "sleep_note") {
      var sleepNote = draftVal("sleep_note", "").trim();
      if (!sleepNote) { setStatus("先写一句想留的话。", "warn"); return; }
      submit({ action: "leave_sleep_note", note_cn: sleepNote }, "小纸条已经留在枕边，等 TA 醒来再看");
      return;
    }
    if (act === "return_note" || act === "class_note") {
      var retNote = (draftVal("return_note", "") || draftVal("class_note", "")).trim();
      if (!retNote) { setStatus("先写一句想留的话。", "warn"); return; }
      submit({ action: "leave_return_note", note_cn: retNote }, "小纸条已经留在桌上，回来时就会看到");
      return;
    }
    if (act === "outing_note") {
      var outingNote = draftVal("outing_note", "").trim();
      if (!outingNote) { setStatus("先写一句想叮嘱的话。", "warn"); return; }
      var remind = draftVal("remind_umbrella", "") === "1";
      submit({ action: "leave_outing_note", note_cn: outingNote, remind_umbrella: remind },
        "出门提醒已经轻轻留在玄关");
      return;
    }
    if (act === "quiet_company" || act === "study_company") {
      var mins = parseInt(draftVal("study_duration", "30"), 10);
      if (!isFinite(mins)) mins = 30;
      var studyNote = draftVal("study_note", "").trim();
      var companyPayload = { action: "quiet_company", duration_minutes: mins };
      if (studyNote) companyPayload.note_cn = studyNote;
      submit(companyPayload, "安静陪着这一会儿，不打扰");
      return;
    }
    if (act === "add_block") {
      var title = draftVal("block_title", "").trim();
      var prim = draftVal("block_primitive", "engaged_away").trim() || "engaged_away";
      var start = draftVal("block_start", "09:30");
      var end = draftVal("block_end", "18:00");
      if (!title) { setStatus("先写上安排标题。", "warn"); return; }
      if (!spanValid(start, end)) {
        setStatus("时间范围需在 1 分钟到 16 小时之间（支持跨午夜夜班）。", "warn");
        return;
      }
      var list = currentWeekBlocks().slice();
      if (list.length >= 8) {
        setStatus("每天最多排 8 项安排，想调整可以先移除一项再加。", "warn");
        return;
      }
      var away = prim === "engaged_away" || prim === "casual_away";
      list.push({
        title_cn: title,
        start_hm: start,
        end_hm: end,
        primitive: prim,
        location_cn: draftVal("block_place", "").trim() || (away ? "外面" : "屋里"),
        room_zone: prim === "focused_home" ? "desk" : (prim === "napping" ? "bed" : (away ? "" : "sofa")),
        away_from_home: away
      });
      submit({ action: "update_schedule", weekday: state.weekday, blocks: payloadBlocks(list) }, "本周安排已经更新");
      return;
    }
    if (act === "remove_block") {
      var idx = parseInt(btn.getAttribute("data-block-idx"), 10);
      var cur = currentWeekBlocks().slice();
      if (!isFinite(idx) || idx < 0 || idx >= cur.length) return;
      cur.splice(idx, 1);
      submit({ action: "update_schedule", weekday: state.weekday, blocks: payloadBlocks(cur) }, "这项安排已经移除");
      return;
    }
    if (act === "day_off_today" || act === "clear_override_today") {
      var targetDate = firstStr(state.doc || {}, ["local_date", "date", "today_date"]) || new Date().toISOString().slice(0, 10);
      var ovMode = act === "day_off_today" ? "day_off" : "clear";
      submit(
        { action: "upsert_date_override", local_date: targetDate, mode: ovMode },
        ovMode === "day_off" ? "今天设为自在休息日" : "已经恢复常规安排"
      );
      return;
    }
    if (act === "save_rhythm") {
      var readRhythmField = function (name, fallback) {
        if (typeof state.draft[name] === "string" && state.draft[name] !== "") return state.draft[name];
        var el = host.querySelector('[data-dl-field="' + name + '"]');
        return (el && typeof el.value === "string" && el.value) ? el.value : fallback;
      };
      var wake = readRhythmField("wake_hhmm", "07:30");
      var sleep = readRhythmField("sleep_hhmm", "23:15");
      var weekend = readRhythmField("weekend_wake_hhmm", "08:30");
      if (clockMinutes(wake) < 0 || clockMinutes(sleep) < 0 || clockMinutes(weekend) < 0) {
        setStatus("作息时间格式要写成 HH:MM。", "warn");
        return;
      }
      if (clockMinutes(wake) === clockMinutes(sleep) || clockMinutes(weekend) === clockMinutes(sleep)) {
        setStatus("起床时间和睡觉时间不能选成同一个时刻。", "warn");
        return;
      }
      submit({ action: "update_sleep_rhythm", wake_hhmm: wake, sleep_hhmm: sleep, weekend_wake_hhmm: weekend }, "作息习惯已经记下");
      return;
    }
    if (act === "toggle_llm_enabled" || act === "toggle_llm_auto" || act === "toggle_llm_veg") {
      var ctlNow = llmControlOf(state.doc || {});
      var upd = { action: "update_llm_control" };
      var msg = "设置已经更新";
      if (act === "toggle_llm_enabled") {
        upd.enabled = !ctlNow.enabled;
        msg = upd.enabled ? "已开启大模型自主微调" : "已暂停大模型自主微调";
      } else if (act === "toggle_llm_auto") {
        upd.auto_daily_plan = !ctlNow.auto_daily_plan;
      } else {
        upd.veg_friendly_default = !ctlNow.veg_friendly_default;
      }
      submit(upd, msg);
      return;
    }
    if (act === "llm_plan_today") {
      submit({ action: "llm_plan_today" }, "已经由 TA 顺着今天空档理出一份小计划");
      return;
    }
    if (act === "llm_replan_now") {
      submit({ action: "llm_replan_now" }, "已经问过 TA 此刻的想法");
      return;
    }
  }

  function onHostInput(ev) {
    var t = ev && ev.target;
    if (!t || !t.getAttribute) return;
    var key = t.getAttribute("data-dl-field");
    if (!key) return;
    if (t.type === "checkbox") state.draft[key] = t.checked ? "1" : "";
    else state.draft[key] = t.value;
  }

  /* ---------- 加载 ---------- */

  // SIGNATURE_VOLATILE_KEYS 是每次轮询都会变化的时钟字段：
  // 把它们从签名里剔除，30 秒刷新就不会因为时间在走而整块重绘、打断输入焦点。
  var SIGNATURE_VOLATILE_KEYS = ["observed_at", "local_hhmm", "clock_hm", "progress_pct", "remaining_minutes"];

  function volatileKey(key) {
    return SIGNATURE_VOLATILE_KEYS.indexOf(key) >= 0;
  }

  function signatureOf() {
    try {
      var doc = state.doc;
      var clone = {};
      if (doc && typeof doc === "object") {
        for (var k in doc) {
          if (!Object.prototype.hasOwnProperty.call(doc, k) || volatileKey(k)) continue;
          var val = doc[k];
          if (k === "current_activity" && val && typeof val === "object") {
            var act = {};
            var isFree = val.kind === "free_living";
            for (var ak in val) {
              if (!Object.prototype.hasOwnProperty.call(val, ak) || volatileKey(ak)) continue;
              if (isFree && (ak === "started_hm" || ak === "ends_hm")) continue;
              act[ak] = val[ak];
            }
            clone[k] = act;
            continue;
          }
          if (k === "next_activity" && val && typeof val === "object") {
            var nxt = {};
            for (var nk in val) {
              if (!Object.prototype.hasOwnProperty.call(val, nk) || nk === "minutes_until") continue;
              nxt[nk] = val[nk];
            }
            clone[k] = nxt;
            continue;
          }
          clone[k] = val;
        }
      }
      return JSON.stringify(clone) + "|" + (state.offline ? "1" : "0");
    } catch (e) {
      return String(Date.now());
    }
  }

  // hostHasActiveField 判断焦点是否落在起居面板的输入控件里，
  // 此时只推进实时进度，不重建 DOM。
  function hostHasActiveField(host) {
    if (!host || !host.contains || !document.activeElement) return false;
    var active = document.activeElement;
    if (!host.contains(active)) return false;
    var tag = String(active.tagName || "").toUpperCase();
    return tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA";
  }

  // refreshLiveBits 只轻量推进进度条、下一段倒计时与时间轨状态，避免 30 秒刷新打断正在填写的表单项。
  function refreshLiveBits() {
    var host = $(HOST_ID);
    if (!host) return;
    var doc = state.doc || {};
    var kind = state.offline ? "free" : resolveKind(doc, state.timeline);
    var win = resolveWindow(doc, state.timeline, kind);
    var breathText = buildBreathSummaryText(doc, kind, resolveHeadline(doc, kind), resolveLocation(doc, kind), win);
    syncBreathStrip(doc, breathText);
    var compactSpan = host.querySelector(".v09-dl-compact-copy span");
    if (compactSpan) compactSpan.textContent = breathText;
    var progress = windowProgress(win, doc);
    if (progress >= 0) {
      var fill = host.querySelector(".v09-dl-bar-fill");
      if (fill) fill.style.width = Math.round(progress * 100) + "%";
      var note = host.querySelector(".v09-dl-window-note");
      if (note) note.textContent = windowRemainText(win, doc);
    }
    var nextEl = host.querySelector(".v09-dl-next");
    var nextHtml = renderNextActivity(doc);
    if (nextEl && nextHtml) {
      var tmp = document.createElement("div");
      tmp.innerHTML = nextHtml;
      var freshNext = tmp.firstElementChild;
      if (freshNext) nextEl.textContent = freshNext.textContent;
    }
    var chips = host.querySelectorAll(".v09-dl-chip");
    if (state.timeline && chips.length === state.timeline.items.length) {
      var now = serverNowMinutes(doc);
      for (var i = 0; i < chips.length; i++) {
        var it = state.timeline.items[i];
        var st = (state.timeline.fromServer && it.status) ? it.status : slotState(it.slot, now);
        chips[i].className = "v09-dl-chip is-" + st;
      }
    }
  }

  async function load(force, skipCapture) {
    if (state.loading) return;
    var host = $(HOST_ID);
    if (!force && host && host.offsetParent === null) return;
    var mySeq = ++state.reqSeq;
    var wasOffline = state.offline;
    state.loading = true;
    try {
      var raw = await apiGet();
      if (mySeq !== state.reqSeq) return;
      var offline = !raw || raw.ok === false;
      var doc = offline ? {} : docPayload(raw);
      // 第一次真正拿到服务端 JSON 时，先不要回抓当前 DOM：
      // 那一屏还停留在 07:00 / 23:00 的本地兜底，抓回来会覆盖真实作息。
      var firstServerDoc = !state.hasServerDoc && !offline;
      state.doc = doc && typeof doc === "object" ? doc : {};
      state.offline = offline;
      if (!offline) state.hasServerDoc = true;
      state.loadedAt = Date.now();
      if (offline && !state.status) {
        state.status = reasonText(raw);
        state.statusKind = "warn";
      } else if (wasOffline && !offline && state.statusKind === "warn") {
        state.status = "";
        state.statusKind = "";
      }
      var sig = signatureOf();
      if (force || sig !== state.sig) {
        if (!force && hostHasActiveField(host)) {
          state.renderPending = true;
          refreshLiveBits();
        } else {
          state.sig = sig;
          state.renderPending = false;
          render(!!skipCapture || firstServerDoc);
        }
      } else {
        refreshLiveBits();
      }
      publish();
    } finally {
      state.loading = false;
    }
  }

  function publish() {
    var doc = state.doc || {};
    global.__nyairoDailyLivingState = doc;
    syncSidebarCompanion(doc);
    try {
      // bubbles 让事件从 document 冒泡到 window，小聊天条等外层模块可零请求同步。
      document.dispatchEvent(new CustomEvent("nyairo:daily-living-updated", { detail: doc, bubbles: true }));
    } catch (e) {}
  }

  function tick() {
    if (document.hidden) return;
    var host = $(HOST_ID);
    if (!host || host.offsetParent === null) return;
    load(false);
  }

  function boot() {
    ensureStyle();
    var host = $(HOST_ID);
    if (!host) return;
    if (!host.__v09DlBound) {
      host.__v09DlBound = true;
      host.addEventListener("click", onHostClick);
      host.addEventListener("input", onHostInput);
      host.addEventListener("change", onHostInput);
      host.addEventListener("focusout", function () {
        if (state.renderPending && !hostHasActiveField(host)) {
          state.renderPending = false;
          state.sig = signatureOf();
          render();
        }
      });
    }
    state.weekday = weekdayOfNow();
    state.preset = MEAL_PRESETS[0];
    render();
    load(true);
    if (!refreshTimer) {
      refreshTimer = setInterval(tick, REFRESH_MS);
    }
    document.addEventListener("visibilitychange", function () {
      // 刚从后台切回来时如果几秒前才拉过，就不要再补一次，免得连续请求。
      if (!document.hidden && Date.now() - state.loadedAt >= 5000) load(false);
    });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot);
  } else {
    boot();
  }
})(typeof window !== "undefined" ? window : this);
