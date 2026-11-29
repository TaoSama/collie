// web/sw.js's push handling, run with stand-ins for the service worker's
// globals: node --test scripts/test/*.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

function loadSW({ windows = [], maxActions = 2, status = 200 } = {}) {
  const handlers = {}, shown = [], fetched = [], opened = [];
  const self = {
    addEventListener: (type, fn) => { handlers[type] = fn; },
    clients: { matchAll: async () => windows, openWindow: async (url) => opened.push(url) },
    registration: { showNotification: async (title, opts) => { shown.push({ title, ...opts }); } },
    Notification: { maxActions },
  };
  const ctx = {
    self, Notification: self.Notification, location: { origin: "https://c.example" }, caches: {}, URL, Response, crypto, console: { warn() {} },
    fetch: async (url, init) => { fetched.push({ url, body: JSON.parse(init.body) }); return { ok: status === 200 }; },
  };
  const context = vm.createContext(ctx);
  context.importScripts = (path) => vm.runInContext(readFileSync(new URL("../../web" + path, import.meta.url), "utf8"), context);
  vm.runInContext(readFileSync(new URL("../../web/sw.js", import.meta.url), "utf8"), context);
  const push = async (payload) => {
    let done;
    handlers.push({ data: { json: () => payload, text: () => JSON.stringify(payload) }, waitUntil: (p) => { done = p; } });
    await done;
  };
  return { push, shown, fetched, opened, handlers, ctx: context };
}

const dialog = { title: "Collie", body: "readme 需要你选：Yes / No", tag: "w1:p1", hash: "#/d/e7", answer: { id: "e7" }, choices: ["Yes", "No"] };

test("a push shows the decision, with buttons that answer it", async () => {
  const sw = loadSW();
  await sw.push(dialog);
  assert.equal(sw.shown.length, 1);
  const n = sw.shown[0];
  assert.equal(n.body, dialog.body);
  assert.equal(n.tag, "w1:p1");
  assert.equal(n.renotify, true);
  assert.deepEqual(n.actions.map((a) => a.title), ["Yes", "No"]);
  assert.equal(n.data.url, "https://c.example/#/d/e7");
  await sw.ctx.notificationClicked(n.data, "1");
  assert.deepEqual(sw.fetched, [{ url: "/api/super/decide", body: { id: "e7", choice: "No" } }]);
});

test("a notification conflict opens the live decision without resending", async () => {
  const sw = loadSW({ status: 409 });
  const answer = { id: "e7", pane: "w1:p1", sig: "previous-sig" };
  await sw.push({ ...dialog, answer });
  const { data } = sw.shown[0];
  await sw.ctx.notificationClicked(data, "0");
  assert.deepEqual(sw.fetched, [{ url: "/api/super/decide", body: { ...answer, choice: "Yes" } }]);
  assert.deepEqual(sw.opened, [data.url]);
});

test("choices that don't all fit open the page instead", async () => {
  const sw = loadSW({ maxActions: 2 });
  await sw.push({ ...dialog, choices: ["A", "B", "C"] });
  assert.equal(sw.shown[0].actions.length, 0);
  assert.equal(sw.shown[0].data.answer, null);
});

test("notification links use the top-level Collie client, even with a viewer iframe", async () => {
  const events = [];
  const viewer = { url: "https://c.example/html-viewer.html", frameType: "nested",
    postMessage: () => assert.fail("the viewer iframe must not receive notification messages") };
  const app = { url: "https://c.example/", frameType: "top-level",
    postMessage: (message) => events.push(message.url), focus: async () => events.push("focused") };
  const sw = loadSW({ windows: [viewer, app] });
  await sw.ctx.openPage("/#/d/e7");
  assert.deepEqual(events, ["/#/d/e7", "focused"]);
  const onlyViewer = loadSW({ windows: [viewer] });
  await onlyViewer.ctx.openPage("/#/d/e7");
  assert.deepEqual(onlyViewer.opened, ["/#/d/e7"]);
});

test("a page in front of you already shows it", async () => {
  const sw = loadSW({ windows: [{ url: "https://c.example/", visibilityState: "visible", focused: true }] });
  await sw.push(dialog);
  assert.equal(sw.shown.length, 0);
  await sw.push({ ...dialog, tag: "push-test", always: true }); // the settings page's test
  assert.equal(sw.shown.length, 1);
  const bg = loadSW({ windows: [{ url: "https://c.example/", visibilityState: "hidden", focused: false }] });
  await bg.push(dialog);
  assert.equal(bg.shown.length, 1);
});

test("a bad payload still shows something (Chrome wants every push shown)", async () => {
  const sw = loadSW();
  await sw.push({});
  assert.equal(sw.shown.length, 1);
  assert.equal(sw.shown[0].title, "Collie");
  assert.equal(sw.shown[0].renotify, false);
});

test("dynamic preview URLs stay out of the shell cache", () => {
  const { ctx } = loadSW();
  for (const mode of ["navigate", "cors", "no-cors"]) {
    assert.equal(ctx.shellKey({method: "GET", url: "https://c.example/preview/token/report.html", mode}), null);
  }
});

test("a focused standalone preview does not suppress a notification", async () => {
  const sw = loadSW({
    windows: [{url: "https://c.example/preview/token/report.html", visibilityState: "visible", focused: true}],
  });
  await sw.push(dialog);
  assert.equal(sw.shown.length, 1);
});

test("share intake accepts top-level system and same-origin navigation only", async () => {
  const sw = loadSW();
  let read = 0;
  const saved = [];
  Object.assign(sw.ctx.collieShareStorage, {
    epoch: async () => 3,
    prune: async () => {},
    putShare: async (id, record, epoch) => { saved.push({ id, record, epoch }); return true; },
  });
  const form = new FormData();
  form.set("text", "draft material");
  const base = {
    method: "POST", mode: "navigate", url: "https://c.example/share",
    destination: "document", referrer: "", headers: new Headers(),
    formData: async () => { read++; return form; },
  };
  const dispatch = (metadata) => {
    let response;
    sw.handlers.fetch({ request: { ...base, ...metadata }, respondWith: (p) => { response = p; } });
    return response;
  };
  assert.equal(dispatch({ destination: "iframe" }), undefined);
  assert.equal(dispatch({ mode: "cors" }), undefined);
  for (const metadata of [
    { referrer: "https://other.example/" },
    { headers: new Headers({ "Sec-Fetch-Site": "same-site" }) },
  ]) {
    const denied = await dispatch(metadata);
    assert.equal(denied.headers.get("location"), "https://c.example/#/share?error=1");
  }
  assert.equal(read, 0);
  assert.equal(saved.length, 0);

  for (const referrer of ["", "about:client", "https://c.example/"]) {
    const response = await dispatch({ referrer });
    assert.equal(response.status, 303);
    assert.match(response.headers.get("location"), /#\/share\?id=/);
  }
  assert.equal(read, 3);
  assert.ok(saved.every(({ record, epoch }) => epoch === 3 && record.items[0].text === "draft material"));
});

test("a share already reading when sign-out advances the epoch cannot be stored", async () => {
  const { handlers, ctx } = loadSW();
  const form = new FormData();
  form.set("text", "draft");
  Object.assign(ctx.collieShareStorage, {
    epoch: async () => 1,
    prune: async () => {},
    putShare: async (_key, _record, epoch) => { assert.equal(epoch, 1); return false; },
  });
  let response;
  handlers.fetch({ request: {
    method: "POST", mode: "navigate", destination: "document",
    url: "https://c.example/share", referrer: "", headers: new Headers(), formData: async () => form,
  }, respondWith: (pending) => { response = pending; } });
  assert.equal((await response).headers.get("location"), "https://c.example/#/share?error=1");
});
