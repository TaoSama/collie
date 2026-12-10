// Copy a chat message with both the original Markdown and rendered HTML.
// The plain-text flavour keeps the source readable everywhere; the HTML
// flavour carries headings, lists, code blocks and tables into rich editors.
(() => {
  "use strict";

  const MIME_PLAIN = "text/plain";
  const MIME_HTML = "text/html";
  // Rich editors expect an explicit character encoding on the HTML fragment,
  // otherwise non-ASCII text can be decoded with the wrong legacy charset.
  const HTML_PREFIX = '<meta charset="utf-8">';

  // The mime -> string map is DOM-free so it can be asserted directly.
  function richMimeMap(text, html) {
    return {
      [MIME_PLAIN]: String(text ?? ""),
      [MIME_HTML]: HTML_PREFIX + String(html ?? ""),
    };
  }

  function buildClipboardPayload(text, html) {
    const BlobCtor = globalThis.Blob;
    const map = richMimeMap(text, html);
    const payload = {};
    for (const mime of [MIME_PLAIN, MIME_HTML]) {
      payload[mime] = new BlobCtor([map[mime]], { type: mime });
    }
    return payload;
  }

  // Legacy path for non-secure contexts and browsers without ClipboardItem.
  // A copy event handler supplies both flavours explicitly: without it the
  // browser would derive plain text from the HTML and drop Markdown syntax.
  // The temporary selection is restored afterwards.
  function copyHtmlViaSelection(text, html) {
    const doc = globalThis.document;
    if (!doc || typeof doc.createElement !== "function" || !doc.body) return false;
    const selection = typeof doc.getSelection === "function" ? doc.getSelection() : null;
    const range = typeof doc.createRange === "function" ? doc.createRange() : null;
    if (!selection || !range) return false;
    const saved = selection.rangeCount ? selection.getRangeAt(0).cloneRange?.() : null;

    const box = doc.createElement("div");
    box.setAttribute("contenteditable", "true");
    box.contentEditable = "true";
    box.style.cssText = "position:fixed;inset-block-start:0;opacity:0;";
    box.innerHTML = String(html ?? "");
    doc.body.appendChild(box);

    let copyHandler = null;
    try {
      box.focus?.();
      range.selectNodeContents(box);
      selection.removeAllRanges();
      selection.addRange(range);
      copyHandler = (ev) => {
        const data = ev.clipboardData;
        if (!data || typeof data.setData !== "function") return;
        const map = richMimeMap(text, html);
        data.setData(MIME_PLAIN, map[MIME_PLAIN]);
        data.setData(MIME_HTML, map[MIME_HTML]);
        ev.preventDefault?.();
      };
      doc.addEventListener?.("copy", copyHandler);
      return typeof doc.execCommand === "function" && Boolean(doc.execCommand("copy"));
    } finally {
      if (copyHandler) doc.removeEventListener?.("copy", copyHandler);
      box.remove?.();
      try {
        selection.removeAllRanges();
        if (saved) selection.addRange(saved);
      } catch (err) {
        globalThis.console?.warn?.("restore clipboard selection failed:", err);
      }
    }
  }

  // Last resort: plain text through the same hidden-textarea sequence used by
  // the Markdown-only copy path.
  function copyPlainText(text) {
    const doc = globalThis.document;
    if (!doc || typeof doc.createElement !== "function" || !doc.body) return false;
    const ta = doc.createElement("textarea");
    ta.value = String(text ?? "");
    ta.setAttribute("readonly", "");
    ta.style.cssText = "position:fixed;inset-block-start:0;opacity:0;";
    doc.body.appendChild(ta);
    try {
      ta.select?.();
      return typeof doc.execCommand === "function" && Boolean(doc.execCommand("copy"));
    } finally {
      ta.remove?.();
    }
  }

  async function copyRich(text, html) {
    const g = globalThis;
    const nav = g.navigator;
    const win = g.window;
    if (nav?.clipboard?.write && win?.isSecureContext && g.ClipboardItem && g.Blob) {
      try {
        const payload = buildClipboardPayload(text, html);
        await nav.clipboard.write([new g.ClipboardItem(payload)]);
        return true;
      } catch (err) {
        g.console?.warn?.("rich clipboard write failed:", err);
      }
    }
    try {
      if (copyHtmlViaSelection(text, html)) return true;
    } catch (err) {
      g.console?.warn?.("rich selection copy failed:", err);
    }
    try {
      return copyPlainText(text);
    } catch (err) {
      g.console?.warn?.("plain clipboard copy failed:", err);
      return false;
    }
  }

  const api = { richMimeMap, buildClipboardPayload, copyRich };
  globalThis.collieClipboard = api;
  if (globalThis.window && globalThis.window !== globalThis) {
    globalThis.window.collieClipboard = api;
  }
})();
