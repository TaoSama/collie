// GitHub issues, PRs and releases use the same row actions as inbox conversations.
(() => {
  function bind(root, { data, api, ask, toast, busy, redraw, refresh }) {
    const { svg: ico } = collieIcons;
    const pending = new Set();
    const asConv = (it, login) => ({
      ...it, login, unread: it.unread && !it.done_at ? 1 : 0, last_at: JSON.stringify([login, it.version, it.read_generation]),
    });
    const conversations = () => ({
      convs: (data().items || []).map((it) => asConv(it, data().login)),
    });
    const canSync = (item) => data().readBack && item.can_read_back;
    async function save(items, login) {
      const result = await api("/api/inbox/channel/github/read", {
        body: { login, items: items.map(({ id, version, read_generation }) => ({ id, version, read_generation })) }, hub: false,
      });
      const stale = new Set(result.stale);
      try { await refresh(login, items.filter((it) => !stale.has(it.id))); }
      catch (err) { console.debug("GitHub inbox refresh:", err.message); }
      return result;
    }

    const list = collieInboxList.bind(root, {
      data: conversations, draw: redraw, toast,
      row: ".gh-row:has(.inbox-unread)", rowID: (row) => row.dataset.ghItem, search: "[data-gh-search]", canPin: false,
      saveRead: (it) => save([it], it.login),
      readBackLabel: (it) => canSync(it) ? " GitHub" : "",
    });

    function visible(items) {
      const displayed = new Map(list.present(conversations()).convs.map((c) => [c.id, c.unread]));
      return items.filter((it) => displayed.get(it.id));
    }

    async function opened(it) {
      const { login, canRead } = data();
      if (!it?.unread || it.done_at || !canRead) return;
      list.cancelRead(it.id);
      const key = JSON.stringify([login, it.id, it.version, it.read_generation]);
      if (pending.has(key)) return;
      pending.add(key);
      try {
        await save([it], login);
      } catch (err) {
        console.debug("GitHub inbox read:", err.message);
      } finally {
        pending.delete(key);
      }
    }

    async function all(items, button) {
      if (!items.length) return;
      const { login } = data();
      const count = items.filter(canSync).length;
      if (count && !(await ask({
        title: `把 ${items.length} 个 GitHub 事项标为已读？`,
        text: (count === items.length ? "GitHub 里" : `其中 ${count} 个事项在 GitHub 里`) + "也会标为已读（接入里开着「同步为已读」）。",
        ok: "全部已读",
      }))) return;
      busy(button);
      try {
        const result = await save(items, login);
        toast(`${result.read} 个 GitHub 事项已读`);
      } finally {
        busy(button, false);
      }
    }

    function rowFocus() {
      const row = document.activeElement?.closest(".gh-row");
      if (!row || !root.contains(row)) return () => {};
      const { ghItem } = row.dataset;
      const action = document.activeElement.hasAttribute("data-inbox-row-act");
      const neighbor = (row.parentElement.nextElementSibling || row.parentElement.previousElementSibling)?.querySelector(".gh-row")?.dataset.ghItem;
      return () => {
        const find = (id) => root.querySelector(`[data-gh-item="${CSS.escape(id)}"]`);
        const updated = find(ghItem);
        const target = (action && updated?.querySelector("[data-inbox-row-act]")) || updated?.querySelector(".inbox-open") ||
          (neighbor && find(neighbor)?.querySelector(".inbox-open")) || root.querySelector(".inbox-chip.on");
        target?.focus({ preventScroll: true });
      };
    }

    const swipe = `<div class="inbox-swipe read" aria-hidden="true">${ico("check")}<span>标为已读</span></div>`;
    const action = `<span class="inbox-acts"><button type="button" class="row-act" data-inbox-row-act="read" aria-label="标为已读" title="标为已读">${ico("check")}</button></span>`;
    const badge = '<span class="inbox-unread" title="未读" role="img" aria-label="未读">1</span>';
    return { swipe, action, badge, visible, opened, all, rowFocus, read: (id) => list.act(id, "read"), tracking: list.tracking };
  }

  window.collieGitHubRead = { bind };
})();
