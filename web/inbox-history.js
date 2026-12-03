// Keep the scrolling element and unchanged messages mounted across inbox refreshes.
(() => {
  const DETAIL_CACHE_SIZE = 20, DETAIL_TTL_MS = 5 * 60_000;
  function documentDetails() {
    // Mounted cards keep their state until release. Closed cards share the inbox detail limits.
    const details = new Map();
    let expiry;
    function prune() {
      clearTimeout(expiry);
      const now = Date.now();
      let next = Infinity;
      for (const [id, state] of details) {
        if (!state.until) continue;
        if (state.until <= now || details.size > DETAIL_CACHE_SIZE) details.delete(id);
        else next = Math.min(next, state.until);
      }
      if (next < Infinity) expiry = setTimeout(prune, next - now);
    }
    return {
      peek: (id) => details.get(id),
      use(id, create) {
        const old = details.get(id), now = Date.now();
        const state = old && (!old.until || old.until > now) ? old : create();
        if (!old || old.until) state.until = now + DETAIL_TTL_MS;
        details.delete(id);
        details.set(id, state);
        prune();
        return state;
      },
      open(state) {
        state.until = 0;
        prune();
      },
      close(state) {
        state.until = Date.now() + DETAIL_TTL_MS;
        prune();
      },
      clear() {
        details.clear();
        clearTimeout(expiry);
      },
    };
  }

  function refreshDocAI(ask, render) {
    return async (card, state) => {
      if (document.visibilityState !== "visible" || state.aiLoading || state.busy) return;
      state.aiLoading = true;
      try {
        const ai = await ask(state, "ai_status");
        if (!card.isConnected || state.busy || JSON.stringify(ai) === JSON.stringify(state.detail.doc.ai)) return;
        state.detail.doc.ai = ai;
        card.querySelector('[data-doc-action="ai-toggle"]')?.setAttribute("aria-checked", String(!!ai.enabled));
        const status = card.querySelector("[data-doc-ai-status]"), html = render(state);
        if (status && status._markup !== html) { status.innerHTML = html; status._markup = html; }
      } catch (err) {
        console.debug("document AI status:", err.message);
      } finally {
        state.aiLoading = false;
      }
    };
  }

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

  function patchDocumentCard(previous, next) {
    if (previous?.dataset.docCard !== next?.dataset.docCard || !previous?.dataset.docCard) return false;
    const focused = document.activeElement;
    const name = previous.contains(focused) ? [...focused.attributes].find((attr) => attr.name.startsWith("data-doc-")) : null;
    const selector = name ? `[${name.name}="${CSS.escape(name.value)}"]` : "";
    const selection = focused instanceof HTMLTextAreaElement ? [focused.selectionStart, focused.selectionEnd] : null;
    const open = previous.querySelector(".doc-context[open]");
    if (open) next.querySelector(".doc-context")?.setAttribute("open", "");
    replaceDocumentCard(previous, next);
    const same = selector && next.querySelector(selector);
    if (same) {
      same.focus({ preventScroll: true });
      if (selection && same instanceof HTMLTextAreaElement) same.setSelectionRange(...selection);
    }
    return true;
  }

  function replaceDocumentCard(previous, next) {
    const threadList = next.querySelector(".doc-threads");
    const threadScroll = previous.querySelector(".doc-threads")?.scrollLeft || 0;
    const docs = window.collieInboxDocs;
    docs.release(previous);
    previous.replaceWith(next);
    if (threadList) threadList.scrollLeft = threadScroll;
    docs.mount(next);
  }

  function replaceContents(root, next) {
    const docs = window.collieInboxDocs;
    docs?.release(root.querySelector(".doc-card"));
    root.replaceChildren(next);
    docs?.mount(root.querySelector(".doc-card"));
  }

  function patchList(body, html) {
    const old = body.querySelector(".inbox-split"), detail = old?.querySelector("#inbox-detail");
    const next = parse(html), split = next.querySelector(".inbox-split"), nextDetail = split?.querySelector("#inbox-detail");
    if (!detail || !nextDetail) {
      replaceContents(body, next);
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
    const documentCard = detail.querySelector(".doc-card");
    if (preserve && patchDocumentCard(documentCard, next.querySelector(".doc-card"))) return;
    const list = stage?.querySelector(".conv-msgs"), nextList = nextStage?.querySelector(".conv-msgs");
    if (!preserve || !list || !nextList || list.className !== nextList.className ||
        list.getAttribute("aria-label") !== nextList.getAttribute("aria-label")) {
      replaceContents(detail, next);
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

  function applyReceipts(messages, history) {
    const { peer_reads: peers, group_reads: groups } = history || {};
    if (!peers && !groups) return messages;
    return messages.map((m) => {
      const id = m.source_id || m.id;
      const peer = peers && Object.hasOwn(peers, id) ? peers[id] ?? undefined : m.peer_read;
      const group = groups && Object.hasOwn(groups, id) ? groups[id] ?? undefined : m.group_read;
      if (m.peer_read === peer && m.group_read?.read === group?.read && m.group_read?.unread === group?.unread) return m;
      return { ...m, peer_read: peer, group_read: group };
    });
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
    const messages = detail.msgs || [];
    const start = messages.findIndex((m) => m.id === opened.anchorId);
    const mentions = (m) => m.at_me && !m.mine && m.view?.kind !== "recalled";
    if (start < 0) {
      const boundary = detail.history && (detail.conv.read_source || detail.history.read);
      if (!opened.atMe || !boundary) return { more: false };
      const inStream = (m) => m.inbox_position?.stream === boundary.stream;
      if (!messages.some((m) => inStream(m) && m.inbox_position.position <= boundary.position)) {
        return { more: !!before };
      }
      const through = detail.conv.read_through;
      const hasLocalPosition = through?.stream === boundary.stream;
      if (opened.base && !hasLocalPosition) return { more: false };
      const position = hasLocalPosition ? Math.max(boundary.position, through.position) : boundary.position;
      const first = messages.find((m) => inStream(m) && m.inbox_position.position > position && mentions(m));
      return { id: first?.id, more: false };
    }
    if (!detail.history && !opened.atMe) return {};
    const stream = detail.history && messages[start].inbox_position?.stream;
    const first = messages.slice(start).find((m) => (!stream || m.inbox_position?.stream === stream) &&
      mentions(m) &&
      (stream || !detail.lark?.topic_mode || window.collieInboxLark.isRoot(m)));
    return { id: first?.id };
  }

  window.collieInboxHistory = { DETAIL_CACHE_SIZE, DETAIL_TTL_MS, documentDetails, refreshDocAI, replaceDocumentCard, patchList, patchDetail, merge, applyReceipts, firstUnread, unreadMention };
})();
