import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import { readFileSync } from "node:fs";
import { readAppFiles } from "./app-source.cjs";

function fixture() {
  const timers = new Set(), requests = [];
  const history = { next: "m:25", pages: [] };
  const shared = {
    inboxCur: "larkx:123", inboxDetail: { msgs: [{ id: "latest", at: "2026-11-25" }] }, inboxOlder: history,
    autoData: {}, drawAuto() {}, inboxOpen: () => true,
    api(url, { signal } = {}) {
      const before = new URL(url, "https://example.com").searchParams.get("before");
      return new Promise((resolve, reject) => {
        requests.push({ before, resolve });
        signal?.addEventListener("abort", () => reject(signal.reason), { once: true });
      });
    },
  };
  const setTimer = (fn) => (timers.add(fn), fn);
  const context = vm.createContext({
    window: {}, AbortController, console, setTimeout: setTimer, clearTimeout: (timer) => timers.delete(timer),
    AbortSignal: { timeout() {
      const controller = new AbortController();
      setTimer(() => controller.abort(new DOMException("Timed out", "TimeoutError")));
      return controller.signal;
    } },
    collieApp: { register(module) {
      const bindings = module(shared);
      Object.defineProperties(shared, Object.getOwnPropertyDescriptors(bindings.next().value));
      bindings.next();
    } },
  });
  vm.runInContext(readFileSync(new URL("../../web/inbox-history.js", import.meta.url), "utf8"), context);
  context.collieInboxHistory = context.window.collieInboxHistory;
  for (const { name, source } of readAppFiles()) {
    if (name === "app-inbox-history.js" || name === "app-main-chat-pagination.js") vm.runInContext(source, context);
  }
  return { shared, history, requests, expire() {
    assert.equal(timers.size, 1);
    for (const timer of [...timers]) {
      timers.delete(timer);
      timer();
    }
  } };
}

test("an in-flight inbox prefetch keeps its deadline when the reader reaches the top", async () => {
  const f = fixture();
  f.shared.inboxOlderPrefetch.prime("/api/inbox/conv?id=larkx%3A123&before=m%3A25");
  await Promise.resolve();
  const loading = f.shared.loadInboxOlder();
  assert.deepEqual(f.requests.map((r) => r.before), ["m:25"]);
  assert.equal(f.history.loading, true);
  f.expire();

  // An expired prefetch falls back to a bounded foreground read of the same page.
  await new Promise(setImmediate);
  assert.deepEqual(f.requests.map((r) => r.before), ["m:25", "m:25"]);
  f.expire();
  await loading;
  assert.equal(f.history.loading, false);
  assert.equal(f.history.error, "暂时无法加载更早的消息");
  assert.equal(f.history.next, "m:25");

  const retry = f.shared.loadInboxOlder();
  f.requests[2].resolve({ msgs: [{ id: "older", at: "2026-11-24" }], history: { next: "m:13" } });
  await retry;
  assert.equal(f.history.loading, false);
  assert.equal(f.history.error, "");
  assert.equal(f.history.next, "m:13");
  assert.deepEqual(Array.from(f.history.pages, (m) => m.id), ["older", "latest"]);

  const last = f.shared.loadInboxOlder();
  f.requests[3].resolve({ msgs: [], history: {} });
  await last;
  assert.equal(f.history.loading, false);
  assert.equal(f.history.next, "");
  assert.deepEqual(Array.from(f.history.pages, (m) => m.id), ["older", "latest"]);
});
