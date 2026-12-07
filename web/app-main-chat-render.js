collieApp.register(function* (shared) {
  "use strict";
  yield {
    get renderSuper() { return renderSuper; },
    get approvalMarkHTML() { return approvalMarkHTML; },
  };

  function replyOptsIn(allEntries, optWrite = null) {
    const DELEGATE_LABEL = "交给 Collie";
    const DELEGATE_OPT_DUP_RE = /(?:交给\s*collie|就决定交给你了|决定交给你|全权交给你|交给你(?:了|吧|办|来定|决定|来决定|判断|来判断|处理|安排|拿主意|看着办|定)|^(?:那|好|行|直接|还是)?交给你$|你来定|由你(?:来定|定|决定|来决定|判断|拿主意|做主|来做主)|你看着办|你看着定|看着办|你来判断|你判断|你来决定|你决定|你拿主意|你拍板|你来做主|你做主|都?听你的|听你安排|随你(?:定|决定|便)?|\b(?:you\s+(?:decide|choose|pick|handle\s+it|make\s+the\s+call)|your\s+(?:call|choice|judgment|discretion)|up\s+to\s+you|leave\s+it\s+to\s+you|dealer'?s\s+choice|whatever\s+you\s+(?:think|prefer|recommend))\b)/i;
    const normalizeOpt = (raw) => String(raw || "")
      .replace(/[*_`~]/g, "")
      .trim()
      .replace(/^[「『"'\[\(（【]+|[」』"'\])）】.。!！?？:：;；…~～]+$/g, "")
      .replace(/\s+/g, " ")
      .trim()
      .toLowerCase();
    const PAW_SVG = '<svg class="reply-delegate-paw" viewBox="0 0 24 24" aria-hidden="true"><g transform="rotate(-16 12 12)"><ellipse cx="4.1" cy="11.5" rx="2.1" ry="2.55" transform="rotate(-16 4.1 11.5)"/><ellipse cx="8.7" cy="6.2" rx="2.1" ry="2.65" transform="rotate(-6 8.7 6.2)"/><ellipse cx="15.3" cy="6.2" rx="2.1" ry="2.65" transform="rotate(6 15.3 6.2)"/><ellipse cx="19.9" cy="11.5" rx="2.1" ry="2.55" transform="rotate(16 19.9 11.5)"/><path d="M12 11.5c2.6 0 5.3 2.4 5.6 5.1.25 2.1-1.25 3.6-3.4 3.6h-4.4c-2.15 0-3.65-1.5-3.4-3.6.3-2.7 3-5.1 5.6-5.1Z"/></g></svg>';
    const PEN_SVG = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 20h4L19 9a2.8 2.8 0 0 0-4-4L4 16z"/><path d="M13.5 6.5l4 4"/></svg>';
    const pendById = new Map((0, shared.activePending)().map((p) => [p.id, p]));
    const entryPending = (idx, id, options) => {
      if (!id) return false;
      if (shared.sup.hasPending) return pendById.has(id);
      if (shared.dismissedLocal.has(id)) return false;
      return !allEntries.slice(idx + 1).some((next) => shared.answersPending(next, id, options));
    };
    const replyOpts = (e, idx, scope = "main") => {
      const opts = Array.isArray(e.options) ? e.options.filter((o) => typeof o === "string" && o.trim()) : [];
      if (opts.length) {
        if (!entryPending(idx, e.id, opts)) return "";
        const requireChoice = e.tone === "leader-decision" || !!pendById.get(e.id)?.require_choice;
        const open = !requireChoice && optWrite?.entry === e.id && optWrite?.scope === scope;
        const writeBtn = requireChoice ? "" : `<button type="button" class="reply-opt-write" data-opt-write="${(0, shared.esc)(e.id)}" aria-expanded="${open}">${PEN_SVG}<span>自己写</span></button>`;
        const delegateBtn = requireChoice || opts.length < 2 || opts.some((o) => DELEGATE_OPT_DUP_RE.test(normalizeOpt(o))) ? ""
          : `<button type="button" class="reply-opt reply-opt-delegate" data-opt="${DELEGATE_LABEL}" data-delegate="1">${PAW_SVG}<span>${DELEGATE_LABEL}</span></button>`;
        let out = `<div class="reply-opts" data-entry="${(0, shared.esc)(e.id)}">${opts.map((o) =>
          `<button type="button" class="reply-opt" data-opt="${(0, shared.esc)(o)}">${(0, shared.esc)(o)}</button>`).join("")}${writeBtn}${delegateBtn}</div>`;
        if (open) {
          out += `<div class="reply-write" data-entry="${(0, shared.esc)(e.id)}"><textarea rows="2" placeholder="回复这条…" aria-label="自己写"></textarea><div class="rw-bar"><button type="button" class="btn small ghost" data-opt-cancel>取消</button><button type="button" class="btn small primary" data-opt-send disabled>发送</button></div></div>`;
        }
        return out;
      }
      if (e.check && entryPending(idx, e.id, opts)) {
        return `<div class="reply-opts reply-check" data-entry="${(0, shared.esc)(e.id)}"><button type="button" class="reply-ack" data-ack="${(0, shared.esc)(e.id)}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>已看</button></div>`;
      }
      return "";
    };
    return replyOpts;
  }
  function renderSuper(opts) {
    renderSuperMain(opts);
    (0, shared.renderRun)();
    (0, shared.paintTopics)();
  }
  function routerRecoveryActions(problem = false) {
    return `<div class="router-recovery-actions">
      ${problem ? `<button type="button" class="btn small ghost" data-act="router-restart">重试启动</button>
      <button type="button" class="btn small ghost" data-router-picker="recovery">换 Agent 重试</button>
      <button type="button" class="btn small ghost" data-act="router-open">查看终端</button>` : ""}
      <button type="button" class="btn small ghost" data-router-devices>检查设备</button>
      <button type="button" class="btn small ghost" data-router-settings>Agent 设置</button>
    </div>`;
  }
  function renderRouterOnboarding(r) {
    if (r.alive || r.problem) return "";
    return `<section class="router-onboarding" aria-label="选择 Agent 启动">
      <button type="button" class="btn" data-router-picker="start">选择 Agent 启动</button>
      ${routerRecoveryActions()}
    </section>`;
  }
  function renderRouterError(problem) {
    return `<div class="event error"><span class="dot failed"></span><span></span>
      <div>${(0, shared.esc)(problem)}${routerRecoveryActions(true)}</div></div>`;
  }
  const crewStrip = (0, shared.$)("#crew");
  function syncCrewOverflow() {
    const { clientWidth, scrollWidth, scrollLeft } = crewStrip;
    crewStrip.toggleAttribute("data-more", clientWidth > 0 && scrollWidth - clientWidth - scrollLeft > 1);
  }
  crewStrip.addEventListener("scroll", syncCrewOverflow, { passive: true });
  if (typeof ResizeObserver === "function") new ResizeObserver(syncCrewOverflow).observe(crewStrip);
  document.fonts?.ready.then(syncCrewOverflow);
  function renderSuperMain(opts) {
    if (shared.holdChatQuoteRender(opts)) return;
    const force = opts === true || !!opts?.force;
    const forceBottom = !!opts?.scrollBottom;
    if (forceBottom) (0, shared.leaveHistory)();
    const restore = opts?.restore || null;
    const box = (0, shared.$)("#super-thread"), wk = (0, shared.$)("#super-working"), crew = crewStrip;
    const scroller = box.parentElement;
    const holdRestore = !forceBottom && (restore || (shared.activeCollieRestore && performance.now() < shared.activeCollieRestore.until ? shared.activeCollieRestore : null));
    const distBefore = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    const unread = shared.superRead.unread;
    const atBottom = forceBottom || (holdRestore ? !!holdRestore.atBottom :
      !opts?.preserve && !shared.readingHistory && !unread && distBefore <= shared.AT_BOTTOM_PX);
    const jumping = shared.flashEntry.until > Date.now();
    const liveAnchor = !atBottom && !holdRestore && !jumping && !shared.olderBusy ? (0, shared.captureCollieAnchor)(scroller, opts?.preserve) : null;
    const prevScrollTop = scroller.scrollTop;
    const wasWorking = !wk.hidden, prevBusy = wasWorking ? wk.textContent : "", prevCrew = crew.innerHTML;
    const r = shared.sup.router || {};
    (0, shared.$)("#router-kind").textContent = shared.KIND_LABEL[r.kind] || r.kind || "";
    (0, shared.$)('[data-router-picker="switch"]').disabled = !!r.handover;
    // Where it runs, once there is more than one computer to run on.
    const where = (0, shared.$)("#router-where"), on = (shared.state.machines || []).length > 1 ? (0, shared.machineName)(r.machine) : "";
    const tags = [on, r.alias && "alias " + r.alias].filter(Boolean), whereText = tags.join("|");
    if (where._key !== whereText) {
      where._key = whereText;
      where.hidden = !whereText;
      where.innerHTML = tags.map((t) => `<span class="kind">${(0, shared.esc)(t)}</span>`).join("");
      where.title = whereText ? `Collie 自己${[on && "跑在 " + on + " 上", r.alias && "用 alias " + r.alias + " 启动"].filter(Boolean).join("，")}（自动化 → 设置 → Collie 自己）` : "";
    }
    const st = (0, shared.$)("#router-status");
    const background = shared.quietRouterBackground(r);
    st.className = "status " + (0, shared.collieDot)(r.status);
    st.innerHTML = `<span class="dot ${(0, shared.esc)((0, shared.collieDot)(r.status))}"></span>${(0, shared.esc)(r.switch_to ? "等待交接" : r.replied && !background ? "在收尾" : (0, shared.collieStatus)(r.status, background))}`;
    // While Collie is busy, say so where the answer will appear, as the
    // other agents' sessions do; the header keeps the resting states.
    const busy = r.replied || background || (shared.sup.quiet_chat && r.status === "dreaming") ? null : { working: "Collie 在想…", compacting: "Collie 正在压缩上下文…", starting: "Collie 正在醒来…", blocked: "Collie 在等你在电脑上确认", dreaming: "Collie 在做梦，整理完记忆会自己醒来" }[r.status];
    st.hidden = !!busy;
    if (busy) {
      // In Collie's own column, where its next message will appear.
      wk.className = "working-row say " + (r.status === "working" ? "working" : (0, shared.collieDot)(r.status));
      if (busy !== prevBusy) wk.innerHTML = `<span class="avatar"><img src="/icon.svg" alt=""></span><span class="wk-t">${(0, shared.esc)(busy)}</span>`;
    }
    wk.hidden = !busy;
    const active = shared.sup.workers.filter((w) => !w.ended);
    (0, shared.$)("#router-queue").textContent = (0, shared.routerQueueSummary)(active);
    const cx = (0, shared.$)("#router-ctx");
    const cxHTML = r.handover ? "正在交接记忆…" : r.alive && r.used && r.window ? (0, shared.ctxHTML)(r.context || 0, r.used, r.window) : "";
    if (cx._html !== cxHTML) cx.innerHTML = cx._html = cxHTML;
    cx.classList.toggle("warn", !!r.handover || (r.rotate_at > 0 && r.context >= r.rotate_at - 10));
    cx.title = r.rotate_at > 0 ? `用到 ${r.rotate_at}% 时，Collie 会把要记住的事写进 memory/，然后换一个新会话` : "自动换会话已关闭（自动化 → 设置）";
    (0, shared.renderRouterModel)(r);
    (0, shared.$$)('[data-act="pause"]').forEach((b) => b.textContent = shared.sup.paused ? "恢复投递" : "暂停投递");

    if (shared.view === "collie") (0, shared.renderTarget)();
    const crewHTML = active.map((w) => {
      const pane = (0, shared.liveWorkerPane)(w)?.pane_id;
      const status = (0, shared.workerStatus)(w);
      return `<a class="chip" ${pane ? `href="#/p/${encodeURIComponent(pane)}"` : ""}><span class="dot ${(0, shared.esc)(status)}" title="${(0, shared.esc)(shared.STATUS_LABEL[status] || "")}"></span>${(0, shared.esc)((0, shared.workerLabel)(w))}<span class="k">${(0, shared.esc)((0, shared.recoveryStatus)(status) ? shared.STATUS_LABEL[status] : shared.KIND_LABEL[w.kind] || w.kind)}</span></a>`;
    }).join("");
    if (crewHTML !== prevCrew) {
      crew.innerHTML = crewHTML;
      syncCrewOverflow();
    }
    (0, shared.renderTaskPanel)();
    const banner = (0, shared.$)("#receipt-banner");
    const bannerHTML = collieDeliveryReceipts.banner(shared.sup.offline_receipts || [], shared.esc);
    if (banner._html !== bannerHTML) banner.innerHTML = banner._html = bannerHTML;
    banner.hidden = !bannerHTML;
    let html = "", prevRole = "", recoveryShown = false;
    const read = shared.superRead.read;
    let unreadDivider = false;
    const allEntries = (0, shared.chatEntries)();
    const emptyChat = !allEntries.length;
    if (emptyChat) {
      html = `<div class="hello"><img src="/icon.svg" alt="">
        <h3>一个入口，管一群 agent</h3>
        <p>把事情告诉 Collie。它会理解上下文、拆好活，交给 Claude、Codex 或 Antigravity 在你的机器上并行去做，只在需要你决定或验收时出声。</p>
        ${renderRouterOnboarding(r)}<div class="ideas">
          <button data-idea="看一下 ~/agent-workspace 里最近改动最多的三个项目，各派一个 agent 检查有没有失败的测试，最后给我一句话总结。">并行检查三个项目的测试</button>
          <button data-idea="每天早上 9 点帮我看一下各个任务的进展，有卡住的就告诉我。">每天 9 点汇报进展</button>
          <button data-idea="以后 GitHub 上有人评论 @collie 的 issue，就派一个 agent 去复现，确认后再告诉我。">把 GitHub 评论变成任务</button>
        </div></div>`;
    } else {
      let prev = "", lastAt = 0;
      // What a reply is about shows as a quoted line, unless it is plain
      // from what is right above: the first answer to your last message, or
      // a word on the worker whose line it follows.
      let lastUser = "", sinceUser = 0, lastEvent = "", lastCollie = "", sinceCollie = 0;
      (0, shared.refreshReceiptDetail)(allEntries);
      const routerError = r.problem && allEntries.findLast((e) => e.role === "event" && e.ref === shared.ROUTER && e.tone === "error" && !e.removed && e.receipt?.state !== "removed");
      shared.runs = collieThreads.group(allEntries, shared.talkKey);
      if (unread) {
        // Keep both sides of the waterline reachable when a reply run is folded.
        shared.runs.folded.delete(read.id);
        shared.runs.folded.delete(read.first_unread);
      }
      if (holdRestore?.anchorId) shared.runs.folded.delete(holdRestore.anchorId);
      if (shared.superJumpBack?.anchorId) shared.runs.folded.delete(shared.superJumpBack.anchorId);
      const pinIds = new Set((0, shared.activePinned)().map((p) => p.id));
      const replyOpts = replyOptsIn(allEntries, shared.optWrite);
      const workerLinks = (0, shared.chatWorkerLinks)();
      shared.drawn = { allEntries, pinIds, replyOpts, workerLinks };
      const quote = (e) => {
        const q = e.re;
        if (!q) return "";
        if (e.role !== "user") {
          if (q.entry && q.entry === lastUser && !sinceUser) return "";
          if (q.entry && q.entry === lastCollie && !sinceCollie) return "";
          if (q.worker && q.worker === lastEvent) return "";
        }
        const pane = q.worker && (0, shared.paneOf)(q.worker), past = q.worker && !pane ? (0, shared.workerHist)(q.worker, e.at) : null;
        const attr = q.entry ? `href="#" data-goto="${(0, shared.esc)(q.entry)}"` : pane ? `href="#/p/${encodeURIComponent(pane)}"` : past ? `href="#/h/${encodeURIComponent(past.id)}"` : "";
        return (0, shared.quoteLine)(q, attr);
      };
      for (let ei = 0; ei < allEntries.length; ei++) {
        const e = allEntries[ei];
        if (e.removed || e.receipt?.state === "removed") continue;
        if (e.ref === shared.ROUTER && e.tone === "info" && e.role !== "user" && e.role !== "collie") continue;
        if (e.role === "event" && (0, shared.workerChatter)(e)) continue;
        if (shared.runs.folded.has((0, shared.talkKey)(e))) continue;
        // Keep links to archived Router sessions, including older rows that
        // use a timestamp instead of an explicit h:<id> reference.
        const talk = e.role === "user" || e.role === "collie";
        const hid = talk ? "" : e.ref?.startsWith("h:") ? e.ref.slice(2)
          : (!e.ref && (e.text?.includes("换了一个新会话") || (e.text?.includes("睡一会儿") && e.text?.includes("做梦"))) ? (0, shared.routerHist)(e.at)?.id : "");
        if (shared.sup.quiet_chat && !hid && e.id !== shared.quietChatReveal && shared.quietChatEvent(e)) continue;
        // A quiet line with the time when the talk picks up again after a
        // while (or on a new day); hovering a message shows its exact time.
        const at = +new Date(e.at) || 0;
        // A new day always gets its line, even before an event (whose own
        // time has no date); talk after a pause gets one too.
        const newDay = at && lastAt && new Date(at).toDateString() !== new Date(lastAt).toDateString();
        if (at && (newDay || (talk && (!lastAt || at - lastAt > 10 * 60e3)))) {
          html += `<div class="time-sep">${(0, shared.esc)((0, shared.sepTime)(at))}</div>`;
          prev = "";
        }
        if (at) lastAt = at;
        if (!unreadDivider && talk && e.id && unread &&
            collieChatUnread.atOrAfter(e.id, read.first_unread)) {
          unreadDivider = true;
          html += `<div class="super-unread-separator" id="super-unread-separator">未读消息 <b>${unread}</b></div>`;
        }
        const pinned = !!(e.id && pinIds.has(e.id));
        const leaderCard = shared.leaderCardHTML(e);
        if (leaderCard) {
          html += leaderCard;
          prev = "";
          continue;
        }
        const cont = e.role === "collie" && prev === "collie";
        prev = prevRole = e.role;
        if (e.role === "user") {
          html += (0, shared.talkHTML)(e, { selectable: true, quote: quote(e), pinned, more: (0, shared.runMore)(e), receipt: (0, shared.receiptHTML)(e) });
          lastUser = e.id; sinceUser = 0; lastEvent = ""; sinceCollie++;
        } else if (e.role === "collie") {
          html += (0, shared.talkHTML)(e, { selectable: true, quote: quote(e), cont, pinned, opts: replyOpts(e, ei), workers: workerLinks(e), more: (0, shared.runMore)(e) });
          sinceUser++; lastEvent = ""; lastCollie = e.id; sinceCollie = 0;
        } else {
          lastEvent = e.ref || "";
          const past = !hid && !e.pane_id && !e.launch_failure && e.ref && e.ref !== shared.ROUTER ? (0, shared.workerHist)(e.ref, e.at) : null;
          const pane = e.pane_id ? (0, shared.find)(e.pane_id)?.pane_id : !hid && !past && !e.launch_failure && e.ref ? (0, shared.paneOf)(e.ref) : null;
          const hTitle = e.text?.includes("做梦") ? "翻看做梦前的对话" : "翻看交接前的对话";
          const tag = hid ? `a href="#/h/${encodeURIComponent(hid)}" title="${hTitle}"`
            : past ? `a href="#/h/${encodeURIComponent(past.id)}" title="看它的完整记录"`
            : pane ? `a href="#/p/${encodeURIComponent(pane)}"${e.pane_id ? ' title="查看原会话"' : ""}` : "div";
          // A spawn line spins only while that worker is still at it; history stays still.
          const w = e.tone === "spawn" ? shared.sup.workers.find((x) => x.name === e.ref && new Date(x.created_at) <= new Date(e.receipt?.received || e.at)) : null;
          const busy = w && (0, shared.workerBusy)(w);
          const st = w && (0, shared.workerStatus)(w);
          const stuck = w && !w.ended && st === "blocked";
          const tone = e.tone === "spawn" ? (st === "failed" ? "failed" : busy || stuck ? st : "unknown")
            : { blocked: "blocked", done: "done", error: "failed" }[e.tone] || "unknown";
          // A spawn line carries its worker's state, in place of a line per change.
          const state = w ? (st === "failed" ? "失败" : w.ended ? "已结束" : st === "compacting" || st === "waiting" ? shared.STATUS_LABEL[st] : busy ? "还在跑" : stuck ? "等你确认" : "") : "";
          const contents = `<span class="dot ${tone}"></span><span class="when">${(0, shared.hhmm)(e.at)}</span>`;
          const text = `<span>${(0, shared.esc)(e.text)}${e.pane_id && pane ? " · 查看原会话 →" : ""}</span>`;
          const workerState = state ? `<span class="wstate">${state}</span>` : "";
          const receipt = (0, shared.receiptHTML)(e);
          const anchor = `data-id="${(0, shared.esc)(e.id)}"`;
          if (e === routerError || receipt) {
            const topic = tag.startsWith("a ") ? `<${tag} class="event-link">${text}</a>` : text;
            if (e === routerError) {
              recoveryShown = true;
              html += `<div class="event error" ${anchor}>${contents}<div>${topic}${workerState}${receipt}${routerRecoveryActions(true)}</div></div>`;
            } else {
              html += `<div class="event has-receipt" ${anchor}>${contents}<div class="event-delivery">${topic}${workerState}${receipt}</div></div>`;
            }
          } else {
            html += `<${tag} class="event ${e.tone === "error" ? "error" : ""}" ${anchor}>${contents}${text}${workerState}</${tag.split(" ")[0]}>`;
          }
        }
      }
    }
    if (r.problem && !recoveryShown) html += renderRouterError(r.problem);
    // Everything waiting on the human, in one place, answerable right here.
    const needs = shared.state.agents.filter((a) => a.status === "blocked" && !a.quiet_ask);
    if (needs.length) {
      const items = needs.map((a) => {
        const got = superAsks.get(a.pane_id);
        if (!got || Date.now() - got.at > 4000) loadSuperAsk(a.pane_id);
        if (got?.a) return superAskHTML(got.a, a, got.sig);
        // Its dialog is still being read: a stand-in now would be swapped for the card a moment later.
        if (got?.a === undefined) return "";
        return `<a class="need" href="#/p/${encodeURIComponent(a.pane_id)}">
        <span class="dot blocked"></span>
        <span class="body"><div class="name">${(0, shared.esc)((0, shared.title)(a))} 等你确认</div>${approvalMarkHTML()}<div class="sub">${(0, shared.esc)((0, shared.isLocalRouter)(a) ? "它停在一个对话框上，处理后才能继续" : (shared.KIND_LABEL[a.kind] || a.kind) + " · " + (0, shared.tilde)(a.cwd))}</div></span>
        <span class="go">处理 →</span></a>`;
      }).join("");
      if (items) html += `<div class="needs">${items}</div>`;
    }
    (0, shared.renderPendingBar)();
    html = (0, shared.historyPagingHTML)(html);
    const busyChanged = (busy || "") !== prevBusy, crewChanged = crewHTML !== prevCrew;
    if (html !== shared.superSig || force) {
      shared.superSig = html;
      // Decision cards already on screen should not rise again on a redraw.
      const had = new Set([...box.querySelectorAll(".ask[data-pane]")].map((x) => x.dataset.pane));
      (0, shared.replaceThreadPreservingOptWrite)(box, html, "main");
      for (const x of box.querySelectorAll(".ask[data-pane]")) if (had.has(x.dataset.pane)) x.classList.add("still");
      const flashing = shared.flashEntry.until > Date.now() ? shared.flashEntry.id : "";
      for (const msg of box.querySelectorAll(":is(.msg, .event).flash")) {
        if (msg.dataset.id !== flashing) msg.classList.remove("flash");
      }
      if (flashing) box.querySelector((0, shared.chatEntrySelector)(flashing))?.classList.add("flash");
    } else if (!busyChanged && !crewChanged) {
      return;
    }
    if (holdRestore && !holdRestore.atBottom) {
      shared.activeCollieRestore = { ...holdRestore, until: performance.now() + 340 };
      if (typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(shared.superScrollRAF);
        cancelAnimationFrame(shared.collieRestoreRAF);
      }
      (0, shared.applyCollieAnchor)(scroller, holdRestore);
      (0, shared.updateSuperJump)();
      if (typeof requestAnimationFrame === "function") {
        shared.collieRestoreRAF = requestAnimationFrame(() => {
          if (shared.view !== "collie" || !shared.activeCollieRestore) return;
          (0, shared.applyCollieAnchor)(scroller, shared.activeCollieRestore);
          (0, shared.captureViewScroll)("collie", null, shared.navCur);
          (0, shared.updateSuperJump)();
        });
      }
      return;
    }
    if (!emptyChat && ((atBottom && !jumping) || forceBottom)) {
      shared.activeCollieRestore = null;
      (0, shared.markProgrammaticScroll)();
      scroller.scrollTop = scroller.scrollHeight;
      const set = scroller.scrollTop;
      if (typeof requestAnimationFrame === "function") {
        if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(shared.superScrollRAF);
        shared.superScrollRAF = requestAnimationFrame(() => {
          if (scroller.scrollTop === set) {
            (0, shared.markProgrammaticScroll)();
            scroller.scrollTop = scroller.scrollHeight;
          }
          (0, shared.captureViewScroll)("collie", null, shared.navCur);
          (0, shared.updateSuperJump)();
        });
      }
    } else {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(shared.superScrollRAF);
      if (!jumping && !shared.olderBusy && liveAnchor) {
        (0, shared.applyCollieAnchor)(scroller, { anchorId: liveAnchor.anchorId, anchorOffset: liveAnchor.anchorOffset, scrollTop: prevScrollTop });
      }
    }
    (0, shared.updateSuperJump)();
  }
  (0, shared.$)("#super-thread")._loadMore = () => !shared.entryScrolling && !shared.olderFailedBefore && (0, shared.canLoadOlder)() && (0, shared.loadOlder)();
  {
    const sc = (0, shared.$)("#super-thread")?.parentElement;
    let userScrollUntil = 0;
    const manualScroll = () => {
      if (shared.chatSelectionActive()) return;
      shared.programmaticScrollUntil = 0;
      shared.activeCollieRestore = null;
      shared.readPlacement++;
      userScrollUntil = performance.now() + 1200;
    };
    sc?.addEventListener("scroll", () => {
      (0, shared.updateSuperJump)();
      if (shared.chatSelectionActive()) return;
      const now = performance.now();
      if (shared.entryScrolling || now < shared.programmaticScrollUntil) return;
      if (!shared.superJumping && shared.readingHistory && sc.scrollHeight - sc.scrollTop - sc.clientHeight < 40) (0, shared.loadNewer)();
      if (now >= userScrollUntil) return;
      if (sc.scrollTop >= 40 && sc.scrollTop <= sc.clientHeight && sc.scrollHeight > sc.clientHeight * 2) (0, shared.prefetchOlder)();
      (0, shared.markSuperRead)();
    }, { passive: true });
    sc?.addEventListener("wheel", manualScroll, { passive: true });
    sc?.addEventListener("touchmove", manualScroll, { passive: true });
    sc?.addEventListener("pointerdown", (e) => {
      shared.activeCollieRestore = null;
      if (e.target === sc) manualScroll();
    }, { passive: true });
    sc?.addEventListener("keydown", (e) => {
      if (e.target === sc && ["ArrowDown", "ArrowUp", "PageDown", "PageUp", "Home", "End", " "].includes(e.key)) manualScroll();
    });
    addEventListener("resize", shared.updateSuperJump);
    (0, shared.$)("#super-jump")?.addEventListener("click", async () => {
      if (!sc || shared.superJumping) return;
      const backTop = (0, shared.superJumpBackTop)(sc);
      const stage = (0, shared.superJumpStage)(sc, backTop);
      const seq = ++shared.jumpSeq, placement = ++shared.readPlacement;
      userScrollUntil = 0;
      shared.activeCollieRestore = null;
      cancelAnimationFrame(shared.superScrollRAF);
      const current = () => shared.view === "collie" && seq === shared.jumpSeq && placement === shared.readPlacement;
      const smooth = !matchMedia("(prefers-reduced-motion: reduce)").matches;
      shared.superJumping = { stage, pointsUp: (0, shared.superJumpPointsUp)(sc, stage) };
      try {
        if (stage === "unread") {
          const id = shared.superRead.read.first_unread;
          await (0, shared.loadSuperReadAnchor)(id, current);
          const divider = (0, shared.$)("#super-unread-separator");
          if (divider && current() && (!shared.olderFailedBefore || (0, shared.superMessage)(id))) {
            shared.superRead.jump();
            const top = sc.scrollTop + divider.getBoundingClientRect().top - sc.getBoundingClientRect().top - 16;
            (0, shared.markProgrammaticScroll)();
            await (0, shared.scrollToAsync)(sc, top, smooth ? "smooth" : "auto");
            const latestDivider = (0, shared.$)("#super-unread-separator");
            if (current() && latestDivider) (0, shared.replayClass)(latestDivider, "pulse");
          }
        } else if (stage === "return") {
          await (0, shared.returnToSuperRead)(sc, backTop, current, smooth);
        } else {
          if (!(0, shared.superAtBottom)(sc)) (0, shared.rememberSuperJumpBack)(sc);
          if (shared.readingHistory) (0, shared.renderSuper)({ scrollBottom: true });
          if (smooth && sc.scrollHeight - sc.scrollTop > sc.clientHeight * 2.5) {
            sc.scrollTop = sc.scrollHeight - sc.clientHeight * 1.8;
          }
          await (0, shared.scrollToAsync)(sc, sc.scrollHeight, smooth ? "smooth" : "auto");
          if (current()) {
            (0, shared.markProgrammaticScroll)();
            sc.scrollTop = sc.scrollHeight;
          }
        }
        if (current()) {
          if (stage !== "return") (0, shared.markSuperRead)();
          (0, shared.captureViewScroll)("collie", null, shared.navCur);
        }
      } finally {
        shared.superJumping = null;
        (0, shared.updateSuperJump)();
      }
    });
  }

  // The dialogs agents are stuck on, read from their screens (pane → {at, a}).
  const superAsks = new Map();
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
      renderSuper(force ? { force: true } : undefined);
    }
  }
  setInterval(() => { if (shared.view === "collie" && shared.state.agents.some((x) => x.status === "blocked")) renderSuper(); }, 4000);
  function approvalMarkHTML(mark) {
    const { label, tone } = mark || { label: "需要确认 · 类型不明", tone: "attn" };
    return `<span class="pill approval-mark ${(0, shared.esc)(tone === "danger" ? "bad" : tone)}">${(0, shared.esc)(label)}</span>`;
  }

  function superAskHTML(a, agent, sig) {
    const { q, blocks } = (0, shared.readDialog)(a.question);
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${(0, shared.esc)(b.text)}</pre>` : `<p>${(0, shared.esc)(b.text)}</p>`).join("");
    const choices = sig ? (a.choices || []) : [];
    const needsSignature = !sig && a.choices?.length;
    return `<div class="ask" data-pane="${(0, shared.esc)(agent.pane_id)}" data-sig="${(0, shared.esc)(sig || "")}">
      <div class="ask-head"><span class="dot blocked"></span><span class="who">${(0, shared.esc)((0, shared.title)(agent))}</span><span>需要你确认</span><span class="spacer"></span>
        <a href="#/p/${encodeURIComponent(agent.pane_id)}">打开 →</a></div>
      <div class="ask-q"><div class="q">${(0, shared.esc)(q)}</div>${approvalMarkHTML(a.mark)}${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button type="button" class="choice ${c.current ? "current" : ""}" data-choice="${i}" data-label="${(0, shared.esc)(c.label)}">
          <span class="n">${(0, shared.esc)(c.text || i + 1)}</span><span class="l">${(0, shared.esc)(c.label)}${c.desc ? `<span class="d">${(0, shared.esc)(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button type="button" data-k="esc">Esc 取消</button></div>`
      : needsSignature ? `<div class="ask-keys" role="status">正在核对选项…</div>`
      : `<div class="ask-keys"><button type="button" data-k="up">↑</button><button type="button" data-k="down">↓</button><button type="button" data-k="esc">Esc</button><button type="button" class="go" data-k="enter">确认 ↵</button></div>`}
    </div>`;
  }

  (0, shared.$)("#super-thread").addEventListener("mousedown", (e) => { if (e.target.closest(".ask button")) e.preventDefault(); });
  (0, shared.$)("#super-thread").addEventListener("click", async (e) => {
    if (e.target.closest("[data-load-older]")) return (0, shared.loadOlder)();
    if (e.target.closest("[data-load-newer]")) return (0, shared.loadNewer)(true);
    const idea = e.target.closest("[data-idea]")?.dataset.idea;
    if (idea) { (0, shared.$)("#super-input").value = idea; (0, shared.$)("#super-composer")._saveDraft(); (0, shared.grow)((0, shared.$)("#super-input")); (0, shared.$)("#super-input").focus(); }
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

  // Models and thinking efforts each agent offers, per computer.
});
