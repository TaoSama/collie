import { readAppSource } from "./app-source.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const ctx = { window: {} };
vm.runInNewContext(readFileSync(new URL("../../web/icons.js", import.meta.url), "utf8"), ctx);
const app = readAppSource();

function appSection(start, end) {
  const first = app.indexOf(start);
  const last = app.indexOf(end, first + start.length);
  assert.ok(first >= 0 && last > first, `missing section: ${start}`);
  return app.slice(first, last);
}

function deliveryPanel(result, linked) {
  const requests = [], opened = [];
  let onReaderClose, focused;
  const close = { addEventListener() {} }, note = {};
  const contents = {
    events: {},
    addEventListener(name, callback) { this.events[name] = callback; },
    querySelector: () => ({ focus() {} }),
  };
  const sheet = {
    events: {}, open: false,
    getBoundingClientRect: () => ({ left: 20, right: 100, top: 20, bottom: 100 }),
    querySelector: selector => ({
      "[data-delivery-close]": close, ".task-delivery-body": contents, ".sheet-note": note,
    })[selector],
    showModal() {
      if (this.open) throw new DOMException("Dialog is already open", "InvalidStateError");
      this.open = true;
    },
    close() { this.open = false; this.events.close?.(); },
    addEventListener(name, callback) { this.events[name] = callback; },
  };
  const context = vm.createContext({
    window: { collieIcons: ctx.window.collieIcons },
    document: { querySelector: selector => selector === "#task-delivery" ? sheet : { classList: { contains: () => false } } },
    location: { hash: "#/collie" }, AbortController, URLSearchParams, CSS: { escape: String },
    MutationObserver: class {
      constructor(callback) { onReaderClose = callback; }
      observe() {}
      disconnect() {}
    },
  });
  vm.runInContext(readFileSync(new URL("../../web/task-delivery.js", import.meta.url), "utf8"), context);
  const trigger = { focus: () => { focused = trigger; } };
  const taskPanel = { hidden: false, querySelector: () => trigger };
  let restoredPanel;
  const delivery = context.window.collieTaskDelivery.create(taskPanel, {
    api: async (path, options) => {
      requests.push({ path, body: options.body });
      const response = typeof result === "function" ? result() : result;
      if (response instanceof Error) throw response;
      return options.body ? linked : response;
    },
    busy() {}, esc: String, openPR() {},
    reopenPanel(state) { restoredPanel = state; taskPanel.hidden = false; },
    openDiff: (path, change) => opened.push(["diff", path, change.head]),
    openArtifact: (path, machine) => opened.push(["file", path, machine]),
  });
  return {
    opened, requests, sheet, taskPanel,
    get restoredPanel() { return restoredPanel; },
    get triggerFocused() { return focused === trigger; },
    backdropClick(start, end) {
      sheet.events.pointerdown({ target: sheet, button: 0, clientY: 45, ...start });
      sheet.events.click({ target: sheet, clientY: 45, ...end });
    },
    start: (path = "tasks/review.md", state, onClose) => delivery.open(path, "Review", state, onClose),
    get html() { return contents.innerHTML; },
    async bind() {
      const button = { disabled: false }, error = { hidden: true };
      await contents.events.submit({ preventDefault() {}, target: { querySelector: selector =>
        ({ button, ".form-error": error, input: { value: linked.pr.url } })[selector] } });
      assert.equal(error.hidden, true);
    },
    retry() {
      return contents.events.click({ target: { closest: (key) => key === "[data-delivery-retry]" } });
    },
    click(selector, index) {
      const row = { dataset: { deliveryFile: index }, focus: () => { focused = row; } };
      contents.events.click({ target: { closest: key => key === selector ? row : null } });
      assert.equal(sheet.open, false);
      onReaderClose();
      assert.equal(sheet.open, true);
      assert.equal(focused, row);
    },
  };
}

test("a deep delivery returns its HTTP error without any write", async () => {
  const error = Object.assign(new Error("找不到任务"), { status: 404 });
  const panel = deliveryPanel(error);
  let failure;
  await panel.start(undefined, undefined, (err) => { failure = err; });
  assert.equal(failure, error);
  assert.equal(panel.sheet.open, false);
  assert.deepEqual(panel.requests, [{ path: "/api/super/task/delivery?path=tasks%2Freview.md", body: undefined }]);
});

test("legacy delivery backdrop requires the click to start and end outside the dialog", async () => {
  const panel = deliveryPanel({ status: "unknown" });
  await panel.start();
  panel.backdropClick({ clientX: 60, target: {} }, { clientX: 5 });
  panel.backdropClick({ clientX: 60 }, { clientX: 5 });
  panel.backdropClick({ clientX: 5 }, { clientX: 60 });
  panel.backdropClick({ clientX: 60 }, { clientX: 60 });
  panel.backdropClick({ clientX: 5, button: 2 }, { clientX: 5 });
  assert.equal(panel.sheet.open, true);
  panel.backdropClick({ clientX: 5 }, { clientX: 5 });
  assert.equal(panel.sheet.open, false);
  assert.equal(panel.triggerFocused, true);
});

test("closing archived delivery restores the completed tab and focuses its action", async () => {
  const panel = deliveryPanel({ status: "unknown" });
  const path = "tasks/done/review.md";
  const state = { tab: "done", folded: ["done:project:web"], scrollTop: 42 };
  await panel.start(path, state);
  assert.equal(new URL(panel.requests[0].path, "https://example.com").searchParams.get("path"), path);
  panel.taskPanel.hidden = true;
  panel.sheet.close();
  assert.equal(panel.restoredPanel, state);
  assert.equal(panel.triggerFocused, true);
});

test("delivery groups historical evidence and opens snapshots and diff on the chosen routes", async () => {
  const panel = deliveryPanel({
    status: "unknown", machine: "worker",
    change: { title: "Fix alignment", head: "7654321" },
    artifacts: [
      { name: "current.md", path: "/current.md", kind: "report", version: "7654321" },
      { name: "remote.md", path: "/remote.md", snapshot: "/archive/remote.md", machine: "other", kind: "report", version: "1234567", old: true },
      { name: "local.png", path: "/local.png", snapshot: "/archive/local.png", kind: "screenshot", version: "1234567", old: true },
    ],
  });
  await panel.start();
  const [latest, previous] = panel.html.split('<details class="task-delivery-history">');
  assert.match(latest, /最新成果/);
  assert.match(latest, /data-delivery-diff/);
  assert.match(latest, /7654321/);
  assert.doesNotMatch(latest, /data-delivery-file="[12]"/);
  assert.match(previous, /旧版证据[\s\S]*2 项/);
  assert.equal((previous.match(/class="task-delivery-old"/g) || []).length, 2);
  panel.click("[data-delivery-diff]");
  panel.click("[data-delivery-file]", 0);
  panel.click("[data-delivery-file]", 1);
  panel.click("[data-delivery-file]", 2);
  assert.deepEqual(panel.opened, [
    ["diff", "tasks/review.md", "7654321"],
    ["file", "/current.md", "worker"],
    ["file", "/archive/remote.md", "other"],
    ["file", "/archive/local.png", ""],
  ]);
});

test("manual PR binding keeps older snapshots of the same commit folded", async () => {
  const sha = "7654321";
  const report = { name: "report.md", path: "/report.md", kind: "report", version: sha };
  const panel = deliveryPanel({
    status: "unknown", version: 2,
    artifacts: [
      { ...report, snapshot: "/archive/new.md", captured: "2026-01-03T12:00:00Z" },
      { ...report, snapshot: "/archive/old.md", captured: "2026-01-01T12:00:00Z", old: true },
      { ...report, snapshot: "/archive/other.md", captured: "2026-01-02T12:00:00Z", machine: "other" },
    ],
  }, { status: "linked", pr: { head: sha, title: "Review", url: "https://github.com/example/project/pull/1" } });
  await panel.start();
  await panel.bind();
  const [latest, previous] = panel.html.split('<details class="task-delivery-history">');
  assert.match(latest, /data-delivery-pr/);
  assert.match(latest, /data-delivery-file="0"/);
  assert.match(latest, /data-delivery-file="2"/);
  assert.doesNotMatch(latest, /data-delivery-file="1"/);
  assert.match(previous, /旧版证据[\s\S]*1 项/);
  assert.match(previous, /data-delivery-file="1"/);
  assert.equal(panel.requests[1].body.version, 2);
});

test("historical evidence alone does not render an empty current list", async () => {
  const panel = deliveryPanel({
    status: "unknown",
    artifacts: [{ name: "report.md", path: "/report.md", kind: "report", old: true, version: "1234567" }],
  });
  await panel.start();
  assert.match(panel.html, /旧版证据/);
  assert.doesNotMatch(panel.html, /<ul>\s*<\/ul>/);
});

test("reader history distinguishes the diff and PR for the same task", () => {
  const opened = [];
  const path = "tasks/review.md";
  const previous = { path, deliveryTask: path, start: 1, inPane: true };
  const reader = vm.createContext({
    history: { state: { file: { ...previous, deliveryDiff: true } } },
    fileEntry: previous, fileIdx: 1, navCur: 1, fileShut: -1, fileHistory: new Map(),
    pendingCarriedClose: null,
    $: () => ({ classList: { contains: () => true } }),
    openDeliveryDiff: (task, _, restore) => opened.push(["diff", task, restore]),
    openDeliveryPR: (task, _, restore) => opened.push(["pr", task, restore]),
  });
  vm.runInContext(appSection("  function syncFile(", "  function openReaderLink("), reader);
  reader.syncFile();
  reader.fileEntry = reader.history.state.file;
  reader.history.state.file = previous;
  reader.syncFile();
  assert.deepEqual(opened, [["diff", path, true], ["pr", path, true]]);
});

test("live diff resets the prior image controller and escapes patch text", async () => {
  const nodes = new Map();
  const node = key => {
    if (!nodes.has(key)) nodes.set(key, { classList: { add() {}, remove() {} } });
    return nodes.get(key);
  };
  const calls = [];
  const viewer = vm.createContext({
    $: node, fileSeq: 0, fileImageZoom: {}, fvCur: {},
    quoteSelection: { clear() {} }, closeFeedbackMenu() {}, syncFileBar() {},
    showFilePane: (path, restore, options) => { calls.push(path, restore, options.deliveryDiff, options.inPane); },
    collieTaskDelivery: { diffEndpoint: path => "/api/super/task/delivery/diff?path=" + path },
    api: async path => {
      calls.push(path);
      return { change: { title: "Changed", base: "1234567", head: "7654321" }, patch: "+<script>\n", truncated: true };
    },
    esc: text => text.replaceAll("<", "&lt;").replaceAll(">", "&gt;"),
  });
  vm.runInContext(appSection("  async function openDeliveryDiff(", "  async function openFile("), viewer);
  await viewer.openDeliveryDiff("tasks/review.md", null, true);
  assert.equal(viewer.fileImageZoom, null);
  assert.deepEqual(calls, ["tasks/review.md", true, true, true, "/api/super/task/delivery/diff?path=tasks/review.md"]);
  assert.match(node("#fv-body").innerHTML, /fv-diff-add">\+&lt;script&gt;/);
  assert.match(node("#fv-body").innerHTML, /仅显示前 1 MB/);
  assert.equal(node("#fv-path").textContent, "1234567 → 7654321");
});

test("task delivery shows a retry for a failed read and reloads the same task", async () => {
  let failed = true;
  const panel = deliveryPanel(() => failed ? new Error("Request failed") : { status: "none" });
  await panel.start("tasks/build.md", { filter: "work" });
  assert.match(panel.html, /role="alert"[^>]*>无法读取交付/);
  assert.match(panel.html, /data-delivery-retry>重试/);
  assert.doesNotMatch(panel.html, /暂无|手动绑定/);
  failed = false;
  await panel.retry();
  assert.match(panel.html, /本轮暂无可打开的成果/);
  assert.doesNotMatch(panel.html, /data-delivery-retry/);
  assert.deepEqual(panel.requests, Array(2).fill({
    path: "/api/super/task/delivery?path=tasks%2Fbuild.md", body: undefined,
  }));
  assert.equal(panel.sheet.open, true);
});
