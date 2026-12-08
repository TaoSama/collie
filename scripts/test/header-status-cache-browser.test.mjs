import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import http from "node:http";
import { createRequire } from "node:module";
import { test } from "node:test";

const endpoint = process.env.COLLIE_TEST_CDP;
const playwrightPath = process.env.COLLIE_TEST_PLAYWRIGHT;
const canRunBrowser = !!(endpoint || playwrightPath);
const webRoot = new URL("../../web/", import.meta.url);
const MIME = {
  html: "text/html; charset=utf-8",
  js: "text/javascript; charset=utf-8",
  css: "text/css; charset=utf-8",
  svg: "image/svg+xml",
  png: "image/png",
  json: "application/json",
};

function makeSlot(pct, { email = "" } = {}) {
  const sections = [{
    title: "订阅额度",
    rows: [{
      label: "Claude",
      badges: [{ text: "Pro" }, { text: "可用", tone: "ok" }],
      meters: [{ label: "5H", value: `剩 ${pct}%`, percent: pct }],
    }],
  }];
  if (email) {
    sections.push({
      title: "node-m",
      icon: "machine",
      rows: [{ label: "Claude", sublabel: email, value: "12k tok" }],
    });
  }
  return {
    id: "usage", name: "订阅用量", label: "用量", state: "ok",
    status: {
      title: "订阅用量",
      compact: `Claude · 5H ${pct}%`,
      subline: `5H ${pct}%`,
      items: [{ label: "Claude", value: "" }, { label: "5H", value: `${pct}%`, percent: pct }],
      sections,
    },
  };
}

async function startFixtureServer(handlers = {}) {
  const sseRes = new Set();
  const server = http.createServer(async (req, res) => {
    const u = new URL(req.url, "http://127.0.0.1");
    if (u.pathname === "/sw.js") {
      res.writeHead(200, { "Content-Type": MIME.js });
      res.end("self.addEventListener('install',()=>self.skipWaiting());");
      return;
    }
    if (u.pathname === "/api/login" && handlers.login) return handlers.login(req, res);
    if (u.pathname === "/api/pair" && handlers.pair) return handlers.pair(req, res);
    if (u.pathname === "/api/ext/header-status" && handlers.headerStatus) return handlers.headerStatus(req, res);
    if (u.pathname === "/api/session") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"ok":true}');
      return;
    }
    if (u.pathname === "/api/state") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"ok":true,"agents":[],"shells":[],"machines":[{"id":"hub","name":"hub","local":true,"online":true}]}');
      return;
    }
    if (u.pathname === "/api/super") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"router":{"status":"asleep"},"entries":[],"workers":[],"queued":0,"settings":{},"sources":{},"timers":[]}');
      return;
    }
    if (u.pathname === "/api/super/settings") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"policies":[],"settings":{}}');
      return;
    }
    if (u.pathname === "/api/super/aliases") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"machines":[]}');
      return;
    }
    if (u.pathname === "/api/super/tasks") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"tasks":[],"version":"0"}');
      return;
    }
    if (u.pathname === "/api/models") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"models":[],"efforts":[]}');
      return;
    }
    if (u.pathname === "/api/ext") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"extensions":[]}');
      return;
    }
    if (u.pathname === "/api/external") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"sessions":[]}');
      return;
    }
    if (u.pathname === "/api/hubs") {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end('{"hubs":[]}');
      return;
    }
    if (u.pathname === "/api/events") {
      res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" });
      res.write('event: state\ndata: {"ok":true,"agents":[],"shells":[],"machines":[{"id":"hub","name":"hub","local":true,"online":true}]}\n\n');
      sseRes.add(res);
      req.on("close", () => sseRes.delete(res));
      return;
    }
    if (u.pathname.startsWith("/api/")) {
      res.writeHead(200, { "Content-Type": MIME.json });
      res.end("{}");
      return;
    }
    const rel = u.pathname === "/" ? "index.html" : u.pathname.replace(/^\/+/, "");
    try {
      const data = await readFile(new URL(rel, webRoot));
      const ext = rel.split(".").pop();
      res.writeHead(200, { "Content-Type": MIME[ext] || "application/octet-stream" });
      res.end(data);
    } catch {
      res.writeHead(404);
      res.end("not found");
    }
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const { port } = server.address();
  return {
    origin: `http://127.0.0.1:${port}`,
    async close() {
      for (const r of sseRes) try { r.end(); } catch {}
      server.closeAllConnections?.();
      await new Promise((r) => server.close(r));
    },
  };
}

async function openBrowser() {
  const require = createRequire(import.meta.url);
  const { chromium } = require(playwrightPath || "playwright");
  if (endpoint) {
    const browser = await chromium.connectOverCDP(endpoint, { noDefaults: true });
    return { browser, close: () => browser.close() };
  }
  const launchOpts = { headless: true };
  if (process.env.COLLIE_TEST_CHROMIUM) launchOpts.executablePath = process.env.COLLIE_TEST_CHROMIUM;
  const browser = await chromium.launch(launchOpts);
  return { browser, close: () => browser.close() };
}

for (const disableBC of [false, true]) {
  test(`Browser R1#1 concurrent login+pair drops Tab 3 old-cookie 83% (${disableBC ? "storage-only" : "BroadcastChannel"})`, { skip: !canRunBrowser }, async () => {
    let releaseLogin;
    const loginSeen = new Promise((r) => { releaseLogin = { seen: r }; });
    const loginGate = new Promise((r) => { releaseLogin.go = r; });
    let releaseTab3HS;
    const tab3HSSeen = new Promise((r) => { releaseTab3HS = { seen: r }; });
    const tab3HSGate = new Promise((r) => { releaseTab3HS.go = r; });
    let holdHS = true;
    const pendingHSRes = [];

    const srv = await startFixtureServer({
      login: async (_req, res) => {
        releaseLogin.seen();
        await loginGate;
        res.writeHead(200, {
          "Content-Type": MIME.json,
          "Set-Cookie": "collie_token=login-sess; HttpOnly; Path=/",
        });
        res.end('{"ok":true}');
      },
      pair: (_req, res) => {
        res.writeHead(200, {
          "Content-Type": MIME.json,
          "Set-Cookie": "collie_token=pair-sess; HttpOnly; Path=/",
        });
        res.end('{"ok":true,"id":"b1"}');
      },
      headerStatus: async (req, res) => {
        const cookie = req.headers.cookie || "";
        if (cookie.includes("pair-sess") && holdHS) {
          holdHS = false;
          releaseTab3HS.seen();
          await tab3HSGate;
          res.writeHead(200, { "Content-Type": MIME.json });
          res.end(JSON.stringify({ slots: [makeSlot(83)] }));
          return;
        }
        pendingHSRes.push(res);
      },
    });
    let close = async () => {};
    try {
      const opened = await openBrowser();
      const browser = opened.browser; close = opened.close;
      const ctx = await browser.newContext({ viewport: { width: 1366, height: 900 } });
      if (disableBC) await ctx.addInitScript(() => { delete window.BroadcastChannel; });
      const errors = [];
      const attachErr = (p) => p.on("pageerror", (e) => errors.push(e.message));

      // Tab 1 starts login (?t=) and hangs before cookie updates.
      const tab1 = await ctx.newPage(); attachErr(tab1);
      await tab1.goto(`${srv.origin}/?t=login-tok#/collie`, { waitUntil: "domcontentloaded" });
      await loginSeen;

      // Tab 2 runs pair (?pair=) which finishes FIRST and sets pair-sess cookie.
      const tab2 = await ctx.newPage(); attachErr(tab2);
      await tab2.goto(`${srv.origin}/?pair=ABCD2345#/collie`, { waitUntil: "domcontentloaded" });
      await tab2.waitForFunction(() => !location.search.includes("pair="));
      const genAfterPair = await tab2.evaluate(() => localStorage.getItem("collie.header-status-auth-gen"));

      // Tab 3 opens and starts /api/ext/header-status carrying pair-sess cookie (held).
      const tab3 = await ctx.newPage(); attachErr(tab3);
      await tab3.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
      await tab3HSSeen;

      // Now let Tab 1 login finish (writes login-sess cookie) and wait for authGen bump.
      releaseLogin.go();
      await tab1.waitForFunction((prev) => localStorage.getItem("collie.header-status-auth-gen") !== prev, genAfterPair);

      // Release Tab 3's old pair-sess 83% response.
      releaseTab3HS.go();
      await tab3.waitForTimeout(200);

      const stored = await tab3.evaluate(() => localStorage.getItem("collie.header-status-cache"));
      assert.equal(stored, null, "old pair-sess 83% must NOT be written back to localStorage");

      // Tab 4 cold-boots with hanging header-status: must NOT hydrate 83%.
      const tab4 = await ctx.newPage(); attachErr(tab4);
      await tab4.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
      await tab4.waitForTimeout(250);
      const tab4Text = await tab4.locator("#v-collie [data-hdr-slots]").textContent();
      assert.equal((tab4Text || "").includes("83%"), false, `Tab 4 hydrated leaked 83%: ${tab4Text}`);
      assert.deepEqual(errors, []);
      await ctx.close();
    } finally {
      for (const r of pendingHSRes) try { r.end(); } catch {}
      await close();
      await srv.close();
    }
  });
}

test("Browser R1#3 legacy localStorage email is scrubbed in DOM and migrated in storage (desktop + mobile)", { skip: !canRunBrowser }, async () => {
  const email = "legacy.email@example.com";
  const savedAt = Date.now() - 5 * 60_000;
  const pendingRes = [];
  const srv = await startFixtureServer({
    headerStatus: (_req, res) => { pendingRes.push(res); },
  });
  let close = async () => {};
  try {
    const opened = await openBrowser();
    const browser = opened.browser; close = opened.close;
    for (const vp of [{ width: 1366, height: 900, mobile: false }, { width: 390, height: 844, mobile: true }]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, hasTouch: vp.mobile });
      const page = await ctx.newPage();
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.stack || e.message));
      await page.addInitScript(({ emailVal, ts, slot }) => {
        localStorage.setItem("collie.header-status-auth-gen", JSON.stringify("gen-legacy"));
        localStorage.setItem("collie.header-status-cache", JSON.stringify({ v: 2, authGen: "gen-legacy", savedAt: ts, slot }));
      }, { emailVal: email, ts: savedAt, slot: makeSlot(82, { email }) });

      await page.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
      const toggle = page.locator("#v-collie [data-hs-toggle='usage']");
      await toggle.waitFor({ state: "visible" });
      await toggle.click();
      const panelText = await page.locator("#v-collie .hs-panel").textContent();
      assert.equal(panelText.includes("82%"), true);
      assert.equal(panelText.includes(email), false, "drawer DOM must not show legacy email");

      const rawAfter = await page.evaluate(() => localStorage.getItem("collie.header-status-cache"));
      assert.equal(typeof rawAfter, "string");
      assert.equal(rawAfter.includes(email), false, "localStorage must be migrated in-place without email");
      const parsed = JSON.parse(rawAfter);
      assert.equal(parsed.authGen, "gen-legacy");
      assert.equal(parsed.savedAt, savedAt);
      assert.deepEqual(errors, []);
      await ctx.close();
    }
  } finally {
    for (const r of pendingRes) try { r.end(); } catch {}
    await close();
    await srv.close();
  }
});

test("Browser R1#4 Tab A local TTL expiry keeps Tab B freshly refreshed 86% cache for Tab C", { skip: !canRunBrowser }, async () => {
  const baseNow = Date.now();
  const oldSavedAt = baseNow - 29 * 60_000;
  let hsCalls = 0;
  const pendingRes = [];
  const srv = await startFixtureServer({
    headerStatus: (_req, res) => {
      hsCalls++;
      if (hsCalls === 2) {
        res.writeHead(200, { "Content-Type": MIME.json });
        res.end(JSON.stringify({ slots: [makeSlot(86)] }));
        return;
      }
      pendingRes.push(res);
    },
  });
  let close = async () => {};
  try {
    const opened = await openBrowser();
    const browser = opened.browser; close = opened.close;
    const ctx = await browser.newContext({ viewport: { width: 1366, height: 900 } });
    const errors = [];
    const clockScript = () => {
      let offset = 0;
      const OrigDate = Date;
      class MockDate extends OrigDate {
        constructor(...a) { super(...(a.length ? a : [OrigDate.now() + offset])); }
        static now() { return OrigDate.now() + offset; }
      }
      window.__advanceMs = (ms) => { offset += ms; };
      window.Date = MockDate;
    };
    const tabA = await ctx.newPage();
    tabA.on("pageerror", (e) => errors.push(e.message));
    await tabA.addInitScript(clockScript);
    await tabA.addInitScript(({ ts, slot }) => {
      localStorage.setItem("collie.header-status-auth-gen", JSON.stringify("gen-ttl"));
      localStorage.setItem("collie.header-status-cache", JSON.stringify({ v: 2, authGen: "gen-ttl", savedAt: ts, slot }));
    }, { ts: oldSavedAt, slot: makeSlot(82) });
    await tabA.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
    const toggleA = tabA.locator("#v-collie [data-hs-toggle='usage']");
    await toggleA.waitFor({ state: "visible" });
    await toggleA.click();
    assert.equal((await tabA.locator("#v-collie .hs-panel").textContent()).includes("82%"), true);

    // Tab B opens and completes fresh 86% fetch, updating shared localStorage.
    const tabB = await ctx.newPage();
    tabB.on("pageerror", (e) => errors.push(e.message));
    await tabB.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
    await tabB.waitForFunction(() => (localStorage.getItem("collie.header-status-cache") || "").includes("86%"));

    // Advance Tab A past 30m TTL (+3m => 32m) and trigger visibilitychange on Tab A.
    await tabA.evaluate(() => {
      window.__advanceMs(3 * 60_000);
      Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await tabA.waitForTimeout(100);
    assert.equal((await tabA.locator("#v-collie .hs-panel").textContent()).includes("82%"), false, "Tab A must evict expired 82%");
    assert.equal((await tabB.locator("#v-collie [data-hdr-slots]").textContent()).includes("86%"), true, "Tab B must keep 86%");
    assert.equal((await tabA.evaluate(() => localStorage.getItem("collie.header-status-cache") || "")).includes("86%"), true, "shared cache must retain Tab B 86%");

    // Tab C cold-boots with hanging request and hydrates Tab B's fresh 86%.
    const tabC = await ctx.newPage();
    tabC.on("pageerror", (e) => errors.push(e.message));
    await tabC.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
    await tabC.waitForFunction(() => (document.querySelector("#v-collie [data-hdr-slots]")?.textContent || "").includes("86%"));
    assert.deepEqual(errors, []);
    await ctx.close();
  } finally {
    for (const r of pendingRes) try { r.end(); } catch {}
    await close();
    await srv.close();
  }
});

test("Browser R2#4 disabling usage extension ({slots:[]}) clears cache so next cold tab does not restore 86%", { skip: !canRunBrowser }, async () => {
  let step = 0;
  const pendingRes = [];
  const srv = await startFixtureServer({
    headerStatus: (_req, res) => {
      step++;
      if (step === 1) {
        res.writeHead(200, { "Content-Type": MIME.json });
        res.end(JSON.stringify({ slots: [makeSlot(86)] }));
        return;
      }
      if (step === 2) {
        res.writeHead(200, { "Content-Type": MIME.json });
        res.end('{"slots":[]}');
        return;
      }
      pendingRes.push(res);
    },
  });
  let close = async () => {};
  try {
    const opened = await openBrowser();
    const browser = opened.browser; close = opened.close;
    const ctx = await browser.newContext({ viewport: { width: 1366, height: 900 } });
    const errors = [];
    const tabA = await ctx.newPage();
    tabA.on("pageerror", (e) => errors.push(e.stack || e.message));
    await tabA.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
    await tabA.waitForFunction(() => (localStorage.getItem("collie.header-status-cache") || "").includes("86%"));

    // Click drawer toggle -> refresh button -> Hub returns { slots: [] } (extension disabled).
    await tabA.locator("#v-collie [data-hs-toggle='usage']").click();
    await tabA.locator("#v-collie [data-hs-refresh='usage']").click();
    await tabA.waitForFunction(() => localStorage.getItem("collie.header-status-cache") === null);

    // Tab B cold-boots with hanging header-status: must NOT hydrate old 86%.
    const tabB = await ctx.newPage();
    tabB.on("pageerror", (e) => errors.push(e.stack || e.message));
    await tabB.goto(`${srv.origin}/#/collie`, { waitUntil: "domcontentloaded" });
    await tabB.waitForTimeout(250);
    const textB = await tabB.locator("#v-collie [data-hdr-slots]").textContent();
    assert.equal((textB || "").includes("86%"), false, `Tab B hydrated disabled extension cache: ${textB}`);
    assert.deepEqual(errors, []);
    await ctx.close();
  } finally {
    for (const r of pendingRes) try { r.end(); } catch {}
    await close();
    await srv.close();
  }
});
