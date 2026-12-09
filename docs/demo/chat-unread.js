// Shared read position for the main conversation. IDs can have gaps because
// other threads and event rows also consume entry numbers.
//
// The server snapshot (`read`) only carries the persisted cursor, while `seen`
// is the single local reading cursor: it may sit on an intermediate entry while
// the user scrolls through unread messages. A held `skipped` anchor remembers
// unread rows that stayed above the fold when a sent message jumps to the
// bottom, so sending never erases them.
(() => {
  const number = (id) => Number(id?.match(/^e(\d+)$/)?.[1] || 0);
  const atOrAfter = (id, target) => number(id) >= number(target);
  const isTalk = (e) => !!e && !e.removed && (e.role === "user" || e.role === "collie");

  function create() {
    let read = null, jumped = false, seen = "", skipped = null;
    const unread = () => atOrAfter(seen, read?.latest) ? 0 : read?.unread || 0;
    // Precise waterline from the rendered entries. Falls back to the server
    // snapshot when the local window does not cover the read boundary.
    function waterline(entries) {
      if (!read) return { firstUnread: "", unread: 0 };
      if (atOrAfter(seen, read.latest)) return { firstUnread: "", unread: 0 };
      // The server snapshot is authoritative for "all caught up".
      if (!read.unread) return { firstUnread: "", unread: 0 };
      // Without a local cursor the whole window must not be counted as unread.
      if (!seen) return { firstUnread: read.first_unread, unread: read.unread || 0 };
      if (!Array.isArray(entries) || !entries.length) {
        return { firstUnread: read.first_unread, unread: read.unread || 0 };
      }
      const seenN = number(seen), latestN = number(read.latest);
      let count = 0, first = "";
      for (const e of entries) {
        if (!isTalk(e) || !e.id) continue;
        const n = number(e.id);
        if (n > seenN && n <= latestN) {
          first ||= e.id;
          count++;
        }
      }
      if (!first) return { firstUnread: read.first_unread, unread: read.unread || 0 };
      return { firstUnread: first, unread: count };
    }
    return {
      receive(next) {
        if (!next || (read && (!atOrAfter(next.id, read.id) || !atOrAfter(next.latest, read.latest)))) return false;
        if (read && next.id === read.id && next.latest === read.latest &&
            next.first_unread === read.first_unread && next.unread === read.unread) return false;
        if (next.first_unread !== read?.first_unread) jumped = false;
        read = next;
        if (!next.unread || atOrAfter(seen, next.latest)) skipped = null;
        return true;
      },
      get read() { return read; },
      get unread() { return unread(); },
      get pending() { return atOrAfter(read?.id, seen) ? "" : seen; },
      // Move the local cursor to an intermediate entry the user scrolled past.
      advanceTo(id) {
        const n = number(id);
        if (!n || !read || n <= number(seen) || n > number(read.latest)) return false;
        seen = id;
        if (atOrAfter(seen, read.latest)) skipped = null;
        return true;
      },
      // Keep unread rows reachable after a send scrolls to the bottom.
      holdSkipped(anchorId, firstUnreadId = anchorId) {
        if (!anchorId) return;
        skipped = { anchorId, unreadFirstId: firstUnreadId || anchorId };
      },
      clearSkipped() { skipped = null; },
      get skippedUnread() { return skipped; },
      seeLatest() {
        if (!unread() || skipped) return false;
        seen = read.latest;
        return true;
      },
      reopen() { jumped = false; },
      jump() { jumped = true; },
      stage() {
        if (skipped && unread()) return "unread-return";
        return unread() && !jumped ? "unread" : "bottom";
      },
      waterline,
      follow(previous, atBottom) {
        return !!(atBottom && unread() && !skipped && previous &&
          (previous.id === previous.latest || atOrAfter(seen, previous.latest)));
      },
    };
  }

  window.collieChatUnread = { create, atOrAfter };
})();
