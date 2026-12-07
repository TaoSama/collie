import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-file-directory.js", import.meta.url), "utf8");

function directory(fetchDirectory) {
  const document = { activeElement: null, createElement: () => node() };
  function node() {
    const attrs = new Map(), handlers = new Map();
    return {
      children: [], dataset: {},
      classList: { add() {}, remove() {} },
      append(...children) { this.children.push(...children); },
      replaceChildren(...children) { this.children = children; },
      setAttribute: (name, value) => attrs.set(name, value),
      getAttribute: (name) => attrs.get(name),
      removeAttribute: (name) => attrs.delete(name),
      addEventListener: (event, handler) => handlers.set(event, handler),
      querySelector: () => null,
      focus() { document.activeElement = this; },
      click() { return handlers.get("click")(); },
    };
  }
  const nodes = new Map();
  const galleries = [], links = [], toasts = [], cachedCursors = [];
  class TrackedMap extends Map {
    set(key, value) {
      if (typeof key === "string" && value?.items) cachedCursors.push(key);
      return super.set(key, value);
    }
  }
  const shared = {
    $: (selector) => {
      if (!nodes.has(selector)) nodes.set(selector, node());
      return nodes.get(selector);
    },
    navCur: 1, fileHistory: new Map(),
    ico() {}, setDirectoryLocation() {},
    IMG_EXT: /\.(png|jpe?g|gif|webp|svg|bmp|ico)$/i,
    fetchDirectory,
    openLightbox: (items, index) => {
      galleries.push({ items: structuredClone(items), index });
      document.activeElement = null;
    },
    openReaderLink: (...args) => links.push(structuredClone(args)),
    toast: (message) => toasts.push(message),
  };
  const collieApp = { register(factory) {
    const module = factory(shared);
    const exports = module.next().value;
    module.next();
    Object.assign(shared, exports);
  } };
  vm.runInNewContext(source, { AbortController, document, collieApp, Map: TrackedMap });
  return {
    open: async () => {
      shared.openFileDirectory("/shots", "node", "/shots", false);
      await new Promise(setImmediate);
    },
    click: (name) => {
      const list = nodes.get("#fv-body").children[1];
      const row = list.children.map((li) => li.children[0]).find((button) => button.dataset.directoryItem === name);
      return row.click();
    },
    blur: () => { document.activeElement = null; },
    status: () => nodes.get("#fv-body").children[0].children,
    close: shared.clearDirectoryView, galleries, links, toasts, cachedCursors,
  };
}

const file = (name) => ({ name, kind: "file" });
const page = (items, next) => ({ path: "/shots", real: "/shots", items, next });
const slide = (name) => ({ path: "/shots/" + name, machine: "node", name });

test("directory rows open only sibling images in listing order on the directory's machine", async () => {
  const dir = directory(async () => page([
    { name: "nested.png", kind: "directory" }, file("One.JPG"), { name: "broken.png", kind: "broken" },
    file("notes.md"), { name: "special.png", kind: "special" }, file("two #%.png"),
  ]));
  await dir.open();
  await dir.click("two #%.png");
  assert.deepEqual(dir.galleries, [{ items: [slide("One.JPG"), slide("two #%.png")], index: 1 }]);

  await dir.click("notes.md");
  await dir.click("nested.png");
  assert.deepEqual(dir.links, [
    ["/shots/notes.md", "node", { directory: false }],
    ["/shots/nested.png", "node", { directory: true }],
  ]);
});

test("directory gallery includes subsequent pages and renews an expired listing once", async () => {
  const cursors = [];
  const dir = directory(async (path, machine, cursor) => {
    assert.equal(path, "/shots");
    assert.equal(machine, "node");
    cursors.push(cursor);
    if (cursor === "expired") throw Object.assign(new Error("expired"), { code: "expired" });
    if (cursor === "current") return page([file("notes.md"), file("two.png")]);
    return page([file("one.png")], cursors.length === 1 ? "expired" : "current");
  });

  await dir.open();
  await dir.click("one.png");
  assert.deepEqual(cursors, ["", "expired", "", "current"]);
  assert.deepEqual(dir.cachedCursors, []);
  assert.deepEqual(dir.galleries, [{ items: [slide("one.png"), slide("two.png")], index: 0 }]);
});

test("directory gallery ignores a page that finishes after leaving the directory", async () => {
  let finish;
  const dir = directory(async (_path, _machine, cursor) => cursor
    ? new Promise((resolve) => { finish = resolve; })
    : page([file("one.png")], "next"));
  await dir.open();
  const pending = dir.click("one.png");
  dir.close();
  finish(page([file("two.png")]));
  await pending;
  assert.deepEqual(dir.galleries, []);
  assert.deepEqual(dir.toasts, []);
});

test("rapid clicks on the same image share a single in-flight directory page request", async () => {
  const cursors = [];
  let finish;
  const dir = directory(async (_path, _machine, cursor) => {
    cursors.push(cursor);
    return cursor ? new Promise((resolve) => { finish = resolve; }) : page([file("one.png")], "next");
  });
  await dir.open();
  const first = dir.click("one.png");
  const duplicate = dir.click("one.png");
  assert.deepEqual(cursors, ["", "next"]);
  finish(page([file("two.png")]));
  await Promise.all([first, duplicate]);
  assert.deepEqual(dir.galleries, [{ items: [slide("one.png"), slide("two.png")], index: 0 }]);
  assert.deepEqual(dir.cachedCursors, ["next"]);
});

test("a directory timeout shows a retryable error instead of leaving the loading state", async () => {
  let attempts = 0;
  const dir = directory(async () => {
    if (++attempts === 1) throw new DOMException("timed out", "TimeoutError");
    return page([file("one.png")]);
  });
  await dir.open();
  const [heading, retry] = dir.status();
  assert.equal(heading.textContent, "打不开这个文件夹");
  assert.equal(retry.textContent, "重试");
  await retry.click();
  await dir.click("one.png");
  assert.deepEqual(dir.galleries, [{ items: [slide("one.png")], index: 0 }]);
});

test("losing focus during pagination still opens the directory gallery", async () => {
  let finish;
  const dir = directory(async (_path, _machine, cursor) => cursor
    ? new Promise((resolve) => { finish = resolve; })
    : page([file("one.png")], "next"));
  await dir.open();
  const pending = dir.click("one.png");
  dir.blur();
  finish(page([file("two.png")]));
  await pending;
  assert.deepEqual(dir.galleries, [{ items: [slide("one.png"), slide("two.png")], index: 0 }]);
});

test("the latest image click wins even if an earlier page request finishes later", async () => {
  const finish = [];
  const dir = directory(async (_path, _machine, cursor) => cursor
    ? new Promise((resolve) => finish.push(resolve))
    : page([file("one.png"), file("two.png")], "next"));
  await dir.open();
  const first = dir.click("one.png");
  const second = dir.click("two.png");
  finish[1](page([file("three.png")]));
  await second;
  finish[0](page([file("three.png")]));
  await first;
  assert.deepEqual(dir.galleries, [{ items: [slide("one.png"), slide("two.png"), slide("three.png")], index: 1 }]);
});

test("a gallery distinguishes offline pagination and lets local authentication handle a 401", async () => {
  for (const [error, toasts] of [
    [Object.assign(new Error(), { status: 503 }), ["这台电脑现在不在线。电脑上线后可以重试。"]],
    [Object.assign(new Error("unauthorized"), { status: 401 }), []],
  ]) {
    const dir = directory(async (_path, _machine, cursor) => {
      if (cursor) throw error;
      return page([file("one.png")], "next");
    });
    await dir.open();
    await dir.click("one.png");
    assert.deepEqual(dir.toasts, toasts);
    assert.deepEqual(dir.galleries, []);
  }
});
