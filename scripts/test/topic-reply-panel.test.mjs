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

test("r3 P1: delayed 503 and catch never re-link after close+reopen same topic or starting a new normal edit", async () => {
  const h = createTopicReplyHarness();
  const { shared, ids, apiCalls, composerBindings } = h;
  const runInput = ids["#run-input"];
  const runOptBar = ids["#run-opt-link-bar"];
  const runComposer = ids["#run-composer"];
  const runBind = composerBindings.get("run-composer");

  const origApi = shared.api;
  const origSendSuper = shared.sendSuper;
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

  async function startFailure(mode, draftText) {
    shared.optCompose.link("e3", "run");
    runInput.value = draftText;
    runInput.dispatch("input");
    if (mode === "503") {
      const box = {};
      pendingSayReject = box;
      const promise = shared.optCompose.submit("run");
      await new Promise((r) => setTimeout(r, 0));
      return {
        fail: async () => {
          box.trigger(Object.assign(new Error("queue write failed"), { status: 503, code: "queue_write_failed" }));
          await promise;
        },
      };
    }
    let triggerCatch = null;
    Object.defineProperty(shared, "sendSuper", {
      configurable: true,
      get: () => () => new Promise((_res, reject) => { triggerCatch = reject; }),
    });
    const promise = shared.optCompose.submit("run");
    await new Promise((r) => setTimeout(r, 0));
    return {
      fail: async () => {
        triggerCatch(new Error("network aborted"));
        await promise;
        Object.defineProperty(shared, "sendSuper", { configurable: true, get: () => origSendSuper });
      },
    };
  }

  for (const mode of ["503", "catch"]) {
    // 1. Close and reopen the SAME topic, then type a normal draft -> must NOT re-link or overwrite.
    h.openTopicBtn("数据迁移");
    await new Promise((r) => setTimeout(r, 0));
    const draft1 = `乙话题失败草稿-${mode}-reopen`;
    const req1 = await startFailure(mode, draft1);

    shared.closeTopicReader();
    h.openTopicBtn("数据迁移");
    await new Promise((r) => setTimeout(r, 0));
    runInput.value = `重开后的普通草稿-${mode}`;
    runInput.dispatch("input");

    await req1.fail();
    assert.equal(shared.topicReaderName, "数据迁移");
    assert.equal(shared.optWrite, null, `${mode}: reopen same topic must not re-link stale option`);
    assert.equal(runOptBar.hidden, true);
    assert.equal(runInput.value, `重开后的普通草稿-${mode}`, `${mode}: reopened normal draft must stay intact`);
    assert.equal(shared.optCompose.draftOf("e3"), draft1, `${mode}: failed option draft stays preserved for manual retry`);

    // Next normal reply must NOT carry stale re/answer/pick.
    const nextText = `重开后发送普通回复-${mode}`;
    runInput.value = nextText;
    assert.equal(runComposer._onOptSubmit({ preventDefault() {} }), false);
    const owner1 = runBind.selectDraft();
    await runBind.send(nextText, Promise.resolve(nextText), owner1, false);
    const sent1 = apiCalls.filter((c) => c.url === "/api/super/say").at(-1);
    assert.equal(sent1.body.topic, "数据迁移");
    assert.equal(sent1.body.re, "");
    assert.equal(sent1.body.answer, undefined);
    assert.equal(sent1.body.pick, undefined);
    runInput.value = "";
    runComposer._saveDraft();

    // User can still manually recover the preserved failed option draft.
    shared.optCompose.link("e3", "run");
    assert.equal(runInput.value, draft1);
    shared.optCompose.unlink("close");

    // 2. Close and reopen SAME topic without typing anything -> new edit instance also does not auto-relink.
    const draft2 = `乙话题失败草稿-${mode}-reopen-empty`;
    const req2 = await startFailure(mode, draft2);
    shared.closeTopicReader();
    h.openTopicBtn("数据迁移");
    await new Promise((r) => setTimeout(r, 0));
    await req2.fail();
    assert.equal(shared.optWrite, null, `${mode}: empty reopened same topic must not re-link stale option`);
    assert.equal(runOptBar.hidden, true);
    assert.equal(shared.optCompose.draftOf("e3"), draft2);

    // 3. Keep panel open, start typing a new normal draft -> must NOT re-link or overwrite.
    const draft3 = `乙话题失败草稿-${mode}-edit`;
    const req3 = await startFailure(mode, draft3);
    runInput.value = `面板未关新普通草稿-${mode}`;
    runInput.dispatch("input");
    await req3.fail();
    assert.equal(shared.optWrite, null, `${mode}: typing new normal draft in open panel must not re-link`);
    assert.equal(runOptBar.hidden, true);
    assert.equal(runInput.value, `面板未关新普通草稿-${mode}`);
    assert.equal(shared.optCompose.draftOf("e3"), draft3);

    const owner3 = runBind.selectDraft();
    await runBind.send(runInput.value, Promise.resolve(runInput.value), owner3, false);
    const sent3 = apiCalls.filter((c) => c.url === "/api/super/say").at(-1);
    assert.equal(sent3.body.topic, "数据迁移");
    assert.equal(sent3.body.re, "");
    assert.equal(sent3.body.answer, undefined);
    assert.equal(sent3.body.pick, undefined);
    runInput.value = "";
    runComposer._saveDraft();

    // 4. Keep panel open, type and clear back to "" -> input revision still prevents auto-relink.
    const draft4 = `乙话题失败草稿-${mode}-typed-cleared`;
    const req4 = await startFailure(mode, draft4);
    runInput.value = "临时输入";
    runInput.dispatch("input");
    runInput.value = "";
    runInput.dispatch("input");
    await req4.fail();
    assert.equal(shared.optWrite, null, `${mode}: typing then clearing still marks a new normal edit`);
    assert.equal(shared.optCompose.draftOf("e3"), draft4);

    // 5. Keep panel open, quote another message -> draft revision prevents auto-relink.
    const draft5 = `乙话题失败草稿-${mode}-quote`;
    const req5 = await startFailure(mode, draft5);
    const reBtn = {
      dataset: { re: "e3" },
      closest: (s) => s === ".re-btn[data-re]" ? reBtn : s === "#run-thread" ? ids["#run-thread"] : null,
    };
    h.fireClick(reBtn, false);
    await req5.fail();
    assert.equal(shared.optWrite, null, `${mode}: quoting a message while in-flight prevents auto-relink`);
    assert.equal(ids["#run-re-draft"].hidden, false);
    assert.equal(shared.optCompose.draftOf("e3"), draft5);
    runBind.selectDraft().reply = null;
    ids["#run-re-draft"].hidden = true;

    // 6. Keep panel open, no new edit at all (even when form submit event completes after _onOptSubmit) -> DOES re-link for retry.
    const draft6 = `乙话题失败草稿-${mode}-untouched`;
    shared.optCompose.link("e3", "run");
    runInput.value = draft6;
    runInput.dispatch("input");
    const submitEv = { preventDefault() {} };
    let failUntouched;
    if (mode === "503") {
      const box = {};
      pendingSayReject = box;
      assert.equal(runComposer._onOptSubmit(submitEv), true);
      runComposer.dispatch("submit", submitEv);
      await new Promise((r) => setTimeout(r, 0));
      failUntouched = async () => {
        box.trigger(Object.assign(new Error("queue write failed"), { status: 503, code: "queue_write_failed" }));
        await new Promise((r) => setTimeout(r, 0));
      };
    } else {
      let triggerCatch = null;
      Object.defineProperty(shared, "sendSuper", {
        configurable: true,
        get: () => () => new Promise((_res, reject) => { triggerCatch = reject; }),
      });
      assert.equal(runComposer._onOptSubmit(submitEv), true);
      runComposer.dispatch("submit", submitEv);
      await new Promise((r) => setTimeout(r, 0));
      failUntouched = async () => {
        triggerCatch(new Error("network aborted"));
        await new Promise((r) => setTimeout(r, 0));
        Object.defineProperty(shared, "sendSuper", { configurable: true, get: () => origSendSuper });
      };
    }
    await failUntouched();
    assert.equal(shared.optWrite?.entry, "e3", `${mode}: untouched same open panel still re-links for retry`);
    assert.equal(runOptBar.hidden, false);
    assert.equal(runInput.value, draft6);
    shared.optCompose.unlink("close");
  }
});
