import { readAppSource } from "./app-source.cjs";
// web/ext.js: extension list ordering and WeChat nickname/avatar settings.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const ctx = { window: { addEventListener() {} }, document: { addEventListener() {} } };
ctx.collieInboxMessage = ctx.window.collieInboxMessage = {
  render: (v) => String(v?.text || ""),
  legacyPreview: (s) => String(s || ""),
  plainText: (s) => esc(s),
};
vm.runInNewContext(readFileSync(new URL("../../web/icons.js", import.meta.url), "utf8"), ctx);
vm.runInNewContext(readFileSync(new URL("../../web/machines.js", import.meta.url), "utf8"), ctx);
vm.runInNewContext(readFileSync(new URL("../../web/inbox-group-receipts.js", import.meta.url), "utf8"), ctx);
vm.runInNewContext(readFileSync(new URL("../../web/inbox-lark.js", import.meta.url), "utf8"), ctx);
ctx.collieInboxLark = ctx.window.collieInboxLark;
for (const file of ["markdown.js", "inbox-emoji.js"]) {
  vm.runInNewContext(readFileSync(new URL(`../../web/${file}`, import.meta.url), "utf8"), ctx);
}
vm.runInNewContext(readFileSync(new URL("../../web/lark-doc-icons.js", import.meta.url), "utf8"), ctx);
vm.runInNewContext(readFileSync(new URL("../../web/ext.js", import.meta.url), "utf8"), ctx);
const ext = ctx.window.collieExt;
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
ctx.collieInboxLark.init(esc);
ext.init({
  esc,
  hhmm: String, calendarDate: String, fullTime: (t) => String(t ?? ""),
  md: (s) => String(s ?? ""),
  workerHref: () => "",
});

test("hooksList places built-in extensions before marketplace and local extensions", () => {
  const html = ext.hooksList({
    extensions: [
      { manifest: { id: "aster-statusline", name: "Aster", market: { repo: "o/r" } }, setting: { enabled: false } },
      { manifest: { id: "workbench", name: "工作台", runtime: { feature: "workbench" } }, setting: { enabled: true } },
      { manifest: { id: "000-local", name: "本地", local: true }, setting: { enabled: false } },
      { manifest: { id: "wechat", name: "微信", runtime: { builtin: "wechat" } }, setting: { enabled: true } },
      { manifest: { id: "larkx", name: "飞书", runtime: { command: "bin/larkx" } }, setting: { enabled: true } },
      { manifest: { id: "usage", name: "订阅用量", runtime: { feature: "usage" } }, setting: { enabled: false } },
      { manifest: { id: "notes", name: "笔记", market: { repo: "o/r" } }, setting: { enabled: false } },
    ],
    machines: [],
  }, { convs: [] }, { markets: [] });
  const ids = [...html.matchAll(/href="#\/auto\/hooks\/ext\/([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(ids, ["usage", "larkx", "wechat", "workbench", "aster-statusline", "notes", "000-local"]);
});

test("connection details keep their original status when incoming sync is reconnecting", () => {
  const v = {
    manifest: { id: "larkx", runtime: { command: "larkx" }, contributes: { connector: { login: "qr" } } },
    setting: { enabled: true },
    proc: { state: "running" },
    status: { state: "ok", account: "示例账号", sync_state: "disconnected" },
    problem: "node is reconnecting",
  };
  assert.equal(ext.stateOf(v).text, "已登录 · 示例账号");
  assert.equal(ext.stateOf({ ...v, status: { state: "not_signed_in" } }).label, "未登录");
  assert.equal(ext.stateOf({ ...v, proc: null }).label, "出错");
});

test("extPage shows WeChat nickname and avatar controls beside it, and not on other extensions", () => {
  const wechatManifest = JSON.parse(readFileSync(new URL("../../extensions/wechat/collie-extension.json", import.meta.url), "utf8"));
  assert.equal(wechatManifest.configuration.properties.conversation_name.title, "昵称");

  const base = {
    manifest: { ...wechatManifest, icon_url: "/api/ext/wechat/icon?v=1" },
    setting: { id: "wechat", enabled: true, machine: "", config: { conversation_name: "微信ClawBot" } },
  };
  ext.learn({ extensions: [base] });

  const unsetHTML = ext.extPage(base, { machines: [] }, null, { convs: [] });
  assert.match(unsetHTML, /<label>昵称<input data-ext-config="conversation_name"/);
  assert.doesNotMatch(unsetHTML, /会话显示名/);
  assert.match(unsetHTML, /class="ext-avatar"><span>头像<\/span>/);
  assert.match(unsetHTML, /data-ext-avatar-pick>上传<\/button>/);
  assert.doesNotMatch(unsetHTML, /data-ext-avatar-clear/);

  const setHTML = ext.extPage({ ...base, avatar_url: "/api/ext/wechat/avatar?v=abc123" }, { machines: [] }, null, { convs: [] });
  assert.match(setHTML, /<img class="inbox-pic" src="\/api\/ext\/wechat\/avatar\?v=abc123"/);
  assert.match(setHTML, /data-ext-avatar-pick>更换<\/button>/);
  assert.match(setHTML, /data-ext-avatar-clear>恢复默认<\/button>/);

  const larkHTML = ext.extPage({
    manifest: { id: "larkx", name: "飞书", version: "1.0.0", runtime: { command: "bin/larkx" }, configuration: { type: "object", properties: { region: { type: "string", title: "站点" } } } },
    setting: { id: "larkx", enabled: true, machine: "" },
  }, { machines: [] }, null, { convs: [] });
  assert.doesNotMatch(larkHTML, /ext-avatar/);
});

test("hooksList and marketsHTML render loading skeletons and retry errors instead of blank or false empty states", () => {
  const hooksLoading = ext.hooksList(undefined, undefined, undefined, { extLoading: true, marketsLoading: true });
  assert.match(hooksLoading, /skel-row/);
  assert.match(hooksLoading, /正在读取扩展/);
  assert.match(hooksLoading, /正在读取市场/);
  assert.doesNotMatch(hooksLoading, /0 个市场/);
  assert.doesNotMatch(hooksLoading, /没有可用的扩展/);

  const hooksErr = ext.hooksList(undefined, undefined, undefined, { extErr: "503", marketsErr: "timeout" });
  assert.match(hooksErr, /读取扩展列表失败：503/);
  assert.match(hooksErr, /data-auto-retry="ext"/);
  assert.match(hooksErr, /读取市场失败/);

  const marketsLoading = ext.marketsHTML(undefined, { loading: true });
  assert.match(marketsLoading, /扩展市场/);
  assert.match(marketsLoading, /skel-row/);
  assert.match(marketsLoading, /正在读取扩展市场/);
  assert.doesNotMatch(marketsLoading, /还没有市场/);

  const marketsErr = ext.marketsHTML(undefined, { error: "network down" });
  assert.match(marketsErr, /读取扩展市场失败：network down/);
  assert.match(marketsErr, /data-auto-retry="markets"/);

  // Installed extension in market renders its official icon when known.
  ext.learn({ extensions: [{ manifest: { id: "demo-ext", name: "Demo", icon_url: "/api/ext/demo-ext/icon" } }] });
  const marketsLoaded = ext.marketsHTML({
    markets: [{
      repo: "o/r",
      name: "Market",
      installed: { "demo-ext": "1.0.0" },
      index: [{ id: "demo-ext", name: "Demo", version: "1.1.0", description: "desc" }],
    }],
  });
  assert.match(marketsLoaded, /src="\/api\/ext\/demo-ext\/icon"/);
});

test("disabled marketplace can be enabled or removed but cannot install extensions", () => {
  const market = { repo: "o/r", index: [{ id: "notes", version: "1.1.0" }] };
  const active = ext.marketsHTML({ markets: [market] });
  assert.match(active, /data-market-disable="true">停用/);
  assert.match(active, /data-market-install="notes">安装/);
  const disabled = ext.marketsHTML({ markets: [{ ...market, disabled: true }] });
  assert.match(disabled, /已停用/);
  assert.match(disabled, /data-market-disable="false">启用/);
  assert.match(disabled, /data-market-install="notes" disabled/);
  assert.match(disabled, /data-market-remove>移除/);
});

test("inbox search filters and highlights matches without dropping bot-chat DM exclusion", () => {
  const r = {
    trigger: "/ai",
    convs: [
      { id: "larkx:g1", ext: "larkx", chat: "g1", label: "飞书", name: "发布值班群", kind: "group", unread: 5, at_me: true, preview: "陈敏: 切 10% 流量", last_at: "2026-11-27T16:40:00+08:00" },
      { id: "larkx:g2", ext: "larkx", chat: "g2", label: "飞书", name: "数据库值班群", kind: "group", unread: 2, preview: "告警已恢复", last_at: "2026-11-27T16:30:00+08:00" },
      { id: "larkx:d1", ext: "larkx", chat: "d1", label: "飞书", name: "李四", kind: "dm", unread: 1, preview: "明天评审", last_at: "2026-11-27T16:20:00+08:00" },
      { id: "larkx:b1", ext: "larkx", chat: "b1", label: "飞书", name: "会议纪要助手", kind: "dm", tags: ["bot"], unread: 2, preview: "纪要已生成", last_at: "2026-11-27T16:10:00+08:00" },
    ],
  };
  assert.equal(ext.inboxShown(r, "larkx", "dm").length, 1);
  assert.equal(ext.inboxShown(r, "larkx", "", "值班").length, 2);
  const rows = ext.inboxListRowsHTML(r, "larkx:g1", "larkx", "", "值班");
  assert.match(rows, /<mark class="inbox-hl">值班<\/mark>/);
  const empty = ext.inboxListRowsHTML(r, "", "larkx", "", "不存在的词");
  assert.match(empty, /data-inbox-search-clear/);
  const helpHTML = ext.inboxHTML(r, "", null, "larkx", "", { helpOpen: true });
  assert.match(helpHTML, /交给专属 agent 时，\/ai 后可加 alias 指定 agent，如 \/ai agyn …；不写用默认/);
});

test("inbox document rows show type icons for Feishu and the line icon for other channels", () => {
  const doc = { kind: "doc", name: "示例", doc_type: "base" };
  const rows = (channel, fields = {}) => ext.inboxListRowsHTML({
    convs: [{ ...doc, id: channel + ":example", ext: channel, label: channel, ...fields }],
  }, "", channel, "", "");
  assert.match(rows("larkx"), /class="inbox-ava"[^>]*><svg class="lark-doc-icon" data-doc-icon="bitable"/);
  assert.match(rows("larkx", { doc_type: undefined }), /class="inbox-ava"[^>]*><svg class="lark-doc-icon" data-doc-icon="docx"/);
  const other = rows("wechat");
  assert.ok(other.includes(ctx.window.collieIcons.svg("file-text")));
  assert.doesNotMatch(other, /lark-doc-icon/);
});

test("inbox pinned shows both read and unread chats in the active channel", () => {
  const data = { convs: [
    { id: "larkx:1", ext: "larkx", kind: "group", pinned: true, unread: 2 },
    { id: "larkx:2", ext: "larkx", kind: "dm", pinned: true, unread: 0, muted: true },
    { id: "larkx:3", ext: "larkx", kind: "dm", pinned: true, hidden: true, unread: 1 },
    { id: "larkx:4", ext: "larkx", kind: "dm", unread: 1 },
    { id: "wechat:1", ext: "wechat", kind: "dm", pinned: true },
  ] };
  assert.deepEqual(Array.from(ext.inboxShown(data, "larkx", "pinned"), (c) => c.id), ["larkx:1", "larkx:2"]);
  const html = ext.inboxHTML(data, "", null, "larkx", "pinned");
  assert.match(html, /data-inbox-sub="pinned" aria-current="true".*inbox-nav-n">2</);
  const filters = [...html.matchAll(/data-inbox-sub="([^"]*)"/g)].map((m) => m[1]);
  assert.deepEqual(filters, ["", "pinned", "unread", "dm", "at", "group", "doc"]);
});

test("bulk read sits next to search and is enabled only for unread search results", () => {
  const data = { convs: [
    { id: "1", ext: "larkx", name: "已读会话", kind: "dm" },
    { id: "2", ext: "larkx", name: "未读群", kind: "group", unread: 1 },
  ] };
  const html = (query) => ext.inboxHTML(data, "", null, "larkx", "", { query });
  assert.match(html(""), /class="inbox-search-actions"><div class="inbox-search">[\s\S]*?<\/div><button[^>]+data-inbox-read-all[^>]*><svg[^>]*[\s\S]*?<span>全部已读<\/span><\/button><\/div>/);
  assert.match(html(""), /data-inbox-filters="larkx"[\s\S]*data-inbox-filter-arrow="-1"[\s\S]*data-inbox-filter-arrow="1"/);
  assert.doesNotMatch(html("未读群"), /data-inbox-read-all[^>]* disabled/);
  assert.match(html("已读会话"), /data-inbox-read-all[^>]* disabled/);
});

test("pinning old messages keeps the order in All, Unread, and Pinned", () => {
  const convs = [
    { id: "new", ext: "larkx", unread: 1, last_at: "2026-11-28T10:00:00Z" },
    { id: "recent", ext: "larkx", pinned: true, last_at: "2026-11-28T09:00:00Z" },
    { id: "old", ext: "larkx", pinned: true, unread: 1, last_at: "2026-11-20T10:00:00Z" },
  ];
  const list = (sub) => Array.from(ext.inboxShown({ convs }, "larkx", sub), (c) => c.id);
  assert.deepEqual(list(""), ["new", "recent", "old"]);
  assert.deepEqual(list("unread"), ["new", "old"]);
  assert.deepEqual(list("pinned"), ["recent", "old"]);
});

test("unread badge excludes muted chats while the unread filter still lists them", () => {
  const data = { convs: [
    { id: "larkx:1", ext: "larkx", kind: "dm", unread: 3 },
    { id: "larkx:2", ext: "larkx", kind: "group", unread: 7, muted: true },
    { id: "larkx:3", ext: "larkx", kind: "dm", unread: 0 },
  ] };
  // The channel badge counts active (non-muted) unread conversations — the same口径 as the
  // workbench shell badge and the Android home inbox cell (InboxCounts.unreadConversations).
  const html = ext.inboxHTML(data, "", null, "larkx", "unread");
  assert.match(html, /data-inbox-channel="larkx"[\s\S]*?inbox-ch-n[^"]*">1</);
  // The 未读 filter is a complete unread view: the muted conversation stays listed and its
  // chip count includes it (shared predicate with the workbench filters, locked in
  // workbench-messages.test.mjs).
  assert.deepEqual(Array.from(ext.inboxShown(data, "larkx", "unread"), (c) => c.id), ["larkx:1", "larkx:2"]);
  assert.match(html, /data-inbox-sub="unread"[^>]*>[\s\S]*?inbox-nav-n[^"]*">2</);
});

test("redrawing rows during search refreshes the pin and unread counts", () => {
  const app = readAppSource();
  const start = app.indexOf("  function drawInboxSearchRows(");
  const end = app.indexOf("  async function refreshInboxSearch(", start);
  const rows = {}, readAll = {}, count = {}, meta = {}, filters = { scrollLeft: 4 };
  const elements = {
    "#inbox-rows": rows, "#auto-body .inbox-search-cnt": count, "#auto-body .inbox-search-meta": meta,
    "#auto-body [data-inbox-read-all]": readAll, "#auto-body .inbox-chips": filters,
  };
  const draw = vm.runInNewContext(app.slice(start, end) + "\ndrawInboxSearchRows", {
    $: (p) => { assert.ok(p in elements, p); return elements[p]; },
    inboxFilters: {
      capture: () => ({ left: filters.scrollLeft, channel: "larkx" }),
      mount: (position) => assert.deepEqual(position, { left: 4, channel: "larkx" }),
    },
    workbenchInbox: () => false,
    inboxControls: () => ({ querySelector: (s) => elements[`#auto-body ${s}`] }),
    shownInboxConvs: (r) => ext.inboxShown(r, "larkx", "", "匹配"),
    collieExt: ext, selectedInboxChannel: () => "larkx", selectedInboxFilter: () => "", inboxCur: "", inboxQuery: "匹配", inboxSearchMatches: new Set(),
  });
  const chat = { id: "1", chat: "1", ext: "larkx", name: "匹配", unread: 1 };
  draw({ convs: [chat] }, true);
  assert.match(rows.innerHTML, /class="row inbox-row unread"/);
  assert.equal(readAll.disabled, false);
  draw({ convs: [{ ...chat, pinned: true, unread: 0 }] }, true);
  assert.match(rows.innerHTML, /aria-label="已置顶"/);
  assert.doesNotMatch(rows.innerHTML, /class="row inbox-row unread"/);
  assert.match(filters.outerHTML, /data-inbox-sub="pinned".*inbox-nav-n">1</);
  assert.match(filters.outerHTML, /data-inbox-sub="unread".*inbox-nav-n">0</);
  assert.equal(count.textContent, "1");
  assert.equal(readAll.disabled, true);
  draw({ convs: [chat] }, true);
  assert.match(filters.outerHTML, /data-inbox-sub="pinned".*inbox-nav-n">0</);
  assert.equal(readAll.disabled, false);
});

test("a direct chat with a bot is labelled bot, not 私聊, in the list and the open chat", () => {
  const bot = { id: "larkx:b1", ext: "larkx", chat: "b1", label: "飞书", name: "会议纪要助手", kind: "dm", tags: ["bot"], unread: 1, preview: "纪要已生成", last_at: "2026-11-27T16:10:00+08:00" };
  assert.match(ext.inboxListRowsHTML({ convs: [bot] }, "", "larkx", "", ""), /title="飞书 · bot"/);
  const html = ext.convHTML({ conv: bot, msgs: [], outbox: {} }, "/ai", {});
  assert.match(html, /飞书 · bot/);
  assert.doesNotMatch(html, /私聊/);
});

test("convHTML renders chronological order, unread anchor + jump controls, human vs AI replies, and honest WeChat bot labels", () => {
  const larkDetail = {
    conv: { id: "larkx:g1", ext: "larkx", chat: "g1", label: "飞书", name: "发布值班群", kind: "group", send_as: "self", on: false },
    msgs: [
      { id: "m1", at: "2026-11-27T15:00:00+08:00", sender_name: "赵六", text: "第一条旧消息" },
      { id: "m2", at: "2026-11-27T15:05:00+08:00", mine: true, human: true, ref: "o1", text: "我本人直接回复" },
      { id: "m3", at: "2026-11-27T15:06:00+08:00", mine: true, ref: "o2", text: "AI 确认回复" },
    ],
    outbox: {},
  };
  const html = ext.convHTML(larkDetail, "/ai", {
    unreadAnchor: "m2",
    unreadCount: 2,
    composerMode: "reply",
  });
  assert.ok(html.indexOf("第一条旧消息") < html.indexOf("我本人直接回复") && html.indexOf("我本人直接回复") < html.indexOf("AI 确认回复"), "chronological order");
  assert.match(html, /data-unread-anchor><span>未读范围参考/);
  assert.match(html, /data-conv-jump-unread[^>]*>.*2 条未读/);
  assert.match(html, /data-conv-jump-bottom/);
  assert.match(html, /我直接回复/);
  assert.match(html, /以你本人身份直接发送到飞书，不带 AI 尾标/);
  assert.doesNotMatch(html, /class="form conv-settings"/);

  // Direct human reply (human: true) has "你" and NOT "AI 代答"; AI reply (m3) has "AI 代答".
  const m2Chunk = html.slice(html.indexOf('data-msg-id="m2"'), html.indexOf('data-msg-id="m3"'));
  assert.match(m2Chunk, /<b>你<\/b>/);
  assert.doesNotMatch(m2Chunk, /AI 代答/);
  const m3Chunk = html.slice(html.indexOf('data-msg-id="m3"'));
  assert.match(m3Chunk, /AI 代答/);

  // AI draft confirmation card shows refine buttons, footer checkbox, and shared + attach button on Feishu.
  const aiHtml = ext.convHTML(larkDetail, "/ai", {
    composerMode: "ai",
    draft: { text: "收到，我会跟进。", footer: true, via: "Collie" },
  });
  assert.match(aiHtml, /data-conv-draft-refine="shorter"/);
  assert.match(aiHtml, /data-conv-draft-refine="formal"/);
  assert.match(aiHtml, /data-conv-draft-footer/);
  assert.match(aiHtml, /确认发送到飞书/);
  assert.match(aiHtml, /class="cbox conv-cbox"/);
  assert.match(aiHtml, /class="icon-btn attach"/);
  assert.match(aiHtml, /data-conv-mode="ai"/);

  const waitingHTML = ext.convHTML(larkDetail, "/ai", {
    composerMode: "ai",
    draft: { loading: true, text: "" },
  });
  const refiningHTML = ext.convHTML(larkDetail, "/ai", {
    composerMode: "ai",
    draft: { loading: true, text: "保留旧稿。", footer: true },
  });
  for (const loadingHTML of [waitingHTML, refiningHTML]) {
    assert.match(loadingHTML, /data-draft-stage role="status"/);
    assert.match(loadingHTML, /data-draft-elapsed/);
  }
  assert.doesNotMatch(waitingHTML, /data-conv-draft-text/);
  assert.match(refiningHTML, /data-conv-draft-text[^>]*>保留旧稿。<\/textarea>/);
  assert.doesNotMatch(aiHtml, /data-draft-elapsed/);

  // Shared + attach button also present in reply, ai prompt, and collie modes.
  assert.match(html, /class="cbox conv-cbox"/);
  assert.match(html, /class="icon-btn attach"/);
  const collieHtml = ext.convHTML(larkDetail, "/ai", { composerMode: "collie" });
  assert.match(collieHtml, /class="cbox conv-cbox"/);
  assert.match(collieHtml, /class="icon-btn attach"/);

  // WeChat bot chat omits AI 帮回 tab completely (only 2 tabs), honestly labels bot identity, and includes + attach button.
  const wxDetail = {
    conv: { id: "wechat:u1", ext: "wechat", chat: "u1", label: "微信", name: "微信ClawBot", kind: "dm", owner: true, send_as: "bot", send_media: "all", no_footer: true, on: true },
    msgs: [],
    outbox: {},
  };
  const wxHtml = ext.convHTML(wxDetail, "/ai", { composerMode: "reply" });
  assert.match(wxHtml, /class="conv-modes two"/);
  assert.doesNotMatch(wxHtml, /data-conv-mode="ai"/);
  assert.doesNotMatch(wxHtml, /AI 帮回/);
  assert.match(wxHtml, /机器人发送/);
  assert.match(wxHtml, /仅支持以机器人「微信ClawBot」身份发到你的微信（不能以你本人身份发送，支持文字\/图片\/文件）/);
  assert.match(wxHtml, /以机器人发送/);
  assert.match(wxHtml, /class="cbox conv-cbox" data-send-media="all"/);
  assert.match(wxHtml, /class="icon-btn attach"/);
  // Even if composerMode="ai" is requested on WeChat, it falls back to reply mode.
  const wxFallback = ext.convHTML(wxDetail, "/ai", { composerMode: "ai" });
  assert.match(wxFallback, /data-mode="reply"/);
  assert.doesNotMatch(wxFallback, /AI 帮回/);
});

test("a conversation render shares one emoji catalog between topic cards and message rows", () => {
  const conv = { id: "larkx:g1", ext: "larkx", chat: "g1", kind: "group" };
  const message = { id: "m1", at: "2026-11-27T15:00:00+08:00", text: "消息", reactions: [{ key: "HEART", count: 1 }] };
  const topicRoot = { ...message, id: "root", thread_id: "thread" };
  let reads = 0, label = "旧爱心";
  const lark = {
    topic_mode: true,
    get emoji() {
      reads++;
      return [{ key: "HEART", label }];
    },
  };
  const detail = { conv, lark, msgs: [topicRoot, message] };
  let html = ext.convHTML(detail, "/ai");
  assert.equal(reads, 1);
  assert.equal([...html.matchAll(/aria-label="回应旧爱心，1 人"/g)].length, 2);

  label = "新爱心";
  html = ext.convHTML(detail, "/ai", { topicRoot, topicMsgs: [topicRoot, { ...message, root_id: topicRoot.id }] });
  assert.equal(reads, 2);
  assert.equal([...html.matchAll(/aria-label="回应新爱心，1 人"/g)].length, 2);
  assert.doesNotMatch(html, /旧爱心/);

  html = ext.convHTML({ ...detail, msgs: [{ ...message, reactions: [] }] }, "/ai");
  assert.equal(reads, 3, "the composer reads the catalog even without reactions");
  const composer = ext.convHTML({ ...detail, lark: { emoji: [{ key: "HEART", label: "爱心" }] } }, "/ai");
  assert.match(composer, /class="icon-btn attach"[^]*?<\/button>\s*<button[^>]+data-inline-emoji/);
  assert.doesNotMatch(ext.convHTML({ conv: { ...conv, ext: "wechat" }, msgs: [] }, "/ai"), /data-inline-emoji/);
});

function inboxBubbleText(source, messages) {
  const html = ext.convHTML({
    conv: { id: source + ":g1", ext: source, chat: "g1", label: source, name: "测试群", kind: "group" },
    msgs: messages.map((text, index) => ({ id: "m" + index, at: "2026-11-27T15:00:00+08:00", text })),
  }, "/ai", {});
  return [...html.matchAll(/<div class="msg conv-bubble "[^>]*>([^<]*)<\/div>/g)].map((match) => match[1]);
}

test("Feishu reactions render inside private, group, and topic reply bubbles", () => {
  const reactions = [{ key: "HEART", count: 1, names: ["同事"] }];
  const at = "2026-11-27T15:00:00+08:00";
  const root = { id: "root", thread_id: "t1", text: "话题首条", at, reactions };
  const reply = { id: "reply", root_id: "root", thread_id: "t1", text: "带表情的正文", at, reactions };
  for (const kind of ["dm", "group", "topic"]) {
    const conv = { id: "larkx:1", ext: "larkx", chat: "1", label: "飞书", name: "会话", kind: kind === "dm" ? "dm" : "group" };
    const html = ext.convHTML({ conv, msgs: [root, reply], lark: {} }, "/ai", kind === "topic" ? { topicRoot: root } : {});
    assert.match(html, /class="msg conv-bubble [^"]*"[^>]*>带表情的正文<div class="lark-inbox-reactions">\s*<button[^>]*data-lark-reaction="HEART"/);
    if (kind === "topic") {
      assert.match(html, /class="lark-topic-body[^"]*"[^>]*>.*话题首条.*class="lark-inbox-reactions".*<div class="lark-topic-acts"/s);
    } else {
      assert.match(html, /class="lark-inbox-reactions".*<\/div><\/div>\s*<button[^>]*data-lark-open-topic/s);
    }
  }
});

test("Feishu missing forward payload falls back to the original message text", () => {
  const conv = { id: "larkx:1", ext: "larkx", chat: "1", label: "飞书", name: "会话", kind: "dm" };
  const result = ext.convHTML({ conv, msgs: [{
    id: "legacy-forward", at: "2026-11-27T15:00:00+08:00", view: { kind: "forward" },
    text: "[合并转发] 滑雪群 共1条:\n  123: [富文本] 原始正文",
  }] }, "/ai", {});
  assert.match(result, /class="msg conv-bubble ">\[合并转发\] 滑雪群 共1条:\n原始正文<\/div>/);
});

test("Feishu forwarded cards and attachments with reactions keep the card and strip in the same bare bubble", () => {
  const conv = { id: "larkx:1", ext: "larkx", chat: "1", label: "飞书", name: "会话", kind: "dm" };
  const at = "2026-11-27T15:00:00+08:00";
  const reactions = [{ key: "HEART", count: 1, names: ["同事"] }];
  const msgs = [
    { id: "media", at, reactions, view: { kind: "media", text: "两张图片" } },
    { id: "forward", at, reactions, view: { kind: "forward", forward: {}, text: "转发卡" } },
  ];
  const html = ext.convHTML({ conv, msgs, lark: {} }, "/ai", {});
  assert.match(html, /conv-bubble bare im-rich"[^>]*>两张图片<div class="lark-inbox-reactions">/);
  assert.match(html, /conv-bubble bare im-rich"[^>]*>转发卡<div class="lark-inbox-reactions">/);
});

test("Feishu merged forwards hide rich-text prefixes and preserve titles and bodies", () => {
  const noTitle = "[合并转发] 滑雪群 共1条:\n  1000000000000000002: [富文本] \n正文第一行\n  正文第二行";
  const withTitle = "[合并转发] 滑雪群 共1条:\r\n  1000000000000000002: [富文本] 原帖标题\r\n富文本正文";
  assert.deepEqual(inboxBubbleText("larkx", [noTitle, withTitle]), [
    "[合并转发] 滑雪群 共1条:\n正文第一行\n  正文第二行",
    "[合并转发] 滑雪群 共1条:\r\n原帖标题\r\n富文本正文",
  ]);
});

test("ordinary Feishu messages keep leading digits, rich-text labels, and incomplete forward headers", () => {
  const messages = [
    "123 正常开头",
    "  123: [富文本] 普通消息正文",
    "[富文本] 普通消息正文",
    "[合并转发] 手写说明\n  123: [富文本] 普通消息正文",
  ];
  assert.deepEqual(inboxBubbleText("larkx", messages), messages);
});

test("WeChat messages keep the same text even when it looks like a Feishu merged forward", () => {
  const text = "[合并转发] 滑雪群 共1条:\n  123: [富文本] 标题\n原样正文";
  assert.deepEqual(inboxBubbleText("wechat", [text]), [text]);
});

test("empty rich-text entries in Feishu merged forwards retain their placeholders and following entries", () => {
  const single = "[合并转发] 滑雪群 共1条:\n  123: [富文本]";
  const entries = "[合并转发] 滑雪群 共3条:\n  123: [富文本] \n  456: [图片]\n  789: [富文本] 下一条标题\n下一条正文";
  assert.deepEqual(inboxBubbleText("larkx", [single, entries]), [
    single,
    "[合并转发] 滑雪群 共3条:\n  123: [富文本] \n  456: [图片]\n下一条标题\n下一条正文",
  ]);
});

test("Feishu rich-text quotations align with the conversation bubble body", () => {
  const css = readFileSync(new URL("../../web/inbox-message.css", import.meta.url), "utf8");
  assert.match(css, /\.conv-msg\s+\.im-post\s+blockquote\s*\{[^}]*\bmargin-inline:\s*0\s*;/);
});

test("inbox search keeps a tagged link in the query on the current hub", async () => {
  const app = readAppSource();
  const query = "搜索 #/p/test!other-hub";
  const requests = [];
  const context = vm.createContext({
    AbortController,
    inboxQuery: query,
    inboxSearchRequest: null,
    inboxSearchMatches: new Set(),
    inboxOpen: () => true,
    showGitHubInbox: () => false,
    noteBuild() {},
    fetch: async (url, opts) => {
      requests.push([url, opts]);
      return new Response(JSON.stringify({ matches: [] }));
    },
  });
  vm.runInContext(app.slice(app.indexOf("  let hubs ="), app.indexOf("  async function readProgressFrames")), context);
  vm.runInContext(app.slice(app.indexOf("  async function refreshInboxSearch("), app.indexOf("  function setInboxQuery(")), context);
  await vm.runInContext(`
    hubs = [{ key: "other-hub", url: "https://other.invalid", token: "test-token" }];
    refreshInboxSearch();
  `, context);
  assert.equal(requests.length, 1);
  const [url, opts] = requests[0];
  assert.equal(url, "/api/inbox/search?q=" + encodeURIComponent(query));
  assert.equal(opts.credentials, "same-origin");
  assert.equal(opts.headers.Authorization, undefined);
  assert.equal(vm.runInContext('routeReq("/api/panes/test%21other-hub").url', context), "https://other.invalid/api/panes/test");
});

test("an outstanding conversation search cannot update the GitHub inbox", async () => {
  const app = readAppSource();
  const start = app.indexOf("  async function refreshInboxSearch(");
  const end = app.indexOf("  function setInboxQuery(", start);
  let github = false;
  let reply;
  const request = new Promise((resolve) => { reply = resolve; });
  const context = vm.createContext({
    AbortController, inboxQuery: "测试", inboxSearchRequest: null, inboxSearchMatches: new Set(),
    inboxOpen: () => true, showGitHubInbox: () => github,
    api: () => request,
    drawInboxSearchRows: () => assert.fail("GitHub has no conversation search result row"),
    toast: () => assert.fail("GitHub must not show errors from another channel's search"),
  });
  const done = vm.runInContext(app.slice(start, end) + "\nrefreshInboxSearch();", context);
  github = true;
  reply({ matches: ["larkx:c1"] });
  await done;
  assert.equal(context.inboxSearchMatches.size, 0);
  assert.equal(context.inboxSearchRequest, null);
});

test("lark-bot shows the selected login method", () => {
  const view = {
    manifest: { id: "lark-bot", label: "飞书机器人", runtime: { command: "fixture" },
      contributes: { connector: { login: "qr" } } },
    setting: { enabled: true, config: {} },
    proc: { state: "running" }, status: { state: "not_signed_in" },
  };
  const tests = [
    [{}, "登录飞书机器人", "二维码"],
    [{ login_method: "manual" }, "填写密钥", "密钥输入框"],
    [{ app_id: "cli_fixture" }, "填写密钥", "密钥输入框"],
  ];
  for (const [config, button, content] of tests) {
    view.setting.config = config;
    const render = (login) => ext.extPage(view, { machines: [] }, login, { convs: [] });
    assert.ok(render(null).includes(`data-ext-login>${button}</button>`));
    assert.ok(render({ id: "lark-bot", waiting: true }).includes(`会自动出现${content}`));
  }
});

test("Feishu bot profile shows an upload only for an eligible signed-in app", () => {
  const view = {
    manifest: { id: "lark-bot", name: "飞书机器人", runtime: { command: "fixture" },
      contributes: { connector: { capabilities: ["bot_profile"] } } },
    setting: { enabled: true, config: {} },
    proc: { state: "running" }, status: { state: "ok", detail: { profile_editable: true } },
  };
  const render = () => ext.extPage(view, { machines: [] }, null, { convs: [] });
  assert.match(render(), /<form class="form" data-bot-profile>/);
  assert.match(render(), /type="file" accept="image\/png,image\/jpeg"/);
  assert.match(render(), /提交发布/);
  view.status.detail.profile_editable = false;
  assert.doesNotMatch(render(), /data-bot-profile/);
  assert.match(render(), /可在创建时预填/);
  view.status.state = "not_signed_in";
  assert.doesNotMatch(render(), /机器人资料/);
});

test("an opening inbox conversation shows a read-only local preview", () => {
  const conv = { name: "<Group>", ext: "larkx", chat: "test", preview: "known summary" };
  const arrival = ext.detailHTML("larkx:test", null, "/ai", { preview: { conv } });
  assert.match(arrival, /&lt;Group&gt;/);
  assert.match(arrival, /known summary/);
  assert.match(arrival, /data-conv-close/);
  assert.match(arrival, /正在读取会话/);
  const retained = ext.detailHTML("larkx:test", null, "/ai", { preview: { conv, msgs: [{ text: "<locally retained>" }] } });
  assert.match(retained, /&lt;locally retained&gt;/);
  assert.match(retained, /正在同步完整历史/);
  assert.doesNotMatch(retained, /data-conv-input|data-unread-anchor|data-msg-id|data-im-act/);
});

test("Feishu signup avatar keeps link settings under the optional upload", () => {
  const view = {
    manifest: { id: "lark-bot", name: "飞书机器人", runtime: { command: "fixture" },
      contributes: { connector: { capabilities: ["signup_avatar"], login: "qr" } },
      configuration: { properties: { signup_avatar: { type: "string" } } } },
    setting: { enabled: true, config: { signup_avatar: "https://example.com/avatar.png" } },
    proc: { state: "running" }, status: { state: "not_signed_in" },
  };
  const render = (login = null, state = {}) => ext.extPage(view, { machines: [] }, login, { convs: [] }, state);
  assert.match(render(), /data-signup-avatar-pick\s*>上传/);
  assert.match(render(), /<details class="signup-avatar-advanced">.*高级选项/s);
  assert.match(render(), /data-ext-config="signup_avatar" value="https:\/\/example.com\/avatar.png"/);
  const preview = render({ id: "lark-bot", waiting: true }, { signupAvatarPreview: "blob:test/avatar" });
  assert.match(preview, /src="blob:test\/avatar"/);
  assert.match(preview, /data-signup-avatar-pick disabled>更换/);
});

test("Feishu replies show one escaped quotation and jump only to a loaded native message", () => {
  const conv = { id: "larkx:31", ext: "larkx", chat: "31", kind: "dm" };
  const at = "2026-11-27T15:00:00+08:00";
  const parent = { id: "out:local", source_id: "80", at, text: "原文" };
  const reply = { id: "81", at, text: "回复正文", reply_quote: { message_id: "80", sender_name: "甲<&", summary: '"原文"' } };
  const detail = { conv, msgs: [parent, reply], lark: {} };
  assert.match(ext.convHTML(detail, "/ai"), /data-conv-jump-quote="out:local"[^>]*>回复 甲&lt;&amp;：&quot;原文&quot;<\/button>回复正文/);
  assert.match(ext.convHTML({ ...detail, msgs: [reply] }, "/ai"), /<div class="lark-message-quote"[^>]*>回复 甲&lt;&amp;：&quot;原文&quot;<\/div>回复正文/);
  assert.doesNotMatch(ext.convHTML({ ...detail, msgs: [reply] }, "/ai"), /data-conv-jump-quote/);
  assert.doesNotMatch(ext.convHTML({ ...detail, conv: { ...conv, ext: "wechat" } }, "/ai"), /lark-message-quote/);
});

test("Feishu receipts render only confirmed outgoing human DM messages", () => {
  const conv = { id: "larkx:31", ext: "larkx", chat: "31", kind: "dm" };
  const at = "2026-11-27T15:00:00+08:00";
  const msgs = [
    { id: "81", at, text: "读过的", mine: true, peer_read: true },
    { id: "82", at, text: "尚未读", mine: true, peer_read: false },
    { id: "83", at, text: "无状态", mine: true, peer_read: null },
    { id: "84", at, text: "对方发出", peer_read: false },
    { id: "85", at, text: "撤回了", mine: true, peer_read: true, view: { kind: "recalled" } },
    { id: "out:pending", at, text: "尚未确认发送", mine: true, peer_read: false },
  ];
  const detail = { conv, msgs, lark: {} };
  const html = ext.convHTML(detail, "/ai");
  assert.match(html, /读过的<span class="lark-message-receipt read" role="img" aria-label="已读" title="已读">/);
  assert.match(html, /尚未读<span class="lark-message-receipt" role="img" aria-label="未读" title="未读">/);
  assert.equal([...html.matchAll(/class="lark-message-receipt/g)].length, 2);
  for (const fields of [{ ext: "wechat" }, { kind: "group" }, { kind: "self" }, { tags: ["bot"] }]) {
    assert.doesNotMatch(ext.convHTML({ ...detail, conv: { ...conv, ...fields } }, "/ai"), /lark-message-receipt/);
  }
});


test("group read progress is interactive only on available outgoing human messages", () => {
  const conv = { kind: "group" };
  const row = { id: "82", mine: true, group_read: { read: 6, unread: 9 } };
  const render = (m) => ctx.collieInboxLark.messageReceipt(conv, m);
  assert.match(render(row), /data-lark-readers style="--receipt-progress:0.4turn"/);
  assert.match(render(row), /aria-label="已读 6 · 未读 9"/);
  assert.match(render({ ...row, group_read: { read: 15, unread: 0 } }), /<svg/);
  for (const fields of [{ mine: false }, { ref: "ai" }, { group_read: null }, { view: { kind: "recalled" } }]) {
    assert.equal(render({ ...row, ...fields }), "");
  }
});

test("the newest failure stays in the header only until a newer successful send", () => {
  const conv = { id: "larkx:dm", ext: "larkx", kind: "dm" };
  const failed = { ref: "failed", state: "failed", at: "2026-12-03T10:00:00Z", done_at: "2026-12-03T10:02:00Z", reason: "未登录" };
  const older = { ref: "older", state: "expired", at: "2026-12-03T10:01:00Z" };
  const sent = { ref: "sent", state: "sent", at: "2026-12-03T10:01:00Z" };
  const pending = { ref: "pending", state: "pending", at: "2026-12-03T10:04:00Z" };
  const msgs = [{ id: "msg", ref: failed.ref, mine: true, human: true, text: "测试", at: failed.at }];
  const render = () => ext.convHTML({ conv, msgs, outbox: { failed, sent, older, pending } }, "/ai");
  assert.match(render(), /class="conv-banner warn">.*未登录/);
  sent.done_at = failed.done_at;
  assert.match(render(), /class="conv-banner warn">.*未登录/);
  sent.done_at = "2026-12-03T10:03:00Z";
  assert.doesNotMatch(render(), /class="conv-banner warn"/);
  assert.match(render(), /class="ext-out bad">没发出：未登录/);
});

test("closing the failure banner persists that ref and a new failure still appears", async () => {
  const conv = { id: "larkx:dm", ext: "larkx", kind: "dm" };
  const first = { ref: "first", state: "failed", at: "2026-12-03T10:00:00Z" };
  const second = { ref: "second", state: "uncertain", at: "2026-12-03T10:01:00Z" };
  const outbox = { first };
  const saved = new Map();
  let click, html;
  const shared = {
    inboxCur: conv.id,
    autoData: {},
    store: { get: (key) => saved.get(key), set: (key, value) => saved.set(key, value) },
    $: () => ({ addEventListener: (_, handler) => { click = handler; } }),
    handleInboxToolbar: () => false,
    inboxLark: { opts: () => ({}), click: () => false },
    workbenchInbox: () => false,
    sendShortcut: () => "",
  };
  const runModule = (file) => vm.runInNewContext(readFileSync(new URL("../../web/" + file, import.meta.url), "utf8"), {
    collieApp: { register: (module) => module(shared) },
  });
  const opts = runModule("app-inbox-message-position.js").next().value;
  const render = () => ext.convHTML({ conv, outbox }, "/ai", opts.inboxDetailOpts());
  shared.drawAuto = () => { html = render(); };
  const actions = runModule("app-automation-actions.js");
  actions.next();
  actions.next();

  const [, ref] = render().match(/data-conv-out-alert-close="([^"]+)" aria-label="关闭发件提示"/);
  assert.equal(ref, first.ref);
  const button = { dataset: { convOutAlertClose: ref }, hasAttribute: () => false };
  await click({ target: { closest: (selector) => selector === "button" ? button : null } });
  assert.doesNotMatch(html, /class="conv-banner warn"/);
  assert.doesNotMatch(render(), /class="conv-banner warn"/);
  outbox.second = second;
  assert.match(render(), /data-conv-out-alert-close="second"/);
});

test("topic detail title and the Feishu AI reply editor share the emoji catalog", () => {
  const conv = { id: "larkx:g1", ext: "larkx", chat: "g1", kind: "group" };
  const topicRoot = { id: "root", text: "发布 [皱眉]", at: "2026-11-27T15:00:00+08:00", thread_id: "thread" };
  const lark = { topic_mode: true, emoji: [{ key: "FROWN", label: "皱眉", url: "/api/inbox/avatar?id=frown" }] };
  const opts = { topicRoot, topicMsgs: [topicRoot], composerMode: "ai", draft: { text: "回复草稿" } };
  const html = ext.convHTML({ conv, lark, msgs: [topicRoot] }, "/ai", opts);
  assert.match(html, /class="conv-title-name"[^>]*>发布 <img[^>]+alt="\[皱眉\]"/);
  assert.match(html, /data-conv-draft-text[^]*?class="icon-btn attach"[^]*?<\/button>\s*<button[^>]+data-inline-emoji/);
});

test("conversation banner distinguishes connecting from history failure", () => {
  const conv = { id: "larkx:dm", ext: "larkx", kind: "dm" };
  const connecting = ext.convHTML({ conv, msgs: [], history_unavailable: true, history_connecting: true }, "/ai");
  assert.match(connecting, /<div class="conv-banner info" role="status">正在连接飞书<\/div>/);
  assert.doesNotMatch(connecting, /暂时无法从飞书读取最近消息/);
  assert.doesNotMatch(connecting, /class="conv-banner warn"/);

  const failed = ext.convHTML({ conv, msgs: [], history_unavailable: true }, "/ai");
  assert.match(failed, /<div class="conv-banner warn">暂时无法从飞书读取最近消息<\/div>/);
  assert.doesNotMatch(failed, /正在连接飞书/);

  const ok = ext.convHTML({ conv, msgs: [], history_unavailable: false }, "/ai");
  assert.doesNotMatch(ok, /正在连接飞书|暂时无法从飞书读取最近消息/);
});
