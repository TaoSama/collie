// Regression tests for jumpPin lifecycle boundaries (r1 P1-1 / P1-2 / P1-3):
// 1) Topic filter switching / returning to "All" clears jumpPin & skips hidden anchors.
// 2) SSE disconnect / auto-reconnect / new EventSource clears stale jumpPin without breaking cold-boot deep links.
// 3) Late async loadAround() response after user manual scroll never hijacks scrollTop or re-pins.
// node --test scripts/test/pending-jump-lifecycle.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

test("P1-1: switching topic filter releases jumpPin, and hidden (.pt-hide) target is never anchored", async () => {
  const pureCtx = { window: {}, TextEncoder, AbortController, AbortSignal, URLSearchParams };
  for (const file of ["icons.js", "topics.js"]) vm.runInNewContext(readWeb(file), pureCtx);

  const docListeners = new Map();
  const makeClassList = () => {
    const s = new Set();
    return {
      add: (...cs) => cs.forEach((c) => c && s.add(c)),
      remove: (...cs) => cs.forEach((c) => s.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !s.has(c) : !!f; on ? s.add(c) : s.delete(c); return on; },
      contains: (c) => s.has(c),
    };
  };
  const makeEl = (id = "", dataset = {}) => ({
    id, dataset, hidden: false, children: [], classList: makeClassList(),
    scrollTop: 500, scrollHeight: 900, clientHeight: 400, offsetTop: 0, offsetHeight: 60, offsetParent: null,
    style: { setProperty() {}, getPropertyValue: () => "" },
    getBoundingClientRect: () => ({ top: 68, bottom: 128, left: 0, right: 800, height: 60 }),
    addEventListener() {}, remove() {}, before() {}, replaceChildren() {}, setAttribute() {}, removeAttribute() {}, getAttribute: () => null,
    querySelector: () => null, querySelectorAll: () => [],
    matches: () => false, closest: () => null,
  });

  const sc = makeEl("sc");
  const thread = makeEl("super-thread");
  thread.parentElement = sc;
  const e1 = makeEl("", { id: "e1", ptTopic: "话题甲" });
  const e2 = makeEl("", { id: "e2", ptTopic: "话题乙" });
  thread.children = [e1, e2];
  const pendingWrap = makeEl("pending-wrap");
  const composer = makeEl("composer");
  pendingWrap.parentElement = composer;
  composer.insertBefore = () => {};
  const idMap = {
    "#super-thread": thread, "#pending-wrap": pendingWrap, "#v-collie": makeEl("v-collie"),
    "#run-view": makeEl("run-view"), "#run-thread": makeEl("run-thread"), "#run-body": makeEl("run-body"),
    "#run-title": makeEl("run-title"), "#run-composer": makeEl("run-composer"), "#app": makeEl("app"), "#task-panel": makeEl("task-panel"),
  };

  const shared = {
    $: (s) => idMap[s] || null,
    $$: (s) => s === "#super-thread > [data-pt-topic]" ? [e1, e2] : [],
    esc, view: "collie", AT_BOTTOM_PX: 36, readPlacement: 1, jumpSeq: 0, navCur: 0,
    flashEntry: { id: "", until: 0 }, activeCollieRestore: null, readOpenPending: false, pendingOpen: false,
    quietChatReveal: "", runs: { folded: new Set(), member: new Map() }, runOpen: null, pendingSays: [],
    superRead: { read: null },
    store: { get: (_, d) => d, set() {} },
    lendRunPane: () => ({ yieldRun() {} }),
    renderPendingBar() {}, renderSuper() {}, renderTaskPanel() {}, captureViewScroll() {}, updateSuperJump() {}, replayClass() {},
    markProgrammaticScroll() {}, toast: (m) => assert.fail(m),
    scrollToAsync: async (el, top) => { el.scrollTop = top; },
    api: async () => ({ files: [], entries: [] }),
    sup: {
      topics: [{ name: "话题甲", color: 1, state: "doing", count: 1 }, { name: "话题乙", color: 2, state: "doing", count: 1 }],
      entries: [{ id: "e1", role: "collie", topic: "话题甲", text: "a" }, { id: "e2", role: "collie", topic: "话题乙", text: "b" }],
    },
  };

  const modules = [];
  const win = {
    CSS: { escape: String },
    collieTopics: pureCtx.window.collieTopics,
    collieApp: { register: (fn) => modules.push(fn) },
    matchMedia: () => ({ matches: false }),
    document: {
      body: makeEl("body"),
      createElement: () => makeEl(),
      querySelector: (sel) => sel.includes("e1") ? e1 : sel.includes("e2") ? e2 : null,
      addEventListener(type, fn, capture = false) {
        const k = `${type}:${!!capture}`;
        if (!docListeners.has(k)) docListeners.set(k, []);
        docListeners.get(k).push(fn);
      },
    },
    setTimeout: () => 0, clearTimeout() {}, requestAnimationFrame: (fn) => { fn(); return 1; }, cancelAnimationFrame() {},
    performance: { now: () => 1000 }, AbortSignal,
  };
  win.window = win;

  vm.runInNewContext(readWeb("app-navigation-scroll.js"), win);
  vm.runInNewContext(readWeb("app-main-chat-pagination.js"), win);
  vm.runInNewContext(readWeb("app-topics.js"), win);
  const gens = modules.map((fn) => fn(shared));
  for (const g of gens) Object.defineProperties(shared, Object.getOwnPropertyDescriptors(g.next().value || {}));
  for (const g of gens) g.next();

  shared.paintTopics();
  await shared.jumpToEntry("e1");
  assert.equal(shared.jumpPinned, true);
  assert.equal(shared.jumpPinId, "e1");

  // Click topic chip -> setFilter("话题乙") increments readPlacement, releasing jumpPin and scrolling bottom.
  const chip = {
    dataset: { ptxFilter: "话题乙" },
    closest: (sel) => sel === "#ptx-bar" ? {} : sel === "[data-ptx-filter]" ? chip : null,
  };
  for (const fn of docListeners.get("click:false") || []) fn({ target: chip });
  assert.equal(shared.jumpPinned, false);
  assert.equal(sc.scrollTop, sc.scrollHeight);

  // Click "全部" -> jumpPin stays released, scroller at bottom.
  const allChip = {
    dataset: { ptxFilter: "" },
    closest: (sel) => sel === "#ptx-bar" ? {} : sel === "[data-ptx-filter]" ? allChip : null,
  };
  for (const fn of docListeners.get("click:false") || []) fn({ target: allChip });
  assert.equal(shared.jumpPinned, false);
  assert.equal(sc.scrollTop, sc.scrollHeight);

  // scrollKeeper must ignore a hidden (.pt-hide) jumpPinId and anchor the first visible row instead.
  let keepScrollTop = 200;
  let shifted = false;
  const kScroller = {
    clientHeight: 300, scrollHeight: 900,
    get scrollTop() { return keepScrollTop; },
    set scrollTop(v) { keepScrollTop = v; },
    getBoundingClientRect: () => ({ top: 68 }),
  };
  const hiddenPin = {
    dataset: { id: "e1" }, isConnected: true, classList: makeClassList(),
    getBoundingClientRect: () => ({ top: 0, bottom: 0 }),
  };
  hiddenPin.classList.add("pt-hide");
  const visibleRow = {
    dataset: { id: "e2" }, isConnected: true, classList: makeClassList(),
    getBoundingClientRect: () => ({ top: shifted ? 140 : 100, bottom: shifted ? 200 : 160 }),
  };
  const scrollKeeper = vm.runInNewContext(`
    const entryOf = (el) => el.dataset.id || "";
    ${readWeb("app-topics.js").slice(
      readWeb("app-topics.js").indexOf("  function scrollKeeper("),
      readWeb("app-topics.js").indexOf("  const washObserved ="),
    )}
    scrollKeeper;
  `, { shared: { AT_BOTTOM_PX: 36, jumpPinned: true, jumpPinId: "e1", entryScrolling: false, markProgrammaticScroll() {} } });
  const keep = scrollKeeper(kScroller, [hiddenPin, visibleRow]);
  shifted = true;
  keep();
  assert.equal(keepScrollTop, 240);
});

test("P1-2: SSE disconnect and auto-reconnect clear stale jumpPin while cold-boot open preserves deep link", async () => {
  const streams = [];
  const timers = [];
  class FakeEventSource {
    static CLOSED = 2;
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.listeners = new Map();
      streams.push(this);
    }
    addEventListener(type, fn) { this.listeners.set(type, fn); }
    close() { this.readyState = FakeEventSource.CLOSED; }
  }

  const connEl = { className: "" };
  const targetEl = {
    dataset: { id: "e125" },
    classList: { add() {}, remove() {} },
    getBoundingClientRect: () => ({ top: 300, bottom: 380, height: 80 }),
  };
  const sc = {
    scrollTop: 3000, scrollHeight: 3600, clientHeight: 600,
    getBoundingClientRect: () => ({ top: 68, bottom: 668, height: 600 }),
  };
  const box = { parentElement: sc, querySelector: () => targetEl, querySelectorAll: () => [targetEl] };
  const renderCalls = [];

  const dummy = { addEventListener() {}, textContent: "" };
  const shared = {
    $: (s) => s === "#conn" ? connEl : s === "#super-thread" ? box : dummy,
    navCur: 0, AT_BOTTOM_PX: 36, jumpSeq: 0, flashEntry: { id: "", until: 0 },
    activeCollieRestore: null, pendingOpen: false, quietChatReveal: "",
    runs: { folded: new Set(), member: new Map() }, runOpen: null, pendingSays: [],
    missingSince: new Map(), nextDraftPrune: 0, localShareStateReady: true,
    lifecycleChanged() {}, applyWorkbench() {}, notifyPending() {}, renderSide() {},
    renderTaskPanel() {}, renderPendingBar() {}, renderResourceAlerts() {},
    captureViewScroll() {}, updateSuperJump() {}, replayClass() {},
    saveSuperRead() {}, openSuperRead() {}, superAtBottom: () => true,
    normSup: (d) => ({ entries: [], workers: [], pending: [], pinned: [], router: { status: "idle" }, ...d }),
    renderSuper: (opts) => renderCalls.push(opts),
    scrollToAsync: async (el, top) => { el.scrollTop = top; },
    api: async () => ({}),
    toast: (m) => assert.fail(m),
  };

  const modules = [];
  const win = {
    CSS: { escape: String },
    EventSource: FakeEventSource,
    collieChatUnread: vm.runInNewContext(readWeb("chat-unread.js") + "; window.collieChatUnread;", { window: {} }),
    collieApp: { register: (fn) => modules.push(fn) },
    matchMedia: () => ({ matches: false }),
    document: {
      hidden: false,
      querySelector: (sel) => sel.includes("e125") ? targetEl : null,
      addEventListener() {},
    },
    setTimeout: (fn) => { timers.push(fn); return timers.length; },
    clearTimeout() {},
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame() {},
    performance: { now: () => 1000 },
  };
  win.window = win;

  vm.runInNewContext(readWeb("app-auth-state.js"), win);
  vm.runInNewContext(readWeb("app-navigation-scroll.js"), win);
  vm.runInNewContext(readWeb("app-main-chat-pagination.js"), win);
  const gens = modules.map((fn) => fn(shared));
  for (const g of gens) Object.defineProperties(shared, Object.getOwnPropertyDescriptors(g.next().value || {}));
  for (const g of gens) g.next();

  shared.view = "collie";
  shared.superRead.receive({ id: "e125", latest: "e125", unread: 0, first_unread: "" });
  shared.connect();
  assert.equal(streams.length, 1);

  // Cold-boot deep-link jump before initial onopen must survive initial onopen.
  await shared.jumpToEntry("e125");
  assert.equal(shared.jumpPinned, true);
  streams[0].onopen();
  assert.equal(connEl.className, "conn on");
  assert.equal(shared.jumpPinned, true);

  // Case A: same-EventSource disconnect + auto-reconnect clears jumpPin and restores bottom follow.
  await streams[0].onerror();
  assert.equal(connEl.className, "conn off");
  assert.equal(shared.jumpPinned, false);

  // Even if pinned again while disconnected, auto-reconnect onopen clears stale jumpPin.
  await shared.jumpToEntry("e125");
  assert.equal(shared.jumpPinned, true);
  streams[0].onopen();
  assert.equal(connEl.className, "conn on");
  assert.equal(shared.jumpPinned, false);

  // Next super frame on reconnected stream resumes normal follow (scrollBottom: true, unread: 0).
  renderCalls.length = 0;
  streams[0].listeners.get("super")({
    data: JSON.stringify({
      entries: [{ id: "e125" }, { id: "e126" }],
      read: { id: "e125", latest: "e126", unread: 1, first_unread: "e126" },
    }),
  });
  assert.equal(renderCalls.at(-1)?.scrollBottom, true);
  assert.equal(shared.superRead.unread, 0);

  // Case B: EventSource.CLOSED spawns a new connect() whose onopen also clears jumpPin.
  streams[0].readyState = FakeEventSource.CLOSED;
  timers.length = 0;
  await streams[0].onerror();
  assert.equal(timers.length, 1);
  timers[0]();
  assert.equal(streams.length, 2);
  await shared.jumpToEntry("e125");
  assert.equal(shared.jumpPinned, true);
  streams[1].onopen();
  assert.equal(shared.jumpPinned, false);
});

test("P1-3: late loadAround response after manual scroll neither hijacks scrollTop nor re-pins", async () => {
  let resolveEarlier;
  let scrollAsyncCalls = 0;
  let renderCalls = 0;
  let inDom = false;

  const sc = {
    scrollTop: 6563, scrollHeight: 7200, clientHeight: 637,
    getBoundingClientRect: () => ({ top: 68, bottom: 705, height: 637 }),
  };
  const targetEl = {
    dataset: { id: "e85" },
    classList: { add() {}, remove() {} },
    getBoundingClientRect: () => ({ top: 68 + 2500 - sc.scrollTop, bottom: 68 + 2620 - sc.scrollTop, height: 120 }),
  };
  const box = {
    parentElement: sc,
    querySelector: (sel) => inDom && sel.includes("e85") ? targetEl : null,
    querySelectorAll: () => inDom ? [targetEl] : [],
  };

  const shared = {
    $: (s) => s === "#super-thread" ? box : null,
    view: "collie", readPlacement: 1, jumpSeq: 0, navCur: 0, AT_BOTTOM_PX: 36,
    flashEntry: { id: "", until: 0 }, activeCollieRestore: null, readOpenPending: false, pendingOpen: false,
    quietChatReveal: "", runs: { folded: new Set(), member: new Map() }, runOpen: null, pendingSays: [],
    superRead: { read: null },
    sup: { entries: [{ id: "e100" }, { id: "e159" }], quiet_chat: false },
    renderPendingBar() {}, captureViewScroll() {}, updateSuperJump() {}, replayClass() {},
    toast: (m) => assert.fail(m),
    renderSuper() { renderCalls++; inDom = true; },
    scrollToAsync: async (el, top) => { scrollAsyncCalls++; el.scrollTop = top; },
    api: (url) => {
      assert.match(url, /\/api\/super\/earlier\?around=e85/);
      return new Promise((resolve) => { resolveEarlier = resolve; });
    },
  };

  const modules = [];
  const win = {
    CSS: { escape: String },
    collieChatUnread: vm.runInNewContext(readWeb("chat-unread.js") + "; window.collieChatUnread;", { window: {} }),
    collieApp: { register: (fn) => modules.push(fn) },
    matchMedia: () => ({ matches: false }),
    document: {
      querySelector: (sel) => inDom && sel.includes("e85") ? targetEl : null,
      addEventListener() {},
    },
    setTimeout: () => 0, clearTimeout() {}, requestAnimationFrame: (fn) => { fn(); return 1; }, cancelAnimationFrame() {},
    performance: { now: () => 1000 }, AbortController,
  };
  win.window = win;

  vm.runInNewContext(readWeb("app-navigation-scroll.js"), win);
  vm.runInNewContext(readWeb("app-main-chat-pagination.js"), win);
  const gens = modules.map((fn) => fn(shared));
  for (const g of gens) Object.defineProperties(shared, Object.getOwnPropertyDescriptors(g.next().value || {}));
  for (const g of gens) g.next();

  // 1) Start async historical jump while e85 is not in DOM.
  const pendingJump = shared.jumpToEntry("e85");
  // User manually scrolls up 300px before /api/super/earlier returns.
  sc.scrollTop = 6263;
  shared.readPlacement++;

  // Late response arrives -> must be discarded completely.
  resolveEarlier({ entries: [{ id: "e85" }], before: "e80", after: "e90", more: true, newer: true });
  await pendingJump;
  assert.equal(sc.scrollTop, 6263);
  assert.equal(shared.readingHistory, false);
  assert.equal(shared.jumpPinned, false);
  assert.equal(shared.jumpPinId, "");
  assert.equal(renderCalls, 0);
  assert.equal(scrollAsyncCalls, 0);

  // 2) Control: without intervening manual scroll, the async historical jump completes and pins e85.
  const okJump = shared.jumpToEntry("e85");
  resolveEarlier({ entries: [{ id: "e85" }], before: "e80", after: "e90", more: true, newer: true });
  await okJump;
  assert.equal(shared.readingHistory, true);
  assert.equal(shared.jumpPinned, true);
  assert.equal(shared.jumpPinId, "e85");
  assert.equal(renderCalls, 1);
  assert.equal(scrollAsyncCalls, 1);
});

test("r2 P1: cold-boot historical deep link survives first SSE 503 replacement open, then subsequent reconnect clears jumpPin", async () => {
  const streams = [];
  const timers = [];
  let resolveEarlier;
  let inDom = false;
  class FakeEventSource {
    static CLOSED = 2;
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.listeners = new Map();
      streams.push(this);
    }
    addEventListener(type, fn) { this.listeners.set(type, fn); }
    close() { this.readyState = FakeEventSource.CLOSED; }
  }

  const connEl = { className: "" };
  const sc = {
    scrollTop: 6522, scrollHeight: 7200, clientHeight: 678,
    getBoundingClientRect: () => ({ top: 68, bottom: 746, height: 678 }),
  };
  const targetEl = {
    dataset: { id: "e85" },
    classList: { add() {}, remove() {} },
    getBoundingClientRect: () => ({ top: 68 + 1870 - sc.scrollTop, bottom: 68 + 1990 - sc.scrollTop, height: 120 }),
  };
  const box = {
    parentElement: sc,
    querySelector: (sel) => inDom && sel.includes("e85") ? targetEl : null,
    querySelectorAll: () => inDom ? [targetEl] : [],
  };
  const dummy = { addEventListener() {}, textContent: "" };

  const shared = {
    $: (s) => s === "#conn" ? connEl : s === "#super-thread" ? box : dummy,
    navCur: 0, AT_BOTTOM_PX: 36, jumpSeq: 0, flashEntry: { id: "", until: 0 },
    activeCollieRestore: null, pendingOpen: false, quietChatReveal: "",
    runs: { folded: new Set(), member: new Map() }, runOpen: null, pendingSays: [],
    missingSince: new Map(), nextDraftPrune: 0, localShareStateReady: true,
    lifecycleChanged() {}, applyWorkbench() {}, notifyPending() {}, renderSide() {},
    renderTaskPanel() {}, renderPendingBar() {}, renderResourceAlerts() {},
    captureViewScroll() {}, updateSuperJump() {}, replayClass() {},
    saveSuperRead() {}, openSuperRead() {}, superAtBottom: () => true,
    normSup: (d) => ({ entries: [], workers: [], pending: [], pinned: [], router: { status: "idle" }, ...d }),
    renderSuper() { inDom = true; },
    scrollToAsync: async (el, top) => { el.scrollTop = top; },
    api: (url) => {
      if (url.includes("/api/super/earlier")) {
        return new Promise((resolve) => { resolveEarlier = resolve; });
      }
      return Promise.resolve({});
    },
    toast: (m) => assert.fail(m),
  };

  const modules = [];
  const win = {
    CSS: { escape: String },
    EventSource: FakeEventSource,
    collieChatUnread: vm.runInNewContext(readWeb("chat-unread.js") + "; window.collieChatUnread;", { window: {} }),
    collieApp: { register: (fn) => modules.push(fn) },
    matchMedia: () => ({ matches: false }),
    document: {
      hidden: false,
      querySelector: (sel) => inDom && sel.includes("e85") ? targetEl : null,
      addEventListener() {},
    },
    setTimeout: (fn) => { timers.push(fn); return timers.length; },
    clearTimeout() {},
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame() {},
    performance: { now: () => 1000 },
    AbortController,
  };
  win.window = win;

  vm.runInNewContext(readWeb("app-auth-state.js"), win);
  vm.runInNewContext(readWeb("app-navigation-scroll.js"), win);
  vm.runInNewContext(readWeb("app-main-chat-pagination.js"), win);
  const gens = modules.map((fn) => fn(shared));
  for (const g of gens) Object.defineProperties(shared, Object.getOwnPropertyDescriptors(g.next().value || {}));
  for (const g of gens) g.next();

  shared.view = "collie";
  shared.sup = { entries: [{ id: "e100" }, { id: "e159" }], quiet_chat: false };
  shared.connect();
  assert.equal(streams.length, 1);

  // 1) Initial SSE #1 fails with 503 -> enters CLOSED before ever opening.
  streams[0].readyState = FakeEventSource.CLOSED;
  await streams[0].onerror();
  assert.equal(connEl.className, "conn off");
  assert.equal(timers.length, 1);

  // 2) Cold-boot historical deep link e85 starts while history request is delayed.
  const deepJump = shared.jumpToEntry("e85");
  const placementBeforeOpen = shared.readPlacement;

  // 3) Replacement SSE #2 is created and opens for the FIRST time -> must NOT bump readPlacement!
  timers[0]();
  assert.equal(streams.length, 2);
  streams[1].onopen();
  assert.equal(connEl.className, "conn on");
  assert.equal(shared.readPlacement, placementBeforeOpen);

  // 4) Delayed history response arrives -> deep link lands on e85 and pins it!
  resolveEarlier({ entries: [{ id: "e85" }], before: "e80", after: "e90", more: true, newer: true });
  await deepJump;
  assert.equal(shared.readingHistory, true);
  assert.equal(shared.jumpPinned, true);
  assert.equal(shared.jumpPinId, "e85");

  // 5) After a real connection has opened, a subsequent disconnect DOES clear jumpPin.
  await streams[1].onerror();
  assert.equal(shared.jumpPinned, false);
});
