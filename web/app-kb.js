collieApp.register(function* (shared) {
  "use strict";
  yield {
    get kbOn() { return kbOn; },
    get openKB() { return openKB; },
    get applyKB() { return applyKB; },
    get kbState() { return state; },
    get kbAPI() { return api; },
    get kbHelpers() { return helpers; },
    get kbNavigate() { return kbNavigate; },
    get kbSettingsCardHTML() { return kbSettingsCardHTML; },
    get saveKBSettingsCard() { return saveKBSettingsCard; },
    get loadKBSettingsCard() { return loadKBSettingsCard; },
    get hydrateKBSettings() { return hydrateKBSettings; },
  };

  const { esc } = shared;
  const tt = (key, fallback, vars) => globalThis.CollieI18n?.t(key, vars, fallback) ?? fallback;

  // Strict gate: only the explicit true from the server frame reveals the tab.
  // Starting/error/stopping/undefined all stay hidden.
  function kbOn() {
    return shared.sup?.kb === true;
  }

  function kbStatus() {
    return shared.sup?.kb_status || "off";
  }

  const state = {
    entries: [],
    entriesLoaded: false,
    detail: new Map(),
    selectedId: "",
    // Set by cross-surface jumps (map → library): the id must survive even
    // when it is outside the currently loaded entry window or kind filter.
    explicitSelect: "",
    mobileDetail: false,
    view: "list", // list | map
    query: "",
    kindFilter: "all",
    scope: "all", // all | public
    search: { seq: 0, results: null, loading: false },
    trash: [],
    map: { mode: "topics", zoom: 1, selected: "root", collapsed: new Set(), sheet: false, snapshot: null },
    settingsData: undefined,
  };

  const api = {
    async get(path) {
      return (0, shared.api)(path);
    },
    async post(path, body) {
      return (0, shared.api)(path, { body });
    },
    overview() { return this.get("/api/kb/overview"); },
    entries(kind) {
      const q = kind && kind !== "all" ? "?kind=" + encodeURIComponent(kind) : "";
      return this.get("/api/kb/entries" + q);
    },
    detail(id) { return this.get("/api/kb/entries/" + encodeURIComponent(id)); },
    summary(id) { return this.get("/api/kb/entries/" + encodeURIComponent(id) + "/summary"); },
    search(query, kind, scope) {
      const params = new URLSearchParams({ q: query });
      if (kind && kind !== "all") params.set("kind", kind);
      if (scope === "public") params.set("scope", "public");
      return this.get("/api/kb/search?" + params.toString());
    },
    trash() { return this.get("/api/kb/trash"); },
    moveToTrash(id) { return this.post("/api/kb/trash", { object_id: id }); },
    restore(id) { return this.post("/api/kb/trash/restore", { object_id: id }); },
    promote(objectID, kind, title) { return this.post("/api/kb/entries/promote", { object_id: objectID, kind, title }); },
    setPrivate(objectID, privateFlag) { return this.post("/api/kb/entries/private", { object_id: objectID, private: privateFlag }); },
    excludeLink(fromID, toID, relation) { return this.post("/api/kb/links/exclude", { from_id: fromID, to_id: toID, relation }); },
    reallowLink(fromID, toID, relation) { return this.post("/api/kb/links/reallow", { from_id: fromID, to_id: toID, relation }); },
    setParent(objectID, parentID) { return this.post("/api/kb/projects/parent", { object_id: objectID, parent_id: parentID }); },
    tree() { return this.get("/api/kb/tree"); },
    settings() { return this.get("/api/super/kb/settings"); },
    saveSettings(body) { return this.post("/api/super/kb/settings", body); },
    retry() { return this.post("/api/super/kb/retry", {}); },
    rules() { return this.get("/api/super/kb/rules"); },
    saveRules(version, rules) { return this.post("/api/super/kb/rules", { version, kb_rules: rules }); },
  };

  const KIND_META = {
    project: { key: "kb.kindProject", zh: "项目", icon: "folder", raw: false },
    topic: { key: "kb.kindTopic", zh: "主题", icon: "lightbulb", raw: false },
    chat: { key: "kb.kindChat", zh: "聊天", icon: "message-square-text", raw: true },
    doc: { key: "kb.kindDoc", zh: "文档", icon: "file-text", raw: true },
    person: { key: "kb.kindPerson", zh: "人物", icon: "user", raw: false },
  };
  const KIND_ORDER = ["project", "topic", "chat", "doc", "person"];

  function kindLabel(kind) {
    const meta = KIND_META[kind];
    return meta ? tt(meta.key, meta.zh) : kind;
  }

  function isRawKind(kind) {
    return !!KIND_META[kind]?.raw;
  }

  // Human-readable channel names for internal ext:<channel> source ids.
  const SOURCE_CHANNELS = {
    "ext:larkx": ["kb.sourceLarkx", "飞书"],
    "ext:wechat": ["kb.sourceWechat", "微信"],
  };
  function sourceLabel(source) {
    const hit = SOURCE_CHANNELS[source];
    if (hit) return tt(hit[0], hit[1]);
    if (source?.startsWith("ext:")) return tt("kb.sourceExt", "扩展");
    return source || "";
  }
  // Mirror of the backend kbSafeID over source/ref so a provenance row can be
  // matched to the ingested raw entry when it is inside the loaded window.
  // Best effort: long/non-ASCII ids may hash on the server and stay unmatched.
  function sourceObjectID(source, ref) {
    if (!source || !ref) return "";
    const out = (source + "-" + ref).replace(/[^a-zA-Z0-9-_]/g, (ch) =>
      ch === " " || ch === "/" || ch === ":" || ch === "." ? "-" : "").replace(/^[-_]+|[-_]+$/g, "");
    return out;
  }

  // Lightweight mirror of kbSafeID's common case (no length/hash branch): raw
  // protocol ids are normally short safe tokens, so equality is enough to tell
  // a bare ref title apart from a human display name.
  function safeIDLite(raw) {
    return String(raw ?? "").trim().replace(/[^a-zA-Z0-9-_]/g, (ch) =>
      ch === " " || ch === "/" || ch === ":" || ch === "." ? "-" : "").replace(/^[-_]+|[-_]+$/g, "");
  }
  function pathRefSegment(entry) {
    const m = /^(?:chats|docs)\/[^/]+\/([^/]+)\//.exec(entry?.path || "");
    return m ? m[1] : "";
  }
  // Raw chat/doc objects historically used the protocol ref as their title.
  // Detect that shape from the materialized path so the UI can substitute a
  // readable label instead of echoing the internal id.
  function isBareProtocolTitle(entry) {
    if (!entry || !isRawKind(entry.kind) || !entry.title) return false;
    const seg = pathRefSegment(entry);
    if (!seg) return false;
    return entry.title === seg || safeIDLite(entry.title) === seg;
  }
  // Human-readable title for any surface. A bare protocol id on a raw entry is
  // replaced by the channel (when provenance is available) plus its kind; new
  // ingest writes the real conversation name, which passes through unchanged.
  function entryDisplayTitle(entry, provenance = []) {
    if (!entry) return "";
    if (isBareProtocolTitle(entry)) {
      const src = provenance.find((p) => p.source);
      const channel = src ? sourceLabel(src.source) : "";
      const kind = kindLabel(entry.kind);
      return channel ? channel + " · " + kind : kind;
    }
    return entry.title || entry.object_id || "";
  }

  // Search hits carry the indexed meta ("ext:channel · ref") in `source`
  // instead of an object path, so adapt them through the same readable-name
  // rules: a raw hit whose title still equals its protocol ref is replaced by
  // "channel · kind", and the source line keeps the channel name only.
  function searchHitDisplay(hit) {
    if (!hit) return { title: "", source: "" };
    const meta = String(hit.source || "");
    const sep = meta.indexOf(" · ");
    const rawSource = sep >= 0 ? meta.slice(0, sep) : "";
    const ref = sep >= 0 ? meta.slice(sep + 3) : "";
    const channel = rawSource ? sourceLabel(rawSource) : "";
    const kind = kindLabel(hit.kind);
    let title = hit.title || hit.id || "";
    const bare = isRawKind(hit.kind) && ref &&
      (title === ref || safeIDLite(title) === safeIDLite(ref));
    if (bare) title = channel ? channel + " · " + kind : kind;
    return { title, source: channel || kind };
  }

  function highlight(text, q) {
    const safe = esc(text ?? "");
    const words = q?.trim().split(/\s+/).filter(Boolean).map((w) =>
      w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
    if (!words?.length) return safe;
    return safe.replace(new RegExp("(" + words.join("|") + ")", "gi"), '<mark class="inbox-hl">$1</mark>');
  }

  // Pinned objects form the 重点 group; fading objects fold into 久未用.
  function groupEntries(entries) {
    const pinned = [], active = [], fading = [];
    for (const e of entries) {
      if (e.status === "fading") fading.push(e);
      else if (e.pinned) pinned.push(e);
      else active.push(e);
    }
    return { pinned, active, fading };
  }

  function kbAgo(unixSec) {
    if (!unixSec) return "";
    const diff = Date.now() / 1000 - unixSec;
    if (diff < 60) return tt("kb.updatedJustNow", "刚刚");
    if (diff < 3600) return Math.round(diff / 60) + " min";
    if (diff < 86400) return Math.round(diff / 3600) + " h";
    if (diff < 86400 * 7) return Math.round(diff / 86400) + " d";
    const d = new Date(unixSec * 1000);
    return (d.getMonth() + 1) + "-" + String(d.getDate()).padStart(2, "0");
  }

  let markdownRenderer = null;
  function renderMarkdown(text) {
    if (!text) return "";
    try {
      markdownRenderer ||= window.collieMarkdown?.createRenderer?.({ externalContent: false, detectCodeLang: () => null });
      if (markdownRenderer) return markdownRenderer(text);
    } catch (err) { /* fall through to preformatted */ }
    return "<p>" + esc(text).replace(/\n{2,}/g, "</p><p>").replace(/\n/g, "<br>") + "</p>";
  }

  function openSheet(id, innerHTML) {
    closeSheet();
    const dlg = document.createElement("dialog");
    dlg.className = "sheet kb-dialog";
    dlg.id = id;
    dlg.innerHTML = innerHTML;
    document.body.append(dlg);
    dlg.showModal();
    dlg.addEventListener("close", () => dlg.remove(), { once: true });
    globalThis.CollieI18n?.applyDOM(dlg);
    return dlg;
  }

  function closeSheet() {
    document.querySelectorAll("dialog.kb-dialog[open]").forEach((d) => d.close());
  }

  function hashWantsMap() {
    return /^#\/auto\/kb\/map\b/.test(location.hash);
  }

  // Internal KB navigation uses replaceState (no hashchange event), so moves
  // must redraw explicitly. popstate (browser back/forward) is the only case
  // the hash changes underneath us, and it also needs a redraw when the
  // list/map mode flips.
  async function kbNavigate(hash) {
    shared.replaceHash?.(hash);
    await openKB();
  }
  function onKBHistory() {
    if (shared.view !== "auto" || shared.autoTab !== "kb" || !kbOn()) return;
    const wantsMap = hashWantsMap();
    if ((wantsMap ? "map" : "list") !== state.view) void openKB();
  }
  addEventListener("popstate", onKBHistory);
  addEventListener("hashchange", onKBHistory);

  // openKB is the single entry point used by the automation tab machinery.
  // The KB tab owns its data; the generic auto cache never calls /api/super/kb.
  // It only runs on tab entry and route changes (the KB tab starts no poll
  // timer), so a full render is cheap and never fights in-tab interactions.
  async function openKB() {
    const body = shared.$("#auto-body");
    if (!body || !kbOn()) return;
    body.classList.add("kb-full");
    const wantMap = hashWantsMap();
    state.view = wantMap ? "map" : "list";
    try {
      if (state.view === "map") await (0, shared.renderKBMap)();
      else await (0, shared.renderKBLibrary)();
    } catch (err) {
      body.innerHTML = `<div class="kb-empty"><div class="kb-empty-ico">${shared.ico("circle-alert")}</div>
        <h3>${esc(tt("kb.loadFailedTitle", "加载失败"))}</h3><p>${esc(err.message)}</p>
        <button type="button" class="btn small primary" data-kb-reload>${esc(tt("kb.retry", "重试"))}</button></div>`;
      body.querySelector("[data-kb-reload]")?.addEventListener("click", () => void openKB());
    }
    globalThis.CollieI18n?.applyDOM(body);
  }

  // Per-frame gate: show the conditional tab only while the engine is on, and
  // fall back to the inbox if the switch flips while the tab is open.
  function applyKB() {
    const btn = shared.$("#auto-tab-kb");
    if (btn) btn.hidden = !kbOn();
    if (!kbOn() && shared.autoTab === "kb") {
      shared.autoTab = "inbox";
      shared.store?.set("autoTab", "inbox");
      const body = shared.$("#auto-body");
      if (body) body.classList.remove("kb-full");
      if (shared.view === "auto") {
        location.hash = "#/auto";
        shared.openAuto?.();
      }
    }
  }

  // ---- experiment settings card (automation → settings) ----
  let settingsReq;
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

  function kbSettingsCardHTML(data) {
    state.settingsData = data;
    const settings = data?.settings || {};
    const enabled = settings.enabled === true;
    const meta = statusMeta(data?.status || "off");
    return `<section class="card set-sec" id="kb-settings-card" aria-labelledby="kb-settings-title">
      <header><div>
        <h4 id="kb-settings-title">${shared.ico("library")}${esc(tt("kb.experimentTitle", "知识库"))}</h4>
        <p>${esc(tt("kb.experimentDesc", "开启后，Collie 按规则从聊天和文档中沉淀档案。"))}</p>
      </div>
      <button type="button" id="kb-switch" class="switch" role="switch"
        aria-checked="${enabled}" data-saved="${enabled}" data-version="${Number(settings.version) || 0}"
        aria-labelledby="kb-settings-title"></button></header>
      <div class="kb-set-status">
        <span class="pill ${meta.tone}">${esc(meta.text)}</span>
        ${data?.status === "error" ? `<button type="button" class="btn small" id="kb-retry">${esc(tt("kb.retry", "重试"))}</button>` : ""}
        ${data?.status_error ? `<small class="kb-set-err">${esc(data.status_error)}</small>` : ""}
        ${data?.status === "on" ? `<button type="button" class="btn ghost small" id="kb-open-tab">${esc(tt("kb.openKb", "打开知识库"))}</button>
          <button type="button" class="btn ghost small" id="kb-open-map">${esc(tt("kb.openMapShort", "打开知识导图"))}</button>` : ""}
      </div>
      <div class="set-row" id="kb-fade-row" ${enabled ? "" : "hidden"}>
        <div class="set-row-info">
          <div class="set-row-title">${esc(tt("kb.autoFade", "自动淡出久未用条目"))}</div>
          <div class="set-row-desc">${esc(tt("kb.autoFadeDesc", "超过 60 天未被检索或引用的档案自动收纳进「久未用」折叠区。"))}</div>
        </div>
        <button type="button" id="kb-auto-fade" class="switch" role="switch" aria-checked="${settings.auto_fade !== false}"
          aria-label="${esc(tt("kb.autoFade", "自动淡出久未用条目"))}"></button>
      </div></section>`;
  }

  function loadKBSettingsCard() {
    if (settingsReq) return settingsReq;
    settingsReq = api.settings().finally(() => { settingsReq = null; });
    return settingsReq;
  }

  async function hydrateKBSettings() {
    const mount = shared.$("#kb-settings-mount");
    if (mount) {
      try {
        const data = await loadKBSettingsCard();
        if (mount.isConnected) mount.innerHTML = kbSettingsCardHTML(data);
      } catch (err) {
        if (err.status !== 401) mount.innerHTML = kbSettingsCardHTML(undefined);
      }
    }
    const rulesMount = shared.$("#kb-rules-mount");
    if (rulesMount) await shared.hydrateKBRules?.(rulesMount);
  }

  // Settings card interactions live outside the KB tab, so they use their own
  // document-level delegation guarded by the card mount.
  let settingsDelegated = false;
  function bindSettingsCard() {
    if (settingsDelegated) return;
    settingsDelegated = true;
    document.addEventListener("click", async (ev) => {
      const card = ev.target.closest?.("#kb-settings-card");
      if (!card) return;
      const button = ev.target.closest("button");
      if (!button) return;
      if (button.id === "kb-switch") {
        const next = button.getAttribute("aria-checked") !== "true";
        const previous = button.getAttribute("aria-checked");
        button.setAttribute("aria-checked", String(next));
        card.querySelector("#kb-fade-row")?.toggleAttribute("hidden", !next);
        button.disabled = true;
        try {
          await persistKBSettings(card);
          shared.toast?.(next ? tt("kb.statusOn", "运行中") : tt("kb.statusOff", "已关闭"));
          shared.invalidateSuperSettings?.();
          shared.loadAuto?.();
        } catch (err) {
          button.setAttribute("aria-checked", previous);
          card.querySelector("#kb-fade-row")?.toggleAttribute("hidden", previous !== "true");
          shared.toast?.(err.message, "attn");
          if (err.status === 409) shared.loadAuto?.();
        } finally {
          button.disabled = false;
        }
      } else if (button.id === "kb-retry") {
        button.disabled = true;
        try {
          await api.retry();
          shared.toast?.(tt("kb.statusStarting", "启动中"));
          shared.invalidateSuperSettings?.();
          shared.loadAuto?.();
        } catch (err) {
          shared.toast?.(err.message, "attn");
          button.disabled = false;
        }
      } else if (button.id === "kb-open-tab") {
        shared.autoTab = "kb";
        shared.store?.set("autoTab", "kb");
        shared.replaceHash?.("#/auto/kb");
        shared.openAuto?.();
      } else if (button.id === "kb-open-map") {
        shared.autoTab = "kb";
        shared.store?.set("autoTab", "kb");
        shared.replaceHash?.("#/auto/kb/map");
        shared.openAuto?.();
      }
    });
    document.addEventListener("click", async (ev) => {
      const button = ev.target.closest?.("#kb-auto-fade");
      if (!button) return;
      const card = button.closest("#kb-settings-card");
      const next = button.getAttribute("aria-checked") !== "true";
      button.setAttribute("aria-checked", String(next));
      try {
        await persistKBSettings(card);
        shared.toast?.(tt("kb.saved", "已保存"));
      } catch (err) {
        button.setAttribute("aria-checked", String(!next));
        shared.toast?.(err.message, "attn");
        if (err.status === 409) shared.loadAuto?.();
      }
    });
  }
  bindSettingsCard();

  async function persistKBSettings(section) {
    const button = section?.querySelector("#kb-switch");
    if (!button) throw new Error("missing kb switch");
    const enabled = button.getAttribute("aria-checked") === "true";
    const payload = {
      enabled,
      version: Number(button.dataset.version) || 0,
      auto_fade: section.querySelector("#kb-auto-fade")?.getAttribute("aria-checked") !== "false",
    };
    const data = await api.saveSettings(payload);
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

  const helpers = {
    tt, KIND_META, KIND_ORDER, kindLabel, isRawKind, highlight, groupEntries, kbAgo,
    renderMarkdown, openSheet, closeSheet, api, state, kbStatus, statusMeta,
    sourceLabel, sourceObjectID, isBareProtocolTitle, entryDisplayTitle, searchHitDisplay,
  };
});
