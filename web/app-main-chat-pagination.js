collieApp.register(function* (shared) {
  "use strict";
  yield {
    get older() { return older; }, set older(value) { older = value; },
    get olderBusy() { return olderBusy; }, set olderBusy(value) { olderBusy = value; },
    get olderFailedBefore() { return olderFailedBefore; }, set olderFailedBefore(value) { olderFailedBefore = value; },
    get superScrollRAF() { return superScrollRAF; }, set superScrollRAF(value) { superScrollRAF = value; },
    get olderPrefetch() { return olderPrefetch; },
    get inboxOlderPrefetch() { return inboxOlderPrefetch; },
    get prefetchOlder() { return prefetchOlder; },
    get chatEntries() { return chatEntries; },
    get receiptAttemptIsNewer() { return receiptAttemptIsNewer; },
    get canLoadOlder() { return canLoadOlder; },
    get loadOlder() { return loadOlder; },
    get loadAround() { return loadAround; },
    get loadNewer() { return loadNewer; },
    get historyPagingHTML() { return historyPagingHTML; },
    get readingHistory() { return !!historyWindow; },
    get leaveHistory() { return leaveHistory; },
    get updateHistoricalEntries() { return updateHistoricalEntries; },
    get centerTop() { return centerTop; },
    get chatEntrySelector() { return chatEntrySelector; },
    get jumpToEntry() { return jumpToEntry; },
    get entryScrolling() { return entryScrolling(); },
    get jumpPinned() { return isJumpPinned(); },
    get jumpPinId() { return isJumpPinned() ? jumpPin.id : ""; },
  };

  let older = [], olderMore = null, olderBefore = "", olderBusy = false, olderFailedBefore = "", superScrollRAF = 0;
  let historyWindow = null, entryScroll = null, jumpPin = null;
  const entryScrolling = () => entryScroll !== null && entryScroll.placement === shared.readPlacement;
  const isJumpPinned = () => jumpPin !== null && jumpPin.placement === shared.readPlacement;
  const HISTORY_PREFETCH_MS = 10_000;
  function historyPrefetch({ keepTimeout = false } = {}) {
    let pending;
    function cancel() {
      if (!pending) return;
      clearTimeout(pending.timer);
      pending.controller.abort();
      pending = null;
    }
    function prime(url) {
      if (pending?.url === url && pending.until > Date.now()) return;
      cancel();
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), HISTORY_PREFETCH_MS);
      pending = { url, controller, timer, until: Date.now() + HISTORY_PREFETCH_MS,
        promise: Promise.resolve().then(() => (0, shared.api)(url, { signal: controller.signal })).catch((err) => {
          if (!controller.signal.aborted) console.debug("prefetching conversation history:", err.message);
          return null;
        }).finally(() => clearTimeout(timer)) };
    }
    function get(url) {
      if (pending?.url === url && pending.until > Date.now()) {
        const { promise, timer } = pending;
        if (!keepTimeout) clearTimeout(timer);
        pending = null;
        return promise;
      }
      cancel();
      return null;
    }
    return { prime, get, cancel };
  }
  const olderPrefetch = historyPrefetch(), inboxOlderPrefetch = historyPrefetch({ keepTimeout: true });
  const mergeTopicColors = (colors) => {
    if (!colors || typeof colors !== "object") return;
    shared.sup.topic_colors = { ...(shared.sup.topic_colors || {}), ...colors };
  };
  const historyURL = (edge, id) => "/api/super/earlier?" + edge + "=" + encodeURIComponent(id);
  const olderCursor = () => historyWindow?.before || olderBefore || liveEntries()[0]?.id;
  function prefetchOlder() {
    if (shared.view !== "collie" || !canLoadOlder() || olderBusy || olderFailedBefore) return;
    const before = olderCursor();
    if (before) olderPrefetch.prime(historyURL("before", before));
  }
  function receiptAttemptIsNewer(receipt, entry) {
    return Number(receipt.trigger_id.slice(1)) > Number(entry.trigger_id?.slice(1) || 0);
  }
  function updateHistoricalEntries(update) {
    older = older.map(update);
    if (historyWindow) historyWindow.entries = historyWindow.entries.map(update);
  }
  function liveEntries() {
    const have = new Set(shared.sup.entries.map((e) => e.id));
    return [...older.filter((e) => !have.has(e.id)), ...shared.sup.entries];
  }
  function chatEntries() {
    const have = new Set(shared.sup.entries.map((e) => e.id));
    const clients = new Set(shared.sup.entries.map((e) => e.client_id).filter(Boolean));
    for (let i = shared.pendingSays.length - 1; i >= 0; i--) {
      const mine = shared.pendingSays[i];
      if (have.has(mine.id) || clients.has(mine.client_id)) shared.pendingSays.splice(i, 1);
    }
    const lateSummaries = shared.sup.late_summaries;
    if (lateSummaries) {
      updateHistoricalEntries((e) => {
        const updated = lateSummaries[e.id];
        return updated && updated !== e ? updated : e;
      });
    }
    const late = shared.sup.late_receipts;
    if (late) {
      const lateValues = Object.values(late);
      updateHistoricalEntries((e) => {
        const receipt = late[e.id];
        if (receipt?.trigger_id && receipt.entry_id === e.id && receipt !== e.receipt) {
          const state = e.receipt?.state;
          const pending = state === "unknown" || state === "sending" || state === "queued" || state === "offline";
          if (receiptAttemptIsNewer(receipt, e) || (receipt.trigger_id === e.trigger_id && pending)) {
            return { ...e, trigger_id: receipt.trigger_id, receipt };
          }
        }
        if (Array.isArray(e.failed_items) && e.failed_items.length) {
          let changed = false;
          const items = e.failed_items.map((it) => {
            const lr = (it.entry_id && late[it.entry_id]) || lateValues.find((r) => r?.trigger_id && r.trigger_id === it.trigger_id);
            if (!lr || lr === it.receipt || (lr.trigger_id !== it.trigger_id && !receiptAttemptIsNewer(lr, it))) return it;
            if (lr.trigger_id === it.receipt?.trigger_id && lr.state === it.receipt?.state && !!lr.retry === !!it.receipt?.retry && lr.confirmed === it.receipt?.confirmed) return it;
            changed = true;
            return { ...it, receipt: lr };
          });
          if (changed) {
            const active = items.filter((it) => it.receipt?.state === "unknown" || it.receipt?.state === "failed");
            const next = active[active.length - 1];
            return next
              ? { ...e, trigger_id: next.trigger_id, receipt: next.receipt, failed_items: items }
              : { ...e, failed_items: items, receipt: items[items.length - 1]?.receipt || e.receipt };
          }
        }
        return e;
      });
    }
    if (older.some((e) => e.silent_ack) || historyWindow?.entries.some((e) => e.silent_ack)) {
      const answered = new Set(shared.sup.entries.map((e) => e.cleared_ack).filter(Boolean));
      updateHistoricalEntries((e) => e.silent_ack && answered.has(e.id) ? { ...e, silent_ack: false } : e);
    }
    return historyWindow ? historyWindow.entries : [...liveEntries(), ...shared.pendingSays];
  }
  const canLoadOlder = () => !!olderFailedBefore || (historyWindow?.more ?? olderMore ?? !!shared.sup.earlier);
  function leaveHistory() {
    if (!historyWindow) return;
    historyWindow = null;
    olderFailedBefore = "";
    olderPrefetch.cancel();
  }
  function joinLive() {
    const { entries, more, newer, before, after } = historyWindow;
    const first = liveEntries()[0]?.id;
    if (newer && (!first || !collieChatUnread.atOrAfter(after, first))) return;
    const prefix = entries.filter((e) => !first || !collieChatUnread.atOrAfter(e.id, first));
    if (prefix.length) {
      older = [...prefix, ...older];
      olderMore = more;
      olderBefore = before;
    }
    leaveHistory();
  }
  // A missing target returns null. A failed or superseded request returns false.
  async function loadAround(id, current, nearest = false) {
    if (!id) return false;
    if (liveEntries().some((e) => e.id === id)) {
      leaveHistory();
    } else {
      let r;
      try {
        r = await (0, shared.api)(historyURL("around", id));
      } catch (err) {
        if (current()) (0, shared.toast)(err.message, "attn");
        return false;
      }
      if (!current()) return false;
      if (!r.entries.length || (!nearest && !r.entries.some((e) => e.id === id))) {
        if (!nearest) (0, shared.toast)(globalThis.CollieI18n?.t("chat.msgGone") ?? "这条消息已经不在这里");
        return null;
      }
      olderPrefetch.cancel();
      olderFailedBefore = "";
      mergeTopicColors(r.topic_colors);
      historyWindow = r;
      joinLive();
    }
    (0, shared.markProgrammaticScroll)();
    (0, shared.renderSuper)({ preserve: true });
    return true;
  }
  async function loadOlder() {
    const history = historyWindow;
    const before = olderFailedBefore || olderCursor();
    if (olderBusy || history?.newerBusy || !before) return false;
    olderBusy = true;
    (0, shared.renderSuper)({ preserve: true });
    const scroller = (0, shared.$)("#super-thread").parentElement;
    let anchor;
    try {
      const url = historyURL("before", before);
      const primed = olderPrefetch.get(url);
      const r = (primed && await primed) || await (0, shared.api)(url);
      if (history !== historyWindow || before !== (olderFailedBefore || olderCursor())) return false;
      mergeTopicColors(r.topic_colors);
      anchor = { ...(0, shared.captureCollieAnchor)(scroller, true), scrollTop: scroller.scrollTop };
      if (history) {
        history.entries = [...r.entries, ...history.entries];
        history.before = r.before || before;
        history.more = r.more;
      } else {
        older = [...r.entries, ...older];
        olderBefore = r.before || before;
        olderMore = r.more;
      }
      olderFailedBefore = "";
      return r.entries.length > 0;
    } catch (err) {
      if (history === historyWindow) olderFailedBefore = before;
      return false;
    } finally {
      olderBusy = false;
      (0, shared.renderSuper)({ preserve: true, restore: anchor });
    }
  }
  async function loadNewer(retry = false) {
    const history = historyWindow;
    if (!history?.newer || olderBusy || history.newerBusy || (history.newerFailed && !retry)) return;
    history.newerBusy = true;
    (0, shared.renderSuper)({ preserve: true });
    let restore;
    try {
      const r = await (0, shared.api)(historyURL("after", history.after));
      if (history !== historyWindow) return;
      mergeTopicColors(r.topic_colors);
      const scroller = (0, shared.$)("#super-thread").parentElement;
      restore = { ...(0, shared.captureCollieAnchor)(scroller, true), scrollTop: scroller.scrollTop };
      history.entries = [...history.entries, ...r.entries];
      history.after = r.after || history.after;
      history.newer = r.newer;
      history.newerFailed = false;
    } catch (err) {
      if (history === historyWindow) history.newerFailed = true;
    } finally {
      history.newerBusy = false;
      if (history === historyWindow) {
        if (restore) joinLive();
        (0, shared.renderSuper)({ preserve: true, restore });
      }
    }
  }
  // An edge can be reached without any scroll event when most rows are folded.
  function historyPagingHTML(html) {
    const rowClass = (direction) => direction === "newer" ? "earlier-row newer-row" : "earlier-row";
    const loading = (direction) => `<div class="${rowClass(direction)}" role="status">${globalThis.CollieI18n?.t("common.loading") ?? "加载中…"}</div>`;
    const button = (direction, label) => `<div class="${rowClass(direction)}"><button type="button" class="btn" data-load-${direction}>${label}</button></div>`;
    if (olderBusy) html = loading("older") + html;
    else if (olderFailedBefore) html = button("older", globalThis.CollieI18n?.t("chat.loadOlderFail") ?? "加载历史失败，重试") + html;
    else if (historyWindow?.more) html = button("older", globalThis.CollieI18n?.t("chat.loadOlder") ?? "加载更早消息") + html;
    if (historyWindow?.newerBusy) return html + loading("newer");
    if (historyWindow?.newer) return html + button("newer", historyWindow.newerFailed ? (globalThis.CollieI18n?.t("chat.loadNewerFail") ?? "加载更新消息失败，重试") : (globalThis.CollieI18n?.t("chat.loadNewer") ?? "加载更新消息"));
    return html;
  }
  // Where scroller sc puts element m in its middle.
  function centerTop(sc, m) {
    const sr = sc.getBoundingClientRect(), mr = m.getBoundingClientRect();
    return Math.max(0, Math.min(sc.scrollHeight - sc.clientHeight, sc.scrollTop + (mr.top - sr.top) - Math.max(24, (sc.clientHeight - mr.height) / 2)));
  }
  const chatEntrySelector = (id) => `:is(.msg, .event)[data-id="${CSS.escape(id)}"]`;
  async function jumpToEntry(id) {
    if (!id) return;
    const seq = ++shared.jumpSeq, placement = shared.readPlacement;
    const current = () => seq === shared.jumpSeq && placement === shared.readPlacement && shared.view === "collie";
    jumpPin = null;
    shared.activeCollieRestore = null;
    shared.readOpenPending = false;
    shared.pendingOpen = false;
    (0, shared.renderPendingBar)();
    const sel = `#super-thread ${chatEntrySelector(id)}`;
    if (typeof shared.clearTopicFilterForEntry === "function") shared.clearTopicFilterForEntry(id, { onlyIfKnown: true });
    // Folded into a run, or in the run open beside: show it there.
    const inRun = () => shared.runs.folded.has(id) || (!!shared.runOpen && shared.runs.member.get(id) === shared.runOpen.root);
    if (inRun()) { (0, shared.openRun)(shared.runs.member.get(id), id); return; }
    if (shared.sup.quiet_chat && shared.quietChatReveal !== id) {
      shared.quietChatReveal = id;
      (0, shared.renderSuper)();
    }
    let m = document.querySelector(sel);
    if (!m) {
      if (!await loadAround(id, current) || !current()) return;
      if (typeof shared.clearTopicFilterForEntry === "function") shared.clearTopicFilterForEntry(id);
      if (inRun()) { (0, shared.openRun)(shared.runs.member.get(id), id); return; }
      m = document.querySelector(sel);
      if (!m) {
        (0, shared.toast)(globalThis.CollieI18n?.t("chat.msgGone") ?? "这条消息已经不在这里");
        return;
      }
    }
    if (m.closest?.(".pt-hide") || m.classList?.contains?.("pt-hide")) {
      if (typeof shared.clearTopicFilter === "function") shared.clearTopicFilter();
      m = document.querySelector(sel);
      if (!m) return;
    }
    if (!current()) return;
    if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
    const sc = (0, shared.$)("#super-thread").parentElement;
    const want = centerTop(sc, m);
    const dist = want - sc.scrollTop;
    const smooth = !matchMedia("(prefers-reduced-motion: reduce)").matches;
    (0, shared.markProgrammaticScroll)();
    if (smooth && Math.abs(dist) > sc.clientHeight * 2.2) {
      sc.scrollTop = want - Math.sign(dist) * sc.clientHeight * 0.9;
    }
    shared.flashEntry = { id, until: Date.now() + 2200 };
    jumpPin = { id, placement };
    const scroll = entryScroll = { placement };
    try {
      await (0, shared.scrollToAsync)(sc, want, smooth ? "smooth" : "auto");
    } finally {
      if (entryScroll === scroll) {
        if (entryScrolling()) (0, shared.markProgrammaticScroll)();
        entryScroll = null;
      }
    }
    if (!current()) return;
    const hit = document.querySelector(sel);
    if (hit && isJumpPinned()) {
      const target = centerTop(sc, hit);
      if (Math.abs(sc.scrollTop - target) > 2) {
        (0, shared.markProgrammaticScroll)();
        sc.scrollTop = target;
      }
    }
    if (current()) shared.collieAnchorGuard?.arm((0, shared.captureCollieAnchor)(sc));
    (0, shared.captureViewScroll)("collie", null, shared.navCur);
    (0, shared.updateSuperJump)();
    shared.flashEntry = { id, until: Date.now() + 1550 };
    if (hit) {
      (0, shared.replayClass)(hit, "flash");
    }
    setTimeout(() => {
      if (shared.flashEntry.id === id && Date.now() >= shared.flashEntry.until) {
        document.querySelector(sel)?.classList.remove("flash");
      }
    }, 1600);
  }

});
