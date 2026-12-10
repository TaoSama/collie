import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-changelog.js", import.meta.url), "utf8");
const flush = async () => {
  await new Promise((resolve) => setImmediate(resolve));
  await new Promise((resolve) => setImmediate(resolve));
};
const deferred = () => {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
};
const escapeHTML = (value) => String(value).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
const release = (tag, overrides = {}) => ({
  tag,
  body: `## 新功能\n\n- ${tag} 功能`,
  published_at: "2026-12-10T13:48:33Z",
  url: `https://github.com/TaoSama/duomu/releases/tag/${tag}`,
  ...overrides,
});

function fixture(handler) {
  const body = {
    innerHTML: "", scrollTop: 0, listeners: {},
    addEventListener(type, fn) { this.listeners[type] = fn; },
    contains: () => true,
  };
  const version = { textContent: "", hidden: true };
  const calls = [], logs = [], focused = [];
  const focusTarget = (selector) => ({ focus: (options) => focused.push({ selector, options }) });
  body.querySelector = (selector) => {
    const action = selector.match(/data-changelog-act="(\w+)"/)?.[1];
    if (action && !body.innerHTML.includes(`data-changelog-act="${action}"`)) return null;
    if (selector === ".changelog-state" && !body.innerHTML.includes(selector.slice(1))) return null;
    return focusTarget(selector);
  };
  body.querySelectorAll = (selector) => {
    const count = body.innerHTML.split('class="changelog-release"').length - 1;
    return Array.from({ length: count }, (_, index) => focusTarget(`${selector}:${index}`));
  };
  const shared = {
    $: (selector) => selector === "#changelog-body" ? body : version,
    esc: escapeHTML,
    tx: (_key, zh, vars) => zh.replace(/\{(\w+)\}/g, (_, key) => vars?.[key] ?? ""),
    fullTime: (value) => `TIME ${value}`,
    createRenderer: (options) => {
      assert.equal(options.externalContent, true);
      return (text) => `<p>${escapeHTML(text)}</p>`;
    },
    restoreSimpleScroll: (el, snap) => { el.scrollTop = snap.atBottom ? 9999 : snap.scrollTop; },
    busy: (button, on) => { button.busy = on; },
    api: async (path, options) => {
      calls.push({ path, options });
      return handler(path, options);
    },
  };
  let bindings;
  const context = {
    collieApp: {
      register(init) {
        const iterator = init(shared);
        bindings = iterator.next().value;
        iterator.next();
      },
    },
    URL,
    AbortController,
    console: { warn: (...args) => logs.push(args), error: (...args) => logs.push(args) },
  };
  vm.runInNewContext(source, context);
  return {
    body, version, calls, logs, focused, ...bindings,
    click(action) {
      const button = { dataset: { changelogAct: action }, disabled: false, busy: false };
      return body.listeners.click({ target: { closest: () => button } });
    },
  };
}

test("renders releases, current version and safe external links without refetching on redraw", async () => {
  const app = fixture(async (path) => path === "/api/version"
    ? { version: "v2026.1210.9" }
    : { items: [release("v2"), release("v1", { url: "javascript:alert(1)", body: "<img src=x onerror=alert(1)>" })], has_more: false });
  app.renderChangelog({ scrollTop: 42, atBottom: false });
  await flush();
  assert.match(app.body.innerHTML, /v2/);
  assert.match(app.body.innerHTML, /<section class="changelog-list"/);
  assert.doesNotMatch(app.body.innerHTML, /<main\b/);
  assert.match(app.body.innerHTML, /target="_blank" rel="noopener noreferrer"/);
  assert.doesNotMatch(app.body.innerHTML, /javascript:|<img src=x/);
  assert.match(app.body.innerHTML, /&lt;img src=x/);
  assert.equal(app.body.scrollTop, 42);
  assert.equal(app.version.textContent, "当前版本 v2026.1210.9");
  assert.equal(app.version.hidden, false);
  assert.equal(app.calls.length, 2);
  app.renderChangelog();
  assert.equal(app.calls.length, 2);
});

test("version failure does not block or hide readable releases", async () => {
  const version = deferred();
  const app = fixture(async (path) => {
    if (path === "/api/version") return version.promise;
    return { items: [release("v2")], has_more: false };
  });
  app.renderChangelog();
  await flush();
  assert.match(app.body.innerHTML, /v2/);
  assert.doesNotMatch(app.body.innerHTML, /暂时无法读取发布记录/);
  assert.equal(app.version.hidden, true);
  version.reject(new Error("version unavailable"));
  await flush();
  assert.equal(app.logs.length, 1);
});

test("leaving aborts a version request that outlives the releases response", async () => {
  const version = deferred();
  const app = fixture(async (path) => {
    if (path === "/api/version") return version.promise;
    return { items: [release("v2")], has_more: false };
  });
  app.renderChangelog();
  await flush();
  assert.match(app.body.innerHTML, /v2/);
  const versionSignal = app.calls.find((call) => call.path === "/api/version")?.options.signal;
  assert.equal(versionSignal.aborted, false);
  app.closeChangelog();
  assert.equal(versionSignal.aborted, true);
  version.resolve({ version: "late-version" });
  await flush();
  assert.equal(app.version.hidden, true);
  assert.doesNotMatch(app.version.textContent, /late-version/);
});

test("pagination appends older releases and removes the button at the end", async () => {
  const app = fixture(async (path) => {
    if (path === "/api/version") return { version: "v2" };
    return path.endsWith("page=2")
      ? { items: [release("v1")], has_more: false }
      : { items: [release("v2")], has_more: true };
  });
  app.renderChangelog();
  await flush();
  assert.match(app.body.innerHTML, /data-changelog-act="more"/);
  await app.click("more");
  assert.match(app.body.innerHTML, /v2/);
  assert.match(app.body.innerHTML, /v1/);
  assert.doesNotMatch(app.body.innerHTML, /data-changelog-act="more"/);
  assert.equal(app.focused.at(-1).selector, ".changelog-release:1");
  assert.equal(app.focused.at(-1).options.preventScroll, true);
});

test("initial failure offers retry and an empty response has an empty state", async () => {
  let fail = true;
  const app = fixture(async (path) => {
    if (path === "/api/version") return { version: "v2" };
    if (fail) throw new Error("upstream unavailable");
    return { items: [], has_more: false };
  });
  app.renderChangelog();
  await flush();
  assert.match(app.body.innerHTML, /暂时无法读取发布记录/);
  assert.match(app.body.innerHTML, /data-changelog-act="retry"/);
  fail = false;
  await app.click("retry");
  assert.match(app.body.innerHTML, /还没有发布记录/);
  assert.equal(app.focused.at(-1).selector, ".changelog-state");
  assert.equal(app.logs.length > 0, true);
});

test("failed pagination preserves read items and retries the same next page", async () => {
  let fail = true;
  const app = fixture(async (path) => {
    if (path === "/api/version") return { version: "v2" };
    if (path.endsWith("page=2")) {
      if (fail) throw new Error("page two unavailable");
      return { items: [release("v1")], has_more: false };
    }
    return { items: [release("v2")], has_more: true };
  });
  app.renderChangelog();
  await flush();
  await app.click("more");
  assert.match(app.body.innerHTML, /v2/);
  assert.match(app.body.innerHTML, /changelog-inline-error/);
  assert.doesNotMatch(app.body.innerHTML, /data-changelog-act="more"/);
  assert.equal(app.focused.at(-1).selector, '[data-changelog-act="retry"]');
  fail = false;
  await app.click("retry");
  assert.match(app.body.innerHTML, /v1/);
  assert.doesNotMatch(app.body.innerHTML, /changelog-inline-error/);
  assert.equal(app.calls.filter((call) => call.path.endsWith("page=2")).length, 2);
});

test("leaving aborts the request and a stale response cannot replace a newer visit", async () => {
  const first = deferred(), second = deferred();
  let releaseCall = 0;
  const app = fixture((path) => {
    if (path === "/api/version") return Promise.resolve({ version: "v2" });
    return (++releaseCall === 1 ? first : second).promise;
  });
  app.renderChangelog();
  const firstSignal = app.calls.find((call) => call.path.endsWith("page=1"))?.options.signal;
  app.closeChangelog();
  assert.equal(firstSignal.aborted, true);
  app.renderChangelog();
  first.resolve({ items: [release("old")], has_more: false });
  await flush();
  assert.doesNotMatch(app.body.innerHTML, /old/);
  second.resolve({ items: [release("new")], has_more: false });
  await flush();
  assert.match(app.body.innerHTML, /new/);
  assert.doesNotMatch(app.body.innerHTML, /old/);
});
