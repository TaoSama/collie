import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const ctx = { window: { collieIcons: { svg: (name) => name } } };
vm.runInNewContext(readFileSync(new URL("../../web/diagnostics.js", import.meta.url), "utf8"), ctx);
const { render } = ctx.window.collieDiagnostics;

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
