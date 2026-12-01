const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");

function readAppSource() {
  const root = new URL("../../web/", `file://${__filename}`);
  const page = readFileSync(new URL("index.html", root), "utf8");
  const files = [...page.matchAll(/<script src="\/(app(?:-[^"]+)?\.js)"><\/script>/g)]
    .map(([, name]) => name)
    .filter((name) => name !== "app-modules.js");
  assert.ok(files.length, "expected app scripts in index.html");
  const body = files.map((name) => {
    const source = readFileSync(new URL(name, root), "utf8");
    const start = source.indexOf("\n\n");
    const end = source.lastIndexOf("\n});");
    assert.ok(start >= 0 && end > start, `expected module body in ${name}`);
    // Text-based tests run snippets with fake locals. Adapt shared bindings to
    // those locals while leaving the app statements and assertions in place.
    return source.slice(start + 2, end + 1)
      .replace(/([$\w]+):shared\.\1(?![$\w])/g, "$1")
      .replace(/\(0, shared\.([$\w]+)\)/g, "$1")
      .replace(/\bshared\.([$\w]+)/g, "$1");
  }).join("");
  return '(() => {\n  "use strict";\n\n' + body + '})();\n';
}
module.exports = { readAppSource };
