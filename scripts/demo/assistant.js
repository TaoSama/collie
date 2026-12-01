(() => {
  const scenario = new URLSearchParams(location.search).get("assistantScenario");
  const answer = "**模拟回答**\n\n这周读完了 **2 本**，还有 **1 本**在读。摘要没有列出书名。\n\n建议先读完手头这本，再从想读清单里挑下一本。";

  window.collieDemoAssistantSent = (ack, question, moduleID, signal) => {
    if (!ack?.ok || !ack.entry || moduleID !== "books" || signal.aborted) return;

    const sent = document.querySelector("#wb-assistant-sent");
    let thread = sent.querySelector(".demo-assistant-thread");
    if (!thread) {
      thread = document.createElement("div");
      thread.className = "demo-assistant-thread";
      sent.prepend(thread);
    }
    const turn = document.createElement("div");
    turn.className = "demo-assistant-turn";
    turn.dataset.demoAssistantState = "waiting";
    turn.innerHTML = window.collieDemoTalk("user", question);
    const reply = document.createElement("div");
    reply.setAttribute("role", "status");
    const waiting = scenario === "busy" ? "Collie 正在处理其他任务，已排队…" : "已排队，等待 Collie 回答…";
    reply.innerHTML = window.collieDemoTalk("collie", waiting);
    turn.append(reply);
    thread.append(turn);

    function updateReply(text, append = false) {
      const scroller = sent.closest(".wb-assistant-body");
      const follow = reply.getBoundingClientRect().bottom <= scroller.getBoundingClientRect().bottom;
      const html = window.collieDemoTalk("collie", text);
      if (append) reply.insertAdjacentHTML("beforeend", html);
      else reply.innerHTML = html;
      if (follow) reply.lastElementChild.scrollIntoView({ block: "nearest" });
    }
    const delay = scenario === "busy" || scenario === "timeout" ? 5000 : 2500;
    let timer = setTimeout(() => {
      const timedOut = scenario === "timeout";
      turn.dataset.demoAssistantState = timedOut ? "timeout" : "answered";
      updateReply(timedOut ? "等待超时（模拟），这次没有收到回答。" : answer);
      if (scenario === "multiple") timer = setTimeout(() =>
        updateReply("**模拟补充**\n\n如果想换个主题，可以在想读清单里先挑一本篇幅短的。", true), 1500);
    }, delay);
    signal.addEventListener("abort", () => {
      clearTimeout(timer);
      thread.remove();
    }, { once: true });
  };
})();
