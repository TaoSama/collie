import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");

function kbFixture(sup = {}) {
  const calls = [];
  const nav = { hidden: false };
  const shared = {
    sup,
    view: "kb",
    esc: String,
    ico: (name) => `<i data-ico="${name}"></i>`,
    $: (sel) => (sel === "#nav-kb" ? nav : null),
    api: async (path, opts) => { calls.push([path, opts]); return {}; },
    toast() {},
    location: { hash: "#/kb" },
  };
  const location = shared.location;
  let module;
  vm.runInNewContext(readWeb("app-kb.js"), {
    collieApp: { register: (fn) => { module = fn; } },
    document: { addEventListener() {} },
    globalThis: {},
    location,
  });
  const gen = module(shared);
  Object.defineProperties(shared, Object.getOwnPropertyDescriptors(gen.next().value));
  gen.next();
  return { shared, calls, nav, location };
}

test("KB entry is gated on the strict boolean true from the server frame", () => {
  assert.equal(kbFixture({}).shared.kbOn(), false);
  assert.equal(kbFixture({ kb: false }).shared.kbOn(), false);
  assert.equal(kbFixture({ kb: "true" }).shared.kbOn(), false);
  assert.equal(kbFixture({ kb: undefined }).shared.kbOn(), false);
  assert.equal(kbFixture({ kb: true, kb_status: "on" }).shared.kbOn(), true);
});

test("applyKB hides the nav entry while off and bounces an open KB view", () => {
  const off = kbFixture({ kb: false });
  off.shared.applyKB();
  assert.equal(off.nav.hidden, true);
  assert.equal(off.location.hash, "#/collie");

  const on = kbFixture({ kb: true });
  on.shared.view = "auto";
  on.shared.applyKB();
  assert.equal(on.nav.hidden, false);
  assert.equal(on.location.hash, "#/kb", "a non-KB view must not be redirected");
});

test("the experiment card defaults to an off switch carrying the persisted version", () => {
  const { shared } = kbFixture({ kb: false });
  const off = shared.kbSettingsCardHTML(undefined);
  assert.match(off, /aria-checked="false"/);
  assert.match(off, /data-version="0"/);
  const on = shared.kbSettingsCardHTML({
    settings: { enabled: true, version: 3, auto_topics: true, auto_fade: false },
    status: "on",
  });
  assert.match(on, /aria-checked="true"/);
  assert.match(on, /data-version="3"/);
  assert.match(on, /id="kb-auto-fade"[^>]*>/); // unchecked auto-fade still renders
});

test("saving the card posts the revision and reloads after a 409 conflict", async () => {
  const reloads = [];
  const { shared } = kbFixture({ kb: true });
  shared.invalidateSuperSettings = () => reloads.push("invalidate");
  shared.loadAuto = () => reloads.push("load");
  const posted = [];
  let attempt = 0;
  shared.api = async (path, opts) => {
    if (path !== "/api/super/kb/settings") return {};
    attempt += 1;
    if (attempt === 1) throw Object.assign(new Error("conflict"), { status: 409 });
    posted.push(opts.body);
    return { settings: { enabled: true, version: 4 } };
  };
  const section = {
    querySelector: (sel) => {
      if (sel === "#kb-switch") return { getAttribute: () => "true", dataset: { version: "3" }, disabled: false };
      return { checked: true };
    },
  };
  await assert.rejects(() => shared.saveKBSettingsCard(section), /conflict/);
  assert.deepEqual(reloads, ["invalidate", "load"]);
  assert.ok(await shared.saveKBSettingsCard(section));
  assert.equal(posted[0].version, 3);
  assert.equal(posted[0].enabled, true);
});
