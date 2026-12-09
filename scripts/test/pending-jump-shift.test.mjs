// Regression tests for pending-jump viewport stability (jumpPin, liveAnchor
// during highlight, topic scrollKeeper, bottom-near pause, pinObs top-shift
// compensation, and automatic release on manual scroll / jump / send).
// node --test scripts/test/pending-jump-shift.test.mjs
import { readAppSource } from "./app-source.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readAppSource();
const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

function section(first, last) {
  const start = app.indexOf(first);
  const end = app.indexOf(last, start + first.length);
  assert.ok(start >= 0 && end > start, `missing section: ${first} .. ${last}`);
  return app.slice(start, end);
}

function makeJumpEnv({ scTop = 68, clientHeight = 600, totalHeight = 3600, targetDocTop = 1800, targetHeight = 120, initialScrollTop = 3000 } = {}) {
  let _scrollTop = initialScrollTop;
  let _scTop = scTop;
  let _scrollHeight = totalHeight;
  let _clientHeight = clientHeight;
  let _targetDocTop = targetDocTop;
  let progMarks = 0;
  let pendingScrollResolve = null;

  const sc = {
    get scrollHeight() { return _scrollHeight; },
    set scrollHeight(v) { _scrollHeight = v; },
    get clientHeight() { return _clientHeight; },
    set clientHeight(v) {
      _clientHeight = v;
      _scrollTop = Math.min(_scrollTop, Math.max(0, _scrollHeight - _clientHeight));
    },
    get scrollTop() { return _scrollTop; },
    set scrollTop(v) {
      _scrollTop = Math.max(0, Math.min(Math.max(0, _scrollHeight - _clientHeight), v));
    },
    getBoundingClientRect: () => ({ top: _scTop, bottom: _scTop + _clientHeight, height: _clientHeight }),
  };

  const targetEl = {
    dataset: { id: "e125" },
    classList: {
      classes: new Set(),
      add(c) { this.classes.add(c); },
      remove(c) { this.classes.delete(c); },
      contains(c) { return this.classes.has(c); },
    },
    getBoundingClientRect: () => ({
      top: _scTop + _targetDocTop - _scrollTop,
      bottom: _scTop + _targetDocTop - _scrollTop + targetHeight,
      height: targetHeight,
    }),
  };

  const topEl = {
    dataset: { id: "e120" },
    getBoundingClientRect: () => ({
      top: _scTop + 20,
      bottom: _scTop + 100,
      height: 80,
    }),
  };

  const box = {
    parentElement: sc,
    querySelector: (sel) => sel.includes("e125") ? targetEl : null,
    querySelectorAll: () => [topEl, targetEl],
  };

  const shared = {
    $: (s) => s === "#super-thread" ? box : null,
    view: "collie",
    readPlacement: 0,
    jumpSeq: 0,
    navCur: 0,
    AT_BOTTOM_PX: 36,
    flashEntry: { id: "", until: 0 },
    activeCollieRestore: null,
    readOpenPending: false,
    pendingOpen: false,
    quietChatReveal: "",
    superScrollRAF: 0,
    superRead: { unread: 0, waterline: () => ({ firstUnread: "", unread: 0 }) },
    chatEntries: () => [],
    drawn: { allEntries: [] },
    collieAnchorGuard: { arm() {}, disarm() {} },
    sup: { entries: [{ id: "e125" }], quiet_chat: false },
    runs: { folded: new Set(), member: new Map() },
    runOpen: null,
    pendingSays: [],
    scrollByRoute: new Map(),
    pinnedLocal: new Map(),
    renderPendingBar() {},
    renderSuper() {},
    markProgrammaticScroll() { progMarks++; },
    captureViewScroll() {},
    updateSuperJump() {},
    replayClass() {},
    toast(msg) { assert.fail(msg); },
    scrollToAsync(_sc, top) {
      return new Promise((resolve) => {
        pendingScrollResolve = (actualTop = top) => {
          sc.scrollTop = actualTop;
          resolve();
        };
      });
    },
  };

  const modules = [];
  const win = {
    CSS: { escape: String },
    matchMedia: () => ({ matches: false }),
    document: { querySelector: (sel) => sel.includes("e125") ? targetEl : null, addEventListener() {} },
    setTimeout: () => 0,
    clearTimeout() {},
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame() {},
    performance: { now: () => 1000 },
    collieApp: { register: (fn) => modules.push(fn) },
    tailCollieId: () => "",
  };
  win.window = win;

  vm.runInNewContext(readWeb("app-navigation-scroll.js"), win);
  vm.runInNewContext(readWeb("app-main-chat-pagination.js"), win);
  const gens = modules.map((fn) => fn(shared));
  for (const g of gens) Object.defineProperties(shared, Object.getOwnPropertyDescriptors(g.next().value || {}));
  for (const g of gens) g.next();

  // Bind the real renderSuperMain anchor/scroll slice into the same shared state.
  const runRenderScrollSlice = vm.runInNewContext(`
    (function runRenderScrollSlice(shared, opts, mutateDOM) {
      const scroller = shared.$("#super-thread").parentElement;
      const forceBottom = !!opts?.scrollBottom;
      const holdRestore = null;
      const emptyChat = false;
      const requestAnimationFrame = undefined;
      const cancelAnimationFrame = undefined;
      ${readWeb("app-main-chat-render.js").slice(
        readWeb("app-main-chat-render.js").indexOf("    const distBefore = scroller.scrollHeight"),
        readWeb("app-main-chat-render.js").indexOf("    const wasWorking ="),
      )}
      if (mutateDOM) mutateDOM();
      ${readWeb("app-main-chat-render.js").slice(
        readWeb("app-main-chat-render.js").indexOf("    if (!emptyChat && ((atBottom && !jumping) || forceBottom))"),
        readWeb("app-main-chat-render.js").indexOf("    (0, shared.updateSuperJump)();\n  }"),
      )}
      return { atBottom, jumping, liveAnchor };
    })
  `, { Date, Math, tailCollieId: () => "" });

  return {
    shared, sc, targetEl, box,
    get scTop() { return _scTop; },
    set scTop(v) { _scTop = v; },
    get targetDocTop() { return _targetDocTop; },
    set targetDocTop(v) { _targetDocTop = v; },
    get progMarks() { return progMarks; },
    finishScroll: (actualTop) => pendingScrollResolve?.(actualTop),
    runRenderScrollSlice: (opts, mutateDOM) => runRenderScrollSlice(shared, opts, mutateDOM),
  };
}

test("highlight-period SSE + topics redraw keeps target at 0px shift, and mid-scroll SSE re-centers on settle", async () => {
  const env = makeJumpEnv({ targetDocTop: 1800, totalHeight: 3600, initialScrollTop: 3000 });
  const jumpPromise = env.shared.jumpToEntry("e125");
  assert.equal(env.shared.entryScrolling, true);
  assert.equal(env.shared.jumpPinned, true);
  assert.equal(env.shared.jumpPinId, "e125");

  // Mid smooth-scroll SSE must NOT capture/apply liveAnchor or touch scrollTop.
  const midScrollTop = env.sc.scrollTop;
  const mid = env.runRenderScrollSlice({}, () => { env.targetDocTop -= 191; });
  assert.equal(mid.atBottom, false);
  assert.equal(mid.liveAnchor, null);
  assert.equal(env.sc.scrollTop, midScrollTop);
  env.targetDocTop += 191;

  // Simulate smooth scroll interrupted 220px off target -> jumpToEntry re-centers on settle.
  const want = env.shared.centerTop(env.sc, env.targetEl);
  env.finishScroll(want + 220);
  await jumpPromise;
  assert.equal(env.shared.entryScrolling, false);
  assert.equal(env.shared.jumpPinned, true);
  assert.equal(env.sc.scrollTop, want);

  // Now inside 1.55s highlight window (jumping === true): SSE strips 191px of .pt-seg above target.
  const vpBefore = env.targetEl.getBoundingClientRect().top;
  const res = env.runRenderScrollSlice({}, () => {
    env.targetDocTop -= 191;
    env.sc.scrollHeight -= 191;
  });
  assert.equal(res.jumping, true);
  assert.equal(res.liveAnchor?.anchorId, "e125");
  assert.equal(env.targetEl.getBoundingClientRect().top, vpBefore);
});

test("topics scrollKeeper pins jumpPinId and skips scrollTop writes during entryScrolling", () => {
  const pureCtx = { window: {}, TextEncoder, AbortController, AbortSignal, URLSearchParams };
  for (const file of ["icons.js", "topics.js"]) vm.runInNewContext(readWeb(file), pureCtx);

  let scrollTop = 500;
  let segInserted = false;
  const scroller = {
    clientHeight: 400,
    get scrollHeight() { return segInserted ? 976 : 900; },
    get scrollTop() { return scrollTop; },
    set scrollTop(v) { scrollTop = v; },
    getBoundingClientRect: () => ({ top: 68, bottom: 468, height: 400 }),
  };
  const makeRow = (id, baseDocTop, shiftsWhenSeg) => ({
    dataset: { id },
    isConnected: true,
    getBoundingClientRect: () => ({
      top: 68 + baseDocTop + (segInserted ? shiftsWhenSeg : 0) - scrollTop,
      bottom: 68 + baseDocTop + (segInserted ? shiftsWhenSeg : 0) + 60 - scrollTop,
    }),
  });
  // Top visible row e1 shifts +38 (badge above it); target e3 shifts +76 (another badge between e1 and e3).
  const e1 = makeRow("e1", 520, 38);
  const e3 = makeRow("e3", 680, 76);

  const shared = {
    AT_BOTTOM_PX: 36,
    jumpPinned: true,
    jumpPinId: "e3",
    entryScrolling: false,
    markProgrammaticScroll() {},
  };
  const scrollKeeper = vm.runInNewContext(`
    const entryOf = (el) => el.dataset.id || "";
    ${readWeb("app-topics.js").slice(
      readWeb("app-topics.js").indexOf("  function scrollKeeper("),
      readWeb("app-topics.js").indexOf("  const washObserved ="),
    )}
    scrollKeeper;
  `, { shared });

  // While entryScrolling is true, keep() must not touch scrollTop.
  shared.entryScrolling = true;
  const keepDuringScroll = scrollKeeper(scroller, [e1, e3]);
  segInserted = true;
  keepDuringScroll();
  assert.equal(scrollTop, 500);

  // After landing (entryScrolling=false, jumpPinned=true even near bottom), scrollKeeper anchors e3 (not e1).
  segInserted = false;
  shared.entryScrolling = false;
  const e3Before = e3.getBoundingClientRect().top;
  const keep = scrollKeeper(scroller, [e1, e3]);
  segInserted = true;
  keep();
  assert.equal(scrollTop, 576);
  assert.equal(e3.getBoundingClientRect().top, e3Before);
});

test("bottom-near target stays pinned after highlight expires on working/new-message, and normSup preserves spilled entries", async () => {
  // Target is near the very bottom (distBefore === 0 <= 36px).
  const env = makeJumpEnv({ targetDocTop: 3420, totalHeight: 3600, initialScrollTop: 3000 });
  const p = env.shared.jumpToEntry("e125");
  env.finishScroll(3000);
  await p;
  // Expire highlight window so jumping === false.
  env.shared.flashEntry = { id: "e125", until: 0 };

  const vpBefore = env.targetEl.getBoundingClientRect().top;
  // 1) #super-working appears (+40px at bottom) -> must NOT snap to bottom.
  const r1 = env.runRenderScrollSlice({}, () => { env.sc.scrollHeight = 3640; });
  assert.equal(r1.jumping, false);
  assert.equal(r1.atBottom, false);
  assert.equal(env.sc.scrollTop, 3000);
  assert.equal(env.targetEl.getBoundingClientRect().top, vpBefore);

  // 2) New message arrives (+120px at bottom) -> must NOT snap to bottom.
  const r2 = env.runRenderScrollSlice({}, () => { env.sc.scrollHeight = 3760; });
  assert.equal(r2.atBottom, false);
  assert.equal(env.sc.scrollTop, 3000);
  assert.equal(env.targetEl.getBoundingClientRect().top, vpBefore);

  // 3) SSE follow check in app-auth-state.js respects !jumpPinned.
  const followCheck = section("      const follow = view ===", "      sup =");
  const followPinned = vm.runInNewContext(`(() => { ${followCheck} return follow; })()`, {
    view: "collie", jumpPinned: true, superAtBottom: () => true,
  });
  const followUnpinned = vm.runInNewContext(`(() => { ${followCheck} return follow; })()`, {
    view: "collie", jumpPinned: false, superAtBottom: () => true,
  });
  assert.equal(followPinned, false);
  assert.equal(followUnpinned, true);

  // 4) normSup keeps spilled entries when jumpPinned even if dist <= AT_BOTTOM_PX.
  const normCode = section("  function normSup(", "  const isWorker");
  const normCtx = {
    AT_BOTTOM_PX: 36, view: "collie", jumpPinned: true,
    older: [], olderBusy: false, olderFailedBefore: "",
    sup: { entries: [{ id: "e1" }, { id: "e2" }] },
    $: () => ({ parentElement: { clientHeight: 600, scrollHeight: 1000, scrollTop: 400 } }),
    scrollByRoute: new Map(), pinnedLocal: new Map(),
  };
  vm.runInNewContext(`${normCode} normSup({ entries: [{ id: "e2" }, { id: "e3" }] });`, normCtx);
  assert.deepEqual(Array.from(normCtx.older, (e) => e.id), ["e1"]);
});

test("crew-strip and header top shifts keep target at 0px in both mid-thread and bottom-clamped states", async () => {
  // Bottom-clamped jumpPinned target: crew appears (+51) then disappears (-51).
  const env = makeJumpEnv({ scTop: 68, clientHeight: 600, targetDocTop: 3300, totalHeight: 3600, initialScrollTop: 3000 });
  const p = env.shared.jumpToEntry("e125");
  env.finishScroll(3000);
  await p;
  const vp0 = env.targetEl.getBoundingClientRect().top;

  // Crew appears: scTop 68 -> 119 (+51), clientHeight 600 -> 549 (-51).
  env.runRenderScrollSlice({}, () => {
    env.scTop = 119;
    env.sc.clientHeight = 549;
  });
  assert.equal(env.targetEl.getBoundingClientRect().top, vp0);
  assert.equal(env.sc._pinTop, 119);
  assert.equal(env.sc.scrollTop, 3051);

  // Crew disappears: scTop 119 -> 68 (-51), clientHeight 549 -> 600 (+51, clamps scrollTop 3051 -> 3000).
  env.runRenderScrollSlice({}, () => {
    env.scTop = 68;
    env.sc.clientHeight = 600;
  });
  assert.equal(env.targetEl.getBoundingClientRect().top, vp0);
  assert.equal(env.sc._pinTop, 68);
  assert.equal(env.sc.scrollTop, 3000);
});

test("pinObs compensates dTop when jumpPinned or scrolled up, and preserves bottom-pin for normal chat", () => {
  let obsCb;
  let progMarks = 0;
  class FakeRO {
    constructor(cb) { obsCb = cb; }
    observe() {}
  }
  const col = {
    _atBottom: true, scrollHeight: 2000, clientHeight: 600, scrollTop: 1400, _top: 68,
    matches: (s) => s === "#v-collie > .viewer",
    addEventListener() {},
    getBoundingClientRect() { return { top: this._top }; },
  };
  const shared = {
    AT_BOTTOM_PX: 36, jumpPinned: true, entryScrolling: false,
    chatSelectionActive: () => false,
    markProgrammaticScroll() { progMarks++; },
    $$: () => [col],
  };
  const setup = `const selectingIn = () => false;\n` + readWeb("app.js").slice(
    readWeb("app.js").indexOf("  const pinObs ="),
    readWeb("app.js").indexOf("  const toastObs ="),
  );
  vm.runInNewContext(setup, { shared, ResizeObserver: FakeRO });

  // Initial observation establishes baseline height & top.
  obsCb([{ target: col, contentRect: { height: 600 } }]);
  assert.equal(col._pinH, 600);
  assert.equal(col._pinTop, 68);

  // 1) jumpPinned at bottom + top shifts +51 (crew-strip appears): must compensate +51, not snap to scrollHeight.
  col._top = 119;
  col.clientHeight = 549;
  obsCb([{ target: col, contentRect: { height: 549 } }]);
  assert.equal(col.scrollTop, 1451);
  assert.equal(progMarks, 1);

  // 2) entryScrolling skips dTop compensation.
  shared.entryScrolling = true;
  col._top = 139;
  obsCb([{ target: col, contentRect: { height: 529 } }]);
  assert.equal(col.scrollTop, 1451);
  assert.equal(progMarks, 1);
  shared.entryScrolling = false;

  // 3) Normal chat (jumpPinned=false, _atBottom=true): shrink pins to bottom, grow does NOT pull off bottom.
  shared.jumpPinned = false;
  col.scrollTop = 1471;
  col._atBottom = true;
  col._top = 119;
  col.clientHeight = 549;
  obsCb([{ target: col, contentRect: { height: 549 } }]);
  assert.equal(col.scrollTop, 1471); // grow (529 -> 549) at bottom does not subtract dTop
  col._top = 169;
  col.clientHeight = 499;
  obsCb([{ target: col, contentRect: { height: 499 } }]);
  assert.equal(col.scrollTop, 2000); // shrink at bottom snaps to scrollHeight

  // 4) CSS .d-meta keeps single-line min-height using design tokens so hiding #router-status never collapses .d-head.
  const layoutCss = readWeb("app-layout.css");
  assert.match(layoutCss, /\.d-meta\s*\{[^}]*min-height:\s*calc\(var\(--fs-small\)\s*\*\s*var\(--lh-ui\)\)/);
});

test("manual scroll, super-jump, and sendSuper automatically release jumpPin", async () => {
  const env = makeJumpEnv({ targetDocTop: 3420, totalHeight: 3600, initialScrollTop: 3000 });
  const jumpAndPin = async () => {
    const p = env.shared.jumpToEntry("e125");
    env.finishScroll(3000);
    await p;
    assert.equal(env.shared.jumpPinned, true);
  };

  // 1) Real manualScroll (wheel) & #super-jump click listeners from app-main-chat-render.js increment readPlacement -> release jumpPin.
  const scListeners = new Map(), jumpListeners = [];
  const scStub = Object.assign(env.sc, {
    addEventListener(type, fn) { scListeners.set(type, fn); },
  });
  const jumpBtn = { addEventListener(type, fn) { if (type === "click") jumpListeners.push(fn); } };
  const bindListeners = vm.runInNewContext(`
    (function (shared) {
      const addEventListener = () => {};
      const matchMedia = () => ({ matches: true });
      const cancelAnimationFrame = () => {};
      const performance = { now: () => 2000 };
      ${readWeb("app-main-chat-render.js").slice(
        readWeb("app-main-chat-render.js").indexOf("  {\n    const sc ="),
        readWeb("app-main-chat-render.js").lastIndexOf("  // Models and thinking efforts"),
      )}
    })
  `, {});
  Object.assign(env.shared, {
    $: (s) => s === "#super-thread" ? env.box : s === "#super-jump" ? jumpBtn : null,
    chatSelectionActive: () => false,
    superJumping: null,
    superJumpBackTop: () => null,
    superJumpStage: () => "bottom",
    superJumpPointsUp: () => false,
    superAtBottom: () => true,
    rememberSuperJumpBack: () => {},
    markSuperRead: () => {},
  });
  bindListeners(env.shared);

  await jumpAndPin();
  scListeners.get("wheel")();
  assert.equal(env.shared.jumpPinned, false);
  env.shared.flashEntry = { id: "", until: 0 };
  const afterManual = env.runRenderScrollSlice({}, () => { env.sc.scrollHeight = 3680; });
  assert.equal(afterManual.atBottom, true);
  assert.equal(env.sc.scrollTop, 3080);

  await jumpAndPin();
  const jumpClick = jumpListeners[0]();
  env.finishScroll(env.sc.scrollHeight);
  await jumpClick;
  assert.equal(env.shared.jumpPinned, false);

  // 2) sendSuper increments readPlacement -> releases jumpPin.
  await jumpAndPin();
  const sendCtx = {
    view: "collie", viewScroller: () => env.sc, superAtBottom: () => true,
    rememberSuperJumpBack() {}, jumpSeq: 1, readPlacement: env.shared.readPlacement,
    flashEntry: { id: "e125", until: Date.now() + 1500 },
    pendingSays: [], activeCollieRestore: null, targetNow: () => ({}), target: null, modelNow: () => ({}),
    renderSide() {}, renderSuper() {}, markSuperRead() {},
    collieAnchorGuard: { arm() {}, disarm() {} },
    superRead: { skippedUnread: null, waterline: () => ({ firstUnread: "", unread: 0 }) },
    chatEntries: () => [],
    api: async () => ({ entry: "e126" }), crypto: globalThis.crypto, AbortSignal,
  };
  const sendSuper = vm.runInNewContext(`
    ${section("  async function submitSuperSay(", "  let optWrite =")}
    sendSuper;
  `, sendCtx);
  await sendSuper("收到", null);
  env.shared.readPlacement = sendCtx.readPlacement;
  assert.equal(env.shared.jumpPinned, false);
  assert.equal(env.shared.jumpPinId, "");
});
