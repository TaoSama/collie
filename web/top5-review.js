(() => {
  "use strict";

  const { svg } = window.collieIcons;
  const TASK = "inbox-links";
  const PATH = "~/code/shop-web/docs/review/";
  const PRIOR_SHA = "e8b3e2f";
  const DRAFTS = {
    3: { path: `${PATH}inbox-links-v3.md`, sha: "7be629a", detail: "任务卡增加成果入口，移动端保留原滚动位置。" },
    4: { path: `${PATH}inbox-links-v4.md`, sha: "c49d112", detail: "调整 PR 与交互稿的顺序，移动端先显示交互稿。" },
  };
  const artifacts = [
    { id: "pr", kind: "PR", title: "#418 收件箱任务成果入口", icon: "git-branch", path: `${PATH}pr-418.md`, origin: "GitHub · shop-web#418", version: DRAFTS[3].sha },
    { id: "diff", kind: "改动", title: "任务卡与成果列表", icon: "file-text", path: `${PATH}inbox-links.diff`, origin: "Codex · devbox · 2 个文件", version: DRAFTS[3].sha },
    { id: "design", kind: "交互稿", title: "收件箱成果面板", icon: "presentation", path: DRAFTS[3].path, origin: "Collie 主聊天 · 交互稿", version: "v3" },
    { id: "verification", kind: "验收", title: "桌面与手机回归记录", icon: "list-checks", path: `${PATH}inbox-links-acceptance.md`, origin: "GitHub Actions · browser-e2e", version: DRAFTS[3].sha },
  ];
  const [pr, diff, design, verification] = artifacts;
  const files = new Map([
    [pr.path, ["# PR #418 · 收件箱任务成果入口", "", "模拟数据 · GitHub · shop-web#418", "", `- 分支：\`feat/inbox-links\``, `- Head SHA：\`${DRAFTS[3].sha}\``, "- 关联交互稿：v3", "- 独立评审：Antigravity · macbook · 已通过", "", "## 变更摘要", "", "- 任务卡显示 PR、改动、交互稿和验收的链接。", "- 关闭原件后回到成果列表，保留当前任务。"].join("\n")],
    [diff.path, ["# 模拟数据 · Codex · devbox · 7be629a", "diff --git a/web/tasks.js b/web/tasks.js", "--- a/web/tasks.js", "+++ b/web/tasks.js", "@@ -44,3 +44,4 @@ function renderTask(task) {", "   renderSummary(task);", "+  renderArtifacts(task.artifacts);", " }", "diff --git a/web/app.css b/web/app.css", "--- a/web/app.css", "+++ b/web/app.css", "@@ -559,2 +559,3 @@", " .tp-actions { display: flex; flex-wrap: wrap; }", "+.tp-artifacts { min-width: 0; }"].join("\n")],
    [verification.path, ["# 桌面与手机验收记录", "", "模拟数据 · GitHub Actions · browser-e2e", "", `- 验收提交：\`${DRAFTS[3].sha}\``, "- 稿版：v3", "- 结果：4 项通过，0 项失败", "", "| 样例 | 结果 |", "| --- | --- |", "| 桌面 1440：任务打开 PR 摘要 | 通过 |", "| 手机 390：在成果里打开交互稿 | 通过 |", "| 关闭原件：回到原任务 | 通过 |", "| 重复 CI 回报：仅采用一次 | 通过 |"].join("\n")],
  ]);
  for (const [version, draft] of Object.entries(DRAFTS)) {
    files.set(draft.path, [`# 收件箱成果面板 · v${version}`, "", "模拟数据 · Collie 主聊天 · 交互稿", "", draft.detail, "", "## 点按顺序", "", "1. 在「进行中的任务」打开任务成果。", "2. 展开 PR、改动、交互稿或验收。", "3. 查看原件后回到同一任务。"].join("\n"));
  }

  const flow = { version: 3, approved: 2, implementation: 2, reviewed: 2, accepted: 2, notice: "" };
  const actions = ["同意此稿", "模拟实现完成", "模拟评审通过", "模拟验收通过"];
  const stages = ["交互稿", "实现", "独立评审", "验收"];
  const phaseKeys = ["approved", "implementation", "reviewed", "accepted"];
  const phaseStates = () => phaseKeys.map((key) => flow[key]);
  const nextStage = () => phaseStates().findIndex((version) => version !== flow.version);
  const chip = (kind, label, spread = "") => `<button type="button" class="chip tp-chip" data-top5-review="${kind}" ${spread}>${label}</button>`;

  function syncWorkflow(source) {
    window.collieTop5Fixture?.syncWorkflow?.({ version: flow.version, phase: nextStage(), sha: DRAFTS[flow.version].sha, source });
  }

  function advanceStage(stage, source) {
    if (nextStage() !== stage || !phaseKeys[stage]) return false;
    flow[phaseKeys[stage]] = flow.version;
    flow.notice = stage === 0 ? `v${flow.version} 的批准已记录，可以开始实现。`
      : stage === 3 ? `验收通过，记录属于 ${DRAFTS[flow.version].sha}。` : "";
    syncWorkflow(source);
    return true;
  }

  function approveFromChat(version) {
    if (version !== flow.version || !advanceStage(0, "chat")) return false;
    document.dispatchEvent(new Event("collie:top5-chat-approval"));
    return true;
  }

  function taskExtras({ scenario, task, esc }) {
    if (task.slug !== TASK) return "";
    if (scenario === 2) {
      const current = nextStage();
      const status = current === -1 ? `已验收 ${DRAFTS[flow.version].sha}` : `${stages[current]}待处理`;
      return `<div class="tp-actions top5-review-actions">${chip("workflow", `${svg("list-checks")} 交付进度 · v${flow.version}`, 'aria-haspopup="dialog"')}<span class="tp-followup">${esc(status)}</span></div>`;
    }
    if (scenario === 4) {
      return `<div class="tp-actions top5-review-actions">${chip("artifacts", `${svg("folder")} 成果 4`, 'aria-haspopup="dialog"')}${artifacts.map((item) => chip("artifact", esc(item.kind), `data-top5-artifact="${item.id}"`)).join("")}</div>`;
    }
    return "";
  }

  function buildSheet(scenario) {
    const sheet = document.createElement("dialog");
    sheet.className = "sheet top5-review-sheet";
    sheet.id = scenario === 2 ? "top5-workflow" : "top5-artifacts";
    sheet.setAttribute("aria-labelledby", "top5-review-title");
    sheet.addEventListener("keydown", (event) => {
      if (event.key === "Escape") event.stopPropagation();
    });
    document.body.append(sheet);
    return sheet;
  }

  function sheetHeader(title) {
    return `<header class="sheet-head">
      <h3 id="top5-review-title">${title}</h3>
      <button type="button" class="icon-btn" data-top5-review="close" aria-label="关闭">${svg("x")}</button>
    </header><p class="sheet-note muted">收件箱任务成果入口 <span class="top5-review-separator">·</span> 模拟数据</p>`;
  }

  const oldValue = (index, version) => index === 0 ? `v${version} 的批准` : `v${version} · ${version === 2 ? PRIOR_SHA : DRAFTS[version].sha}`;

  function workflowHTML(esc) {
    const version = flow.version;
    const draft = DRAFTS[version];
    const current = nextStage();
    const implemented = flow.implementation === version;
    const stageDescriptions = [
      draft.detail,
      implemented ? "Codex · devbox · shop-web/inbox-links" : "Codex · devbox · 批准后开始",
      flow.reviewed === version ? "Antigravity · macbook · 已核对改动" : "Antigravity · macbook · 等实现提交",
      flow.accepted === version ? "browser-e2e · 4 项通过" : "browser-e2e · 等同一提交的结果",
    ];
    const rows = phaseStates().map((done, index) => {
      const complete = done === version;
      const tone = complete ? "ok" : index === current ? "attn" : "off";
      const state = complete ? (index === 0 ? "已批准" : index === 1 ? "已提交" : "已通过")
        : index === current ? ["待批准", "待提交", "待评审", "待验收"][index] : "待开始";
      const binding = index === 0 ? `v${version}` : implemented ? `v${version} · ${draft.sha}` : `v${version} · 待定 SHA`;
      return `<li class="top5-review-stage" data-top5-stage="${index}">
        <span class="top5-review-step">${complete ? svg("check") : index + 1}</span>
        <div class="top5-review-body"><div class="top5-review-row-head"><strong>${stages[index]}</strong> <code>${esc(binding)}</code></div>
          <div class="top5-review-meta">${esc(stageDescriptions[index])}</div>
          ${done < version ? `<div class="top5-review-meta top5-review-obsolete">${esc(oldValue(index, done))} 已过期</div>` : ""}
        </div>
        <span class="pill ${tone}">${state}</span>
      </li>`;
    }).join("");
    const issueAction = version === 3 ? `<button type="button" class="btn small ghost" data-top5-review="change">模拟换到 v4</button>` : "";
    const ciAction = implemented ? `<button type="button" class="btn small ghost" data-top5-review="wrong-ci">模拟旧提交 CI</button>` : "";
    return `${sheetHeader("交付进度")}
      <div class="sheet-body top5-review-scroll">
        <div class="top5-review-summary"><strong>当前交互稿 v${version}</strong><span class="top5-review-meta">${implemented ? `验收提交 <code>${draft.sha}</code>` : "提交 SHA 在实现完成后记录"}</span></div>
        <ol class="top5-review-list">${rows}</ol>
        ${flow.notice ? `<p class="top5-review-notice" role="status">${esc(flow.notice)}</p>` : ""}
        <div class="top5-review-simulate">${issueAction}${ciAction}</div>
      </div>
      <footer class="sheet-foot top5-review-footer">
        <button type="button" class="btn" data-top5-review="draft-file">查看 v${version} 交互稿</button>
        ${current === -1 ? `<button type="button" class="btn primary" data-top5-review="close">完成</button>` : `<button type="button" class="btn primary" data-top5-review="advance" data-top5-phase="${current}">${actions[current]}</button>`}
      </footer>`;
  }

  function artifactsHTML(esc) {
    const rows = artifacts.map((item) => `<li>
      <button type="button" class="top5-review-artifact" data-top5-review="artifact" data-top5-artifact="${item.id}">
        <span class="top5-review-glyph">${svg(item.icon)}</span>
        <span class="top5-review-body">
          <span class="top5-review-row-head"><span class="top5-review-artifact-kind">${esc(item.kind)}</span><strong>${esc(item.title)}</strong></span>
          <span class="top5-review-meta">${esc(item.origin)} · <code>${esc(item.version)}</code></span>
        </span>
        ${svg("chevron-right", "top5-review-chevron")}
      </button>
    </li>`).join("");
    return `${sheetHeader("任务成果")}
      <div class="sheet-body top5-review-scroll"><ul class="top5-review-list">${rows}</ul></div>
      <footer class="sheet-foot top5-review-footer"><button type="button" class="btn" data-top5-review="close">返回任务</button></footer>`;
  }

  function bind({ scenario, esc, openFile, toast, requestRender }) {
    if (scenario !== 2 && scenario !== 4) return;
    const sheet = buildSheet(scenario);
    const app = document.querySelector("#app");
    const taskPanel = document.querySelector("#task-panel");
    const trigger = `[data-top5-review="${scenario === 2 ? "workflow" : "artifacts"}"]`;
    let viewingFile = false;

    function show(preferredAction) {
      const open = sheet.open;
      const scroll = open ? sheet.querySelector(".sheet-body").scrollTop : 0;
      const focused = preferredAction || (open ? document.activeElement?.dataset.top5Review : "");
      sheet.innerHTML = scenario === 2 ? workflowHTML(esc) : artifactsHTML(esc);
      if (!open) sheet.showModal();
      sheet.querySelector(".sheet-body").scrollTop = scroll;
      if (focused) sheet.querySelector(`[data-top5-review="${CSS.escape(focused)}"]`)?.focus({ preventScroll: true });
    }

    function restoreTask() {
      if (location.hash !== "#/collie") return;
      if (taskPanel.hidden) document.querySelector("#task-btn").click();
      taskPanel.querySelector(trigger)?.focus({ preventScroll: true });
    }

    sheet.addEventListener("close", () => { if (!viewingFile && !sheet.open) restoreTask(); });
    document.addEventListener("collie:top5-chat-approval", () => {
      requestRender?.();
      if (sheet.open) show("advance");
    });

    const fileObserver = new MutationObserver(() => {
      if (app.classList.contains("has-file")) return;
      fileObserver.disconnect();
      viewingFile = false;
      if (location.hash === "#/collie") { restoreTask(); show(); }
    });

    async function showArtifact(path) {
      if (viewingFile) return;
      viewingFile = true;
      if (sheet.open) sheet.close();
      try {
        const reading = openFile(path, false, { machine: "" });
        if (app.classList.contains("has-file")) fileObserver.observe(app, { attributes: true, attributeFilter: ["class"] });
        await reading;
        if (!app.classList.contains("has-file")) viewingFile = false;
      } catch (error) {
        fileObserver.disconnect();
        viewingFile = false;
        toast(error.message, "attn");
      }
    }

    document.addEventListener("click", (event) => {
      const button = event.target.closest("[data-top5-review]");
      if (!button) return;
      const action = button.dataset.top5Review;
      if (action === "workflow" || action === "artifacts") show();
      else if (action === "close") sheet.close();
      else if (action === "artifact") {
        const item = artifacts.find(({ id }) => id === button.dataset.top5Artifact);
        if (item) void showArtifact(item.path);
      } else if (action === "draft-file") void showArtifact(DRAFTS[flow.version].path);
      else if (action === "advance") {
        const stage = Number(button.dataset.top5Phase);
        if (!advanceStage(stage, "panel")) return;
        requestRender?.();
        show("advance");
      } else if (action === "change" && flow.version === 3) {
        flow.version = 4;
        flow.notice = flow.implementation === 3 ? "当前稿已换成 v4，v3 的批准和提交仍可追溯。"
          : flow.approved === 3 ? "当前稿已换成 v4，v3 的批准仍可追溯。" : "当前稿已换成 v4，请批准最新版。";
        syncWorkflow("panel");
        requestRender?.();
        show("advance");
      } else if (action === "wrong-ci") {
        flow.notice = `收到了旧提交 ${PRIOR_SHA} 的 CI。当前验收对应 ${DRAFTS[flow.version].sha}，旧结果未计入。`;
        show("wrong-ci");
      }
    });
  }

  window.collieTop5Review = { taskExtras, bind, files, approveFromChat };
})();
