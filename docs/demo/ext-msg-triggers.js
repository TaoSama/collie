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
      hits: [],
      hitsLoading: false,
      loading: false,
    };
    let hostEl = null;
    let refreshSeq = 0;
    let hitsSeq = 0;

    function syncDraftFromDOM() {
      if (!hostEl || !state.draft) return;
      const nameEl = hostEl.querySelector('[data-mt-field="name"]');
      const filterEl = hostEl.querySelector('[data-mt-field="filter_prompt"]');
      const llmEl = hostEl.querySelector('[data-mt-field="llm_prompt"]');
      if (nameEl) state.draft.name = nameEl.value;
      if (filterEl) state.draft.filter_prompt = filterEl.value;
      if (llmEl) state.draft.llm_prompt = llmEl.value;
    }

    function draw() {
      if (!hostEl || !hostEl.isConnected) return;
      hostEl.innerHTML = view().renderAll(state);
    }

    async function loadHits(ruleID) {
      const seq = ++hitsSeq;
      if (!ruleID) {
        state.hits = [];
        state.hitsLoading = false;
        draw();
        return;
      }
      const verdict = state.logFilter;
      state.hitsLoading = true;
      draw();
      try {
        const res = await deps.api(`/api/super/watches/${encodeURIComponent(ruleID)}/hits?verdict=${encodeURIComponent(verdict)}&limit=50`);
        if (seq !== hitsSeq) return;
        if (state.draft && !state.draft.isNew && state.draft.id === ruleID) {
          state.hits = res.hits || [];
        }
      } catch (err) {
        if (seq !== hitsSeq) return;
        state.hits = [];
        deps.toast(err.message, "attn");
      } finally {
        if (seq === hitsSeq) {
          state.hitsLoading = false;
          draw();
        }
      }
    }

    async function refresh() {
      const seq = ++refreshSeq;
      const win = state.window;
      state.loading = true;
      draw();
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
        if (state.draft && !state.draft.isNew) {
          const found = state.rules.find((r) => r.id === state.draft.id);
          state.draft = found ? view().ruleToDraft(found, state.providers) : (state.rules[0] ? view().ruleToDraft(state.rules[0], state.providers) : null);
        } else if (!state.draft && state.rules.length) {
          state.draft = view().ruleToDraft(state.rules[0], state.providers);
        }
      } catch (err) {
        if (seq !== refreshSeq) return;
        deps.toast(err.message, "attn");
      } finally {
        if (seq === refreshSeq) {
          state.loading = false;
          draw();
          if (state.draft && !state.draft.isNew && state.draft.id) {
            loadHits(state.draft.id);
          }
        }
      }
    }

    function bind(el, ctx = {}, opts = {}) {
      if (!el) return;
      hostEl = el;
      state.feishuNoWrites = !!ctx.noWrites;
      state.groups = (ctx.groups || []).map((c) => ({ id: c.chat || c.id, name: c.name || c.chat || c.id }));
      draw();
      if (!el._mtWired) {
        el._mtWired = true;
        el.addEventListener("change", (e) => {
          const field = e.target.closest("[data-mt-field]");
          if (!field || !state.draft) return;
          const k = field.dataset.mtField;
          if (k === "provider_id") {
            syncDraftFromDOM();
            state.draft.provider_id = field.value;
            const p = state.providers.find((x) => x.id === field.value);
            if (p && !(p.models || []).includes(state.draft.model)) {
              state.draft.model = p.default_model || p.models?.[0] || "";
            }
            state.draft.showManualModel = false;
            draw();
          } else if (k === "model") {
            syncDraftFromDOM();
            if (field.value === "__manual") {
              state.draft.showManualModel = true;
              draw();
              el.querySelector("[data-mt-manual-model]")?.focus();
            } else {
              state.draft.showManualModel = false;
              state.draft.model = field.value;
              draw();
            }
          }
        });
        el.addEventListener("click", async (e) => {
          const btn = e.target.closest("button");
          if (!btn) return;
          if (btn.dataset.mtWin) {
            syncDraftFromDOM();
            state.window = btn.dataset.mtWin;
            refresh();
            return;
          }
          if (btn.dataset.mtLf) {
            state.logFilter = btn.dataset.mtLf;
            if (state.draft && !state.draft.isNew && state.draft.id) loadHits(state.draft.id);
            else draw();
            return;
          }
          if (btn.hasAttribute("data-mt-new")) {
            syncDraftFromDOM();
            state.draft = view().ruleToDraft(null, state.providers);
            state.hits = [];
            draw();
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
                draw();
                loadHits(found.id);
              }
            }
            return;
          }
          if (btn.hasAttribute("data-mt-toggle-enabled") && state.draft) {
            syncDraftFromDOM();
            state.draft.enabled = !state.draft.enabled;
            draw();
            return;
          }
          if (btn.dataset.mtScope && state.draft) {
            syncDraftFromDOM();
            const k = btn.dataset.mtScope;
            if (k === "dm" || k === "group" || k === "at_me") {
              state.draft.scopes[k] = !state.draft.scopes[k];
              draw();
            }
            return;
          }
          if (btn.dataset.mtChat && state.draft) {
            syncDraftFromDOM();
            const cid = btn.dataset.mtChat;
            const exists = state.draft.chats.includes(cid);
            state.draft.chats = exists ? state.draft.chats.filter((x) => x !== cid) : [...state.draft.chats, cid];
            draw();
            return;
          }
          if (btn.hasAttribute("data-mt-add-chat") && state.draft) {
            syncDraftFromDOM();
            const inp = el.querySelector("[data-mt-custom-chat]");
            const v = (inp?.value || "").trim();
            if (!v) return;
            if (!state.draft.chats.includes(v)) state.draft.chats.push(v);
            if (inp) inp.value = "";
            draw();
            return;
          }
          if (btn.hasAttribute("data-mt-apply-model") && state.draft) {
            syncDraftFromDOM();
            const inp = el.querySelector("[data-mt-manual-model]");
            const v = (inp?.value || "").trim();
            if (!v) return;
            state.draft.model = v;
            state.draft.showManualModel = false;
            draw();
            return;
          }
          if (btn.dataset.mtMode && state.draft) {
            syncDraftFromDOM();
            state.draft.reply_mode = btn.dataset.mtMode === "auto" ? "auto" : "approval";
            draw();
            return;
          }
          if (btn.hasAttribute("data-mt-toggle-footer") && state.draft) {
            syncDraftFromDOM();
            state.draft.include_ai_footer = state.draft.include_ai_footer === false;
            draw();
            return;
          }
          if (btn.hasAttribute("data-mt-toggle-writes")) {
            const nextNoWrites = !state.feishuNoWrites;
            deps.busy(btn);
            try {
              const ok = await deps.setNoWrites(nextNoWrites);
              if (ok !== false) {
                state.feishuNoWrites = nextNoWrites;
                draw();
              }
            } finally {
              deps.busy(btn, false);
            }
            return;
          }
          if (btn.hasAttribute("data-mt-save") && state.draft) {
            syncDraftFromDOM();
            const payload = view().draftToPayload(state.draft, state.channel);
            const validationErr = view().validatePayload(payload);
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
              deps.toast(tx("mt.ruleSaved", null, "规则已保存"));
              await refresh();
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
              state.hits = [];
              deps.toast(tx("mt.ruleDeleted", null, "已删除规则"));
              await refresh();
            } catch (err) {
              deps.toast(err.message, "attn");
            } finally {
              deps.busy(btn, false);
            }
          }
        });
      }
      if (!opts.skipFetch) refresh();
    }

    return { bind, refresh, draw, syncDraft: syncDraftFromDOM, state };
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
