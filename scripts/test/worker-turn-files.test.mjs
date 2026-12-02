import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";

const window = {};
const context = vm.createContext({ window });
for (const file of ["markdown.js", "icons.js", "worker-turn-files.js"]) {
  vm.runInContext(readFileSync(new URL("../../web/" + file, import.meta.url), "utf8"), context);
}
const turns = window.collieWorkerTurns;
const user = { kind: "user", text: "Start." };
const answer = { kind: "assistant", text: "Done.", turn_ms: 1000 };
const edit = (path, added, removed) => ({
  kind: "tool", name: "Edit", tool_done: true, tool_files: [{ path, added, removed, lines: ["@@ -3 +3 @@", "-old", "+new"] }],
});

test("files are grouped by completed turn and merge changes to the same path", () => {
  const msgs = [user, edit("src/a.js", 1, 1), edit("src/a.js", 3, 4), answer, user, answer];
  const plan = turns.plan(msgs, "idle");
  const first = plan.receipts.get(3);
  assert.equal(first.files.length, 1);
  assert.equal(first.files[0].parts.length, 2);
  assert.equal(first.files[0].added, 4);
  assert.equal(first.files[0].removed, 5);
  assert.equal(plan.receipts.has(5), false);
  assert.match(turns.receipt(first, 3, false), /本轮改动.*1 个文件.*\+4.*−5/s);
  assert.equal(turns.plan([user, answer], "idle").turns.size, 0);
});

test("running view highlights only the pending step and retains failures", () => {
  const failure = { kind: "tool", name: "Bash", input: "test", tool_done: true, error: true, tool_failure: "退出码 1" };
  const running = { kind: "tool", name: "Bash", input: "test", tool_running: true, output: "halfway" };
  const group = turns.plan([user, failure, running], "working").turns.get(1);
  assert.equal(group.current, 2);
  assert.equal(group.failures[0].index, 1);
  assert.match(turns.failureRows(group)[0], /data-turn-failure="1".*Bash 失败.*退出码 1/s);
  assert.match(turns.live(running, 2, true), /正在运行 Bash.*halfway/s);
  assert.equal(turns.plan([user, running], "blocked").turns.size, 0);
});

test("failure jump expands the original details and both containing folds", () => {
  const make = (parent, tagName = "DETAILS") => ({ tagName, parentElement: parent, open: false });
  let focused = false, scrolled = false;
  const thread = { querySelector(selector) { assert.equal(selector, 'details.tool[data-i="17"]'); return failed; } };
  const turn = make(thread), run = make(turn), failed = make(make(run, "DIV"));
  failed.querySelector = () => ({ focus({ preventScroll }) { focused = preventScroll; } });
  failed.scrollIntoView = ({ block }) => { scrolled = block === "nearest"; };
  turns.reveal(thread, 17);
  assert.ok(turn.open && run.open && failed.open);
  assert.ok(focused && scrolled);
});

test("Diff viewer escapes source, maps hunk line numbers and renders selected file and tool scope", () => {
  let lines = turns.diffLines(["@@ -8,2 +10,2 @@", "-<script>", "+</script>", " context", "@@", "+no line number"]);
  assert.match(lines, /del.*>8<.*&lt;script&gt;/);
  assert.match(lines, /add.*>10<.*&lt;\/script&gt;/);
  assert.match(lines, />11<.* context/);
  assert.match(lines, /aria-hidden="true"><\/span><code>\+no line number/);
  const files = [edit("src/a.js", 1, 1).tool_files[0], { path: "src/b<.js", added: 2, removed: 0, partial: true, unknown: true }];
  const first = turns.dialogHTML(files, 0, false);
  const second = turns.dialogHTML(files, 1, false);
  assert.match(first, /切换文件.*data-diff-action="previous" disabled/s);
  assert.match(second, /value="1" selected>src\/b&lt;\.js.*data-diff-action="next" disabled.*补丁节选/s);
  assert.match(second, /部分变更行数未知/);
  assert.match(turns.dialogHTML(files.slice(0, 1), 0, true), /工具 Diff/);
  assert.doesNotMatch(turns.dialogHTML(files.slice(0, 1), 0, true), /切换文件/);
});

test("file list folds excess rows and avoids rendering path labels as markup", () => {
  const msgs = [user, ...Array.from({ length: 8 }, (_, i) => edit(`src/<${i}>.js`, 1, 1)), answer];
  const receipt = turns.plan(msgs, "idle").receipts.get(9);
  const html = turns.receipt(receipt, 9, false);
  assert.match(html, /其余 3 个文件/);
  assert.match(html, /&lt;7&gt;\.js/);
  assert.doesNotMatch(html, /<7>/);
});
