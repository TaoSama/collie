import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const web = (name) => readFileSync(new URL("../../web/" + name, import.meta.url), "utf8");
const ctx = vm.createContext({ URLSearchParams });
vm.runInContext(web("share-storage.js"), ctx);
vm.runInContext(web("share.js"), ctx);
const { shareItems, draftKey, MAX_MB } = ctx.collieShareStorage;
const { request, undoPosition } = ctx.collieShare;
const file = (name, type, size) => ({ name, type, size });
const form = ({ files = [], ...fields }) => ({ get: (key) => fields[key], getAll: () => files });

test("accepts multiple shared files and only keeps metadata for files over the upload limit", () => {
  const limit = MAX_MB * 1024 * 1024;
  const pic = file("screen.png", "image/png", limit);
  const pdf = file("checklist.pdf", "", limit + 1);
  const [a, b, c] = shareItems(form({ files: [pic, pdf], url: "https://example.com" }));
  assert.equal(a.kind, "image");
  assert.equal(a.file, pic);
  assert.equal(b.kind, "pdf");
  assert.equal(b.size, limit + 1);
  assert.equal(b.big, true);
  assert.equal(b.file, undefined);
  assert.equal(c.kind, "link");
});

test("merges share fields without duplicating links and supports title-only shares", () => {
  const url = "https://example.com";
  const links = shareItems(form({ title: "Page", text: url, url }));
  assert.equal(links.length, 1);
  assert.equal(links[0].kind, "link");
  assert.deepEqual(Array.from(shareItems(form({ text: "A note", url })), (it) => it.text), ["A note", url]);
  assert.equal(shareItems(form({ title: "  A title  " }))[0].text, "A title");
  assert.equal(shareItems(form({ title: " " })).length, 0);
});

test("draft identity includes the composer, session and computer", () => {
  const keys = [draftKey("composer", "one", "box"), draftKey("composer", "two", "box"),
    draftKey("composer", "one", "box!hub"), draftKey("x-composer", "one", "box")];
  assert.equal(new Set(keys).size, keys.length);
});

test("share hashes stay separate from conversation routing", () => {
  assert.equal(request("#/share?id=test").get("id"), "test");
  assert.equal(request("#/p/share?id=test"), null);
});

test("undo can remove an intact share without removing later typing", () => {
  const share = "\n\nhttps://example.com";
  assert.equal(undoPosition("draft" + share + "\nnew", 5, share), 5);
  assert.equal(undoPosition("edited draft" + share, 5, share), 12);
  assert.equal(undoPosition(share + share, 1, share), -1);
  assert.equal(undoPosition("nothing remains", 5, share), -1);
});
