// Router failure notices persist in chat history after the router recovers.
// Their "换 Agent 重试" hint must be a real button in every surface that
// renders the event, opening the existing router picker (no new entry point).
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const readWeb = (f) => readFileSync(new URL("../../web/" + f, import.meta.url), "utf8");
const renderSrc = readWeb("app-main-chat-render.js");
const topicsSrc = readWeb("topics.js");
const routerCss = readWeb("app-router.css");

function loadSwitchAction(CollieI18n) {
  const start = renderSrc.indexOf("const SWITCH_RETRY_MARKER");
  const end = renderSrc.indexOf("function renderRouterError(problem)", start);
  assert.ok(start > -1 && end > start, "helper slice anchors found");
  const shared = { esc: (s) => String(s).replaceAll("<", "&lt;").replaceAll(">", "&gt;") };
  const ctx = vm.createContext({ shared, CollieI18n, console });
  return vm.runInContext(renderSrc.slice(start, end) + "\n({ routerEventSwitchAction })", ctx).routerEventSwitchAction;
}

const RATE_LIMIT_NOTICE = "Collie 触发了模型频率限制，自动重试 3 次后仍未恢复；可以稍后再试，或点「换 Agent 重试」。";

test("a router failure notice renders the recovery picker button", () => {
  const action = loadSwitchAction(undefined);
  const html = action({ tone: "error" }, RATE_LIMIT_NOTICE);
  assert.match(html, /data-router-picker="recovery"/);
  assert.match(html, /class="btn small ghost"/);
  assert.match(html, />换 Agent 重试</);
});

test("only error events carrying the switch hint get the button", () => {
  const action = loadSwitchAction(undefined);
  assert.equal(action({ tone: "error" }, "Collie 处理消息时遇到 API 错误，30s后自动重试"), "");
  assert.equal(action({ tone: "done" }, RATE_LIMIT_NOTICE), "");
  assert.equal(action({ tone: "error" }, ""), "");
  assert.equal(action({ tone: "error" }, undefined), "");
});

test("the button label follows the i18n dictionary and is escaped", () => {
  const en = loadSwitchAction({ t: (key) => (key === "chat.switchRetry" ? "Try another Agent" : key) });
  assert.match(en({ tone: "error" }, RATE_LIMIT_NOTICE), />Try another Agent</);
  const hostile = loadSwitchAction({ t: () => "<img src=x>" });
  const html = hostile({ tone: "error" }, RATE_LIMIT_NOTICE);
  assert.match(html, /&lt;img src=x&gt;/);
  assert.doesNotMatch(html, /<img/);
});

test("the main chat row nests the action only inside plain div events", () => {
  assert.match(renderSrc, /routerEventSwitchAction\(e, evText\)/);
  // Actionable rows are emitted as divs so the button is never nested in an anchor.
  assert.match(renderSrc, /if \(switchAction\) \{[\s\S]*?<div class="event/);
});

test("the topic view reuses the same picker button for failure notices", () => {
  assert.match(topicsSrc, /e\.tone === "error" && e\.text && e\.text\.includes\("换 Agent 重试"\)/);
  assert.match(topicsSrc, /data-router-picker="recovery"/);
  assert.match(topicsSrc, /chat\.switchRetry/);
});

test("the recovery action spacing works outside the live error card", () => {
  assert.match(routerCss, /\.event \.router-recovery-actions \{ margin-block-start: 4px; \}/);
});
