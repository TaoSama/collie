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

test("Leader settings give runnable syntax and share public machine examples", () => {
  const source = readWeb("app-automation-views.js");
  const start = source.indexOf("  function leaderSettingsHTML(");
  const end = source.indexOf("  function focusLeaderSettings(", start);
  assert.ok(start >= 0 && end > start);
  const render = vm.runInNewContext(source.slice(start, end) + "\nleaderSettingsHTML", { shared: { ico: () => "" } });
  const html = render({ experimental_leader_mode: false });
  assert.match(html, /role="switch"[\s\S]+aria-checked="false"/);
  assert.match(html, /<code>\/goal 任务<\/code>/);
  assert.match(html, /<code>\/goal alias 任务<\/code>/);
  assert.match(html, /<code>\/goal ccx 去 macbook 执行发布验收<\/code>/);
  assert.doesNotMatch(html, /\[alias\]|不要|无需/);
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
