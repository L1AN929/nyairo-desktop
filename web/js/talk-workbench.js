(function () {
  "use strict";

  let curMode = "room"; // "wechat" | "room" | "workbench"
  let historySig = "";
  let cachedIdioms = [];
  let stageSnap = null;
  let sending = false;
  let historyInFlight = null;
  let lastHistoryFetchAt = 0;
  let idiomsInFlight = null;
  let idiomsLoaded = false;

  // 随消息一起发出的图片（最多 3 张，每张不超过 5MB）。
  const IMG_MAX_COUNT = 3;
  const IMG_MAX_BYTES = 5 * 1024 * 1024;
  const IMG_MIMES = ["image/png", "image/jpeg", "image/webp", "image/gif"];
  let pendingImages = [];

  function toast(msg, kind) {
    if (typeof window.showToast === "function") window.showToast(msg, kind || "");
  }

  function renderImageTray() {
    const tray = $("v05ImageTray");
    if (!tray) return;
    tray.hidden = pendingImages.length === 0;
    tray.innerHTML = pendingImages.map((im, i) =>
      '<div class="v09-thumb"><img src="' + im.dataUrl + '" alt="' + safeEsc(im.name) + '">' +
      '<button class="v09-thumb-x" type="button" data-v05-img-remove="' + i + '" aria-label="移除图片">移除</button></div>'
    ).join("");
    tray.querySelectorAll("[data-v05-img-remove]").forEach(btn => {
      btn.addEventListener("click", () => {
        const idx = Number(btn.getAttribute("data-v05-img-remove"));
        if (idx >= 0) pendingImages.splice(idx, 1);
        renderImageTray();
      });
    });
  }

  function addImageFiles(fileList) {
    Array.prototype.slice.call(fileList || []).forEach(file => {
      if (pendingImages.length >= IMG_MAX_COUNT) { toast("一次最多带 3 张图片"); return; }
      const mime = String(file.type || "").toLowerCase();
      if (IMG_MIMES.indexOf(mime) < 0) { toast("只支持 PNG、JPEG、WebP 或 GIF 图片"); return; }
      if (file.size > IMG_MAX_BYTES) { toast("单张图片不能超过 5MB"); return; }
      const reader = new FileReader();
      reader.onload = () => {
        const dataUrl = String(reader.result || "");
        if (!dataUrl) return;
        pendingImages.push({ name: file.name || "图片", mime: mime, dataUrl: dataUrl });
        renderImageTray();
      };
      reader.readAsDataURL(file);
    });
  }

  function attachBubbleImages(userDiv, images) {
    if (!userDiv || !images || !images.length) return;
    const body = userDiv.querySelector("div:not(.v05-msg-meta)") || userDiv;
    const strip = document.createElement("div");
    strip.className = "v09-bubble-images";
    images.forEach(im => {
      const img = document.createElement("img");
      img.className = "v09-bubble-img";
      img.src = im.dataUrl;
      img.alt = im.name || "图片";
      img.addEventListener("click", () => {
        if (typeof window.openV09Lightbox === "function") window.openV09Lightbox(im.dataUrl);
      });
      strip.appendChild(img);
    });
    body.insertBefore(strip, body.firstChild);
  }

  function fmtMsgTime(rawAt) {
    if (rawAt == null || rawAt === "") return "";
    const s = String(rawAt).trim();
    if (!s) return "";
    if (typeof window.hhmm === "function") {
      const formatted = window.hhmm(rawAt);
      if (formatted && formatted !== "--:--") return formatted;
    }
    const dt = new Date(s);
    if (!Number.isNaN(dt.getTime())) {
      return String(dt.getHours()).padStart(2, "0") + ":" + String(dt.getMinutes()).padStart(2, "0");
    }
    const m = s.match(/T(\d{2}:\d{2})/);
    return m ? m[1] : "";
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
    return String(s == null ? "" : s).replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;" }[c]));
  }

  function renderMd(txt) {
    if (typeof window.renderMarkdownSafe === "function") return window.renderMarkdownSafe(txt);
    return safeEsc(txt);
  }

  function cleanEnvelope(txt) {
    let s = String(txt || "");
    s = s.replace(/^\[当前真实处境与自主节律（非对方台词[^\]]*\)\][\s\S]*?【伴侣此刻发来的原话】\r?\n/, "");
    s = s.replace(/^【伴侣此刻发来的原话】\r?\n/, "");
    return s.trim();
  }

  // dailyLivingCoPresence 直接复用起居面板已经拉到的快照（零额外 HTTP 请求），
  // 把「此刻是否在外、在做什么」同步进小聊天条的上下文提示里。
  function dailyLivingCoPresence() {
    const doc = (typeof window !== "undefined" && window.__nyairoDailyLivingState) || null;
    if (!doc || typeof doc !== "object") return null;
    const act = (doc.current_activity && typeof doc.current_activity === "object") ? doc.current_activity : {};
    const dlKind = String(act.kind || "").trim();
    const dlPrim = String(act.primitive || "").trim();
    const away = !!(doc.away_from_home || act.away_from_home || doc.at_campus || act.at_campus ||
      dlPrim === "engaged_away" || dlPrim === "casual_away" ||
      dlKind === "in_class" || dlKind === "library_study" || dlKind === "club_activity" || dlKind === "errand_outing");
    const quietSleep = !!(act.quiet_sleep || dlPrim === "sleeping" || dlPrim === "napping" ||
      dlKind === "sleeping" || dlKind === "afternoon_nap");
    const handBusy = !!(act.hand_busy_private || dlKind === "evening_shower");
    const locCn = String(act.place_cn || act.location_cn || act.classroom_cn ||
      doc.place_cn || doc.location_cn || doc.location_label_cn || "").trim();
    const course = String(act.course_title || act.course_title_cn || doc.course_title_cn || "").trim();
    const detailCn = String(act.detail_cn || "").trim();
    const titleCn = String(act.title_cn || "").trim();
    const labelCn = String(act.label_cn || titleCn || detailCn || "").trim();
    return { doc, act, dlKind, dlPrim, away, quietSleep, handBusy, locCn, course, detailCn, titleCn, labelCn };
  }

  function updateContextPill() {
    const titleEl = $("v05ContextTitle");
    const descEl = $("v05ContextDesc");
    const headTitle = $("v05TalkHeaderTitle");
    if (!descEl) return;

    const who = idName();
    const pron = idPron();
    if (headTitle) {
      headTitle.textContent = "同一个 " + who + " · 远近与协作切换";
    }

    const st = (stageSnap && stageSnap.stage) || {};
    const loc = st.location || {};
    const light = st.lighting || {};
    const weather = st.weather || {};
    const desk = (st.hotspots && st.hotspots.desk) || {};
    const dl = dailyLivingCoPresence();
    const clock = (dl && dl.doc && String(dl.doc.local_hhmm || "").trim()) || light.clock_hhmm || "此刻";
    const place = loc.place_label || "屋里";
    const workRef = desk.work_title ? ("《" + desk.work_title + "》") : (desk.reading_title ? ("《" + desk.reading_title + "》") : "手头事");

    if (curMode === "workbench") {
      if (titleEl) titleEl.textContent = "工作台并肩模式（已暂存 " + workRef + " 断点书签）";
      descEl.textContent = "收起日常闲笔，专注陪你查代码、梳理文档或排查报错；忙完再切回同屋共处。";
    } else if (curMode === "wechat") {
      const wechatLoc = (dl && dl.away && dl.locCn) ? dl.locCn : place;
      if (titleEl) titleEl.textContent = "手机微信远聊（隔街距离 · 异步节律）";
      descEl.textContent = clock + " · " + who + " 当前在" + wechatLoc + "；保持 1~2 句自然消息节奏，不隔空代关室内窗户。";
    } else {
      const locCn = dl ? dl.locCn : "";
      if (dl && dl.away) {
        if (titleEl) titleEl.textContent = "此刻外出中（" + clock + " · " + (locCn || place) + "）";
        const activityPhrase = dl.detailCn
          ? dl.detailCn
          : (dl.course
            ? ("正在" + (locCn || "教学楼") + "上《" + dl.course + "》")
            : ("正在" + (locCn || "外面") + (dl.labelCn && dl.labelCn !== "上课中" ? (" · " + dl.labelCn) : "忙外面的事")));
        descEl.textContent = pron + activityPhrase + "，消息会先留在手机里，等有空或回来再慢慢回你。";
      } else if (dl && dl.quietSleep) {
        if (titleEl) titleEl.textContent = "轻声同屋（" + clock + " · 卧室休息中）";
        descEl.textContent = pron + "此刻正睡着，不打扰休息；想说的话可以先轻声留下来。";
      } else if (dl && dl.handBusy) {
        if (titleEl) titleEl.textContent = "同屋片刻（" + clock + " · 暂未拿手机）";
        descEl.textContent = pron + "这会儿手头不方便拿手机，忙完会看见你的消息。";
      } else if (dl && dl.dlPrim === "focused_home" && dl.titleCn) {
        if (titleEl) titleEl.textContent = "推门同屋共处（" + clock + " · " + (locCn || place) + "）";
        descEl.textContent = pron + "正在" + (locCn || "屋里") + "专心忙「" + dl.titleCn + "」，就在你身边不远处。";
      } else {
        if (titleEl) titleEl.textContent = "推门同屋共处（" + clock + " · " + place + "）";
        descEl.textContent = "窗户" + (weather.window_label || "安静") + " · " + (desk.status || "桌面平稳") + " · " + pron + "就在屋里，随时可以直接搭话。";
      }
    }
  }

  function renderIdiomChips() {
    const bar = $("v05IdiomBar");
    if (!bar) return;
    const pron = idPron();
    const defaults = [
      { phrase: "窗边时间", prompt: "我们开一会儿窗边时间吧" },
      { phrase: "顺手查一段报错", prompt: "帮我看一眼这段报错和连接问题" },
      { phrase: "约傍晚去街区散步", prompt: "等忙完这阵一起去街区走走？" }
    ];
    const items = cachedIdioms.length
      ? cachedIdioms.slice(0, 4).map(it => ({
          phrase: it.phrase || it.idiom || "暗号",
          prompt: it.phrase ? ("关于「" + it.phrase + "」：" + (it.meaning_cn || "歇一会儿吧")) : "聊聊手头的事"
        }))
      : defaults;

    bar.innerHTML =
      '<span style="font-size:11px;color:var(--muted)">共同默契：</span>' +
      items.map((it, idx) =>
        '<button class="v05-chip" type="button" data-v05-quick="' + idx + '" title="发给 ' + safeEsc(pron) + '">' + safeEsc(it.phrase) + '</button>'
      ).join("");

    bar.querySelectorAll("[data-v05-quick]").forEach(btn => {
      btn.addEventListener("click", () => {
        const idx = Number(btn.getAttribute("data-v05-quick") || 0);
        const item = items[idx];
        if (!item) return;
        if (item.prompt.indexOf("报错") >= 0) switchMode("workbench");
        sendTalkMessage(item.prompt);
      });
    });
  }

  async function loadIdioms() {
    if (idiomsInFlight) return idiomsInFlight;
    if (idiomsLoaded) return;
    idiomsInFlight = (async () => {
      try {
        const doc = await jget("/api/v08/emergent-echoes");
        const data = (doc && doc.data) || doc || {};
        if (Array.isArray(data.shared_idioms)) {
          cachedIdioms = data.shared_idioms.filter(x => x && (x.phrase || x.idiom));
          idiomsLoaded = true;
          renderIdiomChips();
        }
      } catch (e) {}
    })();
    try { await idiomsInFlight; } finally { idiomsInFlight = null; }
  }

  async function loadTalkHistory(force) {
    const list = $("v05TalkMsgList");
    if (!list || sending) return;
    if (historyInFlight) return historyInFlight;
    if (!force && lastHistoryFetchAt && (Date.now() - lastHistoryFetchAt) < 4000) return;
    historyInFlight = (async () => {
      try {
        const h = await jget("/api/history");
        lastHistoryFetchAt = Date.now();
        const ms = (h && Array.isArray(h.messages)) ? h.messages : [];
        const tail = ms.slice(-10);
        const sig = tail.length + ":" + (tail.length ? (tail[tail.length - 1].at || "") + ":" + (tail[tail.length - 1].text || "").slice(0, 32) : "empty");
        if (!force && sig === historySig) return;
        historySig = sig;
        const who = idName();
        if (!tail.length) {
          list.innerHTML = '<div class="v05-msg partner"><div class="v05-msg-meta">' + safeEsc(who) + '</div><div>还没有最近对话，直接在下面说句话吧。</div></div>';
          return;
        }
        list.innerHTML = tail.map(m => {
          const isMe = m.role === "user";
          const tm = fmtMsgTime(m.at);
          const meta = (isMe ? "我" : who) + (tm ? (" · " + tm) : "");
          const body = isMe ? safeEsc(cleanEnvelope(m.text)) : renderMd(m.text || "");
          return '<div class="v05-msg ' + (isMe ? "me" : "partner") + '"><div class="v05-msg-meta">' + safeEsc(meta) + '</div><div>' + body + '</div></div>';
        }).join("");
        list.scrollTop = list.scrollHeight;
      } catch (e) {}
    })();
    try { await historyInFlight; } finally { historyInFlight = null; }
  }

  async function sendTalkMessage(overrideText, urgentFlag, urgentMsgId) {
    const inp = $("v05TalkInput");
    const sendBtn = $("v05TalkSend");
    const stopBtn = $("v05TalkStop");
    const list = $("v05TalkMsgList");
    const text = (overrideText != null ? String(overrideText) : (inp ? inp.value : "")).trim();
    const turnImages = (overrideText == null) ? pendingImages.slice() : [];
    if (!text && !turnImages.length) return;
    if (sending) return;
    if (typeof window.streamTalkTurn !== "function") return;

    if (overrideText == null && inp) inp.value = "";
    if (overrideText == null && pendingImages.length) {
      pendingImages = [];
      renderImageTray();
    }
    clearTransportNoticeBanner();
    sending = true;
    if (sendBtn) { sendBtn.disabled = true; sendBtn.textContent = "发送中…"; }
    if (stopBtn) stopBtn.style.display = "";

    const who = idName();
    const pron = idPron();
    if (list) {
      const emptyEl = list.querySelector(".v05-empty-placeholder");
      if (emptyEl) emptyEl.remove();
      const userDiv = document.createElement("div");
      userDiv.className = "v05-msg me";
      userDiv.innerHTML = '<div class="v05-msg-meta">我 · 刚刚</div><div>' + safeEsc(text) + '</div>';
      attachBubbleImages(userDiv, turnImages);
      list.appendChild(userDiv);

      const botDiv = document.createElement("div");
      botDiv.className = "v05-msg partner";
      botDiv.innerHTML = '<div class="v05-msg-meta">' + safeEsc(who) + '</div><div id="v05LiveStreamBubble"><span style="color:var(--muted)">正在思考回应…</span></div>';
      list.appendChild(botDiv);
      list.scrollTop = list.scrollHeight;
    }

    let rafId = 0;
    const paint = (full, streaming) => {
      if (rafId) cancelAnimationFrame(rafId);
      rafId = requestAnimationFrame(() => {
        const b = $("v05LiveStreamBubble");
        if (!b) return;
        b.innerHTML = renderMd(full) + (streaming ? '<span class="stream-caret"></span>' : "");
        if (list) list.scrollTop = list.scrollHeight;
      });
    };

    try {
      await window.streamTalkTurn(text, {
        onDelta(_d, full) {
          paint(full, true);
        },
        onTool(stepTxt, active) {
          const b = $("v05LiveStreamBubble");
          if (b && active && !b.textContent.trim()) {
            b.innerHTML = '<span style="color:var(--muted)">' + safeEsc(stepTxt) + '</span>';
          }
        },
        onDeferred(def) {
          if (rafId) cancelAnimationFrame(rafId);
          const b = $("v05LiveStreamBubble");
          const mid = (def && def.msg_id) || "";
          if (b) {
            b.innerHTML =
              '<div><strong>消息已进入手机待回匣</strong></div>' +
              '<div style="font-size:12px;color:var(--muted);margin-top:3px">' + safeEsc(who) + ' 眼下在忙或外出中，有空后会看手机回复。</div>' +
              '<div style="margin-top:6px"><button class="v05-pill-btn" type="button" id="v05DeferredKnockBtn">真是急事 · 敲门找 ' + safeEsc(pron) + '</button></div>';
            const kb = $("v05DeferredKnockBtn");
            if (kb) {
              kb.addEventListener("click", async () => {
                kb.disabled = true;
                if (mid) {
                  try { await jpost("/api/v07/autonomy-rhythm", { op: "urgent_knock", msg_id: mid }); } catch (e) {}
                }
                sending = false;
                sendTalkMessage(text, true, mid);
              });
            }
          }
        },
        onDone(out) {
          if (rafId) cancelAnimationFrame(rafId);
          clearTransportNoticeBanner();
          const b = $("v05LiveStreamBubble");
          if (b) {
            b.removeAttribute("id");
            b.innerHTML = renderMd(out || "（空回复）");
          }
          historySig = "";
          if (typeof window.loadResume === "function") window.loadResume();
          if (typeof window.loadV05StageSnapshot === "function") window.loadV05StageSnapshot(true);
        },
        onCancelled(partial) {
          if (rafId) cancelAnimationFrame(rafId);
          const b = $("v05LiveStreamBubble");
          if (b) {
            b.removeAttribute("id");
            b.innerHTML = renderMd(partial ? (partial + " （已停止）") : "已停止本轮生成");
          }
        },
        onError(reason, partial) {
          if (rafId) cancelAnimationFrame(rafId);
          const notice = formatHonestTransportNotice(reason);
          renderTransportNoticeBanner(notice);
          const b = $("v05LiveStreamBubble");
          if (b) {
            b.removeAttribute("id");
            b.innerHTML = partial
              ? (renderMd(partial) + '<div style="margin-top:4px;font-size:11.5px;color:var(--muted)">' + safeEsc("[" + notice.label_cn + "] " + notice.text_cn) + '</div>')
              : ('<span style="color:var(--muted)">' + safeEsc(notice.text_cn) + '</span>');
          }
        }
      }, { urgent: !!urgentFlag, urgentMsgId: urgentMsgId || "", channelMode: curMode, images: turnImages });
    } catch (err) {
      if (rafId) cancelAnimationFrame(rafId);
      const notice = formatHonestTransportNotice(err);
      renderTransportNoticeBanner(notice);
      const b = $("v05LiveStreamBubble");
      if (b) {
        b.removeAttribute("id");
        b.innerHTML = '<span style="color:var(--muted)">' + safeEsc(notice.text_cn) + '</span>';
      }
    } finally {
      sending = false;
      if (stopBtn) stopBtn.style.display = "none";
      if (sendBtn) { sendBtn.disabled = false; sendBtn.textContent = "发送"; }
      if (inp) inp.focus();
    }
  }

  function formatHonestTransportNotice(rawReason) {
    const raw = (rawReason && typeof rawReason === "object")
      ? String(rawReason.message || rawReason.reason || rawReason.error || rawReason.code || "")
      : String(rawReason == null ? "" : rawReason);
    const s = raw.trim();
    const low = s.toLowerCase();
    const baseText = "外接模型响应超时或暂歇，已停在本地安静兜底，并非 TA 冷淡或闹脾气";
    let kind = "transport_fallback";
    let label = "连接暂歇";
    if (/429|rate[\s_-]?limit|too many requests|quota|限流|频次|额度/.test(low)) {
      kind = "rate_limited";
      label = "模型限流暂歇";
    } else if (/timeout|timed out|deadline|etimedout|504|408|超时/.test(low)) {
      kind = "timeout";
      label = "模型响应超时";
    } else if (/network|offline|failed to fetch|fetch|econnrefused|econnreset|enotfound|err_internet|连接提前结束|断网|网络|unreachable|502|503/.test(low)) {
      kind = "offline";
      label = "网络或接口暂不可达";
    } else if (/run\.failed|sse|stream|生成中断|upstream|model|provider|500/.test(low)) {
      kind = "run_failed";
      label = "模型生成中断";
    }
    return {
      kind: kind,
      label_cn: label,
      text_cn: baseText,
      raw_reason: s,
      toString: function () { return baseText; }
    };
  }

  function clearTransportNoticeBanner() {
    const bar = $("v05TransportNoticeBar");
    if (bar) bar.hidden = true;
  }

  function renderTransportNoticeBanner(noticeOrReason) {
    const notice = (noticeOrReason && typeof noticeOrReason === "object" && noticeOrReason.text_cn)
      ? noticeOrReason
      : formatHonestTransportNotice(noticeOrReason);
    let bar = $("v05TransportNoticeBar");
    if (!bar) {
      const pill = $("v05ContextPill");
      const panel = $("v05TalkWorkbench");
      const host = (pill && pill.parentNode) ? pill.parentNode : panel;
      if (!host) return;
      bar = document.createElement("div");
      bar.id = "v05TransportNoticeBar";
      bar.className = "v05-transport-notice";
      bar.setAttribute("role", "status");
      bar.setAttribute("aria-live", "polite");
      bar.style.marginBottom = "6px";
      bar.style.padding = "7px 10px";
      bar.style.borderRadius = "9px";
      bar.style.fontSize = "12px";
      bar.style.lineHeight = "1.5";
      bar.style.color = "var(--fg-2)";
      bar.style.background = "var(--row-bg)";
      bar.style.border = "1px solid var(--line)";
      bar.style.display = "flex";
      bar.style.alignItems = "center";
      bar.style.justifyContent = "space-between";
      bar.style.gap = "8px";
      bar.style.flexWrap = "wrap";
      if (pill && pill.parentNode === host) {
        host.insertBefore(bar, pill);
      } else if (host.firstChild) {
        host.insertBefore(bar, host.firstChild);
      } else {
        host.appendChild(bar);
      }
    }
    bar.dataset.transportKind = notice.kind;
    bar.hidden = false;
    bar.innerHTML =
      '<span><strong style="color:var(--accent);font-weight:600;margin-right:6px">[' + safeEsc(notice.label_cn) + ']</strong>' + safeEsc(notice.text_cn) + '</span>' +
      '<button class="v05-pill-btn" type="button" data-v05-transport-dismiss="1">知道了</button>';
    const dismissBtn = bar.querySelector('[data-v05-transport-dismiss="1"]');
    if (dismissBtn) {
      dismissBtn.addEventListener("click", () => { bar.hidden = true; });
    }
  }

  window.formatHonestTransportNotice = formatHonestTransportNotice;

  function prefillRoomChat(text) {
    const clean = String(text == null ? "" : text).trim();
    const closePhone = $("btnV05ClosePhone");
    const phoneModal = $("v05PocketPhoneModal");
    if (closePhone && phoneModal && phoneModal.classList && phoneModal.classList.contains("open")) {
      try { closePhone.click(); } catch (e) {}
    }
    const pageHer = $("page-her");
    if (pageHer && pageHer.classList && !pageHer.classList.contains("on") && typeof window.navGo === "function") {
      try { window.navGo("her", "nav"); } catch (e) {}
    }
    const inp = $("v05TalkInput");
    if (!inp) return false;
    if (clean) inp.value = clean;
    if (inp.classList) {
      inp.classList.remove("v05-chat-prefill-flash");
      inp.classList.add("v05-chat-prefill-flash");
      setTimeout(() => {
        if (inp && inp.classList) inp.classList.remove("v05-chat-prefill-flash");
      }, 1200);
    }
    if (typeof inp.scrollIntoView === "function") {
      try { inp.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch (e) {}
    }
    if (typeof inp.focus === "function") {
      try { inp.focus(); } catch (e) {}
    }
    return true;
  }

  function appendAmbientRoomEcho(text, echoKind) {
    const msgText = String(text == null ? "" : text).trim();
    if (!msgText) return false;
    const list = $("v05TalkMsgList");
    if (!list || typeof document === "undefined" || typeof document.createElement !== "function") return false;
    const emptyEl = list.querySelector ? list.querySelector(".v05-empty-placeholder") : null;
    if (emptyEl && typeof emptyEl.remove === "function") emptyEl.remove();
    if (list.querySelectorAll) {
      const oldEchoes = list.querySelectorAll(".v05-msg-ambient-echo");
      for (let i = 0; i <= oldEchoes.length - 3; i++) {
        if (oldEchoes[i] && typeof oldEchoes[i].remove === "function") oldEchoes[i].remove();
      }
    }
    const div = document.createElement("div");
    div.className = "v05-msg v05-msg-ambient-echo";
    if (div.setAttribute && echoKind) div.setAttribute("data-echo-kind", String(echoKind));
    div.innerHTML = '<div class="v05-msg-meta">屋里动静 · 刚刚</div><div>' + safeEsc(msgText) + '</div>';
    list.appendChild(div);
    list.scrollTop = list.scrollHeight;
    return true;
  }

  window.nyairoPrefillRoomChat = prefillRoomChat;
  window.nyairoAppendChatAmbientEcho = appendAmbientRoomEcho;

  function syncWorkbenchBackend(entering) {
    try {
      const st = (stageSnap && stageSnap.stage) || {};
      const desk = (st.hotspots && st.hotspots.desk) || {};
      const payload = entering
        ? {
            action: "enter",
            book_title: desk.reading_title || desk.work_title || "《海堤风物记》",
            book_page: Number(desk.reading_page || 4)
          }
        : {
            action: "exit",
            summary_cn: "从并肩工作台切回日常共处"
          };
      if (typeof window.jpost === "function") {
        window.jpost("/api/v05-stage/workbench-mode", payload).catch(() => {});
      }
    } catch (e) {}
  }

  function toggleHatchWorldDrawer() {
    let box = $("v05HatchWorldBox");
    if (box) {
      box.hidden = !box.hidden;
      return;
    }
    const bar = $("v05IdiomBar");
    if (!bar || !bar.parentNode) return;
    box = document.createElement("div");
    box.id = "v05HatchWorldBox";
    box.className = "v05-context-pill";
    box.style.marginTop = "6px";
    box.innerHTML =
      '<div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px">' +
        '<strong>三句话安家开荒（零预设渐进扩图）</strong>' +
        '<button class="v05-pill-btn" type="button" id="v05HatchCloseBtn">收起</button>' +
      '</div>' +
      '<input class="v05-talk-input" id="v05HatchSentence" type="text" placeholder="写一句落脚之处（如：能听见高架电车的十楼都市公寓）" style="width:100%;margin-bottom:6px">' +
      '<input class="v05-talk-input" id="v05HatchObjects" type="text" placeholder="添两件小物件，逗号隔开（如：暖黄旧台灯, 薄荷盆栽）" style="width:100%;margin-bottom:6px">' +
      '<div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap">' +
        '<label style="font-size:12px;display:flex;align-items:center;gap:4px"><input type="checkbox" id="v05HatchLegacyChk"> 老存档升级（全镇三圈直接畅行）</label>' +
        '<button class="v05-pill-btn primary" type="button" id="v05HatchGoBtn">立即安家落脚</button>' +
      '</div>' +
      '<div id="v05HatchResult" style="font-size:12px;color:var(--muted);margin-top:6px"></div>';
    bar.parentNode.insertBefore(box, bar.nextSibling);

    const closeBtn = $("v05HatchCloseBtn");
    if (closeBtn) closeBtn.addEventListener("click", () => { box.hidden = true; });
    const goBtn = $("v05HatchGoBtn");
    if (goBtn) {
      goBtn.addEventListener("click", async () => {
        const s = ($("v05HatchSentence") && $("v05HatchSentence").value.trim()) || "能听见高架电车的十楼都市公寓";
        const rawObjs = ($("v05HatchObjects") && $("v05HatchObjects").value.trim()) || "";
        const objs = rawObjs ? rawObjs.split(/[,，、\s]+/).filter(Boolean).slice(0, 2) : [];
        const legacy = !!($("v05HatchLegacyChk") && $("v05HatchLegacyChk").checked);
        const out = $("v05HatchResult");
        try {
          const r = await window.jpost("/api/v05-stage/hatch-world", {
            opening_sentence_cn: s,
            starter_objects: objs,
            is_legacy_upgrade: legacy
          });
          if (out && r && r.ok) {
            const zoneText = r.outdoor_drying_zone === "balcony" ? "封窗向阳小阳台" : "门外小院";
            out.textContent = "已生成：" + r.terrain_base + " · 户外晾晒：" + zoneText + " · 已解锁地点：" + r.unlocked_count + " 处";
          }
        } catch (e) {
          if (out) out.textContent = "生成失败：" + (e.message || e);
        }
      });
    }
  }

  function switchMode(mode) {
    if (!["wechat", "room", "workbench"].includes(mode)) return;
    const prevMode = curMode;
    curMode = mode;
    document.querySelectorAll("#v05ModeSeg [data-mode]").forEach(btn => {
      btn.classList.toggle("active", btn.getAttribute("data-mode") === curMode);
    });
    if (curMode === "workbench" && prevMode !== "workbench") {
      syncWorkbenchBackend(true);
    } else if (curMode !== "workbench" && prevMode === "workbench") {
      syncWorkbenchBackend(false);
    }
    updateContextPill();
  }

  function initTalkWorkbench() {
    const seg = $("v05ModeSeg");
    if (seg) {
      seg.addEventListener("click", e => {
        const btn = e.target.closest("[data-mode]");
        if (!btn) return;
        switchMode(btn.getAttribute("data-mode"));
      });
    }
    const hatchTrigger = $("btnV05JumpFullTalk");
    if (hatchTrigger && hatchTrigger.parentNode && !$("btnV05OpenHatch")) {
      const hb = document.createElement("button");
      hb.id = "btnV05OpenHatch";
      hb.type = "button";
      hb.className = "link-btn";
      hb.textContent = "三句话开荒";
      hb.addEventListener("click", toggleHatchWorldDrawer);
      hatchTrigger.parentNode.insertBefore(hb, hatchTrigger);
    }
    const sendBtn = $("v05TalkSend");
    if (sendBtn) sendBtn.addEventListener("click", () => sendTalkMessage());
    const stopBtn = $("v05TalkStop");
    if (stopBtn) stopBtn.addEventListener("click", () => {
      if (typeof window.stopActiveTalk === "function") window.stopActiveTalk();
    });
    const inp = $("v05TalkInput");
    if (inp) {
      inp.addEventListener("keydown", e => {
        if (e.key === "Enter" && !e.isComposing) {
          e.preventDefault();
          sendTalkMessage();
        }
      });
    }

    const pickBtn = $("btnV05PickImage");
    const fileInput = $("v05ImageInput");
    if (pickBtn && fileInput) {
      pickBtn.addEventListener("click", () => fileInput.click());
      fileInput.addEventListener("change", e => {
        addImageFiles(e.target.files);
        e.target.value = "";
      });
    }
    document.addEventListener("paste", e => {
      const pageHer = $("page-her");
      if (!pageHer || !pageHer.classList.contains("on")) return;
      const dt = e.clipboardData;
      if (!dt || !dt.items) return;
      const files = [];
      for (let i = 0; i < dt.items.length; i++) {
        const it = dt.items[i];
        if (it && it.kind === "file" && String(it.type || "").indexOf("image/") === 0) {
          const f = it.getAsFile();
          if (f) files.push(f);
        }
      }
      if (files.length) {
        e.preventDefault();
        addImageFiles(files);
      }
    });
    const talkPanel = $("v05TalkWorkbench");
    if (talkPanel) {
      talkPanel.addEventListener("dragover", e => {
        if (e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types || [], "Files") >= 0) e.preventDefault();
      });
      talkPanel.addEventListener("drop", e => {
        if (!e.dataTransfer || !e.dataTransfer.files || !e.dataTransfer.files.length) return;
        e.preventDefault();
        addImageFiles(e.dataTransfer.files);
      });
    }
    const fullTalkBtn = $("btnV05JumpFullTalk");
    if (fullTalkBtn) {
      fullTalkBtn.addEventListener("click", () => {
        if (typeof window.navGo === "function") window.navGo("talk", "nav");
      });
    }

    document.addEventListener("nyairo:v05-stage-updated", e => {
      stageSnap = (e && e.detail && e.detail.snap) || null;
      updateContextPill();
      loadTalkHistory(false);
    });
    document.addEventListener("nyairo:v05-identity-updated", () => {
      updateContextPill();
      renderIdiomChips();
      loadTalkHistory(true);
    });
    // 起居面板刷新时（切换时段 / 活动）立即同步小聊天条的上下文提示，
    // 事件从 document 冒泡到 window，这里只挂一次，绝不重复请求。
    window.addEventListener("nyairo:daily-living-updated", updateContextPill);

    updateContextPill();
    renderIdiomChips();
    loadIdioms();
    loadTalkHistory(true);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", initTalkWorkbench);
  } else {
    initTalkWorkbench();
  }
})();
