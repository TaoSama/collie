collieApp.register(function* (shared) {
  "use strict";
  yield {
    get sideQuery() { return sideQuery; },
    set sideQuery(value) { sideQuery = String(value ?? ""); },
    get queryTerms() { return queryTerms; },
    get highlightSide() { return highlightSide; },
    get rowMatchesQuery() { return rowMatchesQuery; },
    get projectLabelMatches() { return projectLabelMatches; },
    get projectLabelOf() { return projectLabelOf; },
    get rowProjectKey() { return rowProjectKey; },
    get isDerivedRow() { return isDerivedRow; },
    get projectPin() { return projectPin; },
    get projectArchived() { return projectArchived; },
    get toggleProjectPin() { return toggleProjectPin; },
    get toggleProjectArchive() { return toggleProjectArchive; },
    get restoreProject() { return restoreProject; },
    get clearArchivedProjects() { return clearArchivedProjects; },
    get archivedProjectKeys() { return archivedProjectKeys; },
    get markAllRead() { return markAllRead; },
    get derivedOpen() { return derivedOpen; },
    get setDerivedOpen() { return setDerivedOpen; },
    get initSidebarProjects() { return initSidebarProjects; },
  };

  // Project-level organization is this browser's view preference, like the
  // sidebar folds and kind filters; session marks stay owned by the hub.
  const PROJECT_PREFS_KEY = "sideProjects";
  const DERIVED_KEY = "sideDerivedOpen";
  let sideQuery = "";

  const t = (key, fallback, params) => globalThis.CollieI18n?.t(key, params, fallback) ?? fallback;
  const queryTerms = () => [...new Set(sideQuery.trim().toLowerCase().split(/\s+/).filter(Boolean))];

  // Escape first, then wrap the matched slices so user typing can't become HTML.
  function highlightSide(text) {
    const value = String(text ?? "");
    const terms = queryTerms();
    if (!terms.length) return (0, shared.esc)(value);
    const re = new RegExp("(" + terms.map(shared.reEsc).join("|") + ")", "gi");
    let out = "", pos = 0;
    for (const m of value.matchAll(re)) {
      if (m.index > pos) out += (0, shared.esc)(value.slice(pos, m.index));
      if (!m[0]) continue;
      out += `<mark class="side-mark">${(0, shared.esc)(m[0])}</mark>`;
      pos = m.index + m[0].length;
    }
    if (pos < value.length) out += (0, shared.esc)(value.slice(pos));
    return out;
  }

  const projectLabelOf = (row) => {
    const path = shared.repoOf(row.projectDir || row.cwd);
    return path ? (0, shared.base)(path) : t("side.grp.other", "其他");
  };
  const rowProjectKey = (row) => (row.machine || "") + "\n" + projectLabelOf(row);
  // A worktree session lives below its repository and folds under it.
  const isDerivedRow = (row) => {
    const cwd = String(row.cwd || "").replace(/\/+$/, "");
    return !!cwd && cwd !== shared.repoOf(cwd);
  };
  function rowMatchesQuery(row) {
    const terms = queryTerms();
    if (!terms.length) return true;
    const hay = [row.name, row.presentation?.sub, row.term, row.cwd, row.projectDir, row.session]
      .filter((v) => v != null).join(" ").toLowerCase();
    return terms.every((word) => hay.includes(word));
  }
  function projectLabelMatches(label) {
    const terms = queryTerms();
    if (!terms.length) return false;
    const text = String(label || "").toLowerCase();
    return terms.every((word) => text.includes(word));
  }

  const readPrefs = () => shared.store.get(PROJECT_PREFS_KEY, {}) || {};
  const writePrefs = (prefs) => shared.store.set(PROJECT_PREFS_KEY, prefs);
  const projectPref = (key) => readPrefs()[key] || {};
  const projectPin = (key) => !!projectPref(key).p;
  const projectArchived = (key) => !!projectPref(key).a;
  function mutatePref(key, patch) {
    const prefs = readPrefs();
    const merged = { ...prefs, [key]: { ...prefs[key], ...patch } };
    if (!merged[key].p && !merged[key].a) delete merged[key];
    writePrefs(merged);
  }
  const toggleProjectPin = (key) => mutatePref(key, { p: !projectPin(key) });
  const toggleProjectArchive = (key) => mutatePref(key, { a: !projectArchived(key) });
  const restoreProject = (key) => mutatePref(key, { a: false });
  function clearArchivedProjects() {
    // Drop the archive flag but keep unrelated flags such as a pin.
    const kept = {};
    for (const [key, pref] of Object.entries(readPrefs())) {
      if (pref.p) kept[key] = { p: true };
    }
    writePrefs(kept);
  }
  const archivedProjectKeys = () => Object.entries(readPrefs())
    .filter(([, pref]) => pref.a).map(([key]) => key);

  async function markAllRead() {
    const unread = (shared.sideAllRows || []).filter((r) => r.mark?.unread && r.key);
    if (!unread.length) {
      (0, shared.toast)(t("side.noUnread", "当前无未读会话"));
      return;
    }
    const keys = unread.map((r) => r.key);
    for (const key of keys) await shared.setMark(key, { unread: false });
    (0, shared.toast)(t("side.markedReadAll", `已将 ${keys.length} 个未读会话标为已读`, { n: keys.length }), "", {
      action: {
        label: t("ctx.undo", "撤销"),
        onClick: async () => {
          for (const key of keys) await shared.setMark(key, { unread: true });
        },
      },
    });
  }

  // Derived groups default to collapsed; only explicit opens are stored.
  const derivedOpen = (key) => !!(shared.store.get(DERIVED_KEY, {}) || {})[key];
  function setDerivedOpen(key, open) {
    const map = { ...(shared.store.get(DERIVED_KEY, {}) || {}) };
    if (open) map[key] = true; else delete map[key];
    shared.store.set(DERIVED_KEY, map);
  }

  function initSidebarProjects() {
    const input = (0, shared.$)("#side-search-input");
    const clearBtn = (0, shared.$)("#side-search-clear");
    const syncInput = () => {
      sideQuery = input.value;
      clearBtn.hidden = !sideQuery;
      (0, shared.renderSessions)();
    };
    input?.addEventListener("input", (event) => {
      if (event.isComposing) return;
      syncInput();
    });
    input?.addEventListener("compositionend", syncInput);
    clearBtn?.addEventListener("click", () => {
      sideQuery = "";
      input.value = "";
      clearBtn.hidden = true;
      input.focus({ preventScroll: true });
      (0, shared.renderSessions)();
    });

    const box = (0, shared.$)("#side-groups");
    const batchBtn = (0, shared.$)("#side-batch-read");
    batchBtn?.addEventListener("click", () => { markAllRead().catch((err) => (0, shared.toast)(err.message, "attn")); });
    if (!box) return;
    // Capture phase: project controls live inside a fold summary whose own
    // click handler on .side-scroll would otherwise toggle the group too.
    box.addEventListener("click", async (event) => {
      const pinBtn = event.target.closest("[data-proj-pin]");
      const archBtn = event.target.closest("[data-proj-archive]");
      const restoreBtn = event.target.closest("[data-proj-restore]");
      const clearAllBtn = event.target.closest("[data-clear-archived]");
      if (!pinBtn && !archBtn && !restoreBtn && !clearAllBtn) return;
      event.preventDefault();
      event.stopPropagation();
      if (pinBtn) {
        toggleProjectPin(pinBtn.dataset.projPin);
        (0, shared.renderSessions)();
        return;
      }
      if (archBtn) {
        const key = archBtn.dataset.projArchive;
        const archiving = !projectArchived(key);
        toggleProjectArchive(key);
        (0, shared.renderSessions)();
        if (archiving) {
          (0, shared.toast)(t("side.projectArchived", "已归档项目"), "", {
            action: {
              label: t("ctx.undo", "撤销"),
              onClick: () => { restoreProject(key); (0, shared.renderSessions)(); },
            },
          });
        }
        return;
      }
      if (restoreBtn) {
        restoreProject(restoreBtn.dataset.projRestore);
        (0, shared.renderSessions)();
        (0, shared.toast)(t("side.projectRestored", "已恢复项目"));
        return;
      }
      const ok = await shared.ask({
        title: t("side.clearArchivedTitle", "清空已归档项目？"),
        text: t("side.clearArchivedText", "只移除这些项目的归档标记，会话记录不会被删除。"),
        ok: t("side.clearArchivedOk", "清空"),
        warn: true,
      });
      if (!ok) return;
      clearArchivedProjects();
      (0, shared.renderSessions)();
    }, true);
    box.addEventListener("toggle", (event) => {
      const det = event.target.closest?.(".derived-group");
      if (!det || !box.contains(det)) return;
      setDerivedOpen(det.dataset.derived, det.open);
    });
  }

  initSidebarProjects();
});
