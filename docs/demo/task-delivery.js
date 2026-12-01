(() => {
  "use strict";
  const svg = window.collieIcons.svg;

  function action() {
    return '<button type="button" class="chip tp-chip" data-task-delivery aria-haspopup="dialog" aria-controls="task-delivery">交付</button>';
  }

  function create(panel, { api, busy, esc, openPR, reopenPanel }) {
    const sheet = document.querySelector("#task-delivery");
    const close = sheet.querySelector("[data-delivery-close]");
    const contents = sheet.querySelector(".task-delivery-body");
    const app = document.querySelector("#app");
    let active = null, reading = false;
    const reader = new MutationObserver(() => {
      if (app.classList.contains("has-file")) return;
      reader.disconnect();
      reading = false;
      if (!active || location.hash !== "#/collie") return;
      sheet.showModal();
      contents.querySelector("[data-delivery-pr]")?.focus({ preventScroll: true });
    });
    const endpoint = (path) => "/api/super/task/delivery?" + new URLSearchParams({ path });

    function draw(result) {
      active.pr = result?.pr;
      const glyph = (off = false) => `<span class="task-delivery-glyph${off ? " off" : ""}">` + svg("git-pull-request") + "</span>";
      if (active.pr) {
        const pr = active.pr;
        contents.innerHTML = `<button type="button" class="task-delivery-row" data-delivery-pr>
          ${glyph()}<span><strong>${esc(pr.title)}</strong> <small>· ${esc(pr.repository)} #${pr.number}</small></span>
          ${svg("chevron-right")}</button>`;
      } else if (result?.status === "none") {
        contents.innerHTML = `<span class="task-delivery-state" role="img" aria-label="确认没有 PR" title="确认没有 PR">${glyph(true)}</span>`;
      } else if (result) {
        contents.innerHTML = `<button type="button" class="task-delivery-state" aria-label="绑定 GitHub PR" title="未关联 PR，点此粘贴链接" data-delivery-link aria-controls="task-delivery-link" aria-expanded="false">${glyph()}</button>
          <form id="task-delivery-link" class="task-delivery-link" hidden>
            <label for="task-delivery-url">GitHub PR 链接</label>
            <input type="url" id="task-delivery-url" placeholder="https://github.com/owner/repo/pull/123" required>
            <button class="btn small" type="submit">绑定</button>
            <p class="form-error" role="alert" hidden></p>
          </form>`;
      } else {
        contents.innerHTML = '<p class="task-delivery-state muted" role="status">正在查找 PR…</p>';
      }
    }

    async function open(path, title) {
      const entry = { path, abort: new AbortController() };
      active = entry;
      sheet.querySelector(".sheet-note").textContent = title;
      draw();
      sheet.showModal();
      try {
        const result = await api(endpoint(path), { hub: false, signal: entry.abort.signal });
        if (active === entry && sheet.open) draw(result);
      } catch {
        if (active === entry && sheet.open) draw({ status: "unknown" });
      }
    }

    function reset() {
      reader.disconnect();
      reading = false;
      active?.abort.abort();
      active = null;
      if (sheet.open) sheet.close();
    }

    close.addEventListener("click", () => sheet.close());
    sheet.addEventListener("keydown", (e) => { if (e.key === "Escape") e.stopPropagation(); });
    sheet.addEventListener("close", () => {
      if (!active || reading || sheet.open) return;
      const { path } = active;
      reset();
      if (location.hash !== "#/collie") return;
      if (panel.hidden) reopenPanel();
      panel.querySelector(`[data-task="${CSS.escape(path)}"] [data-task-delivery]`)?.focus({ preventScroll: true });
    });

    contents.addEventListener("click", (e) => {
      const link = e.target.closest("[data-delivery-link]");
      if (link) {
        const form = contents.querySelector("form");
        form.hidden = !form.hidden;
        link.setAttribute("aria-expanded", String(!form.hidden));
        if (!form.hidden) form.querySelector("input").focus();
      }
      if (e.target.closest("[data-delivery-pr]") && active?.pr) {
        reading = true;
        sheet.close();
        reader.observe(app, { attributes: true, attributeFilter: ["class"] });
        openPR(active.path, active.pr);
      }
    });

    contents.addEventListener("submit", async (e) => {
      e.preventDefault();
      const form = e.target, entry = active;
      const submit = form.querySelector("button"), error = form.querySelector(".form-error");
      if (!entry || submit.disabled) return;
      error.hidden = true;
      submit.disabled = true;
      busy(submit);
      try {
        const url = form.querySelector("input").value.trim();
        const result = await api(endpoint(entry.path), { hub: false, body: { url }, signal: entry.abort.signal });
        if (active !== entry || !sheet.open) return;
        draw(result);
        contents.querySelector("[data-delivery-pr]")?.focus();
      } catch (err) {
        if (active === entry && sheet.open) {
          error.textContent = err.message;
          error.hidden = false;
        }
      } finally {
        submit.disabled = false;
        busy(submit, false);
      }
    });

    return { open, reset, endpoint };
  }

  function prHTML(pr, esc, dark) {
    const status = { open: "进行中", closed: "已关闭", merged: "已合并", draft: "草稿" }[pr.status] || "";
    const meta = [status, pr.base, pr.head?.slice(0, 7)].filter(Boolean).join(" · ");
    return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><style>
      :root { color-scheme: ${dark ? "dark" : "light"}; color: CanvasText; background: Canvas; font: 14px/1.6 system-ui, sans-serif; }
      body { padding: 16px; overflow-wrap: anywhere; }
      h1 { font-size: 1.35em; line-height: 1.3; margin: 0; }
      .description { white-space: pre-wrap; }
      </style></head><body><h1>${esc(pr.title)}</h1><p>${esc(meta)}</p>
      <p>${pr.files} 个文件 · +${pr.additions} −${pr.deletions}</p>
      ${pr.body ? `<hr><div class="description">${esc(pr.body)}</div>` : ""}</body></html>`;
  }

  window.collieTaskDelivery = { action, create, prHTML };
})();
