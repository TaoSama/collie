import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";

const webDir = path.resolve(import.meta.dirname, "../../web");

function loadDeliveryReceipts() {
  const ctx = {
    window: {},
    globalThis: {},
    collieIcons: { svg: (name) => `<svg data-icon="${name}"></svg>` },
  };
  ctx.globalThis = ctx;
  ctx.window = ctx;
  vm.runInNewContext(fs.readFileSync(path.join(webDir, "delivery-receipts.js"), "utf8"), ctx);
  return ctx.collieDeliveryReceipts;
}

function makeDialog() {
  const h3 = { innerHTML: "" };
  const body = { innerHTML: "" };
  const foot = { innerHTML: "" };
  return {
    open: false,
    dataset: {},
    showModal() { this.open = true; },
    close() { this.open = false; },
    querySelector(sel) {
      if (sel === "h3") return h3;
      if (sel === ".sheet-body") return body;
      if (sel === ".sheet-foot") return foot;
      return null;
    },
    h3, body, foot,
  };
}

const esc = (s) => String(s ?? "")
  .replace(/&/g, "&amp;")
  .replace(/</g, "&lt;")
  .replace(/>/g, "&gt;")
  .replace(/"/g, "&quot;");

test("stale summary receipt falls back to remaining actionable failed_item and binds trigger_id", () => {
  const receipts = loadDeliveryReceipts();
  const entry = {
    id: "e10",
    role: "event",
    tone: "error",
    at: "2026-12-08T10:00:00Z",
    trigger_id: "t3",
    text: "没能把消息送进 worker-1 的终端（共 2 条）",
    receipt: {
      trigger_id: "t3",
      entry_id: "e3",
      state: "in_session",
      target: "worker-1",
      machine_name: "hub",
      pane_id: "wA:p1",
      retry: false,
      confirmed: "2026-12-08T10:01:00Z",
    },
    failed_items: [
      {
        entry_id: "e1",
        trigger_id: "t1",
        preview: "较早失败消息",
        reason: "终端里没看到这条消息",
        receipt: {
          trigger_id: "t1",
          entry_id: "e1",
          state: "unknown",
          target: "worker-1",
          machine_name: "hub",
          pane_id: "wA:p1",
          reason: "终端里没看到这条消息",
          retry: true,
          started: "2026-12-08T10:00:00Z",
          finished: "2026-12-08T10:00:15Z",
        },
      },
      {
        entry_id: "e3",
        trigger_id: "t3",
        preview: "最新消息",
        receipt: {
          trigger_id: "t3",
          entry_id: "e3",
          state: "in_session",
          target: "worker-1",
          machine_name: "hub",
          pane_id: "wA:p1",
          retry: false,
        },
      },
    ],
  };

  const lineHtml = receipts.line(entry, esc, () => "10:00", "#/p/wA%3Ap1", false);
  assert.match(lineHtml, /不确定送进去没有/, "summary line must not show 已送进会话 when t1 is still unknown");
  assert.match(lineHtml, /data-receipt-action="detail"/);

  const dialog = makeDialog();
  receipts.detail(dialog, entry, esc, () => "10:00:15", "#/p/wA%3Ap1", false);
  assert.match(dialog.foot.innerHTML, /data-receipt-action="resend"/);
  assert.match(dialog.foot.innerHTML, /data-receipt-id="e10"/);
  assert.match(dialog.foot.innerHTML, /data-receipt-trigger="t1"/);
});

test("multi-item failure summary detail renders per-item resend buttons bound to explicit trigger_id", () => {
  const receipts = loadDeliveryReceipts();
  const entry = {
    id: "e10",
    role: "event",
    tone: "error",
    at: "2026-12-08T10:00:00Z",
    trigger_id: "t3",
    text: "没能把消息送进 worker-1 的终端（共 2 条）",
    receipt: {
      trigger_id: "t3",
      entry_id: "e3",
      state: "unknown",
      target: "worker-1",
      machine_name: "hub",
      pane_id: "wA:p1",
      reason: "终端里没看到这条消息",
      retry: true,
      started: "2026-12-08T10:00:10Z",
      finished: "2026-12-08T10:00:25Z",
    },
    failed_items: [
      {
        entry_id: "e1",
        trigger_id: "t1",
        preview: "较早失败消息",
        receipt: { trigger_id: "t1", state: "unknown", retry: true },
      },
      {
        entry_id: "e3",
        trigger_id: "t3",
        preview: "最新失败消息",
        receipt: { trigger_id: "t3", state: "unknown", retry: true },
      },
    ],
  };

  const dialog = makeDialog();
  receipts.detail(dialog, entry, esc, () => "10:00:25", "#/p/wA%3Ap1", false);
  assert.match(dialog.body.innerHTML, /class="receipt-failed-items"/);
  assert.match(dialog.body.innerHTML, /data-receipt-action="resend" data-receipt-id="e10" data-receipt-trigger="t1"/);
  assert.match(dialog.body.innerHTML, /data-receipt-action="resend" data-receipt-id="e10" data-receipt-trigger="t3"/);
  assert.match(dialog.foot.innerHTML, /data-receipt-trigger="t3"/);
});

test("app-main-chat-receipts forwards data-receipt-trigger as trigger_id in POST /api/super/receipts", async () => {
  const makeEl = () => {
    const handlers = new Map();
    return {
      open: true,
      dataset: {},
      close() { this.open = false; },
      addEventListener(type, fn) { handlers.set(type, [...(handlers.get(type) || []), fn]); },
      handlers,
    };
  };
  const threadEl = makeEl();
  const bannerEl = makeEl();
  const dialogEl = makeEl();
  const draftBtn = { addEventListener() {} };
  const apiCalls = [];
  const summaryEntry = {
    id: "e10",
    trigger_id: "t3",
    receipt: { state: "unknown", retry: true, trigger_id: "t3" },
    failed_items: [
      { entry_id: "e1", trigger_id: "t1", receipt: { state: "unknown", retry: true, trigger_id: "t1" } },
      { entry_id: "e3", trigger_id: "t3", receipt: { state: "unknown", retry: true, trigger_id: "t3" } },
    ],
  };

  let registered = null;
  const ctx = {
    window: {},
    globalThis: {},
    document: { addEventListener() {} },
    location: { hash: "" },
    collieDeliveryReceipts: loadDeliveryReceipts(),
    collieApp: { register(gen) { registered = gen; } },
  };
  ctx.globalThis = ctx;
  ctx.window = ctx;
  vm.runInNewContext(fs.readFileSync(path.join(webDir, "app-main-chat-receipts.js"), "utf8"), ctx);

  const shared = {
    $(sel) {
      if (sel === "#super-thread") return threadEl;
      if (sel === "#receipt-banner") return bannerEl;
      if (sel === "#receipt-dialog") return dialogEl;
      return draftBtn;
    },
    sup: { quiet_chat: false, offline_receipts: [] },
    ROUTER: "collie",
    chatEntries: () => [summaryEntry],
    esc,
    hhmm: () => "10:00",
    paneOf: () => "wA:p1",
    find: () => ({ pane_id: "wA:p1" }),
    routerHist: () => null,
    workerHist: () => null,
    api: async (url, opts) => {
      apiCalls.push({ url, body: opts.body });
      return { receipts: [{ entry_id: "e1", trigger_id: "t9", state: "sending" }] };
    },
    updateHistoricalEntries() {},
    receiptAttemptIsNewer: () => true,
    renderSuper() {},
    toast(msg) { throw new Error("unexpected toast: " + msg); },
  };
  const iter = registered(shared);
  iter.next();
  iter.next();

  const btn = {
    disabled: false,
    dataset: { receiptAction: "resend", receiptId: "e10", receiptTrigger: "t1" },
    closest(sel) { return sel === "[data-receipt-action]" ? btn : null; },
  };
  const clickHandlers = dialogEl.handlers.get("click") || [];
  // Dispatch to dialog's click listener for onReceiptAction.
  for (const fn of clickHandlers) {
    await fn({ target: btn });
  }

  assert.equal(apiCalls.length, 1);
  assert.equal(apiCalls[0].url, "/api/super/receipts");
  assert.deepEqual(JSON.parse(JSON.stringify(apiCalls[0].body)), { action: "resend", ids: ["e10"], trigger_id: "t1" });
});
