import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const section = (a, b) => app.slice(app.indexOf(a), app.indexOf(b, app.indexOf(a)));

function fixture(ids = ["one", "two"]) {
  const convs = ids.map((id) => ({ id, ext: "larkx", on: true, last_at: "now", preview: "latest" }));
  const reads = [], draws = [], seen = [], writes = [], frames = [], canceled = [];
  const context = {
    autoData: { inbox: { convs } },
    view: "auto",
    autoTab: "inbox",
    inboxList: { cancelRead: (id) => canceled.push(id) },
    inboxLark: { reset() {}, refreshTopic: () => Promise.resolve() },
    collieInboxLark: { isRoot: () => true },
    api: (path, options) => {
      if (options?.body?.seen) { seen.push(options.body.id); return Promise.resolve(); }
      if (options?.body) return new Promise((resolve) => writes.push(resolve));
      return new Promise((resolve, reject) => reads.push({ path, resolve, reject }));
    },
    $: () => ({ addEventListener() {} }),
    fetchAuto: async () => {},
    requestAnimationFrame: (fn) => frames.push(fn),
    narrow: () => false,
    syncInboxChrome() {},
    toast() {},
    currentDetail: (id, detail, top, bottom, fromPoll) => draws.push({ id, detail, top, bottom, fromPoll }),
  };
  const run = vm.runInNewContext([
    section("  let inboxCur =", "  function switchInboxTopic"),
    "let inboxDraftSeq = 0;",
    "function drawAuto(_r, _restore, fromPoll) { currentDetail(inboxCur, inboxDetail, inboxNeedTop, inboxNeedBottom, fromPoll); }",
    section("  function openInboxConv(", "  function syncInboxConv("),
    section("  let inboxLoading =", "  async function extConfigure("),
    section("  function clearInboxDetails(", "  // The 接入 page open:"),
    "({ openInboxConv, closeInboxConv, setConv, forgetInboxExtension, refreshInboxAfterBlur, loaded: () => inboxLoading?.promise })",
  ].join("\n"), context);
  const detail = (index, text, topic = false) => ({
    conv: { ...convs[index] }, msgs: [{ id: "msg", text }], lark: { topic_mode: topic },
  });
  return { ...run, convs, draws, detail, reads, seen, writes, frames, canceled };
}

test("opening a conversation cancels its delayed inbox read", async () => {
  const f = fixture();
  f.openInboxConv("one");
  assert.deepEqual(f.canceled, ["one"]);
  assert.deepEqual(f.seen, ["one"]);
  f.reads[0].resolve(f.detail(0, "history"));
  await f.loaded();
});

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

test("cached messages use current list settings including omitted fields", async () => {
  const f = fixture();
  f.openInboxConv("one");
  const cached = f.detail(0, "saved context");
  Object.assign(cached.conv, { anyone: true, allow_dangerous: true, no_footer: true, name: "old name" });
  f.reads[0].resolve(cached);
  await f.loaded();
  f.openInboxConv("two");
  Object.assign(f.convs[0], { name: "new name", handler: "agent", send_as: "bot", send_media: "none" });
  f.openInboxConv("one");
  assert.equal(f.draws.at(-1).detail.msgs[0].text, "saved context");
  assert.deepEqual(f.draws.at(-1).detail.conv, f.convs[0]);
  assert.ok(!Object.hasOwn(f.draws.at(-1).detail.conv, "allow_dangerous"));
});

for (const [name, change] of Object.entries({
  unread: { unread: 1 }, timestamp: { last_at: "later" }, preview: { preview: "new" }, owner: { owner: true },
})) {
  test(`a changed ${name} prevents the cached first frame`, async () => {
    const f = fixture();
    f.openInboxConv("one");
    f.reads[0].resolve(f.detail(0, "old"));
    await f.loaded();
    f.openInboxConv("two");
    Object.assign(f.convs[0], change);
    f.openInboxConv("one");
    assert.equal(f.draws.at(-1).detail, null);
    f.reads[2].resolve(f.detail(0, "new"));
    await f.loaded();
    assert.equal(f.draws.at(-1).detail.msgs[0].text, "new");
  });
}

test("leaving the composer retries a pending draw on the next frame", async () => {
  const f = fixture();
  f.openInboxConv("one");
  const before = f.draws.length;
  const send = {};
  const ev = { target: { closest: () => ({ contains: (el) => el === send }) }, relatedTarget: send };
  f.refreshInboxAfterBlur(ev);
  assert.equal(f.frames.length, 0, "moving focus to Send keeps the composer");
  ev.relatedTarget = null;
  f.refreshInboxAfterBlur(ev);
  assert.equal(f.draws.length, before);
  f.frames.shift()();
  assert.equal(f.draws.length, before + 1);
  assert.equal(f.draws.at(-1).fromPoll, true);
  f.refreshInboxAfterBlur(ev);
  f.openInboxConv("two");
  const switched = f.draws.length;
  f.frames.shift()();
  assert.equal(f.draws.length, switched);
});

for (const destination of ["closed", "two"]) {
  test(`settings completion leaves a ${destination} conversation alone`, async () => {
    const f = fixture();
    f.openInboxConv("one");
    const saving = f.setConv({ on: false });
    if (destination === "closed") f.closeInboxConv(true);
    else f.openInboxConv(destination);
    const request = f.loaded();
    const count = f.reads.length;
    f.writes[0]();
    await saving;
    assert.equal(f.reads.length, count);
    assert.equal(f.loaded(), request);
    assert.equal(f.draws.at(-1).id, destination === "closed" ? "" : destination);
  });
}

test("forgetting an extension drops its selected detail and ignores a late reply", async () => {
  const f = fixture(["larkx:one", "larkx:two"]);
  f.openInboxConv("larkx:one");
  f.reads[0].resolve(f.detail(0, "old account"));
  await f.loaded();
  f.openInboxConv("larkx:two");
  const late = f.loaded();
  f.forgetInboxExtension("larkx");
  assert.equal(f.loaded(), undefined);
  assert.equal(f.draws.at(-1).detail, null);
  f.reads[1].resolve(f.detail(1, "late"));
  await late;
  assert.equal(f.draws.at(-1).id, "");
  f.openInboxConv("larkx:one");
  assert.equal(f.draws.at(-1).detail, null);
});
