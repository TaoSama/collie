(() => {
  "use strict";
  const svg = window.collieIcons.svg;
  let markdown;
  const chatRoute = () => /^#\/collie(?:\?entry=e\d+)?$/.test(location.hash);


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
      if (!active || !chatRoute()) { reset(); return; }
      sheet.showModal();
      contents.querySelector("[data-delivery-pr]")?.focus({ preventScroll: true });
    });
    const endpoint = (path) => "/api/super/task/delivery?" + new URLSearchParams({ path });

    function draw(result) {
      active.pr = result?.pr;
      active.version = result?.version ?? 0;
      const glyph = (off = false) => {
        const icon = svg("git-pull-request");
        return `<span class="task-delivery-glyph">${off ? icon.replace("</svg>",
          '<path class="task-delivery-slash-bg" d="m3 3 18 18"/><path d="m3 3 18 18"/></svg>') : icon}</span>`;
      };
      const bind = (off = false, unavailable = false) => {
        const label = off ? "确认没有 PR，绑定 GitHub PR" : unavailable ? "重新绑定 GitHub PR" : "绑定 GitHub PR";
        return `<button type="button" class="task-delivery-state" aria-label="${label}" data-delivery-link aria-controls="task-delivery-link" aria-expanded="false">${glyph(off)}</button>
          <form id="task-delivery-link" class="task-delivery-link" hidden>
            <input type="url" id="task-delivery-url" aria-label="GitHub PR 链接" placeholder="PR 链接" value="${esc(result?.candidate || "")}" required>
            <button class="btn small" type="submit">绑定</button>
            <p class="form-error" role="alert" hidden></p>
          </form>`;
      };
      if (active.pr) {
        const pr = active.pr;
        const title = pr.title || "GitHub PR";
        // Keep the last title word and the PR number together on a wrap.
        const split = title.lastIndexOf(" ") + 1;
        const tail = split || title.length - Array.from(title).at(-1).length;
        contents.innerHTML = `<button type="button" class="task-delivery-row" data-delivery-pr>
          ${glyph()}<span><strong>${esc(title.slice(0, tail))}</strong><span class="task-delivery-pr-tail"><strong>${esc(title.slice(tail))}</strong>&nbsp;<small>·&nbsp;${esc(pr.repository)}&nbsp;#${pr.number}</small></span></span>
          ${svg("chevron-right")}</button>${pr.status === "unavailable" ? bind(false, true) : ""}`;
      } else if (result) {
        contents.innerHTML = bind(result.status === "none");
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
      if (!chatRoute()) return;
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
        const result = await api(endpoint(entry.path), { hub: false, body: { url, version: entry.version }, signal: entry.abort.signal });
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
    const status = { open: "开放中", closed: "已关闭", merged: "已合并", draft: "草稿" }[pr.status] || "";
    markdown ||= window.collieMarkdown.createRenderer({ externalContent: true, detectCodeLang: () => null });
    const body = pr.body && markdown(pr.body.replace(/<!--[^]*?-->/g, ""))
      .replace(/<li>\[([ xX])\]\s*/g, (_, mark) => `<li class="task"><input type="checkbox" disabled${mark.trim() ? " checked" : ""}> `);
    return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><style>
      :root { color-scheme: ${dark ? "dark" : "light"}; color: CanvasText; background: Canvas; font: 14px/1.6 system-ui, sans-serif; }
      body { padding: 16px; overflow-wrap: anywhere; }
      h1 { font-size: 1.35em; line-height: 1.3; margin: 0 0 10px; }
      .status { display: inline-block; border-radius: 999px; background: color-mix(in srgb, CanvasText 9%, Canvas); padding: 2px 9px; font-size: .9em; }
      .meta { margin: 10px 0; }
      code { padding: 2px 4px; border-radius: 4px; background: color-mix(in srgb, CanvasText 7%, Canvas); }
      pre { padding: 10px; overflow: auto; background: color-mix(in srgb, CanvasText 7%, Canvas); }
      pre code { padding: 0; background: none; }
      hr { border: 0; border-top: 1px solid color-mix(in srgb, CanvasText 16%, Canvas); }
      .description > h2 { font-size: 1.12em; }
      .description .task { list-style: none; }
      table { display: block; max-width: 100%; overflow: auto; border-collapse: collapse; }
      td, th { padding: 4px 8px; border: 1px solid color-mix(in srgb, CanvasText 16%, Canvas); }
      </style></head><body><h1>${esc(pr.title || "GitHub PR")}</h1>
      ${status ? `<span class="status">${status}</span>` : ""}
      <p class="meta">分支 <code>${esc(pr.base)}</code> ← <code>${esc(pr.head_ref)}</code></p>
      <p class="meta">提交 <code>${esc(pr.head?.slice(0, 7))}</code></p>
      <p>${esc(pr.files)} 个文件 · +${esc(pr.additions)} −${esc(pr.deletions)}</p>
      ${body ? `<hr><section class="description" aria-label="说明"><h2>说明</h2>${body}</section>` : ""}</body></html>`;
  }

  window.collieTaskDelivery = { action, create, prHTML };
})();
