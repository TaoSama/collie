collieApp.register(function* (shared) {
  "use strict";
  yield {
    get collieAnchorGuard() { return guard; },
  };

  // After a jump into history, late images, diagrams or the soft keyboard can
  // change content height within the first moments. The guard re-pins the jump
  // anchor for a short window, and lets go the instant the user takes over.
  //
  // Ownership is tracked by scroll generation (jumpSeq/readPlacement), not a
  // programmatic-scroll timestamp: a resize inside the first 90ms must still be
  // compensated, and any new navigation (send, another jump, manual scroll)
  // bumps a generation and releases the old anchor immediately.
  const GUARD_MS = 2000;
  let armed = null; // { seq, until, anchor, jumpSeq, readPlacement }
  let guardTimer = 0;
  let observer = null;
  let viewportHandler = null;
  let seq = 0;

  const scroller = () => shared.viewScroller?.("collie") || null;
  const box = () => shared.$?.("#super-thread") || null;

  function disarm() {
    if (!armed) return;
    armed = null;
    if (guardTimer) { clearTimeout(guardTimer); guardTimer = 0; }
    observer?.disconnect();
    observer = null;
    if (viewportHandler && globalThis.visualViewport) {
      visualViewport.removeEventListener("resize", viewportHandler);
    }
    viewportHandler = null;
  }

  function stabilize(my) {
    if (!armed || armed.seq !== my) return;
    if (shared.view !== "collie" || performance.now() > armed.until) { disarm(); return; }
    // A new scroll generation means the user navigated away from this jump.
    if (shared.jumpSeq !== armed.jumpSeq || shared.readPlacement !== armed.readPlacement) {
      disarm();
      return;
    }
    // Never fight an in-flight programmatic jump animation or text selection.
    if (shared.entryScrolling || shared.superJumping) return;
    if (shared.chatSelectionActive?.()) return;
    const sc = scroller();
    if (!sc || !sc.clientHeight) return;
    if (!shared.collieAnchorElement(armed.anchor)) return;
    const before = sc.scrollTop;
    (0, shared.applyCollieAnchor)(sc, armed.anchor);
    if (sc.scrollTop !== before) shared.updateSuperJump?.();
  }

  const guard = {
    arm(anchor) {
      const sc = scroller(), b = box();
      if (!sc || !b || !anchor?.anchorId || shared.view !== "collie") return;
      disarm();
      const my = ++seq;
      armed = {
        seq: my,
        until: performance.now() + GUARD_MS,
        anchor: { ...anchor },
        jumpSeq: shared.jumpSeq,
        readPlacement: shared.readPlacement,
      };
      guardTimer = setTimeout(disarm, GUARD_MS);
      if (typeof ResizeObserver === "function") {
        observer = new ResizeObserver(() => stabilize(my));
        observer.observe(b);
        observer.observe(sc);
      }
      if (globalThis.visualViewport) {
        viewportHandler = () => stabilize(my);
        visualViewport.addEventListener("resize", viewportHandler);
      }
    },
    disarm,
    get active() { return !!armed; },
  };

  // Any direct manipulation of the conversation scroll area ends the guard.
  for (const type of ["wheel", "touchmove", "pointerdown", "keydown"]) {
    document.addEventListener(type, (ev) => {
      if (!armed) return;
      const sc = scroller();
      if (sc && (ev.target === sc || sc.contains?.(ev.target))) disarm();
    }, { capture: true, passive: true });
  }
  addEventListener("hashchange", disarm);
});
