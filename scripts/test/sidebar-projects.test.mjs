import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import { readFileSync } from "node:fs";

const source = readFileSync(new URL("../../web/app-sidebar-projects.js", import.meta.url), "utf8");

const WORKTREE_RE = /\/(?:\.worktrees|\.claude\/worktrees|\.herdr\/worktrees)\/.+$/;
const repoOf = (p) => String(p || "").replace(WORKTREE_RE, "");

function loadModule(storeSeed = {}, rowsSeed = []) {
  const saved = JSON.parse(JSON.stringify(storeSeed));
  const listeners = {};
  const els = {
    "#side-search-input": { value: "", addEventListener: (type, fn) => { (listeners[type] ||= []).push(fn); }, focus() {} },
    "#side-search-clear": { hidden: true, addEventListener: (type, fn) => { (listeners[type] ||= []).push(fn); } },
    "#side-batch-read": { addEventListener: (type, fn) => { (listeners[type] ||= []).push(fn); } },
    "#side-groups": { addEventListener() {}, contains: () => false },
  };
  const toasts = [], markCalls = [];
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
    ico: (n) => `<svg data-ico="${n}"></svg>`,
    repoOf,
    base: (p) => String(p || "").split("/").filter(Boolean).pop() || "",
    sideAllRows: rowsSeed,
    setMark: async (key, change) => { markCalls.push([key, change]); return { marks: {} }; },
  };
  let register;
  vm.runInNewContext(source, { collieApp: { register: (fn) => { register = fn; } }, globalThis: {} });
  const gen = register(shared);
  const api = gen.next().value;
  gen.next();
  return { api, saved, toasts, markCalls, listeners, els };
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

test("project pin, archive, restore and clear persist as local view preferences", () => {
  const key = "host-a\nrepo";
  const { api, saved } = loadModule();
  assert.equal(api.projectPin(key), false);
  api.toggleProjectPin(key);
  assert.equal(api.projectPin(key), true);
  assert.equal(saved.sideProjects[key].p, true);
  api.toggleProjectArchive(key);
  assert.equal(JSON.stringify(api.archivedProjectKeys()), JSON.stringify([key]));
  // Empty preference entries are pruned instead of leaving tombstones.
  api.restoreProject(key);
  assert.equal(api.projectArchived(key), false);
  assert.equal(api.archivedProjectKeys().length, 0);
  api.toggleProjectArchive(key);
  const other = "host-b\nother";
  api.toggleProjectArchive(other);
  api.clearArchivedProjects();
  assert.equal(api.archivedProjectKeys().length, 0);
  assert.equal(saved.sideProjects[key].p, true);
  api.toggleProjectPin(key);
  assert.equal(saved.sideProjects[key], undefined);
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
