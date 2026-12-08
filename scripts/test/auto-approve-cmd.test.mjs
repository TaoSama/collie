import { readAppSource } from "./app-source.cjs";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import vm from "node:vm";

const ROOT = join(import.meta.dirname, "../..");
const readWeb = (name) => readFileSync(join(ROOT, "web", name), "utf8");
const source = readAppSource();
const values = source.indexOf("  function workerAgentValues(");
const start = source.indexOf("  const showRouterArgs =");
const end = source.indexOf("  function bindAgentSettings(", start);

function renderSettings(settings = {}, lang = "zh") {
  let i18n = null;
  if (lang) {
    const ctx = { window: {}, document: { documentElement: { lang: lang === "en" ? "en" : "zh-CN", dataset: { lang, langPref: lang } } }, navigator: { language: lang === "en" ? "en-US" : "zh-CN" }, localStorage: { getItem: (k) => (k === "collie.lang" ? JSON.stringify(lang) : null), setItem() {} } };
    ctx.globalThis = ctx;
    vm.runInNewContext(readWeb("i18n.js") + "\n" + readWeb("i18n-automation.js"), ctx);
    i18n = ctx.CollieI18n;
  }
  let mod;
  const ctx = {
    collieApp: { register: (fn) => { mod = fn; } },
    document: { addEventListener() {} },
    CollieI18n: i18n,
  };
  ctx.globalThis = ctx;
  vm.runInNewContext(readWeb("app-automation-settings.js"), ctx);
  const exports = mod({
    esc: String,
    ico: (name) => `<svg data-ico="${name}"></svg>`,
    tilde: String,
    machineChoices: () => [],
    $: () => ({ addEventListener() {} }),
    EFFORT_LABEL: {},
    leaderSettingsHTML: () => "",
  });
  const { settingsHTML } = exports.next().value;
  exports.next();
  return settingsHTML({ settings, router_dir: "~/.collie/router" });
}

function bindFixture(initial = {}) {
  const saved = { router_kind: "claude", worker_kind: "claude", worker_cwd: "~", auto_approve_command: false, ...initial };
  const pill = { className: "", textContent: "" };
  const note = { hidden: true, textContent: "" };
  const handlers = {}, actions = [{}, {}], calls = [], messages = [];
  const form = {
    querySelector: (sel) => ({ "#pill-auto-cmd": pill, "#perm-note": note })[sel] || null,
    querySelectorAll: () => actions,
    addEventListener: (ev, fn) => { handlers[ev] = fn; },
    reportValidity: () => true,
  };
  for (const [field, value] of Object.entries({
    ...saved, router_machine: "", router_alias: "", router_args: "", router_model: "", router_effort: "",
    worker_alias: "", worker_model: "", worker_effort: "", reply_chars: 200, stall_minutes: 20,
    rotate_pct: 60, dream_at: "04:00", notify_webhook: "", notify_level: "quiet", worker_title: "topic",
    auto_archive_hours: 24,
  })) form[field] = { value: String(value) };
  for (const field of ["notify_lark", "bypass", "auto_approve_command", "paused", "auto_archive", "quiet_chat"]) {
    form[field] = {
      checked: field === "bypass" ? !saved.ask_permissions : !!saved[field],
      addEventListener() {},
    };
  }
  actions[0].addEventListener = (ev, fn) => { handlers[ev] = fn; };

  vm.runInNewContext(
    source.slice(values, source.indexOf("  const routerMachineField", values)) +
    source.slice(start, end) + "bindSettings(form, saved);",
    {
      form, saved, bindAgentSettings() {}, renderAliasList: async () => {},
      invalidateSuperSettings() {}, renderTarget() {}, fetchAuto: async () => {},
      ask: async () => true,
      toast: (msg) => messages.push(msg),
      api: async (path, opts) => {
        if (path.endsWith("restart-with-handover")) { calls.push("restart"); return { handover: true }; }
        if (!opts) return { settings: { ...saved } };
        calls.push("save");
        Object.assign(saved, opts.body.settings);
        return { settings: { ...saved } };
      },
    },
  );
  return {
    form, saved, pill, note, calls, messages,
    labels: () => actions.map((b) => b.textContent),
    change: () => handlers.change(),
    submit: async () => {
      handlers.submit({ preventDefault() {} });
      await new Promise((resolve) => setImmediate(resolve));
    },
  };
}

test("permissions card sits after worker defaults with shield-check icon and both switches", () => {
  const html = renderSettings({ ask_permissions: false, auto_approve_command: false }, "zh");
  const workerIdx = html.indexOf("派活默认");
  const permIdx = html.indexOf('id="sec-permissions"');
  const memIdx = html.indexOf("记忆与会话");
  assert.ok(workerIdx > 0 && permIdx > workerIdx && memIdx > permIdx, "card order");
  assert.match(html, /id="perm-card-title"><svg data-ico="shield-check"><\/svg>权限与确认/);
  assert.match(html, /class="switch" id="sw-bypass" name="bypass" checked/);
  assert.match(html, /class="switch" id="sw-auto-cmd" name="auto_approve_command"\s*>/);
  assert.match(html, /id="pill-auto-cmd">已关闭<\/span>/);
  assert.match(html, /自动跳过 CLI 升级弹窗/);
  assert.match(html, /id="perm-note" hidden><\/div>/);
  const otherCard = html.slice(html.indexOf("其他</h4>"));
  assert.doesNotMatch(otherCard, /name="bypass"/, "bypass moved out of Other card");
});

test("toggling auto_approve_command updates pill/note and saves without restarting Collie", async () => {
  const f = bindFixture();
  assert.equal(f.pill.className, "pill off");
  assert.equal(f.pill.textContent, "已关闭");
  assert.equal(f.note.hidden, true);
  assert.deepEqual(f.labels(), ["重启 Collie", "保存"]);

  f.form.auto_approve_command.checked = true;
  f.change();
  assert.equal(f.pill.className, "pill ok");
  assert.equal(f.pill.textContent, "已开启");
  assert.equal(f.note.hidden, false);
  assert.match(f.note.textContent, /跳过权限确认/);
  assert.deepEqual(f.labels(), ["重启 Collie", "保存"]);

  await f.submit();
  assert.equal(f.saved.auto_approve_command, true);
  assert.deepEqual(f.calls, ["save"]);

  f.form.paused.checked = true;
  f.change();
  assert.equal(f.pill.className, "pill attn");
  assert.equal(f.pill.textContent, "已暂停");
  assert.match(f.note.textContent, /暂停投递/);

  f.form.paused.checked = false;
  f.form.bypass.checked = false;
  f.change();
  assert.equal(f.pill.className, "pill ok");
  assert.match(f.note.textContent, /非命令弹窗/);
  assert.deepEqual(f.labels(), ["仅保存", "保存并重启"]);
});

test("permissions card localizes cleanly to English with no CJK residue", () => {
  const html = renderSettings({ ask_permissions: false, auto_approve_command: true }, "en");
  const startIdx = html.indexOf('id="sec-permissions"');
  const endIdx = html.indexOf("</section>", startIdx);
  const card = html.slice(startIdx, endIdx);
  assert.match(card, /Permissions & Confirmations/);
  assert.match(card, /Auto-pick option 2 on command approvals/);
  assert.match(card, /auto-skips CLI update prompts/);
  assert.match(card, /id="pill-auto-cmd">On<\/span>/);
  assert.doesNotMatch(card, /[\u4e00-\u9fff]/, "English card must not contain CJK");
});
