import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const start = app.indexOf("  let older = ");
const end = app.indexOf("  // Where scroller", start);
const normStart = app.indexOf("  function normSup(");
const normEnd = app.indexOf("  const isWorker", normStart);
assert.ok(start >= 0 && end > start && normStart >= 0 && normEnd > normStart);

test("main conversation can retry the same history page after an error", async () => {
  const initial = { entries: [{ id: "latest" }], earlier: true };
  const requests = [];
  const scroller = { scrollHeight: 1000, scrollTop: 12 };
  const { canLoadOlder, loadOlder, chatEntries, receive } = vm.runInNewContext(
    [
      app.slice(normStart, normEnd),
      app.slice(start, end),
      "let sup = initial; ({ canLoadOlder, loadOlder, chatEntries, receive: (snapshot) => { sup = normSup(snapshot); } })",
    ].join("\n"),
    {
      initial, pendingSays: [], $: () => ({ parentElement: scroller }),
      view: "pane", scrollByRoute: new Map(), pinnedLocal: new Map(),
      renderSuper() {}, markProgrammaticScroll() {}, toast() {},
      api(path) {
        requests.push(path);
        if (requests.length === 1) throw new Error("503 Service Unavailable");
        return { entries: [{ id: "earlier" }], more: false };
      },
    },
  );
  assert.equal(await loadOlder(), false);
  assert.equal(canLoadOlder(), true);
  assert.equal(scroller.scrollTop, 12);

  // The live window may slide forward before we retry.
  receive({ entries: [{ id: "new" }] });
  assert.equal(canLoadOlder(), true);
  assert.equal(await loadOlder(), true);
  assert.deepEqual(requests, ["/api/super/earlier?before=latest", "/api/super/earlier?before=latest"]);
  assert.deepEqual(Array.from(chatEntries(), (entry) => entry.id), ["earlier", "latest", "new"]);
  assert.equal(canLoadOlder(), false);
});

test("approaching older history reuses one request when the reader reaches the top", async () => {
  const requests = [];
  let timer;
  let finish;
  const response = new Promise((resolve) => { finish = resolve; });
  const scroller = { scrollHeight: 1000, scrollTop: 12 };
  const run = vm.runInNewContext(app.slice(start, end) + `
    let sup = { entries: [{ id: "latest" }], earlier: true };
    ({ prefetchOlder, loadOlder, chatEntries });
  `, {
    view: "collie", pendingSays: [], AbortController,
    setTimeout(fn) { return timer = fn; },
    clearTimeout(id) { if (id === timer) timer = null; },
    $: () => ({ parentElement: scroller }), renderSuper() {}, markProgrammaticScroll() {}, console,
    api(path) { requests.push(path); return response; },
  });
  run.prefetchOlder();
  run.prefetchOlder();
  await Promise.resolve();
  assert.deepEqual(requests, ["/api/super/earlier?before=latest"]);
  assert.deepEqual(Array.from(run.chatEntries(), (e) => e.id), ["latest"]);
  assert.equal(typeof timer, "function");
  const loading = run.loadOlder();
  assert.equal(timer, null, "taking over an in-flight prefetch removes the speculative timeout");
  finish({ entries: [{ id: "early" }], more: false });
  assert.equal(await loading, true);
  assert.equal(requests.length, 1);
  assert.deepEqual(Array.from(run.chatEntries(), (e) => e.id), ["early", "latest"]);
});
