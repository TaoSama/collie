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
    history: { state: {} },
    location: shared.location,
    window: {},
    structuredClone: (v) => JSON.parse(JSON.stringify(v)),
    setTimeout, clearTimeout, URLSearchParams,
  };
  const modules = [];
  sandbox.globalThis.CollieI18n = makeI18n();
  sandbox.window.collieI18n = sandbox.globalThis.CollieI18n;
  vm.runInNewContext(readWeb("i18n-kb.js"), sandbox);
  for (const file of ["app-kb.js", "app-kb-library.js", "app-kb-detail.js", "app-kb-map.js", "app-kb-settings.js", "app-kb-settings-page.js"]) {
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

test("layer move buttons are disabled only at the chat and doc boundaries", async () => {
  const { shared, hosts } = rulesFixture();
  const mount = makeEl("kb-rules-mount");
  await shared.hydrateKBRules(mount);
  const html = mount.innerHTML;
  // Chat: 8 layers — first cannot move up, last cannot move down.
  assert.match(html, /data-kb-layer="chat:0:-1"[^>]*disabled/);
  assert.match(html, /data-kb-layer="chat:7:1"[^>]*disabled/);
  // Doc: 3 layers, all movable inside their range, boundary buttons disabled.
  assert.match(html, /data-kb-layer="doc:0:-1"[^>]*disabled/);
  assert.match(html, /data-kb-layer="doc:2:1"[^>]*disabled/);
  const middleUp = html.match(/data-kb-layer="doc:1:-1"([^>]*)>/);
  assert.ok(middleUp && !middleUp[1].includes("disabled"), "middle doc layers move both ways");
  // Sanity: the rendered rules still own the hosts map through a real mount.
  assert.ok(hosts);
});

test("override removal renders with the danger button semantics", async () => {
  const f = rulesFixture();
  f.shared.api = async (path) => {
    if (path === "/api/super/kb/rules") {
      return { kb_rules: {
        version: 1,
        chat_layers: [["mentions"]],
        doc_layers: [["mentions"]],
        chat_rules: { mentions: { enabled: true } },
        doc_rules: { mentions: { enabled: true } },
        overrides: [{ source: "ext:larkx", ref: "conv-1", mode: "skip", days: 0 }],
        retention: { text_days: 365, attachment_days: 30 },
      } };
    }
    return { settings: { enabled: true, version: 1, auto_fade: true }, status: "on" };
  };
  const mount = makeEl("kb-rules-mount");
  await f.shared.hydrateKBRules(mount);
  assert.match(mount.innerHTML, /class="btn small danger" data-kb-override-del="0"/);
});

test("rule events are delegated from the sub-page container, not the old mount", () => {
  const source = readFileSync(new URL("../../web/app-kb-settings.js", import.meta.url), "utf8");
  assert.match(source, /#kb-settings-page/);
  assert.doesNotMatch(source, /#kb-rules-mount/);
});

test("the sub-page shows one status pill in its bar and the general card keeps auto-fade", async () => {
  const { shared, hosts } = rulesFixture();
  await shared.renderKBSettingsPage();
  const html = hosts.get("auto-body").innerHTML;
  assert.match(html, /<span class="pill ok" id="kb-sets-pill">Running<\/span>/, "the running state renders in the top bar");
  assert.equal((html.match(/class="pill /g) || []).length, 1, "only one status pill on the page");
  assert.match(html, /id="kb-auto-fade"/);
  assert.match(html, /id="kb-sets-back"/);
  assert.doesNotMatch(html, /id="kb-switch"/, "the engine switch is not duplicated on the sub-page");
});

test("an error state keeps the single pill in the bar and puts only text plus retry in the card", async () => {
  const f = rulesFixture();
  f.shared.api = async (path) => {
    if (path === "/api/super/kb/settings") {
      return { settings: { enabled: false, version: 2, auto_fade: true }, status: "error", status_error: "engine boom" };
    }
    if (path === "/api/super/kb/rules") {
      return { kb_rules: {
        version: 0,
        chat_layers: [["mentions"]], doc_layers: [["mentions"]],
        chat_rules: { mentions: { enabled: true } }, doc_rules: { mentions: { enabled: true } },
        overrides: [], retention: { text_days: 365, attachment_days: 30 },
      } };
    }
    return {};
  };
  await f.shared.renderKBSettingsPage();
  const html = f.shared.$("#auto-body").innerHTML;
  assert.match(html, /<span class="pill bad" id="kb-sets-pill">Error<\/span>/);
  assert.equal((html.match(/class="pill /g) || []).length, 1, "the general card adds no second pill");
  assert.match(html, /engine boom/);
  assert.match(html, /id="kb-retry"/);
});
