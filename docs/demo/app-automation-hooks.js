collieApp.register(function* (shared) {
  "use strict";
  yield {
    get refreshAutoForLang() { return refreshAutoForLang; },
    get drawAutoHooks() { return drawAutoHooks; },
  };

  function captureSelection(el) {
    let start = null, end = null, dir = "none";
    try {
      if (typeof el.selectionStart === "number" && typeof el.selectionEnd === "number") {
        start = el.selectionStart;
        end = el.selectionEnd;
        dir = el.selectionDirection || "none";
      }
    } catch {}
    return { scrollTop: el.scrollTop || 0, start, end, dir };
  }
  function restoreSelection(el, snap, focus = true) {
    if (!el || !snap) return;
    if (typeof snap.scrollTop === "number") el.scrollTop = snap.scrollTop;
    if (focus && typeof el.focus === "function") el.focus({ preventScroll: true });
    if (typeof snap.start === "number" && typeof snap.end === "number") {
      try { el.setSelectionRange(snap.start, snap.end, snap.dir); } catch {}
    }
  }

  function snapshotTimerForm(form) {
    const active = document.activeElement;
    let focus = null;
    if (active && form.contains?.(active)) {
      const clocks = [...form.querySelectorAll("[data-custom-clock]")];
      const idx = clocks.indexOf(active);
      if (idx >= 0) focus = { customClock: idx, ...captureSelection(active) };
      else if (active.name) focus = { name: active.name, ...captureSelection(active) };
    }
    return {
      editId: form.dataset.editId || "",
      editThread: form.dataset.editThread || "",
      preservedSpec: form.dataset.preservedSpec || "",
      scheduleTouched: form.dataset.scheduleTouched || "",
      mode: form.dataset.mode || "weekdays",
      clock: form.clock?.value ?? "",
      weeklyDays: [...form.querySelectorAll('.tm-days[data-days="weekly"] button.on')].map((b) => b.dataset.day),
      customDays: [...form.querySelectorAll('.tm-days[data-days="custom"] button.on')].map((b) => b.dataset.day),
      customClocks: [...form.querySelectorAll("[data-custom-clock]")].map((el) => el.value),
      everyN: form.every_n?.value ?? "",
      everyU: form.every_u?.value ?? "",
      at: form.at?.value ?? "",
      text: form.text?.value ?? "",
      target: form.target?.value ?? "",
      targetLabel: form.target?.selectedOptions?.[0]?.textContent || "",
      channel: form.channel?.value ?? "",
      channelLabel: form.channel?.selectedOptions?.[0]?.textContent || "",
      channelHidden: form.channel?.closest?.("label")?.hidden,
      focus,
    };
  }
  function restoreTimerForm(body, form, snap) {
    if (!form || !snap) return;
    form.dataset.mode = snap.mode;
    if (form.clock) form.clock.value = snap.clock;
    (0, shared.setDayButtons)?.(form, "weekly", snap.weeklyDays);
    (0, shared.setDayButtons)?.(form, "custom", snap.customDays);
    (0, shared.renderCustomClocks)?.(form, snap.customClocks);
    if (form.every_n) form.every_n.value = snap.everyN;
    if (form.every_u) {
      form.every_u.value = snap.everyU;
      (0, shared.syncPick)?.(form.every_u);
    }
    if (form.at) form.at.value = snap.at;
    if (form.text) form.text.value = snap.text;
    (0, shared.setTimerSelect)?.(form.target, snap.target, snap.targetLabel);
    if (form.channel) {
      const lbl = form.channel.closest?.("label");
      if (lbl && typeof snap.channelHidden === "boolean") lbl.hidden = snap.channelHidden;
      (0, shared.setTimerSelect)?.(form.channel, snap.channel, snap.channelLabel);
    }
    if (snap.editId) {
      shared.timerEditing = snap.editId;
      form.dataset.editId = snap.editId;
      form.dataset.editThread = snap.editThread;
      if (snap.preservedSpec) form.dataset.preservedSpec = snap.preservedSpec;
      if (snap.scheduleTouched) form.dataset.scheduleTouched = snap.scheduleTouched;
      const head = form.closest?.(".card")?.querySelector?.(".card-h");
      if (head) head.innerHTML = (0, shared.cardTitle)("alarm-clock", globalThis.CollieI18n?.t("tm.editTitle") ?? "编辑定时");
      const cancel = form.querySelector("[data-cancel-edit]");
      if (cancel) cancel.hidden = false;
      const submit = form.querySelector('button[type="submit"]');
      if (submit) submit.textContent = globalThis.CollieI18n?.t("set.save") ?? "保存";
      body.querySelectorAll("li.row[data-timer-id]").forEach((el) => el.classList.toggle("is-editing", el.dataset.timerId === snap.editId));
    } else if (snap.scheduleTouched) {
      form.dataset.scheduleTouched = snap.scheduleTouched;
    }
    (0, shared.syncTimerForm)?.(form);
    if (snap.focus) {
      const target = typeof snap.focus.customClock === "number"
        ? form.querySelectorAll("[data-custom-clock]")[snap.focus.customClock]
        : form[snap.focus.name];
      restoreSelection(target, snap.focus, true);
    }
  }

  function snapshotSettingsForm(form) {
    const fields = [];
    for (const el of form.querySelectorAll("[name]")) {
      fields.push({
        name: el.name,
        tag: el.tagName,
        type: el.type,
        value: el.type === "checkbox" ? !!el.checked : el.value,
        label: el.tagName === "SELECT" ? (el.selectedOptions?.[0]?.textContent || "") : "",
      });
    }
    const adv = form.querySelector(".set-adv");
    const leaderBtn = form.querySelector("#leader-mode-switch");
    const leaderLimit = form.querySelector("#leader-max-children");
    const topicsBtn = form.querySelector("#topics-goals-switch");
    const active = document.activeElement;
    let focus = null;
    if (active && form.contains?.(active) && (active.id || active.name)) {
      focus = { id: active.id || "", name: active.name || "", ...captureSelection(active) };
    }
    return {
      fields,
      advOpen: !!adv?.open,
      leaderOn: leaderBtn ? leaderBtn.getAttribute("aria-checked") === "true" : null,
      leaderLimit: leaderLimit ? leaderLimit.value : null,
      topicsOn: topicsBtn ? topicsBtn.getAttribute("aria-checked") === "true" : null,
      focus,
    };
  }
  function restoreSettingsDraft(form, snap) {
    if (!form || !snap) return;
    for (const item of snap.fields) {
      const el = form[item.name] || form.querySelector(`[name="${item.name}"]`);
      if (!el) continue;
      if (item.type === "checkbox") {
        el.checked = !!item.value;
      } else if (el.tagName === "SELECT") {
        const val = String(item.value ?? "");
        if (val && ![...(el.options || [])].some((o) => o.value === val)) {
          const opt = document.createElement("option");
          opt.value = val;
          opt.textContent = item.label || val;
          el.appendChild(opt);
        }
        el.value = val;
        if (/_(alias|model|effort)$/.test(item.name)) el.dataset.value = val;
        (0, shared.syncPick)?.(el);
      } else {
        el.value = String(item.value ?? "");
      }
    }
    const adv = form.querySelector(".set-adv");
    if (adv) {
      adv.open = snap.advOpen;
      adv.hidden = !!form.router_alias?.value;
    }
    if (form.auto_archive && form.auto_archive_hours) {
      form.auto_archive_hours.disabled = !form.auto_archive.checked;
      (0, shared.syncPick)?.(form.auto_archive_hours);
    }
    const leaderBtn = form.querySelector("#leader-mode-switch");
    const leaderRow = form.querySelector("#leader-limit-row");
    const leaderLimit = form.querySelector("#leader-max-children");
    if (leaderBtn && snap.leaderOn !== null) {
      leaderBtn.setAttribute("aria-checked", String(snap.leaderOn));
      if (leaderRow) leaderRow.hidden = !snap.leaderOn;
      if (leaderLimit) {
        leaderLimit.disabled = !snap.leaderOn;
        if (snap.leaderLimit !== null) leaderLimit.value = snap.leaderLimit;
      }
    }
    const topicsBtn = form.querySelector("#topics-goals-switch");
    if (topicsBtn && snap.topicsOn !== null) topicsBtn.setAttribute("aria-checked", String(snap.topicsOn));
    if (snap.focus) {
      const target = (snap.focus.id && form.querySelector(`#${snap.focus.id}`))
        || (snap.focus.name && (form[snap.focus.name] || form.querySelector(`[name="${snap.focus.name}"]`)));
      restoreSelection(target, snap.focus, true);
    }
  }

  // Re-render the active automation tab for a language change without
  // dropping unsaved memory, timer, or settings drafts (including cross-tab).
  function refreshAutoForLang() {
    const body = (0, shared.$)("#auto-body");
    const tab = (0, shared.shownAutoTab)();
    if (tab === "memory" && shared.autoData.memory && body) {
      const edits = [...body.querySelectorAll(".mem-edit:not([hidden])")].map((form) => {
        const box = form.closest("[data-path]");
        const ta = form.querySelector("textarea");
        if (!box || !ta) return null;
        return {
          path: box.dataset.path,
          value: ta.value,
          focused: document.activeElement === ta,
          ...captureSelection(ta),
        };
      }).filter(Boolean);
      if (edits.length || shared.memEditing) {
        const open = new Set([...body.querySelectorAll("details[open]")].map((d) => d.dataset.path || d.querySelector("summary")?.textContent));
        const bodyScroll = body.scrollTop;
        const r = shared.autoData.memory;
        const sig = (0, shared.memSig)(r);
        body._memSig = sig;
        body.innerHTML = (0, shared.memHTML)(r, sig);
        body.querySelectorAll("details").forEach((d) => { d.open = open.has(d.dataset.path || d.querySelector("summary")?.textContent); });
        let restored = false;
        for (const ed of edits) {
          const box = [...body.querySelectorAll("[data-path]")].find((el) => el.dataset.path === ed.path);
          const form = box?.querySelector(".mem-edit");
          const ta = form?.querySelector("textarea");
          if (!box || !form || !ta) continue;
          if (box.tagName === "DETAILS") box.open = true;
          form.hidden = false;
          const viewEl = box.querySelector("[data-view]");
          const toolsEl = box.querySelector(".mem-tools");
          if (viewEl) viewEl.hidden = true;
          if (toolsEl) toolsEl.hidden = true;
          ta.value = ed.value;
          restoreSelection(ta, ed, ed.focused);
          restored = true;
        }
        shared.memEditing = restored;
        shared.memParked = null;
        (0, shared.markProgrammaticScroll)();
        body.scrollTop = bodyScroll;
        return;
      }
    }
    if (tab === "timers" && shared.autoData.timers && body) {
      const oldForm = body.querySelector("#timer-form");
      if (oldForm) {
        const snap = snapshotTimerForm(oldForm);
        const endedOpen = !!body.querySelector("details[data-ended-timers][open]");
        const bodyScroll = body.scrollTop;
        const r = shared.autoData.timers;
        body._sig = JSON.stringify(r);
        body.innerHTML = (0, shared.timersHTML)(r.timers || []);
        if (endedOpen) { const d = body.querySelector("details[data-ended-timers]"); if (d) d.open = true; }
        restoreTimerForm(body, body.querySelector("#timer-form"), snap);
        (0, shared.markProgrammaticScroll)();
        body.scrollTop = bodyScroll;
        return;
      }
    }
    if (tab === "settings" && shared.autoData.settings && body) {
      const oldForm = body.querySelector("#settings-form");
      if (oldForm) {
        const snap = snapshotSettingsForm(oldForm);
        const bodyScroll = body.scrollTop;
        const r = shared.autoData.settings;
        body._sig = JSON.stringify(r);
        body.innerHTML = (0, shared.settingsHTML)(r);
        const form = body.querySelector("#settings-form");
        if (form) (0, shared.bindSettings)(form, r.settings, (f2) => restoreSettingsDraft(f2, snap));
        (0, shared.showLarkWho)?.();
        (0, shared.markProgrammaticScroll)();
        body.scrollTop = bodyScroll;
        return;
      }
    }
    (0, shared.openAuto)(null, true);
  }

  function drawAutoHooks(body, r, restore) {
    // 接入 is a list of extensions with the webhooks under it, as before;
    // each extension, the shared settings and the marketplaces have a page
    // of their own (#/auto/hooks/…). A page with something typed in, or a
    // picker open, is left alone.
    const sub = (0, shared.hooksSub)();
    const newPage = body._sub !== sub;
    if (!newPage && (body.querySelector("input:focus, textarea:focus, select:focus, [data-bot-agent].dirty") || shared.botWizard && (0, shared.$)("#imgedit[open]"))) { if (restore) (0, shared.restoreSimpleScroll)(body, restore); return; }
    const ext = shared.autoData.ext, match = /^ext\/lark-bot(?:\/([\w-]+))?$/.exec(sub);
    const id = match ? "lark-bot" : sub.startsWith("ext/") ? decodeURIComponent(sub.slice(4)) : "";
    const v = (ext?.extensions || []).find((entry) => entry.manifest.id === id);
    const bot = match && (v?.status?.bots?.find((b) => b.id === match[1]) || v?.status?.bots?.[0]);
    const personalView = match && (ext?.extensions || []).find((entry) => entry.manifest.id === "larkx");
    const hState = {
      botID: match?.[1] || "",
      botWizard: match ? shared.botWizard : null,
      personal: bot ? { [bot.id]: shared.botPersonal.get(bot.id)?.data } : null,
      botAgentHTML: bot ? () => (0, shared.botAgentHTML)(bot, v) : null,
      personalAvailable: !!(personalView?.setting.enabled && personalView.proc?.state === "running" && personalView.status?.state === "ok"
        && personalView.status.account_id && personalView.manifest.contributes?.connector?.capabilities?.includes("bot_dm_text")),
      extLoading: !ext && !shared.autoErr.ext,
      extErr: shared.autoErr.ext || "",
      marketsLoading: !shared.autoData.markets && !shared.autoErr.markets,
      marketsErr: shared.autoErr.markets || "",
      settingsErr: shared.autoErr.settings || "",
    };
    if (!sub) {
      // The list redraws as extensions change; the webhook forms only
      // when their settings do, so rows added and not yet saved stay.
      if (newPage || !(0, shared.$)("#hooks-top")) { body.innerHTML = `<div id="hooks-top"></div><div id="hooks-wh"></div>`; body._sig = body._whSig = ""; }
      const sig = JSON.stringify([shared.autoData.ext, shared.autoData.inbox, shared.autoData.markets, hState.extErr, hState.marketsErr]);
      const whSig = JSON.stringify([r || null, hState.settingsErr]);
      if (sig !== body._sig) { body._sig = sig; (0, shared.$)("#hooks-top").innerHTML = collieExt.hooksList(ext, shared.autoData.inbox, shared.autoData.markets, hState); }
      if (whSig !== body._whSig) {
        body._whSig = whSig;
        (0, shared.$)("#hooks-wh").innerHTML = `<h3 class="hooks-h">${globalThis.CollieI18n?.t("auto.webhooksTitle") ?? "Webhook 与来源策略"}</h3>` + (r
          ? (0, shared.hooksHTML)(r)
          : hState.settingsErr
            ? `<div class="card"><div class="skel-err"><p class="ext-warn bad">${globalThis.CollieI18n?.t("auto.loadConfigFail", { err: (0, shared.esc)(hState.settingsErr) }) ?? `读取配置失败：${(0, shared.esc)(hState.settingsErr)}`}</p><button type="button" class="btn small" data-auto-retry="settings">${globalThis.CollieI18n?.t("auto.retry") ?? "重试"}</button></div></div>`
            : `<div class="card" aria-busy="true"><div class="skel-status" role="status"><span class="spinner small" aria-hidden="true"></span><span>${globalThis.CollieI18n?.t("auto.loadingWebhooks") ?? "正在读取 Webhook 与策略…"}</span></div></div>`);
      }
    } else {
      if (id && shared.signupAvatar?.id === id) hState.signupAvatarPreview = shared.signupAvatar.preview;
      if (bot && (!(0, shared.narrow)() || match[1]) && v.setting.enabled && v.proc?.state === "running" && bot.state === "ok") (0, shared.refreshBotPersonal)(bot.id);
      if (bot?.binding?.id && (!(0, shared.narrow)() || match[1]) && bot.state === "ok") (0, shared.refreshBotAgent)(bot);
      const data = id ? [ext, shared.autoData.inbox, shared.extLogin, hState.extErr, hState.signupAvatarPreview, hState.botID, hState.botWizard, hState.personal, bot && shared.botAgents.get(bot.id)?.data]
        : sub === "reply" ? [ext?.trigger, ext?.default_trigger, ext?.footer, ext?.default_footer, !!ext, hState.extErr]
        : sub === "markets" ? [shared.autoData.markets, hState.marketsErr, (ext?.extensions || []).map((v) => [v.manifest.id, v.manifest.icon_url])]
        : sub === "webhooks" ? [r || null, hState.settingsErr]
        : [ext, shared.autoData.inbox, shared.autoData.markets, hState.extErr, hState.marketsErr];
      const sig = JSON.stringify([sub, data]);
      if (sig === body._sig && !newPage) { if (restore) (0, shared.restoreSimpleScroll)(body, restore); return; }
      body._sig = sig;
      const folds = match && !newPage ? new Set([...body.querySelectorAll("[data-bot-section][open]")].map((d) => d.dataset.botSection)) : null;
      body.innerHTML = id ? collieExt.extPage(v, ext, shared.extLogin, shared.autoData.inbox, hState)
        : sub === "reply" ? collieExt.replyPage(ext, hState)
        : sub === "markets" ? collieExt.marketsHTML(shared.autoData.markets, { loading: hState.marketsLoading, error: hState.marketsErr })
        : sub === "webhooks" ? collieExt.pageHead(globalThis.CollieI18n?.t("auto.webhooksTitle") ?? "Webhook 与来源策略") + (r ? (0, shared.hooksHTML)(r) : hState.settingsErr ? `<div class="card"><div class="skel-err"><p class="ext-warn bad">${(0, shared.esc)(hState.settingsErr)}</p><button type="button" class="btn small" data-auto-retry="settings">${globalThis.CollieI18n?.t("auto.retry") ?? "重试"}</button></div></div>` : `<div class="card" aria-busy="true"><div class="skel-status" role="status"><span class="spinner small" aria-hidden="true"></span><span>${globalThis.CollieI18n?.t("auto.loading") ?? "正在读取…"}</span></div></div>`)
        : collieExt.hooksList(ext, shared.autoData.inbox, shared.autoData.markets, hState);
      if (folds) body.querySelectorAll("[data-bot-section]").forEach((d) => { d.open = folds.has(d.dataset.botSection); });
      body.querySelector(".lark-bot-wizard")?.showModal();
      const agentForm = body.querySelector("[data-bot-agent]");
      if (agentForm) (0, shared.bindAgentSettings)(agentForm, "worker");
      if (match && newPage && (0, shared.narrow)() && match[1]) body.querySelector(".lark-bot-back")?.focus({ preventScroll: true });
    }
    body._sub = sub;
    if (newPage) { (0, shared.markProgrammaticScroll)(); body.scrollTop = 0; requestAnimationFrame(() => { body.scrollTop = 0; }); } else if (restore) (0, shared.restoreSimpleScroll)(body, restore);
  }
});
