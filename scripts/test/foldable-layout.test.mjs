import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { join } from "node:path";
import { test } from "node:test";

const endpoint = process.env.COLLIE_TEST_CDP;
const screenshots = process.env.COLLIE_TEST_SCREENSHOTS;
const origin = "https://collie-foldable-test.example";
const assets = new URL("../../docs/demo/", import.meta.url);
const types = {
  html: "text/html; charset=utf-8", js: "text/javascript", css: "text/css",
  svg: "image/svg+xml", png: "image/png", woff2: "font/woff2",
};
const quota = { id: "quota", label: "Claude 额度", icon_url: "icon.svg", state: "ready", status: {
  title: "Claude 额度", compact: "Claude 2/3 · 5H 94% · 7D 90% · 今日 2.64B · 缓存 98.1%",
  items: [
    { label: "Claude", value: "2/3" }, { label: "5H", value: "94%", percent: 94 },
    { label: "7D", value: "90%", percent: 90 }, { label: "今日", value: "2.64B" }, { label: "缓存", value: "98.1%" },
  ],
} };

async function openDemo(context, { width, right = 0 }) {
  const demo = await readFile(new URL("demo.js", assets), "utf8");
  const fixture = demo
    .replace("return json({ slots: [] });", `return json({ slots: ${JSON.stringify([quota])} });`)
    .replace("queued_router: 0", "queued_router: 2")
    .replace("  const pinnedIds", `
      for (const name of ["复核多机设备切换和桌面会话同步", "检查消息历史记录加载和恢复位置"]) {
        workers.push({ ...workers[0], name, pane_id: "", status: "working" });
      }
      const pinnedIds`);
  assert.notEqual(fixture, demo);
  if (width === 768) await context.addInitScript(() => localStorage.setItem("collie.sideW", "313"));
  await context.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    const path = url.pathname.slice(1) || "index.html";
    if (path === "demo.js") return route.fulfill({ contentType: types.js, body: fixture });
    const contentType = types[path.split(".").pop()];
    if (!contentType || !/^[-\w./]+$/.test(path) || path.includes("..")) return route.fulfill({ status: 404 });
    try {
      return route.fulfill({ contentType, body: await readFile(new URL(path, assets)) });
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
      return route.fulfill({ status: 404 });
    }
  });
  const page = await context.newPage();
  if (right) {
    const cdp = await context.newCDPSession(page);
    await cdp.send("Emulation.setSafeAreaInsetsOverride", { insets: { right, rightMax: right } });
  }
  await page.goto(origin + "/#/collie");
  await page.locator("#v-collie .hs-trigger").waitFor();
  await page.waitForFunction((w) => innerWidth === w && document.querySelector("#crew").childElementCount === 4, width);
  await page.evaluate(() => document.fonts.ready);
  return page;
}

async function saveScreenshot(page, name) {
  if (!screenshots) return;
  await page.screenshot({
    path: join(screenshots, name + ".png"), scale: "css", animations: "disabled",
    style: ".demo-badge { visibility: hidden; }",
  });
}

const cases = [
  { name: "709-portrait", width: 709, height: 735, touch: true, side: 0 },
  { name: "768-landscape", width: 768, height: 670, touch: true, side: 223, right: 36 },
  { name: "1024-tablet", width: 1024, height: 768, touch: true, side: 268 },
  { name: "1440-desktop", width: 1440, height: 900, touch: false, side: 300 },
];

test("Collie chat adapts to a fold-out window without changing tablet and desktop columns", { skip: !endpoint }, async (t) => {
  const require = createRequire(import.meta.url);
  const { chromium } = require(process.env.COLLIE_TEST_PLAYWRIGHT || "playwright");
  const browser = await chromium.connectOverCDP(endpoint, { noDefaults: true });
  t.after(() => browser.close());
  for (const { name, width, height, touch, side, right = 0 } of cases) {
    await t.test(name, async (subtest) => {
      const context = await browser.newContext({
        viewport: { width, height }, isMobile: touch, hasTouch: touch, deviceScaleFactor: touch ? 2.625 : 1,
        serviceWorkers: "block", reducedMotion: "reduce", locale: "zh-CN", colorScheme: "light",
      });
      subtest.after(() => context.close());
      const page = await openDemo(context, { width, right });
      const layout = await page.evaluate(() => {
        const box = (selector) => document.querySelector(selector).getBoundingClientRect();
        const meta = document.querySelector("#v-collie .d-meta");
        const quota = document.querySelector("#v-collie .hs-mobile-t");
        return {
          side: box(".side").width, chat: box("#super-thread").width,
          titleBottom: box("#v-collie .d-title").bottom, slotTop: box("#collie-hdr-slots").top,
          metaFits: meta.scrollWidth <= meta.clientWidth,
          quotaFits: quota.clientWidth > 0 && quota.scrollWidth <= quota.clientWidth,
          shellFits: document.documentElement.scrollWidth === innerWidth,
          rightEdges: ["#v-collie .d-head", "#v-collie .crew-strip", "#v-collie .viewer", "#super-composer"].map((s) => box(s).right),
          composerContentRight: box("#super-composer .cbox").right,
        };
      });
      assert.ok(Math.abs(layout.side - side) < 1, `sidebar: ${layout.side}`);
      assert.ok(layout.shellFits);
      assert.ok(layout.rightEdges.every((edge) => Math.abs(edge - width) < 1));
      const toggle = page.locator(".sidebar-toggle");
      assert.equal(await toggle.isVisible(), width === 768);
      if (width <= 768) {
        assert.ok(layout.slotTop >= layout.titleBottom, "quota uses its own row");
        assert.ok(layout.quotaFits, "the quota summary is fully visible");
        assert.ok(layout.metaFits, "metadata fits its own line boxes");
      } else {
        assert.ok(layout.slotTop < layout.titleBottom, "tablet and desktop keep the inline quota");
      }
      await saveScreenshot(page, "after-" + name);
      if (width !== 768) return;

      assert.ok(layout.chat >= 500, `safe chat width: ${layout.chat}`);
      assert.ok(layout.composerContentRight <= width - right);
      const crew = page.locator("#crew");
      await page.locator("#crew[data-more]").waitFor();
      const cdp = await context.newCDPSession(page);
      const strip = await crew.boundingBox();
      const y = Math.round(strip.y + strip.height / 2);
      const x = Math.round(strip.x + strip.width - 18);
      const distance = strip.width - 36;
      for (let swipe = 0; swipe < 2; swipe++) {
        await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] });
        for (let step = 1; step <= 8; step++) {
          await cdp.send("Input.dispatchTouchEvent", {
            type: "touchMove", touchPoints: [{ x: x - step * distance / 8, y }],
          });
        }
        await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
      }
      await page.locator("#crew:not([data-more])").waitFor();
      assert.ok(await crew.evaluate((el) => el.scrollLeft > 0));
      await saveScreenshot(page, "after-768-workers-end");
      await crew.evaluate((el) => { el.scrollLeft = 0; });
      await page.locator("#crew[data-more]").waitFor();

      await page.locator("#v-collie .hs-trigger").tap();
      const panel = page.locator("#v-collie .hs-panel");
      await panel.waitFor();
      const panelBox = await panel.boundingBox();
      assert.ok(panelBox.x >= 0 && panelBox.x + panelBox.width <= width - right);
      await page.keyboard.press("Escape");
      await panel.waitFor({ state: "hidden" });

      const composer = page.locator("#super-input");
      await composer.fill("旋转时保留这条草稿");
      await toggle.tap();
      await page.locator(".side").waitFor({ state: "hidden" });
      assert.equal(await toggle.getAttribute("aria-expanded"), "false");
      assert.equal(await composer.inputValue(), "旋转时保留这条草稿");
      await saveScreenshot(page, "after-768-sidebar-collapsed");
      await page.reload();
      await composer.waitFor();
      assert.equal(await toggle.getAttribute("aria-expanded"), "false");
      assert.equal(await page.locator(".side").isVisible(), false);
      await page.setViewportSize({ width: 709, height: 735 });
      await toggle.waitFor({ state: "hidden" });
      await page.setViewportSize({ width: 1024, height: 768 });
      await page.locator(".side").waitFor();
      assert.equal(await toggle.isVisible(), false);
      await page.setViewportSize({ width, height });
      await toggle.waitFor();
      assert.equal(await page.locator(".side").isVisible(), false);

      await page.goto(origin + "/#/auto");
      await page.locator("#v-auto .sidebar-toggle").waitFor();
      await toggle.tap();
      await page.locator(".side").waitFor();
      await page.locator("#nav-collie").tap();
      await page.locator("#v-collie .sidebar-toggle").waitFor();
      assert.equal(await toggle.getAttribute("aria-expanded"), "true");
    });
  }
});
