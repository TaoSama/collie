import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const unread = readFileSync(new URL("../../web/chat-unread.js", import.meta.url), "utf8");
const snapshot = { id: "e8", first_unread: "e15", latest: "e42", unread: 3 };

function section(first, last) {
  const start = app.indexOf(first);
  const end = app.indexOf(last, start + first.length);
  assert.ok(start >= 0 && end > start);
  return app.slice(start, end);
}
function context(values = {}) {
  const ctx = vm.createContext({ window: {}, ...values });
  vm.runInContext(unread, ctx);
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

test("unread jump lands at the divider, then at the latest message and marks read", async () => {
  let click;
  const positions = [];
  const sc = { scrollTop: 100, scrollHeight: 1600, clientHeight: 500, addEventListener() {}, getBoundingClientRect: () => ({ top: 50 }) };
  const elements = {
    "#super-thread": { parentElement: sc },
    "#super-jump": { addEventListener: (_, cb) => { click = cb; } },
    "#super-unread-separator": { getBoundingClientRect: () => ({ top: 402 }) },
  };
  const ctx = context({
    $: (selector) => elements[selector], snapshot, view: "collie", navCur: 0, jumpSeq: 0,
    superScrollRAF: 0, readPlacement: 0, olderFailedBefore: "", superJumpHiding: false,
    activeCollieRestore: null, performance, cancelAnimationFrame() {}, addEventListener() {},
    updateSuperJump() {}, markProgrammaticScroll() {}, captureViewScroll() {}, replayClass() {},
    matchMedia: () => ({ matches: true }),
    async loadSuperReadAnchor(id) { assert.equal(id, "e15"); },
    async scrollToAsync(_, top) { positions.push(top); sc.scrollTop = Math.min(top, 1100); },
    markSuperRead() { positions.push("read"); },
  });
  vm.runInContext(`
    const superRead = window.collieChatUnread.create();
    superRead.receive(snapshot);
    ${section('  $("#super-thread")._loadMore =', "  // The dialogs agents are stuck")}
  `, ctx);
  await click();
  assert.deepEqual(positions, [436]);
  await click();
  assert.deepEqual(positions, [436, 1600, "read"]);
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
    ${section("  function superAtBottom(", "  async function markSuperRead(")}
    ${section("  async function sendSuper(", '  $("#super-thread").addEventListener("click", onReplyOpt)')}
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
