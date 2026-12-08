import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

function fileFetch(fetch, options = {}) {
  let shared;
  const context = {
    AbortController, AbortSignal, URLSearchParams, fetch, window: {},
    collieApp: { register(factory) {
      const module = factory({ routeReq: (url) => ({ url }), hubOf: () => null, IMG_FIXED: /$^/, state: { machines: [] }, ...options });
      shared = module.next().value;
      module.next();
    } },
  };
  vm.runInNewContext(readFileSync(new URL("../../web/app-file-fetch.js", import.meta.url), "utf8"), context);
  return shared;
}

const fileSearch = (fetch, machines = []) => fileFetch(fetch, { state: { machines } }).findFile;

test("file lookup falls back to the hub when the first computer returns 502", async () => {
  const attempted = [];
  const findFile = fileSearch(async (url) => {
    attempted.push(url);
    return url.includes("machine=")
      ? new Response('{"error":"computer offline"}', { status: 502 })
      : new Response("sample", { headers: { "X-File-Kind": "text" } });
  });
  const file = await findFile("/notes.md", ["runner", ""], { preferFirst: true });
  assert.equal(file.machine, "");
  assert.equal(await file.blob.text(), "sample");
  assert.deepEqual(attempted, ["/api/file?path=%2Fnotes.md&machine=runner", "/api/file?path=%2Fnotes.md"]);
});

test("file lookup preserves the origin error after misses and skips empty or cancelled searches", async () => {
  const failure = new Error("origin offline"), ctl = new AbortController();
  const attempted = [];
  const findFile = fileSearch(async (url, { signal }) => {
    attempted.push(url);
    if (signal?.aborted) throw signal.reason;
    if (url.includes("machine=")) throw failure;
    return new Response(null, { status: 404 });
  });
  assert.equal(await findFile("/notes.md", [], { preferFirst: true }), null);
  assert.deepEqual(attempted, []);
  await assert.rejects(findFile("/notes.md", ["runner", ""], { preferFirst: true }), (err) => err === failure);
  assert.equal(attempted.length, 2);
  ctl.abort();
  await assert.rejects(findFile("/notes.md", ["runner", ""], { preferFirst: true, signal: ctl.signal }),
    (err) => err === ctl.signal.reason);
  assert.equal(attempted.length, 3);
});

test("file lookup prefers live content over a cached response from an earlier machine", async () => {
  const findFile = fileSearch(async (url) => {
    const headers = { "X-File-Kind": "text" };
    if (url.includes("machine=runner")) {
      headers["X-File-Cached"] = "1";
      return new Response("old", { headers });
    }
    return new Response("fresh", { headers });
  });
  for (const preferFirst of [true, false]) {
    const file = await findFile("/notes.md", ["runner", ""], { preferFirst, cacheReader: true });
    assert.equal(file.machine, "");
    assert.equal(file.cached, false);
    assert.equal(await file.blob.text(), "fresh");
  }
});

test("file lookup checks known offline machines only after the normal candidates miss", async () => {
  const attempted = [];
  const findFile = fileSearch(async (url) => {
    const query = new URL(url, "https://hub.example").searchParams;
    const machine = query.get("machine") || "";
    attempted.push(machine);
    assert.equal(query.get("reader"), "1");
    if (machine !== "runner") return new Response(null, { status: 404 });
    return new Response("last successful read", {
      headers: { "X-File-Kind": "text", "X-File-Cached": "1" },
    });
  }, [
    { id: "earlier", online: false },
    { id: "runner", online: false },
    { id: "online", online: true },
    { id: "linked", hub: "remote", online: false },
  ]);
  const wanted = ["earlier", "", "online"];
  assert.equal(await findFile("/notes.md", wanted, { preferFirst: true, cacheReader: true }), null);
  assert.deepEqual(attempted.splice(0), wanted);
  const file = await findFile("/notes.md", wanted, { preferFirst: true, cacheReader: true, searchOffline: true });
  assert.deepEqual(attempted, [...wanted, "runner"]);
  assert.equal(file.machine, "runner");
  assert.equal(file.cached, true);
  assert.equal(await file.blob.text(), "last successful read");
});

test("a directory gateway error stays retryable while missing endpoints remain unsupported", async () => {
  for (const [status, code] of [[502, undefined], [404, "unsupported"], [405, "unsupported"]]) {
    const { fetchDirectory } = fileFetch(async () => new Response("proxy response", { status }));
    await assert.rejects(fetchDirectory("/shots", "", "", new AbortController().signal), { status, code });
  }
});

test("only a local directory 401 opens the login dialog", async () => {
  for (const remote of [false, true]) {
    let logins = 0;
    const hub = remote ? { url: "https://example.test" } : null;
    const { fetchDirectory } = fileFetch(async () => new Response(null, { status: 401 }), {
      hubOf: () => hub, untag: () => "", showLogin: () => { logins++; },
    });
    await assert.rejects(fetchDirectory("/shots", "", "", new AbortController().signal), { status: 401 });
    assert.equal(logins, remote ? 0 : 1);
  }
});

test("missing remote hub error names Duomu in both HTML preview and scoped file routes", async () => {
  const { fetchFile, fileReadRoute } = fileFetch(async () => {
    throw new Error("should not call fetch when remote hub is missing");
  });
  await assert.rejects(
    fetchFile("/example.html", "mac!removed", { reader: true }),
    { message: "找不到文件所在的 Duomu" },
  );
  assert.throws(
    () => fileReadRoute("path=%2Fnotes.md", "mac!removed", true),
    { message: "找不到文件所在的 Duomu" },
  );
});
