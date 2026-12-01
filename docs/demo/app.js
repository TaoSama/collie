collieApp.register(function* (shared) {
  "use strict";
  yield {
    get ext() { return ext; }, set ext(value) { ext = value; },
    get extCur() { return extCur; }, set extCur(value) { extCur = value; },
    get localShareStateReady() { return localShareStateReady; }, set localShareStateReady(value) { localShareStateReady = value; },
    get shareHubsReady() { return shareHubsReady; }, set shareHubsReady(value) { shareHubsReady = value; },
    get hist() { return hist; }, set hist(value) { hist = value; },
    get lifecycleChanged() { return lifecycleChanged; },
    get workerHist() { return workerHist; },
    get routerHist() { return routerHist; },
    get renderSessions() { return renderSessions; },
    get closeExt() { return closeExt; },
    get busy() { return busy; },
    get ask() { return ask; },
    get CTX_ICONS() { return CTX_ICONS; },
    get openExt() { return openExt; },
    get prefs() { return prefs; },
    get sendShortcut() { return sendShortcut; },
    get isSendKey() { return isSendKey; },
    get renderPrefs() { return renderPrefs; },
    get devTimer() { return devTimer; }, set devTimer(value) { devTimer = value; },
    get devTab() { return devTab; }, set devTab(value) { devTab = value; },
    get workbench() { return workbench; },
    get openDevices() { return openDevices; },
    get fleetUp() { return fleetUp; }, set fleetUp(value) { fleetUp = value; },
    get machineDisk() { return machineDisk; },
    get machineDetail() { return machineDetail; }, set machineDetail(value) { machineDetail = value; },
    get copy() { return copy; },
    get renderHead() { return renderHead; },
    get renderSessionChips() { return renderSessionChips; },
    get paneMode() { return paneMode; },
    get rememberPaneMode() { return rememberPaneMode; },
    get curMode() { return curMode; },
    get resetScreen() { return resetScreen; },
    get fitTerm() { return fitTerm; },
    get openStream() { return openStream; },
    get closeStream() { return closeStream; },
    get resetChat() { return resetChat; },
    get scroller() { return scroller; },
    get readDialog() { return readDialog; },
    get openDeliveryPR() { return openDeliveryPR; },
    get openDeliveryDiff() { return openDeliveryDiff; },
    get openFile() { return openFile; },
    get openWideFile() { return openWideFile; },
    get keepFeedbackFile() { return keepFeedbackFile; }, set keepFeedbackFile(value) { keepFeedbackFile = value; },
    get quoteSelection() { return quoteSelection; },
    get quoteLine() { return quoteLine; },
    get talkHTML() { return talkHTML; },
    get copyText() { return copyText; },
    get closeFilePane() { return closeFilePane; },
    get syncFile() { return syncFile; },
    get syncFileSwipeState() { return syncFileSwipeState; },
    get runMore() { return runMore; },
    get openRun() { return openRun; },
    get syncRun() { return syncRun; },
    get closeRun() { return closeRun; },
    get renderRun() { return renderRun; },
    get md() { return md; },
    get bindComposerLinkPreview() { return bindComposerLinkPreview; },
    get grow() { return grow; },
    get attachOpen() { return attachOpen; }, set attachOpen(value) { attachOpen = value; },
    get closeAttach() { return closeAttach; },
    get shrinkImage() { return shrinkImage; },
    get bindFiles() { return bindFiles; },
    get withFiles() { return withFiles; },
    get plainLine() { return plainLine; },
    get draftStorage() { return draftStorage; },
    get draftsSignedOut() { return draftsSignedOut; }, set draftsSignedOut(value) { draftsSignedOut = value; },
    get signOutVersion() { return signOutVersion; }, set signOutVersion(value) { signOutVersion = value; },
    get nextDraftPrune() { return nextDraftPrune; }, set nextDraftPrune(value) { nextDraftPrune = value; },
    get missingSince() { return missingSince; },
    get bindComposer() { return bindComposer; },
    get dropSnap() { return dropSnap; },
    get sharePicker() { return sharePicker; },
    get boot() { return boot; },
  };

  // ───────────────────────────── agents in other terminals (outside herdr)
  let ext = [], extTimer, extStream = null, extCur = null;
  let sessionListsVersion = 0;
  let localExtReady = false, localShareStateReady = false, shareHubsReady = false;
  async function loadExternal() {
    if (document.hidden && ext.length) return;
    const version = sessionListsVersion;
    let result;
    try { result = await (0, shared.api)("/api/external"); } catch {
      if (version !== sessionListsVersion) return;
      localExtReady = false;
      for (const key of missingSince.keys()) if (!draftMissingFromLists(key)) missingSince.delete(key);
      return;
    }
    const rows = (result.sessions || []).concat(...await fromHubs("/api/external", "ext"));
    if (version !== sessionListsVersion) return;
    ext = rows;
    localExtReady = true;
    renderExt();
    if (shared.view === "ext") renderExtHead();
    if (shared.view === "wb") workbench.refreshAgenda();
  }

  // The same list from every other hub, ids tagged; a hub that doesn't
  // answer keeps what it showed last until it is marked offline.
  async function fromHubs(path, field) {
    return Promise.all(shared.hubs.map(async (h) => {
      const r = shared.remote.get(h.key);
      if (!r) return [];
      if (!r.online) return (r[field] = []);
      try {
        const d = await (0, shared.api)(path, { hub: h });
        r[field + "Ready"] = true;
        r[field] = (d.sessions || []).map((e) => ({
          ...(0, shared.tagIds)(e, h.key), id: (0, shared.tagged)(e.id, h.key), machine: (0, shared.tagged)(e.machine, h.key), hub: h.key,
        }));
      } catch {}
      return r[field] || [];
    }));
  }

  // ───────────────────────────── ended sessions: read them, continue them
  let hist = [];
  const lifecycle = {
    stopped: { rows: [], next: "", kind: null },
    archived: { rows: [], next: "", kind: null },
  };
  let lifecycleDetail = null;
  const lifecycleCounts = { kind: null, counts: {}, request: null };
  const lifecycleID = (id) => id.startsWith("s-");
  const isArchivedHistory = (h) => !!(h?.archived_at || h?.native_at);
  const autoArchiveLabel = { task_closed: "任务完成", stopped: "自动归档" };
  const archiveLabel = (h) => h.archived_at ? (autoArchiveLabel[h.auto_reason] || "手动归档")
    : h.native_at ? (h.surface === "desktop" ? "原生归档" : "CLI 原生归档")
    : h.stop_reason === "runtime_error" ? "异常退出" : h.owned ? "Collie 派出" : h.stopped_at ? "会话已退出" : "";
  const historyEntry = (id) => lifecycleDetail?.id === id ? lifecycleDetail
    : lifecycle.stopped.rows.find((h) => h.id === id) || lifecycle.archived.rows.find((h) => h.id === id) || hist.find((h) => h.id === id);
  async function loadLifecycleDetails(id) {
    const next = await (0, shared.api)("/api/session-lifecycle/" + encodeURIComponent(id));
    if (shared.view === "ext" && extCur === "h:" + id) lifecycleDetail = next;
  }
  async function loadLifecycle(group, more = false) {
    const page = lifecycle[group];
    const kind = sideKind;
    if (sideView !== "status" || kind === "term" || sideFold["status:" + group] !== false) return;
    if (more && (page.kind !== kind || !page.next)) return;
    const q = new URLSearchParams({ group });
    if (kind) q.set("kind", kind);
    if (more) q.set("before", page.next);
    else if (page.kind === kind && page.rows.length > 20) q.set("limit", page.rows.length);
    if (page.request && page.request.query === q.toString()) return;
    page.request?.abort();
    const request = new AbortController();
    request.query = q.toString();
    page.request = request;
    try {
      const result = await (0, shared.api)("/api/session-lifecycle?" + q, { signal: request.signal });
      if (page.request !== request) return;
      const rows = new Map((more ? page.rows : []).map((h) => [h.id, h]));
      for (const h of result.sessions || []) rows.set(h.id, h);
      page.kind = kind;
      page.rows = [...rows.values()]; page.next = result.next || "";
      if (group === "archived" && !more && sideKind === kind) loadLifecycleCounts();
    } catch (err) {
      if (err.name !== "AbortError" && page.request === request) (0, shared.toast)(err.message, "attn");
    } finally {
      if (page.request === request) {
        page.request = null;
        renderSessions();
      }
    }
  }
  async function loadLifecycleCounts() {
    const kind = sideKind;
    if (sideView !== "status" || kind === "term" || lifecycleCounts.request?.kind === kind) return;
    lifecycleCounts.request?.abort();
    const request = new AbortController();
    request.kind = kind;
    lifecycleCounts.request = request;
    try {
      const counts = await (0, shared.api)("/api/session-lifecycle/counts?" + new URLSearchParams({ kind }), { signal: request.signal });
      if (lifecycleCounts.request !== request) return;
      lifecycleCounts.kind = kind;
      lifecycleCounts.counts = counts;
      renderSessions();
    } catch (err) {
      if (err.name !== "AbortError") console.warn("读取会话分组计数", err);
    } finally {
      if (lifecycleCounts.request === request) lifecycleCounts.request = null;
    }
  }
  function loadVisibleLifecycle() {
    if (sideView !== "status") return;
    loadLifecycleCounts();
    for (const group of Object.keys(lifecycle)) {
      if (sideFold["status:" + group] === false) loadLifecycle(group);
    }
  }
  setInterval(() => {
    if (!document.hidden && sideView === "status" && sideFold["status:archived"] === false) loadLifecycle("archived");
  }, 20000);
  async function lifecycleChanged() {
    loadMarks();
    loadVisibleLifecycle();
    if (shared.view !== "ext" || !extCur?.startsWith("h:s-")) return;
    const id = extCur.slice(2);
    try {
      await loadLifecycleDetails(id);
      if (extCur === "h:" + id) renderHistHead(id);
    } catch (err) {
      if (err.status !== 404) console.warn("refresh session history", err);
    }
  }
  async function unarchiveLifecycle(h) {
    try {
      if (h.native_at || (!h.auto_reason && h.kind === "claude" && h.surface === "desktop")) {
        await (0, shared.api)(`/api/sessions/${sessionPath(h)}/unarchive`, { body: { kind: h.kind, surface: h.surface } });
      }
      await setMark(markKey(h.machine, h.kind, h.session), {
        collie_archived: false, expected_version: h.version,
      });
      (0, shared.toast)("已取消归档");
      await lifecycleChanged();
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
      if (err.status === 409) await lifecycleChanged();
    }
  }
  // workerHist: the ended session named name that a line at time at was
  // about: the first of that name to end after it.
  const workerHist = (name, at) => {
    const t = new Date(at);
    let best = null;
    for (const h of hist) if (h.name === name && new Date(h.ended) >= t && (!best || new Date(h.ended) < new Date(best.ended))) best = h;
    return best;
  };
  // routerHist: the ended Collie session closest in time to an older
  // handover/dream line written before explicit "h:<id>" refs.
  const routerHist = (at) => {
    const t = +new Date(at);
    if (!t) return null;
    let best = null, bestDiff = 10 * 60e3;
    for (const h of hist) {
      if (!(0, shared.isRouterHistory)(h)) continue;
      const d = Math.abs(+new Date(h.ended) - t);
      if (d < bestDiff) { best = h; bestDiff = d; }
    }
    return best;
  };
  async function loadHistory() {
    loadMarks();
    const version = sessionListsVersion;
    let local;
    try { local = (await (0, shared.api)("/api/history")).sessions || []; } catch { return; }
    const rows = local.concat(...await fromHubs("/api/history", "hist"));
    if (version !== sessionListsVersion) return;
    hist = rows;
    renderHist();
    if (shared.view === "collie") (0, shared.renderSuper)();
    if (shared.view === "ext" && extCur?.startsWith("h:")) renderHistHead(extCur.slice(2));
  }
  const ago = (t) => {
    const s = (Date.now() - new Date(t)) / 1000;
    return s < 90 ? "刚刚" : s < 3600 ? Math.round(s / 60) + " 分钟前" : s < 86400 ? Math.round(s / 3600) + " 小时前" : Math.round(s / 86400) + " 天前";
  };
  const histName = (h) => h.title || (h.name && !(0, shared.autoName)(h.name) ? h.name : h.cwd ? (0, shared.base)((0, shared.tilde)(h.cwd)) : h.session);
  const histOnline = (h) => !h.machine || (shared.state.machines || []).some((m) => m.id === h.machine && m.online);
  const renderHist = () => renderSessions();
  function renderHistHead(hid) {
    const h = historyEntry(hid);
    const cold = lifecycleID(hid), archived = cold && isArchivedHistory(h);
    const on = h && histOnline(h);
    (0, shared.$)("#x-name").textContent = h ? histName(h) : "已结束的会话";
    (0, shared.$)("#x-kind").textContent = h ? (cold ? shared.AGENT_LABEL[h.kind] : shared.KIND_LABEL[h.kind]) || h.kind : "";
    (0, shared.$)("#x-tag").textContent = archived ? "已归档" : cold && h?.stopped_at ? "已停止" : "已结束";
    (0, shared.$)("#x-status").className = "status ended";
    (0, shared.$)("#x-status").textContent = h ? cold && archiveLabel(h) || (h.ended ? "结束于 " + ago(h.ended) : "") : "";
    (0, shared.$)("#x-cwd").textContent = h ? [h.machine ? (0, shared.machineName)(h.machine) : "", h.cwd ? (0, shared.tilde)(h.cwd) : ""].filter(Boolean).join(" · ") : "";
    (0, shared.$)("#x-note").textContent = cold && h ? "" : !h ? "这条记录已经不在了。"
      : on ? `继续会${h.machine ? "在 " + (0, shared.machineName)(h.machine) + " 上" : ""}用同一个会话重新打开 ${shared.KIND_LABEL[h.kind] || h.kind}，之前的上下文都还在。`
      : `${(0, shared.machineName)(h.machine)} 现在不在线，连上后才能继续。`;
    const b = (0, shared.$)("#x-takeover");
    b.textContent = archived ? "取消归档" : "继续这个会话";
    b.hidden = cold ? archived ? !h?.archived_at : !h?.stopped_at : false;
    b.disabled = cold && archived ? false : !on || (cold && !h?.cwd);
    b.title = cold && !archived && b.disabled ? (on ? "找不到原工作目录" : "这台电脑不在线") : "";
    (0, shared.$)("#x-forget").hidden = !h || cold;
  }
  async function openHist(hid, restore = null) {
    const el = (0, shared.$)("#x-thread");
    const opening = resetEarlier(el, null);
    const mine = () => shared.view === "ext" && extCur === "h:" + hid;
    const stillOpening = () => mine() && el._earlier === opening;
    el._msgs = null;
    el._restore = restore && !restore.atBottom ? restore : null;
    if ((0, shared.hubSuffix)(hid) && !(0, shared.hubOf)(hid)) {
      await shared.hubsLoaded;
      if (!stillOpening() || !(0, shared.hubOf)(hid)) return;
    }
    primeThread(el, "h:" + hid, historyEntry(hid)?.machine);
    if (lifecycleID(hid)) {
      try { await loadLifecycleDetails(hid); } catch (err) {
        if (stillOpening()) {
          renderHistHead(hid);
          el.innerHTML = `<div class="thread-empty">${(0, shared.esc)(err.message)}</div>`;
        }
        return;
      }
    } else if (!historyEntry(hid)) await loadHistory();
    if (!stillOpening()) return;
    renderHistHead(hid);
    const h = historyEntry(hid);
    if (!h) { el.innerHTML = ""; el._restore = null; return; }
    if ((0, shared.hubSuffix)(h.machine) && !(0, shared.hubOf)(h.machine)) {
      await shared.hubsLoaded;
      if (!stillOpening() || !(0, shared.hubOf)(h.machine)) return;
    }
    const q = new URLSearchParams({ kind: h.kind, session: h.session, cwd: h.cwd });
    if (h.machine) q.set("machine", h.machine);
    const abort = opening.abort = new AbortController();
    let r;
    try {
      r = await (0, shared.api)("/api/transcript?" + q + "&stream=1", {
        signal: abort.signal, progress: (p) => { if (stillOpening()) setThreadProgress(el, p); },
      });
    } catch (err) {
      if (stillOpening()) {
        el._restore = null;
        el.innerHTML = `<div class="thread-empty">${(0, shared.esc)(err.message)}</div>`;
      }
      return;
    }
    if (!stillOpening()) return;
    resetEarlier(el, (c) => `/api/transcript?${q}&before=${c}`);
    el._msgs = r.messages || []; el._generation = r.generation; el._liveEarlier = r.earlier || 0;
    keepThread("h:" + hid, el._msgs);
    el._redraw = () => { if (mine()) drawThread(threadMsgs(el), el, "这个会话没有消息。"); };
    el._redraw();
  }
  const RESUME = { claude: (s) => ["--resume", s], codex: (s) => ["resume", s], agy: (s) => ["--conversation", s] };
  async function continueHist(hid) {
    const h = historyEntry(hid);
    if (!h || !RESUME[h.kind] || (lifecycleID(hid) && (isArchivedHistory(h) || !h.stopped_at || !h.cwd))) return;
    const b = (0, shared.$)("#x-takeover");
    b.disabled = true; b.textContent = "正在打开…";
    try {
      const r = await (0, shared.api)("/api/agents", { body: {
        kind: h.kind, cwd: h.cwd, machine: h.machine || "", name: "", label: histName(h).slice(0, 40), args: RESUME[h.kind](h.session),
      } });
      if (r.warning) (0, shared.toast)(r.warning);
      if (!lifecycleID(hid)) {
        await (0, shared.api)(`/api/history/${encodeURIComponent(h.id)}/delete`, { body: {} }).catch(() => {});
        hist = hist.filter((x) => x.id !== h.id);
      }
      renderHist();
      (0, shared.replaceHash)("#/p/" + encodeURIComponent(r.pane_id));
      (0, shared.route)();
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
      renderHistHead(hid);
    }
  }
  (0, shared.$)("#x-forget").addEventListener("click", async () => {
    const hid = extCur?.startsWith("h:") && extCur.slice(2);
    if (!hid) return;
    try { await (0, shared.api)(`/api/history/${encodeURIComponent(hid)}/delete`, { body: {} }); } catch (err) { (0, shared.toast)(err.message, "attn"); return; }
    hist = hist.filter((x) => x.id !== hid);
    renderHist();
    if (shared.store.get("last") === location.hash) shared.store.set("last", "#/collie");
    (0, shared.goBack)(true);
  });
  const extName = (e) => e.title || (e.cwd ? e.cwd.split("/").filter(Boolean).pop() : "") || shared.KIND_LABEL[e.kind] || e.kind;
  // The sidebar lists sessions by project (the repository they run in), what
  // needs you on top. The view shows them all, one computer's, or by what
  // you need: what needs you, what just finished, what is going on now
  // (herdr agents, yours and Collie's, and other apps' running sessions),
  // what rests, then what you did lately (other apps' resting conversations
  // and ended herdr sessions, merged). A kind narrows to one agent or the
  // terminals.
  const RECENT_N = 8;
  const FOLDER_SVG = '<svg class="gico" viewBox="0 0 24 24"><path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/></svg>';
  const SIDE_KINDS = [...shared.AGENT_KINDS, ["term", "终端"]];
  let extAll = shared.store.get("extAll", false);
  let sideView = shared.store.get("sideView", "all"), sideKind = shared.store.get("sideKind", "");
  if (!(sideView === "all" || sideView === "status" || sideView.startsWith("m:"))) sideView = "all";
  if (!SIDE_KINDS.some(([k]) => k === sideKind)) sideKind = "";
  // Folds of groupings that are gone are dropped.
  const sideFold = Object.fromEntries(Object.entries(shared.store.get("sideFold", {})).filter(([k]) => /^(status|p):/.test(k)));
  const EXT_STATE = { working: "在干活", waiting: "在等后台任务", idle: "开着，在等你", blocked: "等电脑那边确认" };
  const RANK = { working: 0, compacting: 0, waiting: 0.5, starting: 1, blocked: 2, done: 3, unknown: 4, idle: 4 };
  const ENDED_RANK = 9; // ended and resting sessions sort after anything open
  const STATUS_GROUPS = [["attn", "需要你"], ["done", "完成未看"], ["going", "进行中"], ["idle", "空闲"], ["recent", "最近"], ["stopped", "已停止"], ["archived", "已归档"], ["term", "终端"]];
  // Worktrees live inside their repository: list them under it.
  const WORKTREE_RE = /^(.+?)\/(?:\.worktrees|\.claude\/worktrees|\.herdr\/worktrees)\/./;
  const repoOf = (cwd) => { const p = (cwd || "").replace(/\/+$/, ""); return p.match(WORKTREE_RE)?.[1] || p; };
  // Another app's session Collie can only read (no way to send to it). The
  // one open now stays, so it doesn't vanish under you.
  const readOnlyHidden = (e) => !e.can_send && !prefs.readOnly() && !(shared.view === "ext" && extCur === e.id);
  function renderExt() { renderSessions(); }
  // What the hub keeps about a session for you (marked unread, hidden, the
  // name you gave it), by computer, agent and session. A remote hub's tag is
  // spelled differently in the key so the request stays on this hub.
  let marks = {}, marksVersion = 0, sideByRow = new Map();
  // Ids from another hub may carry its tag more than once; the key keeps one.
  const machineParts = (machine) => String(machine || "").split("!");
  const markKey = (machine, kind, session) => {
    if (!session) return "";
    const [m, hub] = machineParts(machine);
    return [m + (hub ? "~" + hub : ""), (0, shared.shortKind)(kind), session].join("|");
  };
  async function loadMarks() {
    const version = marksVersion;
    let result;
    try { result = await (0, shared.api)("/api/marks"); } catch { return; }
    if (version !== marksVersion) return;
    marks = result.marks || {};
    renderSessions();
  }
  // Only Claude used the old hub archive field.
  const isCollieArchived = ({ kind, mark }) => !!(mark?.collie_archived || (kind === "claude" && mark?.archived));
  async function setMark(key, change) {
    marks = (await (0, shared.api)("/api/marks", { body: { key, ...change } })).marks || {};
    marksVersion++;
    renderSessions();
  }
  // Codex reads native pin back from state_5.sqlite; agy desktop combines
  // native annotation with hub marks; Claude and agy CLI store pin in hub marks.
  const isRowPinned = (nativePinned, kind, src, surface, mark) => {
    if (kind === "codex") return !!nativePinned;
    if (kind === "agy" && src === "ext" && surface !== "cli") return !!(nativePinned || mark?.pinned);
    return !!mark?.pinned;
  };
  function lifecycleRow(h) {
    const id = "h:" + h.id;
    const key = markKey(h.machine, h.kind, h.session), mark = marks[key];
    const name = mark?.title || histName(h);
    const archived = isArchivedHistory(h);
    const t = h.ended;
    const row = { name, glyph: (0, shared.sessionGlyph)(h.kind, h.surface || "cli"), ended: true,
      sub: [shared.KIND_LABEL[h.kind] || h.kind, archiveLabel(h), (0, shared.machineName)(h.machine), t ? ago(t) : ""].filter(Boolean).join(" · ") };
    const html = (0, shared.sideSessionHTML)(row, { id, key: archived && !h.archived_at ? "" : key, archived, canPin: false,
      href: "#/h/" + encodeURIComponent(h.id), attrs: ` data-row="${(0, shared.esc)(id)}"`, active: shared.view === "ext" && extCur === id });
    return { id, html, key, mark, machine: h.machine || "", kind: h.kind, src: "hist", session: h.session,
      name, cwd: h.cwd, surface: h.surface || "cli", rank: ENDED_RANK, t: Date.parse(t), lifecycle: h };
  }
  function sideRows() {
    const many = (shared.state.machines || []).length > 1;
    const rowAttrs = (id, m) => ` data-row="${(0, shared.esc)(id)}"${m?.unread ? " data-unread" : ""}`;
    const unreadDot = `<span class="dot done" title="未读"></span>`;
    const extPresentation = (e, m) => {
      const open = e.live && e.status === "idle";
      const sub = [e.app || shared.KIND_LABEL[e.kind] || e.kind, many && e.machine ? (0, shared.machineName)(e.machine) : "", e.live && !open ? "" : ago(e.updated || e.started)].filter(Boolean).join(" · ");
      const dot = e.live ? `<span class="dot ${(0, shared.esc)(e.status || "unknown")}" title="${(0, shared.esc)(EXT_STATE[e.status] || "正在运行")}"></span>` : m?.unread ? unreadDot : "";
      return { name: m?.title || extName(e), sub, glyph: (0, shared.sessionGlyph)(e.kind, e.surface), dot, scheduled: e.scheduled, ended: !e.live };
    };
    const pane = (a, term) => {
      const kind = term ? "" : (0, shared.shortKind)(a.kind);
      const key = term || (0, shared.isLocalRouter)(a) ? "" : markKey(a.machine, a.kind, a.session), m = marks[key];
      const archived = isCollieArchived({ kind, mark: m });
      const pinned = !term && !(0, shared.isLocalRouter)(a) && isRowPinned(a.pinned, kind, "pane", "cli", m);
      // Marked unread, a resting agent reads as finished and not looked at.
      const v = m?.unread && a.status === "idle" ? { ...a, status: "done" } : a;
      const rank = RANK[v.status] ?? 3;
      const bucket = term ? "term" : v.status === "blocked" ? "attn" : v.status === "done" ? "done" : rank <= 1 ? "going" : "idle";
      const presentation = (0, shared.panePresentation)(v);
      const active = (shared.view === "pane" && v.pane_id === shared.current) || (!shared.view && shared.lastSideRow === v.pane_id);
      const html = (0, shared.sideSessionHTML)(presentation, { id: a.pane_id, key, pinned, archived, active, attrs: rowAttrs(a.pane_id, m), href: "#/p/" + encodeURIComponent(a.pane_id) });
      return { id: a.pane_id, src: "pane", html, presentation, bucket, kind, rank, t: 0, human: +new Date(a.human_at || 0), machine: a.machine || "", cwd: a.cwd,
        key, mark: m, session: a.session || "", name: term ? "" : presentation.name, term: term ? presentation.name : "", status: a.status, surface: "cli", ws: a.workspace_id, live: true, archived: !!a.archived, scheduled: !!a.scheduled, pinned };
    };
    // Another app's session that is only open (kept alive in the background,
    // nothing running) is listed under 最近 by its time, its dot saying it is
    // still open. Collie's own ended sessions are reached from its conversation.
    const going = (e) => e.live && e.status !== "idle" && e.status !== "unknown";
    const workers = new Set(shared.sup.workers.map((w) => w.name));
    // A worker's session is Collie's by its id: its title can change (Codex
    // names threads, anyone can rename them).
    const workerSessions = new Set(shared.sup.workers.map((w) => w.session).filter(Boolean));
    const collieRan = (h) => (0, shared.isRouterHistory)(h) || workers.has(h.name) || workerSessions.has(h.session);
    const rest = (r) => {
      // Marked unread, it waits under 完成未看 until opened.
      if (r.mark?.unread && r.rank >= ENDED_RANK) r.bucket = "done";
      return r;
    };
    const extRows = ext.filter((e) => !readOnlyHidden(e) && !workerSessions.has(e.session)).map((e) => {
      const kind = (0, shared.shortKind)(e.kind), machine = e.machine || "", key = markKey(machine, e.kind, e.session), m = marks[key];
      const archived = isCollieArchived({ kind, mark: m });
      const pinned = isRowPinned(e.pinned, kind, "ext", e.surface, m);
      const presentation = extPresentation(e, m);
      const active = (shared.view === "ext" && extCur === e.id) || (!shared.view && shared.lastSideRow === e.id);
      const html = (0, shared.sideSessionHTML)(presentation, { id: e.id, key, pinned, archived, active, attrs: rowAttrs(e.id, m), href: "#/x/" + encodeURIComponent(e.id) });
      return rest({ id: e.id, src: "ext", html, presentation, kind, bucket: going(e) ? "going" : "recent", rank: going(e) ? RANK[e.status] ?? 3 : ENDED_RANK,
        t: new Date(e.updated || e.started), human: +new Date(e.human_at || e.started), machine, cwd: e.cwd, key, mark: m, session: e.session || "", name: presentation.name, status: e.status, surface: e.surface, live: !!e.live, scheduled: !!e.scheduled, pinned });
    });
    const histRows = hist.filter((h) => !collieRan(h)).map((h) => {
      const kind = (0, shared.shortKind)(h.kind), machine = h.machine || "", key = markKey(machine, h.kind, h.session), m = marks[key];
      const archived = isCollieArchived({ kind, mark: m });
      const pinned = isRowPinned(h.pinned, kind, "hist", "cli", m);
      const id = "h:" + h.id;
      const sub = [shared.KIND_LABEL[h.kind] || h.kind, many ? (0, shared.machineName)(h.machine) : "", ago(h.ended)].filter(Boolean).join(" · ");
      const presentation = { name: m?.title || histName(h), sub, glyph: (0, shared.sessionGlyph)(h.kind, "cli"), dot: m?.unread ? unreadDot : "", scheduled: h.scheduled, ended: true };
      const active = (shared.view === "ext" && extCur === id) || (!shared.view && shared.lastSideRow === id);
      const html = (0, shared.sideSessionHTML)(presentation, { id, key, pinned, archived, active, attrs: rowAttrs(id, m), href: "#/h/" + encodeURIComponent(h.id) });
      return rest({ id, src: "hist", html, kind, bucket: "recent", rank: ENDED_RANK, t: new Date(h.ended), human: +new Date(h.human_at || h.ended), machine, cwd: h.cwd,
        key, mark: m, session: h.session || "", name: presentation.name, surface: "cli", live: false, scheduled: !!h.scheduled, pinned });
    });
    // An app can list a session herdr ran too (Antigravity's lists the CLI's):
    // one row each, the app's while it runs there, herdr's otherwise.
    const liveKeys = new Set(extRows.filter((r) => r.live && r.key).map((r) => r.key));
    const histKeys = new Set(histRows.map((r) => r.key).filter(Boolean));
    return [
      ...shared.state.agents.filter((a) => !(0, shared.isLocalRouter)(a) || a.status === "blocked").map((a) => pane(a, false)),
      ...shared.state.shells.map((a) => pane(a, true)),
      ...extRows.filter((r) => r.live || !histKeys.has(r.key)),
      ...histRows.filter((r) => !liveKeys.has(r.key)),
    ].filter((r) => !(r.archived && r.rank >= RANK.done));
  }
  // [{ key, label, on, title, rows }], in the order they are listed.
  function sideGroups(rows, grouping = sideView) {
    const sortRows = (list) => list.sort((x, y) => (y.pinned ? 1 : 0) - (x.pinned ? 1 : 0) || x.rank - y.rank || y.t - x.t);
    if (grouping === "status") {
      const pinned = rows.filter((r) => r.pinned && r.bucket !== "attn");
      const rest = rows.filter((r) => !r.pinned || r.bucket === "attn");
      return [
        { key: "attn", label: "需要你", rows: sortRows(rest.filter((r) => r.bucket === "attn")) },
        { key: "pinned", label: "置顶", rows: sortRows([...pinned]) },
        ...STATUS_GROUPS.filter(([k]) => k !== "attn").map(([key, label]) => ({ key, label, rows: sortRows(rest.filter((r) => r.bucket === key)) })),
      ];
    }
    const pinned = rows.filter((r) => r.pinned && r.bucket !== "attn");
    // A project is its folder's name on one computer: a repository and its
    // worktrees (wherever they live) are one project.
    const by = new Map();
    for (const r of rows) {
      if (r.bucket === "attn" || r.pinned) continue;
      const path = repoOf(r.cwd), label = path ? (0, shared.base)(path) : "其他", key = r.machine + "\n" + label;
      if (!by.has(key)) by.set(key, { key, machine: r.machine, label, paths: new Set(), project: true, rows: [], last: 0 });
      const g = by.get(key);
      if (path) g.paths.add((0, shared.tilde)(path));
      g.rows.push(r); g.last = Math.max(g.last, r.human || 0);
    }
    // The one the human last wrote in first: agents working on their own
    // don't move them.
    const groups = [...by.values()].sort((x, y) => y.last - x.last || x.label.localeCompare(y.label));
    for (const g of groups) {
      g.title = [...g.paths].join("\n");
      // The same project on another computer says which.
      if (groups.some((o) => o !== g && o.label === g.label)) g.on = (0, shared.machineName)(g.machine);
      sortRows(g.rows);
    }
    return [
      { key: "attn", label: "需要你", rows: sortRows(rows.filter((r) => r.bucket === "attn")) },
      { key: "pinned", label: "置顶", rows: sortRows([...pinned]) },
      ...groups,
    ];
  }
  const sessionGroupTitle = (g, count, icon = g.project ? FOLDER_SVG : "", chevron = "") =>
    `<h2>${icon}<span class="gname">${(0, shared.esc)(g.label)}</span>${g.on ? `<span class="gon">${(0, shared.esc)(g.on)}</span>` : ""}${count ? `<span class="count">${(0, shared.esc)(count)}</span>` : ""}${chevron}</h2>`;
  const sideHere = (r) => shared.view === "ext" ? r.id === extCur : shared.view === "pane" && r.id === shared.current;
  // Opening a session marked unread reads it, once per opening: marking the
  // open one unread keeps it so.
  let hereSeen = "";
  function readOnOpen(all) {
    const here = all.find(sideHere);
    if (here?.id === hereSeen) return;
    hereSeen = here?.id || "";
    if (here?.mark?.unread) setMark(here.key, { unread: false }).catch((err) => (0, shared.toast)(err.message, "attn"));
  }
  function renderSessions() {
    const all = sideRows().filter((r) => !isCollieArchived(r));
    readOnOpen(all);
    sideByRow = new Map(all.filter((r) => r.kind || r.term).map((r) => [r.id, r]));
    rememberShareTargets(all);
    const sources = JSON.stringify([shared.localState.ok, localShareStateReady, localExtReady, shared.state.agents.map((a) => a.pane_id),
      shared.state.shells.map((a) => a.pane_id), ext.map((e) => e.id), (shared.state.machines || []).map((m) => [m.id, m.online])]);
    if (sources !== draftSources) {
      draftSources = sources;
      for (const key of missingSince.keys()) if (!draftMissingFromLists(key)) missingSince.delete(key);
      scheduleDraftPrune();
    }
    const kindOf = (r) => r.bucket === "term" ? "term" : r.kind;
    const nOn = {};
    for (const r of all) nOn[r.machine] = (nOn[r.machine] || 0) + 1;
    const ms = shared.state.machines || [];
    const online = (id) => { const m = ms.find((x) => x.id === id); return m ? (m.local ? shared.state.ok : m.online) : undefined; };
    let on = sideView.startsWith("m:") ? sideView.slice(2) : null;
    const ids = [...new Set([...ms.filter((m) => !m.hub).map((m) => m.id), ...all.map((r) => r.machine)])]
      .filter((id) => nOn[id] || id === on);
    // A computer that is gone (not even offline) leaves the view on all.
    if (on !== null && !ids.includes(on)) { on = null; sideView = "all"; }
    const inView = (r) => on === null || r.machine === on;
    // A filter never hides what needs you.
    const viewRows = all.filter((r) => inView(r) || r.bucket === "attn");
    const rows = sideKind ? viewRows.filter((r) => kindOf(r) === sideKind || r.bucket === "attn") : viewRows;
    const nKind = {};
    for (const r of all) if (inView(r)) nKind[kindOf(r)] = (nKind[kindOf(r)] || 0) + 1;
    const viewList = [["all", "全部"], ["status", "状态"], ...(ids.length > 1 || on !== null ? ids.map((id) => ["m:" + id, (0, shared.machineName)(id), online(id)]) : [])];
    const viewHTML = viewList.map(([v, label, up]) =>
      `<button type="button" data-view="${(0, shared.esc)(v)}" class="${v === sideView ? "on" : ""}">${up === undefined ? "" : `<span class="dot ${up ? "online" : "offline"}"></span>`}${(0, shared.esc)(label)}</button>`).join("");
    const kinds = SIDE_KINDS.filter(([v]) => nKind[v] || v === sideKind);
    const chipsHTML = kinds.length < 2 && !sideKind ? "" : kinds.map(([v, label]) =>
      `<button type="button" data-kind="${v}" class="${v === sideKind ? "on" : ""}">${label} <span class="k">${nKind[v] || 0}</span></button>`).join("");

    const groupHTML = (g) => {
      const open = g.rows.filter((r) => r.rank < ENDED_RANK), ended = g.rows.filter((r) => r.rank >= ENDED_RANK);
      let shown = extAll || g.key === "pinned" ? ended : ended.slice(0, RECENT_N);
      const cur = shared.view === "ext" && extCur && ended.find((r) => r.id === extCur && !shown.includes(r));
      if (cur) shown = [...shown, cur];
      const cold = typeof lifecycle !== "undefined" && lifecycle[g.key];
      if (cold) shown = ended;
      const fk = (g.project ? "p:" : "status:") + g.key;
      const dflt = !!cold || (!g.project && g.key === "term" && sideKind !== "term");
      const folded = fk in sideFold ? sideFold[fk] : dflt;
      const busy = g.key === "going" ? g.rows.filter((r) => r.rank <= 1).length : 0;
      const count = g.count ?? (busy ? `${busy} 个在跑` : g.rows.length || "");
      const archived = g.key === "archived";
      const chevron = archived
        ? `<svg class="archive-chevron" viewBox="0 0 12 12" aria-hidden="true"><path d="${folded ? "m4 2 4 4-4 4" : "m2 4 4 4 4-4"}"/></svg>` : "";
      const archiveAction = archived && (g.total || count)
        ? '<button type="button" class="archive-delete-action" data-archive-delete>删除全部归档</button>' : "";
      const empty = g.key === "going" && !g.rows.length
        ? `<li class="empty-hint">没有在跑的会话。点右上角 + 新建，或让 Collie 派一个。</li>`
        : archived && !archiveAction && cold.kind === sideKind ? '<li class="empty-hint">暂无已归档的会话</li>' : "";
      return `<details class="group ${g.project ? "proj" : ""}" data-fold="${(0, shared.esc)(fk)}" data-dflt="${dflt ? 1 : 0}" ${folded ? "" : "open"}>
        <summary${g.title ? ` title="${(0, shared.esc)(g.title)}"` : ""}>${sessionGroupTitle(g, count, undefined, chevron)}</summary>${folded ? "" : archiveAction}
        <ul class="list ${g.key === "attn" ? "attn" : ""}">${[...open, ...shown].map((r) => r.html).join("")}${empty}${cold ? (cold.kind === sideKind && cold.next
          ? `<li><button type="button" class="more-row" data-lifecycle-more="${g.key}">加载更多</button></li>` : "")
          : g.key !== "pinned" && ended.length > RECENT_N ?
           `<li><button type="button" class="more-row" data-act="ext-more">${extAll ? "收起" : `还有 ${ended.length - RECENT_N} 个`}</button></li>` : ""}</ul>
      </details>`;
    };
    // 进行中 is always there when nothing runs, to say how to start one.
    const groups = sideGroups(rows).filter((g) => g.rows.length || (g.key === "going" && !sideKind
      && !rows.some((r) => ["done", "going", "idle"].includes(r.bucket))));
    if (sideView === "status" && sideKind !== "term" && typeof lifecycle !== "undefined") {
      const hotKeys = new Set(all.filter((r) => r.live).map((r) => r.key));
      for (const [key, label] of STATUS_GROUPS) {
        const page = lifecycle[key];
        if (!page) continue;
        const isOpen = sideFold["status:" + key] === false;
        // Native rows can exist before this browser has opened the archive.
        const discoverable = key === "archived" && page.kind !== sideKind && ["", "codex", "agy"].includes(sideKind);
        const cold = (page.kind === sideKind ? page.rows : []).map(lifecycleRow)
          .filter((r) => !hotKeys.has(r.key));
        const count = (lifecycleCounts.kind === sideKind ? lifecycleCounts.counts[key] : 0) || cold.length;
        if (!count && !isOpen && !discoverable) continue;
        for (const row of cold) sideByRow.set(row.id, row);
        const terminal = groups.findIndex((g) => g.key === "term");
        groups.splice(terminal < 0 ? groups.length : terminal, 0, { key, label, rows: cold, count, total: lifecycleCounts.counts.archived_total });
      }
    }
    const html = groups.map(groupHTML).join("") || `<p class="empty-hint">${sideKind === "term" ? "没有开着的终端。"
      : sideKind ? "没有这个 agent 的会话。" : on !== null ? "这台电脑上没有会话。" : "没有会话。点右上角 + 新建，或让 Collie 派一个。"}</p>`;
    const box = (0, shared.$)("#side-groups"), views = (0, shared.$)("#side-view"), bar = (0, shared.$)("#side-only");
    if (box._html !== html) box.innerHTML = box._html = html;
    if (views._html !== viewHTML) views.innerHTML = views._html = viewHTML;
    if (bar._html !== chipsHTML) bar.innerHTML = bar._html = chipsHTML;
    bar.hidden = !chipsHTML;
    sharePicker.refresh();
  }
  // Look up the open session again in a moment (a few times at most).
  let extSoonT = null, extSoonN = 0;
  function extSoon() {
    if (extSoonT || extSoonN >= 15) return;
    extSoonN++;
    extSoonT = setTimeout(() => { extSoonT = null; if (shared.view === "ext") loadExternal(); }, 1500);
  }
  function extWorking(gone) {
    const box = (0, shared.$)("#x-working");
    const e = !gone && !extCur?.startsWith("h:") && ext.find((x) => x.id === extCur);
    const st = e && e.live ? e.status : "";
    const text = {
      working: e && e.send_via === "headless" ? "正在原地运行…" : `${e && e.app || "那边"}里还在跑…`,
      blocked: "在等你在电脑上确认",
    }[st] || "";
    const prev = box.hidden ? "" : box.textContent;
    if (!text) { box.hidden = true; return; }
    if (text === prev) return;
    const was = nearBottom((0, shared.$)("#x-thread"));
    box.className = "working-row " + st;
    box.innerHTML = `<span class="dot ${st}"></span>${(0, shared.esc)(text)}`;
    box.hidden = false;
    stick((0, shared.$)("#x-thread"), was);
  }
  function extSendHint(e) {
    if (e.send_via === "headless") return "原地继续此会话（不迁入 herdr）";
    if (e.send_via === "queue-cli") return "经 Codex 后台送达";
    if (e.kind === "agy") return "经 Antigravity 送达";
    if (e.app === "Codex 桌面版") return "经 Codex App 送达";
    if (e.kind === "codex") return "经 Codex 后台送达";
    return "经会话收件箱送达";
  }
  const extEffort = new Map(); // ext id -> chosen per-turn thinking effort ("" = keep current)
  let extChipKey = "", extChipSeq = 0;
  async function renderExtChips(e) {
    const box = (0, shared.$)("#x-chips"), mSel = (0, shared.$)("#x-model"), eSel = (0, shared.$)("#x-effort");
    const show = !!(e && e.can_send && (e.surface === "cli" || e.kind === "codex" || e.send_via === "headless"));
    if (!show) {
      extChipKey = "";
      box.hidden = mSel.hidden = eSel.hidden = true;
      return;
    }
    const picked = extEffort.get(e.id) || "";
    const key = [e.id, e.kind, e.machine || "", e.model || "", e.effort || "", e.send_via || "", e.live ? 1 : 0, e.status || "", picked, shared.modelGen].join("|");
    if (extChipKey === key) return;
    extChipKey = key;
    const seq = ++extChipSeq;
    const info = e.hub ? {} : await (0, shared.modelsFor)(e.kind, e.machine || "");
    if (seq !== extChipSeq) return;
    const model = e.model || info.default || "";
    const curEffort = e.effort || info.default_effort || "";
    const effs = (0, shared.effortsOf)(info, (info.models || []).find((m) => m.id === model));
    mSel.hidden = !model;
    if (model) {
      mSel.innerHTML = `<span class="pv"><span class="pt">${(0, shared.esc)((0, shared.modelName)(model))}</span></span>`;
      mSel.title = "外部 CLI 会话不支持修改模型";
    }
    const fixed = e.kind === "claude" && e.send_via !== "headless"
      ? "这个 Claude 活会话仅通过收件箱接入，请在它的终端切换思考强度"
      : e.kind === "agy" && e.send_via !== "headless"
      ? "Antigravity 桌面版不支持从这里改思考强度"
      : e.kind === "codex" && e.live && e.status === "working"
      ? "正在运行中，等这轮停下来再改思考强度"
      : !effs.length ? "当前模型不支持调整思考强度" : "";
    const effOpt = (lv, short, sub = "") => `<option value="${(0, shared.esc)(lv)}" data-short="${(0, shared.esc)(short)}"${sub ? ` data-sub="${(0, shared.esc)(sub)}"` : ""}>${(0, shared.esc)(lv ? (shared.EFFORT_LABEL[lv] || lv) : `默认（${shared.EFFORT_LABEL[curEffort] || curEffort || "保持当前"}）`)}</option>`;
    eSel.innerHTML = effOpt("", `思考 · ${shared.EFFORT_LABEL[curEffort] || curEffort || "默认"}`, e.effort ? "会话当前" : "agent 默认")
      + effs.map((lv) => effOpt(lv, `思考 · ${shared.EFFORT_LABEL[lv] || lv}`, lv)).join("");
    eSel.hidden = !effs.length && !fixed;
    eSel.disabled = !!fixed;
    eSel.value = !fixed && effs.includes(picked) ? picked : "";
    eSel.title = fixed || "调整思考强度（只作用于本次发送，不改全局默认）";
    (0, shared.syncPick)(eSel);
    eSel._pick?.classList.toggle("changed", !fixed && !!eSel.value);
    box.hidden = mSel.hidden && eSel.hidden;
  }
  (0, shared.$)("#x-effort").addEventListener("change", (ev) => {
    if (!extCur) return;
    const v = ev.target.value;
    if (v) extEffort.set(extCur, v); else extEffort.delete(extCur);
    ev.target._pick?.classList.toggle("changed", !!v);
  });
  function renderExtHead(gone) {
    (0, shared.$)("#x-composer")._selectDraft();
    extWorking(gone);
    if (extCur?.startsWith("h:")) { (0, shared.$)("#x-stop").hidden = true; renderExtChips(null); return renderHistHead(extCur.slice(2)); }
    (0, shared.$)("#x-tag").textContent = "只读";
    (0, shared.$)("#x-forget").hidden = true;
    (0, shared.$)("#x-stop").hidden = true;
    (0, shared.$)("#x-stop").disabled = false;
    (0, shared.$)("#x-stop").textContent = "停止";
    (0, shared.$)("#x-takeover").textContent = "在 herdr 里接管";
    (0, shared.$)("#x-takeover").className = "btn primary small";
    (0, shared.$)("#x-composer").hidden = true;
    (0, shared.$)("#x-input").placeholder = "发消息给它，它会在原来的窗口里接着做…";
    const e = ext.find((x) => x.id === extCur);
    if (!e) {
      renderExtChips(null);
      (0, shared.$)("#x-status").textContent = gone ? "已退出" : "正在连接那台电脑…";
      (0, shared.$)("#x-status").className = "status " + (gone ? "ended" : "unknown");
      (0, shared.$)("#x-takeover").disabled = true;
      if (!gone) extSoon();
      return;
    }
    (0, shared.$)("#x-name").textContent = extName(e);
    (0, shared.$)("#x-kind").textContent = shared.KIND_LABEL[e.kind] || e.kind;
    (0, shared.$)("#x-status").textContent = gone ? "已退出" : `正在运行 · ${e.app || "另一个终端"}`;
    (0, shared.$)("#x-status").className = "status " + (gone ? "ended" : "unknown");
    (0, shared.$)("#x-cwd").textContent = (e.machine ? (0, shared.machineName)(e.machine) + " · " : "") + (0, shared.tilde)(e.cwd);
    const app = e.app || "另一个终端";
    const inPlace = e.send_via === "headless" || e.send_via === "queue-cli";
    if (!e.live && !gone) {
      // A resting desktop or CLI conversation that is not running right now.
      (0, shared.$)("#x-tag").textContent = e.can_send ? "可对话" : "只读";
      (0, shared.$)("#x-status").textContent = `上次活动 ${ago(e.updated || e.started)} · ${app}`;
      (0, shared.$)("#x-status").className = "status ended";
      (0, shared.$)("#x-takeover").hidden = !e.can_take_over;
      (0, shared.$)("#x-takeover").disabled = false;
      (0, shared.$)("#x-takeover").textContent = "在 herdr 里继续";
      (0, shared.$)("#x-takeover").className = e.can_send ? "btn small" : "btn primary small";
      (0, shared.$)("#x-composer").hidden = !e.can_send;
      renderExtChips(e.can_send ? e : null);
      if (e.can_send) {
        (0, shared.$)("#x-input")._slashPrefetch?.();
        (0, shared.$)("#x-input").placeholder = inPlace ? "发消息原地继续这个会话，不迁入 herdr…" : "发消息给它，它会在原来的窗口里接着做…";
        (0, shared.$)("#x-hint").textContent = extSendHint(e);
      }
      (0, shared.$)("#x-note").textContent = e.can_send ? ""
        : (e.read_only || "") + (e.can_take_over ? "。也可以在 herdr 里用同一个会话继续，之后就能在这里对话。" : "");
      return;
    }
    (0, shared.$)("#x-takeover").hidden = !e.can_take_over;
    (0, shared.$)("#x-stop").hidden = gone || !e.can_stop;
    (0, shared.$)("#x-note").textContent = gone ? "这个进程已经退出了。"
      : !e.can_take_over ? `它跑在 ${app} 里，无法确认这个进程对应的会话，只能查看。`
      : `它跑在 ${app} 里，Collie 只能看，不能往里面打字。接管会先结束那边的进程（相当于按 Ctrl-C），再在 herdr 里${e.alias ? `用 alias ${e.alias} ` : ""}接着同一个会话继续，之后就能在这里和它对话。`;
    (0, shared.$)("#x-takeover").disabled = !!gone || !e.can_take_over;
    if (e.status && !gone) {
      (0, shared.$)("#x-status").textContent = `${{ working: "正在跑", waiting: "在等后台任务", idle: "空闲，等你发话", blocked: "等电脑那边确认" }[e.status] || "正在运行"} · ${app}`;
      (0, shared.$)("#x-status").className = "status " + e.status;
    }
    if (e.can_send && !gone) {
      // It takes messages where it runs: no need to take it over.
      (0, shared.$)("#x-tag").textContent = "可对话";
      (0, shared.$)("#x-composer").hidden = false;
      renderExtChips(e);
      (0, shared.$)("#x-input")._slashPrefetch?.();
      (0, shared.$)("#x-input").placeholder = e.send_via === "headless" ? "发消息排队继续这个会话…" : "发消息给它，它会在原来的窗口里接着做…";
      (0, shared.$)("#x-takeover").className = "btn small";
      (0, shared.$)("#x-hint").textContent = extSendHint(e);
      (0, shared.$)("#x-note").textContent = "";
    } else {
      renderExtChips(null);
      if (!gone && e.read_only && e.session) {
        (0, shared.$)("#x-note").textContent = e.read_only + (e.can_take_over ? "。接管会先结束那边的进程（相当于按 Ctrl-C），再在 herdr 里接着同一个会话继续。" : "");
      }
    }
  }
  bindComposer((0, shared.$)("#x-composer"), (0, shared.$)("#x-input"), async (draft, ready, owner) => {
    const e = ext.find((x) => x.id === extCur);
    if (!e) throw new Error("这个会话已经结束了");
    const eSel = (0, shared.$)("#x-effort");
    const effort = eSel && !eSel.hidden && !eSel.disabled ? eSel.value : "";
    const re = owner?.reply;
    if (re) { owner.reply = null; (0, shared.drawExtReply)(owner); }
    const shown = re ? (0, shared.withQuotePrefix)(draft, re) : draft;
    const sendReady = re ? Promise.resolve(ready).then((t) => (0, shared.withQuotePrefix)(t, re)) : ready;
    try {
      await trackSend("x:" + e.id, shown, sendReady, async (text) => {
        const body = effort ? { text, effort } : { text };
        const r = await (0, shared.api)(`/api/external/${encodeURIComponent(e.id)}/send`, { body });
        if (r.note) (0, shared.toast)(r.note, "attn");
        loadExternal();
      });
    } catch (err) {
      if (re) {
        owner.reply ||= re;
        if ((0, shared.$)("#x-composer")._selectDraft?.() === owner) (0, shared.drawExtReply)(owner);
      }
      throw err;
    }
  }, () => { // files go to the computer it runs on (through its hub, if another)
    const e = ext.find((x) => x.id === extCur);
    return extDraftMachine(e, extCur);
  }, null, () => {
    const e = ext.find((x) => x.id === extCur);
    return e ? (0, shared.slashCtx)(extDraftMachine(e), e.kind, e.cwd, false) : null;
  }, () => extCur, (d) => (0, shared.drawExtReply)(d));
  function closeExt() {
    extStream?.close(); extStream = null;
    resetEarlier((0, shared.$)("#x-thread"), null);
  }
  (0, shared.$)(".side-scroll").addEventListener("click", (ev) => {
    const v = ev.target.closest("[data-view]"), k = ev.target.closest("[data-kind]");
    const det = ev.target.closest("summary")?.parentElement, fold = det?.dataset.fold;
    if (v) { sideView = v.dataset.view; shared.store.set("sideView", sideView); }
    // A kind is on or off: tapping it again shows every kind.
    else if (k) { sideKind = k.dataset.kind === sideKind ? "" : k.dataset.kind; shared.store.set("sideKind", sideKind); }
    else if (fold) {
      // Re-rendered on every update: the open state lives here, not in the
      // DOM; only what differs from the default is kept.
      ev.preventDefault();
      const folded = det.open;
      if (folded === (det.dataset.dflt === "1")) delete sideFold[fold]; else sideFold[fold] = folded;
      shared.store.set("sideFold", sideFold);
      const group = fold.replace(/^status:/, "");
      if (!folded && (group === "stopped" || group === "archived")) loadLifecycle(group);
    } else if (ev.target.closest("[data-archive-delete]")) {
      deleteArchivedSession(null, ev.target.closest("[data-archive-delete]")).catch((err) => (0, shared.toast)(err.message, "attn"));
      return;
    } else if (ev.target.closest("[data-lifecycle-more]")) {
      ev.preventDefault();
      loadLifecycle(ev.target.closest("[data-lifecycle-more]").dataset.lifecycleMore, true);
      return;
    } else if (ev.target.closest("[data-act=ext-more]")) {
      ev.preventDefault();
      extAll = !extAll; shared.store.set("extAll", extAll);
    } else return;
    if (v || k) loadVisibleLifecycle();
    renderSessions();
  });
  // ───────────────────────────── the app's own confirm and prompt
  // ask() resolves true (or the text typed, when given a value to edit) on
  // OK, null when cancelled; warn colours OK for what can't be taken back.
  const askDlg = (0, shared.$)("#ask");
  // askEnd answers the ask on screen; replacing it answers the old one null.
  let askEnd = null;
  // A button working on what it was clicked for: a spinner, no second click (app.css .btn[aria-busy]).
  function busy(b, on = true, label) {
    if (!b) return;
    if (on) b.setAttribute("aria-busy", "true"); else b.removeAttribute("aria-busy");
    if (label) b.textContent = label;
  }
  function ask({ title, text = "", value, ok = "确定", warn = false }) {
    askEnd?.("");
    if (askDlg.open) askDlg.close("");
    (0, shared.$)("#ask-title").textContent = title;
    (0, shared.$)("#ask-text").textContent = text;
    (0, shared.$)("#ask-text").hidden = !text;
    const input = (0, shared.$)("#ask-input"), okBtn = (0, shared.$)("#ask-ok");
    (0, shared.$)("#ask-field").hidden = value === undefined;
    input.value = value ?? "";
    okBtn.textContent = ok;
    okBtn.classList.toggle("warn", warn);
    askDlg.returnValue = "";
    askDlg.showModal();
    if (value === undefined) okBtn.focus(); else { input.focus(); input.select(); }
    return new Promise((resolve) => askEnd = (rv) => { askEnd = null; resolve(rv !== "ok" ? null : value === undefined ? true : input.value); });
  }
  // A close queued by replacing an ask arrives once the new one is open: not its answer.
  askDlg.addEventListener("close", () => { if (!askDlg.open) askEnd?.(askDlg.returnValue); });
  askDlg.addEventListener("click", (e) => { if (e.target.closest("[data-ask-cancel]") || e.target === askDlg) askDlg.close(""); });
  // Enter that picks an input-method word must not submit.
  (0, shared.$)("#ask-input").addEventListener("keydown", (e) => { if (e.key === "Enter" && (0, shared.composing)(e)) e.preventDefault(); });

  let archiveDeleteDialog;
  function deleteArchivedSession(row, trigger) {
    archiveDeleteDialog ??= collieArchiveDelete({ api:shared.api, ask, busy, esc:shared.esc, machineName:shared.machineName, kindLabels: shared.AGENT_LABEL,
      deleted({ id, session, kind, machine }) {
        sessionListsVersion++;
        const key = markKey(machine, kind, session);
        let closeCurrent = extCur === "h:" + id;
        if (key) {
          const matches = (row) => markKey(row.machine, row.kind, row.session) === key;
          closeCurrent ||= ext.some((row) => row.id === extCur && matches(row))
            || hist.some((row) => "h:" + row.id === extCur && matches(row));
          ext = ext.filter((row) => !matches(row));
          hist = hist.filter((row) => !matches(row));
        }
        const page = lifecycle.archived;
        page.request?.abort();
        page.request = null;
        lifecycleCounts.request?.abort();
        lifecycleCounts.request = null;
        page.rows = page.rows.filter((h) => h.id !== id);
        if (closeCurrent) location.hash = (0, shared.narrow)() ? "#/" : "#/collie";
        loadVisibleLifecycle();
        renderSessions();
      },
      async remaining() {
        sideKind = "";
        shared.store.set("sideKind", sideKind);
        await loadLifecycle("archived");
        (0, shared.$)('[data-fold="status:archived"]')?.scrollIntoView({ block: "nearest" });
      },
      focus(row) {
        const item = row && (0, shared.$$)("#side-groups .item[data-row]").find((el) => el.dataset.row === row.id);
        (item || (0, shared.$)('[data-fold="status:archived"] summary'))?.focus();
      },
    });
    return archiveDeleteDialog(row, trigger);
  }

  // ───────────────────────────── a session's menu
  // Right-click a session (or hold it on a touch screen): rename it, mark it
  // unread, copy its id, or archive it in Collie.
  // A terminal's menu only closes it.
  const ctxPop = document.createElement("div");
  ctxPop.className = "pick-pop ctx-menu"; ctxPop.hidden = true; ctxPop.setAttribute("role", "menu");
  const ctxBack = document.createElement("div");
  ctxBack.className = "pick-back"; ctxBack.hidden = true;
  document.body.append(ctxBack, ctxPop);
  let ctxRow = null;
  const CTX_ICONS = {
    rename: '<svg viewBox="0 0 24 24"><path d="M4 20h4L19 9l-4-4L4 16z"/><path d="M13.5 6.5l4 4"/></svg>',
    unread: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/></svg>',
    read: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/><path d="M8.5 12.5l2.5 2.5 4.5-5"/></svg>',
    copy: '<svg viewBox="0 0 24 24"><rect x="8" y="8" width="12" height="12" rx="2.5"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/></svg>',
    pin: shared.ICON_PIN,
    archive: '<svg viewBox="0 0 24 24"><rect x="3.5" y="4.5" width="17" height="4.5" rx="1.5"/><path d="M5 9v9a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V9M10 13h4"/></svg>',
    delete: '<svg viewBox="0 0 24 24"><path d="M3 6h18m-2 0v14a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6m3 0V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2m-6 4v7m4-7v7"/></svg>',
    close: '<svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6L6 18"/></svg>',
  };
  // A running Claude Code renames itself by its /rename; the others by their own API.
  const typesRename = (r) => r.src === "pane" && r.kind === "claude";
  function openCtx(row, x, y) {
    (0, shared.closePick)();
    closeAttach();
    ctxRow = row;
    const unread = !!row.mark?.unread;
    const archived = isCollieArchived(row) || isArchivedHistory(row.lifecycle);
    const items = row.term ? [["close", "关闭", false]]
      : row.lifecycle?.native_at && !row.lifecycle.archived_at ? [["copy", "复制对话 ID", false]]
      : [
      ["rename", "重命名", !typesRename(row) && !row.session],
      ...(row.lifecycle ? [] : [[unread ? "read" : "unread", unread ? "标记为已读" : "标记为未读", !row.key]]),
      ["copy", "复制对话 ID", !row.session],
      ...(archived || row.lifecycle ? [] : [["pin", row.pinned ? "取消置顶" : "置顶", !row.key]]),
      ["archive", archived ? "取消归档" : "归档", !row.key || (!!row.lifecycle?.native_at && !row.lifecycle.archived_at)],
    ];
    if (isArchivedHistory(row.lifecycle)) items.push(["delete", "删除", false]);
    ctxPop.innerHTML = `<div class="ph">${(0, shared.esc)(row.term || row.name)}</div>` + items.map(([act, label, off]) =>
      `<button type="button" class="po${act === "close" || act === "delete" ? " danger" : ""}" role="menuitem" data-ctx="${act}" ${off ? "disabled" : ""}><span class="pi">${CTX_ICONS[act]}</span><span class="pl"><span>${label}</span></span></button>`).join("");
    // A phone or a touch screen (an unfolded phone is wider than narrow())
    // gets it in the middle, as the app's confirm; a mouse, at the pointer.
    const center = (0, shared.narrow)() || shared.touchMQ.matches;
    ctxPop.classList.toggle("center", center);
    ctxBack.hidden = !center;
    ctxPop.hidden = false;
    if (center) ctxPop.style.cssText = "";
    else {
      ctxPop.style.minWidth = "180px";
      const w = ctxPop.offsetWidth, h = ctxPop.offsetHeight;
      ctxPop.style.left = Math.min(Math.max(8, x), innerWidth - w - 8) + "px";
      ctxPop.style.top = Math.min(Math.max(8, y), innerHeight - h - 8) + "px";
    }
    (0, shared.$)(".po:not([disabled])", ctxPop)?.focus({ preventScroll: true });
  }
  function closeCtx() { ctxPop.hidden = true; ctxBack.hidden = true; ctxRow = null; }
  const sideBox = (0, shared.$)("#side-groups");
  // Holding a session on a touch screen opens the menu too (iOS sends no
  // contextmenu for a link); the tap that ends the hold doesn't open it.
  const HOLD_MS = 500, HOLD_SLOP = 10;
  let hold = null;
  const dropHold = () => { if (hold) clearTimeout(hold.t); };
  sideBox.addEventListener("contextmenu", (e) => {
    const row = sideByRow.get(e.target.closest(".item[data-row]")?.dataset.row);
    if (!row) return;
    e.preventDefault();
    dropHold();
    if (hold) hold.fired = true;
    openCtx(row, e.clientX, e.clientY);
  });
  sideBox.addEventListener("pointerdown", (e) => {
    hold = null;
    const a = e.pointerType === "touch" && e.target.closest(".item[data-row]");
    if (!a) return;
    hold = { x: e.clientX, y: e.clientY, fired: false };
    hold.t = setTimeout(() => {
      const row = sideByRow.get(a.dataset.row);
      if (!hold || !row) return;
      hold.fired = true;
      if (!shared.view) { shared.lastSideRow = row.id; renderSessions(); }
      openCtx(row, hold.x, hold.y);
    }, HOLD_MS);
  });
  sideBox.addEventListener("pointermove", (e) => {
    if (hold && !hold.fired && Math.hypot(e.clientX - hold.x, e.clientY - hold.y) > HOLD_SLOP) { dropHold(); hold = null; }
  });
  sideBox.addEventListener("pointerup", dropHold);
  sideBox.addEventListener("pointercancel", () => { dropHold(); hold = null; });
  // Lifting the finger after the menu opened would send compatibility mouse
  // events that close it again (and open the row); cancel them.
  sideBox.addEventListener("touchend", (e) => { if (hold?.fired) e.preventDefault(); }, { passive: false });
  sideBox.addEventListener("click", (e) => {
    const actBtn = e.target.closest("[data-row-act]");
    if (actBtn) {
      e.preventDefault();
      e.stopPropagation();
      const row = sideByRow.get(actBtn.dataset.row);
      if (row) {
        const p = actBtn.dataset.rowAct === "pin" ? pinRow(row, !row.pinned)
          : row.lifecycle?.archived_at ? unarchiveLifecycle(row.lifecycle) : archiveRow(row, !isCollieArchived(row));
        p.catch((err) => (0, shared.toast)(err.message, "attn"));
      }
      hold = null;
      return;
    }
    if (hold?.fired) { e.preventDefault(); e.stopPropagation(); }
    hold = null;
  }, true);
  ctxBack.addEventListener("click", closeCtx);
  document.addEventListener("mousedown", (e) => { if (!ctxPop.hidden && !ctxPop.contains(e.target)) closeCtx(); });
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !ctxPop.hidden) closeCtx(); });
  addEventListener("resize", () => { if (!ctxPop.hidden) closeCtx(); });
  ctxPop.addEventListener("click", async (e) => {
    const b = e.target.closest("[data-ctx]");
    if (!b || !ctxRow) return;
    const row = ctxRow, act = b.dataset.ctx;
    closeCtx();
    try { await ctxAct(row, act); } catch (err) { (0, shared.toast)(err.message, "attn"); }
  });
  // The session's id with its computer (and hub), so the request goes there.
  const sessionPath = (r) => {
    const [m, hub] = machineParts(r.machine);
    return encodeURIComponent(r.session + (m ? "@" + m : "") + (hub ? "!" + hub : ""));
  };
  async function ctxAct(r, act) {
    if (act === "delete") return deleteArchivedSession(r);
    if (act === "archive" && r.lifecycle?.archived_at) return unarchiveLifecycle(r.lifecycle);
    if (act === "copy") { await copy(r.session); (0, shared.toast)("已复制 " + r.session); }
    else if (act === "unread" || act === "read") await setMark(r.key, { unread: act === "unread" });
    else if (act === "rename") await renameRow(r);
    else if (act === "pin") await pinRow(r, !r.pinned);
    else if (act === "archive") await archiveRow(r, !isCollieArchived(r));
    else if (act === "close") await closeTerm(r);
  }
  async function renameRow(r) {
    const name = (await ask({ title: "重命名", value: r.name, ok: "改名" }))?.replace(/\s+/g, " ").trim();
    if (!name || name === r.name) return;
    if (typesRename(r)) {
      // Typed into it: only while it waits for you, not mid-task or on a question.
      if (!["idle", "done"].includes(r.status)) throw new Error("它正在干活或在等你确认：等它停下来再改名");
      await (0, shared.api)((0, shared.paneURL)(r.id, "text"), { body: { text: "/rename " + name, enter: true } });
    } else {
      await (0, shared.api)(`/api/sessions/${sessionPath(r)}/rename`, { body: { kind: r.kind, name } });
      if (r.src !== "pane") await setMark(r.key, { title: name });
      if (r.src === "ext") loadExternal();
    }
    (0, shared.toast)("已改名为「" + name + "」");
  }
  const changingPin = new Set();
  async function pinRow(r, pinned) {
    if (!r.key || changingPin.has(r.key)) return;
    changingPin.add(r.key);
    try {
      const nativeCodex = r.kind === "codex";
      const nativeAgy = r.kind === "agy" && r.src === "ext" && r.surface !== "cli";
      if (nativeCodex || nativeAgy) {
        await (0, shared.api)(`/api/sessions/${sessionPath(r)}/pin`, { body: { kind: r.kind, surface: r.surface || "", pinned } });
      }
      if (!nativeCodex) {
        await setMark(r.key, { pinned });
      }
      if (nativeCodex || nativeAgy) {
        if (r.src === "pane") { const a = shared.state.agents.find((x) => x.pane_id === r.id); if (a) a.pinned = pinned; }
        else if (r.src === "ext") { const e = ext.find((x) => x.id === r.id); if (e) e.pinned = pinned; }
        else if (r.src === "hist") { const h = hist.find((x) => "h:" + x.id === r.id); if (h) h.pinned = pinned; }
        renderSessions();
        if (r.src === "ext") loadExternal();
        if (r.src === "hist") loadHistory();
      }
      (0, shared.toast)(pinned ? "已置顶" : "已取消置顶");
    } finally {
      changingPin.delete(r.key);
    }
  }
  const changingArchive = new Set();
  async function archiveRow(r, archived) {
    if (changingArchive.has(r.key)) return;
    const closePane = archived && r.kind === "codex" && r.src === "pane";
    const busy = r.status === "working" || r.status === "blocked";
    if (archived && !await ask({
      title: `归档「${r.name}」？`,
      text: closePane ? (busy ? "这个 Codex 窗格有正在运行的任务，关闭会中断任务，随后同步归档。"
        : "会先关闭这个 Codex 窗格，再同步归档。")
        : "Collie 会尝试同步归档。",
      ok: "归档",
    })) return;
    if (closePane && (0, shared.find)(r.id)?.session !== r.session) {
      (0, shared.toast)("窗格里的会话已变化，请重新选择要归档的会话", "attn");
      return;
    }
    const undo = archived ? { action: { label: "撤销", onClick: () => archiveRow(r, false) } } : undefined;
    changingArchive.add(r.key);
    try {
      if (archived) await setMark(r.key, { collie_archived: true, archive: { name: r.name, cwd: r.cwd, surface: r.surface } });
      const agent = shared.AGENT_LABEL[r.kind] || r.kind;
      let result;
      try {
        if (closePane) {
          await (0, shared.api)((0, shared.paneURL)(r.id, "close"), { body: {} });
          shared.state = { ...shared.state, agents: shared.state.agents.filter((a) => a.pane_id !== r.id) };
          if (shared.view === "pane" && shared.current === r.id) (0, shared.goBack)(true);
        }
        result = await (0, shared.api)(`/api/sessions/${sessionPath(r)}/${archived ? "archive" : "unarchive"}`, { body: { kind: r.kind, surface: r.surface, just_closed: closePane } });
      } catch (err) {
        const action = archived ? "已在 Collie 归档，但" : "取消归档失败，";
        const detail = [404, 405].includes(err.status) ? "这台电脑的 Collie 版本可能较旧" : err.status ? err.message : "连接不到这台电脑，请重试";
        (0, shared.toast)(`${action} ${agent} 那边没改成：${detail}`, "attn", undo);
        return;
      }
      if (!archived) await setMark(r.key, { collie_archived: false });
      const done = archived ? "已归档" : "已取消归档";
      if (result.note) (0, shared.toast)(`已在 Collie ${archived ? "归档" : "取消归档"}。${result.note}`, "attn", undo);
      else (0, shared.toast)(done, "", undo);
      loadExternal();
      loadHistory();
    } finally {
      changingArchive.delete(r.key);
    }
  }
  async function closeTerm(r) {
    if (!await ask({ title: `关闭终端「${r.term}」？`, text: "里面在跑的进程会被结束。", ok: "关闭", warn: true })) return;
    await (0, shared.api)((0, shared.paneURL)(r.id, "close"), { body: {} });
    shared.state = { ...shared.state, shells: shared.state.shells.filter((a) => a.pane_id !== r.id) };
    if (shared.store.get("last") === "#/p/" + encodeURIComponent(r.id)) shared.store.set("last", "#/collie");
    if (shared.view === "pane" && shared.current === r.id) (0, shared.goBack)(true);
    renderSessions();
    (0, shared.toast)("已关闭");
  }
  async function openExt(id, restore = null) {
    closeExt();
    extCur = id;
    (0, shared.$)("#x-composer")._selectDraft();
    if (id.startsWith("h:")) return openHist(id.slice(2), restore);
    const el = (0, shared.$)("#x-thread");
    const opening = resetEarlier(el, (c) => `/api/external/${encodeURIComponent(id)}/earlier?before=${c}`);
    el._msgs = null;
    el._restore = restore && !restore.atBottom ? restore : null;
    primeThread(el, "x:" + id, ext.find((e) => e.id === id)?.machine || paneMachine(id) || (0, shared.hubOf)(id)?.name);
    extSoonN = 0;
    if (!ext.some((e) => e.id === id)) await loadExternal();
    const mine = () => shared.view === "ext" && extCur === id;
    if (!mine() || el._earlier !== opening) return;
    renderExtHead();
    // The stream drops when the hub restarts or the computer reconnects:
    // try again in a moment, keeping what is on screen.
    let tries = 0;
    const connect = () => {
      const es = extStream = (0, shared.openES)(`/api/external/${encodeURIComponent(id)}/chat`);
      const active = () => extStream === es && mine();
      es.addEventListener("meta", (ev) => {
        if (!active()) return;
        tries = 0; extSoonN = 0;
        if (!ext.some((e) => e.id === id)) loadExternal();
        if (!JSON.parse(ev.data).structured) el.innerHTML = `<div class="thread-empty">还没有找到这个会话的记录。</div>`;
      });
      const show = (msgs) => { keepThread("x:" + id, msgs); if (active()) { drawThread(withSending("x:" + id, msgs), el, "这个会话还没有消息。"); extWorking(); } };
      el._redraw = () => show(threadMsgs(el));
      es.addEventListener("replay-progress", (ev) => active() && setThreadProgress(el, JSON.parse(ev.data)));
      es.addEventListener("load-error", (ev) => {
        if (!active()) return;
        closeExt();
        threadLoadError(el, ev);
      });
      es.addEventListener("patch", (ev) => active() && show(applyPatch(el, JSON.parse(ev.data))));
      es.addEventListener("messages", (ev) => { // an older computer
        if (!active()) return;
        el._msgs = null; resetEarlier(el, el._earlier?.url);
        show(JSON.parse(ev.data));
      });
      es.addEventListener("run-error", (ev) => {
        if (!active()) return;
        const d = JSON.parse(ev.data);
        if (d.error) (0, shared.toast)(d.error, "attn");
        loadExternal();
      });
      es.addEventListener("gone", () => { if (active()) { closeExt(); renderExtHead(true); } });
      es.onerror = () => {
        if (es.readyState !== EventSource.CLOSED || !active()) return;
        if (++tries > 20) { renderExtHead(true); return; }
        if (!el.querySelector(".msg")) el.innerHTML = `<div class="thread-empty">连不上那台电脑，正在重试…</div>`;
        setTimeout(() => { if (active()) connect(); }, Math.min(1000 * tries, 5000));
      };
    };
    connect();
  }
  (0, shared.$)("#x-stop").addEventListener("click", async () => {
    const e = ext.find((x) => x.id === extCur);
    if (!e) return;
    const b = (0, shared.$)("#x-stop");
    b.disabled = true; b.textContent = "停止中…";
    try {
      await (0, shared.api)(`/api/external/${encodeURIComponent(e.id)}/stop`, { body: {} });
      (0, shared.toast)("已停止");
      loadExternal();
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
      b.disabled = false; b.textContent = "停止";
    }
  });
  (0, shared.$)("#x-takeover").addEventListener("click", async () => {
    if (extCur?.startsWith("h:")) {
      const id = extCur.slice(2), entry = historyEntry(id);
      return lifecycleID(id) && entry?.archived_at ? unarchiveLifecycle(entry) : continueHist(id);
    }
    const e = ext.find((x) => x.id === extCur);
    if (!e) return;
    const app = e.app || "另一个终端";
    const kind = shared.KIND_LABEL[e.kind] || e.kind, via = e.alias ? `用 alias ${e.alias} ` : "";
    const body = {};
    if (e.live) {
      // Started through one of several aliases that fit it equally: which one.
      const pick = e.alias_choices?.length > 1;
      const text = `会先结束 ${app} 里的这个 ${kind} 进程（相当于按 Ctrl-C），然后在 herdr 里${pick ? "" : via}用同一个会话继续。${app} 那边会回到命令行。`
        + (pick ? `\n\n它可能是用 ${e.alias_choices.join("、")} 中的一个 alias 启动的，填要用的那个（留空就直接用 ${e.kind}）：` : "");
      const ok = await ask({ title: `接管「${extName(e)}」？`, ok: "接管", text, value: pick ? e.alias : undefined });
      if (ok === null) return;
      if (pick) body.alias = ok.trim();
    }
    const b = (0, shared.$)("#x-takeover");
    b.disabled = true; b.textContent = "接管中…";
    try {
      const r = await (0, shared.api)(`/api/external/${encodeURIComponent(e.id)}/takeover`, { body });
      (0, shared.toast)(r.alias ? `已在 herdr 里用 ${r.alias} 接管` : "已在 herdr 里接管");
      ext = ext.filter((x) => x.id !== e.id);
      renderExt();
      (0, shared.replaceHash)("#/p/" + encodeURIComponent(r.pane_id));
      (0, shared.route)();
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
      b.disabled = false;
    } finally { b.textContent = "在 herdr 里接管"; }
  });

  // ───────────────────────────── preferences (per device, in localStorage)
  const prefs = {
    theme: () => shared.store.get("theme", "system"),
    skin: () => shared.store.get("skin", "default"),
    text: () => shared.store.get("text", "normal"),
    sendKey: () => shared.store.get("sendKey", "enter"),
    notify: () => shared.store.get("notify", true),
    fold: () => shared.store.get("fold", true),
    readOnly: () => shared.store.get("showReadOnly", false),
  };
  const modEnterLabel = /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘ Enter" : "Ctrl Enter";
  const sendShortcut = () => prefs.sendKey() === "mod" ? modEnterLabel : "Enter";
  function applySendShortcut() {
    const title = shared.touchMQ.matches ? "发送" : `发送 (${sendShortcut()})`;
    (0, shared.$$)(".composer button.send").forEach((button) => { button.title = title; });
  }
  shared.touchMQ.addEventListener("change", applySendShortcut);
  function isSendKey(e) {
    if (e.key !== "Enter" || e.shiftKey || (0, shared.composing)(e) || shared.touchMQ.matches) return false;
    const mod = e.metaKey || e.ctrlKey;
    return prefs.sendKey() === "mod" ? mod : !mod;
  }
  const darkMQ = matchMedia("(prefers-color-scheme: dark)");
  // Skins (skins.css) restyle the whole app in both themes; 默认 sets none.
  const skins = [["default", "默认"], ["codex", "Codex"], ["linear", "Linear"], ["kami", "Kami"]];
  function applyLook() {
    const root = document.documentElement;
    const t = prefs.theme(), x = prefs.text(), sk = prefs.skin();
    root.dataset.theme = t === "light" || t === "dark" ? t : darkMQ.matches ? "dark" : "light";
    if (sk === "default" || !skins.some(([v]) => v === sk)) delete root.dataset.skin; else root.dataset.skin = sk;
    if (x === "normal") delete root.dataset.text; else root.dataset.text = x;
    const bg = getComputedStyle(root).getPropertyValue("--bg").trim();
    (0, shared.$$)('meta[name="theme-color"]').forEach((m) => { m.removeAttribute("media"); m.content = bg; });
    dispatchEvent(new Event("collie:theme"));
  }
  darkMQ.addEventListener("change", applyLook);
  addEventListener("storage", (ev) => {
    if (!ev.key || ["collie.theme", "collie.skin", "collie.text"].includes(ev.key)) applyLook();
  });
  applyLook();

  function renderPrefs(restore = null) {
    // Warm the skins' web font so picking one doesn't swap fonts mid-view.
    document.fonts?.load('400 14px "Inter Variable"').catch(() => { /* falls back to the system stack */ });
    const seg = (key, cur, opts) => `<div class="seg" data-pref="${key}">${opts.map(([v, label]) =>
      `<button type="button" data-v="${v}" class="${v === cur ? "on" : ""}">${label}</button>`).join("")}</div>`;
    const sw = (key, on) => `<button type="button" class="switch" role="switch" aria-checked="${on}" data-pref="${key}"></button>`;
    const row = (title, sub, ctl) => `<div class="pref"><div class="pl"><b>${title}</b>${sub ? `<small>${sub}</small>` : ""}</div>${ctl}</div>`;
    const perm = !("Notification" in window) ? "这个浏览器不支持通知（手机上通常要先添加到主屏幕）"
      : Notification.permission === "denied" ? "浏览器已拒绝通知，需要在浏览器的网站设置里打开"
      : "页面在后台时，agent 需要你确认或完成任务会弹通知";
    (0, shared.$)("#prefs-body").innerHTML = `<div class="prefs">
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("palette", "外观")}</div>
        ${row("主题", "跟随系统时，设备切到深色模式这里也跟着变", seg("theme", prefs.theme(), [["system", '<span class="theme-swatch system"></span>跟随系统'], ["light", '<span class="theme-swatch light"></span>浅色'], ["dark", '<span class="theme-swatch dark"></span>深色']]))}
        ${row("皮肤", "整套界面的配色和形状，浅色和深色都有", seg("skin", prefs.skin(), skins.map(([v, label]) => [v, `<span class="skin-swatch ${v}"></span>${label}`])))}
        ${row("对话文字", "", seg("text", prefs.text(), [["small", "小"], ["normal", "标准"], ["large", "大"]]))}
      </div>
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("messages-square", "对话")}</div>
        ${row("打开 agent 时显示", "对话：从会话记录整理的消息；屏幕：终端原样；日志：自动换行的滚动输出", seg("mode2", defaultMode(), [["chat", "对话"], ["screen", "屏幕"], ["log", "日志"]]))}
        ${row("发送消息", "另一种按法用来换行；Shift+Enter 总是换行", seg("sendKey", prefs.sendKey(), [["enter", "Enter"], ["mod", modEnterLabel]]))}
        ${row("折叠连续的工具步骤", "超过 3 步时收成一行，只露出最后一步", sw("fold", prefs.fold()))}
      </div>
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("panel-left", "侧边栏")}</div>
        ${row("显示其他终端里的只读会话", "在 iTerm、VS Code、tmux 或桌面版里开的会话，Collie 发不了消息、只能看的那些", sw("showReadOnly", prefs.readOnly()))}
      </div>
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("bell", "通知")}</div>
        ${row("浏览器通知", (0, shared.esc)(perm), sw("notify", prefs.notify() && (!("Notification" in window) || Notification.permission !== "denied")))}
        ${prefs.notify() ? row("后台推送", (0, shared.esc)(shared.pushSub ? "已开：需要你选或确认的事由 hub 推送，页面关掉、锁屏也能收到" + (0, shared.pushLastLine)()
          : shared.pushWhy ? "没开成：" + shared.pushWhy : "正在连接…"), shared.pushSub ? '<button type="button" class="btn small" data-act="push-test">发一条试试</button>'
          : shared.pushWhy ? '<button type="button" class="btn small" data-act="push-retry">重试</button>' : "") : ""}
      </div>
      <p class="panel-intro">Collie 本身的设置（它自己用哪个 agent、派活默认在哪台电脑、通知机器人）在 <a href="#/auto" data-auto-tab="settings">自动化 → 设置</a>；电脑和手机的连接在 <a href="#/devices">设备</a>。</p>
    </div>`;
    if (restore) (0, shared.restoreSimpleScroll)((0, shared.$)("#prefs-body"), restore);
  }
  (0, shared.$)("#prefs-body").addEventListener("click", async (e) => {
    const link = e.target.closest("a[data-auto-tab]");
    if (link) shared.autoTab = link.dataset.autoTab;
    const act = e.target.closest("button[data-act]")?.dataset.act;
    if (act === "push-test") {
      (0, shared.toast)("5 秒后推送，可以先锁屏或切到别的 app");
      try {
        const r = await (0, shared.api)("/api/push/test", { body: { endpoint: shared.pushSub?.endpoint || "" } });
        shared.pushLast = r.last || null;
        (0, shared.toast)("推送服务已收下，看看通知栏");
      } catch (err) { (0, shared.toast)("推送失败：" + err.message, "attn"); await (0, shared.syncPush)(); }
      if (shared.view === "prefs") renderPrefs();
      return;
    }
    if (act === "push-retry") { await (0, shared.syncPush)(); return; }
    const b = e.target.closest(".seg[data-pref] button, button.switch[data-pref]");
    if (!b) return;
    if (b.classList.contains("switch")) {
      const key = b.dataset.pref, on = b.getAttribute("aria-checked") !== "true";
      if (key === "notify" && on && "Notification" in window && Notification.permission !== "granted") {
        const p = await Notification.requestPermission();
        if (p !== "granted") { (0, shared.toast)("浏览器没有允许通知", "attn"); renderPrefs(); return; }
      }
      shared.store.set(key, on);
      if (key === "showReadOnly") renderSessions();
      if (key === "notify") {
        renderPrefs();
        await (on ? (0, shared.syncPush)() : (0, shared.dropPush)());
      }
    } else {
      const key = b.closest("[data-pref]").dataset.pref, v = b.dataset.v;
      shared.store.set(key, v);
      if (key === "theme" || key === "skin" || key === "text") applyLook();
      if (key === "sendKey") applySendShortcut();
    }
    renderPrefs();
  });

  // ───────────────────────────── devices
  let devTimer;
  let devAddr = shared.store.get("pairAddr", "");
  let pairing = { browser: null, machine: null }; // {code, expires}

  // The devices page by what you came for: connecting (pairing a phone or a
  // computer, the other hubs, the phones and browsers in), or the computers
  // and how they are doing.
  let devTab = shared.store.get("devTab", "machines");
  (0, shared.bindTabs)("#dev-tabs", "devices", "#devices-body", () => devTab, (t) => { devTab = t; shared.store.set("devTab", t); }, (saved) => openDevices(saved));

  // ───────────────────────────── workbench (workbench.js)
  function workbenchActivity(workerProgress) {
    const workers = shared.sup.workers.filter((w) => !w.ended);
    const workerPanes = new Set(), workerSessions = new Set();
    const launches = new Map(), reports = new Map();
    for (const entry of shared.sup.entries) {
      if (entry.removed || entry.role !== "event" || !entry.ref) continue;
      if (entry.tone === "spawn") launches.set(entry.ref, entry);
      if (entry.tone === "done" && entry.text?.startsWith(entry.ref + " 回报：")) reports.set(entry.ref, entry);
    }
    const rows = [];
    for (const w of workers) {
      const pane = (0, shared.liveWorkerPane)(w);
      if (pane) workerPanes.add(pane.pane_id);
      if (w.session) workerSessions.add(markKey("", w.kind, w.session));
      const status = (0, shared.workerStatus)(w, pane);
      if (!(0, shared.workingStatus)(status) && status !== "retrying") continue;
      const created = Date.parse(w.created_at);
      const currentEntry = (entry) => entry && Date.parse(entry.at) >= created ? entry : null;
      const launch = currentEntry(launches.get(w.name)), report = currentEntry(reports.get(w.name));
      const details = workerProgress?.[w.name];
      const recorded = details?.created_at === w.created_at ? details : null;
      const useRecorded = recorded?.last_report && (!report || Date.parse(recorded.report_at) >= Date.parse(report.at));
      const task = recorded?.task || launch?.text?.replace(/^.*?）：/, "");
      const progress = useRecorded ? recorded.last_report : report?.text?.slice(w.name.length + " 回报：".length);
      const progressAt = useRecorded ? recorded.report_at : report?.at;
      rows.push({
        title: task || (0, shared.workerLabel)(w), detail: progress || (pane ? (0, shared.panePresentation)(pane).sub : ""),
        status, statusLabel: shared.STATUS_LABEL[status], at: progressAt || w.created_at,
        href: (0, shared.workerHref)(w, pane?.pane_id || "") || (launch ? "#/collie?entry=" + encodeURIComponent(launch.id) : "#/collie"),
      });
    }
    const paneSessions = new Set();
    for (const pane of shared.state.agents) {
      if (pane.session) paneSessions.add(markKey(pane.machine, pane.kind, pane.session));
      if (workerPanes.has(pane.pane_id) || !(0, shared.workingStatus)(pane.status)) continue;
      const presentation = (0, shared.panePresentation)(pane);
      rows.push({
        title: presentation.name, detail: (0, shared.isLocalRouter)(pane) ? "" : presentation.sub,
        status: pane.status, statusLabel: shared.STATUS_LABEL[pane.status],
        href: (0, shared.isLocalRouter)(pane) ? "#/collie" : "#/p/" + encodeURIComponent(pane.pane_id),
      });
    }
    for (const session of ext) {
      if (!session.live || !(0, shared.workingStatus)(session.status) || readOnlyHidden(session)) continue;
      const key = markKey(session.machine, session.kind, session.session);
      if (workerSessions.has(markKey("", session.kind, session.session)) || paneSessions.has(key)) continue;
      rows.push({
        title: marks[key]?.title || extName(session), detail: session.app || (0, shared.machineName)(session.machine),
        status: session.status, statusLabel: shared.STATUS_LABEL[session.status], at: session.updated,
        href: "#/x/" + encodeURIComponent(session.id),
      });
    }
    return rows;
  }

  function workbenchInboxAttention() {
    return shared.wbMessages.show(shared.inboxList.present(shared.autoData.inbox), "need").map((conv) => {
      const chat = encodeURIComponent(conv.chat).replace(/[!'()*]/g, (ch) => "%" + ch.charCodeAt(0).toString(16).toUpperCase());
      const href = "#/inbox/" + conv.ext + "/" + chat;
      const reply = conv.at_me || (conv.kind === "dm" && !conv.owner && !conv.muted && !shared.wbMessages.alert(conv));
      return {
        id: conv.id, title: conv.name || conv.label, detail: conv.preview || conv.label,
        tag: reply ? "待回" : "关注", at: conv.last_at,
        href: (0, shared.inboxLink)(href, { extension: true }) ? href : shared.legacyInboxPath,
      };
    });
  }

  function workbenchAgenda(workerProgress) {
    const snapshot = { pending: (0, shared.activePending)(), entries: shared.sup.entries, router: shared.sup.router, workers: shared.sup.workers,
      machines: shared.localState.machines, inbox: shared.autoData.inbox };
    if (shared.view !== "wb" || (shared.current && shared.current !== window.collieWorkbenchShell.completedTasksPage && !shared.current.startsWith("_/item/"))) return snapshot;
    return {
      ...snapshot, activity: workbenchActivity(workerProgress), inboxAttention: workbenchInboxAttention(),
      inboxState: shared.autoErr.inbox ? "error" : shared.autoData.inbox ? "ready" : "loading",
      sessionReplies: (0, shared.panePrompts)().map((p) => ({ id: p.pane, pane: p.pane, title: p.summary, detail: p.context,
        tag: "待你回复", href: (0, shared.replyHref)(p) })),
    };
  }

  // A shortcut module opens one of Collie's pages on a given tab.
  const workbench = window.collieWorkbench.mount({
    narrowViewport: shared.narrowMQ,
    api:shared.api, toast:shared.toast, esc:shared.esc, ask, busy, goHome: shared.goWbHome, agenda: workbenchAgenda, openTaskFile:shared.openTaskFile,
    completedTasks: () => shared.sup.workbench === true ? shared.taskCompletions.snapshot() || {} : null,
    loadCompletedTasks: () => { if (shared.taskAuthenticated && shared.sup.workbench === true) shared.taskCompletions.refresh(); },
    inboxCount: () => shared.wbMessages.countNeed(shared.inboxList.present(shared.autoData.inbox)),
    messageMeta: () => shared.wbMessages.meta(shared.autoData.inbox),
    refreshMessages: () => (0, shared.loadAuto)(),
    load: shared.fetchAuto,
    review: { read: () => shared.store.get("wbReview", null), write: (records) => shared.store.set("wbReview", records) },
    exit() {
      // On mobile the Collie tab returns to the app. Keep the session list
      // immediately below the conversation for its header Back button.
      if ((0, shared.narrow)() && (0, shared.prevHistoryHash)() === "#/") { (0, shared.replaceHash)("#/collie"); (0, shared.route)(); return; }
      if ((0, shared.narrow)()) (0, shared.replaceHash)("#/");
      location.hash = "#/collie";
    },
    openLink([v, tab]) {
      if (v === "auto") { shared.autoTab = tab; shared.store.set("autoTab", tab); }
      if (v === "devices") { devTab = tab; shared.store.set("devTab", tab); }
      location.hash = "#/" + v;
    },
  });

  function openDevices(restore = null) {
    if (!(devTab in DEV_VIEW)) shared.store.set("devTab", devTab = "connect"); // a tab merged into 连接
    if (devTab !== "machines") {
      machineDetail = null;
      machineDisk.detach();
    }
    (0, shared.markTab)("#dev-tabs", devTab);
    clearInterval(devTimer);
    const body = (0, shared.$)("#devices-body");
    if (lastDevices && Date.now() - lastDevicesAt < DEVICE_PREVIEW_MS) {
      drawDevicesBody(body, DEV_VIEW[devTab](lastDevices), lastDevices);
    } else {
      drawDevicesBody(body, '<div class="card"><p class="fv-note" role="status">正在读取设备…</p></div>');
    }
    if (restore) (0, shared.restoreSimpleScroll)(body, restore);
    loadDevices(restore);
    devTimer = setInterval(() => loadDevices(), 5000);
  }

  async function newCode(kind) {
    const active = pairing;
    const r = await (0, shared.api)("/api/pair/new", { body: { kind } });
    if (pairing === active) pairing[kind] = { code: r.code, expires: new Date(r.expires).getTime() };
    return r;
  }

  const left = (p) => { const s = Math.max(0, Math.round((p.expires - Date.now()) / 1000)); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`; };

  // A newer release: the footer says so, the devices page says where and how.
  const INSTALL = "curl -fsSL https://collie.taoai.site/install.sh | sh -s --";
  // cmpVer orders dotted version numbers: <0, 0 or >0.
  const cmpVer = (x, y) => {
    const a = String(x).split(".").map(Number), b = String(y).split(".").map(Number);
    for (let i = 0; i < Math.max(a.length, b.length); i++) if ((a[i] || 0) !== (b[i] || 0)) return (a[i] || 0) - (b[i] || 0);
    return 0;
  };
  const RELEASE = /^v\d+\.\d+\.\d+$/;
  const isOld = (have, latest) => RELEASE.test(have || "") && RELEASE.test(latest || "") && cmpVer(have.slice(1), latest.slice(1)) < 0;
  const versionFoot = (0, shared.$)(".foot-devices");
  const versionAnchor = (0, shared.$)("#nav-devices");
  const versionTip = (0, shared.$)("#version-tip");
  const versionTipDelay = 300;
  const versionCacheMs = 60 * 1000;
  let versionTimer, versionRequest, versionCache, versionCachedAt = 0;
  let versionHovered = false, versionFocused = false, versionDismissed = false;

  const versionTipWanted = () => !shared.touchMQ.matches && !versionDismissed && (versionHovered || versionFocused);
  function hideVersionTip() {
    clearTimeout(versionTimer);
    versionTip.hidden = true;
    versionAnchor.removeAttribute("aria-describedby");
  }
  function renderVersionTip(have, latest) {
    const number = (v) => `<span class="mono">${(0, shared.esc)(v || "—")}</span>`;
    if (have && have === latest) return `<span>已是最新</span> ${number(have)}`;
    const old = isOld(have, latest);
    return `<span class="version-tip-version">当前 ${number(have)}</span>
      <span aria-hidden="true">${old ? "→" : "·"}</span>
      <span class="version-tip-version">最新 ${number(latest)}</span>
      ${old ? '<span class="version-tip-new">有新版</span>' : ""}`;
  }
  async function showVersionTip() {
    if (!versionTipWanted()) return;
    try {
      if (!versionCache || Date.now() - versionCachedAt >= versionCacheMs) {
        versionRequest ??= (0, shared.api)("/api/devices").then((r) => {
          versionCache = { have: r.hub?.version, latest: r.latest };
          versionCachedAt = Date.now();
        }).finally(() => { versionRequest = null; });
        await versionRequest;
      }
      if (!versionTipWanted() || !(versionCache.have || versionCache.latest)) return;
      versionTip.innerHTML = renderVersionTip(versionCache.have, versionCache.latest);
      versionTip.hidden = false;
      versionAnchor.setAttribute("aria-describedby", versionTip.id);
    } catch (error) {
      hideVersionTip();
      console.warn("Could not read the computer versions", error);
    }
  }
  versionFoot.addEventListener("pointerenter", (e) => {
    if (shared.touchMQ.matches || e.pointerType === "touch") return;
    versionHovered = true;
    if (!versionFocused) versionDismissed = false;
    clearTimeout(versionTimer);
    versionTimer = setTimeout(showVersionTip, versionTipDelay);
  });
  versionFoot.addEventListener("pointerleave", () => {
    versionHovered = false;
    if (!versionFocused) hideVersionTip();
  });
  versionAnchor.addEventListener("focus", () => {
    if (!versionAnchor.matches(":focus-visible")) return;
    versionFocused = true;
    versionDismissed = false;
    clearTimeout(versionTimer);
    showVersionTip();
  });
  versionAnchor.addEventListener("blur", () => {
    versionFocused = false;
    if (!versionHovered) hideVersionTip();
  });
  versionAnchor.addEventListener("click", () => {
    versionDismissed = true;
    hideVersionTip();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || !versionTipWanted()) return;
    versionDismissed = true;
    hideVersionTip();
  });
  shared.touchMQ.addEventListener("change", (e) => {
    if (!e.matches) return;
    versionHovered = versionFocused = false;
    hideVersionTip();
  });
  async function checkUpdates() {
    try {
      const r = await (0, shared.api)("/api/version");
      const n = (0, shared.$)("#update-note");
      n.hidden = !r.outdated?.length;
      n.title = r.outdated?.length ? `Collie ${r.latest} 已发布，可以更新：${r.outdated.join("、")}（看「设备」页）` : "";
    } catch {}
  }
  checkUpdates();
  setInterval(checkUpdates, 30 * 60 * 1000);
  // 有新版 opens the computers, where 全部更新 is.
  (0, shared.$)("#update-note").addEventListener("click", () => {
    devTab = "machines"; shared.store.set("devTab", devTab);
    shared.scrollByRoute.delete("devices:machines");
  });
  const verTag = (have, latest, cmd) => !have ? "" : isOld(have, latest)
    ? `<span class="tag attn" title="${(0, shared.esc)("更新：" + cmd)}">${(0, shared.esc)(have)} → ${(0, shared.esc)(latest)}</span>` : `<span>${(0, shared.esc)(have)}</span>`;
  const updateRow = (have, latest, cmd, note, id, name) => isOld(have, latest)
    ? `<div class="update-cmd"><p class="pair-hint">有新版本 ${(0, shared.esc)(latest)}。<button class="btn small primary" data-update="${(0, shared.esc)(id)}" data-name="${(0, shared.esc)(name)}">更新到 ${(0, shared.esc)(latest)}</button></p><p class="pair-hint muted">点了没反应的话，在这台电脑上运行${note ? "（" + (0, shared.esc)(note) + "）" : ""}：</p><div class="code"><span>${(0, shared.esc)(cmd)}</span><button class="icon-btn" data-copy="${(0, shared.esc)(cmd)}" title="复制"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div></div>` : "";

  const versionBar = (r) => {
    const have = r.hub?.version || "", latest = r.latest || "";
    return `<div class="mc-ver-bar"><span>当前版本<span class="mono">${(0, shared.esc)(have || "—")}</span></span><span>最新版本<span class="mono">${(0, shared.esc)(latest || "—")}</span></span>${isOld(have, latest) ? '<span class="pill attn">有新版本</span>' : ""}</div>`;
  };

  // Update all: every computer behind the latest release, one at a time and
  // the hub last (its restart drops this page for a moment). Each has to come
  // back on the new release before the next one starts; a failure stops there
  // and 重试 picks up from it.
  const FLEET_UP_WAIT_MS = 3 * 60 * 1000, FLEET_UP_POLL_MS = 3000;
  let fleetUp = null; // { latest, order: [{ id, name, local }], i, error }
  let fleetUpBusy = false; // checking, asking or updating: one run at a time
  function fleetUpBar(r) {
    const f = fleetUp;
    if (fleetUpBusy && !f) return `<div class="fleet-up"><p class="pair-hint">正在查最新版本…</p></div>`;
    if (f) {
      const m = f.order[f.i];
      const text = f.error ? `更新 ${(0, shared.esc)(m.name)} 没成功：${(0, shared.esc)(f.error)}`
        : `正在更新 ${(0, shared.esc)(m.name)}（${f.i + 1}/${f.order.length}）到 ${(0, shared.esc)(f.latest)}…${m.local ? "页面会断开一会儿" : ""}`;
      return `<div class="fleet-up${f.error ? " failed" : ""}"><p class="pair-hint">${text}</p>${f.error && !fleetUpBusy
        ? `<button class="btn small primary" data-fleet-up="retry">重试</button><button class="btn small ghost" data-fleet-up="stop">算了</button>` : ""}</div>`;
    }
    const old = machineList(r).filter((m) => m.online && isOld(m.version, r.latest));
    if (!old.length) return "";
    return `<div class="fleet-up"><p class="pair-hint">${old.length} 台电脑可以更新到 ${(0, shared.esc)(r.latest)}：${(0, shared.esc)(old.map((m) => m.name).join("、"))}</p>
      <button class="btn small primary" data-fleet-up="start">全部更新</button></div>`;
  }
  function drawFleetUp() {
    if (shared.view !== "devices" || devTab !== "machines" || !lastDevices) return;
    drawDevicesBody((0, shared.$)("#devices-body"), DEV_VIEW.machines(lastDevices), lastDevices);
  }
  async function startFleetUp() {
    if (fleetUpBusy) return;
    fleetUpBusy = true; drawFleetUp();
    try {
      const v = await (0, shared.api)("/api/version?refresh=1");
      const behind = (v.machines || []).filter((m) => m.outdated);
      if (!behind.length) { (0, shared.toast)("都已经是最新版"); loadDevices(); checkUpdates(); return; }
      const order = [...behind.filter((m) => !m.local), ...behind.filter((m) => m.local)];
      const hub = order.some((m) => m.local);
      if (!(await ask({ title: `把 ${order.length} 台电脑更新到 ${v.latest}？`, ok: "全部更新",
        text: `一台一台来：${order.map((m) => m.name).join("、")}。每台下载新版后重启，十几秒连不上，里面的 agent 不受影响${hub ? "；hub 放在最后，那时页面会短暂断开" : ""}。` }))) return;
      fleetUp = { latest: v.latest, order, i: 0, error: "" };
      await updateFleet();
    } finally {
      fleetUpBusy = false; drawFleetUp();
    }
  }
  async function runFleetUp() {
    if (fleetUpBusy || !fleetUp) return;
    fleetUpBusy = true;
    try { await updateFleet(); } finally { fleetUpBusy = false; drawFleetUp(); }
  }
  async function updateFleet() {
    const f = fleetUp;
    f.error = "";
    for (; f.i < f.order.length; f.i++) {
      const m = f.order[f.i];
      drawFleetUp();
      try {
        const r = await (0, shared.api)("/api/update?" + new URLSearchParams(m.local ? {} : { machine: m.id }), { body: {} });
        if (!r.latest) await backOnRelease(m, f.latest);
      } catch (err) {
        f.error = err.message;
        drawFleetUp();
        (0, shared.toast)(`更新 ${m.name} 没成功`, "attn");
        return;
      }
    }
    fleetUp = null;
    (0, shared.toast)(`全部更新到 ${f.latest}`);
    loadDevices(); checkUpdates();
  }
  // backOnRelease waits for m to answer again, running latest.
  async function backOnRelease(m, latest) {
    for (const until = Date.now() + FLEET_UP_WAIT_MS; Date.now() < until;) {
      await (0, shared.sleep)(FLEET_UP_POLL_MS);
      try {
        const v = await (0, shared.api)("/api/version");
        // A hub on a release from before machines were listed says only its own.
        const now = v.machines ? v.machines.find((x) => x.id === m.id) : m.local && { online: true, version: v.version };
        if (now?.online && now.version === latest) return;
      } catch (err) {
        if (err.message === "unauthorized") throw err;
      } // else the hub itself restarting
    }
    throw new Error(`${FLEET_UP_WAIT_MS / 60000} 分钟内没回到新版本，展开它的卡片看看`);
  }

  // ───────────────────────────── computer cards
  // Each computer's CPU, memory, network, tokens and disk over the last hour,
  // as its collie samples them (GET /api/sysmon, routed to the computer).
  // Only the samples after the last one held are asked for again.
  const SYS_SPAN = 3600; // seconds a card draws
  const SYS_ASK_MS = 8000; // a computer slower than this keeps its last report
  const sysm = new Map(); // machine id ("" for the hub's own) → { r, samples, key, html }
  const mcOpen = new Set(); // cards with their details open
  let sysmAt = 0, lastDevices = null;
  const MACHINE_ICON = '<svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg>';
  const num = (v, d) => (v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(Math.min(d, 1)) : v.toFixed(d));
  const UNITS = ["B", "KB", "MB", "GB", "TB", "PB"];
  const unitOf = (n) => Math.max(0, Math.min(UNITS.length - 1, Math.floor(Math.log(Math.max(n, 1)) / Math.log(1024))));
  const inUnit = (n, u) => num(n / 1024 ** u, 2);
  const bytesText = (n) => n == null ? "—" : `${inUnit(n, unitOf(n))} ${UNITS[unitOf(n)]}`;
  // "8.48 / 124 GB"; units apart when they differ ("757 GB / 5.04 TB").
  const ofText = (used, total) => {
    if (!total) return "";
    const u = unitOf(total);
    return unitOf(used) === u ? `${inUnit(used, u)} / ${inUnit(total, u)} ${UNITS[u]}` : `${bytesText(used)} / ${bytesText(total)}`;
  };
  const diskSize = (bytes) => bytesText(bytes).replace(/\.(\d*?)0+ /, (_, fraction) => (fraction ? "." + fraction : "") + " ");
  const machineDisk = window.collieMachineDisk.mount({
    api:shared.api, esc:shared.esc, ico:shared.ico, narrow:shared.narrow, when:shared.when, fullTime:shared.fullTime, copy, toast:shared.toast, install: INSTALL, size: diskSize,
    launch(machine, entry, size) {
      openLauncher({
        machine: machine.id,
        prompt: `看一下 ${JSON.stringify(entry.path)}（${size}）能不能安全清理。先列出其中占用最大的内容、它们属于哪个项目以及清理建议，等我在会话里确认后再动手。路径仅作为文件名使用。`,
      });
    },
  });
  const rateText = (n) => n == null ? "—" : bytesText(n) + "/s";
  const pctText = (v) => v == null ? "—" : v.toFixed(1) + "%";
  const tokText = (n) => n < 1e3 ? String(Math.round(n)) : n < 1e6 ? num(n / 1e3, 1) + "K" : n < 1e9 ? num(n / 1e6, 1) + "M" : num(n / 1e9, 2) + "B";
  const level = (v, warn, bad) => v == null ? "" : v >= bad ? "bad" : v >= warn ? "warn" : "";

  // A line per series over the last hour; a gap in the samples breaks it.
  let sparkSeq = 0;
  function spark(points, series, top, end, every) {
    const W = 160, H = 40;
    const runs = series.map((sr) => {
      const out = []; let run = [], prev = null;
      for (const p of points) {
        const v = sr.read(p);
        if (v == null || (prev != null && p.t - prev > every * 2.5)) { if (run.length) out.push(run); run = []; }
        if (v != null) run.push({ t: p.t, v });
        prev = v == null ? null : p.t;
      }
      if (run.length) out.push(run);
      return out.filter((r) => r.length > 1);
    });
    if (!runs.some((r) => r.length)) return `<div class="mc-wait">采样中…</div>`;
    const max = Math.max(top, ...runs.flat(2).map((p) => p.v));
    const x = (t) => (((t - (end - SYS_SPAN)) / SYS_SPAN) * W).toFixed(1);
    const y = (v) => (H - 2 - (Math.max(0, v) / max) * (H - 4)).toFixed(1);
    const id = "mcf" + ++sparkSeq, wash = series.length === 1;
    const defs = wash ? `<defs><linearGradient id="${id}" x1="0" x2="0" y1="0" y2="1"><stop offset="0" stop-color="${series[0].color}" stop-opacity=".14"/><stop offset="1" stop-color="${series[0].color}" stop-opacity="0"/></linearGradient></defs>` : "";
    const body = runs.map((rs, i) => rs.map((r) => {
      const line = r.map((p) => `${x(p.t)},${y(p.v)}`).join(" ");
      return (wash ? `<polygon points="${x(r[0].t)},${H} ${line} ${x(r[r.length - 1].t)},${H}" fill="url(#${id})"/>` : "")
        + `<polyline points="${line}" fill="none" stroke="${series[i].color}"/>`;
    }).join("")).join("");
    return `<svg class="mc-spark" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" aria-hidden="true">${defs}${body}</svg>`;
  }

  // Asked at most every 9 s (each ask ends within SYS_ASK_MS, so they never
  // pile up); a computer that doesn't answer keeps what it said last, and one
  // whose collie is too old to say anything shows no figures.
  async function pollSysmon(ids) {
    sysmAt = Date.now();
    for (const id of sysm.keys()) if (!ids.includes(id)) sysm.delete(id);
    await Promise.all(ids.map(async (id) => {
      const cur = sysm.get(id) || { samples: [] };
      sysm.set(id, cur);
      try {
        const r = await (0, shared.api)(`/api/sysmon?machine=${encodeURIComponent(id)}&since=${cur.samples.at(-1)?.t || 0}`, { signal: AbortSignal.timeout(SYS_ASK_MS) });
        const end = r.samples.at(-1)?.t || cur.samples.at(-1)?.t || 0;
        cur.samples = [...cur.samples, ...r.samples].filter((p) => p.t > end - SYS_SPAN);
        cur.r = r;
      } catch (err) {
        if (err.name !== "TimeoutError") cur.r = null;
      }
    }));
    const box = (0, shared.$)("#dev-machines");
    if (box && lastDevices && shared.view === "devices") box.innerHTML = machineCards(lastDevices);
    else if (machineDetail?.tab === "disk") drawFleetUp();
  }

  // Drawn again only when a new sample or minute of tokens came.
  function metricsHTML(m) {
    const st = sysm.get(m.id), r = st?.r;
    if (!r) return "";
    const key = `${st.samples.at(-1)?.t}:${r.tokens?.minute}:${r.tokens?.today}`;
    if (st.key !== key) st.key = key, st.html = drawMetrics(m.id, st, r);
    return st.html;
  }
  function drawMetrics(id, st, r) {
    const pts = st.samples, last = pts.at(-1) || {}, end = last.t || Date.now() / 1000, every = r.every || 10;
    const mem = last.mem_total ? (last.mem_used / last.mem_total) * 100 : null;
    const disk = last.disk_total ? (last.disk_used / last.disk_total) * 100 : null;
    const memPct = (p) => (p.mem_total ? (p.mem_used / p.mem_total) * 100 : null);
    const tk = r.tokens || { recent: [] };
    const tokPts = (tk.recent || []).map((v, i, a) => ({ t: tk.minute - (a.length - 1 - i) * 60, v }));
    const cell = (label, value, detail, chart, cls = "") => `<div class="mc-cell"><div class="mc-l">${label}</div>
      <div class="mc-v ${cls}">${value}</div><div class="mc-d">${detail}</div>${chart}</div>`;
    const disks = (r.disks || []).map((d) => `${d.mount} ${ofText(d.used, d.total)}`).join("\n");
    return `<div class="mc-grid">
      ${cell("CPU", pctText(last.cpu), last.load == null ? "" : "负载 " + num(last.load, 2), spark(pts, [{ color: "var(--c-cpu)", read: (p) => p.cpu }], 100, end, every), level(last.cpu, 75, 90))}
      ${cell("内存", pctText(mem), ofText(last.mem_used, last.mem_total), spark(pts, [{ color: "var(--c-mem)", read: memPct }], 100, end, every), level(mem, 80, 90))}
      ${cell("网络", `<span class="c-rx">↓</span> ${rateText(last.rx)}`, `<span class="c-tx">↑</span> ${rateText(last.tx)}`,
        spark(pts, [{ color: "var(--c-rx)", read: (p) => p.rx }, { color: "var(--c-tx)", read: (p) => p.tx }], 1, end, every))}
      ${cell("Token", `${tokText(tk.per_minute || 0)}/分`, `今天 ${tokText(tk.today || 0)}`, spark(tokPts, [{ color: "var(--c-cpu)", read: (p) => p.v }], 1, tk.minute + 60, 60))}
    </div>
    ${disk == null ? "" : `<button type="button" class="mc-disk" data-machine-detail="${(0, shared.esc)(id)}" data-machine-open-tab="disk" title="${(0, shared.esc)(disks)}"><span class="mc-l">磁盘</span>
      <span class="mc-bar"><i class="${level(disk, 80, 90)}" style="width:${disk.toFixed(1)}%"></i></span>
      <span class="mc-dv ${level(disk, 80, 90)}">${pctText(disk)}</span><span class="mc-d">${ofText(last.disk_used, last.disk_total)}</span>
      <span class="mc-disk-link">去向${(0, shared.ico)("chevron-right")}</span></button>`}`;
  }

  // What a computer is and has: the details under its card.
  function detailsHTML(m, latest) {
    const r = sysm.get(m.id)?.r, sys = r?.system || {}, ver = r?.versions || {};
    const row = (k, v) => v ? `<div class="mc-kv"><span>${k}</span><span>${v}</span></div>` : "";
    const up = sys.boot ? Math.floor((Date.now() / 1000 - sys.boot) / 86400) : null;
    const agents = shared.AGENT_KINDS.map(([k, label]) => !Array.isArray(m.agents) ? "" : m.agents.includes(k)
      ? `<span>${(0, shared.esc)(label)} ${(0, shared.esc)(ver[k] || "")}</span>` : `<span class="tag attn" title="找不到 ${k} 命令：装一个，再重连这台电脑">没装 ${(0, shared.esc)(label)}</span>`).join("");
    const cmd = INSTALL + (m.hub ? " hub" : " node");
    return `<div class="mc-more">
      ${row("系统", (0, shared.esc)([sys.os || m.os, sys.kernel].filter(Boolean).join(" · ")))}
      ${row("型号", (0, shared.esc)(sys.model || ""))}
      ${row("CPU", (0, shared.esc)([sys.cpu, sys.cores ? sys.cores + " 核" : ""].filter(Boolean).join(" · ")))}
      ${row("开机", up == null ? "" : `${(0, shared.when)(sys.boot * 1000)}（已运行 ${up} 天）`)}
      ${row("磁盘", [...(r?.disks || []).map((d) => `<span class="mono">${(0, shared.esc)(d.mount)}</span> ${ofText(d.used, d.total)}`),
        `<button type="button" class="mc-disk-link" data-machine-detail="${(0, shared.esc)(m.id)}" data-machine-open-tab="disk">磁盘去向${(0, shared.ico)("chevron-right")}</button>`].join("<br>"))}
      ${row("Agent", `<span class="mc-tags">${agents}</span>`)}
      ${row("herdr", m.online ? (0, shared.esc)(ver.herdr || "没检测到") : "")}
      ${row("Collie", `<span class="mc-tags">${verTag(m.version, latest, cmd)}</span>`)}
      ${row("目录", m.home ? `<span class="mono">${(0, shared.esc)((0, shared.tilde)(m.home))}</span>` : "")}
      ${updateRow(m.version, latest, cmd, m.hub ? "装 hub 时加过 --url 等参数的话照样带上" : "", m.id, m.name)}
      ${m.hub ? "" : `<div class="mc-acts"><button class="btn ghost small" data-del-dev="${(0, shared.esc)(m.id)}" data-name="${(0, shared.esc)(m.name)}">移除这台电脑</button></div>`}
    </div>`;
  }

  function machineCard(m, latest) {
    const r = sysm.get(m.id)?.r, sys = r?.system || {}, ver = r?.versions || {};
    const sub = [sys.os || m.os, sys.cpu].filter(Boolean).join(" · ");
    const mine = shared.state.agents.filter((a) => (a.machine || "") === m.id && !(0, shared.isLocalRouter)(a));
    const busy = mine.filter((a) => (RANK[a.status] ?? 3) <= 1).length;
    const said = !m.online ? `离线 · 上次 ${(0, shared.when)(m.last_seen)}` : mine.length ? `${mine.length} 个 Agent${busy ? `，${busy} 个在工作` : ""}` : "没有 Agent";
    const shown = [...shared.AGENT_KINDS.map(([k]) => k), "herdr"].filter((k) => ver[k]).map((k) => `${k} ${ver[k]}`);
    const open = mcOpen.has(m.id);
    return `<section class="mc ${m.online ? "" : "off"}">
      <header class="mc-h"><span class="mc-ic">${MACHINE_ICON}</span><div class="mc-t">
        <div class="mc-n"><b>${(0, shared.esc)(m.name)}</b>${m.hub ? '<span class="tag">hub</span>' : ""}<span class="mc-on"><i></i>${m.online ? "在线" : "离线"}</span>${isOld(m.version, latest) ? '<span class="tag attn">可更新</span>' : ""}</div>
        <p class="mc-sub" title="${(0, shared.esc)(sub)}">${(0, shared.esc)(sub)}</p></div></header>
      ${m.online ? metricsHTML(m) : ""}
      ${open ? detailsHTML(m, latest) : ""}
      <footer class="mc-f"><span>${said}</span><span class="mc-ver" title="${(0, shared.esc)(shown.join(" · "))}">${shown.map((v) => `<span>${(0, shared.esc)(v)}</span>`).join("")}</span>
        <button type="button" class="mc-diag" data-machine-detail="${(0, shared.esc)(m.id)}">${(0, shared.ico)("list-checks")}自检</button>
        <button type="button" class="mc-tg" data-mc="${(0, shared.esc)(m.id)}" aria-expanded="${open}">${open ? "收起" : "详情"}<svg viewBox="0 0 24 24"><path d="M9 6l6 6-6 6"/></svg></button></footer>
    </section>`;
  }

  const machineList = (r) => collieMachines.order([...r.devices.filter((d) => d.kind === "machine"),
    { id: "", name: r.hub.name, hub: true, online: true, version: r.hub.version, agents: r.hub.agents, home: r.hub.home }], (m) => m.hub);
  function machineCards(r) {
    for (const id of mcOpen) if (id && !r.devices.some((d) => d.id === id)) mcOpen.delete(id);
    return machineList(r).map((m) => machineCard(m, r.latest)).join("");
  }

  // The same detail shell hosts the disk and diagnostics tabs.
  let machineDetail = null;
  const diagnosticStates = new Map();
  function machineDetailHTML(r) {
    const m = machineList(r).find((m) => m.id === machineDetail?.id);
    if (!m) return "";
    const st = sysm.get(m.id), sys = st?.r?.system || {}, sample = st?.samples.at(-1);
    const sub = [sys.os || m.os, sys.cpu, sample?.mem_total && diskSize(sample.mem_total) + " 内存"].filter(Boolean).join(" · ");
    const tab = machineDetail.tab, ds = diagnosticStates.get(m.id);
    const tabs = [["disk", "磁盘"], ["diag", "自检"]].map(([key, label]) =>
      `<button type="button" role="tab" id="mx-tab-${key}" aria-controls="mx-body" class="${key === tab ? "on" : ""}" aria-selected="${key === tab}" data-machine-tab="${key}">${label}</button>`).join("");
    return `<section id="mx" class="mx ${m.online ? "" : "off"}">
      <div class="mx-top"><button type="button" class="mx-back" data-machine-back>${(0, shared.ico)("chevron-left")}全部电脑</button></div>
      <header class="mx-head"><span class="mc-ic">${(0, shared.ico)("laptop")}</span><div class="mx-t">
        <div class="mx-n"><b>${(0, shared.esc)(m.name)}</b>${m.hub ? '<span class="tag">hub</span>' : ""}<span class="mc-on"><i></i>${m.online ? "在线" : "离线"}</span></div>
        <p class="mx-sub">${(0, shared.esc)(sub)}</p></div><div class="seg mx-seg" role="tablist" aria-label="这台电脑">${tabs}</div></header>
      <div id="mx-body" data-machine-panel="${tab}" role="tabpanel" aria-labelledby="mx-tab-${tab}">${tab === "disk"
        ? ""
        : collieDiagnostics.render(m, { ...ds, old: m.diagnostics === false || ds?.oldVersion === m.version && ds?.old }, { esc:shared.esc, bytesText, updateCmd: INSTALL + (m.hub ? " hub" : " node") })}</div></section>`;
  }

  function drawDevicesBody(body, html, r) {
    if (body._html !== html) body.innerHTML = body._html = html;
    const panel = body.querySelector('[data-machine-panel="disk"]');
    if (panel) {
      const machine = machineList(r).find((m) => m.id === machineDetail.id);
      machineDisk.attach(panel, machine, sysm.get(machine.id)?.samples.at(-1));
    } else machineDisk.detach();
  }

  const diagnosticsURL = (id) => "/api/diagnostics?" + new URLSearchParams({ machine: id });
  function openMachineDetail(id, tab = "diag") {
    const body = (0, shared.$)("#devices-body");
    machineDetail = { id, tab, scrollTop: body.scrollTop };
    (0, shared.markProgrammaticScroll)();
    body.scrollTop = 0;
    return selectMachineTab(tab);
  }

  async function selectMachineTab(tab) {
    machineDetail.tab = tab;
    if (tab === "disk") {
      drawFleetUp();
      return;
    }
    const { id } = machineDetail;
    let ds = diagnosticStates.get(id);
    if (!ds) {
      ds = { open: new Set(), partial: [], loading: true };
      diagnosticStates.set(id, ds);
    } else if (ds.run || ds.loading) {
      drawFleetUp();
      return;
    } else {
      ds.loading = true;
      ds.report = null;
    }
    drawFleetUp();
    try { ds.report = await (0, shared.api)(diagnosticsURL(id)); }
    catch (err) { (0, shared.toast)(err.message, "attn"); }
    finally { ds.loading = false; drawFleetUp(); }
  }

  function expandDiagnostic(id, force = false) {
    const { open } = diagnosticStates.get(machineDetail.id);
    const row = (0, shared.$)(`[data-diag-check="${id}"]`);
    if (!row || row.disabled) return;
    const expanded = force || !open.has(id);
    if (expanded) open.add(id);
    else open.delete(id);
    row.setAttribute("aria-expanded", expanded);
    (0, shared.$)(`#dg-${id}`).hidden = !expanded;
    if (force) { row.focus({ preventScroll: true }); row.scrollIntoView({ block: "nearest" }); }
  }

  async function runMachineDiagnostics() {
    const id = machineDetail.id, ds = diagnosticStates.get(id);
    if (ds.run || ds.loading) return;
    const m = machineList(lastDevices).find((m) => m.id === id);
    if (!m?.online) return;
    ds.run = new AbortController();
    ds.partial = [];
    const { signal } = ds.run;
    drawFleetUp();
    try {
      ds.report = await (0, shared.api)(diagnosticsURL(id), {
        method: "POST", signal, incomplete: "自检没有测完，请重试",
        progress(c) { ds.partial.push(c); drawFleetUp(); },
      });
      ds.old = false;
    } catch (err) {
      if (err.code === "old_node") { ds.old = true; ds.oldVersion = m.version; }
      else if (err.code === "offline") await loadDevices();
      else if (!signal.aborted) (0, shared.toast)(err.message, "attn");
    } finally {
      ds.run = null;
      drawFleetUp();
    }
  }

  // What each tab shows, from /api/devices (the hubs tab needs none: other
  // hubs are this browser's own list).
  const DEV_VIEW = {
    machines: (r) => machineDetailHTML(r) || `${versionBar(r)}${fleetUpBar(r)}<div class="mc-list" id="dev-machines">${machineCards(r)}</div>`,
    connect: (r) => devPairing(r) + devHubs() + devBrowsers(r),
  };
  function devBrowsers(r) {
      const browsers = r.devices.filter((d) => d.kind !== "machine");
      return `
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("smartphone", "手机和浏览器")}</div><ul class="rows">
        ${browsers.length ? browsers.map((d) => `<li class="row dev-row">
          <span class="dev-ico">${(0, shared.ico)(/iphone|ipad|android|手机|mobile/i.test(d.name) ? "smartphone" : "monitor")}</span>
          <div><div class="meta"><b>${(0, shared.esc)(d.name)}</b>${d.current ? '<span class="tag">当前</span>' : ""}<span>最近 ${(0, shared.when)(d.last_seen)}</span></div></div>
          <button class="btn ghost small" data-del-dev="${(0, shared.esc)(d.id)}" data-name="${(0, shared.esc)(d.name)}">移除</button></li>`).join("")
        : `<li class="empty-row with-ico">${(0, shared.ico)("smartphone")}<div>还没有配对过的手机。用访问令牌登录的浏览器不在这里列出。</div></li>`}
      </ul></div>`;
  }
  const devHubs = () => `
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("server", "其他 hub")}</div><p class="pair-hint">别的网络里的 Collie hub（云电脑、家里的电脑）。和这台 hub 不通也没关系：只要这个浏览器能打开它，它的会话就会出现在侧栏里。</p>
        <ul class="rows">${shared.hubs.map((h) => { const on = shared.remote.get(h.key)?.online; return `<li class="row dev-row">
          <span class="dot ${on ? "online" : "offline"}"></span>
          <div><div class="meta"><b>${(0, shared.esc)(h.name)}</b><span>${on ? "在线" : "连不上"}</span></div><div class="text mono">${(0, shared.esc)(h.url)}</div></div>
          <button class="btn ghost small" data-del-hub="${(0, shared.esc)(h.key)}" data-name="${(0, shared.esc)(h.name)}">移除</button></li>`; }).join("")}
        </ul>
        <form id="add-hub" class="hub-add">
          <input name="link" required autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" placeholder="粘贴那个 hub「设备 → 连接」里手机的链接">
          <input name="name" autocomplete="off" placeholder="叫它什么（可选）">
          <button class="btn primary small">添加</button>
        </form>
        <p class="pair-hint muted">那个 hub 也要是 v0.2.4 以后的版本。</p>
      </div>`;
  function devPairing(r) {
      const addrs = r.addresses || [];
      if (!addrs.includes(devAddr)) devAddr = addrs[0] || location.origin;
      const fresh = (k) => pairing[k] && pairing[k].expires - Date.now() > 15000;
      const pb = fresh("browser") ? pairing.browser : null;
      const phoneURL = pb ? `${devAddr}/?pair=${pb.code}` : "";
      const pm = fresh("machine") ? pairing.machine : null;
      const nodeCmd = pm ? `collie node --hub ${devAddr} --code ${pm.code}` : "";
      const installCmd = pm ? `${INSTALL} node --hub ${devAddr} --code ${pm.code}` : "";
      const addrSel = addrs.length > 1 ? `<label class="addr-pick">用这个地址<select id="dev-addr" data-pick="compact">${addrs.map((a) => `<option ${a === devAddr ? "selected" : ""}>${(0, shared.esc)(a)}</option>`).join("")}</select></label>` : "";
      return `
      <p class="panel-intro">Collie 适合放在一台常开的开发机上当 hub：手机、平板和浏览器只连 hub；你的 Mac 等电脑运行 <code>collie node</code> 主动连上来，hub 就能在上面开 agent、看对话、处理确认。不用开端口，也不需要 SSH。</p>

      <div class="pair-grid">
        <div class="card pair-card">
          <div class="card-h">${(0, shared.cardTitle)("smartphone", "连接手机或平板")}</div>
          <div class="qr-wrap">${pb ? `<img class="qr" alt="配对二维码" src="demo-qr.png?text=${encodeURIComponent(phoneURL)}">`
            : browserCodeError ? '<button class="btn small" id="retry-browser-code">生成失败，重试</button>' : '<span role="status">正在生成二维码…</span>'}</div>
          <p class="pair-hint">用相机扫一下，在浏览器里打开即可，之后可「添加到主屏幕」。${pb ? `<b>${left(pb)}</b> 内有效，只能用一次。` : ""}</p>
          <div class="code"><span>${(0, shared.esc)(phoneURL)}</span><button class="icon-btn" data-copy="${(0, shared.esc)(phoneURL)}" title="复制"${pb ? "" : " disabled"}><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div>
          ${addrSel}
        </div>

        <div class="card pair-card">
          <div class="card-h">${(0, shared.cardTitle)("laptop", "连接一台电脑")}</div>
          <p class="pair-hint">在要加入的电脑上运行以下命令。脚本会安装 Collie 发布版并启动后台服务。</p>
          ${pm ? `<div class="code big"><span>${(0, shared.esc)(installCmd)}</span><button class="icon-btn" data-copy="${(0, shared.esc)(installCmd)}" title="复制"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div>
               <p class="pair-hint">已经装了 collie 的话：</p>
               <div class="code"><span>${(0, shared.esc)(nodeCmd)}</span><button class="icon-btn" data-copy="${(0, shared.esc)(nodeCmd)}" title="复制"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div>
               <p class="pair-hint"><b>${left(pm)}</b> 内有效，只能用一次。之后它会自动重连。</p>`
             : `<button class="btn primary small" id="new-node-code">生成连接命令</button>`}
          <p class="pair-hint muted">需要这台电脑能访问上面的地址（同一内网或 VPN）。</p>
        </div>
      </div>`;
  }

  const DEVICE_PREVIEW_MS = 30_000;
  let devSeq = 0, lastDevicesAt = 0, deviceListRequest, browserCodeRequest, browserCodeError = false;
  function deviceList() {
    if (!deviceListRequest) {
      const request = (0, shared.api)("/api/devices").finally(() => {
        if (deviceListRequest === request) deviceListRequest = null;
      });
      deviceListRequest = request;
    }
    return deviceListRequest;
  }
  function browserCode() {
    if (pairing.browser?.expires - Date.now() > 15000) return null;
    if (!browserCodeRequest) {
      const request = newCode("browser").then(() => {
        if (browserCodeRequest === request) browserCodeError = false;
      }, (err) => {
        if (browserCodeRequest !== request || err.message === "unauthorized") return;
        browserCodeError = true;
        console.warn("loading device pairing code:", err);
      }).finally(() => {
        if (browserCodeRequest === request) browserCodeRequest = null;
      });
      browserCodeRequest = request;
    }
    return browserCodeRequest;
  }
  async function loadDevices(restore = null) {
    const seq = ++devSeq, tab = devTab, body = (0, shared.$)("#devices-body");
    const keepTop = !restore && body.clientHeight > 0 ? { scrollTop: body.scrollTop, atBottom: body.scrollHeight - body.scrollTop - body.clientHeight <= shared.AT_BOTTOM_PX } : null;
    const listing = deviceList();
    const code = tab === "connect" ? browserCode() : null;
    const current = () => seq === devSeq && shared.view === "devices" && devTab === tab;
    let r;
    try {
      r = await listing;
    } catch (err) {
      if (current()) drawDevicesBody(body, `<p class="panel-intro">${(0, shared.esc)(err.message)}</p>`);
      return;
    }
    if (!current()) return;
    lastDevices = r;
    lastDevicesAt = Date.now();
    if (tab === "machines" && Date.now() - sysmAt > 9000) pollSysmon(["", ...r.devices.filter((d) => d.kind === "machine" && d.online).map((d) => d.id)]);
    const draw = () => {
      if (!current()) return;
      const keepOpen = (shared.pickOpen && shared.pickOpen.id === "dev-addr") || document.activeElement?.id === "dev-addr" || document.activeElement?.closest?.("#add-hub");
      if (keepOpen) return;
      const typed = [...document.querySelectorAll("#add-hub input")].map((i) => i.value);
      drawDevicesBody(body, DEV_VIEW[tab](r), r);
      document.querySelectorAll("#add-hub input").forEach((i, n) => { i.value = typed[n] || ""; });
    };
    draw();
    if (restore) (0, shared.restoreSimpleScroll)(body, restore);
    else if (keepTop && !keepTop.atBottom) { (0, shared.markProgrammaticScroll)(); body.scrollTop = keepTop.scrollTop; }
    if (code) {
      await code;
      draw();
    }
  }

  (0, shared.$)("#devices-body").addEventListener("change", (e) => {
    if (e.target.id === "dev-addr") { devAddr = e.target.value; shared.store.set("pairAddr", devAddr); e.target.blur(); loadDevices(); }
  });
  // Adding another hub: its phone link carries a one-time pairing code; trade
  // it for a token of its own (the cookie that link would set can't be used
  // from this page) and keep the token here, for every browser of this hub.
  (0, shared.$)("#devices-body").addEventListener("submit", async (e) => {
    if (e.target.id !== "add-hub") return;
    e.preventDefault();
    const f = e.target, btn = f.querySelector("button");
    let u;
    try { u = new URL(f.link.value.trim()); } catch { (0, shared.toast)("链接不对：要以 http:// 或 https:// 开头", "attn"); return; }
    const code = u.searchParams.get("pair");
    if (!code) { (0, shared.toast)("链接里没有配对码（?pair=…），在那个 hub 的「设备 → 连接」里复制手机的链接", "attn"); return; }
    const url = (u.origin + u.pathname).replace(/\/+$/, "");
    if (url === location.origin) { (0, shared.toast)("这就是当前这个 hub", "attn"); return; }
    if (location.protocol === "https:" && u.protocol === "http:") { (0, shared.toast)("这个页面是 https，浏览器不让它连 http 的 hub", "attn"); return; }
    btn.disabled = true;
    try {
      let res;
      try {
        res = await fetch(url + "/api/pair", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "omit",
          body: JSON.stringify({ code, kind: "browser", name: "hub " + location.host, want_token: true }) });
      } catch { throw new Error("这个浏览器连不上 " + url + "（或者它还是旧版本，不允许跨站访问）"); }
      const d = await res.json().catch(() => ({}));
      if (!res.ok || !d.token) throw new Error(d.error || (res.ok ? "那个 hub 是旧版本，先升级到 v0.2.4" : res.statusText));
      const key = "h" + Math.random().toString(36).slice(2, 8);
      const name = f.name.value.trim().slice(0, 30) || u.hostname.split(".")[0];
      const next = [...shared.hubs, { key, name, url, token: d.token }];
      shared.hubs = (await (0, shared.api)("/api/hubs", { body: { hubs: next } })).hubs;
      f.reset();
      (0, shared.toast)(`已添加 ${name}`);
      await (0, shared.loadHubs)();
      setTimeout(loadExternal, 1500);
      loadDevices();
    } catch (err) { (0, shared.toast)(err.message, "attn"); }
    finally { btn.disabled = false; }
  });
  (0, shared.$)("#devices-body").addEventListener("click", async (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    try {
      if (b.dataset.copy) { await copy(b.dataset.copy); (0, shared.toast)("已复制"); }
      else if (b.id === "retry-browser-code") { browserCodeError = false; await loadDevices(); }
      else if (b.dataset.machineDetail !== undefined) await openMachineDetail(b.dataset.machineDetail, b.dataset.machineOpenTab);
      else if (b.dataset.machineBack !== undefined) {
        const top = machineDetail.scrollTop;
        machineDetail = null;
        drawFleetUp();
        (0, shared.$)("#devices-body").scrollTop = top;
      } else if (b.dataset.machineTab && b.dataset.machineTab !== machineDetail.tab) await selectMachineTab(b.dataset.machineTab);
      else if (b.dataset.diagCheck) expandDiagnostic(b.dataset.diagCheck);
      else if (b.dataset.diagAct) {
        const ds = diagnosticStates.get(machineDetail.id);
        switch (b.dataset.diagAct) {
          case "run": await runMachineDiagnostics(); break;
          case "stop": ds.run.abort(); break;
          case "copy": {
            const m = machineList(lastDevices).find((m) => m.id === machineDetail.id);
            await copy(collieDiagnostics.copyReport(m.name, ds.report)); (0, shared.toast)("已复制自检结果");
            break;
          }
          case "command": await copy(collieDiagnostics.verifyCommand); (0, shared.toast)("已复制核对命令"); break;
          case "proxy": expandDiagnostic("proxy", true); break;
          case "disk": await selectMachineTab("disk"); (0, shared.$)("#devices-body").scrollTop = 0; break;
        }
      } else if (b.dataset.mc !== undefined) {
        const id = b.dataset.mc;
        if (!mcOpen.delete(id)) mcOpen.add(id);
        if (lastDevices) (0, shared.$)("#dev-machines").innerHTML = machineCards(lastDevices);
      } else if (b.id === "new-node-code") { await newCode("machine"); loadDevices(); }
      else if (b.dataset.fleetUp === "start") await startFleetUp();
      else if (b.dataset.fleetUp === "retry") await runFleetUp();
      else if (b.dataset.fleetUp === "stop") { fleetUp = null; loadDevices(); }
      else if (b.dataset.update !== undefined) {
        const id = b.dataset.update;
        if (!(await ask({ title: `更新「${b.dataset.name}」上的 Collie？`, ok: "更新", text: `它会下载新版并重启，大约十几秒连不上${id ? "" : "（这是 hub，页面会短暂断开）"}；里面的 agent 不受影响。` }))) return;
        b.disabled = true; b.textContent = "更新中…";
        const r = await (0, shared.api)("/api/update?" + new URLSearchParams(id ? { machine: id } : {}), { body: {} });
        (0, shared.toast)(r.latest ? "已经是最新版" : `已更新到 ${r.version}，正在重启`);
        setTimeout(() => { loadDevices(); checkUpdates(); }, 12000);
      }
      else if (b.dataset.delHub) {
        if (!(await ask({ title: `不再显示「${b.dataset.name}」的会话？`, text: "那个 hub 本身不受影响。", ok: "不再显示" }))) return;
        shared.hubs = (await (0, shared.api)("/api/hubs", { body: { hubs: shared.hubs.filter((h) => h.key !== b.dataset.delHub) } })).hubs;
        await (0, shared.loadHubs)(); loadExternal(); loadHistory(); loadDevices();
      }
      else if (b.dataset.delDev) {
        if (!(await ask({ title: `移除「${b.dataset.name}」？`, text: "它需要重新配对才能再连进来。", ok: "移除", warn: true }))) return;
        await (0, shared.api)(`/api/devices/${encodeURIComponent(b.dataset.delDev)}/delete`, { body: {} });
        machineDisk.forget(b.dataset.delDev);
        diagnosticStates.delete(b.dataset.delDev);
        loadDevices();
      }
    } catch (err) { (0, shared.toast)(err.message, "attn"); }
  });

  // Clipboard API needs a secure context; plain-http LAN addresses fall back.
  async function copy(text) {
    if (!await copyText(text)) throw new Error("复制失败");
  }

  // ───────────────────────────── one agent: header
  // CTX_WARN_PCT: a session this full is close to compacting.
  const CTX_WARN_PCT = 80;
  function renderHead() {
    const v = (0, shared.find)(shared.current);
    if (!v) return;
    (0, shared.markSeen)(v);
    (0, shared.$)("#d-name").textContent = (0, shared.isLocalRouter)(v) ? "Collie 的终端" : v.is_agent ? (0, shared.title)(v) : (0, shared.termName)(v);
    (0, shared.$)("#d-name").title = v.is_agent && v.name && !(0, shared.isLocalRouter)(v) ? `名字：${v.name}` : "";
    (0, shared.$)("#d-kind").textContent = v.is_agent ? (shared.KIND_LABEL[v.kind] || v.kind) : "";
    const role = (0, shared.isWorker)(v.name) ? "Collie 派出" : "";
    (0, shared.$)("#d-worker").hidden = !role;
    (0, shared.$)("#d-worker").textContent = role;
    const st = (0, shared.$)("#d-status");
    st.className = "status " + v.status;
    st.innerHTML = `<span class="dot ${(0, shared.esc)(v.status)}"></span>${(0, shared.esc)(shared.STATUS_LABEL[v.status] || v.status)}`;
    // With more than one computer, say which one it runs on; its own home
    // folder shortens to ~ (big Linux boxes keep homes outside /home).
    const ms = shared.state.machines || [];
    const home = ms.find((m) => m.id === (v.machine || ""))?.home;
    const cwd = home && (v.cwd || "").startsWith(home) ? "~" + v.cwd.slice(home.length) : (0, shared.tilde)(v.cwd);
    (0, shared.$)("#d-cwd").textContent = (ms.length > 1 ? (0, shared.machineName)(v.machine) + " · " : "") + cwd;
    const u = v.context, pct = u?.window ? Math.floor(u.used * 100 / u.window) : 0;
    const dcx = (0, shared.$)("#d-ctx"), dcxHTML = pct ? (0, shared.ctxHTML)(pct, u.used, u.window) : "";
    if (dcx._html !== dcxHTML) { dcx.innerHTML = dcx._html = dcxHTML; dcx.title = dcx.textContent; }
    dcx.classList.toggle("warn", pct >= CTX_WARN_PCT);
    renderSessionChips(v);
    if (shared.view === "pane") (0, shared.maybeRefreshHeaderStatus)();
    // The pane may have shown up before the page knew what it is (a fresh
    // terminal): once it does, switch to the view that fits.
    if (shared.view === "pane" && stream && (0, shared.$)("#viewer").dataset.mode !== curMode()) { closeStream(); resetChat(); resetScreen(); openStream(); }
    (0, shared.$)("#input")._slashPrefetch?.();
    (0, shared.$)("#input").placeholder = (0, shared.isLocalRouter)(v) ? "直接在 Collie 的终端里输入…" : v.is_agent ? `给 ${shared.KIND_LABEL[v.kind] || v.kind} 发消息…` : "输入命令…";
  }

  // Claude's effort picker applies to the current session. Its model chip
  // stays read-only. Codex can switch both through /model.
  const CODEX_INLINE_MODEL = "0.164"; // codex's /model takes a model and --reasoning from here on
  const SWITCH_OK = new Set(["idle", "done", "unknown"]); // a command typed mid-turn would be read as a message
  const VERSIONS_KEEP_MS = 10 * 60e3;
  const agentVers = new Map(); // machine → { t, p: its agents' versions }
  function agentVersions(machine) {
    const have = sysm.get(machine)?.r?.versions;
    if (have) return have;
    const at = agentVers.get(machine);
    if (at && Date.now() - at.t < VERSIONS_KEEP_MS) return at.p;
    const p = (0, shared.api)(`/api/sysmon?machine=${encodeURIComponent(machine)}&since=${Math.ceil(Date.now() / 1000)}`)
      .then((r) => r.versions || {}, () => { agentVers.delete(machine); return {}; });
    agentVers.set(machine, { t: Date.now(), p });
    return p;
  }
  // sess: what the chips show and for which pane; fixed says why they can't
  // change whatever the agent is doing.
  let sess = null, sessSeq = 0, sessBusy = false;
  async function renderSessionChips(v, refresh = false) {
    const kSel = (0, shared.$)("#p-kind"), aSel = (0, shared.$)("#p-alias"), mSel = (0, shared.$)("#p-model"), eSel = (0, shared.$)("#p-effort");
    const w = (0, shared.isWorker)(v.name) ? shared.sup.workers.find((x) => x.name === v.name && !x.ended) : null;
    const run = v.run || w?.run || ["", ""];
    const kind = (0, shared.shortKind)(v.kind), machine = v.machine || "", remote = !!(0, shared.hubOf)(v.pane_id);
    const show = v.is_agent && !(0, shared.isLocalRouter)(v) && shared.AGENT_KINDS.some(([k]) => k === kind);
    const alias = show ? w?.alias || "" : ""; // a task Collie started through an alias
    const key = show ? [v.pane_id, kind, machine, alias, ...run, shared.modelGen].join("|") : "";
    if (sess?.key === key && !refresh) return lockSession();
    const seq = ++sessSeq;
    sess = { key };
    kSel.hidden = mSel.hidden = eSel.hidden = !show;
    aSel.hidden = !alias;
    aSel.innerHTML = alias ? `<span class="pv"><span class="pt">${(0, shared.esc)(alias)}</span></span>` : "";
    if (!refresh) {
      (0, shared.setModelRetry)(mSel, null);
      mSel.disabled = eSel.disabled = true;
      for (const s of [mSel, eSel]) (0, shared.syncPick)(s);
    }
    if (!show) return;
    kSel.innerHTML = `<span class="pv"><span class="pi">${shared.GLYPHS[kind] || shared.GLYPHS.agent}</span><span class="pt">${(0, shared.esc)(shared.KIND_LABEL[kind] || kind)}</span></span>`;
    const [info, vers] = await Promise.all([remote ? {} : (0, shared.modelsFor)(kind, machine, refresh), kind === "codex" && !remote ? agentVersions(machine) : {}]);
    if (seq !== sessSeq) return;
    (0, shared.setModelRetry)(mSel, info, () => renderSessionChips(v, true));
    const own = !run[0], model = run[0] || info.default || "", effort = run[1] || info.default_effort || "";
    const list = [...(info.models || [])];
    if (model && !list.some((m) => m.id === model)) list.unshift({ id: model });
    mSel.innerHTML = (model ? "" : `<option value="" data-short="默认模型" disabled>agent 自己的设置</option>`)
      + list.map((m) => `<option value="${(0, shared.esc)(m.id)}" data-short="${(0, shared.esc)((0, shared.modelName)(m.id))}" data-sub="${(0, shared.esc)([(0, shared.modelName)(m.id) !== m.id ? m.id : "", m.id === model && own ? "agent 自己的设置" : ""].filter(Boolean).join(" · "))}">${(0, shared.esc)((0, shared.modelName)(m.id))}</option>`).join("");
    const effs = (0, shared.effortsOf)(info, list.find((m) => m.id === model));
    const effOpt = (e, extra = "") => `<option value="${(0, shared.esc)(e)}" data-short="思考 · ${(0, shared.esc)(shared.EFFORT_LABEL[e] || e || "默认")}" ${extra}>${(0, shared.esc)(shared.EFFORT_LABEL[e] || e || "agent 自己定")}</option>`;
    eSel.innerHTML = (effs.includes(effort) ? "" : effOpt(effort, effort ? "" : "disabled")) + effs.map((e) => effOpt(e, `data-sub="${(0, shared.esc)(e)}"`)).join("");
    mSel.value = model; eSel.value = effort;
    eSel.hidden = !effs.length;
    for (const s of [mSel, eSel]) (0, shared.syncPick)(s);
    sess = { key, pane: v.pane_id, kind, machine, model, effort: run[1], tip: own ? "agent 自己的设置" : (0, shared.modelName)(run[0]) + (run[1] ? "，思考 " + (shared.EFFORT_LABEL[run[1]] || run[1]) : ""),
      fixed: kind === "agy" ? "Antigravity 在会话里换模型或思考强度会改掉以后新会话的默认，这里只显示"
        : remote ? "另一个 hub 上的会话，到那边去换"
        : kind === "codex" && cmpVer(vers.codex || "0", CODEX_INLINE_MODEL) < 0 ? `Codex ${CODEX_INLINE_MODEL} 起才能在会话里直接换，这台是 ${vers.codex || "未知版本"}` : "",
      missing: !list.length };
    lockSession();
  }
  // The chips change only while the agent rests and no switch is under way.
  function lockSession() {
    const mSel = (0, shared.$)("#p-model"), eSel = (0, shared.$)("#p-effort");
    if (!sess?.pane) return;
    const claude = sess.kind === "claude", status = (0, shared.find)(sess.pane)?.status;
    const why = sess.fixed || (sessBusy ? "正在换…" : status === "blocked" || status === "waiting" ? "请先处理会话里的待确认事项"
      : SWITCH_OK.has(status) && (!claude || status !== "unknown") ? "" : "agent 正在忙，停下来再换");
    const modelWhy = claude ? "Claude 模型在这里仅显示" : why || (sess.missing && !mSel._modelRetry ? "没读到模型列表" : "");
    const modelTitle = modelWhy || `换这个会话的模型（现在用的：${sess.tip}）`;
    const effortTitle = why || (sess.missing ? "没读到模型列表" : "") || (claude ? "切换思考强度，仅对当前会话生效" : "换这个会话的思考强度");
    const inhibitedEffort = !!why || sess.missing;
    if (mSel.title === modelTitle && eSel.title === effortTitle && mSel.disabled === !!modelWhy && eSel.disabled === inhibitedEffort) return;
    mSel.disabled = !!modelWhy; eSel.disabled = inhibitedEffort;
    mSel.title = modelTitle; eSel.title = effortTitle;
    for (const s of [mSel, eSel]) (0, shared.syncPick)(s);
  }
  async function switchSession(change) {
    const s = sess;
    if (!s?.pane || sessBusy) return;
    const to = { model: change.model ?? s.model, effort: change.effort ?? s.effort };
    // A new model may not have the old level; its own default then.
    if (change.model && to.effort) {
      const info = await (0, shared.modelsFor)(s.kind, s.machine);
      const effs = (0, shared.effortsOf)(info, (info.models || []).find((m) => m.id === to.model));
      if (effs.length && !effs.includes(to.effort)) to.effort = effs.includes(info.default_effort) ? info.default_effort : effs[0];
    }
    sessBusy = true; lockSession();
    try {
      const result = await (0, shared.api)((0, shared.paneURL)(s.pane, "model"), { body: { kind: s.kind, ...to, from: [s.model, s.effort || ""] } });
      const v = (0, shared.find)(s.pane);
      if (s.kind === "claude") {
        if (v) v.run = [v.run?.[0] || "", result.effort];
        (0, shared.toast)(`当前会话的思考强度已切到 ${shared.EFFORT_LABEL[result.effort] || result.effort}`);
        return;
      }
      if (v) v.run = [to.model, to.effort];
      (0, shared.toast)(`已在会话里切到 ${(0, shared.modelName)(to.model)}${to.effort ? " · 思考 " + (shared.EFFORT_LABEL[to.effort] || to.effort) : ""}`);
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
      if (sess === s) sess = { key: "" }; // show what it was again
    } finally {
      sessBusy = false;
      const v = (0, shared.find)(shared.current);
      if (v) renderSessionChips(v);
    }
  }
  (0, shared.$)("#p-model").addEventListener("change", (e) => switchSession({ model: e.target.value }));
  (0, shared.$)("#p-effort").addEventListener("change", (e) => switchSession({ effort: e.target.value }));

  // ───────────────────────────── one agent: streams
  const defaultMode = () => shared.store.get("mode2", "chat");
  const PANE_MODE_LIMIT = 200;
  const paneModes = () => new Map(shared.store.get("paneModes", []));
  const paneMode = (pane) => paneModes().get(pane) || defaultMode();
  function rememberPaneMode(pane, mode) {
    const modes = paneModes();
    const choice = mode || modes.get(pane);
    if (!choice) return;
    modes.delete(pane);
    modes.set(pane, choice);
    shared.store.set("paneModes", [...modes].slice(-PANE_MODE_LIMIT));
  }
  function migratePaneModes() {
    const prefix = "collie.paneMode:";
    try {
      const keys = Object.keys(localStorage).filter((key) => key.startsWith(prefix));
      if (!keys.length) return;
      const old = new Map();
      for (const key of keys) {
        const pane = key.slice(prefix.length), mode = shared.store.get(key.slice("collie.".length));
        if (pane && pane !== "null" && ["chat", "screen", "log"].includes(mode)) old.set(pane, mode);
      }
      for (const [pane, mode] of paneModes()) {
        old.delete(pane);
        old.set(pane, mode);
      }
      localStorage.setItem("collie.paneModes", JSON.stringify([...old].slice(-PANE_MODE_LIMIT)));
      for (const key of keys) localStorage.removeItem(key);
    } catch (err) { console.warn("migrating pane view preferences:", err); }
  }
  migratePaneModes();
  let stream = null;
  let term = null;
  let size = { cols: 0, rows: 0 };
  let prevScreenLines = null;
  let sseScreenLines = null;
  let pendingScreen = null;
  let screenFresh = true;
  let screenWheel = false; // the frame says: hand the wheel to the program (paneWheel)
  let screenKind = "";
  let screenCursor = false;
  const screenCache = window.collieScreenCache.createScreenCache();
  let scrollSyncTimer = null;
  let topProbeTimer = null;
  let pageUpBusy = false;
  let homeFollowups = 0;
  let homeFollowupBusy = false;
  let lastSseSeq = 0, lastScreenRevision = 0;
  let wheelGen = 0;
  let pendingScrollPerf = null;
  let lastWheelRtt = 80;
  let screenPrependGen = 0;
  const screenPerfLog = (window.__collieScreenPerf = []);
  const wheelUp = window.collieWheel.tracker(); // how far that turned the program's view up
  // Wheel reports go out BURST at a time, strictly one request in flight
  // (wheel.js sender), without waiting behind unrelated sendChain work. Upward
  // wheel sends ask the server to return the updated frame inline as a compact
  // diff (wait: true, diff: true, base_seq) so cold misses over remote hubs
  // finish in 1 RTT and fit in a single TCP segment.
  const wheelOut = window.collieWheel.sender((pane, text) => {
    const isUp = text.includes("\x1b[<64;");
    const genBefore = screenPrependGen;
    const wg = wheelGen;
    const tSent = performance.now();
    return postScreenText(pane, text, isUp)
      .then((frame) => {
        const rtt = performance.now() - tSent;
        lastWheelRtt = lastWheelRtt * 0.6 + rtt * 0.4;
        if (wg !== wheelGen || pane !== shared.current || curMode() !== "screen") return;
        if (frame) paintScreenFrame(frame);
        if (isUp && screenPrependGen === genBefore) {
          armTopProbe(Math.max(400, Math.round(lastWheelRtt * 1.5 + 220)));
        }
      })
      .catch((e) => { if (e?.name !== "TimeoutError" && e?.name !== "AbortError") (0, shared.toast)(e.message); });
  });
  function cancelScreenScrollTimers() {
    wheelGen++;
    clearTimeout(scrollSyncTimer); scrollSyncTimer = null;
    clearTimeout(topProbeTimer); topProbeTimer = null;
    pendingScrollPerf = null;
    pageUpBusy = false;
    homeFollowups = 0;
    homeFollowupBusy = false;
  }
  function setScreenWheel(on) {
    const want = !!on;
    const v = (0, shared.$)("#viewer");
    if (want) v.dataset.wheel = "1"; else delete v.dataset.wheel;
    if (screenWheel !== want) {
      screenWheel = want;
      fitTerm();
    }
  }
  function recordScreenPerf(entry) {
    screenPerfLog.push(entry);
    if (screenPerfLog.length > 80) screenPerfLog.shift();
  }

  // A plain shell has no conversation to show, so it opens on the screen.
  const isShell = () => { const v = (0, shared.find)(shared.current); return !!v && !v.is_agent; };
  let shellMode = null; // a shell's own pick; never overwrites the agent default
  const curMode = () => {
    const fallback = defaultMode();
    if (shared.view !== "pane" || !shared.current) return fallback;
    return isShell() ? (shellMode || (fallback === "chat" ? "screen" : fallback)) : paneMode(shared.current);
  };
  function applyMode() {
    const m = curMode();
    (0, shared.$)("#viewer").dataset.mode = m;
    (0, shared.$)("#detail").classList.toggle("chat-mode", m === "chat");
    (0, shared.$)("#detail").classList.toggle("shell", isShell());
    if (m === "chat") hideJump();
    (0, shared.$$)("#mode-seg button").forEach((b) => {
      b.classList.toggle("on", b.dataset.mode === m);
      if (b.dataset.mode === "chat") b.hidden = isShell();
    });
  }
  function setMode(m) {
    if (shared.view !== "pane" || !shared.current) return;
    if (isShell()) shellMode = m; else rememberPaneMode(shared.current, m);
    applyMode();
    closeStream(); resetChat(); resetScreen(); openStream();
  }
  (0, shared.$$)("#mode-seg button").forEach((b) => b.addEventListener("click", () => setMode(b.dataset.mode)));

  const screenNearBottom = () => {
    const el = (0, shared.$)("#screen");
    return el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  };
  function hideJump() {
    const j = (0, shared.$)("#jump");
    if (j.hidden) return;
    const hadFocus = document.activeElement === j;
    j.hidden = true;
    if (hadFocus) (curMode() === "screen" ? (0, shared.$)("#screen") : (0, shared.$)("#log"))?.focus({ preventScroll: true });
  }
  function resetScreen() {
    prevScreenLines = null;
    sseScreenLines = null;
    lastSseSeq = lastScreenRevision = 0;
    pendingScreen = null;
    setTermLook(null);
    screenFresh = true;
    screenKind = "";
    screenCursor = false;
    setScreenWheel(false);
    cancelScreenScrollTimers();
    screenCache.reset();
    size = { cols: 0, rows: 0 };
    const sb = (0, shared.$)("#screen-sb");
    if (sb) sb.hidden = true;
    hideJump();
    if (term) {
      term.reset();
      (0, shared.$)("#screen").scrollTop = 0;
      (0, shared.$)("#screen").scrollLeft = 0;
    }
  }

  let termScript;
  function loadTermScript() {
    if (!termScript) {
      termScript = new Promise((resolve, reject) => {
        const script = document.createElement("script");
        script.src = "vendor/xterm.js";
        const failed = () => {
          script.remove();
          reject(new Error("终端组件加载失败"));
        };
        script.onload = () => window.Terminal ? resolve() : failed();
        script.onerror = failed;
        document.head.append(script);
      }).catch((err) => {
        termScript = null;
        throw err;
      });
    }
    return termScript;
  }
  function ensureTerm() {
    if (term || !window.Terminal) return;
    const css = getComputedStyle(document.documentElement);
    term = new Terminal({
      cols: 120, rows: 40, fontFamily: css.getPropertyValue("--mono"), fontSize: 13, lineHeight: 1.15,
      // The pane's cursor (marked in the frame): blinking while you type
      // into it, an outline otherwise.
      cursorBlink: true, cursorStyle: "block", cursorInactiveStyle: "outline",
      scrollback: 0, allowTransparency: true, theme: termTheme(),
    });
    // Native #screen handles 2D scrolling: never translate wheel into Up/Down
    // arrow keys (\x1b[A/\x1b[B) or let xterm cancel horizontal touch pans.
    term.attachCustomWheelEventHandler(() => false);
    (0, shared.$)("#screen").addEventListener("touchmove", (e) => e.stopPropagation(), { capture: true, passive: true });
    forwardScroll();
    term.open((0, shared.$)("#screen"));
    term.onData((d) => { noteScreenActivity(); typeIntoPane(d); });
    term.onSelectionChange(() => {
      if (!term.hasSelection() && pendingScreen && curMode() === "screen") {
        const p = pendingScreen;
        pendingScreen = null;
        paintScreenFrame(p);
      }
    });
    // The terminal is the input: tap or click it and type. (A drag that
    // selected text, or scrolled the screen sideways, isn't a tap.)
    (0, shared.$)("#screen").addEventListener("click", () => { if (!term.hasSelection()) term.focus(); });
    for (const ev of ["pointerdown", "touchstart", "wheel", "keydown"]) {
      (0, shared.$)("#screen").addEventListener(ev, noteScreenActivity, { passive: true });
    }
    term.textarea?.setAttribute("enterkeyhint", "enter");
    term.textarea?.addEventListener("focus", () => { (0, shared.$)("#viewer").classList.add("typing"); noteScreenActivity(); });
    term.textarea?.addEventListener("blur", () => (0, shared.$)("#viewer").classList.remove("typing"));
    addEventListener("collie:theme", () => {
      term.options.theme = termTheme();
      term.options.fontFamily = getComputedStyle(document.documentElement).getPropertyValue("--mono");
      fitTerm();
      scheduleScreenResize();
    });
    if (typeof ResizeObserver !== "undefined") {
      new ResizeObserver(() => {
        if (curMode() === "screen") { fitTerm(); scheduleScreenResize(); }
      }).observe((0, shared.$)("#screen"));
    }
    document.fonts?.ready?.then(() => {
      if (curMode() === "screen") { fitTerm(); scheduleScreenResize(); }
    });
  }
  function updateScreenScrollbar() {
    const sbEl = (0, shared.$)("#screen-sb"), thumb = (0, shared.$)("#screen-sb-thumb");
    if (!sbEl || !thumb) return;
    if (!screenWheel || curMode() !== "screen") {
      sbEl.hidden = true;
      return;
    }
    const sb = screenCache.scrollbar();
    if (!sb.visible) {
      sbEl.hidden = true;
      hideJump();
      return;
    }
    sbEl.hidden = false;
    const trackH = sbEl.clientHeight || 1;
    const thumbH = Math.max(28, Math.min(trackH, Math.round(trackH * sb.thumbRatio)));
    const maxTop = Math.max(0, trackH - thumbH);
    thumb.style.height = thumbH + "px";
    thumb.style.top = Math.round(maxTop * sb.ratio) + "px";
    sbEl.dataset.ratio = sb.ratio.toFixed(3);
    sbEl.dataset.cached = String(sb.cached);
    sbEl.dataset.total = String(sb.total);
    if (sb.atBottom) hideJump(); else (0, shared.$)("#jump").hidden = false;
  }

  function sendScreenHome() {
    if (!shared.current) return;
    if (homeFollowupBusy) {
      screenCache.returnToLive();
      updateScreenScrollbar();
      return;
    }
    cancelScreenScrollTimers();
    wheelOut.drop();
    const home = wheelUp.home();
    const pane = home?.pane || shared.current;
    const text = home?.text || window.collieWheel.HOME_SEQ;
    homeFollowups = 6;
    homeFollowupBusy = true;
    screenCache.returnToLive();
    postScreenText(pane, text)
      .then((frame) => {
        homeFollowupBusy = false;
        if (pane !== shared.current || curMode() !== "screen") return;
        if (frame) paintScreenFrame(frame);
      })
      .catch((e) => { homeFollowupBusy = false; if (e?.name !== "TimeoutError" && e?.name !== "AbortError") (0, shared.toast)(e.message); });
    updateScreenScrollbar();
  }

  function sendScreenPageUp(count = 1) {
    if (!shared.current || pageUpBusy) return;
    homeFollowups = 0;
    pageUpBusy = true;
    const n = Math.min(6, Math.max(1, count | 0));
    const pane = shared.current;
    const genBefore = screenPrependGen;
    const wg = wheelGen;
    const tSent = performance.now();
    wheelUp.scrolled(pane, -n * Math.max(10, (size.rows || 40) - 8));
    postScreenText(pane, window.collieWheel.PAGE_UP.repeat(n))
      .then((frame) => {
        const rtt = performance.now() - tSent;
        lastWheelRtt = lastWheelRtt * 0.6 + rtt * 0.4;
        if (wg !== wheelGen || pane !== shared.current || curMode() !== "screen") return;
        if (frame) paintScreenFrame(frame);
        if (screenPrependGen === genBefore) {
          armTopProbe(Math.max(400, Math.round(lastWheelRtt * 1.5 + 220)));
        }
      })
      .catch((e) => { if (e?.name !== "TimeoutError" && e?.name !== "AbortError") (0, shared.toast)(e.message); })
      .finally(() => { pageUpBusy = false; });
  }

  function armTopProbe(delayMs = 450) {
    clearTimeout(topProbeTimer);
    topProbeTimer = setTimeout(() => {
      topProbeTimer = null;
      if (screenCache.noteNoChangeAfterUp()) {
        pendingScrollPerf = null;
        updateScreenScrollbar();
      }
    }, delayMs);
  }

  function scheduleAgentSync(syncDelta) {
    clearTimeout(scrollSyncTimer);
    if (!syncDelta || !shared.current) return;
    scrollSyncTimer = setTimeout(() => {
      scrollSyncTimer = null;
      if (!shared.current || !screenWheel || curMode() !== "screen") return;
      const st = screenCache.state();
      if (st.atBottom) {
        if (st.agentTop < Math.max(0, st.cached - (st.bodyRows || 1))) sendScreenHome();
        return;
      }
      const delta = st.viewTop - st.agentTop;
      if (!delta) return;
      const ticks = Math.sign(delta) * Math.max(1, Math.round(Math.abs(delta) / (st.linesPerTick || 1)));
      wheelUp.scrolled(shared.current, ticks);
      wheelOut.scroll(shared.current, ticks, size.cols, size.rows);
      screenCache.noteAgentSync(ticks);
    }, 85);
  }

  function paintScreenLines(lines, cols, paneRows, cursor, { stick = false, savedTop = 0, perf = null } = {}) {
    if (!term) return false;
    const el = (0, shared.$)("#screen");
    const rows = screenWheel ? Math.max(paneRows || 1, lines.length) : Math.max(1, lines.length);
    const dimChanged = cols !== size.cols || paneRows !== size.rows;
    if (dimChanged) size = { cols, rows: paneRows };
    const full = !prevScreenLines || cols !== term.cols || rows < term.rows;
    if (cols !== term.cols || rows !== term.rows) {
      if (full) term.reset();
      term.resize(cols, rows);
    }
    if (dimChanged) fitTerm();
    let out = "";
    for (let r = 0; r < rows; r++) {
      const line = lines[r] ?? "";
      if (full || prevScreenLines[r] !== line) out += `\x1b[${r + 1};1H\x1b[0m\x1b[2K${line}`;
    }
    // The frame saved the cursor (ESC 7) where the pane's is; an unchanged
    // row keeps what it saved last time.
    if (out) out = "\x1b[?25l\x1b[?7l" + out + (cursor ? "\x1b8\x1b[0m\x1b[?25h" : "");
    prevScreenLines = lines.length === rows ? lines.slice() : Array.from({ length: rows }, (_, r) => lines[r] ?? "");
    screenFresh = false;
    const finishScroll = () => {
      if (screenWheel) {
        // Fullscreen agents fit inside #screen (no vertical bounce back to
        // scrollHeight when scrollHeight - clientHeight < 40).
        if (el.scrollHeight <= el.clientHeight + 2) el.scrollTop = 0;
        updateScreenScrollbar();
        return;
      }
      if (stick) {
        el.scrollTop = el.scrollHeight;
        hideJump();
      } else {
        el.scrollTop = savedTop;
        if (screenNearBottom()) hideJump(); else (0, shared.$)("#jump").hidden = false;
      }
    };
    if (!out) { finishScroll(); return false; }
    term.write(out, () => {
      finishScroll();
      if (perf) {
        const domMs = performance.now() - perf.t0;
        requestAnimationFrame(() => {
          finishScroll();
          recordScreenPerf({
            kind: screenKind,
            hit: perf.hit,
            domMs,
            paintMs: performance.now() - perf.t0,
            sseMs: perf.sseMs ?? 0,
            cached: screenCache.state().cached,
          });
        });
      } else {
        requestAnimationFrame(finishScroll);
      }
    });
    return true;
  }

  // An agent drawing fullscreen keeps its history to itself, so once the
  // page can't scroll any further that way, the wheel or a finger's drag
  // scrolls the local frame cache immediately (< 5ms on hit) and syncs /
  // prefetches the real agent with short SGR wheel reports.
  function forwardScroll() {
    const el = (0, shared.$)("#screen");
    const lineH = () => term.options.fontSize * term.options.lineHeight;
    const atEdge = (dy) => {
      if (screenWheel && el.scrollHeight <= el.clientHeight + 2) return true;
      return dy < 0 ? el.scrollTop <= 0 : el.scrollHeight - el.scrollTop - el.clientHeight <= 1;
    };
    const on = () => screenWheel && curMode() === "screen";
    let rest = 0;
    // dy < 0 is toward older output.
    const scrollPane = (dy) => {
      if (rest && Math.sign(rest) !== Math.sign(dy)) rest = 0;
      rest += dy;
      const n = Math.trunc(rest / lineH());
      if (!n) return;
      rest -= n * lineH();
      if (n < 0) homeFollowups = 0;
      const t0 = performance.now();
      const res = screenCache.scroll(n, t0);
      if (res.renderLines) {
        const st = screenCache.state();
        paintScreenLines(res.renderLines, size.cols || term.cols, size.rows || term.rows, st.atBottom ? screenCursor : false, {
          perf: { t0, hit: res.hit, sseMs: 0 },
        });
        updateScreenScrollbar();
      }
      if (res.goHome) {
        sendScreenHome();
        return;
      }
      if (res.sendTicks) {
        clearTimeout(scrollSyncTimer);
        scrollSyncTimer = null;
        clearTimeout(topProbeTimer);
        topProbeTimer = null;
        if (!res.hit) pendingScrollPerf = { t0, hit: false };
        wheelUp.scrolled(shared.current, res.sendTicks);
        wheelOut.scroll(shared.current, res.sendTicks, size.cols, size.rows);
      } else if (res.syncDelta) {
        scheduleAgentSync(res.syncDelta);
      }
    };
    el.addEventListener("wheel", (e) => {
      if (!on() || !e.deltaY || Math.abs(e.deltaX) > Math.abs(e.deltaY) || !atEdge(e.deltaY)) return;
      e.preventDefault();
      scrollPane(e.deltaMode === 1 ? e.deltaY * lineH() : e.deltaMode === 2 ? e.deltaY * el.clientHeight : e.deltaY);
    }, { passive: false });
    // Real right-edge scrollbar: click track or drag thumb smoothly.
    const sbEl = (0, shared.$)("#screen-sb"), thumb = (0, shared.$)("#screen-sb-thumb");
    if (sbEl && thumb) {
      let dragging = false, grabFrac = 0.5, lastDragPageAt = 0;
      const ratioFromY = (clientY) => {
        const rect = sbEl.getBoundingClientRect();
        if (clientY <= rect.top + 6) return 0;
        if (clientY >= rect.bottom - 6) return 1;
        const th = thumb.offsetHeight || 28;
        const maxTop = Math.max(1, rect.height - th);
        const grabOff = grabFrac * th;
        return Math.max(0, Math.min(1, (clientY - rect.top - grabOff) / maxTop));
      };
      const scrubTo = (ratio) => {
        if (!on()) return;
        const t0 = performance.now();
        const res = screenCache.scrollToRatio(ratio, t0);
        if (res.renderLines) {
          paintScreenLines(res.renderLines, size.cols || term.cols, size.rows || term.rows, res.goHome ? screenCursor : false, {
            perf: { t0, hit: true, sseMs: 0 },
          });
          updateScreenScrollbar();
        }
        if (res.goHome) {
          sendScreenHome();
        } else if (res.pageUp) {
          clearTimeout(scrollSyncTimer); scrollSyncTimer = null;
          clearTimeout(topProbeTimer); topProbeTimer = null;
          wheelOut.drop();
          if (t0 - lastDragPageAt > 60) {
            lastDragPageAt = t0;
            sendScreenPageUp(res.pageUp);
          }
        } else if (res.sendTicks) {
          clearTimeout(scrollSyncTimer); scrollSyncTimer = null;
          clearTimeout(topProbeTimer); topProbeTimer = null;
          wheelUp.scrolled(shared.current, res.sendTicks);
          wheelOut.scroll(shared.current, res.sendTicks, size.cols, size.rows);
        } else if (res.syncDelta) {
          scheduleAgentSync(res.syncDelta);
        }
      };
      sbEl.addEventListener("pointerdown", (e) => {
        if (!on() || e.button !== 0) return;
        e.preventDefault();
        const tr = thumb.getBoundingClientRect();
        grabFrac = (e.clientY >= tr.top && e.clientY <= tr.bottom && tr.height > 0)
          ? (e.clientY - tr.top) / tr.height
          : 0.5;
        dragging = true;
        sbEl.classList.add("drag");
        sbEl.setPointerCapture?.(e.pointerId);
        scrubTo(ratioFromY(e.clientY));
      });
      sbEl.addEventListener("pointermove", (e) => {
        if (!dragging) return;
        e.preventDefault();
        scrubTo(ratioFromY(e.clientY));
      });
      const endDrag = (e) => {
        if (!dragging) return;
        dragging = false;
        sbEl.classList.remove("drag");
        try { sbEl.releasePointerCapture?.(e.pointerId); } catch {}
      };
      sbEl.addEventListener("pointerup", endDrag);
      sbEl.addEventListener("pointercancel", endDrag);
      sbEl.addEventListener("wheel", (e) => {
        if (!on() || !e.deltaY) return;
        e.preventDefault();
        scrollPane(e.deltaMode === 1 ? e.deltaY * lineH() : e.deltaMode === 2 ? e.deltaY * el.clientHeight : e.deltaY);
      }, { passive: false });
    }
    // A drag goes one way: sideways stays the page's (a phone pans a wide
    // screen); up and down scroll the page first, the program after.
    let x0 = 0, y0 = 0, axis = null;
    el.addEventListener("touchstart", (e) => {
      if (e.touches.length !== 1) { axis = "x"; return; }
      ({ clientX: x0, clientY: y0 } = e.touches[0]);
      axis = null;
      rest = 0;
    }, { capture: true, passive: true });
    el.addEventListener("touchmove", (e) => {
      if (!on() || e.touches.length !== 1 || axis === "x") return;
      const { clientX: x, clientY: y } = e.touches[0];
      if (!axis) {
        if (Math.hypot(x - x0, y - y0) < 8) return;
        axis = Math.abs(y - y0) > Math.abs(x - x0) ? "y" : "x";
        if (axis === "x") return;
      }
      const dy = y0 - y;
      y0 = y;
      if (!atEdge(dy)) return;
      if (e.cancelable) e.preventDefault();
      scrollPane(dy);
    }, { capture: true, passive: false });
  }
  // The viewer's terminal colours: the skin's, or the terminal an agent
  // drew for (data-term, app.css).
  function termTheme() {
    const css = getComputedStyle((0, shared.$)("#viewer"));
    const fg = css.getPropertyValue("--term-fg").trim(), bg = css.getPropertyValue("--term-bg").trim();
    return { background: "rgba(0,0,0,0)", foreground: fg, cursor: fg, cursorAccent: bg, selectionBackground: "rgba(127,127,127,.3)" };
  }
  function setTermLook(kind) {
    const v = (0, shared.$)("#viewer"), want = kind === "codex" ? kind : "";
    if ((v.dataset.term || "") === want) return;
    if (want) v.dataset.term = want; else delete v.dataset.term;
    if (term) term.options.theme = termTheme();
  }
  // On narrow screens, ask herdr (via POST /api/panes/{id}/resize) to reflow
  // the pane's PTY to whatever columns fit at a readable 12–13px font size, and
  // restore the original geometry on leave, background, wide resize, or idle.
  // If a pane stays wider than fits (e.g. demo or older node), keep readable
  // text with sideways scroll and offer #term-fit (全览/放大).
  const narrowScreen = matchMedia("(max-width: 760px)");
  const SCREEN_RESIZE_DEBOUNCE_MS = 120;
  const SCREEN_RESIZE_IDLE_MS = 120_000;
  const screenResize = {
    pane: "", cols: 0, rows: 0, width: 0, height: 0,
    idleTimer: null, debounceTimer: null, idleReleased: false,
  };
  const readableTermFs = (availW) => (availW < 500 ? 12 : 13);
  function screenAvailBox() {
    const el = (0, shared.$)("#screen");
    if (!el) return null;
    const cs = getComputedStyle(el);
    const padX = parseFloat(cs.paddingLeft) + parseFloat(cs.paddingRight);
    const padY = parseFloat(cs.paddingTop) + parseFloat(cs.paddingBottom);
    return { el, padX, padY, availW: el.clientWidth - padX, availH: el.clientHeight - padY };
  }
  function screenCellSize(fs) {
    const curFs = term?.options?.fontSize || 13;
    const cell = term?._core?._renderService?.dimensions?.css?.cell;
    const scale = curFs > 0 ? fs / curFs : 1;
    const w = cell?.width > 0 ? cell.width * scale : fs * 0.602;
    const h = cell?.height > 0 ? cell.height * scale : fs * (term?.options?.lineHeight || 1.15) * 1.24;
    return { w, h };
  }
  function computeScreenResizeTarget() {
    if (!term || shared.view !== "pane" || !shared.current || curMode() !== "screen") return null;
    if (document.hidden || !narrowScreen.matches || shared.store.get("term-overview", false)) return null;
    const box = screenAvailBox();
    if (!box || box.availW <= 40 || box.availH <= 40) return null;
    const targetFs = readableTermFs(box.availW);
    const cell = screenCellSize(targetFs);
    const cols = Math.max(30, Math.min(200, Math.floor((box.availW - 2) / cell.w)));
    let rows = Math.max(16, Math.min(120, Math.floor((box.availH - 2) / cell.h)));
    // Virtual keyboard shrinks viewport height without changing width: keep the
    // existing row count so fullscreen TUIs do not redraw and drop history.
    const kbOpen = document.documentElement.classList.contains("kb-open") || !!(0, shared.$)("#viewer")?.classList.contains("typing");
    const sameWidth = screenResize.pane === shared.current && screenResize.rows > 0 && Math.abs(box.availW - screenResize.width) < 12;
    if (sameWidth && (kbOpen || (box.availH < screenResize.height - 80 && rows < screenResize.rows))) {
      rows = screenResize.rows;
    }
    return { cols, rows, availW: box.availW, availH: box.availH, targetFs };
  }
  function armScreenResizeIdle() {
    clearTimeout(screenResize.idleTimer);
    screenResize.idleTimer = null;
    if (!screenResize.pane) return;
    screenResize.idleTimer = setTimeout(() => {
      screenResize.idleReleased = true;
      restoreScreenSize();
    }, SCREEN_RESIZE_IDLE_MS);
  }
  function noteScreenActivity() {
    if (screenResize.pane) {
      armScreenResizeIdle();
      return;
    }
    if (screenResize.idleReleased && shared.view === "pane" && shared.current && curMode() === "screen" && narrowScreen.matches && !document.hidden) {
      screenResize.idleReleased = false;
      scheduleScreenResize(0);
    }
  }
  function restoreScreenSize(keepalive = false, clearIdle = false) {
    clearTimeout(screenResize.debounceTimer);
    screenResize.debounceTimer = null;
    clearTimeout(screenResize.idleTimer);
    screenResize.idleTimer = null;
    if (clearIdle) screenResize.idleReleased = false;
    const pane = screenResize.pane;
    screenResize.pane = "";
    screenResize.cols = screenResize.rows = screenResize.width = screenResize.height = 0;
    if (!pane) return;
    postPane(pane, "resize", { restore: true }, { keepalive, timeoutMs: 3000 }).catch(() => {});
  }
  function applyScreenResize() {
    screenResize.debounceTimer = null;
    const t = computeScreenResizeTarget();
    if (!t) {
      if (screenResize.pane) restoreScreenSize();
      return;
    }
    const pane = shared.current;
    if (screenResize.pane === pane && screenResize.cols === t.cols && screenResize.rows === t.rows) {
      screenResize.width = t.availW;
      screenResize.height = Math.max(screenResize.height, t.availH);
      return;
    }
    if (screenResize.pane && screenResize.pane !== pane) restoreScreenSize();
    screenResize.pane = pane;
    screenResize.cols = t.cols;
    screenResize.rows = t.rows;
    screenResize.width = t.availW;
    screenResize.height = t.availH;
    screenResize.idleReleased = false;
    armScreenResizeIdle();
    postPane(pane, "resize", { cols: t.cols, rows: t.rows }, { timeoutMs: 4000 }).catch(() => {
      if (screenResize.pane === pane) {
        clearTimeout(screenResize.idleTimer);
        screenResize.idleTimer = null;
        screenResize.pane = "";
        screenResize.cols = screenResize.rows = screenResize.width = screenResize.height = 0;
      }
    });
  }
  function scheduleScreenResize(delay = SCREEN_RESIZE_DEBOUNCE_MS, force = false) {
    clearTimeout(screenResize.debounceTimer);
    screenResize.debounceTimer = null;
    if (force) screenResize.idleReleased = false;
    if (shared.view !== "pane" || !shared.current || curMode() !== "screen" || document.hidden || !narrowScreen.matches || shared.store.get("term-overview", false)) {
      if (screenResize.pane) restoreScreenSize();
      return;
    }
    if (screenResize.idleReleased) return;
    if (delay <= 0) { applyScreenResize(); return; }
    screenResize.debounceTimer = setTimeout(applyScreenResize, delay);
  }
  function fitTerm() {
    if (!term || !size.cols) return;
    const box = screenAvailBox();
    if (!box || box.availW <= 0) return;
    const { el, padX, padY, availW, availH } = box;
    const was = screenNearBottom();
    const fitW = Math.floor((availW / size.cols / 0.602) * 2) / 2;
    const overview = shared.store.get("term-overview", false);
    const minRead = narrowScreen.matches ? readableTermFs(availW) : 11;
    const maxFs = narrowScreen.matches && !overview ? Math.min(14, Math.max(fitW, minRead)) : Math.max(4.5, Math.min(14, fitW));
    let fs = maxFs;
    // Fullscreen agents (screenWheel) own their scrollback: measure xterm's
    // real cell height (font glyph ascent+descent × lineHeight) and fit all
    // pane rows inside #screen vertically so no viewport clips the bottom row.
    const fitVert = !!(screenWheel && size.rows && (!narrowScreen.matches || overview) && availH > 40);
    const measureColsW = () => {
      const cellW = term._core?._renderService?.dimensions?.css?.cell?.width;
      if (cellW > 0) return cellW * size.cols;
      const rowsEl = el.querySelector(".xterm-rows");
      return rowsEl ? rowsEl.getBoundingClientRect().width : 0;
    };
    const measureRowsH = () => {
      const cellH = term._core?._renderService?.dimensions?.css?.cell?.height;
      if (cellH > 0) return cellH * size.rows;
      const rowsEl = el.querySelector(".xterm-rows");
      return rowsEl ? rowsEl.getBoundingClientRect().height : 0;
    };
    if (fitVert) {
      const est = Math.floor(((availH / size.rows) / (term.options.lineHeight * 1.24)) * 2) / 2;
      if (est >= 7) fs = Math.min(fs, est);
    }
    const prevFs = term.options.fontSize;
    if (term.options.fontSize !== fs) term.options.fontSize = fs;
    if (narrowScreen.matches && !overview && fitW >= minRead) {
      // Keep reflowed narrow panes inside availW even when real glyph width is
      // slightly wider than 0.602em, without shrinking below readable size.
      for (let i = 0; i < 6 && fs > minRead; i++) {
        if (measureColsW() <= availW + 0.5 && el.scrollWidth <= el.clientWidth) break;
        fs = Math.max(minRead, fs - 0.5);
        term.options.fontSize = fs;
      }
    }
    if (fitVert) {
      // Closed-loop exact fit: step up if we were conservative, then step down
      // until the real measured terminal height fits inside availH with 0 clip.
      for (let i = 0; i < 4 && fs + 0.5 <= maxFs; i++) {
        const tryFs = fs + 0.5;
        term.options.fontSize = tryFs;
        if (measureRowsH() <= availH && el.scrollHeight <= el.clientHeight) fs = tryFs;
        else { term.options.fontSize = fs; break; }
      }
      for (let i = 0; i < 10 && fs > 7; i++) {
        if (measureRowsH() <= availH && el.scrollHeight <= el.clientHeight) break;
        fs = Math.max(7, fs - 0.5);
        term.options.fontSize = fs;
      }
    }
    if (term.options.fontSize !== prevFs || fitVert) {
      if (was && !screenWheel) requestAnimationFrame(() => { el.scrollTop = el.scrollHeight; hideJump(); });
      else if (screenWheel) requestAnimationFrame(() => { if (el.scrollHeight <= el.clientHeight + 2) el.scrollTop = 0; updateScreenScrollbar(); });
    }
    (0, shared.$)("#term-fit").textContent = overview ? "放大" : "全览";
    (0, shared.$)("#term-fit").hidden = !narrowScreen.matches || fitW >= 11;
  }
  addEventListener("resize", () => { if (curMode() === "screen") { fitTerm(); scheduleScreenResize(); } });
  addEventListener("pagehide", () => restoreScreenSize(true));
  (0, shared.$)("#term-fit").addEventListener("click", () => {
    shared.store.set("term-overview", !shared.store.get("term-overview", false));
    fitTerm();
    scheduleScreenResize(0);
  });
  (0, shared.$)("#term-kbd").addEventListener("click", () => term?.focus());

  const PANE_RETRY_START_MS = 1000, PANE_RETRY_MAX_MS = 5000;
  function setPaneRetry(retrying) {
    const status = (0, shared.$)("#pane-reconnect"), label = retrying ? "重连中" : "";
    if (status.textContent !== label) status.textContent = label;
  }
  function openPaneStream(source, bind) {
    stream?.close();
    setPaneRetry(false);
    let timer = null, retries = 0;
    const pane = stream = { es: null, close, retryNow };
    function close() {
      clearTimeout(timer);
      timer = null;
      const es = pane.es;
      pane.es = null;
      es?.close();
    }
    function retryNow() {
      if (timer !== null) start();
    }
    function start() {
      if (stream !== pane) return;
      close();
      const { es, fallback } = source();
      pane.es = es;
      const listen = (type, receive) => es.addEventListener(type, (e) => {
        if (stream === pane && pane.es === es) receive(e);
      });
      const ready = () => {
        if (retries) setPaneRetry(false);
        retries = 0;
      };
      const reopen = () => { if (pane.es === es) start(); };
      listen("error", () => {
        close(); // own the retry even when EventSource would retry on its own
        if (fallback) { fallback(); start(); return; }
        setPaneRetry(true);
        const ceiling = Math.min(PANE_RETRY_START_MS * 2 ** retries++, PANE_RETRY_MAX_MS);
        timer = setTimeout(start, ceiling * (0.5 + Math.random() * 0.5));
      });
      bind({ listen, ready, reopen, retrying: retries > 0, direct: !!fallback });
    }
    start();
    return pane;
  }
  addEventListener("online", () => stream?.retryNow());
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      if (typeof restoreScreenSize === "function") restoreScreenSize(true);
    } else {
      stream?.retryNow();
      if (typeof scheduleScreenResize === "function" && shared.view === "pane" && shared.current && curMode() === "screen") {
        scheduleScreenResize(0, true);
      }
    }
  });

  let streamOpenSeq = 0, termRetryButton = null;
  function openStream(restore = null) {
    const seq = ++streamOpenSeq, id = shared.current;
    applyMode();
    const m = curMode();
    if (m === "chat") return openChat(id, restore);
    let pendingRestore = restore && !restore.atBottom ? restore : null;
    let bufferedFrame;
    const mountScreen = () => {
      ensureTerm();
      if (typeof scheduleScreenResize === "function") scheduleScreenResize(0, true);
      if (bufferedFrame) {
        paintScreenFrame(bufferedFrame, pendingRestore);
        bufferedFrame = null;
        pendingRestore = null;
      }
    };
    if (m === "screen") {
      if (window.Terminal) mountScreen();
      else loadTermScript().then(() => {
        if (streamOpenSeq === seq) mountScreen();
      }).catch((err) => {
        if (streamOpenSeq !== seq) return;
        closeStream();
        const retrySeq = streamOpenSeq;
        (0, shared.toast)(err.message, "attn");
        const retry = document.createElement("button");
        retry.type = "button";
        retry.className = "btn small";
        retry.textContent = "重新加载终端";
        retry.onclick = () => {
          retry.remove();
          termRetryButton = null;
          if (streamOpenSeq === retrySeq) openStream(restore);
        };
        (0, shared.$)("#screen").append(retry);
        termRetryButton = retry;
      });
    }
    const part = m === "screen" ? "stream?mode=screen&diff=1" : "stream?mode=" + m;
    openPaneStream(() => {
      const d = directOf(id);
      return d ? { es: new EventSource(directURL(d, id, part)), fallback: () => dropDirect(id) }
        : { es: (0, shared.openES)((0, shared.paneURL)(id, "stream") + "?mode=" + m + (m === "screen" ? "&diff=1" : "")) };
    }, ({ listen, ready, reopen, direct }) => {
      if (m === "screen") lastScreenRevision = 0;
      // Prefer the node when this browser can reach it directly.
      if (!direct) probeDirect(id).then((got) => { if (got) reopen(); });
      listen("frame", (e) => {
        const f = JSON.parse(e.data);
        if (m === "screen") {
          const frame = drawScreen(f, pendingRestore);
          if (!term) bufferedFrame = frame;
        } else drawLog(f.text, pendingRestore);
        if (!bufferedFrame) pendingRestore = null;
        ready();
      });
      listen("hist", (e) => {
        if (m !== "screen" || typeof screenCache === "undefined") return;
        const h = JSON.parse(e.data).hist || 0;
        if (screenCache.setHistHint(h)) updateScreenScrollbar();
      });
      listen("gone", () => { (0, shared.$)("#gone").hidden = false; wheelUp.forget(); closeStream(); });
    });
  }
  function closeStream() {
    streamOpenSeq++;
    termRetryButton?.remove();
    termRetryButton = null;
    if (typeof restoreScreenSize === "function") restoreScreenSize(false, true);
    stream?.close(); stream = null; setPaneRetry(false); term?.blur();
    resetEarlier((0, shared.$)("#thread"), null);
    if (typeof cancelScreenScrollTimers === "function") cancelScreenScrollTimers();
    wheelOut.drop();
    // Leaving the screen: an agent scrolled up from here goes back to the
    // bottom, after whatever is still on its way to it.
    const home = wheelUp.home();
    if (home) sendChain = sendChain.then(() => postPane(home.pane, "text", { text: home.text })).catch((e) => (0, shared.toast)(e.message));
  }

  async function postScreenText(pane, text, wait = true) {
    const es = stream?.es, base = sseScreenLines, seq = lastSseSeq;
    const body = wait ? { text, wait, diff: true, base_seq: seq } : { text };
    const { frame } = await postPane(pane, "text", body, { timeoutMs: 4000 });
    if (frame && es === stream?.es && base === sseScreenLines && (frame.base_seq ?? seq) === seq) {
      return { ...frame, lines: window.collieScreenCache.applyFramePatch(base, frame) };
    }
  }

  function drawScreen(f, restore = null) {
    sseScreenLines = window.collieScreenCache.applyFramePatch(sseScreenLines, f);
    lastSseSeq = f.seq || 0;
    const frame = { ...f, lines: sseScreenLines };
    paintScreenFrame(frame, restore);
    return frame;
  }

  function paintScreenFrame(f, restore = null) {
    if (!term || (f.revision && f.revision < lastScreenRevision)) return;
    lastScreenRevision = f.revision || lastScreenRevision;
    const sseNow = performance.now();
    setScreenWheel(!!f.wheel);
    screenKind = f.kind || "";
    screenCursor = !!f.cursor;
    const el = (0, shared.$)("#screen");
    const stick = restore ? !!restore.atBottom : (screenFresh || screenNearBottom());
    setTermLook(f.kind);
    const decoded = f.lines;
    if (!screenFresh && term.hasSelection()) {
      pendingScreen = f;
      return;
    }
    // Holding a frame back while you read up the page only helps where the
    // page has history; a fullscreen program's frame is all there is.
    if (!stick && prevScreenLines && !screenWheel) {
      const check = Math.min(6, prevScreenLines.length);
      const sameHead = decoded.length >= prevScreenLines.length &&
        prevScreenLines.slice(0, check).every((l, i) => decoded[i] === l);
      if (!sameHead) {
        pendingScreen = f;
        (0, shared.$)("#jump").hidden = false;
        return;
      }
    }
    pendingScreen = null;
    const savedTop = restore && !restore.atBottom ? restore.scrollTop : el.scrollTop;
    const cols = f.cols || size.cols || 120;
    const paneRows = f.rows || size.rows || 40;
    let lines = decoded;
    let cursor = !!f.cursor;
    let perf = null;
    if (screenWheel) {
      const ing = screenCache.ingest(decoded, {
        pane: shared.current, kind: screenKind, cols, rows: paneRows, hist: f.hist || 0, now: sseNow,
      });
      if (ing.prepended > 0) {
        screenPrependGen++;
        clearTimeout(topProbeTimer);
        topProbeTimer = null;
      }
      lines = ing.renderLines;
      cursor = ing.atBottom ? !!f.cursor : false;
      if (pendingScrollPerf && ing.changed) {
        perf = { t0: pendingScrollPerf.t0, hit: false, sseMs: sseNow - pendingScrollPerf.t0 };
      }
      // If returning to bottom (e.g. agy from top of a very long history) and
      // the agent still shows a scroll-down indicator ("↓ 27 lines"), send
      // bounded follow-up PageDown bursts until the real bottom is reached.
      if (homeFollowups > 0) {
        if (!ing.scrolledIndicator) {
          homeFollowups = 0;
        } else if (!homeFollowupBusy && shared.current) {
          homeFollowups--;
          homeFollowupBusy = true;
          const pane = shared.current;
          const pages = Math.min(12, Math.max(2, Math.ceil((ing.belowLines || 80) / Math.max(10, paneRows - 8))));
          postScreenText(pane, window.collieWheel.PAGE_DOWN.repeat(pages))
            .then((frame) => {
              homeFollowupBusy = false;
              if (pane !== shared.current || curMode() !== "screen") return;
              if (frame) paintScreenFrame(frame);
            })
            .catch(() => { homeFollowupBusy = false; });
        }
      }
    } else if (lines.length > 0) {
      lines = lines.slice();
      lines[0] = window.collieScreenCache.polishClaudeRow0(lines[0], screenKind);
    }
    const painted = paintScreenLines(lines, cols, paneRows, cursor, { stick, savedTop, perf });
    if (painted && perf && pendingScrollPerf && pendingScrollPerf.t0 === perf.t0) {
      pendingScrollPerf = null;
    }
  }
  function cleanLog(text) {
    return text.split("\n").map((l) => l.replace(/\s+$/, ""))
      .map((l) => (/^\s*[─━═\-]{16,}\s*$/.test(l) ? "────────────────" : l))
      .join("\n").replace(/\n{3,}/g, "\n\n").trim() + "\n";
  }
  function drawLog(text, restore = null) {
    const el = (0, shared.$)("#log");
    const atBottom = restore ? !!restore.atBottom : (el.scrollHeight - el.scrollTop - el.clientHeight < 40);
    el.textContent = cleanLog(text);
    if (restore && !restore.atBottom) {
      (0, shared.restoreSimpleScroll)(el, restore);
      if (el.scrollHeight - el.scrollTop - el.clientHeight < 40) hideJump(); else (0, shared.$)("#jump").hidden = false;
      return;
    }
    if (atBottom) { el.scrollTop = el.scrollHeight; hideJump(); } else (0, shared.$)("#jump").hidden = false;
  }
  (0, shared.$)("#screen").addEventListener("scroll", () => {
    if (curMode() !== "screen") return;
    if (screenWheel) { updateScreenScrollbar(); return; }
    if (screenNearBottom()) {
      hideJump();
      if (pendingScreen) { const p = pendingScreen; pendingScreen = null; paintScreenFrame(p); }
    } else {
      (0, shared.$)("#jump").hidden = false;
    }
  }, { passive: true });
  (0, shared.$)("#log").addEventListener("scroll", () => {
    if (curMode() !== "log") return;
    const el = (0, shared.$)("#log");
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 40) hideJump(); else (0, shared.$)("#jump").hidden = false;
  }, { passive: true });
  (0, shared.$)("#jump").addEventListener("click", () => {
    if (curMode() === "screen") {
      if (screenWheel) {
        const res = screenCache.scrollToRatio(1, performance.now());
        if (res.renderLines) paintScreenLines(res.renderLines, size.cols || term.cols, size.rows || term.rows, screenCursor);
        sendScreenHome();
        return;
      }
      const el = (0, shared.$)("#screen");
      el.scrollTop = el.scrollHeight;
      hideJump();
      if (pendingScreen) { const p = pendingScreen; pendingScreen = null; paintScreenFrame(p); }
    } else {
      const el = (0, shared.$)("#log");
      el.scrollTop = el.scrollHeight;
      hideJump();
    }
  });

  // ───────────────────────────── terminals straight from this computer
  // A pane on the computer this browser runs on can be reached at that
  // node's local port (direct.go) instead of through the hub: a keystroke
  // and its echo then stay on the machine. The hub offers it only to a
  // browser at the node's address. A rejected token goes through the hub.
  const DIRECT_RETRY_MS = 5 * 60e3, DIRECT_TIMEOUT_MS = 3000;
  const directs = new Map(); // machine → { base, token, until } | { until } (none for now) | a probe
  const paneMachine = (id) => !id || (0, shared.hubOf)(id) || !id.includes("@") ? "" : id.slice(id.lastIndexOf("@") + 1);
  function directOf(id) { return directOfMachine(paneMachine(id)); }
  function directOfMachine(m) {
    const d = directs.get(m);
    return d?.base && Date.now() < d.until ? d : null;
  }
  const directAt = (d, path) => `${d.base}${path}${path.includes("?") ? "&" : "?"}access_token=${encodeURIComponent(d.token)}`;
  const directURL = (d, id, rest) => directAt(d, `/api/panes/${encodeURIComponent(id.slice(0, id.lastIndexOf("@")))}/${rest}`);
  function probeDirect(id) { return probeDirectMachine(paneMachine(id)); }
  function probeDirectMachine(m) {
    const d = directs.get(m);
    if (!m) return Promise.resolve(null);
    if (d instanceof Promise) return d;
    if (d && Date.now() < d.until) return Promise.resolve(directOfMachine(m));
    const probe = (async () => {
      let got = null;
      try {
        const r = await (0, shared.api)("/api/direct", { body: { machine: m } });
        if (r.url && r.token && (await fetch(`${r.url}/api/hello?access_token=${encodeURIComponent(r.token)}`)).ok) {
          got = { base: r.url, token: r.token, until: Date.now() + Math.max(60, (r.ttl || 0) - 600) * 1000 };
        }
      } catch {} // not this computer, an older hub or node, or the browser won't: the hub's way
      directs.set(m, got || { until: Date.now() + DIRECT_RETRY_MS });
      return got;
    })();
    directs.set(m, probe);
    return probe;
  }
  // The node restarted (its tokens with it) or stopped: ask again soon.
  function dropDirect(id) { dropDirectMachine(paneMachine(id)); }
  function dropDirectMachine(m) {
    if (m && directs.get(m)?.base) directs.set(m, { until: Date.now() + 5000 });
  }
  async function postPane(id, kind, body, opts = {}) {
    const signal = opts.timeoutMs && typeof AbortSignal !== "undefined" && AbortSignal.timeout
      ? AbortSignal.timeout(opts.timeoutMs)
      : opts.signal;
    const d = directOf(id);
    if (d) {
      try {
        const res = await fetch(directURL(d, id, kind), {
          method: "POST", body: JSON.stringify(body), keepalive: !!opts.keepalive,
          signal: signal || AbortSignal.timeout(DIRECT_TIMEOUT_MS),
        });
        const data = await res.json().catch(() => ({}));
        if (res.ok) return data;
        if (res.status !== 401) throw new Error(data.error || res.statusText);
      } catch (err) {
        if (!(err instanceof TypeError) && err.name !== "TimeoutError") throw err; // the node answered: a real error
        dropDirect(id);
        throw new Error("无法确认终端已执行这次输入，请先检查终端", { cause: err });
      }
      dropDirect(id);
    }
    return (0, shared.api)((0, shared.paneURL)(id, kind), { body, signal, keepalive: !!opts.keepalive });
  }

  // ───────────────────────────── one agent: conversation
  let showRaw = false;
  function resetChat() {
    const th = (0, shared.$)("#thread");
    resetEarlier(th, th._earlier?.url);
    th.innerHTML = "";
    th.classList.remove("asking");
    (0, shared.$)("#live").hidden = true;
    (0, shared.$)("#live").innerHTML = "";
    th._sig = ""; th._msgs = null; th._blocks = null; th._restore = null; showRaw = false;
  }
  function openChat(id, restore = null) {
    const th = (0, shared.$)("#thread"), key = "p:" + id;
    resetEarlier(th, (c) => (0, shared.paneURL)(id, "earlier") + "?before=" + c);
    th._restore = restore && !restore.atBottom ? restore : null;
    if (!th._msgs) primeThread(th, key, (0, shared.find)(id)?.machine || paneMachine(id) || (0, shared.hubOf)(id)?.name);
    const showPane = (msgs) => { keepThread(key, msgs); drawThread(withSending(key, msgs)); };
    const pane = openPaneStream(() => ({ es: (0, shared.openES)((0, shared.paneURL)(id, "chat")) }), ({ listen, ready, retrying }) => {
      let received = false, unstructured = false;
      const drawn = () => { received = true; ready(); };
      // The server starts each connection with a reset before the snapshot.
      // Keep the previous frame until the snapshot can replace or extend it.
      listen("reset", () => { if (received) resetChat(); });
      listen("meta", (e) => { unstructured = JSON.parse(e.data).structured === false; });
      listen("replay-progress", (e) => setThreadProgress(th, JSON.parse(e.data)));
      listen("load-error", (e) => { closeStream(); threadLoadError(th, e); });
      listen("patch", (e) => {
        showPane(applyPatch(th, JSON.parse(e.data), retrying && !received));
        drawn();
      });
      listen("messages", (e) => { // an older computer
        resetEarlier(th, th._earlier?.url);
        th._msgs = null;
        showPane(JSON.parse(e.data));
        drawn();
      });
      const fallback = (text) => {
        if (th._msgs) resetChat();
        drawFallback(text);
        drawn();
      };
      listen("log", (e) => fallback(JSON.parse(e.data).text));
      listen("live", (e) => {
        if (!received && unstructured) fallback("");
        const l = JSON.parse(e.data);
        drawLive(l);
        if (l.approval && l.approval_sig === undefined) refreshChatAsk(id); // an older computer
      });
      listen("gone", () => { (0, shared.$)("#gone").hidden = false; closeStream(); });
    });
    th._redraw = () => {
      if (stream === pane) drawThread(withSending(key, threadMsgs(th)));
    };
  }
  // Threads on a .viewer.chatbg scroll the viewer around them.
  const scroller = (el) => el.closest(".viewer.chatbg") || el;
  const nearBottom = (el) => { const s = scroller(el); return s.scrollHeight - s.scrollTop - s.clientHeight < 80; };
  const stick = (el, was) => {
    if (!was) return;
    const s = scroller(el);
    s.scrollTop = s.scrollHeight;
    requestAnimationFrame(() => { s.scrollTop = s.scrollHeight; }); // after images and code lay out
  };

  // A stream sends {base, from, msgs}: the first (and every reconnect) has
  // from === base and carries the whole view; later ones replace the
  // messages from position `from` on, and `base` moves when old ones fall off.
  function applyPatch(el, p, reconnecting = false) {
    let list = el._msgs, base = el._base;
    const sameGeneration = p.generation && p.generation === el._generation;
    if (!list || el._generation !== p.generation || p.from === p.base || p.from < base || p.from > base + list.length) {
      const hasHistory = el._older || el._earlier?.loading;
      const join = reconnecting && sameGeneration && hasHistory && p.from === p.base ? reconnectOverlap(el, p) : -1;
      if (join < 0) resetEarlier(el, el._earlier?.url);
      if (join > 0) {
        if (!el._older) el._olderEarlier = el._liveEarlier; // keep an in-flight page's cursor
        el._older = (el._older || []).concat(list.slice(0, join));
      }
      list = []; base = p.from;
    }
    list = list.slice(0, p.from - base).concat(p.msgs);
    if (p.base > base) {
      if (el._older) el._older = el._older.concat(list.slice(0, p.base - base));
      list = list.slice(p.base - base); base = p.base;
    }
    el._msgs = list; el._base = base; el._generation = p.generation; el._liveEarlier = p.earlier || 0;
    return threadMsgs(el);
  }
  // Absolute positions can change when the server reopens the log from its tail.
  // Join at the byte cursor and matching messages, keeping the loaded prefix.
  function reconnectOverlap(el, p) {
    const before = el._msgs || [], after = p.msgs;
    const oldCursor = el._liveEarlier, newCursor = p.earlier || 0;
    if (!after.length || newCursor < oldCursor) return -1;
    // Tool results can arrive between snapshots. The call itself stays put.
    const key = (m) => m.kind === "tool" ? JSON.stringify([m.kind, m.name, m.input]) : JSON.stringify(m);
    const matchesAt = (start) => {
      const count = Math.min(before.length - start, after.length);
      return count > 0 && before.slice(start, start + count).every((m, i) => key(m) === key(after[i]));
    };
    if (newCursor === oldCursor) return matchesAt(0) ? 0 : -1;
    const matches = before.map((_, i) => i).slice(1).filter((i) => matchesAt(i));
    return matches.length === 1 ? matches[0] : -1;
  }
  // A thread's messages: the older ones loaded on request, then the live view.
  const threadMsgs = (el) => (el._older || []).concat(el._msgs || []);

  // What you sent shows at the end of its thread at once, dimmed, until the
  // agent's own record of it arrives (keyed "p:<pane>" or "x:<session>").
  // One whose record never matches (the agent rewrote it) goes once sent
  // and given time to show up.
  const SENDING_STALE_MS = 20000;
  const sendingByKey = new Map();
  const userCount = (msgs, t) => msgs.reduce((n, m) => n + (m.kind === "user" && (0, shared.normMsg)(m.text) === t ? 1 : 0), 0);
  function sendingThread(key) {
    if (shared.view === "pane" && key === "p:" + shared.current && curMode() === "chat") return (0, shared.$)("#thread");
    if (shared.view === "ext" && key === "x:" + extCur) return (0, shared.$)("#x-thread");
    return null;
  }
  function redrawSending(key, bottom) {
    const el = sendingThread(key);
    if (!el?._redraw) return;
    if (bottom) { el._restore = null; el._fresh = true; }
    el._redraw();
  }
  // The record it waits for is one more than those already there, and
  // than the same text still on its way.
  function setSendingText(mine, text) {
    const t = (0, shared.normMsg)(text), el = sendingThread(mine.key);
    mine.text = text;
    mine.base = userCount(el ? threadMsgs(el) : threadCache.get(mine.key) || [], t)
      + (sendingByKey.get(mine.key) || []).filter((m) => m !== mine && (0, shared.normMsg)(m.text) === t).length;
  }
  function dropSending(mine) {
    const left = (sendingByKey.get(mine.key) || []).filter((m) => m !== mine);
    if (left.length) sendingByKey.set(mine.key, left); else sendingByKey.delete(mine.key);
    redrawSending(mine.key);
  }
  // Shows a message in thread `key` at once, then posts its final text.
  async function trackSend(key, draft, ready, post) {
    const mine = { key, sent: 0 };
    setSendingText(mine, draft);
    sendingByKey.set(key, (sendingByKey.get(key) || []).concat(mine));
    redrawSending(key, true);
    try {
      const text = await ready;
      setSendingText(mine, text);
      await post(text);
    } catch (err) {
      dropSending(mine);
      throw err;
    }
    mine.sent = Date.now();
    setTimeout(() => redrawSending(key), SENDING_STALE_MS + 100);
  }
  function withSending(key, msgs) {
    const list = sendingByKey.get(key);
    if (!list) return msgs;
    const now = Date.now();
    const left = list.filter((m) => userCount(msgs, (0, shared.normMsg)(m.text)) <= m.base && !(m.sent && now - m.sent > SENDING_STALE_MS));
    if (left.length) sendingByKey.set(key, left); else sendingByKey.delete(key);
    return left.length ? msgs.concat(left.map((m) => ({ kind: "user", text: m.text, sending: true }))) : msgs;
  }
  const earlierCursor = (el) => (el._older ? el._olderEarlier : el._liveEarlier) || 0;
  function resetEarlier(el, url) {
    el._earlier?.abort?.abort();
    if (el._loading) {
      clearTimeout(el._loading.timer);
      el._loading = null;
    }
    el._older = null; el._olderEarlier = 0; el._liveEarlier = 0; el._generation = undefined;
    // Each opening or replacement has its own state, even for the same URL.
    const earlier = el._earlier = { url, loading: false, failed: false };
    el._loadMore = url && (() => { earlier.failed = false; loadEarlier(el, earlier); });
    return earlier;
  }

  // Scrolled to the top of a conversation: fetch the page before the oldest
  // message shown, keeping the reader's place.
  async function loadEarlier(el, earlier = el._earlier) {
    if (!earlier?.url || earlier !== el._earlier || earlier.loading || earlier.failed) return;
    const cursor = earlierCursor(el);
    if (!cursor) return;
    const generation = el._generation;
    const matches = () => earlier === el._earlier && earlierCursor(el) === cursor;
    earlier.loading = true;
    el._redraw?.();
    try {
      const url = earlier.url(cursor) + (generation ? "&generation=" + encodeURIComponent(generation) : "");
      const r = await (0, shared.api)(url);
      if (matches() && (!generation || r.generation === generation)) {
        el._older = (r.messages || []).concat(el._older || []);
        el._olderEarlier = r.earlier || 0;
      }
    } catch (err) {
      if (matches()) {
        earlier.failed = true; // scrolling up tries again; nothing loops on its own
        (0, shared.toast)(err.message, "attn");
      }
    } finally {
      earlier.loading = false;
      if (earlier === el._earlier) {
        const s = scroller(el), fromBottom = s.scrollHeight - s.scrollTop;
        el._redraw?.();
        s.scrollTop = s.scrollHeight - fromBottom;
      }
    }
  }
  // Any conversation scrolled to its top brings in the page before: each
  // thread says how (_loadMore), this one listener notices.
  document.addEventListener("scroll", (ev) => {
    if (performance.now() < shared.programmaticScrollUntil) return;
    const s = ev.target;
    if (!(s instanceof Element) || s.scrollTop >= 40 || s.scrollHeight <= s.clientHeight + 100) return;
    const el = s._loadMore ? s : [...s.querySelectorAll(".thread")].find((t) => t._loadMore && (t.parentElement === s || scroller(t) === s));
    el?._loadMore();
  }, { capture: true, passive: true });

  // Opening a thread: what was on screen last time shows at once and the live
  // stream updates it; a thread never opened shows a skeleton of a
  // conversation, so nothing jumps when the messages land.
  const threadCache = new Map();
  const THREAD_PROGRESS_DELAY = 400;
  const SKELETON = `<div class="thread-skel" aria-label="读取中">${["user", "a", "a short", "tools", "user short", "a", "a short"].map((c) => `<div class="sk ${c}"></div>`).join("")}</div>`;
  function primeThread(el, key, machine) {
    el._sig = ""; el._blocks = null; el._fresh = true;
    const got = key && threadCache.get(key);
    if (got) { drawThread(got, el); el._fresh = true; return; }
    el.innerHTML = SKELETON;
    const skeleton = el.firstElementChild;
    const loading = el._loading = {
      skeleton,
      text: machine ? `正在从 ${(0, shared.machineName)(machine)} 读取会话…` : "正在读取会话…",
    };
    loading.timer = setTimeout(() => {
      if (el._loading !== loading || el.firstElementChild !== skeleton) return;
      const tip = loading.tip = document.createElement("div");
      tip.className = "thread-progress";
      tip.innerHTML = `<span class="ring" role="progressbar" aria-labelledby="${el.id}-progress-label"></span><span id="${el.id}-progress-label" role="status"></span><span class="pct" aria-hidden="true"></span>`;
      skeleton.prepend(tip);
      drawThreadProgress(loading);
    }, THREAD_PROGRESS_DELAY);
  }
  function setThreadProgress(el, progress) {
    const loading = el._loading;
    if (!loading || el.firstElementChild !== loading.skeleton) return;
    loading.text = "正在解压 Codex 会话…";
    loading.percent = progress.total > 0 ? Math.min(100, Math.floor(progress.read * 100 / progress.total)) : null;
    if (loading.tip) drawThreadProgress(loading);
  }
  function drawThreadProgress({ tip, text, percent }) {
    const [ring, label, pct] = tip.children;
    if (label.textContent !== text) label.textContent = text;
    const known = percent != null;
    tip.classList.toggle("determinate", known);
    if (known) {
      ring.style.setProperty("--progress", percent + "%");
      ring.setAttribute("aria-valuenow", percent);
    } else {
      ring.removeAttribute("aria-valuenow");
    }
    pct.textContent = known ? percent + "%" : "";
  }
  function threadLoadError(el, ev) {
    el.innerHTML = `<div class="thread-empty">${(0, shared.esc)(JSON.parse(ev.data).error)}</div>`;
  }
  function keepThread(key, msgs) {
    if (!key || !msgs || !msgs.length) return;
    threadCache.delete(key);
    threadCache.set(key, msgs.slice(-120));
    while (threadCache.size > 20) threadCache.delete(threadCache.keys().next().value);
  }

  document.addEventListener("click", async (ev) => {
    const b = ev.target.closest("[data-act=ask-reveal]");
    if (!b || !extCur) return;
    b.disabled = true;
    try { await (0, shared.api)(`/api/external/${encodeURIComponent(extCur)}/reveal`, { body: {} }); (0, shared.toast)("已在电脑上的 Claude 桌面版打开这个会话"); }
    catch (err) { (0, shared.toast)(err.message, "attn"); }
    finally { b.disabled = false; }
  });
  // An end-of-turn button sends its label without taking the draft or its files.
  document.addEventListener("click", (ev) => {
    const b = ev.target.closest("[data-act=ask-reply]");
    if (!b) return;
    const form = b.closest("section.view")?.querySelector("form.composer:not([hidden])");
    if (!form?._sendText) { (0, shared.toast)("这里没法发消息，去电脑上回答", "attn"); return; }
    b.disabled = true;
    form._sendText(b.dataset.text).finally(() => { b.disabled = false; });
  });
  // How long a turn took: "41s", "4m 41s", "1h 5m".
  const took = (ms) => {
    const t = Math.max(1, Math.round(ms / 1000)), h = Math.floor(t / 3600), m = Math.floor(t / 60) % 60;
    return h ? `${h}h ${m}m` : m ? `${m}m ${t % 60}s` : `${t}s`;
  };
  const ICON_STEPS = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3.5l8.5 4.5-8.5 4.5L3.5 8z"/><path d="M3.5 12l8.5 4.5 8.5-4.5"/><path d="M3.5 16l8.5 4.5 8.5-4.5"/></svg>`;
  const ICON_MORE = `<svg class="chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6l6 6-6 6"/></svg>`;
  function drawThread(msgs, el = (0, shared.$)("#thread"), empty = "还没有对话。发一条消息开始吧。") {
    const rest = el._restore;
    // Just opened: start at the latest message, unless restoring a scroll position.
    const was = rest ? !!rest.atBottom : (el._fresh || nearBottom(el) || !el.childElementCount);
    if (msgs.length) el._fresh = false;
    const open = new Set((0, shared.$$)("details.tool[open], details.toolrun[open], details.turn[open]", el).map((d) => d.dataset.i));
    if (!msgs.length) { el.innerHTML = `<div class="thread-empty">${empty}</div>`; el._sig = ""; el._blocks = null; return; }
    // A finished turn (the agent says when) folds what came before its answer,
    // what it said on the way and the tools it ran, into one line with the
    // time it took: first step → [end, ms].
    const turns = new Map();
    for (let j = 0, s = 0; j < msgs.length; j++) {
      if (msgs[j].kind === "user") s = j + 1;
      if (!msgs[j].turn_ms) continue;
      const kind = msgs[j].kind;
      let end = kind === "assistant" || kind === "ask" ? j : j + 1;
      if (kind === "ask" && end > s && msgs[end - 1].kind === "assistant") end--;
      if (end > s) turns.set(s, [end, msgs[j].turn_ms]);
      s = j + 1;
    }
    let html = "", i = 0;
    // The messages up to to, as blocks; a finished turn's steps (only at the
    // top level) become one block.
    function walk(to, top) {
      const blocks = [];
      const cut = () => { blocks.push(html); html = ""; };
      while (i < to) {
        const m = msgs[i];
        const turn = top && turns.get(i);
        if (turn) {
          const key = "turn" + i, body = walk(turn[0], false).join("");
          html += `<details class="turn" data-i="${key}" ${open.has(key) ? "open" : ""}><summary>${ICON_STEPS}<span class="n">已工作 ${took(turn[1])}</span>${ICON_MORE}</summary>
            <div class="turn-body">${body}</div></details>`;
          cut();
          continue;
        }
        if (m.kind === "tool") {
          // Keep the current work or a failure visible when the run folds.
          const start = i;
          i++;
          while (i < to && msgs[i].kind === "tool" && !(top && turns.has(i))) i++;
          const run = msgs.slice(start, i);
          // Existing nodes only report output and errors.
          const pending = (t) => !t.tool_done && !t.error && !t.output;
          const row = (t, k) => {
            const cls = t.error ? "err" : (pending(t) ? "pending" : "");
            return `<details class="tool ${cls}" data-i="${k}" ${open.has(String(k)) ? "open" : ""}>`
              + `<summary><span class="tname">${(0, shared.esc)(t.name)}</span><span class="targ">${(0, shared.esc)(t.input)}</span></summary>`
              + (t.output ? `<pre>${(0, shared.esc)(t.output)}</pre>` : "") + `</details>`;
          };
          if (run.length <= 3 || !prefs.fold()) {
            html += `<div class="tools">${run.map((t, k) => row(t, start + k)).join("")}</div>`;
            cut();
            continue;
          }
          const key = "run" + start;
          const names = [...new Set(run.map((t) => t.name))].slice(0, 4).join("、");
          let runningIndex, failureIndex, errs = 0;
          run.forEach((t, k) => {
            if (pending(t)) runningIndex = k;
            if (t.error) { failureIndex = k; errs++; }
          });
          const featured = runningIndex ?? failureIndex ?? run.length - 1;
          html += `<div class="tools"><details class="toolrun" data-i="${key}" ${open.has(key) ? "open" : ""}>
            <summary><span class="n">${run.length} 个步骤</span><span class="targ">${(0, shared.esc)(names)}${errs ? ` · <b class="errs">${errs} 个出错</b>` : ""}</span></summary>
            <div class="toolrun-body">${run.map((t, k) => k === featured ? "" : row(t, start + k)).join("")}</div>
          </details>${row(run[featured], start + featured)}</div>`;
          cut();
          continue;
        }
        if (m.kind === "ask" && m.name === "recap") {
          html += `<div class="recap-note">${(0, shared.esc)(m.input)}</div>`;
          cut();
          i++;
          continue;
        }
        if (m.kind === "ask") {
          // A question to you: AskUserQuestion is answered in the app it runs
          // in; the Claude app's end-of-turn buttons just send their label.
          const later = msgs.slice(i + 1).some((x) => x.kind === "user");
          const box = m.name === "wrap_up";
          const open = box ? !later : !m.output;
          const opts = (m.options || []).map((o) => box && open
            ? `<button type="button" class="btn small" data-act="ask-reply" data-text="${(0, shared.esc)(o)}">${(0, shared.esc)(o)}</button>`
            : `<span class="opt">${(0, shared.esc)(o)}</span>`).join("");
          html += `<div class="ask-card ${open ? "open" : ""}">`
            + (m.input ? `<div class="recap">${(0, shared.esc)(m.input)}</div>` : "")
            + `<div class="q"><span class="dot ${open ? "blocked" : "unknown"}"></span>${(0, shared.esc)(m.text)}</div>`
            + (opts ? `<div class="opts">${opts}</div>` : "")
            + (m.output ? `<div class="answer">${(0, shared.esc)(m.output)}</div>`
              : open && !box ? (el.id === "x-thread" && /^cd-/.test(extCur || "")
                ? `<div class="where"><button type="button" class="btn small" data-act="ask-reveal">去 Claude 桌面版回答</button><span>这个对话框只能在电脑上答</span></div>`
                : el.id === "thread" ? "" : `<div class="where">在电脑上的会话里回答</div>`) : "")
            + `</div>`;
          cut();
          i++;
          continue;
        }
        html += m.kind === "user"
          ? `<div class="msg user${m.sending ? " sending" : ""}">${userText(m.text)}</div>`
          : `<div class="msg assistant${top ? " session-markdown" : ""}">${md(m.text, { session: top, rich: true })}</div>`;
        cut();
        i++;
      }
      return blocks;
    }
    const blocks = walk(msgs.length, true);
    const earlier = el._earlier;
    if (earlier?.loading) blocks.unshift(`<div class="earlier-row">加载中…</div>`);
    const sig = blocks.join("");
    if (sig === el._sig) return;
    el._sig = sig;
    const old = el._blocks;
    if (old && el.children.length === old.length && el.lastElementChild === el._last) {
      // Keep what did not change (and its open/closed state); redraw from
      // the first block that did.
      let k = 0;
      while (k < old.length && k < blocks.length && old[k] === blocks[k]) k++;
      while (el.children.length > k) el.lastElementChild.remove();
      el.insertAdjacentHTML("beforeend", blocks.slice(k).join(""));
    } else {
      el.innerHTML = sig;
    }
    el._blocks = blocks; el._last = el.lastElementChild;
    if (rest && !rest.atBottom) {
      (0, shared.restoreSimpleScroll)(scroller(el), rest);
      if (msgs.length && !el.querySelector(".thread-skel")) el._restore = null;
    } else {
      stick(el, was);
    }
    // Too short to scroll, with more before it: there is no top to scroll
    // to, so bring the earlier page in now.
    if (earlier?.url && !earlier.loading && !earlier.failed && earlierCursor(el) > 0) {
      const s = scroller(el);
      if (s.scrollHeight <= s.clientHeight + 100) setTimeout(() => loadEarlier(el, earlier));
    }
  }

  function drawFallback(text) {
    const el = (0, shared.$)("#thread");
    const was = nearBottom(el) || !el.childElementCount;
    const v = (0, shared.find)(shared.current);
    const note = v && v.is_agent ? `${(0, shared.esc)(shared.KIND_LABEL[v.kind] || v.kind)} 还没有可读取的会话记录，先显示终端输出` : "普通终端，这里显示终端输出";
    el.innerHTML = `<div class="fallback-note">${note}</div><pre class="termcard">${(0, shared.esc)(cleanLog(text))}</pre>`;
    stick(el, was);
  }

  let lastLive = null;
  function drawLive(l) {
    lastLive = l;
    const box = (0, shared.$)("#live");
    const th = (0, shared.$)("#thread");
    const was = nearBottom(th);
    th.classList.toggle("asking", l.status === "blocked" && !!l.approval);
    let html = "";
    if (l.status === "working" && l.tail) {
      html = `<div class="live-working"><span class="dot working"></span><pre>${(0, shared.esc)(l.tail)}</pre><span class="meta"></span></div>`;
    } else if (l.status === "blocked" && l.approval) {
      const v = (0, shared.find)(shared.current);
      html = askHTML(l.approval, v ? (0, shared.title)(v) : "agent", l.approval_sig);
    }
    // Live updates arrive every second (the agent's clock ticks); redrawing
    // an unchanged card would make it jump. One that changes (the cursor
    // moved, the next question) is redrawn "still", without a second entrance.
    if (html !== box._html) {
      box._html = html;
      const had = !!box.querySelector(".ask");
      box.innerHTML = html;
      if (had) box.querySelector(".ask")?.classList.add("still");
    }
    // The counters tick every second: only their text changes.
    const meta = box.querySelector(".live-working .meta");
    if (meta && meta.textContent !== (l.meta || "")) meta.textContent = l.meta || "";
    box.hidden = !html;
    stick(th, was);
    (0, shared.flashAsk)();
  }

  // Terminal dialogs arrive hard-wrapped at the terminal's width. Rebuild the
  // paragraphs so the card can use its own width, and find the real question.
  const CJK = /[　-鿿＀-￯]/;
  function readDialog(text) {
    const raw = (text || "").split("\n");
    const ind = (l) => l.match(/^ */)[0].length;
    const filled = raw.filter((l) => l.trim());
    const base = filled.length ? Math.min(...filled.map(ind)) : 0;
    const paras = [];
    let cur = [];
    for (const l of raw) {
      if (l.trim()) cur.push(l);
      else if (cur.length) { paras.push(cur); cur = []; }
    }
    if (cur.length) paras.push(cur);
    // A line that ends mid-word and is followed by a capitalised line is a real
    // line break ("This command requires approval" / "Do you want…"), not a wrap.
    const split = [];
    for (const p of paras) {
      let part = [p[0]];
      for (let k = 1; k < p.length; k++) {
        const prev = p[k - 1].trim(), next = p[k].trim();
        if (ind(p[k]) === ind(p[k - 1]) && /[A-Za-z0-9]$/.test(prev) && /^[A-Z]/.test(next)) { split.push(part); part = []; }
        part.push(p[k]);
      }
      split.push(part);
    }
    let blocks = split.map((p) => {
      const t0 = p[0].trim();
      // Indented deeper than the dialog's text, or a lone path: show as-is.
      if (p.every((l) => ind(l) > base) || (p.length === 1 && /^[~/.][^\s]*$/.test(t0))) {
        const cut = Math.min(...p.map(ind));
        return { code: true, text: p.map((l) => l.slice(cut)).join("\n") };
      }
      let t = "";
      for (const l of p.map((x) => x.trim())) t += !t ? l : (CJK.test(t.slice(-1)) && CJK.test(l[0]) ? "" : " ") + l;
      return { code: false, text: t };
    });
    // Terminal chrome that means nothing in a card.
    // Claude's question box heads itself with tabs ("☐ Color  ✔ Submit").
    blocks = blocks.filter((b) => !/^(←\s*)?[☐☒✔]\s/.test(b.text.trim()));
    blocks = blocks.filter((b, i) => b.code || !(/^tip:/i.test(b.text) ||
      (i === blocks.length - 1 && b.text.split(/\s+/).length <= 3 && !/[.:?？。：]/.test(b.text))));
    // The question is the last sentence ending in "?"; it becomes the title.
    for (let i = blocks.length - 1; i >= 0; i--) {
      const b = blocks[i];
      if (b.code) continue;
      const ms = [...b.text.matchAll(/[^.!?。！？]*[?？]/g)];
      if (!ms.length) continue;
      const m = ms[ms.length - 1];
      const rest = (b.text.slice(0, m.index) + b.text.slice(m.index + m[0].length)).trim();
      const out = blocks.slice();
      if (rest) out[i] = { code: false, text: rest }; else out.splice(i, 1);
      // "Quick safety check: Is this…" → the label adds nothing to a title.
      const q = m[0].trim().replace(/^[^:：?？]{1,24}[:：]\s*(?=\S)/, "");
      return { q, blocks: out };
    }
    // No question: a dialog heads itself with its title ("Update available").
    const head = blocks.findIndex((b) => !b.code);
    if (head < 0) return { q: "要继续吗？", blocks };
    return { q: blocks[head].text, blocks: blocks.filter((_, k) => k !== head) };
  }

  // A calm decision sheet: the question as the title, the dialog's text
  // reflowed under it, the choices as a list.
  function askHTML(a, who, sig) {
    const { q, blocks } = readDialog(a.question);
    const choices = sig ? (a.choices || []) : [];
    const needsSignature = !sig && a.choices?.length;
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${(0, shared.esc)(b.text)}</pre>` : `<p>${(0, shared.esc)(b.text)}</p>`).join("");
    return `<div class="ask" data-sig="${(0, shared.esc)(sig || "")}">
      <div class="ask-head"><span class="dot blocked"></span><span class="who">${(0, shared.esc)(who)}</span><span>需要你确认</span><span class="spacer"></span>
        <button data-raw>${showRaw ? "收起终端" : "查看终端"}</button></div>
      <div class="ask-q"><div class="q">${(0, shared.esc)(q)}</div>${(0, shared.approvalMarkHTML)(a.mark)}${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${showRaw ? `<pre class="ask-raw">${(0, shared.esc)(a.screen)}</pre>` : ""}
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button class="choice ${c.current ? "current" : ""}" data-choice="${i}" data-label="${(0, shared.esc)(c.label)}">
          <span class="n">${(0, shared.esc)(c.text || i + 1)}</span><span class="l">${(0, shared.esc)(c.label)}${c.desc ? `<span class="d">${(0, shared.esc)(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button data-k="esc">Esc 取消</button></div>`
      : needsSignature ? `<div class="ask-keys" role="status">正在核对选项…</div>`
      : `<div class="ask-keys"><button data-k="up">↑</button><button data-k="down">↓</button><button data-k="esc">Esc</button><button class="go" data-k="enter">确认 ↵</button></div>`}
    </div>`;
  }

  async function refreshChatAsk(pane) {
    const es = stream?.es, live = lastLive;
    try {
      const r = await (0, shared.api)((0, shared.paneURL)(pane, "ask"));
      if (pane !== shared.current || es !== stream?.es || live !== lastLive || shared.view !== "pane" || curMode() !== "chat") return;
      drawLive(r.asking ? { status: "blocked", approval: r.approval, approval_sig: r.sig } : { status: "blocked" });
    } catch (err) {
      console.warn("reading the dialog:", err);
    }
  }

  (0, shared.$)("#live").addEventListener("mousedown", (e) => { if (e.target.closest(".ask button")) e.preventDefault(); });
  (0, shared.$)("#live").addEventListener("click", async (e) => {
    const b = e.target.closest("button"), pane = shared.current;
    if (!b || !pane) return;
    if (b.hasAttribute("data-raw")) { showRaw = !showRaw; if (lastLive) drawLive(lastLive); return; }
    const card = b.closest(".ask"), choice = b.dataset.label, key = b.dataset.k;
    if (!card || card.dataset.busy || (choice == null && !key)) return;
    card.dataset.busy = "1";
    card.style.opacity = ".5";
    try {
      if (choice != null) await (0, shared.answerCard)(pane, card.dataset.sig, choice, () => refreshChatAsk(pane));
      else await sendKeys([key]);
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
    } finally {
      delete card.dataset.busy;
      card.style.opacity = "";
    }
  });

  (0, shared.$)("#kbd-toggle").addEventListener("click", () => {
    const on = (0, shared.$)("#keys").classList.toggle("open");
    (0, shared.$)("#kbd-toggle").classList.toggle("on", on);
  });

  // A file path in a message: ~/… or /…, ending in a name with an extension.
  // It runs on escaped text, so it never meets a raw quote or tag.
  const FILE_RE = /(^|[\s`(（：，、；>;])((?:~|\/)[\w.\-+@%~\/]*\/[\w.\-+@%~]+\.[A-Za-z0-9]{1,8})(?![\w\/])/g;

  const { detectCodeLang, highlightCode, HL_MAX_BYTES, HL_MAX_LINES } = window.collieHighlight.createHighlighter(shared.esc);

  // ───────────────────────────── file viewer
  // A file an agent mentions opens here, read-only, from the computer it is on.
  const IMG_EXT = /\.(png|jpe?g|gif|webp|svg|bmp|ico)$/i;
  const MD_EXT = /\.(md|markdown|mdx)$/i;
  const HTML_EXT = /\.html?$/i;
  const fileLinkAttrs = (rawPath, escapedPath, titleText) => IMG_EXT.test(rawPath)
    ? `class="fpath img-link" href="#" data-path="${escapedPath}" title="${(0, shared.esc)("查看大图 " + (rawPath.split("/").pop() || rawPath))}"`
    : `class="fpath" href="#" data-path="${escapedPath}" title="${titleText}"`;
  const IMG_TYPE = { svg: "image/svg+xml", jpg: "image/jpeg", jpeg: "image/jpeg", ico: "image/x-icon" };
  const imgMime = (p) => {
    const ext = String(p || "").split(".").pop().toLowerCase();
    return IMG_TYPE[ext] || "image/" + ext;
  };
  function fileContextMachine() {
    let v;
    if (shared.view === "pane") v = (0, shared.find)(shared.current);
    if (shared.view === "ext") {
      const id = extCur || "";
      v = id.startsWith("h:") ? hist.find((h) => h.id === id.slice(2)) : ext.find((x) => x.id === id);
    }
    if (v) return v.machine || (v.hub ? "!" + v.hub : "");
  }
  const FILE_HTML_MAX = 5 << 20; // fileHTMLMax in files.go
  const FILE_IMG_MAX = 20 << 20; // fileImageMax in files.go
  async function fetchHTMLPreview(path, machine, signal) {
    const hub = (0, shared.hubOf)(machine || "");
    if (machine?.includes("!") && !hub) throw new Error("找不到文件所在的 Collie");
    const r = (0, shared.routeReq)("/api/file/preview", undefined, hub || false);
    const res = await fetch(r.url, {
      method: "POST", signal, redirect: "error",
      headers: { "Content-Type": "application/json", ...(hub ? { Authorization: "Bearer " + hub.token } : {}) },
      credentials: hub ? "omit" : "same-origin",
      body: JSON.stringify({ path, machine: hub ? (0, shared.untag)(machine, hub) : machine }),
    });
    const json = res.headers.get("Content-Type")?.startsWith("application/json");
    // The original single-file viewer also works with hubs and nodes from
    // before this endpoint existed. It cannot request local resources.
    if ((!json && [404, 405].includes(res.status)) || res.status === 501) {
      await res.body?.cancel();
      return fetchFile(path, machine, { signal, singleHTML: true });
    }
    if (res.status === 404) return null;
    const data = json ? await res.json() : {};
    if (res.status === 413) return oversizedHTML(path, machine);
    if (!res.ok) throw new Error(data.error || "打不开这个文件");
    const previewPath = /^\/preview\/[a-f0-9]{48}\/[^/\\?#]+\.html?$/i;
    if (typeof data.url !== "string" || !previewPath.test(data.url) || typeof data.path !== "string" ||
        !Number.isInteger(data.size) || data.size < 0 || data.size > FILE_HTML_MAX) {
      throw new Error("HTML 预览链接无效");
    }
    const previewURL = new URL(data.url, new URL(r.url, location.href)).href;
    return { kind: "html", path: data.path, size: data.size, machine, previewURL };
  }
  const oversizedHTML = (path, machine, size) => ({ kind: "html", path, machine, size, oversized: true });
  // thumb: a picture comes shrunk by the computer it is on (X-File-Thumb).
  async function fetchFile(path, machine, { thumb = false, signal, singleHTML = false, versionOnly = false, sameMachine = false } = {}) {
    const isImage = IMG_EXT.test(path), isHTML = HTML_EXT.test(path);
    if (isHTML && !versionOnly && !singleHTML && !window.__collieDemo) return fetchHTMLPreview(path, machine, signal);
    const as = isImage ? (thumb ? "&as=thumb" : "&as=image") : isHTML ? "&as=html" : "";
    const q = `/api/file?path=${encodeURIComponent(path)}${as}`;
    // Shrinking only saves the network: from this computer the original is quicker.
    let res = isImage && !versionOnly ? await directFile(machine, q.replace("&as=thumb", "&as=image"), signal) : null;
    if (!res) {
      const hub = (isHTML || sameMachine) && (0, shared.hubOf)(machine || "");
      if ((isHTML || sameMachine) && machine?.includes("!") && !hub) throw new Error("找不到文件所在的 Collie");
      const m = machine ? "machine=" + encodeURIComponent(machine) : "";
      const r = sameMachine
        ? (0, shared.routeReq)("/api/file?" + m, undefined, hub || false)
        : (0, shared.routeReq)(q + (m ? "&" + m : ""), undefined, isHTML ? hub || false : undefined);
      if (sameMachine) r.url += (m ? "&" : "") + q.slice("/api/file?".length);
      res = await fetch(r.url, { method: versionOnly ? "HEAD" : "GET", headers: r.hub ? { Authorization: "Bearer " + r.hub.token } : {}, credentials: r.hub ? "omit" : "same-origin", signal });
    }
    if (versionOnly) {
      const kind = res.headers.get("X-File-Kind"), version = res.headers.get("X-File-Version");
      return res.ok && (kind === "text" || kind === "html") && /^[0-9a-f]{7}$/.test(version) ? { version } : null;
    }
    if (res.status === 404) return null;
    if (isHTML && res.status === 413) { await res.body?.cancel(); return oversizedHTML(path, machine); }
    if (!res.ok) { let e = {}; try { e = await res.json(); } catch {} throw new Error(e.error || "打不开这个文件"); }
    const kind = res.headers.get("X-File-Kind"), size = +res.headers.get("X-File-Size") || 0;
    // A computer on an older Collie doesn't know as=thumb: ask it for the original.
    if (thumb && isImage && kind !== "image" && size <= FILE_IMG_MAX) { res.body?.cancel(); return fetchFile(path, machine, { signal, sameMachine }); }
    if (isHTML && size > FILE_HTML_MAX) {
      await res.body?.cancel();
      return oversizedHTML(path, machine, size);
    }
    if (isHTML && kind !== "html") {
      await res.body?.cancel();
      throw new Error("文件所在的电脑暂不支持 HTML 预览");
    }
    const blob = await res.blob();
    if (isHTML && (blob.size !== size || blob.size > FILE_HTML_MAX)) throw new Error("HTML 文件读取不完整");
    return { kind, size, version: res.headers.get("X-File-Version"), thumb: res.headers.get("X-File-Thumb") === "1",
      path: decodeURIComponent(res.headers.get("X-File-Path") || path), blob, machine };
  }
  // A picture on the computer this browser runs on comes from its node's
  // local port (direct.go), not round the hub, once findFile has found out
  // the computer that had one can be reached that way.
  async function directFile(machine, q, signal) {
    const d = machine && !(0, shared.hubOf)(machine) && directOfMachine(machine);
    if (!d) return null;
    const ctl = new AbortController(), stop = () => ctl.abort();
    signal?.addEventListener("abort", stop);
    const timer = setTimeout(stop, DIRECT_TIMEOUT_MS); // till it answers; reading the picture may take longer
    try {
      const res = await fetch(directAt(d, q), { signal: ctl.signal });
      if (res.ok || res.status === 404) return res;
    } catch (err) {
      if (signal?.aborted) throw err;
    } finally { clearTimeout(timer); }
    dropDirectMachine(machine);
    return null;
  }
  // Where the message came from first, then the computer this browser runs
  // on (reached directly: no need to wait on the others' "not here"), then
  // the hub, then every other computer.
  const fileTries = () => {
    const ms = (shared.state.machines || []).filter((m) => !m.hub && (m.local || m.online)).map((m) => m.local ? "" : m.id);
    const from = fileContextMachine();
    return [...new Set([...(from == null ? [] : [from]), ...ms.filter((m) => directOfMachine(m)), "", ...ms])];
  };
  // Every computer is asked at once (one after another took a round trip
  // each); the first in `tries` order that has the file wins, or for a name
  // Collie made up (on one computer only), the first to answer with it. A
  // computer that fails only matters when none has it.
  // The computer that had it may be this one: next time, ask it directly.
  // Only once local network access is allowed (a terminal of this computer
  // asked for it): looking at a picture must never bring up Chrome's prompt.
  const lanAllowed = async () => {
    try { return (await navigator.permissions.query({ name: "local-network-access" })).state === "granted"; } catch { return false; }
  };
  const found = (f) => {
    if (f.machine && !(0, shared.hubOf)(f.machine)) lanAllowed().then((ok) => ok && probeDirectMachine(f.machine));
    return f;
  };
  async function findFile(path, tries = fileTries(), opts = {}) {
    const ctl = new AbortController();
    const asks = tries.map((m) => fetchFile(path, m, { ...opts, signal: ctl.signal }).catch((err) => ({ err })));
    let err = null;
    try {
      if (IMG_FIXED.test(path)) {
        const f = await Promise.any(asks.map((a) => a.then((f) => (f && !f.err ? f : Promise.reject())))).catch(() => null);
        if (f) return found(f);
      }
      for (const a of asks) {
        const f = await a;
        if (f?.err) err ||= f.err;
        else if (f) return found(f);
      }
      if (err) throw err;
      return null;
    } finally { ctl.abort(); }
  }
  let fileUrl = "", wideFileUrl = "", fileSeq = 0, wideSeq = 0;
  let fvCur = null, rvCur = null, fileImageZoom = null;
  const FILE_DL_MAX = 100 * (1 << 20), FILE_COPY_MAX = 20 * (1 << 20);
  function relativeFilePath(source, path) {
    const parts = source.split("/");
    parts.pop();
    const root = parts.shift();
    for (const part of path.split("/")) {
      if (!part || part === ".") continue;
      if (part === ".." && parts.length && parts.at(-1) !== "..") parts.pop();
      else if (part !== ".." || root === "~") parts.push(part);
    }
    return root + "/" + parts.join("/");
  }
  function renderFileMarkdown(text, file) {
    return md(text, { sourceLines: true, relativeFiles: true,
      fileImage: { machine: file.machine, resolve: (path) => relativeFilePath(file.path, path) } });
  }
  const wideFileHash = (path, machine, handoff = null, sameMachine = false) => {
    const q = new URLSearchParams({ path });
    if (machine || (machine === "" && (sameMachine || handoff || HTML_EXT.test(path)))) q.set("machine", machine);
    if (handoff) {
      q.set("from", handoff.from);
      q.set("feedback", handoff.target);
    }
    if (sameMachine) q.set("same", "1");
    return "#/file?" + q.toString();
  };
  const baseFileName = (raw) => {
    const s = String(raw || "").split(/[?#]/)[0].replace(/\/+$/, "");
    const n = s.split("/").pop() || "";
    try { return decodeURIComponent(n) || "download"; } catch { return n || "download"; }
  };
  function triggerBlobDownload(blob, fileName) {
    const u = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = u;
    a.download = fileName;
    a.style.display = "none";
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(u), 60000);
  }
  async function downloadCurFile(cur) {
    if (!cur?.reqPath) return;
    if (cur.size > FILE_DL_MAX) {
      (0, shared.toast)("文件超过 100 MB，无法通过网页直接下载", "attn");
      return;
    }
    const fileName = baseFileName(cur.path || cur.reqPath);
    const machine = cur.machine || "";
    const q = `/api/file?path=${encodeURIComponent(cur.reqPath)}${machine || cur.kind === "html" ? "&machine=" + encodeURIComponent(machine) : ""}&download=1`;
    if (window.__collieDemo && !cur.truncated && cur.blob) {
      triggerBlobDownload(cur.blob, fileName);
      return;
    }
    const r = (0, shared.routeReq)(q, undefined, cur.kind === "html" ? (0, shared.hubOf)(machine) || false : undefined);
    if (window.__collieDemo || r.hub) {
      try {
        const res = await fetch(r.url, {
          headers: r.hub ? { Authorization: "Bearer " + r.hub.token } : {},
          credentials: r.hub ? "omit" : "same-origin",
        });
        if (!res.ok) {
          let e = {};
          try { e = await res.json(); } catch {}
          throw new Error(e.error || "下载失败");
        }
        triggerBlobDownload(await res.blob(), fileName);
      } catch (err) {
        (0, shared.toast)(err.message || "下载失败", "attn");
      }
      return;
    }
    const a = document.createElement("a");
    a.href = q;
    a.download = fileName;
    a.style.display = "none";
    document.body.append(a);
    a.click();
    a.remove();
  }
  async function fetchFullTextForCopy(cur) {
    const q = `/api/file?path=${encodeURIComponent(cur.reqPath)}${cur.machine ? "&machine=" + encodeURIComponent(cur.machine) : ""}&download=1`;
    const r = (0, shared.routeReq)(q);
    const res = await fetch(r.url, {
      headers: r.hub ? { Authorization: "Bearer " + r.hub.token } : {},
      credentials: r.hub ? "omit" : "same-origin",
    });
    if (!res.ok) {
      let e = {};
      try { e = await res.json(); } catch {}
      throw new Error(e.error || "拉取完整原文失败");
    }
    const full = await res.text();
    cur.rawText = full;
    cur.truncated = false;
    return full;
  }
  function syncFileBar(prefix, { langLabel = "", copyable = false, copyTitle = "复制全文", downloadable = false, wideHref = "", wideTitle = "新标签宽屏阅读" }) {
    const lEl = (0, shared.$)("#" + prefix + "-lang"), cWrap = (0, shared.$)("#" + prefix + "-copy-wrap"), cBtn = (0, shared.$)("#" + prefix + "-copy");
    const dlBtn = (0, shared.$)("#" + prefix + "-dl"), wideBtn = prefix === "fv" ? (0, shared.$)("#fv-wide") : null;
    if (lEl) { lEl.hidden = !langLabel; lEl.textContent = langLabel; }
    if (dlBtn) dlBtn.hidden = !downloadable;
    if (cWrap) cWrap.hidden = !copyable;
    if (cBtn) {
      cBtn.title = copyTitle;
      cBtn.setAttribute("aria-label", copyTitle);
      cBtn.removeAttribute("data-copied");
      cBtn.removeAttribute("data-failed");
      if (cBtn.nextElementSibling) cBtn.nextElementSibling.textContent = "";
    }
    if (wideBtn) {
      wideBtn.hidden = !wideHref;
      if (wideHref) {
        wideBtn.href = wideHref;
        wideBtn.title = wideTitle;
        wideBtn.setAttribute("aria-label", wideTitle);
      }
    }
  }
  function renderCodeBody(body, path, text, cut, srcId, wrapCard = false) {
    const lang = detectCodeLang(path, true);
    const norm = text.replace(/\r\n/g, "\n").replace(/\n$/, "");
    let lines = 1;
    for (let i = 0; i < norm.length && lines <= HL_MAX_LINES + 1; i++) if (norm.charCodeAt(i) === 10) lines++;
    let inner = "";
    if (lang && norm.length <= HL_MAX_BYTES && lines <= HL_MAX_LINES) {
      const nums = Array.from({ length: lines }, (_, i) => `<button type="button" tabindex="${i ? "-1" : "0"}" aria-label="第 ${i + 1} 行">${i + 1}</button>`).join("");
      body.classList.add("is-code");
      inner = `<div class="fv-code"><div class="fv-ln" role="group" aria-label="选择代码行">${nums}</div><pre class="fv-pre"><code id="${srcId}">${highlightCode(norm, lang.id)}</code></pre></div>`;
    } else if (lang) {
      body.classList.add("is-code");
      inner = `<pre class="fv-pre fv-large" id="${srcId}">${(0, shared.esc)(norm)}</pre>`;
    } else if (wrapCard) {
      body.classList.add("is-code");
      inner = `<pre class="fv-pre fv-large" id="${srcId}">${(0, shared.esc)(text)}</pre>`;
    } else {
      inner = `<pre class="fv-pre" id="${srcId}">${(0, shared.esc)(text)}</pre>`;
    }
    body.innerHTML = wrapCard ? `<div class="rv-code-card">${inner}</div>${cut}` : `${inner}${cut}`;
    return lang;
  }
  function renderHTMLFile(body, text, cur, previewURL) {
    const frame = document.createElement("iframe");
    frame.className = "fv-html-sandbox";
    frame.title = "HTML 报告";
    const pane = body.id === "fv-body";
    if (pane) frame.name = "collie-file-pane";
    cur.frame = frame;
    if (previewURL) {
      cur.report = frame;
      cur.scopedHTML = true;
      frame.setAttribute("sandbox", "allow-scripts");
      frame.src = previewURL;
      body.replaceChildren(frame);
      return;
    }
    // The demo and legacy reader can only view a self-contained report.
    frame.addEventListener("load", () => {
      if (frame.parentNode !== body) return;
      const report = frame.contentDocument?.querySelector('iframe[sandbox="allow-scripts"]');
      if (report) {
        cur.report = report;
        report.srcdoc = collieHTMLSelection.reportDocument(text, collieHTMLSelection.bridge(true, pane, Boolean(cur.version)));
      } else body.innerHTML = '<p class="fv-note">无法加载 HTML 阅读器</p>';
    }, { once: true });
    frame.src = "html-viewer.html";
    body.replaceChildren(frame);
  }
  async function openDeliveryPR(task, pr, fromHistory = false) {
    const body = (0, shared.$)("#fv-body"), seq = ++fileSeq;
    fileImageZoom = null;
    quoteSelection.clear();
    closeFeedbackMenu();
    fvCur = null;
    body.classList.remove("is-code");
    syncFileBar("fv", {});
    (0, shared.$)("#fv-name").textContent = pr?.title || "GitHub PR";
    (0, shared.$)("#fv-path").textContent = "";
    body.innerHTML = '<p class="fv-note muted">读取中…</p>';
    showFilePane(task, fromHistory, { deliveryTask: task });
    try {
      pr ||= (await (0, shared.api)(shared.taskDelivery.endpoint(task), { hub: false })).pr;
      if (seq !== fileSeq) return;
      if (!pr) throw new Error("暂时无法读取此 PR");
      (0, shared.$)("#fv-name").textContent = pr.title || "GitHub PR";
      (0, shared.$)("#fv-path").textContent = `${pr.repository} #${pr.number}`;
      syncFileBar("fv", { langLabel: "PR", wideHref: pr.url, wideTitle: "在 GitHub 上打开" });
      if (pr.status === "unavailable") {
        body.innerHTML = '<p class="fv-note">暂时无法读取此 PR。可在 GitHub 上打开，或返回交付重新绑定。</p>';
        return;
      }
      renderHTMLFile(body, collieTaskDelivery.prHTML(pr, shared.esc, document.documentElement.dataset.theme === "dark"), {});
    } catch (err) {
      if (seq === fileSeq) body.innerHTML = `<p class="fv-note">${(0, shared.esc)(err.message)}</p>`;
    }
  }
  async function openDeliveryDiff(task, change, fromHistory = false) {
    const body = (0, shared.$)("#fv-body"), seq = ++fileSeq;
    fileImageZoom = null;
    quoteSelection.clear();
    closeFeedbackMenu();
    fvCur = null;
    body.classList.remove("is-code");
    syncFileBar("fv", {});
    (0, shared.$)("#fv-name").textContent = change?.title || "代码改动";
    (0, shared.$)("#fv-path").textContent = "";
    body.innerHTML = '<p class="fv-note muted">读取中…</p>';
    showFilePane(task, fromHistory, { deliveryTask: task, deliveryDiff: true, inPane: true });
    try {
      const { change: actual, patch, truncated } = await (0, shared.api)(collieTaskDelivery.diffEndpoint(task), { hub: false });
      if (seq !== fileSeq) return;
      (0, shared.$)("#fv-name").textContent = actual.title || "代码改动";
      (0, shared.$)("#fv-path").textContent = `${actual.base.slice(0, 7)} → ${actual.head.slice(0, 7)}`;
      syncFileBar("fv", { langLabel: "Diff", copyable: !!patch, copyTitle: "复制改动" });
      if (!patch) {
        body.innerHTML = '<p class="fv-note">当前提交范围没有文件改动。</p>';
        return;
      }
      body.classList.add("is-code");
      const lines = patch.split("\n").map((line) => {
        const role = line.startsWith("@@") || /^(diff |index |--- |\+\+\+ )/.test(line) ? "meta" :
          line.startsWith("+") ? "add" : line.startsWith("-") ? "remove" : "";
        return role ? `<span class="fv-diff-${role}">${(0, shared.esc)(line)}</span>` : (0, shared.esc)(line);
      });
      body.innerHTML = `<pre class="fv-pre fv-large" id="fv-code-src">${lines.join("\n")}</pre>` +
        (truncated ? '<p class="fv-note muted">改动较长，仅显示前 1 MB。</p>' : "");
    } catch (err) {
      if (seq === fileSeq) body.innerHTML = `<p class="fv-note">${(0, shared.esc)(err.message)}</p>`;
    }
  }
  async function openFile(path, fromHistory = false, { machine, origin, relative = false, inPane = false, scrollTop = 0, imageURL = "", alt = "" } = {}) {
    const sameMachine = machine !== undefined;
    if (!relative && !inPane && IMG_EXT.test(path)) { openLightbox([{ path }], 0); return; }
    const body = (0, shared.$)("#fv-body"), seq = ++fileSeq;
    fileImageZoom = null;
    quoteSelection.clear();
    fvCur = null;
    closeFeedbackMenu();
    const context = origin || feedbackContext();
    if (feedbackOrigin !== context) feedbackTarget = context;
    feedbackOrigin = context;
    (0, shared.loadTargetDefault)();
    body.classList.remove("is-code");
    const isHTML = HTML_EXT.test(path), initMachine = machine ?? fileContextMachine();
    syncFileBar("fv", { wideHref: isHTML ? "" : wideFileHash(path, initMachine, null, sameMachine) });
    (0, shared.$)("#fv-name").textContent = alt || baseFileName(path);
    (0, shared.$)("#fv-path").textContent = path;
    body.innerHTML = `<p class="fv-note muted">读取中…</p>`;
    showFilePane(path, fromHistory, { machine, origin, relative, inPane, imageURL, alt });
    if (imageURL) {
      syncFileBar("fv", {});
      showFileImage(imageURL, alt || baseFileName(path), /\.svg(?:$|[?#])/i.test(imageURL));
      return;
    }
    const tries = sameMachine || (isHTML && initMachine != null) ? [initMachine] : fileTries();
    let f = null;
    try {
      f = await findFile(path, tries, { sameMachine });
    } catch (e) {
      if (seq !== fileSeq) return;
      syncFileBar("fv", {});
      body.innerHTML = `<p class="fv-note">${(0, shared.esc)(e.message)}</p>`;
      return;
    }
    if (seq !== fileSeq) return;
    if (!f) { syncFileBar("fv", {}); body.innerHTML = `<p class="fv-note">在${tries.length > 1 ? "各台电脑" : "这台电脑"}上都没找到这个文件。</p>`; return; }
    const where = (shared.state.machines || []).length > 1 || f.machine ? (0, shared.machineName)(f.machine) + " · " : "";
    (0, shared.$)("#fv-path").textContent = where + f.path + (f.size == null ? "" : " · " + fmtSize(f.size));
    if (fileUrl) URL.revokeObjectURL(fileUrl), fileUrl = "";
    const canDl = f.size == null || f.size <= FILE_DL_MAX;
    const wHref = feedbackFileLink(path, f.machine || "", sameMachine);
    fvCur = { reqPath: path, path: f.path, machine: f.machine || "", kind: f.kind, size: f.size, blob: f.blob, rawText: "", truncated: false, sameMachine };
    if (f.oversized) {
      syncFileBar("fv", { langLabel: "HTML", downloadable: canDl });
      body.innerHTML = '<p class="fv-note">HTML 文件超过 5 MB，无法预览。</p>';
      return;
    }
    if (isHTML) {
      const cur = fvCur, { text, version } = await readQuoteFile(f);
      if (seq !== fileSeq) return;
      initQuoteFile(cur, f, body, text, version, "fv");
      syncFileBar("fv", { langLabel: "HTML", downloadable: canDl, wideHref: wHref, wideTitle: "在浏览器中打开" });
      renderHTMLFile(body, text, cur, f.previewURL);
      drawFeedback();
      return;
    }
    if (f.kind === "image") {
      syncFileBar("fv", { downloadable: canDl, wideHref: wHref });
      fileUrl = URL.createObjectURL(new Blob([f.blob], { type: imgMime(path) }));
      showFileImage(fileUrl, baseFileName(path), imgMime(path) === "image/svg+xml");
      return;
    }
    if (f.kind !== "text") {
      syncFileBar("fv", { downloadable: canDl });
      body.innerHTML = `<p class="fv-note">这个文件不是文本${f.size > 20 << 20 ? "，也太大了" : ""}，没法在这里预览${canDl ? "（可点右上角下载原件）" : ""}。</p>`;
      return;
    }
    const cur = fvCur, { text, version } = await readQuoteFile(f);
    if (seq !== fileSeq) return;
    initQuoteFile(cur, f, body, text, version, "fv");
    const truncated = f.size > f.blob.size;
    fvCur.rawText = text;
    fvCur.truncated = truncated;
    const cut = truncated ? `<p class="fv-note muted">文件有 ${fmtSize(f.size)}，这里只预览前 1 MB（点右上角下载可获取完整原件）。</p>` : "";
    if (MD_EXT.test(path)) {
      syncFileBar("fv", { langLabel: "Markdown", copyable: true, copyTitle: "复制 Markdown 源码", downloadable: canDl, wideHref: wHref });
      body.innerHTML = `<div class="msg assistant fv-md" id="fv-code-src">${renderFileMarkdown(text, cur)}</div>${cut}`;
    } else {
      const lang = renderCodeBody(body, path, text, cut, "fv-code-src", false);
      syncFileBar("fv", { langLabel: lang ? lang.label : "", copyable: true, copyTitle: "复制全文", downloadable: canDl, wideHref: wHref });
    }
    bindQuoteRoot(cur, "fv");
    body.scrollTop = scrollTop;
    body.scrollLeft = 0;
  }
  async function openWideFile(rawQuery, restore = null) {
    const q = new URLSearchParams(String(rawQuery || "").replace(/^\?/, ""));
    const path = (q.get("path") || "").trim();
    const machineHint = (q.get("machine") || "").trim(), isHTML = HTML_EXT.test(path);
    const sameMachine = q.get("same") === "1";
    const body = (0, shared.$)("#rv-body"), sc = (0, shared.$)("#rv-scroller"), seq = ++wideSeq;
    quoteSelection.clear();
    rvCur = null;
    wideFeedback = { from: q.get("from"), target: q.get("feedback") };
    body.classList.remove("is-code");
    syncFileBar("rv", {});
    if (!path) {
      (0, shared.$)("#rv-name").textContent = "文件阅读";
      (0, shared.$)("#rv-path").textContent = "";
      document.title = "文件阅读 · Collie";
      body.innerHTML = `<p class="fv-note muted">缺少文件路径参数。</p>`;
      return;
    }
    const name = path.split("/").pop() || path;
    (0, shared.$)("#rv-name").textContent = name;
    (0, shared.$)("#rv-path").textContent = (machineHint ? (0, shared.machineName)(machineHint) + " · " : "") + path;
    document.title = `${name} · Collie`;
    body.innerHTML = `<p class="fv-note muted">读取中…</p>`;
    const tries = sameMachine || (q.has("machine") && (isHTML || wideFeedback.from)) ? [machineHint] : [...new Set([machineHint, ...fileTries()])];
    let f = null;
    try {
      if (machineHint.includes("!")) await shared.hubsLoaded;
      if (seq !== wideSeq || shared.view !== "file") return;
      f = await findFile(path, tries, { sameMachine });
    } catch (e) {
      if (seq === wideSeq && shared.view === "file") body.innerHTML = `<p class="fv-note">${(0, shared.esc)(e.message)}</p>`;
      return;
    }
    if (seq !== wideSeq || shared.view !== "file") return;
    if (!f) { body.innerHTML = `<p class="fv-note">在${tries.length > 1 ? "各台电脑" : "这台电脑"}上都没找到这个文件。</p>`; return; }
    const where = (shared.state.machines || []).length > 1 || f.machine ? (0, shared.machineName)(f.machine) + " · " : "";
    (0, shared.$)("#rv-path").textContent = where + f.path + (f.size == null ? "" : " · " + fmtSize(f.size));
    if (wideFileUrl) URL.revokeObjectURL(wideFileUrl), wideFileUrl = "";
    const canDl = f.size == null || f.size <= FILE_DL_MAX;
    rvCur = { reqPath: path, path: f.path, machine: f.machine || "", kind: f.kind, size: f.size, blob: f.blob, rawText: "", truncated: false };
    if (f.oversized) {
      syncFileBar("rv", { langLabel: "HTML", downloadable: canDl });
      body.innerHTML = '<p class="fv-note">HTML 文件超过 5 MB，无法预览。</p>';
      return;
    }
    if (isHTML) {
      const cur = rvCur, { text, version } = await readQuoteFile(f);
      if (seq !== wideSeq || shared.view !== "file") return;
      initQuoteFile(cur, f, body, text, version, "rv");
      syncFileBar("rv", { langLabel: "HTML", downloadable: canDl });
      renderHTMLFile(body, text, cur, f.previewURL);
      drawFeedback();
      return;
    }
    if (f.kind === "image") {
      syncFileBar("rv", { downloadable: canDl });
      const ext = path.split(".").pop().toLowerCase();
      wideFileUrl = URL.createObjectURL(new Blob([f.blob], { type: IMG_TYPE[ext] || "image/" + ext }));
      body.innerHTML = `<div class="rv-img"><img src="${wideFileUrl}" alt="${(0, shared.esc)(name)}" data-wide-img="${(0, shared.esc)(path)}"></div>`;
      if (restore) (0, shared.restoreSimpleScroll)(sc, restore); else sc.scrollTop = 0;
      return;
    }
    if (f.kind !== "text") {
      syncFileBar("rv", { downloadable: canDl });
      body.innerHTML = `<p class="fv-note">这个文件不是文本${f.size > 20 << 20 ? "，也太大了" : ""}，没法在这里预览${canDl ? "（可点右上角下载原件）" : ""}。</p>`;
      return;
    }
    const cur = rvCur, { text, version } = await readQuoteFile(f);
    if (seq !== wideSeq || shared.view !== "file") return;
    initQuoteFile(cur, f, body, text, version, "rv");
    const truncated = f.size > f.blob.size;
    rvCur.rawText = text;
    rvCur.truncated = truncated;
    const cut = truncated ? `<p class="fv-note muted">文件有 ${fmtSize(f.size)}，这里只显示前 1 MB（点右上角下载可获取完整原件）。</p>` : "";
    if (MD_EXT.test(path)) {
      syncFileBar("rv", { langLabel: "Markdown", copyable: true, copyTitle: "复制 Markdown 源码", downloadable: canDl });
      body.innerHTML = `<article class="msg assistant rv-md" id="rv-code-src">${renderFileMarkdown(text, cur)}</article>${cut}`;
    } else {
      const lang = renderCodeBody(body, path, text, cut, "rv-code-src", true);
      syncFileBar("rv", { langLabel: lang ? lang.label : "", copyable: true, copyTitle: "复制全文", downloadable: canDl });
    }
    bindQuoteRoot(cur, "rv");
    if (restore) (0, shared.restoreSimpleScroll)(sc, restore);
    else { (0, shared.markProgrammaticScroll)(); sc.scrollTop = sc.scrollLeft = 0; }
  }
  // The file panel retains the conversation that opened it. Only quote cards
  // move when the feedback destination changes.
  let feedbackOrigin = "", feedbackTarget = "", keepFeedbackFile = false, wideFeedback, closeFeedbackToast;
  const feedbackTab = [...crypto.getRandomValues(new Uint32Array(4))].map((n) => n.toString(16).padStart(8, "0")).join("");
  const paneDraftMachine = (id = "") => {
    const at = id.lastIndexOf("@");
    return at >= 0 ? id.slice(at + 1) : (0, shared.hubSuffix)(id);
  };
  const extDraftMachine = (e, id) => e
    ? e.machine || (0, shared.hubSuffix)(e.id)
    : knownShareTargets.find((row) => row.src === "ext" && row.id === id)?.machine || (0, shared.hubSuffix)(id);
  function feedbackContext(form) {
    if (form?.id === "run-composer") return "run:" + shared.runOpen?.root;
    if (form?.id === "composer" || (!form && shared.view === "pane")) return shared.current ? "p:" + shared.current : "collie";
    if (form?.id === "x-composer" || (!form && shared.view === "ext" && !(0, shared.$)("#x-composer").hidden)) return "x:" + extCur;
    return "collie";
  }
  const mainChatTarget = () => ({
    id: "collie", name: "和 Collie 对话", sub: "Collie 主聊天", hash: "#/collie",
    form: (0, shared.$)("#super-composer"), scope: "", node: (0, shared.targetNow)().machine || "",
  });
  function describeFeedback(id) {
    if (id === "collie") return mainChatTarget();
    const key = id.slice(id.indexOf(":") + 1);
    if (id.startsWith("run:")) {
      const run = shared.runs.threads.get(key);
      if (run) return { id, name: "这串回复", sub: "和 Collie 对话", hash: "#/collie", form: (0, shared.$)("#run-composer"), scope: key, node: (0, shared.targetNow)().machine || "" };
    }
    if (id.startsWith("p:")) {
      const agent = (0, shared.find)(key);
      if (agent?.is_agent || (agent && feedbackOrigin === id)) return { id, name: agent.is_agent ? (0, shared.title)(agent) : (0, shared.termName)(agent), sub: `${shared.KIND_LABEL[agent.kind] || agent.kind || "终端"} · ${(0, shared.machineName)(agent.machine)} · ${(0, shared.tilde)(agent.cwd)}`,
        hash: "#/p/" + encodeURIComponent(key), form: (0, shared.$)("#composer"), scope: key, node: paneDraftMachine(key), glyph: (0, shared.glyph)(agent) };
    }
    if (id.startsWith("x:")) {
      const session = ext.find((e) => e.id === key && e.can_send);
      if (session) return { id, name: extName(session), sub: `${shared.KIND_LABEL[session.kind] || session.kind} · ${(0, shared.machineName)(session.machine)} · ${(0, shared.tilde)(session.cwd)}`,
        hash: "#/x/" + encodeURIComponent(key), form: (0, shared.$)("#x-composer"), scope: key, node: extDraftMachine(session) };
    }
    return null;
  }
  async function prepareFeedback(...ids) {
    if (ids.some((id) => id === "collie" || id.startsWith("run:"))) await (0, shared.loadTargetDefault)();
  }
  const feedbackDraft = (t) => t?.form._draftFor(t.scope, t.node);
  const quoteTargetRow = document.createElement("div"), quoteTargetMenu = document.createElement("div");
  quoteTargetRow.className = "qt-row";
  quoteTargetRow.hidden = true;
  quoteTargetRow.innerHTML = `<span>意见发到</span><button type="button" class="qt-to" aria-haspopup="dialog" aria-expanded="false"><img src="icon.svg" alt="" hidden><span></span>${(0, shared.ico)("chevron-down")}</button><span class="qt-n"></span>`;
  (0, shared.$)("#fv-path").after(quoteTargetRow);
  quoteTargetMenu.className = "qt-menu";
  quoteTargetMenu.hidden = true;
  quoteTargetMenu.setAttribute("role", "dialog");
  quoteTargetMenu.setAttribute("aria-label", "意见发到哪个会话");
  document.body.append(quoteTargetMenu);

  function drawFeedback() {
    const t = describeFeedback(feedbackTarget);
    const list = feedbackDraft(t)?.quotes || [];
    if (quoteSelection.pending()) closeFeedbackToast?.();
    const cur = fvCur;
    const seen = cur?.version && (0, shared.$)("#app").classList.contains("has-file");
    quoteTargetRow.hidden = !seen || (!list.length && quoteSelection.pending()?.cur !== cur);
    if (!seen) return;
    const currentCount = list.filter((q) => shared.fileQuotes.fileKey(q) === shared.fileQuotes.fileKey(cur)).length;
    (0, shared.$)(".qt-to img", quoteTargetRow).hidden = t?.id !== "collie";
    (0, shared.$)(".qt-to span", quoteTargetRow).textContent = t?.name || "选择会话";
    (0, shared.$)(".qt-n", quoteTargetRow).innerHTML = list.length ? `已引用 <b>${currentCount}</b> 段${list.length > currentCount ? `（共 ${list.length} 段）` : ""}` : "";
    (0, shared.$)("#fv-wide").href = feedbackFileLink(cur.reqPath, cur.machine, cur.sameMachine);
    shared.fileQuotes.mark(cur, list);
  }
  const feedbackFileLink = (path, machine, sameMachine = false) => wideFileHash(path, machine,
    feedbackTarget ? { from: feedbackTab, target: feedbackTarget } : null, sameMachine);

  function closeFeedbackMenu(focus = false) {
    quoteTargetMenu.hidden = true;
    (0, shared.$)(".qt-to", quoteTargetRow).setAttribute("aria-expanded", "false");
    if (focus) (0, shared.$)(".qt-to", quoteTargetRow).focus({ preventScroll: true });
  }
  (0, shared.$)(".qt-to", quoteTargetRow).addEventListener("click", (e) => {
    if (!quoteTargetMenu.hidden) { closeFeedbackMenu(true); return; }
    closeFeedbackToast?.();
    const ids = new Set([feedbackOrigin, "collie", ...shared.state.agents.filter((a) => !(0, shared.isLocalRouter)(a)).map((a) => "p:" + a.pane_id)]);
    const choices = [...ids].filter(Boolean).map(describeFeedback).filter(Boolean);
    quoteTargetMenu.innerHTML = `<h5>意见发到哪个会话</h5>` + choices.map((t) => `
      <button type="button" class="item" data-feedback="${(0, shared.esc)(t.id)}" aria-pressed="${t.id === feedbackTarget}">
        <span class="glyph">${t.id === "collie" ? '<img src="icon.svg" alt="">' : t.glyph || (0, shared.ico)("message-square-text")}</span>
        <span class="body"><span class="name">${(0, shared.esc)(t.name)}</span><span class="sub">${(0, shared.esc)(t.sub)}</span></span>
        <span class="tick">${(0, shared.ico)("check")}</span>
      </button>`).join("") + "<p>已引用的段落会移到选中的会话。原有文字和附件留在各自的草稿里。</p>";
    quoteTargetMenu.hidden = false;
    const anchor = e.currentTarget, r = anchor.getBoundingClientRect();
    anchor.setAttribute("aria-expanded", "true");
    quoteTargetMenu.style.left = Math.max(8, Math.min(r.left, innerWidth - quoteTargetMenu.offsetWidth - 8)) + "px";
    quoteTargetMenu.style.top = Math.max(8, Math.min(r.bottom + 6, innerHeight - quoteTargetMenu.offsetHeight - 8)) + "px";
    ((0, shared.$)('[aria-pressed="true"]', quoteTargetMenu) || (0, shared.$)("button", quoteTargetMenu))?.focus({ preventScroll: true });
  });
  quoteTargetMenu.addEventListener("click", async (e) => {
    const nextId = e.target.closest("[data-feedback]")?.dataset.feedback;
    if (!nextId) return;
    closeFeedbackMenu(true);
    if (nextId === feedbackTarget) return;
    const seq = fileSeq, previous = feedbackTarget;
    await prepareFeedback(previous, nextId);
    if (seq !== fileSeq || feedbackTarget !== previous) return;
    const prev = describeFeedback(previous), next = describeFeedback(nextId);
    if (!next) return;
    const from = feedbackDraft(prev), to = feedbackDraft(next);
    await Promise.all([from?.loading, to?.loading]);
    if (seq !== fileSeq || feedbackTarget !== previous) return;
    const moved = from?.quotes || [];
    if (moved.length) {
      to.quotes = to.quotes.concat(moved);
      from.quotes = [];
      prev.form._refreshQuotes(from);
      next.form._refreshQuotes(to);
    }
    feedbackTarget = nextId;
    drawFeedback();
    if (moved.length) {
      if (!(0, shared.narrow)()) focusFeedback(next);
      if ((0, shared.narrow)()) showFeedbackToast(`引用改发到「${next.name}」`, next, moved.at(-1).id);
      else (0, shared.toast)(`引用改发到「${next.name}」`);
    }
  });
  document.addEventListener("pointerdown", (e) => {
    if (!e.target.closest(".qt-menu, .qt-to")) closeFeedbackMenu();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !quoteTargetMenu.hidden) { e.preventDefault(); closeFeedbackMenu(true); }
  });

  function focusFeedback(t, id) {
    if ((0, shared.narrow)() && (0, shared.$)("#app").classList.contains("has-file")) {
      // Keep the existing file history entry so back and forward still work.
      if (location.hash === t.hash && (!t.id.startsWith("run:") || t.scope === shared.runOpen?.root) && history.state?.file) {
        addEventListener("popstate", () => t.form._refreshQuotes(feedbackDraft(t), id), { once: true });
        dismissFile();
        return;
      }
      closeFilePane();
    }
    if (location.hash !== t.hash) {
      const path = (0, shared.$)("#app").classList.contains("has-file") ? fvCur?.reqPath : "";
      (0, shared.discardForwardFiles)();
      history.pushState({ collieIdx: shared.navCur + 1, colliePrev: shared.navHash }, "", t.hash);
      keepFeedbackFile = !!path;
      try { (0, shared.route)(); } finally { keepFeedbackFile = false; }
      if (path) showFilePane(path);
    }
    if (t.id.startsWith("run:") && shared.runOpen?.root !== t.scope) openRun(t.scope);
    if (t.form.id === "composer" && curMode() !== "chat") setMode("chat");
    t.form._refreshQuotes(feedbackDraft(t), id);
  }
  function showFeedbackToast(message, t, id) {
    closeFeedbackToast?.();
    closeFeedbackToast = (0, shared.toast)(message, "", { nearFile: true, action: { label: "回去写意见", onClick: () => focusFeedback(t, id) } });
  }

  function addFeedback(q, t, fromWide = false) {
    const draft = feedbackDraft(t);
    q.id = [...crypto.getRandomValues(new Uint32Array(2))].map((n) => n.toString(16)).join("-");
    draft.quotes.push(q);
    t.form._refreshQuotes(draft);
    drawFeedback();
    if ((0, shared.narrow)() || fromWide) showFeedbackToast(`已引用${shared.fileQuotes.where(q)} · 发到「${t.name}」`, t, q.id);
    else focusFeedback(t, q.id);
  }
  const sendFeedback = shared.fileQuotes.relay(feedbackTab, async (q, id, until) => {
    if (!shared.booted || (0, shared.$)("#app").hidden || shared.view === "file" || typeof id !== "string" || !shared.fileQuotes.validQuote(q)) return false;
    await prepareFeedback(id);
    if (Date.now() >= until || (0, shared.$)("#app").hidden || shared.view === "file") return false;
    const t = describeFeedback(id);
    if (!t) return false;
    addFeedback(q, t, true);
    return true;
  });
  const copySelection = async (text, message) => { await copy(text); (0, shared.toast)(message); };
  const quoteSelection = shared.fileQuotes.bindSelection({
    current: () => shared.view === "file" ? rvCur : (0, shared.$)("#app").classList.contains("has-file") ? fvCur : null,
    getView: () => shared.view, copy: copySelection, changed: drawFeedback, icon: shared.ico,
    add: async (q, from) => {
      if (from === "file") {
        const delivered = await sendFeedback(wideFeedback.from, wideFeedback.target, q);
        if (delivered) (0, shared.toast)("已引用到原标签页的输入框");
        else {
          const text = shared.fileQuotes.format([q]);
          try { await copySelection(text, "已复制带出处的引用"); }
          catch (err) {
            (0, shared.toast)(err.message, "attn", { action: { label: "复制带出处的引用", onClick: () => copySelection(text, "已复制带出处的引用") } });
          }
        }
        return;
      }
      const seq = fileSeq, id = feedbackTarget;
      await prepareFeedback(id);
      if (seq !== fileSeq || feedbackTarget !== id) return;
      const t = describeFeedback(id);
      if (!t) throw new Error("请选择意见发到哪个会话");
      addFeedback(q, t);
    },
  });

  const quoteVersion = (f) => /^[0-9a-f]{7}$/.test(f.version) ? f.version : shared.fileQuotes.version(f.blob);
  async function readQuoteFile(f) {
    if (!f.blob) return { text: "", version: "" };
    const [text, version] = await Promise.all([f.blob.text(), Promise.resolve().then(() => quoteVersion(f)).catch((err) => {
      console.warn("读取文件版本：", err);
      return "";
    })]);
    return { text, version };
  }
  function initQuoteFile(cur, f, body, text, version, prefix) {
    const partial = Boolean(f.blob && f.size > f.blob.size);
    Object.assign(cur, { version, partial, body, source: f.kind === "html" ? text : "", node: (0, shared.machineName)(cur.machine), at: new Date().toISOString(),
      onError: (err) => (0, shared.toast)(err.message, "attn") });
    cur.setVersion = (next) => {
      if (!next) return;
      cur.version = next;
      const meta = (0, shared.$)("#" + prefix + "-path");
      const label = (0, shared.$)(".fv-ver", meta);
      if (label) label.textContent = shared.fileQuotes.versionLabel(cur);
      else meta.append(" · ", Object.assign(document.createElement("span"), { className: "fv-ver", textContent: shared.fileQuotes.versionLabel(cur) }));
      updateFeedbackVersion(cur, next);
    };
    cur.setVersion(version);
  }
  function bindQuoteRoot(cur, prefix) {
    cur.root = (0, shared.$)("#" + prefix + "-code-src");
    cur.code = cur.body.classList.contains("is-code");
    if (cur.code) cur.lines = cur.root.textContent.split("\n");
    drawFeedback();
  }
  const quoteDrafts = function* () {
    for (const form of (0, shared.$$)("form.composer")) {
      for (const draft of form._quoteDrafts?.() || []) {
        if (draft.quotes.length) yield { form, draft };
      }
    }
  };
  function updateFeedbackVersion(file, latest) {
    const key = shared.fileQuotes.fileKey(file);
    let notify = false;
    for (const { form, draft } of quoteDrafts()) {
      let updated = false;
      for (const q of draft.quotes) {
        if (shared.fileQuotes.fileKey(q) !== key || (q.latest || q.version) === latest) continue;
        q.latest = latest;
        updated = true;
      }
      if (updated && form._refreshQuotes(draft) && form.getClientRects().length) {
        notify ||= draft.quotes.some((q) => shared.fileQuotes.fileKey(q) === key && q.version !== latest);
      }
    }
    if (notify) (0, shared.toast)(`${file.path.split("/").pop()} 在你引用后更新了，引用里仍是你看到的那版`, "attn");
  }
  let feedbackChecking = false;
  async function refreshFeedback() {
    if (feedbackChecking || document.hidden || (0, shared.$)("#app").hidden) return;
    const files = new Map();
    for (const { draft } of quoteDrafts()) {
      for (const q of draft.quotes) files.set(shared.fileQuotes.fileKey(q), q);
    }
    feedbackChecking = true;
    try {
      await Promise.all([...files.values()].map(async (q) => {
        try {
          const result = await fetchFile(q.path, q.machine, { signal: AbortSignal.timeout(5000), versionOnly: true });
          if (result) updateFeedbackVersion(q, result.version);
        } catch (err) { console.debug("检查引用版本：", err.message); }
      }));
    } finally { feedbackChecking = false; }
  }
  setInterval(refreshFeedback, 15000);
  document.addEventListener("visibilitychange", refreshFeedback);
  addEventListener("resize", drawFeedback);

  (0, shared.$)("#fv-dl")?.addEventListener("click", () => downloadCurFile(fvCur));
  (0, shared.$)("#rv-dl")?.addEventListener("click", () => downloadCurFile(rvCur));
  (0, shared.$)("#rv-home")?.addEventListener("click", (ev) => {
    if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    if (shared.navCur > 0) {
      ev.preventDefault();
      (0, shared.goBack)();
    }
  });
  // Images a message carries ("[image:~/.collie/images/….png]", saved from the
  // agent's transcript on its computer) show as thumbnails; tap for the lightbox.
  const IMG_TOKEN = /\[image:(~\/\.collie\/images\/[0-9a-f]+\.(?:png|jpe?g|gif|webp|svg))\]\n?/gi;
  // File preview images belong to one machine. Chat paths keep their existing lookup.
  const thumbKey = (path, machine) => machine === undefined ? path : JSON.stringify([machine, path]);
  const thumbs = new Map();    // key -> object URL, kept so redraws don't refetch
  const thumbMeta = new Map(); // key -> { size, machine, path, thumb }
  const IMG_RUN = /(?:\[image:~\/\.collie\/images\/[0-9a-f]+\.(?:png|jpe?g|gif|webp|svg)\]\n?)+/gi;
  const thumbBtn = (p) => `<button type="button" class="thumb" data-img="${(0, shared.esc)(p)}" aria-label="${(0, shared.esc)("查看大图 " + (p.split("/").pop() || "图片"))}"><img alt=""${thumbs.get(p) ? ` src="${thumbs.get(p)}"` : ""}></button>`;
  const withImages = (html) => html.includes("[image:") ? html.replace(IMG_RUN, (run) => `<span class="thumbs">${run.replace(IMG_TOKEN, (_, p) => thumbBtn(p))}</span>`) : html;
  // Thumbnails are also kept in Cache Storage, so a reopened app shows them
  // without asking any computer. Files Collie names itself (pictures saved from
  // a transcript, uploads) never change; any other path is asked again after
  // the kept copy shows. Signing out drops the cache with the other collie-*.
  const IMG_CACHE = "collie-img", IMG_CACHE_MAX = 400, IMG_KEEP_MAX = 5 << 20, IMG_TRIM_EVERY = 20;
  let imgPuts = IMG_TRIM_EVERY - 1; // trim on the first put, then every 20th
  const IMG_FIXED = /\/\.collie\/(?:images|uploads)\//;
  const imgKey = (p) => "/__img?p=" + encodeURIComponent(p);
  const imgCache = () => (window.caches ? caches.open(IMG_CACHE) : Promise.reject(new Error("no Cache Storage")));
  async function keptImage(path, key) {
    try {
      const res = await (await imgCache()).match(imgKey(key));
      if (!res) return null;
      const h = res.headers;
      return { blob: await res.blob(), size: +h.get("X-File-Size") || 0, machine: h.get("X-File-Machine") || "",
        path: h.get("X-File-Path") || path, thumb: h.get("X-File-Thumb") === "1" };
    } catch (err) { console.warn("kept image:", err); return null; }
  }
  async function keepImage(key, f) {
    if (f.blob.size > IMG_KEEP_MAX) return;
    try {
      const c = await imgCache();
      await c.put(imgKey(key), new Response(f.blob, { headers: { "Content-Type": imgMime(f.path), "X-File-Size": String(f.size),
        "X-File-Machine": f.machine || "", "X-File-Path": f.path || "", "X-File-Thumb": f.thumb ? "1" : "" } }));
      if (++imgPuts % IMG_TRIM_EVERY) return;
      const ks = await c.keys();
      for (const k of ks.slice(0, Math.max(0, ks.length - IMG_CACHE_MAX))) await c.delete(k);
    } catch (err) { console.warn("keep image:", err); }
  }
  const sameBlob = async (a, b) => {
    if (a.size !== b.size) return false;
    const [x, y] = await Promise.all([a.arrayBuffer(), b.arrayBuffer()]).then((v) => v.map((u) => new Uint8Array(u)));
    return x.every((v, i) => v === y[i]);
  };
  // Show the image in every matching thumbnail on the page.
  function showThumb(p, f, machine) {
    const key = thumbKey(p, machine);
    const u = URL.createObjectURL(new Blob([f.blob], { type: imgMime(p) })), old = thumbs.get(key);
    if (old && lbImg.getAttribute("src") !== old) URL.revokeObjectURL(old);
    thumbs.set(key, u);
    thumbMeta.set(key, { size: f.size, machine: f.machine, path: f.path, thumb: f.thumb });
    for (const el of document.querySelectorAll(".thumb[data-img] img")) {
      const button = el.parentElement;
      if (thumbKey(button.dataset.img, button.dataset.imgMachine) === key) {
        el.src = u;
        button.classList.remove("broken");
      }
    }
    return u;
  }
  async function loadThumb(img) {
    const { img: p, imgMachine: machine } = img.parentElement.dataset;
    const key = thumbKey(p, machine);
    // File previews reuse thumbnails until a page reload revalidates the cached file.
    if (thumbs.get(key)) { img.src = thumbs.get(key); return; }
    if (p.startsWith(LOCAL_PATH)) return; // a file of a message being sent, not on any computer
    if (thumbs.has(key)) return; // on its way; it fills every copy when it lands
    thumbs.set(key, "");
    const kept = await keptImage(p, key);
    if (kept) showThumb(p, kept, machine);
    if (kept && IMG_FIXED.test(p)) return;
    try {
      const f = machine === undefined
        ? await findFile(p, fileTries(), { thumb: true })
        : await fetchFile(p, machine, { thumb: true, sameMachine: true });
      if (!f || f.kind !== "image") throw new Error("图片读不到");
      if (kept && await sameBlob(kept.blob, f.blob)) return;
      if (thumbMeta.get(key)?.thumb === false) return; // the lightbox brought the original meanwhile
      showThumb(p, f, machine);
      keepImage(key, f);
    } catch (err) {
      if (kept || thumbs.get(key)) return;
      thumbs.delete(key);
      img.parentElement.classList.add("broken");
    }
  }
  // A picture you attach shows from your own copy once it is uploaded.
  function seedImage(p, file, machine) {
    if (!IMG_EXT.test(p) || !file.type.startsWith("image/")) return;
    const f = { blob: file, size: file.size, machine: machine || "", path: p, thumb: false };
    showThumb(p, f);
    keepImage(p, f);
  }
  // Under each Collie message, on hover: copy, quote, pin, and when it was said.
  const ICON_COPY = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/></svg>`;
  const ICON_QUOTE = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M16 3a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2 1 1 0 0 1 1 1v1a2 2 0 0 1-2 2 1 1 0 0 0-1 1v2a1 1 0 0 0 1 1 6 6 0 0 0 6-6V5a2 2 0 0 0-2-2z"/><path d="M5 3a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2 1 1 0 0 1 1 1v1a2 2 0 0 1-2 2 1 1 0 0 0-1 1v2a1 1 0 0 0 1 1 6 6 0 0 0 6-6V5a2 2 0 0 0-2-2z"/></svg>`;
  const pinActBtn = (id, pinned) => `<button type="button" class="pin-btn${pinned ? " on" : ""}" data-pin="${(0, shared.esc)(id)}" aria-pressed="${pinned}" title="${pinned ? "取消钉住" : "钉住"}" aria-label="${pinned ? "取消钉住" : "钉住"}">${shared.ICON_PIN}</button>`;
  const msgActs = (e, at, pinned = false) => e.id ? `<div class="msg-acts">
      <button type="button" data-copy="${(0, shared.esc)(e.id)}" title="复制" aria-label="复制">${ICON_COPY}</button>
      <button type="button" class="re-btn" data-re="${(0, shared.esc)(e.id)}" title="引用回复" aria-label="引用回复">${ICON_QUOTE}</button>
      ${pinActBtn(e.id, pinned)}
      ${at ? `<span class="t">${(0, shared.esc)((0, shared.sepTime)(at))}</span>` : ""}</div>` : "";
  // Under your own message, at its right edge: when you said it, copy, and pin.
  const mineActs = (e, at, pinned = false) => e.id ? `<div class="msg-acts">${at ? `<span class="t">${(0, shared.esc)((0, shared.sepTime)(at))}</span>` : ""}
      <button type="button" data-copy="${(0, shared.esc)(e.id)}" title="复制" aria-label="复制">${ICON_COPY}</button>
      ${pinActBtn(e.id, pinned)}</div>` : "";
  // What a message answers, as a quiet line above it; attr makes it a link.
  const quoteLine = (q, attr = "") => `<${attr ? "a" : "div"} class="re" ${attr} title="${(0, shared.esc)(q.text)}"><span class="re-who">${(0, shared.esc)(q.who)}</span>${(0, shared.esc)(plainLine(q.text))}</${attr ? "a" : "div"}>`;
  // One of your messages or Collie's, in the chat or in a run beside it.
  function inboxReminderHTML(entry) {
    const reminder = entry.inbox_reminder;
    if (!reminder || !(0, shared.inboxLink)(reminder.href)) return "";
    const href = reminder.draft ? reminder.href + "?draft=" + entry.id : reminder.href;
    const label = reminder.draft ? "打开收件箱草稿" : "打开收件箱";
    if (!(0, shared.inboxLink)(href) || entry.text.endsWith(`[${label}](${href})`)) return "";
    return `<p><a href="${(0, shared.esc)(href)}">${label}</a></p>`;
  }
  function talkHTML(e, { quote = "", cont = false, pinned = false, opts = "", more = "", receipt = "" }) {
    const at = +new Date(e.at) || 0, tip = at ? ` title="${(0, shared.esc)((0, shared.fullTime)(at))}"` : "";
    const pinBadge = pinned ? `<div class="pin-ind">${shared.ICON_PIN}<span>已钉住</span></div>` : "";
    if (e.role === "user") {
      return `<div class="mine${pinned ? " is-pinned" : ""}${receipt ? " has-receipt" : ""}">${pinBadge}<div class="msg user${e.receipt?.state === "sending" ? " sending" : ""}" data-id="${(0, shared.esc)(e.id)}"${tip}>${quote}${userText(e.text)}</div>${more}${mineActs(e, at, pinned)}${receipt}</div>`;
    }
    return `<div class="say${cont ? " cont" : ""}${pinned ? " is-pinned" : ""}"><span class="avatar">${cont ? "" : `<img src="icon.svg" alt="">`}</span><div class="msg assistant" data-id="${(0, shared.esc)(e.id)}"${tip}>${pinBadge}${quote}${md(e.text, { rich: true })}${imagesIn(e.text)}${inboxReminderHTML(e)}${opts}${more}${msgActs(e, at, pinned)}</div></div>`;
  }
  async function copyText(t) {
    if (navigator.clipboard && window.isSecureContext) {
      try { await navigator.clipboard.writeText(t); return true; } catch {}
    }
    // Plain-HTTP LAN addresses have no Async Clipboard API: synchronous textarea fallback.
    const ta = Object.assign(document.createElement("textarea"), { value: t });
    ta.setAttribute("readonly", "");
    ta.style.cssText = "position:fixed;inset-block-start:0;opacity:0";
    document.body.append(ta);
    ta.select();
    try { return document.execCommand("copy"); } catch { return false; } finally { ta.remove(); }
  }
  const copyTimers = new WeakMap();
  let lastCopyMsg = "";
  function reportCopy(button, ok) {
    const tip = button.nextElementSibling;
    clearTimeout(copyTimers.get(button));
    button.removeAttribute("data-copied");
    button.removeAttribute("data-failed");
    let msg = ok ? "已复制" : "复制失败";
    if (msg === lastCopyMsg) msg += "\u00A0";
    lastCopyMsg = msg;
    if (tip) tip.textContent = "";
    void button.offsetWidth;
    button.setAttribute(ok ? "data-copied" : "data-failed", "");
    if (tip) requestAnimationFrame(() => { tip.textContent = msg; });
    copyTimers.set(button, setTimeout(() => {
      button.removeAttribute("data-copied");
      button.removeAttribute("data-failed");
      if (tip) tip.textContent = "";
    }, 1500));
  }
  async function invokeCopy(button, target) {
    const cur = target?.id === "fv-code-src" ? fvCur : target?.id === "rv-code-src" ? rvCur : null;
    if (cur) {
      if (cur.truncated) {
        if (cur.size > FILE_COPY_MAX) {
          reportCopy(button, false);
          (0, shared.toast)("文件超过 20 MB，请点下载按钮获取完整原件", "attn");
          return;
        }
        try {
          const full = await fetchFullTextForCopy(cur);
          const ok = await copyText(full);
          reportCopy(button, ok);
          if (!ok) (0, shared.toast)("完整全文已加载，再点一次即可复制");
        } catch (err) {
          reportCopy(button, false);
          (0, shared.toast)(err.message || "复制失败", "attn");
        }
        return;
      }
      if (!cur.rawText) return;
      reportCopy(button, await copyText(cur.rawText));
      return;
    }
    const text = target?.textContent || "";
    if (!text) return;
    reportCopy(button, await copyText(text));
  }
  if ("CommandEvent" in window) {
    document.addEventListener("command", (ev) => {
      if (ev.command === "--copy") invokeCopy(ev.source, ev.target);
    }, true);
  } else {
    document.addEventListener("click", (ev) => {
      const btn = ev.target.closest('button[command="--copy"]');
      if (!btn) return;
      const target = document.getElementById(btn.getAttribute("commandfor"));
      if (target) invokeCopy(btn, target);
    });
  }
  document.addEventListener("click", async (ev) => {
    const pb = ev.target.closest(".pin-btn[data-pin]");
    if (pb) { ev.preventDefault(); (0, shared.togglePin)(pb.dataset.pin); return; }
    const b = ev.target.closest("[data-copy]");
    if (!b) return;
    const e = (0, shared.chatEntries)().find((x) => x.id === b.dataset.copy);
    if (e) (0, shared.toast)(await copyText(e.text) ? "已复制" : "复制失败", "");
  });
  // A reply's quote of your message: take you to it.
  document.addEventListener("click", (e) => {
    const a = e.target.closest("a.re[data-goto]");
    if (!a) return;
    e.preventDefault();
    (0, shared.jumpToEntry)(a.dataset.goto);
  });
  // No hover on a phone: tap a Collie chat message to see when it was said.
  document.addEventListener("click", (e) => {
    if (!matchMedia("(hover: none)").matches) return;
    const m = e.target.closest(":is(#v-collie, #run-view) :is(.msg[data-time], .say .msg, .mine .msg)");
    if (m && e.target.closest("a, button, .thumb, img")) return;
    for (const x of document.querySelectorAll(":is(#v-collie, #run-view) .msg.show-time")) if (x !== m) x.classList.remove("show-time");
    m?.classList.toggle("show-time");
  });
  new MutationObserver(() => {
    for (const img of document.querySelectorAll(".thumb img:not([src])")) if (!img.dataset.asked) { img.dataset.asked = 1; loadThumb(img); }
  }).observe(document.body, { childList: true, subtree: true });

  // ───────────────────────────── fullscreen image lightbox
  const lightbox = (0, shared.$)("#lightbox"), lbStage = (0, shared.$)("#lb-stage"), lbImg = (0, shared.$)("#lb-img");
  const lbName = (0, shared.$)("#lb-name"), lbCount = (0, shared.$)("#lb-count"), lbMeta = (0, shared.$)("#lb-meta"), lbStatus = (0, shared.$)("#lb-status");
  const lbZoomBtn = (0, shared.$)("#lb-zoom"), lbZoomPct = (0, shared.$)("#lb-zoom-pct"), lbOpenLink = (0, shared.$)("#lb-open"), lbDlLink = (0, shared.$)("#lb-dl");
  const lbPrevBtn = (0, shared.$)("#lb-prev"), lbNextBtn = (0, shared.$)("#lb-next"), lbCloseBtn = (0, shared.$)("#lb-close"), lbEditBtn = (0, shared.$)("#lb-edit");
  let lbItems = [], lbIdx = 0, lbSeq = 0, lbTempUrl = "", lbCurMeta = null, lbEditRefocus = false;
  let lbSavedScroll = null;
  const lbTabProtected = new Set();

  let supportsDisplayTransition;
  function canTransitionDisplay() {
    if (supportsDisplayTransition !== undefined) return supportsDisplayTransition;
    if (!window.CSS?.supports?.("transition-behavior", "allow-discrete") || !document.body) return false;
    const probe = document.createElement("div");
    probe.style.cssText = "transition: display 1s allow-discrete !important; display: block;";
    document.body.appendChild(probe);
    getComputedStyle(probe).display;
    probe.style.display = "none";
    supportsDisplayTransition = getComputedStyle(probe).display === "block";
    probe.remove();
    return supportsDisplayTransition;
  }
  const supportsTopLayerExit = () => !!(window.CSS?.supports?.("overlay", "auto") && canTransitionDisplay());

  function releaseLbTempUrl() {
    if (!lbTempUrl) return;
    const u = lbTempUrl;
    lbTempUrl = "";
    // Never revoke an ObjectURL currently shared with the `thumbs` cache.
    for (const v of thumbs.values()) if (v === u) return;
    if (lbTabProtected.has(u)) {
      setTimeout(() => { lbTabProtected.delete(u); URL.revokeObjectURL(u); }, 60000);
    } else {
      URL.revokeObjectURL(u);
    }
  }
  const cleanImgName = (raw, fallback = "图片") => {
    const s = String(raw || "").split(/[?#]/)[0].replace(/\/+$/, "");
    const n = s.split("/").pop() || "";
    try { return decodeURIComponent(n) || fallback; } catch { return n || fallback; }
  };
  function updateLbMeta() {
    if (!lbMeta) return;
    const parts = [];
    if (lbCurMeta) {
      const multi = (shared.state.machines || []).length > 1;
      if (multi || lbCurMeta.machine) parts.push((0, shared.machineName)(lbCurMeta.machine));
      if (lbCurMeta.isSvg) parts.push("SVG");
      else if (lbCurMeta.width > 0 && lbCurMeta.height > 0) parts.push(`${lbCurMeta.width} × ${lbCurMeta.height}`);
      if (lbCurMeta.size > 0) parts.push(fmtSize(lbCurMeta.size));
    }
    lbMeta.textContent = parts.join(" · ");
  }
  function setLbReady(ready, url = "", dlName = "") {
    // focus waits on Close while the edited picture loads, then goes back
    if (!ready && document.activeElement === lbEditBtn) { lbCloseBtn?.focus({ preventScroll: true }); lbEditRefocus = true; }
    lbEditBtn.disabled = !ready;
    if (ready && lbEditRefocus && document.activeElement === lbCloseBtn && !lbEditBtn.hidden) lbEditBtn.focus({ preventScroll: true });
    if (ready) lbEditRefocus = false;
    if (lbZoomBtn) {
      if (!ready && document.activeElement === lbZoomBtn) lbCloseBtn?.focus({ preventScroll: true });
      lbZoomBtn.disabled = !ready;
    }
    for (const a of [lbOpenLink, lbDlLink]) {
      if (!a) continue;
      if (ready && url) {
        a.href = url;
        a.removeAttribute("aria-disabled");
        a.tabIndex = 0;
      } else {
        a.href = "#";
        a.setAttribute("aria-disabled", "true");
        a.tabIndex = -1;
      }
    }
    if (lbDlLink) {
      if (ready && dlName) lbDlLink.setAttribute("download", dlName);
      else lbDlLink.removeAttribute("download");
    }
  }
  const thumbItem = ({ dataset }) => ({ path: dataset.img, machine: dataset.imgMachine, alt: dataset.imgAlt || "" });
  function collectGallery(triggerEl, fallbackItem) {
    const message = triggerEl?.closest(".msg");
    const thread = message?.closest("#super-thread, #run-thread, #thread, #x-thread");
    const scope = thread || triggerEl?.closest(".rv-md, .fv-md, .mem-body") || message || triggerEl?.closest(".thumbs");
    if (!scope) return { items: [fallbackItem], index: 0 };
    const keyOf = (it) => it.path ? "p:" + thumbKey(it.path, it.machine) : "u:" + it.url;
    const want = keyOf(fallbackItem), seen = new Map(), items = [];
    let index = -1;
    for (const el of scope.querySelectorAll(".thumb[data-img], .md-img-btn[data-img-url], a.fpath[data-path], img")) {
      const owner = thread ? el.closest(".msg") : scope;
      if (!owner || el.closest(".avatar, .re")) continue;
      let item;
      if (el.classList.contains("thumb") && el.dataset.img) {
        item = thumbItem(el);
      } else if (el.classList.contains("md-img-btn") && el.dataset.imgUrl) {
        item = { url: el.dataset.imgUrl, alt: el.dataset.imgAlt || "" };
      } else if (el.matches("a.fpath[data-path]")) {
        const p = el.dataset.path || "";
        if (IMG_EXT.test(p)) item = { path: p, alt: "" };
      } else if (el.tagName === "IMG" && !el.closest(".thumb, .md-img-btn, a[href]")) {
        const u = el.currentSrc || el.getAttribute("src") || "";
        if (u) item = { url: u, alt: el.getAttribute("alt") || "" };
      }
      if (!item) continue;
      if (!seen.has(owner)) seen.set(owner, new Map());
      const indexes = seen.get(owner), key = keyOf(item);
      if (!indexes.has(key)) {
        indexes.set(key, items.length);
        items.push(item);
      } else if (item.alt) {
        items[indexes.get(key)].alt = item.alt;
      }
      if (owner === (thread ? message : scope) && key === want) index = indexes.get(key);
    }
    if (index < 0) { items.push(fallbackItem); index = items.length - 1; }
    return { items, index };
  }
  const lbHasSlide = (idx) => idx >= 0 && idx < lbItems.length;
  const lbZoom = lightbox && collieImageZoom.create({
    root: lightbox, stage: lbStage, image: lbImg, button: lbZoomBtn, percent: lbZoomPct, narrow:shared.narrow, singleClick: true,
    canSwipe: () => lbItems.length > 1, canGo: (dir) => lbHasSlide(lbIdx + dir),
    onSwipe: (dir) => showLbSlide(lbIdx + dir), onBackdrop: closeLightbox,
  });
  async function showLbSlide(idx) {
    if (!lbHasSlide(idx)) return;
    lbIdx = idx;
    const item = lbItems[lbIdx], seq = ++lbSeq;
    releaseLbTempUrl();
    lbZoom.reset(true);
    const multi = lbItems.length > 1;
    lbEditBtn.hidden = !item.edit;
    lbPrevBtn.hidden = !multi;
    lbNextBtn.hidden = !multi;
    lbPrevBtn.setAttribute("aria-disabled", String(!lbHasSlide(lbIdx - 1)));
    lbNextBtn.setAttribute("aria-disabled", String(!lbHasSlide(lbIdx + 1)));
    lbCount.hidden = !multi;
    if (multi) lbCount.textContent = `${lbIdx + 1} / ${lbItems.length}`;

    const name = cleanImgName(item.path || item.url, item.alt || "图片");
    lbName.textContent = item.alt && !item.path ? item.alt : name;
    lbCurMeta = null;
    updateLbMeta();
    setLbReady(false);

    const isSvg = /\.svg(?:$|[?#])/i.test(item.path || item.url || "");
    lbImg.classList.toggle("is-svg", isSvg);
    lbImg.alt = item.alt || name;

    const showErr = (msg) => {
      if (seq !== lbSeq) return;
      lbImg.hidden = true;
      lbImg.removeAttribute("src");
      lbStatus.className = "lb-status";
      lbStatus.textContent = msg;
      lbStatus.hidden = false;
      setLbReady(false);
    };
    const showUrl = (u, meta) => {
      if (seq !== lbSeq) return;
      lbCurMeta = { ...meta, isSvg, width: 0, height: 0 };
      updateLbMeta();
      lbImg.onload = () => {
        if (seq !== lbSeq) return;
        lbStatus.hidden = true;
        lbImg.hidden = false;
        if (lbCurMeta) {
          lbCurMeta.width = lbImg.naturalWidth || 0;
          lbCurMeta.height = lbImg.naturalHeight || 0;
          updateLbMeta();
        }
        setLbReady(true, u, name);
      };
      lbImg.onerror = () => showErr("这张图片加载失败了。");
      lbImg.src = u;
    };

    // 1. Direct remote/static URL (e.g. Markdown ![alt](https://...))
    if (!item.path && item.url) {
      lbImg.hidden = true;
      lbStatus.className = "lb-status loading";
      lbStatus.textContent = "加载图片中…";
      lbStatus.hidden = false;
      showUrl(item.url, {});
      return;
    }

    // 2. Cached in `thumbs`: instant display, zero refetch, never revoked on close.
    const key = thumbKey(item.path, item.machine);
    const cached = thumbs.get(key), cm = thumbMeta.get(key) || {};
    if (cached && !cm.thumb) {
      lbStatus.hidden = true;
      showUrl(cached, { size: cm.size || 0, machine: cm.machine ?? fileContextMachine() ?? "" });
      return;
    }

    // 3. Cross-machine fetch via `findFile` (hub / node / remote hub Bearer).
    // A shrunk thumbnail stands in until the original lands.
    lbImg.onload = lbImg.onerror = null;
    if (cached) {
      lbStatus.hidden = true;
      lbImg.src = cached;
      lbImg.hidden = false;
    } else {
      lbImg.hidden = true;
      lbImg.removeAttribute("src");
      lbStatus.className = "lb-status loading";
      lbStatus.textContent = "读取原图中…";
      lbStatus.hidden = false;
    }
    const tries = item.machine !== undefined ? [item.machine]
      : cached ? [...new Set([cm.machine ?? "", ...fileTries()])] : fileTries();
    // Without the original the stand-in stays: better than an error over a picture.
    const fail = (msg) => { if (!cached) showErr(msg); };
    let f = null;
    try {
      f = await findFile(item.path, tries, { sameMachine: item.machine !== undefined });
    } catch (err) {
      fail(err.message || "打不开这张图片。");
      return;
    }
    if (seq !== lbSeq) return;
    if (!f) {
      fail(`在${tries.length > 1 ? "各台电脑" : "这台电脑"}上都没找到这张图片。`);
      return;
    }
    if (f.kind !== "image") {
      fail(f.size > 20 << 20 ? `这张图片有 ${fmtSize(f.size)}（超过 20 MB），没法直接预览。` : "这个文件不是受支持的图片格式。");
      return;
    }
    let blobUrl;
    const matchingThumb = [...document.querySelectorAll(`.thumb[data-img="${CSS.escape(item.path)}"]`)]
      .some((el) => el.dataset.imgMachine === item.machine);
    if (matchingThumb) {
      blobUrl = showThumb(item.path, { ...f, thumb: false }, item.machine);
    } else {
      blobUrl = lbTempUrl = URL.createObjectURL(new Blob([f.blob], { type: imgMime(item.path) }));
    }
    showUrl(blobUrl, { size: f.size, machine: f.machine });
  }
  function openLightbox(items, index = 0) {
    if (!lightbox || !items?.length) return;
    const sc = (0, shared.viewScroller)(shared.view);
    lbSavedScroll = sc ? { sc, top: sc.scrollTop } : null;
    lbItems = items;
    lightbox.removeAttribute("data-closing");
    if (!lightbox.open) {
      (0, shared.markProgrammaticScroll)(150);
      lightbox.showModal();
      if (lbSavedScroll?.sc && lbSavedScroll.sc.scrollTop !== lbSavedScroll.top) {
        lbSavedScroll.sc.scrollTop = lbSavedScroll.top;
      }
    }
    showLbSlide(index);
  }
  async function closeLightbox() {
    if (!lightbox?.open || lightbox.hasAttribute("data-closing")) return;
    (0, shared.markProgrammaticScroll)(180);
    if (!supportsTopLayerExit()) {
      lightbox.setAttribute("data-closing", "");
      const anims = lightbox.getAnimations({ subtree: true });
      if (anims.length) {
        await Promise.race([
          Promise.allSettled(anims.map((a) => a.finished)),
          new Promise((r) => setTimeout(r, 240)),
        ]);
      }
      if (!lightbox.hasAttribute("data-closing")) return;
      lightbox.removeAttribute("data-closing");
    }
    if (lightbox.open) lightbox.close();
  }
  if (lightbox) {
    // Fallback for browsers without native <dialog closedby="any"> support.
    if (!("closedBy" in HTMLDialogElement.prototype)) {
      lightbox.addEventListener("click", (ev) => {
        if (ev.target !== lightbox) return;
        const r = lightbox.getBoundingClientRect();
        const inside = r.top <= ev.clientY && ev.clientY <= r.top + r.height && r.left <= ev.clientX && ev.clientX <= r.left + r.width;
        if (!inside) closeLightbox();
      });
    }
    lightbox.addEventListener("cancel", (ev) => {
      (0, shared.markProgrammaticScroll)(180);
      if (!supportsTopLayerExit()) {
        ev.preventDefault();
        closeLightbox();
      }
    });
    let lbWheelX = 0, lbWheelLast = 0, lbWheelLock = 0;
    lightbox.addEventListener("close", () => {
      lightbox.returnValue = "";
      lightbox.removeAttribute("data-closing");
      lightbox.classList.remove("is-zoomed", "is-dragging", "no-anim");
      lbSeq++;
      releaseLbTempUrl();
      lbImg.onload = lbImg.onerror = null;
      lbImg.removeAttribute("src");
      lbImg.hidden = true;
      lbStatus.hidden = true;
      lbZoom.reset();
      lbWheelX = 0; lbWheelLast = 0; lbWheelLock = 0;
      if (lbSavedScroll?.sc && lbSavedScroll.sc.scrollTop !== lbSavedScroll.top) {
        (0, shared.markProgrammaticScroll)(120);
        lbSavedScroll.sc.scrollTop = lbSavedScroll.top;
      }
      lbSavedScroll = null;
    });
    lbCloseBtn?.addEventListener("click", () => closeLightbox());
    // the edited picture takes the original's place in the preview
    lbEditBtn.addEventListener("click", async () => {
      const item = lbItems[lbIdx], shown = await item?.edit?.();
      if (!shown || !lightbox.open || !lbItems.includes(item)) return;
      Object.assign(item, shown);
      showLbSlide(lbItems.indexOf(item));
    });
    lbOpenLink?.addEventListener("click", (ev) => {
      if (lbOpenLink.getAttribute("aria-disabled") === "true") { ev.preventDefault(); return; }
      if (lbTempUrl && lbOpenLink.href === lbTempUrl) lbTabProtected.add(lbTempUrl);
    });
    lbDlLink?.addEventListener("click", (ev) => {
      if (lbDlLink.getAttribute("aria-disabled") === "true") ev.preventDefault();
    });
    lbPrevBtn?.addEventListener("click", () => showLbSlide(lbIdx - 1));
    lbNextBtn?.addEventListener("click", () => showLbSlide(lbIdx + 1));
    document.addEventListener("keydown", (ev) => {
      if (!lightbox.open || lightbox.hasAttribute("data-closing") || window.collieImageEditor?.isOpen() || ev.metaKey || ev.ctrlKey || ev.altKey) return;
      if (ev.key === "ArrowLeft" && lbItems.length > 1) { ev.preventDefault(); showLbSlide(lbIdx - 1); }
      else if (ev.key === "ArrowRight" && lbItems.length > 1) { ev.preventDefault(); showLbSlide(lbIdx + 1); }
      else lbZoom.key(ev);
    });
    lightbox.addEventListener("wheel", (ev) => {
      if (lbImg.hidden || lbZoomBtn?.disabled) return;
      ev.preventDefault();
      const now = performance.now();
      const dx = ev.deltaMode === 1 ? ev.deltaX * 16 : ev.deltaX;
      const dy = ev.deltaMode === 1 ? ev.deltaY * 16 : ev.deltaY;
      if (!ev.ctrlKey && lbZoom.scale <= 1.005) {
        if (now < lbWheelLock) return;
        if (lbItems.length > 1 && Math.abs(dx) > Math.abs(dy)) {
          if (now - lbWheelLast > 160) lbWheelX = 0;
          lbWheelLast = now;
          lbWheelX += dx;
          if (Math.abs(lbWheelX) >= 60) {
            const dir = lbWheelX > 0 ? 1 : -1;
            lbWheelX = 0;
            lbWheelLock = now + 450;
            showLbSlide(lbIdx + dir);
          }
          return;
        }
      }
      lbZoom.wheel(ev, dy);
    }, { passive: false });


  }

  document.addEventListener("click", (e) => {
    const copy = e.target.closest(".md-code-copy");
    if (copy) {
      const code = copy.closest(".md-code").querySelector("pre > code");
      copyText(code.textContent).then((ok) => (0, shared.toast)(ok ? "已复制代码" : "复制失败", ok ? "" : "attn"));
      return;
    }
    const t = e.target.closest(".thumb[data-img]");
    if (t) {
      e.preventDefault();
      if (t.closest("#fv-body")) {
        openReaderLink(t.dataset.img, t.dataset.imgMachine);
        return;
      }
      const { items, index } = collectGallery(t, thumbItem(t));
      openLightbox(items, index);
      return;
    }
    const mb = e.target.closest(".md-img-btn[data-img-url]");
    if (mb) {
      e.preventDefault();
      if (mb.closest("#fv-body")) {
        openReaderLink(mb.dataset.imgUrl, undefined, { imageURL: mb.dataset.imgUrl, alt: mb.dataset.imgAlt });
        return;
      }
      const { items, index } = collectGallery(mb, { url: mb.dataset.imgUrl, alt: mb.dataset.imgAlt || "" });
      openLightbox(items, index);
      return;
    }
    const a = e.target.closest("a.fpath");
    if (a) {
      e.preventDefault();
      if (a.dataset.relativeFile) {
        const wide = !!a.closest("#rv-body"), source = wide ? rvCur : fvCur;
        if (!source) return;
        const path = relativeFilePath(source.path, a.dataset.relativeFile);
        if (wide) {
          (0, shared.captureViewScroll)();
          location.hash = wideFileHash(path, source.machine, wideFeedback.from ? wideFeedback : null, true);
        } else openReaderLink(path, source.machine);
        return;
      }
      const path = a.dataset.path || "";
      if (a.closest("#fv-body")) {
        openReaderLink(path, fvCur?.machine);
        return;
      }
      if (IMG_EXT.test(path)) {
        const { items, index } = collectGallery(a, { path });
        openLightbox(items, index);
        return;
      }
      if (shared.view === "file") {
        location.hash = wideFileHash(path, rvCur?.machine, wideFeedback.from ? wideFeedback : null);
        return;
      }
      openFile(path, false, { origin: a.closest("#run-thread") && shared.runOpen ? "run:" + shared.runOpen.root : undefined });
      return;
    }
    const wideImg = e.target.closest(".rv-img img[data-wide-img]");
    if (wideImg) {
      e.preventDefault();
      openLightbox([{ path: wideImg.dataset.wideImg, alt: wideImg.getAttribute("alt") || "" }], 0);
      return;
    }
    const rawImg = e.target.closest(".msg img, .mem-body img, .fv-md img, .rv-md img");
    if (rawImg && !rawImg.closest(".avatar, a[href]")) {
      const u = rawImg.currentSrc || rawImg.getAttribute("src") || "";
      if (u) {
        e.preventDefault();
        if (rawImg.closest("#fv-body")) {
          openReaderLink(u, undefined, { imageURL: u, alt: rawImg.alt });
          return;
        }
        const { items, index } = collectGallery(rawImg, { url: u, alt: rawImg.getAttribute("alt") || "" });
        openLightbox(items, index);
      }
    }
  });
  // Wide screens: a panel to the right of the conversation, which stays
  // usable; its width is dragged and remembered. Narrow ones: full screen.
  const pane = (0, shared.$)("#file-view");
  const setFileW = (w) => document.documentElement.style.setProperty("--file-w", Math.round(w) + "px");
  // The widest the panel may be.
  const fileMax = () => innerWidth - (0, shared.$)(".side").offsetWidth - shared.MAIN_MIN - (0, shared.besideW)("file");
  let paneTimer, fileEntry, fileIdx = -1, fileShut = -1; // as runIdx and runShut
  // Open, it is a step in history of its own, as a run is (layerStep).
  function showFilePane(path, fromHistory = false, { machine, origin, relative, inPane, deliveryTask, deliveryDiff, imageURL, alt } = {}) {
    clearTimeout(paneTimer);
    const previous = (0, shared.$)("#app").classList.contains("has-file") && history.state?.file;
    const replace = !relative && previous;
    const start = fromHistory ? history.state.file.start ?? shared.navCur
      : previous?.start ?? (replace ? shared.navCur : shared.navCur + 1);
    fileEntry = { path, machine, origin, relative, inPane, deliveryTask, deliveryDiff, imageURL, alt, start };
    if (!fromHistory) {
      if (replace) history.replaceState({ ...history.state, file: fileEntry }, "");
      else (0, shared.layerStep)({ file: fileEntry });
      fileIdx = shared.navCur; fileShut = -1;
    }
    shared.fileHistory.set(shared.navCur, start);
    if (!(0, shared.roomFor)("file", 360)) dismissRun();
    // Until it has been dragged: a little under half the window.
    setFileW(Math.max(Math.min(shared.store.get("fileW", 0) || innerWidth * 0.45, fileMax()), 360));
    if (pane.hidden) { pane.hidden = false; pane.offsetWidth; }
    (0, shared.$)("#app").classList.add("has-file");
  }
  function closeFilePane() {
    (0, shared.$)("#app").classList.remove("has-file");
    fileSeq++;
    fileImageZoom = null;
    quoteSelection.clear();
    closeFeedbackMenu();
    (0, shared.$)("#fv-body > :is(.fv-html-sandbox, .fv-img)")?.remove();
    clearTimeout(paneTimer);
    paneTimer = setTimeout(() => {
      pane.hidden = true;
      if (fileUrl) URL.revokeObjectURL(fileUrl), fileUrl = "";
    }, 360);
  }
  function stepFileHistory(steps) {
    // history.go also counts a report iframe's own navigation. Traverse
    // by the app's entry when the browser exposes the Navigation API.
    const nav = window.navigation, current = nav?.currentEntry;
    const target = current && nav.entries()[current.index + steps];
    if (target) {
      nav.traverseTo(target.key).finished.catch((err) => {
        if (err.name !== "AbortError") console.warn("切换文件：", err);
      });
    } else history.go(steps);
  }
  // The back button and system gesture step through linked files. Close and
  // Escape dismiss the whole viewer in one action.
  function dismissFile(back = false) {
    if (history.state?.file && shared.navCur === fileIdx) {
      stepFileHistory(back ? -1 : fileEntry.start - shared.navCur - 1);
      return;
    }
    closeFilePane();
    fileShut = fileEntry.start;
    if (history.state?.file) history.replaceState({ ...history.state, file: undefined }, "");
  }
  // After going back or forward: closed when back before the step that
  // opened it; opened again going forward onto that step.
  function syncFile() {
    let f = history.state?.file;
    if (typeof f === "string") f = { path: f };
    // Returning from a delivery artifact should skip entries from the viewer
    // it replaced, including any links opened inside that viewer.
    const replaced = f && fileEntry?.inPane && !f.inPane && f.start === fileEntry.start && shared.navCur < fileIdx;
    if (f && (replaced || (f.start ?? shared.navCur) === fileShut)) {
      history.replaceState({ ...history.state, file: undefined }, "");
      f = null;
    }
    const open = (0, shared.$)("#app").classList.contains("has-file");
    if (!f) { if (open && shared.navCur < fileIdx) closeFilePane(); return; }
    const stepped = shared.navCur !== fileIdx && (f.scrollTop != null || shared.fileHistory.has(shared.navCur));
    if (!open || fileEntry.path !== f.path || fileEntry.machine !== f.machine ||
        fileEntry.imageURL !== f.imageURL || fileEntry.deliveryTask !== f.deliveryTask || fileEntry.deliveryDiff !== f.deliveryDiff || stepped) {
      fileIdx = shared.navCur;
      if (f.deliveryDiff) openDeliveryDiff(f.deliveryTask, null, true);
      else if (f.deliveryTask) openDeliveryPR(f.deliveryTask, null, true);
      else openFile(f.path, true, f);
    }
  }
  function openReaderLink(path, machine, image = {}) {
    history.replaceState({ ...history.state, file: {
      ...fileEntry, machine: fvCur?.machine ?? fileEntry.machine, scrollTop: (0, shared.$)("#fv-body").scrollTop,
    } }, "");
    openFile(path, false, { machine, origin: feedbackOrigin, relative: true, ...image });
  }
  const canSwipeFile = (direction) => {
    const start = history.state?.file?.start;
    return (direction === -1 || direction === 1) && start != null && shared.navCur === fileIdx &&
      (0, shared.$)("#app").classList.contains("has-file") && shared.fileHistory.get(shared.navCur + direction) === start;
  };
  function syncFileSwipeState() {
    fvCur?.report?.contentWindow?.postMessage({
      type: "collie-file-swipe-state", back: canSwipeFile(-1), forward: canSwipeFile(1),
    }, "*");
  }
  function swipeFile(direction) {
    if (canSwipeFile(direction)) stepFileHistory(direction);
  }
  collieHTMLSelection.bindSwipe(pane, canSwipeFile, swipeFile, (target, event) =>
    Boolean(target.closest("button, .fv-grip, .fv-img.is-zoomed") ||
      (event.type === "touchstart" && target.closest(".fv-img-stage"))));
  addEventListener("message", (e) => {
    if (e.origin !== "null" || !fvCur?.report || e.source !== fvCur.report.contentWindow ||
        !(0, shared.$)("#app").classList.contains("has-file")) return;
    if (e.data?.type === "collie-file-swipe-ready") syncFileSwipeState();
    if (e.data?.type === "collie-file-swipe") swipeFile(e.data.direction);
    if (e.data?.type === "collie-file-image" && fvCur.scopedHTML) {
      const url = collieHTMLSelection.scopedImage(e.data.url, fvCur.frame.src);
      if (url) openReaderLink(baseFileName(url.href), undefined, { imageURL: url.href });
    }
  });

  function showFileImage(url, alt, svg = false) {
    const body = (0, shared.$)("#fv-body");
    body.innerHTML = `<div class="fv-img">
      <div class="fv-img-stage" tabindex="0" aria-label="图片预览"><img alt="${(0, shared.esc)(alt)}" draggable="false"></div>
      <button type="button" class="btn small fv-zoom" aria-pressed="false"><span>1x</span></button>
    </div>`;
    const root = (0, shared.$)(".fv-img", body), stage = (0, shared.$)(".fv-img-stage", root), image = (0, shared.$)("img", stage), button = (0, shared.$)(".fv-zoom", root);
    image.classList.toggle("is-svg", svg);
    image.src = url;
    fileImageZoom = collieImageZoom.create({ root, stage, image, button, percent: (0, shared.$)("span", button), narrow:shared.narrow,
      canSwipe: () => canSwipeFile(-1) || canSwipeFile(1), canGo: canSwipeFile, onSwipe: swipeFile });
    fileImageZoom.render();
    stage.addEventListener("wheel", (ev) => {
      if (!ev.ctrlKey && Math.abs(ev.deltaX) > Math.abs(ev.deltaY)) return;
      ev.preventDefault();
      fileImageZoom.wheel(ev, ev.deltaY * (ev.deltaMode === 1 ? 16 : 1));
    }, { passive: false });
  }
  document.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey ||
        e.target.closest("input, textarea, select, [contenteditable], dialog[open]") ||
        (!pane.contains(e.target) && e.target !== document.body) || !(0, shared.$)("#app").classList.contains("has-file") ||
        !(0, shared.$)(".fv-img", pane) || (0, shared.$)("dialog[open]")) return;
    fileImageZoom.key(e);
  });
  pane.addEventListener("click", (e) => {
    const button = e.target.closest("[data-fv-close]");
    if (button) dismissFile(button.classList.contains("fv-back"));
  });
  document.addEventListener("keydown", (e) => { if (!e.defaultPrevented && e.key === "Escape" && !pane.hidden && !document.querySelector("dialog[open]")) dismissFile(); });
  let fileDragW = 0;
  (0, shared.dragGrip)((0, shared.$)("#fv-grip"), {
    onStart: fileMax,
    onMove: (x, max) => setFileW(fileDragW = Math.max(Math.min(innerWidth - x, max), 360)),
    onEnd: () => shared.store.set("fileW", Math.round(fileDragW)),
  });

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
    return `<button type="button" class="run-more${on ? " on" : ""}" data-run="${(0, shared.esc)(r)}" aria-expanded="${on}">${ICON_RUN}<span>${t.items.length} 条回复</span>${ICON_MORE}</button>`;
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
    if (!fromHistory) {
      if (shared.runOpen && history.state?.run) history.replaceState({ ...history.state, run: root }, "");
      else (0, shared.layerStep)({ run: root });
      runIdx = shared.navCur; runShut = -1;
    }
    clearTimeout(runTimer);
    shared.runOpen = { root, anchor: focus || (0, shared.talkKey)(t.latest) };
    if (!(0, shared.roomFor)("run", RUN_MIN)) closeFilePane();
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
    const { allEntries, pinIds, replyOpts } = shared.drawn;
    let html = "", prevKey = "", prevRole = "";
    for (const e of [t.root, ...t.items]) {
      if (e.stub) {
        html += quoteLine(e);
        prevKey = e.id; prevRole = "";
        continue;
      }
      // Its quote only when it answers something other than the line above.
      const p = t.parentOf(e);
      const quote = p && p !== prevKey ? quoteLine(e.re, `href="#" data-goto="${(0, shared.esc)(p)}"`) : "";
      const opts = e.role === "collie" && (e.options?.length || e.check) ? replyOpts(e, allEntries.indexOf(e)) : "";
      html += talkHTML(e, { quote, cont: e.role === "collie" && prevRole === "collie", pinned: !!(e.id && pinIds.has(e.id)), opts });
      prevKey = (0, shared.talkKey)(e); prevRole = e.role;
    }
    if (html === runSig && !o.focus && !o.bottom) return;
    const atBottom = runBody.scrollHeight - runBody.scrollTop - runBody.clientHeight <= shared.AT_BOTTOM_PX;
    if (html !== runSig) runBox.innerHTML = runSig = html;
    (0, shared.$)("#run-title").textContent = (t.root.stub ? plainLine(t.root.text) : (0, shared.clientPinSummary)(t.root)) || runWho(t.root);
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
  bindComposer((0, shared.$)("#run-composer"), runInput, async (draft, ready, owner, hasFiles) => {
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
    fileLinkAttrs, filePattern: FILE_RE, imagePattern: IMG_EXT, thumbnailURL: (path, machine) => thumbs.get(thumbKey(path, machine)),
    detectCodeLang, highlightCode,
  });

  // ───────────────────────────── input
  // Keys herdr has names for (0.9.5 has none for Home, End, Delete or the
  // page keys: those go as text, the whole sequence in one send).
  const SEQ = {
    "\r": "enter", "\x7f": "backspace", "\b": "backspace", "\t": "tab", "\x1b": "esc",
    "\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left", "\x1b[Z": "shift+tab",
    "\x1bOA": "up", "\x1bOB": "down", "\x1bOC": "right", "\x1bOD": "left",
  };
  function typeIntoPane(data) {
    if (!shared.current) return;
    if (screenWheel && curMode() === "screen") {
      cancelScreenScrollTimers();
      screenCache.returnToLive();
      updateScreenScrollbar();
    }
    if (SEQ[data]) return sendKeys([SEQ[data]]);
    if (data.length === 1 && data.charCodeAt(0) < 27) return sendKeys(["ctrl+" + String.fromCharCode(data.charCodeAt(0) + 96)]);
    sendText(data);
  }
  // Keystrokes go out one request at a time, in order; text or keys typed
  // while one is on its way ride along in the next (a request a round trip
  // each would trail far behind fast typing on a slow link).
  const MAX_KEYS = 64; // the server's limit (sendKeys)
  let sendChain = Promise.resolve(), sendTail = null;
  function sendToPane(kind, body) {
    if (!shared.current) return;
    const url = (0, shared.paneURL)(shared.current, kind);
    if (sendTail && sendTail.url === url && !sendTail.started) {
      if (kind === "text") { sendTail.body.text += body.text; return sendTail.done; }
      if (sendTail.body.keys.length + body.keys.length <= MAX_KEYS) { sendTail.body.keys.push(...body.keys); return sendTail.done; }
    }
    const op = { url, body, started: false }, id = shared.current;
    op.done = sendChain = sendChain.then(() => {
      op.started = true;
      if (sendTail === op) sendTail = null;
      return postPane(id, kind, op.body);
    }).catch((e) => (0, shared.toast)(e.message));
    sendTail = op;
    return op.done;
  }
  const sendKeys = (keys) => sendToPane("keys", { keys });
  const sendText = (text) => sendToPane("text", { text });

  (0, shared.$)("#keys").addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b || !shared.current) return;
    if (screenWheel && curMode() === "screen") {
      cancelScreenScrollTimers();
      screenCache.returnToLive();
      updateScreenScrollbar();
    }
    if (b.dataset.k) sendKeys([b.dataset.k]); else if (b.dataset.t) sendText(b.dataset.t);
  });
  (0, shared.$)("#keys").addEventListener("mousedown", (e) => e.preventDefault());

  function bindComposerLinkPreview(input) {
    const editor = input.parentElement;
    const preview = (0, shared.$)(".composer-link-preview", editor);
    const maxPreviewLength = 20_000;
    let frame = 0, previous, width, composing = false;
    const draw = () => {
      frame = 0;
      if (composing) return;
      if (input.value !== previous) {
        previous = input.value;
        let hasLink = false;
        const html = previous.length <= maxPreviewLength ? (0, shared.replaceBareURLs)((0, shared.esc)(previous), (url) => {
          hasLink = true;
          return `<span>${(0, shared.esc)(url)}</span>`;
        }) : "";
        preview.hidden = !hasLink;
        preview.innerHTML = hasLink ? html + (previous.endsWith("\n") ? "\u200b" : "") : "";
      }
      editor.classList.remove("is-composing");
      if (preview.hidden) return;
      if (input.clientWidth !== width) {
        width = input.clientWidth;
        preview.style.width = width + "px";
      }
      preview.scrollTop = input.scrollTop;
      preview.scrollLeft = input.scrollLeft;
    };
    const schedule = input._drawLinkPreview = () => {
      if (!composing && !frame) frame = requestAnimationFrame(draw);
    };
    input.addEventListener("scroll", schedule);
    input.addEventListener("compositionstart", () => {
      composing = true;
      editor.classList.add("is-composing");
    });
    const endComposition = () => {
      if (!composing) return;
      composing = false;
      schedule();
    };
    input.addEventListener("compositionend", endComposition);
    input.addEventListener("blur", endComposition);
    new ResizeObserver(() => {
      // ResizeObserver runs before paint, after this frame's animation callbacks.
      cancelAnimationFrame(frame);
      draw();
    }).observe(input);
  }

  // Sizing a box from scratch (height auto, then measure) lays out the whole
  // page around it. Typing that stays within the lines it has, or grows
  // past the cap, needs none of that; only text that overflows or went away.
  function grow(el) {
    el._drawLinkPreview?.();
    const max = (window.visualViewport?.height || innerHeight) * (shared.shortMQ.matches ? 0.25 : 0.4), len = el.value.length, longer = len >= (el._len ?? 0);
    el._len = len;
    if (longer && (el.scrollHeight <= el.clientHeight || el.offsetHeight >= Math.floor(max))) return;
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, max) + "px";
  }
  // The "+" menu of a message box.
  const attachPop = document.createElement("div");
  attachPop.className = "pick-pop ctx-menu attach-menu"; attachPop.hidden = true; attachPop.setAttribute("role", "menu");
  attachPop.innerHTML = [
    ["camera", "拍照", '<svg viewBox="0 0 24 24"><path d="M4 8.5A1.5 1.5 0 0 1 5.5 7h2l1.5-2h6l1.5 2h2A1.5 1.5 0 0 1 20 8.5v9a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 17.5z"/><circle cx="12" cy="12.5" r="3.5"/></svg>'],
    ["photos", "上传照片", '<svg viewBox="0 0 24 24"><rect x="3.5" y="5" width="17" height="14" rx="2.5"/><circle cx="9" cy="10" r="1.6"/><path d="M20.5 15.5l-5-5-8.5 8.5"/></svg>'],
    ["files", "上传文件", '<svg viewBox="0 0 24 24"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>'],
  ].map(([act, label, icon]) => `<button type="button" class="po" role="menuitem" data-attach="${act}"><span class="pi">${icon}</span><span class="pl"><span>${label}</span></span></button>`).join("");
  document.body.append(attachPop);
  // A computer with no camera can't take a photo (a phone's file input asks the system).
  const camItem = (0, shared.$)('[data-attach="camera"]', attachPop);
  const checkCamera = () => {
    if (shared.touchMQ.matches) { camItem.disabled = false; return; }
    camItem.disabled = true;
    navigator.mediaDevices?.enumerateDevices().then((ds) => { camItem.disabled = !ds.some((d) => d.kind === "videoinput"); }, () => {});
  };
  checkCamera();
  navigator.mediaDevices?.addEventListener?.("devicechange", checkCamera);
  shared.touchMQ.addEventListener("change", checkCamera);
  let attachOpen = null; // { btn, pickers }
  function positionAttach() {
    if (!attachOpen) return;
    const { btn } = attachOpen;
    if (!btn.isConnected || !btn.offsetParent) { closeAttach(); return; }
    const r = btn.getBoundingClientRect(), w = attachPop.offsetWidth, h = attachPop.offsetHeight;
    const v = window.visualViewport, topMin = v ? Math.max(0, v.offsetTop) : 0, botMax = topMin + (v ? v.height : innerHeight);
    attachPop.style.left = Math.min(Math.max(8, r.left), innerWidth - w - 8) + "px";
    // above the box, or below the button when there is no room above it
    attachPop.style.top = (r.top - h - 6 >= topMin + 8 ? r.top - h - 6 : Math.min(r.bottom + 6, botMax - h - 8)) + "px";
  }
  function openAttach(btn, pickers) {
    if (attachOpen?.btn === btn) { closeAttach(true); return; }
    closeAttach();
    (0, shared.closePick)();
    closeCtx();
    attachOpen = { btn, pickers };
    attachPop.hidden = false;
    btn.setAttribute("aria-expanded", "true");
    positionAttach();
    (0, shared.$)(".po:not([disabled])", attachPop)?.focus({ preventScroll: true });
  }
  function closeAttach(refocus) {
    if (!attachOpen) return;
    const { btn } = attachOpen;
    attachOpen = null;
    attachPop.hidden = true;
    btn.setAttribute("aria-expanded", "false");
    if (refocus) btn.focus({ preventScroll: true });
  }
  attachPop.addEventListener("click", (e) => {
    const b = e.target.closest("[data-attach]");
    if (!b || !attachOpen) return;
    const pick = attachOpen.pickers[b.dataset.attach];
    closeAttach(true);
    pick(); // still inside the tap: a file picker only opens from one
  });
  attachPop.addEventListener("keydown", (e) => {
    const items = (0, shared.$$)(".po:not([disabled])", attachPop), i = items.indexOf(document.activeElement);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus(); }
    else if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); e.stopPropagation(); closeAttach(true); }
  });
  document.addEventListener("pointerdown", (e) => { if (attachOpen && !attachPop.contains(e.target) && !attachOpen.btn.contains(e.target)) closeAttach(); });
  // Only close when an ancestor containing the button scrolls: blurring the
  // textarea on a phone re-shows .crew / .d-head and auto-scrolls the sibling
  // message list, which must not dismiss the menu right after it opens.
  document.addEventListener("scroll", (e) => { if (attachOpen && e.target instanceof Element && e.target.contains(attachOpen.btn)) closeAttach(); }, true);
  // A photo from a computer's camera: its picture live, 拍照 keeps a frame.
  const camDlg = (0, shared.$)("#cam"), camVideo = (0, shared.$)("#cam video");
  let camDone = null;
  async function takePhoto() {
    if (camDone) return null;
    let stream;
    camDone = () => {};
    try {
      stream = await navigator.mediaDevices.getUserMedia({ video: true, audio: false });
    } catch (err) {
      camDone = null;
      (0, shared.toast)(err.name === "NotAllowedError" ? "浏览器没允许使用摄像头" : "打不开摄像头：" + err.message, "attn");
      return null;
    }
    try {
      camVideo.srcObject = stream;
      const shot = await new Promise((done) => { camDone = done; camDlg.showModal(); });
      return shot && new File([shot], "照片.jpg", { type: "image/jpeg" });
    } finally {
      camDone = null;
      stream.getTracks().forEach((t) => t.stop());
      camVideo.srcObject = null;
    }
  }
  camDlg.addEventListener("close", () => camDone?.(null));
  (0, shared.$)('[data-cam="cancel"]', camDlg).addEventListener("click", () => camDlg.close());
  (0, shared.$)('[data-cam="shoot"]', camDlg).addEventListener("click", () => {
    if (!camVideo.videoWidth) return; // no picture yet
    const c = document.createElement("canvas");
    c.width = camVideo.videoWidth; c.height = camVideo.videoHeight;
    c.getContext("2d").drawImage(camVideo, 0, 0);
    c.toBlob((b) => { const done = camDone; camDone = null; done?.(b); camDlg.close(); }, "image/jpeg", 0.92);
  });

  // Files go to the machine where the agent runs, then their paths ride
  // along in the message (agents read images and files by path).
  const RETRY_SVG = `<svg viewBox="0 0 24 24"><path d="M20 12a8 8 0 1 1-2.34-5.66"/><path d="M20 4v5h-5"/></svg>`;
  const fmtSize = (n) => n < 1024 ? n + " B" : n < 1 << 20 ? Math.round(n / 1024) + " KB" : (n / 1048576).toFixed(1) + " MB";
  // Compress still images before upload, including an editor's exported image.
  // Small images and formats such as GIF and SVG go as they are.
  const SHRINK_TYPES = /^image\/(png|jpeg|bmp|webp)$/, SHRINK_MIN_BYTES = 96 << 10;
  const SHRINK_EDGE = 2048, SHRINK_QUALITY = 0.8;
  async function shrinkImage(file, name) {
    if (!SHRINK_TYPES.test(file.type) || !window.createImageBitmap) return file;
    try {
      if (file.type === "image/webp") {
        // VP8X carries the animation flag. Canvas would keep only the first frame.
        const header = new DataView(await file.slice(12, 21).arrayBuffer());
        if (header.byteLength === 9 && header.getUint32(0) === 0x56503858 && (header.getUint8(8) & 2)) return file;
      }
      const bm = await createImageBitmap(file);
      const scale = Math.min(1, SHRINK_EDGE / Math.max(bm.width, bm.height));
      if (scale === 1 && file.size < SHRINK_MIN_BYTES) { bm.close(); return file; }
      const c = Object.assign(document.createElement("canvas"), { width: Math.max(1, Math.round(bm.width * scale)), height: Math.max(1, Math.round(bm.height * scale)) });
      const g = c.getContext("2d");
      g.imageSmoothingQuality = "high";
      g.drawImage(bm, 0, 0, c.width, c.height);
      bm.close();
      const encode = (type) => new Promise((done) => c.toBlob(done, type, SHRINK_QUALITY));
      let b = await encode("image/webp");
      if (b?.type !== "image/webp") {
        // JPEG has no transparency: what was see-through turns white
        g.globalCompositeOperation = "destination-over";
        g.fillStyle = "#fff";
        g.fillRect(0, 0, c.width, c.height);
        b = await encode("image/jpeg");
      }
      if (!b || (scale === 1 && b.size >= file.size)) return file;
      const ext = b.type === "image/webp" ? ".webp" : ".jpg";
      return new File([b], name.replace(/\.[^./]*$/, "") + ext, { type: b.type });
    } catch (err) {
      console.warn("image not shrunk", file.name, err);
      return file;
    }
  }
  function bindFiles(form, selectDraft, visibleFiles, onDraw, saveFiles = () => {}) {
    const box = (0, shared.$)(".files", form), picker = (0, shared.$)('input[type="file"]', form);
    const draw = () => {
      const files = visibleFiles();
      box.hidden = !files.length;
      box.innerHTML = files.map((f, i) => `<span class="file ${f.err ? "err" : f.path ? "" : "busy"}" title="${(0, shared.esc)(f.err || f.path || "上传中…")}">
        ${f.thumb ? `<button type="button" class="fthumb" data-view="${i}" aria-label="${(0, shared.esc)("预览 " + f.name)}" title="预览"><img src="${f.thumb}" alt=""></button>` : `<svg viewBox="0 0 24 24"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>`}
        <span class="fn">${(0, shared.esc)(f.name)}</span><span class="fs">${f.err ? "失败" : f.path ? fmtSize(f.size) : "上传中"}</span>
        ${f.err ? `<button type="button" data-retry="${i}" title="重新上传">${RETRY_SVG}</button>` : ""}<button type="button" data-rm="${i}" title="移除">×</button></span>`).join("");
      onDraw?.(files);
    };
    const cancelUpload = (f) => {
      const ctl = f.abort;
      f.abort = null;
      ctl?.abort();
    };
    const upload = (f, draft) => {
      f.err = "";
      f.path = "";
      // An edit starts a new upload for the same destination.
      cancelUpload(f);
      const ctl = f.abort = new AbortController(), { file, name, machine } = f;
      f.done = shrinkImage(file, name).then(async (body) => {
        if ((0, shared.hubSuffix)(machine) && !(0, shared.hubOf)(machine)) await shared.hubsLoaded;
        if (ctl.signal.aborted) return null;
        const hub = (0, shared.hubOf)(machine) || f.hub;
        if (!hub && (0, shared.hubSuffix)(machine)) throw new Error("该 hub 尚未连接");
        const up = (0, shared.routeReq)("/api/uploads", undefined, hub);
        const query = new URLSearchParams({ name: body === file ? name : body.name });
        const node = hub ? (0, shared.untag)(machine, hub) : machine;
        if (node) query.set("machine", node);
        return fetch(up.url + "?" + query, {
          method: "POST", body, signal: ctl.signal, credentials: up.hub ? "omit" : "same-origin",
          headers: up.hub ? { Authorization: "Bearer " + up.hub.token } : {},
        });
      }).then(async (res) => {
        if (!res) return;
        const d = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(d.error || res.statusText);
        if (typeof d.path !== "string" || !d.path) throw new Error("电脑没有返回附件路径");
        if (f.abort === ctl) { f.path = d.path; seedImage(d.path, file, machine); }
      }).catch((err) => { if (f.abort !== ctl) return; f.err = err.message; (0, shared.toast)(`${f.name}：${err.message}`, "attn"); }).finally(() => {
        if (draft?.files.includes(f)) { f.stamp = collieShareStorage.newID(); saveFiles(draft); }
        draw();
      });
    };
    // ready: every file in a message uploaded, the failed ones tried once
    // more; a retry clicked meanwhile is waited for too. Removed files stop waiting.
    const ready = async (files, draft) => {
      files.filter((f) => f.err || (!f.path && !f.done)).forEach((f) => upload(f, draft));
      do await Promise.all(files.map((f) => f.done));
      while (files.some((f) => f.abort && !f.path && !f.err));
    };
    const thumbnail = (file) => file.type.startsWith("image/") ? URL.createObjectURL(file) : "";
    const restore = (draft, saved, resume) => {
      const old = new Map(draft.files.map((f) => [f.id, f]));
      draft.files = saved.map((f) => {
        const previous = old.get(f.id);
        if (previous && previous.stamp === f.stamp) { old.delete(f.id); return previous; }
        return {
          ...f, machine: draft.machine, hub: draft.hub, thumb: thumbnail(f.file),
          orig: f.orig ? { ...f.orig, thumb: thumbnail(f.orig.file) } : undefined,
        };
      });
      for (const f of old.values()) release(f);
      if (resume) for (const f of draft.files) if (!f.path && !f.err && !f.done) upload(f, draft);
    };
    const add = (list, draft) => {
      const added = list.map((file) => ({
        id: collieShareStorage.newID(), stamp: collieShareStorage.newID(), file, name: file.name || "粘贴的图片.png", size: file.size, thumb: thumbnail(file),
        machine: draft.machine, hub: draft.hub,
      }));
      draft.files.push(...added);
      for (const f of added) upload(f, draft);
      const saved = saveFiles(draft);
      draw();
      return { added, saved };
    };
    // "+" opens a menu: a photo taken now, pictures from the gallery, any file.
    const bindPicker = (i) => {
      i.addEventListener("change", () => {
        const draft = i._draft || selectDraft();
        i._draft = null;
        add([...i.files], draft);
        i.value = "";
      });
      i.addEventListener("cancel", () => { i._draft = null; });
    };
    const input = (accept, capture) => {
      const i = Object.assign(document.createElement("input"), { type: "file", hidden: true, accept, multiple: !capture });
      if (capture) i.setAttribute("capture", capture);
      bindPicker(i);
      form.append(i);
      return i;
    };
    const pick = (i, draft) => { i._draft = draft; i.click(); };
    const camera = input("image/*", "environment"), photos = input("image/*");
    // Chrome on Android shows a box that takes any file as a chooser of
    // camera, camcorder and gallery. Its file picker API opens the system
    // file manager directly; without it (before Chrome 132), a generic binary
    // type, which is no media type, leaves out the camera apps.
    const android = /Android/.test(navigator.userAgent);
    if (android) picker.accept = "application/octet-stream";
    const pickFiles = (draft) => {
      if (!android || !window.showOpenFilePicker) { pick(picker, draft); return; }
      showOpenFilePicker({ multiple: true }).then((hs) => Promise.all(hs.map((h) => h.getFile()))).then((files) => add(files, draft), (err) => {
        if (err.name !== "AbortError") (0, shared.toast)("打不开文件管理器：" + err.message, "attn");
      });
    };
    bindPicker(picker);
    (0, shared.$)(".attach", form).addEventListener("click", (e) => {
      const draft = selectDraft();
      openAttach(e.currentTarget, {
        // The native file input opens a phone camera, the page handles desktops.
        camera: () => shared.touchMQ.matches ? pick(camera, draft) : takePhoto().then((f) => f && add([f], draft), (err) => (0, shared.toast)("打不开摄像头：" + err.message, "attn")),
        photos: () => pick(photos, draft),
        files: () => pickFiles(draft),
      });
    });
    // A picture opens in the preview, where it can be edited: the edited one
    // takes its place (and is uploaded in its place), its source and edits
    // kept so it opens again where the editing stopped.
    const edit = (f, draft) => window.collieImageEditor.open(f.orig?.thumb || f.thumb, f.edits, (msg) => (0, shared.toast)(msg, "attn")).then((r) => {
        if (!r || !draft.files.includes(f)) return null;
        if (!r.blob && !f.orig) return null; // never edited, nothing done
        f.edits = r.state;
        f.stamp = collieShareStorage.newID();
        f.orig ||= { file: f.file, name: f.name, size: f.size, thumb: f.thumb, path: f.path };
        if (f.thumb !== f.orig.thumb) URL.revokeObjectURL(f.thumb);
        if (r.blob) {
          const name = f.orig.name.replace(/\.[^./]*$/, "") + ".png";
          Object.assign(f, { file: new File([r.blob], name, { type: r.blob.type }), name, size: r.blob.size, thumb: URL.createObjectURL(r.blob) });
          upload(f, draft);
        } else {
          // all of it undone: the picture as it came
          const o = f.orig;
          Object.assign(f, { file: o.file, name: o.name, size: o.size, thumb: o.thumb });
          if (o.path) { cancelUpload(f); Object.assign(f, { path: o.path, err: "", done: Promise.resolve() }); } else upload(f, draft);
        }
        saveFiles(draft);
        draw();
        return { url: f.thumb, alt: f.name };
      });
    const release = (f) => {
      cancelUpload(f);
      if (f.thumb) URL.revokeObjectURL(f.thumb);
      if (f.orig && f.orig.thumb !== f.thumb) URL.revokeObjectURL(f.orig.thumb);
    };
    box.addEventListener("click", (e) => {
      const draft = selectDraft(), files = draft.files;
      const shown = files[e.target.closest("[data-view]")?.dataset.view];
      if (shown) {
        const pics = files.filter((f) => f.thumb);
        const items = pics.map((f) => ({ url: f.thumb, alt: f.name, edit: () => edit(f, draft) }));
        openLightbox(items, pics.indexOf(shown));
        return;
      }
      const again = files[e.target.closest("[data-retry]")?.dataset.retry];
      if (again) { upload(again, draft); saveFiles(draft); draw(); return; }
      const i = e.target.closest("[data-rm]")?.dataset.rm;
      if (i == null) return;
      const [f] = files.splice(+i, 1);
      if (f) release(f);
      saveFiles(draft);
      draw();
    });
    const ta = (0, shared.$)("textarea", form);
    ta.addEventListener("paste", (e) => {
      const files = [...(e.clipboardData?.files || [])];
      if (files.length) { e.preventDefault(); add(files, selectDraft()); }
    });
    form.addEventListener("dragover", (e) => { if (e.dataTransfer?.types?.includes("Files")) { e.preventDefault(); form.classList.add("drop"); } });
    form.addEventListener("dragleave", () => form.classList.remove("drop"));
    form.addEventListener("drop", (e) => {
      form.classList.remove("drop");
      if (!e.dataTransfer?.files?.length) return;
      e.preventDefault(); add([...e.dataTransfer.files], selectDraft());
    });
    return { add, draw, ready, release, restore };
  }
  // Until its files are up, a message being sent shows them from the box's
  // own previews, under made-up paths only this page knows; forgetLocal
  // drops them once the message is out (or back in the box).
  const LOCAL_PATH = "/collie-local/";
  function withLocalFiles(text, files) {
    if (!files.length) return { text, local: [] };
    const local = [];
    const ps = files.map((f) => {
      if (f.path) return f.path;
      const p = `${LOCAL_PATH}${Math.random().toString(16).slice(2, 8).padEnd(6, "0")}-${f.name}`;
      if (f.thumb) {
        thumbs.set(p, f.thumb);
        thumbMeta.set(p, { size: f.size, machine: "", path: p, thumb: false });
        local.push(p);
      }
      return p;
    });
    return { text: attachText(text, ps), local };
  }
  const forgetLocal = (ps) => ps.forEach((p) => { thumbs.delete(p); thumbMeta.delete(p); });
  const attachText = (text, paths) => (text.trim() ? text.trim() + "\n\n" : "") + "附件：\n" + paths.join("\n");
  async function withFiles(fileBox, files, text, owner) {
    if (!files.length) return text;
    await fileBox.ready(files, owner);
    if (files.some((f) => f.err)) throw new Error("有文件没传上去，点 ↻ 重传或移除后再发");
    return attachText(text, files.map((f) => f.path));
  }
  // Images a Collie message points at (a screenshot a worker took) show
  // under it, so you need not open each one.
  const IMG_PATH = /(?:^|[\s(（`"'：:，、,;；>])((?:~|\/)[^\s`"'()（）<>，、,;；]*\.(?:png|jpe?g|gif|webp|svg))(?=$|[\s)）`"'，。、,;；!?！？])/gim;
  function imagesIn(t) {
    const clean = String(t || "").replace(/```[\s\S]*?```/g, " ").replace(/!\[[^\]\n]*\]\([^)\n]+\)/g, " ");
    const ps = [...new Set([...clean.matchAll(IMG_PATH)].map((m) => m[1]))].slice(0, 6);
    return ps.length ? `<span class="thumbs">${ps.map(thumbBtn).join("")}</span>` : "";
  }
  // Markdown as one plain line, for quotes: no marks, list dashes or breaks.
  const plainLine = (t) => (t || "").split("\n").map((l) => l.replace(/^\s*(?:[-*+]|\d+\.|#+|>)\s+/, "").trim()).filter(Boolean).join(" ")
    .replace(/\\([!"#$%&'()*+,\-.\/:;<=>?@\[\\\]^_`{|}~])/g, "$1")
    .replace(/\*\*|__|`/g, "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1");
  function userBody(text) {
    // Keep generated anchors out of file and image matching. Escaped text cannot contain HTML comments.
    const links = [];
    const escaped = (0, shared.replaceBareLinks)((0, shared.esc)(text), (html) => `<!--${links.push(html) - 1}-->`, true);
    const files = escaped.replace(FILE_RE, (_, pre, p) => `${pre}<a ${fileLinkAttrs((0, shared.unesc)(p), p, "打开这个文件")}>${p}</a>`);
    return withImages(files).replace(/<!--(\d+)-->/g, (_, i) => links[i]);
  }
  // A user message's attachments: images as thumbnails, other files by name
  // (not server paths).
  const QUOTE_PREFIX_RE = /^> 引用 ([^：\n]{1,40})：([^\n]+)(?:\n\n|\n|$)/;
  function userText(t) {
    let quote = "";
    const qm = QUOTE_PREFIX_RE.exec(t);
    if (qm) {
      quote = quoteLine({ who: qm[1], text: qm[2] });
      t = t.slice(qm[0].length);
    }
    const file = shared.fileQuotes.renderSent(t);
    t = file.text;
    quote += file.html;
    const i = t.lastIndexOf("附件：\n");
    if (i < 0) return quote + userBody(t);
    const paths = t.slice(i + 4).split("\n").map((p) => p.trim()).filter(Boolean);
    const imgs = paths.filter((p) => IMG_EXT.test(p)), rest = paths.filter((p) => !IMG_EXT.test(p));
    const name = (p) => p.split("/").pop().replace(/^[0-9a-f]{6}-/, "");
    return quote + userBody(t.slice(0, i).trimEnd())
      + (imgs.length ? `<span class="thumbs">${imgs.map(thumbBtn).join("")}</span>` : "")
      + (rest.length ? `<span class="att">${rest.map((p) => `<a ${fileLinkAttrs(p, (0, shared.esc)(p), (0, shared.esc)(p))}>📎 ${(0, shared.esc)(name(p))}</a>`).join("")}</span>` : "");
  }

  const draftStorage = collieShareStorage;
  const openDraftSession = () => draftStorage.epoch().catch((err) => { console.warn("opening local drafts:", err); return null; });
  let draftSession = openDraftSession(), draftsSignedOut = false, signOutVersion = 0;
  // Keep text from preview builds through the first persisted-drafts release.
  async function migrateDraftText() {
    const session = await draftSession;
    if (session == null) return;
    const prefix = "collie.draft.";
    for (const name of Object.keys(localStorage)) {
      if (!name.startsWith(prefix)) continue;
      const oldKey = name.slice(prefix.length), key = draftStorage.draftKey(...JSON.parse(oldKey));
      const saved = shared.store.get("draft." + oldKey);
      const empty = draftStorage.emptyDraft();
      if (saved && !await draftStorage.writeDraft(key, session, empty, { ...empty, ...saved }, false, true)) return;
      shared.store.del("draft." + oldKey);
    }
  }
  const legacyDrafts = migrateDraftText().catch((err) => console.warn("migrating local drafts:", err));
  let draftIndex = new Map(), draftNotice = 0;
  let draftPruneTimer, draftSources = "", nextDraftPrune = Infinity;
  const missingSince = new Map();
  const justSavedDrafts = new Set();
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) { scheduleDraftPrune(); return; }
    missingSince.clear();
    nextDraftPrune = Infinity;
  });
  function scheduleDraftPrune(key) {
    if (key) justSavedDrafts.add(key);
    if (draftPruneTimer || document.hidden || (0, shared.$)("#app").hidden || !localShareStateReady) return;
    draftPruneTimer = setTimeout(async () => {
      draftPruneTimer = null;
      if ((0, shared.$)("#app").hidden) return;
      try {
        await legacyDrafts;
        const protectedKeys = new Set(justSavedDrafts);
        justSavedDrafts.clear();
        const now = Date.now();
        nextDraftPrune = Infinity;
        const removed = await draftStorage.pruneDrafts((key) => {
          const missing = !document.hidden && !protectedKeys.has(key) && !justSavedDrafts.has(key) && draftMissingFromLists(key);
          const due = draftStorage.orphanDeadline(missingSince, key, missing, now);
          if (due > now) nextDraftPrune = Math.min(nextDraftPrune, due);
          return due !== 0 && due <= now;
        });
        for (const key of removed) missingSince.delete(key);
        if (!removed.length) return;
        await syncDraftIndex();
        sharePicker.refresh();
        (0, shared.notifyDraftChange)("", true);
      } catch (err) { console.warn("clearing expired drafts:", err); }
    }, 250);
  }
  function draftMissingFromLists(key) {
    const [form, id, node] = JSON.parse(key);
    if (!id || !["composer", "x-composer"].includes(form) || shareHostDown(node)) return false;
    if (node && !shared.state.machines?.some((m) => m.id === node)) return false;
    if (id === (form === "composer" ? shared.current : extCur)) return false;
    const hub = shared.remote.get((0, shared.hubSuffix)(node).slice(1));
    if (form === "composer") return !(0, shared.find)(id) && ((0, shared.hubSuffix)(node) ? !!hub?.online : shared.localState.ok === true);
    return !ext.some((e) => e.id === id) && ((0, shared.hubSuffix)(node) ? !!hub?.extReady : localExtReady);
  }
  const refreshDraftIndex = async () => {
    const notice = ++draftNotice;
    const entries = await draftStorage.draftIndex();
    if (notice === draftNotice) draftIndex = new Map(entries.map((record) => [record.key, record]));
  };
  function syncDraftIndex() {
    return refreshDraftIndex().catch((err) => console.warn("reading draft index:", err));
  }
  const fileSnapshot = ({ file, name, size, path }) => ({ file, name, size, path });
  const snapshotDraft = (draft) => ({
    text: draft.text, reply: draft.reply, quotes: draft.quotes.map((q) => ({ ...q })), files: draft.files.map((f) => ({
      ...fileSnapshot(f), id: f.id, stamp: f.stamp, err: f.err, edits: f.edits, orig: f.orig && fileSnapshot(f.orig),
    })),
  });

  const draftFilesDiffer = (before, after) => before.length !== after.length ||
    after.some((f, i) => f.id !== before[i]?.id || f.stamp !== before[i]?.stamp);
  const sameDraftReply = (a, b) => a?.entry === b?.entry && a?.who === b?.who && a?.text === b?.text;

  function bindComposer(form, input, send, machine, onEmpty, slashOf, scope = () => "", onSelect) {
    const drafts = new Map();
    const keyOf = (id, node) => draftStorage.draftKey(form.id, id, node);
    let active;
    const draw = (draft) => {
      if (draft !== active) return;
      if (input.value !== draft.text) input.value = draft.text;
      grow(input);
      fileBox?.draw();
      onSelect?.(draft);
      quoteBox.draw(draft);
    };
    const apply = (draft, record, resume) => {
      const filesChanged = draftFilesDiffer(draft.files, record.files);
      const quotes = record.quotes || [], quotesChanged = draftStorage.draftQuotesDiffer(draft.quotes, quotes);
      const changed = draft.text !== record.text || !sameDraftReply(draft.reply, record.reply) || filesChanged || quotesChanged;
      draft.text = record.text;
      draft.reply = record.reply;
      if (quotesChanged) draft.quotes = quotes;
      if (filesChanged) fileBox?.restore(draft, record.files, resume);
      draft.baseline = snapshotDraft(draft);
      if (changed) draw(draft);
      if (quotesChanged) drawFeedback();
    };
    const save = (draft) => {
      if (active === draft && input.value !== draft.text) draft.text = input.value;
      const before = draft.baseline, next = snapshotDraft(draft);
      const filesChanged = draftFilesDiffer(before.files, next.files);
      const quotesChanged = draftStorage.draftQuotesDiffer(before.quotes, next.quotes);
      if (draftsSignedOut || draft.revoked ||
          (!filesChanged && !quotesChanged && before.text === next.text && before.reply === next.reply)) return draft.writing;
      const version = ++draft.version, sessionPromise = draftSession;
      draft.baseline = next;
      draft.writing = draft.writing.then(async () => {
        const session = await sessionPromise;
        if (session == null || draft.revoked) return;
        const record = await draftStorage.writeDraft(draft.key, session, before, next, filesChanged);
        if (!record || draft.revoked) return;
        if (draftStorage.hasDraft(record)) {
          draftIndex.set(draft.key, draftStorage.draftMeta({ ...record, key: draft.key, at: Date.now() }));
        } else draftIndex.delete(draft.key);
        if (draft.version === version && !draft.pending) apply(draft, record, false);
        else if (draft.pending) draft.needsSync = true;
        (0, shared.notifyDraftChange)(draft.key);
        if (filesChanged && next.files.length || !draftStorage.hasDraft(before)) scheduleDraftPrune(draft.key);
      }).catch((err) => console.warn("saving draft:", err));
      return draft.writing;
    };
    const reload = (draft, resume = false) => {
      const version = draft.version;
      const ready = draft.writing.then(async () => {
        await legacyDrafts;
        const record = await draftStorage.getDraft(draft.key);
        if (draft.pending) { draft.needsSync = true; return; }
        if (version !== draft.version || draft.revoked || (!record && resume)) return;
        apply(draft, record || draftStorage.emptyDraft(), resume);
      }).catch((err) => console.warn("restoring draft:", err)).finally(() => {
        if (draft.loading === ready) draft.loading = null;
      });
      return ready;
    };
    const draftFor = form._draftFor = (id, node) => {
      const key = keyOf(id, node);
      if (!drafts.has(key)) {
        const draft = {
          key, machine: node, hub: (0, shared.hubOf)(node), text: active ? "" : input.value, reply: null, files: [], quotes: [],
          restored: "", pending: 0, last: Promise.resolve(), writing: Promise.resolve(), submits: 0, version: 0,
        };
        draft.baseline = snapshotDraft(draft);
        drafts.set(key, draft);
        draft.loading = reload(draft, true);
      }
      return drafts.get(key);
    };
    const selectDraft = form._selectDraft = () => {
      const node = machine?.() || "", next = draftFor(scope(), node);
      if (active === next) { active.hub = (0, shared.hubOf)(node); return active; }
      if (active && active.text !== input.value) save(active);
      active = next;
      if (!active.loading) active.loading = reload(active);
      active.hub = (0, shared.hubOf)(node);
      draw(active);
      return active;
    };
    const fileBox = machine && bindFiles(form, selectDraft, () => active.files, null, save);
    (0, shared.onDraftChange)(({ key, indexOnly }) => {
      if (indexOnly) return;
      if (key == null) {
        for (const draft of drafts.values()) {
          draft.revoked = true;
          apply(draft, draftStorage.emptyDraft(), false);
        }
        drafts.clear();
        active = null;
        return;
      }
      const draft = drafts.get(key);
      if (draft) draft.loading = reload(draft);
    });
    const quoteBox = shared.fileQuotes.bindDraft(form, input, selectDraft, {
      name: () => describeFeedback(feedbackContext(form))?.name || "当前会话",
      changed: drawFeedback, save, toast:shared.toast, open: (q) => openFile(q.path, false, { machine: q.machine, origin: feedbackContext(form) }),
    });
    form._quoteDrafts = () => drafts.values();
    form._refreshQuotes = (draft, focus) => {
      save(draft);
      if (draft !== active) return false;
      quoteBox.draw(active);
      if (focus) quoteBox.focus(focus);
      return true;
    };
    form._saveDraft = () => {
      const value = input.value, draft = selectDraft();
      draft.text = value;
      save(draft);
    };
    form._draftInfo = (id, node) => {
      const key = keyOf(id, node), draft = drafts.get(key);
      const stored = draftIndex.get(key);
      const text = !!draft?.text.trim() || !!stored?.text;
      return { text, any: text || !!draft?.reply || !!draft?.files.length || !!draft?.quotes.length || !!stored };
    };
    form._appendShare = async (text, files, node) => {
      const draft = selectDraft();
      await draft.loading;
      await draft.writing;
      const session = await draftSession;
      if (draft.revoked || draftsSignedOut || draft.machine !== node ||
          (session != null && session !== await draftStorage.epoch())) throw new Error("分享会话已变更");
      const before = draft.text, submits = draft.submits;
      const suffix = text ? (before ? "\n\n" : "") + text : "";
      const setText = (value) => { draft.text = value; draw(draft); };
      if (suffix) setText(before + suffix);
      const { added, saved } = fileBox.add(files, draft);
      const ids = new Set(added.map((f) => f.id));
      const undo = async () => {
        if (draft.revoked || draft.submits !== submits) return false;
        const value = draft === active ? input.value : draft.text;
        const at = suffix ? collieShare.undoPosition(value, before.length, suffix) : -1;
        const removed = draft.files.filter((f) => ids.has(f.id));
        if (at < 0 && !removed.length) return false;
        if (at >= 0) setText(value.slice(0, at) + value.slice(at + suffix.length));
        removed.forEach(fileBox.release);
        draft.files = draft.files.filter((f) => !ids.has(f.id));
        draw(draft);
        await save(draft);
        return true;
      };
      return { saved, undo };
    };
    form._hasDraft = () => [...drafts.values()].some((draft) =>
      (draft !== active && draft.text.trim()) || draft.files.length || draft.pending || draft.reply || draft.quotes.length);
    if (slashOf) input._slashPrefetch = (0, shared.bindSlash)(input, slashOf);
    input.addEventListener("input", () => { form._saveDraft(); grow(input); });
    const hint = () => { input.enterKeyHint = shared.touchMQ.matches ? "enter" : "send"; };
    hint(); shared.touchMQ.addEventListener("change", hint);
    input.addEventListener("keydown", (e) => {
      if (isSendKey(e)) { e.preventDefault(); form.requestSubmit(); }
    });
    // Show the message at once, then wait for earlier sends to this destination
    // and for these files. Only the same draft can take a failed message back.
    const queue = (owner, text, files, restore, quotes = []) => {
      const message = shared.fileQuotes.format(quotes, text);
      const ready = owner.last.then(() => withFiles(fileBox, files, message, owner));
      const shown = withLocalFiles(message, files);
      const deliver = async () => {
        const sent = send(shown.text, ready, owner, files.length > 0);
        save(owner);
        return sent;
      };
      owner.pending++;
      owner.last = Promise.all([ready, deliver()]).then(() => {
        if (files.length) files.forEach(fileBox.release);
      }, (err) => {
        if (restore && !owner.revoked) {
          const value = owner === active ? input.value : owner.text;
          const head = value.startsWith(owner.restored) ? owner.restored : "";
          const tail = value.slice(head.length).replace(/^\n/, "");
          owner.restored = head ? head + "\n" + text : text;
          owner.text = tail.trim() ? owner.restored + "\n" + tail : owner.restored;
          owner.files = files.concat(owner.files);
          owner.quotes = quotes.concat(owner.quotes);
          if (owner === active) {
            input.value = owner.text;
            grow(input);
            fileBox?.draw();
            quoteBox.draw(owner);
          }
          save(owner);
          if (quotes.length) drawFeedback();
        }
        (0, shared.toast)(err.message, "attn");
      }).finally(() => {
        owner.pending--;
        if (!owner.pending && owner.needsSync && !owner.revoked) {
          owner.needsSync = false;
          owner.loading = reload(owner);
        }
        forgetLocal(shown.local);
      });
      return owner.last;
    };
    form._sendText = (text) => queue(selectDraft(), text, [], false);
    let awaitingSubmit = false;
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (awaitingSubmit) return;
      const owner = selectDraft();
      if (owner.loading) {
        const before = snapshotDraft(owner), text = input.value;
        awaitingSubmit = true;
        try { while (owner.loading) await owner.loading; } finally { awaitingSubmit = false; }
        if (active !== owner || draftsSignedOut || owner.revoked) return;
        if (text !== input.value || draftFilesDiffer(before.files, owner.files) ||
            !sameDraftReply(before.reply, owner.reply) || draftStorage.draftQuotesDiffer(before.quotes, owner.quotes)) {
          (0, shared.toast)("草稿已更新，请确认后再发");
          return;
        }
      }
      if (active !== owner || draftsSignedOut || owner.revoked) return;
      const text = input.value, files = owner.files, quotes = owner.quotes;
      if (!text.trim() && !files.length && !quotes.length) { onEmpty?.(); return; }
      owner.submits++;
      input.value = owner.text = owner.restored = "";
      owner.files = [];
      owner.quotes = [];
      save(owner);
      grow(input);
      fileBox?.draw();
      quoteBox.draw(owner);
      if (quotes.length) drawFeedback();
      return queue(owner, text, files, true, quotes);
    });
  }

  bindComposer((0, shared.$)("#composer"), (0, shared.$)("#input"), async (draft, ready, owner) => {
    const id = shared.current;
    if (!id) throw new Error("没有选中会话");
    const re = owner?.reply;
    if (re) { owner.reply = null; (0, shared.drawPaneReply)(owner); }
    const shown = re ? (0, shared.withQuotePrefix)(draft, re) : draft;
    const sendReady = re ? Promise.resolve(ready).then((t) => (0, shared.withQuotePrefix)(t, re)) : ready;
    try {
      await trackSend("p:" + id, shown, sendReady, async (text) => {
        try {
          await (0, shared.api)((0, shared.paneURL)(id, "submit"), { body: { text } });
        } catch (err) {
          throw new Error(err.message.includes("blocked") ? "agent 正在等你确认，先处理上面的确认卡片" : err.message);
        }
      });
    } catch (err) {
      if (re) {
        owner.reply ||= re;
        if ((0, shared.$)("#composer")._selectDraft?.() === owner) (0, shared.drawPaneReply)(owner);
      }
      throw err;
    }
  }, () => paneDraftMachine(shared.current || ""), () => sendKeys(["enter"]), () => {
    const v = (0, shared.find)(shared.current);
    return v?.is_agent ? (0, shared.slashCtx)(v.machine, v.kind, v.cwd, true) : null;
  }, () => shared.current, (d) => (0, shared.drawPaneReply)(d));

  // ───────────────────────────── menus
  document.addEventListener("click", (e) => {
    const opener = e.target.closest("[data-menu]");
    (0, shared.$$)(".menu").forEach((m) => { if (!opener || m.id !== opener.dataset.menu) m.hidden = true; });
    if (opener) { const m = (0, shared.$)("#" + opener.dataset.menu); m.hidden = !m.hidden; }
  });

  const routerPicker = (0, shared.$)("#router-picker");
  const routerPickerForm = (0, shared.$)("#router-picker-form");
  const routerPickerGo = (0, shared.$)("#router-picker-go");
  let routerPickerSubmitting = false;
  let routerPickerOpener;
  routerPicker.addEventListener("close", () => {
    if (shared.pickOpen?.closest("#router-picker")) (0, shared.closePick)();
    if (routerPickerOpener?.isConnected) routerPickerOpener.focus({ preventScroll: true });
  });

  function prepareRouterKind(select, machine) {
    const device = shared.state.machines?.find((m) => m.id === machine);
    for (const option of select.options) {
      const note = device && !(0, shared.machineUp)(device) ? "电脑离线"
        : Array.isArray(device?.agents) && !device.agents.includes((0, shared.shortKind)(option.value)) ? "未安装" : "";
      option.disabled = !!note;
      option.dataset.sub = note;
    }
    const before = select.value;
    if (select.selectedOptions[0]?.disabled) {
      const firstAvailable = [...select.options].find((option) => !option.disabled);
      if (firstAvailable) select.value = firstAvailable.value;
    }
    (0, shared.syncPick)(select);
    return select.value !== before;
  }

  function routerPickerSelection(form) {
    const { router_kind: kind, router_machine: machine, router_alias: alias, router_model: model, router_effort: effort } = form.elements;
    return {
      kind: kind.value, machine: machine.value, alias: alias.value,
      model: alias.value || model.disabled || model.value === "__custom" ? "" : model.value,
      effort: effort.disabled ? "" : effort.value,
    };
  }

  function routerPickerSame(router, selected) {
    return router.alive && (0, shared.shortKind)(selected.kind) === (0, shared.shortKind)(router.kind)
      && selected.machine === (router.machine || "") && selected.alias === (router.alias || "")
      && selected.model === (router.launch_model || "") && selected.effort === (router.launch_effort || "");
  }

  function routerPickerLabel(router, mode, selected) {
    if (!router.alive) return mode === "recovery" ? "重试启动" : "启动";
    if (mode === "recovery" && router.problem) return "换会话重试";
    return !router.pending && mode === "switch" && routerPickerSame(router, selected) ? "交接并换新会话" : "交接并切换";
  }

  async function openRouterPicker(opener) {
    if (routerPicker.open || routerPickerSubmitting) return;
    const mode = opener.dataset.routerPicker;
    routerPickerOpener = mode === "switch" ? (0, shared.$)('[data-menu="collie-menu"]') : opener;
    const router = shared.sup.router || {};
    const currentMachine = router.machine || "";
    const currentKind = (0, shared.aliasKind)((0, shared.shortKind)(router.kind || "claude"));
    const title = mode === "recovery" ? "换 Agent 重试" : mode === "start" ? "选择 Agent 启动" : "切换 Agent";
    (0, shared.$)("#router-picker-title").textContent = title;
    const note = !router.alive ? "Collie 会按所选选项启动，并读取已有的记忆。"
      : mode === "recovery" && router.problem ? "Collie 会同步已有记忆，再按所选选项开启新会话。旧对话仍可翻看。"
      : "当前会话先写入记忆，再按所选选项开启新会话。旧对话仍可翻看。";
    (0, shared.$)("#router-picker-note").textContent = note + (router.alive && router.pending
      ? " 有已保存的设置尚未生效，请点「重启后生效」或选择不同的配置。" : "");
    (0, shared.$)("#router-picker-fields").innerHTML = `
      ${(0, shared.agentKindHTML)("router", currentKind, "Collie 自己用的 agent")}
      ${(0, shared.modelPick)("router", router.launch_model, router.launch_effort, router.alias)}
      ${(0, shared.many)(currentMachine) ? (0, shared.routerMachineField)(currentMachine) : `<input type="hidden" name="router_machine" value="${(0, shared.esc)(currentMachine)}">`}`;
    (0, shared.$$)("#router-picker-fields select").forEach(shared.enhance);
    const kind = routerPickerForm.elements.router_kind;
    let loading = true;
    const selectionChanged = () => {
      if (!kind.isConnected) return;
      const selected = routerPickerSelection(routerPickerForm);
      routerPickerGo.textContent = routerPickerLabel(router, mode, selected);
      routerPickerGo.disabled = loading || routerPickerSubmitting || !!kind.selectedOptions[0]?.disabled
        || (router.pending && routerPickerSame(router, selected));
    };
    routerPickerForm.onchange = selectionChanged;
    selectionChanged();
    const error = (0, shared.$)("#router-picker-error");
    const showError = (message) => { error.textContent = message; error.hidden = !message; };
    showError("");
    routerPicker.showModal();
    await (0, shared.bindAgentSettings)(routerPickerForm, "router", {
      prepareKind: prepareRouterKind,
      selectionChanged,
      loading(active) {
        if (active) showError("");
        loading = active;
        selectionChanged();
      },
      onError: (err) => showError(err.message),
    });
  }

  routerPickerForm.addEventListener("submit", async (e) => {
    if (e.submitter?.value === "cancel") return;
    e.preventDefault();
    if (routerPickerGo.disabled || routerPickerSubmitting) return;
    const body = { ...routerPickerSelection(routerPickerForm), confirm: true };
    routerPickerSubmitting = true;
    routerPickerGo.disabled = true;
    try {
      const result = await (0, shared.api)("/api/super/router/switch-agent", { body });
      routerPicker.close();
      (0, shared.toast)(result.handover ? "已请求交接，完成后切换" : "正在启动 Collie");
    } catch (err) {
      const error = (0, shared.$)("#router-picker-error");
      error.hidden = false;
      error.textContent = err.message;
    } finally {
      routerPickerSubmitting = false;
      routerPickerForm.onchange();
    }
  });

  document.addEventListener("click", (e) => {
    if (e.target.closest("[data-router-devices]")) location.hash = "#/devices";
    if (e.target.closest("[data-router-settings]")) {
      shared.autoTab = "settings";
      shared.store.set("autoTab", shared.autoTab);
      location.hash = "#/auto";
    }
    const opener = e.target.closest("[data-router-picker]");
    if (opener && !opener.disabled) openRouterPicker(opener).catch((err) => (0, shared.toast)(err.message, "attn"));
  });

  document.addEventListener("click", async (e) => {
    const act = e.target.closest("[data-act]")?.dataset.act;
    if (!act) return;
    const v = (0, shared.find)(shared.current);
    try {
      if (act === "interrupt") sendKeys(["ctrl+c"]);
      if (act === "copy" && v) { await copy(v.pane_id); (0, shared.toast)("已复制 " + v.pane_id); }
      if (act === "shell-here" && v) {
        const r = await (0, shared.api)("/api/agents", { body: { kind: "shell", cwd: v.cwd, machine: v.machine || "" } });
        location.hash = "#/p/" + encodeURIComponent(r.pane_id);
      }
      if (act === "close" && v) {
        if (!(await ask({ title: `关闭工作区「${v.workspace_label || v.workspace_id}」？`, text: "里面的进程会被结束。", ok: "关闭", warn: true }))) return;
        await (0, shared.api)(`/api/workspaces/${encodeURIComponent(v.workspace_id)}/close`, { method: "POST", body: {} });
        shared.state = { ...shared.state, agents: shared.state.agents.filter((a) => a.workspace_id !== v.workspace_id), shells: shared.state.shells.filter((a) => a.workspace_id !== v.workspace_id) };
        if (shared.store.get("last") === location.hash) shared.store.set("last", "#/collie");
        (0, shared.goBack)(true);
      }
      if (act === "router-open") {
        const p = (0, shared.routerPane)();
        if (p) location.hash = "#/p/" + encodeURIComponent(p); else (0, shared.toast)("Collie 还在休眠；发一条消息就会唤醒它");
      }
      if (act === "router-restart" || act === "router-restart-with-handover") {
        const handover = act === "router-restart-with-handover";
        const force = !handover && !!e.target.closest("#collie-menu");
        const text = handover ? "当前会话会先整理记忆，重启后应用已保存的启动设置。"
          : force ? "不会让当前会话交接记忆，直接关闭终端重开（仅卡死或异常时用）。会读取磁盘上已有的记忆，排队消息不会丢。"
          : "它会读自己的记忆恢复上下文，排队的消息不会丢。";
        if (!(await ask({ title: force ? "强制重启 Collie？" : "重启 Collie？", text, ok: force ? "强制重启" : "重启" }))) return;
        const path = handover ? "/api/super/router/restart-with-handover" : "/api/super/router/restart";
        const result = await (0, shared.api)(path, { method: "POST", body: {} });
        (0, shared.toast)(result.handover ? "已请求交接，完成后重启" : "Collie 正在重启");
      }
      if (act === "pause") {
        const cur = (await (0, shared.api)("/api/super/settings")).settings;
        await (0, shared.api)("/api/super/settings", { body: { settings: { ...cur, paused: !cur.paused } } });
        (0, shared.invalidateSuperSettings)();
        (0, shared.fetchAuto)("settings").catch((err) => console.debug("refreshing settings:", err.message));
        (0, shared.toast)(cur.paused ? "已恢复投递" : "已暂停投递");
      }
      if (act === "auto") location.hash = "#/auto";
    } catch (err) { (0, shared.toast)(err.message, "attn"); }
  });

  // ───────────────────────────── launcher
  const sheet = (0, shared.$)("#launch");
  const cwdInput = (0, shared.$)("#l-cwd");
  const nameInput = (0, shared.$)("#l-name");
  let nameTouched = false;

  let launchModels, launchInfo, launchKey, launchOpen = 0, launchEdit = 0;
  let pickMachine = "";
  const launchKind = () => (0, shared.$)("input[name=kind]:checked")?.value;

  function suggestName() {
    if (!nameTouched) nameInput.value = "";
    // A terminal needs only a computer and a folder.
    const shell = launchKind() === "shell";
    (0, shared.$$)("#launch .agent-only").forEach((f) => f.hidden = shell);
    if (!(0, shared.$)("#launch-go").disabled) (0, shared.$)("#launch-go").textContent = shell ? "打开" : "启动";
    if (!shell) refreshLaunchModels();
  }
  // Model and effort for a new agent: "" leaves it to that computer's settings.
  function refreshLaunchModels(useAliasEffort = false, refresh = false) {
    const kind = launchKind(), machine = pickMachine, key = kind + "@" + machine;
    const mSel = (0, shared.$)("#l-model"), eSel = (0, shared.$)("#l-effort"), aSel = (0, shared.$)("#l-alias");
    if (launchKey !== key) {
      launchKey = key;
      launchInfo = null;
      (0, shared.setModelRetry)(mSel, null);
      for (const sel of [mSel, eSel, aSel]) {
        sel._html = sel.innerHTML = "";
        sel.value = "";
      }
      aSel.hidden = true;
      (0, shared.followAlias)(mSel, null);
      mSel._html = mSel.innerHTML = '<option value="">默认模型</option>';
      (0, shared.syncPick)(mSel);
      (0, shared.syncPick)(aSel);
      fillLaunchEfforts({}, "");
    }
    const ready = Promise.all([(0, shared.modelsFor)(kind, machine, refresh), (0, shared.aliasesOn)(machine)]).then(([info, aliases]) => {
      if (launchModels !== ready || launchKind() !== kind || pickMachine !== machine) return;
      launchInfo = info;
      (0, shared.setModelRetry)(mSel, info, () => refreshLaunchModels(false, true));
      const list = (0, shared.aliasesOfKind)(aliases, kind), selected = (0, shared.keptAlias)(aliases, list, aSel.value);
      const a = list.find((x) => x.name === selected) || (selected ? { name: selected } : null);
      aSel.innerHTML = (0, shared.aliasOpts)(list, selected);
      aSel.hidden = list.length === 0 && !selected;
      (0, shared.syncPick)(aSel);
      const effort = useAliasEffort ? a?.effort || "" : eSel.value;
      if ((0, shared.followAlias)(mSel, a, info)) {
        fillLaunchEfforts(info, effort, (0, shared.aliasRuns)(a));
        return;
      }
      const model = mSel.value, def = info.default ? (0, shared.modelName)(info.default) : "";
      mSel._html = mSel.innerHTML = `<option value="" data-short="默认模型" data-sub="${(0, shared.esc)(info.default ? "现在是 " + info.default : "agent 自己的设置")}">默认${def ? "（" + (0, shared.esc)(def) + "）" : ""}</option>` +
        (info.models || []).map((m) => `<option value="${(0, shared.esc)(m.id)}" data-sub="${(0, shared.esc)((0, shared.modelName)(m.id) !== m.id ? m.id : "")}">${(0, shared.esc)((0, shared.modelName)(m.id))}</option>`).join("");
      mSel.value = (info.models || []).some((m) => m.id === model) ? model : "";
      fillLaunchEfforts(info, effort);
      (0, shared.syncPick)(mSel);
    });
    launchModels = ready;
    return ready;
  }
  (0, shared.$)("#l-alias").addEventListener("change", () => refreshLaunchModels(true));
  function fillLaunchEfforts(info, want, model = (0, shared.$)("#l-model").value) {
    const eSel = (0, shared.$)("#l-effort");
    const cur = (info.models || []).find((m) => m.id === model);
    const effs = (0, shared.effortsOf)(info, cur);
    const defE = info.default_effort || "";
    eSel.innerHTML = `<option value="" data-short="思考 · ${(0, shared.esc)(shared.EFFORT_LABEL[defE] || defE || "默认")}">默认（${(0, shared.esc)(shared.EFFORT_LABEL[defE] || defE || "agent 自己定")}）</option>` +
      effs.map((e) => `<option value="${(0, shared.esc)(e)}" data-short="思考 · ${(0, shared.esc)(shared.EFFORT_LABEL[e] || e)}">${(0, shared.esc)(shared.EFFORT_LABEL[e] || e)}</option>`).join("");
    eSel.value = effs.includes(want) ? want : "";
    eSel.hidden = effs.length === 0;
    (0, shared.syncPick)(eSel);
  }
  (0, shared.$)("#l-model").addEventListener("change", () => {
    if (launchInfo) fillLaunchEfforts(launchInfo, (0, shared.$)("#l-effort").value);
  });
  const recentKey = (machine = pickMachine) => "recentDirs" + (machine ? ":" + machine : "");
  // Other hubs' computers too: a session can be started there by hand.
  function renderMachinePick() {
    const ms = (0, shared.machineChoices)(undefined, true);
    (0, shared.$)("#l-machine-field").hidden = ms.length < 2;
    if (!ms.some((m) => m.id === pickMachine)) pickMachine = ms[0]?.id || "";
    const sel = (0, shared.$)("#l-machine"), html = (0, shared.machineOptions)(ms, pickMachine);
    if (sel._html !== html) { sel._html = html; sel.innerHTML = html; }
    sel.value = pickMachine;
    (0, shared.syncPick)(sel);
    markKinds();
  }
  // Agents the chosen computer doesn't have can't be picked.
  function markKinds() {
    const have = (shared.state.machines || []).find((m) => m.id === pickMachine)?.agents;
    for (const r of (0, shared.$$)("input[name=kind]")) {
      const k = (0, shared.shortKind)(r.value);
      const card = r.closest(".kind-card"), small = card.querySelector("small");
      small.dataset.cmd ||= small.textContent;
      const missing = Array.isArray(have) && k in shared.AGENT_LABEL && !have.includes(k);
      r.disabled = missing;
      card.classList.toggle("missing", missing);
      card.title = missing ? "这台电脑上没装 " + shared.AGENT_LABEL[k] : "";
      small.textContent = missing ? "没装" : small.dataset.cmd;
    }
    if ((0, shared.$)("input[name=kind]:checked")?.disabled) {
      const first = (0, shared.$$)("input[name=kind]").find((r) => !r.disabled);
      if (first) { first.checked = true; first.dispatchEvent(new Event("change")); }
    }
  }
  function resetDir() {
    const recent = shared.store.get(recentKey(), []);
    cwdInput.value = recent[0] || "~";
    (0, shared.$)("#recent").innerHTML = recent.slice(0, 6).map((d) => `<button type="button" data-d="${(0, shared.esc)(d)}">${(0, shared.esc)(d)}</button>`).join("");
    browse(cwdInput.value);
  }
  (0, shared.$)("#l-machine").addEventListener("change", (e) => {
    pickMachine = e.target.value;
    shared.store.set("machine", pickMachine);
    renderMachinePick();
    (0, shared.$)("#dirs").innerHTML = "";
    resetDir();
    suggestName();
  });
  function openLauncher({ machine, prompt = "" } = {}) {
    launchOpen++;
    nameTouched = false;
    (0, shared.$)("#launch-error").textContent = "";
    (0, shared.$)("#l-prompt").value = prompt;
    // The computer picked here last; never picked: the one work goes to by default.
    pickMachine = machine ?? shared.store.get("machine", null) ?? shared.targetDefault?.machine ?? "";
    renderMachinePick();
    const recent = shared.store.get(recentKey(), []);
    cwdInput.value = recent[0] || "~";
    (0, shared.$)("#recent").innerHTML = recent.slice(0, 6).map((d) => `<button type="button" data-d="${(0, shared.esc)(d)}">${(0, shared.esc)(d)}</button>`).join("");
    const radio = (0, shared.$)(`input[name=kind][value="${shared.store.get("kind", "claude")}"]`);
    if (radio && !radio.disabled) radio.checked = true;
    markKinds();
    if (prompt && (0, shared.$)("input[name=kind]:checked")?.value === "shell") {
      const agent = (0, shared.$$)("input[name=kind]").find((input) => input.value !== "shell" && !input.disabled);
      if (agent) agent.checked = true;
    }
    suggestName();
    browse(cwdInput.value);
    sheet.showModal();
    if (prefs.notify() && "Notification" in window && Notification.permission === "default") Notification.requestPermission();
  }
  (0, shared.$)("#new-btn").addEventListener("click", () => openLauncher());
  (0, shared.$$)("input[name=kind]").forEach((r) => r.addEventListener("change", suggestName));
  nameInput.addEventListener("input", () => { nameTouched = true; });
  (0, shared.$)("#recent").addEventListener("click", (e) => { const d = e.target.closest("button")?.dataset.d; if (d) { cwdInput.value = d; browse(d); } });

  let browseTimer, browseSeq = 0;
  async function browse(p) {
    const seq = ++browseSeq;
    try {
      const r = await (0, shared.api)("/api/dirs?path=" + encodeURIComponent(p) + (pickMachine ? "&machine=" + encodeURIComponent(pickMachine) : ""));
      if (seq === browseSeq && p === cwdInput.value) (0, shared.$)("#dirs").innerHTML = r.dirs.map((d) => `<li data-d="${(0, shared.esc)(d)}">${(0, shared.esc)(d)}</li>`).join("");
    } catch { if (seq === browseSeq) (0, shared.$)("#dirs").innerHTML = ""; }
  }
  cwdInput.addEventListener("input", () => { clearTimeout(browseTimer); browseTimer = setTimeout(() => browse(cwdInput.value), 250); });
  (0, shared.$)("#dirs").addEventListener("click", (e) => {
    const d = e.target.closest("li")?.dataset.d;
    if (!d) return;
    cwdInput.value = (cwdInput.value.replace(/\/+$/, "") || "~") + "/" + d;
    browse(cwdInput.value);
  });
  (0, shared.$)("#dir-up").addEventListener("click", () => {
    const v = cwdInput.value.replace(/\/+$/, "");
    const up = v.includes("/") ? v.slice(0, v.lastIndexOf("/")) || "/" : "~";
    cwdInput.value = up;
    browse(up);
  });
  (0, shared.$)("#launch-form").addEventListener("change", () => launchEdit++);
  (0, shared.$)("#launch-form").addEventListener("submit", async (e) => {
    if (e.submitter?.value !== "go") return;
    e.preventDefault();
    const kind = launchKind(), machine = pickMachine, shell = kind === "shell";
    const body = { kind, cwd: cwdInput.value.trim(), machine, require_cwd: true };
    const opening = launchOpen, edit = launchEdit;
    const go = (0, shared.$)("#launch-go");
    if (go.disabled) return;
    go.disabled = true; go.textContent = shell ? "打开中…" : "启动中…";
    (0, shared.$)("#launch-error").textContent = "";
    try {
      if (!shell) {
        const alias = (0, shared.$)("#l-alias").value;
        const model = (0, shared.$)("#l-model").value, effort = (0, shared.$)("#l-effort").value;
        Object.assign(body, { name: nameInput.value.trim(), prompt: (0, shared.$)("#l-prompt").value, model: "", effort: "", alias: "" });
        if (alias || model || effort) {
          const ready = launchInfo?.error ? refreshLaunchModels(false, true) : launchModels;
          await ready;
          if (!sheet.open || opening !== launchOpen) return;
          if (edit !== launchEdit || ready !== launchModels || machine !== pickMachine || kind !== launchKind() ||
              body.cwd !== cwdInput.value.trim() || body.name !== nameInput.value.trim() || body.prompt !== (0, shared.$)("#l-prompt").value) {
            throw new Error("启动选项已更改，请确认后重新启动");
          }
          if (launchInfo.error) throw new Error("无法核对这台电脑的模型和档位，请重试：" + launchInfo.error.message);
          if (alias !== (0, shared.$)("#l-alias").value || !alias && (model !== (0, shared.$)("#l-model").value || effort !== (0, shared.$)("#l-effort").value)) {
            throw new Error("所选模型或档位在这台电脑上不可用，请重新选择");
          }
          Object.assign(body, { model: (0, shared.$)("#l-model").value, effort: (0, shared.$)("#l-effort").value, alias });
        }
      }
      const hub = (0, shared.hubOf)(machine);
      const checkedHub = hub && !["", "~", "~/"].includes(body.cwd);
      const r = await (0, shared.api)(checkedHub ? "/api/agents/launch" : "/api/agents", {
        body, hub: hub || false, missingRouteMessage: checkedHub ? "目标 Collie 需要更新后才能核对启动目录" : "",
      });
      shared.store.set("kind", body.kind);
      if (body.cwd) {
        const key = recentKey(machine);
        shared.store.set(key, [body.cwd, ...shared.store.get(key, []).filter((d) => d !== body.cwd)].slice(0, 8));
      }
      sheet.close();
      if (r.warning) (0, shared.toast)(r.warning, "attn");
      location.hash = "#/p/" + encodeURIComponent(r.pane_id);
    } catch (err) {
      const error = (0, shared.$)("#launch-error");
      error.textContent = err.message;
      error.scrollIntoView({ block: "nearest" });
    } finally { go.disabled = false; go.textContent = launchKind() === "shell" ? "打开" : "启动"; }
  });

  // ───────────────────────────── viewport (mobile keyboard)
  // The app fills the visible area: its height shrinks above the keyboard, and
  // it follows the visible area when the browser scrolls the page for it.
  function setVH() {
    const v = window.visualViewport;
    const root = document.documentElement.style;
    // Chats and terminals that were showing their latest lines keep showing them as the keyboard takes space.
    const pinned = [...document.querySelectorAll(".viewer, #log, #screen")].filter((el) => el.offsetParent && el.scrollHeight - el.scrollTop - el.clientHeight <= shared.AT_BOTTOM_PX);
    root.setProperty("--vh", (v ? v.height : innerHeight) + "px");
    pinned.forEach((el) => { el.scrollTop = el.scrollHeight; });
    root.setProperty("--vtop", (v ? Math.max(0, v.offsetTop) : 0) + "px");
    // iOS: the keyboard shrinks only the visual viewport (pinch zoom does too).
    const kb = !!v && v.scale < 1.05 && innerHeight - v.height > 120;
    // A settings field the keyboard just covered scrolls back into view.
    if (kb && !document.documentElement.classList.contains("kb-open")) {
      const f = document.activeElement;
      if (f?.closest?.(".auto-body")) requestAnimationFrame(() => f.scrollIntoView({ block: "nearest" }));
    }
    document.documentElement.classList.toggle("kb-open", kb);
    if ((0, shared.$)("#toasts")?.childElementCount) (0, shared.syncToastPos)();
    if (attachOpen) positionAttach();
  }
  window.visualViewport?.addEventListener("resize", setVH);
  window.visualViewport?.addEventListener("scroll", setVH);
  addEventListener("resize", setVH);
  setVH();
  // The same when something below a chat grows (the input box getting
  // taller, the pending tray, attached files) and its scroller shrinks.
  const pinObs = new ResizeObserver((entries) => {
    for (const { target: el, contentRect: r } of entries) {
      const was = el._pinH || 0;
      el._pinH = r.height;
      // Several shrinks can land in one frame, before the pin's scroll event:
      // judge "was at the bottom" against the old height too.
      if (was > 0 && r.height > 0 && r.height < was && (el._atBottom || el.scrollHeight - el.scrollTop - was <= shared.AT_BOTTOM_PX)) el.scrollTop = el.scrollHeight;
    }
  });
  (0, shared.$$)(".viewer, #log, #screen").forEach((el) => {
    el._atBottom = true;
    el.addEventListener("scroll", () => { el._atBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= shared.AT_BOTTOM_PX; }, { passive: true });
    pinObs.observe(el);
  });
  const toastObs = new ResizeObserver(() => {
    if ((0, shared.$)("#toasts")?.childElementCount) (0, shared.syncToastPos)();
  });
  (0, shared.$$)(".composer, .main, .side-foot").forEach((el) => toastObs.observe(el));

  // ───────────────────────────── boot
  function stripLarkJumpParams() {
    if (!location.search) return;
    const q = new URLSearchParams(location.search);
    let dirty = false;
    for (const k of ["lk_mobile_jump_to_browser", "lk_jump_to_browser"]) {
      if (q.has(k)) { q.delete(k); dirty = true; }
    }
    if (!dirty) return;
    const rest = q.toString();
    history.replaceState(history.state, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
  }
  // ───────────────────────────── launch snapshot
  // What this device showed last (sidebar, the Collie conversation), so a
  // launch draws it at once while the hub, a few hundred milliseconds away,
  // fills in what changed. Only a signed-in page writes it; signing out or
  // being turned away drops it, along with the service worker's copy of the
  // app (sw.js) on sign-out. Other hubs' tokens are not kept.
  // Bump SNAP_VERSION when what saveSnap stores changes shape.
  const SNAP_KEY = "snap", SNAP_VERSION = 1, SNAP_ENTRIES = 80;
  function saveSnap() {
    if (!shared.booted || (0, shared.$)("#app").hidden || shared.localState === shared.initialPaneState) return;
    const entries = shared.sup.entries.slice(-SNAP_ENTRIES);
    shared.store.set(SNAP_KEY, { v: SNAP_VERSION,
      sup: { ...shared.sup, read: shared.superRead.read, entries, earlier: shared.sup.earlier || entries.length < shared.sup.entries.length },
      local: shared.localState, remote: [...shared.remote].map(([k, r]) => [k, r.state]), ext, hist, marks, auto: shared.autoData });
  }
  function loadSnap() {
    const v = shared.store.get(SNAP_KEY, null);
    if (v?.v !== SNAP_VERSION) return false;
    shared.sup = (0, shared.normSup)(v.sup);
    shared.superRead.receive(shared.sup.read);
    (0, shared.$)("#nav-wb").hidden = !(0, shared.wbOn)();
    for (const [k, st] of v.remote || []) shared.remote.set(k, { state: st });
    (0, shared.setLocalState)(v.local);
    ext = v.ext || []; hist = v.hist || []; marks = v.marks || {}; shared.autoData = v.auto || {};
    collieExt.learn(shared.autoData.ext);
    collieExt.learn(shared.autoData.inbox);
    return true;
  }
  async function dropSnap(all) {
    shared.store.del(SNAP_KEY);
    shared.olderPrefetch.cancel();
    shared.inboxOlderPrefetch.cancel();
    devSeq++;
    lastDevices = deviceListRequest = browserCodeRequest = null;
    browserCodeError = false;
    pairing = { browser: null, machine: null };
    if ((0, shared.workbenchInbox)() && !(0, shared.$)("#wb-messages").hidden) {
      (0, shared.closeInboxConv)(true, false);
      (0, shared.closeWorkbenchInbox)();
      (0, shared.$)("#wb-messages-overview").replaceChildren();
      (0, shared.$)("#wb-messages-overview")._markup = "";
    }
    workbench.reset();
    shared.inboxDetails.clear();
    shared.inboxLoading = null;
    shared.inboxDetail = shared.inboxPreview = null;
    if (!("caches" in window)) return;
    try {
      for (const k of await caches.keys()) if (all ? k.startsWith("collie-") : k === IMG_CACHE) await caches.delete(k);
    } catch (err) { console.warn("clearing the app cache:", err); }
  }
  document.addEventListener("visibilitychange", () => { if (document.hidden) saveSnap(); });
  addEventListener("pagehide", saveSnap);
  function showApp() {
    (0, shared.$)("#login").hidden = true;
    (0, shared.$)("#app").hidden = false;
    applySendShortcut();
    applyMode();
    shared.booted = false;
    if (shared.activeInboxLink) (0, shared.endInboxLink)();
    shared.view = undefined;
    // A phone opened straight into a session (a notification, a shared link)
    // gets the session list underneath, so the system back gesture lands
    // there instead of leaving the app.
    const deep = location.hash;
    if ((0, shared.narrow)() && typeof history.state?.collieIdx !== "number" && deep.length > 2) {
      history.replaceState({ collieIdx: 0 }, "", "#/");
      shared.navTrail.clear();
      shared.navTrail.set(0, "#/");
      history.pushState({ collieIdx: 1, colliePrev: "#/" }, "", deep);
      shared.navCur = 1;
      shared.navHash = (0, shared.normHash)(deep);
      shared.navTrail.set(1, shared.navHash);
    }
    (0, shared.route)();
    renderSessions();
    shared.booted = true;
  }
  // The installed app (index.html links the manifest; the demo doesn't).
  let swRegistered = false;
  function registerSW() {
    if (swRegistered || !("serviceWorker" in navigator) || !isSecureContext || !(0, shared.$)('link[rel="manifest"]')) return;
    swRegistered = true;
    // This page came from the old copy when a new release takes over.
    const had = !!navigator.serviceWorker.controller;
    navigator.serviceWorker.addEventListener("controllerchange", () => { if (had) (0, shared.offerReload)(); });
    navigator.serviceWorker.register("/sw.js").catch((err) => console.warn("service worker:", err));
  }

  // Offline hosts stop returning their panes. Keep their last known rows in
  // the picker so a missing connection is visible and can explain itself.
  let knownShareTargets = shared.store.get("share-targets", []);
  const shareHostDown = (id) => {
    const m = (shared.state.machines || []).find((x) => x.id === id);
    return m ? m.online === false || (m.local && shared.state.ok === false)
      : (0, shared.hubSuffix)(id) ? !shared.remote.get((0, shared.hubSuffix)(id).slice(1))?.online : !id && shared.state.ok === false;
  };
  function rememberShareTargets(rows) {
    if ((0, shared.$)("#app").hidden) return;
    const external = new Map(ext.map((e) => [e.id, e]));
    const eligible = rows.filter((r) => r.kind && r.src !== "hist" &&
      (r.src === "pane" || external.get(r.id)?.can_send || shareHostDown(r.machine)));
    const fresh = eligible.map(({ id, src, name, kind, machine, cwd, surface, bucket, human, rank, t, pinned, presentation }) =>
      ({ id, src, name, kind, machine, cwd, surface, bucket, human, rank, pinned, t: Number(t) || 0, worker: presentation.owned }));
    const loaded = (r) => {
      const hub = (0, shared.hubSuffix)(r.machine).slice(1), remoteHub = shared.remote.get(hub);
      if (!hub) return r.src === "ext" ? localExtReady : localShareStateReady;
      if (shareHubsReady && !shared.hubs.some((h) => h.key === hub)) return true;
      return r.src === "ext" ? remoteHub?.extReady : remoteHub?.online;
    };
    const present = new Set(fresh.map((r) => r.src + ":" + r.id));
    const retained = knownShareTargets.filter((r) => {
      const hub = (0, shared.hubSuffix)(r.machine).slice(1);
      if (hub && shareHubsReady && !shared.hubs.some((h) => h.key === hub)) return false;
      return !present.has(r.src + ":" + r.id) && (!loaded(r) || shareHostDown(r.machine));
    });
    const combined = [...fresh, ...retained];
    if (JSON.stringify(combined) !== JSON.stringify(knownShareTargets)) {
      knownShareTargets = combined;
      shared.store.set("share-targets", combined);
    }
  }
  const shareForm = (row) => (0, shared.$)(row.src === "pane" ? "#composer" : "#x-composer");
  const shareTargetLive = (row) => row.src === "ext" ? ext.some((e) => e.id === row.id && e.can_send) : !!(0, shared.find)(row.id);
  const shareGroups = () => {
    const main = mainChatTarget();
    const mainGroup = { rows: [{
      src: "collie", name: main.name, href: main.hash, sub: main.sub,
      draft: main.form._draftInfo(main.scope, main.node),
    }] };
    const sendable = new Set(ext.filter((e) => e.can_send).map((e) => e.id));
    const panes = new Set([...shared.state.agents, ...shared.state.shells].map((a) => a.pane_id));
    const targets = knownShareTargets.filter((row) => shareHostDown(row.machine) ||
      (row.src === "ext" ? sendable : panes).has(row.id));
    const groups = sideGroups(targets, "all").map((g) => ({
      ...g, rows: g.rows.map((r) => {
        const computer = (0, shared.machineName)(r.machine), kind = shared.KIND_LABEL[r.kind] || r.kind;
        const home = (shared.state.machines || []).find((m) => m.id === r.machine)?.home;
        const displayDir = home && r.cwd?.startsWith(home + "/") ? "~" + r.cwd.slice(home.length) : (0, shared.tilde)(r.cwd);
        return {
          ...r, computer, kind, displayDir, project: g.label, offline: shareHostDown(r.machine),
          href: "#/" + (r.src === "pane" ? "p/" : "x/") + encodeURIComponent(r.id),
          presentation: sideByRow.get(r.id)?.presentation,
          draft: shareForm(r)._draftInfo(r.id, r.machine),
        };
      }),
    }));
    return [mainGroup, ...groups];
  };
  const openShareTarget = async (row, text, files) => {
    if (row.src === "collie") await (0, shared.loadTargetDefault)();
    else if (shareHostDown(row.machine) || !shareTargetLive(row)) throw new Error("分享会话已变更");
    (0, shared.replaceHash)(row.href);
    (0, shared.route)();
    if (row.src === "pane" && curMode() !== "chat") setMode("chat");
    const { form, node } = row.src === "collie" ? mainChatTarget() : { form: shareForm(row), node: row.machine };
    const merged = await form._appendShare(text, files, node);
    const box = (0, shared.$)(".cbox", form);
    box.classList.add("sh-merged");
    if (files.length) (0, shared.$$)(".files .file", form).slice(-files.length).forEach((f) => f.classList.add("sh-new"));
    setTimeout(() => box.classList.remove("sh-merged"), 1600);
    return merged;
  };
  function shareRowHTML(row, { selected, unavailable, same, nameHTML, sub, end }) {
    const presentation = row.src === "collie"
      ? { name: row.name, navIcon: (0, shared.$)("#nav-collie .nav-ico").outerHTML }
      : row.presentation || { name: row.name, owned: row.worker, glyph: (0, shared.sessionGlyph)((0, shared.shortKind)(row.kind), row.surface) };
    const attrs = ` data-share-target="${(0, shared.esc)(row.href)}" aria-pressed="${selected}"${unavailable ? ' aria-disabled="true"' : ""}${same ? " data-same-name" : ""}`;
    return (0, shared.sessionRowHTML)(presentation, { attrs, active: selected, nameHTML, sub, end });
  }
  const sharePicker = collieShare.createPicker({
    dialog: (0, shared.$)("#share-sheet"), esc:shared.esc, ico:shared.ico, fmtSize, groups: shareGroups, renderRow: shareRowHTML, groupTitle: sessionGroupTitle,
    defaultTarget: "#/collie",
    recent: () => shared.store.get("share-recent", shared.store.get("last", "")),
    openTarget: openShareTarget, toast:shared.toast, leave: () => { (0, shared.replaceHash)((0, shared.narrow)() ? "#/" : "#/collie"); if (!(0, shared.$)("#app").hidden) (0, shared.route)(); },
  });

  (0, shared.onDraftChange)(({ key }) => {
    if (key == null) {
      workbench.clearAnswers();
      draftsSignedOut = true;
      signOutVersion++;
      draftNotice++;
      draftIndex.clear();
      missingSince.clear();
      nextDraftPrune = Infinity;
      knownShareTargets = [];
      (0, shared.$)("#app").hidden = true;
      sharePicker.clear();
      (0, shared.showLogin)();
    } else syncDraftIndex().then(() => sharePicker.refresh());
  });

  async function boot() {
    const signing = signOutVersion;
    registerSW();
    draftStorage.prune().catch((err) => console.warn("clearing expired shares:", err));
    legacyDrafts.then(syncDraftIndex).then(() => sharePicker.refresh()).catch((err) => console.warn("refreshing share drafts:", err));
    stripLarkJumpParams();
    const q = new URLSearchParams(location.search);
    const t = q.get("t"), code = q.get("pair");
    if (t || code) {
      try { if (code) await (0, shared.pair)(code); else await (0, shared.login)(t); }
      catch (err) { if (code) { (0, shared.$)("#login-error").textContent = err.message; } }
      q.delete("t"); q.delete("pair");
      const rest = q.toString();
      history.replaceState(history.state, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
    }
    if (signing !== signOutVersion) return;
    const fromSnap = !draftsSignedOut && !t && !code && !shared.collieEntryLink.test(location.hash) && loadSnap();
    shared.hubsLoaded = (0, shared.loadHubs)();
    if (fromSnap) showApp();
    const launchRead = shared.superRead.read, launchPlacement = shared.readPlacement, launchJump = shared.jumpSeq;
    const initialHash = location.hash;
    const compactStartup = !fromSnap && ["", "#/", "#/collie"].includes(initialHash);
    const startingState = shared.localState;
    let startupContentShown = false;
    const stateRequest = (0, shared.api)("/api/state").then((data) => {
      if (signing !== signOutVersion || shared.localState !== startingState) return;
      localShareStateReady = true;
      (0, shared.setLocalState)(data);
      if (!startupContentShown || (0, shared.$)("#app").hidden) return;
      (0, shared.renderSide)();
      if (shared.view === "pane") renderHead();
      if (shared.view === "collie") (0, shared.renderSuper)();
    }).catch((err) => console.warn("loading startup device state:", err));
    const [ses, su] = await Promise.allSettled([(0, shared.api)("/api/session"), (0, shared.api)("/api/super?workers=summary" + (compactStartup ? "&startup=1" : ""))]);
    if (signing !== signOutVersion) return;
    // Turned away (the login form is up), or no hub and nothing to show yet.
    if (ses.status === "rejected" && (ses.reason?.message === "unauthorized" || !fromSnap)) return;
    shared.taskAuthenticated = ses.status === "fulfilled";
    if (su.status === "fulfilled") { shared.sup = (0, shared.normSup)(su.value); shared.superRead.receive(shared.sup.read); (0, shared.applyWorkbench)(); }
    if (ses.status === "fulfilled" && draftsSignedOut) {
      draftSession = openDraftSession();
      draftsSignedOut = false;
    }
    const earlyChat = !fromSnap && initialHash === "#/collie" && location.hash === initialHash && su.status === "fulfilled";
    if (earlyChat) showApp();
    if (fromSnap) {
      (0, shared.renderSide)();
      if (shared.view === "collie") {
        const freshPosition = (launchRead?.id !== shared.superRead.read?.id || launchRead?.first_unread !== shared.superRead.read?.first_unread)
          && launchPlacement === shared.readPlacement && launchJump === shared.jumpSeq;
        if (shared.readOpenPending || freshPosition) (0, shared.openSuperRead)();
        else (0, shared.renderSuper)();
      }
      if (shared.view === "pane") renderHead();
    }
    startupContentShown = fromSnap || earlyChat;
    (0, shared.prefetchTasks)();
    if (startupContentShown) {
      // A session on another hub opened before that hub's address was known.
      shared.hubsLoaded.then(() => {
        if (signing !== signOutVersion) return;
        if (shared.view === "pane" && (0, shared.hubOf)(shared.current || "")) { shared.current = null; (0, shared.route)(); }
        else if (shared.view === "ext" && (0, shared.hubOf)(extCur || "")) { extCur = null; (0, shared.route)(); }
      });
    } else {
      await Promise.all([stateRequest, shared.hubsLoaded]);
      if (signing !== signOutVersion) return;
      showApp();
    }
    scheduleDraftPrune();
    sharePicker.auth(ses.status === "fulfilled" || (0, shared.$)("#login").hidden);
    (0, shared.connect)();
    loadExternal();
    (0, shared.fetchHeaderStatus)();
    clearInterval(extTimer);
    loadHistory();
    // The hub answers the list from its own copy, so this is cheap.
    let tick = 0;
    extTimer = setInterval(() => {
      loadExternal();
      if (++tick % 3 === 0) loadHistory();
      if (Date.now() >= nextDraftPrune) scheduleDraftPrune();
    }, 3000);
    offerLocalApp();
    (0, shared.syncPush)();
    setTimeout(saveSnap, 5000);
  }

  // On a computer that serves Collie at 127.0.0.1 (a node, or the hub's own
  // machine), offer to switch there: Chrome installs and opens it as an app
  // only on a secure origin, which the LAN address is not.
  async function offerLocalApp() {
    const local = ["127.0.0.1", "localhost", "[::1]"].includes(location.hostname);
    if (local || !matchMedia("(pointer: fine)").matches || shared.store.get("local-app-off", false)) return;
    let r;
    try { r = await (0, shared.api)("/api/local-app"); } catch { return; }
    if (!r.url) return;
    (0, shared.$)("#local-app").hidden = false;
    (0, shared.$)("#local-app-open").title = r.url;
    (0, shared.$)("#local-app-open").onclick = async (e) => {
      e.preventDefault();
      try {
        // A one-time code signs the new address in, like scanning a QR code.
        const p = await (0, shared.api)("/api/pair/new", { body: { kind: "browser" } });
        location.href = `${r.url}/?pair=${encodeURIComponent(p.code)}${location.hash}`;
      } catch (err) { (0, shared.toast)(err.message, "attn"); }
    };
    (0, shared.$)("#local-app-x").onclick = () => { shared.store.set("local-app-off", true); (0, shared.$)("#local-app").hidden = true; };
  }
  boot();
});
collieApp.start();
