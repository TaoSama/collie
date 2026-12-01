(() => {
  const hour = 60 * 60 * 1000;
  const reviewLifetime = 7 * 24 * hour;
  const validID = (id) => /^[a-z0-9-]+$/.test(id || "");

  function snoozeOptions(now) {
    const dateAt = (days, hour) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, hour).getTime();
    const options = [
      ["一小时后", now.getTime() + hour],
      ["今晚", dateAt(0, 20)],
      ["明早", dateAt(1, 9)],
      ["周六", dateAt((6 - now.getDay() + 7) % 7 || 7, 9)],
    ];
    return options.filter(([, at]) => at > now.getTime());
  }

  function mount({ api, $, esc, ico, toast, ask, busy, share, viewport, storage, item, module, read, send, confirm, active, goHome, refresh }) {
    let records = storage.read() || {}, snoozing = "", assisting, sending = false;
    const delegating = new Set();
    const assistant = () => $("#wb-assistant");
    const snooze = () => $("#wb-snooze");
    const state = () => storage.read() || records;
    const dates = new Intl.DateTimeFormat("zh-CN", {
      month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
    });

    function record(id, mark) {
      records = state();
      const previous = records[id];
      const now = Date.now();
      records = Object.fromEntries(Object.entries(records).filter(([, value]) => value?.at > now - reviewLifetime));
      if (mark) records[id] = mark;
      else delete records[id];
      storage.write(records);
      refresh();
      return previous;
    }

    function setReview(id, mark, label) {
      const previous = record(id, mark);
      goHome();
      toast(label, "", { ms: 5000, action: { label: "撤销", onClick() {
        const latest = state()[id];
        if (latest?.at === mark.at && latest.state === mark.state) record(id, previous);
      } } });
    }

    async function handleReview(button) {
      const id = button.dataset.wbItem;
      const current = validID(id) ? item(id) : null;
      if (!current || !active(id) || delegating.has(id)) return;
      switch (button.dataset.wbTriageAction) {
        case "done":
          setReview(id, { at: Date.now(), state: "done" }, "已完成");
          break;
        case "snooze": {
          if (snooze().open) return;
          snoozing = id;
          const choices = snoozeOptions(new Date());
          $("#wb-snooze-options").innerHTML = choices.map(([label, at]) =>
            `<button class="wb-item" type="button" data-wb-snooze-at="${at}"><span>${label}</span><time>${esc(dates.format(at))}</time></button>`
          ).join("");
          snooze().showModal();
          break;
        }
        case "delegate": {
          delegating.add(id);
          busy(button, true);
          try {
            const draft = $("#wb-triage-draft");
            const request = window.collieWorkbenchText.preview(draft.value).trim();
            if (!request) { draft.focus(); toast("请填写要交给 Collie 的草稿", "attn"); return; }
            const text = `请接手工作台事项「${current.title}」（待确认 ${id}）。\n\n${request}`;
            if (!(await ask({ title: "交给 Collie？", text, ok: "交给 Collie" })) || !active(id) || !item(id)) return;
            await api("/api/super/say", { body: { text } });
            if (active(id) && item(id)) setReview(id, { at: Date.now(), state: "done" }, "已交给 Collie");
            else toast("已交给 Collie");
          } finally { delegating.delete(id); busy(button, false); }
          break;
        }
      }
    }

    function chooseSnooze(event) {
      const at = Number(event.target.closest("[data-wb-snooze-at]")?.dataset.wbSnoozeAt);
      if (!Number.isFinite(at) || at <= Date.now() || !validID(snoozing) || !active(snoozing) || !item(snoozing) || delegating.has(snoozing)) return;
      snooze().close();
      setReview(snoozing, { at, state: "snoozed" }, `${dates.format(at)} 再显示`);
    }

    const questionField = () => $("#wb-assistant-question");
    const currentRequest = (request) => assisting === request && assistant().open && module()?.id === request.id;

    function markAssistant(open) {
      for (const button of $("#wb-acts").querySelectorAll("[data-wb-assist]")) button.setAttribute("aria-expanded", open);
    }

    function showAssistant() {
      if (viewport.matches) assistant().showModal();
      else {
        assistant().show();
        questionField().focus({ preventScroll: true });
      }
      markAssistant(true);
    }

    function closeAssistant() {
      assisting?.controller.abort();
      assisting = null;
      if (assistant().open) assistant().close();
      markAssistant(false);
    }

    async function openAssistant() {
      const current = module();
      const dialog = assistant();
      if (!current) return;
      if (dialog.open) {
        questionField().focus({ preventScroll: true });
        return;
      }
      $("#wb-assistant-title").innerHTML = ico("sparkles") + "本页助手";
      $("#wb-assistant-close").innerHTML = ico("x");
      $("#wb-assistant-send").innerHTML = ico("send");
      showAssistant();
      await loadAssistant(current);
    }

    function syncPage(current) {
      if (!assistant().open) return;
      if (!current) { closeAssistant(); return; }
      if (assisting.id !== current.id) return loadAssistant(current);
      else showSharing(current);
    }

    function showSharing(current) {
      const manual = current.share === "off" ? "（你仍可手动发送）" : "";
      const sensitive = current.sensitive ? " · 敏感模块：只在你和 Collie 的对话里可读" : "";
      $("#wb-assistant-sharing").textContent = `给 Agent · ${share[current.share]}${manual}${sensitive}`;
    }

    async function loadAssistant(current) {
      assisting?.controller.abort();
      const request = { id: current.id, controller: new AbortController() };
      assisting = request;
      $("#wb-assistant-source").textContent = current.title;
      showSharing(current);
      $("#wb-assistant-time").hidden = $("#wb-assistant-sent").hidden = true;
      $("#wb-assistant-suggestion").textContent = `总结一下${current.title}`;
      questionField().value = "";
      $("#wb-assistant-preview").textContent = "正在读取模块摘要…";
      $("#wb-assistant-send").disabled = $("#wb-assistant-share").disabled = true;
      $(".wb-assistant-body").scrollTop = 0;
      try {
        const data = await read(current.id, request.controller.signal);
        if (!currentRequest(request)) return;
        request.text = window.collieWorkbenchText.preview(data.summary ?? data.text);
        $("#wb-assistant-preview").textContent = request.text || "模块没有返回可读摘要";
        $("#wb-assistant-send").disabled = $("#wb-assistant-share").disabled = !request.text;
        const stamp = $("#wb-assistant-time");
        const time = stamp.querySelector("time");
        const at = new Date(data.data_at || data.read_at || Date.now());
        time.dateTime = at.toISOString();
        time.textContent = (data.data_at ? "数据时间 " : "读取于 ") + dates.format(at);
        stamp.hidden = false;
      } catch (err) {
        if (currentRequest(request)) $("#wb-assistant-preview").textContent = err.message;
      }
    }

    async function submitAssistant(event) {
      event.preventDefault();
      const request = assisting;
      const question = questionField().value.trim();
      if (!request?.text || !question || !currentRequest(request)) return;
      const button = $("#wb-assistant-send");
      if (button.disabled || sending) return;
      sending = true;
      busy(button, true);
      try {
        await send(module(), request.text, question);
        if (currentRequest(request)) {
          $("#wb-assistant-sent-question").textContent = question;
          const sent = $("#wb-assistant-sent");
          sent.hidden = false;
          if (questionField().value.trim() === question) questionField().value = "";
          sent.scrollIntoView({ block: "nearest" });
        } else {
          toast("已发给 Collie");
        }
      } catch (err) { toast(err.message, "attn"); }
      finally { sending = false; busy(button, false); }
    }

    async function sendCurrent() {
      const current = module();
      if (!current || sending) return;
      sending = true;
      try {
        const { text } = await read(current.id);
        if (module() !== current) return;
        if (current.kind === "extension" && !(await confirm("发送摘要给 Collie？", text, "发送摘要"))) return;
        if (module() !== current) return;
        await send(current, text);
        toast("已发给 Collie");
      } finally { sending = false; }
    }

    snooze().addEventListener("click", chooseSnooze);
    $("#wb-assistant-close").addEventListener("click", closeAssistant);
    questionField().addEventListener("keydown", (e) => {
      if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.keyCode === 229) return;
      e.preventDefault();
      if (!$("#wb-assistant-send").disabled) e.currentTarget.form.requestSubmit();
    });
    $("#wb-assistant-suggestion").addEventListener("click", (e) => {
      questionField().value = e.currentTarget.textContent;
      questionField().focus({ preventScroll: true });
    });
    $("#wb-assistant-share").addEventListener("click", () => {
      if (sending) return;
      closeAssistant();
      sendCurrent().catch((err) => toast(err.message, "attn"));
    });
    $("#v-wb").addEventListener("keydown", (e) => {
      if (e.key !== "Escape" || e.defaultPrevented || !assistant().open || $("dialog:modal")) return;
      e.preventDefault();
      closeAssistant();
    });
    assistant().addEventListener("click", (e) => {
      if (e.target === assistant() && viewport.matches) closeAssistant();
    });
    assistant().addEventListener("close", () => { if (!assistant().open) closeAssistant(); });
    assistant().addEventListener("submit", submitAssistant);
    viewport.addEventListener("change", () => {
      if (assistant().open) { assistant().close(); showAssistant(); }
    });
    function closeSnooze() {
      snoozing = "";
      if (snooze().open) snooze().close();
    }
    return { state, handleReview, openAssistant, sendCurrent, syncPage, closeSnooze, close() {
      closeAssistant();
      closeSnooze();
    } };
  }
  function bindSearch(switcher) {
    switcher.addEventListener("input", (e) => {
      if (e.target.id !== "wb-module-query") return;
      const query = e.target.value.trim().toLocaleLowerCase();
      const results = [...switcher.querySelectorAll("[data-wb-search-result]")];
      for (const result of results) result.hidden = !result.dataset.wbSearchResult.toLocaleLowerCase().includes(query);
      for (const group of switcher.querySelectorAll("[data-wb-search-group]")) {
        group.hidden = !group.querySelector("[data-wb-search-result]:not([hidden])");
      }
      switcher.querySelector("[data-wb-search-empty]").hidden = results.some((result) => !result.hidden);
    });
    switcher.addEventListener("keydown", (e) => {
      if (e.target.id !== "wb-module-query" || e.isComposing || e.keyCode === 229 || !["Enter", "ArrowDown"].includes(e.key)) return;
      e.preventDefault();
      const first = switcher.querySelector("[data-wb-search-result]:not([hidden])");
      if (e.key === "Enter") first?.click();
      else first?.focus();
    });
  }
  window.collieWorkbenchTools = { mount, bindSearch, snoozeOptions };
})();
