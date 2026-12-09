// Reading position state machine: long-reply reveal, progressive read cursor,
// send-preserved unread with the unread-return stage, and async anchor guard.
// node --test scripts/test/chat-reading-position.test.mjs
import { readAppSource } from "./app-source.cjs";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const app = readAppSource();
const unreadSource = readFileSync(new URL("../../web/chat-unread.js", import.meta.url), "utf8");

function section(first, last) {
  const start = app.indexOf(first);
  const end = app.indexOf(last, start + first.length);
  assert.ok(start >= 0 && end > start, `missing section: ${first}`);
  return app.slice(start, end);
}
function baseCtx(values = {}) {
  return vm.createContext({ window: {}, crypto: globalThis.crypto, AbortSignal, ...values });
}
// VM objects carry a different realm prototype; compare by plain structure.
const plain = (v) => JSON.parse(JSON.stringify(v));
function runUnread(ctx, code) {
  vm.runInContext(unreadSource, ctx);
  return vm.runInContext(code, ctx);
}
const talk = (id, role = "collie") => ({ id, role, text: id });
const i18nStub = {
  t(key, vars = {}) {
    const zh = {
      "collie.jumpUnreadReturn": "回到未读（{n} 条）",
      "collie.jumpUnread": "跳到未读起点",
      "collie.jumpReturn": "返回上次阅读位置",
      "collie.jumpLatest": "跳到最新消息",
      "collie.jumpUnreadAria": "{label}，{n} 条未读",
    };
    return (zh[key] || key).replace(/\{(\w+)\}/g, (_, k) => vars[k] ?? "");
  },
};

test("waterline counts remaining unread from the local cursor and advances one row at a time", () => {
  const ctx = baseCtx();
  const r = runUnread(ctx, `
    const r = window.collieChatUnread.create();
    r.receive({ id: "e10", first_unread: "e11", latest: "e14", unread: 4 });
    r;
  `);
  const entries = [talk("e11", "user"), talk("e12"), talk("e13", "user"), talk("e14")];
  assert.deepEqual(plain(r.waterline(entries)), { firstUnread: "e11", unread: 4 });
  assert.equal(r.advanceTo("e12"), true);
  assert.deepEqual(plain(r.waterline(entries)), { firstUnread: "e13", unread: 2 });
  assert.equal(r.pending, "e12");
  // The cursor only moves forward, never past the latest entry.
  assert.equal(r.advanceTo("e11"), false);
  assert.equal(r.advanceTo("e99"), false);
  assert.equal(r.advanceTo("e14"), true);
  assert.equal(r.unread, 0);
  assert.deepEqual(plain(r.waterline(entries)), { firstUnread: "", unread: 0 });
});

test("waterline falls back to the server snapshot when the local window lacks the rows", () => {
  const ctx = baseCtx();
  const r = runUnread(ctx, `
    const r = window.collieChatUnread.create();
    r.receive({ id: "e10", first_unread: "e11", latest: "e40", unread: 12 });
    r.advanceTo("e12"); r;
  `);
  // Visible tail rows are counted precisely from the local window.
  assert.deepEqual(plain(r.waterline([talk("e38"), talk("e39"), talk("e40")])),
    { firstUnread: "e38", unread: 3 });
  // An empty window cannot recompute, so the server snapshot stays authoritative.
  assert.deepEqual(plain(r.waterline([])), { firstUnread: "e11", unread: 12 });

  // A fresh snapshot with zero unread must never count the whole rendered
  // window as unread just because the local cursor has not advanced yet.
  const caught = runUnread(baseCtx(), `
    const q = window.collieChatUnread.create();
    q.receive({ id: "e40", first_unread: "", latest: "e40", unread: 0 });
    q;
  `);
  assert.deepEqual(plain(caught.waterline([talk("e38"), talk("e39", "user"), talk("e40")])),
    { firstUnread: "", unread: 0 });
});

test("held skipped unread blocks seeLatest, drives unread-return, and releases on reach or zero unread", () => {
  const ctx = baseCtx();
  const r = runUnread(ctx, `
    const r = window.collieChatUnread.create();
    r.receive({ id: "e10", first_unread: "e11", latest: "e14", unread: 4 });
    r;
  `);
  r.holdSkipped("e11", "e11");
  assert.equal(r.stage(), "unread-return");
  assert.deepEqual(plain(r.skippedUnread), { anchorId: "e11", unreadFirstId: "e11" });
  // A send scrolls to the bottom, but the protected watermark must not clear.
  assert.equal(r.seeLatest(), false);
  assert.equal(r.unread, 4);
  assert.equal(r.follow({ id: "e14", latest: "e14" }, true), false);
  r.clearSkipped();
  assert.equal(r.stage(), "unread");
  assert.equal(r.seeLatest(), true);
  assert.equal(r.unread, 0);

  // A fresh server snapshot with no unread releases the hold by itself.
  const r2 = runUnread(ctx, `
    const q = window.collieChatUnread.create();
    q.receive({ id: "e10", first_unread: "e11", latest: "e14", unread: 4 });
    q;
  `);
  r2.holdSkipped("e11");
  r2.receive({ id: "e14", first_unread: "", latest: "e14", unread: 0 });
  assert.equal(r2.skippedUnread, null);
});

test("jump button caps the unread-return count at 99+ and shows the pill stage", () => {
  let stage = "unread-return";
  let unreadCount = 142;
  const labels = {};
  const button = { dataset: {}, hidden: false,
    classList: { toggle() {}, add() {}, remove() {} },
    setAttribute(k, v) { labels[k] = v; }, getAttribute: (k) => labels[k], title: "" };
  const badge = { hidden: false, textContent: "" };
  const text = { hidden: true, textContent: "" };
  const sc = { scrollHeight: 3000, clientHeight: 500, scrollTop: 2400,
    getBoundingClientRect: () => ({ top: 0 }) };
  const ctx = baseCtx({
    $: (sel) => ({ "#super-jump": button, "#super-thread": { parentElement: sc },
      "#super-unread-count": badge, "#super-jump-label": text })[sel],
    view: "collie", pendingOpen: false, SUPER_JUMP_DIST: 160,
    superRead: {
      stage: () => stage,
      waterline: () => ({ firstUnread: "e11", unread: unreadCount }),
      get skippedUnread() { return stage === "unread-return" ? { unreadFirstId: "e11" } : null; },
    },
    chatEntries: () => [],
    superJumpBack: null, superJumping: null, optCompose: undefined,
    superJumpBackTop: () => null,
    collieAnchorElement: () => null, collieAnchorTop: () => null, readingHistory: false,
    superAtBottom: () => false, CollieI18n: i18nStub, performance,
  });
  vm.runInContext(`
    ${section("  function superJumpStage(", "  function superAtBottom(")}
    ${section("  function updateSuperJump() {", "  function superAtBottom(")}
    updateSuperJump();
  `, ctx);
  assert.equal(button.dataset.stage, "unread-return");
  assert.equal(text.hidden, false);
  assert.equal(text.textContent, "回到未读（99+ 条）");
  assert.equal(badge.hidden, true);
  assert.match(labels["aria-label"], /142 条未读/);

  stage = "unread"; unreadCount = 3;
  vm.runInContext("updateSuperJump();", ctx);
  assert.equal(button.dataset.stage, "unread");
  assert.equal(text.hidden, true);
  assert.equal(badge.hidden, false);
  assert.equal(badge.textContent, "3");
});

test("a tall new reply stops at its start; a short one keeps bottom snapping", () => {
  const revealCode = `(function () {
    ${section("  function tailCollieId(entries) {", "  function renderSuperMain(opts) {")}
    return revealNewCollieTop;
  })()`;
  const makeSc = () => ({ scrollHeight: 3000, clientHeight: 500, scrollTop: 1500,
    getBoundingClientRect: () => ({ top: 0 }) });
  const makeBox = (top, height) => ({ querySelector: () => ({
    getBoundingClientRect: () => ({ top, height }) }) });

  // Taller than the viewport: pin the message start 20px under the edge.
  const tallSc = makeSc();
  const tall = vm.runInContext(revealCode, baseCtx({
    document: { hidden: false }, CSS: { escape: String },
    markProgrammaticScroll() {}, updateSuperJump() {},
  }));
  assert.equal(tall(tallSc, makeBox(520, 900), "e50"), true);
  assert.equal(tallSc.scrollTop, 2000);

  // A short reply does not take over the scroll.
  const shortSc = makeSc();
  const short = vm.runInContext(revealCode, baseCtx({
    document: { hidden: false }, CSS: { escape: String },
    markProgrammaticScroll() {}, updateSuperJump() {},
  }));
  assert.equal(short(shortSc, makeBox(2480, 120), "e50"), false);
  assert.equal(shortSc.scrollTop, 1500);

  // A hidden tab never steals scroll position for a reveal.
  const hiddenSc = makeSc();
  const hidden = vm.runInContext(revealCode, baseCtx({
    document: { hidden: true }, CSS: { escape: String },
    markProgrammaticScroll() {}, updateSuperJump() {},
  }));
  assert.equal(hidden(hiddenSc, makeBox(520, 900), "e50"), false);
});

test("progressive read advances the cursor past scrolled rows and respects guards", () => {
  const calls = [];
  const rows = [
    { dataset: { id: "e11" }, getBoundingClientRect: () => ({ bottom: -40 }) },
    { dataset: { id: "e12" }, getBoundingClientRect: () => ({ bottom: 10 }) },
    { dataset: { id: "e13" }, getBoundingClientRect: () => ({ bottom: 300 }) },
  ];
  const sc = { clientHeight: 500, getBoundingClientRect: () => ({ top: 0 }) };
  const freshRead = () => runUnread(baseCtx(), `
    const r = window.collieChatUnread.create();
    r.receive({ id: "e10", first_unread: "e11", latest: "e14", unread: 4 });
    r;
  `);
  const makeLocals = (over = {}) => ({
    view: "collie", document: { hidden: false }, readingHistory: false, entryScrolling: false,
    chatSelectionActive: () => false,
    viewScroller: () => sc,
    $: () => ({ querySelectorAll: () => rows }),
    superRead: freshRead(),
    superAtBottom: () => false,
    markSuperRead() { calls.push("bottom"); },
    saveSuperRead() { calls.push("save"); },
    ...over,
  });
  const code = `(function () {
    ${section("  function markSuperRead() {", "  async function saveSuperRead() {")}
    return advanceReadByScroll;
  })()`;

  const locals = makeLocals();
  const advance = vm.runInContext(code, baseCtx({ ...locals, performance, CSS: { escape: String } }));
  advance(sc);
  assert.equal(locals.superRead.pending, "e12"); // last row fully above the 24px cutoff
  assert.deepEqual(calls, ["save"]);

  // Text selection suppresses every automatic read advance.
  const guarded = makeLocals({ chatSelectionActive: () => true });
  const gAdvance = vm.runInContext(code, baseCtx({ ...guarded, performance, CSS: { escape: String } }));
  gAdvance(sc);
  assert.equal(guarded.superRead.pending, "");

  // A held skipped anchor pauses progressive reading until the user reaches it.
  const held = makeLocals();
  held.superRead.holdSkipped("e11");
  const hAdvance = vm.runInContext(code, baseCtx({ ...held, performance, CSS: { escape: String } }));
  hAdvance(sc);
  assert.equal(held.superRead.pending, "");
});

test("anchor guard re-pins on late resize, then releases on manual scroll or selection", async () => {
  const docListeners = new Map();
  let resizeCb = null;
  const sc = { clientHeight: 600, scrollTop: 300 };
  const anchor = { anchorId: "e30", anchorOffset: 40 };
  const pinned = { count: 0 };
  const shared = {
    view: "collie",
    viewScroller: () => sc,
    $: () => ({}),
    programmaticScrollUntil: 0,
    chatSelectionActive: () => false,
    collieAnchorElement: () => ({}),
    applyCollieAnchor() { pinned.count++; sc.scrollTop = 312; },
    updateSuperJump() {},
  };
  class RO { constructor(cb) { resizeCb = cb; } observe() {} disconnect() {} }
  let gen;
  const ctx = vm.createContext({
    window: {}, ResizeObserver: RO, performance, setTimeout, clearTimeout,
    visualViewport: { addEventListener() {}, removeEventListener() {} },
    document: { addEventListener: (t, fn) => docListeners.set(t, fn) },
    addEventListener() {},
  });
  ctx.collieApp = { register(fn) { gen = fn(shared); } };
  vm.runInContext(readFileSync(new URL("../../web/app-main-chat-anchor-guard.js", import.meta.url), "utf8"), ctx);
  const exported = gen.next().value; // bindings, body still suspended
  gen.next(); // run the module body
  const guard = exported.collieAnchorGuard;
  guard.arm(anchor);
  assert.equal(guard.active, true);
  resizeCb();
  assert.equal(pinned.count, 1);

  // While the user selects text, resize events must not move the scroll.
  shared.chatSelectionActive = () => true;
  resizeCb();
  assert.equal(pinned.count, 1);
  shared.chatSelectionActive = () => false;

  // A wheel inside the conversation hands control back immediately.
  docListeners.get("wheel")({ target: sc });
  assert.equal(guard.active, false);
  resizeCb?.();
  assert.equal(pinned.count, 1);

  // Re-arm: the guard also expires on its own after the stabilization window.
  guard.arm(anchor);
  assert.equal(guard.active, true);
  await new Promise((resolve) => setTimeout(resolve, 2050));
  assert.equal(guard.active, false);
});

test("sending while off-bottom with unread holds the waterline instead of clearing it", async () => {
  const held = [];
  const sc = { clientHeight: 600, scrollHeight: 2000, scrollTop: 400,
    getBoundingClientRect: () => ({ top: 0 }) };
  const superRead = runUnread(baseCtx(), `
    const r = window.collieChatUnread.create();
    r.receive({ id: "e10", first_unread: "e11", latest: "e14", unread: 4 });
    r;
  `);
  const realHold = superRead.holdSkipped.bind(superRead);
  superRead.holdSkipped = (a, b) => { held.push([a, b]); realHold(a, b); };
  const locals = {
    view: "collie",
    viewScroller: () => sc,
    superAtBottom: () => false,
    rememberSuperJumpBack() {},
    jumpSeq: 0, readPlacement: 0, flashEntry: { id: "", until: 0 },
    pendingSays: [], activeCollieRestore: null,
    superRead,
    chatEntries: () => [talk("e11", "user"), talk("e12"), talk("e13", "user"), talk("e14")],
    renderSide() {}, renderSuper() {},
    // Mirrors the production guard: seeLatest() is blocked while unread is held.
    markSuperRead() { if (superRead.seeLatest()) throw new Error("unread must survive the send"); },
    targetNow: () => ({}), target: {}, modelNow: () => ({}),
    superTyping: null, AbortSignal, crypto: globalThis.crypto,
    api: async () => ({ entry: "e15" }),
    performance,
  };
  const ctx = baseCtx(locals);
  const sendSuper = vm.runInContext(`
    ${section("  async function submitSuperSay(", "  let optWrite = null;")}
    sendSuper;
  `, ctx);
  const mine = await sendSuper("先记一下这个", null, "先记一下这个");
  assert.deepEqual(plain(held), [["e11", "e11"]]);
  assert.equal(superRead.unread, 4);
  assert.equal(superRead.stage(), "unread-return");
  assert.equal(mine.receipt.state, "queued");
});
