import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const source = app.slice(app.indexOf("  const SHRINK_TYPES"), app.indexOf("  function bindFiles("));

function image(type, size, animated = false) {
  const bytes = new Uint8Array(size);
  if (type === "webp") bytes.set([86, 80, 56, 88, 10, 0, 0, 0, animated ? 2 : 0], 12);
  return new File([bytes], `attachment.${type}`, { type: `image/${type}` });
}

function browser(width, height, encodedSize) {
  const encodes = [];
  let decodes = 0, closed = 0;
  const context = vm.createContext({
    window: { createImageBitmap: true }, File, console,
    createImageBitmap: async () => { decodes++; return { width, height, close() { closed++; } }; },
    document: { createElement: () => ({
      getContext: () => ({ drawImage() {} }),
      toBlob(done, type, quality) {
        encodes.push([this.width, this.height, type, quality]);
        done(new Blob([new Uint8Array(encodedSize)], { type }));
      },
    }) },
  });
  return {
    encodes,
    get decodes() { return decodes; },
    get closed() { return closed; },
    shrink: vm.runInContext(source + "\nshrinkImage", context),
  };
}

test("a large WebP is resized and encoded as WebP at quality 0.8", async () => {
  const { shrink, encodes } = browser(1800, 2400, 60_000);
  const input = image("webp", 140_000);
  const output = await shrink(input, input.name);
  assert.deepEqual(encodes, [[1536, 2048, "image/webp", 0.8]]);
  assert.equal(output.name, "attachment.webp");
  assert.equal(output.size, 60_000);
});

test("a wide low-byte PNG still gets resized when the result is larger", async () => {
  const { shrink, encodes } = browser(4096, 1000, 200);
  const input = image("png", 100);
  const output = await shrink(input, input.name);
  assert.deepEqual(encodes, [[2048, 500, "image/webp", 0.8]]);
  assert.equal(output.name, "attachment.webp");
  assert.equal(output.size, 200);
});

test("small stills, animated images and other attachments keep their bytes", async () => {
  const b = browser(2048, 1024, 10);
  const inputs = [image("png", 10_000), image("gif", 400_000), image("webp", 400_000, true),
    new File(["example"], "test.txt", { type: "text/plain" })];
  for (const input of inputs) assert.equal(await b.shrink(input, input.name), input);
  assert.equal(b.decodes, 1);
  assert.equal(b.closed, 1);
  assert.deepEqual(b.encodes, []);
});

test("large files within the dimension limit are compressed without upscaling", async () => {
  const { shrink, encodes } = browser(1200, 1800, 100_000);
  const input = image("jpeg", 140_000);
  assert.equal((await shrink(input, input.name)).size, 100_000);
  assert.deepEqual(encodes, [[1200, 1800, "image/webp", 0.8]]);
  const smaller = image("jpeg", 99_000);
  assert.equal(await shrink(smaller, smaller.name), smaller);
});
