import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");

function makeI18n() {
  const en = new Map();
  return {
    add(dict) { for (const [k, pair] of Object.entries(dict)) en.set(k, pair[1]); },
    t(key, vars, fallback) {
      const v = en.get(key) ?? fallback;
      if (typeof v === "string" && vars) return v.replace(/\{(\w+)\}/g, (_, m) => String(vars[m] ?? ""));
      return v;
    },
    isEn: () => true,
    applyDOM() {},
  };
}

function makeEl(id) {
  return {
    id, innerHTML: "", hidden: false, value: "", dataset: {},
    classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    setAttribute() {}, getAttribute: () => null,
    addEventListener() {}, append() {}, remove() {}, replaceWith() {},
    querySelector: () => null, querySelectorAll: () => [], focus() {}, closest: () => null, contains: () => true,
  };
}

function rulesFixture() {
  const calls = [];
  const hosts = new Map();
  const shared = {
    sup: { kb: true, kb_status: "on" },
    autoTab: "settings",
    view: "auto",
    esc: String,
    ico: (name) => `<i data-ico="${name}"></i>`,
    $: (sel) => {
      const id = sel.replace(/[#.]/g, "");
      if (!hosts.has(id)) hosts.set(id, makeEl(id));
      return hosts.get(id);
    },
    $$: () => [],
    store: { get: () => null, set() {} },
    toast() {},
    ask: async () => true,
    location: { hash: "#/auto/settings" },
    replaceHash() {},
  };
  const sandbox = {
    collieApp: { register: (fn) => { modules.push(fn); } },
    addEventListener() {},
    document: { addEventListener() {}, createElement: () => makeEl("dynamic"), body: makeEl("body") },
    globalThis: {},
    location: shared.location,
    window: {},
    structuredClone: (v) => JSON.parse(JSON.stringify(v)),
    setTimeout, clearTimeout, URLSearchParams,
  };
  const modules = [];
  sandbox.globalThis.CollieI18n = makeI18n();
  sandbox.window.collieI18n = sandbox.globalThis.CollieI18n;
  vm.runInNewContext(readWeb("i18n-kb.js"), sandbox);
  for (const file of ["app-kb.js", "app-kb-library.js", "app-kb-detail.js", "app-kb-map.js", "app-kb-settings.js"]) {
    vm.runInNewContext(readWeb(file), sandbox);
  }
  for (const fn of modules) {
    const gen = fn(shared);
    Object.defineProperties(shared, Object.getOwnPropertyDescriptors(gen.next().value));
    gen.next();
  }
  shared.api = async (path, opts) => {
    calls.push([path, opts]);
    if (path === "/api/super/kb/rules") {
      return { kb_rules: {
        version: 2,
        chat_layers: [["mentions", "mine"], ["dm"], ["group"], ["bot"], ["official"], ["muted"], ["collapsed"], ["done"]],
        doc_layers: [["mentions", "comment_mentions"], ["authored"], ["viewed"]],
        chat_rules: {
          mentions: { enabled: true, include_all: true }, mine: { enabled: true, context: 50 },
          dm: { enabled: true }, group: { enabled: false }, bot: { enabled: false },
          official: { enabled: false }, muted: { enabled: false }, collapsed: { enabled: false }, done: { enabled: false },
        },
        doc_rules: { mentions: { enabled: true }, comment_mentions: { enabled: true }, authored: { enabled: true }, viewed: { enabled: true } },
        overrides: [],
        retention: { text_days: 365, attachment_days: 30 },
      } };
    }
    if (path === "/api/super/kb/settings") {
      return { settings: { enabled: true, version: 1, auto_fade: true, provider_id: "", model: "" }, status: "on" };
    }
    return {};
  };
  return { shared, calls, hosts };
}

test("the rules mount renders every layered rule, retention inputs and the model card", async () => {
  const { shared, hosts } = rulesFixture();
  const mount = makeEl("kb-rules-mount");
  await shared.hydrateKBRules(mount);
  const html = mount.innerHTML;
  for (const name of ["mentions", "mine", "dm", "group", "bot", "official", "muted", "collapsed", "done"]) {
    assert.match(html, new RegExp(`data-kb-rule-switch="chat:${name}"`), `missing chat rule ${name}`);
  }
  for (const name of ["mentions", "comment_mentions", "authored", "viewed"]) {
    assert.match(html, new RegExp(`data-kb-rule-switch="doc:${name}"`), `missing doc rule ${name}`);
  }
  assert.match(html, /id="kb-text-days"[^>]*value="365"/);
  assert.match(html, /id="kb-attachment-days"[^>]*value="30"/);
  assert.match(html, /No organization model selected/);
});

test("snake_case rule ids render translated labels instead of bare internal keys", async () => {
  const { shared } = rulesFixture();
  const mount = makeEl("kb-rules-mount");
  await shared.hydrateKBRules(mount);
  const html = mount.innerHTML;
  assert.match(html, /Comment mentions/);
  assert.doesNotMatch(html, />\s*comment_mentions\s*</);
  assert.match(html, /Mentions of you/);
});

test("saving posts the full rules document with its optimistic version", async () => {
  const { shared, calls } = rulesFixture();
  // Access the internal draft through a render cycle, then call the API shape
  // the save button uses, locking the wire contract.
  await shared.kbAPI.rules();
  const payload = { version: 2, kb_rules: { version: 2, chat_layers: [], doc_layers: [], chat_rules: {}, doc_rules: {}, overrides: [], retention: { text_days: 100, attachment_days: 20 } } };
  await shared.kbAPI.saveRules(2, payload.kb_rules);
  const post = calls.find(([p, o]) => p === "/api/super/kb/rules" && o?.body);
  assert.ok(post, "rules must be posted to the dedicated endpoint");
  assert.equal(post[1].body.version, 2);
  assert.equal(post[1].body.kb_rules.retention.text_days, 100);
});
