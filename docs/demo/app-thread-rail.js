collieApp.register(function* (shared) {
  "use strict";
  yield {
    get refreshMainRail() { return refresh; },
  };

  const model = shared.threadRailModel;
  const $ = (s, el) => (0, shared.$)(s, el), $$ = (s, el) => (0, shared.$$)(s, el);
  const tx = (key, fallback, vars) => shared.tx(key, fallback, vars), esc = shared.esc, ico = shared.ico;
  const view = $("#v-collie"), viewer = $("#v-collie > .viewer"), thread = $("#super-thread");
  if (!view || !viewer || !thread) return;
  const make = (tag, className, id) => Object.assign(document.createElement(tag), { className, id });
  const state = {
    items: [], groups: [], active: 0, selected: -1, searchOpen: false,
    mobileOpen: false, mobileLooseAll: false, lockUntil: 0,
    ready: false, washes: null, filter: null, wasVisible: null, topicSig: "", lang: "",
  };
  const rail = make("nav", "thread-rail", "collie-rail");
  rail.setAttribute("aria-label", tx("rail.nav", "对话导航"));
  rail.innerHTML = `<div class="tr-tools" id="collie-rail-tools"><button type="button" class="tr-tool" data-rail-search></button><button type="button" class="tr-tool" data-rail-eye></button></div><div class="tr-dots" id="collie-rail-dots"></div><div class="tr-tip" id="collie-rail-tip" hidden></div>`;
  const dots = rail.querySelector("#collie-rail-dots"), tip = rail.querySelector("#collie-rail-tip"), tools = rail.querySelector("#collie-rail-tools");
  const sticky = make("div", "mobile-topic-sticky", "mobile-topic-sticky");
  const pill = make("button", "mobile-topic-pill", "mobile-topic-pill");
  pill.type = "button"; pill.setAttribute("aria-expanded", "false"); pill.setAttribute("aria-controls", "mobile-topic-panel");
  sticky.append(pill); viewer.prepend(sticky);
  const panel = make("div", "mobile-topic-panel", "mobile-topic-panel"); panel.hidden = true;
  const scrub = make("div", "mobile-topic-scrub", "mobile-topic-scrub");
  scrub.setAttribute("aria-hidden", "true"); scrub.hidden = true;
  scrub.innerHTML = `<div class="mts-bar" id="mts-bar"></div><div class="mts-preview" id="mts-preview" hidden></div>`;
  view.append(rail, panel, scrub);
  const scrubBar = scrub.querySelector("#mts-bar"), scrubTip = scrub.querySelector("#mts-preview");
  let tipTimer = 0, syncRAF = 0, pillStartX = null, pillSwiped = false, scrubbing = false, scrubIdx = -1;
  const reduced = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
  const visible = () => shared.view === "collie" && !view.hidden;
  const colorOf = (name) => {
    const color = shared.topicByName?.(name)?.color || shared.topicRuntime?.savedColors.get(name) || window.collieTopics?.colorOf(name);
    return color ? `var(--topic-${color})` : "var(--fg-3)";
  };
  const textOf = (row) => model.clean(row?.querySelector(".msg")?.textContent || row?.textContent);
  const itemKey = (it) => it?.flash?.dataset.id || it?.target?.dataset.id || `${it?.topic || ""}\0${it?.preview || ""}`;

  function collect() {
    const kids = [...thread.children].filter((el) => !el.classList.contains("pt-hide")), out = [];
    for (let i = 0; i < kids.length; i++) {
      const el = kids[i];
      if (shared.topicWashes && el.classList.contains("pt-seg")) {
        const topic = el.dataset.ptSeg || "", next = kids[i + 1], msg = next?.querySelector?.(".msg");
        out.push({ target: el, flash: msg || el, topic, color: colorOf(topic), preview: textOf(next) || topic });
        if (next?.classList.contains("mine")) i++;
        continue;
      }
      if (!el.classList.contains("mine")) continue;
      const topic = el.dataset.ptTopic || "", preview = textOf(el);
      if (!preview) continue;
      out.push({ target: el, flash: el.querySelector(".msg") || el, topic, color: topic ? colorOf(topic) : "", preview });
    }
    return out;
  }

  function replyOf(el) {
    let reply = "";
    for (let sib = el.nextElementSibling; sib; sib = sib.nextElementSibling) {
      if (sib.classList.contains("pt-hide")) continue;
      if (sib.classList.contains("mine")) break;
      if (sib.classList.contains("say")) reply = textOf(sib) || reply;
    }
    return reply;
  }

  function syncTools() {
    const search = tools.querySelector("[data-rail-search]"), eye = tools.querySelector("[data-rail-eye]");
    search.className = `tr-tool${state.searchOpen ? " on" : ""}`;
    search.setAttribute("aria-expanded", String(state.searchOpen)); search.setAttribute("aria-label", tx("rail.search", "搜索话题"));
    search.title = tx("rail.search", "搜索话题"); search.innerHTML = ico("search");
    const label = tx(shared.topicWashes ? "topic.hideWash" : "topic.showWash", shared.topicWashes ? "隐藏话题底色" : "显示话题底色");
    eye.className = `tr-tool${shared.topicWashes ? "" : " off"}`; eye.setAttribute("aria-pressed", String(!shared.topicWashes));
    eye.setAttribute("aria-label", label); eye.title = label; eye.innerHTML = ico(shared.topicWashes ? "droplet" : "droplet-off");
  }

  function refresh() {
    const items = collect(), shown = visible(), topicSig = [...(shared.topicRuntime?.topics.values() || [])].map((t) => `${t.name}:${t.color}:${t.state}:${t.count}:${t.latest}`).join("|");
    const unchanged = state.ready && state.washes === shared.topicWashes && state.filter === shared.topicFilter &&
      state.wasVisible === shown && state.topicSig === topicSig && state.lang === document.documentElement.lang &&
      state.items.length === items.length && state.items.every((it, i) => it.target === items[i].target && it.preview === items[i].preview && it.topic === items[i].topic && it.color === items[i].color);
    if (unchanged) { syncActive(true); return; }
    const selectedKey = itemKey(state.items[state.selected]);
    Object.assign(state, { items, ready: true, washes: shared.topicWashes, filter: shared.topicFilter, wasVisible: shown, topicSig, lang: document.documentElement.lang });
    state.selected = selectedKey ? items.findIndex((it) => itemKey(it) === selectedKey) : -1;
    state.groups = shared.topicWashes ? model.groupMain(state.items, tx("rail.other", "其他提问")) : [];
    const grouped = shared.topicWashes, hasRail = grouped ? state.groups.length > 0 : state.items.length >= 2;
    rail.hidden = !shown || !hasRail; scrub.hidden = !shown || state.items.length < 2;
    dots.innerHTML = grouped ? state.groups.map((g, i) => {
      const last = g.entries.at(-1);
      return `<button type="button" class="tr-dot${g.topic ? " is-topic" : ""}" data-rail-group="${i}" data-rail-idx="${last.idx}" style="--dot-c:${g.color}" aria-label="${esc(g.label)} (${g.entries.length})"><span class="tr-pip"></span></button>`;
    }).join("") : state.items.map((it, i) => `<button type="button" class="tr-dot" data-rail-idx="${i}" aria-label="${esc(it.preview)}"><span class="tr-pip"></span></button>`).join("");
    scrubBar.innerHTML = state.items.map((it) => `<span class="mts-seg" style="--tc:${it.color || "var(--fg-3)"}"></span>`).join("");
    syncTools(); syncActive(true);
    if (state.mobileOpen) renderMobilePanel();
    if (state.searchOpen) renderSearch(tip.querySelector(".tr-search-in")?.value || "");
  }

  function syncActive(force = false) {
    if (!state.items.length) { syncPill(); return; }
    if (!force && Date.now() < state.lockUntil) return;
    const rect = viewer.getBoundingClientRect(), atBottom = viewer.scrollHeight - viewer.scrollTop - viewer.clientHeight <= 24;
    const shown = model.visibleIndexes(state.items, { top: rect.top, bottom: rect.bottom, threadBottom: thread.getBoundingClientRect().bottom }, atBottom);
    if (state.selected >= 0 && !shown.has(state.selected)) state.selected = -1;
    const anchor = rect.top + rect.height * .34;
    let best = 0;
    state.items.forEach((it, i) => { const top = it.target?.getBoundingClientRect?.().top; if (top != null && top <= anchor) best = i; });
    if (atBottom) best = state.items.length - 1;
    state.active = best;
    [...dots.querySelectorAll(".tr-dot")].forEach((btn, i) => {
      if (shared.topicWashes) {
        const g = state.groups[i];
        btn.classList.toggle("is-visible", !!g?.entries.some((e) => shown.has(e.idx)));
        btn.classList.toggle("is-selected", !!g?.entries.some((e) => e.idx === state.selected));
      } else {
        btn.classList.toggle("is-visible", shown.has(i)); btn.classList.toggle("is-selected", i === state.selected);
      }
    });
    [...scrubBar.children].forEach((seg, i) => seg.classList.toggle("is-active", i === best));
    syncPill();
  }
  const scheduleSync = () => { if (!syncRAF) syncRAF = requestAnimationFrame(() => { syncRAF = 0; syncActive(); }); };

  function positionTip(btn) {
    tip.hidden = false;
    const rr = rail.getBoundingClientRect(), br = btn.getBoundingClientRect(), h = tip.offsetHeight || 64;
    const mid = br.top + br.height / 2 - rr.top;
    tip.style.top = `${Math.round(Math.max(h / 2, Math.min(rr.height - h / 2, mid)))}px`;
  }
  function soloTip(idx) {
    const it = state.items[idx]; if (!it) return false;
    tip.classList.remove("is-group", "is-search");
    const badge = `<span class="tr-tip-idx">${idx + 1}/${state.items.length}</span>`;
    const reply = replyOf(it.target);
    tip.innerHTML = reply
      ? `<div class="tr-tip-h"><span class="tr-tip-q">${esc(it.preview)}</span>${badge}</div><div class="tr-tip-body">${esc(reply)}</div>`
      : `<div class="tr-tip-h is-solo"><span class="tr-tip-body">${esc(it.preview)}</span>${badge}</div>`;
    return true;
  }
  function showTip(btn) {
    if (state.searchOpen || !btn?.dataset) return;
    clearTimeout(tipTimer);
    if (shared.topicWashes) {
      const g = state.groups[Number(btn.dataset.railGroup)]; if (!g) return;
      tip.classList.add("is-group"); tip.classList.remove("is-search");
      const filter = g.topic ? `<button type="button" class="tr-tip-filt${shared.topicFilter === g.topic ? " on" : ""}" data-rail-filter="${esc(g.topic)}">${esc(tx(shared.topicFilter === g.topic ? "topic.backToAll" : "rail.onlyTopic", shared.topicFilter === g.topic ? "返回全量" : "只看此话题"))}</button>` : "";
      const rows = [...g.entries].reverse().map((e) => `<button type="button" class="tr-tip-item${e.idx === state.active ? " is-active" : ""}" data-rail-idx="${e.idx}"><span class="tr-tip-n">${e.idx + 1}</span><span class="tr-tip-t">${esc(e.preview)}</span></button>`).join("");
      tip.innerHTML = `<div class="tr-tip-h"><span class="pt-dot" style="--tc:${g.color}"></span><span class="tr-tip-topic">${esc(g.label)}</span><span class="tr-tip-idx">${g.entries.length}</span>${filter}</div><div class="tr-tip-list">${rows}</div>`;
    } else if (!soloTip(Number(btn.dataset.railIdx))) return;
    positionTip(btn);
  }

  function renderSearch(raw) {
    const list = tip.querySelector(".tr-search-list"); if (!list) return;
    const q = model.clean(raw).toLowerCase(), seen = new Set(), rows = [];
    for (const g of model.groupMain(state.items, tx("rail.other", "其他提问"))) {
      if (g.topic) seen.add(g.topic);
      const hit = q ? [...g.entries].reverse().find((e) => e.preview.toLowerCase().includes(q)) : g.entries.at(-1);
      if (q && !g.label.toLowerCase().includes(q) && !hit) continue;
      const target = hit || g.entries.at(-1); if (!target) continue;
      const filter = g.topic ? `<button type="button" class="tr-tip-filt" data-rail-filter="${esc(g.topic)}">${esc(tx("rail.only", "只看"))}</button>` : "";
      rows.push(`<div class="tr-tip-row"><button type="button" class="tr-tip-item" data-rail-idx="${target.idx}"><span class="pt-dot" style="--tc:${g.color}"></span><span class="tr-tip-t"><strong>${esc(g.label)}</strong> · ${esc(target.preview)}</span></button>${filter}</div>`);
    }
    for (const t of shared.topicRuntime?.topics.values() || []) {
      if (seen.has(t.name) || (q && !t.name.toLowerCase().includes(q))) continue;
      rows.push(`<div class="tr-tip-row"><button type="button" class="tr-tip-item" data-rail-open="${esc(t.name)}"><span class="pt-dot" style="--tc:${colorOf(t.name)}"></span><span class="tr-tip-t"><strong>${esc(t.name)}</strong></span></button></div>`);
    }
    list.innerHTML = rows.join("") || `<div class="tr-search-empty">${esc(tx("rail.searchEmpty", "没有匹配的话题"))}</div>`;
  }
  function closeSearch() {
    if (!state.searchOpen) return;
    state.searchOpen = false; tip.hidden = true; tip.classList.remove("is-search"); syncTools();
  }
  function openSearch() {
    clearTimeout(tipTimer); state.searchOpen = true; syncTools();
    tip.classList.add("is-group", "is-search");
    tip.innerHTML = `<div class="tr-search-head"><input type="search" class="tr-search-in" placeholder="${esc(tx("rail.searchPlaceholder", "搜索话题或提问…"))}" aria-label="${esc(tx("rail.searchPlaceholder", "搜索话题或提问…"))}"></div><div class="tr-tip-list tr-search-list"></div>`;
    tip.hidden = false; renderSearch(""); tip.querySelector(".tr-search-in")?.focus({ preventScroll: true });
  }

  async function jump(idx) {
    const it = state.items[idx]; if (!it?.target?.isConnected || !visible()) return;
    closeMobile(); closeSearch(); tip.hidden = true;
    state.lockUntil = Date.now() + (reduced() ? 60 : 450);
    const controller = shared.mainChatScroll, landingEl = it.flash?.dataset.id ? it.flash : it.target, id = landingEl.dataset.id || "";
    if (controller) {
      const token = controller.beginNavigation("rail", id);
      try {
        const result = await controller.scrollToTarget(token, { el: it.target, align: "top", behavior: reduced() ? "auto" : "smooth" });
        if (result.cancelled || !visible()) return;
        if (id) controller.land(token, { mode: "anchor", id, viewportY: landingEl.getBoundingClientRect().top });
      } finally { controller.cancelNavigation(token); }
    } else it.target.scrollIntoView({ block: "start", behavior: reduced() ? "auto" : "smooth" });
    state.selected = idx; state.active = idx; shared.replayClass(it.flash || it.target, "flash"); syncActive(true);
    shared.captureViewScroll?.("collie", null, shared.navCur);
  }
  function filterTopic(name) { shared.selectTopicFilter?.(name); }

  function mobileTopics() {
    const grouped = model.groupMain(state.items, tx("rail.other", "其他提问"));
    const byName = new Map(grouped.map((g) => [g.topic, g])), all = [...(shared.topicRuntime?.topics.values() || [])];
    const mounted = new Set($$("#super-thread > [data-pt-topic]").map((el) => el.dataset.ptTopic));
    const inWin = [], hist = [];
    for (const t of all) {
      const g = byName.get(t.name), row = { topic: t.name, color: colorOf(t.name), idx: g?.entries.at(-1)?.idx ?? -1, preview: g?.entries.at(-1)?.preview || t.name };
      (mounted.has(t.name) ? inWin : hist).push(row);
    }
    return { inWin, hist, loose: (byName.get("")?.entries || []).reverse(), total: all.length };
  }
  function syncPill() {
    if (!shared.narrowMQ?.matches) return;
    const { inWin, loose, total } = mobileTopics();
    if (!visible() || (total === 0 && !shared.topicFilter && loose.length < 2)) { pill.hidden = true; return; }
    const it = state.items[state.active], name = shared.topicFilter || it?.topic || "";
    const pos = inWin.findIndex((t) => t.topic === name);
    const label = name || (it && total === 0 ? tx("rail.other", "其他提问") : tx("topic.allTopicsLabel", "全部话题"));
    const count = pos >= 0 ? `${pos + 1}/${total}` : String(total || loose.length);
    pill.hidden = false;
    const html = `<span class="pt-dot" style="--tc:${name ? colorOf(name) : "var(--fg-3)"}"></span><span class="mtp-name">${esc(label)}</span><span class="mtp-idx">${esc(count)}</span>${ico("chevron-down", "mtp-chev")}`;
    if (pill._html !== html) pill.innerHTML = pill._html = html;
  }
  function renderMobilePanel() {
    const { inWin, hist, loose, total } = mobileTopics();
    const eyeLabel = tx(shared.topicWashes ? "topic.hideWash" : "topic.showWash", shared.topicWashes ? "隐藏话题底色" : "显示话题底色");
    const head = `<div class="mtp-head"><span class="mtp-title">${esc(tx("topic.topicsCount", "话题 {n}", { n: total }))}</span>${shared.topicFilter ? `<button type="button" class="mtp-all" data-rail-filter="${esc(shared.topicFilter)}">${esc(tx("topic.backToAll", "返回全量"))}</button>` : ""}<button type="button" class="mtp-eye${shared.topicWashes ? "" : " off"}" data-rail-eye aria-label="${esc(eyeLabel)}" title="${esc(eyeLabel)}">${ico(shared.topicWashes ? "droplet" : "droplet-off")}</button></div>`;
    const topicRows = inWin.map((it) => `<div class="mtp-row${shared.topicFilter === it.topic ? " is-filtered" : ""}"><button type="button" class="mtp-jump" ${it.idx >= 0 && !shared.topicFilter ? `data-rail-idx="${it.idx}"` : `data-rail-filter="${esc(it.topic)}"`}><span class="pt-dot" style="--tc:${it.color}"></span><span class="mtp-main"><span class="mtp-t">${esc(it.topic)}</span><span class="mtp-sub">${esc(it.preview)}</span></span></button><button type="button" class="mtp-filter${shared.topicFilter === it.topic ? " on" : ""}" data-rail-filter="${esc(it.topic)}" aria-label="${esc(tx("rail.onlyTopic", "只看此话题"))}" title="${esc(tx("rail.onlyTopic", "只看此话题"))}">${ico("filter")}</button></div>`).join("");
    const shown = state.mobileLooseAll ? loose : loose.slice(0, 5), hidden = loose.length - shown.length;
    const looseRows = loose.length ? `<div class="mtp-sec">${esc(tx("rail.other", "其他提问"))} (${loose.length})</div>${shown.map((it) => `<div class="mtp-row"><button type="button" class="mtp-jump" data-rail-idx="${it.idx}"><span class="pt-dot" style="--tc:var(--fg-3)"></span><span class="mtp-main"><span class="mtp-t">${esc(it.preview)}</span></span></button></div>`).join("")}${hidden ? `<button type="button" class="qj-more" data-rail-more>${esc(tx("rail.expandEarlier", "展开更早的 {n} 条", { n: hidden }))}</button>` : ""}` : "";
    const histRows = hist.length ? `<div class="mtp-sec">${esc(tx("rail.historyTopics", "历史话题"))}</div>${hist.map((it) => `<div class="mtp-row"><button type="button" class="mtp-jump" data-rail-open="${esc(it.topic)}"><span class="pt-dot" style="--tc:${it.color}"></span><span class="mtp-main"><span class="mtp-t">${esc(it.topic)}</span></span></button></div>`).join("")}` : "";
    const html = `${head}<div class="mtp-list">${topicRows}${looseRows}${histRows || (total ? "" : `<div class="qj-empty">${esc(tx("rail.noQuestions", "还没有提问"))}</div>`)}</div>`;
    if (panel._html !== html) {
      const scroll = panel.querySelector(".mtp-list")?.scrollTop || 0;
      panel.innerHTML = panel._html = html;
      const list = panel.querySelector(".mtp-list"); if (list) list.scrollTop = scroll;
    }
    const vr = view.getBoundingClientRect(), pr = pill.getBoundingClientRect();
    view.style.setProperty("--mobile-topic-top", `${Math.round(pr.bottom - vr.top + 6)}px`);
  }
  function closeMobile() {
    state.mobileOpen = false; panel.hidden = true; pill.setAttribute("aria-expanded", "false");
  }

  dots.addEventListener("pointerover", (ev) => { if (ev.pointerType !== "touch") showTip(ev.target.closest("[data-rail-idx]") || {}); });
  dots.addEventListener("focusin", (ev) => showTip(ev.target.closest("[data-rail-idx]") || {}));
  dots.addEventListener("pointerenter", () => clearTimeout(tipTimer));
  tip.addEventListener("pointerenter", () => clearTimeout(tipTimer));
  rail.addEventListener("pointerleave", () => { if (!state.searchOpen) tipTimer = setTimeout(() => { tip.hidden = true; }, 140); });
  tools.addEventListener("pointerenter", () => { if (!state.searchOpen) { clearTimeout(tipTimer); tip.hidden = true; } });
  tools.addEventListener("focusin", () => { if (!state.searchOpen) { clearTimeout(tipTimer); tip.hidden = true; } });
  tools.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (ev.target.closest("[data-rail-search]")) state.searchOpen ? closeSearch() : openSearch();
    if (ev.target.closest("[data-rail-eye]")) shared.toggleTopicWashes?.();
  });
  dots.addEventListener("click", (ev) => { const b = ev.target.closest("[data-rail-idx]"); if (b) jump(Number(b.dataset.railIdx)); });
  dots.addEventListener("dblclick", (ev) => {
    const b = ev.target.closest("[data-rail-group]"); if (!b || !shared.topicWashes) return;
    const g = state.groups[Number(b.dataset.railGroup)]; if (g?.topic) { ev.preventDefault(); tip.hidden = true; filterTopic(g.topic); }
  });
  tip.addEventListener("input", (ev) => { if (ev.target.classList.contains("tr-search-in")) renderSearch(ev.target.value); });
  tip.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && state.searchOpen) { ev.preventDefault(); closeSearch(); }
    if (ev.key === "Enter" && ev.target.classList.contains("tr-search-in")) { const first = tip.querySelector(".tr-tip-item"); if (first) { ev.preventDefault(); first.click(); } }
  });
  tip.addEventListener("click", (ev) => {
    const filter = ev.target.closest("[data-rail-filter]"), open = ev.target.closest("[data-rail-open]"), to = ev.target.closest("[data-rail-idx]");
    if (filter) { closeSearch(); filterTopic(filter.dataset.railFilter); }
    else if (open) { closeSearch(); shared.openTopic?.(open.dataset.railOpen); }
    else if (to) jump(Number(to.dataset.railIdx));
  });
  pill.addEventListener("touchstart", (ev) => { if (ev.touches.length === 1) { pillStartX = ev.touches[0].clientX; pillSwiped = false; } }, { passive: true });
  pill.addEventListener("touchend", (ev) => {
    if (pillStartX == null || !ev.changedTouches.length) return;
    const dx = ev.changedTouches[0].clientX - pillStartX; pillStartX = null;
    if (Math.abs(dx) < 28) return;
    const { inWin } = mobileTopics(); if (inWin.length < 2) return;
    pillSwiped = true; closeMobile();
    const current = shared.topicFilter || state.items[state.active]?.topic || "", pos = inWin.findIndex((t) => t.topic === current);
    const base = pos >= 0 ? pos : inWin.length - 1, next = dx < 0 ? Math.min(inWin.length - 1, base + 1) : Math.max(0, base - 1), target = inWin[next];
    if (shared.topicFilter || target.idx < 0) filterTopic(target.topic); else jump(target.idx);
  }, { passive: true });
  pill.addEventListener("click", (ev) => {
    ev.stopPropagation(); if (pillSwiped) { pillSwiped = false; return; }
    state.mobileOpen = !state.mobileOpen;
    if (state.mobileOpen) renderMobilePanel();
    panel.hidden = !state.mobileOpen; pill.setAttribute("aria-expanded", String(state.mobileOpen));
  });
  panel.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (ev.target.closest("[data-rail-more]")) { state.mobileLooseAll = true; renderMobilePanel(); return; }
    if (ev.target.closest("[data-rail-eye]")) { shared.toggleTopicWashes?.(); renderMobilePanel(); return; }
    const filter = ev.target.closest("[data-rail-filter]"), open = ev.target.closest("[data-rail-open]"), to = ev.target.closest("[data-rail-idx]");
    if (filter) { closeMobile(); filterTopic(filter.dataset.railFilter); }
    else if (open) { closeMobile(); shared.openTopic?.(open.dataset.railOpen); }
    else if (to) jump(Number(to.dataset.railIdx));
  });
  function scrubAt(clientY) {
    const rect = scrubBar.getBoundingClientRect(); if (!rect.height || !state.items.length) return;
    scrubIdx = Math.floor(Math.max(0, Math.min(.9999, (clientY - rect.top) / rect.height)) * state.items.length);
    const it = state.items[scrubIdx]; if (!it) return;
    scrubTip.hidden = false;
    scrubTip.innerHTML = `<span class="pt-dot" style="--tc:${it.color || "var(--fg-3)"}"></span><span class="mts-name">${esc(it.topic || `#${scrubIdx + 1}`)}</span><span class="mts-sub">${esc(it.preview)}</span>`;
    [...scrubBar.children].forEach((seg, i) => seg.classList.toggle("is-active", i === scrubIdx));
  }
  function endScrub() {
    if (!scrubbing) return;
    scrubbing = false; scrub.classList.remove("is-scrubbing"); scrubTip.hidden = true;
    if (scrubIdx >= 0) jump(scrubIdx); scrubIdx = -1;
  }
  scrub.addEventListener("pointerdown", (ev) => { ev.preventDefault(); scrubbing = true; scrub.setPointerCapture?.(ev.pointerId); scrub.classList.add("is-scrubbing"); scrubAt(ev.clientY); });
  scrub.addEventListener("pointermove", (ev) => { if (scrubbing) scrubAt(ev.clientY); });
  scrub.addEventListener("pointerup", endScrub); scrub.addEventListener("pointercancel", endScrub);
  viewer.addEventListener("scroll", scheduleSync, { passive: true });
  document.addEventListener("click", (ev) => {
    if (state.searchOpen && !rail.contains(ev.target)) closeSearch();
    if (state.mobileOpen && !panel.contains(ev.target) && !pill.contains(ev.target)) closeMobile();
  });
  document.addEventListener("keydown", (ev) => { if (ev.key === "Escape" && state.mobileOpen && !shared.composing(ev)) { ev.preventDefault(); closeMobile(); pill.focus(); } });
  shared.narrowMQ?.addEventListener?.("change", () => { closeMobile(); closeSearch(); refresh(); });
  addEventListener("resize", scheduleSync);
  refresh();
});
