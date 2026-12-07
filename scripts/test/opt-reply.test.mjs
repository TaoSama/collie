import { readAppSource } from "./app-source.cjs";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";

const app = readAppSource();
const history = app.slice(app.indexOf("  function answersPending("), app.indexOf("  function clientPinSummary("));
const render = app.slice(app.indexOf("  function replyOptsIn("), app.indexOf("  function renderSuper(opts)"));

function loadOptHelpers(sup = { hasPending: true, pending: [] }, pendingSays = [], dismissedLocal = new Set()) {
  return vm.runInNewContext(
    history + render + "({ answersPending, activePending, replyOptsIn })",
    { sup, pendingSays, dismissedLocal, esc: (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])) },
  );
}

test("option card renders write and delegate chips under expected rules", () => {
  const two = { id: "e1", options: ["移到 archive 留档", "直接删掉"] };
  const single = { id: "e2", options: ["继续"] };
  const dupZh = { id: "e3", options: ["移到 archive", "「你来定」吧！"] };
  const dupEn = { id: "e4", options: ["Keep", "**Up to you**."] };
  const dupCollie = { id: "e5", options: ["留档", "交给 Collie"] };
  const leader = { id: "e6", tone: "leader-decision", options: ["继续", "停止"] };
  const check = { id: "e7", check: true };
  const pending = [
    two,
    single,
    dupZh,
    dupEn,
    dupCollie,
    { ...leader, require_choice: true },
    check,
  ];
  const { replyOptsIn } = loadOptHelpers({ hasPending: true, pending });
  const renderOpts = replyOptsIn(pending);

  const twoHTML = renderOpts(two, 0);
  assert.match(twoHTML, /class="reply-opt-write" data-opt-write="e1" aria-expanded="false"/);
  assert.match(twoHTML, /<span>自己写<\/span>/);
  assert.match(twoHTML, /class="reply-opt reply-opt-delegate" data-opt="交给 Collie" data-delegate="1"/);
  assert.match(twoHTML, /class="reply-delegate-paw"/);
  assert.ok(twoHTML.indexOf("data-opt-write") < twoHTML.indexOf("reply-opt-delegate"));

  const singleHTML = renderOpts(single, 1);
  assert.match(singleHTML, /data-opt-write="e2"/);
  assert.doesNotMatch(singleHTML, /reply-opt-delegate/);

  for (const [idx, item] of [[2, dupZh], [3, dupEn], [4, dupCollie]]) {
    const html = renderOpts(item, idx);
    assert.match(html, /reply-opt-write/);
    assert.doesNotMatch(html, /reply-opt-delegate/);
  }

  const leaderHTML = renderOpts(leader, 5);
  assert.match(leaderHTML, /data-opt="继续"/);
  assert.doesNotMatch(leaderHTML, /reply-opt-write/);
  assert.doesNotMatch(leaderHTML, /reply-opt-delegate/);

  const checkHTML = renderOpts(check, 6);
  assert.match(checkHTML, /data-ack="e7"/);
  assert.doesNotMatch(checkHTML, /reply-opt-write/);
  assert.doesNotMatch(checkHTML, /reply-opt-delegate/);
});

test("open inline editor markup renders below option pills and hides when require_choice", () => {
  const two = { id: "e1", options: ["移到 archive 留档", "直接删掉"] };
  const leader = { id: "e2", tone: "leader-decision", options: ["继续", "停止"] };
  const { replyOptsIn } = loadOptHelpers({ hasPending: true, pending: [two, { ...leader, require_choice: true }] });
  const openHTML = replyOptsIn([two, leader], { entry: "e1", scope: "main", draft: "" })(two, 0, "main");
  assert.match(openHTML, /aria-expanded="true"/);
  assert.match(openHTML, /<div class="reply-write" data-entry="e1">[\s\S]*placeholder="回复这条…"[\s\S]*data-opt-cancel>取消<\/button>[\s\S]*data-opt-send disabled>发送<\/button>/);

  const otherScopeHTML = replyOptsIn([two], { entry: "e1", scope: "main", draft: "" })(two, 0, "run");
  assert.doesNotMatch(otherScopeHTML, /class="reply-write"/);

  const leaderHTML = replyOptsIn([two, leader], { entry: "e2", scope: "main", draft: "" })(leader, 1, "main");
  assert.doesNotMatch(leaderHTML, /class="reply-write"/);
});

test("answersPending accepts answer=true for free-text and delegate replies and restores on failure", () => {
  const opt = { id: "e1", options: ["移到 archive 留档", "直接删掉"] };
  const pendingSays = [];
  const sup = { hasPending: true, pending: [opt] };
  const { answersPending, activePending, replyOptsIn } = loadOptHelpers(sup, pendingSays);

  // Plain quoted follow-up without answer=true keeps card pending.
  const followUp = { role: "user", text: "先帮我看一下 CI", re: { entry: "e1" }, pending: true };
  assert.equal(answersPending(followUp, "e1", opt.options), false);
  pendingSays.push(followUp);
  assert.deepEqual(activePending().map((p) => p.id), ["e1"]);

  // Custom reply with answer=true optimistically resolves pending card.
  const custom = { role: "user", text: "先别删，挪到 archive 前查下 CI", re: { entry: "e1" }, answer: true, pending: true };
  assert.equal(answersPending(custom, "e1", opt.options), true);
  pendingSays.push(custom);
  assert.equal(activePending().length, 0);
  assert.equal(replyOptsIn([opt, custom])(opt, 0), "");

  // When delivery fails (pending=false), the card reappears while text stays in pendingSays for retry.
  custom.pending = false;
  assert.deepEqual(activePending().map((p) => p.id), ["e1"]);
  assert.match(replyOptsIn([opt])(opt, 0), /data-opt-write="e1"/);

  // Delegate ("交给 Collie") with answer=true also resolves optimistically.
  const delegated = { role: "user", text: "交给 Collie", re: { entry: "e1" }, answer: true, pending: true };
  pendingSays.push(delegated);
  assert.equal(activePending().length, 0);
});

test("CSS includes delegate paw hover/active, forced-colors focus, and reduced-motion reset", () => {
  const css = readFileSync(new URL("../../web/app-messages.css", import.meta.url), "utf8");
  assert.match(css, /\.reply-opt-write\b[\s\S]*dashed var\(--line-2\)/);
  assert.match(css, /\.reply-opt\.reply-opt-delegate\b[\s\S]*border-color:\s*transparent/);
  assert.match(css, /@media \(forced-colors: active\)[\s\S]*outline-color:\s*Highlight/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]*transform:\s*none/);
});

test("onReplyOpt sends answer=true for delegate and inline write, blocks reentry, and restores on failure", async () => {
  const start = app.indexOf("  async function submitSuperSay(");
  const end = app.indexOf('  $("#super-thread").addEventListener("click", onReplyOpt)');
  assert.ok(start >= 0 && end > start);
  const posts = [];
  let failNext = false;
  let resolveSlow;
  let slowMode = false;
  const pendingSays = [];
  const ctx = vm.createContext({
    crypto: { getRandomValues: (arr) => arr.fill(1) },
    AbortSignal: { timeout: () => undefined },
    Date,
    console,
    view: "collie",
    viewScroller: () => ({ scrollTop: 0, scrollHeight: 100, clientHeight: 100 }),
    superAtBottom: () => true,
    rememberSuperJumpBack() {},
    jumpSeq: 0,
    flashEntry: { id: "", until: 0 },
    activeCollieRestore: null,
    readPlacement: 0,
    targetNow: () => ({}),
    target: null,
    modelNow: () => ({}),
    pendingSays,
    renderSide() {},
    renderSuper() {},
    markSuperRead() {},
    superDraft: () => ({}),
    setReply() {},
    toast() {},
    chatEntries: () => [{ id: "e1", text: "旧回滚脚本怎么处理？" }],
    async api(path, { body }) {
      posts.push([path, body]);
      if (slowMode) {
        await new Promise((r) => { resolveSlow = r; });
      }
      if (failNext) {
        const err = new Error("Hub 没能保存这条消息");
        err.status = 500;
        err.code = "queue_write_failed";
        throw err;
      }
      return { entry: "e99" };
    },
  });
  const { onReplyOpt, submitOptWrite } = vm.runInContext(
    app.slice(start, end) + "({ onReplyOpt, submitOptWrite })",
    ctx,
  );

  // Delegate click sends answer=true and prevents duplicate submission while in flight.
  const btn = { dataset: { opt: "交给 Collie", delegate: "1" }, disabled: false, closest: (s) => s.includes("reply-opts") ? grp : null };
  const grp = { dataset: { entry: "e1" }, isConnected: true, querySelectorAll: () => [btn] };
  slowMode = true;
  const first = onReplyOpt({ target: { closest: (s) => s === ".reply-opt[data-opt]" ? btn : null } });
  const second = onReplyOpt({ target: { closest: (s) => s === ".reply-opt[data-opt]" ? btn : null } });
  assert.equal(btn.disabled, true);
  assert.equal(grp.dataset.busy, "1");
  await Promise.resolve();
  assert.equal(posts.length, 1);
  assert.equal(posts[0][1].text, "交给 Collie");
  assert.equal(posts[0][1].re, "e1");
  assert.equal(posts[0][1].answer, true);
  assert.equal(pendingSays[0].answer, true);
  assert.equal(pendingSays[0].pending, true);
  failNext = true;
  resolveSlow();
  await Promise.all([first, second]);
  assert.equal(pendingSays[0].pending, false);
  assert.equal(pendingSays[0].receipt.state, "failed");
  assert.equal(btn.disabled, false);
  assert.equal(grp.dataset.busy, undefined);

  // Inline write sends answer=true and blocks re-entry while submitting.
  slowMode = false;
  failNext = false;
  const ta = { value: "  先别删，查下 CI  ", disabled: false };
  const sendBtn = { disabled: false };
  const box = {
    dataset: { entry: "e1" },
    querySelector: (s) => s === "textarea" ? ta : sendBtn,
    querySelectorAll: () => [ta, sendBtn],
    previousElementSibling: null,
  };
  await submitOptWrite(box, "main");
  assert.equal(posts.length, 2);
  assert.equal(posts[1][1].text, "先别删，查下 CI");
  assert.equal(posts[1][1].re, "e1");
  assert.equal(posts[1][1].answer, true);
  assert.equal(pendingSays[1].answer, true);
  assert.equal(pendingSays[1].id, "e99");
});

