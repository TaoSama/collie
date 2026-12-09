collieApp.register(function* (shared) {
  "use strict";
  yield {
    get mainChatScroll() { return controller; },
    // Compatibility surface for modules that still reason about jump state.
    get jumpPinned() { return controller.jumpPinned; },
    get jumpPinId() { return controller.jumpPinId; },
    get entryScrolling() { return controller.navigating; },
  };

  // The single owner of scrollTop for #v-collie > .viewer.chatbg.
  //
  // Three mutually exclusive modes replace the old pile of overlapping flags
  // (jumpPinned / entryScrolling / superJumping / activeCollieRestore /
  // collieAnchorGuard / programmaticScrollUntil):
  //
  //   following-bottom    pin to the newest content; late layout re-pins
  //   reading-anchored    one anchor card held at a fixed viewport Y through
  //                       any DOM or viewport change above it
  //   navigating-to-target deterministic jump; background events never cancel
  //
  // Only user input (wheel / touch / scrollbar / keyboard) cancels a jump.
  const TOP_PAD = 20;
  const CENTER_MIN = 24;
  const ANCHOR_EDGE = 4;
  const IDLE_MS = 200;
  const STABLE_MS = 180;
  const NAV_TIMEOUT_MS = 3000;

  let mode = "following-bottom";
  let anchor = null; // { id, viewportY, pinnedByJump }
  let nav = null; // { token, kind, targetId }
  let navSeq = 0;
  let userActive = false;
  let idleTimer = 0;
  let ro = null;
  let roRAF = 0;
  let started = false;
  const frameListeners = new Set();

  const sc = () => shared.$?.("#super-thread")?.parentElement || null;
  const thread = () => shared.$?.("#super-thread") || null;
  const inCollie = () => shared.view === "collie";
  const entryEl = (id) => {
    if (!id) return null;
    const b = thread();
    return b?.querySelector(`:is(.msg, .event)[data-id="${CSS.escape(id)}"]`) || null;
  };
  const atBottom = () => {
    const el = sc();
    return !!el?.clientHeight &&
      el.scrollHeight - el.scrollTop - el.clientHeight <= shared.AT_BOTTOM_PX;
  };

  function writeTop(top) {
    const el = sc();
    if (!el) return;
    const clamped = Math.max(0, Math.min(top, el.scrollHeight - el.clientHeight));
    if (Math.abs(clamped - el.scrollTop) < 0.5) return;
    // Keep the generic view-level scroll capture and the cross-view
    // _loadMore gate aware that this write is programmatic.
    shared.markProgrammaticScroll?.();
    el.scrollTop = clamped;
  }

  // First talk row crossing the top edge; the anchor for quiet reading.
  function firstVisibleRow() {
    const b = thread(), el = sc();
    if (!b || !el || el.clientHeight <= 0) return null;
    const msgs = b.querySelectorAll(".msg[data-id]");
    if (!msgs.length) return null;
    const edge = el.getBoundingClientRect().top + ANCHOR_EDGE;
    let lo = 0, hi = msgs.length - 1, pick = msgs[msgs.length - 1];
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const mr = msgs[mid].getBoundingClientRect();
      if (mr.bottom > edge) { pick = msgs[mid]; hi = mid - 1; }
      else lo = mid + 1;
    }
    return pick.dataset.id ? { id: pick.dataset.id, viewportY: pick.getBoundingClientRect().top } : null;
  }

  function clearIdle() {
    if (idleTimer) { clearTimeout(idleTimer); idleTimer = 0; }
  }

  function followBottom() {
    clearIdle();
    userActive = false;
    mode = "following-bottom";
    anchor = null;
    const el = sc();
    if (el) writeTop(el.scrollHeight);
  }

  function settleFromCurrent() {
    clearIdle();
    const el = sc();
    if (!el || !inCollie() || el.clientHeight <= 0) return;
    const history = shared.readingHistory;
    const unread = shared.superRead?.unread || 0;
    if (!history && !unread && atBottom()) { followBottom(); return; }
    const row = firstVisibleRow();
    if (row) {
      mode = "reading-anchored";
      anchor = { id: row.id, viewportY: row.viewportY, pinnedByJump: false };
    } else {
      mode = "reading-anchored";
    }
  }

  function markUserIntent() {
    if (!inCollie()) return;
    userActive = true;
    if (nav) {
      // Only the user cancels a navigation; SSE frames, read acks and timer
      // ticks never do.
      nav.token.cancelled = true;
      nav = null;
      settleFromCurrent();
      return;
    }
    clearIdle();
  }

  function scheduleIdle() {
    clearIdle();
    idleTimer = setTimeout(() => {
      idleTimer = 0;
      if (!userActive) return;
      userActive = false;
      if (!nav) settleFromCurrent();
    }, IDLE_MS);
  }

  // Re-pin the anchor using viewport-absolute Y: growth below the anchor
  // changes nothing, growth above it is corrected in a single write.
  function reconcile() {
    const el = sc();
    if (!el || !inCollie() || el.clientHeight <= 0) return;
    if (mode === "following-bottom") {
      if (!nav) writeTop(el.scrollHeight);
      return;
    }
    if (mode !== "reading-anchored" || !anchor) return;
    const target = entryEl(anchor.id);
    if (!target) {
      const row = firstVisibleRow();
      if (row) anchor = { id: row.id, viewportY: row.viewportY, pinnedByJump: false };
      return;
    }
    const delta = target.getBoundingClientRect().top - anchor.viewportY;
    if (Math.abs(delta) >= 0.5) writeTop(el.scrollTop + delta);
  }

  function scheduleReconcile() {
    if (roRAF || typeof requestAnimationFrame !== "function") { reconcile(); return; }
    roRAF = requestAnimationFrame(() => { roRAF = 0; reconcile(); });
  }

  // ───────────────────────────── navigation
  function beginNavigation(kind, targetId = "") {
    if (nav) nav.token.cancelled = true;
    const token = { seq: ++navSeq, kind, targetId, cancelled: false };
    nav = { token, kind, targetId };
    mode = "navigating-to-target";
    anchor = null;
    userActive = false;
    clearIdle();
    return token;
  }

  const valid = (token) => !!nav && nav.token === token && !token.cancelled;

  function cancelNavigation(token) {
    if (!nav) return;
    if (token && nav.token !== token) return;
    nav.token.cancelled = true;
    nav = null;
    settleFromCurrent();
  }

  function targetTopFor(el, align) {
    const el2 = sc();
    if (!el2 || !el) return 0;
    const sr = el2.getBoundingClientRect(), mr = el.getBoundingClientRect();
    if (align === "top") {
      return Math.max(0, Math.min(el2.scrollHeight - el2.clientHeight,
        el2.scrollTop + (mr.top - sr.top) - TOP_PAD));
    }
    return Math.max(0, Math.min(el2.scrollHeight - el2.clientHeight,
      el2.scrollTop + (mr.top - sr.top) - Math.max(CENTER_MIN, (el2.clientHeight - mr.height) / 2)));
  }

  // Resolve when the smooth scroll truly settles: scrollend, or two stable
  // frames with no scrollTop change for STABLE_MS. A busy main thread no
  // longer ends the wait early (the old 110ms idle misfire).
  function settleScroll() {
    const el = sc();
    if (!el) return Promise.resolve();
    return new Promise((resolve) => {
      let timer = 0, stableSince = 0, lastTop = el.scrollTop;
      const cleanup = () => {
        clearTimeout(timer);
        el.removeEventListener("scrollend", onEnd);
        el.removeEventListener("scroll", onScroll);
        cancelAnimationFrame(raf);
        resolve();
      };
      const onEnd = () => cleanup();
      const onScroll = () => {
        stableSince = 0;
        clearTimeout(timer);
        timer = setTimeout(cleanup, STABLE_MS);
      };
      let raf = 0;
      const frame = () => {
        raf = requestAnimationFrame(frame);
        if (el.scrollTop === lastTop) {
          if (!stableSince) stableSince = performance.now();
          else if (performance.now() - stableSince >= STABLE_MS) cleanup();
        } else {
          stableSince = 0;
          lastTop = el.scrollTop;
        }
      };
      el.addEventListener("scrollend", onEnd, { once: true });
      el.addEventListener("scroll", onScroll, { passive: true });
      timer = setTimeout(cleanup, NAV_TIMEOUT_MS);
      raf = requestAnimationFrame(frame);
    });
  }

  async function scrollToTarget(token, spec) {
    const el = sc();
    if (!el || !valid(token)) return { cancelled: true };
    const want = typeof spec.top === "number" ? spec.top : targetTopFor(spec.el, spec.align || "center");
    const smooth = spec.behavior !== "auto" &&
      !matchMedia("(prefers-reduced-motion: reduce)").matches;
    // Long jumps teleport most of the distance first, all under navigation
    // protection, so no SSE frame can cut the animation in half.
    if (smooth && Math.abs(want - el.scrollTop) > el.clientHeight * 2.2) {
      writeTop(want - Math.sign(want - el.scrollTop) * el.clientHeight * 0.9);
    }
    shared.markProgrammaticScroll?.(200);
    el.scrollTo({ top: want, behavior: smooth ? "smooth" : "auto" });
    await settleScroll();
    if (!valid(token)) return { cancelled: true };
    // Landing recheck: late images or SSE layout may have shifted the target.
    if (spec.el?.isConnected) {
      const landed = targetTopFor(spec.el, spec.align || "center");
      if (Math.abs(el.scrollTop - landed) > 2) writeTop(landed);
    }
    return { cancelled: false, top: el.scrollTop };
  }

  function land(token, landing) {
    if (!valid(token)) return false;
    nav = null;
    if (landing.mode === "bottom") { followBottom(); return true; }
    const el = entryEl(landing.id);
    const viewportY = typeof landing.viewportY === "number"
      ? landing.viewportY
      : el?.getBoundingClientRect().top;
    if (!el || typeof viewportY !== "number") { followBottom(); return false; }
    mode = "reading-anchored";
    anchor = { id: landing.id, viewportY, pinnedByJump: true };
    reconcile();
    return true;
  }

  // ───────────────────────────── render integration
  // Called once after every keyed DOM patch. followBottom mirrors the
  // reader's intent computed by the renderer; revealTopId is a genuinely new
  // tall tail reply whose start should stay on screen.
  function handleRender({ followBottom: stickBottom = false, revealTopId = "" } = {}) {
    const el = sc();
    if (!el || !inCollie() || el.clientHeight <= 0) return;
    if (mode === "navigating-to-target") return;
    if (stickBottom) {
      const revealEl = revealTopId ? entryEl(revealTopId) : null;
      if (revealEl) {
        const sr = el.getBoundingClientRect(), er = revealEl.getBoundingClientRect();
        const wantTop = Math.max(0, Math.round(el.scrollTop + (er.top - sr.top) - TOP_PAD));
        const maxTop = el.scrollHeight - el.clientHeight;
        const overflows = er.height > el.clientHeight - TOP_PAD - 16 || maxTop - wantTop > 24;
        if (overflows && maxTop > wantTop + 16) {
          mode = "reading-anchored";
          writeTop(wantTop);
          anchor = { id: revealTopId, viewportY: revealEl.getBoundingClientRect().top, pinnedByJump: false };
          return;
        }
      }
      followBottom();
      return;
    }
    if (mode === "reading-anchored") reconcile();
  }

  // opt-compose: reveal a card the user is replying to, without fighting the
  // active mode.
  function requestReveal(id, pad = 10) {
    const el = sc(), b = thread();
    if (!el || !b || el.clientHeight <= 0 || nav) return;
    const msg = b.querySelector(`.msg[data-id="${CSS.escape(id)}"]`);
    if (!msg) return;
    const stem = msg.querySelector(".chat-quote-body") || msg;
    const vRect = el.getBoundingClientRect();
    const rRect = msg.getBoundingClientRect();
    const mRect = stem.getBoundingClientRect();
    let delta = 0;
    if (rRect.height > vRect.height - pad * 2 || mRect.top < vRect.top + pad) {
      delta = mRect.top - (vRect.top + pad);
    } else if (rRect.bottom > vRect.bottom - pad) {
      delta = Math.min(rRect.bottom - (vRect.bottom - pad),
        Math.max(0, mRect.top - (vRect.top + pad)));
    }
    if (Math.abs(delta) > 0.5) {
      writeTop(el.scrollTop + delta);
      if (anchor && entryEl(anchor.id)) anchor.viewportY = entryEl(anchor.id).getBoundingClientRect().top;
    }
  }

  function adjustBy(delta) {
    const el = sc();
    if (!el || !delta || nav) return;
    writeTop(el.scrollTop + delta);
    if (anchor && entryEl(anchor.id)) anchor.viewportY = entryEl(anchor.id).getBoundingClientRect().top;
  }

  function captureSnapshot() {
    const el = sc();
    if (!el || el.clientHeight <= 0) return null;
    if (mode === "following-bottom" || atBottom()) return { atBottom: true, anchorId: "", anchorOffset: 0 };
    if (mode === "reading-anchored" && anchor) {
      const top = entryEl(anchor.id)?.getBoundingClientRect().top;
      if (typeof top === "number") {
        return {
          atBottom: false,
          anchorId: anchor.id,
          anchorOffset: top - el.getBoundingClientRect().top,
        };
      }
    }
    return { atBottom: false, anchorId: "", anchorOffset: 0, scrollTop: el.scrollTop };
  }

  function restoreSnapshot(snap) {
    const el = sc();
    if (!el || !snap) return;
    if (snap.atBottom) { followBottom(); return; }
    if (snap.anchorId && entryEl(snap.anchorId)) {
      mode = "reading-anchored";
      anchor = {
        id: snap.anchorId,
        viewportY: el.getBoundingClientRect().top + snap.anchorOffset,
        pinnedByJump: false,
      };
      reconcile();
      return;
    }
    writeTop(snap.scrollTop || 0);
    settleFromCurrent();
  }

  function addFrameListener(fn) { frameListeners.add(fn); return () => frameListeners.delete(fn); }

  function start() {
    if (started) return;
    started = true;
    const el = sc(), b = thread();
    if (!el || !b) return;
    el.addEventListener("wheel", markUserIntent, { passive: true });
    el.addEventListener("touchstart", markUserIntent, { passive: true });
    el.addEventListener("touchmove", markUserIntent, { passive: true });
    el.addEventListener("pointerdown", (ev) => {
      // Scrollbar drags and touches on the scroller itself.
      if (ev.target === el || ev.pointerType === "mouse") markUserIntent();
    }, { passive: true });
    el.addEventListener("keydown", (ev) => {
      if (ev.target === el && ["ArrowDown", "ArrowUp", "PageDown", "PageUp", "Home", "End", " "].includes(ev.key)) {
        markUserIntent();
      }
    });
    el.addEventListener("scroll", () => {
      if (userActive && !nav) scheduleIdle();
      for (const fn of frameListeners) {
        try { fn(); } catch (err) { console.warn("main chat scroll listener:", err); }
      }
    }, { passive: true });
    if (typeof ResizeObserver === "function") {
      ro = new ResizeObserver(scheduleReconcile);
      ro.observe(b);
      ro.observe(el);
    }
    window.visualViewport?.addEventListener("resize", scheduleReconcile);
    window.visualViewport?.addEventListener("scroll", scheduleReconcile);
    addEventListener("resize", scheduleReconcile);
  }

  const controller = {
    start,
    get mode() { return mode; },
    get navigating() { return mode === "navigating-to-target"; },
    get navTargetId() { return nav?.targetId || ""; },
    get jumpPinned() {
      return mode === "navigating-to-target" ||
        (mode === "reading-anchored" && !!anchor?.pinnedByJump);
    },
    get jumpPinId() {
      if (mode === "navigating-to-target") return nav?.targetId || "";
      if (mode === "reading-anchored" && anchor?.pinnedByJump) return anchor.id;
      return "";
    },
    get userInteracting() { return userActive; },
    atBottom,
    beginNavigation,
    cancelNavigation,
    valid,
    scrollToTarget,
    land,
    handleRender,
    followBottom,
    settle: settleFromCurrent,
    requestReveal,
    adjustBy,
    captureSnapshot,
    restoreSnapshot,
    addFrameListener,
    targetTopFor,
  };
});
