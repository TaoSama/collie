// Preserve omitted fields and next_run anchor during partial timer edits in the browser-only demo.
(() => {
  const demoFetch = window.fetch.bind(window);
  const keptNext = new Map();
  const patchTimer = (t) => (t && keptNext.has(t.id) ? { ...t, next_run: keptNext.get(t.id) } : t);

  window.fetch = async (input, init) => {
    const url = new URL(typeof input === "string" ? input : input.url, location.href);
    const path = url.pathname;
    const method = (init?.method || (typeof input === "object" && input?.method) || "GET").toUpperCase();

    if (path === "/api/super/timers" && method === "GET") {
      const res = await demoFetch(input, init);
      if (!res.ok || !keptNext.size) return res;
      const data = await res.json();
      if (Array.isArray(data.timers)) data.timers = data.timers.map(patchTimer);
      return Response.json(data, { status: res.status, headers: res.headers });
    }

    if (path === "/api/super/timers" && method === "POST" && init?.body) {
      const body = JSON.parse(init.body);
      const res = await demoFetch(input, init);
      if (!res.ok || !body.at) return res;
      const data = await res.json();
      const added = Array.isArray(data.timers) ? data.timers.at(-1) : null;
      if (added?.id) keptNext.set(added.id, body.at);
      if (Array.isArray(data.timers)) data.timers = data.timers.map(patchTimer);
      return Response.json(data, { status: res.status, headers: res.headers });
    }

    if (path.startsWith("/api/super/timers/") && method === "POST") {
      const rest = path.slice("/api/super/timers/".length);
      if (rest.endsWith("/delete")) {
        keptNext.delete(decodeURIComponent(rest.slice(0, -"/delete".length)));
        return demoFetch(input, init);
      }
      const id = decodeURIComponent(rest);
      const body = init?.body ? JSON.parse(init.body) : {};
      const listRes = await demoFetch("/api/super/timers");
      const listData = listRes.ok ? await listRes.json() : { timers: [] };
      const prev = (listData.timers || []).find((x) => x.id === id);
      if (!prev) return demoFetch(input, init);
      const prevNext = keptNext.has(id) ? keptNext.get(id) : prev.next_run;
      const hasSpec = Object.prototype.hasOwnProperty.call(body, "spec");
      const merged = {
        spec: hasSpec ? body.spec : prev.spec,
        text: Object.prototype.hasOwnProperty.call(body, "text") ? body.text : prev.text,
        target: Object.prototype.hasOwnProperty.call(body, "target") ? body.target : (prev.target || ""),
        thread: Object.prototype.hasOwnProperty.call(body, "thread") ? body.thread : (prev.thread || ""),
      };
      const res = await demoFetch(input, { ...init, body: JSON.stringify(merged) });
      if (!res.ok) return res;
      const updated = await res.json();
      const specChanged = hasSpec && (String(body.spec || "").trim() !== String(prev.spec || "").trim() || !!body.at || !!body.timezone || body.tz_offset !== undefined);
      if (!specChanged && prevNext) {
        keptNext.set(id, prevNext);
        updated.next_run = prevNext;
      } else if (body.at) {
        keptNext.set(id, body.at);
        updated.next_run = body.at;
      } else {
        keptNext.delete(id);
      }
      return Response.json(updated, { status: res.status, headers: res.headers });
    }

    return demoFetch(input, init);
  };
})();
