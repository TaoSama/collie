collieApp.register(function* (shared) {
  "use strict";
  yield {
    get leaderCardHTML() { return cardHTML; },
    get leaderListHTML() { return listHTML; },
    get leaderDetailHTML() { return detailHTML; },
    get setLeaderDetail() { return setDetail; },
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

  function detailHTML(controls, pinHint) {
    const run = find(detail);
    if (!run) return "";
    return `<section aria-labelledby="leader-detail-title">
      <header class="tp-header leader-detail-head">
        <div class="leader-detail-controls">
          <button type="button" class="icon-btn" data-leader-back aria-label="返回任务列表">${ico("chevron-left")}</button>
          ${controls}
        </div>
        <div class="leader-detail-heading"><h3 id="leader-detail-title" tabindex="-1">${esc(run.title)}</h3>${mark(run)}</div>
        ${pinHint}
      </header>
      <div class="leader-detail-body"><div class="leader-meta">${route(run)} <span>${esc(childProgress(run))}</span></div>${evidence(run)}${childRows(run)}${workflowRows(run)}
        <div class="tp-actions">${session(run)}${viewChat(run)}${stop(run)}</div>
      </div></section>`;
  }

  function setDetail(id = "") {
    const changed = detail !== id;
    detail = id;
    return changed;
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
      shared.openTaskLeader(button.dataset.leaderOpen);
      shared.$("#leader-detail-title")?.focus({ preventScroll: true });
    } else if (button.hasAttribute("data-leader-back")) {
      event.stopPropagation();
      const id = detail;
      if (history.state?.taskPanel?.leader === id) { history.back(); return; }
      setDetail();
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
