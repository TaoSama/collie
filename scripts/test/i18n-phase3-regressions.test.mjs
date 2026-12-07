import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";

const ROOT = path.resolve(import.meta.dirname, "../..");
const WEB_DIR = path.join(ROOT, "web");
const I18N_FILES = [
  "i18n.js",
  "i18n-core.js",
  "i18n-chat.js",
  "i18n-sessions.js",
  "i18n-settings.js",
  "i18n-automation.js",
  "i18n-reader.js",
  "i18n-ext.js",
  "i18n-inbox.js",
  "i18n-inbox-ext.js",
  "i18n-workbench.js",
  "i18n-server.js",
];

function createEnv(lang = "zh") {
  const store = new Map([["collie.lang", JSON.stringify(lang)]]);
  const storage = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
    removeItem: (k) => store.delete(k),
  };
  const doc = {
    documentElement: { lang: lang === "en" ? "en" : "zh-CN", dataset: {} },
    body: {},
    title: "Collie",
    createTextNode: (v) => ({ nodeType: 3, nodeValue: v }),
    querySelectorAll: () => [],
    querySelector: () => null,
    addEventListener() {},
    removeEventListener() {},
  };
  const ctx = {
    window: null,
    globalThis: null,
    document: doc,
    navigator: { language: lang === "en" ? "en-US" : "zh-CN", languages: [lang === "en" ? "en-US" : "zh-CN"] },
    localStorage: storage,
    location: { hash: "#/wb", replace() {} },
    Intl, URL, Date, RegExp, Map, Set, Array, Object, String, Number, Boolean, JSON, Math, Promise, console,
    AbortController,
    CSS: { escape: (s) => String(s) },
    addEventListener() {},
    removeEventListener() {},
    setTimeout: () => 0,
    clearTimeout() {},
    setInterval: () => 0,
    clearInterval() {},
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.createContext(ctx);
  const run = (file) => vm.runInContext(fs.readFileSync(path.join(WEB_DIR, file), "utf8"), ctx, { filename: file });
  for (const file of I18N_FILES) run(file);
  return { ctx, I: ctx.CollieI18n, run };
}

const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

test("Phase 3: workbench triage keeps default Chinese agent handoff draft in en", () => {
  const { ctx, I, run } = createEnv("en");
  for (const f of ["icons.js", "workbench-text.js", "workbench-triage.js"]) run(f);

  const withChoices = ctx.collieWorkbenchTriage.render({
    esc, ico: () => "",
    item: {
      id: "t1", title: "Deploy check", source: "Collie", at: "2026-12-08T01:00:00Z",
      body: "Pick one", href: "#/d/t1", options: ["Ship now", "Wait"], context: [],
    },
  });
  assert.match(withChoices, /Draft to hand off to Collie/);
  assert.match(withChoices, /Collie's assessment/);
  assert.match(withChoices, /<textarea id="wb-triage-draft"[^>]*>请帮我比较这 2 个选项，说明你的建议和依据，等我确认。<\/textarea>/);

  const withoutChoices = ctx.collieWorkbenchTriage.render({
    esc, ico: () => "",
    item: {
      id: "t2", title: "Review note", source: "Collie", at: "2026-12-08T01:00:00Z",
      body: "Check details", href: "#/d/t2", options: [], context: [],
    },
  });
  assert.match(withoutChoices, /<textarea id="wb-triage-draft"[^>]*>请帮我核对这项待确认的内容，整理关键信息，等我确认。<\/textarea>/);
  assert.equal(I.getLang(), "en");
});

test("Phase 3: default workbench groups localize in settings and pinning shortcut in en persists canonical title", async () => {
  const { ctx, I, run } = createEnv("en");
  for (const f of ["icons.js", "workbench-views.js", "workbench-shell.js", "workbench-add.js", "workbench.js"]) run(f);

  let clickHandler = null;
  let saved = null;
  const dialog = {
    open: false,
    showModal() { this.open = true; },
    close() { this.open = false; },
    querySelectorAll: () => [],
    addEventListener(ev, fn) { if (ev === "click") clickHandler = fn; },
  };
  const group = { innerHTML: "", value: "collie", dispatchEvent() {} };
  const body = { innerHTML: "" };
  const cfg = {
    groups: [{ id: "fav", title: "收藏" }, { id: "collie", title: "工作" }],
    modules: [
      { id: "timers", kind: "link", url: "auto:timers", title: "定时", group: "collie", share: "off" },
      { id: "memory", kind: "link", url: "auto:memory", title: "记忆", group: "collie", share: "off" },
      { id: "machines", kind: "link", url: "devices:machines", title: "电脑", group: "collie", share: "off" },
    ],
    extensions: [],
  };

  const navNode = { addEventListener() {} };
  const layout = ctx.collieWorkbenchShell.shell({
    $: (sel) => (sel === "#wb-nav" ? navNode : null),
    esc, ico: () => "", icon: () => "", href: (m) => "#/wb/" + m.id, linkAttr: () => "",
    host: () => "", arrange: ctx.collieWorkbench.arrange,
    share: ctx.collieWorkbench.SHARE, links: ctx.collieWorkbench.LINKS,
    states: {}, canRead: () => false, readable: () => false,
  });
  const settingsHtml = layout.pageHTML(cfg, "_/settings");
  assert.match(settingsHtml, /<h2>Favorites<\/h2>/);
  assert.match(settingsHtml, /<h2>Work<\/h2>/);
  assert.match(settingsHtml, />Timers</);
  assert.match(settingsHtml, />Memory</);
  assert.match(settingsHtml, />Computers</);
  assert.doesNotMatch(settingsHtml, /[\u4e00-\u9fff]/);

  const add = ctx.collieWorkbenchAdd.mount({
    $: (sel) => ({ "#wb-extensions": dialog, "#wb-add-group": group, "#wb-extension-list": body }[sel]),
    esc, ico: () => "", links: ctx.collieWorkbench.LINKS,
    config: () => cfg,
    clone: () => ({ groups: cfg.groups.map((g) => ({ ...g })), modules: cfg.modules.map((m) => ({ ...m })) }),
    save: async (next) => { saved = next; },
    editWeb() {},
    freeId: ctx.collieWorkbench.freeId,
    href: (m) => "#/wb/" + m.id,
    toast() {},
  });
  ctx.Event = class Event { constructor(t) { this.type = t; } };
  add.open("collie", "link");
  assert.match(group.innerHTML, />Favorites</);
  assert.match(group.innerHTML, />Work</);
  assert.match(body.innerHTML, />Events</);

  const btn = { dataset: { wbPinLink: "auto:events" }, disabled: false, closest: () => btn };
  clickHandler({ target: btn });
  await new Promise((r) => setImmediate(r));
  const added = saved.modules.find((m) => m.url === "auto:events");
  assert.equal(added.title, "事件");
  assert.equal(I.localizeWbModuleTitle(added), "Events");
  I.setLang("zh");
  assert.equal(I.localizeWbModuleTitle(added), "事件");
});

test("Phase 3: hooks lang switch preserves avatar file input, proxy apply visibility, and unsaved policies", () => {
  const { ctx, I, run } = createEnv("zh");
  const registered = [];
  ctx.collieApp = { register(fn) { registered.push(fn); } };
  run("app-automation-hooks.js");

  const mkClasses = (...init) => {
    const s = new Set(init);
    return { add: (c) => s.add(c), remove: (c) => s.delete(c), toggle: (c, f) => (f ? s.add(c) : s.delete(c)), contains: (c) => s.has(c) };
  };
  const mkFileInput = (name, files) => {
    const node = {
      tagName: "INPUT", type: "file", name, files, disabled: false, dataset: {},
      hasAttribute: () => false, closest: (sel) => (sel.includes("data-bot-profile") ? profileForm : null),
      replaceWith(other) { this._replacedBy = other; },
    };
    Object.defineProperty(node, "value", {
      get: () => (node.files.length ? `C:\\fakepath\\${node.files[0].name}` : ""),
      set(v) { if (v) throw new Error("InvalidStateError: Failed to set value on file input"); },
    });
    return node;
  };

  let profileForm, runtimeSec, proxyAction, proxyInput, fileInput, policiesBox, policyRows;
  const buildBotDOM = () => {
    profileForm = { id: "", classList: mkClasses(), hasAttribute: (a) => a === "data-bot-profile" };
    proxyAction = { hidden: true };
    runtimeSec = { classList: mkClasses(), querySelector: (sel) => (sel === "[data-ext-proxy-action]" ? proxyAction : null) };
    proxyInput = {
      tagName: "INPUT", type: "text", name: "", value: "", defaultValue: "", dataset: {},
      hasAttribute: (a) => a === "data-ext-proxy" || a === "data-ext-proxy-manual",
      closest: (sel) => (sel === ".lark-bot-runtime" ? runtimeSec : null),
    };
    fileInput = mkFileInput("avatar", []);
  };
  const body = {
    scrollTop: 0, _sub: "ext/lark-bot/b1",
    querySelectorAll(sel) {
      if (sel === "input, textarea, select") return [fileInput, proxyInput];
      if (sel === "[data-ext-proxy-manual]") return [proxyInput];
      if (sel === "#policies .policy") return policyRows || [];
      return [];
    },
    querySelector(sel) {
      if (sel === "[data-bot-profile].dirty") return profileForm.classList.contains("dirty") ? profileForm : null;
      if (sel === ".lark-bot-runtime.dirty") return runtimeSec.classList.contains("dirty") ? runtimeSec : null;
      if (sel === "[data-bot-profile]") return profileForm;
      if (sel === ".lark-bot-runtime") return runtimeSec;
      if (sel === "#policies") return policiesBox;
      return null;
    },
  };

  buildBotDOM();
  const originalFileInput = fileInput = mkFileInput("avatar", [{ name: "avatar.png" }]);
  profileForm.classList.add("dirty");
  proxyInput.value = "http://127.0.0.1:7890";
  runtimeSec.classList.add("dirty");
  proxyAction.hidden = false;

  const shared = {
    $: (sel) => (sel === "#auto-body" ? body : null),
    shownAutoTab: () => "hooks",
    hooksSub: () => "ext/lark-bot/b1",
    autoData: { settings: { policies: [{ source: "webhook:gh", action: "respond", allow: [] }] }, ext: { extensions: [] }, inbox: null, markets: null },
    autoErr: {},
    botPersonal: new Map(),
    botAgents: new Map(),
    narrow: () => false,
    esc,
    markProgrammaticScroll() {},
    policyRow(p) {
      return `ROW:${p.source}:${p.action}:${I.t("hook.act." + p.action)}`;
    },
  };
  ctx.collieExt = { extPage: () => { buildBotDOM(); return ""; } };
  const gen = registered[0](shared);
  const { refreshAutoForLang } = gen.next().value;

  I.setLang("en");
  assert.doesNotThrow(() => refreshAutoForLang());
  assert.equal(fileInput._replacedBy, originalFileInput, "selected file input node must be reused");
  assert.equal(proxyInput.value, "http://127.0.0.1:7890");
  assert.equal(runtimeSec.classList.contains("dirty"), true);
  assert.equal(proxyAction.hidden, false, "Apply proxy submit container must remain visible");

  const mkPolicyRow = (source, action, allow) => {
    const s = {
      tagName: "INPUT", type: "text", value: source, selectionStart: 8, selectionEnd: 14, selectionDirection: "forward",
      focus() { ctx.document.activeElement = this; },
      setSelectionRange(a, b, d) { this.selectionStart = a; this.selectionEnd = b; this.selectionDirection = d; },
    };
    const a = { tagName: "SELECT", type: "select-one", value: action };
    const l = { tagName: "INPUT", type: "text", value: allow };
    return { querySelector: (q) => ({ '[data-f="source"]': s, '[data-f="action"]': a, '[data-f="allow"]': l }[q]) };
  };
  policyRows = [mkPolicyRow("webhook:gh", "respond", ""), mkPolicyRow("webhook:custom", "candidate", "alice, ")];
  ctx.document.activeElement = policyRows[1].querySelector('[data-f="source"]');
  let renderedPolicyHtml = "";
  policiesBox = {
    querySelectorAll: (sel) => (sel === ".policy" ? policyRows : []),
    set innerHTML(v) {
      renderedPolicyHtml = v;
      policyRows = v.split("ROW:").filter(Boolean).map(() => mkPolicyRow("", "candidate", ""));
    },
  };
  body._sub = "webhooks";
  shared.hooksSub = () => "webhooks";
  ctx.collieExt.pageHead = () => "";
  shared.hooksHTML = () => "";
  body.querySelectorAll = (sel) => (sel === "#policies .policy" ? policyRows : []);
  refreshAutoForLang();
  assert.equal(policyRows.length, 2, "unsaved added policy row must not be dropped");
  assert.match(renderedPolicyHtml, /Candidate \(Collie decides\)/);
  assert.equal(policyRows[1].querySelector('[data-f="source"]').value, "webhook:custom");
  assert.equal(policyRows[1].querySelector('[data-f="allow"]').value, "alice, ");
  assert.equal(ctx.document.activeElement, policyRows[1].querySelector('[data-f="source"]'));
  assert.equal(ctx.document.activeElement.selectionStart, 8);
  assert.equal(ctx.document.activeElement.selectionEnd, 14);
});
