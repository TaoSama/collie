import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");

const enValues = new Map();
const zhValues = new Map();
function makeI18n() {
  return {
    add(dict) {
      for (const [k, [zh, en]] of Object.entries(dict)) {
        zhValues.set(k, zh);
        enValues.set(k, en);
      }
    },
    t(key) { return enValues.get(key) ?? key; },
    isEn: () => true,
    applyDOM() {},
  };
}

function harness(sup = { kb: true, kb_status: "on" }) {
  const calls = [];
  const clickHandlers = [];
  const hosts = {};
  const makeEl = (id) => hosts[id] ||= {
    id, innerHTML: "", hidden: false, dataset: {}, textContent: "",
    setAttribute(k, v) { this[k] = String(v); },
    getAttribute(k) { return this[k] ?? null; },
  };
  const shared = {
    sup,
    view: "kb",
    esc: String,
    ico: (name) => `<i data-ico="${name}"></i>`,
    $: (sel) => (sel === "#nav-kb" ? makeEl("nav") : makeEl(sel.replace(/[#.]/g, ""))),
    api: async (path, opts) => { calls.push([path, opts]); return {}; },
    toast() {},
    ask: async () => {
      askCalls.push("ask");
      return true;
    },
    location: { hash: "#/kb" },
    renderKBRules: async () => "<div>rules</div>",
  };
  const askCalls = [];
  const sandbox = {
    collieApp: { register: (fn) => { module_ = fn; } },
    document: { addEventListener: (_, h) => clickHandlers.push(h) },
    globalThis: {},
    location: shared.location,
    window: { confirm: () => true },
  };
  let module_;
  sandbox.globalThis.CollieI18n = makeI18n();
  vm.runInNewContext(readWeb("i18n-kb.js"), sandbox);
  vm.runInNewContext(readWeb("app-kb.js"), sandbox);
  const gen = module_(shared);
  Object.defineProperties(shared, Object.getOwnPropertyDescriptors(gen.next().value));
  gen.next();
  return { shared, calls, clickHandlers, hosts, askCalls, click: (ev) => Promise.all(clickHandlers.map((h) => h(ev))) };
}

function cjkCount(s) {
  return (s.match(/[一-鿿]/g) || []).length;
}

test("English KB i18n values contain no CJK and cover every UI string", () => {
  harness();
  for (const [key, en] of enValues) {
    assert.equal(cjkCount(en), 0, `English value for ${key} leaks CJK: ${en}`);
  }
  for (const key of ["kb.privateOnly", "kb.staleFlag", "kb.detailPlaceholder", "kb.noSources", "kb.tabTrash"]) {
    assert.ok(enValues.has(key), `missing i18n key ${key}`);
  }
  // The forbidden daily-review surface is gone from the message catalog.
  for (const key of enValues.keys()) assert.ok(!key.includes("review"), "review entry must be removed");
});

test("KB tabs expose trash instead of the forbidden daily-review entry", async () => {
  const { shared, hosts } = harness();
  shared.api = async (path) => {
    if (path === "/api/kb/overview") return { projects: 1, topics: 2, fading: 0 };
    if (path === "/api/kb/entries") return { entries: [] };
    return {};
  };
  await shared.openKB("");
  const header = hosts["v-kb"].innerHTML;
  assert.match(header, /#\/kb\/trash/);
  assert.doesNotMatch(header, /#\/kb\/review/);
});

test("English library view renders no hard-coded Chinese on flags and placeholders", async () => {
  const { shared, hosts } = harness();
  shared.api = async (path) => {
    if (path === "/api/kb/overview") return { projects: 1, topics: 1, fading: 1 };
    if (path === "/api/kb/entries") {
      return { entries: [{ object_id: "o1", kind: "topic", title: "T", private: true, status: "fading" }] };
    }
    return {};
  };
  await shared.openKB("");
  const html = hosts["kb-body"].innerHTML;
  assert.match(html, /Private/);
  assert.match(html, /Stale/);
  assert.equal(cjkCount(html), 0, "non-data UI text must be fully localized");
});

test("the retry button posts to the dedicated retry endpoint and refreshes", async () => {
  const { shared, calls, click } = harness();
  const reloads = [];
  shared.invalidateSuperSettings = () => reloads.push("invalidate");
  shared.loadAuto = () => reloads.push("load");
  const card = shared.kbSettingsCardHTML({ settings: { enabled: true, version: 1 }, status: "error" });
  assert.match(card, /id="kb-retry"/);
  const button = { id: "kb-retry", disabled: false, closest: (sel) => (sel === "button" ? button : null) };
  await click({ target: button, preventDefault() {} });
  assert.ok(calls.some(([p, o]) => p === "/api/super/kb/retry" && o?.body), "retry must POST to the endpoint");
  assert.deepEqual(reloads, ["invalidate", "load"]);
});

test("the map view consumes the full node snapshot from the tree endpoint", async () => {
  const { shared, hosts } = harness();
  shared.api = async (path) => {
    if (path === "/api/kb/tree") {
      return { tree: { root: ["child"] }, nodes: [
        { id: "root", kind: "project", title: "Root", parent_id: "" },
        { id: "child", kind: "topic", title: "Child", parent_id: "root" },
      ] };
    }
    return {};
  };
  await shared.openKB("map");
  const html = hosts["kb-body"].innerHTML;
  assert.match(html, /Root/);
  assert.match(html, /Child/);
});

test("a node whose parent is outside the snapshot is still rendered as a root", async () => {
  const { shared, hosts } = harness();
  shared.api = async (path) => {
    if (path === "/api/kb/tree") {
      // The parent was trashed and is absent from nodes; the child must not vanish.
      return { tree: { "trashed-parent": ["orphan"] }, nodes: [
        { id: "orphan", kind: "topic", title: "Orphan", parent_id: "trashed-parent" },
      ] };
    }
    return {};
  };
  await shared.openKB("map");
  assert.match(hosts["kb-body"].innerHTML, /Orphan/);
});

test("the library uses a localized colon rather than a hard-coded full-width one", async () => {
  const { shared, hosts } = harness();
  shared.api = async (path) => {
    if (path === "/api/kb/overview") return { projects: 1, topics: 0, fading: 0 };
    if (path === "/api/kb/entries") {
      return { entries: [{ object_id: "o1", kind: "project", title: "T", status: "active" }] };
    }
    return {};
  };
  await shared.openKB("");
  assert.doesNotMatch(hosts["kb-body"].innerHTML, /：/);
  assert.match(hosts["kb-body"].innerHTML, /Last organized/);
});

test("the trash view lists trashed entries and restores through the in-app modal", async () => {
  const { shared, hosts, calls, click, askCalls } = harness();
  shared.api = async (path, opts) => {
    if (path === "/api/kb/trash") return { entries: [{ object_id: "gone", kind: "topic", title: "Gone" }] };
    calls.push([path, opts]);
    return { ok: true };
  };
  await shared.openKB("trash");
  assert.match(hosts["kb-body"].innerHTML, /Gone/);
  const restore = { dataset: { kbRestore: "gone" }, disabled: false, closest: (sel) => (sel === "button" ? restore : null) };
  await click({ target: restore, preventDefault() {} });
  assert.ok(askCalls.length > 0, "restore must confirm through the in-app ask modal, not window.confirm");
  assert.ok(calls.some(([p, o]) => p === "/api/kb/trash/restore" && o.body.object_id === "gone"));
});

test("the empty library state uses the localized colon", async () => {
  const { shared, hosts } = harness();
  shared.api = async (path) => {
    if (path === "/api/kb/overview") return { projects: 0, topics: 0, fading: 0 };
    if (path === "/api/kb/entries") return { entries: [] };
    return {};
  };
  await shared.openKB("");
  const html = hosts["kb-body"].innerHTML;
  assert.doesNotMatch(html, /：/);
  assert.match(html, /Last organized: —/);
});

test("a raw entry exposes promotion actions that post to the promote endpoint", async () => {
  const { shared, hosts, calls, click } = harness();
  shared.api = async (path, opts) => {
    calls.push([path, opts]);
    if (path === "/api/kb/entries/raw-1" || path === "/api/kb/entries/topic-derived") {
      const id = path.endsWith("topic-derived") ? "topic-derived" : "raw-1";
      return { entry: { object_id: id, kind: "doc", title: "Raw", revision: 1, private: true }, provenance: [] };
    }
    if (path === "/api/kb/overview") return { projects: 1, topics: 1, fading: 0 };
    if (path === "/api/kb/entries") return { entries: [] };
    return { ok: true, entry: { object_id: "topic-derived", kind: "topic" } };
  };
  await shared.openEntryDetail("raw-1");
  const html = hosts["kb-entry-detail"].innerHTML;
  assert.match(html, /data-kb-promote-kind="topic"/);
  assert.match(html, /data-kb-promote-kind="project"/);
  assert.match(html, /data-kb-promote-kind="person"/);
  // Raw material must not show the public-index visibility switch.
  assert.doesNotMatch(html, /data-kb-visibility/);
  const promote = {
    dataset: { kbPromote: "raw-1", kbPromoteKind: "topic" },
    disabled: false,
    closest: (sel) => (sel === "button" ? promote : null),
  };
  await click({ target: promote, preventDefault() {} });
  assert.ok(calls.some(([p, o]) => p === "/api/kb/entries/promote"
    && o.body.object_id === "raw-1" && o.body.kind === "topic"));
  // The library list and overview counts must be re-fetched, and the freshly
  // created derived entry's detail must be opened rather than the raw source.
  assert.ok(calls.some(([p]) => p === "/api/kb/entries" && calls.indexOf(calls.find(([x]) => x === "/api/kb/entries/promote")) < calls.lastIndexOf(calls.find(([x]) => x === "/api/kb/entries"))),
    "promotion must refresh the library list after the POST");
  assert.ok(calls.some(([p]) => p === "/api/kb/overview"), "promotion must refresh overview counts");
  assert.ok(calls.some(([p]) => p === "/api/kb/entries/topic-derived"), "promotion must open the new derived entry detail");
});

test("a derived entry exposes the visibility switch but no promotion actions", async () => {
  const { shared, hosts, calls, click } = harness();
  shared.api = async (path, opts) => {
    calls.push([path, opts]);
    if (path === "/api/kb/entries/topic-1") {
      return { entry: { object_id: "topic-1", kind: "topic", title: "T", revision: 2, private: true }, provenance: [] };
    }
    if (path === "/api/kb/overview") return { projects: 1, topics: 0, fading: 0 };
    if (path === "/api/kb/entries") return { entries: [] };
    return { ok: true };
  };
  await shared.openEntryDetail("topic-1");
  const html = hosts["kb-entry-detail"].innerHTML;
  assert.match(html, /data-kb-visibility="topic-1"/);
  assert.doesNotMatch(html, /data-kb-promote/);
  const toggle = {
    dataset: { kbVisibility: "topic-1", kbPrivate: "false" },
    disabled: false,
    closest: (sel) => (sel === "button" ? toggle : null),
  };
  await click({ target: toggle, preventDefault() {} });
  const privateCall = calls.findIndex(([p]) => p === "/api/kb/entries/private");
  assert.ok(privateCall >= 0 && calls.some(([p, o]) => p === "/api/kb/entries/private"
    && o.body.object_id === "topic-1" && o.body.private === false));
  // The list (with its Private flag) must be re-fetched after the toggle and
  // the same entry's detail reopened.
  assert.ok(calls.some(([p], i) => p === "/api/kb/entries" && i > privateCall),
    "visibility change must refresh the library list");
  assert.ok(calls.some(([p], i) => p === "/api/kb/entries/topic-1" && i > privateCall),
    "visibility change must reopen the entry detail");
});
