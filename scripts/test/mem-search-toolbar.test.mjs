import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-memory-events-timers.js", import.meta.url), "utf8");

function slice(first, last) {
  const start = source.indexOf(first);
  const end = source.indexOf(last, start + first.length);
  assert.ok(start >= 0 && end > start, `markers not found: ${first} / ${last}`);
  return source.slice(start, end);
}

const esc = (s) =>
  String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
const ico = (name) => `<svg data-ico="${name}"></svg>`;

// The toolbar cluster (memSearch state + toolbar renderer) is a self-contained
// set of declarations; run it in a sandbox with minimal shared stubs.
function toolbarContext() {
  const shared = { ico, esc, $: () => null };
  const ctx = vm.createContext({ shared });
  vm.runInContext(
    slice("  const memSearch = {", "  function memSearchHitHTML(f) {") + "\n//# sourceURL=toolbar-cluster",
    ctx,
  );
  return ctx;
}

test("toolbar starts blank: empty value, hidden clear button and meta", () => {
  const ctx = toolbarContext();
  const html = vm.runInContext("memSearchToolbarHTML()", ctx);
  assert.match(html, /value=""/);
  assert.match(html, /data-mem-search-clear[^>]*\shidden/);
  assert.match(html, /class="mem-search-meta"\s*hidden/);
});

test("toolbar renders the active query: value, visible clear button and meta", () => {
  const ctx = toolbarContext();
  vm.runInContext(`
    memSearch.query = "shop";
    memSearch.totalFiles = 7;
    memSearch.totalHits = 15;
  `, ctx);
  const html = vm.runInContext("memSearchToolbarHTML()", ctx);
  assert.match(html, /value="shop"/);
  const clearBtn = html.match(/<button[^>]*data-mem-search-clear[^>]*>/)[0];
  assert.ok(!/\shidden/.test(clearBtn), "clear button must be visible for an active query");
  const meta = html.match(/<span class="mem-search-meta"[^>]*>([^<]*)<\/span>/)[1];
  assert.ok(meta.includes("7") && meta.includes("15"), `meta should carry counts, got ${meta}`);
});

test("toolbar escapes the query when rebuilding after a full redraw", () => {
  const ctx = toolbarContext();
  vm.runInContext('memSearch.query = \'a"b <c>\';', ctx);
  const html = vm.runInContext("memSearchToolbarHTML()", ctx);
  assert.match(html, /value="a&quot;b &lt;c&gt;"/);
  assert.ok(!html.includes('value="a"b'));
});

test("pending meta is rendered (not hidden) while a search is in flight", () => {
  const ctx = toolbarContext();
  vm.runInContext('memSearch.query = "shop"; memSearch.pending = true;', ctx);
  const html = vm.runInContext("memSearchToolbarHTML()", ctx);
  const metaTag = html.match(/<span class="mem-search-meta"[^>]*>/)[0];
  assert.ok(!/hidden/.test(metaTag), "pending status line must stay visible on redraw");
});

function syncContext(input) {
  const shared = { $: () => input };
  const ctx = vm.createContext({ shared });
  vm.runInContext(
    slice("  function syncMemSearchInput(query) {", "  function setMemSearch(query) {") +
      "\n//# sourceURL=sync-cluster",
    ctx,
  );
  return ctx;
}

test("syncMemSearchInput clears stale input text on programmatic reset", () => {
  const input = { value: "shop" };
  const ctx = syncContext(input);
  vm.runInContext('syncMemSearchInput("")', ctx);
  assert.equal(input.value, "", "clear/hit-click must empty the input");
});

test("syncMemSearchInput is a no-op while the typed value already matches (IME safe)", () => {
  let writes = 0;
  const input = {};
  Object.defineProperty(input, "value", {
    get() {
      return "abc";
    },
    set() {
      writes++;
    },
    configurable: true,
  });
  const ctx = syncContext(input);
  vm.runInContext('syncMemSearchInput("abc")', ctx);
  assert.equal(writes, 0, "matching value must not be rewritten, preserving composition and caret");
});

test("syncMemSearchInput tolerates a not-yet-mounted input", () => {
  const ctx = syncContext(null);
  assert.doesNotThrow(() => vm.runInContext('syncMemSearchInput("shop")', ctx));
});
