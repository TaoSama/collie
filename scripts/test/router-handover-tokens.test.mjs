import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const readWeb = name => readFileSync(new URL("../../web/" + name, import.meta.url), "utf8");

test("router handover UI uses the absolute token threshold", () => {
  const render = readWeb("app-main-chat-render.js");
  assert.match(render, /const ROUTER_CONTEXT_WARN_RATIO = 0\.9/);
  assert.match(render, /r\.used >= r\.rotate_at \* ROUTER_CONTEXT_WARN_RATIO/);
  assert.match(render, /\{ tokens: r\.rotate_at \}/);
  assert.doesNotMatch(render, /r\.context >= r\.rotate_at/);

  const settings = readWeb("app-automation-settings.js");
  assert.match(settings, /\$\{\[0, -1\]\.map/);
  assert.match(settings, /150,000 token/);
  assert.match(settings, /s\.rotate_pct < 0 \? -1 : 0/);
  assert.doesNotMatch(settings, /\[50, 60, 70, 80, -1\]/);

  const chat = readWeb("i18n-chat.js");
  const automation = readWeb("i18n-automation.js");
  assert.match(chat, /At \{tokens\} context tokens/);
  assert.match(automation, /Uses absolute tokens, not a percentage/);

  const demo = readFileSync(new URL("../demo/demo.js", import.meta.url), "utf8");
  assert.match(demo, /used: 100000, window: 1000000, effort: "medium", rotate_at: 150000/);
  assert.doesNotMatch(demo, /rotate_at: 70/);
});
