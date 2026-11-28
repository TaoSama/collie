import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const section = (a, b) => app.slice(app.indexOf(a), app.indexOf(b, app.indexOf(a)));

function fixture() {
  const convs = ["one", "two"].map((id) => ({ id, ext: "larkx", on: true }));
  const reads = [], draws = [], seen = [];
  const context = {
    autoData: { inbox: { convs } },
    view: "auto",
    autoTab: "inbox",
    inboxLark: { reset() {}, refreshTopic: () => Promise.resolve() },
    collieInboxLark: { isRoot: () => true },
    api: (path, options) => {
      if (options?.body) { seen.push(options.body.id); return Promise.resolve(); }
      return new Promise((resolve, reject) => reads.push({ path, resolve, reject }));
    },
    narrow: () => false,
    syncInboxChrome() {},
    toast() {},
    currentDetail: (id, detail, top, bottom) => draws.push({ id, detail, top, bottom }),
  };
  const run = vm.runInNewContext([
    section("  let inboxCur =", "  function switchInboxTopic"),
    "let inboxDraftSeq = 0;",
    "function drawAuto() { currentDetail(inboxCur, inboxDetail, inboxNeedTop, inboxNeedBottom); }",
    section("  function openInboxConv(", "  function closeInboxConv("),
    section("  let inboxLoading =", "  async function setConv("),
    "({ openInboxConv, loaded: () => inboxLoading?.promise })",
  ].join("\n"), context);
  const detail = (index, text, topic = false) => ({
    conv: { ...convs[index] }, msgs: [{ id: "msg", text }], lark: { topic_mode: topic },
  });
  return { ...run, convs, draws, detail, reads, seen };
}

test("reopening uses cached topic history before the refresh completes", async () => {
  const f = fixture();
  f.openInboxConv("one");
  assert.equal(f.draws.at(-1).detail, null);
  f.reads[0].resolve(f.detail(0, "old", true));
  await f.loaded();

  f.openInboxConv("two");
  f.openInboxConv("one");
  assert.equal(f.draws.at(-1).detail.msgs[0].text, "old");
  assert.equal(f.draws.at(-1).top, true);
  assert.deepEqual(f.seen, ["one", "two", "one"]);
  const refresh = f.loaded();
  f.reads[2].resolve(f.detail(0, "new", true));
  await refresh;
  f.reads[1].resolve(f.detail(1, "late"));
  await Promise.resolve();
  assert.equal(f.draws.at(-1).detail.msgs[0].text, "new");
});

test("a conversation whose handling changed skips the cached context", async () => {
  const f = fixture();
  f.openInboxConv("one");
  f.reads[0].resolve(f.detail(0, "saved context"));
  await f.loaded();
  f.openInboxConv("two");
  f.convs[0].on = false;
  f.openInboxConv("one");
  assert.equal(f.draws.at(-1).detail, null);
  assert.equal(f.draws.at(-1).bottom, true);
});
