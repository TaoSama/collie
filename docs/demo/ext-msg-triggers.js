// Controller & event bindings for minimal message trigger rules (接入 → 飞书).
(() => {
  "use strict";
  const tx = (key, vars, zh) => globalThis.CollieI18n?.t(key, vars, zh)
    ?? (vars ? String(zh).replace(/\{(\w+)\}/g, (_, k) => (vars[k] ?? "")) : zh);

  function view() {
    return window.collieMsgTriggersView || {};
  }

  function createController(deps) {
    const state = {
      channel: "larkx",
      window: "7d",
      logFilter: "all",
      rules: [],
      stats: {},
      totalStats: { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 },
      providers: [],
      smEnabled: false,
      feishuNoWrites: false,
      groups: [],
      draft: null,
      draftDirty: false,
      hits: [],
      hitsRuleID: "",
      hitsLoaded: false,
      hitsLoading: false,
      loaded: false,
      loading: false,
    };
    let hostEl = null;
    let refreshSeq = 0;
    let hitsSeq = 0;
    let ctxSig = "";

    function normalizeGroups(groups = []) {
      return (groups || []).map((c) => ({
        id: c.chat || c.id,
        name: c.name || c.chat || c.id,
        muted: !!c.muted,
        bot: !!c.bot || !!c.tags?.includes?.("bot"),
      }));
    }

    function syncDraftFromDOM() {
      if (!hostEl || !state.draft) return;
      const nameEl = hostEl.querySelector('[data-mt-field="name"]');
      const filterEl = hostEl.querySelector('[data-mt-field="filter_prompt"]');
      const llmEl = hostEl.querySelector('[data-mt-field="llm_prompt"]');
      const incBotEl = hostEl.querySelector('[data-mt-opt="include_bot"]');
      const incMutedEl = hostEl.querySelector('[data-mt-opt="include_muted"]');
      if (nameEl) state.draft.name = nameEl.value;
      if (filterEl) state.draft.filter_prompt = filterEl.value;
      if (llmEl) state.draft.llm_prompt = llmEl.value;
      if (incBotEl) state.draft.include_bot = !!incBotEl.checked;
      if (incMutedEl) state.draft.include_muted = !!incMutedEl.checked;
    }

    function ensureSlots(el) {
      if (!el || typeof document === "undefined" || typeof el.appendChild !== "function") return null;
      let stats = el.querySelector('[data-mt-slot="stats"]');
      let rules = el.querySelector('[data-mt-slot="rules"]');
      let logs = el.querySelector('[data-mt-slot="logs"]');
      if (!stats || !rules || !logs) {
        el.innerHTML = `<div data-mt-slot="stats"></div><div data-mt-slot="rules"></div><div data-mt-slot="logs"></div>`;
        stats = el.querySelector('[data-mt-slot="stats"]');
        rules = el.querySelector('[data-mt-slot="rules"]');
        logs = el.querySelector('[data-mt-slot="logs"]');
      }
      return { stats, rules, logs };
    }

    function draw(parts = null) {
      if (!hostEl || !hostEl.isConnected) return;
      const slots = ensureSlots(hostEl);
      if (!slots) {
        const html = view().renderAll(state);
        if (hostEl.innerHTML !== html) hostEl.innerHTML = html;
        return;
      }
      const want = (k) => !parts || parts.includes(k);
      if (want("stats")) {
        const h = view().renderStatsCard(state);
        if (slots.stats._mtHtml !== h) {
          slots.stats._mtHtml = h;
          slots.stats.innerHTML = h;
        }
      }
      if (want("rules")) {
        const h = view().renderRulesCard(state);
        if (slots.rules._mtHtml !== h) {
          slots.rules._mtHtml = h;
          slots.rules.innerHTML = h;
        }
      }
      if (want("logs")) {
        const h = view().renderLogsCard(state);
        if (slots.logs._mtHtml !== h) {
          slots.logs._mtHtml = h;
          slots.logs.innerHTML = h;
        }
      }
    }

    async function loadHits(ruleID) {
      const seq = ++hitsSeq;
      if (!ruleID) {
        state.hits = [];
        state.hitsRuleID = "";
        state.hitsLoaded = false;
        state.hitsLoading = false;
        draw(["logs"]);
        return;
      }
      const verdict = state.logFilter;
      const switchingRule = state.hitsRuleID !== ruleID || !state.hitsLoaded;
      state.hitsLoading = switchingRule;
      draw(["logs"]);
      try {
        const res = await deps.api(`/api/super/watches/${encodeURIComponent(ruleID)}/hits?verdict=${encodeURIComponent(verdict)}&limit=50`);
        if (seq !== hitsSeq) return;
        if (state.draft && !state.draft.isNew && state.draft.id === ruleID) {
          state.hits = res.hits || [];
          state.hitsRuleID = ruleID;
          state.hitsLoaded = true;
        }
      } catch (err) {
        if (seq !== hitsSeq) return;
        if (switchingRule) state.hits = [];
        deps.toast(err.message, "attn");
      } finally {
        if (seq === hitsSeq) {
          state.hitsLoading = false;
          draw(["logs"]);
        }
      }
    }

    async function refresh(opts = {}) {
      const { resetDraft = false, refreshHits = true } = opts;
      const seq = ++refreshSeq;
      const win = state.window;
      state.loading = true;
      try {
        const [watchRes, smRes] = await Promise.all([
          deps.api(`/api/super/watches?all=1&kind=rule&channel=${encodeURIComponent(state.channel)}&window=${encodeURIComponent(win)}`),
          deps.api("/api/ext/small-model/providers"),
        ]);
        if (seq !== refreshSeq) return;
        state.rules = watchRes.watches || [];
        state.stats = watchRes.stats || {};
        state.totalStats = watchRes.total_stats || { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 };
        state.providers = smRes.providers || [];
        state.smEnabled = !!smRes.enabled;
        state.loaded = true;
        if (resetDraft || !state.draft) {
          const prevID = state.draft && !state.draft.isNew ? state.draft.id : "";
          const found = prevID ? state.rules.find((r) => r.id === prevID) : null;
          state.draft = found ? view().ruleToDraft(found, state.providers) : (state.rules[0] ? view().ruleToDraft(state.rules[0], state.providers) : null);
          state.draftDirty = false;
        } else if (!state.draft.isNew && !state.draftDirty) {
          const found = state.rules.find((r) => r.id === state.draft.id);
          state.draft = found ? view().ruleToDraft(found, state.providers) : (state.rules[0] ? view().ruleToDraft(state.rules[0], state.providers) : null);
        }
      } catch (err) {
        if (seq !== refreshSeq) return;
        deps.toast(err.message, "attn");
      } finally {
        if (seq === refreshSeq) {
          state.loading = false;
          const parts = ["stats", "rules"];
          if (!state.draft || state.draft.isNew || !state.draft.id) parts.push("logs");
          draw(parts);
          if (refreshHits && state.draft && !state.draft.isNew && state.draft.id) {
            if (resetDraft || state.hitsRuleID !== state.draft.id || !state.hitsLoaded) {
              loadHits(state.draft.id);
            }
          }
        }
      }
    }

    function updateContext(ctx = {}) {
      const nextNoWrites = !!ctx.noWrites;
      const nextGroups = normalizeGroups(ctx.groups);
      const nextSig = JSON.stringify([nextNoWrites, nextGroups]);
      if (nextSig === ctxSig) return;
      ctxSig = nextSig;
      syncDraftFromDOM();
      state.feishuNoWrites = nextNoWrites;
      state.groups = nextGroups;
      draw(["rules"]);
    }

    function bind(el, ctx = {}, opts = {}) {
      if (!el) return;
      const sameHost = hostEl === el;
      hostEl = el;
      state.feishuNoWrites = !!ctx.noWrites;
      state.groups = normalizeGroups(ctx.groups);
      ctxSig = JSON.stringify([state.feishuNoWrites, state.groups]);
      draw();
      if (!el._mtWired) {
        el._mtWired = true;
        el.addEventListener("input", (e) => {
          if (e.target.closest("[data-mt-field]") && state.draft) state.draftDirty = true;
        });
        el.addEventListener("change", (e) => {
          const opt = e.target.closest("[data-mt-opt]");
          if (opt && state.draft) {
            syncDraftFromDOM();
            const k = opt.dataset.mtOpt;
            if (k === "include_bot" || k === "include_muted") {
              state.draft[k] = !!opt.checked;
              state.draftDirty = true;
              draw(["rules"]);
            }
            return;
          }
          const field = e.target.closest("[data-mt-field]");
          if (!field || !state.draft) return;
          const k = field.dataset.mtField;
          state.draftDirty = true;
          if (k === "provider_id") {
            syncDraftFromDOM();
            state.draft.provider_id = field.value;
            const p = state.providers.find((x) => x.id === field.value);
            const checked = p?.models || [];
            if (!p || !checked.includes(state.draft.model)) {
              state.draft.model = (p?.default_model && checked.includes(p.default_model)) ? p.default_model : (checked[0] || "");
            }
            draw(["rules"]);
          } else if (k === "model") {
            syncDraftFromDOM();
            state.draft.model = field.value;
            draw(["rules"]);
          }
        });
        el.addEventListener("click", async (e) => {
          const btn = e.target.closest("button");
          if (!btn) return;
          if (btn.dataset.mtWin) {
            syncDraftFromDOM();
            state.window = btn.dataset.mtWin;
            draw(["stats"]);
            refresh({ refreshHits: false });
            return;
          }
          if (btn.dataset.mtLf) {
            state.logFilter = btn.dataset.mtLf;
            if (state.draft && !state.draft.isNew && state.draft.id) loadHits(state.draft.id);
            else draw(["logs"]);
            return;
          }
          if (btn.hasAttribute("data-mt-new")) {
            syncDraftFromDOM();
            state.draft = view().ruleToDraft(null, state.providers);
            state.draftDirty = false;
            state.hits = [];
            state.hitsRuleID = "";
            state.hitsLoaded = false;
            draw(["rules", "logs"]);
            el.querySelector('[data-mt-field="name"]')?.focus();
            return;
          }
          if (btn.dataset.mtPick) {
            syncDraftFromDOM();
            const rid = btn.dataset.mtPick;
            if (rid !== "__new") {
              const found = state.rules.find((r) => r.id === rid);
              if (found) {
                state.draft = view().ruleToDraft(found, state.providers);
                state.draftDirty = false;
                draw(["rules"]);
                loadHits(found.id);
              }
            }
            return;
          }
          if (btn.hasAttribute("data-mt-toggle-enabled") && state.draft) {
            syncDraftFromDOM();
            state.draft.enabled = !state.draft.enabled;
            state.draftDirty = true;
            draw(["rules"]);
            return;
          }
          if (btn.dataset.mtScope && state.draft) {
            syncDraftFromDOM();
            const k = btn.dataset.mtScope;
            if (k === "dm" || k === "group" || k === "at_me") {
              state.draft.scopes[k] = !state.draft.scopes[k];
              state.draftDirty = true;
              draw(["rules"]);
            }
            return;
          }
          if (btn.dataset.mtChat && state.draft) {
            syncDraftFromDOM();
            const cid = btn.dataset.mtChat;
            const exists = state.draft.chats.includes(cid);
            state.draft.chats = exists ? state.draft.chats.filter((x) => x !== cid) : [...state.draft.chats, cid];
            state.draftDirty = true;
            draw(["rules"]);
            return;
          }
          if (btn.hasAttribute("data-mt-add-chat") && state.draft) {
            syncDraftFromDOM();
            const inp = el.querySelector("[data-mt-custom-chat]");
            const v = (inp?.value || "").trim();
            if (!v) return;
            if (!state.draft.chats.includes(v)) state.draft.chats.push(v);
            if (inp) inp.value = "";
            state.draftDirty = true;
            draw(["rules"]);
            return;
          }
          if (btn.dataset.mtMode && state.draft) {
            syncDraftFromDOM();
            state.draft.reply_mode = btn.dataset.mtMode === "auto" ? "auto" : "approval";
            state.draftDirty = true;
            draw(["rules"]);
            return;
          }
          if (btn.hasAttribute("data-mt-toggle-footer") && state.draft) {
            syncDraftFromDOM();
            state.draft.include_ai_footer = state.draft.include_ai_footer === false;
            state.draftDirty = true;
            draw(["rules"]);
            return;
          }
          if (btn.hasAttribute("data-mt-toggle-writes")) {
            const nextNoWrites = !state.feishuNoWrites;
            deps.busy(btn);
            try {
              const ok = await deps.setNoWrites(nextNoWrites);
              if (ok !== false) {
                state.feishuNoWrites = nextNoWrites;
                ctxSig = JSON.stringify([state.feishuNoWrites, state.groups]);
                draw(["rules"]);
              }
            } finally {
              deps.busy(btn, false);
            }
            return;
          }
          if (btn.hasAttribute("data-mt-save") && state.draft) {
            syncDraftFromDOM();
            const payload = view().draftToPayload(state.draft, state.channel);
            const validationErr = view().validatePayload(payload, state.providers);
            if (validationErr) {
              deps.toast(validationErr, "attn");
              return;
            }
            deps.busy(btn);
            try {
              const path = state.draft.isNew
                ? "/api/super/watches"
                : `/api/super/watches/${encodeURIComponent(state.draft.id)}`;
              const res = await deps.api(path, { body: payload });
              state.draft = view().ruleToDraft(res.watch, state.providers);
              state.draftDirty = false;
              deps.toast(tx("mt.ruleSaved", null, "规则已保存"));
              await refresh({ resetDraft: true, refreshHits: true });
            } catch (err) {
              deps.toast(err.message, "attn");
            } finally {
              deps.busy(btn, false);
            }
            return;
          }
          if (btn.hasAttribute("data-mt-del") && state.draft && !state.draft.isNew && state.draft.id) {
            const r = state.draft;
            const ok = await deps.ask({
              title: tx("mt.delRuleAskTitle", { name: r.name || tx("mt.unnamedRule", null, "未命名规则") }, `删除规则「${r.name || "未命名规则"}」？`),
              text: tx("mt.delRuleAskText", null, "删除后该规则及其统计记录将被移除。"),
              ok: tx("mt.delRuleBtn", null, "删除规则"),
              warn: true,
            });
            if (!ok) return;
            deps.busy(btn);
            try {
              await deps.api(`/api/super/watches/${encodeURIComponent(r.id)}/delete`, { body: {} });
              state.draft = null;
              state.draftDirty = false;
              state.hits = [];
              state.hitsRuleID = "";
              state.hitsLoaded = false;
              deps.toast(tx("mt.ruleDeleted", null, "已删除规则"));
              await refresh({ resetDraft: true, refreshHits: true });
            } catch (err) {
              deps.toast(err.message, "attn");
            } finally {
              deps.busy(btn, false);
            }
          }
        });
      }
      if (!opts.skipFetch && (!sameHost || !state.loaded)) refresh();
    }

    return { bind, updateContext, refresh, draw, syncDraft: syncDraftFromDOM, state };
  }

  window.collieMsgTriggers = {
    ruleToDraft: (...a) => view().ruleToDraft(...a),
    draftToPayload: (...a) => view().draftToPayload(...a),
    validatePayload: (...a) => view().validatePayload(...a),
    scopeSummary: (...a) => view().scopeSummary(...a),
    renderStatsCard: (...a) => view().renderStatsCard(...a),
    renderRulesCard: (...a) => view().renderRulesCard(...a),
    renderLogsCard: (...a) => view().renderLogsCard(...a),
    renderAll: (...a) => view().renderAll(...a),
    createController,
  };
})();
