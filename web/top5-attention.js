(() => {
  "use strict";

  function pendingMarkup({ pending, blocked, esc, ico, pinIds = new Set(), time = () => "" }) {
    const jump = ico("chevron-right");
    const action = (p) => p.check ? "请查看" : p.options?.length ? "请选择" : "待确认";
    const chatRows = [...pending].reverse().map((p) => `<div class="pending-item top5-pending-row">
      <a class="item top5-pending-jump" data-top5-decision="chat" data-goto-pending="${esc(p.id)}" href="#/d/${encodeURIComponent(p.id)}" title="${esc(p.summary)}">
        <span class="nav-ico">${ico("message-square-text")}</span>
        <span class="body"><span class="name">${esc(p.summary)}</span><span class="sub">${esc(p.task ? p.task + " · " : "")}${action(p)}</span></span>
        <span class="top5-pending-end"><span class="pending-time">${esc(time(p.at))}</span>${jump}</span>
      </a>
      ${pinIds.has(p.id) ? `<span class="pending-both-pin" title="已钉住">${ico("pin")}</span>` : ""}
      <button type="button" class="pending-x" data-dismiss="${esc(p.id)}" title="忽略" aria-label="忽略这条主聊天待决">${ico("x")}</button>
    </div>`).join("");
    const blockedRows = blocked.map((p) => `<div class="pending-item top5-pending-row">
      <a class="item top5-pending-jump" data-top5-decision="pane" href="#/d/pane/${encodeURIComponent(p.id)}" title="${esc(p.title)}">
        <span class="nav-ico">${ico("terminal")}</span>
        <span class="body"><span class="name">${esc(p.title)}</span><span class="sub">${esc([p.kind, p.machine, "等你确认"].filter(Boolean).join(" · "))}</span></span>
        <span class="top5-pending-end">${jump}</span>
      </a>
    </div>`).join("");
    const group = (label, rows, count) => rows && `<section class="top5-pending-group" aria-label="${label}">
      <div class="top5-pending-heading">${label}<span>${count}</span></div>${rows}</section>`;
    return group("主聊天待决", chatRows, pending.length) + group("卡住的会话", blockedRows, blocked.length);
  }

  const requests = [
    { id: "ask-8f31", question: "这次验收需要跑哪些检查？", options: ["桌面回归", "手机回归", "键盘操作"] },
    { id: "ask-8f32", question: "先跑哪些检查？", options: ["手机回归", "键盘操作"] },
  ];
  const statuses = {
    open: ["attn", "需要你回答"],
    sending: ["info busy", "等待引擎回执"],
    received: ["ok", "引擎已接收"],
    expired: ["bad", "原问题已失效"],
    cancelled: ["plain", "已取消"],
  };
  let active = 0;
  let shown = 0;
  let status = "open";
  let answers = [];
  let receivedAt = "";

  function nativeMarkup({ esc, showRaw = false, approval, raw = showRaw, screen = approval?.screen || "" }) {
    const { id, question, options } = requests[shown];
    const [tone, label] = statuses[status];
    const choices = status === "open" || status === "sending";
    const controls = { disabled: status === "sending" ? " disabled" : "", busy: status === "sending" ? ' aria-busy="true"' : "" };
    const expiry = active !== shown && status === "open" ? `<p class="top5-native-note" role="status">已模拟换题。提交时会检查原问题。</p>` : "";
    const allChoices = options.map((answer, index) => `<label class="choice top5-native-choice">
      <input type="checkbox" value="${index}"${answers.includes(index) ? " checked" : ""}>
      <span class="l">${esc(answer)}</span>
    </label>`).join("");
    const choiceArea = `<fieldset class="choices top5-native-choices"${controls.disabled}>
      <legend class="top5-sr-only">${esc(question)}（可多选）</legend>${allChoices}
      </fieldset><div class="ask-keys top5-native-actions">
        <button type="button" class="btn small ghost" data-top5-native="cancel"${controls.disabled}>取消请求</button>
        <span data-top5-native-count aria-live="polite">已选 ${answers.length} 项</span>
        <button type="button" class="btn small primary" data-top5-native="send"${answers.length && status !== "sending" ? "" : " disabled"}${controls.busy}>${status === "sending" ? "提交中…" : "提交答案"}</button>
      </div>`;
    const summary = answers.map((index) => options[index]).map(esc).join("、");
    const outcome = status === "received"
      ? `<div class="top5-native-result" role="status" tabindex="-1"><b>已收到你的答案</b><span>${summary}</span><span class="top5-native-note">回执 ${esc(id)} · ${esc(receivedAt)}</span></div>`
      : status === "cancelled" ? `<div class="top5-native-result" role="status" tabindex="-1"><b>已取消这次请求</b><span>没有提交答案。</span></div>`
      : `<div class="top5-native-result" role="status" tabindex="-1"><b>这次答案未提交</b><span>引擎已换了一个问题，请重新选择。</span><button type="button" class="btn small" data-top5-native="open">看新问题</button></div>`;
    const terminal = (shown === 0 && screen) || [question, ...options].join("\n");
    const simulate = status === "open" && shown === 0 && active === 0;
    return `<section class="ask top5-native" data-top5-native-card data-request-id="${esc(id)}" data-state="${esc(status)}" aria-label="Antigravity 原生问题">
      <div class="ask-head"><span class="dot ${status === "received" ? "done" : status === "cancelled" ? "idle" : "blocked"}"></span><span class="who">Antigravity</span><span class="pill plain">模拟数据</span><span class="spacer"></span>
        <button type="button" data-raw>${raw ? "收起终端" : "查看终端"}</button></div>
      <div class="ask-q"><div class="q" tabindex="-1">${esc(question)}</div>
        <div class="top5-native-meta"><span class="pill ${tone}">${label}</span><span class="mono">${esc(id)}</span>${choices ? "<span>可多选</span>" : ""}</div>${expiry}</div>
      ${raw ? `<pre class="ask-raw">${esc(terminal)}</pre>` : ""}
      ${choices ? choiceArea : outcome}
      ${simulate ? `<div class="top5-native-demo"><button type="button" class="btn small ghost" data-top5-native="simulate-expiry">模拟另一端换题</button></div>` : ""}
    </section>`;
  }

  function bind({ scenario, requestRender, onSettled }) {
    if (Number(scenario) !== 3) return;
    const currentCard = () => document.querySelector("[data-top5-native-card]");
    const render = (target) => {
      requestRender();
      if (target) currentCard()?.querySelector(target)?.focus({ preventScroll: true });
    };
    document.addEventListener("change", (event) => {
      const card = event.target.closest("[data-top5-native-card]");
      if (!card || !event.target.matches("input[type=checkbox]") || status !== "open") return;
      answers = [...card.querySelectorAll("input:checked")].map((input) => Number(input.value));
      card.querySelector('[data-top5-native="send"]').disabled = answers.length === 0;
      card.querySelector("[data-top5-native-count]").textContent = `已选 ${answers.length} 项`;
    });
    document.addEventListener("click", (event) => {
      const button = event.target.closest("[data-top5-native]");
      const card = button?.closest("[data-top5-native-card]");
      if (!card) return;
      const action = button.dataset.top5Native;
      if (action === "simulate-expiry" && status === "open" && active === 0) {
        active = 1;
        render('[data-top5-native="send"]:not(:disabled)');
      } else if (action === "open" && status === "expired") {
        shown = active;
        answers = [];
        status = "open";
        render(".ask-q .q");
      } else if (action === "cancel" && status === "open") {
        status = active === shown ? "cancelled" : "expired";
        if (status === "cancelled") onSettled?.(status);
        render(".top5-native-result");
      } else if (action === "send" && status === "open" && answers.length) {
        const requestId = card.dataset.requestId;
        status = "sending";
        render();
        setTimeout(() => {
          if (requests[active].id !== requestId) {
            status = "expired";
          } else {
            status = "received";
            receivedAt = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit" }).format(new Date());
            onSettled?.(status);
          }
          render(".top5-native-result");
        }, 600);
      }
    });
  }

  window.collieTop5Attention = { pendingMarkup, nativeMarkup, bind };
})();
