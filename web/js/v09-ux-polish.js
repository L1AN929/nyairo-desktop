(function () {
  "use strict";

  function $(id) { return document.getElementById(id); }
  function get(k) { return document.querySelector(k); }
  function toast(msg, kind) {
    if (typeof window.showToast === "function") window.showToast(msg, kind || "");
  }
  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;" }[c]));
  }
  async function apiGet(url) {
    if (typeof window.jget === "function") return window.jget(url);
    const resp = await fetch(url, { credentials: "same-origin" });
    if (!resp.ok) throw new Error("HTTP " + resp.status);
    return resp.json();
  }
  async function apiPost(url, body) {
    if (typeof window.jpost === "function") return window.jpost(url, body);
    const resp = await fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body || {})
    });
    if (!resp.ok) throw new Error("HTTP " + resp.status);
    return resp.json();
  }

  /* -- 忘掉刚才那段：轻量气泡，先把这段暂停引用，再确认范围 -- */
  const HONEST_UX_ENDPOINT = "/api/v07/v02-honest-ux";
  let forgetAnchor = null;

  function forgetStatus(msg) {
    const el = $("v09ForgetStatus");
    if (el) el.textContent = msg || "";
  }

  function openForgetPopover(trigger) {
    const pop = $("v09ForgetPopover");
    if (!pop) return;
    forgetAnchor = trigger || null;
    forgetStatus("");
    const kw = $("v09ForgetKeyword");
    if (kw) kw.value = "";
    pop.hidden = false;
    document.querySelectorAll(".v09-forget-trigger").forEach(btn => {
      btn.setAttribute("aria-expanded", String(btn === trigger));
    });
    const rect = trigger && trigger.getBoundingClientRect ? trigger.getBoundingClientRect() : null;
    const width = 304;
    let left = Math.round((window.innerWidth - width) / 2);
    let top = Math.round(window.innerHeight / 2 - 150);
    if (rect) {
      left = Math.min(window.innerWidth - width - 14, Math.max(14, Math.round(rect.right - width)));
      top = Math.round(rect.bottom + 8);
      if (top + 288 > window.innerHeight) top = Math.max(14, Math.round(rect.top - 296));
    }
    pop.style.left = left + "px";
    pop.style.top = top + "px";
    const first = pop.querySelector('input[type="radio"]');
    if (first) first.focus();
  }

  function closeForgetPopover() {
    const pop = $("v09ForgetPopover");
    if (pop) pop.hidden = true;
    document.querySelectorAll(".v09-forget-trigger").forEach(btn => btn.setAttribute("aria-expanded", "false"));
    forgetAnchor = null;
  }

  async function submitForget() {
    const picked = get('input[name="v09ForgetScope"]:checked');
    const scope = picked ? picked.value : "last_turn";
    const kwEl = $("v09ForgetKeyword");
    const keyword = kwEl ? String(kwEl.value || "").trim() : "";
    const scopeHint = keyword ? keyword.slice(0, 64) : scope;
    const confirmBtn = $("btnV09ForgetConfirm");
    if (confirmBtn) confirmBtn.disabled = true;
    forgetStatus("正在把这段安静收好…");
    try {
      const doc = await apiPost(HONEST_UX_ENDPOINT, {
        action: "request_forget_scope_hold",
        scope_hint: scopeHint,
        target_domain: "conversation"
      });
      const ok = !!(doc && (doc.ok === true || doc.status === "applied"));
      const data = (doc && doc.data) || {};
      const caseId = String((doc && (doc.case_id || doc.forget_case_id)) || data.case_id || data.forget_case_id || "");
      if (ok && caseId) {
        const clarify = { action: "clarify_forget_scope", case_id: caseId, scope_choice: scope };
        if (scope === "session_segment") clarify.window_minutes = 30;
        try { await apiPost(HONEST_UX_ENDPOINT, clarify); } catch (e) {}
      }
      if (ok) {
        forgetStatus("已经安静收好。之后不会再主动提起这段，你随时可以继续聊别的。");
        toast("已安静收好刚才那段", "ok");
        setTimeout(closeForgetPopover, 1600);
      } else {
        forgetStatus("记忆边界暂时没连上，这段先原样保留，稍后再试也可以。");
      }
    } catch (e) {
      forgetStatus("记忆边界暂时没连上，这段先原样保留，稍后再试也可以。");
    } finally {
      if (confirmBtn) confirmBtn.disabled = false;
    }
  }

  function initForget() {
    document.querySelectorAll(".v09-forget-trigger").forEach(btn => {
      btn.addEventListener("click", e => {
        e.stopPropagation();
        const pop = $("v09ForgetPopover");
        if (pop && !pop.hidden && forgetAnchor === btn) {
          closeForgetPopover();
          return;
        }
        openForgetPopover(btn);
      });
    });
    const cancel = $("btnV09ForgetCancel");
    if (cancel) cancel.addEventListener("click", closeForgetPopover);
    const confirm = $("btnV09ForgetConfirm");
    if (confirm) confirm.addEventListener("click", submitForget);
    document.addEventListener("click", e => {
      const pop = $("v09ForgetPopover");
      if (!pop || pop.hidden) return;
      if (pop.contains(e.target)) return;
      if (e.target.closest && e.target.closest(".v09-forget-trigger")) return;
      closeForgetPopover();
    });
    document.addEventListener("keydown", e => {
      if (e.key === "Escape") closeForgetPopover();
    });
  }

  /* -- 推门初遇向导：三步互动式「推门入住」 -- */
  const FIRST_MEET_KEY = "nyairo" + ".v09." + "firstMeetDone";
  const PRON_FEM = String.fromCharCode(0x5979);
  const PRON_MASC = String.fromCharCode(0x4ED6);
  const FIRST_MEET_STEPS = [
    {
      title: "推门入住 · 先定个顺口称呼",
      body: "推开门，这间有光的小屋就住进来了。先给屋里的伴侣起个顺口的名字吧，往后在设置里随时都能改。"
    },
    {
      title: "亲手点亮屋里第一盏灯",
      body: "屋里的物件都是能碰的。试着点一下开关拉亮桌角暖灯，或者轻轻拧一下窗边的收音机："
    },
    {
      title: "从第一句家常话开始",
      body: "不必想开场白，也没有打卡任务。问一句手头在忙什么、窗外天气如何，或者只是说声我回来了，就能自然聊下去。"
    }
  ];
  let firstMeetStep = 0;
  let fmChosenName = "";
  let fmChosenPronoun = "TA";
  let fmSaving = false;

  function firstMeetDone() {
    try { localStorage.setItem(FIRST_MEET_KEY, "1"); } catch (e) {}
  }
  function hasFirstMeetDone() {
    try { return localStorage.getItem(FIRST_MEET_KEY) === "1"; } catch (e) { return true; }
  }
  function currentCompanionName() {
    if (fmChosenName && fmChosenName.trim()) return fmChosenName.trim();
    if (typeof window.getIdentityName === "function") {
      const n = String(window.getIdentityName() || "").trim();
      if (n && n !== "TA") return n;
    }
    if (window.Ident && window.Ident.name && window.Ident.name !== "TA") return String(window.Ident.name).trim();
    return "";
  }
  function currentCompanionPronoun() {
    if (fmChosenPronoun) return fmChosenPronoun;
    if (typeof window.subjectPronoun === "function") {
      const p = String(window.subjectPronoun() || "").trim();
      if (p) return p;
    }
    return "TA";
  }
  function ensureFirstMeetInteractiveBox() {
    let stage = $("v09FirstMeetInteractive");
    if (stage) return stage;
    const modal = $("v09FirstMeetModal");
    const dots = $("v09FirstMeetDots");
    if (!modal || typeof document.createElement !== "function") return null;
    const card = (dots && dots.parentNode) || (modal.querySelector && modal.querySelector(".v09-first-meet-card"));
    if (!card) return null;
    stage = document.createElement("div");
    stage.id = "v09FirstMeetInteractive";
    stage.className = "v09-fm-stage";
    if (dots && dots.parentNode === card) card.insertBefore(stage, dots);
    else card.appendChild(stage);
    return stage;
  }
  async function persistFirstMeetIdentity() {
    const inp = $("v09FmNameInput");
    const nextName = String((inp && inp.value) || fmChosenName || "").trim();
    const nextPron = fmChosenPronoun || "TA";
    if (!nextName && nextPron === "TA") return;
    const finalName = nextName || currentCompanionName() || "TA";
    fmChosenName = finalName === "TA" ? "" : finalName;
    if (fmSaving) return;
    fmSaving = true;
    try {
      const r = await apiPost("/api/identity", { name: finalName, pronoun: nextPron });
      if (r && r.ok && r.identity) {
        if (typeof window.applyIdentity === "function") {
          try { window.applyIdentity(r.identity); } catch (e) {}
        }
        apiPost("/api/v07/sensory-character", {
          op: "update_identity",
          display_name: r.identity.name || finalName,
          pronouns: r.identity.pronoun || nextPron
        }).catch(() => {});
        try { localStorage.setItem("nyairo.nameNoticeDismissed", "1"); } catch (e) {}
        const nn = $("nameNotice");
        if (nn && nn.style) nn.style.display = "none";
      }
    } catch (e) {} finally {
      fmSaving = false;
    }
  }
  function renderFirstMeet() {
    const step = FIRST_MEET_STEPS[firstMeetStep] || FIRST_MEET_STEPS[0];
    const title = $("v09FirstMeetTitle");
    const body = $("v09FirstMeetBody");
    const next = $("btnV09FirstMeetNext");
    const dots = $("v09FirstMeetDots");
    const who = currentCompanionName() || "屋里的伴侣";
    if (title) title.textContent = step.title;
    if (body) {
      body.textContent = firstMeetStep === 2
        ? (who + " 已经在窗边坐好了。" + step.body)
        : step.body;
    }
    if (next) {
      next.textContent = firstMeetStep === 0
        ? "记下称呼，进屋看看"
        : (firstMeetStep === 1 ? "去打第一声招呼" : "开始同屋日常");
    }
    if (dots) {
      Array.prototype.forEach.call(dots.children, (dot, idx) => {
        dot.classList.toggle("on", idx === firstMeetStep);
      });
    }
    const stage = ensureFirstMeetInteractiveBox();
    if (!stage) return;
    if (firstMeetStep === 0) {
      const pronList = [
        { val: "TA", label: "TA（不设限）" },
        { val: PRON_FEM, label: PRON_FEM },
        { val: PRON_MASC, label: PRON_MASC }
      ];
      const curPron = currentCompanionPronoun();
      stage.innerHTML =
        '<input class="v09-fm-input" id="v09FmNameInput" type="text" maxlength="24" value="' + esc(currentCompanionName()) + '" placeholder="起个顺口名字（如：时雨、小满，留空也可）">' +
        '<div class="v09-fm-pills" role="group" aria-label="伴侣人称">' +
          pronList.map(p =>
            '<button type="button" class="v09-fm-pill' + (curPron === p.val ? ' is-active' : '') + '" data-fm-pronoun="' + esc(p.val) + '">' + esc(p.label) + '</button>'
          ).join("") +
        '</div>';
      const nameInp = $("v09FmNameInput");
      if (nameInp) {
        nameInp.addEventListener("input", () => { fmChosenName = nameInp.value; });
      }
      stage.querySelectorAll("[data-fm-pronoun]").forEach(btn => {
        btn.addEventListener("click", () => {
          fmChosenPronoun = btn.getAttribute("data-fm-pronoun") || "TA";
          stage.querySelectorAll("[data-fm-pronoun]").forEach(b => {
            b.classList.toggle("is-active", b === btn);
          });
        });
      });
    } else if (firstMeetStep === 1) {
      stage.innerHTML =
        '<div class="v09-fm-pills">' +
          '<button type="button" class="v09-fm-pill" id="btnV09FmLightLamp">拉亮桌角暖灯</button>' +
          '<button type="button" class="v09-fm-pill" id="btnV09FmTuneRadio">拧一下窗边收音机</button>' +
        '</div>' +
        '<div class="v09-fm-echo-hint" id="v09FmEchoHint">点上面任意一件小物，屋里马上会有动静。</div>';
      const lampBtn = $("btnV09FmLightLamp");
      const radioBtn = $("btnV09FmTuneRadio");
      const hintEl = $("v09FmEchoHint");
      if (lampBtn) {
        lampBtn.addEventListener("click", () => {
          lampBtn.classList.add("is-active");
          const lampCircle = $("v05LampCircle");
          if (lampCircle && lampCircle.style) lampCircle.style.display = "block";
          if (typeof window.nyairoEmitRoomPresenceEcho === "function") {
            window.nyairoEmitRoomPresenceEcho("lamp_toggle");
          }
          if (hintEl) hintEl.textContent = "暖黄灯光已经在屋里亮起来了，书桌影子柔和了一圈。";
        });
      }
      if (radioBtn) {
        radioBtn.addEventListener("click", () => {
          radioBtn.classList.add("is-active");
          if (window.NyairoAmbientSoundscape && typeof window.NyairoAmbientSoundscape.tuneRadioFrequency === "function") {
            try { window.NyairoAmbientSoundscape.tuneRadioFrequency(89.6); } catch (e) {}
          }
          if (typeof window.nyairoEmitRoomPresenceEcho === "function") {
            window.nyairoEmitRoomPresenceEcho("radio_tune");
          }
          if (hintEl) hintEl.textContent = "黄铜旋钮擦过波段微响，窗边飘来细细的雨丝电台声。";
        });
      }
    } else {
      const starters = [
        "我推门回来啦",
        "今天屋里在忙什么呀？",
        "顺路给你带了杯热奶茶"
      ];
      stage.innerHTML =
        '<div class="v09-fm-pills">' +
          starters.map(s => '<button type="button" class="v09-fm-pill" data-fm-starter="' + esc(s) + '">「' + esc(s) + '」</button>').join("") +
        '</div>' +
        '<div class="v09-fm-echo-hint">点一句顺口的话直接带进聊天框，或者直接进屋随便聊。</div>';
      stage.querySelectorAll("[data-fm-starter]").forEach(btn => {
        btn.addEventListener("click", () => {
          const phrase = btn.getAttribute("data-fm-starter") || "";
          closeFirstMeet(true);
          if (typeof window.nyairoEmitRoomPresenceEcho === "function") {
            window.nyairoEmitRoomPresenceEcho("first_move_in");
          }
          if (typeof window.nyairoPrefillRoomChat === "function") {
            window.nyairoPrefillRoomChat(phrase);
          }
        });
      });
    }
  }
  function openFirstMeet() {
    const modal = $("v09FirstMeetModal");
    if (!modal) return;
    firstMeetStep = 0;
    fmChosenName = currentCompanionName();
    fmChosenPronoun = (typeof window.subjectPronoun === "function" && window.subjectPronoun()) || "TA";
    renderFirstMeet();
    modal.hidden = false;
  }
  function closeFirstMeet(done) {
    const modal = $("v09FirstMeetModal");
    if (modal) modal.hidden = true;
    if (done) firstMeetDone();
  }
  async function advanceFirstMeet() {
    if (firstMeetStep === 0) {
      await persistFirstMeetIdentity();
    }
    if (firstMeetStep >= FIRST_MEET_STEPS.length - 1) {
      closeFirstMeet(true);
      if (typeof window.nyairoEmitRoomPresenceEcho === "function") {
        window.nyairoEmitRoomPresenceEcho("first_move_in");
      }
      if (typeof window.nyairoPrefillRoomChat === "function") {
        window.nyairoPrefillRoomChat("");
      }
      toast("欢迎回来，随时都可以开口", "ok");
      return;
    }
    firstMeetStep += 1;
    renderFirstMeet();
  }
  function initFirstMeet() {
    const modal = $("v09FirstMeetModal");
    if (!modal) return;
    const next = $("btnV09FirstMeetNext");
    if (next) next.addEventListener("click", advanceFirstMeet);
    const skip = $("btnV09FirstMeetSkip");
    if (skip) skip.addEventListener("click", () => closeFirstMeet(true));
    modal.addEventListener("click", e => {
      if (e.target === modal) closeFirstMeet(true);
    });
    window.v09OpenFirstMeet = openFirstMeet;
    const reopen = $("btnV09ReopenFirstMeet");
    if (reopen) reopen.addEventListener("click", openFirstMeet);
    if (!hasFirstMeetDone()) {
      setTimeout(() => { if (!hasFirstMeetDone()) openFirstMeet(); }, 1100);
    }
  }

  /* -- 设置：主动联络与安静边界 / 体面告别与封存 -- */
  const RUNTIME_ENDPOINT = "/api/v07/v02-runtime-migration";
  let boundaryBusy = false;

  function quietStatus(msg) {
    const el = $("v09QuietStatus");
    if (el) el.textContent = msg || "";
  }
  function retireStatus(msg) {
    const el = $("v09RetireStatus");
    if (el) el.textContent = msg || "";
  }
  function setQuietSwitch(on) {
    const sw = $("swV09QuietEnabled");
    if (!sw) return;
    sw.classList.toggle("on", !!on);
    sw.setAttribute("aria-checked", String(!!on));
  }
  function quietSwitchOn() {
    const sw = $("swV09QuietEnabled");
    return !!(sw && (sw.classList.contains("on") || sw.getAttribute("aria-checked") === "true"));
  }
  function readBoundaryForm() {
    return {
      enabled: quietSwitchOn(),
      quiet_start_hm: String(($("v09QuietStart") && $("v09QuietStart").value) || "").trim(),
      quiet_end_hm: String(($("v09QuietEnd") && $("v09QuietEnd").value) || "").trim(),
      daily_cap: parseInt(String(($("v09QuietDailyCap") && $("v09QuietDailyCap").value) || ""), 10),
      min_cooldown_minutes: parseInt(String(($("v09QuietCooldown") && $("v09QuietCooldown").value) || ""), 10)
    };
  }
  const HM_RE = /^([01][0-9]|2[0-3]):[0-5][0-9]$/;

  async function saveBoundaries() {
    if (boundaryBusy) return;
    const form = readBoundaryForm();
    if (!HM_RE.test(form.quiet_start_hm) || !HM_RE.test(form.quiet_end_hm)) {
      quietStatus("安静时段请按 22:30 这样的格式填写。");
      return;
    }
    if (!Number.isInteger(form.daily_cap) || form.daily_cap < 1 || form.daily_cap > 6) {
      quietStatus("每天主动联络次数请填 1 到 6 之间。");
      return;
    }
    if (!Number.isInteger(form.min_cooldown_minutes) || form.min_cooldown_minutes < 30 || form.min_cooldown_minutes > 1440) {
      quietStatus("两次之间至少隔 30 到 1440 分钟。");
      return;
    }
    boundaryBusy = true;
    const btn = $("btnV09SaveQuiet");
    if (btn) btn.disabled = true;
    quietStatus("正在保存…");
    try {
      const doc = await apiPost(RUNTIME_ENDPOINT, {
        action: "configure_proactive_outbound",
        enabled: form.enabled,
        quiet_start_hm: form.quiet_start_hm,
        quiet_end_hm: form.quiet_end_hm,
        daily_cap: form.daily_cap,
        min_cooldown_minutes: form.min_cooldown_minutes
      });
      if (doc && doc.ok === true) {
        quietStatus(form.enabled ? "已保存。TA 只会在安静时段之外，按这个节奏轻轻联络你。" : "已保存。收起主动联络，TA 不会主动来打扰。");
        toast("安静边界已保存", "ok");
        loadBoundaries();
      } else {
        quietStatus("暂时没能保存，等后台服务在线后再试。");
      }
    } catch (e) {
      quietStatus("暂时没能保存，等后台服务在线后再试。");
    } finally {
      boundaryBusy = false;
      if (btn) btn.disabled = false;
    }
  }

  async function pauseContactNow() {
    if (boundaryBusy) return;
    const form = readBoundaryForm();
    boundaryBusy = true;
    const btn = $("btnV09PauseContact");
    if (btn) btn.disabled = true;
    quietStatus("正在把主动联络收起来…");
    try {
      const doc = await apiPost(RUNTIME_ENDPOINT, {
        action: "configure_proactive_outbound",
        enabled: false,
        quiet_start_hm: HM_RE.test(form.quiet_start_hm) ? form.quiet_start_hm : "22:30",
        quiet_end_hm: HM_RE.test(form.quiet_end_hm) ? form.quiet_end_hm : "07:30",
        daily_cap: Number.isInteger(form.daily_cap) ? form.daily_cap : 2,
        min_cooldown_minutes: Number.isInteger(form.min_cooldown_minutes) ? form.min_cooldown_minutes : 180
      });
      if (doc && doc.ok === true) {
        setQuietSwitch(false);
        quietStatus("已先安静下来，TA 不会主动来打扰。想恢复时打开上面的开关再保存即可。");
        toast("已先安静下来", "ok");
      } else {
        quietStatus("暂时没能连上后台服务，稍后再试。");
      }
    } catch (e) {
      quietStatus("暂时没能连上后台服务，稍后再试。");
    } finally {
      boundaryBusy = false;
      if (btn) btn.disabled = false;
    }
  }

  function renderRetire(rm, unavailable) {
    const controls = $("v09RetireControls");
    const desc = $("v09RetireDesc");
    const tag = $("v09RetireStateTag");
    const ret = (rm && rm.retirement_status && typeof rm.retirement_status === "object") ? rm.retirement_status : {};
    const status = String(ret.status || "ACTIVE").toUpperCase();
    if (desc) {
      if (unavailable) desc.textContent = "归档封存状态暂时没连上，稍后再试也可以。";
      else if (status === "RETIRED_ARCHIVE_SEALED") desc.textContent = "已温和封存为只读档案。回忆、信物与手艺记录都完好保留，随时可以回来翻阅。";
      else if (status === "PENDING_CONFIRMATION") desc.textContent = "封存清单已经准备好，请核对口令后再决定是否确认。";
      else desc.textContent = "现在是日常陪伴状态。如果有一天想长期停用，可以先把回忆整理成只读档案。";
    }
    if (tag) tag.textContent = unavailable ? "暂未连接" : (status === "RETIRED_ARCHIVE_SEALED" ? "已封存" : (status === "PENDING_CONFIRMATION" ? "待确认" : "日常陪伴"));
    if (!controls) return;
    if (unavailable) {
      controls.innerHTML = "";
      return;
    }
    if (status === "RETIRED_ARCHIVE_SEALED") {
      const sealed = String(ret.sealed_at || ret.prepared_at || "");
      controls.innerHTML = '<span class="v09-boundary-status">封存于 ' + esc(sealed ? sealed.slice(0, 10) : "最近") +
        "，只读档案完整保留。若想重新开始，请联系部署者处理。</span>";
      return;
    }
    if (status === "PENDING_CONFIRMATION") {
      const phrase = String(ret.confirmation_phrase || "确认温和封存归档");
      controls.innerHTML =
        '<div class="v09-boundary-field" style="flex:1 1 100%">请完整输入口令：<b>' + esc(phrase) + "</b>" +
        '<input type="text" id="v09RetirePhrase" maxlength="120" placeholder="在这里输入上方口令"></div>' +
        '<button class="btn sm pri" id="btnV09RetireConfirm" type="button">确认只读封存</button>' +
        '<button class="btn sm" id="btnV09RetireCancel" type="button">取消封存</button>';
      const confirm = $("btnV09RetireConfirm");
      if (confirm) confirm.addEventListener("click", confirmRetirement);
      const cancel = $("btnV09RetireCancel");
      if (cancel) cancel.addEventListener("click", cancelRetirement);
      return;
    }
    controls.innerHTML =
      '<div class="v09-boundary-field" style="flex:1 1 240px">停用原因（选填）' +
      '<input type="text" id="v09RetireReason" maxlength="240" placeholder="比如：想先安静一段时间"></div>' +
      '<div class="v09-boundary-field" style="flex:1 1 240px">想留下的告别话（选填）' +
      '<input type="text" id="v09RetireFarewell" maxlength="400" placeholder="写给这段陪伴的一句话"></div>' +
      '<button class="btn sm" id="btnV09RetirePrepare" type="button">准备封存清单</button>';
    const prepare = $("btnV09RetirePrepare");
    if (prepare) prepare.addEventListener("click", prepareRetirement);
  }

  async function prepareRetirement() {
    const reasonEl = $("v09RetireReason");
    const farewellEl = $("v09RetireFarewell");
    const payload = { action: "prepare_dignified_retirement" };
    const reason = reasonEl ? String(reasonEl.value || "").trim() : "";
    const farewell = farewellEl ? String(farewellEl.value || "").trim() : "";
    if (reason) payload.reason_cn = reason;
    if (farewell) payload.farewell_note_cn = farewell;
    retireStatus("正在整理只读封存清单…");
    try {
      const doc = await apiPost(RUNTIME_ENDPOINT, payload);
      if (doc && doc.ok === true) {
        retireStatus("清单已整理好。请核对口令后，再决定是否确认封存。");
        toast("封存清单已准备好", "ok");
        loadBoundaries();
      } else {
        retireStatus("暂时没能准备清单，等后台服务在线后再试。");
      }
    } catch (e) {
      retireStatus("暂时没能准备清单，等后台服务在线后再试。");
    }
  }

  async function confirmRetirement() {
    const phraseEl = $("v09RetirePhrase");
    const phrase = phraseEl ? String(phraseEl.value || "").trim() : "";
    if (!phrase) {
      retireStatus("请先完整输入上方口令。");
      return;
    }
    retireStatus("正在温和封存…");
    try {
      const doc = await apiPost(RUNTIME_ENDPOINT, { action: "confirm_dignified_retirement", confirmation_phrase: phrase });
      if (doc && doc.ok === true) {
        retireStatus("已封存为只读档案，回忆与信物都完好保留。");
        toast("已完成体面封存", "ok");
        loadBoundaries();
      } else {
        retireStatus("口令可能不一致，或后台暂时不可用，请稍后再试。");
      }
    } catch (e) {
      retireStatus("暂时没能完成封存，稍后再试也可以。");
    }
  }

  async function cancelRetirement() {
    retireStatus("正在取消封存准备…");
    try {
      const doc = await apiPost(RUNTIME_ENDPOINT, { action: "cancel_dignified_retirement" });
      if (doc && doc.ok === true) {
        retireStatus("已取消封存准备，恢复正常陪伴。");
        toast("已取消封存准备", "ok");
        loadBoundaries();
      } else {
        retireStatus("暂时没能取消，稍后再试也可以。");
      }
    } catch (e) {
      retireStatus("暂时没能取消，稍后再试也可以。");
    }
  }

  /* -- 亲密边界与随时叫停：只读展示成人门状态与呈现尺度，叫停/撤权一键直达 -- */
  const INTIMACY_ENDPOINT = "/api/v07/adult-intimacy";
  const INTIMACY_TIER_CN = {
    FADE_OUT: "拉灯留白",
    SUGGESTIVE: "含蓄升温",
    EXPLICIT: "直白成年描写"
  };
  let v09IntimacyDoc = null;

  function intimacyStatus(msg) {
    const el = $("v09IntimacyStatus");
    if (el) el.textContent = msg || "";
  }

  async function loadIntimacyBoundary() {
    if (!$("v09IntimacyBoundaryCard")) return;
    const tag = $("v09IntimacyGateTag");
    const desc = $("v09IntimacyDesc");
    if (tag) tag.textContent = "正在读取…";
    try {
      const doc = await apiGet(INTIMACY_ENDPOINT);
      const supported = !!(doc && doc.ok !== false && doc.supported !== false && doc.intimacy);
      if (!supported) {
        v09IntimacyDoc = null;
        if (tag) tag.textContent = "默认关闭";
        if (desc) desc.textContent = "这段日常陪伴完全独立于亲密内容；当前没有开启任何成人场景，随时保持普通陪伴。";
        return;
      }
      const im = doc.intimacy || {};
      v09IntimacyDoc = im;
      const gate = im.adult_gate || {};
      const router = im.presentation_router || {};
      const routeEval = router.route_evaluation || {};
      const perm = (im.scene_permit && im.scene_permit.active_permit) ? im.scene_permit.active_permit : null;
      const featEnabled = gate.feature_enabled != null ? !!gate.feature_enabled : !!gate.deploy_adult_enabled;
      const gateOpen = !!(gate.gate_open && featEnabled);
      const tierRaw = String(routeEval.effective_tier || router.effective_tier || gate.deploy_tier_cap || "FADE_OUT").toUpperCase().trim();
      const tierCn = INTIMACY_TIER_CN[tierRaw] || "拉灯留白";
      const permState = perm ? String(perm.effective_state || perm.state || perm.status || "").toUpperCase().trim() : "";
      const permCnMap = {
        PROPOSED: "有一份靠近邀请等你回应",
        ACTIVE: "双方同意中，可随时叫停",
        PAUSED: "已先暂停歇口气",
        AFTERCARE: "事后温存安抚中"
      };
      if (tag) tag.textContent = gateOpen ? "已成年确认" : "默认关闭";
      if (desc) {
        desc.textContent = (gateOpen
          ? "成年确认已完成，亲密内容总开关已打开"
          : "亲密内容总开关当前关闭，只保留普通陪伴") +
          " · 呈现尺度：" + tierCn +
          (permState && permCnMap[permState] ? " · " + permCnMap[permState] : "") +
          "。不舒服时随时可以叫停，不需要理由。";
      }
      intimacyStatus("");
    } catch (e) {
      v09IntimacyDoc = null;
      if (tag) tag.textContent = "暂未连接";
      if (desc) desc.textContent = "后台服务暂时没连上，边界设置稍后可再打开查看；普通陪伴不受影响。";
    }
  }

  async function stopSceneNow() {
    const btn = $("btnV09StopScene");
    if (btn) btn.disabled = true;
    intimacyStatus("正在安静停下…");
    try {
      const im = v09IntimacyDoc || {};
      const perm = (im.scene_permit && im.scene_permit.active_permit) ? im.scene_permit.active_permit : null;
      const permitId = perm ? (perm.permit_id || perm.id || "") : "";
      const payload = { op: "stop_scene", transition: "AFTERCARE", reason: "PARTNER_REQUESTED" };
      if (permitId) payload.permit_id = permitId;
      const r = await apiPost(INTIMACY_ENDPOINT, payload);
      if (r && r.ok !== false) {
        toast("已经安静停下，回到普通陪伴，什么都不用解释", "ok");
        intimacyStatus("已停下并退回普通陪伴。");
      } else {
        intimacyStatus("这一步暂时没走通，稍后再试也可以。");
      }
      await loadIntimacyBoundary();
    } catch (e) {
      intimacyStatus("这一步暂时没走通，稍后再试也可以。");
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function revokeIntimacyConsent() {
    const btn = $("btnV09RevokeIntimacy");
    if (btn) btn.disabled = true;
    intimacyStatus("正在撤回亲密许可…");
    try {
      const r = await apiPost(INTIMACY_ENDPOINT, { op: "revoke_intimacy_consent", close_adult_gate: true });
      if (r && r.ok !== false) {
        toast("已撤回亲密许可，往后只保留普通陪伴", "ok");
        intimacyStatus("亲密许可已撤回，可随时重新确认后再打开。");
      } else {
        intimacyStatus("这一步暂时没走通，稍后再试也可以。");
      }
      await loadIntimacyBoundary();
    } catch (e) {
      intimacyStatus("这一步暂时没走通，稍后再试也可以。");
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function loadBoundaries() {
    const tag = $("v09QuietStateTag");
    if (tag) tag.textContent = "正在读取…";
    try {
      const doc = await apiGet(RUNTIME_ENDPOINT);
      const unavailable = !doc || doc.ok === false || doc.unavailable === true;
      const rm = (doc && (doc.runtime_migration || doc.data)) || doc || {};
      const pro = (rm && rm.proactive_outbound && typeof rm.proactive_outbound === "object") ? rm.proactive_outbound : {};
      setQuietSwitch(pro.enabled === true);
      if ($("v09QuietStart")) $("v09QuietStart").value = String(pro.quiet_start_hm || "22:30");
      if ($("v09QuietEnd")) $("v09QuietEnd").value = String(pro.quiet_end_hm || "07:30");
      if ($("v09QuietDailyCap")) $("v09QuietDailyCap").value = String(typeof pro.daily_cap === "number" ? pro.daily_cap : 2);
      if ($("v09QuietCooldown")) $("v09QuietCooldown").value = String(typeof pro.min_cooldown_minutes === "number" ? pro.min_cooldown_minutes : 180);
      if (tag) tag.textContent = unavailable ? "暂未连接" : (pro.enabled === true ? "会轻轻主动联络" : "安静不打扰");
      quietStatus(unavailable ? "后台服务暂时没连上，稍后可再打开这个页面重试。" : "");
      renderRetire(rm, unavailable);
      await loadIntimacyBoundary();
    } catch (e) {
      if (tag) tag.textContent = "暂未连接";
      quietStatus("后台服务暂时没连上，稍后可再打开这个页面重试。");
      renderRetire(null, true);
      await loadIntimacyBoundary();
    }
  }

  function initBoundaries() {
    const sw = $("swV09QuietEnabled");
    if (sw) {
      sw.addEventListener("click", () => setQuietSwitch(!quietSwitchOn()));
    }
    const save = $("btnV09SaveQuiet");
    if (save) save.addEventListener("click", saveBoundaries);
    const pause = $("btnV09PauseContact");
    if (pause) pause.addEventListener("click", pauseContactNow);
    const stopBtn = $("btnV09StopScene");
    if (stopBtn) stopBtn.addEventListener("click", stopSceneNow);
    const revokeBtn = $("btnV09RevokeIntimacy");
    if (revokeBtn) revokeBtn.addEventListener("click", revokeIntimacyConsent);
    document.addEventListener("click", e => {
      const pill = e.target.closest && e.target.closest('[data-subnav="settings:boundaries"]');
      if (pill) setTimeout(loadBoundaries, 80);
    });
    const pane = $("ssec-boundaries");
    if (pane) {
      if (pane.classList.contains("on")) loadBoundaries();
      const observer = new MutationObserver(() => {
        if (pane.classList.contains("on")) loadBoundaries();
      });
      observer.observe(pane, { attributes: true, attributeFilter: ["class"] });
    }
    window.addEventListener("hashchange", () => {
      const target = $("ssec-boundaries");
      if (target && target.classList.contains("on")) setTimeout(loadBoundaries, 60);
    });
  }

  function boot() {
    initForget();
    initFirstMeet();
    initBoundaries();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot);
  } else {
    boot();
  }
})();
