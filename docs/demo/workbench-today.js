(() => {
  const timeFormat = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  const weekday = new Intl.DateTimeFormat("zh-CN", { weekday: "short" });
  const busyStatuses = new Set(["starting", "working", "waiting", "compacting"]);

  function dayStart(now, offset) {
    return new Date(now.getFullYear(), now.getMonth(), now.getDate() + offset);
  }

  function dateText(date) {
    return `${date.getMonth() + 1} 月 ${date.getDate()} 日 ${weekday.format(date)}`;
  }

  const compact = (raw, max) => window.collieWorkbenchText.line(raw, max);
  const { agendaItems, dayRows, outcomeItems } = window.collieWorkbenchTodayData;

  function mount({ api, esc, ico, snapshot, arrange, completedTasks, loadCompletedTasks, openTaskFile }) {
    const { inboxPath } = window.collieWorkbenchShell;
    let target = null, cfg = null, detail = "", day = 0, briefOpen = false, hideDone = true;
    let futureOpen = false, request = null, timerState = "loading", timers = [], lastHTML = "", clock = null;
    let dateRequest = null, dateAgenda = null;
    let files = [], filesRequest = null, filesState = "loading";
    let completionsFirst = false;
    function prepare(state = snapshot() || {}, timeline = true) {
      state = { ...state, pending: state.pending || [], entries: state.entries || [], workers: state.workers || [] };
      const now = new Date();
      return { state, now, items: agendaItems(state, state.timers || timers, now, timeline) };
    }

    function daysHTML(className) {
      return `<nav class="${className}" aria-label="选择日期">${["昨天", "今天", "明天"].map((label, i) =>
        `<button type="button" data-wb-agenda-day="${i - 1}" aria-label="${label}" aria-pressed="${day === i - 1}">${label}</button>`
      ).join("")}</nav>`;
    }

    function rowHTML(row, longDate = false) {
      const tag = row.tag || (row.kind === "alert" ? "告警" : "");
      const selected = row.id === detail;
      const suggestion = row.suggestion ? `<span class="wb-agenda-suggestion">${ico("sparkles")}<span>${esc(row.suggestion)}</span>
        <a class="wb-agenda-action" href="${esc(row.actionHref || row.href)}"${row.attrs || ""} aria-label="${esc(row.action + " " + row.title)}">${row.action}</a>
      </span>` : "";
      return `<div class="wb-agenda-row is-${row.kind}${selected ? " is-selected" : ""}">
        <time datetime="${row.date.toISOString()}">${longDate ? `${row.date.getMonth() + 1}/${row.date.getDate()}` : timeFormat.format(row.date)}</time>
        <span class="wb-agenda-rail" aria-hidden="true"></span>
        <div class="wb-agenda-row-body">
          <div class="wb-agenda-row-title">
            <a class="wb-agenda-row-link" href="${esc(row.href)}"${row.attrs || ""}${selected ? ' aria-current="true"' : ""}>${esc(row.title)}</a>
            ${tag ? `<span class="wb-agenda-tag">${esc(tag)}</span>` : ""}
          </div>
          <span class="wb-agenda-source">${esc(row.source)}</span>${suggestion}
        </div>
      </div>`;
    }

    function timelineHTML(rows, now) {
      const completed = rows.filter((row) => row.kind === "done").length;
      const visible = hideDone ? rows.filter((row) => row.kind !== "done") : rows;
      const cut = visible.findIndex((row) => row.date > now);
      const past = cut === -1 ? visible : visible.slice(0, cut);
      const future = cut === -1 ? [] : visible.slice(cut);
      const fold = hideDone && completed
        ? `<button type="button" class="wb-agenda-row is-done wb-agenda-fold" data-wb-agenda-done aria-expanded="false">
             <span></span><span class="wb-agenda-rail" aria-hidden="true"></span><span class="wb-agenda-row-body">已完成 ${completed} 条</span>
           </button>`
        : "";
      const marker = day === 0 ? `<div class="wb-agenda-now">
        <span></span><span class="wb-agenda-rail" aria-hidden="true"></span><span class="wb-agenda-now-line">现在 ${timeFormat.format(now)}</span>
      </div>` : "";
      return `<section aria-labelledby="wb-agenda-timeline">
        <div class="wb-agenda-section"><h2 id="wb-agenda-timeline">时间线</h2>
          ${completed ? `<button type="button" data-wb-agenda-done aria-expanded="${!hideDone}">${hideDone ? "展开已完成" : "收起已完成"}</button>` : ""}
        </div>
        <div class="wb-agenda-timeline">${past.map((row) => rowHTML(row)).join("")}${fold}${marker}${future.map((row) => rowHTML(row)).join("")}</div>
        ${rows.length ? "" : '<p class="wb-agenda-empty">暂无这天的时间线条目</p>'}
      </section>`;
    }

    function activeCount(state) {
      return state.workers.filter((worker) => !worker.ended && busyStatuses.has(worker.status)).length;
    }

    function glanceData(state, pending) {
      const summaries = day === 0 && !detail ? state.moduleSummaries : null;
      const domain = arrange(cfg).map((group) => ({
        title: group.title,
        rows: (Array.isArray(state.metrics?.[group.id]) ? state.metrics[group.id] : [])
          .filter((reading) => typeof reading?.label === "string" && (typeof reading.value === "string" || Number.isFinite(reading.value)))
          .map((reading) => ({
            title: compact(reading.label, 26), value: compact(String(reading.value), 30),
            href: /^#\//.test(reading.href || "") ? reading.href : "",
            linkKey: Object.hasOwn(window.collieWorkbench.LINKS, reading.linkKey) ? reading.linkKey : "",
            tone: reading.tone,
          }))
          .filter((reading) => reading.title && reading.value),
        summaries: summaries ? group.modules.flatMap((module) => {
          const summary = summaries[module.id];
          return summary?.text ? [{ title: module.title, value: summary.text, empty: summary.empty, summary: true }] : [];
        }) : [],
      })).filter((group) => group.rows.length || group.summaries.length);
      const counts = [
        { title: "待你确认", value: `${pending} 项`, href: "#/collie" },
        { title: "正在运行", value: `${activeCount(state)} 项`, href: "#/collie" },
      ];
      if (Number.isFinite(state.router?.context)) {
        counts.push({ title: "上下文", value: `${state.router.context}%`, href: "#/collie" });
      }
      const collie = domain.find((group) => group.title === "Collie");
      if (collie) {
        collie.rows.push(...counts.filter((count) => !collie.rows.some((reading) => reading.title === count.title)));
      } else {
        domain.push({ title: "Collie", rows: counts, summaries: [] });
      }
      return domain;
    }

    function readingHTML(row) {
      const tag = row.href ? "a" : "span";
      return `<${tag} class="wb-agenda-reading${row.summary ? " is-module-summary" : ""}"${row.href ? ` href="${esc(row.href)}"` : ""}${row.linkKey ? ` data-wb-link="${esc(row.linkKey)}"` : ""}>
        <span>${esc(row.title)}</span><span${row.empty ? ' class="muted"' : ""}${row.tone ? ` data-tone="${esc(row.tone)}"` : ""}>${esc(row.value)}</span>
      </${tag}>`;
    }

    function glanceHTML(glance) {
      return `<aside class="wb-agenda-glance" aria-label="一眼概览">${glance.map((group) =>
        `<section><h2>${esc(group.title)}</h2>${[...group.rows, ...group.summaries].map(readingHTML).join("")}</section>`
      ).join("")}</aside>`;
    }

    function mobileGlanceHTML(glance) {
      const collie = glance.find((group) => group.title === "Collie");
      const representatives = glance.filter((group) => group !== collie && group.rows.length).map((group) =>
        group.rows.find((row) => row.tone === "warn" || row.tone === "bad") || group.rows[0]
      ).slice(0, 3);
      const collieRows = ["待你确认", "正在运行", "上下文"].map((title) =>
        collie.rows.find((row) => row.title === title)
      ).filter(Boolean);
      const readings = [...representatives, ...collieRows].slice(0, 4);
      return `<section class="wb-agenda-mobile-glance" aria-label="一眼概览">${[...readings, ...glance.flatMap((group) => group.summaries)].map(readingHTML).join("")}</section>`;
    }

    function briefHTML(rows, pending, now, future, state, agendaState) {
      const needs = rows.filter((row) => row.kind === "need");
      const first = needs[0];
      const earlier = day === 0 ? Math.max(0, pending - needs.length) : 0;
      const shortLink = (row) => {
        const label = window.collieWorkbenchText.briefTitle(row.title) || (row.kind === "event" ? "查看定时" : "查看待确认事项");
        return `<a href="${esc(row.href)}"${row.attrs || ""}>${esc(label)}</a>`;
      };
      const least = first
        ? `时间线有 ${needs.length} 件待你确认，最早的一件来自 ${timeFormat.format(first.date)}，可以先看 ${shortLink(first)}`
        : "这天的时间线暂无待确认记录";
      const pendingSentence = least + (earlier ? `，另有 <a href="#/collie">${earlier} 件较早的事</a>待确认。` : "。");

      const scheduled = rows.filter((row) => row.kind === "event" && row.source === "定时" && row.date > now);
      const next = scheduled[0] || future.find((row) => row.kind === "event");
      const scheduleState = day === 1 ? agendaState : timerState;
      let scheduleSentence = scheduleState === "loading" ? "正在读取定时安排。" : "暂时无法读取定时安排。";
      if (scheduleState === "ready") {
        if (scheduled.length) {
          scheduleSentence = `${day === 1 ? "明天有" : "这天还有"} ${scheduled.length} 项定时，最近的一项 ${timeFormat.format(next.date)} 触发：${shortLink(next)}。`;
        } else if (next) {
          const date = `${next.date.getMonth() + 1} 月 ${next.date.getDate()} 日`;
          scheduleSentence = `下一项定时是 ${date} ${timeFormat.format(next.date)} 的 ${shortLink(next)}。`;
        } else {
          scheduleSentence = rows.some((row) => row.source === "定时 · 已触发") ? "已有定时触发，时间线里可以查看记录。" : "这天的时间线暂无后续定时安排。";
        }
      }

      const alerts = rows.filter((row) => row.kind === "alert").length;
      const live = day === 0;
      const hasInboxCount = live && Number.isFinite(state.inbox?.unread);
      const currentWork = live ? `Collie 当前有 ${activeCount(state)} 项任务在运行` : "";
      const unread = hasInboxCount
        ? `<a href="${inboxPath}">收件箱</a>有 ${state.inbox.unread} 个未读会话` : "";
      const done = rows.filter((row) => row.kind === "done" && row.source !== "定时 · 已触发").length;
      const followups = rows.filter((row) => row.kind === "event" && row.source === "任务跟进").length;
      const daySummary = day === -1
        ? (agendaState === "loading" ? "正在读取昨日完成记录" : agendaState === "error" ? "暂时无法读取昨日完成记录" : `完成 ${done} 项任务或确认`)
        : day === 1 && followups ? `另有 ${followups} 项任务跟进` : "";
      const activitySentence = [daySummary, currentWork, unread, alerts ? `时间线记录了 ${alerts} 条运行异常` : ""].filter(Boolean).join("，");
      const sources = ["待确认", scheduleState === "ready" ? "定时" : "", "任务状态", hasInboxCount ? "收件箱" : ""].filter(Boolean).join("、");
      return `<section class="wb-agenda-brief${briefOpen ? " is-expanded" : ""}" aria-label="Collie 概况">
        <div class="wb-agenda-brief-label">${ico("sparkles")}<span>Collie · ${["昨日", "今日", "明日"][day + 1]}简报</span><span class="wb-agenda-brief-sources">· 读取了${sources}</span></div>
        <p tabindex="-1">${pendingSentence}<br>${scheduleSentence}${activitySentence ? "<br>" + activitySentence + "。" : ""}</p>
        <button type="button" data-wb-agenda-brief aria-expanded="${briefOpen}" hidden>更多</button>
      </section>`;
    }

    function completedTasksHTML(summary) {
      if (!summary) return "";
      const tasks = summary.tasks || [];
      const projectLabel = window.collieTasks.projectLabels(tasks);
      const rows = tasks.map((task) => rowHTML({
        title: task.title, date: new Date(task.at), kind: "done", href: "#/auto",
        source: (task.projects || []).map(projectLabel).sort((a, b) => a.localeCompare(b)).join(" / "),
        attrs: ` data-wb-task-file="${esc(task.path)}"`,
      })).join("");
      const notice = summary.error ? "读取失败：" + esc(summary.error) : summary.tasks ? "今天还没有完成的任务" : "加载中…";
      return `<section class="wb-agenda-task-results" aria-labelledby="wb-agenda-task-heading">
        <div class="wb-agenda-section"><h2 id="wb-agenda-task-heading" tabindex="-1">今日完成的任务${summary.tasks ? " " + tasks.length : ""}</h2></div>
        ${rows ? `<div class="wb-agenda-timeline">${rows}</div>` : `<p class="wb-agenda-empty" role="status">${notice}</p>`}
      </section>`;
    }

    function content({ now, state, items: { ordered, pending, active } }) {
      const start = dayStart(now, day), end = dayStart(now, day + 1);
      const date = dateAgenda?.from === start.getTime() && day !== 0 ? dateAgenda : null;
      const rows = dayRows(ordered, date?.rows, start, end, day === 1);
      const future = day === 0 ? ordered.filter((row) => row.date >= end && row.date < dayStart(now, 8)) : [];
      const glance = glanceData(state, active);
      const taskSummary = completionsFirst && day === 0 && !detail ? completedTasks?.() : null;
      const taskResults = completedTasksHTML(taskSummary);
      const shownTasks = new Set(taskSummary?.tasks?.map((task) => task.path));
      const outcomeFiles = shownTasks.size ? files.filter((file) => !shownTasks.has(file.name)) : files;
      const needs = rows.filter((row) => row.kind === "need").length;
      const sub = needs ? `还有 ${needs} 件事需要你确认` : ["昨天 · 已记录", "今天 · 无待确认条目", "明天 · 已知安排"][day + 1];
      return `<div class="wb-agenda${detail ? " is-detail" : ""}">
        <div class="wb-agenda-scroll">
          ${daysHTML("wb-agenda-mobile-days")}
          <div class="wb-agenda-page">
            <header class="wb-agenda-head"><h1>${dateText(start)}</h1>${daysHTML("wb-agenda-days")}
              <button type="button" class="icon-btn wb-icon-btn wb-agenda-search" data-wb-switch aria-label="搜索或执行" aria-haspopup="dialog">${ico("search")}</button>
            </header>
            <p class="wb-agenda-sub">${sub}</p>
            ${day === 0 ? `${mobileGlanceHTML(glance)}<a class="wb-agenda-capture" href="#/collie" aria-label="打开 Collie 对话">${ico("plus")}<span>记一笔、加个待办，或者问 Collie</span></a>` : ""}
            ${taskResults}
            ${briefHTML(rows, active, now, future, state, date?.state || "loading")}
            ${day === 0 ? window.collieWorkbenchTodayStatus.render({ esc, ico, rows, pending, state, now, detail,
              outcomes: outcomeItems(state, outcomeFiles, start, end), filesState }) : ""}
            ${timelineHTML(rows, now)}
            ${future.length ? `<section class="wb-agenda-later">
              <button type="button" class="wb-agenda-later-toggle" data-wb-agenda-later aria-expanded="${futureOpen}" aria-controls="wb-agenda-upcoming">
                明天及以后 ${future.length} 项${ico("chevron-right")}
              </button>
              <div id="wb-agenda-upcoming" class="wb-agenda-timeline"${futureOpen ? "" : " hidden"}>${futureOpen ? future.map((row) => rowHTML(row, true)).join("") : ""}</div>
            </section>` : ""}
          </div>
        </div>
        ${glanceHTML(glance)}
        ${detail ? window.collieWorkbenchTriage.render({ esc, ico, item: pending.get(detail) }) : ""}
      </div>`;
    }

    function updateMore() {
      if (target) window.collieWorkbenchTriage.sync(target);
      const button = target?.querySelector("[data-wb-agenda-brief]");
      if (!button) return;
      const text = button.previousElementSibling;
      button.hidden = briefOpen || text.scrollHeight <= text.clientHeight;
    }

    function scrollState() {
      return [".wb-agenda-scroll", ".wb-agenda-glance", ".wb-triage", ".wb-agenda-mobile-glance"].map((selector) => {
        const node = target.querySelector(selector);
        return [selector, node?.scrollTop || 0, node?.scrollLeft || 0];
      });
    }

    function preserveFocus() {
      const active = document.activeElement;
      if (!active || !target.contains(active)) return null;
      if (active.matches("[data-wb-agenda-day]")) {
        const nav = active.parentElement.className;
        return () => target.querySelector(`.${nav} [data-wb-agenda-day="${day}"]`);
      }
      if (active.matches(".wb-agenda-search")) return () => target.querySelector(".wb-agenda-search");
      if (active.id === "wb-agenda-task-heading") return () => target.querySelector("#wb-agenda-task-heading");
      if (active.dataset.wbTaskFile) return () => target.querySelector(`[data-wb-task-file="${CSS.escape(active.dataset.wbTaskFile)}"]`);
      if (active.matches("[data-wb-agenda-done]")) return () => target.querySelector("[data-wb-agenda-done]");
      if (active.matches("[data-wb-agenda-later]")) return () => target.querySelector("[data-wb-agenda-later]");
      if (active.matches("[data-wb-agenda-panel] > summary")) {
        const panel = active.parentElement.dataset.wbAgendaPanel;
        return () => target.querySelector(`[data-wb-agenda-panel="${panel}"] > summary`);
      }
      if (!active.matches("a[href]")) return null;
      const href = active.getAttribute("href");
      const area = active.closest(".wb-today-grid, .wb-agenda-scroll, .wb-agenda-glance, .wb-triage, .wb-agenda-mobile-glance");
      if (!area) return null;
      const selector = "." + area.classList[0];
      const links = [...area.querySelectorAll("a[href]")].filter((link) => link.getAttribute("href") === href);
      const index = links.indexOf(active);
      return () => [...target.querySelectorAll(`${selector} a[href]`)].filter((link) => link.getAttribute("href") === href)[index];
    }

    function paint({ resetDay = false, focusDetail = false, focusTasks = false, prepared } = {}) {
      if (!target) return;
      const html = content(prepared || prepare());
      if (html === lastHTML) return;
      const offsets = scrollState();
      const focused = preserveFocus();
      const openPanels = new Set([...target.querySelectorAll("[data-wb-agenda-panel][open]")].map((node) => node.dataset.wbAgendaPanel));
      const openQuotes = new Set([...target.querySelectorAll(".wb-triage details[open][data-wb-triage-quote]")].map((node) => node.dataset.wbTriageQuote));
      const draft = target.querySelector("#wb-triage-draft[data-item]");
      const draftActive = draft && document.activeElement === draft;
      target.innerHTML = lastHTML = html;
      const replacement = target.querySelector("#wb-triage-draft[data-item]");
      if (draft && replacement?.dataset.item === draft.dataset.item && draft.value !== draft.defaultValue) {
        replacement.value = draft.value;
      }
      if (draftActive && replacement?.dataset.item === draft.dataset.item) {
        replacement.focus({ preventScroll: true });
        replacement.setSelectionRange(draft.selectionStart, draft.selectionEnd);
      }
      for (const panel of target.querySelectorAll("[data-wb-agenda-panel]")) {
        panel.open = openPanels.has(panel.dataset.wbAgendaPanel);
      }
      for (const quote of target.querySelectorAll(".wb-triage details[data-wb-triage-quote]")) {
        quote.open = openQuotes.has(quote.dataset.wbTriageQuote);
      }
      for (const [selector, top, left] of offsets) {
        const node = target.querySelector(selector);
        if (!node) continue;
        if (!(resetDay && selector === ".wb-agenda-scroll")) node.scrollTop = top;
        node.scrollLeft = left;
      }
      updateMore();
      if (focusDetail) target.querySelector(".wb-triage")?.focus({ preventScroll: true });
      else if (focusTasks) {
        const heading = target.querySelector("#wb-agenda-task-heading");
        heading?.scrollIntoView({ block: "start" });
        heading?.focus({ preventScroll: true });
      } else focused?.()?.focus({ preventScroll: true });
    }

    function handleClick(event) {
      const task = event.target.closest("[data-wb-task-file]");
      if (task && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
        event.preventDefault();
        openTaskFile(task.dataset.wbTaskFile);
        return;
      }
      const nav = event.target.closest("[data-wb-agenda-day]");
      if (nav) {
        day = Number(nav.dataset.wbAgendaDay);
        briefOpen = false;
        paint({ resetDay: true });
        loadDateAgenda();
        if (completionsFirst && day === 0 && !detail) loadCompletedTasks?.();
      } else if (event.target.closest("[data-wb-agenda-done]")) {
        hideDone = !hideDone;
        paint();
      } else if (event.target.closest("[data-wb-agenda-later]")) {
        futureOpen = !futureOpen;
        paint();
      } else if (event.target.closest("[data-wb-agenda-brief]")) {
        briefOpen = true;
        paint();
        target.querySelector(".wb-agenda-brief p")?.focus();
      }
    }

    async function loadTimers() {
      if (request) return;
      const controller = request = new AbortController();
      try {
        const data = await api("/api/super/timers", { signal: controller.signal });
        if (request !== controller) return;
        timers = data.timers || [];
        timerState = "ready";
      } catch (err) {
        if (request !== controller || controller.signal.aborted) return;
        console.warn("reading workbench timers:", err);
        timerState = "error";
      } finally {
        if (request === controller) request = null;
      }
      paint();
    }

    async function loadDateAgenda() {
      if (day === 0) {
        dateRequest?.abort();
        dateRequest = null;
        return;
      }
      const now = new Date(), start = dayStart(now, day), end = dayStart(now, day + 1);
      const from = start.getTime();
      if (dateRequest && dateAgenda?.from === from) return;
      dateRequest?.abort();
      const controller = dateRequest = new AbortController();
      if (dateAgenda?.from !== from) dateAgenda = { from, state: "loading" };
      const query = new URLSearchParams({ mode: day < 0 ? "history" : "plan", from: start.toISOString(), to: end.toISOString() });
      try {
        const data = await api("/api/wb/agenda?" + query, { signal: controller.signal });
        if (dateRequest !== controller) return;
        dateAgenda = { from, rows: data.rows || [], state: "ready" };
      } catch (err) {
        if (dateRequest !== controller || controller.signal.aborted) return;
        console.warn("reading workbench date agenda:", err);
        if (dateAgenda.state !== "ready") dateAgenda = { from, state: "error" };
      } finally {
        if (dateRequest === controller) dateRequest = null;
      }
      paint();
    }

    async function loadClosed() {
      if (filesRequest) return;
      const controller = filesRequest = new AbortController();
      try {
        const data = await api("/api/super/memory?area=closed-tasks", { signal: controller.signal });
        if (filesRequest !== controller) return;
        files = data.files || [];
        filesState = "ready";
      } catch (err) {
        if (filesRequest !== controller || controller.signal.aborted) return;
        console.warn("reading closed workbench tasks:", err);
        filesState = "error";
      } finally {
        if (filesRequest === controller) filesRequest = null;
      }
      paint();
    }

    function show(main, config, detailID = "", focusCompleted = false, prepared) {
      if (target && target !== main) hide();
      const newTarget = !target;
      if (newTarget) {
        target = main;
        target.addEventListener("click", handleClick);
        window.addEventListener("resize", updateMore);
        clock = setInterval(() => {
          if (document.hidden) return;
          paint();
          loadTimers();
          loadDateAgenda();
          loadClosed();
          if (completionsFirst && day === 0 && !detail) loadCompletedTasks?.();
        }, 60_000);
      }
      const focusDetail = !!detailID && detailID !== detail;
      const focusTasks = focusCompleted && !completionsFirst;
      completionsFirst = focusCompleted;
      if (focusTasks) day = 0;
      cfg = config;
      detail = detailID;
      paint({ focusDetail, focusTasks, prepared });
      if (completionsFirst && day === 0 && !detail) loadCompletedTasks?.();
      if (newTarget) {
        loadTimers();
        loadClosed();
      }
    }

    function hide() {
      request?.abort();
      request = null;
      dateRequest?.abort();
      dateRequest = dateAgenda = null;
      filesRequest?.abort();
      filesRequest = null;
      files = [];
      filesState = "loading";
      target?.removeEventListener("click", handleClick);
      window.removeEventListener("resize", updateMore);
      clearInterval(clock);
      clock = null;
      target = cfg = null;
      lastHTML = detail = "";
      completionsFirst = false;
      day = 0;
      briefOpen = false;
      hideDone = true;
      futureOpen = false;
      timerState = "loading";
      timers = [];
    }

    return {
      show, hide, prepare, refresh(prepared) {
        paint({ prepared });
        if (target && completionsFirst && day === 0 && !detail) loadCompletedTasks?.();
      },
    };
  }

  window.collieWorkbenchToday = { mount };
})();
