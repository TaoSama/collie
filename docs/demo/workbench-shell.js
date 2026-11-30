// The workbench's built-in pages have a path segment reserved outside module IDs.
(() => {
  const pages = Object.freeze(Object.assign(Object.create(null), {
    "": "今天",
    "_/modules": "概览",
    "_/overview": "概览",
    "_/settings": "设置",
  }));
  const modulesPath = "#/wb/_/modules";
  const overviewPath = "#/wb/_/overview";
  const settingsPath = "#/wb/_/settings";
  const homePath = "#/wb";

  function shell({ $, esc, ico, icon, href, linkAttr, host, arrange, share, links, states, canRead }) {
    const currentAttr = (selected) => selected ? ' aria-current="page"' : "";
    const action = (attr, label, name) =>
      `<button type="button" class="icon-btn wb-icon-btn" ${attr} title="${esc(label)}" aria-label="${esc(label)}">${ico(name)}</button>`;
    const edit = (m) => action(`data-wb-edit="${esc(m.id)}"`, "设置 " + m.title, "ellipsis");
    const findButton = '[data-wb-switch]';
    const keyboardHint = '<kbd class="wb-key">⌘K</kbd>';
    const chevron = `<span class="wb-chevron">${ico("chevron-right")}</span>`;
    const openAdd = `<button type="button" class="btn wb-add" data-wb-add-module>${ico("plus")}添加模块</button>`;

    document.addEventListener?.("keydown", (e) => {
      if (e.key === "Escape") {
        const menu = $(".wb-mobile-tools[open]");
        if (menu && !$("dialog[open]")) { menu.open = false; menu.querySelector("summary").focus(); }
        return;
      }
      if (e.defaultPrevented || e.isComposing || e.repeat || !(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== "k") return;
      const button = $("#v-wb:not([hidden]) #wb-nav " + findButton);
      if (!button || button.disabled || $("dialog[open]")) return;
      e.preventDefault();
      button.click();
    });
    document.addEventListener?.("click", (e) => {
      const menu = $(".wb-mobile-tools[open]");
      if (!menu || e.target.closest("summary") === menu.querySelector("summary")) return;
      menu.open = false;
    });

    function routeLink(target, title, glyph, selected, attrs = "", extra = "") {
      return `<a class="wb-item${selected ? " on" : ""}"${currentAttr(selected)} href="${target}" ${attrs}><span class="wb-ico">${ico(glyph)}</span><span>${title}</span>${extra}</a>`;
    }

    function navModule(m, cur, searchGroup) {
      return `<a class="wb-item${cur === m.id ? " on" : ""}"${currentAttr(cur === m.id)} href="${href(m)}"${linkAttr(m)} title="${esc(m.title)}"
          ${searchGroup ? `data-wb-search-result="${esc([m.title, searchGroup, moduleMeta(m)].join(" "))}"` : ""}>
        <span class="wb-ico">${icon(m)}</span><span>${esc(m.title)}</span>
        ${m.snap_err ? '<span class="wb-dot" title="快照失败"></span>' : ""}
        ${m.kind === "web" && m.embed !== "iframe" ? `<span class="wb-out" aria-hidden="true">${ico("external-link")}</span>` : ""}
      </a>`;
    }

    function moduleList(groups, cur, forSearch = false) {
      return groups.map((group) => {
        const add = action(`data-wb-add-module data-wb-group-target="${esc(group.id)}"`, "添加到" + group.title, "plus");
        return `<section ${forSearch ? "data-wb-search-group" : ""}>
          <div class="wb-group"><h2>${esc(group.title)}</h2>${forSearch ? "" : add}</div>
          ${group.modules.map((m) => navModule(m, cur, forSearch ? group.title : "")).join("")}
        </section>`;
      }).join("");
    }

    function pickerHTML(cfg, cur) {
      return `<label class="wb-pick-search">${ico("search")}<input type="search" id="wb-module-query" aria-label="搜索模块" placeholder="搜索模块" autocomplete="off" autofocus>${keyboardHint}</label>
        ${routeLink(homePath, "工作台首页", "layout-dashboard", cur === "", 'data-wb-home data-wb-search-result="工作台首页 今天"')}
        ${moduleList(arrange(cfg), cur, true)}
        <p class="wb-empty" data-wb-search-empty hidden>没有匹配的模块</p>`;
    }

    const isToday = (cur) => !cur || cur.startsWith("_/item/");
    const isOverview = (cur) => cur === "_/modules" || cur === "_/overview";
    const count = (total) => total > 0 ? `<span class="wb-nav-count">${Number(total)}</span>` : "";
    function navHTML(cfg, cur, options) {
      return `<button type="button" class="wb-item" data-wb-switch ${cfg ? "" : "disabled"}><span class="wb-ico">${ico("search")}</span><span>搜索</span>${keyboardHint}</button>
        ${routeLink(modulesPath, "概览", "layout-dashboard", isOverview(cur))}
        ${routeLink(homePath, "今天", "sun", isToday(cur), "data-wb-home", `<span class="wb-nav-count" data-wb-today-count ${options.todayCount ? "" : "hidden"}>${options.todayCount || ""}</span>`)}
        ${routeLink("#/auto", "收件箱", "inbox", false, 'data-wb-link="auto:inbox"', count(options.inboxCount))}
        ${moduleList(cfg ? arrange(cfg) : [], cur)}`;
    }

    function moduleMeta(m) {
      if (m.kind === "link") return links[m.url]?.[2] || "Collie 页面";
      if (m.kind === "extension") return ["扩展视图", m.ext_view?.name || m.extension, m.ext_view?.machine].filter(Boolean).join(" · ");
      return "网页 · " + host(m.url);
    }

    function moduleStatus(m, settings) {
      if (m.kind === "link") return "";
      const status = [];
      if (m.share !== "off" || (settings && (m.kind === "web" || canRead(m)))) status.push(`<span title="给 Agent">${share[m.share]}</span>`);
      if (m.hub_login) status.push("<span>hub 登录</span>");
      if (m.snap_err) status.push(`<span class="wb-err" title="${esc(m.snap_err)}">快照失败</span>`);
      const state = states[m.ext_view?.state];
      if (state) status.push(`<span title="${esc(state)}">${esc(state.split("，")[0])}</span>`);
      return status.length ? `<span class="wb-module-status">${status.join("")}</span>` : "";
    }

    function groupHTML(group, settings) {
      const rows = group.modules.map((m) => {
        const label = `<span class="wb-ico">${icon(m)}</span>
          <span class="wb-module-copy"><span class="wb-module-title">${esc(m.title)}</span>
          ${settings ? `<span class="wb-module-meta">${esc(moduleMeta(m))}</span>` : ""}</span>
          ${moduleStatus(m, settings)}${chevron}`;
        return settings
          ? `<button type="button" class="wb-module" data-wb-edit="${esc(m.id)}" aria-label="${esc("设置 " + m.title)}">${label}</button>`
          : `<a class="wb-module" href="${href(m)}"${linkAttr(m)}>${label}</a>`;
      }).join("");
      return `<section class="wb-sec"><div class="wb-sec-h"><h2>${esc(group.title)}</h2>
        ${settings ? action(`data-wb-group="${esc(group.id)}"`, "管理分组 " + group.title, "ellipsis") : ""}</div>
        <div class="wb-module-list">${rows || '<p class="wb-empty">还没有模块</p>'}</div>
      </section>`;
    }

    function overviewHTML(groups, title = "概览") {
      const now = new Date();
      const weekday = new Intl.DateTimeFormat("zh-CN", { weekday: "short" }).format(now);
      const date = `${now.getMonth() + 1} 月 ${now.getDate()} 日 · ${weekday}`;
      const metric = (value, label, warn = false) => `<div${warn ? ' class="wb-err"' : ""}><b>${value}</b><span>${label}</span></div>`;
      return `<header class="wb-page-heading"><p class="wb-date">${date}</p><h1>${title}</h1></header>
        ${groups.map((group) => {
          const unavailable = group.modules.filter((m) => m.kind === "extension" && m.ext_view?.state !== "ready").length;
          const failed = group.modules.filter((m) => m.snap_err).length;
          const modules = group.modules.map((m) => `<a href="${href(m)}"${linkAttr(m)}>${esc(m.title)}</a>`).join("、");
          return `<section class="wb-glance"><h2>${esc(group.title)}</h2><div>
            <p class="wb-glance-lede">${modules || "还没有模块"}</p>
            ${modules ? `<div class="wb-glance-stats">${metric(group.modules.length, "模块")}
              ${unavailable ? metric(unavailable, "扩展视图暂不可用", true) : ""}
              ${failed ? metric(failed, "快照失败", true) : ""}</div>` : ""}
          </div></section>`;
        }).join("") || '<p class="wb-empty">还没有分组</p>'}`;
    }

    function pageHTML(cfg, cur) {
      const groups = arrange(cfg);
      if (cur === "_/settings") return `<div class="wb-page wb-manage">
        <header class="wb-page-heading"><div><h1>设置</h1><p>模块、分组和给 Agent 的数据</p></div>${openAdd}</header>
        ${groups.map((group) => groupHTML(group, true)).join("") || '<p class="wb-empty">还没有分组</p>'}
        <div class="wb-foot"><button type="button" class="btn ghost" data-wb-newgroup>${ico("plus")}新建分组</button></div>
      </div>`;
      if (cur !== "_/modules") return `<div class="wb-page wb-overview">${overviewHTML(groups, pages[cur])}</div>`;
      return `<div class="wb-page wb-overview wb-desktop-only">${overviewHTML(groups)}</div>
        <div class="wb-page wb-mobile-modules wb-mobile-only">
          ${groups.map((group) => groupHTML(group, false)).join("") || '<p class="wb-empty">还没有分组</p>'}
          <div class="wb-sec"><div class="wb-module-list">
            <button type="button" class="wb-module wb-module-add" data-wb-add-module><span class="wb-ico">${ico("plus")}</span><span class="wb-module-copy">添加模块</span></button>
            <a class="wb-module" href="${overviewPath}"><span class="wb-ico">${ico("layout-dashboard")}</span><span class="wb-module-copy">概览</span>${chevron}</a>
            <a class="wb-module" href="${settingsPath}"><span class="wb-ico">${ico("settings-2")}</span><span class="wb-module-copy">设置</span>${chevron}</a>
          </div></div>
        </div>`;
    }

    function head(m, cur, ready) {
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
      ].filter(Boolean).join(" · ") : "";
      const search = ready ? `<button type="button" class="icon-btn wb-search" data-wb-switch aria-label="搜索模块" title="搜索模块">${ico("search")}<span>搜索模块</span>${keyboardHint}</button>` : "";
      const send = m?.feed || (canRead(m) && m.ext_view?.state === "ready");
      const refresh = m?.embed === "iframe" || m?.kind === "extension";
      const open = m?.kind === "web";
      const tool = (attrs, label, glyph) => `<button type="button" class="wb-item" ${attrs}><span class="wb-ico">${ico(glyph)}</span><span>${label}</span></button>`;
      $("#wb-acts").innerHTML = m ? `<div class="wb-head-tools wb-desktop-only">
        ${shareable ? `<button type="button" class="btn ghost wb-share" data-wb-edit="${esc(m.id)}" title="给 Agent：${share[m.share]}${m.sensitive ? " · 敏感" : ""}">${ico("bot")}<span class="wb-share-dot" data-share="${esc(m.share)}"></span>给 Agent · <span>${share[m.share]}${m.sensitive ? " · 敏感" : ""}</span></button>` : ""}
        ${open ? action("data-wb-open", "在新标签页打开", "maximize-2") : ""}
        ${refresh ? action("data-wb-reload", "刷新", "refresh-cw") : ""}
        ${send && m.embed !== "iframe" ? action("data-wb-send", "发给 Collie", "send") : ""}
        ${search}
        ${edit(m)}</div>
        <details class="wb-mobile-tools wb-mobile-only">
          <summary class="icon-btn wb-icon-btn" aria-label="模块操作" title="模块操作">${ico("ellipsis")}</summary>
          <div class="wb-tools-menu">
            ${tool(`data-wb-edit="${esc(m.id)}"`, shareable ? `设置 · ${share[m.share]}${m.sensitive ? " · 敏感" : ""}` : "设置", "settings-2")}
            ${open ? tool("data-wb-open", "在新标签页打开", "maximize-2") : ""}
            ${refresh ? tool("data-wb-reload", "刷新", "refresh-cw") : ""}
            ${send ? tool("data-wb-send", "发给 Collie", "send") : ""}
          </div>
        </details>`
        : `${search}${ready && cur === "_/modules" ? `<span class="wb-mobile-only">${action("data-wb-add-module", "添加模块", "plus")}</span>` : ""}`;
    }

    function update(cfg, cur, m, options = {}) {
      const view = $("#v-wb");
      view.classList.toggle("wb-agenda-open", !!options.agenda);
      view.classList.toggle("wb-on-page", !!m);
      view.classList.toggle("wb-settings", cur === "_/settings");
      view.classList.toggle("wb-overview-route", cur === "_/overview");
      $("#wb-nav").innerHTML = navHTML(cfg, cur, options);
      $("#wb-side-foot").innerHTML = routeLink(settingsPath, "设置", "settings-2", cur === "_/settings") +
        `<button type="button" class="wb-item" data-wb-switch ${cfg ? "" : "disabled"}><span class="wb-ico">⌘</span><span>快捷键</span></button>`;
      $("#wb-tabs").innerHTML = routeLink(homePath, "今天", "sun", isToday(cur), "data-wb-home") +
        routeLink("#/auto", "收件箱", "inbox", false, 'data-wb-link="auto:inbox"', count(options.inboxCount)) +
        routeLink(modulesPath, "模块", "layout-dashboard", !!m || isOverview(cur) || cur === "_/settings") +
        routeLink("#/collie", "Collie", "bot", false, "data-wb-exit");
      head(m, cur, !!cfg);
    }

    function updateTodayCount(total) {
      const badge = $("#wb-nav [data-wb-today-count]");
      if (badge) { badge.textContent = total || ""; badge.hidden = !total; }
    }

    return { update, updateTodayCount, pickerHTML, pageHTML };
  }

  window.collieWorkbenchShell = { pages, shell };
})();
