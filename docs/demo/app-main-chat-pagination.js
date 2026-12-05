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
    get centerTop() { return centerTop; },
    get chatEntrySelector() { return chatEntrySelector; },
    get jumpToEntry() { return jumpToEntry; },
  };

  let older = [], olderMore = null, olderBusy = false, olderFailedBefore = "", superScrollRAF = 0;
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
  const olderPageURL = (before) => "/api/super/earlier?before=" + encodeURIComponent(before);
  function prefetchOlder() {
    if (shared.view !== "collie" || !canLoadOlder() || olderBusy || olderFailedBefore) return;
    const before = chatEntries().find((e) => e.id)?.id;
    if (before) olderPrefetch.prime(olderPageURL(before));
  }
  function receiptAttemptIsNewer(receipt, entry) {
    return Number(receipt.trigger_id.slice(1)) > Number(entry.trigger_id?.slice(1) || 0);
  }
  function chatEntries() {
    const have = new Set(shared.sup.entries.map((e) => e.id));
    const clients = new Set(shared.sup.entries.map((e) => e.client_id).filter(Boolean));
    for (let i = shared.pendingSays.length - 1; i >= 0; i--) {
      const mine = shared.pendingSays[i];
      if (have.has(mine.id) || clients.has(mine.client_id)) shared.pendingSays.splice(i, 1);
    }
    const late = shared.sup.late_receipts;
    if (late && older.length) {
      older = older.map((e) => {
        const receipt = late[e.id];
        if (!receipt?.trigger_id || receipt.entry_id !== e.id || receipt === e.receipt) return e;
        const state = e.receipt?.state;
        const pending = state === "unknown" || state === "sending" || state === "queued" || state === "offline";
        return receiptAttemptIsNewer(receipt, e) || (receipt.trigger_id === e.trigger_id && pending)
          ? { ...e, trigger_id: receipt.trigger_id, receipt } : e;
      });
    }
    if (older.some((e) => e.silent_ack)) {
      const answered = new Set(shared.sup.entries.map((e) => e.cleared_ack).filter(Boolean));
      older = older.map((e) => e.silent_ack && answered.has(e.id) ? { ...e, silent_ack: false } : e);
    }
    const old = older.length ? older.filter((e) => !have.has(e.id)) : [];
    return old.length || shared.pendingSays.length ? [...old, ...shared.sup.entries, ...shared.pendingSays] : shared.sup.entries;
  }
  // More before what is shown? Until asked, guess from a full page.
  const canLoadOlder = () => !!olderFailedBefore || (olderMore ?? !!shared.sup.earlier);
  async function loadOlder(keepPos = true, untilId = "") {
    const before = olderFailedBefore || chatEntries().find((e) => e.id)?.id;
    if (olderBusy || !before) return false;
    olderBusy = true;
    (0, shared.renderSuper)();
    const scroller = (0, shared.$)("#super-thread").parentElement;
    let added = false;
    try {
      const url = olderPageURL(before) + (untilId ? "&until=" + encodeURIComponent(untilId) : "");
      const primed = olderPrefetch.get(url);
      const r = (primed && await primed) || await (0, shared.api)(url);
      const batch = r.entries || [];
      if (batch.length) {
        const seen = new Set(older.map((x) => x?.id));
        const fresh = batch.filter((x) => x?.id && !seen.has(x.id));
        if (fresh.length) {
          older = [...fresh, ...older];
          added = true;
        }
      }
      olderMore = batch.length ? !!r.more : false;
      olderFailedBefore = "";
    } catch (err) {
      olderFailedBefore = before;
      if (untilId) (0, shared.toast)(err.message, "attn");
    }
    const top = scroller.scrollTop, fromBottom = scroller.scrollHeight - top;
    olderBusy = false;
    (0, shared.renderSuper)();
    if (keepPos) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
      (0, shared.markProgrammaticScroll)();
      scroller.scrollTop = olderFailedBefore ? top : scroller.scrollHeight - fromBottom; // stay where you were reading
    }
    return added;
  }
  // Where scroller sc puts element m in its middle.
  function centerTop(sc, m) {
    const sr = sc.getBoundingClientRect(), mr = m.getBoundingClientRect();
    return Math.max(0, Math.min(sc.scrollHeight - sc.clientHeight, sc.scrollTop + (mr.top - sr.top) - Math.max(24, (sc.clientHeight - mr.height) / 2)));
  }
  const chatEntrySelector = (id) => `:is(.msg, .event)[data-id="${CSS.escape(id)}"]`;
  async function jumpToEntry(id) {
    if (!id) return;
    const seq = ++shared.jumpSeq;
    shared.activeCollieRestore = null;
    shared.pendingOpen = false;
    (0, shared.renderPendingBar)();
    const sel = `#super-thread ${chatEntrySelector(id)}`;
    // Folded into a run, or in the run open beside: show it there.
    const inRun = () => shared.runs.folded.has(id) || (!!shared.runOpen && shared.runs.member.get(id) === shared.runOpen.root);
    if (inRun()) { (0, shared.openRun)(shared.runs.member.get(id), id); return; }
    if (shared.sup.quiet_chat && shared.quietChatReveal !== id) {
      shared.quietChatReveal = id;
      (0, shared.renderSuper)();
    }
    let m = document.querySelector(sel);
    let guards = 0;
    while (!m && canLoadOlder() && guards++ < 40) {
      while (olderBusy) await (0, shared.sleep)(35);
      if (seq !== shared.jumpSeq) return;
      m = document.querySelector(sel);
      if (m) break;
      const ok = await loadOlder(false, id);
      if (seq !== shared.jumpSeq) return;
      if (inRun()) { (0, shared.openRun)(shared.runs.member.get(id), id); return; }
      m = document.querySelector(sel);
      if (!ok) break;
    }
    if (!m) {
      if (!olderFailedBefore) (0, shared.toast)("这条消息太早了，已经不在这里");
      return;
    }
    if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
    const sc = (0, shared.$)("#super-thread").parentElement;
    const want = centerTop(sc, m);
    const dist = want - sc.scrollTop;
    const smooth = !matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (smooth && Math.abs(dist) > sc.clientHeight * 2.2) {
      sc.scrollTop = want - Math.sign(dist) * sc.clientHeight * 0.9;
    }
    shared.flashEntry = { id, until: Date.now() + 2200 };
    await (0, shared.scrollToAsync)(sc, want, smooth ? "smooth" : "auto");
    (0, shared.captureViewScroll)("collie", null, shared.navCur);
    (0, shared.updateSuperJump)();
    if (seq !== shared.jumpSeq) return;
    shared.flashEntry = { id, until: Date.now() + 1550 };
    const hit = document.querySelector(sel);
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
