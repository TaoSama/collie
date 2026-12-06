collieApp.register(function* (shared) {
  "use strict";
  yield {
    get decidedAt() { return decidedAt; }, set decidedAt(value) { decidedAt = value; },
    get openDecision() { return openDecision; },
    get followDecision() { return followDecision; },
    get flashAsk() { return flashAsk; },
    get hideDecided() { return hideDecided; },
    get answerCard() { return answerCard; },
  };

  // ───────────────────────────── decisions (a notification's link)
  // #/d/<entry id> is a decision Collie recorded (a worker's dialog, a
  // --opt or --check message); #/d/pane/<pane id> any session's dialog. The
  // link lands on the card itself, flashed, or says how it was settled. The
  // view underneath shows at once (a cold start draws it from the launch
  // snapshot); the hub then says where exactly. Signed out, the link stays
  // in the address bar and opens after signing in.
  let focusAsk = null; // { pane, until }: the dialog to flash when its card shows
  let decidedAt = null; // where the "已处理" bar was shown: { view, id }
  let decidedTimer = null;
  let pendingDecision;
  const sameChatDecision = (spec) => location.hash === "#/collie" && !spec.startsWith("pane/");
  function followDecision(spec) {
    if (sameChatDecision(spec)) return openDecision(spec, true);
    location.hash = "#/d/" + spec;
  }
  async function openDecision(spec, inPlace = false) {
    const deep = "#/d/" + spec;
    const byPane = spec.startsWith("pane/");
    const key = decodeURIComponent(byPane ? spec.slice(5) : spec);
    const fromChatHash = !inPlace && !byPane && /^e\d+$/.test(key) && shared.view === "collie" && (0, shared.prevHistoryHash)() === "#/collie";
    // A hash navigation can raise both popstate and hashchange.
    if (fromChatHash && pendingDecision?.hash === deep && pendingDecision.idx === shared.navCur) return;
    const paneHash = (id) => "#/p/" + encodeURIComponent(id);
    const go = (hash) => {
      if (location.hash === hash) return;
      if (inPlace) history.pushState(null, "", hash); // A real change from the current chat.
      else (0, shared.replaceHash)(hash);
      (0, shared.route)();
    };
    hideDecided();
    if (!fromChatHash) go(byPane ? paneHash(key) : "#/collie");
    const request = pendingDecision = { hash: location.hash, idx: shared.navCur };
    const current = () => pendingDecision === request && request.hash === location.hash && request.idx === shared.navCur;
    try {
      let d = null;
      try {
        d = await (0, shared.api)("/api/super/decision?" + new URLSearchParams(byPane ? { pane: key } : { id: key }));
      } catch (err) {
        if (!current()) return;
        if (err.message === "unauthorized") { history.replaceState(history.state, "", deep); return; }
        if (!byPane) { go("#/collie"); (0, shared.toast)("找不到这个决策", "attn"); return; }
      }
      if (!current()) return;
      const pane = d?.pane || (byPane ? key : "");
      let asking = false;
      if (pane && (!d || d.status === "open")) {
        try { asking = !!(await (0, shared.api)((0, shared.paneURL)(pane, "ask"))).asking; } catch (err) { console.warn("reading the dialog:", err); }
      }
      if (!current()) return;
      if (asking) {
        focusAsk = { pane, until: Date.now() + 15e3 };
        go(paneHash(pane));
        flashAsk(); // already on screen: the stream won't redraw an unchanged card
        return;
      }
      if (d && d.kind !== "dialog") {
        // If the browser already added a hash entry, let Forward restore the target.
        go(fromChatHash ? "#/collie?entry=" + encodeURIComponent(d.id) : "#/collie");
        if (d.status !== "open") showDecided(d);
        if (!fromChatHash) (0, shared.jumpToEntry)(d.id);
        return;
      }
      // A dialog no longer on screen: its session if still there, else the chat.
      if (pane && (0, shared.find)(pane)) go(paneHash(pane));
      else go("#/collie");
      showDecided(d || { kind: "dialog", task: (0, shared.find)(pane) ? (0, shared.title)((0, shared.find)(pane)) : "", status: "done" });
    } finally {
      if (pendingDecision === request) pendingDecision = null;
    }
  }
  function flashAsk() {
    if (!focusAsk) return;
    if (Date.now() >= focusAsk.until) { focusAsk = null; return; }
    const card = (0, shared.$)("#live").hidden ? null : (0, shared.$)("#live .ask");
    if (!card || shared.view !== "pane" || focusAsk.pane !== shared.current) return;
    (0, shared.replayClass)(card, "flash");
    card.scrollIntoView({ block: "nearest" });
    focusAsk = null;
  }
  function decidedText(d) {
    const a = d.answer, c = a?.choice || "";
    if (d.status === "gone") return "已处理：它已经结束了";
    if (d.status === "expired") return "已过期：一周没有回答，Collie 不再等它";
    if (d.status === "open") return "已处理：它已经不在等确认了";
    if (a?.dismissed) return d.kind === "check" ? "已处理：已看" : "已处理：不用回答";
    if (!c) return d.kind === "dialog" ? "已处理：在终端里答过了" : "已处理";
    if (d.kind !== "dialog" && !(d.options || []).includes(c)) return `已处理：你回复了「${c}」`;
    return `已处理：选了「${c}」` + (a.by === "Collie" ? "（Collie 替你选的）" : "");
  }
  function showDecided(d) {
    const bar = (0, shared.$)("#decided");
    (0, shared.$)(".t", bar).textContent = (d.task ? d.task + " · " : "") + decidedText(d);
    bar.hidden = false;
    decidedAt = { view:shared.view, id: shared.view === "ext" ? shared.extCur : shared.current };
    decidedTimer = setTimeout(hideDecided, 5000);
  }
  function hideDecided() {
    clearTimeout(decidedTimer);
    (0, shared.$)("#decided").hidden = true;
    decidedAt = null;
  }
  (0, shared.$)("#decided button").addEventListener("click", hideDecided);
  async function answerCard(pane, sig, choice, refresh) {
    if (sig) {
      try {
        await (0, shared.api)("/api/super/decide", { body: { pane, sig, choice } });
        await (0, shared.sleep)(350);
      } catch (err) {
        if (err.status !== 409) throw err;
        (0, shared.toast)(err.message, "attn");
      }
    }
    await refresh();
  }
  document.addEventListener("click", (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const link = e.target.closest('a[href^="#/d/"]');
    if (!link || (link.target && link.target !== "_self") || link.hasAttribute("download")) return;
    const spec = link.hash.slice(4);
    if (!sameChatDecision(spec)) return;
    e.preventDefault();
    void followDecision(spec);
  });
  addEventListener("resize", () => { if (shared.booted && !shared.view && !(0, shared.narrow)()) (0, shared.route)(); });

});
