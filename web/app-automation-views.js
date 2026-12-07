collieApp.register(function* (shared) {
  "use strict";
  yield {
    get openWorkbenchInbox() { return openWorkbenchInbox; },
    get closeWorkbenchInbox() { return closeWorkbenchInbox; },
    get openAuto() { return openAuto; },
    get loadAuto() { return loadAuto; },
    get drawAuto() { return drawAuto; },
    get leaderSettingsHTML() { return leaderSettingsHTML; },
    get focusLeaderSettings() { return focusLeaderSettings; },
  };

  let guideDraft = "";
  const leaderLimit = { min: 1, max: 20, default: 6 };

  // topics: whether topics and goals (话题与目标) are on, the group's second switch.
  function leaderSettingsHTML(settings = {}, topics = false) {
    const enabled = settings.experimental_leader_mode === true;
    return `<section class="card set-sec" id="leader-mode-settings" aria-labelledby="leader-settings-title">
      <header><h4 id="leader-settings-title">${shared.ico("settings-2")}实验性功能</h4></header>
      <div class="leader-set-switch"><span id="leader-switch-label">Leader 模式</span>
        <button type="button" id="leader-mode-switch" class="switch" role="switch"
          aria-checked="${enabled}" data-version="${Number(settings.version) || 0}"
          aria-labelledby="leader-switch-label" aria-describedby="leader-syntax" aria-controls="leader-limit-row"></button></div>
      <div id="leader-limit-row" ${enabled ? "" : "hidden"}>
        <label for="leader-max-children"><span id="leader-limit-label">单任务并发上限</span><small id="leader-limit-help">单个 Leader 同时运行的子会话数量，默认 ${leaderLimit.default}。新任务使用保存后的上限。</small></label>
        <input id="leader-max-children" type="number" min="${leaderLimit.min}" max="${leaderLimit.max}" step="1" inputmode="numeric"
          value="${Number(settings.experimental_leader_max_children) || leaderLimit.default}" aria-labelledby="leader-limit-label" aria-describedby="leader-limit-help">
      </div>
      <div id="leader-syntax">
        <p><code>/goal 任务</code> · <code>/loop 任务</code> · <code>/ultracode 任务</code></p>
        <p>可在命令后加 alias，例如 <code>/goal alias 任务</code>。省略时沿用「派活 Agent」，可在任务里指定电脑。</p>
        <p><code>/goal ccx 去 macbook 执行发布验收</code></p>
        <p><code>/goal</code> 围绕目标持续推进，按需派子任务直到验收。</p>
        <p><code>/loop</code> 按周期自动重复执行，Antigravity 自动转为 <code>/schedule</code>。</p>
        <p><code>/ultracode</code> 调用 Claude 原生工作流并行编排并展示进度。</p>
      </div>
      <div class="leader-set-switch topics-set-switch"><span id="topics-switch-label">新版任务浮层与话题</span>
        <button type="button" id="topics-goals-switch" class="switch" role="switch"
          aria-checked="${topics === true}" aria-labelledby="topics-switch-label"></button></div></section>`;
  }

  function focusLeaderSettings() {
    if (!guideDraft) return;
    const section = shared.$("#leader-mode-settings");
    if (!section) return;
    section.classList.add("leader-settings-target");
    section.scrollIntoView({ block: "end", behavior: "instant" });
    section.querySelector("button").focus({ preventScroll: true });
  }

  async function saveSetting(section, toggling) {
    const button = section.querySelector("#leader-mode-switch"), limit = section.querySelector("#leader-max-children");
    if (button.disabled) return;
    const enabled = button.getAttribute("aria-checked") === "true";
    const value = toggling ? Number(limit.defaultValue) : limit.valueAsNumber;
    if (!toggling && (!Number.isInteger(value) || value < leaderLimit.min || value > leaderLimit.max)) {
      shared.toast(`单任务并发上限须为 ${leaderLimit.min} 至 ${leaderLimit.max} 的整数`, "attn");
      limit.value = limit.defaultValue;
      return;
    }
    if (!toggling && value === Number(limit.defaultValue)) return;
    button.disabled = true;
    limit.readOnly = true;
    try {
      const data = await shared.api("/api/super/leader-mode", { body: {
        experimental_leader_mode: toggling ? !enabled : enabled, experimental_leader_max_children: value,
        version: Number(button.dataset.version),
      } });
      shared.invalidateSuperSettings();
      shared.autoData.settings.leader_mode = data;
      button.setAttribute("aria-checked", String(data.experimental_leader_mode));
      button.dataset.version = data.version;
      limit.value = limit.defaultValue = String(data.experimental_leader_max_children ?? value);
      section.querySelector("#leader-limit-row").hidden = !data.experimental_leader_mode;
      section.classList.remove("leader-settings-target");
      shared.toast(toggling ? (data.experimental_leader_mode ? "Leader 模式已开启" : "Leader 模式已关闭") : "单任务并发上限已保存");
      if (guideDraft && data.experimental_leader_mode) {
        const input = shared.$("#super-input");
        if (!input.value.trim()) {
          input.value = guideDraft;
          input.dispatchEvent(new Event("input", { bubbles: true }));
        }
        guideDraft = "";
      }
    } catch (err) {
      limit.value = limit.defaultValue;
      shared.toast(err.message, "attn");
      if (err.status === 409) { shared.invalidateSuperSettings(); shared.loadAuto(); }
    } finally {
      button.disabled = false;
      limit.readOnly = false;
    }
  }

  // A hub setting: Collie's manual and the page follow it without a restart.
  async function saveTopicsSetting(button) {
    if (button.disabled) return;
    button.disabled = true;
    try {
      const cur = (await shared.api("/api/super/settings")).settings;
      const { settings } = await shared.api("/api/super/settings", { body: { settings: { ...cur, topics_goals: button.getAttribute("aria-checked") !== "true" } } });
      shared.invalidateSuperSettings();
      if (shared.autoData.settings?.settings) shared.autoData.settings.settings = settings;
      button.setAttribute("aria-checked", String(settings.topics_goals === true));
      // Off, this page clears at once. On needs the topic list, which comes
      // with the hub's next snapshot, here and on every other device.
      if (settings.topics_goals !== true) {
        shared.sup.topics_goals = false;
        (0, shared.paintTopics)();
        shared.renderTaskPanel();
      }
    } catch (err) {
      shared.toast(err.message, "attn");
    } finally {
      button.disabled = false;
    }
  }

  document.addEventListener("click", async (event) => {
    const button = event.target.closest("button");
    if (!button) return;
    if (button.id === "leader-mode-switch") {
      await saveSetting(button.closest("section"), true);
    } else if (button.id === "topics-goals-switch") {
      await saveTopicsSetting(button);
    } else if (button.dataset.leaderGuide) {
      const entry = shared.chatEntries().find((entry) => entry.id === button.dataset.leaderGuide);
      if (!entry) return;
      guideDraft = entry.text;
      if (location.hash !== "#/auto") location.hash = "#/auto";
      shared.store.set("autoTab", shared.autoTab = "settings");
      if (shared.view === "auto") shared.openAuto();
    }
  });
  document.addEventListener("change", (event) => {
    if (event.target.id === "leader-max-children") return saveSetting(event.target.closest("section"), false);
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && event.target.id === "leader-max-children") event.target.blur();
  });

  function openWorkbenchInbox(restore) {
    const body = (0, shared.$)("#auto-body"), host = (0, shared.$)("#wb-messages");
    if (body._memSig && !shared.memEditing) shared.memParked = { sig: body._memSig, nodes: [...body.childNodes] };
    if (host.hidden) {
      shared.wbInboxChannel = shared.wbMessages.channel;
      shared.wbInboxFilter = "need";
      shared.wbInboxSearchOpen = false;
      shared.inboxQuery = "";
      shared.wbInboxSelectFirst = !shared.inboxCur && !(0, shared.narrow)();
      body._sig = body._dsig = body._memSig = "";
      host.append(body);
      host.hidden = false;
    }
    (0, shared.$)("#wb-main").hidden = true;
    (0, shared.updateWorkbenchInboxHeader)(shared.inboxList.present(shared.autoData.inbox));
    openAuto(restore);
    (0, shared.syncInboxConv)();
  }
  function closeWorkbenchInbox() {
    clearInterval(shared.autoTimer);
    shared.inboxJumpBack = null;
    shared.wbInboxSelectFirst = false;
    if (shared.inboxPreviewSelection) (0, shared.closeInboxConv)(true, false);
    (0, shared.resetInboxReads)();
    shared.inboxLark.close();
    shared.inboxSearchRequest?.abort();
    clearTimeout(shared.inboxSearchTimer);
    shared.inboxSearchTimer = null;
    const body = (0, shared.$)("#auto-body");
    body._sig = body._dsig = body._place = "";
    body._inboxSearchSig = null;
    window.collieInboxDocs?.release(body.querySelector(".doc-card"));
    body.replaceChildren();
    (0, shared.$)("#v-auto").append(body);
    (0, shared.$)("#wb-messages").hidden = true;
    (0, shared.$)("#wb-main").hidden = false;
    (0, shared.$)("#v-wb").classList.remove("inbox-detail-open");
  }

  // Warm the other tabs when opening automation outside the inbox.
  function openAuto(restore = null, all = false) {
    const body = (0, shared.$)("#auto-body");
    const link = (0, shared.inboxLink)(shared.current || "", { extension: true }), embedded = (0, shared.workbenchInbox)();
    if (link && !shared.activeInboxLink) (0, shared.openInboxLink)(link);
    const tab = (0, shared.shownAutoTab)();
    if (shared.botWizard && !(0, shared.botSettingsOpen)()) (0, shared.closeBotWizard)();
    // The memory tab's nodes are kept while another tab is open: parsing
    // them again is the slowest part of a switch.
    if (body._memSig && !shared.memEditing) shared.memParked = { sig: body._memSig, nodes: [...body.childNodes] };
    shared.memEditing = false;
    body._memSig = ""; body._sig = "";
    if (!embedded) (0, shared.markTab)("#auto-tabs", shared.autoTab);
    (0, shared.syncInboxChrome)();
    clearInterval(shared.autoTimer);
    const sources = (0, shared.autoSources)(tab, (0, shared.hooksSub)()), cached = shared.autoData[sources[0]];
    const missingFile = tab === "memory" && shared.memReveal && !cached?.files?.some((file) => file.name === shared.memReveal);
    const have = missingFile ? null : cached;
    if (tab !== "inbox" || !have) window.collieInboxDocs?.release(body.querySelector(".doc-card"));
    if (tab === "memory" && have && shared.memParked?.sig === (0, shared.memSig)(have)) {
      body.replaceChildren(...shared.memParked.nodes);
      body._memSig = shared.memParked.sig;
      if (restore) (0, shared.restoreSimpleScroll)(body, restore);
      (0, shared.revealMem)();
    } else if (have || tab === "hooks") drawAuto(have, restore);
    else body.innerHTML = `<div class="card" aria-busy="true"><div class="skel-status" role="status"><span class="spinner small" aria-hidden="true"></span><span>正在读取…</span></div></div>`;
    const loaded = loadAuto(have ? null : restore);
    if (all && tab !== "inbox") {
      for (const k of new Set(Object.values(shared.AUTO_API))) if (!sources.includes(k)) (0, shared.fetchAuto)(k).catch(() => {});
      if (shared.autoData.memory) (window.requestIdleCallback || setTimeout)(() => (0, shared.memHTML)(shared.autoData.memory));
    }
    if (tab === "inbox" || tab === "events" || tab === "hooks") shared.autoTimer = setInterval(() => loadAuto(), tab === "hooks" ? 3000 : 4000);
    // Events may reference an extension with no inbox conversation.
    const logoTab = () => embedded ? (0, shared.workbenchInbox)() : shared.view === "auto" && ((0, shared.inboxOpen)() || shared.autoTab === "events");
    const logosLoaded = () => shared.autoData.ext || ((0, shared.shownAutoTab)() === "inbox" && shared.autoData.inbox?.icon_urls);
    if (logoTab() && !logosLoaded()) loaded.then(() => {
      const source = shared.AUTO_API[(0, shared.shownAutoTab)()];
      if (!logoTab() || logosLoaded() || shared.autoErr[source] || !shared.autoData[source]) return;
      (0, shared.fetchAuto)("ext").then(() => {
        if (!logoTab() || shared.AUTO_API[(0, shared.shownAutoTab)()] !== source || shared.autoErr[source] || !shared.autoData[source]) return;
        (0, shared.$)("#auto-body")._sig = "";
        drawAuto(shared.autoData[source], null, true);
      }, (err) => console.debug("loading extension icons:", err.message));
    });
    if (tab === "memory") shared.autoTimer = setInterval(() => { if (!shared.memEditing) loadAuto(); }, 5000);
  }

  async function loadAuto(restore = null) {
    const tab = (0, shared.shownAutoTab)(), sub = (0, shared.hooksSub)(), embedded = (0, shared.workbenchInbox)();
    const sources = (0, shared.autoSources)(tab, sub);
    // A sign-in can still be waiting for its extension even on another 接入 page.
    if (tab === "hooks" && shared.extLogin?.waiting && !sources.includes("ext")) sources.push("ext");
    const stillOpen = () => embedded ? (0, shared.workbenchInbox)() && !(0, shared.$)("#wb-messages").hidden : shared.view === "auto" && (0, shared.shownAutoTab)() === tab
      && (0, shared.hooksSub)() === sub;
    const redrawHooks = (rest = null) => {
      if (!stillOpen()) return;
      (0, shared.resumeLogin)();
      if ((0, shared.$)("#auto-body .ext-config.dirty, #auto-body [data-bot-profile].dirty, #auto-body [data-bot-agent].dirty, #auto-body [data-ext-proxy]:focus, #auto-body .lark-bot-runtime.dirty") ||
          (shared.botWizard && (0, shared.$)("#imgedit[open]"))) return;
      drawAuto(shared.autoData[sources[0]], rest);
    };
    if (tab === "hooks" && !sub && !shared.autoData.markets && !shared.autoInflight.markets) {
      (0, shared.fetchAuto)("markets").catch(() => {}).finally(() => redrawHooks());
    }
    try {
      const requests = sources.map((src, i) => {
        const request = (0, shared.fetchAuto)(src);
        if (tab === "hooks") {
          return request.catch(() => shared.autoData[src]).finally(() => redrawHooks());
        }
        return i > 0 ? request.catch(() => shared.autoData[src]) : request;
      });
      if (tab === "inbox") {
        if (shared.inboxCur) (0, shared.loadConv)().then(() => {
          if (stillOpen()) drawAuto(shared.autoData.inbox, null, true, true);
        });
        if (!(0, shared.showGitHubInbox)() && !shared.inboxSearchTimer && !shared.inboxSearchRequest) (0, shared.refreshInboxSearch)();
      }
      if (tab === "timers") (0, shared.fetchAuto)("inbox").then(() => {
        if (stillOpen()) (0, shared.updateTimerChannels)();
      }, (err) => console.debug("loading timer channels:", err.message));
      const [r] = await Promise.all(requests);
      if (!stillOpen()) return;
      if (tab === "hooks") {
        redrawHooks(restore);
        return;
      }
      drawAuto(tab === "inbox" ? shared.autoData.inbox : r, restore, true);
      if (tab === "inbox") {
        shared.inboxList.retrySeen(shared.inboxCur);
        (0, shared.scheduleInboxReads)();
      }
      if (tab === "timers") (0, shared.updateTimerChannels)();
      if (tab === "settings") (0, shared.api)("/api/super/lark?fresh").then((l) => { shared.autoData.lark = l; showLarkWho(); }).catch(() => {});
    } catch (err) {
      if (stillOpen()) {
        const body = (0, shared.$)("#auto-body");
        body._sig = body._dsig = body._whSig = body._memSig = "";
        window.collieInboxDocs?.release(body.querySelector(".doc-card"));
        body.innerHTML = `<div class="card"><div class="skel-err"><p class="ext-warn bad">${(0, shared.esc)(err.message)}</p><button type="button" class="btn small" data-auto-retry="${(0, shared.esc)(sources[0])}">重试</button></div></div>`;
      }
    }
  }
  function showLarkWho() {
    const el = (0, shared.$)("#lark-who"), l = shared.autoData.lark;
    if (el && l) el.textContent = l.ready ? `发给 ${l.who || "lark-cli 登录的人"}（以机器人身份）` : `${l.problem}，所以不会发`;
  }

  // drawAuto shows r in the open tab, keeping the scroll and which folds are
  // open. Tabs with forms are left alone when the answer hasn't changed.
  function revealInboxChannel(body) {
    for (const on of body.querySelectorAll(".inbox-chs .on")) {
      const row = on.parentElement;
      if (row.scrollWidth > row.clientWidth) row.scrollLeft = Math.max(0, on.offsetLeft - row.offsetLeft - 8);
    }
  }

  function drawAuto(r, restore = null, fromPoll = false, inboxDetailOnly = false, keepInboxAnchor = false) {
    const body = (0, shared.$)("#auto-body"), tab = (0, shared.shownAutoTab)();
    if (tab === "inbox" && !(0, shared.inboxOpen)()) return;
    const keepTop = !restore && body.clientHeight > 0 ? { scrollTop: body.scrollTop, atBottom: body.scrollHeight - body.scrollTop - body.clientHeight <= shared.AT_BOTTOM_PX } : null;
    const applyAfter = () => {
      if (restore) (0, shared.restoreSimpleScroll)(body, restore);
      else if (keepTop && !keepTop.atBottom) { (0, shared.markProgrammaticScroll)(); body.scrollTop = keepTop.scrollTop; }
    };
    if (tab === "events") {
      const lark = r.lark_threads || {};
      const links = new Map(shared.eventsSub === "threads" ? (r.threads || []).filter((th) => Object.hasOwn(lark, th.id)).map((th) => [
        th.id, (th.subscribers || []).map((name) => (0, shared.workerHref)(shared.sup.workers.find((w) => w.name === name) || { name, created_at: th.last_at })),
      ]) : []);
      const sig = JSON.stringify([r, shared.eventsSub, shared.larkThreadOpen, [...links], (shared.autoData.inbox?.convs || []).filter((c) => c.ext === "wechat").map((c) => [c.id, c.name])]);
      if (sig === body._sig) { if (restore) (0, shared.restoreSimpleScroll)(body, restore); return; }
      body._sig = sig;
      const seg = `<div class="seg events-seg">${[["events", "事件"], ["threads", "线程"]].map(([k, l]) => `<button type="button" data-events-sub="${k}" class="${shared.eventsSub === k ? "on" : ""}">${l}</button>`).join("")}</div>`;
      const focused = document.activeElement;
      const thread = focused?.closest("[data-thread-row]")?.dataset.threadRow;
      const focusedLink = focused?.getAttribute("href");
      const focusedButton = focused?.matches("[data-thread-delete]") ? "[data-thread-delete]" : ".lark-thread-toggle";
      body.innerHTML = seg + (shared.eventsSub === "threads" ? (0, shared.threadsHTML)(r.threads || [], r.counts || {}, lark, links) : (0, shared.inboxHTML)(r.triggers || []));
      applyAfter();
      if (thread) {
        const row = body.querySelector(`[data-thread-row="${CSS.escape(thread)}"]`);
        const selector = focusedLink ? `a[href="${CSS.escape(focusedLink)}"]` : focusedButton;
        row?.querySelector(selector)?.focus({ preventScroll: true });
      }
    } else if (tab === "inbox") {
      if ((0, shared.workbenchInbox)()) {
        const shown = shared.inboxList.present(r);
        shared.wbInboxFilter = shared.wbMessages.filterFor(shown, shared.wbInboxFilter, shared.wbInboxChannel);
        (0, shared.updateWorkbenchInboxHeader)(shown);
        shared.workbench.refreshInboxCount();
        (0, shared.selectWorkbenchInboxFirst)(shown);
      }
      const channel = (0, shared.selectedInboxChannel)(), sub = (0, shared.selectedInboxFilter)(channel);
      if ((0, shared.showGitHubInbox)() && r?.channels?.github) {
        body._sig = body._dsig = "";
        window.collieInboxDocs?.release(body.querySelector(".doc-card"));
        const channels = collieExt.githubChannels(r, shared.inboxHelpOpen, (0, shared.workbenchInbox)());
        if (shared.githubInbox.draw(r.channels.github, channels, fromPoll)) revealInboxChannel(body);
        shared.inboxFilters.mount();
        (0, shared.syncInboxChrome)();
        return;
      }
      r = shared.inboxList.present(r);
      (0, shared.syncInboxChrome)();
      // Do not clobber active typing in the search bar or bottom composer on background poll.
      const active = document.activeElement;
      const typingSearch = active?.matches?.("[data-inbox-search]");
      const typingDock = fromPoll && active?.matches?.("[data-conv-input], [data-conv-draft-text], [data-doc-input]");
      const interactingCard = !!(active?.closest?.(".im-card") || shared.pickOpen?.closest?.(".im-card"));
      const attachInInbox = !!(shared.attachOpen && (0, shared.$)("#inbox-detail")?.contains(shared.attachOpen.btn));
      const uploadingInbox = !!(shared.inboxCur && (0, shared.selectInboxFiles)().files.some((f) => !f.path && !f.err));
      const lockDock = typingDock || interactingCard || attachInInbox || uploadingInbox || shared.inboxLark.interacting();
      const dOpts = (0, shared.inboxDetailOpts)();
      if (lockDock && keepInboxAnchor && body._conv === shared.inboxCur && !dOpts.older?.loading) {
        // Finish the loading indicator while leaving the focused card or composer mounted.
        const busy = body.querySelector(".conv-msgs [data-inbox-older][aria-busy=true]");
        if (busy) {
          const topicFeed = busy.closest(".lark-topic-feed");
          busy.parentElement.outerHTML = collieExt.inboxHistoryHTML(dOpts.older, topicFeed);
        }
      }
      const sig = JSON.stringify([r, channel, sub, shared.inboxQuery, shared.inboxHelpOpen]);
      const dsig = JSON.stringify([shared.inboxCur, shared.inboxDetail, r?.trigger, dOpts]);
      if (typingSearch && sig !== (body._inboxSearchSig ?? body._sig) && !shared.inboxList.tracking()) {
        (0, shared.drawInboxSearchRows)(r, true);
        body._inboxSearchSig = sig;
      }
      const redrawList = !inboxDetailOnly && (sig !== body._sig || body._inboxSearchSig != null) && !typingSearch && !lockDock && !shared.inboxList.tracking() && !shared.inboxFilters.dragging();
      const detailToRedraw = dsig !== body._dsig && !lockDock && (0, shared.$)("#inbox-detail");
      if (!redrawList && !detailToRedraw) { if (restore) (0, shared.restoreSimpleScroll)(body, restore); return; }
      const msgs = shared.inboxCur === body._conv ? body.querySelector(".conv-msgs") : null;
      const previousScroll = {
        atBottom: msgs && !keepInboxAnchor && (0, shared.inboxBottomDistance)(msgs) <= 48,
        position: (0, shared.captureInboxMessagePosition)(msgs),
        keepAnchor: keepInboxAnchor,
      };
      if (redrawList) {
        // The list keeps its place while it shows the same channel, filter and query.
        const place = JSON.stringify([channel, sub, shared.inboxQuery]);
        const listTop = body._place === place ? body.querySelector(".inbox-list")?.scrollTop || 0 : 0;
        const focusedRow = active?.closest(".inbox-row");
        const focusedAction = active?.dataset.inboxRowAct;
        const neighbor = focusedRow?.parentElement.nextElementSibling || focusedRow?.parentElement.previousElementSibling;
        body._sig = sig; body._inboxSearchSig = null; body._place = place;
        const listHTML = collieExt.inboxHTML(r, shared.inboxCur, shared.inboxDetail, channel, sub, {
          query: shared.inboxQuery, matches: shared.inboxSearchMatches, helpOpen: shared.inboxHelpOpen, detailOpts: dOpts, workbench: (0, shared.workbenchInbox)(),
        });
        const filterPosition = shared.inboxFilters.capture();
        if (!collieInboxHistory.patchList(body, listHTML)) body._dsig = dsig;
        shared.inboxFilters.mount(filterPosition);
        const list = body.querySelector(".inbox-list");
        if (list) list.scrollTop = listTop;
        if (focusedRow) {
          const findRow = (id) => list?.querySelector(`[data-conv="${CSS.escape(id)}"]`);
          const row = findRow(focusedRow.dataset.conv);
          const next = neighbor?.querySelector(".inbox-row");
          const target = row?.querySelector(`[data-inbox-row-act="${focusedAction}"]`) || row?.querySelector(".inbox-open")
            || (next && findRow(next.dataset.conv)?.querySelector(".inbox-open")) || body.querySelector(".inbox-chip.on, .inbox-ch.on");
          target?.focus({ preventScroll: true });
        }
        revealInboxChannel(body);
      } else {
        // Selecting a row only changes the selection and detail. Keep the list
        // nodes so opening a conversation does not reparse every other row.
        body.querySelector(".inbox-split")?.classList.toggle("has-cur", !!shared.inboxCur);
        const selected = body.querySelector(".inbox-row.sel");
        if (selected?.dataset.conv !== shared.inboxCur) {
          selected?.classList.remove("sel");
          body.querySelector(`#inbox-rows [data-conv="${CSS.escape(shared.inboxCur)}"]`)?.classList.add("sel");
        }
      }
      if (detailToRedraw?.isConnected) {
        collieInboxHistory.patchDetail(detailToRedraw, collieExt.detailHTML(shared.inboxCur, shared.inboxDetail, r?.trigger, dOpts), body._conv === shared.inboxCur);
        body._dsig = dsig;
      }
      body._conv = shared.inboxCur;
      const m2 = body.querySelector(".conv-msgs");
      if (m2) {
        (0, shared.placeInboxMessages)(m2, dOpts, previousScroll);
        (0, shared.restoreInboxTopicFocus)(m2);
        (0, shared.bindConvMsgs)();
        if (msgs === m2 && active?.hasAttribute("data-conv-jump-bottom") && !active.isConnected) {
          (0, shared.syncConvJumps)();
          m2.parentElement.querySelector("[data-conv-jump-bottom]:not([hidden])")?.focus({ preventScroll: true });
        }
      }
      (0, shared.bindInboxComposer)();
      (0, shared.scheduleInboxReads)();
      (0, shared.syncInboxDraftProgress)();
      applyAfter();
    } else if (tab === "hooks") {
      // 接入 is a list of extensions with the webhooks under it, as before;
      // each extension, the shared settings and the marketplaces have a page
      // of their own (#/auto/hooks/…). A page with something typed in, or a
      // picker open, is left alone.
      const sub = (0, shared.hooksSub)();
      const newPage = body._sub !== sub;
      if (!newPage && (body.querySelector("input:focus, textarea:focus, select:focus, [data-bot-agent].dirty") || shared.botWizard && (0, shared.$)("#imgedit[open]"))) { if (restore) (0, shared.restoreSimpleScroll)(body, restore); return; }
      const ext = shared.autoData.ext, match = /^ext\/lark-bot(?:\/([\w-]+))?$/.exec(sub);
      const id = match ? "lark-bot" : sub.startsWith("ext/") ? decodeURIComponent(sub.slice(4)) : "";
      const v = (ext?.extensions || []).find((entry) => entry.manifest.id === id);
      const bot = match && (v?.status?.bots?.find((b) => b.id === match[1]) || v?.status?.bots?.[0]);
      const personalView = match && (ext?.extensions || []).find((entry) => entry.manifest.id === "larkx");
      const hState = {
        botID: match?.[1] || "",
        botWizard: match ? shared.botWizard : null,
        personal: bot ? { [bot.id]: shared.botPersonal.get(bot.id)?.data } : null,
        botAgentHTML: bot ? () => (0, shared.botAgentHTML)(bot, v) : null,
        personalAvailable: !!(personalView?.setting.enabled && personalView.proc?.state === "running" && personalView.status?.state === "ok"
          && personalView.status.account_id && personalView.manifest.contributes?.connector?.capabilities?.includes("bot_dm_text")),
        extLoading: !ext && !shared.autoErr.ext,
        extErr: shared.autoErr.ext || "",
        marketsLoading: !shared.autoData.markets && !shared.autoErr.markets,
        marketsErr: shared.autoErr.markets || "",
        settingsErr: shared.autoErr.settings || "",
      };
      if (!sub) {
        // The list redraws as extensions change; the webhook forms only
        // when their settings do, so rows added and not yet saved stay.
        if (newPage || !(0, shared.$)("#hooks-top")) { body.innerHTML = `<div id="hooks-top"></div><div id="hooks-wh"></div>`; body._sig = body._whSig = ""; }
        const sig = JSON.stringify([shared.autoData.ext, shared.autoData.inbox, shared.autoData.markets, hState.extErr, hState.marketsErr]);
        const whSig = JSON.stringify([r || null, hState.settingsErr]);
        if (sig !== body._sig) { body._sig = sig; (0, shared.$)("#hooks-top").innerHTML = collieExt.hooksList(ext, shared.autoData.inbox, shared.autoData.markets, hState); }
        if (whSig !== body._whSig) {
          body._whSig = whSig;
          (0, shared.$)("#hooks-wh").innerHTML = `<h3 class="hooks-h">Webhook 与来源策略</h3>` + (r
            ? (0, shared.hooksHTML)(r)
            : hState.settingsErr
              ? `<div class="card"><div class="skel-err"><p class="ext-warn bad">读取配置失败：${(0, shared.esc)(hState.settingsErr)}</p><button type="button" class="btn small" data-auto-retry="settings">重试</button></div></div>`
              : `<div class="card" aria-busy="true"><div class="skel-status" role="status"><span class="spinner small" aria-hidden="true"></span><span>正在读取 Webhook 与策略…</span></div></div>`);
        }
      } else {
        if (id && shared.signupAvatar?.id === id) hState.signupAvatarPreview = shared.signupAvatar.preview;
        if (bot && (!(0, shared.narrow)() || match[1]) && v.setting.enabled && v.proc?.state === "running" && bot.state === "ok") (0, shared.refreshBotPersonal)(bot.id);
        if (bot?.binding?.id && (!(0, shared.narrow)() || match[1]) && bot.state === "ok") (0, shared.refreshBotAgent)(bot);
        const data = id ? [ext, shared.autoData.inbox, shared.extLogin, hState.extErr, hState.signupAvatarPreview, hState.botID, hState.botWizard, hState.personal, bot && shared.botAgents.get(bot.id)?.data]
          : sub === "reply" ? [ext?.trigger, ext?.default_trigger, ext?.footer, ext?.default_footer, !!ext, hState.extErr]
          : sub === "markets" ? [shared.autoData.markets, hState.marketsErr, (ext?.extensions || []).map((v) => [v.manifest.id, v.manifest.icon_url])]
          : sub === "webhooks" ? [r || null, hState.settingsErr]
          : [ext, shared.autoData.inbox, shared.autoData.markets, hState.extErr, hState.marketsErr];
        const sig = JSON.stringify([sub, data]);
        if (sig === body._sig && !newPage) { if (restore) (0, shared.restoreSimpleScroll)(body, restore); return; }
        body._sig = sig;
        const folds = match && !newPage ? new Set([...body.querySelectorAll("[data-bot-section][open]")].map((d) => d.dataset.botSection)) : null;
        body.innerHTML = id ? collieExt.extPage(v, ext, shared.extLogin, shared.autoData.inbox, hState)
          : sub === "reply" ? collieExt.replyPage(ext, hState)
          : sub === "markets" ? collieExt.marketsHTML(shared.autoData.markets, { loading: hState.marketsLoading, error: hState.marketsErr })
          : sub === "webhooks" ? collieExt.pageHead("Webhook 与来源策略") + (r ? (0, shared.hooksHTML)(r) : hState.settingsErr ? `<div class="card"><div class="skel-err"><p class="ext-warn bad">${(0, shared.esc)(hState.settingsErr)}</p><button type="button" class="btn small" data-auto-retry="settings">重试</button></div></div>` : `<div class="card" aria-busy="true"><div class="skel-status" role="status"><span class="spinner small" aria-hidden="true"></span><span>正在读取…</span></div></div>`)
          : collieExt.hooksList(ext, shared.autoData.inbox, shared.autoData.markets, hState);
        if (folds) body.querySelectorAll("[data-bot-section]").forEach((d) => { d.open = folds.has(d.dataset.botSection); });
        body.querySelector(".lark-bot-wizard")?.showModal();
        const agentForm = body.querySelector("[data-bot-agent]");
        if (agentForm) (0, shared.bindAgentSettings)(agentForm, "worker");
        if (match && newPage && (0, shared.narrow)() && match[1]) body.querySelector(".lark-bot-back")?.focus({ preventScroll: true });
      }
      body._sub = sub;
      if (newPage) { (0, shared.markProgrammaticScroll)(); body.scrollTop = 0; requestAnimationFrame(() => { body.scrollTop = 0; }); } else if (restore) (0, shared.restoreSimpleScroll)(body, restore);
    } else if (tab === "memory") {
      if (shared.memEditing) return;
      const sig = (0, shared.memSig)(r);
      if (sig !== body._memSig) {
        const open = new Set([...body.querySelectorAll("details[open]")].map((d) => d.dataset.path || d.querySelector("summary")?.textContent));
        const first = !body._memSig;
        body._memSig = sig; body.innerHTML = (0, shared.memHTML)(r, sig);
        if (!first) body.querySelectorAll("details").forEach((d) => d.open = open.has(d.dataset.path || d.querySelector("summary")?.textContent));
        applyAfter();
      } else if (restore) {
        (0, shared.restoreSimpleScroll)(body, restore);
      }
      (0, shared.revealMem)(fromPoll);
    } else {
      const sig = JSON.stringify(r);
      if (sig === body._sig) { if (restore) (0, shared.restoreSimpleScroll)(body, restore); return; }
      body._sig = sig;
      if (tab === "timers") {
        if (fromPoll && shared.timerEditing) return;
        const endedOpen = !!body.querySelector("details[data-ended-timers][open]");
        body.innerHTML = (0, shared.timersHTML)(r.timers || []);
        if (endedOpen) { const d = body.querySelector("details[data-ended-timers]"); if (d) d.open = true; }
      } else {
        body.innerHTML = (0, shared.settingsHTML)(r);
        const form = (0, shared.$)("#settings-form", body);
        setTimeout(() => { if (form.isConnected) (0, shared.bindSettings)(form, r.settings); });
        showLarkWho();
      }
      applyAfter();
      if (tab === "settings") focusLeaderSettings();
    }
  }

});
