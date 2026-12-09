import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");

function rulesFixture() {
  const shared = {
    esc: String,
    ico: (name) => `<i data-ico="${name}"></i>`,
    api: async () => ({ kb_rules: {
      version: 2,
      chat_layers: [["mentions", "mine"], ["dm"], ["group"], ["bot"], ["official"], ["muted"], ["collapsed"], ["done"]],
      doc_layers: [["mentions", "comment_mentions"], ["authored"], ["viewed"]],
      chat_rules: {
        mentions: { enabled: true, include_all: true }, mine: { enabled: true, context: 50 },
        dm: { enabled: true }, group: { enabled: false }, bot: { enabled: false },
        official: { enabled: false }, muted: { enabled: false }, collapsed: { enabled: false }, done: { enabled: false },
      },
      doc_rules: { mentions: { enabled: true }, comment_mentions: { enabled: true }, authored: { enabled: true }, viewed: { enabled: true } },
      retention: { text_days: 365, attachment_days: 30 },
    } }),
    toast() {},
    view: "kb",
    openKB() {},
  };
  let module;
  vm.runInNewContext(readWeb("app-kb-settings.js"), {
    collieApp: { register: (fn) => { module = fn; } },
    document: { addEventListener() {}, querySelectorAll: () => [], querySelector: () => null },
    structuredClone: (v) => JSON.parse(JSON.stringify(v)),
    globalThis: {},
  });
  const gen = module(shared);
  Object.defineProperties(shared, Object.getOwnPropertyDescriptors(gen.next().value));
  gen.next();
  return shared;
}

test("the rules page renders every layered rule and the retention inputs", async () => {
  const shared = rulesFixture();
  const html = await shared.renderKBRules();
  for (const name of ["mentions", "mine", "dm", "group", "bot", "official", "muted", "collapsed", "done"]) {
    assert.match(html, new RegExp(`data-kb-rule="chat:${name}"`), `missing chat rule ${name}`);
  }
  for (const name of ["mentions", "comment_mentions", "authored", "viewed"]) {
    assert.match(html, new RegExp(`data-kb-rule="doc:${name}"`), `missing doc rule ${name}`);
  }
  assert.match(html, /id="kb-text-days"[^>]*value="365"/);
  assert.match(html, /id="kb-attachment-days"[^>]*value="30"/);
  assert.match(html, /data-version="2"/);
});
