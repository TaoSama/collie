import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const code = readFileSync(new URL("../../web/inbox-list.js", import.meta.url), "utf8");

function fixture({ sending, committing, drawing } = {}) {
  const timers = new Map(), notices = [], sent = [], listeners = new Map();
  const data = { convs: [{ id: "chat", ext: "wechat", last_at: "old", unread: 1, app_unread: 1 }] };
  let next = 0;
  const ctx = {
    window: {}, innerWidth: 390,
    setTimeout: (callback) => { timers.set(++next, callback); return next; },
    clearTimeout: (id) => timers.delete(id),
  };
  vm.runInNewContext(code, ctx);
  const list = ctx.window.collieInboxList.bind({
    addEventListener: (type, listener) => listeners.set(type, listener),
    querySelector: () => null,
  }, {
    data: () => data,
    api: sending || (async (_path, { body }) => { sent.push(body.if_current); }),
    commit: async (_, change) => {
      if (committing) await committing;
      data.convs[0] = change(data.convs[0]);
    },
    draw: drawing || (() => {}),
    toast: (_, _kind, opts) => {
      const notice = { action: opts?.action, closed: false };
      notices.push(notice);
      return () => { notice.closed = true; };
    },
  });
  return { data, list, timers, notices, sent, listeners };
}

test("undo and opening a conversation both cancel a delayed read", () => {
  const f = fixture();
  f.list.act("chat", "read");
  assert.equal(f.list.present(f.data).convs[0].unread, 0);
  f.notices[0].action.onClick();
  assert.equal(f.list.present(f.data).convs[0].unread, 1);
  f.list.act("chat", "read");
  f.list.cancelRead("chat");
  assert.equal(f.timers.size, 0);
  assert.ok(f.notices.every((n) => n.closed));
  assert.deepEqual(f.sent, []);
});

for (const action of ["present", "read", "pointermove"]) {
  test(`new unread messages retire the old timer during ${action}`, async () => {
    const f = fixture();
    f.list.act("chat", "read");
    const oldTimer = [...f.timers.keys()][0];
    f.data.convs[0] = { ...f.data.convs[0], last_at: "new", unread: 2, app_unread: 2 };
    if (action === "present") {
      assert.equal(f.list.present(f.data).convs[0].unread, 2);
    } else if (action === "pointermove") {
      const shifts = [];
      const row = {
        dataset: { conv: "chat" }, setPointerCapture() {},
        parentElement: { classList: { add() {} }, style: { setProperty: (_, value) => shifts.push(value) } },
      };
      f.listeners.get("pointerdown")({
        isPrimary: true, pointerType: "touch", pointerId: 1, clientX: 130, clientY: 100,
        target: { closest: (selector) => selector === ".inbox-row" ? row : null },
      });
      f.listeners.get("pointermove")({ pointerId: 1, clientX: 215, clientY: 100 });
      assert.deepEqual(shifts, ["85px"]);
    }
    f.list.act("chat", "read");
    assert.equal(f.timers.has(oldTimer), false);
    assert.ok(f.notices[0].closed);
    assert.equal(f.timers.size, 1);
    f.notices[0].action.onClick();
    assert.equal(f.timers.size, 1);
    await [...f.timers.values()][0]();
    assert.equal(f.sent.length, 1);
    assert.equal(f.sent[0].last_at, "new");
    assert.equal(f.sent[0].unread, 2);
  });
}

test("opening applies the read acknowledgement while a stale list request finishes", async () => {
  let finishList, didDraw;
  const drawn = new Promise((resolve) => { didDraw = resolve; });
  const f = fixture({
    sending: async () => ({ conv: { id: "chat", last_at: "old", unread: 0 } }),
    committing: new Promise((resolve) => { finishList = resolve; }),
    drawing: didDraw,
  });
  const saving = f.list.seen("chat");
  await drawn;
  assert.equal(f.data.convs[0].unread, 1);
  assert.equal(f.list.present(f.data).convs[0].unread, 0);
  finishList();
  await saving;
  assert.equal(f.data.convs[0].unread, 0);
});

test("an older read acknowledgement preserves newly unread messages", async () => {
  let confirmRead;
  const f = fixture({ sending: () => new Promise((resolve) => { confirmRead = resolve; }) });
  const saving = f.list.seen("chat");
  // Some feeds update their unread count before repairing the last message preview.
  f.data.convs[0] = { ...f.data.convs[0], unread: 2, app_unread: 2 };
  confirmRead({ conv: { id: "chat", last_at: "old", unread: 0 } });
  await saving;
  assert.equal(f.list.present(f.data).convs[0].unread, 2);
});

test("a failed read acknowledgement leaves unread state available for retry", async () => {
  const f = fixture({ sending: async () => { throw new Error("connection interrupted"); } });
  await f.list.seen("chat");
  assert.equal(f.list.present(f.data).convs[0].unread, 1);
  assert.equal(f.notices.length, 1);
});
