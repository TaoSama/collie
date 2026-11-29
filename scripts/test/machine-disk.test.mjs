import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import vm from "node:vm";

const context = { window: {} };
vm.runInNewContext(fs.readFileSync(new URL("../../web/machine-disk.js", import.meta.url), "utf8"), context);
const { squarify, makeTree, topFolders, diskView, restoreDiskTrail } = context.window.collieMachineDisk;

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

test("tile categories refine scan groups and classify only named paths", () => {
  const home = "/home/alex";
  const entry = (name, parentPath = home, children) => ({
    name, path: parentPath + "/" + name, bytes: 1, dir: Boolean(children), children,
  });
  const workspacePath = home + "/Workspaces";
  const workspace = entry("Workspaces", home, [
    entry("shop-web", workspacePath, [
      entry("node_modules", workspacePath + "/shop-web", []),
      entry("build", workspacePath + "/shop-web", []),
      entry("cover.HEIC", workspacePath + "/shop-web"),
      entry("README.md", workspacePath + "/shop-web"),
      { name: "其他", bytes: 1 },
    ]),
  ]);
  const root = makeTree({ used: 50, groups: [
    { category: "personal", bytes: 30, children: [
      workspace,
      entry("Pictures", home, [entry("album", home + "/Pictures", [])]),
      entry("source.TS"),
      entry("Documents", home, []),
      entry("Editor.app", home, []),
      entry("Archive.zip"),
    ] },
    { category: "cache", bytes: 6, children: [
      entry("pip", home, [entry("logo.png", home + "/pip"), { name: "其他", bytes: 2 }]),
    ] },
    { category: "appdata", bytes: 7, children: [
      entry("sessions", home, [entry("logo.png", home + "/sessions"), { name: "其他", bytes: 2 }]),
    ] },
  ] });
  const [personal, cache, appdata, remainder] = root.children;
  const kinds = (node) => Array.from(node.children, (child) => child.tileCategory);
  assert.deepEqual(kinds(personal), ["code", "media", "code", "documents", "apps", "other"]);
  assert.equal(personal.children[1].children[0].tileCategory, "media");
  const project = personal.children[0].children[0];
  assert.equal(project.tileCategory, "code");
  assert.deepEqual(kinds(project), ["code", "cache", "media", "documents", "other"]);
  assert.equal(project.children.at(-1).path, undefined);
  assert.equal(project.children.at(-1).modified, undefined);
  assert.deepEqual(kinds(cache.children[0]), ["cache", "other"]);
  assert.equal(appdata.tileCategory, "appdata");
  assert.equal(appdata.name, "应用数据");
  assert.deepEqual(kinds(appdata), ["appdata"]);
  assert.deepEqual(kinds(appdata.children[0]), ["appdata", "other"]);
  assert.equal(appdata.category, "appdata");
  assert.equal(remainder.tileCategory, "other");
});

test("a scan keeps its last clickable report and exposes the live preview when available", () => {
  const report = { total: 100, groups: [{ children: [{ dir: true, path: "/home/last" }] }] };
  const progress = { total: 100, groups: [{ children: [{ dir: true, path: "/home/new" }] }] };
  const summary = { total: 100, groups: [] };
  const scan = { scanning: true, report, showPrevious: true };
  assert.equal(diskView({ ...scan, progress: summary }).report, report);
  assert.equal(Boolean(diskView({ ...scan, progress: summary }).canSwitch), false);
  assert.equal(diskView({ ...scan, progress }).report, report);
  assert.equal(diskView({ ...scan, progress }).canSwitch, true);
  assert.equal(diskView({ ...scan, progress, showPrevious: false }).report, progress);
  assert.equal(diskView({ scanning: true, progress }).report, progress);
  assert.equal(diskView({ scanning: false, report }).report, report);
});

test("updating a directory preview follows stable paths and recovers the nearest available level", () => {
  const entry = (path, children = []) => ({ name: path.split("/").at(-1), path, children, bytes: 4 });
  const project = entry("/home/projects", [entry("/home/projects/item")]);
  const sample = (children) => makeTree({ used: 40, groups: [{ category: "personal", bytes: 32, children }] });
  const previous = sample([project]);
  const trail = [previous, previous.children[0], previous.children[0].children[0]];
  const selection = trail.at(-1).children[0];
  const next = sample([entry("/home/new"), project]);
  const restored = restoreDiskTrail(next, trail, selection);
  assert.equal(restored.stack.at(-1), next.children[0].children[1]);
  assert.equal(restored.selected, restored.stack.at(-1).children[0]);
  const shorter = restoreDiskTrail(sample([entry("/home/new")]), trail, selection);
  assert.equal(shorter.stack.length, 2);
  assert.equal(shorter.selected, null);
});
