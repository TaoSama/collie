import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const context = vm.createContext({ window: {} });
for (const file of ["markdown.js", "highlight.js"]) {
  vm.runInContext(readFileSync(new URL(`../../web/${file}`, import.meta.url), "utf8"), context);
}
const { createRenderer, esc } = context.window.collieMarkdown;
const md = createRenderer({
  filePattern: /(?!)/g, imagePattern: /\.(png|jpg)$/, thumbnailURL: () => "",
  ...context.window.collieHighlight.createHighlighter(esc),
});
const reply = (src) => md(src, { session: true });

test("separates headings and merges adjacent quote lines in session replies", () => {
  const src = "# One\n## Two\n### Three\n#### Four\n\n> **First**\n>\n> Second\n\n> Separate";
  assert.equal(reply(src), "<h1>One</h1><h2>Two</h2><h3>Three</h3><h4>Four</h4>"
    + "<blockquote><strong>First</strong><br><br>Second</blockquote><blockquote>Separate</blockquote>");
  assert.match(md(src), /<h2>One<\/h2>.*<blockquote><strong>First<\/strong><\/blockquote>/);
});

test("right-aligns numeric columns and honors explicit table alignment", () => {
  const src = "| Sample | Count | Rate | Mixed | Empty |\n| --- | --- | :---: | --- | --- |\n"
    + "| A | 12 | 2.5% | 8 | |\n| B | -1,204 | 10% | 1 item | |";
  const html = reply(src);
  assert.match(html, /<th>Sample<\/th><th class="md-number" style="text-align:right">Count<\/th>/);
  assert.match(html, /<th class="md-number" style="text-align:center">Rate<\/th><th>Mixed<\/th><th>Empty<\/th>/);
  assert.match(html, /<td class="md-number" style="text-align:right">-1,204<\/td>/);
  assert.match(reply("| Name | Code |\n| --- | :--- |\n| A | 123 |"), /style="text-align:left">123<\/td>/);
  assert.doesNotMatch(md(src), /md-number/);
});

test("adds a code toolbar and only closes fences on a matching standalone line", () => {
  const src = ["````text", "echo ```", "```", "```` trailing", "<tag>", "`````  ", "after"].join("\n");
  const html = reply(src);
  assert.match(html, /class="md-code-bar"><span>text<\/span><button[^>]+>复制<\/button>/);
  assert.match(html, /<pre><code>echo ```\n```\n```` trailing\n&lt;tag&gt;<\/code><\/pre><\/div><p>after<\/p>/);
  assert.match(reply("~~~go\r\npackage main\r\n~~~"), /<span>Go<\/span>.*data-lang="go"/);
  assert.match(reply("``` <unsafe>\n partial"), /<span>&lt;unsafe&gt;<\/span>.*<pre><code> partial<\/code><\/pre>/);
  assert.match(reply("```\n"), /<span>纯文本<\/span>/);
  assert.doesNotMatch(md("```go\npackage main\n```"), /md-code/);
});

test("file preview keeps source lines across tables, fences, math and CRLF", () => {
  const src = ["# Heading", "", "one", "two", "", "| A | B |", "|---|---|", "| a | b |",
    "", "```go", "package main", "```", "", "$$", "x^2", "$$", "", "- item"].join("\r\n");
  const html = md(src, { sourceLines: true });
  assert.match(html, /<h2 data-source-line="1">Heading/);
  assert.match(html, /<span data-source-line="3">one<\/span><br><span data-source-line="4">two/);
  assert.match(html, /<tr data-source-line="6"><th>A/);
  assert.match(html, /<tr data-source-line="8"><td>a/);
  assert.match(html, /<pre data-source-line="10" data-source-end="12">/);
  assert.match(html, /<div data-source-line="14" data-source-end="16" class="md-math/);
  assert.match(html, /<li data-source-line="18">item/);
  assert.doesNotMatch(md(src), /data-source-line/);
});

test("renders relative file links only in file previews", () => {
  const render = createRenderer({
    fileLinkAttrs: (_raw, escaped) => `href="#" data-path="${escaped}"`,
    imagePattern: /\.png$/,
    ...context.window.collieHighlight.createHighlighter(esc),
  });
  const src = '[sibling](other.md) [dot](./x.md) [parent](../a%20b.md#section) '
    + '[absolute](/tmp/report.md) [site](https://example.com) [anchor](#section) [mail](mailto:hello@example.com)';
  const preview = render(src, { relativeFiles: true });
  assert.deepEqual([...preview.matchAll(/data-relative-file="([^"]+)"/g)].map(m => m[1]),
    ["other.md", "./x.md", "../a b.md"]);
  assert.match(preview, /data-path="\/tmp\/report.md"/);
  assert.match(preview, /href="https:\/\/example.com" target="_blank"/);
  assert.match(preview, /\[anchor\]\(#section\)/);
  assert.match(preview, /\[mail\]\(mailto:hello@example.com\)/);
  assert.doesNotMatch(render(src), /data-relative-file/);
});

test("renders validated inbox links in the current app tab", () => {
  const { inboxLink } = context.window.collieMarkdown;
  const href = "#/inbox/github/owner%2Frepo%23412?draft=e12";
  assert.equal(inboxLink(href).id, "owner/repo#412");
  assert.equal(inboxLink(href).draft, "e12");
  assert.equal(md(`[打开草稿](${href})`), `<p><a href="${href}">打开草稿</a></p>`);
  for (const invalid of [
    "#/inbox/github/%FF", "#/inbox/larkx/%0D", "#/inbox/larkx/c?next=https://example.com",
    "#/inbox/unknown/c", "#/inbox/github/%", "#/inbox/larkx/c&quot;onclick=x",
  ]) {
    assert.equal(inboxLink(invalid), null, invalid);
    assert.doesNotMatch(md(`[打开草稿](${invalid})`), /href="#\/inbox/);
  }
});

test("Feishu topic links carry the root message in their own segment", () => {
  const { inboxLink } = context.window.collieMarkdown;
  const href = "#/inbox/larkx/oc_1/om_root?draft=e12";
  assert.equal(inboxLink(href).topic, "om_root");
  assert.equal(inboxLink(href).draft, "e12");
  assert.equal(md(`[打开话题](${href})`), `<p><a href="${href}">打开话题</a></p>`);
  assert.equal(inboxLink("#/inbox/github/item/om_root"), null);
  assert.equal(inboxLink("#/inbox/lark-bot/oc_1/om_root"), null);
  assert.equal(inboxLink("#/inbox/larkx/oc_1/om_root?extra=1"), null);
});
