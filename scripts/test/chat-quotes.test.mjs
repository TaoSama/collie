import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const context = vm.createContext({ window: {} });
for (const file of ["markdown", "html-selection", "file-quotes", "chat-quotes"]) {
  vm.runInContext(readFileSync(new URL(`../../web/${file}.js`, import.meta.url), "utf8"), context);
  Object.assign(context, context.window);
}
const { selectionIn, textAtPoint, MAX_TEXT } = context.collieChatQuotes;
const { format, renderSent, fileKey } = context.collieFileQuotes;
const messageQuote = { kind: "message", who: "Collie", entry: "e12", thread: "collie", at: "2026-12-01T10:00:00Z", text: "first\n\n```js\n<script>alert(1)</script>\n```", note: "" };
const fileQuote = { node: "hub", machine: "", path: "/project/report.md", a: 1, b: 2, version: "abcdef1", at: "2026-12-01T10:00:00Z", text: "file snippet", note: "check" };

function selection({ text = " selected\ntext ", cross = false, outside = false, ignoredStart = false, ignoredEnd = false, controls = false, count = 1, collapsed = false } = {}) {
  const thread = {};
  const message = { closest: () => outside ? null : thread };
  const endpoint = (other, ignored) => ({ nodeType: 1, closest: (sel) => sel === ".msg" ? other ? {} : message : ignored ? {} : null });
  const range = { startContainer: { nodeType: 3, parentElement: endpoint(false, ignoredStart) }, endContainer: endpoint(cross, ignoredEnd),
    cloneContents: () => ({ querySelector: () => controls ? {} : null }), cloneRange() { return this; } };
  return { rangeCount: count, isCollapsed: collapsed, getRangeAt: () => range, toString: () => text };
}

test("extracts one message's multiline rendered text and bounds long Unicode selections", () => {
  assert.equal(selectionIn(selection()).text, "selected\ntext");
  const result = selectionIn(selection({ text: "x".repeat(MAX_TEXT - 1) + "😀" }));
  assert.equal(result.text, "x".repeat(MAX_TEXT - 1) + "\n[选区过长，已截断]");
});

test("ignores inputs, control content, outside threads, multiple ranges, and cross-message selections", () => {
  for (const options of [{ cross: true }, { outside: true }, { ignoredStart: true }, { ignoredEnd: true }, { controls: true }, { count: 0 }, { count: 2 }, { collapsed: true }, { text: " \n " }]) {
    assert.equal(selectionIn(selection(options)), null, JSON.stringify(options));
  }
  assert.equal(selectionIn(null), null);
});

test("touch hit testing distinguishes a text glyph from nearby whitespace and other targets", () => {
  let start, end;
  const node = { nodeType: 3, textContent: "text" }, range = { setStart(_, at) { start = at; }, setEnd(_, at) { end = at; }, getClientRects: () => [{ left: 10, right: 20, top: 10, bottom: 20 }] };
  context.document = { caretPositionFromPoint: () => ({ offsetNode: node, offset: 0 }), createRange: () => range };
  assert.equal(textAtPoint({ contains: () => true }, 15, 15), true);
  assert.equal(textAtPoint({ contains: () => true }, 25, 15), false);
  context.document.caretPositionFromPoint = () => ({ offsetNode: node, offset: 1 });
  assert.equal(textAtPoint({ contains: () => true }, 15, 15), true);
  assert.deepEqual([start, end], [0, 2], "include both sides of the nearest caret");
  assert.equal(textAtPoint({ contains: () => false }, 15, 15), false);
  context.document = { caretRangeFromPoint: () => ({ startContainer: node, startOffset: 4 }), createRange: () => range };
  assert.equal(textAtPoint({ contains: () => true }, 15, 15), true);
});

test("interleaved file and message quotes round-trip with multiline and optional notes and trailing attachments", () => {
  const quotes = [messageQuote, fileQuote, { ...messageQuote, entry: "e13", note: "first opinion\nsecond opinion" }];
  const body = "overall reply\n\n附件：\n/uploads/readme.txt";
  const text = format(quotes, body);
  assert.match(text, /^\[引用 1\] 对话消息 · {"who":"Collie","entry":"e12","thread":"collie","at":/);
  assert.match(text, /\[引用 2\] hub:\/project\/report.md/);
  assert.match(text, /> ```js\n> <script>alert\(1\)<\/script>\n> ```/);
  const rendered = renderSent(text);
  assert.equal(rendered.text, body);
  assert.equal((rendered.html.match(/class="re"/g) || []).length, 3);
  assert.match(rendered.html, /对话 · Collie · 消息 #e12/);
  assert.match(rendered.html, /first opinion\nsecond opinion/);
  assert.doesNotMatch(rendered.html, /<script>/);
  assert.equal(fileKey(messageQuote), null);
  assert.notEqual(fileKey(fileQuote), null);
});

test("message-only quotes without opinions and empty body render compact cards", () => {
  const rendered = renderSent(format([messageQuote, { ...messageQuote, who: "你", entry: "" }]));
  assert.equal(rendered.text, "");
  assert.equal((rendered.html.match(/class="re"/g) || []).length, 2);
  assert.doesNotMatch(rendered.html, /class="q-r"/);
});

test("escapes source metadata, selection and opinion; malformed headers remain literal text", () => {
  const q = { ...messageQuote, who: '<img src=x onerror="bad()">', entry: '\"><script>', thread: "run:sample", text: '<a href="javascript:bad()">text</a>\n[引用 2] fake', note: '<svg onload="bad()">' };
  const rendered = renderSent(format([q], "tail"));
  assert.equal(rendered.text, "tail");
  assert.doesNotMatch(rendered.html, /<(?:img|script|svg|a)\b/);
  assert.match(rendered.html, /&lt;svg/);
  for (const text of ['[引用 1] 对话消息 · broken\n> text', '[引用 1] 对话消息 · null\n> text', '[引用 1] 对话消息 · {}\n> text', '[引用 1] 对话消息 · {"who":"A","entry":"","thread":"collie","at":""}\nno excerpt']) {
    assert.equal(renderSent(text).text, text);
    assert.equal(renderSent(text).html, "");
  }
});

function wiring() {
  let options, current = 'collie', refreshed = 0;
  const draft = { quotes: [], reply: { entry: 'e9' }, loading: null, writing: Promise.resolve() };
  const form = { hidden: false, getClientRects: () => [{}], _selectDraft: () => draft, _refreshQuotes: () => { refreshed++; } };
  let initializer;
  const state = { $: () => form, feedbackContext: () => current, chatEntries: () => [{ id: 'e12', at: '2026-12-01T10:00:00Z' }], ico: () => '', copyText: async () => true, toast() {}, draftsSignedOut: false };
  const ctx = vm.createContext({ window: { collieChatQuotes: { bindSelection: (opts) => { options = opts; } } },
    collieApp: { register(init) { initializer = init(state); } }, crypto: { getRandomValues: (a) => a.fill(1) }, Uint32Array });
  vm.runInContext(readFileSync(new URL('../../web/app-chat-selection-quotes.js', import.meta.url), 'utf8'), ctx);
  initializer.next(); initializer.next();
  const message = { dataset: { id: 'e12' }, classList: { contains: () => false }, closest: () => ({ id: 'super-thread', querySelectorAll: () => [message] }) };
  return { options, draft, form, message, state, setContext: (id) => { current = id; }, refreshed: () => refreshed };
}

test('source wiring pins the originating draft and preserves existing quotes and whole-message reply', async () => {
  const { options, draft, message, refreshed } = wiring();
  draft.quotes.push({ ...fileQuote, id: 'file' });
  const target = options.source(message);
  assert.equal(target.quote.entry, 'e12');
  assert.equal(target.quote.anchor, '第 1 条消息');
  await options.add({ ...messageQuote }, target);
  assert.equal(draft.quotes.length, 2);
  assert.equal(draft.reply.entry, 'e9');
  assert.equal(refreshed(), 1);
});

test('read-only or hidden composers refuse quotes and a pending addition cannot leak into a different conversation', async () => {
  const { options, draft, form, message, setContext, state } = wiring();
  form.hidden = true;
  assert.equal(options.source(message), null);
  form.hidden = false;
  const target = options.source(message);
  let ready;
  draft.loading = new Promise(resolve => { ready = resolve; });
  const pending = options.add({ ...messageQuote }, target);
  setContext('run:other');
  ready();
  await pending;
  assert.equal(draft.quotes.length, 0);
  setContext('collie');
  state.draftsSignedOut = true;
  await options.add({ ...messageQuote }, target);
  assert.equal(draft.quotes.length, 0);
});

test('demo ships the same selection logic, integration, and shared quote renderer as the app', () => {
  for (const file of ['chat-quotes.js', 'app-chat-selection-quotes.js', 'file-quotes.js', 'file-quotes.css']) {
    const app = readFileSync(new URL(`../../web/${file}`, import.meta.url), 'utf8');
    const demo = readFileSync(new URL(`../../docs/demo/${file}`, import.meta.url), 'utf8');
    assert.equal(demo, app, file);
  }
  for (const dir of ['web', 'docs/demo']) {
    const html = readFileSync(new URL(`../../${dir}/index.html`, import.meta.url), 'utf8');
    assert.match(html, /<script src="\/?chat-quotes.js"><\/script>/);
    assert.match(html, /<script src="\/?app-chat-selection-quotes.js"><\/script>/);
  }
});
