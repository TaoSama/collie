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

  const titleLine = (raw, max) => window.collieWorkbenchText.title(raw, max);
  const compact = (raw, max) => window.collieWorkbenchText.line(raw, max);

  const itemPath = (id) => "#/wb/_/item/" + encodeURIComponent(id);

  function decisionItem(pending, entry) {
    const id = pending.id;
    const terminal = !!entry?.ask;
    const task = pending.task || entry?.ref;
    const title = titleLine(pending.summary || entry?.text) || "等待确认";
    const quote = entry?.re?.text ? { who: entry.re.who, text: entry.re.text } : null;
    const context = task ? [{ label: "任务", text: task }] : [];
    if (Array.isArray(pending.context)) {
      context.push(...pending.context.filter((fact) =>
        typeof fact?.label === "string" && typeof fact.text === "string" &&
        (fact.meta === undefined || typeof fact.meta === "string")
      ));
    }
    return {
      id, title, at: pending.at, due: pending.due, kind: "need",
      source: terminal ? "Collie · 会话确认" : task ? "Collie · 任务确认" : "Collie · 待确认",
      suggestion: pending.options?.length || entry?.ask?.choices?.length ? "需要你在原决策里选择" : "需要你查看原决策",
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

  function agendaItems(snapshot, timers, now = new Date()) {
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
        rows.push({ at: entry.at, title: titleLine(entry.text), source: compact(entry.ref, 28) || "Collie · 事件", kind: "alert", href: "#/collie", suggestion: "从对话查看异常记录", action: "查看" });
      }
    }
    for (const timer of timers) {
      const base = { title: titleLine(timer.text), href: "#/auto", attrs: ' data-wb-link="auto:timers"' };
      if (timer.last_run) rows.push({ ...base, at: timer.last_run, source: "定时 · 已触发", kind: "done" });
      if (timer.enabled && timer.next_run) {
        rows.push({ ...base, at: timer.next_run, kind: "event", source: "定时",
          suggestion: "在定时页查看执行安排", action: "查看", });
      }
    }
    let active = 0;
    for (const item of pending.values()) {
      const review = snapshot.triageReview?.[item.id];
      if (review?.state === "done" && Number.isFinite(review.at) && review.at > 0) {
        item.review = review;
        rows.push({ id: item.id, title: item.title, at: review.at, kind: "done", source: item.source + " · 已整理", href: itemPath(item.id) });
      } else if (review?.state === "snoozed" && Number.isFinite(review.at) && review.at > 0) {
        const later = review.at > now.getTime();
        if (later) item.review = review;
        else active++;
        rows.push({ ...item, at: review.at, kind: later ? "snoozed" : "need", tag: later ? "稍后" : item.tag,
          href: itemPath(item.id), actionHref: item.href, action: "打开" });
      } else {
        active++;
        rows.push({ ...item, href: itemPath(item.id), actionHref: item.href, action: "打开" });
      }
    }
    const ordered = rows.map((row) => ({ ...row, date: new Date(row.at) }))
      .filter((row) => row.title && Number.isFinite(row.date.getTime()))
      .sort((a, b) => a.date - b.date);
    return { ordered, pending, active };
  }

  function mount({ api, esc, ico, snapshot, arrange }) {
    let target = null, cfg = null, detail = "", day = 0, briefOpen = false, hideDone = true;
    let futureOpen = false, request = null, timerState = "loading", timers = [], lastHTML = "", clock = null;
    const safeSnapshot = () => {
      const { pending, entries, workers, router, metrics, inbox, triageReview, timers } = snapshot() || {};
      return { pending: pending || [], entries: entries || [], workers: workers || [], router, metrics, inbox, triageReview, timers };
    };

    function daysHTML(className) {
      return `<nav class="${className}" aria-label="选择日期">${["昨天", "今天", "明天"].map((label, i) =>
        `<button type="button" data-wb-agenda-day="${i - 1}" aria-label="${label}" aria-pressed="${day === i - 1}">${label}</button>`
      ).join("")}</nav>`;
    }

    function rowHTML(row, longDate = false) {
      const tag = row.tag || (row.kind === "alert" ? "告警" : "");
      const selected = row.id === detail;
      const suggestion = row.suggestion ? `<span class="wb-agenda-suggestion">${ico("sparkles")}<span>${esc(row.suggestion)}</span>
        <a class="wb-agenda-action" href="${row.actionHref || row.href}"${row.attrs || ""} aria-label="${esc(row.action + " " + row.title)}">${row.action}</a>
      </span>` : "";
      return `<div class="wb-agenda-row is-${row.kind}${selected ? " is-selected" : ""}">
        <time datetime="${row.date.toISOString()}">${longDate ? `${row.date.getMonth() + 1}/${row.date.getDate()}` : timeFormat.format(row.date)}</time>
        <span class="wb-agenda-rail" aria-hidden="true"></span>
        <div class="wb-agenda-row-body">
          <div class="wb-agenda-row-title">
            <a class="wb-agenda-row-link" href="${row.href}"${row.attrs || ""}${selected ? ' aria-current="true"' : ""}>${esc(row.title)}</a>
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
      const domain = arrange(cfg).map((group) => ({
        title: group.title,
        rows: (Array.isArray(state.metrics?.[group.id]) ? state.metrics[group.id] : [])
          .filter((reading) => typeof reading?.label === "string" && (typeof reading.value === "string" || Number.isFinite(reading.value)))
          .map((reading) => ({
            title: compact(reading.label, 26), value: compact(String(reading.value), 30), kind: reading.kind,
            href: /^#\//.test(reading.href || "") ? reading.href : "",
            linkKey: Object.hasOwn(window.collieWorkbench.LINKS, reading.linkKey) ? reading.linkKey : "",
            tone: ["warn", "alert", "error", "bad", "danger"].includes(reading.tone) ? "warn" : "",
          }))
          .filter((reading) => reading.title && reading.value),
      })).filter((group) => group.rows.length);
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
        domain.push({ title: "Collie", rows: counts });
      }
      return domain;
    }

    function readingHTML(row) {
      const tag = row.href ? "a" : "span";
      return `<${tag} class="wb-agenda-reading"${row.href ? ` href="${esc(row.href)}"` : ""}${row.linkKey ? ` data-wb-link="${esc(row.linkKey)}"` : ""}>
        <span>${esc(row.title)}</span><span${row.tone ? ' class="wb-agenda-alert"' : ""}>${esc(row.value)}</span>
      </${tag}>`;
    }

    const isSpend = (row) => row.kind === "metric" && /^(?:本月)?支出$/u.test(row.title);

    function budgetPairs(rows) {
      const rates = new Map();
      for (const row of rows) {
        if (row.kind !== "metric" || row.title !== "预算使用率" || !row.href.startsWith("#/wb/")) continue;
        const percent = row.value.match(/^(\d+(?:\.\d+)?)\s*[%％]$/u);
        const value = percent ? Number(percent[1]) : NaN;
        if (Number.isFinite(value) && !rates.has(row.href)) {
          rates.set(row.href, { row, value: Math.min(value, 100) });
        }
      }
      const budgets = new Map(), renderedRates = new Set();
      for (const row of rows) {
        const rate = isSpend(row) && rates.get(row.href);
        if (!rate || renderedRates.has(rate.row)) continue;
        budgets.set(row, rate);
        renderedRates.add(rate.row);
      }
      return { budgets, renderedRates };
    }

    function budgetHTML(spend, rate) {
      return `<a class="wb-agenda-budget" href="${esc(spend.href)}">
        <span>${esc(spend.title)}</span>
        <strong>${esc(spend.value)}</strong>
        <progress max="100" value="${rate.value}" aria-label="${esc(rate.row.title)}" aria-valuetext="${esc(rate.row.value)}"></progress>
        <span>${esc(rate.row.title)} ${esc(rate.row.value)}</span>
      </a>`;
    }

    function glanceHTML(glance) {
      return `<aside class="wb-agenda-glance" aria-label="一眼概览">${glance.map((group) => {
        const { budgets, renderedRates } = budgetPairs(group.rows);
        const readings = group.rows.map((row) => {
          if (renderedRates.has(row)) return "";
          const rate = budgets.get(row);
          return rate ? budgetHTML(row, rate) : readingHTML(row);
        }).join("");
        return `<section><h2>${esc(group.title)}</h2>${readings}</section>`;
      }).join("")}</aside>`;
    }

    function mobileGlanceHTML(glance) {
      const collie = glance.find((group) => group.title === "Collie");
      const representatives = glance.filter((group) => group !== collie).map((group) =>
        group.rows.find((row) => row.tone) || group.rows.find(isSpend) || group.rows[0]
      ).slice(0, 3);
      const collieRows = ["待你确认", "正在运行", "上下文"].map((title) =>
        collie.rows.find((row) => row.title === title)
      ).filter(Boolean);
      return `<section class="wb-agenda-mobile-glance" aria-label="一眼概览">${[...representatives, ...collieRows].slice(0, 4).map(readingHTML).join("")}</section>`;
    }

    function briefHTML(rows, pending, now, future, state) {
      const needs = rows.filter((row) => row.kind === "need");
      const first = needs[0];
      const earlier = day === 0 ? Math.max(0, pending - needs.length) : 0;
      const shortLink = (row) => {
        const label = window.collieWorkbenchText.briefTitle(row.title) || (row.kind === "event" ? "查看定时" : "查看待确认事项");
        return `<a href="${row.href}"${row.attrs || ""}>${esc(label)}</a>`;
      };
      const least = first
        ? `时间线有 ${needs.length} 件待你确认，最早的一件来自 ${timeFormat.format(first.date)}，可以先看 ${shortLink(first)}`
        : "这天的时间线暂无待确认记录";
      const pendingSentence = least + (earlier ? `，另有 <a href="#/collie">${earlier} 件较早的事</a>待确认。` : "。");

      const scheduled = rows.filter((row) => row.kind === "event" && row.date > now);
      const next = scheduled[0] || future.find((row) => row.kind === "event");
      let scheduleSentence = timerState === "loading" ? "正在读取定时安排。" : "暂时无法读取定时安排。";
      if (timerState === "ready") {
        if (scheduled.length) {
          scheduleSentence = `这天还有 ${scheduled.length} 项定时，最近的一项 ${timeFormat.format(next.date)} 触发：${shortLink(next)}。`;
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
        ? `<a href="#/auto" data-wb-link="auto:inbox">收件箱</a>有 ${state.inbox.unread} 个未读会话` : "";
      const activitySentence = [currentWork, unread, alerts ? `时间线记录了 ${alerts} 条运行异常` : ""].filter(Boolean).join("，");
      const sources = ["待确认", timerState === "ready" ? "定时" : "", "任务状态", hasInboxCount ? "收件箱" : ""].filter(Boolean).join("、");
      return `<section class="wb-agenda-brief${briefOpen ? " is-expanded" : ""}" aria-label="Collie 概况">
        <div class="wb-agenda-brief-label">${ico("sparkles")}<span>Collie · ${["昨日", "今日", "明日"][day + 1]}简报</span><span class="wb-agenda-brief-sources">· 读取了${sources}</span></div>
        <p tabindex="-1">${pendingSentence}<br>${scheduleSentence}${activitySentence ? "<br>" + activitySentence + "。" : ""}</p>
        <button type="button" data-wb-agenda-brief aria-expanded="${briefOpen}" hidden>更多</button>
      </section>`;
    }

    function content(now, state) {
      const { ordered, pending, active } = agendaItems(state, state.timers || timers, now);
      const start = dayStart(now, day), end = dayStart(now, day + 1);
      const rows = ordered.filter((row) => row.date >= start && row.date < end);
      const future = day === 0 ? ordered.filter((row) => row.date >= end && row.date < dayStart(now, 8)) : [];
      const glance = glanceData(state, active);
      const needs = rows.filter((row) => row.kind === "need").length;
      const sub = needs ? `还有 ${needs} 件事需要你确认` : ["昨天 · 已记录", "今天 · 无待确认条目", "明天 · 已知安排"][day + 1];
      return `<div class="wb-agenda${detail ? " is-detail" : ""}">
        <div class="wb-agenda-scroll">
          ${daysHTML("wb-agenda-mobile-days")}
          <div class="wb-agenda-page">
            <header class="wb-agenda-head"><h1>${dateText(start)}</h1>${daysHTML("wb-agenda-days")}</header>
            <p class="wb-agenda-sub">${sub}</p>
            ${day === 0 ? `${mobileGlanceHTML(glance)}<a class="wb-agenda-capture" href="#/collie" aria-label="打开 Collie 对话">${ico("plus")}<span>记一笔、加个待办，或者问 Collie</span></a>` : ""}
            ${briefHTML(rows, active, now, future, state)}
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
      if (target) window.collieWorkbenchTriage.sync?.(target);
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
      if (active.matches("[data-wb-agenda-later]")) return () => target.querySelector("[data-wb-agenda-later]");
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
      futureOpen = false;
      timerState = "loading";
      timers = [];
    }

    return {
      show, hide, refresh: () => paint(),
      pendingCount: () => agendaItems(safeSnapshot(), []).active,
      item: (id) => agendaItems(safeSnapshot(), []).pending.get(id),
    };
  }

  window.collieWorkbenchToday = { mount };
})();
