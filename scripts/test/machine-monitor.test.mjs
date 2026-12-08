import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import vm from "node:vm";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const monitorSrc = fs.readFileSync(path.join(root, "web/machine-monitor.js"), "utf8");

function loadMonitor(extra = {}) {
  const ctx = {
    URLSearchParams,
    AbortController,
    Date,
    Math,
    Number,
    String,
    Array,
    Map,
    Set,
    setInterval: () => 1,
    clearInterval: () => {},
    document: {
      visibilityState: "visible",
      activeElement: null,
      addEventListener() {},
      removeEventListener() {},
    },
    window: {
      addEventListener() {},
      removeEventListener() {},
    },
    ...extra,
  };
  ctx.globalThis = ctx;
  vm.runInNewContext(monitorSrc, ctx);
  return ctx.collieMachineMonitor;
}

test("extractGaps preserves both historical and trailing offline gaps across 7d and 30d", () => {
  const mod = loadMonitor();
  const now = 1703000000;
  const from30d = now - 30 * 86400;
  const deadAt = now - 3 * 3600;
  const pts = [
    { t: deadAt - 7200 * 4, cpu: 20, mem_used: 10e9, mem_total: 64e9 },
    { t: deadAt - 7200 * 3, cpu: 22, mem_used: 12e9, mem_total: 64e9 },
    { t: deadAt - 7200 * 2, gap: true },
    { t: deadAt - 7200, cpu: 30, mem_used: 20e9, mem_total: 64e9 },
    { t: deadAt, cpu: 96, mem_used: 62e9, mem_total: 64e9 },
  ];
  const gaps = mod.extractGaps(pts, from30d, now, 7200, false);
  assert.equal(gaps.length, 2);
  assert.equal(gaps[0].kind, "historical");
  assert.equal(gaps[1].kind, "offline");
  assert.equal(gaps[1].start, deadAt);
  assert.equal(gaps[1].end, now);

  // Hovering inside narrow historical gap or trailing offline gap reports gap=true
  const histFrac = ((deadAt - 7200 * 2) - from30d) / (now - from30d);
  const hHist = mod.resolveHoverAt(pts, gaps, from30d, now, histFrac);
  assert.equal(hHist.gap, true);
  assert.equal(hHist.gapInfo.kind, "historical");

  const offFrac = ((now - 1800) - from30d) / (now - from30d);
  const hOff = mod.resolveHoverAt(pts, gaps, from30d, now, offFrac);
  assert.equal(hOff.gap, true);
  assert.equal(hOff.gapInfo.kind, "offline");
});

test("clusterSnapshots keeps spaced desktop dots separate and merges tight long-window/mobile dots", () => {
  const mod = loadMonitor();
  const now = 1703000000;
  const snaps = [
    { t: now - 1010, mem_used: 856, mem_total: 1000 },
    { t: now - 690,  mem_used: 894, mem_total: 1000 },
    { t: now - 20,   mem_used: 861, mem_total: 1000 },
  ];

  // 1h desktop: x spans 388 SVG units -> 320s gap ≈ 34.5 units (>= 32) => 3 separate markers
  const x1h = (t) => 42 + ((t - (now - 3600)) / 3600) * 388;
  const desk1h = mod.clusterSnapshots(snaps, x1h, false);
  assert.equal(desk1h.length, 3);

  // 1h mobile (minSep=60): first two merge into cluster of 2, third stays separate
  const mob1h = mod.clusterSnapshots(snaps, x1h, true);
  assert.equal(mob1h.length, 2);
  assert.equal(mob1h[0].items.length, 2);
  assert.equal(mob1h[0].peakSnap.t, now - 690);

  // 24h desktop: all 3 snapshots merge into 1 cluster with peak 89.4%
  const x24h = (t) => 42 + ((t - (now - 86400)) / 86400) * 388;
  const desk24h = mod.clusterSnapshots(snaps, x24h, false);
  assert.equal(desk24h.length, 1);
  assert.equal(desk24h[0].items.length, 3);
  assert.equal(desk24h[0].peakSnap.t, now - 690);
});

test("guardMemCritPct and fmtDurationShort compute exact host-RAM thresholds and retention labels", () => {
  const mod = loadMonitor();
  const GiB = 1024 ** 3;
  // 124 GiB host: max(8% * 124, 2) = 9.92 GiB -> 92.0%
  assert.equal(Math.round(mod.guardMemCritPct(124 * GiB)), 92);
  // 16 GiB host: max(8% * 16 = 1.28, 2) = 2 GiB -> 87.5%
  assert.equal(mod.guardMemCritPct(16 * GiB), 87.5);
  assert.equal(mod.fmtDurationShort(3600), "1h");
  assert.equal(mod.fmtDurationShort(7 * 86400), "7d");
  assert.equal(mod.fmtDurationShort(30 * 86400), "30d");
});

test("mounted monitor renders offline 1h empty window safely with latest_blackbox quick jump", async () => {
  const mod = loadMonitor();
  const now = 1703000000;
  const deadAt = now - 3 * 3600;
  let renderedHTML = "";
  const fakePanel = {
    set innerHTML(v) { renderedHTML = v; },
    get innerHTML() { return renderedHTML; },
    contains: () => false,
    querySelector: () => null,
    querySelectorAll: () => [],
  };
  const calls = [];
  const monitor = mod.mount({
    api: async (url) => {
      calls.push(url);
      return {
        machine: "node-a",
        online: false,
        range: "1h",
        step: 10,
        from: now - 3600,
        to: now,
        last_sample_at: deadAt,
        system: { cores: 16 },
        points: [],
        blackbox: [],
        latest_blackbox: { t: deadAt, mem_used: 98, mem_total: 100, procs: [] },
        watermarks: { blackbox_mem_pct: 85, guard_mem_crit_pct: 92, guard_load_warn_per_core: 1.5, guard_load_crit_per_core: 3.0 },
        retention: { raw_seconds: 3600, one_min_seconds: 7 * 86400, ten_min_seconds: 30 * 86400 },
      };
    },
    esc: (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;"),
    ico: () => "<svg></svg>",
    narrow: () => false,
    bytesText: (n) => `${n} B`,
    rateText: (n) => `${n} B/s`,
    pctText: (v) => v == null ? "—" : `${v.toFixed(1)}%`,
  });

  monitor.attach(fakePanel, { id: "node-a", name: "node-a", online: false });
  await new Promise((r) => setImmediate(r));

  // Offline machine defaults to 24h on first open
  assert.match(calls[0], /range=24h/);
  assert.ok(!renderedHTML.includes("Infinity"), "must never emit -Infinity% on empty points");
  assert.ok(!renderedHTML.includes("NaN"), "must never emit NaN");
  assert.match(renderedHTML, /mon-empty-window/);
  assert.match(renderedHTML, /data-mon-range="24h"/);
  monitor.detach();
});
