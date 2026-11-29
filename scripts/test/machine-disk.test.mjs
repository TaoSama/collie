import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import vm from "node:vm";

const context = { window: {} };
vm.runInNewContext(fs.readFileSync(new URL("../../web/machine-disk.js", import.meta.url), "utf8"), context);
const { squarify, makeTree, topFolders } = context.window.collieMachineDisk;

test("squarified cells fit landscape and portrait bounds and have proportional area", () => {
  const nodes = [1, 17, 90, 0, 48, 115, 6].map((bytes) => ({ bytes }));
  for (const [width, height] of [[924, 440], [338, 340], [128, 900]]) {
    const rects = squarify(nodes, 6, 10, width, height);
    assert.equal(rects.length, 6);
    const total = nodes.reduce((n, d) => n + d.bytes, 0);
    const close = (a, b) => Math.abs(a - b) < 1e-7;
    for (const r of rects) {
      assert.ok(r.x >= 6 && r.y >= 10 && r.width > 0 && r.height > 0);
      assert.ok(r.x + r.width <= 6 + width + 1e-7 && r.y + r.height <= 10 + height + 1e-7);
      assert.ok(close(r.width * r.height, width * height * r.entry.bytes / total));
    }
    for (const [i, a] of rects.entries()) {
      for (const b of rects.slice(i + 1)) {
        const overlapX = Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x);
        const overlapY = Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y);
        assert.ok(overlapX < 1e-7 || overlapY < 1e-7);
      }
    }
  }
});

test("directory ranking keeps its breadcrumb trail and leaves unmeasured usage visible", () => {
  const children = Array.from({ length: 10 }, (_, i) => ({ name: `folder${i}`, dir: true, bytes: i + 1 }));
  const parent = { name: "Projects", dir: true, bytes: 55, children };
  const root = makeTree({ used: 170, groups: [{ category: "personal", bytes: 100, children: [
    parent, { name: "regular-file", bytes: 45 },
  ] }] });
  assert.equal(root.children[1].name, "系统与其他");
  assert.equal(root.children[1].bytes, 70);
  const rows = topFolders(root);
  assert.equal(rows.length, 8);
  assert.equal(rows[0].node.name, "Projects");
  assert.equal(rows[1].node.name, "folder9");
  assert.equal(rows[1].parents.map((p) => p.name).join("/"), "这块磁盘/你的文件/Projects");
});
