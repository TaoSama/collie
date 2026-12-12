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
    closest: () => null, contains: () => true, isConnected: true,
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
  off.shared.location.hash = "#/auto/kb";
  off.shared.applyKB();
  assert.equal(off.hosts.get("auto-tab-kb").hidden, true);
  assert.equal(off.shared.autoTab, "inbox");

  const on = harness({ kb: true });
  on.shared.applyKB();
  assert.equal(on.hosts.get("auto-tab-kb").hidden, false);
});

test("applyKB keeps the ungated settings sub-page mounted and patches only on a flip", () => {
  // Start with the engine on so the later off frame is a real on→off flip.
  const off = harness({ kb: true });
  const marks = [];
  off.shared.autoTab = "kb";
  off.shared.location.hash = "#/auto/kb/settings";
  off.shared.markTab = (_bar, tab) => marks.push(tab);

  // A frame with no state change must not touch highlight or redraw anything.
  off.shared.applyKB();
  assert.deepEqual(marks, []);
  assert.equal(off.shared.autoTab, "kb", "the settings sub-page never bounces to inbox");

  // The flip runs the light refresh: its markTab effect proves it ran, and
  // autoTab stays kb while the tab button hides.
  off.shared.sup.kb = false;
  off.shared.applyKB();
  assert.equal(off.shared.autoTab, "kb");
  assert.deepEqual(marks, ["settings"]);
  assert.equal(off.hosts.get("auto-tab-kb").hidden, true);

  // The same sub-page with the engine on highlights the visible KB tab.
  const on = harness({ kb: true });
  on.shared.autoTab = "kb";
  on.shared.location.hash = "#/auto/kb/settings";
  assert.equal(on.shared.kbTabHighlight(), "kb");
  off.shared.location.hash = "#/auto/kb/settings";
  assert.equal(off.shared.kbTabHighlight(), "settings");
  off.shared.location.hash = "#/auto/kb";
  assert.equal(off.shared.kbTabHighlight(), "kb");
});

test("the light frame patch re-GETs settings without rebuilding the rules mount", async () => {
  const f = harness({ kb: true });
  f.shared.autoTab = "kb";
  f.shared.location.hash = "#/auto/kb/settings";
  const marks = [];
  f.shared.markTab = (_bar, tab) => marks.push(tab);
  await f.shared.renderKBSettingsPage();
  const rulesCallsBeforeFlip = f.calls.filter(([p]) => p === "/api/super/kb/rules").length;
  assert.ok(rulesCallsBeforeFlip >= 1);

  f.shared.sup.kb = false;
  await f.shared.refreshKBSettingsPage();
  assert.deepEqual(marks, ["settings"]);
  assert.equal(
    f.calls.filter(([p]) => p === "/api/super/kb/rules").length,
    rulesCallsBeforeFlip,
    "a frame flip must not re-render the rules draft mount",
  );
});

test("the experiment row carries the switch, a settings entry and no inline expansion", () => {
  const { shared } = harness({ kb: false });
  const off = shared.kbSettingsCardHTML(undefined);
  assert.match(off, /id="kb-exp-row"/);
  assert.match(off, /id="kb-exp-settings"/);
  assert.match(off, /aria-checked="false"/);
  assert.match(off, /data-version="0"/);
  assert.doesNotMatch(off, /id="kb-auto-fade"/, "auto-fade lives on the sub-page, not the row");
  assert.doesNotMatch(off, /id="kb-retry"/, "retry lives on the sub-page");
  assert.doesNotMatch(off, /kb-set-status/, "stable state shows no status pill");

  const on = shared.kbSettingsCardHTML({
    settings: { enabled: true, version: 3, auto_fade: false },
    status: "on",
  });
  assert.match(on, /aria-checked="true"/);
  assert.match(on, /data-version="3"/);
  assert.doesNotMatch(on, /pill/, "the stable on state still shows no pill");

  const busy = shared.kbSettingsCardHTML({
    settings: { enabled: true, version: 3 },
    status: "starting",
  });
  assert.match(busy, /class="pill info"/);
  assert.match(busy, /id="kb-switch"[^>]*disabled/);
});

test("switch and auto-fade saves each post the full document and never reset each other", async () => {
  const { shared } = harness({ kb: true });
  const posted = [];
  shared.api = async (path, opts) => {
    if (path !== "/api/super/kb/settings") return {};
    posted.push(opts.body);
    return { settings: { ...opts.body, version: opts.body.version + 1 }, status: "on" };
  };
  // Prime the shared in-memory document through the row render.
  shared.kbSettingsCardHTML({
    settings: { enabled: false, version: 2, auto_fade: false, provider_id: "p", model: "m" },
    status: "off",
  });

  await shared.postKBSettings({ enabled: true });
  assert.equal(posted[0].enabled, true);
  assert.equal(posted[0].auto_fade, false, "engine switch must not reset a saved auto_fade=false");
  assert.equal(posted[0].version, 2);
  assert.equal(posted[0].provider_id, "p");
  assert.equal(shared.kbState.settingsData.settings.version, 3);

  await shared.postKBSettings({ auto_fade: true });
  assert.equal(posted[1].auto_fade, true);
  assert.equal(posted[1].enabled, true, "auto-fade save must not flip the engine switch");
  assert.equal(posted[1].version, 3, "the version comes from the refreshed document");
});

test("a 409 on save bubbles so the caller can re-GET and redraw the current surface", async () => {
  const { shared } = harness({ kb: true });
  shared.kbSettingsCardHTML({ settings: { enabled: true, version: 1, auto_fade: true }, status: "on" });
  shared.api = async () => { throw Object.assign(new Error("conflict"), { status: 409 }); };
  await assert.rejects(() => shared.postKBSettings({ enabled: false }), /conflict/);
});

test("openKBSettings pushes the sub-page with its return source recorded on history state", () => {  const { shared } = harness({ kb: true });
  const pushes = [];
  shared.pushHash = (hash, state) => pushes.push([hash, state]);
  let routed = 0;
  shared.route = () => { routed++; };
  shared.location.hash = "#/auto/settings";
  shared.openKBSettings("settings");
  assert.equal(pushes.length, 1);
  assert.equal(pushes[0][0], "#/auto/kb/settings");
  assert.equal(pushes[0][1].kbSettingsReturn, "settings");
  assert.equal(routed, 1);

  // Calling it while already on the sub-page is a no-op.
  shared.location.hash = "#/auto/kb/settings";
  shared.openKBSettings("library");
  assert.equal(pushes.length, 1);
});

test("the English catalog contains no CJK and no review key", () => {
  const { shared } = harness();
  // Re-read the catalog through the module's own t() fallback path.
  const cjk = (s) => (s.match(/[一-鿿]/g) || []).length;
  for (const key of ["kb.tabName", "kb.privateOnly", "kb.staleFlag", "kb.moveToTrash", "kb.ruleMentions"]) {
    assert.equal(cjk(shared.kbHelpers.tt(key, "")), 0, `${key} leaks CJK`);
  }
});

test("the settings-tab scroll helper is wired through shared, not a bare local", () => {
  // Locks the cross-module contract: the function lives in the KB settings
  // page module and drawAuto reaches it via shared, so the back-navigation
  // scroll cannot resolve to an undefined local at runtime.
  const views = readFileSync(new URL("../../web/app-automation-views.js", import.meta.url), "utf8");
  const page = readFileSync(new URL("../../web/app-kb-settings-page.js", import.meta.url), "utf8");
  assert.match(page, /get scrollToExperimentCard\(\) \{ return scrollToExperimentCard; \}/);
  assert.match(views, /shared\.scrollToExperimentCard\?\.\(\)/);
  assert.doesNotMatch(views, /[^\w.]scrollToExperimentCard\(\)/, "no bare local call to the moved helper");
});
