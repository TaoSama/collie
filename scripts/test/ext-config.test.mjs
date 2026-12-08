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

test("personal_tone renders as multiline textarea with placeholder and saves empty/non-empty values", async () => {
  const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
  const context = { window: {} };
  for (const file of ["icons.js", "machines.js", "ext-conv.js", "ext-inbox.js", "ext.js"]) {
    vm.runInNewContext(source("web/" + file), context);
  }
  context.window.collieExt.init({ esc, hhmm: String, calendarDate: String, fullTime: String, md: esc, workerHref: () => "" });
  const render = (config) => context.window.collieExt.extPage({
    manifest,
    setting: { id: manifest.id, enabled: false, config },
  }, { machines: [] });

  const emptyHTML = render({});
  assert.match(emptyHTML, /个人口吻/);
  assert.match(emptyHTML, /<textarea data-ext-config="personal_tone" rows="3" placeholder="例如：简短直接、少用感叹号、熟人偏口语…"><\/textarea>/);
  assert.doesNotMatch(emptyHTML, /maxlength=/);

  const filledHTML = render({ personal_tone: "简短直接\n少用感叹号 <test>" });
  assert.match(filledHTML, /<textarea data-ext-config="personal_tone"[^>]*>简短直接\n少用感叹号 &lt;test&gt;<\/textarea>/);

  let click;
  let saved;
  let saveResult = true;
  const switchEl = { type: "checkbox", dataset: { extConfig: "self_mention" }, defaultChecked: true, checked: true };
  const textarea = { type: "textarea", dataset: { extConfig: "personal_tone", extDirty: "1" }, defaultValue: "", value: "简短直接\n熟人偏口语" };
  const card = { dataset: { ext: manifest.id }, querySelectorAll: () => [switchEl, textarea] };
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
    extConfigure: (id, body) => { saved = { id, body }; return saveResult; },
  };
  vm.runInNewContext(source("web/app-automation-actions.js"), {
    collieApp: { register: (module) => { const run = module(shared); run.next(); run.next(); } },
  });
  await click({ target: { closest: (selector) => selector === "button" ? button : null } });
  assert.equal(saved.id, manifest.id);
  assert.equal(saved.body.merge_config, true);
  assert.deepEqual({ ...saved.body.config }, { personal_tone: "简短直接\n熟人偏口语" });
  assert.equal(textarea.dataset.extDirty, undefined);

  // Toggling only an unrelated switch must not submit untouched personal_tone.
  switchEl.checked = false;
  switchEl.dataset.extDirty = "1";
  textarea.defaultValue = "";
  textarea.value = "";
  await click({ target: { closest: (selector) => selector === "button" ? button : null } });
  assert.equal(saved.body.merge_config, true);
  assert.deepEqual({ ...saved.body.config }, { self_mention: false });
  assert.equal(Object.hasOwn(saved.body.config, "personal_tone"), false);

  // Explicitly clearing personal_tone submits "" and retains extDirty if save fails.
  textarea.dataset.extDirty = "1";
  textarea.value = "";
  saveResult = false;
  await click({ target: { closest: (selector) => selector === "button" ? button : null } });
  assert.deepEqual({ ...saved.body.config }, { personal_tone: "" });
  assert.equal(textarea.dataset.extDirty, "1");
});
