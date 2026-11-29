import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");

test("composer and settings share an in-flight read and discard pre-save responses", async () => {
  const calls = [];
  const ctx = {
    api(path) {
      assert.equal(path, "/api/super/settings");
      return new Promise((resolve, reject) => calls.push({ resolve, reject }));
    },
    shortKind: (kind) => kind,
  };
  const target = app.slice(app.indexOf("  let target = null, targetDefault"), app.indexOf("  async function renderTarget("));
  const auto = app.slice(app.indexOf("  const AUTO_PATH ="), app.indexOf("  function autoSources(")) +
    app.slice(app.indexOf("  function fetchAuto("), app.indexOf("\n  }", app.indexOf("  function fetchAuto(")) + 4);
  vm.runInNewContext(target + auto + `
    this.read = { fetchAuto, loadTargetDefault, invalidateSuperSettings, current: () => targetDefault };
  `, ctx);

  const oldSettings = ctx.read.fetchAuto("settings");
  const oldTarget = ctx.read.loadTargetDefault(true);
  assert.equal(calls.length, 1);

  ctx.read.invalidateSuperSettings();
  const freshTarget = ctx.read.loadTargetDefault(true);
  const freshSettings = ctx.read.fetchAuto("settings");
  assert.equal(calls.length, 2);
  calls[0].resolve({ settings: { worker_model: "old" } });
  calls[1].resolve({ settings: { worker_model: "fresh" } });
  assert.equal((await oldSettings).settings.worker_model, "fresh");
  assert.equal((await freshSettings).settings.worker_model, "fresh");
  await Promise.all([oldTarget, freshTarget]);
  assert.equal(ctx.read.current().model, "fresh");

  const failed = ctx.read.fetchAuto("settings");
  calls[2].reject(new Error("temporary failure"));
  await assert.rejects(failed, /temporary failure/);
  const retry = ctx.read.fetchAuto("settings");
  calls[3].resolve({ settings: { worker_model: "retry" } });
  assert.equal((await retry).settings.worker_model, "retry");
});
