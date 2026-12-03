(() => {
  "use strict";
  let states, refreshAI, accountRevision = 0;
  const drafts = new Map();
  const modes = [
    ["direct", "message-square-reply", "我直接回复", "回复此条文档评论…", "本人身份 · 发送前确认"],
    ["ai", "sparkles", "AI 帮回", "给 AI 的回复要求（选填）", "使用当前评论和批注原文"],
    ["collie", "bot", "发给 Collie", "交办要求（选填）", "附上你选择的评论和来源"],
  ];
  const statusText = {
    account_mismatch: "扫码账号已变更，请重新打开文档。",
    permission: "当前账号无权读取完整评论", missing: "文档或评论已不可用", offline: "飞书暂未连接",
    unavailable: "暂时无法读取完整评论", timeout: "读取飞书评论超时", web_unavailable: "暂时无法读取完整评论",
    invalid_document_url: "文档链接不可用", unsupported: "在飞书中查看完整评论", rate_limited: "评论加载过于频繁，请稍后重试",
    notifications_only: "在飞书中查看完整评论", partial: "部分评论暂未加载",
  };
  const esc = (text) => window.collieMarkdown.esc(text);
  const ico = (name) => window.collieIcons.svg(name);
  const options = (id) => states?.peek(id);
  function discardDraft(state, key) {
    state.drafts.delete(key);
    if (!state.drafts.size && drafts.get(state.id) === state.drafts) drafts.delete(state.id);
  }
  const draftKey = (state) => (state.thread || "notice:" + state.notice) + ":" + state.mode;
  const button = (action, label, disabled = false, classes = "btn primary conv-act-btn") =>
    `<button type="button" class="${classes}" data-doc-action="${action}"${disabled ? " disabled" : ""}>${label}</button>`;
  const disabled = (yes) => yes ? " disabled" : "";
  const press = (yes) => yes ? " on" : "";
  function webLink(input, protocols = ["https:"]) {
    if (typeof input !== "string" || /[\s\x00-\x1f\x7f-\x9f]/u.test(input) || !/^https?:\/\//i.test(input)) return "";
    try {
      const url = new URL(input);
      if (!protocols.includes(url.protocol) || url.username || url.password) return "";
      return url.href;
    } catch (err) {
      if (err instanceof TypeError) return "";
      throw err;
    }
  }
  function positionLink(source, thread) {
    if (!source || !/^[\w-]{1,128}$/.test(thread?.id || "")) return "";
    const url = new URL(source);
    url.searchParams.set("preview_comment_id", thread.id);
    url.hash = /^\/(docx|wiki)\//.test(url.pathname) && /^[\w-]{1,128}$/.test(thread.block || "") ? thread.block : "";
    return url.href;
  }
  const openLink = (url, label, className = "") => url
    ? `<a class="${className}" href="${esc(url)}" target="_blank" rel="noopener noreferrer">${label}</a>` : "";
  const labels = { comment: "评论", reply: "回复", mention: "提及" };
  const summary = (text) => (text || "").replace(/\s+/g, " ").trim();
  function mergeComments(state, list) {
    for (const thread of list || []) {
      const old = state.threads.get(thread.id);
      const rows = new Map((old?.replies || []).map((reply) => [reply.id, reply]));
      for (const reply of thread.replies || []) rows.set(reply.id, reply);
      const replies = [...rows.values()].sort((a, b) => (a.at || 0) - (b.at || 0));
      const next = old?.repliesPaged && !thread.repliesPaged ? old.next : thread.next ?? old?.next;
      state.threads.set(thread.id, { ...old, ...thread, replies, next });
    }
  }
  function sync(detail) {
    const id = detail.conv.id;
    states ??= window.collieInboxHistory.documentDetails();
    const state = states.use(id, () => ({ id, accountRevision, mode: "direct", drafts: drafts.get(id) || new Map(),
      threads: new Map(), seen: new Set(), thread: "", notice: "", filter: "all", scroll: 0 }));
    if (state.detail !== detail) {
      state.detail = detail;
      const doc = detail.doc || {};
      state.result = { ...doc.result };
      state.notices = [...(detail.msgs || [])].reverse();
      if (state.result.status && !["ok", "partial"].includes(state.result.status)) {
        state.threads.clear();
        state.thread = "";
        state.paged = false;
      }
      mergeComments(state, state.result.comments);
      if (!state.paged) state.next = state.result.next || "";
      if (!state.thread && !state.notice) {
        const anchor = state.notices[0]?.doc_notice?.comment_id;
        state.thread = state.threads.has(anchor) ? anchor : state.threads.keys().next().value || "";
        if (!state.thread) state.notice = state.notices[0]?.id || "";
      }
    }
    return state;
  }
  const currentNotice = (state) => state.notices.find((m) => m.id === state.notice);
  function timeline(rows) {
    return `<ol class="doc-messages" aria-label="评论与回复">${rows.map((m, i) => {
      const author = m.mine ? "你" : m.author || m.sender_name || "文档成员";
      const date = typeof m.at === "number" ? m.at * 1000 : m.at;
      const label = labels[m.doc_notice?.kind] || (i ? labels.reply : labels.comment);
      const body = m.parts?.length ? m.parts.map((part) => {
        const url = webLink(part.url, ["http:", "https:"]);
        return openLink(url, esc(part.text), "doc-inline-link") || esc(part.text);
      }).join("") : esc(m.text);
      return `<li class="doc-message${i ? " doc-reply" : ""}"><span class="doc-person" aria-hidden="true">${esc(Array.from(author)[0])}</span>
        <div><div class="doc-message-meta"><b>${esc(author)}</b>${date ? `<time>${esc(collieExt.shortTime(date))}</time>` : ""}
          <span>${label}</span>${m.at_me ? "<strong>@你</strong>" : ""}</div><p>${body}</p></div></li>`;
    }).join("")}</ol>`;
  }
  const canReplyTo = (state, thread, draft) => thread && !thread.solved &&
    (!thread.whole || state.result.can_reply_whole) && state.result.can_reply && !draft.uncertain;
  function dock(state, thread) {
    const [mode, , , placeholder, hint] = modes.find(([id]) => id === state.mode);
    const draft = state.drafts.get(draftKey(state)) || {};
    const canReply = canReplyTo(state, thread, draft);
    const canDraft = !!(thread && !thread.solved && state.result.can_draft);
    const canAct = mode === "collie" || (mode === "direct" ? canReply : canDraft);
    const waiting = !!draft.waiting;
    let content;
    if (mode === "ai" && draft.generated) {
      content = `<div class="conv-draft">
        <div class="conv-draft-head"><b class="conv-draft-title">${ico("sparkles")} 回复草稿</b><span class="muted">待你确认</span></div>
        ${draft.context?.length ? `<details class="doc-context"><summary>查看起草所用上下文</summary>${draft.context.map((s) => `<p>${esc(s)}</p>`).join("")}</details>` : ""}
        <div class="doc-editor cbox"><textarea class="conv-draft-text" aria-label="编辑回复草稿" data-doc-input>${esc(draft.text)}</textarea></div>
        <div class="doc-controls">${button("discard", "放弃草稿", waiting, "btn ghost")}${button("review", "预览回复", !canReply || !draft.text?.trim() || waiting)}</div>
      </div>`;
    } else {
      const action = mode === "ai" ? "generate" : mode === "collie" ? "handoff" : "review";
      const label = mode === "ai" ? "按当前评论起草" : mode === "collie" ? "预览交办" : "预览回复";
      const disabledHint = thread?.solved ? "评论已解决" : thread?.whole && !state.result.can_reply_whole ? "全文评论请在飞书回复" : draft.uncertain ? "请到飞书确认回复是否发出" : "请在飞书中回复";
      content = `<div class="conv-dock-hint">${ico(mode === "ai" ? "file-text" : "info")}<span>${canAct ? hint : disabledHint}</span></div>
        <div class="doc-editor cbox"><textarea aria-label="${placeholder}" placeholder="${placeholder}" data-doc-input${disabled(waiting || !canAct)}>${esc(draft.text || "")}</textarea>
        <div class="doc-controls conv-cbar">${waiting ? `${button("discard", "取消起草", false, "btn ghost")}<span role="status">正在起草…</span>`
          : button(action, label, !canAct || (mode === "direct" && !draft.text?.trim()))}</div></div>`;
    }
    return `<div class="conv-dock" data-mode="${mode}">
      <div class="conv-modes" role="group" aria-label="处理方式">${modes.map(([id, icon, label]) =>
        `<button type="button" class="conv-mode${press(mode === id)}" aria-pressed="${mode === id}" data-doc-mode="${id}">${ico(icon)}${label}</button>`).join("")}</div>
      <div class="conv-dock-body">${draft.error ? `<p class="doc-status" role="status">${esc(draft.error)}</p>` : ""}${!thread && mode !== "collie" ? `<p class="doc-status">${hintForNotice(state)}</p>` : content}</div></div>`;
  }

  const hintForNotice = (state) => state.threads.size ? "选择一条评论开始处理" : "完整评论可在飞书查看";
  function aiStatus(state) {
    return (state.detail.doc?.ai?.threads?.[state.thread] || []).map(({ state: status, reason, text, message_id }) => {
      const [tone, label] = status === "sent" ? ["ok", "AI 已回发"] : status === "uncertain" ? ["attn", "AI 回评待确认"]
        : ["failed", "expired"].includes(status) ? ["bad", "AI 回评失败"] : ["info", "AI 回评进行中"];
      const receipt = text && !state.threads.get(state.thread)?.replies?.some((reply) => reply.id === message_id);
      return `<div class="doc-status"><span class="pill ${tone}">${label}</span>${reason ? ` <span>${esc(reason)}</span>` : ""}
        ${receipt ? `<details class="doc-context"><summary>查看 AI 答复</summary><p>${esc(text)}</p></details>` : ""}</div>`;
    }).join("");
  }
  function render(detail) {
    const state = sync(detail), c = detail.conv, doc = detail.doc || {};
    const t = state.threads.get(state.thread), notice = currentNotice(state), n = notice?.doc_notice;
    const source = webLink(doc.url), anchor = positionLink(source, t);
    const tabs = [...state.threads.values()].filter((thread) => state.filter === "all" || !thread.solved);
    const status = state.result.status;
    const statusMessage = statusText[status] || (status && status !== "ok" ? statusText.unavailable : "");
    const empty = state.linkError || statusMessage ||
      (!notice && (state.filter === "open" ? "没有未解决的评论" : "没有可读取的评论"));
    const choose = (kind, id, title, text, active) =>
      `<button type="button" class="doc-choice${press(active)}" aria-pressed="${active}" data-doc-${kind}="${esc(id)}"><b>${esc(title)}</b><span>${esc(text)}</span></button>`;
    const sourceTitle = openLink(source, esc(c.name), "doc-source-title") || esc(c.name);
    return `<article class="card conv-card doc-card" data-doc-card="${esc(c.id)}">
      <div class="card-h conv-head">
        <button type="button" class="icon-btn conv-back" data-conv-close aria-label="返回会话列表">${ico("chevron-left")}</button>
        <div class="conv-title"><span class="inbox-ava">${window.collieLarkDocIcons.svg(doc.result?.target_type || c.doc_type)}</span><div class="conv-title-meta"><div class="conv-title-name" title="${esc(c.name)}">${sourceTitle}</div>
        <div class="conv-title-sub">飞书 · 文档评论</div></div></div>
        <div class="conv-head-acts">${doc.ai?.available ? `<div class="conv-ai-pill" title="本人以 ${esc(doc.ai.trigger)} 开头的评论会交给 AI">
          <span class="conv-ai-lab">${esc(doc.ai.trigger || "/ai")}</span><button type="button" class="switch" role="switch" aria-checked="${!!doc.ai.enabled}" aria-label="自动回评文档评论" data-doc-action="ai-toggle"${disabled(!!state.busy)}></button>
        </div>` : ""}${openLink(source, ico("external-link") + "<span>打开文档</span>", "btn small ghost")}</div>
      </div>
      ${state.threads.size ? `<div class="doc-threadbar">
        <div class="doc-threads" role="group" aria-label="评论和通知">
          ${tabs.map((row) => {
            const count = Math.max(0, (row.replies?.length || 0) - 1);
            return choose("thread", row.id, `${row.solved ? "已解决 · " : ""}${count}${row.next ? "+" : ""} 条回复`,
              summary(row.replies?.[0]?.text || row.title) || "文档评论", state.thread === row.id);
          }).join("")}
          ${state.notices.length ? choose("notice", notice?.id || state.notices[0].id, `${state.notices.length} 条通知`, "评论、回复和提及", !!notice) : ""}
        </div>
        <select class="doc-thread-filter" aria-label="筛选评论" data-native data-doc-filter>
          <option value="all">全部</option><option value="open"${state.filter === "open" ? " selected" : ""}>未解决</option></select>
      </div>` : ""}
      <div class="doc-scroll">
        ${t && state.result.status === "partial" ? '<p class="doc-status" role="status">部分评论暂未加载</p>' : ""}
        ${state.error ? `<p class="doc-status" role="status">${esc(state.error)}</p>` : ""}
        ${t ? `<div class="doc-title"><h2>${esc(t.title || "文档评论")}</h2><span class="pill ${t.solved ? "ok" : "attn"}">${t.solved ? "已解决" : "待处理"}</span>
          ${state.result.can_resolve ? button(t.solved ? "reopen" : "resolve", t.solved ? "重开" : "解决", !!state.busy, "btn ghost small doc-resolve") : ""}</div>
          <section class="doc-quote" aria-label="被批注原文"><div class="doc-quote-meta">${ico("quote")}<b>${t.whole ? "全文评论" : t.quote ? "被批注原文" : "批注原文不可用"}</b>
            ${anchor ? openLink(anchor, "定位到评论") : t.whole ? "" : openLink(source, "位置不可用，打开文档") || "<span>位置不可用</span>"}</div>
            ${t.quote ? `<blockquote>${esc(t.quote)}</blockquote>` : ""}
          </section>
          <div data-doc-ai-status aria-live="polite">${aiStatus(state)}</div>
          ${timeline(t.replies || [])}${t.next ? button("replies", "加载更多回复", !!state.busy, "btn ghost") : ""}`
        : `${empty ? `<p class="doc-status" role="status">${esc(empty)}</p>` : ""}
          ${notice ? `${state.notices.length > 1 ? `<div class="doc-notices" role="group" aria-label="文档通知">${state.notices.map((m) =>
            choose("notice", m.id, [m.sender_name, labels[m.doc_notice?.kind]].filter(Boolean).join(" · ") || "飞书通知",
              summary(m.text) || "查看通知", m.id === notice.id)).join("")}</div>` : ""}
            ${timeline([notice])}<div class="doc-notice-actions">
            ${n?.comment_id && ["ok", "partial"].includes(state.result.status) ? button("locate", "查看对应评论", !!state.busy, "btn ghost") : ""}
            ${n?.unread && doc.read_back && !state.synced?.has(n.id) ? button("read", "同步为飞书已读", !!state.busy, "btn ghost") : ""}
            </div>` : ""}`}
        ${state.next ? button("list", "加载更早评论", !!state.busy, "btn ghost") : ""}
      </div>
      ${dock(state, t)}
    </article>`;
  }
  function mount(card) {
    if (!card || card._releaseDoc) return;
    const state = options(card.dataset.docCard), scroller = card.querySelector(".doc-scroll");
    const rememberScroll = () => { state.scroll = scroller.scrollTop; };
    let visible;
    const aiTimer = state.detail.doc?.ai?.available && setInterval(() => refreshAI?.(card, state), 5000);
    card._releaseDoc = () => {
      scroller.removeEventListener("scroll", rememberScroll);
      visible?.disconnect();
      if (aiTimer) clearInterval(aiTimer);
    };
    states.open(state);
    scroller.scrollTop = state.scroll;
    scroller.addEventListener("scroll", rememberScroll, { passive: true });
    const firstLine = scroller.querySelector(".doc-message");
    const pending = state.notices.filter((row) => {
      const n = row.doc_notice;
      return n?.unread && !n.seen && !state.seen.has(n.id) &&
        (row.id === state.notice && !state.thread || n.comment_id && n.comment_id === state.thread);
    });
    if (!firstLine || !pending.length) return;
    visible = new IntersectionObserver(([entry], observer) => {
      if (!card.isConnected) { observer.disconnect(); return; }
      if (!entry.isIntersecting) return;
      observer.disconnect();
      for (const row of pending) card.dispatchEvent(new CustomEvent("doc-visible", { bubbles: true, detail: row.doc_notice.id }));
    }, { root: scroller });
    visible.observe(firstLine);
  }
  function release(card) {
    if (!card?._releaseDoc) return;
    card._releaseDoc();
    delete card._releaseDoc;
    const state = options(card.dataset.docCard);
    if (state) states.close(state);
  }
  function redraw(state, focus = "") {
    if (options(state.id) !== state) return;
    const previous = document.querySelector(`.doc-card[data-doc-card="${CSS.escape(state.id)}"]`);
    if (!previous) return;
    const template = document.createElement("template");
    template.innerHTML = render(state.detail);
    const next = template.content.firstElementChild;
    window.collieInboxHistory.replaceDocumentCard(previous, next);
    if (focus) next.querySelector(focus)?.focus({ preventScroll: true });
  }
  function bind(request, reminderUsed, toast) {
    const cardOf = (target) => target.closest(".doc-card");
    const ask = (state, action, params = {}) => state.accountRevision === accountRevision
      ? request("/api/inbox/lark-doc", { body: { id: state.id, action, ...params } })
      : Promise.reject(new Error("飞书账号已切换"));
    refreshAI = window.collieInboxHistory.refreshDocAI(ask, aiStatus);
    const readThread = async (state, id) => {
      if (!state.threads.has(id)) mergeComments(state, (await ask(state, "comment", { comment: id })).comments);
      if (!state.threads.has(id)) throw new Error("这条评论暂无法定位");
      state.notice = "";
      state.linkError = "";
      state.thread = id;
      state.mode = "direct";
      state.filter = "all";
      state.scroll = 0;
    };
    const selectNotice = (state, id) => {
      state.notice = id;
      state.linkError = "";
      state.thread = "";
      state.mode = "direct";
      state.scroll = 0;
    };
    const reviewDocument = (title, target, text, label, parts = []) => new Promise((resolve) => {
      const dialog = document.createElement("dialog");
      dialog.className = "doc-review";
      dialog.innerHTML = `<form method="dialog"><h3>${esc(title)}</h3><p class="muted">${esc(target)}</p>
        <blockquote>${esc(text)}</blockquote>
        ${parts.length ? `<fieldset class="doc-review-parts"><legend>交办内容</legend>${parts.map(([id, label, part]) =>
          `<label><input type="checkbox" value="${id}" checked><b>${label}</b><span>${esc(part)}</span></label>`).join("")}</fieldset>` : ""}
        <div class="doc-controls"><button class="btn" value="cancel" autofocus>取消</button>
        <button class="btn primary" value="confirm">${esc(label)}</button></div></form>`;
      document.body.append(dialog);
      dialog.addEventListener("close", () => {
        const confirmed = dialog.returnValue === "confirm";
        const omit = [...dialog.querySelectorAll("input[type=checkbox]:not(:checked)")].map((input) => input.value);
        dialog.remove();
        resolve(confirmed ? { omit } : null);
      }, { once: true });
      dialog.showModal();
    });

    async function generate(state, draft, thread) {
      draft.waiting = true;
      redraw(state);
      try {
        const res = await ask(state, "draft", { comment: thread.id, text: draft.text || "" });
        draft.id = res.id;
        if (!draft.waiting) {
          await ask(state, "cancel_draft", { ref: res.id });
          return;
        }
        draft.context = res.context;
        while (draft.waiting) {
          const reply = await request("/api/inbox/draft?id=" + encodeURIComponent(res.id));
          if (reply.status === "done") {
            draft.generated = true;
            draft.text = reply.draft;
            break;
          }
          if (reply.status === "error") throw new Error(reply.error || "未能起草回复");
          await new Promise((resolve) => setTimeout(resolve, 1000));
        }
      } catch (err) {
        draft.error = err.message;
      } finally {
        draft.waiting = false;
        redraw(state);
      }
    }

    async function act(state, action, thread, draft, key) {
      const review = (...args) => state.accountRevision === accountRevision && reviewDocument(...args);
      const c = state.detail.conv, comment = thread?.id || "";
      const notice = currentNotice(state)?.doc_notice, mid = notice?.id || "";
      const title = [c.name, thread?.title].filter(Boolean).join(" · ");
      if (action === "ai-toggle") {
        state.detail.doc.ai = await ask(state, state.detail.doc.ai.enabled ? "ai_disable" : "ai_enable");
      }
      if (action === "locate") await readThread(state, notice.comment_id);
      if (action === "list") {
        const result = await ask(state, "list", { cursor: state.next });
        mergeComments(state, result.comments);
        state.result.status = result.status;
        state.paged = true;
        state.next = result.next || "";
      }
      if (action === "replies") {
        const result = await ask(state, "replies", { comment, cursor: thread.next });
        mergeComments(state, [{ id: comment, replies: result.replies, next: result.next || "", repliesPaged: true }]);
      }
      if (action === "resolve" || action === "reopen") {
        const label = action === "resolve" ? "解决评论" : "重开评论";
        if (await review(label, title, "", label)) {
          const result = await ask(state, action, { comment });
          thread.solved = result.solved;
          mergeComments(state, result.comments);
          if (result.status === "refresh_failed") state.error = "评论状态已更新，暂时无法刷新。";
        }
      }
      if (action === "read" && await review("同步为飞书已读", c.name, currentNotice(state)?.text, "同步已读")) {
        await ask(state, "read", { notice: mid });
        (state.synced ||= new Set()).add(mid);
      }
      if (action === "review") {
        const text = draft.text.trim();
        const prepared = await ask(state, "prepare_reply", { comment, text });
        if (await review("确认以本人身份回复", `${title} · ${prepared.account}`, text, "确认发送")) {
          try {
            const result = await ask(state, "reply", { comment, text, ref: prepared.ref, proof: prepared.proof });
            mergeComments(state, result.comments || (result.reply ? [{ id: comment, replies: [result.reply] }] : []));
            if (result.status === "refresh_failed" || !result.reply) state.error = "回复已发送，请稍后刷新查看。";
            if (draft.reminder) reminderUsed(draft.reminder);
            discardDraft(state, key);
          } catch (err) {
            if (err.code === "uncertain") draft.uncertain = true;
            throw err;
          }
        }
      }
      if (action === "handoff") {
        const text = draft.text || "";
        const threadText = thread ? (thread.replies || []).map((r) => r.text).join("\n") : currentNotice(state)?.text || "";
        const parts = [
          ["quote", "被批注原文", thread?.quote],
          ["thread", "评论与回复", threadText],
          ["link", "飞书来源", state.detail.doc?.url],
        ].filter(([, , text]) => text);
        const confirmed = await review("确认交办给 Collie", title, text, "确认交办", parts);
        if (confirmed) {
          const excerpts = parts.filter(([id]) => id !== "link" && !confirmed.omit.includes(id)).map(([, , text]) => text);
          const result = await ask(state, "handoff", { comment, notice: comment ? "" : mid, text, excerpts,
            source_link: parts.some(([id]) => id === "link") && !confirmed.omit.includes("link") });
          discardDraft(state, key);
          const href = result.href || "";
          const action = /^#\/collie(?:\?entry=e[0-9]+)?$/.test(href)
            ? { label: "打开 Collie", onClick: () => { location.hash = href; } } : undefined;
          toast("已交办给 Collie", "", { action });
        }
      }
    }

    document.addEventListener("doc-visible", async (event) => {
      const state = options(event.target.dataset.docCard), notice = event.detail;
      if (!state || state.seen.has(notice) || document.visibilityState !== "visible") return;
      state.seen.add(notice);
      try { await ask(state, "seen", { notice }); }
      catch (err) { state.seen.delete(notice); console.debug("document notice progress:", err.message); }
    });
    document.addEventListener("input", (event) => {
      if (!event.target.matches("[data-doc-input]")) return;
      const card = cardOf(event.target), state = options(card.dataset.docCard), key = draftKey(state);
      const draft = state.drafts.get(key) || {};
      draft.text = event.target.value;
      state.drafts.set(key, draft);
      drafts.set(state.id, state.drafts);
      const preview = card.querySelector('[data-doc-action="review"]');
      const thread = state.threads.get(state.thread);
      if (preview) preview.disabled = !canReplyTo(state, thread, draft) || !draft.text.trim();
    });
    document.addEventListener("change", (event) => {
      const control = event.target;
      if (!control.matches("[data-doc-filter]")) return;
      const card = cardOf(control), state = options(card.dataset.docCard);
      state.filter = control.value;
      if (state.filter === "open" && state.threads.get(state.thread)?.solved) {
        state.thread = [...state.threads.values()].find((thread) => !thread.solved)?.id || "";
        state.scroll = 0;
      }
      redraw(state, "[data-doc-filter]");
    });
    document.addEventListener("click", async (event) => {
      const button = event.target.closest("[data-doc-mode], [data-doc-thread], [data-doc-notice], [data-doc-action]");
      if (!button) return;
      const state = options(cardOf(button).dataset.docCard);
      const { docMode, docThread, docNotice, docAction } = button.dataset;
      if (docMode) { state.mode = docMode; redraw(state, '[data-doc-mode][aria-pressed="true"]'); return; }
      if (docThread) { await readThread(state, docThread); redraw(state, '[data-doc-thread][aria-pressed="true"]'); return; }
      if (docNotice) { selectNotice(state, docNotice); redraw(state, `${button.closest(".doc-notices") ? ".doc-notices" : ".doc-threads"} [data-doc-notice="${CSS.escape(docNotice)}"]`); return; }
      const key = draftKey(state), draft = state.drafts.get(key) || {};
      const thread = state.threads.get(state.thread);
      if (["generate", "review", "handoff"].includes(docAction)) state.drafts.set(key, draft);
      if (docAction === "discard") {
        const queued = draft.waiting && draft.id;
        draft.waiting = false;
        discardDraft(state, key);
        redraw(state);
        if (queued) {
          try { await ask(state, "cancel_draft", { ref: queued }); }
          catch (err) { console.debug("document draft cancellation:", err.message); }
        }
        return;
      }
      if (docAction === "generate") { drafts.set(state.id, state.drafts); void generate(state, draft, thread); return; }
      if (state.busy) return;
      state.busy = true;
      button.disabled = true;
      state.error = "";
      try { await act(state, docAction, thread, draft, key); }
      catch (err) {
        state.error = err.message;
      }
      finally { state.busy = false; redraw(state, docAction === "ai-toggle" ? '[data-doc-action="ai-toggle"]' : ""); }
    });

    return async (detail, target) => {
      const state = sync(detail);
      const isNotice = target.startsWith("n-");
      const notice = isNotice && state.notices.find((row) => row.id === "doc:" + target.slice(2));
      try {
        if (notice?.doc_notice?.comment_id) await readThread(state, notice.doc_notice.comment_id);
        else if (notice) selectNotice(state, notice.id);
        else if (isNotice) throw new Error("这条通知暂无法定位");
        else await readThread(state, target);
      } catch (err) {
        selectNotice(state, notice?.id || "");
        state.linkError = err.message;
      }
      redraw(state);
      return !!state.thread && !state.linkError;
    };
  }
  function prefill(detail, text, reminder) {
    const state = sync(detail);
    if (!state.thread) return false;
    const key = state.thread + ":direct";
    const draft = state.drafts.get(key) || {};
    if (draft.text?.trim()) return false;
    state.drafts.set(key, { ...draft, text, reminder });
    drafts.set(state.id, state.drafts);
    state.mode = "direct";
    redraw(state);
    return true;
  }
  function clear() {
    accountRevision++;
    const card = document.querySelector(".doc-card");
    release(card);
    card?.remove();
    for (const dialog of document.querySelectorAll(".doc-review[open]")) dialog.close("cancel");
    for (const items of drafts.values()) for (const draft of items.values()) draft.waiting = false;
    drafts.clear();
    states?.clear();
  }
  window.collieInboxDocs = { bind, clear, mount, prefill, release, render };
})();
