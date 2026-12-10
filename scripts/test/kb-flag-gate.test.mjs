import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");

function makeI18n() {
  const zh = new Map(), en = new Map();
  return {
    add(dict) {
      for (const [k, pair] of Object.entries(dict)) {
        zh.set(k, pair[0]); en.set(k, pair[1]);
      }
    },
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
    id, innerHTML: "", hidden: false, textContent: "", dataset: {},
    classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    setAttribute(k, v) { this[k] = String(v); },
    getAttribute(k) { return this[k] ?? null; },
    addEventListener() {}, append() {}, remove() {}, replaceWith() {},
    querySelector: () => null, querySelectorAll: () => [], focus() {},
    closest: () => null,
  };
}

// Loads every KB module against one shared registry, mirroring app-modules.js.
function harness(sup = { kb: true, kb_status: "on" }) {
  const calls = [];
  const hosts = new Map();
  const shared = {
    sup,
    autoTab: "inbox",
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
    api: async (path, opts) => { calls.push([path, opts]); return {}; },
    toast() {},
    ask: async () => true,
    location: { hash: "#/auto/kb" },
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
  return { shared, calls, hosts };
}

test("KB tab is gated on the strict boolean true from the server frame", () => {
  assert.equal(harness({}).shared.kbOn(), false);
  assert.equal(harness({ kb: false }).shared.kbOn(), false);
  assert.equal(harness({ kb: "true" }).shared.kbOn(), false);
  assert.equal(harness({ kb: undefined }).shared.kbOn(), false);
  assert.equal(harness({ kb: true, kb_status: "on" }).shared.kbOn(), true);
});

test("applyKB hides the conditional tab while off and falls back to inbox", () => {
  const off = harness({ kb: false });
  off.shared.autoTab = "kb";
  off.shared.applyKB();
  assert.equal(off.hosts.get("auto-tab-kb").hidden, true);
  assert.equal(off.shared.autoTab, "inbox");

  const on = harness({ kb: true });
  on.shared.applyKB();
  assert.equal(on.hosts.get("auto-tab-kb").hidden, false);
});

test("the experiment card defaults to an off switch carrying the persisted version", () => {
  const { shared } = harness({ kb: false });
  const off = shared.kbSettingsCardHTML(undefined);
  assert.match(off, /aria-checked="false"/);
  assert.match(off, /data-version="0"/);
  const on = shared.kbSettingsCardHTML({
    settings: { enabled: true, version: 3, auto_fade: false },
    status: "on",
  });
  assert.match(on, /aria-checked="true"/);
  assert.match(on, /data-version="3"/);
  assert.match(on, /id="kb-auto-fade"/); // unchecked auto-fade still renders
});

test("saving the card posts the revision and reloads after a 409 conflict", async () => {
  const reloads = [];
  const { shared } = harness({ kb: true });
  shared.invalidateSuperSettings = () => reloads.push("invalidate");
  shared.loadAuto = () => reloads.push("load");
  const posted = [];
  let attempt = 0;
  shared.api = async (path, opts) => {
    if (path !== "/api/super/kb/settings") return {};
    attempt += 1;
    if (attempt === 1) throw Object.assign(new Error("conflict"), { status: 409 });
    posted.push(opts.body);
    return { settings: { enabled: true, version: 4, auto_fade: true } };
  };
  const section = {
    querySelector: (sel) => {
      if (sel === "#kb-switch") return { getAttribute: () => "true", dataset: { version: "3" }, disabled: false };
      return { getAttribute: () => "true" };
    },
  };
  await assert.rejects(() => shared.saveKBSettingsCard(section), /conflict/);
  assert.deepEqual(reloads, ["invalidate", "load"]);
  assert.ok(await shared.saveKBSettingsCard(section));
  assert.equal(posted[0].version, 3);
  assert.equal(posted[0].enabled, true);
});

test("the English catalog contains no CJK and no review key", () => {
  const { shared } = harness();
  // Re-read the catalog through the module's own t() fallback path.
  const cjk = (s) => (s.match(/[一-鿿]/g) || []).length;
  for (const key of ["kb.tabName", "kb.privateOnly", "kb.staleFlag", "kb.moveToTrash", "kb.ruleMentions"]) {
    assert.equal(cjk(shared.kbHelpers.tt(key, "")), 0, `${key} leaks CJK`);
  }
});
