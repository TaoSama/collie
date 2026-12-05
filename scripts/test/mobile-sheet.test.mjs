import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";
import { readAppSource } from "./app-source.cjs";

const source = readFileSync(new URL("../../web/app-mobile-sheet.js", import.meta.url), "utf8");
const app = readAppSource();
const fileSelector = ".has-file #file-view";
const fileSource = app.slice(app.indexOf('  const pane = $("#file-view");'), app.indexOf("  function openReaderLink("));
const layersSource = app.slice(app.indexOf("  function layerStep("), app.indexOf("  function goBack("));
const runHistorySource = app.slice(app.indexOf("  function dismissRun("), app.indexOf("  function closeRun("));

function fixture({ narrow = true, scrollTop = 0, header = false, nestedFiles = 1, nestedRun = false } = {}) {
  const listeners = new Map();
  const classes = new Set(nestedRun ? ["has-run"] : []);
  classes.contains = classes.has.bind(classes);
  classes.remove = classes.delete.bind(classes);
  const open = () => classes.contains("has-file");
  const entries = [{ collieIdx: 0 }, { collieIdx: 1, ...(nestedRun ? { run: "e12" } : {}) }];
  const motions = [];
  let traversals = 0;
  const sheet = {
    isConnected: true, hidden: true, offsetHeight: 844, classList: new Set(), style: {}, tagName: "ASIDE",
    matches: (selector) => open() && selector === fileSelector,
    closest: () => null,
    contains: (node) => node === sheet || node === target,
    getBoundingClientRect: () => ({ top: 0 }),
    animate(frames, options) {
      const motion = { frames, options, cancel() {} };
      motions.push(motion);
      return motion;
    },
  };
  sheet.classList.remove = sheet.classList.delete.bind(sheet.classList);
  sheet.classList.toggle = (name, on) => on ? sheet.classList.add(name) : sheet.classList.delete(name);
  const target = {
    parentElement: sheet, scrollTop, scrollHeight: 1600, clientHeight: 750,
    closest: (selector) => selector === fileSelector && open() ? sheet : selector === ".fv-head" && header ? target : null,
  };
  const env = {
    location: { hash: "#/collie" }, innerHeight: 844, performance: { now: () => 0 },
    window: { getSelection: () => null }, matchMedia: () => ({ matches: false }),
    requestAnimationFrame: (callback) => callback(),
    getComputedStyle: (node) => ({ overflowY: node === target ? "auto" : "hidden" }),
    document: {
      addEventListener: (type, callback) => listeners.set(type, callback),
      documentElement: { style: { setProperty() {} } },
    },
    navCur: 1, navHash: "#/collie", navTrail: new Map(), fileHistory: new Map(), fileSeq: 0, fileUrl: "",
    runIdx: 1, runShut: -1, runOpen: nestedRun ? { root: "e12" } : null,
    $: (selector) => ({ "#app": { classList: classes }, "#file-view": sheet, ".side": { offsetWidth: 0 } })[selector],
    innerWidth: 390, MAIN_MIN: 360, besideW: () => 0, store: { get: (_, fallback) => fallback },
    narrow: () => narrow, roomFor: () => false, hdrStatus: {}, deliveryLayer: null,
    inboxOpen: () => false, discardForwardFiles() {}, syncFileSwipeState() {},
    quoteSelection: { clear() {} }, closeFeedbackMenu() {}, clearDirectoryView() {}, clearTimeout() {}, setTimeout: (close) => close(),
    closeRun() {
      env.runOpen = null;
      classes.remove("has-run");
    },
    history: {
      get state() { return entries[env.navCur]; },
      pushState(state) { entries.push(state); },
      replaceState(state) { entries[env.navCur] = state; },
      go(steps) {
        traversals++;
        env.navCur += steps;
        env.syncFile();
        env.syncRun();
      },
      back() { this.go(-1); },
    },
  };
  env.collieApp = { register(generator) {
    const shared = { narrow: () => narrow, dismissFile: () => env.dismissFile(), get navCur() { return env.navCur; } };
    const init = generator(shared);
    init.next();
    init.next();
  } };
  vm.createContext(env);
  vm.runInContext(layersSource + runHistorySource + fileSource, env);
  for (let i = 0; i < nestedFiles; i++) env.showFilePane(`preview-${i}.md`, false, { relative: i > 0 });
  vm.runInContext(source, env);

  const emit = (type, y, timeStamp, { x = 90, count = 1 } = {}) => {
    const event = {
      target, touches: Array.from({ length: count }, () => ({ clientX: x, clientY: y })),
      timeStamp, cancelable: true, preventDefault() { this.defaultPrevented = true; },
    };
    listeners.get(type)(event);
    return !!event.defaultPrevented;
  };
  return { emit, motions, sheet, env, open, traversals: () => traversals };
}

test("a pull over the threshold dismisses all linked-file steps, and the next Back leaves chat", () => {
  const f = fixture({ header: true, scrollTop: 40, nestedFiles: 3 });
  f.emit("touchstart", 40, 0);
  assert.equal(f.emit("touchmove", 220, 210), true);
  assert.equal(f.sheet.style.translate, "0 126px");
  f.emit("touchend", 220, 280, { count: 0 });
  assert.equal(f.open(), true);
  f.motions[0].onfinish();
  assert.equal(f.open(), false);
  assert.equal(f.env.navCur, 1);
  assert.equal(f.traversals(), 1);
  f.env.history.back();
  assert.equal(f.env.navCur, 0);
});

test("pulling a file closed returns to the replies drawer before the next Back returns to chat", () => {
  const f = fixture({ header: true, nestedRun: true });
  assert.equal(f.env.history.state.run, "e12");
  assert.equal(f.env.runOpen?.root, "e12");
  f.emit("touchstart", 40, 0);
  f.emit("touchmove", 220, 210);
  f.emit("touchend", 220, 280, { count: 0 });
  f.motions[0].onfinish();
  assert.equal(f.open(), false);
  assert.equal(f.env.runOpen?.root, "e12");
  assert.equal(f.env.history.state.run, "e12");
  assert.equal(f.env.navCur, 1);
  f.env.history.back();
  assert.equal(f.env.runOpen, null);
  assert.equal(f.env.navCur, 0);
});

test("a short slow pull from the top follows the finger and springs back", () => {
  const f = fixture();
  f.emit("touchstart", 40, 0);
  assert.equal(f.emit("touchmove", 95, 220), true);
  f.emit("touchend", 95, 310, { count: 0 });
  assert.equal(f.motions[0].frames[1].translate, "0 0px");
  f.motions[0].onfinish();
  assert.equal(f.sheet.classList.has("sheet-pulling"), false);
  assert.equal(f.open(), true);
  assert.equal(f.traversals(), 0);
});

test("a short fast flick from the top dismisses the preview", () => {
  const f = fixture();
  f.emit("touchstart", 40, 0);
  f.emit("touchmove", 95, 36);
  f.emit("touchend", 95, 45, { count: 0 });
  f.motions[0].onfinish();
  assert.equal(f.open(), false);
});

test("vertical scrolling away from the top, horizontal swipes, multi-touch and desktop pass through", () => {
  for (const [config, x, y, count] of [
    [{ scrollTop: 60 }, 90, 220, 1], [{}, 300, 60, 1], [{}, 90, 220, 2], [{ narrow: false }, 90, 220, 1],
  ]) {
    const f = fixture(config);
    assert.equal(f.emit("touchstart", 40, 0, { count }), false);
    assert.equal(f.emit("touchmove", y, 10, { x, count }), false);
    f.emit("touchend", y, 20, { count: 0 });
    assert.equal(f.motions.length, 0);
    assert.equal(f.open(), true);
  }
});

test("file close and browser Back still close the preview in one step", () => {
  for (const close of [(env) => env.dismissFile(), (env) => env.history.back()]) {
    const f = fixture();
    close(f.env);
    assert.equal(f.open(), false);
    assert.equal(f.env.navCur, 1);
    assert.equal(f.traversals(), 1);
  }
});

test("a browser Back during the exit animation cannot trigger a second traversal", () => {
  const f = fixture();
  f.emit("touchstart", 40, 0);
  f.emit("touchmove", 220, 210);
  f.emit("touchend", 220, 280, { count: 0 });
  f.env.history.back();
  f.motions[0].onfinish();
  assert.equal(f.env.navCur, 1);
  assert.equal(f.traversals(), 1);
});

test("delivery opened from the task list owns one mobile history step", () => {
  const layerSource = app.slice(app.indexOf("  let deliveryLayer"), app.indexOf("  function clearDeliveryLink("));
  const env = {
    navCur: 1, taskAuthenticated: true, location: { hash: "#/collie" },
    narrow: () => true, clearDeliveryLink() {},
    layerStep(state) { env.navCur++; env.history.state = state; },
    history: {
      state: {},
      back() { env.navCur--; env.history.state = {}; env.syncDeliveryLayer(null); },
    },
    taskDelivery: {
      open(_path, _title, _panel, close) { env.close = close; },
      reset() { env.close = null; },
    },
  };
  vm.createContext(env);
  vm.runInContext(layerSource, env);
  for (const dismiss of [() => env.close(), () => env.history.back()]) {
    env.openTaskDelivery("tasks/review.md", "Review", {});
    assert.equal(env.history.state.delivery.start, 2);
    dismiss();
    assert.equal(env.navCur, 1);
    assert.equal(env.close, null);
  }
});

test("a reader left behind by another layer starts a new file step in that layer", () => {
  const f = fixture({ narrow: false, nestedFiles: 2 });
  const { env } = f;
  env.$("#app").classList.add("has-run");
  env.layerStep({ run: "e13" });
  const runIdx = env.navCur;
  env.roomFor = () => true;
  env.directoryHistoryIndex = () => { throw new Error("must not consult the old reader history"); };
  const opened = [];
  env.openReaderLink = (...args) => opened.push(args);
  env.openDirectoryCrumb("~/docs", "");
  assert.equal(JSON.stringify(opened), JSON.stringify([["~/docs", "", { directory: true }]]));
  assert.equal(env.startReaderFile("~/other", { source: {} }, false), true);
  assert.equal(f.traversals(), 0);
  env.showFilePane("~/other");
  assert.equal(env.history.state.file.start, runIdx + 1);
  assert.equal(env.history.state.run, "e13");
});

test("closing the reader restores a chat link only for that opening", () => {
  const { env } = fixture();
  let focused = 0;
  const source = { focus() { focused++; } };
  env.startReaderFile("~/from-chat", { source }, false);
  env.closeFilePane();
  assert.equal(focused, 1);
  env.closeFilePane();
  assert.equal(focused, 1);
  env.startReaderFile("~/from-chat", { source }, false);
  env.startReaderFile("~/from-task", {}, false);
  env.closeFilePane();
  assert.equal(focused, 1);
});
