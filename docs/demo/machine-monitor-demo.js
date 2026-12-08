// Browser-only demo mock for Hub persistent machine metrics APIs
// (/api/metrics/summary, /api/metrics/history, /api/metrics/retention).
(() => {
  "use strict";
  const prevFetch = window.fetch.bind(window);
  let demoRetention = { raw_seconds: 3600, one_min_seconds: 7 * 86400, ten_min_seconds: 30 * 86400 };

  function calcGuardWatermarks(memTotal) {
    const GiB = 1024 ** 3, MiB = 1024 ** 2;
    if (!memTotal) {
      return { blackbox_mem_pct: 85, mem_warn_pct: 85, mem_crit_pct: 92, guard_mem_warn_pct: 85, guard_mem_crit_pct: 92, guard_psi_crit: 15, guard_confirm_samples: 2, load_warn_per_core: 1.5, load_crit_per_core: 3.0 };
    }
    const warnFloor = Math.min(memTotal < 32 * GiB ? 2 * GiB : 4 * GiB, Math.floor(memTotal / 3));
    const warnEnter = Math.max(Math.floor(memTotal * 0.15), warnFloor);
    const minBand = Math.min(400 * MiB, Math.max(2, Math.floor(warnEnter / 4)));
    const critCap = warnEnter - minBand;
    const critEnter = Math.min(Math.max(Math.floor(memTotal * 0.08), Math.min(2 * GiB, critCap)), critCap);
    const critUsed = Math.round((1 - critEnter / memTotal) * 1000) / 10;
    const warnUsed = Math.round((1 - warnEnter / memTotal) * 1000) / 10;
    return {
      blackbox_mem_pct: 85,
      mem_warn_pct: 85,
      mem_crit_pct: critUsed,
      guard_mem_warn_pct: warnUsed,
      guard_mem_crit_pct: critUsed,
      guard_mem_crit_avail_bytes: critEnter,
      guard_psi_crit: 15,
      guard_confirm_samples: 2,
      load_warn_per_core: 1.5,
      load_crit_per_core: 3.0,
    };
  }

  function demoMetricsHistory(machine, rng, anchor) {
    const specs = { "1h": [3600, 10], "6h": [6 * 3600, 60], "24h": [24 * 3600, 240], "7d": [7 * 86400, 1800], "30d": [30 * 86400, 7200] };
    const [span, step] = specs[rng] || specs["1h"];
    const now = Math.floor(Date.now() / 10000) * 10;
    const isMac = machine === "macbook";
    const isOff = machine === "studio";
    const deadAt = now - 3 * 3600 - 600;
    const gapA = now - 18 * 3600;
    const gapB = gapA + 40 * 60;
    const anchored = anchor === "last" && isOff && deadAt < now;
    const to = anchored ? deadAt : now;
    const from = to - span;
    const agg = step > 10;
    const memTotal = isMac ? 48 * 2 ** 30 : 124 * 2 ** 30;
    const diskTotal = isMac ? 494e9 : 5.5e12;
    const cores = isMac ? 8 : 16;
    const bbTimesMac = [now - 1020, now - 660, now - 20];
    const bbTimesOff = [deadAt - 840, deadAt];

    const evalAt = (t) => {
      if (isOff && (t > deadAt || (t > gapA && t < gapB))) return null;
      const w = Math.sin(t / 1800) * 3.5 + Math.cos(t / 7200) * 2.5;
      if (isOff) {
        const before = deadAt - t;
        if (before <= 3600) {
          const u = 1 - before / 3600;
          const memPct = Math.min(98.2, 42 + u * 56.2);
          return { t, cpu: +(28 + u * 68.8).toFixed(1), load: +(6 + u * 50.6).toFixed(2), mem_used: Math.round(memTotal * memPct / 100), mem_total: memTotal, rx: Math.round(180e3 + u * 2.1e6), tx: Math.round(400e3 + u * 3.8e6), disk_used: Math.round(diskTotal * 0.42), disk_total: diskTotal };
        }
        return { t, cpu: +(22 + w).toFixed(1), load: +(4.2 + w * 0.25).toFixed(2), mem_used: Math.round(memTotal * (0.31 + w * 0.008)), mem_total: memTotal, rx: 140e3, tx: 380e3, disk_used: Math.round(diskTotal * 0.42), disk_total: diskTotal };
      }
      if (isMac) {
        const ramp = t >= now - 2700 ? Math.min(1, (t - (now - 2700)) / 2040) : 0;
        const ease = t > bbTimesMac[1] ? Math.max(0, (t - bbTimesMac[1]) / Math.max(1, now - bbTimesMac[1])) : 0;
        const memPct = t >= now - 2700 ? (62 + ramp * 27.4 - ease * 3.3) : (61 + w * 0.8);
        return { t, cpu: +(16 + ramp * 62 - ease * 14 + w * 0.6).toFixed(1), load: +(3.2 + ramp * 11 - ease * 1.4).toFixed(2), mem_used: Math.round(memTotal * Math.min(90, memPct) / 100), mem_total: memTotal, rx: Math.round(120e3 + ramp * 1.8e6), tx: Math.round(240e3 + ramp * 2.4e6), disk_used: Math.round(diskTotal * 0.86), disk_total: diskTotal };
      }
      return { t, cpu: +(14 + w * 1.4).toFixed(1), load: +(2.6 + w * 0.2).toFixed(2), mem_used: Math.round(memTotal * (0.11 + w * 0.004)), mem_total: memTotal, rx: Math.round(110e3 + Math.abs(w) * 40e3), tx: Math.round(520e3 + Math.abs(w) * 90e3), disk_used: Math.round(diskTotal * 0.14), disk_total: diskTotal };
    };

    const points = [];
    for (let t = from; t <= to; t += step) {
      if (isOff && t > deadAt) {
        if (!points.length || !points[points.length - 1].gap) points.push({ t, gap: true });
        continue;
      }
      const p = evalAt(t);
      if (!p) {
        if (!points.length || !points[points.length - 1].gap) points.push({ t, gap: true });
        continue;
      }
      if (agg) {
        const p2 = evalAt(Math.min(to, t + Math.floor(step / 2)));
        if (p2) {
          p.cpu_max = Math.max(p.cpu, p2.cpu);
          p.load_max = Math.max(p.load, p2.load);
          p.mem_max = Math.max(p.mem_used, p2.mem_used);
        }
      }
      points.push(p);
    }

    const gaps = [];
    if (isOff) {
      if (gapB > from && gapA < to) gaps.push({ from: Math.max(from, gapA), to: Math.min(to, gapB), kind: "historical" });
      if (deadAt < to) gaps.push({ from: Math.max(from, deadAt), to, kind: "offline" });
    }

    const mkProcs = (scale) => [
      { pid: 41208, name: "go-test-race", rss: Math.round(memTotal * 0.28 * scale) },
      { pid: 38912, name: "chromium", rss: Math.round(memTotal * 0.18 * scale) },
      { pid: 29410, name: "node", rss: Math.round(memTotal * 0.13 * scale) },
      { pid: 18421, name: "agy", rss: Math.round(memTotal * 0.08 * scale) },
      { pid: 14092, name: "compile", rss: Math.round(memTotal * 0.05 * scale) },
    ];
    const allBB = isMac
      ? bbTimesMac.map((t, i) => { const p = evalAt(t); return { t, mem_used: p.mem_used, mem_total: memTotal, cpu: p.cpu, load: p.load, procs: mkProcs(0.95 + i * 0.05) }; })
      : isOff
        ? bbTimesOff.map((t, i) => { const p = evalAt(t); return { t, mem_used: p.mem_used, mem_total: memTotal, cpu: p.cpu, load: p.load, procs: mkProcs(1.0 + i * 0.12) }; })
        : [];
    const bbInRange = allBB.filter((b) => b.t >= from && b.t <= to);
    const sys = isMac
      ? { os: "macOS 26.4.1", kernel: "Darwin 25.4.0", model: "Demo Mac", cpu: "Apple silicon", cores, boot: now - 86400 * 19 }
      : isOff
        ? { os: "Debian GNU/Linux 12 (bookworm)", kernel: "6.1.0-28-amd64", model: "Demo Workstation", cpu: "Virtual x86-64", cores, boot: now - 86400 * 12 }
        : { os: "Debian GNU/Linux 12 (bookworm)", kernel: "6.1.0-28-amd64", model: "Demo VM", cpu: "Virtual x86-64", cores, boot: now - 86400 * 41 };
    return {
      machine, online: !isOff, range: rng || "1h", step, from, to, anchored, last_sample_at: isOff ? deadAt : now,
      system: sys,
      disks: isMac ? [{ mount: "/", used: diskTotal * 0.86, total: diskTotal }] : [{ mount: "/", used: 14e9, total: 135e9 }, { mount: "/data", used: diskTotal * 0.14 - 14e9, total: diskTotal - 135e9 }],
      versions: isMac ? { claude: "2.1.306", codex: "0.167.0", herdr: "0.9.5" } : { claude: "2.1.302", codex: "0.167.0", agy: "1.5.16", herdr: "0.9.5" },
      points, gaps, blackbox: bbInRange,
      latest_blackbox: bbInRange.length === 0 && allBB.length ? allBB[allBB.length - 1] : undefined,
      watermarks: calcGuardWatermarks(memTotal),
      retention: demoRetention,
    };
  }

  async function demoMetricsSummary() {
    const now = Math.floor(Date.now() / 10000) * 10;
    const machines = await Promise.all(["", "macbook", "studio"].map(async (id) => {
      const h = demoMetricsHistory(id, id === "studio" ? "6h" : "1h", "");
      const alive = h.points.filter((p) => !p.gap);
      const end = alive.at(-1)?.t || now;
      const inHour = alive.filter((p) => p.t >= end - 3600);
      const stride = Math.max(1, Math.floor(inHour.length / 60));
      const spark = inHour.filter((_, i) => i % stride === 0 || i === inHour.length - 1);
      let tokens = null;
      if (h.online) {
        try {
          const r = await prevFetch(`/api/sysmon?machine=${encodeURIComponent(id)}&since=0`);
          if (r.ok) tokens = (await r.json()).tokens || null;
        } catch {}
      } else {
        const offRecent = Array.from({ length: 60 }, (_, i) => Math.round(180000 + Math.sin(i / 4) * 55000 + (i > 42 ? (i - 42) * 14000 : 0)));
        tokens = { per_minute: 0, today: 68.4e6, recent: offRecent, minute: Math.floor(end / 60) * 60 };
      }
      return {
        id, online: h.online, stale: !h.online, last_sample_at: h.last_sample_at,
        system: h.system, latest: alive.at(-1) || null, disks: h.disks, versions: h.versions,
        tokens, spark, blackbox_count_24h: id === "studio" ? 2 : (id === "macbook" ? 3 : 0),
      };
    }));
    return { at: now, watermarks: calcGuardWatermarks(0), retention: demoRetention, machines };
  }

  window.fetch = async (input, init) => {
    const url = new URL(typeof input === "string" ? input : input.url, location.href);
    const p = url.pathname;
    const method = (init?.method || (typeof input === "object" && input?.method) || "GET").toUpperCase();
    if (p === "/api/metrics/summary") return Response.json(await demoMetricsSummary());
    if (p === "/api/metrics/history") {
      return Response.json(demoMetricsHistory(url.searchParams.get("machine") || "", url.searchParams.get("range") || "1h", url.searchParams.get("anchor") || ""));
    }
    if (p === "/api/metrics/retention") {
      if (method === "PUT" && init?.body) demoRetention = { ...demoRetention, ...JSON.parse(init.body) };
      return Response.json(demoRetention);
    }
    return prevFetch(input, init);
  };
})();
