(() => {
  "use strict";

  const states = new Map();
  const modes = [
    ["direct", "message-square-reply", "我直接回复", "回复此条文档评论…", "本人身份 · 发送前确认"],
    ["ai", "sparkles", "AI 帮回", "给 AI 的回复要求（选填）", "读取当前评论对应的文档片段"],
    ["collie", "bot", "发给 Collie", "交办要求（选填）", "附上你选择的评论和来源"],
  ];
  const statusText = {
    oauth_required: "连接飞书用户授权后可查看评论和原文",
    account_mismatch: "文档授权与当前扫码账号不一致",
    permission: "当前账号无权读取完整评论",
    missing: "文档或评论已不可用",
    offline: "飞书暂未连接",
    unavailable: "暂时无法读取完整评论",
    timeout: "读取飞书评论超时",
    notifications_only: "在飞书中查看完整评论",
    partial: "部分评论暂未加载",
  };
  const esc = (text) => window.collieMarkdown.esc(text);
  const ico = (name) => window.collieIcons.svg(name);
  const options = (id) => states.get(id);
  const draftKey = (state) => (state.thread || "notice:" + state.notice) + ":" + state.mode;
  const button = (action, label, disabled = false, classes = "btn primary conv-act-btn") =>
    `<button type="button" class="${classes}" data-doc-action="${action}"${disabled ? " disabled" : ""}>${label}</button>`;
  const disabled = (yes) => yes ? " disabled" : "";
  const press = (yes) => yes ? " on" : "";

  function sourceLink(input, block = "") {
    try {
      const url = new URL(input);
      if (url.protocol !== "https:" || url.username || url.password) return "";
      if (block && /^[\w-]{1,128}$/.test(block)) url.hash = block;
      return url.href;
    } catch (err) {
      if (err instanceof TypeError) return "";
      throw err;
    }
  }

  function mergeComments(state, list) {
    for (const thread of list || []) {
      const old = state.threads.get(thread.id);
      const rows = new Map((old?.replies || []).map((reply) => [reply.id, reply]));
      for (const reply of thread.replies || []) rows.set(reply.id, reply);
      const replies = [...rows.values()].sort((a, b) => (a.at || 0) - (b.at || 0));
      state.threads.set(thread.id, { ...old, ...thread, replies });
    }
  }

  function sync(detail) {
    const id = detail.conv.id;
    let state = states.get(id);
    if (!state) {
      state = { id, mode: "direct", drafts: new Map(), threads: new Map(), seen: new Set(),
        thread: "", notice: "", filter: "all", scroll: 0 };
      states.set(id, state);
    }
    if (state.detail !== detail) {
      state.detail = detail;
      const doc = detail.doc || {};
      state.result = doc.result || {};
      state.notices = [...(detail.msgs || [])].reverse();
      if (state.result.status && !["ok", "partial"].includes(state.result.status)) {
        state.threads.clear();
        state.thread = "";
      }
      mergeComments(state, state.result.comments);
      if (!state.paged) state.next = state.result.next || "";
      if (!state.thread && !state.notice) {
        state.thread = state.threads.keys().next().value || "";
        if (!state.thread) state.notice = state.notices[0]?.id || "";
      }
    }
    return state;
  }

  function currentNotice(state) {
    return state.notices.find((m) => m.id === state.notice);
  }

  function timeline(rows) {
    return `<ol class="doc-messages" aria-label="评论与回复">${rows.map((m, i) => {
      const author = m.mine ? "你" : m.author || m.sender_name || "文档成员";
      const date = typeof m.at === "number" ? m.at * 1000 : m.at;
      return `<li class="doc-message${i ? " doc-reply" : ""}"><span class="doc-person" aria-hidden="true">${esc(Array.from(author)[0])}</span>
        <div><div class="doc-message-meta"><b>${esc(author)}</b>${date ? `<time>${esc(collieExt.shortTime(date))}</time>` : ""}
          <span>${i ? "回复" : "评论"}</span>${m.at_me ? "<strong>@你</strong>" : ""}</div><p>${esc(m.text)}</p></div></li>`;
    }).join("")}</ol>`;
  }

  function dock(state, thread) {
    const [mode, , , placeholder, hint] = modes.find(([id]) => id === state.mode);
    const draft = state.drafts.get(draftKey(state)) || {};
    const canReply = !!(thread && !thread.solved && !thread.whole && state.result.can_reply && !draft.uncertain);
    const canDraft = !!(thread && !thread.solved && state.result.can_draft);
    const canAct = mode === "collie" || (mode === "direct" ? canReply : canDraft);
    const waiting = !!draft.waiting;
    let content;
    if (mode === "ai" && draft.generated) {
      content = `<div class="conv-draft">
        <div class="conv-draft-head"><b class="conv-draft-title">${ico("sparkles")} 回复草稿</b><span class="muted">待你确认</span></div>
        ${draft.context?.length ? `<details class="doc-context"><summary>查看已读取的文档片段</summary>${draft.context.map((s) => `<p>${esc(s)}</p>`).join("")}</details>` : ""}
        <div class="doc-editor cbox"><textarea class="conv-draft-text" aria-label="编辑回复草稿" data-doc-input>${esc(draft.text)}</textarea></div>
        <div class="doc-controls">${button("discard", "放弃草稿", waiting, "btn ghost")}${button("review", "预览回复", !canReply || !draft.text?.trim() || waiting)}</div>
      </div>`;
    } else {
      const action = mode === "ai" ? "generate" : mode === "collie" ? "handoff" : "review";
      const label = mode === "ai" ? state.result.can_context && thread?.block && !draft.commentsOnly ? "读文档并起草" : "按当前评论起草" : mode === "collie" ? "预览交办" : "预览回复";
      const disabledHint = thread?.solved ? "评论已解决" : thread?.whole ? "全文评论请在飞书回复" : draft.uncertain ? "请到飞书确认回复是否发出" : "请在飞书中回复";
      content = `<div class="conv-dock-hint">${ico(mode === "ai" ? "file-text" : "info")}<span>${canAct ? hint : disabledHint}</span></div>
        <div class="doc-editor cbox"><textarea aria-label="${placeholder}" placeholder="${placeholder}" data-doc-input${disabled(waiting || !canAct)}>${esc(draft.text || "")}</textarea>
        <div class="doc-controls conv-cbar">${waiting ? `${button("discard", "取消起草", false, "btn ghost")}<span role="status">正在起草…</span>`
          : button(action, label, !canAct || (mode === "direct" && !draft.text?.trim()))}</div></div>`;
    }
    return `<div class="conv-dock" data-mode="${mode}">
      <div class="conv-modes" role="group" aria-label="处理方式">${modes.map(([id, icon, label]) =>
        `<button type="button" class="conv-mode${press(mode === id)}" aria-pressed="${mode === id}" data-doc-mode="${id}">${ico(icon)}${label}</button>`).join("")}</div>
      <div class="conv-dock-body">${draft.error ? `<p class="doc-status" role="status">${esc(draft.error)}</p>` : ""}${content}</div></div>`;
  }

  function render(detail) {
    const state = sync(detail), c = detail.conv, doc = detail.doc || {};
    const t = state.threads.get(state.thread), notice = currentNotice(state), n = notice?.doc_notice;
    const source = sourceLink(doc.url), anchor = source && t?.block && sourceLink(doc.url, t.block);
    const tabs = [...state.threads.values()].filter((thread) => state.filter === "all" || !thread.solved);
    const showNotices = state.notices.length > 0;
    const empty = state.linkError || statusText[state.result.status] || (!notice && (state.filter === "open" ? "没有未解决的评论" : "没有可读取的评论"));
    const chip = (type, key, label, active) => `<button type="button" class="inbox-chip${press(active)}" aria-pressed="${active}" data-doc-${type}="${esc(key)}">${esc(label)}</button>`;
    return `<article class="card conv-card doc-card" data-doc-card="${esc(c.id)}">
      <div class="card-h conv-head">
        <button type="button" class="icon-btn conv-back" data-conv-close aria-label="返回会话列表">${ico("chevron-left")}</button>
        <div class="conv-title"><span class="inbox-ava">${ico("file-text")}</span><div class="conv-title-meta"><div class="conv-title-name">${esc(c.name)}</div>
        <div class="conv-title-sub">飞书 · 文档评论</div></div></div>
        ${source ? `<a class="btn small ghost" href="${esc(anchor || source)}" target="_blank" rel="noopener noreferrer">${ico("external-link")}<span>在飞书查看</span></a>` : ""}
      </div>
      ${tabs.length || showNotices || state.threads.size ? `<div class="doc-threadbar">
        <div class="doc-threads" role="group" aria-label="评论线程">
          ${tabs.map((thread) => chip("thread", thread.id, thread.title || "文档评论", state.thread === thread.id)).join("")}
          ${showNotices ? chip("notice", notice?.id || state.notices[0].id, "通知", !t && !!notice) : ""}
        </div>
        ${state.threads.size ? `<select class="doc-thread-filter" aria-label="筛选评论" data-native data-doc-filter>
          <option value="all">全部</option><option value="open"${state.filter === "open" ? " selected" : ""}>未解决</option></select>` : ""}
      </div>` : ""}
      <div class="doc-scroll">
        ${t && state.result.status === "partial" ? '<p class="doc-status" role="status">部分评论暂未加载</p>' : ""}
        ${state.error ? `<p class="doc-status" role="status">${esc(state.error)}</p>` : ""}
        ${t ? `<div class="doc-title"><h2>${esc(t.title || "文档评论")}</h2><span class="pill ${t.solved ? "ok" : "attn"}">${t.solved ? "已解决" : "待处理"}</span>
          ${state.result.can_resolve ? button(t.solved ? "reopen" : "resolve", t.solved ? "重开" : "解决", !!state.busy, "btn ghost small doc-resolve") : ""}</div>
          ${t.quote ? `<section class="doc-quote" aria-label="被批注原文"><div class="doc-quote-meta">${ico("quote")}<b>被批注原文</b>
            ${anchor ? `<a href="${esc(anchor)}" target="_blank" rel="noopener noreferrer">查看原文位置</a>` : "<span>原文位置暂不可用</span>"}
            </div><blockquote>${esc(t.quote)}</blockquote></section>`
            : `<div class="muted">${t.whole ? "全文评论" : "当前评论没有可用的选区原文"}</div>`}
          ${timeline(t.replies || [])}${t.next ? button("replies", "加载更多回复", !!state.busy, "btn ghost") : ""}`
        : `${empty ? `<p class="doc-status" role="status">${esc(empty)}</p>` : ""}
          ${doc.can_authorize && ["oauth_required", "account_mismatch"].includes(state.result.status) ? button("authorize", "连接飞书授权", !!state.busy, "btn ghost") : ""}
          ${notice ? `${state.notices.length > 1 ? `<select aria-label="选择通知" data-native data-doc-notices>${state.notices.map((m) =>
            `<option value="${esc(m.id)}"${m.id === notice.id ? " selected" : ""}>${esc(m.sender_name || "飞书通知")} · ${esc(m.text?.slice(0, 28))}</option>`).join("")}</select>` : ""}
            ${timeline([notice])}${n?.comment_id ? button("locate", "查看对应评论", !!state.busy, "btn ghost") : "<p class='muted'>这条通知暂无法定位到具体评论</p>"}
            ${n?.unread && doc.read_back && !state.synced?.has(n.id) ? button("read", "同步为飞书已读", !!state.busy, "btn ghost") : ""}` : ""}`}
        ${state.next ? button("list", "加载更早评论", !!state.busy, "btn ghost") : ""}
      </div>
      ${dock(state, t)}
    </article>`;
  }

  function mounted(root, state) {
    const scroller = root.querySelector(".doc-scroll");
    scroller.scrollTop = state.scroll;
    scroller.addEventListener("scroll", () => { state.scroll = scroller.scrollTop; }, { passive: true });
    const firstLine = scroller.querySelector(".doc-message");
    const pending = state.notices.filter((row) => {
      const n = row.doc_notice;
      return n?.unread && !n.seen && !state.seen.has(n.id) &&
        (row.id === state.notice && !state.thread || n.comment_id && n.comment_id === state.thread);
    });
    if (!firstLine || !pending.length) return;
    const visible = new IntersectionObserver(([entry], observer) => {
      if (!root.isConnected) { observer.disconnect(); return; }
      if (!entry.isIntersecting) return;
      observer.disconnect();
      for (const row of pending) root.dispatchEvent(new CustomEvent("doc-visible", { bubbles: true, detail: row.doc_notice.id }));
    }, { root: scroller });
    visible.observe(firstLine);
    root._docObserver = visible;
  }

  function bind(request, reminderUsed, toast) {
    const cardOf = (target) => target.closest(".doc-card");
    const ask = (state, action, params = {}) =>
      request("/api/inbox/lark-doc", { body: { id: state.id, action, ...params } });
    const redraw = (state, focus = "") => {
      const old = document.querySelector(`.doc-card[data-doc-card="${CSS.escape(state.id)}"]`);
      if (!old) return;
      old._docObserver?.disconnect();
      old.outerHTML = render(state.detail);
      const next = document.querySelector(`.doc-card[data-doc-card="${CSS.escape(state.id)}"]`);
      mounted(next, state);
      if (focus) next.querySelector(focus)?.focus({ preventScroll: true });
    };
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
    const review = (title, target, text, label, parts = []) => new Promise((resolve) => {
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
      const withContext = !!(state.result.can_context && thread.block && !draft.commentsOnly);
      draft.waiting = true;
      redraw(state);
      try {
        const res = await ask(state, "draft", { comment: thread.id, context: withContext, text: draft.text || "" });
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
        if (withContext && ["permission", "no_context", "missing"].includes(err.code)) draft.commentsOnly = true;
      } finally {
        draft.waiting = false;
        redraw(state);
      }
    }

    async function act(state, action, thread, draft) {
      const c = state.detail.conv, comment = thread?.id || "";
      const notice = currentNotice(state)?.doc_notice, mid = notice?.id || "";
      const title = [c.name, thread?.title].filter(Boolean).join(" · ");
      if (action === "authorize") {
        const result = await ask(state, action);
        const url = new URL(result.url);
        if (url.protocol !== "https:" || !["accounts.feishu.cn", "accounts.larksuite.com"].includes(url.hostname)) {
          throw new Error("飞书授权地址无效");
        }
        location.assign(url.href);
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
        mergeComments(state, [{ id: comment, replies: result.replies, next: result.next || "" }]);
      }
      if (action === "resolve" || action === "reopen") {
        const label = action === "resolve" ? "解决评论" : "重开评论";
        if (await review(label, title, "", label)) {
          const result = await ask(state, action, { comment });
          thread.solved = result.solved;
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
            mergeComments(state, [{ id: comment, replies: [result.reply] }]);
            if (draft.reminder) reminderUsed(draft.reminder);
            draft.text = "";
            draft.generated = false;
            delete draft.reminder;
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
          draft.text = "";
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
      const preview = card.querySelector('[data-doc-action="review"]');
      const thread = state.threads.get(state.thread);
      if (preview) preview.disabled = !thread || thread.solved || thread.whole ||
        !state.result.can_reply || draft.uncertain || !draft.text.trim();
    });
    document.addEventListener("change", (event) => {
      const control = event.target;
      if (!control.matches("[data-doc-filter], [data-doc-notices]")) return;
      const card = cardOf(control), state = options(card.dataset.docCard);
      if (control.matches("[data-doc-filter]")) {
        state.filter = control.value;
        if (state.filter === "open" && state.threads.get(state.thread)?.solved) {
          state.thread = [...state.threads.values()].find((thread) => !thread.solved)?.id || "";
          state.scroll = 0;
        }
      } else selectNotice(state, control.value);
      redraw(state, control.matches("[data-doc-filter]") ? "[data-doc-filter]" : "[data-doc-notices]");
    });
    document.addEventListener("click", async (event) => {
      const button = event.target.closest("[data-doc-mode], [data-doc-thread], [data-doc-notice], [data-doc-action]");
      if (!button) return;
      const state = options(cardOf(button).dataset.docCard);
      const { docMode, docThread, docNotice, docAction } = button.dataset;
      if (docMode) { state.mode = docMode; redraw(state, '[data-doc-mode][aria-pressed="true"]'); return; }
      if (docThread) { await readThread(state, docThread); redraw(state, '[data-doc-thread][aria-pressed="true"]'); return; }
      if (docNotice) { selectNotice(state, docNotice); redraw(state, '[data-doc-notice][aria-pressed="true"]'); return; }
      const key = draftKey(state), draft = state.drafts.get(key) || {};
      const thread = state.threads.get(state.thread);
      state.drafts.set(key, draft);
      if (docAction === "discard") {
        const queued = draft.waiting && draft.id;
        draft.waiting = false;
        state.drafts.delete(key);
        redraw(state);
        if (queued) {
          try { await ask(state, "cancel_draft", { ref: queued }); }
          catch (err) { console.debug("document draft cancellation:", err.message); }
        }
        return;
      }
      if (docAction === "generate") { void generate(state, draft, thread); return; }
      if (state.busy) return;
      state.busy = true;
      state.error = "";
      try { await act(state, docAction, thread, draft); }
      catch (err) { state.error = err.message; }
      finally { state.busy = false; redraw(state); }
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
    state.mode = "direct";
    const card = document.querySelector(`.doc-card[data-doc-card="${CSS.escape(state.id)}"]`);
    if (card) {
      card._docObserver?.disconnect();
      const root = card.parentElement;
      card.outerHTML = render(detail);
      mount(root);
    }
    return true;
  }

  function mount(root) {
    const card = root.querySelector(".doc-card");
    if (!card || card._docMounted) return;
    card._docMounted = true;
    mounted(card, options(card.dataset.docCard));
  }

  function patch(previous, next) {
    if (previous?.dataset.docCard !== next?.dataset.docCard || !previous?.dataset.docCard) return false;
    previous._docObserver?.disconnect();
    const focused = document.activeElement;
    const name = previous.contains(focused) ? [...focused.attributes].find((attr) => attr.name.startsWith("data-doc-")) : null;
    const selector = name ? `[${name.name}="${CSS.escape(name.value)}"]` : "";
    const selection = focused instanceof HTMLTextAreaElement ? [focused.selectionStart, focused.selectionEnd] : null;
    const open = previous.querySelector(".doc-context[open]");
    if (open) next.querySelector(".doc-context")?.setAttribute("open", "");
    previous.replaceWith(next);
    const same = selector && next.querySelector(selector);
    if (same) {
      same.focus({ preventScroll: true });
      if (selection && same instanceof HTMLTextAreaElement) same.setSelectionRange(...selection);
    }
    return true;
  }

  window.collieInboxDocs = { bind, mount, patch, prefill, render };
})();
