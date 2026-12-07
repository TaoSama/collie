collieApp.register(function* (shared) {
  "use strict";
  yield {
    get isOpenTask() { return isOpenTask; },
    get taskWorkers() { return taskWorkers; },
    get chatWorkerLinks() { return chatWorkerLinks; },
    get workerHref() { return workerHref; },
    get workerLinkHTML() { return workerLinkHTML; },
    get memEditing() { return memEditing; }, set memEditing(value) { memEditing = value; },
    get memSig() { return memSig; },
    get memParked() { return memParked; }, set memParked(value) { memParked = value; },
    get memHTML() { return memHTML; },
    get inboxHTML() { return inboxHTML; },
    get toggleLarkThread() { return toggleLarkThread; },
    get deleteEventThread() { return deleteEventThread; },
    get threadsHTML() { return threadsHTML; },
    get describeSpec() { return describeSpec; },
    get timerSpec() { return timerSpec; },
    get timerSubmitThread() { return timerSubmitThread; },
    get timerEditing() { return timerEditing; }, set timerEditing(value) { timerEditing = value; },
    get editTimer() { return editTimer; },
    get updateTimerChannels() { return updateTimerChannels; },
    get timersHTML() { return timersHTML; },
    get hooksHTML() { return hooksHTML; },
    get policyRow() { return policyRow; },
  };

  // ───────────────────────────── memory: what Collie keeps between sessions
  const isOpenTask = (f) => /^tasks\/[^/]+\.md$/.test(f.name); // tasks/done/ holds finished ones
  // A task names the workers on it (a name can be reused: the newest one).
  function taskWorkers(text) {
    const names = new Set(text?.match(/[\w-]+/g));
    const latest = new Map();
    for (const w of shared.sup.workers) {
      if (names.has(w.name) && (!latest.has(w.name) || new Date(w.created_at) > new Date(latest.get(w.name).created_at))) latest.set(w.name, w);
    }
    return [...latest.values()];
  }
  // A worker's session: live, or the one it ended with.
  function workerHref(w, pane = !w.ended && (0, shared.paneOf)(w.name)) {
    const past = !pane && (0, shared.workerHist)(w.name, w.created_at);
    return pane ? `#/p/${encodeURIComponent(pane)}` : past ? `#/h/${encodeURIComponent(past.id)}` : "";
  }
  // A worker as a link to its session, with its state.
  function workerLinkHTML(w, { cls = "", name = (0, shared.workerLabel)(w), more = "", href = workerHref(w) } = {}) {
    const st = (0, shared.workerStatus)(w);
    return `<a ${cls ? `class="${cls}"` : ""} ${href ? `href="${href}"` : ""} title="${(0, shared.esc)((0, shared.workerLabel)(w) + " · " + (shared.KIND_LABEL[w.kind] || w.kind) + " · " + (shared.STATUS_LABEL[st] || st))}"><span class="dot ${(0, shared.esc)(st)}"></span>${(0, shared.esc)(name)}${more ? `<span class="k">${(0, shared.esc)(more)}</span>` : ""}</a>`;
  }
  // Resolve mentions once per draw, shared by the chat and its reply run.
  function chatWorkerLinks() {
    const byName = new Map(), history = new Map(), resolved = new WeakMap();
    const add = (w, start, end, href, live = false) => {
      const rows = byName.get(w.name) || [];
      const html = href && workerLinkHTML(w, { cls: "chat-ref", name: w.name, href });
      rows.push({ start, end, href, html, live });
      byName.set(w.name, rows);
    };
    for (const h of shared.hist) {
      if (h.hub || !h.name || !h.session) continue;
      const rows = history.get(h.name) || [];
      rows.push(h);
      history.set(h.name, rows);
      if (h.worker_created_at) add({ ...h, ended: true, status: "done" }, Date.parse(h.worker_created_at), Date.parse(h.ended), `#/h/${encodeURIComponent(h.id)}`);
    }
    for (const w of shared.sup.workers) {
      const pane = (0, shared.liveWorkerPane)(w)?.pane_id;
      const start = Date.parse(w.created_at);
      const past = !pane && (history.get(w.name) || []).filter((h) =>
        Date.parse(h.ended) >= start && (!w.session || h.session === w.session) &&
        (h.worker_created_at ? Date.parse(h.worker_created_at) === start : !!w.session));
      const href = pane ? `#/p/${encodeURIComponent(pane)}` : past?.length === 1 ? `#/h/${encodeURIComponent(past[0].id)}` : "";
      add(w, start, Infinity, href, !!pane);
    }
    return (entry) => {
      if (resolved.has(entry)) return resolved.get(entry);
      const links = [], at = Date.parse(entry.at);
      for (const name of new Set(entry.text?.match(/[\w-]+/g))) {
        let best = null, ambiguous = false;
        for (const row of byName.get(name) || []) {
          if (!(row.start <= at && at <= row.end)) continue;
          if (!best || row.start > best.start) {
            best = row; ambiguous = false;
          } else if (row.start === best.start && row.href) {
            if (!best.href || (row.live && !best.live)) {
              best = row; ambiguous = false;
            } else if (row.live === best.live && row.href !== best.href) {
              ambiguous = true;
            }
          }
        }
        if (!ambiguous && best?.html) links.push([name, best.html]);
      }
      resolved.set(entry, links);
      return links;
    };
  }
  // The workers on a task, live, each opening its session.
  function taskCrewHTML(ws) {
    return ws.length ? `<span class="mem-crew">${ws.map((w) => workerLinkHTML(w)).join("")}</span>` : "";
  }
  let memEditing = false;
  // Workers' states count too: the task cards show them.
  const memSig = (r) => JSON.stringify(r) + shared.sup.workers.map((w) => w.name + ":" + (0, shared.workerStatus)(w)).join();
  // memoryHTML renders every file's markdown; the last result is kept, and
  // made while idle when the data arrives, so opening the tab only draws it.
  let memDrawn = { sig: "", html: "" };
  let memParked = null;
  function memHTML(r, sig = memSig(r)) {
    if (memDrawn.sig !== sig) memDrawn = { sig, html: memoryHTML(r) };
    return memDrawn.html;
  }
  const kb = (n) => (n / 1024).toFixed(1) + " KB";
  const kbNum = (n) => (n / 1024).toFixed(1);
  const kbCap = (n) => (n % 1024 === 0 ? String(n / 1024) : (n / 1024).toFixed(1)) + " KB";
  const dayTime = (t) => {
    const d = new Date(t), today = new Date().toDateString(), tmr = new Date(Date.now() + 864e5).toDateString();
    const hm = d.toTimeString().slice(0, 5);
    return d.toDateString() === today ? "今天 " + hm : d.toDateString() === tmr ? "明天 " + hm : `${d.getMonth() + 1}月${d.getDate()}日 ${hm}`;
  };
  function memoryHTML(r) {
    const files = r.files || [];
    const by = (f) => files.filter(f);
    const dream = r.dreaming ? `<b>Collie 正在做梦</b>：回顾最近的对话，整理记忆。整理完会自己醒来，期间的消息会先攒着。`
      : `上次做梦：${r.last_dream ? dayTime(r.last_dream) : "还没有"}　·　下次：${r.next_dream ? dayTime(r.next_dream) + "（当天有新对话才会做）" : "已关闭"}`;
    const firstLine = (t, dflt) => t.split("\n").filter((l) => !/^\s*#/.test(l)).map((l) => l.replace(/^[>*\-\s]+/, "").replace(/`|\*\*/g, "").trim()).find(Boolean) || dflt;
    const crew = (f) => taskCrewHTML(taskWorkers(f.text));
    const card = (f, o = {}) => {
      const edit = !f.legacy && o.edit !== false;
      const sub = o.sub ?? firstLine(f.text, "");
      return `<details class="mem-fold" ${o.open ? "open" : ""} data-path="${(0, shared.esc)(f.name)}"><summary>
          <span class="mono mem-name">${(0, shared.esc)(o.label || f.name)}</span><span class="grow mem-sub">${(0, shared.esc)(sub)}</span><span class="muted mem-size">${kb(f.size)}</span></summary>
        <div class="mem-body msg assistant" data-view>${(0, shared.md)(f.text)}</div>
        ${edit ? `<div class="mem-tools">${o.crew ? crew(f) : ""}<span class="muted grow">${(0, shared.esc)(dayTime(f.mod))} 更新</span><div class="mem-actions"><button class="btn small" data-act="mem-edit">编辑</button><button class="btn small warn" data-act="mem-del">删除</button></div></div>
        <form class="mem-edit" hidden><textarea name="text" spellcheck="false">${(0, shared.esc)(f.text)}</textarea>
          <div class="form-actions"><span class="muted grow">Collie 下次读这个文件时生效。</span><button type="button" class="btn small" data-act="mem-cancel">取消</button><button class="btn primary small">保存</button></div></form>` : ""}
      </details>`;
    };
    const group = (title, note, list, o = {}) => list.length || o.always ? `<h4 class="mem-h">${title}<span class="muted">${note}</span></h4>
      <div class="card">${list.length ? list.map((f, i) => card(f, typeof o.card === "function" ? o.card(f, i) : o.card || {})).join("") : `<div class="empty-row">${o.empty || "空"}</div>`}</div>` : "";
    const ins = by((f) => f.name === "instructions.md");
    const tasks = by(isOpenTask);
    const notes = by((f) => f.name.startsWith("notes/")).sort((a, b) => (a.name === "notes/index.md" ? -1 : b.name === "notes/index.md" ? 1 : a.name.localeCompare(b.name)));
    const done = by((f) => f.name.startsWith("tasks/done/")).sort((a, b) => new Date(b.mod) - new Date(a.mod));
    const msgs = by((f) => f.name === "messages.md");
    const legacy = by((f) => f.legacy);
    const msgBytes = r.messages ?? msgs.reduce((s, f) => s + (f.size || 0), 0);
    const upFront = r.up_front ?? Math.max(0, (r.loaded || 0) - msgBytes);
    const budget = r.budget || (10 << 10);
    const over = upFront > budget;
    return `<p class="panel-intro">Collie 的长期记忆在 <code>${(0, shared.esc)(r.dir)}/memory</code>，按用途分开：每次新会话只先读<b>指令、笔记索引、进行中的任务和最近说过的话</b>，其余需要时再看。
      「做梦」时，Collie 回顾最近的会话来整理记忆：替换过时的条目，发现只有跨多次对话才看得出的习惯（标记为 inferred）。</p>
      <div class="card"><div class="mem-dream"><span class="dot ${r.dreaming ? "starting" : "asleep"}"></span><span class="grow">${dream}</span>
        <button class="btn small" data-act="dream-now" ${r.dreaming ? "disabled" : ""}>${r.dreaming ? "做梦中…" : "现在整理"}</button></div>
        <div class="mem-load">
          <div class="mem-load-row">
            <span class="mem-load-main" id="mem-front-label">前置记忆 <b class="${over ? "warn" : ""}">${kbNum(upFront)}</b> / ${kbCap(budget)}${over ? `<span class="mem-warn-note">超出预算，做梦时会精简</span>` : ""}</span>
            <span class="mem-load-msg">近期消息 <b>${kb(msgBytes)}</b><span class="muted"> · 自动记录</span></span>
          </div>
          <progress class="mem-meter${over ? " warn" : ""}" max="${budget}" value="${Math.min(upFront, budget)}" aria-labelledby="mem-front-label"></progress>
          <div class="mem-load-sub muted">仅指令、笔记索引与进行中任务计入 ${kbCap(budget)} 预算；<code>messages.md</code> 由 hub 自动维护，不占预算</div>
        </div></div>
      ${legacy.length ? group("旧版记忆", "等下次做梦或换会话时拆进 memory/", legacy, { card: { open: true } }) : ""}
      ${group("进行中的任务", "一件事一个文件，每次都读", tasks, { card: { label: undefined, crew: true }, always: true, empty: "没有进行中的任务" })}
      ${group("指令", "你的长期要求和偏好，每次都读", ins, { card: { open: true, label: "instructions.md", sub: "" }, always: true, empty: "还没有" })}
      ${group("笔记", "只先读索引，其余需要时读", notes, { card: (f) => ({ open: f.name === "notes/index.md", label: f.name.replace(/^notes\//, "") }) })}
      ${group("最近说过的话", "hub 自动记录最近 10 条，每次都读，避免重复", msgs, { card: { edit: false, label: "messages.md" } })}
      ${r.dreams.length ? `<h4 class="mem-h">做梦日记</h4><div class="card">${r.dreams.map((d, i) => `<details class="mem-fold" ${i === 0 ? "open" : ""}><summary><span class="muted mono mem-name">${(0, shared.esc)(d.name.replace(/\.md$/, ""))}</span><span class="grow mem-sub">${(0, shared.esc)(firstLine(d.text, d.name))}</span></summary><div class="mem-body msg assistant">${(0, shared.md)(d.text)}</div></details>`).join("")}</div>` : ""}
      ${done.length ? `<details class="mem-done" data-path="tasks/done/"><summary class="mem-h">已完成<span class="muted">${done.length} 件 · 做完或放弃的任务，不再先读</span></summary>
        <div class="card">${done.map((f) => card(f, { label: f.name.replace(/^tasks\/done\//, ""), crew: true })).join("")}</div></details>` : ""}`;
  }

  function inboxHTML(ts) {
    return `<p class="panel-intro">你的消息、外部事件、扩展会话里唤起的请求、定时器，以及派出的 agent 完成或卡住，都会进这里。先按来源策略过滤；订阅了线程的 agent 直接收到，其余交给 Collie 判断。对方正忙时事件会先攒着，空闲后一次送过去。</p>
      <div class="card"><ul class="rows">${ts.length ? ts.map((t) => `<li class="row">
        <span class="badge ${(0, shared.esc)(t.status === "queued" ? "queued" : t.status === "ignored" ? "ignored" : (t.status === "failed" || t.status === "interrupted") ? "failed" : t.action === "candidate" ? "candidate" : "")}">${(0, shared.esc)({ queued: "排队", delivered: "已投递", interrupted: "处理受阻", ignored: "已忽略", failed: "未送达" }[t.status] || t.status)}</span>
        <div><div class="meta"><b>#${(0, shared.esc)(t.id)}</b><span class="src">${(0, shared.sourceMark)(t.source)}${(0, shared.esc)(shared.SOURCE_LABEL[t.source] || collieExt.label(t.source) || t.source)}</span><span>${(0, shared.esc)((0, shared.wechatThreadName)(t.thread))}</span>${t.from ? `<span>from ${(0, shared.esc)(t.from === shared.ROUTER ? "Collie" : t.from)}</span>` : ""}${t.targets?.length ? `<span>→ ${(0, shared.esc)(t.targets.map((x) => x === shared.ROUTER ? "Collie" : x).join(", "))}</span>` : ""}${t.action === "candidate" ? "<span>candidate</span>" : ""}</div>
        <div class="text">${(0, shared.esc)(t.text)}</div></div>
        <span class="right">${(0, shared.sepTime)(t.at)}</span></li>`).join("") : `<li class="empty-row with-ico">${(0, shared.ico)("inbox")}<div>还没有事件</div></li>`}</ul></div>`;
  }

  const mainEventThread = "chat:main";
  const larkThreadLabel = (th, data) => [data.name, data.from, th.title].filter(Boolean).join(" · ");
  const threadEventCount = (th, counts) => counts?.[th.id] ?? th.triggers?.length ?? 0;

  function threadDeleteButton(id, label) {
    if (id === mainEventThread) return "";
    return `<button type="button" class="icon-btn thread-delete" data-thread-delete="${(0, shared.esc)(id)}" aria-label="${(0, shared.esc)("删除线程 " + label)}">${(0, shared.ico)("trash-2")}</button>`;
  }

  function larkThreadRow(th, count, data, links) {
    const open = shared.larkThreadOpen?.id === th.id;
    const label = larkThreadLabel(th, data);
    const channel = th.id.startsWith("ext:lark-bot:") ? "飞书机器人" : "飞书";
    const detailId = "lark-thread-" + th.id;
    const subscribers = th.subscribers || [];
    const route = subscribers.length ? subscribers.map((name, i) => links[i]
      ? `<a href="${(0, shared.esc)(links[i])}">${(0, shared.esc)(name)}</a>` : (0, shared.esc)(name)).join("、") : "Collie";
    const messages = shared.larkThreadOpen?.messages;
    const detail = !open ? "" : shared.larkThreadOpen.error
      ? `<div role="status">${(0, shared.esc)(shared.larkThreadOpen.error)}</div>`
      : messages?.length ? messages.map((m) => `<div><div class="meta">${(0, shared.esc)(m.from)} <span>${(0, shared.fullTime)(m.at)}</span></div><div class="text">${(0, shared.esc)(m.text)}</div></div>`).join("")
        : `<div role="status">${messages ? "暂无已记录的消息" : "正在读取…"}</div>`;
    const id = (0, shared.esc)(th.id);
    return `<li class="row thread-row lark-thread-row" data-thread-row="${id}" data-lark-thread="${id}">
      <span class="badge">${count}</span>
      <div class="lark-thread-cell">
        <div class="meta">
          <span class="lark-thread-name" title="${(0, shared.esc)(label)}">${channel} · ${(0, shared.esc)(label)}</span>${data.is_topic ? '<span class="pill plain lark-thread-topic">话题</span>' : ""}
          <span class="lark-thread-route">→ ${route}</span>
        </div>
      </div>
      <button type="button" class="icon-btn lark-thread-toggle" aria-expanded="${open}" aria-controls="${(0, shared.esc)(detailId)}" aria-label="${(0, shared.esc)((open ? "收起 " : "展开 ") + label)}">${(0, shared.ico)("chevron-left")}</button>
      <span class="right">${(0, shared.sepTime)(data.at || th.last_at)}</span>
      ${threadDeleteButton(th.id, label)}
      <div id="${(0, shared.esc)(detailId)}" class="lark-thread-detail" ${open ? "" : "hidden"}>
        <div class="meta">已记录的消息<span>最近调度 ${(0, shared.fullTime)(th.last_at)}</span></div>${detail}
      </div>
    </li>`;
  }

  async function toggleLarkThread(id) {
    const request = shared.larkThreadOpen?.id === id ? null : { id };
    shared.larkThreadOpen = request;
    (0, shared.drawAuto)(shared.autoData.triggers);
    if (!request) return;
    try {
      request.messages = (await (0, shared.api)("/api/inbox/lark-thread?id=" + encodeURIComponent(id))).messages || [];
    } catch (err) {
      request.error = err.message;
    }
    if (shared.larkThreadOpen === request && shared.view === "auto" && shared.autoTab === "events" && shared.eventsSub === "threads") (0, shared.drawAuto)(shared.autoData.triggers);
  }

  const deletingThreads = new Set();
  async function deleteEventThread(button) {
    const id = button.dataset.threadDelete, data = shared.autoData.triggers;
    const thread = data?.threads?.find((th) => th.id === id);
    if (!thread || id === mainEventThread || deletingThreads.has(id)) return;
    const lark = data.lark_threads?.[id];
    const label = lark ? larkThreadLabel(thread, lark) : (0, shared.wechatThreadName)(id);
    const external = /^(ext|github):/.test(id);
    const path = "/api/super/threads/delete";
    const restoreFocus = () => (0, shared.$)(`#auto-body [data-thread-delete="${CSS.escape(id)}"]`)?.focus({ preventScroll: true });

    deletingThreads.add(id);
    try {
      const snapshot = await (0, shared.api)(path, { body: { ids: [id], preview: true }, hub: false });
      const details = [label, `将永久删除${external ? " Collie 中的" : ""}此线程及其 ${snapshot.count} 条事件记录。`, "删除后无法恢复。"];
      if (thread.subscribers?.length) details.push(`同时移除 ${thread.subscribers.join("、")} 的订阅，不会停止 Agent 会话。`);
      if (external) details.push("原渠道消息会保留。", "收到新的触发事件后，此线程可重新出现。");
      const accepted = (0, shared.ask)({ title: "删除线程？", text: details.join("\n"), ok: "永久删除", warn: true });
      (0, shared.$)("#ask [data-ask-cancel]").focus();
      if (!(await accepted)) { restoreFocus(); return; }
      await (0, shared.api)(path, { body: { ids: [id], snapshot }, hub: false });
      delete shared.autoInflight.triggers;
      const latest = shared.autoData.triggers;
      if (latest) {
        delete latest.counts?.[id];
        delete latest.lark_threads?.[id];
        latest.threads = (latest.threads || []).filter((th) => th.id !== id);
        latest.triggers = (latest.triggers || []).filter((t) => t.thread !== id);
      }
      if (shared.larkThreadOpen?.id === id) shared.larkThreadOpen = null;
      if (shared.view === "auto" && shared.autoTab === "events") {
        if (latest) (0, shared.drawAuto)(latest);
        await (0, shared.loadAuto)();
      }
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
      restoreFocus();
    } finally {
      deletingThreads.delete(id);
    }
  }

  // counts are each thread's total events from the DB; th.triggers holds only the latest.
  function threadsHTML(ths, counts, lark, links) {
    return `<p class="panel-intro">同一个对话、Issue/PR 或群聊话题里的连续事件构成一条线程。Collie 派出的 agent 订阅线程后，后续事件直达它，不再经过 Collie。chat:main 始终由 Collie 自己处理。</p>
      <div class="card"><ul class="rows">${ths.length ? ths.map((th) => {
        const count = threadEventCount(th, counts);
        if (Object.hasOwn(lark, th.id)) return larkThreadRow(th, count, lark[th.id], links.get(th.id) || []);
        const label = (0, shared.wechatThreadName)(th.id);
        return `<li class="row thread-row" data-thread-row="${(0, shared.esc)(th.id)}"><span class="badge">${count}</span>
          <div class="thread-info"><div class="meta"><b>${(0, shared.esc)(label)}</b>${th.subscribers?.length ? `<span>订阅：${(0, shared.esc)(th.subscribers.join(", "))}</span>` : "<span>→ Collie</span>"}</div></div>
          <span class="right">${(0, shared.sepTime)(th.last_at)}</span>${threadDeleteButton(th.id, label)}</li>`;
      }).join("") : `<li class="empty-row with-ico">${(0, shared.ico)("messages-square")}<div>还没有线程</div></li>`}</ul></div>`;
  }

  // ───────────────────────────── timers: picked, not typed
  const WEEK = [["mon", "一"], ["tue", "二"], ["wed", "三"], ["thu", "四"], ["fri", "五"], ["sat", "六"], ["sun", "日"]];
  const ALL_DAYS = WEEK.map(([c]) => c);
  const WEEKDAYS_LIST = ["mon", "tue", "wed", "thu", "fri"];
  const sameDays = (a, b) => a.length === b.length && a.every((x, i) => x === b[i]);
  const UNIT = { m: "分钟", h: "小时" };
  let timerEditing = "";
  let timerList = [];
  // describeSpec turns "weekly mon,thu 09:00,18:00" into "每周一、四 09:00、18:00".
  function describeSpec(spec) {
    const f = String(spec || "").trim().split(/\s+/);
    const fmtClocks = (s) => String(s || "").split(",").filter(Boolean).join("、");
    const dur = (d) => {
      const m = /^(\d+(?:\.\d+)?)([mhs])$/.exec(d || "");
      if (!m) return d;
      const n = +m[1];
      if (m[2] === "h" && n >= 24 && n % 24 === 0) return `${n / 24} 天`;
      if (m[2] === "m" && n >= 60 && n % 60 === 0) return `${n / 60} 小时`;
      return `${n} ${UNIT[m[2]] || "秒"}`;
    };
    switch (f[0]) {
      case "daily": return `每天 ${fmtClocks(f[1])}`;
      case "weekdays": return `工作日 ${fmtClocks(f[1])}`;
      case "weekly": return `每周${(f[1] || "").split(",").map((d) => (WEEK.find((w) => w[0] === d) || [, d])[1]).join("、")} ${fmtClocks(f[2])}`;
      case "every": return `每隔 ${dur(f[1])}`;
      case "in": return `${dur(f[1])}后（一次）`;
      case "at": return `${f[1]} ${f[2] || ""}（一次）`;
    }
    return spec;
  }
  const pad2 = (n) => String(n).padStart(2, "0");
  const normalizeClock = (s) => {
    const m = /^(\d{1,2}):(\d\d)$/.exec(String(s || "").trim());
    if (!m) return "";
    const h = +m[1], min = +m[2];
    return h >= 0 && h <= 23 && min >= 0 && min <= 59 ? `${pad2(h)}:${m[2]}` : "";
  };
  const localStamp = (d) => `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
  const defaultSoon = () => { const d = new Date(Date.now() + 60 * 60 * 1000); d.setMinutes(0); return d; };
  const clockItemHTML = (val, idx, removable) => `<span class="tm-clock-item"><input type="time" data-custom-clock value="${(0, shared.esc)(val)}" aria-label="触发时间 ${idx + 1}"><button type="button" class="tm-clock-rm" data-rm-clock aria-label="移除时间"${removable ? "" : " hidden"}>${(0, shared.ico)("x")}</button></span>`;
  function renderCustomClocks(f, clocks) {
    const box = f.querySelector(".tm-clocks"), add = f.querySelector("[data-add-clock]");
    if (!box || !add) return;
    box.querySelectorAll(".tm-clock-item").forEach((el) => el.remove());
    const list = clocks.length ? clocks : ["09:00"];
    add.insertAdjacentHTML("beforebegin", list.map((v, i) => clockItemHTML(v, i, list.length > 1)).join(""));
  }
  function parseEveryDuration(dur) {
    const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(String(dur || "").trim());
    if (!m || (!m[1] && !m[2] && !m[3])) return null;
    const h = +(m[1] || 0), min = +(m[2] || 0), s = +(m[3] || 0);
    if (s !== 0) return null;
    const totalMin = h * 60 + min;
    if (totalMin < 1) return null;
    if (totalMin % 1440 === 0) return { n: totalMin / 1440, u: "d", exact: !m[2] };
    if (totalMin % 60 === 0) return { n: totalMin / 60, u: "h", exact: !m[2] };
    return { n: totalMin, u: "m", exact: !m[1] };
  }
  function setDayButtons(f, scope, selected) {
    const set = new Set(selected);
    f.querySelectorAll(`.tm-days[data-days="${scope}"] button`).forEach((b) => b.classList.toggle("on", set.has(b.dataset.day)));
  }
  function setTimerSelect(sel, value, fallbackLabel) {
    if (!sel) return;
    sel.querySelectorAll("option[data-temp-opt]").forEach((o) => o.remove());
    if (value && ![...sel.options].some((o) => o.value === value)) {
      const opt = document.createElement("option");
      opt.value = value;
      opt.textContent = fallbackLabel || value;
      opt.dataset.tempOpt = "1";
      sel.appendChild(opt);
    }
    sel.value = value || "";
    (0, shared.syncPick)(sel);
  }
  // The spec the timer form describes, or an error to show.
  function timerSpec(f) {
    if (f.dataset.preservedSpec && f.dataset.scheduleTouched !== "1") return { spec: f.dataset.preservedSpec };
    const mode = f.dataset.mode, clock = f.clock.value;
    if (["daily", "weekdays", "weekly"].includes(mode) && !/^\d\d:\d\d$/.test(clock)) return { err: "选一个时间" };
    if (mode === "daily") return { spec: `daily ${clock}` };
    if (mode === "weekdays") return { spec: `weekdays ${clock}` };
    if (mode === "weekly") {
      const days = [...f.querySelectorAll('.tm-days[data-days="weekly"] button.on')].map((b) => b.dataset.day);
      return days.length ? { spec: `weekly ${days.join(",")} ${clock}` } : { err: "选至少一天" };
    }
    if (mode === "custom") {
      const days = [...f.querySelectorAll('.tm-days[data-days="custom"] button.on')].map((b) => b.dataset.day);
      if (!days.length) return { err: "选至少一天" };
      const valid = [...new Set([...f.querySelectorAll("[data-custom-clock]")].map((el) => el.value).filter((v) => /^\d\d:\d\d$/.test(v)))].sort();
      if (!valid.length) return { err: "选至少一个时间" };
      if (sameDays(days, ALL_DAYS)) return { spec: `daily ${valid.join(",")}` };
      if (sameDays(days, WEEKDAYS_LIST)) return { spec: `weekdays ${valid.join(",")}` };
      return { spec: `weekly ${days.join(",")} ${valid.join(",")}` };
    }
    if (mode === "every") {
      const n = Math.floor(+f.every_n.value);
      if (!(n >= 1)) return { err: "间隔至少 1" };
      const u = f.every_u.value;
      return { spec: u === "d" ? `every ${n * 24}h` : `every ${n}${u}` };
    }
    const at = f.at.value;
    if (!at) return { err: "选一个日期和时间" };
    if (new Date(at) <= new Date()) return { err: "这个时间已经过去了" };
    return { spec: `at ${at.replace("T", " ")}` };
  }
  function syncTimerForm(f) {
    const mode = f.dataset.mode;
    f.querySelectorAll(".tm-mode button").forEach((b) => b.classList.toggle("on", b.dataset.mode === mode));
    f.querySelectorAll("[data-show]").forEach((el) => { el.hidden = !el.dataset.show.split(" ").includes(mode); });
    const customOn = f.querySelectorAll('.tm-days[data-days="custom"] button.on').length === 7;
    const allBtn = f.querySelector("[data-all-days]");
    if (allBtn) {
      allBtn.classList.toggle("on", customOn);
      allBtn.setAttribute("aria-pressed", String(customOn));
    }
    const items = f.querySelectorAll(".tm-clock-item");
    items.forEach((item, idx) => {
      const inp = item.querySelector("[data-custom-clock]");
      if (inp) inp.setAttribute("aria-label", `触发时间 ${idx + 1}`);
      const rm = item.querySelector("[data-rm-clock]");
      if (rm) rm.hidden = items.length <= 1;
    });
    const r = timerSpec(f), target = f.target.selectedOptions[0]?.textContent || "Collie";
    const sum = f.querySelector(".tm-sum");
    sum.textContent = r.err ? r.err : `${describeSpec(r.spec)} · 交给 ${target.replace(/（.*）/, "")}`;
    sum.classList.toggle("err", !!r.err);
  }
  function timerSubmitThread(f) {
    const chosen = f.channel?.value || "";
    if (chosen) return chosen;
    const prev = f.dataset.editThread || "";
    return prev && !prev.startsWith("ext:") ? prev : "";
  }
  function resetTimerForm(f) {
    timerEditing = "";
    delete f.dataset.editId;
    delete f.dataset.editThread;
    delete f.dataset.preservedSpec;
    delete f.dataset.scheduleTouched;
    f.dataset.mode = "weekdays";
    f.clock.value = "09:00";
    setDayButtons(f, "weekly", ["mon"]);
    setDayButtons(f, "custom", ["mon"]);
    renderCustomClocks(f, ["09:00"]);
    f.every_n.value = "2";
    f.every_u.value = "h";
    (0, shared.syncPick)(f.every_u);
    f.at.value = localStamp(defaultSoon());
    f.text.value = "";
    setTimerSelect(f.target, "");
    if (f.channel) {
      setTimerSelect(f.channel, "");
      f.channel.closest("label").hidden = !collieExt.timerChannels(shared.autoData.inbox);
    }
    const head = f.closest(".card")?.querySelector(".card-h");
    if (head) head.innerHTML = (0, shared.cardTitle)("alarm-clock", "新建定时");
    const cancel = f.querySelector("[data-cancel-edit]");
    if (cancel) cancel.hidden = true;
    const submit = f.querySelector('button[type="submit"]');
    if (submit) submit.textContent = "添加";
    (0, shared.$$)("#auto-body li.row.is-editing").forEach((el) => el.classList.remove("is-editing"));
    syncTimerForm(f);
  }
  function editTimer(id) {
    const t = timerList.find((x) => x.id === id);
    const f = (0, shared.$)("#timer-form");
    if (!t || !f) return;
    timerEditing = t.id;
    f.dataset.editId = t.id;
    f.dataset.editThread = t.thread || "";
    delete f.dataset.preservedSpec;
    f.dataset.scheduleTouched = "0";
    const parts = String(t.spec || "").trim().split(/\s+/);
    if (parts[0] === "daily" || parts[0] === "weekdays") {
      const rawClocks = (parts[1] || "").split(",").filter(Boolean);
      const normClocks = rawClocks.map(normalizeClock);
      const allValid = normClocks.length > 0 && normClocks.every(Boolean);
      const clocks = allValid ? normClocks : normClocks.filter(Boolean);
      if (!allValid) f.dataset.preservedSpec = t.spec;
      if (rawClocks.length > 1) {
        f.dataset.mode = "custom";
        setDayButtons(f, "custom", parts[0] === "daily" ? ALL_DAYS : WEEKDAYS_LIST);
        renderCustomClocks(f, clocks.length ? clocks : ["09:00"]);
      } else {
        f.dataset.mode = parts[0];
        f.clock.value = clocks[0] || "09:00";
      }
    } else if (parts[0] === "weekly") {
      const days = (parts[1] || "mon").split(",").filter(Boolean);
      const rawClocks = (parts[2] || "").split(",").filter(Boolean);
      const normClocks = rawClocks.map(normalizeClock);
      const allValid = normClocks.length > 0 && normClocks.every(Boolean);
      const clocks = allValid ? normClocks : normClocks.filter(Boolean);
      if (!allValid) f.dataset.preservedSpec = t.spec;
      if (rawClocks.length > 1) {
        f.dataset.mode = "custom";
        setDayButtons(f, "custom", days);
        renderCustomClocks(f, clocks.length ? clocks : ["09:00"]);
      } else {
        f.dataset.mode = "weekly";
        setDayButtons(f, "weekly", days);
        f.clock.value = clocks[0] || "09:00";
      }
    } else if (parts[0] === "every") {
      f.dataset.mode = "every";
      const parsed = parseEveryDuration(parts[1]);
      if (parsed) {
        f.every_n.value = String(parsed.n);
        f.every_u.value = parsed.u;
        (0, shared.syncPick)(f.every_u);
        if (!parsed.exact) f.dataset.preservedSpec = t.spec;
      } else {
        f.dataset.preservedSpec = t.spec;
      }
    } else if (parts[0] === "at" && parts[1]) {
      f.dataset.mode = "once";
      f.at.value = `${parts[1]}T${parts[2] || "09:00"}`;
      if (new Date(f.at.value) <= new Date()) f.dataset.preservedSpec = t.spec;
    } else if (parts[0] === "in") {
      f.dataset.mode = "once";
      const nextMs = t.next_run ? Date.parse(t.next_run) : NaN;
      if (Number.isFinite(nextMs) && nextMs > Date.now()) {
        f.at.value = localStamp(new Date(nextMs));
      } else {
        f.dataset.preservedSpec = t.spec;
      }
    } else {
      f.dataset.preservedSpec = t.spec;
    }
    f.text.value = t.text || "";
    setTimerSelect(f.target, t.target || "", t.target || "");
    if (f.channel) {
      const ch = t.thread?.startsWith("ext:") ? t.thread : "";
      if (ch) f.channel.closest("label").hidden = false;
      setTimerSelect(f.channel, ch, ch ? (0, shared.convName)(ch) : "");
    }
    const head = f.closest(".card")?.querySelector(".card-h");
    if (head) head.innerHTML = (0, shared.cardTitle)("alarm-clock", "编辑定时");
    const cancel = f.querySelector("[data-cancel-edit]");
    if (cancel) cancel.hidden = false;
    const submit = f.querySelector('button[type="submit"]');
    if (submit) submit.textContent = "保存";
    (0, shared.$$)("#auto-body li.row[data-timer-id]").forEach((el) => el.classList.toggle("is-editing", el.dataset.timerId === t.id));
    syncTimerForm(f);
    f.closest(".card")?.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  function updateTimerChannels() {
    const select = (0, shared.$)("#timer-form select[name=channel]");
    if (!select) return;
    const channels = collieExt.timerChannels(shared.autoData.inbox);
    const html = '<option value="" data-sub="Collie 的对话">Collie</option>' + channels;
    const selected = select.value;
    select.closest("label").hidden = !channels;
    if (select._html !== html) {
      select.innerHTML = select._html = html;
      select.value = [...select.options].some((o) => o.value === selected) ? selected : "";
      if (shared.pickOpen === select) {
        if (channels) (0, shared.openPick)(select);
        else (0, shared.closePick)();
      }
    }
    (0, shared.syncPick)(select);
    for (const row of (0, shared.$$)("[data-timer-thread]", (0, shared.$)("#auto-body"))) row.textContent = "发到 " + (0, shared.convName)(row.dataset.timerThread);
  }

  function timersHTML(ts = []) {
    timerList = ts;
    timerEditing = "";
    const soon = defaultSoon();
    setTimeout(() => { const f = (0, shared.$)("#timer-form"); if (f) syncTimerForm(f); });
    const idN = (id) => +(/\d+$/.exec(id || "")?.[0] || 0);
    const ms = (s) => { const n = s ? Date.parse(s) : NaN; return n > 0 ? n : NaN; };
    const endMs = (t) => { const l = ms(t.last_run); return isNaN(l) ? ms(t.next_run) : l; };
    const active = ts.filter((t) => t.enabled).sort((a, b) => {
      const ta = ms(a.next_run), tb = ms(b.next_run);
      if (isNaN(ta) !== isNaN(tb)) return isNaN(ta) ? 1 : -1;
      return (ta - tb) || (idN(a.id) - idN(b.id));
    });
    const ended = ts.filter((t) => !t.enabled).sort((a, b) => {
      const ta = endMs(a), tb = endMs(b);
      if (isNaN(ta) !== isNaN(tb)) return isNaN(ta) ? 1 : -1;
      return (tb - ta) || (idN(b.id) - idN(a.id));
    });
    const timerRow = (t) => `<li class="row" data-timer-id="${(0, shared.esc)(t.id)}">
        <span class="badge ${t.enabled ? "queued" : "ignored"}">${t.enabled ? "启用" : "已结束"}</span>
        <div><div class="meta"><b title="${(0, shared.esc)(t.spec)}">${(0, shared.esc)(describeSpec(t.spec))}</b><span>→ ${(0, shared.esc)(t.target || "Collie")}</span>${t.thread?.startsWith("ext:") ? `<span data-timer-thread="${(0, shared.esc)(t.thread)}">发到 ${(0, shared.esc)((0, shared.convName)(t.thread))}</span>` : ""}${t.enabled ? `<span>下次 ${(0, shared.sepTime)(t.next_run)}</span>` : t.last_run ? `<span>上次 ${(0, shared.sepTime)(t.last_run)}</span>` : ""}${t.owner ? `<span>${t.owner === "you" ? "你设的" : (0, shared.esc)(t.owner) + " 设的"}</span>` : ""}</div>
        <div class="text">${(0, shared.esc)(t.text)}</div></div>
        <div class="tm-row-acts">${t.enabled ? `<button type="button" class="btn small" data-edit-timer="${(0, shared.esc)(t.id)}">编辑</button>` : ""}<button type="button" class="btn small danger" data-del-timer="${(0, shared.esc)(t.id)}">删除</button></div></li>`;
    return `<p class="panel-intro">到点会给 Collie（或某个 agent）发一条消息：每天的例行检查、过一会儿的跟进提醒。Collie 自己也会设定时来跟进。</p>
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("alarm-clock", "新建定时")}</div>
        <form class="form tm-form" id="timer-form" data-mode="weekdays">
          <div class="tm-field">
            <span class="tm-lab">什么时候</span>
            <div class="tm-when">
              <div class="seg tm-mode">${[["daily", "每天"], ["weekdays", "工作日"], ["weekly", "每周"], ["every", "每隔"], ["once", "一次"], ["custom", "自定义"]].map(([m, l]) => `<button type="button" data-mode="${m}">${l}</button>`).join("")}</div>
              <div class="tm-days" data-days="weekly" data-show="weekly">${WEEK.map(([d, l], i) => `<button type="button" data-day="${d}" class="${i === 0 ? "on" : ""}">${l}</button>`).join("")}</div>
              <div class="tm-days-wrap" data-show="custom">
                <div class="tm-days" data-days="custom">${WEEK.map(([d, l], i) => `<button type="button" data-day="${d}" class="${i === 0 ? "on" : ""}">${l}</button>`).join("")}</div>
                <button type="button" class="chip-btn" data-all-days aria-pressed="false">每天</button>
              </div>
              <input type="time" name="clock" value="09:00" data-show="daily weekdays weekly">
              <div class="tm-clocks" data-show="custom">
                ${clockItemHTML("09:00", 0, false)}
                <button type="button" class="btn small tm-add-clock" data-add-clock>${(0, shared.ico)("plus")}添加时间</button>
              </div>
              <span class="tm-every" data-show="every"><input type="number" name="every_n" min="1" value="2"><select name="every_u" data-pick="compact" data-title="单位"><option value="m">分钟</option><option value="h" selected>小时</option><option value="d">天</option></select></span>
              <span class="tm-once" data-show="once"><input type="datetime-local" name="at" value="${localStamp(soon)}"><span class="tm-chips">${[["30 分钟后", 30], ["1 小时后", 60], ["明早 9 点", "am"]].map(([l, v]) => `<button type="button" class="chip-btn" data-at="${v}">${l}</button>`).join("")}</span></span>
            </div>
          </div>
          <label class="tm-text"><span class="tm-lab">说什么</span><textarea name="text" rows="2" placeholder="例如：检查各个任务的进展，有卡住的告诉我" required></textarea></label>
          <div class="tm-foot">
            <label class="tm-target"${collieExt.timerChannels(shared.autoData.inbox) ? "" : " hidden"}><span class="tm-lab">发到</span><select name="channel" data-pick="compact" data-title="结果发到哪里"><option value="" data-sub="Collie 的对话">Collie</option>${collieExt.timerChannels(shared.autoData.inbox)}</select></label>
            <label class="tm-target"><span class="tm-lab">交给</span><select name="target" data-pick="compact" data-title="到点交给谁"><option value="" data-sub="由它决定怎么处理">Collie</option>${shared.sup.workers.filter((w) => !w.ended).map((w) => `<option value="${(0, shared.esc)(w.name)}" data-sub="${(0, shared.esc)(shared.KIND_LABEL[w.kind] || w.kind)}">${(0, shared.esc)(w.name)}</option>`).join("")}</select></label>
            <span class="tm-sum muted"></span>
            <span class="tm-submit-group">
              <button type="button" class="btn small" data-cancel-edit hidden>取消</button>
              <button type="submit" class="btn primary small">添加</button>
            </span>
          </div>
        </form></div>
      <div class="card"><ul class="rows">${active.length ? active.map(timerRow).join("") : `<li class="empty-row with-ico">${(0, shared.ico)("alarm-clock")}<div>${ended.length ? "没有启用中的定时" : "还没有定时"}</div></li>`}</ul></div>
      ${ended.length ? `<details class="mem-done" data-ended-timers><summary class="mem-h">已结束<span class="muted">${ended.length} 个</span></summary>
        <div class="card"><ul class="rows">${ended.map(timerRow).join("")}</ul></div></details>` : ""}`;
  }
  // Timer form: mode, days, multi-clocks and quick times are buttons; everything re-describes the spec.
  (0, shared.$)("#auto-body").addEventListener("click", (e) => {
    const f = e.target.closest("#timer-form");
    if (!f) return;
    const b = e.target.closest("button[type=button]");
    if (!b) return;
    if (b.hasAttribute("data-cancel-edit")) {
      resetTimerForm(f);
      return;
    }
    if (b.dataset.mode) { f.dataset.mode = b.dataset.mode; f.dataset.scheduleTouched = "1"; }
    if (b.dataset.day) {
      b.classList.toggle("on");
      f.dataset.scheduleTouched = "1";
    }
    if (b.hasAttribute("data-all-days")) {
      setDayButtons(f, "custom", ALL_DAYS);
      f.dataset.scheduleTouched = "1";
    }
    if (b.hasAttribute("data-add-clock")) {
      const inputs = [...f.querySelectorAll("[data-custom-clock]")];
      const last = inputs[inputs.length - 1]?.value || "09:00";
      const [h, m] = last.split(":").map(Number);
      const nextVal = `${pad2(((Number.isFinite(h) ? h : 9) + 3) % 24)}:${pad2(Number.isFinite(m) ? m : 0)}`;
      b.insertAdjacentHTML("beforebegin", clockItemHTML(nextVal, inputs.length, true));
      f.dataset.scheduleTouched = "1";
    }
    if (b.hasAttribute("data-rm-clock")) {
      const items = f.querySelectorAll(".tm-clock-item");
      if (items.length > 1) {
        b.closest(".tm-clock-item")?.remove();
        f.dataset.scheduleTouched = "1";
      }
    }
    if (b.dataset.at) {
      let d = new Date();
      if (b.dataset.at === "am") { d.setDate(d.getDate() + 1); d.setHours(9, 0, 0, 0); }
      else d = new Date(d.getTime() + +b.dataset.at * 60000);
      f.at.value = localStamp(d);
      f.dataset.scheduleTouched = "1";
    }
    syncTimerForm(f);
  });
  (0, shared.$)("#auto-body").addEventListener("input", (e) => {
    const f = e.target.closest("#timer-form");
    if (!f) return;
    if (e.target.matches('input[name="clock"], [data-custom-clock], input[name="every_n"], input[name="at"]')) f.dataset.scheduleTouched = "1";
    syncTimerForm(f);
  });
  (0, shared.$)("#auto-body").addEventListener("change", (e) => {
    const f = e.target.closest("#timer-form");
    if (!f) return;
    if (e.target.matches('input[name="clock"], [data-custom-clock], input[name="every_n"], select[name="every_u"], input[name="at"]')) f.dataset.scheduleTouched = "1";
    syncTimerForm(f);
  });

  function hooksHTML(r) {
    const base = location.origin + "/hooks/";
    const url = (src) => `${base}${src}?key=${r.hook_key}`;
    return `<p class="panel-intro">把外部事件接进来。Webhook 立即返回 202，过滤和路由在「事件」里异步完成。未经请求的事件默认是 <b>candidate</b>：只有 Collie 的记忆或你的规则覆盖到时才会行动，否则保持安静。</p>
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("webhook", "Webhook 地址")}</div><div class="form">
        <label>GitHub <small>Settings → Webhooks，Content type 选 application/json</small><div class="code"><span>${(0, shared.esc)(url("github"))}</span><button class="icon-btn" data-copy="${(0, shared.esc)(url("github"))}" title="复制"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div></label>
        <label>飞书 / Lark <small>事件订阅的请求地址，已支持 url_verification</small><div class="code"><span>${(0, shared.esc)(url("feishu"))}</span><button class="icon-btn" data-copy="${(0, shared.esc)(url("feishu"))}" title="复制"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div></label>
        <label>通用 <small>POST JSON：{"text","thread","from","id"}，source 名可自取</small><div class="code"><span>curl -X POST '${(0, shared.esc)(url("ci"))}' -H 'Content-Type: application/json' -d '{"thread":"build-42","text":"nightly build failed"}'</span></div></label>
      </div></div>
      <div class="card"><div class="card-h">${(0, shared.cardTitle)("shield-check", "来源策略（快路径）")}<button class="btn small" id="add-policy">添加</button></div>
        <div id="policies">${(r.policies || []).map(policyRow).join("")}</div>
        <div class="form"><div class="form-actions"><button class="btn primary small" id="save-policies">保存策略</button></div></div></div>`;
  }

  function policyRow(p = { source: "webhook:", action: "candidate", allow: [] }) {
    return `<div class="policy">
      <input data-f="source" class="mono" value="${(0, shared.esc)(p.source)}" placeholder="webhook:github" autocorrect="off" autocapitalize="off" spellcheck="false">
      <select data-f="action" data-pick="compact">${["respond", "candidate", "ignore"].map((a) => `<option value="${a}" ${p.action === a ? "selected" : ""}>${{ respond: "直接响应", candidate: "候选（Collie 判断）", ignore: "忽略" }[a]}</option>`).join("")}</select>
      <input data-f="allow" value="${(0, shared.esc)((p.allow || []).join(", "))}" placeholder="白名单（可选，逗号分隔）" autocorrect="off" autocapitalize="off" spellcheck="false">
      <button type="button" class="icon-btn" data-del-policy title="删除"><svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6L6 18"/></svg></button></div>`;
  }

});
