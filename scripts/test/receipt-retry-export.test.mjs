import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const composerSrc = readFileSync(new URL("../../web/app-main-chat-composer.js", import.meta.url), "utf8");
const receiptsSrc = readFileSync(new URL("../../web/app-main-chat-receipts.js", import.meta.url), "utf8");

const elementStub = () => ({ addEventListener() {}, querySelectorAll: () => [] });

function registerComposer(shared) {
  const ctx = vm.createContext({
    collieApp: {
      register(init) {
        const gen = init(shared);
        const yielded = gen.next().value;
        gen.next(); // run the DOM-binding tail of the module body
        ctx.yielded = yielded;
      },
    },
    window: {},
    document: { addEventListener() {} },
    crypto: globalThis.crypto,
    AbortSignal,
    CSS: { escape: (s) => s },
    console,
  });
  vm.runInContext(composerSrc, ctx);
  return ctx;
}

function baseShared(api) {
  return {
    $: () => elementStub(),
    $$: () => [],
    bindComposer() {},
    bindComposerLinkPreview() {},
    api,
    renderSuper() {},
    renderSide() {},
    view: "collie",
    pendingSays: [],
  };
}

test("composer exposes submitSuperSay through the shared module yield", () => {
  const ctx = registerComposer(baseShared(async () => ({ entry: "e9" })));
  assert.equal(typeof ctx.yielded.submitSuperSay, "function");
  assert.equal(typeof ctx.yielded.sendSuper, "function");
});

test("shared submitSuperSay posts the pending entry and marks it queued", async () => {
  const requests = [];
  const api = async (path, opts) => {
    requests.push([path, opts]);
    return { entry: "e9", topic: "" };
  };
  const ctx = registerComposer(baseShared(api));
  const mine = { client_id: "", pending: true, body: { machine: "local" }, text: "retry me", receipt: { state: "sending" } };
  await ctx.yielded.submitSuperSay(mine);
  assert.equal(requests.length, 1);
  assert.equal(requests[0][0], "/api/super/say");
  assert.equal(requests[0][1].body.text, "retry me");
  assert.equal(mine.id, "e9");
  assert.equal(mine.receipt.state, "queued");
});

test("shared submitSuperSay records a retryable failure without throwing", async () => {
  const api = async () => {
    const err = new Error("boom");
    err.status = 502;
    throw err;
  };
  const ctx = registerComposer(baseShared(api));
  const mine = { client_id: "", pending: true, body: {}, text: "retry me", receipt: { state: "sending" } };
  await ctx.yielded.submitSuperSay(mine);
  assert.equal(mine.pending, false);
  assert.equal(mine.receipt.retry, true);
  assert.ok(["failed", "unknown"].includes(mine.receipt.state));
});

test("receipts retries pending entries through shared.submitSuperSay, not a bare symbol", () => {
  assert.match(receiptsSrc, /\(0, shared\.submitSuperSay\)\(entry\)/);
  const bareCalls = receiptsSrc.match(/(^|[^.\w])submitSuperSay\s*\(/g) ?? [];
  const sharedCalls = bareCalls.filter((line) => !line.includes("shared.submitSuperSay"));
  assert.deepEqual(sharedCalls, []);
});
