import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const source = app.slice(app.indexOf("  function routerPickerSelection("), app.indexOf("  async function openRouterPicker("));
const { routerPickerSelection, routerPickerLabel } = vm.runInNewContext(source + "\n({ routerPickerSelection, routerPickerLabel })", {
  shortKind: (kind) => kind === "antigravity" ? "agy" : kind,
});

test("the switch action compares all five launch selections", () => {
  const router = { alive: true, kind: "agy", machine: "laptop", launch_model: "model", launch_effort: "medium" };
  const form = { elements: {
    router_kind: { value: "antigravity" },
    router_machine: { value: "laptop" },
    router_alias: { value: "" },
    router_model: { value: "model", disabled: false },
    router_effort: { value: "medium", disabled: false },
  } };
  const label = () => routerPickerLabel(router, "switch", routerPickerSelection(form));
  assert.equal(label(), "交接并换新会话");
  for (const [field, replacement] of [
    ["router_kind", "codex"], ["router_machine", ""], ["router_alias", "local"],
    ["router_model", "new-model"], ["router_effort", "high"],
  ]) {
    const original = form.elements[field].value;
    form.elements[field].value = replacement;
    assert.equal(label(), "交接并切换", field);
    form.elements[field].value = original;
    assert.equal(label(), "交接并换新会话", field);
  }
  assert.equal(routerPickerLabel({ ...router, alive: false }, "recovery", routerPickerSelection(form)), "重试启动");
  assert.equal(routerPickerLabel({ ...router, alive: false }, "start", routerPickerSelection(form)), "启动");
});

test("an alias owns the model field used for both the label and submission", () => {
  const router = { alive: true, kind: "claude", alias: "pinned" };
  const form = { elements: {
    router_kind: { value: "claude" },
    router_machine: { value: "" },
    router_alias: { value: "pinned" },
    router_model: { value: "model-from-alias", disabled: true },
    router_effort: { value: "default", disabled: true },
  } };
  const selection = routerPickerSelection(form);
  assert.equal(selection.model, "");
  assert.equal(selection.effort, "");
  assert.equal(routerPickerLabel(router, "switch", selection), "交接并换新会话");
});
