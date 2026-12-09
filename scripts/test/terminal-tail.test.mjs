import { readAppSource } from "./app-source.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";

const app = readAppSource();
const start = app.indexOf("  // History entries are immutable per stop");
const end = app.indexOf('  $("#x-tail-back").addEventListener', start);
assert.ok(start >= 0 && end > start, "terminal tail module markers not found");
const moduleSource = app.slice(start, end) + '  $("#x-tail-back").addEventListener("click", () => { void setTailMode("chat"); });';

function makeEl() {
  return {
    hidden: false,
    textContent: "",
    dataset: {},
    listeners: {},
    classList: { toggle() {}, add() {}, remove() {}, contains() { return false; } },
    setAttribute() {},
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
  };
}

function runtime({ apiImpl, view = "ext", extCur = "h:abc123" } = {}) {
  const els = {};
  const $ = (sel) => (els[sel] ||= makeEl());
  const segButtons = [
    { ...makeEl(), dataset: { xMode: "chat" } },
    { ...makeEl(), dataset: { xMode: "screen" } },
  ];
  const $$ = (sel) => (sel === "#x-mode-seg button" ? segButtons : []);
  const context = {
    view, extCur, $, $$,
    api: apiImpl,
    toast() {},
    fullTime: () => "2026/12/9 20:14",
    console,
  };
  const run = vm.runInNewContext([
    'let view = initial.view; let extCur = initial.extCur;',
    moduleSource,
    "({ resetTailView, setTailMode });",
  ].join("\n"), { initial: { view, extCur }, ...context });
  return { run, els, segButtons, context };
}

const tailPayload = { text: "line A\nline B", reason: "hibernated", lines: 2, captured_at: "2026-12-09T20:14:32Z" };

test("history view opens on the chat tab with the tail pane hidden", () => {
  const requests = [];
  const { run, els } = runtime({ apiImpl: async (path) => { requests.push(path); return tailPayload; } });
  run.resetTailView();
  assert.equal(els["#x-thread"].hidden, false);
  assert.equal(els["#x-tail"].hidden, true);
  assert.equal(requests.length, 0, "opening must not fetch a tail");
});

test("seg buttons and back button are wired", () => {
  const { segButtons, els } = runtime({ apiImpl: async () => tailPayload });
  assert.equal(segButtons[0].listeners.click?.length, 1);
  assert.equal(segButtons[1].listeners.click?.length, 1);
  assert.equal(els["#x-tail-back"].listeners.click?.length, 1);
});

test("switching to screen fetches once and renders the read-only tail", async () => {
  const requests = [];
  const { run, els } = runtime({
    apiImpl: async (path) => { requests.push(path); return tailPayload; },
  });
  run.resetTailView();
  await run.setTailMode("screen");
  assert.deepEqual(requests, ["/api/history/abc123/tail"]);
  assert.equal(els["#x-thread"].hidden, true);
  assert.equal(els["#x-tail"].hidden, false);
  assert.equal(els["#x-tail-meta"].hidden, false);
  assert.equal(els["#x-tail-empty"].hidden, true);
  assert.equal(els["#x-tail-pre"].hidden, false);
  assert.equal(els["#x-tail-pre"].textContent, "line A\nline B");
  assert.equal(els["#x-tail-reason"].textContent, "自动休眠回收前留存");
  assert.match(els["#x-tail-time"].textContent, /留存于/);
  assert.equal(els["#x-tail-lines"].textContent, "最后 2 行");

  // Reopening the tab uses the cache instead of a second request.
  await run.setTailMode("chat");
  await run.setTailMode("screen");
  assert.equal(requests.length, 1);
});

test("a stopped-session tail uses the stop reason label", async () => {
  const { run, els } = runtime({
    apiImpl: async () => ({ ...tailPayload, reason: "stopped" }),
  });
  run.resetTailView();
  await run.setTailMode("screen");
  assert.equal(els["#x-tail-reason"].textContent, "停止会话前留存");
});

test("a 404 tail renders the empty state and back button returns to chat", async () => {
  const { run, els } = runtime({
    apiImpl: async () => { throw Object.assign(new Error("not found"), { status: 404 }); },
  });
  run.resetTailView();
  await run.setTailMode("screen");
  assert.equal(els["#x-tail-meta"].hidden, true);
  assert.equal(els["#x-tail-pre"].hidden, true);
  assert.equal(els["#x-tail-empty"].hidden, false);

  els["#x-tail-back"].listeners.click[0]();
  assert.equal(els["#x-thread"].hidden, false);
  assert.equal(els["#x-tail"].hidden, true);
});

test("the seg does nothing outside a history view", async () => {
  const requests = [];
  const { run, els } = runtime({
    apiImpl: async (path) => { requests.push(path); return tailPayload; },
    view: "pane",
    extCur: "pane-1",
  });
  run.resetTailView();
  await run.setTailMode("screen");
  assert.equal(requests.length, 0);
  assert.equal(els["#x-tail"].hidden, true);
});

test("reset clears the cache so a replaced history record refetches", async () => {
  const requests = [];
  const { run } = runtime({
    apiImpl: async () => { requests.push("call"); return tailPayload; },
  });
  run.resetTailView();
  await run.setTailMode("screen");
  run.resetTailView();
  await run.setTailMode("screen");
  assert.equal(requests.length, 2);
});
