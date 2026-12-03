// The workbench groups conversations across channels. The inbox still owns
// the conversation rows, search, actions and live message history.
(() => {
  const { inboxFilters, shortTime, inboxPlace, inboxShown } = window.collieExt;
  const { svg: ico } = window.collieIcons;
  const { channel, aiChannel, listed, unread, atMe, subs, filterCount, chip, chips, rail, channelMenu, search, readAll } = inboxFilters;
  const classic = (key) => subs.find(([id]) => id === key).slice(1, 3);
  const [, directUnread] = classic("dm");
  const alert = (c) => !!c.tags?.includes("alert");
  const need = (c) => atMe(c) || (unread(c) && alert(c)) ||
    (directUnread(c) && c.kind === "dm" && !c.owner && !c.muted);
  const filters = [
    ["need", "需要看", need, "没有需要看的消息"],
    ["all", ...classic(""), "没有会话"],
    ["pinned", ...classic("pinned"), "还没有置顶会话"],
    ["unread", ...classic("unread"), "没有未读会话"],
    ["at", ...classic("at"), "没有未读的 @ 消息"],
    ["dm", ...classic("dm"), "没有未读的单聊"],
    ["group", ...classic("group"), "没有未读的群聊"],
    ["doc", ...classic("doc"), "没有文档评论"],
    ["alarm", "线上告警", alert, "没有线上告警"],
  ];
  const filterSpec = (key) => filters.find(([id]) => id === key) || filters[0];
  const scopeConvs = (r, scope) => scope === channel ? listed(r) : listed(r).filter(
    (c) => scope === aiChannel ? c.on : c.ext === scope);
  const hasPinnedFilter = (scope) => scope !== channel && scope !== aiChannel && scope !== "github";
  const filterFor = (r, key, scope = channel) => (key === "alarm" && !scopeConvs(r, scope).some(alert)) ||
    (key === "pinned" && !hasPinnedFilter(scope)) || (key === "doc" && scope !== channel && scope !== "larkx") ? "need" : filterSpec(key)[0];
  const show = (r, key, scope = channel) => scopeConvs(r, scope).filter(filterSpec(filterFor(r, key, scope))[2]);
  const countNeed = (r) => listed(r).filter(need).length;
  const emptyText = (key) => filterSpec(key)[3];

  const channelNames = { larkx: "飞书", wechat: "微信" };
  const states = { pending: "检查中", healthy: "正常", login: "未登录", error: "出错" };
  const channelName = (id) => channelNames[id] || id;
  const activeChannels = (sync) => Object.entries(sync || {}).filter(([, status]) => status.state !== "off");
  const channelMachines = (rows) => [...new Set(rows.map(([, status]) => status.machine).filter(Boolean))].join(" / ");
  function meta(r) {
    const rows = activeChannels(r?.channel_sync);
    if (!rows.length) return "";
    const names = rows.map(([id]) => channelName(id)).join(" + ");
    return [names + "扩展", channelMachines(rows)].filter(Boolean).join(" · ");
  }
  function channelSync(sync, { esc, when }) {
    const entries = activeChannels(sync);
    if (!entries.length) return "";
    const rows = entries.map(([id, status]) => {
      const label = channelName(id);
      const state = Object.hasOwn(states, status.state) ? status.state : "pending";
      const checked = status.checked_at;
      const minutes = Math.max(0, Math.floor((Date.now() - Date.parse(checked)) / 60_000));
      let checkedHTML = "";
      if (Number.isFinite(minutes)) {
        const age = minutes < 1 ? "刚刚检查" : minutes < 60 ? `${minutes} 分钟前检查` : `检查于 ${shortTime(checked)}`;
        checkedHTML = ` · <time datetime="${esc(checked)}" title="${esc(when(checked))}">${esc(age)}</time>`;
      }
      return `<span class="wb-messages-channel" data-state="${state}"${status.machine ? ` title="${esc(label)}运行在 ${esc(status.machine)}"` : ""}><span class="wb-messages-sync-dot" aria-hidden="true"></span><span>${esc(label)} · ${states[state]}${checkedHTML}</span></span>`;
    });
    const machines = channelMachines(entries);
    const machine = machines ? `<span class="wb-messages-machine">运行在 ${esc(machines)}</span>` : "";
    return `<div class="wb-messages-sync" role="group" aria-label="渠道同步状态">${rows.join("")}${machine}</div>`;
  }

  function header(r, key, format, { scope = channel, query = "", matches, helpOpen = false, searchOpen = false, menuOpen = false } = {}) {
    const convs = scopeConvs(r, scope);
    const hasAlerts = convs.some(alert);
    const active = filterFor(r, key, scope);
    const buttons = filters
      .filter(([id]) => (id !== "alarm" || hasAlerts) && (id !== "pinned" || hasPinnedFilter(scope)) && (id !== "doc" || scope === channel || scope === "larkx"))
      .map(([id, label, pick]) => {
        const n = filterCount(convs, id, pick);
        return chip(id, label, n, "", id === active, id === "doc" && n ? " info" : "", true);
      });
    const place = inboxPlace(r, scope, active, true);
    const shown = place.github ? [] : inboxShown(r, scope, active, query, matches, true);
    const scopeLabel = place.github ? r?.channels?.github?.label || "GitHub" : place.on ? "已交给 AI" : place.ch?.label || "";
    const searchButton = `<button type="button" class="icon-btn" data-wb-inbox-search-toggle aria-label="搜索会话" aria-expanded="${searchOpen}" aria-controls="wb-messages-search-panel" title="搜索会话">${ico("search")}</button>`;
    const searchPanel = `<div class="wb-messages-search-panel" id="wb-messages-search-panel" data-wb-inbox-search-panel${searchOpen ? "" : " hidden"}>${search(query, shown.length)}</div>`;
    const { esc } = format;
    return `<div class="wb-messages-head"><h1>消息</h1><p>飞书和微信的会话在一处${hasAlerts ? "，线上告警单独一栏" : ""}。</p>
      <div class="wb-messages-toolbar">
        ${place.github ? "" : rail(scope, chips("筛选消息", buttons.join("")))}
        ${place.github ? "" : searchButton}
        <details class="wb-messages-tools"${menuOpen ? " open" : ""}>
          <summary class="icon-btn" title="渠道和消息操作" aria-label="${esc(scopeLabel ? scopeLabel + "，渠道和消息操作" : "渠道和消息操作")}">${scopeLabel ? `<span>${esc(scopeLabel)}</span>${ico("chevron-down")}` : ico("ellipsis")}</summary>
          <div class="wb-messages-menu">${channelMenu(place, r, helpOpen)}${place.github ? "" : readAll(shown.some(unread))}</div>
        </details>
        ${place.github ? "" : searchPanel}
      </div>
      ${channelSync(r?.channel_sync, format)}</div>`;
  }

  window.collieWorkbenchMessages = { channel, filterFor, show, countNeed, emptyText, header, meta, alert };
})();
