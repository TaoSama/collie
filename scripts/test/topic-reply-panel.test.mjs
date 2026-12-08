import test from "node:test";
import assert from "node:assert/strict";
import { createTopicReplyHarness } from "./topic-reply-harness.mjs";

test("Feature 2b: topic reader keeps #run-composer visible, isolates per-topic drafts, quotes in-panel, and live-syncs", async () => {
  const h = createTopicReplyHarness();
  const { shared, ids, apiCalls, composerBindings } = h;
  const runComposer = ids["#run-composer"];
  const runInput = ids["#run-input"];
  const runReDraft = ids["#run-re-draft"];
  const runThread = ids["#run-thread"];
  const runBind = composerBindings.get("run-composer");

  // Open topic "登录改版": #run-composer stays visible and placeholder matches topic.
  h.openTopicBtn("登录改版");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(shared.topicReaderName, "登录改版");
  assert.equal(runComposer.hidden, false);
  assert.equal(runInput.placeholder, "回复「登录改版」…");
  assert.match(runThread.innerHTML, /登录改版背景/);

  // Draft isolation across topics.
  runInput.value = "草稿A";
  runComposer._saveDraft();
  h.openTopicBtn("数据迁移");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(shared.topicReaderName, "数据迁移");
  assert.equal(runInput.value, "");
  runInput.value = "草稿B";
  runComposer._saveDraft();

  h.openTopicBtn("登录改版");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(runInput.value, "草稿A");

  // Click .re-btn inside #run-thread: stays in topic reader, populates #run-re-draft.
  const reBtn = {
    dataset: { re: "e0" },
    closest: (s) => s === ".re-btn[data-re]" ? reBtn : s === "#run-thread" ? runThread : null,
  };
  h.fireClick(reBtn, false);
  assert.equal(shared.topicReaderName, "登录改版");
  assert.equal(runReDraft.hidden, false);
  const owner = runBind.selectDraft();
  assert.equal(owner.reply?.entry, "e0");
  assert.equal(owner.reply?.topic, "登录改版");

  // Submit from #run-composer: sends topic + re, appends live into #run-thread.
  await runBind.send("面板里直接回", Promise.resolve("面板里直接回"), owner, false);
  const panelSay = apiCalls.filter((c) => c.url === "/api/super/say").at(-1);
  assert.equal(panelSay.body.topic, "登录改版");
  assert.equal(panelSay.body.re, "e0");
  assert.match(runThread.innerHTML, /面板里直接回/);

  // Opening goal file okr.md hides #run-composer while preserving topic draft.
  runInput.value = "切文件前草稿";
  h.openGoalBtn();
  assert.equal(shared.topicReaderName, "");
  assert.equal(runComposer.hidden, true);
  assert.equal(runInput.placeholder, "回复…");

  // Reopen "登录改版": draft restored, composer visible again.
  h.openTopicBtn("登录改版");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(runComposer.hidden, false);
  assert.equal(runInput.value, "切文件前草稿");
});

test("r1 P1-2: switching topic reader unlinks old optCompose target, saves its draft, and submits normal reply to new topic", async () => {
  const h = createTopicReplyHarness();
  const { shared, ids, apiCalls, composerBindings } = h;
  const runInput = ids["#run-input"];
  const runOptBar = ids["#run-opt-link-bar"];
  const runBind = composerBindings.get("run-composer");

  // 1. Open Topic B ("数据迁移"), click 「自己写」 on e3, type option draft.
  h.openTopicBtn("数据迁移");
  await new Promise((r) => setTimeout(r, 0));
  shared.optCompose.link("e3", "run");
  assert.equal(shared.optWrite?.entry, "e3");
  assert.equal(shared.optWrite?.scope, "run");
  assert.equal(runOptBar.hidden, false);
  assert.equal(runInput.placeholder, "回复这条…");
  runInput.value = "users_v2 备注草稿";

  // 2. Switch reader to Topic A ("登录改版") -> must unlink e3, hide bar, clear input, set Topic A placeholder!
  h.openTopicBtn("登录改版");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(shared.topicReaderName, "登录改版");
  assert.equal(shared.optWrite, null, "switching topic reader must unlink previous option compose");
  assert.equal(runOptBar.hidden, true);
  assert.equal(runInput.value, "");
  assert.equal(runInput.placeholder, "回复「登录改版」…");
  assert.equal(ids["#run-composer"]._isOptLinked(), false);

  // 3. Submit normal reply in Topic A -> must go to "登录改版", NOT e3 / "数据迁移" / answer=true!
  const owner = runBind.selectDraft();
  await runBind.send("登录改版普通回复", Promise.resolve("登录改版普通回复"), owner, false);
  const req = apiCalls.filter((c) => c.url === "/api/super/say").at(-1);
  assert.equal(req.body.topic, "登录改版");
  assert.equal(req.body.re, "");
  assert.equal(req.body.answer, undefined);

  // 4. Switch back to Topic B and link e3 again -> saved option draft is preserved; manual unlink restores topic placeholder.
  h.openTopicBtn("数据迁移");
  await new Promise((r) => setTimeout(r, 0));
  shared.optCompose.link("e3", "run");
  assert.equal(runInput.value, "users_v2 备注草稿", "previous option draft was saved on reader switch");
  shared.optCompose.unlink("close");
  assert.equal(runInput.placeholder, "回复「数据迁移」…", "unlinking option in topic reader restores topic placeholder");

  // 5. Link e3 again then open okr.md goal file -> unlinks run optWrite cleanly.
  shared.optCompose.link("e3", "run");
  assert.equal(shared.optWrite?.entry, "e3");
  h.openGoalBtn();
  assert.equal(shared.optWrite, null, "opening goal file unlinks previous run option compose");
  assert.equal(runOptBar.hidden, true);
});

test("r2 P1: delayed optCompose failure does not re-link across topic switch, panel close, or goal file switch", async () => {
  const h = createTopicReplyHarness();
  const { shared, ids, apiCalls, composerBindings } = h;
  const runInput = ids["#run-input"];
  const runOptBar = ids["#run-opt-link-bar"];
  const runBind = composerBindings.get("run-composer");

  const origApi = shared.api;
  let pendingSayReject = null;
  shared.api = async (url, opts = {}) => {
    if (url === "/api/super/say" && pendingSayReject) {
      apiCalls.push({ url, body: opts.body });
      const rej = pendingSayReject;
      pendingSayReject = null;
      return await new Promise((_res, reject) => { rej.trigger = reject; });
    }
    return origApi(url, opts);
  };

  // Case 1: in-flight 503 queue_write_failed while user switches Topic B -> Topic A.
  h.openTopicBtn("数据迁移");
  await new Promise((r) => setTimeout(r, 0));
  shared.optCompose.link("e3", "run");
  runInput.value = "乙话题延迟失败草稿";
  const failSwitch = {};
  pendingSayReject = failSwitch;
  const submitSwitch = shared.optCompose.submit("run");
  await new Promise((r) => setTimeout(r, 0));

  h.openTopicBtn("登录改版");
  await new Promise((r) => setTimeout(r, 0));
  runInput.value = "正在甲话题写普通回复";

  failSwitch.trigger(Object.assign(new Error("queue write failed"), { status: 503, code: "queue_write_failed" }));
  await submitSwitch;

  assert.equal(shared.topicReaderName, "登录改版");
  assert.equal(shared.optWrite, null, "delayed 503 must not re-link stale option onto Topic A");
  assert.equal(runOptBar.hidden, true);
  assert.equal(runInput.value, "正在甲话题写普通回复", "Topic A visible input must not be overwritten");

  const owner = runBind.selectDraft();
  await runBind.send(runInput.value, Promise.resolve(runInput.value), owner, false);
  const normalReq = apiCalls.filter((c) => c.url === "/api/super/say").at(-1);
  assert.equal(normalReq.body.topic, "登录改版");
  assert.equal(normalReq.body.re, "");
  assert.equal(normalReq.body.answer, undefined);

  // Returning to Topic B and re-linking e3 still restores the preserved failed draft.
  h.openTopicBtn("数据迁移");
  await new Promise((r) => setTimeout(r, 0));
  shared.optCompose.link("e3", "run");
  assert.equal(runInput.value, "乙话题延迟失败草稿");

  // Case 2: in-flight 503 while user closes the panel -> must not re-link.
  const failClose = {};
  pendingSayReject = failClose;
  const submitClose = shared.optCompose.submit("run");
  await new Promise((r) => setTimeout(r, 0));
  shared.closeTopicReader();
  failClose.trigger(Object.assign(new Error("queue write failed"), { status: 503, code: "queue_write_failed" }));
  await submitClose;
  assert.equal(shared.optWrite, null, "delayed failure after panel close must not re-link");
  assert.equal(shared.optCompose.draftOf("e3"), "乙话题延迟失败草稿");

  // Case 3: in-flight thrown error (catch branch) while user switches to goal file okr.md -> must not re-link.
  h.openTopicBtn("数据迁移");
  await new Promise((r) => setTimeout(r, 0));
  shared.optCompose.link("e3", "run");
  runInput.value = "切目标文件前的草稿";
  const origSendSuper = shared.sendSuper;
  let triggerCatch = null;
  Object.defineProperty(shared, "sendSuper", {
    configurable: true,
    get: () => () => new Promise((_res, reject) => { triggerCatch = reject; }),
  });
  const submitGoal = shared.optCompose.submit("run");
  await new Promise((r) => setTimeout(r, 0));
  h.openGoalBtn();
  triggerCatch(new Error("aborted before ack"));
  await submitGoal;
  assert.equal(shared.optWrite, null, "catch branch after switching to goal file must not re-link");
  assert.equal(ids["#run-composer"].hidden, true);
  assert.equal(shared.optCompose.draftOf("e3"), "切目标文件前的草稿");

  // Case 4: staying on the same Topic B when delayed 503 returns -> DOES re-link for retry.
  Object.defineProperty(shared, "sendSuper", { configurable: true, get: () => origSendSuper });
  h.openTopicBtn("数据迁移");
  await new Promise((r) => setTimeout(r, 0));
  shared.optCompose.link("e3", "run");
  const failSame = {};
  pendingSayReject = failSame;
  const submitSame = shared.optCompose.submit("run");
  await new Promise((r) => setTimeout(r, 0));
  failSame.trigger(Object.assign(new Error("queue write failed"), { status: 503, code: "queue_write_failed" }));
  await submitSame;
  assert.equal(shared.optWrite?.entry, "e3", "failure on same open topic reader still re-links for retry");
  assert.equal(runOptBar.hidden, false);
  assert.equal(runInput.value, "切目标文件前的草稿");
});
