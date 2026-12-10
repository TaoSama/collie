import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const navSource = readFileSync(new URL("../../web/app-navigation.js", import.meta.url), "utf8");
const shellViewsSource = readFileSync(new URL("../../web/shell-views.js", import.meta.url), "utf8");

function navigationFixture({ autoTab = "inbox", devTab = "connect", hash = "#/collie", narrow = true } = {}) {
  const storeData = new Map([["autoTab", autoTab], ["devTab", devTab]]);
  const location = { hash, pathname: "/", search: "" };
  const history = {
    state: { collieIdx: 0 },
    replaceState(state, _title, url) {
      this.state = state;
      if (typeof url === "string" && url.includes("#")) location.hash = url.slice(url.indexOf("#"));
    },
    pushState(state, _title, url) {
      this.state = state;
      if (typeof url === "string" && url.includes("#")) location.hash = url.slice(url.indexOf("#"));
    },
  };
  const els = new Map();
  const makeEl = () => ({
    hidden: false,
    classList: { contains: () => false, toggle: () => {} },
    querySelector: () => null,
    prepend: () => {},
    parentElement: null,
    scrollTop: 0,
    textContent: "",
    focus: () => {},
  });
  const $ = (sel) => {
    if (!els.has(sel)) els.set(sel, makeEl());
    return els.get(sel);
  };
  const calls = { openAuto: [], openDevices: [], changelog: [], closeChangelog: 0 };
  const shared = {
    $,
    store: {
      get: (k, d) => (storeData.has(k) ? storeData.get(k) : d),
      set: (k, v) => storeData.set(k, v),
    },
    view: null,
    current: null,
    extCur: null,
    autoTab,
    devTab,
    legacyInboxPath: "#/auto/inbox",
    memReveal: "",
    quietChatReveal: "",
    taskPanelLayer: null,
    hdrStatus: {},
    sidebarToggle: { parentElement: null },
    inboxLark: { close() {}, syncMenu() {} },
    sharePicker: { sync: async () => {}, refresh() {} },
    taskDelivery: { reset() {}, close() {} },
    quoteSelection: { clear() {} },
    machineDisk: { detach() {} },
    workbench: { close() {} },
    superRead: { reopen() {}, read: false },
    syncFileSwipeState() {},
    closeRouteOverlays() {},
    restoreRouteOverlays() {},
    inboxLink: () => null,
    wbOn: () => false,
    narrow: () => narrow,
    hideSessionCwdTips() {},
    hideDecided() {},
    closeBotWizard() {},
    workbenchInbox: () => false,
    hideSearchPanel() {},
    closeRun() {},
    hooksSub: () => (shared.current && shared.current.startsWith("hooks/") ? shared.current.slice(6) : ""),
    renderSide() {},
    renderPrefs() {},
    syncFile() {},
    syncRun() {},
    skipClosedPane: () => false,
    syncTaskPanel() {},
    syncMachineDetail() {},
    syncHeaderStatus() {},
    inboxOpen: () => false,
    fitHeaderStatus() {},
    maybeRefreshHeaderStatus() {},
    openAuto() { calls.openAuto.push(shared.autoTab); },
    openDevices() { calls.openDevices.push(shared.devTab); },
    renderChangelog(restore) { calls.changelog.push(restore || null); },
    closeChangelog() { calls.closeChangelog++; },
    activityLogsParseRoute: () => null,
    activityLogsApplyRoute: () => false,
    activityLogsOpen() {},
    prefetchTasks() {},
    renderSuper() {},
    renderTarget() {},
  };
  let api;
  const ctx = {
    collieApp: {
      register(gen) {
        const it = gen(shared);
        api = it.next().value;
        it.next();
      },
    },
    collieShare: { request: () => false },
    collieTaskDelivery: { deliveryLink: /^#\/collie\?delivery=/, deliveryPath: () => "" },
    location,
    history,
    document: { body: { classList: { toggle() {} } }, addEventListener() {} },
    performance: { now: () => 1000 },
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    URLSearchParams,
    clearInterval() {},
    requestAnimationFrame() {},
    cancelAnimationFrame() {},
  };
  vm.runInNewContext(navSource, ctx);
  return {
    shared,
    calls,
    storeData,
    location,
    navigate(nextHash) {
      location.hash = nextHash;
      api.route();
    },
  };
}

test("tab deep links open timers and machines tabs regardless of stored tab state", () => {
  const { shared, calls, storeData, navigate } = navigationFixture({
    autoTab: "inbox",
    devTab: "connect",
  });

  navigate("#/auto/timers");
  assert.equal(shared.view, "auto");
  assert.equal(shared.autoTab, "timers");
  assert.equal(storeData.get("autoTab"), "timers");
  assert.deepEqual(calls.openAuto, ["timers"]);

  navigate("#/devices/machines");
  assert.equal(shared.view, "devices");
  assert.equal(shared.devTab, "machines");
  assert.equal(storeData.get("devTab"), "machines");
  assert.deepEqual(calls.openDevices, ["machines"]);
});

test("re-opening a tab deep link while already on the same view forces the requested tab", () => {
  const { shared, calls, navigate } = navigationFixture({
    autoTab: "inbox",
    devTab: "connect",
  });

  navigate("#/devices/machines");
  assert.equal(shared.devTab, "machines");
  // Simulate an in-page tab switch leaving hash on #/devices/machines
  shared.devTab = "connect";
  navigate("#/devices/machines");
  assert.equal(shared.devTab, "machines");
  assert.deepEqual(calls.openDevices, ["machines", "machines"]);

  navigate("#/auto/timers");
  shared.autoTab = "events";
  navigate("#/auto/timers");
  assert.equal(shared.autoTab, "timers");
  assert.deepEqual(calls.openAuto, ["timers", "timers"]);
});

test("bare #/auto and #/devices keep the user's previously selected tab", () => {
  const { shared, navigate } = navigationFixture({
    autoTab: "settings",
    devTab: "connect",
  });

  navigate("#/auto");
  assert.equal(shared.autoTab, "settings");

  navigate("#/devices");
  assert.equal(shared.devTab, "connect");
});

test("legacy #/auto/{inbox,memory?file=...,hooks/...} deep links select their tabs and reveal targets", () => {
  const { shared, storeData, navigate } = navigationFixture({
    autoTab: "timers",
    devTab: "machines",
  });

  navigate("#/auto/inbox");
  assert.equal(shared.view, "auto");
  assert.equal(shared.autoTab, "inbox");
  assert.equal(storeData.get("autoTab"), "inbox");

  navigate("#/auto/memory?file=tasks%2Fa.md");
  assert.equal(shared.view, "auto");
  assert.equal(shared.autoTab, "memory");
  assert.equal(shared.memReveal, "tasks/a.md");
  assert.equal(storeData.get("autoTab"), "memory");

  navigate("#/auto/hooks/ext/github");
  assert.equal(shared.view, "auto");
  assert.equal(shared.autoTab, "hooks");
  assert.equal(storeData.get("autoTab"), "hooks");
});

test("#/devices/stats deep link selects stats, and drawer jump preserves saved devTab", () => {
  const { shared, calls, storeData, navigate } = navigationFixture({
    autoTab: "inbox",
    devTab: "machines",
  });

  // Jump from header drawer should not overwrite stored devTab ("machines")
  shared.statsFromDrawer = true;
  navigate("#/devices/stats");
  assert.equal(shared.view, "devices");
  assert.equal(shared.devTab, "stats");
  assert.equal(shared.statsFromDrawer, true);
  assert.equal(storeData.get("devTab"), "machines");
  assert.deepEqual(calls.openDevices, ["stats"]);

  // Returning to bare #/devices restores the user's saved tab ("machines")
  navigate("#/devices");
  assert.equal(shared.devTab, "machines");
  assert.equal(shared.statsFromDrawer, false);

  // Direct #/devices/stats navigation persists devTab = "stats"
  navigate("#/devices/stats");
  assert.equal(shared.devTab, "stats");
  assert.equal(storeData.get("devTab"), "stats");
});

test("canonical KB deep links bounce to the inbox while the KB engine is off", () => {
  const off = navigationFixture({ autoTab: "inbox" });
  off.shared.kbOn = () => false;
  off.navigate("#/auto/kb");
  assert.equal(off.shared.view, "auto");
  assert.equal(off.shared.autoTab, "inbox");
  assert.equal(off.location.hash, "#/auto");

  const offMap = navigationFixture({ autoTab: "inbox" });
  offMap.shared.kbOn = () => false;
  offMap.navigate("#/auto/kb/map");
  assert.equal(offMap.shared.autoTab, "inbox");
  assert.equal(offMap.location.hash, "#/auto");
});

test("canonical KB deep links open the KB tab while the engine is on", () => {
  const on = navigationFixture({ autoTab: "inbox" });
  on.shared.kbOn = () => true;
  on.navigate("#/auto/kb/map");
  assert.equal(on.shared.view, "auto");
  assert.equal(on.shared.autoTab, "kb");
  assert.equal(on.location.hash, "#/auto/kb/map");
});

test("legacy KB links route through the gate and rules land on settings", () => {
  const on = navigationFixture({ autoTab: "inbox" });
  on.shared.kbOn = () => true;
  on.navigate("#/kb/rules");
  assert.equal(on.shared.autoTab, "settings");
  assert.equal(on.location.hash, "#/auto/settings");
  on.navigate("#/kb/map");
  assert.equal(on.shared.autoTab, "kb");
  assert.equal(on.location.hash, "#/auto/kb/map");

  const off = navigationFixture({ autoTab: "inbox" });
  off.shared.kbOn = () => false;
  off.navigate("#/kb");
  assert.equal(off.shared.view, "collie");
  assert.equal(off.location.hash, "#/collie");
});

test("sidebar footer devices icon button always targets #/devices/machines and forces computers tab", () => {
  const m = shellViewsSource.match(/<a\b[^>]*class="icon-btn"[^>]*href="([^"]+)"[^>]*id="nav-machines"/);
  assert.ok(m, "sidebar footer devices icon button should exist in web/shell-views.js");
  const href = m[1];
  assert.equal(href, "#/devices/machines");

  // 1. Desktop & mobile: entering from another view with saved devTab = "connect" or "stats"
  for (const narrow of [false, true]) {
    for (const savedTab of ["connect", "stats"]) {
      const { shared, calls, storeData, navigate } = navigationFixture({
        devTab: savedTab,
        hash: narrow ? "#/" : "#/collie",
        narrow,
      });
      navigate(narrow ? "#/" : "#/collie");
      navigate(href);
      assert.equal(shared.view, "devices");
      assert.equal(shared.devTab, "machines");
      assert.equal(storeData.get("devTab"), "machines");
      assert.deepEqual(calls.openDevices, ["machines"]);
    }
  }

  // 2. Already on #/devices (connect tab) or #/devices/stats (including fromDrawer)
  const { shared, calls, storeData, navigate } = navigationFixture({
    devTab: "connect",
    hash: "#/devices",
    narrow: false,
  });
  navigate("#/devices");
  assert.equal(shared.view, "devices");
  assert.equal(shared.devTab, "connect");

  navigate(href);
  assert.equal(shared.view, "devices");
  assert.equal(shared.devTab, "machines");
  assert.equal(storeData.get("devTab"), "machines");

  shared.statsFromDrawer = true;
  navigate("#/devices/stats");
  assert.equal(shared.devTab, "stats");
  assert.equal(shared.statsFromDrawer, true);

  navigate(href);
  assert.equal(shared.view, "devices");
  assert.equal(shared.devTab, "machines");
  assert.equal(shared.statsFromDrawer, false);
  assert.equal(storeData.get("devTab"), "machines");
  assert.deepEqual(calls.openDevices, ["connect", "machines", "stats", "machines"]);
});

test("changelog deep link renders on desktop and mobile, restores on desktop, and closes cleanly", () => {
  for (const narrow of [false, true]) {
    const { shared, calls, storeData, navigate } = navigationFixture({ narrow });
    navigate(narrow ? "#/" : "#/collie");
    navigate("#/changelog");
    assert.equal(shared.view, "changelog");
    assert.equal(storeData.get("last"), "#/changelog");
    assert.deepEqual(calls.changelog, [null]);
    navigate("#/prefs");
    assert.equal(shared.view, "prefs");
    assert.equal(calls.closeChangelog, 1);
  }

  const { shared, storeData, navigate } = navigationFixture({ narrow: false, hash: "" });
  storeData.set("last", "#/changelog");
  navigate("");
  assert.equal(shared.view, "changelog");
});
