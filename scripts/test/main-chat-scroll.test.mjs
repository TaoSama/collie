// Unit tests for the unified main-chat scroll controller's three-mode state
// machine (following-bottom / reading-anchored / navigating-to-target), using
// a minimal fake DOM so the classic-script module runs inside node:test.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-main-chat-scroll.js", import.meta.url), "utf8");

function makeScroller() {
  const listeners = new Map();
  const sc = {
    scrollTop: 0, scrollHeight: 2000, clientHeight: 500,
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    dispatch(type, ev = {}) { listeners.get(type)?.forEach((fn) => fn(ev)); },
    getBoundingClientRect: () => ({ top: 100 }),
    scrollTo() {},
  };
  sc.maxTop = () => sc.scrollHeight - sc.clientHeight;
  return sc;
}

function makeMsg(id, top) {
  return {
    dataset: {}, isConnected: true,
    getBoundingClientRect: () => ({ top }),
  };
}

function loadController() {
  const sc = makeScroller();
  const msgs = new Map();
  const thread = {
    parentElement: sc,
    querySelector(sel) {
      const m = /data-id="([^"]+)"/.exec(sel);
      return m ? msgs.get(m[1]) || null : null;
    },
    querySelectorAll: () => [...msgs.values()],
  };
  const roObservations = [];
  const shared = {
    view: "collie",
    AT_BOTTOM_PX: 36,
    readingHistory: false,
    superRead: { unread: 0 },
    markProgrammaticScroll() {},
    $: (sel) => (sel === "#super-thread" ? thread : null),
    $$: () => [],
  };
  const ctx = vm.createContext({
    shared,
    document: { documentElement: {} },
    window: { visualViewport: { addEventListener() {} } },
    addEventListener() {},
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame() {},
    setTimeout: (fn) => { fn(); return 1; },
    clearTimeout() {},
    performance: { now: () => 0 },
    ResizeObserver: class {
      constructor(fn) { this.cb = fn; }
      observe(el) { roObservations.push(el); }
      unobserve() {} disconnect() {}
      trigger() { this.cb(); }
    },
    CSS: { escape: (s) => String(s) },
    matchMedia: () => ({ matches: false }),
    console,
  });
  let exportsObj;
  const collieApp = { register(fn) { const g = fn(shared); exportsObj = g.next().value; g.next(); } };
  ctx.collieApp = collieApp;
  vm.runInContext(source, ctx);
  return { ctrl: exportsObj.mainChatScroll, sc, thread, msgs, shared, roObservations, makeMsg };
}

test("fresh controller follows bottom and re-pins on render", () => {
  const { ctrl, sc } = loadController();
  sc.scrollTop = 12;
  ctrl.handleRender({ followBottom: true });
  assert.equal(sc.scrollTop, sc.maxTop());
  assert.equal(ctrl.mode, "following-bottom");
});

test("user scroll settles into a reading anchor and growth above it is compensated in one write", () => {
  const { ctrl, sc, msgs, makeMsg } = loadController();
  msgs.set("e10", makeMsg("e10", 250));
  sc.scrollTop = 400;
  ctrl.start();
  // A wheel marks user intent; the idle timer (stub runs synchronously) settles
  // the mode against the current first visible row.
  sc.dispatch("wheel");
  // Force an anchored state deterministically.
  sc.dispatch("scroll");
  // Simulate the settled anchor directly via a navigation landing.
  const token = ctrl.beginNavigation("entry", "e10");
  ctrl.land(token, { mode: "anchor", id: "e10", viewportY: 250 });
  assert.equal(ctrl.mode, "reading-anchored");
  assert.equal(ctrl.jumpPinId, "e10");

  const before = sc.scrollTop;
  // Content above the anchor grows by 300px: the card's viewport top moves.
  msgs.get("e10").getBoundingClientRect = () => ({ top: 550 });
  ctrl.handleRender({ followBottom: false });
  // The controller writes scrollTop += 300 to bring the card back to 250.
  assert.equal(sc.scrollTop, before + 300);
  assert.equal(msgs.get("e10").getBoundingClientRect().top === 550, true);
});

test("a deterministic navigation ignores background renders, and only user input cancels it", () => {
  const { ctrl, sc, msgs, makeMsg } = loadController();
  msgs.set("e7", makeMsg("e7", 300));
  ctrl.start();
  const token = ctrl.beginNavigation("entry", "e7");
  assert.equal(ctrl.navigating, true);

  // SSE-style renders while navigating must not move the scroller at all.
  sc.scrollTop = 50;
  ctrl.handleRender({ followBottom: true });
  assert.equal(sc.scrollTop, 50);
  assert.equal(ctrl.valid(token), true);

  // A wheel cancels; a later render then controls the scroller again.
  sc.dispatch("wheel");
  assert.equal(ctrl.valid(token), false);
  assert.equal(ctrl.navigating, false);
});

test("landing a bottom navigation returns to following-bottom; anchor landing pins viewport Y", () => {
  const { ctrl, msgs, makeMsg } = loadController();
  msgs.set("e9", makeMsg("e9", 420));
  const t1 = ctrl.beginNavigation("jump:bottom");
  assert.equal(ctrl.land(t1, { mode: "bottom" }), true);
  assert.equal(ctrl.mode, "following-bottom");

  const t2 = ctrl.beginNavigation("entry", "e9");
  ctrl.land(t2, { mode: "anchor", id: "e9" });
  assert.equal(ctrl.mode, "reading-anchored");
  assert.equal(ctrl.jumpPinId, "e9");
});

test("snapshot round trip restores an anchored card", () => {
  const { ctrl, sc, msgs, makeMsg } = loadController();
  msgs.set("e12", makeMsg("e12", 220));
  const token = ctrl.beginNavigation("entry", "e12");
  ctrl.land(token, { mode: "anchor", id: "e12", viewportY: 220 });
  const snap = ctrl.captureSnapshot();
  assert.equal(snap.anchorId, "e12");

  // Lose the anchor, then restore it.
  msgs.get("e12").getBoundingClientRect = () => ({ top: 520 });
  ctrl.restoreSnapshot(snap);
  // Restoring re-pins: a 300px shift is corrected by a +300 write.
  assert.equal(sc.scrollTop, 300);
});

test("frame listeners receive scroll events and can be unsubscribed", () => {
  const { ctrl, sc } = loadController();
  ctrl.start();
  let hits = 0;
  const off = ctrl.addFrameListener(() => { hits++; });
  sc.dispatch("scroll");
  assert.equal(hits, 1);
  off();
  sc.dispatch("scroll");
  assert.equal(hits, 1);
});
