import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

function loadHeaderStatusModule({
  api,
  storage = new Map(),
  booted = true,
  draftsSignedOut = false,
  view = "collie",
  model = "gemini-3-flash",
  nowFn = () => Date.now(),
} = {}) {
  const src = readFileSync(new URL("../../web/app-header-status.js", import.meta.url), "utf8");
  const rendererSrc = readFileSync(new URL("../../web/header_status.js", import.meta.url), "utf8");
  const listeners = new Map();
  let renderCount = 0;
  let lastRenderedHTML = "";
  const toastCalls = [];
  let registeredFn = null;

  const store = {
    get(k, d) {
      if (!storage.has(k)) return d;
      try {
        return JSON.parse(storage.get(k));
      } catch {
        return d;
      }
    },
    set(k, v) {
      storage.set(k, JSON.stringify(v));
    },
    del(k) {
      storage.delete(k);
    },
  };

  const shared = {
    GLYPHS: { claude: "", codex: "", agy: "" },
    ico: () => "",
    narrow: () => false,
    taskPanel: { hidden: true },
    taskDock: { pinned: false },
    toggleTaskPanel: () => {},
    layerStep: () => {},
    navCur: 0,
    $: () => null,
    $$: () => [{ closest: () => null }],
    find: () => null,
    ext: [],
    extCur: "",
    view,
    booted,
    draftsSignedOut,
    lastRouterModel: model,
    lastRouter: { model },
    when: (t) => String(t || ""),
    composing: () => false,
    api,
    store,
    toast: (msg, tone) => toastCalls.push({ msg, tone }),
  };

  class FakeDate extends Date {
    static now() {
      return nowFn();
    }
  }

  const sandbox = {
    collieApp: {
      register(fn) {
        registeredFn = fn;
      },
    },
    window: {},
    document: {
      visibilityState: "visible",
      addEventListener(type, fn) {
        listeners.set(type, fn);
      },
    },
    history: { state: {}, replaceState() {}, back() {} },
    matchMedia: () => ({ matches: false }),
    URLSearchParams,
    Date: FakeDate,
    setTimeout,
    clearTimeout,
    setInterval: () => 0,
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(rendererSrc, sandbox);
  const realRender = sandbox.window.collieHeaderStatus.render;
  sandbox.window.collieHeaderStatus = {
    render(slots, opts) {
      renderCount++;
      lastRenderedHTML = realRender(slots, opts);
      return lastRenderedHTML;
    },
  };

  vm.runInNewContext(src, sandbox);
  const gen = registeredFn(shared);
  const exports = gen.next().value;
  gen.next();
  return {
    exports,
    shared,
    storage,
    get renderCount() { return renderCount; },
    get lastRenderedHTML() { return lastRenderedHTML; },
    toastCalls,
  };
}

const GOOD_USAGE_SLOT = {
  id: "usage",
  name: "订阅用量",
  state: "ok",
  status: {
    title: "订阅用量",
    compact: "Gemini · 5H 82% · 7D 90%",
    subline: "5H 82% · 7D 90%",
    items: [
      { label: "Gemini", value: "" },
      { label: "5H", value: "82%", percent: 82 },
      { label: "7D", value: "90%", percent: 90 },
    ],
    sections: [{
      title: "订阅额度",
      rows: [{
        label: "Gemini",
        meters: [
          { label: "5H", value: "剩 82%", percent: 82 },
          { label: "7D", value: "剩 90%", percent: 90 },
        ],
      }],
    }],
  },
};

const OTHER_SLOT = {
  id: "custom-ext",
  name: "Custom",
  state: "ok",
  status: {
    title: "Custom",
    compact: "Custom · OK",
    items: [{ label: "Custom", value: "OK" }],
  },
};

const CONFIRMED_EMPTY_USAGE = {
  id: "usage",
  name: "订阅用量",
  state: "ok",
  status: {
    title: "订阅用量",
    compact: "用量 · 未检测到订阅",
    items: [{ label: "用量", value: "未检测到登录", tone: "muted" }],
  },
};

test("degraded retain marks cached copy, never renews TTL, and expires after 30m", async () => {
  let now = 1_760_000_000_000;
  let nextResp = async () => ({ slots: [GOOD_USAGE_SLOT, OTHER_SLOT] });
  const env = loadHeaderStatusModule({ api: (url) => nextResp(url), nowFn: () => now });

  await env.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(env.exports.hdrStatus.slots.length, 2);
  const persisted = JSON.parse(env.storage.get("header-status-cache"));
  assert.equal(persisted.v, 2);
  assert.equal(persisted.savedAt, now);
  assert.equal(persisted.slot.id, "usage");

  // Network error at +5m keeps usage slot with 缓存 markers and preserves original savedAt.
  now += 5 * 60_000;
  nextResp = async () => { throw new Error("network down"); };
  await env.exports.fetchHeaderStatus({ fresh: true });
  assert.match(env.exports.hdrStatus.slots[0].status.compact, /缓存/);
  assert.match(env.exports.hdrStatus.slots[0].status.sections[0].rows[0].detail, /5m 前/);
  assert.equal(JSON.parse(env.storage.get("header-status-cache")).savedAt, persisted.savedAt);
  assert.equal(env.toastCalls.length, 1);

  // Degraded error slot at +20m still retains cached copy, updates age to 20m, does NOT renew savedAt.
  now += 15 * 60_000;
  nextResp = async () => ({ slots: [{ id: "usage", name: "订阅用量", state: "error", error: "timeout" }] });
  await env.exports.fetchHeaderStatus({ fresh: false });
  assert.equal(env.exports.hdrStatus.slots[0].state, "ok");
  assert.match(env.exports.hdrStatus.slots[0].status.compact, /缓存/);
  assert.match(env.exports.hdrStatus.slots[0].status.sections[0].rows[0].detail, /20m 前/);
  assert.equal(env.exports.hdrStatus.slots[0].status.sections[0].rows[0].badges.some((b) => b.text === "缓存"), true);
  assert.equal(JSON.parse(env.storage.get("header-status-cache")).savedAt, persisted.savedAt);

  // Past 30m TTL (+31m from original savedAt): stops retaining degraded error slot and clears localStorage.
  now += 11 * 60_000;
  await env.exports.fetchHeaderStatus({ fresh: false });
  assert.equal(env.exports.hdrStatus.slots[0].state, "error");
  assert.equal(env.storage.has("header-status-cache"), false);
});

test("confirmed empty usage clears localStorage so reload never resurrects old quota", async () => {
  const storage = new Map();
  let nextResp = async () => ({ slots: [GOOD_USAGE_SLOT] });
  const env1 = loadHeaderStatusModule({ api: (u) => nextResp(u), storage });
  await env1.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(storage.has("header-status-cache"), true);

  // Server confirms user logged out (state: ok, empty).
  nextResp = async () => ({ slots: [CONFIRMED_EMPTY_USAGE] });
  await env1.exports.fetchHeaderStatus({ fresh: false });
  assert.equal(env1.exports.hdrStatus.slots[0].status.compact, "用量 · 未检测到订阅");
  assert.equal(storage.has("header-status-cache"), false);

  // Cold reload must NOT resurrect previous Gemini slot.
  const env2 = loadHeaderStatusModule({ api: () => new Promise(() => {}), storage });
  env2.exports.maybeRefreshHeaderStatus();
  assert.equal(env2.exports.hdrStatus.slots.length, 0);
});

test("cold hydration annotates cached slot and replaces cleanly once live fetch settles", async () => {
  const now = 1_760_000_000_000;
  const storage = new Map();
  storage.set("header-status-cache", JSON.stringify({ v: 2, savedAt: now - 4 * 60_000, slot: GOOD_USAGE_SLOT }));

  let resolveFetch;
  const env = loadHeaderStatusModule({
    storage,
    nowFn: () => now,
    api: () => new Promise((resolve) => { resolveFetch = resolve; }),
  });

  env.exports.maybeRefreshHeaderStatus();
  assert.equal(env.exports.hdrStatus.slots.length, 1);
  assert.match(env.exports.hdrStatus.slots[0].status.compact, /缓存/);
  assert.match(env.exports.hdrStatus.slots[0].status.sections[0].rows[0].detail, /4m 前/);
  assert.ok(env.renderCount >= 1);

  const freshSlot = structuredClone(GOOD_USAGE_SLOT);
  freshSlot.status.compact = "Gemini · 5H 66% · 7D 84%";
  resolveFetch({ slots: [freshSlot] });
  await env.exports.hdrStatus.inflight;
  assert.equal(env.exports.hdrStatus.slots[0].status.compact, "Gemini · 5H 66% · 7D 84%");

  // Calling fetchHeaderStatus() directly (as boot() does) also hydrates cached slot before fetch settles.
  const storage2 = new Map([["header-status-cache", JSON.stringify({ v: 2, savedAt: now - 2 * 60_000, slot: GOOD_USAGE_SLOT })]]);
  const env2 = loadHeaderStatusModule({ storage: storage2, nowFn: () => now, api: () => new Promise(() => {}) });
  env2.exports.fetchHeaderStatus();
  assert.equal(env2.exports.hdrStatus.slots.length, 1);
  assert.match(env2.exports.hdrStatus.slots[0].status.compact, /缓存/);
});

test("resetHeaderStatus clears state, storage, and invalidates in-flight responses across auth transitions", async () => {
  const now = 1_760_000_000_000;
  const storage = new Map();
  storage.set("header-status-cache", JSON.stringify({ v: 2, savedAt: now - 60_000, slot: GOOD_USAGE_SLOT }));

  let resolveOldFetch;
  const env = loadHeaderStatusModule({
    storage,
    nowFn: () => now,
    api: () => new Promise((resolve) => { resolveOldFetch = resolve; }),
  });

  env.exports.maybeRefreshHeaderStatus();
  assert.equal(env.exports.hdrStatus.slots.length, 1);

  // User switches login / logs out while old request is still in flight.
  env.exports.resetHeaderStatus();
  assert.equal(env.exports.hdrStatus.slots.length, 0);
  assert.equal(storage.has("header-status-cache"), false);

  // Old in-flight response settles late -> must be ignored completely.
  resolveOldFetch({ slots: [GOOD_USAGE_SLOT] });
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(env.exports.hdrStatus.slots.length, 0);
  assert.equal(storage.has("header-status-cache"), false);

  // Signed-out page must not hydrate even if cache is present.
  storage.set("header-status-cache", JSON.stringify({ v: 2, savedAt: now - 30_000, slot: GOOD_USAGE_SLOT }));
  env.shared.draftsSignedOut = true;
  env.exports.maybeRefreshHeaderStatus();
  assert.equal(env.exports.hdrStatus.slots.length, 0);

  // Verify auth lifecycle call sites invoke resetHeaderStatus.
  const authSrc = readFileSync(new URL("../../web/app-auth-state.js", import.meta.url), "utf8");
  const appSrc = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
  assert.ok((authSrc.match(/resetHeaderStatus/g) || []).length >= 4, "app-auth-state.js must reset header status on showLogin/login/pair/logout");
  assert.ok((appSrc.match(/resetHeaderStatus/g) || []).length >= 2, "app.js must reset header status on token/pair URL switch and draft scope clear");
});

test("corrupted or legacy localStorage payloads are rejected, deleted, and never throw on render", () => {
  const now = 1_760_000_000_000;
  const badPayloads = [
    JSON.stringify({ v: 2, savedAt: now, slot: { id: "usage", state: "ok", status: { sections: [{ rows: [null] }] } } }),
    JSON.stringify({ v: 2, savedAt: now, slot: { id: "usage", state: "ok", status: { sections: [{ title: "订阅额度", rows: [{ label: "Claude", badges: [null] }] }] } } }),
    JSON.stringify({ v: 2, savedAt: now, slot: { id: "usage", state: "ok", status: { sections: [{ title: "订阅额度", rows: [{ label: "Claude", meters: [null] }] }] } } }),
    JSON.stringify({ v: 2, savedAt: now, slot: { id: "usage", state: "ok", status: { items: [null] } } }),
    JSON.stringify({ v: 2, savedAt: now - 40 * 60_000, slot: GOOD_USAGE_SLOT }),
    JSON.stringify({ at: now - 60_000, slots: [GOOD_USAGE_SLOT] }), // legacy v1 shape
    JSON.stringify({ v: 2, savedAt: now, slot: OTHER_SLOT }), // non-usage slot
    "{bad-json",
  ];

  for (const raw of badPayloads) {
    const storage = new Map([["header-status-cache", raw]]);
    const env = loadHeaderStatusModule({ storage, nowFn: () => now, api: () => new Promise(() => {}) });
    assert.doesNotThrow(() => env.exports.maybeRefreshHeaderStatus());
    assert.equal(env.exports.hdrStatus.slots.length, 0);
    assert.equal(storage.has("header-status-cache"), false);
  }
});

test("i18n localizes mobile compact, partial cache, and node failure texts completely in English", () => {
  const i18nCore = readFileSync(new URL("../../web/i18n.js", import.meta.url), "utf8");
  const i18nServer = readFileSync(new URL("../../web/i18n-server.js", import.meta.url), "utf8");
  const ctx = {
    globalThis: {},
    localStorage: { getItem: () => "en", setItem() {} },
    navigator: { language: "en-US" },
  };
  ctx.globalThis = ctx;
  vm.runInNewContext(i18nCore, ctx);
  vm.runInNewContext(i18nServer, ctx);
  const lq = ctx.CollieI18n.localizeQuotaText;

  const cases = [
    ["缓存", "Cached"],
    ["部分缓存", "Partial cache"],
    ["待刷新", "Refresh needed"],
    ["5H 待刷新", "5H stale"],
    ["缓存 4h 前", "Cached 4h ago"],
    ["Claude · 5H 待刷新 · 7D 已重置 · 缓存", "Claude · 5H stale · 7D reset · Cached"],
    ["Claude · 5H 80% · 7D 60% · 部分缓存", "Claude · 5H 80% · 7D 60% · Partial cache"],
    ["原重置于 05:30 · 缓存已过期", "Reset at 05:30 · Cache expired"],
    ["部分窗口使用缓存（7D 4h 前）", "Partial cache (7D 4h ago)"],
    ["使用缓存（45m 前）· 用量接口限流，已自动退避", "Cached (45m ago) · Usage API rate limited, backing off"],
    ["使用缓存（4h 前）· 节点读取超时或隧道断开", "Cached (4h ago) · Node read timed out or tunnel disconnected"],
    ["使用缓存（10m 前）· 本地凭据读取失败", "Cached (10m ago) · Failed to read local credentials"],
    ["使用缓存：用量接口返回 HTTP 502", "Cached: Usage API returned HTTP 502"],
    ["使用缓存（10m 前）· 节点返回 HTTP 502", "Cached (10m ago) · Node returned HTTP 502"],
    ["使用缓存（12m 前）· 节点暂离线", "Cached (12m ago) · Node offline"],
  ];

  for (const [input, expected] of cases) {
    const out = lq(input);
    assert.equal(out, expected);
    assert.equal(/[\u4e00-\u9fff]/.test(out), false, `Chinese residual in "${out}" for input "${input}"`);
  }
});
