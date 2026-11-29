/* v09-living-agency.js — NyAiro v0.9 独立生活、先各自选再揭晓、真立场留痕、街角上新与旧物分类小架
 * 纯 UTF-8 LF、零表情符号、零硬编码性别/人称/角色名、经伴侣零凭据网关 + CSRF 校验交互。
 */
(function (global) {
  "use strict";

  const API_LIVING_AGENCY = "/api/v09/living-agency";
  const API_WORLD_COMMITMENTS = "/api/v09/world-commitments";
  const STRIP_HOST_ID = "homeV09LivingAgencyStrip";
  const CACHE_TTL_MS = 15000;
  const AUTO_REFRESH_MS = 95000; // >= 90s visibility-aware quiet refresh

  const VENUE_LABELS_DEFAULT = {
    bookstore: "旧书铺",
    old_bookshop: "旧书铺",
    cafe: "茶点烘焙铺",
    bakery_corner: "茶点烘焙铺",
    home_goods_store: "杂货邮亭",
    craft_corner: "手作工坊",
    porch_market: "街角露台市集",
  };

  const TEMPLATE_LABELS_CN = {
    drink_warm: "热饮",
    meal_light: "轻食",
    snack_portable: "点心",
    desk_vessel: "案头器皿",
    decor_fixture: "房间摆件",
    reading_booklet: "小册读物",
  };

  const EVENT_TEMPLATE_LABELS_CN = {
    book_swap: "旧书交换",
    tea_tasting: "茶点品鉴",
    early_closing: "临时提前打烊",
    porch_market: "露天小市集",
  };

  const STANCE_STATUS_META = {
    UNFORMED: { label: "留白未定", tone: "neutral" },
    TENTATIVE: { label: "初步想法", tone: "accent" },
    FORMED: { label: "已成形主见", tone: "green" },
    REVISED: { label: "经历后修订", tone: "warm" },
  };

  const PROVENANCE_LABELS_CN = {
    firsthand_lived: "亲身试过",
    read_knowledge: "读过资料",
    partner_heard: "听你提起",
    tentative_guess: "暂且猜想",
  };

  const PERSUASION_VERDICT_CN = {
    PERSUADED_TENTATIVE: "听进去一点，先记作初步想法",
    PARTIALLY_TAKEN_KEEP_DOUBT: "接受了一部分，仍留着疑问",
    NOT_CONVINCED_YET: "暂时还没有被说服",
  };

  const RESOLUTION_MODE_META = {
    ACCEPT_CHOICE_KEEP_REASONS: { label: "照你的选，但原先顾虑保留", tone: "warm" },
    KEEP_OWN_STANCE: { label: "各自保留原判", tone: "accent" },
    COMPROMISE_MIDDLE: { label: "采取折中方案", tone: "green" },
    REVISED_WITH_NEW_EVIDENCE: { label: "因新事实更新判断", tone: "green" },
  };

  const COMMITMENT_KIND_CN = {
    BOOK_OR_ITEM_RESERVATION: "留货预订",
    SCHEDULED_APPOINTMENT: "共同约定",
    INDEPENDENT_NPC_PLAN: "街坊自理安排",
  };

  const COMMITMENT_STATUS_META = {
    ORDERED: { label: "等货中", tone: "accent" },
    WAITING_ARRIVAL: { label: "等货中", tone: "accent" },
    DELAYED_RESCHEDULED: { label: "延期改期", tone: "warm" },
    ARRIVED_HOLDING: { label: "已到店留存", tone: "green" },
    PICKED_UP: { label: "已取走", tone: "neutral" },
    HOLD_EXPIRED: { label: "保留期满转上架", tone: "warm" },
    SCHEDULED: { label: "已约好", tone: "accent" },
    ACTIVE_WINDOW: { label: "正在约定时间", tone: "green" },
    RESCHEDULED_INDOOR: { label: "遇雨改室内", tone: "warm" },
    FULFILLED: { label: "已履约", tone: "green" },
    MISSED_BY_SUBJECT: { label: "错过了时段", tone: "neutral" },
    PLANNED: { label: "街坊计划中", tone: "neutral" },
    IN_PROGRESS: { label: "正在进行", tone: "accent" },
    COMPLETED: { label: "已完成", tone: "neutral" },
    CANCELLED_BY_WEATHER: { label: "因雨取消", tone: "danger" },
    CANCELLED_WEATHER: { label: "因雨取消", tone: "danger" },
    CANCELLED_WITH_NOTICE: { label: "已告知取消", tone: "neutral" },
  };

  const NOTICE_KIND_CN = {
    RESERVATION_ARRIVED: "到货通知",
    RESERVATION_DELAYED: "到货延期",
    RESERVATION_HOLD_EXPIRED: "留存期满",
    TEMPORARY_CLOSE: "临时店休",
    WEATHER_CANCELLED: "雨天停摆",
    WEATHER_RESCHEDULED: "遇雨改室内",
    OUTDOOR_STALL: "门外小摊",
    NEW_TOPIC_READY: "街坊新话题",
    LIMITED_BATCH_ARRIVAL: "限量到店",
  };

  const TARGET_KIND_CN = {
    reading: "读物",
    booklet: "小册",
    draft: "草稿",
    note: "笔记",
    object: "小物",
    stance: "主见",
    record: "记录",
  };

  const REASON_FACET_CN = {
    price: "价格",
    cost: "花费",
    wait: "排队耗时",
    queue: "等位",
    taste: "口味",
    distance: "路程",
    weather: "天气",
    energy: "精力",
    time: "时间",
    general: "考量",
  };

  const ERROR_LABELS_CN = {
    SYCOPHANTIC_REASON_ERASURE_FORBIDDEN: "不允许抹掉原本的顾虑与理由",
    BARE_INSISTENCE_NOT_EVIDENCE: "仅凭口头坚持不算新的事实依据",
    COERCION_NOT_PERSUASION: "催促或施压不算真诚劝导，请写一句具体理由或新信息",
    TENTATIVE_GUESS_CANNOT_FORM_STANCE: "暂且猜想不能直接升格为稳定主见",
    FORBIDDEN_ACTOR_SIDE: "这项操作需要本人侧确认，伴侣端无法代为执行",
    FORBIDDEN_PARTNER_ACTION: "这项操作需要本人侧确认，伴侣端无法代为执行",
    SMUGGLED_ACTOR_FIELD: "请求里包含受限字段，已被安全拦截",
    FORBIDDEN_CLIENT_KEY: "请求里包含受限字段，已被安全拦截",
    CLIENT_IDENTITY_REFUSED: "请求里包含受限身份字段，已被安全拦截",
    RETROACTIVE_FABRICATION_FORBIDDEN: "不允许事后补造背景或私密字段",
    GENERATION_COOLDOWN_ACTIVE: "这家小店刚刚上新过，可换一家店看看或隔一阵再来",
    ITEM_OUT_OF_STOCK: "这件货已经售罄了",
    BLIND_CHOICE_ALREADY_RESOLVED: "这项共同选择已经落定了",
    BLIND_CHOICE_NOT_REVEALED: "双方都落笔揭晓之后才能展开讨论",
    PARTNER_ALREADY_COMMITTED: "你已经提交过自己的选择了",
    INVALID_OPTIONS: "请填写 2 至 4 个不重复的选项",
    INVALID_OPTION_ID: "所选选项无效，请重新点选后再提交",
    INVALID_STORE_ID: "请选择有效的小店后再刷新上新",
    MISSING_REQUIRED_FIELDS: "请把必填项填写完整后再提交",
    MISSING_ACTION: "缺少操作指令，请刷新页面后重试",
    BAD_JSON: "提交内容格式有误，请稍后重试",
    INVALID_FIELDS: "填写的内容格式不完整，请检查后再提交",
    OPERATION_KEY_CONFLICT: "请求标识冲突，请刷新后重试",
    INVALID_GENERATION_MODE: "上新模式参数有误，请刷新后重试",
    LLM_UNCONFIGURED: "尚未配置外接大模型，请先前往「设置 -> 模型与通道」配置",
    LLM_GENERATION_FAILED: "外接模型本次未能生成可用新货，原货架保持不变，可稍后重试或改用离线免费上新",
    REQUEST_BUDGET_DAILY_TOKEN_BUDGET: "今日外接模型生成令牌额度已满，可改用「刷新上新（离线免费）」",
    REQUEST_BUDGET_UTC_DAY_LIMIT: "今日外接模型生成次数已达上限，可改用「刷新上新（离线免费）」",
    REQUEST_BUDGET_REFUSED: "今日外接模型生成额度受限，可改用「刷新上新（离线免费）」",
    INVALID_PROPOSAL_FORMAT: "外接模型返回格式未通过货架校验，原货架保持不变，请稍后重试",
    FORBIDDEN_CSRF: "页面校验已过期，请刷新后重试",
    CSRF_TOKEN_INVALID: "页面校验已过期，请刷新后重试",
    HTTP_403: "当前操作没有执行权限",
    HTTP_409: "当前状态已变化或存在限制，请刷新后查看",
    HTTP_429: "今日外接模型生成额度受限，请稍后再试或使用离线免费上新",
    HTTP_502: "外接模型服务暂时未返回有效结果，请稍后重试或检查模型服务",
    HTTP_503: "尚未配置外接大模型，请先前往「设置 -> 模型与通道」配置",
    LIVING_AGENCY_UNAVAILABLE: "生活后台暂未连接，启动后自动同步",
    WORLD_COMMITMENTS_UNAVAILABLE: "街角动态服务暂未连接，启动后自动同步",
  };

  let opSeq = 0;

  const state = {
    agencyDoc: null,
    worldDoc: null,
    fetchedAt: 0,
    inFlight: null,
    loading: false,
    busyAction: "",
    shelfFeedback: null,
    collapsed: false,
    activeForm: "", // "" | "new_choice" | "new_topic" | "new_appointment" | "custom_reserve"
    selectedStoreId: "cafe",
    selectedOptionsByChoice: {},
    reasonDraftsByChoice: {},
    discussDraftsByChoice: {},
    persuadeDraftsByStance: {},
    formDrafts: {
      bcTopic: "",
      bcPrompt: "",
      bcOpt1: "",
      bcOpt2: "",
      bcOpt3: "",
      bcOpt4: "",
      topicName: "",
      topicPrompt: "",
      aptVenue: "bookstore",
      aptTitle: "",
      aptPreset: "plus_2h",
      aptWeatherSensitive: true,
      rsvVenue: "bookstore",
      rsvTitle: "",
    },
    refreshTimer: 0,
    initialized: false,
  };

  function idName() {
    if (typeof global.getIdentityName === "function") {
      const n = String(global.getIdentityName() || "").trim();
      if (n) return n;
    }
    if (global.Ident && typeof global.Ident.name === "string" && global.Ident.name.trim()) {
      return global.Ident.name.trim();
    }
    return "TA";
  }

  function idPron() {
    if (typeof global.subjectPronoun === "function") {
      const p = String(global.subjectPronoun() || "").trim();
      if (p) return p;
    }
    if (global.Ident && typeof global.Ident.pronoun === "string" && global.Ident.pronoun.trim()) {
      return global.Ident.pronoun.trim();
    }
    return "TA";
  }

  function safeText(val, fallback) {
    if (val === null || val === undefined) return fallback || "";
    if (typeof val === "string") return val;
    if (typeof val === "number" || typeof val === "boolean") return String(val);
    if (typeof val === "object") {
      const keys = [
        "text_cn",
        "label_cn",
        "title_cn",
        "name_cn",
        "summary_cn",
        "note_cn",
        "item_label_cn",
        "custom_label_cn",
        "base_name_cn",
        "description_cn",
        "text",
        "label",
        "title",
        "name",
      ];
      for (let i = 0; i < keys.length; i++) {
        const cand = val[keys[i]];
        if (typeof cand === "string" && cand.trim()) return cand.trim();
      }
      return fallback || "";
    }
    return fallback || "";
  }

  function esc(val) {
    const s = safeText(val, "");
    return s
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function readCSRFToken() {
    if (typeof document !== "undefined" && document.querySelector) {
      const meta = document.querySelector('meta[name="nyairo-csrf"]');
      if (meta) {
        const tok = String(meta.getAttribute("content") || "").trim();
        if (tok) return tok;
      }
    }
    if (global.__nyairoCSRF) return String(global.__nyairoCSRF).trim();
    return "";
  }

  function makeOpKey(prefix) {
    opSeq += 1;
    return "ui_" + String(prefix || "op") + "_" + Date.now() + "_" + opSeq;
  }

  function notify(msg, kind) {
    if (typeof global.showToast === "function") {
      global.showToast(msg, kind || "");
    }
  }

  function formatErrMsg(doc, fallback) {
    const code = String((doc && (doc.reason_code || doc.error_code || doc.reason || doc.error)) || "").trim();
    if (code && Object.prototype.hasOwnProperty.call(ERROR_LABELS_CN, code)) {
      return ERROR_LABELS_CN[code];
    }
    const upper = code.toUpperCase();
    if (upper && Object.prototype.hasOwnProperty.call(ERROR_LABELS_CN, upper)) {
      return ERROR_LABELS_CN[upper];
    }
    const httpStatus = Number((doc && (doc._httpStatus || doc.http_status || doc.status_code)) || 0);
    if (httpStatus === 403) return ERROR_LABELS_CN.HTTP_403;
    if (httpStatus === 409) return ERROR_LABELS_CN.HTTP_409;
    if (httpStatus === 429) return ERROR_LABELS_CN.HTTP_429;
    if (httpStatus === 502) return ERROR_LABELS_CN.HTTP_502;
    if (httpStatus === 503) return ERROR_LABELS_CN.HTTP_503;
    const detail = safeText(doc && (doc.detail || doc.reason), "").trim();
    if (detail && /[\u4e00-\u9fff]/.test(detail) && !/[A-Z_]{4,}/.test(detail)) {
      return detail;
    }
    return fallback || "操作暂未完成，请稍后重试";
  }

  function extractLLMStatus(worldData) {
    const raw = (worldData && typeof worldData === "object" && worldData.llm_generator_status && typeof worldData.llm_generator_status === "object")
      ? worldData.llm_generator_status
      : null;
    if (!raw) return null;
    return {
      configured: raw.configured === true,
      provider: safeText(raw.provider, "").trim(),
      model_name: safeText(raw.model_name, "").trim(),
      endpoint_host: safeText(raw.endpoint_host, "").trim(),
      api_key_present: raw.api_key_present === true,
      stale_bridge_detected: raw.stale_bridge_detected === true,
      default_generation_mode: safeText(raw.default_generation_mode, "offline").trim() || "offline",
      source: safeText(raw.source, "none").trim() || "none",
    };
  }

  function openModelSettings() {
    if (typeof global.navGo === "function") {
      global.navGo("settings:model", "nav");
      return;
    }
    if (typeof document !== "undefined") {
      const btn = document.querySelector('[data-subnav="settings:model"]');
      if (btn && typeof btn.click === "function") {
        btn.click();
      }
    }
  }

  function renderExternalLLMBar(worldData, worldOk) {
    const llmStatus = extractLLMStatus(worldData);
    const isConfigured = !!(llmStatus && llmStatus.configured);
    let dotClass = "v09-llm-dot unconfigured";
    let labelText = "外接大模型：未配置（当前走离线模板）";

    if (isConfigured) {
      dotClass = "v09-llm-dot configured";
      const modelLbl = llmStatus.model_name || llmStatus.provider || "已配置外接模型";
      const hostPart = llmStatus.endpoint_host ? (" · " + llmStatus.endpoint_host) : "";
      labelText = "外接大模型：" + modelLbl + "（已配置" + hostPart + "）";
    } else if (state.fetchedAt === 0) {
      labelText = "外接大模型：正在读取配置状态...";
    } else if (!worldOk && !llmStatus) {
      labelText = "外接大模型：生活后台暂未连接（可先配置模型与通道）";
    }

    const staleBadgeHtml = (llmStatus && llmStatus.stale_bridge_detected)
      ? '<span class="v09-badge warm">WSL 网桥 IP 已自动纠偏</span>'
      : "";

    return (
      '<div class="v09-llm-bar' + (isConfigured ? ' configured' : ' unconfigured') + '" id="v09ExternalLLMBar">' +
        '<div class="v09-llm-bar-main">' +
          '<span class="' + dotClass + '" aria-hidden="true"></span>' +
          '<span class="v09-llm-bar-text">' + esc(labelText) + '</span>' +
          staleBadgeHtml +
        '</div>' +
        '<div class="v09-llm-bar-actions">' +
          '<button type="button" class="v09-btn v09-llm-settings-btn" id="v09OpenModelSettingsBtn" data-v09-open-model-settings="1">模型与通道设置</button>' +
        '</div>' +
      '</div>'
    );
  }

  function formatShortTime(iso) {
    if (!iso || typeof iso !== "string") return "";
    const dt = new Date(iso);
    if (!isNaN(dt.getTime())) {
      const mm = String(dt.getMonth() + 1).padStart(2, "0");
      const dd = String(dt.getDate()).padStart(2, "0");
      const hh = String(dt.getHours()).padStart(2, "0");
      const mi = String(dt.getMinutes()).padStart(2, "0");
      return mm + "-" + dd + " " + hh + ":" + mi;
    }
    const m = iso.match(/(\d{2}-\d{2})T(\d{2}:\d{2})/);
    if (m) return m[1] + " " + m[2];
    const t = iso.match(/T(\d{2}:\d{2})/);
    if (t) return t[1];
    return "";
  }

  function formatLocalISO(dateObj) {
    const d = dateObj instanceof Date ? dateObj : new Date();
    const pad = function (n) { return String(n).padStart(2, "0"); };
    const offMin = -d.getTimezoneOffset();
    const sign = offMin >= 0 ? "+" : "-";
    const absOff = Math.abs(offMin);
    const offH = pad(Math.floor(absOff / 60));
    const offM = pad(absOff % 60);
    return (
      d.getFullYear() +
      "-" + pad(d.getMonth() + 1) +
      "-" + pad(d.getDate()) +
      "T" + pad(d.getHours()) +
      ":" + pad(d.getMinutes()) +
      ":" + pad(d.getSeconds()) +
      sign + offH + ":" + offM
    );
  }

  function computeAppointmentPresetISO(preset) {
    const now = new Date();
    if (preset === "tomorrow_10") {
      const t = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 10, 0, 0);
      return formatLocalISO(t);
    }
    if (preset === "tomorrow_15") {
      const t = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 15, 0, 0);
      return formatLocalISO(t);
    }
    if (preset === "plus_6h") {
      return formatLocalISO(new Date(now.getTime() + 6 * 3600 * 1000));
    }
    return formatLocalISO(new Date(now.getTime() + 2 * 3600 * 1000));
  }

  function extractData(doc) {
    if (!doc || typeof doc !== "object") return {};
    if (doc.data && typeof doc.data === "object") return doc.data;
    return doc;
  }

  function isDocOk(doc) {
    return !!(doc && typeof doc === "object" && doc.ok === true && doc.unavailable !== true);
  }

  function isHomeTabActive() {
    if (typeof document === "undefined") return false;
    const pg = document.getElementById("page-her");
    return !!(pg && pg.classList.contains("on"));
  }

  function isEditingInsideStrip() {
    if (typeof document === "undefined") return false;
    const active = document.activeElement;
    if (!active) return false;
    const host = document.getElementById(STRIP_HOST_ID);
    if (!host || !host.contains(active)) return false;
    const tag = String(active.tagName || "").toUpperCase();
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
  }

  async function apiGet(url) {
    if (typeof global.fetch !== "function") {
      return { ok: false, unavailable: true, reason_code: "UNAVAILABLE" };
    }
    try {
      const resp = await global.fetch(url, {
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      const doc = await resp.json().catch(function () { return null; });
      if (doc && typeof doc === "object") {
        if (!resp.ok && doc.ok !== false) doc.ok = false;
        doc._httpStatus = resp.status;
        return doc;
      }
      return {
        ok: false,
        unavailable: resp.status >= 500 || resp.status === 0,
        _httpStatus: resp.status,
        reason_code: "HTTP_" + String(resp.status || 0),
      };
    } catch (err) {
      return { ok: false, unavailable: true, reason_code: "LIVING_AGENCY_UNAVAILABLE" };
    }
  }

  async function apiPost(url, payload) {
    if (typeof global.fetch !== "function") {
      return { ok: false, unavailable: true, reason_code: "UNAVAILABLE" };
    }
    const headers = {
      "Content-Type": "application/json",
      Accept: "application/json",
    };
    const csrf = readCSRFToken();
    if (csrf) headers["X-Nyairo-CSRF"] = csrf;
    try {
      const resp = await global.fetch(url, {
        method: "POST",
        credentials: "same-origin",
        headers: headers,
        body: JSON.stringify(payload || {}),
      });
      const doc = await resp.json().catch(function () { return null; });
      if (doc && typeof doc === "object") {
        if (!resp.ok && doc.ok !== false) doc.ok = false;
        doc._httpStatus = resp.status;
        return doc;
      }
      return {
        ok: false,
        _httpStatus: resp.status,
        reason_code: resp.status === 403 ? "HTTP_403" : (resp.status === 409 ? "HTTP_409" : "HTTP_" + String(resp.status || 0)),
      };
    } catch (err) {
      return { ok: false, unavailable: true, reason_code: "LIVING_AGENCY_UNAVAILABLE" };
    }
  }

  function broadcastUpdated() {
    if (typeof document !== "undefined" && typeof document.dispatchEvent === "function" && typeof CustomEvent === "function") {
      document.dispatchEvent(new CustomEvent("nyairo:v09-living-agency-updated", {
        detail: getCachedSnapshot(),
      }));
    }
  }

  function getCachedSnapshot() {
    return {
      agencyDoc: state.agencyDoc,
      worldDoc: state.worldDoc,
      agency: extractData(state.agencyDoc),
      world: extractData(state.worldDoc),
      agencyOk: isDocOk(state.agencyDoc),
      worldOk: isDocOk(state.worldDoc),
      fetchedAt: state.fetchedAt,
      hasData: state.fetchedAt > 0,
    };
  }

  async function refreshAll(opts) {
    const options = opts && typeof opts === "object" ? opts : {};
    const force = options.force === true;
    const silent = options.silent === true;

    if (!force && state.inFlight) {
      return state.inFlight;
    }
    if (!force && state.fetchedAt > 0 && (Date.now() - state.fetchedAt) < CACHE_TTL_MS) {
      return getCachedSnapshot();
    }

    if (!silent) {
      state.loading = true;
      renderStrip();
    }

    const task = (async function () {
      const results = await Promise.all([
        apiGet(API_LIVING_AGENCY),
        apiGet(API_WORLD_COMMITMENTS),
      ]);
      state.agencyDoc = results[0];
      state.worldDoc = results[1];
      state.fetchedAt = Date.now();
      state.loading = false;
      renderStrip();
      broadcastUpdated();
      return getCachedSnapshot();
    })();

    state.inFlight = task;
    try {
      return await task;
    } finally {
      if (state.inFlight === task) state.inFlight = null;
      state.loading = false;
    }
  }

  function buildVenueLabelMap(worldData) {
    const map = Object.assign({}, VENUE_LABELS_DEFAULT);
    const npcs = Array.isArray(worldData.npcs) ? worldData.npcs : [];
    for (let i = 0; i < npcs.length; i++) {
      const npc = npcs[i];
      if (!npc || typeof npc !== "object") continue;
      const vid = safeText(npc.venue_id, "").trim();
      const sname = safeText(npc.shop_name_cn || npc.venue_name_cn, "").trim();
      if (vid && sname) {
        map[vid] = sname;
      }
    }
    return map;
  }

  function resolveOptionLabel(bc, optId) {
    const raw = safeText(optId, "").trim();
    if (!raw) return "未选";
    if (raw.toUpperCase() === "UNDECIDED") return "暂时选不出来";
    const opts = Array.isArray(bc && bc.options) ? bc.options : [];
    for (let i = 0; i < opts.length; i++) {
      const o = opts[i];
      if (typeof o === "string") {
        if ("opt_" + (i + 1) === raw || o === raw) return o;
      } else if (o && String(o.option_id || "") === raw) {
        return safeText(o.label_cn || o.label, raw);
      }
    }
    return raw;
  }

  function formatReasonListHtml(reasons) {
    const arr = Array.isArray(reasons) ? reasons : [];
    if (!arr.length) {
      return '<div class="v09-muted">未附详细理由</div>';
    }
    return '<ul class="v09-reason-list">' + arr.map(function (r) {
      if (typeof r === "string") {
        return '<li>' + esc(r) + '</li>';
      }
      if (!r || typeof r !== "object") return "";
      const facetRaw = safeText(r.facet, "").toLowerCase();
      const facetLbl = REASON_FACET_CN[facetRaw] || (facetRaw && facetRaw !== "general" ? facetRaw : "");
      const txt = safeText(r.text_cn || r.text || r.summary_cn, "");
      if (!txt) return "";
      return '<li>' + (facetLbl ? '<span class="v09-facet-tag">' + esc(facetLbl) + '</span> ' : '') + esc(txt) + '</li>';
    }).filter(Boolean).join("") + '</ul>';
  }

  function truncateSha(sha) {
    const clean = safeText(sha, "").trim();
    if (!clean) return "";
    return clean.length > 12 ? (clean.slice(0, 12) + "...") : clean;
  }

  function renderBlindChoicesSection(agencyData, who, pron) {
    const choicesRaw = Array.isArray(agencyData.blind_choices) ? agencyData.blind_choices : [];
    const sorted = choicesRaw.slice().sort(function (a, b) {
      const aRes = String((a && a.status) || "") === "RESOLVED" ? 1 : 0;
      const bRes = String((b && b.status) || "") === "RESOLVED" ? 1 : 0;
      if (aRes !== bRes) return aRes - bRes;
      return safeText(b && b.updated_at, "").localeCompare(safeText(a && a.updated_at, ""));
    });

    const newChoiceFormHtml = state.activeForm === "new_choice"
      ? (
        '<div class="v09-inline-panel" data-v09-form="new_choice">' +
          '<div class="v09-sub-title">发起一次「先各自选 · 再揭晓」</div>' +
          '<div class="v09-field-row">' +
            '<input type="text" class="v09-input" id="v09BcTopic" maxlength="100" placeholder="想一起定什么？如：今晚吃什么" value="' + esc(state.formDrafts.bcTopic) + '">' +
          '</div>' +
          '<div class="v09-field-row">' +
            '<input type="text" class="v09-input" id="v09BcPrompt" maxlength="180" placeholder="补充说明或背景条件（选填）" value="' + esc(state.formDrafts.bcPrompt) + '">' +
          '</div>' +
          '<div class="v09-opt-grid">' +
            '<input type="text" class="v09-input" id="v09BcOpt1" maxlength="60" placeholder="选项 1（必填）" value="' + esc(state.formDrafts.bcOpt1) + '">' +
            '<input type="text" class="v09-input" id="v09BcOpt2" maxlength="60" placeholder="选项 2（必填）" value="' + esc(state.formDrafts.bcOpt2) + '">' +
            '<input type="text" class="v09-input" id="v09BcOpt3" maxlength="60" placeholder="选项 3（选填）" value="' + esc(state.formDrafts.bcOpt3) + '">' +
            '<input type="text" class="v09-input" id="v09BcOpt4" maxlength="60" placeholder="选项 4（选填）" value="' + esc(state.formDrafts.bcOpt4) + '">' +
          '</div>' +
          '<div class="v09-actions-row">' +
            '<button type="button" class="v09-btn primary" data-v09-act="submit_open_blind_choice">发布盲选</button>' +
            '<button type="button" class="v09-btn" data-v09-act="close_form">收起</button>' +
          '</div>' +
        '</div>'
      )
      : "";

    if (!sorted.length) {
      return newChoiceFormHtml +
        '<div class="v09-empty">当前还没有进行中的共同盲选。遇到拿主意的小事，点右上角「发起盲选」，两边各自写好后再同时拆封。</div>';
    }

    const itemsHtml = sorted.slice(0, 6).map(function (bc) {
      if (!bc || typeof bc !== "object") return "";
      const cid = safeText(bc.choice_id, "");
      const status = String(bc.status || "OPEN_AWAITING_BOTH").toUpperCase();
      const topic = safeText(bc.topic_cn, "未命名选择");
      const prompt = safeText(bc.prompt_cn, "");
      const options = Array.isArray(bc.options) ? bc.options : [];
      const sha = safeText(bc.subject_commit_sha256, "");
      const shortSha = truncateSha(sha);

      let badgeHtml = "";
      let bodyHtml = "";

      if (status === "OPEN_SUBJECT_COMMITTED" || status === "OPEN_AWAITING_BOTH") {
        const isSealed = status === "OPEN_SUBJECT_COMMITTED";
        badgeHtml = isSealed
          ? '<span class="v09-badge warm">' + esc(who) + ' 已暗中封存选择</span>' +
            (shortSha ? '<span class="v09-hash-chip" title="' + esc(sha) + '">封存 ' + esc(shortSha) + '</span>' : '')
          : '<span class="v09-badge neutral">待双方各自落笔</span>';

        const chosenOpt = state.selectedOptionsByChoice[cid] || "";
        const draftReason = state.reasonDraftsByChoice[cid] || "";

        const optBtnsHtml = options.map(function (o, idx) {
          if (typeof o === "string") {
            const oid = "opt_" + (idx + 1);
            const isSel = chosenOpt === oid;
            return '<button type="button" class="v09-opt-btn' + (isSel ? ' selected' : '') + '" data-v09-pick-choice="' + esc(cid) + '" data-v09-pick-opt="' + esc(oid) + '">' + esc(o) + '</button>';
          }
          if (!o || typeof o !== "object") return "";
          const oid = safeText(o.option_id, "opt_" + (idx + 1));
          const lbl = safeText(o.label_cn || o.label, oid);
          const isSel = chosenOpt === oid;
          return '<button type="button" class="v09-opt-btn' + (isSel ? ' selected' : '') + '" data-v09-pick-choice="' + esc(cid) + '" data-v09-pick-opt="' + esc(oid) + '">' + esc(lbl) + '</button>';
        }).join("") +
          '<button type="button" class="v09-opt-btn subtle' + (chosenOpt === "UNDECIDED" ? ' selected' : '') + '" data-v09-pick-choice="' + esc(cid) + '" data-v09-pick-opt="UNDECIDED">暂时拿不准</button>';

        bodyHtml =
          '<div class="v09-muted">' +
            (isSealed
              ? (esc(who) + ' 已写好选择并加密封存，你提交后双方选择与原由会同时揭晓。')
              : ('你可以先选好并封存，' + esc(who) + ' 在自己落笔前看不到你的答案。')) +
          '</div>' +
          '<div class="v09-opt-bar">' + optBtnsHtml + '</div>' +
          '<div class="v09-inline-row">' +
            '<input type="text" class="v09-input" data-v09-bc-reason="' + esc(cid) + '" maxlength="200" placeholder="写一句你的理由（选填）" value="' + esc(draftReason) + '">' +
            '<button type="button" class="v09-btn primary" data-v09-submit-choice="' + esc(cid) + '">' +
              (isSealed ? "提交并揭晓" : "先封存我的选择") +
            '</button>' +
          '</div>';
      } else if (status === "OPEN_PARTNER_COMMITTED") {
        const myPickLbl = resolveOptionLabel(bc, bc.partner_choice_id);
        const myReason = safeText(bc.partner_reason_cn, "");
        badgeHtml = '<span class="v09-badge accent">我已提交 · 等 ' + esc(who) + ' 落笔</span>';
        bodyHtml =
          '<div class="v09-kv-line"><strong>我的选择：</strong>' + esc(myPickLbl) + (myReason ? ('（' + esc(myReason) + '）') : '') + '</div>' +
          '<div class="v09-muted">' + esc(who) + ' 落笔前看不到你的选项，等 ' + esc(pron) + ' 提交后两边自动同时揭晓。</div>';
      } else if (status === "REVEALED" || status === "DISCUSSED" || status === "RESOLVED") {
        // Post-reveal: REVEALED / DISCUSSED / RESOLVED
        const sealOk = bc.commit_seal_verified === true;
        const sealTampered = bc.commit_seal_verified === false;
        const statusLabel = status === "RESOLVED" ? "已落定" : (status === "DISCUSSED" ? "已交换看法" : "已双边揭晓");
        const subjPickId = bc.initial_subject_choice_id || bc.subject_choice_id;
        const subjPickLbl = resolveOptionLabel(bc, subjPickId);
        const subjReasons = Array.isArray(bc.initial_subject_reasons) && bc.initial_subject_reasons.length
          ? bc.initial_subject_reasons
          : (Array.isArray(bc.subject_reasons) ? bc.subject_reasons : []);
        const partPickLbl = resolveOptionLabel(bc, bc.partner_choice_id);
        const partReason = safeText(bc.partner_reason_cn, "");
        const resMode = safeText(bc.resolution_mode, "").toUpperCase();
        const resMeta = RESOLUTION_MODE_META[resMode] || null;
        const reservations = Array.isArray(bc.retained_reservations) ? bc.retained_reservations : [];
        const notes = Array.isArray(bc.discussion_notes) ? bc.discussion_notes : [];
        const resNote = safeText(bc.resolution_note_cn, "");
        const changedMind = safeText(bc.what_changed_mind_cn, "");

        badgeHtml =
          '<span class="v09-badge ' + (status === "RESOLVED" ? "green" : "accent") + '">' + esc(statusLabel) + '</span>' +
          (sealOk
            ? '<span class="v09-badge green" title="' + esc(sha) + '">封存校验一致' + (shortSha ? (' · ' + esc(shortSha)) : '') + '</span>'
            : (sealTampered ? '<span class="v09-badge danger">封存校验异常</span>' : ''));

        let resolutionHtml = "";
        if (resMode || reservations.length) {
          const adoptedLbl = bc.adopted_action_choice_id ? resolveOptionLabel(bc, bc.adopted_action_choice_id) : "";
          const prefLbl = bc.preferred_judgment_choice_id ? resolveOptionLabel(bc, bc.preferred_judgment_choice_id) : "";
          const isKeepReasons = resMode === "ACCEPT_CHOICE_KEEP_REASONS";
          resolutionHtml += '<div class="v09-res-block' + (isKeepReasons ? ' keep-reasons' : '') + '">';
          if (resMeta) {
            resolutionHtml += '<div class="v09-res-head"><span class="v09-badge ' + esc(resMeta.tone) + '">' + esc(resMeta.label) + '</span>';
            if (adoptedLbl) {
              resolutionHtml += '<span class="v09-muted">执行：' + esc(adoptedLbl) + '</span>';
            }
            if (prefLbl && prefLbl !== adoptedLbl) {
              resolutionHtml += '<span class="v09-muted">' + esc(who) + ' 原判倾向：' + esc(prefLbl) + '</span>';
            }
            resolutionHtml += '</div>';
          }
          if (reservations.length) {
            resolutionHtml +=
              '<div class="v09-reservation-callout">' +
                '<div class="v09-reservation-title">' +
                  (isKeepReasons ? ('照你的选，但 ' + esc(who) + ' 原先顾虑保留：') : (esc(who) + ' 保留的原有考量：')) +
                '</div>' +
                formatReasonListHtml(reservations) +
              '</div>';
          }
          if (changedMind) {
            resolutionHtml += '<div class="v09-muted">改判新依据：' + esc(changedMind) + '</div>';
          }
          if (resNote) {
            resolutionHtml += '<div class="v09-muted">收尾附注：' + esc(resNote) + '</div>';
          }
          resolutionHtml += '</div>';
        }

        const notesHtml = notes.length
          ? '<div class="v09-discuss-log">' + notes.slice(-3).map(function (n) {
              if (!n || typeof n !== "object") return "";
              const spk = String(n.speaker || "").toLowerCase() === "subject" ? who : "我";
              const msg = safeText(n.message_cn || n.note_cn, "");
              if (!msg) return "";
              return '<div class="v09-discuss-row"><strong>' + esc(spk) + '：</strong>' + esc(msg) + '</div>';
            }).join("") + '</div>'
          : "";

        const discussInputHtml = (status === "REVEALED" || status === "DISCUSSED")
          ? (
            '<div class="v09-inline-row">' +
              '<input type="text" class="v09-input" data-v09-bc-discuss="' + esc(cid) + '" maxlength="260" placeholder="顺着两边理由补充新信息或折中建议..." value="' + esc(state.discussDraftsByChoice[cid] || "") + '">' +
              '<button type="button" class="v09-btn" data-v09-send-discuss="' + esc(cid) + '">聊聊理由</button>' +
            '</div>'
          )
          : "";

        bodyHtml =
          '<div class="v09-choice-compare">' +
            '<div class="v09-compare-col">' +
              '<div class="v09-compare-label">' + esc(who) + ' 的原始选择</div>' +
              '<div class="v09-compare-pick">' + esc(subjPickLbl) + '</div>' +
              formatReasonListHtml(subjReasons) +
            '</div>' +
            '<div class="v09-compare-col">' +
              '<div class="v09-compare-label">我的选择</div>' +
              '<div class="v09-compare-pick">' + esc(partPickLbl) + '</div>' +
              '<div class="v09-muted">' + esc(partReason || "未附额外说明") + '</div>' +
            '</div>' +
          '</div>' +
          resolutionHtml +
          notesHtml +
          discussInputHtml;
      } else {
        badgeHtml = '<span class="v09-badge">' + esc(status || "未知状态") + '</span>';
        bodyHtml = '<div class="v09-muted">当前盲选状态暂不可展开。</div>';
      }

      return (
        '<div class="v09-item-box" data-v09-choice-id="' + esc(cid) + '">' +
          '<div class="v09-item-head">' +
            '<strong class="v09-item-title">' + esc(topic) + '</strong>' +
            '<div class="v09-badge-group">' + badgeHtml + '</div>' +
          '</div>' +
          (prompt ? '<div class="v09-muted">' + esc(prompt) + '</div>' : '') +
          bodyHtml +
        '</div>'
      );
    }).join("");

    return newChoiceFormHtml + '<div class="v09-list">' + itemsHtml + '</div>';
  }

  function renderGrowthStancesSection(agencyData, who, pron) {
    const stances = Array.isArray(agencyData.growth_stances) ? agencyData.growth_stances : [];

    const newTopicFormHtml = state.activeForm === "new_topic"
      ? (
        '<div class="v09-inline-panel" data-v09-form="new_topic">' +
          '<div class="v09-sub-title">提一个留白新话题（不预塞观点，由 ' + esc(pron) + ' 从经历里慢慢长出主见）</div>' +
          '<div class="v09-field-row">' +
            '<input type="text" class="v09-input" id="v09TopicName" maxlength="100" placeholder="话题名称，如：慢焙茎茶 / 夜间海边露营" value="' + esc(state.formDrafts.topicName) + '">' +
          '</div>' +
          '<div class="v09-field-row">' +
            '<input type="text" class="v09-input" id="v09TopicPrompt" maxlength="180" placeholder="想抛给彼此琢磨的小问题（选填）" value="' + esc(state.formDrafts.topicPrompt) + '">' +
          '</div>' +
          '<div class="v09-actions-row">' +
            '<button type="button" class="v09-btn primary" data-v09-act="submit_register_topic">登记留白话题</button>' +
            '<button type="button" class="v09-btn" data-v09-act="close_form">收起</button>' +
          '</div>' +
        '</div>'
      )
      : "";

    if (!stances.length) {
      return newTopicFormHtml +
        '<div class="v09-empty">' + esc(who) + ' 眼下还没有公开的主见留痕。点「提个新话题」可以从一张白纸慢慢聊起。</div>';
    }

    const rowsHtml = stances.slice(0, 8).map(function (st) {
      if (!st || typeof st !== "object") return "";
      const sid = safeText(st.stance_id, "");
      const topic = safeText(st.topic_cn, "未命名话题");
      const status = String(st.status || "UNFORMED").toUpperCase();
      const stMeta = STANCE_STATUS_META[status] || { label: status, tone: "neutral" };
      const provKey = safeText(st.provenance_tier, "").toLowerCase();
      const provLbl = PROVENANCE_LABELS_CN[provKey] || "";
      const summary = safeText(st.stance_summary_cn, status === "UNFORMED" ? "这件事我还没想过" : "");
      const doubts = Array.isArray(st.doubts_cn) ? st.doubts_cn : [];
      const verdictKey = safeText(st.latest_persuasion_verdict, "").toUpperCase();
      const verdictLbl = PERSUASION_VERDICT_CN[verdictKey] || "";
      const draftArg = state.persuadeDraftsByStance[sid] || "";

      return (
        '<div class="v09-item-box compact" data-v09-stance-id="' + esc(sid) + '">' +
          '<div class="v09-item-head">' +
            '<strong class="v09-item-title">' + esc(topic) + '</strong>' +
            '<div class="v09-badge-group">' +
              '<span class="v09-badge ' + esc(stMeta.tone) + '">' + esc(stMeta.label) + '</span>' +
              (provLbl ? '<span class="v09-badge subtle">' + esc(provLbl) + '</span>' : '') +
            '</div>' +
          '</div>' +
          (summary ? '<div class="v09-body-text">' + esc(summary) + '</div>' : '') +
          (doubts.length
            ? '<div class="v09-muted">留着的疑问：' + doubts.slice(0, 2).map(esc).join("；") + '</div>'
            : '') +
          (verdictLbl
            ? '<div class="v09-muted">上次劝导回音：' + esc(verdictLbl) + '</div>'
            : '') +
          (sid
            ? (
              '<div class="v09-inline-row">' +
                '<input type="text" class="v09-input" data-v09-persuade-inp="' + esc(sid) + '" maxlength="260" placeholder="分享具体理由或事实与 ' + esc(pron) + ' 商量..." value="' + esc(draftArg) + '">' +
                '<button type="button" class="v09-btn" data-v09-persuade-btn="' + esc(sid) + '">温和劝导</button>' +
              '</div>'
            )
            : '') +
        '</div>'
      );
    }).join("");

    return newTopicFormHtml + '<div class="v09-list">' + rowsHtml + '</div>';
  }

  function renderWorldShelfCard(worldData, worldOk, who) {
    const venueMap = buildVenueLabelMap(worldData);
    const catalog = (worldData.dynamic_catalog && typeof worldData.dynamic_catalog === "object") ? worldData.dynamic_catalog : {};
    const items = Array.isArray(catalog.items) ? catalog.items : [];
    const events = Array.isArray(catalog.events) ? catalog.events : [];
    const notices = Array.isArray(worldData.venue_notices) ? worldData.venue_notices : [];
    const commitments = Array.isArray(worldData.commitments) ? worldData.commitments : [];

    const storeChoices = ["cafe", "bookstore", "home_goods_store", "craft_corner"];
    const storeOptsHtml = storeChoices.map(function (sid) {
      return '<option value="' + esc(sid) + '"' + (state.selectedStoreId === sid ? ' selected' : '') + '>' + esc(venueMap[sid] || sid) + '</option>';
    }).join("");

    const aptVenueOpts = ["bookstore", "cafe", "home_goods_store", "craft_corner", "porch_market"].map(function (vid) {
      return '<option value="' + esc(vid) + '"' + (state.formDrafts.aptVenue === vid ? ' selected' : '') + '>' + esc(venueMap[vid] || vid) + '</option>';
    }).join("");

    const rsvVenueOpts = storeChoices.map(function (vid) {
      return '<option value="' + esc(vid) + '"' + (state.formDrafts.rsvVenue === vid ? ' selected' : '') + '>' + esc(venueMap[vid] || vid) + '</option>';
    }).join("");

    const aptFormHtml = state.activeForm === "new_appointment"
      ? (
        '<div class="v09-inline-panel" data-v09-form="new_appointment">' +
          '<div class="v09-sub-title">约个碰面 / 街角计划</div>' +
          '<div class="v09-field-row">' +
            '<select class="v09-select" id="v09AptVenue" aria-label="选择地点">' + aptVenueOpts + '</select>' +
            '<select class="v09-select" id="v09AptPreset" aria-label="约定时间">' +
              '<option value="plus_2h"' + (state.formDrafts.aptPreset === "plus_2h" ? ' selected' : '') + '>2 小时后</option>' +
              '<option value="plus_6h"' + (state.formDrafts.aptPreset === "plus_6h" ? ' selected' : '') + '>6 小时后</option>' +
              '<option value="tomorrow_10"' + (state.formDrafts.aptPreset === "tomorrow_10" ? ' selected' : '') + '>明天上午 10:00</option>' +
              '<option value="tomorrow_15"' + (state.formDrafts.aptPreset === "tomorrow_15" ? ' selected' : '') + '>明天下午 15:00</option>' +
            '</select>' +
          '</div>' +
          '<div class="v09-field-row">' +
            '<input type="text" class="v09-input" id="v09AptTitle" maxlength="100" placeholder="一起做什么？如：去旧书铺翻刚到的旧画册" value="' + esc(state.formDrafts.aptTitle) + '">' +
          '</div>' +
          '<div class="v09-actions-row">' +
            '<label class="v09-check-lbl"><input type="checkbox" id="v09AptWeather"' + (state.formDrafts.aptWeatherSensitive ? ' checked' : '') + '> 遇雨自动提醒或转室内</label>' +
            '<button type="button" class="v09-btn primary" data-v09-act="submit_appointment">记下约定</button>' +
            '<button type="button" class="v09-btn" data-v09-act="close_form">收起</button>' +
          '</div>' +
        '</div>'
      )
      : "";

    const customReserveFormHtml = state.activeForm === "custom_reserve"
      ? (
        '<div class="v09-inline-panel" data-v09-form="custom_reserve">' +
          '<div class="v09-sub-title">请街角店家帮忙留一件货或书</div>' +
          '<div class="v09-field-row">' +
            '<select class="v09-select" id="v09RsvVenue" aria-label="选择店铺">' + rsvVenueOpts + '</select>' +
            '<input type="text" class="v09-input" id="v09RsvTitle" maxlength="100" placeholder="想留的书名或物品，如：海边建筑手绘小册" value="' + esc(state.formDrafts.rsvTitle) + '">' +
          '</div>' +
          '<div class="v09-actions-row">' +
            '<button type="button" class="v09-btn primary" data-v09-act="submit_custom_reserve">请店家留一份</button>' +
            '<button type="button" class="v09-btn" data-v09-act="close_form">收起</button>' +
          '</div>' +
        '</div>'
      )
      : "";

    // Dynamic shop items
    const llmStatus = extractLLMStatus(worldData);
    const llmConfigured = !!(llmStatus && llmStatus.configured);
    const isBusyOffline = state.busyAction === "generate_arrivals_offline";
    const isBusyLLM = state.busyAction === "generate_arrivals_llm";
    const isAnyBusy = !!state.busyAction;

    let shelfFeedbackHtml = "";
    if (isBusyLLM) {
      shelfFeedbackHtml =
        '<div class="v09-llm-feedback loading" id="v09ShelfFeedback" role="status">' +
          '<span class="v09-llm-feedback-text">正在让外接模型想新货...</span>' +
        '</div>';
    } else if (state.shelfFeedback && state.shelfFeedback.text) {
      const fbTone = safeText(state.shelfFeedback.tone, "ok");
      shelfFeedbackHtml =
        '<div class="v09-llm-feedback ' + esc(fbTone) + '" id="v09ShelfFeedback" role="status">' +
          '<span class="v09-llm-feedback-text">' + esc(state.shelfFeedback.text) + '</span>' +
          '<div class="v09-llm-feedback-actions">' +
            (state.shelfFeedback.showSettingsBtn
              ? '<button type="button" class="v09-btn primary" data-v09-open-model-settings="1">去模型与通道设置</button>'
              : '') +
            '<button type="button" class="v09-btn" data-v09-act="dismiss_shelf_feedback">收起提示</button>' +
          '</div>' +
        '</div>';
    }

    let itemsHtml = "";
    if (!worldOk && !items.length) {
      itemsHtml = '<div class="v09-empty">生活后台暂未连接，启动后可查看街角上新库存与未完约定。</div>';
    } else if (!items.length) {
      itemsHtml = '<div class="v09-empty">货架上暂时还没上当季新货，选家小店点「刷新上新（离线免费）」或「AI 脑洞上新」即可生成实物库存。</div>';
    } else {
      itemsHtml = '<div class="v09-list">' + items.slice(0, 6).map(function (it) {
        if (!it || typeof it !== "object") return "";
        const itemId = safeText(it.catalog_item_id, "");
        const storeId = safeText(it.store_id, "cafe");
        const storeLbl = venueMap[storeId] || storeId;
        const name = safeText(it.name_cn || it.name, "街角上新小物");
        const desc = safeText(it.description_cn || it.description, "");
        const tplLbl = TEMPLATE_LABELS_CN[safeText(it.template_id, "")] || "";
        const srcKind = safeText(it.source_kind, "").toLowerCase();
        const isLLMItem = srcKind === "llm" || srcKind.indexOf("llm") >= 0;
        const rem = Number(it.stock_remaining);
        const initStock = Number(it.stock_initial);
        const stockRem = Number.isFinite(rem) ? rem : 0;
        const stockBadge = stockRem > 0
          ? '<span class="v09-badge green">余 ' + stockRem + (Number.isFinite(initStock) && initStock > 0 ? ('/' + initStock) : '') + ' 件</span>'
          : '<span class="v09-badge danger">已售罄</span>';
        const priceNum = Number(it.price);
        const priceTxt = Number.isFinite(priceNum) && priceNum > 0 ? (priceNum + " 日元") : "";
        const hasTin = !!(it.reusable_container_spec && typeof it.reusable_container_spec === "object");

        return (
          '<div class="v09-item-box compact">' +
            '<div class="v09-item-head">' +
              '<strong class="v09-item-title">' + esc(name) + '</strong>' +
              '<div class="v09-badge-group">' +
                stockBadge +
                (isLLMItem ? '<span class="v09-badge accent">AI 脑洞</span>' : '') +
                (tplLbl ? '<span class="v09-badge subtle">' + esc(tplLbl) + '</span>' : '') +
                (hasTin ? '<span class="v09-badge warm">空盒可留用</span>' : '') +
              '</div>' +
            '</div>' +
            '<div class="v09-muted">' + esc(storeLbl) + (priceTxt ? (' · ' + esc(priceTxt)) : '') + (desc ? (' · ' + esc(desc)) : '') + '</div>' +
            '<div class="v09-actions-row">' +
              '<button type="button" class="v09-btn" data-v09-reserve-item="' + esc(itemId) + '" data-v09-reserve-venue="' + esc(storeId) + '" data-v09-reserve-title="' + esc(name) + '">请店家留一份</button>' +
            '</div>' +
          '</div>'
        );
      }).join("") + '</div>';
    }

    // Seasonal events if any
    const eventsHtml = events.length
      ? '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">当季小活动</div>' +
          '<div class="v09-list">' + events.slice(0, 3).map(function (ev) {
            if (!ev || typeof ev !== "object") return "";
            const title = safeText(ev.title_cn || ev.name_cn, "街角小活动");
            const venueLbl = venueMap[safeText(ev.venue_id, "")] || safeText(ev.venue_id, "镇上");
            const tplLbl = EVENT_TEMPLATE_LABELS_CN[safeText(ev.template_id, "")] || "街角活动";
            const desc = safeText(ev.description_cn || ev.reason_notice_cn, "");
            return '<div class="v09-mini-row"><strong>' + esc(title) + '</strong> · <span class="v09-badge subtle">' + esc(tplLbl) + '</span> · ' + esc(venueLbl) + (desc ? (' · ' + esc(desc)) : '') + '</div>';
          }).join("") + '</div>' +
        '</div>'
      : "";

    // Venue notices
    const activeNotices = notices.filter(function (n) { return n && n.is_active !== false; });
    const noticesHtml = activeNotices.length
      ? '<div class="v09-list">' + activeNotices.slice(-4).reverse().map(function (ntc) {
          const vid = safeText(ntc.venue_id, "");
          const vLbl = venueMap[vid] || vid || "街角门店";
          const kLbl = NOTICE_KIND_CN[safeText(ntc.notice_kind, "").toUpperCase()] || "门牌告示";
          const txt = safeText(ntc.text_cn, "");
          const ts = formatShortTime(ntc.posted_at);
          return (
            '<div class="v09-notice-row">' +
              '<div class="v09-item-head">' +
                '<span class="v09-badge warm">' + esc(kLbl) + '</span>' +
                '<span class="v09-muted">' + esc(vLbl) + (ts ? (' · ' + esc(ts)) : '') + '</span>' +
              '</div>' +
              '<div class="v09-body-text">' + esc(txt) + '</div>' +
            '</div>'
          );
        }).join("") + '</div>'
      : '<div class="v09-muted">街角各家店铺门牌如常，暂无临时雨天停摆或特别告示。</div>';

    // Commitments
    const sortedCommitments = commitments.slice().sort(function (a, b) {
      const aTerm = (a && a.is_terminal) ? 1 : 0;
      const bTerm = (b && b.is_terminal) ? 1 : 0;
      if (aTerm !== bTerm) return aTerm - bTerm;
      return safeText(b && b.updated_at, "").localeCompare(safeText(a && a.updated_at, ""));
    });

    const commitmentsHtml = sortedCommitments.length
      ? '<div class="v09-list">' + sortedCommitments.slice(0, 6).map(function (cm) {
          if (!cm || typeof cm !== "object") return "";
          const kind = safeText(cm.kind, "").toUpperCase();
          const kindLbl = COMMITMENT_KIND_CN[kind] || "约定";
          const stKey = safeText(cm.state || cm.status, "ORDERED").toUpperCase();
          const stMeta = COMMITMENT_STATUS_META[stKey] || { label: stKey, tone: "neutral" };
          const title = safeText(cm.title_cn || cm.item_name_cn, "未完约定");
          const vLbl = venueMap[safeText(cm.venue_id, "")] || safeText(cm.venue_id, "");
          const npcName = safeText(cm.npc_display_name, "");
          const dueIso = cm.next_due_at || cm.arrival_due_at || cm.window_start_at || cm.hold_until_at || "";
          const dueStr = formatShortTime(dueIso);
          const reqBy = safeText(cm.requested_by, "").toLowerCase();
          const reqLbl = reqBy === "subject" ? who : (reqBy === "partner" ? "我" : (reqBy === "npc" ? (npcName || "街坊") : ""));
          const hist = Array.isArray(cm.history) ? cm.history : [];
          const lastNote = hist.length ? safeText(hist[hist.length - 1] && hist[hist.length - 1].note_cn, "") : "";

          return (
            '<div class="v09-item-box compact">' +
              '<div class="v09-item-head">' +
                '<strong class="v09-item-title">' + esc(title) + '</strong>' +
                '<div class="v09-badge-group">' +
                  '<span class="v09-badge subtle">' + esc(kindLbl) + '</span>' +
                  '<span class="v09-badge ' + esc(stMeta.tone) + '">' + esc(stMeta.label) + '</span>' +
                '</div>' +
              '</div>' +
              '<div class="v09-muted">' +
                [vLbl, npcName, reqLbl ? ("发起：" + reqLbl) : "", dueStr ? ("时间：" + dueStr) : ""].filter(Boolean).map(esc).join(" · ") +
              '</div>' +
              (lastNote ? '<div class="v09-muted">' + esc(lastNote) + '</div>' : '') +
            '</div>'
          );
        }).join("") + '</div>'
      : '<div class="v09-muted">眼下没有挂着的留货或碰面约定，街坊平时安静休眠零空转。</div>';

    const llmBtnTitle = llmConfigured
      ? "调用已配置的外接大模型结合当季风物构思新货"
      : "尚未配置外接大模型，点击查看配置指引";

    return (
      '<article class="v09-card" id="v09CardWorldShelf">' +
        '<div class="v09-card-head">' +
          '<h3 class="v09-card-title">街角上新货架 · 街坊未完约定与门牌动态</h3>' +
          '<div class="v09-card-tools">' +
            '<select class="v09-select compact" id="v09StoreSelect" aria-label="选择上新小店"' + (isAnyBusy ? ' disabled' : '') + '>' + storeOptsHtml + '</select>' +
            '<button type="button" class="v09-btn" id="v09GenOfflineBtn" data-v09-act="generate_arrivals_offline"' + (isAnyBusy ? ' disabled' : '') + '>' + (isBusyOffline ? "离线刷新中..." : "刷新上新（离线免费）") + '</button>' +
            '<button type="button" class="v09-btn ' + (llmConfigured ? 'primary' : 'v09-btn-llm-unconfigured') + '" id="v09GenLLMBtn" data-v09-act="generate_arrivals_llm" data-llm-configured="' + (llmConfigured ? '1' : '0') + '" title="' + esc(llmBtnTitle) + '"' + (isAnyBusy ? ' disabled' : '') + '>' + (isBusyLLM ? "正在让外接模型想新货..." : "AI 脑洞上新") + '</button>' +
          '</div>' +
        '</div>' +
        shelfFeedbackHtml +
        '<div class="v09-card-tools-bar">' +
          '<button type="button" class="v09-btn" data-v09-toggle-form="new_appointment">约个碰面/计划</button>' +
          '<button type="button" class="v09-btn" data-v09-toggle-form="custom_reserve">请店家留一份</button>' +
        '</div>' +
        aptFormHtml +
        customReserveFormHtml +
        '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">街角动态货架（' + items.length + '）</div>' +
          itemsHtml +
        '</div>' +
        eventsHtml +
        '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">门牌与天气告示（' + activeNotices.length + '）</div>' +
          noticesHtml +
        '</div>' +
        '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">街坊未完约定（' + commitments.length + '）</div>' +
          commitmentsHtml +
        '</div>' +
      '</article>'
    );
  }

  function renderObjectsTaxonomyCard(agencyData, agencyOk, who, pron) {
    const objects = Array.isArray(agencyData.repurposed_objects) ? agencyData.repurposed_objects : [];
    const categories = Array.isArray(agencyData.custom_categories) ? agencyData.custom_categories : [];
    const catItems = Array.isArray(agencyData.categorized_items) ? agencyData.categorized_items : [];
    const capSummary = (agencyData.capability_gaps_summary && typeof agencyData.capability_gaps_summary === "object")
      ? agencyData.capability_gaps_summary
      : {};
    const topGaps = Array.isArray(capSummary.top_gaps) ? capSummary.top_gaps : [];

    // Objects HTML
    let objectsHtml = "";
    if (!agencyOk && !objects.length) {
      objectsHtml = '<div class="v09-empty">生活后台暂未连接，启动后可查看公开的旧物改用与手写标签。</div>';
    } else if (!objects.length) {
      objectsHtml = '<div class="v09-empty">' + esc(who) + ' 眼下还没有公开贴签改用的旧物容器；等空点心盒、旧茶罐或案头杯碗派上新用处，会自然长在这里。</div>';
    } else {
      objectsHtml = '<div class="v09-list">' + objects.slice(0, 8).map(function (obj) {
        if (!obj || typeof obj !== "object") return "";
        const customLbl = safeText(obj.custom_label_cn, "").trim();
        const baseName = safeText(obj.base_name_cn || obj.object_kind, "旧物容器");
        const locHint = safeText(obj.location_hint_cn, "");
        const stored = Array.isArray(obj.stored_items) ? obj.stored_items : [];
        const cap = Number(obj.capacity_slots);
        const capStr = Number.isFinite(cap) && cap > 0 ? (stored.length + "/" + cap + " 件") : (stored.length + " 件");
        const isDrinkOccupied = (obj.drinkware === true && stored.length > 0) || obj.occupied_for_drink === true;
        const notes = Array.isArray(obj.notes) ? obj.notes : [];

        const storedChipsHtml = stored.length
          ? '<div class="v09-chip-row">' + stored.slice(0, 8).map(function (si) {
              const lbl = safeText(si && (si.item_label_cn || si.label_cn || si.title_cn), "");
              return lbl ? '<span class="v09-chip">' + esc(lbl) + '</span>' : "";
            }).filter(Boolean).join("") + '</div>'
          : '<div class="v09-muted">里面暂时空着</div>';

        const notesHtml = notes.length
          ? '<div class="v09-note-list">' + notes.slice(-3).map(function (nt) {
              const txt = safeText(nt && (nt.note_cn || nt.text_cn), "");
              const ts = formatShortTime(nt && (nt.created_at || nt.at));
              if (!txt) return "";
              return '<div class="v09-muted">' + (ts ? ('[' + esc(ts) + '] ') : '') + esc(txt) + '</div>';
            }).filter(Boolean).join("") + '</div>'
          : "";

        return (
          '<div class="v09-item-box compact">' +
            '<div class="v09-item-head">' +
              '<strong class="v09-item-title">' +
                (customLbl ? ('「' + esc(customLbl) + '」') : esc(baseName)) +
              '</strong>' +
              '<div class="v09-badge-group">' +
                '<span class="v09-badge subtle">收存 ' + esc(capStr) + '</span>' +
                (isDrinkOccupied ? '<span class="v09-badge warm">装有小物 · 暂不可泡茶</span>' : '') +
              '</div>' +
            '</div>' +
            '<div class="v09-muted">' +
              (customLbl ? ('原物：' + esc(baseName)) : '') +
              (customLbl && locHint ? ' · ' : '') +
              (locHint ? ('位置：' + esc(locHint)) : '') +
            '</div>' +
            storedChipsHtml +
            notesHtml +
          '</div>'
        );
      }).join("") + '</div>';
    }

    // Group categorized_items by category_id
    const itemsByCat = {};
    for (let i = 0; i < catItems.length; i++) {
      const ci = catItems[i];
      if (!ci || typeof ci !== "object") continue;
      const cid = safeText(ci.category_id, "");
      if (!cid) continue;
      if (!itemsByCat[cid]) itemsByCat[cid] = [];
      itemsByCat[cid].push(ci);
    }

    // Custom categories HTML (graceful blank-start [])
    let catsHtml = "";
    if (!categories.length) {
      catsHtml = '<div class="v09-empty">' + esc(who) + ' 还没有自己发明新的分类小架（留白开局，不预设任何固定标签；等读过书、记下疑问或整理小物时，会由 ' + esc(pron) + ' 自己起名长出来）。</div>';
    } else {
      catsHtml = '<div class="v09-list">' + categories.slice(0, 8).map(function (cat) {
        if (!cat || typeof cat !== "object") return "";
        const cid = safeText(cat.category_id, "");
        const title = safeText(cat.title_cn, "未命名分类");
        const desc = safeText(cat.description_cn, "");
        const archived = cat.archived === true;
        const rows = itemsByCat[cid] || [];
        const cnt = rows.length || Number(cat.item_count || 0);

        const rowsHtml = rows.length
          ? '<div class="v09-shelf-items">' + rows.slice(0, 6).map(function (it) {
              const tTitle = safeText(it.target_title_cn || it.title_cn, "条目");
              const tKind = TARGET_KIND_CN[safeText(it.target_kind, "").toLowerCase()] || "";
              const ann = safeText(it.annotation_cn, "");
              const revHist = Array.isArray(it.revision_history) ? it.revision_history : [];
              const moveHtml = revHist.length
                ? '<div class="v09-move-log">' + revHist.slice(-2).map(function (mv) {
                    if (!mv || typeof mv !== "object") return "";
                    const movedAt = formatShortTime(mv.moved_at);
                    const fromT = safeText(mv.from_category_title_cn, "原分类");
                    const toT = safeText(mv.to_category_title_cn, title);
                    const reason = safeText(mv.reason_for_move_cn, "");
                    return '<div class="v09-move-line">' +
                      (movedAt ? ('[' + esc(movedAt) + '] ') : '') +
                      '从「' + esc(fromT) + '」移至「' + esc(toT) + '」' +
                      (reason ? ('：' + esc(reason)) : '') +
                    '</div>';
                  }).filter(Boolean).join("") + '</div>'
                : "";

              return (
                '<div class="v09-shelf-item">' +
                  '<div class="v09-shelf-item-top">' +
                    '<span><strong>' + esc(tTitle) + '</strong>' + (tKind ? (' · ' + esc(tKind)) : '') + '</span>' +
                  '</div>' +
                  (ann ? '<div class="v09-muted">' + esc(ann) + '</div>' : '') +
                  moveHtml +
                '</div>'
              );
            }).join("") + '</div>'
          : '<div class="v09-muted">这个小架目前还空着</div>';

        return (
          '<div class="v09-item-box compact">' +
            '<div class="v09-item-head">' +
              '<strong class="v09-item-title">「' + esc(title) + '」</strong>' +
              '<div class="v09-badge-group">' +
                '<span class="v09-badge accent">' + esc(cnt) + ' 项</span>' +
                (archived ? '<span class="v09-badge neutral">已归档</span>' : '') +
              '</div>' +
            '</div>' +
            (desc ? '<div class="v09-muted">' + esc(desc) + '</div>' : '') +
            rowsHtml +
          '</div>'
        );
      }).join("") + '</div>';
    }

    const capGapCount = Number(capSummary.total_clusters || topGaps.length || 0);
    const capGapHtml = capGapCount > 0
      ? '<div class="v09-cap-foot">真实受阻能力线索：' + capGapCount + ' 类（已过滤临时售罄与店休摩擦）</div>'
      : "";

    return (
      '<article class="v09-card" id="v09CardObjectsTaxonomy">' +
        '<div class="v09-card-head">' +
          '<h3 class="v09-card-title">旧物新用 · 自发明分类小架</h3>' +
          '<span class="v09-badge subtle">旧物 ' + objects.length + ' · 分类架 ' + categories.length + '</span>' +
        '</div>' +
        '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">公开的旧物新用容器（' + objects.length + '）</div>' +
          objectsHtml +
        '</div>' +
        '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">' + esc(who) + ' 自发明的分类小架（' + categories.length + '）</div>' +
          catsHtml +
        '</div>' +
        capGapHtml +
      '</article>'
    );
  }

  function renderStrip() {
    if (typeof document === "undefined") return;
    const host = document.getElementById(STRIP_HOST_ID);
    if (!host) return;

    const who = idName();
    const pron = idPron();
    const agencyOk = isDocOk(state.agencyDoc);
    const worldOk = isDocOk(state.worldDoc);
    const agencyData = extractData(state.agencyDoc);
    const worldData = extractData(state.worldDoc);

    const choicesCount = Array.isArray(agencyData.blind_choices) ? agencyData.blind_choices.length : 0;
    const stancesCount = Array.isArray(agencyData.growth_stances) ? agencyData.growth_stances.length : 0;
    const itemsCount = (worldData.dynamic_catalog && Array.isArray(worldData.dynamic_catalog.items))
      ? worldData.dynamic_catalog.items.length
      : 0;
    const activeCommitCount = Array.isArray(worldData.active_commitments)
      ? worldData.active_commitments.length
      : (Array.isArray(worldData.commitments) ? worldData.commitments.length : 0);
    const catCount = Array.isArray(agencyData.custom_categories) ? agencyData.custom_categories.length : 0;

    let statusPillText = "正在读取...";
    let statusDotClass = "v09-dot";
    if (state.fetchedAt > 0) {
      if (agencyOk || worldOk) {
        statusPillText = "盲选 " + choicesCount + " · 主见 " + stancesCount + " · 上新 " + itemsCount + " · 约定 " + activeCommitCount + " · 分类架 " + catCount;
        statusDotClass = "v09-dot online";
      } else {
        statusPillText = "离线待连接";
        statusDotClass = "v09-dot offline";
      }
    }

    const card1Html =
      '<article class="v09-card" id="v09CardBlindChoice">' +
        '<div class="v09-card-head">' +
          '<h3 class="v09-card-title">「先各自选 · 再揭晓」与真立场留痕</h3>' +
          '<div class="v09-card-tools">' +
            '<button type="button" class="v09-btn primary" data-v09-toggle-form="new_choice">发起盲选</button>' +
            '<button type="button" class="v09-btn" data-v09-toggle-form="new_topic">提个新话题</button>' +
          '</div>' +
        '</div>' +
        '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">双边盲选与顾虑留痕（' + choicesCount + '）</div>' +
          renderBlindChoicesSection(agencyData, who, pron) +
        '</div>' +
        '<div class="v09-sub-block">' +
          '<div class="v09-sub-title">' + esc(who) + ' 的主见成长（' + stancesCount + '）</div>' +
          renderGrowthStancesSection(agencyData, who, pron) +
        '</div>' +
      '</article>';

    const llmBarHtml = renderExternalLLMBar(worldData, worldOk);
    const card2Html = renderWorldShelfCard(worldData, worldOk, who);
    const card3Html = renderObjectsTaxonomyCard(agencyData, agencyOk, who, pron);

    host.innerHTML =
      '<div class="v09-strip-shell">' +
        '<div class="v09-strip-header">' +
          '<div class="v09-strip-title-row">' +
            '<span class="' + statusDotClass + '" aria-hidden="true"></span>' +
            '<span class="v09-strip-title">独立立场 · 街角动态 · 自用小架</span>' +
            '<span class="v09-meta-pill">' + esc(statusPillText) + '</span>' +
          '</div>' +
          '<div class="v09-strip-actions">' +
            '<button type="button" class="v09-btn" id="v09RefreshBtn"' + (state.loading ? ' disabled' : '') + '>' + (state.loading ? "同步中..." : "刷新") + '</button>' +
            '<button type="button" class="v09-btn" id="v09CollapseBtn" aria-expanded="' + (state.collapsed ? "false" : "true") + '">' + (state.collapsed ? "展开" : "收起") + '</button>' +
          '</div>' +
        '</div>' +
        llmBarHtml +
        (state.collapsed
          ? ''
          : ('<div class="v09-cards-grid">' + card1Html + card2Html + card3Html + '</div>')) +
      '</div>';

    bindStripEvents(host);
  }

  function applyMutationResponse(targetKey, doc) {
    if (doc && doc.ok && doc.data && typeof doc.data === "object") {
      if (targetKey === "agency") {
        state.agencyDoc = doc;
      } else if (targetKey === "world") {
        state.worldDoc = doc;
      }
      state.fetchedAt = Date.now();
      renderStrip();
      broadcastUpdated();
      return true;
    }
    return false;
  }

  async function generateShopArrivals(mode) {
    const genMode = mode === "llm" ? "llm" : "offline";
    const worldData = extractData(state.worldDoc);
    const llmStatus = extractLLMStatus(worldData);
    if (genMode === "llm" && (!llmStatus || !llmStatus.configured)) {
      const tip = "尚未配置外接大模型，请先前往「设置 -> 模型与通道」配置。";
      state.shelfFeedback = { tone: "warn", text: tip, showSettingsBtn: true };
      renderStrip();
      notify(tip);
      return;
    }
    if (state.busyAction) return;

    const sid = state.selectedStoreId || "cafe";
    state.busyAction = genMode === "llm" ? "generate_arrivals_llm" : "generate_arrivals_offline";
    state.shelfFeedback = null;
    renderStrip();

    try {
      const res = await apiPost(API_WORLD_COMMITMENTS, {
        action: "operator_generate_shop_arrivals",
        operation_key: makeOpKey(genMode === "llm" ? "arrivals_llm" : "arrivals_off"),
        store_id: sid,
        trigger_reason: "OPERATOR_RESTOCK",
        generation_mode: genMode,
      });

      state.busyAction = "";

      if (!res || !res.ok) {
        const rc = String((res && (res.reason_code || res.error_code || res.reason || res.error)) || "").trim().toUpperCase();
        const isUnconfigured = rc === "LLM_UNCONFIGURED" || Number(res && res._httpStatus) === 503;
        const errMsg = formatErrMsg(
          res,
          genMode === "llm"
            ? "外接模型本次未能生成可用新货，原货架保持不变，请稍后重试或改用离线免费上新"
            : "街角离线刷新暂未完成，请稍后重试"
        );
        state.shelfFeedback = {
          tone: isUnconfigured ? "warn" : "error",
          text: errMsg,
          showSettingsBtn: isUnconfigured,
        };
        renderStrip();
        notify(errMsg);
        return;
      }

      const rcpt = (res.receipt && typeof res.receipt === "object")
        ? res.receipt
        : ((res.data && res.data.action_receipt && typeof res.data.action_receipt === "object")
          ? res.data.action_receipt
          : res);
      const regItems = Array.isArray(rcpt.registered_items)
        ? rcpt.registered_items
        : (Array.isArray(rcpt.items) ? rcpt.items : []);
      const regEvents = Array.isArray(rcpt.registered_events) ? rcpt.registered_events : [];
      const addedCount = regItems.length;
      const addedEvents = regEvents.length;

      let feedbackMsg = "";
      if (genMode === "llm") {
        const modelName = safeText(
          rcpt.model_name || res.model_name || (llmStatus && llmStatus.model_name),
          "外接模型"
        );
        const usage = (rcpt.usage && typeof rcpt.usage === "object")
          ? rcpt.usage
          : ((res.usage && typeof res.usage === "object") ? res.usage : {});
        let totalTokens = Number(usage.total_tokens);
        if (!Number.isFinite(totalTokens) || totalTokens <= 0) {
          const pt = Number(usage.prompt_tokens) || 0;
          const ct = Number(usage.completion_tokens) || 0;
          totalTokens = pt + ct;
        }
        const tokSuffix = totalTokens > 0 ? ("，本次消耗 " + totalTokens + " tokens") : "";
        if (addedCount > 0) {
          feedbackMsg = "外接模型 " + modelName + " 新上了 " + addedCount + " 件货" + tokSuffix;
        } else if (addedEvents > 0) {
          feedbackMsg = "外接模型 " + modelName + " 新增了 " + addedEvents + " 项街角小活动" + tokSuffix;
        } else {
          feedbackMsg = "外接模型 " + modelName + " 已完成本次上新检查" + tokSuffix;
        }
      } else {
        feedbackMsg = addedCount > 0
          ? ("已按当季风物离线免费上新 " + addedCount + " 件货（零模型调用）")
          : "街角小店已按当季风物摆出新货（离线免费，零模型调用）";
      }

      state.shelfFeedback = { tone: "ok", text: feedbackMsg, showSettingsBtn: false };
      if (!applyMutationResponse("world", res)) {
        renderStrip();
      }
      notify(feedbackMsg, "ok");
    } finally {
      if (state.busyAction) {
        state.busyAction = "";
        renderStrip();
      }
    }
  }

  async function runAgencyAction(payload, okMsg, onSuccess) {
    if (state.busyAction) return;
    state.busyAction = String(payload.action || "agency");
    try {
      const res = await apiPost(API_LIVING_AGENCY, payload);
      if (!res || !res.ok) {
        notify(formatErrMsg(res, "操作未能完成"));
        return;
      }
      if (typeof onSuccess === "function") onSuccess(res);
      if (!applyMutationResponse("agency", res)) {
        await refreshAll({ force: true, silent: true });
      }
      notify(okMsg, "ok");
    } finally {
      state.busyAction = "";
    }
  }

  async function runWorldAction(payload, okMsg, onSuccess) {
    if (state.busyAction) return;
    state.busyAction = String(payload.action || "world");
    try {
      const res = await apiPost(API_WORLD_COMMITMENTS, payload);
      if (!res || !res.ok) {
        notify(formatErrMsg(res, "街角操作未能完成"));
        return;
      }
      if (typeof onSuccess === "function") onSuccess(res);
      if (!applyMutationResponse("world", res)) {
        await refreshAll({ force: true, silent: true });
      }
      notify(okMsg, "ok");
    } finally {
      state.busyAction = "";
    }
  }

  function bindStripEvents(host) {
    const refreshBtn = host.querySelector("#v09RefreshBtn");
    if (refreshBtn) {
      refreshBtn.addEventListener("click", function () {
        refreshAll({ force: true, silent: false });
      });
    }

    const collapseBtn = host.querySelector("#v09CollapseBtn");
    if (collapseBtn) {
      collapseBtn.addEventListener("click", function () {
        state.collapsed = !state.collapsed;
        renderStrip();
      });
    }

    const storeSel = host.querySelector("#v09StoreSelect");
    if (storeSel) {
      storeSel.addEventListener("change", function () {
        state.selectedStoreId = storeSel.value || "cafe";
      });
    }

    // Form toggles
    host.querySelectorAll("[data-v09-toggle-form]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const key = btn.getAttribute("data-v09-toggle-form") || "";
        state.activeForm = state.activeForm === key ? "" : key;
        renderStrip();
      });
    });

    const closeBtn = host.querySelector('[data-v09-act="close_form"]');
    if (closeBtn) {
      closeBtn.addEventListener("click", function () {
        state.activeForm = "";
        renderStrip();
      });
    }

    // Draft preservation on inputs
    const syncDraft = function (id, key) {
      const el = host.querySelector("#" + id);
      if (!el) return;
      el.addEventListener("input", function () {
        state.formDrafts[key] = el.value;
      });
      if (el.tagName === "SELECT") {
        el.addEventListener("change", function () {
          state.formDrafts[key] = el.value;
        });
      }
    };
    syncDraft("v09BcTopic", "bcTopic");
    syncDraft("v09BcPrompt", "bcPrompt");
    syncDraft("v09BcOpt1", "bcOpt1");
    syncDraft("v09BcOpt2", "bcOpt2");
    syncDraft("v09BcOpt3", "bcOpt3");
    syncDraft("v09BcOpt4", "bcOpt4");
    syncDraft("v09TopicName", "topicName");
    syncDraft("v09TopicPrompt", "topicPrompt");
    syncDraft("v09AptVenue", "aptVenue");
    syncDraft("v09AptPreset", "aptPreset");
    syncDraft("v09AptTitle", "aptTitle");
    syncDraft("v09RsvVenue", "rsvVenue");
    syncDraft("v09RsvTitle", "rsvTitle");

    const aptWeatherChk = host.querySelector("#v09AptWeather");
    if (aptWeatherChk) {
      aptWeatherChk.addEventListener("change", function () {
        state.formDrafts.aptWeatherSensitive = !!aptWeatherChk.checked;
      });
    }

    // Launch Blind Choice
    const openBcBtn = host.querySelector('[data-v09-act="submit_open_blind_choice"]');
    if (openBcBtn) {
      openBcBtn.addEventListener("click", function () {
        const topic = String((host.querySelector("#v09BcTopic") || {}).value || "").trim();
        const prompt = String((host.querySelector("#v09BcPrompt") || {}).value || "").trim();
        const rawOpts = [
          String((host.querySelector("#v09BcOpt1") || {}).value || "").trim(),
          String((host.querySelector("#v09BcOpt2") || {}).value || "").trim(),
          String((host.querySelector("#v09BcOpt3") || {}).value || "").trim(),
          String((host.querySelector("#v09BcOpt4") || {}).value || "").trim(),
        ].filter(Boolean);
        if (topic.length < 2) {
          notify("请先写个至少 2 个字的题目");
          return;
        }
        if (rawOpts.length < 2) {
          notify("请至少填写 2 个选项");
          return;
        }
        const options = rawOpts.slice(0, 4).map(function (lbl, idx) {
          return { option_id: "opt_" + (idx + 1), label_cn: lbl };
        });
        const payload = {
          action: "open_blind_choice",
          operation_key: makeOpKey("open_bc"),
          topic_cn: topic,
          options: options,
        };
        if (prompt) payload.prompt_cn = prompt;
        runAgencyAction(payload, "已发起双边盲选，双方各自落笔后同时揭晓。", function () {
          state.formDrafts.bcTopic = "";
          state.formDrafts.bcPrompt = "";
          state.formDrafts.bcOpt1 = "";
          state.formDrafts.bcOpt2 = "";
          state.formDrafts.bcOpt3 = "";
          state.formDrafts.bcOpt4 = "";
          state.activeForm = "";
        });
      });
    }

    // Pick option button inside an active blind choice
    host.querySelectorAll("[data-v09-pick-choice]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const cid = btn.getAttribute("data-v09-pick-choice") || "";
        const oid = btn.getAttribute("data-v09-pick-opt") || "";
        if (!cid || !oid) return;
        state.selectedOptionsByChoice[cid] = oid;
        renderStrip();
      });
    });

    // Reason draft for blind choice
    host.querySelectorAll("[data-v09-bc-reason]").forEach(function (inp) {
      inp.addEventListener("input", function () {
        const cid = inp.getAttribute("data-v09-bc-reason") || "";
        if (cid) state.reasonDraftsByChoice[cid] = inp.value;
      });
    });

    // Submit partner blind choice
    host.querySelectorAll("[data-v09-submit-choice]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const cid = btn.getAttribute("data-v09-submit-choice") || "";
        const chosen = state.selectedOptionsByChoice[cid] || "";
        if (!cid || !chosen) {
          notify("请先点选一个选项再提交");
          return;
        }
        const reasonVal = String(state.reasonDraftsByChoice[cid] || "").trim();
        const payload = {
          action: "partner_submit_blind_choice",
          operation_key: makeOpKey("sub_bc"),
          choice_id: cid,
          selected_choice_id: chosen,
        };
        if (reasonVal) payload.partner_reason_cn = reasonVal;
        runAgencyAction(payload, "已交出你的选择。", function () {
          delete state.selectedOptionsByChoice[cid];
          delete state.reasonDraftsByChoice[cid];
        });
      });
    });

    // Discuss blind choice draft & submit
    host.querySelectorAll("[data-v09-bc-discuss]").forEach(function (inp) {
      inp.addEventListener("input", function () {
        const cid = inp.getAttribute("data-v09-bc-discuss") || "";
        if (cid) state.discussDraftsByChoice[cid] = inp.value;
      });
    });
    host.querySelectorAll("[data-v09-send-discuss]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const cid = btn.getAttribute("data-v09-send-discuss") || "";
        const msg = String(state.discussDraftsByChoice[cid] || "").trim();
        if (msg.length < 2) {
          notify("请写一句至少 2 个字的讨论内容");
          return;
        }
        runAgencyAction({
          action: "partner_discuss_blind_choice",
          operation_key: makeOpKey("disc_bc"),
          choice_id: cid,
          message_cn: msg,
        }, "已把你的补充放进两边讨论里。", function () {
          delete state.discussDraftsByChoice[cid];
        });
      });
    });

    // Register unformed topic
    const regTopicBtn = host.querySelector('[data-v09-act="submit_register_topic"]');
    if (regTopicBtn) {
      regTopicBtn.addEventListener("click", function () {
        const topic = String((host.querySelector("#v09TopicName") || {}).value || "").trim();
        const prompt = String((host.querySelector("#v09TopicPrompt") || {}).value || "").trim();
        if (topic.length < 2) {
          notify("请写一个至少 2 个字的话题名称");
          return;
        }
        const payload = {
          action: "register_unformed_topic",
          operation_key: makeOpKey("topic"),
          topic_cn: topic,
        };
        if (prompt) payload.prompt_cn = prompt;
        runAgencyAction(payload, "已登记留白话题，等经历慢慢长出真实主见。", function () {
          state.formDrafts.topicName = "";
          state.formDrafts.topicPrompt = "";
          state.activeForm = "";
        });
      });
    }

    // Persuade stance draft & submit
    host.querySelectorAll("[data-v09-persuade-inp]").forEach(function (inp) {
      inp.addEventListener("input", function () {
        const sid = inp.getAttribute("data-v09-persuade-inp") || "";
        if (sid) state.persuadeDraftsByStance[sid] = inp.value;
      });
    });
    host.querySelectorAll("[data-v09-persuade-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const sid = btn.getAttribute("data-v09-persuade-btn") || "";
        const arg = String(state.persuadeDraftsByStance[sid] || "").trim();
        if (arg.length < 2) {
          notify("请写一句具体的理由或事实再商量");
          return;
        }
        runAgencyAction({
          action: "partner_persuade_stance",
          operation_key: makeOpKey("persuade"),
          stance_id: sid,
          partner_argument_cn: arg,
        }, "已温和递出你的理由，不强迫立刻改口。", function () {
          delete state.persuadeDraftsByStance[sid];
        });
      });
    });

    // 1-click jump to Settings -> Model & Channel
    host.querySelectorAll("[data-v09-open-model-settings]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        openModelSettings();
      });
    });

    const dismissFbBtn = host.querySelector('[data-v09-act="dismiss_shelf_feedback"]');
    if (dismissFbBtn) {
      dismissFbBtn.addEventListener("click", function () {
        state.shelfFeedback = null;
        renderStrip();
      });
    }

    // Generate deterministic offline shop arrivals
    const genOffBtn = host.querySelector('[data-v09-act="generate_arrivals_offline"]');
    if (genOffBtn) {
      genOffBtn.addEventListener("click", function () {
        generateShopArrivals("offline");
      });
    }

    // Generate external LLM shop arrivals
    const genLLMBtn = host.querySelector('[data-v09-act="generate_arrivals_llm"]');
    if (genLLMBtn) {
      genLLMBtn.addEventListener("click", function () {
        generateShopArrivals("llm");
      });
    }

    // One-click reserve from dynamic catalog item
    host.querySelectorAll("[data-v09-reserve-item]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const itemId = btn.getAttribute("data-v09-reserve-item") || "";
        const venueId = btn.getAttribute("data-v09-reserve-venue") || "cafe";
        const title = btn.getAttribute("data-v09-reserve-title") || "街角上新小物";
        const payload = {
          action: "place_partner_reservation",
          operation_key: makeOpKey("rsv"),
          venue_id: venueId,
          title_cn: title,
          arrival_in_hours: 12,
        };
        if (itemId) payload.item_id = itemId;
        runWorldAction(payload, "已请店家帮忙留一份「" + title + "」。");
      });
    });

    // Custom reservation submit
    const customRsvBtn = host.querySelector('[data-v09-act="submit_custom_reserve"]');
    if (customRsvBtn) {
      customRsvBtn.addEventListener("click", function () {
        const venueId = String((host.querySelector("#v09RsvVenue") || {}).value || "bookstore").trim();
        const title = String((host.querySelector("#v09RsvTitle") || {}).value || "").trim();
        if (!title) {
          notify("请写下想请店家留存的书名或物品");
          return;
        }
        runWorldAction({
          action: "place_partner_reservation",
          operation_key: makeOpKey("rsv_custom"),
          venue_id: venueId,
          title_cn: title,
          arrival_in_hours: 12,
        }, "已请店家记下留货：「" + title + "」。", function () {
          state.formDrafts.rsvTitle = "";
          state.activeForm = "";
        });
      });
    }

    // Propose shared appointment submit
    const aptBtn = host.querySelector('[data-v09-act="submit_appointment"]');
    if (aptBtn) {
      aptBtn.addEventListener("click", function () {
        const venueId = String((host.querySelector("#v09AptVenue") || {}).value || "bookstore").trim();
        const preset = String((host.querySelector("#v09AptPreset") || {}).value || "plus_2h").trim();
        const title = String((host.querySelector("#v09AptTitle") || {}).value || "").trim();
        const weatherSens = !!(host.querySelector("#v09AptWeather") && host.querySelector("#v09AptWeather").checked);
        if (!title) {
          notify("请写下这次碰面或计划的主题");
          return;
        }
        runWorldAction({
          action: "propose_shared_appointment",
          operation_key: makeOpKey("apt"),
          venue_id: venueId,
          title_cn: title,
          window_start_at: computeAppointmentPresetISO(preset),
          weather_sensitive: weatherSens,
        }, "已记下共同约定：「" + title + "」。", function () {
          state.formDrafts.aptTitle = "";
          state.activeForm = "";
        });
      });
    }
  }

  function scrollToStrip(cardId) {
    const phoneModal = typeof document !== "undefined" ? document.getElementById("v05PocketPhoneModal") : null;
    if (phoneModal && phoneModal.classList.contains("open")) {
      const closeBtn = document.getElementById("btnV05ClosePhone");
      if (closeBtn && typeof closeBtn.click === "function") {
        closeBtn.click();
      } else {
        phoneModal.classList.remove("open");
      }
    }
    if (!isHomeTabActive()) {
      const homeNavBtn = typeof document !== "undefined" ? document.querySelector('nav#nav button[data-nav="her"]') : null;
      if (homeNavBtn && typeof homeNavBtn.click === "function") {
        homeNavBtn.click();
      }
    }
    if (state.collapsed) {
      state.collapsed = false;
      renderStrip();
    }
    const target = typeof document !== "undefined"
      ? (document.getElementById(cardId || STRIP_HOST_ID) || document.getElementById(STRIP_HOST_ID))
      : null;
    if (target && typeof target.scrollIntoView === "function") {
      target.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  }

  function renderPocketMemoSummary(host) {
    if (!host) return;
    const who = idName();
    const snap = getCachedSnapshot();

    // Zero extra polling: use shared cache; only trigger one coalesced read if never fetched yet.
    if (!snap.hasData && !state.inFlight) {
      refreshAll({ force: false, silent: true });
    }

    const agency = snap.agency;
    const world = snap.world;
    const choices = Array.isArray(agency.blind_choices) ? agency.blind_choices : [];
    const sealedWaiting = choices.filter(function (c) {
      return c && String(c.status || "").toUpperCase() === "OPEN_SUBJECT_COMMITTED";
    }).length;
    const activeChoices = choices.filter(function (c) {
      return c && String(c.status || "").toUpperCase() !== "RESOLVED";
    }).length;
    const stances = Array.isArray(agency.growth_stances) ? agency.growth_stances : [];
    const objs = Array.isArray(agency.repurposed_objects) ? agency.repurposed_objects : [];
    const occupiedDrinkware = objs.filter(function (o) {
      return o && ((o.drinkware === true && Array.isArray(o.stored_items) && o.stored_items.length > 0) || o.occupied_for_drink === true);
    }).length;
    const cats = Array.isArray(agency.custom_categories) ? agency.custom_categories : [];
    const shelfItems = (world.dynamic_catalog && Array.isArray(world.dynamic_catalog.items))
      ? world.dynamic_catalog.items
      : [];
    const inStockItems = shelfItems.filter(function (it) { return it && Number(it.stock_remaining) > 0; }).length;
    const openCmts = Array.isArray(world.active_commitments)
      ? world.active_commitments.length
      : (Array.isArray(world.commitments) ? world.commitments.filter(function (c) { return c && !c.is_terminal; }).length : 0);
    const activeNotices = Array.isArray(world.venue_notices)
      ? world.venue_notices.filter(function (n) { return n && n.is_active !== false; }).length
      : 0;

    let statusLine = "";
    if (!snap.hasData) {
      statusLine = '<p>正在同步 ' + esc(who) + ' 的立场留痕、街角上新与自用小架...</p>';
    } else if (!snap.agencyOk && !snap.worldOk) {
      statusLine = '<p>生活后台暂未连接，启动后自动同步独立立场与街角动态。</p>';
    } else {
      statusLine =
        '<div class="v05-pop-row">' +
          '<span><strong>盲选与真立场</strong>：' +
            (sealedWaiting > 0
              ? (esc(who) + ' 有 ' + sealedWaiting + ' 项已暗中封存待你揭晓')
              : ('进行中盲选 ' + activeChoices + ' 项')) +
            ' · 公开主见 ' + stances.length + ' 条</span>' +
        '</div>' +
        '<div class="v05-pop-row">' +
          '<span><strong>街角上新与约定</strong>：在售上新 ' + inStockItems + ' 件 · 未完约定 ' + openCmts + ' 项 · 门牌告示 ' + activeNotices + ' 条</span>' +
        '</div>' +
        '<div class="v05-pop-row">' +
          '<span><strong>旧物与分类小架</strong>：旧物新用 ' + objs.length + ' 件' +
            (occupiedDrinkware > 0 ? ('（' + occupiedDrinkware + ' 件杯器装有小物）') : '') +
            ' · 自发明分类架 ' + cats.length + ' 格</span>' +
        '</div>';
    }

    host.innerHTML =
      '<div class="v05-phone-item-head">' +
        '<h4>真立场盲选 · 街角动态 · 自用小架</h4>' +
        '<button class="v05-pill-btn" type="button" id="v09PhoneJumpHomeBtn">去主屏展开</button>' +
      '</div>' +
      statusLine;

    const jumpBtn = host.querySelector("#v09PhoneJumpHomeBtn");
    if (jumpBtn) {
      jumpBtn.addEventListener("click", function () {
        scrollToStrip(STRIP_HOST_ID);
      });
    }
  }

  function startQuietRefreshTimer() {
    if (state.refreshTimer) return;
    state.refreshTimer = global.setInterval(function () {
      if (typeof document === "undefined") return;
      if (document.visibilityState !== "visible") return;
      if (!isHomeTabActive()) return;
      if (state.inFlight || state.busyAction) return;
      if (isEditingInsideStrip()) return;
      if (state.fetchedAt > 0 && (Date.now() - state.fetchedAt) < AUTO_REFRESH_MS) return;
      refreshAll({ force: false, silent: true });
    }, AUTO_REFRESH_MS);
  }

  function init() {
    if (state.initialized) return;
    state.initialized = true;

    const host = typeof document !== "undefined" ? document.getElementById(STRIP_HOST_ID) : null;
    if (host) {
      renderStrip();
      // Fetch ONCE on Home mount (coalesced with in-flight guard)
      refreshAll({ force: false, silent: false });
    }

    startQuietRefreshTimer();

    if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
      document.addEventListener("nyairo:v05-identity-updated", function () {
        renderStrip();
        broadcastUpdated();
      });
      document.addEventListener("visibilitychange", function () {
        if (document.visibilityState === "visible" && isHomeTabActive() && !state.inFlight && !state.busyAction && !isEditingInsideStrip()) {
          if (state.fetchedAt === 0 || (Date.now() - state.fetchedAt) >= AUTO_REFRESH_MS) {
            refreshAll({ force: false, silent: true });
          }
        }
      });
    }
  }

  global.NyairoV09LivingAgency = {
    refresh: refreshAll,
    getCachedSnapshot: getCachedSnapshot,
    renderPocketMemoSummary: renderPocketMemoSummary,
    scrollToStrip: scrollToStrip,
  };

  if (typeof document !== "undefined") {
    if (document.readyState === "loading") {
      document.addEventListener("DOMContentLoaded", init);
    } else {
      init();
    }
  }
})(window);
