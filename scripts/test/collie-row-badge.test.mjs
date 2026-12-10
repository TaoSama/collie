import { readAppSource } from "./app-source.cjs";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import vm from "node:vm";

const ROOT = join(import.meta.dirname, "../..");
const shellSrc = readFileSync(join(ROOT, "web/shell-views.js"), "utf8");
const layoutCss = readFileSync(join(ROOT, "web/app-layout.css"), "utf8");
const appSrc = readAppSource();

const sidebarBadgeSlice = (() => {
  const start = appSrc.indexOf("  const NAV_BADGE_CAP = ");
  const end = appSrc.indexOf("  // A column edge dragged", start);
  assert.ok(start >= 0 && end > start, "expected sidebar badge + renderSide block");
  return appSrc.slice(start, end);
})();

function makeClassList() {
  const set = new Set();
  return {
    add: (...xs) => xs.forEach((x) => set.add(x)),
    remove: (...xs) => xs.forEach((x) => set.delete(x)),
    toggle: (x, force) => {
      const next = force === undefined ? !set.has(x) : !!force;
      if (next) set.add(x); else set.delete(x);
      return next;
    },
    contains: (x) => set.has(x),
  };
}

function makeNode(id = "") {
  const listeners = new Map();
  const attrs = new Map();
  return {
    id,
    hidden: true,
    textContent: "",
    innerHTML: "",
    title: "",
    className: "",
    classList: makeClassList(),
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    emit(type, ev = {}) {
      for (const fn of listeners.get(type) || []) fn(ev);
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); },
    getAttribute(k) { return attrs.get(k) ?? null; },
  };
}

function createFixture({ touch = false, pending = [], queued = 0, queuedRouter = 0, status = "working" } = {}) {
  const nodes = new Map();
  const $ = (sel) => {
    if (!nodes.has(sel)) nodes.set(sel, makeNode(sel.startsWith("#") ? sel.slice(1) : ""));
    return nodes.get(sel);
  };
  const doc = makeNode("document");
  doc.title = "Duomu";
  const timers = new Map();
  let nextTimerId = 1;
  let pendingItems = pending;
  const sup = {
    router: { status },
    workers: [],
    queued,
    queued_router: queuedRouter,
    follow: null,
  };
  const ctx = {
    $,
    document: doc,
    touchMQ: { matches: touch },
    esc: (v) => String(v ?? ""),
    state: { agents: [], machines: [{ id: "", name: "hub", local: true, online: true }], ok: true },
    localState: { ready: true },
    initialPaneState: { ready: false },
    view: "collie",
    sup,
    mutedAsksLocal: new Set(),
    localMachineLabel: () => "本机",
    collieStatus: (s) => (s === "working" ? "在想…" : "空闲"),
    quietRouterBackground: () => false,
    activeWorkerSummary: () => "",
    collieDot: (s) => s || "asleep",
    activePending: () => pendingItems,
    renderSessions() {},
    whenShort: () => "09:00",
    setTimeout(fn, ms) {
      const id = nextTimerId++;
      timers.set(id, { fn, ms });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
    Math,
    Number,
    String,
    globalThis: {},
  };
  ctx.globalThis = ctx;
  vm.runInNewContext(sidebarBadgeSlice, ctx);
  return {
    ctx,
    doc,
    sup,
    setPending: (items) => { pendingItems = items; },
    node: $,
    pendingEl: $("#nav-pending"),
    queueEl: $("#nav-queue"),
    dotEl: $("#nav-collie-dot"),
    rowEl: $("#nav-collie"),
    tipEl: $("#nav-collie-tip"),
    render: () => ctx.renderSide(),
    fireTimers() {
      const list = [...timers.entries()];
      timers.clear();
      for (const [, t] of list) t.fn();
    },
    pendingTimers: () => timers.size,
  };
}

test("shell-views places #nav-queue between #nav-pending and #nav-collie-dot and removes it from #nav-auto", () => {
  const collieNav = shellSrc.match(/<a class="nav-item" id="nav-collie"[\s\S]*?<\/a>/)?.[0] || "";
  const autoNav = shellSrc.match(/<a class="nav-item" id="nav-auto"[\s\S]*?<\/a>/)?.[0] || "";
  assert.ok(collieNav, "expected #nav-collie markup");
  assert.ok(autoNav, "expected #nav-auto markup");

  const idxPending = collieNav.indexOf('id="nav-pending"');
  const idxQueue = collieNav.indexOf('id="nav-queue"');
  const idxDot = collieNav.indexOf('id="nav-collie-dot"');
  assert.ok(idxPending > 0 && idxQueue > idxPending && idxDot > idxQueue,
    "order inside #nav-collie must be #nav-pending -> #nav-queue -> #nav-collie-dot");
  assert.equal(autoNav.includes('id="nav-queue"'), false, "#nav-auto must no longer render #nav-queue");
  assert.match(shellSrc, /id="nav-collie-tip" role="tooltip" hidden/);
  assert.match(layoutCss, /\.nav-right > \.dot\s*\{\s*margin-inline:\s*4px;/);
});

test("renderSide handles state matrix, preserves sup.queued semantics, and caps counts above 99 at 99+", () => {
  const f = createFixture({ pending: [{ id: "p1" }, { id: "p2" }], queued: 5, queuedRouter: 2 });
  f.render();
  assert.equal(f.pendingEl.hidden, false);
  assert.equal(f.pendingEl.textContent, "2");
  assert.equal(f.pendingEl.title, "2 条待你确认");
  assert.equal(f.queueEl.hidden, false);
  // Keeps all queued events (sup.queued = 5), not queued_router (2).
  assert.equal(f.queueEl.textContent, "5");
  assert.equal(f.queueEl.title, "5 条事件排队中");

  // Only pending
  f.sup.queued = 0;
  f.render();
  assert.equal(f.pendingEl.hidden, false);
  assert.equal(f.queueEl.hidden, true);
  assert.equal(f.queueEl.textContent, "");
  assert.equal(f.queueEl.title, "");

  // Only queued
  f.setPending([]);
  f.sup.queued = 99;
  f.render();
  assert.equal(f.pendingEl.hidden, true);
  assert.equal(f.pendingEl.title, "");
  assert.equal(f.queueEl.hidden, false);
  assert.equal(f.queueEl.textContent, "99");
  assert.equal(f.queueEl.title, "99 条事件排队中");

  // Both > 99 -> 99+ with exact numbers in title
  f.setPending(Array.from({ length: 128 }, (_, i) => ({ id: "p" + i })));
  f.sup.queued = 142;
  f.render();
  assert.equal(f.pendingEl.textContent, "99+");
  assert.equal(f.pendingEl.title, "128 条待你确认");
  assert.equal(f.queueEl.textContent, "99+");
  assert.equal(f.queueEl.title, "142 条事件排队中");

  // Neither
  f.setPending([]);
  f.sup.queued = 0;
  f.render();
  assert.equal(f.pendingEl.hidden, true);
  assert.equal(f.queueEl.hidden, true);
});

test("desktop hover shows exact badge meaning and auto-hides when badge leaves or drops to zero", () => {
  const f = createFixture({
    touch: false,
    pending: Array.from({ length: 128 }, (_, i) => ({ id: "p" + i })),
    queued: 142,
  });
  f.render();

  f.pendingEl.emit("pointerenter", { pointerType: "mouse" });
  assert.equal(f.tipEl.hidden, false);
  assert.equal(f.tipEl.classList.contains("longpress"), false);
  assert.match(f.tipEl.innerHTML, /128 条待你确认/);
  assert.equal(f.rowEl.getAttribute("aria-describedby"), "nav-collie-tip");

  f.queueEl.emit("pointerenter", { pointerType: "mouse" });
  assert.equal(f.tipEl.hidden, false);
  assert.match(f.tipEl.innerHTML, /142 条事件排队中/);

  // Auto-hide if queued drops to 0 while hovering #nav-queue
  f.sup.queued = 0;
  f.render();
  assert.equal(f.tipEl.hidden, true);
  assert.equal(f.rowEl.getAttribute("aria-describedby"), null);

  // Touch pointerenter should not open desktop hover tooltip
  f.pendingEl.emit("pointerenter", { pointerType: "touch" });
  assert.equal(f.tipEl.hidden, true);
});

test("mobile long-press opens combined badge tip, suppresses navigation click, and cancels on move/escape", () => {
  const f = createFixture({
    touch: true,
    pending: [{ id: "p1" }],
    queued: 32,
  });
  f.render();

  // Pointer move beyond threshold cancels long-press
  f.rowEl.emit("pointerdown", { pointerType: "touch", clientX: 100, clientY: 100 });
  assert.equal(f.pendingTimers(), 1);
  f.rowEl.emit("pointermove", { pointerType: "touch", clientX: 120, clientY: 100 });
  assert.equal(f.pendingTimers(), 0);
  assert.equal(f.tipEl.hidden, true);

  // Holding opens combined long-press tip
  f.rowEl.emit("pointerdown", { pointerType: "touch", clientX: 100, clientY: 100 });
  f.fireTimers();
  assert.equal(f.tipEl.hidden, false);
  assert.equal(f.tipEl.classList.contains("longpress"), true);
  assert.match(f.tipEl.innerHTML, /1 条待你确认/);
  assert.match(f.tipEl.innerHTML, /32 条事件排队中/);

  // Immediate click after long-press is suppressed so it does not navigate away
  let prevented = false;
  f.rowEl.emit("click", { preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(f.tipEl.hidden, false);

  // Escape dismisses it
  f.doc.emit("keydown", { key: "Escape" });
  assert.equal(f.tipEl.hidden, true);
});
