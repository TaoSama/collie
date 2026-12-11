collieApp.register(function* (shared) {
  "use strict";
  yield {
    get extMessageRow() { return extMessageRow; },
    get quoteExternalText() { return quoteExternalText; },
    get quoteSelectionToCollie() { return quoteSelectionToCollie; },
    get completedExternalSessions() { return completedExternalSessions; },
    get notifyExternalCompletions() { return notifyExternalCompletions; },
    get showExternalResult() { return showExternalResult; },
    get revealExternalResultInThread() { return revealExternalResultInThread; },
  };

  const tx = (key, params, fallback) => globalThis.CollieI18n?.t(key, params) ?? fallback;
  const externalName = (item, fallback = "") => {
    const name = item ? (0, shared.extName)(item) : "";
    return name || item?.id || item?.session || fallback;
  };
  const externalKey = (item) => item.session
    ? (0, shared.markKey)(item.machine || "", item.kind || "", item.session)
    : [item.hub || "", item.machine || "", item.kind || "", item.id].join("|");
  const copyLabel = (label = tx("ext.copyQuote", null, "复制引用")) => `${(0, shared.ico)("quote")}<span>${(0, shared.esc)(label)}</span>`;

  function extMessageRow(msg, index, className, body, virtualId = "") {
    const user = msg.kind === "user";
    const label = tx("ext.copyQuote", null, "复制引用");
    const share = virtualId && typeof shared.nonMainShare?.shareActHTML === "function"
      ? (0, shared.nonMainShare.shareActHTML)(msg)
      : "";
    const copy = String(msg.text || "").trim()
      ? `<button type="button" class="msg-act-pill" data-x-copy-quote="${index}" aria-label="${(0, shared.esc)(label)}" title="${(0, shared.esc)(label)}">${copyLabel(label)}</button>`
      : "";
    const actions = share || copy ? `<div class="msg-acts">${share}${copy}</div>` : "";
    const dataId = virtualId ? ` data-id="${(0, shared.esc)(virtualId)}"` : "";
    return `<div class="ext-msg-wrap${user ? " is-user" : ""}"><div class="${className}" data-x-msg="${index}"${dataId}>${body}</div>${actions}</div>`;
  }

  function quoteExternalText(item, msg) {
    const head = tx("ext.quoteClipboard", { name: externalName(item) }, `[引用 · 外部会话「${externalName(item)}」]`);
    return `${head} ${String(msg.text || "")}`;
  }

  function sourceWho(name) {
    const raw = tx("ext.quoteSource", { name }, `外部会话 · ${name}`);
    const clean = (0, shared.plainLine)(raw).replace(/[：:]/g, " ").replace(/\s+/g, " ").trim();
    return clean.length > 40 ? clean.slice(0, 39) + "…" : clean;
  }
  function externalQuoteWho(item) {
    return sourceWho(externalName(item));
  }

  function completedExternalSessions(previous, next) {
    const before = new Map(previous.map((item) => [externalKey(item), item]));
    return next.filter((item) => {
      const beforeStatus = before.get(externalKey(item))?.status;
      return item.status === "idle" && (beforeStatus === "working" || beforeStatus === "waiting");
    });
  }

  let completionPrimed = false;
  function notifyExternalCompletions(previous, next) {
    const completed = completedExternalSessions(previous, next);
    if (!completionPrimed) {
      completionPrimed = true;
      return completed;
    }
    for (const item of completed) {
      const name = externalName(item);
      (0, shared.toast)(tx("ext.completed", { name }, `外部会话「${name}」已完成本轮`), "", {
        action: {
          label: tx("ext.viewResult", null, "查看结果 →"),
          onClick: () => Promise.resolve().then(() => showExternalResult(item.id)),
        },
      });
    }
    return completed;
  }

  let copiedButton = null, copiedTimer = 0;
  function markCopied(button) {
    clearTimeout(copiedTimer);
    if (copiedButton?.isConnected) {
      copiedButton.classList.remove("copied");
      copiedButton.innerHTML = copyLabel();
    }
    copiedButton = button;
    button.classList.add("copied");
    button.innerHTML = `${(0, shared.ico)("check")}<span>${(0, shared.esc)(tx("ext.copiedQuoteShort", null, "已复制引用"))}</span>`;
    copiedTimer = setTimeout(() => {
      if (copiedButton !== button) return;
      button.classList.remove("copied");
      button.innerHTML = copyLabel();
      copiedButton = null;
    }, 2600);
  }

  function gotoCollie() {
    if (shared.view !== "collie") {
      location.hash = "#/collie";
      (0, shared.route)();
    }
  }
  function quoteInCollie(item, msg) {
    gotoCollie();
    (0, shared.setReply)({ who: externalQuoteWho(item), text: String(msg.text || "") });
  }
  // The open external session, or the history record behind an h: route.
  function currentExtItem() {
    const cur = shared.extCur || "";
    if (cur.startsWith("h:")) {
      const hist = shared.historyEntry?.(cur.slice(2));
      // A record that disappeared from the list must not fall back to the raw
      // h:<id> route key, which would leak an internal identifier.
      if (hist) return hist;
      return { name: tx("hist.endedTitle", null, "已结束的会话") };
    }
    return shared.ext.find((row) => row.id === cur) || { id: cur };
  }
  // Read-only external and history sessions: carry the selection to the main
  // Collie composer, naming the session it came from.
  function quoteSelectionToCollie(text) {
    const cur = shared.extCur || "";
    let who;
    if (cur.startsWith("h:")) {
      // Prefer the same canonical name the history header uses; fall back to a
      // generic, identifier-free label when the record is gone.
      const hist = shared.historyEntry?.(cur.slice(2));
      const name = hist
        ? (shared.histName?.(hist) || (0, shared.extName)(hist))
        : tx("hist.endedTitle", null, "已结束的会话");
      who = sourceWho(name);
    } else {
      who = externalQuoteWho(shared.ext.find((row) => row.id === cur) || { id: cur });
    }
    gotoCollie();
    (0, shared.setReply)({ who, text });
  }

  document.addEventListener("click", async (ev) => {
    const button = ev.target.closest("[data-x-copy-quote]");
    if (!button) return;
    ev.preventDefault();
    const thread = button.closest("#x-thread");
    const index = Number(button.dataset.xCopyQuote);
    const msg = Number.isInteger(index) && thread?._renderedMsgs?.[index];
    const item = currentExtItem();
    if (!msg || !String(msg.text || "").trim()) {
      (0, shared.toast)(tx("dev.copyFail", null, "复制失败"), "attn");
      return;
    }
    button.disabled = true;
    let ok = false;
    try { ok = await (0, shared.copyText)(quoteExternalText(item, msg)); } catch { ok = false; }
    button.disabled = false;
    if (!ok) {
      (0, shared.toast)(tx("dev.copyFail", null, "复制失败"), "attn");
      return;
    }
    markCopied(button);
    (0, shared.toast)(tx("ext.copiedQuote", null, "已复制外部会话引用"), "", {
      action: {
        label: tx("ext.quoteToCollie", null, "带入 Collie 输入框"),
        onClick: () => Promise.resolve().then(() => quoteInCollie(item, msg)),
      },
    });
  });

  const RESULT_WAIT_MS = 10000, REVEAL_MS = 1600;
  let pendingResult = null, activeReveal = null;
  const resultHash = (id) => "#/x/" + encodeURIComponent(id);

  function resultMissing(id) {
    const item = shared.ext.find((row) => row.id === id), name = externalName(item, id);
    (0, shared.toast)(tx("ext.noResult", { name }, `外部会话「${name}」没有找到结论消息`), "attn");
  }

  function clearPendingResult() {
    if (pendingResult?.timer) clearTimeout(pendingResult.timer);
    pendingResult = null;
  }

  function resultRows(el) {
    if (!Array.isArray(el?._renderedMsgs)) return [];
    return Array.from(el.querySelectorAll(":scope > .ext-msg-wrap > .msg.assistant"), (node) => {
      const index = Number(node.dataset.xMsg);
      return { node, wrap: node.closest(".ext-msg-wrap"), msg: el._renderedMsgs[index] };
    });
  }

  function activeResultRow(el, active) {
    const rows = resultRows(el);
    for (let i = rows.length - 1; i >= 0; i--) if (rows[i].msg?.text === active.text) return rows[i];
    return null;
  }

  function paintResult(row, replay) {
    row.wrap?.classList.add("acts-show");
    if (replay || !row.node.classList.contains("flash")) (0, shared.replayClass)(row.node, "flash");
  }

  function clearActiveReveal() {
    if (!activeReveal) return;
    clearTimeout(activeReveal.timer);
    const row = activeResultRow((0, shared.$)("#x-thread"), activeReveal);
    if (row) {
      row.wrap?.classList.remove("acts-show");
      row.node.classList.remove("flash");
    }
    activeReveal = null;
  }

  function showExternalResult(id) {
    const item = shared.ext.find((row) => row.id === id);
    if (!item) throw new Error(tx("ext.noResult", { name: id }, `外部会话「${id}」没有找到结论消息`));
    clearPendingResult();
    clearActiveReveal();
    const pending = { id, sourceUpdated: item.source_updated || "" };
    pending.timer = setTimeout(() => {
      if (pendingResult !== pending) return;
      pendingResult = null;
      resultMissing(id);
    }, RESULT_WAIT_MS);
    pendingResult = pending;
    if (shared.view === "ext" && shared.extCur === id) {
      revealExternalResultInThread(id, (0, shared.$)("#x-thread"));
      return;
    }
    location.hash = resultHash(id);
    (0, shared.route)();
  }

  function revealExternalResultInThread(id, el) {
    if (shared.view !== "ext" || shared.extCur !== id) return false;
    if (!pendingResult) {
      if (!activeReveal || activeReveal.id !== id) return false;
      const row = activeResultRow(el, activeReveal);
      if (row) paintResult(row, false);
      return !!row;
    }
    if (pendingResult.id !== id || !Array.isArray(el?._renderedMsgs)) return false;
    const wanted = Date.parse(pendingResult.sourceUpdated || "");
    const actual = Date.parse(el._sourceUpdated || "");
    const sourceReady = !pendingResult.sourceUpdated || Number.isFinite(wanted) && Number.isFinite(actual) && actual >= wanted;
    if (!sourceReady) return false;
    const target = resultRows(el).at(-1);
    if (!target) {
      clearPendingResult();
      resultMissing(id);
      return true;
    }
    if (!target.msg || !(target.msg.turn_ms || target.msg.turn_done)) return false;
    clearPendingResult();
    activeReveal = { id, text: target.msg.text, timer: setTimeout(clearActiveReveal, REVEAL_MS) };
    el._restore = null;
    paintResult(target, true);
    target.node.scrollIntoView({
      behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth",
      block: "center",
    });
    return true;
  }

  window.addEventListener("hashchange", () => {
    if (pendingResult && location.hash !== resultHash(pendingResult.id)) clearPendingResult();
    if (activeReveal && location.hash !== resultHash(activeReveal.id)) clearActiveReveal();
  });
});
