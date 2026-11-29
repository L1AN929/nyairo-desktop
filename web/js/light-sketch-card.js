(function () {
  "use strict";

  const CORKBOARD_STORAGE_KEY = "nyairo.v05.corkboardPins";
  const MAX_CORKBOARD_PINS = 6;

  const SEASON_META = {
    spring: {
      labelCN: "春日",
      defaultTerm: "春分",
      paperA: "#f8f4ec",
      paperB: "#e8efe5",
      border: "rgba(92, 122, 98, 0.30)",
      skyA: "#d8edf2",
      skyB: "#f6e3ea",
      frame: "#7b8d7a",
      beam: "rgba(182, 224, 194, 0.36)",
      stamp: "#567d62",
      inkTitle: "#2f3d32",
      inkSub: "#5a6b5e"
    },
    summer: {
      labelCN: "夏时",
      defaultTerm: "夏至",
      paperA: "#f9f6ea",
      paperB: "#ebe6d3",
      border: "rgba(74, 114, 134, 0.28)",
      skyA: "#9cd1f2",
      skyB: "#daf0fc",
      frame: "#6d7d69",
      beam: "rgba(255, 244, 186, 0.44)",
      stamp: "#3c6f8e",
      inkTitle: "#2a3842",
      inkSub: "#576770"
    },
    autumn: {
      labelCN: "秋意",
      defaultTerm: "秋分",
      paperA: "#f7ede0",
      paperB: "#ead5bc",
      border: "rgba(138, 86, 52, 0.28)",
      skyA: "#f0be7e",
      skyB: "#fce3ba",
      frame: "#8b6d50",
      beam: "rgba(232, 162, 78, 0.32)",
      stamp: "#9c563a",
      inkTitle: "#3a2c20",
      inkSub: "#6c5947"
    },
    winter: {
      labelCN: "冬景",
      defaultTerm: "冬至",
      paperA: "#edf1f7",
      paperB: "#dde4ef",
      border: "rgba(76, 98, 126, 0.30)",
      skyA: "#8ea6c2",
      skyB: "#c8d7e8",
      frame: "#64768d",
      beam: "rgba(210, 226, 245, 0.28)",
      stamp: "#4a6687",
      inkTitle: "#253142",
      inkSub: "#54657a"
    }
  };

  function resolveSeasonKey(raw) {
    const s = String(raw || "").trim().toLowerCase();
    if (SEASON_META[s]) return s;
    const m = (new Date()).getMonth() + 1;
    if (m >= 3 && m <= 5) return "spring";
    if (m >= 6 && m <= 8) return "summer";
    if (m >= 9 && m <= 11) return "autumn";
    return "winter";
  }

  function drawSpringMotif(ctx, isNight) {
    // Soft diagonal spring beam across paper
    ctx.save();
    ctx.fillStyle = isNight ? "rgba(176, 220, 192, 0.14)" : SEASON_META.spring.beam;
    ctx.beginPath();
    ctx.moveTo(42, 170);
    ctx.lineTo(208, 170);
    ctx.lineTo(312, 294);
    ctx.lineTo(108, 294);
    ctx.closePath();
    ctx.fill();

    // Sprout twigs along window sill
    ctx.strokeStyle = isNight ? "rgba(134, 192, 148, 0.65)" : "#689872";
    ctx.lineWidth = 1.6;
    ctx.beginPath();
    ctx.moveTo(46, 168);
    ctx.quadraticCurveTo(54, 152, 68, 146);
    ctx.moveTo(56, 158);
    ctx.quadraticCurveTo(66, 158, 76, 152);
    ctx.stroke();
    ctx.fillStyle = isNight ? "rgba(154, 212, 164, 0.72)" : "#7ab082";
    ctx.beginPath();
    ctx.ellipse(71, 144, 6, 3.2, -0.45, 0, Math.PI * 2);
    ctx.fill();
    ctx.beginPath();
    ctx.ellipse(80, 151, 5, 2.8, 0.25, 0, Math.PI * 2);
    ctx.fill();

    // 5 drifting sakura petals
    const petals = [
      [78, 66, -0.4],
      [158, 84, 0.5],
      [194, 126, -0.7],
      [238, 168, 0.35],
      [284, 198, -0.25]
    ];
    for (let i = 0; i < petals.length; i++) {
      const p = petals[i];
      ctx.save();
      ctx.translate(p[0], p[1]);
      ctx.rotate(p[2]);
      ctx.fillStyle = i % 2 === 0
        ? (isNight ? "rgba(244, 188, 204, 0.65)" : "rgba(238, 162, 182, 0.82)")
        : (isNight ? "rgba(250, 214, 224, 0.55)" : "rgba(246, 196, 210, 0.86)");
      ctx.beginPath();
      ctx.ellipse(0, 0, 5.2, 2.7, 0, 0, Math.PI * 2);
      ctx.fill();
      ctx.restore();
    }
    ctx.restore();
  }

  function drawSummerMotif(ctx, isNight) {
    ctx.save();
    // High bright sunbeam
    ctx.fillStyle = isNight ? "rgba(246, 226, 164, 0.14)" : SEASON_META.summer.beam;
    ctx.beginPath();
    ctx.moveTo(52, 170);
    ctx.lineTo(192, 170);
    ctx.lineTo(256, 286);
    ctx.lineTo(94, 286);
    ctx.closePath();
    ctx.fill();

    // Dense green canopy silhouette clipped to window
    ctx.save();
    ctx.beginPath();
    ctx.rect(37, 37, 176, 132);
    ctx.clip();
    ctx.fillStyle = isNight ? "rgba(56, 108, 78, 0.62)" : "rgba(64, 126, 86, 0.72)";
    const canopy = [
      [54, 42, 24], [86, 38, 28], [122, 42, 22], [176, 40, 26], [206, 48, 24]
    ];
    for (let i = 0; i < canopy.length; i++) {
      ctx.beginPath();
      ctx.arc(canopy[i][0], canopy[i][1], canopy[i][2], 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.fillStyle = isNight ? "rgba(86, 146, 106, 0.45)" : "rgba(96, 162, 114, 0.52)";
    ctx.beginPath();
    ctx.arc(70, 52, 16, 0, Math.PI * 2);
    ctx.arc(192, 56, 17, 0, Math.PI * 2);
    ctx.fill();
    ctx.restore();

    // Dappled leaf shadows on floor/paper
    ctx.fillStyle = isNight ? "rgba(92, 148, 116, 0.16)" : "rgba(58, 108, 76, 0.14)";
    const dots = [
      [136, 212, 16, 6, -0.2],
      [182, 226, 19, 7, 0.18],
      [226, 206, 14, 5.5, -0.35],
      [258, 244, 17, 6.5, 0.25]
    ];
    for (let j = 0; j < dots.length; j++) {
      const d = dots[j];
      ctx.beginPath();
      ctx.ellipse(d[0], d[1], d[2], d[3], d[4], 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.restore();
  }

  function drawAutumnMotif(ctx, isNight) {
    ctx.save();
    // Long low amber diagonal sunbeam
    ctx.fillStyle = isNight ? "rgba(232, 168, 92, 0.16)" : SEASON_META.autumn.beam;
    ctx.beginPath();
    ctx.moveTo(40, 170);
    ctx.lineTo(212, 170);
    ctx.lineTo(378, 296);
    ctx.lineTo(132, 296);
    ctx.closePath();
    ctx.fill();

    // Ginkgo fan leaves
    const ginkgos = [
      [74, 86, -0.45],
      [172, 126, 0.35],
      [264, 174, -0.2]
    ];
    for (let i = 0; i < ginkgos.length; i++) {
      const g = ginkgos[i];
      ctx.save();
      ctx.translate(g[0], g[1]);
      ctx.rotate(g[2]);
      ctx.fillStyle = isNight ? "rgba(236, 186, 86, 0.72)" : "rgba(222, 160, 56, 0.88)";
      ctx.beginPath();
      ctx.moveTo(0, 5);
      ctx.arc(0, 5, 9, -Math.PI * 0.82, -Math.PI * 0.18);
      ctx.closePath();
      ctx.fill();
      ctx.restore();
    }

    // Maple / red leaves
    const maples = [
      [138, 72, 0.5],
      [226, 148, -0.6],
      [304, 198, 0.3]
    ];
    for (let j = 0; j < maples.length; j++) {
      const m = maples[j];
      ctx.save();
      ctx.translate(m[0], m[1]);
      ctx.rotate(m[2]);
      ctx.fillStyle = isNight ? "rgba(218, 114, 78, 0.70)" : "rgba(202, 92, 58, 0.84)";
      ctx.beginPath();
      ctx.moveTo(0, -6);
      ctx.lineTo(2.5, -1.5);
      ctx.lineTo(7, -1);
      ctx.lineTo(3, 2);
      ctx.lineTo(4.5, 6);
      ctx.lineTo(0, 3.2);
      ctx.lineTo(-4.5, 6);
      ctx.lineTo(-3, 2);
      ctx.lineTo(-7, -1);
      ctx.lineTo(-2.5, -1.5);
      ctx.closePath();
      ctx.fill();
      ctx.restore();
    }
    ctx.restore();
  }

  function drawWinterMotif(ctx, isNight) {
    ctx.save();
    // Crystalline inner glass frost rim on all 4 corners of window pane (36, 36, 178, 134)
    ctx.strokeStyle = isNight ? "rgba(220, 238, 255, 0.78)" : "rgba(255, 255, 255, 0.92)";
    ctx.fillStyle = isNight ? "rgba(214, 234, 255, 0.24)" : "rgba(248, 252, 255, 0.56)";
    ctx.lineWidth = 1.4;
    const corners = [
      [[37, 37], [70, 37], [54, 48], [37, 68]],
      [[213, 37], [180, 37], [196, 48], [213, 68]],
      [[37, 169], [70, 169], [54, 158], [37, 138]],
      [[213, 169], [180, 169], [196, 158], [213, 138]]
    ];
    for (let i = 0; i < corners.length; i++) {
      const c = corners[i];
      ctx.beginPath();
      ctx.moveTo(c[0][0], c[0][1]);
      ctx.lineTo(c[1][0], c[1][1]);
      ctx.lineTo(c[2][0], c[2][1]);
      ctx.lineTo(c[3][0], c[3][1]);
      ctx.closePath();
      ctx.fill();
      ctx.stroke();
    }

    // Soft snow flurries inside window pane
    ctx.fillStyle = isNight ? "rgba(236, 246, 255, 0.82)" : "rgba(255, 255, 255, 0.90)";
    const flakes = [
      [62, 64, 2.2], [94, 52, 1.8], [110, 88, 2.4], [146, 62, 2.0],
      [174, 82, 2.5], [190, 118, 1.9], [76, 126, 2.1], [156, 140, 2.0]
    ];
    for (let j = 0; j < flakes.length; j++) {
      ctx.beginPath();
      ctx.arc(flakes[j][0], flakes[j][1], flakes[j][2], 0, Math.PI * 2);
      ctx.fill();
    }

    // Warm amber desk lamp halo on right side
    const lampGrad = ctx.createRadialGradient(340, 168, 8, 340, 168, 86);
    lampGrad.addColorStop(0, isNight ? "rgba(248, 194, 112, 0.42)" : "rgba(242, 184, 102, 0.34)");
    lampGrad.addColorStop(1, "rgba(242, 184, 102, 0)");
    ctx.fillStyle = lampGrad;
    ctx.beginPath();
    ctx.arc(340, 168, 86, 0, Math.PI * 2);
    ctx.fill();

    // Small warm teacup silhouette & 3 rising wavy steam lines
    ctx.strokeStyle = isNight ? "rgba(242, 206, 152, 0.72)" : "rgba(138, 102, 68, 0.68)";
    ctx.lineWidth = 1.6;
    ctx.beginPath();
    ctx.roundRect ? ctx.roundRect(326, 174, 26, 18, 4) : ctx.rect(326, 174, 26, 18);
    ctx.stroke();
    ctx.beginPath();
    ctx.arc(354, 183, 5, -Math.PI / 2, Math.PI / 2);
    ctx.stroke();

    ctx.strokeStyle = isNight ? "rgba(245, 224, 190, 0.62)" : "rgba(166, 134, 102, 0.56)";
    ctx.lineWidth = 1.25;
    for (let s = 0; s < 3; s++) {
      const sx = 332 + s * 7;
      ctx.beginPath();
      ctx.moveTo(sx, 170);
      ctx.bezierCurveTo(sx - 4, 162, sx + 4, 154, sx - 1, 146);
      ctx.stroke();
    }
    ctx.restore();
  }

  function renderLightSketchDataURL(opts) {
    const o = opts || {};
    const title = String(o.title || "海堤午后光影笔记").slice(0, 26);
    const caption = String(o.caption || "风从东窗进来，杯口还留着余温").slice(0, 48);
    const clock = String(o.clock || "16:20").slice(0, 12);
    const weather = String(o.weather || "clear");
    const season = resolveSeasonKey(o.season);
    const pal = SEASON_META[season] || SEASON_META.autumn;
    const solarTerm = String(o.solarTerm || o.solar_term || pal.defaultTerm).trim().slice(0, 8);
    const isPreview = !!o.isPreview;

    const canvas = document.createElement("canvas");
    canvas.width = 480;
    canvas.height = 320;
    const ctx = canvas.getContext("2d");
    if (!ctx) return "";

    const wLow = weather.toLowerCase();
    const isNight = wLow.indexOf("night") >= 0 || wLow.indexOf("blackout") >= 0;
    const isRain = wLow.indexOf("rain") >= 0 || wLow.indexOf("drizzle") >= 0 || wLow.indexOf("shower") >= 0;

    // 1. Seasonal paper backdrop
    const grad = ctx.createLinearGradient(0, 0, 480, 320);
    grad.addColorStop(0, isNight ? "#1f2636" : pal.paperA);
    grad.addColorStop(1, isNight ? "#161c28" : pal.paperB);
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, 480, 320);

    // Subtle postcard border
    ctx.strokeStyle = isNight ? "rgba(255,255,255,0.22)" : pal.border;
    ctx.lineWidth = 2;
    ctx.strokeRect(14, 14, 452, 292);

    // 2. Window pane sky gradient
    const skyGrad = ctx.createLinearGradient(36, 36, 214, 170);
    if (isNight) {
      skyGrad.addColorStop(0, "#243047");
      skyGrad.addColorStop(1, "#334361");
    } else {
      skyGrad.addColorStop(0, pal.skyA);
      skyGrad.addColorStop(1, pal.skyB);
    }
    ctx.fillStyle = skyGrad;
    ctx.fillRect(36, 36, 178, 134);

    // 3. Seasonal motif artwork & light beam
    if (season === "spring") {
      drawSpringMotif(ctx, isNight);
    } else if (season === "summer") {
      drawSummerMotif(ctx, isNight);
    } else if (season === "winter") {
      drawWinterMotif(ctx, isNight);
    } else {
      drawAutumnMotif(ctx, isNight);
    }

    // Window pane wooden frame & mullions
    ctx.strokeStyle = isNight ? "#6e7a94" : pal.frame;
    ctx.lineWidth = 2;
    ctx.strokeRect(36, 36, 178, 134);
    ctx.beginPath();
    ctx.moveTo(125, 36);
    ctx.lineTo(125, 170);
    ctx.moveTo(36, 103);
    ctx.lineTo(214, 103);
    ctx.stroke();

    if (isRain) {
      ctx.strokeStyle = isNight ? "rgba(154,196,248,0.48)" : "rgba(86,128,168,0.46)";
      ctx.lineWidth = 1.5;
      for (let rx = 50; rx < 205; rx += 22) {
        ctx.beginPath();
        ctx.moveTo(rx, 46);
        ctx.lineTo(rx - 8, 84);
        ctx.stroke();
      }
    }

    // 4. Top-right double-lined solar-term postmark stamp
    const stampInk = isNight ? "#f4bb83" : pal.stamp;
    ctx.save();
    ctx.strokeStyle = stampInk;
    ctx.lineWidth = 1.6;
    ctx.strokeRect(326, 28, 126, 72);
    ctx.lineWidth = 0.9;
    ctx.strokeRect(330, 32, 118, 64);

    // Subtle double-ring postmark cancel arc
    ctx.globalAlpha = 0.38;
    ctx.beginPath();
    ctx.arc(326, 98, 16, -Math.PI * 0.55, Math.PI * 0.05);
    ctx.stroke();
    ctx.beginPath();
    ctx.arc(326, 98, 12, -Math.PI * 0.55, Math.PI * 0.05);
    ctx.stroke();
    ctx.globalAlpha = 1;

    ctx.fillStyle = stampInk;
    ctx.font = "bold 12px sans-serif";
    ctx.fillText("节气 · " + solarTerm, 340, 51);
    ctx.font = "11px sans-serif";
    ctx.fillText(clock + " · " + pal.labelCN, 340, 69);
    ctx.fillText(isPreview ? "预览试拍" : "实景明信片", 340, 86);
    ctx.restore();

    // 5. Caption & honest footer area
    ctx.fillStyle = isNight ? "#f1f5f9" : pal.inkTitle;
    ctx.font = "bold 18px sans-serif";
    ctx.fillText(title, 36, 224);
    ctx.fillStyle = isNight ? "#cbd5e1" : pal.inkSub;
    ctx.font = "13px sans-serif";
    ctx.fillText(caption, 36, 254);
    ctx.font = "11px sans-serif";
    const footerLine = isPreview
      ? ("NYAIRO 480x320 · " + pal.labelCN + "本地预览试拍（未改动实况）")
      : ("NYAIRO 480x320 · " + pal.labelCN + " · " + solarTerm + " 实景明信片");
    ctx.fillText(footerLine, 36, 286);

    return canvas.toDataURL("image/png");
  }

  function loadCorkboardPins() {
    try {
      const raw = localStorage.getItem(CORKBOARD_STORAGE_KEY);
      const arr = raw ? JSON.parse(raw) : [];
      return Array.isArray(arr) ? arr.slice(0, MAX_CORKBOARD_PINS) : [];
    } catch (e) {
      return [];
    }
  }

  function pinSketchToCorkboard(card) {
    const pins = loadCorkboardPins();
    const returned = [];
    if (pins.length >= MAX_CORKBOARD_PINS) {
      returned.push(pins.shift());
    }
    pins.push({
      id: "pin_" + Date.now(),
      title: String((card && card.title) || "轻手绘明信片").slice(0, 26),
      caption: String((card && card.caption) || "当刻光影").slice(0, 48),
      clock: String((card && card.clock) || ""),
      weather: String((card && card.weather) || "clear"),
      season: resolveSeasonKey(card && card.season),
      solarTerm: String((card && (card.solarTerm || card.solar_term)) || "").slice(0, 8),
      isPreview: !!(card && card.isPreview),
      pinnedAt: new Date().toISOString()
    });
    try { localStorage.setItem(CORKBOARD_STORAGE_KEY, JSON.stringify(pins)); } catch (e) {}
    return { pinned: pins, returnedToAlbum: returned };
  }

  window.NyairoLightSketch = {
    WIDTH: 480,
    HEIGHT: 320,
    MAX_CORKBOARD_PINS,
    renderLightSketchDataURL,
    loadCorkboardPins,
    pinSketchToCorkboard
  };
})();
