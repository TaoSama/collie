// Small-model integration UI (接入 → 小模型接入): explicit-protocol provider
// CRUD, model discovery, manual model entry, and connectivity testing.
(() => {
  "use strict";
  const tx = (key, vars, zh) => globalThis.CollieI18n?.t(key, vars, zh)
    ?? (vars ? String(zh).replace(/\{(\w+)\}/g, (_, k) => (vars[k] ?? "")) : zh);
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

  const PROTOCOLS = [
    { value: "openai_chat", labelKey: "sm.protoOpenAIChat", labelZh: "OpenAI Chat Completions (/chat/completions)", shortKey: "sm.protoShortOpenAIChat", shortZh: "OpenAI Chat Completions" },
    { value: "openai_responses", labelKey: "sm.protoOpenAIResponses", labelZh: "OpenAI Responses (/responses)", shortKey: "sm.protoShortOpenAIResponses", shortZh: "OpenAI Responses" },
    { value: "anthropic_messages", labelKey: "sm.protoAnthropicMessages", labelZh: "Anthropic Messages (/messages)", shortKey: "sm.protoShortAnthropicMessages", shortZh: "Anthropic Messages" },
  ];

  function protoShort(proto) {
    const p = PROTOCOLS.find((x) => x.value === proto) || PROTOCOLS[0];
    return tx(p.shortKey, null, p.shortZh);
  }

  function makeDraftProvider(base) {
    if (base) {
      return {
        id: base.id || "",
        name: base.name || "",
        protocol: base.protocol || "openai_chat",
        base_url: base.base_url || "",
        models: [...(base.models || [])],
        default_model: base.default_model || (base.models?.[0] || ""),
        has_api_key: !!base.has_api_key,
        api_key: "",
        clear_api_key: false,
        isNew: false,
      };
    }
    return {
      id: "",
      name: tx("sm.newProviderDefault", null, "自定义提供方"),
      protocol: "openai_chat",
      base_url: "",
      models: [],
      default_model: "",
      has_api_key: false,
      api_key: "",
      clear_api_key: false,
      isNew: true,
    };
  }

  function renderPanel(state) {
    const providers = state.providers || [];
    const refCounts = state.refCounts || {};
    const draft = state.draft;
    const cardTitle = window.collieIcons?.title
      ? window.collieIcons.title("sparkles", esc(tx("sm.providersTitle", null, "模型提供方（显式协议，不做跨协议转换）")))
      : `<span class="h-t">${esc(tx("sm.providersTitle", null, "模型提供方（显式协议，不做跨协议转换）"))}</span>`;

    if (!providers.length && !draft) {
      return `<section class="card mt-root" data-sm-root>
        <div class="card-h">
          ${cardTitle}
          <button type="button" class="btn primary small" data-sm-new>${esc(tx("sm.newProvider", null, "+ 新增提供方"))}</button>
        </div>
        <div class="mt-empty">
          <div>${esc(tx("sm.emptyProviders", null, "尚未配置小模型提供方，点击上方「新增提供方」开始。"))}</div>
          <button type="button" class="btn primary small" data-sm-new>${esc(tx("sm.newProvider", null, "+ 新增提供方"))}</button>
        </div>
      </section>`;
    }

    const listHTML = providers.map((p) => {
      const sel = draft && !draft.isNew && draft.id === p.id;
      const refs = Number(refCounts[p.id] || 0);
      const pill = p.has_api_key
        ? `<span class="pill ok">${esc(tx("sm.statusReady", null, "可用"))}</span>`
        : `<span class="pill off">${esc(tx("sm.statusNoKey", null, "未设密钥"))}</span>`;
      return `<button type="button" class="mt-split-item${sel ? " sel" : ""}" data-sm-pick="${esc(p.id)}">
        <span class="mt-si-top"><span class="mt-si-title">${esc(p.name || p.id)}</span>${pill}</span>
        <span class="mt-si-sub"><span>${esc(protoShort(p.protocol))}</span> · <span class="mt-num">${esc(tx("sm.refCount", { n: refs }, `${refs} 条规则引用`))}</span></span>
      </button>`;
    }).join("") + (draft?.isNew ? `<button type="button" class="mt-split-item sel" data-sm-pick="__new">
        <span class="mt-si-top"><span class="mt-si-title">${esc(draft.name || tx("sm.newProviderDefault", null, "自定义提供方"))}</span><span class="pill info">${esc(tx("mt.badgeNew", null, "新建"))}</span></span>
        <span class="mt-si-sub"><span>${esc(protoShort(draft.protocol))}</span></span>
      </button>` : "");

    const d = draft || makeDraftProvider(providers[0]);
    const protoOpts = PROTOCOLS.map((p) => `<option value="${esc(p.value)}" ${p.value === d.protocol ? "selected" : ""}>${esc(tx(p.labelKey, null, p.labelZh))}</option>`).join("");
    const modelsHTML = (d.models || []).length
      ? d.models.map((m) => {
        const isDef = m === d.default_model;
        return `<span class="mt-model-chip">
          <button type="button" class="mt-model-pick" data-sm-def-model="${esc(m)}">${esc(m)}${isDef ? ` <span class="mt-tag ok">${esc(tx("sm.defaultTag", null, "默认"))}</span>` : ""}</button>
          <button type="button" class="mt-model-rm" data-sm-rm-model="${esc(m)}" aria-label="${esc(tx("sm.removeModelAria", { model: m }, `移除模型 ${m}`))}">×</button>
        </span>`;
      }).join("")
      : `<span class="mt-step-hint">${esc(tx("sm.noModels", null, "暂无模型，可点击拉取或手动添加"))}</span>`;

    const testBox = state.testResult
      ? `<div class="mt-test-status ${state.testResult.ok ? "ok" : "bad"}" role="status">${esc(state.testResult.text)}</div>`
      : "";

    const keyPh = d.has_api_key && !d.clear_api_key
      ? tx("sm.keySavedPh", null, "已保存 · 留空保持不变")
      : tx("sm.keyUnsetPh", null, "输入 API Key（保存后永不回显）");

    return `<section class="card mt-root" data-sm-root>
      <div class="card-h">
        ${cardTitle}
        <button type="button" class="btn primary small" data-sm-new>${esc(tx("sm.newProvider", null, "+ 新增提供方"))}</button>
      </div>
      <div class="mt-split-grid">
        <div class="mt-split-list">${listHTML}</div>
        <div class="mt-split-editor">
          <div class="mt-ed-head">
            <div class="mt-ed-title">${esc(d.name || tx("sm.newProviderDefault", null, "自定义提供方"))}</div>
            <span class="mt-tag info">${esc(protoShort(d.protocol))}</span>
          </div>
          <div class="mt-grid-2">
            <label class="mt-field">
              <span>${esc(tx("sm.nameLabel", null, "提供方名称"))}</span>
              <input data-sm-field="name" value="${esc(d.name)}" placeholder="${esc(tx("sm.namePh", null, "例如：轻量模型网关"))}">
            </label>
            <label class="mt-field">
              <span>${esc(tx("sm.protoLabel", null, "协议类型（显式选择，不转换）"))}</span>
              <select data-sm-field="protocol">${protoOpts}</select>
            </label>
          </div>
          <div class="mt-grid-2">
            <label class="mt-field">
              <span>${esc(tx("sm.urlLabel", null, "Base URL"))}</span>
              <input class="mono" type="url" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" data-sm-field="base_url" value="${esc(d.base_url)}" placeholder="${esc(tx("sm.urlPh", null, "https://api.example.invalid/v1"))}">
            </label>
            <label class="mt-field">
              <span>${esc(tx("sm.keyLabel", null, "API Key（存 Hub 本地 0600 文件）"))}</span>
              <div class="mt-inline-row">
                <input type="password" autocomplete="new-password" data-sm-field="api_key" value="${esc(d.api_key || "")}" placeholder="${esc(keyPh)}">
                ${d.has_api_key && !d.clear_api_key ? `<button type="button" class="btn small ghost" data-sm-clear-key>${esc(tx("sm.clearKey", null, "清除密钥"))}</button>` : ""}
              </div>
            </label>
          </div>
          <div class="mt-step">
            <div class="mt-step-title">
              <span>${esc(tx("sm.modelsTitle", null, "可用模型列表"))}</span>
              <button type="button" class="btn small ghost" data-sm-fetch-models>${esc(tx("sm.fetchModels", null, "从 GET /v1/models 拉取"))}</button>
            </div>
            <div class="mt-chip-list">${modelsHTML}</div>
            <div class="mt-inline-row">
              <input class="mono" data-sm-add-model-input autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="${esc(tx("sm.addModelPh", null, "手动补充模型名，例如 gpt-luna-mini"))}">
              <button type="button" class="btn small" data-sm-add-model>${esc(tx("sm.addModelBtn", null, "添加模型"))}</button>
            </div>
          </div>
          <div class="mt-safety-note">
            <span>${esc(tx("sm.safetyNote", null, "安全约束：API Key 仅存于 Hub 本地 0600 私有文件，永不回显也不落日志；删除被规则引用的提供方时显式标为「未绑定」，绝不静默切换网关。"))}</span>
          </div>
          ${testBox}
          <div class="mt-actions">
            <button type="button" class="btn primary small" data-sm-save>${esc(tx("sm.saveBtn", null, "保存提供方"))}</button>
            <button type="button" class="btn small" data-sm-test>${esc(tx("sm.testBtn", null, "连通测试"))}</button>
            ${!d.isNew && d.id ? `<button type="button" class="btn small danger" data-sm-del>${esc(tx("sm.delBtn", null, "删除提供方"))}</button>` : ""}
          </div>
        </div>
      </div>
    </section>`;
  }

  function createController(deps) {
    const state = {
      loaded: false,
      loading: false,
      providers: [],
      refCounts: {},
      draft: null,
      testResult: null,
    };
    let hostEl = null;

    function syncDraftFromDOM() {
      if (!hostEl || !state.draft) return;
      const nameEl = hostEl.querySelector('[data-sm-field="name"]');
      const protoEl = hostEl.querySelector('[data-sm-field="protocol"]');
      const urlEl = hostEl.querySelector('[data-sm-field="base_url"]');
      const keyEl = hostEl.querySelector('[data-sm-field="api_key"]');
      if (nameEl) state.draft.name = nameEl.value;
      if (protoEl) state.draft.protocol = protoEl.value;
      if (urlEl) state.draft.base_url = urlEl.value;
      if (keyEl) state.draft.api_key = keyEl.value;
    }

    function draw() {
      if (!hostEl || !hostEl.isConnected) return;
      const html = renderPanel(state);
      if (hostEl._smHtml === html) return;
      hostEl._smHtml = html;
      hostEl.innerHTML = html;
    }

    async function refresh(force = false) {
      if (state.loading) return;
      if (state.loaded && !force) {
        draw();
        return;
      }
      state.loading = true;
      try {
        const res = await deps.api("/api/ext/small-model/providers");
        state.providers = res.providers || [];
        state.refCounts = res.ref_counts || {};
        state.loaded = true;
        if (state.draft && !state.draft.isNew) {
          const found = state.providers.find((p) => p.id === state.draft.id);
          state.draft = found ? makeDraftProvider(found) : (state.providers[0] ? makeDraftProvider(state.providers[0]) : null);
        } else if (!state.draft && state.providers.length) {
          state.draft = makeDraftProvider(state.providers[0]);
        }
      } catch (err) {
        deps.toast(err.message, "attn");
      } finally {
        state.loading = false;
        draw();
      }
    }

    function bind(el, opts = {}) {
      if (!el) return;
      const sameHost = hostEl === el;
      hostEl = el;
      if (!sameHost) delete hostEl._smHtml;
      draw();
      if (!el._smWired) {
        el._smWired = true;
        el.addEventListener("change", (e) => {
          const field = e.target.closest("[data-sm-field]");
          if (field && state.draft) {
            state.draft[field.dataset.smField] = field.value;
            if (field.dataset.smField === "protocol") {
              state.testResult = null;
              draw();
            }
          }
        });
        el.addEventListener("click", async (e) => {
          const btn = e.target.closest("button");
          if (!btn) return;
          if (btn.hasAttribute("data-sm-new")) {
            syncDraftFromDOM();
            state.draft = makeDraftProvider(null);
            state.testResult = null;
            draw();
            el.querySelector('[data-sm-field="name"]')?.focus();
            return;
          }
          if (btn.dataset.smPick) {
            syncDraftFromDOM();
            const pid = btn.dataset.smPick;
            if (pid !== "__new") {
              const found = state.providers.find((p) => p.id === pid);
              if (found) {
                state.draft = makeDraftProvider(found);
                state.testResult = null;
                draw();
              }
            }
            return;
          }
          if (btn.hasAttribute("data-sm-clear-key") && state.draft) {
            syncDraftFromDOM();
            state.draft.clear_api_key = true;
            state.draft.api_key = "";
            draw();
            return;
          }
          if (btn.dataset.smDefModel && state.draft) {
            syncDraftFromDOM();
            state.draft.default_model = btn.dataset.smDefModel;
            draw();
            return;
          }
          if (btn.dataset.smRmModel && state.draft) {
            syncDraftFromDOM();
            const m = btn.dataset.smRmModel;
            state.draft.models = (state.draft.models || []).filter((x) => x !== m);
            if (state.draft.default_model === m) state.draft.default_model = state.draft.models[0] || "";
            draw();
            return;
          }
          if (btn.hasAttribute("data-sm-add-model") && state.draft) {
            syncDraftFromDOM();
            const inp = el.querySelector("[data-sm-add-model-input]");
            const m = (inp?.value || "").trim();
            if (!m) return;
            if (!state.draft.models.includes(m)) state.draft.models.push(m);
            if (!state.draft.default_model) state.draft.default_model = m;
            if (inp) inp.value = "";
            draw();
            return;
          }
          if (btn.hasAttribute("data-sm-fetch-models") && state.draft) {
            syncDraftFromDOM();
            deps.busy(btn, true, tx("sm.fetchingModels", null, "拉取中…"));
            try {
              const res = await deps.api("/api/ext/small-model/fetch-models", {
                body: {
                  provider_id: state.draft.isNew ? "" : state.draft.id,
                  protocol: state.draft.protocol,
                  base_url: state.draft.base_url,
                  api_key: state.draft.api_key,
                },
              });
              const fetched = res.models || [];
              if (!fetched.length) {
                deps.toast(tx("sm.fetchModelsEmpty", null, "接口返回空模型列表，可手动添加"), "attn");
              } else {
                for (const m of fetched) {
                  if (!state.draft.models.includes(m)) state.draft.models.push(m);
                }
                if (!state.draft.default_model) state.draft.default_model = state.draft.models[0] || "";
                deps.toast(tx("sm.fetchModelsDone", { n: fetched.length }, `已拉取 ${fetched.length} 个模型`));
              }
              draw();
            } catch (err) {
              deps.toast(err.message, "attn");
            } finally {
              deps.busy(btn, false);
            }
            return;
          }
          if (btn.hasAttribute("data-sm-test") && state.draft) {
            syncDraftFromDOM();
            deps.busy(btn, true, tx("sm.testing", null, "测试中…"));
            try {
              const model = state.draft.default_model || state.draft.models?.[0] || "";
              const res = await deps.api("/api/ext/small-model/test", {
                body: {
                  provider_id: state.draft.isNew ? "" : state.draft.id,
                  protocol: state.draft.protocol,
                  base_url: state.draft.base_url,
                  model,
                  api_key: state.draft.api_key,
                },
              });
              if (res.ok) {
                const replyPart = res.reply ? ` · ${res.reply}` : "";
                state.testResult = { ok: true, text: tx("sm.testOk", { ms: res.latency_ms ?? 0, reply: replyPart }, `连通成功 · ${res.latency_ms ?? 0}ms${replyPart}`) };
              } else {
                state.testResult = { ok: false, text: tx("sm.testFail", { err: res.error || "error" }, `连通失败：${res.error || "error"}`) };
              }
              draw();
            } catch (err) {
              state.testResult = { ok: false, text: tx("sm.testFail", { err: err.message }, `连通失败：${err.message}`) };
              draw();
            } finally {
              deps.busy(btn, false);
            }
            return;
          }
          if (btn.hasAttribute("data-sm-save") && state.draft) {
            syncDraftFromDOM();
            deps.busy(btn);
            try {
              const res = await deps.api("/api/ext/small-model/providers", {
                body: {
                  id: state.draft.isNew ? "" : state.draft.id,
                  name: state.draft.name,
                  protocol: state.draft.protocol,
                  base_url: state.draft.base_url,
                  models: state.draft.models,
                  default_model: state.draft.default_model,
                  api_key: state.draft.api_key,
                  clear_api_key: state.draft.clear_api_key,
                },
              });
              state.providers = res.providers || [];
              state.refCounts = res.ref_counts || {};
              state.draft = makeDraftProvider(res.provider);
              state.testResult = null;
              deps.toast(tx("sm.savedToast", null, "提供方已保存"));
              deps.onChange?.();
              draw();
            } catch (err) {
              deps.toast(err.message, "attn");
            } finally {
              deps.busy(btn, false);
            }
            return;
          }
          if (btn.hasAttribute("data-sm-del") && state.draft && !state.draft.isNew && state.draft.id) {
            const p = state.draft;
            const refs = Number(state.refCounts[p.id] || 0);
            const ok = await deps.ask({
              title: tx("sm.delAskTitle", { name: p.name || p.id }, `删除提供方「${p.name || p.id}」？`),
              text: refs > 0
                ? tx("sm.delAskTextRefs", { n: refs }, `当前有 ${refs} 条消息触发规则引用此提供方。删除后这些规则将显式标为「未绑定」并暂停判别，不会静默切换其他网关。`)
                : tx("sm.delAskText", null, "将删除该提供方及其本地密钥。"),
              ok: tx("sm.delBtn", null, "删除提供方"),
              warn: true,
            });
            if (!ok) return;
            deps.busy(btn);
            try {
              const res = await deps.api(`/api/ext/small-model/providers/${encodeURIComponent(p.id)}/delete`, { body: {} });
              state.providers = res.providers || [];
              state.refCounts = res.ref_counts || {};
              state.draft = state.providers[0] ? makeDraftProvider(state.providers[0]) : null;
              state.testResult = null;
              deps.toast(res.affected_rules > 0
                ? tx("sm.deletedRefsToast", { n: res.affected_rules }, `已删除提供方：${res.affected_rules} 条引用规则已标为未绑定`)
                : tx("sm.deletedToast", null, "已删除提供方"));
              deps.onChange?.();
              draw();
            } catch (err) {
              deps.toast(err.message, "attn");
            } finally {
              deps.busy(btn, false);
            }
          }
        });
      }
      if (!opts.skipFetch && (!sameHost || !state.loaded)) refresh(!state.loaded);
    }

    return { bind, refresh, draw, syncDraft: syncDraftFromDOM, state };
  }

  window.collieSmallModel = { PROTOCOLS, protoShort, makeDraftProvider, renderPanel, createController };
})();
