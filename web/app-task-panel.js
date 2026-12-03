collieApp.register(function* (shared) {
  "use strict";
  yield {
    get taskAuthenticated() { return taskAuthenticated; }, set taskAuthenticated(value) { taskAuthenticated = value; },
    get taskCompletions() { return taskCompletions; },
    get taskPanel() { return taskPanel; },
    get taskDelivery() { return taskDelivery; },
    get memReveal() { return memReveal; }, set memReveal(value) { memReveal = value; },
    get openTaskFile() { return openTaskFile; },
    get revealMem() { return revealMem; },
    get renderTaskPanel() { return renderTaskPanel; },
    get prefetchTasks() { return prefetchTasks; },
    get findDeliveryTitle() { return findDeliveryTitle; },
    get taskMemoryChanged() { return taskMemoryChanged; },
    get resetTaskPanel() { return resetTaskPanel; },
    get toggleTaskPanel() { return toggleTaskPanel; },
    get syncTaskPanel() { return syncTaskPanel; },
  };

  // ───────────────────────────── task view: Collie's open tasks, one per
  // memory/tasks/*.md, with the workers on each, floating beside the chat.
  // TASK_REFRESH_MS: how stale the task files may get while the panel is open.
  const TASK_REFRESH_MS = 10e3;
  let taskFiles = null, taskAt = 0, taskErr = "", taskLoad = null, taskAuthenticated = false;
  let taskFollowup = {}, taskTimezone = "", taskReminderEdit = null;
  let taskTab = "active", taskScrollRestore = 0;
  const foldedTaskGroups = new Set();
  const taskParseCache = window.collieTasks.parseCache();
  const taskCompletions = window.collieTasks.completionSource(shared.api, TASK_REFRESH_MS, () => {
    renderTaskPanel();
    if (shared.view === "wb" && shared.sup.workbench === true) shared.workbench.refreshAgenda();
  });
  const taskBtn = (0, shared.$)("#task-btn"), taskPanel = (0, shared.$)("#task-panel"), taskReminder = (0, shared.$)("#task-reminder");
  const taskDelivery = collieTaskDelivery.create(taskPanel, { api:shared.api, busy:shared.busy, esc:shared.esc, openPR: (path, pr) => (0, shared.openDeliveryPR)(path, pr),
    openDiff: (path, change) => (0, shared.openDeliveryDiff)(path, change),
    openArtifact: (path, machine) => (0, shared.openFile)(path, false, { machine, inPane: true }), reopenPanel: (snapshot = {}) => syncTaskPanel(snapshot) });
  // Use live decisions and workers before the file's newest entry.
  const TASK_STATE = { wait: ["等你", "blocked"], work: ["在做", "working"], ship: ["待上线", "online"], idle: ["空闲", "idle"] };
  const TASK_ORDER = ["wait", "work", "ship", "idle", ""];
  function taskPanelHTML() {
    const detail = shared.leaderDetailHTML();
    if (detail) return detail;
    const pend = new Set((0, shared.activePending)().map((p) => p.task));
    const tasks = (taskFiles || []).filter(shared.isOpenTask).map((f) => {
      const t = taskParseCache.get(f.name, f.text), ws = (0, shared.taskWorkers)(f.text).filter((w) => !w.ended);
      const followup = taskFollowup[f.name];
      const state = followup?.decision || ws.some((w) => (0, shared.workerStatus)(w) === "blocked" || pend.has(w.name)) ? "wait" : ws.some(shared.workerBusy) ? "work"
        : t.phase === "ask" && !(followup?.waiting && followup.last_decision) ? "wait" : t.phase === "ship" ? "ship" : ws.length ? "idle" : "";
      return { f, t, ws, state, followup, projects: f.projects };
    }).sort((a, b) => TASK_ORDER.indexOf(a.state) - TASK_ORDER.indexOf(b.state));
    const row = ({ f, t, ws, state, followup }, projectNames) => {
      const st = TASK_STATE[state];
      const sum = t.next ? ["下一步", t.next] : t.goal ? ["目标", t.goal] : null;
      const meta = t.title !== t.slug ? `<span class="tp-slug mono">${(0, shared.esc)(t.slug)}</span>` : "";
      return `<div class="tp-item" data-task="${(0, shared.esc)(f.name)}">
        <div class="tp-top"><button type="button" class="tp-name" title="在记忆里打开 ${(0, shared.esc)(f.name)}">${(0, shared.esc)(t.title)}</button>${st ? `<span class="tp-st ${state}"><span class="dot ${st[1]}"></span>${st[0]}</span>` : ""}</div>
        ${projectNames.length ? `<div class="tp-project-name">${projectNames.map(shared.esc).join(" / ")}</div>` : ""}
        ${sum ? `<div class="tp-sum"><span class="tp-k">${sum[0]}</span>${(0, shared.esc)(sum[1])}</div>` : ""}
        ${meta || ws.length ? `<div class="tp-foot">${meta}${ws.map(taskChipHTML).join("")}</div>` : ""}
        ${taskFollowupHTML(followup)}</div>`;
    };
    const tally = TASK_ORDER.filter((k) => TASK_STATE[k] && k !== "idle").map((k) => [k, tasks.filter((x) => x.state === k).length]).filter(([, n]) => n);
    const done = taskCompletions.snapshot(), isDone = taskTab === "done";
    const header = `<div class="tp-header">
      <div class="tp-h">任务${tally.length ? `<span class="tp-tally">${tally.map(([k, n]) => `<span class="${k}">${n} ${TASK_STATE[k][0]}</span>`).join("")}</span>` : ""}</div>
      ${window.collieTasks.tabsHTML(taskTab, taskFiles ? tasks.length : null, done?.tasks?.length)}
    </div>`;
    const activeHTML = () => {
      if (!taskFiles) return `<div class="tp-empty" role="status">${taskErr ? "读取失败：" + (0, shared.esc)(taskErr) : "加载中…"}</div>`;
      const groups = window.collieTasks.groupsHTML(tasks, taskTab, foldedTaskGroups, row, shared.esc);
      return (groups || `<div class="tp-empty">没有进行中的任务<span>Collie 接下的活会列在这里，一件事一条。</span></div>`) +
        `<button type="button" class="tp-more" data-task="">在「记忆」里查看全部，包括已完成的</button>`;
    };
    const doneHTML = () => {
      const link = shared.sup.workbench === true ? `<a class="tp-workbench" href="${window.collieWorkbenchShell.completedTasksPath}">在工作台「今天」查看${(0, shared.ico)("arrow-up-right")}</a>` : "";
      const delivery = collieTaskDelivery.action();
      const groups = window.collieTasks.groupsHTML(done?.tasks || [], taskTab, foldedTaskGroups,
        (item, projects) => window.collieTasks.doneRow(item, projects, shared.esc, delivery), shared.esc);
      const notice = done?.error ? "读取失败：" + (0, shared.esc)(done.error) : done ? "今天还没有完成的任务" : "加载中…";
      return link + (groups || `<div class="tp-empty" role="status">${notice}</div>`);
    };
    return header + `<div id="tp-content" role="tabpanel" aria-labelledby="tp-tab-${taskTab}">${isDone ? shared.leaderListHTML(true) + doneHTML() : shared.leaderListHTML() + activeHTML()}</div>`;
  }
  function taskFollowupHTML(f) {
    const delivery = collieTaskDelivery.action();
    if (!f) return `<div class="tp-followup">待补跟进</div><div class="tp-actions">${delivery}</div>`;
    const owner = f.owner || "Collie";
    const state = { review: `${owner} 核查中`, stalled: `${owner} 核查中 · 疑似卡住`, offline: `${owner} 跟进 · 离线待核`, waiting: f.decision ? "等你处理" : `${owner} 跟进` };
    const question = f.decision || (f.waiting && f.last_decision);
    // The server encodes the time with the Hub's offset. Keep its wall time.
    const when = f.next_at?.slice(0, 16).replace("T", " ");
    const line = [state[f.status] || `${owner} 跟进`, when && `${when} ${f.status === "waiting" && f.decision ? "再提醒" : "再查"}`, f.detail].filter(Boolean);
    return `<div class="tp-followup">${(0, shared.esc)(line.join(" · "))}</div>
      <div class="tp-actions">
        ${question ? `<button type="button" class="chip tp-chip" data-task-decision="${(0, shared.esc)(question)}">${f.decision ? "打开原问题" : "查看原问题"}</button>` : ""}
        <button type="button" class="chip tp-chip" data-task-remind>改提醒时间</button>${delivery}
      </div>`;
  }
  // A worker on a task by the name the file uses, its session title after.
  function taskChipHTML(w) {
    const label = (0, shared.workerLabel)(w);
    return (0, shared.workerLinkHTML)(w, { cls: "chip tp-chip", name: w.name, more: label !== w.name ? label : "" });
  }
  // 自动化 › 记忆, scrolled to a task file and unfolded (or at the top).
  let memReveal = "";
  function taskPanelSnapshot() {
    return { tab: taskTab, folded: [...foldedTaskGroups], scrollTop: taskPanel.scrollTop };
  }
  function openTaskFile(path, fromPanel = false) {
    const panelState = fromPanel ? taskPanelSnapshot() : null;
    toggleTaskPanel(false);
    shared.scrollByRoute.delete("auto:memory");
    if (panelState) {
      // Attach the panel to the chat entry that Back will return to.
      history.replaceState({ ...history.state, taskPanel: panelState }, "");
      location.hash = "#/auto/memory?" + new URLSearchParams({ file: path });
      return;
    }
    memReveal = path;
    shared.autoTab = "memory"; shared.store.set("autoTab", shared.autoTab);
    if (location.hash !== "#/auto") location.hash = "#/auto";
    else { (0, shared.markProgrammaticScroll)(); (0, shared.$)("#auto-body").scrollTop = 0; (0, shared.openAuto)(); }
  }
  // The archive may have appeared after the cached memory snapshot.
  function revealMem(fresh = false) {
    const d = memReveal && (0, shared.$)("#auto-body").querySelector(`details[data-path="${CSS.escape(memReveal)}"]`);
    if (!d && !fresh && window.collieTasks.donePath(memReveal)) return;
    memReveal = "";
    if (!d) return;
    const group = d.parentElement.closest("details");
    if (group) group.open = true;
    d.open = true;
    (0, shared.markProgrammaticScroll)();
    d.scrollIntoView({ block: "start" });
    d.querySelector("summary").focus({ preventScroll: true });
  }
  function renderTaskPanel() {
    if (taskPanel.hidden) return;
    const html = taskPanelHTML();
    if (taskPanel._html !== html) {
      const focused = document.activeElement;
      const tab = focused?.dataset.taskTab, group = focused?.dataset.taskGroup;
      taskPanel.innerHTML = taskPanel._html = html;
      const selector = tab ? `#tp-tab-${tab}` : group ? `[data-task-group="${CSS.escape(group)}"]` : "";
      if (selector) taskPanel.querySelector(selector)?.focus({ preventScroll: true });
    }
    // A restored panel may show a loading state until its tab's data arrives.
    if (taskScrollRestore && (taskTab === "done" ? taskCompletions.snapshot() : taskFiles)) {
      taskPanel.scrollTop = taskScrollRestore;
      taskScrollRestore = 0;
    }
    if (Date.now() - taskAt >= TASK_REFRESH_MS) loadTasks();
    if (taskAuthenticated) taskCompletions.refresh();
  }
  setInterval(renderTaskPanel, TASK_REFRESH_MS);
  function prefetchTasks() {
    if (taskAuthenticated && shared.view === "collie" && Date.now() - taskAt >= TASK_REFRESH_MS) loadTasks();
  }
  async function findDeliveryTitle(path) {
    let file;
    if (window.collieTasks.donePath(path)) {
      const { files } = await (0, shared.api)("/api/super/memory?area=closed-tasks", { signal: AbortSignal.timeout(TASK_REFRESH_MS) });
      file = files.find((f) => f.name === path);
    } else if ((0, shared.isOpenTask)({ name: path })) {
      if (taskLoad || taskErr || Date.now() - taskAt >= TASK_REFRESH_MS) await loadTasks();
      if (taskErr) throw new Error(taskErr);
      file = taskFiles?.find((f) => f.name === path);
    }
    return file && taskParseCache.get(file.name, file.text).title;
  }
  function clearTaskSnapshot() {
    taskParseCache.clear();
    taskLoad = taskFiles = null;
    taskFollowup = {};
    taskAt = 0;
    taskTimezone = taskErr = "";
  }
  function taskMemoryChanged(path) {
    if (window.collieTasks.donePath(path)) {
      taskCompletions.clear();
      renderTaskPanel();
      return;
    }
    if (!(0, shared.isOpenTask)({ name: path })) return;
    taskCompletions.clear();
    clearTaskSnapshot();
    prefetchTasks();
    renderTaskPanel();
  }
  function resetTaskPanel() {
    taskAuthenticated = false;
    (0, shared.clearDeliveryLink)(true);
    taskDelivery.reset();
    taskCompletions.clear();
    clearTaskSnapshot();
    taskPanel.innerHTML = taskPanel._html = "";
    taskReminderEdit = null;
    if (taskReminder.open) taskReminder.close();
    toggleTaskPanel(false);
  }
  function loadTasks(force = false) {
    if (taskLoad && !force) return taskLoad;
    // A reminder write needs a fresh read even if an older refresh is in flight.
    const signal = AbortSignal.timeout(TASK_REFRESH_MS);
    const request = (0, shared.api)("/api/super/memory?area=tasks", { signal }).then((data) => {
      if (taskLoad !== request) return;
      signal.throwIfAborted();
      taskFiles = data.files || [];
      taskParseCache.retain(taskFiles);
      taskFollowup = data.followup || {};
      taskTimezone = data.timezone || "";
      taskErr = "";
    }).catch((err) => {
      if (taskLoad === request) taskErr = err.message;
    }).finally(() => {
      if (taskLoad !== request) return;
      taskLoad = null;
      taskAt = Date.now();
      renderTaskPanel();
    });
    taskLoad = request;
    return request;
  }
  function editTaskReminder(path) {
    const f = taskFollowup[path];
    if (!f) return;
    taskReminderEdit = { path, version: f.version };
    const offset = f.next_at?.match(/(Z|[+-][0-9]{2}:[0-9]{2})$/)?.[0];
    const zone = taskTimezone && taskTimezone !== "Local" ? taskTimezone : offset && `UTC${offset === "Z" ? "" : offset}`;
    (0, shared.$)("#task-reminder-zone").textContent = zone ? `Hub 时间 · ${zone}` : "Hub 时间";
    (0, shared.$)("#task-reminder-at").value = f.next_at?.slice(0, 16) || "";
    (0, shared.$)("#task-reminder-error").hidden = true;
    taskReminder.showModal();
  }
  taskReminder.querySelector("form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const submit = (0, shared.$)("#task-reminder-save"), error = (0, shared.$)("#task-reminder-error"), edit = taskReminderEdit;
    if (!edit || submit.disabled) return;
    const local_at = (0, shared.$)("#task-reminder-at").value;
    submit.disabled = true;
    error.hidden = true;
    (0, shared.busy)(submit);
    try {
      await (0, shared.api)("/api/super/task/remind", { hub: false, body: { ...edit, local_at } });
      await loadTasks(true);
      if (taskReminderEdit === edit) taskReminder.close();
    } catch (err) {
      if (err.status === 409) {
        await loadTasks(true);
        if (taskReminderEdit === edit) taskReminder.close();
        (0, shared.toast)("提醒时间已有更新，请按最新时间再改", "attn");
      } else if (taskReminderEdit === edit && taskReminder.open) {
        error.textContent = err.message;
        error.hidden = false;
      } else (0, shared.toast)(err.message, "attn");
    } finally {
      submit.disabled = false;
      (0, shared.busy)(submit, false);
    }
  });
  taskReminder.querySelector("[data-task-remind-cancel]").addEventListener("click", () => taskReminder.close());
  taskReminder.addEventListener("close", () => {
    if (taskReminder.open || !taskReminderEdit) return;
    const { path } = taskReminderEdit;
    taskReminderEdit = null;
    if (!taskPanel.hidden) taskPanel.querySelector(`[data-task="${CSS.escape(path)}"] [data-task-remind]`)?.focus({ preventScroll: true });
  });
  function syncTaskPanel(snapshot) {
    toggleTaskPanel(!!snapshot, snapshot);
  }
  function toggleTaskPanel(open, snapshot) {
    const opening = open && taskPanel.hidden;
    taskPanel.hidden = !open;
    if (!open && shared.view === "collie" && history.state?.taskPanel) {
      const state = { ...history.state };
      delete state.taskPanel;
      history.replaceState(state, "");
    }
    if (!open) {
      taskScrollRestore = 0;
      shared.resetLeaderDetail();
    }
    if (opening) {
      taskPanel.scrollTop = 0;
      taskScrollRestore = snapshot?.scrollTop ?? 0;
      taskTab = snapshot?.tab ?? "active";
      foldedTaskGroups.clear();
      for (const key of snapshot?.folded ?? []) foldedTaskGroups.add(key);
    }
    taskBtn.setAttribute("aria-expanded", String(open));
    taskBtn.classList.toggle("on", open);
    if (open) {
      if (taskErr) taskAt = 0;
      renderTaskPanel();
    }
  }
  taskBtn.addEventListener("click", () => toggleTaskPanel(taskPanel.hidden));
  function selectTaskTab(tab) {
    taskTab = tab;
    taskScrollRestore = 0;
    taskPanel.scrollTop = 0;
    renderTaskPanel();
    (0, shared.$)("#tp-tab-" + tab)?.focus({ preventScroll: true });
  }
  taskPanel.addEventListener("keydown", (e) => {
    if (!e.target.matches("[data-task-tab]") || !["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
    e.preventDefault();
    selectTaskTab(e.key === "Home" ? "active" : e.key === "End" ? "done" : taskTab === "active" ? "done" : "active");
  });
  taskPanel.addEventListener("click", (e) => {
    const tab = e.target.closest("[data-task-tab]");
    const group = e.target.closest("[data-task-group]");
    if (tab || group) {
      // Rendering replaces the clicked control before the outside-click handler.
      e.stopPropagation();
      if (tab) selectTaskTab(tab.dataset.taskTab);
      else {
        const key = group.dataset.taskGroup;
        if (foldedTaskGroups.has(key)) foldedTaskGroups.delete(key);
        else foldedTaskGroups.add(key);
        renderTaskPanel();
        taskPanel.querySelector(`[data-task-group="${CSS.escape(key)}"]`)?.focus({ preventScroll: true });
      }
      return;
    }
    const decision = e.target.closest("[data-task-decision]");
    if (decision) {
      toggleTaskPanel(false);
      location.hash = "#/d/" + encodeURIComponent(decision.dataset.taskDecision);
      return;
    }
    const item = !e.target.closest("a") && e.target.closest("[data-task]");
    if (!item) return;
    if (e.target.closest("[data-task-delivery]")) {
      (0, shared.clearDeliveryLink)();
      taskDelivery.open(item.dataset.task, item.querySelector(".tp-name").textContent, taskPanelSnapshot());
    } else if (e.target.closest("[data-task-remind]")) editTaskReminder(item.dataset.task);
    else if (!e.target.closest(".tp-actions")) openTaskFile(item.dataset.task, true);
  });
  document.addEventListener("click", (e) => {
    // Outside it, or a worker in it opened.
    if (!taskPanel.hidden && !e.target.closest("#task-delivery") && (!e.target.closest(".task-wrap") || e.target.closest("#task-panel a[href]"))) toggleTaskPanel(false);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !taskPanel.hidden && !taskReminder.open && !(0, shared.$)("#task-delivery").open && !(0, shared.composing)(e)) toggleTaskPanel(false);
  });

});

collieApp.register(function* (shared) {
  "use strict";
  yield {
    get leaderCardHTML() { return cardHTML; },
    get leaderListHTML() { return listHTML; },
    get leaderDetailHTML() { return detailHTML; },
    get resetLeaderDetail() { return resetDetail; },
  };

  const { esc, ico } = shared;
  const expanded = new Set();
  const runs = () => shared.sup.leaders || [];
  const find = (id) => runs().find((run) => run.id === id);
  const entryURL = (id) => "#/collie?entry=" + encodeURIComponent(id);
  const status = {
    creating: ["正在启动", "work", "working"], booting: ["正在启动", "work", "working"],
    ready: ["等待会话就绪", "work", "working"], activating: ["正在核对", "work", "working"],
    running: ["在做", "work", "working"], uncertain: ["待核实", "wait", "blocked"],
    failed: ["启动失败", "wait", "failed"], stopping: ["停止中", "work", "working"],
    stopped: ["已停止", "", "idle"], cleanup: ["正在关闭会话", "work", "working"], waiting_human: ["等你", "wait", "blocked"],
    completed: ["已完成", "", "done"],
  };
  const mark = (run) => {
    const [label, tone, dot] = status[run.state] || status.running;
    return `<span class="tp-st ${tone}"><span class="dot ${dot}"></span>${label}</span>`;
  };
  const route = (run) => [run.primitive, run.machine_name, run.alias].filter(Boolean).map(esc).join(" · ");
  const session = (run) => run.pane ? `<a class="btn small" href="#/p/${encodeURIComponent(run.pane)}">查看会话</a>` : "";
  const stoppable = (run) => !["stopped", "stopping"].includes(run.state);
  const stop = (run) => stoppable(run) ? `<button type="button" class="btn small danger" data-leader-stop="${esc(run.id)}">停止任务</button>` : "";
  const evidence = (run) => [run.note, run.evidence].filter(Boolean).map((text) => `<p class="leader-evidence">${esc(text)}</p>`).join("");
  const childrenOf = (run) => runs().filter((child) => child.parent === run.id);
  const childProgress = (run) => {
    const items = childrenOf(run);
    const { completed, total } = run.child_counts || { completed: items.filter((child) => child.state === "completed").length, total: items.length };
    return total ? `${completed} / ${total} 个子会话已完成` : "";
  };
  function childRows(run) {
    const items = childrenOf(run);
    if (!items.length) return "";
    return `<div class="leader-steps">${items.map((child) => {
      const tag = child.pane ? "a" : "div";
      const link = child.pane ? ` href="#/p/${encodeURIComponent(child.pane)}"` : "";
      return `<${tag} class="leader-step"${link}><span class="leader-step-info">
        <strong>${esc(child.title)}</strong><small>${esc(child.machine_name)}</small></span>${mark(child)}
        ${child.pane ? ico("chevron-right") : ""}</${tag}>`;
    }).join("")}</div>`;
  }
  function workflowRows(run) {
    if (run.primitive !== "/ultracode") return "";
    const progress = run.progress || {};
    const rows = (progress.runs || []).map((step, i) => {
      const counts = Number.isInteger(step.total) ? `${step.completed} / ${step.total} 项已完成`
        : `已完成 ${step.completed} 项 · 已启动 ${step.started} 项`;
      const state = { completed: "completed", failed: "failed", cancelled: "stopped", canceled: "stopped" }[step.state] || "running";
      return `<div class="leader-step"><span class="leader-step-info"><strong>工作流 ${i + 1}</strong>
        <small>${counts}${step.failed ? ` · ${step.failed} 项失败` : ""}</small></span>${mark({ state })}</div>`;
    }).join("");
    const message = { waiting: "等待原生工作流", binding: "正在核对工作流归属", unavailable: "原生进度暂不可读", gone: "原会话已关闭" }[progress.state];
    const observed = progress.state === "unavailable" && progress.observed_at && !progress.observed_at.startsWith("0001") ? ` · 上次确认 ${shared.hhmm(progress.observed_at)}` : "";
    return (message ? `<p class="leader-evidence">${message}${esc(observed)}</p>` : "") +
      (rows ? `<div class="leader-steps">${rows}</div>` : "");
  }
  const viewChat = (run) => `<a class="btn small" href="${entryURL(run.decision || run.card)}">${run.decision ? "去对话确认" : "查看对话"}</a>`;
  let detail = "";

  function cardHTML(entry) {
    if (entry.tone === "leader-off") {
      return `<div class="event leader-off" data-id="${esc(entry.id)}"><div>${esc(entry.text)}<div class="tp-actions"><button type="button" class="btn small" data-leader-guide="${esc(entry.ref)}">前往设置开启</button></div></div></div>`;
    }
    const run = entry.tone === "leader" && find(entry.ref);
    if (!run) return "";
    const count = childProgress(run);
    return `<div class="leader-message event" data-id="${esc(entry.id)}"><details class="leader-progress" data-leader-card="${esc(run.id)}"${expanded.has(run.id) ? " open" : ""}>
      <summary>${ico("chevron-right")}<strong>${esc(run.title)}</strong>${count ? `<small class="leader-count">${esc(count)}</small>` : mark(run)}
        <span class="leader-context">${route(run)}</span></summary>
      <div class="leader-progress-body">${evidence(run)}${childRows(run)}${workflowRows(run)}<div class="tp-actions">
        ${session(run)}${run.decision ? viewChat(run) : ""}<button type="button" class="btn small" data-leader-open="${esc(run.id)}">查看任务</button>
      </div></div></details></div>`;
  }

  function listHTML(history = false) {
    const items = runs().filter((run) => !run.parent && ["stopped", "failed", "completed"].includes(run.state) === history);
    if (!items.length) return "";
    return `<section class="tp-group leader-task-list">
      <div class="tp-group-head">Leader 模式${history ? '历史' : ''} <small>${items.length}</small></div>
      ${items.map((run) => `<div class="tp-item">
        <div class="tp-top"><button type="button" class="tp-name" data-leader-open="${esc(run.id)}">${esc(run.title)}</button>${mark(run)}</div>
        <div class="leader-meta">${route(run)} <span>${esc(childProgress(run))}</span></div>
      </div>`).join("")}</section>`;
  }

  function detailHTML() {
    const run = find(detail);
    if (!run) return "";
    return `<section aria-labelledby="leader-detail-title">
      <header class="tp-header leader-detail-head">
        <button type="button" class="icon-btn" data-leader-back aria-label="返回任务列表">${ico("chevron-left")}</button>
        <h3 id="leader-detail-title" tabindex="-1">${esc(run.title)}</h3>${mark(run)}
      </header>
      <div class="leader-detail-body"><div class="leader-meta">${route(run)} <span>${esc(childProgress(run))}</span></div>${evidence(run)}${childRows(run)}${workflowRows(run)}
        <div class="tp-actions">${session(run)}${viewChat(run)}${stop(run)}</div>
      </div></section>`;
  }

  function resetDetail() {
    detail = "";
  }

  document.addEventListener("toggle", (event) => {
    const id = event.target.dataset?.leaderCard;
    if (!id) return;
    if (event.target.open) expanded.add(id);
    else expanded.delete(id);
  }, true);

  document.addEventListener("click", async (event) => {
    const button = event.target.closest("button");
    if (!button) return;
    if (button.dataset.leaderOpen) {
      event.stopPropagation();
      if (shared.taskPanel.hidden) shared.toggleTaskPanel(true);
      detail = button.dataset.leaderOpen;
      shared.renderTaskPanel();
      shared.$("#leader-detail-title")?.focus({ preventScroll: true });
    } else if (button.hasAttribute("data-leader-back")) {
      event.stopPropagation();
      const id = detail;
      resetDetail();
      shared.renderTaskPanel();
      shared.taskPanel.querySelector(`[data-leader-open="${CSS.escape(id)}"]`)?.focus({ preventScroll: true });
    } else if (button.dataset.leaderStop) {
      const run = find(button.dataset.leaderStop);
      if (!run || !await shared.ask({ title: "停止任务？", text: run.title, ok: "停止任务", warn: true })) return;
      try {
        await shared.api("/api/super/leaders/" + encodeURIComponent(run.id) + "/stop", { body: {} });
      } catch (err) { shared.toast(err.message, "attn"); }
    }
  }, true);
});
