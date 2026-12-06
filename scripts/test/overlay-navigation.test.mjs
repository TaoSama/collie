import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";
import { readAppSource } from "./app-source.cjs";

const source = readFileSync(new URL("../../web/app-overlay-navigation.js", import.meta.url), "utf8");

function fixture() {
  const entries = [{ collieIdx: 0 }];
  const timers = [];
  let api, index = 0;
  const shared = {
    $: () => null,
    get navCur() { return index; },
    navTrail: new Map(),
    layerStep(state) { entries.splice(++index, entries.length, { ...state, collieIdx: index }); },
  };
  const history = {
    get state() { return entries[index]; },
    replaceState(state) { entries[index] = state; },
    go(steps) {
      const previous = index;
      index += steps;
      api.closeRouteOverlays(this.state.overlays);
      api.restoreRouteOverlays(this.state.overlays, previous);
    },
    back() { this.go(-1); },
  };
  vm.runInNewContext(source, {
    collieApp: { register(generator) {
      const module = generator(shared);
      api = module.next().value;
      module.next();
    } },
    location: { hash: "#/collie" },
    window: { navigation: { get canGoForward() { return index < entries.length - 1; } } },
    history, setTimeout: (fn) => timers.push(fn), MutationObserver: class {},
  });
  const shows = new Set();
  function open(key, { restorable = true } = {}) {
    shows.add(key);
    api.trackOverlay(key, restorable ? () => shows.add(key) : null, () => shows.delete(key));
  }
  function close(key) {
    shows.delete(key);
    api.untrackOverlay(key);
  }
  return { shows, history, open, close, nextTick() { for (const fn of timers.splice(0)) fn(); } };
}

test("Back, Forward, and dismissal affect only the top overlay", () => {
  const { shows, history, open, close, nextTick } = fixture();
  open("image");
  open("options");
  history.back();
  assert.deepEqual([...shows], ["image"]);
  history.go(1);
  assert.deepEqual([...shows], ["image", "options"]);
  close("options");
  nextTick();
  assert.deepEqual([...shows], ["image"]);
  assert.equal(history.state.collieIdx, 1);
  history.back();
  assert.equal(shows.size, 0);
});

test("an action that closes a menu and opens a dialog reuses the same step", () => {
  const { shows, history, open, close, nextTick } = fixture();
  open("menu");
  close("menu");
  open("dialog");
  nextTick();
  assert.equal(history.state.collieIdx, 1);
  history.back();
  history.go(1);
  assert.deepEqual([...shows], ["dialog"]);
});

test("rapid Back and Forward supersede the pending Back from a close control", () => {
  const { shows, history, open, close, nextTick } = fixture();
  open("menu");
  close("menu");
  history.back();
  history.go(1);
  nextTick();
  assert.equal(history.state.collieIdx, 1);
  assert.deepEqual([...shows], ["menu"]);
});

test("Forward skips a prompt whose action has already ended", () => {
  const { shows, history, open } = fixture();
  open("lightbox");
  open("editor", { restorable: false });
  history.back();
  history.go(1);
  assert.equal(history.state.collieIdx, 1);
  assert.deepEqual([...shows], ["lightbox"]);
});

const app = readAppSource();
const section = (start, end) => app.slice(app.indexOf(start), app.indexOf(end, app.indexOf(start)));

test("the mobile task list and Leader detail own separate steps", () => {
  const entries = [{}];
  let detail;
  const env = {
    taskPanel: { hidden: true, scrollTop: 0 }, view: "collie", narrow: () => true,
    taskBtn: { setAttribute() {}, classList: { toggle() {} } },
    taskPanelLayer: 0, taskScrollRestore: 0, taskTab: "active", taskErr: null, foldedTaskGroups: new Set(),
    navCur: 0, renderTaskPanel() {}, setLeaderDetail(id) { const changed = detail !== id; detail = id; return changed; },
    layerStep(state) { entries.splice(++env.navCur, entries.length, state); },
    history: {
      get state() { return entries[env.navCur]; },
      replaceState(state) { entries[env.navCur] = state; },
      go(delta) { env.navCur += delta; env.syncTaskPanel(entries[env.navCur].taskPanel); },
    },
  };
  vm.createContext(env);
  vm.runInContext(section("  function taskPanelSnapshot(", "  function openTaskFile(") +
    section("  function syncTaskPanel(", "  taskBtn.addEventListener"), env);
  env.openTaskPanel();
  env.taskPanel.scrollTop = 42;
  env.openTaskLeader("run-1");
  assert.equal(env.navCur, 2);
  assert.equal(detail, "run-1");
  env.history.go(-1);
  assert.equal(env.taskPanel.hidden, false);
  assert.equal(env.taskPanel.scrollTop, 42);
  assert.equal(detail, undefined);
  env.history.go(1);
  assert.equal(detail, "run-1");
  env.dismissTaskPanel();
  assert.equal(env.navCur, 0);
  assert.equal(env.taskPanel.hidden, true);
});

test("device detail history restores its tab and the list scroll", () => {
  const body = { scrollTop: 72 }, entries = [{}];
  let index = 0;
  const env = {
    machineDetail: null, $: () => body, markProgrammaticScroll() {},
    selectMachineTab(tab) { env.machineDetail.tab = tab; }, drawFleetUp() {},
    layerStep(state) { entries.splice(++index, entries.length, state); },
  };
  vm.createContext(env);
  vm.runInContext(section("  function openMachineDetail(", "  async function selectMachineTab("), env);
  env.openMachineDetail("node", "disk");
  assert.equal(index, 1);
  assert.equal(body.scrollTop, 0);
  env.syncMachineDetail(entries[0].machine);
  assert.equal(env.machineDetail, null);
  assert.equal(body.scrollTop, 72);
  env.syncMachineDetail(entries[1].machine);
  assert.equal(env.machineDetail.id, "node");
  assert.equal(env.machineDetail.tab, "disk");
  assert.equal(index, 1);
});
