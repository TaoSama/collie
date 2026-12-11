import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import { readFileSync } from "node:fs";

const source = readFileSync(new URL("../../web/app-sidebar-projects.js", import.meta.url), "utf8");

const WORKTREE_RE = /\/(?:\.worktrees|\.claude\/worktrees|\.herdr\/worktrees)\/.+$/;
const repoOf = (p) => String(p || "").replace(WORKTREE_RE, "");

function loadModule(storeSeed = {}, rowsSeed = [], visibleSeed) {
  const saved = JSON.parse(JSON.stringify(storeSeed));
  const listeners = {};
  const buttonListeners = {};
  const boxListeners = [];
  const button = (id) => ({
    addEventListener: (type, fn) => {
      (listeners[type] ||= []).push(fn);
      (buttonListeners[id] ||= {})[type] = fn;
    },
  });
  const els = {
    "#side-search-input": { value: "", addEventListener: (type, fn) => { (listeners[type] ||= []).push(fn); }, focus() {} },
    "#side-search-clear": { hidden: true, addEventListener: (type, fn) => { (listeners[type] ||= []).push(fn); } },
    "#side-unread-jump": button("#side-unread-jump"),
    "#menu-mark-all-read": button("#menu-mark-all-read"),
    "#foot-more": { focus: () => focusCalls.push("foot-more") },
    "#side-groups": { addEventListener: (type, fn, capture) => { boxListeners.push({ type, fn, capture: !!capture }); }, contains: () => true },
  };
  const toasts = [], markCalls = [], readRows = [], projectArchives = [], focusCalls = [];
  const shared = {
    store: {
      get: (k, d) => (k in saved ? JSON.parse(JSON.stringify(saved[k])) : d),
      set: (k, v) => { saved[k] = JSON.parse(JSON.stringify(v)); },
    },
    $: (sel) => els[sel],
    esc: (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;"),
    reEsc: (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"),
    renderSessions() {},
    toast: (msg, kind, opts) => toasts.push({ msg, kind, opts }),
    ask: async () => true,
    busy() {},
    archiveProjectSessions: async (name, rows) => { projectArchives.push({ name, rows: [...rows] }); return { results: [] }; },
    ico: (n) => `<svg data-ico="${n}"></svg>`,
    repoOf,
    base: (p) => String(p || "").split("/").filter(Boolean).pop() || "",
    highlightSide: (s) => String(s ?? ""),
    machineName: (id) => id || "local",
    FOLDER_SVG: '<svg class="gico"></svg>',
    rowMatchesQuery: () => true,
    projectLabelMatches: () => true,
    sideAllRows: rowsSeed,
    sideVisibleRows: visibleSeed ?? rowsSeed,
    view: "",
    current: "",
    extCur: "",
    isRowUnread: (r) => !!r?.mark?.unread || (r?.src === "pane" && r?.status === "done"),
    isUnreadJumpTarget: (r) => !!r?.href && (!!r?.mark?.unread || (r?.src === "pane" && r?.status === "done")),
    sideHere: (r) => shared.view === "ext" ? r.id === shared.extCur : shared.view === "pane" && r.id === shared.current,
    // Mirrors the shared seen+mark path; returns the key when an undo exists.
    readRow: async (r) => { readRows.push(r.id); const had = !!r.mark?.unread; if (had) markCalls.push([r.key, { unread: false }]); return had ? r.key : null; },
    setMark: async (key, change) => { markCalls.push([key, change]); return { marks: {} }; },
  };
  let register;
  const fakeI18n = { t: (_key, _vars, fallback) => fallback };
  const location = { hash: "#/collie" };
  vm.runInNewContext(source, { collieApp: { register: (fn) => { register = fn; } }, globalThis: { CollieI18n: fakeI18n }, location });
  const gen = register(shared);
  const api = gen.next().value;
  gen.next();
  shared.projectLabelOf = api.projectLabelOf;
  shared.rowProjectKey = api.rowProjectKey;
  return { api, shared, location, saved, toasts, markCalls, listeners, buttonListeners, els, boxListeners, readRows, projectArchives, focusCalls };
}

test("highlightSide escapes HTML and wraps every matched slice", () => {
  const { api } = loadModule();
  assert.equal(api.highlightSide("<b>repo</b>"), "&lt;b&gt;repo&lt;/b&gt;");
  api.sideQuery = "repo";
  assert.equal(api.highlightSide("My Repo thing"), 'My <mark class="side-mark">Repo</mark> thing');
  api.sideQuery = "repo <x>";
  const html = api.highlightSide("repo <x> twice repo <x>");
  assert.equal(html.match(/<mark class="side-mark">/g)?.length, 4);
  assert.doesNotMatch(html, /<x>/);
});

test("rowMatchesQuery requires every term across name, sub and cwd", () => {
  const { api } = loadModule();
  const row = { name: "订单重试", presentation: { sub: "codex · shop-api" }, cwd: "/home/dev/shop-api" };
  api.sideQuery = "订单 shop";
  assert.equal(api.rowMatchesQuery(row), true);
  api.sideQuery = "订单 billing";
  assert.equal(api.rowMatchesQuery(row), false);
  api.sideQuery = "  ";
  assert.equal(api.rowMatchesQuery(row), true);
});

test("project keys, labels and derived detection follow the worktree repository", () => {
  const { api } = loadModule();
  const root = { machine: "host-a", cwd: "/work/repo" };
  const derived = { machine: "host-a", cwd: "/work/repo/.claude/worktrees/task-1" };
  assert.equal(api.isDerivedRow(root), false);
  assert.equal(api.isDerivedRow(derived), true);
  assert.equal(api.projectLabelOf(derived), "repo");
  assert.equal(api.rowProjectKey(derived), "host-a\nrepo");
  assert.equal(api.rowProjectKey(root), "host-a\nrepo");
});

test("project pin persists as the only local project preference", () => {
  const key = "host-a\nrepo";
  const { api, saved } = loadModule();
  assert.equal(api.projectPin(key), false);
  api.toggleProjectPin(key);
  assert.equal(api.projectPin(key), true);
  assert.deepEqual(saved.sideProjects[key], { p: true });
  api.toggleProjectPin(key);
  assert.equal(saved.sideProjects[key], undefined);
});

test("project archive submits every session with the same machine and repository", async () => {
  const rows = [
    { machine: "host-a", cwd: "/work/repo", key: "root", session: "s-root", name: "root" },
    { machine: "host-a", cwd: "/work/repo/.claude/worktrees/topic", key: "derived", session: "s-derived", name: "derived" },
    { machine: "host-a", cwd: "/work/repo", key: "pinned", session: "s-pinned", name: "pinned", pinned: true },
    { machine: "host-a", cwd: "/work/other", key: "other", session: "s-other", name: "other" },
    { machine: "host-b", cwd: "/work/repo", key: "remote", session: "s-remote", name: "remote" },
  ];
  const { api, saved, projectArchives } = loadModule({}, rows);
  await api.archiveProject("host-a\nrepo");
  assert.equal(projectArchives.length, 1);
  assert.equal(projectArchives[0].name, "repo");
  assert.deepEqual(projectArchives[0].rows.map((r) => r.key), ["root", "derived", "pinned"]);
  assert.equal(saved.sideProjects, undefined, "project archive must not write a project archive flag");
});

test("derived groups stay collapsed until explicitly opened, per project key", () => {
  const key = "host-a\nrepo";
  const { api, saved } = loadModule();
  assert.equal(api.derivedOpen(key), false);
  api.setDerivedOpen(key, true);
  assert.equal(api.derivedOpen(key), true);
  assert.equal(saved.sideDerivedOpen[key], true);
  api.setDerivedOpen(key, false);
  assert.equal(saved.sideDerivedOpen[key], undefined);
});

test("unread jump picks the next navigable row and wraps after the current one", () => {
  const rows = [
    { id: "a", href: "#/p/a", mark: { unread: true } },
    { id: "b", href: "#/p/b", mark: {} },
    { id: "c", href: "#/p/c", src: "pane", status: "done", mark: {} },
    { id: "orphan", mark: { unread: true } },
    { id: "d", href: "#/x/d", mark: { unread: true } },
  ];
  const { api } = loadModule({}, rows);
  assert.equal(api.pickNextUnreadRow(rows, 0).id, "c");
  assert.equal(api.pickNextUnreadRow(rows, 2).id, "d");
  assert.equal(api.pickNextUnreadRow(rows, 4).id, "a");
  assert.equal(api.pickNextUnreadRow(rows, -1).id, "a");
  assert.equal(api.pickNextUnreadRow([{ id: "orphan", mark: { unread: true } }], 0), null);
});

test("jumpToNextUnread follows pane and external routes and reports an empty scope", () => {
  const rows = [
    { id: "a", href: "#/p/a", mark: { unread: true } },
    { id: "b", href: "#/x/b", mark: { unread: true } },
  ];
  const { api, shared, location, toasts } = loadModule({}, rows);
  shared.view = "pane";
  shared.current = "a";
  assert.equal(api.jumpToNextUnread().id, "b");
  assert.equal(location.hash, "#/x/b");
  shared.view = "ext";
  shared.extCur = "b";
  assert.equal(api.jumpToNextUnread().id, "a");
  assert.equal(location.hash, "#/p/a");
  shared.sideVisibleRows = [];
  assert.equal(api.jumpToNextUnread(), null);
  assert.equal(toasts.at(-1).msg, "当前无未读会话");
});

test("the More menu entry runs the same scoped mark-all-read action", async () => {
  const rows = [
    { id: "a", key: "ka", href: "#/p/a", mark: { unread: true } },
    { id: "b", key: "kb", href: "#/p/b", mark: { unread: true } },
  ];
  const { buttonListeners, readRows, focusCalls } = loadModule({}, rows);
  await buttonListeners["#menu-mark-all-read"].click();
  assert.deepEqual(readRows, ["a", "b"]);
  assert.deepEqual(focusCalls, ["foot-more"]);
});

test("markAllRead with no unread rows explains itself without calling the API", () => {
  const { api, markCalls, toasts } = loadModule();
  api.markAllRead();
  assert.equal(markCalls.length, 0);
  assert.equal(toasts[0].msg, "当前无未读会话");
});

test("markAllRead clears every unread mark and the toast action restores them", async () => {
  const rows = [
    { key: "k1", mark: { unread: true } },
    { key: "k2", mark: { unread: true } },
    { key: "k3", mark: { unread: false } },
    { key: "", mark: { unread: true } },
  ];
  const { api, markCalls, toasts } = loadModule({}, rows);
  await api.markAllRead();
  assert.equal(JSON.stringify(markCalls), JSON.stringify([["k1", { unread: false }], ["k2", { unread: false }]]));
  assert.match(toasts[0].msg, /已将 2 个未读会话标为已读/);
  await toasts[0].opts.action.onClick();
  assert.equal(JSON.stringify(markCalls.slice(2)), JSON.stringify([["k1", { unread: true }], ["k2", { unread: true }]]));
});

test("P1-1: a native done pane without an unread mark still counts as unread", () => {
  const { api } = loadModule();
  assert.equal(api.isRowUnread({ src: "pane", status: "done", mark: {} }), true);
  assert.equal(api.isRowUnread({ src: "pane", status: "idle", mark: {} }), false);
  assert.equal(api.isRowUnread({ src: "ext", mark: { unread: true } }), true);
  assert.equal(api.isRowUnread({ src: "ext", mark: {} }), false);
});

test("P1-1: batch read reaches a done-only pane and a marked row, scoped to visible rows", async () => {
  const rows = [
    { id: "done-pane", src: "pane", status: "done", mark: {} },
    { id: "marked", key: "k2", mark: { unread: true } },
    { id: "hidden", key: "k3", mark: { unread: true } },
  ];
  const { api, readRows, markCalls, toasts } = loadModule({}, rows, rows.slice(0, 2));
  await api.markAllRead();
  assert.equal(JSON.stringify(readRows), JSON.stringify(["done-pane", "marked"]));
  // The done-only pane offers no undo (native seen cannot be reversed); the marked row does.
  assert.equal(markCalls.length, 1);
  assert.match(toasts[0].msg, /2/);
});

test("r3 P1: a native-only batch exposes no undo action because seen cannot be reversed", async () => {
  const rows = [
    { id: "done-1", src: "pane", status: "done", mark: {} },
    { id: "done-2", src: "pane", status: "done", mark: {} },
  ];
  const { api, readRows, toasts } = loadModule({}, rows);
  await api.markAllRead();
  assert.deepEqual(readRows, ["done-1", "done-2"]);
  assert.equal(toasts[0].opts, undefined, "native seen has no restorable mark, so no Undo may be offered");
});

test("r3 P1: a mixed batch still offers undo that restores only the explicit marks", async () => {
  const rows = [
    { id: "done-pane", src: "pane", status: "done", mark: {} },
    { id: "marked", key: "k2", mark: { unread: true } },
  ];
  const { api, markCalls, toasts } = loadModule({}, rows);
  await api.markAllRead();
  assert.ok(toasts[0].opts?.action, "an undo must exist when at least one mark is restorable");
  const before = markCalls.length;
  await toasts[0].opts.action.onClick();
  // Only the explicit mark is restored; the native pane has nothing to restore.
  assert.equal(markCalls.length, before + 1);
  assert.equal(JSON.stringify(markCalls.at(-1)), JSON.stringify(["k2", { unread: true }]));
});

test("P1-2: the derived-group toggle listener is registered in the capture phase", () => {
  const { boxListeners } = loadModule();
  const toggle = boxListeners.find((l) => l.type === "toggle");
  assert.ok(toggle, "no toggle listener registered");
  assert.equal(toggle.capture, true, "toggle must use capture because the event does not bubble");
});

test("P1-2: a captured derived toggle persists the open state by project key", () => {
  const { api, boxListeners, saved } = loadModule();
  const toggle = boxListeners.find((l) => l.type === "toggle");
  const det = { dataset: { derived: "host\nrepo" }, open: true };
  toggle.fn({ target: { closest: () => det } });
  assert.equal(saved.sideDerivedOpen["host\nrepo"], true);
  assert.equal(api.derivedOpen("host\nrepo"), true);
  det.open = false;
  toggle.fn({ target: { closest: () => det } });
  assert.equal(saved.sideDerivedOpen["host\nrepo"], undefined);
});

test("P1-5: composition state gates query commits until compositionend", () => {
  const { api, listeners, els } = loadModule();
  const input = els["#side-search-input"];
  assert.equal(api.isSideComposing(), false);
  listeners.compositionstart[0]();
  assert.equal(api.isSideComposing(), true);
  // Input events while composing must not change the committed query.
  input.value = "nihao";
  listeners.input[0]({ isComposing: true });
  assert.equal(api.sideQuery, "");
  listeners.compositionend[0]();
  assert.equal(api.isSideComposing(), false);
  assert.equal(api.sideQuery, "nihao");
});

test("P1-3: the renderer keeps a collapse/show-less entry whenever history overflows", () => {
  const { api } = loadModule();
  const g = { key: "\nrepo", label: "repo", rows: [], rootRows: [], derivedRows: [], pinned: false };
  const many = Array.from({ length: 11 }, (_, i) => ({ id: "r" + i, html: "<a></a>", rank: 9 }));
  g.rows = many; g.rootRows = many;
  const ctx = { query: "", rows: many, sideFold: {}, endedRank: 9, extAll: false, recentN: 8 };
  assert.match(api.renderProjectGroup(g, ctx), /data-act="ext-more"/);
  // With everything expanded, the same overflow still renders a show-less action.
  const ctxExpanded = { ...ctx, extAll: true };
  const html = api.renderProjectGroup(g, ctxExpanded);
  assert.match(html, /data-act="ext-more"/);
  assert.match(html, /Show less|收起/);
});

test("P1-4: a folded project is forced open during a search when it still has matches", () => {
  const { api } = loadModule();
  const rows = [{ id: "r1", html: "<a></a>", machine: "", cwd: "/repo" }];
  const g = { key: "\nrepo", label: "repo", rows, rootRows: rows, derivedRows: [], pinned: false };
  const folded = { "p:\nrepo": true };
  const closed = api.renderProjectGroup(g, { query: "", rows, sideFold: folded, endedRank: 9, extAll: false, recentN: 8 });
  assert.doesNotMatch(closed, /\bopen\b/);
  const searched = api.renderProjectGroup(g, { query: "repo", rows, sideFold: folded, endedRank: 9, extAll: false, recentN: 8 });
  assert.match(searched, /\bopen\b/);
});

test("sidebar search input keeps no border, outline or focus shadow so only the field shows one bubble", () => {
  const css = readFileSync(new URL("../../web/app-sidebar-projects.css", import.meta.url), "utf8");
  const rule = css.match(/\.side-search-field input\s*\{([^}]*)\}/);
  assert.ok(rule, ".side-search-field input rule must exist");
  assert.match(rule[1], /border:\s*0/);
  assert.match(rule[1], /outline:\s*0/);
  // A :focus-scoped reset beats the global input focus ring on specificity.
  assert.match(css, /\.side-search-field input:focus\s*\{\s*box-shadow:\s*none/);
  // The wrapping field still owns the visible focus state.
  assert.match(css, /\.side-search-field:focus-within\s*\{[^}]*box-shadow:\s*var\(--sel-ring\)/);
});
