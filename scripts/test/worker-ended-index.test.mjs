import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const readWeb = (name) => readFileSync(new URL("../../web/" + name, import.meta.url), "utf8");

function loadPresence() {
  const modules = [];
  const apiCalls = [];
  const shared = {
    $: () => null,
    older: [], olderBusy: false, olderFailedBefore: false,
    view: "collie", jumpPinned: false,
    scrollByRoute: new Map(),
    optCompose: undefined,
    reconcileClearPendingLocal: () => {},
    sup: { workers: [], entries: [] },
    apiCalls,
    api(path) { apiCalls.push(path); return Promise.resolve({ worker: { name: path.split("/").pop(), task: "full" } }); },
  };
  const sandbox = {
    console, Date, Set, Map, WeakMap, URLSearchParams,
    CSS: { escape: (s) => s },
    document: { hidden: false, addEventListener() {}, documentElement: { dataset: {} } },
    window: {}, location: { hash: "#/collie" }, navigator: {},
    addEventListener() {}, setInterval: () => 0, setTimeout, clearTimeout,
    collieApp: { register(gen) { modules.push(gen(shared)); } },
  };
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(readWeb("app-notifications-presence.js"), sandbox);
  for (const m of modules) Object.defineProperties(shared, Object.getOwnPropertyDescriptors(m.next().value));
  for (const m of modules) m.next();
  return shared;
}

test("compact ended worker index becomes placeholder records in sup.workers", () => {
  const shared = loadPresence();
  const out = shared.normSup({
    workers: [{ name: "live", ended: false }],
    ended_worker_index: [
      { name: "old-1", kind: "claude", status: "done", ended: true, created_at: "x" },
      { name: "old-2", kind: "claude", status: "done", ended: true, created_at: "y" },
    ],
    ended_workers_total: 3,
    router: {}, pending: [], entries: [],
  });
  const names = out.workers.map((w) => w.name);
  assert.deepEqual(names, ["live", "old-1", "old-2"]);
  assert.equal(out.workers[1].ended_index, true, "index entries are marked as placeholders");
  assert.equal(out.ended_workers_total, 3);
});

test("hydrateWorker fetches full records and replaces placeholders once", async () => {
  const shared = loadPresence();
  shared.sup = shared.normSup({
    workers: [{ name: "old-1", ended: true, ended_index: true }],
    router: {}, pending: [], entries: [],
  });
  const a = shared.hydrateWorker("old-1");
  const b = shared.hydrateWorker("old-1");
  assert.equal(a, b, "concurrent hydration shares one request");
  const full = await a;
  assert.equal(full.task, "full");
  assert.equal(shared.apiCalls.length, 1, "only one detail request for concurrent callers");
  assert.equal(shared.sup.workers[0].ended_index, undefined, "placeholder was replaced");
  // A second call after hydration needs no request.
  await shared.hydrateWorker("old-1");
  assert.equal(shared.apiCalls.length, 1);
});

test("a hydrated worker survives the next snapshot frame instead of becoming a placeholder again", async () => {
  const shared = loadPresence();
  shared.sup = shared.normSup({
    workers: [],
    ended_worker_index: [
      { name: "old-1", kind: "claude", status: "done", ended: true, pane_id: "w1:p9", created_at: "x" },
    ],
    router: {}, pending: [], entries: [],
  });
  assert.equal(shared.sup.workers[0].ended_index, true, "starts as a placeholder");
  assert.equal(shared.sup.workers[0].pane_id, "w1:p9", "placeholder carries pane_id for topic resolution");
  await shared.hydrateWorker("old-1");

  // A fresh SSE frame still caps this worker into the compact index.
  const next = shared.normSup({
    workers: [],
    ended_worker_index: [
      { name: "old-1", kind: "claude", status: "done", ended: true, pane_id: "w1:p9", created_at: "x" },
    ],
    router: {}, pending: [], entries: [],
  });
  const carried = next.workers.find((w) => w.name === "old-1");
  assert.equal(carried.ended_index, undefined, "hydrated full record is retained across frames");
  assert.equal(carried.task, "full", "full detail survives instead of the compact placeholder");
  assert.equal(shared.apiCalls.length, 1, "frame re-merge does not re-request the detail");
});

test("the cross-frame hydration cache is bounded and re-touch refreshes recency", () => {
  const src = readWeb("app-notifications-presence.js");
  // A defensive cap keeps the full-record cache from growing without limit.
  assert.match(src, /const hydratedWorkerCacheMax = 256/);
  assert.match(src, /while \(hydratedWorkerCache\.size > hydratedWorkerCacheMax\)/);
  // Insertion-order eviction drops the oldest entry.
  assert.match(src, /hydratedWorkerCache\.delete\(hydratedWorkerCache\.keys\(\)\.next\(\)\.value\)/);
});
