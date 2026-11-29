/* v09-living-panels.js — NyAiro v0.9 桌面活人面板
 * 第 39 章 今日日程与手头安排、第 30 章 重读时的看法变化、第 38 章 角色性格包与偏好设置。
 * 纯 UTF-8 LF、零表情符号、零硬编码性别与角色名；只经伴侣零凭据网关读写，始终尊重隐私边界。
 */
(function (global) {
  "use strict";

  const STYLE_ID = "v09LivingPanelsStyle";
  const HOST_SCHEDULE = "v09Ch39ScheduleHost";
  const HOST_STANCE = "v09StanceRevisionsHost";
  const HOST_PACK = "v09CharacterPackHost";

  const API_TENSION = "/api/v07/emotional-tension";
  const API_RHYTHM = "/api/v07/autonomy-rhythm";
  const API_STANCE = "/api/v07/stance-containment";
  const API_PACK = "/api/v07/character-pack";

  const TTL_MS = 45000;
  const state = { scheduleAt: 0, stanceAt: 0, packAt: 0 };
  const busy = { schedule: false, stance: false, pack: false };
  const cache = { schedule: null, stance: null, pack: null };

  const PACE_CN = {
    natural_async: "按自己的节律，隔一会儿再回",
    immediate_only: "看到消息会尽快回一句"
  };

  const LIFE_STAGE_CN = {
    independent_adult: "独立成年生活",
    adult: "成年生活",
    student: "学生阶段",
    working_adult: "上班过日子的阶段",
    early_career: "刚工作不久",
    mid_life: "中年生活",
    retired: "退休生活"
  };

  const STATUS_CN = {
    OPEN: "待办",
    TODO: "待办",
    PENDING: "待办",
    PLANNED: "已排上",
    SCHEDULED: "已排上",
    IN_PROGRESS: "正在做",
    ACTIVE: "正在做",
    DOING: "正在做",
    DONE: "已完成",
    COMPLETED: "已完成",
    FINISHED: "已完成",
    DROPPED: "已放下",
    CANCELLED: "已取消",
    DEFERRED: "先缓一缓",
    POSTPONED: "先缓一缓",
    SNOOZED: "先缓一缓",
    LATER: "先缓一缓",
    DUE_SOON: "快到期了",
    OVERDUE: "已经到期"
  };

  function esc(v) {
    return String(v == null ? "" : v).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  function num(v) {
    if (typeof v === "number" && isFinite(v)) return v;
    if (typeof v === "string" && v.trim() !== "" && isFinite(Number(v))) return Number(v);
    return 0;
  }

  function asObj(v) {
    return v && typeof v === "object" && !Array.isArray(v) ? v : null;
  }

  function firstString(obj, keys) {
    if (!obj) return "";
    for (let i = 0; i < keys.length; i += 1) {
      const v = obj[keys[i]];
      if (typeof v === "string" && v.trim() !== "") return v.trim();
    }
    return "";
  }

  function firstCount(obj, keys) {
    if (!obj) return 0;
    for (let i = 0; i < keys.length; i += 1) {
      const n = num(obj[keys[i]]);
      if (n > 0) return n;
    }
    return 0;
  }

  function subjectName() {
    try {
      if (typeof global.getIdentityName === "function") {
        const n = global.getIdentityName();
        if (n && String(n).trim()) return String(n).trim();
      }
    } catch (e) {}
    const ident = global.Ident;
    if (ident && ident.name && String(ident.name).trim()) return String(ident.name).trim();
    return "TA";
  }

  function toast(msg, kind) {
    if (typeof global.showToast === "function") global.showToast(msg, kind || "");
  }

  async function getJSON(url) {
    if (typeof global.jget === "function") return global.jget(url);
    const resp = await fetch(url, { credentials: "same-origin", headers: { Accept: "application/json" } });
    if (!resp.ok) throw new Error("HTTP " + resp.status);
    return resp.json();
  }

  async function postJSON(url, body) {
    if (typeof global.jpost === "function") return global.jpost(url, body);
    const resp = await fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body || {})
    });
    const doc = await resp.json().catch(function () { return null; });
    if (!resp.ok) {
      const err = new Error("HTTP " + resp.status);
      err.payload = doc;
      throw err;
    }
    return doc;
  }

  function reasonText(doc) {
    const code = String((doc && (doc.reason_code || doc.reason)) || "").toUpperCase();
    if (!code) return "";
    if (code.indexOf("DAY_PORT_OFFLINE") >= 0) return "日常后台还没开，等它醒来再看。";
    if (code.indexOf("NOT_DEPLOYED") >= 0) return "这个版本还没有开放这项记录。";
    if (code.indexOf("UNREACHABLE") >= 0) return "这一会儿没对上，稍后刷新看看。";
    if (code.indexOf("REFUSED") >= 0) return "这会儿对方没有摊开这项内容。";
    const raw = doc && (doc.reason || doc.reason_code);
    if (typeof raw === "string" && raw && !/^[A-Z0-9_: -]+$/.test(raw)) return raw;
    return "暂时读不到，稍后刷新看看。";
  }

  // 浅色 / 樱花 / 海洋主题：承接 matte-apple 的雾面卡面与柔和墨色，
  // 深色面板不再整块压在浅底上，也避开刺眼纯白与霓虹阴影。
  function lightThemeCss() {
    const prefixes = [
      ':root[data-theme="light"] .v09-lp-panel',
      ':root[data-theme="sakura"] .v09-lp-panel',
      ':root[data-theme="ocean"] .v09-lp-panel'
    ];
    function rules(selectors, body) {
      const out = [];
      selectors.forEach(function (sel) {
        prefixes.forEach(function (prefix) { out.push(prefix + sel); });
      });
      return out.join(", ") + " { " + body + " }";
    }
    return [
      rules([""],
        "--v09-lp-bg: #f6f7f9; --v09-lp-card: #f6f7f9; --v09-lp-fg: #1d222c; --v09-lp-accent: #365c91; " +
        "--v09-lp-accent-soft: #5b6472; --v09-lp-line: rgba(29,34,44,0.10); --v09-lp-muted: #5b6472; " +
        "background: linear-gradient(180deg, #f9fafb 0%, #f6f7f9 42%, #eef1f6 100%); " +
        "border-color: rgba(29,34,44,0.10); box-shadow: none; color: #1d222c;"),
      rules([" .v09-lp-title", " .v09-lp-pack-name", " .v09-lp-row-title", " .v09-lp-focus"], "color: #1d222c;"),
      rules([" .v09-lp-sub", " .v09-lp-label", " .v09-lp-meta", " .v09-lp-row-meta", " .v09-lp-empty", " .v09-lp-loading", " .v09-lp-field"], "color: #5b6472;"),
      rules([" .v09-lp-btn"], "background: #f6f7f9; border-color: rgba(29,34,44,0.12); color: #1d222c;"),
      rules([" .v09-lp-btn:hover"], "background: #e9edf3; border-color: rgba(54,92,145,0.34);"),
      rules([" .v09-lp-btn.primary"], "background: #365c91; border-color: #365c91; color: #f4f7fc;"),
      rules([" .v09-lp-btn.primary:hover"], "background: #2c4d7c; border-color: #2c4d7c;"),
      rules([" .v09-lp-tag", " .v09-lp-chip"], "background: #e4ebf6; border-color: rgba(54,92,145,0.24); color: #2f4a70;"),
      rules([" .v09-lp-section"], "border-top-color: rgba(29,34,44,0.10);"),
      rules([" .v09-lp-row"], "border-bottom-color: rgba(29,34,44,0.08);"),
      rules([" .v09-lp-step"], "background: #eef1f6; border-color: rgba(29,34,44,0.10);"),
      rules([" .v09-lp-step.later"], "background: #e4ebf6; border-color: rgba(54,92,145,0.28);"),
      rules([" .v09-lp-arrow"], "color: #365c91;"),
      rules([" .v09-lp-card"], "background: #eef1f6; border-color: rgba(29,34,44,0.10);"),
      rules([" .v09-lp-field input", " .v09-lp-field select", " .v09-lp-field textarea"],
        "background: #f6f7f9; color: #1d222c; border-color: rgba(29,34,44,0.14);"),
      rules([" .v09-lp-field input:focus", " .v09-lp-field select:focus", " .v09-lp-field textarea:focus"],
        "border-color: rgba(54,92,145,0.55);")
    ].join("\n");
  }

  function injectStyles() {
    if (typeof document === "undefined" || !document.head) return;
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement("style");
    style.id = STYLE_ID;
    style.textContent = [
      ".v09-lp-panel {",
      "  --v09-lp-bg: #101115;",
      "  --v09-lp-card: #181a20;",
      "  --v09-lp-fg: #eceef2;",
      "  --v09-lp-accent: #365c91;",
      "  --v09-lp-accent-soft: #7da6db;",
      "  --v09-lp-line: rgba(236,238,242,0.10);",
      "  --v09-lp-muted: rgba(236,238,242,0.62);",
      "  display: flex;",
      "  flex-direction: column;",
      "  gap: 12px;",
      "  padding: 15px 16px;",
      "  border: 1px solid var(--v09-lp-line);",
      "  border-radius: 14px;",
      "  background: linear-gradient(180deg, #1a1c23 0%, var(--v09-lp-card) 22%, var(--v09-lp-bg) 100%);",
      "  color: var(--v09-lp-fg);",
      "  box-shadow: 0 10px 26px rgba(0,0,0,0.18);",
      "  font-size: 13px;",
      "  line-height: 1.6;",
      "}",
      ".v09-lp-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }",
      ".v09-lp-title { font-size: 14px; font-weight: 650; letter-spacing: 0.2px; }",
      ".v09-lp-sub { margin-top: 3px; font-size: 11.5px; color: var(--v09-lp-muted); }",
      ".v09-lp-btn {",
      "  flex: 0 0 auto;",
      "  padding: 5px 11px;",
      "  border-radius: 999px;",
      "  border: 1px solid var(--v09-lp-line);",
      "  background: rgba(236,238,242,0.04);",
      "  color: var(--v09-lp-fg);",
      "  font-size: 12px;",
      "  cursor: pointer;",
      "  transition: background 140ms ease, border-color 140ms ease;",
      "}",
      ".v09-lp-btn:hover { background: rgba(125,166,219,0.12); border-color: rgba(125,166,219,0.42); }",
      ".v09-lp-btn:disabled { opacity: 0.45; cursor: default; }",
      ".v09-lp-btn.primary { background: var(--v09-lp-accent); border-color: var(--v09-lp-accent); color: #f4f7fc; }",
      ".v09-lp-btn.primary:hover { background: #3f6aa5; border-color: #3f6aa5; }",
      ".v09-lp-section { display: flex; flex-direction: column; gap: 6px; padding-top: 9px; border-top: 1px solid var(--v09-lp-line); }",
      ".v09-lp-section:first-of-type { padding-top: 0; border-top: none; }",
      ".v09-lp-label { font-size: 11.5px; letter-spacing: 0.6px; color: var(--v09-lp-muted); }",
      ".v09-lp-focus { margin: 0; font-size: 13.5px; color: var(--v09-lp-fg); }",
      ".v09-lp-tags { display: flex; flex-wrap: wrap; gap: 6px; }",
      ".v09-lp-tag {",
      "  padding: 2px 8px;",
      "  border-radius: 999px;",
      "  border: 1px solid rgba(125,166,219,0.26);",
      "  background: rgba(54,92,145,0.16);",
      "  color: #cfe0f5;",
      "  font-size: 11.5px;",
      "}",
      ".v09-lp-chip {",
      "  padding: 2px 8px;",
      "  border-radius: 999px;",
      "  border: 1px solid rgba(125,166,219,0.26);",
      "  background: rgba(54,92,145,0.16);",
      "  color: #cfe0f5;",
      "  font-size: 11.5px;",
      "}",
      ".v09-lp-row { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; padding: 5px 0; border-bottom: 1px dashed rgba(236,238,242,0.07); }",
      ".v09-lp-row:last-child { border-bottom: none; }",
      ".v09-lp-row-title { color: var(--v09-lp-fg); }",
      ".v09-lp-row-meta { flex: 0 0 auto; font-size: 11.5px; color: var(--v09-lp-muted); }",
      ".v09-lp-empty { margin: 0; font-size: 12px; color: var(--v09-lp-muted); }",
      ".v09-lp-timeline { display: flex; flex-direction: column; gap: 6px; }",
      ".v09-lp-step { padding: 9px 11px; border-radius: 11px; border: 1px solid var(--v09-lp-line); background: rgba(236,238,242,0.03); }",
      ".v09-lp-step.later { border-color: rgba(125,166,219,0.34); background: rgba(54,92,145,0.14); }",
      ".v09-lp-step-label { font-size: 11px; letter-spacing: 0.5px; color: var(--v09-lp-muted); }",
      ".v09-lp-step p { margin: 4px 0 0; color: var(--v09-lp-fg); }",
      ".v09-lp-arrow { font-size: 11.5px; color: var(--v09-lp-accent-soft); padding-left: 2px; }",
      ".v09-lp-meta { font-size: 11.5px; color: var(--v09-lp-muted); }",
      ".v09-lp-card { padding: 11px 12px; border: 1px solid var(--v09-lp-line); border-radius: 12px; background: rgba(236,238,242,0.028); display: flex; flex-direction: column; gap: 7px; }",
      ".v09-lp-card-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; }",
      ".v09-lp-pack-name { font-size: 15px; font-weight: 650; }",
      ".v09-lp-fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 8px; }",
      ".v09-lp-field { display: flex; flex-direction: column; gap: 3px; font-size: 11.5px; color: var(--v09-lp-muted); }",
      ".v09-lp-field input, .v09-lp-field select {",
      "  height: 28px;",
      "  padding: 0 9px;",
      "  border-radius: 8px;",
      "  border: 1px solid var(--v09-lp-line);",
      "  background: rgba(16,17,21,0.72);",
      "  color: var(--v09-lp-fg);",
      "  font-size: 12.5px;",
      "  outline: none;",
      "}",
      ".v09-lp-field input:focus, .v09-lp-field select:focus { border-color: rgba(125,166,219,0.6); }",
      ".v09-lp-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }",
      ".v09-lp-loading { margin: 0; font-size: 12px; color: var(--v09-lp-muted); }",
      ".v09-lp-fallback-host { margin: 12px 0; }",
      "@media (prefers-reduced-motion: reduce) { .v09-lp-btn { transition: none; } }"
    ].join("\n") + "\n" + lightThemeCss();
    document.head.appendChild(style);
  }

  function isVisible(el) {
    if (!el || !el.isConnected) return false;
    try {
      return el.getClientRects().length > 0 && el.offsetParent !== null;
    } catch (e) {
      return false;
    }
  }

  function socialParent() {
    return document.getElementById("wsec-social");
  }

  function notesParent() {
    return document.querySelector("#wsec-notes .bento-stack") || document.getElementById("wsec-notes");
  }

  function identityParent() {
    return document.getElementById("ssec-identity");
  }

  function ensureHost(id, parentFn) {
    let host = document.getElementById(id);
    if (host && host.isConnected) return host;
    if (!host) {
      host = document.createElement("div");
      host.id = id;
      host.className = "v09-lp-host";
    }
    const parent = parentFn ? parentFn() : null;
    if (parent) parent.appendChild(host);
    return host.isConnected ? host : null;
  }

  function panelHead(title, sub) {
    return '<div class="v09-lp-head"><div>' +
      '<div class="v09-lp-title">' + esc(title) + '</div>' +
      (sub ? ('<div class="v09-lp-sub">' + esc(sub) + '</div>') : '') +
      '</div><button class="v09-lp-btn" type="button" data-v09-lp-refresh="1">刷新</button></div>';
  }

  function loadingHtml(title, line) {
    return '<div class="v09-lp-panel"><div class="v09-lp-head"><div>' +
      '<div class="v09-lp-title">' + esc(title) + '</div>' +
      '</div></div>' +
      '<p class="v09-lp-loading">' + esc(line || "正在翻看…") + '</p></div>';
  }

  function unpack(doc, key) {
    if (!doc) return {};
    const direct = asObj(doc[key]);
    if (direct) return direct;
    const data = asObj(doc.data);
    if (data) {
      const nested = asObj(data[key]);
      if (nested) return nested;
      return data;
    }
    return {};
  }

  function hiddenRow(row) {
    if (!row || typeof row !== "object") return true;
    if (row.private_only === true) return true;
    const vis = String(row.visibility || "").toUpperCase();
    if (vis === "SUBJECT_ONLY") return true;
    if (row.shared_with_partner === false) return true;
    if (String(row.status || "").toUpperCase() === "SOURCE_WITHDRAWN") return true;
    return false;
  }

  function cleanRows(value) {
    if (!Array.isArray(value)) return [];
    return value.filter(function (row) { return !hiddenRow(row); });
  }

  function collectList(root, keys) {
    if (!root) return [];
    for (let i = 0; i < keys.length; i += 1) {
      const rows = cleanRows(root[keys[i]]);
      if (rows.length) return rows;
    }
    return [];
  }

  function rowTitle(row) {
    return firstString(row, ["title_cn", "title", "summary_cn", "summary", "text_cn", "text", "label_cn", "label", "name_cn", "name"]) || "";
  }

  function rowWhen(row) {
    return firstString(row, ["due_cn", "due_at", "due_date", "deadline_cn", "deadline_at", "when_cn", "window_cn", "time_cn", "at_cn"]) || "";
  }

  function rowStatus(row) {
    const raw = firstString(row, ["status_cn", "status", "state", "decision"]) || "";
    if (!raw) return "";
    const key = raw.toUpperCase().replace(/[\s-]+/g, "_");
    if (STATUS_CN[key]) return STATUS_CN[key];
    if (/^[A-Z0-9_]+$/.test(raw)) return "";
    return raw;
  }

  function isDeferredRow(row) {
    if (row.chose_to_defer === true || row.deferred === true) return true;
    const raw = (firstString(row, ["status", "decision", "state"]) || "").toUpperCase();
    return /DEFER|POSTPON|SNOOZ|LATER|PUT_OFF|HOLD_OFF/.test(raw);
  }

  function rowsHtml(rows, emptyText, limit) {
    if (!rows.length) return '<p class="v09-lp-empty">' + esc(emptyText) + '</p>';
    const max = limit || 4;
    return rows.slice(0, max).map(function (row) {
      const title = rowTitle(row) || "一项安排";
      const meta = [rowWhen(row), rowStatus(row)].filter(Boolean).join(" · ");
      return '<div class="v09-lp-row"><span class="v09-lp-row-title">' + esc(title) + '</span>' +
        (meta ? ('<span class="v09-lp-row-meta">' + esc(meta) + '</span>') : '') + '</div>';
    }).join("");
  }

  function scheduleFrom(tension) {
    const base = asObj(tension.today_schedule) || {};
    const sc = asObj(tension.schedule) || {};
    const merged = {};
    Object.keys(base).forEach(function (k) { merged[k] = base[k]; });
    Object.keys(sc).forEach(function (k) { merged[k] = sc[k]; });
    return merged;
  }

  function rhythmLines(rhythm, schedule) {
    const lines = [];
    const rr = asObj(rhythm.reply_rhythm) || {};
    const pace = String(rr.pace_mode || rr.mode || "").toLowerCase();
    if (PACE_CN[pace]) lines.push(PACE_CN[pace]);
    const away = num(rr.away_delay_minutes || rr.away_delay_min);
    if (away > 0) lines.push("忙起来或出门时，常常 " + away + " 分钟后才回");
    const quiet = asObj(rhythm.quiet_hours) || asObj(rr.quiet_hours) || asObj(schedule.quiet_hours) || {};
    const qStart = firstString(rr, ["quiet_hours_start", "quiet_start_hhmm"]) ||
      firstString(rhythm, ["quiet_hours_start", "quiet_start_hhmm"]) ||
      firstString(quiet, ["start", "start_hhmm", "from"]);
    const qEnd = firstString(rr, ["quiet_hours_end", "quiet_end_hhmm"]) ||
      firstString(rhythm, ["quiet_hours_end", "quiet_end_hhmm"]) ||
      firstString(quiet, ["end", "end_hhmm", "to"]);
    if (qStart && qEnd) lines.push("夜里 " + qStart + " 到 " + qEnd + " 是安静时段，不催");
    if (rhythm.quiet_hours_active === true) lines.push("眼下正在安静时段，消息会先轻轻放着");
    const threads = asObj(rhythm.topic_threads) || {};
    const held = cleanRows(threads.held_threads);
    if (held.length) lines.push("心里还挂着 " + held.length + " 段没聊完的话");
    return lines;
  }

  function renderSchedule(host) {
    const pack = cache.schedule || {};
    const etDoc = pack.et;
    const arDoc = pack.ar;
    const tension = unpack(etDoc, "tension");
    const rhythm = unpack(arDoc, "rhythm");
    const supported = !!(etDoc && etDoc.supported !== false) || !!(arDoc && arDoc.supported !== false);
    const offline = (!etDoc && !arDoc) || (!supported && !tension.schedule && !asObj(rhythm.reply_rhythm));

    let html = '<div class="v09-lp-panel" data-v09-lp-panel="ch39">' +
      panelHead("今日日程与手头安排", "只看 TA 愿意摊开的忙闲与节律");

    if (offline) {
      const reason = reasonText(etDoc) || reasonText(arDoc) || "这一会儿没连上日常节律，稍后刷新再看看。";
      html += '<div class="v09-lp-section"><p class="v09-lp-empty">' + esc(reason) + '</p></div></div>';
      host.innerHTML = html;
      bindRefresh(host, function () { loadSchedule(true); });
      return;
    }

    const schedule = scheduleFrom(tension);
    const focus = firstString(schedule, ["focus_cn", "current_focus_cn", "now_cn", "activity_cn", "today_cn", "summary_cn", "load_label_cn", "busy_label_cn", "state_cn", "status_cn"]);
    const loadLevel = firstString(schedule, ["load_level_cn", "busy_level_cn", "load_cn", "density_cn"]);
    let busyTag = "";
    if (typeof schedule.busy === "boolean") busyTag = schedule.busy ? "此刻正忙" : "此刻有空";
    const tagBits = [];
    if (busyTag) tagBits.push(busyTag);
    if (loadLevel) tagBits.push(loadLevel);

    const obligationsRaw = collectList(schedule, ["visible_obligations", "shared_obligations", "today_obligations", "open_obligations", "obligations"])
      .concat(collectList(tension, ["visible_obligations", "shared_obligations", "open_obligations", "obligations"]));
    const deadlinesRaw = collectList(schedule, ["visible_deadlines", "shared_deadlines", "upcoming_deadlines", "deadlines"])
      .concat(collectList(tension, ["visible_deadlines", "upcoming_deadlines", "deadlines"]));

    const obligations = [];
    const deadlines = [];
    const deferred = [];
    const seen = {};
    obligationsRaw.forEach(function (row) {
      const key = rowTitle(row) + "|" + rowWhen(row);
      if (seen[key]) return;
      seen[key] = 1;
      if (isDeferredRow(row)) deferred.push(row);
      else obligations.push(row);
    });
    deadlinesRaw.forEach(function (row) {
      const key = rowTitle(row) + "|" + rowWhen(row);
      if (seen[key]) return;
      seen[key] = 1;
      if (isDeferredRow(row)) deferred.push(row);
      else deadlines.push(row);
    });

    const obCount = obligations.length || firstCount(schedule, ["obligation_count", "open_obligation_count", "pending_obligation_count", "pending_count"]);
    const dlCount = deadlines.length || firstCount(schedule, ["deadline_count", "upcoming_deadline_count", "due_soon_count"]);
    const dfCount = deferred.length || firstCount(schedule, ["deferred_count", "postponed_count", "chose_to_defer_count"]);
    const nextDue = firstString(schedule, ["next_due_cn", "next_deadline_cn", "next_due_at", "next_deadline_at"]);

    html += '<div class="v09-lp-section"><div class="v09-lp-label">今天的状态</div>' +
      '<p class="v09-lp-focus">' + esc(focus || "按自己的节奏过日子，没有特别对外说明的安排。") + '</p>' +
      (tagBits.length ? ('<div class="v09-lp-tags">' + tagBits.map(function (t) { return '<span class="v09-lp-tag">' + esc(t) + '</span>'; }).join("") + '</div>') : '') +
      '</div>';

    let obLine = "";
    if (obCount > 0) obLine = "手头摊开 " + obCount + " 项安排";
    if (dlCount > 0) obLine += (obLine ? "，" : "") + "有 " + dlCount + " 件快到期的提醒";
    if (nextDue) obLine += (obLine ? "，" : "") + "最近一件在 " + nextDue;
    if (obLine) {
      html += '<div class="v09-lp-section"><div class="v09-lp-label">手头安排</div>' +
        '<p class="v09-lp-focus">' + esc(obLine) + '</p>' +
        rowsHtml(obligations, "", 3) +
        '</div>';
    } else {
      html += '<div class="v09-lp-section"><div class="v09-lp-label">手头安排</div>' +
        rowsHtml(obligations, "今天没有摊开的手头安排，细项留给 TA 自己安排。", 4) + '</div>';
    }

    html += '<div class="v09-lp-section"><div class="v09-lp-label">到期提醒</div>' +
      rowsHtml(deadlines, "近几天没有对外说明的到期提醒。", 4) + '</div>';

    if (dfCount > 0 || deferred.length) {
      html += '<div class="v09-lp-section"><div class="v09-lp-label">先缓一缓</div>' +
        (dfCount > 0 && !deferred.length ? ('<p class="v09-lp-focus">有 ' + dfCount + ' 项被 TA 自己决定先放一放，细节不必追问。</p>') : '') +
        rowsHtml(deferred, "暂时没有决定缓一缓的安排。", 3) + '</div>';
    }

    const rLines = rhythmLines(rhythm, schedule);
    html += '<div class="v09-lp-section"><div class="v09-lp-label">今天的节律</div>' +
      (rLines.length
        ? ('<div class="v09-lp-tags">' + rLines.map(function (t) { return '<span class="v09-lp-tag">' + esc(t) + '</span>'; }).join("") + '</div>')
        : '<p class="v09-lp-empty">还没有特意调整过节律，就按自然节奏来。</p>') +
      '</div></div>';

    host.innerHTML = html;
    bindRefresh(host, function () { loadSchedule(true); });
  }

  function bindRefresh(host, fn) {
    host.querySelectorAll("[data-v09-lp-refresh]").forEach(function (btn) {
      btn.addEventListener("click", fn);
    });
  }

  function stanceRows(containment) {
    const sr = asObj(containment.stance_revisions) || containment;
    const groups = [sr.current_stances, sr.stale_stances, sr.lineage_history, sr.stances, sr.revisions, sr.history];
    const out = [];
    const seen = {};
    function add(row, depth) {
      if (!row || typeof row !== "object" || Array.isArray(row) || depth > 3) return;
      if (hiddenRow(row)) return;
      const id = firstString(row, ["stance_id", "revision_id", "id", "entry_id"]) || (rowTitle(row) + "|" + firstString(row, ["updated_at", "created_at"]));
      if (id && seen[id]) return;
      if (id) seen[id] = 1;
      out.push(row);
      [row.revisions, row.history, row.lineage, row.revision_chain].forEach(function (nested) {
        if (Array.isArray(nested)) nested.forEach(function (child) { add(child, depth + 1); });
      });
    }
    groups.forEach(function (group) {
      if (Array.isArray(group)) group.forEach(function (row) { add(row, 0); });
    });
    return out;
  }

  function stanceOldText(row) {
    return firstString(row, ["previous_text", "old_text", "before_cn", "previous_cn", "original_text", "superseded_text", "prior_text"]) || "";
  }

  function stanceNewText(row) {
    return firstString(row, ["text", "new_text", "after_cn", "revised_text", "statement_cn", "current_text", "summary_cn"]) || "";
  }

  function stanceTopic(row) {
    const facet = firstString(row, ["facet_cn", "facet", "topic_cn", "topic", "subject_cn", "subject"]);
    const title = firstString(row, ["title_cn", "title"]);
    return title || facet || "一处看法";
  }

  function stanceSource(row) {
    return firstString(row, ["source_ref", "source_page", "page_ref", "note_ref", "artifact_title", "book_title", "place_cn", "source_cn"]) || "";
  }

  function stanceCard(row) {
    const topic = stanceTopic(row);
    const oldText = stanceOldText(row);
    const newText = stanceNewText(row);
    const src = stanceSource(row);
    const superseded = firstString(row, ["superseded_by", "superseded_by_id", "replaced_by"]);
    const footnote = [src ? ("出处：" + src) : "", superseded ? "后来又有新的重读接上" : ""].filter(Boolean).join(" · ");
    let body = "";
    if (oldText && newText && oldText !== newText) {
      body = '<div class="v09-lp-timeline">' +
        '<div class="v09-lp-step"><span class="v09-lp-step-label">早先想法</span><p>' + esc(oldText) + '</p></div>' +
        '<div class="v09-lp-arrow">后来重新读过，改成了下面这样</div>' +
        '<div class="v09-lp-step later"><span class="v09-lp-step-label">后来修订</span><p>' + esc(newText) + '</p></div>' +
        '</div>';
    } else {
      body = '<div class="v09-lp-step"><span class="v09-lp-step-label">当前看法</span><p>' +
        esc(newText || oldText || "还没有写下具体内容") + '</p></div>';
    }
    return '<div class="v09-lp-card"><div class="v09-lp-card-head">' +
      '<span class="v09-lp-row-title">' + esc(topic) + '</span>' +
      (rowStatus(row) ? ('<span class="v09-lp-row-meta">' + esc(rowStatus(row)) + '</span>') : '') +
      '</div>' + body +
      (footnote ? ('<div class="v09-lp-meta">' + esc(footnote) + '</div>') : '') +
      '</div>';
  }

  function renderStance(host) {
    const doc = cache.stance;
    const containment = doc ? (asObj(doc.containment) || unpack(doc, "containment")) : {};
    const rows = stanceRows(containment || {});
    let html = '<div class="v09-lp-panel" data-v09-lp-panel="ch30">' +
      panelHead("重读时的看法变化", "早先想法 -> 后来修订，只留 TA 愿意共享的那部分");

    if (!doc || (doc.supported === false && !rows.length)) {
      const reason = reasonText(doc) || "这一会儿没连上看法记录，稍后刷新再看看。";
      html += '<div class="v09-lp-section"><p class="v09-lp-empty">' + esc(reason) + '</p></div></div>';
      host.innerHTML = html;
      bindRefresh(host, function () { loadStance(true); });
      return;
    }

    if (!rows.length) {
      html += '<div class="v09-lp-section"><p class="v09-lp-empty">还没有重读改口的新记录</p>' +
        '<p class="v09-lp-meta">等下一次重读时心里的分寸变了，这里会自己长出来。</p></div></div>';
      host.innerHTML = html;
      bindRefresh(host, function () { loadStance(true); });
      return;
    }

    const revised = rows.filter(function (row) { return stanceOldText(row) && stanceNewText(row) && stanceOldText(row) !== stanceNewText(row); });
    const current = rows.filter(function (row) { return revised.indexOf(row) < 0; });
    const ordered = revised.concat(current);

    html += '<div class="v09-lp-section"><div class="v09-lp-label">看法与出处</div>' +
      ordered.slice(0, 6).map(stanceCard).join("") + '</div></div>';
    host.innerHTML = html;
    bindRefresh(host, function () { loadStance(true); });
  }

  function packRoot(doc) {
    if (!doc) return {};
    const cp = asObj(doc.character_pack);
    if (cp) return cp;
    const data = asObj(doc.data);
    if (data) {
      const nested = asObj(data.character_pack);
      return nested || data;
    }
    return doc;
  }

  function stringList(value) {
    if (Array.isArray(value)) {
      return value.map(function (item) {
        if (typeof item === "string") return item.trim();
        if (item && typeof item === "object") {
          return firstString(item, ["label_cn", "label", "name_cn", "name", "trait_cn", "trait", "text_cn", "text"]);
        }
        return "";
      }).filter(Boolean).slice(0, 8);
    }
    if (typeof value === "string" && value.trim()) {
      return value.split(/[、,，;；]/).map(function (s) { return s.trim(); }).filter(Boolean).slice(0, 8);
    }
    return [];
  }

  function lifeStageText(raw) {
    const key = String(raw || "").trim();
    if (!key) return "";
    const low = key.toLowerCase();
    if (LIFE_STAGE_CN[low]) return LIFE_STAGE_CN[low];
    if (/^[a-z0-9_]+$/.test(key)) return "按自己的设定过日子";
    return key;
  }

  function readPresets(root, active) {
    const sources = [root.presets, root.available_presets, root.pack_presets, active.presets, active.available_presets];
    let raw = null;
    for (let i = 0; i < sources.length; i += 1) {
      const cand = sources[i];
      if (Array.isArray(cand) && cand.length) { raw = cand; break; }
      if (cand && typeof cand === "object" && !Array.isArray(cand) && Object.keys(cand).length) { raw = cand; break; }
    }
    if (!raw) return [];
    const out = [];
    if (Array.isArray(raw)) {
      raw.forEach(function (item) {
        if (typeof item === "string" && item.trim()) {
          out.push({ id: item.trim(), label: item.trim() });
          return;
        }
        if (item && typeof item === "object") {
          const id = firstString(item, ["preset_id", "id", "key", "pack_id"]);
          if (!id) return;
          const label = firstString(item, ["label_cn", "label", "name_cn", "name", "display_name", "title_cn", "title"]) || id;
          out.push({ id: id, label: label });
        }
      });
    } else {
      Object.keys(raw).forEach(function (key) {
        const val = raw[key];
        if (typeof val === "string" && val.trim()) out.push({ id: key, label: val.trim() });
        else if (val && typeof val === "object") {
          const label = firstString(val, ["label_cn", "label", "name_cn", "name", "display_name"]) || key;
          out.push({ id: key, label: label });
        }
      });
    }
    return out.slice(0, 12);
  }

  function renderPack(host) {
    const doc = cache.pack;
    const root = packRoot(doc);
    const activePackObj = asObj(root.active_pack) || asObj(root.pack);
    const active = activePackObj || root || {};
    const persona = asObj(active.persona) || asObj(root.persona) || {};
    const hasPack = !!activePackObj ||
      !!(firstString(active, ["display_name", "name", "pack_id"]) || asObj(active.persona));

    let html = '<div class="v09-lp-panel" data-v09-lp-panel="ch38">' +
      panelHead("角色性格包与偏好设置", "改的是称呼与相处偏好，不会碰任何隐私底线");

    if (!doc || doc.ok === false || doc.supported === false || !hasPack) {
      const reason = doc ? (reasonText(doc) || "此刻没连上角色包，稍后刷新再看看。") : "这一会儿没连上角色包，稍后刷新再看看。";
      html += '<div class="v09-lp-section"><p class="v09-lp-empty">' + esc(reason) + '</p></div></div>';
      host.innerHTML = html;
      bindRefresh(host, function () { loadPack(true); });
      return;
    }

    const rawName = firstString(active, ["display_name", "name", "name_cn"]) || firstString(root, ["display_name"]);
    const displayName = rawName || "未命名角色包";
    const pronouns = firstString(active, ["pronouns", "pronoun", "self_reference"]);
    const packID = firstString(active, ["pack_id", "preset_id", "id"]);
    const stage = lifeStageText(firstString(active, ["life_stage", "age_stage"]) || firstString(persona, ["life_stage", "age_stage"]));
    const traits = stringList(persona.traits || persona.personality_traits || active.traits || active.personality || persona.keywords);
    const tone = firstString(persona, ["tone_cn", "tone", "voice_cn", "speaking_style_cn", "register_cn"]) ||
      stringList(persona.speaking_habits || active.speaking_habits).join("、");
    const callYou = stringList(active.subject_calls_user || persona.subject_calls_user);
    const youCall = stringList(active.user_calls_subject || persona.user_calls_subject);

    const tags = [];
    if (pronouns) tags.push("自称：" + pronouns);
    if (stage) tags.push("生活阶段：" + stage);
    if (tone) tags.push("说话风格：" + tone);

    html += '<div class="v09-lp-section"><div class="v09-lp-card">' +
      '<div class="v09-lp-card-head"><div>' +
      '<div class="v09-lp-pack-name">' + esc(displayName) + '</div>' +
      (packID ? ('<div class="v09-lp-meta">当前角色包：' + esc(packID) + '</div>') : '') +
      '</div></div>' +
      (tags.length ? ('<div class="v09-lp-tags">' + tags.map(function (t) { return '<span class="v09-lp-tag">' + esc(t) + '</span>'; }).join("") + '</div>') : '') +
      (traits.length ? ('<div class="v09-lp-tags">' + traits.map(function (t) { return '<span class="v09-lp-tag">' + esc(t) + '</span>'; }).join("") + '</div>') : '') +
      '</div></div>';

    html += '<div class="v09-lp-section"><div class="v09-lp-label">可改的称呼与偏好</div>' +
      '<div class="v09-lp-fields">' +
      '<label class="v09-lp-field">显示名<input type="text" id="v09LpPackName" maxlength="40" value="' + esc(rawName) + '" placeholder="比如：晴"></label>' +
      '<label class="v09-lp-field">自称与代词<input type="text" id="v09LpPackPron" maxlength="16" value="' + esc(pronouns) + '" placeholder="按角色自己的习惯"></label>' +
      '<label class="v09-lp-field">TA 平时怎么叫你（多个用顿号隔开）<input type="text" id="v09LpPackCallYou" maxlength="80" value="' + esc(callYou.join("、")) + '" placeholder="比如：你、喂"></label>' +
      '<label class="v09-lp-field">你平时怎么叫 TA（多个用顿号隔开）<input type="text" id="v09LpPackYouCall" maxlength="80" value="' + esc(youCall.join("、")) + '" placeholder="比如：阿晴"></label>' +
      '</div>' +
      '<div class="v09-lp-actions" style="margin-top:8px">' +
      '<button class="v09-lp-btn primary" type="button" data-v09-lp-save="1">保存这些偏好</button>' +
      '<span class="v09-lp-meta">只改显示层，不动私密记忆与安全边界。</span>' +
      '</div></div>';

    const presets = readPresets(root, active);
    html += '<div class="v09-lp-section"><div class="v09-lp-label">角色包预设</div>';
    if (presets.length) {
      const currentID = firstString(active, ["preset_id", "pack_id", "id"]);
      html += '<div class="v09-lp-fields" style="grid-template-columns:minmax(180px,1fr) auto">' +
        '<label class="v09-lp-field">切换预设<select id="v09LpPackPreset">' +
        presets.map(function (p) {
          return '<option value="' + esc(p.id) + '"' + (p.id === currentID ? " selected" : "") + '>' + esc(p.label) + '</option>';
        }).join("") +
        '</select></label>' +
        '<div class="v09-lp-actions" style="align-self:end"><button class="v09-lp-btn" type="button" data-v09-lp-preset="1">换到这个预设</button></div>' +
        '</div><p class="v09-lp-meta">切换会替换当前角色包，想保留就先导出一份。</p>';
    } else {
      html += '<p class="v09-lp-empty">当前环境没有返回可切换的预设，只微调称呼就好。</p>';
    }
    html += '</div>';

    html += '<div class="v09-lp-section"><div class="v09-lp-label">带走一份</div>' +
      '<div class="v09-lp-actions">' +
      '<button class="v09-lp-btn" type="button" data-v09-lp-export="1">导出角色包 JSON</button>' +
      '<span class="v09-lp-meta">导出的文件不包含任何私人备忘与安全凭据。</span>' +
      '</div></div></div>';

    host.innerHTML = html;
    bindRefresh(host, function () { loadPack(true); });

    const saveBtn = host.querySelector("[data-v09-lp-save]");
    if (saveBtn) saveBtn.addEventListener("click", function () { savePack(host, saveBtn); });

    const presetBtn = host.querySelector("[data-v09-lp-preset]");
    if (presetBtn) presetBtn.addEventListener("click", function () { switchPreset(host, presetBtn); });

    const exportBtn = host.querySelector("[data-v09-lp-export]");
    if (exportBtn) exportBtn.addEventListener("click", function () { exportPack(exportBtn); });
  }

  function splitCalls(text) {
    return String(text || "").split(/[、,，;；]+/).map(function (s) { return s.trim(); }).filter(Boolean).slice(0, 8);
  }

  async function savePack(host, btn) {
    const nameEl = host.querySelector("#v09LpPackName");
    const pronEl = host.querySelector("#v09LpPackPron");
    const callYouEl = host.querySelector("#v09LpPackCallYou");
    const youCallEl = host.querySelector("#v09LpPackYouCall");
    const payload = { op: "update_identity" };
    const name = nameEl ? nameEl.value.trim() : "";
    const pron = pronEl ? pronEl.value.trim() : "";
    const callYou = splitCalls(callYouEl ? callYouEl.value : "");
    const youCall = splitCalls(youCallEl ? youCallEl.value : "");
    if (name) payload.display_name = name;
    if (pron) payload.pronouns = pron;
    if (callYou.length) payload.subject_calls_user = callYou;
    if (youCall.length) payload.user_calls_subject = youCall;
    if (Object.keys(payload).length <= 1) {
      toast("先写一项想改的称呼");
      return;
    }
    btn.disabled = true;
    try {
      const res = await postJSON(API_PACK, payload);
      if (res && res.ok) {
        toast("已经换成新的称呼与偏好了", "ok");
        await loadPack(true);
        document.dispatchEvent(new CustomEvent("nyairo:v05-identity-updated", { detail: { source: "v09-living-panels" } }));
      } else {
        toast((res && (res.reason || res.reason_code)) || "这次没保存上，稍后再试");
      }
    } catch (e) {
      const reason = e && e.payload && (e.payload.reason || e.payload.reason_code);
      toast(reason || "这次没保存上，稍后再试");
    } finally {
      btn.disabled = false;
    }
  }

  async function switchPreset(host, btn) {
    const sel = host.querySelector("#v09LpPackPreset");
    const presetID = sel ? String(sel.value || "").trim() : "";
    if (!presetID) {
      toast("先选一个预设");
      return;
    }
    btn.disabled = true;
    try {
      const res = await postJSON(API_PACK, { op: "select_preset", preset_id: presetID });
      if (res && res.ok) {
        toast("已经换到新的角色包预设", "ok");
        await loadPack(true);
        document.dispatchEvent(new CustomEvent("nyairo:v05-identity-updated", { detail: { source: "v09-living-panels" } }));
      } else {
        toast((res && (res.reason || res.reason_code)) || "这个预设暂时换不过去");
      }
    } catch (e) {
      const reason = e && e.payload && (e.payload.reason || e.payload.reason_code);
      toast(reason || "这个预设暂时换不过去");
    } finally {
      btn.disabled = false;
    }
  }

  async function exportPack(btn) {
    btn.disabled = true;
    try {
      const res = await postJSON(API_PACK, { op: "export_pack" });
      const text = res && typeof res.pack_json === "string" && res.pack_json.trim()
        ? res.pack_json
        : (res && (res.pack || res.exportable_pack) ? JSON.stringify(res.pack || res.exportable_pack, null, 2) : "");
      if (!res || !res.ok || !text) {
        toast((res && (res.reason || res.reason_code)) || "当前没有可导出的角色包");
        return;
      }
      const filename = firstString(res, ["filename"]) || "character.pack.json";
      const blob = new Blob([text], { type: "application/json;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = filename;
      document.body.appendChild(link);
      link.click();
      link.remove();
      setTimeout(function () { URL.revokeObjectURL(url); }, 1500);
      toast("角色包 JSON 已经导出", "ok");
    } catch (e) {
      const reason = e && e.payload && (e.payload.reason || e.payload.reason_code);
      toast(reason || "当前没有可导出的角色包");
    } finally {
      btn.disabled = false;
    }
  }

  async function loadSchedule(force) {
    const host = ensureHost(HOST_SCHEDULE, socialParent);
    if (!host) return;
    if (busy.schedule) return;
    if (!force && Date.now() - state.scheduleAt < TTL_MS) {
      renderSchedule(host);
      return;
    }
    busy.schedule = true;
    host.innerHTML = loadingHtml("今日日程与手头安排", "正在翻看今天的安排…");
    try {
      const results = await Promise.all([
        getJSON(API_TENSION).catch(function () { return null; }),
        getJSON(API_RHYTHM).catch(function () { return null; })
      ]);
      cache.schedule = { et: results[0], ar: results[1] };
      state.scheduleAt = Date.now();
    } catch (e) {
      cache.schedule = cache.schedule || { et: null, ar: null };
      state.scheduleAt = Date.now();
    }
    busy.schedule = false;
    renderSchedule(host);
  }

  async function loadStance(force) {
    const host = ensureHost(HOST_STANCE, notesParent);
    if (!host) return;
    if (busy.stance) return;
    if (!force && Date.now() - state.stanceAt < TTL_MS) {
      renderStance(host);
      return;
    }
    busy.stance = true;
    host.innerHTML = loadingHtml("重读时的看法变化", "正在翻看旧日重读的痕迹…");
    try {
      cache.stance = await getJSON(API_STANCE).catch(function () { return null; });
      state.stanceAt = Date.now();
    } catch (e) {
      state.stanceAt = Date.now();
    }
    busy.stance = false;
    renderStance(host);
  }

  function packEditorFocused() {
    if (typeof document === "undefined" || !document.activeElement) return false;
    const host = document.getElementById(HOST_PACK);
    if (!host || !host.contains(document.activeElement)) return false;
    const tag = String(document.activeElement.tagName || "").toUpperCase();
    return tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA";
  }

  async function loadPack(force) {
    const host = ensureHost(HOST_PACK, identityParent);
    if (!host) return;
    if (busy.pack) return;
    if (!force && packEditorFocused()) return;
    if (!force && Date.now() - state.packAt < TTL_MS) {
      renderPack(host);
      return;
    }
    busy.pack = true;
    host.innerHTML = loadingHtml("角色性格包与偏好设置", "正在整理角色包…");
    try {
      cache.pack = await getJSON(API_PACK).catch(function () { return null; });
      state.packAt = Date.now();
    } catch (e) {
      state.packAt = Date.now();
    }
    busy.pack = false;
    renderPack(host);
  }

  function tick() {
    if (typeof document === "undefined") return;
    if (document.visibilityState === "hidden") return;
    const sHost = ensureHost(HOST_SCHEDULE, socialParent);
    if (isVisible(sHost) && Date.now() - state.scheduleAt > TTL_MS) loadSchedule(false);
    const tHost = ensureHost(HOST_STANCE, notesParent);
    if (isVisible(tHost) && Date.now() - state.stanceAt > TTL_MS) loadStance(false);
    const pHost = ensureHost(HOST_PACK, identityParent);
    if (isVisible(pHost) && !packEditorFocused() && Date.now() - state.packAt > TTL_MS) loadPack(false);
  }

  const observers = [];

  function watchHost(host, cb) {
    if (!host || host.dataset.v09LpWatched === "1") return;
    host.dataset.v09LpWatched = "1";
    if (!("IntersectionObserver" in global)) return;
    try {
      const io = new IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          if (entry.isIntersecting) cb();
        });
      }, { threshold: 0.05 });
      io.observe(host);
      observers.push(io);
    } catch (e) {}
  }

  function attachObservers() {
    const sHost = ensureHost(HOST_SCHEDULE, socialParent);
    watchHost(sHost, function () { if (Date.now() - state.scheduleAt > TTL_MS) loadSchedule(false); });
    const tHost = ensureHost(HOST_STANCE, notesParent);
    watchHost(tHost, function () { if (Date.now() - state.stanceAt > TTL_MS) loadStance(false); });
    const pHost = ensureHost(HOST_PACK, identityParent);
    watchHost(pHost, function () { if (!packEditorFocused() && Date.now() - state.packAt > TTL_MS) loadPack(false); });
  }

  const api = {
    __loaded: true,
    refresh: function () {
      state.scheduleAt = 0;
      state.stanceAt = 0;
      state.packAt = 0;
      tick();
    },
    loadSchedule: function () { return loadSchedule(true); },
    loadStance: function () { return loadStance(true); },
    loadPack: function () { return loadPack(true); }
  };

  function init() {
    if (global.NyairoV09LivingPanels && global.NyairoV09LivingPanels.__loaded) return;
    injectStyles();
    attachObservers();
    global.NyairoV09LivingPanels = api;
    document.addEventListener("click", function () { setTimeout(tick, 90); }, true);
    document.addEventListener("nyairo:v05-identity-updated", function (event) {
      const source = event && event.detail && event.detail.source;
      state.packAt = 0;
      if (source === "v09-living-panels") return;
      const host = ensureHost(HOST_PACK, identityParent);
      if (isVisible(host)) loadPack(true);
    });
    setInterval(tick, 20000);
    setTimeout(tick, 600);
  }

  if (typeof document === "undefined") return;
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})(window);
