(() => {
  "use strict";
  const svg = window.collieIcons.svg;
  let markdown;
  const deliveryLink = /^#\/collie\?delivery=/;
  const chatRoute = () => /^#\/collie(?:\?entry=e\d+)?$/.test(location.hash) || deliveryLink.test(location.hash);
  function deliveryPath(hash) {
    const value = hash.slice("#/collie?delivery=".length);
    if (value.includes("&")) return "";
    let path;
    try { path = decodeURIComponent(value); } catch { return ""; }
    return path.startsWith("tasks/") && !/[\p{Cc}\\]/u.test(path) && !path.split("/").includes("..") ? path : "";
  }


  function action() {
    return '<button type="button" class="chip tp-chip" data-task-delivery aria-haspopup="dialog" aria-controls="task-delivery">查看交付</button>';
  }

  const diffEndpoint = (path) => "/api/super/task/delivery/diff?" + new URLSearchParams({ path });
  const artifactMachine = (file, machine) => file.machine ?? (file.snapshot ? "" : machine || "");

  function artifactsForHead(artifacts, head, machine) {
    if (!head || !artifacts) return artifacts;
    const origin = (file) => JSON.stringify([artifactMachine(file, machine), file.path]);
    const newest = new Map();
    artifacts.forEach((file, index) => {
      if (file.version && file.version !== head) return;
      const key = origin(file), previous = newest.get(key), older = artifacts[previous];
      const captured = Date.parse(file.captured) || 0, before = Date.parse(older?.captured) || 0;
      if (!older || !file.version || (older.version && (captured > before || (captured === before && older.old)))) {
        newest.set(key, index);
      }
    });
    return artifacts.map((file, index) => file.version
      ? { ...file, old: file.version !== head || newest.get(origin(file)) !== index } : file);
  }

  function create(panel, { api, busy, esc, openPR, openDiff, openArtifact, reopenPanel }) {
    const sheet = document.querySelector("#task-delivery");
    const close = sheet.querySelector("[data-delivery-close]");
    const contents = sheet.querySelector(".task-delivery-body");
    const app = document.querySelector("#app");
    let active = null, reading = null;
    const reader = new MutationObserver(() => {
      if (app.classList.contains("has-file")) return;
      reader.disconnect();
      const opened = reading;
      reading = null;
      if (!active || !chatRoute()) { reset(); return; }
      sheet.showModal();
      opened?.focus({ preventScroll: true });
    });
    const endpoint = (path) => "/api/super/task/delivery?" + new URLSearchParams({ path });

    function draw(result) {
      active.result = result;
      active.version = result?.version ?? 0;
      const glyph = (name = "git-pull-request", off = false) => {
        const icon = svg(name);
        return `<span class="task-delivery-glyph">${off ? icon.replace("</svg>",
          '<path class="task-delivery-slash-bg" d="m3 3 18 18"/><path d="m3 3 18 18"/></svg>') : icon}</span>`;
      };
      const bind = (off = false, unavailable = false) => {
        const label = unavailable ? "重新绑定 GitHub PR" : off ? "当前分支无 PR，点击可手动绑定" : "暂无关联 PR，点击可手动绑定";
        return `<button type="button" class="task-delivery-state" data-delivery-link aria-controls="task-delivery-link" aria-expanded="false">${glyph("git-pull-request", off)}<span>${label}</span></button>
          <form id="task-delivery-link" class="task-delivery-link" hidden>
            <input type="url" id="task-delivery-url" aria-label="GitHub PR 链接" placeholder="PR 链接" value="${esc(result?.candidate || "")}" required>
            <button class="btn small" type="submit">绑定</button>
            <p class="form-error" role="alert" hidden></p>
          </form>`;
      };
      if (!result) {
        contents.innerHTML = '<p class="task-delivery-state muted" role="status">正在读取交付…</p>';
        return;
      }
      if (result.status === "error") {
        contents.innerHTML = '<p class="task-delivery-state" role="alert">无法读取交付，请重试。</p><button type="button" class="btn small" data-delivery-retry>重试</button>';
        return;
      }
      const { pr, branch, change, artifacts = [] } = result;
      let summary = "";
      if (pr) {
        const title = pr.title || "GitHub PR";
        // Keep the last title word and the PR number together on a wrap.
        const split = title.lastIndexOf(" ") + 1;
        const tail = split || title.length - Array.from(title).at(-1).length;
        summary = `<button type="button" class="task-delivery-row" data-delivery-pr>
          ${glyph()}<span><strong>${esc(title.slice(0, tail))}</strong><span class="task-delivery-pr-tail"><strong>${esc(title.slice(tail))}</strong>&nbsp;<small>·&nbsp;${esc(pr.repository)}&nbsp;#${pr.number}</small></span></span>
          ${svg("chevron-right")}</button>${pr.status === "unavailable" ? bind(false, true) : ""}`;
      } else {
        summary = branch ? `<div class="task-delivery-branch">
          ${glyph("git-branch")}<div><div class="task-delivery-branch-head"><strong>${esc(branch.name)}</strong>
          <small class="task-delivery-branch-status">${branch.merged ? `已合入 ${esc(branch.merged)}` : "已推送"}</small></div>
          <div class="task-delivery-commit"><code title="${esc(branch.sha)}">${esc(branch.sha.slice(0, 7))}</code><span>${esc(branch.title)}</span></div></div>
        </div>` : "";
        summary += bind(result.status === "none");
      }
      const kinds = {
        html: ["交互稿", "presentation"], image: ["图片", "smartphone"],
        document: ["文档", "file-text"], file: ["文件", "file"], change: ["改动", "file-text"],
        report: ["验收报告", "list-checks"], screenshot: ["截图", "smartphone"],
      };
      function row(file, attr) {
        const [kind, icon] = kinds[file.kind] || kinds.file;
        const name = file.version ? file.name.replace(/\.[^.]+$/, "") : file.name;
        const version = file.version ? `<code title="${esc(file.version)}">${esc(file.version.slice(0, 7))}</code>` : "";
        return `<li><button type="button" class="task-delivery-row task-delivery-artifact" ${attr} title="${esc(file.path || file.name)}">
          ${glyph(icon)}<span><small>${kind}</small><span class="task-delivery-artifact-title"><strong>${esc(name)}</strong>
          ${version}${file.old ? '<span class="task-delivery-old">旧</span>' : ""}</span></span>${svg("chevron-right")}
        </button></li>`;
      }
      const current = [], evidence = [], previous = [];
      artifacts.forEach((file, index) => {
        const group = file.old ? previous : file.version ? evidence : current;
        group.unshift(row(file, `data-delivery-file="${index}"`));
      });
      if (change) current.unshift(row({ kind: "change", name: change.title || "代码改动" }, "data-delivery-diff"));
      const rows = [...current, ...evidence].join("");
      const old = previous.length ? `<details class="task-delivery-history"><summary>旧版证据 <span class="muted">${previous.length} 项</span></summary>
        <ul>${previous.join("")}</ul></details>` : "";
      contents.innerHTML = summary + (rows || old ? `<section class="task-delivery-artifacts" aria-labelledby="task-delivery-files">
        <h4 id="task-delivery-files">最新成果</h4>${rows ? `<ul>${rows}</ul>` : ""}
        ${old}
      </section>` : '<p class="task-delivery-artifacts task-delivery-empty">本轮暂无可打开的成果</p>');
    }

    async function open(path, title, panelState, onClose) {
      active?.abort.abort();
      const entry = { path, title, panelState, onClose, abort: new AbortController() };
      active = entry;
      sheet.querySelector(".sheet-note").textContent = title;
      draw();
      if (!sheet.open) sheet.showModal();
      try {
        const result = await api(endpoint(path), { hub: false, signal: entry.abort.signal });
        if (active === entry && sheet.open) draw(result);
      } catch (err) {
        if (active !== entry || !sheet.open) return;
        if (onClose && !panelState) {
          reset();
          onClose(err);
        } else draw({ status: "error" });
      }
    }

    function reset() {
      reader.disconnect();
      reading = null;
      active?.abort.abort();
      active = null;
      if (sheet.open) sheet.close();
    }

    close.addEventListener("click", () => sheet.close());
    if (!("closedBy" in sheet)) {
      const onBackdrop = (e) => {
        if (e.target !== sheet) return false;
        const { left, right, top, bottom } = sheet.getBoundingClientRect();
        return e.clientX < left || e.clientX > right || e.clientY < top || e.clientY > bottom;
      };
      let pressedBackdrop = false;
      sheet.addEventListener("pointerdown", (e) => { pressedBackdrop = e.button === 0 && onBackdrop(e); });
      sheet.addEventListener("click", (e) => {
        if (pressedBackdrop && onBackdrop(e)) sheet.close();
        pressedBackdrop = false;
      });
    }
    sheet.addEventListener("keydown", (e) => { if (e.key === "Escape") e.stopPropagation(); });
    sheet.addEventListener("close", () => {
      if (!active || reading || sheet.open) return;
      const { path, panelState, onClose } = active;
      reset();
      if (!chatRoute()) return;
      if (panel.hidden) reopenPanel(panelState);
      panel.querySelector(`[data-task="${CSS.escape(path)}"] [data-task-delivery]`)?.focus({ preventScroll: true });
      onClose?.();
    });

    contents.addEventListener("click", (e) => {
      if (active && e.target.closest("[data-delivery-retry]")) {
        const { path, title, panelState, onClose } = active;
        return open(path, title, panelState, onClose);
      }
      const link = e.target.closest("[data-delivery-link]");
      if (link) {
        const form = contents.querySelector("form");
        form.hidden = !form.hidden;
        link.setAttribute("aria-expanded", String(!form.hidden));
        if (!form.hidden) form.querySelector("input").focus();
      }
      if (!active?.result) return;
      const { pr, change, artifacts = [], machine } = active.result;
      const prRow = e.target.closest("[data-delivery-pr]");
      const fileRow = e.target.closest("[data-delivery-file]");
      const diffRow = e.target.closest("[data-delivery-diff]");
      const file = artifacts[fileRow?.dataset.deliveryFile];
      if (!(prRow && pr) && !(diffRow && change) && !file) return;
      reading = prRow || diffRow || fileRow;
      sheet.close();
      reader.observe(app, { attributes: true, attributeFilter: ["class"] });
      if (prRow) openPR(active.path, pr);
      else if (diffRow) openDiff(active.path, change);
      else openArtifact(file.snapshot || file.path, artifactMachine(file, machine));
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
        const head = result.pr?.head;
        const artifacts = artifactsForHead(entry.result?.artifacts, head, entry.result?.machine);
        draw({ ...result, artifacts, machine: entry.result?.machine, change: entry.result?.change });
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

  window.collieTaskDelivery = { action, create, deliveryLink, deliveryPath, diffEndpoint, prHTML };
})();
