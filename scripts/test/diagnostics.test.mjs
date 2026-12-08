import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const ctx = { window: { collieIcons: { svg: (name) => name } } };
vm.runInNewContext(readFileSync(new URL("../../web/diagnostics.js", import.meta.url), "utf8"), ctx);
const { render, copyReport } = ctx.window.collieDiagnostics;

test("diagnostic statuses outside the allowed set render with the skip class", () => {
  const checks = [
    { id: "disk", state: 'ok" data-injected="true', value: "47%" },
    { id: "proxy", state: "constructor", value: "未知" },
    { id: "memory", state: "warn", value: "超时" },
  ];
  const html = render({ name: "fixture", online: true }, {
    report: { at: "2026-11-29T00:00:00Z", ms: 18000, checks }, open: new Set(),
  }, { esc: String, bytesText: String, updateCmd: "" });
  assert.doesNotMatch(html, /data-injected|dg-status constructor/);
  assert.match(html, /dg-value skip">47%/);
  assert.match(html, /dg-value skip">未知/);
  assert.match(html, /dg-value warn">超时/);
});

test("diagnostics version check labels the shell program Duomu in rows, warnings, and copied reports", () => {
  const checks = [
    { id: "heartbeat", state: "ok", value: "38 ms", evidence: [["方式", "Duomu 隧道往返"]] },
    { id: "proxy", state: "ok", value: "端口可达", sub: "Duomu 进程的代理环境", evidence: [["来源", "HTTPS_PROXY"]] },
    { id: "version", state: "warn", value: "可更新", evidence: [["当前版本", "v2026.1208.16"], ["最新发布", "v2026.1208.17"]] },
  ];
  const report = { at: "2026-12-08T08:00:00Z", ms: 1200, checks };
  const html = render({ name: "hub", online: true }, { report, open: new Set(["heartbeat", "proxy"]) }, { esc: String, bytesText: String, updateCmd: "" });
  assert.match(html, /<span class="dg-title">Duomu<\/span>/);
  assert.match(html, /<h3>Duomu：可更新<\/h3>/);
  assert.match(html, /Duomu 隧道往返/);
  assert.match(html, /Duomu 进程的代理环境/);
  assert.doesNotMatch(html, /<span class="dg-title">Collie<\/span>|<h3>Collie：|Collie 隧道往返|Collie 进程的代理环境/);
  const copied = copyReport("hub", report);
  assert.match(copied, /Duomu：可更新/);
  assert.match(copied, /Duomu · 可更新/);
  assert.match(copied, /Duomu 隧道往返/);
  assert.doesNotMatch(copied, /Collie：|Collie ·|Collie 隧道往返|Collie 进程的代理环境/);
});
