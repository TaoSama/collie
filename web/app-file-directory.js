collieApp.register(function* (shared) {
  "use strict";
  yield {
    get openFileDirectory() { return openFileDirectory; },
    get renderDirectoryPath() { return renderDirectoryPath; },
    get clearDirectoryView() { return clearDirectoryView; },
    get directoryHistoryIndex() { return directoryHistoryIndex; },
    get saveDirectoryView() { return saveDirectoryView; },
  };

  const directoryBody = (0, shared.$)("#fv-body"), pathBar = (0, shared.$)("#fv-path");
  const ancestors = (0, shared.$)("#fv-ancestors"), directoryTitle = (0, shared.$)("#fv-name");
  const views = new Map();
  let active, request;
  const icons = {
    directory: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/>',
    file: '<path d="M13 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V10Z"/><path d="M13 3v7h7M8 15h8M8 18h5"/>',
    next: '<path d="m9 6 6 6-6 6"/>',
    offline: '<path d="m3 3 18 18M2 8a16 16 0 0 1 3-2m4-2a16 16 0 0 1 13 4M5 12a11 11 0 0 1 4-2m5 0a11 11 0 0 1 5 2M8 16a6 6 0 0 1 8 0m-4 4h.01"/>',
  };
  const svg = (name) => '<svg viewBox="0 0 24 24" aria-hidden="true">' + icons[name] + '</svg>';
  const statuses = {
    missing: ["找不到这个文件夹"],
    denied: ["没有权限打开这个文件夹", "请确认 Collie 在这台电脑上有读取权限。"],
    offline: ["这台电脑现在不在线", "电脑上线后可以重试。"],
    unsupported: ["文件夹所在的 Collie 版本暂不支持目录预览"],
    limit: ["这个文件夹里的项目太多，请打开更具体的路径"],
    unreadable: ["打不开这个文件夹"],
    broken: ["链接目标不可用"],
    empty: ["这个文件夹是空的"],
    loading: ["读取中…"],
  };
  function element(tag, className, text) {
    const node = document.createElement(tag);
    node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }
  function button(text, className, click) {
    const node = element("button", className, text);
    node.type = "button";
    node.addEventListener("click", click);
    return node;
  }
  const stripSlash = (path) => path.replace(/\/+$/, "") || "/";
  const join = (path, name) => (path === "/" ? "" : path) + "/" + name;
  const nameOf = (path) => path.split("/").at(-1) || "/";
  const parentOf = (path) => path.slice(0, path.lastIndexOf("/")) || "/";
  const contains = (parent, path) => parent === path || path.startsWith(join(parent, ""));

  function clearDirectoryView(reset = false) {
    request?.abort();
    active = null;
    ancestors.hidden = true;
    ancestors.replaceChildren();
    pathBar.classList.remove("fv-directory-path", "fv-deep-path");
    pathBar.removeAttribute("title");
    directoryBody.classList.remove("fv-directory");
    if (reset) views.clear();
  }
  function saveDirectoryView(target) {
    if (!active) return;
    active.scroll = directoryBody.scrollTop;
    if (target) active.selected = target.closest("[data-directory-item]")?.dataset.directoryItem;
  }
  function directoryHistoryIndex(path, machine, start) {
    for (let i = shared.navCur - 1; i >= start; i--) {
      const view = views.get(i);
      if (view?.location === path && view.machine === machine && shared.fileHistory.get(i) === start) return i;
    }
    return -1;
  }
  function renderDirectoryPath(path, machine, root, { directory = true, size } = {}) {
    path = stripSlash(path);
    if (!contains(root, path)) root = directory ? path : parentOf(path);
    const parts = path === root ? [] : path.slice(join(root, "").length).split("/");
    const names = [root];
    for (const part of parts) names.push(join(names.at(-1), part));

    const location = element("span", "fv-location", (0, shared.machineName)(machine));
    const crumbs = element("span", "fv-crumbs");
    const prefix = root === "/" ? "" : root.slice(0, root.lastIndexOf("/") + 1);
    if (prefix) crumbs.append(element("span", "fv-path-prefix", prefix));
    const crumb = (p, className) => {
      const name = nameOf(p);
      const link = button(name, className, () => (0, shared.openDirectoryCrumb)(p, machine));
      link.title = name;
      link.setAttribute("aria-label", "返回 " + name);
      return link;
    };
    const deep = names.length > 3;
    ancestors.hidden = true;
    ancestors.replaceChildren();
    const visible = deep ? [root, null, ...names.slice(-2)] : names;
    for (const [i, p] of visible.entries()) {
      if (i && visible[i - 1] !== "/") crumbs.append(element("span", "fv-path-divider", "/"));
      if (p === null) {
        const more = button("…", "fv-crumb fv-crumb-more", () => {
          ancestors.hidden = !ancestors.hidden;
          more.setAttribute("aria-expanded", String(!ancestors.hidden));
        });
        more.setAttribute("aria-label", "展开中间目录");
        more.setAttribute("aria-controls", ancestors.id);
        more.setAttribute("aria-expanded", "false");
        ancestors.append(...names.slice(1, -2).map((p) => crumb(p, "fv-ancestor")));
        crumbs.append(more);
      } else if (p === path) {
        const current = element("span", "fv-crumb fv-path-current", nameOf(p));
        current.title = nameOf(p);
        current.setAttribute("aria-current", "location");
        crumbs.append(current);
      } else crumbs.append(crumb(p, "fv-crumb"));
    }
    pathBar.classList.add("fv-directory-path");
    pathBar.classList.toggle("fv-deep-path", deep);
    pathBar.title = location.textContent + " · " + path;
    pathBar.replaceChildren(location, crumbs);
    if (size !== undefined) pathBar.append(element("span", "fv-path-size", "· " + (0, shared.fmtSize)(size)));
  }

  function renderStatus(code, retry) {
    const [heading, detail] = statuses[code];
    const box = element("div", "fv-directory-state");
    box.setAttribute("role", "status");
    box.innerHTML = svg(code === "offline" ? "offline" : "directory");
    box.append(element("h4", "", heading));
    if (detail) box.append(element("p", "", detail));
    if (retry) box.append(button("重试", "btn", retry));
    directoryBody.replaceChildren(box);
  }
  function loops(view, target, location = view.location) {
    return target && [...views.values()].some((ancestor) => ancestor !== view && ancestor.machine === view.machine &&
      ancestor.real === target && ancestor.location !== location && contains(ancestor.location, location));
  }
  function appendRows(list, view, items) {
    for (const item of items) {
      const path = join(view.location, item.name), directory = item.kind === "directory";
      const unavailable = item.kind === "broken" || (item.real && (item.real === view.real || loops(view, item.real)));
      const disabled = unavailable || item.kind === "special";
      const row = button("", "fv-directory-row", () => {
        row.focus({ preventScroll: true });
        (0, shared.openReaderLink)(path, view.machine, { directory });
      });
      row.dataset.directoryItem = item.name;
      row.disabled = disabled;
      const label = element("span", "fv-directory-label");
      label.innerHTML = svg(directory ? "directory" : "file");
      label.append(element("span", "", item.name));
      row.title = item.name;
      row.setAttribute("aria-label", item.name + (directory ? "，文件夹" : "，文件"));
      const size = element("span", "fv-directory-size", item.size === undefined ? "" : (0, shared.fmtSize)(item.size));
      const tail = element("span", "fv-directory-arrow");
      if (directory && !disabled) tail.innerHTML = svg("next");
      if (disabled) {
        const reason = unavailable ? "链接目标不可用" : "不支持预览";
        label.append(element("small", "fv-directory-reason", reason));
        row.setAttribute("aria-label", row.getAttribute("aria-label") + "，" + reason);
      }
      row.append(label, size, tail);
      const li = element("li", "");
      li.append(row);
      list.append(li);
    }
  }
  function renderPagination(list, view) {
    directoryBody.querySelector(".fv-directory-pagination")?.remove();
    if (!view.paged) return;
    const foot = element("div", "fv-directory-pagination");
    const label = element("span", "", "已显示" + (view.next ? " " : "全部 ") + view.items.length + " 项");
    label.setAttribute("role", "status");
    foot.append(label);
    if (view.next) {
      let expired = false;
      const more = button("加载更多", "btn", async () => {
        if (expired) { load(view); return; }
        const offset = view.items.length;
        more.disabled = true;
        label.textContent = "读取中…";
        try {
          const page = await (0, shared.fetchDirectory)(view.location, view.machine, view.next, request.signal);
          if (active !== view) return;
          view.items.push(...page.items);
          view.next = page.next;
          appendRows(list, view, page.items);
          renderPagination(list, view);
          const first = list.children[offset].querySelector("button");
          first.scrollIntoView({ block: "center" });
          const target = first.disabled ? list.children[offset] : first;
          if (first.disabled) target.tabIndex = -1;
          target.focus({ preventScroll: true });
        } catch (err) {
          if (active !== view) return;
          label.textContent = err.code === "expired" ? "目录列表已过期" : "读取失败，已保留 " + view.items.length + " 项";
          more.textContent = "重试";
          more.disabled = false;
          expired = err.code === "expired";
          more.focus();
        }
      });
      foot.append(more);
    }
    directoryBody.append(foot);
  }
  function renderList(view) {
    if (!view.items.length) {
      renderStatus("empty");
      return;
    }
    const labels = element("div", "fv-directory-columns");
    labels.setAttribute("aria-hidden", "true");
    labels.append(element("span", "", "名称"), element("span", "fv-directory-size", "大小"));
    const list = element("ul", "fv-directory-list");
    appendRows(list, view, view.items);
    directoryBody.replaceChildren(labels, list);
    renderPagination(list, view);
    const selected = view.selected && [...list.querySelectorAll("button")].find((button) => button.dataset.directoryItem === view.selected);
    (selected || directoryTitle).focus({ preventScroll: true });
    directoryBody.scrollTop = view.scroll ?? 0;
  }
  async function load(view) {
    request?.abort();
    const req = request = new AbortController();
    renderStatus("loading");
    try {
      const page = await (0, shared.fetchDirectory)(view.path, view.machine, "", req.signal);
      if (req.signal.aborted) return;
      if (loops(view, page.real, page.path)) {
        renderStatus("broken");
        return;
      }
      Object.assign(view, { location: page.path, real: page.real, items: page.items, next: page.next, paged: Boolean(page.next) });
      (0, shared.setDirectoryLocation)(page.path, view.machine, view.root);
      renderList(view);
    } catch (err) {
      if (req.signal.aborted) return;
      const code = err.code || (err.status === 503 ? "offline" : "unreadable");
      const retry = ["unsupported", "limit"].includes(code) ? null : () => load(view);
      renderStatus(code, retry);
    }
  }
  function openFileDirectory(path, machine, root, fromHistory) {
    const index = shared.navCur;
    for (const key of views.keys()) if (!shared.fileHistory.has(key)) views.delete(key);
    const saved = fromHistory && views.get(index);
    const view = active = saved || { path, machine, root, location: stripSlash(path) };
    views.set(index, view);
    request = new AbortController();
    directoryBody.classList.add("fv-directory");
    (0, shared.setDirectoryLocation)(view.location, machine, root);
    if (view.items) renderList(view);
    else {
      directoryTitle.focus({ preventScroll: true });
      load(view);
    }
  }
});
