(function () {
  "use strict";

  const STAGE_MODE_KEY = "nyairo_home_mode";
  const SEASON_PREVIEW_SESSION_KEY = "nyairo.v05.seasonPreviewMode";
  const SVG_NS = "http://www.w3.org/2000/svg";
  const SEASON_PREVIEW_DEFAULTS = {
    spring: {
      labelCN: "春日",
      solarTerm: "春分",
      phenology: "昼夜平分，午后东窗照进来的光最匀净",
      sunlightWindow: "06:30-18:00",
      beamPoints: "148,86 292,86 382,258 192,258",
      beamFill: "var(--v05-season-beam-spring)",
      skyGrad: "url(#v05SkyGradSpring)"
    },
    summer: {
      labelCN: "夏时",
      solarTerm: "夏至",
      phenology: "白昼最长，晚上七点半天边还留着暮光",
      sunlightWindow: "05:30-19:30",
      beamPoints: "155,86 275,86 325,232 182,232",
      beamFill: "var(--v05-season-beam-summer)",
      skyGrad: "url(#v05SkyGradSummer)"
    },
    autumn: {
      labelCN: "秋意",
      solarTerm: "秋分",
      phenology: "秋光清透，书桌前最耐安安静静久坐",
      sunlightWindow: "06:30-17:30",
      beamPoints: "145,86 305,86 455,285 215,285",
      beamFill: "var(--v05-season-beam-autumn)",
      skyGrad: "url(#v05SkyGradAutumn)"
    },
    winter: {
      labelCN: "冬景",
      solarTerm: "冬至",
      phenology: "白昼最短，屋里暖灯与一碗热汤圆最熨帖",
      sunlightWindow: "07:45-16:30",
      beamPoints: "148,86 286,86 365,248 205,248",
      beamFill: "var(--v05-season-beam-winter)",
      skyGrad: "url(#v05SkyGradWinter)"
    }
  };
  let stageSnap = null;
  let adultState = null;
  let somaticState = null;
  let stanceState = null;
  let neighborhoodState = null;
  let outingState = null;
  let encountersState = null;
  let latestLivingTownData = null;
  let latestStreetWeather = "";
  let latestStageWData = null;
  let streetLivingWorldListenerBound = false;
  let streetSensoryHighlightTimer = 0;
  let honestUXDoc = null;
  let honestUXFetching = false;
  let curStageTab = "room"; // "room" | "street"
  let selectedSpot = "desk";
  let selectedStreetStop = "";
  let previewSeasonMode = loadStoredSeasonPreviewMode();
  let audioOn = false;
  let audioCtx = null;
  let noiseNode = null;
  let filterNode = null;
  let gainNode = null;
  let miniBarOpen = false;
  let refreshTimer = 0;
  let activeEchoText = "";
  let activeEchoUntil = 0;
  let roomEchoTimer = 0;
  let radioEchoTimer = 0;

  // Ch. 110 (Fourth-Wall Wooden Roof) & Ch. 116 (Zero-GPU Acousto-Optic Micro-Scales) state
  const FULL_VIEWBOX = [0, 0, 680, 370];
  const PEEP_VIEWBOX_MAP = {
    desk: [176, 124, 294, 218],
    bed: [132, 6, 250, 190],
    kitchen: [464, 84, 206, 160],
    wardrobe: [464, 210, 206, 154],
    entrance: [12, 86, 172, 152],
    cushion: [12, 224, 176, 140]
  };
  const MARGIN_TAB_COLORS = ["#68a8f5", "#7fb095", "#d4846a"];
  const RADIO_STATIONS_LIST = [89.6, 94.2, 101.8, 105.6];

  let roofState = {
    optics: {
      dock_side: "left",
      effective_light_side: "left",
      lock_default_light: false,
      is_secondary_monitor: false,
      corridor_transit_at_ms: 0,
      is_narrow_peep: false
    },
    bedtime_alarm: {
      enabled: false,
      bedtime_hhmm: "01:00",
      tonight_override_bright: false,
      override_date: "",
      dwm_tint_active: false,
      last_bedtime_water_date: ""
    },
    tin_box: { memos: [] },
    reunion_cup: {
      last_sipped_sig: "",
      last_reunion_cup_at_ms: 0,
      water_ring_started_at_ms: 0
    }
  };
  let padState = {
    outer_text: "",
    folded_in: false,
    folded_trace_id: "",
    folded_at: "",
    updated_at: ""
  };
  let coReadingState = {
    title: "《海堤风物记》",
    current_page: 1,
    total_pages: 3,
    visible_notes: [],
    hidden_future_notes: 1
  };
  let activeRoofDrawer = ""; // "" | "pad" | "clock" | "tin"
  let lastCorridorTransitMs = 0;
  let hiddenSinceMs = 0;
  let currentReflectionAlpha = 0;
  let currentClosedPaneSashW = 73;
  let currentEffectiveLightSide = "left";
  let currentWaterRingStage = "none";
  let currentBedtimeDimActive = false;
  let currentBookStacks = { hL: 1.5, hR: 11.0, leftTabs: 0, rightTabs: 0 };
  let auditLightingPreview = null;
  let auditPeepZone = "";
  let currentViewBox = FULL_VIEWBOX.slice();
  let viewBoxAnimRaf = 0;
  let wasPeepNarrow = false;
  let passingBeamEndTimer = 0;
  let passingBeamGlintTimer = 0;
  let disposalAnimTimer = 0;
  let bedtimeDwmSyncInFlight = false;
  let radioStationCycleIdx = 0;
  let dragDepth = 0;
  let activeDropTarget = "";
  let roofInteractionsBound = false;
  let cupSourcesLoadedOnce = false;

  function calendarFallbackSeason() {
    const m = (new Date()).getMonth() + 1;
    if (m >= 3 && m <= 5) return "spring";
    if (m >= 6 && m <= 8) return "summer";
    if (m >= 9 && m <= 11) return "autumn";
    return "winter";
  }

  function normalizeSeasonKey(raw) {
    const s = String(raw || "").trim().toLowerCase();
    return SEASON_PREVIEW_DEFAULTS[s] ? s : "";
  }

  function loadStoredSeasonPreviewMode() {
    try {
      const saved = String(sessionStorage.getItem(SEASON_PREVIEW_SESSION_KEY) || "live").trim().toLowerCase();
      if (saved === "live" || SEASON_PREVIEW_DEFAULTS[saved]) return saved;
    } catch (e) {}
    return "live";
  }

  // Pure local preview setter: NEVER sends any network request or mutates backend state.
  function setSeasonPreviewMode(mode) {
    const next = (mode === "live" || SEASON_PREVIEW_DEFAULTS[mode]) ? mode : "live";
    previewSeasonMode = next;
    try {
      sessionStorage.setItem(SEASON_PREVIEW_SESSION_KEY, next);
    } catch (e) {}
    renderRoomCanvas();
  }

  function getEffectiveSeasonState() {
    const st = (stageSnap && stageSnap.stage) || {};
    const weather = st.weather || {};
    const pulse = st.season_solar || {};
    const liveTerm = pulse.solar_term || {};
    const liveMc = pulse.microclimate || {};

    const liveSeason = normalizeSeasonKey(pulse.season) || normalizeSeasonKey(weather.season) || calendarFallbackSeason();
    const liveDef = SEASON_PREVIEW_DEFAULTS[liveSeason] || SEASON_PREVIEW_DEFAULTS.autumn;
    const liveTermName = String(liveTerm.term_name_cn || weather.solar_term_name_cn || liveDef.solarTerm);
    const livePhenology = String(liveTerm.phenology_note_cn || weather.solar_term_phenology_cn || liveDef.phenology);
    const liveSunlight = String(liveMc.sunlight_window || weather.sunlight_window || liveDef.sunlightWindow);

    const isPreview = previewSeasonMode !== "live" && !!SEASON_PREVIEW_DEFAULTS[previewSeasonMode];
    const effSeason = isPreview ? previewSeasonMode : liveSeason;
    const effDef = SEASON_PREVIEW_DEFAULTS[effSeason] || liveDef;

    return {
      mode: isPreview ? previewSeasonMode : "live",
      isPreview: isPreview,
      season: effSeason,
      seasonLabelCN: effDef.labelCN,
      solarTermName: isPreview ? effDef.solarTerm : liveTermName,
      phenologyCN: isPreview ? effDef.phenology : livePhenology,
      sunlightWindow: isPreview ? effDef.sunlightWindow : liveSunlight,
      isTermDay: !isPreview && !!liveTerm.is_term_day,
      daysUntilNext: (!isPreview && liveTerm.days_until_next_term != null) ? liveTerm.days_until_next_term : null,
      nextTermName: !isPreview ? String(liveTerm.next_term_name_cn || "") : "",
      liveSeason: liveSeason,
      liveSeasonLabelCN: liveDef.labelCN,
      liveTermName: liveTermName,
      def: effDef
    };
  }

  window.v05GetSeasonPreviewState = function () {
    const eff = getEffectiveSeasonState();
    return {
      mode: eff.mode,
      isPreview: eff.isPreview,
      effectiveSeason: eff.season,
      solarTermName: eff.solarTermName,
      liveSeason: eff.liveSeason,
      liveTermName: eff.liveTermName
    };
  };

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

  function toast(msg, kind) {
    if (typeof window.showToast === "function") window.showToast(msg, kind || "");
  }

  function getStoredHomeMode() {
    try {
      return localStorage.getItem(STAGE_MODE_KEY) === "classic" ? "classic" : "stage";
    } catch (e) {
      return "stage";
    }
  }

  // 临时查看详情时，不覆盖用户真正的房间画布偏好，只显示一条轻量返回条。
  function setTemporaryInspection(on) {
    const page = $("page-her");
    if (page) page.classList.toggle("v05-temp-inspect", !!on);
    const bar = $("v05ReturnToCanvasBar");
    if (bar) bar.hidden = !on;
  }

  function applyHomeMode(mode, persist) {
    const next = mode === "classic" ? "classic" : "stage";
    const page = $("page-her");
    if (page) {
      page.classList.toggle("v05-stage-mode", next === "stage");
      page.classList.toggle("v05-classic-mode", next === "classic");
    }
    const btn = $("btnToggleClassicHomeView");
    if (btn) {
      btn.textContent = next === "stage" ? "屋里细节" : "房间画布";
      btn.setAttribute("aria-pressed", String(next === "classic"));
      btn.title = next === "stage" ? "展开查看屋里细节与生活抽屉" : "切回 2D 房间光影活画布";
    }
    if (next === "stage") setTemporaryInspection(false);
    if (persist !== false) {
      try {
        localStorage.setItem(STAGE_MODE_KEY, next);
      } catch (e) {}
    }
  }

  window.v05ApplyHomeMode = applyHomeMode;
  window.v05ReturnToRoomCanvas = function () {
    applyHomeMode("stage", false);
    setTemporaryInspection(false);
    switchStageTab("room");
    const page = $("page-her");
    if (page && page.scrollIntoView) {
      try { page.scrollIntoView({ behavior: "smooth", block: "start" }); } catch (e) {}
    }
  };

  window.v05OpenMappedDrawer = function (drawerId, blockId) {
    const phoneModal = $("v05PocketPhoneModal");
    if (phoneModal && phoneModal.classList.contains("open")) {
      const closePhoneBtn = $("btnV05ClosePhone");
      if (closePhoneBtn && typeof closePhoneBtn.click === "function") {
        try { closePhoneBtn.click(); } catch (e) {}
      }
      phoneModal.classList.remove("open");
    }
    if (drawerId === "worldEditorDrawer") {
      openWorkshopModal();
      return;
    }
    const keepCanvasPreference = getStoredHomeMode() === "stage";
    applyHomeMode("classic", false);
    if (keepCanvasPreference) setTemporaryInspection(true);
    if (typeof window.setHerCategoryFilter === "function") {
      try { window.setHerCategoryFilter("all"); } catch (e) {}
    }
    const allChip = document.querySelector('#herCategoryFilterBar [data-her-cat="all"]');
    if (allChip) {
      try { allChip.click(); } catch (e) {}
    }

    const loaderMap = {
      homeKeepsakeDrawer: () => typeof window.loadV07WindowKeepsakes === "function" && window.loadV07WindowKeepsakes(true),
      homeSomaticDrawer: () => typeof window.loadV07SomaticComfort === "function" && window.loadV07SomaticComfort(true),
      homeStanceDeskDrawer: () => typeof window.loadV07V03Companion === "function" && window.loadV07V03Companion(true),
      homeCurioTrioDrawer: () => typeof window.loadV07WorkbenchCurio === "function" && window.loadV07WorkbenchCurio(true),
      homeHearthDrawer: () => typeof window.loadV07HomeHearth === "function" && window.loadV07HomeHearth(true),
      homeWardrobePocketDrawer: () => typeof window.loadV07WardrobePocket === "function" && window.loadV07WardrobePocket(true),
      homeLivingTracesDrawer: () => typeof window.loadV08LivingTraces === "function" && window.loadV08LivingTraces(true),
      homeV03EmbodiedDrawer: () => typeof window.loadV07V03World === "function" && window.loadV07V03World(true),
      homeSensoryPackDrawer: () => typeof window.loadV07SensoryCharacter === "function" && window.loadV07SensoryCharacter(true),
      homeAdultIntimacyDrawer: () => typeof window.loadV07V03Companion === "function" && window.loadV07V03Companion(true),
      homeV04YardDrawer: () => typeof window.loadV07V04Living === "function" && window.loadV07V04Living(true),
      homeV04PublicDrawer: () => typeof window.loadV07V04Living === "function" && window.loadV07V04Living(true),
      homeOutingDrawer: () => typeof window.loadV07OutingPlaces === "function" && window.loadV07OutingPlaces(true),
      homeV03EncountersDrawer: () => typeof window.loadV08Encounters === "function" && window.loadV08Encounters(true),
      homeAutonomyRhythmDrawer: () => typeof window.loadV07AutonomyRhythm === "function" && window.loadV07AutonomyRhythm(true),
      homeEmotionTensionDrawer: () => typeof window.loadV07V03Companion === "function" && window.loadV07V03Companion(true),
      homeV04PlayDrawer: () => typeof window.loadV07V04Living === "function" && window.loadV07V04Living(true),
      homeEmergentEchoesDrawer: () => typeof window.loadV08EmergentEchoes === "function" && window.loadV08EmergentEchoes(true),
      homeLongtermDrawer: () => typeof window.loadV07LongCompanionship === "function" && window.loadV07LongCompanionship(true),
      homeV02CrossmodalDrawer: () => typeof window.loadV07V02Deep === "function" && window.loadV07V02Deep(true),
      homeV02AgencyDepthDrawer: () => typeof window.loadV07V02Deep === "function" && window.loadV07V02Deep(true),
      homeV03EcologyDrawer: () => typeof window.loadV07V03World === "function" && window.loadV07V03World(true),
      homeV03TownBridgeDrawer: () => typeof window.loadV07V03World === "function" && window.loadV07V03World(true),
      homeV02RuntimeMigrationDrawer: () => typeof window.loadV07V02Deep === "function" && window.loadV07V02Deep(true)
    };
    if (drawerId && loaderMap[drawerId]) {
      try { loaderMap[drawerId](); } catch (e) {}
    }
    const dr = drawerId ? $(drawerId) : null;
    if (dr) {
      dr.classList.add("open");
      let p = dr.parentElement;
      while (p) {
        if (p.tagName === "DETAILS") p.open = true;
        if (p.classList && p.classList.contains("her-cat-hidden")) p.classList.remove("her-cat-hidden");
        p = p.parentElement;
      }
      setTimeout(() => {
        const target = (blockId && $(blockId)) || dr;
        if (target) {
          let tp = target.parentElement;
          while (tp) {
            if (tp.tagName === "DETAILS") tp.open = true;
            tp = tp.parentElement;
          }
          if (target.scrollIntoView) {
            target.scrollIntoView({ behavior: "smooth", block: "nearest" });
          }
        }
      }, 90);
    }
  };

  function updateAudioFilter() {
    const st = (stageSnap && stageSnap.stage) || {};
    const wObj = st.weather || {};
    const eff = getEffectiveSeasonState();
    const effWeather = (auditLightingPreview && auditLightingPreview.weather) || wObj.weather || "clear";
    const effWindow = (auditLightingPreview && auditLightingPreview.windowState) || wObj.window_state || "closed";
    const effDateStr = auditLightingPreview && auditLightingPreview.dateStr ? auditLightingPreview.dateStr : undefined;
    const effHour = (auditLightingPreview && auditLightingPreview.hour != null) ? auditLightingPreview.hour : undefined;
    if (window.NyairoAmbientSoundscape) {
      if (auditLightingPreview) {
        window.NyairoAmbientSoundscape.syncEnvironment(effWeather, effWindow, eff.season, effDateStr, effHour);
      } else {
        window.NyairoAmbientSoundscape.syncEnvironment(wObj.weather || "clear", wObj.window_state || "closed", eff.season);
      }
      return;
    }
    if (!audioCtx || !filterNode || !gainNode) return;
    const wStr = String(effWeather || "").toLowerCase();
    const isRain = wStr.indexOf("rain") >= 0 || wStr.indexOf("drizzle") >= 0;
    const winState = String(effWindow || "closed");
    const freqMap = { closed: 280, cracked: 620, half: 1050, wide: 1850 };
    const freq = freqMap[winState] || 520;
    filterNode.frequency.setTargetAtTime(freq, audioCtx.currentTime, 0.08);
    const vol = audioOn ? (isRain ? 0.042 : 0.014) : 0;
    gainNode.gain.setTargetAtTime(vol, audioCtx.currentTime, 0.08);
  }

  function toggleAmbientAudio() {
    if (window.NyairoAmbientSoundscape) {
      audioOn = window.NyairoAmbientSoundscape.toggle();
      const btn = $("btnV05AmbientAudio");
      if (btn) {
        btn.textContent = audioOn ? "环境微音：开" : "环境微音：关";
        btn.classList.toggle("active", audioOn);
      }
      updateAudioFilter();
      return;
    }
    audioOn = !audioOn;
    if (audioOn && !audioCtx) {
      const AC = window.AudioContext || window.webkitAudioContext;
      if (!AC) {
        audioOn = false;
        toast("当前环境暂不支持音频播放");
        return;
      }
      audioCtx = new AC();
      const buf = audioCtx.createBuffer(1, audioCtx.sampleRate * 2, audioCtx.sampleRate);
      const out = buf.getChannelData(0);
      let b0 = 0, b1 = 0, b2 = 0;
      for (let i = 0; i < out.length; i++) {
        const w = Math.random() * 2 - 1;
        b0 = 0.997 * b0 + w * 0.029;
        b1 = 0.985 * b1 + w * 0.032;
        b2 = 0.950 * b2 + w * 0.048;
        out[i] = b0 + b1 + b2;
      }
      noiseNode = audioCtx.createBufferSource();
      noiseNode.buffer = buf;
      noiseNode.loop = true;
      filterNode = audioCtx.createBiquadFilter();
      filterNode.type = "lowpass";
      gainNode = audioCtx.createGain();
      gainNode.gain.value = 0;
      noiseNode.connect(filterNode).connect(gainNode).connect(audioCtx.destination);
      noiseNode.start();
    }
    if (audioCtx && audioOn && audioCtx.state === "suspended") {
      try { audioCtx.resume(); } catch (e) {}
    }
    const btn = $("btnV05AmbientAudio");
    if (btn) {
      btn.textContent = audioOn ? "环境微音：开" : "环境微音：关";
      btn.classList.toggle("active", audioOn);
    }
    updateAudioFilter();
  }

  async function openWorkshopModal() {
    const mask = $("v05WorkshopModal");
    const frame = $("v05WorkshopFrame");
    const badge = $("v05WorkshopStatus");
    if (!mask) return;
    mask.hidden = false;
    mask.classList.add("open");
    if (badge) badge.textContent = "正在启动造世界工坊…";
    try {
      const r = await jpost("/api/v05/world-editor/open", { open_browser: false });
      if (r && r.ok && r.url) {
        const rawUrl = String(r.url);
        const hashIdx = rawUrl.indexOf("#");
        const basePart = hashIdx >= 0 ? rawUrl.slice(0, hashIdx) : rawUrl;
        const hashPart = hashIdx >= 0 ? rawUrl.slice(hashIdx) : "";
        const bustUrl = basePart + (basePart.indexOf("?") >= 0 ? "&t=" : "?t=") + Date.now() + hashPart;
        if (frame) {
          frame.src = bustUrl;
          frame.setAttribute("data-loaded-url", bustUrl);
        }
        if (badge) badge.textContent = "已嵌入造世界工作台（关窗即自动刷新画布）";
      } else {
        if (badge) badge.textContent = (r && r.reason) || "世界编辑器暂未启动";
      }
    } catch (e) {
      if (badge) badge.textContent = "启动失败：" + (e.message || e);
    }
  }

  function closeWorkshopModal() {
    const mask = $("v05WorkshopModal");
    if (!mask) return;
    mask.classList.remove("open");
    mask.hidden = true;
    if (typeof window !== "undefined") {
      try { window.cachedWorldPkg = null; } catch (_e) {}
      if (window.NyairoVirtualWorld && typeof window.NyairoVirtualWorld.invalidateLiveState === "function") {
        window.NyairoVirtualWorld.invalidateLiveState();
      }
    }
    loadStageSnapshot(true);
    const pkgTask = (typeof window !== "undefined" && typeof window.ensureWorldPackage === "function")
      ? Promise.resolve(window.ensureWorldPackage(true)).catch(() => null)
      : Promise.resolve(null);
    if (typeof window !== "undefined" && typeof window.loadV05Overview === "function") window.loadV05Overview(true);
    if (typeof window !== "undefined" && typeof window.loadV08LivingTraces === "function") window.loadV08LivingTraces(true);
    if (typeof window !== "undefined" && window.NyairoW46RoomStage && typeof window.NyairoW46RoomStage.refresh === "function") {
      window.NyairoW46RoomStage.refresh();
    }
    if (isStreetStageVisible()) {
      pkgTask.then(() => loadStreetExtras(true));
    }
  }

  function isStreetStageVisible() {
    const street = $("v05StreetStage");
    if (!street) return false;
    if (curStageTab === "street") return true;
    return !!(street.classList && typeof street.classList.contains === "function" && street.classList.contains("active"));
  }

  function emitLivingWorldUpdated(detail) {
    if (typeof window === "undefined" || typeof window.CustomEvent !== "function") return;
    let ev;
    try {
      ev = new window.CustomEvent("nyairo:living-world-updated", { detail: detail || {} });
    } catch (_e) {
      return;
    }
    try {
      if (typeof document !== "undefined" && typeof document.dispatchEvent === "function") {
        document.dispatchEvent(ev);
      }
      if (typeof window.dispatchEvent === "function") {
        window.dispatchEvent(ev);
      }
    } catch (_e2) {}
  }

  function bindStreetLivingWorldListenerOnce() {
    if (streetLivingWorldListenerBound) return;
    if (typeof window === "undefined" || typeof window.addEventListener !== "function") return;
    streetLivingWorldListenerBound = true;
    window.addEventListener("nyairo:living-world-updated", ev => {
      const src = ev && ev.detail && ev.detail.source;
      if (window.NyairoVirtualWorld && typeof window.NyairoVirtualWorld.invalidateLiveState === "function") {
        window.NyairoVirtualWorld.invalidateLiveState();
      }
      if (src === "street_stage_internal") {
        if (isStreetStageVisible()) renderStreetStage();
        return;
      }
      if (isStreetStageVisible()) {
        loadStreetExtras(true);
        renderStreetStage();
      }
    });
  }

  function switchStageTab(tab) {
    curStageTab = tab === "street" ? "street" : "room";
    const tabRoom = $("btnV05TabRoom");
    const tabStreet = $("btnV05TabStreet");
    const indoor = $("v05IndoorStage");
    const street = $("v05StreetStage");
    if (tabRoom) tabRoom.classList.toggle("active", curStageTab === "room");
    if (tabStreet) tabStreet.classList.toggle("active", curStageTab === "street");
    if (indoor) indoor.style.display = curStageTab === "room" ? "flex" : "none";
    if (street) street.classList.toggle("active", curStageTab === "street");
    if (curStageTab === "street") {
      loadStreetExtras();
      renderStreetStage();
    }
  }

  async function loadStreetExtras(forceLive) {
    bindStreetLivingWorldListenerOnce();
    const w46Promise = (typeof window !== "undefined" && window.NyairoW46RoomStage && typeof window.NyairoW46RoomStage.refresh === "function")
      ? Promise.resolve(window.NyairoW46RoomStage.refresh()).catch(() => null)
      : Promise.resolve(null);
    try {
      const vw = (typeof window !== "undefined" && window.NyairoVirtualWorld) ? window.NyairoVirtualWorld : null;
      const livePromise = (vw && typeof vw.ensureLiveState === "function")
        ? Promise.resolve(vw.ensureLiveState(Boolean(forceLive))).catch(() => null)
        : Promise.resolve(null);
      const pkgPromise = (typeof window !== "undefined" && !window.cachedWorldPkg && typeof window.ensureWorldPackage === "function")
        ? Promise.resolve(window.ensureWorldPackage(false)).catch(() => null)
        : Promise.resolve(null);
      const [nb, out, enc, tw, ltDoc, liveState] = await Promise.all([
        jget("/api/v07/v04-neighborhood").catch(() => null),
        jget("/api/v07/outing-places").catch(() => null),
        jget("/api/v08/v03-encounters").catch(() => null),
        jget("/api/v05-stage/twists").catch(() => null),
        jget("/api/v05/living-town").catch(() => null),
        livePromise,
        pkgPromise,
        w46Promise
      ]);
      if (nb && nb.ok) neighborhoodState = nb.data || nb;
      if (out && out.ok) outingState = out;
      if (enc && enc.ok) encountersState = enc.data || enc;
      if (tw && tw.ok) window.__nyairoV05Twists = tw;

      const ltUnwrapped = (ltDoc && ltDoc.ok !== false)
        ? ((ltDoc.data && typeof ltDoc.data === "object") ? ltDoc.data : ltDoc)
        : null;
      const liveLt = (liveState && liveState.livingTown && Object.keys(liveState.livingTown).length)
        ? liveState.livingTown
        : (ltUnwrapped || (latestLivingTownData && latestLivingTownData.livingTown) || {});
      const w46HcRaw = (typeof window !== "undefined" && window.NyairoW46RoomStage && window.NyairoW46RoomStage._state)
        ? window.NyairoW46RoomStage._state.homeCraft
        : null;
      const w46Hc = (w46HcRaw && w46HcRaw.data) ? w46HcRaw.data : (w46HcRaw || {});
      const liveHc = (liveState && liveState.homeCraft && Object.keys(liveState.homeCraft).length)
        ? liveState.homeCraft
        : (Object.keys(w46Hc).length ? w46Hc : ((latestLivingTownData && latestLivingTownData.homeCraft) || {}));
      const liveEco = (liveState && liveState.ecology) || (latestLivingTownData && latestLivingTownData.ecology) || {};

      latestLivingTownData = {
        livingTown: liveLt,
        homeCraft: liveHc,
        ecology: liveEco,
        ferry_and_lamps: liveLt.ferry_and_lamps || null,
        alley_kitten: liveLt.alley_kitten || null,
        partner_presence: liveLt.partner_presence || null,
        npcs: liveLt.npcs || liveLt.regulars || [],
        co_walking: Boolean(liveLt.co_walking || (liveLt.partner_presence && liveLt.partner_presence.dual_walk)),
        sound_scent_map: liveLt.sound_scent_map || null,
        pitfall_map_notes: Array.isArray(liveHc.pitfall_map_notes) ? liveHc.pitfall_map_notes : []
      };

      const mc = (liveLt && liveLt.season_solar && liveLt.season_solar.microclimate) || {};
      const stWeather = (stageSnap && stageSnap.stage && stageSnap.stage.weather && stageSnap.stage.weather.weather) || "";
      latestStreetWeather = String(
        (neighborhoodState && neighborhoodState.weather) ||
        mc.weather_condition ||
        mc.weather ||
        stWeather ||
        latestStreetWeather ||
        ""
      );
      renderStreetStage();
    } catch (e) {}
  }

  async function loadPopoverExtras(spot) {
    try {
      if (spot === "bed" || spot === "cushion") {
        const [ad, sm] = await Promise.all([
          jget("/api/v07/adult-intimacy").catch(() => null),
          jget("/api/v07/somatic-comfort").catch(() => null)
        ]);
        if (ad && ad.ok) adultState = ad;
        if (sm && sm.ok) somaticState = sm;
      } else if (spot === "desk") {
        const [st, sm] = await Promise.all([
          jget("/api/v07/stance-containment").catch(() => null),
          jget("/api/v07/somatic-comfort").catch(() => null)
        ]);
        if (st && st.ok) stanceState = st;
        if (sm && sm.ok) somaticState = sm;
      } else if (spot === "entrance" || spot === "kitchen") {
        const sm = await jget("/api/v07/somatic-comfort").catch(() => null);
        if (sm && sm.ok) somaticState = sm;
      }
      renderSpotPopover();
    } catch (e) {}
  }

  function svgEl(tag, attrs) {
    const el = document.createElementNS(SVG_NS, tag);
    if (attrs) {
      Object.keys(attrs).forEach(k => el.setAttribute(k, String(attrs[k])));
    }
    return el;
  }

  function ensureSeasonPreviewBar() {
    if ($("v05SeasonPreviewBar")) return $("v05SeasonPreviewBar");
    const liveStage = $("v05RoomLiveStage");
    const indoor = $("v05IndoorStage");
    if (!liveStage || !indoor) return null;

    const bar = document.createElement("div");
    bar.id = "v05SeasonPreviewBar";
    bar.className = "v05-season-bar";
    bar.setAttribute("data-season", "autumn");
    bar.setAttribute("data-preview-mode", previewSeasonMode);

    const mainRow = document.createElement("div");
    mainRow.className = "v05-season-bar-main";

    const info = document.createElement("div");
    info.className = "v05-season-info";

    const badge = document.createElement("span");
    badge.id = "v05SolarTermBadge";
    badge.className = "v05-solar-badge";
    badge.textContent = "时令同步中";

    const phen = document.createElement("span");
    phen.id = "v05SeasonPhenology";
    phen.className = "v05-season-phenology";
    phen.textContent = "";

    const sunPill = document.createElement("span");
    sunPill.id = "v05SeasonSunlight";
    sunPill.className = "v05-sunlight-pill";
    sunPill.textContent = "";

    info.appendChild(badge);
    info.appendChild(phen);
    info.appendChild(sunPill);

    const ctrl = document.createElement("div");
    ctrl.className = "v05-season-preview-ctrl";
    ctrl.setAttribute("role", "group");
    ctrl.setAttribute("aria-label", "预览四季");

    const lbl = document.createElement("span");
    lbl.className = "v05-season-preview-lbl";
    lbl.textContent = "预览四季：";

    const seg = document.createElement("div");
    seg.id = "v05SeasonPreviewSeg";
    seg.className = "v05-seg-group v05-season-seg";

    const options = [
      ["live", "实况"],
      ["spring", "春"],
      ["summer", "夏"],
      ["autumn", "秋"],
      ["winter", "冬"]
    ];
    options.forEach(pair => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "v05-seg-btn" + (previewSeasonMode === pair[0] ? " active" : "");
      btn.setAttribute("data-v05-season-preview", pair[0]);
      btn.textContent = pair[1];
      btn.addEventListener("click", () => {
        setSeasonPreviewMode(pair[0]);
      });
      seg.appendChild(btn);
    });

    ctrl.appendChild(lbl);
    ctrl.appendChild(seg);
    mainRow.appendChild(info);
    mainRow.appendChild(ctrl);

    const notice = document.createElement("div");
    notice.id = "v05SeasonPreviewNotice";
    notice.className = "v05-season-preview-notice";
    notice.hidden = true;

    bar.appendChild(mainRow);
    bar.appendChild(notice);
    liveStage.insertBefore(bar, indoor);
    return bar;
  }

  function ensureSeasonSvgLayers() {
    const svg = $("v05RoomSvg");
    if (!svg || $("v05SeasonOverlayLayer")) return;

    // 1. Gradients & East-Window ClipPath (<defs>)
    const defs = svgEl("defs", { id: "v05SeasonSvgDefs" });
    const addLinearGrad = (id, stops) => {
      const lg = svgEl("linearGradient", { id: id, x1: "0%", y1: "0%", x2: "100%", y2: "100%" });
      stops.forEach(st => {
        lg.appendChild(svgEl("stop", { offset: st[0], "stop-color": st[1], "stop-opacity": st[2] }));
      });
      defs.appendChild(lg);
    };
    addLinearGrad("v05SkyGradSpring", [
      ["0%", "#d9f0ec", "0.78"],
      ["58%", "#e7f3e8", "0.72"],
      ["100%", "#f7dfe7", "0.76"]
    ]);
    addLinearGrad("v05SkyGradSummer", [
      ["0%", "#79c2ef", "0.78"],
      ["60%", "#bce5fa", "0.70"],
      ["100%", "#eef8fc", "0.66"]
    ]);
    addLinearGrad("v05SkyGradAutumn", [
      ["0%", "#e8a862", "0.76"],
      ["55%", "#f5ce8c", "0.70"],
      ["100%", "#fbe7be", "0.66"]
    ]);
    addLinearGrad("v05SkyGradWinter", [
      ["0%", "#6f86a6", "0.78"],
      ["60%", "#9cb1cb", "0.72"],
      ["100%", "#c8d6e6", "0.66"]
    ]);

    const lampRad = svgEl("radialGradient", { id: "v05WinterLampGrad", cx: "50%", cy: "50%", r: "50%" });
    lampRad.appendChild(svgEl("stop", { offset: "0%", "stop-color": "#f6be6e", "stop-opacity": "0.42" }));
    lampRad.appendChild(svgEl("stop", { offset: "58%", "stop-color": "#eab162", "stop-opacity": "0.18" }));
    lampRad.appendChild(svgEl("stop", { offset: "100%", "stop-color": "#eab162", "stop-opacity": "0" }));
    defs.appendChild(lampRad);

    const clipWin = svgEl("clipPath", { id: "v05EastWindowClip" });
    clipWin.appendChild(svgEl("rect", { x: "151", y: "17", width: "148", height: "56", rx: "6" }));
    defs.appendChild(clipWin);

    svg.insertBefore(defs, svg.firstChild);

    // 2. East Window Sky & Summer Canopy Silhouette inserted INSIDE bed hotspot (behind labels & rain lines)
    const bedGroup = svg.querySelector('.v05-hotspot[data-spot="bed"]');
    if (bedGroup) {
      const winSkyGroup = svgEl("g", {
        id: "v05SeasonWindowSky",
        class: "v05-season-layer",
        "pointer-events": "none",
        "clip-path": "url(#v05EastWindowClip)"
      });
      const skyRect = svgEl("rect", {
        id: "v05SeasonSkyRect",
        x: "151",
        y: "17",
        width: "148",
        height: "56",
        rx: "6",
        fill: "url(#v05SkyGradAutumn)",
        opacity: "0.52"
      });
      winSkyGroup.appendChild(skyRect);

      // Summer dense green canopy silhouette along top of window pane
      const summerCanopy = svgEl("g", { id: "v05SummerWindowCanopy", style: "display:none" });
      [
        [164, 19, 15, "#3d7a56", "0.64"],
        [186, 16, 17, "#4c8e64", "0.58"],
        [210, 19, 13, "#3d7a56", "0.52"],
        [262, 18, 15, "#4c8e64", "0.58"],
        [286, 20, 17, "#3a7351", "0.66"]
      ].forEach(c => {
        summerCanopy.appendChild(svgEl("circle", { cx: c[0], cy: c[1], r: c[2], fill: c[3], opacity: c[4] }));
      });
      winSkyGroup.appendChild(summerCanopy);

      const hsBox = bedGroup.querySelector(".v05-hs-box");
      if (hsBox && hsBox.nextSibling) {
        bedGroup.insertBefore(winSkyGroup, hsBox.nextSibling);
      } else {
        bedGroup.appendChild(winSkyGroup);
      }
    }

    // 3. Back Ambient Layer (behind furniture hotspots, after #v05LampCircle)
    const backLayer = svgEl("g", {
      id: "v05SeasonBackLayer",
      class: "v05-season-layer",
      "pointer-events": "none"
    });

    // Summer swaying dappled leaf shadows on floor around sunbeam
    const summerShadows = svgEl("g", {
      id: "v05SummerLeafShadows",
      class: "v05-leaf-sway",
      style: "display:none"
    });
    [
      [212, 274, 20, 6.5, "-12"],
      [262, 286, 24, 7.5, "8"],
      [318, 272, 18, 6, "-15"],
      [356, 294, 22, 7, "11"],
      [240, 314, 17, 5.5, "-6"],
      [304, 322, 21, 6.5, "9"]
    ].forEach(e => {
      summerShadows.appendChild(svgEl("ellipse", {
        cx: e[0],
        cy: e[1],
        rx: e[2],
        ry: e[3],
        fill: "#4a8460",
        opacity: "0.18",
        transform: "rotate(" + e[4] + " " + e[0] + " " + e[1] + ")"
      }));
    });
    backLayer.appendChild(summerShadows);

    // Winter warm amber desk lamp halo
    const winterHalo = svgEl("circle", {
      id: "v05WinterLampHalo",
      cx: "322",
      cy: "196",
      r: "126",
      fill: "url(#v05WinterLampGrad)",
      style: "display:none"
    });
    backLayer.appendChild(winterHalo);

    const lampCircle = $("v05LampCircle");
    if (lampCircle && lampCircle.nextSibling) {
      svg.insertBefore(backLayer, lampCircle.nextSibling);
    } else {
      svg.appendChild(backLayer);
    }

    // 4. Foreground Seasonal Accent Layer (pointer-events: none, never blocks hotspots)
    const overlay = svgEl("g", {
      id: "v05SeasonOverlayLayer",
      class: "v05-season-layer",
      "pointer-events": "none"
    });

    // --- Spring Layer: 5 gently drifting sakura petals + sprout twigs on east sill ---
    const springG = svgEl("g", { id: "v05SeasonLayerSpring", style: "display:none" });
    const sproutPathA = svgEl("path", {
      d: "M156,74 Q162,64 172,60 M162,68 Q169,69 175,65",
      fill: "none",
      stroke: "#669c74",
      "stroke-width": "1.4",
      "stroke-linecap": "round"
    });
    const sproutLeafA = svgEl("ellipse", { cx: "174", cy: "59", rx: "4.5", ry: "2.3", fill: "#7db688", transform: "rotate(-22 174 59)" });
    const sproutLeafB = svgEl("ellipse", { cx: "177", cy: "65", rx: "3.8", ry: "2.0", fill: "#8ec498", transform: "rotate(14 177 65)" });
    const sproutPathB = svgEl("path", {
      d: "M292,74 Q286,65 278,61",
      fill: "none",
      stroke: "#669c74",
      "stroke-width": "1.3",
      "stroke-linecap": "round"
    });
    const sproutLeafC = svgEl("ellipse", { cx: "276", cy: "60", rx: "4.0", ry: "2.1", fill: "#7db688", transform: "rotate(24 276 60)" });
    springG.appendChild(sproutPathA);
    springG.appendChild(sproutLeafA);
    springG.appendChild(sproutLeafB);
    springG.appendChild(sproutPathB);
    springG.appendChild(sproutLeafC);

    const springPetals = [
      [182, 34, -22, "0s", "#f0b4c6"],
      [252, 46, 26, "0.9s", "#f7cedb"],
      [212, 108, -32, "1.8s", "#f0b4c6"],
      [294, 134, 18, "2.6s", "#f5c4d3"],
      [346, 268, -15, "3.3s", "#f0b4c6"]
    ];
    springPetals.forEach(p => {
      const wrap = svgEl("g", { transform: "translate(" + p[0] + "," + p[1] + ") rotate(" + p[2] + ")" });
      const pet = svgEl("ellipse", {
        cx: "0",
        cy: "0",
        rx: "4.8",
        ry: "2.5",
        fill: p[4],
        opacity: "0.86",
        class: "v05-petal-drift"
      });
      pet.style.animationDelay = p[3];
      wrap.appendChild(pet);
      springG.appendChild(wrap);
    });
    overlay.appendChild(springG);

    // --- Summer Layer: subtle bright sunlit leaf glints ---
    const summerG = svgEl("g", { id: "v05SeasonLayerSummer", style: "display:none" });
    [
      [176, 30, 3.2], [204, 24, 2.6], [272, 29, 3.0], [290, 34, 2.4]
    ].forEach(gl => {
      summerG.appendChild(svgEl("circle", { cx: gl[0], cy: gl[1], r: gl[2], fill: "#fff7c8", opacity: "0.62" }));
    });
    overlay.appendChild(summerG);

    // --- Autumn Layer: drifting ginkgo fan leaves & warm maple leaves ---
    const autumnG = svgEl("g", { id: "v05SeasonLayerAutumn", style: "display:none" });
    const ginkgoCoords = [
      [176, 46, -24, "0s"],
      [264, 62, 18, "1.4s"],
      [388, 274, -14, "2.7s"]
    ];
    ginkgoCoords.forEach(g => {
      const wrap = svgEl("g", { transform: "translate(" + g[0] + "," + g[1] + ") rotate(" + g[2] + ")" });
      const leaf = svgEl("path", {
        d: "M0,4 L-6,-3 A7,7 0 0,1 6,-3 Z",
        fill: "#e3aa42",
        opacity: "0.88",
        class: "v05-leaf-drift"
      });
      leaf.style.animationDelay = g[3];
      wrap.appendChild(leaf);
      autumnG.appendChild(wrap);
    });
    const mapleCoords = [
      [216, 108, 28, "0.8s"],
      [314, 130, -20, "2.1s"],
      [428, 266, 14, "3.2s"]
    ];
    mapleCoords.forEach(m => {
      const wrap = svgEl("g", { transform: "translate(" + m[0] + "," + m[1] + ") rotate(" + m[2] + ")" });
      const leaf = svgEl("path", {
        d: "M0,-5 L2,-1 L6,-1 L2.5,1.8 L4,5.2 L0,2.8 L-4,5.2 L-2.5,1.8 L-6,-1 L-2,-1 Z",
        fill: "#cc603f",
        opacity: "0.86",
        class: "v05-leaf-drift"
      });
      leaf.style.animationDelay = m[3];
      wrap.appendChild(leaf);
      autumnG.appendChild(wrap);
    });
    overlay.appendChild(autumnG);

    // --- Winter Layer: crystalline inner glass frost rim + snow flurries + desk teacup steam ---
    const winterG = svgEl("g", { id: "v05SeasonLayerWinter", style: "display:none" });

    // Crystalline inner glass frost rim (#v05WinterFrostRim) inside east window
    const frostRim = svgEl("g", { id: "v05WinterFrostRim", "clip-path": "url(#v05EastWindowClip)" });
    [
      "M151,17 L180,17 L166,25 L151,40 Z",
      "M299,17 L270,17 L284,25 L299,40 Z",
      "M151,73 L180,73 L166,65 L151,50 Z",
      "M299,73 L270,73 L284,65 L299,50 Z"
    ].forEach(dStr => {
      frostRim.appendChild(svgEl("path", {
        d: dStr,
        fill: "#eef6ff",
        "fill-opacity": "0.52",
        stroke: "#ffffff",
        "stroke-width": "1.1",
        "stroke-opacity": "0.85"
      }));
    });
    frostRim.appendChild(svgEl("rect", {
      x: "152",
      y: "18",
      width: "146",
      height: "54",
      rx: "5.5",
      fill: "none",
      stroke: "#dcecff",
      "stroke-width": "1.4",
      "stroke-dasharray": "6 4",
      opacity: "0.78"
    }));
    winterG.appendChild(frostRim);

    // Soft snow flurries inside window pane
    const snowWrap = svgEl("g", { "clip-path": "url(#v05EastWindowClip)" });
    const snowFlakes = [
      [168, 28, 1.9, "0s"], [192, 42, 1.6, "0.7s"], [214, 26, 2.0, "1.3s"],
      [238, 36, 1.7, "0.4s"], [258, 25, 2.1, "1.9s"], [280, 44, 1.8, "1.1s"],
      [180, 58, 1.6, "2.2s"], [246, 56, 1.9, "1.5s"], [272, 60, 1.5, "0.9s"]
    ];
    snowFlakes.forEach(sf => {
      const c = svgEl("circle", {
        cx: sf[0],
        cy: sf[1],
        r: sf[2],
        fill: "#ffffff",
        opacity: "0.88",
        class: "v05-snow-fall"
      });
      c.style.animationDelay = sf[3];
      snowWrap.appendChild(c);
    });
    winterG.appendChild(snowWrap);

    // Rising teacup steam lines at right corner of desk
    const steamG = svgEl("g", { id: "v05WinterTeacupSteam" });
    [
      ["M424,182 Q420,174 425,166 Q429,158 424,151", "0s"],
      ["M431,184 Q427,176 432,168 Q436,160 431,153", "0.8s"],
      ["M438,181 Q434,174 439,167 Q442,160 438,154", "1.5s"]
    ].forEach(st => {
      const p = svgEl("path", {
        d: st[0],
        fill: "none",
        stroke: "#f6d8ae",
        "stroke-width": "1.35",
        "stroke-linecap": "round",
        opacity: "0.78",
        class: "v05-steam-rise"
      });
      p.style.animationDelay = st[1];
      steamG.appendChild(p);
    });
    winterG.appendChild(steamG);

    overlay.appendChild(winterG);
    svg.appendChild(overlay);
    ensureRoofMicroscaleSvgLayers();
  }

  function ensureRoofMicroscaleSvgLayers() {
    const svg = $("v05RoomSvg");
    if (!svg || $("v05RoofInteractiveLayer")) return;

    // 1. Add Ch. 110 & Ch. 116 defs into #v05SeasonSvgDefs
    let defs = $("v05SeasonSvgDefs");
    if (!defs) {
      defs = svgEl("defs", { id: "v05SeasonSvgDefs" });
      svg.insertBefore(defs, svg.firstChild);
    }

    if (!$("v05ClosedPaneClip")) {
      const closedClip = svgEl("clipPath", { id: "v05ClosedPaneClip" });
      closedClip.appendChild(svgEl("rect", { id: "v05ClosedPaneLeft", x: "151", y: "17", width: "73", height: "56", rx: "4" }));
      closedClip.appendChild(svgEl("rect", { id: "v05ClosedPaneRight", x: "226", y: "17", width: "73", height: "56", rx: "4" }));
      defs.appendChild(closedClip);
    }

    if (!$("v05NightSkyGrad")) {
      const ng = svgEl("linearGradient", { id: "v05NightSkyGrad", x1: "0%", y1: "0%", x2: "0%", y2: "100%" });
      ng.appendChild(svgEl("stop", { offset: "0%", "stop-color": "#0d1626", "stop-opacity": "0.96" }));
      ng.appendChild(svgEl("stop", { offset: "62%", "stop-color": "#16243b", "stop-opacity": "0.92" }));
      ng.appendChild(svgEl("stop", { offset: "100%", "stop-color": "#20334f", "stop-opacity": "0.88" }));
      defs.appendChild(ng);
    }

    if (!$("v05BrassKnobGrad")) {
      const bg = svgEl("radialGradient", { id: "v05BrassKnobGrad", cx: "38%", cy: "34%", r: "65%" });
      bg.appendChild(svgEl("stop", { offset: "0%", "stop-color": "#dfc79f" }));
      bg.appendChild(svgEl("stop", { offset: "58%", "stop-color": "#b79361" }));
      bg.appendChild(svgEl("stop", { offset: "100%", "stop-color": "#80623c" }));
      defs.appendChild(bg);
    }

    if (!$("v05PassingBeamGrad")) {
      const pg = svgEl("linearGradient", { id: "v05PassingBeamGrad", x1: "0%", y1: "0%", x2: "0%", y2: "100%" });
      pg.appendChild(svgEl("stop", { offset: "0%", "stop-color": "#f3e7d3", "stop-opacity": "0.92" }));
      pg.appendChild(svgEl("stop", { offset: "72%", "stop-color": "#f3e7d3", "stop-opacity": "0.78" }));
      pg.appendChild(svgEl("stop", { offset: "100%", "stop-color": "#f3e7d3", "stop-opacity": "0.18" }));
      defs.appendChild(pg);
    }

    // 2. Ch. 116 #1 Night Sky Stars & Coastal Lamps inside #v05SeasonWindowSky (behind #v05HsBedLabel)
    const winSkyGroup = $("v05SeasonWindowSky");
    if (winSkyGroup && !$("v05NightWindowStars")) {
      const starsG = svgEl("g", {
        id: "v05NightWindowStars",
        class: "v05-night-stars",
        "pointer-events": "none",
        style: "display:none"
      });
      starsG.appendChild(svgEl("rect", {
        x: "151",
        y: "17",
        width: "148",
        height: "56",
        rx: "6",
        fill: "url(#v05NightSkyGrad)"
      }));
      const starCoords = [
        [158, 22, 1.05, "#f5f8ff"],
        [184, 21, 0.85, "#dce9ff"],
        [214, 23, 1.15, "#f5f8ff"],
        [238, 21, 0.9, "#e6f0ff"],
        [264, 23, 1.1, "#f5f8ff"],
        [288, 22, 0.95, "#dce9ff"],
        [293, 31, 0.85, "#f5f8ff"]
      ];
      starCoords.forEach(sc => {
        starsG.appendChild(svgEl("circle", {
          cx: sc[0],
          cy: sc[1],
          r: sc[2],
          fill: sc[3],
          opacity: "0.95"
        }));
      });
      // Two distant coastal streetlamps in bottom-right clear band (278,66) & (291,68)
      [[278, 66, 2.8, 1.05], [291, 68, 2.4, 0.95]].forEach(lp => {
        starsG.appendChild(svgEl("circle", { cx: lp[0], cy: lp[1], r: lp[2], fill: "#f3e7d3", opacity: "0.26" }));
        starsG.appendChild(svgEl("circle", { cx: lp[0], cy: lp[1], r: lp[3], fill: "#f3e7d3", opacity: "0.92" }));
      });
      winSkyGroup.appendChild(starsG);
    }

    // 3. Ch. 116 #1 Double-Pane Warm Reflection clipped strictly to #v05ClosedPaneClip
    const bedGroup = svg.querySelector('.v05-hotspot[data-spot="bed"]');
    if (bedGroup && !$("v05NightGlassReflection")) {
      const reflG = svgEl("g", {
        id: "v05NightGlassReflection",
        class: "v05-glass-reflection",
        "clip-path": "url(#v05ClosedPaneClip)",
        "pointer-events": "none",
        style: "opacity:0"
      });
      // Restrained warm ivory double-pane glaze (group max opacity <= 0.20)
      reflG.appendChild(svgEl("rect", {
        x: "151",
        y: "17",
        width: "148",
        height: "56",
        fill: "#f3e7d3",
        "fill-opacity": "0.24"
      }));
      // Left fixed pane subtle diagonal sheen + 1.5px ghost
      reflG.appendChild(svgEl("polygon", {
        points: "160,17 192,17 174,73 151,73",
        fill: "#f3e7d3",
        "fill-opacity": "0.32"
      }));
      reflG.appendChild(svgEl("polygon", {
        points: "161.5,15.5 193.5,15.5 175.5,71.5 152.5,71.5",
        fill: "#f3e7d3",
        "fill-opacity": "0.16"
      }));
      // Right casement pane warm desk lamp reflection + 1.5px/-1.5px secondary ghost
      reflG.appendChild(svgEl("ellipse", {
        cx: "264",
        cy: "48",
        rx: "20",
        ry: "13",
        fill: "#f3e7d3",
        "fill-opacity": "0.90"
      }));
      reflG.appendChild(svgEl("ellipse", {
        cx: "264",
        cy: "48",
        rx: "10",
        ry: "6.5",
        fill: "#fffaf2",
        "fill-opacity": "0.95"
      }));
      reflG.appendChild(svgEl("ellipse", {
        cx: "265.5",
        cy: "46.5",
        rx: "20",
        ry: "13",
        fill: "none",
        stroke: "#f3e7d3",
        "stroke-width": "1.2",
        "stroke-opacity": "0.62"
      }));
      reflG.appendChild(svgEl("ellipse", {
        cx: "265.5",
        cy: "46.5",
        rx: "13.5",
        ry: "8.8",
        fill: "#f3e7d3",
        "fill-opacity": "0.42"
      }));
      // Teacup silhouette ghost (276..285, 56..63) + secondary ghost
      reflG.appendChild(svgEl("rect", {
        x: "276",
        y: "56",
        width: "9",
        height: "7",
        rx: "1.8",
        fill: "#f3e7d3",
        "fill-opacity": "0.72"
      }));
      reflG.appendChild(svgEl("rect", {
        x: "277.5",
        y: "54.5",
        width: "9",
        height: "7",
        rx: "1.8",
        fill: "#f3e7d3",
        "fill-opacity": "0.34"
      }));
      // Crisp vertical sash glass edge line (dynamically tracks 226 + sashW)
      reflG.appendChild(svgEl("line", {
        id: "v05ClosedPaneEdge",
        x1: "298.5",
        y1: "17",
        x2: "298.5",
        y2: "73",
        stroke: "#f3e7d3",
        "stroke-width": "1.1",
        "stroke-opacity": "0.85",
        style: "display:none"
      }));
      if (winSkyGroup && winSkyGroup.nextSibling) {
        bedGroup.insertBefore(reflG, winSkyGroup.nextSibling);
      } else {
        bedGroup.appendChild(reflG);
      }
    }

    // 4. Ch. 116 #4 Passing Window Beam + Ch. 110 #5/#6 Bottom Wooden Sill inside #v05SeasonBackLayer
    const backLayer = $("v05SeasonBackLayer");
    if (backLayer) {
      if (!$("v05PassingWindowBeam")) {
        const beamG = svgEl("g", {
          id: "v05PassingWindowBeam",
          "pointer-events": "none",
          opacity: "0.08",
          style: "display:none"
        });
        beamG.appendChild(svgEl("polygon", {
          points: "0,14 34,14 14,128 -20,128",
          fill: "url(#v05PassingBeamGrad)"
        }));
        beamG.appendChild(svgEl("polygon", {
          points: "40,14 74,14 54,128 20,128",
          fill: "url(#v05PassingBeamGrad)"
        }));
        backLayer.appendChild(beamG);
      }
      if (!$("v05BottomWoodenSill")) {
        const sillG = svgEl("g", { id: "v05BottomWoodenSill", "pointer-events": "none" });
        sillG.appendChild(svgEl("rect", {
          x: "176",
          y: "356",
          width: "292",
          height: "10",
          rx: "4",
          fill: "var(--v05-sill-wood)",
          stroke: "var(--v05-line-strong)",
          "stroke-width": "0.9"
        }));
        sillG.appendChild(svgEl("line", {
          x1: "180",
          y1: "358.5",
          x2: "464",
          y2: "358.5",
          stroke: "rgba(255,255,255,0.12)",
          "stroke-width": "0.7"
        }));
        backLayer.appendChild(sillG);
      }
    }

    // 5. Desk Micro-Scales inside `desk` hotspot (zero text overlap: y=210..238, x=351..452)
    const deskGroup = svg.querySelector('.v05-hotspot[data-spot="desk"]');
    if (deskGroup) {
      // 5a. Folded sill note under paperweight (351..359, 219..229)
      if (!$("v05DeskPaperweightNote")) {
        const pwG = svgEl("g", {
          id: "v05DeskPaperweightNote",
          "pointer-events": "none",
          style: "display:none"
        });
        pwG.appendChild(svgEl("polygon", {
          points: "351,221 358,219.5 359,229 352,229",
          fill: "#f3efe6",
          stroke: "var(--v05-line-strong)",
          "stroke-width": "0.65"
        }));
        pwG.appendChild(svgEl("path", {
          d: "M355,220 L358,223 L355.4,223.5",
          fill: "none",
          stroke: "#c8a678",
          "stroke-width": "0.6"
        }));
        pwG.appendChild(svgEl("ellipse", {
          cx: "355",
          cy: "224.5",
          rx: "3.4",
          ry: "2.1",
          fill: "#4a586d",
          stroke: "rgba(255,255,255,0.28)",
          "stroke-width": "0.5"
        }));
        deskGroup.appendChild(pwG);
      }

      // 5b. Ch. 116 #2 Open Book (361..415, 212..237)
      if (!$("v05DeskOpenBook")) {
        const bookG = svgEl("g", { id: "v05DeskOpenBook", "pointer-events": "none" });
        bookG.appendChild(svgEl("rect", {
          x: "364",
          y: "232.6",
          width: "48",
          height: "3.2",
          rx: "1.2",
          fill: "var(--v05-line-strong)",
          opacity: "0.58"
        }));
        bookG.appendChild(svgEl("path", {
          id: "v05BookLeftStack",
          d: "M 365,233 L 365,231.5 Q 376,229.5 388,232.5 L 388,233 Z",
          fill: "#efe9de",
          stroke: "var(--v05-line-strong)",
          "stroke-width": "0.8"
        }));
        bookG.appendChild(svgEl("g", { id: "v05BookLeftLines" }));
        bookG.appendChild(svgEl("path", {
          id: "v05BookRightStack",
          d: "M 388,232.5 Q 400,220 411,222 L 411,233 L 388,233 Z",
          fill: "#f5f0e6",
          stroke: "var(--v05-line-strong)",
          "stroke-width": "0.8"
        }));
        bookG.appendChild(svgEl("g", { id: "v05BookRightLines" }));
        bookG.appendChild(svgEl("line", {
          id: "v05BookSpine",
          x1: "388",
          y1: "228",
          x2: "388",
          y2: "235.6",
          stroke: "var(--v05-line-strong)",
          "stroke-width": "1"
        }));
        bookG.appendChild(svgEl("g", { id: "v05BookMarginTabs" }));
        deskGroup.appendChild(bookG);
      }

      // 5c. Ch. 116 #4 Porcelain Cup + Rim Glint + Coaster Slip + 15-min Water Ring (420..443, 210..238)
      if (!$("v05DeskCupAndRing")) {
        const cupG = svgEl("g", { id: "v05DeskCupAndRing", "pointer-events": "none" });
        // Coaster due-memo slip peeking from under coaster (419..434, 229..235)
        cupG.appendChild(svgEl("polygon", {
          id: "v05CoasterMemoSlip",
          points: "419,231.2 433.2,229.2 434,234.8 420,235.4",
          fill: "#f3e7d3",
          stroke: "#c8a678",
          "stroke-width": "0.65",
          style: "display:none"
        }));
        // 15-min evaporating water ring (cx=431, cy=229, r=8.5)
        const ringG = svgEl("g", { id: "v05DeskWaterRing", style: "display:none" });
        ringG.appendChild(svgEl("circle", {
          id: "v05WaterRingInnerSheen",
          cx: "431",
          cy: "229",
          r: "5.4",
          fill: "var(--v05-water-ring)",
          opacity: "0.14"
        }));
        ringG.appendChild(svgEl("circle", {
          id: "v05WaterRingOuter",
          cx: "431",
          cy: "229",
          r: "8.5",
          fill: "none",
          stroke: "var(--v05-water-ring)",
          "stroke-width": "1.25",
          "stroke-linecap": "round",
          opacity: "0.48"
        }));
        cupG.appendChild(ringG);
        // Saucer & porcelain cup (424..438, 212..224)
        cupG.appendChild(svgEl("ellipse", {
          cx: "431",
          cy: "225.2",
          rx: "9.2",
          ry: "2.4",
          fill: "var(--v05-elev)",
          stroke: "var(--v05-line-strong)",
          "stroke-width": "0.7"
        }));
        cupG.appendChild(svgEl("path", {
          d: "M424,212 L438,212 L436.6,223.4 Q431,225.6 425.4,223.4 Z",
          fill: "#f2f4f7",
          stroke: "var(--v05-line-strong)",
          "stroke-width": "0.8"
        }));
        cupG.appendChild(svgEl("path", {
          d: "M437.8,214.2 Q442.2,214.6 441.8,218.6 Q441.4,221.4 437.2,221.1",
          fill: "none",
          stroke: "#cfd5df",
          "stroke-width": "1.15"
        }));
        cupG.appendChild(svgEl("ellipse", {
          cx: "431",
          cy: "212.6",
          rx: "6.2",
          ry: "1.4",
          fill: "#c8a678",
          opacity: "0.55"
        }));
        cupG.appendChild(svgEl("line", {
          id: "v05CupRimGlint",
          x1: "424",
          y1: "212",
          x2: "438",
          y2: "212",
          stroke: "#ffffff",
          "stroke-width": "1.5",
          "stroke-linecap": "round",
          opacity: "0.28"
        }));
        deskGroup.appendChild(cupG);
      }

      // 5d. Ch. 116 #4 Desk Brass Lamp Stem (445..452, 198..236)
      if (!$("v05DeskBrassStem")) {
        const stemG = svgEl("g", { id: "v05DeskBrassStem", "pointer-events": "none" });
        stemG.appendChild(svgEl("rect", {
          x: "445",
          y: "233",
          width: "7",
          height: "3",
          rx: "1.2",
          fill: "#b29060"
        }));
        stemG.appendChild(svgEl("line", {
          x1: "448.5",
          y1: "204",
          x2: "448.5",
          y2: "233",
          stroke: "#c8a678",
          "stroke-width": "1.8",
          "stroke-linecap": "round"
        }));
        stemG.appendChild(svgEl("path", {
          d: "M445,204 Q448.5,198 452,202 L451,206 L445.5,205.5 Z",
          fill: "#c8a678",
          stroke: "rgba(255,255,255,0.22)",
          "stroke-width": "0.5"
        }));
        stemG.appendChild(svgEl("line", {
          id: "v05DeskBrassGlint",
          x1: "448.5",
          y1: "205",
          x2: "448.5",
          y2: "231",
          stroke: "#fff9eb",
          "stroke-width": "1.3",
          "stroke-linecap": "round",
          opacity: "0"
        }));
        deskGroup.appendChild(stemG);
      }
    }

    // 6. #v05RoofInteractiveLayer (inserted right before #v05SeasonOverlayLayer)
    const interLayer = svgEl("g", { id: "v05RoofInteractiveLayer" });

    // 6a. Ch. 110 #3 Ceiling Pull-Cord (122..138, 0..56)
    const pullG = svgEl("g", {
      id: "v05CeilingPullCord",
      class: "v05-roof-interactive",
      role: "button",
      tabindex: "0",
      "aria-label": "顶灯拉绳"
    });
    pullG.appendChild(svgEl("title", {})).textContent = "顶灯拉绳 · 点击恢复或切换全亮";
    pullG.appendChild(svgEl("rect", { x: "122", y: "0", width: "16", height: "56", fill: "transparent" }));
    pullG.appendChild(svgEl("line", {
      x1: "130",
      y1: "0",
      x2: "130",
      y2: "42",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1.4"
    }));
    pullG.appendChild(svgEl("circle", {
      cx: "130",
      cy: "46",
      r: "4.5",
      fill: "#b79361",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "0.9"
    }));
    pullG.appendChild(svgEl("circle", { cx: "130", cy: "51.2", r: "1.4", fill: "#8c6b4f" }));
    interLayer.appendChild(pullG);

    // 6b. Ch. 110 #3 Hand-Wound Bedside Alarm Clock (312..366, 18..74)
    const clockG = svgEl("g", {
      id: "v05BedsideAlarmClock",
      class: "v05-roof-interactive",
      role: "button",
      tabindex: "0",
      "aria-label": "床头小闹钟"
    });
    clockG.appendChild(svgEl("title", {})).textContent = "床头小闹钟 · 点击设定熄灯提醒时间";
    clockG.appendChild(svgEl("rect", {
      class: "v05-clock-box",
      x: "312",
      y: "18",
      width: "54",
      height: "56",
      rx: "7",
      fill: "var(--v05-card)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1"
    }));
    clockG.appendChild(svgEl("circle", {
      cx: "339",
      cy: "41",
      r: "17",
      fill: "var(--v05-inset)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1.05"
    }));
    // 12, 3, 6, 9 dial ticks
    [[339, 26, 339, 28.5], [354, 41, 351.5, 41], [339, 56, 339, 53.5], [324, 41, 326.5, 41]].forEach(tk => {
      clockG.appendChild(svgEl("line", {
        x1: tk[0], y1: tk[1], x2: tk[2], y2: tk[3],
        stroke: "var(--v05-line-strong)",
        "stroke-width": "1"
      }));
    });
    clockG.appendChild(svgEl("line", {
      id: "v05ClockHandH",
      x1: "339",
      y1: "41",
      x2: "339",
      y2: "32",
      stroke: "var(--fg)",
      "stroke-width": "1.5",
      "stroke-linecap": "round"
    }));
    clockG.appendChild(svgEl("line", {
      id: "v05ClockHandM",
      x1: "339",
      y1: "41",
      x2: "339",
      y2: "28",
      stroke: "var(--v05-coastal-blue)",
      "stroke-width": "1.1",
      "stroke-linecap": "round"
    }));
    clockG.appendChild(svgEl("circle", { cx: "339", cy: "41", r: "1.6", fill: "var(--v05-coastal-blue)" }));
    const clockLbl = svgEl("text", {
      id: "v05ClockLabel",
      x: "339",
      y: "69",
      "text-anchor": "middle",
      class: "v05-hs-micro"
    });
    clockLbl.textContent = "熄灯钟·未设";
    clockG.appendChild(clockLbl);
    interLayer.appendChild(clockG);

    // 6c. Ch. 116 #3 Wood-Cabinet Brass Rotary Radio + Magic-Eye Bars (478..658, 16..74)
    const radioG = svgEl("g", {
      id: "v05WallBrassRadio",
      class: "v05-roof-interactive",
      "aria-label": "木壳黄铜旋钮收音机"
    });
    radioG.appendChild(svgEl("rect", {
      class: "v05-radio-body",
      x: "478",
      y: "16",
      width: "180",
      height: "58",
      rx: "7",
      fill: "var(--v05-card)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1"
    }));
    // Speaker grille (486..512, 24..66)
    radioG.appendChild(svgEl("rect", {
      x: "486",
      y: "24",
      width: "26",
      height: "42",
      rx: "4",
      fill: "var(--v05-inset)",
      stroke: "var(--v05-line)",
      "stroke-width": "0.8"
    }));
    [29, 35, 41, 47, 53, 59].forEach(gy => {
      radioG.appendChild(svgEl("line", {
        x1: "489",
        y1: gy,
        x2: "509",
        y2: gy,
        stroke: "var(--v05-line-strong)",
        "stroke-width": "1.1",
        "stroke-linecap": "round"
      }));
    });
    // Frequency scale window (518..608, 22..46)
    radioG.appendChild(svgEl("rect", {
      id: "v05RadioScaleWin",
      x: "518",
      y: "22",
      width: "90",
      height: "24",
      rx: "4",
      fill: "var(--v05-radio-dial)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "0.85"
    }));
    // Scale ticks (88..108 across x=523..603)
    for (let m = 88; m <= 108; m += 4) {
      const tx = +(523 + ((m - 88) / 20) * 80).toFixed(1);
      radioG.appendChild(svgEl("line", {
        x1: tx,
        y1: "38",
        x2: tx,
        y2: "43",
        stroke: "var(--v05-line-strong)",
        "stroke-width": "0.85"
      }));
    }
    RADIO_STATIONS_LIST.forEach(stFreq => {
      const sx = +(523 + ((stFreq - 88) / 20) * 80).toFixed(1);
      radioG.appendChild(svgEl("circle", {
        cx: sx,
        cy: "35.5",
        r: "1.1",
        fill: "#c8a678",
        opacity: "0.75"
      }));
    });
    // Magic-Eye dual converging bars (578..604, 26..29.5)
    radioG.appendChild(svgEl("rect", {
      x: "578",
      y: "26",
      width: "26",
      height: "3.5",
      rx: "1.75",
      fill: "rgba(0,0,0,0.28)"
    }));
    radioG.appendChild(svgEl("line", {
      x1: "591",
      y1: "25.2",
      x2: "591",
      y2: "30.3",
      stroke: "rgba(243,231,211,0.48)",
      "stroke-width": "0.8"
    }));
    radioG.appendChild(svgEl("rect", {
      id: "v05MagicEyeLeft",
      x: "578",
      y: "26.2",
      width: "6",
      height: "3.1",
      rx: "1.4",
      fill: "#c8a678",
      opacity: "0.82"
    }));
    radioG.appendChild(svgEl("rect", {
      id: "v05MagicEyeRight",
      x: "598",
      y: "26.2",
      width: "6",
      height: "3.1",
      rx: "1.4",
      fill: "#c8a678",
      opacity: "0.82"
    }));
    // Moving scale needle
    radioG.appendChild(svgEl("line", {
      id: "v05RadioNeedle",
      x1: "529.4",
      y1: "24",
      x2: "529.4",
      y2: "44",
      stroke: "#d4846a",
      "stroke-width": "1.5",
      "stroke-linecap": "round"
    }));
    // Frequency readout #v05RadioFreqText at (518, 62)
    const freqTxt = svgEl("text", {
      id: "v05RadioFreqText",
      x: "518",
      y: "62",
      class: "v05-radio-freq"
    });
    freqTxt.textContent = "89.6 MHz · 窗檐雨丝声";
    radioG.appendChild(freqTxt);

    // Brass rotary knob #v05RadioBrassKnob (cx=634, cy=45, r=14)
    const knobG = svgEl("g", {
      id: "v05RadioBrassKnob",
      role: "slider",
      tabindex: "0",
      "aria-label": "黄铜调频旋钮",
      "aria-valuemin": "88",
      "aria-valuemax": "108",
      "aria-valuenow": "89.6"
    });
    knobG.appendChild(svgEl("title", {})).textContent = "拖拽、滚轮或双击切换波段 (88.0-108.0 MHz)";
    knobG.appendChild(svgEl("circle", {
      cx: "634",
      cy: "45",
      r: "14",
      fill: "url(#v05BrassKnobGrad)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1"
    }));
    knobG.appendChild(svgEl("circle", {
      cx: "634",
      cy: "45",
      r: "10.2",
      fill: "var(--v05-radio-knob-core)",
      stroke: "rgba(255,255,255,0.22)",
      "stroke-width": "0.7"
    }));
    const ptrG = svgEl("g", { id: "v05RadioKnobPointer", transform: "rotate(-113.4 634 45)" });
    ptrG.appendChild(svgEl("line", {
      x1: "634",
      y1: "45",
      x2: "634",
      y2: "33.5",
      stroke: "#f3e7d3",
      "stroke-width": "1.8",
      "stroke-linecap": "round"
    }));
    knobG.appendChild(ptrG);
    radioG.appendChild(knobG);
    interLayer.appendChild(radioG);

    // 6d. Ch. 110 #2 Tea-Table Tin Box Drop Zone (188..304, 268..324)
    const tinG = svgEl("g", {
      id: "v05TeaTinDropZone",
      class: "v05-roof-interactive",
      "data-drop-zone": "tin",
      role: "button",
      tabindex: "0",
      "aria-label": "茶几铁皮盒"
    });
    tinG.appendChild(svgEl("rect", {
      class: "v05-drop-box",
      x: "188",
      y: "268",
      width: "116",
      height: "56",
      rx: "8",
      fill: "var(--v05-card)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1"
    }));
    // Minimal tin-lid motif
    tinG.appendChild(svgEl("rect", {
      x: "200",
      y: "276",
      width: "18",
      height: "6",
      rx: "2",
      fill: "var(--v05-sage)",
      opacity: "0.42"
    }));
    const tinTitle = svgEl("text", { id: "v05TeaTinTitle", x: "200", y: "298", class: "v05-hs-label" });
    tinTitle.textContent = "茶几铁皮盒";
    const tinSub = svgEl("text", { id: "v05TeaTinSub", x: "200", y: "314", class: "v05-hs-sub" });
    tinSub.textContent = "拖入短事暂存";
    tinG.appendChild(tinTitle);
    tinG.appendChild(tinSub);
    interLayer.appendChild(tinG);

    // 6e. Ch. 110 #2 Wastebasket / Winter Hearth Drop Zone (314..456, 268..324)
    const trashG = svgEl("g", {
      id: "v05TrashHearthDropZone",
      class: "v05-roof-interactive",
      "data-drop-zone": "trash",
      role: "button",
      tabindex: "0",
      "aria-label": "桌角废纸篓"
    });
    trashG.appendChild(svgEl("rect", {
      class: "v05-drop-box",
      x: "314",
      y: "268",
      width: "142",
      height: "56",
      rx: "8",
      fill: "var(--v05-card)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1"
    }));
    // Wastebasket icon (324..342, 282..312)
    const trashIcon = svgEl("g", { id: "v05TrashIcon", "pointer-events": "none" });
    trashIcon.appendChild(svgEl("line", { x1: "325", y1: "287", x2: "341", y2: "287", stroke: "var(--fg-2)", "stroke-width": "1.2", "stroke-linecap": "round" }));
    trashIcon.appendChild(svgEl("path", { d: "M327,287 L328.5,309 L337.5,309 L339,287", fill: "none", stroke: "var(--fg-2)", "stroke-width": "1.15" }));
    trashIcon.appendChild(svgEl("line", { x1: "331", y1: "290", x2: "331.5", y2: "306", stroke: "var(--v05-line-strong)", "stroke-width": "0.9" }));
    trashIcon.appendChild(svgEl("line", { x1: "335", y1: "290", x2: "334.5", y2: "306", stroke: "var(--v05-line-strong)", "stroke-width": "0.9" }));
    trashG.appendChild(trashIcon);

    // Winter hearth icon (324..342, 282..312) — shown only when eff.season === "winter"
    const hearthIcon = svgEl("g", { id: "v05HearthIcon", "pointer-events": "none", style: "display:none" });
    hearthIcon.appendChild(svgEl("path", {
      d: "M325,309 L325,292 A8,8 0 0,1 341,292 L341,309 Z",
      fill: "var(--v05-inset)",
      stroke: "var(--v05-warm)",
      "stroke-width": "1.2"
    }));
    hearthIcon.appendChild(svgEl("path", {
      d: "M330,308 Q333,298 336,308 Z",
      fill: "#d4846a",
      opacity: "0.78"
    }));
    hearthIcon.appendChild(svgEl("circle", { cx: "333", cy: "305", r: "2", fill: "#f3e7d3", opacity: "0.7" }));
    trashG.appendChild(hearthIcon);

    // One-shot 0.65s crumple / ember prop (strictly display:none at rest)
    const animProp = svgEl("g", { id: "v05DisposalAnimProp", "pointer-events": "none", style: "display:none" });
    animProp.appendChild(svgEl("polygon", {
      id: "v05DisposalShape",
      points: "330,295 335,292 338,297 334,301 329,299",
      fill: "#f3e7d3",
      stroke: "#c8a678",
      "stroke-width": "0.8"
    }));
    trashG.appendChild(animProp);

    const trTitle = svgEl("text", { id: "v05TrashHearthTitle", x: "350", y: "298", class: "v05-hs-label" });
    trTitle.textContent = "桌角废纸篓";
    const trSub = svgEl("text", { id: "v05TrashHearthSub", x: "350", y: "314", class: "v05-hs-sub" });
    trSub.textContent = "拖入废稿 · 零字化灰";
    trashG.appendChild(trTitle);
    trashG.appendChild(trSub);
    interLayer.appendChild(trashG);

    // 6f. Ch. 110 #6 Double-Sided Folded Sill Note Pad (188..322, 334..364)
    const padG = svgEl("g", {
      id: "v05WindowSillPad",
      class: "v05-roof-interactive",
      role: "button",
      tabindex: "0",
      "aria-label": "窗沿双面折角便签"
    });
    padG.appendChild(svgEl("rect", {
      class: "v05-sill-pad-box",
      x: "188",
      y: "334",
      width: "134",
      height: "30",
      rx: "5",
      fill: "var(--v05-card)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "1"
    }));
    // Fold corner hit triangle (308,334)-(322,334)-(322,348)
    padG.appendChild(svgEl("polygon", {
      id: "v05SillPadCorner",
      points: "308,334 322,334 322,348",
      fill: "var(--v05-lw-callout-bg)",
      stroke: "var(--v05-line-strong)",
      "stroke-width": "0.7"
    }));
    padG.appendChild(svgEl("polygon", {
      points: "308,334 308,348 322,348",
      fill: "var(--v05-elev)",
      opacity: "0.55",
      "pointer-events": "none"
    }));
    const padLbl = svgEl("text", { id: "v05SillPadLabel", x: "196", y: "353", class: "v05-hs-sub" });
    padLbl.textContent = "双面便签 · 朝外本机";
    padG.appendChild(padLbl);
    interLayer.appendChild(padG);

    // 6g. Ch. 110 #5 Honest Reunion Warm Teacup (336..456, 334..364, strictly display:none by default)
    const sillCupG = svgEl("g", {
      id: "v05SillReunionCup",
      class: "v05-roof-interactive",
      role: "button",
      tabindex: "0",
      "aria-label": "顺手留茶",
      style: "display:none"
    });
    sillCupG.appendChild(svgEl("rect", {
      class: "v05-sill-cup-box",
      x: "336",
      y: "334",
      width: "120",
      height: "30",
      rx: "5",
      fill: "var(--v05-card)",
      stroke: "var(--v05-warm)",
      "stroke-width": "1"
    }));
    // Mini teacup icon centered at (350, 349)
    sillCupG.appendChild(svgEl("ellipse", { cx: "350", cy: "354", rx: "6.5", ry: "1.8", fill: "var(--v05-line-strong)", opacity: "0.55" }));
    sillCupG.appendChild(svgEl("path", { d: "M345.5,345.5 L354.5,345.5 L353.5,353 Q350,354.6 346.5,353 Z", fill: "#f2f4f7", stroke: "var(--v05-line-strong)", "stroke-width": "0.7" }));
    sillCupG.appendChild(svgEl("circle", { cx: "350", cy: "346", r: "2", fill: "#c8a678", opacity: "0.65" }));
    const sillCupLbl = svgEl("text", { id: "v05SillCupLabel", x: "364", y: "353", class: "v05-hs-sub" });
    sillCupLbl.textContent = "顺手留茶 · 趁热";
    sillCupG.appendChild(sillCupLbl);
    interLayer.appendChild(sillCupG);

    const overlay = $("v05SeasonOverlayLayer");
    if (overlay && overlay.parentNode === svg) {
      svg.insertBefore(interLayer, overlay);
    } else {
      svg.appendChild(interLayer);
    }

    bindRoofSvgInteractions();
  }

  function todayLocalYMD() {
    const d = new Date();
    return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0");
  }

  function clampNumber(v, lo, hi) {
    const n = Number(v);
    if (!Number.isFinite(n)) return lo;
    return Math.max(lo, Math.min(hi, n));
  }

  function normalizeWindowKeyForSash(raw) {
    const w = String(raw || "closed").trim().toLowerCase();
    if (w === "ajar" || w === "cracked" || w === "crack" || w === "slit") return "cracked";
    if (w === "half" || w === "half_open" || w === "half-open") return "half";
    if (w === "wide" || w === "open" || w === "full") return "wide";
    return "closed";
  }

  function sashWidthForWindowState(raw) {
    const k = normalizeWindowKeyForSash(raw);
    if (k === "cracked") return 56;
    if (k === "half") return 36;
    if (k === "wide") return 8;
    return 73;
  }

  function parseClockHour(clockHHMM) {
    const m = /^(\d{1,2}):(\d{2})$/.exec(String(clockHHMM || "").trim());
    if (!m) return null;
    const h = parseInt(m[1], 10);
    return (h >= 0 && h <= 23) ? h : null;
  }

  function syncOpticsAndLighting(eff, light, weather, isRain) {
    const svg = $("v05RoomSvg");
    const liveStage = $("v05RoomLiveStage");
    const optics = (roofState && roofState.optics) || {};

    // Effective light side (Ch. 110 #1)
    let lockLight = !!optics.lock_default_light;
    if (auditLightingPreview && auditLightingPreview.lockDefaultLight != null) {
      lockLight = !!auditLightingPreview.lockDefaultLight;
    }
    let effSide = lockLight ? "center" : String(optics.effective_light_side || optics.dock_side || "left").toLowerCase();
    if (auditLightingPreview && auditLightingPreview.dockSide) {
      effSide = lockLight ? "center" : String(auditLightingPreview.dockSide).toLowerCase();
    }
    if (effSide !== "left" && effSide !== "right") effSide = "center";
    currentEffectiveLightSide = effSide;

    if (svg) svg.setAttribute("data-light-side", effSide);
    if (liveStage) {
      if (optics.is_secondary_monitor) liveStage.setAttribute("data-v05-secondary-screen", "1");
      else liveStage.removeAttribute("data-v05-secondary-screen");
    }

    // Outdoor / indoor lighting & window sash state (Ch. 116 #1)
    let isNightOutdoor = false;
    let isIndoorLampOn = !!(light.lamp_on || light.mode === "night_lamp");
    let winRaw = weather.window_state || "closed";

    if (auditLightingPreview) {
      const outL = String(auditLightingPreview.outdoorLight || "").toLowerCase();
      if (outL === "night" || outL === "dusk" || outL === "dark") isNightOutdoor = true;
      else if (outL === "day" || outL === "clear" || outL === "daylight") isNightOutdoor = false;
      else isNightOutdoor = (light.mode === "night_lamp");

      if (auditLightingPreview.indoorLight != null) {
        const inL = auditLightingPreview.indoorLight;
        isIndoorLampOn = (inL === true || String(inL).toLowerCase() === "on" || String(inL) === "1");
      }
      if (auditLightingPreview.windowState) {
        winRaw = auditLightingPreview.windowState;
      }
    } else {
      const parsedHr = parseClockHour(light.clock_hhmm);
      const hr = parsedHr != null ? parsedHr : (new Date()).getHours();
      isNightOutdoor = (hr >= 19 || hr < 6);
      if (eff.isPreview) {
        isNightOutdoor = false;
      }
    }

    const sashW = sashWidthForWindowState(winRaw);
    currentClosedPaneSashW = sashW;
    const rightClip = $("v05ClosedPaneRight");
    if (rightClip) rightClip.setAttribute("width", String(sashW));
    const paneEdge = $("v05ClosedPaneEdge");
    if (paneEdge) {
      const edgeX = +(226 + sashW - 0.5).toFixed(1);
      paneEdge.setAttribute("x1", String(edgeX));
      paneEdge.setAttribute("x2", String(edgeX));
      paneEdge.style.display = (sashW < 73) ? "block" : "none";
    }

    // Window sash indicator line sync
    const sashLine = $("v05WindowSashGap");
    if (sashLine) {
      const normW = normalizeWindowKeyForSash(winRaw);
      const gapMap = { closed: "0", cracked: "3", half: "8", wide: "14" };
      const g = gapMap[normW] || "0";
      sashLine.setAttribute("stroke-width", g === "0" ? "1" : "2.5");
      sashLine.setAttribute("opacity", g === "0" ? "0.25" : "0.75");
    }

    // Double-pane glass reflection opacity strictly <= 0.20 (0.19 night + lamp ON, 0 otherwise)
    const reflAlpha = (isNightOutdoor && isIndoorLampOn) ? 0.19 : 0;
    currentReflectionAlpha = reflAlpha;

    const reflEl = $("v05NightGlassReflection");
    if (reflEl) {
      reflEl.style.opacity = String(reflAlpha);
    }

    const starsEl = $("v05NightWindowStars");
    if (starsEl) {
      starsEl.style.display = isNightOutdoor ? "block" : "none";
      starsEl.style.opacity = isNightOutdoor ? (reflAlpha > 0 ? "0.42" : "0.96") : "0";
    }
    // 夜间窗外星空开启时，浅色 / 樱花 / 海洋主题下东窗热区文字需要切到雾面浅墨，
    // 让窗玻璃上的两行字仍然读得清；属性由 CSS 统一接管，不在 JS 里硬编码颜色。
    if (liveStage) {
      liveStage.setAttribute("data-v05-night-sky", isNightOutdoor ? "1" : "0");
    }
    const skyRect = $("v05SeasonSkyRect");
    if (skyRect) {
      skyRect.setAttribute("opacity", isNightOutdoor ? "0.10" : "0.52");
    }

    // Sunbeam slant & lamp halo visibility
    const sunPoly = $("v05SunbeamPoly");
    const lampCircle = $("v05LampCircle");
    if (sunPoly) {
      const points = (effSide === "right")
        ? "395,86 535,86 485,260 305,260"
        : eff.def.beamPoints;
      sunPoly.setAttribute("points", points);
      sunPoly.setAttribute("fill", eff.def.beamFill);
      const showSun = auditLightingPreview
        ? (!isNightOutdoor && !isRain)
        : (eff.isPreview
            ? (eff.season !== "winter")
            : (!isNightOutdoor && (light.mode === "sunbeam_spot" || (!isRain && light.mode !== "night_lamp" && eff.season !== "winter"))));
      sunPoly.style.display = showSun ? "block" : "none";
    }
    const showLamp = auditLightingPreview
      ? isIndoorLampOn
      : !!(isIndoorLampOn || (eff.season === "winter" && isNightOutdoor));
    if (lampCircle) {
      lampCircle.style.display = showLamp ? "block" : "none";
      lampCircle.setAttribute("fill", eff.season === "winter" ? "var(--v05-winter-lamp-glow)" : "var(--v05-lamp-glow)");
    }
    const winterHalo = $("v05WinterLampHalo");
    if (winterHalo) {
      winterHalo.style.display = (eff.season === "winter" && showLamp) ? "block" : "none";
    }
  }

  function renderDeskOpenBook() {
    const cr = coReadingState || {};
    const totalPages = Math.max(1, Number(cr.total_pages || 1));
    const curPage = clampNumber(cr.current_page || 1, 1, totalPages);
    const p = totalPages <= 1 ? 0.5 : clampNumber((curPage - 1) / Math.max(1, totalPages - 1), 0, 1);
    const hL = +(1.5 + 9.5 * p).toFixed(2);
    const hR = +(1.5 + 9.5 * (1.0 - p)).toFixed(2);

    const leftPath = $("v05BookLeftStack");
    const rightPath = $("v05BookRightStack");
    const leftLines = $("v05BookLeftLines");
    const rightLines = $("v05BookRightLines");
    const spine = $("v05BookSpine");
    const tabsG = $("v05BookMarginTabs");

    if (leftPath) {
      const topL = +(233 - hL).toFixed(2);
      const ctrlL = +(231 - hL).toFixed(2);
      leftPath.setAttribute("d", "M 365,233 L 365," + topL + " Q 376," + ctrlL + " 388,232.5 L 388,233 Z");
    }
    if (rightPath) {
      const topR = +(233 - hR).toFixed(2);
      const ctrlR = +(231 - hR).toFixed(2);
      rightPath.setAttribute("d", "M 388,232.5 Q 400," + ctrlR + " 411," + topR + " L 411,233 L 388,233 Z");
    }
    if (spine) {
      const spineTop = +(232.5 - Math.min(hL, hR) * 0.35 - 1.5).toFixed(2);
      spine.setAttribute("y1", String(spineTop));
    }

    if (leftLines) {
      leftLines.innerHTML = "";
      const nL = Math.floor(hL / 2.6);
      for (let i = 1; i <= nL; i++) {
        const y = +(233 - (i * hL) / (nL + 1)).toFixed(2);
        leftLines.appendChild(svgEl("line", {
          x1: "366.5",
          y1: y,
          x2: "386.5",
          y2: y,
          stroke: "rgba(120,110,96,0.28)",
          "stroke-width": "0.5"
        }));
      }
    }
    if (rightLines) {
      rightLines.innerHTML = "";
      const nR = Math.floor(hR / 2.6);
      for (let i = 1; i <= nR; i++) {
        const y = +(233 - (i * hR) / (nR + 1)).toFixed(2);
        rightLines.appendChild(svgEl("line", {
          x1: "389.5",
          y1: y,
          x2: "409.5",
          y2: y,
          stroke: "rgba(120,110,96,0.28)",
          "stroke-width": "0.5"
        }));
      }
    }

    let leftTabCount = 0;
    let rightTabCount = 0;
    if (tabsG) {
      tabsG.innerHTML = "";
      const visNotes = Array.isArray(cr.visible_notes) ? cr.visible_notes.slice(0, 3) : [];
      visNotes.forEach((note, idx) => {
        const tp = Number((note && note.target_page) || 1);
        const rel = clampNumber(tp / Math.max(1, curPage), 0.15, 0.92);
        const y = +(233 - rel * Math.max(3, hL) - 1).toFixed(2);
        tabsG.appendChild(svgEl("rect", {
          x: "361.2",
          y: y,
          width: "4",
          height: "2",
          rx: "0.6",
          fill: MARGIN_TAB_COLORS[idx % MARGIN_TAB_COLORS.length]
        }));
        leftTabCount++;
      });

      const hiddenTotal = Math.max(0, Math.min(2, Number(cr.hidden_future_notes || 0)));
      for (let idx = 0; idx < hiddenTotal; idx++) {
        const y = +(233 - ((idx + 1) / (hiddenTotal + 1)) * Math.max(3, hR) - 1).toFixed(2);
        tabsG.appendChild(svgEl("rect", {
          x: "410.8",
          y: y,
          width: "4",
          height: "2",
          rx: "0.6",
          fill: MARGIN_TAB_COLORS[(idx + 1) % MARGIN_TAB_COLORS.length]
        }));
        rightTabCount++;
      }
    }
    currentBookStacks = { hL: hL, hR: hR, leftTabs: leftTabCount, rightTabs: rightTabCount };
  }

  function renderWaterRingAndDeskProps() {
    // 1. Folded sill note under paperweight (351..359, 219..229)
    const foldedIn = (auditLightingPreview && auditLightingPreview.sillPadFoldedIn != null)
      ? !!auditLightingPreview.sillPadFoldedIn
      : !!(padState && padState.folded_in);
    const pwEl = $("v05DeskPaperweightNote");
    if (pwEl) pwEl.style.display = foldedIn ? "block" : "none";

    const padLbl = $("v05SillPadLabel");
    if (padLbl) {
      padLbl.textContent = foldedIn ? "已折角压进镇纸下" : "双面便签 · 朝外本机";
    }
    const padCorner = $("v05SillPadCorner");
    if (padCorner) {
      padCorner.setAttribute("fill", foldedIn ? "var(--v05-coastal-blue)" : "var(--v05-lw-callout-bg)");
    }

    // 2. Coaster due-memo slip peeking from under desk cup
    const memos = (roofState && roofState.tin_box && Array.isArray(roofState.tin_box.memos)) ? roofState.tin_box.memos : [];
    const dueCount = memos.filter(m => m && m.is_due).length;
    const slipEl = $("v05CoasterMemoSlip");
    if (slipEl) slipEl.style.display = dueCount > 0 ? "block" : "none";

    const tinSub = $("v05TeaTinSub");
    if (tinSub) {
      if (dueCount > 0) tinSub.textContent = "有 " + dueCount + " 条到点提醒";
      else if (memos.length > 0) tinSub.textContent = "已存 " + memos.length + " 条短事";
      else tinSub.textContent = "拖入短事暂存";
    }

    // 3. 15-minute center-outward evaporating water ring
    const ringWrap = $("v05DeskWaterRing");
    const ringOuter = $("v05WaterRingOuter");
    const ringInner = $("v05WaterRingInnerSheen");
    let elapsedMin = Infinity;
    if (auditLightingPreview && auditLightingPreview.waterRingMinutes != null) {
      elapsedMin = Number(auditLightingPreview.waterRingMinutes);
    } else {
      const startedMs = Number((roofState && roofState.reunion_cup && roofState.reunion_cup.water_ring_started_at_ms) || 0);
      if (startedMs > 0) {
        elapsedMin = Math.max(0, (Date.now() - startedMs) / 60000);
      }
    }

    let stage = "none";
    if (Number.isFinite(elapsedMin) && elapsedMin >= 0 && elapsedMin < 15) {
      if (elapsedMin < 5) stage = "fresh";
      else if (elapsedMin < 10) stage = "crescent";
      else stage = "fading";
    }
    currentWaterRingStage = stage;

    if (ringWrap && ringOuter && ringInner) {
      if (stage === "none") {
        ringWrap.style.display = "none";
      } else {
        ringWrap.style.display = "block";
        if (stage === "fresh") {
          ringInner.setAttribute("opacity", "0.14");
          ringOuter.setAttribute("stroke-dasharray", "36 5 10 3");
          ringOuter.setAttribute("opacity", "0.52");
        } else if (stage === "crescent") {
          ringInner.setAttribute("opacity", "0");
          ringOuter.setAttribute("stroke-dasharray", "26 11 10 7");
          ringOuter.setAttribute("opacity", "0.42");
        } else {
          ringInner.setAttribute("opacity", "0");
          ringOuter.setAttribute("stroke-dasharray", "14 16 7 17");
          ringOuter.setAttribute("opacity", "0.24");
        }
      }
    }
  }

  function renderTrashHearthSeason(eff) {
    const isWinter = eff && eff.season === "winter";
    const trashIcon = $("v05TrashIcon");
    const hearthIcon = $("v05HearthIcon");
    const titleEl = $("v05TrashHearthTitle");
    const subEl = $("v05TrashHearthSub");
    const zoneEl = $("v05TrashHearthDropZone");
    if (trashIcon) trashIcon.style.display = isWinter ? "none" : "block";
    if (hearthIcon) hearthIcon.style.display = isWinter ? "block" : "none";
    if (titleEl) titleEl.textContent = isWinter ? "冬日壁炉" : "桌角废纸篓";
    if (subEl) subEl.textContent = isWinter ? "拖入废稿 · 暖灰无痕" : "拖入废稿 · 零字化灰";
    if (zoneEl) zoneEl.setAttribute("aria-label", isWinter ? "冬日壁炉" : "桌角废纸篓");
  }

  function renderBedsideClockVisual() {
    const ba = (roofState && roofState.bedtime_alarm) || {};
    const enabled = !!ba.enabled;
    const hhmm = String(ba.bedtime_hhmm || "01:00");
    const lbl = $("v05ClockLabel");
    if (lbl) {
      lbl.textContent = enabled ? ("熄灯 " + hhmm) : "熄灯钟·未设";
    }
    const m = /^(\d{1,2}):(\d{2})$/.exec(hhmm);
    const hr = m ? (parseInt(m[1], 10) % 12) : 1;
    const min = m ? parseInt(m[2], 10) : 0;
    const hAngle = (hr + min / 60) * 30;
    const mAngle = min * 6;
    const hHand = $("v05ClockHandH");
    const mHand = $("v05ClockHandM");
    if (hHand) {
      hHand.setAttribute("transform", "rotate(" + hAngle.toFixed(1) + " 339 41)");
      hHand.setAttribute("opacity", enabled ? "0.95" : "0.45");
    }
    if (mHand) {
      mHand.setAttribute("transform", "rotate(" + mAngle.toFixed(1) + " 339 41)");
      mHand.setAttribute("opacity", enabled ? "0.95" : "0.45");
    }
  }

  function syncBedtimeDimState(allowSideEffects) {
    const ba = (roofState && roofState.bedtime_alarm) || {};
    const today = todayLocalYMD();
    const overrideActive = !!(ba.tonight_override_bright && ba.override_date === today);
    let active = false;
    if (ba.enabled && !overrideActive) {
      const m = /^(\d{1,2}):(\d{2})$/.exec(String(ba.bedtime_hhmm || "01:00"));
      if (m) {
        const alarmMin = parseInt(m[1], 10) * 60 + parseInt(m[2], 10);
        const now = new Date();
        const nowMin = now.getHours() * 60 + now.getMinutes();
        const diff = (nowMin - alarmMin + 1440) % 1440;
        if (diff >= 0 && diff < 300) {
          active = true;
        }
      }
    }
    currentBedtimeDimActive = active;
    const liveStage = $("v05RoomLiveStage");
    if (liveStage) {
      if (active) liveStage.setAttribute("data-v05-bedtime-dim", "1");
      else liveStage.removeAttribute("data-v05-bedtime-dim");
    }

    // Quiet non-preachy bedtime caption
    let cap = $("v05BedtimeCaption");
    const indoor = $("v05IndoorStage");
    const popover = $("v05SpotPopover");
    if (active && indoor && !cap) {
      cap = document.createElement("div");
      cap.id = "v05BedtimeCaption";
      cap.className = "v05-bedtime-caption";
      cap.innerHTML =
        '<span>已按约定熄了顶灯，留了桌角小灯与温水（点拉绳可恢复全亮）</span>' +
        '<button type="button" class="v05-pill-btn" id="v05BedtimeRestoreBtn">拉绳恢复全亮</button>';
      if (popover && popover.parentNode === indoor) {
        indoor.insertBefore(cap, popover);
      } else {
        indoor.appendChild(cap);
      }
      bindClick("v05BedtimeRestoreBtn", () => handleCeilingPullCordClick());
    }
    if (cap) cap.hidden = !active;

    if (allowSideEffects && !bedtimeDwmSyncInFlight) {
      const dwmActive = !!ba.dwm_tint_active;
      const online = !!(stageSnap && stageSnap.online);
      const needsWater = active && online && ba.last_bedtime_water_date !== today;
      if (active !== dwmActive || needsWater) {
        bedtimeDwmSyncInFlight = true;
        const payload = { action: "sync_bedtime_dwm", active: active };
        if (needsWater) payload.mark_water_date = today;
        jpost("/api/v05/window-roof", payload).then(res => {
          if (res && res.ok && res.bedtime_alarm) {
            roofState.bedtime_alarm = res.bedtime_alarm;
          }
          if (needsWater) {
            jpost("/api/v07/somatic-comfort", {
              op: "offer",
              slot: "drink",
              kind: "warm_water",
              position: "desk_side"
            }).catch(() => {});
          }
        }).catch(() => {}).finally(() => {
          bedtimeDwmSyncInFlight = false;
        });
      }
    }
  }

  function renderBrassRadioVisual(radioSt) {
    const st = radioSt || (window.NyairoAmbientSoundscape && window.NyairoAmbientSoundscape.getRadioState
      ? window.NyairoAmbientSoundscape.getRadioState()
      : { freqMHz: 89.6, stationLabel: "窗檐雨丝声", magicEyeLock: 1, isBuoy: false });
    const freq = clampNumber(st.freqMHz != null ? st.freqMHz : 89.6, 88.0, 108.0);
    const ratio = (freq - 88.0) / 20.0;
    const angle = -135 + ratio * 270;
    const needleX = +(523 + ratio * 80).toFixed(1);
    const lock = clampNumber(st.magicEyeLock != null ? st.magicEyeLock : 0, 0, 1);
    const barW = +(2.5 + 10.1 * lock).toFixed(2);
    const barColor = st.isBuoy ? "#68a8f5" : (lock >= 0.7 ? "#e8c488" : "#c8a678");
    const barOp = +(0.35 + 0.65 * lock).toFixed(2);

    const ptr = $("v05RadioKnobPointer");
    if (ptr) ptr.setAttribute("transform", "rotate(" + angle.toFixed(1) + " 634 45)");
    const knob = $("v05RadioBrassKnob");
    if (knob) knob.setAttribute("aria-valuenow", freq.toFixed(1));
    const needle = $("v05RadioNeedle");
    if (needle) {
      needle.setAttribute("x1", String(needleX));
      needle.setAttribute("x2", String(needleX));
    }
    const leftBar = $("v05MagicEyeLeft");
    const rightBar = $("v05MagicEyeRight");
    if (leftBar) {
      leftBar.setAttribute("width", String(barW));
      leftBar.setAttribute("fill", barColor);
      leftBar.setAttribute("opacity", String(barOp));
    }
    if (rightBar) {
      rightBar.setAttribute("x", String(+(604 - barW).toFixed(2)));
      rightBar.setAttribute("width", String(barW));
      rightBar.setAttribute("fill", barColor);
      rightBar.setAttribute("opacity", String(barOp));
    }
    const freqTxt = $("v05RadioFreqText");
    if (freqTxt) {
      freqTxt.textContent = freq.toFixed(1) + " MHz · " + truncateStr(st.stationLabel || "波段微噪", 8);
    }
  }

  function setRadioFrequencyUI(mhz, opts) {
    const clean = Math.round(clampNumber(mhz, 88.0, 108.0) * 10) / 10;
    let st = null;
    if (window.NyairoAmbientSoundscape && typeof window.NyairoAmbientSoundscape.tuneRadioFrequency === "function") {
      st = window.NyairoAmbientSoundscape.tuneRadioFrequency(clean, opts);
    }
    renderBrassRadioVisual(st || { freqMHz: clean, stationLabel: "调频中", magicEyeLock: 0.5, isBuoy: false });
    return st;
  }

  function flashMicroGlint() {
    const targets = [$("v05CupRimGlint"), $("v05DeskBrassGlint")];
    targets.forEach(el => {
      if (!el) return;
      el.classList.remove("v05-glint-flash");
      void el.getBoundingClientRect();
      el.classList.add("v05-glint-flash");
      setTimeout(() => {
        if (el) el.classList.remove("v05-glint-flash");
      }, 220);
    });
  }

  function triggerPassingWindowBeam() {
    const beam = $("v05PassingWindowBeam");
    if (!beam) return false;
    if (passingBeamEndTimer) { clearTimeout(passingBeamEndTimer); passingBeamEndTimer = 0; }
    if (passingBeamGlintTimer) { clearTimeout(passingBeamGlintTimer); passingBeamGlintTimer = 0; }

    const finishBeam = () => {
      if (passingBeamEndTimer) { clearTimeout(passingBeamEndTimer); passingBeamEndTimer = 0; }
      beam.classList.remove("v05-beam-active");
      beam.style.display = "none";
    };

    const reduced = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) {
      flashMicroGlint();
      finishBeam();
      return true;
    }

    beam.classList.remove("v05-beam-active");
    beam.style.display = "block";
    void beam.getBoundingClientRect();
    beam.addEventListener("animationend", finishBeam, { once: true });
    beam.classList.add("v05-beam-active");

    passingBeamGlintTimer = setTimeout(() => {
      passingBeamGlintTimer = 0;
      flashMicroGlint();
    }, 1650);

    passingBeamEndTimer = setTimeout(finishBeam, 3300);
    return true;
  }

  function computeReunionCupOffering() {
    if (!stageSnap || !stageSnap.online) return null;
    const rc = (roofState && roofState.reunion_cup) || {};
    const lastSig = String(rc.last_sipped_sig || "");

    const smData = (somaticState && somaticState.data) || somaticState || {};
    const drink = (smData.care && smData.care.drink) || smData.drink || null;
    if (drink && String(drink.state || "").toLowerCase() === "available") {
      const kind = String(drink.kind || drink.label_cn || drink.label || "hot_tea");
      const stamp = String(drink.offered_at || drink.updated_at || drink.created_at || "1");
      const sig = "drink:" + kind + ":" + stamp;
      if (sig !== lastSig) {
        return {
          type: "drink",
          sig: sig,
          label: drink.label_cn || (kind === "warm_water" ? "顺手温水" : "顺手留茶")
        };
      }
    }

    const stData = (stanceState && stanceState.data) || stanceState || {};
    const dishes = Array.isArray(stData.dishes) ? stData.dishes : (Array.isArray(stData.table_dishes) ? stData.table_dishes : []);
    for (let i = 0; i < dishes.length; i++) {
      const d = dishes[i];
      const rem = Number(d && (d.portions_remaining != null ? d.portions_remaining : d.portions));
      if (d && rem > 0) {
        const did = String(d.dish_id || d.id || d.title || "dish");
        const sig = "dish:" + did + ":" + rem;
        if (sig !== lastSig) {
          return {
            type: "dish",
            dishId: did,
            sig: sig,
            label: truncateStr(d.title || d.label || "桌面茶点", 6)
          };
        }
      }
    }
    return null;
  }

  function renderSillReunionCup() {
    const cupEl = $("v05SillReunionCup");
    if (!cupEl) return;
    const offering = computeReunionCupOffering();
    if (!offering) {
      cupEl.style.display = "none";
      return;
    }
    cupEl.style.display = "block";
    const lbl = $("v05SillCupLabel");
    if (lbl) lbl.textContent = offering.label + " · 趁热";
  }

  async function handleSillReunionCupClick() {
    const offering = computeReunionCupOffering();
    if (!offering) {
      renderSillReunionCup();
      return;
    }
    if (window.NyairoAmbientSoundscape) window.NyairoAmbientSoundscape.playCupSet();
    flashMicroGlint();

    try {
      const r = await jpost("/api/v05/window-roof", { action: "sip_sill_cup", drink_sig: offering.sig });
      if (r && r.ok && r.reunion_cup) {
        roofState.reunion_cup = r.reunion_cup;
      } else {
        roofState.reunion_cup = {
          last_sipped_sig: offering.sig,
          last_reunion_cup_at_ms: Date.now(),
          water_ring_started_at_ms: Date.now()
        };
      }
    } catch (e) {
      roofState.reunion_cup = {
        last_sipped_sig: offering.sig,
        last_reunion_cup_at_ms: Date.now(),
        water_ring_started_at_ms: Date.now()
      };
    }

    if (offering.type === "dish" && offering.dishId) {
      jpost("/api/v07/stance-containment", { op: "eat_snack", dish_id: offering.dishId }).catch(() => {});
    } else if (stageSnap && stageSnap.online) {
      jpost("/api/v08/living-traces", {
        action: "leave_partner_trace",
        object_id: "desk_cup",
        gesture_cn: "端起窗沿留着的温茶喝了一口",
        state_sticker_cn: "杯底留下一圈浅浅水痕",
        fade_mode: "timed",
        ttl_minutes: 15
      }).catch(() => {});
    }

    renderSillReunionCup();
    renderWaterRingAndDeskProps();
    emitRoomPresenceEcho(offering.type === "dish" ? "meal_treat" : "reunion_cup", { treat: offering.label });
    toast("端起窗沿这杯温热喝了一口，桌角留下一圈浅浅水痕", "ok");
  }

  function triggerDisposalAnimation(isWinter) {
    const prop = $("v05DisposalAnimProp");
    const shape = $("v05DisposalShape");
    if (!prop || !shape) return;
    if (disposalAnimTimer) { clearTimeout(disposalAnimTimer); disposalAnimTimer = 0; }
    prop.classList.remove("v05-crumple-anim", "v05-ember-anim");
    const reduced = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) {
      prop.style.display = "none";
      return;
    }
    shape.setAttribute("fill", isWinter ? "#d4846a" : "#f3e7d3");
    shape.setAttribute("stroke", isWinter ? "#f3e7d3" : "#c8a678");
    prop.style.display = "block";
    void prop.getBoundingClientRect();
    prop.classList.add(isWinter ? "v05-ember-anim" : "v05-crumple-anim");
    disposalAnimTimer = setTimeout(() => {
      disposalAnimTimer = 0;
      prop.classList.remove("v05-crumple-anim", "v05-ember-anim");
      prop.style.display = "none";
    }, 680);
  }

  async function handleCeilingPullCordClick() {
    const cord = $("v05CeilingPullCord");
    if (cord) {
      cord.classList.remove("v05-pull-cord-tug");
      void cord.getBoundingClientRect();
      cord.classList.add("v05-pull-cord-tug");
      setTimeout(() => { if (cord) cord.classList.remove("v05-pull-cord-tug"); }, 240);
    }
    const ba = (roofState && roofState.bedtime_alarm) || {};
    const today = todayLocalYMD();
    const currentlyOverridden = !!(ba.tonight_override_bright && ba.override_date === today);
    const nextOverride = !currentlyOverridden;
    try {
      const r = await jpost("/api/v05/window-roof", {
        action: "toggle_ceiling_cord",
        override_bright: nextOverride
      });
      if (r && r.ok && r.bedtime_alarm) {
        roofState.bedtime_alarm = r.bedtime_alarm;
      } else {
        roofState.bedtime_alarm = Object.assign({}, ba, {
          tonight_override_bright: nextOverride,
          override_date: nextOverride ? today : ""
        });
      }
    } catch (e) {
      roofState.bedtime_alarm = Object.assign({}, ba, {
        tonight_override_bright: nextOverride,
        override_date: nextOverride ? today : ""
      });
    }
    syncBedtimeDimState(false);
    emitRoomPresenceEcho("lamp_toggle", { bright: nextOverride });
    toast(nextOverride ? "拉亮了屋顶灯，今晚先保持全亮" : "拉回柔和顶灯节律", "ok");
  }

  function ensureRoofDrawerHost(id) {
    const indoor = $("v05IndoorStage");
    const pop = $("v05SpotPopover");
    if (!indoor) return null;
    let el = $(id);
    if (!el) {
      el = document.createElement("div");
      el.id = id;
      el.className = "v05-roof-drawer";
      el.hidden = true;
      if (pop && pop.parentNode === indoor) {
        indoor.insertBefore(el, pop);
      } else {
        indoor.appendChild(el);
      }
    }
    return el;
  }

  function closeAllRoofDrawers() {
    activeRoofDrawer = "";
    ["v05SillPadDrawer", "v05BedtimeClockDrawer", "v05TinBoxDrawer"].forEach(id => {
      const el = $(id);
      if (el) el.hidden = true;
    });
  }

  function toggleRoofDrawer(kind) {
    const next = (activeRoofDrawer === kind) ? "" : kind;
    closeAllRoofDrawers();
    activeRoofDrawer = next;
    if (next === "pad") renderSillPadDrawer();
    else if (next === "clock") renderBedtimeClockDrawer();
    else if (next === "tin") renderTinBoxDrawer();
  }

  function renderSillPadDrawer() {
    const box = ensureRoofDrawerHost("v05SillPadDrawer");
    if (!box) return;
    box.hidden = (activeRoofDrawer !== "pad");
    if (box.hidden) return;

    const folded = !!(padState && padState.folded_in);
    const txt = String((padState && padState.outer_text) || "");

    if (!folded) {
      box.innerHTML =
        '<div class="v05-roof-drawer-head">' +
          '<span class="v05-roof-drawer-title">窗沿双面折角便签</span>' +
          '<span class="v05-roof-drawer-badge">朝外平铺 · 仅存本机 window_pad.json（零上传）</span>' +
        '</div>' +
        '<textarea id="v05SillPadTextarea" class="v05-sill-textarea" maxlength="500" placeholder="随手记点只留在本机的草稿；想给 TA 看时再点下方折角推入镇纸下（80 字内）…">' + safeEsc(txt) + '</textarea>' +
        '<div class="v05-pop-actions">' +
          '<button type="button" class="v05-pill-btn" id="v05PadSaveLocalBtn">保存本机草稿</button>' +
          '<button type="button" class="v05-pill-btn primary" id="v05PadFoldInBtn">折角推入书桌镇纸下</button>' +
          '<button type="button" class="v05-pill-btn" id="v05PadCloseBtn">收起</button>' +
        '</div>' +
        '<div id="v05SillPadMsg" style="font-size:11.5px;color:var(--muted)"></div>';

      const ta = $("v05SillPadTextarea");
      const msgEl = $("v05SillPadMsg");
      const saveDraft = async silent => {
        const val = ta ? ta.value : "";
        try {
          const r = await jpost("/api/v05/window-roof/pad", { action: "save_outer_draft", text: val });
          if (r && r.ok && r.pad) padState = r.pad;
          else padState.outer_text = val;
          if (!silent && msgEl) msgEl.textContent = "已仅保存在本机 window_pad.json，零上传。";
        } catch (e) {
          if (!silent && msgEl) msgEl.textContent = "保存失败：" + ((e && e.payload && e.payload.reason) || e.message || e);
        }
      };
      if (ta) ta.addEventListener("blur", () => saveDraft(true));
      bindClick("v05PadSaveLocalBtn", () => saveDraft(false));
      bindClick("v05PadFoldInBtn", async () => {
        const val = (ta ? ta.value : "").trim();
        if (!val) {
          if (msgEl) msgEl.textContent = "先写一句想留在镇纸下的话吧。";
          return;
        }
        if (Array.from(val).length > 80) {
          if (msgEl) msgEl.textContent = "折进镇纸下的留话请精简在 80 字以内；长草稿可继续朝外平铺保存在本机";
          return;
        }
        try {
          const r = await jpost("/api/v05/window-roof/pad", { action: "fold_into_room", text: val });
          if (r && r.ok && r.pad) {
            padState = r.pad;
            renderWaterRingAndDeskProps();
            renderSillPadDrawer();
            emitRoomPresenceEcho("sill_note", { note: val });
            toast("已把便签折角压进书桌镇纸底下", "ok");
          }
        } catch (e) {
          const detail = (e && e.payload && (e.payload.detail || e.payload.message || e.payload.reason)) || e.message || "折入失败";
          if (msgEl) msgEl.textContent = detail;
        }
      });
      bindClick("v05PadCloseBtn", closeAllRoofDrawers);
    } else {
      box.innerHTML =
        '<div class="v05-roof-drawer-head">' +
          '<span class="v05-roof-drawer-title">窗沿双面折角便签</span>' +
          '<span class="v05-roof-drawer-badge">已折角压在书桌镇纸下 · 等 TA 回桌看见</span>' +
        '</div>' +
        '<div class="v05-context-pill">' + safeEsc(txt || "（已折进书桌镇纸底下）") + '</div>' +
        '<div class="v05-pop-actions">' +
          '<button type="button" class="v05-pill-btn primary" id="v05PadRetractBtn">从镇纸下原样抽回</button>' +
          '<button type="button" class="v05-pill-btn" id="v05PadCloseBtn">收起</button>' +
        '</div>';
      bindClick("v05PadRetractBtn", async () => {
        try {
          const r = await jpost("/api/v05/window-roof/pad", { action: "retract_from_room" });
          if (r && r.ok && r.pad) padState = r.pad;
          else padState.folded_in = false;
          renderWaterRingAndDeskProps();
          renderSillPadDrawer();
          toast("已从镇纸下原样抽回，原文完好保留在本机", "ok");
        } catch (e) {
          toast("抽回未完成：" + (e.message || e));
        }
      });
      bindClick("v05PadCloseBtn", closeAllRoofDrawers);
    }
  }

  function renderBedtimeClockDrawer() {
    const box = ensureRoofDrawerHost("v05BedtimeClockDrawer");
    if (!box) return;
    box.hidden = (activeRoofDrawer !== "clock");
    if (box.hidden) return;

    const ba = (roofState && roofState.bedtime_alarm) || {};
    const curTime = String(ba.bedtime_hhmm || "01:00");
    const enabled = !!ba.enabled;
    const presets = ["23:30", "00:00", "00:30", "01:00", "01:30"];

    box.innerHTML =
      '<div class="v05-roof-drawer-head">' +
        '<span class="v05-roof-drawer-title">床头手拧熄灯小闹钟</span>' +
        '<span class="v05-roof-drawer-badge">' + (enabled ? ("已约定 " + safeEsc(curTime) + " 柔暗顶灯") : "默认关闭 · 按需开启") + '</span>' +
      '</div>' +
      '<div class="v05-pop-actions">' +
        '<button type="button" class="v05-pill-btn ' + (!enabled ? "active" : "") + '" id="v05AlarmOffBtn">关闭</button>' +
        presets.map(t =>
          '<button type="button" class="v05-pill-btn ' + (enabled && curTime === t ? "active" : "") + '" data-v05-alarm-preset="' + t + '">' + t + '</button>'
        ).join("") +
        '<input type="time" id="v05BedtimeTimeInp" class="v05-roof-time-input" value="' + safeEsc(curTime) + '">' +
        '<button type="button" class="v05-pill-btn primary" id="v05AlarmSaveBtn">应用</button>' +
        '<button type="button" class="v05-pill-btn" id="v05AlarmCloseBtn">收起</button>' +
      '</div>';

    const saveAlarm = async (nextEnabled, nextTime) => {
      try {
        const r = await jpost("/api/v05/window-roof", {
          action: "set_bedtime_alarm",
          enabled: !!nextEnabled,
          bedtime_hhmm: nextTime || curTime
        });
        if (r && r.ok && r.bedtime_alarm) roofState.bedtime_alarm = r.bedtime_alarm;
        else roofState.bedtime_alarm = Object.assign({}, ba, { enabled: !!nextEnabled, bedtime_hhmm: nextTime || curTime, tonight_override_bright: false });
      } catch (e) {
        roofState.bedtime_alarm = Object.assign({}, ba, { enabled: !!nextEnabled, bedtime_hhmm: nextTime || curTime, tonight_override_bright: false });
      }
      renderBedsideClockVisual();
      syncBedtimeDimState(true);
      renderBedtimeClockDrawer();
      toast(nextEnabled ? ("已拧好床头熄灯钟：" + (nextTime || curTime)) : "已关闭床头熄灯钟", "ok");
    };

    bindClick("v05AlarmOffBtn", () => saveAlarm(false, curTime));
    box.querySelectorAll("[data-v05-alarm-preset]").forEach(btn => {
      btn.addEventListener("click", () => saveAlarm(true, btn.getAttribute("data-v05-alarm-preset")));
    });
    bindClick("v05AlarmSaveBtn", () => {
      const v = ($("v05BedtimeTimeInp") && $("v05BedtimeTimeInp").value) || curTime;
      saveAlarm(true, v);
    });
    bindClick("v05AlarmCloseBtn", closeAllRoofDrawers);
  }

  function renderTinBoxDrawer() {
    const box = ensureRoofDrawerHost("v05TinBoxDrawer");
    if (!box) return;
    box.hidden = (activeRoofDrawer !== "tin");
    if (box.hidden) return;

    const memos = (roofState && roofState.tin_box && Array.isArray(roofState.tin_box.memos)) ? roofState.tin_box.memos : [];
    const rows = memos.length
      ? memos.map(m =>
          '<div class="v05-pop-row">' +
            '<span>' + safeEsc(m.text || "") + (m.due_hhmm ? (' <small style="color:var(--v05-coastal-blue)">(' + safeEsc(m.due_hhmm) + (m.is_due ? " · 已到点" : "") + ')</small>') : '') + '</span>' +
            '<button type="button" class="v05-pill-btn" data-v05-tin-dismiss="' + safeEsc(m.memo_id || "") + '">收好</button>' +
          '</div>'
        ).join("")
      : '<div style="font-size:12px;color:var(--muted)">铁皮盒里眼下空着，可以把待办短句直接拖进铁皮盒（如“周五四点拿干洗大衣”）。</div>';

    box.innerHTML =
      '<div class="v05-roof-drawer-head">' +
        '<span class="v05-roof-drawer-title">茶几铁皮盒 · 暂存短事备忘</span>' +
        '<button type="button" class="v05-pill-btn" id="v05TinCloseBtn">收起</button>' +
      '</div>' +
      '<div class="v05-pop-meta-list">' + rows + '</div>' +
      '<div class="v05-inline-form">' +
        '<input type="text" id="v05TinQuickInp" maxlength="160" placeholder="随手放进一条短事（可带时间，如 16:30 取快递）…">' +
        '<button type="button" class="v05-pill-btn primary" id="v05TinQuickAddBtn">放进铁皮盒</button>' +
      '</div>';

    box.querySelectorAll("[data-v05-tin-dismiss]").forEach(btn => {
      btn.addEventListener("click", async () => {
        const mid = btn.getAttribute("data-v05-tin-dismiss") || "";
        if (!mid) return;
        try {
          const r = await jpost("/api/v05/window-roof", { action: "dismiss_tin_memo", memo_id: mid });
          if (r && r.ok && r.tin_box) roofState.tin_box = r.tin_box;
        } catch (e) {}
        renderWaterRingAndDeskProps();
        renderTinBoxDrawer();
      });
    });
    bindClick("v05TinQuickAddBtn", async () => {
      const inp = $("v05TinQuickInp");
      const txt = inp ? inp.value.trim() : "";
      if (!txt) return;
      try {
        const r = await jpost("/api/v05/window-roof", { action: "store_tin_memo", text: txt });
        if (r && r.ok && r.tin_box) roofState.tin_box = r.tin_box;
        if (inp) inp.value = "";
        renderWaterRingAndDeskProps();
        renderTinBoxDrawer();
        toast("已放进茶几铁皮盒", "ok");
      } catch (e) {
        toast("放入铁皮盒失败：" + (e.message || e));
      }
    });
    bindClick("v05TinCloseBtn", closeAllRoofDrawers);
  }

  function resolveActiveMicroZone() {
    if (auditPeepZone && PEEP_VIEWBOX_MAP[auditPeepZone]) return auditPeepZone;
    const st = (stageSnap && stageSnap.stage) || {};
    const loc = st.location || {};
    const pose = String(loc.pose || "").toLowerCase();
    const label = String(loc.place_label || "").toLowerCase();
    if (pose === "lying") return "bed";
    if (label.indexOf("餐") >= 0 || label.indexOf("厨") >= 0 || label.indexOf("kitchen") >= 0) return "kitchen";
    if (label.indexOf("衣") >= 0 || label.indexOf("wardrobe") >= 0) return "wardrobe";
    if (label.indexOf("玄关") >= 0 || label.indexOf("门") >= 0 || label.indexOf("entrance") >= 0) return "entrance";
    if (selectedSpot && PEEP_VIEWBOX_MAP[selectedSpot]) return selectedSpot;
    return "desk";
  }

  function animateSvgViewBox(svg, targetArr, durationMs) {
    if (!svg || !Array.isArray(targetArr) || targetArr.length !== 4) return;
    if (viewBoxAnimRaf) {
      cancelAnimationFrame(viewBoxAnimRaf);
      viewBoxAnimRaf = 0;
    }
    const reduced = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced || !durationMs || durationMs <= 0) {
      currentViewBox = targetArr.slice();
      svg.setAttribute("viewBox", currentViewBox.join(" "));
      return;
    }
    const startBox = currentViewBox.slice();
    const t0 = performance.now();
    const step = now => {
      const rawT = clampNumber((now - t0) / durationMs, 0, 1);
      const ease = 1 - Math.pow(1 - rawT, 3);
      currentViewBox = [
        +(startBox[0] + (targetArr[0] - startBox[0]) * ease).toFixed(2),
        +(startBox[1] + (targetArr[1] - startBox[1]) * ease).toFixed(2),
        +(startBox[2] + (targetArr[2] - startBox[2]) * ease).toFixed(2),
        +(startBox[3] + (targetArr[3] - startBox[3]) * ease).toFixed(2)
      ];
      if (rawT >= 1) {
        currentViewBox = targetArr.slice();
        svg.setAttribute("viewBox", currentViewBox.join(" "));
        viewBoxAnimRaf = 0;
        return;
      }
      svg.setAttribute("viewBox", currentViewBox.join(" "));
      viewBoxAnimRaf = requestAnimationFrame(step);
    };
    viewBoxAnimRaf = requestAnimationFrame(step);
  }

  function ensurePeepToggleButton() {
    if ($("btnV05PeepTalkToggle")) return $("btnV05PeepTalkToggle");
    const bar = document.querySelector("#v05HomeStageTopbar .v05-topbar-actions");
    if (!bar) return null;
    const btn = document.createElement("button");
    btn.id = "btnV05PeepTalkToggle";
    btn.type = "button";
    btn.className = "v05-pill-btn";
    btn.textContent = "展开对话屏风";
    btn.addEventListener("click", () => {
      const open = document.body.classList.toggle("v05-peep-talk-open");
      btn.textContent = open ? "收起对话屏风" : "展开对话屏风";
      btn.classList.toggle("active", open);
    });
    bar.insertBefore(btn, bar.firstChild);
    return btn;
  }

  function syncPeepWindowLayout(instant) {
    ensurePeepToggleButton();
    const svg = $("v05RoomSvg");
    const isNarrow = window.innerWidth <= 680;
    const crossed = (isNarrow !== wasPeepNarrow);
    wasPeepNarrow = isNarrow;

    document.body.classList.toggle("v05-peep-window", isNarrow);
    if (!isNarrow) {
      document.body.classList.remove("v05-peep-talk-open");
      const tBtn = $("btnV05PeepTalkToggle");
      if (tBtn) {
        tBtn.textContent = "展开对话屏风";
        tBtn.classList.remove("active");
      }
    }
    if (!svg) return;
    const targetBox = isNarrow ? (PEEP_VIEWBOX_MAP[resolveActiveMicroZone()] || PEEP_VIEWBOX_MAP.desk) : FULL_VIEWBOX;
    const dur = instant ? 0 : (crossed ? 280 : 280);
    animateSvgViewBox(svg, targetBox, dur);
  }

  function clearDragVisuals() {
    dragDepth = 0;
    activeDropTarget = "";
    const indoor = $("v05IndoorStage");
    if (indoor) indoor.removeAttribute("data-v05-dragging");
    document.querySelectorAll("#v05RoomSvg .v05-drop-hover").forEach(el => el.classList.remove("v05-drop-hover"));
  }

  function resolveDropTargetFromEvent(e) {
    if (!e || !e.target) return "";
    if (e.target.closest) {
      if (e.target.closest("#v05TeaTinDropZone")) return "tin";
      if (e.target.closest("#v05TrashHearthDropZone")) return "trash";
      if (e.target.closest('.v05-hotspot[data-spot="desk"]')) return "desk";
    }
    const svg = $("v05RoomSvg");
    if (svg && typeof e.clientX === "number" && typeof e.clientY === "number") {
      const rect = svg.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        const vb = currentViewBox;
        const sx = vb[0] + ((e.clientX - rect.left) / rect.width) * vb[2];
        const sy = vb[1] + ((e.clientY - rect.top) / rect.height) * vb[3];
        if (sx >= 188 && sx <= 456 && sy >= 138 && sy <= 256) return "desk";
        if (sx >= 188 && sx <= 304 && sy >= 268 && sy <= 324) return "tin";
        if (sx >= 314 && sx <= 456 && sy >= 268 && sy <= 324) return "trash";
      }
    }
    return "";
  }

  function highlightActiveDropTarget(targetName) {
    if (targetName === activeDropTarget) return;
    activeDropTarget = targetName;
    document.querySelectorAll("#v05RoomSvg .v05-drop-hover").forEach(el => el.classList.remove("v05-drop-hover"));
    if (targetName === "desk") {
      const el = document.querySelector('#v05RoomSvg .v05-hotspot[data-spot="desk"]');
      if (el) el.classList.add("v05-drop-hover");
    } else if (targetName === "tin") {
      const el = $("v05TeaTinDropZone");
      if (el) el.classList.add("v05-drop-hover");
    } else if (targetName === "trash") {
      const el = $("v05TrashHearthDropZone");
      if (el) el.classList.add("v05-drop-hover");
    }
  }

  async function handleFurnitureDrop(targetName, dt) {
    if (!targetName || !dt) return;

    if (targetName === "trash") {
      // Zero-text privacy rule: verify payload exists, immediately overwrite raw local var, NEVER store/send text!
      let raw = "";
      try { raw = String(dt.getData("text/plain") || ""); } catch (_e) { raw = ""; }
      const hasFiles = !!(dt.files && dt.files.length > 0);
      const hasPayload = Boolean(raw.trim() || hasFiles);
      raw = "";
      if (!hasPayload) {
        toast("拽一段想丢弃的草稿文字过来即可");
        return;
      }
      const eff = getEffectiveSeasonState();
      const isWinter = eff.season === "winter";
      if (window.NyairoAmbientSoundscape && typeof window.NyairoAmbientSoundscape.playPaperCrumple === "function") {
        window.NyairoAmbientSoundscape.playPaperCrumple();
      }
      triggerDisposalAnimation(isWinter);
      const disposalKind = isWinter ? "winter_hearth" : "wastebasket";
      try {
        await jpost("/api/v05/home-craft", {
          action: "signal_crumpled_draft",
          disposal_kind: disposalKind
        });
      } catch (_e) {}
      toast(isWinter ? "废稿已丢进冬日壁炉化灰，原文零留存" : "废纸团已丢进桌角废纸篓，原文零留存", "ok");
      return;
    }

    let droppedText = "";
    try { droppedText = String(dt.getData("text/plain") || "").trim(); } catch (_e) { droppedText = ""; }
    if (!droppedText && dt.files && dt.files.length > 0) {
      droppedText = Array.from(dt.files).slice(0, 3).map(f => {
        const kb = Math.max(1, Math.round((f.size || 0) / 1024));
        return (f.name || "文件") + " (" + kb + "KB)";
      }).join("、");
    }
    if (!droppedText) return;

    if (targetName === "desk") {
      const wbBtn = document.querySelector('#v05ModeSeg [data-mode="workbench"]');
      if (wbBtn && !wbBtn.classList.contains("active")) {
        wbBtn.click();
      } else {
        jpost("/api/v05-stage/workbench-mode", { action: "enter" }).catch(() => {});
      }
      if (document.body.classList.contains("v05-peep-window")) {
        document.body.classList.add("v05-peep-talk-open");
        const tBtn = $("btnV05PeepTalkToggle");
        if (tBtn) {
          tBtn.textContent = "收起对话屏风";
          tBtn.classList.add("active");
        }
      }
      const inp = $("v05TalkInput");
      if (inp) {
        const cur = inp.value.trim();
        inp.value = cur ? (cur + " " + droppedText) : droppedText;
        inp.focus();
      }
      toast("已摊开到书桌工作台输入框（未自动发送）", "ok");
      return;
    }

    if (targetName === "tin") {
      const trimmed = Array.from(droppedText).slice(0, 160).join("");
      try {
        const r = await jpost("/api/v05/window-roof", { action: "store_tin_memo", text: trimmed });
        if (r && r.ok && r.tin_box) roofState.tin_box = r.tin_box;
        renderWaterRingAndDeskProps();
        if (activeRoofDrawer === "tin") renderTinBoxDrawer();
        toast("已收进茶几铁皮盒，到点会在杯垫下露出折角", "ok");
      } catch (e) {
        toast("放入铁皮盒未完成：" + (e.message || e));
      }
    }
  }

  function bindRoofSvgInteractions() {
    if (roofInteractionsBound) return;
    roofInteractionsBound = true;

    const pullEl = $("v05CeilingPullCord");
    if (pullEl) {
      pullEl.addEventListener("click", e => { e.stopPropagation(); handleCeilingPullCordClick(); });
      pullEl.addEventListener("keydown", e => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); handleCeilingPullCordClick(); }
      });
    }

    const clockEl = $("v05BedsideAlarmClock");
    if (clockEl) {
      clockEl.addEventListener("click", e => { e.stopPropagation(); toggleRoofDrawer("clock"); });
      clockEl.addEventListener("keydown", e => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); toggleRoofDrawer("clock"); }
      });
    }

    const tinEl = $("v05TeaTinDropZone");
    if (tinEl) {
      tinEl.addEventListener("click", e => { e.stopPropagation(); toggleRoofDrawer("tin"); });
      tinEl.addEventListener("keydown", e => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); toggleRoofDrawer("tin"); }
      });
    }

    const padEl = $("v05WindowSillPad");
    if (padEl) {
      padEl.addEventListener("click", e => { e.stopPropagation(); toggleRoofDrawer("pad"); });
      padEl.addEventListener("keydown", e => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); toggleRoofDrawer("pad"); }
      });
    }

    const sillCupEl = $("v05SillReunionCup");
    if (sillCupEl) {
      sillCupEl.addEventListener("click", e => { e.stopPropagation(); handleSillReunionCupClick(); });
      sillCupEl.addEventListener("keydown", e => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); handleSillReunionCupClick(); }
      });
    }

    const trashEl = $("v05TrashHearthDropZone");
    if (trashEl) {
      trashEl.addEventListener("click", e => {
        e.stopPropagation();
        const isWinter = getEffectiveSeasonState().season === "winter";
        toast(isWinter ? "把不想留存的草稿文字直接拖进冬日壁炉即可零字化灰" : "把不想留存的草稿文字直接拖进桌角废纸篓即可零字揉掉");
      });
    }

    // Ch. 116 #3 Brass Radio Rotary Knob: real pointer drag + mouse wheel + scale click + dblclick cycle
    const radioEl = $("v05WallBrassRadio");
    const knobEl = $("v05RadioBrassKnob");
    const scaleWin = $("v05RadioScaleWin");
    if (knobEl) {
      let draggingKnob = false;
      let startX = 0;
      let startY = 0;
      let startFreq = 89.6;

      knobEl.addEventListener("pointerdown", e => {
        e.stopPropagation();
        e.preventDefault();
        draggingKnob = true;
        startX = e.clientX;
        startY = e.clientY;
        const st = window.NyairoAmbientSoundscape && window.NyairoAmbientSoundscape.getRadioState
          ? window.NyairoAmbientSoundscape.getRadioState()
          : { freqMHz: 89.6 };
        startFreq = Number(st.freqMHz || 89.6);
        try { knobEl.setPointerCapture(e.pointerId); } catch (_e) {}
      });
      knobEl.addEventListener("pointermove", e => {
        if (!draggingKnob) return;
        e.stopPropagation();
        const delta = (e.clientX - startX) - (e.clientY - startY) * 0.6;
        const nextFreq = clampNumber(startFreq + delta * 0.08, 88.0, 108.0);
        setRadioFrequencyUI(nextFreq);
      });
      const stopKnobDrag = e => {
        if (!draggingKnob) return;
        draggingKnob = false;
        scheduleRadioEcho();
        try { if (e && knobEl.hasPointerCapture && knobEl.hasPointerCapture(e.pointerId)) knobEl.releasePointerCapture(e.pointerId); } catch (_e) {}
      };
      knobEl.addEventListener("pointerup", stopKnobDrag);
      knobEl.addEventListener("pointercancel", stopKnobDrag);
      knobEl.addEventListener("dblclick", e => {
        e.stopPropagation();
        radioStationCycleIdx = (radioStationCycleIdx + 1) % RADIO_STATIONS_LIST.length;
        setRadioFrequencyUI(RADIO_STATIONS_LIST[radioStationCycleIdx]);
        scheduleRadioEcho();
      });
      knobEl.addEventListener("keydown", e => {
        if (e.key === "ArrowRight" || e.key === "ArrowUp") {
          e.preventDefault();
          const cur = (window.NyairoAmbientSoundscape && window.NyairoAmbientSoundscape.getRadioState) ? window.NyairoAmbientSoundscape.getRadioState().freqMHz : 89.6;
          setRadioFrequencyUI(cur + 0.2);
          scheduleRadioEcho();
        } else if (e.key === "ArrowLeft" || e.key === "ArrowDown") {
          e.preventDefault();
          const cur = (window.NyairoAmbientSoundscape && window.NyairoAmbientSoundscape.getRadioState) ? window.NyairoAmbientSoundscape.getRadioState().freqMHz : 89.6;
          setRadioFrequencyUI(cur - 0.2);
          scheduleRadioEcho();
        }
      });
    }

    if (scaleWin) {
      scaleWin.addEventListener("click", e => {
        e.stopPropagation();
        const rect = scaleWin.getBoundingClientRect();
        if (rect.width <= 0) return;
        const ratio = clampNumber((e.clientX - rect.left) / rect.width, 0, 1);
        setRadioFrequencyUI(88.0 + ratio * 20.0);
        scheduleRadioEcho();
      });
    }

    if (radioEl) {
      radioEl.addEventListener("wheel", e => {
        e.preventDefault();
        e.stopPropagation();
        const cur = (window.NyairoAmbientSoundscape && window.NyairoAmbientSoundscape.getRadioState) ? window.NyairoAmbientSoundscape.getRadioState().freqMHz : 89.6;
        const step = e.deltaY < 0 ? 0.2 : -0.2;
        setRadioFrequencyUI(cur + step);
        scheduleRadioEcho();
      }, { passive: false });
    }

    // Ch. 110 #2 Native Drag-and-Drop on #v05IndoorStage (zero clipboard polling!)
    const indoor = $("v05IndoorStage");
    if (indoor) {
      indoor.addEventListener("dragenter", e => {
        e.preventDefault();
        dragDepth++;
        indoor.setAttribute("data-v05-dragging", "1");
        highlightActiveDropTarget(resolveDropTargetFromEvent(e));
      });
      indoor.addEventListener("dragover", e => {
        e.preventDefault();
        if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
        indoor.setAttribute("data-v05-dragging", "1");
        highlightActiveDropTarget(resolveDropTargetFromEvent(e));
      });
      indoor.addEventListener("dragleave", () => {
        dragDepth = Math.max(0, dragDepth - 1);
        if (dragDepth === 0) clearDragVisuals();
      });
      indoor.addEventListener("drop", e => {
        e.preventDefault();
        const target = resolveDropTargetFromEvent(e);
        const dt = e.dataTransfer;
        clearDragVisuals();
        if (target && dt) {
          handleFurnitureDrop(target, dt);
        }
      });
      window.addEventListener("dragend", clearDragVisuals);
    }
  }

  function triggerReunionFocusSettle() {
    const liveStage = $("v05RoomLiveStage");
    if (!liveStage) return false;
    liveStage.classList.remove("v05-reunion-focus");
    void liveStage.getBoundingClientRect();
    liveStage.classList.add("v05-reunion-focus");
    setTimeout(() => {
      if (liveStage) liveStage.classList.remove("v05-reunion-focus");
    }, 280);
    return true;
  }

  async function loadRoofAndPadState() {
    try {
      const [roofDoc, padDoc] = await Promise.all([
        jget("/api/v05/window-roof").catch(() => null),
        jget("/api/v05/window-roof/pad").catch(() => null)
      ]);
      if (roofDoc && roofDoc.ok) {
        if (roofDoc.optics) roofState.optics = roofDoc.optics;
        if (roofDoc.bedtime_alarm) roofState.bedtime_alarm = roofDoc.bedtime_alarm;
        if (roofDoc.tin_box) roofState.tin_box = roofDoc.tin_box;
        if (roofDoc.reunion_cup) roofState.reunion_cup = roofDoc.reunion_cup;
      }
      if (padDoc && padDoc.ok && padDoc.pad) {
        padState = padDoc.pad;
      }
      renderRoomCanvas();
      syncBedtimeDimState(true);
    } catch (_e) {}
  }

  async function refreshCoReadingState(overrideDoc) {
    if (overrideDoc && typeof overrideDoc === "object") {
      coReadingState = Object.assign({}, coReadingState, overrideDoc);
      renderDeskOpenBook();
      return coReadingState;
    }
    try {
      const doc = await jget("/api/v05-stage/co-reading");
      if (doc && doc.ok) {
        coReadingState = doc;
        renderDeskOpenBook();
      }
    } catch (_e) {}
    return coReadingState;
  }

  async function loadCupVerificationSources() {
    if (!stageSnap || !stageSnap.online) return;
    try {
      const [sm, st] = await Promise.all([
        jget("/api/v07/somatic-comfort").catch(() => null),
        jget("/api/v07/stance-containment").catch(() => null)
      ]);
      if (sm && sm.ok) somaticState = sm;
      if (st && st.ok) stanceState = st;
      renderSillReunionCup();
    } catch (_e) {}
  }

  function syncSeasonVisuals(eff, light, isRain) {
    const bar = ensureSeasonPreviewBar();
    ensureSeasonSvgLayers();

    if (bar) {
      bar.setAttribute("data-season", eff.season);
      bar.setAttribute("data-preview-mode", eff.mode);

      const badge = $("v05SolarTermBadge");
      if (badge) {
        let badgeTxt = eff.seasonLabelCN + " · " + eff.solarTermName;
        if (eff.isTermDay) badgeTxt += "（今日交节）";
        else if (eff.isPreview) badgeTxt += "（预览）";
        badge.textContent = badgeTxt;
      }
      const phen = $("v05SeasonPhenology");
      if (phen) phen.textContent = eff.phenologyCN;
      const sunPill = $("v05SeasonSunlight");
      if (sunPill) sunPill.textContent = "日照 " + eff.sunlightWindow;

      bar.querySelectorAll("[data-v05-season-preview]").forEach(btn => {
        const m = btn.getAttribute("data-v05-season-preview");
        const active = m === eff.mode;
        btn.classList.toggle("active", active);
        btn.setAttribute("aria-pressed", String(active));
      });

      const notice = $("v05SeasonPreviewNotice");
      if (notice) {
        if (eff.isPreview) {
          notice.hidden = false;
          notice.textContent = "当前为本地四季预览（" + eff.seasonLabelCN + "）· 仅切换画面、微音与试拍明信片，未改动后台真实节气与世界存档（实况：" + eff.liveSeasonLabelCN + " · " + eff.liveTermName + "）";
        } else {
          notice.hidden = true;
          notice.textContent = "";
        }
      }
    }

    const liveStage = $("v05RoomLiveStage");
    if (liveStage) liveStage.setAttribute("data-season", eff.season);

    const svg = $("v05RoomSvg");
    if (svg) svg.setAttribute("data-season", eff.season);

    const skyRect = $("v05SeasonSkyRect");
    if (skyRect) {
      skyRect.setAttribute("fill", eff.def.skyGrad);
    }

    const showIf = (id, cond) => {
      const el = $(id);
      if (el) el.style.display = cond ? "block" : "none";
    };
    showIf("v05SeasonLayerSpring", eff.season === "spring");
    showIf("v05SeasonLayerSummer", eff.season === "summer");
    showIf("v05SummerWindowCanopy", eff.season === "summer");
    showIf("v05SummerLeafShadows", eff.season === "summer");
    showIf("v05SeasonLayerAutumn", eff.season === "autumn");
    showIf("v05SeasonLayerWinter", eff.season === "winter");

    const st = (stageSnap && stageSnap.stage) || {};
    syncOpticsAndLighting(eff, light || {}, st.weather || {}, isRain);
    renderTrashHearthSeason(eff);
    renderDeskOpenBook();
    renderWaterRingAndDeskProps();
    renderBedsideClockVisual();
    renderBrassRadioVisual();
    renderSillReunionCup();
  }

  function renderRoomCanvas() {
    const data = stageSnap || { ok: true, online: false, stage: {} };
    const st = data.stage || {};
    const online = !!data.online;
    const loc = st.location || {};
    const light = st.lighting || {};
    const weather = st.weather || {};
    const spots = st.hotspots || {};
    const who = idName();
    const pron = idPron();
    const eff = getEffectiveSeasonState();

    const dot = $("v05StageBrandDot");
    if (dot) dot.classList.toggle("offline", !online);

    const meta = $("v05StageBrandMeta");
    if (meta) {
      meta.textContent = online
        ? (who + " · " + (loc.place_label || "屋里") + " · " + (loc.pose_cn || "在场"))
        : (who + " · 日常服务待连接");
    }

    const clockEl = $("v05StageClock");
    if (clockEl) clockEl.textContent = light.clock_hhmm || (online ? "此刻" : "--:--");

    const weatherEl = $("v05StageWeather");
    if (weatherEl) {
      const parts = [];
      parts.push(eff.seasonLabelCN + " · " + eff.solarTermName + (eff.isPreview ? "（预览）" : ""));
      if (weather.weather) parts.push(weatherLabelCN(weather.weather));
      if (weather.window_label && weather.window_label !== "未同步") parts.push("窗扇" + weather.window_label);
      if (weather.sound_cue) parts.push(weather.sound_cue);
      weatherEl.textContent = parts.length ? parts.join(" · ") : (online ? (loc.place_label || "屋里安静") : "日常服务尚未就绪");
    }

    // Outdoor walk progress banner
    const walk = loc.outdoor_walk || {};
    const banner = $("v05OutdoorTransitBanner");
    if (banner) {
      banner.classList.toggle("show", !!walk.active);
      const txt = $("v05OutdoorTransitText");
      const fill = $("v05OutdoorTransitFill");
      if (txt) {
        const shelterNote = walk.sheltered ? "（有屋檐可遮风避雨）" : "";
        txt.textContent = (walk.transit_summary || (who + " 正在街巷漫步途中")) + shelterNote;
      }
      if (fill) {
        const pct = Number(walk.progress_pct || 0);
        fill.style.width = Math.max(4, Math.min(100, pct)) + "%";
      }
    }

    // SVG dynamic lighting / weather / window / 4-season visuals
    const rainLines = $("v05RainLines");
    const effWeatherRaw = (auditLightingPreview && auditLightingPreview.weather) || weather.weather || "";
    const wLower = String(effWeatherRaw).toLowerCase();
    const isRain = wLower.indexOf("rain") >= 0 || wLower.indexOf("drizzle") >= 0;

    syncSeasonVisuals(eff, light, isRain);
    if (rainLines) rainLines.style.display = isRain ? "block" : "none";

    // SVG Hotspot Labels
    const bedHs = spots.bed || {};
    const entHs = spots.entrance || {};
    const dskHs = spots.desk || {};
    const kitHs = spots.kitchen || {};
    const wrdHs = spots.wardrobe || {};
    const cshHs = spots.cushion || {};

    setSvgText("v05HsBedLabel", truncateStr("东窗与卧榻 · " + (bedHs.window_label || "未同步"), 11));
    setSvgText("v05HsBedSub", truncateStr(bedHs.detail || "窗台绿植与床头灯", 12));
    setSvgText("v05HsEntLabel", truncateStr("玄关 · " + (entHs.status || "门牌"), 10));
    setSvgText("v05HsEntSub", truncateStr(entHs.detail || "门牌与动态贴纸", 11));
    setSvgText("v05HsDeskLabel", truncateStr("双人书桌 · " + (dskHs.status || "手稿与书签"), 20));
    setSvgText("v05HsDeskSub", truncateStr(dskHs.detail || "手边茶杯与共坐桌面", 23));
    setSvgText("v05HsKitLabel", truncateStr("小餐厨 · " + (kitHs.status || "冷藏格"), 13));
    setSvgText("v05HsKitSub", truncateStr(kitHs.detail || "空间余格与饮食", 14));
    setSvgText("v05HsWrdLabel", "衣柜与置物架");
    setSvgText("v05HsWrdSub", truncateStr(wrdHs.detail || "换季软装 · 私人空间隔离", 14));
    setSvgText("v05HsCshLabel", truncateStr(who + "：" + (cshHs.status || "在场"), 10));
    setSvgText("v05HsCshSub", truncateStr((pron + " · " + (cshHs.detail || "体感与姿态")), 11));

    document.querySelectorAll("#v05RoomSvg .v05-hotspot").forEach(g => {
      g.classList.toggle("selected", g.getAttribute("data-spot") === selectedSpot);
    });

    // Narrow companion bar sync
    const miniMain = $("v05MiniMainTxt");
    const miniSub = $("v05MiniSubTxt");
    if (miniMain) miniMain.textContent = dskHs.status || (who + " · " + (loc.place_label || "屋里"));
    if (miniSub) miniSub.textContent = (loc.pose_cn || "在场") + " · " + (weather.window_label || "平静");

    renderSpotPopover();
    updateAudioFilter();
    v09RenderRoomLiving();
    document.dispatchEvent(new CustomEvent("nyairo:v05-stage-updated", { detail: { snap: stageSnap } }));
  }

  function setSvgText(id, val) {
    const el = $(id);
    if (el) el.textContent = val;
  }

  function truncateStr(s, maxLen) {
    const str = String(s || "");
    if (str.length <= maxLen) return str;
    return str.slice(0, maxLen) + "…";
  }

  function seasonLabelCN(s) {
    return ({ spring: "春日", summer: "夏时", autumn: "秋意", winter: "冬景" }[String(s || "").toLowerCase()] || s);
  }

  function weatherLabelCN(w) {
    return ({ clear: "晴朗", sunny: "晴日", rain: "落雨", drizzle: "微雨", cloudy: "多云", overcast: "阴天" }[String(w || "").toLowerCase()] || w);
  }

  function matchSpotObjects(spot, objs) {
    const keywords = {
      desk: ["desk", "table", "cup", "tea", "book", "manuscript", "lamp", "书桌", "桌", "茶", "手稿", "书"],
      bed: ["bed", "window", "east_window", "plant", "pillow", "nightstand", "床", "窗", "盆栽", "枕"],
      kitchen: ["kitchen", "fridge", "counter", "kettle", "bowl", "food", "drink", "餐厨", "冰箱", "灶", "饮"],
      entrance: ["entrance", "door", "coat", "rack", "parcel", "key", "玄关", "门", "挂衣", "包裹"],
      wardrobe: ["wardrobe", "shelf", "closet", "blanket", "cloth", "衣柜", "置物", "盖毯", "衣"],
      cushion: ["cushion", "mat", "seat", "chair", "sofa", "warm", "坐垫", "座垫", "椅", "毯"]
    };
    const kws = keywords[spot] || [];
    return (Array.isArray(objs) ? objs : []).filter(o => {
      if (!o || typeof o !== "object") return false;
      const hay = [o.zone_id, o.spot_id, o.object_id, o.id, o.label_cn, o.name, o.zone_label_cn]
        .filter(Boolean).join(" ").toLowerCase();
      return kws.some(kw => hay.indexOf(kw) >= 0);
    });
  }

  function buildSpotProvenanceHtml(spot) {
    const online = !!(stageSnap && stageSnap.online);
    const st = (stageSnap && stageSnap.stage) || {};
    const spots = st.hotspots || {};
    const loc = st.location || {};
    const surfaces = st.surfaces || {};
    const lt = surfaces.living_traces || {};
    const ms = (lt && lt.matter_space) || {};
    const deskSurf = surfaces.desk_presence || {};
    const hwSurf = surfaces.home_window || {};
    const hs = spots[spot] || {};
    const who = idName();

    const allObjs = Array.isArray(lt.reachable_objects) && lt.reachable_objects.length
      ? lt.reachable_objects
      : (Array.isArray(ms.objects) ? ms.objects : []);
    const matchedObjs = matchSpotObjects(spot, allObjs);
    const primaryObj = matchedObjs[0] || null;

    const allTraces = Array.isArray(lt.active_traces) ? lt.active_traces : [];
    const matchedTraces = allTraces.filter(tr => {
      if (!tr || typeof tr !== "object") return false;
      const hay = [tr.object_id, tr.object_label_cn, tr.zone_id, tr.spot_id].filter(Boolean).join(" ").toLowerCase();
      if (spot === "entrance") return true;
      return matchSpotObjects(spot, [{ object_id: hay, label_cn: hay }]).length > 0;
    });
    const recentMoves = Array.isArray(ms.recent_events)
      ? ms.recent_events
      : (Array.isArray(lt.recent_moves) ? lt.recent_moves : []);
    const matchedMoves = recentMoves.filter(ev => {
      if (!ev || typeof ev !== "object") return false;
      const hay = [ev.object_id, ev.object_label_cn, ev.zone_id, ev.target_zone_id, ev.summary_cn].filter(Boolean).join(" ").toLowerCase();
      return matchSpotObjects(spot, [{ object_id: hay, label_cn: hay }]).length > 0;
    });

    const spotDefaultWhat = {
      desk: "双人书桌台面与手边茶点、手稿",
      bed: "东窗台、窗边盆栽与卧榻床头",
      kitchen: "小餐厨台面与冷藏格存粮",
      entrance: "玄关门牌、挂衣架与包裹角",
      wardrobe: "衣柜换季软装与共享置物架",
      cushion: who + " 的在场座垫角与日常照应小物"
    };
    let whatText = hs.label || spotDefaultWhat[spot] || "房间角落陈设";
    if (spot === "desk") {
      const ds = (deskSurf && deskSurf.desk) || {};
      const cw = ds.current_work || ds.bound_work || {};
      const rd = ds.reading || {};
      const extras = [];
      if (cw.title) extras.push("手稿《" + cw.title + "》");
      if (rd.title) extras.push("共读《" + rd.title + "》");
      if (matchedObjs.length) extras.push(matchedObjs.slice(0, 2).map(o => o.label_cn || o.name || o.object_id).join("、"));
      if (extras.length) whatText = extras.join(" · ");
    } else if (spot === "bed") {
      const plants = Array.isArray(hwSurf.plants) ? hwSurf.plants : [];
      if (plants.length) {
        whatText = "窗边盆栽（" + plants.slice(0, 2).map(p => p.name || "盆栽").join("、") + "）与东窗床头";
      } else if (matchedObjs.length) {
        whatText = matchedObjs.slice(0, 2).map(o => o.label_cn || o.name || o.object_id).join("、");
      }
    } else if (matchedObjs.length) {
      whatText = matchedObjs.slice(0, 3).map(o => o.label_cn || o.name || o.object_id).join("、");
    }

    let originText = online ? "房间原有陈设或日常随手带回（以本地台账为准）" : "未连接生活后台，暂无法核实来处";
    if (primaryObj) {
      const rawOrigin = primaryObj.provenance_cn || primaryObj.origin_cn || primaryObj.source_cn || primaryObj.acquired_from || "";
      if (rawOrigin) {
        originText = String(rawOrigin);
      } else if (primaryObj.brought_by === "partner" || primaryObj.author_side === "partner") {
        originText = "你带进屋放下的日常物件";
      } else if (primaryObj.brought_by === "subject" || primaryObj.author_side === "subject") {
        originText = who + " 自己收进屋里摆放的物件";
      }
    } else if (spot === "bed" && Array.isArray(hwSurf.plants) && hwSurf.plants.length > 0) {
      originText = "窗台日常养护记录中的在册盆栽";
    } else if (spot === "desk" && deskSurf && deskSurf.desk && (deskSurf.desk.current_work || deskSurf.desk.reading)) {
      originText = "本地创作手稿与共读台账实录";
    }

    const placeBase = loc.place_label && online ? (loc.place_label + " · ") : "";
    const whereText = (primaryObj && (primaryObj.zone_label_cn || primaryObj.zone_id || primaryObj.spot_id))
      ? (placeBase + (primaryObj.zone_label_cn || primaryObj.zone_id || primaryObj.spot_id))
      : (placeBase + (hs.label || spotDefaultWhat[spot] || "当前角落"));

    let whoCanMove = "双方共用的共享区，轻拿轻放并留痕";
    if (spot === "wardrobe") {
      whoCanMove = "共享置物架双方可理；私人抽屉仅 " + who + " 本人可见可动";
    } else if (spot === "cushion") {
      whoCanMove = "体态由 " + who + " 自主决定；坐垫与温热照应可由双方顺手摆放";
    } else if (primaryObj) {
      const vis = String(primaryObj.visibility || "").toLowerCase();
      if (vis === "private" || vis === "subject_only") {
        whoCanMove = "仅 " + who + " 本人可整理";
      } else if (primaryObj.movable_by_cn || primaryObj.access_cn) {
        whoCanMove = String(primaryObj.movable_by_cn || primaryObj.access_cn);
      }
    }

    let recentText = "暂无近期搬动记录";
    if (!online) {
      recentText = "暂无近期搬动记录（离线待同步）";
    } else if (matchedTraces.length > 0) {
      const tr = matchedTraces[0];
      const trObj = tr.object_label_cn || tr.object_id || "物件";
      const trAct = tr.state_sticker_cn || tr.gesture_cn || "留下痕迹";
      recentText = trObj + "：" + trAct;
    } else if (matchedMoves.length > 0) {
      const mv = matchedMoves[0];
      recentText = String(mv.summary_cn || mv.note_cn || ((mv.object_label_cn || "物件") + "发生位置调整"));
    }

    return '<div class="v05-pop-row" data-v05-provenance-spot="' + safeEsc(spot) + '" style="flex-direction:column;align-items:stretch;gap:4px;margin-top:4px">' +
      '<div style="display:flex;align-items:center;justify-content:space-between;gap:6px">' +
        '<strong>物品与角落档案（5 项核实）</strong>' +
        '<span style="font-size:11px;color:var(--muted)">' + (online ? "按本地实录核对" : "离线留白") + '</span>' +
      '</div>' +
      '<div style="font-size:11.5px;color:var(--fg-2);line-height:1.55">' +
        '<div><b>是什么：</b>' + safeEsc(whatText) + '</div>' +
        '<div><b>从哪来：</b>' + safeEsc(originText) + '</div>' +
        '<div><b>现在放哪儿：</b>' + safeEsc(whereText) + '</div>' +
        '<div><b>谁能动：</b>' + safeEsc(whoCanMove) + '</div>' +
        '<div><b>最近真实变动：</b>' + safeEsc(recentText) + '</div>' +
      '</div>' +
    '</div>';
  }

  function appendSpotProvenance(metaEl, spot) {
    if (typeof window !== "undefined" && window.NyairoW46RoomStage && typeof window.NyairoW46RoomStage.appendPopMetaCues === "function") {
      window.NyairoW46RoomStage.appendPopMetaCues(metaEl, spot);
    }
    if (!metaEl) return;
    metaEl.insertAdjacentHTML("beforeend", buildSpotProvenanceHtml(spot));
  }

  function renderSpotPopover() {
    const titleEl = $("v05PopTitle");
    const tagEl = $("v05PopTag");
    const descEl = $("v05PopDesc");
    const metaEl = $("v05PopMetaList");
    const actEl = $("v05PopActions");
    const extraEl = $("v05PopInlineArea");
    if (!titleEl || !descEl || !actEl) return;

    const st = (stageSnap && stageSnap.stage) || {};
    const spots = st.hotspots || {};
    const light = st.lighting || {};
    const weather = st.weather || {};
    const surfaces = st.surfaces || {};
    const lt = surfaces.living_traces || {};
    const who = idName();
    const pron = idPron();

    if (extraEl) extraEl.innerHTML = "";
    if (metaEl) metaEl.innerHTML = "";

    const spot = selectedSpot || "desk";
    if (spot === "desk") {
      const hs = spots.desk || {};
      titleEl.textContent = "双人书桌与手稿台面";
      if (tagEl) tagEl.textContent = "书桌 / 茶点 / 断点 / 递材料";
      descEl.textContent = (hs.status || "桌面整洁") + " — " + (hs.detail || "可以并排坐、续杯热茶或打开手稿。");

      const stData = (stanceState && stanceState.data) || stanceState || {};
      const dishes = Array.isArray(stData.dishes) ? stData.dishes : (Array.isArray(stData.table_dishes) ? stData.table_dishes : []);
      if (metaEl && dishes.length > 0) {
        metaEl.innerHTML = dishes.slice(0, 3).map(d =>
          '<div class="v05-pop-row"><span><strong>' + safeEsc(d.title || d.label || "桌面茶点") + '</strong> · 剩 ' + safeEsc(d.portions_remaining ?? d.portions ?? "1") + ' 份</span>' +
          '<button class="v05-pill-btn" type="button" data-v05-eat-dish="' + safeEsc(d.dish_id || d.id || "") + '">吃一口</button></div>'
        ).join("");
      }

      actEl.innerHTML =
        '<button class="v05-pill-btn primary" type="button" id="v05ActOfferTea">泡杯热茶放桌角</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActOfferWater">递一杯温水</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActCoReading">共读翻页 · 零剧透</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActLightSketch">拍 480x320 光影明信片</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActCopresence">安静并排坐</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActExitCopresence">离开书桌</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActOpenDeskDrawer">书桌茶盘细项</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActOpenCurioDrawer">创作断点与交换匣</button>' +
        '<button class="v05-pill-btn" type="button" id="v05ActOpenEncountersDrawer">递一页参考材料</button>';

      bindClick("v05ActOfferTea", () => {
        if (window.NyairoAmbientSoundscape) window.NyairoAmbientSoundscape.playCupSet();
        postSomaticCare("offer", "drink", "hot_tea", "desk_side", "已往桌角放好热茶");
      });
      bindClick("v05ActOfferWater", () => postSomaticCare("offer", "drink", "warm_water", "desk_side", "已递上温水"));
      bindClick("v05ActCoReading", async () => {
        try {
          if (window.NyairoAmbientSoundscape) window.NyairoAmbientSoundscape.playPageTurn();
          const cur = await jget("/api/v05-stage/co-reading");
          const nextPage = (cur && cur.current_page < cur.total_pages) ? (cur.current_page + 1) : 1;
          const res = await jpost("/api/v05-stage/co-reading", { action: "turn", page: nextPage });
          if (res && res.ok) {
            coReadingState = res;
            renderDeskOpenBook();
          }
          if (res && res.ok && extraEl) {
            const notesHtml = Array.isArray(res.visible_notes) && res.visible_notes.length
              ? ('<div style="margin-top:4px;font-size:11px;color:var(--accent)">夹页批注：' + safeEsc(res.visible_notes.map(n => n.note_cn).join(" · ")) + '</div>')
              : "";
            extraEl.innerHTML =
              '<div class="v05-context-pill" style="margin-top:6px">' +
                '<strong>' + safeEsc(res.title || "共读") + ' · 第 ' + safeEsc(res.current_page + "/" + res.total_pages) + ' 页（' + safeEsc(res.page_rune_count) + ' 字 · 零剧透）</strong>' +
                '<div style="font-size:12px;margin-top:4px;line-height:1.55">' + safeEsc(res.current_text || "") + '</div>' +
                notesHtml +
              '</div>';
          }
        } catch (e) { toast("读取共读页失败"); }
      });
      bindClick("v05ActLightSketch", () => {
        if (!window.NyairoLightSketch) { toast("速写模块加载中"); return; }
        const stObj = (stageSnap && stageSnap.stage) || {};
        const eff = getEffectiveSeasonState();
        const cardData = {
          title: (hs.work_title || hs.reading_title || (eff.seasonLabelCN + "东窗光影")),
          caption: (stObj.weather && stObj.weather.sound_cue) || eff.phenologyCN || "屋里手茶尚温，顺手夹一张光影底片",
          clock: (stObj.lighting && stObj.lighting.clock_hhmm) || "此刻",
          weather: (stObj.weather && stObj.weather.weather) || "clear",
          season: eff.season,
          solarTerm: eff.solarTermName,
          isPreview: eff.isPreview
        };
        const dataUrl = window.NyairoLightSketch.renderLightSketchDataURL(cardData);
        const pinOut = window.NyairoLightSketch.pinSketchToCorkboard(cardData);
        if (extraEl) {
          const cardKindLabel = eff.isPreview ? "预览试拍" : "实景明信片";
          extraEl.innerHTML =
            '<div style="margin-top:6px">' +
              (dataUrl ? '<img src="' + dataUrl + '" alt="480x320光影明信片" style="max-width:240px;border-radius:6px;border:1px solid var(--line)">' : "") +
              '<div style="font-size:11px;color:var(--muted);margin-top:4px">已钉上软木板（' + safeEsc(eff.seasonLabelCN + " · " + eff.solarTermName + " · " + cardKindLabel) + ' · 当前 ' + safeEsc(pinOut.pinned.length) + '/6 张，超出旧卡无损退回相册）</div>' +
            '</div>';
        }
        toast(eff.isPreview ? ("已生成 480x320 " + eff.seasonLabelCN + "预览试拍明信片（未改动实况）") : "已生成 480x320 实景明信片并钉上软木板", "ok");
      });
      bindClick("v05ActCopresence", () => postStanceAction({ op: "copresence", mode: "quiet_parallel" }, "已开启安静并排坐"));
      bindClick("v05ActExitCopresence", () => postStanceAction({ op: "copresence", mode: "exit" }, "已离开书桌"));
      bindClick("v05ActOpenDeskDrawer", () => window.v05OpenMappedDrawer("homeStanceDeskDrawer"));
      bindClick("v05ActOpenCurioDrawer", () => window.v05OpenMappedDrawer("homeCurioTrioDrawer"));
      bindClick("v05ActOpenEncountersDrawer", () => window.v05OpenMappedDrawer("homeV03EncountersDrawer"));
      if (metaEl) {
        metaEl.querySelectorAll("[data-v05-eat-dish]").forEach(btn => {
          btn.addEventListener("click", () => {
            const did = btn.getAttribute("data-v05-eat-dish");
            postStanceAction({ op: "eat_snack", dish_id: did }, "品尝了一口桌面茶点");
          });
        });
      }
      appendSpotProvenance(metaEl, "desk");
      return;
    }

    if (spot === "bed") {
      const hs = spots.bed || {};
      const lampOn = !!light.lamp_on;
      titleEl.textContent = "东窗、盆栽与卧榻床头";
      if (tagEl) tagEl.textContent = "窗扇 / 盆栽 / 灯光 / 感官";
      descEl.textContent = "当前窗扇【" + (hs.window_label || "未同步") + "】，" + (hs.detail || "窗台与床头角状态平稳。") +
        (weather.aroma_cue ? " 气味线索：" + weather.aroma_cue + "。" : "");

      // Conditional Adult Curtain Corner (#10) — hidden unless adult_confirmed or scene active
      const adData = (adultState && adultState.data) || adultState || {};
      const gate = adData.gate || adData;
      const scene = adData.scene || {};
      const sceneSt = String(scene.state || "").toUpperCase();
      const adultVisible = !!(gate.adult_confirmed || ["PROPOSED", "ACTIVE", "PAUSED", "PAUSED_PRESENCE_UNKNOWN", "AFTERCARE"].includes(sceneSt));

      if (metaEl && adultVisible) {
        metaEl.innerHTML =
          '<div class="v05-adult-curtain-box" id="v05BedAdultCurtainBox">' +
            '<div class="v05-pop-top">' +
              '<strong>卧榻窗帘角 · 双向同意门已开启</strong>' +
              '<button class="v05-pill-btn danger" type="button" id="v05AdultStopTop">立即停下并温存</button>' +
            '</div>' +
            '<div style="font-size:12px;color:var(--fg-2)">当前状态：' + safeEsc(sceneSt || "待命") + ' · 停止指令随时优先</div>' +
            '<div class="v05-pop-actions">' +
              '<button class="v05-pill-btn" type="button" id="v05AdultTightenBtn">收紧回拉灯留白</button>' +
              '<button class="v05-pill-btn" type="button" id="v05AdultOpenDrawerBtn">打开亲密边界细项</button>' +
            '</div>' +
          '</div>';
        bindClick("v05AdultStopTop", () => postAdultAction({ op: "stop_scene", transition: "AFTERCARE", reason: "ROOM_STOP_BUTTON" }, "已立即停下并转入温存照料"));
        bindClick("v05AdultTightenBtn", () => {
          const permitId = (scene && (scene.permit_id || scene.id)) || "";
          const permitActive = !!permitId && ["ACTIVE", "PAUSED", "PAUSED_PRESENCE_UNKNOWN"].includes(sceneSt);
          if (permitActive) {
            postAdultAction({ op: "narrow_scene", permit_id: permitId, target_tier: "FADE_OUT", tier: "FADE_OUT" }, "已收紧回拉灯留白");
          } else {
            postAdultAction({ op: "update_partner_limits", preferred_tier: "FADE_OUT" }, "已收紧回拉灯留白");
          }
        });
        bindClick("v05AdultOpenDrawerBtn", () => window.v05OpenMappedDrawer("homeAdultIntimacyDrawer"));
      }

      const lockDefaultLight = !!(roofState && roofState.optics && roofState.optics.lock_default_light);
      actEl.innerHTML =
        '<button class="v05-pill-btn" type="button" id="v05WinClose">关好东窗</button>' +
        '<button class="v05-pill-btn" type="button" id="v05WinAjar">窗留条小缝</button>' +
        '<button class="v05-pill-btn" type="button" id="v05WinOpen">敞开通风</button>' +
        '<button class="v05-pill-btn primary" type="button" id="v05ToggleLamp">' + (lampOn ? "关掉柔光侧灯" : "开盏柔光侧灯") + '</button>' +
        '<button class="v05-pill-btn ' + (lockDefaultLight ? "active" : "") + '" type="button" id="v05BtnLockDefaultLight" aria-pressed="' + String(lockDefaultLight) + '">固定默认采光</button>' +
        '<button class="v05-pill-btn" type="button" id="v05BedOpenMemo">随身手机备忘便签</button>' +
        '<button class="v05-pill-btn" type="button" id="v05BedOpenSensory">五感声景与角色包</button>';

      bindClick("v05WinClose", () => postLivingTrace({ action: "adjust_microzone_comfort", window_state: "closed" }, "顺手把窗关好了"));
      bindClick("v05WinAjar", () => postLivingTrace({ action: "adjust_microzone_comfort", window_state: "ajar" }, "窗留了一条小缝"));
      bindClick("v05WinOpen", () => postLivingTrace({ action: "adjust_microzone_comfort", window_state: "open" }, "已敞开窗扇通风"));
      bindClick("v05ToggleLamp", () => postLivingTrace({ action: "adjust_microzone_comfort", lamp_on: !lampOn, lamp_angle: "soft_side" }, lampOn ? "已关掉柔光侧灯" : "已点亮柔光侧灯"));
      bindClick("v05BtnLockDefaultLight", async () => {
        const nextLock = !lockDefaultLight;
        try {
          const r = await jpost("/api/v05/window-roof", { action: "set_light_lock", lock_default_light: nextLock });
          if (r && r.ok && r.optics) roofState.optics = r.optics;
          else roofState.optics.lock_default_light = nextLock;
        } catch (e) {
          roofState.optics.lock_default_light = nextLock;
        }
        renderRoomCanvas();
        toast(nextLock ? "已固定为默认东窗采光方向" : "已恢复随窗口贴边自动偏移采光", "ok");
      });
      bindClick("v05BedOpenMemo", () => window.v05OpenPocketTab && window.v05OpenPocketTab("memo"));
      bindClick("v05BedOpenSensory", () => window.v05OpenMappedDrawer("homeSensoryPackDrawer"));
      appendSpotProvenance(metaEl, "bed");
      return;
    }

    if (spot === "kitchen") {
      const hs = spots.kitchen || {};
      const ms = (lt && lt.matter_space) || {};
      const zones = Array.isArray(ms.zones) ? ms.zones : [];
      titleEl.textContent = "小餐厨与冷藏格";
      if (tagEl) tagEl.textContent = "空间分区 / 餐厨存粮 / 夜茶菜谱";
      descEl.textContent = (hs.status || "餐厨区") + " — " + (hs.detail || "按真实空位存放生鲜、点心与饮品。");

      if (metaEl && zones.length > 0) {
        metaEl.innerHTML = zones.slice(0, 4).map(z => {
          const zLabel = z.label_cn || z.zone_id || "共享区";
          const cap = z.capacity != null ? (String(z.occupied_count || 0) + "/" + String(z.capacity)) : "可用";
          return '<div class="v05-pop-row"><span><strong>' + safeEsc(zLabel) + '</strong></span><span>' + safeEsc(cap) + '</span></div>';
        }).join("");
      }

      if (extraEl) {
        const zoneOpts = zones.length
          ? zones.map(z => '<option value="' + safeEsc(z.zone_id || "") + '">' + safeEsc(z.label_cn || z.zone_id) + '</option>').join("")
          : '<option value="home_kitchen_counter">餐厨台面</option><option value="home_fridge">小冰箱冷藏格</option>';
        extraEl.innerHTML =
          '<div class="v05-inline-form">' +
            '<input type="text" id="v05BringLabelInp" maxlength="60" placeholder="带一样小点心或饮品（如：热红茶 / 草莓）">' +
            '<select id="v05BringKindSel">' +
              '<option value="drink">饮品</option>' +
              '<option value="prepared_food">熟食点心</option>' +
              '<option value="ingredient">生鲜食材</option>' +
            '</select>' +
            '<select id="v05BringZoneSel">' + zoneOpts + '</select>' +
            '<button class="v05-pill-btn" type="button" id="v05BtnPreviewPlace">先看看摆放</button>' +
            '<button class="v05-pill-btn primary" type="button" id="v05BtnBringDo">带进屋放好</button>' +
          '</div>';
        bindClick("v05BtnPreviewPlace", async () => {
          const z = ($("v05BringZoneSel") && $("v05BringZoneSel").value) || "";
          const lbl = ($("v05BringLabelInp") && $("v05BringLabelInp").value.trim()) || "热茶";
          const r = await jpost("/api/v08/living-traces", { action: "preview_placement", label_cn: lbl, target_zone_id: z });
          toast((r && r.ok) ? "预览可行：" + ((r.data && r.data.summary_cn) || "该位置有空余格位") : ((r && r.reason) || "预览暂不可用"));
        });
        bindClick("v05BtnBringDo", async () => {
          const lbl = ($("v05BringLabelInp") && $("v05BringLabelInp").value.trim()) || "";
          const kind = ($("v05BringKindSel") && $("v05BringKindSel").value) || "drink";
          const z = ($("v05BringZoneSel") && $("v05BringZoneSel").value) || "";
          if (!lbl) { toast("先写一下要带进来的名称吧"); return; }
          const ok = await postLivingTrace({ action: "partner_bring_item", label_cn: lbl, kind: kind, target_zone_id: z }, "已带进屋放好：" + lbl);
          if (ok && $("v05BringLabelInp")) $("v05BringLabelInp").value = "";
        });
      }

      actEl.innerHTML =
        '<button class="v05-pill-btn" type="button" id="v05KitOpenEmbodied">餐厨存粮与烹饪</button>' +
        '<button class="v05-pill-btn" type="button" id="v05KitOpenHearth">夜茶菜谱与重逢线索</button>' +
        '<button class="v05-pill-btn" type="button" id="v05KitOpenTraces">完整物态分区</button>';
      bindClick("v05KitOpenEmbodied", () => window.v05OpenMappedDrawer("homeV03EmbodiedDrawer"));
      bindClick("v05KitOpenHearth", () => window.v05OpenMappedDrawer("homeHearthDrawer"));
      bindClick("v05KitOpenTraces", () => window.v05OpenMappedDrawer("homeLivingTracesDrawer", "v08MatterBlockD"));
      appendSpotProvenance(metaEl, "kitchen");
      return;
    }

    if (spot === "entrance") {
      const hs = spots.entrance || {};
      const traces = Array.isArray(lt.active_traces) ? lt.active_traces : [];
      const objs = Array.isArray(lt.reachable_objects) ? lt.reachable_objects : ((lt.matter_space && Array.isArray(lt.matter_space.objects)) ? lt.matter_space.objects : []);
      titleEl.textContent = "玄关门牌与包裹角";
      if (tagEl) tagEl.textContent = "门口木牌 / 挂衣架 / 贴纸痕迹";
      descEl.textContent = (hs.status || "门牌") + " — " + (hs.detail || "轻敲木牌打招呼，或在门口物件留一条温柔贴纸。");

      if (metaEl && traces.length > 0) {
        metaEl.innerHTML = traces.slice(0, 3).map(tr =>
          '<div class="v05-pop-row"><span><strong>' + safeEsc(tr.object_label_cn || tr.object_id || "物件") + '</strong> · ' + safeEsc(tr.state_sticker_cn || tr.gesture_cn || "") + '</span>' +
          (tr.author_side === "partner" && tr.trace_id
            ? '<button class="v05-pill-btn" type="button" data-v05-clear-trace="' + safeEsc(tr.trace_id) + '">收回</button>'
            : '<span>' + safeEsc(tr.fade_hint_cn || "自然淡去") + '</span>') +
          '</div>'
        ).join("");
        metaEl.querySelectorAll("[data-v05-clear-trace]").forEach(btn => {
          btn.addEventListener("click", () => {
            const tid = btn.getAttribute("data-v05-clear-trace");
            postLivingTrace({ action: "clear_partner_trace", trace_id: tid }, "已收回贴纸");
          });
        });
      }

      if (extraEl) {
        const objOpts = objs.length
          ? objs.map(o => '<option value="' + safeEsc(o.object_id || o.id || "") + '">' + safeEsc(o.label_cn || o.name || o.object_id) + '</option>').join("")
          : '<option value="desk_cup">桌面茶杯</option><option value="east_window">东窗台</option>';
        extraEl.innerHTML =
          '<div class="v05-inline-form">' +
            '<select id="v05TraceObjSel">' + objOpts + '</select>' +
            '<input type="text" id="v05TraceGestInp" maxlength="48" placeholder="随手动作（如：擦亮窗角）">' +
            '<input type="text" id="v05TraceTextInp" maxlength="80" placeholder="新状态贴纸（如：水渍擦干了）">' +
            '<button class="v05-pill-btn primary" type="button" id="v05BtnLeaveTrace">留贴纸</button>' +
          '</div>';
        bindClick("v05BtnLeaveTrace", async () => {
          const oid = ($("v05TraceObjSel") && $("v05TraceObjSel").value) || "";
          const g = ($("v05TraceGestInp") && $("v05TraceGestInp").value.trim()) || "";
          const t = ($("v05TraceTextInp") && $("v05TraceTextInp").value.trim()) || "";
          if (!oid || !g || !t) { toast("选件物品并写上动作和贴纸吧"); return; }
          const ok = await postLivingTrace({ action: "leave_partner_trace", object_id: oid, gesture_cn: g, state_sticker_cn: t, fade_mode: "timed", ttl_minutes: 60 }, "已留下动态贴纸");
          if (ok) {
            if ($("v05TraceGestInp")) $("v05TraceGestInp").value = "";
            if ($("v05TraceTextInp")) $("v05TraceTextInp").value = "";
          }
        });
      }

      actEl.innerHTML =
        '<button class="v05-pill-btn primary" type="button" id="v05ActKnockDoor">轻敲门牌打招呼</button>' +
        '<button class="v05-pill-btn" type="button" id="v05EntOpenKeepsake">门牌、冰箱贴与慢信</button>' +
        '<button class="v05-pill-btn" type="button" id="v05EntOpenTraces">全部贴纸与套路</button>' +
        '<button class="v05-pill-btn" type="button" id="v05EntOpenGifts">小礼物托管匣</button>';
      bindClick("v05ActKnockDoor", async () => {
        try {
          const r = await jpost("/api/v07/emotional-tension", { op: "partner_arrive" });
          toast((r && r.ok) ? ("已轻轻敲门跟" + who + "打招呼") : ((r && r.reason) || "已发出招呼"), "ok");
          loadStageSnapshot(true);
        } catch (e) { toast("打招呼失败"); }
      });
      bindClick("v05EntOpenKeepsake", () => window.v05OpenMappedDrawer("homeKeepsakeDrawer"));
      bindClick("v05EntOpenTraces", () => window.v05OpenMappedDrawer("homeLivingTracesDrawer"));
      bindClick("v05EntOpenGifts", () => window.v05OpenMappedDrawer("homeV03EcologyDrawer"));
      appendSpotProvenance(metaEl, "entrance");
      return;
    }

    if (spot === "wardrobe") {
      const hs = spots.wardrobe || {};
      const bounds = hs.zone_boundaries;
      titleEl.textContent = "衣柜、置物架与物态边界";
      if (tagEl) tagEl.textContent = "季节软装 / 收藏 / 隐私隔离";
      descEl.textContent = (hs.detail || "这里收纳换季盖毯、穿搭记忆与私人边界提示。");

      if (metaEl) {
        const rows = [];
        const addBoundRow = z => {
          if (!z || typeof z !== "object") return;
          const stCode = String(z.storage_status || "").toUpperCase();
          const isPriv = stCode === "PRIVATE" || z.zone_id === "subject_private_drawer";
          const txt = isPriv ? "私人空间 · 不对外展开" : (stCode === "EMPTY" ? "空置" : (z.item_count != null ? ("公开 " + z.item_count + " 件") : "可查看"));
          rows.push('<div class="v05-pop-row"><span><strong>' + safeEsc(z.label_cn || z.zone_id || "空间区") + '</strong></span><span>' + safeEsc(txt) + '</span></div>');
        };
        if (Array.isArray(bounds)) bounds.forEach(addBoundRow);
        else if (bounds && typeof bounds === "object") Object.values(bounds).forEach(addBoundRow);
        if (!rows.length) {
          rows.push('<div class="v05-pop-row"><span><strong>私人抽屉边界</strong></span><span>私人空间 · 不对外展开</span></div>');
        }
        metaEl.innerHTML = rows.join("");
      }

      actEl.innerHTML =
        '<button class="v05-pill-btn primary" type="button" id="v05WrdOpenWardrobe">衣柜软装与歌单收藏</button>' +
        '<button class="v05-pill-btn" type="button" id="v05WrdOpenCurio">有来历的小物履历</button>' +
        '<button class="v05-pill-btn" type="button" id="v05WrdOpenSketch">在随身手机看色板收藏</button>';
      bindClick("v05WrdOpenWardrobe", () => window.v05OpenMappedDrawer("homeWardrobePocketDrawer"));
      bindClick("v05WrdOpenCurio", () => window.v05OpenMappedDrawer("homeCurioTrioDrawer"));
      bindClick("v05WrdOpenSketch", () => window.v05OpenPocketTab && window.v05OpenPocketTab("sketch"));
      appendSpotProvenance(metaEl, "wardrobe");
      return;
    }

    // Default / "cushion": Subject presence, posture, somatic & composable body
    const hs = spots.cushion || {};
    const curPose = String(hs.pose || "").toLowerCase();
    titleEl.textContent = who + " 的在场体态与座垫角";
    if (tagEl) tagEl.textContent = "姿态 / 坐垫 / 身体照应";
    descEl.textContent = (hs.status || (who + " 在场")) + " — " + (hs.detail || "可调节姿态、垫好坐垫或陪 " + pron + " 出门散步。");

    actEl.innerHTML =
      '<button class="v05-pill-btn ' + (curPose === "standing" ? "active" : "") + '" type="button" id="v05PoseStand">站立</button>' +
      '<button class="v05-pill-btn ' + (curPose === "seated" ? "active" : "") + '" type="button" id="v05PoseSit">坐下</button>' +
      '<button class="v05-pill-btn ' + (curPose === "lying" ? "active" : "") + '" type="button" id="v05PoseLie">躺下</button>' +
      '<button class="v05-pill-btn primary" type="button" id="v05OfferCushion">垫好坐垫</button>' +
      '<button class="v05-pill-btn" type="button" id="v05BodyCareWarmPad">递温水袋</button>' +
      '<button class="v05-pill-btn" type="button" id="v05GoStreetWalk">陪 ' + safeEsc(pron) + ' 门外散步</button>' +
      '<button class="v05-pill-btn" type="button" id="v05CshOpenSomatic">体感与挂衣架细项</button>';

    bindClick("v05PoseStand", () => doPoseChange("standing"));
    bindClick("v05PoseSit", () => doPoseChange("seated"));
    bindClick("v05PoseLie", () => doPoseChange("lying"));
    bindClick("v05OfferCushion", () => postSomaticCare("offer", "cushion", "floor_cushion", "hand_side", "已垫好坐垫"));
    bindClick("v05BodyCareWarmPad", () => postComposableCare(1, "已顺手递上温水袋"));
    bindClick("v05GoStreetWalk", () => switchStageTab("street"));
    bindClick("v05CshOpenSomatic", () => window.v05OpenMappedDrawer("homeSomaticDrawer"));
    appendSpotProvenance(metaEl, "cushion");
  }

  function bindClick(id, fn) {
    const el = $(id);
    if (el) el.addEventListener("click", fn);
  }

  async function doPoseChange(pose) {
    if (typeof window.doWorldAction === "function") {
      await window.doWorldAction("POSE", { pose: pose });
      loadStageSnapshot(true);
    }
  }

  function v09IsCupOccupiedConflict(respOrErr) {
    if (!respOrErr || typeof respOrErr !== "object") return false;
    const p = (respOrErr.payload && typeof respOrErr.payload === "object") ? respOrErr.payload : null;
    const rc = String(respOrErr.reason_code || (p && p.reason_code) || respOrErr.reason || (p && p.reason) || "").trim().toUpperCase();
    if (rc === "CUP_OCCUPIED_BY_STATIONERY") return true;
    if (Number(respOrErr.http_status) === 409) {
      const msg = String(respOrErr.message || rc || "").toUpperCase();
      if (msg.indexOf("CUP_OCCUPIED_BY_STATIONERY") >= 0) return true;
    }
    return false;
  }

  function v09CupOccupiedCopy(respOrErr) {
    const fallback = v09ContainmentReasonCN("CUP_OCCUPIED_BY_STATIONERY");
    if (!respOrErr || typeof respOrErr !== "object") return fallback;
    const p = (respOrErr.payload && typeof respOrErr.payload === "object") ? respOrErr.payload : respOrErr;
    const candidates = [p.remedy_hint_cn, p.reason_cn, p.detail, p.reason];
    for (let i = 0; i < candidates.length; i++) {
      const s = String(candidates[i] || "").trim();
      if (s && s.toUpperCase() !== "CUP_OCCUPIED_BY_STATIONERY") return s;
    }
    return fallback;
  }

  function v09ShowCupOccupiedGuide(respOrErr, retryOpts) {
    const msg = v09CupOccupiedCopy(respOrErr);
    toast(msg);
    const opts = retryOpts || {};
    const kind = opts.kind || "warm_water";
    const position = opts.position || "hand_side";
    const onApplied = typeof opts.onApplied === "function" ? opts.onApplied : null;

    let guide = $("v09CupOccupiedGuide");
    if (!guide) {
      const strip = $("v09Room03Strip");
      const deskCard = $("v09DeskContainersCard");
      const spotExtra = $("v05SpotExtra");
      const anchor = strip || deskCard || spotExtra;
      if (!anchor || !anchor.parentNode) return;
      guide = document.createElement("div");
      guide.id = "v09CupOccupiedGuide";
      guide.className = "v09-cup-occupied-guide";
      guide.setAttribute("role", "status");
      guide.setAttribute("aria-live", "polite");
      guide.style.margin = "4px 0 6px";
      guide.style.padding = "7px 10px";
      guide.style.borderRadius = "10px";
      guide.style.background = "var(--row-bg)";
      guide.style.border = "1px solid var(--line)";
      guide.style.display = "flex";
      guide.style.alignItems = "center";
      guide.style.gap = "8px";
      guide.style.flexWrap = "wrap";
      guide.style.fontSize = "12px";
      guide.style.color = "var(--fg-2)";
      anchor.parentNode.insertBefore(guide, anchor.nextSibling);
    }

    guide.hidden = false;
    guide.innerHTML =
      '<span class="v09-cup-guide-text">' + safeEsc(msg) + '</span>' +
      '<button class="v09-dcc-btn" data-primary="1" type="button" data-v09-cup-act="spare-cup">换备用空杯倒水</button>' +
      '<button class="v09-dcc-btn" type="button" data-v09-cup-act="goto-desk">去书桌腾笔</button>' +
      '<button class="v09-dcc-btn" type="button" data-v09-cup-act="dismiss">先放着</button>';

    const spareBtn = guide.querySelector('[data-v09-cup-act="spare-cup"]');
    if (spareBtn) {
      spareBtn.addEventListener("click", async () => {
        spareBtn.disabled = true;
        try {
          const r = await jpost("/api/v07/somatic-comfort", {
            op: "offer",
            slot: "drink",
            kind: kind,
            position: position,
            use_spare_cup: true
          });
          if (r && r.ok) {
            guide.hidden = true;
            toast("已换只空杯把温水轻轻放好", "ok");
            if (onApplied) await onApplied();
            await loadStageSnapshot(true);
            loadV09Room03Strip(true);
          } else {
            toast((r && (r.reason_cn || r.reason)) || "备用空杯这会儿没能递上，先放着也没关系");
          }
        } catch (e) {
          toast("换备用空杯时没能连通，稍后再试");
        } finally {
          spareBtn.disabled = false;
        }
      });
    }
    const deskBtn = guide.querySelector('[data-v09-cup-act="goto-desk"]');
    if (deskBtn) {
      deskBtn.addEventListener("click", () => {
        guide.hidden = true;
        const card = $("v09DeskContainersCard");
        if (card) {
          card.open = true;
          if (typeof card.scrollIntoView === "function") {
            try { card.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch (_e) {}
          }
        }
        v09LoadLiving(true);
      });
    }
    const dismissBtn = guide.querySelector('[data-v09-cup-act="dismiss"]');
    if (dismissBtn) {
      dismissBtn.addEventListener("click", () => { guide.hidden = true; });
    }
  }

  async function postSomaticCare(op, slot, kind, position, okMsg) {
    try {
      const r = await jpost("/api/v07/somatic-comfort", { op, slot, kind, position });
      if (r && r.ok) {
        const guide = $("v09CupOccupiedGuide");
        if (guide) guide.hidden = true;
        if (slot === "drink") emitRoomPresenceEcho("warm_drink", { kind: kind });
        else if (slot === "cushion") emitRoomPresenceEcho("cushion_comfort", { kind: kind });
        toast(okMsg, "ok");
        await loadStageSnapshot(true);
      } else if (v09IsCupOccupiedConflict(r)) {
        v09ShowCupOccupiedGuide(r, { kind: kind, position: position });
      } else {
        toast((r && r.reason) || "当前暂不方便放这份照料");
      }
    } catch (e) {
      if (v09IsCupOccupiedConflict(e)) {
        v09ShowCupOccupiedGuide(e, { kind: kind, position: position });
        return;
      }
      toast("操作失败：" + (e.message || e));
    }
  }

  async function postStanceAction(payload, okMsg) {
    try {
      const r = await jpost("/api/v07/stance-containment", payload);
      if (r && r.ok) {
        if (payload && payload.op === "copresence" && payload.mode === "quiet_parallel") {
          emitRoomPresenceEcho("quiet_company");
        } else if (payload && payload.op === "eat_snack") {
          emitRoomPresenceEcho("meal_treat");
        }
        toast(okMsg, "ok");
        await loadPopoverExtras("desk");
        await loadStageSnapshot(true);
      } else {
        toast((r && r.reason) || "未能更新书桌状态");
      }
    } catch (e) { toast("操作失败：" + (e.message || e)); }
  }

  async function postLivingTrace(payload, okMsg) {
    try {
      const r = await jpost("/api/v08/living-traces", payload);
      if (r && r.ok) {
        if (payload && payload.action === "adjust_microzone_comfort") {
          if (payload.window_state === "closed") emitRoomPresenceEcho("window_close");
          else if (payload.window_state === "ajar" || payload.window_state === "open") emitRoomPresenceEcho("window_open");
          else if (payload.lamp_on != null) emitRoomPresenceEcho("lamp_toggle");
        } else if (payload && payload.action === "partner_bring_item") {
          emitRoomPresenceEcho("meal_treat", { treat: payload.label_cn || "" });
        }
        toast(okMsg, "ok");
        await loadStageSnapshot(true);
        return true;
      }
      toast((r && r.reason) || "操作未完成");
      return false;
    } catch (e) {
      toast("操作失败：" + (e.message || e));
      return false;
    }
  }

  async function postAdultAction(payload, okMsg) {
    try {
      const r = await jpost("/api/v07/adult-intimacy", payload);
      if (r && r.ok) {
        toast(okMsg, "ok");
        await loadPopoverExtras("bed");
      } else {
        toast((r && r.reason) || "操作未完成");
      }
    } catch (e) { toast("操作失败：" + (e.message || e)); }
  }

  async function postComposableCare(choice, okMsg) {
    try {
      const r = await jpost("/api/v08/composable-body", { action: "offer_ordinary_body_care", choice: choice });
      if (r && r.ok) {
        toast(okMsg, "ok");
      } else {
        toast((r && r.reason) || "操作未完成");
      }
    } catch (e) { toast("操作失败：" + (e.message || e)); }
  }

  function renderStreetStage() {
    const track = $("v05RouteTrack");
    const stTitle = $("v05StreetSpotTitle") || $("v05StreetTitle");
    const stDesc = $("v05StreetSpotDesc") || $("v05StreetDesc");
    const stMeta = $("v05StreetSpotMeta");
    const stActs = $("v05StreetActions");
    if (!track || !stTitle || !stDesc || !stActs) return;

    const st = (stageSnap && stageSnap.stage) || {};
    const loc = st.location || {};
    const who = idName();
    const pron = idPron();

    const vw = (typeof window !== "undefined" && window.NyairoVirtualWorld) ? window.NyairoVirtualWorld : null;
    const activePkg = (typeof window !== "undefined" && window.cachedWorldPkg) || null;
    latestStageWData = (typeof window !== "undefined" && window.cachedV05 && window.cachedV05.world && window.cachedV05.world.data) || latestStageWData || null;
    const wData = latestStageWData;
    const liveStateForStreet = (vw && typeof vw.getCachedLiveState === "function" && vw.getCachedLiveState()) || latestLivingTownData;
    const liveLt = (liveStateForStreet && liveStateForStreet.livingTown) || liveStateForStreet || {};
    const cleanVeg = txt => (vw && typeof vw.sanitizeVegText === "function") ? vw.sanitizeVegText(txt) : String(txt == null ? "" : txt);

    const nb = neighborhoodState || {};
    const mc = (liveLt.season_solar && liveLt.season_solar.microclimate) || {};
    const effWeather = String(
      nb.weather ||
      mc.weather_condition ||
      mc.weather ||
      (st.weather && st.weather.weather) ||
      latestStreetWeather ||
      ""
    );
    if (effWeather) latestStreetWeather = effWeather;

    const rawPlaces = (wData && wData.destinations && Array.isArray(wData.destinations.places) && wData.destinations.places.length)
      ? wData.destinations.places
      : ((activePkg && activePkg.topology && Array.isArray(activePkg.topology.locations) && activePkg.topology.locations.length)
          ? activePkg.topology.locations.map(l => ({
              place_id: l.location_id,
              name: l.name,
              reachable: true
            }))
          : []);
    const curPlaceId = (wData && wData.location && wData.location.place_id) || loc.place_id || "home";

    const places = rawPlaces.length
      ? rawPlaces.slice(0, 8)
      : [
          { place_id: "home", name: "家里与门前小院", reachable: true },
          { place_id: "convenience_store", name: "街角便利店", reachable: true },
          { place_id: "bookstore", name: "旧书店", reachable: true },
          { place_id: "cafe", name: "街角咖啡屋", reachable: true }
        ];

    const formatStopLabel = (pid, rawName) => {
      if (vw && typeof vw.safePlaceLabel === "function") {
        const byId = vw.safePlaceLabel(pid, activePkg, liveStateForStreet);
        if (byId && byId !== "镇上街角" && byId !== "街区一角") return byId;
        if (rawName && !activePkg) {
          const byName = vw.safePlaceLabel(rawName, activePkg, liveStateForStreet);
          if (byName && byName !== "镇上街角") return byName;
        }
        return byId || "镇上街角";
      }
      return String(rawName || pid || "镇上街角");
    };

    if (!selectedStreetStop || !places.some(p => (p.place_id || p.id || p.location_id) === selectedStreetStop)) {
      selectedStreetStop = places.some(p => (p.place_id || p.id || p.location_id) === curPlaceId)
        ? curPlaceId
        : ((places[0] && (places[0].place_id || places[0].id || places[0].location_id)) || curPlaceId);
    }

    track.innerHTML = places.map(p => {
      const pid = p.place_id || p.id || p.location_id || "";
      const stopLabel = formatStopLabel(pid, p.name);
      const isCur = pid === curPlaceId;
      const isSel = pid === selectedStreetStop;
      const hint = isCur ? (who + " 此刻在这") : (p.reachable !== false ? "沿街可达" : "漫步可达");
      return '<button class="v05-stop-node ' + (isSel ? "current" : "") + '" type="button" data-v05-stop="' + safeEsc(pid) + '">' +
        '<strong>' + safeEsc(stopLabel) + '</strong>' +
        '<small>' + safeEsc(hint) + '</small>' +
      '</button>';
    }).join("");

    track.querySelectorAll("[data-v05-stop]").forEach(btn => {
      btn.addEventListener("click", () => {
        const nextStop = btn.getAttribute("data-v05-stop") || "";
        if (!nextStop || nextStop === selectedStreetStop) return;
        selectedStreetStop = nextStop;
        renderStreetStage();
      });
    });

    const streetStageEl = $("v05StreetStage");
    if (streetStageEl && vw && typeof vw.renderStreetPromenadeCanvas === "function") {
      window.NyairoVirtualWorld.renderStreetPromenadeCanvas($("v05StreetStage"), {
        pkg: window.cachedWorldPkg,
        wData: latestStageWData,
        places,
        curPlaceId,
        selectedStop: selectedStreetStop,
        liveState: (window.NyairoVirtualWorld && window.NyairoVirtualWorld.getCachedLiveState()) || latestLivingTownData,
        weather: latestStreetWeather,
        onSelectStop: id => {
          selectedStreetStop = id;
          renderStreetStage();
        }
      });
    }

    const selObj = places.find(p => (p.place_id || p.id || p.location_id) === selectedStreetStop) || places[0];
    const selId = (selObj && (selObj.place_id || selObj.id || selObj.location_id)) || selectedStreetStop;
    const selName = formatStopLabel(selId, selObj && selObj.name);
    const isHere = selId === curPlaceId;
    const titleText = (isHere ? (who + " 当前停留在：") : "街区停靠点：") + selName;
    stTitle.textContent = titleText;
    const altTitle = $("v05StreetTitle");
    if (altTitle && altTitle !== stTitle) altTitle.textContent = titleText;

    const mappedSelSpot = (vw && typeof vw.mapPlaceToLivingSpot === "function")
      ? vw.mapPlaceToLivingSpot(selId, activePkg)
      : selId;
    const sMap = (liveLt.sound_scent_map && Array.isArray(liveLt.sound_scent_map.spots))
      ? liveLt.sound_scent_map.spots
      : (Array.isArray(liveLt.sound_scent_map) ? liveLt.sound_scent_map : []);
    const matchedSensory = sMap.find(sp => sp && (sp.spot_id === selId || sp.spot_id === mappedSelSpot)) || null;
    const ppLive = liveLt.partner_presence || {};
    const isCoWalking = Boolean(liveLt.co_walking || ppLive.dual_walk || ppLive.presence_state === "co_walking");

    const res = nb.second_resident || {};
    const shelf = nb.concern_tinted_shelf || {};
    const descParts = [];
    if (latestStreetWeather) descParts.push("室外天气：" + weatherLabelCN(latestStreetWeather));
    if (isCoWalking) descParts.push("正与 " + who + " 并肩同行");
    if (res.name_cn && (selId.indexOf("cafe") >= 0 || mappedSelSpot === "bakery_corner" || selId === curPlaceId)) {
      descParts.push(cleanVeg(res.name_cn) + "（" + cleanVeg(res.role_cn || "街坊店主") + "）：" + cleanVeg(res.public_status_cn || "在柜台后"));
    }
    if (shelf.shelf_note_cn && (selId.indexOf("book") >= 0 || mappedSelSpot === "old_bookshop")) {
      descParts.push("书店展台：" + cleanVeg(shelf.shelf_note_cn));
    }
    if (matchedSensory && (matchedSensory.scent_cn || matchedSensory.sound_cn)) {
      descParts.push("闻到" + cleanVeg(matchedSensory.scent_cn || "微风清气").replace(/[。，；、\s]+$/, "") + " · 听到" + cleanVeg(matchedSensory.sound_cn || "安静街声").replace(/[。，；、\s]+$/, ""));
    }
    if (!descParts.length) {
      descParts.push("可以从院子晾晒、街角商店、书店展架或街巷散步里挑选日常去处，无强制打卡压力。");
    }
    const descText = descParts.join(" · ");
    stDesc.textContent = descText;
    const altDesc = $("v05StreetDesc");
    if (altDesc && altDesc !== stDesc) altDesc.textContent = descText;

    if (stMeta) {
      const rows = [];
      const cloths = nb.clothes || nb.drying_clothes || [];
      if (Array.isArray(cloths) && cloths.length > 0) {
        rows.push('<div class="v05-pop-row"><span><strong>院子晾晒</strong> · ' + safeEsc(cleanVeg(cloths[0].label_cn || "外套")) + '</span><span>' + safeEsc(cleanVeg(cloths[0].state_cn || formatStopLabel(cloths[0].spot_id || "", "") || "晾晒中")) + '</span></div>');
      }
      const fal = liveLt.ferry_and_lamps || {};
      if (fal.ferry_timetable && fal.ferry_timetable.status_note_cn) {
        rows.push('<div class="v05-pop-row"><span><strong>渡轮与街灯</strong></span><span>' + safeEsc(cleanVeg(fal.ferry_timetable.status_note_cn)) + '</span></div>');
      }
      const kit = liveLt.alley_kitten || {};
      if (kit.last_seen_spot || kit.nickname) {
        const kitSpotLbl = kit.last_seen_spot ? formatStopLabel(kit.last_seen_spot, "") : "街角屋檐下";
        rows.push('<div class="v05-pop-row"><span><strong>巷口小猫</strong> · ' + safeEsc(cleanVeg(kit.nickname || "街坊小猫")) + '</span><span>' + safeEsc(kitSpotLbl) + '</span></div>');
      }
      const npcList = Array.isArray(liveLt.npcs) && liveLt.npcs.length ? liveLt.npcs : (Array.isArray(liveLt.regulars) ? liveLt.regulars : []);
      if (npcList.length > 0) {
        const firstNpc = npcList[0] || {};
        const npcName = cleanVeg(firstNpc.name_cn || firstNpc.name || "街坊熟人");
        const npcSpot = firstNpc.spot_id || firstNpc.place_id ? formatStopLabel(firstNpc.spot_id || firstNpc.place_id, "") : "沿街日常";
        rows.push('<div class="v05-pop-row"><span><strong>街坊动态</strong> · ' + safeEsc(npcName) + '</span><span>' + safeEsc(npcSpot) + '</span></div>');
      }
      const enc = encountersState || {};
      const imps = Array.isArray(enc.impressions) ? enc.impressions : [];
      if (imps.length > 0) {
        rows.push('<div class="v05-pop-row"><span><strong>街坊有限视野印象</strong></span><span>' + safeEsc(imps.length + " 条记录") + '</span></div>');
      }
      const tw = window.__nyairoV05Twists || null;
      if (tw && tw.diner_chalkboard) {
        rows.push('<div class="v05-pop-row"><span><strong>小食堂粉笔黑板</strong> · ' + safeEsc(cleanVeg(tw.diner_chalkboard.chalkboard_text || "")) + '</span><span>' + safeEsc(cleanVeg(tw.diner_chalkboard.milk_packaging || "")) + '</span></div>');
      }
      if (tw && tw.street_scene_cn) {
        rows.push('<div class="v05-pop-row"><span><strong>此刻街景剪影</strong></span><span>' + safeEsc(cleanVeg(tw.street_scene_cn)) + '</span></div>');
      }
      stMeta.innerHTML = rows.join("");
    }

    const canWalk = Boolean(selObj && selId && !isHere && !selObj.blocked);
    stActs.innerHTML =
      (canWalk ? '<button class="v05-pill-btn primary" type="button" id="v05StreetMoveBtn">陪 ' + safeEsc(pron) + ' 并肩走一段去「' + safeEsc(selName) + '」</button>' : "") +
      '<button class="v05-pill-btn" type="button" id="v05StreetPauseWait">在原地等两分钟</button>' +
      '<button class="v05-pill-btn" type="button" id="v05StreetWeatherClear">设街区晴天</button>' +
      '<button class="v05-pill-btn" type="button" id="v05StreetWeatherRain">设街区细雨</button>' +
      '<button class="v05-pill-btn" type="button" id="v05StreetOpenYard">院子晾晒与盆栽</button>' +
      '<button class="v05-pill-btn" type="button" id="v05StreetOpenPublic">旧书店与街坊店主</button>' +
      '<button class="v05-pill-btn" type="button" id="v05StreetOpenOuting">长椅、集市与共绘草图</button>' +
      '<button class="v05-pill-btn" type="button" id="v05StreetOpenEncounters">街坊听说与印象</button>' +
      '<button class="v05-pill-btn" type="button" id="v05StreetOpenFullMap">街区总图页</button>';

    bindClick("v05StreetMoveBtn", async () => {
      const destId = (selObj && (selObj.place_id || selObj.id)) || selId;
      const curVw = (typeof window !== "undefined" && window.NyairoVirtualWorld) ? window.NyairoVirtualWorld : null;
      const safeTargetSpot = (curVw && typeof curVw.resolveSafeBackendPlaceId === "function")
        ? curVw.resolveSafeBackendPlaceId(destId, window.cachedWorldPkg)
        : destId;
      const rainNow = String(latestStreetWeather || "").toLowerCase().indexOf("rain") >= 0 ||
        String(latestStreetWeather || "").toLowerCase().indexOf("drizzle") >= 0;

      if (safeTargetSpot) {
        try {
          await jpost("/api/v05/living-town", {
            action: "invite_walk_together",
            target_spot_id: safeTargetSpot,
            bringing_umbrella: rainNow
          });
        } catch (_e) {}
      }
      if (typeof window.doWorldAction === "function") {
        await window.doWorldAction("MOVE", {
          destination_location_id: destId,
          multi_hop: true
        }, selName);
      }
      if (curVw && typeof curVw.invalidateLiveState === "function") {
        curVw.invalidateLiveState();
      }
      emitLivingWorldUpdated({ source: "street_stage_internal", action: "invite_walk_together", destination_location_id: destId });
      await Promise.all([
        loadStreetExtras(true),
        loadStageSnapshot(true)
      ]);
      renderStreetStage();
    });
    bindClick("v05StreetPauseWait", async () => {
      const curVw = (typeof window !== "undefined" && window.NyairoVirtualWorld) ? window.NyairoVirtualWorld : null;
      const sensoryEl = $("v05StreetSensoryLine");
      const rawSensoryDom = sensoryEl ? String(sensoryEl.textContent || "").replace(/^驻足细听\s*·\s*/, "").trim() : "";
      const sensorySummary = matchedSensory
        ? ("闻到" + cleanVeg(matchedSensory.scent_cn || "微风清气").replace(/[。，；、\s]+$/, "") + "，听到" + cleanVeg(matchedSensory.sound_cn || "沿街轻响").replace(/[。，；、\s]+$/, ""))
        : (rawSensoryDom || ("微风拂过「" + selName + "」，沿街光影安静柔和"));

      if (sensoryEl) {
        sensoryEl.textContent = "驻足细听 · " + sensorySummary;
        if (sensoryEl.classList && typeof sensoryEl.classList.add === "function") {
          sensoryEl.classList.add("is-highlighted");
        }
        if (typeof sensoryEl.setAttribute === "function") {
          sensoryEl.setAttribute("data-sensory-active", "1");
        }
        if (sensoryEl.style) {
          sensoryEl.style.borderColor = "var(--v05-accent, #7da6db)";
        }
        if (streetSensoryHighlightTimer) clearTimeout(streetSensoryHighlightTimer);
        streetSensoryHighlightTimer = setTimeout(() => {
          if (sensoryEl.classList && typeof sensoryEl.classList.remove === "function") {
            sensoryEl.classList.remove("is-highlighted");
          }
          if (typeof sensoryEl.removeAttribute === "function") {
            sensoryEl.removeAttribute("data-sensory-active");
          }
          if (sensoryEl.style) {
            sensoryEl.style.borderColor = "";
          }
        }, 2600);
      }

      const isOutdoorThirdSpace = selId !== "home" && mappedSelSpot !== "home";
      if (isOutdoorThirdSpace) {
        const safeSpotId = (curVw && typeof curVw.resolveSafeBackendPlaceId === "function")
          ? curVw.resolveSafeBackendPlaceId(selId, window.cachedWorldPkg)
          : selId;
        if (safeSpotId && safeSpotId !== "home") {
          try {
            const res = await jpost("/api/v05/living-town", {
              action: "visit_third_space",
              spot_id: safeSpotId,
              note_cn: ("在「" + selName + "」停步驻足：" + sensorySummary).slice(0, 64)
            });
            if (res && res.ok !== false) {
              if (curVw && typeof curVw.invalidateLiveState === "function") {
                curVw.invalidateLiveState();
              }
              emitLivingWorldUpdated({ source: "street_stage_internal", action: "visit_third_space", spot_id: safeSpotId });
              loadStreetExtras(true);
            }
          } catch (_e) {}
        }
      }

      const feedbackText = "在「" + selName + "」停步等两分钟 · " + sensorySummary;
      stDesc.textContent = feedbackText;
      if (altDesc && altDesc !== stDesc) altDesc.textContent = feedbackText;
      toast(feedbackText, "ok");

      const talkInp = $("v05TalkInput");
      const hasDraft = Boolean(talkInp && String(talkInp.value || "").trim());
      if (!hasDraft && typeof window.nyairoPrefillRoomChat === "function") {
        window.nyairoPrefillRoomChat("我们在「" + selName + "」边停下来等两分钟吧，" + sensorySummary + "。");
      }
    });
    bindClick("v05StreetWeatherClear", () => postNeighborhood({ op: "set_local_weather", weather: "clear", airflow: "medium" }, "街区已转为晴朗"));
    bindClick("v05StreetWeatherRain", () => postNeighborhood({ op: "set_local_weather", weather: "rain", airflow: "medium" }, "街区已转为落雨"));
    bindClick("v05StreetOpenYard", () => window.v05OpenMappedDrawer("homeV04YardDrawer"));
    bindClick("v05StreetOpenPublic", () => window.v05OpenMappedDrawer("homeV04PublicDrawer"));
    bindClick("v05StreetOpenOuting", () => window.v05OpenMappedDrawer("homeOutingDrawer"));
    bindClick("v05StreetOpenEncounters", () => window.v05OpenMappedDrawer("homeV03EncountersDrawer"));
    bindClick("v05StreetOpenFullMap", () => typeof window.navGo === "function" && window.navGo("world:map", "nav"));
    if (typeof window !== "undefined" && window.NyairoW46RoomStage && typeof window.NyairoW46RoomStage.appendStreetMeta === "function") {
      window.NyairoW46RoomStage.appendStreetMeta(stMeta, stActs);
    }
  }

  async function postNeighborhood(payload, okMsg) {
    try {
      const r = await jpost("/api/v07/v04-neighborhood", payload);
      if (r && r.ok) {
        toast(okMsg, "ok");
        await loadStreetExtras();
        await loadStageSnapshot(true);
      } else {
        toast((r && r.reason) || "未能更新街区状态");
      }
    } catch (e) { toast("操作失败：" + (e.message || e)); }
  }

  function renderHonestUXTopbarStrip() {
    const host = $("v02HonestUXTopbarStrip");
    const hux = window.__nyairoV02HonestUX;
    if (!host || !hux || typeof hux.renderProvenanceStrip !== "function") return;
    if (!hux.__nyairoStageStripWrapped && typeof hux.toggleChatlessReviewMode === "function") {
      hux.__nyairoStageStripWrapped = true;
      const origToggle = hux.toggleChatlessReviewMode;
      hux.toggleChatlessReviewMode = function () {
        const res = origToggle.apply(this, arguments);
        renderHonestUXTopbarStrip();
        document.dispatchEvent(new CustomEvent("nyairo:v02-honest-ux-updated", { detail: { doc: honestUXDoc, source: "toggle" } }));
        return res;
      };
    }
    const doc = honestUXDoc || { ok: false, unavailable: true, status: "unavailable" };
    hux.renderProvenanceStrip(host, doc);
  }

  async function syncHonestUXTopbarStrip(forceFetch) {
    const host = $("v02HonestUXTopbarStrip");
    const hux = window.__nyairoV02HonestUX;
    if (!host || !hux) return;
    if (!honestUXDoc) {
      renderHonestUXTopbarStrip();
    }
    if ((forceFetch || !honestUXDoc) && !honestUXFetching && typeof hux.fetchState === "function") {
      honestUXFetching = true;
      try {
        honestUXDoc = await hux.fetchState();
      } catch (e) {
        honestUXDoc = { ok: false, unavailable: true, status: "unavailable" };
      } finally {
        honestUXFetching = false;
      }
      renderHonestUXTopbarStrip();
      document.dispatchEvent(new CustomEvent("nyairo:v02-honest-ux-updated", { detail: { doc: honestUXDoc, source: "stage" } }));
    }
  }

  window.v02SyncHonestUXStrip = syncHonestUXTopbarStrip;

  async function loadStageSnapshot(force) {
    if (!$("v05RoomLiveStage")) return;
    try {
      const doc = await jget("/api/v05-stage/snapshot");
      if (doc && doc.ok) {
        stageSnap = doc;
        window.__nyairoV05StageSnap = doc;
        renderRoomCanvas();
        if (curStageTab === "street") renderStreetStage();
        if (doc.online && (!cupSourcesLoadedOnce || force)) {
          cupSourcesLoadedOnce = true;
          loadCupVerificationSources();
        }
      }
    } catch (e) {}
    if (force) {
      loadPopoverExtras(selectedSpot);
      syncHonestUXTopbarStrip(true);
      refreshCoReadingState();
    }
  }

  window.loadV05StageSnapshot = loadStageSnapshot;

  window.NyairoRoofMicroscale = {
    getState: function () {
      const svg = $("v05RoomSvg");
      const beam = $("v05PassingWindowBeam");
      const cup = $("v05SillReunionCup");
      const radioSt = (window.NyairoAmbientSoundscape && typeof window.NyairoAmbientSoundscape.getRadioState === "function")
        ? window.NyairoAmbientSoundscape.getRadioState()
        : { freqMHz: 89.6, magicEyeLock: 1, tuningStaticConnected: false, buoyFreqMHz: null };
      const foldedIn = (auditLightingPreview && auditLightingPreview.sillPadFoldedIn != null)
        ? !!auditLightingPreview.sillPadFoldedIn
        : !!(padState && padState.folded_in);
      return {
        viewBox: svg ? (svg.getAttribute("viewBox") || "0 0 680 370") : "0 0 680 370",
        isPeepWindow: document.body.classList.contains("v05-peep-window"),
        effectiveLightSide: currentEffectiveLightSide,
        reflectionAlpha: currentReflectionAlpha,
        closedPaneSashW: currentClosedPaneSashW,
        radioFreqMHz: radioSt.freqMHz,
        magicEyeLock: radioSt.magicEyeLock,
        tuningStaticConnected: !!radioSt.tuningStaticConnected,
        buoyFreqMHz: radioSt.buoyFreqMHz != null ? radioSt.buoyFreqMHz : null,
        passingBeamDisplay: beam ? (beam.style.display || "none") : "none",
        waterRingStage: currentWaterRingStage,
        sillCupVisible: cup ? (cup.style.display !== "none") : false,
        sillPadFoldedIn: foldedIn,
        bedtimeDimActive: currentBedtimeDimActive,
        coReadingStacks: {
          hL: currentBookStacks.hL,
          hR: currentBookStacks.hR,
          leftTabs: currentBookStacks.leftTabs,
          rightTabs: currentBookStacks.rightTabs
        }
      };
    },
    setRadioFrequency: function (mhz) {
      setRadioFrequencyUI(mhz);
      return window.NyairoRoofMicroscale.getState();
    },
    triggerPassingBeam: function () {
      return triggerPassingWindowBeam();
    },
    previewLightingForAudit: function (opts) {
      if (!opts || opts.reset) {
        auditLightingPreview = null;
        if (window.NyairoAmbientSoundscape) {
          const st0 = (stageSnap && stageSnap.stage) || {};
          const w0 = st0.weather || {};
          window.NyairoAmbientSoundscape.syncEnvironment(w0.weather || "clear", w0.window_state || "closed", getEffectiveSeasonState().season, "", null);
        }
      } else {
        auditLightingPreview = Object.assign({}, opts);
      }
      renderRoomCanvas();
      updateAudioFilter();
      renderBrassRadioVisual();
      return window.NyairoRoofMicroscale.getState();
    },
    previewNarrowZone: function (zone, opts) {
      auditPeepZone = (zone && PEEP_VIEWBOX_MAP[zone]) ? zone : "";
      syncPeepWindowLayout(!!(opts && opts.instant));
      return window.NyairoRoofMicroscale.getState();
    },
    refreshCoReading: function (overrideDoc) {
      return refreshCoReadingState(overrideDoc);
    },
    reloadRoofState: function () {
      return loadRoofAndPadState();
    },
    triggerReunionFocus: function () {
      return triggerReunionFocusSettle();
    }
  };

  let v09Room03LastFetchAt = 0;
  let v09Room03InFlight = false;

  function v09DeskPresenceLabel(presence) {
    if (!presence || typeof presence !== "object") return "";
    const direct = presence.co_presence_cn || presence.status_cn || presence.presence_cn ||
      presence.mode_cn || presence.summary_cn || "";
    if (direct && !/^[a-z0-9_:-]+$/i.test(String(direct))) return String(direct);
    const raw = String(presence.door_status || presence.status || presence.mode || presence.presence || "").toUpperCase();
    const map = {
      PRESENT: "同桌在座", SEATED: "同桌在座", FOCUSED: "在书桌边安静做事",
      FOCUS: "在书桌边安静做事", AWAY: "暂时离开桌边", ABSENT: "此刻不在桌边", OUT: "出门走走"
    };
    return map[raw] || "";
  }

  function v09Room03BadgeHtml(label, drawerId) {
    if (drawerId) {
      return '<button class="v09-room03-badge" type="button" data-v09-room03-open="' +
        safeEsc(drawerId) + '">' + safeEsc(label) + '</button>';
    }
    return '<span class="v09-room03-badge">' + safeEsc(label) + '</span>';
  }

  function renderV09Room03Strip(desk, som, hearth, enc) {
    const strip = $("v09Room03Strip");
    const host = $("v09Room03StripInner");
    if (!strip || !host) return;

    const deskOk = !!(desk && desk.ok && desk.supported !== false && desk.presence);
    const somOk = !!(som && som.ok && som.supported !== false);
    const hearthOk = !!(hearth && hearth.ok && hearth.supported !== false);
    const encOk = !!(enc && enc.ok && !enc.unavailable);
    if (!deskOk && !somOk && !hearthOk && !encOk) {
      strip.hidden = true;
      host.innerHTML = "";
      return;
    }

    const badges = [];
    if (deskOk) {
      const lbl = v09DeskPresenceLabel(desk.presence) || "书桌边安静相伴";
      badges.push(v09Room03BadgeHtml(lbl, "homeStanceDeskDrawer"));
    }
    if (somOk) {
      const care = som.care || {};
      const drk = care.drink || null;
      const csh = care.cushion || null;
      if (drk && drk.state && drk.state !== "withdrawn" && drk.state !== "stowed") {
        const dName = drk.kind === "hot_tea" ? "热茶" : "温水";
        const stTxt = drk.state === "consumed" ? "已喝完" : (drk.state === "taken" ? "已拿在手里" : "已放在手边");
        badges.push(v09Room03BadgeHtml(dName + stTxt, "homeSomaticDrawer"));
      } else if (csh && csh.state === "in_use" && csh.support_active) {
        badges.push(v09Room03BadgeHtml("坐垫支撑中", "homeSomaticDrawer"));
      }
      const needs = ((som.somatic || {}).body || {}).needs || {};
      if (needs.thirst && needs.thirst !== "none" && !(drk && drk.state && drk.state !== "withdrawn" && drk.state !== "stowed")) {
        badges.push(v09Room03BadgeHtml("有点想喝水", "homeSomaticDrawer"));
      }
    }
    if (hearthOk) {
      const recipes = Array.isArray((hearth.recipes || {}).items) ? hearth.recipes.items
        : (Array.isArray((hearth.recipes || {}).recipes) ? hearth.recipes.recipes : []);
      const plans = Array.isArray((hearth.plans || {}).tentative_plans) ? hearth.plans.tentative_plans
        : (Array.isArray((hearth.plans || {}).items) ? hearth.plans.items : []);
      if (recipes.length) badges.push(v09Room03BadgeHtml("厨房备着 " + recipes.length + " 道家常", "homeHearthDrawer"));
      if (plans.length) badges.push(v09Room03BadgeHtml("待定小约定 " + plans.length + " 项", "homeHearthDrawer"));
    }
    if (encOk) {
      const data = enc.data || enc.v03_encounters || {};
      const encs = Array.isArray(data.encounters) ? data.encounters
        : (Array.isArray((data.encounters || {}).items) ? data.encounters.items : []);
      if (encs.length) badges.push(v09Room03BadgeHtml("街坊偶遇 " + encs.length + " 次", "homeV03EncountersDrawer"));
    }

    // Wave39: cowork wrap sheet badge
    const v09Stage = window.stageSnap || {};
    const v39HomeCraft = (v09Stage && v09Stage.home_craft) || {};
    if (v39HomeCraft.cowork_wrap_sheet_active) {
      const topic = String(v39HomeCraft.cowork_wrap_sheet_topic_cn || "").trim();
      badges.push(v09Room03BadgeHtml(topic ? "共读小结: " + topic.substring(0, 10) : "共读小结存档", "homeHomeCraftDrawer"));
    }
    if (v39HomeCraft.folded_slip_tucked) {
      const slipNote = String(v39HomeCraft.folded_slip_note_cn || "").trim();
      badges.push(v09Room03BadgeHtml(slipNote ? "笔筒折纸: " + slipNote.substring(0, 8) : "笔筒里有折纸条", "homeHomeCraftDrawer"));
    }
    if (v39HomeCraft.special_day_keepsake_title) {
      const kTitle = String(v39HomeCraft.special_day_keepsake_title).trim();
      badges.push(v09Room03BadgeHtml(kTitle.substring(0, 12) + " (纪念)", "homeHomeCraftDrawer"));
    }

        const quietLine = badges.length ? "" : '<span class="v09-room03-quiet">屋里这会儿很安静，不打扰</span>';
    host.innerHTML = quietLine + badges.join("") +
      '<button class="v09-room03-action" type="button" id="btnV39TiebreakerLot">撕票不算</button>' +
      '<button class="v09-room03-action" type="button" id="btnV39SanctionedMessyDay">今天窝着歇一天（免收拾）</button>' +
      '<button class="v09-room03-action" type="button" id="btnV39PatSofaCushion">拍拍沙发靠垫找小物件</button>' +
      '<button class="v09-room03-action" type="button" id="btnV09Room03WarmWater">顺手递杯温水</button>';
    strip.hidden = false;

    const waterBtn = $("btnV09Room03WarmWater");
    if (waterBtn) {
      waterBtn.addEventListener("click", async () => {
        waterBtn.disabled = true;
        try {
          const r = await (typeof jpost === "function"
            ? jpost("/api/v07/somatic-comfort", { op: "offer", slot: "drink", kind: "warm_water", position: "hand_side" })
            : Promise.resolve(null));
          if (r && r.ok) {
            const guide = $("v09CupOccupiedGuide");
            if (guide) guide.hidden = true;
            toast("温水已经轻轻放下，喝不喝都行", "ok");
            loadV09Room03Strip(true);
          } else if (v09IsCupOccupiedConflict(r)) {
            v09ShowCupOccupiedGuide(r, {
              kind: "warm_water",
              position: "hand_side",
              onApplied: () => loadV09Room03Strip(true)
            });
          } else {
            toast((r && (r.reason_cn || r.reason)) || "这会儿没能递上，先放着也没关系");
          }
        } catch (e) {
          if (v09IsCupOccupiedConflict(e)) {
            v09ShowCupOccupiedGuide(e, {
              kind: "warm_water",
              position: "hand_side",
              onApplied: () => loadV09Room03Strip(true)
            });
          } else {
            toast("这会儿没能递上，先放着也没关系");
          }
        } finally {
          waterBtn.disabled = false;
        }
      });
    }
    const tiebreakerBtn = $("btnV39TiebreakerLot");
    if (tiebreakerBtn) {
      tiebreakerBtn.addEventListener("click", async () => {
        tiebreakerBtn.disabled = true;
        try {
          const r = typeof jpost === "function"
            ? await jpost("/api/v07/v04-elastic-play", { op: "tear_tiebreaker_lot", lot_id: "last" })
            : null;
          if (r && r.ok) toast("撕票结果已记录", "ok");
          else toast((r && (r.reason || r.reason_code)) || "暂无活跃的抽签票，先用抽签功能生成一张");
        } catch (e) { toast("操作未完成"); } finally { tiebreakerBtn.disabled = false; }
      });
    }
    const messyDayBtn = $("btnV39SanctionedMessyDay");
    if (messyDayBtn) {
      messyDayBtn.addEventListener("click", async () => {
        messyDayBtn.disabled = true;
        try {
          const today = new Date();
          const ld = today.getFullYear() + "-" + String(today.getMonth() + 1).padStart(2, "0") + "-" + String(today.getDate()).padStart(2, "0");
          const r = typeof jpost === "function"
            ? await jpost("/api/v07/somatic-comfort", { op: "declare_sanctioned_messy_day", local_date: ld, note_cn: "今天窝着歇一天，免收拾。" })
            : null;
          if (r && r.ok) toast("今天免收拾宣告已记录", "ok");
          else toast((r && (r.reason || r.reason_code)) || "暂不支持，请稍后再试");
        } catch (e) { toast("操作未完成"); } finally { messyDayBtn.disabled = false; }
      });
    }
    const patSofaBtn = $("btnV39PatSofaCushion");
    if (patSofaBtn) {
      patSofaBtn.addEventListener("click", async () => {
        patSofaBtn.disabled = true;
        try {
          const r = typeof jpost === "function"
            ? await jpost("/api/v07/stance-containment", { op: "pat_sofa_cushion" })
            : null;
          if (r && r.ok) toast("拍拍沙发靠垫，小物件找到没有？", "ok");
          else toast((r && (r.reason || r.reason_code)) || "暂不支持");
        } catch (e) { toast("操作未完成"); } finally { patSofaBtn.disabled = false; }
      });
    }
        host.querySelectorAll("[data-v09-room03-open]").forEach(b => {
      b.addEventListener("click", () => {
        const target = b.getAttribute("data-v09-room03-open");
        if (target && typeof window.v05OpenMappedDrawer === "function") window.v05OpenMappedDrawer(target);
      });
    });
  }

  async function loadV09Room03Strip(force) {
    const strip = $("v09Room03Strip");
    if (!strip) return;
    const now = Date.now();
    if (!force && (now - v09Room03LastFetchAt < 20000)) return;
    if (v09Room03InFlight) return;
    v09Room03InFlight = true;
    v09Room03LastFetchAt = now;
    try {
      const [desk, som, hearth, enc] = await Promise.all([
        typeof jget === "function" ? jget("/api/v07/desk").catch(() => null) : Promise.resolve(null),
        typeof jget === "function" ? jget("/api/v07/somatic-comfort").catch(() => null) : Promise.resolve(null),
        typeof jget === "function" ? jget("/api/v07/home-hearth").catch(() => null) : Promise.resolve(null),
        typeof jget === "function" ? jget("/api/v08/v03-encounters").catch(() => null) : Promise.resolve(null)
      ]);
      renderV09Room03Strip(desk, som, hearth, enc);
    } catch (e) {
    } finally {
      v09Room03InFlight = false;
    }
  }
  window.v09LoadRoom03Strip = loadV09Room03Strip;

  // 0.3 房间晨昏光层 · 在场小人 · 书桌收纳与小物件
  let v09ContainmentDoc = null;
  let v09EmbodiedDoc = null;
  let v09LivingLastFetchAt = 0;
  let v09LivingInFlight = false;

  const V09_SPOT_ANCHORS = {
    desk:    { x: 410, y: 226, phrase: "书桌旁" },
    window:  { x: 296, y: 88,  phrase: "窗边" },
    sofa:    { x: 96,  y: 300, phrase: "沙发旁" },
    kitchen: { x: 632, y: 204, phrase: "厨房" },
    bed:     { x: 226, y: 96,  phrase: "床边" },
    entry:   { x: 96,  y: 168, phrase: "玄关" }
  };
  const V09_PLACE_LABELS = {
    study_desk: "书桌台面", desk: "书桌台面",
    window_sill: "窗台", bedside: "床边",
    hearth_table: "客厅小桌", living_table: "客厅小桌",
    entryway_shelf: "玄关架", entrance: "玄关架", kitchen: "厨房台面"
  };
  const V09_MOVE_TARGETS = [
    { id: "study_desk", label: "书桌台面" },
    { id: "window_sill", label: "窗台" },
    { id: "hearth_table", label: "客厅小桌" }
  ];
  const V09_PERIOD_DEFS = {
    morning:  { label: "晨光", beam: "#cfe2f6", beamOpacity: 0.42, tint: "#f2e2c4", tintOpacity: 0.10, pool: "#f4e3c2", poolOpacity: 0.22 },
    daylight: { label: "白日", beam: "#e6eef8", beamOpacity: 0.32, tint: "#dfe8f5", tintOpacity: 0.08, pool: "#e9eef5", poolOpacity: 0.14 },
    dusk:     { label: "暮色", beam: "#d9a877", beamOpacity: 0.30, tint: "#7a5b49", tintOpacity: 0.12, pool: "#d9a877", poolOpacity: 0.18 },
    night:    { label: "夜色", beam: "#8ea6c8", beamOpacity: 0.14, tint: "#1a2334", tintOpacity: 0.18, pool: "#7f97b8", poolOpacity: 0.08 }
  };

  function v09FirstString(obj, keys) {
    if (!obj || typeof obj !== "object") return "";
    for (let i = 0; i < keys.length; i++) {
      const v = obj[keys[i]];
      if (typeof v === "string" && v.trim()) return v.trim();
    }
    return "";
  }

  function v09Text(obj, keys) {
    return v09FirstString(obj, keys);
  }

  function v09HasCN(s) {
    return /[一-龥]/.test(String(s || ""));
  }

  function v09ClockHour() {
    const light = ((stageSnap && stageSnap.stage) || {}).lighting || {};
    const m = /^(\d{1,2}):(\d{2})/.exec(String(light.clock_hhmm || ""));
    if (m) return parseInt(m[1], 10) + (parseInt(m[2], 10) / 60);
    const d = new Date();
    return d.getHours() + d.getMinutes() / 60;
  }

  function v09DayPeriod() {
    const h = v09ClockHour();
    if (h >= 5 && h < 10) return "morning";
    if (h >= 10 && h < 16) return "daylight";
    if (h >= 16 && h < 19) return "dusk";
    return "night";
  }

  function renderRoomDaylight() {
    const def = V09_PERIOD_DEFS[v09DayPeriod()] || V09_PERIOD_DEFS.daylight;
    const beam = $("v09DlBeam");
    const tint = $("v09DlTint");
    const pool = $("v09DlPool");
    if (beam) {
      beam.setAttribute("fill", def.beam);
      beam.setAttribute("opacity", String(def.beamOpacity));
    }
    if (tint) {
      tint.setAttribute("fill", def.tint);
      tint.setAttribute("opacity", String(def.tintOpacity));
    }
    if (pool) {
      pool.setAttribute("fill", def.pool);
      pool.setAttribute("opacity", String(def.poolOpacity));
    }
  }

  function v09EmbodiedContact() {
    const doc = v09EmbodiedDoc || {};
    const data = doc.embodied_social || doc.data || {};
    return (data && data.embodied_contact) || {};
  }

  function v09StanceData() {
    const doc = v09ContainmentDoc || {};
    const base = doc.containment || doc.data || {};
    return (base && typeof base === "object") ? base : {};
  }

  function v09GroupFromStanceData(base) {
    if (!base || typeof base !== "object") return null;
    const group = base.object_containment || base.containment || base;
    if (!group || typeof group !== "object") return null;
    return {
      containers: Array.isArray(group.containers) ? group.containers : [],
      items: Array.isArray(group.items) ? group.items : [],
      raw: base
    };
  }

  function v09ContainmentGroup() {
    const doc = v09ContainmentDoc;
    if (!doc || doc.ok === false || doc.supported === false) return null;
    return v09GroupFromStanceData(v09StanceData());
  }

  function v09PartnerHere() {
    const pres = String(v09EmbodiedContact().partner_presence || "").toLowerCase();
    if (pres && pres !== "absent") return true;
    const sd = v09StanceData().shared_desk_table || {};
    const cop = sd.copresence || {};
    if (cop.active === true) return true;
    const status = String(cop.status || cop.state || "").toUpperCase();
    return !!(status && status !== "NONE" && status !== "ENDED" && status !== "EXITED" && status !== "IDLE");
  }

  function v09WarmDrinkActive() {
    const care = (somaticState && somaticState.care) || {};
    const drk = care && care.drink;
    if (!drk || typeof drk !== "object") return false;
    const stt = String(drk.state || "").toLowerCase();
    return !!stt && stt !== "withdrawn" && stt !== "stowed" && stt !== "consumed";
  }

  // v0.3 日常起居：把真实的吃饭、睡觉、上课、自习与洗漱映射到房间里的位置与旁白
  function v09DailyLivingDoc() {
    const doc = (typeof window !== "undefined") ? window.__nyairoDailyLivingState : null;
    if (!doc || typeof doc !== "object") return {};
    if (doc.data && typeof doc.data === "object") return doc.data;
    return doc;
  }

  function v09DailyLivingKind() {
    const doc = v09DailyLivingDoc();
    const act = (doc.current_activity && typeof doc.current_activity === "object") ? doc.current_activity : null;
    const atCampus = doc.at_campus === true || (act && act.at_campus === true);
    const prim = String((act && act.primitive) || "").toLowerCase().replace(/[\s-]+/g, "_");
    const rawVal = (act && (act.kind || act.label_cn)) || doc.activity_kind || (typeof doc.current_activity === "string" ? doc.current_activity : "") || doc.activity || doc.state || prim || "";
    const raw = String(rawVal).toLowerCase().replace(/[\s-]+/g, "_");
    if (!raw) {
      if (atCampus) return "in_class";
      return prim || "";
    }
    if (/^(in_class|attending_class|class|at_campus|campus|going_to_class)$/.test(raw)) return "in_class";
    if (/^(cooking_prep|prepare_meal|cooking|meal_prep)$/.test(raw)) return "cooking_prep";
    if (/^(evening_shower|shower|bathing)$/.test(raw)) return "evening_shower";
    if (/^(library_study|library|at_library)$/.test(raw)) return "library_study";
    if (/^(club_activity|club|club_workshop)$/.test(raw)) return "club_activity";
    if (/^(errand_outing|outing|errand)$/.test(raw)) return "errand_outing";
    if (/^(engaged_away|casual_away|focused_home|free_home|free_living)$/.test(raw)) return raw === "free_living" ? "free" : raw;
    if (/^(eating|meal|having_meal|breakfast|lunch|dinner)$/.test(raw)) return "eating";
    if (/^(studying|study|self_study|at_desk)$/.test(raw)) return "studying";
    if (/^(sleeping|sleep|in_bed|asleep)$/.test(raw)) return "sleeping";
    if (/^(afternoon_nap|napping|nap|resting)$/.test(raw)) return "afternoon_nap";
    if (/wash/.test(raw)) return /evening|night/.test(raw) ? "evening_wash" : "morning_wash";
    if (/图书/.test(raw)) return "library_study";
    if (/社团/.test(raw)) return "club_activity";
    if (/跑腿|采购/.test(raw)) return "errand_outing";
    if (/做饭|备饭|下厨/.test(raw)) return "cooking_prep";
    if (/洗澡|淋浴/.test(raw)) return "evening_shower";
    if (prim === "engaged_away" || prim === "casual_away" || prim === "focused_home") return prim;
    return "free";
  }

  function v09DailyLivingSpot(kind, fallback) {
    const act = v09DailyLivingAct();
    const zone = String(act.room_zone || "").trim();
    if (zone && V09_SPOT_ANCHORS[zone]) return zone;
    switch (kind) {
      case "sleeping":
      case "afternoon_nap": return "bed";
      case "cooking_prep":
      case "eating": return "kitchen";
      case "studying":
      case "focused_home": return "desk";
      case "evening_shower":
      case "morning_wash":
      case "evening_wash": return "entry";
      default: return fallback;
    }
  }

  function v09DailyLivingCourse() {
    const doc = v09DailyLivingDoc();
    const act = (doc.current_activity && typeof doc.current_activity === "object") ? doc.current_activity : {};
    return String(act.course_title || doc.course_title_cn || doc.course_title || doc.course_name_cn || "").trim();
  }

  function v09DailyLivingAct() {
    const doc = v09DailyLivingDoc();
    return (doc.current_activity && typeof doc.current_activity === "object") ? doc.current_activity : {};
  }

  function v09DailyLivingCaption(kind, away, partnerHere) {
    const act = v09DailyLivingAct();
    const dish = String(act.dish_cn || "").trim();
    const place = String(act.location_cn || "").trim();
    const title = String(act.title_cn || act.label_cn || "").trim();
    const detail = String(act.detail_cn || "").trim();
    if (kind === "in_class") {
      const course = v09DailyLivingCourse();
      return "出门在外 · 正在教学楼上课" + (course ? " · " + course : (place ? " · " + place : ""));
    }
    if (kind === "engaged_away" || kind === "casual_away") {
      if (detail) return "出门在外 · " + detail;
      return "出门在外 · " + (title || "忙自己的事") + (place && (!title || place.indexOf(title) < 0) ? ("（" + place + "）") : "");
    }
    if (kind === "focused_home") {
      if (detail) return detail;
      return "在" + (place || "书桌") + "专心忙「" + (title || "手头的事") + "」";
    }
    switch (kind) {
      case "sleeping":
        return title === "白天补觉" ? "白天补觉 · 盖着被子安静睡着了" : "盖着被子安静睡着了";
      case "afternoon_nap": return "午后小憩 · 盖着被子安静睡着了";
      case "eating": return "在" + (place || "餐桌") + "慢慢吃饭" + (dish ? " · " + dish : "");
      case "cooking_prep": return "在厨房准备餐食" + (dish ? " · " + dish : "");
      case "studying": return "在书桌边安静自习";
      case "library_study": return "在图书馆三楼安静自习";
      case "club_activity": return "在画室社团工坊忙社团的事";
      case "errand_outing": return "出门跑腿采购，沿街慢慢走";
      case "evening_shower": return "在洗手间洗热水澡，水声很轻";
      case "morning_wash": return title === "醒后洗漱" ? "在玄关洗漱，准备开始今天的工作与生活" : "在玄关洗漱，准备开始一天";
      case "evening_wash": return "在玄关洗漱，准备休息";
      default: return "";
    }
  }

  function v09ResolvePresence() {
    const st = (stageSnap && stageSnap.stage) || {};
    const loc = st.location || {};
    const spots = st.hotspots || {};
    const poseRaw = String(loc.pose || "").toLowerCase();
    const placeRaw = String(loc.place_id || "").toLowerCase();
    const pres = String(v09EmbodiedContact().partner_presence || "").toLowerCase();
    let spot = "";

    if (pres === "beside_at_desk") spot = "desk";
    else if (pres === "beside_on_sofa") spot = "sofa";
    else if (pres === "doorway_shoe_zone") spot = "entry";
    else if (pres === "bed_side_user") spot = "bed";

    if (!spot) {
      if (/kitchen|cook/.test(placeRaw)) spot = "kitchen";
      else if (/entrance|entry|door/.test(placeRaw)) spot = "entry";
      else if (/window|sill/.test(placeRaw)) spot = "window";
      else if (/bed|bedroom/.test(placeRaw)) spot = "bed";
      else if (/sofa|cushion|living/.test(placeRaw)) spot = "sofa";
      else if (/desk|study/.test(placeRaw)) spot = "desk";
    }
    if (!spot) {
      if (poseRaw === "lying" || poseRaw === "resting") spot = "bed";
      else if (poseRaw.indexOf("window") >= 0 || poseRaw.indexOf("sill") >= 0) spot = "window";
      else if (poseRaw === "standing") spot = "entry";
      else spot = "desk";
    }

    const stance = v09StanceData();
    let activity = v09Text(stance, ["primary_activity_cn", "activity_cn", "current_activity_cn"]);
    if (!v09HasCN(activity)) {
      const alt = v09Text(stance, ["current_activity", "primary_activity"]);
      if (v09HasCN(alt)) activity = alt;
    }
    if (!v09HasCN(activity)) {
      const cand = String((spots[spot] || {}).status || "");
      if (v09HasCN(cand) && cand !== "离线" && cand !== "未同步") activity = cand;
    }
    if (!v09HasCN(activity)) {
      const poseCN = String(loc.pose_cn || "");
      if (v09HasCN(poseCN) && poseCN !== "待连接") activity = poseCN;
    }
    if (!v09HasCN(activity)) activity = "安静待着";
    activity = truncateStr(activity, 10);

    spot = v09DailyLivingSpot(v09DailyLivingKind(), spot);
    return { spot: spot, activity: activity };
  }

  function v09RenderRoomLiving() {
    renderRoomDaylight();
    const pres = v09ResolvePresence();
    const anchor = V09_SPOT_ANCHORS[pres.spot] || V09_SPOT_ANCHORS.desk;
    const dlKind = v09DailyLivingKind();
    const dlDoc = v09DailyLivingDoc();
    const dlAct = (dlDoc.current_activity && typeof dlDoc.current_activity === "object") ? dlDoc.current_activity : {};
    const dlPrim = String(dlAct.primitive || "").trim();
    const away = !!(dlDoc.away_from_home || dlAct.away_from_home || dlDoc.at_campus || dlAct.at_campus ||
      dlPrim === "engaged_away" || dlPrim === "casual_away" ||
      dlKind === "in_class" || dlKind === "library_study" || dlKind === "club_activity" ||
      dlKind === "errand_outing" || dlKind === "engaged_away" || dlKind === "casual_away");
    const group = $("v09RoomSubjectPresence");
    if (group) {
      group.style.transform = "translate(" + anchor.x + "px," + anchor.y + "px)";
      group.style.opacity = away ? "0.25" : "1";
    }

    const campusBadge = $("v09RoomCampusBadge");
    if (campusBadge) campusBadge.style.display = away ? "" : "none";
    if (away) {
      const badgeText = $("v09RoomCampusBadgeText");
      if (badgeText) {
        const course = v09DailyLivingCourse();
        const place = String(dlAct.location_cn || "").trim();
        const title = String(dlAct.title_cn || dlAct.label_cn || "").trim();
        let badgeLine = "";
        if (dlKind === "library_study") {
          badgeLine = "在馆自习中 · " + (place || "图书馆三楼");
        } else if (dlKind === "club_activity") {
          badgeLine = "社团活动中 · " + (place || "画室社团工坊");
        } else if (dlKind === "errand_outing") {
          badgeLine = "出门采购中 · " + (place || "街角书街");
        } else if (dlKind === "in_class") {
          badgeLine = "外出上课中 · " + (course || place || dlDoc.place_cn || "教学楼");
        } else if (title || place) {
          badgeLine = (title || "出门在外") + (place ? " · " + place : " · 外面");
        } else {
          badgeLine = "出门在外 · 稍后回来";
        }
        badgeText.textContent = truncateStr(badgeLine, 16);
      }
    }

    const sleepDim = !!(dlAct.quiet_sleep || dlPrim === "sleeping" || dlPrim === "napping" ||
      dlKind === "sleeping" || dlKind === "afternoon_nap");
    const roomSvg = $("v05RoomSvg");
    // 清掉可能残留的行内 filter，柔暗交给 CSS 的 data-v09-sleep-dim 规则，
    // 这样睡前灯暗与灯绳全亮才有机会按优先级覆盖回来。
    if (roomSvg) roomSvg.style.filter = "";
    const sleepStage = $("v05RoomLiveStage");
    if (sleepStage) sleepStage.setAttribute("data-v09-sleep-dim", sleepDim ? "1" : "0");

    const partnerHere = v09PartnerHere();
    const badge = $("v09RoomPartnerBadge");
    if (badge) badge.style.display = (!away && partnerHere) ? "" : "none";
    const cup = $("v09RoomWarmCupIcon");
    if (cup) cup.style.display = (v09WarmDrinkActive() || dlKind === "eating" || dlKind === "cooking_prep") ? "" : "none";
    if (typeof window !== "undefined" && window.NyairoW46RoomStage && typeof window.NyairoW46RoomStage.syncMoonbeamAndCup === "function") {
      window.NyairoW46RoomStage.syncMoonbeamAndCup();
    }

    // Wave 7: 把雨天备伞与正在做饭/吃饭时的真实菜名轻轻透到玄关与小餐厨热区角标上。
    const stHotspots = ((stageSnap && stageSnap.stage) || {}).hotspots || {};
    const entBase = (stHotspots.entrance && stHotspots.entrance.detail) || "门牌与动态贴纸";
    const kitBase = (stHotspots.kitchen && stHotspots.kitchen.detail) || "空间余格与饮食";
    const woDoc = (dlDoc.weather_outfit && typeof dlDoc.weather_outfit === "object") ? dlDoc.weather_outfit : null;
    const umbrellaNeed = !!(woDoc && (woDoc.umbrella_needed === true || woDoc.need_umbrella === true || woDoc.umbrella === true));
    setSvgText("v05HsEntSub", truncateStr(umbrellaNeed ? "门口备好晴雨伞" : entBase, 11));
    const dlDish = String(dlAct.dish_cn || "").trim();
    const kitLiveSub = ((dlKind === "cooking_prep" || dlKind === "eating") && dlDish)
      ? ((dlKind === "cooking_prep" ? "备饭 · " : "正吃 · ") + dlDish)
      : kitBase;
    setSvgText("v05HsKitSub", truncateStr(kitLiveSub, 14));

    // Wave 9: 同步窗扇雨丝与左下角在场热区角标，外出或睡着时不留旧的「屋里 · 在场」。
    const dlRain = !!(umbrellaNeed || (woDoc && /雨/.test(String(woDoc.weather_cn || ""))));
    const rainLines = $("v05RainLines");
    if (rainLines && !(auditLightingPreview && auditLightingPreview.weather)) {
      const stWeatherLower = String(((stageSnap && stageSnap.stage && stageSnap.stage.weather) || {}).weather || "").toLowerCase();
      const stageRain = stWeatherLower.indexOf("rain") >= 0 || stWeatherLower.indexOf("drizzle") >= 0;
      rainLines.style.display = (stageRain || dlRain) ? "block" : "none";
    }
    const who = idName();
    const pron = idPron();
    const cshHs = stHotspots.cushion || {};
    if (away) {
      setSvgText("v05HsCshLabel", truncateStr(who + "：外出中", 10));
      let awaySub = "";
      const awayPlace = String(dlAct.location_cn || "").trim();
      const awayTitle = String(dlAct.title_cn || dlAct.label_cn || "").trim();
      if (dlKind === "in_class") {
        awaySub = "在" + (awayPlace || "教学楼") + "上课";
      } else if (dlKind === "library_study") {
        awaySub = "在图书馆三楼自习";
      } else if (dlKind === "club_activity") {
        awaySub = "在画室社团活动中";
      } else if (dlKind === "errand_outing") {
        awaySub = "出门跑腿采购中";
      } else if (awayTitle && awayPlace) {
        awaySub = awayPlace + " · " + awayTitle;
      } else {
        awaySub = awayPlace ? ("此刻在" + awayPlace) : (awayTitle || "出门在外稍后回");
      }
      setSvgText("v05HsCshSub", truncateStr(awaySub, 11));
    } else if (sleepDim) {
      setSvgText("v05HsCshLabel", truncateStr(who + "：屋里 · 休息中", 10));
      setSvgText("v05HsCshSub", "正安静睡着，轻手轻脚");
    } else {
      setSvgText("v05HsCshLabel", truncateStr(who + "：" + (cshHs.status || "在场"), 10));
      setSvgText("v05HsCshSub", truncateStr((pron + " · " + (cshHs.detail || "体感与姿态")), 11));
    }

    const cap = $("v09RoomPresenceCaption");
    if (cap) cap.setAttribute("data-v09-partner", partnerHere ? "1" : "0");
    const capText = $("v09RoomPresenceText");
    if (capText) {
      if (activeEchoText && activeEchoUntil > Date.now()) {
        capText.textContent = activeEchoText;
      } else {
        activeEchoText = "";
        activeEchoUntil = 0;
        const dlCaption = v09DailyLivingCaption(dlKind, away, partnerHere);
        if (dlCaption) {
          capText.textContent = dlCaption;
        } else {
          const period = (V09_PERIOD_DEFS[v09DayPeriod()] || {}).label || "此刻";
          capText.textContent = period + " · " + anchor.phrase + pres.activity + " · " +
            (partnerHere ? "你也在屋里" : "屋里这会儿很安静");
        }
      }
    }

    // 每次快照刷新房间之后，再把真实的日常起居状态轻轻同步回底部左侧的伴侣状态条，
    // 避免 /api/snapshot 的静态地点与姿态把刚写上的「正在吃饭 / 上课中」覆盖回旧文案。
    if (typeof window.__nyairoSyncSidebarFromDailyLiving === "function") {
      try { window.__nyairoSyncSidebarFromDailyLiving(); } catch (e) {}
    }
  }

  function scheduleRadioEcho() {
    if (radioEchoTimer) clearTimeout(radioEchoTimer);
    radioEchoTimer = setTimeout(() => {
      radioEchoTimer = 0;
      emitRoomPresenceEcho("radio_tune");
    }, 320);
  }

  function buildRoomEchoLine(actionKind, opts) {
    const who = idName() || "TA";
    const info = (opts && typeof opts === "object") ? opts : {};
    const dlDoc = v09DailyLivingDoc();
    const dlAct = (dlDoc.current_activity && typeof dlDoc.current_activity === "object") ? dlDoc.current_activity : {};
    const dlKind = v09DailyLivingKind();
    const dlPrim = String(dlAct.primitive || "").trim();
    const away = !!(dlDoc.away_from_home || dlAct.away_from_home || dlDoc.at_campus || dlAct.at_campus ||
      dlPrim === "engaged_away" || dlPrim === "casual_away" ||
      dlKind === "in_class" || dlKind === "library_study" || dlKind === "club_activity" ||
      dlKind === "errand_outing" || dlKind === "engaged_away" || dlKind === "casual_away");
    const sleepDim = !!(dlAct.quiet_sleep || dlPrim === "sleeping" || dlPrim === "napping" ||
      dlKind === "sleeping" || dlKind === "afternoon_nap");
    if (sleepDim) {
      return "屋里静悄悄的，这份心意轻轻留在桌边，没有吵醒安稳的呼吸。";
    }
    if (away && actionKind !== "first_move_in") {
      return "屋里这会儿没人，留下的心意安静待在桌边，等推门回来第一眼就能看见。";
    }
    const treat = String(info.treat || "").trim();
    const item = String(info.item || "").trim();
    const zone = String(info.zone || "").trim();
    if (actionKind === "warm_drink" || actionKind === "reunion_cup") {
      return who + " 听见杯底轻碰桌面的声音，抬眼朝这边弯了弯嘴角，把书页往旁边挪开一点。";
    }
    if (actionKind === "bring_meal_treat" || actionKind === "meal_treat") {
      return who + " 闻到刚放进屋的热乎香气，凑近瞧了一眼：" +
        (treat ? ("「是" + treat + "呀，正好趁热一起吃。」") : "「正好有点嘴馋，放这儿一起吃吧。」");
    }
    if (actionKind === "window_close") {
      return who + " 顺着窗扇合拢的轻响抬眼望了望东窗，肩头微微松了下来。";
    }
    if (actionKind === "window_open") {
      return who + " 迎着刚放进屋的微风轻眨了下眼，往椅背里舒展地靠了靠。";
    }
    if (actionKind === "lamp_toggle") {
      return "灯光柔和落下来时，" + who + " 顺着光影抬了抬眸，整间屋子的轮廓也安静下来。";
    }
    if (actionKind === "radio_tune") {
      return "黄铜旋钮擦过细碎波段声，" + who + " 往窗边收音机那边侧耳听了两秒。";
    }
    if (actionKind === "sill_note" || actionKind === "leave_sleep_note" || actionKind === "leave_return_note" || actionKind === "leave_outing_note") {
      return "折好的小纸条稳稳压在镇纸下，" + who + " 余光瞥见了，没急着拆开这份小默契。";
    }
    if (actionKind === "window_frost") {
      return "玻璃上慢慢浮出一行哈气字迹，" + who + " 盯着窗面看了好一会儿，指尖轻轻点在旁边。";
    }
    if (actionKind === "deliver_bag") {
      return "顺路捎回来的" + (item || "小物") + "安放到了" + (zone || "桌面") + "，" + who + " 走过来好奇地翻看了一眼。";
    }
    if (actionKind === "first_move_in") {
      return who + " 朝门口看过来，把桌角收拾出半边空位，像是已经准备好和你共处同一间小屋了。";
    }
    return who + " 往旁边让出半张书桌的位置，安安静静和你待在同一盏灯下。";
  }

  function emitRoomPresenceEcho(actionKind, opts) {
    if (typeof document === "undefined") return "";
    const msg = buildRoomEchoLine(actionKind, opts);
    if (!msg) return "";
    activeEchoText = msg;
    activeEchoUntil = Date.now() + 12000;
    const cap = $("v09RoomPresenceCaption");
    const capText = $("v09RoomPresenceText");
    if (capText) capText.textContent = msg;
    if (cap && cap.classList) {
      cap.classList.add("is-echo-pulse");
      setTimeout(() => {
        if (cap && cap.classList && Date.now() >= activeEchoUntil) {
          cap.classList.remove("is-echo-pulse");
        }
      }, 12200);
    }
    const indoor = $("v05IndoorStage");
    if (indoor && typeof document.createElement === "function") {
      let toastEl = $("v05RoomActionEchoToast");
      if (!toastEl) {
        toastEl = document.createElement("div");
        toastEl.id = "v05RoomActionEchoToast";
        toastEl.className = "v05-room-action-echo-toast";
        toastEl.setAttribute("role", "status");
        toastEl.setAttribute("aria-live", "polite");
        const popNode = $("v05SpotPopover");
        if (popNode && popNode.parentNode === indoor && typeof indoor.insertBefore === "function") {
          indoor.insertBefore(toastEl, popNode);
        } else {
          indoor.appendChild(toastEl);
        }
      }
      toastEl.textContent = msg;
      toastEl.hidden = false;
      if (roomEchoTimer) clearTimeout(roomEchoTimer);
      roomEchoTimer = setTimeout(() => {
        roomEchoTimer = 0;
        if (toastEl) toastEl.hidden = true;
        if (Date.now() >= activeEchoUntil) {
          activeEchoText = "";
          v09RenderRoomLiving();
        }
      }, 6800);
    }
    if (typeof window !== "undefined" && typeof window.nyairoAppendChatAmbientEcho === "function") {
      try { window.nyairoAppendChatAmbientEcho(msg, actionKind); } catch (_e) {}
    }
    return msg;
  }

  if (typeof window !== "undefined") {
    window.nyairoEmitRoomPresenceEcho = emitRoomPresenceEcho;
  }

  function v09ContainerLabel(c, idx) {
    return v09Text(c, ["label", "label_cn", "title", "title_cn", "name_cn", "name", "container_label", "summary"]) || ("收纳 " + (idx + 1));
  }

  function v09ContainerId(c, idx) {
    return v09FirstString(c, ["container_id", "id", "key", "uid"]) || ("v09c_" + idx);
  }

  function v09ItemLabel(it, idx) {
    return v09Text(it, ["label", "label_cn", "title", "title_cn", "name_cn", "name", "item_label", "summary"]) || ("小物 " + (idx + 1));
  }

  function v09ItemId(it, idx) {
    return v09FirstString(it, ["item_id", "id", "key", "uid"]) || ("v09i_" + idx);
  }

  function v09ItemContainerId(it) {
    return v09FirstString(it, ["container_id", "in_container_id", "inside_container_id", "parent_container_id", "belongs_to_container_id"]);
  }

  function v09PlaceLabel(obj) {
    const direct = v09Text(obj, ["place_label_cn", "place_label", "place_cn", "place_name_cn", "location_label"]);
    if (direct) return direct;
    const pid = v09FirstString(obj, ["place_id", "location", "place"]).toLowerCase();
    return V09_PLACE_LABELS[pid] || "";
  }

  function v09OpenLabel(raw) {
    if (raw === "open" || raw === "open_top") return "敞开";
    if (raw === "closed") return "合上";
    if (raw === "locked") return "锁着";
    return "";
  }

  function v09ItemsOfContainer(container, cid, allItems) {
    const inlineKeys = ["items", "contents", "contained_items"];
    for (let i = 0; i < inlineKeys.length; i++) {
      if (Array.isArray(container[inlineKeys[i]])) return container[inlineKeys[i]];
    }
    return allItems.filter(it => v09ItemContainerId(it) === cid);
  }

  function v09ItemRow(it, idx, cid) {
    const iid = v09ItemId(it, idx);
    const place = v09PlaceLabel(it);
    return '<li class="v09-dcc-item-row"><span>' + safeEsc(v09ItemLabel(it, idx)) + '</span>' +
      (place ? '<span class="v09-dcc-place">' + safeEsc(place) + '</span>' : '') +
      '<button class="v09-dcc-btn" type="button" data-v09-dcc-act="take" data-cid="' + safeEsc(cid) + '" data-iid="' + safeEsc(iid) + '">取出</button></li>';
  }

  function v09ContainerActions(cid, openRaw, placeId) {
    const nextOpen = (openRaw === "open" || openRaw === "open_top") ? "closed" : "open";
    return '<div class="v09-dcc-actions">' +
      '<button class="v09-dcc-btn" data-primary="1" type="button" data-v09-dcc-act="put" data-cid="' + safeEsc(cid) + '">放进小物</button>' +
      '<button class="v09-dcc-btn" type="button" data-v09-dcc-act="toggle" data-cid="' + safeEsc(cid) + '" data-next-open="' + nextOpen + '">开关盖</button>' +
      '<button class="v09-dcc-btn" type="button" data-v09-dcc-act="move" data-cid="' + safeEsc(cid) + '" data-place="' + safeEsc(placeId) + '">挪位置</button>' +
      '</div>' +
      '<div class="v09-dcc-inline" data-v09-dcc-inline="' + safeEsc(cid) + '" hidden>' +
        '<input type="text" maxlength="40" placeholder="要放进什么小物，例如：钢笔" aria-label="要放进收纳的小物名称">' +
        '<button class="v09-dcc-btn" data-primary="1" type="button" data-v09-dcc-act="put-confirm" data-cid="' + safeEsc(cid) + '">放进去</button>' +
        '<button class="v09-dcc-btn" type="button" data-v09-dcc-act="put-cancel" data-cid="' + safeEsc(cid) + '">取消</button>' +
      '</div>';
  }

  function v09ContainmentReasonCN(code, containerId) {
    const c = String(code || "").trim().toUpperCase();
    const cid = typeof containerId === "string"
      ? containerId.trim()
      : String((containerId && (containerId.container_id || containerId.cid)) || "").trim();
    if (c === "CUP_OCCUPIED_BY_STATIONERY") {
      return "这只水杯里正插着画笔，先把笔取出来，或者换只空杯再倒水吧";
    }
    if (c === "CONTAINER_CLOSED") return "收纳盖着，先打开盖子再放进去";
    if (c === "CONTAINER_FULL" || c === "ZONE_CAPACITY_FULL") {
      if (cid === "desk_staging_tray" || cid === "home_staging_corner") {
        return "桌角四格暂放盘已经放满 4 件小物，挪开一件就能顺手搁下";
      }
      return "这只收纳已经放满了";
    }
    if (c === "INVALID_CONTAINER_ID") return "没找到这只收纳";
    if (c === "INVALID_CONTAINER_OPEN_STATE") return "这个开合状态不被接受";
    if (c === "SUBJECT_ONLY_ACTION_FORBIDDEN") return "取出这件要 TA 自己动手，伴侣这边只帮忙放进去和整理";
    if (c === "DAY_PORT_OFFLINE" || c === "STANCE_CONTAINMENT_UNREACHABLE") return "日常后台还没连上，稍后再试";
    if (c === "STANCE_CONTAINMENT_API_NOT_DEPLOYED") return "当前环境还没启用桌面收纳接口";
    return "";
  }

  async function v09PostContainment(payload, okMsg, triggerBtn) {
    let r = null;
    const targetCid = payload && payload.container_id ? String(payload.container_id) : "";
    try {
      try {
        r = await jpost("/api/v07/stance-containment", payload);
      } catch (e) {
        const p = (e && e.payload) || {};
        const rc = String(p.reason_code || p.reason || e.reason_code || "");
        toast(v09ContainmentReasonCN(rc, targetCid) || String(p.detail || p.reason || "这一步没能完成"));
        return false;
      }
      if (r && r.ok) {
        toast(okMsg, "ok");
        await v09LoadLiving(true);
        return true;
      }
      const rc = String((r && (r.reason_code || r.reason)) || "");
      toast(v09ContainmentReasonCN(rc, targetCid) || rc || "这一步没能完成");
      await v09LoadLiving(true);
      return false;
    } finally {
      if (triggerBtn) triggerBtn.disabled = false;
    }
  }

  function v09DeskEmptyHtml() {
    return '<div class="v09-dcc-empty"><span>还没有同步到桌面收纳，可以先放一支常用笔进示例笔筒。</span>' +
      '<button class="v09-dcc-btn" data-primary="1" type="button" data-v09-dcc-act="sample">放一个常用笔筒示例</button></div>';
  }

  function renderV09DeskContainersCard() {
    const body = $("v09DeskContainersBody");
    const meta = $("v09DeskContainersMeta");
    if (!body) return;

    const group = v09ContainmentGroup();
    if (!group) {
      if (meta) meta.textContent = "暂未连接";
      body.innerHTML = v09DeskEmptyHtml();
      v09BindDeskContainerActions(body);
      return;
    }

    const containers = group.containers;
    const allItems = group.items;
    if (meta) {
      meta.textContent = containers.length + " 个收纳 · " + allItems.length + " 件小物";
    }

    if (!containers.length && !allItems.length) {
      body.innerHTML = v09DeskEmptyHtml();
      v09BindDeskContainerActions(body);
      return;
    }

    const ids = containers.map((c, i) => v09ContainerId(c, i));
    const claimedItemIds = {};
    containers.forEach(c => {
      ["items", "contents", "contained_items"].forEach(k => {
        if (Array.isArray(c[k])) c[k].forEach((it, ii) => { claimedItemIds[v09ItemId(it, ii)] = true; });
      });
    });
    const rootContainers = containers.filter((c, i) => {
      const p = v09FirstString(c, ["parent_container_id"]);
      return !p || ids.indexOf(p) < 0;
    });
    const rootItems = allItems.filter((it, ii) => {
      if (claimedItemIds[v09ItemId(it, ii)]) return false;
      const cid = v09ItemContainerId(it);
      return !cid || ids.indexOf(cid) < 0;
    });

    const visited = {};
    const buildContainer = (c, depth) => {
      const idx = containers.indexOf(c);
      const cid = v09ContainerId(c, idx);
      if (visited[cid] || depth > 3) return "";
      visited[cid] = true;

      const openRaw = String(v09FirstString(c, ["open_state", "open_status", "state"]) || "").toLowerCase();
      const openLbl = v09OpenLabel(openRaw);
      const place = v09PlaceLabel(c);
      const inside = v09ItemsOfContainer(c, cid, allItems);
      const capacity = Number(c.capacity || 0);
      const occupied = Number(c.occupied_slots != null ? c.occupied_slots : inside.length);
      let countTxt = "";
      if (capacity > 0) countTxt = occupied + "/" + capacity;
      else if (inside.length) countTxt = inside.length + " 件";

      const isStagingTray = cid === "desk_staging_tray";
      const trayCap = capacity > 0 ? capacity : 4;
      const trayOcc = Math.max(0, Number.isFinite(occupied) ? occupied : inside.length);
      const stagingTagHtml = isStagingTray
        ? '<span class="v09-dcc-badge v09-dcc-staging-tag" data-v09-staging-tray="1" style="color:var(--accent);background:var(--accent-soft);box-shadow:inset 0 0 0 .5px var(--accent-line)">暂放 ' + safeEsc(trayOcc + "/" + trayCap) + ' 格 · 不算乱</span>'
        : "";

      const hasStationeryInside = inside.some(it => {
        const cls = String((it && (it.item_class || it.kind)) || "").toLowerCase();
        return cls !== "drink" && cls !== "liquid" && cls !== "beverage";
      }) || (Array.isArray(c.stored_items) && c.stored_items.length > 0);
      const isDrinkOccupied = !!(c.occupied_for_drink === true || (c.drinkware === true && hasStationeryInside));
      const drinkOccupiedHtml = isDrinkOccupied
        ? '<span class="v09-dcc-badge v09-dcc-cup-occupied" data-v09-cup-occupied="1" style="color:var(--fg-2);background:var(--row-bg);box-shadow:inset 0 0 0 .5px var(--line-2)">正插着笔 · 不可直接倒水</span>'
        : "";

      let html = '<li class="v09-dcc-item" data-cid="' + safeEsc(cid) + '">' +
        '<div class="v09-dcc-row">' +
          '<span class="v09-dcc-name">' + safeEsc(v09ContainerLabel(c, idx)) + '</span>' +
          stagingTagHtml +
          drinkOccupiedHtml +
          (openLbl ? '<span class="v09-dcc-badge" data-state="' + safeEsc(openRaw) + '">' + safeEsc(openLbl) + '</span>' : '') +
          (place ? '<span class="v09-dcc-place">' + safeEsc(place) + '</span>' : '') +
          (countTxt ? '<span class="v09-dcc-count">' + safeEsc(countTxt) + '</span>' : '') +
        '</div>' +
        v09ContainerActions(cid, openRaw, v09FirstString(c, ["place_id", "location", "place"]));

      if (inside.length) {
        html += '<ul class="v09-dcc-items">' + inside.map((it, ii) => v09ItemRow(it, ii, cid)).join("") + '</ul>';
      } else {
        html += '<div class="v09-dcc-quiet">这只收纳现在空着</div>';
      }

      const children = containers.filter(x => x !== c && v09FirstString(x, ["parent_container_id"]) === cid);
      if (children.length) {
        html += '<ul class="v09-dcc-list">' + children.map(ch => buildContainer(ch, depth + 1)).join("") + '</ul>';
      }
      return html + '</li>';
    };

    let html = '<ul class="v09-dcc-list">' + rootContainers.map(c => buildContainer(c, 0)).join("") + '</ul>';

    if (rootItems.length) {
      html += '<div class="v09-dcc-quiet">台面上散放的小物</div>' +
        '<ul class="v09-dcc-items">' + rootItems.map((it, ii) => v09ItemRow(it, ii, v09ItemContainerId(it))).join("") + '</ul>';
    }
    if (!rootContainers.length && !rootItems.length) html = v09DeskEmptyHtml() +
      '<div class="v09-dcc-quiet">收嵌套着更深的小收纳时，这里会按层级展开</div>';

    body.innerHTML = html;
    v09BindDeskContainerActions(body);
  }

  function v09BindDeskContainerActions(body) {
    if (!body || body.dataset.v09DccBound === "1") return;
    body.dataset.v09DccBound = "1";
    body.addEventListener("click", ev => {
      const btn = ev.target && ev.target.closest ? ev.target.closest("[data-v09-dcc-act]") : null;
      if (!btn) return;
      const act = btn.getAttribute("data-v09-dcc-act");
      const cid = btn.getAttribute("data-cid") || "";
      const iid = btn.getAttribute("data-iid") || "";
      const item = btn.closest(".v09-dcc-item");
      const inline = item ? item.querySelector("[data-v09-dcc-inline]") : null;

      if (act === "put") {
        if (inline) {
          inline.hidden = false;
          const input = inline.querySelector("input");
          if (input) input.focus();
        }
        return;
      }
      if (act === "put-cancel") {
        if (inline) inline.hidden = true;
        return;
      }
      if (act === "put-confirm") {
        const input = inline ? inline.querySelector("input") : null;
        const title = input ? String(input.value || "").trim() : "";
        if (!title) {
          toast("先写一个要放进收纳的小物名称");
          if (input) input.focus();
          return;
        }
        btn.disabled = true;
        v09PostContainment({
          op: "partner_place_in_container",
          container_id: cid,
          title: title,
          label: title,
          subject_witnessed: true
        }, "已放进「" + title + "」", btn);
        return;
      }
      if (act === "toggle") {
        const next = btn.getAttribute("data-next-open") || "closed";
        btn.disabled = true;
        v09PostContainment({
          op: "set_container_open_state",
          container_id: cid,
          open_state: next,
          subject_witnessed: true
        }, next === "closed" ? "收纳已经合上" : "收纳已经打开", btn);
        return;
      }
      if (act === "move") {
        const cur = btn.getAttribute("data-place") || "";
        let nextIdx = V09_MOVE_TARGETS.findIndex(t => t.id === cur);
        nextIdx = (nextIdx + 1) % V09_MOVE_TARGETS.length;
        const next = V09_MOVE_TARGETS[nextIdx];
        btn.disabled = true;
        v09PostContainment({
          op: "partner_move_container",
          container_id: cid,
          to_place_id: next.id,
          subject_witnessed: true
        }, "已经把收纳挪到" + next.label, btn);
        return;
      }
      if (act === "take") {
        const payload = { op: "take_from_container", item_id: iid };
        if (cid) payload.container_id = cid;
        btn.disabled = true;
        v09PostContainment(payload, "已经取出这件小物", btn);
        return;
      }
      if (act === "sample") {
        btn.disabled = true;
        v09PostContainment({
          op: "partner_place_in_container",
          container_id: "pen_holder",
          title: "钢笔",
          label: "钢笔",
          subject_witnessed: true
        }, "已放进一支钢笔", btn);
      }
    });
  }

  async function v09LoadLiving(force) {
    const now = Date.now();
    if (!force && now - v09LivingLastFetchAt < 15000) return;
    if (v09LivingInFlight) return;
    v09LivingInFlight = true;
    v09LivingLastFetchAt = now;
    try {
      const [sc, es, sm] = await Promise.all([
        typeof jget === "function" ? jget("/api/v07/stance-containment").catch(() => null) : Promise.resolve(null),
        typeof jget === "function" ? jget("/api/v07/v03-embodied-social").catch(() => null) : Promise.resolve(null),
        typeof jget === "function" ? jget("/api/v07/somatic-comfort").catch(() => null) : Promise.resolve(null)
      ]);
      if (sc && sc.ok) v09ContainmentDoc = sc;
      if (es && es.ok) v09EmbodiedDoc = es;
      if (sm && sm.ok) somaticState = sm;
      renderV09DeskContainersCard();
      v09RenderRoomLiving();
    } catch (e) {
    } finally {
      v09LivingInFlight = false;
    }
  }
  window.v09LoadLivingPanels = v09LoadLiving;
  window.v09ContainmentReasonCN = v09ContainmentReasonCN;
  window.v09RenderDeskContainersCard = renderV09DeskContainersCard;

  function initRoomStage() {
    applyHomeMode(getStoredHomeMode(), false);
    ensureSeasonPreviewBar();
    ensureSeasonSvgLayers();
    ensurePeepToggleButton();
    renderRoomCanvas();
    syncPeepWindowLayout(true);

    // Ch. 110 #1 Window optics event from Win32 move/resize (zero polling)
    window.addEventListener("nyairo:window-optics", e => {
      let detail = e && e.detail;
      if (typeof detail === "string") {
        try { detail = JSON.parse(detail); } catch (_e) { detail = null; }
      }
      if (!detail || typeof detail !== "object") return;
      roofState.optics = Object.assign({}, roofState.optics, detail);
      const transitAt = Number(detail.corridor_transit_at_ms || 0);
      if (transitAt > 0 && transitAt !== lastCorridorTransitMs) {
        lastCorridorTransitMs = transitAt;
        const liveStage = $("v05RoomLiveStage");
        if (liveStage) {
          liveStage.classList.remove("v05-corridor-sweep");
          void liveStage.getBoundingClientRect();
          liveStage.classList.add("v05-corridor-sweep");
          setTimeout(() => { if (liveStage) liveStage.classList.remove("v05-corridor-sweep"); }, 540);
        }
      }
      renderRoomCanvas();
    });

    // Ch. 110 #4 Narrow Peep-Window resize observer (debounced, threshold at 680px)
    let peepResizeTimer = 0;
    window.addEventListener("resize", () => {
      if (peepResizeTimer) clearTimeout(peepResizeTimer);
      peepResizeTimer = setTimeout(() => {
        peepResizeTimer = 0;
        syncPeepWindowLayout(false);
      }, 60);
    });

    // Ch. 110 #5 Reunion focus 250ms gentle settle on returning after >= 60s hidden
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) {
        hiddenSinceMs = Date.now();
      } else {
        if (hiddenSinceMs > 0 && (Date.now() - hiddenSinceMs) >= 60000) {
          triggerReunionFocusSettle();
          loadStageSnapshot(true);
          loadRoofAndPadState();
        }
        hiddenSinceMs = 0;
      }
    });

    bindClick("btnToggleClassicHomeView", () => {
      const page = $("page-her");
      const showingClassic = !!(page && page.classList.contains("v05-classic-mode"));
      applyHomeMode(showingClassic ? "stage" : "classic", true);
      setTemporaryInspection(false);
    });
    bindClick("btnV05ReturnToCanvas", () => {
      if (typeof window.v05ReturnToRoomCanvas === "function") window.v05ReturnToRoomCanvas();
    });
    bindClick("btnV05TabRoom", () => switchStageTab("room"));
    bindClick("btnV05TabStreet", () => switchStageTab("street"));
    bindClick("btnV05ChaseOuting", () => switchStageTab("street"));
    bindClick("btnV05AmbientAudio", toggleAmbientAudio);
    bindClick("btnV05OpenWorkshop", openWorkshopModal);
    bindClick("btnV05CloseWorkshop", closeWorkshopModal);
    bindClick("btnV05MiniBar", () => {
      miniBarOpen = !miniBarOpen;
      const bar = $("v05MiniCompanionBar");
      const btn = $("btnV05MiniBar");
      if (bar) {
        bar.hidden = !miniBarOpen;
        bar.classList.toggle("show", miniBarOpen);
        if (miniBarOpen && !$("btnV05MiniCornerWin")) {
          const cb = document.createElement("button");
          cb.id = "btnV05MiniCornerWin";
          cb.type = "button";
          cb.className = "v05-pill-btn";
          cb.style.cssText = "padding:3px 8px;font-size:11px";
          cb.textContent = "贴边小窗";
          cb.addEventListener("click", async () => {
            try {
              const st = await jget("/api/v05-stage/mini-companion");
              const nextActive = !(st && st.active);
              await jpost("/api/v05-stage/mini-companion", { active: nextActive });
              cb.textContent = nextActive ? "还原窗口" : "贴边小窗";
            } catch (e) {}
          });
          const teaBtn = $("btnV05MiniTea");
          if (teaBtn && teaBtn.parentNode) teaBtn.parentNode.insertBefore(cb, teaBtn);
        }
      }
      if (btn) btn.classList.toggle("active", miniBarOpen);
    });
    bindClick("btnV05MiniTea", () => {
      if (window.NyairoAmbientSoundscape) window.NyairoAmbientSoundscape.playCupSet();
      postSomaticCare("offer", "drink", "hot_tea", "desk_side", "已为桌面续上一杯热茶");
    });
    bindClick("btnV05MiniClose", () => {
      miniBarOpen = false;
      const bar = $("v05MiniCompanionBar");
      const btn = $("btnV05MiniBar");
      if (bar) { bar.hidden = true; bar.classList.remove("show"); }
      if (btn) btn.classList.remove("active");
      jpost("/api/v05-stage/mini-companion", { active: false }).catch(() => {});
    });

    // Mobile portrait compact nav row buttons
    document.querySelectorAll("[data-v05-mnav]").forEach(btn => {
      btn.addEventListener("click", () => {
        const dest = btn.getAttribute("data-v05-mnav") || "her";
        if (typeof window.navGo === "function") window.navGo(dest, "nav");
      });
    });

    const svg = $("v05RoomSvg");
    if (svg) {
      svg.addEventListener("click", e => {
        const g = e.target.closest("[data-spot]");
        if (!g) return;
        selectedSpot = g.getAttribute("data-spot") || "desk";
        renderRoomCanvas();
        loadPopoverExtras(selectedSpot);
        if (document.body.classList.contains("v05-peep-window")) {
          syncPeepWindowLayout(false);
        }
      });
    }

    // Wrap global applyIdentity & renderV05Overview & renderSnapshot lightly so stage updates live
    if (typeof window.applyIdentity === "function" && !window.__v05WrappedIdentity) {
      window.__v05WrappedIdentity = true;
      const origApply = window.applyIdentity;
      window.applyIdentity = function (id) {
        const res = origApply.apply(this, arguments);
        renderRoomCanvas();
        document.dispatchEvent(new CustomEvent("nyairo:v05-identity-updated"));
        return res;
      };
    }
    if (typeof window.renderV05Overview === "function" && !window.__v05WrappedOverview) {
      window.__v05WrappedOverview = true;
      const origOverview = window.renderV05Overview;
      window.renderV05Overview = async function () {
        const res = await origOverview.apply(this, arguments);
        loadStageSnapshot(false);
        return res;
      };
    }

    bindStreetLivingWorldListenerOnce();
    loadStageSnapshot(true);
    loadRoofAndPadState();
    loadV09Room03Strip(true);
    v09LoadLiving(true);
    refreshCoReadingState();
    syncHonestUXTopbarStrip(true);
    if (!window.__nyairoHuxDocClickBound) {
      window.__nyairoHuxDocClickBound = true;
      document.addEventListener("click", ev => {
        const t = ev && ev.target && ev.target.closest && ev.target.closest('[data-hux-action="toggle-chatless"]');
        if (!t) return;
        renderHonestUXTopbarStrip();
        const hux = window.__nyairoV02HonestUX;
        const phoneHost = $("v02HonestUXPhoneHost");
        if (hux && phoneHost && typeof hux.renderHonestUXPanel === "function") {
          hux.renderHonestUXPanel(phoneHost);
        }
      });
    }
    document.addEventListener("nyairo:daily-living-updated", e => {
      const detail = e && e.detail;
      if (detail && typeof detail === "object") window.__nyairoDailyLivingState = detail;
      v09RenderRoomLiving();
    });
    document.addEventListener("nyairo:v02-honest-ux-updated", e => {
      const detail = (e && e.detail) || {};
      if (detail.doc && detail.source !== "stage") {
        honestUXDoc = detail.doc;
      }
      if (detail.source !== "stage") {
        renderHonestUXTopbarStrip();
      }
    });
    if (!refreshTimer) {
      refreshTimer = setInterval(() => {
        if (!document.hidden && $("page-her") && $("page-her").classList.contains("on")) {
          loadStageSnapshot(false);
          syncHonestUXTopbarStrip(true);
          renderWaterRingAndDeskProps();
          syncBedtimeDimState(true);
          loadV09Room03Strip(false);
          v09LoadLiving(false);
        }
      }, 15000);
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", initRoomStage);
  } else {
    initRoomStage();
  }
})();

(function () {
  "use strict";
  if (typeof window === "undefined") return;

  var state = {
    homeCraft: null,
    livingTraces: null,
    lastFetchedAt: 0,
    inflight: false,
    lastPulseKey: "",
    pulseTimer: null
  };

  function getEl(id) {
    if (typeof document !== "undefined" && typeof document.getElementById === "function") {
      return document.getElementById(id);
    }
    if (typeof $ === "function") {
      return $(id);
    }
    return null;
  }

  function hasDomCreate() {
    return typeof document !== "undefined" && typeof document.createElement === "function";
  }

  function toggleClassSafe(node, cls, on) {
    if (node && node.classList && typeof node.classList.toggle === "function") {
      node.classList.toggle(cls, on);
    }
  }

  function addClassSafe(node, cls) {
    if (node && node.classList && typeof node.classList.add === "function") {
      node.classList.add(cls);
    }
  }

  function removeClassSafe(node, cls) {
    if (node && node.classList && typeof node.classList.remove === "function") {
      node.classList.remove(cls);
    }
  }

  function setAttrSafe(node, k, v) {
    if (node && typeof node.setAttribute === "function") {
      node.setAttribute(k, v);
    }
  }

  function removeAttrSafe(node, k) {
    if (node && typeof node.removeAttribute === "function") {
      node.removeAttribute(k);
    }
  }

  function getAttrSafe(node, k) {
    if (node && typeof node.getAttribute === "function") {
      return node.getAttribute(k) || "";
    }
    return "";
  }

  function getCsrfToken() {
    var m = (typeof document !== "undefined" && typeof document.querySelector === "function")
      ? (document.querySelector('meta[name="nyairo-csrf"]') || document.querySelector('meta[name="csrf-token"]'))
      : null;
    if (m && typeof m.getAttribute === "function" && m.getAttribute("content")) {
      return m.getAttribute("content");
    }
    return window.__nyairoCSRF || window.__nyairoCsrfToken || "";
  }

  function safeFetchJson(url, opts) {
    if (typeof fetch !== "function") return Promise.resolve(null);
    return fetch(url, opts || { credentials: "same-origin" })
      .then(function (res) {
        if (!res || !res.ok) return null;
        return res.json();
      })
      .catch(function () { return null; });
  }

  function clearByAttr(parent, attrName) {
    if (!parent || typeof parent.querySelectorAll !== "function") return;
    var old = parent.querySelectorAll("[" + attrName + "]");
    for (var i = 0; i < old.length; i += 1) {
      if (old[i] && old[i].parentNode && typeof old[i].parentNode.removeChild === "function") {
        old[i].parentNode.removeChild(old[i]);
      }
    }
  }

  function makeRow(className, attrName, titleText, descText) {
    if (!hasDomCreate()) return null;
    var row = document.createElement("div");
    row.className = className;
    setAttrSafe(row, attrName, "1");
    if (titleText) {
      var strong = document.createElement("strong");
      strong.textContent = titleText;
      if (typeof row.appendChild === "function") row.appendChild(strong);
      if (descText && typeof row.appendChild === "function") {
        if (typeof document.createTextNode === "function") {
          row.appendChild(document.createTextNode(" "));
        }
      }
    }
    if (descText) {
      var span = document.createElement("span");
      span.textContent = descText;
      if (typeof row.appendChild === "function") row.appendChild(span);
    }
    return row;
  }

  function appendRowSafe(parent, row) {
    if (parent && row && typeof parent.appendChild === "function") {
      parent.appendChild(row);
    }
  }

  function getHomeCraftData() {
    var doc = state.homeCraft;
    return (doc && doc.data) ? doc.data : (doc || {});
  }

  function getLivingTracesData() {
    var doc = state.livingTraces;
    return (doc && doc.data) ? doc.data : (doc || {});
  }

  function spotMatchesZone(obj, spot) {
    if (!obj || !spot) return true;
    var z = String(obj.effective_zone_id || obj.effective_place_id || obj.parent_id || "").toLowerCase();
    var map = {
      desk: ["desk", "desk_zone", "home_desk", "window_nook", "window_side"],
      kitchen: ["kitchen", "stove_corner", "table"],
      entrance: ["entrance", "entryway", "porch", "shoe"],
      bed: ["bed", "bed_rest"],
      wardrobe: ["wardrobe", "closet"],
      cushion: ["cushion", "sofa", "living"]
    };
    var aliases = map[String(spot).toLowerCase()];
    if (!aliases) return true;
    for (var i = 0; i < aliases.length; i += 1) {
      if (z.indexOf(aliases[i]) !== -1) return true;
    }
    return false;
  }

  function deriveCh111Cues(objects, spot) {
    var cues = [];
    var seen = {};
    function pushCue(key, label) {
      if (seen[key]) return;
      seen[key] = true;
      cues.push(label);
    }
    for (var i = 0; i < objects.length; i += 1) {
      var obj = objects[i];
      if (!obj || typeof obj !== "object") continue;
      var inSpot = spotMatchesZone(obj, spot);
      var lbl = String(obj.label_cn || obj.object_id || "桌边物件");
      var parts = Array.isArray(obj.assembled_parts_ids) ? obj.assembled_parts_ids.join(" ").toLowerCase() : "";
      var kind = String(obj.item_kind || "").toLowerCase();
      var thermal = String(obj.thermal || "").toLowerCase();
      var moisture = String(obj.moisture || "").toLowerCase();
      var posture = String(obj.posture_tag || "").toLowerCase();
      var legibility = String(obj.note_legibility || "").toLowerCase();
      var rel = String(obj.placement_relation || "").toLowerCase();

      if (inSpot && (parts.indexOf("cozy") !== -1 || parts.indexOf("cloth") !== -1 || Number(obj.cool_minutes || 0) >= 30)) {
        pushCue("cozy", lbl + " 裹着干布保温套，散热放慢两倍");
      }
      if (inSpot && (kind.indexOf("candle") !== -1 || kind.indexOf("lantern") !== -1) && (parts.indexOf("glass") !== -1 || parts.indexOf("jar") !== -1)) {
        pushCue("lantern", lbl + " 扣在透明玻璃罩内，防风又挡雨");
      }
      if (inSpot && legibility === "smudged" && !obj.heat_smudged) {
        pushCue("clash", lbl + " 因冷热同袋略微返潮晕字，摊晾 120 分钟可复清");
      }
      if (inSpot && (obj.last_breeze_flip_at || (obj.reading_mark && obj.reading_mark.breeze_flipped))) {
        pushCue("breeze", lbl + " 刚被穿堂微风轻轻翻过几页");
      } else if (inSpot && rel === "stack" && obj.reading_mark) {
        pushCue("paperweight", lbl + " 被镇纸稳稳压住书页");
      }
      if (inSpot && obj.heat_smudged) {
        pushCue("iron_smudge", lbl + " 沾了湿热杯底，字迹晕开一层");
      } else if (inSpot && posture === "neat") {
        pushCue("iron_neat", lbl + " 被热杯底顺手压平整齐");
      }
      if (inSpot && posture === "folded" && (moisture === "wet" || moisture === "damp")) {
        pushCue("dehumidify", lbl + " 吸走了鞋袋里的潮气");
      }
    }
    return cues;
  }

  function syncMoonbeamAndCup() {
    if (typeof document === "undefined" || (typeof document.getElementById !== "function" && typeof $ !== "function")) {
      return;
    }
    if (!state.homeCraft && !state.inflight && typeof fetch === "function") {
      refresh();
    }
    var hc = getHomeCraftData();
    var lunar = hc.lunar_and_conch || hc.lunar_pulse || {};
    var pulse = hc.daily_distant_pulse || hc.distant_pulse || {};

    var moonVisible = Boolean(
      lunar.floor_moonbeam_visible ||
      (lunar.is_full_moon && lunar.is_night && !lunar.lamp_on && (!lunar.weather || lunar.weather === "clear"))
    );
    var stage = getEl("v05RoomLiveStage");
    var svg = getEl("v05RoomSvg");
    [stage, svg].forEach(function (node) {
      if (!node || !node.classList) return;
      toggleClassSafe(node, "is-lunar-moonbeam", moonVisible);
      if (moonVisible) {
        setAttrSafe(node, "data-lunar-moonbeam", "true");
        if (lunar.phase_label_cn) setAttrSafe(node, "data-lunar-phase", String(lunar.phase_label_cn));
      } else {
        removeAttrSafe(node, "data-lunar-moonbeam");
      }
    });

    var cup = getEl("v09RoomWarmCupIcon");
    if (!cup) return;

    var mutedFlag = false;
    try {
      mutedFlag = typeof localStorage !== "undefined" && typeof localStorage.getItem === "function" && localStorage.getItem("nyairo_sound_muted") === "1";
    } catch (_e) {
      mutedFlag = false;
    }
    var isMuted = Boolean(
      pulse.muted ||
      pulse.silent_suppressed ||
      pulse.narrow_peep ||
      mutedFlag
    );
    var reducedMotion = Boolean(
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches
    );
    var pulseActive = Boolean(pulse.active && pulse.teacup_concentric_ripple !== false);

    if (!pulseActive) {
      removeClassSafe(cup, "v09-cup-pulse-active");
      removeAttrSafe(cup, "data-distant-pulse");
      return;
    }

    if (isMuted || reducedMotion) {
      removeClassSafe(cup, "v09-cup-pulse-active");
      setAttrSafe(cup, "data-distant-pulse", isMuted ? "muted_suppressed" : "reduced_motion_suppressed");
      return;
    }

    if (cup.style) cup.style.display = "";
    setAttrSafe(cup, "data-distant-pulse", String(pulse.pulse_id || "active"));

    var hasExistingRing = typeof cup.querySelector === "function" && cup.querySelector(".v09-cup-ripple-ring");
    if (typeof document.createElementNS === "function" && typeof cup.appendChild === "function" && !hasExistingRing) {
      var radii = [10, 16];
      for (var i = 0; i < radii.length; i += 1) {
        var c = document.createElementNS("http://www.w3.org/2000/svg", "circle");
        setAttrSafe(c, "class", "v09-cup-ripple-ring");
        setAttrSafe(c, "cx", "0");
        setAttrSafe(c, "cy", "0");
        setAttrSafe(c, "r", String(radii[i]));
        cup.appendChild(c);
      }
    }

    var pulseKey = String(pulse.pulse_id || "pulse") + "@" + String(pulse.target_hhmm || "");
    if (state.lastPulseKey !== pulseKey) {
      state.lastPulseKey = pulseKey;
      removeClassSafe(cup, "v09-cup-pulse-active");
      addClassSafe(cup, "v09-cup-pulse-active");
      if (state.pulseTimer && typeof clearTimeout === "function") clearTimeout(state.pulseTimer);
      if (typeof setTimeout === "function") {
        state.pulseTimer = setTimeout(function () {
          removeClassSafe(cup, "v09-cup-pulse-active");
        }, 3000);
      }
    }
  }

  function appendPopMetaCues(metaEl, spot) {
    if (!metaEl || !hasDomCreate() || typeof metaEl.appendChild !== "function") return;
    clearByAttr(metaEl, "data-w46-pop");
    var lt = getLivingTracesData();
    var hc = getHomeCraftData();
    var objects = Array.isArray(lt.objects) ? lt.objects : [];
    var cues = deriveCh111Cues(objects, spot);
    cues.forEach(function (txt) {
      appendRowSafe(metaEl, makeRow("v05-pop-row", "data-w46-pop", "物性微迹", txt));
    });

    var mc = hc.moving_carton || {};
    var cartons = Array.isArray(mc.cartons) ? mc.cartons : [];
    cartons.forEach(function (carton) {
      if (!carton || typeof carton !== "object") return;
      var status = String(carton.status || "").toUpperCase();
      var rem = Array.isArray(carton.items) ? carton.items.filter(function (it) { return it && !it.unpacked; }).length : 0;
      if (status === "UNPACKING" || rem > 0) {
        if (!spot || String(spot).toLowerCase() === "entrance" || rem > 0) {
          appendRowSafe(
            metaEl,
            makeRow(
              "v05-pop-row v05-hc-carton-highlight",
              "data-w46-pop",
              "搬家纸箱待拆",
              "来自 " + (carton.origin_town_cn || "旧镇") + "，余 " + rem + " 件待拆入角落"
            )
          );
        }
      }
    });
  }

  var W46_FALLBACK_PLACE_CN = {
    home: "住居",
    at_home: "住居",
    bakery_corner: "街角烘焙坊",
    old_bookshop: "旧书店",
    coin_laundromat: "自助烘衣房",
    hillside_overlook: "半山观景台",
    river_pier: "水岸渡口",
    blank_grove: "林间留白坪",
    market: "海风早市",
    convenience_store: "街角便利店",
    bookstore: "旧书店",
    cafe: "街角咖啡馆"
  };

  function localizeW46PlaceLabel(rawPlaceId) {
    var raw = String(rawPlaceId == null ? "" : rawPlaceId).trim();
    if (!raw) return "镇上街角";
    var vw = (typeof window !== "undefined" && window.NyairoVirtualWorld) ? window.NyairoVirtualWorld : null;
    if (vw && typeof vw.safePlaceLabel === "function") {
      var liveSt = (typeof vw.getCachedLiveState === "function" && vw.getCachedLiveState()) || state.homeCraft || null;
      return vw.safePlaceLabel(raw, window.cachedWorldPkg, liveSt);
    }
    var base = raw.toLowerCase().split(/[/.:#]/)[0];
    if (W46_FALLBACK_PLACE_CN[base]) return W46_FALLBACK_PLACE_CN[base];
    return raw;
  }

  function appendStreetMeta(stMeta, stActs) {
    if (!hasDomCreate()) return;
    var hc = getHomeCraftData();
    var notes = Array.isArray(hc.pitfall_map_notes) ? hc.pitfall_map_notes : [];
    var evChain = hc.weekly_evidence_chain || {};
    var stops = Array.isArray(evChain.stops) ? evChain.stops : [];
    var lunar = hc.lunar_and_conch || hc.lunar_pulse || {};
    var vwTop = (typeof window !== "undefined" && window.NyairoVirtualWorld) ? window.NyairoVirtualWorld : null;

    if (stMeta && typeof stMeta.appendChild === "function") {
      clearByAttr(stMeta, "data-w46-street");
      if (notes.length) {
        notes.slice(-4).forEach(function (n) {
          if (!n || typeof n !== "object") return;
          var isBlue = (n.color_mode === "warm_blue_pen" || n.author_side === "partner" || n.actor_side === "partner");
          var badge = isBlue ? "[温蓝笔]" : "[浅灰铅笔]";
          var placeLabel = localizeW46PlaceLabel(n.place_id || n.spot_id || "");
          var noteText = (vwTop && typeof vwTop.sanitizeVegText === "function")
            ? vwTop.sanitizeVegText(n.note_cn || "")
            : String(n.note_cn || "");
          appendRowSafe(
            stMeta,
            makeRow(
              "v05-pop-row",
              "data-w46-street",
              badge + " " + placeLabel,
              noteText
            )
          );
        });
      }

      if (stops.length) {
        var activeStop = null;
        for (var i = 0; i < stops.length; i += 1) {
          if (stops[i] && stops[i].active_now) {
            activeStop = stops[i];
            break;
          }
        }
        var showStop = activeStop || stops[0];
        if (showStop) {
          var storeLabel = showStop.store_name_cn
            ? ((vwTop && typeof vwTop.sanitizeVegText === "function") ? vwTop.sanitizeVegText(showStop.store_name_cn) : String(showStop.store_name_cn))
            : localizeW46PlaceLabel(showStop.place_id || showStop.spot_id || "");
          var clueText = (vwTop && typeof vwTop.sanitizeVegText === "function")
            ? vwTop.sanitizeVegText(showStop.clue_cn || showStop.evidence_item_cn || "")
            : String(showStop.clue_cn || showStop.evidence_item_cn || "");
          var card = makeRow(
            "v05-street-evidence-card",
            "data-w46-street",
            "本周三站生活线索 (" + String(evChain.week_key || "") + ")",
            storeLabel + " · " + clueText
          );
          appendRowSafe(stMeta, card);
        }
      }

      if (lunar.low_tide_white_conch_available) {
        var conch = document.createElement("div");
        conch.className = "v05-street-conch-badge";
        setAttrSafe(conch, "data-w46-street", "1");
        conch.textContent = (lunar.white_conch_item_cn || "白海螺") + " · " + (lunar.shore_hint_cn || "满月低潮时分静静搁在石阶边");
        appendRowSafe(stMeta, conch);
      }
    }

    if (stActs && typeof stActs.appendChild === "function") {
      clearByAttr(stActs, "data-w46-street");
      var wrap = document.createElement("div");
      wrap.className = "v05-lw-inline-form";
      setAttrSafe(wrap, "data-w46-street", "1");

      var inp = document.createElement("input");
      inp.type = "text";
      inp.className = "v05-lw-input";
      inp.id = "v05StreetPitfallNoteInput";
      inp.maxLength = 80;
      inp.placeholder = "温蓝笔添一句实况避坑";

      var btn = document.createElement("button");
      btn.type = "button";
      btn.className = "v05-pill-btn";
      btn.id = "v05StreetPitfallNoteBtn";
      btn.textContent = "落笔提醒";

      if (typeof btn.addEventListener === "function") {
        btn.addEventListener("click", function () {
          var txt = String(inp.value || "").trim();
          if (!txt) return;
          var activeBtn = null;
          var trackNode = getEl("v05RouteTrack");
          if (trackNode && typeof trackNode.querySelector === "function") {
            activeBtn = trackNode.querySelector(".current");
          }
          if (!activeBtn && typeof document !== "undefined" && typeof document.querySelector === "function") {
            activeBtn = document.querySelector("#v05RouteTrack button.v05-stop-node.current[data-v05-stop], [data-v05-stop].current, #v05StreetSpotTabs .active, #v05StreetSpotTabs .primary, [data-street-spot].active");
          }
          var rawPlaceId = getAttrSafe(activeBtn, "data-v05-stop") || getAttrSafe(activeBtn, "data-street-spot") || getAttrSafe(activeBtn, "data-spot") || "bakery_corner";
          var vw = (typeof window !== "undefined" && window.NyairoVirtualWorld) ? window.NyairoVirtualWorld : null;
          var placeId = (vw && typeof vw.resolveSafeBackendPlaceId === "function")
            ? vw.resolveSafeBackendPlaceId(rawPlaceId, window.cachedWorldPkg, { forPitfall: true })
            : rawPlaceId;
          var cleanNote = (vw && typeof vw.sanitizeVegText === "function")
            ? vw.sanitizeVegText(txt).slice(0, 80)
            : txt.slice(0, 80);
          var headers = { "Content-Type": "application/json" };
          var tok = getCsrfToken();
          if (tok) {
            headers["X-Nyairo-CSRF"] = tok;
            headers["X-CSRF-Token"] = tok;
          }
          safeFetchJson("/api/v05/home-craft", {
            method: "POST",
            credentials: "same-origin",
            headers: headers,
            body: JSON.stringify({
              action: "record_pitfall_map_note",
              place_id: placeId,
              note_cn: cleanNote,
              color_mode: "warm_blue_pen"
            })
          }).then(function (res) {
            if (res && res.ok !== false) {
              inp.value = "";
              if (vw && typeof vw.invalidateLiveState === "function") {
                vw.invalidateLiveState();
              }
              if (typeof window !== "undefined" && typeof window.CustomEvent === "function") {
                try {
                  var syncEv = new window.CustomEvent("nyairo:living-world-updated", {
                    detail: { action: "record_pitfall_map_note", place_id: placeId }
                  });
                  if (typeof document !== "undefined" && typeof document.dispatchEvent === "function") {
                    document.dispatchEvent(syncEv);
                  }
                  if (typeof window.dispatchEvent === "function") {
                    window.dispatchEvent(syncEv);
                  }
                } catch (_e) {}
              }
              refresh();
            }
          });
        });
      }

      if (typeof wrap.appendChild === "function") {
        wrap.appendChild(inp);
        wrap.appendChild(btn);
        stActs.appendChild(wrap);
      }
    }
  }

  function syncStreetStageW46() {
    var stMeta = getEl("v05StreetSpotMeta");
    var stActs = getEl("v05StreetActions");
    if (stMeta || stActs) appendStreetMeta(stMeta, stActs);
  }

  function refresh() {
    if (state.inflight) return Promise.resolve(state);
    if (typeof fetch !== "function") return Promise.resolve(state);
    state.inflight = true;
    return Promise.all([
      safeFetchJson("/api/v05/home-craft"),
      safeFetchJson("/api/v08/living-traces")
    ]).then(function (pair) {
      if (pair[0]) state.homeCraft = pair[0];
      if (pair[1]) state.livingTraces = pair[1];
      state.lastFetchedAt = Date.now();
      syncMoonbeamAndCup();
      syncStreetStageW46();
      var popMeta = getEl("v05PopMetaList");
      var popEl = getEl("v05SpotPopover");
      if (popMeta && popEl && popEl.style && popEl.style.display !== "none") {
        appendPopMetaCues(popMeta, getAttrSafe(popEl, "data-spot"));
      }
      return state;
    }).then(function (s) {
      state.inflight = false;
      return s;
    }, function () {
      state.inflight = false;
      return state;
    });
  }

  window.NyairoW46RoomStage = {
    _state: state,
    refresh: refresh,
    syncMoonbeamAndCup: syncMoonbeamAndCup,
    appendPopMetaCues: appendPopMetaCues,
    appendStreetMeta: appendStreetMeta,
    syncStreetStageW46: syncStreetStageW46,
    deriveCh111Cues: deriveCh111Cues
  };
})();
