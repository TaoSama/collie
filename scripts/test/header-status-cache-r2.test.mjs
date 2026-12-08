import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

function createAsyncLocks() {
  const queues = new Map();
  return {
    request(name, fn) {
      const prev = queues.get(name) || Promise.resolve();
      let release;
      const tail = new Promise((r) => { release = r; });
      const next = prev.then(() => tail);
      queues.set(name, next);
      return prev.then(async () => {
        try { return await fn(); } finally { release(); }
      });
    },
    drain(name) {
      return queues.get(name) || Promise.resolve();
    },
  };
}

function loadTab({ storage, locks = null, nowFn = () => Date.now(), api = async () => ({ slots: [] }), onStorageOp = null } = {}) {
  const cacheSrc = readFileSync(new URL("../../web/app-header-status-cache.js", import.meta.url), "utf8");
  const src = readFileSync(new URL("../../web/app-header-status.js", import.meta.url), "utf8");
  const rendererSrc = readFileSync(new URL("../../web/header_status.js", import.meta.url), "utf8");
  let lastHTML = "";

  const store = {
    get(k, d) {
      onStorageOp?.("get", k);
      if (!storage.has(k)) return d;
      try { return JSON.parse(storage.get(k)); } catch { return d; }
    },
    set(k, v) {
      onStorageOp?.("set", k, v);
      storage.set(k, JSON.stringify(v));
    },
    del(k) {
      onStorageOp?.("del", k);
      storage.delete(k);
    },
    keys(prefix = "") {
      onStorageOp?.("keys", prefix);
      return [...storage.keys()].filter((k) => k.startsWith(prefix));
    },
  };

  const shared = {
    GLYPHS: { claude: "", codex: "", agy: "" }, ico: () => "", narrow: () => false,
    taskPanel: { hidden: true }, taskDock: { pinned: false }, toggleTaskPanel: () => {},
    layerStep: () => {}, navCur: 0, $: () => null, $$: () => [{ closest: () => null, classList: { remove() {} } }],
    find: () => null, ext: [], extCur: "", view: "collie", booted: true, draftsSignedOut: false,
    lastRouterModel: "claude-opus-4", lastRouter: { model: "claude-opus-4" },
    when: (t) => String(t || ""), composing: () => false, api, store, toast: () => {},
  };

  class FakeDate extends Date { static now() { return nowFn(); } }
  const registeredFns = [];
  const sandbox = {
    collieApp: { register(fn) { registeredFns.push(fn); } },
    window: {}, document: { visibilityState: "visible", addEventListener() {} },
    navigator: locks ? { locks } : {},
    addEventListener() {}, BroadcastChannel: undefined,
    history: { state: {}, replaceState() {}, back() {} }, matchMedia: () => ({ matches: false }),
    CSS: { escape: (s) => String(s) }, URLSearchParams, Date: FakeDate,
    setTimeout: () => 0, clearTimeout() {}, setInterval: () => 0,
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(rendererSrc, sandbox);
  const realRender = sandbox.window.collieHeaderStatus.render;
  sandbox.window.collieHeaderStatus = { render(slots, opts) { lastHTML = realRender(slots, opts); return lastHTML; } };
  vm.runInNewContext(cacheSrc, sandbox);
  vm.runInNewContext(src, sandbox);

  const gens = registeredFns.map((fn) => fn(shared));
  const exports = {};
  for (const g of gens) {
    const mod = g.next().value || {};
    Object.defineProperties(shared, Object.getOwnPropertyDescriptors(mod));
    Object.defineProperties(exports, Object.getOwnPropertyDescriptors(mod));
  }
  for (const g of gens) g.next();
  return { exports, shared, get lastHTML() { return lastHTML; } };
}

function slotWith(pct, email = "") {
  const sections = [{
    title: "订阅额度",
    rows: [{ label: "Claude", meters: [{ label: "5H", value: `剩 ${pct}%`, percent: pct }] }],
  }];
  if (email) sections.push({ title: "node-m", icon: "machine", rows: [{ label: "Claude", sublabel: email, value: "10k tok" }] });
  return {
    id: "usage", name: "订阅用量", state: "ok",
    status: {
      title: "订阅用量", compact: `Claude · 5H ${pct}%`, subline: `5H ${pct}%`,
      items: [{ label: "Claude", value: "" }, { label: "5H", value: `${pct}%`, percent: pct }],
      sections,
    },
  };
}

test("R2#1 per-switch pending keys prevent Tab A endAuthSwitch from erasing Tab B registration", async () => {
  const now = 1_760_000_000_000;
  const storage = new Map();
  const tabA = loadTab({ storage, nowFn: () => now });
  const tabB = loadTab({ storage, nowFn: () => now });

  const swA = tabA.exports.beginHeaderStatusAuthSwitch();
  let insertedB = false;
  let swB = "";

  // Interleave: right as Tab A deletes its own pending key, Tab B registers swB.
  const origDel = tabA.shared.store.del;
  tabA.shared.store.del = (k) => {
    if (!insertedB && k === "header-status-auth-pending." + swA) {
      insertedB = true;
      swB = tabB.exports.beginHeaderStatusAuthSwitch();
    }
    return origDel(k);
  };
  tabA.exports.endHeaderStatusAuthSwitch(swA);

  assert.equal(insertedB, true);
  assert.equal(tabB.shared.hsCache.isAuthSwitching(tabB.shared.store, now), true);

  // While Tab B is still pending, Tab C cannot persist old-cookie 83% and Tab D cannot hydrate it.
  const tabC = loadTab({ storage, nowFn: () => now, api: async () => ({ slots: [slotWith(83)] }) });
  await tabC.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(storage.has("header-status-cache"), false);

  const tabD = loadTab({ storage, nowFn: () => now, api: () => new Promise(() => {}) });
  tabD.exports.fetchHeaderStatus();
  assert.equal(tabD.exports.hdrStatus.slots.length, 0);

  // Once Tab B ends, switching clears cleanly and new writes persist.
  tabB.exports.endHeaderStatusAuthSwitch(swB);
  assert.equal(tabB.shared.hsCache.isAuthSwitching(tabB.shared.store, now), false);
  await tabC.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(storage.has("header-status-cache"), true);
});

test("R2#3 Web Locks serialize prune and legacy migration against concurrent Tab B fresh 86% write", async () => {
  const savedAt = 1_760_000_000_000;
  let now = savedAt + 32 * 60_000;
  const locks = createAsyncLocks();

  // Case A: Tab A starts prune while expired 82% is stored, queued behind Tab B's fresh 86% write.
  const storageA = new Map([
    ["header-status-auth-gen", JSON.stringify("g1")],
    ["header-status-cache", JSON.stringify({ v: 2, authGen: "g1", savedAt, slot: slotWith(82) })],
  ]);
  const tabA = loadTab({ storage: storageA, locks, nowFn: () => now });
  const tabB = loadTab({ storage: storageA, locks, nowFn: () => now, api: async () => ({ slots: [slotWith(86)] }) });

  let releaseGate;
  const gate = new Promise((r) => { releaseGate = r; });
  const hold = locks.request("collie-header-status-cache", () => gate);
  const bWrite = tabB.exports.fetchHeaderStatus({ fresh: true });
  const aPrune = tabA.shared.hsCache.pruneExpiredStorage(tabA.shared.store, now);
  releaseGate();
  await Promise.all([hold, bWrite, aPrune, locks.drain("collie-header-status-cache")]);

  assert.equal(storageA.has("header-status-cache"), true, "Tab A prune must NOT delete Tab B fresh 86%");
  assert.equal(storageA.get("header-status-cache").includes("86%"), true);

  // Case B: Tab A reads legacy 82% (with email) and queues migration, while Tab B writes fresh 86% first.
  now = savedAt + 5 * 60_000;
  const storageB = new Map([
    ["header-status-auth-gen", JSON.stringify("g2")],
    ["header-status-cache", JSON.stringify({ v: 2, authGen: "g2", savedAt, slot: slotWith(82, "old@example.com") })],
  ]);
  const tabA2 = loadTab({ storage: storageB, locks, nowFn: () => now, api: () => new Promise(() => {}) });
  const tabB2 = loadTab({ storage: storageB, locks, nowFn: () => now, api: async () => ({ slots: [slotWith(86)] }) });

  let releaseGate2;
  const gate2 = new Promise((r) => { releaseGate2 = r; });
  const hold2 = locks.request("collie-header-status-cache", () => gate2);
  const bWrite2 = tabB2.exports.fetchHeaderStatus({ fresh: true });
  // Tab A cold-hydrates legacy 82% while Tab B's write is queued ahead on the lock.
  tabA2.exports.fetchHeaderStatus();
  releaseGate2();
  await Promise.all([hold2, bWrite2, locks.drain("collie-header-status-cache")]);

  const finalRaw = storageB.get("header-status-cache");
  assert.equal(typeof finalRaw, "string");
  assert.equal(finalRaw.includes("86%"), true, "legacy migration must NOT overwrite Tab B fresh 86%");
  assert.equal(finalRaw.includes("old@example.com"), false);
});

test("R2#4 successful response missing usage slot clears cache while transient error preserves valid shared cache", async () => {
  const now = 1_760_000_000_000;
  const storage = new Map();
  let nextResp = async () => ({ slots: [slotWith(86)] });
  const tabA = loadTab({ storage, nowFn: () => now, api: () => nextResp() });

  await tabA.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(storage.get("header-status-cache").includes("86%"), true);

  // Transient error slot (state="error") keeps valid shared 86% cache.
  nextResp = async () => ({ slots: [{ id: "usage", name: "订阅用量", state: "error", error: "暂不可用" }] });
  await tabA.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(storage.has("header-status-cache"), true);
  assert.equal(storage.get("header-status-cache").includes("86%"), true);

  // Usage extension disabled -> Hub returns successful { slots: [] } -> MUST remove cache!
  nextResp = async () => ({ slots: [] });
  await tabA.exports.fetchHeaderStatus({ fresh: true });
  assert.equal(storage.has("header-status-cache"), false);

  // Cold-boot Tab B with hanging request must NOT display old 86%.
  const tabB = loadTab({ storage, nowFn: () => now, api: () => new Promise(() => {}) });
  tabB.exports.fetchHeaderStatus();
  assert.equal(tabB.exports.hdrStatus.slots.length, 0);
  assert.equal(tabB.lastHTML.includes("86%"), false);
});
