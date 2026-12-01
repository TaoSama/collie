import assert from "node:assert/strict";
import { mkdir, readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { join } from "node:path";
import { test } from "node:test";

const endpoint = process.env.COLLIE_TEST_CDP;
const screenshots = process.env.COLLIE_TEST_SCREENSHOTS;
const origin = "https://worker-ui-test.example";
const types = { html: "text/html", css: "text/css", js: "application/javascript",
  png: "image/png", svg: "image/svg+xml", webp: "image/webp", woff2: "font/woff2" };

test("worker recovery is visible and chat search opens live and historical tasks", { skip: !endpoint }, async () => {
  const require = createRequire(import.meta.url);
  const { chromium } = require(process.env.COLLIE_TEST_PLAYWRIGHT || "playwright");
  const browser = await chromium.connectOverCDP(endpoint, { noDefaults: true });
  try {
    for (const [name, width] of [["desktop", 1360], ["mobile", 390]]) {
      const mobile = name === "mobile";
      const hashIs = (hash) => (url) => url.hash === hash;
      const context = await browser.newContext({
        viewport: { width, height: 844 }, isMobile: mobile, hasTouch: mobile, reducedMotion: "reduce",
      });
      try {
        await context.route("**/*", async (route) => {
          const target = new URL(route.request().url());
          const path = target.pathname === "/demo/" ? "demo/index.html" : target.pathname.slice(1);
          const type = types[path.split(".").pop()];
          if (target.origin !== origin || !type || !/^(demo|img)\/[-\w./]+$/.test(path) || path.includes("..")) {
            return route.fulfill({ status: 404 });
          }
          try {
            return await route.fulfill({ contentType: type, body: await readFile(new URL("../../docs/" + path, import.meta.url)) });
          } catch (err) {
            if (err.code !== "ENOENT") throw err;
            return route.fulfill({ status: 404 });
          }
        });
        const page = await context.newPage();
        const errors = [];
        page.on("pageerror", (err) => errors.push(err.message));
        await page.goto(origin + "/demo/?worker-preview&clean#/collie");
        const capture = async (feature) => {
          if (!screenshots) return;
          await mkdir(screenshots, { recursive: true });
          await page.screenshot({ path: join(screenshots, `worker-${feature}-${name}.png`), animations: "disabled" });
        };
        const retry = page.locator("#crew .chip").filter({ hasText: "重试中" });
        await retry.locator(".dot.retrying").waitFor();
        await page.locator("#crew .chip").filter({ hasText: "运行出错" }).locator(".dot.error").waitFor();
        await page.evaluate(() => document.fonts.ready);
        await capture("status");
        if (mobile) await page.locator("#v-collie .back").click();
        const statusRow = (status, label) => page.locator(".side .item").filter({ hasText: label }).locator(".dot." + status);
        await statusRow("retrying", "重试中").waitFor();
        await statusRow("error", "运行出错").waitFor();
        if (mobile) {
          await statusRow("retrying", "重试中").scrollIntoViewIfNeeded();
          await capture("sidebar");
          await page.locator("#nav-collie").click();
        }
        const input = page.locator("#super-search-input");
        const open = async () => {
          if (!await input.isVisible()) await page.locator("#super-search-btn").click();
        };
        await open();
        await input.evaluate((el) => {
          el.value = "订单分";
          el.dispatchEvent(new InputEvent("input", { bubbles: true, isComposing: true }));
          el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, isComposing: true }));
        });
        assert.equal(await page.locator("#super-search-panel").isVisible(), false);
        await input.fill("订单分页");
        const options = page.locator("#super-search-list").getByRole("option");
        const live = options.filter({ hasText: "任务 · 重试中" });
        const ended = options.filter({ hasText: "任务 · 已结束" });
        await ended.waitFor();
        assert.equal(await options.count(), 2);
        assert.equal(await live.getAttribute("aria-selected"), "true");
        await capture("search");
        await live.click();
        await page.waitForURL(hashIs("#/p/w5%3Ap1"));
        await page.locator("#thread .msg.user").first().waitFor();
        await page.goBack();
        await page.waitForURL(hashIs("#/collie"));
        await open();
        await input.fill("VERIFY-PAGINATION");
        await ended.locator("mark").filter({ hasText: "verify-pagination" }).waitFor();
        await input.press("Enter");
        await page.waitForURL(hashIs("#/h/h1"));
        await page.locator("#x-thread").getByText("已补齐订单分页的边界用例，回归通过。").waitFor();
        await page.goBack();
        await page.waitForURL(hashIs("#/collie"));
        await open();
        await input.fill("分页");
        await page.locator("#super-search-list [data-hit-id]").first().waitFor();
        assert.match(await options.first().innerText(), /任务 ·/);
        assert.deepEqual(errors, []);
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      } finally {
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
});
