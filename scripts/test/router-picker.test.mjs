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

test("only the chat menu shows the force restart label and warning", async () => {
  const html = readFileSync(new URL("../../web/index.html", import.meta.url), "utf8");
  const menu = html.match(/<div class="menu" id="collie-menu" hidden>([\s\S]*?)<\/div>/)?.[1];
  assert.match(menu, /<button data-act="router-restart">强制重启 Collie<\/button>/);

  const start = app.indexOf('      if (act === "router-restart" ||');
  const restart = vm.runInNewContext(`(async (act, e, ask, api, toast) => {${app.slice(start, app.indexOf('      if (act === "pause")', start))}})`);
  const cases = [
    { act: "router-restart", menu: true, title: "强制重启 Collie？", ok: "强制重启", text: /不会让当前会话交接记忆.*排队消息不会丢/, path: "restart" },
    { act: "router-restart", menu: false, title: "重启 Collie？", ok: "重启", text: /读自己的记忆/, path: "restart" },
    { act: "router-restart-with-handover", menu: false, title: "重启 Collie？", ok: "重启", text: /先整理记忆/, path: "restart-with-handover" },
  ];
  for (const tc of cases) {
    const e = { target: { closest: (selector) => tc.menu && selector === "#collie-menu" } };
    const prompts = [], calls = [];
    for (const confirm of [false, true]) {
      await restart(tc.act, e, (opts) => { prompts.push(opts); return confirm; },
        (path, opts) => { calls.push([path, opts.method]); return {}; }, () => {});
      assert.equal(prompts.at(-1)?.title, tc.title);
      assert.equal(prompts.at(-1)?.ok, tc.ok);
      assert.match(prompts.at(-1)?.text, tc.text);
      assert.deepEqual(calls, confirm ? [["/api/super/router/" + tc.path, "POST"]] : []);
    }
  }
});

test("pending settings hide the fresh-session label and recovery describes its actual action", () => {
  const router = { alive: true, kind: "claude", pending: true, launch_model: "sonnet" };
  const selected = { kind: "claude", machine: "", alias: "", model: "sonnet", effort: "" };
  assert.equal(routerPickerLabel(router, "switch", selected), "交接并切换");
  assert.equal(routerPickerLabel({ ...router, problem: "unconfirmed" }, "recovery", selected), "换会话重试");
  assert.equal(routerPickerLabel({ ...router, problem: "" }, "recovery", selected), "交接并切换");
});
