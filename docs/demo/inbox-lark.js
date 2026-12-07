// Lark inbox message actions and topic navigation.
(() => {
  const { svg: ico } = window.collieIcons;
  const LIKE = "THUMBSUP";
  const RECALL_UNCERTAIN = "撤回结果不确定，请到飞书确认";
  const HOLD_MS = 470;
  const HOLD_SLOP = 10;
  const EMOJI_FALLBACK = {
    THUMBSUP: "👍", HEART: "❤️", LAUGH: "😂", THANKS: "🙏", EYES: "👀", PARTY: "🎉",
    OK: "👌", SMILE: "🙂", OnIt: "👀", SOB: "😭", CLAP: "👏", FIRE: "🔥",
  };
  let esc;
  const rawID = (m) => m.source_id || m.id;
  const availableMessage = (m) => m?.id && (!m.id.startsWith("out:") || m.source_id) && !["system", "recalled"].includes(m.view?.kind);
  const canRecall = (m) => availableMessage(m) && m.mine && m.can_recall;
  const summary = (m) => collieInboxMessage.legacyPreview(m?.text).replace(/\s+/g, " ").trim();
  const title = (m) => m?.view?.title || (m?.view?.forward ? m.view.subtitle : [...summary(m)].slice(0, 48).join("")) || "话题";
  const emojiCatalog = (lark) => new Map((lark?.emoji || []).map((e) => [e.key, e]));
  const emojiLabel = (e, key) => e?.label || EMOJI_FALLBACK[key] || key;
  const emojiIcon = (e, key) => {
    const text = esc(EMOJI_FALLBACK[key] || e?.label || key);
    const url = e?.url || "";
    return `<span class="lark-inbox-emoji" aria-hidden="true">${url.startsWith("/api/inbox/avatar?") ? `<img src="${esc(url)}" alt=""><span>${text}</span>` : text}</span>`;
  };
  function reactionRenderer(lark) {
    let emojis;
    return (m, entries = m.reactions) => {
      if (!entries?.length) return "";
      emojis ??= emojiCatalog(lark);
      return `<div class="lark-inbox-reactions">${entries.map((r) => {
        const names = (r.names || []).filter(Boolean);
        const count = Math.max(r.count || 0, names.length);
        const label = names.length === count && count > 0 && count <= 2 ? names.join("、") : `${count} 人`;
        const emoji = emojis.get(r.key);
        const name = emojiLabel(emoji, r.key);
        return `<button type="button" class="lark-inbox-reaction" data-lark-reaction="${esc(r.key)}"
          aria-pressed="${!!r.mine}" aria-label="${r.mine ? "撤销" : "回应"}${esc(name)}，${esc(label)}" title="${esc(names.join("、") || name)}">
          ${emojiIcon(emoji, r.key)}<span>${esc(label)}</span></button>`;
      }).join("")}</div>`;
    };
  }
  const messageAttrs = (m, lark) => lark && availableMessage(m) ? ' data-lark-message tabindex="0" aria-keyshortcuts="Shift+F10 ContextMenu"' : "";
  const button = (attr, icon, text, attrs = "") => `<button type="button" ${attr} ${attrs}>${ico(icon)}<span>${esc(text)}</span></button>`;
  const openButton = (m) => m.thread_id && (!m.root_id || m.root_id === rawID(m))
    ? button("data-lark-open-topic", "message-square-text", `${m.reply_count || 0} 条评论`, 'class="conv-chip-btn lark-topic-link"')
    : "";
  const subscribeButton = (m, head = false) => button("data-lark-subscribe", m.subscribed ? "check" : "bookmark-plus", m.subscribed ? "已订阅" : "订阅",
    `aria-pressed="${!!m.subscribed}"${head ? ` class="btn small lark-topic-follow" data-msg-id="${esc(m.id)}"` : ""}`);
  const isRoot = (m) => availableMessage(m) && m.thread_id && (!m.root_id || m.root_id === rawID(m));
  const commentsIn = (msgs, root) => msgs.filter((m) => rawID(m) !== rawID(root) && (m.thread_id === root.thread_id || m.root_id === rawID(root)));

  function topicCard(m, c, lark, reactions, clock, detail = false, unreadAnchor = false) {
    const like = m.reactions?.find((r) => r.key === LIKE);
    const heading = m.view?.kind === "post" ? m.view.title : "";
    let body;
    if (detail || m.view?.forward) {
      const view = heading ? { ...m.view, title: "" } : m.view;
      body = view && (view.kind !== "forward" || view.forward)
        ? collieInboxMessage.render(view, { convId: c.id, msgId: m.id, lark }) : window.collieInboxEmoji.text(m.text, lark, collieInboxMessage.plainText);
    } else {
      const text = collieInboxMessage.legacyPreview(m.text).trim();
      const preview = heading && text.startsWith(heading) ? text.slice(heading.length).trim() : text;
      body = window.collieInboxEmoji.text(preview.length > 240 ? preview.slice(0, 240).trimEnd() + "…" : preview, lark);
    }
    const headingHTML = window.collieInboxEmoji.text(heading, lark);
    const boundary = m.comment_boundary;
    const unreadComments = m.unread_comments && (!boundary || Math.max(boundary.badge, c.read_topics?.[boundary.stream]?.badge || 0) < boundary.last_badge);
    return `<li class="lark-topic-card" data-msg-id="${esc(m.id)}"${unreadAnchor ? " data-unread-anchor" : ""}>
      <div class="lark-topic-body${detail ? " im-rich" : ""}"${messageAttrs(m, lark)}>
        <div class="lark-topic-meta"><span class="conv-ava" aria-hidden="true">${esc((m.sender_name || "?").slice(0, 1))}${m.avatar ? `<img class="inbox-pic" src="${esc(m.avatar)}" alt="" loading="lazy" decoding="async">` : ""}</span>
          <b>${esc(m.mine ? "你" : m.sender_name || "")}</b><time>${esc(clock(m.at))}</time>${unreadAnchor === "exact" ? '<span class="lark-topic-unread">第一条未读话题</span>' : ""}${unreadComments ? '<span class="lark-topic-unread">有未读评论</span>' : ""}</div>
        ${heading ? `<h3>${detail ? headingHTML : `<button type="button" data-lark-open-topic>${headingHTML}</button>`}</h3>` : ""}
        ${body ? `<div class="lark-topic-content">${body}</div>` : ""}
        ${reactions(m, m.reactions?.filter((r) => r.key !== LIKE))}
      </div>
      <div class="lark-topic-acts">
        ${button("data-lark-like", "thumbs-up", `${like?.mine ? "已赞" : "点赞"}${like?.count ? ` ${like.count}` : ""}`, `aria-pressed="${!!like?.mine}"`)}
        ${button("data-lark-open-topic data-lark-comment", "message-square-text", `评论${m.reply_count ? ` ${m.reply_count}` : ""}`)}
        ${button("data-lark-forward data-lark-topic-forward", "forward", "转发")}
        ${subscribeButton(m)}
      </div>
    </li>`;
  }
  function topicFeed(msgs, c, lark, reactions, clock, renderMessage, filter, unreadID, unreadCount, history = "", unreadExact = false) {
    const roots = msgs.filter(isRoot);
    const rootIDs = new Set(roots.map(rawID));
    const threadIDs = new Set(roots.map((m) => m.thread_id));
    const orphan = (m) => !rootIDs.has(m.root_id) && !threadIDs.has(m.thread_id);
    const records = filter === "subscribed" ? roots.filter((m) => m.subscribed) : msgs.filter((m) => isRoot(m) || orphan(m));
    const tabs = [["all", "全部"], ["subscribed", "我订阅的"]].map(([key, text]) =>
      `<button type="button" data-lark-filter="${key}" aria-pressed="${filter === key}">${text}</button>`).join("");
    const unread = msgs.find((m) => m.id === unreadID);
    const cards = records.map((m, i, list) => {
      const anchor = unread && unreadCount > 0 && (m === unread ||
        (isRoot(m) && (m.thread_id === unread.thread_id || rawID(m) === unread.root_id)));
      return isRoot(m) ? topicCard(m, c, lark, reactions, clock, false, anchor && (unreadExact ? "exact" : true)) : renderMessage(m, i, list, anchor);
    }).join("");
    return `<div class="lark-topic-tabs" aria-label="筛选话题">${tabs}</div>
      <ul class="conv-msgs lark-topic-list lark-topic-feed" aria-label="话题列表">${history}${cards || `<li class="empty-row">${filter === "subscribed" ? "暂无订阅的话题" : "暂无话题"}</li>`}</ul>`;
  }
  function topicDetail(root, msgs, c, lark, reactions, clock, renderMessage) {
    const comments = commentsIn(msgs, root);
    return `<ul class="conv-msgs lark-topic-list" aria-label="话题详情">
      ${topicCard(root, c, lark, reactions, clock, true)}
      <li class="lark-topic-comments">评论 <span>${root.reply_count ?? comments.length}</span></li>
      ${comments.map(renderMessage).join("")}
      ${comments.length ? "" : '<li class="empty-row">暂无评论</li>'}
    </ul>`;
  }

  function messageIndex(messages) {
    const index = new Map();
    for (const message of messages) {
      const id = rawID(message);
      if (!index.has(id)) index.set(id, message);
    }
    return index;
  }

  function messageQuote(quote, messages, topicRoot, lark) {
    if (!quote) return "";
    const prefix = `回复 ${quote.sender_name}：`;
    const label = esc(prefix + quote.summary);
    const body = esc(prefix) + window.collieInboxEmoji.text(quote.summary, lark);
    const original = rawID(topicRoot || {}) === quote.message_id ? topicRoot
      : messages.get(quote.message_id);
    return original
      ? `<button type="button" class="lark-message-quote" data-conv-jump-quote="${esc(original.id)}" title="${label}">${body}</button>`
      : `<div class="lark-message-quote" title="${label}">${body}</div>`;
  }

  function messageReceipt(c, m) {
    if (c.kind === "group" && m.group_read && m.mine && !m.bot && (!m.ref || m.human) && availableMessage(m)) {
      return window.collieInboxGroupReceipts.button(m.group_read);
    }
    if (c.kind !== "dm" || c.tags?.includes("bot") || !m.mine || typeof m.peer_read !== "boolean" ||
        !availableMessage(m)) return "";
    const label = m.peer_read ? "已读" : "未读";
    return `<span class="lark-message-receipt${m.peer_read ? " read" : ""}" role="img" aria-label="${label}" title="${label}">${ico(m.peer_read ? "circle-check" : "circle")}</span>`;
  }

  function quoteHTML(reply, lark) {
    return reply?.message ? `<div class="lark-inbox-quote"><div><b>${reply.mode === "create_topic" ? "创建话题" : "回复"}${reply.message.sender_name ? ` · ${esc(reply.message.mine ? "你" : reply.message.sender_name)}` : ""}</b>
      <span>${window.collieInboxEmoji.text(collieInboxMessage.legacyPreview(reply.message.text).trim() || title(reply.message), lark)}</span></div>
      <button type="button" class="icon-btn" data-lark-cancel-reply aria-label="取消引用" title="取消引用">${ico("x")}</button></div>` : "";
  }

  function bind(root, hooks) {
    const dialog = document.createElement("dialog");
    dialog.className = "lark-inbox-menu";
    dialog.setAttribute("aria-label", "消息操作");
    document.body.append(dialog);

    let convID = "", target = null, trigger = null, down = null, heldTouch = false, ignoreClick = 0;
    let topic = null, filter = "all", reply = null, publish = false, topicRequest = null;
    let menu = null, menuClosing = null;
    let groupReceipts;
    const pending = new Set();
    // History can restore a forward form only until its submission is settled.
    const forwardForms = new Set();
    const getDetail = () => hooks.detail();
    const isCurrent = () => !!convID && getDetail()?.conv?.id === convID;
    const allMessages = () => [...(topic?.msgs || []), ...(getDetail()?.msgs || [])];
    const getMessage = (id) => id && allMessages().find((m) => m.id === id || rawID(m) === id);
    const rootFor = () => topic && (getMessage(rawID(topic.root)) || topic.root);
    const focusInput = () => root.querySelector("#inbox-detail [data-conv-input]")?.focus({ preventScroll: true });
    const redraw = () => hooks.draw();
    const fixed = (d, rect) => {
      const width = d.offsetWidth, height = d.offsetHeight;
      const x = Math.min(Math.max(8, rect.left), window.innerWidth - width - 8);
      const below = rect.bottom + 7;
      const y = below + height <= window.innerHeight - 8 ? below : Math.max(8, rect.top - height - 7);
      d.style.setProperty("--lark-menu-x", `${x}px`);
      d.style.setProperty("--lark-menu-y", `${y}px`);
    };
    const clearHold = () => {
      if (down) clearTimeout(down.timer);
      down = null;
    };
    const close = () => {
      menu = menuClosing = null;
      if (dialog.open) dialog.close();
      groupReceipts?.close();
    };
    function dismissMenu() {
      if (!dialog.open || menuClosing) return menuClosing;
      const back = hooks.menuBack();
      close();
      menuClosing = back;
      return back;
    }
    function reset(id = "") {
      close();
      clearHold();
      convID = id;
      topic = reply = topicRequest = null;
      filter = "all";
      publish = false;
      ignoreClick = 0;
    }
    function show(kind, el = trigger, snapshot) {
      if (menuClosing || !target || !el || !isCurrent()) return;
      menu = snapshot || { conv: convID, id: target.id, kind, forwardThread: target.forwardThread || "" };
      if (!snapshot) {
        if (kind === "forward") {
          menu.form = crypto.getRandomValues(new Uint32Array(4)).join("-");
          forwardForms.add(menu.form);
        }
        hooks.menuStep(menu, dialog.open);
      }
      const detail = kind === "forward-detail";
      dialog.classList.toggle("im-forward-dialog", detail);
      if (detail) {
        dialog.classList.toggle("forward", false);
        dialog.setAttribute("aria-label", target.view.forward.type === "topic" ? "话题详情" : "合并转发详情");
        dialog.innerHTML = collieInboxMessage.forwardView(target.view, true, getDetail().lark);
        trigger = el;
        if (!dialog.open) dialog.showModal();
        dialog.scrollTop = 0;
        return;
      }
      const d = getDetail(), emojis = emojiCatalog(d.lark);
      const quick = [...new Set([...(d.lark.recent_emoji || []), ...emojis.keys()])].filter((key) => emojis.has(key)).slice(0, 6);
      const pick = (key) => `<button type="button" data-lark-emoji="${esc(key)}" aria-label="${esc(emojiLabel(emojis.get(key), key))}"
        title="${esc(emojiLabel(emojis.get(key), key))}" aria-pressed="${!!target.reactions?.some((r) => r.key === key && r.mine)}">${emojiIcon(emojis.get(key), key)}</button>`;
      const heading = (text) => `<div class="lark-menu-head"><b>${text}</b><button type="button" class="icon-btn" data-lark-menu-close aria-label="关闭">${ico("x")}</button></div>`;
      const forwardTitle = target.forwardThread ? "转发话题" : "转发消息";
      const recall = kind === "recall";
      dialog.classList.toggle("forward", kind === "forward" || recall);
      dialog.setAttribute("aria-label", kind === "menu" ? "消息操作" : kind === "emoji" ? "表情回应" : recall ? "撤回消息" : forwardTitle);
      if (kind === "menu") {
        const topicHome = d.lark.topic_mode && !topic;
        const actions = [
          ["quote", "message-square-reply", "回复"],
          ["forward", "forward", "转发"],
          ["create_topic", "file-text", "创建话题"],
          ["copy", "copy", "复制"],
          ...(target.inbox_position?.proof ? [["read_through", "check-check", "读到这里"]] : []),
          ...(canRecall(target) ? [["recall", "undo-2", "撤回"]] : []),
        ].map(([action, icon, text]) => {
          const disabled = (action === "create_topic" && (d.conv.kind !== "group" || d.lark.topic_mode || target.thread_id)) ||
            (action === "quote" && topicHome && !isRoot(target));
          return button(`data-lark-menu-action="${action}"`, icon, text, disabled ? "disabled" : "");
        }).join("");
        dialog.innerHTML = `<div class="lark-menu-quick">${quick.map(pick).join("")}
          <button type="button" data-lark-more aria-label="更多表情" title="更多表情">${ico("ellipsis")}</button></div>
          <div class="lark-menu-actions">${actions}</div>`;
      } else if (kind === "emoji") {
        dialog.innerHTML = `${heading("表情回应")}${quick.length ? `<h3>常用表情</h3><div class="lark-menu-grid">${quick.map(pick).join("")}</div>` : ""}
          <h3>全部表情</h3><div class="lark-menu-grid">${[...emojis.keys()].map(pick).join("")}</div>
          ${emojis.size ? "" : '<p class="muted">暂时无法读取表情</p>'}`;
      } else if (recall) {
        const excerpt = [...summary(target)];
        const preview = excerpt.slice(0, 100).join("") + (excerpt.length > 100 ? "…" : "");
        dialog.innerHTML = `${heading("撤回消息")}
          <p class="lark-recall-preview"><b>${esc(d.conv.name || d.conv.chat)}</b><br>${esc(preview)}</p>
          <p class="form-error" role="alert" data-lark-recall-error></p>
          <div class="lark-forward-acts"><button type="button" class="btn ghost" data-lark-menu-close>取消</button>
          <button type="button" class="btn danger" data-lark-recall-confirm>确认撤回</button></div>`;
      } else {
        const items = hooks.convs().filter((c) => c.ext === "larkx" && c.kind !== "doc" && c.send_as !== "none");
        dialog.innerHTML = `${heading(forwardTitle)}
          <label for="lark-forward-target">转发到</label>
          <select id="lark-forward-target" data-lark-forward-target><option value="">选择飞书会话</option>
          ${items.map((c) => `<option value="${esc(c.id)}">${esc(c.name || c.chat)}</option>`).join("")}</select>
          <p class="form-error" role="alert" data-lark-forward-error></p>
          <div class="lark-forward-acts"><button type="button" class="btn ghost" data-lark-menu-close>取消</button>
          <button type="button" class="btn primary" data-lark-forward-confirm disabled>确认转发</button></div>`;
      }
      trigger = el;
      if (!dialog.open) dialog.showModal();
      fixed(dialog, el.getBoundingClientRect());
      dialog.querySelector("button:not([disabled])")?.focus({ preventScroll: true });
    }
    const consumedForward = (snapshot) => snapshot?.kind === "forward" && !forwardForms.has(snapshot.form);
    function syncMenu(next) {
      if (!next || next.conv !== convID || !isCurrent() || consumedForward(next)) {
        if (dialog.open || menuClosing) close();
        return;
      }
      if (dialog.open && menu?.id === next.id && menu.kind === next.kind && menu.forwardThread === next.forwardThread && menu.form === next.form) return;
      if (dialog.open || menuClosing) close();
      const msg = getMessage(next.id);
      const row = root.querySelector(`[data-msg-id="${CSS.escape(next.id)}"]`);
      const selector = next.kind === "forward-detail" ? "[data-lark-forward-view]"
        : next.forwardThread ? "[data-lark-topic-forward]" : "[data-lark-message]";
      const el = row?.querySelector(selector);
      if (!availableMessage(msg) || !el || (next.kind === "forward-detail" && !msg.view?.forward) ||
          (next.kind === "recall" && !canRecall(msg))) return;
      target = next.forwardThread ? { ...msg, forwardThread: next.forwardThread } : msg;
      show(next.kind, el, next);
    }
    function openMessage(el) {
      const msg = getMessage(el.closest("[data-msg-id]")?.dataset.msgId);
      if (!availableMessage(msg) || !getDetail()?.lark) return;
      target = msg;
      show("menu", el);
      return dialog.open;
    }
    function openHeldMessage(el) {
      if (!openMessage(el)) return;
      heldTouch = true;
      ignoreClick = performance.now() + 350;
    }
    const topicCardAt = (el) => !el.closest(".lark-topic-acts, .conv-ava, a, button:not(h3 button), input, select, textarea, [contenteditable], [role=button], [role=link]") &&
      el.closest(".lark-topic-feed .lark-topic-card");
    const selectionIn = (el) => { const s = window.getSelection(); return s && !s.isCollapsed && s.containsNode(el, true); };
    const openCard = (card, opener) => openTopic(getMessage(card.dataset.msgId), false, false, opener);
    let topicTap;
    root.addEventListener("click", (e) => {
      const card = topicCardAt(e.target), title = e.target.closest("button");
      if (!isCurrent() || !card) return;
      if (e.detail && (heldTouch || performance.now() < ignoreClick || topicTap?.moved || (!title && selectionIn(card)))) {
        e.stopImmediatePropagation();
        return;
      }
      if (!title) openCard(card);
    });
    function findBubble(e) {
      if (!e.target.closest || !getDetail()?.lark ||
          e.target.closest("a, button:not([data-lark-forward-view]), select, input, textarea, [contenteditable]")) return null;
      const bubble = e.target.closest("[data-lark-message]");
      return bubble && !selectionIn(topicCardAt(e.target) || bubble) ? bubble : null;
    }
    root.addEventListener("contextmenu", (e) => {
      const el = findBubble(e);
      if (!el) return;
      e.preventDefault();
      if (!dialog.open) {
        const isTouch = !!down;
        clearHold();
        if (isTouch) openHeldMessage(el);
        else if (openMessage(el) && e.pointerType === "touch") ignoreClick = performance.now() + 350;
      }
    });
    root.addEventListener("keydown", (e) => {
      if (e.key !== "ContextMenu" && !(e.key === "F10" && e.shiftKey) && e.key !== "Enter") return;
      const el = findBubble(e);
      if (!el || e.target !== el) return;
      e.preventDefault();
      const card = e.key === "Enter" && topicCardAt(el);
      if (card) openCard(card, "body");
      else openMessage(el);
    });
    root.addEventListener("pointerdown", (e) => {
      if (!e.isPrimary) return;
      if (!heldTouch) ignoreClick = 0;
      topicTap = e.pointerType === "touch" && topicCardAt(e.target) ? { x: e.clientX, y: e.clientY } : null;
      if (e.pointerType !== "touch") return;
      const el = findBubble(e);
      if (!el) return;
      clearHold();
      heldTouch = false;
      down = { x: e.clientX, y: e.clientY, timer: setTimeout(() => {
        if (el.isConnected) openHeldMessage(el);
      }, HOLD_MS) };
    }, { passive: true });
    root.addEventListener("pointermove", (e) => {
      if (topicTap && Math.hypot(e.clientX - topicTap.x, e.clientY - topicTap.y) > HOLD_SLOP) topicTap.moved = true;
      if (down && Math.hypot(e.clientX - down.x, e.clientY - down.y) > HOLD_SLOP) clearHold();
    }, { passive: true });
    root.addEventListener("scroll", clearHold, { capture: true, passive: true });
    for (const type of ["pointerup", "pointercancel"]) document.addEventListener(type, clearHold, { passive: true });
    document.addEventListener("touchend", (e) => {
      if (!heldTouch) return;
      e.preventDefault();
      heldTouch = false;
      ignoreClick = performance.now() + 350;
    }, { capture: true, passive: false });
    document.addEventListener("touchcancel", () => { heldTouch = false; }, { capture: true, passive: true });
    dialog.addEventListener("pointerdown", () => { if (!heldTouch) ignoreClick = 0; });
    dialog.addEventListener("click", (e) => {
      if (menuClosing || heldTouch || performance.now() < ignoreClick) { e.preventDefault(); return; }
      if (e.target === dialog) { dismissMenu(); return; }
      const b = e.target.closest("button");
      if (!b || b.disabled) return;
      if (b.hasAttribute("data-lark-menu-close") || b.hasAttribute("data-lark-forward-close")) { dismissMenu(); return; }
      if (b.hasAttribute("data-lark-more")) { show("emoji"); return; }
      if (b.dataset.larkEmoji) { react(b, target, b.dataset.larkEmoji); return; }
      if (b.hasAttribute("data-lark-forward-confirm")) {
        const dest = dialog.querySelector("[data-lark-forward-target]")?.value;
        if (dest) write(b, target, { action: "forward", target: dest, thread_id: target.forwardThread || undefined });
        return;
      }
      if (b.hasAttribute("data-lark-recall-confirm")) {
        const msg = getMessage(target?.id);
        if (canRecall(msg) && rawID(msg) === rawID(target)) {
          write(b, msg, { action: "recall", message_id: rawID(msg) });
        } else {
          dismissMenu();
          hooks.toast("这条消息暂不可撤回", "attn");
        }
        return;
      }
      dispatchMenu(b.dataset.larkMenuAction);
    });
    dialog.addEventListener("cancel", (e) => { e.preventDefault(); dismissMenu(); });
    dialog.addEventListener("change", (e) => {
      if (e.target.hasAttribute("data-lark-forward-target")) {
        dialog.querySelector("[data-lark-forward-confirm]").disabled = !e.target.value;
        dialog.querySelector("[data-lark-forward-error]").textContent = "";
      }
    });
    dialog.addEventListener("close", () => {
      if (dialog.open || !isCurrent()) return;
      redraw();
      if (trigger?.isConnected && document.activeElement === document.body) trigger.focus({ preventScroll: true });
    });
    document.addEventListener("error", (e) => {
      if (e.target.matches?.(".lark-inbox-emoji > img")) e.target.classList.add("failed");
    }, true);
    async function dispatchMenu(action) {
      if (!action || !target || !isCurrent()) return;
      if (action === "forward") { show("forward"); return; }
      if (action === "recall") { if (canRecall(target)) show("recall"); return; }
      const msg = target, id = convID, back = dismissMenu();
      if (action === "copy") {
        const text = collieInboxMessage.legacyPreview(msg.text) || trigger?.textContent?.trim() || "";
        if (!text) { hooks.toast("没有可以复制的文字", "attn"); return; }
        const ok = await hooks.copy(text);
        hooks.toast(ok ? "已复制" : "复制失败", ok ? "" : "attn");
        return;
      }
      // A reply can push a topic entry. Wait for the menu step to be popped first.
      await back;
      if (convID !== id || !isCurrent()) return;
      if (action === "read_through") await hooks.readThrough(msg);
      else if (action === "quote" && getDetail()?.lark?.topic_mode && !topic) {
        if (isRoot(msg)) await openTopic(msg, true);
      } else {
        reply = { message: msg, mode: action === "quote" && topic ? "comment" : action };
        publish = false;
        hooks.replyMode();
        redraw();
        focusInput();
      }
    }
    async function refreshTopic(notify = false) {
      if (!topic || !isCurrent()) return;
      if (topicRequest?.topic === topic) return topicRequest.promise;
      const query = topic, id = convID;
      const request = { topic: query };
      topicRequest = request;
      request.promise = hooks.action({ id, action: "topic", thread_id: query.root.thread_id, message_id: query.root.id })
        .then((res) => { if (topicRequest === request && topic === query && isCurrent()) query.msgs = res.msgs || []; })
        .catch((err) => { if (notify && topicRequest === request && topic === query && isCurrent()) hooks.toast(err.message, "attn"); })
        .finally(() => { if (topicRequest === request) topicRequest = null; });
      return request.promise;
    }
    async function openTopic(msg, comment, fromHistory = false, opener = comment ? "comment" : "title") {
      if (!msg?.thread_id) return;
      if (topic?.root.thread_id !== msg.thread_id) {
        close();
        topic = { root: msg, msgs: commentsIn(getDetail().msgs || [], msg) };
        reply = null;
        publish = false;
        hooks.topicChanged(msg.thread_id, fromHistory, msg.id, opener);
      }
      if (comment) hooks.replyMode();
      const wanted = topic;
      redraw();
      if (comment) focusInput();
      await refreshTopic(true);
      if (topic !== wanted || !isCurrent()) return;
      redraw();
      if (fromHistory) syncMenu(hooks.menuSnapshot());
      if (comment) focusInput();
    }
    async function openLinkedTopic(rootID, active) {
      if (!isCurrent() || !getDetail().lark || !active()) return false;
      const matches = (m) => isRoot(m) && rawID(m) === rootID;
      const known = getDetail().msgs?.find(matches);
      const res = await hooks.action({
        id: convID, action: "topic", message_id: rootID,
        ...(known && { thread_id: known.thread_id }),
      });
      if (!isCurrent() || !active()) return false;
      const msgs = res.msgs || [];
      const found = msgs.find(matches);
      if (!found) return false;
      topic = { root: found, msgs };
      reply = null;
      publish = false;
      hooks.topicChanged(found.thread_id, true, found.id, "title");
      hooks.replyMode();
      redraw();
      syncMenu(hooks.menuSnapshot());
      return true;
    }
    async function write(b, msg, body) {
      if (!msg || !isCurrent()) return;
      const id = convID, key = `${id}:${body.message_id || msg.id}:${body.action}:${body.key || ""}`;
      if (pending.has(key)) return;
      pending.add(key);
      const inMenu = dialog.open && dialog.contains(b);
      const recall = body.action === "recall", forward = body.action === "forward";
      const form = forward ? menu.form : undefined;
      const formOpen = () => dialog.open && (forward ? menu?.form === form : inMenu && dialog.contains(b));
      const formError = inMenu && (recall || forward) ? dialog.querySelector(`[data-lark-${body.action}-error]`) : null;
      if (formError) formError.textContent = "";
      hooks.busy(b);
      let sent = false;
      try {
        await hooks.action({ id, message_id: msg.id, ...body });
        sent = true;
        if (forward) {
          forwardForms.delete(form);
          hooks.toast("已转发");
        }
        if (convID === id && isCurrent()) {
          if (formOpen()) await dismissMenu();
          if (convID !== id || !isCurrent()) return;
          topicRequest = null;
          await hooks.reload();
        }
      } catch (err) {
        const transportFailure = err instanceof TypeError && err.status == null;
        const uncertain = !sent && (forward || recall) && (err.code === "uncertain" || transportFailure);
        if (uncertain && forward) forwardForms.delete(form);
        if (uncertain && formOpen()) dismissMenu();
        const fallback = recall ? RECALL_UNCERTAIN : "没有收到转发回执，消息可能已经转发，请到飞书确认";
        const message = uncertain && transportFailure ? fallback : err.message;
        if (!sent && !uncertain && formError && dialog.open && dialog.contains(b)) {
          formError.textContent = message;
          if (trigger?.isConnected) fixed(dialog, trigger.getBoundingClientRect());
        } else {
          hooks.toast(message, "attn");
        }
      } finally {
        pending.delete(key);
        hooks.busy(b, false);
      }
    }
    function react(b, msg, key) {
      return write(b, msg, { action: "reaction", key, active: !msg?.reactions?.some((r) => r.key === key && r.mine) });
    }
    function leaveTopic() {
      close();
      clearHold();
      topic = reply = null;
      topicRequest = null;
      hooks.topicChanged("", true);
      redraw();
    }
    function syncTopic(threadID) {
      if (!isCurrent() || threadID === (topic?.root.thread_id || "")) return;
      if (!threadID) { leaveTopic(); return; }
      const m = getDetail().msgs?.find((m) => isRoot(m) && m.thread_id === threadID);
      if (m) openTopic(m, false, true);
    }
    function click(b, event) {
      if (!isCurrent()) return false;
      if (Object.hasOwn(b.dataset, "inlineEmoji") && !b.closest(".doc-card")) {
        return window.collieInboxEmoji.click(b, getDetail().lark, b.closest(".conv-cbox")?.querySelector("[data-conv-input], [data-conv-draft-text]"), event);
      }
      const data = b.dataset;
      const msg = getMessage(b.closest("[data-msg-id]")?.dataset.msgId);
      if (msg?.group_read && Object.hasOwn(data, "larkReaders")) {
        groupReceipts ??= window.collieInboxGroupReceipts.bind({ ...hooks, esc });
        void groupReceipts.open(b, convID, msg);
      } else if (data.larkFilter) {
        if (filter !== data.larkFilter) {
          hooks.topicScroll(filter, data.larkFilter);
          filter = data.larkFilter;
          redraw();
        }
      } else if (Object.hasOwn(data, "larkBack")) {
        if (!hooks.topicBack(topic?.root.thread_id)) leaveTopic();
      } else if (Object.hasOwn(data, "larkPublish")) {
        publish = true;
        reply = null;
        hooks.replyMode();
        redraw();
        focusInput();
      } else if (Object.hasOwn(data, "larkCancelReply")) {
        reply = null;
        publish = false;
        redraw();
        focusInput();
      } else if (msg && Object.hasOwn(data, "larkOpenTopic")) {
        openTopic(msg, Object.hasOwn(data, "larkComment"));
      } else if (msg?.view?.forward && Object.hasOwn(data, "larkForwardView")) {
        if (!heldTouch && performance.now() >= ignoreClick) {
          target = msg;
          show("forward-detail", b);
        }
      } else if (msg && Object.hasOwn(data, "larkForward")) {
        target = { ...msg, forwardThread: Object.hasOwn(data, "larkTopicForward") ? msg.thread_id : "" };
        show("forward", b);
      } else if (msg && Object.hasOwn(data, "larkSubscribe")) {
        write(b, msg, { action: "subscribe", thread_id: msg.thread_id, active: !msg.subscribed });
      } else if (msg && Object.hasOwn(data, "larkLike")) {
        react(b, msg, LIKE);
      } else if (msg && data.larkReaction) {
        react(b, msg, data.larkReaction);
      } else return false;
      return true;
    }
    function sendOpts() {
      if (!isCurrent()) return null;
      if (reply) return { reply_to: reply.message.id, reply_mode: reply.mode };
      if (topic) return { reply_to: topic.root.id, reply_mode: "comment" };
      return getDetail()?.lark?.topic_mode ? { reply_mode: "publish" } : null;
    }
    function sent(opts) {
      if (!opts || !isCurrent()) return;
      if (reply?.message.id === opts.reply_to) reply = null;
      if (opts.reply_mode === "publish") publish = false;
      topicRequest = null;
    }
    const opts = () => isCurrent() ? { topicRoot: rootFor(), topicMsgs: topic?.msgs, topicFilter: filter, larkReply: reply, larkPublish: publish } : {};
    return { reset, close, refreshTopic, click, sendOpts, sent, opts, syncTopic, syncMenu, consumedForward, openLinkedTopic, interacting: () => dialog.open || !!root.querySelector(".inline-emoji-picker:popover-open") || !!down || groupReceipts?.interacting() };
  }

  window.collieInboxLark = { init: (escape) => { esc = escape; }, bind, reactionRenderer, messageAttrs, openButton, isRoot, topicFeed, topicDetail, messageIndex, messageQuote, messageReceipt, quoteHTML, title, subscribeButton };
})();
