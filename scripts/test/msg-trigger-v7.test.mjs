import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";

const readWeb = (name) => readFileSync(new URL("../../web/" + name, import.meta.url), "utf8");

function loadEnv(lang = "zh") {
  const ctx = {
    window: {},
    document: {
      documentElement: { lang: lang === "en" ? "en" : "zh-CN", dataset: { lang } },
      querySelectorAll: () => [],
    },
    localStorage: { getItem: () => JSON.stringify(lang), setItem() {} },
    navigator: { language: lang === "en" ? "en-US" : "zh-CN", languages: [lang === "en" ? "en-US" : "zh-CN"] },
    Intl,
    console,
  };
  ctx.globalThis = ctx;
  ctx.window = ctx;
  for (const file of ["i18n.js", "i18n-ext.js", "i18n-triggers.js", "icons.js", "ext-small-model.js", "ext-msg-triggers-view.js", "ext-msg-triggers.js"]) {
    vm.runInNewContext(readWeb(file), ctx, { filename: file });
  }
  return ctx;
}

test("empty state renders zero metrics with no hardcoded prototype demo numbers", () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const html = collieMsgTriggers.renderAll({
    window: "7d",
    rules: [],
    stats: {},
    totalStats: { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 },
    providers: [],
    smEnabled: false,
    feishuNoWrites: false,
    groups: [],
    draft: null,
    hits: [],
  });
  assert.match(html, /data-mt-kpi="consumed">0</);
  assert.match(html, /data-mt-kpi="matched">0</);
  assert.match(html, /data-mt-kpi="auto_replied">0</);
  assert.match(html, /data-mt-kpi="manual_replied">0</);
  assert.doesNotMatch(html, /\b(842|127)\b/);
});

test("minimal v7 editor renders 4 steps, excludes doc scope, and validates empty groups", () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const providers = [{ id: "sm_1", name: "测试网关", protocol: "openai_chat", models: ["gpt-luna-mini"], default_model: "gpt-luna-mini", has_api_key: true }];
  const rule = {
    id: "w_1",
    name: "值班答疑过滤",
    enabled: true,
    filter: { channel: "larkx", scopes: ["dm", "group"], chats: ["oc_1"], at_me: true },
    semantic: {
      provider_id: "sm_1",
      model: "gpt-luna-mini",
      filter_prompt: "仅当询问值班或故障时命中",
      llm_prompt: "读取 memory/notes/guide.md 后答复",
      reply_mode: "approval",
    },
  };
  const draft = collieMsgTriggers.ruleToDraft(rule, providers);
  const payload = collieMsgTriggers.draftToPayload(draft, "larkx");
  assert.deepEqual([...payload.filter.scopes], ["dm", "group"]);
  assert.deepEqual([...payload.filter.chats], ["oc_1"]);
  assert.equal(payload.filter.at_me, true);
  assert.equal(payload.semantic.reply_mode, "approval");
  assert.equal(payload.semantic.include_ai_footer, true);
  assert.equal(collieMsgTriggers.validatePayload(payload), "");

  // P1-3: empty group list must be rejected by client validation
  const badEmptyGroup = collieMsgTriggers.draftToPayload({ ...draft, scopes: { dm: false, group: true, at_me: false }, chats: [] }, "larkx");
  assert.ok(collieMsgTriggers.validatePayload(badEmptyGroup).length > 0, "expected error for empty group chats");

  // Explicit include_ai_footer = false round-trips cleanly and renders switch off + badge
  const noFooterDraft = collieMsgTriggers.ruleToDraft({
    ...rule,
    semantic: { ...rule.semantic, include_ai_footer: false },
  }, providers);
  assert.equal(noFooterDraft.include_ai_footer, false);
  assert.equal(collieMsgTriggers.draftToPayload(noFooterDraft, "larkx").semantic.include_ai_footer, false);
  const noFooterHtml = collieMsgTriggers.renderRulesCard({
    rules: [{ ...rule, semantic: { ...rule.semantic, include_ai_footer: false } }],
    stats: {}, providers, smEnabled: true, feishuNoWrites: false, groups: [], draft: noFooterDraft,
  });
  assert.ok(noFooterHtml.includes('data-mt-toggle-footer role="switch" aria-checked="false"'));
  assert.ok(noFooterHtml.includes("无 AI 尾标"));

  const html = collieMsgTriggers.renderAll({
    window: "today",
    rules: [rule],
    stats: { w_1: { consumed: 10, matched: 2, auto_replied: 0, manual_replied: 1, saved_pct: 80 } },
    totalStats: { consumed: 10, matched: 2, auto_replied: 0, manual_replied: 1, saved_pct: 80 },
    providers,
    smEnabled: true,
    feishuNoWrites: false,
    groups: [{ id: "oc_1", name: "值班群" }],
    draft,
    hits: [
      { id: 1, verdict: "hit", reply_kind: "approved", latency_ms: 145, source_label: "值班群 · Alice", msg_preview: "请看告警", summary: "命中", created_at: Date.now() },
    ],
  });
  for (const step of ["scope", "filter", "llm", "reply"]) {
    assert.ok(html.includes(`data-mt-step="${step}"`), `missing step ${step}`);
  }
  assert.ok(!html.includes("mt-step-num"), "decorative step pseudo-numbers must be removed per DESIGN_SYSTEM");
  assert.ok(!html.includes("mt-seg"), "must reuse shared .seg instead of custom .mt-seg");
  assert.ok(!html.includes("mt-switch-hit"), "must reuse shared .switch instead of custom .mt-switch-hit");
  assert.ok(html.includes('class="seg"'));
  assert.ok(html.includes('class="switch"'));
  assert.ok(html.includes('data-mt-mode="approval"'));
  assert.ok(html.includes('data-mt-mode="auto"'));
  assert.ok(!html.includes('data-mt-scope="doc"'), "P1-2: doc scope must not be offered in semantic rule editor");
  assert.ok(html.includes("80.0%"));
  assert.doesNotMatch(html, /允许执行的动作|24 项/);
});

test("P1-5: rapid stats window switching issues latest request and ignores stale response", async () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const resolvers = new Map();
  const requestedWindows = [];
  const deps = {
    api(url) {
      if (url.startsWith("/api/super/watches?")) {
        const m = url.match(/window=([^&]+)/);
        const win = m ? m[1] : "";
        requestedWindows.push(win);
        return new Promise((resolve) => {
          resolvers.set(win, resolve);
        });
      }
      if (url === "/api/ext/small-model/providers") {
        return Promise.resolve({ enabled: true, providers: [] });
      }
      return Promise.resolve({ hits: [] });
    },
    toast() {},
    busy() {},
    ask: async () => true,
    setNoWrites: async () => true,
  };

  const ctrl = collieMsgTriggers.createController(deps);
  const host = {
    isConnected: true,
    innerHTML: "",
    _mtWired: true,
    querySelector: () => null,
  };
  ctrl.bind(host, {}, { skipFetch: true });

  // Fire 7d request (slow), then immediately switch to today before 7d finishes.
  const p7d = ctrl.refresh();
  ctrl.state.window = "today";
  const pToday = ctrl.refresh();

  assert.deepEqual(requestedWindows, ["7d", "today"]);

  // Resolve today first, then stale 7d arrives later.
  resolvers.get("today")({
    watches: [],
    stats: {},
    total_stats: { consumed: 5, matched: 1, auto_replied: 1, manual_replied: 0, saved_pct: 80 },
  });
  await pToday;
  assert.equal(ctrl.state.totalStats.consumed, 5);

  resolvers.get("7d")({
    watches: [],
    stats: {},
    total_stats: { consumed: 99, matched: 10, auto_replied: 3, manual_replied: 2, saved_pct: 89.9 },
  });
  await p7d;

  // Stale 7d response MUST NOT overwrite today's stats!
  assert.equal(ctrl.state.window, "today");
  assert.equal(ctrl.state.totalStats.consumed, 5);
  assert.ok(host.innerHTML.includes('data-mt-kpi="consumed">5<'));
});

test("unbound provider and disabled small-model surface explicit warnings in ZH and EN", () => {
  for (const [lang, wantUnbound, wantSmOff] of [
    ["zh", "未绑定", "总开关已关闭"],
    ["en", "Unbound", "Small-model integration is disabled"],
  ]) {
    const { collieMsgTriggers } = loadEnv(lang);
    const rule = {
      id: "w_unbound",
      name: "Rule A",
      enabled: true,
      filter: { channel: "larkx", scopes: ["dm"] },
      semantic: { provider_id: "sm_deleted", model: "m1", filter_prompt: "a", llm_prompt: "b", reply_mode: "auto" },
    };
    const draft = collieMsgTriggers.ruleToDraft(rule, []);

    const unboundHtml = collieMsgTriggers.renderRulesCard({
      rules: [rule], stats: {}, providers: [], smEnabled: true, feishuNoWrites: true, groups: [], draft,
    });
    assert.ok(unboundHtml.includes(wantUnbound), `${lang}: expected unbound warning`);

    const smOffHtml = collieMsgTriggers.renderRulesCard({
      rules: [rule], stats: {}, providers: [], smEnabled: false, feishuNoWrites: false, groups: [], draft,
    });
    assert.ok(smOffHtml.includes(wantSmOff), `${lang}: expected small-model-off warning`);
  }
});

test("small-model panel supports 3 explicit protocols and never echoes API key", () => {
  const { collieSmallModel } = loadEnv("en");
  const draft = collieSmallModel.makeDraftProvider({
    id: "sm_1",
    name: "Fast Gateway",
    protocol: "openai_responses",
    base_url: "https://api.example.invalid/v1",
    models: ["gpt-luna-mini"],
    default_model: "gpt-luna-mini",
    has_api_key: true,
  });
  const html = collieSmallModel.renderPanel({
    providers: [draft],
    refCounts: { sm_1: 2 },
    draft,
    testResult: { ok: true, text: "Connected · 112ms · OK" },
  });
  assert.ok(html.includes('value="openai_chat"'));
  assert.ok(html.includes('value="openai_responses"'));
  assert.ok(html.includes('value="anthropic_messages"'));
  assert.ok(html.includes("gpt-luna-mini"));
  assert.ok(html.includes("Connected · 112ms · OK"));
  assert.ok(html.includes('class="btn small danger" data-sm-clear-key'), "clear API key must use danger button style per DESIGN_SYSTEM");
  assert.ok(html.includes("data-sm-model-picker"), "must render /v1/models multi-select dropdown");
  assert.doesNotMatch(html, /sparkles|0600|GET \/v1\/models/, "must follow DESIGN_SYSTEM restraint (no sparkles/ops jargon)");
});

test("small-model /v1/models multi-select dropdown checks multiple models on save and surfaces fetch errors", async () => {
  const { collieSmallModel } = loadEnv("zh");
  const savedBodies = [];
  const toasts = [];
  let fetchMode = "ok";
  const initialProvider = {
    id: "sm_1",
    name: "网关 A",
    protocol: "openai_chat",
    base_url: "https://api.example.invalid/v1",
    models: [],
    default_model: "",
    has_api_key: true,
  };
  const deps = {
    api(url, opts) {
      if (url === "/api/ext/small-model/providers" && !opts?.body) {
        return Promise.resolve({ enabled: true, providers: [initialProvider], ref_counts: { sm_1: 0 } });
      }
      if (url === "/api/ext/small-model/fetch-models") {
        if (fetchMode === "err") return Promise.reject(new Error("upstream 502"));
        if (fetchMode === "empty") return Promise.resolve({ models: [] });
        return Promise.resolve({ models: ["model-fast-a", "model-lite-b", "model-other-c"] });
      }
      if (url === "/api/ext/small-model/providers" && opts?.body) {
        savedBodies.push(opts.body);
        const saved = { ...initialProvider, models: [...opts.body.models], default_model: opts.body.default_model };
        return Promise.resolve({ provider: saved, providers: [saved], ref_counts: { sm_1: 0 } });
      }
      return Promise.resolve({});
    },
    toast(msg, kind) { toasts.push({ msg, kind }); },
    busy() {},
    ask: async () => true,
  };

  const listeners = {};
  let manualInputVal = "";
  const host = {
    isConnected: true,
    innerHTML: "",
    addEventListener(type, fn) { listeners[type] = fn; },
    querySelector(sel) {
      if (sel === "[data-sm-add-model-input]") return { get value() { return manualInputVal; }, set value(v) { manualInputVal = v; } };
      return null;
    },
  };

  const ctrl = collieSmallModel.createController(deps);
  ctrl.bind(host, { skipFetch: true });
  await ctrl.refresh(true);

  // 1. Fetch models -> populates multi-select checklist and opens it without blindly adding all to draft.models.
  const fetchBtn = { hasAttribute: (a) => a === "data-sm-fetch-models", dataset: {} };
  await listeners.click({ target: { closest: (s) => (s === "button" ? fetchBtn : null) } });
  assert.equal(ctrl.state.modelPickerOpen, true);
  assert.ok(host.innerHTML.includes('data-sm-model-opt="model-fast-a"'));
  assert.ok(host.innerHTML.includes('data-sm-model-opt="model-lite-b"'));
  assert.ok(host.innerHTML.includes('data-sm-model-opt="model-other-c"'));
  assert.deepEqual([...ctrl.state.draft.models], []);

  // 2. Check TWO models in multi-select dropdown -> keeps popover open, saves exact 2 checked models + default.
  const optA = { hasAttribute: () => false, dataset: { smModelOpt: "model-fast-a" } };
  const optB = { hasAttribute: () => false, dataset: { smModelOpt: "model-lite-b" } };
  await listeners.click({ target: { closest: (s) => (s === "button" ? optA : null) } });
  await listeners.click({ target: { closest: (s) => (s === "button" ? optB : null) } });
  assert.equal(ctrl.state.modelPickerOpen, true);
  assert.deepEqual([...ctrl.state.draft.models], ["model-fast-a", "model-lite-b"]);
  assert.equal(ctrl.state.draft.default_model, "model-fast-a");

  const saveBtn = { hasAttribute: (a) => a === "data-sm-save", dataset: {} };
  await listeners.click({ target: { closest: (s) => (s === "button" ? saveBtn : null) } });
  assert.equal(savedBodies.length, 1);
  assert.deepEqual([...savedBodies[0].models], ["model-fast-a", "model-lite-b"]);
  assert.equal(savedBodies[0].default_model, "model-fast-a");
  assert.equal(ctrl.state.modelPickerOpen, false);

  // 3. Fetch failure -> surfaces explicit inline alert + toast, never swallows error; manual fallback still works.
  fetchMode = "err";
  await listeners.click({ target: { closest: (s) => (s === "button" ? fetchBtn : null) } });
  assert.ok(host.innerHTML.includes("data-sm-fetch-error"));
  assert.ok(host.innerHTML.includes("upstream 502"));
  assert.ok(toasts.some((t) => t.kind === "attn" && t.msg.includes("upstream 502")));

  manualInputVal = "manual-fallback-model";
  const addBtn = { hasAttribute: (a) => a === "data-sm-add-model", dataset: {} };
  await listeners.click({ target: { closest: (s) => (s === "button" ? addBtn : null) } });
  assert.ok(ctrl.state.draft.models.includes("manual-fallback-model"));
  assert.ok(!host.innerHTML.includes("data-sm-fetch-error"), "manual add should clear stale fetch error");

  // 4. Empty list -> also surfaces explicit fallback hint.
  fetchMode = "empty";
  await listeners.click({ target: { closest: (s) => (s === "button" ? fetchBtn : null) } });
  assert.ok(host.innerHTML.includes("data-sm-fetch-error"));
  assert.ok(host.innerHTML.includes("空模型列表"));
});

test("message trigger rule editor restricts model selector strictly to provider checked models", () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const providers = [{
    id: "sm_1",
    name: "网关 A",
    protocol: "openai_chat",
    models: ["checked-a", "checked-b"],
    default_model: "checked-a",
    has_api_key: true,
  }];
  const validRule = {
    id: "w_1",
    name: "规则 A",
    enabled: true,
    filter: { channel: "larkx", scopes: ["dm"] },
    semantic: { provider_id: "sm_1", model: "checked-a", filter_prompt: "hi", llm_prompt: "reply", reply_mode: "approval" },
  };
  const validDraft = collieMsgTriggers.ruleToDraft(validRule, providers);
  const validHtml = collieMsgTriggers.renderRulesCard({
    rules: [validRule], stats: {}, providers, smEnabled: true, feishuNoWrites: false, groups: [], draft: validDraft,
  });
  assert.ok(validHtml.includes('value="checked-a"'));
  assert.ok(validHtml.includes('value="checked-b"'));
  assert.ok(!validHtml.includes("__manual"), "must not allow arbitrary manual model override in rule editor");
  assert.ok(!validHtml.includes("data-mt-manual-model"));
  assert.equal(collieMsgTriggers.validatePayload(collieMsgTriggers.draftToPayload(validDraft, "larkx"), providers), "");

  // Stale rule whose model was unchecked from provider: surfaces explicit warning & blocks save until reselected.
  const staleDraft = collieMsgTriggers.ruleToDraft({
    ...validRule,
    semantic: { ...validRule.semantic, model: "removed-model" },
  }, providers);
  const staleHtml = collieMsgTriggers.renderRulesCard({
    rules: [validRule], stats: {}, providers, smEnabled: true, feishuNoWrites: false, groups: [], draft: staleDraft,
  });
  assert.ok(staleHtml.includes("data-mt-model-warn"));
  assert.ok(staleHtml.includes("removed-model（未勾选，需重选）"));
  assert.ok(collieMsgTriggers.validatePayload(collieMsgTriggers.draftToPayload(staleDraft, "larkx"), providers).length > 0);

  // Provider with 0 checked models: disables model selector, warns explicitly, and blocks save.
  const emptyProviders = [{ ...providers[0], models: [], default_model: "" }];
  const emptyDraft = collieMsgTriggers.ruleToDraft({ ...validRule, semantic: { ...validRule.semantic, model: "" } }, emptyProviders);
  const emptyHtml = collieMsgTriggers.renderRulesCard({
    rules: [validRule], stats: {}, providers: emptyProviders, smEnabled: true, feishuNoWrites: false, groups: [], draft: emptyDraft,
  });
  assert.ok(emptyHtml.includes('data-mt-field="model" disabled'));
  assert.ok(emptyHtml.includes("data-mt-model-warn"));
  assert.ok(collieMsgTriggers.validatePayload(collieMsgTriggers.draftToPayload(emptyDraft, "larkx"), emptyProviders).length > 0);
});

test("larkx extension page places message trigger panels below settings card", () => {
  const ctx = loadEnv("zh");
  vm.runInNewContext(readWeb("machines.js"), ctx, { filename: "machines.js" });
  vm.runInNewContext(readWeb("ext.js"), ctx, { filename: "ext.js" });
  ctx.collieExt.init({
    esc: (s) => String(s ?? ""),
    hhmm: () => "",
    calendarDate: () => "",
    fullTime: () => "",
    md: (s) => String(s ?? ""),
    workerHref: () => "",
  });
  const html = ctx.collieExt.extPage(
    {
      manifest: {
        id: "larkx",
        name: "飞书",
        version: "0.4.70",
        configuration: { properties: { region: { type: "string", title: "站点", enum: ["feishu"], default: "feishu" } } },
        contributes: { connector: { id: "larkx", capabilities: ["receive"] } },
      },
      setting: { id: "larkx", enabled: true },
      proc: { state: "running" },
      status: { state: "ok", account: "Alice" },
    },
    { machines: [] },
    null,
    { convs: [] },
    {},
  );
  const settingsIdx = html.indexOf("ext-config");
  const mtMountIdx = html.indexOf('id="mt-panel-mount"');
  assert.ok(settingsIdx > 0, "expected settings card in larkx extPage");
  assert.ok(mtMountIdx > 0, "expected mt-panel-mount in larkx extPage");
  assert.ok(mtMountIdx > settingsIdx, "mt-panel-mount must render below settings card");
});

test("group picker excludes bot and muted chats by default and preserves opt-in flags", () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const groups = [
    { id: "g_ok", name: "正常群", muted: false, bot: false },
    { id: "g_muted", name: "免打扰群", muted: true, bot: false },
    { id: "g_bot", name: "机器人群", muted: false, bot: true },
  ];
  const draft = collieMsgTriggers.ruleToDraft({
    id: "w_g",
    name: "群规则",
    enabled: true,
    filter: { channel: "larkx", scopes: ["group"], chats: ["g_ok"] },
    semantic: { provider_id: "", model: "", filter_prompt: "a", llm_prompt: "b", reply_mode: "approval" },
  }, []);
  assert.equal(draft.include_bot, false);
  assert.equal(draft.include_muted, false);
  const payload = collieMsgTriggers.draftToPayload(draft, "larkx");
  assert.equal(payload.filter.include_bot, undefined);
  assert.equal(payload.filter.include_muted, undefined);

  const html = collieMsgTriggers.renderRulesCard({
    rules: [],
    stats: {},
    providers: [],
    smEnabled: true,
    feishuNoWrites: false,
    groups,
    draft,
  });
  assert.ok(html.includes("正常群"));
  assert.ok(!html.includes("免打扰群"), "muted group must be excluded by default");
  assert.ok(!html.includes("机器人群"), "bot chat must be excluded by default");
  assert.ok(html.includes("默认跳过机器人会话与免打扰会话"));
  assert.ok(html.includes('data-mt-opt="include_bot">'), "include_bot checkbox must render unchecked by default");
  assert.ok(html.includes('data-mt-opt="include_muted">'), "include_muted checkbox must render unchecked by default");

  // Explicit opt-in flags round-trip, echo checked checkboxes, and re-expose muted/bot groups.
  const optInDraft = collieMsgTriggers.ruleToDraft({
    id: "w_opt",
    name: "显式包含",
    enabled: true,
    filter: { channel: "larkx", scopes: ["group"], chats: ["g_ok"], include_bot: true, include_muted: true },
    semantic: { provider_id: "", model: "", filter_prompt: "a", llm_prompt: "b", reply_mode: "approval" },
  }, []);
  assert.equal(optInDraft.include_bot, true);
  assert.equal(optInDraft.include_muted, true);
  const optPayload = collieMsgTriggers.draftToPayload(optInDraft, "larkx");
  assert.equal(optPayload.filter.include_bot, true);
  assert.equal(optPayload.filter.include_muted, true);
  const optHtml = collieMsgTriggers.renderRulesCard({
    rules: [],
    stats: {},
    providers: [],
    smEnabled: true,
    feishuNoWrites: false,
    groups,
    draft: optInDraft,
  });
  assert.ok(optHtml.includes('data-mt-opt="include_bot" checked>'), "include_bot checkbox must echo checked");
  assert.ok(optHtml.includes('data-mt-opt="include_muted" checked>'), "include_muted checkbox must echo checked");
  assert.ok(optHtml.includes("免打扰群"), "muted group must appear when include_muted is checked");
  assert.ok(optHtml.includes("机器人群"), "bot chat must appear when include_bot is checked");
});

test("include_bot and include_muted checkboxes toggle, persist on save, and echo back via controller", async () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const savedBodies = [];
  let persistedRule = {
    id: "w_1",
    name: "群规则",
    enabled: true,
    filter: { channel: "larkx", scopes: ["group"], chats: ["g_ok"] },
    semantic: { provider_id: "sm_1", model: "m1", filter_prompt: "f", llm_prompt: "l", reply_mode: "approval" },
  };
  const deps = {
    api(url, opts) {
      if (url.startsWith("/api/super/watches?")) {
        return Promise.resolve({ watches: [persistedRule], stats: {}, total_stats: { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 } });
      }
      if (url === "/api/ext/small-model/providers") {
        return Promise.resolve({ enabled: true, providers: [{ id: "sm_1", name: "P", protocol: "openai_chat", models: ["m1"], default_model: "m1", has_api_key: true }] });
      }
      if (url === "/api/super/watches/w_1" && opts?.body) {
        savedBodies.push(opts.body);
        persistedRule = { ...persistedRule, filter: { ...opts.body.filter }, semantic: { ...opts.body.semantic } };
        return Promise.resolve({ watch: persistedRule });
      }
      return Promise.resolve({ hits: [] });
    },
    toast() {},
    busy() {},
    ask: async () => true,
    setNoWrites: async () => true,
  };

  const listeners = {};
  const host = {
    isConnected: true,
    innerHTML: "",
    addEventListener(type, fn) { listeners[type] = fn; },
    querySelector: () => null,
  };
  const groups = [
    { id: "g_ok", name: "正常群", muted: false, bot: false },
    { id: "g_muted", name: "免打扰群", muted: true, bot: false },
    { id: "g_bot", name: "机器人群", muted: false, bot: true },
  ];

  const ctrl = collieMsgTriggers.createController(deps);
  ctrl.bind(host, { noWrites: false, groups }, { skipFetch: true });
  await ctrl.refresh();

  // Default: both unchecked, muted & bot hidden.
  assert.equal(ctrl.state.draft.include_bot, false);
  assert.equal(ctrl.state.draft.include_muted, false);
  assert.ok(!host.innerHTML.includes("免打扰群"));
  assert.ok(!host.innerHTML.includes("机器人群"));

  // Check both checkboxes via change events -> exposes muted & bot groups and marks draftDirty.
  listeners.change({ target: { closest: (s) => (s === "[data-mt-opt]" ? { dataset: { mtOpt: "include_bot" }, checked: true } : null) } });
  listeners.change({ target: { closest: (s) => (s === "[data-mt-opt]" ? { dataset: { mtOpt: "include_muted" }, checked: true } : null) } });
  assert.equal(ctrl.state.draft.include_bot, true);
  assert.equal(ctrl.state.draft.include_muted, true);
  assert.equal(ctrl.state.draftDirty, true);
  assert.ok(host.innerHTML.includes("免打扰群"));
  assert.ok(host.innerHTML.includes("机器人群"));

  // Save -> payload carries include_bot & include_muted, and post-save refresh echoes both checked.
  const saveBtn = { hasAttribute: (a) => a === "data-mt-save", dataset: {} };
  await listeners.click({ target: { closest: (s) => (s === "button" ? saveBtn : null) } });
  assert.equal(savedBodies.length, 1);
  assert.equal(savedBodies[0].filter.include_bot, true);
  assert.equal(savedBodies[0].filter.include_muted, true);
  assert.ok(host.innerHTML.includes('data-mt-opt="include_bot" checked>'));
  assert.ok(host.innerHTML.includes('data-mt-opt="include_muted" checked>'));
});

test("multi-select popover uses --shadow-pop design token instead of hardcoded shadow", () => {
  const css = readWeb("app-msg-triggers.css");
  const popBlock = css.match(/\.mt-msel-pop\s*\{[^}]*\}/);
  assert.ok(popBlock, "expected .mt-msel-pop rule");
  assert.ok(popBlock[0].includes("box-shadow: var(--shadow-pop)"), "expected .mt-msel-pop to use var(--shadow-pop)");
});

test("msg triggers controller avoids redundant redraws on unchanged context and same-rule log filter", async () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const rule = {
    id: "w_1",
    name: "规则1",
    enabled: true,
    filter: { channel: "larkx", scopes: ["dm"] },
    semantic: { provider_id: "sm_1", model: "m1", filter_prompt: "f", llm_prompt: "l", reply_mode: "approval" },
  };
  let hitsCalls = 0;
  const deps = {
    api(url) {
      if (url.startsWith("/api/super/watches?")) {
        return Promise.resolve({
          watches: [rule],
          stats: { w_1: { consumed: 3, matched: 1, auto_replied: 0, manual_replied: 0 } },
          total_stats: { consumed: 3, matched: 1, auto_replied: 0, manual_replied: 0, saved_pct: 66.7 },
        });
      }
      if (url === "/api/ext/small-model/providers") {
        return Promise.resolve({ enabled: true, providers: [{ id: "sm_1", name: "P", protocol: "openai_chat", models: ["m1"], default_model: "m1", has_api_key: true }] });
      }
      if (url.includes("/hits?")) {
        hitsCalls++;
        return Promise.resolve({ hits: [{ id: 1, verdict: "hit", latency_ms: 10, source_label: "私聊 · Alice", msg_preview: "hi", created_at: Date.now() }] });
      }
      return Promise.resolve({});
    },
    toast() {},
    busy() {},
    ask: async () => true,
    setNoWrites: async () => true,
  };

  function makeSlot() {
    let html = "";
    return {
      writes: 0,
      get innerHTML() { return html; },
      set innerHTML(v) { this.writes++; html = v; },
    };
  }
  const slots = { stats: makeSlot(), rules: makeSlot(), logs: makeSlot() };
  const host = {
    isConnected: true,
    _mtWired: true,
    appendChild() {},
    querySelector(sel) {
      const m = sel.match(/data-mt-slot="(\w+)"/);
      return m ? slots[m[1]] : null;
    },
  };

  const ctrl = collieMsgTriggers.createController(deps);
  ctrl.bind(host, { noWrites: false, groups: [{ id: "g1", name: "群1", muted: false }] }, { skipFetch: true });
  await ctrl.refresh();
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(hitsCalls, 1);

  const beforeWrites = { stats: slots.stats.writes, rules: slots.rules.writes, logs: slots.logs.writes };
  // Identical context update must perform zero DOM writes.
  ctrl.updateContext({ noWrites: false, groups: [{ id: "g1", name: "群1", muted: false }] });
  assert.deepEqual(
    { stats: slots.stats.writes, rules: slots.rules.writes, logs: slots.logs.writes },
    beforeWrites,
  );

  // Refreshing stats window without refreshHits must not refetch hits or rewrite logs slot.
  await ctrl.refresh({ refreshHits: false });
  assert.equal(hitsCalls, 1);
  assert.equal(slots.logs.writes, beforeWrites.logs);
});
