// The workbench groups conversations across channels. The inbox still owns
// the conversation rows, search, actions and live message history.
(() => {
  const channel = ":all";
  const unread = (c) => c.unread > 0;
  const mentioned = (c) => unread(c) && c.at_me;
  const direct = (c) => c.kind === "dm" && !c.owner && !c.tags?.includes("bot");
  const alert = (c) => !!c.tags?.includes("alert");
  const filters = [
    ["need", "需要看", (c) => unread(c) && (mentioned(c) || alert(c) || (!c.muted && direct(c))), "没有需要看的消息"],
    ["all", "全部", () => true, "没有会话"],
    ["unread", "未读", unread, "没有未读会话"],
    ["at", "@我", mentioned, "没有未读的 @ 消息"],
    ["dm", "私聊", direct, "没有私聊"],
    ["group", "群聊", (c) => c.kind === "group" && !alert(c), "没有群聊"],
    ["alarm", "线上告警", alert, "没有线上告警"],
  ];
  const filterFor = (key) => filters.find(([id]) => id === key) || filters[0];
  const show = (convs, key) => convs.filter(filterFor(key)[2]);

  const channelNames = { larkx: "飞书", wechat: "微信" };
  const states = { off: "未开启", pending: "检查中", healthy: "正常", login: "未登录", error: "出错" };
  function channelSync(sync, { esc, when, shortTime }) {
    const machines = new Set();
    const rows = Object.entries(sync || {}).map(([id, status]) => {
      const label = channelNames[id] || id;
      const state = Object.hasOwn(states, status.state) ? status.state : "pending";
      const checked = status.checked_at;
      const minutes = Math.max(0, Math.floor((Date.now() - Date.parse(checked)) / 60_000));
      let checkedHTML = "";
      if (Number.isFinite(minutes)) {
        const age = minutes < 1 ? "刚刚检查" : minutes < 60 ? `${minutes} 分钟前检查` : `检查于 ${shortTime(checked)}`;
        checkedHTML = ` · <time datetime="${esc(checked)}" title="${esc(when(checked))}">${esc(age)}</time>`;
      }
      if (status.machine) machines.add(status.machine);
      return `<span class="wb-messages-channel" data-state="${state}"${status.machine ? ` title="${esc(label)}运行在 ${esc(status.machine)}"` : ""}><span class="wb-messages-sync-dot" aria-hidden="true"></span><span>${esc(label)} · ${states[state]}${checkedHTML}</span></span>`;
    });
    if (!rows.length) return "";
    const machine = machines.size ? `<span class="wb-messages-machine">运行在 ${esc([...machines].join(" / "))}</span>` : "";
    return `<div class="wb-messages-sync" role="group" aria-label="渠道同步状态">${rows.join("")}${machine}</div>`;
  }

  function header(r, key, convs, format) {
    const active = key === null ? null : filterFor(key)[0];
    const buttons = filters.map(([id, label, pick]) => {
      const n = convs.filter(pick).length;
      return `<button type="button" class="wb-messages-filter${id === active ? " on" : ""}${id === "alarm" ? " alarm" : ""}" data-wb-inbox-filter="${id}" aria-pressed="${id === active}"><span>${label}</span>${n ? `<span class="wb-messages-filter-count">${n}</span>` : ""}</button>`;
    });
    return `<div class="wb-messages-head"><h1>消息</h1><p>飞书和微信的会话在一处，线上告警单独一栏。</p>
      <div class="wb-messages-filters" role="group" aria-label="筛选消息">${buttons.join("")}</div>
      ${channelSync(r?.channel_sync, format)}</div>`;
  }

  window.collieWorkbenchMessages = { channel, filterFor, show, header, alert };
})();
