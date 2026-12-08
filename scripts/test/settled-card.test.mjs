import { readAppSource } from "./app-source.cjs";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";

const app = readAppSource();
const historySlice = app.slice(app.indexOf("  function answersPending("), app.indexOf("  function clientPinSummary("));
const renderSlice = app.slice(app.indexOf("  function replyOptsIn("), app.indexOf("  function renderSuper(opts)"));
const composerStart = app.indexOf("  async function submitSuperSay(");
const composerEnd = app.indexOf('  $("#super-thread").addEventListener("click", onReplyOpt)');
const composerSlice = app.slice(composerStart, composerEnd);

const i18nCoreSrc = readFileSync(new URL("../../web/i18n.js", import.meta.url), "utf8");
const i18nChatSrc = readFileSync(new URL("../../web/i18n-chat.js", import.meta.url), "utf8");

function createI18n(lang = "zh") {
  const ctx = {
    window: null,
    globalThis: null,
    document: { documentElement: { lang: lang === "en" ? "en" : "zh-CN", dataset: {} }, querySelectorAll: () => [] },
    navigator: { language: lang === "en" ? "en-US" : "zh-CN", languages: [lang === "en" ? "en-US" : "zh-CN"] },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    Intl: { DateTimeFormat: () => ({ resolvedOptions: () => ({ locale: lang === "en" ? "en-US" : "zh-CN" }) }) },
    console,
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nCoreSrc, ctx, { filename: "i18n.js" });
  vm.runInContext(i18nChatSrc, ctx, { filename: "i18n-chat.js" });
  ctx.CollieI18n.setLang(lang, { persist: false, notify: false });
  return ctx.CollieI18n;
}

function loadSettledHelpers({ sup = { hasPending: true, pending: [] }, pendingSays = [], dismissedLocal = new Set(), lang = "zh" } = {}) {
  const CollieI18n = createI18n(lang);
  const ctx = {
    sup,
    pendingSays,
    dismissedLocal,
    CollieI18n,
    hhmm: (iso) => {
      const m = String(iso || "").match(/T(\d{2}:\d{2})/);
      return m ? m[1] : "";
    },
    esc: (s) => String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c])),
  };
  ctx.globalThis = ctx;
  const helpers = vm.runInNewContext(
    historySlice + renderSlice + "({ answersPending, activePending, replyOptsIn })",
    ctx,
  );
  return { ...helpers, CollieI18n };
}

test("settled --opt card renders solid button-black option pill, time, and read-only tray with picked item", () => {
  const card = {
    id: "e1",
    role: "collie",
    options: ["先合入上线，剩余问题单开", "修完 macOS 采样再合入", "先保留分支，明天再看"],
  };
  const reply = {
    id: "e2",
    role: "user",
    text: "先合入上线，剩余问题单开",
    at: "2026-12-08T20:38:00+08:00",
    re: { entry: "e1" },
  };
  const trayOpen = new Set();
  const justSettled = new Map([["e1", 1]]);
  const { replyOptsIn } = loadSettledHelpers({ sup: { hasPending: true, pending: [] } });
  const render = replyOptsIn([card, reply], null, null, { trayOpen, justSettled });

  const collapsed = render(card, 0, "main");
  assert.match(collapsed, /class="settled-block" data-settled-record="e1" data-settled-kind="opt"/);
  assert.match(collapsed, /class="settled-pill is-opt just-settled"/);
  assert.match(collapsed, /<span class="settled-pill-txt">先合入上线，剩余问题单开<\/span>/);
  assert.match(collapsed, /<span class="settled-time">20:38<\/span>/);
  assert.match(collapsed, /data-settled-toggle="e1" aria-expanded="false"><span>查看全部选项<\/span>/);
  assert.match(collapsed, /<div class="settled-tray-wrap" aria-hidden="true">/);
  assert.match(collapsed, /<span class="ro-opt is-picked"><svg[^>]*>[\s\S]*?<\/svg>先合入上线，剩余问题单开<\/span>/);
  assert.match(collapsed, /<span class="ro-opt">修完 macOS 采样再合入<\/span>/);
  assert.doesNotMatch(collapsed, /settled-tray-note/);
  assert.doesNotMatch(collapsed, /自定义/);
  assert.doesNotMatch(collapsed, /data-opt=/);

  // Preserves open tray state across re-renders per scope.
  trayOpen.add("main:e1");
  const expanded = render(card, 0, "main");
  assert.match(expanded, /class="settled-block is-open" data-settled-record="e1"/);
  assert.match(expanded, /aria-expanded="true"><span>收起备选<\/span>/);
  assert.match(expanded, /<div class="settled-tray-wrap" aria-hidden="false">/);

  // Separate scope ("run") remains collapsed until toggled independently.
  const otherScope = render(card, 0, "run");
  assert.match(otherScope, /aria-expanded="false"><span>查看全部选项<\/span>/);
});

test("settled free-text reply renders pencil icon + text directly with zero '自定义'/'Custom' prefix and truncates long replies with full title", () => {
  const card = {
    id: "e10",
    role: "collie",
    options: ["全部合入并发布", "只合入低风险两项", "暂缓，明天再合"],
  };
  const shortReply = {
    id: "e11",
    role: "user",
    text: "先只合前两个，第三个明天再看",
    at: "2026-12-08T20:39:00+08:00",
    re: { entry: "e10" },
    answer: true,
  };
  const { replyOptsIn } = loadSettledHelpers({ sup: { hasPending: true, pending: [] } });
  const shortHTML = replyOptsIn([card, shortReply])(card, 0);
  assert.match(shortHTML, /data-settled-record="e10" data-settled-kind="custom"/);
  assert.match(shortHTML, /class="settled-pill is-custom" title="先只合前两个，第三个明天再看"/);
  assert.match(shortHTML, /<span class="settled-pill-txt">先只合前两个，第三个明天再看<\/span>/);
  assert.match(shortHTML, /<span class="settled-time">20:39<\/span>/);
  assert.match(shortHTML, /未点预设按钮，已按上方自由回复处理/);
  assert.doesNotMatch(shortHTML, /ro-opt is-picked/);
  const shortVisibleText = shortHTML.replace(/<[^>]+>/g, " ");
  assert.doesNotMatch(shortVisibleText, /自定义/);
  assert.doesNotMatch(shortVisibleText, /\bCustom\b/i);

  // Long multi-line reply with hub dispatch note and emoji is normalized, truncated cleanly, and preserves full title.
  const fullBody = "先把 #412 和 #415 合并发布到生产环境 🚀，#418 等明天上午补完并发退避的压测数据并确认监控指标稳定后再合入，期间保持灰度观察";
  const longReply = {
    id: "e12",
    role: "user",
    text: fullBody + "\n\n[The human picked where this runs: spawn with --machine devbox]",
    at: "2026-12-08T21:05:00+08:00",
    re: { entry: "e10" },
    answer: true,
  };
  const longHTML = replyOptsIn([card, longReply])(card, 0);
  assert.match(longHTML, new RegExp(`title="${fullBody.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}"`));
  const txtMatch = longHTML.match(/<span class="settled-pill-txt">([^<]+)<\/span>/);
  assert.ok(txtMatch);
  assert.equal(Array.from(txtMatch[1]).length, 60);
  assert.ok(txtMatch[1].endsWith("…"));
  assert.doesNotMatch(longHTML, /The human picked/);
  assert.doesNotMatch(longHTML, /自定义/);
});

test("settled --check card renders check pill with ack timestamp or graceful omission without options tray", () => {
  const checkCard = { id: "e20", role: "collie", check: true };
  const dismissedAt = new Map([["e20", "2026-12-08T20:39:00+08:00"]]);
  const { replyOptsIn } = loadSettledHelpers({ sup: { hasPending: true, pending: [] } });

  const withTime = replyOptsIn([checkCard], null, null, { dismissedAt })(checkCard, 0);
  assert.match(withTime, /data-settled-record="e20" data-settled-kind="check"/);
  assert.match(withTime, /class="settled-line is-check"/);
  assert.match(withTime, /class="settled-pill is-check"/);
  assert.match(withTime, /<span class="settled-pill-txt">已看<\/span>/);
  assert.match(withTime, /<span class="settled-time">20:39<\/span>/);
  assert.doesNotMatch(withTime, /settled-opts-toggle/);
  assert.doesNotMatch(withTime, /settled-tray/);

  // Without a cached local timestamp (e.g. another device), renders cleanly without empty meta/dot.
  const withoutTime = replyOptsIn([checkCard], null, null, { dismissedAt: new Map() })(checkCard, 0);
  assert.match(withoutTime, /<span class="settled-pill-txt">已看<\/span>/);
  assert.doesNotMatch(withoutTime, /settled-meta/);
  assert.doesNotMatch(withoutTime, /settled-dot/);
});

test("settled cards switch cleanly between zh and en without '自定义' or 'Custom' prefixes", () => {
  const optCard = { id: "e30", role: "collie", options: ["Ship all", "Hold #418"] };
  const optReply = { id: "e31", role: "user", text: "Ship all", at: "2026-12-08T20:38:00Z", re: { entry: "e30" } };
  const freeCard = { id: "e32", role: "collie", options: ["Ship all", "Hold #418"] };
  const freeReply = { id: "e33", role: "user", text: "Ship first two, hold #418", at: "2026-12-08T20:39:00Z", re: { entry: "e32" }, answer: true };
  const checkCard = { id: "e34", role: "collie", check: true };
  const entries = [optCard, optReply, freeCard, freeReply, checkCard];
  const trayOpen = new Set(["main:e30"]);
  const dismissedAt = new Map([["e34", "2026-12-08T20:40:00Z"]]);

  const { replyOptsIn, CollieI18n } = loadSettledHelpers({ sup: { hasPending: true, pending: [] }, lang: "en" });
  const renderEn = replyOptsIn(entries, null, null, { trayOpen, dismissedAt });

  const enOpt = renderEn(optCard, 0);
  assert.match(enOpt, /<span>Hide options<\/span>/);
  assert.match(enOpt, /aria-label="All original options \(read-only\)"/);
  assert.doesNotMatch(enOpt, /[\u4e00-\u9fff]/);

  const enFree = renderEn(freeCard, 2);
  assert.match(enFree, /<span class="settled-pill-txt">Ship first two, hold #418<\/span>/);
  assert.match(enFree, /<span>View all options<\/span>/);
  assert.match(enFree, /No preset selected — handled with the reply above/);
  const enFreeVisible = enFree.replace(/<[^>]+>/g, " ");
  assert.doesNotMatch(enFreeVisible, /\bCustom\b/i);
  assert.doesNotMatch(enFreeVisible, /[\u4e00-\u9fff]/);

  const enCheck = renderEn(checkCard, 4);
  assert.match(enCheck, /<span class="settled-pill-txt">Got it<\/span>/);
  assert.doesNotMatch(enCheck, /[\u4e00-\u9fff]/);

  // Switch back to zh on the same i18n instance.
  CollieI18n.setLang("zh", { persist: false, notify: false });
  const renderZh = replyOptsIn(entries, null, null, { trayOpen, dismissedAt });
  assert.match(renderZh(optCard, 0), /<span>收起备选<\/span>/);
  assert.match(renderZh(freeCard, 2), /<span>查看全部选项<\/span>/);
  assert.match(renderZh(checkCard, 4), /<span class="settled-pill-txt">已看<\/span>/);
  assert.doesNotMatch(renderZh(freeCard, 2), /自定义/);
});

test("failed user replies never falsely settle a card", () => {
  const card = { id: "e40", role: "collie", options: ["继续", "暂停"] };
  const failed = { id: "", role: "user", text: "继续", re: { entry: "e40" }, receipt: { state: "failed" } };
  const { replyOptsIn } = loadSettledHelpers({ sup: { hasPending: false, pending: [] } });
  const html = replyOptsIn([card, failed])(card, 0);
  assert.match(html, /class="reply-opts"/);
  assert.doesNotMatch(html, /settled-block/);
});

test("onReplyOpt toggles settled options tray in place and updates aria/label across zh and en", async () => {
  const trayState = new Set();
  const CollieI18n = createI18n("zh");
  const ctx = vm.createContext({
    CollieI18n,
    toggleSettledTray(id, scope) {
      const k = `${scope}:${id}`;
      if (trayState.has(k)) { trayState.delete(k); return false; }
      trayState.add(k);
      return true;
    },
  });
  ctx.globalThis = ctx;
  const { onReplyOpt } = vm.runInContext(composerSlice + "({ onReplyOpt })", ctx);

  const classes = new Set();
  const wrapAttrs = new Map([["aria-hidden", "true"]]);
  const btnAttrs = new Map([["aria-expanded", "false"]]);
  const labelSpan = { textContent: "查看全部选项" };
  const trayWrap = { setAttribute: (k, v) => wrapAttrs.set(k, v) };
  const block = {
    classList: {
      toggle: (cls, force) => (force ? classes.add(cls) : classes.delete(cls)),
      contains: (cls) => classes.has(cls),
    },
    querySelector: (sel) => sel === ".settled-tray-wrap" ? trayWrap : null,
  };
  const toggleBtn = {
    dataset: { settledToggle: "e50" },
    closest: (sel) => sel === ".settled-block" ? block : null,
    setAttribute: (k, v) => btnAttrs.set(k, v),
    querySelector: (sel) => sel === "span" ? labelSpan : null,
  };

  let prevented = false;
  await onReplyOpt({
    currentTarget: { id: "super-thread" },
    preventDefault() { prevented = true; },
    target: { closest: (sel) => sel.includes("settled-opts-toggle") ? toggleBtn : null },
  });
  assert.equal(prevented, true);
  assert.equal(classes.has("is-open"), true);
  assert.equal(btnAttrs.get("aria-expanded"), "true");
  assert.equal(wrapAttrs.get("aria-hidden"), "false");
  assert.equal(labelSpan.textContent, "收起备选");
  assert.equal(trayState.has("main:e50"), true);

  // Switch to EN and click again to collapse.
  CollieI18n.setLang("en", { persist: false, notify: false });
  await onReplyOpt({
    currentTarget: { id: "super-thread" },
    preventDefault() {},
    target: { closest: (sel) => sel.includes("settled-opts-toggle") ? toggleBtn : null },
  });
  assert.equal(classes.has("is-open"), false);
  assert.equal(btnAttrs.get("aria-expanded"), "false");
  assert.equal(wrapAttrs.get("aria-hidden"), "true");
  assert.equal(labelSpan.textContent, "View all options");
  assert.equal(trayState.has("main:e50"), false);
});

test("CSS and interaction exclusions match v4 solid button-black spec without outline switcher", () => {
  const msgCss = readFileSync(new URL("../../web/app-messages.css", import.meta.url), "utf8");
  const receiptsJs = readFileSync(new URL("../../web/app-main-chat-receipts.js", import.meta.url), "utf8");
  const quotesJs = readFileSync(new URL("../../web/app-chat-quotes.js", import.meta.url), "utf8");
  const optComposeJs = readFileSync(new URL("../../web/app-opt-compose.js", import.meta.url), "utf8");

  assert.match(msgCss, /\.settled-pill\s*\{[\s\S]*background:\s*var\(--accent\);[\s\S]*color:\s*var\(--on-accent\);/);
  assert.match(msgCss, /\.settled-pill\s*\{[\s\S]*line-height:\s*20px;/);
  assert.match(msgCss, /\.settled-pill\.is-check\s*\{[\s\S]*line-height:\s*18px;/);
  assert.match(msgCss, /\.settled-opts-toggle\s*\{[\s\S]*min-block-size:\s*44px;[\s\S]*min-inline-size:\s*44px;/);
  assert.match(msgCss, /\.ro-opt\.is-picked\s*\{[\s\S]*background:\s*var\(--accent\);[\s\S]*color:\s*var\(--on-accent\);/);
  assert.doesNotMatch(msgCss, /data-settled-style/);

  assert.match(receiptsJs, /\.settled-block/);
  assert.match(quotesJs, /\.settled-block/);
  assert.match(optComposeJs, /\.settled-opts-toggle/);
});
