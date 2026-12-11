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

const providers = [{ id: "sm_1", name: "测试网关", protocol: "openai_chat", models: ["gpt-luna-mini"], default_model: "gpt-luna-mini", has_api_key: true }];

const regexRule = {
  id: "w_re",
  name: "命令正则",
  enabled: true,
  filter: { channel: "larkx", scopes: ["group"], chats: ["oc_1"] },
  semantic: {
    filter_mode: "regex",
    filter_pattern: "^/(help|ping)(\\s|$)",
    exec_mode: "llm",
    llm_prompt: "处理命令",
    reply_mode: "approval",
  },
};

const llmRule = {
  id: "w_llm",
  name: "小模型规则",
  enabled: true,
  filter: { channel: "larkx", scopes: ["dm"] },
  semantic: { provider_id: "sm_1", model: "gpt-luna-mini", filter_prompt: "prompt", reply_mode: "approval" },
};

test("ruleToDraft maps regex rules and defaults new drafts to llm mode", () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const draft = collieMsgTriggers.ruleToDraft(regexRule, providers);
  assert.equal(draft.filter_mode, "regex");
  assert.equal(draft.filter_pattern, "^/(help|ping)(\\s|$)");
  assert.equal(draft.filter_prompt, "");
  assert.equal(draft.provider_id, "");

  const llmDraft = collieMsgTriggers.ruleToDraft(llmRule, providers);
  assert.equal(llmDraft.filter_mode, "llm");
  assert.equal(llmDraft.filter_pattern, "");
  assert.equal(llmDraft.provider_id, "sm_1");

  const fresh = collieMsgTriggers.ruleToDraft(null, providers);
  assert.equal(fresh.filter_mode, "llm");
  assert.equal(fresh.filter_pattern, "");
});

test("draftToPayload carries regex fields and drops model fields in regex mode", () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const draft = collieMsgTriggers.ruleToDraft(regexRule, providers);
  const payload = collieMsgTriggers.draftToPayload(draft, "larkx");
  assert.equal(payload.semantic.filter_mode, "regex");
  assert.equal(payload.semantic.filter_pattern, "^/(help|ping)(\\s|$)");
  assert.equal("provider_id" in payload.semantic, false);
  assert.equal("model" in payload.semantic, false);
  assert.equal("filter_prompt" in payload.semantic, false);
  assert.equal(payload.action, "semantic");

  const llmPayload = collieMsgTriggers.draftToPayload(collieMsgTriggers.ruleToDraft(llmRule, providers), "larkx");
  assert.equal("filter_mode" in llmPayload.semantic, false);
  assert.equal(llmPayload.semantic.filter_prompt, "prompt");
  assert.equal(llmPayload.semantic.provider_id, "sm_1");
});

test("validatePayload only checks emptiness in the browser, leaving RE2 syntax to the hub", () => {
  const { collieMsgTriggers } = loadEnv("zh");
  const base = collieMsgTriggers.draftToPayload(collieMsgTriggers.ruleToDraft(regexRule, providers), "larkx");

  const empty = structuredClone(base);
  empty.semantic.filter_pattern = "  ";
  assert.match(collieMsgTriggers.validatePayload(empty, providers), /正则表达式/);

  // JS-dialect failures must not block RE2-valid input such as named groups;
  // the hub's regexp.Compile is the authoritative syntax check.
  const namedGroup = structuredClone(base);
  namedGroup.semantic.filter_pattern = "(?P<id>\\d+)";
  assert.equal(collieMsgTriggers.validatePayload(namedGroup, providers), "");

  // A pattern JS rejects is still sent so the hub returns the real RE2 error.
  const unbalanced = structuredClone(base);
  unbalanced.semantic.filter_pattern = "^a(b";
  assert.equal(collieMsgTriggers.validatePayload(unbalanced, providers), "");

  // LLM rules still require the natural-language prompt.
  const llmPayload = collieMsgTriggers.draftToPayload(collieMsgTriggers.ruleToDraft(llmRule, providers), "larkx");
  llmPayload.semantic.filter_prompt = "";
  assert.match(collieMsgTriggers.validatePayload(llmPayload, providers), /判别提示词/);
});

test("regex rules need no model provider and never show model warning pills or banners", () => {
  const ctx = loadEnv("zh");
  const { collieMsgTriggersView } = ctx;
  const baseStats = { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 };
  const reCard = collieMsgTriggersView.renderCompactCard({
    rules: [regexRule], providers, smEnabled: false, totalStats: baseStats,
  });
  assert.match(reCard, /命令正则/);
  assert.doesNotMatch(reCard, /mt-banner-warn/);
  assert.doesNotMatch(reCard, /class="pill (bad|attn|off)"/);

  const llmCard = collieMsgTriggersView.renderCompactCard({
    rules: [llmRule], providers, smEnabled: false, totalStats: baseStats,
  });
  assert.match(llmCard, /mt-banner-warn/);

  const pausedCard = collieMsgTriggersView.renderCompactCard({
    rules: [{ ...regexRule, enabled: false }], providers, smEnabled: true, totalStats: baseStats,
  });
  assert.match(pausedCard, /class="pill off"/);
  assert.doesNotMatch(pausedCard, /class="pill (bad|attn)"/);
});

test("sheet renders mode switch, regex input and hides provider grid in regex mode", () => {
  const { collieMsgTriggers, collieMsgTriggersView } = loadEnv("zh");
  const state = {
    providers,
    smEnabled: true,
    feishuNoWrites: false,
    groups: [{ id: "oc_1", name: "值班群" }],
    draft: {
      ...collieMsgTriggers.ruleToDraft(regexRule, providers),
      isNew: false,
    },
  };
  const body = collieMsgTriggersView.renderConfigBody(state.draft, state);
  assert.match(body, /data-mt-filter-mode="regex"/);
  assert.match(body, /data-mt-field="filter_pattern"/);
  assert.match(body, /\^\/\(help\|ping\)/);
  assert.doesNotMatch(body, /data-mt-field="provider_id"/);
  assert.match(body, /正则表达式匹配/);

  const llmState = { ...state, draft: { ...collieMsgTriggers.ruleToDraft(llmRule, providers), isNew: false } };
  const llmBody = collieMsgTriggersView.renderConfigBody(llmState.draft, llmState);
  assert.match(llmBody, /data-mt-field="provider_id"/);
  assert.doesNotMatch(llmBody, /data-mt-field="filter_pattern"/);
});

test("compact card meta tags show the regex marker in zh and en", () => {
  for (const [lang, marker] of [["zh", "正则匹配"], ["en", "Regex"]]) {
    const { collieMsgTriggersView } = loadEnv(lang);
    const card = collieMsgTriggersView.renderCompactCard({
      rules: [regexRule], providers, smEnabled: true,
      totalStats: { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 },
    });
    assert.match(card, new RegExp(marker));
  }
});
