import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";

// Run with COLLIE_TEST_CDP and, if needed, COLLIE_TEST_PLAYWRIGHT after scripts/demo.sh.
const endpoint = process.env.COLLIE_TEST_CDP;
const screenshots = process.env.COLLIE_TEST_SCREENSHOTS;
const origin = "https://collie-inbox-test.example";
const contentTypes = {
  html: "text/html; charset=utf-8", js: "text/javascript", css: "text/css",
  svg: "image/svg+xml", png: "image/png", woff2: "font/woff2",
};

function mockTopicGroup() {
  const demoFetch = window.fetch;
  const conv = { id: "larkx:example", chat: "example", ext: "larkx", kind: "group", label: "飞书", name: "示例话题群", unread: 5 };
  const make = (i, kind = "topic") => {
    const text = {
      topic: `示例话题 ${i}\n这是用于验证话题列表的示例内容。`,
      plain: `示例消息 ${i}`,
      recalled: "撤回了一条消息",
      system: "示例系统消息",
    }[kind];
    return {
      id: kind + "-" + i, text,
      at: new Date(Date.UTC(2026, 10, i < 10 ? 27 : 28, 8, i)).toISOString(),
      sender_name: "示例成员 " + (i % 3 + 1),
      sender: "example-" + i % 3,
      ...(kind === "topic" ? { thread_id: "thread-" + i } : {}),
      ...(["recalled", "system"].includes(kind) ? { view: { kind, nodes: [{ kind: "text", text }] } } : {}),
    };
  };
  let msgs = Array.from({ length: 19 }, (_, i) => make(i, { 9: "system", 15: "recalled", 16: "plain" }[i]));
  let seen = false;
  const json = (data) => new Response(JSON.stringify(data), { headers: { "Content-Type": "application/json" } });
  window.fetch = async (input, init) => {
    const { pathname } = new URL(input, location.href);
    if (pathname === "/api/inbox") return json({ convs: [{ ...conv, unread: seen ? 0 : conv.unread }] });
    if (pathname === "/api/inbox/lark-action") return json({ msgs: [] });
    if (pathname === "/api/inbox/conv") {
      if (init?.method === "POST") { seen = true; return json({ conv }); }
      if (window.delayTopicFeed) {
        await new Promise((resolve) => { window.releaseTopicFeed = resolve; });
        window.delayTopicFeed = false;
        msgs = [...msgs, make(19)];
      }
      return json({ conv, msgs, lark: { topic_mode: true } });
    }
    return demoFetch(input, init);
  };
}

test("mobile topic feed spaces mixed messages and restores its place on return", { skip: !endpoint }, async () => {
  const require = createRequire(import.meta.url);
  const { chromium } = require(process.env.COLLIE_TEST_PLAYWRIGHT || "playwright");
  const browser = await chromium.connectOverCDP(endpoint, { noDefaults: true });
  try {
    const viewport = { width: 390, height: 844 };
    const context = await browser.newContext({ viewport, isMobile: true, hasTouch: true, serviceWorkers: "block" });
    try {
      await context.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (url.origin !== origin) return route.abort();
        const path = url.pathname === "/" ? "index.html" : url.pathname.slice(1);
        const contentType = contentTypes[path.split(".").pop()];
        if (!/^[-\w./]+$/.test(path) || path.includes("..") || !contentType) return route.fulfill({ status: 404 });
        try {
          const body = await readFile(new URL("../../docs/demo/" + path, import.meta.url));
          return route.fulfill({
            contentType,
            body: path === "demo.js" ? body.toString() + "\n(" + mockTopicGroup.toString() + ")();" : body,
          });
        } catch (error) {
          if (error.code !== "ENOENT") throw error;
          return route.fulfill({ status: 404 });
        }
      });
      const page = await context.newPage();
      await page.goto(origin + "/#/auto");
      await page.getByText("示例话题群", { exact: true }).tap();
      const feed = page.getByRole("list", { name: "话题列表" });
      await feed.locator("[data-unread-anchor]").waitFor({ state: "attached" });
      assert.ok(await feed.locator(".conv-day").count());
      assert.equal(await feed.locator(".conv-sys").textContent(), "示例系统消息");
      assert.equal(await feed.locator('[data-msg-id="recalled-15"] .conv-bubble').textContent(), "撤回了一条消息");
      const unreadY = await feed.evaluate((el) => el.querySelector("[data-unread-anchor]").getBoundingClientRect().top - el.getBoundingClientRect().top);

      for (const skin of ["linear", "codex", "kami", ""]) {
        for (const theme of ["dark", "light"]) {
          await page.evaluate(({ skin, theme }) => {
            document.documentElement.dataset.theme = theme;
            if (skin) document.documentElement.dataset.skin = skin;
            else delete document.documentElement.dataset.skin;
          }, { skin, theme });
          const gaps = await feed.evaluate((el) => {
            const bounds = (row) => {
              if (!row.matches(".conv-msg")) return row.getBoundingClientRect();
              return {
                top: row.querySelector(".conv-ava").getBoundingClientRect().top,
                bottom: row.querySelector(".conv-bubble").getBoundingClientRect().bottom,
              };
            };
            const rows = [...el.children];
            return rows.slice(1).map((row, i) => bounds(row).top - bounds(rows[i]).bottom);
          });
          assert.ok(gaps.length > 5);
          assert.ok(gaps.every((gap) => gap === 10), `${skin || "default"}/${theme}: ${gaps}`);
        }
      }
      if (screenshots) {
        await feed.evaluate((el) => { el.scrollTop = 0; });
        await page.screenshot({
          path: join(screenshots, "inbox-topic-fix-mobile.png"),
          animations: "disabled",
          style: ".demo-badge { visibility: hidden; }",
        });
      }

      const card = feed.locator('[data-msg-id="topic-12"] h3 button');
      const position = () => feed.evaluate((el) => ({
        top: el.scrollTop,
        cardY: el.querySelector('[data-msg-id="topic-12"]').getBoundingClientRect().top - el.getBoundingClientRect().top,
      }));
      await card.evaluate((el) => el.scrollIntoView({ block: "center" }));
      const before = await position();
      assert.ok(before.top > 0);
      await card.tap();
      const detail = page.getByRole("list", { name: "话题详情" });
      await detail.waitFor();
      await page.evaluate(() => { window.delayTopicFeed = true; });
      await page.waitForFunction(() => window.releaseTopicFeed);
      await page.goBack();
      await feed.waitFor();
      assert.deepEqual(await position(), before);

      await page.evaluate(() => window.releaseTopicFeed());
      await feed.locator('[data-msg-id="topic-19"]').waitFor({ state: "attached" });
      const refreshed = await position();
      assert.ok(refreshed.top > before.top);
      assert.ok(Math.abs(refreshed.cardY - before.cardY) < 1);

      await card.tap();
      await detail.waitFor();
      await page.getByRole("button", { name: "返回会话", exact: true }).tap();
      await feed.waitFor();
      assert.deepEqual(await position(), refreshed);
      await page.getByRole("button", { name: "返回会话列表", exact: true }).tap();
      await page.getByText("示例话题群", { exact: true }).tap();
      await feed.waitFor();
      assert.equal(await feed.locator("[data-unread-anchor]").count(), 0);
      assert.equal(await feed.evaluate((el) => el.scrollTop), 0);

      assert.ok(Math.abs(unreadY - 12) < 1, `initial unread anchor was ${unreadY}px from the top`);
    } finally {
      await context.close();
    }
  } finally {
    await browser.close();
  }
});
