(() => {
  "use strict";

  const tx = (k, zh, v) => globalThis.CollieI18n
    ? globalThis.CollieI18n.t(k, v, zh)
    : v ? String(zh).replace(/\{(\w+)\}/g, (_, m) => v[m] ?? "") : zh;

  const RANGES = {
    "1h":  { span: 3600,       step: 10,   agg: false, stepZh: "10s（10s 原值档）",  stepEn: "10s (raw tier)" },
    "6h":  { span: 6 * 3600,   step: 60,   agg: true,  stepZh: "1m（10s+1m 聚合）",  stepEn: "1m (10s+1m rollup)" },
    "24h": { span: 24 * 3600,  step: 240,  agg: true,  stepZh: "4m（1m 档聚合）",    stepEn: "4m (1m rollup)" },
    "7d":  { span: 7 * 86400,  step: 1800, agg: true,  stepZh: "30m（1m 档聚合）",   stepEn: "30m (1m rollup)" },
    "30d": { span: 30 * 86400, step: 7200, agg: true,  stepZh: "2h（10m 档聚合）",   stepEn: "2h (10m rollup)" },
  };
  const RANGE_KEYS = ["1h", "6h", "24h", "7d", "30d"];

  const DEFAULT_WATERMARKS = {
    blackbox_mem_pct: 85,
    guard_mem_crit_pct: 92,
    guard_load_warn_per_core: 1.5,
    guard_load_crit_per_core: 3.0,
  };

  function fmtDurationShort(sec) {
    const s = Number(sec) || 0;
    if (s <= 0) return "—";
    if (s % 86400 === 0) return `${s / 86400}d`;
    if (s % 3600 === 0) return `${s / 3600}h`;
    if (s % 60 === 0) return `${s / 60}m`;
    return `${s}s`;
  }

  function fmtTime(ts, mode = "hm") {
    if (!ts) return "—";
    const d = new Date(ts * 1000);
    const pad = (n) => String(n).padStart(2, "0");
    const md = `${d.getMonth() + 1}/${d.getDate()}`;
    const hm = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
    const hms = `${hm}:${pad(d.getSeconds())}`;
    if (mode === "hms") return hms;
    if (mode === "md") return md;
    if (mode === "mdhm") return `${md} ${hm}`;
    if (mode === "mdhms") return `${md} ${hms}`;
    return hm;
  }

  function levelClass(v, warn, crit) {
    if (v == null || Number.isNaN(v)) return "";
    return v >= crit ? "bad" : v >= warn ? "warn" : "";
  }

  // Computes effective memory guard critical % for a host (avail < max(8% * Total, 2 GiB)).
  function guardMemCritPct(memTotal, fallbackPct = 92) {
    if (!memTotal || memTotal <= 0) return fallbackPct;
    const minAvail = Math.max(memTotal * 0.08, 2 * 1024 ** 3);
    const pct = (1 - minAvail / memTotal) * 100;
    return Math.max(50, Math.min(98, pct));
  }

  // Extract explicit gap intervals from points + window bounds so 7d/30d narrow gaps
  // always stay visible and break polylines reliably.
  function extractGaps(points, from, to, step, online) {
    const gaps = [];
    const alive = (points || []).filter((p) => !p.gap);
    if (!alive.length) return gaps;
    const breakThreshold = Math.max(step * 2.5, 30);

    // Walk original array to catch both explicit p.gap sentinels and large timestamp jumps.
    let prevAlive = null;
    let sawGapSentinel = false;
    for (const p of (points || [])) {
      if (p.gap) {
        sawGapSentinel = true;
        continue;
      }
      if (prevAlive) {
        if (sawGapSentinel || (p.t - prevAlive.t > breakThreshold)) {
          const start = prevAlive.t;
          const end = p.t;
          if (end > start) {
            gaps.push({
              start,
              end,
              visStart: Math.max(from, start),
              visEnd: Math.min(to, end),
              kind: "historical",
              label: tx("mon.gapHistorical", "断联缺口"),
            });
          }
        }
      }
      prevAlive = p;
      sawGapSentinel = false;
    }

    const lastAlive = alive[alive.length - 1];
    const trailingThreshold = Math.max(step * 3, 40);
    if (sawGapSentinel || (!online && to - lastAlive.t > Math.max(step, 30)) || (to - lastAlive.t > trailingThreshold)) {
      gaps.push({
        start: lastAlive.t,
        end: to,
        visStart: Math.max(from, lastAlive.t),
        visEnd: to,
        kind: online ? "trailing" : "offline",
        label: online ? tx("mon.gapTrailing", "暂无新样本") : tx("mon.gapOffline", "已离线 · 无数据"),
      });
    }
    return gaps;
  }

  // Group blackbox snapshots whose SVG X positions are closer than minSepSvg units so
  // interactive markers never overlap or steal clicks on long windows or narrow screens.
  function clusterSnapshots(snapshots, xOf, isNarrowScreen) {
    if (!snapshots || !snapshots.length) return [];
    const minSepSvg = isNarrowScreen ? 60 : 32;
    const sorted = [...snapshots].sort((a, b) => a.t - b.t);
    const clusters = [];
    for (const sn of sorted) {
      const x = xOf(sn.t);
      const pct = sn.mem_total ? (sn.mem_used / sn.mem_total) * 100 : 0;
      const prev = clusters[clusters.length - 1];
      if (prev && Math.abs(x - prev.lastX) < minSepSvg) {
        prev.items.push(sn);
        prev.lastX = x;
        if (pct >= prev.peakPct) {
          prev.peakPct = pct;
          prev.peakSnap = sn;
        }
      } else {
        clusters.push({
          items: [sn],
          firstX: x,
          lastX: x,
          peakPct: pct,
          peakSnap: sn,
        });
      }
    }
    return clusters.map((c, idx) => ({
      key: c.items.map((s) => s.t).join("-"),
      idx,
      items: c.items,
      cx: (c.firstX + c.lastX) / 2,
      peakSnap: c.peakSnap,
      peakPct: c.peakPct,
    }));
  }

  // Resolve continuous pointer fraction against canonical gaps FIRST, then nearest alive point.
  function resolveHoverAt(points, gaps, from, to, frac) {
    const tSpan = Math.max(1, to - from);
    const hoverT = Math.round(from + frac * tSpan);
    const minHitSec = Math.max(10, Math.round(tSpan * (4 / 388)));

    // 1. Exact interval match takes priority over narrow-band proximity.
    for (const g of (gaps || [])) {
      const inExact = g.kind === "offline"
        ? (hoverT > g.visStart && hoverT <= g.visEnd)
        : (hoverT > g.visStart && hoverT < g.visEnd);
      if (inExact) {
        return { t: hoverT, gap: true, gapInfo: g, point: { t: hoverT, gap: true } };
      }
    }
    // 2. Narrow-band hit tolerance for thin 7d/30d gaps (pick closest gap center).
    let nearGap = null, nearGapD = Infinity;
    for (const g of (gaps || [])) {
      const mid = (g.visStart + g.visEnd) / 2;
      const d = Math.abs(hoverT - mid);
      if ((g.visEnd - g.visStart) < minHitSec * 2 && d <= minHitSec && d < nearGapD) {
        nearGap = g;
        nearGapD = d;
      }
    }
    if (nearGap) {
      const midT = Math.round((nearGap.visStart + nearGap.visEnd) / 2);
      return { t: midT, gap: true, gapInfo: nearGap, point: { t: midT, gap: true } };
    }

    let best = null, bestD = Infinity;
    for (const p of (points || [])) {
      if (p.gap) continue;
      const d = Math.abs(p.t - hoverT);
      if (d < bestD) { bestD = d; best = p; }
    }
    if (!best) return { t: hoverT, gap: true, gapInfo: null, point: { t: hoverT, gap: true } };
    return { t: best.t, gap: false, gapInfo: null, point: best };
  }

  function mount({ api, esc, ico, narrow, bytesText, rateText, pctText }) {
    const machineStates = new Map(); // id -> { range, selectedSnapT, cache: Map<range, data>, error }
    let panel = null;
    let machine = null;
    let hover = null;
    let openClusterKey = null;
    let renderedCharts = [];
    let renderedData = null;
    let fetchCtrl = null;
    let refreshTimer = null;
    let resizeNarrow = narrow();
    let pendingFocusKey = null;

    function stateOf(id, online) {
      let st = machineStates.get(id);
      if (!st) {
        st = { range: online ? "1h" : "24h", selectedSnapT: null, cache: new Map(), loading: false, error: null };
        machineStates.set(id, st);
      }
      return st;
    }

    function stopTimer() {
      if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null; }
    }

    function startTimer() {
      stopTimer();
      if (!panel || !machine) return;
      const st = stateOf(machine.id, machine.online);
      const ms = st.range === "1h" ? 10000 : 60000;
      refreshTimer = setInterval(() => {
        if (!panel || !machine || document.visibilityState !== "visible") return;
        void loadHistory(true);
      }, ms);
    }

    function onVisibility() {
      if (panel && machine && document.visibilityState === "visible") {
        void loadHistory(true);
      }
    }

    function onResize() {
      const nowNarrow = narrow();
      if (nowNarrow !== resizeNarrow) {
        resizeNarrow = nowNarrow;
        if (panel && renderedData) {
          openClusterKey = null;
          draw();
        }
      }
    }

    function captureFocusKey() {
      const el = document.activeElement;
      if (!el || !panel || !panel.contains(el)) return null;
      if (el.id) return "#" + el.id;
      if (el.dataset.monRange && el.closest(".mon-bar")) return `.mon-bar [data-mon-range="${el.dataset.monRange}"]`;
      if (el.dataset.bbT && el.closest(".mon-bb")) return `.mon-bb [data-bb-t="${el.dataset.bbT}"]`;
      if (el.dataset.bbT && el.closest(".mon-markers")) return `.mon-markers [data-bb-t="${el.dataset.bbT}"]`;
      if (el.dataset.clusterKey) return `[data-cluster-key="${el.dataset.clusterKey}"]`;
      return null;
    }

    function restoreFocus(selector) {
      if (!selector || !panel) return;
      const el = panel.querySelector(selector);
      if (el && typeof el.focus === "function") el.focus({ preventScroll: true });
    }

    async function loadHistory(silent = false) {
      if (!panel || !machine) return;
      const id = machine.id;
      const st = stateOf(id, machine.online);
      const range = st.range;
      if (fetchCtrl) fetchCtrl.abort();
      const ctrl = new AbortController();
      fetchCtrl = ctrl;

      if (!silent && !st.cache.has(range)) {
        st.loading = true;
        st.error = null;
        draw();
      }
      try {
        const q = new URLSearchParams({ machine: id, range });
        const resp = await api("/api/metrics/history?" + q.toString(), { signal: ctrl.signal });
        if (fetchCtrl !== ctrl || !panel || machine?.id !== id) return;
        st.cache.set(range, resp);
        st.loading = false;
        st.error = null;
        draw();
      } catch (err) {
        if (ctrl.signal.aborted || fetchCtrl !== ctrl) return;
        st.loading = false;
        st.error = err?.message || tx("mon.loadFailed", "读取监控历史失败");
        if (!silent || !st.cache.has(range)) draw();
      }
    }

    function getSelectedSnap(st, snapshots) {
      if (!snapshots || !snapshots.length) return null;
      if (st.selectedSnapT != null) {
        const found = snapshots.find((s) => s.t === st.selectedSnapT);
        if (found) return found;
      }
      return snapshots[snapshots.length - 1];
    }

    function buildChartConfigs(data, range) {
      const spec = RANGES[range] || RANGES["1h"];
      const agg = spec.agg;
      const wm = { ...DEFAULT_WATERMARKS, ...(data.watermarks || {}) };
      const cores = Math.max(1, Number(data.system?.cores) || 1);
      const alivePts = (data.points || []).filter((p) => !p.gap);
      const memTotal = alivePts.at(-1)?.mem_total || data.blackbox?.at(-1)?.mem_total || data.latest_blackbox?.mem_total || 0;
      const critPct = guardMemCritPct(memTotal, wm.guard_mem_crit_pct);
      const isEn = globalThis.CollieI18n?.isEn?.();
      const stepLabel = isEn ? spec.stepEn : spec.stepZh;
      const snaps = data.blackbox || [];

      return [
        {
          id: "cpu", title: tx("mon.cpuTitle", "CPU 使用率"), color: "var(--c-cpu)", fixedMax: true, max: 100,
          series: [{ color: "var(--c-cpu)", read: (p) => p.cpu }],
          fmtY: (v) => Math.round(v) + "%",
          fmtHeader: (p) => {
            if (!p || p.gap || p.cpu == null) return { text: tx("mon.noData", "无数据"), cls: "muted" };
            const extra = agg && p.cpu_max != null && p.cpu_max > p.cpu + 1
              ? `<span class="mon-chart-peak">${tx("mon.peak", "峰")} ${pctText(p.cpu_max)}</span>` : "";
            const valText = (agg ? tx("mon.avgPrefix", "均 ") : "") + pctText(p.cpu);
            return { html: `<span class="mon-chart-val ${levelClass(p.cpu_max ?? p.cpu, 75, 90)}">${valText}</span>${extra}` };
          },
          footLeft: tx("mon.cpuFoot", "{cores} 核 · 步长 {step}", { cores, step: stepLabel }),
          footRight: agg ? tx("mon.aggFoot", "折线为桶均值 · 悬停含峰值") : tx("mon.scrubFoot", "悬停/拖动联动查时刻"),
        },
        {
          id: "mem", title: tx("mon.memTitle", "内存使用率"), color: "var(--c-mem)", fixedMax: true, max: 100,
          series: [{ color: "var(--c-mem)", read: (p) => p.mem_total ? (p.mem_used / p.mem_total) * 100 : null }],
          refs: [
            { v: wm.blackbox_mem_pct, color: "var(--attn)", label: tx("mon.bbLine", "{pct}% 黑匣子采集线", { pct: Math.round(wm.blackbox_mem_pct) }), align: "left", below: true },
            { v: critPct, color: "var(--danger)", label: tx("mon.guardMemLine", "约 {pct}% 护栏熔断参考", { pct: Math.round(critPct) }), align: "left", below: false, soft: true },
          ],
          fmtY: (v) => Math.round(v) + "%",
          fmtHeader: (p) => {
            if (!p || p.gap || !p.mem_total) return { text: tx("mon.noData", "无数据"), cls: "muted" };
            const pct = (p.mem_used / p.mem_total) * 100;
            const maxPct = p.mem_max ? (p.mem_max / p.mem_total) * 100 : pct;
            const extra = agg && maxPct > pct + 0.8
              ? `<span class="mon-chart-peak">${tx("mon.peak", "峰")} ${pctText(maxPct)}</span>` : "";
            const valText = (agg ? tx("mon.avgPrefix", "均 ") : "") + pctText(pct);
            return { html: `<span class="mon-chart-val ${levelClass(maxPct, wm.blackbox_mem_pct, critPct)}">${valText}</span>${extra}` };
          },
          footLeft: memTotal
            ? tx("mon.memFoot", "总内存 {total} · 护栏按可用 <max(8%,2G) 或 PSI≥15 且连 2 次确认（只读不告警）", { total: bytesText(memTotal) })
            : tx("mon.memFootShort", "护栏按可用 <max(8%,2G) 或 PSI≥15 且连 2 次确认（只读不告警）"),
          footRight: snaps.length
            ? tx("mon.bbCountFoot", "窗内 {n} 份 10s 原值快照", { n: snaps.length })
            : tx("mon.bbIdleFoot", "内存 ≥85% 自动采 Top 5"),
        },
        {
          id: "load", title: tx("mon.loadTitle", "1m 负载（每核）"), color: "var(--card-indigo)", fixedMax: false, minTop: 1.75,
          series: [{ color: "var(--card-indigo)", read: (p) => p.load != null ? p.load / cores : null }],
          refs: [
            { v: wm.guard_load_warn_per_core, color: "var(--attn)", label: tx("mon.guardLoadWarn", "{v}/核 护栏预警", { v: wm.guard_load_warn_per_core.toFixed(1) }), align: "left", below: false, soft: true },
            { v: wm.guard_load_crit_per_core, color: "var(--danger)", label: tx("mon.guardLoadCrit", "{v}/核 护栏熔断", { v: wm.guard_load_crit_per_core.toFixed(1) }), align: "left", below: false, soft: true },
          ],
          fmtY: (v) => v.toFixed(1),
          fmtHeader: (p) => {
            if (!p || p.gap || p.load == null) return { text: tx("mon.noData", "无数据"), cls: "muted" };
            const v = p.load / cores;
            const vMax = p.load_max != null ? p.load_max / cores : v;
            const extra = agg && vMax > v + 0.15
              ? `<span class="mon-chart-peak">${tx("mon.peak", "峰")} ${vMax.toFixed(2)}</span>` : "";
            const valText = (agg ? tx("mon.avgPrefix", "均 ") : "") + v.toFixed(2) + tx("mon.perCoreUnit", "/核");
            return { html: `<span class="mon-chart-val ${levelClass(vMax, wm.guard_load_warn_per_core, wm.guard_load_crit_per_core)}">${valText}</span>${extra}` };
          },
          footLeft: tx("mon.loadFootLeft", "按 {cores} 核归一化", { cores }),
          footRight: tx("mon.loadFootRight", "护栏默认 1.5/3.0 每核（连 2 次确认生效，只读不告警）"),
        },
        {
          id: "net", title: tx("mon.netTitle", "网络吞吐"), color: "var(--c-rx)", fixedMax: false, minTop: 256 * 1024,
          series: [
            { color: "var(--c-rx)", read: (p) => p.rx },
            { color: "var(--c-tx)", read: (p) => p.tx },
          ],
          fmtY: (v) => v === 0 ? "0" : bytesText(v).replace(" ", ""),
          fmtHeader: (p) => p && !p.gap && (p.rx != null || p.tx != null)
            ? { html: `<span class="mon-chart-legend"><span style="color:var(--c-rx)">↓ ${esc(rateText(p.rx))}</span><span style="color:var(--c-tx)">↑ ${esc(rateText(p.tx))}</span></span>` }
            : { text: tx("mon.noData", "无数据"), cls: "muted" },
          footLeft: tx("mon.netFootLeft", "物理网卡合计（排除虚拟口）"),
          footRight: tx("mon.netFootRight", "↓ 下行 · ↑ 上行"),
        },
      ];
    }

    function renderChartSVGAndMarkers(cfg, data, gaps, range, st) {
      const pts = data.points || [];
      const snaps = data.blackbox || [];
      const from = data.from, to = data.to;
      const spec = RANGES[range] || RANGES["1h"];
      const wm = { ...DEFAULT_WATERMARKS, ...(data.watermarks || {}) };
      const W = 440, H = 148, PL = 42, PR = 10, PT = 10, PB = 22;
      const cw = W - PL - PR, ch = H - PT - PB;
      const tSpan = Math.max(1, to - from);
      const xOf = (t) => PL + ((t - from) / tSpan) * cw;

      let yMax = cfg.max || 100;
      if (!cfg.fixedMax) {
        let peak = cfg.minTop || 1;
        for (const p of pts) {
          if (p.gap) continue;
          for (const s of cfg.series) {
            const v = s.read(p);
            if (v != null && v > peak) peak = v;
          }
        }
        if (cfg.refs && cfg.id !== "load") {
          for (const r of cfg.refs) if (r.v > peak) peak = r.v * 1.1;
        } else if (cfg.id === "load" && peak >= 2.2 && peak < 3.2) {
          peak = 3.25;
        }
        yMax = peak * 1.12;
      }
      const yOf = (v) => PT + ch - (Math.max(0, Math.min(yMax, v)) / yMax) * ch;

      renderedCharts.push({ id: cfg.id, cfg, W, H, PL, PR, PT, PB, cw, ch, from, to, tSpan, yMax, xOf, yOf });

      const yTicks = cfg.fixedMax ? [0, 25, 50, 75, 100] : [0, yMax * 0.33, yMax * 0.66, yMax];
      const grid = yTicks.map((v) => {
        const y = yOf(v).toFixed(1);
        return `<line class="mon-grid-line" x1="${PL}" y1="${y}" x2="${W - PR}" y2="${y}"/>
          <text class="mon-axis-text" x="${PL - 6}" y="${(+y + 3.5).toFixed(1)}" text-anchor="end">${esc(cfg.fmtY(v))}</text>`;
      }).join("");

      const xFmt = (range === "7d" || range === "30d") ? "md" : (range === "24h" ? "mdhm" : "hm");
      const xMarks = [0, 0.33, 0.66, 1].map((f) => {
        const t = Math.round(from + tSpan * f);
        const x = xOf(t).toFixed(1);
        const anchor = f === 0 ? "start" : f === 1 ? "end" : "middle";
        return `<text class="mon-axis-text" x="${x}" y="${H - 4}" text-anchor="${anchor}">${esc(fmtTime(t, xFmt))}</text>`;
      }).join("");

      let gapRects = "";
      for (const g of gaps) {
        const rawX1 = xOf(g.visStart);
        const rawX2 = xOf(g.visEnd);
        const rawW = Math.max(0, rawX2 - rawX1);
        const drawW = Math.max(4, rawW);
        const drawX = g.kind === "offline" || g.kind === "trailing"
          ? Math.min(W - PR - drawW, rawX1)
          : Math.max(PL, Math.min(W - PR - drawW, (rawX1 + rawX2) / 2 - drawW / 2));
        gapRects += `<rect class="mon-gap-rect" data-gap-kind="${esc(g.kind)}" x="${drawX.toFixed(1)}" y="${PT}" width="${drawW.toFixed(1)}" height="${ch}"/>`;
        gapRects += `<line class="mon-gap-edge" x1="${drawX.toFixed(1)}" y1="${PT}" x2="${drawX.toFixed(1)}" y2="${(PT + ch).toFixed(1)}"/>`;
        if (drawW >= 46) {
          gapRects += `<text class="mon-gap-label" x="${(drawX + drawW / 2).toFixed(1)}" y="${(PT + ch / 2 + 3).toFixed(1)}" text-anchor="middle">${esc(g.label)}</text>`;
        } else {
          const mx = (drawX + drawW / 2).toFixed(1);
          gapRects += `<polygon points="${mx},${PT + 5} ${(+mx - 3).toFixed(1)},${PT} ${(+mx + 3).toFixed(1)},${PT}" fill="var(--fg-3)"/>`;
        }
      }

      let refs = "";
      if (cfg.refs) {
        for (const r of cfg.refs) {
          if (r.v > yMax * 0.99) continue;
          const y = yOf(r.v);
          const lx = r.align === "left" ? PL + 4 : W - PR - 2;
          const anchor = r.align === "left" ? "start" : "end";
          const ly = r.below ? y + 11 : y - 3;
          refs += `<line class="mon-ref-line ${r.soft ? "soft" : ""}" x1="${PL}" y1="${y.toFixed(1)}" x2="${W - PR}" y2="${y.toFixed(1)}" stroke="${r.color}"/>
            <text class="mon-ref-label" x="${lx}" y="${ly.toFixed(1)}" text-anchor="${anchor}" fill="${r.color}" opacity="${r.soft ? 0.78 : 1}">${esc(r.label)}</text>`;
        }
      }

      const crossesGap = (tPrev, tCur) => gaps.some((g) => tPrev < g.end && tCur > g.start);

      let defs = "", lines = "";
      cfg.series.forEach((s, si) => {
        const gid = `mon-g-${cfg.id}-${si}`;
        if (cfg.series.length === 1) {
          defs += `<linearGradient id="${gid}" x1="0" x2="0" y1="0" y2="1">
            <stop offset="0" stop-color="${s.color}" stop-opacity=".18"/>
            <stop offset="1" stop-color="${s.color}" stop-opacity=".01"/>
          </linearGradient>`;
        }
        const segs = [];
        let run = [], prevT = null;
        for (const p of pts) {
          const v = p.gap ? null : s.read(p);
          if (v == null) {
            if (run.length) segs.push(run);
            run = [];
            prevT = null;
          } else {
            if (prevT != null && crossesGap(prevT, p.t)) {
              if (run.length) segs.push(run);
              run = [];
            }
            run.push([xOf(p.t), yOf(v)]);
            prevT = p.t;
          }
        }
        if (run.length) segs.push(run);
        for (const seg of segs) {
          if (seg.length === 1) {
            lines += `<circle cx="${seg[0][0].toFixed(1)}" cy="${seg[0][1].toFixed(1)}" r="2.2" fill="${s.color}"/>`;
            continue;
          }
          const poly = seg.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
          if (cfg.series.length === 1) {
            const base = (PT + ch).toFixed(1);
            lines += `<polygon points="${seg[0][0].toFixed(1)},${base} ${poly} ${seg[seg.length - 1][0].toFixed(1)},${base}" fill="url(#${gid})" stroke="none"/>`;
          }
          lines += `<polyline points="${poly}" fill="none" stroke="${s.color}" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round"/>`;
        }
      });

      let stems = "", markersHTML = "";
      if (cfg.id === "mem" && snaps.length) {
        const activeSnap = getSelectedSnap(st, snaps);
        const critPct = guardMemCritPct(snaps[0].mem_total, wm.guard_mem_crit_pct);
        const clusters = clusterSnapshots(snaps, xOf, narrow());
        if (spec.agg) {
          for (const c of clusters) {
            const cx = c.cx.toFixed(1);
            const cyPeak = yOf(c.peakPct).toFixed(1);
            let near = null, nearD = Infinity;
            for (const p of pts) {
              if (p.gap || !p.mem_total) continue;
              const d = Math.abs(p.t - c.peakSnap.t);
              if (d < nearD) { nearD = d; near = p; }
            }
            if (near) {
              const cyAvg = yOf((near.mem_used / near.mem_total) * 100).toFixed(1);
              stems += `<line class="mon-stem" x1="${cx}" y1="${cyPeak}" x2="${cx}" y2="${cyAvg}"/>`;
            }
          }
        }

        const buttons = clusters.map((c) => {
          const leftPct = ((c.cx / W) * 100).toFixed(2);
          const topPct = ((yOf(c.peakPct) / H) * 100).toFixed(2);
          const isCrit = c.peakPct >= critPct;
          const isActive = activeSnap && c.items.some((s) => s.t === activeSnap.t);
          if (c.items.length === 1) {
            const sn = c.items[0];
            const label = tx("mon.bbDotLabel", "查看 {time} 黑匣子快照（内存 {pct}%）", { time: fmtTime(sn.t, "mdhms"), pct: c.peakPct.toFixed(1) });
            return `<button type="button" class="mon-bb-marker ${isCrit ? "crit" : ""} ${isActive ? "on" : ""}" style="left:${leftPct}%;top:${topPct}%" data-bb-t="${sn.t}" aria-label="${esc(label)}" title="${esc(label)}"><span class="mon-bb-marker-dot"></span></button>`;
          }
          const label = tx("mon.bbClusterLabel", "该区域有 {n} 份黑匣子快照（峰值 {pct}%），点击选择", { n: c.items.length, pct: c.peakPct.toFixed(1) });
          return `<button type="button" class="mon-bb-marker is-cluster ${isCrit ? "crit" : ""} ${isActive ? "on" : ""}" style="left:${leftPct}%;top:${topPct}%" data-cluster-key="${esc(c.key)}" aria-expanded="${openClusterKey === c.key}" aria-label="${esc(label)}" title="${esc(label)}"><span class="mon-bb-marker-badge">${c.items.length}</span></button>`;
        }).join("");

        let popover = "";
        if (openClusterKey) {
          const openC = clusters.find((c) => c.key === openClusterKey);
          if (openC) {
            const items = openC.items.map((sn) => {
              const pct = sn.mem_total ? (sn.mem_used / sn.mem_total) * 100 : 0;
              const crit = pct >= critPct ? "crit" : "";
              const on = activeSnap && sn.t === activeSnap.t ? "on" : "";
              return `<button type="button" class="mon-cluster-item ${crit} ${on}" data-bb-t="${sn.t}"><span><i></i>${esc(fmtTime(sn.t, "mdhms"))}</span><b>${pct.toFixed(1)}%</b></button>`;
            }).join("");
            popover = `<div class="mon-cluster-pop" role="dialog" aria-label="${esc(tx("mon.bbClusterAria", "选择聚合区域内的黑匣子快照"))}">
              <div class="mon-cluster-pop-h"><span>${esc(tx("mon.bbClusterHead", "该时段 {n} 份 10s 快照", { n: openC.items.length }))}</span><button type="button" class="mon-cluster-close" data-cluster-close aria-label="${esc(tx("common.close", "关闭"))}">×</button></div>
              ${items}
            </div>`;
          }
        }
        markersHTML = `<div class="mon-markers">${buttons}</div>${popover}`;
      }

      const svg = `<svg class="mon-svg" data-chart-svg="${cfg.id}" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="${esc(cfg.title)}">
        ${defs ? `<defs>${defs}</defs>` : ""}
        ${grid}${gapRects}${refs}${lines}${stems}
        <g class="mon-hover-layer" data-hover-layer="${cfg.id}"></g>
        ${xMarks}
      </svg>`;
      return svg + markersHTML;
    }

    function renderBlackboxHTML(data, range, st) {
      const pts = data.points || [];
      const alivePts = pts.filter((p) => !p.gap);
      const snaps = data.blackbox || [];
      const latestGlobal = data.latest_blackbox || null;
      const snap = getSelectedSnap(st, snaps);
      const wm = { ...DEFAULT_WATERMARKS, ...(data.watermarks || {}) };
      const cores = Math.max(1, Number(data.system?.cores) || 1);
      const showDate = range !== "1h" && range !== "6h";
      const retMax = fmtDurationShort(data.retention?.ten_min_seconds || 30 * 86400);

      if (snap) {
        const snapPct = snap.mem_total ? (snap.mem_used / snap.mem_total) * 100 : 0;
        const critPct = guardMemCritPct(snap.mem_total, wm.guard_mem_crit_pct);
        const isCrit = snapPct >= critPct;
        const procs = snap.procs || [];
        const topSum = procs.reduce((acc, p) => acc + (p.rss || 0), 0);
        const picks = snaps.map((sn) => {
          const pct = sn.mem_total ? (sn.mem_used / sn.mem_total) * 100 : 0;
          const crit = pct >= critPct ? "crit" : "";
          const label = showDate ? fmtTime(sn.t, "mdhms") : fmtTime(sn.t, "hms");
          return `<button type="button" class="mon-bb-pick ${crit} ${sn.t === snap.t ? "on" : ""}" data-bb-t="${sn.t}"><i></i>${esc(label)} · ${pct.toFixed(1)}%</button>`;
        }).join("");
        const rows = procs.map((p, idx) => {
          const share = snap.mem_total ? (p.rss / snap.mem_total) * 100 : 0;
          const barW = Math.min(100, Math.max(1.5, share));
          const bCls = share >= 35 ? "bad" : share >= 15 ? "warn" : "";
          return `<li class="mon-proc-row">
            <span class="mon-proc-rank">#${idx + 1}</span>
            <div class="mon-proc-name"><b>${esc(p.name || "unknown")}</b><span>PID ${p.pid}</span></div>
            <div class="mon-proc-bar" aria-hidden="true"><i class="${bCls}" style="width:${barW.toFixed(1)}%"></i></div>
            <span class="mon-proc-rss" data-pct="${share.toFixed(1)}%">${esc(bytesText(p.rss))}</span>
            <span class="mon-proc-pct">${share.toFixed(1)}%</span>
          </li>`;
        }).join("");

        return `
          <div class="mon-bb-head">
            <div class="mon-bb-title-wrap">
              <span class="mon-bb-ic ${isCrit ? "hot" : "warn"}">${ico("triangle-alert")}</span>
              <div class="mon-bb-h">
                <h3>${esc(tx("mon.bbTitle", "黑匣子 · 高内存 Top 5 进程快照"))} <span class="pill ${isCrit ? "bad" : "attn"}">${esc(isCrit ? tx("mon.bbCrit", "≥{pct}% 临界", { pct: Math.round(critPct) }) : tx("mon.bbWarn", "≥{pct}% 采集", { pct: Math.round(wm.blackbox_mem_pct) }))}</span></h3>
                <p>${esc(tx("mon.bbDesc", "内存 ≥85% 时随 10s 原值样本落 Hub 独立库，断联或重启后仍可回看"))}</p>
              </div>
            </div>
            <div class="mon-bb-picks" role="group" aria-label="${esc(tx("mon.bbPickAria", "切换快照时刻"))}">${picks}</div>
          </div>
          <div class="mon-bb-meta">
            <span>${esc(tx("mon.bbAt", "采集时刻"))} <b>${esc(fmtTime(snap.t, "mdhms"))}</b></span>
            <span>${esc(tx("mon.bbMem", "整机内存（10s 原值）"))} <b>${esc(bytesText(snap.mem_used))} / ${esc(bytesText(snap.mem_total))} (${snapPct.toFixed(1)}%)</b></span>
            ${snap.load != null ? `<span>${esc(tx("mon.bbLoad", "1m 负载"))} <b>${(snap.load / cores).toFixed(2)}${esc(tx("mon.perCoreUnit", "/核"))}</b></span>` : ""}
            <span>${esc(tx("mon.bbTopSum", "Top 5 合计"))} <b>${esc(bytesText(topSum))} (${snap.mem_total ? ((topSum / snap.mem_total) * 100).toFixed(1) : "0.0"}%)</b></span>
          </div>
          <ol class="mon-proc-list">${rows}</ol>`;
      }

      if (alivePts.length === 0) {
        const hint = latestGlobal
          ? tx("mon.bbEmptyWithLatest", "当前 {range} 窗口无样本；最近一次黑匣子快照记录于 {time}（内存 {pct}%）。", {
              range,
              time: fmtTime(latestGlobal.t, "mdhms"),
              pct: latestGlobal.mem_total ? ((latestGlobal.mem_used / latestGlobal.mem_total) * 100).toFixed(1) : "—",
            })
          : tx("mon.bbEmptyNoSnap", "当前 {range} 窗口内没有样本记录。", { range });
        return `
          <div class="mon-bb-head">
            <div class="mon-bb-title-wrap">
              <span class="mon-bb-ic">${ico("shield-check")}</span>
              <div class="mon-bb-h">
                <h3>${esc(tx("mon.bbTitle", "黑匣子 · 高内存 Top 5 进程快照"))} <span class="pill off">${esc(tx("mon.emptyWindowPill", "当前窗口无样本"))}</span></h3>
                <p>${esc(tx("mon.bbRetentionHint", "内存 ≥85% 时随样本落库，保留期随最长保留档（当前 {d}）", { d: retMax }))}</p>
              </div>
            </div>
          </div>
          <div class="mon-bb-empty">
            <span>${esc(hint)}</span>
            ${latestGlobal ? `<button type="button" class="btn small primary" data-mon-range="24h">${esc(tx("mon.jump24hSnap", "切到 24h 查看断联前快照"))}</button>` : ""}
          </div>`;
      }

      const memPcts = alivePts.filter((p) => p.mem_total > 0).map((p) => ((p.mem_max || p.mem_used) / p.mem_total) * 100);
      const peakMem = memPcts.length ? Math.max(...memPcts) : 0;
      return `
        <div class="mon-bb-head">
          <div class="mon-bb-title-wrap">
            <span class="mon-bb-ic">${ico("shield-check")}</span>
            <div class="mon-bb-h">
              <h3>${esc(tx("mon.bbTitle", "黑匣子 · 高内存 Top 5 进程快照"))} <span class="pill ok">${esc(tx("mon.bbStandby", "待命"))}</span></h3>
              <p>${esc(tx("mon.bbStandbyDesc", "内存 ≥85% 时自动随样本记录 Top 5 进程（按 RSS 降序）"))}</p>
            </div>
          </div>
        </div>
        <div class="mon-bb-empty">
          <span>${esc(tx("mon.bbNoTrigger", "当前 {range} 窗口内存峰值 {pct}%，未触及 {line}% 采集线，暂无黑匣子记录。", { range, pct: peakMem.toFixed(1), line: Math.round(wm.blackbox_mem_pct) }))}</span>
          <span class="pill plain off">${esc(tx("mon.bbKeepPill", "保留随最长档（{d}）", { d: retMax }))}</span>
        </div>`;
    }

    function updateHoverUI() {
      if (!panel || !renderedData) return;
      const data = renderedData;
      const st = stateOf(machine.id, machine.online);
      const range = st.range;
      const spec = RANGES[range] || RANGES["1h"];
      const wm = { ...DEFAULT_WATERMARKS, ...(data.watermarks || {}) };
      const cores = Math.max(1, Number(data.system?.cores) || 1);
      const alivePts = (data.points || []).filter((p) => !p.gap);
      const hasHover = hover != null;
      const activePt = hasHover ? hover.point : (alivePts[alivePts.length - 1] || null);
      const isGap = !activePt || !!activePt.gap;

      const pill = panel.querySelector("[data-mon-scrub-pill]");
      const pillText = panel.querySelector("[data-mon-scrub-text]");
      if (pill && pillText) {
        if (hasHover) {
          const fmt = range === "1h" ? "hms" : (range === "6h" ? "hm" : "mdhm");
          const suffix = hover.gap
            ? (hover.gapInfo?.kind === "offline" ? tx("mon.scrubOffline", "（已离线无数据）") : tx("mon.scrubGap", "（断联无数据）"))
            : (spec.agg ? tx("mon.scrubAgg", "（桶聚合）") : "");
          pillText.textContent = tx("mon.scrubAt", "时刻 {time}{suffix}", { time: fmtTime(hover.t, fmt), suffix });
          pill.hidden = false;
        } else {
          pill.hidden = true;
        }
      }

      const setKPI = (id, val, cls, detail) => {
        const vEl = panel.querySelector(`[data-kpi-v="${id}"]`);
        const dEl = panel.querySelector(`[data-kpi-d="${id}"]`);
        if (vEl) { vEl.textContent = val; vEl.className = "mon-kpi-v" + (cls ? " " + cls : ""); }
        if (dEl && detail !== undefined) dEl.textContent = detail;
      };

      if (isGap) {
        const gapDesc = hasHover && hover.gapInfo
          ? `${fmtTime(hover.gapInfo.start, "mdhm")}–${fmtTime(hover.gapInfo.end, "mdhm")} ${tx("mon.noSamples", "无样本")}`
          : tx("mon.emptyWindowPill", "当前窗口无样本");
        const noData = tx("mon.noData", "无数据");
        setKPI("cpu", noData, "muted", gapDesc);
        setKPI("mem", noData, "muted", hasHover ? tx("mon.gapAtMoment", "该时刻断联") : "—");
        setKPI("load", noData, "muted", hasHover ? tx("mon.gapAtMoment", "该时刻断联") : "—");
        setKPI("net", noData, "muted", hasHover ? tx("mon.gapAtMoment", "该时刻断联") : "—");
      } else {
        const memPct = activePt.mem_total ? (activePt.mem_used / activePt.mem_total) * 100 : null;
        const critPct = guardMemCritPct(activePt.mem_total, wm.guard_mem_crit_pct);
        const loadPer = activePt.load != null ? activePt.load / cores : null;
        const prefix = spec.agg ? tx("mon.avgPrefix", "均 ") : "";
        setKPI("cpu", prefix + pctText(activePt.cpu), levelClass(activePt.cpu_max ?? activePt.cpu, 75, 90),
          `${cores} ${tx("mon.coresUnit", "核")} · ${data.online ? tx("mon.sampleTime", "样本时间 {t}", { t: fmtTime(activePt.t, "hms") }) : tx("mon.preDeathSample", "断联前样本")}`);
        setKPI("mem", prefix + pctText(memPct), levelClass(activePt.mem_max ? (activePt.mem_max / activePt.mem_total) * 100 : memPct, wm.blackbox_mem_pct, critPct),
          activePt.mem_total ? `${bytesText(activePt.mem_used)} / ${bytesText(activePt.mem_total)}` : "—");
        setKPI("load", loadPer == null ? "—" : prefix + loadPer.toFixed(2) + tx("mon.perCoreUnit", "/核"),
          levelClass(activePt.load_max != null ? activePt.load_max / cores : loadPer, wm.guard_load_warn_per_core, wm.guard_load_crit_per_core),
          tx("mon.rawLoad", "原始 load1 {v}", { v: activePt.load == null ? "—" : activePt.load.toFixed(2) }));
        setKPI("net", `↓ ${rateText(activePt.rx)}`, "", `↑ ${rateText(activePt.tx)}`);
      }

      for (const c of renderedCharts) {
        const hdr = panel.querySelector(`[data-chart-val="${c.id}"]`);
        if (hdr) {
          const res = c.cfg.fmtHeader(activePt);
          if (res.html) hdr.innerHTML = res.html;
          else hdr.innerHTML = `<span class="mon-chart-val ${res.cls || ""}">${esc(res.text)}</span>`;
        }
        const layer = panel.querySelector(`[data-hover-layer="${c.id}"]`);
        if (!layer) continue;
        if (!hasHover) {
          layer.innerHTML = "";
          continue;
        }
        const cx = c.xOf(hover.t).toFixed(1);
        let svg = `<line class="mon-crosshair" x1="${cx}" y1="${c.PT}" x2="${cx}" y2="${c.PT + c.ch}"/>`;
        if (!hover.gap) {
          for (const s of c.cfg.series) {
            const v = s.read(hover.point);
            if (v != null) {
              svg += `<circle cx="${cx}" cy="${c.yOf(v).toFixed(1)}" r="3.6" fill="${s.color}" stroke="var(--bg)" stroke-width="1.5"/>`;
            }
          }
        }
        layer.innerHTML = svg;
      }
    }

    function draw(explicitFocus = null) {
      if (!panel || !machine) return;
      const focusKey = explicitFocus !== null ? explicitFocus : (captureFocusKey() || pendingFocusKey);
      const st = stateOf(machine.id, machine.online);
      const range = st.range;
      const data = st.cache.get(range);

      if (!data) {
        pendingFocusKey = focusKey || null;
        if (st.error) {
          panel.innerHTML = `<div class="mon-card"><div class="mon-empty-window"><b>${esc(tx("mon.loadFailed", "读取监控历史失败"))}</b><p>${esc(st.error)}</p><div class="mon-empty-acts"><button type="button" class="btn small primary" data-mon-retry>${esc(tx("mon.retry", "重试"))}</button></div></div></div>`;
        } else {
          panel.innerHTML = `<div class="mon-card"><div class="mon-loading">${esc(tx("mon.loading", "正在读取历史曲线…"))}</div></div>`;
        }
        return;
      }

      renderedData = data;
      renderedCharts = [];
      const spec = RANGES[range] || RANGES["1h"];
      const pts = data.points || [];
      const alivePts = pts.filter((p) => !p.gap);
      const gaps = extractGaps(pts, data.from, data.to, data.step || spec.step, data.online);
      const online = !!data.online;
      const lastSampleAt = data.last_sample_at || (alivePts.at(-1)?.t || 0);
      const lastSnapOrPt = data.blackbox?.at(-1) || data.latest_blackbox || alivePts.at(-1);
      const lastMemPct = lastSnapOrPt?.mem_total ? ((lastSnapOrPt.mem_used / lastSnapOrPt.mem_total) * 100).toFixed(1) : null;

      const offlineBanner = !online ? `
        <div class="mon-banner" role="status">
          <span class="mon-banner-ic">${ico("wifi-off")}</span>
          <div class="mon-banner-t">
            <b>${esc(machine.name)} ${esc(tx("mon.offlineTitle", "已离线"))}${lastSampleAt ? ` · ${esc(tx("mon.lastSample", "最后样本 {t}", { t: fmtTime(lastSampleAt, "mdhms") }))}${lastMemPct ? `（${esc(tx("mc.mem", "内存"))} ${lastMemPct}%）` : ""}` : ""}</b>
            <span>${esc(tx("mon.offlineDesc", "当前窗口右端为 {to}；数据持久化于 Hub 独立 metrics.db", { to: fmtTime(data.to, "mdhm") }))}</span>
          </div>
          <div class="mon-banner-acts">
            ${alivePts.length === 0
              ? `<button type="button" class="btn small primary" data-mon-range="24h">${esc(tx("mon.viewPreDeath24h", "查看断联前 24h"))}</button>`
              : (range !== "24h"
                ? `<button type="button" class="btn small" data-mon-range="24h">${esc(tx("mon.switch24h", "切到 24h"))}</button>`
                : `<span class="pill off plain">${esc(tx("mon.has24hPreDeath", "24h 窗含断联前曲线"))}</span>`)}
          </div>
        </div>` : "";

      const ret = data.retention || {};
      const retNote = tx("mon.retentionNote", "分级保留（可配置）：10s 原值 {r1} · 1m 聚合 {r2} · 10m 聚合 {r3}", {
        r1: fmtDurationShort(ret.raw_seconds || 3600),
        r2: fmtDurationShort(ret.one_min_seconds || 7 * 86400),
        r3: fmtDurationShort(ret.ten_min_seconds || 30 * 86400),
      });

      const statusLine = online
        ? tx("mon.onlineStatus", "样本时间 {t} · 每 10s 落库", { t: fmtTime(lastSampleAt || data.to, "mdhms") })
        : tx("mon.offlineStatus", "离线态 · 窗口右端 {t}", { t: fmtTime(data.to, "mdhm") });

      const rangeSeg = RANGE_KEYS.map((r) =>
        `<button type="button" class="${range === r ? "on" : ""}" data-mon-range="${r}">${r}</button>`
      ).join("");

      const chartConfigs = buildChartConfigs(data, range);
      const chartsArea = alivePts.length === 0 ? `
        <div class="mon-empty-window">
          <b>${esc(tx("mon.emptyWindowTitle", "当前 {range} 窗口内无样本", { range }))}</b>
          <p>${esc(lastSampleAt
            ? tx("mon.emptyWindowDesc", "该机器最近一次样本记录于 {t}，当前 {range} 无新数据。切换到更长时间范围即可回看历史曲线与黑匣子。", { t: fmtTime(lastSampleAt, "mdhms"), range })
            : tx("mon.emptyWindowNever", "尚未采集到该机器的持久化样本，等待后台每 10s 采样落库。"))}</p>
          ${lastSampleAt ? `<div class="mon-empty-acts">
            <button type="button" class="btn small primary" data-mon-range="6h">${esc(tx("mon.jumpRange", "查看近 {r}", { r: "6h" }))}</button>
            <button type="button" class="btn small" data-mon-range="24h">${esc(tx("mon.jumpRange", "查看近 {r}", { r: "24h" }))}</button>
            <button type="button" class="btn small" data-mon-range="7d">${esc(tx("mon.jumpRange", "查看近 {r}", { r: "7d" }))}</button>
          </div>` : ""}
        </div>` : `
        <div class="mon-charts">
          ${chartConfigs.map((c) => `
            <div class="mon-chart">
              <div class="mon-chart-h">
                <span class="mon-chart-title"><i class="mon-dot" style="background:${c.color}"></i>${esc(c.title)}</span>
                <span data-chart-val="${c.id}"></span>
              </div>
              <div class="mon-svg-wrap" data-chart-wrap="${c.id}">
                ${renderChartSVGAndMarkers(c, data, gaps, range, st)}
              </div>
              <div class="mon-chart-foot"><span>${esc(c.footLeft)}</span><span>${esc(c.footRight)}</span></div>
            </div>`).join("")}
        </div>`;

      panel.innerHTML = `
        <div class="mon">
          ${offlineBanner}
          <div class="mon-card">
            <div class="mon-bar">
              <div class="mon-bar-left">
                <span class="mon-status-text">${esc(statusLine)}</span>
                <span class="mon-retention-note">${esc(retNote)}</span>
              </div>
              <div class="mon-bar-right">
                <span class="mon-scrub-pill" data-mon-scrub-pill hidden><span data-mon-scrub-text></span><button type="button" class="mon-scrub-clear" data-mon-clear-scrub aria-label="${esc(tx("mon.clearScrub", "清除时间点"))}">×</button></span>
                <div class="seg" role="group" aria-label="${esc(tx("mon.rangeAria", "时间范围"))}">${rangeSeg}</div>
              </div>
            </div>
            <div class="mon-kpis">
              <div class="mon-kpi"><div class="mon-kpi-l"><i class="mon-dot" style="background:var(--c-cpu)"></i>CPU</div><div class="mon-kpi-v" data-kpi-v="cpu">—</div><div class="mon-kpi-d" data-kpi-d="cpu"></div></div>
              <div class="mon-kpi"><div class="mon-kpi-l"><i class="mon-dot" style="background:var(--c-mem)"></i>${esc(tx("mc.mem", "内存"))}</div><div class="mon-kpi-v" data-kpi-v="mem">—</div><div class="mon-kpi-d" data-kpi-d="mem"></div></div>
              <div class="mon-kpi"><div class="mon-kpi-l"><i class="mon-dot" style="background:var(--card-indigo)"></i>${esc(tx("mon.loadShort", "1m 负载"))}</div><div class="mon-kpi-v" data-kpi-v="load">—</div><div class="mon-kpi-d" data-kpi-d="load"></div></div>
              <div class="mon-kpi"><div class="mon-kpi-l"><i class="mon-dot" style="background:var(--c-rx)"></i>${esc(tx("mc.net", "网络"))}</div><div class="mon-kpi-v" data-kpi-v="net">—</div><div class="mon-kpi-d" data-kpi-d="net"></div></div>
            </div>
            ${chartsArea}
          </div>
          <section class="mon-bb" aria-label="${esc(tx("mon.bbTitle", "黑匣子 · 高内存 Top 5 进程快照"))}">${renderBlackboxHTML(data, range, st)}</section>
        </div>`;

      bindPanelEvents(data, gaps);
      updateHoverUI();
      pendingFocusKey = null;
      restoreFocus(focusKey);
    }

    function bindPanelEvents(data, gaps) {
      if (!panel || !machine) return;
      const st = stateOf(machine.id, machine.online);

      panel.querySelectorAll("[data-mon-range]").forEach((b) => {
        b.onclick = () => {
          const nextR = b.dataset.monRange;
          if (!RANGES[nextR]) return;
          st.range = nextR;
          hover = null;
          openClusterKey = null;
          startTimer();
          draw(`.mon-bar [data-mon-range="${nextR}"]`);
          void loadHistory(false);
        };
      });

      const retryBtn = panel.querySelector("[data-mon-retry]");
      if (retryBtn) retryBtn.onclick = () => { void loadHistory(false); };

      const clearBtn = panel.querySelector("[data-mon-clear-scrub]");
      if (clearBtn) clearBtn.onclick = () => { hover = null; updateHoverUI(); };

      panel.querySelectorAll("[data-bb-t]").forEach((el) => {
        el.onpointerdown = (e) => { e.stopPropagation(); };
        el.onclick = (e) => {
          e.stopPropagation();
          const ts = Number(el.dataset.bbT);
          const focusSel = el.closest(".mon-bb") ? `.mon-bb [data-bb-t="${ts}"]` : `.mon-markers [data-bb-t="${ts}"]`;
          st.selectedSnapT = ts;
          openClusterKey = null;
          draw(focusSel);
        };
      });

      panel.querySelectorAll("[data-cluster-key]").forEach((el) => {
        el.onpointerdown = (e) => { e.stopPropagation(); };
        el.onclick = (e) => {
          e.stopPropagation();
          const k = el.dataset.clusterKey;
          openClusterKey = openClusterKey === k ? null : k;
          draw(openClusterKey ? ".mon-cluster-pop .mon-cluster-item" : `[data-cluster-key="${k}"]`);
        };
      });

      const closePop = panel.querySelector("[data-cluster-close]");
      if (closePop) {
        closePop.onpointerdown = (e) => { e.stopPropagation(); };
        closePop.onclick = (e) => {
          e.stopPropagation();
          const k = openClusterKey;
          openClusterKey = null;
          draw(k ? `[data-cluster-key="${k}"]` : null);
        };
      }

      panel.querySelectorAll("[data-chart-wrap]").forEach((wrap) => {
        const pickAt = (clientX) => {
          const rect = wrap.getBoundingClientRect();
          if (!rect.width) return;
          const rel = (clientX - rect.left) / rect.width;
          const frac = Math.max(0, Math.min(1, (rel * 440 - 42) / (440 - 52)));
          hover = resolveHoverAt(data.points || [], gaps, data.from, data.to, frac);
          updateHoverUI();
        };
        wrap.onpointermove = (e) => {
          if (e.target.closest?.(".mon-cluster-pop")) return;
          if (e.pointerType === "mouse" || e.buttons) pickAt(e.clientX);
        };
        wrap.onpointerdown = (e) => {
          if (e.target.closest?.("[data-bb-t], [data-cluster-key], .mon-cluster-pop")) return;
          pickAt(e.clientX);
        };
        wrap.onpointerleave = (e) => {
          if (e.pointerType === "mouse" && hover != null) {
            hover = null;
            updateHoverUI();
          }
        };
      });
    }

    function attach(targetPanel, nextMachine) {
      const samePanel = panel === targetPanel && machine?.id === nextMachine?.id;
      panel = targetPanel;
      machine = nextMachine;
      if (!samePanel) {
        hover = null;
        openClusterKey = null;
        document.removeEventListener("visibilitychange", onVisibility);
        window.removeEventListener("resize", onResize);
        document.addEventListener("visibilitychange", onVisibility);
        window.addEventListener("resize", onResize);
        resizeNarrow = narrow();
        startTimer();
        draw();
        void loadHistory(false);
      } else if (renderedData) {
        draw();
      }
    }

    function detach() {
      stopTimer();
      if (fetchCtrl) { fetchCtrl.abort(); fetchCtrl = null; }
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("resize", onResize);
      panel = null;
      machine = null;
      hover = null;
      openClusterKey = null;
      renderedData = null;
      renderedCharts = [];
      pendingFocusKey = null;
    }

    function forget(id) {
      machineStates.delete(id);
    }

    return { attach, detach, forget };
  }

  globalThis.collieMachineMonitor = {
    mount,
    clusterSnapshots,
    extractGaps,
    resolveHoverAt,
    fmtDurationShort,
    guardMemCritPct,
  };
})();
