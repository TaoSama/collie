import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";

const window = {};
const context = vm.createContext({ window });
for (const file of ["markdown.js", "rich-content.js", "icons.js", "worker-turn-files.js"]) {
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

test("paged turns use the summary until their beginning is loaded", () => {
  const change = edit("src/a.js", 1, 1);
  const summaryFile = { path: "src/a.js", added: 1, removed: 1, parts: [{ step: 1, partial: true, lines: ["-old"] }] };
  const final = { ...answer, turn_files: { files: [summaryFile], partial: true } };
  const paged = turns.plan([change, final], "idle").receipts.get(1);
  assert.equal(paged.partial, true);
  assert.equal(paged.files[0], summaryFile);
  for (const boundary of [user, answer]) {
    const full = turns.plan([boundary, change, final], "idle").receipts.get(2);
    assert.equal(full.partial, undefined);
    assert.deepEqual(full.files[0].parts[0].lines, change.tool_files[0].lines);
  }
});

function threadRenderer(id, worker = false) {
  const el = { id, _historyWorker: false, querySelector: () => null };
  const registration = { addEventListener() {} };
  const shared = {
    $: () => registration, $$: () => [], find: () => ({ name: "sample" }),
    isWorker: () => worker, nearBottom: () => true, stick() {},
    userText: (text) => text, md: (text) => text, esc: (text) => text,
    prefs: { fold: () => true }, took: () => "1s",
  };
  const renderContext = vm.createContext({
    window: {
      collieWorkerTurns: { ...turns, bind() {} },
      collieHighlight: { createHighlighter: () => ({}) },
    },
    collieApp: { register(init) {
      const generator = init(shared);
      el.draw = generator.next().value.drawThread;
      generator.next();
    } },
  });
  vm.runInContext(readFileSync(new URL("../../web/app-pane-thread-render.js", import.meta.url), "utf8"), renderContext);
  return el;
}

test("ordinary pane and read-only external conversations render the legacy blocks", () => {
  for (const id of ["thread", "x-thread"]) {
    const el = threadRenderer(id);
    el.draw([user, { kind: "tool", name: "Read", input: "sample.txt", output: "read this" }, answer], el);
    assert.equal(el._blocks.length, 3);
    assert.match(el._blocks[0], /msg user.*Start/);
    assert.match(el._blocks[1], /class="turn".*已工作 1s.*<pre>read this<\/pre>/s);
    assert.match(el._blocks[2], /msg assistant.*Done/);
    assert.doesNotMatch(el.innerHTML, /worker-turn/);
  }
});

test("first running tool keeps its explanation and restores the cached tail on redraw", () => {
  const el = threadRenderer("thread", true);
  el._workerStatus = "working";
  el._workerLive = { status: "working", tail: "live command output" };
  const tail = { hidden: true, textContent: "" };
  el.querySelector = (selector) => selector === ".worker-turn-live"
    ? { querySelector: (child) => child === "[data-turn-tail]" ? tail : null }
    : null;
  el.draw([user, { kind: "assistant", text: "Checking the file." }, { kind: "tool", name: "Read" }], el);
  assert.match(el.innerHTML, /过程说明/);
  assert.doesNotMatch(el.innerHTML, /已执行 0 个步骤/);
  assert.equal(tail.textContent, "live command output");
  assert.equal(tail.hidden, false);
});
