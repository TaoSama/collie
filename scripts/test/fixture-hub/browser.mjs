import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createServer, request } from "node:http";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)(process.env.COLLIE_TEST_PLAYWRIGHT);
const upstream = new URL(process.env.FIXTURE_HUB_ORIGIN);
const recording = readFileSync(process.env.FIXTURE_HUB_RECORDING, "utf8").trimEnd()
  .split("\n").map(line => JSON.parse(line));
const snapshots = new Map(recording.filter(row => row.path).map(row => [row.path, row.payload]));
const events = recording.filter(row => row.event);
const last = events.at(-1);
assert.equal(last.event, "super");
const frame = ({ event, payload }) => `event: ${event}\ndata: ${JSON.stringify(payload)}\n\n`;
const subscribers = new Set();
const server = createServer((req, res) => {
  if (req.method === "GET" && req.url === "/api/events?workers=summary") {
    res.writeHead(200, { "content-type": "text/event-stream", "cache-control": "no-store" });
    for (const event of events.slice(0, -1)) res.write(frame(event));
    subscribers.add(res);
    res.on("close", () => subscribers.delete(res));
    return;
  }
  if (req.method === "GET" && snapshots.has(req.url)) {
    res.writeHead(200, { "content-type": "application/json", "cache-control": "no-store" });
    res.end(JSON.stringify(snapshots.get(req.url)));
    return;
  }
  const proxy = request({
    hostname: upstream.hostname, port: upstream.port,
    path: req.url, method: req.method, headers: req.headers,
  }, reply => {
    res.writeHead(reply.statusCode, reply.headers);
    reply.pipe(res);
  });
  proxy.on("error", () => {
    if (!res.headersSent) res.writeHead(502);
    res.end();
  });
  res.on("close", () => proxy.destroy());
  req.pipe(proxy);
});
await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
const origin = `http://127.0.0.1:${server.address().port}`;
try {
  const browser = await chromium.launch();
  try {
    for (const [label, viewport] of [
      ["desktop", { width: 1280, height: 900 }],
      ["mobile", { width: 390, height: 844 }],
    ]) {
      const context = await browser.newContext({ viewport, isMobile: label === "mobile", hasTouch: label === "mobile" });
      try {
        const [name, value] = process.env.FIXTURE_HUB_COOKIE.split("=");
        await context.addCookies([{ name, value, url: origin }]);
        const page = await context.newPage();
        const errors = [];
        page.on("pageerror", error => errors.push(error.message));
        const connected = page.waitForResponse(response => response.url().includes("/api/events?"));
        await page.goto(origin + "/#/collie", { waitUntil: "domcontentloaded", timeout: 15000 });
        await page.locator("#super-thread").getByText("Fixture: snapshot is ready", { exact: true })
          .waitFor({ timeout: 15000 });
        await connected;
        const updated = page.locator("#super-thread").getByText("Fixture: update arrived over SSE", { exact: true });
        assert.equal(await updated.count(), 0);
        assert.ok(subscribers.size > 0);
        for (const stream of subscribers) stream.write(frame(last));
        await updated.waitFor({ timeout: 10000 });
        assert.deepEqual(errors, []);
        console.log(`${label}: initial REST snapshot and recorded SSE update rendered`);
      } finally {
        for (const stream of subscribers) stream.end();
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
} finally {
  server.closeAllConnections();
  server.close();
}
