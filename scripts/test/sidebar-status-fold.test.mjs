import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");

function sliceBetween(startMarker, endMarker) {
  const start = app.indexOf(startMarker);
  assert.notEqual(start, -1, `missing start marker: ${startMarker}`);
  const end = app.indexOf(endMarker, start);
  assert.notEqual(end, -1, `missing end marker: ${endMarker}`);
  return app.slice(start, end);
}

const groupsCode = sliceBetween("  const RECENT_N = 8;", "  function sideRows() {");
const sideGroupsCode = sliceBetween("  function sideGroups(", "  const sideHere =");
const renderCode = sliceBetween("  function renderSessions() {", "  // Look up the open session again");
const clickCode = sliceBetween('  $(".side-scroll").addEventListener("click",', "  // ───────────────────────────── the app's own confirm");

function createSidebarFixture(initialStore = {}) {
  const saved = { ...initialStore };
  const elements = {
    "#side-groups": { _html: "", innerHTML: "" },
    "#side-view": { _html: "", innerHTML: "" },
    "#side-only": { _html: "", innerHTML: "", hidden: false },
  };
  let clickHandler = null;
  const rows = [
    { id: "p1", kind: "codex", bucket: "done", rank: 3, t: 30, machine: "", cwd: "/repo/a", html: "<li>cx-done</li>" },
    { id: "p2", kind: "codex", bucket: "going", rank: 0, t: 20, machine: "", cwd: "/repo/a", html: "<li>cx-going</li>" },
    { id: "p3", kind: "claude", bucket: "done", rank: 3, t: 10, machine: "", cwd: "/repo/b", html: "<li>cl-done</li>" },
    { id: "p4", kind: "", bucket: "term", rank: 4, t: 5, machine: "", cwd: "/repo/a", term: "zsh", html: "<li>term-1</li>" },
  ];

  const runtime = vm.runInNewContext([
    groupsCode,
    sideGroupsCode,
    "function readOnOpen() {}",
    "function loadVisibleLifecycle() {}",
    "function sideRows() { return mockRows; }",
    renderCode,
    clickCode,
    "({ renderSessions, getState: () => ({ sideView, sideKind, sideFold: { ...sideFold } }) })",
  ].join("\n"), {
    mockRows: rows,
    AGENT_KINDS: [["claude", "Claude"], ["codex", "Codex"], ["agy", "Antigravity"]],
    store: {
      get: (k, d) => (k in saved ? JSON.parse(JSON.stringify(saved[k])) : d),
      set: (k, v) => { saved[k] = JSON.parse(JSON.stringify(v)); },
    },
    state: { agents: [], shells: [], machines: [] },
    ext: [],
    localState: { ok: true },
    localShareStateReady: true,
    localExtReady: true,
    draftSources: "",
    missingSince: new Map(),
    draftMissingFromLists: () => false,
    scheduleDraftPrune: () => {},
    rememberShareTargets: () => {},
    sharePicker: { refresh() {} },
    view: "collie",
    extCur: "",
    sideByRow: new Map(),
    machineName: (id) => id,
    base: (p) => p.split("/").filter(Boolean).pop() || "",
    tilde: (p) => p,
    esc: (s) => String(s ?? ""),
    $: (sel) => {
      if (sel === ".side-scroll") {
        return { addEventListener: (_type, fn) => { clickHandler = fn; } };
      }
      return elements[sel];
    },
  });

  function parseDetails() {
    const html = elements["#side-groups"].innerHTML;
    const out = {};
    const re = /<details\b[^>]*data-fold="([^"]+)"[^>]*data-dflt="([01])"([^>]*)>/g;
    for (const m of html.matchAll(re)) {
      out[m[1]] = { dflt: m[2], open: /\bopen\b/.test(m[3]) };
    }
    return out;
  }

  function clickView(v) {
    clickHandler({
      preventDefault() {},
      target: { closest: (sel) => (sel === "[data-view]" ? { dataset: { view: v } } : null) },
    });
  }

  function clickKind(k) {
    clickHandler({
      preventDefault() {},
      target: { closest: (sel) => (sel === "[data-kind]" ? { dataset: { kind: k } } : null) },
    });
  }

  function clickGroupSummary(foldKey) {
    const info = parseDetails()[foldKey];
    assert.ok(info, `group ${foldKey} not rendered`);
    let prevented = false;
    const det = { open: info.open, dataset: { fold: foldKey, dflt: info.dflt } };
    clickHandler({
      preventDefault() { prevented = true; },
      target: { closest: (sel) => (sel === "summary" ? { parentElement: det } : null) },
    });
    assert.equal(prevented, true);
  }

  return { ...runtime, parseDetails, clickView, clickKind, clickGroupSummary, saved };
}

test("status groups stay collapsible when a CLI kind filter is active", () => {
  const f = createSidebarFixture({ sideView: "status", sideKind: "" });
  f.renderSessions();
  assert.equal(f.parseDetails()["status:done"].open, true);
  assert.equal(f.parseDetails()["status:going"].open, true);

  // Select Codex filter under 状态 view
  f.clickKind("codex");
  assert.equal(f.getState().sideView, "status");
  assert.equal(f.getState().sideKind, "codex");
  assert.equal(f.parseDetails()["status:done"].open, true);

  // Collapse 完成未看 while Codex filter is active
  f.clickGroupSummary("status:done");
  assert.equal(f.parseDetails()["status:done"].open, false);
  assert.equal(f.saved.sideFold["status:done"], true);

  // Collapse 进行中 as well
  f.clickGroupSummary("status:going");
  assert.equal(f.parseDetails()["status:going"].open, false);
  assert.equal(f.saved.sideFold["status:going"], true);

  // Expand 完成未看 back
  f.clickGroupSummary("status:done");
  assert.equal(f.parseDetails()["status:done"].open, true);
  assert.equal("status:done" in f.saved.sideFold, false);
});

test("terminal status group defaults folded overall, opens when filtered to term, and still folds on click", () => {
  const f = createSidebarFixture({ sideView: "status", sideKind: "" });
  f.renderSessions();
  assert.equal(f.parseDetails()["status:term"].open, false);

  f.clickKind("term");
  assert.equal(f.parseDetails()["status:term"].open, true);

  f.clickGroupSummary("status:term");
  assert.equal(f.parseDetails()["status:term"].open, false);

  f.clickGroupSummary("status:term");
  assert.equal(f.parseDetails()["status:term"].open, true);
});
