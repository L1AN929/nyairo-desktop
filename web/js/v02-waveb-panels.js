(function (global) {
  "use strict";

  const ECO_ENDPOINT = "/api/v07/v02-ecology-growth";
  const WORLD_ENDPOINT = "/api/v07/v02-world-lineage";
  const RUNTIME_ENDPOINT = "/api/v07/v02-runtime-migration";
  const HONEST_ENDPOINT = "/api/v07/v02-honest-ux";
  const CROSSMODAL_ENDPOINT = "/api/v07/v02-crossmodal";
  const STYLE_ID = "nyairo-v02-waveb-panels-style";

  const LINKED_KIND_LABELS = {
    reading: "阅读",
    inquiry: "查证",
    craft: "手作",
    outing: "出门",
    share: "分享"
  };

  const SOURCE_KIND_LABELS = {
    article: "文章",
    book: "书目",
    website: "网页",
    person_note: "他人转述",
    rss: "订阅源"
  };

  const TRUST_TIER_LABELS = {
    PRIMARY_RECORD: "一手原始记录",
    TRUSTED_REFERENCE: "可靠参考",
    UNVERIFIED_HEARSAY: "口头听闻待核证"
  };

  const CARRIER_KIND_LABELS = {
    desktop_gui: "桌面完整版",
    pocket_web: "轻网页随身版",
    headless_cli: "纯文字无界面",
    mobile_bridge: "手机桥接端"
  };

  const CARRIER_ADAPTATION_CODE_LABELS = {
    NO_VISUAL_PREVIEW: "无画面预览适配",
    NO_AUDIO_OUTPUT: "无声景输出适配",
    NO_DESK_STAGE: "轻量无舞台适配",
    NO_CAMERA_INPUT: "无镜头输入适配",
    FULL_DESKTOP_CARRIER: "桌面完整感官"
  };

  const CARRIER_PRESETS = {
    desktop_gui: {
      label: "桌面完整版",
      visual_preview: true,
      audio_output: true,
      desk_stage: true,
      camera_input: false
    },
    pocket_web: {
      label: "轻网页随身版",
      visual_preview: true,
      audio_output: false,
      desk_stage: false,
      camera_input: false
    },
    headless_cli: {
      label: "纯文字无界面",
      visual_preview: false,
      audio_output: false,
      desk_stage: false,
      camera_input: false
    }
  };

  const BUDGET_MODE_LABELS = {
    NORMAL: "正常充裕",
    REDUCED: "轻度节流小步",
    LOW_BUDGET: "省电保底小步",
    LOW_BUDGET_CONSERVATION: "省电保底小步",
    CONSERVATION: "省电保底小步",
    DORMANT: "安静休眠（醒来不补假日记）",
    DORMANT_NO_COGNITION: "安静休眠（醒来不补假日记）"
  };

  const AUDIO_FORMAT_LABELS = {
    wav: "WAV 音频",
    ogg: "OGG 音频",
    mp3: "MP3 音频",
    m4a: "M4A 音频",
    webm: "WebM 音频",
    voice_memo: "语音便笺"
  };

  const AUDIO_SOURCE_LABELS = {
    mic_capture: "麦克风录制",
    local_file: "本地音频文件",
    ambient_memo: "环境声随记"
  };

  const TRANSCRIPT_STATUS_LABELS = {
    USER_SUPPLIED: "附手动记下文字",
    UNAVAILABLE_LOCAL_ASR: "未开启本地转写（仅留原声记录）"
  };

  const OBSERVABILITY_CLASS_LABELS = {
    QUIET_EVENTLESS_DAY: "风平浪静",
    INTENTIONAL_REST_RECOVERY: "正在休息恢复",
    PENDING_UNKNOWN_SUSPENDED: "有事待核对",
    STALLED: "运行卡顿需关注",
    STALLED_NEEDS_ATTENTION: "运行卡顿需关注"
  };

  const SLOT_NAME_LABELS = {
    morning: "清晨段",
    afternoon: "午后段",
    evening: "傍晚段",
    night: "夜间段",
    dawn: "清晨段",
    day: "白昼段",
    dusk: "黄昏段"
  };

  const PROACTIVE_MSG_STATUS_LABELS = {
    QUEUED: "排队等待中",
    ACKNOWLEDGED: "已收到",
    CANCELLED: "已取消"
  };

  const RETIREMENT_STATUS_LABELS = {
    ACTIVE: "活跃运行中",
    PENDING_CONFIRMATION: "待二次确认",
    RETIRED_ARCHIVE_SEALED: "已温和封存"
  };

  const REASON_LABELS = {
    FORBIDDEN_PARTNER_ACTION: "该项只能由本人亲自记录，伴侣侧不能直接改写",
    FORBIDDEN_CSRF: "页面校验已过期，请刷新后重试",
    BAD_JSON: "提交内容格式有误，请稍后重试",
    MISSING_ACTION: "缺少操作指令",
    MISSING_REQUIRED_FIELDS: "请把必填项写全后再提交",
    INVALID_FIELDS: "填写内容超出字数或格式不合要求",
    INVALID_LINKED_KIND: "所选联动环节不在支持范围内",
    INVALID_SOURCE_KIND: "请选择有效的外部来源类型",
    INVALID_TRUST_TIER: "请选择有效的可信度层级",
    INVALID_NEWS_LAYER: "伴侣侧只能登记外部现实信息或口头听闻",
    MISSING_FACT_SOURCE: "分享外部现实信息时，请填写一条来源出处或链接",
    INVALID_CARRIER_KIND: "所选使用方式暂不支持",
    INVALID_AUDIO_FORMAT: "请选择支持的音频格式",
    INVALID_SHA256_HEX: "本地音频指纹格式有误，请重新选文件或留空",
    INVALID_QUIET_HOURS: "免打扰时间请按 24 小时制填写，例如 22:30",
    INVALID_DAILY_CAP: "每日上限请设在 1 到 6 次之间",
    INVALID_COOLDOWN_MINUTES: "最小间隔请设在 30 到 1440 分钟之间",
    INVALID_DECISION: "请选择「收到了」或「先取消」",
    MISSING_CONFIRMATION_PHRASE: "请先完整输入确认口令后再确认封存",
    CONFIRMATION_PHRASE_MISMATCH: "输入的确认口令与清单口令不一致，请核对后再试",
    RETIREMENT_NOT_PREPARED: "请先点击「准备封存清单」，再进行二次确认",
    ALREADY_SEALED: "已经完成只读封存归档，无法取消或重复修改",
    INSTANCE_RETIRED: "当前已处于只读归档封存状态",
    PROACTIVE_DISABLED: "主动联络开关目前处于关闭状态",
    QUIET_HOURS_ACTIVE: "当前正处于免打扰安静时段",
    DAILY_CAP_REACHED: "今日主动联络已达上限",
    COOLDOWN_ACTIVE: "距离上次联络间隔时间未满",
    HTTP_403: "当前操作没有执行权限",
    HTTP_409: "状态已变化或存在冲突，请刷新后重试",
    UPSTREAM_REJECTED: "服务暂时未能完成这项保存"
  };

  const reqSeqMap = new WeakMap();

  function nextHostSeq(el) {
    const next = (reqSeqMap.get(el) || 0) + 1;
    reqSeqMap.set(el, next);
    return next;
  }

  function isCurrentHostSeq(el, seq) {
    return reqSeqMap.get(el) === seq;
  }

  function findByAttrValue(root, attrName, targetVal) {
    if (!root || typeof root.querySelectorAll !== "function") return null;
    const nodes = root.querySelectorAll("[" + attrName + "]");
    for (let i = 0; i < nodes.length; i++) {
      if (nodes[i].getAttribute(attrName) === targetVal) return nodes[i];
    }
    return null;
  }

  function resolveContainer(containerOrId) {
    if (!containerOrId) return null;
    if (typeof containerOrId === "string") {
      if (typeof document !== "undefined" && document.getElementById) {
        return document.getElementById(containerOrId);
      }
      return null;
    }
    return containerOrId;
  }

  function getSubjectName() {
    if (typeof global.getIdentityName === "function") {
      const n = String(global.getIdentityName() || "").trim();
      if (n) return n;
    }
    if (global.Ident && typeof global.Ident.name === "string" && global.Ident.name.trim()) {
      return global.Ident.name.trim();
    }
    return "TA";
  }

  function safeEsc(val) {
    if (typeof global.esc === "function") {
      return global.esc(val);
    }
    return String(val == null ? "" : val).replace(/[&<>"']/g, function (ch) {
      return {
        "&": "&amp;",
        "<": "&lt;",
        ">": "&gt;",
        "\"": "&quot;",
        "'": "&#39;"
      }[ch];
    });
  }

  function notifyUser(msg, kind) {
    if (typeof global.showToast === "function") {
      global.showToast(msg, kind || "");
    }
  }

  function readCSRFToken() {
    if (typeof document === "undefined" || !document.querySelector) return "";
    const meta = document.querySelector('meta[name="nyairo-csrf"]');
    return meta ? String(meta.getAttribute("content") || "").trim() : "";
  }

  function translateMap(dict, rawCode, fallbackText) {
    if (rawCode == null) return fallbackText;
    const key = String(rawCode).trim();
    if (!key) return fallbackText;
    if (Object.prototype.hasOwnProperty.call(dict, key)) return dict[key];
    const upper = key.toUpperCase();
    if (Object.prototype.hasOwnProperty.call(dict, upper)) return dict[upper];
    const lower = key.toLowerCase();
    if (Object.prototype.hasOwnProperty.call(dict, lower)) return dict[lower];
    return fallbackText;
  }

  function formatFailure(res, fallbackMsg) {
    const raw = (res && (res.reason_code || res.reason || res.error_code || res.error)) || "";
    const key = String(raw).trim();
    if (key) {
      const mapped = translateMap(REASON_LABELS, key, "");
      if (mapped) return mapped;
    }
    const st = Number((res && (res.http_status || res.status_code)) || 0);
    if (st === 403) return REASON_LABELS.HTTP_403;
    if (st === 409) return REASON_LABELS.HTTP_409;
    const reasonText = res && typeof res.reason === "string" ? res.reason.trim() : "";
    if (reasonText && /[\u4e00-\u9fff]/.test(reasonText) && !/[A-Za-z_]{3,}/.test(reasonText)) {
      return reasonText;
    }
    return fallbackMsg;
  }

  function isDocUnavailable(doc) {
    if (!doc || typeof doc !== "object") return true;
    if (doc.unavailable === true) return true;
    if (doc.ok === false) return true;
    if (String(doc.status || "").toLowerCase() === "unavailable") return true;
    if (doc.supported === false && doc.ok !== true) return true;
    return false;
  }

  function extractPayload(doc, aliasKey) {
    if (!doc || typeof doc !== "object") return {};
    if (doc.data && typeof doc.data === "object") return doc.data;
    if (aliasKey && doc[aliasKey] && typeof doc[aliasKey] === "object") return doc[aliasKey];
    return doc;
  }

  function asList(val) {
    if (Array.isArray(val)) return val;
    if (val && typeof val === "object") {
      if (Array.isArray(val.items)) return val.items;
      if (Array.isArray(val.entries)) return val.entries;
      if (Array.isArray(val.list)) return val.list;
    }
    return [];
  }

  function formatShortTime(rawTs) {
    if (rawTs == null || rawTs === "") return "";
    const s = String(rawTs).trim();
    if (!s) return "";
    const m = s.match(/^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2})/);
    if (m) return m[1] + " " + m[2];
    if (/^\d{4}-\d{2}-\d{2}/.test(s)) return s.slice(0, 10);
    return s.slice(0, 24);
  }

  function formatDurationCN(rawSec) {
    const n = Number(rawSec);
    if (!Number.isFinite(n) || n <= 0) return "时长未记";
    if (n >= 60) {
      const mins = Math.floor(n / 60);
      const rem = Math.round(n - mins * 60);
      return rem > 0 ? (mins + " 分 " + rem + " 秒") : (mins + " 分钟");
    }
    const rounded = Math.round(n * 10) / 10;
    return (Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1)) + " 秒";
  }

  function inferAudioFormatFromFilename(filename) {
    const s = String(filename || "").trim().toLowerCase();
    const m = s.match(/\.([a-z0-9]+)$/);
    const ext = m ? m[1] : "";
    if (ext === "wav" || ext === "ogg" || ext === "mp3" || ext === "m4a" || ext === "webm") {
      return ext;
    }
    return "voice_memo";
  }

  function stripFileExtension(filename) {
    return String(filename || "").trim().replace(/\.[^./\\]+$/, "").slice(0, 80);
  }

  async function computeFileSHA256Hex(file) {
    if (!file || typeof file.arrayBuffer !== "function") return "";
    if (typeof global.crypto === "undefined" || !global.crypto || !global.crypto.subtle || typeof global.crypto.subtle.digest !== "function") {
      return "";
    }
    try {
      const buf = await file.arrayBuffer();
      const digest = await global.crypto.subtle.digest("SHA-256", buf);
      const bytes = new Uint8Array(digest);
      let hex = "";
      for (let i = 0; i < bytes.length; i++) {
        hex += bytes[i].toString(16).padStart(2, "0");
      }
      return hex;
    } catch (err) {
      return "";
    }
  }

  function readAudioFileDurationSec(file) {
    return new Promise(function (resolve) {
      if (!file || typeof global.Audio !== "function" || typeof global.URL === "undefined" || !global.URL || typeof global.URL.createObjectURL !== "function") {
        resolve(null);
        return;
      }
      let settled = false;
      let objUrl = "";
      let timer = null;
      function done(val) {
        if (settled) return;
        settled = true;
        if (timer) clearTimeout(timer);
        if (objUrl && typeof global.URL.revokeObjectURL === "function") {
          try { global.URL.revokeObjectURL(objUrl); } catch (e) {}
        }
        resolve(val);
      }
      try {
        objUrl = global.URL.createObjectURL(file);
        const audio = new global.Audio();
        audio.preload = "metadata";
        audio.onloadedmetadata = function () {
          const d = Number(audio.duration);
          if (Number.isFinite(d) && d > 0) {
            const clamped = Math.max(0.5, Math.min(600, Math.round(d * 10) / 10));
            done(clamped);
          } else {
            done(null);
          }
        };
        audio.onerror = function () { done(null); };
        timer = setTimeout(function () { done(null); }, 4000);
        audio.src = objUrl;
      } catch (err) {
        done(null);
      }
    });
  }

  function formatArchiveManifestCN(manifest) {
    if (!manifest || typeof manifest !== "object") return "";
    const parts = [];
    const labelMap = {
      memories_count: "回忆记录",
      memory_count: "回忆记录",
      keepsakes_count: "珍藏信物",
      keepsake_count: "珍藏信物",
      skills_count: "手艺条目",
      skill_count: "手艺条目",
      works_count: "作品草稿",
      audio_notes_count: "声音便笺",
      total_items: "档案总条目"
    };
    Object.keys(labelMap).forEach(function (k) {
      if (typeof manifest[k] === "number") {
        parts.push(labelMap[k] + " " + manifest[k] + " 项");
      }
    });
    if (typeof manifest.summary_cn === "string" && manifest.summary_cn.trim()) {
      parts.unshift(manifest.summary_cn.trim());
    }
    return parts.join(" · ");
  }

  function injectStyles() {
    if (typeof document === "undefined" || !document.head) return;
    if (global.__nyairoV02HonestUX && typeof global.__nyairoV02HonestUX.injectStyles === "function") {
      global.__nyairoV02HonestUX.injectStyles();
    }
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement("style");
    style.id = STYLE_ID;
    style.textContent = [
      ".v02-wb-stack {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 10px;",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-wb-section {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 6px;",
      "  padding-top: 8px;",
      "  border-top: 1px solid var(--line, rgba(255,255,255,0.1));",
      "}",
      ".v02-wb-section:first-child {",
      "  padding-top: 0;",
      "  border-top: none;",
      "}",
      ".v02-wb-sec-head {",
      "  display: flex;",
      "  align-items: center;",
      "  justify-content: space-between;",
      "  gap: 8px;",
      "  flex-wrap: wrap;",
      "}",
      ".v02-wb-sec-title {",
      "  font-size: 12.5px;",
      "  font-weight: 600;",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-wb-chain {",
      "  display: flex;",
      "  align-items: center;",
      "  gap: 5px;",
      "  flex-wrap: wrap;",
      "}",
      ".v02-wb-arrow {",
      "  font-size: 11px;",
      "  color: var(--muted, #96a0b3);",
      "}",
      ".v02-wb-pill-town {",
      "  background: rgba(154,132,208,0.16);",
      "  border-color: rgba(154,132,208,0.42);",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-wb-pill-real {",
      "  background: rgba(102,175,152,0.16);",
      "  border-color: rgba(102,175,152,0.44);",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-wb-pill-hearsay {",
      "  background: rgba(212,166,112,0.16);",
      "  border-color: rgba(212,166,112,0.45);",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-wb-btn-active {",
      "  background: var(--accent-soft, rgba(125,166,219,0.22));",
      "  border-color: var(--accent-line, rgba(125,166,219,0.6));",
      "  font-weight: 600;",
      "}",
      ".v02-wb-grid {",
      "  display: grid;",
      "  grid-template-columns: repeat(2, minmax(0, 1fr));",
      "  gap: 7px;",
      "}",
      ".v02-wb-box {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 4px;",
      "  padding: 8px 10px;",
      "  border-radius: 9px;",
      "  background: var(--surface, var(--row-bg, rgba(255,255,255,0.03)));",
      "  border: 1px solid var(--line, rgba(255,255,255,0.08));",
      "}",
      ".v02-wb-details {",
      "  border-radius: 9px;",
      "  background: var(--surface, var(--row-bg, rgba(255,255,255,0.03)));",
      "  border: 1px solid var(--line, rgba(255,255,255,0.1));",
      "  padding: 7px 10px;",
      "}",
      ".v02-wb-details > summary {",
      "  cursor: pointer;",
      "  display: flex;",
      "  align-items: center;",
      "  justify-content: space-between;",
      "  gap: 8px;",
      "  font-size: 12.5px;",
      "  font-weight: 600;",
      "  list-style: none;",
      "}",
      ".v02-wb-details > summary::-webkit-details-marker { display: none; }",
      ".v02-wb-details-body {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 7px;",
      "  margin-top: 8px;",
      "  padding-top: 8px;",
      "  border-top: 1px solid var(--line, rgba(255,255,255,0.08));",
      "}",
      ".v02-wb-check-label {",
      "  display: inline-flex;",
      "  align-items: center;",
      "  gap: 6px;",
      "  font-size: 12px;",
      "  cursor: pointer;",
      "}",
      ".v02-wb-mini-field {",
      "  display: inline-flex;",
      "  align-items: center;",
      "  gap: 5px;",
      "  font-size: 11.5px;",
      "  color: var(--muted, #96a0b3);",
      "}",
      ".v02-wb-btn-warn {",
      "  border-color: rgba(214,132,118,0.55);",
      "  background: rgba(214,132,118,0.14);",
      "}",
      "@media (max-width: 680px) {",
      "  .v02-wb-grid { grid-template-columns: 1fr; }",
      "}"
    ].join("\n");
    document.head.appendChild(style);
  }

  const endpointInFlight = new Map();
  const endpointCache = new Map();
  const CACHE_TTL_MS = 9000;
  const UNAVAILABLE_TTL_MS = 3000;

  function invalidateCache(endpoint) {
    if (endpoint) {
      endpointCache.delete(endpoint);
      endpointInFlight.delete(endpoint);
    } else {
      endpointCache.clear();
      endpointInFlight.clear();
    }
  }

  function isHostVisible(el) {
    if (!el || el.isConnected === false) return false;
    if (typeof el.closest === "function") {
      if (el.closest(".page:not(.on)")) return false;
      if (el.closest(".fold-box:not(.open), .drawer:not(.open), .v05-phone-modal:not(.open)")) return false;
      if (el.closest("#page-her.v05-stage-mode #homeClassicDrawersWrap")) return false;
    }
    if (typeof el.offsetParent !== "undefined" && el.offsetParent === null) {
      return false;
    }
    if (typeof global.getComputedStyle === "function") {
      try {
        const cs = global.getComputedStyle(el);
        if (cs && (cs.display === "none" || cs.visibility === "hidden")) return false;
      } catch (e) {}
    }
    return true;
  }

  async function fetchJSON(endpoint, force) {
    if (!force && endpoint === HONEST_ENDPOINT && global.__nyairoV02HonestUX && typeof global.__nyairoV02HonestUX.fetchState === "function") {
      try {
        return await global.__nyairoV02HonestUX.fetchState(false);
      } catch (e) {}
    }
    if (!force && endpointCache.has(endpoint)) {
      const hit = endpointCache.get(endpoint);
      const ttl = isDocUnavailable(hit.doc) ? UNAVAILABLE_TTL_MS : CACHE_TTL_MS;
      if ((Date.now() - hit.at) < ttl) {
        return hit.doc;
      }
    }
    if (!force && endpointInFlight.has(endpoint)) {
      return endpointInFlight.get(endpoint);
    }
    const task = (async function () {
      let result = { ok: false, unavailable: true, status: "unavailable" };
      if (typeof global.fetch === "function") {
        try {
          const resp = await global.fetch(endpoint, { headers: { Accept: "application/json" } });
          const doc = await resp.json().catch(function () { return null; });
          if (doc && typeof doc === "object") {
            if (!resp.ok && doc.ok !== false) doc.ok = false;
            result = doc;
          } else {
            result = {
              ok: false,
              unavailable: resp.status >= 500 || resp.status === 404,
              status: "unavailable",
              reason: "状态读取未完成"
            };
          }
        } catch (err) {
          result = { ok: false, unavailable: true, status: "unavailable", reason: "暂未连接到上游服务" };
        }
      } else if (typeof global.jget === "function") {
        try {
          const doc = await global.jget(endpoint, 6000);
          result = doc || { ok: false, unavailable: true, status: "unavailable" };
        } catch (err) {
          result = { ok: false, unavailable: true, status: "unavailable", reason: "暂未连接到上游服务" };
        }
      }
      endpointCache.set(endpoint, { doc: result, at: Date.now() });
      return result;
    })();
    endpointInFlight.set(endpoint, task);
    try {
      return await task;
    } finally {
      if (endpointInFlight.get(endpoint) === task) endpointInFlight.delete(endpoint);
    }
  }

  async function postJSON(endpoint, payload) {
    invalidateCache(endpoint);
    if (endpoint === RUNTIME_ENDPOINT || endpoint === HONEST_ENDPOINT) {
      invalidateCache(HONEST_ENDPOINT);
      invalidateCache(RUNTIME_ENDPOINT);
    }
    const body = payload && typeof payload === "object" ? payload : {};
    if (typeof global.fetch === "function") {
      const headers = { "Content-Type": "application/json", Accept: "application/json" };
      const csrf = readCSRFToken();
      if (csrf) headers["X-Nyairo-CSRF"] = csrf;
      try {
        const resp = await global.fetch(endpoint, {
          method: "POST",
          headers: headers,
          body: JSON.stringify(body)
        });
        const doc = await resp.json().catch(function () { return null; });
        if (doc && typeof doc === "object") {
          if (!resp.ok) {
            if (doc.ok !== false) doc.ok = false;
            doc.http_status = resp.status;
          }
          return doc;
        }
        return {
          ok: false,
          http_status: resp.status,
          reason_code: resp.status === 403 ? "HTTP_403" : (resp.status === 409 ? "HTTP_409" : "UPSTREAM_REJECTED"),
          reason: "服务未能完成保存"
        };
      } catch (err) {
        return { ok: false, unavailable: true, reason: "暂未连接到上游服务" };
      }
    }
    if (typeof global.jpost === "function") {
      try {
        return await global.jpost(endpoint, body);
      } catch (err) {
        return { ok: false, reason: (err && err.message) || "请求未完成" };
      }
    }
    return { ok: false, unavailable: true, reason: "当前环境不支持发送请求" };
  }

  function renderChainSteps(stepsRaw) {
    const steps = Array.isArray(stepsRaw) ? stepsRaw : [];
    if (steps.length === 0) {
      const defaults = ["reading", "inquiry", "craft", "share"];
      return defaults.map(function (k, idx) {
        return '<span class="v02-hux-pill">' + safeEsc(LINKED_KIND_LABELS[k] || k) + '</span>' +
          (idx < defaults.length - 1 ? '<span class="v02-wb-arrow">-&gt;</span>' : '');
      }).join("");
    }
    return steps.map(function (st, idx) {
      const rawKind = typeof st === "string"
        ? st
        : String((st && (st.label_cn || st.title_cn || st.step_kind || st.kind || st.linked_kind || st.step)) || "环节");
      const label = translateMap(LINKED_KIND_LABELS, rawKind, rawKind);
      return '<span class="v02-hux-pill">' + safeEsc(label) + '</span>' +
        (idx < steps.length - 1 ? '<span class="v02-wb-arrow">-&gt;</span>' : '');
    }).join("");
  }

  // -- 1. 熟屋察觉、回忆新念头、活动自然串联、手艺眼光演化 --
  async function renderEcologyGrowthCard(containerOrId) {
    const container = resolveContainer(containerOrId);
    if (!container) return null;
    injectStyles();
    const seq = nextHostSeq(container);
    const who = getSubjectName();

    if (!container.innerHTML.trim()) {
      container.innerHTML =
        '<div class="v02-hux-card"><div class="v02-hux-sub">正在读取熟屋察觉与日常串联状态...</div></div>';
    }

    const doc = await fetchJSON(ECO_ENDPOINT);
    if (!isCurrentHostSeq(container, seq)) return doc;

    const unavailable = isDocUnavailable(doc);
    const data = extractPayload(doc, "ecology_growth");

    const absenceList = asList(data.absence_observations || data.room_absence_observations);
    const oppsList = asList(data.autobiography_opportunities || data.memory_opportunities);
    const chainsList = asList(data.ecology_chains || data.activity_chains);
    const sparksList = asList(data.partner_ecology_sparks || data.ecology_sparks);
    const evolList = asList(data.practice_standard_evolutions || data.standard_evolutions);

    // 1) 熟屋察觉
    let absenceHtml = "";
    if (unavailable) {
      absenceHtml = '<div class="v02-hux-sub">房间生态与日常成长模块暂未连接，稍后再看看。</div>';
    } else if (absenceList.length === 0) {
      absenceHtml = '<div class="v02-hux-sub">暂无异常搬动或缺失，屋里熟悉的摆设都安安稳稳在老地方。</div>';
    } else {
      absenceHtml = '<div class="v02-hux-list">' + absenceList.slice(0, 6).map(function (ob, idx) {
        const oid = String((ob && (ob.observation_id || ob.id)) || ("obs_" + (idx + 1)));
        const title = String((ob && (ob.item_label_cn || ob.object_name_cn || ob.spot_cn || ob.title_cn)) || "屋里一处细微变化");
        const detail = String((ob && (ob.observation_cn || ob.detail_cn || ob.summary_cn || ob.note_cn)) || "留意到和平常位置不太一样");
        const acked = Boolean(ob && (ob.acknowledged_by_partner || ob.partner_acknowledged || ob.acknowledged));
        const ackNote = String((ob && (ob.partner_note_cn || ob.ack_note_cn)) || "");
        return '<div class="v02-hux-row" style="flex-direction:column;align-items:stretch;gap:6px" data-wb-obs="' + safeEsc(oid) + '">' +
          '<div class="v02-hux-card-head">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            '<span class="v02-hux-pill' + (acked ? '' : ' warn') + '">' + (acked ? '已留话知悉' : '等待顺手搭句话') + '</span>' +
          '</div>' +
          '<div class="v02-hux-sub">' + safeEsc(detail) + (ackNote ? (' · 我的留话：' + safeEsc(ackNote)) : '') + '</div>' +
          (!acked
            ? '<div class="v02-hux-inline-form">' +
                '<input type="text" class="v02-hux-input" data-wb-ack-note="' + safeEsc(oid) + '" maxlength="240" placeholder="顺手说明一句（选填，如：早上挪去窗边晒太阳了）">' +
                '<button type="button" class="v02-hux-btn pri" data-wb-ack-btn="' + safeEsc(oid) + '">我看到了 / 顺手留句话</button>' +
              '</div>'
            : '') +
        '</div>';
      }).join("") + '</div>';
    }

    // 2) 回忆冒出的新念头
    let oppsHtml = "";
    if (unavailable) {
      oppsHtml = '<div class="v02-hux-sub">暂未读取到回忆新念头记录。</div>';
    } else if (oppsList.length === 0) {
      oppsHtml = '<div class="v02-hux-sub">最近回想里还没有冒出新的随手念头，不催促、随缘想起就好。</div>';
    } else {
      oppsHtml = '<div class="v02-hux-list">' + oppsList.slice(0, 5).map(function (op) {
        const title = String((op && (op.idea_title_cn || op.title_cn || op.idea_cn || op.prompt_cn || op.summary_cn)) || "一个轻轻冒出的新念头");
        const origin = String((op && (op.why_now_cn || op.origin_cn || op.memory_hint_cn || op.source_memory_cn || op.theme_cn)) || "");
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            (origin ? ('<span class="v02-hux-sub">缘起：' + safeEsc(origin) + '</span>') : '') +
          '</div>' +
          '<span class="v02-hux-pill">零负担 · 无催促</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    // 3) 活动自然串联 & 伴侣轻灵感
    let chainsHtml = "";
    if (!unavailable && chainsList.length > 0) {
      chainsHtml = '<div class="v02-hux-list">' + chainsList.slice(0, 5).map(function (ch) {
        const title = String((ch && (ch.theme_cn || ch.title_cn || ch.chain_title_cn)) || "日常自然串联");
        const steps = (ch && (ch.steps || ch.links || ch.step_kinds_path || ch.stages)) || [];
        const nextStep = String((ch && (ch.suggested_next_step_cn || ch.next_step_cn)) || "");
        return '<div class="v02-hux-row" style="flex-direction:column;align-items:stretch;gap:5px">' +
          '<strong>' + safeEsc(title) + '</strong>' +
          '<div class="v02-wb-chain">' + renderChainSteps(steps) + '</div>' +
          (nextStep ? ('<span class="v02-hux-sub">顺手下一步参考：' + safeEsc(nextStep) + '</span>') : '') +
        '</div>';
      }).join("") + '</div>';
    } else if (!unavailable) {
      chainsHtml = '<div class="v02-hux-sub">还没有串成链条的近期活动；平时看书、查证、动手做点小东西、再顺手分享，会自然连起来。</div>';
    } else {
      chainsHtml = '<div class="v02-hux-sub">暂未读取到活动串联记录。</div>';
    }

    let sparksHtml = "";
    if (!unavailable && sparksList.length > 0) {
      sparksHtml = '<div class="v02-hux-list" style="margin-top:4px">' + sparksList.slice(0, 4).map(function (sp) {
        const theme = String((sp && (sp.theme_cn || sp.title_cn)) || "轻松灵感");
        const txt = String((sp && (sp.spark_text_cn || sp.text_cn || sp.note_cn)) || "");
        const lk = String((sp && sp.linked_kind) || "");
        const lkCN = lk ? translateMap(LINKED_KIND_LABELS, lk, lk) : "";
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(theme) + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(txt) + '</span>' +
          '</div>' +
          (lkCN ? ('<span class="v02-hux-pill">联动 · ' + safeEsc(lkCN) + '</span>') : '<span class="v02-hux-pill">伴侣轻灵感</span>') +
        '</div>';
      }).join("") + '</div>';
    }

    // 4) 做着做着眼光变了
    let evolHtml = "";
    if (unavailable) {
      evolHtml = '<div class="v02-hux-sub">暂未读取到手艺眼光变化记录。</div>';
    } else if (evolList.length === 0) {
      evolHtml = '<div class="v02-hux-sub">眼下做法标准还在慢慢攒着，暂时没有记下明显的眼光转向。</div>';
    } else {
      evolHtml = '<div class="v02-hux-list">' + evolList.slice(0, 5).map(function (ev) {
        const dom = String((ev && (ev.domain || ev.domain_cn || ev.craft_cn || ev.practice_cn || ev.title_cn)) || "日常手艺");
        const before = String((ev && (ev.before_criterion_cn || ev.previous_standard_cn || ev.before_cn || ev.old_criterion_cn)) || "以前看重的标准");
        const after = String((ev && (ev.after_criterion_cn || ev.current_standard_cn || ev.after_cn || ev.new_criterion_cn)) || "现在更在意的地方");
        const note = String((ev && (ev.distinction_note_cn || ev.trigger_cn || ev.reason_cn || ev.note_cn)) || "");
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(dom) + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(before) + ' -&gt; ' + safeEsc(after) + '</span>' +
            (note ? ('<span class="v02-hux-sub">契机：' + safeEsc(note) + '</span>') : '') +
          '</div>' +
          '<span class="v02-hux-pill">眼光成长</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-wb-card="ecology-growth">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">熟屋察觉、日常串联与手艺眼光</h4>' +
          '<span class="v02-hux-pill' + (unavailable ? ' warn' : '') + '">' + (unavailable ? '暂未连接' : '已实时同步') + '</span>' +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">熟屋察觉（房间变动与缺失观察）</span>' +
            '<span class="v02-hux-pill">共 ' + absenceList.length + ' 条</span>' +
          '</div>' +
          absenceHtml +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">回忆冒出的新念头</span>' +
            '<span class="v02-hux-pill">无打卡压力</span>' +
          '</div>' +
          oppsHtml +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">活动自然串联</span>' +
            '<span class="v02-hux-pill">阅读 -&gt; 查证 -&gt; 手作 -&gt; 分享</span>' +
          '</div>' +
          chainsHtml +
          sparksHtml +
          '<div class="v02-wb-box" style="margin-top:4px" data-wb-form="suggest-spark">' +
            '<span class="v02-hux-sub"><strong>递一个轻松联动小灵感</strong>（轻轻放给 ' + safeEsc(who) + '，做不做全凭心意）</span>' +
            '<div class="v02-hux-inline-form">' +
              '<input type="text" class="v02-hux-input" data-wb-spark-theme maxlength="80" placeholder="小主题（如：雨天茶具与旧书）" style="max-width:170px">' +
              '<select class="v02-hux-select" data-wb-spark-kind aria-label="联动环节">' +
                '<option value="">顺手关联（选填）</option>' +
                '<option value="reading">阅读</option>' +
                '<option value="inquiry">查证</option>' +
                '<option value="craft">手作</option>' +
                '<option value="outing">出门</option>' +
                '<option value="share">分享</option>' +
              '</select>' +
              '<input type="text" class="v02-hux-input" data-wb-spark-text maxlength="240" placeholder="轻松灵感内容（如：读完那页顺手剪张书签）">' +
              '<button type="button" class="v02-hux-btn pri" data-wb-spark-submit="1">递一个轻松联动小灵感</button>' +
            '</div>' +
          '</div>' +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">做着做着眼光变了</span>' +
            '<span class="v02-hux-pill">共 ' + evolList.length + ' 项</span>' +
          '</div>' +
          evolHtml +
        '</div>' +
      '</div>';

    container.querySelectorAll("[data-wb-ack-btn]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const oid = btn.getAttribute("data-wb-ack-btn") || "";
        const noteEl = findByAttrValue(container, "data-wb-ack-note", oid);
        const noteVal = noteEl ? String(noteEl.value || "").trim() : "";
        if (!oid) return;
        const payload = {
          action: "acknowledge_absence_observation",
          observation_id: oid
        };
        if (noteVal) payload.note_cn = noteVal;
        btn.disabled = true;
        const res = await postJSON(ECO_ENDPOINT, payload);
        btn.disabled = false;
        if (res && res.ok) {
          notifyUser("已把你的顺手说明留给 " + who, "ok");
          renderEcologyGrowthCard(container);
        } else {
          notifyUser(formatFailure(res, "留话知悉未能完成"));
        }
      });
    });

    const sparkBtn = container.querySelector("[data-wb-spark-submit]");
    if (sparkBtn) {
      sparkBtn.addEventListener("click", async function () {
        const themeEl = container.querySelector("[data-wb-spark-theme]");
        const kindEl = container.querySelector("[data-wb-spark-kind]");
        const textEl = container.querySelector("[data-wb-spark-text]");
        const themeVal = themeEl ? String(themeEl.value || "").trim() : "";
        const kindVal = kindEl ? String(kindEl.value || "").trim() : "";
        const textVal = textEl ? String(textEl.value || "").trim() : "";
        if (!themeVal || !textVal) {
          notifyUser("请先写下小主题和轻松灵感内容");
          return;
        }
        const payload = {
          action: "suggest_ecology_spark",
          theme_cn: themeVal,
          spark_text_cn: textVal
        };
        if (kindVal) payload.linked_kind = kindVal;
        sparkBtn.disabled = true;
        const res = await postJSON(ECO_ENDPOINT, payload);
        sparkBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已把轻松联动小灵感递给 " + who, "ok");
          renderEcologyGrowthCard(container);
        } else {
          notifyUser(formatFailure(res, "递交小灵感未完成"));
        }
      });
    }

    return doc;
  }

  // -- 2. 小镇虚构动态 vs 外部现实信息 vs 口头听闻分层 & 声音便笺留痕 --
  async function renderNewsLayeringCard(containerOrId) {
    const container = resolveContainer(containerOrId);
    if (!container) return null;
    injectStyles();
    const seq = nextHostSeq(container);
    const who = getSubjectName();

    if (!container.innerHTML.trim()) {
      container.innerHTML =
        '<div class="v02-hux-card"><div class="v02-hux-sub">正在读取小镇故事、外部现实新闻分层与声音便笺...</div></div>';
    }

    const fetched = await Promise.all([
      fetchJSON(WORLD_ENDPOINT),
      fetchJSON(CROSSMODAL_ENDPOINT)
    ]);
    const doc = fetched[0];
    const cmDoc = fetched[1];
    if (!isCurrentHostSeq(container, seq)) return doc;

    const unavailable = isDocUnavailable(doc);
    const data = extractPayload(doc, "world_lineage");
    const cmUnavail = isDocUnavailable(cmDoc);
    const cmData = extractPayload(cmDoc, "crossmodal");

    const ln = (data.layered_news && typeof data.layered_news === "object") ? data.layered_news : data;
    const localNews = asList(ln.local_world_news || data.local_world_news);
    const realFacts = asList(ln.external_real_facts || data.external_real_facts);
    const hearsayList = asList(ln.unverified_hearsay || data.unverified_hearsay);
    const factSources = asList(data.fact_sources);
    const audioNotes = asList(cmData.audio_notes);
    const audioNoteCount = (typeof cmData.audio_note_count === "number") ? cmData.audio_note_count : audioNotes.length;

    function renderNewsRows(items, badgeText, badgeCls, emptyText) {
      if (unavailable) {
        return '<div class="v02-hux-sub">世界分层模块暂未连接，当前保持诚实留白。</div>';
      }
      if (items.length === 0) {
        return '<div class="v02-hux-sub">' + safeEsc(emptyText) + '</div>';
      }
      return '<div class="v02-hux-list">' + items.slice(0, 5).map(function (it) {
        const title = String((it && (it.headline_cn || it.title_cn || it.title)) || "一条消息");
        const summary = String((it && (it.summary_cn || it.summary || it.body_cn)) || "");
        const src = String((it && (it.source_ref || it.source_title_cn || it.place_cn)) || "");
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            (summary ? ('<span class="v02-hux-sub">' + safeEsc(summary) + '</span>') : '') +
            (src ? ('<span class="v02-hux-sub">出处：' + safeEsc(src) + '</span>') : '') +
          '</div>' +
          '<span class="v02-hux-pill ' + badgeCls + '">' + safeEsc(badgeText) + '</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    let sourcesHtml = "";
    if (unavailable) {
      sourcesHtml = '<div class="v02-hux-sub">暂未读取到外部信息来源名录。</div>';
    } else if (factSources.length === 0) {
      sourcesHtml = '<div class="v02-hux-sub">还没有登记常用外部来源（文章、书目、网页或订阅源）。</div>';
    } else {
      sourcesHtml = '<div class="v02-hux-list">' + factSources.slice(0, 6).map(function (src) {
        const title = String((src && (src.title_cn || src.title)) || "外部来源");
        const kindCN = translateMap(SOURCE_KIND_LABELS, src && src.source_kind, "参考来源");
        const tierCN = translateMap(TRUST_TIER_LABELS, src && src.trust_tier, "常规参考");
        const ref = String((src && src.source_ref) || "");
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            (ref ? ('<span class="v02-hux-sub">' + safeEsc(ref) + '</span>') : '') +
          '</div>' +
          '<span class="v02-hux-pill">' + safeEsc(kindCN + " · " + tierCN) + '</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    let audioNotesHtml = "";
    if (cmUnavail) {
      audioNotesHtml = '<div class="v02-hux-sub">声音便笺模块暂未连接，当前保持诚实留白。</div>';
    } else if (audioNotes.length === 0) {
      audioNotesHtml = '<div class="v02-hux-sub">还没有留下声音便笺；可以记一段环境声或本地语音备忘，不上传原音频，也不编造转写文字。</div>';
    } else {
      audioNotesHtml = '<div class="v02-hux-list">' + audioNotes.slice(0, 6).map(function (an) {
        const title = String((an && (an.title_cn || an.title)) || "一段声音便笺");
        const durText = formatDurationCN(an && an.duration_seconds);
        const fmtLabel = translateMap(AUDIO_FORMAT_LABELS, an && an.audio_format, "语音便笺");
        const srcLabel = translateMap(AUDIO_SOURCE_LABELS, an && an.source_kind, "环境声随记");
        const tStatusRaw = String((an && an.transcript_status) || "UNAVAILABLE_LOCAL_ASR").toUpperCase();
        const tStatusLabel = translateMap(TRANSCRIPT_STATUS_LABELS, tStatusRaw, "未开启本地转写（仅留原声记录）");
        const tText = String((an && an.transcript_cn) || "").trim();
        const ambTag = String((an && an.ambient_tag_cn) || "").trim();
        const sideRaw = String((an && an.author_side) || "").toLowerCase();
        const sideLabel = sideRaw === "partner" ? "我留的" : (sideRaw === "subject" ? (who + " 留的") : "");
        const metaParts = [durText, fmtLabel, srcLabel];
        if (ambTag) metaParts.push("氛围：" + ambTag);
        if (sideLabel) metaParts.push(sideLabel);
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(metaParts.join(" · ")) + '</span>' +
            (tText ? ('<span class="v02-hux-sub">文字便记：' + safeEsc(tText) + '</span>') : '') +
          '</div>' +
          '<span class="v02-hux-pill' + (tStatusRaw === "USER_SUPPLIED" ? '' : ' warn') + '">' + safeEsc(tStatusLabel) + '</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-wb-card="news-layering">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">现实新闻与小镇故事严格分层</h4>' +
          '<span class="v02-hux-pill' + (unavailable ? ' warn' : '') + '">' + (unavailable ? '暂未连接' : '现实与虚构不混写') + '</span>' +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">小镇虚构动态</span>' +
            '<span class="v02-hux-pill v02-wb-pill-town">小镇故事·非现实</span>' +
          '</div>' +
          renderNewsRows(localNews, "小镇故事·非现实", "v02-wb-pill-town", "小镇街角最近安安静静，暂无新传闻。") +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">外部现实信息</span>' +
            '<span class="v02-hux-pill v02-wb-pill-real">现实来源·独立于小镇</span>' +
          '</div>' +
          renderNewsRows(realFacts, "现实来源·独立于小镇", "v02-wb-pill-real", "还没有登记来自现实世界的新闻或事实。") +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">口头听闻</span>' +
            '<span class="v02-hux-pill v02-wb-pill-hearsay">待核证</span>' +
          '</div>' +
          renderNewsRows(hearsayList, "待核证", "v02-wb-pill-hearsay", "当前没有待核实的口头听闻。") +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">已登记的外部参考来源</span>' +
            '<span class="v02-hux-pill">共 ' + factSources.length + ' 项</span>' +
          '</div>' +
          sourcesHtml +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-box" data-wb-form="layered-news">' +
            '<span class="v02-hux-sub"><strong>分享一条现实新闻 / 登记外部来源</strong>（严格标明现实来源或待核证，绝不冒充小镇传闻）</span>' +
            '<div class="v02-hux-inline-form">' +
              '<select class="v02-hux-select" data-wb-news-layer aria-label="信息分层">' +
                '<option value="EXTERNAL_REAL_FACT">外部现实信息（独立于小镇）</option>' +
                '<option value="UNVERIFIED_HEARSAY">口头听闻（待核证）</option>' +
              '</select>' +
              '<input type="text" class="v02-hux-input" data-wb-news-title maxlength="120" placeholder="标题（如：下周本地博物馆开放陶瓷特展）">' +
            '</div>' +
            '<div class="v02-hux-inline-form">' +
              '<input type="text" class="v02-hux-input" data-wb-news-summary maxlength="300" placeholder="内容简述（分享新闻时必填）">' +
              '<input type="text" class="v02-hux-input" data-wb-news-ref maxlength="240" placeholder="来源链接、书名或出处（现实新闻/登记来源必填）">' +
            '</div>' +
            '<div class="v02-hux-inline-form">' +
              '<select class="v02-hux-select" data-wb-src-kind aria-label="来源类型">' +
                '<option value="article">文章</option>' +
                '<option value="book">书目</option>' +
                '<option value="website">网页</option>' +
                '<option value="person_note">他人转述</option>' +
                '<option value="rss">订阅源</option>' +
              '</select>' +
              '<select class="v02-hux-select" data-wb-src-tier aria-label="来源可信度">' +
                '<option value="TRUSTED_REFERENCE">可靠参考</option>' +
                '<option value="PRIMARY_RECORD">一手原始记录</option>' +
                '<option value="UNVERIFIED_HEARSAY">口头听闻待核证</option>' +
              '</select>' +
              '<button type="button" class="v02-hux-btn pri" data-wb-news-submit="1">分享这条现实新闻</button>' +
              '<button type="button" class="v02-hux-btn" data-wb-src-submit="1">仅登记外部来源</button>' +
            '</div>' +
          '</div>' +
        '</div>' +

        '<div class="v02-wb-section" data-wb-section="audio-notes">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">声音便笺留痕</span>' +
            '<span class="v02-hux-pill">共 ' + audioNoteCount + ' 条 · 仅本地留痕</span>' +
          '</div>' +
          audioNotesHtml +
          '<div class="v02-wb-box" data-wb-form="audio-note">' +
            '<span class="v02-hux-sub"><strong>记一段声音便笺</strong>（可选本地音频自动读时长与指纹，绝不上传原文件，也不编造语音文字）</span>' +
            '<div class="v02-hux-inline-form">' +
              '<input type="file" accept="audio/*" class="v02-hux-input" data-wb-audio-file aria-label="选择本地音频文件">' +
              '<span class="v02-hux-sub" data-wb-audio-file-hint>未选本地文件时可直接手动填写保存</span>' +
            '</div>' +
            '<div class="v02-hux-inline-form">' +
              '<input type="text" class="v02-hux-input" data-wb-audio-title maxlength="80" placeholder="声音标题（如：晚间窗外细雨声）">' +
              '<input type="number" class="v02-hux-input" data-wb-audio-duration min="0.5" max="600" step="0.5" value="15" placeholder="时长(秒)" style="max-width:110px">' +
              '<select class="v02-hux-select" data-wb-audio-format aria-label="音频格式">' +
                '<option value="voice_memo">语音便笺</option>' +
                '<option value="wav">WAV 音频</option>' +
                '<option value="mp3">MP3 音频</option>' +
                '<option value="m4a">M4A 音频</option>' +
                '<option value="ogg">OGG 音频</option>' +
                '<option value="webm">WebM 音频</option>' +
              '</select>' +
              '<select class="v02-hux-select" data-wb-audio-source aria-label="声音来源">' +
                '<option value="ambient_memo">环境声随记</option>' +
                '<option value="local_file">本地音频文件</option>' +
                '<option value="mic_capture">麦克风录制</option>' +
              '</select>' +
            '</div>' +
            '<div class="v02-hux-inline-form">' +
              '<input type="text" class="v02-hux-input" data-wb-audio-ambient maxlength="40" placeholder="氛围标签（选填，如：雨夜书桌）" style="max-width:180px">' +
              '<input type="text" class="v02-hux-input" data-wb-audio-transcript maxlength="240" placeholder="手动文字摘要（选填；留空则如实标明未开启本地转写）">' +
              '<button type="button" class="v02-hux-btn pri" data-wb-audio-submit="1">保存声音便笺</button>' +
            '</div>' +
          '</div>' +
        '</div>' +
      '</div>';

    const newsBtn = container.querySelector("[data-wb-news-submit]");
    if (newsBtn) {
      newsBtn.addEventListener("click", async function () {
        const layerEl = container.querySelector("[data-wb-news-layer]");
        const titleEl = container.querySelector("[data-wb-news-title]");
        const sumEl = container.querySelector("[data-wb-news-summary]");
        const refEl = container.querySelector("[data-wb-news-ref]");
        const layerVal = layerEl ? String(layerEl.value || "EXTERNAL_REAL_FACT").trim() : "EXTERNAL_REAL_FACT";
        const titleVal = titleEl ? String(titleEl.value || "").trim() : "";
        const sumVal = sumEl ? String(sumEl.value || "").trim() : "";
        const refVal = refEl ? String(refEl.value || "").trim() : "";
        if (!titleVal || !sumVal) {
          notifyUser("请先写好新闻标题和内容简述");
          return;
        }
        if (layerVal === "EXTERNAL_REAL_FACT" && !refVal) {
          notifyUser(REASON_LABELS.MISSING_FACT_SOURCE);
          return;
        }
        const payload = {
          action: "record_layered_news_item",
          layer: layerVal,
          title_cn: titleVal,
          summary_cn: sumVal
        };
        if (refVal) payload.source_ref = refVal;
        newsBtn.disabled = true;
        const res = await postJSON(WORLD_ENDPOINT, payload);
        newsBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已按分层记下这条外部信息", "ok");
          renderNewsLayeringCard(container);
        } else {
          notifyUser(formatFailure(res, "记录外部信息未完成"));
        }
      });
    }

    const srcBtn = container.querySelector("[data-wb-src-submit]");
    if (srcBtn) {
      srcBtn.addEventListener("click", async function () {
        const titleEl = container.querySelector("[data-wb-news-title]");
        const refEl = container.querySelector("[data-wb-news-ref]");
        const kindEl = container.querySelector("[data-wb-src-kind]");
        const tierEl = container.querySelector("[data-wb-src-tier]");
        const titleVal = titleEl ? String(titleEl.value || "").trim() : "";
        const refVal = refEl ? String(refEl.value || "").trim() : "";
        const kindVal = kindEl ? String(kindEl.value || "article").trim() : "article";
        const tierVal = tierEl ? String(tierEl.value || "TRUSTED_REFERENCE").trim() : "TRUSTED_REFERENCE";
        if (!titleVal || !refVal) {
          notifyUser("登记外部来源请填好标题和出处（网址、书名或备注）");
          return;
        }
        srcBtn.disabled = true;
        const res = await postJSON(WORLD_ENDPOINT, {
          action: "register_external_fact_source",
          title_cn: titleVal,
          source_kind: kindVal,
          source_ref: refVal,
          trust_tier: tierVal
        });
        srcBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已把这条外部来源登记进参考目录", "ok");
          renderNewsLayeringCard(container);
        } else {
          notifyUser(formatFailure(res, "登记外部来源未完成"));
        }
      });
    }

    let localAudioSha256 = "";
    const audioFileEl = container.querySelector("[data-wb-audio-file]");
    const audioHintEl = container.querySelector("[data-wb-audio-file-hint]");
    if (audioFileEl) {
      audioFileEl.addEventListener("change", async function () {
        localAudioSha256 = "";
        const file = audioFileEl.files && audioFileEl.files[0];
        if (!file) {
          if (audioHintEl) audioHintEl.textContent = "未选本地文件时可直接手动填写保存";
          return;
        }
        const titleEl = container.querySelector("[data-wb-audio-title]");
        const durEl = container.querySelector("[data-wb-audio-duration]");
        const fmtEl = container.querySelector("[data-wb-audio-format]");
        const srcEl = container.querySelector("[data-wb-audio-source]");
        if (titleEl && !String(titleEl.value || "").trim()) {
          titleEl.value = stripFileExtension(file.name);
        }
        if (fmtEl) {
          fmtEl.value = inferAudioFormatFromFilename(file.name);
        }
        if (srcEl) {
          srcEl.value = "local_file";
        }
        if (audioHintEl) {
          audioHintEl.textContent = "正在本地读取音频时长与指纹，不上传原文件...";
        }
        const meta = await Promise.all([
          computeFileSHA256Hex(file),
          readAudioFileDurationSec(file)
        ]);
        localAudioSha256 = meta[0] || "";
        const durSec = meta[1];
        if (durEl && durSec != null) {
          durEl.value = String(durSec);
        }
        if (audioHintEl) {
          const hints = [];
          if (durSec != null) hints.push("时长 " + formatDurationCN(durSec));
          if (localAudioSha256) hints.push("本地指纹已算好");
          audioHintEl.textContent = hints.length > 0
            ? ("已就地读取：" + hints.join(" · ") + "（不上传原音频）")
            : "已选本地文件，可手动核对时长后保存（不上传原音频）";
        }
      });
    }

    const audioBtn = container.querySelector("[data-wb-audio-submit]");
    if (audioBtn) {
      audioBtn.addEventListener("click", async function () {
        const titleEl = container.querySelector("[data-wb-audio-title]");
        const durEl = container.querySelector("[data-wb-audio-duration]");
        const fmtEl = container.querySelector("[data-wb-audio-format]");
        const srcEl = container.querySelector("[data-wb-audio-source]");
        const ambEl = container.querySelector("[data-wb-audio-ambient]");
        const transEl = container.querySelector("[data-wb-audio-transcript]");

        const titleVal = titleEl ? String(titleEl.value || "").trim() : "";
        const durNum = durEl ? Number(durEl.value) : NaN;
        const fmtVal = fmtEl ? String(fmtEl.value || "voice_memo").trim() : "voice_memo";
        const srcVal = srcEl ? String(srcEl.value || "ambient_memo").trim() : "ambient_memo";
        const ambVal = ambEl ? String(ambEl.value || "").trim() : "";
        const transVal = transEl ? String(transEl.value || "").trim() : "";

        if (!titleVal) {
          notifyUser("请先给这段声音便笺起个标题");
          return;
        }
        if (!Number.isFinite(durNum) || durNum < 0.5 || durNum > 600) {
          notifyUser("时长请填在 0.5 到 600 秒之间");
          return;
        }
        const payload = {
          action: "ingest_audio_note",
          title_cn: titleVal,
          duration_seconds: durNum,
          audio_format: fmtVal,
          source_kind: srcVal,
          shared: true
        };
        if (localAudioSha256 && /^[0-9a-fA-F]{64}$/.test(localAudioSha256)) {
          payload.sha256_hex = localAudioSha256.toLowerCase();
        }
        if (ambVal) payload.ambient_tag_cn = ambVal;
        if (transVal) payload.transcript_cn = transVal;

        audioBtn.disabled = true;
        const res = await postJSON(CROSSMODAL_ENDPOINT, payload);
        audioBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已把这段声音便笺留在本地档案", "ok");
          renderNewsLayeringCard(container);
        } else {
          notifyUser(formatFailure(res, "保存声音便笺未完成"));
        }
      });
    }

    return doc;
  }

  // -- 3. 多载体习惯适配、身体历程、备份防改/意义版本/分叉谱系 & Ch.13 设备接力与省电保底 --
  async function renderCarrierLineageAndDeviceCard(containerOrId) {
    const container = resolveContainer(containerOrId);
    if (!container) return null;
    injectStyles();
    const seq = nextHostSeq(container);
    const who = getSubjectName();

    if (!container.innerHTML.trim()) {
      container.innerHTML =
        '<div class="v02-hux-card"><div class="v02-hux-sub">正在读取多载体适配、身体历程、谱系与设备接力状态...</div></div>';
    }

    const results = await Promise.all([
      fetchJSON(WORLD_ENDPOINT),
      fetchJSON(RUNTIME_ENDPOINT),
      fetchJSON(HONEST_ENDPOINT),
      fetchJSON(CROSSMODAL_ENDPOINT)
    ]);
    if (!isCurrentHostSeq(container, seq)) return results;

    const wlDoc = results[0];
    const rmDoc = results[1];
    const huxDoc = results[2];
    const cmDoc = results[3];

    const wlUnavail = isDocUnavailable(wlDoc);
    const wl = extractPayload(wlDoc, "world_lineage");
    const rmUnavail = isDocUnavailable(rmDoc);
    const rm = extractPayload(rmDoc, "runtime_migration");
    const huxUnavail = isDocUnavailable(huxDoc);
    const hux = extractPayload(huxDoc, "honest_ux");
    const cmUnavail = isDocUnavailable(cmDoc);
    const cm = extractPayload(cmDoc, "crossmodal");

    // A) 多载体感官与习惯适配
    const carrier = (wl.carrier_adaptation && typeof wl.carrier_adaptation === "object")
      ? wl.carrier_adaptation
      : ((wl.carrier_profile && typeof wl.carrier_profile === "object") ? wl.carrier_profile : {});
    const curCarrierKind = String(carrier.carrier_kind || "desktop_gui").toLowerCase();
    const curCarrierLabel = translateMap(CARRIER_KIND_LABELS, curCarrierKind, "桌面完整版");
    const adaptations = asList(carrier.active_adaptations || carrier.habit_adaptations || wl.active_adaptations);

    const carrierBtnsHtml = ["desktop_gui", "pocket_web", "headless_cli"].map(function (ck) {
      const preset = CARRIER_PRESETS[ck];
      const active = !wlUnavail && curCarrierKind === ck;
      return '<button type="button" class="v02-hux-btn' + (active ? ' v02-wb-btn-active' : '') + '" data-wb-carrier-switch="' + ck + '">' +
        safeEsc(preset.label) +
      '</button>';
    }).join("");

    let adaptListHtml = "";
    if (wlUnavail) {
      adaptListHtml = '<div class="v02-hux-sub">多载体适配模块暂未连接，稍后可切换当前终端体验。</div>';
    } else if (adaptations.length === 0) {
      adaptListHtml = '<div class="v02-hux-sub">当前按「' + safeEsc(curCarrierLabel) + '」的自然习惯陪伴，暂无额外改动项。</div>';
    } else {
      adaptListHtml = '<div class="v02-hux-list">' + adaptations.slice(0, 6).map(function (ad) {
        if (typeof ad === "string") {
          return '<div class="v02-hux-row"><span class="v02-hux-sub">' + safeEsc(ad) + '</span></div>';
        }
        const title = String(
          (ad && (ad.habit_cn || ad.title_cn || ad.domain_cn)) ||
          translateMap(CARRIER_ADAPTATION_CODE_LABELS, ad && ad.code, "习惯调整")
        );
        const advice = String((ad && (ad.habit_adjustment_cn || ad.adaptation_cn || ad.advice_cn || ad.summary_cn || ad.detail_cn)) || "按当前设备条件顺手调整");
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(advice) + '</span>' +
          '</div>' +
          '<span class="v02-hux-pill">实时适配</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    // B) 身体状态长期历程
    const bodyHistory = asList(wl.body_history);
    let bodyHtml = "";
    if (wlUnavail) {
      bodyHtml = '<div class="v02-hux-sub">身体状态长期历程模块暂未连接。</div>';
    } else if (bodyHistory.length === 0) {
      bodyHtml = '<div class="v02-hux-sub">暂无身体历程记录。</div>';
    } else {
      bodyHtml = '<div class="v02-hux-list">' + bodyHistory.slice(0, 6).map(function (bh) {
        const title = String((bh && (bh.period_label || bh.title_cn || bh.stage_cn || bh.state_cn || bh.summary_cn)) || "一段身体状态记录");
        const comfort = String((bh && (bh.comfort_summary_cn || bh.summary_cn)) || "").trim();
        const strainTag = String((bh && bh.illness_or_strain_tag) || "").trim();
        const restAdj = String((bh && (bh.rest_adjustment_cn || bh.detail_cn || bh.note_cn || bh.recovery_cn || bh.aftermath_cn)) || "").trim();
        const detailParts = [];
        if (comfort && comfort !== title) detailParts.push(comfort);
        if (restAdj && restAdj !== comfort) detailParts.push(restAdj);
        const detail = detailParts.join(" · ");
        const ts = formatShortTime(bh && (bh.recorded_at || bh.observed_at || bh.date));
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            (detail ? ('<span class="v02-hux-sub">' + safeEsc(detail) + '</span>') : '') +
          '</div>' +
          '<div class="v02-hux-pill-row">' +
            (strainTag ? ('<span class="v02-hux-pill warn">' + safeEsc(strainTag) + '</span>') : '') +
            (ts ? ('<span class="v02-hux-pill">' + safeEsc(ts) + '</span>') : '') +
          '</div>' +
        '</div>';
      }).join("") + '</div>';
    }

    // C) 备份防改历史 · 意义版本 · 分叉谱系
    const guard = (wl.backup_restore_guard && typeof wl.backup_restore_guard === "object") ? wl.backup_restore_guard : {};
    const guardText = wlUnavail
      ? "备份核对模块暂未连接，当前保持诚实留白。"
      : String(guard.plain_status_cn || guard.status_cn || "备份与恢复均如实留痕，绝不把回档伪装成一切未曾发生。");

    const meaningVersions = asList(wl.meaning_versions);
    const partnerMeaningNotes = asList(wl.partner_meaning_notes);
    let meaningHtml = "";
    if (wlUnavail) {
      meaningHtml = '<div class="v02-hux-sub">暂未读取到意义版本记录。</div>';
    } else if (meaningVersions.length === 0 && partnerMeaningNotes.length === 0) {
      meaningHtml = '<div class="v02-hux-sub">还没有记下旧物或记忆的新旧意义版本；可以顺手留一条自己的当下随记。</div>';
    } else {
      const mRows = [];
      meaningVersions.slice(0, 5).forEach(function (mv) {
        const subj = String((mv && (mv.subject_title_cn || mv.title_cn || mv.subject_ref)) || "一件旧物或往事");
        const prevM = String((mv && (mv.previous_meaning_cn || mv.earlier_meaning_cn)) || "");
        const curM = String((mv && (mv.current_meaning_cn || mv.meaning_cn || mv.note_cn || mv.summary_cn)) || "有了新的理解");
        const verNum = mv && mv.version_num != null ? ("第 " + mv.version_num + " 版") : "";
        const ver = mv && (mv.version_label || mv.version_no || mv.version);
        const verBadge = verNum || (ver ? ("版本 " + ver) : "意义演变");
        mRows.push(
          '<div class="v02-hux-row">' +
            '<div class="v02-hux-row-main">' +
              '<strong>' + safeEsc(subj) + '</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(prevM ? (prevM + " -> " + curM) : curM) + '</span>' +
            '</div>' +
            '<span class="v02-hux-pill">' + safeEsc(verBadge) + '</span>' +
          '</div>'
        );
      });
      partnerMeaningNotes.slice(0, 4).forEach(function (pn) {
        const subj = String((pn && (pn.subject_title_cn || pn.title_cn)) || "我的意义随记");
        const note = String((pn && (pn.note_cn || pn.summary_cn)) || "");
        if (!note) return;
        mRows.push(
          '<div class="v02-hux-row">' +
            '<div class="v02-hux-row-main">' +
              '<strong>' + safeEsc(subj) + '</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(note) + '</span>' +
            '</div>' +
            '<span class="v02-hux-pill">我的随记</span>' +
          '</div>'
        );
      });
      meaningHtml = '<div class="v02-hux-list">' + mRows.join("") + '</div>';
    }

    const branches = asList(wl.lineage_branches);
    let branchHtml = "";
    if (wlUnavail) {
      branchHtml = '<div class="v02-hux-sub">暂未读取到分叉谱系记录。</div>';
    } else if (branches.length === 0) {
      branchHtml = '<div class="v02-hux-sub">当前为单一连续谱系；若未来从某份备份分出另一段生活，会明确标注共有起点、各自独立生活。</div>';
    } else {
      branchHtml = '<div class="v02-hux-list">' + branches.slice(0, 5).map(function (br) {
        const label = String((br && (br.branch_label_cn || br.title_cn || br.branch_id)) || "独立分支");
        const origin = String((br && (br.origin_instance_id || br.origin_anchor_cn || br.fork_point_cn || br.shared_origin_cn)) || "共有起始备份");
        const note = String((br && (br.reason_cn || br.independence_note_cn || br.summary_cn || br.note_cn)) || "此后各自独立经历，不强行合并");
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(label) + '</strong>' +
            '<span class="v02-hux-sub">起点：' + safeEsc(origin) + ' · ' + safeEsc(note) + '</span>' +
          '</div>' +
          '<span class="v02-hux-pill">共有起点·各自独立生活</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    // D) Ch.13 设备接力、省电保底与工作台断点/色板速览
    const dp = (rm.device_presence && typeof rm.device_presence === "object") ? rm.device_presence : {};
    const activeDevObj = (dp.active_device && typeof dp.active_device === "object") ? dp.active_device : null;
    const rawActiveDevName = String(
      dp.active_device_label ||
      (activeDevObj && (activeDevObj.label_cn || activeDevObj.device_name || activeDevObj.device_id)) ||
      dp.active_device_id ||
      ""
    ).trim();
    const hasLeaseFlags = dp.lease_active !== undefined || dp.lease_expired !== undefined;
    const leaseLive = dp.lease_active === true && dp.lease_expired !== true;
    const activeDevName = hasLeaseFlags ? (leaseLive ? rawActiveDevName : "") : rawActiveDevName;
    const leaseEpoch = Number(dp.lease_epoch || 0) || 0;
    const epochGuarded = dp.epoch_guard_enforced != null ? (dp.epoch_guard_enforced !== false) : (dp.epoch_guarded !== false);
    const dpText = rmUnavail
      ? "设备接力状态暂未连接。"
      : ((activeDevName ? ("当前活跃设备：" + activeDevName) : "当前暂无独占接力设备（随时可平稳接手）") +
         " · 接力轮次 第 " + leaseEpoch + " 轮" +
         (epochGuarded ? " · 已开启防旧端误覆盖" : ""));

    const bs = (hux.budget_survival && typeof hux.budget_survival === "object") ? hux.budget_survival : {};
    const bsModeRaw = String(bs.mode || bs.runtime_mode || "NORMAL").toUpperCase();
    const bsModeLabel = translateMap(BUDGET_MODE_LABELS, bsModeRaw, "正常充裕");
    const bsScale = (typeof bs.budget_scale_pct === "number") ? bs.budget_scale_pct : null;
    const bsNoExcuse = bs.excuse_fabricated !== true;
    const preservedState = (bs.preserved_survival_state && typeof bs.preserved_survival_state === "object") ? bs.preserved_survival_state : {};
    const preservedChecks = asList(preservedState.activity_checkpoints || bs.preserved_checkpoints);
    const preservedCommits = asList(preservedState.pending_commitments || bs.preserved_commitments);
    const bsGuarantees = [];
    if (bs.allow_commitment_fulfillment !== false) bsGuarantees.push("重要约定照常守住");
    if (bs.allow_essential_reconciliation !== false) bsGuarantees.push("工作区断点继续保留");
    if (bs.allow_deletion_enforcement !== false) bsGuarantees.push("遗忘与删改照常生效");
    if (preservedChecks.length > 0) bsGuarantees.push("保留断点 " + preservedChecks.length + " 处");
    if (preservedCommits.length > 0) bsGuarantees.push("守住约定 " + preservedCommits.length + " 项");
    const bsText = huxUnavail
      ? "省电保底状态暂未连接。"
      : ("当前档位：" + bsModeLabel +
         (bsScale !== null ? ("（可用步幅 " + bsScale + "%）") : "") +
         " · " + (bsNoExcuse ? "如实说明省电，不装累找借口" : "状态待复核") +
         (bsGuarantees.length ? (" · " + bsGuarantees.join(" / ")) : ""));

    const paletteStudies = asList(cm.palette_studies);
    const workPaletteApps = asList(cm.work_palette_applications);
    const mdConflicts = asList(hux.md_conflicts || hux.representations);
    const wbSummaryText = (cmUnavail && huxUnavail)
      ? "工作台断点与色板关联模块暂未连接。"
      : ("色板研究 " + paletteStudies.length + " 组 · 已关联作品配色 " + workPaletteApps.length + " 处 · 工作区文档核对 " + mdConflicts.length + " 项");

    const wbLinkPreview = workPaletteApps.length > 0
      ? workPaletteApps.slice(0, 3).map(function (app) {
          const wt = String((app && (app.work_title || app.work_id)) || "作品草稿");
          const hx = Array.isArray(app && app.applied_hex)
            ? app.applied_hex.filter(Boolean).join(" / ")
            : String((app && (app.selected_hex || app.hex)) || "");
          return wt + (hx ? (" (" + hx + ")") : "");
        }).join(" · ")
      : "";

    // E) 运行状态与四段预算一眼看（诚实状态分类 + 四时段预算 + 总账/情绪/租约健康）
    const obs = (rm.observability_status && typeof rm.observability_status === "object") ? rm.observability_status : {};
    const obsClassRaw = String(obs.observability_class || "").trim().toUpperCase();
    const obsStalled = obs.stalled_flag === true;
    const obsLabel = rmUnavail
      ? "暂未连接"
      : (obsStalled
        ? "运行卡顿需关注"
        : translateMap(OBSERVABILITY_CLASS_LABELS, obsClassRaw, "风平浪静"));
    const obsWarn = !rmUnavail && (obsStalled || obsClassRaw === "PENDING_UNKNOWN_SUSPENDED" || obsClassRaw === "STALLED" || obsClassRaw === "STALLED_NEEDS_ATTENTION");
    let obsDetail = "";
    if (rmUnavail) {
      obsDetail = "运行状态接口暂未连接，当前保持诚实留白。";
    } else if (obsStalled) {
      obsDetail = "检测到运行节奏卡住，不会伪装成风平浪静，建议看看日志或轻点重试。";
    } else if (obs.has_pending_unknown === true || obsClassRaw === "PENDING_UNKNOWN_SUSPENDED") {
      obsDetail = "当前还有待核对的悬停事项，等待确认后再继续推进。";
    } else if (obs.is_intentional_rest === true || obsClassRaw === "INTENTIONAL_REST_RECOVERY") {
      obsDetail = "属于主动安静休息恢复阶段，一切正常，并非运行卡顿。";
    } else if (obs.is_quiet_unblocked === true || obsClassRaw === "QUIET_EVENTLESS_DAY") {
      obsDetail = "今天平顺无阻塞，安安静静地过日常。";
    } else {
      obsDetail = "日常运行平稳，没有发现阻滞或异常。";
    }

    const quota = (rm.budget_quota_status && typeof rm.budget_quota_status === "object") ? rm.budget_quota_status : {};
    const qActiveSlot = String(quota.active_slot || "").trim().toLowerCase();
    const qSlotLabel = qActiveSlot ? translateMap(SLOT_NAME_LABELS, qActiveSlot, qActiveSlot) : "";
    const qUsed = (typeof quota.used === "number") ? quota.used : 0;
    const qCap = (typeof quota.daily_cap === "number") ? quota.daily_cap : null;
    const qRem = (typeof quota.remaining === "number") ? quota.remaining : (qCap != null ? Math.max(0, qCap - qUsed) : null);
    const qSlotCap = (typeof quota.slot_cap === "number") ? quota.slot_cap : null;
    const qSlotRem = (typeof quota.slot_remaining === "number") ? quota.slot_remaining : null;
    const qCarryPct = (typeof quota.carry_ratio === "number") ? Math.round(quota.carry_ratio * 100) : null;
    let quotaText = "";
    if (rmUnavail) {
      quotaText = "四段预算状态暂未连接。";
    } else {
      const qParts = [];
      if (qSlotLabel) {
        if (qSlotRem != null && qSlotCap != null) {
          qParts.push("当前时段：" + qSlotLabel + "（本段余量 " + qSlotRem + " / " + qSlotCap + "）");
        } else {
          qParts.push("当前时段：" + qSlotLabel + (qSlotCap != null ? ("（本段上限 " + qSlotCap + "）") : ""));
        }
      }
      if (qCap != null) {
        qParts.push("今日剩余 " + (qRem != null ? qRem : 0) + " / " + qCap + "（已用 " + qUsed + "）");
      } else if (quota.present === true) {
        qParts.push("今日已用 " + qUsed + " 次");
      } else {
        qParts.push("今日暂未产生预算消耗记录");
      }
      if (qCarryPct != null) {
        qParts.push("结余滚存 " + qCarryPct + "%");
      }
      if (quota.exhausted === true) {
        qParts.push("本段已用完，安静等待下时段");
      }
      quotaText = qParts.join(" · ");
    }

    const ledger = (rm.canonical_ledger_status && typeof rm.canonical_ledger_status === "object") ? rm.canonical_ledger_status : {};
    const affect = (rm.s07_affect_summary && typeof rm.s07_affect_summary === "object") ? rm.s07_affect_summary : {};
    const lease = (rm.representation_lease_health && typeof rm.representation_lease_health === "object") ? rm.representation_lease_health : {};
    const survival = (rm.budget_survival_status && typeof rm.budget_survival_status === "object") ? rm.budget_survival_status : {};

    const healthParts = [];
    if (rmUnavail) {
      healthParts.push("总账、情绪与权限租约健康信息暂未连接。");
    } else {
      if (ledger.present === true) {
        const je = Number(ledger.journal_events || 0) || 0;
        const dc = Number(ledger.decisions || 0) || 0;
        const un = Number(ledger.unresolved_attempts || 0) || 0;
        healthParts.push("总账：日志 " + je + " 条 / 决定 " + dc + " 项" + (un > 0 ? ("（待核收 " + un + " 项）") : "（无悬停）"));
      } else {
        healthParts.push("总账：待首次写入");
      }
      if (affect.present === true) {
        const ae = Number(affect.entry_count || 0) || 0;
        const aa = Number(affect.active_count || 0) || 0;
        healthParts.push("情绪记录：共 " + ae + " 条（活跃 " + aa + " 条）");
      } else {
        healthParts.push("情绪记录：平稳留白");
      }
      const lAct = Number(lease.active_count || 0) || 0;
      const lExp = Number(lease.expired_count || 0) || 0;
      const lRev = Number(lease.revoked_count || 0) || 0;
      healthParts.push("权限租约：有效 " + lAct + " / 过期 " + lExp + " / 已收回 " + lRev);
      if (survival.tier) {
        const survLabel = translateMap(BUDGET_MODE_LABELS, survival.tier, "正常充裕");
        healthParts.push("省电层级：" + survLabel);
      }
    }
    const activeLeases = asList(lease.leases).filter(function (item) {
      return item && String(item.status || "").toLowerCase() === "active" && String(item.scope || "").trim();
    });
    const activeLeaseBtnsHtml = (!rmUnavail && activeLeases.length > 0)
      ? '<div class="v02-hux-inline-form" style="margin-top:4px">' + activeLeases.slice(0, 4).map(function (ls) {
          const sc = String(ls.scope || "").trim();
          const lid = String(ls.lease_id || "").trim();
          return '<button type="button" class="v02-hux-btn" data-wb-revoke-lease-scope="' + safeEsc(sc) + '" data-wb-revoke-lease-id="' + safeEsc(lid) + '">收回租约：' + safeEsc(sc) + '</button>';
        }).join("") + '</div>'
      : '';

    // F) 主动联络节制开关
    const pro = (rm.proactive_outbound && typeof rm.proactive_outbound === "object") ? rm.proactive_outbound : {};
    const proEnabled = pro.enabled === true;
    const proQuietStart = String(pro.quiet_start_hm || "22:30").trim() || "22:30";
    const proQuietEnd = String(pro.quiet_end_hm || "07:30").trim() || "07:30";
    const proDailyCap = (typeof pro.daily_cap === "number" && pro.daily_cap >= 1 && pro.daily_cap <= 6) ? pro.daily_cap : 2;
    const proCooldown = (typeof pro.min_cooldown_minutes === "number" && pro.min_cooldown_minutes >= 30 && pro.min_cooldown_minutes <= 1440) ? pro.min_cooldown_minutes : 180;
    const proSentToday = Number(pro.sent_today_count || 0) || 0;
    const proLastSent = formatShortTime(pro.last_sent_at);
    const proQueue = asList(pro.pending_queue);

    let proQueueHtml = "";
    if (rmUnavail) {
      proQueueHtml = '<div class="v02-hux-sub">主动联络队列暂未连接。</div>';
    } else if (proQueue.length === 0) {
      proQueueHtml = '<div class="v02-hux-sub">当前没有排队待发的主动消息。</div>';
    } else {
      proQueueHtml = '<div class="v02-hux-list">' + proQueue.slice(0, 6).map(function (msg, idx) {
        const mid = String((msg && (msg.message_id || msg.id)) || ("msg_" + (idx + 1)));
        const txt = String((msg && (msg.message_cn || msg.text_cn || msg.message)) || "一条主动问候");
        const rsn = String((msg && msg.reason_cn) || "").trim();
        const stRaw = String((msg && msg.status) || "QUEUED").toUpperCase();
        const stLabel = translateMap(PROACTIVE_MSG_STATUS_LABELS, stRaw, "排队等待中");
        const ts = formatShortTime(msg && msg.created_at);
        const isQueued = stRaw === "QUEUED";
        return '<div class="v02-hux-row" style="flex-direction:column;align-items:stretch;gap:5px" data-wb-pro-row="' + safeEsc(mid) + '">' +
          '<div class="v02-hux-card-head">' +
            '<strong>' + safeEsc(txt) + '</strong>' +
            '<span class="v02-hux-pill' + (isQueued ? ' warn' : '') + '">' + safeEsc(stLabel) + '</span>' +
          '</div>' +
          ((rsn || ts) ? ('<span class="v02-hux-sub">' + safeEsc([rsn ? ("缘由：" + rsn) : "", ts].filter(Boolean).join(" · ")) + '</span>') : '') +
          (isQueued
            ? '<div class="v02-hux-inline-form">' +
                '<button type="button" class="v02-hux-btn pri" data-wb-pro-act="acknowledge" data-wb-pro-msg-id="' + safeEsc(mid) + '">收到了</button>' +
                '<button type="button" class="v02-hux-btn" data-wb-pro-act="cancel" data-wb-pro-msg-id="' + safeEsc(mid) + '">先取消</button>' +
              '</div>'
            : '') +
        '</div>';
      }).join("") + '</div>';
    }

    // G) 体面告别与只读封存（折叠在长期停用与体面归档中）
    const ret = (rm.retirement_status && typeof rm.retirement_status === "object") ? rm.retirement_status : {};
    const retStatusRaw = String(ret.status || "ACTIVE").trim().toUpperCase();
    const retStatusLabel = rmUnavail ? "暂未连接" : translateMap(RETIREMENT_STATUS_LABELS, retStatusRaw, "活跃运行中");
    const retPreparedAt = formatShortTime(ret.prepared_at);
    const retSealedAt = formatShortTime(ret.sealed_at);
    const retFarewell = String(ret.farewell_note_cn || "").trim();
    const retPhrase = String(ret.confirmation_phrase || "").trim();
    const retManifestSummary = formatArchiveManifestCN(ret.archive_manifest);
    const retOpenAttr = (retStatusRaw === "PENDING_CONFIRMATION" || retStatusRaw === "RETIRED_ARCHIVE_SEALED") ? " open" : "";

    let retireControlsHtml = "";
    if (rmUnavail) {
      retireControlsHtml = '<div class="v02-hux-sub">归档封存状态暂未连接，请待服务在线后再操作。</div>';
    } else if (retStatusRaw === "RETIRED_ARCHIVE_SEALED") {
      retireControlsHtml =
        '<div class="v02-wb-box">' +
          '<strong style="font-size:12px">已温和封存为只读档案</strong>' +
          '<span class="v02-hux-sub">自主思考与日常活动已安静停歇，所有回忆、信物与手艺记录均完好保留供随时翻阅，绝不删除。</span>' +
          (retSealedAt ? ('<span class="v02-hux-sub">封存时间：' + safeEsc(retSealedAt) + '</span>') : '') +
          (retFarewell ? ('<span class="v02-hux-sub">告别留话：' + safeEsc(retFarewell) + '</span>') : '') +
          (retManifestSummary ? ('<span class="v02-hux-sub">归档清单：' + safeEsc(retManifestSummary) + '</span>') : '') +
        '</div>';
    } else if (retStatusRaw === "PENDING_CONFIRMATION") {
      retireControlsHtml =
        '<div class="v02-wb-box" data-wb-form="retire-confirm">' +
          '<strong style="font-size:12px">第二步：核对清单并二次确认只读封存</strong>' +
          (retPreparedAt ? ('<span class="v02-hux-sub">清单准备时间：' + safeEsc(retPreparedAt) + '</span>') : '') +
          (retManifestSummary ? ('<span class="v02-hux-sub">只读保留清单：' + safeEsc(retManifestSummary) + '</span>') : '') +
          '<span class="v02-hux-sub">请照下方确认口令完整输入后再确认封存：<strong>「' + safeEsc(retPhrase || "确认温和封存归档") + '」</strong></span>' +
          '<div class="v02-hux-inline-form">' +
            '<input type="text" class="v02-hux-input" data-wb-retire-phrase maxlength="120" placeholder="请完整输入上方确认口令">' +
            '<input type="text" class="v02-hux-input" data-wb-retire-confirm-farewell maxlength="400" value="' + safeEsc(retFarewell) + '" placeholder="最终告别留话（选填）">' +
          '</div>' +
          '<div class="v02-hux-inline-form">' +
            '<button type="button" class="v02-hux-btn v02-wb-btn-warn" data-wb-retire-confirm="1">确认只读封存</button>' +
            '<button type="button" class="v02-hux-btn" data-wb-retire-cancel="1">取消封存</button>' +
          '</div>' +
        '</div>';
    } else {
      retireControlsHtml =
        '<div class="v02-wb-box" data-wb-form="retire-prepare">' +
          '<strong style="font-size:12px">第一步：准备只读封存清单（可随时取消）</strong>' +
          '<div class="v02-hux-inline-form">' +
            '<input type="text" class="v02-hux-input" data-wb-retire-reason maxlength="240" placeholder="停用原因（选填，如：暂告一段落）">' +
            '<input type="text" class="v02-hux-input" data-wb-retire-farewell maxlength="400" placeholder="想留下的告别寄语（选填）">' +
            '<button type="button" class="v02-hux-btn" data-wb-retire-prepare="1">准备封存清单</button>' +
          '</div>' +
        '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-wb-card="carrier-lineage-device">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">多载体适配、身体历程、谱系与设备接力</h4>' +
          '<span class="v02-hux-pill">' + safeEsc(curCarrierLabel) + '</span>' +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">多载体感官与习惯适配</span>' +
            '<div class="v02-hux-pill-row">' + carrierBtnsHtml + '</div>' +
          '</div>' +
          adaptListHtml +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">身体状态长期历程</span>' +
            '<span class="v02-hux-pill">共 ' + bodyHistory.length + ' 条</span>' +
          '</div>' +
          bodyHtml +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">备份防改历史 · 意义版本 · 分叉谱系</span>' +
            '<span class="v02-hux-pill">共有起点·各自独立生活</span>' +
          '</div>' +
          '<div class="v02-wb-box">' +
            '<strong style="font-size:12px">备份恢复诚实守门</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(guardText) + '</span>' +
          '</div>' +
          meaningHtml +
          '<div class="v02-wb-box" data-wb-form="meaning-note">' +
            '<span class="v02-hux-sub"><strong>留一条我的意义随记</strong>（不覆盖 ' + safeEsc(who) + ' 自己的旧理解，并排留存）</span>' +
            '<div class="v02-hux-inline-form">' +
              '<input type="text" class="v02-hux-input" data-wb-meaning-title maxlength="120" placeholder="物件、作品或往事名称" style="max-width:190px">' +
              '<input type="text" class="v02-hux-input" data-wb-meaning-note maxlength="240" placeholder="写下你回头看的新感受或补充">' +
              '<button type="button" class="v02-hux-btn pri" data-wb-meaning-submit="1">留一条我的意义随记</button>' +
            '</div>' +
          '</div>' +
          branchHtml +
        '</div>' +

        '<div class="v02-wb-section">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">设备接力与省电保底（Ch.13）</span>' +
            '<span class="v02-hux-pill">如实保底 · 不装累</span>' +
          '</div>' +
          '<div class="v02-wb-grid">' +
            '<div class="v02-wb-box">' +
              '<strong style="font-size:12px">设备在线接力</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(dpText) + '</span>' +
            '</div>' +
            '<div class="v02-wb-box">' +
              '<strong style="font-size:12px">省电保底与承诺守护</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(bsText) + '</span>' +
            '</div>' +
          '</div>' +
          '<div class="v02-wb-box">' +
            '<strong style="font-size:12px">工作台断点与色板关联速览</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(wbSummaryText) + (wbLinkPreview ? (' · 最近关联：' + safeEsc(wbLinkPreview)) : '') + '</span>' +
          '</div>' +
        '</div>' +

        '<div class="v02-wb-section" data-wb-section="observability-quota">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">运行状态与四段预算一眼看</span>' +
            '<span class="v02-hux-pill' + (obsWarn ? ' warn' : '') + '">' + safeEsc(obsLabel) + '</span>' +
          '</div>' +
          '<div class="v02-wb-grid">' +
            '<div class="v02-wb-box">' +
              '<strong style="font-size:12px">当前运行观察</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(obsDetail) + '</span>' +
            '</div>' +
            '<div class="v02-wb-box">' +
              '<strong style="font-size:12px">四段节律预算余量</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(quotaText) + '</span>' +
            '</div>' +
          '</div>' +
          '<div class="v02-wb-box">' +
            '<strong style="font-size:12px">总账、情绪与权限租约健康</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(healthParts.join(" · ")) + '</span>' +
            activeLeaseBtnsHtml +
          '</div>' +
        '</div>' +

        '<div class="v02-wb-section" data-wb-section="proactive-outbound">' +
          '<div class="v02-wb-sec-head">' +
            '<span class="v02-wb-sec-title">主动联络节制开关</span>' +
            '<span class="v02-hux-pill' + (proEnabled ? '' : ' warn') + '">' + (proEnabled ? '已开启节制联络' : '默认关闭·不主动打扰') + '</span>' +
          '</div>' +
          '<div class="v02-wb-box" data-wb-form="proactive-outbound">' +
            '<label class="v02-wb-check-label">' +
              '<input type="checkbox" data-wb-pro-enabled' + (proEnabled ? ' checked' : '') + '>' +
              '<span>允许 ' + safeEsc(who) + ' 在非安静时段按上限主动联络</span>' +
            '</label>' +
            '<div class="v02-hux-inline-form">' +
              '<label class="v02-wb-mini-field">免打扰开始 <input type="text" class="v02-hux-input" data-wb-pro-qstart value="' + safeEsc(proQuietStart) + '" maxlength="5" style="width:74px" placeholder="22:30"></label>' +
              '<label class="v02-wb-mini-field">免打扰结束 <input type="text" class="v02-hux-input" data-wb-pro-qend value="' + safeEsc(proQuietEnd) + '" maxlength="5" style="width:74px" placeholder="07:30"></label>' +
              '<label class="v02-wb-mini-field">每日上限 <input type="number" class="v02-hux-input" data-wb-pro-cap min="1" max="6" step="1" value="' + proDailyCap + '" style="width:62px"></label>' +
              '<label class="v02-wb-mini-field">冷却(分) <input type="number" class="v02-hux-input" data-wb-pro-cooldown min="30" max="1440" step="15" value="' + proCooldown + '" style="width:74px"></label>' +
              '<button type="button" class="v02-hux-btn pri" data-wb-pro-save="1">保存节制设置</button>' +
            '</div>' +
            '<span class="v02-hux-sub">今日已排入 ' + proSentToday + ' / ' + proDailyCap + ' 次' + (proLastSent ? (' · 最近一次：' + safeEsc(proLastSent)) : '') + '</span>' +
          '</div>' +
          proQueueHtml +
        '</div>' +

        '<div class="v02-wb-section" data-wb-section="dignified-retirement">' +
          '<details class="v02-wb-details" data-wb-retire-details="1"' + retOpenAttr + '>' +
            '<summary>' +
              '<span>长期停用与体面归档</span>' +
              '<span class="v02-hux-pill' + (retStatusRaw === "PENDING_CONFIRMATION" ? ' warn' : '') + '">' + safeEsc(retStatusLabel) + '</span>' +
            '</summary>' +
            '<div class="v02-wb-details-body">' +
              '<span class="v02-hux-sub"><strong>体面告别与只读封存：</strong>所有珍藏信物、共同回忆与手艺记录都将完整保留为只读档案，绝不删除或销毁。</span>' +
              retireControlsHtml +
            '</div>' +
          '</details>' +
        '</div>' +
      '</div>';

    container.querySelectorAll("[data-wb-carrier-switch]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const ck = btn.getAttribute("data-wb-carrier-switch") || "";
        const preset = CARRIER_PRESETS[ck];
        if (!preset) return;
        btn.disabled = true;
        const res = await postJSON(WORLD_ENDPOINT, {
          action: "sync_carrier_profile_and_adapt_habits",
          carrier_kind: ck,
          visual_preview: preset.visual_preview,
          audio_output: preset.audio_output,
          desk_stage: preset.desk_stage,
          camera_input: preset.camera_input
        });
        btn.disabled = false;
        if (res && res.ok) {
          notifyUser("已同步为「" + preset.label + "」并更新习惯适配建议", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "切换载体适配未完成"));
        }
      });
    });

    const meanBtn = container.querySelector("[data-wb-meaning-submit]");
    if (meanBtn) {
      meanBtn.addEventListener("click", async function () {
        const titleEl = container.querySelector("[data-wb-meaning-title]");
        const noteEl = container.querySelector("[data-wb-meaning-note]");
        const titleVal = titleEl ? String(titleEl.value || "").trim() : "";
        const noteVal = noteEl ? String(noteEl.value || "").trim() : "";
        if (!titleVal || !noteVal) {
          notifyUser("请先写上物件或往事名称，再留下你的意义随记");
          return;
        }
        meanBtn.disabled = true;
        const res = await postJSON(WORLD_ENDPOINT, {
          action: "propose_meaning_note",
          subject_title_cn: titleVal,
          note_cn: noteVal
        });
        meanBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已记下这条意义随记，和原先理解并排保存", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "保存意义随记未完成"));
        }
      });
    }

    container.querySelectorAll("[data-wb-revoke-lease-scope]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const sc = btn.getAttribute("data-wb-revoke-lease-scope") || "";
        const lid = btn.getAttribute("data-wb-revoke-lease-id") || "";
        if (!sc) return;
        const payload = {
          action: "revoke_representation_lease",
          scope: sc,
          reason_cn: "伴侣端主动收回权限租约"
        };
        if (lid) payload.lease_id = lid;
        btn.disabled = true;
        const res = await postJSON(RUNTIME_ENDPOINT, payload);
        btn.disabled = false;
        if (res && res.ok) {
          notifyUser("已收回范围「" + sc + "」的权限租约", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "收回权限租约未完成"));
        }
      });
    });

    const proSaveBtn = container.querySelector("[data-wb-pro-save]");
    if (proSaveBtn) {
      proSaveBtn.addEventListener("click", async function () {
        const enEl = container.querySelector("[data-wb-pro-enabled]");
        const qsEl = container.querySelector("[data-wb-pro-qstart]");
        const qeEl = container.querySelector("[data-wb-pro-qend]");
        const capEl = container.querySelector("[data-wb-pro-cap]");
        const cdEl = container.querySelector("[data-wb-pro-cooldown]");

        const enabledVal = Boolean(enEl && enEl.checked);
        const qsVal = qsEl ? String(qsEl.value || "").trim() : "22:30";
        const qeVal = qeEl ? String(qeEl.value || "").trim() : "07:30";
        const capVal = capEl ? parseInt(String(capEl.value || ""), 10) : 2;
        const cdVal = cdEl ? parseInt(String(cdEl.value || ""), 10) : 180;

        if (!/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(qsVal) || !/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(qeVal)) {
          notifyUser(REASON_LABELS.INVALID_QUIET_HOURS);
          return;
        }
        if (!Number.isInteger(capVal) || capVal < 1 || capVal > 6) {
          notifyUser(REASON_LABELS.INVALID_DAILY_CAP);
          return;
        }
        if (!Number.isInteger(cdVal) || cdVal < 30 || cdVal > 1440) {
          notifyUser(REASON_LABELS.INVALID_COOLDOWN_MINUTES);
          return;
        }

        proSaveBtn.disabled = true;
        const res = await postJSON(RUNTIME_ENDPOINT, {
          action: "configure_proactive_outbound",
          enabled: enabledVal,
          quiet_start_hm: qsVal,
          quiet_end_hm: qeVal,
          daily_cap: capVal,
          min_cooldown_minutes: cdVal
        });
        proSaveBtn.disabled = false;
        if (res && res.ok) {
          notifyUser(enabledVal ? "已开启并保存主动联络节制设置" : "已保持主动联络关闭并保存设置", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "保存主动联络设置未完成"));
        }
      });
    }

    container.querySelectorAll("[data-wb-pro-act]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const dec = btn.getAttribute("data-wb-pro-act") || "";
        const mid = btn.getAttribute("data-wb-pro-msg-id") || "";
        if (!mid || (dec !== "acknowledge" && dec !== "cancel")) return;
        btn.disabled = true;
        const res = await postJSON(RUNTIME_ENDPOINT, {
          action: "acknowledge_or_cancel_proactive_message",
          message_id: mid,
          decision: dec
        });
        btn.disabled = false;
        if (res && res.ok) {
          notifyUser(dec === "acknowledge" ? "已确认收到这条主动消息" : "已取消这条排队中的主动消息", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "处理主动消息未完成"));
        }
      });
    });

    const retPrepBtn = container.querySelector("[data-wb-retire-prepare]");
    if (retPrepBtn) {
      retPrepBtn.addEventListener("click", async function () {
        const rsnEl = container.querySelector("[data-wb-retire-reason]");
        const fwEl = container.querySelector("[data-wb-retire-farewell]");
        const payload = { action: "prepare_dignified_retirement" };
        const rsnVal = rsnEl ? String(rsnEl.value || "").trim() : "";
        const fwVal = fwEl ? String(fwEl.value || "").trim() : "";
        if (rsnVal) payload.reason_cn = rsnVal;
        if (fwVal) payload.farewell_note_cn = fwVal;
        retPrepBtn.disabled = true;
        const res = await postJSON(RUNTIME_ENDPOINT, payload);
        retPrepBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已整理只读封存清单，请核对口令后决定是否二次确认", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "准备封存清单未完成"));
        }
      });
    }

    const retCancelBtn = container.querySelector("[data-wb-retire-cancel]");
    if (retCancelBtn) {
      retCancelBtn.addEventListener("click", async function () {
        retCancelBtn.disabled = true;
        const res = await postJSON(RUNTIME_ENDPOINT, {
          action: "cancel_dignified_retirement"
        });
        retCancelBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已取消封存准备，恢复正常活跃陪伴", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "取消封存未完成"));
        }
      });
    }

    const retConfirmBtn = container.querySelector("[data-wb-retire-confirm]");
    if (retConfirmBtn) {
      retConfirmBtn.addEventListener("click", async function () {
        const phraseEl = container.querySelector("[data-wb-retire-phrase]");
        const fwEl = container.querySelector("[data-wb-retire-confirm-farewell]");
        const phraseVal = phraseEl ? String(phraseEl.value || "").trim() : "";
        const fwVal = fwEl ? String(fwEl.value || "").trim() : "";
        if (!phraseVal) {
          notifyUser(REASON_LABELS.MISSING_CONFIRMATION_PHRASE);
          return;
        }
        const payload = {
          action: "confirm_dignified_retirement",
          confirmation_phrase: phraseVal
        };
        if (fwVal) payload.farewell_note_cn = fwVal;
        retConfirmBtn.disabled = true;
        const res = await postJSON(RUNTIME_ENDPOINT, payload);
        retConfirmBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已完成只读封存归档，所有回忆与信物均完好留存", "ok");
          renderCarrierLineageAndDeviceCard(container);
        } else {
          notifyUser(formatFailure(res, "二次确认封存未完成"));
        }
      });
    }

    return results;
  }

  function refreshAll(opts) {
    if (typeof document === "undefined" || !document.getElementById) return Promise.resolve([]);
    const forceAll = !!(opts && opts.force === true);
    if (forceAll) invalidateCache();
    const shouldRender = function (el) {
      return !!(el && (forceAll || isHostVisible(el)));
    };
    const jobs = [];
    const ecoDrawer = document.getElementById("v02WaveBEcologyHost");
    if (shouldRender(ecoDrawer)) jobs.push(renderEcologyGrowthCard(ecoDrawer));
    const newsDrawer = document.getElementById("v02WaveBNewsHost");
    if (shouldRender(newsDrawer)) jobs.push(renderNewsLayeringCard(newsDrawer));
    const linDrawer = document.getElementById("v02WaveBLineageDeviceHost");
    if (shouldRender(linDrawer)) jobs.push(renderCarrierLineageAndDeviceCard(linDrawer));

    const ecoPhone = document.getElementById("v02WaveBPhoneEcologyHost");
    if (shouldRender(ecoPhone)) jobs.push(renderEcologyGrowthCard(ecoPhone));
    const newsPhone = document.getElementById("v02WaveBPhoneNewsHost");
    if (shouldRender(newsPhone)) jobs.push(renderNewsLayeringCard(newsPhone));
    const linPhone = document.getElementById("v02WaveBPhoneLineageDeviceHost");
    if (shouldRender(linPhone)) jobs.push(renderCarrierLineageAndDeviceCard(linPhone));

    return Promise.all(jobs);
  }

  const api = {
    VERSION: "0.2.3",
    ECO_ENDPOINT: ECO_ENDPOINT,
    WORLD_ENDPOINT: WORLD_ENDPOINT,
    RUNTIME_ENDPOINT: RUNTIME_ENDPOINT,
    CROSSMODAL_ENDPOINT: CROSSMODAL_ENDPOINT,
    renderEcologyGrowthCard: renderEcologyGrowthCard,
    renderNewsLayeringCard: renderNewsLayeringCard,
    renderCarrierLineageAndDeviceCard: renderCarrierLineageAndDeviceCard,
    renderLineageAndDeviceCard: renderCarrierLineageAndDeviceCard,
    invalidateCache: invalidateCache,
    refreshAll: refreshAll
  };

  if (global && typeof global === "object") {
    global.NyairoV02WaveB = api;
  }
  if (typeof module !== "undefined" && module.exports) {
    module.exports = api;
  }

  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    if (document.readyState === "loading") {
      document.addEventListener("DOMContentLoaded", function () {
        refreshAll();
      }, { once: true });
    } else {
      Promise.resolve().then(function () {
        refreshAll();
      });
    }
  }
})(typeof window !== "undefined" ? window : globalThis);
