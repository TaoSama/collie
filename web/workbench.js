// The workbench (工作台): pages the human pins, grouped in a navigation of
// its own. A web page is embedded when its site allows it, else it is a card
// that opens a new tab; a shortcut opens one of Collie's own pages. Each
// module says what it gives agents: nothing, a read on demand, or a daily
// snapshot the dream turns into memory (workbench.go).
(() => {
  // Shortcut targets → [view, tab, label]; the hub keeps the same list (wbLinks).
  const LINKS = {
    "auto:inbox": ["auto", "inbox", "自动化 · 收件箱"],
    "auto:events": ["auto", "events", "自动化 · 事件"],
    "auto:timers": ["auto", "timers", "自动化 · 定时"],
    "auto:memory": ["auto", "memory", "自动化 · 记忆"],
    "auto:hooks": ["auto", "hooks", "自动化 · 接入"],
    "devices:machines": ["devices", "machines", "设备 · 电脑"],
    "devices:connect": ["devices", "connect", "设备 · 连接"],
  };
  const SHARE = { off: "不给", read: "按需读", keep: "沉淀" };
  const SHARE_HINT = {
    off: "Agent 看不到这个模块",
    read: "Collie 和它派出的 worker 可以用 collie wb read 现取",
    keep: "另外每天存一份快照，做梦时提炼进 Collie 的记忆",
  };
  const ID_RE = /^[a-z0-9][a-z0-9-]{0,31}$/;
  const FRAME_SANDBOX = "allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-downloads";
  const FRAME_ALLOW = "geolocation; clipboard-write; fullscreen";
  const DEFAULT_ICON = { web: "🌐", link: "↗" };
  const LINK_ICON = {
    "auto:inbox": "inbox",
    "auto:events": "zap",
    "auto:timers": "alarm-clock",
    "auto:memory": "brain",
    "auto:hooks": "webhook",
    "devices:machines": "monitor",
    "devices:connect": "smartphone",
  };
  // Legacy emojis saved by earlier defaultWBConfig() are drawn with Lucide
  // line icons so built-in shortcuts match the rest of the interface.
  const LEGACY_LINK_EMOJI = { "auto:inbox": "📥", "auto:timers": "⏰", "auto:memory": "🧠", "devices:machines": "🖥" };
  // arrange lists the groups in order, each with its modules in order.
  function arrange(cfg) {
    const groups = (cfg.groups || []).map((g) => ({ ...g, modules: [] }));
    const byId = new Map(groups.map((g) => [g.id, g]));
    for (const m of cfg.modules || []) (byId.get(m.group) || groups[0])?.modules.push(m);
    return groups;
  }

  // freeId makes an id for a new module or group from a URL's host or a
  // title, unused among taken.
  function freeId(seed, taken, fallback = "m") {
    let base = "";
    try { base = new URL(seed).hostname.split(".")[0]; } catch { base = String(seed || ""); }
    base = base.toLowerCase().replace(/[^a-z0-9-]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 24);
    if (!ID_RE.test(base)) base = fallback;
    let id = base, n = 2;
    while (taken.has(id)) id = `${base}-${n++}`;
    return id;
  }

  // shift moves module id one place within its group (dir -1 or 1).
  function shift(cfg, id, dir) {
    const mods = cfg.modules, i = mods.findIndex((m) => m.id === id);
    if (i < 0) return cfg;
    for (let j = i + dir; j >= 0 && j < mods.length; j += dir) {
      if (mods[j].group === mods[i].group) { [mods[i], mods[j]] = [mods[j], mods[i]]; break; }
    }
    return cfg;
  }

  const host = (u) => { try { return new URL(u).host; } catch { return ""; } };

  function mount(app) {
    const { toast, esc, ask, openLink } = app;
    const api = (path, options) => app.api(path, { ...options, hub: false });
    const busy = app.busy || (() => {});
    const goHome = app.goHome || ((replace) => { if (replace) location.replace("#/wb"); else location.hash = "#/wb"; });
    const $ = (s) => document.querySelector(s);
    const ico = (name, fb = "") => window.collieIcons?.svg(name) || fb;
    let cfg = null, cur = "", seq = 0, frame = null, coldView, saving = false;
    const { inboxPath, messagesPage, completedTasksPage, pages, shell } = window.collieWorkbenchShell;
    const views = window.collieWorkbenchViews.mount({ api, esc, ico });
    const switcher = $("#wb-switcher");
    $("#wb-switcher [data-wb-close-switcher]").innerHTML = ico("x");
    const canRead = (m) => m?.ext_view?.capabilities?.includes("read");
    const readable = (m) => !!(m?.feed || (canRead(m) && m.ext_view.state === "ready"));
    async function load() {
      cfg = await api("/api/wb");
      return cfg;
    }
    const mod = (id) => cfg?.modules.find((m) => m.id === id);
    const isLegacyLinkIcon = (m) => m?.kind === "link" && (!m.icon || m.icon === LEGACY_LINK_EMOJI[m.url]);
    function icon(m) {
      if (isLegacyLinkIcon(m)) return ico(LINK_ICON[m.url] || "layout-dashboard", esc(DEFAULT_ICON.link));
      if (!m.icon && m.kind === "extension") return ico("layout-dashboard", "▦");
      if (!m.icon && m.kind === "web") return ico("globe", esc(DEFAULT_ICON.web));
      return esc(m.icon || DEFAULT_ICON[m.kind] || "•");
    }
    const href = (m) => m.kind !== "link" ? "#/wb/" + encodeURIComponent(m.id)
      : m.url === "auto:inbox" ? inboxPath : "#/" + (LINKS[m.url]?.[0] || "collie");
    const linkAttr = (m) => m.kind === "link" && m.url !== "auto:inbox" ? ` data-wb-link="${esc(m.url)}"` : "";
    const layout = shell({ $, esc, ico, icon, href, linkAttr, host, arrange, share: SHARE, links: LINKS, states: views.states, canRead, readable });
    const detailID = () => cur.match(/^_\/item\/([a-z0-9-]+)$/)?.[1] || "";
    const onAgenda = () => !cur || !!detailID() || cur === completedTasksPage;
    const rawSnapshot = app.agenda || (() => ({}));
    const readouts = window.collieWorkbenchReadouts.mount({
      api, snapshot: rawSnapshot, load: app.load, isToday: onAgenda, onChange: () => { if (cfg) render(); },
    });
    const agendaInputs = () => ({ ...(app.agendaInputs || rawSnapshot)(), triageReview: review.state() });
    const inboxUnread = () => readouts.inboxUnread(app.inbox ? app.inbox() : rawSnapshot().inbox);
    const snapshot = () => {
      const state = { ...rawSnapshot(readouts.workerProgress()), triageReview: review.state() };
      return { ...state, ...readouts.project(cfg, state) };
    };
    const agendaAPI = (path, options) => path === "/api/super/timers" && app.load ? app.load("timers") : api(path, options);
    const agenda = window.collieWorkbenchToday.mount({
      api: agendaAPI, esc, ico, snapshot, arrange, href, linkAttr,
      completedTasks: app.completedTasks, loadCompletedTasks: app.loadCompletedTasks, openTaskFile: app.openTaskFile,
    });
    const review = window.collieWorkbenchTools.mount({
      api, $, esc, ico, toast, ask, busy, share: SHARE, viewport: app.narrowViewport,
      storage: app.review, item: (id) => agenda.prepare(agendaInputs(), false).items.pending.get(id),
      module: () => mod(cur), readable, route: () => cur, active: (id) => id === detailID(), goHome, refresh: refreshAgenda,
      read: (id, signal) => api(`/api/super/wb/read/${encodeURIComponent(id)}?human=1`, { signal }),
      send: (m, text) => api("/api/super/say", { body: { text: `来自工作台「${m.title}」的数据：\n\n${text}` } }),
      confirm: views.confirm,
    });
    function updateShell(m, todayCount, unread, messageCount = app.inboxCount()) {
      review.syncPage(readable(m) ? m : null);
      $("#v-wb").classList.toggle("wb-triage-open", !!detailID());
      layout.update(cfg, cur, m, { agenda: onAgenda(), todayCount,
        inboxUnread: unread, messageCount,
        messageMeta: cur === messagesPage ? app.messageMeta() : "" });
    }
    // A module kept by the hub opens through a ticket (workbench_proxy.go):
    // the frame, or a new tab, gets its address when it opens.
    async function enterURL(m) { return (await api("/api/wb/enter", { body: { id: m.id } })).url; }
    async function openTab(m) {
      if (!m.hub_login) { window.open(m.url, "_blank", "noopener,noreferrer"); return; }
      const w = window.open("", "_blank"); // before the await, or it counts as a popup
      if (w) w.opener = null;
      try { const url = await enterURL(m); if (w) w.location = url; } catch (err) { w?.close(); toast(err.message, "attn"); }
    }

    function pageHTML(m) {
      if (m.embed === "iframe") return views.frameHTML(m, FRAME_SANDBOX, FRAME_ALLOW);
      const snap = m.snap_at ? `最近一次快照 ${new Date(m.snap_at).toLocaleString()}` : "";
      return `<div class="wb-link-card">
        <div class="wb-web-icon">${icon(m)}</div><h1>${esc(m.title)}</h1>
        <p class="muted">${esc(host(m.url))} 在新标签里打开（网站不允许被嵌入时用这种方式）。</p>
        <button type="button" class="btn primary" data-wb-open>在新标签打开</button>
        <p class="muted wb-share-line">给 Agent：${SHARE[m.share]}${snap ? " · " + esc(snap) : ""}${m.snap_err ? ` · <span class="wb-err">${esc(m.snap_err)}</span>` : ""}</p></div>`;
    }

    function render(prefetched = null) {
      const page = pages[cur], m = mod(cur);
      const today = onAgenda();
      if (!today && !page && (!m || m.kind === "link")) { goHome(true); return; }
      const overview = cur === "_/modules" || cur === "_/overview";
      const data = today || overview ? snapshot() : null;
      const prepared = agenda.prepare(data || agendaInputs(), today);
      const messageCount = app.inboxCount();
      updateShell(m, prepared.items.active, data ? data.inbox.unread : inboxUnread(), messageCount);
      const main = $("#wb-main");
      if (cur === messagesPage) {
        if (main._key !== cur) { unmountView(); main.replaceChildren(); main._key = cur; }
        return;
      }
      if (today) {
        if (main._key !== "agenda") { unmountView(); main._key = "agenda"; main.scrollTop = 0; }
        agenda.show(main, cfg, detailID(), cur === completedTasksPage, prepared);
        return;
      }
      const key = m ? JSON.stringify(m) : JSON.stringify([cur, cfg, overview && data?.metrics, overview && data?.moduleMetrics, overview && data?.collie]);
      if (main._key === key) return;
      const keepScroll = main._wbPage === cur;
      unmountView();
      main._key = key;
      main._wbPage = cur;
      if (!keepScroll) main.scrollTop = 0;
      if (m?.kind === "extension") {
        views.showExtension(m, main, prefetched);
      } else {
        main.innerHTML = m ? pageHTML(m) : layout.pageHTML(cfg, cur, { ...data, messageCount });
        if (m?.embed === "iframe") frame = views.mountFrame(main, m, enterURL);
      }
    }
    function unmountView() {
      agenda.hide();
      frame?.close();
      frame = null;
      views.hideExtension();
    }

    async function open(id) {
      if (switcher.open) switcher.close();
      add.close();
      review.closeSnooze();
      const previous = cur;
      cur = id || "";
      const mine = ++seq;
      coldView?.controller.abort();
      coldView = null;
      let prefetched;
      const renderedConfig = cfg && (onAgenda() || pages[cur] || mod(cur)) ? JSON.stringify(cfg) : null;
      if (renderedConfig !== null) render();
      else {
        unmountView();
        updateShell(null, agenda.prepare(agendaInputs(), false).items.active, inboxUnread());
        $("#wb-main")._key = "";
        $("#wb-main").innerHTML = '<p class="panel-intro">正在加载工作台…</p>';
        // Extension routes carry a distinct ID, so the view can load while
        // the list still resolves its title, permissions and navigation.
        if (/^ext-[a-f0-9]{28}$/.test(cur)) prefetched = coldView = views.prefetch(cur);
      }
      try {
        const next = await api("/api/wb");
        if (mine === seq) {
          cfg = next;
          if (onAgenda() || cur === "_/modules" || cur === "_/overview") readouts.open(cfg, cur === "" || cur === completedTasksPage);
          else readouts.close();
          const use = prefetched && mod(cur)?.kind === "extension";
          if (!use) prefetched?.controller.abort();
          if (previous !== cur || renderedConfig !== JSON.stringify(next)) render(use ? prefetched : null);
        }
      } catch (err) {
        prefetched?.controller.abort();
        if (mine === seq) { review.syncPage(null); unmountView(); $("#wb-main")._key = ""; $("#wb-main").innerHTML = `<p class="panel-intro">${esc(err.message)}</p>`; }
      } finally {
        if (coldView === prefetched) coldView = null;
      }
    }
    function close() {
      seq++;
      cur = "";
      coldView?.controller.abort();
      coldView = null;
      if (switcher.open) switcher.close();
      add.close();
      review.close();
      readouts.close();
      unmountView();
      const main = $("#wb-main");
      main.innerHTML = ""; main._key = ""; main._wbPage = ""; // let an embedded page go
    }

    async function save(next, purge = [], redraw = true) {
      if (saving) throw new Error("工作台正在保存，请稍后再试");
      saving = true;
      try {
        cfg = await api("/api/wb", { body: { groups: next.groups, modules: next.modules, purge } });
        $("#wb-main")._key = "";
        if (redraw) render();
      } finally { saving = false; }
    }
    const clone = () => ({
      groups: cfg.groups.map((g) => ({ ...g })),
      modules: cfg.modules.map(({ has_token, cookies, snap_at, snap_err, ext_view, title_override, ...m }) =>
        m.kind === "extension" ? { ...m, title: title_override || "", icon: "" } : m),
    });
    const add = window.collieWorkbenchAdd.mount({
      $, esc, ico, links: LINKS, config: () => cfg, clone, save, freeId, href, toast,
      editWeb: (group, resume) => editModule(null, group, resume),
    });
    // ── the module sheet: add or edit one module
    const dlg = $("#wb-edit");
    let editing = null; // the module being edited, or null for a new one
    let probeSeq = 0, embedTouched = false, submitting = false;
    function field(name) { return dlg.querySelector(`[name="${name}"]`); }
    function setSeg(name, v) { dlg.querySelectorAll(`[data-seg="${name}"] button`).forEach((b) => b.classList.toggle("on", b.dataset.v === v)); }
    const segVal = (name) => dlg.querySelector(`[data-seg="${name}"] button.on`)?.dataset.v;
    function syncOrderBtns() {
      if (!editing || !cfg) return;
      const same = cfg.modules.filter((x) => x.group === editing.group);
      const idx = same.findIndex((x) => x.id === editing.id);
      $("#wb-up").disabled = idx <= 0;
      $("#wb-down").disabled = idx < 0 || idx >= same.length - 1;
    }
    function syncForm() {
      const web = (editing?.kind || "web") === "web";
      dlg.querySelectorAll(".wb-web").forEach((el) => (el.hidden = !web));
      dlg.querySelectorAll(".wb-sharing").forEach((el) => (el.hidden = !web && !canRead(editing)));
      dlg.querySelector(".wb-icon-f").hidden = editing?.kind === "extension";
      const share = segVal("share") || "off";
      $("#wb-share-hint").textContent = SHARE_HINT[share];
      $("#wb-keep-every").hidden = share !== "keep";
      $("#wb-hub-f").hidden = !web || !cfg?.proxy;
    }
    function editModule(m, group = "", resume = false) {
      if (resume && !editing) {
        field("group").value = group;
        field("group").dispatchEvent(new Event("change", { bubbles: true }));
        dlg.showModal();
        return;
      }
      editing = m || null;
      probeSeq++;
      embedTouched = false;
      $("#wb-edit-title").textContent = m ? "设置 · " + m.title : "添加模块";
      $("#wb-web-source-tabs").hidden = !!m;
      field("title").value = m?.kind === "extension" ? m.title_override || "" : m?.title || "";
      field("title").placeholder = m?.ext_view?.title || "";
      field("icon").value = isLegacyLinkIcon(m) ? "" : (m?.icon || "");
      field("icon").placeholder = (m?.kind || "web") === "link" ? "默认" : "🌐";
      field("url").value = m?.url || "";
      field("feed").value = m?.feed || "";
      field("token").value = "";
      field("token").placeholder = m?.has_token ? "已设置，留空不改" : "可选：网站给的只读 token";
      field("clear-token").checked = false;
      $("#wb-clear-row").hidden = !m?.has_token;
      field("sensitive").checked = !!m?.sensitive;
      field("sensitive").disabled = !!m?.ext_view?.sensitive;
      field("hub-login").checked = !!m?.hub_login;
      field("logout").checked = false;
      $("#wb-logout-row").hidden = !m?.cookies;
      $("#wb-cookies").textContent = m?.cookies || 0;
      field("every").value = m?.every || "";
      field("group").innerHTML = (m ? "" : '<option value="">默认分组</option>') + cfg.groups.map((g) => `<option value="${esc(g.id)}">${esc(g.title)}</option>`).join("");
      field("group").value = m?.group || group;
      field("group").dispatchEvent(new Event("change", { bubbles: true })); // the picker shows it
      setSeg("embed", m?.embed || "tab");
      setSeg("share", m?.share || "off");
      $("#wb-probe-note").textContent = "";
      $("#wb-edit-error").textContent = "";
      $("#wb-del").hidden = $("#wb-up").hidden = $("#wb-down").hidden = !m;
      syncOrderBtns();
      syncForm();
      dlg.showModal();
    }
    async function probe() {
      const url = field("url").value.trim();
      if (!url) return;
      const mine = ++probeSeq;
      const btn = $("#wb-probe");
      busy(btn, true);
      $("#wb-probe-note").textContent = "检测中…";
      try {
        const p = await api("/api/wb/probe", { body: { url } });
        if (mine !== probeSeq || !dlg.open) return; // another URL or module since
        if (!embedTouched) setSeg("embed", p.embed);
        $("#wb-probe-note").textContent = p.embed === "iframe" ? "可以嵌入"
          : `不能嵌入（${p.reason}），会在新标签打开` + (p.same ? "。这像是你自己的站点：让它的响应头带上 frame-ancestors " + location.origin + " 就能嵌进来" : "");
      } catch (err) { if (mine === probeSeq) $("#wb-probe-note").textContent = err.message; }
      finally { if (mine === probeSeq) busy(btn, false); }
    }
    async function submit() {
      if (submitting) return;
      const saveBtn = dlg.querySelector('button[value="save"]');
      submitting = true;
      busy(saveBtn, true);
      try {
        const next = clone();
        const v = { title: field("title").value.trim(), icon: field("icon").value.trim(), group: field("group").value || next.groups[0]?.id || "" };
        let id = editing?.id;
        if (!editing || editing.kind === "web") {
          Object.assign(v, {
            kind: "web", url: field("url").value.trim(), embed: segVal("embed") || "tab", feed: field("feed").value.trim(),
            share: segVal("share") || "off", sensitive: field("sensitive").checked, every: Number(field("every").value) || 0,
            hub_login: !!cfg.proxy && field("hub-login").checked,
          });
          if (!v.title) v.title = host(v.url) || "网页";
        } else if (editing.kind === "extension" && canRead(editing)) {
          Object.assign(v, { share: segVal("share"), sensitive: field("sensitive").checked, every: Number(field("every").value) || 0 });
        }
        const purge = [];
        if (editing) {
          const i = next.modules.findIndex((m) => m.id === id);
          if (editing.share !== "off" && v.share === "off" && await ask({ title: "同时删除它的快照和记忆？", text: "不删的话，已经沉淀的内容会留在 Collie 的记忆里", ok: "删除", warn: true })) purge.push(id);
          next.modules[i] = { ...next.modules[i], ...v };
        } else {
          id = freeId(v.url || v.title, new Set(next.modules.map((m) => m.id)));
          next.modules.push({ id, ...v });
        }
        const added = !editing;
        const logout = field("logout").checked;
        await save(next, purge, !logout);
        editing = mod(id); // saved: trying again after a failed token edits it, not a copy
        if (logout) {
          await api("/api/wb/logout", { body: { id } });
          await load();
          render();
        }
        const token = field("token").value.trim(), clear = field("clear-token").checked;
        if (token || clear) {
          await api("/api/wb/token", { body: { id, token: clear ? "" : token } });
          await load();
          render();
        }
        dlg.close();
        if (added) location.hash = "#/wb/" + encodeURIComponent(id);
      } finally { submitting = false; busy(saveBtn, false); }
    }

    async function remove() {
      if (!editing) return;
      if (!(await ask({ title: `移除「${editing.title}」？`, ok: "移除", warn: true }))) return;
      const purge = editing.share !== "off" && await ask({ title: "同时删除它的快照和记忆？", ok: "删除", warn: true }) ? [editing.id] : [];
      const next = clone();
      next.modules = next.modules.filter((m) => m.id !== editing.id);
      const removingCurrent = cur === editing.id;
      await save(next, purge, !removingCurrent);
      dlg.close();
      if (removingCurrent) goHome(false, true);
    }
    async function groupMenu(gid) {
      const g = cfg.groups.find((x) => x.id === gid);
      const name = await ask({ title: "分组名（清空则删除这个空分组）", value: g.title, ok: "保存" });
      if (name === null) return;
      const next = clone();
      if (!name.trim()) {
        if (next.modules.some((m) => m.group === gid)) { toast("分组里还有模块，先移走它们", "attn"); return; }
        next.groups = next.groups.filter((x) => x.id !== gid);
      } else next.groups.find((x) => x.id === gid).title = name.trim();
      await save(next);
    }
    async function newGroup() {
      const name = await ask({ title: "新分组", value: "", ok: "创建" });
      if (!name?.trim()) return;
      const next = clone();
      next.groups.push({ id: freeId(name, new Set(next.groups.map((g) => g.id)), "g"), title: name.trim() });
      await save(next);
    }

    const guard = (fn) => async (...a) => {
      try { await fn(...a); } catch (err) {
        if (dlg.open) $("#wb-edit-error").textContent = err.message;
        toast(err.message, "attn");
      }
    };
    const openPalette = () => cfg && palette.open(layout.pickerHTML(cfg, cur, views.paletteActions()));
    const askCollie = guard(review.openAssistant);
    const palette = window.collieWorkbenchTools.bindSearch(switcher, {
      enabled: () => !!cfg && !!$("#v-wb:not([hidden])"), open: openPalette,
      ask: askCollie,
      command(button, query) {
        const { wbCommand, wbCommandAction } = button.dataset;
        if (wbCommand === "ask") askCollie(query);
        else if (wbCommand === "add") add.open();
        else if (wbCommand === "module" && !views.paletteAction(wbCommandAction)) toast("该动作已不可用", "attn");
      },
    });
    function handleClick(e) {
      if (e.target.closest("[data-wb-switch]")) { openPalette(); return; }
      const addModule = e.target.closest("[data-wb-add-module]");
      if (addModule) { add.open(addModule.dataset.wbGroupTarget); return; }
      const refresh = e.target.closest("[data-wb-refresh-messages]");
      if (refresh) {
        if (!refresh.hasAttribute("aria-busy")) guard(async () => {
          busy(refresh, true);
          try { await app.refreshMessages(); } finally { busy(refresh, false); }
        })();
        return;
      }
      const triage = e.target.closest("[data-wb-triage-action]");
      if (triage) { guard(review.handleReview)(triage); return; }
      if (e.target.closest("[data-wb-assist]")) { guard(review.toggleAssistant)(); return; }
      const action = e.target.closest("[data-wb-action]");
      if (action) { views.action(action); return; }
      const home = e.target.closest("[data-wb-home]");
      if (home) {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        goHome(false, home.hasAttribute("data-wb-module-back"));
        return;
      }
      const t = e.target.closest("[data-wb-link],[data-wb-exit],[data-wb-edit],[data-wb-group],[data-wb-newgroup],[data-wb-send],[data-wb-reload],[data-wb-open]");
      if (!t || (t.hasAttribute("data-wb-exit") && (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey))) return;
      e.preventDefault();
      if (t.dataset.wbLink) openLink(LINKS[t.dataset.wbLink]);
      else if (t.hasAttribute("data-wb-exit")) app.exit();
      else if (t.dataset.wbEdit) editModule(mod(t.dataset.wbEdit));
      else if (t.dataset.wbGroup) guard(groupMenu)(t.dataset.wbGroup);
      else if (t.hasAttribute("data-wb-newgroup")) guard(newGroup)();
      else if (t.hasAttribute("data-wb-send")) guard(review.sendCurrent)();
      else if (t.hasAttribute("data-wb-open")) { const m = mod(cur); if (m) openTab(m); }
      else if (t.hasAttribute("data-wb-reload")) {
        if (mod(cur)?.kind === "extension") views.reload();
        else frame?.reload();
      }
    }
    $("#v-wb").addEventListener("click", handleClick);
    switcher.addEventListener("click", handleClick);
    dlg.addEventListener("cancel", (e) => { if (submitting) e.preventDefault(); });
    dlg.addEventListener("click", (e) => {
      if (submitting) return;
      if (e.target.closest("[data-wb-cancel]")) { dlg.close("cancel"); return; }
      const source = e.target.closest("[data-wb-web-source]");
      if (source && !editing) {
        dlg.close();
        add.open(field("group").value, source.dataset.wbWebSource);
        return;
      }
      const b = e.target.closest("[data-seg] button");
      if (b) {
        if (b.parentElement.dataset.seg === "embed") embedTouched = true;
        b.parentElement.querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b));
        syncForm(); return;
      }
      if (e.target.closest("#wb-probe")) probe();
      else if (e.target.closest("#wb-del")) guard(remove)();
      else if (e.target.closest("#wb-up, #wb-down")) {
        const dir = e.target.closest("#wb-up") ? -1 : 1;
        guard(async () => { await save(shift(clone(), editing.id, dir)); editing = mod(editing.id); syncOrderBtns(); })();
      }
      else if (e.target === dlg) dlg.close();
    });
    field("url").addEventListener("change", () => { embedTouched = false; probe(); });
    // Through the hub any page can be embedded: its frame headers are Collie's.
    field("hub-login").addEventListener("change", (e) => { embedTouched = true; if (e.target.checked) setSeg("embed", "iframe"); });
    dlg.querySelector("form").addEventListener("submit", (e) => {
      if (e.submitter && e.submitter.value !== "save") return;
      e.preventDefault();
      guard(submit)();
    });
    function reset() {
      close();
      cfg = null;
      views.clearCache();
    }
    function refreshAgenda() {
      if (cfg && (cur === "_/modules" || cur === "_/overview")) { render(); return; }
      const today = onAgenda();
      const prepared = agenda.prepare(today ? snapshot() : agendaInputs(), today);
      layout.updateTodayCount(prepared.items.active);
      if (today) agenda.refresh(prepared);
    }
    function refreshInboxCount() {
      layout.updateInboxCounts(inboxUnread(), app.inboxCount());
      if (cur === messagesPage) layout.updateMessagesMeta(app.messageMeta());
      else if (onAgenda()) agenda.refresh();
    }
    return { open, close, reset, clearAnswers: review.clearAnswers, current: () => cur, refreshAgenda, refreshInboxCount };
  }

  window.collieWorkbench = { arrange, freeId, shift, mount, LINKS, SHARE };
})();
