import { readAppSource } from "./app-source.cjs";
import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readAppSource();
const start = app.indexOf("  let swRegistered = false;");
const end = app.indexOf("\n  // Offline hosts", start);
assert.ok(start >= 0 && end > start);

async function boot({ controller = null, active = controller, manifest = true } = {}) {
  const calls = [];
  let onControllerChange;
  let registered = null;
  let takeoverMarked = 0;
  const container = {
    controller,
    addEventListener(type, listener) {
      assert.equal(type, "controllerchange");
      onControllerChange = listener;
    },
    async register(path) {
      calls.push(path);
      return { active, async update() { calls.push("update"); } };
    },
  };
  vm.runInNewContext(app.slice(start, end) + "\nregisterSW(); registerSW();", {
    navigator: { serviceWorker: container }, isSecureContext: true, console,
    $: () => manifest, offerReload: () => calls.push("offer reload"),
    setSWRegistration: (registration) => { registered = registration; },
    markSWControllerChange: () => { takeoverMarked += 1; },
  });
  await new Promise((resolve) => setImmediate(resolve));
  onControllerChange?.();
  return { calls, registered, takeoverMarked };
}

test("a cached Collie page checks its existing service worker for updates once and shares the registration", async () => {
  const reg = await boot({ controller: {} });
  assert.deepEqual(reg.calls, ["/sw.js", "update", "offer reload"]);
  assert.ok(reg.registered, "registerSW must expose the registration to app-core");
  assert.equal(typeof reg.registered.update, "function");
  assert.equal(reg.takeoverMarked, 1, "controllerchange must mark takeover in app-core");
});

test("a hard refreshed page updates the previous registration without a second reload", async () => {
  const reg = await boot({ active: {} });
  assert.deepEqual(reg.calls, ["/sw.js", "update"]);
  assert.equal(reg.takeoverMarked, 1, "the takeover seam runs even when offerReload is gated by had");
});

test("fresh installs and the demo keep their existing registration behavior", async () => {
  assert.deepEqual((await boot()).calls, ["/sw.js"]);
  assert.deepEqual((await boot({ manifest: false })).calls, []);
});

// ───────────────────────────── reload state machine (app-core)
const coreSource = readFileSync(new URL("../../web/app-core.js", import.meta.url), "utf8");
const coreStart = coreSource.indexOf("  let webBuild = null;");
const coreEnd = coreSource.indexOf("  function refreshAllForLang()", coreStart);
assert.ok(coreStart >= 0 && coreEnd > coreStart, "reload state section must exist");
const coreSlice = coreSource.slice(coreStart, coreEnd);

function loadCore({ controller = null, timers = false, registration = undefined } = {}) {
  const reloads = [];
  const appended = [];
  const globalListeners = {};
  const swListeners = {};
  let bar = null;
  let timerFn = null;
  let timerMs = 0;
  const sw = {
    controller,
    addEventListener(type, listener) { (swListeners[type] ||= []).push(listener); },
    removeEventListener(type, listener) {
      swListeners[type] = (swListeners[type] || []).filter((fn) => fn !== listener);
    },
  };
  const sandbox = {
    console,
    addEventListener(type, fn) { globalListeners[type] = fn; },
    document: {
      addEventListener() {},
      getElementById: () => bar,
      createElement: () => {
        bar = { id: "", type: "", textContent: "", onclick: null };
        return bar;
      },
      body: { append(el) { appended.push(el); }, classList: { add() {} } },
    },
    location: { reload() { reloads.push("reload"); } },
    navigator: { serviceWorker: sw },
    shared: { fleetUp: false },
    $$: () => [],
    setTimeout: timers ? (fn, ms) => { timerFn = fn; timerMs = ms; return 1; } : setTimeout,
    clearTimeout: timers ? () => { timerFn = null; } : clearTimeout,
  };
  const api = vm.runInNewContext(
    coreSlice + "\n;({ noteBuild, offerReload, reloadToLatest, setSWRegistration, markSWControllerChange, get reloading(){ return reloading; } });",
    sandbox,
  );
  if (registration !== undefined) api.setSWRegistration(registration);
  return {
    api, reloads, appended, globalListeners, swListeners,
    fireControllerChange: () => (swListeners.controllerchange || []).forEach((fn) => fn()),
    fireTimer: () => { timerFn?.(); },
    get timerMs() { return timerMs; },
    get timerPending() { return timerFn != null; },
    get bar() { return bar; },
  };
}

test("reloadToLatest reloads immediately without a controller and ignores re-entrant calls", () => {
  const core = loadCore();
  core.api.reloadToLatest();
  core.api.reloadToLatest();
  assert.deepEqual(core.reloads, ["reload"]);
  assert.equal(core.api.reloading, true);
});

test("with a waiting worker, reloadToLatest waits for controllerchange then reloads, and blocks a second offer while in flight", () => {
  const core = loadCore({ controller: {}, registration: { waiting: {} } });
  core.api.reloadToLatest();
  assert.deepEqual(core.reloads, [], "must wait for the new worker to take over");
  assert.equal(core.swListeners.controllerchange.length, 1);

  // The controllerchange listener in app.js calls offerReload(); the lock must
  // swallow it instead of stacking another bar.
  core.api.offerReload();
  assert.equal(core.appended.length, 0, "no second update bar while reloading");

  core.fireControllerChange();
  assert.deepEqual(core.reloads, ["reload"]);
  // A duplicate event and another reload request cannot reload twice.
  core.fireControllerChange();
  core.api.reloadToLatest();
  assert.deepEqual(core.reloads, ["reload"]);
});

test("with an installing worker, reloadToLatest also waits for takeover", () => {
  const core = loadCore({ controller: {}, registration: { installing: {} } });
  core.api.reloadToLatest();
  assert.deepEqual(core.reloads, []);
  assert.equal(core.swListeners.controllerchange.length, 1);
  core.fireControllerChange();
  assert.deepEqual(core.reloads, ["reload"]);
});

test("a missing controllerchange for an in-flight worker falls back to a 2.5s timeout and still reloads", () => {
  const core = loadCore({ controller: {}, timers: true, registration: { waiting: {} } });
  core.api.reloadToLatest();
  assert.equal(core.timerPending, true);
  assert.equal(core.timerMs, 2500);
  assert.deepEqual(core.reloads, []);
  core.fireTimer();
  assert.deepEqual(core.reloads, ["reload"]);
});

test("after controllerchange was observed, reloadToLatest reloads immediately without waiting (path A)", () => {
  const core = loadCore({ controller: {}, registration: { waiting: {} } });
  // app.js's controllerchange callback marks takeover before offerReload runs.
  core.api.markSWControllerChange();
  core.api.reloadToLatest();
  assert.deepEqual(core.reloads, ["reload"]);
  assert.equal((core.swListeners.controllerchange || []).length, 0, "no listener for a second event");
  assert.equal(core.timerPending, false);
});

test("clicking the update bar long after takeover reloads immediately (path B)", () => {
  const core = loadCore({ controller: {} });
  core.globalListeners.pointerdown(); // the user touched the page
  core.api.offerReload();
  assert.ok(core.bar, "touched page gets the update bar");
  // Takeover happened seconds ago; the bar click must not stall on a dead event.
  core.api.markSWControllerChange();
  core.bar.onclick();
  assert.deepEqual(core.reloads, ["reload"]);
  assert.equal((core.swListeners.controllerchange || []).length, 0);
});

test("with a controller but no installing or waiting worker, reloads immediately", () => {
  const core = loadCore({ controller: {}, registration: { active: {} } });
  core.api.reloadToLatest();
  assert.deepEqual(core.reloads, ["reload"]);
  assert.equal((core.swListeners.controllerchange || []).length, 0);
});

test("with a controller and no shared registration, reloads immediately", () => {
  const core = loadCore({ controller: {} });
  core.api.reloadToLatest();
  assert.deepEqual(core.reloads, ["reload"]);
});

test("the update bar click goes through reloadToLatest", () => {
  const core = loadCore();
  core.globalListeners.pointerdown(); // the user touched the page
  core.api.offerReload();
  assert.ok(core.bar, "touched page gets the update bar");
  assert.equal(typeof core.bar.onclick, "function");
  core.bar.onclick();
  assert.deepEqual(core.reloads, ["reload"]);
});

test("noteBuild kicks registration.update once per new build only when an active registration exists", async () => {
  const core = loadCore();
  let updates = 0;
  const registration = { active: {}, update: async () => { updates += 1; } };
  core.api.setSWRegistration(registration);
  core.api.noteBuild("build-1"); // first sighting only records the build
  core.api.noteBuild("build-1");
  assert.equal(updates, 0);
  core.api.noteBuild("build-2");
  assert.equal(updates, 1);
  core.api.noteBuild("build-3");
  assert.equal(updates, 2);

  const noActive = { update: () => { throw new Error("must not be called"); } };
  core.api.setSWRegistration(noActive);
  assert.doesNotThrow(() => core.api.noteBuild("build-4"));
  assert.equal(updates, 2);
});
