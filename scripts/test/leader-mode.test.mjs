import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");

function panelFixture(leaders) {
  const shared = { sup: { leaders }, esc: String, ico: () => "" };
  const modules = [];
  vm.runInNewContext(readWeb("app-task-panel.js"), {
    collieApp: { register: (module) => modules.push(module) },
    document: { addEventListener() {} },
  });
  const leader = modules[1](shared);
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
  return { render: exports.leaderSettingsHTML, events };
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

test("Leader settings and launcher aliases follow the main settings form in that order", () => {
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
  assert.match(form, /id="settings-form"[\s\S]*class="set-actions"/);
  assert.doesNotMatch(form, /id="(?:leader-mode-settings|alias-list)"/);
  assert.match(afterForm, /id="leader-mode-settings"[\s\S]*id="alias-list"/);
});

test("Leader limit saves independently, keeps the revision and restores invalid edits", async () => {
  const calls = [], toasts = [], autoData = { settings: {} };
  const { events } = settingsFixture({
    autoData, invalidateSuperSettings() {},
    api: async (path, { body }) => {
      calls.push([path, { ...body }]);
      return { ...body, version: body.version + 1 };
    },
    toast: (...args) => toasts.push(args),
  });
  const row = { hidden: true };
  const section = {
    querySelector: (selector) => ({ "#leader-mode-switch": button, "#leader-max-children": input, "#leader-limit-row": row })[selector],
    classList: { remove() {} },
  };
  let checked = "false";
  const button = {
    id: "leader-mode-switch", dataset: { version: "3" },
    closest: (selector) => selector === "section" ? section : button,
    getAttribute: () => checked, setAttribute: (_name, value) => { checked = value; },
  };
  const input = {
    id: "leader-max-children", defaultValue: "6", value: "6", closest: () => section,
    get valueAsNumber() { return this.value === "" ? NaN : Number(this.value); },
  };
  await events.click({ target: button });
  assert.equal(row.hidden, false);
  input.value = "2";
  await events.change({ target: input });
  assert.deepEqual(calls[1], ["/api/super/leader-mode", {
    experimental_leader_mode: true, experimental_leader_max_children: 2, version: 4,
  }]);
  assert.equal(autoData.settings.leader_mode.version, 5);
  assert.deepEqual(toasts.at(-1), ["单任务并发上限已保存"]);
  for (const invalid of ["0", "21", "3.5", ""]) {
    input.value = invalid;
    await events.change({ target: input });
    assert.equal(input.value, "2");
    assert.deepEqual(toasts.at(-1), ["单任务并发上限须为 1 至 20 的整数", "attn"]);
  }
  assert.equal(calls.length, 2);
  await events.click({ target: button });
  assert.equal(row.hidden, true);
  assert.equal(calls[2][1].experimental_leader_max_children, 2);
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
