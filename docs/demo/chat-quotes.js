(() => {
  "use strict";

  const THREADS = "#super-thread, #run-thread, #thread, #x-thread";
  const IGNORE = "button, input, textarea, select, summary, [contenteditable], .re, .msg-acts, .md-code-bar, .reply-opts, .reply-files, .run-more, .ask-card, .pin-ind, .thumbs, .att, .rich-card";
  const MAX_TEXT = 12000;
  const element = (node) => node?.nodeType === 1 ? node : node?.parentElement;

  function selectionIn(selection) {
    if (!selection || selection.rangeCount !== 1 || selection.isCollapsed) return null;
    const range = selection.getRangeAt(0);
    const start = element(range.startContainer), end = element(range.endContainer);
    const message = start?.closest(".msg");
    if (!message?.closest(THREADS) || end?.closest(".msg") !== message) return null;
    if (start.closest(IGNORE) || end.closest(IGNORE) || range.cloneContents().querySelector(IGNORE)) return null;
    const raw = selection.toString().trim();
    if (!raw) return null;
    // Bound the persisted payload, without cutting a UTF-16 surrogate pair.
    const text = raw.length > MAX_TEXT ? raw.slice(0, MAX_TEXT).replace(/[\uD800-\uDBFF]$/, "") + "\n[选区过长，已截断]" : raw;
    return { message, text, range: range.cloneRange() };
  }

  // A caret API can snap to nearby text. Verify the hit against an actual glyph
  // so padding, avatars, and gaps retain the existing whole-message long press.
  function textAtPoint(target, x, y) {
    const caret = document.caretPositionFromPoint?.(x, y);
    const legacy = !caret && document.caretRangeFromPoint?.(x, y);
    const node = caret?.offsetNode || legacy?.startContainer;
    const offset = caret?.offset ?? legacy?.startOffset;
    if (node?.nodeType !== 3 || !target.contains(node) || !node.textContent.trim()) return false;
    const range = document.createRange(), size = node.textContent.length;
    // The nearest caret may be before or after the glyph under the finger.
    range.setStart(node, Math.max(0, offset - 1));
    range.setEnd(node, Math.min(offset + 1, size));
    return [...range.getClientRects()].some((r) => x >= r.left && x <= r.right && y >= r.top && y <= r.bottom);
  }

  function bindSelection({ source, add, copy, icon, error }) {
    const bar = document.createElement("div");
    bar.className = "qbar chat-qbar";
    bar.hidden = true;
    bar.setAttribute("role", "toolbar");
    bar.setAttribute("aria-label", "选中的消息原文");
    bar.innerHTML = `<span class="q-where"></span><span class="q-sep"></span><button type="button" data-chat-copy>${icon("copy")}复制</button><button type="button" class="q-main">${icon("quote")}引用到输入框</button>`;
    document.body.append(bar);
    let pending, timer, committing = false;
    const clear = () => { pending = null; bar.hidden = true; };
    function move() {
      if (!pending) return;
      if (!pending.message.isConnected || !pending.source.current()) return clear();
      const r = pending.range.getBoundingClientRect();
      const clip = pending.message.closest(".viewer, .thread").getBoundingClientRect();
      const viewport = window.visualViewport;
      const left = viewport?.offsetLeft || 0, top = viewport?.offsetTop || 0;
      const right = left + (viewport?.width || innerWidth), bottom = top + (viewport?.height || innerHeight);
      bar.hidden = r.bottom < Math.max(clip.top, top) || r.top > Math.min(clip.bottom, bottom);
      if (bar.hidden) return;
      bar.style.left = Math.max(left + 8, Math.min((r.left + r.right - bar.offsetWidth) / 2, right - bar.offsetWidth - 8)) + "px";
      const above = r.top - bar.offsetHeight - 8;
      bar.style.top = Math.max(top + 8, Math.min(above >= Math.max(clip.top, top) ? above : r.bottom + 8, bottom - bar.offsetHeight - 8)) + "px";
    }
    function read() {
      if (committing || bar.contains(document.activeElement)) return;
      const picked = selectionIn(window.getSelection());
      const context = picked && source(picked.message);
      if (!context) return clear();
      pending = { ...picked, source: context };
      bar.querySelector(".q-where").textContent = context.label;
      bar.hidden = false;
      move();
    }
    document.addEventListener("selectionchange", () => { clearTimeout(timer); timer = setTimeout(read, 90); });
    document.addEventListener("pointerup", () => { clearTimeout(timer); timer = setTimeout(read, 0); });
    document.addEventListener("pointerdown", (e) => { if (!bar.contains(e.target)) clear(); });
    document.addEventListener("scroll", move, { capture: true, passive: true });
    addEventListener("resize", move);
    addEventListener("hashchange", clear);
    window.visualViewport?.addEventListener("resize", move);
    window.visualViewport?.addEventListener("scroll", move);
    document.addEventListener("keydown", (e) => { if (e.key === "Escape") clear(); });
    // Keep the native selection when mouse/touch focuses the toolbar.
    bar.addEventListener("pointerdown", (e) => e.preventDefault());
    bar.addEventListener("mousedown", (e) => e.preventDefault());
    bar.addEventListener("click", async (e) => {
      if (!e.target.closest("button") || !pending || committing) return;
      const picked = pending;
      if (!picked.source.current()) return clear();
      committing = true;
      try {
        if (e.target.closest("[data-chat-copy]")) await copy(picked.text);
        else await add({ kind: "message", ...picked.source.quote, text: picked.text }, picked.source);
        if (pending === picked) { clear(); window.getSelection().removeAllRanges(); }
      } catch (err) { error(err); }
      finally { committing = false; }
    });
    return { clear };
  }

  window.collieChatQuotes = { bindSelection, selectionIn, textAtPoint, MAX_TEXT };
})();
