import { readAppSource } from "./app-source.cjs";
import assert from "node:assert/strict";
import { test } from "node:test";
import vm from "node:vm";

const app = readAppSource();
const start = app.indexOf("  let swRegistered = false;");
const end = app.indexOf("\n  // Offline hosts", start);
assert.ok(start >= 0 && end > start);

async function boot({ controller = null, active = controller, manifest = true } = {}) {
  const calls = [];
  let onControllerChange;
  const container = {
    controller,
    addEventListener(type, listener) {
      assert.equal(type, "controllerchange");
      onControllerChange = listener;
    },
    async register(path) {
      calls.push(path);
      return { active, async update() { calls.push("update"); } };
    },
  };
  vm.runInNewContext(app.slice(start, end) + "\nregisterSW(); registerSW();", {
    navigator: { serviceWorker: container }, isSecureContext: true, console,
    $: () => manifest, offerReload: () => calls.push("offer reload"),
  });
  await new Promise((resolve) => setImmediate(resolve));
  onControllerChange?.();
  return calls;
}

test("a cached Collie page checks its existing service worker for updates once", async () => {
  assert.deepEqual(await boot({ controller: {} }), ["/sw.js", "update", "offer reload"]);
});

test("a hard refreshed page updates the previous registration without a second reload", async () => {
  assert.deepEqual(await boot({ active: {} }), ["/sw.js", "update"]);
});

test("fresh installs and the demo keep their existing registration behavior", async () => {
  assert.deepEqual(await boot(), ["/sw.js"]);
  assert.deepEqual(await boot({ manifest: false }), []);
});
