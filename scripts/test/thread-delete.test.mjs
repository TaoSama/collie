import assert from "node:assert/strict";
import test from "node:test";
import vm from "node:vm";
import { readAppSource } from "./app-source.cjs";

const app = readAppSource();
const start = app.indexOf("  const mainEventThread");
const end = app.indexOf("  // ───────────────────────────── timers:", start);
assert.ok(start >= 0 && end > start);

const main = "chat:main", plain = "verify-next-release", lark = "ext:larkx:group#topic";

function fixture({ confirm = null, fail = null, previewFail = null } = {}) {
  const calls = [], asks = [], focus = [], errors = [], draws = [];
  const autoData = { triggers: {
    threads: [{ id: main }, { id: plain, triggers: ["last"] }, { id: lark, subscribers: ["worker-1"] }],
    triggers: [{ thread: main }, { thread: plain }, { thread: lark }],
    counts: { [main]: 100, [plain]: 4, [lark]: 1 },
    lark_threads: { [lark]: { name: "项目群", from: "你", is_topic: true } },
  } };
  const context = vm.createContext({
    CSS: { escape: (s) => s },
    $: (selector) => ({ focus: () => focus.push(selector), addEventListener() {} }),
    esc: String, ico: (name) => name, sepTime: () => "17:00", fullTime: () => "17:00", wechatThreadName: (id) => id,
    autoData, autoInflight: { triggers: {} },
    larkThreadOpen: { id: lark, messages: [] }, view: "auto", autoTab: "events", eventsSub: "threads",
    ask: (options) => { asks.push(options); return Promise.resolve(confirm); },
    api: async (path, options) => {
      const { ids, preview, snapshot } = options.body;
      calls.push({ path, ids: [...ids], hub: options.hub, ...(preview ? { preview } : { snapshot }) });
      if (preview) {
        if (previewFail) throw new Error(previewFail);
        return { count: ids[0] === plain ? 5 : 1, trigger: 42, entry: 43, exists: true };
      }
      if (fail) throw new Error(fail);
      return { deleted: options.body.ids, missing: [] };
    },
    drawAuto: (data) => draws.push(data), loadAuto: async () => {},
    toast: (message, tone) => errors.push({ message, tone }),
  });
  const { threadsHTML, deleteEventThread } = vm.runInContext(app.slice(start, end) +
    "\n({ threadsHTML, deleteEventThread });", context);
  return {
    context, calls, asks, focus, errors, draws, autoData,
    render: () => threadsHTML(autoData.triggers.threads, autoData.triggers.counts, autoData.triggers.lark_threads, new Map()),
    remove: (id) => deleteEventThread({ dataset: { threadDelete: id } }),
  };
}

test("deletable event rows use trash-2 and the main thread has no delete entry", async () => {
  const f = fixture({ confirm: true });
  const html = f.render();
  assert.doesNotMatch(html, /data-thread-delete="chat:main"/);
  assert.match(html, /data-thread-delete="verify-next-release" aria-label="删除线程 verify-next-release">trash-2/);
  assert.match(html, /lark-thread-toggle.*aria-expanded="true".*\n(?:.*\n){1,3}.*data-thread-delete="ext:larkx:group#topic"/);
  await f.remove(main);
  assert.equal(f.asks.length, 0);
  assert.equal(f.calls.length, 0);
});

test("ordinary thread confirmation uses the total, defaults to cancel, and restores focus", async () => {
  const f = fixture();
  await f.remove(plain);
  assert.deepEqual(JSON.parse(JSON.stringify(f.asks[0])), {
    title: "删除线程？", text: "verify-next-release\n将永久删除此线程及其 5 条事件记录。\n删除后无法恢复。",
    ok: "永久删除", warn: true,
  });
  assert.deepEqual(f.focus, ["#ask [data-ask-cancel]", '#auto-body [data-thread-delete="verify-next-release"]']);
  assert.deepEqual(f.calls, [{ path: "/api/super/threads/delete", ids: [plain], hub: false, preview: true }]);
  assert.equal(f.autoData.triggers.threads.length, 3);
});

test("deletion names subscribed agents, explains external records, and redraws only current data", async () => {
  const f = fixture({ confirm: true });
  await f.remove(lark);
  assert.match(f.asks[0].text, /项目群 · 你\n将永久删除 Duomu 中的此线程及其 1 条事件记录。/);
  assert.match(f.asks[0].text, /移除 worker-1 的订阅，不会停止 Agent 会话。/);
  assert.match(f.asks[0].text, /原渠道消息会保留。\n收到新的触发事件后，此线程可重新出现。/);
  assert.deepEqual(f.calls, [
    { path: "/api/super/threads/delete", ids: [lark], hub: false, preview: true },
    { path: "/api/super/threads/delete", ids: [lark], hub: false, snapshot: { count: 1, trigger: 42, entry: 43, exists: true } },
  ]);
  assert.deepEqual([...f.autoData.triggers.threads.map(({ id }) => id)], [main, plain]);
  assert.deepEqual([...f.autoData.triggers.triggers.map(({ thread }) => thread)], [main, plain]);
  assert.equal(f.autoData.triggers.counts[lark], undefined);
  assert.equal(f.autoData.triggers.lark_threads[lark], undefined);
  assert.equal(f.context.autoInflight.triggers, undefined);
  assert.equal(f.context.larkThreadOpen, null);
  assert.equal(f.draws.length, 1);
});

test("a server refusal leaves the row in place and uses the existing toast", async () => {
  const f = fixture({ confirm: true, fail: "线程正在投递" });
  await f.remove(lark);
  assert.equal(f.autoData.triggers.threads.length, 3);
  assert.equal(f.draws.length, 0);
  assert.deepEqual(f.errors, [{ message: "线程正在投递", tone: "attn" }]);
  assert.equal(f.focus.at(-1), '#auto-body [data-thread-delete="ext:larkx:group#topic"]');
});


test("a rejected preview leaves the confirmation closed", async () => {
  const f = fixture({ confirm: true, previewFail: "enabled timer" });
  await f.remove(lark);
  assert.equal(f.asks.length, 0);
  assert.equal(f.calls.length, 1);
  assert.equal(f.autoData.triggers.threads.length, 3);
  assert.deepEqual(f.errors, [{ message: "enabled timer", tone: "attn" }]);
});
