// Manual topic close (手动完结话题): the controller behind the pure markup in
// topics.js. Closing commits immediately and offers a five-second undo that is
// a real persisted rollback; reopening drops only the marker and lets the
// ordinary derived state take over.
collieApp.register(function* (shared) {
  "use strict";
  const tx = (key, fallback, vars) => {
    const out = globalThis.CollieI18n?.t?.(key, vars);
    if (out != null && out !== key) return out;
    return vars ? String(fallback).replace(/\{(\w+)\}/g, (_, k) => (vars[k] ?? "")) : fallback;
  };
  const icon = (name) => window.collieIcons.svg(name);
  const UNDO_MS = 5000;

  const topicOf = (name) => (shared.topicByName ? shared.topicByName(name) : null);

  function blockerReason(t) {
    if (!t) return "";
    if (t.state === "pending" || (Array.isArray(t.pendingIds) && t.pendingIds.length > 0)) {
      return tx("topic.closeBlockerPending", "该话题还有待拍板事项，完结后会一并收起；话题内任务和定时提醒照常运行，有新进展时会自动重新打开。");
    }
    if (t.hasBusyWorker || t.busy_since) {
      return tx("topic.closeBlockerWorker", "该话题有正在运行的任务，完结不会停止它；话题会移入已完成，任务有新进展时自动重新打开。");
    }
    return "";
  }

  function post(path, name) {
    return shared.api(path, { method: "POST", body: { name } });
  }

  async function requestClose(name) {
    if (!name) return;
    const reason = blockerReason(topicOf(name));
    if (reason) {
      const ok = await shared.ask({
        title: tx("topic.closeBlockerTitle", "标记「{name}」为已完成？", { name }),
        text: reason,
        ok: tx("topic.markDone", "标记已完成"),
      });
      if (!ok) return;
    }
    try {
      await post("/api/super/topic/close", name);
      shared.toast(tx("topic.closeToast", "已将「{name}」标记为已完成", { name }), "", {
        ms: UNDO_MS,
        action: { label: tx("topic.undo", "撤销"), onClick: () => post("/api/super/topic/undo-close", name) },
      });
    } catch (err) {
      shared.toast(err.message || String(err), "attn");
    }
  }

  async function requestReopen(name) {
    if (!name) return;
    try {
      await post("/api/super/topic/reopen", name);
      shared.toast(tx("topic.reopenToast", "已重新打开「{name}」", { name }), "", {
        ms: UNDO_MS,
        action: { label: tx("topic.undo", "撤销"), onClick: () => post("/api/super/topic/close", name) },
      });
    } catch (err) {
      shared.toast(err.message || String(err), "attn");
    }
  }

  document.addEventListener("click", (ev) => {
    const closeBtn = ev.target.closest?.("[data-pt-close]");
    if (closeBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      requestClose(closeBtn.dataset.ptClose);
      return;
    }
    const reopenBtn = ev.target.closest?.("[data-pt-reopen]");
    if (reopenBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      requestReopen(reopenBtn.dataset.ptReopen);
    }
  });

  // ───────── topic reader header action
  const readerPane = document.querySelector("#run-view");
  // Hold the observer for the module's lifetime: an unreferenced observer can
  // be garbage-collected and then never fires when the reader opens.
  let readerObserver = null;
  function syncReaderAction() {
    if (!readerPane || readerPane.hidden) return;
    // topicReaderName is a live getter (a string), not a method.
    const name = shared.topicReaderName || "";
    const actions = readerPane.querySelector(".fv-actions");
    if (!actions) return;
    const existing = actions.querySelector(".pt-topic-state");
    if (!name) {
      existing?.remove();
      return;
    }
    const t = topicOf(name);
    const done = !!t && t.state === "done";
    const attr = done ? "data-pt-reopen" : "data-pt-close";
    if (existing && existing.dataset[done ? "ptReopen" : "ptClose"] === name) return;
    existing?.remove();
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = `btn small${done ? " ghost" : ""} pt-topic-state`;
    btn.setAttribute(attr, name);
    btn.setAttribute("aria-label", done
      ? tx("topic.reopenAria", "重新打开 {name}", { name })
      : tx("topic.markDoneAria", "标记已完成 {name}", { name }));
    btn.innerHTML = `<span class="ico" aria-hidden="true">${icon(done ? "undo-2" : "circle-check")}</span><span>${done ? tx("topic.reopen", "重新打开") : tx("topic.markDone", "标记已完成")}</span>`;
    actions.prepend(btn);
  }
  if (readerPane && typeof MutationObserver === "function") {
    readerObserver = new MutationObserver(syncReaderAction);
    readerObserver.observe(readerPane, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["hidden"],
    });
  }
});
