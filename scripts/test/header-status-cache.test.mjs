import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

function loadHeaderStatusModule({ api, storage = new Map(), booted = true, view = "collie", model = "gemini-3-flash" } = {}) {
  const src = readFileSync(new URL("../../web/app-header-status.js", import.meta.url), "utf8");
  const listeners = new Map();
  let renderCount = 0;
  let toastCalls = [];
  let registeredFn = null;

  const store = {
    get(k, d) {
      if (!storage.has(k)) return d;
      return JSON.parse(storage.get(k));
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
    lastRouterModel: model,
    lastRouter: { model },
    when: (t) => String(t || ""),
    composing: () => false,
    api,
    store,
    toast: (msg, tone) => toastCalls.push({ msg, tone }),
  };

  const sandbox = {
    collieApp: {
      register(fn) {
        registeredFn = fn;
      },
    },
    window: {
      collieHeaderStatus: {
        patch() {
          renderCount++;
        },
        render() {
          renderCount++;
          return "<div></div>";
        },
      },
    },
    document: {
      visibilityState: "visible",
      addEventListener(type, fn) {
        listeners.set(type, fn);
      },
    },
    history: { state: {}, replaceState() {}, back() {} },
    matchMedia: () => ({ matches: false }),
    URLSearchParams,
    Date,
    setTimeout,
    clearTimeout,
    setInterval: () => 0,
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

test("retains last readable usage slot on fetch failure and degraded error/starting slot responses", async () => {
  let nextResp = async () => ({ slots: [GOOD_USAGE_SLOT] });
  const env = loadHeaderStatusModule({ api: (url) => nextResp(url) });

  await env.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(env.exports.hdrStatus.slots.length, 1);
  assert.equal(env.exports.hdrStatus.slots[0].status.compact, "Gemini · 5H 82% · 7D 90%");
  assert.ok(env.storage.has("header-status-cache"));

  // Network/HTTP error during refresh keeps existing 5H/7D slots without clearing.
  nextResp = async () => { throw new Error("network down"); };
  await env.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(env.exports.hdrStatus.slots[0].status.compact, "Gemini · 5H 82% · 7D 90%");
  assert.equal(env.toastCalls.length, 1);

  // Degraded slot (state=error or starting without readable status) keeps last readable slot.
  nextResp = async () => ({ slots: [{ id: "usage", name: "订阅用量", state: "error", error: "timeout" }] });
  await env.exports.fetchHeaderStatus({ fresh: false });
  assert.equal(env.exports.hdrStatus.slots[0].state, "ok");
  assert.equal(env.exports.hdrStatus.slots[0].status.compact, "Gemini · 5H 82% · 7D 90%");

  // Updated live slot replaces cached slot cleanly.
  const updated = structuredClone(GOOD_USAGE_SLOT);
  updated.status.compact = "Gemini · 5H 74% · 7D 88%";
  nextResp = async () => ({ slots: [updated] });
  await env.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(env.exports.hdrStatus.slots[0].status.compact, "Gemini · 5H 74% · 7D 88%");

  // Disabled extension (omitted from server slots) clears local cache cleanly.
  nextResp = async () => ({ slots: [] });
  await env.exports.fetchHeaderStatus({ fresh: false });
  assert.equal(env.exports.hdrStatus.slots.length, 0);
  assert.equal(env.storage.has("header-status-cache"), false);
});

test("hydrates cached header slots immediately on cold load before first fetch settles", async () => {
  const storage = new Map();
  storage.set("header-status-cache", JSON.stringify({ at: Date.now() - 60_000, slots: [GOOD_USAGE_SLOT] }));

  let resolveFetch;
  const env = loadHeaderStatusModule({
    storage,
    api: () => new Promise((resolve) => { resolveFetch = resolve; }),
  });

  env.exports.maybeRefreshHeaderStatus();
  assert.equal(env.exports.hdrStatus.slots.length, 1);
  assert.equal(env.exports.hdrStatus.slots[0].status.compact, "Gemini · 5H 82% · 7D 90%");
  assert.ok(env.renderCount >= 1);

  const freshSlot = structuredClone(GOOD_USAGE_SLOT);
  freshSlot.status.compact = "Gemini · 5H 66% · 7D 84%";
  resolveFetch({ slots: [freshSlot] });
  await env.exports.hdrStatus.inflight;
  assert.equal(env.exports.hdrStatus.slots[0].status.compact, "Gemini · 5H 66% · 7D 84%");
});

test("ignores expired localStorage cache on cold load", async () => {
  const storage = new Map();
  storage.set("header-status-cache", JSON.stringify({ at: Date.now() - 40 * 60_000, slots: [GOOD_USAGE_SLOT] }));

  const env = loadHeaderStatusModule({
    storage,
    api: () => new Promise(() => {}),
  });

  env.exports.maybeRefreshHeaderStatus();
  assert.equal(env.exports.hdrStatus.slots.length, 0);
  assert.equal(env.storage.has("header-status-cache"), false);
});

test("i18n localizes stale cache and expired window quota labels in English", () => {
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

  assert.equal(lq("缓存"), "Cached");
  assert.equal(lq("待刷新"), "Refresh needed");
  assert.equal(lq("5H 待刷新"), "5H stale");
  assert.equal(lq("原重置于 05:30 · 缓存已过期"), "Reset at 05:30 · Cache expired");
  assert.equal(lq("使用缓存（45m 前）· 用量接口限流，已自动退避"), "Cached (45m ago) · Usage API rate limited, backing off");
  assert.equal(lq("使用缓存（12m 前）· 节点暂离线"), "Cached (12m ago) · Node offline");
});
