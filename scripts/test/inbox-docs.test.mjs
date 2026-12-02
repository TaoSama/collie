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
