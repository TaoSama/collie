import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { test } from "node:test";
import vm from "node:vm";
import { appStyles } from "./app-assets.mjs";

const read = (path) => readFileSync(new URL("../../" + path, import.meta.url), "utf8");
const context = vm.createContext({ window: {} });
for (const file of ["icons.js", "markdown.js", "rich-content.js", "highlight.js"]) {
  vm.runInContext(read("web/" + file), context);
}
const { createRenderer, esc } = context.window.collieMarkdown;
const highlighter = context.window.collieHighlight.createHighlighter(esc);
const md = createRenderer({ ...highlighter });

test("rich message syntax is opt-in and isolated from the preview cache", () => {
  const text = ["> [!WARNING]", "> Check the **threshold**", "", "- [x] desktop", "- [ ] phone", "",
    "<kbd>Enter</kbd> ==focus== [[Build|& <safe>]]"].join("\n");
  assert.match(md(text), /<blockquote>\[!WARNING\]<\/blockquote>/);
  const html = md(text, { rich: true });
  assert.match(html, /<aside class="rich-callout" data-tone="warning">.*Check the <strong>threshold<\/strong>/);
  assert.match(html, /checkbox" disabled checked aria-label="已完成"/);
  assert.match(html, /checkbox" disabled aria-label="待完成"/);
  assert.match(html, /<kbd>Enter<\/kbd> <mark class="rich-mark">focus<\/mark>/);
  assert.match(html, /data-rich-entity="&amp; &lt;safe&gt;"/);
  const external = createRenderer({ ...highlighter, externalContent: true });
  assert.equal(external(text, { rich: true }), md(text));
});

test("only highlights bounded prose after code and URLs are protected", () => {
  const source = [
    "a == 1 && b == 2",
    "a==1&&b==2",
    "===red===",
    "https://example.test/?a=YQ==&b=Yg==",
    "[下载](https://example.test/?a=YQ==&b=Yg==)",
    "`==code==`",
  ].join("\n");
  assert.equal(md(source, { rich: true }), md(source));
  assert.match(md("重点是 ==测试通过==，继续", { rich: true }), /<mark class="rich-mark">测试通过<\/mark>/);
  assert.match(md("==好==", { rich: true }), /<mark class="rich-mark">好<\/mark>/);
});

test("supports five callout tones and preserves ordinary quotations", () => {
  for (const level of ["NOTE", "TIP", "IMPORTANT", "WARNING", "CAUTION"]) {
    assert.match(md(`> [!${level}] Details`, { rich: true }), new RegExp(`data-tone="${level.toLowerCase()}"[^]*Details`));
  }
  assert.equal(md("> first\n> second", { rich: true }), "<blockquote>first</blockquote><blockquote>second</blockquote>");
});

test("renders a callout only once after collecting continuation lines", () => {
  const rich = context.window.collieRichContent;
  const render = rich.callout;
  let renders = 0;
  rich.callout = (...args) => { renders++; return render(...args); };
  try {
    const html = md("> [!TIP] First line\n> Second line", { rich: true });
    assert.match(html, /First line<br>Second line/);
    assert.equal(renders, 1);
  } finally {
    rich.callout = render;
  }
});

test("renders typed blocks and stores visual markup as escaped source", () => {
  const text = [
    "```kpi", "P95 | 14 ms | Down <1 ms", "```", "",
    "```timeline", "done | Deploy", "running | Verify", "```", "",
    "```svg Trend", '<svg onload="alert(1)"></svg>', "```", "",
    "```html-card Review", "<script>window.result = true</script>", "```",
  ].join("\n");
  const html = md(text, { rich: true });
  assert.match(html, /<dt>P95<\/dt><dd>14 ms<\/dd><dd class="rich-kpi-note">Down &lt;1 ms/);
  assert.match(html, /data-step="running" aria-current="step"/);
  assert.match(html, /<pre class="rich-source" hidden>&lt;svg onload=&quot;alert\(1\)&quot;&gt;/);
  assert.match(html, /<pre class="rich-source" hidden>&lt;script&gt;window.result/);
  assert.doesNotMatch(html, /<script>|<svg onload/);
  assert.match(md("```html\n<p>Example</p>\n```", { rich: true }), /<pre><code data-lang="html">/);
  assert.match(md("```timeline\nunknown | Verify\n```", { rich: true }), /<pre><code>unknown/);
});

// A container reaches the fixture via its host bridge. Keep the browser URL
// on localhost so its secure-context service worker works over HTTP.
const endpoint = process.env.COLLIE_TEST_CDP;
const fixtureHost = process.env.COLLIE_TEST_RICH_HOST || "127.0.0.1";
test("isolates HTML, cleans SVG and renders Mermaid offline with the app service worker", { skip: !endpoint }, async (t) => {
  const require = createRequire(import.meta.url);
  const { chromium } = require(process.env.COLLIE_TEST_PLAYWRIGHT || "playwright");
  const refs = [...read("web/index.html").matchAll(/<(?:script|link)\b[^>]*\s(?:src|href)="(\/[^"]+)"/g)].map((m) => m[1]);
  const deferred = read("internal/collie/server_web.go").split("var deferredShellFiles = []string{")[1].split("}")[0];
  const assets = ["/", ...refs, ...[...deferred.matchAll(/"([^"]+)"/g)].map((m) => m[1])];
  const main = `<!doctype html><meta charset="utf-8">${[...appStyles, "/rich-text.css"].map((path) => `<link rel="stylesheet" href="${path}">`).join("")}
    <main id="thread"></main>
    ${["icons", "markdown", "rich-content", "rich-text"].map((name) => `<script src="/${name}.js"></script>`).join("")}`;
  const sw = read("web/sw.js").replace("__BUILD__", "rich-test").replace('["__SHELL__"]', JSON.stringify(assets));
  const requests = [];
  const server = createServer((req, res) => {
    const { pathname: path } = new URL(req.url, "http://localhost");
    requests.push(path);
    if (path === "/") { res.setHeader("Content-Type", "text/html"); return res.end(main); }
    if (path === "/sw.js") { res.setHeader("Content-Type", "text/javascript"); return res.end(sw); }
    if (!assets.includes(path)) { res.statusCode = 404; return res.end(); }
    if (path.endsWith(".js")) res.setHeader("Content-Type", "text/javascript");
    if (path.endsWith(".css")) res.setHeader("Content-Type", "text/css");
    res.end(readFileSync(new URL("../../web" + path, import.meta.url)));
  });
  await new Promise((resolve) => server.listen(0, fixtureHost, resolve));
  t.after(() => new Promise((resolve) => { server.close(resolve); server.closeAllConnections(); }));
  const browser = await chromium.connectOverCDP(endpoint, { noDefaults: true });
  const port = server.address().port;
  const proxy = fixtureHost === "127.0.0.1" ? undefined : { server: `http://${fixtureHost}:${port}`, bypass: "<-loopback>" };
  const isolated = await browser.newContext({ serviceWorkers: "allow", proxy });
  t.after(async () => { await isolated.close(); await browser.close(); });
  const page = await isolated.newPage();
  page.on("console", (event) => { if (event.type() === "warning") t.diagnostic(event.text()); });
  await page.goto(`http://localhost:${port}/`);
  await page.evaluate(() => navigator.serviceWorker.register("/sw.js"));
  await page.waitForFunction(() => navigator.serviceWorker.controller !== null);
  await isolated.setOffline(true);
  await page.reload();
  const src = [
    "```mermaid Demo flow", "flowchart LR", "A[Start] --> B[Done]", "%% @note A Check first", "```", "",
    "```svg Safe chart", '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 30" onload="window.test = false">',
    '<defs><linearGradient id="r"><stop offset="1" stop-color="red"/></linearGradient></defs>',
    '<rect width="100" height="30" fill="url(#r)" data-note="Sample 32" aria-label="Sample"/>',
    '<rect width="10" height="10" fill="url(https://outside.test/paint)" style="fill: black"/>',
    '<foreignObject width="10" height="10"><iframe src="https://outside.test"></iframe></foreignObject>',
    '<script>window.test = false</script><use href="https://outside.test/shape.svg#c"/></svg>', "```", "",
    "```html-card Review", '<meta http-equiv="refresh" content="0; URL=https://outside.test">',
    '<details><summary onclick="top.test=false">Options</summary><p>Read me</p></details>',
    '<label><input type="checkbox">Confirm</label><form action="https://outside.test"><input type="submit"></form>',
    '<script>window.test = false</script><a href="https://outside.test">Bad link</a>', "```",
  ].join("\n");
  await page.evaluate((text) => {
    const md = window.collieMarkdown.createRenderer({ detectCodeLang: () => null });
    const thread = document.querySelector("#thread");
    window.redraw = (suffix = "") => {
      window.collieRichText.replaceThread(thread, `<div class="say"><span class="avatar"></span><article class="msg assistant" data-id="t1">${md(text, { rich: true })}</article></div>${suffix}`);
    };
    window.redraw();
  }, src);
  const diagram = page.frameLocator("iframe.rich-diagram");
  await diagram.locator("svg").waitFor();
  await diagram.getByRole("button", { name: "Start" }).click();
  assert.equal(await diagram.getByRole("status").textContent(), "Check first");
  assert.equal(await page.evaluate(() => {
    const frame = document.querySelector(".rich-diagram");
    const oldWindow = frame.contentWindow;
    window.redraw('<div class="say"><span class="avatar"></span><article class="msg assistant" data-id="t2">New message</article></div>');
    window.redraw('<div class="say"><span class="avatar"></span><article class="msg assistant" data-id="t3">Another message</article></div>');
    return frame.isConnected && frame.contentWindow === oldWindow && !document.querySelector('[data-id="t2"]');
  }), true);
  assert.equal(await page.locator('[data-id="t3"]').textContent(), "Another message");
  assert.equal(await diagram.getByRole("status").textContent(), "Check first");
  await page.getByRole("button", { name: "放大流程图" }).click();
  await page.locator(".rich-dialog").frameLocator("iframe").locator("svg").waitFor();
  await page.getByRole("button", { name: "关闭", exact: true }).click();

  const svg = page.locator('[data-rich-card="svg"] svg');
  await svg.getByRole("button", { name: "Sample" }).click();
  assert.equal(await page.locator('[data-rich-card="svg"] [role="status"]').textContent(), "Sample 32");
  assert.equal(await svg.locator("script, foreignObject, use, [onload], [style]").count(), 0);
  assert.match(await svg.locator("rect").first().getAttribute("fill"), /^url\(#rich-svg-\d+-r\)$/);
  assert.equal(await svg.locator("rect").last().getAttribute("fill"), null);

  const sandbox = page.locator("iframe.rich-html-card");
  assert.equal(await sandbox.getAttribute("sandbox"), "");
  assert.equal(await sandbox.evaluate((frame) => frame.contentDocument), null);
  const html = page.frameLocator("iframe.rich-html-card");
  await html.getByText("Options").click();
  await html.getByText("Read me").waitFor();
  await html.getByRole("checkbox", { name: "Confirm" }).check();
  assert.equal(await html.locator("script, a, form, [onclick]").count(), 0);
  const light = await html.locator("body").evaluate((el) => getComputedStyle(el).color);
  await page.evaluate(() => new Promise((resolve) => {
    document.querySelector("iframe.rich-html-card").addEventListener("load", resolve, { once: true });
    document.documentElement.dataset.theme = "dark";
  }));
  assert.notEqual(await html.locator("body").evaluate((el) => getComputedStyle(el).color), light);
  assert.equal(requests.filter((path) => path === "/vendor/mermaid/mermaid.tiny.js").length, 1);
});
