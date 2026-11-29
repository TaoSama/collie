// Record uninterrupted visible progress through the source's badged rows.
(() => {
  const READ_DWELL_MS = 300;

  function visibleThrough(rows, from) {
    let candidate;
    const sorted = [...rows].sort((a, b) => a.inbox_position.position - b.inbox_position.position);
    for (const row of sorted) {
      const point = row.inbox_position;
      if (point.badge <= from.badge || (from.position != null && point.position <= from.position)) continue;
      // Adjacent native positions prove there is no unseen row in a badge gap.
      if (point.badge !== from.badge + 1 && (from.position == null || point.position !== from.position + 1)) break;
      candidate = row;
      from = point;
    }
    return candidate;
  }

  function newer(point, before) {
    return !before || point.badge > before.badge || point.badge === before.badge && point.position >= before.position;
  }

  function apply(conv, saved, includeTopics = true) {
    const source = conv.read_source || saved.read_source;
    if (!source || source.account !== saved.read_source?.account) return conv;

    if (includeTopics && saved.read_topics) {
      const readTopics = { ...conv.read_topics };
      for (const [stream, point] of Object.entries(saved.read_topics)) {
        if (newer(point, readTopics[stream])) readTopics[stream] = point;
      }
      conv = { ...conv, read_topics: readTopics };
    }
    const point = saved.read_through;
    if (!point || point.stream !== source.stream || !newer(point, conv.read_through)) {
      return conv;
    }
    const appUnread = conv.app_unread || 0;
    const base = Math.min(appUnread, Math.max(0, point.badge - source.badge));
    return { ...conv, read_source: source, read_through: point, read_base: base, unread: appUnread - base,
      at_me: appUnread > base && conv.at_me };
  }

  function bind({ current, write, notify }) {
    let session, timer;

    function active() {
      const state = current();
      if (!state?.detail?.conv.read_source || document.visibilityState !== "visible" || !document.hasFocus()) return null;
      const { id, read_source: source } = state.detail.conv;
      const key = JSON.stringify([id, source.account, source.stream]);
      if (!session || session.key !== key) session = { key, seen: new Map(), ack: null, pending: null };
      return state;
    }

    function submit(message, state, explicit) {
      const reading = session;
      if (reading.pending || !message?.inbox_position?.proof) return;
      reading.pending = write(state.detail.conv.id, message).then((res) => {
        const source = state.detail.conv.read_source;
        const through = source.stream.startsWith("r:") ? res.read_topics?.[source.stream] : res.read_through;
        if (through?.stream === source.stream && newer(through, reading.ack)) reading.ack = through;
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
      let from = boundary;
      for (const point of [detail.conv.read_through, session.ack]) {
        if (point?.stream === boundary.stream && newer(point, from)) from = point;
      }
      // Mark-all and migrated watermarks can have a badge without an exact row position.
      if (from !== boundary && from.position < 0) from = { ...from, position: null };
      for (const [position, message] of session.seen) {
        if (message.inbox_position.badge <= from.badge) session.seen.delete(position);
      }
      const box = list.getBoundingClientRect();
      if (!box.height) return;
      const messages = new Map((detail.msgs || []).map((m) => [m.id, m]));
      const positions = new Map((detail.msgs || [])
        .map((m) => m.inbox_position).filter((p) => p?.stream === boundary.stream)
        .map((p) => [p.position, p.badge]));
      positions.set(boundary.position, boundary.badge);
      for (const row of list.children) {
        const m = messages.get(row.dataset.msgId), pos = m?.inbox_position;
        if (!pos?.proof || pos.stream !== boundary.stream || pos.badge <= from.badge) continue;
        const rect = row.getBoundingClientRect();
        const visible = Math.min(box.bottom, rect.bottom) - Math.max(box.top, rect.top);
        if (rect.height && visible >= Math.min(64, rect.height) * .75 &&
            (pos.badged || positions.get(pos.position - 1) < pos.badge)) {
          session.seen.set(pos.position, m);
        }
      }
      const candidate = visibleThrough(session.seen.values(), from);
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

  window.collieInboxReadProgress = { bind, apply, visibleThrough };
})();
