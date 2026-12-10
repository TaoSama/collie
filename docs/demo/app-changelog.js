collieApp.register(function* (shared) {
  "use strict";
  yield {
    get renderChangelog() { return renderChangelog; },
    get closeChangelog() { return closeChangelog; },
  };

  const body = (0, shared.$)("#changelog-body");
  const versionLabel = (0, shared.$)("#changelog-version");
  const markdown = (0, shared.createRenderer)({ externalContent: true, hideComments: true, detectCodeLang: () => null });
  let items = [], page = 0, currentVersion = "";
  let loaded = false, hasMore = false, loading = false, failed = false;
  let requestSeq = 0, controller = null, versionController = null, pendingRestore = null;

  function releaseURL(raw) {
    try {
      const url = new URL(String(raw || ""));
      return url.protocol === "https:" && url.hostname === "github.com" ? url.href : "";
    } catch {
      return "";
    }
  }

  function releaseHTML(release) {
    const tag = String(release.tag || "");
    const url = releaseURL(release.url);
    const title = (0, shared.esc)(tag);
    const link = url
      ? `<a href="${(0, shared.esc)(url)}" target="_blank" rel="noopener noreferrer" title="${(0, shared.esc)((0, shared.tx)("changelog.open", "在 GitHub 查看 {version}", { version: tag }))}">${title}</a>`
      : title;
    const fullTime = (0, shared.fullTime)(release.published_at);
    const time = fullTime ? `<time datetime="${(0, shared.esc)(release.published_at)}">${(0, shared.esc)(fullTime)}</time>` : "";
    const source = String(release.body || "").trim() || (0, shared.tx)("changelog.noNotes", "这个版本没有补充说明。");
    return `<article class="changelog-release" data-version="${title}" tabindex="-1"><header><h2>${link}</h2>${time}</header><div class="changelog-notes rich">${markdown(source, { copyCode: false })}</div></article>`;
  }

  function stateHTML(title, text, retry = false) {
    const safeTitle = (0, shared.esc)(title), safeText = (0, shared.esc)(text);
    return `<div class="changelog-state" role="${retry ? "alert" : "status"}" tabindex="-1"><h2>${safeTitle}</h2><p>${safeText}</p>${retry ? `<button type="button" class="btn small" data-changelog-act="retry">${(0, shared.tx)("common.retry", "重试")}</button>` : ""}</div>`;
  }

  function syncVersionLabel() {
    versionLabel.textContent = currentVersion ? (0, shared.tx)("changelog.current", "当前版本 {version}", { version: currentVersion }) : "";
    versionLabel.hidden = !currentVersion;
  }

  function drawChangelog() {
    const oldTop = body.scrollTop;
    syncVersionLabel();
    let html = "";
    if (loading && !items.length) {
      html = stateHTML((0, shared.tx)("changelog.loading", "正在读取发布记录…"), "");
    } else if (failed && !items.length) {
      html = stateHTML((0, shared.tx)("changelog.errorTitle", "暂时无法读取发布记录"), (0, shared.tx)("changelog.errorBody", "请检查网络后重试。"), true);
    } else if (loaded && !items.length) {
      html = stateHTML((0, shared.tx)("changelog.emptyTitle", "还没有发布记录"), (0, shared.tx)("changelog.emptyBody", "发布第一个版本后，这里会显示更新说明。"));
    } else if (items.length) {
      html = `<section class="changelog-list" aria-label="${(0, shared.tx)("changelog.listLabel", "发布记录")}">${items.map(releaseHTML).join("")}`;
      if (failed) {
        html += `<div class="changelog-inline-error" role="alert"><span>${(0, shared.tx)("changelog.errorBody", "请检查网络后重试。")}</span><button type="button" class="btn small" data-changelog-act="retry">${(0, shared.tx)("common.retry", "重试")}</button></div>`;
      } else if (hasMore) {
        html += `<button type="button" class="btn small changelog-more" data-changelog-act="more">${(0, shared.tx)("changelog.loadMore", "加载更早版本")}</button>`;
      }
      html += "</section>";
    }
    body.innerHTML = html;
    if (pendingRestore && items.length) {
      (0, shared.restoreSimpleScroll)(body, pendingRestore);
      pendingRestore = null;
    } else {
      body.scrollTop = oldTop;
    }
  }

  async function loadChangelog(append, button) {
    if (loading || (append && !hasMore)) return;
    const nextPage = append ? page + 1 : 1;
    const previousCount = items.length;
    const request = ++requestSeq;
    controller = new AbortController();
    loading = true;
    failed = false;
    if (button) {
      (0, shared.busy)(button, true);
      button.disabled = true;
    }
    if (!append) drawChangelog();
    try {
      const signal = controller.signal;
      if (!append && !currentVersion) {
        versionController?.abort();
        const ownVersionController = new AbortController();
        versionController = ownVersionController;
        void (0, shared.api)("/api/version", { signal: ownVersionController.signal }).then((data) => {
          if (request !== requestSeq) return;
          currentVersion = String(data?.version || "");
          syncVersionLabel();
        }).catch((error) => {
          if (request !== requestSeq) return;
          console.warn("loading current version:", error);
        }).finally(() => {
          if (versionController === ownVersionController) versionController = null;
        });
      }
      const data = await (0, shared.api)(`/api/releases?page=${nextPage}`, { signal });
      if (request !== requestSeq) return;
      if (!data || !Array.isArray(data.items)) throw new Error("invalid release response");
      items = append ? items.concat(data.items) : data.items;
      page = nextPage;
      hasMore = !!data.has_more;
      loaded = true;
    } catch (error) {
      if (request !== requestSeq) return;
      failed = true;
      console.error("loading release notes:", error);
    } finally {
      if (request !== requestSeq) return;
      controller = null;
      loading = false;
      drawChangelog();
      if (button) {
        // Re-rendering removes the pressed button. Keep keyboard and screen
        // reader users at the replacement action or the first newly read item.
        const action = failed ? "retry" : "more";
        const releases = body.querySelectorAll(".changelog-release");
        const target = body.querySelector(`[data-changelog-act="${action}"]`) ||
          releases[append ? previousCount : 0] || body.querySelector(".changelog-state");
        target?.focus({ preventScroll: true });
      }
    }
  }

  function renderChangelog(restore = null) {
    if (restore) pendingRestore = restore;
    drawChangelog();
    if (!loaded && !loading && !failed) void loadChangelog(false);
  }

  function closeChangelog() {
    requestSeq++;
    controller?.abort();
    controller = null;
    versionController?.abort();
    versionController = null;
    loading = false;
    failed = false;
    pendingRestore = null;
  }

  body.addEventListener("click", async (event) => {
    const button = event.target.closest("button[data-changelog-act]");
    if (!button || !body.contains(button)) return;
    const action = button.dataset.changelogAct;
    if (action === "more") await loadChangelog(true, button);
    else if (action === "retry") await loadChangelog(items.length > 0, button);
  });
});
