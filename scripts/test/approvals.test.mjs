import { readAppSource } from "./app-source.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readAppSource();
const markdown = readFileSync(new URL("../../web/markdown.js", import.meta.url), "utf8");
const window = {};
vm.runInNewContext(markdown, { window });
const { esc } = window.collieMarkdown;

function loadMarkRenderer(globals = {}) {
  const ctx = vm.createContext({ esc, ...globals });
  vm.runInContext(fragment("  function approvalMarkHTML(", "\n  }\n") + "\n  }", ctx);
  return ctx;
}
function fragment(start, end) {
  const from = app.indexOf(start);
  const to = app.indexOf(end, from + start.length);
  assert.ok(from >= 0 && to >= 0, start);
  return app.slice(from, to);
}

test("parsed choices wait for a signature without offering a raw Enter", () => {
  const ctx = loadMarkRenderer({
    readDialog: () => ({ q: "Proceed?", blocks: [] }),
    showRaw: false, title: () => "agent",
  });
  for (const name of ["askHTML", "superAskHTML"]) {
    vm.runInContext(fragment(`  function ${name}(`, "\n  }\n") + "\n  }", ctx);
    const where = name === "askHTML" ? "agent" : { pane_id: "w1:p1" };
    assert.doesNotMatch(ctx[name]({ choices: [{ label: "Yes" }] }, where, ""), /data-k="enter"/);
    const fallback = ctx[name]({ choices: [] }, where, "");
    assert.match(fallback, /data-k="enter"/);
    assert.match(fallback, /class="pill approval-mark attn">需要确认 · 类型不明</);
  }
});

test("approval mark uses status tones and escapes its content", () => {
  const { approvalMarkHTML } = loadMarkRenderer();
  assert.match(approvalMarkHTML({ label: "<rm> & sudo", tone: "danger" }), /class="pill approval-mark bad">&lt;rm&gt; &amp; sudo</);
  assert.match(approvalMarkHTML({ label: "Hooks · 全局", tone: "ok" }), /class="pill approval-mark ok">Hooks · 全局</);
  assert.match(approvalMarkHTML({ label: "未知", tone: 'attn" title="extra' }), /attn&quot; title=&quot;extra/);
});

test("Router shows the unknown mark on the existing unreadable-dialog card", () => {
  const pane = "w1:p1";
  const ctx = loadMarkRenderer({
    state: { agents: [{ pane_id: pane, status: "blocked", kind: "claude", cwd: "/project" }] },
    superAsks: new Map([[pane, { a: null, at: Date.now() }]]),
    title: () => "worker", isLocalRouter: () => false, KIND_LABEL: { claude: "Claude" }, tilde: (cwd) => cwd,
    mutedAsksLocal: new Map(),
    loadSuperAsk() {}, approvalMarkHTML: () => "",
    html: "",
  });
  vm.runInContext(`
    const KEYS = { needs: "needs" };
    function push(markup) { html += markup; }
    function renderPendingBar() {}
    ${fragment("    const needs = state.agents.filter", "    renderPendingBar();")}
  `, ctx);
  assert.match(ctx.html, /href="#\/p\/w1%3Ap1"/);
  assert.match(ctx.html, /class="pill approval-mark attn">需要确认 · 类型不明</);
});

for (const box of ["#live", "#super-thread"]) {
  test(`${box} submits the displayed version and refreshes immediately on conflict`, async () => {
    const pane = "w1:p1", calls = [], refreshed = [], notices = [];
    const card = { dataset: { pane, sig: "previous-sig" }, style: {} };
    const btn = { dataset: { choice: "0", label: "Yes" }, closest: () => card, hasAttribute: () => false };
    let click;
    const ctx = vm.createContext({
      $: () => ({ addEventListener: (event, fn) => { if (event === "click") click = fn; } }),
      api: async (path, opts) => {
        calls.push({ path, body: opts.body });
        throw Object.assign(new Error("对话框已变化"), { status: 409 });
      },
      current: pane, view: box === "#live" ? "pane" : "collie", curMode: () => "chat",
      superAsks: new Map(),
      sendKeys: (keys) => calls.push({ keys }),
      paneURL: (id, part) => `/api/panes/${encodeURIComponent(id)}/${part}`,
      sleep: async () => { assert.fail("a conflict should refresh without a delay"); },
      loadSuperAsk: (id, force) => refreshed.push({ pane: id, force }),
      refreshChatAsk: (id) => refreshed.push({ pane: id }),
      toast: (message) => notices.push(message),
      setTimeout,
    });
    vm.runInContext(fragment("  async function answerCard(", "\n  }\n") + "\n  }", ctx);
    const source = fragment(`  $("${box}").addEventListener("click",`, "\n  });\n");
    vm.runInContext(source + "\n  });", ctx);
    await click({ target: { closest: (selector) => selector === "button" ? btn : undefined } });
    assert.deepEqual(JSON.parse(JSON.stringify(calls)), [{
      path: "/api/super/decide", body: { pane, sig: "previous-sig", choice: "Yes" },
    }]);
    assert.deepEqual(refreshed, [box === "#live" ? { pane } : { pane, force: true }]);
    assert.deepEqual(notices, ["对话框已变化"]);
    assert.equal(card.dataset.busy, undefined);
  });
}

test("pruneSuperAsks clears cached dialogs when panes leave blocked state", () => {
  const superAsks = new Map();
  const ctx = vm.createContext({ superAsks });
  vm.runInContext(fragment("  function pruneSuperAsks(", "\n  }\n") + "\n  }", ctx);
  superAsks.set("w1:p1", { at: Date.now(), a: { question: "Allow?", choices: [{ label: "Yes" }] }, sig: "sig-1" });
  superAsks.set("w1:p2", { at: Date.now(), a: { question: "Quiet?", choices: [{ label: "Yes" }] }, sig: "sig-2" });
  superAsks.set("w1:p3", { at: Date.now(), a: { question: "Still blocked", choices: [{ label: "Yes" }] }, sig: "sig-3" });
  superAsks.set("w1:p4", { at: Date.now(), a: { question: "Sending", choices: [{ label: "Yes" }] }, sig: "sig-4", sending: true });

  ctx.pruneSuperAsks([
    { pane_id: "w1:p1", status: "working" },
    { pane_id: "w1:p2", status: "blocked", quiet_ask: true },
    { pane_id: "w1:p3", status: "blocked" },
    { pane_id: "w1:p4", status: "idle" },
  ]);

  assert.equal(superAsks.has("w1:p1"), false);
  assert.equal(superAsks.has("w1:p2"), false);
  assert.equal(superAsks.has("w1:p3"), true);
  assert.equal(superAsks.has("w1:p4"), true);
});

