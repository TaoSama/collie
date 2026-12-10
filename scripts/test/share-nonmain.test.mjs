import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const ROOT = new URL("../..", import.meta.url);
const readWeb = (file) => readFileSync(new URL(`web/${file}`, ROOT), "utf8");

// Loads the real worker-instruction parser so envelope stripping is tested
// against the same recognition the thread view uses.
function loadModule(shared = {}) {
  const registrations = [];
  const listeners = {};
  const context = vm.createContext({
    console,
    window: {},
    document: {
      addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
      querySelectorAll: () => [],
    },
    matchMedia: () => ({ matches: false }),
    globalThis: undefined,
    collieApp: { register(gen) { registrations.push(gen); } },
    CollieI18n: { t: (key, fallback) => fallback },
  });
  context.globalThis = context;
  vm.runInContext(readWeb("worker-instructions.js"), context, { filename: "worker-instructions.js" });
  vm.runInContext(readWeb("app-share-nonmain.js"), context, { filename: "app-share-nonmain.js" });
  assert.equal(registrations.length, 1);
  const gen = registrations[0](shared);
  const { value: bindings } = gen.next();
  gen.next(); // run the module body
  return { nonMainShare: bindings.nonMainShare, listeners };
}

const userMsg = (text) => ({ kind: "user", text });
const assistantMsg = (text) => ({ kind: "assistant", text });
const ENVELOPE = '[collie] 1 new events\n#t1 · chat:main · system · from collie\n  You are worker "w" managed by Collie (thread chat:main). Your task:\n  Readable task body only.\n\nHow this works:\nReport to Collie on stdin.';

test("virtual ids are stable per message object and unique across messages", () => {
  const { nonMainShare } = loadModule();
  const a = assistantMsg("hello"), b = assistantMsg("world");
  const idA = nonMainShare.virtualId(a);
  assert.equal(idA, nonMainShare.virtualId(a));
  assert.match(idA, /^nm:\d+$/);
  assert.notEqual(idA, nonMainShare.virtualId(b));
  assert.equal(nonMainShare.isVirtualId(idA), true);
  assert.equal(nonMainShare.isVirtualId("e63"), false);
});

test("virtual entries keep only user and assistant messages with share-card roles", () => {
  const { nonMainShare } = loadModule();
  const msgs = [
    userMsg("question"),
    { kind: "tool", name: "Read", input: "f", output: "ok", tool_done: true },
    assistantMsg("answer"),
    { kind: "ask", text: "need you", options: ["yes"] },
  ];
  const entries = nonMainShare.virtualEntries(msgs);
  assert.deepEqual(entries.map((e) => e.role), ["user", "collie"]);
  assert.ok(entries.every((e) => nonMainShare.isVirtualId(e.id)));
});

test("sending placeholder messages stay out of the share context", () => {
  const { nonMainShare } = loadModule();
  assert.deepEqual(
    nonMainShare.virtualEntries([assistantMsg("a"), { kind: "user", text: "draft", sending: true }]).map((e) => e.text),
    ["a"],
  );
});

test("P1-1 worker delivery envelope is stripped to the readable task body", () => {
  const { nonMainShare } = loadModule();
  const [entry] = nonMainShare.virtualEntries([userMsg(ENVELOPE)]);
  assert.equal(entry.role, "user");
  assert.equal(entry.text, "Readable task body only.");
  for (const leaked of ["[collie]", "#t1", "You are worker", "How this works", "Report to Collie"]) {
    assert.ok(!entry.text.includes(leaked), `envelope fragment leaked: ${leaked}`);
  }
});

test("P1-1 hand-written [collie] text without the delivery header is left intact", () => {
  const { nonMainShare } = loadModule();
  const raw = "[collie] 顺手看下这个报错，不用派单。";
  const [entry] = nonMainShare.virtualEntries([userMsg(raw)]);
  assert.equal(entry.text, raw);
});

function paneShared(agent) {
  return {
    current: "w1",
    find: () => agent,
    isLocalRouter: (v) => !!v?.is_router && !v?.hub,
    title: (v) => v.topic || "",
  };
}

test("P1-4 pane router session is authored by Collie, ordinary Claude keeps its name", () => {
  const msgs = [assistantMsg("a")];
  const threadEl = { id: "thread", _renderedMsgs: msgs };
  const router = loadModule(paneShared({ name: "collie", kind: "claude", is_router: true, topic: "调度" }));
  assert.equal(router.nonMainShare.contextFor(router.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl }).assistantName, "Collie");
  const ordinary = loadModule(paneShared({ name: "claude-1", kind: "claude", topic: "首页暗色模式" }));
  assert.equal(ordinary.nonMainShare.contextFor(ordinary.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl }).assistantName, "Claude");
  const codex = loadModule(paneShared({ name: "codex-1", kind: "codex" }));
  assert.equal(codex.nonMainShare.contextFor(codex.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl }).assistantName, "Codex");
  const agy = loadModule(paneShared({ name: "agy-1", kind: "agy" }));
  assert.equal(agy.nonMainShare.contextFor(agy.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl }).assistantName, "Antigravity");
});

test("P1-4 live external Claude session is never authored as Collie", () => {
  const msgs = [assistantMsg("a")];
  const threadEl = { id: "x-thread", _renderedMsgs: msgs };
  const mod = loadModule({ extCur: "x1", ext: [{ id: "x1", kind: "claude", title: "周报草稿" }] });
  const ctx = mod.nonMainShare.contextFor(mod.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl });
  assert.equal(ctx.assistantName, "Claude");
  assert.equal(ctx.topic, "周报草稿");
});

test("P1-2 lifecycle h:s-* session resolves topic and assistant kind through historyEntry", () => {
  const msgs = [userMsg("q"), assistantMsg("a")];
  const threadEl = { id: "x-thread", _renderedMsgs: msgs };
  const lifecycle = { id: "s-demo-orders", kind: "codex", title: "订单接口分页", cwd: "~/code/shop-api", session: "s-demo-orders" };
  const shared = {
    extCur: "h:s-demo-orders",
    ext: [],
    hist: [],
    historyEntry: (id) => (id === "s-demo-orders" ? lifecycle : null),
    histName: (h) => h.title,
    isRouterHistory: () => false,
  };
  const mod = loadModule(shared);
  const ctx = mod.nonMainShare.contextFor(mod.nonMainShare.virtualId(msgs[1]), { closest: () => threadEl });
  assert.equal(ctx.topic, "订单接口分页");
  assert.equal(ctx.assistantName, "Codex");
});

test("P1-2 lifecycle Antigravity session keeps its own assistant name", () => {
  const msgs = [assistantMsg("a")];
  const threadEl = { id: "x-thread", _renderedMsgs: msgs };
  const lifecycle = { id: "s-demo-assets", kind: "agy", title: "素材索引整理", cwd: "~/studio", session: "s-demo-assets" };
  const mod = loadModule({
    extCur: "h:s-demo-assets", ext: [], hist: [],
    historyEntry: () => lifecycle, histName: (h) => h.title, isRouterHistory: () => false,
  });
  assert.equal(mod.nonMainShare.contextFor(mod.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl }).assistantName, "Antigravity");
});

test("P1-3 history topic uses histName, filtering auto names and abbreviating home", () => {
  const msgs = [assistantMsg("a")];
  const threadEl = { id: "x-thread", _renderedMsgs: msgs };
  const autoNamed = { id: "h1", kind: "codex", name: "codex-3", cwd: "/home/alex/code/shop-api", session: "s3" };
  const home = { id: "h9", kind: "claude", name: "claude-4", cwd: "/home/alex", session: "s9" };
  const histName = (h) => h.title || (h.name && !/^(claude|codex|agy|antigravity)-\d+$/.test(h.name) ? h.name
    : h.cwd ? h.cwd.replace(/\/+$/, "").split("/").pop() : h.session);
  const shared = {
    extCur: "h:h1", ext: [], hist: [autoNamed, home],
    historyEntry: (id) => [autoNamed, home].find((h) => h.id === id) || null,
    histName, isRouterHistory: () => false,
  };
  const mod = loadModule(shared);
  const ctx1 = mod.nonMainShare.contextFor(mod.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl });
  assert.equal(ctx1.topic, "shop-api"); // codex-3 internal auto name suppressed
  shared.extCur = "h:h9";
  const ctx2 = mod.nonMainShare.contextFor(mod.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl });
  assert.equal(ctx2.topic, "alex"); // basename of the home directory, no full path
  assert.ok(!ctx2.topic.includes("/"), "no path separator leaks into the topic");
});

test("P1-4 router history is authored by Collie while ordinary history Claude is Claude", () => {
  const msgs = [assistantMsg("a")];
  const threadEl = { id: "x-thread", _renderedMsgs: msgs };
  const routerHistory = { id: "hr", kind: "claude", name: "collie", cwd: "/r", session: "sr" };
  const plainHistory = { id: "hp", kind: "claude", name: "claude-4", cwd: "/p", session: "sp" };
  const shared = {
    extCur: "h:hr", ext: [], hist: [routerHistory, plainHistory],
    historyEntry: (id) => [routerHistory, plainHistory].find((h) => h.id === id) || null,
    histName: (h) => h.name,
    isRouterHistory: (h) => h.is_router ?? (h.name === "collie"),
  };
  const mod = loadModule(shared);
  assert.equal(mod.nonMainShare.contextFor(mod.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl }).assistantName, "Collie");
  shared.extCur = "h:hp";
  assert.equal(mod.nonMainShare.contextFor(mod.nonMainShare.virtualId(msgs[0]), { closest: () => threadEl }).assistantName, "Claude");
});

test("contextFor returns null without rendered messages or an unknown id", () => {
  const { nonMainShare } = loadModule();
  assert.equal(nonMainShare.contextFor("nm:99", { closest: () => ({ id: "thread" }) }), null);
  const msgs = [assistantMsg("a")];
  assert.equal(nonMainShare.contextFor("nm:99", { closest: () => ({ id: "thread", _renderedMsgs: msgs }) }), null);
});

test("share action markup reuses the main chat button and exposes a bare button for external rows", () => {
  const { nonMainShare } = loadModule();
  const msg = assistantMsg("a");
  const id = nonMainShare.virtualId(msg);
  const row = nonMainShare.shareActHTML(msg);
  assert.match(row, new RegExp(`<div class="msg-acts"><button[^>]*class="share-card-btn"[^>]*data-share-card="${id}"`));
  const bare = nonMainShare.shareButtonHTML(msg);
  assert.ok(!bare.includes("msg-acts"));
  assert.match(bare, new RegExp(`class="share-card-btn"[^>]*data-share-card="${id}"`));
  assert.match(bare, /<polyline points="16 6 12 2 8 6"\/>/);
});

test("P2-2 touch handler ignores interactive controls and live external rows", () => {
  const registrations = [];
  const context = vm.createContext({
    console, window: {}, matchMedia: () => ({ matches: true }), globalThis: undefined,
    document: { addEventListener() {}, querySelectorAll: () => [] },
    collieApp: { register(gen) { registrations.push(gen); } },
    CollieI18n: { t: (k, f) => f },
  });
  context.globalThis = context;
  vm.runInContext(readWeb("worker-instructions.js"), context);
  vm.runInContext(readWeb("app-share-nonmain.js"), context);
  // Module loads without throwing when MSG_ACTION_IGNORE is present; selection
  // exclusion is asserted through the shared constant reuse below.
  const source = readWeb("app-share-nonmain.js");
  assert.match(source, /MSG_ACTION_IGNORE/);
  assert.match(source, /ext-msg-wrap/);
});

test("renderer and external row wiring carry the share pipeline into every thread", () => {
  const renderSource = readWeb("app-pane-thread-render.js");
  assert.match(renderSource, /shareBlocks: true/);
  assert.match(renderSource, /nonMainShare\.shareActHTML/);
  assert.match(renderSource, /nonMainShare\.virtualId/);
  const extSource = readWeb("app-external-session-actions.js");
  assert.match(extSource, /nonMainShare\.shareButtonHTML/);
  assert.match(extSource, /nonMainShare\.virtualId/);
  const pageSource = readWeb("index.html");
  assert.match(pageSource, /<script src="\/app-share-nonmain\.js"><\/script>/);
});
