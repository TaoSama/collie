// Source-contract guards for the r2 review fixes. Behavioral coverage lives in
// main-chat-scroll.test.mjs, main-chat-rows.test.mjs and the Playwright scroll
// suite; these assertions lock the wiring that those tests cannot observe.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const readWeb = (f) => readFileSync(new URL("../../web/" + f, import.meta.url), "utf8");
const rowsSrc = readWeb("app-main-chat-rows.js");
const scrollSrc = readWeb("app-main-chat-scroll.js");
const renderSrc = readWeb("app-main-chat-render.js");
const historySrc = readWeb("app-main-chat-history.js");
const paginationSrc = readWeb("app-main-chat-pagination.js");
const optSrc = readWeb("app-opt-compose.js");
const navSrc = readWeb("app-navigation.js");
const appSrc = readWeb("app.js");

test("P1-1: keyed patching never moves live nodes through a detached fragment", () => {
  assert.doesNotMatch(rowsSrc, /out\.append\(existing\)/);
  assert.doesNotMatch(rowsSrc, /box\.replaceChildren\(out\)/);
  assert.match(rowsSrc, /box\.insertBefore\(/);
});

test("P1-2: topic state is refreshed before rows are built and sigs carry topic attrs", () => {
  assert.ok(renderSrc.indexOf("refreshTopics") < renderSrc.indexOf("computeTopicDecorations)(visibleEntries)"));
  assert.match(renderSrc, /row\.ptTopic[\s\S]*row\.ptSeg/);
  assert.doesNotMatch(rowsSrc, /if\s*\(!e\?\.id\)\s*continue/);
});

test("P1-3/P1-4: reconcile honors user/selection guards and rAF dedup returns early", () => {
  const reconcile = scrollSrc.slice(scrollSrc.indexOf("function reconcile()"), scrollSrc.indexOf("function scheduleReconcile()"));
  assert.match(reconcile, /if \(userActive \|\| shared\.chatSelectionActive\?\.\(\)\) return/);
  const pointer = scrollSrc.slice(scrollSrc.indexOf('el.addEventListener("pointerdown"'));
  assert.match(pointer, /if \(ev\.target === el\) markUserIntent\(\)/);
  assert.doesNotMatch(pointer, /ev\.pointerType === "mouse"/);
  assert.match(scrollSrc, /function scheduleReconcile\(\) \{[\s\S]*?if \(roRAF\) return;/);
});

test("P1-5: a non-live render exits following-bottom instead of staying pinned", () => {
  const handle = scrollSrc.slice(scrollSrc.indexOf("function handleRender("));
  assert.match(handle, /if \(mode === "following-bottom"\) \{\s*settleFromCurrent\(\)/);
  const reconcile = scrollSrc.slice(scrollSrc.indexOf("function reconcile()"), scrollSrc.indexOf("function scheduleReconcile()"));
  assert.match(reconcile, /shared\.readingHistory \|\| \(shared\.superRead\?\.unread \|\| 0\) > 0/);
});

test("P1-6: openSuperRead restores saved snapshots through landSnapshot with instant scroll", () => {
  const open = historySrc.slice(historySrc.indexOf("async function openSuperRead"));
  assert.match(open, /landSnapshot\(token, saved\)/);
  assert.match(open, /behavior: "auto"/);
  assert.match(scrollSrc, /function landSnapshot\(/);
});

test("P1-7: jump settlement runs read marking before land() closes the navigation", () => {
  const click = renderSrc.slice(renderSrc.indexOf('addEventListener("click"'));
  assert.match(click, /let settled = false/);
  assert.match(click, /if \(settled\) \{/);
  assert.match(click, /resolveTop:/);
  assert.doesNotMatch(click, /if \(current\(\)\) \{\s*\/\/ An unread jump/);
});

test("P1-8: frame listeners are told whether a scroll event was programmatic", () => {
  assert.match(scrollSrc, /fn\(programmatic\)/);
  assert.match(renderSrc, /addFrameListener\(\(programmatic\)/);
  assert.match(renderSrc, /if \(programmatic\) return/);
});

test("P1-9: optCompose pin logic lives in the controller and unlink uses container-edge dTop", () => {
  const pinSection = appSrc.slice(appSrc.indexOf("const pinObs"), appSrc.indexOf('(0, shared.$$)(".viewer'));
  assert.doesNotMatch(pinSection, /isLinked/);
  const reconcile = scrollSrc.slice(scrollSrc.indexOf("function reconcile()"), scrollSrc.indexOf("function scheduleReconcile()"));
  assert.match(reconcile, /opt\?\.isLinked\?\.\("main"\)/);
  assert.match(reconcile, /opt\?\.suppressesPin\?\.\(\)/);
  // r3: reveal only on an actual shrink, not every background frame.
  assert.match(reconcile, /el\.clientHeight < lastClientH/);
  // r3: dTop is the container top-edge shift, never a scrollTop delta.
  assert.match(optSrc, /const dTop = sc\.getBoundingClientRect\(\)\.top - prevScTop/);
  assert.doesNotMatch(optSrc, /const dScTop = sc\.scrollTop - prevTop/);
});

test("r3 P1-1: stale nodes are removed before the ordered alignment pass", () => {
  const keptPass = rowsSrc.indexOf("const kept = new Set()");
  const removePass = rowsSrc.indexOf("if (!kept.has(el)) el.remove()");
  // The alignment loop is the second rows.forEach (the first builds `kept`).
  const firstForEach = rowsSrc.indexOf("rows.forEach((row, i) => {");
  const alignLoop = rowsSrc.indexOf("rows.forEach((row, i) => {", firstForEach + 1);
  assert.ok(keptPass > -1 && removePass > keptPass && alignLoop > removePass,
    "kept set -> removal pass -> ordered alignment");
  assert.doesNotMatch(rowsSrc, /box\.replaceChildren\(out\)/);
});

test("P1-10: router recovery buttons keep their data-act actions", () => {
  assert.match(renderSrc, /data-act="router-restart"/);
  assert.match(renderSrc, /data-act="router-open"/);
});

test("P1-11: late receipt retry comparison reads receipt.retry", () => {
  assert.match(paginationSrc, /!!lr\.retry === !!it\.receipt\?\.retry/);
});

test("P2-1: leaving the chat cancels in-flight navigation; entry routes open one first", () => {
  assert.match(navSrc, /mainChatScroll\?\.cancelNavigation\?\.\(\)/);
  assert.match(navSrc, /beginNavigation\?\.\("route-entry", id\)/);
});

test("P2-2: instant and zero-distance scrolls skip the settle wait and observe cancellation", () => {
  assert.match(scrollSrc, /if \(!smooth \|\| Math\.abs\(want - el\.scrollTop\) < 1\)/);
  assert.match(scrollSrc, /function settleScroll\(token = null\)/);
  assert.match(scrollSrc, /if \(token\?\.cancelled\) \{ cleanup\(\); return; \}/);
});

test("P2-3: restored Chinese fallback copy", () => {
  assert.match(renderSrc, /自动换会话已关闭（自动化 → 设置）/);
  assert.match(renderSrc, /把 GitHub 评论变成任务/);
});
