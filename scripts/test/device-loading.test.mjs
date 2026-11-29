import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const start = app.indexOf("  const DEVICE_PREVIEW_MS");
const end = app.indexOf('  $("#devices-body").addEventListener', start);
assert.ok(start >= 0 && end > start);

function fixture() {
  const requests = [];
  const draws = [];
  const pairing = { browser: null };
  const later = (kind, apply) => new Promise((resolve) => requests.push({ kind, resolve(data) { apply?.(data); resolve(data); } }));
  const ctx = {
    $: () => ({ clientHeight: 0 }), pairing, view: "devices", devTab: "connect",
    lastDevices: null, sysmAt: 0,
    api: () => later("devices"),
    newCode: () => later("code", (data) => { pairing.browser = data; }),
    DEV_VIEW: { connect: (r) => [r.devices.length, pairing.browser?.code], machines: () => ["machines"] },
    document: { querySelectorAll: () => [], activeElement: null },
    drawDevicesBody: (_body, html) => draws.push(Array.from(html)),
    pickOpen: null, pollSysmon() {}, console,
  };
  const load = vm.runInNewContext(app.slice(start, end) + "\nloadDevices;", ctx);
  return { load, requests, draws, ctx };
}

test("device rows render while pairing runs and parallel requests are shared", async () => {
  const f = fixture();
  const first = f.load();
  const last = f.load();
  assert.deepEqual(f.requests.map((r) => r.kind), ["devices", "code"]);
  f.requests[0].resolve({ devices: [{ kind: "browser" }] });
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(f.draws, [[1, undefined]]);
  f.requests[1].resolve({ code: "fixture", expires: Date.now() + 300_000 });
  await Promise.all([first, last]);
  assert.deepEqual(f.draws, [[1, undefined], [1, "fixture"]]);
});

test("a pairing response from a tab since left does not redraw that tab", async () => {
  const f = fixture();
  const pending = f.load();
  f.requests[0].resolve({ devices: [] });
  await new Promise((resolve) => setImmediate(resolve));
  f.ctx.view = "collie";
  f.requests[1].resolve({ code: "fixture" });
  await pending;
  assert.deepEqual(f.draws, [[0, undefined]]);
});
