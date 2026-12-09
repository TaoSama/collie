collieApp.register(function* (shared) {
  "use strict";
  yield {
    get renderKBRules() { return renderKBRules; },
  };

  const { esc, ico } = shared;
  const tt = (key, fallback, vars) => globalThis.CollieI18n?.t(key, vars) ?? fallback;
  const chatRuleNames = ["mentions", "mine", "dm", "group", "bot", "official", "muted", "collapsed", "done"];
  const docRuleNames = ["mentions", "comment_mentions", "authored", "viewed"];
  const ruleLabels = {
    mentions: ["提及你 / @all", "Mentions / @all"], mine: ["你发出的消息", "Messages you sent"],
    dm: ["私聊", "Direct messages"], group: ["群聊", "Group chats"], bot: ["机器人", "Bots"],
    official: ["公告", "Announcements"], muted: ["静音会话", "Muted chats"],
    collapsed: ["折叠会话", "Collapsed chats"], done: ["已结束", "Finished"],
    comment_mentions: ["评论提及", "Comment mentions"], authored: ["你创作的", "Authored by you"],
    viewed: ["你看过的", "Viewed by you"],
  };
  let draft;

  function ruleRow(name, enabled, kind) {
    const [zh, en] = ruleLabels[name] || [name, name];
    return `<label class="kb-rule-row"><input type="checkbox" data-kb-rule="${kind}:${name}" ${enabled ? "checked" : ""}>
      <span>${esc(globalThis.CollieI18n?.isEn?.() ? en : zh)}</span></label>`;
  }

  function layerBlock(layer, rules, kind) {
    const rows = layer.map((name) => ruleRow(name, rules[name]?.enabled === true, kind)).join("");
    return `<div class="kb-rule-layer">${rows}</div>`;
  }

  async function renderKBRules() {
    let rules;
    try {
      rules = await shared.api("/api/super/kb/rules").then((d) => d.kb_rules);
    } catch (err) {
      return `<div class="kb-rules"><div class="card kb-rules-card">
        <h4>${ico("circle-alert")}${esc(tt("kb.loadFailedTitle", "加载失败"))}</h4>
        <p class="muted">${esc(err.message)}</p>
        <div class="kb-rules-actions"><button type="button" class="btn small" data-kb-rules-retry>${esc(tt("kb.retry", "重试"))}</button></div>
      </div></div>`;
    }
    draft = rules;
    const chatLayers = rules.chat_layers.map((layer) => layerBlock(layer, rules.chat_rules, "chat")).join("");
    const docLayers = rules.doc_layers.map((layer) => layerBlock(layer, rules.doc_rules, "doc")).join("");
    return `<div class="kb-rules">
      <section class="card kb-rules-card">
        <header><h4>${ico("message-square-text")}${esc(tt("kb.rulesTitle", "采集规则"))}</h4></header>
        <div class="kb-rule-group"><h5>${esc(globalThis.CollieI18n?.isEn?.() ? "Conversations" : "聊天")}</h5>${chatLayers}</div>
        <div class="kb-rule-group"><h5>${esc(globalThis.CollieI18n?.isEn?.() ? "Documents" : "文档")}</h5>${docLayers}</div>
      </section>
      <section class="card kb-rules-card">
        <header><h4>${ico("clock")}${esc(tt("kb.rulesRetention", "留存与遗忘"))}</h4></header>
        <label class="kb-num"><span>${esc(tt("kb.textDays", "文本保留天数"))}</span>
          <input type="number" min="1" max="36500" id="kb-text-days" value="${Number(rules.retention.text_days) || 365}"></label>
        <label class="kb-num"><span>${esc(tt("kb.attachmentDays", "附件保留天数"))}</span>
          <input type="number" min="1" id="kb-attachment-days" value="${Number(rules.retention.attachment_days) || 30}"></label>
      </section>
      <section class="card kb-rules-card">
        <header><h4>${ico("cpu")}${esc(tt("kb.rulesModel", "整理模型"))}</h4></header>
        <p class="muted">${esc(tt("kb.modelUnbound", "还没选整理模型"))}</p>
      </section>
      <div class="kb-rules-actions"><button type="button" class="btn primary small" id="kb-rules-save" data-version="${Number(rules.version) || 0}">${esc(tt("kb.saveRules", "保存规则"))}</button></div>
    </div>`;
  }

  document.addEventListener("click", async (event) => {
    const button = event.target.closest("#kb-rules-save");
    if (!button || !draft) return;
    const next = structuredClone(draft);
    document.querySelectorAll("[data-kb-rule]").forEach((input) => {
      const [kind, name] = input.dataset.kbRule.split(":");
      if (kind === "chat") next.chat_rules[name].enabled = input.checked;
      else next.doc_rules[name].enabled = input.checked;
    });
    next.retention.text_days = Number(document.querySelector("#kb-text-days")?.value) || next.retention.text_days;
    next.retention.attachment_days = Number(document.querySelector("#kb-attachment-days")?.value) || next.retention.attachment_days;
    button.disabled = true;
    try {
      await shared.api("/api/super/kb/rules", { body: { version: Number(button.dataset.version) || 0, kb_rules: next } });
      shared.toast?.(tt("kb.rulesSaved", "规则已保存"));
      if (shared.view === "kb") shared.openKB("rules");
    } catch (err) {
      shared.toast?.(err.message, "attn");
      button.disabled = false;
      // A 409 carries the freshest document; reload so the version stamps match.
      if (err.status === 409 && shared.view === "kb") shared.openKB("rules");
    }
  });

  document.addEventListener("click", (event) => {
    if (event.target.closest?.("[data-kb-rules-retry]") && shared.view === "kb") {
      shared.openKB("rules");
    }
  });
});
