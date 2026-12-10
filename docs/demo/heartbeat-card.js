// Codex automation threads end each run with a strict <heartbeat> envelope.
// Recognise only that exact shape; a hand-written or malformed message stays
// on the ordinary markdown path, so no content is ever swallowed.
(() => {
  "use strict";

  const { esc } = window.collieMarkdown;
  const tx = (key, zh) => (globalThis.CollieI18n ? globalThis.CollieI18n.t(key, undefined, zh) : zh);

  // Fixed field order, one block per envelope. Whitespace between the tags
  // covers the two-space indentation the automation writer uses.
  const ENVELOPE_RE = /^<heartbeat>\s*<automation_id>([\s\S]*?)<\/automation_id>\s*<decision>([\s\S]*?)<\/decision>\s*<message>([\s\S]*?)<\/message>\s*<\/heartbeat>$/;
  const DECISIONS = new Set(["NOTIFY", "DONT_NOTIFY"]);

  function parse(raw) {
    const text = String(raw ?? "").replace(/\r\n/g, "\n").trim();
    const match = ENVELOPE_RE.exec(text);
    if (!match) return null;
    const automationId = match[1].trim();
    const decision = match[2].trim();
    const message = match[3].trim();
    if (!automationId || !message || !DECISIONS.has(decision)) return null;
    return { automationId, decision, message, source: text };
  }

  function html(card, key, isOpen, renderMarkdown) {
    const stateLabel = card.decision === "NOTIFY"
      ? tx("ext.heartbeat.notify", "需通知")
      : tx("ext.heartbeat.silent", "静默");
    const body = renderMarkdown ? renderMarkdown(card.message) : esc(card.message);
    return `<div class="hb-card" data-decision="${esc(card.decision)}">`
      + `<div class="hb-head">`
      + `<span class="hb-dot" aria-hidden="true"></span>`
      + `<span class="hb-id" title="${esc(card.automationId)}">${esc(card.automationId)}</span>`
      + `<span class="hb-state"><span class="hb-dot" aria-hidden="true"></span>${esc(stateLabel)}</span>`
      + `</div>`
      + `<div class="hb-body">${body}</div>`
      + `<details class="hb-source" data-i="${esc(key)}"${isOpen ? " open" : ""}>`
      + `<summary><span class="hb-gtr" aria-hidden="true">›</span>${esc(tx("ext.heartbeat.viewSource", "查看 XML 源码"))}</summary>`
      + `<pre>${esc(card.source)}</pre>`
      + `</details></div>`;
  }

  window.collieHeartbeat = { parse, html };
})();
