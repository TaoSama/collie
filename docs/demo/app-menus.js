collieApp.register(function* (shared) {
  "use strict";
  yield;

  // ───────────────────────────── menus
  function setMenu(menu, open) {
    if (menu.hidden !== open) return;
    menu.hidden = !open;
    const opener = (0, shared.$)(`[data-menu="${menu.id}"]`);
    opener?.setAttribute("aria-expanded", String(open));
    if (open) (0, shared.trackOverlay)(menu, () => setMenu(menu, true), () => setMenu(menu, false));
    else (0, shared.untrackOverlay)(menu);
  }
  document.addEventListener("click", (e) => {
    const opener = e.target.closest("[data-menu]");
    (0, shared.$$)(".menu").forEach((m) => setMenu(m, opener?.dataset.menu === m.id && m.hidden));
  });
  const footMenu = (0, shared.$)("#foot-menu");
  const footMore = (0, shared.$)("#foot-more");
  document.addEventListener("keydown", (e) => {
    if (footMenu.hidden) return;
    if (e.key === "Escape") {
      e.preventDefault();
      setMenu(footMenu, false);
      footMore.focus({ preventScroll: true });
      return;
    }
    const items = [...footMenu.querySelectorAll('[role="menuitem"]')];
    if (!items.length) return;
    const current = items.indexOf(document.activeElement);
    let next;
    if (e.key === "ArrowDown") next = (current + 1) % items.length;
    else if (e.key === "ArrowUp") next = current < 0 ? items.length - 1 : (current - 1 + items.length) % items.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = items.length - 1;
    else return;
    e.preventDefault();
    items[next].focus({ preventScroll: true });
  });
  document.addEventListener("click", (e) => {
    if (e.target.closest("#menu-hard-reload")) void (0, shared.hardReload)();
  });

  const routerPicker = (0, shared.$)("#router-picker");
  const routerPickerForm = (0, shared.$)("#router-picker-form");
  const routerPickerGo = (0, shared.$)("#router-picker-go");
  let routerPickerSubmitting = false;
  let routerPickerOpener;
  routerPicker.addEventListener("close", () => {
    if (shared.pickOpen?.closest("#router-picker")) (0, shared.closePick)();
    if (routerPickerOpener?.isConnected) routerPickerOpener.focus({ preventScroll: true });
  });

  function prepareRouterKind(select, machine) {
    const device = shared.state.machines?.find((m) => m.id === machine);
    for (const option of select.options) {
      const note = device && !(0, shared.machineUp)(device) ? (globalThis.CollieI18n?.t("menu.offline") ?? "电脑离线")
        : Array.isArray(device?.agents) && !device.agents.includes((0, shared.shortKind)(option.value)) ? (globalThis.CollieI18n?.t("menu.notInstalled") ?? "未安装") : "";
      option.disabled = !!note;
      option.dataset.sub = note;
    }
    const before = select.value;
    if (select.selectedOptions[0]?.disabled) {
      const firstAvailable = [...select.options].find((option) => !option.disabled);
      if (firstAvailable) select.value = firstAvailable.value;
    }
    (0, shared.syncPick)(select);
    return select.value !== before;
  }

  function routerPickerSelection(form) {
    const { router_kind: kind, router_machine: machine, router_alias: alias, router_model: model, router_effort: effort } = form.elements;
    return {
      kind: kind.value, machine: machine.value, alias: alias.value,
      model: alias.value || model.disabled || model.value === "__custom" ? "" : model.value,
      effort: effort.disabled ? "" : effort.value,
    };
  }

  function routerPickerSame(router, selected) {
    return router.alive && (0, shared.shortKind)(selected.kind) === (0, shared.shortKind)(router.kind)
      && selected.machine === (router.machine || "") && selected.alias === (router.alias || "")
      && selected.model === (router.launch_model || "") && selected.effort === (router.launch_effort || "");
  }

  function routerPickerLabel(router, mode, selected) {
    if (!router.alive) return mode === "recovery" ? (globalThis.CollieI18n?.t("chat.retryStart") ?? "重试启动") : (globalThis.CollieI18n?.t("menu.start") ?? "启动");
    if (mode === "recovery" && router.problem) return globalThis.CollieI18n?.t("menu.switchRetrySession") ?? "换会话重试";
    return !router.pending && mode === "switch" && routerPickerSame(router, selected) ? (globalThis.CollieI18n?.t("menu.handoverNew") ?? "交接并换新会话") : (globalThis.CollieI18n?.t("menu.handoverSwitch") ?? "交接并切换");
  }

  async function openRouterPicker(opener) {
    if (routerPicker.open || routerPickerSubmitting) return;
    const mode = opener.dataset.routerPicker;
    routerPickerOpener = mode === "switch" ? (0, shared.$)('[data-menu="collie-menu"]') : opener;
    const router = shared.sup.router || {};
    const currentMachine = router.machine || "";
    const currentKind = (0, shared.aliasKind)((0, shared.shortKind)(router.kind || "claude"));
    const title = mode === "recovery" ? (globalThis.CollieI18n?.t("chat.switchRetry") ?? "换 Agent 重试") : mode === "start" ? (globalThis.CollieI18n?.t("chat.pickAgentStart") ?? "选择 Agent 启动") : (globalThis.CollieI18n?.t("collie.menuSwitchAgent") ?? "切换 Agent");
    (0, shared.$)("#router-picker-title").textContent = title;
    const note = !router.alive ? (globalThis.CollieI18n?.t("menu.noteNotAlive") ?? "Collie 会按所选选项启动，并读取已有的记忆。")
      : mode === "recovery" && router.problem ? (globalThis.CollieI18n?.t("menu.noteRecovery") ?? "Collie 会同步已有记忆，再按所选选项开启新会话。旧对话仍可翻看。")
      : (globalThis.CollieI18n?.t("menu.noteSwitch") ?? "当前会话先写入记忆，再按所选选项开启新会话。旧对话仍可翻看。");
    (0, shared.$)("#router-picker-note").textContent = note + (router.alive && router.pending
      ? (globalThis.CollieI18n?.t("menu.notePending") ?? " 有已保存的设置尚未生效，请点「重启后生效」或选择不同的配置。") : "");
    (0, shared.$)("#router-picker-fields").innerHTML = `
      ${(0, shared.agentKindHTML)("router", currentKind, globalThis.CollieI18n?.t("menu.collieAgent") ?? "Collie 自己用的 agent")}
      ${(0, shared.modelPick)("router", router.launch_model, router.launch_effort, router.alias)}
      ${(0, shared.many)(currentMachine) ? (0, shared.routerMachineField)(currentMachine) : `<input type="hidden" name="router_machine" value="${(0, shared.esc)(currentMachine)}">`}`;
    (0, shared.$$)("#router-picker-fields select").forEach(shared.enhance);
    const kind = routerPickerForm.elements.router_kind;
    let loading = true;
    const selectionChanged = () => {
      if (!kind.isConnected) return;
      const selected = routerPickerSelection(routerPickerForm);
      routerPickerGo.textContent = routerPickerLabel(router, mode, selected);
      routerPickerGo.disabled = loading || routerPickerSubmitting || !!kind.selectedOptions[0]?.disabled
        || (router.pending && routerPickerSame(router, selected));
    };
    routerPickerForm.onchange = selectionChanged;
    selectionChanged();
    const error = (0, shared.$)("#router-picker-error");
    const showError = (message) => { error.textContent = message; error.hidden = !message; };
    showError("");
    routerPicker.showModal();
    await (0, shared.bindAgentSettings)(routerPickerForm, "router", {
      prepareKind: prepareRouterKind,
      selectionChanged,
      loading(active) {
        if (active) showError("");
        loading = active;
        selectionChanged();
      },
      onError: (err) => showError(err.message),
    });
  }

  routerPickerForm.addEventListener("submit", async (e) => {
    if (e.submitter?.value === "cancel") return;
    e.preventDefault();
    if (routerPickerGo.disabled || routerPickerSubmitting) return;
    const body = { ...routerPickerSelection(routerPickerForm), confirm: true };
    routerPickerSubmitting = true;
    routerPickerGo.disabled = true;
    try {
      const result = await (0, shared.api)("/api/super/router/switch-agent", { body });
      routerPicker.close();
      (0, shared.toast)(result.waiting ? (globalThis.CollieI18n?.t("menu.switchWaiting") ?? "当前轮次完成后会自动交接并切换") : result.handover ? (globalThis.CollieI18n?.t("menu.switchHandover") ?? "已请求交接，完成后切换") : (globalThis.CollieI18n?.t("menu.startingCollie") ?? "正在启动 Collie"));
    } catch (err) {
      const error = (0, shared.$)("#router-picker-error");
      error.hidden = false;
      error.textContent = err.message;
    } finally {
      routerPickerSubmitting = false;
      routerPickerForm.onchange();
    }
  });

  document.addEventListener("click", (e) => {
    if (e.target.closest("[data-router-devices]")) location.hash = "#/devices";
    if (e.target.closest("[data-router-settings]")) {
      shared.autoTab = "settings";
      shared.store.set("autoTab", shared.autoTab);
      location.hash = "#/auto";
    }
    const opener = e.target.closest("[data-router-picker]");
    if (opener && !opener.disabled) openRouterPicker(opener).catch((err) => (0, shared.toast)(err.message, "attn"));
  });

  document.addEventListener("click", async (e) => {
    const act = e.target.closest("[data-act]")?.dataset.act;
    if (!act) return;
    const v = (0, shared.find)(shared.current);
    try {
      if (act === "interrupt") (0, shared.sendKeys)(["ctrl+c"]);
      if (act === "copy" && v) { await (0, shared.copy)(v.pane_id); (0, shared.toast)(globalThis.CollieI18n?.t("ctx.copied", { id: v.pane_id }) ?? ("已复制 " + v.pane_id)); }
      if (act === "shell-here" && v) {
        const r = await (0, shared.api)("/api/agents", { body: { kind: "shell", cwd: v.cwd, machine: v.machine || "" } });
        location.hash = "#/p/" + encodeURIComponent(r.pane_id);
      }
      if (act === "close" && v) {
        const ws = v.workspace_label || v.workspace_id;
        if (!(await (0, shared.ask)({ title: globalThis.CollieI18n?.t("menu.closeWsTitle", { name: ws }) ?? `关闭工作区「${ws}」？`, text: globalThis.CollieI18n?.t("menu.closeWsText") ?? "里面的进程会被结束。", ok: globalThis.CollieI18n?.t("common.close") ?? "关闭", warn: true }))) return;
        await (0, shared.api)(`/api/workspaces/${encodeURIComponent(v.workspace_id)}/close`, { method: "POST", body: {} });
        shared.state = { ...shared.state, agents: shared.state.agents.filter((a) => a.workspace_id !== v.workspace_id), shells: shared.state.shells.filter((a) => a.workspace_id !== v.workspace_id) };
        if (shared.store.get("last") === location.hash) shared.store.set("last", "#/collie");
        (0, shared.goBack)(true);
      }
      if (act === "router-open") {
        const p = (0, shared.routerPane)();
        if (p) location.hash = "#/p/" + encodeURIComponent(p); else (0, shared.toast)(globalThis.CollieI18n?.t("menu.collieSleeping") ?? "Collie 还在休眠；发一条消息就会唤醒它");
      }
      if (act === "router-restart" || act === "router-restart-with-handover") {
        const handover = act === "router-restart-with-handover";
        const force = !handover && !!e.target.closest("#collie-menu");
        const text = handover ? (globalThis.CollieI18n?.t("menu.restartHandoverText") ?? "当前会话会先整理记忆，重启后应用已保存的启动设置。")
          : force ? (globalThis.CollieI18n?.t("menu.restartForceText") ?? "不会让当前会话交接记忆，直接关闭终端重开（仅卡死或异常时用）。会读取磁盘上已有的记忆，排队消息不会丢。")
          : (globalThis.CollieI18n?.t("menu.restartNormalText") ?? "它会读自己的记忆恢复上下文，排队的消息不会丢。");
        if (!(await (0, shared.ask)({ title: force ? (globalThis.CollieI18n?.t("menu.restartForceTitle") ?? "强制重启 Collie？") : (globalThis.CollieI18n?.t("menu.restartTitle") ?? "重启 Collie？"), text, ok: force ? (globalThis.CollieI18n?.t("menu.restartForceOk") ?? "强制重启") : (globalThis.CollieI18n?.t("menu.restartOk") ?? "重启") }))) return;
        const path = handover ? "/api/super/router/restart-with-handover" : "/api/super/router/restart";
        const result = await (0, shared.api)(path, { method: "POST", body: {} });
        (0, shared.toast)(result.waiting ? (globalThis.CollieI18n?.t("menu.restartWaiting") ?? "当前轮次完成后会自动交接并重启") : result.handover ? (globalThis.CollieI18n?.t("menu.restartHandover") ?? "已请求交接，完成后重启") : (globalThis.CollieI18n?.t("menu.restarting") ?? "Collie 正在重启"));
      }
      if (act === "pause") {
        const cur = (await (0, shared.api)("/api/super/settings")).settings;
        await (0, shared.api)("/api/super/settings", { body: { settings: { ...cur, paused: !cur.paused } } });
        (0, shared.invalidateSuperSettings)();
        (0, shared.fetchAuto)("settings").catch((err) => console.debug("refreshing settings:", err.message));
        (0, shared.toast)(cur.paused ? (globalThis.CollieI18n?.t("menu.resumedDelivery") ?? "已恢复投递") : (globalThis.CollieI18n?.t("chat.paused") ?? "已暂停投递"));
      }
      if (act === "auto") location.hash = "#/auto";
      if (act === "crew-strip") (0, shared.toggleCrewStrip)();
    } catch (err) { (0, shared.toast)(err.message, "attn"); }
  });

});
