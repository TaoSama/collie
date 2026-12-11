import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

// Visual contract for the sidebar status dots. These rules carry meaning that
// unit tests on the DOM cannot see: which token colors each state, and which
// states are allowed to animate. Parse the real stylesheet text so the
// contract breaks the moment a rule changes, without a browser.

const readWeb = (name) =>
  readFileSync(new URL(`../../web/${name}`, import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, " ");

const layout = readWeb("app-layout.css");
const projects = readWeb("app-sidebar-projects.css");
const appCss = readWeb("app.css");

// Map every standalone selector (selector lists split on top-level commas) to
// its declaration block. Last declaration wins, mirroring CSS cascade order.
function ruleMap(css) {
  const map = new Map();
  for (const m of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const prelude = m[1].replace(/\s+/g, " ").trim();
    if (!prelude.startsWith("@")) {
      for (const selector of prelude.split(",").map((s) => s.trim()).filter(Boolean)) {
        map.set(selector, m[2].replace(/\s+/g, " ").trim());
      }
    }
  }
  return map;
}

const layoutRules = ruleMap(layout);
const projectRules = ruleMap(projects);

test("idle dot is a static grey dot with no breathing animation", () => {
  const idle = layoutRules.get(".dot.idle");
  assert.ok(idle, ".dot.idle rule must exist");
  assert.match(idle, /background:\s*var\(--fg-3\)/);
  assert.doesNotMatch(idle, /animation/, "idle dot must not animate");
});

test("failed dot uses the danger token as a static ring, distinct from idle", () => {
  const failed = layoutRules.get(".dot.failed");
  const idle = layoutRules.get(".dot.idle");
  assert.ok(failed, ".dot.failed rule must exist");
  assert.match(failed, /var\(--danger\)/, "failed dot must signal with the danger token");
  assert.doesNotMatch(failed, /animation/, "failed dot must be static");
  assert.notEqual(failed, idle, "failed and idle dots must not share a declaration block");
  assert.doesNotMatch(failed, /background:\s*var\(--fg-3\)/, "failed dot must not be the idle grey fill");
});

test("runtime error keeps the solid danger fill", () => {
  const error = layoutRules.get(".dot.error");
  assert.ok(error, ".dot.error rule must exist");
  assert.match(error, /background:\s*var\(--danger\)/);
});

test("batch-read unread dot uses the session unread ink, not info blue", () => {
  const dot = projectRules.get(".side-batch-read .unread-dot");
  assert.ok(dot, "batch-read unread dot rule must exist");
  assert.match(dot, /background:\s*var\(--fg\)/);
  assert.doesNotMatch(dot, /var\(--info\)/, "unread indicator must not reuse the info blue");
  assert.doesNotMatch(dot, /animation/, "unread dot must be static");
});

test("shared rest keyframes stay for the busy info pill after idle went static", () => {
  assert.match(layout, /@keyframes\s+rest\b/, "rest keyframes must remain defined");
  const busy = ruleMap(appCss).get(".pill.info.busy::before");
  assert.ok(busy, "busy info pill rule must exist");
  assert.match(busy, /animation:[^;]*\brest\b/, "busy pill keeps the rest breathing animation");
});
