collieApp.register(function* (shared) {
  "use strict";
  yield { get taskDock() { return taskDock; } };

  const DEFAULT_WIDTH = 314, MIN_WIDTH = 280, MAX_WIDTH = 480, TWO_COLUMNS = 400;
  const INSET = 12, MIN_CHAT = 560, KEY_STEP = 16, WIDTH_KEY = "taskDockWidth";
  const { $, ico, store, narrow, narrowMQ } = shared;
  const app = $("#app"), view = $("#v-collie"), chat = $("#v-collie > .chatbg");
  const panel = $("#task-panel"), opener = $("#task-btn");
  const handle = $("#task-dock-handle"), restore = $("#task-dock-restore");
  const savedWidth = store.get(WIDTH_KEY, DEFAULT_WIDTH);
  let preferredWidth = Number.isInteger(savedWidth) && savedWidth >= MIN_WIDTH && savedWidth <= MAX_WIDTH ? savedWidth : DEFAULT_WIDTH;
  let pinned = false, collapsed = false, drag = null;
  let available = 0, width = DEFAULT_WIDTH;
  const pinHintHTML = '<p class="tp-pin-hint" id="tp-pin-hint" role="status" hidden></p>';
  restore.innerHTML = ico("pin") + "任务";

  function controlsHTML() {
    return `<div class="tp-controls">
      <button type="button" class="btn small tp-pin" data-task-control="pin">${ico("pin")}<span>钉住</span></button>
      <button type="button" class="icon-btn tp-collapse" data-task-control="collapse" aria-label="收起到右侧" title="收起到右侧"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12h14"/></svg></button>
      <button type="button" class="icon-btn" data-task-control="close" aria-label="关闭任务" title="关闭任务">${ico("x")}</button>
    </div>`;
  }

  function syncControls() {
    const button = $("[data-task-control=pin]", panel);
    if (!button) return;
    const canPin = available >= DEFAULT_WIDTH;
    const hint = $("#tp-pin-hint", panel);
    const narrowHint = app.classList.contains("sidebar-collapsed")
      ? "窗口较窄，拉宽窗口后可钉住" : "窗口较窄，收起左侧列表或拉宽窗口后可钉住";
    button.setAttribute("aria-pressed", String(pinned));
    button.setAttribute("aria-disabled", String(!pinned && !canPin));
    button.title = pinned ? "取消钉住" : canPin ? "将任务钉到聊天右侧" : narrowHint;
    const label = $("span", button), pinLabel = pinned ? "取消钉住" : "钉住";
    if (label.textContent !== pinLabel) label.textContent = pinLabel;
    if (hint.textContent !== narrowHint + "。") hint.textContent = narrowHint + "。";
    if (pinned || canPin || narrow()) {
      hint.hidden = true;
      button.removeAttribute("aria-describedby");
    }
  }

  function updateLayout() {
    const open = !panel.hidden;
    const frame = view.getBoundingClientRect();
    available = narrow() ? 0 : Math.min(MAX_WIDTH, Math.floor(frame.width) - MIN_CHAT - INSET * 2);
    if (!open || available < MIN_WIDTH) {
      pinned = false;
      collapsed = false;
    }
    if (!pinned && drag && handle.hasPointerCapture(drag.id)) handle.releasePointerCapture(drag.id);
    width = Math.min(preferredWidth, Math.max(MIN_WIDTH, available));
    if (pinned) {
      const top = chat.getBoundingClientRect().top + INSET;
      view.style.setProperty("--task-dock-top", top + "px");
      view.style.setProperty("--task-dock-right", (innerWidth - frame.right + INSET) + "px");
      view.style.setProperty("--task-dock-height", Math.max(0, frame.bottom - top - INSET) + "px");
      view.style.setProperty("--task-dock-width", width + "px");
      view.style.setProperty("--task-dock-reserve", (width + INSET * 2) + "px");
      handle.setAttribute("aria-valuemax", available);
      handle.setAttribute("aria-valuenow", width);
      handle.setAttribute("aria-valuetext", width + " 像素");
    }
    view.toggleAttribute("data-task-docked", pinned && !collapsed);
    panel.toggleAttribute("data-pinned", pinned);
    panel.toggleAttribute("data-two-columns", pinned && width >= TWO_COLUMNS);
    panel.setAttribute("role", pinned ? "complementary" : "dialog");
    panel.inert = collapsed;
    handle.hidden = restore.hidden = !pinned;
    for (const el of [panel, handle, restore]) el.toggleAttribute("data-collapsed", collapsed);
    handle.inert = collapsed;
    restore.inert = !collapsed;
    opener.setAttribute("aria-expanded", String(open && !collapsed));
    opener.classList.toggle("on", open && !collapsed);
    syncControls();
  }

  function syncPanel(snapshot) {
    if (snapshot?.pinned && !panel.hidden) pinned = true;
    collapsed = false;
    updateLayout();
  }

  function close() {
    // Hide the panel through the normal dismissal path before clearing its dock layout.
    shared.dismissTaskPanel();
    opener.focus({ preventScroll: true });
  }

  function focusPinned() {
    collapsed = false;
    updateLayout();
    $("[data-task-control=pin]", panel)?.focus({ preventScroll: true });
  }

  function activate(control) {
    switch (control) {
      case "pin":
        if (pinned) { close(); return; }
        if (available < DEFAULT_WIDTH) {
          const hint = $("#tp-pin-hint", panel);
          hint.hidden = false;
          $("[data-task-control=pin]", panel).setAttribute("aria-describedby", hint.id);
          return;
        }
        pinned = true;
        updateLayout();
        return;
      case "collapse":
        collapsed = true;
        updateLayout();
        restore.focus({ preventScroll: true });
        return;
      case "close":
        close();
    }
  }

  function resize(next, limit = available) {
    preferredWidth = Math.max(MIN_WIDTH, Math.min(next, limit));
    updateLayout();
    if (!drag) store.set(WIDTH_KEY, preferredWidth);
  }

  handle.addEventListener("pointerdown", (event) => {
    if (event.button !== 0 || drag) return;
    drag = { id: event.pointerId, x: event.clientX, width, preferredWidth };
    handle.setPointerCapture(event.pointerId);
    document.body.setAttribute("data-task-resizing", "");
  });
  handle.addEventListener("pointermove", (event) => {
    if (drag?.id !== event.pointerId) return;
    const delta = drag.x - event.clientX;
    if (delta) resize(Math.round(drag.width + delta));
    else resize(drag.preferredWidth, MAX_WIDTH);
  });
  handle.addEventListener("lostpointercapture", () => {
    if (!drag) return;
    if (preferredWidth !== drag.preferredWidth) store.set(WIDTH_KEY, preferredWidth);
    drag = null;
    document.body.removeAttribute("data-task-resizing");
  });
  handle.addEventListener("dblclick", () => resize(DEFAULT_WIDTH, MAX_WIDTH));
  handle.addEventListener("keydown", (event) => {
    const next = { ArrowLeft: width + KEY_STEP, ArrowRight: width - KEY_STEP, Home: MIN_WIDTH, End: available, Enter: DEFAULT_WIDTH }[event.key];
    if (!Number.isInteger(next)) return;
    event.preventDefault();
    resize(next, event.key === "Enter" ? MAX_WIDTH : available);
  });
  restore.addEventListener("click", focusPinned);

  const observer = new ResizeObserver(() => { if (!panel.hidden) updateLayout(); });
  for (const el of [view, $(".d-head", view), $(".crew-strip", view), $("#super-search")]) observer.observe(el);
  narrowMQ.addEventListener("change", () => { if (!panel.hidden) updateLayout(); });

  const taskDock = { get pinned() { return pinned; }, controlsHTML, pinHintHTML, syncControls, syncPanel, focusPinned, activate };
});
