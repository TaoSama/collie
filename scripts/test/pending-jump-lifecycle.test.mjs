// Lifecycle contracts for deterministic scroll navigation under the unified
// controller. The old jumpPin/readPlacement generation checks are replaced by
// the controller's token validity; these tests pin the integration boundaries
// (topic filtering, reconnects, stale async responses) against that token.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { mainChatScrollStub } from "./main-chat-stubs.mjs";

const readWeb = (f) => readFileSync(new URL("../../web/" + f, import.meta.url), "utf8");

test("topic filter changes route through the controller instead of writing scrollTop", () => {
  const src = readWeb("app-topics.js");
  const setFilter = src.slice(src.indexOf("  function setFilter"), src.indexOf("  function effectiveTopicForEntry"));
  assert.match(setFilter, /mainChatScroll\?\.followBottom\(\)/);
  assert.doesNotMatch(setFilter, /scroller\.scrollTop/);
  // A pending-row filter change delegates focus to jumpToEntry (navigation).
  assert.match(setFilter, /focusDecision\(pendId/);
});

test("jumpToEntry cancels its token when folding into a run or bailing on a missing card", () => {
  const src = readWeb("app-main-chat-pagination.js");
  const body = src.slice(src.indexOf("  async function jumpToEntry"), src.indexOf("\n  }\n", src.indexOf("async function jumpToEntry")));
  const cancellations = body.match(/cancelNavigation\(token\)/g) || [];
  // Folded run, missing card after history load, pt-hide miss, gone toast.
  assert.ok(cancellations.length >= 3, "every bail-out releases the navigation token");
});

test("a late history response is ignored once the navigation token is invalid", () => {
  const src = readWeb("app-main-chat-pagination.js");
  const body = src.slice(src.indexOf("  async function jumpToEntry"), src.indexOf("\n  }\n", src.indexOf("async function jumpToEntry")));
  // Every awaited step re-checks current() (token validity + active view).
  const currentChecks = body.match(/!current\(\)/g) || [];
  assert.ok(currentChecks.length >= 3, "post-await steps are all gated by token validity");
});

test("SSE open/error handlers cannot bump scroll generation", () => {
  const src = readWeb("app-auth-state.js");
  assert.doesNotMatch(src, /if \(ev\._opened\) readPlacement\+\+/);
});

test("controller stub mirrors the navigation lifecycle used by VM tests", () => {
  const ctrl = mainChatScrollStub();
  const token = ctrl.beginNavigation();
  assert.equal(ctrl.navigating, true);
  assert.equal(ctrl.valid(token), true);
  ctrl.cancelNavigation();
  assert.equal(ctrl.navigating, false);
  assert.equal(ctrl.mode, "following-bottom");
});

test("renderer never restores an anchor while a navigation is active", () => {
  const src = readWeb("app-main-chat-render.js");
  const handle = src.slice(src.indexOf("function renderSuperMain"), src.indexOf("(0, shared.$)(\"#super-thread\")._loadMore"));
  // The render scroll hand-off defers to the controller, which no-ops while
  // navigating; assert the renderer itself contains no direct anchor write.
  assert.doesNotMatch(handle, /scroller\.scrollTop\s*=/);
  assert.match(handle, /controller\.handleRender|controller\.restoreSnapshot/);
});

test("unread separator and topic rows are stable keyed nodes, not re-inserted per refresh", () => {
  const rowsSrc = readWeb("app-main-chat-rows.js");
  assert.match(rowsSrc, /unread-sep/);
  assert.match(rowsSrc, /ptseg:/);
  // Reuse requires key + signature equality before keeping a node.
  assert.match(rowsSrc, /dataset\.rowSig === row\.sig/);
});
