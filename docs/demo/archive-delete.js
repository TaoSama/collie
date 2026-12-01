// The archive controls use the app's confirmation dialog for all three states.
window.collieArchiveDelete = ({ api, ask, busy, esc, machineName, kindLabels, deleted, remaining, focus }) => {
  const dialog = document.querySelector("#ask");
  const details = dialog.querySelector("#archive-delete-details");
  const announcement = dialog.querySelector("#archive-delete-status");
  const title = dialog.querySelector("#ask-title");
  const confirm = dialog.querySelector("#ask-ok");
  const cancel = dialog.querySelector("[data-ask-cancel]");
  const confirmForm = dialog.querySelector("#ask-form");
  const machine = (row) => row.label || machineName(row.machine);
  const engine = (row) => kindLabels[row.kind] || row.kind;
  const size = (bytes) => bytes >= 1e9 ? `${(bytes / 1e9).toFixed(1)} GB`
    : bytes >= 1e6 ? `${(bytes / 1e6).toFixed(1)} MB`
    : bytes >= 1e3 ? `${(bytes / 1e3).toFixed(1)} KB` : `${bytes} B`;
  let active = false, running = false;

  confirmForm.addEventListener("submit", (event) => { if (running) event.preventDefault(); });
  dialog.addEventListener("cancel", (event) => { if (running) event.preventDefault(); });
  dialog.addEventListener("click", (event) => {
    if (running && event.target === dialog) event.stopImmediatePropagation();
  }, true);

  function show(html) {
    dialog.classList.add("archive-delete");
    details.innerHTML = html;
    details.hidden = false;
  }

  function clear() {
    details.hidden = true;
    details.replaceChildren();
    announcement.textContent = "";
    dialog.classList.remove("archive-delete");
    cancel.hidden = false;
    confirm.disabled = false;
    busy(confirm, false);
  }

  function groups(rows) {
    const byMachine = new Map();
    for (const row of rows) {
      if (!byMachine.has(row.machine)) byMachine.set(row.machine, []);
      byMachine.get(row.machine).push(row);
    }
    return [...byMachine.values()];
  }

  function space(rows, bulk) {
    const known = rows.filter((row) => Number.isFinite(row.bytes));
    if (!known.length) return bulk ? "预计释放空间未知" : "磁盘占用未知";
    const total = size(known.reduce((sum, row) => sum + row.bytes, 0));
    const estimate = bulk ? `预计最多释放 ${total}` : `磁盘占用约 ${total}`;
    const unknown = rows.length - known.length;
    return unknown ? `${estimate}，另有 ${unknown} 条占用未知` : estimate;
  }

  const summary = (left, right) => `<div class="delete-summary"><span>${left}</span><span>${right}</span></div>`;
  const deviceList = (devices, render) =>
    `<dl class="delete-devices">${devices.map((rows) => `<div>${render(rows)}</div>`).join("")}</dl>`;

  function scope(rows, devices, row) {
    const bulk = !row;
    return `
      ${bulk ? '<p class="delete-sub">范围包含所有电脑、所有引擎的已归档会话。</p>' : `<p class="delete-name">${esc(row.name || rows[0].title || rows[0].id)}</p>`}
      ${summary(`${rows.length} 条会话`, space(rows, bulk))}
      ${deviceList(devices, (items) => {
        const offline = items.every((item) => item.status === "offline");
        const engines = [...new Set(items.map(engine))].join("、");
        return `<dt>${esc(machine(items[0]))}${offline ? ' <span class="delete-attn">离线</span>' : ""}</dt><dd>${esc(engines)} · ${items.length} 条</dd>`;
      })}
      ${rows.some((item) => item.status === "offline") ? '<p class="delete-sub">离线电脑上的会话将保留，可在电脑上线后重试。</p>' : ""}
      <p class="delete-warning">会话记录将从${bulk ? "各自" : "这台"}电脑的磁盘永久删除，无法恢复。</p>`;
  }

  function progress(rows, devices, outcomes, successes) {
    const counts = [`已处理 ${outcomes.size} / ${rows.length} 条`, `已删除 ${successes.length} 条`];
    announcement.textContent = counts.join("，");
    show(`
      ${summary(...counts)}
      <progress aria-label="删除进度" max="${rows.length}" value="${outcomes.size}"></progress>
      ${deviceList(devices, (items) => {
        const handled = items.filter((item) => outcomes.has(item.id));
        const failed = handled.filter((item) => outcomes.get(item.id).status !== "deleted").length;
        const status = handled.length ? `${handled.length} / ${items.length} 条已处理${failed ? ` · ${failed} 条未删除` : ""}` : "等待处理";
        return `<dt>${esc(machine(items[0]))}</dt><dd>${status}</dd>`;
      })}`);
  }

  function failureReason(item, outcome) {
    if (!outcome) return ["结果待核实", "刷新「已归档」查看当前状态。"];
    if (outcome.status === "offline") return ["电脑离线", "电脑上线后，再从「已归档」重试。"];
    if (outcome.status === "occupied") {
      if (item.kind === "agy") return ["会话被占用", "退出这台电脑上的 Antigravity 和 CLI 后重试。"];
      const name = item.kind === "codex" ? "的 Codex" : "的";
      return ["会话被占用", `关闭占用该会话${name}窗口或进程后重试。`];
    }
    return ["删除失败", outcome.message || "请稍后重试。"];
  }

  function result(rows, outcomes, successes) {
    const failed = rows.filter((item) => outcomes.get(item.id)?.status !== "deleted");
    const unknown = failed.filter((item) => !outcomes.has(item.id)).length;
    const measured = successes.filter((item) => Number.isFinite(item.bytes));
    const total = size(measured.reduce((sum, item) => sum + item.bytes, 0));
    const freed = measured.length === successes.length ? `释放约 ${total}`
      : measured.length ? `已知释放约 ${total}` : "释放空间未知";
    const released = measured.length === successes.length ? "已" + freed : freed;
    title.textContent = unknown ? "删除结果待核实" : failed.length
      ? successes.length ? "部分归档未能删除" : "归档未能删除"
      : "归档已删除";
    const failures = failed.length - unknown;
    const notDeleted = [failures ? `未删除 ${failures} 条` : "", unknown ? `待核实 ${unknown} 条` : ""].filter(Boolean).join(" · ");
    show(`
      ${summary(`已删除 ${successes.length} 条`, failed.length ? notDeleted : freed)}
      ${failed.length ? `<p class="delete-sub">${successes.length ? `${released}。 ` : ""}${unknown ? "请刷新归档列表核实结果。" : "未删除的会话仍在「已归档」。"}</p>
        <ul class="delete-errors">${failed.map((item) => {
          const [reason, remedy] = failureReason(item, outcomes.get(item.id));
          return `<li><strong>${esc(item.title || item.id)}</strong>
            <div class="delete-meta">${esc(machine(item))} · ${esc(engine(item))} · <span class="delete-attn">${reason}</span></div>
            <p>${esc(remedy)}</p></li>`;
        }).join("")}</ul>` : '<p class="delete-sub">会话已从所在电脑的磁盘删除。</p>'}`);
    announcement.textContent = title.textContent;
    return failed.length > 0;
  }

  async function remove(rows, devices, token) {
    const outcomes = new Map();
    const successes = [];
    let rejection;
    running = true;
    progress(rows, devices, outcomes, successes);
    const dismiss = ask({ title: "正在删除归档", ok: "删除中…" });
    cancel.hidden = true;
    confirm.disabled = true;
    busy(confirm);
    title.tabIndex = -1;
    title.focus();

    try {
      await api("/api/session-lifecycle/delete", { hub: false, body: { token }, progress: (outcome) => {
        outcomes.set(outcome.id, outcome);
        if (outcome.status === "deleted") {
          successes.push(outcome);
          deleted(outcome);
        }
        progress(rows, devices, outcomes, successes);
      }, incomplete: "删除进度连接已中断" });
    } catch (err) {
      if (err.status === 401) {
        dialog.close("");
        await dismiss;
        throw err;
      }
      if (!outcomes.size && err.status >= 400 && err.status < 500) {
        rejection = err.message || "请稍后重试。";
      } else {
        // A lost response can follow a completed deletion. Only acknowledge streamed successes.
        console.warn("读取归档删除结果", err);
      }
    }
    running = false;
    let hasFailures = false;
    if (rejection) {
      title.textContent = "未开始删除归档";
      announcement.textContent = `${title.textContent}。${rejection}`;
      show(`<p class="delete-sub">${esc(rejection)}</p>`);
    } else {
      hasFailures = result(rows, outcomes, successes);
    }
    busy(confirm, false, hasFailures ? "查看剩余归档" : "完成");
    confirm.disabled = false;
    confirm.focus();
    return (await dismiss) && hasFailures;
  }

  async function plan(row, trigger) {
    const query = row ? "?id=" + encodeURIComponent(row.lifecycle.id) : "";
    const label = trigger?.textContent;
    if (trigger) {
      trigger.disabled = true;
      busy(trigger, true, "正在读取…");
    }
    try {
      return await api("/api/session-lifecycle/deletion-plan" + query, { hub: false });
    } finally {
      if (trigger) {
        trigger.disabled = false;
        busy(trigger, false, label);
      }
    }
  }

  return async (row, trigger) => {
    if (active) return;
    active = true;
    try {
      const { token, sessions: rows } = await plan(row, trigger);
      if (!rows.length) return;
      const devices = groups(rows);
      show(scope(rows, devices, row));
      const accepted = ask({ title: row ? "删除归档会话？" : "删除全部归档？", ok: row ? "永久删除" : "确认删除", warn: true });
      cancel.focus();
      if (await accepted) {
        const showRemaining = await remove(rows, devices, token);
        clear();
        if (showRemaining) await remaining();
        focus(null);
      } else if (trigger?.isConnected) trigger.focus();
      else focus(row);
    } catch (err) {
      if (err.status !== 401) throw err;
    } finally {
      running = active = false;
      clear();
    }
  };
};
