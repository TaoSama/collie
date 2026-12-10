collieApp.register(function* (shared) {
  "use strict";
  yield {
    get nonMainShare() { return nonMainShare; },
  };

  // Pane and external sessions render backend Messages ({kind, text}), which
  // carry no stable id. The share card takes entries keyed by id, so virtual
  // ids are assigned per message object; the objects are reused across
  // redraws, so a WeakMap keeps the mapping stable and lets old threads go.
  const VIRTUAL_PREFIX = "nm:";
  const idByMsg = new WeakMap();
  let seq = 0;
  const virtualId = (msg) => {
    let id = idByMsg.get(msg);
    if (!id) { id = `${VIRTUAL_PREFIX}${++seq}`; idByMsg.set(msg, id); }
    return id;
  };
  const shareable = (msg) => !!msg && !msg.sending && (msg.kind === "user" || msg.kind === "assistant");

  // Worker deliveries wrap the readable task in a [collie] transport envelope
  // with event headers and the report-protocol footer. The thread view strips
  // it through workerInstructions.parse; the share context must project the
  // same readable body instead of exporting internal routing text.
  const stripEnvelope = (raw) => {
    const parsed = window.collieWorkerInstructions?.parse?.(raw);
    return parsed?.body || raw;
  };
  const toEntry = (msg) => msg.kind === "user"
    ? { id: virtualId(msg), role: "user", text: stripEnvelope(String(msg.text || "")) }
    : { id: virtualId(msg), role: "collie", text: String(msg.text || "") };
  const virtualEntries = (msgs) => msgs.filter(shareable).map(toEntry);
  const isVirtualId = (id) => typeof id === "string" && id.startsWith(VIRTUAL_PREFIX);

  // Same glyph as the main chat action row; sized by the shared .msg-acts rules.
  const ICON_SHARE_CARD = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><polyline points="16 6 12 2 8 6"/><line x1="12" y1="2" x2="12" y2="15"/></svg>`;

  const baseName = (path) => String(path || "").replace(/\/+$/, "").split("/").pop() || "";

  // Only the built-in Router (is_router, or the agent literally named "collie")
  // is authored by Collie. Ordinary Claude Code sessions keep their own name;
  // external sessions can never be the Router.
  const KIND_ASSISTANT = { codex: "Codex", agy: "Antigravity", antigravity: "Antigravity" };
  const assistantNameFor = (kind, isRouter) => {
    if (isRouter) return "Collie";
    if (kind === "claude") return "Claude";
    return KIND_ASSISTANT[kind] || "Collie";
  };

  const historyItem = (cur) => {
    const id = cur.slice(2); // drop the "h:" route prefix
    return shared.historyEntry?.(id) || shared.hist?.find?.((x) => "h:" + x.id === cur) || null;
  };

  function threadTopic(threadEl) {
    if (threadEl?.id === "x-thread") {
      const cur = shared.extCur;
      const item = shared.ext?.find?.((x) => x.id === cur);
      if (item) return item.title || baseName(item.cwd) || shared.KIND_LABEL?.[item.kind] || item.kind || "";
      if (cur?.startsWith("h:")) {
        const h = historyItem(cur);
        // histName filters internal auto names and abbreviates the home dir,
        // so neither codex-N nor a system user name leaks onto the card.
        return h ? (shared.histName?.(h) || h.title || h.name || baseName(h.cwd) || h.session || "") : "";
      }
      return "";
    }
    const v = shared.find?.(shared.current);
    return v ? shared.title?.(v) || "" : "";
  }

  function threadAssistantName(threadEl) {
    if (threadEl?.id === "x-thread") {
      const cur = shared.extCur;
      const item = shared.ext?.find?.((x) => x.id === cur);
      if (item) return assistantNameFor(item.kind, false);
      if (cur?.startsWith("h:")) {
        const h = historyItem(cur);
        if (h) return assistantNameFor(h.kind, shared.isRouterHistory?.(h) || h.name === "collie");
      }
      return "Collie";
    }
    const v = shared.find?.(shared.current);
    if (!v) return "Collie";
    return assistantNameFor(v.kind, shared.isLocalRouter?.(v) || v.name === "collie");
  }

  function contextFor(id, msgEl) {
    const threadEl = msgEl?.closest?.(".thread") || null;
    const msgs = threadEl?._renderedMsgs;
    if (!Array.isArray(msgs)) return null;
    const entries = virtualEntries(msgs);
    const target = entries.find((e) => e.id === id);
    if (!target) return null;
    return {
      target,
      entries,
      thread: null,
      topic: threadTopic(threadEl),
      assistantName: threadAssistantName(threadEl),
      userLabel: globalThis.CollieI18n?.t("shareCard.userSelf") ?? "我",
      msgEl: msgEl || null,
    };
  }

  const shareLabel = () => globalThis.CollieI18n?.t("shareCard.btnTitle") ?? "生成分享图";
  // Bare button for rows that already own a .msg-acts container (external rows).
  const shareButtonHTML = (msg) => {
    const label = shareLabel();
    return `<button type="button" class="share-card-btn" data-share-card="${virtualId(msg)}" title="${label}" aria-label="${label}">${ICON_SHARE_CARD}</button>`;
  };
  // Full action row for the generic pane/history message branch.
  const shareActHTML = (msg) => `<div class="msg-acts">${shareButtonHTML(msg)}</div>`;

  // Touch devices have no hover. Live external rows keep their own always-on
  // action row, so only pane threads and bare history messages are handled here.
  if (typeof matchMedia === "function") {
    document.addEventListener("click", (ev) => {
      if (ev.defaultPrevented || !matchMedia("(hover: none)").matches) return;
      if (window.getSelection?.()?.toString()) return;
      const target = ev.target;
      if (!target?.closest) return;
      const msg = target.closest("#thread .msg, #x-thread .msg");
      if (!msg || msg.closest(".ext-msg-wrap") || target.closest(shared.MSG_ACTION_IGNORE || ".msg-acts")) return;
      for (const old of document.querySelectorAll("#thread .msg.show-time, #x-thread .msg.show-time")) {
        if (old !== msg) old.classList.remove("show-time");
      }
      msg.classList.toggle("show-time");
      if (msg.classList.contains("show-time")) revealActions(msg);
    }, true);
  }

  // Mirror the main chat's scroll compensation so a long reply's revealed row
  // never sits outside the scroller after the tap. Pane threads scroll on the
  // .thread itself; external/history threads scroll on .viewer.chatbg.
  function revealActions(msg) {
    const scroller = msg.closest(".viewer.chatbg") || msg.closest(".thread");
    const actions = msg.querySelector(".msg-acts");
    if (!scroller || !actions) return;
    const box = actions.getBoundingClientRect();
    if (!box.width || !box.height) return;
    const bounds = scroller.getBoundingClientRect();
    const inset = 8;
    let delta = 0;
    if (box.bottom > bounds.bottom) delta = box.bottom - bounds.bottom + inset;
    else if (box.top < bounds.top) delta = box.top - bounds.top - inset;
    if (delta) scroller.scrollTop += delta;
  }

  const nonMainShare = {
    virtualId, isVirtualId, virtualEntries, contextFor, shareActHTML, shareButtonHTML,
  };
});
