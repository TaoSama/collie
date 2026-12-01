import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (char) => ({
  "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;",
}[char]));
const ctx = {
  window: { collieIcons: { svg: () => "" } },
  collieInboxMessage: { legacyPreview: (s) => s || "" },
};
for (const file of ["ext.js", "workbench-messages.js"]) {
  vm.runInNewContext(readFileSync(new URL(`../../web/${file}`, import.meta.url), "utf8"), ctx);
}
const ext = ctx.window.collieExt;
ext.init({ esc, when: String, md: esc, workerHref: () => "" });

function conv(id, ext, kind, props = {}) {
  return { id, ext, kind, chat: id, name: id, label: ext === "larkx" ? "飞书" : "微信", ...props };
}

const convs = [
  conv("unread-dm", "larkx", "dm", { unread: 2 }),
  conv("unread-mention", "larkx", "group", { unread: 1, at_me: true }),
  conv("mute", "larkx", "dm", { unread: 1, muted: true }),
  conv("alarm", "larkx", "group", { unread: 1, tags: ["alert"] }),
  conv("old-alarm", "larkx", "group", { unread: 0, tags: ["alert"] }),
  conv("read", "wechat", "dm", { unread: 0, pinned: true }),
  conv("group", "wechat", "group", { unread: 1, name: "线上告警", preview: "普通会话" }),
  conv("bot", "larkx", "dm", { unread: 1, tags: ["bot"], on: true }),
  conv("owner", "wechat", "dm", { unread: 1, owner: true }),
  conv("hidden", "larkx", "dm", { unread: 3, hidden: true }),
];
const data = { convs };
const ids = (items) => Array.from(items, (c) => c.id);

test("workbench filters use visible conversations across channels and require an explicit alert tag", () => {
  const pick = (filter) => ids(ext.inboxShown(data, ext.workbenchChannel, filter));
  assert.deepEqual(pick(), ["unread-dm", "unread-mention", "alarm"]);
  assert.deepEqual(pick("all"), ids(convs.filter((c) => !c.hidden)));
  assert.deepEqual(pick("unread"), ["unread-dm", "unread-mention", "mute", "alarm", "group", "bot", "owner"]);
  assert.deepEqual(pick("at"), ["unread-mention"]);
  assert.deepEqual(pick("dm"), ["unread-dm", "mute", "read"]);
  assert.deepEqual(pick("group"), ["unread-mention", "group"]);
  assert.deepEqual(pick("alarm"), ["alarm", "old-alarm"]);
  assert.deepEqual(ids(ext.inboxShown(data, ext.workbenchChannel, "need", "ordinary", new Set(["alarm"]))), ["alarm"]);
});

test("shared inbox rendering preserves per-channel and AI views outside the aggregated list", () => {
  assert.deepEqual(ids(ext.inboxShown(data, "wechat", "pinned")), ["read"]);
  assert.deepEqual(ids(ext.inboxShown(data, "larkx", "dm")), ["unread-dm", "mute"]);
  assert.deepEqual(ids(ext.inboxShown(data, "on", "")), ["bot"]);
  const list = ext.inboxHTML(data, "", null, ext.workbenchChannel, "need");
  assert.match(list, /data-inbox-channel="larkx"/);
  assert.match(list, /data-inbox-channel="wechat"/);
  assert.match(list, /data-inbox-channel="on"/);
  assert.match(list, /data-inbox-search/);
  assert.match(list, /data-inbox-read-all/);
  assert.doesNotMatch(list, /data-inbox-sub/);
  assert.match(ext.inboxListRowsHTML(data, "", "larkx", "unread"), /\[有人@我\]/);
  assert.match(list, /class="inbox-at">@我/);
  assert.match(list, /class="wb-messages-alert">告警/);
});

test("workbench header counts the visible filters and displays actual channel checks and machine labels", () => {
  const checked = new Date(Date.now() - 125_000).toISOString();
  const header = ext.workbenchMessagesHTML({ ...data, channel_sync: {
    larkx: { state: "healthy", machine: "node<&", checked_at: checked },
    wechat: { state: "login", machine: "node-b" },
  } }, "need");
  assert.match(header, /data-wb-inbox-filter="need" aria-pressed="true"><span>需要看<\/span><span class="wb-messages-filter-count">3/);
  assert.match(header, /data-state="healthy".+飞书 · 正常 · <time .+>2 分钟前检查/);
  assert.match(header, /data-state="login".+微信 · 未登录/);
  assert.match(header, /运行在 node&lt;&amp; \/ node-b/);
  assert.doesNotMatch(ext.workbenchMessagesHTML(data), /wb-messages-channel/);
  assert.doesNotMatch(ext.workbenchMessagesHTML(data, null), /aria-pressed="true"/);
});

test("workbench detail reuses the Collie action and keeps the explicit mark-read path", () => {
  const opts = { workbench: true, composerMode: "collie" };
  assert.match(ext.convHTML({ conv: convs[0] }, "", opts), /data-wb-inbox-done>不用回/);
  const alarm = ext.convHTML({ conv: convs[3] }, "", opts);
  assert.match(alarm, /data-wb-inbox-done>标为已看/);
  assert.match(alarm, /data-conv-send-collie data-wb-inbox-watch><span>交给 Collie 盯着/);
  assert.match(alarm, /data-conv-mode="reply"/);
  assert.doesNotMatch(ext.convHTML({ conv: convs[3] }, "", { composerMode: "collie" }), /data-wb-inbox-done|交给 Collie 盯着/);
});
