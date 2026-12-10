import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const context = vm.createContext({
  window: {
    collieMarkdown: { esc: (value) => String(value).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;") },
  },
});
vm.runInContext(readFileSync(new URL("../../web/heartbeat-card.js", import.meta.url), "utf8"), context);
const { parse, html } = context.window.collieHeartbeat;

const NOTIFY = `<heartbeat>
  <automation_id>cliproxyapi</automation_id>
  <decision>NOTIFY</decision>
  <message>三台 Manager Plus 已升级，建议尽快轮换凭证。</message>
</heartbeat>`;

test("parses a strict NOTIFY envelope with indentation and newlines", () => {
  const got = parse(NOTIFY);
  assert.equal(JSON.stringify(got), JSON.stringify({
    automationId: "cliproxyapi",
    decision: "NOTIFY",
    message: "三台 Manager Plus 已升级，建议尽快轮换凭证。",
    source: NOTIFY,
  }));
});

test("parses DONT_NOTIFY and normalizes CRLF", () => {
  const got = parse(NOTIFY.replaceAll("\n", "\r\n").replace("NOTIFY", "DONT_NOTIFY"));
  assert.equal(got.decision, "DONT_NOTIFY");
  assert.equal(got.source.includes("\r"), false);
});

test("rejects envelopes that are not exactly the three known fields in order", () => {
  assert.equal(parse("<heartbeat><decision>NOTIFY</decision></heartbeat>"), null);
  assert.equal(parse(NOTIFY.replace("<automation_id>", "<message>x</message><automation_id>")), null);
  assert.equal(parse(NOTIFY.replace("NOTIFY", "MAYBE")), null);
  assert.equal(parse("<heartbeat><automation_id>x</automation_id><decision>NOTIFY</decision><message></message></heartbeat>"), null);
  assert.equal(parse(NOTIFY.replace("</heartbeat>", "<extra>nope</extra></heartbeat>")), null);
});

test("rejects text that merely mentions the tags instead of being the envelope", () => {
  assert.equal(parse("prefix\n" + NOTIFY), null);
  assert.equal(parse(NOTIFY + "\ntrailer"), null);
  assert.equal(parse("just a plain assistant message"), null);
  assert.equal(parse(""), null);
  assert.equal(parse(null), null);
});

test("keeps angle brackets and markdown inside the message", () => {
  const raw = NOTIFY.replace("三台 Manager Plus 已升级，建议尽快轮换凭证。", "if a < b then see [docs](https://example.com) and `code`");
  const got = parse(raw);
  assert.match(got.message, /a < b/);
  assert.match(got.message, /`code`/);
});

test("html renders state, escaped id, markdown body and collapsible raw source", () => {
  const card = parse(NOTIFY);
  const rendered = html(card, "hb7", false, (text) => `<md>${text}</md>`);
  assert.match(rendered, /data-decision="NOTIFY"/);
  assert.match(rendered, /<span class="hb-dot"/);
  assert.match(rendered, />cliproxyapi</);
  assert.match(rendered, />需通知</);
  assert.match(rendered, /<md>三台 Manager Plus/);
  assert.match(rendered, /data-i="hb7"/);
  assert.doesNotMatch(rendered, /<details[^>]* open/);
  assert.match(rendered, /<pre>&lt;heartbeat&gt;/);
  // The raw envelope survives verbatim (escaped) for review and copying.
  assert.match(rendered, /&lt;decision&gt;NOTIFY&lt;\/decision&gt;/);
});

test("html marks DONT_NOTIFY with the silent label and honors the open state", () => {
  const card = parse(NOTIFY.replace("NOTIFY", "DONT_NOTIFY"));
  const rendered = html(card, "hb8", true);
  assert.match(rendered, /data-decision="DONT_NOTIFY"/);
  assert.match(rendered, />静默</);
  assert.match(rendered, /<details[^>]* open/);
});

test("escapes html-active automation ids", () => {
  const card = parse(NOTIFY.replace("cliproxyapi", 'a"><img src=x>'));
  const rendered = html(card, "hb9", false, (text) => text);
  assert.match(rendered, /title="a&quot;&gt;&lt;img src=x&gt;"/);
  assert.doesNotMatch(rendered, /<img/);
});
