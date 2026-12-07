import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");

function panelFixture(leaders) {
  const shared = { sup: { leaders }, esc: String, ico: () => "" };
  let module;
  vm.runInNewContext(readWeb("app-leader-panel.js"), {
    collieApp: { register: (fn) => { module = fn; } },
    document: { addEventListener() {} },
  });
  const leader = module(shared);
  Object.defineProperties(shared, Object.getOwnPropertyDescriptors(leader.next().value));
  leader.next();
  return shared;
}

test("Leader history stays out of the active task group and keeps aggregate counts", () => {
  const shared = panelFixture([
    { id: "live", state: "running", title: "active goal", child_counts: { total: 30, completed: 27 } },
    { id: "done", state: "completed", title: "finished goal" },
    { id: "failed", state: "failed", title: "failed goal" },
    { id: "stopped", state: "stopped", title: "stopped goal" },
    { id: "child", parent: "live", state: "completed", title: "child row" },
  ]);
  const active = shared.leaderListHTML();
  assert.match(active, /active goal/);
  assert.match(active, /27 \/ 30 个子会话已完成/);
  assert.doesNotMatch(active, /finished goal|failed goal|stopped goal|child row/);
  const history = shared.leaderListHTML(true);
  assert.match(history, /finished goal/);
  assert.match(history, /failed goal/);
  assert.match(history, /stopped goal/);
  assert.doesNotMatch(history, /active goal|child row/);
});

function settingsFixture(shared = {}) {
  let module;
  const events = {};
  vm.runInNewContext(readWeb("app-automation-views.js"), {
    collieApp: { register: (fn) => { module = fn; } },
    document: { addEventListener(type, handler) { events[type] = handler; } },
  });
  const views = module({ ico: () => "", ...shared });
  const exports = views.next().value;
  views.next();
  return {
    render: exports.leaderSettingsHTML,
    draft: exports.leaderSettingsDraft,
    save: exports.saveLeaderSettings,
    events,
  };
}

test("Leader settings give runnable syntax and reveal the current concurrency limit when enabled", () => {
  const { render } = settingsFixture();
  const html = render();
  assert.match(html, /role="switch"[\s\S]+aria-checked="false"/);
  assert.match(html, /id="leader-limit-row" hidden/);
  assert.match(html, /<code>\/goal 任务<\/code>/);
  assert.match(html, /<code>\/goal alias 任务<\/code>/);
  assert.match(html, /<code>\/goal ccx 去 macbook 执行发布验收<\/code>/);
  assert.doesNotMatch(html, /\[alias\]|不要|无需/);
  const enabled = render({ experimental_leader_mode: true, experimental_leader_max_children: 10 });
  assert.doesNotMatch(enabled, /id="leader-limit-row" hidden/);
  assert.match(enabled, /单任务并发上限/);
  assert.match(enabled, /type="number" min="1" max="20" step="1"[\s\S]+value="10"/);
  assert.match(render({ experimental_leader_mode: true }), /value="6"/);
});

test("Experimental settings sit inside the settings form above actions and only launcher aliases stay at the bottom", () => {
  let module;
  vm.runInNewContext(readWeb("app-automation-settings.js"), {
    collieApp: { register: (fn) => { module = fn; } },
    document: { addEventListener() {} },
  });
  const { render: leaderSettingsHTML } = settingsFixture();
  const settings = module({
    esc: String, ico: () => "", tilde: String, machineChoices: () => [],
    $: () => ({ addEventListener() {} }), EFFORT_LABEL: {}, leaderSettingsHTML,
  });
  const { settingsHTML } = settings.next().value;
  settings.next();
  const [form, afterForm] = settingsHTML({ settings: {} }).split("</form>");
  assert.match(form, /id="settings-form"[\s\S]*id="leader-mode-settings"[\s\S]*class="set-actions"/);
  assert.doesNotMatch(form, /id="alias-list"/);
  assert.doesNotMatch(afterForm, /id="leader-mode-settings"/);
  assert.match(afterForm, /id="alias-list"/);
});

test("Experimental switches stage changes locally and Leader settings save with revision and validation", async () => {
  const calls = [], autoData = { settings: {} };
  const { events, draft, save } = settingsFixture({
    autoData, invalidateSuperSettings() {},
    api: async (path, { body }) => {
      calls.push([path, { ...body }]);
      return { ...body, version: body.version + 1 };
    },
  });
  const row = { hidden: true };
  const section = {
    querySelector: (selector) => ({ "#leader-mode-switch": button, "#leader-max-children": input, "#leader-limit-row": row })[selector],
    classList: { remove() {} },
  };
  let checked = "false", topicsChecked = "false";
  const button = {
    id: "leader-mode-switch", dataset: { saved: "false", version: "3" },
    closest: (selector) => selector === "section" ? section : button,
    getAttribute: () => checked, setAttribute: (_name, value) => { checked = value; },
  };
  const topicsButton = {
    id: "topics-goals-switch",
    closest: () => topicsButton,
    getAttribute: () => topicsChecked, setAttribute: (_name, value) => { topicsChecked = value; },
  };
  const input = {
    id: "leader-max-children", defaultValue: "6", value: "6", disabled: true, closest: () => section,
    get valueAsNumber() { return this.value === "" ? NaN : Number(this.value); },
  };

  assert.equal(draft(section).dirty, false);
  events.click({ target: button });
  events.click({ target: topicsButton });
  assert.equal(checked, "true");
  assert.equal(topicsChecked, "true");
  assert.equal(row.hidden, false);
  assert.equal(input.disabled, false);
  assert.equal(calls.length, 0);

  input.value = "2";
  await save(section);
  assert.deepEqual(calls[0], ["/api/super/leader-mode", {
    experimental_leader_mode: true, experimental_leader_max_children: 2, version: 3,
  }]);
  assert.equal(autoData.settings.leader_mode.version, 4);
  assert.equal(button.dataset.saved, "true");
  assert.equal(draft(section).dirty, false);

  for (const invalid of ["0", "21", "3.5", ""]) {
    input.value = invalid;
    const state = draft(section);
    assert.equal(state.valid, false);
    assert.equal(state.error, "单任务并发上限须为 1 至 20 的整数");
  }
  assert.equal(calls.length, 1);

  input.value = "2";
  events.click({ target: button });
  assert.equal(row.hidden, true);
  assert.equal(input.disabled, true);
  await save(section);
  assert.deepEqual(calls[1], ["/api/super/leader-mode", {
    experimental_leader_mode: false, experimental_leader_max_children: 2, version: 4,
  }]);
});

test("Leader sidebar tree leaves row actions and the toggle inside the parent row", () => {
  const source = readWeb("app-sidebar.js");
  const start = source.indexOf("  function sideSessionHTML(");
  const end = source.indexOf("  function panePresentation(", start);
  assert.ok(start >= 0 && end > start);
  const render = vm.runInNewContext(source.slice(start, end) + "\nsideSessionHTML", {
    rowActsHTML: () => '<span class="row-acts">actions</span>',
    sessionRowHTML: () => '<a class="item">title</a>',
  });
  const html = render({}, { id: "root", tree: {
    toggle: '<button class="leader-tree-toggle">toggle</button>',
    list: '<ul class="leader-tree"><li>child</li></ul>',
  } });
  assert.match(html, /<div class="srow leader-parent-line">.*row-acts.*leader-tree-toggle.*<\/div><ul class="leader-tree">/);
});
