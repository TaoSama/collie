// Record uninterrupted visible progress through the source's badged rows.
(() => {
  const READ_DWELL_MS = 300;

  function badge(detail) {
    const source = detail?.conv.read_source;
    const through = detail?.conv.read_through;
    return source ? Math.max(source.badge, through?.stream === source.stream ? through.badge : 0) : 0;
  }

  function newer(point, before) {
    return !before || point.badge > before.badge || point.badge === before.badge && point.position >= before.position;
  }

  function apply(conv, saved) {
    const source = conv.read_source || saved.read_source;
    if (!source || source.account !== saved.read_source?.account) return conv;

    const readTopics = { ...conv.read_topics };
    for (const [stream, point] of Object.entries(saved.read_topics || {})) {
      if (newer(point, readTopics[stream])) readTopics[stream] = point;
    }
    const point = saved.read_through;
    if (!point || point.stream !== source.stream || !newer(point, conv.read_through)) {
      return { ...conv, read_topics: readTopics };
    }
    const appUnread = conv.app_unread || 0;
    const base = Math.min(appUnread, Math.max(0, point.badge - source.badge));
    return { ...conv, read_source: source, read_through: point, read_topics: readTopics, read_base: base, unread: appUnread - base,
      at_me: appUnread > base && conv.at_me };
  }

  function bind({ current, write, notify }) {
    let session, timer;

    function active() {
      const state = current();
      if (!state?.detail?.conv.read_source || document.visibilityState !== "visible" || !document.hasFocus()) return null;
      const { id, read_source: source } = state.detail.conv;
      const key = JSON.stringify([id, source.account, source.stream]);
      if (!session || session.key !== key) session = { key, seen: new Map(), ack: -1, pending: null };
      return state;
    }

    function submit(message, state, explicit) {
      const reading = session;
      if (reading.pending || !message?.inbox_position?.proof) return;
      reading.pending = write(state.detail.conv.id, message).then((res) => {
        const source = state.detail.conv.read_source;
        const through = source.stream.startsWith("r:") ? res.read_topics?.[source.stream] : res.read_through;
        reading.ack = Math.max(reading.ack, through?.badge ?? source.badge);
      }).catch((err) => {
        if (explicit) notify(err.message, "attn");
        else console.debug("Inbox read progress:", err.message);
      }).finally(() => { reading.pending = null; });
      return reading.pending;
    }

    function check() {
      const state = active();
      if (!state || session.pending) return;
      const { detail, list } = state;
      const boundary = detail.conv.read_source;
      const from = Math.max(badge(detail), session.ack);
      for (const key of session.seen.keys()) if (key <= from) session.seen.delete(key);
      const box = list.getBoundingClientRect();
      if (!box.height) return;
      const messages = new Map((detail.msgs || []).map((m) => [m.id, m]));
      const positions = new Map((detail.msgs || [])
        .map((m) => m.inbox_position).filter((p) => p?.stream === boundary.stream)
        .map((p) => [p.position, p.badge]));
      positions.set(boundary.position, boundary.badge);
      for (const row of list.children) {
        const m = messages.get(row.dataset.msgId), pos = m?.inbox_position;
        if (!pos?.proof || pos.stream !== boundary.stream || pos.badge <= from) continue;
        const rect = row.getBoundingClientRect();
        const visible = Math.min(box.bottom, rect.bottom) - Math.max(box.top, rect.top);
        if (rect.height && visible >= Math.min(64, rect.height) * .75 &&
            (pos.badged || positions.get(pos.position - 1) === pos.badge - 1)) {
          session.seen.set(pos.badge, m);
        }
      }
      let candidate, next = from + 1;
      while (session.seen.has(next)) candidate = session.seen.get(next++);
      if (candidate) void submit(candidate, state, false);
    }

    function schedule() {
      clearTimeout(timer);
      if (active()) timer = setTimeout(check, READ_DWELL_MS);
    }

    async function through(message) {
      const state = active();
      if (!state) return;
      const currentSession = session;
      if (currentSession.pending) await currentSession.pending;
      if (active() && session === currentSession) await submit(message, state, true);
    }

    document.addEventListener("visibilitychange", schedule);
    window.addEventListener("focus", schedule);
    return { schedule, through, reset: () => { clearTimeout(timer); session = null; } };
  }

  window.collieInboxReadProgress = { bind, apply };
})();
