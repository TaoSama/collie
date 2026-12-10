collieApp.register(function* (shared) {
  "use strict";
  yield {
    get kbOn() { return kbOn; },
    get openKB() { return openKB; },
    get openEntryDetail() { return openEntryDetail; },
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
    { id: "trash", key: "kb.tabTrash", zh: "回收站", icon: "trash-2" },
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

  function errorView(title, desc, retryLabel, onRetry) {
    return `<div class="kb-empty kb-error" role="alert"><span class="kb-empty-ico">${ico("circle-alert")}</span>
      <h3>${esc(title)}</h3><p class="muted">${esc(desc)}</p>
      ${onRetry ? `<button type="button" class="btn small" data-kb-retry-view>${esc(retryLabel)}</button>` : ""}</div>`;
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
    let counts = {};
    let overviewError = null;
    try {
      counts = (await loadOverview()) || {};
    } catch (err) {
      overviewError = err;
    }
    const stats = [
      [tt("kb.countProjects", "项目"), counts.projects ?? 0],
      [tt("kb.countTopics", "知识点"), counts.topics ?? 0],
      [tt("kb.countFading", "久未用"), counts.fading ?? 0],
    ].map(([label, n]) => `<span class="kb-stat"><b>${esc(String(n))}</b>${esc(label)}</span>`).join("");

    let entries = [];
    let entriesError = null;
    try {
      const data = await (0, shared.api)("/api/kb/entries");
      entries = data.entries || [];
    } catch (err) {
      entriesError = err;
    }
    if (entriesError) {
      return `<div class="kb-library"><div class="kb-stats">${stats}</div>
        ${errorView(tt("kb.loadFailedTitle", "加载失败"), entriesError.message, tt("kb.retry", "重试"), true)}</div>`;
    }
    if (!entries.length) {
      return `<div class="kb-library">
        <div class="kb-stats">${stats}<span class="spacer"></span><span class="muted">${esc(tt("kb.lastRun", "上次整理"))}${esc(tt("kb.colon", ": "))}—</span></div>
        ${emptyState("library", tt("kb.emptyTitle", "还没有档案"), tt("kb.emptyDesc", "开启后，符合规则的聊天和文档会在这里沉淀。"))}
      </div>`;
    }
    const rows = entries.map((o) => `<button type="button" class="kb-row" data-kb-open="${esc(o.object_id)}">
      <span class="kb-row-kind">${esc(o.kind)}</span>
      <span class="kb-row-title">${esc(o.title || o.object_id)}</span>
      ${o.private ? `<span class="kb-row-flag">${esc(tt("kb.privateOnly", "仅自己"))}</span>` : ""}
      ${o.status === "fading" ? `<span class="kb-row-flag muted">${esc(tt("kb.staleFlag", "久未用"))}</span>` : ""}
    </button>`).join("");
    const overviewNote = overviewError
      ? `<button type="button" class="btn small" data-kb-retry-view>${esc(tt("kb.retry", "重试"))}</button>`
      : `<span class="muted">${esc(tt("kb.lastRun", "上次整理"))}${esc(tt("kb.colon", ": "))}—</span>`;
    return `<div class="kb-library">
      <div class="kb-stats">${stats}<span class="spacer"></span>${overviewNote}</div>
      <div class="kb-split"><div class="kb-list">${rows}</div><div class="kb-detail" id="kb-entry-detail">
        <p class="muted">${esc(tt("kb.detailPlaceholder", "选择左侧条目查看来源与关联"))}</p></div></div>
    </div>`;
  }

  async function openEntryDetail(id) {
    const host = shared.$("#kb-entry-detail");
    if (!host) return;
    try {
      const data = await (0, shared.api)("/api/kb/entries/" + encodeURIComponent(id));
      const e = data.entry || {};
      const prov = (data.provenance || []).map((p) => `<li>${esc(p.source)} · ${esc(p.ref)}</li>`).join("");
      const rawKinds = e.kind === "chat" || e.kind === "doc";
      const promote = rawKinds ? `<div class="kb-detail-actions">
        <span class="muted">${esc(tt("kb.promoteTitle", "提炼为"))}</span>
        <button type="button" class="btn small" data-kb-promote="${esc(e.object_id)}" data-kb-promote-kind="topic">${esc(tt("kb.promoteTopic", "知识主题"))}</button>
        <button type="button" class="btn small" data-kb-promote="${esc(e.object_id)}" data-kb-promote-kind="project">${esc(tt("kb.promoteProject", "项目"))}</button>
        <button type="button" class="btn small" data-kb-promote="${esc(e.object_id)}" data-kb-promote-kind="person">${esc(tt("kb.promotePerson", "人物"))}</button>
      </div>` : "";
      // Raw material is forced private and can never be exposed; only derived
      // objects get the visibility switch that drives the sanitized index.
      const visibility = !rawKinds ? `<div class="kb-detail-actions">
        <button type="button" class="btn small" data-kb-visibility="${esc(e.object_id)}" data-kb-private="${e.private ? "false" : "true"}">
          ${esc(e.private ? tt("kb.makePublic", "公开到索引") : tt("kb.makePrivate", "设为仅自己"))}
        </button>
      </div>` : "";
      host.innerHTML = `<h4>${esc(e.title || e.object_id)}</h4>
        <p class="muted">${esc(e.kind)} · rev ${esc(String(e.revision))}</p>
        <ul class="kb-prov">${prov || `<li>${esc(tt("kb.noSources", "暂无来源"))}</li>`}</ul>
        ${promote}${visibility}`;
    } catch (err) {
      host.textContent = err.message;
    }
  }

  async function renderMap() {
    let nodes = [], tree = {};
    try {
      // The tree endpoint returns one bounded snapshot: adjacency plus every
      // node in it, so a parent outside the list window can never go missing.
      const data = await (0, shared.api)("/api/kb/tree");
      nodes = data.nodes || [];
      tree = data.tree || {};
    } catch (err) {
      return errorView(tt("kb.loadFailedTitle", "加载失败"), err.message, tt("kb.retry", "重试"), true);
    }
    if (!nodes.length) {
      return emptyState("network", tt("kb.tabMap", "导图"), tt("kb.mapEmpty", "还没有可展开的项目或知识主题。"));
    }
    const byID = new Map(nodes.map((o) => [o.id, o]));
    const renderNode = (id, depth) => {
      const o = byID.get(id) || { title: id, kind: "" };
      const children = tree[id] || [];
      return `<div class="kb-tree-node" style="padding-left:${depth * 18}px">
        <span class="kb-tree-label">${ico(o.kind === "project" ? "library" : "network")}<b>${esc(o.title || id)}</b></span>
        ${children.map((c) => renderNode(c, depth + 1)).join("")}</div>`;
    };
    const childIDs = new Set(Object.values(tree).flat());
    // A node is a root when nothing points at it, or when its parent lives
    // outside this visible snapshot (e.g. the parent was trashed). Hiding the
    // latter would silently swallow whole subtrees.
    const roots = nodes
      .filter((o) => !o.parent_id || !childIDs.has(o.id) || !byID.has(o.parent_id))
      .map((o) => o.id);
    return `<div class="kb-map">${roots.map((id) => renderNode(id, 0)).join("")}</div>`;
  }

  async function renderTrash() {
    let items = [];
    try {
      const data = await (0, shared.api)("/api/kb/trash");
      items = data.entries || [];
    } catch (err) {
      return errorView(tt("kb.loadFailedTitle", "加载失败"), err.message, tt("kb.retry", "重试"), true);
    }
    if (!items.length) {
      return emptyState("trash-2", tt("kb.trashEmptyTitle", "回收站是空的"), tt("kb.trashEmptyDesc", "被移除的档案会先留在这里，可随时恢复。"));
    }
    const rows = items.map((o) => `<div class="kb-row kb-trash-row">
      <span class="kb-row-kind">${esc(o.kind)}</span>
      <span class="kb-row-title">${esc(o.title || o.object_id)}</span>
      <button type="button" class="btn small" data-kb-restore="${esc(o.object_id)}">${esc(tt("kb.restore", "恢复"))}</button>
    </div>`).join("");
    return `<div class="kb-trash">
      <p class="muted kb-trash-hint">${esc(tt("kb.trashHint", "恢复操作会把档案重新放回档案列表。"))}</p>
      <div class="kb-list">${rows}</div></div>`;
  }

  async function restoreEntry(id) {
    await (0, shared.api)("/api/kb/trash/restore", { body: { object_id: id } });
    shared.toast?.(tt("kb.restored", "已恢复"));
    if (shared.view === "kb") void openKB("trash");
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
    try {
      if (tab === "map") body.innerHTML = await renderMap();
      else if (tab === "trash") body.innerHTML = await renderTrash();
      else if (tab === "rules") body.innerHTML = await shared.renderKBRules();
      else body.innerHTML = await renderLibrary();
    } catch (err) {
      // A 409 means the engine switched state; the frame watcher bounces the
      // view. Other failures render an inline retry card instead of a blank page.
      body.innerHTML = errorView(tt("kb.loadFailedTitle", "加载失败"), err.message, tt("kb.retry", "重试"), true);
    }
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

  // persistKBSettings posts the card state and keeps the version stamp in sync.
  async function persistKBSettings(section) {
    const button = section?.querySelector("#kb-switch");
    if (!button) throw new Error("missing kb switch");
    const enabled = button.getAttribute("aria-checked") === "true";
    const payload = {
      enabled,
      version: Number(button.dataset.version) || 0,
      auto_fade: section.querySelector("#kb-auto-fade")?.checked !== false,
    };
    const data = await (0, shared.api)("/api/super/kb/settings", { body: payload });
    button.dataset.saved = String(data.settings.enabled);
    button.dataset.version = String(data.settings.version);
    return data;
  }

  async function saveKBSettingsCard(section) {
    try {
      await persistKBSettings(section);
      return true;
    } catch (err) {
      if (err.status === 409) {
        shared.invalidateSuperSettings?.();
        shared.loadAuto?.();
      }
      throw err;
    }
  }

  document.addEventListener("click", async (event) => {
    const button = event.target.closest("button");
    if (!button) return;
    if (button.id === "kb-switch") {
      const next = button.getAttribute("aria-checked") !== "true";
      const section = button.closest("section");
      const previous = button.getAttribute("aria-checked");
      button.setAttribute("aria-checked", String(next));
      section?.querySelector(".kb-set-toggles")?.toggleAttribute("hidden", !next);
      button.disabled = true;
      try {
        await persistKBSettings(section);
        shared.toast?.(next ? tt("kb.statusOn", "运行中") : tt("kb.statusOff", "已关闭"));
      } catch (err) {
        // Roll the switch back so the visible control never lies about state.
        button.setAttribute("aria-checked", previous);
        section?.querySelector(".kb-set-toggles")?.toggleAttribute("hidden", previous !== "true");
        shared.toast?.(err.message, "attn");
        if (err.status === 409) shared.invalidateSuperSettings?.(), shared.loadAuto?.();
      } finally {
        button.disabled = false;
      }
    } else if (button.id === "kb-retry") {
      event.preventDefault();
      button.disabled = true;
      try {
        await (0, shared.api)("/api/super/kb/retry", { body: {} });
        shared.toast?.(tt("kb.statusStarting", "启动中"));
        shared.invalidateSuperSettings?.();
        shared.loadAuto?.();
      } catch (err) {
        shared.toast?.(err.message, "attn");
        button.disabled = false;
      }
    } else if (button.dataset.kbOpen) {
      event.preventDefault();
      void openEntryDetail(button.dataset.kbOpen);
    } else if (button.dataset.kbRestore) {
      event.preventDefault();
      const id = button.dataset.kbRestore;
      const confirmed = shared.ask
        ? await shared.ask({ title: tt("kb.restoreConfirm", "确认恢复这个档案？"), ok: tt("kb.restore", "恢复") })
        : window.confirm(tt("kb.restoreConfirm", "确认恢复这个档案？"));
      if (!confirmed) return;
      button.disabled = true;
      try {
        await restoreEntry(id);
      } catch (err) {
        shared.toast?.(err.message, "attn");
        button.disabled = false;
      }
    } else if (button.dataset.kbRetryView) {
      event.preventDefault();
      if (shared.view === "kb") void openKB(location.hash.replace("#/kb/", "") || "");
    } else if (button.dataset.kbPromote) {
      event.preventDefault();
      const sourceID = button.dataset.kbPromote;
      button.disabled = true;
      try {
        const data = await (0, shared.api)("/api/kb/entries/promote", {
          body: { object_id: sourceID, kind: button.dataset.kbPromoteKind, title: "" },
        });
        shared.toast?.(tt("kb.promoted", "已生成派生档案"));
        // Re-render the library so the new entry and the overview counts
        // update immediately, then open the freshly created derived object
        // instead of staying on the raw source detail.
        await openKB("");
        if (data?.entry?.object_id) await openEntryDetail(data.entry.object_id);
      } catch (err) {
        shared.toast?.(err.message, "attn");
        button.disabled = false;
      }
    } else if (button.dataset.kbVisibility) {
      event.preventDefault();
      const objectID = button.dataset.kbVisibility;
      button.disabled = true;
      try {
        await (0, shared.api)("/api/kb/entries/private", {
          body: { object_id: objectID, private: button.dataset.kbPrivate === "true" },
        });
        shared.toast?.(tt("kb.saved", "已保存"));
        // The list row's Private flag must track the visibility change, then
        // the detail reopens with the new toggle state.
        await openKB("");
        await openEntryDetail(objectID);
      } catch (err) {
        shared.toast?.(err.message, "attn");
        button.disabled = false;
      }
    }
  });

  // The sub-toggles save immediately so a preference changed while the engine
  // is already on is persisted without touching the main switch.
  document.addEventListener("change", async (event) => {
    const input = event.target.closest?.("#kb-auto-fade");
    if (!input) return;
    const section = input.closest("section");
    const original = !input.checked;
    try {
      await persistKBSettings(section);
      shared.toast?.(tt("kb.saved", "已保存"));
    } catch (err) {
      input.checked = original;
      shared.toast?.(err.message, "attn");
      if (err.status === 409) shared.invalidateSuperSettings?.(), shared.loadAuto?.();
    }
  });
});
