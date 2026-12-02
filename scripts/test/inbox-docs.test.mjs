import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

test("document redraws release the previous observer and scroll handler and mount the next card once", async () => {
  const handlers = new Map(), liveObservers = new Set();
  const window = { collieMarkdown: { esc: (text) => String(text ?? "") }, collieIcons: { svg: () => "" } };
  let current, focused;
  class Editor {
    attributes = [{ name: "data-doc-input", value: "" }];
    focus() { focused = this; }
    setSelectionRange(start, end) {
      this.selectionStart = start;
      this.selectionEnd = end;
    }
  }
  function card() {
    const scroller = {
      scrollTop: 0,
      listeners: new Set(),
      querySelector: () => ({}),
      addEventListener(type, handler) { assert.equal(type, "scroll"); this.listeners.add(handler); },
      removeEventListener(type, handler) { assert.equal(type, "scroll"); this.listeners.delete(handler); },
    };
    const editor = new Editor();
    const context = { open: false, setAttribute() { this.open = true; } };
    return {
      scroller, editor, context,
      dataset: { docCard: "doc:example" },
      querySelector(selector) {
        if (selector === ".doc-scroll") return scroller;
        if (selector === '[data-doc-input=""]') return editor;
        if (selector === ".doc-context" || (selector === ".doc-context[open]" && context.open)) return context;
        if (selector === '[data-doc-mode][aria-pressed="true"]') {
          return { focus: () => { this.focused = true; } };
        }
        return null;
      },
      replaceWith(next) { current = next; },
      contains: (node) => node === editor,
    };
  }
  const detail = {
    conv: { id: "doc:example", name: "Notes" },
    msgs: [{ id: "row", doc_notice: { id: "notice", unread: true, comment_id: "thread" } }],
    doc: { url: "https://example.test/doc", result: { comments: [{ id: "thread", replies: [{ id: "reply", text: "Comment" }] }] } },
  };
  const document = {
    get activeElement() { return focused; },
    querySelector: () => current,
    addEventListener: (type, handler) => handlers.set(type, handler),
    createElement: () => ({
      set innerHTML(html) {
        const next = html ? card() : null;
        this.content = {
          firstElementChild: next,
          querySelector: (selector) => selector === ".doc-card" ? next : null,
        };
      },
    }),
  };
  const context = vm.createContext({
    window, document, URL, CSS: { escape: String }, HTMLTextAreaElement: Editor,
    IntersectionObserver: class {
      observe() { liveObservers.add(this); }
      disconnect() { liveObservers.delete(this); }
    },
  });
  for (const file of ["inbox-docs.js", "inbox-history.js"]) {
    vm.runInContext(readFileSync(new URL("../../web/" + file, import.meta.url), "utf8"), context);
  }
  const docs = window.collieInboxDocs, history = window.collieInboxHistory;
  const root = {
    querySelector: (selector) => selector === ".doc-card" ? current : null,
    replaceChildren(next) { current = next.firstElementChild; },
  };
  history.patchList(root, docs.render(detail));
  docs.bind();
  const checkMounted = () => {
    docs.mount(current);
    assert.equal(current.scroller.listeners.size, 1);
    assert.equal(liveObservers.size, 1);
  };
  checkMounted();
  current.scroller.scrollTop = 24;
  for (const listener of current.scroller.listeners) listener();
  for (const mode of ["ai", "direct", "collie"]) {
    const previous = current;
    const button = { dataset: { docMode: mode }, closest: () => current };
    await handlers.get("click")({ target: { closest: () => button } });
    assert.notEqual(current, previous);
    assert.equal(previous.scroller.listeners.size, 0);
    assert.equal(current.scroller.scrollTop, 24);
    assert.equal(current.focused, true);
    checkMounted();
  }
  const beforePrefill = current;
  assert.equal(docs.prefill(detail, "Draft"), true);
  assert.equal(beforePrefill.scroller.listeners.size, 0);
  checkMounted();
  const beforePatch = current;
  beforePatch.editor.focus();
  beforePatch.editor.setSelectionRange(1, 3);
  beforePatch.context.open = true;
  history.patchDetail(root, docs.render(detail), true);
  assert.equal(beforePatch.scroller.listeners.size, 0);
  assert.equal(focused, current.editor);
  assert.deepEqual([focused.selectionStart, focused.selectionEnd], [1, 3]);
  assert.equal(current.context.open, true);
  checkMounted();
  const beforeClose = current;
  history.patchDetail(root, "", false);
  assert.equal(beforeClose.scroller.listeners.size, 0);
  assert.equal(liveObservers.size, 0);
});

test("document discussions render safe links, reply counts and authorization controls", () => {
  const escape = (value) => String(value ?? "").replace(/[&<>"']/g, (c) =>
    ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
  const window = { collieMarkdown: { esc: escape }, collieIcons: { svg: () => "" } };
  vm.runInNewContext(readFileSync(new URL("../../web/inbox-docs.js", import.meta.url), "utf8"), { window, URL, TypeError });
  const render = window.collieInboxDocs.render;
  const conv = { id: "doc:example-rich", name: "示例文档 <草稿>" };
  const url = "https://example.test/wiki/file?view=full";
  const msgs = [
    { id: "notice-1", text: "第一条评论摘要", doc_notice: { id: "notice-1", kind: "comment" } },
    { id: "notice-2", text: "后续回复摘要", doc_notice: { id: "notice-2", kind: "reply" } },
  ];
  const authorized = { status: "ok", comments: [{
    id: "thread", quote: "批注原文", block: "example_block", next: "page",
    context: ["前一段原文"],
    replies: [
      { id: "root", author: "示例作者", text: "请查阅说明", parts: [
        { text: "请查阅\n" }, { text: "<说明>", url: "http://example.test/docx/reference" },
        { text: "失效链接", url: "javascript:alert(1)" }, { text: "无协议链接", url: "//example.test" },
      ] },
      { id: "second", text: "已补充", at_me: true },
    ],
  }, { id: "whole", whole: true, title: "另一条讨论", replies: [] }] };
  const html = render({ conv, msgs, doc: { url, result: authorized } });
  assert.match(html, /示例文档 &lt;草稿&gt;/);
  assert.match(html, /href="https:\/\/example.test\/wiki\/file\?view=full"/);
  assert.match(html, /href="https:\/\/example.test\/wiki\/file\?view=full#example_block"/);
  assert.match(html, /href="http:\/\/example.test\/docx\/reference"[^>]*>&lt;说明&gt;<\/a>/);
  assert.match(html, /请查阅\n/);
  assert.doesNotMatch(html, /href="(?:javascript:|\/\/)/);
  for (const text of ["批注原文", "前一段原文", "1+ 条回复", "另一条讨论", "加载更多回复", "@你", "已补充"]) {
    assert.ok(html.includes(text), text);
  }
  const result = { status: "oauth_required" };
  const setup = render({ conv, msgs, doc: { url, result } });
  assert.match(setup, /href="#\/auto\/hooks\/ext\/larkx"/);
  assert.match(setup, /第一条评论摘要/);
  assert.match(setup, /后续回复摘要/);
  assert.match(setup, /href="https:\/\/example.test\/wiki\/file\?view=full"/);
  assert.doesNotMatch(setup, /#example_block|前一段原文/);
  const connect = render({ conv, msgs, doc: { url, result, can_authorize: true } });
  assert.match(connect, /data-doc-action="authorize"/);
});
