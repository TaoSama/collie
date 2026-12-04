import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-decisions.js", import.meta.url), "utf8");

function decisionStatus() {
  const bar = { hidden: true };
  const message = { textContent: "" };
  const button = new EventTarget();
  const elements = { "#decided": bar, ".t": message, "#decided button": button };
  const location = { hash: "#/collie" };
  const timers = new Map();
  let now = 0, nextTimer = 0;
  const shared = {
    $: (selector) => elements[selector],
    view: "collie",
    current: null,
    replaceHash: (hash) => { location.hash = hash; },
    route() {},
    jumpToEntry() {},
    async api(path) {
      const id = new URL(path, "https://example.test").searchParams.get("id");
      return { id, task: id, kind: "options", status: "done", answer: { dismissed: true } };
    },
  };
  vm.runInNewContext(source, {
    location, URLSearchParams, addEventListener() {},
    collieApp: {
      register(init) {
        const module = init(shared);
        const { value: bindings } = module.next();
        Object.defineProperties(shared, Object.getOwnPropertyDescriptors(bindings));
        module.next();
      },
    },
    setTimeout(callback, delay) {
      timers.set(++nextTimer, { callback, at: now + delay });
      return nextTimer;
    },
    clearTimeout: (timer) => timers.delete(timer),
  });
  return {
    bar, message, timers,
    open(id) {
      location.hash = "#/d/" + id;
      return shared.openDecision(id);
    },
    close: () => button.dispatchEvent(new Event("click")),
    advance(ms) {
      now += ms;
      for (const [timer, { callback, at }] of timers) {
        if (at > now) continue;
        timers.delete(timer);
        callback();
      }
    },
  };
}

test("a settled decision status hides after five seconds", async () => {
  const status = decisionStatus();
  await status.open("first");
  status.advance(4999);
  assert.equal(status.bar.hidden, false);
  status.advance(1);
  assert.equal(status.bar.hidden, true);
});

test("closing a settled decision status cancels its pending timeout", async () => {
  const status = decisionStatus();
  await status.open("first");
  assert.equal(status.timers.size, 1);
  status.close();
  assert.equal(status.bar.hidden, true);
  assert.equal(status.timers.size, 0);
});

test("opening another settled decision gives it a fresh five seconds", async () => {
  const status = decisionStatus();
  await status.open("first");
  status.advance(3000);
  await status.open("second");
  assert.match(status.message.textContent, /^second · /);
  status.advance(2000);
  assert.equal(status.bar.hidden, false);
  status.advance(2999);
  assert.equal(status.bar.hidden, false);
  status.advance(1);
  assert.equal(status.bar.hidden, true);
});
