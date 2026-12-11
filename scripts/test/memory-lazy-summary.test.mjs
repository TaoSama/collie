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
    shownAutoTab: () => "memory",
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

test("cached bodies are version-gated and invalidated on save/delete", () => {
  const shared = loadModule();
  const src = readWeb("app-memory-events-timers.js");
  // Cache entries carry a mod+size version and hydration checks it.
  assert.match(src, /memVersion/);
  assert.match(src, /cached\.version !== memVersion/);
  // Explicit invalidation API exists and is exported.
  assert.equal(typeof shared.invalidateMemText, "function");
  // Save/delete call sites invalidate the affected path.
  assert.match(readWeb("app-automation-settings.js"), /invalidateMemText\?\.\(path\)/);
  assert.match(readWeb("app-inbox-search-settings.js"), /invalidateMemText\?\.\(path\)/);
});

test("done files are deduplicated across listing and the lazy full load", () => {
  const shared = loadModule();
  // Same name present in both the summary listing and the done group.
  const html = shared.memHTML({
    dir: "/router",
    done_count: 1,
    dreams: [],
    files: [
      { name: "tasks/done/archived.md", text: "body", size: 10, mod: "2026-12-09T00:00:00Z" },
    ],
  });
  const matches = html.match(/data-path="tasks\/done\/archived\.md"/g) || [];
  assert.equal(matches.length, 1, "done card must render once even if both sources contain it");
  // Source-level dedupe logic is present.
  assert.match(readWeb("app-memory-events-timers.js"), /seenNames/);
});

test("the lazy done placeholder keeps the same data-path as the loaded group", () => {
  // A fresh module has the done latch unloaded, so the summary renders the
  // lazy placeholder. It must carry the same data-path the loaded group uses,
  // otherwise a poll-driven re-arm swaps the node and drawAuto's open-state
  // restore (keyed by data-path) collapses the group instead of reloading it.
  const shared = loadModule();
  const lazyHTML = shared.memHTML({ dir: "/router", done_count: 1, dreams: [], files: [] });
  const lazyBox = lazyHTML.match(/<details[^>]*data-done-lazy="1"[^>]*>/)?.[0] || "";
  assert.match(lazyBox, /class="mem-done"/);
  assert.match(lazyBox, /data-path="tasks\/done\/"/, "lazy placeholder carries the group data-path");

  // Source-level: both render branches hard-code the same group path.
  const src = readWeb("app-memory-events-timers.js");
  const groupPaths = src.match(/data-path="tasks\/done\/"/g) || [];
  assert.ok(groupPaths.length >= 2, "loaded and lazy done details share data-path tasks/done/");
});

test("done search hits route through the lazy full-load entry point", () => {
  const src = readWeb("app-memory-events-timers.js");
  // openMemHit must invoke ensureMemPath for tasks/done targets missing a card.
  assert.match(src, /if \(!target && path\.startsWith\("tasks\/done\/"\)\)/);
  assert.match(src, /await ensureMemPath\(path\)/);
  // The done loader is single-flight.
  assert.match(src, /memDoneInflight/);
});

test("the done group re-arms and reloads when the summary done signature changes", () => {
  const src = readWeb("app-memory-events-timers.js");
  // A signature (hub digest, or count for older hubs) and generation are tracked.
  assert.match(src, /let memDoneSig = null/);
  assert.match(src, /let memDoneGen = 0/);
  // The signature prefers the hub's name+size+mtime digest and falls back to
  // the done_count shape when the digest is absent.
  assert.match(src, /const doneSigOf = \(r\) => \{/);
  assert.match(src, /if \(r\.done_sig != null && r\.done_sig !== ""\) return r\.done_sig/);
  assert.match(src, /return r\.done_count == null \? "" : "count:" \+ r\.done_count/);
  // Re-arm compares the latest summary signature against the reconciled one
  // and resets the latch, generation and in-flight slot when they diverge.
  assert.match(src, /const rearmDoneIfChanged = \(r\) => \{/);
  assert.match(src, /const want = doneSigOf\(r\)/);
  assert.match(src, /if \(!want \|\| want === memDoneSig\) return false/);
  // The four-field reset is shared by re-arm, save/delete and full invalidation.
  assert.match(src, /function resetDoneLatch\(\) \{/);
  assert.match(src, /memDoneLoaded = false;\s*memDoneSig = null;\s*memDoneGen\+\+;\s*memDoneInflight = null;/);
  assert.match(src, /rearmDoneIfChanged[\s\S]*?resetDoneLatch\(\)/);
  // redrawMemBody re-fetches an expanded done group after a re-arm instead of
  // leaving it frozen on the first full=1 snapshot.
  assert.match(src, /const doneWasOpen = !!body\.querySelector\("details\.mem-done"\)\?\.open/);
  assert.match(src, /if \(doneWasOpen && !memDoneLoaded && r\.done_count\) void ensureDoneFiles\(\)/);
  // A successful load records the same signature shape the summary poll uses.
  assert.match(src, /memDoneSig = doneSigOf\(full\);/);
  assert.doesNotMatch(src, /doneSigOf\(full\) \|\|/, "doneSigOf already falls back to the count shape");
});

test("a same-count swap visible only through done_sig re-arms the done group", async () => {
  const shared = loadModule();
  const fullCalls = [];
  // Both full=1 responses carry the same count (1) but a different digest,
  // mirroring one task being removed while another is archived.
  shared.api = (path) => {
    fullCalls.push(path);
    if (fullCalls.length === 1) {
      return Promise.resolve({
        done_count: 1, done_sig: "digest-a",
        files: [{ name: "tasks/done/old.md", text: "old body", mod: "2026-12-11T01:00:00Z", size: 8 }],
        dreams: [],
      });
    }
    return Promise.resolve({
      done_count: 1, done_sig: "digest-b",
      files: [{ name: "tasks/done/replacement.md", text: "new body", mod: "2026-12-11T03:00:00Z", size: 9 }],
      dreams: [],
    });
  };
  const body = { innerHTML: "", _memSig: "", addEventListener() {}, querySelector: () => ({ open: true }) };
  shared.$ = () => body;

  shared.autoData.memory = { dir: "/router", done_count: 1, done_sig: "digest-a", files: [], dreams: [] };
  await shared.reloadOpenDoneGroup(shared.autoData.memory);
  assert.equal(fullCalls.filter((p) => p.includes("full=1")).length, 1);

  // Same count, different digest: the swap must re-arm and trigger a refetch.
  const swapped = { dir: "/router", done_count: 1, done_sig: "digest-b", files: [], dreams: [] };
  assert.equal(shared.rearmDoneGroup(swapped), true, "same-count digest change re-arms the latch");
  shared.autoData.memory = swapped;
  await shared.reloadOpenDoneGroup(swapped);
  assert.equal(fullCalls.filter((p) => p.includes("full=1")).length, 2, "the swap refetches full=1");
  assert.match(shared.memHTML(shared.autoData.memory), /tasks\/done\/replacement\.md/);

  // An identical digest, count unchanged, must not re-arm or refetch.
  assert.equal(shared.rearmDoneGroup({ done_count: 1, done_sig: "digest-b" }), false);
  assert.equal(fullCalls.filter((p) => p.includes("full=1")).length, 2);
});

test("a late full=1 response cannot overwrite another auto tab the user opened", async () => {
  const shared = loadModule();
  let resolveFull;
  shared.api = (path) => {
    if (path.includes("full=1")) {
      return new Promise((resolve) => { resolveFull = resolve; });
    }
    return Promise.resolve({});
  };
  const timersMarkup = "<div>New Timer</div>";
  const body = {
    innerHTML: timersMarkup,
    _memSig: "",
    addEventListener() {},
    querySelector: () => ({ open: true }), // the done group stays expanded
  };
  shared.$ = () => body;

  // The memory tab starts a full=1 load for the expanded done group.
  shared.autoData.memory = { dir: "/router", done_count: 1, done_sig: "digest-a", files: [], dreams: [] };
  const pending = shared.reloadOpenDoneGroup(shared.autoData.memory);
  assert.equal(shared.shownAutoTab(), "memory");

  // The user switches to timers while the response is still in flight.
  shared.shownAutoTab = () => "timers";
  resolveFull({
    done_count: 2, done_sig: "digest-b",
    files: [
      { name: "tasks/done/old.md", text: "old", mod: "2026-12-11T01:00:00Z", size: 8 },
      { name: "tasks/done/new.md", text: "new", mod: "2026-12-11T02:00:00Z", size: 9 },
    ],
    dreams: [],
  });
  await pending;

  // The late response must not touch #auto-body while timers owns it.
  assert.equal(body.innerHTML, timersMarkup, "late memory response does not overwrite the timers tab");
  // The fresh data is still reconciled, so returning to memory renders it.
  assert.equal(shared.autoData.memory.done_sig, "digest-b");
  shared.shownAutoTab = () => "memory";
  assert.match(shared.memHTML(shared.autoData.memory), /tasks\/done\/new\.md/);
});

test("a stale in-flight done load is discarded by generation, and failures do not reject", () => {
  const src = readWeb("app-memory-events-timers.js");
  // Each load takes a generation; responses that lost the race bail out before
  // touching shared state or the done file list.
  assert.match(src, /const gen = \+\+memDoneGen/);
  assert.match(src, /if \(gen !== memDoneGen\) return; \/\/ superseded; a newer load owns the state/);
  assert.match(src, /if \(gen === memDoneGen\) memDoneInflight = null/);
  // The async loader no longer rethrows: fire-and-forget callers must not get
  // an unhandled rejection after the error has already been toasted.
  assert.doesNotMatch(src, /throw err;/);
});

test("cache pruning keeps dream and done bodies that live outside r.files", () => {
  const src = readWeb("app-memory-events-timers.js");
  // The live set fed to pruneMemTextCache must cover all three sources; a
  // listing built only from r.files would evict every dreams/* and done body
  // on each redraw, making expanded journals collapse back to lazy cards.
  assert.match(src, /\.\.\.\(r\.dreams \|\| \[\]\)\.map\(\(d\) => \(\{ name: memDreamKey\(d\.name\), mod: d\.mod, size: d\.size \}\)\)/);
  assert.match(src, /\.\.\.memDoneFiles/);
  // A missing listing entry (no mod) must reuse the cached body, not force a refetch.
  assert.match(src, /const wanted = versionInfo\?\.mod \? memVersion\(versionInfo\) : ""/);
});

test("production poll re-arms and refetches the done group when done_count changes", async () => {
  const shared = loadModule();
  const fullCalls = [];
  // First full=1 has one archived task; the later one (after external archive) has two.
  shared.api = (path) => {
    fullCalls.push(path);
    if (fullCalls.length === 1) {
      return Promise.resolve({
        done_count: 1,
        files: [{ name: "tasks/done/old.md", text: "old body", mod: "2026-12-11T01:00:00Z", size: 8 }],
        dreams: [],
      });
    }
    return Promise.resolve({
      done_count: 2,
      files: [
        { name: "tasks/done/old.md", text: "old body", mod: "2026-12-11T01:00:00Z", size: 8 },
        { name: "tasks/done/newly-archived.md", text: "new body", mod: "2026-12-11T02:00:00Z", size: 9 },
      ],
      dreams: [],
    });
  };
  const body = {
    innerHTML: "",
    _memSig: "",
    addEventListener() {},
    querySelector() { return { open: true }; }, // expanded details.mem-done
  };
  shared.$ = () => body;

  // Initial summary and first load driven through the same expanded-group
  // entry the production poll uses (latch starts unloaded + details open).
  shared.autoData.memory = { dir: "/router", done_count: 1, files: [], dreams: [] };
  await shared.reloadOpenDoneGroup(shared.autoData.memory);
  assert.equal(fullCalls.filter((p) => p.includes("full=1")).length, 1, "first expansion issues one full=1");
  assert.equal(shared.autoData.memory.done_count, 1);

  // A production 5s summary poll arrives with done_count 1 -> 2. The poll
  // entry calls rearm before render and reload after render (drawAuto wiring).
  const pollSummary = { dir: "/router", done_count: 2, files: [], dreams: [] };
  const rearmed = shared.rearmDoneGroup(pollSummary);
  assert.equal(rearmed, true, "changed done_count re-arms the latch");
  shared.autoData.memory = pollSummary;
  await shared.reloadOpenDoneGroup(pollSummary);

  assert.equal(fullCalls.filter((p) => p.includes("full=1")).length, 2, "poll triggers a second full=1 through single-flight");
  assert.equal(shared.autoData.memory.done_count, 2, "new signature reconciled");

  // The rendered memory view now contains the externally archived file.
  const html = shared.memHTML(shared.autoData.memory);
  assert.match(html, /tasks\/done\/newly-archived\.md/, "newly archived task is rendered after poll refresh");
  assert.match(html, /tasks\/done\/old\.md/, "previously loaded task is retained");

  // An identical summary must not re-arm or refetch.
  assert.equal(shared.rearmDoneGroup({ done_count: 2 }), false, "unchanged count does not re-arm");
  assert.equal(fullCalls.filter((p) => p.includes("full=1")).length, 2, "no extra full=1 for an unchanged summary");
});

test("drawAuto wires the done re-arm/reload hooks into the real poll render path", () => {
  const views = readWeb("app-automation-views.js");
  // The production memory branch must invoke both hooks around memHTML.
  assert.match(views, /shared\.rearmDoneGroup\)\?\.\(r\)/);
  assert.match(views, /shared\.reloadOpenDoneGroup\)\?\.\(r\)/);
});

test("redrawMemBody refuses to write while another auto tab owns #auto-body", () => {
  const src = readWeb("app-memory-events-timers.js");
  // A late full=1 response resolves outside any request ordering guarantee, so
  // the DOM write must be gated on the memory tab still being shown.
  assert.match(src, /if \(\(0, shared\.shownAutoTab\)\(\) !== "memory"\) return;/);
});
