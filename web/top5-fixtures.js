(() => {
  "use strict";

  const params = new URLSearchParams(location.search);
  const requested = Number(params.get("top5"));
  const scenario = [1, 2, 3, 4, 5].includes(requested) ? requested : 1;
  const nativePane = "w10:p1";
  const taskPath = "tasks/inbox-links.md";
  const reportPath = "~/code/shop-web/docs/review/";
  const choices = ["桌面回归", "手机回归", "键盘操作"];

  if (!location.hash) history.replaceState(history.state, "", scenario === 3 ? "#/p/w10%3Ap1" : "#/collie");
  if (params.get("mode") !== "existing") window.collieTop5Draft = { scenario, nativePane };

  function seed({ agents, agent, entries, entry, dismissed, pinnedIds, chats, approvals, memory, memFile, taskFollowup, ago, later, readThrough }) {
    if (scenario === 1) {
      entries.push(entry("collie", "收件箱成果入口的交互稿 v3 已更新，你想先看手机还是桌面？", {
        at: ago(0.5), options: ["先看手机", "先看桌面"],
      }));
    }
    if (scenario === 2 || scenario === 4) {
      const isFlow = scenario === 2;
      const askForApproval = (version, at) => entry("collie",
        `成果面板的交互稿 v${version} 已齐。请先看 ${reportPath}inbox-links-v${version}.md，确认后安排实现和评审。`,
        { at, options: [`同意 v${version}`, "先看交互稿"] });
      let decision = isFlow ? askForApproval(3, ago(0.5)) : entry("collie",
        `收件箱任务成果入口已做完。PR 摘要见 ${reportPath}pr-418.md，验收记录见 ${reportPath}inbox-links-acceptance.md。`,
        { at: ago(0.5), check: true });
      entries.push(decision);
      const taskNote = (version, next) => [
        "# 收件箱任务成果入口",
        "目标：让手机从任务卡直接打开 PR、改动、交互稿和验收。",
        `- 下一步：${next}`,
        "",
        `- 交互稿 v${version}：${reportPath}inbox-links-v${version}.md`,
        `- PR 摘要：${reportPath}pr-418.md`,
        `- 改动：${reportPath}inbox-links.diff`,
        `- 验收：${reportPath}inbox-links-acceptance.md`,
      ].join("\n");
      const memo = memFile(taskPath, taskNote(3, isFlow ? "请看交互稿 v3，确认后派 Codex 实现。" : "查看 PR #418 与验收记录。"), 1);
      memory.files.unshift(memo);
      taskFollowup[taskPath] = {
        status: "waiting", detail: isFlow ? "等待你确认交互稿 v3" : "等待你核对 PR 与验收证据",
        owner: "Collie", decision: decision.id, version: 1, next_at: later(12),
      };
      if (isFlow && window.collieTop5Draft) {
        let currentVersion = 3;
        const fixture = window.collieTop5Fixture;
        const followup = taskFollowup[taskPath];
        const replaceDecision = (version) => {
          dismissed.add(decision.id);
          decision = askForApproval(version);
          entries.push(decision);
        };
        fixture.syncWorkflow = ({ version, phase, sha, source }) => {
          if (version !== currentVersion) {
            currentVersion = version;
            replaceDecision(version);
          } else if (source === "panel" && phase === 1) {
            const re = { entry: decision.id, who: "Collie", text: decision.text };
            entries.push(entry("user", `同意 v${version}`, { re }));
          }
          const next = [
            `等待你确认交互稿 v${version}`,
            `v${version} 已确认，等待 Codex 实现`,
            `实现 ${sha}，等待 Antigravity 独立评审`,
            `评审通过，等待 ${sha} 的验收结果`,
          ][phase] || `验收通过 · v${version} · ${sha}`;
          memo.text = taskNote(version, next);
          memo.size = new Blob([memo.text]).size;
          memo.mod = new Date().toISOString();
          Object.assign(followup, { status: phase === 0 ? "waiting" : "review", detail: next,
            decision: phase === 0 ? decision.id : "", next_at: phase === -1 ? "" : later(12), version: followup.version + 1 });
          fixture.refresh?.();
        };
        fixture.workflowReply = (id, text) => {
          if (id !== decision.id || followup.decision !== id) return false;
          if (text === `同意 v${currentVersion}`) return window.collieTop5Review.approveFromChat(currentVersion);
          if (text !== "先看交互稿") return false;
          replaceDecision(currentVersion);
          followup.decision = decision.id;
          return true;
        };
      }
    }
    if (scenario === 3) {
      agents.splice(1, 0, agent({
        pane_id: nativePane, workspace_id: "w10", name: "inbox-links-review", kind: "agy",
        cwd: "/home/alex/code/shop-web", status: "blocked", topic: "收件箱成果入口验收",
        run: ["gemini-4-pro", ""],
      }));
      chats[nativePane] = [
        { kind: "user", text: "按刚确认的交互稿验收收件箱成果入口。" },
        { kind: "assistant", text: "已核对 PR #418 对应 v3。验收开始前，请选要跑的检查。" },
      ];
      approvals[nativePane] = {
        sig: "demo-terminal-review-checks",
        title: "Antigravity 需要你确认",
        question: "这次验收需要跑哪些检查？",
        choices: choices.map((label, i) => ({ label, keys: [String(i + 1)] })),
        screen: ["Antigravity · 收件箱成果入口验收", "", "这次验收需要跑哪些检查？",
          ...choices.map((label, i) => `  ${i + 1}. ${label}`)].join("\n"),
      };
      window.collieTop5Fixture.nativeSettled = (status) => {
        agents.find((a) => a.pane_id === nativePane).status = status === "received" ? "working" : "idle";
        delete approvals[nativePane];
        window.collieTop5Fixture.refresh?.();
      };
    }
    if (scenario === 5) {
      const at = ago(1);
      agents.find((a) => a.pane_id === "w3:p1").status = "idle";
      entries.splice(0, entries.length,
        entry("user", "请用 MacBook 上的 Codex 补收件箱链接的回归，再让原评审 Worker 在 PR #142 的 web-tests 通过后继续验收。", { at: ago(3) }),
        entry("event", "MacBook 当前离线，首次派工没有启动。", {
          at, tone: "error", ref: "inbox-links-test",
          receipt: { state: "failed", reason: "目标电脑离线", machine_name: "MacBook", received: at, finished: at },
        }),
        entry("collie", "我会在 MacBook 上线后复查派工；验收先等 PR #142 的提交 `8f4a2c1` 跑完 `web-tests`。", {
          at: ago(0.5), draftRecovery: true,
        }),
      );
      pinnedIds.length = 0;
      readThrough(entries.at(-1).id);
      taskFollowup[taskPath] = {
        status: "review", detail: "复查 MacBook 上线与 PR #142 的 web-tests",
        owner: "Collie", next_at: later(15), version: 1,
      };
      memory.files.unshift(memFile(taskPath, "# 收件箱链接回归与验收\n目标：补回归、等指定 CI 后继续验收。\n- 下一步：复查目标电脑与 CI。", 1));
    }
  }

  window.collieTop5Fixture = { seed };
})();
