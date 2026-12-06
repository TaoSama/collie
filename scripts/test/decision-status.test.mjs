import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-decisions.js", import.meta.url), "utf8");

function decisionStatus({ previous = "", pane = "", current = null, waitForDecision } = {}) {
  const bar = { hidden: true };
  const message = { textContent: "" };
  const button = new EventTarget();
  const elements = { "#decided": bar, ".t": message, "#decided button": button, "#live": { hidden: true } };
  const location = { hash: "#/collie" };
  const timers = new Map();
  const jumps = [], pushes = [], replacements = [], requests = [];
  let now = 0, nextTimer = 0;
  const shared = {
    $: (selector) => elements[selector],
    view: "collie",
    current,
    navCur: 2,
    prevHistoryHash: () => previous,
    replaceHash(hash) { replacements.push(hash); location.hash = hash; },
    paneURL: () => "/pane/ask",
    route() {},
    jumpToEntry: (id) => jumps.push(id),
    async api(path) {
      if (path === "/pane/ask") return { asking: true };
      const id = new URL(path, "https://example.test").searchParams.get("id");
      requests.push(id);
      if (waitForDecision) await waitForDecision;
      if (pane) return { pane, kind: "dialog", status: "open" };
      return { id, task: id, kind: "options", status: "done", answer: { dismissed: true } };
    },
  };
  vm.runInNewContext(source, {
    location, URLSearchParams, addEventListener() {}, document: { addEventListener() {} },
    history: { pushState(_state, _title, hash) { pushes.push(hash); location.hash = hash; } },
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
    bar, message, timers, location, jumps, pushes, replacements, requests,
    follow: (id) => shared.followDecision(id),
    open(id) {
      location.hash = "#/d/" + id;
      return shared.openDecision(id);
    },
    back() {
      location.hash = "#/collie";
      shared.navCur--;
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

test("following a task's decision in the current chat leaves its history entry intact", async () => {
  const status = decisionStatus();
  await status.follow("e21");
  assert.equal(status.location.hash, "#/collie");
  assert.deepEqual(status.pushes, []);
  assert.deepEqual(status.replacements, []);
  assert.deepEqual(status.jumps, ["e21"]);
});

test("a decision hash opened from chat records its target for Forward", async () => {
  const status = decisionStatus({ previous: "#/collie" });
  await status.open("e21");
  assert.deepEqual(status.replacements, ["#/collie?entry=e21"]);
  assert.deepEqual(status.jumps, []); // The chat entry route jumps to the target.
});

test("reopening the decision for the current entry jumps to it again", async () => {
  const status = decisionStatus({ current: "e21" });
  status.location.hash = "#/collie?entry=e21";
  await status.open("e21");
  assert.deepEqual(status.replacements, ["#/collie?entry=e21"]);
  assert.deepEqual(status.jumps, ["e21"]);
});

test("a decision opened on launch skips the chat read position while resolving", async () => {
  let respond;
  const waitForDecision = new Promise((resolve) => { respond = resolve; });
  const status = decisionStatus({ waitForDecision });
  const first = status.open("e21");
  const duplicate = status.open("e21");
  assert.deepEqual(status.replacements, []);
  assert.deepEqual(status.requests, ["e21"]);
  respond();
  await Promise.all([first, duplicate]);
  assert.deepEqual(status.replacements, ["#/collie?entry=e21"]);
  assert.deepEqual(status.jumps, []);
});

test("duplicate route events make one decision request and its response leaves Back intact", async () => {
  let respond;
  const waitForDecision = new Promise((resolve) => { respond = resolve; });
  const status = decisionStatus({ previous: "#/collie", waitForDecision });
  const first = status.open("e21");
  const duplicate = status.open("e21");
  status.back();
  respond();
  await Promise.all([first, duplicate]);
  assert.deepEqual(status.requests, ["e21"]);
  assert.deepEqual(status.replacements, []);
  assert.equal(status.location.hash, "#/collie");
});

test("a decision opened from a different route keeps the normal hash navigation", async () => {
  const status = decisionStatus();
  status.location.hash = "#/devices";
  await status.follow("e21");
  assert.equal(status.location.hash, "#/d/e21");
  assert.deepEqual(status.jumps, []);
});

test("following a worker dialog from chat still adds its session as a separate history entry", async () => {
  const status = decisionStatus({ pane: "w1:p1" });
  await status.follow("e21");
  assert.deepEqual(status.pushes, ["#/p/w1%3Ap1"]);
  assert.deepEqual(status.replacements, []);
});
