(() => {
  const states = {
    sending: ["run", "loader-circle", "发送中…"],
    delivered: ["ok", "check", "已送达"],
    interrupted: ["bad", "circle-alert", "处理受阻"],
    in_session: ["ok", "check", "已送进会话"],
    unknown: ["warn", "circle-alert", "不确定送进去没有"],
    failed: ["bad", "circle-x", "没送出"],
    queued: ["wait", "clock", "排队"],
    offline: ["wait", "clock", "等电脑上线后发送"],
  };
  const { svg } = collieIcons;

  function button(esc, action, label, id = "", attrs = "") {
    return `<button type="button" data-receipt-action="${action}" data-receipt-id="${esc(id)}" ${attrs}>${label}</button>`;
  }

  function line(e, esc, time, href, silentAck) {
    const r = e.receipt;
    if (!r || !states[r.state]) return "";
    const id = e.id || e.client_id;
    const act = (action, text, attrs) => button(esc, action, text, id, attrs);
    const at = r.finished || r.started || r.received || e.at;
    let extra = act("detail", time(at), 'class="receipt-time" aria-label="投递详情"');
    const reason = r.reason ? `<span class="receipt-reason">${esc(r.reason)}</span>` : "";
    if (r.state === "unknown") {
      extra = (href ? act("check", "去会话核对") : "") + act("detail", "详情");
    } else if (r.state === "failed") {
      extra = reason + (r.retry ? act("retry", "重试") : "") + act("delete", "删除") + extra;
    } else if (r.state === "offline") {
      extra = reason + act("cancel", "取消") + extra;
    }
    return status(r.state, extra, silentAck);
  }

  function status(state, extra = "", silentAck = false) {
    const [tone, icon, label] = silentAck ? ["silent-ack", "check", "已记下"] : states[state];
    return `<div class="delivery-receipt ${tone}" aria-live="polite">${svg(icon)}<span class="receipt-label">${label}</span>${extra}</div>`;
  }

  function banner(items, esc) {
    if (!items.length) return "";
    const names = [...new Set(items.map((r) => r.machine_name))];
    const who = names.length === 1 ? names[0] : "目标电脑";
    return `${svg("clock")}<span><b>${items.length} 条消息等 ${esc(who)} 上线后发送</b> · 上线后按顺序送进原会话，你可以先取消</span>${button(esc, "cancel-all", "全部取消", "", 'class="btn small ghost"')}`;
  }

  function detail(dialog, e, esc, time, href, silentAck) {
    const r = e.receipt, id = e.id || e.client_id;
    const unknown = r.state === "unknown", failed = r.state === "failed";
    const step = (label, at) => [at ? "ok" : "skip", label, at];
    const reached = r.submitted || r.confirmed;
    const readBack = r.confirmed ? step("回读：在会话里找到了这条消息", r.confirmed)
      : unknown || failed ? [unknown ? "warn" : "bad", unknown && r.started ? `回读：${r.reason}` : r.reason, r.finished]
      : step("回读确认");
    const steps = e.role === "user" ? [
      step("你发出", e.at),
      step("hub 收到并存下", r.received),
      step(reached || !r.started ? "交给 Collie" : "开始投递给 Collie", reached || r.started),
      readBack,
    ] : [
      step("Collie 派出", r.received || e.at),
      step(reached ? `${r.machine_name} 收到` : "电脑接收", reached),
      step(r.confirmed ? `写入会话${r.pane_id ? `（窗格 ${r.pane_id}）` : ""}`
        : r.submitted ? "herdr 接受输入" : r.started ? "尝试写入会话" : "写入会话", reached || r.started),
      readBack,
    ];
    if (r.state === "interrupted") steps.push(["bad", "Collie 处理消息时出错"]);
    const stepIcons = { ok: "circle-check", warn: "circle-alert", bad: "circle-x", skip: "circle-dot" };
    dialog.querySelector("h3").innerHTML = `${svg(unknown ? "circle-alert" : "check")} ${unknown ? "不确定送进去没有" : "送达回执"}`;
    dialog.querySelector(".sheet-body").innerHTML = `<div class="receipt-quote">${esc(e.text)}</div>
      <ol class="receipt-steps">${steps.map(([tone, text, at]) => `<li class="${tone}">${svg(stepIcons[tone])}<span>${esc(text)}</span><time>${at ? esc(time(at)) : "—"}</time></li>`).join("")}</ol>
      ${silentAck ? '<p class="receipt-note">Collie 已记下这条消息。</p>' : ""}
      <p class="receipt-note">${unknown ? "可能已经送进去了，只是确认没回来。Collie <b>不会自动重发</b>。请先去会话里核对，确实没有再重发。" : "回执只说明消息到了哪一步，任务进展请看会话和任务卡。"}</p>`;
    dialog.querySelector(".sheet-foot").innerHTML = unknown
      ? (href ? button(esc, "check", svg("terminal") + "打开会话核对", id, 'class="btn"') : "") +
        (r.retry ? button(esc, "resend", "确认没送到，重发", id, 'class="btn"') : "")
      : '<button class="btn" type="submit">知道了</button>';
    if (!dialog.open) dialog.showModal();
  }

  window.collieDeliveryReceipts = { line, banner, detail, status };
})();
