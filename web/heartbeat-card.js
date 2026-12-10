// Codex automation threads end each run with a strict <heartbeat> envelope.
// Recognise only that exact shape; a hand-written or malformed message stays
// on the ordinary markdown path, so no content is ever swallowed.
(() => {
  "use strict";

  const { esc, unesc } = window.collieMarkdown;
  const tx = (key, zh) => (globalThis.CollieI18n ? globalThis.CollieI18n.t(key, undefined, zh) : zh);

  // The markdown renderer's unesc covers four named entities plus &#39;;
  // XML's fifth predefined entity &apos; needs its own decode here.
  const decodeXML = (s) => unesc(s).replace(/&apos;/g, "'");

  // Fixed field order, one block per envelope. Whitespace between the tags
  // covers the two-space indentation the automation writer uses. The
  // automation_id/decision groups keep their match inside their own tag, and
  // the message group may contain any character except a message tag, so a
  // second envelope appended to the text cannot be merged into the first card.
  const ENVELOPE_RE = /^<heartbeat>\s*<automation_id>([^<]*)<\/automation_id>\s*<decision>([^<]*)<\/decision>\s*<message>((?:(?!<\/?message>)[\s\S])*)<\/message>\s*<\/heartbeat>$/;
  const DECISIONS = new Set(["NOTIFY", "DONT_NOTIFY"]);

  function parse(raw) {
    const original = String(raw ?? "");
    const text = original.replace(/\r\n/g, "\n").trim();
    const match = ENVELOPE_RE.exec(text);
    if (!match) return null;
    const automationId = decodeXML(match[1].trim());
    const decision = match[2].trim();
    if (!automationId || !match[3] || !DECISIONS.has(decision)) return null;
    // The message body keeps its own whitespace: only the envelope's wrapping
    // newlines/indentation are removed, never leading indentation inside the
    // body (four leading spaces is a Markdown code block, not packing).
    const message = decodeXML(match[3].replace(/^\n/, "").replace(/\n$/, ""));
    return { automationId, decision, message, source: original };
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
