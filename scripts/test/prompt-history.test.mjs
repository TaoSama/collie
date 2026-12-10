import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const moduleURL = new URL("../../web/app-prompt-history.js", import.meta.url);
const indexURL = new URL("../../web/index.html", import.meta.url);

function fakeInput(value = "") {
  const listeners = new Map();
  const formListeners = new Map();
  const el = {
    value,
    selectionStart: value.length,
    selectionEnd: value.length,
    form: {
      addEventListener(type, cb) { formListeners.set(type, [...(formListeners.get(type) || []), cb]); },
      emit(type, ev) { for (const cb of formListeners.get(type) || []) cb(ev); },
    },
    addEventListener(type, cb) { listeners.set(type, [...(listeners.get(type) || []), cb]); },
    setSelectionRange(start, end) { this.selectionStart = start; this.selectionEnd = end; },
    dispatchEvent(ev) { for (const cb of listeners.get(ev.type) || []) cb(ev); },
    emit(type, ev) {
      for (const cb of listeners.get(type) || []) {
        if (ev.immediateStopped) break;
        cb(ev);
      }
    },
  };
  return el;
}

function keyEvent(key, extra = {}) {
  let prevented = false;
  let immediateStopped = false;
  return {
    key,
    altKey: false, ctrlKey: false, metaKey: false, shiftKey: false,
    defaultPrevented: false, isComposing: false, keyCode: 0,
    get immediateStopped() { return immediateStopped; },
    preventDefault() { prevented = true; },
    stopImmediatePropagation() { immediateStopped = true; },
    get prevented() { return prevented; },
    ...extra,
  };
}

function boot({ get, post, input = fakeInput() } = {}) {
  const calls = [];
  // Default fake hub: one in-memory list with the same append semantics as
  // the Go handlers, so tests only override it for special cases.
  const server = [];
  const defaultGet = async () => ({ items: [...server] });
  const defaultPost = async (_path, body) => {
    if (server[0] !== body.text) server.unshift(body.text);
    return { items: [...server] };
  };
  const api = async (path, opts) => {
    calls.push({ path, body: opts?.body });
    return opts?.body ? (post ?? defaultPost)(path, opts.body) : (get ?? defaultGet)(path);
  };
  let generator;
  const shared = {
    $: (selector) => (selector === "#super-input" ? input : null),
    api,
    grow() {},
    composing: (e) => !!e.isComposing || e.keyCode === 229,
  };
  const context = vm.createContext({ collieApp: { register(gen) { generator = gen(shared); } }, shared, console, Event });
  vm.runInContext(readFileSync(moduleURL, "utf8"), context);
  const { value: bindings } = generator.next();
  generator.next();
  return { promptHistory: bindings.promptHistory, calls, input };
}

test("index.html loads the module so the service worker shell precaches it", () => {
  const page = readFileSync(indexURL, "utf8");
  assert.match(page, /<script src="\/app-prompt-history\.js"><\/script>/);
});

test("loads the server history once on boot", async () => {
  const { promptHistory, calls } = boot({ get: async () => ({ items: ["older", "newer"] }) });
  await promptHistory.ready();
  assert.deepEqual(Array.from(promptHistory.items), ["older", "newer"]);
  assert.equal(calls.filter((c) => c.path === "/api/super/prompt-history").length, 1);
});

test("record prepends, reconciles with the server response and lets the hub own dedup", async () => {
  const { promptHistory, calls } = boot({
    get: async () => ({ items: ["first"] }),
    post: async (_path, body) => ({ items: [body.text, "first"] }),
  });
  await promptHistory.ready();
  await promptHistory.record("second");
  assert.deepEqual(Array.from(promptHistory.items), ["second", "first"]);
  assert.deepEqual({ ...calls.at(-1).body }, { text: "second" });

  // The client always posts: another device may have inserted entries in
  // between, and only the hub decides whether the value is a consecutive dup.
  await promptHistory.record("second");
  assert.equal(calls.filter((c) => c.body).length, 2, "consecutive repeat still posts for hub-side ordering");

  await promptHistory.record("  only-edge-whitespace\n");
  assert.equal(calls.at(-1).body.text, "only-edge-whitespace");
  for (const empty of ["", "   ", "\n\t"]) {
    await promptHistory.record(empty);
  }
  assert.equal(calls.filter((c) => c.body).length, 3);
});

test("a stale GET response cannot overwrite a fresher record snapshot", async () => {
  let resolveOldGet;
  const { promptHistory } = boot({
    // The boot GET resolves only after the record round-trip below.
    get: () => new Promise((resolve) => { resolveOldGet = () => resolve({ items: ["stale"] }); }),
    post: async (_path, body) => ({ items: [body.text] }),
  });
  await promptHistory.record("fresh");
  assert.deepEqual(Array.from(promptHistory.items), ["fresh"]);
  resolveOldGet();
  await promptHistory.ready();
  assert.deepEqual(Array.from(promptHistory.items), ["fresh"], "late boot snapshot must not clobber the record");
});

test("out-of-order POST responses apply only the newest one", async () => {
  const posts = [];
  const { promptHistory } = boot({
    get: async () => ({ items: [] }),
    post: (_path, body) => new Promise((resolve) => posts.push(() => resolve({ items: [body.text] }))),
  });
  await promptHistory.ready();
  const first = promptHistory.record("one");
  const second = promptHistory.record("two");
  posts[1](); // second response lands first
  await second;
  posts[0](); // stale first response lands last
  await first;
  assert.deepEqual(Array.from(promptHistory.items), ["two"], "stale response must be discarded");
});

test("record caps the optimistic mirror at one hundred entries", async () => {
  const seed = Array.from({ length: 100 }, (_, i) => `p${i}`).reverse();
  const { promptHistory } = boot({ get: async () => ({ items: seed }) });
  await promptHistory.ready();
  const pending = promptHistory.record("fresh");
  assert.equal(promptHistory.items.length, 100);
  assert.equal(promptHistory.items[0], "fresh");
  assert.equal(promptHistory.items.at(-1), "p1");
  await pending;
});

test("record keeps the optimistic entry when the server call fails", async () => {
  const warnings = [];
  const originalWarn = console.warn;
  console.warn = (...args) => warnings.push(args.join(" "));
  try {
    const { promptHistory, calls } = boot({
      get: async () => ({ items: [] }),
      post: async () => { throw new Error("offline"); },
    });
    await promptHistory.ready();
    await promptHistory.record("kept locally");
    assert.deepEqual(Array.from(promptHistory.items), ["kept locally"]);
    assert.equal(warnings.length, 1);
    assert.equal(calls.length, 2);
  } finally {
    console.warn = originalWarn;
  }
});

test("arrow keys walk history newest to oldest and restore the draft past the newest entry", () => {
  const input = fakeInput("");
  const list = ["newest", "middle", "oldest"];
  const { promptHistory } = boot({ input });
  const recall = promptHistory.createRecall(input, () => list);

  let ev = keyEvent("ArrowUp");
  input.emit("keydown", ev);
  assert.equal(ev.prevented, true);
  assert.equal(input.value, "newest");
  assert.equal(input.selectionStart, "newest".length);

  ev = keyEvent("ArrowUp");
  input.emit("keydown", ev);
  assert.equal(input.value, "middle");
  ev = keyEvent("ArrowUp");
  input.emit("keydown", ev);
  assert.equal(input.value, "oldest");
  ev = keyEvent("ArrowUp");
  input.emit("keydown", ev);
  assert.equal(input.value, "oldest", "up at the oldest entry stays put");

  ev = keyEvent("ArrowDown");
  input.emit("keydown", ev);
  assert.equal(input.value, "middle");
  ev = keyEvent("ArrowDown");
  input.emit("keydown", ev);
  assert.equal(input.value, "newest");
  ev = keyEvent("ArrowDown");
  input.emit("keydown", ev);
  assert.equal(input.value, "");
  assert.equal(recall.index, null);
  ev = keyEvent("ArrowDown");
  input.emit("keydown", ev);
  assert.equal(ev.prevented, false, "down without an active session stays native");
});

test("the draft written before navigation is restored when leaving history", () => {
  const input = fakeInput("work in progress");
  const list = ["newest", "oldest"];
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => list);

  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "newest");
  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "oldest");
  input.emit("keydown", keyEvent("ArrowDown"));
  assert.equal(input.value, "newest");
  input.emit("keydown", keyEvent("ArrowDown"));
  assert.equal(input.value, "work in progress");
});

test("up is native when the caret is below the first line of a multi-line draft", () => {
  const input = fakeInput("line one\nline two");
  input.selectionStart = input.selectionEnd = input.value.length;
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => ["remembered"]);

  const inside = keyEvent("ArrowUp");
  input.emit("keydown", inside);
  assert.equal(inside.prevented, false);
  assert.equal(input.value, "line one\nline two");

  input.selectionStart = input.selectionEnd = 2;
  const firstLine = keyEvent("ArrowUp");
  input.emit("keydown", firstLine);
  assert.equal(firstLine.prevented, true);
  assert.equal(input.value, "remembered");
});

test("down is native when the caret is above the last line of a recalled multi-line entry", () => {
  const input = fakeInput("");
  const list = ["H1\nH2\nH3", "newer"];
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => list);

  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "H1\nH2\nH3");
  // publish parks the caret at the end; simulate the native Up press moving
  // the caret onto the middle line.
  input.selectionStart = input.selectionEnd = input.value.indexOf("H2");
  const down = keyEvent("ArrowDown");
  input.emit("keydown", down);
  assert.equal(down.prevented, false, "down inside a multi-line entry stays native");
  assert.equal(input.value, "H1\nH2\nH3");

  // Back on the last line, Down navigates again.
  input.selectionStart = input.selectionEnd = input.value.length;
  input.emit("keydown", keyEvent("ArrowDown"));
  assert.equal(input.value, "");
});

test("editing or clearing a recalled entry makes the next Up start from the newest entry", () => {
  const input = fakeInput("");
  const list = ["newest", "middle", "oldest"];
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => list);

  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "newest");
  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "middle");
  // The human clears the box without blurring; Up must restart at newest.
  input.value = "";
  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "newest");
  // And Down restores the cleared state rather than the earlier saved draft.
  input.emit("keydown", keyEvent("ArrowDown"));
  assert.equal(input.value, "");

  // Editing a recalled entry likewise restarts navigation at the newest entry.
  input.value = "typed correction";
  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "newest");
  input.emit("keydown", keyEvent("ArrowDown"));
  assert.equal(input.value, "typed correction");
});

test("IME composition and keyCode 229 never trigger recall", () => {
  const input = fakeInput("");
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => ["remembered"]);

  for (const extra of [{ isComposing: true }, { keyCode: 229 }]) {
    const ev = keyEvent("ArrowUp", extra);
    input.emit("keydown", ev);
    assert.equal(ev.prevented, false);
    assert.equal(input.value, "");
  }
});

test("modifier chords and already-handled events keep native behavior", () => {
  const input = fakeInput("");
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => ["remembered"]);

  for (const extra of [{ ctrlKey: true }, { altKey: true }, { metaKey: true }, { shiftKey: true }, { defaultPrevented: true }]) {
    const ev = keyEvent("ArrowUp", extra);
    input.emit("keydown", ev);
    assert.equal(ev.prevented, false);
    assert.equal(input.value, "");
  }
});

test("blur and form submit end the navigation session", () => {
  const input = fakeInput("");
  const { promptHistory } = boot({ input });
  const recall = promptHistory.createRecall(input, () => ["newest", "oldest"]);

  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(recall.index, 0);
  input.emit("blur", {});
  assert.equal(recall.index, null);

  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(recall.index, 0);
  input.form.emit("submit", {});
  assert.equal(recall.index, null);
});

test("publishing a recalled entry moves the caret to the end and fires input", () => {
  const input = fakeInput("");
  let inputEvents = 0;
  input.addEventListener("input", () => { inputEvents++; });
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => ["newest", "oldest"]);

  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(inputEvents, 1);
  assert.equal(input.selectionStart, "newest".length);
  assert.equal(input.selectionEnd, "newest".length);
});

test("an earlier slash-menu listener that stops propagation owns the arrow keys", () => {
  const input = fakeInput("/");
  let slashOpen = true;
  // Mirrors bindSlash: registered before the recall listener while the
  // composer module boots, and swallows arrows while its menu is open.
  input.addEventListener("keydown", (event) => {
    if (slashOpen && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  });
  const { promptHistory } = boot({ input });
  promptHistory.createRecall(input, () => ["remembered"]);

  const ev = keyEvent("ArrowUp");
  input.emit("keydown", ev);
  assert.equal(ev.prevented, true);
  assert.equal(input.value, "/", "recall must not replace the slash query");

  // Once the menu closes, the same keys return to history recall.
  slashOpen = false;
  input.emit("keydown", keyEvent("ArrowUp"));
  assert.equal(input.value, "remembered");
});
