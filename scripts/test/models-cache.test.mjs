import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { runInNewContext } from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const start = app.indexOf("  const modelInfo =");
const end = app.indexOf("  // Model display names", start);
assert.ok(start >= 0 && end > start);

test("picker catalog expires failures, retains good options, and retries on the same machine", async () => {
  const calls = [];
  let now = 0;
  const modelsFor = runInNewContext(app.slice(start, end) + "\nmodelsFor", {
    URLSearchParams, Date: { now: () => now },
    shortKind: (kind) => kind === "antigravity" ? "agy" : kind,
    AGENT_KINDS: [], learnModels: (info) => info,
    api(path) {
      return new Promise((resolve) => calls.push({ url: new URL(path, "https://collie.example"), resolve }));
    },
  });

  const first = modelsFor("antigravity", "a");
  assert.equal(modelsFor("agy", "a"), first);
  calls[0].resolve({ models: [] });
  assert.equal((await first).stale, true);
  assert.equal((await modelsFor("agy", "a")).models.length, 0);
  assert.equal(calls.length, 1);

  now += 16_000;
  const ordinary = modelsFor("agy", "a");
  const refresh = modelsFor("agy", "a", true);
  assert.equal(modelsFor("agy", "a", true), refresh);
  assert.equal(calls[2].url.searchParams.get("refresh"), "1");
  assert.equal(calls[2].url.searchParams.get("machine"), "a");
  calls[1].resolve({ models: [] });
  calls[2].resolve({ models: [{ id: "available" }] });
  assert.equal((await refresh).models[0].id, "available");
  assert.equal((await ordinary).models[0].id, "available");

  const retry = modelsFor("agy", "a", true);
  calls[3].resolve({ models: [] });
  const fallback = await retry;
  assert.equal(fallback.models[0].id, "available");
  assert.equal(fallback.stale, true);
  assert.equal(fallback.cached, true);

  const other = modelsFor("agy", "b");
  calls[4].resolve({ models: [] });
  assert.equal((await other).models.length, 0);
});
