collieApp.register(function* (shared) {
  "use strict";
  yield {
    get sideQuery() { return sideQuery; },
    set sideQuery(value) { sideQuery = String(value ?? ""); },
    get isSideComposing() { return isSideComposing; },
    get queryTerms() { return queryTerms; },
    get highlightSide() { return highlightSide; },
    get rowMatchesQuery() { return rowMatchesQuery; },
    get projectLabelMatches() { return projectLabelMatches; },
    get projectLabelOf() { return projectLabelOf; },
    get rowProjectKey() { return rowProjectKey; },
    get isDerivedRow() { return isDerivedRow; },
    get isRowUnread() { return isRowUnread; },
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
    get renderProjectGroup() { return renderProjectGroup; },
    get renderArchivedSection() { return renderArchivedSection; },
    get initSidebarProjects() { return initSidebarProjects; },
  };

  // Project-level organization is this browser's view preference, like the
  // sidebar folds and kind filters; session marks stay owned by the hub.
  const PROJECT_PREFS_KEY = "sideProjects";
  const DERIVED_KEY = "sideDerivedOpen";
  let sideQuery = "";
  // An IME composition owns the input until compositionend: background
  // re-renders must neither overwrite its text nor commit a partial query.
  let composing = false;
  const isSideComposing = () => composing;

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
  // Unread means an explicit mark, or a live pane resting in the native done
  // state that the existing context menu also offers to mark as read.
  const isRowUnread = (row) => !!row?.mark?.unread || (row?.src === "pane" && row?.status === "done");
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

  // Batch read only touches rows currently visible under the active view, kind
  // and search filters; each row reuses the shared seen + mark-clear path.
  async function markAllRead() {
    const scope = shared.sideVisibleRows || shared.sideAllRows || [];
    const unread = scope.filter((r) => isRowUnread(r) && (r.key || (r.src === "pane" && r.status === "done")));
    if (!unread.length) {
      (0, shared.toast)(t("side.noUnread", "当前无未读会话"));
      return;
    }
    const undoKeys = [];
    for (const row of unread) {
      const undoKey = await shared.readRow(row);
      if (undoKey) undoKeys.push(undoKey);
    }
    const n = unread.length;
    // Native pane seen cannot be reversed, so only offer Undo when at least one
    // explicit mark can actually be restored; a native-only batch gets no dead action.
    const opts = undoKeys.length ? {
      action: {
        label: t("ctx.undo", "撤销"),
        onClick: async () => {
          for (const key of undoKeys) await shared.setMark(key, { unread: true });
        },
      },
    } : undefined;
    (0, shared.toast)(t(n === 1 ? "side.markedReadAllOne" : "side.markedReadAll",
      n === 1 ? "已将 1 个未读会话标为已读" : `已将 ${n} 个未读会话标为已读`, { n }), "", opts);
  }

  // Derived groups default to collapsed; only explicit opens are stored.
  const derivedOpen = (key) => !!(shared.store.get(DERIVED_KEY, {}) || {})[key];
  function setDerivedOpen(key, open) {
    const map = { ...(shared.store.get(DERIVED_KEY, {}) || {}) };
    if (open) map[key] = true; else delete map[key];
    shared.store.set(DERIVED_KEY, map);
  }

  const tSide = (key, zh, vars) => globalThis.CollieI18n?.t(key, vars, zh) ?? zh;

  // A live project group: root sessions plus a foldable worktree-derived group.
  function renderProjectGroup(g, ctx) {
    const { query, rows, sideFold, endedRank, extAll, recentN } = ctx;
    const fk = "p:" + g.key;
    // While searching, a project that still has a match is forced open and the
    // saved fold is ignored; with no query, the stored fold preference applies.
    const hasMatch = !query || rows.some((r) => (0, shared.rowProjectKey)(r) === g.key);
    const folded = query ? !hasMatch : (fk in sideFold ? sideFold[fk] : false);
    // labelLeaderSessions moves tree children out of g.rows; keep the same
    // membership when splitting root and derived sections for rendering.
    const live = new Set(g.rows);
    const root = g.rootRows.filter((r) => live.has(r));
    const derived = g.derivedRows.filter((r) => live.has(r));
    const open = root.filter((r) => r.rank < endedRank), ended = root.filter((r) => r.rank >= endedRank);
    let shown = extAll ? ended : ended.slice(0, recentN);
    const cur = shared.view === "ext" && shared.extCur && ended.find((r) => r.id === shared.extCur && !shown.includes(r));
    if (cur) shown = [...shown, cur];
    const shownRows = [...open, ...shown];
    const derivedExpanded = query ? true : derivedOpen(g.key);
    const pinLabel = tSide(g.pinned ? "side.unpinProject" : "side.pinProject", g.pinned ? "取消置顶项目" : "置顶项目");
    const archLabel = tSide("side.archiveProject", "归档项目");
    const pinMark = g.pinned
      ? `<span class="proj-pin-mark" title="${(0, shared.esc)(tSide("side.pinnedProjectMark", "已置顶项目"))}">${shared.ico("pin")}</span>` : "";
    const acts = `<span class="proj-acts">
      <button type="button" class="proj-act-btn${g.pinned ? " on" : ""}" data-proj-pin="${(0, shared.esc)(g.key)}" title="${(0, shared.esc)(pinLabel)}" aria-label="${(0, shared.esc)(pinLabel)}" aria-pressed="${g.pinned ? "true" : "false"}">${shared.ico("pin")}</button>
      <button type="button" class="proj-act-btn danger-hover" data-proj-archive="${(0, shared.esc)(g.key)}" title="${(0, shared.esc)(archLabel)}" aria-label="${(0, shared.esc)(archLabel)}">${shared.ico("archive")}</button>
    </span>`;
    // Keep the collapse entry whenever the history overflows, in both states.
    const more = ended.length > recentN
      ? `<li><button type="button" class="more-row" data-act="ext-more">${(0, shared.esc)(extAll
        ? (globalThis.CollieI18n?.t("side.showLess") ?? "收起")
        : tSide("side.moreCount", `还有 ${ended.length - recentN} 个`, { n: ended.length - recentN }))}</button></li>` : "";
    const derivedHTML = derived.length ? `<details class="derived-group" data-derived="${(0, shared.esc)(g.key)}" ${derivedExpanded ? "open" : ""}>
      <summary>${shared.ico("git-branch")}<span>${(0, shared.esc)(tSide("side.derivedBranches", `派生分支 · ${derived.length}`, { n: derived.length }))}</span>${shared.ico("chevron-right", "dg-chev")}</summary>
      <ul class="list">${derived.map((r) => r.html).join("")}</ul>
    </details>` : "";
    return `<details class="group proj" data-fold="${(0, shared.esc)(fk)}" data-dflt="0" ${folded ? "" : "open"}>
      <summary${g.title ? ` title="${(0, shared.esc)(g.title)}"` : ""}><h2>${shared.FOLDER_SVG}<span class="gname">${query ? (0, shared.highlightSide)(g.label) : (0, shared.esc)(g.label)}</span>${g.on ? `<span class="gon">${(0, shared.esc)(g.on)}</span>` : ""}${pinMark}${g.rows.length ? `<span class="count">${(0, shared.esc)(g.rows.length)}</span>` : ""}</h2>${acts}</summary>
      <ul class="list">${shownRows.map((r) => r.html).join("")}${more}</ul>
      ${derivedHTML}
    </details>`;
  }

  // Bottom section collecting every archived project, with restore / clear.
  function renderArchivedSection(ctx) {
    const { all, query, sideFold } = ctx;
    const keys = new Set(archivedProjectKeys());
    if (!keys.size) return "";
    const byKey = new Map();
    for (const r of all) {
      const key = (0, shared.rowProjectKey)(r);
      if (!keys.has(key)) continue;
      if (query && !(0, shared.projectLabelMatches)((0, shared.projectLabelOf)(r)) && !(0, shared.rowMatchesQuery)(r)) continue;
      if (!byKey.has(key)) byKey.set(key, { key, label: (0, shared.projectLabelOf)(r), machine: r.machine, count: 0 });
      byKey.get(key).count++;
    }
    if (!byKey.size) return "";
    const fk = "p:__archived__";
    const folded = fk in sideFold ? sideFold[fk] : true;
    const entries = [...byKey.values()].sort((a, b) => a.label.localeCompare(b.label));
    const repeated = new Set(entries.map((e) => e.label).filter((label, i) => entries.findIndex((x) => x.label === label) !== i));
    const rowsHTML = entries.map((e) => `<div class="arch-proj-row">
      ${shared.ico("archive")}
      <span class="arch-name">${query ? (0, shared.highlightSide)(e.label) : (0, shared.esc)(e.label)}${repeated.has(e.label) ? ` <span class="gon">${(0, shared.esc)(shared.machineName(e.machine))}</span>` : ""} <span class="muted">· ${(0, shared.esc)(tSide(e.count === 1 ? "side.archivedSessionCountOne" : "side.archivedSessionCount", `${e.count} 会话`, { n: e.count }))}</span></span>
      <button type="button" class="arch-restore" data-proj-restore="${(0, shared.esc)(e.key)}">${(0, shared.esc)(tSide("side.restoreProject", "恢复"))}</button>
    </div>`).join("");
    return `<details class="group proj proj-archived" data-fold="${fk}" data-dflt="1" ${folded ? "" : "open"}>
      <summary><h2><span class="gname">${(0, shared.esc)(tSide("side.archivedProjects", "已归档项目"))}</span><span class="count">${entries.length}</span></h2></summary>
      <button type="button" class="proj-archived-clear" data-clear-archived>${(0, shared.esc)(tSide("side.clearArchived", "清空归档"))}</button>
      <div class="list">${rowsHTML}</div>
    </details>`;
  }

  // Re-rendering rebuilds the sidebar DOM. Normally put keyboard focus back
  // onto the activated control; while an IME composition owns the search field,
  // return focus there so the in-progress text and composition are not dropped.
  const refocus = (selector) => requestAnimationFrame(() => {
    const target = composing ? "#side-search-input" : selector;
    document.querySelector(target)?.focus({ preventScroll: true });
  });
  // The archived section sits below every live group; bring it into the middle
  // of the scroll viewport so a bottom toast cannot cover its summary on touch.
  const scrollToArchived = () => requestAnimationFrame(() => {
    document.querySelector(".proj-archived")?.scrollIntoView({ block: "center" });
  });

  function initSidebarProjects() {
    const input = (0, shared.$)("#side-search-input");
    const clearBtn = (0, shared.$)("#side-search-clear");
    const syncInput = () => {
      sideQuery = input.value;
      clearBtn.hidden = !sideQuery;
      (0, shared.renderSessions)();
    };
    input?.addEventListener("compositionstart", () => { composing = true; });
    input?.addEventListener("compositionend", () => {
      composing = false;
      syncInput();
    });
    input?.addEventListener("input", (event) => {
      if (event.isComposing || composing) return;
      syncInput();
    });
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
        const key = pinBtn.dataset.projPin;
        toggleProjectPin(key);
        (0, shared.renderSessions)();
        refocus(`.proj-act-btn[data-proj-pin="${CSS.escape(key)}"]`);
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
          scrollToArchived();
          refocus(".proj-archived > summary");
        } else {
          refocus(".proj-archived > summary");
        }
        return;
      }
      if (restoreBtn) {
        const key = restoreBtn.dataset.projRestore;
        restoreProject(key);
        (0, shared.renderSessions)();
        refocus(`.group.proj:not(.proj-archived) [data-proj-archive="${CSS.escape(key)}"]`);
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
      refocus(".proj-archived > summary");
    }, true);
    // The toggle event does not bubble: listen in the capture phase so an
    // explicit derived-group open actually persists across re-renders.
    box.addEventListener("toggle", (event) => {
      const det = event.target.closest?.(".derived-group");
      if (!det || !box.contains(det)) return;
      setDerivedOpen(det.dataset.derived, det.open);
    }, true);
  }

  initSidebarProjects();
});
