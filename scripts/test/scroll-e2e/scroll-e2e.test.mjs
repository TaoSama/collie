// Real-browser pixel regression for the unified main-chat scroll architecture.
//
// It serves the actual web/ tree with a fetch/EventSource harness injected
// before boot, then drives deterministic conversations through Playwright and
// asserts viewport-absolute anchoring (drift <= 1px), keyed DOM reuse,
// navigation immunity to background SSE frames and zero console errors.
//
// Enable with environment variables (mirrors p0-headless-e2e.test.mjs):
//   COLLIE_TEST_PLAYWRIGHT=/path/to/playwright-core   (module entry)
//   COLLIE_TEST_CHROMIUM=/path/to/chrome              (optional; else bundled)
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { existsSync, readFileSync, statSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { join, extname, normalize } from "node:path";
import { test } from "node:test";

const playwrightPath = process.env.COLLIE_TEST_PLAYWRIGHT;
const canRunBrowser = !!playwrightPath;
const webRoot = fileURLToPath(new URL("../../../web/", import.meta.url));
const harnessPath = fileURLToPath(new URL("./harness.js", import.meta.url));
const harnessScript = readFileSync(harnessPath, "utf8");

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".woff2": "font/woff2",
  ".json": "application/json",
  ".webmanifest": "application/manifest+json",
};

function withServer(run) {
  const server = createServer((req, res) => {
    const url = new URL(req.url, "http://harness");
    if (url.pathname === "/__e2e/harness.js") {
      res.setHeader("content-type", MIME[".js"]);
      return res.end(harnessScript);
    }
    const rel = decodeURIComponent(url.pathname.slice(1)) || "index.html";
    const file = normalize(join(webRoot, rel));
    if (!file.startsWith(webRoot) || !existsSync(file) || !statSync(file).isFile()) {
      res.statusCode = 404;
      return res.end("not found: " + rel);
    }
    res.setHeader("content-type", MIME[extname(file)] || "application/octet-stream");
    let body = readFileSync(file);
    if (rel === "index.html") {
      body = body.toString("utf8").replace(
        "<head>",
        '<head>\n<script src="/__e2e/harness.js"></script>',
      );
    }
    res.end(body);
  });
  return new Promise((resolve, reject) => {
    server.listen(0, "127.0.0.1", async () => {
      const origin = `http://127.0.0.1:${server.address().port}`;
      try { await run(origin); resolve(); } catch (e) { reject(e); } finally { server.close(); }
    });
  });
}

async function launchBrowser(chromium, viewport, theme) {
  const executablePath = process.env.COLLIE_TEST_CHROMIUM;
  const browser = await chromium.launch(executablePath ? { executablePath } : undefined);
  const context = await browser.newContext({ viewport });
  if (theme) {
    await context.addInitScript((t) => localStorage.setItem("collie.theme", JSON.stringify(t)), theme);
  }
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push("pageerror: " + e.message));
  page.on("console", (m) => { if (m.type() === "error") errors.push("console: " + m.text()); });
  return {
    context, page, errors,
    async goto(origin) {
      await page.goto(origin + "/#/collie", { waitUntil: "load" });
      await page.waitForFunction(() => document.querySelector("#app") && !document.querySelector("#app").hidden, { timeout: 8000 });
      await page.evaluate(() => window.__e2e.nextFrame());
    },
    close: () => browser.close(),
  };
}

const round = (n) => Math.round(n * 10) / 10;
const nf = (page) => page.evaluate(() => window.__e2e.nextFrame());

test("desktop: jump anchoring, async growth, keyed reuse, SSE immunity, shrink and banner stability",
  { skip: !canRunBrowser }, async () => {
    const { chromium } = createRequire(import.meta.url)(playwrightPath);
    await withServer(async (origin) => {
      const h = await launchBrowser(chromium, { width: 1280, height: 800 });
      const page = h.page;
      try {
        await h.goto(origin);

        // 1. Precise jump then +350px/+520px growth above target = 0 drift.
        const ids = await page.evaluate(() => window.__e2e.dom.seedConversation(40));
        await nf(page);
        const target = ids[29];
        await page.evaluate((id) => { location.hash = "#/collie?entry=" + id; }, target);
        await page.waitForTimeout(800);
        const landed = await page.evaluate((id) => window.__e2e.dom.metrics(id), target);
        const vp = await page.evaluate(() => window.__e2e.dom.viewport());
        assert.ok(Math.abs(landed.top - vp.h / 2) < 40, "jump lands near center");
        const before = await page.evaluate((id) => window.__e2e.dom.metrics(id), target);
        await page.evaluate((id) => window.__e2e.dom.growInside(id, 350), ids[27]);
        await nf(page); await page.waitForTimeout(150);
        let after = await page.evaluate((id) => window.__e2e.dom.metrics(id), target);
        assert.equal(round(Math.abs(after.top - before.top)), 0, "+350px growth above target");
        await page.evaluate((id) => window.__e2e.dom.growInside(id, 520), ids[27]);
        await nf(page); await page.waitForTimeout(120);
        after = await page.evaluate((id) => window.__e2e.dom.metrics(id), target);
        assert.equal(round(Math.abs(after.top - before.top)), 0, "continued growth stays pinned");

        // 2. Keyed nodes survive SSE frames and tail inserts.
        const watch = ids[20];
        const nodeRef = await page.evaluateHandle((id) => window.__e2e.dom.msgEl(id), watch);
        await page.evaluate(() => window.__e2e.push());
        await nf(page);
        assert.ok(await page.evaluate(([id, node]) => window.__e2e.dom.msgEl(id) === node, [watch, nodeRef]),
          "SSE frame reuses the watched node");
        const beforeKids = await page.evaluate(() => document.querySelector("#super-thread").children.length);
        await page.evaluate(() => {
          const e = window.__e2e;
          const list = [...e.raw.entries, e.talkEntry("collie", "新到达的尾部消息。")];
          e.setEntries(list); e.setRead(e.buildRead(list[list.length - 1].id));
        });
        await nf(page);
        assert.ok(await page.evaluate(([id, node]) => window.__e2e.dom.msgEl(id) === node, [watch, nodeRef]),
          "tail insert keeps existing node");
        assert.ok((await page.evaluate(() => document.querySelector("#super-thread").children.length)) > beforeKids);

        // 3. Long smooth jump survives a mid-flight SSE frame.
        const longIds = await page.evaluate(() => window.__e2e.dom.seedConversation(60));
        await nf(page);
        await page.evaluate(() => { const s = window.__e2e.dom.scroller(); s.scrollTop = s.scrollHeight; });
        const jump = page.evaluate((id) => new Promise((resolve) => {
          location.hash = "#/collie?entry=" + id;
          setTimeout(() => resolve(window.__e2e.dom.metrics(id)), 1500);
        }), longIds[5]);
        await page.waitForTimeout(150);
        await page.evaluate(() => window.__e2e.push());
        const landed2 = await jump;
        const vp2 = await page.evaluate(() => window.__e2e.dom.viewport());
        assert.ok(Math.abs(landed2.top - vp2.h / 2) < 80, "mid-flight SSE does not cut the jump");

        // 4. Near-bottom unread reader is not yanked to bottom on shrink.
        const uids = await page.evaluate(() => window.__e2e.dom.seedConversation(40, 30));
        await nf(page);
        const uwatch = uids[33];
        await page.evaluate(() => {
          const s = window.__e2e.dom.scroller(); s.scrollTop = s.scrollHeight - s.clientHeight - 60;
        });
        await nf(page);
        const ub = await page.evaluate((id) => window.__e2e.dom.metrics(id), uwatch);
        await page.evaluate(() => { const s = window.__e2e.dom.scroller(); s.style.height = (s.clientHeight - 90) + "px"; });
        await nf(page); await page.waitForTimeout(120);
        const ua = await page.evaluate((id) => window.__e2e.dom.metrics(id), uwatch);
        const dist = await page.evaluate(() => {
          const s = window.__e2e.dom.scroller(); return s.scrollHeight - s.scrollTop - s.clientHeight;
        });
        assert.ok(dist > 8 && Math.abs(ua.top - ub.top) <= 2, "shrink does not yank unread reader");
        await page.evaluate(() => { window.__e2e.dom.scroller().style.height = ""; });

        // 5. No horizontal overflow, zero errors.
        assert.ok(!(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)));
        assert.deepEqual(h.errors, []);

        // 6. Topic headers are keyed rows in one pass.
        await page.evaluate(() => {
          const e = window.__e2e; const list = [];
          for (let i = 1; i <= 12; i++) {
            const entry = e.talkEntry(i % 2 ? "user" : "collie", "话题消息 " + i, { ago: i });
            entry.topic = i <= 6 ? "话题甲" : "话题乙"; list.push(entry);
          }
          e.raw.topics = [{ name: "话题甲", color: 1, ids: list.slice(0, 6).map((x) => x.id) },
            { name: "话题乙", color: 2, ids: list.slice(6).map((x) => x.id) }];
          e.setEntries(list); e.setRead(e.buildRead(list[list.length - 1].id));
        });
        await nf(page); await page.waitForTimeout(200);
        assert.equal(await page.evaluate(() => document.querySelectorAll("#super-thread .pt-seg").length), 2);

        // 7. Decided banner toggle does not shift the anchored card.
        await page.reload({ waitUntil: "load" });
        await page.waitForFunction(() => document.querySelector("#app") && !document.querySelector("#app").hidden, { timeout: 8000 });
        await nf(page);
        const bIds = await page.evaluate(() => window.__e2e.dom.seedConversation(30));
        await nf(page);
        const bTarget = bIds[20];
        await page.evaluate((id) => { location.hash = "#/collie?entry=" + id; }, bTarget);
        await page.waitForTimeout(700);
        const bb = await page.evaluate((id) => window.__e2e.dom.metrics(id), bTarget);
        await page.evaluate(() => { document.querySelector("#decided").hidden = false; });
        await nf(page); await page.waitForTimeout(120);
        const bs = await page.evaluate((id) => window.__e2e.dom.metrics(id), bTarget);
        await page.evaluate(() => { document.querySelector("#decided").hidden = true; });
        await nf(page);
        const bh = await page.evaluate((id) => window.__e2e.dom.metrics(id), bTarget);
        assert.ok(Math.abs(bs.top - bb.top) <= 1 && Math.abs(bh.top - bb.top) <= 1, "banner toggle is layout-neutral");

        // 8. loadOlder prepends history without moving the watched card.
        await page.reload({ waitUntil: "load" });
        await page.waitForFunction(() => document.querySelector("#app") && !document.querySelector("#app").hidden, { timeout: 8000 });
        await nf(page);
        const oIds = await page.evaluate(() => window.__e2e.dom.seedConversation(30));
        await nf(page);
        const oWatch = oIds[10];
        await page.evaluate((id) => { location.hash = "#/collie?entry=" + id; }, oWatch);
        await page.waitForTimeout(700);
        const ob = await page.evaluate((id) => window.__e2e.dom.metrics(id), oWatch);
        await page.evaluate(() => {
          const e = window.__e2e; const edge = e.raw.entries[0].id;
          const list = Array.from({ length: 8 }, (_, i) => {
            const x = e.talkEntry("user", "历史 h" + i, { ago: 700 + i }); x.id = "h" + (i + 1); return x;
          });
          e.dom.seedOlderPage(edge, list);
        });
        await page.evaluate(() => document.querySelector("#super-thread")._loadMore());
        await nf(page); await page.waitForTimeout(300);
        assert.equal(await page.evaluate(() => document.querySelectorAll('#super-thread .msg[data-id^="h"]').length), 8);
        const oa = await page.evaluate((id) => window.__e2e.dom.metrics(id), oWatch);
        assert.ok(Math.abs(oa.top - ob.top) <= 1, "prepended history keeps the card in place");

        // 9. A real iframe inside a managed row must never reload on SSE frames.
        const pIds = await page.evaluate(() => window.__e2e.dom.seedConversation(24));
        await nf(page);
        await page.evaluate((id) => window.__e2e.dom.injectProbeIframe(id), pIds[10]);
        await page.waitForFunction(() => {
          const f = document.querySelector("iframe.e2e-probe-frame");
          if (!f) return false;
          if (!window.__e2eProbe) {
            window.__e2eProbe = { loads: 0, frame: f };
            f.addEventListener("load", () => { window.__e2eProbe.loads++; });
          }
          return window.__e2eProbe.loads >= 1;
        }, { timeout: 4000 });
        const loadsBefore = await page.evaluate(() => window.__e2eProbe.loads);
        const frameRef = await page.evaluateHandle(() => document.querySelector("iframe.e2e-probe-frame"));
        await page.evaluate(() => window.__e2e.push());
        await nf(page); await page.waitForTimeout(200);
        await page.evaluate(() => window.__e2e.push());
        await nf(page); await page.waitForTimeout(200);
        assert.equal(await page.evaluate(() => window.__e2eProbe.loads), loadsBefore,
          "iframe does not reload across keyed patches");
        assert.ok(await page.evaluate((f) => f.isConnected &&
          f === document.querySelector("iframe.e2e-probe-frame"), frameRef),
          "iframe node is the same connected instance");

        // 10. Topic headers and washes render on the first paint of one push.
        await page.reload({ waitUntil: "load" });
        await page.waitForFunction(() => document.querySelector("#app") && !document.querySelector("#app").hidden, { timeout: 8000 });
        await nf(page);
        await page.evaluate(() => {
          const e = window.__e2e; const list = [];
          for (let i = 1; i <= 10; i++) {
            const entry = e.talkEntry(i % 2 ? "user" : "collie", "单推话题消息 " + i, { ago: i });
            entry.topic = i <= 5 ? "话题子" : "话题丑"; list.push(entry);
          }
          e.raw.topics = [{ name: "话题子", color: 3, ids: list.slice(0, 5).map((x) => x.id) },
            { name: "话题丑", color: 4, ids: list.slice(5).map((x) => x.id) }];
          // A single SSE push carries entries, topics and read state together.
          e.setEntries(list);
        });
        await nf(page); await page.waitForTimeout(250);
        assert.equal(await page.evaluate(() => document.querySelectorAll("#super-thread .pt-seg").length), 2,
          "topic headers present after a single cold-load push");
        assert.ok((await page.evaluate(() => document.querySelectorAll(".pt-wash").length)) >= 2,
          "topic color washes placed on first paint");

        // 11. A read echo that still reports unread must not flip the jump button.
        const u2 = await page.evaluate(() => window.__e2e.dom.seedConversation(30, 22));
        await nf(page); await page.waitForTimeout(200);
        // Park well below the unread divider so geometry cannot flip the arrow:
        // any state change after this point is caused by the read echo alone.
        await page.evaluate(() => {
          const s = window.__e2e.dom.scroller();
          s.scrollTop = Math.max(0, s.scrollHeight - s.clientHeight - 160);
          s.dispatchEvent(new Event("scroll"));
        });
        await nf(page); await page.waitForTimeout(300);
        const beforeJump = await page.evaluate(() => {
          const btn = document.querySelector("#super-jump");
          return { stage: btn.dataset.stage, pointsUp: btn.classList.contains("points-up"), hidden: btn.hidden };
        });
        assert.equal(beforeJump.stage, "unread");
        assert.equal(beforeJump.pointsUp, true, "divider is above the parked viewport");
        await page.evaluate((anchorId) => window.__e2e.setReadEcho({ first_unread: anchorId, unread: 6 }), u2[25]);
        // A small real-user scroll crosses a row boundary and fires the read POST,
        // without changing where the divider sits relative to the viewport.
        await page.evaluate(() => {
          const s = window.__e2e.dom.scroller();
          s.scrollTop = Math.min(s.scrollHeight - s.clientHeight - 40, s.scrollTop + 60);
          s.dispatchEvent(new Event("scroll"));
        });
        await nf(page); await page.waitForTimeout(450);
        const afterJump = await page.evaluate(() => {
          const btn = document.querySelector("#super-jump");
          const badge = document.querySelector("#super-unread-count");
          return { stage: btn.dataset.stage, pointsUp: btn.classList.contains("points-up"), badgeHidden: badge.hidden };
        });
        assert.equal(afterJump.stage, "unread", "remaining-unread echo keeps the unread stage");
        assert.equal(afterJump.pointsUp, beforeJump.pointsUp, "the echo does not flip the arrow direction");
        assert.equal(afterJump.badgeHidden, false, "unread badge stays visible");
      } finally {
        await h.close();
      }
    });
  });

test("mobile 390x844 light+dark: jump anchoring, growth, overflow, read-echo separator stability",
  { skip: !canRunBrowser }, async () => {
    const { chromium } = createRequire(import.meta.url)(playwrightPath);
    for (const theme of ["light", "dark"]) {
      await withServer(async (origin) => {
        const h = await launchBrowser(chromium, { width: 390, height: 844 }, theme);
        const page = h.page;
        try {
          await h.goto(origin);
          assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), theme);
          const ids = await page.evaluate(() => window.__e2e.dom.seedConversation(40));
          await nf(page);
          const target = ids[29];
          await page.evaluate((id) => { location.hash = "#/collie?entry=" + id; }, target);
          await page.waitForTimeout(800);
          const landed = await page.evaluate((id) => window.__e2e.dom.metrics(id), target);
          const vp = await page.evaluate(() => window.__e2e.dom.viewport());
          assert.ok(landed.top > 0 && landed.top < vp.h, "target on screen");
          const before = await page.evaluate((id) => window.__e2e.dom.metrics(id), target);
          await page.evaluate((id) => window.__e2e.dom.growInside(id, 300), ids[27]);
          await nf(page); await page.waitForTimeout(150);
          const after = await page.evaluate((id) => window.__e2e.dom.metrics(id), target);
          assert.equal(round(Math.abs(after.top - before.top)), 0, theme + " async growth <=1px");
          assert.ok(!(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)),
            theme + " no horizontal overflow");
          assert.deepEqual(h.errors, [], theme + " zero console errors");

          // Read echo does not rebuild or move the unread separator.
          const uids = await page.evaluate(() => window.__e2e.dom.seedConversation(40, 20));
          await nf(page); await page.waitForTimeout(200);
          await page.evaluate(() => document.querySelector("#super-unread-separator")?.scrollIntoView());
          await nf(page);
          const sepRef = await page.evaluateHandle(() => document.querySelector("#super-unread-separator"));
          const sepTop = await page.evaluate((el) => el.getBoundingClientRect().top, sepRef);
          await page.evaluate(() => window.__e2e.push());
          await nf(page); await page.waitForTimeout(350);
          assert.ok(await page.evaluate((el) => el === document.querySelector("#super-unread-separator"), sepRef),
            theme + " separator node reused across read echo");
          const sepTop2 = await page.evaluate((el) => el?.getBoundingClientRect().top ?? null, sepRef);
          assert.ok(sepTop2 != null && Math.abs(sepTop2 - sepTop) <= 1, theme + " separator does not jump");
        } finally {
          await h.close();
        }
      });
    }
  });
