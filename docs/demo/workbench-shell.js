// The workbench's built-in pages have a path segment reserved outside module IDs.
(() => {
  const messagesPage = "_/messages";
  const messagesPath = "#/wb/" + messagesPage;
  const inboxPath = "#/auto/inbox";
  const pages = Object.freeze(Object.assign(Object.create(null), {
    "": "今天",
    "_/modules": "概览",
    "_/overview": "概览",
    "_/settings": "设置",
    [messagesPage]: "消息",
  }));
  const modulesPath = "#/wb/_/modules";
  const overviewPath = "#/wb/_/overview";
  const settingsPath = "#/wb/_/settings";
  const homePath = "#/wb";
  const completedTasksPage = "_/completed/all";
  const completedTasksPath = homePath + "/" + completedTasksPage;

  function moduleReading(m, metric) {
    const { label, kind } = metric;
    const value = String(metric.value);
    if (m.kind === "link" && m.url === "auto:timers") {
      return value === "0" ? "今天没有定时" : `今天 ${value} 项定时`;
    }
    const completeCount = /^\d[\d,.]*\s*(?:个|条|项|件|次|处|台|盏|笔)\s*\p{L}/u.test(value);
    return kind === "metric" && label && label !== m.title && !value.includes(label) && !completeCount
      ? `${label} ${value}` : value;
  }

  function shell({ $, esc, ico, icon, href, linkAttr, host, arrange, share, links, states, canRead, readable }) {
    const currentAttr = (selected) => selected ? ' aria-current="page"' : "";
    const action = (attr, label, name) =>
      `<button type="button" class="icon-btn wb-icon-btn" ${attr} title="${esc(label)}" aria-label="${esc(label)}">${ico(name)}</button>`;
    const keyboardHint = '<kbd class="wb-key">⌘K</kbd>';
    const chevron = `<span class="wb-chevron">${ico("chevron-right")}</span>`;
    const openAdd = `<button type="button" class="btn wb-add" data-wb-add-module>${ico("plus")}添加模块</button>`;

    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape") {
        const menu = $(".wb-mobile-tools[open]");
        if (menu && !$("dialog[open]")) { menu.open = false; menu.querySelector("summary").focus(); }
      }
    });
    document.addEventListener("click", (e) => {
      for (const menu of document.querySelectorAll(".wb-mobile-tools[open]")) {
        if (e.target.closest("summary") !== menu.querySelector("summary")) menu.open = false;
      }
    });
    $("#wb-nav").addEventListener("pointerdown", (e) => {
      if (e.pointerType !== "touch") return;
      $("#wb-nav .wb-group-touched")?.classList.remove("wb-group-touched");
      e.target.closest(".wb-group")?.classList.add("wb-group-touched");
    });

    function routeLink(target, title, glyph, selected, attrs = "", extra = "") {
      return `<a class="wb-item${selected ? " on" : ""}"${currentAttr(selected)} href="${target}" ${attrs}><span class="wb-ico">${ico(glyph)}</span><span>${title}</span>${extra}</a>`;
    }

    function navModule(m, cur) {
      return `<a class="wb-item${cur === m.id ? " on" : ""}"${currentAttr(cur === m.id)} href="${href(m)}"${linkAttr(m)} title="${esc(m.title)}">
        <span class="wb-ico wb-module-icon">${icon(m)}</span><span>${esc(m.title)}</span>
        ${m.share !== "off" ? `<span class="wb-dot${m.snap_err ? " err" : ""}" title="${m.snap_err ? "快照失败" : "给 Agent：" + share[m.share]}"></span>` : ""}
        ${m.kind === "web" && m.embed !== "iframe" ? `<span class="wb-out" aria-hidden="true">${ico("external-link")}</span>` : ""}
      </a>`;
    }

    const inboxEntry = (attrs = "", badge = "") => routeLink(inboxPath, "收件箱", "inbox", false, attrs, badge);
    const messageEntry = (cur, attrs = "", badge = "") =>
      routeLink(messagesPath, "消息", "message-square-text", cur === messagesPage, attrs, badge);
    const favoriteGroup = (groups) => groups.find((group) => group.id === "fav") || groups.find((group) => group.title === "收藏");

    function moduleList(groups, cur, { message = "" } = {}) {
      const favorite = favoriteGroup(groups);
      return (favorite ? "" : message) + groups.map((group) => {
        const add = action(`data-wb-add-module data-wb-group-target="${esc(group.id)}"`, "添加到" + group.title, "plus");
        return `<section>
          <div class="wb-group"><h2>${esc(group.title)}</h2>${add}</div>
          ${group === favorite ? message : ""}
          ${group.modules.map((m) => navModule(m, cur)).join("")}
        </section>`;
      }).join("");
    }

    function pickerHTML(cfg, cur, actions) {
      const groups = arrange(cfg);
      const pinnedInbox = groups.some(({ modules }) => modules.some((m) => m.url === "auto:inbox"));
      const results = (id, title, rows) => `<section data-wb-search-group aria-labelledby="wb-commands-${id}">
        <h2 id="wb-commands-${id}">${title}</h2>${rows.join("")}</section>`;
      const row = (title, note, search = `${title} ${note}`.trim()) =>
        `class="wb-command-row" data-wb-search-result="${esc(search)}"><span>${esc(title)}</span>${note ? `<small>${esc(note)}</small>` : ""}`;
      const command = ({ id, title, note = "", action = "" }) =>
        `<button type="button" data-wb-command="${id}"${action ? ` data-wb-command-action="${esc(action)}"` : ""} ${row(title, note)}</button>`;
      const jump = (url, title, note, attr = "", search) =>
        `<a href="${url}"${attr} ${row(title, note, search)}</a>`;
      return results("actions", "动作", [
        ...actions.map(({ id, title, module }) => command({ id: "module", action: id, title, note: module })),
        command({ id: "ask", title: "问 Collie…", note: "助手" }),
        command({ id: "add", title: "添加模块" }),
      ]) + results("jumps", "跳转", [
        jump(homePath, "工作台首页", "今天", currentAttr(cur === "") + " data-wb-home"),
        ...(pinnedInbox ? [] : [jump(inboxPath, "收件箱", "自动化")]),
        jump(messagesPath, "消息", "", currentAttr(cur === messagesPage)),
        ...groups.flatMap(({ title, modules }) => modules.map((m) => jump(href(m), m.title, title,
          currentAttr(cur === m.id) + linkAttr(m), [m.title, title, moduleMeta(m)].join(" ")))),
      ]) + `<p class="wb-command-empty" data-wb-search-empty hidden>没有匹配，回车编辑要问 Collie 的问题</p>`;
    }

    const isToday = (cur) => !cur || cur === completedTasksPage || cur.startsWith("_/item/");
    const isOverview = (cur) => cur === "_/modules" || cur === "_/overview";
    const inboxCount = (total) => `<span class="wb-nav-count" data-wb-inbox-count${total > 0 ? "" : " hidden"}>${total > 0 ? Number(total) : ""}</span>`;
    const messageCountText = (total, withLabel) => Number.isFinite(total) ? `${total}${withLabel ? " 待回" : ""}` : "";
    const messageCount = (total, withLabel = false) =>
      `<span class="${withLabel ? "wb-module-status" : "wb-nav-count"}" title="需要看" data-wb-message-count${withLabel ? " data-wb-count-label" : ""}>${messageCountText(total, withLabel)}</span>`;
    function navHTML(cfg, cur, options) {
      return `<button type="button" class="wb-item" data-wb-switch ${cfg ? "" : "disabled"}><span class="wb-ico">${ico("search")}</span><span>搜索</span>${keyboardHint}</button>
        ${routeLink(modulesPath, "概览", "layout-dashboard", isOverview(cur))}
        ${routeLink(homePath, "今天", "sun", isToday(cur), "data-wb-home", `<span class="wb-nav-count" data-wb-today-count ${options.todayCount ? "" : "hidden"}>${options.todayCount || ""}</span>`)}
        ${inboxEntry("", inboxCount(options.inboxUnread))}
        ${cfg ? moduleList(arrange(cfg), cur, { message: messageEntry(cur, "", messageCount(options.messageCount)) }) : ""}`;
    }

    function moduleMeta(m) {
      if (m.kind === "link") return links[m.url]?.[2] || "Collie 页面";
      if (m.kind === "extension") return ["扩展视图", m.ext_view?.name || m.extension, m.ext_view?.machine].filter(Boolean).join(" · ");
      return "网页 · " + host(m.url);
    }

    function moduleStatus(m, settings, metric) {
      if (!settings) {
        if (metric?.value == null) return "";
        return `<span class="wb-module-status" data-tone="${esc(metric.tone || "")}">${esc(moduleReading(m, metric))}</span>`;
      }
      if (m.kind === "link") return "";
      const status = [];
      if (m.share !== "off" || (settings && (m.kind === "web" || canRead(m)))) status.push(`<span title="给 Agent">${share[m.share]}</span>`);
      if (m.hub_login) status.push("<span>hub 登录</span>");
      if (m.snap_err) status.push(`<span class="wb-err" title="${esc(m.snap_err)}">快照失败</span>`);
      const state = states[m.ext_view?.state];
      if (state) status.push(`<span title="${esc(state)}">${esc(state.split("，")[0])}</span>`);
      return status.length ? `<span class="wb-module-status">${status.join("")}</span>` : "";
    }

    function groupHTML(group, settings, moduleMetrics, extra = "") {
      const rows = group.modules.map((m) => {
        const label = `<span class="wb-ico wb-module-icon">${icon(m)}</span>
          <span class="wb-module-copy"><span class="wb-module-title">${esc(m.title)}</span>
          ${settings ? `<span class="wb-module-meta">${esc(moduleMeta(m))}</span>` : ""}</span>
          ${moduleStatus(m, settings, moduleMetrics?.[m.id])}${chevron}`;
        return settings
          ? `<button type="button" class="wb-module" data-wb-edit="${esc(m.id)}" aria-label="${esc("设置 " + m.title)}">${label}</button>`
          : `<a class="wb-module" href="${href(m)}"${linkAttr(m)}>${label}</a>`;
      }).join("");
      return `<section class="wb-sec"><div class="wb-sec-h"><h2>${esc(group.title)}</h2>
        ${settings ? action(`data-wb-group="${esc(group.id)}"`, "管理分组 " + group.title, "ellipsis") : ""}</div>
        <div class="wb-module-list">${extra || rows ? extra + rows : '<p class="wb-empty">还没有模块</p>'}</div>
      </section>`;
    }

    const internalHref = (value) => typeof value === "string" && value.startsWith("#/") ? esc(value) : "";
    function readingHTML(metric, contents, plainTag) {
      const url = internalHref(metric.href);
      const tone = `data-tone="${esc(metric.tone || "")}"`;
      const shortcut = Object.hasOwn(links, metric.linkKey) ? ` data-wb-link="${esc(metric.linkKey)}"` : "";
      return url ? `<a ${tone} href="${url}"${shortcut}>${contents}</a>` : `<${plainTag} ${tone}>${contents}</${plainTag}>`;
    }

    function metricHTML(metric) {
      return readingHTML(metric, `<b>${esc(metric.value)}</b><span>${esc(metric.label)}</span>`, "div");
    }

    function collieStatusHTML(state) {
      const { pending, running, href } = state || {};
      const status = [
        Number.isFinite(running) ? `正在处理 ${running} 项` : "",
        Number.isFinite(pending) ? `待你确认 ${pending} 项` : "",
      ].filter(Boolean).join("，");
      if (!status) return "";
      return `<div class="wb-collie-status"><span class="wb-collie-pulse" aria-hidden="true"></span>
        <span>Collie ${status}</span><a href="${internalHref(href) || homePath}">查看${chevron}</a></div>`;
    }

    function overviewHTML(groups, title, options) {
      const now = new Date();
      const weekday = new Intl.DateTimeFormat("zh-CN", { weekday: "short" }).format(now);
      const date = `${now.getMonth() + 1} 月 ${now.getDate()} 日 · ${weekday}`;
      return `<header class="wb-page-heading"><p class="wb-date">${date}</p><h1>${title}</h1></header>
        ${groups.map((group) => {
          const readings = options.metrics?.[group.id] || [];
          const unavailable = group.modules.filter((m) => m.kind === "extension" && states[m.ext_view?.state]).length;
          const failed = group.modules.filter((m) => m.snap_err).length;
          const status = [
            ...readings.slice(0, 3).map((reading) => readingHTML(reading, esc(`${reading.label} ${reading.value}`), "span")),
            unavailable ? `${unavailable} 个扩展视图暂不可用` : "",
            failed ? `${failed} 个快照失败` : "",
          ].filter(Boolean).join("，");
          const metrics = readings.filter((reading) => reading.kind !== "status").slice(0, 3);
          return `<section class="wb-glance"><h2>${esc(group.title)}</h2><div>
            <p class="wb-glance-lede${status ? "" : " wb-glance-empty"}">${status || "暂无状态更新"}。</p>
            ${metrics.length ? `<div class="wb-glance-stats">${metrics.map(metricHTML).join("")}</div>` : ""}
          </div></section>`;
        }).join("") || '<p class="wb-empty">还没有分组</p>'}
        ${collieStatusHTML(options.collie)}`;
    }

    function pageHTML(cfg, cur, options = {}) {
      const groups = arrange(cfg);
      if (cur === "_/settings") return `<div class="wb-page wb-manage">
        <header class="wb-page-heading"><div><h1>设置</h1><p>模块、分组和给 Agent 的数据</p></div>${openAdd}</header>
        ${groups.map((group) => groupHTML(group, true)).join("") || '<p class="wb-empty">还没有分组</p>'}
        <div class="wb-foot"><button type="button" class="btn ghost" data-wb-newgroup>${ico("plus")}新建分组</button></div>
      </div>`;
      if (cur !== "_/modules") return `<div class="wb-page wb-overview">${overviewHTML(groups, pages[cur], options)}</div>`;
      const favorite = favoriteGroup(groups);
      const message = `<a class="wb-module" href="${messagesPath}">
        <span class="wb-ico">${ico("message-square-text")}</span><span class="wb-module-copy"><span class="wb-module-title">消息</span></span>
        ${messageCount(options.messageCount, true)}${chevron}</a>`;
      return `<div class="wb-page wb-overview wb-desktop-only">${overviewHTML(groups, "概览", options)}</div>
        <div class="wb-page wb-mobile-modules wb-mobile-only">
          ${favorite ? "" : message}
          ${groups.map((group) => groupHTML(group, false, options.moduleMetrics, group === favorite ? message : "")).join("")}
        </div>`;
    }

    function head(m, cur, ready, messageMeta) {
      const title = esc(m?.title || pages[cur] || "工作台");
      const mobileTitle = cur === "_/modules" ? "模块" : title;
      const shareable = m?.kind === "web" || canRead(m);
      $("#wb-name").innerHTML =
        `${cur ? '<a class="wb-crumb wb-desktop-only" href="#/wb" data-wb-home title="回到工作台首页">工作台</a>' : '<span class="wb-crumb wb-desktop-only">工作台</span>'}
          <span class="wb-sep wb-desktop-only" aria-hidden="true">/</span><span class="wb-cur wb-desktop-only">${title}</span>
          <span class="wb-cur wb-mobile-only"${m ? "" : ' role="heading" aria-level="1"'}>${mobileTitle}</span>`;
      $("#wb-meta").textContent = m ? [
        ...(m.kind === "extension" ? [m.ext_view?.name || m.extension, m.ext_view?.machine] : [host(m.url), m.embed === "iframe" ? "嵌入" : "新标签打开"]),
        ...(m.hub_login ? ["hub 保管登录"] : []),
      ].filter(Boolean).join(" · ") : messageMeta;
      const search = ready ? `<button type="button" class="icon-btn wb-search" data-wb-switch aria-label="搜索或执行" title="搜索或执行" aria-haspopup="dialog">${ico("search")}<span>搜索或执行</span>${keyboardHint}</button>` : "";
      const send = readable(m);
      const refresh = m?.embed === "iframe" || m?.kind === "extension";
      const open = m?.kind === "web";
      const tool = (attrs, label, glyph) => `<button type="button" class="wb-item" ${attrs}><span class="wb-ico">${ico(glyph)}</span><span>${label}</span></button>`;
      const assistant = send ? `<button type="button" class="icon-btn wb-assist" data-wb-assist aria-label="本页助手" aria-haspopup="dialog" aria-controls="wb-assistant" aria-expanded="${$("#wb-assistant").open === true}">${ico("sparkles")}<span>助手</span></button>` : "";
      const mobileMenu = (label, content) => `<details class="wb-mobile-tools wb-mobile-only">
        <summary class="icon-btn wb-icon-btn" aria-label="${label}" title="${label}">${ico("ellipsis")}</summary>
        <div class="wb-tools-menu">${content}</div></details>`;
      $("#wb-acts").innerHTML = m ? `<div class="wb-head-tools wb-desktop-only">
        ${shareable ? `<button type="button" class="btn ghost wb-share" data-wb-edit="${esc(m.id)}" title="给 Agent：${share[m.share]}${m.sensitive ? " · 敏感" : ""}">${ico("wb-collie")}<span class="wb-share-dot" data-share="${esc(m.share)}"></span>给 Agent · <span>${share[m.share]}${m.sensitive ? " · 敏感" : ""}</span></button>` : ""}
        ${open ? action("data-wb-open", "在新标签页打开", "maximize-2") : ""}
        ${refresh ? action("data-wb-reload", "刷新", "refresh-cw") : ""}
        ${search}
        ${assistant}</div>
        ${mobileMenu("模块操作", `${tool(`data-wb-edit="${esc(m.id)}"`, shareable ? `设置 · ${share[m.share]}${m.sensitive ? " · 敏感" : ""}` : "设置", "settings-2")}
          ${open ? tool("data-wb-open", "在新标签页打开", "maximize-2") : ""}
          ${refresh ? tool("data-wb-reload", "刷新", "refresh-cw") : ""}
          ${send ? tool("data-wb-send", "发给 Collie", "send") : ""}`)}
        ${send ? `<span class="wb-mobile-only">${assistant}</span>` : ""}`
        : cur === messagesPage ? `<div class="wb-head-tools wb-desktop-only">
          ${action("data-wb-refresh-messages", "刷新消息", "refresh-cw")}${search}</div>
          ${mobileMenu("消息操作", tool("data-wb-refresh-messages", "刷新", "refresh-cw") + (search ? tool("data-wb-switch", "搜索或执行", "search") : ""))}`
        : `${search}${ready && cur === "_/modules" ? `
          <span class="wb-mobile-only">${action("data-wb-add-module", "添加模块", "plus")}</span>
          ${mobileMenu("更多", routeLink(overviewPath, "概览", "layout-dashboard", false) + routeLink(settingsPath, "设置", "settings-2", false))}` : ""}`;
    }

    let shellKey;
    function update(cfg, cur, m, options = {}) {
      const key = JSON.stringify([cfg, cur, options.agenda]);
      if (key === shellKey) {
        updateTodayCount(options.todayCount);
        updateInboxCounts(options.inboxUnread, options.messageCount);
        if (cur === messagesPage) updateMessagesMeta(options.messageMeta || "");
        return;
      }
      shellKey = key;
      const view = $("#v-wb");
      view.classList.toggle("wb-agenda-open", !!options.agenda);
      view.classList.toggle("wb-messages-open", cur === messagesPage);
      view.classList.toggle("wb-on-page", !!m);
      view.classList.toggle("wb-settings", cur === "_/settings");
      view.classList.toggle("wb-overview-route", cur === "_/overview");
      $("#wb-nav").innerHTML = navHTML(cfg, cur, options);
      $("#wb-side-foot").innerHTML = routeLink(settingsPath, "设置", "settings-2", cur === "_/settings") +
        `<button type="button" class="wb-item" data-wb-switch aria-haspopup="dialog" ${cfg ? "" : "disabled"}><span class="wb-ico">${ico("command")}</span><span>快捷键</span></button>`;
      $("#wb-tabs").innerHTML = routeLink(homePath, "今天", "sun", isToday(cur), "data-wb-home") +
        inboxEntry("", inboxCount(options.inboxUnread)) +
        routeLink(modulesPath, "模块", "layout-dashboard", !!m || isOverview(cur) || cur === "_/settings" || cur === messagesPage) +
        routeLink("#/collie", "Collie", "wb-collie", false, "data-wb-exit");
      head(m, cur, !!cfg, options.messageMeta || "");
    }

    function updateTodayCount(total) {
      const badge = $("#wb-nav [data-wb-today-count]");
      if (badge) setCount(badge, total);
    }

    function setCount(badge, total) {
      const text = total ? String(total) : "";
      if (badge.textContent !== text) badge.textContent = text;
      if (badge.hidden !== !total) badge.hidden = !total;
    }

    function updateInboxCounts(unread, need) {
      for (const badge of document.querySelectorAll("#v-wb [data-wb-inbox-count]")) {
        setCount(badge, unread);
      }
      for (const badge of document.querySelectorAll("#v-wb [data-wb-message-count]")) {
        const text = messageCountText(need, badge.hasAttribute("data-wb-count-label"));
        if (badge.textContent !== text) badge.textContent = text;
      }
    }

    function updateMessagesMeta(text) {
      const meta = $("#wb-meta");
      if (meta.textContent !== text) meta.textContent = text;
    }

    return { update, updateTodayCount, updateInboxCounts, updateMessagesMeta, pickerHTML, pageHTML };
  }

  window.collieWorkbenchShell = { inboxPath, messagesPage, messagesPath, completedTasksPage, completedTasksPath, pages, shell };
})();
