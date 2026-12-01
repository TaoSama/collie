import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/html-selection.js", import.meta.url), "utf8");

function reader() {
  const handlers = {}, moves = [], document = {};
  const pane = {
    addEventListener: (type, callback) => { handlers[type] = callback; },
    scrollWidth: 400, clientWidth: 400,
  };
  const block = { parentElement: pane, scrollWidth: 800, clientWidth: 400, scrollLeft: 0, overflowX: "auto" };
  let time = 0;
  const ctx = vm.createContext({
    window: {}, document, getComputedStyle: (el) => el,
    performance: { now: () => time },
  });
  vm.runInContext(source, ctx);
  ctx.window.collieHTMLSelection.bindSwipe(pane, () => true, (dir) => moves.push(dir), (el, event) => {
    assert.ok(["touchstart", "wheel"].includes(event.type));
    return el.zoomed;
  });
  function touch(target, dx, dy, { pinch = false } = {}) {
    handlers.touchstart({ type: "touchstart", target, touches: [{ clientX: 200, clientY: 100 }] });
    let prevented = false;
    if (pinch) handlers.touchstart({ type: "touchstart", target, touches: [{}, {}] });
    handlers.touchmove({ target, touches: [{ clientX: 200 + dx / 2, clientY: 100 + dy / 2 }], cancelable: true,
      preventDefault() { prevented = true; } });
    handlers.touchend({ target, changedTouches: [{ clientX: 200 + dx, clientY: 100 + dy }] });
    return prevented;
  }
  function wheel(target, deltaX, deltaY, interval = 200) {
    time += interval;
    let prevented = false;
    handlers.wheel({ type: "wheel", target, deltaX, deltaY, deltaMode: 0, preventDefault() { prevented = true; } });
    return prevented;
  }
  return { pane, block, touch, wheel, moves };
}

test("the reader claims only deliberate one-finger swipes from non-scrollable content", () => {
  const { pane, block, touch, moves } = reader();
  assert.equal(touch(pane, -100, 80), false);
  assert.equal(touch(pane, -100, 3, { pinch: true }), false);
  assert.equal(touch({ parentElement: pane, zoomed: true }, 100, 0), false);
  assert.equal(touch({ parentElement: pane, tagName: "IFRAME" }, 100, 0), false);
  assert.equal(touch(block, -100, 0), false);
  assert.deepEqual(moves, []);

  block.scrollLeft = 400;
  assert.equal(touch(block, 100, 0), false);
  assert.equal(touch(block, -100, 0), true);
  assert.equal(touch(pane, 100, 0), true);
  assert.deepEqual(moves, [1, -1]);
});

test("a trackpad swipe allows native horizontal scrolling and navigates once per burst", () => {
  const { pane, block, wheel, moves } = reader();
  assert.equal(wheel(block, 100, 0), false);
  block.scrollLeft = 400;
  assert.equal(wheel(block, 100, 0, 10), false, "a scrolling gesture reaching the edge stays a scroll");
  assert.equal(wheel(pane, 80, 80), false);
  assert.equal(wheel(block, 35, 0), true);
  assert.equal(wheel(block, 30, 0, 10), true);
  assert.equal(wheel(block, 90, 0, 10), true);
  assert.deepEqual(moves, [1]);
  assert.equal(wheel(pane, -100, 0), true);
  assert.deepEqual(moves, [1, -1]);
});

test("an HTML report can open images only from its own preview lease", () => {
  const ctx = vm.createContext({ window: {}, URL, TypeError });
  vm.runInContext(source, ctx);
  const { scopedImage } = ctx.window.collieHTMLSelection;
  const scope = "https://collie.example/preview/our-lease/report.html";
  assert.equal(scopedImage("assets/cover.webp", scope)?.pathname, "/preview/our-lease/assets/cover.webp");
  for (const url of ["../../cover.webp", "/preview/other-lease/cover.webp", "/api/file?img=foo.png",
    "https://other.example/preview/our-lease/cover.webp", "data:image/png;base64,AAAA", "worker.js", "http://["]) {
    assert.equal(scopedImage(url, scope), null, url);
  }
});
