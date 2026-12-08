// Minimal message trigger rules + 4-metric stats UI (接入 → 飞书, v7).
(() => {
  "use strict";
  const tx = (key, vars, zh) => globalThis.CollieI18n?.t(key, vars, zh)
    ?? (vars ? String(zh).replace(/\{(\w+)\}/g, (_, k) => (vars[k] ?? "")) : zh);
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

  function cardTitle(icon, text) {
    return window.collieIcons?.title ? window.collieIcons.title(icon, esc(text)) : `<span class="h-t">${esc(text)}</span>`;
  }

  function protoShort(proto) {
    return window.collieSmallModel?.protoShort ? window.collieSmallModel.protoShort(proto) : (proto || "");
  }

  function formatHitTime(ms) {
    const n = Number(ms || 0);
    if (!n) return "—";
    const d = new Date(n);
    const now = new Date();
    const hh = String(d.getHours()).padStart(2, "0");
    const mm = String(d.getMinutes()).padStart(2, "0");
    if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) {
      return `${hh}:${mm}`;
    }
    return `${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`;
  }

  function ruleToDraft(rule, providers = []) {
    if (!rule) {
      const first = providers[0];
      return {
        id: "",
        isNew: true,
        name: "",
        enabled: true,
        scopes: { dm: true, group: false, doc: false, at_me: false },
        chats: [],
        provider_id: first ? first.id : "",
        model: first ? (first.default_model || first.models?.[0] || "") : "",
        filter_prompt: "",
        llm_prompt: "",
        reply_mode: "approval",
        include_ai_footer: true,
        showManualModel: false,
      };
    }
    const f = rule.filter || {};
    const scopesArr = Array.isArray(f.scopes) && f.scopes.length
      ? f.scopes
      : (f.scope === "dm" ? ["dm"] : f.scope === "group" ? ["group"] : f.scope === "doc" ? ["doc"] : []);
    const sem = rule.semantic || {};
    return {
      id: rule.id || "",
      isNew: false,
      name: rule.name || "",
      enabled: rule.enabled !== false,
      scopes: {
        dm: scopesArr.includes("dm"),
        group: scopesArr.includes("group"),
        doc: scopesArr.includes("doc"),
        at_me: !!f.at_me,
      },
      chats: [...(f.chats || [])],
      provider_id: sem.provider_id || "",
      model: sem.model || "",
      filter_prompt: sem.filter_prompt || "",
      llm_prompt: sem.llm_prompt || "",
      reply_mode: sem.reply_mode === "auto" ? "auto" : "approval",
      include_ai_footer: sem.include_ai_footer !== false,
      showManualModel: false,
    };
  }

  function draftToPayload(draft, channel = "larkx") {
    const scopes = [];
    if (draft.scopes?.dm) scopes.push("dm");
    if (draft.scopes?.group) scopes.push("group");
    if (draft.scopes?.doc) scopes.push("doc");
    return {
      kind: "rule",
      name: String(draft.name || "").trim(),
      enabled: !!draft.enabled,
      action: "semantic",
      filter: {
        channel,
        scopes,
        chats: draft.scopes?.group ? [...(draft.chats || [])] : [],
        at_me: !!draft.scopes?.at_me,
      },
      semantic: {
        provider_id: String(draft.provider_id || "").trim(),
        model: String(draft.model || "").trim(),
        filter_prompt: String(draft.filter_prompt || "").trim(),
        llm_prompt: String(draft.llm_prompt || "").trim(),
        reply_mode: draft.reply_mode === "auto" ? "auto" : "approval",
        include_ai_footer: draft.include_ai_footer !== false,
      },
    };
  }

  function scopeSummary(rule) {
    const f = rule?.filter || {};
    const scopes = Array.isArray(f.scopes) && f.scopes.length
      ? f.scopes
      : (f.scope ? [f.scope] : []);
    const parts = [];
    if (scopes.includes("dm")) parts.push(tx("mt.scopeDm", null, "私聊"));
    if (scopes.includes("group")) parts.push(tx("mt.scopeGroupsCount", { n: (f.chats || []).length }, `${(f.chats || []).length}个群`));
    if (scopes.includes("doc")) parts.push(tx("mt.scopeDoc", null, "文档评论"));
    if (f.at_me) parts.push(tx("mt.scopeAtOnly", null, "仅 @我"));
    return parts.join(" · ") || tx("mt.scopeNone", null, "未选范围");
  }

  function renderStatsCard(state) {
    const tot = state.totalStats || { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 };
    const consumed = Number(tot.consumed || 0);
    const matched = Number(tot.matched || 0);
    const autoReplied = Number(tot.auto_replied || 0);
    const manualReplied = Number(tot.manual_replied || 0);
    const skipped = Math.max(0, consumed - matched);
    const savedPct = consumed > 0 ? Number(tot.saved_pct ?? ((1 - matched / consumed) * 100)) : 0;
    const savedStr = consumed > 0 ? savedPct.toFixed(1) : "0";
    const barW = consumed > 0 ? Math.max(4, Math.min(100, savedPct)) : 0;
    const win = state.window || "7d";

    return `<section class="card mt-root" data-mt-stats>
      <div class="card-h">
        ${cardTitle("trending-up", tx("mt.statsTitle", null, "消息过滤与回复统计"))}
        <div class="mt-card-head-tools">
          <div class="mt-seg" role="tablist" aria-label="${esc(tx("mt.winAria", null, "统计时间范围"))}">
            <button type="button" role="tab" aria-selected="${win === "today"}" class="${win === "today" ? "on" : ""}" data-mt-win="today">${esc(tx("mt.winToday", null, "今日"))}</button>
            <button type="button" role="tab" aria-selected="${win === "7d"}" class="${win === "7d" ? "on" : ""}" data-mt-win="7d">${esc(tx("mt.win7d", null, "近 7 天"))}</button>
            <button type="button" role="tab" aria-selected="${win === "all"}" class="${win === "all" ? "on" : ""}" data-mt-win="all">${esc(tx("mt.winAll", null, "累计"))}</button>
          </div>
        </div>
      </div>
      <div class="mt-kpi-grid">
        <div class="mt-kpi">
          <div class="mt-kpi-label"><span>${esc(tx("mt.kpiConsumed", null, "消费消息数"))}</span><span class="mt-tag">${esc(tx("mt.kpiConsumedTag", null, "小模型扫描"))}</span></div>
          <div class="mt-kpi-val mt-num" data-mt-kpi="consumed">${consumed}</div>
          <div class="mt-kpi-sub">${esc(tx("mt.kpiConsumedSub", null, "进入规则范围的实时消息总条数"))}</div>
        </div>
        <div class="mt-kpi">
          <div class="mt-kpi-label"><span>${esc(tx("mt.kpiHit", null, "命中数"))}</span><span class="mt-tag ok mt-num" data-mt-kpi="saved">${esc(tx("mt.kpiSavedTag", { pct: savedStr }, `省 ${savedStr}% 噪音`))}</span></div>
          <div class="mt-kpi-val tone-info mt-num" data-mt-kpi="matched">${matched}</div>
          <div class="mt-kpi-sub mt-num">${esc(tx("mt.kpiHitSub", { skip: skipped, hit: matched }, `拦截 ${skipped} 条噪音 · 仅 ${matched} 条唤醒`))}</div>
          <div class="mt-kpi-bar"><i style="width:${barW}%"></i></div>
        </div>
        <div class="mt-kpi">
          <div class="mt-kpi-label"><span>${esc(tx("mt.kpiAuto", null, "自动回复数"))}</span><span class="mt-tag ok">${esc(tx("mt.kpiAutoTag", null, "直发"))}</span></div>
          <div class="mt-kpi-val tone-ok mt-num" data-mt-kpi="auto_replied">${autoReplied}</div>
          <div class="mt-kpi-sub">${esc(tx("mt.kpiAutoSub", null, "允许自动回复规则直接发出的条数"))}</div>
        </div>
        <div class="mt-kpi">
          <div class="mt-kpi-label"><span>${esc(tx("mt.kpiManual", null, "人工审批回复数"))}</span><span class="mt-tag attn">${esc(tx("mt.kpiManualTag", null, "确认后发"))}</span></div>
          <div class="mt-kpi-val tone-attn mt-num" data-mt-kpi="manual_replied">${manualReplied}</div>
          <div class="mt-kpi-sub">${esc(tx("mt.kpiManualSub", null, "Collie 起草并经本人确认发出的条数"))}</div>
        </div>
      </div>
    </section>`;
  }

  function renderRulesCard(state) {
    const rules = state.rules || [];
    const stats = state.stats || {};
    const providers = state.providers || [];
    const smEnabled = !!state.smEnabled;
    const allowWrite = !state.feishuNoWrites;
    const draft = state.draft;
    const groups = state.groups || [];
    const findProv = (id) => providers.find((p) => p.id === id) || null;

    if (!rules.length && !draft) {
      return `<section class="card mt-root" data-mt-rules>
        <div class="card-h">
          ${cardTitle("filter", tx("mt.rulesTitle", null, "消息过滤规则（小模型判别 + 大模型提示词）"))}
          <div class="mt-card-head-tools">
            <a class="btn small ghost" href="#/auto/hooks/ext/small-model">${esc(tx("mt.manageSm", null, "管理小模型"))}</a>
            <button type="button" class="btn small primary" data-mt-new>${esc(tx("mt.newRule", null, "+ 新建规则"))}</button>
          </div>
        </div>
        <div class="mt-empty">
          <div>${esc(tx("mt.emptyRules", null, "尚未配置消息过滤规则。点击「新建规则」用小模型低成本过滤噪音，命中后再唤醒 Collie。"))}</div>
          <button type="button" class="btn small primary" data-mt-new>${esc(tx("mt.newRule", null, "+ 新建规则"))}</button>
        </div>
      </section>`;
    }

    const listHTML = rules.map((r) => {
      const sel = draft && !draft.isNew && draft.id === r.id;
      const sem = r.semantic || {};
      const prov = findProv(sem.provider_id);
      const st = stats[r.id] || { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0 };
      const pill = !prov
        ? `<span class="pill bad">${esc(tx("mt.pillUnbound", null, "未绑定"))}</span>`
        : (!smEnabled
          ? `<span class="pill attn">${esc(tx("mt.pillSmOff", null, "模型关闭"))}</span>`
          : `<span class="pill ${r.enabled ? "ok" : "off"}">${esc(r.enabled ? tx("mt.pillEnabled", null, "启用") : tx("mt.pillPaused", null, "暂停"))}</span>`);
      const modeTag = sem.reply_mode === "auto"
        ? `<span class="mt-tag ok">${esc(tx("mt.modeAutoShort", null, "自动回复"))}</span>`
        : `<span class="mt-tag attn">${esc(tx("mt.modeApprovalShort", null, "人工审批"))}</span>`;
      const footerTag = sem.include_ai_footer === false
        ? `<span class="mt-tag">${esc(tx("mt.noFooterTag", null, "无 AI 尾标"))}</span>`
        : "";
      return `<button type="button" class="mt-split-item${sel ? " sel" : ""}" data-mt-pick="${esc(r.id)}">
        <span class="mt-si-top"><span class="mt-si-title">${esc(r.name || tx("mt.unnamedRule", null, "未命名规则"))}</span>${pill}</span>
        <span class="mt-si-sub">${modeTag}${footerTag}<span>${esc(scopeSummary(r))}</span></span>
        <span class="mt-si-metrics mt-num">
          <span class="mt-si-m"><b>${Number(st.consumed || 0)}</b><span>${esc(tx("mt.miniConsumed", null, "消费"))}</span></span>
          <span class="mt-si-m"><b class="mt-tone-info">${Number(st.matched || 0)}</b><span>${esc(tx("mt.miniHit", null, "命中"))}</span></span>
          <span class="mt-si-m"><b class="mt-tone-ok">${Number(st.auto_replied || 0)}</b><span>${esc(tx("mt.miniAuto", null, "自动"))}</span></span>
          <span class="mt-si-m"><b class="mt-tone-attn">${Number(st.manual_replied || 0)}</b><span>${esc(tx("mt.miniManual", null, "审批"))}</span></span>
        </span>
      </button>`;
    }).join("") + (draft?.isNew ? `<button type="button" class="mt-split-item sel" data-mt-pick="__new">
      <span class="mt-si-top"><span class="mt-si-title">${esc(draft.name || tx("mt.unnamedRule", null, "未命名规则"))}</span><span class="pill info">${esc(tx("mt.badgeNew", null, "新建"))}</span></span>
      <span class="mt-si-sub"><span class="mt-tag ${draft.reply_mode === "auto" ? "ok" : "attn"}">${esc(draft.reply_mode === "auto" ? tx("mt.modeAutoShort", null, "自动回复") : tx("mt.modeApprovalShort", null, "人工审批"))}</span></span>
    </button>` : "");

    const d = draft || ruleToDraft(rules[0], providers);
    const prov = findProv(d.provider_id);
    const warnText = !smEnabled
      ? tx("mt.warnSmOff", null, "「小模型接入」总开关已关闭：所有规则暂停小模型判别，不会唤醒大模型。")
      : (!prov ? tx("mt.warnUnbound", null, "该规则绑定的小模型提供方已被删除或未选择（未绑定），Collie 不会静默切换其他网关，请重新选择提供方。") : "");

    // Group options: real Feishu group conversations + any custom chat IDs already selected on the rule
    const groupItems = [...groups];
    for (const cid of d.chats || []) {
      if (!groupItems.some((g) => g.id === cid || g.name === cid)) {
        groupItems.push({ id: cid, name: cid });
      }
    }
    const groupChipsHTML = groupItems.length
      ? groupItems.map((g) => {
        const on = (d.chats || []).includes(g.id) || (g.name && (d.chats || []).includes(g.name));
        return `<button type="button" class="mt-pick-chip${on ? " soft-on" : ""}" data-mt-chat="${esc(g.id)}">${on ? "✓ " : ""}${esc(g.name || g.id)}</button>`;
      }).join("")
      : `<span class="mt-step-hint">${esc(tx("mt.groupsEmptyHint", null, "收件箱中暂无飞书群聊，可先在下方手动输入群 ID 或群名。"))}</span>`;

    // Provider & model selects
    const provOpts = [];
    if (!providers.length) {
      provOpts.push(`<option value="" selected>${esc(tx("mt.providerNoneOpt", null, "请先配置小模型提供方"))}</option>`);
    } else {
      if (!prov) provOpts.push(`<option value="" selected>${esc(tx("mt.providerUnboundOpt", null, "⚠ 未绑定提供方"))}</option>`);
      for (const p of providers) {
        provOpts.push(`<option value="${esc(p.id)}" ${p.id === d.provider_id ? "selected" : ""}>${esc(p.name)}（${esc(protoShort(p.protocol))}）</option>`);
      }
    }
    const models = prov ? [...(prov.models || [])] : [];
    if (d.model && !models.includes(d.model)) models.push(d.model);
    const modelOpts = models.map((m) => `<option value="${esc(m)}" ${m === d.model ? "selected" : ""}>${esc(m)}</option>`).join("")
      + `<option value="__manual" ${d.showManualModel ? "selected" : ""}>${esc(tx("mt.modelManualOpt", null, "+ 手动输入模型名…"))}</option>`;

    return `<section class="card mt-root" data-mt-rules>
      <div class="card-h">
        ${cardTitle("filter", tx("mt.rulesTitle", null, "消息过滤规则（小模型判别 + 大模型提示词）"))}
        <div class="mt-card-head-tools">
          <a class="btn small ghost" href="#/auto/hooks/ext/small-model">${esc(tx("mt.manageSm", null, "管理小模型"))}</a>
          <button type="button" class="btn small primary" data-mt-new>${esc(tx("mt.newRule", null, "+ 新建规则"))}</button>
        </div>
      </div>
      <div class="mt-split-grid">
        <div class="mt-split-list">${listHTML}</div>
        <div class="mt-split-editor">
          <div class="mt-ed-head">
            <div class="mt-ed-title">${esc(d.name || tx("mt.unnamedRule", null, "未命名规则"))}</div>
            <div class="mt-ed-head-right">
              <span class="pill ${d.enabled ? "ok" : "off"}">${esc(d.enabled ? tx("mt.pillEnabledFull", null, "已启用") : tx("mt.pillPausedFull", null, "已暂停"))}</span>
              <button type="button" class="mt-switch-hit" data-mt-toggle-enabled role="switch" aria-checked="${d.enabled}" aria-label="${esc(tx("mt.ruleSwitchAria", null, "启用或暂停当前规则"))}"><span class="mt-switch-track"></span></button>
            </div>
          </div>

          ${warnText ? `<div class="mt-warn-box" role="alert">${esc(warnText)}</div>` : ""}

          <div class="mt-step">
            <div class="mt-step-title">
              <span><span class="mt-step-num">1</span>${esc(tx("mt.step1Title", null, "规则名称与作用会话范围"))}</span>
              <span class="mt-step-hint">${esc(tx("mt.step1Hint", null, "未选中的群与会话零扫描、零调用"))}</span>
            </div>
            <label class="mt-field">
              <span>${esc(tx("mt.ruleNameLabel", null, "规则名称"))}</span>
              <input data-mt-field="name" value="${esc(d.name)}" placeholder="${esc(tx("mt.ruleNamePh", null, "例如：群聊咨询过滤"))}">
            </label>
            <div class="mt-chip-list">
              <button type="button" class="mt-pick-chip${d.scopes.dm ? " on" : ""}" data-mt-scope="dm">${esc(tx("mt.scopeDm", null, "私聊"))}</button>
              <button type="button" class="mt-pick-chip${d.scopes.group ? " on" : ""}" data-mt-scope="group">${esc(tx("mt.scopeGroups", null, "指定群聊"))}</button>
              <button type="button" class="mt-pick-chip${d.scopes.doc ? " on" : ""}" data-mt-scope="doc">${esc(tx("mt.scopeDoc", null, "文档评论"))}</button>
              <button type="button" class="mt-pick-chip${d.scopes.at_me ? " on" : ""}" data-mt-scope="at_me">${esc(tx("mt.scopeAtOnly", null, "仅 @我"))}</button>
            </div>
            <div ${d.scopes.group ? "" : "hidden"}>
              <div class="mt-step-hint" style="margin-bottom:6px">${esc(tx("mt.groupsPickHint", null, "选择监听的群聊（仅选中的群进入判别）："))}</div>
              <div class="mt-chip-list">${groupChipsHTML}</div>
              <div class="mt-inline-row" style="margin-top:8px">
                <input data-mt-custom-chat placeholder="${esc(tx("mt.customGroupPh", null, "手动添加群 ID 或群名"))}">
                <button type="button" class="btn small" data-mt-add-chat>${esc(tx("mt.customGroupAdd", null, "添加"))}</button>
              </div>
            </div>
          </div>

          <div class="mt-step">
            <div class="mt-step-title">
              <span><span class="mt-step-num">2</span>${esc(tx("mt.step2Title", null, "小模型判别提示词"))}</span>
              <span class="mt-step-hint">${esc(tx("mt.step2Hint", null, "只做轻量过滤，未命中直接跳过，省去大模型调用"))}</span>
            </div>
            <div class="mt-grid-2">
              <label class="mt-field"><span>${esc(tx("mt.providerLabel", null, "小模型提供方"))}</span><select data-mt-field="provider_id">${provOpts.join("")}</select></label>
              <label class="mt-field"><span>${esc(tx("mt.modelLabel", null, "判别模型"))}</span><select data-mt-field="model">${modelOpts}</select></label>
            </div>
            <div class="mt-inline-row" ${d.showManualModel ? "" : "hidden"}>
              <input class="mono" data-mt-manual-model placeholder="${esc(tx("mt.modelManualPh", null, "手动输入模型名，例如 gpt-luna-mini"))}">
              <button type="button" class="btn small" data-mt-apply-model>${esc(tx("mt.applyBtn", null, "应用"))}</button>
            </div>
            <label class="mt-field">
              <span>${esc(tx("mt.filterPromptLabel", null, "判别说明（自然语言）"))}</span>
              <textarea data-mt-field="filter_prompt" rows="3" placeholder="${esc(tx("mt.filterPromptPh", null, "告诉小模型哪些消息值得叫醒 Collie，其余一律跳过…"))}">${esc(d.filter_prompt)}</textarea>
            </label>
          </div>

          <div class="mt-step">
            <div class="mt-step-title">
              <span><span class="mt-step-num">3</span>${esc(tx("mt.step3Title", null, "大模型提示词（命中后直接交给 Collie 执行）"))}</span>
            </div>
            <div class="mt-prompt-tip">
              <span>${esc(tx("mt.step3TipBefore", null, "可直接写自然语言步骤或读取本地文件，如"))}</span>
              <span class="mt-code-pill">memory/notes/guide.md</span>
              <span>${esc(tx("mt.step3TipAfter", null, "— 命中后连同消息上下文一起交给 Collie 执行"))}</span>
            </div>
            <label class="mt-field">
              <textarea class="mt-prompt-llm" data-mt-field="llm_prompt" rows="5" placeholder="${esc(tx("mt.llmPromptPh", null, "例如：先读取 memory/notes/guide.md，按最新规则整理答复并核对注意事项…"))}">${esc(d.llm_prompt)}</textarea>
            </label>
          </div>

          <div class="mt-step">
            <div class="mt-step-title">
              <span><span class="mt-step-num">4</span>${esc(tx("mt.step4Title", null, "回复策略"))}</span>
              <span class="mt-step-hint">${esc(tx("mt.step4Hint", null, "二选一，受飞书安全边界约束"))}</span>
            </div>
            <div class="mt-mode-grid">
              <button type="button" class="mt-mode-card${d.reply_mode === "approval" ? " on" : ""}" data-mt-mode="approval">
                <span class="mt-mode-top"><span>${esc(tx("mt.modeApprovalTitle", null, "人工审批回复"))}</span><span class="mt-tag attn">${esc(tx("mt.modeApprovalBadge", null, "推荐"))}</span></span>
                <span class="mt-mode-desc">${esc(tx("mt.modeApprovalDesc", null, "Collie 执行大模型提示词并起草回复，进收件箱 / 提醒卡等你点确认后再发出。"))}</span>
              </button>
              <button type="button" class="mt-mode-card${d.reply_mode === "auto" ? " on" : ""}" data-mt-mode="auto">
                <span class="mt-mode-top"><span>${esc(tx("mt.modeAutoTitle", null, "允许自动回复"))}</span><span class="mt-tag ok">${esc(tx("mt.modeAutoBadge", null, "免确认直发"))}</span></span>
                <span class="mt-mode-desc">${esc(tx("mt.modeAutoDesc", null, "Collie 按大模型提示词直接回复发出；遇到写开关关闭或高风险变更自动回退为人工审批。"))}</span>
              </button>
            </div>
            <div class="mt-safety-note" data-mt-footer-row>
              <span><b>${esc(tx("mt.footerToggleTitle", null, "附带 AI 尾标"))}</b> · ${esc(d.include_ai_footer !== false
                ? tx("mt.footerToggleOn", null, "开启：经本规则发出的自动回复与人工审批回复，均附带默认 AI 代答尾标。")
                : tx("mt.footerToggleOff", null, "关闭：经本规则发出的自动回复与人工审批回复，均不附加 AI / Collie 尾标。"))}</span>
              <button type="button" class="mt-switch-hit" data-mt-toggle-footer role="switch" aria-checked="${d.include_ai_footer !== false}" aria-label="${esc(tx("mt.footerSwitchAria", null, "是否带 AI 尾标"))}"><span class="mt-switch-track"></span></button>
            </div>
            <div class="mt-safety-note">
              <span>${esc(allowWrite
                ? tx("mt.safetyWritesOn", null, "飞书安全边界：当前「允许写入」已开启，允许自动回复策略生效；外发内容仍受凭证防泄露校验保护。")
                : tx("mt.safetyWritesOff", null, "飞书安全边界：「允许写入」已关闭 — 自动回复规则将自动降级为人工审批草稿，不会未经确认对外发送。"))}</span>
              <button type="button" class="mt-switch-hit" data-mt-toggle-writes role="switch" aria-checked="${allowWrite}" aria-label="${esc(tx("mt.safetySwitchAria", null, "允许飞书写入操作"))}"><span class="mt-switch-track"></span></button>
            </div>
          </div>

          <div class="mt-actions">
            <button type="button" class="btn primary small" data-mt-save>${esc(tx("mt.saveRuleBtn", null, "保存规则"))}</button>
            ${!d.isNew && d.id ? `<button type="button" class="btn small danger" data-mt-del>${esc(tx("mt.delRuleBtn", null, "删除规则"))}</button>` : ""}
          </div>
        </div>
      </div>
    </section>`;
  }

  function renderLogsCard(state) {
    const draft = state.draft;
    if (!draft || draft.isNew || !draft.id) return "";
    const filter = state.logFilter || "all";
    const hits = state.hits || [];
    const title = tx("mt.logsTitle", { name: draft.name || tx("mt.unnamedRule", null, "未命名规则") }, `规则明细：${draft.name || "未命名规则"}`);

    const rowsHTML = state.hitsLoading
      ? `<div class="mt-empty">${esc(tx("mt.logsLoading", null, "正在读取明细…"))}</div>`
      : (!hits.length
        ? `<div class="mt-empty">${esc(tx("mt.logsEmpty", null, "当前筛选下暂无记录。"))}</div>`
        : hits.map((item) => {
          const ms = Number(item.latency_ms || 0);
          const vTag = item.verdict === "hit"
            ? `<span class="mt-tag info mt-num">${esc(tx("mt.verdictHit", { ms }, `小模型命中 · ${ms}ms`))}</span>`
            : item.verdict === "error"
              ? `<span class="mt-tag bad mt-num">${esc(tx("mt.verdictErr", { ms }, `判别异常 · ${ms}ms`))}</span>`
              : `<span class="mt-tag mt-num">${esc(tx("mt.verdictSkip", { ms }, `噪音跳过 · ${ms}ms`))}</span>`;
          const rTag = item.reply_kind === "auto"
            ? `<span class="mt-tag ok">${esc(tx("mt.replyAuto", null, "自动回复已发"))}</span>`
            : item.reply_kind === "approved"
              ? `<span class="mt-tag attn">${esc(tx("mt.replyApproved", null, "人工审批已发"))}</span>`
              : item.verdict === "hit"
                ? `<span class="mt-tag">${esc(tx("mt.replyPending", null, "等待回复"))}</span>`
                : `<span class="mt-tag">${esc(tx("mt.replySkipped", null, "未唤醒大模型"))}</span>`;
          return `<div class="mt-log-row">
            <div class="mt-log-time mt-num">${esc(formatHitTime(item.created_at))}</div>
            <div class="mt-log-main">
              <div class="mt-log-src">${esc(item.source_label || "—")}</div>
              <div class="mt-log-msg">${esc(item.msg_preview || "—")}</div>
              ${item.summary ? `<div class="mt-log-note">${esc(item.summary)}</div>` : ""}
            </div>
            <div class="mt-log-right">${vTag}${rTag}</div>
          </div>`;
        }).join(""));

    return `<section class="card mt-root" data-mt-logs>
      <div class="card-h">
        ${cardTitle("file-text", title)}
        <div class="mt-seg" role="tablist">
          <button type="button" role="tab" aria-selected="${filter === "all"}" class="${filter === "all" ? "on" : ""}" data-mt-lf="all">${esc(tx("mt.logFilterAll", null, "全部"))}</button>
          <button type="button" role="tab" aria-selected="${filter === "hit"}" class="${filter === "hit" ? "on" : ""}" data-mt-lf="hit">${esc(tx("mt.logFilterHit", null, "仅命中"))}</button>
          <button type="button" role="tab" aria-selected="${filter === "skip"}" class="${filter === "skip" ? "on" : ""}" data-mt-lf="skip">${esc(tx("mt.logFilterSkip", null, "噪音跳过"))}</button>
        </div>
      </div>
      <div class="mt-log-list">${rowsHTML}</div>
    </section>`;
  }

  function renderAll(state) {
    return renderStatsCard(state) + renderRulesCard(state) + renderLogsCard(state);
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
      hostEl.innerHTML = renderAll(state);
    }

    async function loadHits(ruleID) {
      if (!ruleID) {
        state.hits = [];
        draw();
        return;
      }
      state.hitsLoading = true;
      draw();
      try {
        const res = await deps.api(`/api/super/watches/${encodeURIComponent(ruleID)}/hits?verdict=${encodeURIComponent(state.logFilter)}&limit=50`);
        if (state.draft && !state.draft.isNew && state.draft.id === ruleID) {
          state.hits = res.hits || [];
        }
      } catch (err) {
        state.hits = [];
        deps.toast(err.message, "attn");
      } finally {
        state.hitsLoading = false;
        draw();
      }
    }

    async function refresh() {
      if (state.loading) return;
      state.loading = true;
      try {
        const [watchRes, smRes] = await Promise.all([
          deps.api(`/api/super/watches?all=1&kind=rule&channel=${encodeURIComponent(state.channel)}&window=${encodeURIComponent(state.window)}`),
          deps.api("/api/ext/small-model/providers"),
        ]);
        state.rules = watchRes.watches || [];
        state.stats = watchRes.stats || {};
        state.totalStats = watchRes.total_stats || { consumed: 0, matched: 0, auto_replied: 0, manual_replied: 0, saved_pct: 0 };
        state.providers = smRes.providers || [];
        state.smEnabled = !!smRes.enabled;
        if (state.draft && !state.draft.isNew) {
          const found = state.rules.find((r) => r.id === state.draft.id);
          state.draft = found ? ruleToDraft(found, state.providers) : (state.rules[0] ? ruleToDraft(state.rules[0], state.providers) : null);
        } else if (!state.draft && state.rules.length) {
          state.draft = ruleToDraft(state.rules[0], state.providers);
        }
      } catch (err) {
        deps.toast(err.message, "attn");
      } finally {
        state.loading = false;
        draw();
      }
      if (state.draft && !state.draft.isNew && state.draft.id) {
        loadHits(state.draft.id);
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
            state.draft = ruleToDraft(null, state.providers);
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
                state.draft = ruleToDraft(found, state.providers);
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
            state.draft.scopes[k] = !state.draft.scopes[k];
            draw();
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
            const payload = draftToPayload(state.draft, state.channel);
            deps.busy(btn);
            try {
              const path = state.draft.isNew
                ? "/api/super/watches"
                : `/api/super/watches/${encodeURIComponent(state.draft.id)}`;
              const res = await deps.api(path, { body: payload });
              state.draft = ruleToDraft(res.watch, state.providers);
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
    ruleToDraft,
    draftToPayload,
    scopeSummary,
    renderStatsCard,
    renderRulesCard,
    renderLogsCard,
    renderAll,
    createController,
  };
})();
