collieApp.register(function* (shared) {
  "use strict";
  yield {
    get holdChatQuoteRender() { return holdRender; },
    get chatSelectionActive() { return chatSelectionActive; },
    get chatTextAt() { return chatTextAt; },
  };

  const thread = document.querySelector("#super-thread");
  const scroller = thread.parentElement;
  const form = document.querySelector("#super-composer");
  const cbox = form.querySelector(".cbox");
  const app = document.querySelector("#app");
  const excluded = "button, summary, input, textarea, select, .reply-write, .settled-block, .rich-card, .md-code-bar, .md-code-fold, .md-table-tools, .thumbs, .att";
  const selectionGap = 108;
  const pointerTimeout = 5000;
  const bar = document.createElement("div");
  bar.className = "qbar chat-quote-bar";
  bar.hidden = true;
  bar.setAttribute("role", "toolbar");
  const syncQuoteBarText = () => {
    bar.setAttribute("aria-label", globalThis.CollieI18n?.t("chat.quoteBarAria") ?? "选中的原文");
    bar.innerHTML = `<button type="button" data-copy-fragment>${shared.ico("copy")}${globalThis.CollieI18n?.t("common.copy") ?? "复制"}</button><button type="button" class="q-main">${shared.ico("quote")}${globalThis.CollieI18n?.t("chat.quoteToInput") ?? "引用到输入框"}</button>`;
  };
  syncQuoteBarText();
  globalThis.CollieI18n?.onChange?.(syncQuoteBarText);
  document.body.append(bar);
  let pending = null;
  let timer;
  let touch;
  let press;
  let gestureTimer;
  let dismissClick = false;
  let skippedRender;
  const element = (node) => node?.nodeType === Node.ELEMENT_NODE ? node : node?.parentElement;

  function selectionRange() {
    const selection = getSelection();
    if (!selection?.rangeCount || selection.isCollapsed) return null;
    const range = selection.getRangeAt(0);
    const body = element(range.startContainer)?.closest(".chat-quote-body");
    return body && thread.contains(body) && body.contains(range.endContainer) ? { selection, range, body } : null;
  }

  function chatSelectionActive() {
    const selection = getSelection();
    return selection && !selection.isCollapsed && thread.contains(selection.anchorNode);
  }

  // Hit the actual line boxes, not the message or paragraph box: the gutter,
  // bubble padding and line ends still use the existing whole-message hold.
  function chatTextAt(message, x, y) {
    const body = message.querySelector(".chat-quote-body");
    const caret = document.caretPositionFromPoint
      ? document.caretPositionFromPoint(x, y)
      : document.caretRangeFromPoint?.(x, y);
    const node = caret?.offsetNode ?? caret?.startContainer;
    if (!body || !node || !body.contains(node)) return false;
    const offset = caret.offset ?? caret.startOffset;
    const nodes = node.nodeType === Node.TEXT_NODE ? [node] : [node.childNodes[offset - 1], node.childNodes[offset]];
    const range = new Range();
    const margin = 8;
    return nodes.some((text) => {
      if (text?.nodeType !== Node.TEXT_NODE) return false;
      range.selectNodeContents(text);
      return Array.from(range.getClientRects()).some((r) =>
        x >= r.left - margin && x <= r.right + margin && y >= r.top - margin && y <= r.bottom + margin);
    });
  }

  function activeView() {
    return !thread.closest("[hidden]") && !(shared.narrow() && app.classList.contains("has-file"));
  }

  function holdingSelection() {
    return activeView() && (touch != null || press || chatSelectionActive());
  }

  function holdRender(opts) {
    if (opts === true || opts?.force || (opts?.scrollBottom && !opts.background)) {
      skippedRender = undefined;
      if (pending || holdingSelection()) abandonSelection();
      return false;
    }
    if (!holdingSelection()) return false;
    skippedRender = { ...skippedRender, ...opts };
    return true;
  }

  function flushRender() {
    if (!skippedRender || holdingSelection()) return;
    const opts = skippedRender;
    skippedRender = undefined;
    if (shared.view === "collie") shared.renderSuper(opts);
  }

  function resetGesture() {
    touch = null;
    press = null;
    clearTimeout(gestureTimer);
  }

  function expireGesture() {
    resetGesture();
    read();
    flushRender();
  }

  function abandonSelection() {
    resetGesture();
    dismissClick = false;
    if (chatSelectionActive()) getSelection().removeAllRanges();
    clear();
    flushRender();
  }

  function showMode(mode) {
    bar.hidden = !mode;
    form.classList.toggle("chat-quote-dock", mode === "dock");
    form.classList.toggle("chat-quote-above", mode === "above");
    thread.classList.toggle("chat-quote-clearance", mode === "dock");
  }

  function clear() {
    pending = null;
    showMode("");
    requestAnimationFrame(flushRender);
  }

  function position() {
    if (!pending || press) return;
    if (!pending.body.isConnected || !activeView()) {
      clear();
      return;
    }
    const r = pending.range.getBoundingClientRect();
    const clip = scroller.getBoundingClientRect();
    const viewport = window.visualViewport;
    const gap = 8;
    const visibleTop = Math.max(clip.top, viewport?.offsetTop || 0);
    const visibleBottom = Math.min(clip.bottom, viewport ? viewport.height + viewport.offsetTop : innerHeight);
    if (!r.height || r.bottom <= visibleTop || r.top >= visibleBottom) {
      if (pending.mobileMode === "above") bar.hidden = true;
      else showMode("");
      return;
    }
    bar.style.height = "";
    if (shared.narrow()) {
      // Keep the native handles and menu clear around a bottom-edge selection.
      // The other side of the reading area is the fallback when it has room.
      const dock = cbox.getBoundingClientRect();
      if (!pending.mobileMode) {
        const draftSpace = form.classList.contains("chat-quote-above")
          ? parseFloat(getComputedStyle(form, "::before").height) : 0;
        const low = r.bottom > visibleBottom + draftSpace - selectionGap && r.top - visibleTop >= selectionGap;
        pending.mobileMode = low ? "top" : dock.height > 140 ? "above" : "dock";
      }
      const mode = pending.mobileMode;
      showMode(mode);
      bar.style.left = (mode === "top" ? clip.left + gap : dock.left) + "px";
      bar.style.width = (mode === "top" ? clip.width - 2 * gap : dock.width) + "px";
      if (mode === "top") bar.style.top = visibleTop + gap + "px";
      else if (mode === "above") bar.style.top = scroller.getBoundingClientRect().bottom + "px";
      else {
        bar.style.top = dock.top + "px";
        bar.style.height = dock.height + "px";
      }
      return;
    }
    showMode("desktop");
    bar.style.width = "";
    const center = (r.left + r.right) / 2;
    const minLeft = clip.left + gap;
    const maxLeft = clip.right - bar.offsetWidth - gap;
    const above = r.top - bar.offsetHeight - gap;
    bar.style.left = Math.max(minLeft, Math.min(center - bar.offsetWidth / 2, maxLeft)) + "px";
    bar.style.top = (above >= visibleTop ? above : Math.min(r.bottom + gap, visibleBottom - bar.offsetHeight - gap)) + "px";
  }

  function read(reposition = true) {
    if (press) return;
    const picked = selectionRange();
    if (!picked || !activeView()) return clear();
    const { selection, range, body } = picked;
    const text = selection.toString();
    if (!text.trim() || [...body.querySelectorAll(excluded)].some((node) => range.intersectsNode(node))) return clear();
    const entry = shared.chatEntries().find((item) => item.id === body.closest(".msg")?.dataset.id);
    if (!entry) return clear();
    pending = {
      body, range: range.cloneRange(),
      quote: { kind: "chat", entry: entry.id, who: entry.role === "user" ? (globalThis.CollieI18n?.t("chat.you") ?? "你") : "Collie", at: entry.at, text, note: "" },
    };
    if (reposition) position();
  }

  async function apply(button, quote) {
    getSelection().removeAllRanges();
    clear();
    if (button.hasAttribute("data-copy-fragment")) {
      const ok = await shared.copyText(quote.text);
      shared.toast(ok ? (globalThis.CollieI18n?.t("chat.copiedSelection") ?? "已复制选中的文字") : (globalThis.CollieI18n?.t("chat.copyFailed") ?? "复制失败"), ok ? "" : "attn");
      return;
    }
    const optDraft = form._optDraft?.();
    if (optDraft) {
      if (form.closest("[hidden]")) return;
      quote.id = collieShareStorage.newID();
      optDraft.quotes.push(quote);
      form._refreshQuotes(optDraft);
      form._revealQuote(quote.id);
      if (!shared.narrow()) form.querySelector(`[data-id="${quote.id}"]`)?.focus({ preventScroll: true });
      return;
    }
    const draft = form._selectDraft();
    if (draft.loading) await draft.loading;
    if (form._selectDraft() !== draft || form.closest("[hidden]")) return;
    quote.id = collieShareStorage.newID();
    draft.quotes.push(quote);
    form._refreshQuotes(draft);
    form._revealQuote(quote.id);
    if (!shared.narrow()) form.querySelector(`[data-id="${quote.id}"]`)?.focus({ preventScroll: true });
  }

  document.addEventListener("selectionchange", () => {
    clearTimeout(timer);
    timer = setTimeout(read, 90);
    if (!chatSelectionActive()) requestAnimationFrame(flushRender);
  });
  document.addEventListener("pointerdown", (event) => {
    if (!event.isPrimary || event.button !== 0) return;
    resetGesture();
    dismissClick = false;
    const button = event.target.closest(".chat-quote-bar button");
    if (button) {
      // Snapshot before a tap can collapse the browser selection. Keep this
      // button in place for the full press, including a long hold.
      if (selectionRange()) read(false);
      if (pending && !bar.hidden) {
        press = { id: event.pointerId, button, quote: pending.quote };
        gestureTimer = setTimeout(expireGesture, pointerTimeout);
        event.preventDefault();
        return;
      }
    }
    if (thread.contains(event.target)) {
      if (!event.target.closest(excluded)) {
        const selection = getSelection();
        dismissClick = !!(selection?.rangeCount && !selection.isCollapsed && selection.getRangeAt(0).intersectsNode(thread));
      }
      if (event.pointerType === "touch") {
        touch = event.pointerId;
        gestureTimer = setTimeout(expireGesture, pointerTimeout);
      }
    }
    requestAnimationFrame(flushRender);
  }, true);
  document.addEventListener("pointerup", (event) => {
    if (press?.id === event.pointerId) {
      const { button, quote } = press;
      resetGesture();
      if (button.contains(document.elementFromPoint(event.clientX, event.clientY))) {
        event.preventDefault();
        void apply(button, quote);
      } else expireGesture();
    }
    if (touch === event.pointerId) {
      resetGesture();
      requestAnimationFrame(flushRender);
    }
  }, true);
  document.addEventListener("pointercancel", (event) => {
    if (press?.id === event.pointerId) expireGesture();
    if (touch === event.pointerId) {
      resetGesture();
      setTimeout(flushRender, 120);
    }
  }, true);
  // Capture above the document listeners for links and show-time.
  window.addEventListener("click", (event) => {
    if (!thread.contains(event.target) || event.target.closest(excluded)) return;
    if (!dismissClick && !(selectionRange() && event.target.closest(".chat-quote-body a"))) return;
    dismissClick = false;
    event.preventDefault();
    event.stopImmediatePropagation();
  }, true);
  bar.addEventListener("contextmenu", (event) => event.preventDefault());
  bar.addEventListener("click", (event) => {
    // Native pointer activation is handled once on release. Keyboard and
    // assistive activation still use the button's synthesized click.
    const button = event.target.closest("button");
    if (event.detail === 0 && !event.pointerType && button && pending) void apply(button, pending.quote);
  });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || !pending) return;
    getSelection().removeAllRanges();
    clear();
  });
  scroller.addEventListener("scroll", position, { passive: true });
  window.visualViewport?.addEventListener("resize", () => requestAnimationFrame(position));
  window.visualViewport?.addEventListener("scroll", position);
  new ResizeObserver(position).observe(cbox);
  addEventListener("blur", abandonSelection);
  addEventListener("hashchange", abandonSelection);
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) abandonSelection();
  });
  new MutationObserver(position).observe(thread, { childList: true });
  new MutationObserver(position).observe(app, { attributeFilter: ["class"] });

  document.addEventListener("click", (event) => {
    const link = event.target.closest("[data-chat-source]");
    if (!link) return;
    event.preventDefault();
    shared.jumpToEntry(link.dataset.chatSource).catch((error) => shared.toast(error.message, "attn"));
  });
});
