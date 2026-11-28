// Shared read position for the main conversation. IDs can have gaps because
// other threads and event rows also consume entry numbers.
(() => {
  const number = (id) => Number(id?.match(/^e(\d+)$/)?.[1] || 0);
  const atOrAfter = (id, target) => number(id) >= number(target);

  function create() {
    let read = null, jumped = false;
    return {
      receive(next) {
        if (!next || (read && (!atOrAfter(next.id, read.id) || !atOrAfter(next.latest, read.latest)))) return false;
        if (next.first_unread !== read?.first_unread) jumped = false;
        read = next;
        return true;
      },
      get read() { return read; },
      reopen() { jumped = false; },
      jump() { jumped = true; },
      stage() { return read?.unread && !jumped ? "unread" : "bottom"; },
      follow(previous, atBottom) {
        return atBottom && read?.unread > 0 && previous &&
          previous.id === previous.latest && previous.id === read.id &&
          atOrAfter(read.latest, previous.latest);
      },
    };
  }

  window.collieChatUnread = { create, atOrAfter };
})();
