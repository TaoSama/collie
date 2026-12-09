collieApp.register(function* (shared) {
  "use strict";
  yield {
    get kbOn() { return kbOn; },
    get openKB() { return openKB; },
    get applyKB() { return applyKB; },
    get kbSettingsCardHTML() { return kbSettingsCardHTML; },
    get saveKBSettingsCard() { return saveKBSettingsCard; },
    get loadKBSettingsCard() { return loadKBSettingsCard; },
    get hydrateKBSettings() { return hydrateKBSettings; },
  };

  const { esc, ico } = shared;
  const tt = (key, fallback, vars) => globalThis.CollieI18n?.t(key, vars) ?? fallback;
  const kbTabs = [
    { id: "", key: "kb.tabLibrary", zh: "档案", icon: "library" },
    { id: "map", key: "kb.tabMap", zh: "导图", icon: "network" },
    { id: "review", key: "kb.tabReview", zh: "回顾", icon: "scroll-text" },
    { id: "rules", key: "kb.tabRules", zh: "规则", icon: "sliders-horizontal" },
  ];
  let settingsReq, rulesReq, overviewReq;
  let cardData;

  // Strict gate: only the explicit true from the server reveals the entry.
  // Starting/error/stopping/undefined all stay hidden.
  function kbOn() {
    return shared.sup?.kb === true;
  }

  function kbStatus() {
    return shared.sup?.kb_status || "off";
  }

  function statusMeta(status) {
    const map = {
      off: ["kb.statusOff", "已关闭", "off"],
      starting: ["kb.statusStarting", "启动中", "info"],
      on: ["kb.statusOn", "运行中", "ok"],
      error: ["kb.statusError", "出错", "bad"],
      stopping: ["kb.statusStopping", "关闭中", "info"],
    };
    const [key, zh, tone] = map[status] || map.off;
    return { text: tt(key, zh), tone };
  }

  function fetchJSON(path, req) {
    if (req && req._tracked) {
      const active = req._tracked;
      if (active) return active;
    }
    const request = (0, shared.api)(path).finally(() => {
      if (req && req._tracked === request) req._tracked = null;
    });
    if (req) req._tracked = request;
    return request;
  }

  async function loadOverview() {
    if (!kbOn()) return null;
    return fetchJSON("/api/kb/overview", { _tracked: overviewReq });
  }

  async function loadRules() {
    const data = await (0, shared.api)("/api/super/kb/rules");
    return data.kb_rules;
  }

  function emptyState(iconName, title, desc) {
    return `<div class="kb-empty"><span class="kb-empty-ico">${ico(iconName)}</span>
      <h3>${esc(title)}</h3><p class="muted">${esc(desc)}</p></div>`;
  }

  function headerHTML(tab) {
    const tabs = kbTabs.map((item) => {
      const active = item.id === tab ? " on" : "";
      const href = "#/kb" + (item.id ? "/" + item.id : "");
      return `<a class="kb-tab${active}" href="${href}">${ico(item.icon)}<span>${esc(tt(item.key, item.zh))}</span></a>`;
    }).join("");
    return `<header class="d-head">
      <button type="button" class="icon-btn back" data-i18n-aria="common.back" data-i18n-title="common.back" aria-label="返回" title="返回"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M15 18l-6-6 6-6"/></svg></button>
      <div class="d-title"><div class="d-name">${ico("library")}${esc(tt("kb.navTitle", "知识库"))}</div>
        <div class="d-meta muted" id="kb-status-line"></div></div>
    </header><div class="tabs kb-tabs">${tabs}</div>`;
  }

  async function renderStatusLine() {
    const line = shared.$("#kb-status-line");
    if (!line) return;
    const meta = statusMeta(kbStatus());
    line.innerHTML = `<span class="pill ${meta.tone}">${esc(meta.text)}</span>`;
  }

  async function renderLibrary() {
    const overview = await loadOverview();
    const counts = overview || {};
    const stats = [
      [tt("kb.countProjects", "项目"), counts.projects ?? 0],
      [tt("kb.countTopics", "知识点"), counts.topics ?? 0],
      [tt("kb.countFading", "久未用"), counts.fading ?? 0],
    ].map(([label, n]) => `<span class="kb-stat"><b>${esc(String(n))}</b>${esc(label)}</span>`).join("");
    return `<div class="kb-library">
      <div class="kb-stats">${stats}<span class="spacer"></span><span class="muted">${esc(tt("kb.lastRun", "上次整理"))}：—</span></div>
      ${emptyState("library", tt("kb.emptyTitle", "还没有档案"), tt("kb.emptyDesc", "开启后，符合规则的聊天和文档会在这里沉淀。"))}
    </div>`;
  }

  function renderMap() {
    return emptyState("network", tt("kb.tabMap", "导图"), tt("kb.mapEmpty", "还没有可展开的项目或知识主题。"));
  }

  function renderReview() {
    return emptyState("scroll-text", tt("kb.tabReview", "回顾"), tt("kb.reviewEmpty", "整理后的每日摘要和行动项会出现在这里。"));
  }

  async function openKB(id = "") {
    const root = shared.$("#v-kb");
    if (!root || !kbOn()) {
      if (location.hash.startsWith("#/kb")) location.hash = "#/collie";
      return;
    }
    const tab = kbTabs.some((item) => item.id === id) ? id : "";
    root.innerHTML = headerHTML(tab) + `<div class="auto-body kb-body" id="kb-body"></div>`;
    const body = shared.$("#kb-body");
    void renderStatusLine();
    if (tab === "map") body.innerHTML = renderMap();
    else if (tab === "review") body.innerHTML = renderReview();
    else if (tab === "rules") body.innerHTML = await shared.renderKBRules();
    else body.innerHTML = await renderLibrary();
    globalThis.CollieI18n?.applyDOM(root);
  }

  // Per-frame gate: hide the nav entry the moment the server frame flips off,
  // and bounce a still-open KB view back to the main chat.
  function applyKB() {
    const nav = shared.$("#nav-kb");
    if (nav) nav.hidden = !kbOn();
    if (!kbOn() && shared.view === "kb") location.hash = "#/collie";
  }

  // ---- experiment settings card (automation → settings) ----
  function kbSettingsCardHTML(data) {
    cardData = data;
    const settings = data?.settings || {};
    const enabled = settings.enabled === true;
    const meta = statusMeta(data?.status || "off");
    return `<section class="card set-sec" id="kb-settings-card" aria-labelledby="kb-settings-title">
      <header><h4 id="kb-settings-title">${ico("library")}${esc(tt("kb.experimentTitle", "知识库"))}</h4></header>
      <div class="leader-set-switch"><span id="kb-switch-label">${esc(tt("kb.experimentTitle", "知识库"))}</span>
        <button type="button" id="kb-switch" class="switch" role="switch"
          aria-checked="${enabled}" data-saved="${enabled}" data-version="${Number(settings.version) || 0}"
          aria-labelledby="kb-switch-label"></button></div>
      <p class="muted kb-set-desc">${esc(tt("kb.experimentDesc", "关闭时不读取新内容、不整理、不调用模型；已有档案保留。"))}</p>
      <div class="kb-set-status" id="kb-set-status"><span class="pill ${meta.tone}">${esc(meta.text)}</span>
        ${data?.status === "error" ? `<button type="button" class="btn small" id="kb-retry">${esc(tt("kb.retry", "重试"))}</button>` : ""}
        ${data?.status_error ? `<small class="kb-set-err">${esc(data.status_error)}</small>` : ""}</div>
      <div class="kb-set-toggles" ${enabled ? "" : "hidden"}>
        <label class="check"><input type="checkbox" id="kb-auto-topics" ${settings.auto_topics !== false ? "checked" : ""}> ${esc(tt("kb.autoTopics", "自动提炼知识主题"))}</label>
        <label class="check"><input type="checkbox" id="kb-auto-fade" ${settings.auto_fade !== false ? "checked" : ""}> ${esc(tt("kb.autoFade", "自动淡出久未用条目"))}</label>
      </div></section>`;
  }

  async function loadKBSettingsCard() {
    if (settingsReq) return settingsReq;
    settingsReq = (0, shared.api)("/api/super/kb/settings").finally(() => { settingsReq = null; });
    return settingsReq;
  }

  // hydrateKBSettings fills the automation-settings card with the independently
  // fetched experiment document; it never blocks the rest of the settings page.
  async function hydrateKBSettings() {
    const mount = shared.$("#kb-settings-mount");
    if (!mount) return;
    try {
      const data = await loadKBSettingsCard();
      if (mount.isConnected) mount.innerHTML = kbSettingsCardHTML(data);
    } catch (err) {
      if (err.status !== 401) mount.innerHTML = kbSettingsCardHTML(undefined);
    }
  }

  async function saveKBSettingsCard(section) {
    const button = section?.querySelector("#kb-switch");
    if (!button) return false;
    const enabled = button.getAttribute("aria-checked") === "true";
    const payload = {
      enabled,
      version: Number(button.dataset.version) || 0,
      auto_topics: section.querySelector("#kb-auto-topics")?.checked !== false,
      auto_fade: section.querySelector("#kb-auto-fade")?.checked !== false,
    };
    button.disabled = true;
    try {
      const data = await (0, shared.api)("/api/super/kb/settings", { body: payload });
      button.dataset.saved = String(data.settings.enabled);
      button.dataset.version = String(data.settings.version);
      return true;
    } catch (err) {
      if (err.status === 409) {
        shared.invalidateSuperSettings?.();
        shared.loadAuto?.();
      }
      throw err;
    } finally {
      button.disabled = false;
    }
  }

  document.addEventListener("click", async (event) => {
    const button = event.target.closest("button");
    if (!button) return;
    if (button.id === "kb-switch") {
      const next = button.getAttribute("aria-checked") !== "true";
      button.setAttribute("aria-checked", String(next));
      const section = button.closest("section");
      section?.querySelector(".kb-set-toggles")?.toggleAttribute("hidden", !next);
      try {
        await saveKBSettingsCard(section);
        shared.toast?.(next ? tt("kb.statusOn", "运行中") : tt("kb.statusOff", "已关闭"));
      } catch (err) {
        button.setAttribute("aria-checked", String(!next));
        shared.toast?.(err.message, "attn");
      }
    } else if (button.id === "kb-retry") {
      event.preventDefault();
      shared.toast?.(tt("kb.statusStarting", "启动中"));
    }
  });
});
