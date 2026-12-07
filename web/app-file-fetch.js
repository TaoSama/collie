collieApp.register(function* (shared) {
  "use strict";
  yield {
    get IMG_EXT() { return IMG_EXT; },
    get MD_EXT() { return MD_EXT; },
    get HTML_EXT() { return HTML_EXT; },
    get fileLinkAttrs() { return fileLinkAttrs; },
    get fileLinkTarget() { return fileLinkTarget; },
    get IMG_TYPE() { return IMG_TYPE; },
    get imgMime() { return imgMime; },
    get fileContextMachine() { return fileContextMachine; },
    get fileReadRoute() { return fileReadRoute; },
    get fileRequestPath() { return fileRequestPath; },
    get fetchDirectory() { return fetchDirectory; },
    get fetchFile() { return fetchFile; },
    get fileTries() { return fileTries; },
    get findFile() { return findFile; },
  };

  // ───────────────────────────── file viewer
  // A file an agent mentions opens here, read-only, from the computer it is on.
  const IMG_EXT = /\.(png|jpe?g|gif|webp|svg|bmp|ico)$/i;
  const MD_EXT = /\.(md|markdown|mdx)$/i;
  const HTML_EXT = /\.html?$/i;
  const fileLinkAttrs = (rawPath, escapedPath, titleText) => IMG_EXT.test(rawPath)
    ? `class="fpath img-link" href="#" data-path="${escapedPath}" title="${(0, shared.esc)(globalThis.CollieI18n?.t("reader.viewImage", { name: rawPath.split("/").pop() || rawPath }) ?? ("查看大图 " + (rawPath.split("/").pop() || rawPath)))}"`
    : `class="fpath" href="#" data-path="${escapedPath}" title="${titleText}"`;
  function fileLinkTarget(link) {
    const { path, fileMachine, fileFallback } = link.dataset;
    if (fileMachine !== undefined) {
      const name = fileMachine.toLowerCase();
      const machines = shared.state.machines || [];
      const match = machines.find((m) => m.id.toLowerCase() === name) ?? machines.find((m) => m.name?.toLowerCase() === name);
      const machine = !name || name === "hub" || name === "local" || match?.local ? "" : match?.id ?? fileMachine;
      return { path, machine, fallback: fileFallback === "1" };
    }
    if (fileFallback !== "1") return { path };
    const source = link.closest("#fv-body") ? shared.fvCur : link.closest("#rv-body") ? shared.rvCur : null;
    const machine = source?.machine ?? link.closest(".msg")?.dataset.fileOrigin ?? fileContextMachine() ?? "";
    return { path, machine, fallback: true };
  }
  const IMG_TYPE = { svg: "image/svg+xml", jpg: "image/jpeg", jpeg: "image/jpeg", ico: "image/x-icon" };
  const imgMime = (p) => {
    const ext = String(p || "").split(".").pop().toLowerCase();
    return IMG_TYPE[ext] || "image/" + ext;
  };
  function fileContextMachine() {
    let v;
    if (shared.view === "pane") v = (0, shared.find)(shared.current);
    if (shared.view === "ext") {
      const id = shared.extCur || "";
      v = id.startsWith("h:") ? shared.hist.find((h) => h.id === id.slice(2)) : shared.ext.find((x) => x.id === id);
    }
    if (v) return v.machine || (v.hub ? "!" + v.hub : "");
  }
  const FILE_HTML_MAX = 5 << 20; // fileHTMLMax in files.go
  const FILE_IMG_MAX = 20 << 20; // fileImageMax in files.go
  async function fetchHTMLPreview(path, machine, signal, reader, cacheReader) {
    const hub = (0, shared.hubOf)(machine || "");
    if (machine?.includes("!") && !hub) throw new Error(globalThis.CollieI18n?.t("reader.noHub") ?? "找不到文件所在的 Collie");
    const r = (0, shared.routeReq)("/api/file/preview", undefined, hub || false);
    const res = await fetch(r.url, {
      method: "POST", signal, redirect: "error",
      headers: { "Content-Type": "application/json", ...(hub ? { Authorization: "Bearer " + hub.token } : {}) },
      credentials: hub ? "omit" : "same-origin",
      body: JSON.stringify({ path, machine: hub ? (0, shared.untag)(machine, hub) : machine, reader: cacheReader || undefined }),
    });
    if (res.headers.get("X-File-Cached") === "1") return readFileResponse(res, path, machine);
    const json = res.headers.get("Content-Type")?.startsWith("application/json");
    // The original single-file viewer also works with hubs and nodes from
    // before this endpoint existed. It cannot request local resources.
    if ((!json && [404, 405].includes(res.status)) || res.status === 501) {
      await res.body?.cancel();
      return fetchFile(path, machine, { signal, singleHTML: true, reader, cacheReader });
    }
    if (res.status === 404) {
      return reader && res.headers.get("X-File-Kind") === "directory" ? { kind: "directory", machine } : null;
    }
    const data = json ? await res.json() : {};
    if (res.status === 413) return oversizedHTML(path, machine);
    if (!res.ok) throw new Error(data.error || (globalThis.CollieI18n?.t("reader.cantOpen") ?? "打不开这个文件"));
    const previewPath = /^\/preview\/[a-f0-9]{48}\/[^/\\?#]+\.html?$/i;
    if (typeof data.url !== "string" || !previewPath.test(data.url) || typeof data.path !== "string" ||
        !Number.isInteger(data.size) || data.size < 0 || data.size > FILE_HTML_MAX) {
      throw new Error(globalThis.CollieI18n?.t("reader.badHtmlPreview") ?? "HTML 预览链接无效");
    }
    const previewURL = new URL(data.url, new URL(r.url, location.href)).href;
    return { kind: "html", path: data.path, size: data.size, machine, previewURL };
  }
  const oversizedHTML = (path, machine, size) => ({ kind: "html", path, machine, size, oversized: true });
  // The API cleans the path after trimming the input. An explicit final
  // component preserves whitespace in a name obtained from a directory.
  const fileRequestPath = (path) => path.trimEnd() === path ? path : path + "/.";
  function fileReadRoute(query, machine, scoped) {
    if (!scoped) return (0, shared.routeReq)("/api/file?" + query + (machine ? "&machine=" + encodeURIComponent(machine) : ""));
    const hub = (0, shared.hubOf)(machine || "");
    if (machine?.includes("!") && !hub) throw new Error(globalThis.CollieI18n?.t("reader.noHub") ?? "找不到文件所在的 Collie");
    const target = hub ? (0, shared.untag)(machine, hub) : machine ?? "";
    return { url: (hub?.url || "") + "/api/file?machine=" + encodeURIComponent(target) + "&" + query, hub };
  }
  const DIRECTORY_TIMEOUT_MS = 12_000;
  async function fetchDirectory(path, machine, cursor, signal) {
    const hub = (0, shared.hubOf)(machine || "");
    if (machine?.includes("!") && !hub) throw Object.assign(new Error(), { status: 503 });
    const q = new URLSearchParams({ machine: hub ? (0, shared.untag)(machine, hub) : machine ?? "" });
    const base = hub ? hub.url : "";
    q.set("path", fileRequestPath(path));
    if (cursor) q.set("cursor", cursor);
    const res = await fetch(base + "/api/file/directory?" + q, {
      signal: AbortSignal.any([signal, AbortSignal.timeout(DIRECTORY_TIMEOUT_MS)]), credentials: hub ? "omit" : "same-origin",
      headers: hub ? { Authorization: "Bearer " + hub.token } : {},
    });
    if (res.status === 401 && !hub) {
      (0, shared.showLogin)();
      throw Object.assign(new Error("unauthorized"), { status: res.status });
    }
    const json = res.headers.get("Content-Type")?.startsWith("application/json");
    const data = json ? await res.json() : {};
    if (!res.ok) {
      const unsupported = data.code === "directory_unsupported" || (!json && [404, 405].includes(res.status));
      throw Object.assign(new Error(data.error), {
        status: res.status, code: unsupported ? "unsupported" : data.code,
      });
    }
    return data;
  }
  // thumb: a picture comes shrunk by the computer it is on (X-File-Thumb).
  async function fetchFile(path, machine, { thumb = false, signal, singleHTML = false, versionOnly = false, sameMachine = false, reader = false, cacheReader = false } = {}) {
    const isImage = IMG_EXT.test(path), isHTML = HTML_EXT.test(path);
    if (isHTML && !versionOnly && !singleHTML && !window.__collieDemo) return fetchHTMLPreview(path, machine, signal, reader, cacheReader);
    const as = isImage ? (thumb ? "&as=thumb" : "&as=image") : isHTML ? "&as=html" : "";
    const cache = cacheReader && !thumb && !versionOnly;
    const q = `path=${encodeURIComponent(sameMachine ? fileRequestPath(path) : path)}${as}${cache ? "&reader=1" : ""}`;
    // Reader previews pass through the hub cache. Inline images can use the
    // faster local original when the browser has direct access.
    let res = isImage && !versionOnly && !cache ? await directFile(machine, "/api/file?" + q.replace("&as=thumb", "&as=image"), signal) : null;
    if (!res) {
      const r = fileReadRoute(q, machine, isHTML || sameMachine);
      res = await fetch(r.url, { method: versionOnly ? "HEAD" : "GET", headers: r.hub ? { Authorization: "Bearer " + r.hub.token } : {}, credentials: r.hub ? "omit" : "same-origin", signal });
    }
    if (versionOnly) {
      const kind = res.headers.get("X-File-Kind"), version = res.headers.get("X-File-Version");
      return res.ok && (kind === "text" || kind === "html") && /^[0-9a-f]{7}$/.test(version) ? { version } : null;
    }
    if (res.status === 404) return null;
    if (isHTML && res.status === 413) { await res.body?.cancel(); return oversizedHTML(path, machine); }
    if (!res.ok) {
      const e = res.headers.get("Content-Type")?.startsWith("application/json") ? await res.json() : {};
      if (reader && res.status === 400 && e.error === "这是一个文件夹") return { kind: "directory", machine };
      throw new Error(e.error || (globalThis.CollieI18n?.t("reader.cantOpen") ?? "打不开这个文件"));
    }
    const kind = res.headers.get("X-File-Kind"), size = +res.headers.get("X-File-Size") || 0;
    // A computer on an older Collie doesn't know as=thumb: ask it for the original.
    if (thumb && isImage && kind !== "image" && size <= FILE_IMG_MAX) { res.body?.cancel(); return fetchFile(path, machine, { signal, sameMachine, reader }); }
    if (isHTML && size > FILE_HTML_MAX) {
      await res.body?.cancel();
      return oversizedHTML(path, machine, size);
    }
    if (isHTML && kind !== "html") {
      await res.body?.cancel();
      throw new Error(globalThis.CollieI18n?.t("reader.noHtmlSupport") ?? "文件所在的电脑暂不支持 HTML 预览");
    }
    return readFileResponse(res, path, machine);
  }
  async function readFileResponse(res, path, machine) {
    const kind = res.headers.get("X-File-Kind"), size = +res.headers.get("X-File-Size") || 0;
    const blob = await res.blob();
    if (kind === "html" && (blob.size !== size || blob.size > FILE_HTML_MAX)) throw new Error(globalThis.CollieI18n?.t("reader.htmlIncomplete") ?? "HTML 文件读取不完整");
    return { kind, size, version: res.headers.get("X-File-Version"), thumb: res.headers.get("X-File-Thumb") === "1",
      path: decodeURIComponent(res.headers.get("X-File-Path") || path), blob, machine,
      cached: res.headers.get("X-File-Cached") === "1" };
  }
  // A picture on the computer this browser runs on comes from its node's
  // local port (direct.go), not round the hub, once findFile has found out
  // the computer that had one can be reached that way.
  async function directFile(machine, q, signal) {
    const d = machine && !(0, shared.hubOf)(machine) && (0, shared.directOfMachine)(machine);
    if (!d) return null;
    const ctl = new AbortController(), stop = () => ctl.abort();
    signal?.addEventListener("abort", stop);
    const timer = setTimeout(stop, shared.DIRECT_TIMEOUT_MS); // till it answers; reading the picture may take longer
    try {
      const res = await fetch((0, shared.directAt)(d, q), { signal: ctl.signal });
      if (res.ok || res.status === 404) return res;
    } catch (err) {
      if (signal?.aborted) throw err;
    } finally { clearTimeout(timer); }
    (0, shared.dropDirectMachine)(machine);
    return null;
  }
  // Where the message came from first, then the computer this browser runs
  // on (reached directly: no need to wait on the others' "not here"), then
  // the hub, then every other computer.
  const fileTries = (from = fileContextMachine()) => {
    const ms = (shared.state.machines || []).filter((m) => !m.hub && (m.local || m.online)).map((m) => m.local ? "" : m.id);
    return [...new Set([...(from == null ? [] : [from]), ...ms.filter((m) => (0, shared.directOfMachine)(m)), "", ...ms])];
  };
  // Every computer is asked at once (one after another took a round trip
  // each); the first in `tries` order that has the file wins, or for a name
  // Collie made up (on one computer only), the first to answer with it. A
  // computer that fails only matters when none has it.
  // The computer that had it may be this one: next time, ask it directly.
  // Only once local network access is allowed (a terminal of this computer
  // asked for it): looking at a picture must never bring up Chrome's prompt.
  const lanAllowed = async () => {
    try { return (await navigator.permissions.query({ name: "local-network-access" })).state === "granted"; } catch { return false; }
  };
  const found = (f) => {
    if (f.machine && !(0, shared.hubOf)(f.machine)) lanAllowed().then((ok) => ok && (0, shared.probeDirectMachine)(f.machine));
    return f;
  };
  async function findFile(path, tries = fileTries(), { preferFirst = false, searchOffline = false, ...opts } = {}) {
    let err = null, cached = null;
    const requested = tries;
    if (preferFirst && tries.length) {
      const [first, ...rest] = tries;
      try {
        const file = await fetchFile(path, first, opts);
        if (file?.cached) cached = file;
        else if (file) return found(file);
      } catch (e) {
        if (opts.signal?.aborted) throw e;
        err = e;
      }
      tries = rest;
    }
    const ctl = new AbortController();
    const asks = tries.map((m) => fetchFile(path, m, { ...opts, signal: ctl.signal }).catch((err) => ({ err })));
    try {
      if (shared.IMG_FIXED.test(path)) {
        const f = await Promise.any(asks.map((a) => a.then((f) => (f && !f.err && !f.cached ? f : Promise.reject())))).catch(() => null);
        if (f) return found(f);
      }
      for (const a of asks) {
        const f = await a;
        if (f?.err) err ||= f.err;
        else if (f?.cached) cached ||= f;
        else if (f) return found(f);
      }
      if (cached) return cached;
      if (searchOffline) {
        const offline = (shared.state.machines || []).filter((m) => !m.hub && !m.local && !m.online && !requested.includes(m.id));
        const results = await Promise.all(offline.map((m) => fetchFile(path, m.id, { ...opts, signal: ctl.signal }).catch(() => null)));
        const file = results.find((f) => f && !f.cached) || results.find(Boolean);
        if (file) return file.cached ? file : found(file);
      }
      if (err) throw err;
      return null;
    } finally { ctl.abort(); }
  }
});
