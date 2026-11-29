// Shared read position for the main conversation. IDs can have gaps because
// other threads and event rows also consume entry numbers.
(() => {
  const number = (id) => Number(id?.match(/^e(\d+)$/)?.[1] || 0);
  const atOrAfter = (id, target) => number(id) >= number(target);

  function create() {
    let read = null, jumped = false, seen = "";
    const unread = () => atOrAfter(seen, read?.latest) ? 0 : read?.unread || 0;
    return {
      receive(next) {
        if (!next || (read && (!atOrAfter(next.id, read.id) || !atOrAfter(next.latest, read.latest)))) return false;
        if (read && next.id === read.id && next.latest === read.latest &&
            next.first_unread === read.first_unread && next.unread === read.unread) return false;
        if (next.first_unread !== read?.first_unread) jumped = false;
        read = next;
        return true;
      },
      get read() { return read; },
      get unread() { return unread(); },
      get pending() { return atOrAfter(read?.id, seen) ? "" : seen; },
      seeLatest() {
        if (!unread()) return false;
        seen = read.latest;
        return true;
      },
      reopen() { jumped = false; },
      jump() { jumped = true; },
      stage() { return unread() && !jumped ? "unread" : "bottom"; },
      follow(previous, atBottom) {
        return !!(atBottom && unread() && previous &&
          (previous.id === previous.latest || atOrAfter(seen, previous.latest)));
      },
    };
  }

  window.collieChatUnread = { create, atOrAfter };
})();
