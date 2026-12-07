// Topics and goals (新版任务浮层与话题): off it changes nothing on the page,
// on it adds the 目标 tab, the topic bar and topic chips without dots.
// node --test scripts/test/*.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

const ctx = { window: {}, TextEncoder, AbortController, AbortSignal, URLSearchParams };
for (const file of ["icons.js", "tasks.js", "topics.js"]) vm.runInNewContext(readWeb(file), ctx);
const { collieTasks: tasks, collieTopics: T } = ctx.window;

// The task tabs as main drew them, before the setting existed.
function mainTabsHTML(tab, activeCount, doneCount) {
  return `<div class="tp-tabs"><div class="seg" role="tablist" aria-label="任务视图">
      ${[["active", "进行中", activeCount], ["done", "今日完成", doneCount]].map(([key, label, count]) => {
        const selected = tab === key;
        return `<button type="button" id="tp-tab-${key}" data-task-tab="${key}" role="tab" aria-controls="tp-content" aria-selected="${selected}" tabindex="${selected ? 0 : -1}"${selected ? ' class="on"' : ""}>${label}${count == null ? "" : " " + count}</button>`;
      }).join("")}
    </div></div>`;
}

test("off: the task tabs are exactly main's", () => {
  for (const [tab, a, d] of [["active", 6, 2], ["done", null, undefined], ["active", 0, 0]]) {
    assert.equal(tasks.tabsHTML(tab, a, d), mainTabsHTML(tab, a, d));
    assert.equal(tasks.tabsHTML(tab, a, d, null), mainTabsHTML(tab, a, d));
  }
});

test("on: 目标 comes before 进行中 and 今日完成", () => {
  const html = tasks.tabsHTML("active", 6, 2, { count: 9, html: "" });
  const labels = [...html.matchAll(/data-task-tab="(\w+)"[^>]*>([^<]+)</g)].map((m) => [m[1], m[2]]);
  assert.deepEqual(labels, [["goals", "目标 9"], ["active", "进行中 6"], ["done", "今日完成 2"]]);
  assert.match(html, /id="tp-tab-active"[^>]*aria-selected="true"/);
  assert.match(html, /id="tp-tab-goals"[^>]*aria-selected="false"/);
});

const OKR = `# 目标

## O1 话题与目标上线 · 本周
- [x] **方向对齐**：V3 定稿（话题：方向评审）
- [~] **开关实现**：3/4 完成（话题：任务浮层）
- [ ] **真机验收**：触发：开关合入后
- [ ] **人审提示词**：待拍板

## 空目标
`;

test("goals: okr.md objectives, key result states, progress and topic links", () => {
  const okr = T.parseOKR(OKR);
  assert.equal(okr.objs.length, 1, "an objective with no key results is left out");
  const [o] = okr.objs;
  assert.equal(o.title, "O1 话题与目标上线 · 本周");
  assert.equal(o.done, 1);
  assert.equal(okr.open, 3);
  const by = Object.fromEntries(o.items.map((it) => [it.title, it]));
  assert.equal(by["方向对齐"].state, "done");
  assert.equal(by["方向对齐"].topic, "方向评审");
  assert.equal(by["开关实现"].state, "doing");
  assert.equal(by["开关实现"].progress, 0.75);
  assert.equal(by["真机验收"].cue, "开关合入后");
  assert.equal(by["人审提示词"].state, "confirm");
  assert.deepEqual(Array.from(o.items, (it) => it.title), ["开关实现", "真机验收", "人审提示词", "方向对齐"], "in progress first, done last");
});

test("goals tab: linked key results open the topic, others their okr.md line", () => {
  const okr = { ...T.parseOKR(OKR), loaded: true, exists: true };
  const topics = T.buildTopics([{ name: "任务浮层", color: 2, state: "doing", count: 3, latest: "2026-12-06T10:00:00Z" }], []);
  const html = T.goalsHTML(okr, topics, esc);
  assert.match(html, /data-pt-open="任务浮层"/);
  assert.doesNotMatch(html, /data-pt-open="方向评审"/, "a topic no longer listed falls back to the file");
  assert.match(html, /data-pt-okr="\d+"[^>]*>.*方向对齐/s);
  assert.doesNotMatch(html, /okr-done\.md/, "no archive yet: no link to an empty file");
  assert.match(T.goalsHTML({ ...okr, doneExists: true }, topics, esc), /data-pt-okr-done[^>]*>已归档 <span class="mono">okr-done\.md/);
  assert.match(T.goalsHTML({ loaded: true, objs: [], open: 0 }, new Map(), esc), /还没有目标/);
  assert.match(T.goalsHTML({ error: "boom" }, new Map(), esc), /读取失败：boom/);
});

test("topic chips show no dot; the expanded list and the filter note keep theirs", () => {
  const topics = T.buildTopics([
    { name: "任务浮层", color: 2, state: "pending", count: 3, latest: "2026-12-06T10:00:00Z" },
    { name: "真机验收", color: 4, state: "doing", count: 2, latest: "2026-12-06T09:00:00Z" },
    { name: "方向评审", color: 1, state: "done", count: 5, latest: "2026-12-06T08:00:00Z" },
  ], [{ id: "e1", topic: "任务浮层", text: "第一条", at: "2026-12-06T10:00:00Z" }]);
  const closed = T.barHTML(topics, {}, esc);
  const chips = [...closed.matchAll(/<button type="button" class="ptx-chip[^"]*"[\s\S]*?<\/button>/g)].map((m) => m[0]);
  assert.equal(chips.length, 3, "全部 plus the two unfinished topics");
  for (const chip of chips) assert.doesNotMatch(chip, /pt-dot/);
  assert.match(closed, /话题 3/);
  const open = T.barHTML(topics, { open: true, filter: "任务浮层", shown: 1 }, esc);
  assert.match(open, /待拍板[\s\S]*进行中[\s\S]*已完成/);
  assert.match(open, /class="pt-row" data-pt-open="方向评审"/, "a finished topic opens in the reader");
  assert.match(open, /只看「任务浮层」· 1 条/);
  assert.match(open, /ptx-bar-note[^>]*><span class="pt-dot"/);
});

function settingsFixture() {
  let module;
  vm.runInNewContext(readWeb("app-automation-views.js"), {
    collieApp: { register: (fn) => { module = fn; } },
    document: { addEventListener() {} },
  });
  const views = module({ ico: () => "" });
  const exports = views.next().value;
  views.next();
  return exports.leaderSettingsHTML;
}

test("settings: the switch is the second under 实验性功能, labelled only 新版任务浮层与话题, off by default", () => {
  const render = settingsFixture();
  const off = render({}), on = render({}, true);
  const switches = [...off.matchAll(/role="switch"[^>]*/g)].map((m) => m[0]);
  assert.equal(switches.length, 2);
  assert.match(off, /实验性功能[\s\S]*id="leader-mode-switch"[\s\S]*id="topics-goals-switch"/);
  assert.match(off, /<span id="topics-switch-label">新版任务浮层与话题<\/span>/);
  assert.match(off, /id="topics-goals-switch"[^>]*\s+aria-checked="false"/);
  assert.match(on, /id="topics-goals-switch"[^>]*\s+aria-checked="true"/);
});

test("wash toggle button uses droplet/droplet-off icons and clear底色 labels", () => {
  const topics = T.buildTopics([
    { name: "新版话题排查", color: 1, state: "doing", count: 2, latest: "2026-12-07T10:00:00Z" },
  ], [{ id: "e1", topic: "新版话题排查", text: "测试", at: "2026-12-07T10:00:00Z" }]);
  const onHTML = T.barHTML(topics, { washes: true }, esc);
  const offHTML = T.barHTML(topics, { washes: false }, esc);
  assert.match(onHTML, /title="隐藏话题底色" aria-label="隐藏话题底色"/);
  assert.match(onHTML, /M12 22a7 7 0 0 0 7-7/, "on state uses droplet icon");
  assert.doesNotMatch(onHTML, /M2\.062 12\.348/, "on state does not use eye icon");
  assert.match(offHTML, /class="ptx-eye off"[^>]*aria-pressed="true"[^>]*title="显示话题底色" aria-label="显示话题底色"/);
  assert.match(offHTML, /M18\.715 13\.186/, "off state uses droplet-off icon");
  assert.match(offHTML, /m2 2 20 20/, "off state includes diagonal slash");
});

test("topic card CSS tightens badge-to-message spacing and isolates wash layer", () => {
  const css = readWeb("app-topics.css");
  assert.match(css, /\.topics-on #v-collie > \.viewer\.chatbg\s*\{[^}]*isolation:\s*isolate/);
  assert.match(css, /\.pt-washes\s*\{[^}]*position:\s*absolute/);
  assert.match(css, /#super-thread > \.pt-seg \+ \*\s*\{[^}]*margin-top:\s*8px/);
  assert.match(css, /\.pt-badge > span\s*\{[^}]*overflow-wrap:\s*anywhere/);
});

// Lightweight DOM fixture exercising app-topics.js directly for wash stability,
// clamping, and outside-click / Escape dismissal of the expanded topic panel.
function topicsAppFixture({ paddingLeft = 90, paddingRight = 90, boxWidth = 800, boxHeight = 900 } = {}) {
  const stats = { washCreated: 0, washRemoved: 0, washStyleSet: 0 };
  const listeners = new Map();
  const makeClassList = (el) => {
    const set = new Set();
    const sync = () => { el._cls = [...set].join(" "); };
    return {
      add(...cs) { cs.forEach((c) => c && set.add(c)); sync(); },
      remove(...cs) { cs.forEach((c) => set.delete(c)); sync(); },
      toggle(c, force) {
        const on = force === undefined ? !set.has(c) : !!force;
        if (on) set.add(c); else set.delete(c);
        sync();
        return on;
      },
      contains(c) { return set.has(c); },
    };
  };
  class El {
    constructor(tag = "div") {
      this.tagName = tag.toUpperCase();
      this.id = "";
      this.dataset = {};
      this.attrs = new Map();
      this.children = [];
      this.parentElement = null;
      this.hidden = false;
      this.offsetTop = 0;
      this.offsetLeft = 0;
      this.offsetHeight = 60;
      this.clientWidth = boxWidth;
      this.clientHeight = 500;
      this.scrollHeight = boxHeight;
      this.scrollTop = 0;
      this._rect = { top: 0, left: 0, bottom: 60, right: boxWidth, width: boxWidth, height: 60 };
      this._innerHTML = "";
      this.classList = makeClassList(this);
      this.focused = false;
      this.style = {
        _props: new Map(),
        setProperty(k, v) { this._props.set(k, String(v)); },
        getPropertyValue(k) { return this._props.get(k) || ""; },
      };
    }
    set className(v) {
      this.classList = makeClassList(this);
      for (const c of String(v || "").split(/\s+/).filter(Boolean)) this.classList.add(c);
      if (this.classList.contains("pt-wash")) stats.washCreated++;
    }
    get className() { return this._cls || ""; }
    get isConnected() {
      let cur = this;
      while (cur) { if (cur === root) return true; cur = cur.parentElement; }
      return false;
    }
    get offsetParent() { return this.isConnected && !this.hidden && !this.classList.contains("pt-hide") ? (this.parentElement || root) : null; }
    get previousElementSibling() {
      const p = this.parentElement;
      if (!p) return null;
      const i = p.children.indexOf(this);
      return i > 0 ? p.children[i - 1] : null;
    }
    set innerHTML(v) { this._innerHTML = String(v); }
    get innerHTML() { return this._innerHTML; }
    setAttribute(k, v) {
      if (k === "style" && this.classList.contains("pt-wash")) stats.washStyleSet++;
      this.attrs.set(k, String(v));
    }
    getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
    removeAttribute(k) {
      if (k === "data-pt-topic") delete this.dataset.ptTopic;
      this.attrs.delete(k);
    }
    append(...nodes) {
      for (const n of nodes) {
        if (n.parentElement) n.remove();
        n.parentElement = this;
        this.children.push(n);
      }
    }
    insertBefore(node, ref) {
      if (node.parentElement) node.remove();
      node.parentElement = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i >= 0) this.children.splice(i, 0, node);
      else this.children.push(node);
    }
    before(node) { this.parentElement?.insertBefore(node, this); }
    remove() {
      if (!this.parentElement) return;
      const p = this.parentElement;
      const i = p.children.indexOf(this);
      if (i >= 0) p.children.splice(i, 1);
      this.parentElement = null;
      if (this.classList.contains("pt-wash")) stats.washRemoved++;
    }
    replaceChildren(...nodes) {
      for (const c of [...this.children]) c.remove();
      this.append(...nodes);
    }
    getBoundingClientRect() { return this._rect; }
    focus() { this.focused = true; }
    addEventListener() {}
    matches(sel) {
      if (sel === "#ptx-bar") return this.id === "ptx-bar";
      if (sel === "[data-ptx-bar-toggle]") return this.attrs.has("data-ptx-bar-toggle");
      if (sel === "[data-ptx-eye]") return this.attrs.has("data-ptx-eye");
      if (sel === "[data-ptx-filter]") return this.attrs.has("data-ptx-filter");
      if (sel === "[data-pt-open]") return this.attrs.has("data-pt-open");
      return false;
    }
    closest(sel) {
      let cur = this;
      while (cur) { if (cur.matches(sel)) return cur; cur = cur.parentElement; }
      return null;
    }
    querySelector(sel) {
      if (sel === "[data-ptx-bar-toggle]") return toggleBtn;
      return null;
    }
    querySelectorAll() { return []; }
  }

  const root = new El("body");
  const viewer = new El("div");
  viewer.className = "viewer chatbg";
  const thread = new El("div");
  thread.id = "super-thread";
  thread.offsetHeight = boxHeight;
  thread.clientWidth = boxWidth;
  viewer.append(thread);
  const composer = new El("form");
  const pendingWrap = new El("div");
  pendingWrap.id = "pending-wrap";
  composer.append(pendingWrap);
  const blankOutside = new El("div");
  root.append(viewer, composer, blankOutside);

  const toggleBtn = new El("button");
  toggleBtn.setAttribute("data-ptx-bar-toggle", "");
  const panelInner = new El("div");
  panelInner.className = "ptx-bar-panel";

  const bySel = (s, el) => {
    if (s === "#super-thread") return thread;
    if (s === "#pending-wrap") return pendingWrap;
    if (s === "#run-view" || s === "#run-thread" || s === "#run-body" || s === "#run-composer" || s === "#app" || s === "#task-panel") return new El("div");
    return el ? null : null;
  };
  const allSel = (s, el) => {
    const scope = el || root;
    if (s === ":scope > .pt-seg") return scope.children.filter((c) => c.classList.contains("pt-seg"));
    if (s === ":scope > [data-pt-topic], :scope > .pt-hide") return scope.children.filter((c) => c.dataset.ptTopic || c.classList.contains("pt-hide"));
    if (s === "#super-thread > [data-pt-topic]") return thread.children.filter((c) => c.dataset.ptTopic);
    return [];
  };

  let registered;
  const doc = {
    body: root,
    createElement: (tag) => new El(tag),
    addEventListener(type, fn, capture = false) {
      const k = `${type}:${!!capture}`;
      if (!listeners.has(k)) listeners.set(k, []);
      listeners.get(k).push(fn);
    },
  };
  const shared = {
    $: bySel,
    $$: allSel,
    esc,
    view: "collie",
    AT_BOTTOM_PX: 40,
    store: { get: (_, d) => d, set() {} },
    sup: {
      topics_goals: true,
      topics: [
        { name: "话题甲", color: 1, state: "doing", count: 1, latest: "2026-12-07T10:00:00Z" },
        { name: "话题乙", color: 2, state: "pending", count: 1, latest: "2026-12-07T10:05:00Z" },
      ],
      entries: [
        { id: "e1", role: "collie", topic: "话题甲", text: "一", at: "2026-12-07T10:00:00Z" },
        { id: "e2", role: "event", text: "间隔", at: "2026-12-07T10:02:00Z" },
        { id: "e3", role: "collie", topic: "话题乙", text: "二", at: "2026-12-07T10:05:00Z" },
      ],
    },
    drawn: null,
    api: async () => ({ files: [] }),
    renderTaskPanel() {},
    lendRunPane: () => ({ yieldRun() {} }),
    markProgrammaticScroll() {},
  };
  const win = {
    collieTopics: T,
    collieIcons: ctx.window.collieIcons,
    collieApp: { register: (fn) => { registered = fn; } },
    document: doc,
    getComputedStyle: () => ({ paddingLeft: `${paddingLeft}px`, paddingRight: `${paddingRight}px` }),
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame() {},
    AbortSignal,
  };
  win.window = win;
  vm.runInNewContext(readWeb("app-topics.js"), win);
  const gen = registered(shared);
  const api = gen.next().value;
  gen.next();

  function populateThread(extraIds = []) {
    const rows = [
      { id: "e1", top: 60, h: 80 },
      { id: "e2", top: 180, h: 24 },
      { id: "e3", top: 260, h: 90 },
      ...extraIds.map((id, idx) => ({ id, top: 400 + idx * 40, h: 24 })),
    ];
    thread.replaceChildren(...rows.map((r) => {
      const el = new El("div");
      el.dataset.id = r.id;
      el.offsetTop = r.top;
      el.offsetHeight = r.h;
      el._rect = { top: r.top, bottom: r.top + r.h, left: 0, right: boxWidth, width: boxWidth, height: r.h };
      return el;
    }));
  }
  function syncBadgePositions() {
    for (const c of thread.children) {
      if (c.classList.contains("pt-seg")) {
        const next = thread.children[thread.children.indexOf(c) + 1];
        c.offsetTop = Math.max(0, (next?.offsetTop || 0) - 25);
        c.offsetHeight = 17;
      }
    }
  }
  function dispatchClick(target) {
    const ev = { target, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {} };
    for (const fn of listeners.get("click:true") || []) fn(ev);
    for (const fn of listeners.get("click:false") || []) fn(ev);
  }
  function dispatchKey(key) {
    const ev = { key, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopImmediatePropagation() {} };
    for (const fn of listeners.get("keydown:false") || []) fn(ev);
    return ev;
  }
  return { api, shared, viewer, thread, composer, blankOutside, toggleBtn, panelInner, stats, populateThread, syncBadgePositions, dispatchClick, dispatchKey };
}

test("topic washes live outside #super-thread and reuse DOM nodes with zero churn across SSE ticks", () => {
  const f = topicsAppFixture();
  f.populateThread();
  f.api.paintTopics();
  f.syncBadgePositions();
  f.api.paintTopics();

  const washLayer = f.viewer.children.find((c) => c.classList.contains("pt-washes"));
  assert.ok(washLayer, "dedicated .pt-washes sibling layer exists in .viewer");
  assert.equal(f.thread.children.filter((c) => c.classList.contains("pt-wash")).length, 0, "no .pt-wash inside #super-thread");
  assert.equal(washLayer.children.length, 2, "two washes drawn for two topics");
  const initialNodes = [...washLayer.children];
  const initialStyles = initialNodes.map((w) => w.getAttribute("style"));

  // Repeated identical SSE ticks must cause zero DOM churn and zero style mutations.
  f.stats.washCreated = f.stats.washRemoved = f.stats.washStyleSet = 0;
  for (let i = 0; i < 6; i++) f.api.paintTopics();
  assert.equal(f.stats.washCreated, 0);
  assert.equal(f.stats.washRemoved, 0);
  assert.equal(f.stats.washStyleSet, 0);
  assert.deepEqual([...washLayer.children], initialNodes);

  // Even after #super-thread is replaced (new untagged event at bottom), washes survive in place.
  f.shared.sup.entries.push({ id: "e4", role: "event", text: "tick", at: "2026-12-07T10:06:00Z" });
  f.populateThread(["e4"]);
  f.api.paintTopics();
  f.syncBadgePositions();
  f.api.paintTopics();
  assert.equal(f.stats.washCreated, 0);
  assert.equal(f.stats.washRemoved, 0);
  assert.deepEqual([...washLayer.children], initialNodes);
  assert.deepEqual(washLayer.children.map((w) => w.getAttribute("style")), initialStyles);
});

test("topic wash coordinates clamp to container bounds on narrow padding (zero overflow)", () => {
  const f = topicsAppFixture({ paddingLeft: 6, paddingRight: 6, boxWidth: 320, boxHeight: 355 });
  f.populateThread();
  f.api.paintTopics();
  f.syncBadgePositions();
  f.api.paintTopics();
  const washLayer = f.viewer.children.find((c) => c.classList.contains("pt-washes"));
  assert.equal(washLayer.children.length, 2);
  for (const w of washLayer.children) {
    const st = w.getAttribute("style");
    const left = Number(/left:(-?\d+)px/.exec(st)[1]);
    const width = Number(/width:(-?\d+)px/.exec(st)[1]);
    const top = Number(/top:(-?\d+)px/.exec(st)[1]);
    const height = Number(/height:(-?\d+)px/.exec(st)[1]);
    assert.ok(left >= 0, `left ${left} must not be negative`);
    assert.ok(left + width <= 320, `right edge ${left + width} must stay within box width 320`);
    assert.ok(top >= 0, `top ${top} must not be negative`);
    assert.ok(top + height <= 355, `bottom edge ${top + height} must stay within box height 355`);
  }
});

test("expanded topic panel closes on outside blank click and Escape, stays open on inside click", () => {
  const f = topicsAppFixture();
  f.populateThread();
  f.api.paintTopics();
  const bar = f.composer.children.find((c) => c.id === "ptx-bar");
  assert.ok(bar);
  bar.append(f.toggleBtn, f.panelInner);

  // Open the expanded topic list.
  f.dispatchClick(f.toggleBtn);
  assert.match(bar.innerHTML, /ptx-bar-panel/, "panel opens on toggle click");

  // Clicking non-action area inside the panel keeps it open.
  f.dispatchClick(f.panelInner);
  assert.match(bar.innerHTML, /ptx-bar-panel/, "clicking inside panel keeps it open");

  // Clicking blank space outside #ptx-bar closes it.
  f.dispatchClick(f.blankOutside);
  assert.doesNotMatch(bar.innerHTML, /ptx-bar-panel/, "clicking outside closes panel");

  // Re-open and press Escape: closes and restores focus to the toggle button.
  f.dispatchClick(f.toggleBtn);
  assert.match(bar.innerHTML, /ptx-bar-panel/);
  f.toggleBtn.focused = false;
  const keyEv = f.dispatchKey("Escape");
  assert.equal(keyEv.defaultPrevented, true);
  assert.doesNotMatch(bar.innerHTML, /ptx-bar-panel/, "Escape closes panel");
  assert.equal(f.toggleBtn.focused, true, "Escape restores focus to toggle button");
});
