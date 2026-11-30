(() => {
  "use strict";

  const dispatch = {
    id: "dispatch-0142",
    machine: "MacBook",
    agent: "Codex",
    request: "补收件箱链接的回归测试",
    worker: "inbox-links-test",
  };
  const wait = {
    repo: "collie",
    pr: 142,
    sha: "8f4a2c1a22e0bd88025f01bf33c4d896c77be511",
    check: "web-tests",
    worker: "inbox-links-review",
  };
  const oldSha = "57fbce431bccdfac129aae4a57413330762f690d";
  let machineOnline = false;
  let dispatched = false;
  let resumed = false;
  let dispatchFeedback = "";
  let checkFeedback = "";

  function receiveCheck({ repo, pr, sha, check, conclusion }) {
    if (repo !== wait.repo || pr !== wait.pr || sha !== wait.sha || check !== wait.check) {
      checkFeedback = `忽略旧提交 ${sha.slice(0, 7)} 的检查，继续等待当前提交。`;
      return;
    }
    if (conclusion !== "success") return;
    if (resumed) {
      checkFeedback = "已忽略重复通知，仍只接回 1 次。";
      return;
    }
    resumed = true;
    checkFeedback = `已让 ${wait.worker} 继续核对本次验收。`;
  }

  const button = (action, label, primary = false) =>
    `<button type="button" class="btn small${primary ? " primary" : ""}" data-top5-recovery-action="${action}">${label}</button>`;
  const receipt = (ico, tone, icon, text, count = 0) =>
    `<div class="delivery-receipt ${tone}" data-count="${count}">
      ${ico(icon)}<span class="receipt-label">${text}</span>
    </div>`;
  const chip = (ico, icon, text) => `<span class="chip tp-chip">${ico(icon)}${text}</span>`;

  function dispatchCard({ esc, ico }) {
    const state = dispatched ? ["ok", "已重派"] : machineOnline ? ["info", "电脑已上线"] : ["attn", "电脑离线"];
    const detail = dispatched ? `已找到新会话 ${dispatch.worker}。`
      : machineOnline ? "已核对原派工，目标机上没有对应会话，也没有接手的 Worker。"
      : "首次派工未启动，原请求已保留。";
    const status = dispatched ? receipt(ico, "ok", "circle-check", "已重派 1 次", 1)
      : receipt(ico, "wait", "clock", machineOnline ? "可以按原派工重试" : "等电脑上线");
    const action = dispatched ? button("retry", "模拟重复重试")
      : machineOnline ? button("retry", "按原派工重试", true) : button("online", "模拟电脑上线", true);
    return `<article class="card top5-recovery-card" aria-labelledby="top5-dispatch-title" data-top5-dispatch>
      <header class="card-h">
        <h4 id="top5-dispatch-title" class="h-t">${ico("monitor")}派工中断</h4>
        <span class="pill ${state[0]}">${state[1]}</span>
      </header>
      <div class="top5-recovery-body">
        <p class="top5-recovery-task">${esc(dispatch.request)}</p>
        <div class="top5-recovery-chips">
          ${chip(ico, "laptop", esc(dispatch.machine))}${chip(ico, "terminal", esc(dispatch.agent))}
        </div>
        <p class="top5-recovery-id">派工 ID <code>${esc(dispatch.id)}</code></p>
        <p class="tp-followup">${esc(detail)}</p>
        ${status}
        <div class="top5-recovery-actions">${action}</div>
        ${dispatchFeedback ? `<p class="top5-recovery-feedback">${esc(dispatchFeedback)}</p>` : ""}
      </div>
    </article>`;
  }

  function checkCard({ esc, ico }) {
    const status = resumed ? receipt(ico, "ok", "circle-check", "检查通过 · 已接回 1 次", 1)
      : receipt(ico, "wait", "clock", "等当前提交的检查通过");
    return `<article class="card top5-recovery-card" aria-labelledby="top5-check-title" data-top5-check>
      <header class="card-h">
        <h4 id="top5-check-title" class="h-t">${ico("git-branch")}等待 CI</h4>
        <span class="pill ${resumed ? "ok" : "info"}">${resumed ? "已接回" : "等待检查"}</span>
      </header>
      <div class="top5-recovery-body">
        <p class="top5-recovery-task">核对收件箱链接验收</p>
        <div class="top5-recovery-chips">
          ${chip(ico, "folder-git-2", `${esc(wait.repo)} #${wait.pr}`)}
          <span class="chip tp-chip mono" title="${esc(wait.sha)}">${esc(wait.sha.slice(0, 7))}</span>
          ${chip(ico, "list-checks", esc(wait.check))}
        </div>
        <p class="top5-recovery-id">接回给 <code>${esc(wait.worker)}</code></p>
        ${status}
        <div class="top5-recovery-actions">
          ${resumed ? button("current-ci", "模拟重复通知")
            : button("old-ci", "模拟旧提交通过") + button("current-ci", "模拟当前提交通过", true)}
        </div>
        ${checkFeedback ? `<p class="top5-recovery-feedback">${esc(checkFeedback)}</p>` : ""}
      </div>
    </article>`;
  }

  function chatMarkup(renderers) {
    return `<section class="top5-recovery" aria-labelledby="top5-recovery-title">
      <div class="top5-recovery-head">
        <h3 id="top5-recovery-title">任务恢复</h3>
        <span class="pill plain">模拟数据</span>
      </div>
      <div class="top5-recovery-grid">${dispatchCard(renderers)}${checkCard(renderers)}</div>
      <span class="top5-recovery-live" aria-live="polite" role="status"></span>
    </section>`;
  }

  let bound = false;
  function bind({ esc, ico }) {
    if (bound) return;
    bound = true;
    document.addEventListener("click", (event) => {
      const control = event.target.closest("[data-top5-recovery-action]");
      const panel = control?.closest(".top5-recovery");
      if (!panel) return;
      const action = control.dataset.top5RecoveryAction;
      const renderers = { esc, ico };
      if (action === "online") {
        machineOnline = true;
      } else if (action === "retry") {
        if (!machineOnline) return;
        if (dispatched) dispatchFeedback = "已忽略重复重试，同一派工仍只执行 1 次。";
        else dispatched = true;
      } else if (action === "old-ci" || action === "current-ci") {
        receiveCheck({ ...wait, sha: action === "old-ci" ? oldSha : wait.sha, conclusion: "success" });
      } else {
        return;
      }
      const isCheck = action.endsWith("-ci");
      const selector = isCheck ? "[data-top5-check]" : "[data-top5-dispatch]";
      panel.querySelector(selector).outerHTML = isCheck ? checkCard(renderers) : dispatchCard(renderers);
      const nextAction = action === "online" ? "retry" : action;
      panel.querySelector(`[data-top5-recovery-action="${nextAction}"]`)?.focus({ preventScroll: true });
      const announcement = isCheck ? checkFeedback : dispatchFeedback || (dispatched ? "已重派 1 次。" : "电脑已上线，可以按原派工重试。");
      panel.querySelector(".top5-recovery-live").textContent = announcement;
    });
  }

  window.collieTop5Recovery = { chatMarkup, bind };
})();
