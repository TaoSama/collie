import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");

function strip({ pending = [], pinned = [], agents = [], open = false } = {}) {
  const elements = new Map(["#pending-wrap", "#pending-bar", "#pending-list"].map((id) => [id, {
    classList: { toggle() {}, remove() {} },
    querySelector: () => null,
  }]));
  let click;
  elements.get("#pending-wrap").addEventListener = (_, fn) => { click = fn; };
  const jumps = [];
  const ctx = vm.createContext({
    $: (id) => elements.get(id),
    activePending: () => pending, activePinned: () => pinned,
    state: { agents }, pendingOpen: open, pendingBarSig: "", pendingListSig: "",
    title: (agent) => agent.name, machineName: (name) => name, KIND_LABEL: { claude: "Claude" },
    esc: (s) => String(s).replaceAll("<", "&lt;"),
    sepTime: (at) => at, pinDisplaySummary: (p) => p.summary,
    ICON_PIN: "", ICON_X: "", updateSuperJump() {},
    jumpToEntry: (id) => jumps.push(id), location: { hash: "#/collie" },
  });
  vm.runInContext(app.slice(app.indexOf("  function renderPendingBar()"), app.indexOf("  async function dismissPending(")), ctx);
  vm.runInContext(app.slice(app.indexOf('  $("#pending-wrap").addEventListener("click"'), app.indexOf('  document.addEventListener("click", (ev) => {\n    if (pendingOpen')), ctx);
  ctx.renderPendingBar();
  const act = (selector, el, modifiers = {}) => click({
    ...modifiers, target: { closest: (s) => s === selector ? el : null }, preventDefault() {},
  });
  return { bar: elements.get("#pending-bar"), list: elements.get("#pending-list"), act, jumps, ctx };
}

const approval = { pane_id: "w1:p1@node", name: "<Review", kind: "claude", machine: "node", status: "blocked" };
const pin = { id: "e1", summary: "Read this", at: "12:00" };

test("groups live approvals with pending checks and choices, counting overlapping pins once", () => {
  const { bar, list } = strip({
    pending: [{ ...pin, check: true }, { id: "e2", summary: "Choose a date", options: ["Tuesday"], at: "12:01" }],
    pinned: [pin], agents: [approval, { ...approval, pane_id: "w2:p1", status: "idle" }], open: true,
  });
  assert.match(bar.innerHTML, /待你确认 \(2\) · 待你回复 \(1\) · 已钉住 \(1\)/);
  assert.match(list.innerHTML, /待你确认<span>2<\/span>/);
  assert.match(list.innerHTML, /待你回复<span>1<\/span>/);
  assert.match(list.innerHTML, /请选择/);
  assert.match(list.innerHTML, /请查看/);
  assert.match(list.innerHTML, /&lt;Review/);
  assert.equal((list.innerHTML.match(/data-goto-pending="e1"/g) || []).length, 1);
  assert.doesNotMatch(list.innerHTML, /w2/);
});

test("the only approval links to the original pane in one click", () => {
  const { bar, list, act, ctx } = strip({ agents: [approval], open: true });
  const hash = "#/d/pane/w1%3Ap1%40node";
  assert.match(bar.innerHTML, /data-goto-reply href="#\/d\/pane\/w1%3Ap1%40node"/);
  assert.equal(list.hidden, true);
  act("a[data-goto-reply]", { hash }, { ctrlKey: true });
  assert.equal(ctx.location.hash, "#/collie");
  act("a[data-goto-reply]", { hash });
  assert.equal(ctx.location.hash, hash);
});

test("Ctrl and Command clicks on a pending message still jump to that message", () => {
  const { bar, act, jumps } = strip({ pending: [{ ...pin, check: true }] });
  assert.match(bar.innerHTML, /data-goto-pending="e1"/);
  for (const modifier of ["ctrlKey", "metaKey"]) {
    act("[data-goto-pending]", { dataset: { gotoPending: "e1" } }, { [modifier]: true });
  }
  assert.deepEqual(jumps, ["e1", "e1"]);
});
