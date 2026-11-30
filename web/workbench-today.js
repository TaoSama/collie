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

  function titleLine(text) {
    return (text || "").split("\n").map((line) => line.trim()).find(Boolean)
      ?.replace(/^(?:[#>*•-]+|\d+[.)])\s+/, "") || "";
  }

  const itemPath = (id) => "#/wb/_/item/" + encodeURIComponent(id);

  function decisionItem(pending, entry) {
    const id = pending.id;
    const terminal = !!entry?.ask;
    const task = pending.task || entry?.ref;
    const title = pending.summary || titleLine(entry?.text) || "等待确认";
    const quote = entry?.re?.text ? { who: entry.re.who, text: entry.re.text } : null;
    const context = task ? [{ label: "任务", text: task }] : [];
    if (Array.isArray(pending.context)) {
      context.push(...pending.context.filter((fact) =>
        typeof fact?.label === "string" && typeof fact.text === "string" &&
        (fact.meta === undefined || typeof fact.meta === "string")
      ));
    }
    return {
      id, title, at: pending.at, kind: "need",
      source: terminal ? "会话确认" : "Collie",
      tag: "待你确认",
      body: entry?.text?.trim() === title ? "" : entry?.text || "",
      quote,
      options: pending.options || entry?.ask?.choices || [],
      judgment: typeof pending.judgment === "string" ? pending.judgment : "",
      draft: typeof pending.draft === "string" ? pending.draft : "",
      context,
      href: "#/d/" + encodeURIComponent(id),
    };
  }

  function agendaItems(snapshot, timers) {
    const entries = new Map(snapshot.entries.filter((entry) => !entry.removed).map((entry) => [entry.id, entry]));
    const workers = new Map(snapshot.workers.filter((worker) => !worker.ended).map((worker) => [worker.name, worker]));
    const pending = new Map(snapshot.pending.map((item) => [item.id, decisionItem(item, entries.get(item.id))]));
    const terminalPanes = new Set();
    const handled = new Set();
    const rows = [];
    for (const entry of [...entries.values()].reverse()) {
      if (entry.ask) {
        const current = !terminalPanes.has(entry.ask.pane);
        terminalPanes.add(entry.ask.pane);
        if (entry.ask.done?.at) {
          rows.push({
            at: entry.ask.done.at, title: titleLine(entry.text), source: "会话确认", kind: "done",
            href: "#/d/" + encodeURIComponent(entry.id),
          });
        } else if (current && workers.get(entry.ref)?.status === "blocked" && !pending.has(entry.id)) {
          pending.set(entry.id, decisionItem(entry, entry));
        }
      } else if (entry.role === "user" && entry.re?.entry && !pending.has(entry.re.entry)) {
        const original = entries.get(entry.re.entry);
        if ((original?.options?.length || original?.check) && !handled.has(original.id)) {
          handled.add(original.id);
          rows.push({
            at: entry.at, title: titleLine(original.text), source: "Collie · 已回复", kind: "done",
            href: "#/d/" + encodeURIComponent(original.id),
          });
        }
      } else if (entry.role === "event" && entry.tone === "error") {
        rows.push({ at: entry.at, title: titleLine(entry.text), source: entry.ref || "Collie", kind: "alert", href: "#/collie" });
      }
    }
    for (const timer of timers) {
      const base = { title: titleLine(timer.text), href: "#/auto", attrs: ' data-wb-link="auto:timers"' };
      if (timer.last_run) rows.push({ ...base, at: timer.last_run, source: "定时 · 已触发", kind: "done" });
      if (timer.enabled && timer.next_run) rows.push({ ...base, at: timer.next_run, source: "定时", kind: "event" });
    }
    rows.push(...[...pending.values()].map((item) => ({ ...item, href: itemPath(item.id) })));
    const ordered = rows.map((row) => ({ ...row, date: new Date(row.at) }))
      .filter((row) => row.title && Number.isFinite(row.date.getTime()))
      .sort((a, b) => a.date - b.date);
    return { ordered, pending };
  }

  function mount({ api, esc, ico, snapshot, arrange, href, linkAttr }) {
    let target = null, cfg = null, detail = "", day = 0, briefOpen = false, hideDone = true;
    let request = null, timerState = "loading", timers = [], lastHTML = "", clock = null;
    const safeSnapshot = () => {
      const { pending, entries, workers, router } = snapshot() || {};
      return { pending: pending || [], entries: entries || [], workers: workers || [], router };
    };

    function daysHTML(className) {
      return `<nav class="${className}" aria-label="选择日期">${["昨天", "今天", "明天"].map((label, i) =>
        `<button type="button" data-wb-agenda-day="${i - 1}" aria-label="${label}" aria-pressed="${day === i - 1}">${label}</button>`
      ).join("")}</nav>`;
    }

    function rowHTML(row, longDate = false) {
      const tag = row.tag || (row.kind === "alert" ? "告警" : "");
      return `<a class="wb-agenda-row is-${row.kind}${row.id === detail ? " is-selected" : ""}" href="${row.href}"${row.attrs || ""}${row.id === detail ? ' aria-current="true"' : ""}>
        <time datetime="${esc(row.at)}">${longDate ? `${row.date.getMonth() + 1}/${row.date.getDate()}` : timeFormat.format(row.date)}</time>
        <span class="wb-agenda-rail" aria-hidden="true"></span>
        <span class="wb-agenda-row-body">
          <span class="wb-agenda-row-title"><span>${esc(row.title)}</span>${tag ? `<span class="wb-agenda-tag">${tag}</span>` : ""}</span>
          <span class="wb-agenda-source">${esc(row.source)}</span>
        </span>
      </a>`;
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

    function glanceData(state, pending) {
      const domain = arrange(cfg).map((group) => ({
        title: group.title,
        rows: group.modules.filter((m) => m.kind !== "link").map((m) => ({
          title: m.title, href: href(m), attrs: linkAttr(m),
          value: m.snap_err ? "快照失败" : m.kind === "web" ? (m.embed === "iframe" ? "嵌入网页" : "新标签") : m.ext_view?.state === "ready" ? "可打开" : "暂不可用",
          alert: !!m.snap_err,
        })),
      })).filter((group) => group.rows.length);
      const active = state.workers.filter((worker) => !worker.ended && busyStatuses.has(worker.status)).length;
      const counts = [
        { title: "待你确认", value: `${pending.size} 项`, href: "#/collie" },
        { title: "正在运行", value: `${active} 项`, href: "#/collie" },
      ];
      if (Number.isFinite(state.router?.context)) {
        counts.push({ title: "上下文", value: `${state.router.context}%`, href: "#/collie" });
      }
      return [...domain, { title: "Collie", rows: counts }];
    }

    function glanceHTML(glance) {
      return `<aside class="wb-agenda-glance" aria-label="一眼概览">${glance.map((group) =>
        `<section><h2>${esc(group.title)}</h2>${group.rows.map((row) =>
          `<a href="${row.href}"${row.attrs || ""}><span>${esc(row.title)}</span><span${row.alert ? ' class="wb-agenda-alert"' : ""}>${esc(row.value)}</span></a>`
        ).join("")}</section>`
      ).join("")}</aside>`;
    }

    function mobileGlanceHTML(glance) {
      return `<nav class="wb-agenda-mobile-glance" aria-label="一眼概览">${glance.flatMap((group) => group.rows).map((row) =>
        `<a href="${row.href}"${row.attrs || ""}>${esc(row.title)} <b${row.alert ? ' class="wb-agenda-alert"' : ""}>${esc(row.value)}</b></a>`
      ).join("")}</nav>`;
    }

    function briefHTML(rows, pending, now) {
      const needs = rows.filter((row) => row.kind === "need");
      const next = rows.find((row) => row.kind === "event" && row.date > now);
      const earlierPending = day === 0 ? pending.size - needs.length : 0;
      const first = needs[0];
      const intro = first
        ? `这天有 ${needs.length} 件事需要你确认，可以先看 <a href="${first.href}">${esc(first.title)}</a>。`
        : "这天没有待确认的记录。";
      const earlier = earlierPending > 0 ? `还有 <a href="#/collie">${earlierPending} 件较早的事</a>等你确认。` : "";
      const schedule = next ? `下一项定时在 ${timeFormat.format(next.date)}，<a href="${next.href}"${next.attrs}>${esc(next.title)}</a>。` : "";
      const loadMessage = timerState === "loading" ? "定时正在加载。" : timerState === "error" ? "暂时无法读取定时。" : "";
      return `<section class="wb-agenda-brief${briefOpen ? " is-expanded" : ""}" aria-label="Collie 概况">
        <div class="wb-agenda-brief-label">${ico("sparkles")}Collie · ${["昨日", "今日", "明日"][day + 1]}概况</div>
        <p tabindex="-1">${intro}${earlier}${schedule}${loadMessage}</p>
        <button type="button" data-wb-agenda-brief aria-expanded="${briefOpen}" hidden>更多</button>
      </section>`;
    }

    function content(now, state) {
      const { ordered, pending } = agendaItems(state, timers);
      const start = dayStart(now, day), end = dayStart(now, day + 1);
      const rows = ordered.filter((row) => row.date >= start && row.date < end);
      const future = day === 0 ? ordered.filter((row) => row.date >= end && row.date < dayStart(now, 8)) : [];
      const glance = glanceData(state, pending);
      const needs = rows.filter((row) => row.kind === "need").length;
      const sub = needs ? `还有 ${needs} 件事需要你确认` : ["昨天 · 已记录", "今天 · 无待确认条目", "明天 · 已知安排"][day + 1];
      return `<div class="wb-agenda${detail ? " is-detail" : ""}">
        <div class="wb-agenda-scroll">
          ${daysHTML("wb-agenda-mobile-days")}
          <div class="wb-agenda-page">
            <header class="wb-agenda-head"><h1>${dateText(start)}</h1>${daysHTML("wb-agenda-days")}</header>
            <p class="wb-agenda-sub">${sub}</p>
            ${day === 0 ? `${mobileGlanceHTML(glance)}<a class="wb-agenda-capture" href="#/collie" aria-label="打开 Collie 对话">${ico("plus")}<span>记一笔、加个待办，或者问 Collie</span></a>` : ""}
            ${briefHTML(rows, pending, now)}
            ${timelineHTML(rows, now)}
            ${future.length ? `<section class="wb-agenda-later" aria-labelledby="wb-agenda-upcoming">
              <div class="wb-agenda-section"><h2 id="wb-agenda-upcoming">接下来几天</h2></div>
              <div class="wb-agenda-timeline">${future.map((row) => rowHTML(row, true)).join("")}</div>
            </section>` : ""}
          </div>
        </div>
        ${glanceHTML(glance)}
        ${detail ? window.collieWorkbenchTriage.render({ esc, ico, item: pending.get(detail) }) : ""}
      </div>`;
    }

    function updateMore() {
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
      if (active.matches("[data-wb-agenda-done]")) return () => target.querySelector("[data-wb-agenda-done]");
      if (!active.matches("a[href]")) return null;
      const href = active.getAttribute("href");
      const area = active.closest(".wb-agenda-scroll, .wb-agenda-glance, .wb-triage, .wb-agenda-mobile-glance");
      if (!area) return null;
      const selector = "." + area.classList[0];
      const links = [...area.querySelectorAll("a[href]")].filter((link) => link.getAttribute("href") === href);
      const index = links.indexOf(active);
      return () => [...target.querySelectorAll(`${selector} a[href]`)].filter((link) => link.getAttribute("href") === href)[index];
    }

    function paint({ resetDay = false, focusDetail = false } = {}) {
      if (!target) return;
      const html = content(new Date(), safeSnapshot());
      if (html === lastHTML) return;
      const offsets = scrollState();
      const focused = preserveFocus();
      target.innerHTML = lastHTML = html;
      for (const [selector, top, left] of offsets) {
        const node = target.querySelector(selector);
        if (!node) continue;
        if (!(resetDay && selector === ".wb-agenda-scroll")) node.scrollTop = top;
        node.scrollLeft = left;
      }
      updateMore();
      if (focusDetail) target.querySelector(".wb-triage")?.focus({ preventScroll: true });
      else focused?.()?.focus({ preventScroll: true });
    }

    function handleClick(event) {
      const nav = event.target.closest("[data-wb-agenda-day]");
      if (nav) {
        day = Number(nav.dataset.wbAgendaDay);
        briefOpen = false;
        paint({ resetDay: true });
      } else if (event.target.closest("[data-wb-agenda-done]")) {
        hideDone = !hideDone;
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

    function show(main, config, detailID = "") {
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
        }, 60_000);
      }
      const focusDetail = !!detailID && detailID !== detail;
      cfg = config;
      detail = detailID;
      paint({ focusDetail });
      if (newTarget) loadTimers();
    }

    function hide() {
      request?.abort();
      request = null;
      target?.removeEventListener("click", handleClick);
      window.removeEventListener("resize", updateMore);
      clearInterval(clock);
      clock = null;
      target = cfg = null;
      lastHTML = detail = "";
      day = 0;
      briefOpen = false;
      hideDone = true;
      timerState = "loading";
      timers = [];
    }

    return { show, hide, refresh: () => paint(), pendingCount: () => agendaItems(safeSnapshot(), []).pending.size };
  }

  window.collieWorkbenchToday = { mount };
})();
