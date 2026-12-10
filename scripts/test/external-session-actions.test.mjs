import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-external-session-actions.js", import.meta.url), "utf8");

function fixture() {
  const listeners = new Map(), toasts = [], timers = new Map();
  let copied = "", reply = null, timerID = 0;
  const item = { id: "x1", kind: "codex", title: "Redis 排查", session: "s1", machine: "devbox", status: "working", live: true, source_updated: "2026-12-10T10:00:02Z" };
  const location = { hash: "#/x/x1" };
  const nonMainIds = new WeakMap();
  let nonMainSeq = 0;
  const virtualId = (msg) => {
    let id = nonMainIds.get(msg);
    if (!id) { id = "nm:" + (++nonMainSeq); nonMainIds.set(msg, id); }
    return id;
  };
  const shared = {
    ext: [item], extCur: "x1", view: "ext",
    nonMainShare: {
      virtualId,
      shareButtonHTML: (msg) => `<button type="button" class="share-card-btn" data-share-card="${virtualId(msg)}"></button>`,
    },
    $: () => shared._thread || null,
    extName: (row) => row.title,
    markKey: (machine, kind, session) => `${machine}|${kind}|${session}`,
    plainLine: (value) => String(value || "").replace(/\n/g, " ").trim(),
    esc: (value) => String(value).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]),
    ico: (name) => `<i>${name}</i>`,
    toast: (msg, kind, options) => toasts.push({ msg, kind, options }),
    copyText: async (text) => { copied = text; return true; },
    setReply: (value) => { reply = value; },
    replayClass: (el, name) => el.classList.add(name),
    route() {
      if (location.hash === "#/collie") { shared.view = "collie"; shared.extCur = null; return; }
      if (location.hash === "#/x/x1") { shared.view = "ext"; shared.extCur = "x1"; }
    },
  };
  const context = vm.createContext({
    document: { addEventListener: (type, fn) => listeners.set(type, fn) },
    window: { addEventListener: (type, fn) => listeners.set(type, fn) },
    location, matchMedia: () => ({ matches: true }),
    setTimeout: (fn, ms) => { timers.set(++timerID, { fn, ms }); return timerID; },
    clearTimeout: (id) => timers.delete(id),
    collieApp: { register(fn) {
      const module = fn(shared);
      Object.defineProperties(shared, Object.getOwnPropertyDescriptors(module.next().value));
      module.next();
    } },
  });
  vm.runInContext(source, context);
  return {
    shared, item, location, toasts, listeners,
    copied: () => copied, reply: () => reply,
    runTimers: () => { for (const { fn } of timers.values()) fn(); timers.clear(); },
  };
}

function classList() {
  const values = new Set();
  return { add: (name) => values.add(name), remove: (name) => values.delete(name), contains: (name) => values.has(name) };
}

test("external rows contain only the reference action bound to the source message", () => {
  const f = fixture();
  const html = f.shared.extMessageRow({ kind: "user", text: "正文" }, 3, "msg user", "正文");
  assert.match(html, /ext-msg-wrap is-user/);
  assert.match(html, /data-x-msg="3"/);
  assert.match(html, /data-x-copy-quote="3"/);
  assert.match(html, /复制引用/);
  assert.doesNotMatch(html, /data-copy=|data-re=|pin-btn/);
});

test("external rows omit the reference action when assistant text is empty", () => {
  const f = fixture();
  const html = f.shared.extMessageRow({ kind: "assistant", text: " \n" }, 4, "msg assistant", "");
  assert.match(html, /ext-msg-wrap/);
  assert.doesNotMatch(html, /msg-acts|data-x-copy-quote/);
});

test("external assistant rows add the share button and virtual id, user rows do not", () => {
  const f = fixture();
  const assistant = { kind: "assistant", text: "结论" };
  const html = f.shared.extMessageRow(assistant, 5, "msg assistant", "结论");
  assert.match(html, /class="share-card-btn"[^>]*data-share-card="nm:\d+"/);
  assert.match(html, /data-id="nm:\d+"/);
  assert.match(html, /data-x-msg="5"/);
  const userHtml = f.shared.extMessageRow({ kind: "user", text: "提问" }, 6, "msg user", "提问");
  assert.doesNotMatch(userHtml, /share-card-btn|data-id=/);
});

test("completion detection requires a live working or waiting to idle transition and survives id changes", () => {
  const f = fixture();
  const working = { ...f.item, id: "codex-42", status: "working" };
  const idle = { ...f.item, id: "cc-s1", status: "idle" };
  assert.deepEqual(f.shared.completedExternalSessions([working], [idle]), [idle]);
  assert.deepEqual(f.shared.completedExternalSessions([{ ...working, status: "waiting" }], [idle]), [idle]);
  assert.deepEqual(f.shared.completedExternalSessions([working], [{ ...idle, live: false }]), [{ ...idle, live: false }], "Codex desktop rests with live=false");
  for (const next of [{ ...idle, status: "blocked" }, { ...idle, status: "waiting" }]) {
    assert.deepEqual(f.shared.completedExternalSessions([working], [next]), []);
  }
  f.shared.notifyExternalCompletions([], [working]);
  assert.equal(f.toasts.length, 0, "the first snapshot is only a baseline");
  f.shared.notifyExternalCompletions([working], [working]);
  assert.equal(f.toasts.length, 0, "an open long turn does not emit a completion");
  f.shared.notifyExternalCompletions([working], [idle]);
  assert.equal(f.toasts.length, 1);
  assert.equal(f.toasts[0].options.action.label, "查看结果 →");
  f.shared.notifyExternalCompletions([idle], [idle]);
  assert.equal(f.toasts.length, 1, "repeated polling does not duplicate the toast");
});

test("copy writes the structured source and its toast fills only the Collie reply slot", async () => {
  const f = fixture();
  const msg = { kind: "assistant", text: "已修复\n回归通过" };
  const thread = { _renderedMsgs: [msg] };
  const button = {
    dataset: { xCopyQuote: "0" }, disabled: false, isConnected: true,
    classList: classList(), innerHTML: "",
    closest: (selector) => selector === "#x-thread" ? thread : null,
  };
  let prevented = false;
  await f.listeners.get("click")({ target: { closest: () => button }, preventDefault: () => { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(f.copied(), "[引用 · 外部会话「Redis 排查」] 已修复\n回归通过");
  assert.equal(button.classList.contains("copied"), true);
  assert.equal(f.toasts.length, 1);
  assert.equal(f.toasts[0].options.action.label, "带入 Collie 输入框");
  await f.toasts[0].options.action.onClick();
  assert.equal(f.location.hash, "#/collie");
  assert.equal(f.reply().who, "外部会话 · Redis 排查");
  assert.equal(f.reply().text, msg.text);
  f.runTimers();
  assert.equal(button.classList.contains("copied"), false);
  f.item.title = "排查：" + "长".repeat(50);
  f.shared.view = "ext"; f.shared.extCur = "x1"; f.location.hash = "#/x/x1";
  await f.listeners.get("click")({ target: { closest: () => button }, preventDefault() {} });
  await f.toasts.at(-1).options.action.onClick();
  const who = f.reply().who;
  assert.equal(who.length, 40);
  assert.match(who, /…$/);
  assert.doesNotMatch(who, /[：:\n]/);
});

test("copy and result timeout fall back to the current external id", async () => {
  const copying = fixture();
  copying.shared.ext = [];
  const msg = { kind: "assistant", text: "正文" };
  const thread = { _renderedMsgs: [msg] };
  const button = {
    dataset: { xCopyQuote: "0" }, disabled: false, isConnected: true,
    classList: classList(), innerHTML: "",
    closest: (selector) => selector === "#x-thread" ? thread : null,
  };
  await copying.listeners.get("click")({ target: { closest: () => button }, preventDefault() {} });
  assert.match(copying.copied(), /外部会话「x1」/);
  assert.equal(copying.toasts.at(-1).msg, "已复制外部会话引用");

  const waiting = fixture();
  waiting.shared.showExternalResult("x1");
  waiting.shared.ext = [];
  waiting.runTimers();
  assert.match(waiting.toasts.at(-1).msg, /外部会话「x1」/);
  assert.doesNotMatch(waiting.toasts.at(-1).msg, /「」/);
});

function revealTarget() {
  const wrap = { classList: classList() };
  const target = {
    classList: classList(), scrolls: [], dataset: { xMsg: "0" },
    closest: (selector) => selector === ".ext-msg-wrap" ? wrap : null,
    scrollIntoView(options) { this.scrolls.push(options); },
  };
  return { wrap, target };
}

test("result jump waits for a live render, centers the conclusion and clears transient state", () => {
  const f = fixture();
  f.shared.view = "collie"; f.shared.extCur = null; f.location.hash = "#/collie";
  f.shared.showExternalResult("x1");
  assert.equal(f.location.hash, "#/x/x1");
  const { wrap, target } = revealTarget();
  const el = {
    _renderedMsgs: [{ kind: "assistant", text: "结论", turn_ms: 1 }],
    _sourceUpdated: "2026-12-10T10:00:01Z",
    querySelectorAll: () => [target], _restore: { top: 20 },
  };
  assert.equal(f.shared.revealExternalResultInThread("x1", el), false, "an older source version cannot consume the jump");
  assert.equal(target.scrolls.length, 0);
  el._sourceUpdated = f.item.source_updated;
  f.shared._thread = el;
  assert.equal(f.shared.revealExternalResultInThread("x1", el), true);
  assert.equal(el._restore, null);
  assert.equal(target.scrolls.length, 1);
  assert.equal(target.scrolls[0].behavior, "auto");
  assert.equal(target.scrolls[0].block, "center");
  assert.equal(target.classList.contains("flash"), true);
  assert.equal(wrap.classList.contains("acts-show"), true);
  const replacement = revealTarget();
  el.querySelectorAll = () => [replacement.target];
  assert.equal(f.shared.revealExternalResultInThread("x1", el), true, "a live re-render reapplies the active reveal");
  assert.equal(replacement.target.classList.contains("flash"), true);
  f.runTimers();
  assert.equal(replacement.target.classList.contains("flash"), false);
  assert.equal(replacement.wrap.classList.contains("acts-show"), false);
});

test("same-route jump reveals immediately and an empty conclusion reports the problem", () => {
  const f = fixture();
  const { target } = revealTarget();
  const el = { _renderedMsgs: [{ kind: "assistant", text: "结论", turn_ms: 1 }], _sourceUpdated: f.item.source_updated, querySelectorAll: () => [target] };
  f.shared.$ = () => el;
  f.shared.showExternalResult("x1");
  assert.equal(target.scrolls.length, 1);
  el.querySelectorAll = () => [];
  f.shared.showExternalResult("x1");
  assert.equal(f.toasts.at(-1).kind, "attn");
  assert.match(f.toasts.at(-1).msg, /没有找到结论消息/);
});

test("a pending result reports instead of waiting forever when no compatible conclusion arrives", () => {
  const f = fixture();
  const { target } = revealTarget();
  const el = { _renderedMsgs: [{ kind: "assistant", text: "旧消息" }], _sourceUpdated: "2026-12-10T10:00:01Z", querySelectorAll: () => [target] };
  f.shared.$ = () => el;
  f.shared.showExternalResult("x1");
  assert.equal(target.scrolls.length, 0);
  f.runTimers();
  assert.equal(f.toasts.at(-1).kind, "attn");
  assert.match(f.toasts.at(-1).msg, /没有找到结论消息/);
});

test("leaving the target route cancels a pending result reveal", () => {
  const f = fixture();
  f.shared.view = "collie"; f.shared.extCur = null; f.location.hash = "#/collie";
  f.shared.showExternalResult("x1");
  f.location.hash = "#/collie";
  f.listeners.get("hashchange")();
  const { target } = revealTarget();
  assert.equal(f.shared.revealExternalResultInThread("x1", { _renderedMsgs: [], querySelectorAll: () => [target] }), false);
  assert.equal(target.scrolls.length, 0);
  f.runTimers();
  assert.equal(f.toasts.length, 0, "leaving the route also cancels the timeout");
});
