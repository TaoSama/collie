collieApp.register(function* (shared) {
  "use strict";
  yield {
    get superAsks() { return superAsks; },
    get pruneSuperAsks() { return pruneSuperAsks; },
    get loadSuperAsk() { return loadSuperAsk; },
    get approvalMarkHTML() { return approvalMarkHTML; },
    get superAskHTML() { return superAskHTML; },
  };

  // The dialogs agents are stuck on, read from their screens (pane → {at, a}).
  const superAsks = new Map();
  function pruneSuperAsks(agents) {
    const blocked = new Set();
    for (const a of agents || []) {
      if (a && a.status === "blocked" && !a.quiet_ask && a.pane_id) blocked.add(a.pane_id);
    }
    for (const [pane, entry] of superAsks) {
      if (!blocked.has(pane) && !entry?.sending) superAsks.delete(pane);
    }
  }
  async function loadSuperAsk(pane, force) {
    const prev = superAsks.get(pane);
    if ((prev?.loading || prev?.sending) && !force) return;
    const request = { ...prev, at: Date.now(), loading: true, sending: false };
    superAsks.set(pane, request);
    let a = null, sig = "", missed = false;
    try {
      const r = await (0, shared.api)((0, shared.paneURL)(pane, "ask"));
      if (r.asking) { a = r.approval; sig = r.sig; }
    } catch (err) {
      console.warn("reading the dialog:", err);
      if (!force) { a = prev?.a || null; sig = prev?.sig; missed = !!prev?.missed; }
    }
    if (superAsks.get(pane) !== request) return;
    // One read that finds no dialog while the agent still waits (its screen
    // mid-redraw) keeps the card; it goes once a second read agrees.
    if (!a && !force && prev?.a && !prev.missed) { a = prev.a; sig = prev.sig; missed = true; }
    superAsks.set(pane, { at: Date.now(), a, sig, missed });
    if (shared.view === "collie" && (force || sig !== prev?.sig || JSON.stringify(a) !== JSON.stringify(prev?.a ?? null))) {
      (0, shared.renderSuper)(force ? { force: true } : undefined);
    }
  }
  setInterval(() => { if (shared.view === "collie" && shared.state.agents.some((x) => x.status === "blocked")) (0, shared.renderSuper)(); }, 4000);
  function approvalMarkHTML(mark) {
    const { label, tone } = mark || { label: globalThis.CollieI18n?.t("chat.approvalUnknown") ?? "需要确认 · 类型不明", tone: "attn" };
    return `<span class="pill approval-mark ${(0, shared.esc)(tone === "danger" ? "bad" : tone)}">${(0, shared.esc)(mark ? (globalThis.CollieI18n?.localizeServerText?.(label) ?? label) : label)}</span>`;
  }

  function superAskHTML(a, agent, sig) {
    const { q, blocks } = (0, shared.readDialog)(a.question);
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${(0, shared.esc)(b.text)}</pre>` : `<p>${(0, shared.esc)(b.text)}</p>`).join("");
    const choices = sig ? (a.choices || []) : [];
    const needsSignature = !sig && a.choices?.length;
    return `<div class="ask" data-pane="${(0, shared.esc)(agent.pane_id)}" data-sig="${(0, shared.esc)(sig || "")}">
      <div class="ask-head"><span class="dot blocked"></span><span class="who">${(0, shared.esc)((0, shared.title)(agent))}</span><span>${(0, shared.esc)(globalThis.CollieI18n?.t("chat.askNeedsYou") ?? "需要你确认")}</span><span class="spacer"></span>
        <a href="#/p/${encodeURIComponent(agent.pane_id)}">${(0, shared.esc)(globalThis.CollieI18n?.t("chat.askOpen") ?? "打开 →")}</a></div>
      <div class="ask-q"><div class="q">${(0, shared.esc)(q)}</div>${approvalMarkHTML(a.mark)}${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button type="button" class="choice ${c.current ? "current" : ""}" data-choice="${i}" data-label="${(0, shared.esc)(c.label)}">
          <span class="n">${(0, shared.esc)(c.text || i + 1)}</span><span class="l">${(0, shared.esc)(c.label)}${c.desc ? `<span class="d">${(0, shared.esc)(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button type="button" data-k="esc">${(0, shared.esc)(globalThis.CollieI18n?.t("chat.askEsc") ?? "Esc 取消")}</button></div>`
      : needsSignature ? `<div class="ask-keys" role="status">${(0, shared.esc)(globalThis.CollieI18n?.t("chat.askChecking") ?? "正在核对选项…")}</div>`
      : `<div class="ask-keys"><button type="button" data-k="up">↑</button><button type="button" data-k="down">↓</button><button type="button" data-k="esc">Esc</button><button type="button" class="go" data-k="enter">${(0, shared.esc)(globalThis.CollieI18n?.t("chat.askEnter") ?? "确认 ↵")}</button></div>`}
    </div>`;
  }

  (0, shared.$)("#super-thread").addEventListener("mousedown", (e) => { if (e.target.closest(".ask button")) e.preventDefault(); });
  (0, shared.$)("#super-thread").addEventListener("click", async (e) => {
    if (e.target.closest("[data-load-older]")) return (0, shared.loadOlder)();
    if (e.target.closest("[data-load-newer]")) return (0, shared.loadNewer)(true);
    const idea = e.target.closest("[data-idea]")?.dataset.idea;
    if (idea) { (0, shared.$)("#super-input").value = idea; (0, shared.$)("#super-composer")._saveDraft(); (0, shared.grow)((0, shared.$)("#super-input")); (0, shared.$)("#super-input").focus(); }
    const unmuteBtn = e.target.closest("[data-unmute-ask]");
    if (unmuteBtn) { e.preventDefault(); if (typeof shared.unmuteAsk === "function") (0, shared.unmuteAsk)(unmuteBtn.dataset.unmuteAsk); return; }
    // Answering a stuck agent from here.
    const b = e.target.closest("button"), card = b?.closest(".ask[data-pane]");
    if (!card || card.dataset.busy) return;
    const pane = card.dataset.pane, choice = b.dataset.label, key = b.dataset.k;
    if (choice == null && !key) return;
    const previous = superAsks.get(pane);
    if (previous?.sending) return;
    const sending = { ...previous, sending: true, loading: false };
    superAsks.set(pane, sending);
    card.dataset.busy = "1";
    card.style.opacity = ".5";
    try {
      if (choice != null) {
        await (0, shared.answerCard)(pane, card.dataset.sig, choice, () => loadSuperAsk(pane, true));
      } else {
        await (0, shared.api)((0, shared.paneURL)(pane, "keys"), { body: { keys: [key] } });
        await (0, shared.sleep)(350);
        await loadSuperAsk(pane, true);
      }
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
    } finally {
      if (superAsks.get(pane) === sending) sending.sending = false;
      delete card.dataset.busy;
      card.style.opacity = "";
    }
  });

});
