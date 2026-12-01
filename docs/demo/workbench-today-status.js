(() => {
  const timeFormat = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  const weekday = new Intl.DateTimeFormat("zh-CN", { weekday: "short" });

  function dateText(date) {
    return `${date.getMonth() + 1} 月 ${date.getDate()} 日 ${weekday.format(date)}`;
  }

  const compact = (raw, max) => window.collieWorkbenchText.line(raw, max);

  function render({ esc, ico, rows, pending, state, now, outcomes, filesState, detail }) {
    const { inboxPath, messagesPath } = window.collieWorkbenchShell;
    const { itemPath } = window.collieWorkbenchTodayData;

    function attentionItems(rows, pending, state) {
      const pendingItems = [...pending.values()];
      const decisions = pendingItems.filter((item) => !item.review)
        .map((item) => ({
          ...item, href: itemPath(item.id), original: item.href, icon: "bell", tone: "attention",
          detail: compact(item.options.slice(0, 2).join(" / ") || item.context[0]?.text, 55),
        }));
      const decisionPanes = new Set(pendingItems.map((item) => item.pane).filter(Boolean));
      const replies = (state.sessionReplies || []).filter((item) => !decisionPanes.has(item.pane))
        .map((item) => ({ ...item, icon: "message-square-text", tone: "attention" }));
      const inbox = (state.inboxAttention || []).map((item) => ({ ...item, icon: "inbox", tone: "inbox" }));
      const alerts = rows.filter((row) => row.kind === "alert").map((row) => ({
        ...row, detail: row.source, tag: "异常", icon: "triangle-alert", tone: "error",
      }));
      return [
        { name: "确认与回复", items: [...decisions, ...replies] },
        { name: "收件箱", items: inbox },
        { name: "异常", items: alerts },
      ];
    }

    function itemHTML(row) {
      const date = new Date(row.at);
      const displayTime = date.toDateString() === now.toDateString()
        ? timeFormat.format(date) : `${date.getMonth() + 1}/${date.getDate()}`;
      const stamp = Number.isFinite(date.getTime()) && date.getTime() > 0
        ? `<time datetime="${date.toISOString()}" title="${esc(dateText(date) + " " + timeFormat.format(date))}">${displayTime}</time>` : "";
      const text = `<span class="wb-today-item-icon">${ico(row.icon)}</span>
        <span class="wb-today-item-copy">
          <strong>${esc(row.title)}</strong>
          ${row.detail && row.detail !== row.title ? `<span>${esc(row.detail)}</span>` : ""}
        </span>
        <span class="wb-today-item-meta">${row.tag ? `<span class="wb-today-tag">${esc(row.tag)}</span>` : ""}${stamp}</span>`;
      return `<li class="wb-today-item"${row.tone ? ` data-tone="${row.tone}"` : ""}>
        <a href="${esc(row.href)}"${row.attrs || ""}${row.id && row.id === detail ? ' aria-current="true"' : ""}>${text}${row.original ? "" : ico("chevron-right")}</a>
        ${row.original ? `<a class="wb-today-original" href="${esc(row.original)}" aria-label="${esc("打开原决策 " + row.title)}" title="打开原决策">${ico("external-link")}</a>` : ""}
      </li>`;
    }

    function itemList(rows, key, max) {
      if (!rows.length) return "";
      const visible = rows.slice(0, max), rest = rows.slice(max);
      return `<ul class="wb-today-list">${visible.map(itemHTML).join("")}</ul>
        ${rest.length ? `<details class="wb-today-more" data-wb-agenda-panel="${key}">
          <summary>另有 ${rest.length} 项${ico("chevron-right")}</summary>
          <ul class="wb-today-list">${rest.map(itemHTML).join("")}</ul>
        </details>` : ""}`;
    }

    function sectionHead(title, destination) {
      return `<div class="wb-today-section-head"><h2 tabindex="-1">${title}</h2>${destination || ""}</div>`;
    }

    function outcomeHTML() {
      const primary = outcomes.filter((item) => item.tag !== "任务回报");
      const ordered = [...primary, ...outcomes.filter((item) => item.tag === "任务回报")];
      return `<section class="wb-today-outcomes" id="wb-today-outcomes">
        ${sectionHead("今天做了什么")}
        ${itemList(ordered, "outcomes", 3)}
        ${outcomes.length ? "" : `<p class="wb-today-empty">${filesState === "loading" ? "正在读取今天的结案记录…" :
          filesState === "error" ? "暂时无法读取结案记录" : "今天还没有结案、发布或结论记录"}</p>`}
      </section>`;
    }

    function activityHTML() {
      const activity = (state.activity || []).map((item) => ({
        ...item, tag: item.statusLabel, icon: "circle-dot", tone: "activity",
        title: compact(item.title, 72), detail: compact(item.detail, 120),
      }));
      return `<section class="wb-today-activity" id="wb-today-activity">
        ${sectionHead("我正在做的", '<a href="#/collie">会话</a>')}
        ${itemList(activity, "activity", 4) || '<p class="wb-today-empty">当前没有运行中的任务或会话</p>'}
      </section>`;
    }

    function attentionHTML(groups) {
      const count = groups.reduce((sum, group) => sum + group.items.length, 0);
      return `<section class="wb-today-attention" id="wb-today-attention">
        ${sectionHead("需要我处理或关注", `<a href="${messagesPath}">消息</a>`)}
        ${!count && !["loading", "error"].includes(state.inboxState)
          ? '<p class="wb-today-empty">当前没有需要处理的事项</p>' : ""}
        ${state.inboxState === "loading" ? '<p class="wb-today-empty" role="status">正在读取收件箱…</p>' : ""}
        ${state.inboxState === "error" ? `<p class="wb-today-empty">暂时无法读取收件箱，<a href="${messagesPath}">打开消息</a>查看。</p>` : ""}
        ${groups.map(({ name, items }, i) => items.length ? `<div class="wb-today-attention-group">
          <h3>${name}</h3>
          ${itemList(items, "attention-" + i, 2)}
        </div>` : "").join("")}
        ${Number.isFinite(state.inbox?.unread) ? `<p class="wb-today-inbox-link"><a href="${inboxPath}">收件箱</a>有 ${state.inbox.unread} 个未读会话</p>` : ""}
      </section>`;
    }

    return `<div class="wb-today-page is-queue">
      <div class="wb-today-grid">
        ${attentionHTML(attentionItems(rows, pending, state))}
        ${activityHTML()}
        ${outcomeHTML()}
      </div>
    </div>`;
  }

  window.collieWorkbenchTodayStatus = { render };
})();
