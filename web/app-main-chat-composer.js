collieApp.register(function* (shared) {
  "use strict";
  yield {
    get sendSuper() { return sendSuper; },
    get optWrite() { return optWrite; }, set optWrite(value) { optWrite = value; },
    get replaceThreadPreservingOptWrite() { return replaceThreadPreservingOptWrite; },
  };

  async function submitSuperSay(mine, renderOptions) {
    const typing = typeof shared.superTyping !== "undefined" ? shared.superTyping : null;
    mine.client_id ||= Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
    mine.pending = true;
    mine.receipt = { state: "sending" };
    (0, shared.renderSuper)(renderOptions);
    try {
      const r = await (0, shared.api)("/api/super/say", {
        body: {
          ...mine.body,
          text: mine.text,
          client_id: mine.client_id,
          ...(typing ? { tab_id: typing.tabId } : {}),
          ...(typing && !mine.body.pick && typing.isUploading() ? { uploading: true } : {}),
        },
        signal: AbortSignal.timeout(60_000),
      });
      mine.id = r.entry;
      if (r.topic) mine.topic = r.topic;
      mine.receipt = { state: "queued", received: new Date().toISOString() };
    } catch (err) {
      mine.pending = false;
      const rejected = err.status >= 400 && err.status < 500 || err.code === "queue_write_failed";
      mine.receipt = {
        state: rejected ? "failed" : "unknown", retry: true,
        reason: err.code === "queue_write_failed" ? (globalThis.CollieI18n?.t("chat.errSave") ?? "Hub 没能保存这条消息") : rejected ? err.message : (globalThis.CollieI18n?.t("chat.errNoAck") ?? "没有收到 Hub 的确认"),
        finished: new Date().toISOString(),
      };
    }
    (0, shared.renderSide)();
    (0, shared.renderSuper)(renderOptions);
  }

  async function sendSuper(text, re, ready = text, attachmentMachine, restore = null, opts = {}) {
    const typing = typeof shared.superTyping !== "undefined" ? shared.superTyping : null;
    const isPick = typeof opts === "boolean" ? opts : !!opts?.pick;
    const answer = typeof opts === "object" && opts !== null ? !!opts.answer : false;
    typing?.beforeSend(isPick);
    // The hub fills its defaults in, except files must follow the machine that has them.
    const t = (0, shared.targetNow)(), p = shared.target || {};
    const { model, effort } = (0, shared.modelNow)(t);
    const asAnswer = !!(answer && re?.entry);
    const body = { re: re?.entry || "",
      ...(asAnswer ? { answer: true } : {}),
      ...(isPick ? { pick: true } : {}),
      machine: attachmentMachine ?? ("machine" in p ? (t.machine || "local") : ""),
      kind: "kind" in p ? t.kind : "",
      model: "model" in p || "kind" in p ? model : "",
      effort: "effort" in p || "kind" in p ? effort : "",
      ...("alias" in p || "kind" in p ? { alias: t.alias || "" } : {}) };
    const topicsOn = typeof shared.sup !== "undefined" && shared.sup?.topics_goals;
    const entries = topicsOn && re?.entry && !re?.topic && typeof shared.chatEntries === "function" ? (0, shared.chatEntries)() : [];
    const reEntry = re?.entry ? entries.find((x) => x.id === re.entry) : null;
    const topic = topicsOn ? (re?.topic || (reEntry ? (reEntry.topic || globalThis.collieTopics?.effectiveTopics?.(entries).get(reEntry) || "") : "")) : "";
    const mine = { id: "", role: "user", text, at: new Date().toISOString(), pending: true, re, ...(topic ? { topic } : {}), ...(asAnswer ? { answer: true } : {}), body, receipt: { state: "sending" } };
    if (!restore && shared.view === "collie") {
      const sc = (0, shared.viewScroller)("collie");
      if (!(0, shared.superAtBottom)(sc)) (0, shared.rememberSuperJumpBack)(sc);
      shared.jumpSeq++;
      shared.readPlacement++;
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
      typing?.afterAbort(isPick);
      throw err;
    }
    typing?.beforeSubmit(isPick);
    await submitSuperSay(mine, restore ? { restore } : undefined);
    typing?.afterSend(isPick);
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
    if ((0, shared.superDraft)().reply?.entry === id) (0, shared.setReply)(null);
    const findOptQuote = (eid, sc) => {
      const e = (0, shared.chatEntries)().find((x) => x.id === eid)
        || (sc === "run" && typeof shared.topicReaderEntries !== "undefined" ? shared.topicReaderEntries : []).find((x) => x.id === eid);
      const topic = e?.topic || (sc === "run" && typeof shared.topicReaderName !== "undefined" ? shared.topicReaderName : "") || "";
      return { entry: e ? e.id : eid, who: "Collie", text: e ? e.text : "", ...(topic ? { topic } : {}) };
    };
    optWrite = null;
    try {
      await sendSuper(text, findOptQuote(id, scope), text, undefined, restore, { answer: true, pick: true });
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
    if ((0, shared.superDraft)().reply?.entry === id) (0, shared.setReply)(null);
    const e = (0, shared.chatEntries)().find((x) => x.id === id)
      || (scope === "run" && typeof shared.topicReaderEntries !== "undefined" ? shared.topicReaderEntries : []).find((x) => x.id === id);
    const optTopic = e?.topic || (scope === "run" && typeof shared.topicReaderName !== "undefined" ? shared.topicReaderName : "") || "";
    try {
      await sendSuper(text, { entry: e ? e.id : id, who: "Collie", text: e ? e.text : "", ...(optTopic ? { topic: optTopic } : {}) }, text, undefined, restore, { answer: delegate, pick: true });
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
    shared.drawReply(owner);
    try {
      await sendSuper(draft, re, ready, hasFiles ? owner.machine || "local" : undefined);
    } catch (err) {
      owner.reply ||= re;
      if ((0, shared.superDraft)() === owner) shared.drawReply(owner);
      throw err;
    }
  }, () => (0, shared.targetNow)().machine, null, () => { const t = (0, shared.targetNow)(); return (0, shared.slashCtx)(t.machine, t.kind, "", false); }, undefined, shared.drawReply);

});
