// Keep the scrolling element and unchanged messages mounted across inbox refreshes.
(() => {
  const parse = (html) => {
    const template = document.createElement("template");
    template.innerHTML = html;
    return template.content;
  };

  function replaceAround(parent, keep, nextKeep) {
    for (const side of ["previous", "next"]) {
      const sibling = side + "Sibling";
      const old = [], fresh = [];
      for (let n = keep[sibling]; n; n = n[sibling]) old.push(n);
      for (let n = nextKeep[sibling]; n; n = n[sibling]) fresh.push(n);
      if (old.length === fresh.length && old.every((n, i) => n.isEqualNode(fresh[i]))) continue;
      old.forEach((n) => n.remove());
      if (side === "previous") fresh.reverse();
      parent.insertBefore(documentFragment(fresh), side === "previous" ? keep : null);
    }
  }
  function documentFragment(nodes) {
    const fragment = document.createDocumentFragment();
    fragment.append(...nodes);
    return fragment;
  }

  function patchList(body, html) {
    const old = body.querySelector(".inbox-split"), detail = old?.querySelector("#inbox-detail");
    const next = parse(html), split = next.querySelector(".inbox-split"), nextDetail = split?.querySelector("#inbox-detail");
    if (!detail || !nextDetail) {
      body.replaceChildren(next);
      return false;
    }
    old.className = split.className;
    replaceAround(old, detail, nextDetail);
    replaceAround(body, old, split);
    return true;
  }

  function keyedRows(list) {
    let following = "";
    return Array.from(list.children).reverse().map((row) => {
      const id = row.dataset.msgId;
      if (id) following = id;
      const key = id ? "message:" + id : row.className + ":" + following;
      return { row, key, markup: row.outerHTML };
    }).reverse();
  }

  function patchRows(list, next) {
    const existing = new Map(keyedRows(list).map(({ key, row, markup }) => [key, { row, markup: row._inboxMarkup ?? markup }]));
    const rows = keyedRows(next).map(({ key, row, markup }) => {
      const old = existing.get(key);
      if (old?.markup === markup) {
        old.row._inboxMarkup = markup;
        return old.row;
      }
      row._inboxMarkup = markup;
      return row;
    });
    const keep = new Set(rows);
    for (const child of Array.from(list.children)) if (!keep.has(child)) child.remove();
    let nextSibling = list.firstElementChild;
    for (const row of rows) {
      if (row === nextSibling) nextSibling = nextSibling.nextElementSibling;
      else list.insertBefore(row, nextSibling);
    }
  }

  function patchDetail(detail, html, preserve) {
    const next = parse(html), stage = detail.querySelector(".conv-stage"), nextStage = next.querySelector(".conv-stage");
    const list = stage?.querySelector(".conv-msgs"), nextList = nextStage?.querySelector(".conv-msgs");
    if (!preserve || !list || !nextList || list.className !== nextList.className ||
        list.getAttribute("aria-label") !== nextList.getAttribute("aria-label")) {
      detail.replaceChildren(next);
      return;
    }
    const card = stage.parentElement, nextCard = nextStage.parentElement;
    card.className = nextCard.className;
    patchRows(list, nextList);
    replaceAround(stage, list, nextList);
    replaceAround(card, stage, nextStage);
  }

  function merge(older, recent) {
    const rows = [...older, ...recent];
    const outboxKey = (m) => m.ref ? "out:" + m.ref : m.id?.startsWith("out:") ? m.id : "";
    const sourceAliases = new Map();
    for (const m of rows) {
      const key = outboxKey(m);
      if (key && m.source_id) sourceAliases.set(m.source_id, key);
    }
    const messages = new Map();
    for (const m of rows) {
      const local = outboxKey(m), native = m.source_id || m.id;
      const key = local || sourceAliases.get(native) || native;
      if (!key) continue;
      const previous = messages.get(key);
      // Keep the source alias when the raw send rolls out of the newest window.
      if (local && previous?.source_id && !m.source_id) messages.set(key, { ...m, source_id: previous.source_id });
      else if (local || !outboxKey(previous || {})) messages.set(key, m);
    }
    return [...messages.values()].sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  }

  function firstUnread(detail, opened) {
    const boundary = detail.conv?.read_source || detail.history?.read;
    if (!boundary) return "";
    const through = detail.conv?.read_through;
    const base = through?.stream === boundary.stream ? Math.max(0, through.badge - boundary.badge) : opened.base || 0;
    if (base > 0 && !through && opened.appUnread !== boundary.last_badge - boundary.badge) return "";
    const badge = boundary.badge + base + 1;
    if (badge > boundary.last_badge) return "";
    const candidates = (detail.msgs || []).filter((m) => {
      const p = m.inbox_position;
      return p?.stream === boundary.stream && p.position > boundary.position && p.badge === badge &&
        (p.badged || (!base && p.position === boundary.position + 1));
    });
    return candidates.length === 1 ? candidates[0].id : "";
  }

  function unreadMention(detail, opened, before) {
    if (!opened.count || opened.mentionVisited || detail.history_unavailable || detail.conv?.ext !== "larkx") return {};
    const mentions = (m) => m.at_me && !m.mine && m.view?.kind !== "recalled";
    const messages = detail.msgs || [];
    if (!detail.history) {
      if (!opened.atMe) return {};
      const unread = detail.lark?.topic_mode ? messages.filter(window.collieInboxLark.isRoot) : messages;
      return { id: unread.slice(-opened.count).find(mentions)?.id };
    }
    const boundary = detail.conv?.read_source || detail.history.read;
    if (!boundary) return {};
    const through = detail.conv?.read_through;
    const covered = through?.stream === boundary.stream ? Math.max(through.badge, boundary.badge) : boundary.badge + (opened.base || 0);
    if (covered >= boundary.last_badge ||
        (covered > boundary.badge && through?.stream !== boundary.stream && opened.appUnread !== boundary.last_badge - boundary.badge)) return {};
    const stream = messages.filter((m) => m.inbox_position?.stream === boundary.stream);
    const coveredPosition = through?.stream === boundary.stream ? Math.max(through.position, boundary.position) : boundary.position;
    const unread = (m) => m.inbox_position.position > coveredPosition &&
      (m.inbox_position.badge > covered || (m.inbox_position.badge === covered && (covered === boundary.badge || through?.stream === boundary.stream)));
    const more = opened.atMe && !!before && !opened.anchorId && !stream.some((m) => !unread(m));
    return { id: stream.find((m) => unread(m) && mentions(m))?.id, more };
  }

  window.collieInboxHistory = { patchList, patchDetail, merge, firstUnread, unreadMention };
})();
