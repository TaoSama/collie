import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import { readFileSync } from "node:fs";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
function section(start, end) {
  const i = app.indexOf(start), j = app.indexOf(end, i + start.length);
  assert.ok(i >= 0 && j > i, start);
  return app.slice(i, j);
}

test("opening remote hub history routes both hub-local and node transcripts via that hub", async () => {
  const hub = { key: "other", url: "https://other.example" };
  const els = new Map(), requests = [];
  const context = vm.createContext({
    hubs: [hub], remote: new Map([[hub.key, { online: true }]]), URLSearchParams, AbortController,
    $: (id) => { if (!els.has(id)) els.set(id, {}); return els.get(id); },
    resetEarlier: (el) => (el._earlier = {}), renderHistHead() {}, primeThread() {}, keepThread() {},
    threadMsgs: (el) => el._msgs, drawThread: (msgs, el) => { el.visible = msgs[0].text; },
    api: async (path, opts) => {
      if (path === "/api/history") {
        assert.equal(opts.hub, hub);
        return context.tagIds({ sessions: [
          { id: "local", kind: "codex", session: "a", cwd: "/fixture" },
          { id: "node", kind: "codex", session: "b", cwd: "/fixture", machine: "box" },
        ] }, hub.key);
      }
      const routed = context.routeReq(path);
      requests.push(routed.url);
      return { messages: [{ text: "transcript from remote" }] };
    },
  });
  vm.runInContext([
    section("  const tagged =", "  async function api("),
    section("  async function fromHubs(", "  // ───────────────────────────── ended sessions"),
    section("  async function openHist(", "  const RESUME"),
    `globalThis.tagIds = tagIds;
     let hist, view = "ext", extCur;
     globalThis.open = async (id) => {
       hist = (await fromHubs("/api/history", "hist")).flat();
       extCur = "h:" + id + "!other";
       await openHist(extCur.slice(2));
       return hist.find(h => "h:" + h.id === extCur).machine;
     };`,
  ].join("\n"), context);
  assert.equal(await context.open("local"), "!other");
  assert.equal(await context.open("node"), "box!other");
  assert.equal(els.get("#x-thread").visible, "transcript from remote");
  assert.deepEqual(requests, [
    "https://other.example/api/transcript?kind=codex&session=a&cwd=%2Ffixture&machine=&stream=1",
    "https://other.example/api/transcript?kind=codex&session=b&cwd=%2Ffixture&machine=box&stream=1",
  ]);
});
