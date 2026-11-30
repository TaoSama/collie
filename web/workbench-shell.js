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
  const inboxPath = "#/auto";
  const inboxLink = 'data-wb-link="auto:inbox"';
  const legacyLinks = { inbox: "auto:inbox", timers: "auto:timers", memory: "auto:memory", machines: "devices:machines" };
  const moduleGlyphs = {
    "👣": "pin", "📍": "pin", "📚": "book-open", "📒": "book-open",
    "🛜": "server", "🛰": "server", "🌐": "globe",
  };
  const builtInLink = (m) => m.kind === "link" && Object.hasOwn(legacyLinks, m.id) && m.url === legacyLinks[m.id];
  const fixedInbox = (m) => m.id === "inbox" && m.title === "收件箱" && builtInLink(m);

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

  function shell({ $, esc, ico, icon, href, linkAttr, host, arrange, share, links, states, canRead }) {
    const currentAttr = (selected) => selected ? ' aria-current="page"' : "";
    const action = (attr, label, name) =>
      `<button type="button" class="icon-btn wb-icon-btn" ${attr} title="${esc(label)}" aria-label="${esc(label)}">${ico(name)}</button>`;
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
      for (const menu of document.querySelectorAll(".wb-mobile-tools[open]")) {
        if (e.target.closest("summary") !== menu.querySelector("summary")) menu.open = false;
      }
    });
    $("#wb-nav").addEventListener("pointerdown", (e) => {
      if (e.pointerType !== "touch") return;
      $("#wb-nav .wb-group-touched")?.classList.remove("wb-group-touched");
      e.target.closest(".wb-group")?.classList.add("wb-group-touched");
    });

    function moduleIcon(m) {
      const mark = m.icon?.replaceAll("\uFE0F", "");
      const artwork = icon(m);
      if (artwork.startsWith("<") || !mark || !/\p{Extended_Pictographic}/u.test(mark)) return artwork;
      return ico(moduleGlyphs[mark] || (m.kind === "web" ? "globe" : "layout-dashboard")) || artwork;
    }

    function domainGroups(cfg) {
      // Project the original defaults into the domain navigation. Settings
      // and search keep the saved groups and shortcuts exactly as configured.
      const groups = arrange(cfg);
      const legacy = groups.find((group) => group.id === "collie" && group.title === "Collie");
      const projectLegacy = legacy?.modules.some(builtInLink);
      for (const group of groups) group.modules = group.modules.filter((m) => !fixedInbox(m));
      if (!projectLegacy) return groups;
      const builtins = legacy.modules.filter(builtInLink);
      const custom = legacy.modules.filter((m) => !builtInLink(m));
      const work = groups.find((group) => group.title === "工作");
      if (work) {
        work.modules.push(...builtins);
        work.legacyMetrics = legacy.id;
      }
      legacy.modules = custom;
      legacy.noMetrics = true;
      return groups.flatMap((group) => group === legacy ? [
        ...(work ? [] : [{ id: legacy.id, title: "工作", modules: builtins, noAdd: true }]),
        ...(custom.length ? [legacy] : []),
      ] : [group]);
    }

    function routeLink(target, title, glyph, selected, attrs = "", extra = "") {
      return `<a class="wb-item${selected ? " on" : ""}"${currentAttr(selected)} href="${target}" ${attrs}><span class="wb-ico">${ico(glyph)}</span><span>${title}</span>${extra}</a>`;
    }

    function navModule(m, cur, searchGroup) {
      return `<a class="wb-item${cur === m.id ? " on" : ""}"${currentAttr(cur === m.id)} href="${href(m)}"${linkAttr(m)} title="${esc(m.title)}"
          ${searchGroup ? `data-wb-search-result="${esc([m.title, searchGroup, moduleMeta(m)].join(" "))}"` : ""}>
        <span class="wb-ico wb-module-icon">${moduleIcon(m)}</span><span>${esc(m.title)}</span>
        ${m.snap_err ? '<span class="wb-dot" title="快照失败"></span>' : ""}
        ${m.kind === "web" && m.embed !== "iframe" ? `<span class="wb-out" aria-hidden="true">${ico("external-link")}</span>` : ""}
      </a>`;
    }

    function moduleList(groups, cur, forSearch = false) {
      return groups.map((group) => {
        const add = action(`data-wb-add-module data-wb-group-target="${esc(group.id)}"`, "添加到" + group.title, "plus");
        return `<section ${forSearch ? "data-wb-search-group" : ""}>
          <div class="wb-group"><h2>${esc(group.title)}</h2>${forSearch || group.noAdd ? "" : add}</div>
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
        ${routeLink(inboxPath, "收件箱", "inbox", false, inboxLink, count(options.inboxCount))}
        ${moduleList(cfg ? domainGroups(cfg) : [], cur)}`;
    }

    function moduleMeta(m) {
      if (m.kind === "link") return links[m.url]?.[2] || "Collie 页面";
      if (m.kind === "extension") return ["扩展视图", m.ext_view?.name || m.extension, m.ext_view?.machine].filter(Boolean).join(" · ");
      return "网页 · " + host(m.url);
    }

    const toneOf = (tone) => ["warn", "bad", "accent"].includes(tone) ? tone : "";
    function moduleStatus(m, settings, metric) {
      if (!settings) {
        if (metric?.value == null) return "";
        return `<span class="wb-module-status" data-tone="${toneOf(metric.tone)}">${esc(moduleReading(m, metric))}</span>`;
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

    function groupHTML(group, settings, moduleMetrics) {
      const rows = group.modules.map((m) => {
        const label = `<span class="wb-ico wb-module-icon">${moduleIcon(m)}</span>
          <span class="wb-module-copy"><span class="wb-module-title">${esc(m.title)}</span>
          ${settings ? `<span class="wb-module-meta">${esc(moduleMeta(m))}</span>` : ""}</span>
          ${moduleStatus(m, settings, moduleMetrics?.[m.id])}${chevron}`;
        return settings
          ? `<button type="button" class="wb-module" data-wb-edit="${esc(m.id)}" aria-label="${esc("设置 " + m.title)}">${label}</button>`
          : `<a class="wb-module" href="${href(m)}"${linkAttr(m)}>${label}</a>`;
      }).join("");
      return `<section class="wb-sec"><div class="wb-sec-h"><h2>${esc(group.title)}</h2>
        ${settings ? action(`data-wb-group="${esc(group.id)}"`, "管理分组 " + group.title, "ellipsis") : ""}</div>
        <div class="wb-module-list">${rows || '<p class="wb-empty">还没有模块</p>'}</div>
      </section>`;
    }

    const internalHref = (value) => typeof value === "string" && value.startsWith("#/") ? esc(value) : "";
    function readingHTML(metric, contents, plainTag) {
      const url = internalHref(metric.href);
      const tone = `data-tone="${toneOf(metric.tone)}"`;
      const shortcut = Object.hasOwn(links, metric.linkKey) ? ` data-wb-link="${esc(metric.linkKey)}"` : "";
      return url ? `<a ${tone} href="${url}"${shortcut}>${contents}</a>` : `<${plainTag} ${tone}>${contents}</${plainTag}>`;
    }

    function metricHTML(metric) {
      return readingHTML(metric, `<b>${esc(metric.value)}</b><span>${esc(metric.label)}</span>`, "div");
    }

    function groupReadings(group, metrics) {
      if (group.noMetrics) return [];
      const values = [group.id, group.legacyMetrics].flatMap((id) => Array.isArray(metrics?.[id]) ? metrics[id] : []);
      return values.filter((reading) => typeof reading?.label === "string" &&
        ((typeof reading.value === "string" && reading.value.trim()) || Number.isFinite(reading.value)));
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
          const readings = groupReadings(group, options.metrics);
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
      if (cur === "_/settings") return `<div class="wb-page wb-manage">
        <header class="wb-page-heading"><div><h1>设置</h1><p>模块、分组和给 Agent 的数据</p></div>${openAdd}</header>
        ${arrange(cfg).map((group) => groupHTML(group, true)).join("") || '<p class="wb-empty">还没有分组</p>'}
        <div class="wb-foot"><button type="button" class="btn ghost" data-wb-newgroup>${ico("plus")}新建分组</button></div>
      </div>`;
      const groups = domainGroups(cfg);
      if (cur !== "_/modules") return `<div class="wb-page wb-overview">${overviewHTML(groups, pages[cur], options)}</div>`;
      return `<div class="wb-page wb-overview wb-desktop-only">${overviewHTML(groups, "概览", options)}</div>
        <div class="wb-page wb-mobile-modules wb-mobile-only">
          ${groups.map((group) => groupHTML(group, false, options.moduleMetrics)).join("") || '<p class="wb-empty">还没有分组</p>'}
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
      const search = ready ? `<button type="button" class="icon-btn wb-search" data-wb-switch aria-label="搜索模块" title="搜索模块">${ico("search")}<span>搜索或执行</span>${keyboardHint}</button>` : "";
      const send = m?.feed || (canRead(m) && m.ext_view?.state === "ready");
      const refresh = m?.embed === "iframe" || m?.kind === "extension";
      const open = m?.kind === "web";
      const tool = (attrs, label, glyph) => `<button type="button" class="wb-item" ${attrs}><span class="wb-ico">${ico(glyph)}</span><span>${label}</span></button>`;
      const assistant = send ? `<button type="button" class="icon-btn wb-assist" data-wb-assist aria-label="本页助手" aria-haspopup="dialog">${ico("sparkles")}<span>助手</span></button>` : "";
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
        : `${search}${ready && cur === "_/modules" ? `
          <span class="wb-mobile-only">${action("data-wb-add-module", "添加模块", "plus")}</span>
          ${mobileMenu("更多", routeLink(overviewPath, "概览", "layout-dashboard", false) + routeLink(settingsPath, "设置", "settings-2", false))}` : ""}`;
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
        routeLink(inboxPath, "收件箱", "inbox", false, inboxLink, count(options.inboxCount)) +
        routeLink(modulesPath, "模块", "layout-dashboard", !!m || isOverview(cur) || cur === "_/settings") +
        routeLink("#/collie", "Collie", "wb-collie", false, "data-wb-exit");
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
