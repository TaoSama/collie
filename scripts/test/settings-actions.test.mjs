import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const values = source.indexOf("  function workerAgentValues(");
const start = source.indexOf("  function settingsValues(");
const end = source.indexOf("  function bindAgentSettings(", start);

function fixture({ confirm = true, fail = false } = {}) {
  const saved = { router_kind: "claude", worker_kind: "claude", worker_cwd: "~" };
  const handlers = {}, actions = [{}, {}], calls = [], messages = [];
  const form = {
    querySelectorAll: () => actions,
    addEventListener: (event, fn) => { handlers[event] = fn; },
    reportValidity: () => true,
  };
  for (const [field, value] of Object.entries({
    ...saved, router_machine: "", router_alias: "", router_args: "", router_model: "", router_effort: "",
    worker_alias: "", worker_model: "", worker_effort: "", reply_chars: 200, stall_minutes: 20,
    rotate_pct: 60, dream_at: "04:00", notify_webhook: "", notify_level: "quiet", worker_title: "topic",
    auto_archive_hours: 24,
  })) form[field] = { value: String(value) };
  for (const field of ["notify_lark", "bypass", "paused", "auto_archive"]) {
    form[field] = { checked: field === "bypass", addEventListener() {} };
  }
  actions[0].addEventListener = (event, fn) => { handlers[event] = fn; };

  vm.runInNewContext(source.slice(values, source.indexOf("  const routerMachineField", values)) +
    source.slice(start, end) + "bindSettings(form, saved);", {
    form, saved, bindAgentSettings() {}, renderAliasList: async () => {},
    invalidateSuperSettings() {}, renderTarget() {}, fetchAuto: async () => {},
    ask: async () => { calls.push("confirm"); return confirm; },
    toast: (message) => messages.push(message),
    api: async (path, opts) => {
      if (path.endsWith("restart-with-handover")) { calls.push("restart"); return { handover: true }; }
      if (!opts) return { settings: { ...saved, paused: true } };
      calls.push("save");
      if (fail) throw new Error("保存失败");
      Object.assign(saved, opts.body.settings);
      return { settings: { ...saved } };
    },
  });
  return {
    form, saved, calls, messages,
    labels: () => actions.map((button) => button.textContent),
    change: () => handlers.change(),
    clickSecondary: () => handlers.click(),
    submit: async () => {
      handlers.submit({ preventDefault() {} });
      await new Promise((resolve) => setImmediate(resolve));
    },
  };
}

const ordinary = ["重启 Collie", "保存"];
const launch = ["仅保存", "保存并重启"];

test("all seven launch settings change the actions until reverted", () => {
  const f = fixture();
  for (const [field, key, value] of [
    ["router_kind", "value", "codex"], ["router_machine", "value", "laptop"],
    ["router_alias", "value", "local"], ["router_args", "value", "--example"],
    ["router_model", "value", "sonnet"], ["router_effort", "value", "high"],
    ["bypass", "checked", false],
  ]) {
    const original = f.form[field][key];
    f.form[field][key] = value;
    f.change();
    assert.deepEqual(f.labels(), launch, field);
    f.form[field][key] = original;
    f.change();
    assert.deepEqual(f.labels(), ordinary, field);
  }
  f.form.worker_cwd.value = "~/projects";
  f.change();
  assert.deepEqual(f.labels(), ordinary);
});

test("save only applies launch settings without requesting a restart", async () => {
  const f = fixture();
  f.form.bypass.checked = false;
  f.change();
  await f.clickSecondary();
  assert.equal(f.saved.ask_permissions, true);
  assert.deepEqual(f.calls, ["save"]);
  assert.deepEqual(f.labels(), ordinary);
  assert.match(f.messages[0], /重启 Collie 后生效/);
});

test("save and restart waits for confirmation and a successful save", async () => {
  for (const [options, calls] of [
    [{}, ["confirm", "save", "restart"]],
    [{ confirm: false }, ["confirm"]],
    [{ fail: true }, ["confirm", "save"]],
  ]) {
    const f = fixture(options);
    f.form.bypass.checked = false;
    f.change();
    await f.submit();
    assert.deepEqual(f.calls, calls);
    if (options.fail) assert.deepEqual(f.messages, ["保存失败"]);
  }
});

test("ordinary save skips restart and ordinary restart saves edited values first", async () => {
  const f = fixture();
  f.form.worker_cwd.value = "~/projects";
  await f.submit();
  assert.deepEqual(f.calls, ["save"]);
  assert.equal(f.saved.worker_cwd, "~/projects");

  const g = fixture();
  g.form.worker_cwd.value = "~/projects";
  await g.clickSecondary();
  assert.deepEqual(g.calls, ["confirm", "save", "restart"]);
  assert.equal(g.saved.worker_cwd, "~/projects");
  assert.equal(g.saved.paused, true, "keep the latest value of an unedited field");

  const h = fixture();
  await h.clickSecondary();
  assert.deepEqual(h.calls, ["confirm", "restart"]);
});
