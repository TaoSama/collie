// Topics and goals (话题与目标) on the page, while the hub setting is on: the
// topic bar above the composer, each topic's run of chat washed in its color
// with its name on top, a topic or a goal file read beside the chat, and the
// task panel's 目标 tab. Off, none of it is on the page.
collieApp.register(function* (shared) {
  "use strict";
  yield {
    get taskGoals() { return taskGoals; },
    get paintTopics() { return paintTopics; },
    get goalsChanged() { return goalsChanged; },
    get topicFilter() { return enabled ? filter : ""; },
    get topicReaderEntries() { return reading?.kind === "topic" ? readerEntries : []; },
    get topicReaderName() { return reading?.kind === "topic" ? reading.name : ""; },
  };

  const T = window.collieTopics;
  const { esc } = shared;
  const GOALS_REFRESH_MS = 10e3;
  const READER_W = 420;
  const PANE_CLOSE_MS = 360; // the beside pane's slide-out
  const GOAL_FILE = /(^|\/)okr(-done)?\.md$/;
  const WASH_INSET = 14, WASH_TOP = 8, WASH_BOTTOM = 12;
  const on = () => shared.sup?.topics_goals === true;
  const $ = (s, el) => (0, shared.$)(s, el), $$ = (s, el) => (0, shared.$$)(s, el);

  let enabled = false, topics = new Map();
  let filter = "", barOpen = false, washes = shared.store.get("topicWashes", true) !== false;
  let okr = { loaded: false }, okrAt = 0, okrLoad = null, okrGen = 0;
  let reading = null, readerEntries = []; // { kind: "topic" | "file", name, line }
  let laneSig = "", laneSegs = [], bar = null, washLayer = null, washRAF = 0;

  const chatEntries = () => shared.drawn?.allEntries?.length ? shared.drawn.allEntries : shared.sup.entries || [];
  const refreshTopics = () => {
    const opts = typeof shared.activePending === "function" ? { pending: shared.sup.pending, activePending: shared.activePending() } : {};
    if (Array.isArray(shared.sup?.workers)) {
      opts.workers = shared.sup.workers;
      opts.workerStatus = shared.workerStatus;
    }
    topics = T.buildTopics(shared.sup.topics, chatEntries(), opts);
  };

  // ───────── switching on and off, as the hub's snapshot says
  function sync() {
    if (on() === enabled) return;
    enabled = on();
    document.body.classList.toggle("topics-on", enabled);
    document.body.classList.toggle("ptx-nowash", enabled && !washes);
    if (enabled) {
      bar = Object.assign(document.createElement("div"), { className: "ptx-bar", id: "ptx-bar", hidden: true });
      const wrap = $("#pending-wrap");
      wrap.parentElement.insertBefore(bar, wrap);
      const box = $("#super-thread");
      if (box?.parentElement) {
        washLayer = Object.assign(document.createElement("div"), { className: "pt-washes" });
        washLayer.setAttribute("aria-hidden", "true");
        box.before(washLayer);
      }
      const vCollie = $("#v-collie");
      if (vCollieMO && vCollie) vCollieMO.observe(vCollie, { attributes: true, attributeFilter: ["hidden"] });
      loadGoals(true);
      return;
    }
    bar?.remove(); bar = null;
    if (typeof window !== "undefined") window.collieTime?.syncTimers?.();
    washLayer?.remove(); washLayer = null;
    vCollieMO?.disconnect(); clearWashObserver();
    if (washRAF) { cancelAnimationFrame(washRAF); washRAF = 0; }
    filter = ""; barOpen = false;
    clearLanes(); closeReader();
    okr = { loaded: false }; okrAt = 0; okrLoad = null;
    okrGen++; // a read still under way belongs to the time it was on
    shared.renderTaskPanel();
  }

  // ───────── goals: memory/okr.md, for the task panel's 目标 tab
  function loadGoals(force) {
    if ((okrLoad && !force) || (!force && Date.now() - okrAt < GOALS_REFRESH_MS)) return;
    const gen = ++okrGen;
    const request = okrLoad = shared.api("/api/super/memory?area=goals", { signal: AbortSignal.timeout(GOALS_REFRESH_MS) }).then(({ files = [] }) => {
      if (gen !== okrGen) return;
      const cur = files.find((f) => f.name === "okr.md"), done = files.find((f) => f.name === "okr-done.md");
      okr = { ...T.parseOKR(cur?.text || ""), loaded: true, exists: !!cur, doneExists: !!done, text: cur?.text || "", doneText: done?.text || "" };
    }).catch((err) => {
      if (gen === okrGen) okr = { ...okr, error: err.message || String(err) };
    }).finally(() => {
      if (okrLoad !== request) return;
      okrLoad = null;
      okrAt = Date.now();
      if (enabled) shared.renderTaskPanel();
    });
  }
  // A goal file saved in the memory page: read it again now.
  function goalsChanged(path) {
    if (enabled && GOAL_FILE.test(String(path || ""))) loadGoals(true);
  }
  // The 目标 tab's count and content, or null while it is off.
  function taskGoals() {
    sync();
    if (!enabled) return null;
    loadGoals(false);
    refreshTopics();
    return { count: okr.loaded && !okr.error ? okr.open : null, html: T.goalsHTML(okr, topics, esc) };
  }

  // ───────── the chat: a run of one topic's messages, washed in its color
  const entryOf = (el) => el.dataset.id || el.querySelector(".msg[data-id]")?.dataset.id || "";
  const own = (el) => el.classList.contains("pt-seg");
  function clearLanes() {
    const box = $("#super-thread");
    if (box) {
      for (const el of $$(":scope > .pt-seg", box)) el.remove();
      for (const el of $$(":scope > [data-pt-topic], :scope > [data-pt-end], :scope > .pt-hide", box)) {
        el.removeAttribute("data-pt-topic"); el.removeAttribute("data-pt-end"); el.classList.remove("pt-hide");
      }
    }
    washLayer?.replaceChildren();
    clearWashObserver();
    laneSig = "";
    laneSegs = [];
  }
  // Called after the chat is drawn.
  function paintTopics() {
    sync();
    if (!enabled) return;
    refreshTopics();
    if (filter && !topics.has(filter)) filter = "";
    renderBar();
    const box = $("#super-thread");
    if (!box || shared.view !== "collie") { clearWashObserver(); return; }
    const kids = [...box.children].filter((el) => !own(el));
    const entries = chatEntries(), eff = T.effectiveTopics(entries);
    const byId = new Map(entries.filter((e) => e?.id).map((e) => [e.id, e]));
    const pending = entries.filter((e) => e && !e.id && !e.removed && e.role === "user");
    let pi = 0;
    const resolved = kids.map((el) => {
      const id = entryOf(el), e = id ? byId.get(id) : (el.classList?.contains("mine") && pi < pending.length ? pending[pi++] : null);
      return { el, id: id || (e ? (e._k || "p" + pi) : ""), e };
    });
    const sig = resolved.map(({ id, e }) => id + ":" + (e ? eff.get(e) || "" : "")).join("|");
    if (sig === laneSig && laneSegs.every((g) => g.badge.isConnected && g.end.isConnected)) { applyFilter(); return; }
    const keep = scrollKeeper(box.parentElement, kids), keepSegs = new Set();
    laneSig = sig; laneSegs = [];
    let prev = "";
    for (const { el, id, e } of resolved) {
      const name = e && eff.get(e), t = name && topics.get(name);
      if (!t) {
        el.removeAttribute("data-pt-topic");
        // Untagged messages end a run; dates and paging between two of its messages do not.
        if (id) prev = "";
        continue;
      }
      el.dataset.ptTopic = t.name;
      if (prev === t.name) { laneSegs.at(-1).end = el; continue; }
      let badge = el.previousElementSibling;
      if (!badge?.classList.contains("pt-seg") || badge.dataset.ptSeg !== t.name) {
        badge = Object.assign(document.createElement("div"), { className: "pt-seg" });
        badge.dataset.ptSeg = t.name;
        badge.innerHTML = `<button type="button" class="pt-badge" data-pt-open="${esc(t.name)}"><span>${esc(t.name)}</span></button>`;
        el.before(badge);
      }
      const tc = `var(--topic-${t.color})`;
      if (badge.style.getPropertyValue("--tc") !== tc) badge.style.setProperty("--tc", tc);
      keepSegs.add(badge);
      laneSegs.push({ t, badge, end: el });
      prev = t.name;
    }
    const ends = new Set(laneSegs.map((g) => g.end));
    for (const el of kids) {
      if (ends.has(el)) { if (el.getAttribute("data-pt-end") === null) el.setAttribute("data-pt-end", ""); }
      else if (el.getAttribute("data-pt-end") !== null) el.removeAttribute("data-pt-end");
    }
    for (const el of $$(":scope > .pt-seg", box)) if (!keepSegs.has(el)) el.remove();
    applyFilter();
    keep();
  }
  // Drawing the topic names above the runs adds height: keep the reader where
  // they were, at the bottom or on the same message.
  function scrollKeeper(scroller, kids) {
    const atBottom = !shared.jumpPinned && scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= shared.AT_BOTTOM_PX;
    const top = scroller.getBoundingClientRect().top;
    const pin = shared.jumpPinned && shared.jumpPinId && kids.find((el) => entryOf(el) === shared.jumpPinId && !el.classList?.contains("pt-hide"));
    const anchor = atBottom ? null : pin || kids.find((el) => !el.classList?.contains("pt-hide") && el.getBoundingClientRect().bottom > top);
    const before = anchor?.getBoundingClientRect().top;
    return () => {
      if (shared.entryScrolling) return;
      if (atBottom) { shared.markProgrammaticScroll?.(); scroller.scrollTop = scroller.scrollHeight; }
      else if (anchor?.isConnected) {
        const delta = anchor.getBoundingClientRect().top - before;
        if (delta) { shared.markProgrammaticScroll?.(); scroller.scrollTop += delta; }
      }
    };
  }
  const washObserved = new Set();
  let washRO = null, vCollieMO = null;
  function clearWashObserver() { if (!washObserved.size) return; washRO?.disconnect(); washObserved.clear(); }
  function syncWashObserver(box, active) {
    if (!washRO) return;
    if (!enabled || !washes || !active || !box) { clearWashObserver(); return; }
    // Observe both the thread's border box (column padding changes) and its
    // direct children (row height changes in short threads clamped by min-height: 100%).
    const want = new Set([box, ...box.children]);
    for (const el of washObserved) if (!want.has(el)) { washRO.unobserve(el); washObserved.delete(el); }
    for (const el of want) if (!washObserved.has(el)) { washRO.observe(el, el === box ? { box: "border-box" } : undefined); washObserved.add(el); }
  }
  function segEndBottom(end) {
    let bottom = end.offsetTop + end.offsetHeight;
    const acts = end.querySelector?.(".msg-acts");
    if (acts && acts.offsetParent) {
      const extra = acts.getBoundingClientRect().bottom - end.getBoundingClientRect().bottom;
      if (extra > 0.5) bottom += Math.ceil(extra);
    }
    return bottom;
  }
  function scheduleWashes() {
    if (washRAF || !enabled) return;
    washRAF = requestAnimationFrame(() => { washRAF = 0; placeWashes(); });
  }
  function placeWashes() {
    if (washRAF) { cancelAnimationFrame(washRAF); washRAF = 0; }
    const box = $("#super-thread");
    if (!box || !enabled || !washLayer || shared.view !== "collie" || box.offsetParent === null) { clearWashObserver(); return; }
    const segs = washes ? laneSegs.filter((g) => g.badge.isConnected && g.end.isConnected && g.badge.offsetParent && g.end.offsetParent) : [];
    syncWashObserver(box, segs.length > 0);
    const cs = getComputedStyle(box);
    const insetL = Math.max(0, Math.round(parseFloat(cs.paddingLeft) - WASH_INSET));
    const insetR = Math.max(0, Math.round(parseFloat(cs.paddingRight) - WASH_INSET));
    const boxRect = box.getBoundingClientRect(), layerRect = washLayer.getBoundingClientRect();
    const baseLeft = Math.round(boxRect.left - layerRect.left), baseTop = Math.round(boxRect.top - layerRect.top);
    const left = baseLeft + insetL;
    const width = Math.max(0, Math.round(box.clientWidth - insetL - insetR));
    const minTop = baseTop, maxBottom = baseTop + box.offsetHeight;
    const want = segs.map((g) => {
      const top = Math.max(minTop, Math.round(baseTop + g.badge.offsetTop - WASH_TOP));
      const bottom = Math.min(maxBottom, Math.round(baseTop + segEndBottom(g.end) + WASH_BOTTOM));
      return `--tc:var(--topic-${g.t.color});top:${top}px;height:${Math.max(0, bottom - top)}px;left:${left}px;width:${width}px`;
    });
    const have = washLayer.children;
    while (have.length > want.length) have[have.length - 1].remove();
    for (let i = 0; i < want.length; i++) {
      let w = have[i];
      if (!w) { w = Object.assign(document.createElement("div"), { className: "pt-wash" }); washLayer.append(w); }
      if (w.getAttribute("style") !== want[i]) w.setAttribute("style", want[i]);
    }
  }
  const threadBox = $("#super-thread");
  if (typeof ResizeObserver === "function") washRO = new ResizeObserver(() => { if (enabled && washes) placeWashes(); });
  if (typeof MutationObserver === "function") {
    vCollieMO = new MutationObserver(() => {
      if ($("#v-collie")?.hidden) { clearWashObserver(); closeBar(false); }
      else if (enabled && washes) scheduleWashes();
    });
  }
  threadBox?.addEventListener("toggle", scheduleWashes, true);
  threadBox?.addEventListener("load", scheduleWashes, true);
  document.fonts?.ready.then(scheduleWashes);

  // ───────── the bar: every topic, and one shown on its own in place
  function syncChipsMask(chips) {
    if (!chips) return;
    const update = () => chips.classList.toggle("at-end", (chips.scrollWidth || 0) - (chips.clientWidth || 0) - (chips.scrollLeft || 0) <= 2);
    update();
    if (!chips._maskBound) { chips._maskBound = true; chips.addEventListener?.("scroll", update, { passive: true }); }
  }
  const cssEsc = (v) => (typeof CSS !== "undefined" && CSS.escape ? CSS.escape(v) : String(v).replace(/["\\]/g, "\\$&"));
  const chipVisible = (chips, el) => {
    const c = el && chips?.getBoundingClientRect?.(), b = el?.getBoundingClientRect?.();
    return !!el && (!c || !b || c.width <= 0 || (b.left >= c.left - 1 && b.right <= c.right + 1));
  };
  function captureBarFocus(prevFilter) {
    const el = document.activeElement;
    if (!el || !bar?.contains?.(el)) return null;
    try { if (typeof el.matches === "function" && !el.matches(":focus-visible")) return null; } catch { return null; }
    if (el.hasAttribute?.("data-ptx-eye")) return { kind: "eye" };
    if (el.hasAttribute?.("data-ptx-bar-toggle")) return { kind: "toggle" };
    return el.hasAttribute?.("data-ptx-filter") ? { kind: "filter", val: el.dataset?.ptxFilter || "", prevFilter } : null;
  }
  function renderBar({ reveal = false, prevFilter = filter, skipFocus = false } = {}) {
    if (!bar) return;
    bar.hidden = topics.size === 0;
    bar.classList.toggle("has-filter", !!filter);
    const html = T.barHTML(topics, { filter, open: barOpen, washes, shown: filter ? topics.get(filter)?.ids.length || 0 : 0, formatTime: shared.sepTime }, esc);
    if (bar._html === html) {
      if (typeof window !== "undefined") window.collieTime?.syncTimers?.();
      return;
    }
    const prevScroll = bar.querySelector?.(".ptx-chips")?.scrollLeft || 0, prevPanelScroll = bar.querySelector?.(".ptx-bar-panel")?.scrollTop || 0, focusKey = skipFocus ? null : captureBarFocus(prevFilter);
    bar.innerHTML = bar._html = html;
    if (typeof window !== "undefined") window.collieTime?.syncTimers?.(barOpen ? bar : null);
    const panelEl = prevPanelScroll && bar.querySelector?.(".ptx-bar-panel"); if (panelEl) panelEl.scrollTop = prevPanelScroll;
    // Preserve horizontal scroll across redraws; only reveal when filter changed.
    const chips = bar.querySelector?.(".ptx-chips");
    if (chips) {
      if (prevScroll) chips.scrollLeft = prevScroll;
      const onChip = reveal ? chips.querySelector?.(".ptx-chip.on") : null;
      const c = onChip && chips.getBoundingClientRect?.(), b = onChip?.getBoundingClientRect?.();
      if (c && b && c.width > 0) {
        if (b.left < c.left) chips.scrollLeft -= (c.left - b.left) + 4;
        else if (b.right > c.right) chips.scrollLeft += (b.right - c.right) + 8;
      } else onChip?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
      syncChipsMask(chips);
    }
    if (focusKey && !runCoversBar()) {
      const name = focusKey.kind === "filter" ? (focusKey.val || focusKey.prevFilter) : "";
      const chip = name && bar.querySelector?.(`.ptx-chip[data-ptx-filter="${cssEsc(name)}"]`);
      const target = focusKey.kind === "eye" ? bar.querySelector?.("[data-ptx-eye]")
        : focusKey.kind === "toggle" ? bar.querySelector?.("[data-ptx-bar-toggle]")
        : chipVisible(chips, chip) ? chip : bar.querySelector?.("[data-ptx-bar-toggle]");
      target?.focus?.({ preventScroll: true });
    }
  }
  window.addEventListener?.("resize", () => { if (enabled && bar && !bar.hidden) syncChipsMask(bar.querySelector?.(".ptx-chips")); });
  function applyFilter() {
    const box = $("#super-thread");
    for (const el of box.children) el.classList.toggle("pt-hide", !!filter && (el.dataset.ptTopic || el.dataset.ptSeg || "") !== filter);
    placeWashes();
  }
  const inWindow = (name) => $$("#super-thread > [data-pt-topic]").some((el) => el.dataset.ptTopic === name);
  const closePending = () => { if (shared.pendingOpen) { shared.pendingOpen = false; shared.renderPendingBar?.(); } };
  function pendingEntryId(name) {
    const t = name && topics.get(name);
    if (!t || t.state !== "pending") return "";
    if (t.pendingId) return t.pendingId;
    const opts = $("#super-thread")?.querySelectorAll?.(`[data-pt-topic="${cssEsc(name)}"] .reply-opts[data-entry]`);
    return opts?.length ? opts[opts.length - 1].dataset?.entry || "" : "";
  }
  function focusDecision(id, prevFilter = "") {
    const placement = shared.readPlacement, topic = filter;
    const finish = () => {
      if (placement !== shared.readPlacement || filter !== topic || shared.view !== "collie") return;
      const sel = `:is(.msg, .event)[data-id="${cssEsc(id)}"]`;
      const inRun = !!shared.runOpen && !pane?.hidden;
      const hit = (inRun && (document.querySelector?.(`#run-thread ${sel}`) || [...(runBox?.children || [])].find((el) => entryOf(el) === id)))
        || document.querySelector?.(`#super-thread ${sel}`)
        || [...($("#super-thread")?.children || [])].find((el) => entryOf(el) === id);
      if (!hit || hit.classList?.contains("pt-hide")) {
        if (!shared.runOpen && filter && !inWindow(filter)) { filter = prevFilter; renderBar(); applyFilter(); }
        return;
      }
      if (typeof shared.jumpToEntry !== "function") {
        hit.scrollIntoView?.({ block: "center" });
        shared.replayClass ? shared.replayClass(hit, "flash") : hit.classList?.add("flash");
      }
      hit.querySelector?.(".reply-opt, .reply-ack")?.focus?.({ preventScroll: true });
    };
    if (typeof shared.jumpToEntry === "function") Promise.resolve(shared.jumpToEntry(id)).then(finish);
    else finish();
  }
  function setFilter(name, fromPanel = false) {
    barOpen = false; closePending();
    const pendId = fromPanel && name ? pendingEntryId(name) : "";
    if (!pendId && name && name === filter) name = "";
    if (name && !pendId && !inWindow(name)) { renderBar(); openTopic(name); return; }
    shared.readPlacement = (shared.readPlacement || 0) + 1;
    const prev = filter; filter = name;
    renderBar({ reveal: !!filter && filter !== prev, prevFilter: prev, skipFocus: !!pendId });
    if (filter !== prev && typeof shared.renderSuper === "function") shared.renderSuper({ force: true, scrollBottom: !pendId });
    applyFilter();
    if (pendId) { focusDecision(pendId, prev); return; }
    const scroller = $("#super-thread").parentElement;
    shared.markProgrammaticScroll?.(); scroller.scrollTop = scroller.scrollHeight;
  }
  const readerOverlayMQ = typeof matchMedia === "function" ? matchMedia("(max-width: 1000px)") : null;
  const runCoversBar = () => !!($("#app")?.classList.contains("has-run") && readerOverlayMQ?.matches);
  readerOverlayMQ?.addEventListener?.("change", () => { if (runCoversBar()) closeBar(false); });
  function closeBar(restoreFocus = false) {
    if (!barOpen) return;
    barOpen = false;
    renderBar();
    if (restoreFocus && !runCoversBar()) bar?.querySelector("[data-ptx-bar-toggle]")?.focus();
  }
  document.addEventListener("click", (ev) => {
    if (!enabled || !ev.target.closest?.("#ptx-bar")) return;
    const f = ev.target.closest("[data-ptx-filter]");
    if (f) { setFilter(f.dataset.ptxFilter, !!f.closest(".ptx-bar-panel")); return; }
    if (ev.target.closest("[data-ptx-eye]")) {
      washes = !washes; shared.store.set("topicWashes", washes);
      document.body.classList.toggle("ptx-nowash", !washes); renderBar(); placeWashes(); return;
    }
    if (ev.target.closest("[data-ptx-bar-toggle]")) { if (runCoversBar()) return; barOpen = !barOpen; if (barOpen) closePending(); renderBar(); }
  });
  document.addEventListener("keydown", (ev) => {
    if (!enabled || !barOpen || bar?.hidden || shared.view !== "collie" || ev.defaultPrevented || ev.key !== "Escape") return;
    if ((0, shared.composing)(ev) || $("#app")?.classList.contains("has-file") || runCoversBar() || document.querySelector?.("dialog[open]")) return;
    const taskPopoverOpen = shared.taskPanel && !shared.taskPanel.hidden && !shared.taskDock?.pinned;
    if (shared.pendingOpen || taskPopoverOpen || shared.hdrStatus?.openId) return;
    ev.preventDefault(); ev.stopImmediatePropagation(); closeBar(true);
  });

  // ───────── reading a topic, or a goal file, beside the chat (borrows run pane)
  const pane = $("#run-view"), runBox = $("#run-thread"), runBody = $("#run-body");
  let readerIdx = -1, readerShut = -1, readerTimer = 0, readerBackFocus = null;
  const lender = shared.lendRunPane({ isOpen: () => !!reading, dismiss: dismissReader, close: (h) => closeReader(h), sync: syncReader });
  const sameReader = (a, b) => !!a && !!b && a.kind === b.kind && a.name === b.name && (a.line || 0) === (b.line || 0);
  function openReader(r, fromHistory = false) {
    if (!enabled) return;
    if (!reading) {
      const ae = document.activeElement;
      readerBackFocus = ae && ae !== document.body && !pane.contains?.(ae) ? ae : null;
    }
    const yieldFile = !(0, shared.roomFor)("run");
    if (yieldFile) (0, shared.closeFilePane)();
    const taskPopover = !$("#task-panel").hidden && !shared.taskDock.pinned;
    const panelStep = taskPopover && !fromHistory && !!history.state?.taskPanel?.layer;
    if (taskPopover) shared.toggleTaskPanel(false);
    closePending();
    if (barOpen) { barOpen = false; renderBar(); }
    if (!fromHistory) {
      const st = history.state || {}, fileGone = yieldFile ? { file: undefined } : {};
      if ((shared.runOpen && st.run) || (reading && st.reader)) {
        history.replaceState({ ...st, ...fileGone, run: undefined, runStart: undefined, reader: r, readerStart: st.readerStart ?? st.runStart ?? shared.navCur }, "");
      } else if (panelStep) {
        history.replaceState({ ...st, ...fileGone, reader: r, readerStart: shared.navCur }, "");
      } else (0, shared.layerStep)({ reader: r, readerStart: shared.navCur + 1 });
      readerShut = -1;
    }
    readerIdx = history.state?.readerStart ?? shared.navCur;
    lender.yieldRun(); clearTimeout(readerTimer); reading = r;
    $("#run-composer").hidden = true;
    (0, shared.setBesideW)("run", shared.store.get("runW", 0) || READER_W);
    pane.hidden = false; pane.classList.toggle("is-topic", r.kind === "topic");
    $("#app").classList.add("has-run"); runBody.scrollTop = 0;
    const closeBtn = [...(pane.querySelectorAll?.("[data-run-close]") || [])].find((b) => b.offsetParent !== null) || pane.querySelector?.("[data-run-close]");
    closeBtn?.focus?.({ preventScroll: true });
    if (r.kind === "topic") drawTopic(r.name); else drawFile(r.name, r.line);
  }
  // Closed by hand: take back its step in history.
  function dismissReader() {
    if (!reading) return;
    const st = history.state || {};
    if (st.reader && shared.navCur === readerIdx) { history.back(); return; }
    closeReader();
    readerShut = readerIdx;
    if (st.reader) history.replaceState({ ...st, reader: undefined, readerStart: undefined }, "");
  }
  // After going back or forward: the reader that step has open, if any.
  // True when the step is the reader's.
  function syncReader(st) {
    const r = st?.reader;
    if (!r || !enabled) { closeReader(); return false; }
    if ((st.readerStart ?? shared.navCur) === readerShut) { // closed by hand earlier
      history.replaceState({ ...st, reader: undefined, readerStart: undefined, closedPane: true }, "");
      closeReader();
      return false;
    }
    if (!sameReader(r, reading)) openReader(r, true);
    readerIdx = st.readerStart ?? readerIdx;
    return true;
  }
  // handover: a run of replies takes the pane at once; leave it showing.
  function closeReader(handover = false) {
    if (!reading) return;
    reading = null; readerEntries = [];
    pane.classList.remove("is-topic");
    $("#run-composer").hidden = false;
    if (handover) return;
    $("#app").classList.remove("has-run");
    const back = readerBackFocus; readerBackFocus = null;
    if (back?.isConnected && back.offsetParent !== null) back.focus?.({ preventScroll: true });
    else if (back && bar && !bar.hidden) bar.querySelector?.("[data-ptx-bar-toggle]")?.focus?.({ preventScroll: true });
    clearTimeout(readerTimer);
    readerTimer = setTimeout(() => { if (reading || shared.runOpen) return; pane.hidden = true; runBox.innerHTML = ""; }, PANE_CLOSE_MS);
  }
  const readingTopic = (name) => reading?.kind === "topic" && reading.name === name;
  async function drawTopic(name) {
    const t = topics.get(name) || { name, color: T.colorOf(name), state: "done", count: 0 };
    const meta = (n) => T.topicMetaHTML(t, n, okr, esc);
    $("#run-title").innerHTML = `${T.dot(t)}<span>${esc(t.name)}</span>`;
    runBox.innerHTML = meta(t.count) + `<div class="tp-empty" role="status">${esc(globalThis.CollieI18n?.t("common.loading") ?? "加载中…")}</div>`;
    let entries;
    try { ({ entries } = await shared.api("/api/super/topic?name=" + encodeURIComponent(name))); }
    catch (err) {
      if (readingTopic(name)) runBox.innerHTML = meta(t.count) + `<div class="tp-empty" role="status">${esc(globalThis.CollieI18n?.t("task.readErr", { err: err.message || String(err) }) ?? `读取失败：${err.message || String(err)}`)}</div>`;
      return;
    }
    if (!readingTopic(name)) return;
    readerEntries = entries;
    window.collieRichText.replaceThread(runBox, meta(entries.length) + T.topicEntriesHTML(entries, { esc, hhmm: shared.hhmm, quoteLine: shared.quoteLine, talkHTML: shared.talkHTML }));
  }
  function drawFile(name, line) {
    $("#run-title").innerHTML = `<span class="mono">${esc(name)}</span>`;
    runBox.innerHTML = T.sourceHTML(name, name === "okr.md" ? okr.text : okr.doneText, line, esc);
    runBox.querySelector(".pt-src-l.on")?.scrollIntoView({ block: "center" });
  }
  const openTopic = (name) => topics.has(name) && openReader({ kind: "topic", name });
  const openGoalFile = (name, line) => openReader({ kind: "file", name, line });
  document.addEventListener("click", (ev) => {
    if (!enabled) return;
    const t = ev.target;
    if (barOpen && !t.closest?.("#ptx-bar")) closeBar();
    const open = t.closest?.("[data-pt-open]");
    if (open) { ev.preventDefault(); ev.stopPropagation(); openTopic(open.dataset.ptOpen); return; }
    const line = t.closest?.("[data-pt-okr]");
    if (line) { ev.preventDefault(); ev.stopPropagation(); openGoalFile("okr.md", Number(line.dataset.ptOkr)); return; }
    if (t.closest?.("[data-pt-okr-done]")) { ev.preventDefault(); ev.stopPropagation(); openGoalFile("okr-done.md", 0); return; }
    const go = reading?.kind === "topic" && t.closest?.("#run-thread a.re[data-goto]");
    const hit = go && runBox.querySelector?.(`.msg[data-id="${CSS.escape(go.dataset.goto)}"]`);
    if (hit) { ev.preventDefault(); ev.stopPropagation(); runBody.scrollTop = (0, shared.centerTop)(runBody, hit); (0, shared.replayClass)(hit, "flash"); }
  }, true);
});
