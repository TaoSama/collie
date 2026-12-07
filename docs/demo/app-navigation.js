collieApp.register(function* (shared) {
  "use strict";
  yield {
    get normHash() { return normHash; },
    get navCur() { return navCur; }, set navCur(value) { navCur = value; },
    get navHash() { return navHash; }, set navHash(value) { navHash = value; },
    get navTrail() { return navTrail; },
    get fileHistory() { return fileHistory; },
    get booted() { return booted; }, set booted(value) { booted = value; },
    get scrollByRoute() { return scrollByRoute; },
    get programmaticScrollUntil() { return programmaticScrollUntil; }, set programmaticScrollUntil(value) { programmaticScrollUntil = value; },
    get collieRestoreRAF() { return collieRestoreRAF; }, set collieRestoreRAF(value) { collieRestoreRAF = value; },
    get activeCollieRestore() { return activeCollieRestore; }, set activeCollieRestore(value) { activeCollieRestore = value; },
    get markProgrammaticScroll() { return markProgrammaticScroll; },
    get viewScroller() { return viewScroller; },
    get captureCollieAnchor() { return captureCollieAnchor; },
    get collieAnchorElement() { return collieAnchorElement; },
    get collieAnchorTop() { return collieAnchorTop; },
    get applyCollieAnchor() { return applyCollieAnchor; },
    get captureViewScroll() { return captureViewScroll; },
    get restoreSimpleScroll() { return restoreSimpleScroll; },
    get discardForwardFiles() { return discardForwardFiles; },
    get replaceHash() { return replaceHash; },
    get prevHistoryHash() { return prevHistoryHash; },
    get goWbHome() { return goWbHome; },
    get layerStep() { return layerStep; },
    get goBack() { return goBack; },
    get collieEntryLink() { return collieEntryLink; },
    get openTaskDelivery() { return openTaskDelivery; },
    get clearDeliveryLink() { return clearDeliveryLink; },
    get route() { return route; },
  };

  // ───────────────────────────── routing & scroll restoration
  // Track in-app history depth on history.state so the header back button pops
  // back to the exact caller view when available, and falls back inside Collie
  // on deep links or fresh standalone PWA launches without exiting the app.
  const normHash = (h) => (!h || h === "#" ? "#/" : h === "#/wb/" ? "#/wb" : h);
  let navCur = typeof history.state?.collieIdx === "number" ? history.state.collieIdx : 0;
  let navHash = normHash(location.hash);
  const navTrail = new Map([[navCur, navHash]]);
  const fileHistory = new Map();
  let booted = false;
  // Saved reading position per history entry (collieIdx) and per logical route.
  const scrollByIdx = new Map();
  const scrollByRoute = new Map();
  let programmaticScrollUntil = 0;
  let collieRestoreRAF = 0;
  let activeCollieRestore = null;
  let scrollTrackRAF = 0;

  const markProgrammaticScroll = (ms = 90) => {
    programmaticScrollUntil = Math.max(programmaticScrollUntil, performance.now() + ms);
  };
  function routeKeyFor(v, id, paneView) {
    if (v === "collie") return "collie";
    if (v === "auto") return "auto:" + shared.autoTab;
    if (v === "devices") return "devices:" + shared.devTab;
    if (v === "prefs") return "prefs";
    if (v === "wb") return "wb:" + (id || "");
    if (v === "file") return "file:" + (id || "");
    if (v === "ext") return "ext:" + (id || "");
    if (v === "pane") return "pane:" + (id || "") + ":" + (paneView || (0, shared.$)("#viewer")?.dataset.mode || (0, shared.curMode)());
    return "";
  }
  function viewScroller(v = shared.view) {
    if (v === "collie") return (0, shared.$)("#super-thread")?.parentElement || null;
    if (v === "auto") return (0, shared.$)("#auto-body");
    if (v === "devices") return (0, shared.$)("#devices-body");
    if (v === "prefs") return (0, shared.$)("#prefs-body");
    if (v === "wb") return (0, shared.workbenchInbox)() ? (0, shared.$)("#auto-body") : (0, shared.$)("#wb-main");
    if (v === "file") return (0, shared.$)("#rv-scroller");
    if (v === "ext") return (0, shared.$)("#x-thread")?.parentElement || null;
    if (v === "pane") {
      const m = (0, shared.$)("#viewer")?.dataset.mode || (0, shared.curMode)();
      if (m === "screen") return (0, shared.$)("#screen");
      if (m === "log") return (0, shared.$)("#log");
      return (0, shared.scroller)((0, shared.$)("#thread"));
    }
    return null;
  }
  function captureCollieAnchor(sc, keepUnread = false) {
    const box = (0, shared.$)("#super-thread");
    if (!box || !sc || sc.clientHeight <= 0) return null;
    const msgs = box.querySelectorAll(".msg[data-id]");
    if (!msgs.length) return null;
    const sr = sc.getBoundingClientRect();
    if (keepUnread) {
      const divider = box.querySelector(".super-unread-separator");
      const y = divider?.getBoundingClientRect().top - sr.top;
      const next = y >= -4 && y <= 24 && divider.nextElementSibling?.querySelector(".msg[data-id]");
      if (next) return { anchorId: next.dataset.id, anchorOffset: next.getBoundingClientRect().top - sr.top };
    }
    const edge = sr.top + 4;
    let lo = 0, hi = msgs.length - 1, pick = msgs[msgs.length - 1];
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const mr = msgs[mid].getBoundingClientRect();
      if (mr.bottom > edge) {
        pick = msgs[mid];
        hi = mid - 1;
      } else {
        lo = mid + 1;
      }
    }
    const anchorId = pick?.dataset.id || "";
    if (!anchorId) return null;
    return { anchorId, anchorOffset: pick.getBoundingClientRect().top - sr.top };
  }
  function collieAnchorElement(snap) {
    return snap.anchorId && (0, shared.$)("#super-thread")?.querySelector(`.msg[data-id="${CSS.escape(snap.anchorId)}"]`);
  }
  function collieAnchorTop(sc, snap, el = collieAnchorElement(snap)) {
    return el ? sc.scrollTop + el.getBoundingClientRect().top - sc.getBoundingClientRect().top - snap.anchorOffset : snap.scrollTop;
  }
  function applyCollieAnchor(sc, snap) {
    if (!sc || !snap) return false;
    const el = collieAnchorElement(snap);
    markProgrammaticScroll();
    sc.scrollTop = collieAnchorTop(sc, snap, el);
    return !!el;
  }
  function captureViewScroll(v = shared.view, id = (v === "ext" ? shared.extCur : shared.current), idx = navCur) {
    if (!v) return null;
    const sc = viewScroller(v);
    if (!sc || sc.clientHeight <= 0) return null;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    const history = v === "collie" && shared.readingHistory;
    const atBottom = !history && dist <= shared.AT_BOTTOM_PX;
    const routeKey = routeKeyFor(v, id);
    const snap = { routeKey, atBottom, scrollTop: sc.scrollTop, anchorId: "", anchorOffset: 0 };
    if (routeKey === "devices:machines" && shared.machineDetail) {
      snap.atBottom = false;
      snap.scrollTop = shared.machineDetail.scrollTop;
    }
    if (v === "collie" && !atBottom) {
      snap.history = history;
      snap.readId = shared.superRead.read?.id;
      snap.firstUnread = shared.superRead.read?.first_unread;
      const anc = captureCollieAnchor(sc);
      if (anc) {
        snap.anchorId = anc.anchorId;
        snap.anchorOffset = anc.anchorOffset;
      }
    }
    if (typeof idx === "number") scrollByIdx.set(idx, snap);
    if (routeKey) scrollByRoute.set(routeKey, snap);
    return snap;
  }
  function restoreSimpleScroll(el, snap) {
    if (!el || !snap) return;
    const apply = () => {
      if (el.clientHeight <= 0) return;
      markProgrammaticScroll();
      el.scrollTop = snap.atBottom ? el.scrollHeight : snap.scrollTop;
    };
    apply();
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(apply);
  }
  document.addEventListener("scroll", (ev) => {
    if (!booted || !shared.view || performance.now() < programmaticScrollUntil) return;
    const sc = viewScroller(shared.view);
    if (!sc || ev.target !== sc || sc.clientHeight <= 0) return;
    if (scrollTrackRAF) return;
    scrollTrackRAF = requestAnimationFrame(() => {
      scrollTrackRAF = 0;
      if (!shared.view || performance.now() < programmaticScrollUntil) return;
      captureViewScroll(shared.view, shared.view === "ext" ? shared.extCur : shared.current, navCur);
    });
  }, { capture: true, passive: true });

  function discardForwardFiles() {
    for (const idx of fileHistory.keys()) if (idx > navCur) fileHistory.delete(idx);
  }
  function syncHistoryIndex() {
    if (typeof history.state?.collieIdx === "number") {
      navCur = history.state.collieIdx;
    } else {
      const prev = booted ? navHash : "";
      discardForwardFiles();
      navCur = booted ? navCur + 1 : 0;
      for (const k of navTrail.keys()) if (k > navCur) navTrail.delete(k);
      history.replaceState({ ...(history.state || {}), collieIdx: navCur, ...(prev ? { colliePrev: prev } : {}) }, "");
    }
  }
  function replaceHash(hash) {
    history.replaceState({ ...(history.state || {}), collieIdx: navCur }, "", hash);
    navHash = normHash(hash);
    navTrail.set(navCur, navHash);
  }
  function prevHistoryHash() {
    if (navCur <= 0) return "";
    if (navTrail.has(navCur - 1)) return navTrail.get(navCur - 1);
    return history.state?.colliePrev ? normHash(history.state.colliePrev) : "";
  }
  function goWbHome(forceReplace = false, fromModule = false) {
    const prev = prevHistoryHash();
    const list = "#/wb/_/modules";
    const home = "#/wb";
    const previousParent = [home, list, "#/wb/_/overview", "#/wb/_/settings"].includes(prev);
    const parent = fromModule ? (previousParent ? prev : list) : home;
    if (normHash(location.hash) === parent) return;
    if (!forceReplace && navCur > 0 && prev === parent) {
      history.back();
      return;
    }
    replaceHash(parent);
    route();
  }
  function fallbackHash() {
    if (shared.view === "wb" && shared.current) return "#/wb";
    if (!(0, shared.narrow)()) return "#/collie";
    if (shared.view === "pane") {
      const v = (0, shared.find)(shared.current);
      if (v && (0, shared.isCollieOwned)(v)) return "#/collie";
    } else if (shared.view === "ext" && shared.extCur?.startsWith("h:")) {
      const h = shared.hist.find((x) => x.id === shared.extCur.slice(2));
      if (h && ((0, shared.isRouterHistory)(h) || shared.sup.workers.some((w) => w.name === h.name || (h.session && w.session === h.session)))) return "#/collie";
    }
    return "#/";
  }
  // A panel opened over the page (a run, a file) adds a step to history
  // with the same address, so back (a phone's swipe, the browser's button)
  // closes it and stays on the page. The step carries the panels open in
  // it, and only those still open: one closed some other way stays closed.
  function layerStep(add) {
    const app = (0, shared.$)("#app").classList, st = { ...(history.state || {}) };
    if (!app.contains("has-file")) delete st.file;
    if (!app.contains("has-run")) { delete st.run; delete st.runStart; delete st.reader; delete st.readerStart; }
    if (!st.taskPanel?.layer) delete st.taskPanel; // A task jump belongs to its original chat entry.
    delete st.closedPane;
    delete st.inboxMenu;
    if (st.overlays) st.overlays = (0, shared.overlayHistory)();
    if (!shared.hdrStatus.openId) delete st.hs;
    if (!((0, shared.inboxOpen)() && shared.inboxCur)) delete st.inboxConv;
    if (!st.inboxConv || !shared.inboxLark.opts().topicRoot) delete st.inboxTopic;
    if (!deliveryLayer) delete st.delivery;
    const prev = navHash;
    discardForwardFiles();
    for (const k of navTrail.keys()) if (k > navCur) navTrail.delete(k);
    history.pushState({ ...st, ...add, collieIdx: ++navCur, colliePrev: prev }, "", location.hash);
    navTrail.set(navCur, navHash);
    (0, shared.syncFileSwipeState)();
  }
  function goBack(replaceAtRoot = false) {
    if (navCur > 0) {
      history.back();
      return;
    }
    const dest = fallbackHash();
    if (location.hash === dest || (!location.hash && dest === "#/")) return;
    if (replaceAtRoot) { replaceHash(dest); route(); }
    else location.hash = dest;
  }
  document.addEventListener("click", (e) => {
    if (e.target.closest(".back")) { e.preventDefault(); goBack(); return; }
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = e.target.closest('a[href^="#/"]');
    if (a && a.getAttribute("href") === location.hash) e.preventDefault();
  });

  const collieEntryLink = /^#\/collie\?entry=(e\d+)$/;
  const { deliveryLink, deliveryPath } = collieTaskDelivery;
  let deliveryVisit = null;
  let deliveryLayer = null;
  function openTaskDelivery(path, title, panelState) {
    clearDeliveryLink();
    if (!(0, shared.narrow)()) {
      void shared.taskDelivery.open(path, title, panelState);
      return;
    }
    const layer = { path, title, panelState, start: navCur + 1 };
    layerStep({ delivery: layer });
    syncDeliveryLayer(layer);
  }
  function syncDeliveryLayer(layer) {
    if (layer && !shared.taskAuthenticated) layer = null;
    if (layer?.start === deliveryLayer?.start) return;
    if (deliveryLayer) shared.taskDelivery.reset();
    deliveryLayer = layer;
    if (!layer) return;
    const { path, title, panelState, start } = layer;
    void shared.taskDelivery.open(path, title, panelState, () => {
      if (navCur === start && history.state?.delivery?.start === start) history.back();
    });
  }
  function clearDeliveryLink(keepHash = false) {
    const visit = deliveryVisit;
    deliveryVisit = null;
    if (!keepHash && visit?.hash === location.hash) replaceHash("#/collie");
  }
  async function syncDeliveryLink(hash) {
    if (deliveryVisit?.hash === hash) return;
    if (deliveryVisit) shared.taskDelivery.reset();
    deliveryVisit = null;
    if (!deliveryLink.test(hash) || !shared.taskAuthenticated) return;
    const visit = deliveryVisit = { hash };
    const current = () => deliveryVisit === visit && location.hash === hash && shared.taskAuthenticated;
    const finish = (error) => {
      if (!current()) return;
      if (error) {
        (0, shared.toggleTaskPanel)(true);
        (0, shared.toast)(error, "attn");
      }
      const prev = prevHistoryHash();
      if (prev === "#/collie" || (!error && prev && (0, shared.narrow)())) history.back();
      else clearDeliveryLink();
    };
    const path = deliveryPath(hash);
    const missing = "找不到这项交付。任务可能已归档、已删除或不可见。";
    let title;
    try {
      title = await (path && (0, shared.findDeliveryTitle)(path));
    } catch {
      finish("暂时无法读取任务列表，请稍后重试。");
      return;
    }
    if (!current()) return;
    if (!path) finish("交付链接中的任务路径无效。");
    else if (!title) finish(missing);
    else void shared.taskDelivery.open(path, title, undefined, (err) => {
      finish(err ? [403, 404].includes(err.status) ? missing : "暂时无法读取交付，请稍后重试。" : "");
    });
  }
  function route() {
    if ((0, shared.$)("#app").hidden) return;
    const prevView = shared.view, prevId = shared.view === "ext" ? shared.extCur : shared.current, prevIdx = navCur;
    const wasExistingIdx = typeof history.state?.collieIdx === "number";
    syncHistoryIndex();
    (0, shared.syncFileSwipeState)();
    let h = location.hash;
    navHash = normHash(h);
    navTrail.set(navCur, navHash);
    const inboxMenu = history.state?.inboxMenu;
    if (inboxMenu && shared.inboxLark.consumedForward(inboxMenu) && (0, shared.skipConsumedStep)(prevIdx)) return;
    (0, shared.closeRouteOverlays)(history.state?.overlays);
    if (!history.state?.inboxMenu) shared.inboxLark.syncMenu?.();
    const sharing = collieShare.request(h);
    void shared.sharePicker.sync(h);
    if (sharing) {
      void (0, shared.loadTargetDefault)().then(shared.sharePicker.refresh);
      h = (0, shared.narrow)() ? "#/" : "#/collie";
    }
    let next = null, id = null;
    const entry = collieEntryLink.exec(h);
    const delivery = deliveryLink.test(h);
    syncDeliveryLayer(!delivery && (h === "#/collie" || entry) ? history.state?.delivery : null);
    void syncDeliveryLink(h);
    if (h !== "#/collie" && !entry && !delivery) shared.quietChatReveal = "";
    const autoTabs = new Set(["inbox", "events", "timers", "memory", "hooks", "settings"]);
    const devTabs = new Set(["connect", "machines"]);
    if (h.startsWith("#/d/")) { (0, shared.openDecision)(h.slice(4)); return; }
    if (h.startsWith("#/p/")) { next = "pane"; id = decodeURIComponent(h.slice(4)); }
    else if (h.startsWith("#/x/")) { next = "ext"; id = decodeURIComponent(h.slice(4)); }
    else if (h.startsWith("#/h/")) { next = "ext"; id = "h:" + decodeURIComponent(h.slice(4)); }
    else if (h === "#/file" || h.startsWith("#/file?")) { next = "file"; id = h.slice(6); }
    else if (h === "#/collie" || entry || delivery) { next = "collie"; id = entry?.[1] || null; }
    else if (h === "#/auto") next = "auto";
    else if ((0, shared.inboxLink)(h, { extension: true })) { next = "auto"; id = h; }
    else if (h.startsWith("#/auto/")) { next = "auto"; id = h.slice(7); }
    else if (h === "#/devices") next = "devices";
    else if (h.startsWith("#/devices/")) { next = "devices"; id = h.slice(10); }
    else if (h === "#/prefs") next = "prefs";
    else if ((h === "#/wb" || h.startsWith("#/wb/")) && (0, shared.wbOn)()) { next = "wb"; id = decodeURIComponent(h.slice(5)); }
    else if (!(0, shared.narrow)()) {
      // Desktop has no empty home: reopen where you were on fresh launch, else Collie.
      let dest = "#/collie";
      if (!booted && !h) {
        const last = shared.store.get("last", "#/collie");
        const ok = last.startsWith("#/p/") ? !!(0, shared.find)(decodeURIComponent(last.slice(4))) : (last === shared.legacyInboxPath || /^#\/(collie|auto(\/(?:inbox|events|timers|memory|hooks|settings)|\/hooks\/[\w%./-]+)?|devices(\/(?:connect|machines))?|prefs|wb(\/(?:[a-z0-9-]+|_\/(?:modules|overview|settings|messages|item\/[a-z0-9-]+)))?)$/.test(last)) && ((0, shared.wbOn)() || !last.startsWith("#/wb"));
        if (ok) dest = last;
      }
      replaceHash(dest);
      h = dest;
      if (h.startsWith("#/p/")) { next = "pane"; id = decodeURIComponent(h.slice(4)); }
      else if (h === shared.legacyInboxPath) { next = "auto"; id = "inbox"; }
      else if (h.startsWith("#/auto/")) { next = "auto"; id = h.slice(7); }
      else if (h.startsWith("#/devices/")) { next = "devices"; id = h.slice(10); }
      else if (h.startsWith("#/wb")) { next = "wb"; id = decodeURIComponent(h.slice(5)); }
      else next = h.slice(2);
    }
    const requestedAutoTab = next === "auto"
      ? (id?.startsWith("memory?") ? "memory"
        : h === shared.legacyInboxPath ? "inbox"
        : id && autoTabs.has(id) ? id
        : id?.startsWith("hooks/") ? "hooks"
        : "")
      : "";
    const requestedDevTab = next === "devices" && id && devTabs.has(id) ? id : "";
    if (!sharing && next && next !== "file") shared.store.set("last", entry || delivery ? "#/collie" : h);
    if (next === "pane" || (next === "ext" && h.startsWith("#/x/"))) shared.store.set("share-recent", h);
    if (shared.decidedAt && (shared.decidedAt.view !== next || shared.decidedAt.id !== id)) (0, shared.hideDecided)();
    if (next === shared.view && id === (next === "ext" ? shared.extCur : shared.current)) {
      if (next === "auto" && requestedAutoTab && shared.autoTab !== requestedAutoTab) {
        shared.store.set("autoTab", shared.autoTab = requestedAutoTab);
        (0, shared.openAuto)(null, true);
      }
      if (next === "devices" && requestedDevTab && shared.devTab !== requestedDevTab) {
        shared.store.set("devTab", shared.devTab = requestedDevTab);
        (0, shared.openDevices)(null);
      }
      (0, shared.syncFile)();
      if (next === "collie") (0, shared.syncRun)();
      if ((0, shared.skipClosedPane)(prevIdx)) return;
      if (next === "collie" && (history.state?.taskPanel?.layer || shared.taskPanelLayer)) (0, shared.syncTaskPanel)(history.state?.taskPanel);
      if (next === "devices") (0, shared.syncMachineDetail)(history.state?.machine);
      (0, shared.syncHeaderStatus)();
      if ((0, shared.inboxOpen)()) (0, shared.syncInboxConv)();
      shared.inboxLark.syncMenu?.(history.state?.inboxMenu);
      (0, shared.restoreRouteOverlays)(history.state?.overlays, prevIdx);
      return;
    }
    (0, shared.hideSessionCwdTips)();
    // Snapshot the departing view right before its DOM is hidden.
    if (prevView && performance.now() >= programmaticScrollUntil) {
      captureViewScroll(prevView, prevId, prevIdx);
    }
    if (next !== "file" && prevView === "file") shared.quoteSelection.clear();
    if (!shared.keepFeedbackFile && (0, shared.$)("#app").classList.contains("has-file") && (next === "file" || matchMedia("(max-width: 1000px)").matches)) (0, shared.closeFilePane)();
    if (shared.view === "file" && next !== "file") (0, shared.$)("#rv-body > .fv-html-sandbox")?.remove();
    if (shared.view === "ext" && (next !== "ext" || id !== shared.extCur)) { (0, shared.closeExt)(); shared.extCur = null; }
    if (shared.view === "pane" && (next !== "pane" || id !== shared.current)) (0, shared.closeStream)();
    if (shared.activeInboxLink && id !== shared.current) (0, shared.endInboxLink)();
    if (shared.view === "auto" && next !== "auto") {
      clearInterval(shared.autoTimer); shared.inboxLark.close(); (0, shared.closeBotWizard)();
    }
    if (shared.view === "devices" && next !== "devices") {
      clearInterval(shared.devTimer);
      shared.machineDetail = null;
      shared.machineDisk.detach();
    }
    if ((0, shared.workbenchInbox)() && (next !== "wb" || id !== shared.wbMessagesPage)) (0, shared.closeWorkbenchInbox)();
    if (shared.view === "wb" && next !== "wb") shared.workbench.close();
    if (next !== "collie") {
      shared.taskDelivery.reset();
      shared.readPlacement++;
      shared.readOpenPending = false;
      shared.pendingOpen = false;
      (0, shared.hideSearchPanel)();
      (0, shared.closeRun)();
    }
    shared.view = next; shared.current = next === "ext" ? null : id;
    if (next === "pane" || next === "ext") shared.lastSideRow = id || "";
    if (next !== "auto") shared.memReveal = "";
    else if (id?.startsWith("memory?")) {
      shared.memReveal = new URLSearchParams(id.slice("memory?".length)).get("file") || "";
    }
    if (next === "auto" && requestedAutoTab && shared.autoTab !== requestedAutoTab) shared.store.set("autoTab", shared.autoTab = requestedAutoTab);
    if (next === "auto" && (0, shared.hooksSub)() && shared.autoTab !== "hooks") { shared.autoTab = "hooks"; shared.store.set("autoTab", shared.autoTab); }
    if (next === "devices" && requestedDevTab && shared.devTab !== requestedDevTab) shared.store.set("devTab", shared.devTab = requestedDevTab);
    if (next === "pane" && shared.current) (0, shared.rememberPaneMode)(shared.current);
    const nextKey = routeKeyFor(next, id, next === "pane" ? (0, shared.curMode)() : undefined);
    const byIdx = wasExistingIdx ? scrollByIdx.get(navCur) : null;
    const saved = (byIdx && byIdx.routeKey === nextKey ? byIdx : null)
      || (next === "collie" || next === "auto" || next === "devices" || next === "prefs" || next === "file" ? scrollByRoute.get(nextKey) : null);

    document.body.classList.toggle("reading-file", next === "file");
    document.body.classList.toggle("show-main", !!next);
    document.body.classList.toggle("workbench-active", next === "wb");
    (0, shared.$)("#v-collie").hidden = next !== "collie";
    (0, shared.$)("#v-auto").hidden = next !== "auto";
    (0, shared.$)("#v-devices").hidden = next !== "devices";
    (0, shared.$)("#v-prefs").hidden = next !== "prefs";
    (0, shared.$)("#v-wb").hidden = next !== "wb";
    (0, shared.$)("#v-ext").hidden = next !== "ext";
    (0, shared.$)("#detail").hidden = next !== "pane";
    (0, shared.$)("#v-file").hidden = next !== "file";
    const head = (0, shared.$)(".main > .view:not([hidden]) > .d-head, .reader-view:not([hidden]) .rv-head-inner");
    if (next !== "wb" && head && shared.sidebarToggle.parentElement !== head) head.prepend(shared.sidebarToggle);
    (0, shared.renderSide)();
    if (next === "collie") {
      (0, shared.prefetchTasks)();
      shared.superRead.reopen();
      shared.superJumpBack = null;
      if (id) {
        shared.readOpenPending = false;
        (0, shared.renderSuper)({ force: true });
      } else if (shared.superRead.read) (0, shared.openSuperRead)(saved);
      else {
        shared.readOpenPending = true;
        if (saved && !saved.history) (0, shared.leaveHistory)();
        if (saved && !saved.atBottom) (0, shared.renderSuper)({ force: true, restore: saved });
        else (0, shared.renderSuper)({ force: true, scrollBottom: true });
      }
      (0, shared.syncRun)();
      if (id) (0, shared.jumpToEntry)(id);
      (0, shared.renderTarget)(true);
      if (!(0, shared.narrow)() && ((0, shared.$)("#super-search")?.hidden ?? true)) (0, shared.$)("#super-input").focus({ preventScroll: true });
    }
    if (next === "auto") (0, shared.openAuto)(shared.memReveal ? null : saved, true);
    if (next === "devices") (0, shared.openDevices)(saved);
    if (next === "devices") (0, shared.syncMachineDetail)(history.state?.machine);
    if (next === "prefs") (0, shared.renderPrefs)(saved);
    if (next === "wb") {
      shared.workbench.open(id);
      if ((0, shared.workbenchInbox)()) (0, shared.openWorkbenchInbox)(saved);
    }
    if (next === "file") (0, shared.openWideFile)(id, saved);
    if (next === "ext") (0, shared.openExt)(id, saved);
    if (next === "pane") {
      (0, shared.$)("#gone").hidden = true;
      (0, shared.$)("#log").textContent = "";
      (0, shared.resetChat)();
      (0, shared.resetScreen)();
      (0, shared.renderHead)();
      (0, shared.$)("#composer")._selectDraft();
      (0, shared.openStream)(saved);
      if (!(0, shared.narrow)()) (0, shared.$)("#input").focus({ preventScroll: true });
    }
    (0, shared.syncFile)();
    if (shared.hdrStatus.openId || shared.hdrStatus.pinnedId) (0, shared.closeHeaderStatus)({ fromHistory: true });
    if (next === "collie" || prevView === "collie") (0, shared.syncTaskPanel)(next === "collie" ? history.state?.taskPanel : null);
    shared.inboxLark.syncMenu?.(history.state?.inboxMenu);
    (0, shared.restoreRouteOverlays)(history.state?.overlays, prevIdx);
    (0, shared.fitHeaderStatus)();
    (0, shared.maybeRefreshHeaderStatus)();
  }
  addEventListener("popstate", route);
  addEventListener("hashchange", route);

});
