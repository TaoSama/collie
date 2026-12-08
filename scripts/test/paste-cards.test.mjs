import { readAppSource } from "./app-source.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import vm from "node:vm";

const pasteCardsSource = readFileSync(new URL("../../web/paste-cards.js", import.meta.url), "utf8");
const shareStorageSource = readFileSync(new URL("../../web/share-storage.js", import.meta.url), "utf8");
const shareSource = readFileSync(new URL("../../web/share.js", import.meta.url), "utf8");
const i18nSource = readFileSync(new URL("../../web/i18n.js", import.meta.url), "utf8");
const i18nChatSource = readFileSync(new URL("../../web/i18n-chat.js", import.meta.url), "utf8");
const iconsSource = readFileSync(new URL("../../web/icons.js", import.meta.url), "utf8");

const app = readAppSource();
function section(start, end) {
  const first = app.indexOf(start);
  const last = app.indexOf(end, first);
  assert.ok(first >= 0 && last > first, start);
  return app.slice(first, last);
}

const composerSource = [
  section("  const DRAFT_CHANGE =", "  // One column: phones,"),
  section("  function bindFiles(", "  const IMG_PATH = "),
  section("  const draftStorage =", '  bindComposer($("#composer")'),
].join("\n");

function loadPasteCards(lang = "zh") {
  const storage = new Map([["collie.lang", JSON.stringify(lang)]]);
  const ctx = {
    window: null,
    globalThis: null,
    document: { documentElement: { lang: lang === "en" ? "en" : "zh-CN", dataset: {} }, querySelectorAll: () => [], querySelector: () => null },
    navigator: { language: lang === "en" ? "en-US" : "zh-CN", languages: [lang === "en" ? "en-US" : "zh-CN"] },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    Intl,
    console,
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSource, ctx);
  vm.runInContext(i18nChatSource, ctx);
  vm.runInContext(iconsSource, ctx);
  vm.runInContext(pasteCardsSource, ctx);
  return { api: ctx.colliePasteCards, i18n: ctx.CollieI18n };
}

test("paste-cards thresholds, line counting, formatting, preview and bilingual labels", () => {
  const { api, i18n } = loadPasteCards("zh");

  // Short text (< 10 lines and < 800 chars) does not collapse
  assert.equal(api.shouldCollapse("hello world"), false);
  assert.equal(api.shouldCollapse(Array.from({ length: 9 }, (_, i) => `line ${i + 1}`).join("\n")), false);
  assert.equal(api.shouldCollapse(Array.from({ length: 9 }, (_, i) => `line ${i + 1}`).join("\n") + "\n"), false);
  assert.equal(api.shouldCollapse("a".repeat(799)), false);
  assert.equal(api.shouldCollapse("\n".repeat(20) + "   "), false);

  // Threshold triggers: >= 10 lines OR >= 800 chars
  const tenLines = Array.from({ length: 10 }, (_, i) => `line ${i + 1}`).join("\n");
  assert.equal(api.countLines(tenLines), 10);
  assert.equal(api.countLines(tenLines + "\n"), 10);
  assert.equal(api.countLines(tenLines.replace(/\n/g, "\r\n")), 10);
  assert.equal(api.shouldCollapse(tenLines), true);
  assert.equal(api.shouldCollapse("x".repeat(800)), true);

  // Count formatting
  assert.equal(api.formatCount(850), "850");
  assert.equal(api.formatCount(1000), "1K");
  assert.equal(api.formatCount(2100), "2.1K");
  assert.equal(api.formatCount(12460), "12.5K");
  assert.equal(api.formatCount(120400), "120K");

  // Bilingual meta labels
  const sample42 = Array.from({ length: 42 }, (_, i) => `row-${String(i + 1).padStart(2, "0")}: ${"a".repeat(40)}`).join("\n");
  assert.match(api.metaLabel(sample42), /^粘贴文本 · 42 行 \/ 2\.1K 字$/);
  assert.equal(api.metaLabel("x".repeat(900)), "粘贴文本 · 1 行 / 900 字");

  i18n.setLang("en");
  assert.match(api.metaLabel(sample42), /^Pasted text · 42 lines \/ 2\.1K chars$/);
  assert.equal(api.metaLabel("x".repeat(900)), "Pasted text · 1 line / 900 chars");

  // Preview skips leading blank lines and collapses internal whitespace
  assert.equal(api.previewLine("\n\n   Error:   boom\tat line 3\nnext"), "Error: boom at line 3");
  assert.equal(api.previewLine("   \n  "), "(Empty text)");

  // Lossless formatting of pastes + typed text
  const p1 = "\nfirst block\nline 2\n";
  const p2 = "second block\n  indented";
  assert.equal(api.format([], "only typed"), "only typed");
  assert.equal(api.format([{ id: "1", text: p1 }], ""), p1);
  assert.equal(api.format([{ id: "1", text: p1 }, { id: "2", text: p2 }], ""), `${p1}\n\n${p2}`);
  assert.equal(api.format([{ id: "1", text: p1 }, { id: "2", text: p2 }], "please check line 3"), `${p1}\n\n${p2}\n\nplease check line 3`);

  // Inline restoration text helper
  assert.equal(api.inlineText("", p1), p1);
  assert.equal(api.inlineText("intro:", p1), `intro:\n\n${p1}`);

  // Clipboard file detection
  assert.equal(api.hasClipboardFiles({ files: [{ name: "shot.png" }] }), true);
  assert.equal(api.hasClipboardFiles({ files: [], items: [{ kind: "file", type: "image/png" }] }), true);
  assert.equal(api.hasClipboardFiles({ files: [], items: [{ kind: "string", type: "text/plain" }] }), false);
});

function makeEl() {
  return {
    value: "",
    hidden: false,
    innerHTML: "",
    dataset: {},
    listeners: new Map(),
    setAttribute() {},
    contains: () => false,
    focus() {},
    setSelectionRange() {},
    querySelector: () => null,
    addEventListener(type, cb) {
      this.listeners.set(type, [...(this.listeners.get(type) || []), cb]);
    },
    emit(type, event = {}) {
      let prevented = false;
      const ev = {
        preventDefault() { prevented = true; },
        stopPropagation() {},
        get defaultPrevented() { return prevented; },
        currentTarget: this,
        ...event,
      };
      for (const cb of this.listeners.get(type) || []) cb(ev);
      return ev;
    },
  };
}

function defer() {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
}

const flush = () => new Promise((resolve) => setImmediate(resolve));
const draftKey = (form, pane, machine) => JSON.stringify([form, pane, machine]);

function createComposerHarness({
  send = (_, ready) => ready,
  upload = async (_, { body }) => ({ ok: true, json: async () => ({ path: "/uploads/" + body.name }) }),
  records = new Map(),
  onEmpty = null,
} = {}) {
  const form = makeEl(), input = makeEl(), filesBox = makeEl(), picker = makeEl(), attach = makeEl();
  form.id = "composer";
  let pasteUI = null;
  let quoteUI = null;
  let optLinked = false;
  form._isOptLinked = () => optLinked;

  const editorWrap = {
    parentNode: {
      insertBefore(el) { pasteUI = el; },
    },
  };
  const cbox = {
    prepend(el) { quoteUI = el; },
    append(el) { pasteUI = el; },
  };
  const nodes = new Map([
    [".cbox", cbox],
    [".composer-editor", editorWrap],
    [".files", filesBox],
    ['input[type="file"]', picker],
    ["textarea", input],
    [".attach", attach],
  ]);
  form.querySelector = (sel) => nodes.get(sel) || null;
  form.append = () => {};
  form.requestSubmit = () => form.emit("submit");

  const document = {
    ...makeEl(),
    documentElement: { lang: "zh-CN", dataset: {} },
    createElement: () => makeEl(),
    getElementById: () => null,
    body: { append() {}, classList: { add() {} } },
  };
  const windowEvents = makeEl();
  const messages = [];
  let pane = "A", machine = "node-a";
  let growCalls = 0;

  const context = vm.createContext({
    form, input, document,
    drawFeedback() {},
    describeFeedback: () => null,
    feedbackContext: () => "",
    send, console, onEmpty,
    localShareStateReady: false,
    store: { get() {}, set() {}, del() {} },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    crypto,
    CSS: { escape: (s) => s },
    addEventListener: windowEvents.addEventListener.bind(windowEvents),
    hubsLoaded: Promise.resolve(),
    hubSuffix: () => "",
    $: (sel) => nodes.get(sel) || (sel === "#app" ? { hidden: false } : null),
    $$: (sel) => (sel === "textarea" ? [input] : sel === "form.composer" ? [form] : []),
    esc: (text) => String(text),
    fmtSize: String,
    RETRY_SVG: "",
    grow: () => { growCalls++; },
    toast: (msg) => messages.push(msg),
    navigator: { userAgent: "Desktop", language: "zh-CN", languages: ["zh-CN"] },
    Intl,
    window: {},
    AbortController, URL: Object.assign(URL, { createObjectURL: () => "blob:mock", revokeObjectURL() {} }), URLSearchParams,
    touchMQ: { matches: false, addEventListener() {} },
    narrowMQ: { matches: false, addEventListener() {} },
    openAttach() {},
    takePhoto: async () => null,
    shrinkImage: async (blob) => blob,
    seedImage() {},
    hubOf: () => null,
    untag: (v) => v,
    routeReq: (p) => ({ url: p, hub: null }),
    fetch: upload,
    machineOf: () => machine,
    scope: () => pane,
  });
  context.window = context;
  context.globalThis = context;
  for (const fname of ["i18n", "i18n-chat", "icons", "markdown", "rich-content", "html-selection", "file-quotes", "paste-cards"]) {
    vm.runInContext(readFileSync(new URL(`../../web/${fname}.js`, import.meta.url), "utf8"), context);
  }
  context.fileQuotes = context.collieFileQuotes;
  vm.runInContext(shareStorageSource + shareSource, context);
  const disk = context.collieShareStorage;
  disk.epoch = async () => 0;
  disk.getDraft = async (key) => records.get(key) || null;
  disk.writeDraft = async (key, _epoch, before, next, filesChanged) => {
    const record = disk.patchDraft(records.get(key) || disk.emptyDraft(), before, next, filesChanged);
    if (disk.hasDraft(record)) records.set(key, structuredClone(record));
    else records.delete(key);
    return record;
  };
  vm.runInContext(composerSource + "\nbindComposer(form, input, send, machineOf, onEmpty, null, scope);", context);
  form._selectDraft();

  return {
    form, input, filesBox, pasteUI, quoteUI, messages,
    get growCalls() { return growCalls; },
    setOptLinked(v) { optLinked = v; },
    loaded: form._selectDraft().loading,
    open(id, node) { pane = id; machine = node; return form._selectDraft().loading; },
    pasteText(text) {
      return input.emit("paste", {
        clipboardData: { files: [], items: [{ kind: "string", type: "text/plain" }], getData: (t) => (t === "text/plain" ? text : "") },
      });
    },
    pasteImage(name = "shot.png") {
      const f = { name, type: "image/png", size: 128 };
      return input.emit("paste", {
        clipboardData: { files: [f], items: [{ kind: "file", type: "image/png" }], getData: () => "" },
      });
    },
  };
}

test("bindComposer: short paste stays inline, long paste collapses, image paste stays unaffected", async () => {
  const { form, input, filesBox, pasteUI, pasteText, pasteImage, loaded } = createComposerHarness();
  await loaded;

  // Short paste does NOT preventDefault or create a card
  const shortEv = pasteText("short 2-line\ntext");
  assert.equal(shortEv.defaultPrevented, false);
  assert.equal(form._selectDraft().pastes.length, 0);
  assert.equal(pasteUI.hidden, true);

  // Long paste (>= 10 lines) prevents default and creates a collapsed card
  const log1 = Array.from({ length: 12 }, (_, i) => `ERROR line ${i + 1}: detail`).join("\n");
  const longEv = pasteText(log1);
  assert.equal(longEv.defaultPrevented, true);
  assert.equal(form._selectDraft().pastes.length, 1);
  assert.equal(form._selectDraft().pastes[0].text, log1);
  assert.equal(pasteUI.hidden, false);
  assert.match(pasteUI.innerHTML, /粘贴文本 · 12 行/);
  assert.match(pasteUI.innerHTML, /ERROR line 1: detail/);

  // Image paste still goes to filesBox and does not add a paste card
  const imgEv = pasteImage("bug.png");
  await flush();
  assert.equal(imgEv.defaultPrevented, true);
  assert.equal(form._selectDraft().pastes.length, 1);
  assert.match(filesBox.innerHTML, /bug\.png/);
});

test("bindComposer: expand/edit, inline restore, single-card delete, multi-card + typed submit, and failed send restore", async () => {
  const sent = [];
  let failNext = null;
  const records = new Map();
  const h = createComposerHarness({
    records,
    send: async (_shown, ready) => {
      const text = await ready;
      if (failNext) {
        const p = failNext;
        failNext = null;
        await p.promise;
      }
      sent.push(text);
    },
  });
  await h.loaded;

  const blockA = "\n" + Array.from({ length: 11 }, (_, i) => `A-${i + 1}`).join("\n");
  const blockB = Array.from({ length: 14 }, (_, i) => `B-${i + 1}`).join("\n");
  const blockC = "C".repeat(850);

  h.pasteText(blockA);
  h.pasteText(blockB);
  h.pasteText(blockC);
  const draft = h.form._selectDraft();
  assert.equal(draft.pastes.length, 3);
  const [idA, idB, idC] = draft.pastes.map((p) => p.id);

  // Expand card A and verify editor receives lossless value including leading newline
  let fakeEditor = { value: "", focus() {} };
  h.pasteUI.querySelector = (sel) => (sel === ".paste-editor" ? fakeEditor : null);
  h.pasteUI.emit("click", { target: { closest: () => ({ dataset: { pasteToggle: idA } }) } });
  assert.equal(fakeEditor.value, blockA);
  assert.match(h.pasteUI.innerHTML, /paste-card expanded/);

  // Edit card A in place
  const editedA = blockA + "\nA-12-edited";
  h.pasteUI.emit("input", { target: { dataset: { pasteEdit: idA }, value: editedA, closest: () => null } });
  assert.equal(draft.pastes[0].text, editedA);

  // Delete card B
  h.pasteUI.emit("click", { target: { closest: () => ({ dataset: { pasteRm: idB } }) } });
  assert.deepEqual(Array.from(draft.pastes, (p) => p.id), [idA, idC]);

  // Restore card C inline to textarea
  h.input.value = "请重点看这两段：";
  h.pasteUI.emit("click", { target: { closest: () => ({ dataset: { pasteInline: idC } }) } });
  assert.deepEqual(Array.from(draft.pastes, (p) => p.id), [idA]);
  assert.equal(h.input.value, `请重点看这两段：\n\n${blockC}`);

  // Add another paste card and verify persisted draft restores cleanly in a fresh composer
  h.pasteText(blockB);
  await draft.writing;
  const key = draftKey("composer", "A", "node-a");
  assert.equal(records.get(key).pastes.length, 2);
  assert.equal(h.form._draftInfo("A", "node-a").text, true);
  assert.equal(h.form._draftInfo("A", "node-a").any, true);

  const restored = createComposerHarness({ records });
  await restored.loaded;
  assert.equal(restored.form._selectDraft().pastes.length, 2);
  assert.equal(restored.form._selectDraft().pastes[0].text, editedA);
  assert.equal(restored.form._selectDraft().pastes[1].text, blockB);
  assert.equal(restored.input.value, `请重点看这两段：\n\n${blockC}`);

  // Submit multi-card + typed text: full verbatim payload sent and cards cleared
  h.form.requestSubmit();
  await flush();
  assert.equal(sent.length, 1);
  assert.equal(sent[0], `${editedA}\n\n${blockB}\n\n请重点看这两段：\n\n${blockC}`);
  assert.equal(draft.pastes.length, 0);
  assert.equal(h.input.value, "");
  assert.equal(h.pasteUI.hidden, true);

  // Paste-only submit fails -> cards restore only to originating pane
  failNext = defer();
  h.pasteText(blockB);
  h.form.requestSubmit();
  h.open("B", "node-b");
  assert.equal(h.form._selectDraft().pastes.length, 0);
  failNext.reject(new Error("network failed"));
  await flush();
  assert.equal(h.form._selectDraft().pastes.length, 0);
  h.open("A", "node-a");
  assert.equal(h.form._selectDraft().pastes.length, 1);
  assert.equal(h.form._selectDraft().pastes[0].text, blockB);
});

test("bindComposer: opt-linked composer does not capture pastes into normal draft", async () => {
  const h = createComposerHarness();
  await h.loaded;
  h.setOptLinked(true);
  const longText = Array.from({ length: 15 }, (_, i) => `opt line ${i + 1}`).join("\n");
  const ev = h.pasteText(longText);
  assert.equal(ev.defaultPrevented, false);
  assert.equal(h.form._selectDraft().pastes.length, 0);
});

// ───────────────────────────── Real Headless Browser E2E
const endpoint = process.env.COLLIE_TEST_CDP;
const playwrightPath = process.env.COLLIE_TEST_PLAYWRIGHT;
const canRunBrowser = !!(endpoint || playwrightPath);
const demoOrigin = "https://collie-long-paste-test.example";
const demoAssets = new URL("../../docs/demo/", import.meta.url);
const mimeTypes = {
  html: "text/html; charset=utf-8",
  js: "text/javascript",
  css: "text/css",
  svg: "image/svg+xml",
  png: "image/png",
  woff2: "font/woff2",
};

async function openBrowser() {
  const require = createRequire(import.meta.url);
  const { chromium } = require(playwrightPath || "playwright");
  if (endpoint) {
    const browser = await chromium.connectOverCDP(endpoint, { noDefaults: true });
    return { browser, close: () => browser.close() };
  }
  const browser = await chromium.launch({ headless: true });
  return { browser, close: () => browser.close() };
}

async function mountDemo(context) {
  const demoJs = await readFile(new URL("demo.js", demoAssets), "utf8");
  const instrumented = demoJs.replace(
    'if (p === "/api/super/say") return json({ ok: true, entry: collieSay(body.text || "", body.re, body.client_id, !!body.answer) });',
    'if (p === "/api/super/say") { window.__sentSays = window.__sentSays || []; window.__sentSays.push(body); return json({ ok: true, entry: collieSay(body.text || "", body.re, body.client_id, !!body.answer) }); }',
  );
  assert.notEqual(instrumented, demoJs, "demo.js should expose /api/super/say hook");
  await context.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== demoOrigin) return route.abort();
    const rel = url.pathname.slice(1) || "index.html";
    if (rel === "demo.js") return route.fulfill({ contentType: mimeTypes.js, body: instrumented });
    const contentType = mimeTypes[rel.split(".").pop()];
    if (!contentType || !/^[-\w./]+$/.test(rel) || rel.includes("..")) return route.fulfill({ status: 404 });
    try {
      return route.fulfill({ contentType, body: await readFile(new URL(rel, demoAssets)) });
    } catch (err) {
      if (err.code !== "ENOENT") throw err;
      return route.fulfill({ status: 404 });
    }
  });
}

async function dispatchPasteText(page, selector, text) {
  await page.evaluate(({ selector, text }) => {
    const el = document.querySelector(selector);
    el.focus();
    const dt = new DataTransfer();
    dt.setData("text/plain", text);
    const ev = new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true });
    const notCanceled = el.dispatchEvent(ev);
    if (notCanceled) {
      const start = el.selectionStart ?? el.value.length;
      const end = el.selectionEnd ?? el.value.length;
      el.value = el.value.slice(0, start) + text + el.value.slice(end);
      el.setSelectionRange(start + text.length, start + text.length);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    }
  }, { selector, text });
}

test("browser E2E (desktop 1280x800 & mobile 390x844): long paste collapse, expand/edit, inline, delete, multi-card submit, image paste, zero overflow", { skip: !canRunBrowser }, async (t) => {
  const { browser, close } = await openBrowser();
  t.after(close);

  for (const cfg of [
    { name: "desktop", viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false },
    { name: "mobile", viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true },
  ]) {
    const context = await browser.newContext({
      viewport: cfg.viewport,
      isMobile: cfg.isMobile,
      hasTouch: cfg.hasTouch,
      locale: "zh-CN",
      serviceWorkers: "block",
    });
    t.after(() => context.close());
    await mountDemo(context);

    const page = await context.newPage();
    const pageErrors = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));

    await page.goto(`${demoOrigin}/#/collie`, { waitUntil: "domcontentloaded" });
    await page.waitForSelector("#super-input", { state: "visible", timeout: 10000 }).catch((err) => {
      throw new Error(`${cfg.name}: #super-input not visible (${err.message}); pageErrors=${JSON.stringify(pageErrors)}`);
    });
    // Hide the demo-only floating badge so it does not cover bottom-right controls on narrow mobile viewports.
    await page.addStyleTag({ content: ".demo-badge { display: none !important; }" });

    // 1. Short paste stays in textarea
    await dispatchPasteText(page, "#super-input", "短粘贴\n第二行");
    assert.equal(await page.locator("#super-composer .paste-card").count(), 0);
    assert.equal(await page.locator("#super-input").inputValue(), "短粘贴\n第二行");
    await page.locator("#super-input").fill("");

    // 2. Long paste collapses into compact card without inflating textarea
    const log1 = Array.from({ length: 24 }, (_, i) => `[20:15:${String(i).padStart(2, "0")}] ERROR worker/task-${i}: stack trace frame detail payload`).join("\n");
    const log2 = Array.from({ length: 14 }, (_, i) => `const step${i + 1} = verifyPipelineStage(${i + 1}, { retry: true });`).join("\n");

    await dispatchPasteText(page, "#super-input", log1);
    assert.equal(await page.locator("#super-composer .paste-card").count(), 1);
    assert.equal(await page.locator("#super-input").inputValue(), "");
    const inputH = await page.locator("#super-input").evaluate((el) => el.getBoundingClientRect().height);
    assert.ok(inputH <= 64, `${cfg.name}: textarea should stay compact (${inputH}px)`);

    // 3. Second long paste coexists + click expand & edit + check no horizontal overflow
    await dispatchPasteText(page, "#super-input", log2);
    assert.equal(await page.locator("#super-composer .paste-card").count(), 2);

    await page.locator("#super-composer .paste-toggle").first().click();
    const editor = page.locator("#super-composer .paste-editor");
    await editor.waitFor({ state: "visible" });
    assert.equal(await editor.inputValue(), log1);
    const editedLog1 = log1 + "\n[20:15:99] NOTE verified line";
    await editor.fill(editedLog1);
    assert.match(await page.locator("#super-composer .paste-meta").first().textContent(), /25 行/);

    const overflow = await page.evaluate(() => ({
      docOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth,
      cboxOverflow: document.querySelector("#super-composer .cbox").scrollWidth > document.querySelector("#super-composer .cbox").clientWidth + 1,
    }));
    assert.equal(overflow.docOverflow, false, `${cfg.name}: no document horizontal overflow`);
    assert.equal(overflow.cboxOverflow, false, `${cfg.name}: no composer horizontal overflow`);

    // 4. Add a 3rd card, delete it with x, verify 2 remain
    const log3 = "Z".repeat(900);
    await dispatchPasteText(page, "#super-input", log3);
    assert.equal(await page.locator("#super-composer .paste-card").count(), 3);
    await page.locator("#super-composer .paste-rm").nth(2).click();
    assert.equal(await page.locator("#super-composer .paste-card").count(), 2);

    // 5. Type note + verify draft persists across reload + submit -> full lossless payload arrives at /api/super/say & cards cleared
    await page.locator("#super-input").fill("请帮我对比这两段日志并查明原因");
    await page.waitForTimeout(120);
    await page.reload({ waitUntil: "domcontentloaded" });
    await page.waitForSelector("#super-input", { state: "visible", timeout: 10000 });
    await page.addStyleTag({ content: ".demo-badge { display: none !important; }" });
    await page.waitForFunction(() => document.querySelectorAll("#super-composer .paste-card").length === 2);
    assert.equal(await page.locator("#super-input").inputValue(), "请帮我对比这两段日志并查明原因");

    // Verify bilingual live switch on rendered paste cards
    await page.evaluate(() => window.CollieI18n.setLang("en"));
    assert.match(await page.locator("#super-composer .paste-meta").first().textContent(), /Pasted text · 25 lines/);
    await page.evaluate(() => window.CollieI18n.setLang("zh"));
    assert.match(await page.locator("#super-composer .paste-meta").first().textContent(), /粘贴文本 · 25 行/);

    if (!cfg.isMobile) {
      await page.locator("#super-input").focus();
      await page.keyboard.press("Enter");
    } else {
      await page.locator("#super-composer .send").click();
    }
    await page.waitForFunction(() => (window.__sentSays || []).length >= 1);
    const sentText = await page.evaluate(() => window.__sentSays.at(-1).text);
    assert.equal(sentText, `${editedLog1}\n\n${log2}\n\n请帮我对比这两段日志并查明原因`);
    assert.equal(await page.locator("#super-composer .paste-card").count(), 0);
    assert.equal(await page.locator("#super-input").inputValue(), "");

    // 6. Move to input (还原为正文)
    await dispatchPasteText(page, "#super-input", log2);
    await page.locator("#super-composer .paste-toggle").first().click();
    await page.locator("#super-composer [data-paste-inline]").click();
    assert.equal(await page.locator("#super-composer .paste-card").count(), 0);
    assert.equal(await page.locator("#super-input").inputValue(), log2);
    await page.locator("#super-input").fill("");

    // 7. Image paste creates file chip, NOT paste card
    await page.evaluate(() => {
      const el = document.querySelector("#super-input");
      el.focus();
      const dt = new DataTransfer();
      dt.items.add(new File([new Uint8Array([137, 80, 78, 71])], "capture.png", { type: "image/png" }));
      el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
    });
    await page.waitForSelector("#super-composer .files .file", { state: "visible" });
    assert.equal(await page.locator("#super-composer .paste-card").count(), 0);
    assert.match(await page.locator("#super-composer .files").textContent(), /capture\.png/);

    assert.deepEqual(pageErrors, [], `${cfg.name}: no uncaught page errors`);
  }
});
