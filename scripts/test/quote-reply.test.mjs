import { readAppSource } from "./app-source.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readAppSource();
function section(start, end) {
  const first = app.indexOf(start);
  const last = app.indexOf(end, first + start.length);
  assert.ok(first >= 0 && last > first, `missing section: ${start}`);
  return app.slice(first, last);
}

const quoteSrc = [
  section("  // Markdown as one plain line, for quotes:", "  const draftStorage ="),
  section("  const FILE_RE =", "\n"),
  section("  const IMG_EXT =", "\n"),
  section("  const quoteLine = (q, attr = \"\")", "  // One of your messages or Collie's"),
  section("  // Quoting a message: rides along with what you send next", "  function receiptSession("),
  section("  function revealMessageActions(", "  new MutationObserver("),
].join("\n");

function makeEl(id = "", { classes = [], dataset = {}, text = "", parent = null, hidden = false, tag = "DIV" } = {}) {
  const listeners = new Map();
  const children = [];
  const cls = new Set(classes);
  const el = {
    id,
    tagName: tag,
    hidden,
    dataset: { ...dataset },
    value: "",
    textContent: text,
    innerText: text,
    scrollTop: 0,
    parentElement: parent,
    focused: 0,
    children,
    classList: {
      contains: (c) => cls.has(c),
      add: (c) => cls.add(c),
      remove: (c) => cls.delete(c),
      toggle(c) {
        if (cls.delete(c)) return false;
        cls.add(c);
        return true;
      },
    },
    addEventListener(type, cb) {
      listeners.set(type, [...(listeners.get(type) || []), cb]);
    },
    emit(type, ev = {}) {
      for (const cb of listeners.get(type) || []) cb(ev);
    },
    focus() { el.focused++; },
    setSelectionRange() {},
    cloneNode() {
      return {
        innerText: el.innerText,
        textContent: el.textContent,
        querySelectorAll: () => [],
      };
    },
    querySelector(sel) {
      assert.equal(sel, ":scope > .msg");
      return children.find((child) => child.classList.contains("msg")) || null;
    },
    closest(sel) {
      let cur = el;
      while (cur) {
        if (matches(cur, sel)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
  };
  if (parent) parent.children.push(el);
  return el;
}

function matches(el, sel) {
  if (sel.trim() === ":is(#super-thread, #run-thread, #thread, #x-thread) .msg") {
    return el.classList.contains("msg") && !!el.closest("#super-thread, #run-thread, #thread, #x-thread");
  }
  if (sel === ":is(#super-thread, #run-thread) > :is(.say, .mine)") {
    return ["super-thread", "run-thread"].includes(el.parentElement?.id)
      && (el.classList.contains("say") || el.classList.contains("mine"));
  }
  if (sel === ":is(#v-collie, #run-view) :is(.msg[data-time], .say .msg, .mine .msg)") {
    return el.classList.contains("msg") && !!el.closest("#v-collie, #run-view")
      && ("time" in el.dataset || !!el.parentElement?.closest(".say, .mine"));
  }
  for (const raw of sel.split(",").map((s) => s.trim())) {
    if (raw === ".re-btn[data-re]") {
      if (el.classList.contains("re-btn") && el.dataset.re) return true;
      continue;
    }
    if (raw === ".msg img" && el.tagName === "IMG" && el.parentElement?.closest(".msg")) return true;
    if (raw.startsWith("#") && el.id === raw.slice(1)) return true;
    if (raw.startsWith(".") && el.classList.contains(raw.slice(1))) return true;
    if (/^[a-z]+$/i.test(raw) && el.tagName === raw.toUpperCase()) return true;
  }
  return false;
}

function createHarness() {
  const docListeners = new Map();
  let now = 0;
  let nextTimerId = 1;
  const timers = new Map();
  const fakeSetTimeout = (fn, ms) => {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + ms });
    return id;
  };
  const fakeClearTimeout = (id) => timers.delete(id);
  const advance = (ms) => {
    now += ms;
    for (const [id, t] of [...timers.entries()]) {
      if (t.at <= now) {
        timers.delete(id);
        t.fn();
      }
    }
  };

  let selectionText = "";
  let selectionCleared = 0;

  function makeDraftUI(formId, boxId, inputId) {
    const form = makeEl(formId);
    const box = makeEl(boxId, { hidden: true });
    const who = makeEl("", { classes: ["re-who"], parent: box });
    const text = makeEl("", { classes: ["re-t"], parent: box });
    const cancel = makeEl("", { tag: "BUTTON", parent: box });
    const input = makeEl(inputId, { tag: "TEXTAREA" });
    const draft = { reply: null };
    form._selectDraft = () => draft;
    form._saveDraft = () => {};
    return { form, box, who, text, cancel, input, draft };
  }

  const supUI = makeDraftUI("super-composer", "re-draft", "super-input");
  const paneUI = makeDraftUI("composer", "pane-re-draft", "input");
  const extUI = makeDraftUI("x-composer", "x-re-draft", "x-input");
  const runUI = makeDraftUI("run-composer", "run-re-draft", "run-input");

  const bySel = new Map([
    ["#super-composer", supUI.form], ["#re-draft", supUI.box], ["#re-draft button", supUI.cancel], ["#super-input", supUI.input],
    ["#composer", paneUI.form], ["#pane-re-draft", paneUI.box], ["#pane-re-draft button", paneUI.cancel], ["#input", paneUI.input],
    ["#x-composer", extUI.form], ["#x-re-draft", extUI.box], ["#x-re-draft button", extUI.cancel], ["#x-input", extUI.input],
    ["#run-composer", runUI.form], ["#run-re-draft", runUI.box], ["#run-re-draft button", runUI.cancel], ["#run-input", runUI.input],
  ]);

  const entries = [
    { id: "e1", role: "collie", text: "**方案说明**：先出样机再实现" },
    { id: "e2", role: "user", text: "好的，按这个来" },
  ];

  let hitTarget;
  let noHover = true;
  const messages = [];
  const doc = {
    elementFromPoint: () => hitTarget,
    querySelectorAll(sel) {
      assert.equal(sel, ":is(#v-collie, #run-view) .msg.show-time");
      return messages.filter((msg) => msg.classList.contains("show-time"));
    },
    addEventListener(type, cb, options) {
      const capture = options === true || options?.capture === true;
      docListeners.set(type, [...(docListeners.get(type) || []), { cb, capture }]);
    },
    emit(type, ev = {}) {
      hitTarget = ev.hitTarget ?? ev.target;
      const event = {
        isPrimary: true,
        pointerType: "mouse",
        button: 0,
        clientX: 100,
        clientY: 100,
        defaultPrevented: false,
        stopped: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.stopped = true; },
        ...ev,
      };
      const listeners = docListeners.get(type) || [];
      for (const { cb, capture } of listeners) if (capture) cb(event);
      if (!event.stopped) for (const { cb, capture } of listeners) if (!capture) cb(event);
      return event;
    },
  };

  const ctx = vm.createContext({
    $: (sel, root) => {
      if (root) {
        const ui = [supUI, paneUI, extUI, runUI].find((u) => u.box === root);
        if (ui && sel === ".re-who") return ui.who;
        if (ui && sel === ".re-t") return ui.text;
        return null;
      }
      return bySel.get(sel) || null;
    },
    document: doc,
    matchMedia: (query) => {
      assert.equal(query, "(hover: none)");
      return { matches: noHover };
    },
    window: {
      getSelection: () => ({
        toString: () => selectionText,
        removeAllRanges: () => { selectionText = ""; selectionCleared++; },
      }),
    },
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    withImages: (s) => s,
    thumbBtn: (p) => `[thumb:${p}]`,
    fileLinkAttrs: (p) => `data-path="${p}"`,
    chatEntries: () => entries,
    ext: [{ id: "ext1", kind: "codex", name: "Codex Session" }],
    extCur: "ext1",
    current: "w1:p1",
    find: () => ({ pane_id: "w1:p1", kind: "claude", name: "worker-a" }),
    title: (v) => v.name,
  });

  for (const file of ["markdown", "html-selection", "file-quotes"]) {
    vm.runInContext(readFileSync(new URL(`../../web/${file}.js`, import.meta.url), "utf8"), ctx);
    Object.assign(ctx, ctx.window);
  }
  Object.assign(ctx, ctx.window.collieMarkdown);
  ctx.fileQuotes = ctx.window.collieFileQuotes;
  vm.runInContext(
    quoteSrc + "\nglobalThis.exports = { withQuotePrefix, userText, clipQuote, setReply };",
    ctx
  );

  return {
    ctx, doc, advance, supUI, paneUI, extUI, runUI, messages,
    setNoHover(value) { noHover = value; },
    setSelection(s) { selectionText = s; },
    getSelectionCleared: () => selectionCleared,
  };
}

test("long-pressing a Collie or user message quotes directly into composer and focuses input", () => {
  const { doc, advance, supUI } = createHarness();
  const viewer = makeEl("", { classes: ["viewer"] });
  const superThread = makeEl("super-thread", { parent: viewer });
  const collieMsg = makeEl("", { classes: ["msg", "assistant"], dataset: { id: "e1" }, text: "方案说明：先出样机再实现", parent: superThread });
  const userMsg = makeEl("", { classes: ["msg", "user"], dataset: { id: "e2" }, text: "好的，按这个来", parent: superThread });

  // Desktop mouse long-press on Collie message
  doc.emit("pointerdown", { target: collieMsg, pointerType: "mouse", button: 0, clientX: 120, clientY: 200 });
  advance(479);
  assert.equal(supUI.box.hidden, true);
  advance(1);
  assert.equal(supUI.box.hidden, false);
  assert.equal(supUI.who.textContent, "Collie");
  assert.equal(supUI.text.textContent, "方案说明：先出样机再实现");
  assert.equal(supUI.input.focused, 1);
  assert.equal(supUI.draft.reply.entry, "e1");
  // No message highlight class is added
  assert.equal(collieMsg.classList.contains("quote-picking"), false);

  // Trailing click after long-press is suppressed
  doc.emit("pointerup", { target: collieMsg });
  const clickEv = doc.emit("click", { target: collieMsg });
  assert.equal(clickEv.defaultPrevented, true);
  assert.equal(clickEv.stopped, true);

  // Cancel quote via × button
  supUI.cancel.emit("click");
  assert.equal(supUI.box.hidden, true);
  assert.equal(supUI.draft.reply, null);

  // Touch long-press on user's own message quotes with "你" and refocuses on touchend
  doc.emit("pointerdown", { target: userMsg, pointerType: "touch", clientX: 150, clientY: 320 });
  advance(480);
  assert.equal(supUI.box.hidden, false);
  assert.equal(supUI.who.textContent, "你");
  assert.equal(supUI.text.textContent, "好的，按这个来");
  assert.equal(supUI.input.focused, 2);
  const touchEndEv = doc.emit("touchend", { target: userMsg });
  assert.equal(touchEndEv.defaultPrevented, true);
  assert.equal(supUI.input.focused, 3);
});

test("long-pressing an agent session message quotes into pane composer, and read-only ext ignores it", () => {
  const { doc, advance, paneUI, extUI } = createHarness();
  const thread = makeEl("thread", { classes: ["thread"] });
  const agMsg = makeEl("", { classes: ["msg", "assistant"], text: "已完成测试修复", parent: thread });

  doc.emit("pointerdown", { target: agMsg, pointerType: "mouse", clientX: 80, clientY: 140 });
  advance(480);
  assert.equal(paneUI.box.hidden, false);
  assert.equal(paneUI.who.textContent, "Claude");
  assert.equal(paneUI.text.textContent, "已完成测试修复");
  assert.equal(paneUI.input.focused, 1);

  // Read-only external session (#x-composer hidden) does not trigger
  extUI.form.hidden = true;
  const xThread = makeEl("x-thread");
  const xMsg = makeEl("", { classes: ["msg", "assistant"], text: "只读会话内容", parent: xThread });
  doc.emit("pointerdown", { target: xMsg, pointerType: "touch", clientX: 80, clientY: 140 });
  advance(500);
  assert.equal(extUI.box.hidden, true);

  // Writable external session triggers
  extUI.form.hidden = false;
  doc.emit("pointerdown", { target: xMsg, pointerType: "touch", clientX: 80, clientY: 140 });
  advance(480);
  assert.equal(extUI.box.hidden, false);
  assert.equal(extUI.who.textContent, "Codex");
  assert.equal(extUI.input.focused, 1);
});

test("touch quote uses the full chat row and the point between controls", () => {
  const { doc, advance, supUI } = createHarness();
  const thread = makeEl("super-thread");
  const row = makeEl("", { classes: ["say"], parent: thread });
  const msg = makeEl("", { classes: ["msg", "assistant"], dataset: { id: "e1" }, parent: row });
  const avatar = makeEl("", { classes: ["avatar"], parent: row });
  const avatarImage = makeEl("", { tag: "IMG", parent: avatar });
  const thumbs = makeEl("", { classes: ["thumbs"], parent: msg });
  const thumb = makeEl("", { classes: ["thumb"], parent: thumbs });
  const image = makeEl("", { tag: "IMG", parent: msg });
  const opts = makeEl("", { classes: ["reply-opts"], parent: msg });
  const opt = makeEl("", { tag: "BUTTON", classes: ["reply-opt"], parent: opts });
  const mine = makeEl("", { classes: ["mine"], parent: thread });
  makeEl("", { classes: ["msg", "user"], dataset: { id: "e2" }, parent: mine });

  for (const { target, hitTarget, pointerType = "touch", entry } of [
    { target: row, pointerType: "mouse" },
    { target: row, entry: "e1" },
    { target: avatarImage, pointerType: "mouse" },
    { target: avatarImage, entry: "e1" },
    { target: thumb, hitTarget: thumbs, entry: "e1" },
    { target: image },
    { target: opt, hitTarget: opts, entry: "e1" },
    { target: opt },
    { target: mine, pointerType: "mouse" },
    { target: mine, entry: "e2" },
  ]) {
    doc.emit("pointerdown", { target, hitTarget, pointerType });
    advance(480);
    assert.equal(supUI.draft.reply?.entry, entry);
    supUI.cancel.emit("click");
  }
});

test("mobile tap toggles actions across both chat views and leaves interactive targets alone", () => {
  const { doc, messages, setSelection, setNoHover, advance, supUI } = createHarness();
  const view = makeEl("v-collie");
  const thread = makeEl("super-thread", { parent: view });
  const row = makeEl("", { classes: ["say"], parent: thread });
  const avatar = makeEl("", { classes: ["avatar"], parent: row });
  const avatarImage = makeEl("", { tag: "IMG", parent: avatar });
  const msg = makeEl("", { classes: ["msg"], dataset: { id: "e1" }, parent: row });
  const text = makeEl("", { tag: "P", parent: msg });
  const image = makeEl("", { tag: "IMG", parent: msg });
  const link = makeEl("", { tag: "A", parent: msg });
  const button = makeEl("", { tag: "BUTTON", parent: msg });
  const quote = makeEl("", { classes: ["re"], parent: msg });
  const run = makeEl("run-view");
  const runThread = makeEl("run-thread", { parent: run });
  const mine = makeEl("", { classes: ["mine"], parent: runThread });
  const userMsg = makeEl("", { classes: ["msg", "user"], parent: mine });
  const actions = makeEl("", { classes: ["msg-acts"], parent: mine });
  const time = makeEl("", { classes: ["t"], parent: actions });
  messages.push(msg, userMsg);

  const tap = (target, hitTarget = target) => doc.emit("click", { target, hitTarget, detail: 1 });
  const shown = () => messages.filter((m) => m.classList.contains("show-time"));
  for (const target of [text, msg, row, avatarImage]) {
    tap(target);
    assert.deepEqual(shown(), [msg]);
    tap(target);
    assert.deepEqual(shown(), []);
  }
  tap(button, row);
  assert.deepEqual(shown(), [msg]);
  for (const target of [image, link, button, quote]) {
    tap(target);
    assert.deepEqual(shown(), [msg]);
  }

  tap(mine);
  assert.deepEqual(shown(), [userMsg]);
  tap(time);
  assert.deepEqual(shown(), [userMsg]);
  setSelection("selected text");
  tap(mine);
  assert.deepEqual(shown(), [userMsg]);
  setSelection("");
  tap(runThread);
  assert.deepEqual(shown(), []);

  doc.emit("pointerdown", { target: row, pointerType: "touch" });
  advance(480);
  doc.emit("pointerup", { target: row });
  assert.equal(tap(row).stopped, true);
  assert.equal(supUI.draft.reply.entry, "e1");
  assert.deepEqual(shown(), []);

  setNoHover(false);
  tap(text);
  assert.deepEqual(shown(), []);
});

test("opening actions scrolls only when the buttons fall outside the chat viewer", () => {
  const { doc, messages } = createHarness();
  const view = makeEl("v-collie");
  const viewer = makeEl("", { classes: ["viewer"], parent: view });
  const thread = makeEl("super-thread", { parent: viewer });
  const row = makeEl("", { classes: ["say"], parent: thread });
  const msg = makeEl("", { classes: ["msg"], parent: row });
  messages.push(msg);
  viewer.getBoundingClientRect = () => ({ top: 50, bottom: 600 });
  let buttonBounds;
  row.querySelector = () => ({ getBoundingClientRect: () => buttonBounds });
  const tap = () => doc.emit("click", { target: msg, detail: 1 });

  viewer.scrollTop = 100;
  for (const [top, bottom, expected] of [[610, 636, 144], [574, 600, 144], [40, 66, 126]]) {
    buttonBounds = { top, bottom };
    tap();
    assert.equal(viewer.scrollTop, expected);
    tap();
    assert.equal(viewer.scrollTop, expected);
  }
});

test("conflict guards: drag selection, scroll, interactive elements, active selection, and inbox do not trigger", () => {
  const { doc, advance, supUI, setSelection } = createHarness();
  const viewer = makeEl("", { classes: ["viewer"] });
  const superThread = makeEl("super-thread", { parent: viewer });
  const msg = makeEl("", { classes: ["msg", "assistant"], dataset: { id: "e1" }, text: "正文消息", parent: superThread });
  const thumb = makeEl("", { classes: ["thumb"], parent: msg });
  const link = makeEl("", { tag: "A", parent: msg });
  const inbox = makeEl("inbox-detail");
  const inboxMsg = makeEl("", { classes: ["msg", "assistant"], text: "飞书消息", parent: inbox });

  // 1) Mouse drag > 6px cancels long-press (preserves text selection)
  doc.emit("pointerdown", { target: msg, pointerType: "mouse", clientX: 100, clientY: 100 });
  doc.emit("pointermove", { target: msg, pointerType: "mouse", clientX: 112, clientY: 100 });
  advance(500);
  assert.equal(supUI.box.hidden, true);

  // 2) Thread scroll > 8px cancels long-press; <= 8px jitter does not
  viewer.scrollTop = 100;
  doc.emit("pointerdown", { target: msg, pointerType: "touch", clientX: 100, clientY: 100 });
  viewer.scrollTop = 120;
  doc.emit("scroll", { target: viewer });
  advance(500);
  assert.equal(supUI.box.hidden, true);

  // 3) Interactive / media elements are ignored
  for (const target of [thumb, link, inboxMsg]) {
    doc.emit("pointerdown", { target, pointerType: "touch", clientX: 100, clientY: 100 });
    advance(500);
    assert.equal(supUI.box.hidden, true);
  }

  // 4) Pre-existing text selection prevents triggering
  setSelection("selected text");
  doc.emit("pointerdown", { target: msg, pointerType: "mouse", clientX: 100, clientY: 100 });
  advance(500);
  assert.equal(supUI.box.hidden, true);
  setSelection("");

  // 5) Existing hover .re-btn button still works alongside long-press
  const reBtn = makeEl("", { classes: ["re-btn"], dataset: { re: "e1" }, tag: "BUTTON", parent: msg });
  doc.emit("click", { target: reBtn });
  assert.equal(supUI.box.hidden, false);
  assert.equal(supUI.draft.reply.entry, "e1");
});

test("agent quote prefix formats cleanly and userText renders it as a quote block", () => {
  const { ctx } = createHarness();
  const { withQuotePrefix, userText } = ctx.exports;
  const longText = "第一行 **加粗** " + "字".repeat(200);
  const formatted = withQuotePrefix("按这个改动实现", { who: "Claude", text: longText });
  assert.match(formatted, /^> 引用 Claude：第一行 加粗 字+…\n\n按这个改动实现$/);

  const html = userText(formatted);
  assert.match(html, /^<div class="re"\s+title="[^"]+"><span class="re-who">Claude<\/span>第一行 加粗 /);
  assert.ok(html.endsWith("按这个改动实现"));
  assert.doesNotMatch(html, /&gt; 引用/);
});

test("user messages link bare web URLs while retaining plain text and file links", () => {
  const { ctx } = createHarness();
  const url = "https://example.test/docs/a.md?x=1&amp;y=2";
  const html = ctx.exports.userText(`**见** (https://example.test/docs/a.md?x=1&y=2)。\n<b> /tmp/docs/a.md`);
  assert.equal(html, `**见** (<a class="url" href="${url}" target="_blank" rel="noopener noreferrer" title="${url}">${url}</a>)。\n&lt;b&gt; <a data-path="/tmp/docs/a.md">/tmp/docs/a.md</a>`);
});
