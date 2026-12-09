import { readAppSource } from "./app-source.cjs";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const app = readAppSource();
const unread = readFileSync(new URL("../../web/chat-unread.js", import.meta.url), "utf8");
const snapshot = { id: "e8", first_unread: "e15", latest: "e42", unread: 3 };

function section(first, last) {
  const start = app.indexOf(first);
  const end = app.indexOf(last, start + first.length);
  assert.ok(start >= 0 && end > start);
  return app.slice(start, end);
}
function context(values = {}) {
  const ctx = vm.createContext({ window: {}, crypto: globalThis.crypto, AbortSignal, renderResourceAlerts() {}, ...values });
  vm.runInContext(unread, ctx);
  ctx.readingHistory ??= false;
  ctx.entryScrolling ??= false;
  ctx.readPlacement ??= 0;
  ctx.jumpPinned ??= false;
  ctx.jumpPinId ??= "";
  return ctx;
}

test("read-position receipts cannot rewind the shared watermark", () => {
  const read = context().window.collieChatUnread.create();
  assert.equal(read.receive(snapshot), true);
  read.jump();
  assert.equal(read.receive({ ...snapshot, latest: "e50", unread: 4 }), true);
  assert.equal(read.stage(), "bottom");

  assert.equal(read.receive({ id: "e15", first_unread: "e21", latest: "e50", unread: 3 }), true);
  assert.equal(read.stage(), "unread");
  assert.equal(read.receive(snapshot), false);
  assert.equal(read.read.id, "e15");
  read.jump();
  read.reopen();
  assert.equal(read.stage(), "unread");
});

test("unread jump goes to the divider, then to latest and back after marking read", async () => {
  let click, movedBy = 0, dividerTop = 402;
  const positions = [];
  let scrollTop = 100;
  const sc = {
    scrollHeight: 1600, clientHeight: 500, addEventListener() {}, getBoundingClientRect: () => ({ top: 50 }),
    get scrollTop() { return scrollTop; },
    set scrollTop(top) { scrollTop = Math.min(top, this.scrollHeight - this.clientHeight); },
  };
  const elements = {
    "#super-thread": { parentElement: sc },
    "#super-jump": { addEventListener: (_, cb) => { click = cb; } },
    "#super-unread-separator": { getBoundingClientRect: () => ({ top: dividerTop }) },
  };
  const ctx = context({
    $: (selector) => elements[selector], snapshot, view: "collie", navCur: 0, jumpSeq: 0,
    superScrollRAF: 0, readPlacement: 0, olderFailedBefore: "e2", superJumpBack: null, superJumping: null,
    activeCollieRestore: null, viewScroller: () => sc, performance, cancelAnimationFrame() {}, addEventListener() {},
    updateSuperJump() {}, markProgrammaticScroll() {}, captureViewScroll() {}, replayClass() {},
    chatEntries: () => [], collieAnchorGuard: { arm() {}, disarm() {} },
    captureCollieAnchor: () => ({ anchorId: "e15", anchorOffset: 16 }),
    collieAnchorElement: () => true,
    collieAnchorTop: () => 436 + movedBy,
    matchMedia: () => ({ matches: true }),
    async loadSuperReadAnchor(id) { assert.equal(id, dividerTop === 402 ? "e15" : "e50"); },
    superMessage: (id) => id === "e15" || id === "e50",
    async scrollToAsync(_, top) {
      positions.push(top);
      sc.scrollTop = top;
      if (top === 471) movedBy += 20; // A redraw changes the anchor during the return scroll.
    },
    markRead: () => positions.push("read"),
  });
  vm.runInContext(`
    const superRead = window.collieChatUnread.create();
    superRead.receive(snapshot);
    const markSuperRead = () => { if (superAtBottom()) { superRead.seeLatest(); markRead(); } };
    ${section("  function rememberSuperJumpBack(", "  function updateSuperJump(")}
    ${section("  function superAtBottom(", "  function markSuperRead(")}
    ${section('  $("#super-thread")._loadMore =', "  // The dialogs agents are stuck")}
  `, ctx);
  await click();
  assert.deepEqual(positions, [436]);
  await click();
  assert.deepEqual(positions, [436, 1600, "read"]);
  movedBy = 35;
  await click();
  assert.equal(sc.scrollTop, 491);
  await click();
  assert.deepEqual(positions, [436, 1600, "read", 471, 1600, "read"]);

  // The divider is already visible near the bottom. The first jump clamps
  // to the end, so it must clear unread without requiring a second click.
  vm.runInContext('superRead.receive({ ...snapshot, id: "e42", latest: "e50", first_unread: "e50", unread: 1 })', ctx);
  dividerTop = 300;
  await click();
  assert.deepEqual(positions.slice(-2), [1334, "read"]);
  assert.equal(vm.runInContext('superRead.reopen(); superRead.unread', ctx), 0);
});

test("main chat rejects stale returns and keeps the arrow direction until the animation finishes", () => {
  let anchor = {}, top = -36, unreadCount = 0, divider;
  const sc = { scrollTop: 0, scrollHeight: 500, clientHeight: 500 };
  const classes = new Set();
  const button = { hidden: false, dataset: {}, classList: { toggle(name, on) { on ? classes.add(name) : classes.delete(name); } }, setAttribute() {} };
  const badge = {};
  const ctx = context({
    $: (selector) => ({ "#super-jump": button, "#super-thread": { parentElement: sc },
      "#super-unread-count": badge, "#super-unread-separator": divider })[selector],
    view: "collie", pendingOpen: false, SUPER_JUMP_DIST: 160, document: {},
    superRead: { stage: () => unreadCount ? "unread" : "bottom", get unread() { return unreadCount; },
      waterline: () => ({ firstUnread: "", unread: unreadCount }) },
    chatEntries: () => [],
    collieAnchorElement: () => anchor, collieAnchorTop: () => top,
    superJumpBack: { anchorId: "e15", scrollTop: 200 }, superJumping: null,
  });
  const update = vm.runInContext(`
    ${section("  function rememberSuperJumpBack(", "  function markSuperRead(")}
    updateSuperJump;
  `, ctx);

  update();
  assert.equal(button.hidden, true);
  sc.scrollHeight = 1000;
  sc.scrollTop = 500;
  update();
  assert.equal(button.dataset.stage, "return"); // The negative target clamps to the top.
  ctx.superJumping = { stage: "return", pointsUp: true };
  sc.scrollTop = 250;
  update();
  assert.equal(classes.has("points-up"), true);
  ctx.superJumping = null;
  update();
  assert.equal(classes.has("points-up"), false);

  top = 200;
  anchor = null;
  sc.scrollTop = 495;
  update();
  assert.equal(ctx.superJumpBack, null);
  assert.equal(button.hidden, true);
  sc.scrollTop = 420;
  update();
  assert.equal(button.hidden, true); // A stale anchor cannot keep the 4px threshold.

  unreadCount = 3;
  sc.scrollTop = 0;
  update();
  assert.equal(button.dataset.stage, "unread");
  assert.equal(classes.has("points-up"), true);
});

test("the saved return message stays visible when the unread divider is removed", () => {
  const threads = readFileSync(new URL("../../web/threads.js", import.meta.url), "utf8");
  const allEntries = [
    { id: "e8", role: "user" },
    { id: "e15", role: "collie", re: { entry: "e8" } },
    { id: "e42", role: "user", re: { entry: "e15" } },
  ];
  const ctx = context({ allEntries, unread: 0, superJumpBack: { anchorId: "e15" } });
  vm.runInContext(threads, ctx);
  const folded = vm.runInContext(`
    const collieThreads = window.collieThreads, talkKey = (e) => e.id, holdRestore = null;
    let runs;
    ${section("      runs = collieThreads.group(allEntries, talkKey);", "      const pinIds =")}
    runs.folded;
  `, ctx);
  assert.equal(folded.has("e15"), false);
});

test("a historical quick option keeps the same reading anchor at exactly the same offset", async () => {
  const posts = [];
  const sc = { scrollTop: 245, scrollHeight: 1700, clientHeight: 600, getBoundingClientRect: () => ({ top: 60 }) };
  let documentY = 222;
  const msg = {
    dataset: { id: "e8" },
    getBoundingClientRect: () => ({ top: 60 + documentY - sc.scrollTop, bottom: 60 + documentY - sc.scrollTop + 145 }),
  };
  const group = { dataset: { entry: "e8" }, querySelectorAll: () => [button] };
  const button = { dataset: { opt: "继续" }, closest: () => group };
  const ctx = context({
    $: () => ({ querySelectorAll: () => [msg], querySelector: () => msg }),
    CSS: { escape: String }, view: "collie", viewScroller: () => sc,
    activeCollieRestore: null, readPlacement: 0, markProgrammaticScroll() {}, targetNow: () => ({}), target: null,
    pendingSays: [], sup: { entries: [], router: { alive: true } }, modelNow: () => ({}),
    renderSide() {}, markSuperRead: () => assert.fail("history answer must not mark chat read"),
    toast: (msg) => assert.fail(msg), superDraft: () => ({}),
    chatEntries: () => [{ id: "e8", text: "选择处理方式" }],
    async api(path, { body }) { posts.push([path, body.text, body.re]); return { entry: "e62" }; },
  });
  const [onReplyOpt, applyAnchor] = vm.runInContext(`
    ${section("  function captureCollieAnchor(", "  function captureViewScroll(")}
    ${section("  function superAtBottom(", "  function markSuperRead(")}
    ${section("  async function submitSuperSay(", '  $("#super-thread").addEventListener("click", onReplyOpt)')}
    [onReplyOpt, applyCollieAnchor];
  `, ctx);
  ctx.renderSuper = ({ restore, scrollBottom }) => {
    assert.equal(scrollBottom, undefined);
    assert.equal(restore.anchorId, "e8");
    documentY += 47; // Simulate a redraw that changes content above the anchor.
    applyAnchor(sc, restore);
  };
  const before = msg.getBoundingClientRect().top;
  await onReplyOpt({ target: { closest: (selector) => selector.startsWith(".reply-opt") ? button : null } });
  assert.equal(msg.getBoundingClientRect().top - before, 0);
  assert.deepEqual(posts, [["/api/super/say", "继续", "e8"]]);
});

async function checkHistoricalSend(re, expectedReply, highlighted = false) {
  let top = 245, receiptArrived = false;
  const sc = {
    scrollHeight: 1700, clientHeight: 600, getBoundingClientRect: () => ({ top: 60 }),
    get scrollTop() { return top; },
    set scrollTop(value) { top = Math.min(value, this.scrollHeight - this.clientHeight); },
  };
  const msg = { dataset: { id: "e8" }, getBoundingClientRect: () => ({ top: 280 - sc.scrollTop, bottom: 400 - sc.scrollTop }) };
  const ctx = context({
    $: () => ({ querySelectorAll: () => [msg], querySelector: (sel) => sel === ".super-unread-separator" ? null : msg }),
    CSS: { escape: String }, view: "collie", viewScroller: () => sc, superRead: { unread: 0, stage: () => "bottom", skippedUnread: null, waterline: () => ({ firstUnread: "", unread: 0 }) },
    chatEntries: () => [{ id: "e8", text: "选择处理方式" }],
    tailCollieId: () => "", drawn: { allEntries: [] },
    collieAnchorGuard: { arm() {}, disarm() {} },
    AT_BOTTOM_PX: 36, jumpSeq: 4, flashEntry: { id: "e8", until: highlighted ? Date.now() + 1550 : 0 },
    superJumpBack: null, activeCollieRestore: null, targetNow: () => ({}), modelNow: () => ({}), target: null,
    pendingSays: [], renderSide() {}, markSuperRead() {}, markProgrammaticScroll() {}, updateSuperJump() {},
    growForReceipt() { if (receiptArrived) sc.scrollHeight = 1740; },
    async api(path, { body }) {
      assert.equal(path, "/api/super/say");
      assert.equal(body.re, expectedReply);
      receiptArrived = true;
      return { entry: "e62" };
    },
  });
  const { sendSuper, superJumpStage, superJumpBackTop } = vm.runInContext(`
    ${section("  function captureCollieAnchor(", "  function captureViewScroll(")}
    ${section("  function superAtBottom(", "  function markSuperRead(")}
    ${section("  function rememberSuperJumpBack(", "  function updateSuperJump(")}
    function renderSuper(opts) {
      const scroller = viewScroller(), holdRestore = null, emptyChat = false, olderBusy = false;
      const forceBottom = !!opts?.scrollBottom;
      ${section("    const distBefore = scroller.scrollHeight", "    const wasWorking =")}
      growForReceipt();
      ${section("    if (!emptyChat && ((atBottom && !jumping) || forceBottom))", '  $("#super-thread")._loadMore =')}
    ${section("  async function submitSuperSay(", "  async function onReplyOpt(")}
    ({ sendSuper, superJumpStage, superJumpBackTop });
  `, ctx);
  await sendSuper("我再核对一下", re);
  assert.equal(sc.scrollTop, 1140);
  assert.equal(superJumpStage(sc, superJumpBackTop(sc)), "return");
  assert.equal(superJumpBackTop(sc), 245);
  if (highlighted) assert.equal(ctx.jumpSeq, 5);
}

test("a historical quoted reply saves the reading position before jumping to the latest message", async () => {
  await checkHistoricalSend({ entry: "e8" }, "e8");
});

test("sending without a quote from a historical decision saves the reading position", async () => {
  await checkHistoricalSend(null, "");
});

test("sending during a decision highlight stays at the bottom when its receipt redraws the thread", async () => {
  await checkHistoricalSend(null, "", true);
});

test("incoming SSE snapshots stay pinned and only changed read receipts redraw", async () => {
  const rows = [{ id: "e1" }];
  const pendingPosts = [];
  const draws = [];
  const listeners = new Map();
  const sc = { clientHeight: 500, scrollHeight: 600, scrollTop: 100 };
  class EventSource {
    addEventListener(name, fn) { listeners.set(name, fn); }
  }
  const emitSuper = (read) => {
    listeners.get("super")({ data: JSON.stringify({
      router: { alive: true }, entries: rows, read,
    }) });
  };
  const emit = (id, unreadCount, readID = "e1") => {
    rows.push({ id });
    emitSuper({ id: readID, latest: id, first_unread: readID === "e1" ? "e2" : id, unread: unreadCount });
  };
  const ctx = context({
    EventSource, document: { hidden: false }, view: "collie", viewScroller: () => sc,
    activeCollieRestore: null, liveEv: null, readOpenPending: false, readSending: false, jumpSeq: 0,
    collieAnchorGuard: { arm() {}, disarm() {} },
    rows, normSup: (data) => data, applyWorkbench() {}, notifyPending() {}, renderSide() {}, lifecycleChanged() {},
    pendingSays: [], targetNow: () => ({}), target: null, modelNow: () => ({}),
    toast: (msg) => assert.fail(msg),
    paint(rowCount, unreadCount, stage, bottom) {
      sc.scrollHeight = 500 + rowCount * 100;
      if (bottom) sc.scrollTop = sc.scrollHeight - sc.clientHeight;
      draws.push([unreadCount, stage, sc.scrollTop]);
    },
    async api(path, { body }) {
      if (path === "/api/super/say") {
        emit("e2", 1);
        return { entry: "e2" };
      }
      assert.equal(path, "/api/super/read");
      return new Promise((resolve) => pendingPosts.push({ id: body.id, resolve }));
    },
  });
  const send = vm.runInContext(`
    const superRead = window.collieChatUnread.create();
    superRead.receive({id: "e1", latest: "e1", first_unread: "", unread: 0});
    let sup = { entries: rows, router: { alive: true } };
    const renderSuper = ({ scrollBottom } = {}) => paint(sup.entries.length, superRead.unread, superRead.stage(), scrollBottom);
    ${section("  function connect() {", "  let liveEv = null;")}
    ${section("  function superAtBottom(", "  function superMessage(")}
    ${section("  async function submitSuperSay(", "  async function onReplyOpt(")}
    connect();
    sendSuper;
  `, ctx);

  await send("继续");
  assert.deepEqual(pendingPosts.map((req) => req.id), ["e2"]);
  emit("e3", 2);
  emit("e4", 3);
  assert.deepEqual(pendingPosts.map((req) => req.id), ["e2"]);
  assert.equal(sc.scrollTop, 400);
  assert.ok(draws.every(([count, stage]) => count === 0 && stage === "bottom"));
  pendingPosts[0].resolve({ id: "e2", latest: "e2", first_unread: "", unread: 0 });
  await new Promise(setImmediate);
  assert.deepEqual(pendingPosts.map((req) => req.id), ["e2", "e4"]);
  const beforeChangedReceipt = draws.length;
  pendingPosts[1].resolve({ id: "e4", latest: "e4", first_unread: "", unread: 0 });
  await new Promise(setImmediate);
  assert.equal(draws.length, beforeChangedReceipt + 1);
  assert.deepEqual(draws.at(-1), [0, "bottom", 400]);

  emit("e5", 1, "e4");
  assert.deepEqual(pendingPosts.map((req) => req.id), ["e2", "e4", "e5"]);
  assert.deepEqual(draws.at(-1), [0, "bottom", 500]);
  const receipt = { id: "e5", latest: "e5", first_unread: "", unread: 0 };
  emitSuper(receipt);
  const beforeDuplicateReceipt = draws.length;
  pendingPosts[2].resolve(receipt);
  await new Promise(setImmediate);
  assert.equal(draws.length, beforeDuplicateReceipt);
});

test("reopening chat without unread uses the saved historical anchor", async () => {
  const draws = [];
  const saved = { atBottom: false, history: true, anchorId: "e8", anchorOffset: -19, scrollTop: 453 };
  const ctx = context({
    view: "collie", jumpSeq: 0, readPlacement: 0, readOpenPending: false, activeCollieRestore: null,
    readingHistory: true, collieAnchorElement: () => true,
    leaveHistory() { ctx.readingHistory = false; },
    scrollByRoute: new Map([["collie", saved]]),
    renderSuper: (options) => draws.push({ ...options, readingHistory: ctx.readingHistory }),
  });
  const open = vm.runInContext(`
    const superRead = window.collieChatUnread.create();
    superRead.receive({id: "e42", latest: "e42", first_unread: "", unread: 0});
    ${section("  async function openSuperRead(", "  function optimisticallyResolved(")}
    openSuperRead;
  `, ctx);
  const live = { atBottom: false, history: false, anchorId: "e40", anchorOffset: 12 };
  await open();
  await open(live);
  await open({ atBottom: true });
  assert.equal(draws[0].restore, saved);
  assert.equal(draws[0].readingHistory, true);
  assert.equal(draws[1].restore, live);
  assert.equal(draws[1].readingHistory, false);
  assert.equal(draws[2].scrollBottom, true);
});

test("the first chat stream frame does not restore the read position after an explicit jump", async () => {
  const listeners = new Map(), opened = [];
  const ctx = context({
    EventSource: class { addEventListener(name, fn) { listeners.set(name, fn); } },
    document: { hidden: false }, CSS: { escape: (id) => id },
    view: "collie", liveEv: null, jumpSeq: 0, readOpenPending: true,
    normSup: (data) => data, lifecycleChanged() {}, applyWorkbench() {}, notifyPending() {},
    renderSide() {}, renderSuper() {}, renderPendingBar() {}, saveSuperRead() {},
    superAtBottom: () => false, openSuperRead() { assert.fail("restored read position after explicit jump"); },
    runs: { folded: new Set(["e36"]), member: new Map([["e36", "e34"]]) },
    openRun: (...args) => opened.push(args),
  });
  ctx.collieApp = {
    register(init) {
      const module = init(ctx);
      ctx.jumpToEntry = module.next().value.jumpToEntry;
      module.next();
    },
  };
  vm.runInContext(readFileSync(new URL("../../web/app-main-chat-pagination.js", import.meta.url), "utf8"), ctx);
  vm.runInContext(`
    const superRead = window.collieChatUnread.create();
    let sup;
    ${section("  function connect() {", "  let liveEv = null;")}
    connect();
  `, ctx);
  await ctx.jumpToEntry("e36");
  listeners.get("super")({ data: JSON.stringify({ entries: [], read: snapshot }) });
  assert.deepEqual(opened, [["e34", "e36"]]);
});

test("return to an archive anchor clamps to the window bottom and clears a missing bookmark", async () => {
  const moved = [], bookmark = { history: true, anchorId: "e20" };
  const sc = { scrollTop: 0, scrollHeight: 650, clientHeight: 500 };
  const ctx = context({
    superJumpBack: bookmark, markProgrammaticScroll() {},
    collieAnchorElement: () => ctx.readingHistory,
    collieAnchorTop: () => 168,
    scrollToAsync: async (_, top) => moved.push(top),
    loadAround: async () => { ctx.readingHistory = true; return true; },
  });
  const back = vm.runInContext(section("  function superJumpBackTop(", "  function superJumpStage(") +
    "returnToSuperRead", ctx);
  await back(sc, null, () => true, false);
  assert.deepEqual(moved, [150]);
  assert.equal(sc.scrollTop, 150);

  ctx.readingHistory = false;
  ctx.loadAround = async () => false; // A transient failure keeps the bookmark retryable.
  await back(sc, null, () => true, false);
  assert.equal(ctx.superJumpBack, bookmark);
  ctx.loadAround = async () => null; // A missing anchor is terminal.
  await back(sc, null, () => true, false);
  assert.equal(ctx.superJumpBack, null);

  ctx.superJumpBack = bookmark;
  ctx.loadAround = async () => true; // The row exists but is filtered from the rendered thread.
  ctx.toast = () => {};
  ctx.renderSuper = (opts) => { assert.equal(opts.scrollBottom, true); moved.push("live"); };
  await back(sc, null, () => true, false);
  assert.equal(ctx.superJumpBack, null);
  assert.equal(moved.at(-1), "live");
});

test("history can load newer after the manual scroll window has expired", () => {
  const events = {}, calls = [];
  const sc = { scrollTop: 700, clientHeight: 300, scrollHeight: 1000, addEventListener: (kind, fn) => { events[kind] = fn; } };
  const ctx = context({
    $: (id) => id === "#super-thread" ? { parentElement: sc } : null,
    readingHistory: true, superJumping: null, programmaticScrollUntil: 0, performance: { now: () => 2000 },
    updateSuperJump() {}, chatSelectionActive: () => false, addEventListener() {},
    loadNewer: () => calls.push("newer"),
    markSuperRead: () => calls.push("read"),
  });
  vm.runInContext(section('  $("#super-thread")._loadMore =', "  // The dialogs agents are stuck"), ctx);
  events.scroll();
  assert.deepEqual(calls, ["newer"]);
  ctx.programmaticScrollUntil = 2010;
  events.scroll();
  ctx.programmaticScrollUntil = 0;
  ctx.superJumping = { stage: "return" };
  events.scroll();
  ctx.superJumping = null;
  ctx.entryScrolling = true;
  events.scroll();
  assert.deepEqual(calls, ["newer"]);
  ctx.entryScrolling = false;
  events.scroll();
  assert.deepEqual(calls, ["newer", "newer"]);
});
