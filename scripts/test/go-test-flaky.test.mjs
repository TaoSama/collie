import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { test } from "node:test";

const script = fileURLToPath(new URL("../go-test-flaky.sh", import.meta.url));
const repo = fileURLToPath(new URL("../..", import.meta.url));

function runWithFakeGo(goDir) {
  return new Promise((resolve, reject) => {
    const env = { ...process.env, PATH: `${goDir}:${process.env.PATH}` };
    delete env.GO_TEST_FLAKY_LOG;
    delete env.GO_TEST_FLAKY_DISABLE;
    const child = spawn("sh", [script, "./internal/apns"], { cwd: repo, env });
    const pid = child.pid;
    let stdout = "";
    let stderr = "";
    child.stdout.setEncoding("utf8");
    child.stderr.setEncoding("utf8");
    child.stdout.on("data", (chunk) => { stdout += chunk; });
    child.stderr.on("data", (chunk) => { stderr += chunk; });
    child.on("error", reject);
    child.on("close", (code) => resolve({
      code, stdout, stderr,
      log: join("/tmp", `collie-go-test-flaky.${pid}.log`),
    }));
  });
}

test("concurrent release lanes own distinct default flaky logs", async (t) => {
  const goDir = mkdtempSync(join(tmpdir(), "collie-flaky-fake-go-"));
  const runs = [];
  t.after(() => {
    rmSync(goDir, { recursive: true });
    for (const run of runs) rmSync(run.log, { force: true });
  });
  writeFileSync(join(goDir, "go"), '#!/bin/sh\nprintf "%s\\n" "ok github.com/TaoSama/collie/internal/apns 0.01s"\nexit 0\n');
  chmodSync(join(goDir, "go"), 0o755);

  const results = await Promise.all([runWithFakeGo(goDir), runWithFakeGo(goDir)]);
  runs.push(...results);
  assert.notEqual(results[0].log, results[1].log);
  for (const run of results) {
    assert.equal(run.code, 0, `${run.stdout}\n${run.stderr}`);
    const log = readFileSync(run.log, "utf8");
    assert.match(run.stdout, /GO_TEST_FLAKY=clean/);
    assert.match(log, /ok github.com\/TaoSama\/collie\/internal\/apns/);
    assert.doesNotMatch(`${run.stdout}\n${run.stderr}\n${log}`, /No such file|directory not empty/);
  }
});
