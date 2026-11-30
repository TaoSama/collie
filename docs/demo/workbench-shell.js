// The workbench's built-in pages have a path segment reserved outside module IDs.
(() => {
  const pages = Object.freeze(Object.assign(Object.create(null), {
    "": "今天",
    "_/modules": "概览",
    "_/settings": "设置",
  }));
  const modulesPath = "#/wb/_/modules";
  const homePath = "#/wb";

  function shell({ $, esc, ico, icon, href, linkAttr, host, arrange, share, links, states, canRead }) {
    const currentAttr = (selected) => selected ? ' aria-current="page"' : "";
    const action = (attr, label, name) =>
      `<button type="button" class="icon-btn" ${attr} title="${esc(label)}" aria-label="${esc(label)}">${ico(name)}</button>`;
    const edit = (m) => action(`data-wb-edit="${esc(m.id)}"`, "设置 " + m.title, "ellipsis");

    function routeLink(target, title, glyph, selected, attrs = "", extra = "") {
      return `<a class="wb-item${selected ? " on" : ""}"${currentAttr(selected)} href="${target}" ${attrs}><span class="wb-ico">${ico(glyph)}</span><span>${title}</span>${extra}</a>`;
    }

    function moduleList(groups, cur) {
      return groups.map((group) => `<h2 class="wb-group">${esc(group.title)}</h2>` +
        group.modules.map((m) => `<a class="wb-item${cur === m.id ? " on" : ""}"${currentAttr(cur === m.id)} href="${href(m)}"${linkAttr(m)} title="${esc(m.title)}">
            <span class="wb-ico">${icon(m)}</span><span>${esc(m.title)}</span>
            ${m.snap_err ? '<span class="wb-dot" title="快照失败"></span>' : ""}
            ${m.kind === "web" && m.embed !== "iframe" ? `<span class="wb-out">${ico("external-link")}</span>` : ""}
          </a>`).join("")).join("");
    }

    function pickerHTML(cfg, cur) {
      return routeLink(homePath, "工作台首页", "layout-dashboard", cur === "", "data-wb-home") + moduleList(arrange(cfg), cur);
    }

    function navHTML(cfg, cur) {
      return `<div class="wb-nav-top">
          ${routeLink(modulesPath, "概览", "layout-dashboard", cur === "_/modules")}
          ${routeLink(homePath, "今天", "sun", cur === "", "data-wb-home")}
          ${routeLink("#/auto", "收件箱", "inbox", false, 'data-wb-link="auto:inbox"')}
        </div>${moduleList(cfg ? arrange(cfg) : [], cur)}`;
    }

    function moduleMeta(m, settings) {
      if (m.kind === "link") return links[m.url]?.[2] || "Collie 页面";
      if (m.kind === "extension") return [settings ? "扩展视图" : "", m.ext_view?.name || m.extension, m.ext_view?.machine, states[m.ext_view?.state]?.split("，")[0]].filter(Boolean).join(" · ");
      return settings ? "网页 · " + host(m.url) : host(m.url);
    }

    function moduleStatus(m, settings) {
      if (m.kind === "link") return "";
      const status = [];
      if (m.share !== "off" || (settings && (m.kind === "web" || canRead(m)))) status.push(`<span title="给 Agent">${share[m.share]}</span>`);
      if (m.hub_login) status.push("<span>hub 登录</span>");
      if (m.snap_err) status.push(`<span class="wb-err" title="${esc(m.snap_err)}">快照失败</span>`);
      return status.length ? `<span class="wb-module-status">${status.join("")}</span>` : "";
    }

    function groupHTML(group, settings) {
      const rows = group.modules.map((m) => `<div class="wb-module">
        <a class="wb-module-link" href="${href(m)}"${linkAttr(m)}>
          <span class="wb-ico">${icon(m)}</span>
          <span class="wb-module-copy"><span class="wb-module-title">${esc(m.title)}</span><span class="wb-module-meta">${esc(moduleMeta(m, settings))}</span></span>
          ${moduleStatus(m, settings)}
        </a>${edit(m)}
      </div>`).join("");
      return `<section class="wb-sec"><div class="wb-sec-h"><h2>${esc(group.title)}</h2>
          ${action(`data-wb-group="${esc(group.id)}"`, "管理分组 " + group.title, "ellipsis")}</div>
        <div>${rows || '<p class="wb-empty">还没有模块</p>'}</div>
      </section>`;
    }

    function todayHTML(groups) {
      const date = new Intl.DateTimeFormat("zh-CN", { dateStyle: "full" }).format(new Date());
      const domains = groups.map((group) => {
        const unavailable = group.modules.filter((m) => m.kind === "extension" && m.ext_view?.state !== "ready").length;
        const failed = group.modules.filter((m) => m.snap_err).length;
        const modules = group.modules.map((m) => `<a href="${href(m)}"${linkAttr(m)}>${esc(m.title)}</a>`).join("");
        return `<section class="wb-sec wb-glance">
          <h2>${esc(group.title)}</h2>
          <div>
            <div class="wb-glance-status"><span>${group.modules.length ? group.modules.length + " 个模块" : "还没有模块"}</span>
              ${unavailable ? `<span>${unavailable} 个扩展视图暂不可用</span>` : ""}
              ${failed ? `<span class="wb-err">${failed} 个模块快照失败</span>` : ""}
            </div>
            ${modules ? `<div class="wb-glance-links">${modules}</div>` : ""}
          </div>
        </section>`;
      }).join("");
      return `<div class="wb-page"><header class="wb-page-heading"><h1>今天</h1><p class="wb-date">${esc(date)}</p></header>
        ${domains || '<p class="wb-empty">还没有分组</p>'}</div>`;
    }

    function pageHTML(cfg, cur) {
      const groups = arrange(cfg);
      if (cur === "") return todayHTML(groups);
      const settings = cur === "_/settings";
      const title = settings ? pages[cur] : '<span class="wb-desktop-label">概览</span><span class="wb-mobile-label">模块</span>';
      return `<div class="wb-page"><header class="wb-page-heading"><h1>${title}</h1></header>
        ${groups.map((group) => groupHTML(group, settings)).join("") || '<p class="wb-empty">还没有分组</p>'}
        <div class="wb-foot">
          <button type="button" class="btn small ghost" data-wb-extensions>${ico("layout-dashboard")}从扩展添加</button>
          <button type="button" class="btn small ghost" data-wb-newgroup>${ico("plus")}新建分组</button>
        </div>
      </div>`;
    }

    function head(m, cur, ready) {
      const title = cur === "_/modules"
        ? '<span class="wb-desktop-label">概览</span><span class="wb-mobile-label">工作台</span>'
        : esc(m?.title || pages[cur] || "工作台");
      const onSubpage = !!cur;
      $("#wb-name").innerHTML = onSubpage
        ? `<a class="wb-crumb" href="#/wb" data-wb-home title="回到工作台首页">工作台</a><span class="wb-sep" aria-hidden="true">/</span><span class="wb-cur">${title}</span>`
        : '工作台<span class="wb-sep" aria-hidden="true">/</span><span class="wb-desktop-label">今天</span>';
      $("#wb-meta").textContent = m ? [
        ...(m.kind === "extension" ? [m.ext_view?.name, m.ext_view?.machine] : [host(m.url), m.embed === "iframe" ? "嵌入" : "新标签打开"]),
        ...(m.hub_login ? ["hub 保管登录"] : []),
        ...(m.kind === "web" || canRead(m) ? ["给 Agent：" + share[m.share]] : []),
        ...(m.sensitive ? ["敏感"] : []),
      ].filter(Boolean).join(" · ") : "";
      $("#wb-acts").innerHTML = m ? `
        ${m.kind === "web" ? action("data-wb-open", "在新标签页打开", "maximize-2") : ""}
        ${m.embed === "iframe" || m.kind === "extension" ? action("data-wb-reload", "刷新", "refresh-cw") : ""}
        ${m.feed || (canRead(m) && m.ext_view.state === "ready") ? action("data-wb-send", "发给 Collie", "send") : ""}
        ${m.kind === "web" || canRead(m) ? `<button type="button" class="btn small ghost wb-share" data-wb-edit="${esc(m.id)}" title="给 Agent：${share[m.share]}${m.sensitive ? " · 敏感" : ""}">给 Agent · ${share[m.share]}${m.sensitive ? " · 敏感" : ""}</button>` : ""}
        ${edit(m)}`
        : ready ? `${cur === "_/modules" ? '<a class="icon-btn wb-mobile-settings" href="#/wb/_/settings" aria-label="工作台设置" title="工作台设置">' + ico("settings-2") + "</a>" : ""}
          <button type="button" class="btn small ghost" data-wb-add>${ico("plus")}添加网页</button>` : "";
    }

    function update(cfg, cur, m) {
      $("#v-wb").classList.toggle("wb-on-page", !pages[cur]);
      $("#v-wb").classList.toggle("wb-settings", cur === "_/settings");
      $("[data-wb-switch]").disabled = !cfg;
      $("#wb-nav").innerHTML = navHTML(cfg, cur);
      $("#wb-side-foot").innerHTML = routeLink("#/wb/_/settings", "设置", "settings-2", cur === "_/settings");
      $("#wb-tabs").innerHTML = routeLink(homePath, "今天", "sun", cur === "", "data-wb-home") +
        routeLink("#/auto", "收件箱", "inbox", false, 'data-wb-link="auto:inbox"') +
        routeLink(modulesPath, "模块", "layout-dashboard", cur === "_/modules" || cur === "_/settings") +
        routeLink("#/collie", "Collie", "bot", false);
      head(m, cur, !!cfg);
    }

    return { update, pickerHTML, pageHTML };
  }

  window.collieWorkbenchShell = { pages, shell };
})();
