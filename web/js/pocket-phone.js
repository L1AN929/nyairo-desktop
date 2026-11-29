(function () {
  "use strict";

  let phoneOpen = false;
  let activeTab = "mailbox";
  let lanternLayer = "then_only";
  const cache = {};
  let fetchReqSeq = 0;
  let renderSeq = 0;
  // 每个书页标签的轻量 TTL 与在途标记：短时间内重复点开同一页时不重复打后端，
  // 真正需要强制刷新时传 force = true 绕过。
  const TAB_TTL_MS = 8000;
  const tabFetchedAt = {};
  const inFlightTabs = {};
  let huxActionEpoch = 0;
  let lastStageBadge = "";
  let lastProactiveUnread = 0;

  const RUNTIME_MODE_CN = {
    NORMAL: "常规",
    REDUCED: "轻度节流",
    LOW_BUDGET: "省电小步",
    LOW_BUDGET_CONSERVATION: "省电 10% 小步",
    CONSERVATION: "省电小步",
    DORMANT: "安静休眠",
    DORMANT_NO_COGNITION: "安静休眠"
  };

  function formatRuntimeModeCN(raw) {
    const key = String(raw || "NORMAL").trim().toUpperCase();
    return RUNTIME_MODE_CN[key] || "常规";
  }

  function syncPhoneFabLabel() {
    const fabBtn = $("btnV05PocketPhone");
    if (!fabBtn) return;
    if (lastProactiveUnread > 0) {
      fabBtn.textContent = "随身小手机 · " + lastProactiveUnread + " 条新提醒";
      return;
    }
    if (lastStageBadge) {
      fabBtn.textContent = "随身小手机 · " + lastStageBadge;
    }
  }

  function idName() {
    if (typeof window.getIdentityName === "function") return window.getIdentityName();
    return (window.Ident && window.Ident.name) || "TA";
  }

  function idPron() {
    if (typeof window.subjectPronoun === "function") return window.subjectPronoun();
    return (window.Ident && window.Ident.pronoun) || "TA";
  }

  function safeEsc(s) {
    if (typeof window.esc === "function") return window.esc(s);
    return String(s == null ? "" : s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;", "'": "&#39;" }[c]));
  }

  function toast(msg, kind) {
    if (typeof window.showToast === "function") window.showToast(msg, kind || "");
  }

  function clockCardHtml(ckDoc) {
    const doc = ckDoc || {};
    const root = doc.clock || (doc.data && doc.data.clock) || null;
    const offline = !doc || doc.ok === false || doc.supported === false || !root;
    const gapFlag = !!(doc.host_gap || doc.HOST_GAP || (root && (root.host_gap || root.HOST_GAP)));
    const parts = [];
    let moodLine = "";
    if (offline) {
      moodLine = "这段时间没连上日常节律，就如实留白，不编造此刻在做什么。";
    } else {
      const idle = root.meaningless_idle || {};
      const dwell = root.dwell || root.stay || {};
      const phase = root.phase_label_cn || root.current_activity_cn || root.rhythm_label_cn ||
        (root.projection && (root.projection.activity_cn || root.projection.label_cn)) || "";
      if (idle.active) {
        const rawIdle = String(idle.label || idle.idle_kind || "").trim();
        const idleLabel = (!rawIdle || /^[a-z0-9_:-]+$/i.test(rawIdle)) ? "看着窗外发呆" : rawIdle;
        parts.push("此刻在安静放空：" + safeEsc(idleLabel) + "（不用每分钟都忙正事）");
      } else if (phase) {
        parts.push("此刻节奏：" + safeEsc(phase));
      } else {
        parts.push("此刻按自己的节奏起居，手机这头不催也不打扰。");
      }
      const dwellMin = Number(dwell.minutes != null ? dwell.minutes : (dwell.seconds != null ? Math.floor(Number(dwell.seconds) / 60) : 0));
      if (dwellMin > 0) parts.push("已安静待了约 " + dwellMin + " 分钟");
      moodLine = parts.join(" · ");
    }
    const gapLine = gapFlag ? '<p class="v09-phone-clock-gap">中间有一段空白没能对上，就不假装修补。</p>' : "";
    return '<div class="v05-phone-item v09-phone-clock">' +
      '<div class="v05-phone-item-head"><h4>三时钟 · 此刻节律</h4><span class="v09-phone-clock-badge">不催不评</span></div>' +
      '<p>' + moodLine + '</p>' +
      gapLine +
    '</div>';
  }

  function livingChipsHtml(etDoc, arDoc) {
    const et = (etDoc && etDoc.data) || etDoc || {};
    const ar = (arDoc && arDoc.data) || arDoc || {};
    const chips = [];
    const lowMood = !!(et.low_mood && et.low_mood.in_low_mood_spell);
    if (lowMood) chips.push({ action: "comfort_low_mood", label: "安静陪坐一会儿" });
    const surfaced = (et.missing_partner && Array.isArray(et.missing_partner.surfaced_notes))
      ? et.missing_partner.surfaced_notes.filter(Boolean)
      : [];
    if (surfaced.length) chips.push({ action: "partner_ask_whats_new", label: "最近怎么样" });
    const favor = (et.asking_partner && et.asking_partner.open_favor) ? et.asking_partner.open_favor : null;
    if (favor && (favor.favor_id || favor.summary)) {
      const fid = safeEsc(favor.favor_id || "");
      chips.push({ action: "respond_favor_accept", label: "帮这个忙", favorId: fid, decision: "accept", summary: favor.summary || "" });
      chips.push({ action: "respond_favor_decline", label: "先婉拒", favorId: fid, decision: "decline", summary: favor.summary || "" });
    }
    const held = (ar.topic_threads && Array.isArray(ar.topic_threads.held_threads))
      ? ar.topic_threads.held_threads.filter(Boolean)
      : [];
    const hanging = held[0] || null;
    if (hanging && (hanging.thread_id || hanging.title_cn || hanging.summary_cn)) {
      const heldLabel = hanging.title_cn || hanging.summary_cn || hanging.summary || "";
      chips.push({
        action: "return_to_thread",
        label: "接着上次那段聊",
        threadId: safeEsc(hanging.thread_id || hanging.id || ""),
        summary: heldLabel,
        topicLabel: heldLabel
      });
    }
    if (!chips.length) return "";
    const btnHtml = chips.map(c => {
      const attrs = 'data-v09-chip="' + c.action + '"' +
        (c.favorId ? ' data-favor-id="' + c.favorId + '"' : "") +
        (c.decision ? ' data-decision="' + c.decision + '"' : "") +
        (c.threadId ? ' data-thread-id="' + c.threadId + '"' : "") +
        (c.topicLabel ? ' data-topic-label="' + safeEsc(c.topicLabel) + '"' : "");
      return '<button class="v05-pill-btn" type="button" ' + attrs + '>' + safeEsc(c.label) + '</button>';
    }).join("");
    const hint = favor && favor.summary
      ? '<p class="v09-phone-chip-hint">' + safeEsc(favor.summary) + '</p>'
      : (hanging && (hanging.title_cn || hanging.summary_cn || hanging.summary)
        ? '<p class="v09-phone-chip-hint">有段话上次没聊完：' + safeEsc(hanging.title_cn || hanging.summary_cn || hanging.summary) + '</p>'
        : "");
    return '<div class="v05-phone-item v09-phone-living-chips">' +
      '<div class="v05-phone-item-head"><h4>此刻能顺手做的事</h4><span class="v09-phone-clock-badge">随时可略过</span></div>' +
      hint +
      '<div class="v05-pop-actions">' + btnHtml + '</div>' +
    '</div>';
  }

  async function runLivingChip(btn) {
    const action = btn.getAttribute("data-v09-chip");
    const favorId = btn.getAttribute("data-favor-id") || "";
    const decision = btn.getAttribute("data-decision") || "";
    const threadId = btn.getAttribute("data-thread-id") || "";
    btn.disabled = true;
    try {
      let r = null;
      let doneMsg = "已记下";
      if (action === "comfort_low_mood") {
        r = await jpost("/api/v07/emotional-tension", { op: "comfort_low_mood", attempt_kind: "QUIET_COMPANY", note: "安静陪坐" });
        doneMsg = "已经安静陪坐一会儿，不用说话也行";
      } else if (action === "partner_ask_whats_new") {
        r = await jpost("/api/v07/emotional-tension", { op: "partner_ask_whats_new" });
        doneMsg = "已经轻轻问了一句最近怎么样";
      } else if (action === "respond_favor_accept" || action === "respond_favor_decline") {
        r = await jpost("/api/v07/emotional-tension", {
          op: "respond_favor",
          favor_id: favorId,
          decision: decision || (action === "respond_favor_accept" ? "accept" : "decline")
        });
        doneMsg = action === "respond_favor_accept" ? "已经答应帮忙，慢慢来就好" : "已经温和说明这次先帮不上";
      } else if (action === "return_to_thread") {
        // 话题带回对话：不再打后端 return_to_thread（后端仅主体能力），改为本地导航回聊输入框。
        const topicLabel = (btn.getAttribute("data-topic-label") || "").trim();
        setPhoneOpen(false);
        if (typeof window.navGo === "function") window.navGo("talk", "nav");
        const msgEl = $("msg") || $("msgInput");
        if (msgEl) {
          if (!String(msgEl.value || "").trim()) {
            msgEl.value = topicLabel
              ? ("刚才那个话题「" + topicLabel + "」，我们接着聊吧")
              : "刚才那个话题，我们接着聊吧";
            try { msgEl.dispatchEvent(new Event("input", { bubbles: true })); } catch (e) {}
          }
          try { msgEl.focus(); } catch (e) {}
        }
        toast("已带回对话输入框，可以接着聊啦", "ok");
        return;
      }
      toast((r && r.ok) ? doneMsg : ((r && (r.reason_cn || r.reason)) || "这一步暂时没走通，先放着也没关系"), (r && r.ok) ? "ok" : "");
      fetchBookData("memo", undefined, true);
    } catch (e) {
      toast("这一步暂时没走通，先放着也没关系");
    } finally {
      btn.disabled = false;
    }
  }

  async function fetchBookData(tab, expectedRenderSeq, force) {
    if (!force) {
      if (inFlightTabs[tab]) return;
      const last = tabFetchedAt[tab] || 0;
      if (last && (Date.now() - last) < TAB_TTL_MS) return;
    }
    const reqSeq = ++fetchReqSeq;
    const myRenderSeq = typeof expectedRenderSeq === "number" ? expectedRenderSeq : renderSeq;
    const huxEpochAtStart = huxActionEpoch;
    inFlightTabs[tab] = true;
    try {
      if (tab === "mailbox") {
        const [ar, wk, ec, ck] = await Promise.all([
          jget("/api/v07/autonomy-rhythm").catch(() => null),
          jget("/api/v07/window-keepsake").catch(() => null),
          jget("/api/v07/v03-ecology").catch(() => null),
          jget("/api/v07/v03-clock").catch(() => null)
        ]);
        cache.mailbox = { ar: ar || {}, wk: wk || {}, ec: ec || {}, ck: ck || {} };
      } else if (tab === "memo") {
        const [et, ep, ec, hh, ad, ck, ar] = await Promise.all([
          jget("/api/v07/emotional-tension").catch(() => null),
          jget("/api/v07/v04-elastic-play").catch(() => null),
          jget("/api/v07/v03-ecology").catch(() => null),
          jget("/api/v07/home-hearth").catch(() => null),
          jget("/api/v07/v02-agency-depth").catch(() => null),
          jget("/api/v07/v03-clock").catch(() => null),
          jget("/api/v07/autonomy-rhythm").catch(() => null)
        ]);
        cache.memo = { et: et || {}, ep: ep || {}, ec: ec || {}, hh: hh || {}, ad: ad || {}, ck: ck || {}, ar: ar || {} };
      } else if (tab === "sketch") {
        const [cm, wp, wc] = await Promise.all([
          jget("/api/v07/v02-crossmodal").catch(() => null),
          jget("/api/v07/wardrobe-pocket").catch(() => null),
          jget("/api/v07/workbench-curio").catch(() => null)
        ]);
        cache.sketch = { cm: cm || {}, wp: wp || {}, wc: wc || {} };
      } else if (tab === "memories") {
        const hux = window.__nyairoV02HonestUX;
        const [lc, ee, ad, rm, sc, cg, rp, huxDoc] = await Promise.all([
          jget("/api/v07/long-companionship?layer=" + encodeURIComponent(lanternLayer)).catch(() => null),
          jget("/api/v08/emergent-echoes").catch(() => null),
          jget("/api/v07/v02-agency-depth").catch(() => null),
          jget("/api/v07/v02-runtime-migration").catch(() => null),
          jget("/api/v07/suitcase").catch(() => null),
          jget("/api/v07/v02-common-ground").catch(() => null),
          jget("/api/v07/v02-recall-projection").catch(() => null),
          (hux && typeof hux.fetchState === "function") ? hux.fetchState().catch(() => null) : Promise.resolve(null)
        ]);
        cache.memories = { lc: lc || {}, ee: ee || {}, ad: ad || {}, rm: rm || {}, sc: sc || {}, cg: cg || {}, rp: rp || {} };
        if (huxDoc && huxActionEpoch === huxEpochAtStart) {
          cache.honestUx = huxDoc;
          document.dispatchEvent(new CustomEvent("nyairo:v02-honest-ux-updated", { detail: { doc: huxDoc, source: "phone" } }));
        }
      }
    } catch (e) {} finally {
      inFlightTabs[tab] = false;
      tabFetchedAt[tab] = Date.now();
    }
    if (phoneOpen && tab === activeTab && reqSeq === fetchReqSeq && myRenderSeq === renderSeq) {
      renderPhoneContent();
    }
  }

  function renderMailboxTab(box) {
    const d = cache.mailbox || {};
    const ar = (d.ar && d.ar.data) || d.ar || {};
    const wk = d.wk || {};
    const ec = (d.ec && d.ec.data) || d.ec || {};
    const who = idName();
    const pron = idPron();

    const avail = ar.availability || {};
    const pending = Array.isArray(ar.pending_replies) ? ar.pending_replies : [];
    const refusals = Array.isArray(ar.refusal_locks) ? ar.refusal_locks : [];
    const keepsakes = wk.keepsakes || {};
    const pins = Array.isArray(keepsakes.fridge_pins) ? keepsakes.fridge_pins : [];
    const letters = (wk.letters && Array.isArray(wk.letters.letters)) ? wk.letters.letters : (Array.isArray(ec.slow_letters) ? ec.slow_letters : []);
    const drafts = (wk.letters && Array.isArray(wk.letters.own_slow_letter_drafts)) ? wk.letters.own_slow_letter_drafts : [];
    const rb = ec.reality_bridge || {};
    const og = rb.outbound_gate || {};

    let pendingHtml = '<p>当前没有留在信箱里的待回消息，' + safeEsc(who) + ' 有空时会自然回复。</p>';
    if (pending.length > 0) {
      pendingHtml = pending.slice(0, 3).map(m =>
        '<div class="v05-pop-row">' +
          '<span>' + safeEsc(m.preview || m.text || "一条待回消息") + '</span>' +
          '<button class="v05-pill-btn" type="button" data-v05-knock="' + safeEsc(m.msg_id || m.id || "") + '">敲门唤醒</button>' +
        '</div>'
      ).join("");
    }

    box.innerHTML =
      clockCardHtml(d.ck) +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>生活节律回信匣（零掉线伪装）</h4><button class="v05-pill-btn" type="button" id="v05PhoneClaimBtn">查看已空出消息</button></div>' +
        '<p>节律状态：' + safeEsc(avail.label_cn || avail.mode || "自然异步节律") + (refusals.length ? (" · 日常拒绝锁 " + refusals.length + " 项") : "") + '</p>' +
        pendingHtml +
        '<div class="v05-pop-actions"><button class="v05-pill-btn" type="button" id="v05PhoneOpenAutonomy">调整回信节律与边界</button></div>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>72 小时慢信箱与现实桥梁</h4><button class="v05-pill-btn" type="button" id="v05PhoneOpenBridge">外链与免打扰设置</button></div>' +
        '<p>已送达慢信 ' + letters.length + ' 封 · 你的静置草稿 ' + drafts.length + ' 封 · ' + (og.dnd_active ? "当前处于免打扰时段" : "出站配额正常") + '</p>' +
        '<div class="v05-inline-form">' +
          '<input type="text" id="v05SlowDraftTitle" maxlength="40" placeholder="慢信小标题（选填）">' +
          '<input type="text" id="v05SlowDraftBody" maxlength="200" placeholder="写下想静置三天再寄出的话…">' +
          '<button class="v05-pill-btn primary" type="button" id="v05SaveSlowDraftBtn">存慢信草稿</button>' +
        '</div>' +
        '<div class="v05-pop-actions"><button class="v05-pill-btn" type="button" id="v05PhoneOpenKeepsake">冰箱贴、锁屏与完整慢信匣</button></div>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>冰箱门回忆贴与锁屏状态</h4><span>' + (pins.length ? (pins.length + " 条已送达") : "暂无") + '</span></div>' +
        '<p>' + (pins.length ? safeEsc(pins[0].text || "已送达冰箱贴") : (safeEsc(pron) + " 送来的回忆贴与锁屏状态会安静收在这里。")) + '</p>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneLanMobileItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v05LanMobilePhoneHost"></div>' +
      '</div>';

    box.querySelectorAll("[data-v05-knock]").forEach(btn => {
      btn.addEventListener("click", async () => {
        const mid = btn.getAttribute("data-v05-knock");
        const r = await jpost("/api/v07/autonomy-rhythm", { op: "urgent_knock", msg_id: mid });
        toast((r && r.ok) ? "已发出敲门提醒" : ((r && r.reason) || "未能唤醒"), "ok");
        fetchBookData("mailbox", undefined, true);
      });
    });
    const claimBtn = $("v05PhoneClaimBtn");
    if (claimBtn) claimBtn.addEventListener("click", async () => {
      const r = await jpost("/api/v07/autonomy-rhythm", { op: "claim_ready" });
      toast((r && r.ok) ? "已同步可回复消息" : ((r && r.reason) || "暂无可领消息"));
      fetchBookData("mailbox", undefined, true);
    });
    const saveSlow = $("v05SaveSlowDraftBtn");
    if (saveSlow) saveSlow.addEventListener("click", async () => {
      const title = ($("v05SlowDraftTitle") && $("v05SlowDraftTitle").value.trim()) || "";
      const body = ($("v05SlowDraftBody") && $("v05SlowDraftBody").value.trim()) || "";
      if (!body) { toast("先写点正文再存为慢信草稿吧"); return; }
      saveSlow.disabled = true;
      try {
        const r = await jpost("/api/v07/window-keepsake", { action: "save_slow_letter_draft", title, body, postmark_place: "随身手机" });
        if (r && r.ok) {
          if ($("v05SlowDraftTitle")) $("v05SlowDraftTitle").value = "";
          if ($("v05SlowDraftBody")) $("v05SlowDraftBody").value = "";
          if (cache.mailbox) {
            const wkCur = cache.mailbox.wk || (cache.mailbox.wk = {});
            const ltCur = wkCur.letters || (wkCur.letters = {});
            const curDrafts = Array.isArray(ltCur.own_slow_letter_drafts) ? ltCur.own_slow_letter_drafts.slice() : [];
            curDrafts.push((r.draft && typeof r.draft === "object") ? r.draft : { title: title, body: body });
            ltCur.own_slow_letter_drafts = curDrafts;
            renderPhoneContent();
          }
          toast("已存为 72 小时静置慢信草稿", "ok");
          delete cache.mailbox;
          await fetchBookData("mailbox", undefined, true);
        } else {
          toast((r && r.reason) || "保存草稿未成功");
        }
      } finally {
        if ($("v05SaveSlowDraftBtn")) $("v05SaveSlowDraftBtn").disabled = false;
      }
    });
    const bAuto = $("v05PhoneOpenAutonomy");
    if (bAuto) bAuto.addEventListener("click", () => window.v05OpenMappedDrawer("homeAutonomyRhythmDrawer"));
    const bBridge = $("v05PhoneOpenBridge");
    if (bBridge) bBridge.addEventListener("click", () => window.v05OpenMappedDrawer("homeV03TownBridgeDrawer"));
    const bKeep = $("v05PhoneOpenKeepsake");
    if (bKeep) bKeep.addEventListener("click", () => window.v05OpenMappedDrawer("homeKeepsakeDrawer"));
    const lw = window.NyairoV05LivingWorld;
    const lanHost = $("v05LanMobilePhoneHost");
    if (lw && lanHost && typeof lw.renderLanMobileCard === "function") {
      lw.renderLanMobileCard(lanHost);
    }
  }

  function memoDayGlanceHtml(etDoc, arDoc) {
    const tension = (etDoc && (etDoc.tension || (etDoc.data && etDoc.data.tension))) || {};
    const rhythm = (arDoc && (arDoc.rhythm || (arDoc.data && arDoc.data.rhythm))) || {};
    const sc = (tension.today_schedule && typeof tension.today_schedule === "object") ? tension.today_schedule : {};
    const schedule = Object.assign({}, sc, (tension.schedule && typeof tension.schedule === "object") ? tension.schedule : {});
    const rr = (rhythm.reply_rhythm && typeof rhythm.reply_rhythm === "object") ? rhythm.reply_rhythm : {};
    const quiet = (rhythm.quiet_hours && typeof rhythm.quiet_hours === "object")
      ? rhythm.quiet_hours
      : ((rr.quiet_hours && typeof rr.quiet_hours === "object") ? rr.quiet_hours : {});
    if (!Object.keys(schedule).length && !Object.keys(rr).length && !Object.keys(rhythm).length) return "";

    const pick = (obj, keys) => {
      for (const key of keys) {
        const val = obj && obj[key];
        if (typeof val === "string" && val.trim()) return val.trim();
      }
      return "";
    };
    const count = (obj, keys) => {
      for (const key of keys) {
        const val = Number(obj && obj[key]);
        if (Number.isFinite(val) && val > 0) return val;
      }
      return 0;
    };
    const list = (obj, keys) => {
      for (const key of keys) {
        const val = obj && obj[key];
        if (Array.isArray(val) && val.length) return val.filter(x => x && typeof x === "object");
      }
      return [];
    };

    const focus = pick(schedule, ['focus_cn', 'current_focus_cn', 'activity_cn', 'today_cn', 'summary_cn', 'load_label_cn', 'busy_label_cn', 'state_cn']);
    const load = pick(schedule, ['load_level_cn', 'busy_level_cn', 'load_cn']);
    const obligations = list(schedule, ['visible_obligations', 'shared_obligations', 'today_obligations', 'open_obligations', 'obligations']);
    const deadlines = list(schedule, ['visible_deadlines', 'shared_deadlines', 'upcoming_deadlines', 'deadlines']);
    const obCount = obligations.length || count(schedule, ['obligation_count', 'open_obligation_count', 'pending_count']);
    const dlCount = deadlines.length || count(schedule, ['deadline_count', 'upcoming_deadline_count', 'due_soon_count']);
    const dfCount = count(schedule, ['deferred_count', 'postponed_count', 'chose_to_defer_count']);
    const nextDue = pick(schedule, ['next_due_cn', 'next_deadline_cn', 'next_due_at']);

    const todayBits = [];
    if (focus) todayBits.push(focus);
    if (load) todayBits.push(load);
    if (typeof schedule.busy === 'boolean') todayBits.push(schedule.busy ? '此刻正忙' : '此刻有空');
    const todayLine = todayBits.length ? todayBits.join(' · ') : '按自己的节奏过日子，没有特别对外说明的安排。';

    const heapBits = [];
    if (obCount > 0) heapBits.push('手头 ' + obCount + ' 项安排');
    if (dlCount > 0) heapBits.push(dlCount + ' 件快到期的提醒');
    if (dfCount > 0) heapBits.push(dfCount + ' 项先缓一缓');
    if (nextDue) heapBits.push('最近一件在 ' + nextDue);
    const heapLine = heapBits.length ? heapBits.join(' · ') : '今天没有摊开的手头细项，留在自己那边安排。';

    const rhythmBits = [];
    const pace = String(rr.pace_mode || rr.mode || '').toLowerCase();
    if (pace === 'natural_async') rhythmBits.push('按自己的节律隔一会儿再回');
    else if (pace === 'immediate_only') rhythmBits.push('看到消息会尽快回一句');
    const away = Number(rr.away_delay_minutes || rr.away_delay_min || 0);
    if (Number.isFinite(away) && away > 0) rhythmBits.push('忙时约 ' + away + ' 分钟后回');
    const qStart = pick(rr, ['quiet_hours_start', 'quiet_start_hhmm']) || pick(rhythm, ['quiet_hours_start', 'quiet_start_hhmm']) || pick(quiet, ['start', 'from']);
    const qEnd = pick(rr, ['quiet_hours_end', 'quiet_end_hhmm']) || pick(rhythm, ['quiet_hours_end', 'quiet_end_hhmm']) || pick(quiet, ['end', 'to']);
    if (qStart && qEnd) rhythmBits.push('夜里 ' + qStart + ' 到 ' + qEnd + ' 安静不催');
    const rhythmLine = rhythmBits.length ? rhythmBits.join(' · ') : '回信按自然节律，不催不赶。';

    return '<div class="v05-phone-item v09-phone-dayglance">' +
      '<div class="v05-phone-item-head"><h4>今日日程与手头安排</h4></div>' +
      '<p><strong>今天</strong> · ' + safeEsc(todayLine) + '</p>' +
      '<p><strong>手头</strong> · ' + safeEsc(heapLine) + '</p>' +
      '<p><strong>节律</strong> · ' + safeEsc(rhythmLine) + '</p>' +
    '</div>';
  }

  // 起居活动到中文的短标签，供小手机在没有 headline 时兜底。
  const LIVING_KIND_CN = {
    in_class: "在上课",
    eating: "在吃饭",
    studying: "在自习",
    sleeping: "在睡觉",
    afternoon_nap: "午后小憩",
    morning_wash: "在洗漱",
    evening_wash: "晚间洗漱",
    free: "自由生活",
    free_home: "自由生活",
    cooking_prep: "在准备餐食",
    meal_prep: "在准备餐食",
    evening_shower: "在洗热水澡",
    washing: "在洗漱收拾",
    library_study: "在图书馆自习",
    club_activity: "在社团活动",
    errand_outing: "出门跑腿采购",
    engaged_away: "外出忙碌中",
    casual_away: "出门轻出行",
    focused_home: "在家专心忙活",
    napping: "午后小憩"
  };

  // dailyLivingGlanceHtml 只读取共享缓存 window.__nyairoDailyLivingState，
  // 绝不额外发起起居接口请求，避免随身小手机把小手机轮询打爆。
  function dailyLivingGlanceHtml() {
    const raw = (typeof window !== "undefined") ? window.__nyairoDailyLivingState : null;
    let doc = {};
    if (raw && typeof raw === "object") {
      doc = (raw.data && typeof raw.data === "object") ? raw.data : raw;
      if (doc.daily_living && typeof doc.daily_living === "object") doc = doc.daily_living;
    }
    const pick = (obj, keys) => {
      for (const key of keys) {
        const val = obj && obj[key];
        if (typeof val === "string" && val.trim()) return val.trim();
      }
      return "";
    };
    const act = (doc.current_activity && typeof doc.current_activity === "object") ? doc.current_activity : {};
    const actKind = String(act.kind || act.primitive || doc.activity_kind || doc.state || "").toLowerCase().replace(/[\s-]+/g, "_");
    const headline = pick(act, ["headline_cn", "title_cn", "label_cn"]) ||
      pick(doc, ["activity_title_cn", "headline_cn", "activity_kind_cn"]) ||
      (LIVING_KIND_CN[actKind] || "");
    const llmCtl = (doc.llm_control && typeof doc.llm_control === "object") ? doc.llm_control : {};
    const llmThought = llmCtl.enabled ? pick(llmCtl, ["last_decision_cn"]) : "";
    const location = pick(act, ["location_cn", "place_cn"]) || pick(doc, ["location_cn", "place_cn"]);
    const meals = Array.isArray(doc.today_meals) ? doc.today_meals.filter(m => m && typeof m === "object") : [];
    let dish = pick(act, ["dish_cn"]) || pick(doc, ["dish_cn", "meal_title_cn"]);
    if (!dish && (actKind === "eating" || actKind === "cooking_prep")) {
      // 只有正在吃饭 / 备饭时，才把活跃菜名挂到「此刻」；
      // 睡觉、上课、自习或重叠餐窗绝不把早午晚饭错贴到当前活动上。
      const activeMeal = meals.find(m => {
        const st = String(m.status || m.state || "").toLowerCase();
        return st === "active" || st === "in_progress" || st === "current" || st === "eating";
      });
      if (activeMeal) {
        dish = pick(activeMeal, ["dish_cn", "title_cn", "name_cn", "meal_cn"]);
      } else {
        dish = pick(meals[meals.length - 1], ["dish_cn", "title_cn", "name_cn", "meal_cn"]);
      }
    }
    const wo = (doc.weather_outfit && typeof doc.weather_outfit === "object") ? doc.weather_outfit : {};
    const weather = pick(wo, ["weather_cn", "condition_cn", "summary_cn"]);
    const outfit = pick(wo, ["outfit_cn", "clothes_cn", "wear_cn"]);
    const umbrella = wo.umbrella_needed === true || wo.need_umbrella === true;
    let journal = doc.daily_journal;
    if (journal && typeof journal === "object" && !Array.isArray(journal)) {
      journal = journal.entries || journal.items || journal.rows;
    }
    const rows = Array.isArray(journal) ? journal.filter(e => e && typeof e === "object") : [];
    let yest = (typeof doc.yesterday_journal_summary === "string") ? doc.yesterday_journal_summary.trim() : "";
    if (!yest && doc.daily_journal && typeof doc.daily_journal === "object" && typeof doc.daily_journal.yesterday_summary === "string") {
      yest = doc.daily_journal.yesterday_summary.trim();
    }

    if (!headline && !location && !dish && !weather && !outfit && !rows.length && !yest) {
      return '<div class="v05-phone-item v09-phone-living">' +
        '<div class="v05-phone-item-head"><h4>生活起居与手账</h4></div>' +
        '<p>起居与手账还在同步，稍等一会儿再看。</p></div>';
    }

    const actBits = [];
    if (headline) actBits.push(headline);
    else if (dish) actBits.push("正在吃饭");
    if (location) actBits.push(location);
    if (dish && actBits.indexOf(dish) < 0) actBits.push(dish);
    const actLine = actBits.length ? actBits.join(" · ") : "此刻在家安静待着";

    const weatherBits = [];
    if (weather) weatherBits.push(weather);
    if (outfit) weatherBits.push(outfit);
    if (umbrella) weatherBits.push("记得带伞");
    const weatherLine = weatherBits.join(" · ");

    const journalRows = [];
    for (let i = Math.max(0, rows.length - 2); i < rows.length; i++) {
      const e = rows[i];
      const title = pick(e, ["title_cn", "label_cn", "headline_cn", "summary_cn"]) || pick(e, ["detail_cn", "note_cn"]);
      if (!title) continue;
      const time = pick(e, ["time_hm", "time_cn", "at_hm", "time"]);
      journalRows.push('<div class="v05-pop-row"><span><strong>' + safeEsc(title) + '</strong></span>' +
        (time ? '<span>' + safeEsc(time) + '</span>' : '') + '</div>');
    }
    const journalHtml = journalRows.length ? journalRows.join("") : '<p>今天的手账还没写下来。</p>';

    return '<div class="v05-phone-item v09-phone-living">' +
      '<div class="v05-phone-item-head"><h4>生活起居与手账</h4></div>' +
      '<p><strong>此刻</strong> · ' + safeEsc(actLine) + '</p>' +
      (llmThought ? '<p><strong>今日随想</strong> · ' + safeEsc(llmThought) + '</p>' : '') +
      (weatherLine ? '<p><strong>天气穿搭</strong> · ' + safeEsc(weatherLine) + '</p>' : '') +
      journalHtml +
      (yest ? '<p><strong>昨天</strong> · ' + safeEsc(yest) + '</p>' : '') +
    '</div>';
  }

  function renderMemoTab(box) {
    const d = cache.memo || {};
    const et = (d.et && d.et.data) || d.et || {};
    const ep = (d.ep && d.ep.data) || d.ep || {};
    const ec = (d.ec && d.ec.data) || d.ec || {};
    const hh = d.hh || {};
    const ad = (d.ad && d.ad.data) || d.ad || {};
    const who = idName();

    const mood = et.mood || {};
    const eco = ec.economy || {};
    const ill = ec.illness || ec.health || {};
    const dd = ep.day_direction || {};
    const plansRaw = (hh.plans && Array.isArray(hh.plans.tentative_plans))
      ? hh.plans.tentative_plans
      : ((hh.plans && Array.isArray(hh.plans.items)) ? hh.plans.items : []);
    const plans = plansRaw.filter(p => p && String(p.status || "").toUpperCase() !== "DROPPED");
    const planRowsHtml = plans.length
      ? plans.slice(0, 3).map(pl =>
          '<div class="v05-pop-row"><span><strong>' + safeEsc(pl.title || "待定小约定") + '</strong>' +
          (pl.window_note ? (' · ' + safeEsc(pl.window_note)) : '') + '</span></div>'
        ).join("")
      : "";
    const bal = eco.subject_balance_jpy ?? eco.gift_balance_jpy;

    const beliefRevs = Array.isArray(ad.belief_revisions) ? ad.belief_revisions : [];
    const ruleEnfs = Array.isArray(ad.rule_enforcements) ? ad.rule_enforcements : [];
    const tradeoffs = Array.isArray(ad.commitment_tradeoffs) ? ad.commitment_tradeoffs : [];
    const TRADEOFF_DEC_CN = {
      keep_and_adapt: "守住老承诺并换个顺手做法",
      rescale_with_partner: "和对方商量改轻节奏",
      hand_off_and_retire: "诚实交接并体面收尾"
    };

    const beliefHtml = beliefRevs.length
      ? beliefRevs.slice(0, 3).map(b => {
          const topic = b.topic_tag || b.topic_cn || b.inquiry_title || b.title_cn || "";
          const prev = b.previous_belief_cn || b.old_belief_cn || b.before_cn || "原先看法";
          const next = b.revised_belief_cn || b.new_belief_cn || b.after_cn || "更新后的看法";
          const ev = Array.isArray(b.evidence_refs)
            ? b.evidence_refs.filter(Boolean).join("、")
            : (b.evidence_ref || b.evidence_cn || b.source_ref || "");
          return '<div class="v05-pop-row"><span><strong>查证改观' + (topic ? (' · ' + safeEsc(topic)) : '') + '</strong>：' + safeEsc(prev) + ' -> ' + safeEsc(next) + (ev ? ('（依据：' + safeEsc(ev) + '）') : '') + '</span></div>';
        }).join("")
      : '<p>眼下还没有新的查证后更新看法记录。</p>';

    const enfHtml = ruleEnfs.length
      ? ruleEnfs.slice(0, 3).map(e => {
          const rTitle = e.rule_title_cn || e.rule_title || "生活小规矩";
          const blocked = e.candidate_title || e.blocked_action_cn || e.deferred_item_cn || e.target_cn || e.outcome_cn || "已按规矩顺手拦下";
          const reason = e.reason_cn || e.effect_cn || "";
          return '<div class="v05-pop-row"><span><strong>小规矩实效</strong> · ' + safeEsc(rTitle) + '</span><span>' + safeEsc(blocked + (reason && reason !== blocked ? (' · ' + reason) : '')) + '</span></div>';
        }).join("")
      : '<p>生活小规矩暂未拦下新的冲突安排。</p>';

    const tradeoffHtml = tradeoffs.length
      ? tradeoffs.slice(0, 3).map(tf => {
          const rt = tf.resp_title || tf.resp_title_cn || tf.commitment_title_cn || "一项老承诺";
          const nv = tf.new_value_cn || "";
          const decKey = String(tf.tradeoff_decision || tf.suggested_decision || tf.decision || "").toLowerCase();
          const decLabel = TRADEOFF_DEC_CN[decKey] || "待商量取舍";
          return '<div class="v05-pop-row"><span><strong>' + safeEsc(rt) + '</strong>' + (nv ? (' · 新念头：' + safeEsc(nv)) : '') + '</span><span>' + safeEsc(decLabel) + '</span></div>';
        }).join("")
      : '<p>还没有登记老承诺与新想法的取舍记录。</p>';

    box.innerHTML =
      clockCardHtml(d.ck) +
      livingChipsHtml(d.et, d.ar) +
      dailyLivingGlanceHtml() +
      memoDayGlanceHtml(d.et, d.ar) +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>情绪心事、想念留话与顺手小忙</h4><button class="v05-pill-btn primary" type="button" id="v05PhoneThoughtBtn">刚突然想到你</button></div>' +
        '<p>当下心境：' + safeEsc(mood.label_cn || mood.summary_cn || "平静平稳") + '（不计离开时长，送礼不算翻篇）</p>' +
        '<div class="v05-pop-actions">' +
          '<button class="v05-pill-btn" type="button" id="v05PhoneOpenEmotion">心事与摩擦修复</button>' +
          '<button class="v05-pill-btn" type="button" id="v05PhoneOpenPlay">共享本子与十分钟游戏</button>' +
        '</div>' +
      '</div>' +
      '<div class="v05-phone-item" data-v02-batch="2-memo">' +
        '<div class="v05-phone-item-head"><h4>查证更新的看法 · 小规矩实效 · 老承诺取舍</h4><div style="display:flex;gap:4px;flex-wrap:wrap"><button class="v05-pill-btn" type="button" data-v05-phone-chat="最近咱们约好的事要不要换个轻松点的节奏？一起商量下吧。">去聊天框商量</button><button class="v05-pill-btn" type="button" id="v05PhoneOpenAgencyFromMemo">完整品味与取舍</button></div></div>' +
        beliefHtml +
        enfHtml +
        tradeoffHtml +
        '<details style="margin-top:6px"><summary style="cursor:pointer;font-size:12px;color:var(--muted)">或者手填一条取舍备忘</summary>' +
          '<div class="v05-inline-form" style="margin-top:6px">' +
            '<input type="text" id="v05TradeoffTitle" maxlength="80" placeholder="老承诺名称（如：每晚共读十页）">' +
            '<input type="text" id="v05TradeoffNewVal" maxlength="120" placeholder="新想法或现实变动（如：最近想早点歇着）">' +
            '<input type="text" id="v05TradeoffConflict" maxlength="160" placeholder="两边撞车说明（如：硬撑读完反而不精神）">' +
            '<select id="v05TradeoffDec" aria-label="温和取舍建议">' +
              '<option value="rescale_with_partner">和对方商量改轻节奏</option>' +
              '<option value="keep_and_adapt">守住老承诺并换个顺手做法</option>' +
              '<option value="hand_off_and_retire">诚实交接并体面收尾</option>' +
            '</select>' +
            '<button class="v05-pill-btn primary" type="button" id="v05TradeoffSubmitBtn">温和提议一条承诺取舍</button>' +
          '</div>' +
        '</details>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>自立小账本与生病恢复</h4><button class="v05-pill-btn" type="button" id="v05PhoneOpenEco">打开完整账本</button></div>' +
        '<p>' + (bal != null ? ("独立零花：" + safeEsc(bal) + " 日元") : "双钱包独立分账") + ' · 身体状态：' + safeEsc(ill.status_cn || ill.stage || "日常平稳") + '</p>' +
        '<div class="v05-pop-actions">' +
          '<button class="v05-pill-btn" type="button" id="v05PhoneSickPorridge">递温热白粥</button>' +
          '<button class="v05-pill-btn" type="button" id="v05PhoneBodyWarmDrink">泡杯温热饮</button>' +
        '</div>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>待定小约定 & 今日粗略方向</h4><div style="display:flex;gap:4px;flex-wrap:wrap"><button class="v05-pill-btn" type="button" data-v05-phone-chat="今天咱们那个小约定怎么安排呀？随时改期也没关系。">跟 TA 聊聊约定</button><button class="v05-pill-btn" type="button" id="v05PhoneOpenHearth">菜谱与约定细项</button></div></div>' +
        '<p>今日方向：' + safeEsc(dd.reason_cn || dd.mode || (who + " 按自己的节奏安排")) + ' · 待定约定 ' + plans.length + ' 项（可随时改期零负罪感）</p>' +
        planRowsHtml +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>抓阄小纸团（可撕票见真心）</h4></div>' +
        '<div class="v05-inline-form">' +
          '<input type="text" id="v05LotOptA" value="再看十页书" maxlength="24">' +
          '<input type="text" id="v05LotOptB" value="关灯早点睡" maxlength="24">' +
          '<button class="v05-pill-btn" type="button" id="v05LotDrawBtn">顺从阄面</button>' +
          '<button class="v05-pill-btn primary" type="button" id="v05LotTearBtn">撕票选另半边</button>' +
        '</div>' +
        '<p id="v05LotResultLine" style="margin-top:4px;font-size:12px;color:var(--muted)">拿不定主意时抓张小纸条；撕掉抽到的那张，才知道自己真正想去哪边。</p>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneV09LivingAgencyItem">' +
        '<div id="v09LivingAgencyPhoneHost"></div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneWaveBEcologyItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v02WaveBPhoneEcologyHost"></div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneLivingTownItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v05LivingTownPhoneHost"></div>' +
      '</div>';

    const runLot = async tear => {
      const a = ($("v05LotOptA") && $("v05LotOptA").value.trim()) || "再看十页书";
      const b = ($("v05LotOptB") && $("v05LotOptB").value.trim()) || "关灯早点睡";
      try {
        const res = await jpost("/api/v05-stage/twists", {
          action: "paper_lot",
          drawn_option: a,
          other_option: b,
          user_tore_ticket: !!tear
        });
        const line = $("v05LotResultLine");
        if (line && res && res.ok) {
          line.textContent = (tear ? "已撕票认出心意 → " : "顺从纸条结果 → ") + (res.chosen || b);
        }
      } catch (e) {}
    };
    if ($("v05LotDrawBtn")) $("v05LotDrawBtn").addEventListener("click", () => runLot(false));
    if ($("v05LotTearBtn")) $("v05LotTearBtn").addEventListener("click", () => runLot(true));

    const tBtn = $("v05PhoneThoughtBtn");
    if (tBtn) tBtn.addEventListener("click", async () => {
      const r = await jpost("/api/v07/emotional-tension", { op: "thought_of_you" });
      toast((r && r.ok) ? "已轻轻留下想念" : ((r && r.reason) || "未能发送"), "ok");
    });
    const sBtn = $("v05PhoneSickPorridge");
    if (sBtn) sBtn.addEventListener("click", async () => {
      const r = await jpost("/api/v07/v03-ecology", { op: "offer_sick_care", care_kind: "warm_porridge", note: "趁热喝点" });
      toast((r && r.ok) ? "已递出温热白粥" : ((r && r.reason) || "当前无需额外照料"));
    });
    const bBtn = $("v05PhoneBodyWarmDrink");
    if (bBtn) bBtn.addEventListener("click", async () => {
      const r = await jpost("/api/v08/composable-body", { action: "offer_ordinary_body_care", choice: 2 });
      toast((r && r.ok) ? "已泡好一杯温热饮" : ((r && r.reason) || "未能完成"));
    });
    if ($("v05PhoneOpenEmotion")) $("v05PhoneOpenEmotion").addEventListener("click", () => window.v05OpenMappedDrawer("homeEmotionTensionDrawer"));
    box.querySelectorAll("[data-v09-chip]").forEach(chipBtn => {
      chipBtn.addEventListener("click", () => runLivingChip(chipBtn));
    });
    box.querySelectorAll("[data-v05-phone-chat]").forEach(chatBtn => {
      chatBtn.addEventListener("click", () => {
        const promptTxt = chatBtn.getAttribute("data-v05-phone-chat") || "";
        setPhoneOpen(false);
        if (typeof window.nyairoPrefillRoomChat === "function") {
          window.nyairoPrefillRoomChat(promptTxt);
        }
      });
    });
    if ($("v05PhoneOpenPlay")) $("v05PhoneOpenPlay").addEventListener("click", () => window.v05OpenMappedDrawer("homeV04PlayDrawer"));
    if ($("v05PhoneOpenEco")) $("v05PhoneOpenEco").addEventListener("click", () => window.v05OpenMappedDrawer("homeV03EcologyDrawer"));
    if ($("v05PhoneOpenHearth")) $("v05PhoneOpenHearth").addEventListener("click", () => window.v05OpenMappedDrawer("homeHearthDrawer"));
    if ($("v05PhoneOpenAgencyFromMemo")) $("v05PhoneOpenAgencyFromMemo").addEventListener("click", () => window.v05OpenMappedDrawer("homeV02AgencyDepthDrawer"));
    if ($("v05TradeoffSubmitBtn")) {
      $("v05TradeoffSubmitBtn").addEventListener("click", async () => {
        const rt = ($("v05TradeoffTitle") && $("v05TradeoffTitle").value.trim()) || "";
        const nv = ($("v05TradeoffNewVal") && $("v05TradeoffNewVal").value.trim()) || "";
        const cn = ($("v05TradeoffConflict") && $("v05TradeoffConflict").value.trim()) || "";
        const dec = ($("v05TradeoffDec") && $("v05TradeoffDec").value) || "rescale_with_partner";
        if (!rt || !nv || !cn) {
          toast("请写全老承诺、新想法和两边撞车的说明");
          return;
        }
        const r = await jpost("/api/v07/v02-agency-depth", {
          action: "propose_commitment_tradeoff",
          resp_title: rt,
          new_value_cn: nv,
          conflict_note_cn: cn,
          suggested_decision: dec
        });
        if (r && r.ok) {
          toast("已温和提议这条承诺取舍，等 " + who + " 一起拿主意", "ok");
          fetchBookData("memo", undefined, true);
        } else {
          toast((r && r.reason) || "提议承诺取舍未完成");
        }
      });
    }
    const v09 = window.NyairoV09LivingAgency;
    const v09Host = $("v09LivingAgencyPhoneHost");
    if (v09 && v09Host && typeof v09.renderPocketMemoSummary === "function") {
      v09.renderPocketMemoSummary(v09Host);
    }
    const wb = window.NyairoV02WaveB;
    const wbEcoHost = $("v02WaveBPhoneEcologyHost");
    if (wb && wbEcoHost && typeof wb.renderEcologyGrowthCard === "function") {
      wb.renderEcologyGrowthCard(wbEcoHost);
    }
    const lw = window.NyairoV05LivingWorld;
    const ltHost = $("v05LivingTownPhoneHost");
    if (lw && ltHost && typeof lw.renderLivingTownCard === "function") {
      lw.renderLivingTownCard(ltHost);
    }
  }

  function renderSketchTab(box) {
    const d = cache.sketch || {};
    const cm = (d.cm && d.cm.data) || d.cm || {};
    const wp = d.wp || {};
    const wc = d.wc || {};

    const rawStudies = Array.isArray(cm.palette_studies) ? cm.palette_studies : (Array.isArray(cm.palettes) ? cm.palettes : (Array.isArray(cm.album_palettes) ? cm.album_palettes : []));
    const activeStudy = rawStudies.find(st => st && st.source_available !== false && ((Array.isArray(st.dominant_hex) && st.dominant_hex.length) || (Array.isArray(st.colors) && st.colors.length))) || rawStudies[0] || null;
    const colors = activeStudy
      ? (Array.isArray(activeStudy.dominant_hex) && activeStudy.dominant_hex.length
          ? activeStudy.dominant_hex
          : (Array.isArray(activeStudy.colors) ? activeStudy.colors : []))
      : [];
    const swatchHtml = colors.length
      ? colors.slice(0, 6).map(hex => {
          const cleanHex = String(hex || "").replace(/[^#a-fA-F0-9]/g, "") || "#7da6db";
          return '<span class="v05-swatch-chip"><i class="v05-swatch-box" style="background:' + cleanHex + '"></i>' + safeEsc(cleanHex) + '</span>';
        }).join("")
      : '<span style="font-size:12px;color:var(--muted)">还没有从真实画作提取过色板，点右侧「双人试色窗」试试。</span>';

    const bookmarks = Array.isArray(cm.reading_uncertainty_marks)
      ? cm.reading_uncertainty_marks
      : (Array.isArray(cm.reading_bookmarks) ? cm.reading_bookmarks : []);
    const firstMark = bookmarks[0] || null;
    const markSummary = firstMark
      ? ((firstMark.book_title ? ("《" + firstMark.book_title + "》") : "") +
         (firstMark.page ? (" 第 " + firstMark.page + " 页 · ") : (firstMark.book_title ? " · " : "")) +
         (firstMark.passage_hint || firstMark.note || firstMark.title || "已夹好折角"))
      : "暂未标记卡壳段落";
    const lists = (wp.pocket_lists && Array.isArray(wp.pocket_lists.items)) ? wp.pocket_lists.items : [];
    const trioHer = (wc.trio && wc.trio.her && Array.isArray(wc.trio.her.picks)) ? wc.trio.her.picks : [];
    const collHealth = (cm.collection_health && typeof cm.collection_health === "object") ? cm.collection_health : {};
    const collItems = Array.isArray(collHealth.items) ? collHealth.items : [];
    const COLL_STATUS_CN = {
      fresh: "新鲜有效",
      revisited: "重看过",
      stale_source: "来源可能过时",
      resting: "先放着",
      archived: "已收起"
    };
    const COLL_KIND_CN = {
      link: "网页链接",
      article: "文章/书目",
      book: "书目",
      note: "小记",
      image: "图片",
      photo: "照片",
      song: "曲目",
      album_media: "相册图片"
    };
    const collCounts = { fresh: 0, revisited: 0, stale_source: 0, archived: 0 };
    if (collHealth.counts_by_status && typeof collHealth.counts_by_status === "object") {
      Object.keys(collCounts).forEach(k => {
        const n = Number(collHealth.counts_by_status[k]);
        if (Number.isFinite(n) && n >= 0) collCounts[k] = n;
      });
    } else {
      collItems.forEach(it => {
        const st = String((it && it.status) || "fresh").toLowerCase();
        if (Object.prototype.hasOwnProperty.call(collCounts, st)) collCounts[st]++;
      });
    }
    const collRowsHtml = collItems.length
      ? collItems.slice(0, 6).map(it => {
          const iid = String((it && it.item_id) || "");
          const title = String((it && it.title) || "一条共同收藏");
          const kindKey = String((it && it.source_kind) || "link").toLowerCase();
          const stKey = String((it && it.status) || "fresh").toLowerCase();
          const stLabel = (it && it.status_label_cn) || COLL_STATUS_CN[stKey] || "新鲜有效";
          const srcRef = String((it && it.source_ref) || "").trim();
          const note = String((it && it.note_cn) || "");
          return '<div class="v05-pop-row">' +
            '<span><strong>' + safeEsc(title) + '</strong> · ' + safeEsc(COLL_KIND_CN[kindKey] || "收藏") + ' · ' + safeEsc(stLabel) + (srcRef ? (' · 出处：' + safeEsc(srcRef)) : '') + (note ? ('（' + safeEsc(note) + '）') : '') + '</span>' +
            (iid ? (
              '<span style="display:inline-flex;gap:4px;flex-wrap:wrap">' +
                '<button class="v05-pill-btn" type="button" data-v05-coll-curate="' + safeEsc(iid) + '" data-v05-coll-status="revisited">重看过</button>' +
                '<button class="v05-pill-btn" type="button" data-v05-coll-curate="' + safeEsc(iid) + '" data-v05-coll-status="stale_source">标过时</button>' +
              '</span>'
            ) : '') +
          '</div>';
        }).join("")
      : '<p>还没有登记到共同收藏保鲜本的条目；收藏不等于已经读完，也不等于一辈子喜欢。</p>';

    box.innerHTML =
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>像素提色与 6 色试色板</h4><button class="v05-pill-btn" type="button" id="v05PhoneOpenCrossmodal">双人试色窗</button></div>' +
        '<div class="v05-swatch-row">' + swatchHtml + '</div>' +
        '<p>阅读折角书签：' + safeEsc(markSummary) + '</p>' +
      '</div>' +
      '<div class="v05-phone-item" data-v02-batch="4.3-sketch">' +
        '<div class="v05-phone-item-head"><h4>共同收藏保鲜与整理</h4><span>新鲜有效 ' + collCounts.fresh + ' · 重看过 ' + collCounts.revisited + ' · 来源可能过时 ' + collCounts.stale_source + ' · 已收起 ' + collCounts.archived + '</span></div>' +
        collRowsHtml +
        '<div class="v05-inline-form" style="margin-top:6px">' +
          '<input type="text" id="v05CollTitle" maxlength="100" placeholder="添一条共同收藏名称（如：海边木构参考小册）">' +
          '<select id="v05CollKind" aria-label="收藏来源类型">' +
            '<option value="link">网页链接</option>' +
            '<option value="article">文章/书目</option>' +
            '<option value="note">小记</option>' +
            '<option value="image">图片</option>' +
            '<option value="song">曲目</option>' +
          '</select>' +
          '<select id="v05CollStatus" aria-label="收藏状态">' +
            '<option value="fresh">新鲜有效</option>' +
            '<option value="revisited">重看过</option>' +
            '<option value="stale_source">来源可能过时</option>' +
            '<option value="archived">已收起</option>' +
          '</select>' +
          '<input type="text" id="v05CollNote" maxlength="160" placeholder="简短备注（选填）">' +
          '<button class="v05-pill-btn primary" type="button" id="v05CollSubmitBtn">添一条共同收藏 / 标为过时或重看</button>' +
        '</div>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>歌单、收藏、穿搭与作品并排</h4><button class="v05-pill-btn" type="button" id="v05PhoneOpenWardrobe">打开衣柜与收藏夹</button></div>' +
        '<p>公开清单 ' + lists.length + ' 项 · 支持查看已寄达作品的新旧两版对比。</p>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>三样喜欢交换匣</h4><button class="v05-pill-btn" type="button" id="v05PhoneOpenCurio">放入/查看交换匣</button></div>' +
        '<p>公开摆出 ' + trioHer.length + ' 样小物，无打卡倒计时。</p>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>短波气象呼号</h4><button class="v05-pill-btn" type="button" id="v05SyncCallsignBtn">同步呼号</button></div>' +
        '<p id="v05CallsignTxt">短波呼号：点击右侧同步当期离线呼号</p>' +
        '<details class="v09-dev-ledger-fold" style="margin-top:6px">' +
          '<summary style="cursor:pointer;font-size:12px;color:var(--muted)">创作者工具 · 外部房间皮肤图层自检</summary>' +
          '<div class="v05-inline-form" style="margin-top:6px">' +
            '<input type="text" id="v05SvgCheckInp" value="<svg><g id=&quot;sky-outside&quot;/><g id=&quot;window-glass&quot;/><g id=&quot;room-base&quot;/><g id=&quot;lamp-glow&quot;/><g id=&quot;spots&quot;/></svg>">' +
            '<button class="v05-pill-btn primary" type="button" id="v05SvgCheckBtn">检五层皮肤</button>' +
          '</div>' +
          '<p id="v05SvgCheckRes" style="margin-top:4px;font-size:12px;color:var(--muted)">校验外部房间 SVG 皮肤（自动拦脚本与缺层）。</p>' +
        '</details>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneWaveBNewsItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v02WaveBPhoneNewsHost"></div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneInnerSparkItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v05InnerSparkPhoneHost"></div>' +
      '</div>';

    if ($("v05PhoneOpenCrossmodal")) $("v05PhoneOpenCrossmodal").addEventListener("click", () => window.v05OpenMappedDrawer("homeV02CrossmodalDrawer"));
    if ($("v05PhoneOpenWardrobe")) $("v05PhoneOpenWardrobe").addEventListener("click", () => window.v05OpenMappedDrawer("homeWardrobePocketDrawer"));
    if ($("v05PhoneOpenCurio")) $("v05PhoneOpenCurio").addEventListener("click", () => window.v05OpenMappedDrawer("homeCurioTrioDrawer"));
    box.querySelectorAll("[data-v05-coll-curate]").forEach(btn => {
      btn.addEventListener("click", async () => {
        const iid = btn.getAttribute("data-v05-coll-curate") || "";
        const st = btn.getAttribute("data-v05-coll-status") || "revisited";
        if (!iid) return;
        const r = await jpost("/api/v07/v02-crossmodal", {
          action: "curate_shared_collection",
          item_id: iid,
          status: st
        });
        toast((r && r.ok) ? "已更新共同收藏状态" : ((r && r.reason) || "更新收藏状态未完成"), (r && r.ok) ? "ok" : "");
        if (r && r.ok) fetchBookData("sketch", undefined, true);
      });
    });
    if ($("v05CollSubmitBtn")) {
      $("v05CollSubmitBtn").addEventListener("click", async () => {
        const title = ($("v05CollTitle") && $("v05CollTitle").value.trim()) || "";
        const kind = ($("v05CollKind") && $("v05CollKind").value) || "link";
        const status = ($("v05CollStatus") && $("v05CollStatus").value) || "fresh";
        const note = ($("v05CollNote") && $("v05CollNote").value.trim()) || "";
        if (!title) {
          toast("请先填写收藏名称");
          return;
        }
        const payload = {
          action: "curate_shared_collection",
          title: title,
          source_kind: kind,
          status: status
        };
        if (note) payload.note_cn = note;
        const r = await jpost("/api/v07/v02-crossmodal", payload);
        if (r && r.ok) {
          toast("已记入共同收藏保鲜本", "ok");
          fetchBookData("sketch", undefined, true);
        } else {
          toast((r && r.reason) || "保存共同收藏未完成");
        }
      });
    }
    if ($("v05SyncCallsignBtn")) {
      $("v05SyncCallsignBtn").addEventListener("click", async () => {
        try {
          const tw = await jget("/api/v05-stage/twists");
          if ($("v05CallsignTxt") && tw && tw.shortwave_callsign) {
            $("v05CallsignTxt").textContent = "当期离线短波呼号：" + tw.shortwave_callsign;
          }
        } catch (e) {}
      });
    }
    if ($("v05SvgCheckBtn")) {
      $("v05SvgCheckBtn").addEventListener("click", async () => {
        const svg = ($("v05SvgCheckInp") && $("v05SvgCheckInp").value) || "";
        try {
          const r = await jpost("/api/v05-stage/twists", { action: "validate_svg_skin", svg_text: svg });
          if ($("v05SvgCheckRes")) {
            $("v05SvgCheckRes").textContent = (r && r.valid) ? "五层皮肤安全可用（无脚本泄漏）" : ("已拦截：" + ((r && r.reason) || "不合规"));
          }
        } catch (e) {}
      });
    }
    const wb = window.NyairoV02WaveB;
    const wbNewsHost = $("v02WaveBPhoneNewsHost");
    if (wb && wbNewsHost && typeof wb.renderNewsLayeringCard === "function") {
      wb.renderNewsLayeringCard(wbNewsHost);
    }
    const lw = window.NyairoV05LivingWorld;
    const spHost = $("v05InnerSparkPhoneHost");
    if (lw && spHost && typeof lw.renderInnerSparkCard === "function") {
      lw.renderInnerSparkCard(spHost);
    }
  }

  function pickCount(v) {
    const n = Number(v);
    return (Number.isFinite(n) && n >= 0) ? Math.floor(n) : null;
  }

  function listFrom(raw, keys) {
    if (Array.isArray(raw)) return raw;
    if (!raw || typeof raw !== "object") return [];
    const ks = keys || ["items", "entries", "list"];
    for (let i = 0; i < ks.length; i++) {
      if (Array.isArray(raw[ks[i]])) return raw[ks[i]];
    }
    return [];
  }

  function pickText() {
    for (let i = 0; i < arguments.length; i++) {
      const v = arguments[i];
      if (typeof v === "string" && v.trim()) return v.trim();
    }
    return "";
  }

  function groundStatusCN(raw) {
    const k = String(raw || "").toUpperCase();
    if (!k) return "已记录";
    if (k === "PRIVATE_UNSHARED") return "";
    if (k.indexOf("PENDING") >= 0 || k.indexOf("UNSEEN") >= 0 || k.indexOf("UNRESOLVED") >= 0) return "待轻声对齐";
    if (k.indexOf("RESOLVED") >= 0 || k.indexOf("CLARIFIED") >= 0 || k.indexOf("RECONCILED") >= 0) return "已澄清";
    if (k === "AGREED" || k.indexOf("ALIGN") >= 0 || k.indexOf("CONFIRM") >= 0) return "已对齐";
    return "已记录";
  }

  function receiptCN(raw) {
    const k = String(raw || "").toUpperCase();
    if (!k) return "";
    if (k.indexOf("DELIVER") >= 0) return "已送达";
    if (k === "READ" || k.indexOf("SEEN") >= 0 || k.indexOf("VIEW") >= 0) return "已看到";
    if (k.indexOf("AGREE") >= 0 || k.indexOf("CONFIRM") >= 0 || k.indexOf("ACK") >= 0) return "已确认";
    return "已记录";
  }

  function recallLevelCN(raw, fallback) {
    const k = String(raw || "").toUpperCase();
    if (k.indexOf("CLEAR") >= 0 || k.indexOf("VIVID") >= 0 || k.indexOf("EXACT") >= 0) return "记忆仍很清晰";
    if (k.indexOf("GIST") >= 0 || k.indexOf("OUTLINE") >= 0 || k.indexOf("SUMMARY") >= 0) return "只记得大意";
    if (k.indexOf("RANGE") >= 0 || k.indexOf("BLUR") >= 0 || k.indexOf("FUZZY") >= 0) return "只剩模糊范围";
    if (k.indexOf("UNAVAIL") >= 0 || k.indexOf("FORGOT") >= 0) return "已经记不起来了";
    if (k.indexOf("HELD") >= 0 || k.indexOf("PROTECT") >= 0) return "已守护";
    return fallback || "";
  }

  function commonGroundPhoneCardHtml(cgDoc) {
    const doc = cgDoc || {};
    const ok = !!(doc.ok && !doc.unavailable && (doc.data || doc.common_ground));
    if (!ok) {
      const reason = pickText(doc.reason) || "共同理解模块暂未连接，稍后会自动对齐。";
      return '<div class="v05-phone-item" id="v05PhoneCommonGround">' +
        '<div class="v05-phone-item-head"><h4>共同理解与误会对齐</h4></div>' +
        '<p style="color:var(--muted)">' + safeEsc(reason) + '</p>' +
      '</div>';
    }
    const cg = doc.data || doc.common_ground || {};
    const items = listFrom(cg.items || cg.common_ground_items || cg.understandings)
      .filter(it => it && typeof it === "object" && String(it.ground_status || it.status || "").toUpperCase() !== "PRIVATE_UNSHARED");
    const moves = listFrom(cg.unseen_moves || cg.unseen_move_queries || cg.partner_clarifications || cg.clarifications)
      .filter(mv => mv && typeof mv === "object" && pickText(mv.object_id, mv.item_id, mv.ref_id, mv.move_id));
    const dualCount = listFrom(cg.dual_rationale_decisions).length;
    const missedCount = listFrom(cg.missed_moment_reconnections).length;
    const rows = [];
    items.slice(0, 3).forEach(it => {
      const title = pickText(it.title_cn, it.summary_cn, it.title, it.topic_cn, it.summary) || "一件彼此说好的小事";
      const statusText = groundStatusCN(it.ground_status || it.status);
      const receiptText = receiptCN(it.delivery_state || it.receipt_stage || it.communication_receipt || it.delivery_receipt);
      const note = pickText(it.note_cn, it.detail_cn);
      rows.push(
        '<div class="v05-pop-row"><span><strong>' + safeEsc(title) + '</strong>' +
        (statusText ? ' · ' + safeEsc(statusText) : "") +
        (receiptText ? ' · 回执' + safeEsc(receiptText) : "") +
        (note && note !== title ? '<br><span style="font-size:11px;color:var(--fg-2)">' + safeEsc(note) + '</span>' : "") +
        '</span></div>'
      );
    });
    moves.slice(0, 2).forEach(mv => {
      const label = pickText(mv.object_label_cn, mv.object_title_cn, mv.title_cn, mv.object_label, mv.summary_cn) || "一件挪动过的小物";
      const spot = pickText(mv.partner_told_spot, mv.spot_cn, mv.current_spot_cn);
      rows.push(
        '<div class="v05-pop-row"><span><strong>' + safeEsc(label) + '</strong> · 没看见挪动' +
        (spot ? ' · 现在在' + safeEsc(spot) : "") +
        '</span></div>'
      );
    });
    if (!rows.length) {
      rows.push('<div class="v05-pop-row"><span style="color:var(--muted)">眼下没有需要对齐的小事，也没有没看见的挪物。</span></div>');
    }
    return '<div class="v05-phone-item" id="v05PhoneCommonGround">' +
      '<div class="v05-phone-item-head"><h4>共同理解与误会对齐</h4><span class="v09-phone-clock-badge">只读</span></div>' +
      '<p>说好的小事 ' + items.length + ' 件 · 没看见的挪物 ' + moves.length + ' 件' +
      (dualCount ? ' · 双人理由 ' + dualCount + ' 条' : "") +
      (missedCount ? ' · 错过小事 ' + missedCount + ' 件' : "") + '</p>' +
      rows.join("") +
    '</div>';
  }

  function normalizeRecallTier(raw) {
    const k = String(raw || "").trim().toUpperCase();
    if (!k) return "";
    if (k.indexOf("CLEAR") >= 0 || k.indexOf("VIVID") >= 0 || k.indexOf("EXACT") >= 0) return "EXACT";
    if (k.indexOf("RANGE") >= 0 || k.indexOf("BLUR") >= 0 || k.indexOf("FUZZY") >= 0) return "RANGE";
    if (k.indexOf("GIST") >= 0 || k.indexOf("OUTLINE") >= 0 || k.indexOf("SUMMARY") >= 0) return "GIST";
    if (k.indexOf("UNAVAIL") >= 0 || k.indexOf("FORGOT") >= 0) return "UNAVAILABLE";
    return "";
  }

  function recallSampleHtml(sample, fallbackClarity) {
    if (typeof sample === "string") {
      const txt = sample.trim();
      return txt ? safeEsc(txt) : "";
    }
    if (!sample || typeof sample !== "object") return "";
    const rawClarity = pickText(sample.clarity, sample.level, sample.grade, fallbackClarity);
    const clarity = normalizeRecallTier(rawClarity) || String(rawClarity || "").trim().toUpperCase();
    const text = pickText(
      sample.title_cn,
      sample.summary_cn,
      sample.projected_text,
      sample.gist_summary,
      sample.title,
      sample.summary,
      sample.text
    );
    const fdr = (sample.fuzzy_date_range && typeof sample.fuzzy_date_range === "object") ? sample.fuzzy_date_range : null;
    const periodLabel = (clarity === "RANGE" && fdr) ? pickText(fdr.period_label) : "";
    const attr = String(pickText(sample.attribution, sample.attribution_mode) || "").toUpperCase();
    const provenance = pickText(sample.archive_provenance_cn);
    const isArchiveChecked = (attr === "CHECKED_RECORD_NOT_SPONTANEOUS_MEMORY") || !!provenance;

    const parts = [];
    if (periodLabel && (!text || text.indexOf(periodLabel) < 0)) {
      parts.push('<span style="color:var(--muted)">' + safeEsc(periodLabel) + '</span>');
    }
    if (text) {
      parts.push(safeEsc(text));
    }
    if (!parts.length && !isArchiveChecked) return "";
    let html = parts.join(" · ");
    if (isArchiveChecked) {
      const badgeLabel = provenance || "刚翻过旧手账/相册";
      const badge = '<span class="v09-phone-clock-badge" style="color:var(--accent);background:var(--accent-soft);box-shadow:inset 0 0 0 .5px var(--accent-line)">' + safeEsc(badgeLabel) + '</span>';
      html = html ? (html + " " + badge) : badge;
    }
    return html;
  }

  function recallProjectionPhoneCardHtml(rpDoc) {
    const doc = rpDoc || {};
    const ok = !!(doc.ok && !doc.unavailable && (doc.data || doc.recall_projection));
    if (!ok) {
      const reason = pickText(doc.reason) || "回忆清晰度模块暂未连接，稍后自动投影。";
      return '<div class="v05-phone-item" id="v05PhoneRecallProjection">' +
        '<div class="v05-phone-item-head"><h4>记忆清晰度与忘记状态</h4></div>' +
        '<p style="color:var(--muted)">' + safeEsc(reason) + '</p>' +
      '</div>';
    }
    const rp = doc.data || doc.recall_projection || {};
    const policyNote = pickText(rp.two_stage_policy_note_cn) || "超过两周的小事平时只留大概时节与印象；翻看旧手账或相册后才核对准日子";
    const policyLine = '<p style="font-size:11px;color:var(--muted);margin:2px 0 6px">' + safeEsc(policyNote) + '</p>';
    const rawBuckets = listFrom(rp.buckets || rp.levels || rp.distribution || rp.tiers, ["items", "buckets", "levels", "list"]);
    const rows = [];
    const seen = {};
    rawBuckets.forEach(bk => {
      if (!bk || typeof bk !== "object") return;
      const code = pickText(bk.level, bk.grade, bk.tier, bk.bucket);
      const label = recallLevelCN(code, pickText(bk.label_cn, bk.title_cn));
      if (!label || seen[label]) return;
      seen[label] = true;
      const cnt = pickCount(bk.count != null ? bk.count : (bk.total != null ? bk.total : bk.memory_count));
      const samples = listFrom(bk.samples || bk.examples || bk.titles || bk.items, ["items", "samples", "examples"])
        .map(s => recallSampleHtml(s, code))
        .filter(Boolean);
      rows.push(
        '<div class="v05-pop-row"><span><strong>' + safeEsc(label) + '</strong>' +
        (cnt != null ? ' · ' + cnt + ' 段' : "") +
        (samples.length ? '<br><span style="font-size:11px;color:var(--fg-2)">' + samples.slice(0, 3).join(" · ") + '</span>' : "") +
        '</span></div>'
      );
    });
    if (!rows.length) {
      const flatItems = listFrom(rp.direct_recall_items || rp.items || rp.samples, ["items", "samples", "entries", "list"]);
      const grouped = { EXACT: [], RANGE: [], GIST: [], UNAVAILABLE: [], OTHER: [] };
      flatItems.forEach(item => {
        if (typeof item === "string") {
          const h = recallSampleHtml(item, "");
          if (h) grouped.OTHER.push(h);
          return;
        }
        if (!item || typeof item !== "object") return;
        const tier = normalizeRecallTier(pickText(item.clarity, item.level, item.grade, item.tier));
        if (tier === "UNAVAILABLE") {
          grouped.UNAVAILABLE.push("");
          return;
        }
        const h = recallSampleHtml(item, tier);
        if (!h) return;
        if (tier && grouped[tier]) grouped[tier].push(h);
        else grouped.OTHER.push(h);
      });
      const cc = (rp.clarity_counts && typeof rp.clarity_counts === "object") ? rp.clarity_counts : {};
      const defs = [
        ["EXACT", "记忆仍很清晰", rp.clear_count != null ? rp.clear_count : (rp.vivid_count != null ? rp.vivid_count : (rp.exact_count != null ? rp.exact_count : cc.EXACT)), rp.clear_memories || rp.vivid_memories],
        ["RANGE", "只剩模糊范围", rp.blurry_count != null ? rp.blurry_count : (rp.fuzzy_count != null ? rp.fuzzy_count : (rp.range_count != null ? rp.range_count : cc.RANGE)), rp.blurry_memories || rp.fuzzy_scope || rp.range_memories],
        ["GIST", "只记得大意", rp.gist_count != null ? rp.gist_count : cc.GIST, rp.gist_memories || rp.gist_outline],
        ["UNAVAILABLE", "已经记不起来了", rp.unavailable_count != null ? rp.unavailable_count : cc.UNAVAILABLE, null]
      ];
      defs.forEach(def => {
        const tier = def[0];
        const label = def[1];
        const extraSamples = def[3]
          ? listFrom(def[3], ["items", "samples", "examples"]).map(s => recallSampleHtml(s, tier)).filter(Boolean)
          : [];
        const samples = grouped[tier].filter(Boolean).concat(extraSamples);
        const directCnt = pickCount(def[2]);
        const cnt = (directCnt != null) ? directCnt : (grouped[tier].length || extraSamples.length || null);
        if (cnt == null && !samples.length) return;
        rows.push(
          '<div class="v05-pop-row"><span><strong>' + label + '</strong>' +
          (cnt != null ? ' · ' + cnt + ' 段' : "") +
          (samples.length ? '<br><span style="font-size:11px;color:var(--fg-2)">' + samples.slice(0, 3).join(" · ") + '</span>' : "") +
          '</span></div>'
        );
      });
      if (grouped.OTHER.length) {
        rows.push(
          '<div class="v05-pop-row"><span style="font-size:11px;color:var(--fg-2)">' +
          grouped.OTHER.slice(0, 3).join(" · ") +
          '</span></div>'
        );
      }
    }
    const heldDirect = pickCount(rp.held_count != null ? rp.held_count : rp.protected_count);
    const heldItems = listFrom(rp.held_memories || rp.protected_memories, ["items", "entries", "list"]);
    const heldCount = (heldDirect != null) ? heldDirect : (heldItems.length || null);
    let heldLine = "";
    if (heldCount != null && heldCount > 0) {
      heldLine = '<p>已守护 ' + heldCount + ' 段，暂时不会被忘记。</p>';
    }
    if (!rows.length) {
      const summary = pickText(rp.summary_cn, rp.note_cn);
      rows.push('<div class="v05-pop-row"><span style="color:var(--muted)">' + safeEsc(summary || "眼下没有可展示的清晰度分布，如实留白。") + '</span></div>');
    }
    return '<div class="v05-phone-item" id="v05PhoneRecallProjection">' +
      '<div class="v05-phone-item-head"><h4>记忆清晰度与忘记状态</h4><span class="v09-phone-clock-badge">只读</span></div>' +
      policyLine + heldLine + rows.join("") +
    '</div>';
  }

  function renderMemoriesTab(box) {
    const d = cache.memories || {};
    const lc = d.lc || {};
    const ee = (d.ee && d.ee.data) || d.ee || {};
    const rm = (d.rm && d.rm.data) || d.rm || {};
    const sc = d.sc || {};
    const cg = d.cg || {};
    const rp = d.rp || {};

    const myRenderSeq = renderSeq;
    const idioms = Array.isArray(ee.shared_idioms) ? ee.shared_idioms : [];
    const frhShared = lc.first_room_habits && lc.first_room_habits.shared_habits;
    const rawHabits = (frhShared && Array.isArray(frhShared.items))
      ? frhShared.items
      : (Array.isArray(frhShared)
          ? frhShared
          : ((lc.habits && Array.isArray(lc.habits.items)) ? lc.habits.items : []));
    const habits = rawHabits.filter(hb => !hb || typeof hb === "string" || String(hb.status || "ACTIVE").toUpperCase() !== "RETIRED");
    const habitCount = (habits.length > 0)
      ? habits.length
      : ((frhShared && typeof frhShared.active_count === "number") ? frhShared.active_count : 0);
    const habitRowsHtml = habits.length
      ? habits.slice(0, 3).map(hb => {
          const title = (typeof hb === "string") ? hb : ((hb && (hb.title || hb.label_cn || hb.summary_cn || hb.note)) || "一条共同习惯");
          return '<div class="v05-pop-row"><span>' + safeEsc(title) + '</span></div>';
        }).join("")
      : "";
    const modeLabel = formatRuntimeModeCN((rm.runtime_mode && rm.runtime_mode.mode) || rm.mode || "NORMAL");
    const suitCount = Array.isArray(sc.suitcases) ? sc.suitcases.length : 0;
    const archivePickSeeds = [
      { ref: "town_postmark", label: "缺角站台邮戳" },
      { ref: "window_tea_habit", label: "窗边热茶习惯" },
      { ref: "frost_sketch_note", label: "雾窗留言剪影" }
    ];
    habits.slice(0, 2).forEach((hb, i) => {
      const hTitle = (typeof hb === "string") ? hb : ((hb && (hb.title || hb.label_cn || hb.summary_cn)) || "");
      const hRef = (hb && typeof hb === "object" && (hb.habit_id || hb.id)) ? String(hb.habit_id || hb.id) : ("habit_" + (i + 1));
      if (hTitle) archivePickSeeds.push({ ref: hRef, label: hTitle.slice(0, 12) });
    });
    const archivePickHtml = archivePickSeeds.map(it =>
      '<button class="v05-lw-chip v05-archive-pick-chip" type="button" data-archive-pick-ref="' + safeEsc(it.ref) + '" data-archive-pick-label="' + safeEsc(it.label) + '">' + safeEsc(it.label) + '</button>'
    ).join("");

    box.innerHTML =
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>回忆双层灯光与首日房间对照</h4></div>' +
        '<div class="v05-seg-group">' +
          '<button class="v05-seg-btn ' + (lanternLayer === "then_only" ? "active" : "") + '" type="button" id="v05LanternThen">只亮当年快照</button>' +
          '<button class="v05-seg-btn ' + (lanternLayer === "with_later_context" ? "active" : "") + '" type="button" id="v05LanternLater">点亮后来重画与回望</button>' +
        '</div>' +
        '<p>共同习惯 ' + habitCount + ' 条 · 默契暗语 ' + idioms.length + ' 组 · 不篡改当年原貌。</p>' +
        habitRowsHtml +
        '<div class="v05-pop-actions">' +
          '<button class="v05-pill-btn" type="button" id="v05PhoneOpenLongterm">首日对照、礼物与回忆灯</button>' +
          '<button class="v05-pill-btn" type="button" id="v05PhoneOpenEchoes">默契暗语与给未来留题</button>' +
          '<button class="v05-pill-btn" type="button" id="v05PhoneOpenAgency">品味演化和四档清晰度</button>' +
        '</div>' +
      '</div>' +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>省电休眠档与便携搬家行李箱</h4><button class="v05-pill-btn" type="button" id="v05PhoneOpenRuntime">完整体检与行李箱</button></div>' +
        '<p>当前运行档：' + safeEsc(modeLabel) + ' · 本地行李箱归档 ' + suitCount + ' 份。</p>' +
        '<div class="v05-pop-actions">' +
          '<button class="v05-pill-btn" type="button" id="v05ModeNormalBtn">日常节奏</button>' +
          '<button class="v05-pill-btn" type="button" id="v05ModeEcoBtn">省电 10% 小步</button>' +
          '<button class="v05-pill-btn" type="button" id="v05ModeSleepBtn">安静休眠</button>' +
        '</div>' +
      '</div>' +
      commonGroundPhoneCardHtml(cg) +
      recallProjectionPhoneCardHtml(rp) +
      '<div class="v05-phone-item">' +
        '<div class="v05-phone-item-head"><h4>三行白话真实度回执与烟火档位</h4></div>' +
        '<p id="v05ReceiptLine">正在核对本地真实度回执…</p>' +
        '<p id="v05SixthDimReceiptLine" style="display:none;font-size:12px;opacity:0.75"></p>' +
        '<div class="v05-pop-actions" hidden>' +
          '<button class="v05-pill-btn" type="button" id="v05InkDialOffline">离线 0 元档</button>' +
          '<button class="v05-pill-btn" type="button" id="v05InkDialAmber">微醺一毛档</button>' +
          '<button class="v05-pill-btn" type="button" id="v05InkDialLocal">本机小模型</button>' +
        '</div>' +
        '<div class="v05-lw-card-sub" id="v05SmokeKnobSection" style="margin-top:8px">' +
          '<div class="v05-lw-subhead"><span>烟火气三档旋钮</span><span class="v05-lw-pill" id="v05SmokeKnobStatus" data-smoke-knob-value="offline_zero">零耗离线</span></div>' +
          '<div class="v05-mem-smoke-row" id="v05SmokeKnobGroup">' +
            '<button class="v05-pill-btn" type="button" id="v05SmokeKnobOffline" data-smoke-knob="offline_zero">零耗离线</button>' +
            '<button class="v05-pill-btn" type="button" id="v05SmokeKnobLightInk" data-smoke-knob="light_ink">轻墨点缀</button>' +
            '<button class="v05-pill-btn" type="button" id="v05SmokeKnobLocalSmall" data-smoke-knob="local_small_model">本机小模型</button>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05MemSeasonalArchiveCard">' +
        '<div class="v05-phone-item-head"><h4>书架顶层 · 季节轻合订归档</h4></div>' +
        '<div class="v05-phone-item-b">' +
          '<div id="v05SeasonalArchiveList" class="v05-lw-muted">加载季刊书架中…</div>' +
          '<div class="v05-lw-muted" style="margin-top:6px;font-size:11.5px">点选想收进这一卷的日常纪念：</div>' +
          '<div class="v05-lw-chip-row" id="v05ArchiveQuickChips" style="margin:4px 0 6px">' + archivePickHtml + '</div>' +
          '<div class="v05-lw-inline-form">' +
            '<input class="v05-lw-input" id="v05ArchiveSeasonInput" type="text" value="2026-autumn" placeholder="时节标签（如 2026-autumn）" />' +
            '<input class="v05-lw-input" id="v05ArchiveTitleInput" type="text" placeholder="给这本小合订起个名字" />' +
            '<input class="v05-lw-input" id="v05ArchiveRefsInput" type="text" placeholder="点上方小卡片自动带入（也可手填）" />' +
            '<button class="v05-pill-btn" type="button" id="v05ArchiveSeasonalBtn">合订归架</button>' +
          '</div>' +
          '<div id="v05ArchiveFeedback" class="v05-lw-feedback"></div>' +
        '</div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05MemSuitcaseCard">' +
        '<div class="v05-phone-item-head"><h4>随身手提箱 · 拆箱前 3 行预演</h4></div>' +
        '<div class="v05-phone-item-b">' +
          '<div class="v05-lw-inline-form">' +
            '<input class="v05-lw-input" id="v05SuitcaseTargetWorldInput" type="text" placeholder="要搬去的新小镇名称（选填）" />' +
            '<label class="v05-lw-chip"><input type="checkbox" id="v05SuitcaseCrossWorldChk" /> 跨小镇搬家</label>' +
          '</div>' +
          '<div class="v05-pop-actions" style="margin-top:6px">' +
            '<button class="v05-pill-btn" type="button" id="v05SuitcasePreviewBtn">3 行预演</button>' +
            '<button class="v05-pill-btn" type="button" id="v05SuitcaseImportBtn">确认拆箱搬入</button>' +
          '</div>' +
          '<div id="v05SuitcasePreviewLines" class="v05-mem-preview-box">点击「3 行预演」先核对日期、小镇与旧物清点。</div>' +
          '<div id="v05SuitcaseFeedback" class="v05-lw-feedback"></div>' +
        '</div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneSkillBookItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v02SkillBookPhoneHost"></div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneDriftItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v02DriftPhoneHost"></div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneHonestUXItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v02HonestUXPhoneHost"></div>' +
      '</div>' +
      '<div class="v05-phone-item" id="v05PhoneWaveBLineageItem" style="padding:0;background:transparent;border:none">' +
        '<div id="v02WaveBPhoneLineageDeviceHost"></div>' +
      '</div>';

    if ($("v05LanternThen")) $("v05LanternThen").addEventListener("click", () => { lanternLayer = "then_only"; fetchBookData("memories", undefined, true); });
    if ($("v05LanternLater")) $("v05LanternLater").addEventListener("click", () => { lanternLayer = "with_later_context"; fetchBookData("memories", undefined, true); });
    if ($("v05PhoneOpenLongterm")) $("v05PhoneOpenLongterm").addEventListener("click", () => window.v05OpenMappedDrawer("homeLongtermDrawer"));
    if ($("v05PhoneOpenEchoes")) $("v05PhoneOpenEchoes").addEventListener("click", () => window.v05OpenMappedDrawer("homeEmergentEchoesDrawer"));
    if ($("v05PhoneOpenAgency")) $("v05PhoneOpenAgency").addEventListener("click", () => window.v05OpenMappedDrawer("homeV02AgencyDepthDrawer"));
    if ($("v05PhoneOpenRuntime")) $("v05PhoneOpenRuntime").addEventListener("click", () => window.v05OpenMappedDrawer("homeV02RuntimeMigrationDrawer"));

    const syncInkDialActive = activeMode => {
      const mapping = {
        offline_zero: "v05InkDialOffline",
        micro_amber: "v05InkDialAmber",
        local_small_model: "v05InkDialLocal"
      };
      Object.keys(mapping).forEach(k => {
        const el = $(mapping[k]);
        if (el) el.classList.toggle("primary", k === activeMode);
      });
    };
    const SMOKE_KNOB_LABEL_CN = {
      offline_zero: "零耗离线",
      light_ink: "轻墨点缀",
      micro_amber: "轻墨点缀",
      local_small_model: "本机小模型"
    };
    const humanizeReceiptText = raw => {
      return String(raw || "")
        .replace(/[（(]\s*S05-\d+\s*[）)]/gi, "")
        .replace(/\[S05-\d+\]/gi, "")
        .replace(/\bS05-\d+\s*[:：]\s*/gi, "")
        .replace(/[（(]\s*R\d+\s*[）)]/g, "")
        .replace(/\s{2,}/g, " ")
        .trim();
    };
    const syncSmokeKnobActive = activeKnob => {
      const key = activeKnob || "offline_zero";
      const mapping = {
        offline_zero: "v05SmokeKnobOffline",
        light_ink: "v05SmokeKnobLightInk",
        local_small_model: "v05SmokeKnobLocalSmall"
      };
      Object.keys(mapping).forEach(k => {
        const btn = $(mapping[k]);
        if (btn) btn.classList.toggle("primary", k === key);
      });
      const stEl = $("v05SmokeKnobStatus");
      if (stEl) {
        stEl.textContent = SMOKE_KNOB_LABEL_CN[key] || "零耗离线";
        if (typeof stEl.setAttribute === "function") stEl.setAttribute("data-smoke-knob-value", key);
      }
    };
    const archiveRefLabelMap = {
      town_postmark: "缺角站台邮戳",
      window_tea_habit: "窗边热茶习惯",
      frost_sketch_note: "雾窗留言剪影"
    };
    archivePickSeeds.forEach(s => { archiveRefLabelMap[s.ref] = s.label; });
    const renderSeasonalArchiveList = lcDoc => {
      const listEl = $("v05SeasonalArchiveList");
      if (!listEl) return;
      const vols = (lcDoc && Array.isArray(lcDoc.seasonal_volumes) && lcDoc.seasonal_volumes) ||
        (lcDoc && lcDoc.first_room_habits && Array.isArray(lcDoc.first_room_habits.seasonal_volumes) && lcDoc.first_room_habits.seasonal_volumes) ||
        [];
      listEl.innerHTML = "";
      if (!vols.length) {
        listEl.textContent = "顶层书架尚未收卷，日常记忆保持轻量零负担。";
        return;
      }
      vols.forEach(vol => {
        const row = document.createElement("div");
        row.className = "v05-lw-chip-row";
        const chip = document.createElement("span");
        chip.className = "v05-lw-chip";
        const refs = Array.isArray(vol.item_refs) ? vol.item_refs.map(r => archiveRefLabelMap[r] || r).join("、") : "";
        chip.textContent = (vol.season_label || "") + " · " + (vol.title_cn || "季节合订") + (refs ? "（含：" + refs + "）" : "");
        row.appendChild(chip);
        listEl.appendChild(row);
      });
    };
    const renderReceiptFromDocs = tw => {
      const rmDoc = (cache.memories || {}).rm || {};
      const rmSc = rmDoc.antipuppet_scorecard || {};
      const receiptText = humanizeReceiptText(
        (tw && (tw.scorecard_receipt || tw.sixth_dim_receipt_cn)) ||
        rmSc.plain_chinese_receipt ||
        rmSc.sixth_dim_receipt_cn ||
        rmDoc.sixth_dim_receipt_cn ||
        ""
      );
      if ($("v05ReceiptLine") && receiptText) {
        $("v05ReceiptLine").textContent = receiptText;
      }
      const sdEl = $("v05SixthDimReceiptLine");
      const sixthDim = (rmSc.sixth_dim || rmDoc.sixth_dim || rmDoc.sixth_dimension || null);
      const sdText = humanizeReceiptText((tw && tw.sixth_dim_receipt_cn) || (sixthDim && (sixthDim.sixth_dim_receipt_cn || sixthDim.receipt_cn)) || "");
      if (sdEl && sdText && sdText !== receiptText) {
        sdEl.textContent = sdText;
        sdEl.style.display = "";
      } else if (sdEl) {
        sdEl.style.display = "none";
      }
    };
    renderReceiptFromDocs(null);
    const cachedMem = cache.memories || {};
    renderSeasonalArchiveList(cachedMem.lc || cachedMem.longterm || cachedMem.long_companionship || cachedMem.longCompanionship || null);
    jget("/api/v07/long-companionship").then(lc => {
      if (!phoneOpen || activeTab !== "memories" || myRenderSeq !== renderSeq) return;
      const dLc = (lc && lc.data) ? lc.data : lc;
      renderSeasonalArchiveList(dLc);
    }).catch(() => {});

    const bindDial = (id, mode, msg) => {
      const btn = $(id);
      if (!btn) return;
      btn.addEventListener("click", async () => {
        try {
          const r = await jpost("/api/v05-stage/twists", { action: "set_ink_dial", mode: mode });
          if (r && r.ok) {
            syncInkDialActive(mode);
            toast(msg, "ok");
            fetchBookData("memories", undefined, true);
          } else {
            toast((r && r.reason) || "未能切换烟火档位");
          }
        } catch (e) {}
      });
    };
    bindDial("v05InkDialOffline", "offline_zero", "已切为纯离线 0 元烟火档");
    bindDial("v05InkDialAmber", "micro_amber", "已切为月均一毛微醺轻墨档");
    bindDial("v05InkDialLocal", "local_small_model", "已切为本机小模型零花费档");

    const bindSmokeKnob = (id, tier, msg) => {
      const btn = $(id);
      if (!btn) return;
      btn.addEventListener("click", async () => {
        try {
          const r = await jpost("/api/v05/living-town", { action: "set_smoke_knob", smoke_knob: tier });
          if (r && r.ok !== false) {
            syncSmokeKnobActive(tier);
            const dialMode = tier === "light_ink" ? "micro_amber" : tier;
            jpost("/api/v05-stage/twists", { action: "set_ink_dial", mode: dialMode }).catch(() => {});
            toast(msg, "ok");
          } else {
            toast((r && (r.reason || r.detail || r.reason_code)) || "未能切换烟火气档位");
          }
        } catch (e) {}
      });
    };
    bindSmokeKnob("v05SmokeKnobOffline", "offline_zero", "烟火气旋钮已设为纯离线零耗");
    bindSmokeKnob("v05SmokeKnobLightInk", "light_ink", "烟火气旋钮已设为轻墨点缀");
    bindSmokeKnob("v05SmokeKnobLocalSmall", "local_small_model", "烟火气旋钮已设为本机小模型");

    if (box && typeof box.querySelectorAll === "function") {
      box.querySelectorAll("[data-archive-pick-ref]").forEach(chipBtn => {
        chipBtn.addEventListener("click", () => {
          chipBtn.classList.toggle("is-picked");
          const refsInp = $("v05ArchiveRefsInput");
          const titleInp = $("v05ArchiveTitleInput");
          const pickedRefs = [];
          box.querySelectorAll("[data-archive-pick-ref]").forEach(b => {
            if (b.classList && b.classList.contains("is-picked")) {
              const rf = b.getAttribute("data-archive-pick-ref");
              if (rf) pickedRefs.push(rf);
            }
          });
          if (refsInp) refsInp.value = pickedRefs.join(", ");
          if (titleInp && !String(titleInp.value || "").trim() && pickedRefs.length) {
            titleInp.value = "深秋窗边小合订";
          }
        });
      });
    }

    if ($("v05ArchiveSeasonalBtn")) {
      $("v05ArchiveSeasonalBtn").addEventListener("click", async () => {
        const season = (($("v05ArchiveSeasonInput") && $("v05ArchiveSeasonInput").value) || "").trim() || "2026-autumn";
        const title = (($("v05ArchiveTitleInput") && $("v05ArchiveTitleInput").value) || "").trim() || "季节合订卷";
        const rawRefs = (($("v05ArchiveRefsInput") && $("v05ArchiveRefsInput").value) || "").trim();
        const refs = rawRefs ? rawRefs.split(/[,，、\s]+/).map(s => s.trim()).filter(Boolean) : ["town_postmark"];
        const fb = $("v05ArchiveFeedback");
        try {
          const r = await jpost("/api/v07/long-companionship", {
            op: "archive_seasonal_volume",
            action: "archive_seasonal_volume",
            season_label: season,
            title_cn: title,
            item_refs: refs
          });
          if (r && r.ok !== false) {
            if (fb) fb.textContent = "已合订放上顶层书架";
            renderSeasonalArchiveList((r && (r.data || r)) || null);
            fetchBookData("memories", undefined, true);
          } else if (fb) {
            fb.textContent = (r && (r.reason || r.detail || r.reason_code)) || "未能归档";
          }
        } catch (e) {
          if (fb) fb.textContent = (e && e.message) || "归档请求未通过";
        }
      });
    }

    if ($("v05SuitcasePreviewBtn")) {
      $("v05SuitcasePreviewBtn").addEventListener("click", async () => {
        const box = $("v05SuitcasePreviewLines");
        const fb = $("v05SuitcaseFeedback");
        const targetWorld = (($("v05SuitcaseTargetWorldInput") && $("v05SuitcaseTargetWorldInput").value) || "").trim();
        const crossMove = Boolean($("v05SuitcaseCrossWorldChk") && $("v05SuitcaseCrossWorldChk").checked);
        const payload = { action: "preview" };
        if (targetWorld) payload.target_world_id = targetWorld;
        if (crossMove) payload.cross_world_move = true;
        try {
          const r = await jpost("/api/v07/suitcase", payload);
          const dPreview = (r && r.data) ? r.data : (r || {});
          const lines = dPreview.preview_lines_cn || dPreview.plain_preview_lines_cn ||
            (dPreview.suitcase_preview && dPreview.suitcase_preview.plain_preview_lines_cn);
          if (box) {
            if (Array.isArray(lines) && lines.length) {
              box.textContent = lines.slice(0, 3).join("\n");
            } else if (typeof dPreview.plain_preview_cn === "string" && dPreview.plain_preview_cn) {
              box.textContent = dPreview.plain_preview_cn;
            } else {
              box.textContent = "预演完成，尚无额外条目摘要。";
            }
          }
          if (fb && r && r.ok !== false) fb.textContent = "已核对 3 行零写入预演";
        } catch (e) {
          if (fb) fb.textContent = (e && e.message) || "预演未成功";
        }
      });
    }

    if ($("v05SuitcaseImportBtn")) {
      $("v05SuitcaseImportBtn").addEventListener("click", async () => {
        const fb = $("v05SuitcaseFeedback");
        const targetWorld = (($("v05SuitcaseTargetWorldInput") && $("v05SuitcaseTargetWorldInput").value) || "").trim();
        const crossMove = Boolean($("v05SuitcaseCrossWorldChk") && $("v05SuitcaseCrossWorldChk").checked);
        const payload = { action: "import" };
        if (targetWorld) payload.target_world_id = targetWorld;
        if (crossMove) payload.cross_world_move = true;
        try {
          const r = await jpost("/api/v07/suitcase", payload);
          if (fb) fb.textContent = (r && r.ok !== false) ? "手提箱拆箱完成" : ((r && (r.reason || r.detail || r.reason_code)) || "拆箱未完成");
          if (r && r.ok !== false) fetchBookData("memories", undefined, true);
        } catch (e) {
          if (fb) fb.textContent = (e && e.message) || "拆箱请求失败";
        }
      });
    }

    jget("/api/v05/living-town").then(lt => {
      if (!phoneOpen || activeTab !== "memories" || myRenderSeq !== renderSeq) return;
      const ltData = (lt && lt.data) ? lt.data : (lt || {});
      const knob = (ltData.world_director && ltData.world_director.smoke_knob) || "offline_zero";
      syncSmokeKnobActive(knob);
    }).catch(() => {});

    jget("/api/v05-stage/twists").then(tw => {
      if (!phoneOpen || activeTab !== "memories" || myRenderSeq !== renderSeq) return;
      renderReceiptFromDocs(tw);
      if (tw && tw.ink_dial_mode) {
        syncInkDialActive(tw.ink_dial_mode);
      }
    }).catch(() => {});

    const setPower = async mode => {
      const r = await jpost("/api/v07/v02-runtime-migration", { action: "set_budget_mode", mode: mode });
      toast((r && r.ok) ? "已切换运行节奏" : ((r && r.reason) || "未能切换"), (r && r.ok) ? "ok" : "");
      fetchBookData("memories", undefined, true);
    };
    if ($("v05ModeNormalBtn")) $("v05ModeNormalBtn").addEventListener("click", () => setPower("NORMAL"));
    if ($("v05ModeEcoBtn")) $("v05ModeEcoBtn").addEventListener("click", () => setPower("LOW_BUDGET_CONSERVATION"));
    if ($("v05ModeSleepBtn")) $("v05ModeSleepBtn").addEventListener("click", () => setPower("DORMANT_NO_COGNITION"));

    const hux = window.__nyairoV02HonestUX;
    const sbHost = $("v02SkillBookPhoneHost");
    if (hux && sbHost && typeof hux.renderPersonalSkillBookCard === "function") {
      hux.renderPersonalSkillBookCard(sbHost, d.rm, () => fetchBookData("memories", undefined, true));
    }
    const pdHost = $("v02DriftPhoneHost");
    if (hux && pdHost && typeof hux.renderPersonalityDriftCard === "function") {
      hux.renderPersonalityDriftCard(pdHost, d.rm, () => fetchBookData("memories", undefined, true));
    }
    const huxHost = $("v02HonestUXPhoneHost");
    if (hux && huxHost && typeof hux.renderHonestUXPanel === "function") {
      hux.renderHonestUXPanel(huxHost, (typeof hux.getCachedState === "function" && hux.getCachedState()) || cache.honestUx || { ok: false, unavailable: true, status: "unavailable" });
      if (!huxHost.__nyairoBoundSync) {
        huxHost.__nyairoBoundSync = true;
        huxHost.addEventListener("click", ev => {
          const btn = ev.target && ev.target.closest && ev.target.closest("[data-hux-action], [data-hux-clarify-case], [data-hux-mark-seen], [data-hux-confirm-practice]");
          if (!btn || btn.getAttribute("data-hux-action") === "toggle-chatless") return;
          setTimeout(async () => {
            if (typeof hux.fetchState !== "function") return;
            try {
              const fresh = await hux.fetchState();
              cache.honestUx = fresh;
              document.dispatchEvent(new CustomEvent("nyairo:v02-honest-ux-updated", { detail: { doc: fresh, source: "phone" } }));
            } catch (e) {}
          }, 260);
        });
      }
    }
    const wb = window.NyairoV02WaveB;
    const wbLineageHost = $("v02WaveBPhoneLineageDeviceHost");
    if (wb && wbLineageHost && typeof wb.renderCarrierLineageAndDeviceCard === "function") {
      wb.renderCarrierLineageAndDeviceCard(wbLineageHost);
    }
  }

  function renderLoadingPlaceholder(box) {
    if (!box) return;
    box.dataset.renderedTab = "";
    box.innerHTML = '<div class="v05-phone-item"><p style="color:var(--muted)">正在整理这一页…</p></div>';
  }

  function renderPhoneContent() {
    const box = $("v05PhoneContent");
    if (!box) return;
    box.dataset.renderedTab = activeTab;
    if (activeTab === "mailbox") renderMailboxTab(box);
    else if (activeTab === "memo") renderMemoTab(box);
    else if (activeTab === "sketch") renderSketchTab(box);
    else renderMemoriesTab(box);
  }

  function showTabImmediateAndRefresh(tab) {
    const mySeq = ++renderSeq;
    const box = $("v05PhoneContent");
    if (box) {
      if (cache[tab]) {
        renderPhoneContent();
      } else {
        renderLoadingPlaceholder(box);
      }
    }
    fetchBookData(tab, mySeq);
  }

  function setPhoneOpen(open) {
    phoneOpen = !!open;
    const modal = $("v05PocketPhoneModal");
    if (modal) modal.classList.toggle("open", phoneOpen);
    if (phoneOpen) {
      showTabImmediateAndRefresh(activeTab);
    } else {
      renderSeq++;
    }
  }

  window.v05OpenPocketTab = function (tab) {
    if (["mailbox", "memo", "sketch", "memories"].includes(tab)) {
      activeTab = tab;
    }
    document.querySelectorAll("#v05PhoneTabs .v05-phone-tab").forEach(b => {
      b.classList.toggle("active", b.getAttribute("data-ptab") === activeTab);
    });
    setPhoneOpen(true);
  };

  function initPocketPhone() {
    const fab = $("btnV05PocketPhone");
    const closeBtn = $("btnV05ClosePhone");
    const tabs = $("v05PhoneTabs");
    if (fab) fab.addEventListener("click", () => setPhoneOpen(!phoneOpen));
    if (closeBtn) closeBtn.addEventListener("click", () => setPhoneOpen(false));
    if (tabs) {
      tabs.addEventListener("click", e => {
        const btn = e.target.closest("[data-ptab]");
        if (!btn) return;
        window.v05OpenPocketTab(btn.getAttribute("data-ptab"));
      });
    }

    document.addEventListener("nyairo:v05-stage-updated", e => {
      const snap = e && e.detail && e.detail.snap;
      const pp = (snap && snap.stage && snap.stage.pocket_phone) || {};
      if (pp.mailbox_rhythm && pp.mailbox_rhythm.badge) {
        lastStageBadge = String(pp.mailbox_rhythm.badge);
        syncPhoneFabLabel();
      }
      const box = $("v05PhoneContent");
      if (phoneOpen && box && box.dataset.renderedTab !== activeTab && cache[activeTab]) {
        renderPhoneContent();
      }
    });
    document.addEventListener("nyairo:v07-proactive-updated", e => {
      const detail = (e && e.detail) || {};
      const unread = Number(detail.unread_count || 0);
      lastProactiveUnread = Number.isFinite(unread) && unread > 0 ? unread : (detail.pending_ping ? 1 : 0);
      syncPhoneFabLabel();
    });
    document.addEventListener("nyairo:v05-identity-updated", () => {
      if (phoneOpen) renderPhoneContent();
    });
    document.addEventListener("nyairo:v09-living-agency-updated", () => {
      if (phoneOpen && activeTab === "memo") {
        const v09 = window.NyairoV09LivingAgency;
        const v09Host = $("v09LivingAgencyPhoneHost");
        if (v09 && v09Host && typeof v09.renderPocketMemoSummary === "function") {
          v09.renderPocketMemoSummary(v09Host);
        }
      }
    });
    // 起居面板已经通过共享缓存推送最新快照，这里只原地替换生活起居卡片，
    // 绝不整页重建备忘页，既保留未提交输入框也不重复拉取街区与生态接口。
    function patchDailyLivingGlanceCard() {
      const cur = document.querySelector("#v05PhoneContent .v09-phone-living");
      if (!cur || !cur.parentNode) return false;
      const tmp = document.createElement("div");
      tmp.innerHTML = dailyLivingGlanceHtml();
      const next = tmp.firstElementChild;
      if (!next) return false;
      cur.replaceWith(next);
      return true;
    }

    document.addEventListener("nyairo:daily-living-updated", () => {
      if (phoneOpen && activeTab === "memo" && cache.memo) {
        if (!patchDailyLivingGlanceCard()) renderPhoneContent();
      }
    });
    document.addEventListener("nyairo:v02-honest-ux-updated", e => {
      const detail = (e && e.detail) || {};
      if (detail.source === "hux-action") huxActionEpoch++;
      if (detail.doc) cache.honestUx = detail.doc;
      if (phoneOpen && activeTab === "memories" && detail.source !== "phone" && detail.source !== "hux-action") {
        const hux = window.__nyairoV02HonestUX;
        const huxHost = $("v02HonestUXPhoneHost");
        if (hux && huxHost && typeof hux.renderHonestUXPanel === "function") {
          hux.renderHonestUXPanel(huxHost, (typeof hux.getCachedState === "function" && hux.getCachedState()) || cache.honestUx || { ok: false, unavailable: true, status: "unavailable" });
        }
      }
    });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", initPocketPhone);
  } else {
    initPocketPhone();
  }
})();
