import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";
import { readAppSource } from "./app-source.cjs";

const source = readFileSync(new URL("../../web/app-mobile-sheet.js", import.meta.url), "utf8");
const app = readAppSource();
const fileSelector = ".has-file #file-view";
const fileDismissal = app.slice(app.indexOf("  function stepFileHistory("), app.indexOf("  function openReaderLink("));

function fixture({ narrow = true, scrollTop = 0, header = false, nestedFiles = 1 } = {}) {
  const listeners = new Map();
  let open = true;
  const fileEntry = { path: "preview.md", start: 2 };
  const entries = [{ collieIdx: 0 }, { collieIdx: 1 }, ...Array.from({ length: nestedFiles }, (_, i) =>
    ({ collieIdx: i + 2, file: fileEntry }))];
  const motions = [];
  let traversals = 0;
  const sheet = {
    isConnected: true, offsetHeight: 844, classList: new Set(), style: {}, tagName: "ASIDE",
    matches: (selector) => open && selector === fileSelector,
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
  const target = {
    parentElement: sheet, scrollTop, scrollHeight: 1600, clientHeight: 750,
    closest: (selector) => selector === fileSelector && open ? sheet : selector === ".fv-head" && header ? target : null,
  };
  const env = {
    location: { hash: "#/collie" }, innerHeight: 844, performance: { now: () => 0 },
    window: { getSelection: () => null }, matchMedia: () => ({ matches: false }),
    requestAnimationFrame: (callback) => callback(),
    getComputedStyle: (node) => ({ overflowY: node === target ? "auto" : "hidden" }),
    document: { addEventListener: (type, callback) => listeners.set(type, callback) },
    navCur: entries.length - 1, fileIdx: entries.length - 1, fileShut: -1, fileEntry,
    $: () => ({ classList: { contains: () => open } }),
    closeFilePane: () => { open = false; },
    history: {
      get state() { return entries[env.navCur]; },
      go(steps) {
        traversals++;
        env.navCur += steps;
        env.syncFile();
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
  vm.runInContext(fileDismissal, env);
  vm.runInContext(source, env);

  const emit = (type, y, timeStamp, { x = 90, count = 1 } = {}) => {
    const event = {
      target, touches: Array.from({ length: count }, () => ({ clientX: x, clientY: y })),
      timeStamp, cancelable: true, preventDefault() { this.defaultPrevented = true; },
    };
    listeners.get(type)(event);
    return !!event.defaultPrevented;
  };
  return { emit, motions, sheet, env, open: () => open, traversals: () => traversals };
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
