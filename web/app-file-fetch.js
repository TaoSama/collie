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
    ? `class="fpath img-link" href="#" data-path="${escapedPath}" title="${(0, shared.esc)("查看大图 " + (rawPath.split("/").pop() || rawPath))}"`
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
  async function fetchHTMLPreview(path, machine, signal) {
    const hub = (0, shared.hubOf)(machine || "");
    if (machine?.includes("!") && !hub) throw new Error("找不到文件所在的 Collie");
    const r = (0, shared.routeReq)("/api/file/preview", undefined, hub || false);
    const res = await fetch(r.url, {
      method: "POST", signal, redirect: "error",
      headers: { "Content-Type": "application/json", ...(hub ? { Authorization: "Bearer " + hub.token } : {}) },
      credentials: hub ? "omit" : "same-origin",
      body: JSON.stringify({ path, machine: hub ? (0, shared.untag)(machine, hub) : machine }),
    });
    const json = res.headers.get("Content-Type")?.startsWith("application/json");
    // The original single-file viewer also works with hubs and nodes from
    // before this endpoint existed. It cannot request local resources.
    if ((!json && [404, 405].includes(res.status)) || res.status === 501) {
      await res.body?.cancel();
      return fetchFile(path, machine, { signal, singleHTML: true });
    }
    if (res.status === 404) return null;
    const data = json ? await res.json() : {};
    if (res.status === 413) return oversizedHTML(path, machine);
    if (!res.ok) throw new Error(data.error || "打不开这个文件");
    const previewPath = /^\/preview\/[a-f0-9]{48}\/[^/\\?#]+\.html?$/i;
    if (typeof data.url !== "string" || !previewPath.test(data.url) || typeof data.path !== "string" ||
        !Number.isInteger(data.size) || data.size < 0 || data.size > FILE_HTML_MAX) {
      throw new Error("HTML 预览链接无效");
    }
    const previewURL = new URL(data.url, new URL(r.url, location.href)).href;
    return { kind: "html", path: data.path, size: data.size, machine, previewURL };
  }
  const oversizedHTML = (path, machine, size) => ({ kind: "html", path, machine, size, oversized: true });
  // thumb: a picture comes shrunk by the computer it is on (X-File-Thumb).
  async function fetchFile(path, machine, { thumb = false, signal, singleHTML = false, versionOnly = false, sameMachine = false } = {}) {
    const isImage = IMG_EXT.test(path), isHTML = HTML_EXT.test(path);
    if (isHTML && !versionOnly && !singleHTML && !window.__collieDemo) return fetchHTMLPreview(path, machine, signal);
    const as = isImage ? (thumb ? "&as=thumb" : "&as=image") : isHTML ? "&as=html" : "";
    const q = `/api/file?path=${encodeURIComponent(path)}${as}`;
    // Shrinking only saves the network: from this computer the original is quicker.
    let res = isImage && !versionOnly ? await directFile(machine, q.replace("&as=thumb", "&as=image"), signal) : null;
    if (!res) {
      const hub = (isHTML || sameMachine) && (0, shared.hubOf)(machine || "");
      if ((isHTML || sameMachine) && machine?.includes("!") && !hub) throw new Error("找不到文件所在的 Collie");
      const m = machine ? "machine=" + encodeURIComponent(machine) : "";
      const r = sameMachine
        ? (0, shared.routeReq)("/api/file?" + m, undefined, hub || false)
        : (0, shared.routeReq)(q + (m ? "&" + m : ""), undefined, isHTML ? hub || false : undefined);
      if (sameMachine) r.url += (m ? "&" : "") + q.slice("/api/file?".length);
      res = await fetch(r.url, { method: versionOnly ? "HEAD" : "GET", headers: r.hub ? { Authorization: "Bearer " + r.hub.token } : {}, credentials: r.hub ? "omit" : "same-origin", signal });
    }
    if (versionOnly) {
      const kind = res.headers.get("X-File-Kind"), version = res.headers.get("X-File-Version");
      return res.ok && (kind === "text" || kind === "html") && /^[0-9a-f]{7}$/.test(version) ? { version } : null;
    }
    if (res.status === 404) return null;
    if (isHTML && res.status === 413) { await res.body?.cancel(); return oversizedHTML(path, machine); }
    if (!res.ok) { let e = {}; try { e = await res.json(); } catch {} throw new Error(e.error || "打不开这个文件"); }
    const kind = res.headers.get("X-File-Kind"), size = +res.headers.get("X-File-Size") || 0;
    // A computer on an older Collie doesn't know as=thumb: ask it for the original.
    if (thumb && isImage && kind !== "image" && size <= FILE_IMG_MAX) { res.body?.cancel(); return fetchFile(path, machine, { signal, sameMachine }); }
    if (isHTML && size > FILE_HTML_MAX) {
      await res.body?.cancel();
      return oversizedHTML(path, machine, size);
    }
    if (isHTML && kind !== "html") {
      await res.body?.cancel();
      throw new Error("文件所在的电脑暂不支持 HTML 预览");
    }
    const blob = await res.blob();
    if (isHTML && (blob.size !== size || blob.size > FILE_HTML_MAX)) throw new Error("HTML 文件读取不完整");
    return { kind, size, version: res.headers.get("X-File-Version"), thumb: res.headers.get("X-File-Thumb") === "1",
      path: decodeURIComponent(res.headers.get("X-File-Path") || path), blob, machine };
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
  async function findFile(path, tries = fileTries(), { preferFirst = false, ...opts } = {}) {
    let err = null;
    if (preferFirst && tries.length) {
      const [first, ...rest] = tries;
      try {
        const file = await fetchFile(path, first, opts);
        if (file) return found(file);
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
        const f = await Promise.any(asks.map((a) => a.then((f) => (f && !f.err ? f : Promise.reject())))).catch(() => null);
        if (f) return found(f);
      }
      for (const a of asks) {
        const f = await a;
        if (f?.err) err ||= f.err;
        else if (f) return found(f);
      }
      if (err) throw err;
      return null;
    } finally { ctl.abort(); }
  }
});
