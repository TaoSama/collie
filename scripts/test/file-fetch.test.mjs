import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

function fileSearch(fetch) {
  let shared;
  const context = {
    AbortController, fetch,
    collieApp: { register(factory) {
      const module = factory({ routeReq: (url) => ({ url }), IMG_FIXED: /$^/ });
      shared = module.next().value;
      module.next();
    } },
  };
  vm.runInNewContext(readFileSync(new URL("../../web/app-file-fetch.js", import.meta.url), "utf8"), context);
  return shared.findFile;
}

test("file lookup falls back to the hub when the first computer returns 502", async () => {
  const attempted = [];
  const findFile = fileSearch(async (url) => {
    attempted.push(url);
    return url.includes("machine=")
      ? new Response('{"error":"computer offline"}', { status: 502 })
      : new Response("sample", { headers: { "X-File-Kind": "text" } });
  });
  const file = await findFile("/notes.md", ["runner", ""], { preferFirst: true });
  assert.equal(file.machine, "");
  assert.equal(await file.blob.text(), "sample");
  assert.deepEqual(attempted, ["/api/file?path=%2Fnotes.md&machine=runner", "/api/file?path=%2Fnotes.md"]);
});

test("file lookup preserves the origin error after misses and skips empty or cancelled searches", async () => {
  const failure = new Error("origin offline"), ctl = new AbortController();
  const attempted = [];
  const findFile = fileSearch(async (url, { signal }) => {
    attempted.push(url);
    if (signal?.aborted) throw signal.reason;
    if (url.includes("machine=")) throw failure;
    return new Response(null, { status: 404 });
  });
  assert.equal(await findFile("/notes.md", [], { preferFirst: true }), null);
  assert.deepEqual(attempted, []);
  await assert.rejects(findFile("/notes.md", ["runner", ""], { preferFirst: true }), (err) => err === failure);
  assert.equal(attempted.length, 2);
  ctl.abort();
  await assert.rejects(findFile("/notes.md", ["runner", ""], { preferFirst: true, signal: ctl.signal }),
    (err) => err === ctl.signal.reason);
  assert.equal(attempted.length, 3);
});
