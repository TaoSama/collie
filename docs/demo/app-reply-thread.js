collieApp.register(function* (shared) {
  "use strict";
  yield {
    get runMore() { return runMore; },
    get openRun() { return openRun; },
    get dismissRun() { return dismissRun; },
    get syncRun() { return syncRun; },
    get closeRun() { return closeRun; },
    get renderRun() { return renderRun; },
    get md() { return md; },
  };

  // ───────────────────────────── a run of replies, beside the chat
  // Wide screens: a column right of the conversation, its width dragged and
  // remembered. Narrow ones: full screen, sliding in from the right.
  const runPane = (0, shared.$)("#run-view"), runBody = (0, shared.$)("#run-body"), runBox = (0, shared.$)("#run-thread"), runInput = (0, shared.$)("#run-input");
  const RUN_MIN = 360, RUN_W = 420;
  const setRunW = (w) => document.documentElement.style.setProperty("--run-w", Math.round(w) + "px");
  const runMax = () => Math.max(RUN_MIN, innerWidth - (0, shared.$)(".side").offsetWidth - shared.MAIN_MIN - (0, shared.besideW)("run"));
  const ICON_RUN = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M7 4v8a4 4 0 0 0 4 4h8"/><path d="M15 12l4 4-4 4"/></svg>`;
  // Under a run's latest message in the chat: how many replies, and the way in.
  function runMore(e) {
    const r = shared.runs.lastOf.get((0, shared.talkKey)(e));
    const t = r && shared.runs.threads.get(r);
    if (!t) return "";
    const on = shared.runOpen?.root === r;
    return `<button type="button" class="run-more${on ? " on" : ""}" data-run="${(0, shared.esc)(r)}" aria-expanded="${on}">${ICON_RUN}<span>${t.items.length} 条回复</span>${shared.ICON_MORE}</button>`;
  }
  // The chat's buttons follow which run is open, without redrawing the chat.
  const markRunMore = () => {
    for (const b of (0, shared.$$)("#super-thread .run-more")) {
      const on = b.dataset.run === shared.runOpen?.root;
      b.classList.toggle("on", on);
      b.setAttribute("aria-expanded", String(on));
    }
  };
  const runWho = (e) => e.stub ? e.who : e.role === "user" ? "你" : "Collie";
  // runIdx: the history step that opened the run; runShut: one whose run
  // was closed by hand from a later step, so back does not bring it again.
  let runTimer = 0, runSig = "", runIdx = -1, runShut = -1;
  // Open, a run is a step in history of its own: back (a phone's swipe, the
  // browser's button) closes it and stays in the chat. fromHistory: that
  // step is the one being returned to, so none is added.
  function openRun(root, focus = "", fromHistory = false) {
    const t = shared.runs.threads.get(root);
    if (!t) return false;
    const yieldFile = !(0, shared.roomFor)("run", RUN_MIN);
    if (yieldFile) (0, shared.closeFilePane)();
    if (!fromHistory) {
      if (shared.runOpen && history.state?.run) history.replaceState({ ...history.state, run: root, ...(yieldFile && { file: undefined }) }, "");
      else (0, shared.layerStep)({ run: root });
      runIdx = shared.navCur; runShut = -1;
    }
    clearTimeout(runTimer);
    shared.runOpen = { root, anchor: focus || (0, shared.talkKey)(t.latest) };
    setRunW(Math.max(Math.min(shared.store.get("runW", 0) || RUN_W, runMax()), RUN_MIN));
    if (runPane.hidden) { runPane.hidden = false; runSig = ""; runPane.offsetWidth; }
    (0, shared.$)("#app").classList.add("has-run");
    (0, shared.$)("#run-composer")._selectDraft();
    markRunMore();
    renderRun({ focus, bottom: !focus });
    if (!shared.touchMQ.matches) runInput.focus({ preventScroll: true });
    return true;
  }
  // Closing it by hand takes back its step in history.
  function dismissRun() {
    if (shared.runOpen && history.state?.run && shared.navCur === runIdx) { history.back(); return; }
    closeRun();
    runShut = runIdx;
    if (history.state?.run) history.replaceState({ ...history.state, run: undefined }, "");
  }
  // After going back or forward in the chat: the run that step has open.
  function syncRun() {
    let r = history.state?.run;
    if (r && shared.navCur === runShut) { history.replaceState({ ...history.state, run: undefined }, ""); r = ""; }
    if (!r) { closeRun(); return; }
    if (shared.runOpen?.root === r) return;
    // Gone (e.g. reloaded before the chat came in): the step is the chat's.
    if (openRun(r, "", true)) runIdx = shared.navCur;
    else history.replaceState({ ...history.state, run: undefined }, "");
  }
  function closeRun() {
    if (!shared.runOpen) return;
    shared.runOpen = null;
    (0, shared.$)("#app").classList.remove("has-run");
    markRunMore();
    clearTimeout(runTimer);
    runTimer = setTimeout(() => { runPane.hidden = true; runBox.innerHTML = runSig = ""; }, 360);
  }
  // Redrawn with the chat, from what the chat was drawn from.
  function renderRun(o = {}) {
    if (!shared.runOpen) return;
    const root = shared.runs.member.get(shared.runOpen.anchor) || shared.runOpen.root, t = shared.runs.threads.get(root);
    if (!t) { closeRun(); return; }
    if (shared.runOpen.root !== root) { shared.runOpen.root = root; (0, shared.$)("#run-composer")._selectDraft(); markRunMore(); }
    const { allEntries, pinIds, replyOpts, workerLinks } = shared.drawn;
    let html = "", prevKey = "", prevRole = "";
    for (const e of [t.root, ...t.items]) {
      if (e.stub) {
        html += (0, shared.quoteLine)(e);
        prevKey = e.id; prevRole = "";
        continue;
      }
      // Its quote only when it answers something other than the line above.
      const p = t.parentOf(e);
      const quote = p && p !== prevKey ? (0, shared.quoteLine)(e.re, `href="#" data-goto="${(0, shared.esc)(p)}"`) : "";
      const opts = e.role === "collie" && (e.options?.length || e.check) ? replyOpts(e, allEntries.indexOf(e)) : "";
      html += (0, shared.talkHTML)(e, { quote, cont: e.role === "collie" && prevRole === "collie", pinned: !!(e.id && pinIds.has(e.id)), opts, workers: e.role === "collie" ? workerLinks(e) : [] });
      prevKey = (0, shared.talkKey)(e); prevRole = e.role;
    }
    if (html === runSig && !o.focus && !o.bottom) return;
    const atBottom = runBody.scrollHeight - runBody.scrollTop - runBody.clientHeight <= shared.AT_BOTTOM_PX;
    if (html !== runSig) window.collieRichText.replaceThread(runBox, runSig = html);
    (0, shared.$)("#run-title").textContent = (t.root.stub ? (0, shared.plainLine)(t.root.text) : (0, shared.clientPinSummary)(t.root)) || runWho(t.root);
    const hit = o.focus && runBox.querySelector(`.msg[data-id="${CSS.escape(o.focus)}"]`);
    if (hit) {
      runBody.scrollTop = (0, shared.centerTop)(runBody, hit);
      (0, shared.replayClass)(hit, "flash");
    } else if (o.bottom || atBottom) {
      runBody.scrollTop = runBody.scrollHeight;
    }
  }
  document.addEventListener("click", (e) => {
    const b = e.target.closest("#super-thread [data-run]");
    if (b) { e.preventDefault(); shared.runOpen?.root === b.dataset.run ? dismissRun() : openRun(b.dataset.run); }
  });
  runPane.addEventListener("click", (e) => { if (e.target.closest("[data-run-close]")) dismissRun(); });
  // Esc closes what is on top: a file beside it, a list or a dialog goes first.
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || !shared.runOpen || (0, shared.composing)(e) || (0, shared.$)("#app").classList.contains("has-file")) return;
    if (shared.pendingOpen || !(0, shared.$)("#task-panel").hidden || shared.hdrStatus.openId || document.querySelector("dialog[open]")) return;
    dismissRun();
  });
  let runDragW = 0;
  (0, shared.dragGrip)((0, shared.$)("#run-grip"), {
    onStart: runMax,
    onMove: (x, max) => setRunW(runDragW = Math.max(Math.min(innerWidth - (0, shared.besideW)("run") - x, max), RUN_MIN)),
    onEnd: () => shared.store.set("runW", Math.round(runDragW)),
  });
  // Your reply goes on the chosen quote, or the run's latest message.
  (0, shared.bindComposer)((0, shared.$)("#run-composer"), runInput, async (draft, ready, owner, hasFiles) => {
    const t = shared.runOpen && shared.runs.threads.get(shared.runOpen.root);
    if (!t) throw new Error("这串回复已经关上了");
    const picked = owner?.reply;
    if (picked) { owner.reply = null; (0, shared.drawRunReply)(owner); }
    const last = [...t.items].reverse().find((x) => x.id) || t.root;
    const re = picked || { entry: last.id, who: last.stub ? last.who : runWho(last), text: last.text };
    try {
      await (0, shared.sendSuper)(draft, re, ready, hasFiles ? owner.machine || "local" : undefined);
    } catch (err) {
      if (picked) {
        owner.reply ||= picked;
        if ((0, shared.$)("#run-composer")._selectDraft?.() === owner) (0, shared.drawRunReply)(owner);
      }
      throw err;
    }
  }, () => (0, shared.targetNow)().machine, null, null, () => shared.runOpen?.root, (d) => (0, shared.drawRunReply)(d));

  const md = (0, shared.createRenderer)({
    fileLinkAttrs:shared.fileLinkAttrs, filePattern: shared.FILE_RE, imagePattern: shared.IMG_EXT, thumbnailURL: (path, machine) => shared.thumbs.get((0, shared.thumbKey)(path, machine)),
    detectCodeLang:shared.detectCodeLang, highlightCode:shared.highlightCode,
  });

});
