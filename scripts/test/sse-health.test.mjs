import { readAppSource } from "./app-source.cjs";
import assert from "node:assert/strict";
import { test } from "node:test";
import vm from "node:vm";

const app = readAppSource();

function section(first, last) {
  const start = app.indexOf(first);
  const end = app.indexOf(last, start + first.length);
  assert.ok(start >= 0 && end > start, `markers not found: ${first} / ${last}`);
  return app.slice(start, end);
}

test("isMainSSEHealthy distinguishes live, closed, and zombie streams", () => {
  const ctx = vm.createContext({
    EventSource: { OPEN: 1, CONNECTING: 0, CLOSED: 2 },
    Date,
    liveEv: null,
  });
  const helper = section("  const SSE_ZOMBIE_MS = 35000;", "  function connect() {");
  vm.runInContext(helper + "\n//# sourceURL=helper", ctx);

  assert.equal(vm.runInContext("isMainSSEHealthy()", ctx), false, "no stream is unhealthy");

  ctx.liveEv = { readyState: 0, _activityAt: Date.now() };
  assert.equal(vm.runInContext("isMainSSEHealthy()", ctx), false, "connecting stream is unhealthy");

  ctx.liveEv = { readyState: 2, _activityAt: Date.now() };
  assert.equal(vm.runInContext("isMainSSEHealthy()", ctx), false, "closed stream is unhealthy");

  ctx.liveEv = { readyState: 1, _activityAt: Date.now() - 1000 };
  assert.equal(vm.runInContext("isMainSSEHealthy()", ctx), true, "open stream with recent activity is healthy");

  ctx.liveEv = { readyState: 1, _activityAt: Date.now() - 36000 };
  assert.equal(vm.runInContext("isMainSSEHealthy()", ctx), false, "open stream quiet past the zombie window is unhealthy");

  ctx.liveEv = { readyState: 1 };
  assert.equal(vm.runInContext("isMainSSEHealthy()", ctx), true, "stream without activity data is assumed healthy");
});

test("page resume probes reuse a healthy SSE and only reconnect a stale one", () => {
  const docListeners = new Map();
  const winListeners = new Map();
  let connects = 0;
  let healthy = true;
  const ctx = vm.createContext({
    EventSource: { OPEN: 1, CLOSED: 2 },
    Date,
    SSE_FOCUS_THROTTLE_MS: 3000,
    lastFocusProbeAt: 0,
    document: { hidden: false, addEventListener: (n, fn) => docListeners.set(n, fn) },
    addEventListener: (n, fn) => winListeners.set(n, fn),
    connect: () => { connects++; },
    isMainSSEHealthy: () => healthy,
  });
  const lineEnd = app.indexOf("\n", app.indexOf('globalThis.addEventListener?.("pageshow"')) + 1;
  const fullBlock = app.slice(app.indexOf("  let liveEv = null;"), lineEnd);
  // globalThis inside the vm points at the contextified sandbox, where the
  // test registered its top-level addEventListener stub.
  vm.runInContext(fullBlock + "\n//# sourceURL=listeners", ctx);

  // Visible again while healthy: the stream is reused.
  healthy = true;
  docListeners.get("visibilitychange")();
  assert.equal(connects, 0, "healthy stream must not be reconnected on visibilitychange");

  // Visible again while stale: reconnect.
  healthy = false;
  docListeners.get("visibilitychange")();
  assert.equal(connects, 1, "stale stream reconnects on visibilitychange");

  // Focus probes are throttled to one check per 3s even when stale.
  winListeners.get("focus")();
  winListeners.get("focus")();
  assert.equal(connects, 2, "throttled focus probe reconnects at most once");

  // online and persisted pageshow always force a reconnect.
  winListeners.get("online")();
  assert.equal(connects, 3, "online forces reconnect");
  winListeners.get("pageshow")({ persisted: true });
  assert.equal(connects, 4, "persisted pageshow forces reconnect");
  winListeners.get("pageshow")({ persisted: false });
  assert.equal(connects, 4, "non-persisted pageshow does not reconnect");
});
