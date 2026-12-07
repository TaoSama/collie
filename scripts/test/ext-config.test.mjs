import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const source = (path) => readFileSync(new URL("../../" + path, import.meta.url), "utf8");
const manifest = JSON.parse(source("extensions/larkx/collie-extension.json"));

test("document read-back defaults to checked and respects saved false", () => {
  const context = { window: {} };
  for (const file of ["icons.js", "machines.js", "ext-conv.js", "ext-inbox.js", "ext.js"]) {
    vm.runInNewContext(source("web/" + file), context);
  }
  const render = (config) => context.window.collieExt.extPage({
    manifest,
    setting: { id: manifest.id, enabled: false, config },
  }, { machines: [] });
  const checked = /data-ext-config="doc_read_back" checked/;
  assert.match(render(undefined), checked);
  assert.match(render({}), checked);
  assert.match(render({ doc_read_back: true }), checked);
  assert.match(render({ doc_read_back: false }), /data-ext-config="doc_read_back"/);
  assert.doesNotMatch(render({ doc_read_back: false }), checked);
});

test("saving the unchecked document read-back switch submits false", async () => {
  let click;
  let saved;
  const checkbox = { type: "checkbox", dataset: { extConfig: "doc_read_back" }, checked: false };
  const card = { dataset: { ext: manifest.id }, querySelectorAll: () => [checkbox] };
  const button = {
    dataset: {},
    closest: (selector) => selector === "[data-ext]" ? card : null,
    hasAttribute: (name) => name === "data-ext-save",
    matches: () => false,
  };
  const shared = {
    $: () => ({ addEventListener: (_, handler) => { click = handler; } }),
    autoData: {},
    handleInboxToolbar: () => false,
    inboxLark: { click: () => false },
    busy: () => {},
    extConfigure: (id, body) => { saved = { id, body }; return true; },
  };
  vm.runInNewContext(source("web/app-automation-actions.js"), {
    collieApp: { register: (module) => { const run = module(shared); run.next(); run.next(); } },
  });
  await click({ target: { closest: (selector) => selector === "button" ? button : null } });
  assert.equal(saved.id, manifest.id);
  assert.equal(saved.body.config.doc_read_back, false);
});
