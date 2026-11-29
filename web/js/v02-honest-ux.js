(function (global) {
  "use strict";

  const API_ENDPOINT = "/api/v07/v02-honest-ux";
  const STYLE_ID = "nyairo-v02-honest-ux-style";
  const CHATLESS_BODY_CLASS = "nyairo-chatless-review";

  const DOMAIN_LABELS = {
    local_ledger: "本地生活账本",
    living_traces: "屋里物件与痕迹",
    room_objects: "房间摆设与物件",
    works_projection: "作品与文档投影",
    workspace_md: "工作区笔记文档",
    common_ground: "共同约定与实践",
    memory_boundary: "记忆边界与遗忘",
    reading_bookmarks: "共读与书签记录",
    autonomy_rhythm: "生活节律与等待",
    unavailable: "暂未连接上游服务"
  };

  const EPISTEMIC_LABELS = {
    VERIFIED: "已按来源核实",
    CONFIRMED: "已确认结果",
    PARTIAL: "部分结果尚待核对",
    UNVERIFIED: "存在尚未核实的结果",
    UNKNOWN: "结果未知，保持诚实留白",
    UNAVAILABLE: "暂未连接，显示为未核实状态"
  };

  const MD_STATE_LABELS = {
    CURRENT: "版本一致",
    DIVERGED: "外部已改动，与当前记录不一致",
    MISSING: "外部文件暂缺",
    UNBOUND: "尚未绑定工作区文档"
  };

  const FORGET_STATUS_LABELS = {
    HOLD_PENDING_SCOPE_CLARIFICATION: "已先暂停读取与外发，等待确认忘掉范围（内容已屏蔽，不会超时自动恢复）",
    RETRACTED_ONLY: "已锁定所选范围继续屏蔽（范围外内容已恢复正常，彻底删除需本人确认）",
    WAITING_RETENTION: "已执行本地遗忘，等待外部留存期满",
    EXECUTED: "已完成对应范围遗忘",
    COMPLETE: "已完成对应范围遗忘",
    FORGET_COMPLETE: "已完成对应范围遗忘",
    CANCELLED: "已取消本次遗忘暂停",
    HOLD_CANCELLED: "已取消本次遗忘暂停",
    HOLD_CANCELLED_EXPLICIT: "已取消本次遗忘暂停，恢复正常引用",
    NO_CANDIDATE_NOT_EXECUTED: "当前对话没有匹配的共享记录，未执行暂停"
  };

  const FORGET_SCOPE_OPTIONS = [
    { value: "last_turn", label: "仅刚才这一句" },
    { value: "current_topic", label: "这一整段话题" },
    { value: "session_segment", label: "本次对话片段" },
    { value: "time_window", label: "最近 30 分钟内" },
    { value: "cancel_hold", label: "保留记录，解除暂停" }
  ];

  const COPRACTICE_MODE_LABELS = {
    light_relay: "轻量接力",
    co_presence: "安静共在",
    async_checkin: "异步打卡",
    pause_without_debt: "无负担暂歇",
    paused_no_debt: "无负担暂歇",
    quiet_checkin: "轻声照面",
    rescaled: "轻量共同节奏"
  };

  const TRACE_BUCKET_LABELS = {
    objects: "屋里物件",
    works: "作品与草稿",
    bookmarks: "阅读书签",
    waits: "等待与收尾"
  };

  let chatlessReviewActive = false;
  let cachedStateDoc = null;
  let mountedContainer = null;
  let stateReqSeq = 0;
  let stateAppliedSeq = 0;
  let stateInFlight = null;
  let stateFetchedAt = 0;
  const STATE_CACHE_TTL_MS = 8000;
  const STATE_UNAVAILABLE_TTL_MS = 2500;

  function resolveLivePanelHost() {
    if (mountedContainer && mountedContainer.isConnected) return mountedContainer;
    if (typeof document !== "undefined" && document.getElementById) {
      const byId = document.getElementById("v02HonestUXPhoneHost") || document.getElementById("v02HonestUXClassicHost");
      if (byId) {
        mountedContainer = byId;
        return byId;
      }
    }
    return mountedContainer;
  }

  function resolveHostFromChild(el) {
    if (el && typeof el.closest === "function") {
      const shell = el.closest(".v02-hux-shell");
      if (shell && shell.parentElement) return shell.parentElement;
    }
    return resolveLivePanelHost();
  }

  function findByAttrValue(root, attrName, targetVal) {
    if (!root || typeof root.querySelectorAll !== "function") return null;
    const nodes = root.querySelectorAll("[" + attrName + "]");
    for (let i = 0; i < nodes.length; i++) {
      if (nodes[i].getAttribute(attrName) === targetVal) return nodes[i];
    }
    return null;
  }

  function broadcastStateUpdate(doc) {
    if (typeof document !== "undefined" && typeof document.dispatchEvent === "function" && typeof CustomEvent === "function") {
      document.dispatchEvent(new CustomEvent("nyairo:v02-honest-ux-updated", { detail: { doc: doc, source: "hux-action" } }));
    }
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

  function getSubjectPronoun() {
    if (typeof global.subjectPronoun === "function") {
      const p = String(global.subjectPronoun() || "").trim();
      if (p) return p;
    }
    if (global.Ident && typeof global.Ident.pronoun === "string" && global.Ident.pronoun.trim()) {
      return global.Ident.pronoun.trim();
    }
    return "TA";
  }

  function formatWithSubject(template) {
    const who = getSubjectName();
    const pron = getSubjectPronoun();
    return String(template || "")
      .replace(/\{name\}/g, who)
      .replace(/\{p\}/g, pron);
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

  const REASON_LABELS = {
    FORBIDDEN_PARTNER_ACTION: "该操作仅限本人确认，伴侣侧无法直接执行",
    FORBIDDEN_FORGET_CASE_SCOPE: "该遗忘记录属于私人范围，伴侣侧无法操作",
    FORBIDDEN_COPRACTICE_SCOPE: "该共同安排尚未公开，伴侣侧无法直接确认",
    FORBIDDEN_PRIVATE_MEMORY: "该记忆属于私人范围，伴侣侧无法修改",
    FORBIDDEN_CSRF: "页面校验已过期，请刷新后重试",
    CSRF_TOKEN_MISSING: "页面校验已过期，请刷新后重试",
    CSRF_TOKEN_INVALID: "页面校验已过期，请刷新后重试",
    CSRF_EXPIRED: "页面校验已过期，请刷新后重试",
    INVALID_CSRF: "页面校验已过期，请刷新后重试",
    FORGET_NO_ELIGIBLE_CANDIDATES: "当前对话没有可暂停的共享记录，聊过几句后再点就可以暂停刚才那段。",
    OBSERVED_CONTENT_CHANGED_SINCE_REVIEW: "外部文件在确认后又发生了变化，请重新核对后再导入",
    REPRESENTATION_NOT_BOUND: "尚未绑定对应的工作区文档",
    UNVERIFIED_OWNER_RECEIPT: "尚未收到执行方的真实完成回执，暂不记为已完成",
    BAD_JSON: "提交内容格式有误，请稍后重试",
    MISSING_ACTION: "缺少操作指令",
    MISSING_REQUIRED_FIELDS: "缺少必要信息，请检查后再试",
    INVALID_FIELDS: "提交内容格式不符合要求",
    INVALID_SCALE_MODE: "当前选择的节奏模式不可用",
    INVALID_TARGET_DOMAIN: "当前选择的边界范围不可用",
    INVALID_SCOPE_CHOICE: "请选择有效的遗忘范围",
    INVALID_WINDOW_MINUTES: "时间窗口长度超出允许范围",
    INVALID_ARTIFACT_ID: "文档标识格式无效",
    INVALID_REPRESENTATION_STATE: "文档状态标识无效",
    HOLD_NOT_FOUND: "未找到对应的遗忘暂缓记录",
    FORGET_HOLD_REJECTED: "未能创建遗忘暂缓记录",
    OPERATION_KEY_CONFLICT: "请求标识冲突，请刷新后重试",
    HTTP_403: "当前操作没有执行权限",
    HTTP_409: "当前状态已变化或存在冲突，请刷新后重试",
    UPSTREAM_REJECTED: "上游状态服务未能处理该请求"
  };

  function notifyUser(msg, kind) {
    if (typeof global.showToast === "function") {
      global.showToast(msg, kind || "");
    }
  }

  function formatActionFailure(res, fallbackMsg) {
    const raw = (res && (res.reason_code || res.reason || res.error_code || res.error)) || "";
    const key = String(raw).trim();
    if (key) {
      const mapped = translateCode(REASON_LABELS, key, "");
      if (mapped) return mapped;
    }
    const statusNum = Number((res && (res.http_status || res.status_code)) || 0);
    if (statusNum === 403) return REASON_LABELS.HTTP_403;
    if (statusNum === 409) return REASON_LABELS.HTTP_409;
    const reasonText = res && typeof res.reason === "string" ? res.reason.trim() : "";
    if (reasonText && /[\u4e00-\u9fff]/.test(reasonText) && !/[A-Za-z_]{3,}/.test(reasonText)) {
      return reasonText;
    }
    return fallbackMsg;
  }

  function readCSRFToken() {
    if (typeof document === "undefined" || !document.querySelector) return "";
    const meta = document.querySelector('meta[name="nyairo-csrf"]');
    return meta ? String(meta.getAttribute("content") || "").trim() : "";
  }

  function translateCode(dict, rawCode, fallbackText) {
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

  function formatSyncTime(rawTs) {
    if (rawTs == null || rawTs === "") return "尚未同步";
    const s = String(rawTs).trim();
    if (!s) return "尚未同步";
    const dt = new Date(s);
    if (!isNaN(dt.getTime())) {
      const hh = String(dt.getHours()).padStart(2, "0");
      const mm = String(dt.getMinutes()).padStart(2, "0");
      const ss = String(dt.getSeconds()).padStart(2, "0");
      return hh + ":" + mm + ":" + ss;
    }
    const m = s.match(/T(\d{2}:\d{2}(?::\d{2})?)/);
    if (m) return m[1];
    if (/^\d{2}:\d{2}(?::\d{2})?/.test(s)) return s.slice(0, 8);
    return "最近已记录";
  }

  function extractHonestData(doc) {
    if (!doc || typeof doc !== "object") return {};
    if (doc.data && typeof doc.data === "object") return doc.data;
    if (doc.honest_ux && typeof doc.honest_ux === "object") return doc.honest_ux;
    return doc;
  }

  function isDocUnavailable(doc) {
    if (!doc || typeof doc !== "object") return true;
    if (doc.unavailable === true) return true;
    if (doc.ok === false) return true;
    if (String(doc.status || "").toLowerCase() === "unavailable") return true;
    if (doc.supported === false && doc.ok !== true) return true;
    return false;
  }

  function injectStyles() {
    if (typeof document === "undefined" || !document.head) return;
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement("style");
    style.id = STYLE_ID;
    style.textContent = [
      "body." + CHATLESS_BODY_CLASS + " #chat .mrow,",
      "body." + CHATLESS_BODY_CLASS + " .mrow,",
      "body." + CHATLESS_BODY_CLASS + " .chat-bubble,",
      "body." + CHATLESS_BODY_CLASS + " [data-role=\"chat-bubble\"] {",
      "  display: none !important;",
      "}",
      "body." + CHATLESS_BODY_CLASS + " .v02-hux-chatless-note {",
      "  display: block;",
      "}",
      ".v02-hux-shell {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 10px;",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-hux-strip {",
      "  display: flex;",
      "  align-items: center;",
      "  justify-content: space-between;",
      "  gap: 8px;",
      "  flex-wrap: wrap;",
      "  padding: 9px 12px;",
      "  border-radius: 10px;",
      "  background: var(--row-bg, rgba(255,255,255,0.03));",
      "  border: 1px solid var(--line, rgba(255,255,255,0.1));",
      "  font-size: 12px;",
      "}",
      ".v02-hux-strip-meta {",
      "  display: flex;",
      "  align-items: center;",
      "  gap: 8px;",
      "  flex-wrap: wrap;",
      "}",
      ".v02-hux-pill {",
      "  display: inline-flex;",
      "  align-items: center;",
      "  gap: 5px;",
      "  padding: 2px 9px;",
      "  border-radius: 999px;",
      "  font-size: 11.5px;",
      "  background: var(--seg-bg, rgba(255,255,255,0.06));",
      "  color: var(--fg-2, #b8c0d0);",
      "  border: 1px solid var(--line, rgba(255,255,255,0.1));",
      "}",
      ".v02-hux-pill.warn {",
      "  background: var(--warm-soft, rgba(212,166,112,0.14));",
      "  border-color: var(--warm, #d4a670);",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-hux-card {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 8px;",
      "  padding: 11px 13px;",
      "  border-radius: 12px;",
      "  background: var(--card, #181a20);",
      "  border: 1px solid var(--line, rgba(255,255,255,0.1));",
      "}",
      ".v02-hux-card-head {",
      "  display: flex;",
      "  align-items: center;",
      "  justify-content: space-between;",
      "  gap: 8px;",
      "  flex-wrap: wrap;",
      "}",
      ".v02-hux-card-title {",
      "  margin: 0;",
      "  font-size: 13px;",
      "  font-weight: 600;",
      "  color: var(--fg, #e6e8ee);",
      "}",
      ".v02-hux-sub {",
      "  font-size: 12px;",
      "  line-height: 1.5;",
      "  color: var(--muted, #96a0b3);",
      "}",
      ".v02-hux-list {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 6px;",
      "}",
      ".v02-hux-row {",
      "  display: flex;",
      "  align-items: center;",
      "  justify-content: space-between;",
      "  gap: 8px;",
      "  flex-wrap: wrap;",
      "  padding: 8px 10px;",
      "  border-radius: 9px;",
      "  background: var(--row-bg, rgba(255,255,255,0.03));",
      "  border: 1px solid var(--line, rgba(255,255,255,0.08));",
      "}",
      ".v02-hux-row-main {",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 2px;",
      "  min-width: 0;",
      "  flex: 1;",
      "}",
      ".v02-hux-btn {",
      "  appearance: none;",
      "  cursor: pointer;",
      "  font: inherit;",
      "  font-size: 12px;",
      "  padding: 5px 11px;",
      "  border-radius: 8px;",
      "  background: var(--seg-bg, rgba(255,255,255,0.06));",
      "  color: var(--fg, #e6e8ee);",
      "  border: 1px solid var(--line-2, rgba(255,255,255,0.16));",
      "  transition: background-color .16s ease, border-color .16s ease, color .16s ease;",
      "}",
      ".v02-hux-btn:hover {",
      "  background: var(--row-hover, rgba(255,255,255,0.1));",
      "}",
      ".v02-hux-btn.pri {",
      "  background: var(--accent-soft, rgba(125,166,219,0.16));",
      "  border-color: var(--accent-line, rgba(125,166,219,0.45));",
      "}",
      ".v02-hux-select {",
      "  font: inherit;",
      "  font-size: 12px;",
      "  padding: 5px 9px;",
      "  border-radius: 8px;",
      "  background: var(--row-bg, rgba(255,255,255,0.04));",
      "  color: var(--fg, #e6e8ee);",
      "  border: 1px solid var(--line-2, rgba(255,255,255,0.16));",
      "}",
      ".v02-hux-input {",
      "  font: inherit;",
      "  font-size: 12px;",
      "  padding: 5px 9px;",
      "  border-radius: 8px;",
      "  background: var(--row-bg, rgba(255,255,255,0.04));",
      "  color: var(--fg, #e6e8ee);",
      "  border: 1px solid var(--line-2, rgba(255,255,255,0.16));",
      "  min-width: 120px;",
      "  flex: 1;",
      "}",
      ".v02-hux-inline-form {",
      "  display: flex;",
      "  align-items: center;",
      "  gap: 6px;",
      "  flex-wrap: wrap;",
      "  margin-top: 6px;",
      "}",
      ".v02-hux-pill-row {",
      "  display: flex;",
      "  align-items: center;",
      "  gap: 6px;",
      "  flex-wrap: wrap;",
      "}",
      ".v02-hux-dim-bar {",
      "  width: 84px;",
      "  height: 6px;",
      "  border-radius: 999px;",
      "  background: var(--line, rgba(255,255,255,0.12));",
      "  overflow: hidden;",
      "  flex-shrink: 0;",
      "}",
      ".v02-hux-dim-fill {",
      "  height: 100%;",
      "  border-radius: 999px;",
      "  background: var(--accent, #7da6db);",
      "}",
      ".v02-hux-trace-grid {",
      "  display: grid;",
      "  grid-template-columns: repeat(2, minmax(0, 1fr));",
      "  gap: 7px;",
      "}",
      "@media (max-width: 680px) {",
      "  .v02-hux-trace-grid { grid-template-columns: 1fr; }",
      "}"
    ].join("\n");
    document.head.appendChild(style);
  }

  async function fetchState(force) {
    const forceNow = force === true || (force && typeof force === "object" && force.force === true);
    if (!forceNow && cachedStateDoc && stateFetchedAt > 0) {
      const ttl = isDocUnavailable(cachedStateDoc) ? STATE_UNAVAILABLE_TTL_MS : STATE_CACHE_TTL_MS;
      if ((Date.now() - stateFetchedAt) < ttl) {
        return cachedStateDoc;
      }
    }
    if (!forceNow && stateInFlight) {
      return stateInFlight;
    }
    const reqSeq = ++stateReqSeq;
    function commitDoc(nextDoc) {
      if (reqSeq >= stateAppliedSeq) {
        stateAppliedSeq = reqSeq;
        cachedStateDoc = nextDoc;
        stateFetchedAt = Date.now();
      }
      return cachedStateDoc || nextDoc;
    }
    const task = (async function () {
      if (typeof global.fetch === "function") {
        try {
          const resp = await global.fetch(API_ENDPOINT, { headers: { Accept: "application/json" } });
          const doc = await resp.json().catch(function () { return null; });
          if (doc && typeof doc === "object") {
            if (!resp.ok && doc.ok !== false) doc.ok = false;
            return commitDoc(doc);
          }
          return commitDoc({
            ok: false,
            unavailable: resp.status >= 500,
            status: resp.status >= 500 ? "unavailable" : "rejected",
            reason_code: "HTTP_" + String(resp.status || 0),
            reason: "状态读取未完成"
          });
        } catch (err) {
          return commitDoc({ ok: false, unavailable: true, status: "unavailable", reason: "暂未连接到上游状态服务" });
        }
      }
      if (typeof global.jget === "function") {
        try {
          const doc = await global.jget(API_ENDPOINT, 6000);
          return commitDoc(doc || { ok: false, unavailable: true, status: "unavailable" });
        } catch (err) {
          return commitDoc({ ok: false, unavailable: true, status: "unavailable", reason: "暂未连接到上游状态服务" });
        }
      }
      return commitDoc({ ok: false, unavailable: true, status: "unavailable" });
    })();
    stateInFlight = task;
    try {
      return await task;
    } finally {
      if (stateInFlight === task) stateInFlight = null;
    }
  }

  async function postEndpointAction(endpoint, payload) {
    stateFetchedAt = 0;
    stateInFlight = null;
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
          reason: resp.status ? ("服务返回异常状态 " + String(resp.status)) : "响应格式异常"
        };
      } catch (err) {
        return { ok: false, unavailable: true, reason: "暂未连接到上游状态服务" };
      }
    }
    if (typeof global.jpost === "function") {
      try {
        return await global.jpost(endpoint, body);
      } catch (err) {
        if (err && err.payload && typeof err.payload === "object") {
          const p = Object.assign({}, err.payload);
          if (p.ok !== false) p.ok = false;
          if (!p.http_status && err.http_status) p.http_status = err.http_status;
          return p;
        }
        return {
          ok: false,
          http_status: (err && err.http_status) || 0,
          reason_code: (err && err.reason_code) || "",
          reason: (err && err.message) || "请求未完成"
        };
      }
    }
    return { ok: false, unavailable: true, reason: "当前环境不支持发送请求" };
  }

  async function postAction(payload) {
    return postEndpointAction(API_ENDPOINT, payload);
  }

  function applyChatlessClasses(active) {
    if (typeof document === "undefined") return;
    if (document.body && document.body.classList) {
      document.body.classList.toggle(CHATLESS_BODY_CLASS, active);
    }
    const talkPage = document.getElementById("page-talk");
    if (talkPage && talkPage.classList) {
      talkPage.classList.toggle(CHATLESS_BODY_CLASS, active);
    }
    const chatBox = document.getElementById("chat");
    if (chatBox && chatBox.classList) {
      chatBox.classList.toggle(CHATLESS_BODY_CLASS, active);
    }
  }

  function toggleChatlessReviewMode(forceState) {
    if (typeof forceState === "boolean") {
      chatlessReviewActive = forceState;
    } else {
      chatlessReviewActive = !chatlessReviewActive;
    }
    injectStyles();
    applyChatlessClasses(chatlessReviewActive);
    if (mountedContainer) {
      renderHonestUXPanel(mountedContainer, cachedStateDoc);
    }
    if (typeof document !== "undefined" && typeof document.dispatchEvent === "function" && typeof CustomEvent === "function") {
      document.dispatchEvent(new CustomEvent("nyairo:v02-chatless-mode-changed", { detail: { active: chatlessReviewActive } }));
    }
    return chatlessReviewActive;
  }

  function isChatlessReviewMode() {
    return chatlessReviewActive;
  }

  function buildProvenanceSummary(stateDoc) {
    const unavailable = isDocUnavailable(stateDoc);
    const offline = !stateDoc || typeof stateDoc !== "object" || stateDoc.unavailable === true || String(stateDoc.status || "").toLowerCase() === "unavailable";
    const data = extractHonestData(stateDoc);
    const prov = (data && data.provenance && typeof data.provenance === "object") ? data.provenance : {};
    const rawDomain = prov.source_domain || data.source_domain || (unavailable ? "unavailable" : "living_traces");
    const domainLabel = unavailable
      ? (offline ? DOMAIN_LABELS.unavailable : "状态读取异常")
      : translateCode(DOMAIN_LABELS, rawDomain, "本地生活状态");
    const syncRaw = prov.last_synced_at || data.last_synced_at || stateDoc.last_synced_at || data.observed_at || prov.observed_at || stateDoc.observed_at;
    const syncLabel = unavailable ? (offline ? "未连接" : "未完成读取") : formatSyncTime(syncRaw);

    const rawEpistemic = prov.epistemic_status || data.epistemic_status || stateDoc.epistemic_status || (unavailable ? "UNAVAILABLE" : "VERIFIED");
    const unverifiedCount = Number(prov.unverified_count || data.unverified_count || 0) || 0;
    const hasUnknown = unavailable || Boolean(prov.has_unknown || data.has_unknown) || unverifiedCount > 0 || String(rawEpistemic).toUpperCase() === "UNKNOWN" || String(rawEpistemic).toUpperCase() === "UNVERIFIED";
    const epistemicLabel = unavailable
      ? (offline ? EPISTEMIC_LABELS.UNAVAILABLE : "状态读取未完成，暂无法核实")
      : (hasUnknown ? translateCode(EPISTEMIC_LABELS, rawEpistemic, "存在尚未核实的结果") : translateCode(EPISTEMIC_LABELS, rawEpistemic, "已按来源核实"));

    return {
      unavailable: unavailable,
      domainLabel: domainLabel,
      syncLabel: syncLabel,
      hasUnknown: hasUnknown,
      unverifiedCount: unverifiedCount,
      epistemicLabel: epistemicLabel
    };
  }

  function renderProvenanceStrip(container, stateDoc) {
    if (!container) return;
    injectStyles();
    const info = buildProvenanceSummary(stateDoc);
    const countSuffix = info.unverifiedCount > 0 ? ("（" + info.unverifiedCount + " 项待核实）") : "";
    container.innerHTML =
      '<div class="v02-hux-strip" data-hux-part="provenance-strip">' +
        '<div class="v02-hux-strip-meta">' +
          '<span class="v02-hux-pill">来源：' + safeEsc(info.domainLabel) + '</span>' +
          '<span class="v02-hux-pill">最后同步：' + safeEsc(info.syncLabel) + '</span>' +
          '<span class="v02-hux-pill' + (info.hasUnknown ? " warn" : "") + '">' +
            safeEsc(info.epistemicLabel + countSuffix) +
          '</span>' +
        '</div>' +
        '<button type="button" class="v02-hux-btn' + (chatlessReviewActive ? " pri" : "") + '" data-hux-action="toggle-chatless" aria-pressed="' + (chatlessReviewActive ? "true" : "false") + '">' +
          (chatlessReviewActive ? "恢复显示聊天记录" : "隐去聊天，只看生活痕迹") +
        '</button>' +
      '</div>';
    const btn = container.querySelector('[data-hux-action="toggle-chatless"]');
    if (btn) {
      btn.addEventListener("click", function () {
        toggleChatlessReviewMode();
      });
    }
  }

  function renderChatlessTraceOverview(container, stateDoc) {
    if (!container) return;
    const data = extractHonestData(stateDoc);
    const traces = (data && data.chatless_traces && typeof data.chatless_traces === "object")
      ? data.chatless_traces
      : ((data && data.chatless_life_review && typeof data.chatless_life_review === "object") ? data.chatless_life_review : {});
    const who = getSubjectName();
    const unavailable = isDocUnavailable(stateDoc);

    const buckets = [
      { key: "objects", items: Array.isArray(traces.objects) ? traces.objects : (Array.isArray(traces.room_layout_traces) ? traces.room_layout_traces : []) },
      { key: "works", items: Array.isArray(traces.works) ? traces.works : (Array.isArray(traces.works_and_versions) ? traces.works_and_versions : []) },
      { key: "bookmarks", items: Array.isArray(traces.bookmarks) ? traces.bookmarks : (Array.isArray(traces.reading_bookmarks) ? traces.reading_bookmarks : []) },
      { key: "waits", items: Array.isArray(traces.waits) ? traces.waits : (Array.isArray(traces.closed_and_waiting_items) ? traces.closed_and_waiting_items : []) }
    ];

    const cellsHtml = buckets.map(function (b) {
      const label = TRACE_BUCKET_LABELS[b.key];
      const summary = b.items.length > 0
        ? b.items.slice(0, 3).map(function (it) {
            if (typeof it === "string") return safeEsc(it);
            return safeEsc((it && (it.title_cn || it.label_cn || it.summary_cn || it.title)) || "一条实在痕迹");
          }).join(" · ")
        : (unavailable ? "暂未读取到该类记录" : "暂无新增痕迹");
      return '<div class="v02-hux-row">' +
        '<div class="v02-hux-row-main">' +
          '<strong>' + safeEsc(label) + '（' + b.items.length + '）</strong>' +
          '<span class="v02-hux-sub">' + summary + '</span>' +
        '</div>' +
      '</div>';
    }).join("");

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="chatless-review-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">' + safeEsc(formatWithSubject("不看对话，只看 {name} 留下的生活痕迹")) + '</h4>' +
          '<span class="v02-hux-pill">' + (chatlessReviewActive ? "聊天泡泡已隐去（仅隐藏视图，未删记录）" : "当前正常显示聊天") + '</span>' +
        '</div>' +
        '<div class="v02-hux-sub">只保留物件、作品、书签与等待收尾四类实在轨迹，用来核对生活本身是否在继续。</div>' +
        '<div class="v02-hux-trace-grid">' + cellsHtml + '</div>' +
        '<div class="v02-hux-sub">提示：' + safeEsc(who) + ' 的私人抽屉与未共享草稿仍保持留白，不在此展示。</div>' +
      '</div>';
  }

  function renderMarkdownConflictCard(container, stateDoc) {
    if (!container) return;
    injectStyles();
    const data = extractHonestData(stateDoc);
    const who = getSubjectName();
    const unavailable = isDocUnavailable(stateDoc);
    const items = Array.isArray(data.md_conflicts)
      ? data.md_conflicts
      : (Array.isArray(data.representations) ? data.representations : []);

    let bodyHtml = "";
    if (unavailable) {
      bodyHtml = '<div class="v02-hux-sub">当前未连接上游，无法核对工作区文档与投影是否一致。</div>';
    } else if (items.length === 0) {
      bodyHtml = '<div class="v02-hux-sub">当前没有检测到工作区文档的外部改动冲突。</div>';
    } else {
      bodyHtml = '<div class="v02-hux-list">' + items.map(function (item, idx) {
        const artID = String((item && (item.artifact_id || item.doc_id || item.id)) || ("doc_" + (idx + 1)));
        const docLabel = String((item && (item.doc_label || item.title_cn || item.title)) || "工作区文档");
        const stateCode = String((item && (item.state || item.representation_state)) || "DIVERGED").toUpperCase();
        const stateLabel = translateCode(MD_STATE_LABELS, stateCode, "外部版本与记录存在差异");
        const obsHash = String((item && (item.observed_head_hash || item.head_hash)) || "");
        const seen = Boolean(item && item.divergence_seen);
        const isDiverged = stateCode === "DIVERGED" || stateCode === "MISSING";

        return '<div class="v02-hux-row" data-hux-artifact="' + safeEsc(artID) + '">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(docLabel) + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(stateLabel) + ' · 外部编辑只记为外部观察，不会算作 ' + safeEsc(who) + ' 自己的提交。</span>' +
          '</div>' +
          (isDiverged
            ? '<button type="button" class="v02-hux-btn' + (seen ? "" : " pri") + '" data-hux-mark-seen="' + safeEsc(artID) + '" data-hux-hash="' + safeEsc(obsHash) + '" data-hux-state="' + safeEsc(stateCode) + '"' + (seen ? " disabled" : "") + '>' +
                (seen ? "已标记知悉" : "已知悉外部改动") +
              '</button>'
            : '<span class="v02-hux-pill">无需处理</span>') +
        '</div>';
      }).join("") + '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="md-conflict-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">文档外部改动核对</h4>' +
          '<span class="v02-hux-pill">不自动覆盖合并</span>' +
        '</div>' +
        bodyHtml +
      '</div>';

    container.querySelectorAll("[data-hux-mark-seen]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const artID = btn.getAttribute("data-hux-artifact") || btn.getAttribute("data-hux-mark-seen");
        const obsHash = btn.getAttribute("data-hux-hash") || "";
        const repState = btn.getAttribute("data-hux-state") || "DIVERGED";
        const payload = {
          action: "mark_representation_divergence_seen",
          artifact_id: artID,
          representation_state: repState
        };
        if (obsHash) payload.observed_head_hash = obsHash;
        const res = await postAction(payload);
        if (res && res.ok) {
          notifyUser("已记录知悉外部改动", "ok");
          btn.disabled = true;
          btn.textContent = "已标记知悉";
          btn.classList.remove("pri");
          const fresh = await fetchState();
          broadcastStateUpdate(fresh);
        } else {
          notifyUser(formatActionFailure(res, "未能记录知悉状态"));
        }
      });
    });
  }

  function renderForgetScopeSelector(container, stateDoc) {
    if (!container) return;
    injectStyles();
    const data = extractHonestData(stateDoc);
    const unavailable = isDocUnavailable(stateDoc);
    const cases = Array.isArray(data.forget_cases)
      ? data.forget_cases
      : (Array.isArray(data.pending_forget_holds) ? data.pending_forget_holds : []);

    const optionsHtml = FORGET_SCOPE_OPTIONS.map(function (opt) {
      return '<option value="' + safeEsc(opt.value) + '">' + safeEsc(opt.label) + '</option>';
    }).join("");

    let casesHtml = "";
    if (cases.length > 0) {
      casesHtml = '<div class="v02-hux-list">' + cases.map(function (fc, idx) {
        const cid = String((fc && (fc.case_id || fc.id)) || ("hold_" + (idx + 1)));
        const stCode = String((fc && (fc.status || fc.state)) || "HOLD_PENDING_SCOPE_CLARIFICATION").toUpperCase();
        const stLabel = translateCode(FORGET_STATUS_LABELS, stCode, "等待确认范围（已屏蔽原文）");
        const isPending = stCode === "HOLD_PENDING_SCOPE_CLARIFICATION";

        return '<div class="v02-hux-row" data-hux-forget-case="' + safeEsc(cid) + '">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + (isPending ? '待确认遗忘请求（已屏蔽原文）' : '已处理的遗忘范围记录（已屏蔽原文）') + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(stLabel) + '</span>' +
          '</div>' +
          (isPending
            ? '<div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap">' +
                '<select class="v02-hux-select" data-hux-scope-select="' + safeEsc(cid) + '" aria-label="选择要忘掉的范围">' + optionsHtml + '</select>' +
                '<button type="button" class="v02-hux-btn pri" data-hux-clarify-case="' + safeEsc(cid) + '">确认范围</button>' +
              '</div>'
            : '') +
        '</div>';
      }).join("") + '</div>';
    } else {
      casesHtml = '<div class="v02-hux-sub">' +
        (unavailable ? "暂未连接记忆边界模块，稍后可重试。" : "当前没有待澄清的遗忘请求；如果你刚说过“忘掉刚才那段”，可先点击下方按钮暂停引用。") +
      '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="forget-scope-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">“忘掉刚才那段”范围澄清</h4>' +
          '<button type="button" class="v02-hux-btn" data-hux-action="request-forget-hold">先暂停刚才那段</button>' +
        '</div>' +
        '<div class="v02-hux-sub">为保护隐私，这里绝不复述或回显具体对话原句；模糊请求会先立即阻断读取与外发，且不会超时自动恢复。</div>' +
        casesHtml +
      '</div>';

    const holdBtn = container.querySelector('[data-hux-action="request-forget-hold"]');
    if (holdBtn) {
      holdBtn.addEventListener("click", async function () {
        const res = await postAction({
          action: "request_forget_scope_hold",
          scope_hint: "recent_turn"
        });
        if (res && res.ok) {
          notifyUser("已先暂停相关内容的读取与外发", "ok");
          const fresh = await fetchState();
          broadcastStateUpdate(fresh);
          const host = resolveHostFromChild(container);
          if (host) renderHonestUXPanel(host, fresh);
        } else {
          notifyUser(formatActionFailure(res, "未能发起暂停请求"));
        }
      });
    }

    container.querySelectorAll("[data-hux-clarify-case]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const cid = btn.getAttribute("data-hux-clarify-case");
        const sel = findByAttrValue(container, "data-hux-scope-select", cid);
        const choice = sel ? sel.value : "last_turn";
        const body = {
          action: "clarify_forget_scope",
          case_id: cid,
          scope_choice: choice
        };
        if (choice === "time_window") {
          body.window_minutes = 30;
        }
        const res = await postAction(body);
        if (res && res.ok) {
          notifyUser("已提交忘掉范围选择", "ok");
          const fresh = await fetchState();
          broadcastStateUpdate(fresh);
          const host = resolveHostFromChild(container);
          if (host) renderHonestUXPanel(host, fresh);
        } else {
          notifyUser(formatActionFailure(res, "范围确认未完成"));
        }
      });
    });
  }

  function renderRescaledCopracticeCard(container, stateDoc) {
    if (!container) return;
    injectStyles();
    const data = extractHonestData(stateDoc);
    const unavailable = isDocUnavailable(stateDoc);
    const items = Array.isArray(data.rescaled_copractices)
      ? data.rescaled_copractices
      : (Array.isArray(data.copractices) ? data.copractices : []);

    let bodyHtml = "";
    if (unavailable) {
      bodyHtml = '<div class="v02-hux-sub">暂未连接共同实践状态，稍后会自动同步。</div>';
    } else if (items.length === 0) {
      bodyHtml = '<div class="v02-hux-sub">当前共同节奏保持在平时步调，没有需要缩减为轻量接力的安排。</div>';
    } else {
      bodyHtml = '<div class="v02-hux-list">' + items.map(function (it, idx) {
        const pid = String((it && (it.practice_id || it.copractice_id || it.id)) || ("practice_" + (idx + 1)));
        const title = String((it && (it.title_cn || it.label_cn || it.title)) || "轻量共同安排");
        const modeRaw = String((it && (it.scale_mode || it.mode)) || "light_relay").toLowerCase();
        const modeNorm = modeRaw === "paused_no_debt" ? "pause_without_debt" : modeRaw;
        const modeLabel = translateCode(COPRACTICE_MODE_LABELS, modeNorm, "轻量接力");
        const confirmed = Boolean(it && it.partner_confirmed);
        const rawStatus = String((it && (it.status || it.state)) || "").toUpperCase();
        const isPartnerProposal = Boolean(
          it && (
            it.pending_subject_decision === true ||
            it.awaiting_subject === true ||
            rawStatus === "PARTNER_PROPOSED" ||
            rawStatus === "PROPOSED_BY_PARTNER" ||
            (String(it.proposed_by || it.actor_side || "").toLowerCase() === "partner" && rawStatus !== "ACTIVE" && rawStatus !== "CONFIRMED" && rawStatus !== "ADOPTED")
          )
        );
        const isPause = modeNorm === "pause_without_debt";
        const subDesc = isPartnerProposal
          ? "已温和提议，等 " + safeEsc(getSubjectName()) + " 决定，零压力不催促。"
          : (isPause
            ? "当前处于无负担暂歇（每周 0 次、零参与要求），不扣关系分，也不累计亏欠。"
            : "已降为轻量共同节奏，不扣关系分，也不累计亏欠。");
        const btnText = confirmed
          ? (isPause ? "已确认暂歇状态" : "已确认当前节奏")
          : (isPause ? "确认无负担暂歇" : "确认轻量共同节奏");

        return '<div class="v02-hux-row" data-hux-practice="' + safeEsc(pid) + '">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '（' + safeEsc(modeLabel) + '）</strong>' +
            '<span class="v02-hux-sub">' + subDesc + '</span>' +
          '</div>' +
          (isPartnerProposal
            ? '<span class="v02-hux-pill">已温和提议，等 ' + safeEsc(getSubjectName()) + ' 决定</span>'
            : '<button type="button" class="v02-hux-btn' + (confirmed ? "" : " pri") + '" data-hux-confirm-practice="' + safeEsc(pid) + '" data-hux-scale-mode="' + safeEsc(modeNorm) + '"' + (confirmed ? " disabled" : "") + '>' +
                btnText +
              '</button>') +
        '</div>';
      }).join("") + '</div>';
    }

    const proposeFormHtml =
      '<div class="v02-hux-row" style="flex-direction:column;align-items:stretch;gap:6px;margin-top:4px" data-hux-part="propose-copractice-box">' +
        '<div class="v02-hux-sub"><strong>主动提议把共同习惯改轻 / 无压力暂停</strong>（只提建议，最终由 ' + safeEsc(getSubjectName()) + ' 一起商量决定）</div>' +
        '<div class="v02-hux-inline-form">' +
          '<input type="text" class="v02-hux-input" data-hux-prop-title maxlength="80" placeholder="共同习惯或约定名称（如：每晚散步 / 周末共读）">' +
          '<select class="v02-hux-select" data-hux-prop-mode aria-label="提议节奏模式">' +
            '<option value="light_relay">轻接力</option>' +
            '<option value="pause_without_debt">无欠账暂停</option>' +
            '<option value="async_checkin">错峰留言</option>' +
            '<option value="quiet_checkin">安静互看</option>' +
          '</select>' +
          '<input type="text" class="v02-hux-input" data-hux-prop-note maxlength="160" placeholder="顺嘴说一句缘由（选填，不给压力）">' +
          '<button type="button" class="v02-hux-btn pri" data-hux-propose-copractice="1">温和提议</button>' +
        '</div>' +
        '<div class="v02-hux-sub" data-hux-prop-status style="display:none"></div>' +
      '</div>';

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="rescaled-copractice-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">轻量共在与共同节奏</h4>' +
          '<span class="v02-hux-pill">零亏欠感</span>' +
        '</div>' +
        bodyHtml +
        proposeFormHtml +
      '</div>';

    const proposeBtn = container.querySelector("[data-hux-propose-copractice]");
    if (proposeBtn) {
      proposeBtn.addEventListener("click", async function () {
        const titleInp = container.querySelector("[data-hux-prop-title]");
        const modeSel = container.querySelector("[data-hux-prop-mode]");
        const noteInp = container.querySelector("[data-hux-prop-note]");
        const statusEl = container.querySelector("[data-hux-prop-status]");
        const titleVal = titleInp ? String(titleInp.value || "").trim() : "";
        const modeVal = modeSel ? String(modeSel.value || "light_relay").trim() : "light_relay";
        const noteVal = noteInp ? String(noteInp.value || "").trim() : "";
        if (!titleVal) {
          notifyUser("请先写下想调整的共同习惯名称");
          return;
        }
        proposeBtn.disabled = true;
        const payload = {
          action: "propose_rescaled_copractice",
          title: titleVal,
          scale_mode: modeVal
        };
        if (noteVal) payload.note_cn = noteVal;
        const res = await postAction(payload);
        proposeBtn.disabled = false;
        if (res && res.ok) {
          const okMsg = "已温和提议，等 " + getSubjectName() + " 决定";
          notifyUser(okMsg, "ok");
          if (titleInp) titleInp.value = "";
          if (noteInp) noteInp.value = "";
          if (statusEl) {
            statusEl.style.display = "block";
            statusEl.textContent = okMsg;
          }
          const fresh = await fetchState();
          broadcastStateUpdate(fresh);
          const host = resolveHostFromChild(container);
          if (host) renderHonestUXPanel(host, fresh);
        } else {
          notifyUser(formatActionFailure(res, "提议共同节奏未完成"));
        }
      });
    }

    container.querySelectorAll("[data-hux-confirm-practice]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const pid = btn.getAttribute("data-hux-confirm-practice");
        const rawMode = String(btn.getAttribute("data-hux-scale-mode") || "light_relay").trim().toLowerCase();
        const mode = rawMode === "paused_no_debt" ? "pause_without_debt" : rawMode;
        const isPause = mode === "pause_without_debt";
        const res = await postAction({
          action: "confirm_rescaled_copractice",
          practice_id: pid,
          scale_mode: Object.prototype.hasOwnProperty.call(COPRACTICE_MODE_LABELS, mode) ? mode : "light_relay",
          confirmed: true
        });
        if (res && res.ok) {
          notifyUser(isPause ? "已确认无负担暂歇" : "已确认轻量共同节奏", "ok");
          btn.disabled = true;
          btn.textContent = isPause ? "已确认暂歇状态" : "已确认当前节奏";
          btn.classList.remove("pri");
          const fresh = await fetchState();
          broadcastStateUpdate(fresh);
        } else {
          notifyUser(formatActionFailure(res, "未能确认共同节奏"));
        }
      });
    });
  }

  const SCRAP_OUTCOME_LABELS = {
    unfinished: "未完稿回收",
    abandoned: "搁置作回收",
    failed: "试作未成回收",
    discarded: "舍弃稿回收"
  };

  function renderCraftAndToolsCard(container, stateDoc) {
    if (!container) return;
    injectStyles();
    const data = extractHonestData(stateDoc);
    const unavailable = isDocUnavailable(stateDoc);
    const who = getSubjectName();
    const scraps = Array.isArray(data.scraps) ? data.scraps : [];
    const tools = Array.isArray(data.personal_tools) ? data.personal_tools : [];

    let bodyHtml = "";
    if (unavailable) {
      bodyHtml = '<div class="v02-hux-sub">当前未连接上游，暂无法读取公开的残片回收夹与简化小工具。</div>';
    } else if (scraps.length === 0 && tools.length === 0) {
      bodyHtml = '<div class="v02-hux-sub">眼下还没有公开的失败残片或自用小工具（未公开的私人草稿与工具仍保留在 ' + safeEsc(who) + ' 的私人抽屉里）。</div>';
    } else {
      const rows = [];
      scraps.slice(0, 4).forEach(function (sc, idx) {
        if (!sc || typeof sc !== "object") return;
        const title = String(sc.fragment_title || sc.title_cn || sc.title || ("可复用残片 #" + (idx + 1)));
        const outcomeRaw = String(sc.source_outcome || "").toLowerCase();
        const outcomeLabel = SCRAP_OUTCOME_LABELS[outcomeRaw] || "试作残片";
        const tags = Array.isArray(sc.applicability_tags) ? sc.applicability_tags.filter(Boolean).slice(0, 3) : [];
        const subParts = [outcomeLabel];
        if (tags.length) subParts.push("适用：" + tags.join(" / "));
        rows.push(
          '<div class="v02-hux-row">' +
            '<div class="v02-hux-row-main">' +
              '<strong>残片 · ' + safeEsc(title) + '</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(subParts.join(" · ")) + '</span>' +
            '</div>' +
            '<span class="v02-hux-pill">回收夹</span>' +
          '</div>'
        );
      });
      tools.slice(0, 4).forEach(function (pt, idx) {
        if (!pt || typeof pt !== "object") return;
        const title = String(pt.title_cn || pt.title || ("顺手小工具 #" + (idx + 1)));
        const opts = Array.isArray(pt.active_options)
          ? pt.active_options
          : (Array.isArray(pt.options) ? pt.options.filter(function (o) { return o && o.pruned !== true; }) : []);
        const pruned = Array.isArray(pt.pruned_options)
          ? pt.pruned_options.length
          : (Array.isArray(pt.options) ? pt.options.filter(function (o) { return o && o.pruned === true; }).length : Number(pt.simplification_count || 0));
        const meta = pruned > 0
          ? ("已精简 " + pruned + " 项冗余开关，保留 " + opts.length + " 项顺手用法")
          : ("当前保留 " + opts.length + " 项顺手用法");
        rows.push(
          '<div class="v02-hux-row">' +
            '<div class="v02-hux-row-main">' +
              '<strong>小工具 · ' + safeEsc(title) + '</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(meta) + '</span>' +
            '</div>' +
            '<span class="v02-hux-pill">自用精简</span>' +
          '</div>'
        );
      });
      bodyHtml = '<div class="v02-hux-list">' + rows.join("") + '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="scraps-tools-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">失败残片回收夹 & 顺手小工具</h4>' +
          '<span class="v02-hux-pill">残片 ' + scraps.length + ' · 工具 ' + tools.length + '</span>' +
        '</div>' +
        bodyHtml +
      '</div>';
  }

  function renderPeriodsSnapshotCard(container, stateDoc) {
    if (!container) return;
    injectStyles();
    const data = extractHonestData(stateDoc);
    const unavailable = isDocUnavailable(stateDoc);
    const who = getSubjectName();
    const periods = Array.isArray(data.periods) ? data.periods : [];

    let bodyHtml = "";
    if (unavailable) {
      bodyHtml = '<div class="v02-hux-sub">当前未连接上游，暂无法读取公开的阶段生活小结。</div>';
    } else if (periods.length === 0) {
      bodyHtml = '<div class="v02-hux-sub">眼下还没有公开的阶段小结，等日子走长一些、由 ' + safeEsc(who) + ' 整理并愿意分享后会出现在这里。</div>';
    } else {
      bodyHtml = '<div class="v02-hux-list">' + periods.slice(0, 4).map(function (pd, idx) {
        if (!pd || typeof pd !== "object") return "";
        const pid = String(pd.period_id || pd.period_label || ("阶段 " + (idx + 1)));
        const title = String(pd.title_cn || pd.title || pd.period_label || pid);
        const summary = String(pd.summary_cn || pd.summary || pd.narrative_cn || "");
        const epCount = Number(pd.episode_count || (Array.isArray(pd.episodes) ? pd.episodes.length : 0)) || 0;
        const sub = summary || (epCount > 0 ? ("汇整了 " + epCount + " 段该时期的真实经过") : "公开阶段回望快照");
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(title) + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(sub) + '</span>' +
          '</div>' +
          '<span class="v02-hux-pill">' + safeEsc(pid) + '</span>' +
        '</div>';
      }).join("") + '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="periods-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">阶段生活小结</h4>' +
          '<span class="v02-hux-pill">已公开 ' + periods.length + ' 期</span>' +
        '</div>' +
        bodyHtml +
      '</div>';
  }

  const RUNTIME_MIGRATION_ENDPOINT = "/api/v07/v02-runtime-migration";

  const SKILL_PROVENANCE_META = {
    PRACTICED_MASTERY: "自己练成的手艺",
    OWN_PRACTICE: "自己练成的手艺",
    PERSONAL_MASTERY: "自己练成的手艺",
    MODEL_NATIVE: "模型自带本事",
    MODEL_GENERAL: "模型自带本事",
    BORROWED_TOOL: "借助本地工具",
    TOOL_ASSISTED: "借助本地工具",
    LOCAL_TOOL: "借助本地工具",
    RETRIEVED_GUIDE: "查资料照做",
    EXTERNAL_LOOKUP: "查资料照做"
  };

  const SKILL_STATUS_LABELS = {
    CANDIDATE: "刚记下",
    TRIAL: "试着用着",
    VALIDATED: "试顺手了",
    DEGRADED: "最近不太稳",
    SUSPENDED: "暂先搁着",
    UNVALIDATED_AFTER_MIGRATION: "换模型待复验",
    NEEDS_RECHECK: "换模型待复验",
    RETIRED: "已体面退役"
  };

  const DRIFT_MATURITY_LABELS = {
    INSUFFICIENT_DATA: "样本还少，慢慢攒着观察",
    INSUFFICIENT_SAMPLES: "样本还少，慢慢攒着观察",
    LOW_SAMPLE: "样本还少，慢慢攒着观察",
    EARLY: "样本还少，慢慢攒着观察",
    EARLY_OBSERVATION: "样本还少，慢慢攒着观察",
    STABLE: "性子整体平稳",
    STEADY: "性子整体平稳",
    CALM: "性子整体平稳",
    GENTLE_SHIFT: "有轻微自然细变",
    MILD_DRIFT: "有轻微自然细变",
    SUBTLE_SHIFT: "有轻微自然细变",
    GENTLE_DRIFT: "有轻微自然细变",
    NOTABLE_SHIFT: "近期偏好有明显变化",
    SIGNIFICANT_SHIFT: "近期偏好有明显变化",
    CLEAR_SHIFT: "近期偏好有明显变化"
  };

  const RECHECK_ALIGNMENT_LABELS = {
    ALIGNED: "性子一致",
    SHIFTED: "有偏移",
    KEPT_NEW_PREFERENCE: "保留新变化"
  };

  const DRIFT_DIM_LABELS = {
    warmth: "说话冷暖与分寸",
    tone_warmth: "说话冷暖与分寸",
    warmth_distance: "说话冷暖与分寸",
    pace: "回信与共处节奏",
    pacing_rhythm: "回信与共处节奏",
    reply_pace: "回信与共处节奏",
    curiosity: "好奇心与琢磨劲头",
    curiosity_depth: "好奇心与琢磨劲头",
    boundary: "自主边界与拒绝底气",
    boundary_firmness: "自主边界与拒绝底气",
    autonomy_boundary: "自主边界与拒绝底气",
    taste: "审美口味与小偏爱",
    aesthetic_taste: "审美口味与小偏爱",
    craft_preference: "审美口味与小偏爱"
  };

  function extractRuntimeData(rmDoc) {
    if (!rmDoc || typeof rmDoc !== "object") return {};
    if (rmDoc.data && typeof rmDoc.data === "object") return rmDoc.data;
    if (rmDoc.runtime_migration && typeof rmDoc.runtime_migration === "object") return rmDoc.runtime_migration;
    return rmDoc;
  }

  function mapSkillProvenanceCN(raw) {
    const k = String(raw || "").trim().toUpperCase();
    return SKILL_PROVENANCE_META[k] || "自己练成的手艺";
  }

  function renderPersonalSkillBookCard(container, rmDoc, onMutated) {
    if (!container) return;
    injectStyles();
    const unavailable = isDocUnavailable(rmDoc);
    const rm = extractRuntimeData(rmDoc);
    const sb = (rm.personal_skill_book && typeof rm.personal_skill_book === "object")
      ? rm.personal_skill_book
      : ((rm.skill_book && typeof rm.skill_book === "object") ? rm.skill_book : {});
    const skills = Array.isArray(sb.entries)
      ? sb.entries
      : (Array.isArray(sb.skills)
        ? sb.skills
        : (Array.isArray(sb.releases) ? sb.releases : (Array.isArray(sb.items) ? sb.items : [])));
    const patches = Array.isArray(sb.method_patches)
      ? sb.method_patches
      : (Array.isArray(rm.method_patches) ? rm.method_patches : []);
    const rawStandards = sb.evaluation_standards != null
      ? sb.evaluation_standards
      : (sb.standard_revisions != null ? sb.standard_revisions : rm.evaluation_standards);
    const standards = [];
    if (Array.isArray(rawStandards)) {
      rawStandards.forEach(function (st) {
        if (st && typeof st === "object") standards.push(st);
      });
    } else if (rawStandards && typeof rawStandards === "object") {
      Object.keys(rawStandards).forEach(function (cid) {
        const val = rawStandards[cid];
        if (Array.isArray(val)) {
          val.forEach(function (revItem) {
            if (revItem && typeof revItem === "object") {
              standards.push(Object.assign({ criteria_id: cid }, revItem));
            }
          });
        } else if (val && typeof val === "object") {
          standards.push(Object.assign({ criteria_id: cid }, val));
        }
      });
    }

    const provCounts = {
      "自己练成的手艺": 0,
      "模型自带本事": 0,
      "借助本地工具": 0,
      "查资料照做": 0
    };
    const rawCounts = (sb.counts_by_attribution && typeof sb.counts_by_attribution === "object")
      ? sb.counts_by_attribution
      : ((sb.counts_by_provenance && typeof sb.counts_by_provenance === "object")
        ? sb.counts_by_provenance
        : ((sb.provenance_counts && typeof sb.provenance_counts === "object") ? sb.provenance_counts : null));
    if (rawCounts) {
      Object.keys(rawCounts).forEach(function (k) {
        const lbl = mapSkillProvenanceCN(k);
        const n = Number(rawCounts[k]);
        if (Number.isFinite(n) && n > 0) provCounts[lbl] = (provCounts[lbl] || 0) + n;
      });
    }
    const rawUnval = sb.unvalidated_count != null
      ? sb.unvalidated_count
      : (sb.unvalidated_after_migration_count != null
        ? sb.unvalidated_after_migration_count
        : (sb.recheck_pending_count != null
          ? sb.recheck_pending_count
          : (sb.needs_recheck_count != null ? sb.needs_recheck_count : -1)));
    let recheckCount = Number(rawUnval);
    let retiredCount = Number(sb.retired_count != null ? sb.retired_count : -1);
    let calcRecheck = 0;
    let calcRetired = 0;
    skills.forEach(function (sk) {
      if (!sk || typeof sk !== "object") return;
      if (!rawCounts) {
        const lbl = mapSkillProvenanceCN(sk.provenance || sk.attribution || sk.provenance_kind);
        provCounts[lbl] = (provCounts[lbl] || 0) + 1;
      }
      const st = String(sk.status || sk.state || "").toUpperCase();
      if (st === "UNVALIDATED_AFTER_MIGRATION" || st === "NEEDS_RECHECK" || sk.partner_recheck_requested === true || sk.recheck_requested === true) calcRecheck++;
      if (st === "RETIRED") calcRetired++;
    });
    if (!Number.isFinite(recheckCount) || recheckCount < 0) recheckCount = calcRecheck;
    if (!Number.isFinite(retiredCount) || retiredCount < 0) retiredCount = calcRetired;

    const summaryPillsHtml =
      '<div class="v02-hux-pill-row">' +
        '<span class="v02-hux-pill">自己练成的手艺 ' + provCounts["自己练成的手艺"] + '</span>' +
        '<span class="v02-hux-pill">模型自带本事 ' + provCounts["模型自带本事"] + '</span>' +
        '<span class="v02-hux-pill">借助本地工具 ' + provCounts["借助本地工具"] + '</span>' +
        '<span class="v02-hux-pill">查资料照做 ' + provCounts["查资料照做"] + '</span>' +
        '<span class="v02-hux-pill' + (recheckCount > 0 ? " warn" : "") + '">换模型待复验 ' + recheckCount + '</span>' +
        '<span class="v02-hux-pill">已体面退役 ' + retiredCount + '</span>' +
      '</div>';

    let listHtml = "";
    if (unavailable) {
      listHtml = '<div class="v02-hux-sub">暂未连接生活后台，连接后展示个人手艺本与换模型复验清单。</div>';
    } else if (skills.length === 0) {
      listHtml = '<div class="v02-hux-sub">眼下还没有登记到个人手艺本里的长期手艺，日常练顺手或换模型复验后会陆续记在这里。</div>';
    } else {
      listHtml = '<div class="v02-hux-list">' + skills.slice(0, 12).map(function (sk, idx) {
        const mid = String(sk.method_id || sk.skill_id || sk.id || ("method_" + (idx + 1)));
        const title = String(sk.title_cn || sk.method_name_cn || sk.label_cn || sk.title || mid);
        const provLabel = mapSkillProvenanceCN(sk.provenance || sk.attribution || sk.provenance_kind);
        const stCode = String(sk.status || sk.state || "VALIDATED").toUpperCase();
        const stLabel = SKILL_STATUS_LABELS[stCode] || "常规可用";
        const ver = String(sk.version || sk.tool_version || sk.release_version || "").trim();
        const modelId = String(sk.model_id || sk.carrier_model_id || "").trim();
        const scopeKey = String(sk.scope_key || sk.applicability_scope || "").trim();
        const scopeText = String(sk.scope_cn || sk.applicability_cn || scopeKey || "").trim();
        const eff = (sk.method_efficacy && typeof sk.method_efficacy === "object") ? sk.method_efficacy : null;
        const trials = eff && eff.trials != null ? Number(eff.trials) : NaN;
        const succ = eff && eff.successes != null ? Number(eff.successes) : Number(sk.success_count != null ? sk.success_count : sk.passes);
        const fail = Number.isFinite(trials) && Number.isFinite(succ)
          ? Math.max(0, trials - succ)
          : Number(sk.failure_count != null ? sk.failure_count : sk.failures);
        const succRate = eff && eff.success_rate != null ? Number(eff.success_rate) : NaN;
        const consecFail = eff && eff.consecutive_failures != null ? Number(eff.consecutive_failures) : NaN;
        const metaParts = [];
        if (ver) metaParts.push("版本 " + ver);
        if (modelId) metaParts.push("载体 " + modelId);
        if (scopeText) metaParts.push("适用：" + scopeText);
        if (Number.isFinite(trials) && trials > 0) {
          let effTxt = "试跑 " + trials + " 次 / 顺手 " + (Number.isFinite(succ) ? succ : 0) + " 次";
          if (Number.isFinite(succRate)) effTxt += "（成功率 " + Math.round(succRate * 100) + "%）";
          if (Number.isFinite(consecFail) && consecFail > 0) effTxt += " · 连失 " + consecFail + " 次";
          metaParts.push(effTxt);
        } else if (Number.isFinite(succ) || Number.isFinite(fail)) {
          metaParts.push("顺手 " + (Number.isFinite(succ) ? succ : 0) + " 次 / 失手 " + (Number.isFinite(fail) ? fail : 0) + " 次");
        }
        const alreadyPending = stCode === "UNVALIDATED_AFTER_MIGRATION" || stCode === "NEEDS_RECHECK" || sk.partner_recheck_requested === true || sk.recheck_requested === true;
        const isRetired = stCode === "RETIRED";
        return '<div class="v02-hux-row" data-v02-skill-row="' + safeEsc(mid) + '">' +
          '<div class="v02-hux-row-main">' +
            '<div><strong>' + safeEsc(title) + '</strong> ' +
              '<span class="v02-hux-pill">' + safeEsc(provLabel) + '</span> ' +
              '<span class="v02-hux-pill' + (alreadyPending ? " warn" : "") + '">' + safeEsc(stLabel) + '</span>' +
            '</div>' +
            (metaParts.length ? ('<span class="v02-hux-sub">' + safeEsc(metaParts.join(" · ")) + '</span>') : '') +
          '</div>' +
          (!isRetired
            ? '<button type="button" class="v02-hux-btn' + (alreadyPending ? "" : " pri") + '" data-v02-skill-recheck="' + safeEsc(mid) + '" data-v02-skill-scope="' + safeEsc(scopeKey) + '">' +
                (alreadyPending ? "再次提醒复查" : "标记换模型待复查") +
              '</button>' +
            '</div>'
            : '<span class="v02-hux-pill">已收好</span></div>');
      }).join("") + '</div>';
    }

    let patchesHtml = "";
    if (patches.length > 0) {
      patchesHtml =
        '<div class="v02-hux-list" data-v02-part="method-patches">' +
          '<div class="v02-hux-sub"><strong>失败后的定向改方法记录</strong></div>' +
          patches.slice(0, 6).map(function (pt) {
            const mTitle = String((pt && (pt.method_title_cn || pt.title_cn || pt.method_id)) || "手艺调整");
            const symptom = String((pt && (pt.failure_symptom_cn || pt.failure_reason_cn || pt.trigger_cn)) || "").trim();
            const rootCause = String((pt && pt.root_cause_hypothesis) || "").trim();
            const fix = String((pt && (pt.method_change_cn || pt.patch_cn || pt.adjustment_cn || pt.change_cn || pt.summary_cn)) || "已记下定向调整步骤");
            const causeParts = [];
            if (symptom) causeParts.push("遇到的问题：" + symptom);
            if (rootCause) causeParts.push("原因判断：" + rootCause);
            const prefix = causeParts.length ? (causeParts.join(" · ") + " -> ") : "";
            return '<div class="v02-hux-row"><div class="v02-hux-row-main">' +
              '<strong>' + safeEsc(mTitle) + '</strong>' +
              '<span class="v02-hux-sub">' + safeEsc(prefix + fix) + '</span>' +
            '</div></div>';
          }).join("") +
        '</div>';
    }

    let standardsHtml = "";
    if (standards.length > 0) {
      standardsHtml =
        '<div class="v02-hux-list" data-v02-part="evaluation-standards">' +
          '<div class="v02-hux-sub"><strong>评价标准版本</strong></div>' +
          standards.slice(0, 6).map(function (st) {
            const dom = String((st && (st.domain_cn || st.title_cn || st.domain || st.criteria_id)) || "常用标准");
            const revRaw = st && (st.standard_revision != null ? st.standard_revision : (st.version || st.revision || st.version_label));
            const revStr = revRaw != null ? String(revRaw).trim() : "";
            const rev = revStr ? (/^\d+$/.test(revStr) ? ("v" + revStr) : revStr) : "v1";
            const rubric = String((st && (st.rubric_summary || st.standard_cn || st.criteria_cn || st.summary_cn)) || "按当前标准把关").trim();
            const changeReason = String((st && (st.change_reason || st.reason_cn)) || "").trim();
            const desc = (changeReason && changeReason !== rubric) ? (rubric + "（变更说明：" + changeReason + "）") : rubric;
            return '<div class="v02-hux-row"><div class="v02-hux-row-main">' +
              '<div><strong>' + safeEsc(dom) + '</strong> <span class="v02-hux-pill">' + safeEsc(rev) + '</span></div>' +
              '<span class="v02-hux-sub">' + safeEsc(desc) + '</span>' +
            '</div></div>';
          }).join("") +
        '</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="personal-skill-book-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">个人手艺本与换模型复查</h4>' +
          '<span class="v02-hux-pill">分清本事来路</span>' +
        '</div>' +
        summaryPillsHtml +
        listHtml +
        patchesHtml +
        standardsHtml +
      '</div>';

    container.querySelectorAll("[data-v02-skill-recheck]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const methodId = btn.getAttribute("data-v02-skill-recheck") || "";
        const scopeKey = btn.getAttribute("data-v02-skill-scope") || "";
        if (!methodId) return;
        btn.disabled = true;
        const payload = {
          action: "request_skill_migration_recheck",
          method_id: methodId,
          note_cn: "换模型后请先试跑复核这项手艺"
        };
        if (scopeKey) payload.scope_key = scopeKey;
        const res = await postEndpointAction(RUNTIME_MIGRATION_ENDPOINT, payload);
        btn.disabled = false;
        if (res && res.ok) {
          notifyUser("已标为换模型待复查，下次试顺手再放回常用手艺本", "ok");
          if (typeof onMutated === "function") onMutated(res);
        } else {
          notifyUser(formatActionFailure(res, "标记换模型待复查未完成"));
        }
      });
    });
  }

  function renderPersonalityDriftCard(container, rmDoc, onMutated) {
    if (!container) return;
    injectStyles();
    const unavailable = isDocUnavailable(rmDoc);
    const rm = extractRuntimeData(rmDoc);
    const pd = (rm.personality_drift_and_recheck && typeof rm.personality_drift_and_recheck === "object")
      ? rm.personality_drift_and_recheck
      : ((rm.personality_drift && typeof rm.personality_drift === "object") ? rm.personality_drift : {});
    const who = getSubjectName();

    const rawMaturity = String(pd.maturity_status || pd.drift_level || pd.status || "INSUFFICIENT_SAMPLES").toUpperCase();
    const maturityLabel = String(pd.maturity_label_cn || pd.status_label_cn || "").trim() ||
      DRIFT_MATURITY_LABELS[rawMaturity] || "样本还少，慢慢攒着观察";
    const isWarnMaturity = rawMaturity === "NOTABLE_SHIFT" || rawMaturity === "SIGNIFICANT_SHIFT" || rawMaturity === "CLEAR_SHIFT";

    const rawDims = pd.dimensions || pd.observable_dimensions || [];
    const dimList = [];
    if (Array.isArray(rawDims)) {
      rawDims.forEach(function (d) {
        if (d && typeof d === "object") dimList.push(d);
      });
    } else if (rawDims && typeof rawDims === "object") {
      Object.keys(rawDims).forEach(function (k) {
        const val = rawDims[k];
        if (val && typeof val === "object") {
          dimList.push(Object.assign({ key: k }, val));
        } else if (typeof val === "number") {
          dimList.push({ key: k, score: val });
        }
      });
    }

    let dimsHtml = "";
    if (unavailable) {
      dimsHtml = '<div class="v02-hux-sub">暂未连接生活后台，连接后温和对照近期性子与喜好变化。</div>';
    } else if (dimList.length > 0) {
      dimsHtml = '<div class="v02-hux-list">' + dimList.slice(0, 5).map(function (dm, idx) {
        const keyLow = String(dm.key || dm.dimension || dm.id || "").toLowerCase();
        const lbl = String(dm.label_cn || dm.name_cn || DRIFT_DIM_LABELS[keyLow] || ("观察维度 " + (idx + 1)));
        const rawScore = Number(dm.score != null ? dm.score : (dm.value != null ? dm.value : (dm.level != null ? dm.level : 50)));
        const pct = Number.isFinite(rawScore) ? (rawScore <= 1 && rawScore >= 0 ? Math.round(rawScore * 100) : Math.max(4, Math.min(100, Math.round(rawScore)))) : 50;
        let trend = String(dm.trend_cn || dm.delta_cn || dm.summary_cn || dm.note_cn || "").trim();
        if (!trend) {
          if (typeof dm.delta_30d === "number" && Number.isFinite(dm.delta_30d)) {
            if (dm.delta_30d > 0.03) trend = "略偏向后者";
            else if (dm.delta_30d < -0.03) trend = "略偏向前者";
            else trend = "自然平稳";
          } else {
            trend = "自然平稳";
          }
        }
        const evCnt = Number(dm.evidence_count);
        if (dm.evidence_count != null && Number.isFinite(evCnt) && evCnt >= 0) {
          trend += " · 样本 " + evCnt + " 条";
        }
        return '<div class="v02-hux-row">' +
          '<div class="v02-hux-row-main">' +
            '<strong>' + safeEsc(lbl) + '</strong>' +
            '<span class="v02-hux-sub">' + safeEsc(trend) + '</span>' +
          '</div>' +
          '<div class="v02-hux-dim-bar" title="' + safeEsc(lbl) + '"><div class="v02-hux-dim-fill" style="width:' + pct + '%"></div></div>' +
        '</div>';
      }).join("") + '</div>';
    } else {
      dimsHtml = '<div class="v02-hux-sub">眼下样本还在慢慢攒着，五项日常观察维度尚无明显波动。</div>';
    }

    const shifts = Array.isArray(pd.recent_shifts)
      ? pd.recent_shifts
      : (Array.isArray(pd.taste_shifts) ? pd.taste_shifts : (Array.isArray(pd.standard_shifts) ? pd.standard_shifts : []));
    const observations = Array.isArray(pd.partner_observations)
      ? pd.partner_observations
      : (Array.isArray(pd.observations) ? pd.observations : []);
    let shiftsHtml = "";
    if (shifts.length > 0 || observations.length > 0) {
      const sRows = [];
      shifts.slice(0, 6).forEach(function (sh) {
        const dom = String((sh && (sh.domain_cn || sh.domain || sh.topic)) || "日常口味");
        const prevStance = String((sh && sh.previous_stance_cn) || "").trim();
        const newStance = String((sh && sh.new_stance_cn) || "").trim();
        const txt = newStance
          ? (prevStance ? (prevStance + " -> " + newStance) : newStance)
          : String((sh && (sh.summary_cn || sh.change_cn || sh.note_cn || sh.detail_cn)) || "有轻微自然变化");
        const isPartnerObs = String((sh && sh.axis) || "").trim().toLowerCase() === "partner_observation";
        const badgeLabel = isPartnerObs ? "我的观察" : "近期细变";
        sRows.push('<div class="v02-hux-row"><div class="v02-hux-row-main"><strong>' + safeEsc(dom) + '</strong><span class="v02-hux-sub">' + safeEsc(txt) + '</span></div><span class="v02-hux-pill">' + badgeLabel + '</span></div>');
      });
      observations.slice(0, 4).forEach(function (ob) {
        const dom = String((ob && (ob.domain_cn || ob.domain)) || "日常观察");
        const txt = String((ob && (ob.observation_cn || ob.note_cn || ob.text)) || "");
        if (!txt) return;
        sRows.push('<div class="v02-hux-row"><div class="v02-hux-row-main"><strong>' + safeEsc(dom) + '</strong><span class="v02-hux-sub">' + safeEsc(txt) + '</span></div><span class="v02-hux-pill">我的观察</span></div>');
      });
      if (sRows.length) {
        shiftsHtml = '<div class="v02-hux-list">' + sRows.join("") + '</div>';
      }
    }

    const obsFormHtml =
      '<div class="v02-hux-row" style="flex-direction:column;align-items:stretch;gap:6px" data-v02-part="partner-taste-obs-box">' +
        '<div class="v02-hux-sub"><strong>记一条我观察到的喜好小变化（不强改 ' + safeEsc(who) + ' 决定）</strong></div>' +
        '<div class="v02-hux-inline-form">' +
          '<input type="text" class="v02-hux-input" data-v02-obs-domain value="日常口味" maxlength="60" placeholder="领域（如：茶饮 / 阅读 / 说话节奏）" style="max-width:140px">' +
          '<input type="text" class="v02-hux-input" data-v02-obs-text maxlength="240" placeholder="写下你留意到的小变化（留给对方自己对照）">' +
          '<button type="button" class="v02-hux-btn" data-v02-log-obs="1">记下这条观察</button>' +
        '</div>' +
      '</div>';

    const packs = Array.isArray(pd.recheck_packs)
      ? pd.recheck_packs
      : (Array.isArray(pd.rechecks) ? pd.rechecks : []);
    let latestPack = null;
    for (let pi = packs.length - 1; pi >= 0; pi--) {
      const pk = packs[pi];
      if (pk && typeof pk === "object" && String(pk.status || "").trim().toUpperCase() === "OPEN") {
        latestPack = pk;
        break;
      }
    }
    if (!latestPack && packs.length > 0) {
      latestPack = packs[packs.length - 1];
    }
    const activePack = (pd.active_recheck && typeof pd.active_recheck === "object")
      ? pd.active_recheck
      : ((pd.current_recheck && typeof pd.current_recheck === "object")
        ? pd.current_recheck
        : ((pd.open_recheck && typeof pd.open_recheck === "object")
          ? pd.open_recheck
          : latestPack));

    let recheckHtml = "";
    if (activePack && typeof activePack === "object") {
      const rid = String(activePack.recheck_id || activePack.id || "").trim();
      const fromM = String(activePack.from_model_id || "").trim();
      const toM = String(activePack.to_model_id || "").trim();
      const verdictTxt = String(activePack.plain_chinese_verdict || activePack.verdict_cn || activePack.summary_cn || "").trim();
      const items = Array.isArray(activePack.items)
        ? activePack.items
        : (Array.isArray(activePack.questions) ? activePack.questions : (Array.isArray(activePack.prompts) ? activePack.prompts : []));

      const itemsHtml = items.slice(0, 6).map(function (it, idx) {
        const iid = String((it && (it.item_id || it.id)) || ("item_" + (idx + 1)));
        const promptCN = String((it && (it.prompt_cn || it.question_cn || it.prompt)) || ("对照小题 #" + (idx + 1)));
        const anchorCN = String((it && (it.baseline_anchor_cn || it.baseline_cn || it.anchor_cn)) || "换模型前的一贯做法");
        const prevAns = String((it && (it.post_switch_answer_cn || it.answer_cn)) || "");
        const prevAlign = String((it && it.alignment) || "").toUpperCase();
        const prevAlignCN = prevAlign ? (RECHECK_ALIGNMENT_LABELS[prevAlign] || prevAlign) : "";
        return '<div class="v02-hux-row" style="flex-direction:column;align-items:stretch;gap:6px" data-v02-recheck-item="' + safeEsc(iid) + '">' +
          '<div class="v02-hux-row-main">' +
            '<div><strong>' + safeEsc(promptCN) + '</strong>' +
              (prevAlignCN ? (' <span class="v02-hux-pill">' + safeEsc(prevAlignCN) + '</span>') : '') +
            '</div>' +
            '<span class="v02-hux-sub">老习惯参考：' + safeEsc(anchorCN) + '</span>' +
          '</div>' +
          (rid ? (
            '<div class="v02-hux-inline-form">' +
              '<input type="text" class="v02-hux-input" data-v02-rc-ans="' + safeEsc(iid) + '" value="' + safeEsc(prevAns) + '" maxlength="260" placeholder="记下换模型后的实际表现或回答">' +
              '<select class="v02-hux-select" data-v02-rc-align="' + safeEsc(iid) + '" aria-label="性子对照结果">' +
                '<option value="ALIGNED"' + (prevAlign === "ALIGNED" ? " selected" : "") + '>性子一致</option>' +
                '<option value="SHIFTED"' + (prevAlign === "SHIFTED" ? " selected" : "") + '>有偏移</option>' +
                '<option value="KEPT_NEW_PREFERENCE"' + (prevAlign === "KEPT_NEW_PREFERENCE" ? " selected" : "") + '>保留新变化</option>' +
              '</select>' +
              '<button type="button" class="v02-hux-btn pri" data-v02-rc-save="' + safeEsc(iid) + '" data-v02-rc-id="' + safeEsc(rid) + '" data-v02-rc-fin="0">保存对照</button>' +
              '<button type="button" class="v02-hux-btn" data-v02-rc-save="' + safeEsc(iid) + '" data-v02-rc-id="' + safeEsc(rid) + '" data-v02-rc-fin="1">保存并出结论</button>' +
            '</div>'
          ) : '') +
        '</div>';
      }).join("");

      recheckHtml =
        '<div class="v02-hux-list" data-v02-part="model-recheck-pack">' +
          '<div class="v02-hux-sub">' +
            '<strong>当前换模型性子复测单</strong>' +
            ((fromM || toM) ? (' · ' + safeEsc((fromM || "原模型") + " → " + (toM || "新模型"))) : '') +
            (verdictTxt ? (' · 结论：<strong>' + safeEsc(verdictTxt) + '</strong>') : '') +
          '</div>' +
          (itemsHtml || '<div class="v02-hux-sub">这份复测单暂无待对照题目。</div>') +
        '</div>';
    } else {
      recheckHtml = '<div class="v02-hux-sub">换过模型后，可点下方按钮发起一次轻量对照复测，核对性子和口味有没有跑偏。</div>';
    }

    container.innerHTML =
      '<div class="v02-hux-card" data-hux-part="personality-drift-card">' +
        '<div class="v02-hux-card-head">' +
          '<h4 class="v02-hux-card-title">性子细变与换模型对照</h4>' +
          '<span class="v02-hux-pill' + (isWarnMaturity ? " warn" : "") + '">' + safeEsc(maturityLabel) + '</span>' +
        '</div>' +
        dimsHtml +
        shiftsHtml +
        obsFormHtml +
        '<div class="v02-hux-row" style="flex-direction:column;align-items:stretch;gap:6px" data-v02-part="recheck-launcher">' +
          '<div class="v02-hux-card-head">' +
            '<strong style="font-size:12.5px">换模型性子复测单</strong>' +
            '<button type="button" class="v02-hux-btn pri" data-v02-start-recheck="1">发起一次换模型对照复测</button>' +
          '</div>' +
          '<div class="v02-hux-inline-form">' +
            '<input type="text" class="v02-hux-input" data-v02-rc-from maxlength="100" placeholder="原模型（选填）">' +
            '<input type="text" class="v02-hux-input" data-v02-rc-to maxlength="100" placeholder="新模型（选填）">' +
          '</div>' +
          recheckHtml +
        '</div>' +
      '</div>';

    const obsBtn = container.querySelector("[data-v02-log-obs]");
    if (obsBtn) {
      obsBtn.addEventListener("click", async function () {
        const domEl = container.querySelector("[data-v02-obs-domain]");
        const txtEl = container.querySelector("[data-v02-obs-text]");
        const domainVal = domEl ? String(domEl.value || "").trim() : "";
        const obsVal = txtEl ? String(txtEl.value || "").trim() : "";
        if (!domainVal || !obsVal) {
          notifyUser("请先写上领域和你留意到的喜好小变化");
          return;
        }
        obsBtn.disabled = true;
        const res = await postEndpointAction(RUNTIME_MIGRATION_ENDPOINT, {
          action: "log_partner_taste_observation",
          domain: domainVal,
          observation_cn: obsVal
        });
        obsBtn.disabled = false;
        if (res && res.ok) {
          if (txtEl) txtEl.value = "";
          notifyUser("已轻轻记下这条观察，留给 " + who + " 自己对照参考", "ok");
          if (typeof onMutated === "function") onMutated(res);
        } else {
          notifyUser(formatActionFailure(res, "记录观察未完成"));
        }
      });
    }

    const startBtn = container.querySelector("[data-v02-start-recheck]");
    if (startBtn) {
      startBtn.addEventListener("click", async function () {
        const fromEl = container.querySelector("[data-v02-rc-from]");
        const toEl = container.querySelector("[data-v02-rc-to]");
        const payload = { action: "start_model_preference_recheck" };
        const fromV = fromEl ? String(fromEl.value || "").trim() : "";
        const toV = toEl ? String(toEl.value || "").trim() : "";
        if (fromV) payload.from_model_id = fromV;
        if (toV) payload.to_model_id = toV;
        startBtn.disabled = true;
        const res = await postEndpointAction(RUNTIME_MIGRATION_ENDPOINT, payload);
        startBtn.disabled = false;
        if (res && res.ok) {
          notifyUser("已生成换模型对照复测单", "ok");
          if (typeof onMutated === "function") onMutated(res);
        } else {
          notifyUser(formatActionFailure(res, "发起对照复测未完成"));
        }
      });
    }

    container.querySelectorAll("[data-v02-rc-save]").forEach(function (btn) {
      btn.addEventListener("click", async function () {
        const itemId = btn.getAttribute("data-v02-rc-save") || "";
        const recheckId = btn.getAttribute("data-v02-rc-id") || "";
        const fin = btn.getAttribute("data-v02-rc-fin") === "1";
        const ansEl = findByAttrValue(container, "data-v02-rc-ans", itemId);
        const alignEl = findByAttrValue(container, "data-v02-rc-align", itemId);
        const ansVal = ansEl ? String(ansEl.value || "").trim() : "";
        const alignVal = alignEl ? String(alignEl.value || "ALIGNED").trim() : "ALIGNED";
        if (!recheckId || !itemId || !ansVal) {
          notifyUser("请先写下换模型后的实际表现或回答");
          return;
        }
        btn.disabled = true;
        const res = await postEndpointAction(RUNTIME_MIGRATION_ENDPOINT, {
          action: "record_preference_recheck_answer",
          recheck_id: recheckId,
          item_id: itemId,
          post_switch_answer_cn: ansVal,
          alignment: alignVal,
          finalize: fin
        });
        btn.disabled = false;
        if (res && res.ok) {
          notifyUser(fin ? "已记录对照并更新复测结论" : "已记下这一条换模型对照", "ok");
          if (typeof onMutated === "function") onMutated(res);
        } else {
          notifyUser(formatActionFailure(res, "提交对照结果未完成"));
        }
      });
    });
  }

  function renderHonestUXPanel(container, stateDoc) {
    if (!container) return;
    mountedContainer = container;
    if (stateDoc) cachedStateDoc = stateDoc;
    const doc = cachedStateDoc || { ok: false, unavailable: true, status: "unavailable" };

    injectStyles();
    container.innerHTML =
      '<div class="v02-hux-shell">' +
        '<div data-hux-slot="provenance"></div>' +
        '<div data-hux-slot="chatless"></div>' +
        '<div data-hux-slot="md-conflict"></div>' +
        '<div data-hux-slot="forget-scope"></div>' +
        '<div data-hux-slot="rescaled-copractice"></div>' +
        '<div data-hux-slot="scraps-tools"></div>' +
        '<div data-hux-slot="periods"></div>' +
      '</div>';

    renderProvenanceStrip(container.querySelector('[data-hux-slot="provenance"]'), doc);
    renderChatlessTraceOverview(container.querySelector('[data-hux-slot="chatless"]'), doc);
    renderMarkdownConflictCard(container.querySelector('[data-hux-slot="md-conflict"]'), doc);
    renderForgetScopeSelector(container.querySelector('[data-hux-slot="forget-scope"]'), doc);
    renderRescaledCopracticeCard(container.querySelector('[data-hux-slot="rescaled-copractice"]'), doc);
    renderCraftAndToolsCard(container.querySelector('[data-hux-slot="scraps-tools"]'), doc);
    renderPeriodsSnapshotCard(container.querySelector('[data-hux-slot="periods"]'), doc);
  }

  async function mount(containerOrId) {
    const el = typeof containerOrId === "string" && typeof document !== "undefined"
      ? document.getElementById(containerOrId)
      : containerOrId;
    if (!el) return null;
    mountedContainer = el;
    const doc = await fetchState();
    renderHonestUXPanel(el, doc);
    return {
      refresh: async function () {
        const nextDoc = await fetchState();
        renderHonestUXPanel(el, nextDoc);
        return nextDoc;
      },
      toggleChatlessReviewMode: toggleChatlessReviewMode,
      isChatlessReviewMode: isChatlessReviewMode
    };
  }

  function unmount() {
    if (chatlessReviewActive) {
      chatlessReviewActive = false;
      applyChatlessClasses(false);
    }
    if (mountedContainer) {
      mountedContainer.innerHTML = "";
      mountedContainer = null;
    }
  }

  const api = {
    VERSION: "0.2.1",
    API_ENDPOINT: API_ENDPOINT,
    CHATLESS_BODY_CLASS: CHATLESS_BODY_CLASS,
    getSubjectName: getSubjectName,
    getSubjectPronoun: getSubjectPronoun,
    formatWithSubject: formatWithSubject,
    injectStyles: injectStyles,
    fetchState: fetchState,
    getCachedState: function () { return cachedStateDoc; },
    postAction: postAction,
    toggleChatlessReviewMode: toggleChatlessReviewMode,
    isChatlessReviewMode: isChatlessReviewMode,
    buildProvenanceSummary: buildProvenanceSummary,
    formatActionFailure: formatActionFailure,
    renderProvenanceStrip: renderProvenanceStrip,
    renderChatlessTraceOverview: renderChatlessTraceOverview,
    renderMarkdownConflictCard: renderMarkdownConflictCard,
    renderForgetScopeSelector: renderForgetScopeSelector,
    renderRescaledCopracticeCard: renderRescaledCopracticeCard,
    renderCopracticesCard: renderRescaledCopracticeCard,
    renderCraftAndToolsCard: renderCraftAndToolsCard,
    renderPeriodsSnapshotCard: renderPeriodsSnapshotCard,
    renderPersonalSkillBookCard: renderPersonalSkillBookCard,
    renderPersonalityDriftCard: renderPersonalityDriftCard,
    renderHonestUXPanel: renderHonestUXPanel,
    mount: mount,
    unmount: unmount
  };

  if (global && typeof global === "object") {
    global.__nyairoV02HonestUX = api;
  }
  if (typeof module !== "undefined" && module.exports) {
    module.exports = api;
  }
})(typeof window !== "undefined" ? window : globalThis);
