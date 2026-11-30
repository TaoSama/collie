import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const context = { window: {} };
vm.runInNewContext(readFileSync(new URL("../../web/workbench-text.js", import.meta.url), "utf8"), context);
const { title, line, preview, markup } = context.window.collieWorkbenchText;

test("workbench uses short human titles and does not show absolute paths in visible text", () => {
  assert.equal(title("每日技术债审查：按 /Users/alex/.collie/router/memory/notes/today.md 执行"), "每日技术债审查");
  assert.equal(title("13:00 发布评审: compare branch"), "13:00 发布评审");
  assert.equal(preview("截图见 /data00/home/alex/compare-mobile.png。"), "截图见 compare-mobile.png。");
  assert.equal(preview("请看 ~/Documents/report.md 和 C:\\Users\\alex\\log.txt"), "请看 report.md 和 log.txt");
  assert.equal(preview("请看 `/home/alex/My Notes/today.md` 和 file:///Users/alex/log.md"), "请看 today.md 和 log.md");
  assert.equal(preview("线上地址 https://example.com/a/b"), "线上地址 https://example.com/a/b");
  assert.equal(line("行1\n行2", 4), "行1…");
});

test("path chips expose the basename in normal layout and escape the tooltip", () => {
  const esc = (text) => text.replace(/[&<>"]/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[char]);
  const html = markup('<img> `/home/alex/a"b.png`', esc);
  assert.match(html, /^&lt;img&gt; <span class="wb-file-chip" title="\/home\/alex\/a&quot;b.png">a&quot;b.png<\/span>$/);
});
