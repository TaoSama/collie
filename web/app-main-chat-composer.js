collieApp.register(function* (shared) {
  "use strict";
  yield {
    get withQuotePrefix() { return withQuotePrefix; },
    get superDraft() { return superDraft; },
    get drawPaneReply() { return drawPaneReply; },
    get drawExtReply() { return drawExtReply; },
    get drawRunReply() { return drawRunReply; },
    get setReply() { return setReply; },
    get chatRowMessage() { return chatRowMessage; },
    get MSG_ACTION_IGNORE() { return MSG_ACTION_IGNORE; },
    get receiptHTML() { return receiptHTML; },
    get refreshReceiptDetail() { return refreshReceiptDetail; },
    get sendSuper() { return sendSuper; },
    get optWrite() { return optWrite; }, set optWrite(value) { optWrite = value; },
    get replaceThreadPreservingOptWrite() { return replaceThreadPreservingOptWrite; },
  };

  const QUOTE_MAX = 160;
  const reLine = (t) => (0, shared.plainLine)(t);
  const clipQuote = (t) => {
    const s = reLine(t).trim();
    return s.length > QUOTE_MAX ? s.slice(0, QUOTE_MAX - 1) + "…" : s;
  };
  const withQuotePrefix = (text, re) => {
    if (!re || !re.text) return text;
    const head = `> 引用 ${re.who || "对方"}：${clipQuote(re.text)}`;
    return text.trim() ? `${head}\n\n${text}` : head;
  };
  const drawDraftQuote = (box, draft) => {
    if (!box) return;
    const reply = draft?.reply;
    box.hidden = !reply;
    if (reply) {
      (0, shared.$)(".re-who", box).textContent = reply.who || "Collie";
      (0, shared.$)(".re-t", box).textContent = reLine(reply.text);
    }
  };
  const superDraft = () => (0, shared.$)("#super-composer")._selectDraft();
  const drawReply = (draft) => drawDraftQuote((0, shared.$)("#re-draft"), draft);
  const drawPaneReply = (draft) => drawDraftQuote((0, shared.$)("#pane-re-draft"), draft);
  const drawExtReply = (draft) => drawDraftQuote((0, shared.$)("#x-re-draft"), draft);
  const drawRunReply = (draft) => drawDraftQuote((0, shared.$)("#run-re-draft"), draft);
  const focusComposerInput = (input) => {
    if (!input) return;
    input.focus({ preventScroll: true });
    const end = input.value.length;
    try { input.setSelectionRange?.(end, end); } catch {}
  };
  const setReply = (e) => {
    const draft = superDraft();
    draft.reply = e ? { entry: e.id || e.entry || "", who: e.who || (e.role === "user" ? "你" : "Collie"), text: e.text } : null;
    drawReply(draft);
    (0, shared.$)("#super-composer")._saveDraft();
    if (e) focusComposerInput((0, shared.$)("#super-input"));
  };
  const setComposerReply = (formSel, boxSel, inputSel, q) => {
    const draft = (0, shared.$)(formSel)._selectDraft();
    draft.reply = q ? { entry: q.entry || "", who: q.who || "对方", text: q.text } : null;
    drawDraftQuote((0, shared.$)(boxSel), draft);
    (0, shared.$)(formSel)._saveDraft();
    if (q) focusComposerInput((0, shared.$)(inputSel));
  };
  (0, shared.$)("#re-draft button").addEventListener("click", () => setReply(null));
  (0, shared.$)("#pane-re-draft button").addEventListener("click", () => setComposerReply("#composer", "#pane-re-draft", "#input", null));
  (0, shared.$)("#x-re-draft button").addEventListener("click", () => setComposerReply("#x-composer", "#x-re-draft", "#x-input", null));
  (0, shared.$)("#run-re-draft button").addEventListener("click", () => setComposerReply("#run-composer", "#run-re-draft", "#run-input", null));
  document.addEventListener("click", (ev) => {
    const b = ev.target.closest(".re-btn[data-re]");
    if (!b) return;
    const e = (0, shared.chatEntries)().find((x) => x.id === b.dataset.re);
    if (e) setReply(e);
  });

  // Long-press a message in Collie's own conversations: quote straight into the composer and focus it.
  const QUOTE_AGENT_NAME = { claude: "Claude", codex: "Codex", agy: "Antigravity", antigravity: "Antigravity" };
  function extractMsgText(msgEl) {
    const clone = msgEl.cloneNode(true);
    clone.querySelectorAll(".re, .msg-acts, .reply-opts, .reply-write, .run-more, .pin-ind, .thumbs, .att, .md-code-bar, [data-code-preview], .md-code-fold, .md-table-tools, .md-table-scroll-hint").forEach((n) => n.remove());
    return (clone.innerText || clone.textContent || "").trim();
  }
  function quoteInfoFor(msgEl) {
    const th = msgEl.closest("#super-thread, #run-thread, #thread, #x-thread");
    if (!th) return null;
    if (th.id === "super-thread" || th.id === "run-thread") {
      const id = msgEl.dataset.id || "";
      const e = id && (0, shared.chatEntries)().find((x) => x.id === id);
      const who = e ? (e.role === "user" ? "你" : "Collie") : (msgEl.classList.contains("user") ? "你" : "Collie");
      const text = e ? e.text : extractMsgText(msgEl);
      if (!text.trim()) return null;
      if (th.id === "run-thread") {
        if ((0, shared.$)("#run-composer")?.hidden) return null; // a topic read beside the chat has no reply box
        return { input: (0, shared.$)("#run-input"), apply: () => setComposerReply("#run-composer", "#run-re-draft", "#run-input", { entry: e?.id || "", who, text }) };
      }
      return { input: (0, shared.$)("#super-input"), apply: () => setReply({ id: e?.id || "", who, text }) };
    }
    if (th.id === "x-thread") {
      if ((0, shared.$)("#x-composer")?.hidden) return null;
      const extItem = shared.ext.find((x) => x.id === shared.extCur);
      const agentWho = extItem ? (QUOTE_AGENT_NAME[extItem.kind] || extItem.name || "Agent") : "Agent";
      const who = msgEl.classList.contains("user") ? "你" : agentWho;
      const text = extractMsgText(msgEl);
      if (!text.trim()) return null;
      return { input: (0, shared.$)("#x-input"), apply: () => setComposerReply("#x-composer", "#x-re-draft", "#x-input", { who, text }) };
    }
    if (th.id === "thread") {
      const v = (0, shared.find)(shared.current);
      const agentWho = v ? (QUOTE_AGENT_NAME[v.kind] || (0, shared.title)(v) || "Agent") : "Agent";
      const who = msgEl.classList.contains("user") ? "你" : agentWho;
      const text = extractMsgText(msgEl);
      if (!text.trim()) return null;
      return { input: (0, shared.$)("#input"), apply: () => setComposerReply("#composer", "#pane-re-draft", "#input", { who, text }) };
    }
    return null;
  }
  const chatRowMessage = (target) => target?.closest(":is(#super-thread, #run-thread) > :is(.say, .mine)")?.querySelector(":scope > .msg");
  const MSG_ACTION_IGNORE = "a, button, input, textarea, select, summary, .thumb, .msg img, .md-code-copy, .reply-opt, .reply-opt-write, .reply-write, .reply-ack, .re, .msg-acts, .run-more, .ask-card, .rich-card figcaption, .rich-visual-note, .rich-canvas [data-note]";
  const MSG_HOLD_MS = 480;
  let msgHold = null;
  const dropMsgHold = () => { if (msgHold?.t) clearTimeout(msgHold.t); if (msgHold) msgHold.t = 0; };
  document.addEventListener("pointerdown", (ev) => {
    msgHold = null;
    if (!ev.isPrimary) return;
    if (ev.pointerType === "mouse" && ev.button !== 0) return;
    const isTouch = ev.pointerType === "touch";
    // Touch targeting can snap a press in a gap to a nearby image or button.
    const target = isTouch ? document.elementFromPoint(ev.clientX, ev.clientY) : ev.target;
    const msgEl = target?.closest(":is(#super-thread, #run-thread, #thread, #x-thread) .msg")
      || (isTouch && chatRowMessage(target));
    if (!msgEl || target.closest(MSG_ACTION_IGNORE)) return;
    const inMainChat = !!msgEl.closest("#super-thread");
    if (inMainChat && (isTouch ? shared.chatTextAt(msgEl, ev.clientX, ev.clientY) : target.closest(".chat-quote-body"))) return;
    if (window.getSelection?.()?.toString().trim()) return;
    const info = quoteInfoFor(msgEl);
    if (!info) return;
    const slop = isTouch ? 10 : 6;
    const sc = msgEl.closest(".viewer, .thread");
    const holdState = msgHold = { x: ev.clientX, y: ev.clientY, slop, isTouch, sc, scrollTop: sc ? sc.scrollTop : 0, fired: false, focusInput: null, t: 0 };
    holdState.t = setTimeout(() => {
      if (msgHold !== holdState) return;
      // A browser may select a nearby word after a hold that began in a gap.
      if ((!isTouch || inMainChat) && window.getSelection?.()?.toString().trim()) { msgHold = null; return; }
      holdState.fired = true;
      holdState.focusInput = info.input;
      if (isTouch) window.getSelection?.()?.removeAllRanges?.();
      info.apply();
    }, MSG_HOLD_MS);
  }, true);
  document.addEventListener("pointermove", (ev) => {
    if (msgHold && !msgHold.fired && Math.hypot(ev.clientX - msgHold.x, ev.clientY - msgHold.y) > msgHold.slop) {
      dropMsgHold(); msgHold = null;
    }
  }, true);
  document.addEventListener("pointerup", () => {
    const h = msgHold;
    dropMsgHold();
    if (h?.fired) setTimeout(() => { if (msgHold === h) msgHold = null; }, 80);
  }, true);
  document.addEventListener("pointercancel", () => { dropMsgHold(); msgHold = null; }, true);
  document.addEventListener("scroll", (ev) => {
    if (msgHold && !msgHold.fired && msgHold.sc && ev.target === msgHold.sc && Math.abs(ev.target.scrollTop - msgHold.scrollTop) > 8) {
      dropMsgHold(); msgHold = null;
    }
  }, true);
  document.addEventListener("touchend", (ev) => {
    if (!msgHold?.fired) return;
    ev.preventDefault();
    focusComposerInput(msgHold.focusInput);
  }, { capture: true, passive: false });
  document.addEventListener("click", (ev) => {
    if (msgHold?.fired) {
      ev.preventDefault();
      ev.stopPropagation();
      msgHold = null;
    }
  }, true);

  function receiptSession(e) {
    const r = e.receipt;
    if (!r) return "";
    const target = r.target || shared.ROUTER;
    const pane = r.pane_id || (0, shared.paneOf)(target);
    if (pane && (0, shared.find)(pane)) return "#/p/" + encodeURIComponent(pane);
    const past = target === shared.ROUTER ? (0, shared.routerHist)(e.at) : (0, shared.workerHist)(target, e.at);
    return past ? "#/h/" + encodeURIComponent(past.id) : "";
  }
  const silentAck = (e) => !!(shared.sup.quiet_chat && e.silent_ack && e.receipt?.state === "delivered");
  const receiptHTML = (e) => collieDeliveryReceipts.line(e, shared.esc, shared.hhmm, receiptSession(e), silentAck(e));
  const receiptDialog = (0, shared.$)("#receipt-dialog");
  const receiptDetailTime = (at) => new Date(at).toLocaleTimeString(undefined, {
    hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false,
  });
  const receiptActions = new Set();
  function receiptDetailSignature(entry) {
    const r = entry.receipt;
    return `${r.state}:${!!r.submitted}:${!!r.confirmed}:${!!r.retry}:${silentAck(entry)}`;
  }
  function showReceiptDetail(entry) {
    receiptDialog.dataset.entry = entry.id || entry.client_id;
    receiptDialog.dataset.signature = receiptDetailSignature(entry);
    collieDeliveryReceipts.detail(receiptDialog, entry, shared.esc, receiptDetailTime, receiptSession(entry), silentAck(entry));
  }
  function refreshReceiptDetail(entries) {
    if (!receiptDialog.open) return;
    const id = receiptDialog.dataset.entry;
    const entry = entries.find((e) => e.id === id || e.client_id === id);
    if (entry?.receipt && receiptDetailSignature(entry) !== receiptDialog.dataset.signature) showReceiptDetail(entry);
  }
  async function onReceiptAction(ev) {
    const b = ev.target.closest("[data-receipt-action]");
    if (!b) return;
    const { receiptAction: action, receiptId: id } = b.dataset;
    const entry = id && (0, shared.chatEntries)().find((e) => (e.id || e.client_id) === id);
    if (action === "detail" && entry) {
      showReceiptDetail(entry);
      return;
    }
    if (action === "check" && entry) {
      const href = receiptSession(entry);
      if (href) {
        if (receiptDialog.open) receiptDialog.close();
        location.hash = href.slice(1);
      }
      return;
    }
    if (!entry && action !== "cancel-all" || receiptActions.has(id)) return;
    receiptActions.add(id);
    b.disabled = true;
    try {
      if (entry && !entry.id) {
        if (action === "delete") shared.pendingSays.splice(shared.pendingSays.indexOf(entry), 1);
        else await submitSuperSay(entry);
        (0, shared.renderSide)();
        (0, shared.renderSuper)();
      } else {
        const ids = action === "cancel-all" ? shared.sup.offline_receipts.map((r) => r.entry_id) : [id];
        const res = await (0, shared.api)("/api/super/receipts", { body: { action: action === "cancel-all" ? "cancel" : action, ids } });
        const changed = new Map((res.receipts || []).map((r) => [r.entry_id, r]));
        (0, shared.updateHistoricalEntries)((e) => {
          const receipt = changed.get(e.id);
          if (!receipt) return e;
          if ((action === "retry" || action === "resend") && receipt.trigger_id &&
              !(0, shared.receiptAttemptIsNewer)(receipt, e)) return e;
          return { ...e, trigger_id: receipt.trigger_id || e.trigger_id, receipt };
        });
        (0, shared.renderSuper)();
      }
      if (receiptDialog.open) receiptDialog.close();
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
    } finally {
      b.disabled = false;
      receiptActions.delete(id);
    }
  }
  for (const parent of [(0, shared.$)("#super-thread"), (0, shared.$)("#receipt-banner"), receiptDialog]) {
    parent.addEventListener("click", onReceiptAction);
  }
  receiptDialog.addEventListener("click", (ev) => { if (ev.target === receiptDialog) receiptDialog.close(); });

  async function submitSuperSay(mine, renderOptions) {
    mine.client_id ||= Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
    mine.pending = true;
    mine.receipt = { state: "sending" };
    (0, shared.renderSuper)(renderOptions);
    try {
      const r = await (0, shared.api)("/api/super/say", {
        body: { ...mine.body, text: mine.text, client_id: mine.client_id },
        signal: AbortSignal.timeout(60_000),
      });
      mine.id = r.entry;
      mine.receipt = { state: "queued", received: new Date().toISOString() };
    } catch (err) {
      mine.pending = false;
      const rejected = err.status >= 400 && err.status < 500 || err.code === "queue_write_failed";
      mine.receipt = {
        state: rejected ? "failed" : "unknown", retry: true,
        reason: err.code === "queue_write_failed" ? "Hub 没能保存这条消息" : rejected ? err.message : "没有收到 Hub 的确认",
        finished: new Date().toISOString(),
      };
    }
    (0, shared.renderSide)();
    (0, shared.renderSuper)(renderOptions);
  }

  async function sendSuper(text, re, ready = text, attachmentMachine, restore = null, { answer = false } = {}) {
    // The hub fills its defaults in, except files must follow the machine that has them.
    const t = (0, shared.targetNow)(), p = shared.target || {};
    const { model, effort } = (0, shared.modelNow)(t);
    const asAnswer = !!(answer && re?.entry);
    const body = { re: re?.entry || "",
      ...(asAnswer ? { answer: true } : {}),
      machine: attachmentMachine ?? ("machine" in p ? (t.machine || "local") : ""),
      kind: "kind" in p ? t.kind : "",
      model: "model" in p || "kind" in p ? model : "",
      effort: "effort" in p || "kind" in p ? effort : "",
      ...("alias" in p || "kind" in p ? { alias: t.alias || "" } : {}) };
    const mine = { id: "", role: "user", text, at: new Date().toISOString(), pending: true, re, ...(asAnswer ? { answer: true } : {}), body, receipt: { state: "sending" } };
    if (!restore && shared.view === "collie") {
      const sc = (0, shared.viewScroller)("collie");
      if (!(0, shared.superAtBottom)(sc)) (0, shared.rememberSuperJumpBack)(sc);
      shared.jumpSeq++;
      shared.flashEntry = { id: "", until: 0 };
    }
    shared.pendingSays.push(mine);
    shared.activeCollieRestore = null;
    (0, shared.renderSide)();
    (0, shared.renderSuper)(restore ? { force: true, restore } : { force: true, scrollBottom: true });
    if (!restore) (0, shared.markSuperRead)();
    try {
      mine.text = await ready;
    } catch (err) {
      shared.pendingSays.splice(shared.pendingSays.indexOf(mine), 1);
      (0, shared.renderSide)();
      (0, shared.renderSuper)();
      throw err;
    }
    await submitSuperSay(mine, restore ? { restore } : undefined);
    if (!restore) (0, shared.markSuperRead)();
  }

  let optWrite = null;
  function replaceThreadPreservingOptWrite(box, html, scope) {
    const liveWrite = box.querySelector(".reply-write[data-entry]");
    const liveEntry = liveWrite?.dataset.entry || "";
    const liveActive = liveWrite && liveWrite.contains(document.activeElement) ? document.activeElement : null;
    const liveSel = liveActive?.tagName === "TEXTAREA" ? [liveActive.selectionStart, liveActive.selectionEnd] : null;
    window.collieRichText.replaceThread(box, html);
    const freshWrite = box.querySelector(".reply-write[data-entry]");
    if (freshWrite && liveWrite && freshWrite.dataset.entry === liveEntry) {
      freshWrite.replaceWith(liveWrite);
      if (liveActive) {
        liveActive.focus({ preventScroll: true });
        if (liveSel) try { liveActive.setSelectionRange(liveSel[0], liveSel[1]); } catch {}
      }
      return;
    }
    if (freshWrite && optWrite?.scope === scope) {
      const ta = freshWrite.querySelector("textarea");
      const sendBtn = freshWrite.querySelector("[data-opt-send]");
      if (ta && optWrite.draft) ta.value = optWrite.draft;
      if (sendBtn && ta) sendBtn.disabled = !!optWrite.sending || !ta.value.trim();
      if (optWrite.justOpened) {
        optWrite.justOpened = false;
        if (ta) {
          ta.focus({ preventScroll: true });
          try { ta.setSelectionRange(ta.value.length, ta.value.length); } catch {}
        }
      }
      return;
    }
    if (!freshWrite && optWrite?.scope === scope && !optWrite.sending) optWrite = null;
  }

  async function submitOptWrite(box, scope) {
    const id = box?.dataset.entry || "";
    const ta = box?.querySelector("textarea");
    const text = ta?.value.trim() || "";
    if (!id || !text || optWrite?.sending || box.dataset.busy) return;
    box.dataset.busy = "1";
    if (optWrite) optWrite.sending = true;
    box.querySelectorAll("textarea, button").forEach((x) => { x.disabled = true; });
    const grp = box.previousElementSibling?.matches(".reply-opts[data-entry]") ? box.previousElementSibling : null;
    if (grp) {
      grp.dataset.busy = "1";
      grp.querySelectorAll("button").forEach((x) => { x.disabled = true; });
    }
    const sc = (0, shared.viewScroller)("collie");
    const restore = scope === "main" && shared.view === "collie" && !(0, shared.superAtBottom)(sc) ? {
      ...(0, shared.captureCollieAnchor)(sc), scrollTop: sc.scrollTop, atBottom: false,
    } : null;
    if (restore) shared.readPlacement++;
    if (superDraft().reply?.entry === id) setReply(null);
    const e = (0, shared.chatEntries)().find((x) => x.id === id);
    optWrite = null;
    try {
      await sendSuper(text, e ? { entry: e.id, who: "Collie", text: e.text } : { entry: id, who: "Collie", text: "" }, text, undefined, restore, { answer: true });
    } catch (err) {
      optWrite = { entry: id, scope, draft: ta.value, sending: false, justOpened: false };
      delete box.dataset.busy;
      box.querySelectorAll("textarea, button").forEach((x) => { x.disabled = false; });
      const sendBtn = box.querySelector("[data-opt-send]");
      if (sendBtn) sendBtn.disabled = !ta.value.trim();
      if (grp) {
        delete grp.dataset.busy;
        grp.querySelectorAll("button").forEach((x) => { x.disabled = false; });
      }
      (0, shared.toast)(err.message, "attn");
    }
  }

  async function onReplyOpt(ev) {
    const scope = ev.currentTarget?.id === "run-thread" ? "run" : "main";
    const ack = ev.target.closest(".reply-ack[data-ack]");
    if (ack) { ev.preventDefault(); (0, shared.dismissPending)(ack.dataset.ack); return; }
    const writeBtn = ev.target.closest("[data-opt-write]");
    if (writeBtn) {
      ev.preventDefault();
      if (optWrite?.sending) return;
      const id = writeBtn.dataset.optWrite;
      optWrite = optWrite?.entry === id && optWrite?.scope === scope ? null : { entry: id, scope, draft: "", sending: false, justOpened: true };
      (0, shared.renderSuper)({ force: true, preserve: true });
      return;
    }
    const cancelBtn = ev.target.closest(".reply-write [data-opt-cancel]");
    if (cancelBtn) {
      ev.preventDefault();
      if (optWrite?.sending) return;
      optWrite = null;
      (0, shared.renderSuper)({ force: true, preserve: true });
      return;
    }
    const sendBtn = ev.target.closest(".reply-write [data-opt-send]");
    if (sendBtn) {
      ev.preventDefault();
      await submitOptWrite(sendBtn.closest(".reply-write[data-entry]"), scope);
      return;
    }
    const b = ev.target.closest(".reply-opt[data-opt]");
    if (!b) return;
    const grp = b.closest(".reply-opts[data-entry]");
    if (!grp || grp.dataset.busy) return;
    grp.dataset.busy = "1";
    grp.querySelectorAll("button").forEach((x) => { x.disabled = true; });
    const id = grp.dataset.entry, text = b.dataset.opt, delegate = !!b.dataset.delegate;
    if (optWrite?.entry === id) optWrite = null;
    const sc = (0, shared.viewScroller)("collie");
    const restore = scope === "main" && shared.view === "collie" && !(0, shared.superAtBottom)(sc) ? {
      ...(0, shared.captureCollieAnchor)(sc), scrollTop: sc.scrollTop, atBottom: false,
    } : null;
    if (restore) shared.readPlacement++;
    if (superDraft().reply?.entry === id) setReply(null);
    const e = (0, shared.chatEntries)().find((x) => x.id === id);
    try {
      await sendSuper(text, e ? { entry: e.id, who: "Collie", text: e.text } : { entry: id, who: "Collie", text: "" }, text, undefined, restore, { answer: delegate });
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
    } finally {
      if (grp.isConnected) {
        delete grp.dataset.busy;
        grp.querySelectorAll("button").forEach((x) => { x.disabled = false; });
      }
    }
  }
  (0, shared.$)("#super-thread").addEventListener("click", onReplyOpt);
  (0, shared.$)("#run-thread").addEventListener("click", onReplyOpt);
  function onReplyWriteInput(ev) {
    const ta = ev.target.closest(".reply-write textarea");
    if (!ta) return;
    if (optWrite) optWrite.draft = ta.value;
    const sendBtn = ta.closest(".reply-write")?.querySelector("[data-opt-send]");
    if (sendBtn) sendBtn.disabled = !!optWrite?.sending || !ta.value.trim();
  }
  function onReplyWriteKeydown(ev) {
    const ta = ev.target.closest(".reply-write textarea");
    if (!ta || (0, shared.composing)(ev)) return;
    if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation();
      if (optWrite?.sending) return;
      optWrite = null;
      (0, shared.renderSuper)({ force: true, preserve: true });
      return;
    }
    if (ev.key === "Enter" && !ev.shiftKey) {
      ev.preventDefault();
      const scope = ev.currentTarget?.id === "run-thread" ? "run" : "main";
      void submitOptWrite(ta.closest(".reply-write[data-entry]"), scope);
    }
  }
  for (const thread of [(0, shared.$)("#super-thread"), (0, shared.$)("#run-thread")]) {
    thread.addEventListener("input", onReplyWriteInput);
    thread.addEventListener("keydown", onReplyWriteKeydown);
  }

  (0, shared.$)("#pending-wrap").addEventListener("click", (ev) => {
    const dis = ev.target.closest("[data-dismiss]");
    if (dis) { ev.preventDefault(); ev.stopPropagation(); (0, shared.dismissPending)(dis.dataset.dismiss); return; }
    const unpin = ev.target.closest("[data-unpin]");
    if (unpin) { ev.preventDefault(); ev.stopPropagation(); (0, shared.togglePin)(unpin.dataset.unpin, false); return; }
    if (ev.target.closest("[data-toggle-pending]")) { ev.preventDefault(); shared.pendingOpen = !shared.pendingOpen; (0, shared.renderPendingBar)(); return; }
    const go = ev.target.closest("[data-goto-pending]");
    if (go) { ev.preventDefault(); (0, shared.jumpToEntry)(go.dataset.gotoPending); return; }
    const reply = ev.target.closest("a[data-goto-reply]");
    if (reply && !ev.ctrlKey && !ev.metaKey && !ev.shiftKey && !ev.altKey) {
      ev.preventDefault();
      shared.pendingOpen = false;
      (0, shared.renderPendingBar)();
      location.hash = reply.hash;
    }
  });
  document.addEventListener("click", (ev) => {
    if (shared.pendingOpen && !ev.composedPath().includes((0, shared.$)("#pending-wrap"))) { shared.pendingOpen = false; (0, shared.renderPendingBar)(); }
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && shared.pendingOpen && !document.querySelector("dialog[open]")) { shared.pendingOpen = false; (0, shared.renderPendingBar)(); }
  });

  (0, shared.$$)(".composer-editor textarea").forEach(shared.bindComposerLinkPreview);
  (0, shared.bindComposer)((0, shared.$)("#super-composer"), (0, shared.$)("#super-input"), async (draft, ready, owner, hasFiles) => {
    const re = owner.reply;
    owner.reply = null;
    drawReply(owner);
    try {
      await sendSuper(draft, re, ready, hasFiles ? owner.machine || "local" : undefined);
    } catch (err) {
      owner.reply ||= re;
      if (superDraft() === owner) drawReply(owner);
      throw err;
    }
  }, () => (0, shared.targetNow)().machine, null, () => { const t = (0, shared.targetNow)(); return (0, shared.slashCtx)(t.machine, t.kind, "", false); }, undefined, drawReply);

});
