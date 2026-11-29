(function () {
  "use strict";

  const MUTE_KEY = "nyairo.v05.ambientMuted";
  const CHANNEL_KEY = "nyairo.v05.radioChannel";
  const FREQ_KEY = "nyairo.v05.radioFreqMHz";
  const VALID_SEASONS = { spring: true, summer: true, autumn: true, winter: true };
  const BUOY_CANDIDATES = [91.8, 96.4, 98.4, 99.6, 103.6];

  const CHANNELS = [
    { id: "window_rain", label: "窗檐雨丝声", freqMHz: 89.6, freqClosed: 260, freqWide: 1750, q: 0.9, baseVol: 0.032 },
    { id: "shore_breeze", label: "潮声远风", freqMHz: 94.2, freqClosed: 220, freqWide: 1480, q: 1.4, baseVol: 0.024 },
    { id: "harbor_ferry", label: "晴昼街角底噪", freqMHz: 101.8, freqClosed: 300, freqWide: 1180, q: 1.1, baseVol: 0.015 },
    { id: "late_night_static", label: "深夜短波电台", freqMHz: 105.6, freqClosed: 420, freqWide: 1320, q: 2.2, baseVol: 0.018 }
  ];

  let audioCtx = null;
  let sharedNoiseBuf = null;
  let noiseNode = null;
  let filterNode = null;
  let gainNode = null;
  let seasonGraph = null;
  let springShimmerTimer = 0;

  // Transient Ch. 116 paper-cone tuning static branch (strictly zero idle nodes at rest)
  let tuningSrcNode = null;
  let tuningBpNode = null;
  let tuningLpNode = null;
  let tuningGainNode = null;
  let tuningStaticConnected = false;
  let tuningRampTimer = 0;
  let tuningCleanupTimer = 0;
  let lastBuoyChimeAtMs = 0;

  let isActive = false;
  let curWeather = "clear";
  let curWinState = "closed";
  let curSeason = defaultCalendarSeason();
  let curDateStr = "";
  let curHourOverride = null;
  let curChannelId = loadChannel();
  let curFreqMHz = loadInitialFreq();

  function defaultCalendarSeason() {
    const m = (new Date()).getMonth() + 1;
    if (m >= 3 && m <= 5) return "spring";
    if (m >= 6 && m <= 8) return "summer";
    if (m >= 9 && m <= 11) return "autumn";
    return "winter";
  }

  function todayDateStr() {
    const d = new Date();
    const y = d.getFullYear();
    const m = String(d.getMonth() + 1).padStart(2, "0");
    const day = String(d.getDate()).padStart(2, "0");
    return y + "-" + m + "-" + day;
  }

  function normalizeSeason(raw) {
    const s = String(raw || "").trim().toLowerCase();
    return VALID_SEASONS[s] ? s : "";
  }

  function clampNum(v, lo, hi) {
    const n = Number(v);
    if (!Number.isFinite(n)) return lo;
    return Math.max(lo, Math.min(hi, n));
  }

  function roundFreq(mhz) {
    return Math.round(clampNum(mhz, 88.0, 108.0) * 10) / 10;
  }

  function fnv1a32(str) {
    const s = String(str || "");
    let h = 0x811c9dc5;
    for (let i = 0; i < s.length; i++) {
      h ^= s.charCodeAt(i);
      h = Math.imul(h, 0x01000193) >>> 0;
    }
    return h >>> 0;
  }

  function computeHiddenBuoyFreq(dateStr, weather, hour) {
    const w = String(weather != null ? weather : curWeather || "").toLowerCase();
    const hr = (hour != null && Number.isFinite(Number(hour)))
      ? Number(hour)
      : (curHourOverride != null ? curHourOverride : (new Date()).getHours());
    const isRainOrFog = /rain|drizzle|shower|fog|mist/.test(w);
    const isLateNight = hr >= 22 || hr < 4;
    if (!isRainOrFog || !isLateNight) return null;
    const dKey = String(dateStr || curDateStr || todayDateStr()).trim() || todayDateStr();
    const idx = fnv1a32(dKey) % BUOY_CANDIDATES.length;
    return BUOY_CANDIDATES[idx];
  }

  function loadMuted() {
    try { return localStorage.getItem(MUTE_KEY) === "1"; } catch (e) { return false; }
  }

  function saveMuted(muted) {
    try { localStorage.setItem(MUTE_KEY, muted ? "1" : "0"); } catch (e) {}
  }

  function loadChannel() {
    try {
      const saved = localStorage.getItem(CHANNEL_KEY) || "";
      if (CHANNELS.some(c => c.id === saved)) return saved;
    } catch (e) {}
    return CHANNELS[0].id;
  }

  function loadInitialFreq() {
    try {
      const raw = localStorage.getItem(FREQ_KEY);
      if (raw != null && raw !== "") {
        const parsed = Number(raw);
        if (Number.isFinite(parsed) && parsed >= 88.0 && parsed <= 108.0) {
          return roundFreq(parsed);
        }
      }
    } catch (e) {}
    const ch = CHANNELS.find(c => c.id === curChannelId) || CHANNELS[0];
    return ch.freqMHz;
  }

  function activeChannel() {
    return CHANNELS.find(c => c.id === curChannelId) || CHANNELS[0];
  }

  function windowOpenRatio() {
    const normWin = String(curWinState || "closed").toLowerCase();
    const ratioMap = { closed: 0.0, cracked: 0.28, ajar: 0.28, half: 0.62, open: 0.62, wide: 1.0 };
    return ratioMap[normWin] != null ? ratioMap[normWin] : 0.25;
  }

  function evaluateFrequencyLock(freqMHz) {
    const f = roundFreq(freqMHz);
    const buoyFreq = computeHiddenBuoyFreq();
    let bestStation = null;
    let bestDist = Infinity;
    for (let i = 0; i < CHANNELS.length; i++) {
      const d = Math.abs(f - CHANNELS[i].freqMHz);
      if (d < bestDist) {
        bestDist = d;
        bestStation = CHANNELS[i];
      }
    }
    const lockRadius = 0.6;
    let stationLock = bestDist <= lockRadius ? +(1 - bestDist / lockRadius).toFixed(3) : 0;
    let buoyDist = buoyFreq != null ? Math.abs(f - buoyFreq) : Infinity;
    let buoyLock = buoyDist <= lockRadius ? +(1 - buoyDist / lockRadius).toFixed(3) : 0;

    if (buoyFreq != null && buoyLock > stationLock && buoyDist <= 0.45) {
      return {
        freqMHz: f,
        stationId: "weather_buoy",
        stationLabel: "雨夜气象浮标",
        magicEyeLock: buoyLock,
        isBuoy: true,
        isBuoyLocked: buoyDist <= 0.25,
        buoyFreqMHz: buoyFreq
      };
    }

    const locked = bestStation && bestDist <= 0.35;
    return {
      freqMHz: f,
      stationId: locked ? bestStation.id : "between_bands",
      stationLabel: locked ? bestStation.label : "波段微噪",
      magicEyeLock: stationLock,
      isBuoy: false,
      isBuoyLocked: false,
      buoyFreqMHz: buoyFreq
    };
  }

  function stopSpringShimmerTimer() {
    if (springShimmerTimer) {
      clearTimeout(springShimmerTimer);
      springShimmerTimer = 0;
    }
  }

  function clearTuningStaticTimers() {
    if (tuningRampTimer) {
      clearTimeout(tuningRampTimer);
      tuningRampTimer = 0;
    }
    if (tuningCleanupTimer) {
      clearTimeout(tuningCleanupTimer);
      tuningCleanupTimer = 0;
    }
  }

  function disconnectTuningStaticNow() {
    clearTuningStaticTimers();
    if (tuningSrcNode) {
      try { tuningSrcNode.stop(); } catch (e) {}
      try { tuningSrcNode.disconnect(); } catch (e) {}
      tuningSrcNode = null;
    }
    if (tuningBpNode) {
      try { tuningBpNode.disconnect(); } catch (e) {}
      tuningBpNode = null;
    }
    if (tuningLpNode) {
      try { tuningLpNode.disconnect(); } catch (e) {}
      tuningLpNode = null;
    }
    if (tuningGainNode) {
      try { tuningGainNode.disconnect(); } catch (e) {}
      tuningGainNode = null;
    }
    tuningStaticConnected = false;
  }

  function scheduleTuningStaticSettle() {
    clearTuningStaticTimers();
    // Settle timer: ramp down over 30ms so total disconnect completes cleanly at 200ms after motion stops.
    tuningRampTimer = setTimeout(() => {
      tuningRampTimer = 0;
      if (!tuningStaticConnected || !audioCtx || !tuningGainNode) {
        disconnectTuningStaticNow();
        return;
      }
      const now = audioCtx.currentTime;
      try {
        tuningGainNode.gain.cancelScheduledValues(now);
        const curVal = Math.max(0.0001, tuningGainNode.gain.value || 0.0001);
        tuningGainNode.gain.setValueAtTime(curVal, now);
        tuningGainNode.gain.linearRampToValueAtTime(0.0001, now + 0.03);
        if (tuningSrcNode) tuningSrcNode.stop(now + 0.032);
      } catch (e) {}
      tuningCleanupTimer = setTimeout(() => {
        tuningCleanupTimer = 0;
        disconnectTuningStaticNow();
      }, 30);
    }, 170);
  }

  function activateTuningStatic(lockStrength) {
    if (!isActive || loadMuted()) {
      disconnectTuningStaticNow();
      return;
    }
    if (!ensureGraph() || !audioCtx || !sharedNoiseBuf) return;
    if (audioCtx.state === "suspended") {
      try { audioCtx.resume(); } catch (e) {}
    }
    clearTuningStaticTimers();
    const targetGain = Math.max(0.0001, 0.016 * (1 - clampNum(lockStrength, 0, 1)));
    const now = audioCtx.currentTime;

    if (!tuningStaticConnected || !tuningGainNode) {
      disconnectTuningStaticNow();
      try {
        tuningSrcNode = audioCtx.createBufferSource();
        tuningSrcNode.buffer = sharedNoiseBuf;
        tuningSrcNode.loop = true;

        tuningBpNode = audioCtx.createBiquadFilter();
        tuningBpNode.type = "bandpass";
        tuningBpNode.frequency.setValueAtTime(950, now);
        tuningBpNode.Q.setValueAtTime(1.3, now);

        tuningLpNode = audioCtx.createBiquadFilter();
        tuningLpNode.type = "lowpass";
        tuningLpNode.frequency.setValueAtTime(2400, now);

        tuningGainNode = audioCtx.createGain();
        tuningGainNode.gain.setValueAtTime(0.0001, now);
        tuningGainNode.gain.linearRampToValueAtTime(targetGain, now + 0.02);

        tuningSrcNode
          .connect(tuningBpNode)
          .connect(tuningLpNode)
          .connect(tuningGainNode)
          .connect(audioCtx.destination);
        tuningSrcNode.start(now);
        tuningStaticConnected = true;
      } catch (e) {
        disconnectTuningStaticNow();
        return;
      }
    } else {
      try {
        tuningGainNode.gain.cancelScheduledValues(now);
        tuningGainNode.gain.setTargetAtTime(targetGain, now, 0.025);
      } catch (e) {}
    }
    scheduleTuningStaticSettle();
  }

  function playBuoyChime(force) {
    const nowMs = Date.now();
    if (!force && (nowMs - lastBuoyChimeAtMs) < 4000) return false;
    if (!isActive || loadMuted()) return false;
    if (!ensureGraph() || !audioCtx) return false;
    if (audioCtx.state === "suspended") {
      try { audioCtx.resume(); } catch (e) {}
    }
    lastBuoyChimeAtMs = nowMs;
    const now = audioCtx.currentTime;
    const lp = audioCtx.createBiquadFilter();
    lp.type = "lowpass";
    lp.frequency.setValueAtTime(900, now);
    lp.connect(audioCtx.destination);

    const notes = [
      { freq: 528, startOffset: 0, dur: 0.18 },
      { freq: 660, startOffset: 0.18, dur: 0.24 }
    ];
    let lastOsc = null;
    notes.forEach(n => {
      const osc = audioCtx.createOscillator();
      const env = audioCtx.createGain();
      const t0 = now + n.startOffset;
      osc.type = "sine";
      osc.frequency.setValueAtTime(n.freq, t0);
      env.gain.setValueAtTime(0.0001, t0);
      env.gain.linearRampToValueAtTime(0.011, t0 + 0.025);
      env.gain.exponentialRampToValueAtTime(0.0001, t0 + n.dur);
      osc.connect(env).connect(lp);
      osc.start(t0);
      osc.stop(t0 + n.dur + 0.02);
      lastOsc = osc;
    });
    if (lastOsc) {
      lastOsc.onended = () => {
        try { lp.disconnect(); } catch (e) {}
      };
    }
    return true;
  }

  function playPaperCrumple() {
    if (loadMuted()) return false;
    if (!isActive && !audioCtx) return false;
    if (!ensureGraph() || !audioCtx || !sharedNoiseBuf) return false;
    if (audioCtx.state === "suspended") {
      try { audioCtx.resume(); } catch (e) {}
    }
    const now = audioCtx.currentTime;
    const bursts = [
      { offset: 0.0, dur: 0.065, freq: 1650, q: 2.1, peak: 0.022 },
      { offset: 0.072, dur: 0.075, freq: 2350, q: 2.4, peak: 0.024 },
      { offset: 0.155, dur: 0.085, freq: 1850, q: 1.9, peak: 0.018 }
    ];
    bursts.forEach(b => {
      const src = audioCtx.createBufferSource();
      src.buffer = sharedNoiseBuf;
      const bp = audioCtx.createBiquadFilter();
      bp.type = "bandpass";
      bp.frequency.setValueAtTime(b.freq, now + b.offset);
      bp.Q.setValueAtTime(b.q, now + b.offset);
      const env = audioCtx.createGain();
      const t0 = now + b.offset;
      env.gain.setValueAtTime(0.0001, t0);
      env.gain.linearRampToValueAtTime(b.peak, t0 + 0.012);
      env.gain.exponentialRampToValueAtTime(0.0001, t0 + b.dur);
      src.connect(bp).connect(env).connect(audioCtx.destination);
      src.start(t0, Math.random() * 0.8, b.dur + 0.015);
      src.onended = () => {
        try { src.disconnect(); } catch (e) {}
        try { bp.disconnect(); } catch (e) {}
        try { env.disconnect(); } catch (e) {}
      };
    });
    return true;
  }

  function tuneRadioFrequency(freqMHz, opts) {
    const f = roundFreq(freqMHz);
    curFreqMHz = f;
    try { localStorage.setItem(FREQ_KEY, String(f)); } catch (e) {}

    const lock = evaluateFrequencyLock(f);
    if (lock.stationId && CHANNELS.some(c => c.id === lock.stationId)) {
      curChannelId = lock.stationId;
      try { localStorage.setItem(CHANNEL_KEY, curChannelId); } catch (e) {}
    }

    const silent = !!(opts && opts.silent);
    if (!silent) {
      activateTuningStatic(lock.magicEyeLock);
      if (lock.isBuoyLocked) {
        playBuoyChime(false);
      }
    }
    applyFilter();
    return getRadioState();
  }

  function getRadioState() {
    const lock = evaluateFrequencyLock(curFreqMHz);
    return {
      freqMHz: lock.freqMHz,
      stationId: lock.stationId,
      stationLabel: lock.stationLabel,
      magicEyeLock: lock.magicEyeLock,
      isBuoy: lock.isBuoy,
      buoyFreqMHz: lock.buoyFreqMHz,
      tuningStaticConnected: tuningStaticConnected,
      stations: CHANNELS.map(c => ({ id: c.id, label: c.label, freqMHz: c.freqMHz }))
    };
  }

  function playSpringHarmonicShimmer() {
    if (!isActive || loadMuted() || curSeason !== "spring") return;
    if (!audioCtx || audioCtx.state !== "running") return;
    const now = audioCtx.currentTime;
    const ratio = windowOpenRatio();
    const peak = Math.min(0.008, (0.0032 + 0.0044 * ratio));
    const pairs = [
      [784, 1175],
      [880, 1318],
      [659, 988]
    ];
    const pick = pairs[Math.floor(Math.random() * pairs.length)];
    for (let i = 0; i < pick.length; i++) {
      const osc = audioCtx.createOscillator();
      const env = audioCtx.createGain();
      const t0 = now + i * 0.14;
      osc.type = "sine";
      osc.frequency.setValueAtTime(pick[i], t0);
      env.gain.setValueAtTime(0.0001, t0);
      env.gain.linearRampToValueAtTime(i === 0 ? peak : peak * 0.72, t0 + 0.06);
      env.gain.exponentialRampToValueAtTime(0.0001, t0 + 0.62);
      osc.connect(env).connect(audioCtx.destination);
      osc.start(t0);
      osc.stop(t0 + 0.66);
    }
  }

  function syncSpringShimmerTimer() {
    const shouldRun = isActive && !loadMuted() && curSeason === "spring";
    if (!shouldRun) {
      stopSpringShimmerTimer();
      return;
    }
    if (springShimmerTimer) return;
    const scheduleNext = () => {
      springShimmerTimer = setTimeout(() => {
        springShimmerTimer = 0;
        if (!isActive || loadMuted() || curSeason !== "spring") return;
        playSpringHarmonicShimmer();
        scheduleNext();
      }, 6500 + Math.floor(Math.random() * 5500));
    };
    scheduleNext();
  }

  function buildSeasonalGraph(ctx, sharedBuf) {
    // 1) Spring: soft ~680Hz bandpass breeze with slow gust modulation
    const springSrc = ctx.createBufferSource();
    springSrc.buffer = sharedBuf;
    springSrc.loop = true;
    const springBand = ctx.createBiquadFilter();
    springBand.type = "bandpass";
    springBand.frequency.value = 680;
    springBand.Q.value = 1.6;
    const springMod = ctx.createGain();
    springMod.gain.value = 0.72;
    const springLfo = ctx.createOscillator();
    springLfo.type = "sine";
    springLfo.frequency.value = 0.14;
    const springLfoDepth = ctx.createGain();
    springLfoDepth.gain.value = 0.24;
    springLfo.connect(springLfoDepth).connect(springMod.gain);
    const springGain = ctx.createGain();
    springGain.gain.value = 0;
    springSrc.connect(springBand).connect(springMod).connect(springGain).connect(ctx.destination);
    springSrc.start();
    springLfo.start();

    // 2) Summer: gentle evening cicada/cricket pulse (~3500Hz triangle + 4.5Hz AM)
    const summerOsc = ctx.createOscillator();
    summerOsc.type = "triangle";
    summerOsc.frequency.value = 3500;
    const summerBand = ctx.createBiquadFilter();
    summerBand.type = "bandpass";
    summerBand.frequency.value = 3500;
    summerBand.Q.value = 3.5;
    const summerMod = ctx.createGain();
    summerMod.gain.value = 0.52;
    const summerLfo = ctx.createOscillator();
    summerLfo.type = "sine";
    summerLfo.frequency.value = 4.5;
    const summerLfoDepth = ctx.createGain();
    summerLfoDepth.gain.value = 0.44;
    summerLfo.connect(summerLfoDepth).connect(summerMod.gain);
    const summerGain = ctx.createGain();
    summerGain.gain.value = 0;
    summerOsc.connect(summerBand).connect(summerMod).connect(summerGain).connect(ctx.destination);
    summerOsc.start();
    summerLfo.start();

    // 3) Autumn: crisp dry-leaf rustle (~1420Hz Q=2.2 bandpass + dual slow gust LFOs)
    const autumnSrc = ctx.createBufferSource();
    autumnSrc.buffer = sharedBuf;
    autumnSrc.loop = true;
    const autumnBand = ctx.createBiquadFilter();
    autumnBand.type = "bandpass";
    autumnBand.frequency.value = 1420;
    autumnBand.Q.value = 2.2;
    const autumnMod = ctx.createGain();
    autumnMod.gain.value = 0.62;
    const autumnLfoA = ctx.createOscillator();
    autumnLfoA.type = "sine";
    autumnLfoA.frequency.value = 0.18;
    const autumnLfoADepth = ctx.createGain();
    autumnLfoADepth.gain.value = 0.22;
    const autumnLfoB = ctx.createOscillator();
    autumnLfoB.type = "sine";
    autumnLfoB.frequency.value = 0.07;
    const autumnLfoBDepth = ctx.createGain();
    autumnLfoBDepth.gain.value = 0.14;
    autumnLfoA.connect(autumnLfoADepth).connect(autumnMod.gain);
    autumnLfoB.connect(autumnLfoBDepth).connect(autumnMod.gain);
    const autumnGain = ctx.createGain();
    autumnGain.gain.value = 0;
    autumnSrc.connect(autumnBand).connect(autumnMod).connect(autumnGain).connect(ctx.destination);
    autumnSrc.start();
    autumnLfoA.start();
    autumnLfoB.start();

    // 4) Winter: muffled 190Hz cold window draft + ultra-soft 108Hz indoor warm hum
    const winterDraftSrc = ctx.createBufferSource();
    winterDraftSrc.buffer = sharedBuf;
    winterDraftSrc.loop = true;
    const winterDraftLp = ctx.createBiquadFilter();
    winterDraftLp.type = "lowpass";
    winterDraftLp.frequency.value = 190;
    winterDraftLp.Q.value = 1.1;
    const winterDraftSub = ctx.createGain();
    winterDraftSub.gain.value = 0.72;
    const winterHumOsc = ctx.createOscillator();
    winterHumOsc.type = "sine";
    winterHumOsc.frequency.value = 108;
    const winterHumSub = ctx.createGain();
    winterHumSub.gain.value = 0.24;
    const winterGain = ctx.createGain();
    winterGain.gain.value = 0;
    winterDraftSrc.connect(winterDraftLp).connect(winterDraftSub).connect(winterGain);
    winterHumOsc.connect(winterHumSub).connect(winterGain);
    winterGain.connect(ctx.destination);
    winterDraftSrc.start();
    winterHumOsc.start();

    return {
      springGain,
      springBand,
      summerGain,
      autumnGain,
      autumnBand,
      winterGain,
      winterDraftLp
    };
  }

  function ensureGraph() {
    if (audioCtx) return true;
    const AC = window.AudioContext || window.webkitAudioContext;
    if (!AC) return false;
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
    sharedNoiseBuf = buf;
    noiseNode = audioCtx.createBufferSource();
    noiseNode.buffer = buf;
    noiseNode.loop = true;
    filterNode = audioCtx.createBiquadFilter();
    filterNode.type = "lowpass";
    gainNode = audioCtx.createGain();
    gainNode.gain.value = 0;
    noiseNode.connect(filterNode).connect(gainNode).connect(audioCtx.destination);
    noiseNode.start();
    seasonGraph = buildSeasonalGraph(audioCtx, buf);
    return true;
  }

  function applySeasonalGains(ratio, enabled) {
    if (!audioCtx || !seasonGraph) return;
    const now = audioCtx.currentTime;
    const winScale = 0.38 + 0.62 * ratio;

    // Gentle frequency opening as the east window opens wider
    seasonGraph.springBand.frequency.setTargetAtTime(560 + 240 * ratio, now, 0.12);
    seasonGraph.autumnBand.frequency.setTargetAtTime(1180 + 460 * ratio, now, 0.12);
    seasonGraph.winterDraftLp.frequency.setTargetAtTime(150 + 90 * ratio, now, 0.12);

    const springVol = (enabled && curSeason === "spring") ? Math.min(0.008, 0.0074 * winScale) : 0;
    const summerVol = (enabled && curSeason === "summer") ? Math.min(0.006, 0.0056 * winScale) : 0;
    const autumnVol = (enabled && curSeason === "autumn") ? Math.min(0.011, 0.0106 * winScale) : 0;
    const winterVol = (enabled && curSeason === "winter") ? Math.min(0.008, 0.0076 * (0.45 + 0.55 * ratio)) : 0;

    const tc = enabled ? 0.1 : 0.04;
    seasonGraph.springGain.gain.setTargetAtTime(springVol, now, tc);
    seasonGraph.summerGain.gain.setTargetAtTime(summerVol, now, tc);
    seasonGraph.autumnGain.gain.setTargetAtTime(autumnVol, now, tc);
    seasonGraph.winterGain.gain.setTargetAtTime(winterVol, now, tc);
  }

  function applyFilter() {
    const enabled = isActive && !loadMuted();
    if (!enabled) {
      stopSpringShimmerTimer();
      disconnectTuningStaticNow();
    }
    if (!audioCtx || !filterNode || !gainNode) return;
    const ch = activeChannel();
    const wStr = String(curWeather || "").toLowerCase();
    const isRain = wStr.indexOf("rain") >= 0 || wStr.indexOf("drizzle") >= 0 || wStr.indexOf("shower") >= 0;
    const ratio = windowOpenRatio();
    const freq = ch.freqClosed + (ch.freqWide - ch.freqClosed) * ratio;
    filterNode.Q.setTargetAtTime(ch.q, audioCtx.currentTime, 0.08);
    filterNode.frequency.setTargetAtTime(freq, audioCtx.currentTime, 0.08);
    const rainMul = isRain ? 1.35 : 0.72;
    const vol = enabled ? Math.min(0.06, ch.baseVol * rainMul) : 0;
    gainNode.gain.setTargetAtTime(vol, audioCtx.currentTime, enabled ? 0.08 : 0.04);
    applySeasonalGains(ratio, enabled);
    syncSpringShimmerTimer();
  }

  function setSeason(season) {
    const norm = normalizeSeason(season);
    if (norm) curSeason = norm;
    applyFilter();
    return curSeason;
  }

  function syncEnvironment(weather, windowState, season) {
    const dateStr = arguments.length > 3 ? arguments[3] : undefined;
    const hourOverride = arguments.length > 4 ? arguments[4] : undefined;
    if (weather != null) curWeather = String(weather);
    if (windowState != null) curWinState = String(windowState);
    if (season != null) {
      const norm = normalizeSeason(season);
      if (norm) curSeason = norm;
    }
    if (dateStr !== undefined) {
      curDateStr = dateStr ? String(dateStr) : "";
    }
    if (hourOverride !== undefined) {
      curHourOverride = (hourOverride != null && Number.isFinite(Number(hourOverride))) ? Number(hourOverride) : null;
    }
    applyFilter();
  }

  function toggle() {
    isActive = !isActive;
    saveMuted(!isActive);
    if (isActive) {
      if (!ensureGraph()) {
        isActive = false;
        stopSpringShimmerTimer();
        disconnectTuningStaticNow();
        return false;
      }
      if (audioCtx.state === "suspended") {
        try { audioCtx.resume(); } catch (e) {}
      }
    } else {
      stopSpringShimmerTimer();
      disconnectTuningStaticNow();
    }
    applyFilter();
    return isActive;
  }

  function setChannel(channelId) {
    const found = CHANNELS.find(c => c.id === channelId);
    if (!found) return activeChannel();
    curChannelId = found.id;
    curFreqMHz = found.freqMHz;
    try {
      localStorage.setItem(CHANNEL_KEY, channelId);
      localStorage.setItem(FREQ_KEY, String(curFreqMHz));
    } catch (e) {}
    applyFilter();
    return activeChannel();
  }

  function playMicroTone(freqStart, freqEnd, durSec, peakGain) {
    if (loadMuted() || !isActive) return false;
    if (!ensureGraph() || !audioCtx) return false;
    if (audioCtx.state === "suspended") {
      try { audioCtx.resume(); } catch (e) {}
    }
    const now = audioCtx.currentTime;
    const osc = audioCtx.createOscillator();
    const env = audioCtx.createGain();
    osc.type = "triangle";
    osc.frequency.setValueAtTime(freqStart, now);
    osc.frequency.exponentialRampToValueAtTime(Math.max(40, freqEnd), now + durSec);
    env.gain.setValueAtTime(0.0001, now);
    env.gain.linearRampToValueAtTime(peakGain, now + 0.015);
    env.gain.exponentialRampToValueAtTime(0.0001, now + durSec);
    osc.connect(env).connect(audioCtx.destination);
    osc.start(now);
    osc.stop(now + durSec + 0.02);
    return true;
  }

  window.addEventListener("beforeunload", () => {
    stopSpringShimmerTimer();
    disconnectTuningStaticNow();
  });

  window.NyairoAmbientSoundscape = {
    channels: CHANNELS.slice(),
    isActive: () => isActive && !loadMuted(),
    activeChannel,
    setChannel,
    setSeason,
    getSeason: () => curSeason,
    syncEnvironment,
    toggle,
    tuneRadioFrequency,
    computeHiddenBuoyFreq,
    playPaperCrumple,
    playBuoyChime,
    getRadioState,
    playPageTurn: () => playMicroTone(520, 290, 0.09, 0.018),
    playCupSet: () => playMicroTone(880, 410, 0.11, 0.022),
    playRainDrop: () => playMicroTone(1120, 620, 0.07, 0.014),
    applyPocketTapeRecipe(recipe) {
      if (!recipe || typeof recipe !== "object") return;
      const baseFreq = clampNum(recipe.base_freq_hz, 60, 4000);
      const masterGain = clampNum(recipe.master_gain, 0, 0.35);
      const muffleFactor = clampNum(recipe.window_open_muffle_factor, 0, 1);
      if (recipe.base_freq_hz != null && filterNode) {
        try { filterNode.frequency.setTargetAtTime(baseFreq, audioCtx ? audioCtx.currentTime : 0, 0.05); } catch (_) {}
      }
      if (recipe.master_gain != null && gainNode) {
        try { gainNode.gain.setTargetAtTime(masterGain, audioCtx ? audioCtx.currentTime : 0, 0.05); } catch (_) {}
      }
      if (recipe.window_open_muffle_factor != null) {
        window.__nyairoTapeMuffleFactor = muffleFactor;
        const ch = CHANNELS.find(c => c.id === curChannelId) || CHANNELS[0];
        if (ch && filterNode && audioCtx) {
          const isOpen = curWinState === "open" || curWinState === "ajar";
          const targetFreq = isOpen
            ? ch.freqWide * (1 - muffleFactor) + ch.freqClosed * muffleFactor
            : ch.freqClosed;
          try { filterNode.frequency.setTargetAtTime(clampNum(targetFreq, 60, 4000), audioCtx.currentTime, 0.08); } catch (_) {}
        }
      }
    }
  };
})();
