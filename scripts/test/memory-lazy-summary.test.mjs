import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const readWeb = (name) => readFileSync(new URL("../../web/" + name, import.meta.url), "utf8");
const esc = (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

function loadModule() {
  const modules = [];
  const shared = {
    ROUTER: "collie",
    KIND_LABEL: { claude: "claude" },
    STATUS_LABEL: { blocked: "等待", idle: "空闲", done: "已完成" },
    esc,
    md: (s) => s,
    ico: () => "",
    cardTitle: (_, t) => t,
    sepTime: () => "10:00",
    wechatThreadName: (s) => s,
    $: () => ({ addEventListener() {}, querySelector: () => null }),
    $$: () => [],
    prefs: { notify: () => false },
    store: { get: (_, d) => d, set() {} },
    state: { agents: [], shells: [] },
    sup: { workers: [], entries: [], pending: [] },
    hist: [],
    workerHist: () => null,
    liveWorkerPane: () => null,
    workerStatus: (w) => w.status,
    workerLabel: (w) => w.name,
    autoData: {},
    apiCalls: [],
    api(path) { this.apiCalls.push(path); return Promise.resolve({}); },
    toast() {},
  };
  const sandbox = {
    console, Date, Set, Map, WeakMap, URLSearchParams,
    CSS: { escape: (s) => s },
    document: { hidden: false, hasFocus: () => true, addEventListener() {} },
    window: {},
    location: { origin: "http://127.0.0.1:7788", hash: "#/auto" },
    navigator: {},
    addEventListener() {},
    setInterval: () => 0,
    setTimeout, clearTimeout, requestAnimationFrame: (fn) => setTimeout(fn, 0),
    collieApp: { register(gen) { modules.push(gen(shared)); } },
  };
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(readWeb("app-memory-events-timers.js"), sandbox);
  for (const m of modules) Object.defineProperties(shared, Object.getOwnPropertyDescriptors(m.next().value));
  for (const m of modules) m.next();
  return shared;
}

test("summary-only memory files render slim lazy cards without bodies", () => {
  const shared = loadModule();
  const html = shared.memHTML({
    dir: "/router",
    done_count: 2,
    dreams: [
      { name: "2026-12-10-0200.md", text: "newest journal body", size: 10, mod: "2026-12-10T02:00:00Z" },
      { name: "2026-12-09-0200.md", title: "前夜做梦", preview: "更早的日记", summary_only: true, size: 8, mod: "2026-12-09T02:00:00Z" },
    ],
    files: [
      { name: "instructions.md", text: "# 长期指令\n保持简洁。", size: 20, mod: "2026-12-10T00:00:00Z" },
      { name: "notes/meeting.md", title: "会议笔记", preview: "第一条实质性内容", summary_only: true, size: 50, mod: "2026-12-09T08:00:00Z" },
    ],
  });

  const lazyCard = html.match(/<details[^>]*data-path="notes\/meeting\.md"[^>]*>[\s\S]*?<\/details>/)?.[0] || "";
  assert.match(lazyCard, /data-lazy="1"/);
  assert.match(lazyCard, /mem-lazy/);
  assert.match(lazyCard, /第一条实质性内容/);
  assert.doesNotMatch(lazyCard, /mem-tools/, "lazy cards must not render edit tools before the body loads");
  assert.doesNotMatch(lazyCard, /<textarea/);

  // Up-front files keep their full-body card.
  const fullCard = html.match(/<details[^>]*data-path="instructions\.md"[^>]*>[\s\S]*?<\/details>/)?.[0] || "";
  assert.match(fullCard, /保持简洁/);
  assert.match(fullCard, /mem-tools/);

  // Older summary-only dreams get a lazy card keyed by the dreams/ path.
  const lazyDream = html.match(/<details[^>]*data-path="dreams\/2026-12-09-0200\.md"[^>]*>[\s\S]*?<\/details>/)?.[0] || "";
  assert.match(lazyDream, /data-lazy="1"/);
  assert.match(lazyDream, /更早的日记/);

  // The newest dream keeps its inline body.
  assert.match(html, /newest journal body/);

  // Done count renders a lazy section because no done files were sent.
  const doneBox = html.match(/<details[^>]*data-done-lazy="1"[\s\S]*?<\/details>/)?.[0] || "";
  assert.match(doneBox, /2/);
});

test("the lazy loader wires the single-file and full-listing endpoints", () => {
  const shared = loadModule();
  const html = shared.memHTML({
    dir: "/router",
    done_count: 1,
    dreams: [],
    files: [{ name: "notes/meeting.md", title: "t", preview: "p", summary_only: true, size: 5, mod: "2026-12-09T08:00:00Z" }],
  });
  assert.match(html, /mem-lazy/);

  const src = readWeb("app-memory-events-timers.js");
  assert.match(src, /\/api\/super\/memory\?file=" \+ encodeURIComponent\(path\)/);
  assert.match(src, /\/api\/super\/memory\?full=1/);
  assert.match(src, /memInflight/, "loader must dedupe concurrent fetches");
  assert.match(src, /memFullTexts/, "fetched bodies must be cached across polling redraws");
  assert.match(src, /addEventListener\("toggle"/, "lazy expansion must listen to toggle events");
});
