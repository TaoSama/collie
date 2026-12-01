import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const web = (file) => readFileSync(new URL(`../../web/${file}.js`, import.meta.url), "utf8");
const app = web("app");
function section(start, end) {
  const first = app.indexOf(start), last = app.indexOf(end, first);
  assert.ok(first >= 0 && last > first, start);
  return app.slice(first, last);
}

test("inbox shortcuts use the same send preference and touch rules as the conversation composer", () => {
  let preference = "enter", pressed, submits = 0, prevented = 0;
  const touchMQ = { matches: false, addEventListener() {} };
  const button = { click: () => { submits++; } };
  const sendButton = {};
  const input = { matches: () => true, closest: () => ({ button }) };
  const ctx = vm.createContext({
    touchMQ, navigator: { platform: "Linux" },
    prefs: { sendKey: () => preference },
    composing: (e) => e.isComposing || e.keyCode === 229,
    $$: () => [sendButton],
    $: (selector, box) => box ? box.button : { addEventListener: (_, handler) => { pressed = handler; } },
  });
  vm.runInContext(section("  const modEnterLabel", "  const darkMQ") +
    section('  $("#auto-body").addEventListener("keydown"', '  $("#auto-body").addEventListener("change", async'), ctx);
  function press(fields, expected) {
    submits = prevented = 0;
    const event = { key: "Enter", ctrlKey: false, metaKey: false, target: input, preventDefault: () => { prevented++; }, ...fields };
    assert.equal(vm.runInContext("isSendKey", ctx)(event), expected);
    pressed(event);
    assert.equal(submits, Number(expected));
    assert.equal(prevented, Number(expected));
  }
  vm.runInContext("applySendShortcut()", ctx);
  assert.equal(sendButton.title, "发送 (Enter)");
  press({}, true);
  press({ ctrlKey: true }, false);
  preference = "mod";
  vm.runInContext("applySendShortcut()", ctx);
  assert.equal(sendButton.title, "发送 (Ctrl Enter)");
  press({}, false);
  press({ ctrlKey: true }, true);
  press({ metaKey: true }, true);
  press({ ctrlKey: true, shiftKey: true }, false);
  press({ ctrlKey: true, isComposing: true }, false);
  press({ ctrlKey: true, keyCode: 229 }, false);
  touchMQ.matches = true;
  vm.runInContext("applySendShortcut()", ctx);
  assert.equal(sendButton.title, "发送");
  press({}, false);
  press({ ctrlKey: true }, false);
  preference = "enter";
  press({}, false);
});

test("pane modes survive reopening and the global default applies only to panes without a choice", () => {
  const saved = new Map();
  const store = { get: (key, fallback) => saved.get(key) ?? fallback, set: (key, value) => saved.set(key, value) };
  const ctx = vm.createContext({
    store, view: "prefs", current: "A",
    find: (id) => ({ is_agent: id !== "shell" }),
    $: () => ({ dataset: {}, classList: { toggle() {} } }),
    $$: () => [],
    hideJump() {},
  });
  const source = section("  const defaultMode", "  let stream") + section("  const isShell =", '  $$("#mode-seg button").forEach((b) => b.addEventListener');
  vm.runInContext(source + 'setMode("screen");', ctx);
  assert.equal(vm.runInContext("defaultMode()", ctx), "chat");
  assert.equal(vm.runInContext('current = "B"; curMode()', ctx), "chat");
  saved.set("mode2", "log");
  assert.equal(vm.runInContext("curMode()", ctx), "log");
  assert.equal(vm.runInContext(source + 'current = "A"; curMode()', vm.createContext({ ...ctx })), "screen");
});

for (const locale of ["en-US", "en-GB"]) {
  test(`chat and inbox share the ${locale} clock and include the year across New Year`, () => {
    const now = new Date(2027, 0, 1, 18, 15);
    const lastYear = new Date(2026, 11, 31, 18, 5);
    const ctx = vm.createContext({
      Date: class extends Date { constructor(...args) { super(...(args.length ? args : [now])); } },
      Intl: { DateTimeFormat: class extends Intl.DateTimeFormat { constructor(_, options) { super(locale, options); } } },
      window: { collieIcons: { svg: () => "" } },
      collieInboxMessage: { render: (msg) => msg.text, legacyPreview: String, plainText: String },
    });
    vm.runInContext(web("ext"), ctx);
    const format = vm.runInContext(section("  const HHMM", "  // ───────────────────────────── icons") + "({ hhmm, calendarDate, sepTime, fullTime });", ctx);
    const ext = ctx.window.collieExt;
    ext.init({ ...format, esc: String, md: String, workerHref: () => "" });
    const clock = locale === "en-US" ? "06:15 PM" : "18:15";
    assert.equal(format.sepTime(now), clock);
    assert.equal(ext.shortTime(now), clock);
    assert.equal(ext.shortTime(lastYear), "2026年12月31日");
    assert.equal(format.sepTime(lastYear), "2026年12月31日 " + (locale === "en-US" ? "06:05 PM" : "18:05"));
    const conv = { id: "wechat:demo", ext: "wechat", chat: "demo", kind: "dm", send_as: "self" };
    const html = ext.convHTML({ conv, msgs: [{ at: lastYear.toISOString(), text: "reply", sender: "Alex" }] }, "/ai", { sendShortcut: "Ctrl Enter" });
    assert.ok(html.includes(`<time title="${format.fullTime(lastYear)}">${format.hhmm(lastYear)}</time>`));
    assert.match(html, /2026年12月31日/);
    assert.match(html, /Ctrl Enter 发送/);
  });
}
