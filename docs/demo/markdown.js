// Render Markdown used in chat, memory, and file previews.
(() => {
  "use strict";

  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const unesc = (s) => s.replace(/&(amp|lt|gt|quot|#39);/g, (m) => ({ "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&#39;": "'" }[m]));
  const TABLE_NUMBER = /^[+−-]?(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d+)?[%％]?$/;
  const QUOTE_LINE = /^ {0,3}&gt;[ \t]?(.*)$/;

  const reminderChannels = new Set(["github", "larkx", "lark-bot"]);
  function inboxLink(href, { extension = false } = {}) {
    const m = /^(#\/inbox\/([a-z][a-z0-9-]{0,31})\/((?:[\w.~-]|%[0-9a-fA-F]{2})+)(?:\/([\w-]{1,128}))?)(?:\?draft=(e[0-9]+))?$/.exec(href);
    if (!m || (m[4] && m[2] !== "larkx")) return null;
    if ((!extension || m[5]) && !reminderChannels.has(m[2])) return null;
    try {
      const id = decodeURIComponent(m[3]);
      return id.trim() && !/[\x00-\x1f\x7f-\x9f]/.test(id) ? { href: m[1], channel: m[2], id, topic: m[4] || "", draft: m[5] } : null;
    } catch (err) {
      if (err instanceof URIError) return null;
      throw err;
    }
  }

  // A bare link: ASCII URL characters up to whitespace, tags or non-ASCII text
  // and punctuation, shown whole without its scheme ([name](url) is better
  // still: the name shows).
  const URL_RE = /(?<![A-Za-z0-9_\/])https?:\/\/[^\x00-\x20<>\x7f-\uffff]+/g;
  const urlLabel = (u) => u.replace(/^https?:\/\//, "").replace(/\/$/, "");
  function replaceBareURLs(text, render) {
    return text.replace(URL_RE, (m) => {
      const raw = unesc(m);
      const cut = raw.search(/[<>"`]/);
      let u = cut < 0 ? raw : raw.slice(0, cut);
      const rest = cut < 0 ? "" : raw.slice(cut);
      let tail = "";
      const count = (x, ch) => x.split(ch).length - 1;
      while (u.length) {
        if (/[.,;:!?']$/.test(u) ||
            (u.endsWith(")") && count(u, "(") < count(u, ")")) ||
            (u.endsWith("]") && count(u, "[") < count(u, "]"))) {
          tail = u.slice(-1) + tail;
          u = u.slice(0, -1);
        } else break;
      }
      if (!/^https?:\/\/[^\/.\s]/.test(u)) return m;
      return render(u) + esc(tail + rest);
    });
  }
  function replaceBareLinks(text, keep, keepScheme = false) {
    return replaceBareURLs(text, (url) => {
      const eu = esc(url);
      return keep(`<a class="url" href="${eu}" target="_blank" rel="noopener noreferrer" title="${eu}">${esc(keepScheme ? url : urlLabel(url))}</a>`);
    });
  }

  function relativeFileTarget(raw) {
    if (!raw || /^(?:[\/#?]|~\/|[\w+.-]+:)/.test(raw)) return "";
    try {
      const path = decodeURIComponent(raw);
      return !/^(?:\/|~\/)/.test(path) && !/[\\\x00-\x1f]/.test(path) ? path : "";
    } catch {
      return "";
    }
  }

  // Parse one img tag as data. The renderer constructs all output attributes.
  const HTML_IMG = /^<img((?:\s+[\w:-]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'=<>\x60]+))?)*)\s*\/?>/i;
  const IMG_ATTR = /\s+([\w:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>\x60]+)))?/g;
  function imageTagEnd(text, start, tokens) {
    tokens.lastIndex = start;
    let quote = "", token;
    while ((token = tokens.exec(text))) {
      const value = token[0];
      if (value === "&lt;") return -1;
      if (quote) {
        if (value === quote) quote = "";
      } else if (value === "&gt;") {
        return tokens.lastIndex;
      } else {
        quote = value;
      }
    }
    return -1;
  }
  const imageSize = (name, value) => /^[1-9][0-9]{0,5}$/.test(value) ? ` ${name}="${value}"` : "";

  function createRenderer({ fileLinkAttrs, filePattern = /(?!)/g, imagePattern, thumbnailURL, detectCodeLang, highlightCode, externalContent = false }) {
    // Minimal, safe Markdown: escape first, then add a little structure.
    const previewCaches = [new Map(), new Map()], fileCache = new Map(), sessionCaches = [new Map(), new Map()];
    const CODE_CHIP_MAX = 24; // inline code up to this many characters is kept on one line in a table cell
    function md(src, { session = false, rich = false, sourceLines = false, relativeFiles = false, fileImage = null } = {}) {
      rich = rich && !externalContent ? window.collieRichContent : null;
      if ((sourceLines || fileImage) && !session) return mdRender(String(src || ""), false, rich, relativeFiles, sourceLines, fileImage);
      const mdCache = relativeFiles ? fileCache : (session ? sessionCaches : previewCaches)[rich ? 1 : 0];
      const key = String(src || "");
      let out = mdCache.get(key);
      if (out === undefined) {
        out = mdRender(key, session, rich, relativeFiles);
        if (mdCache.size > 8000) mdCache.delete(mdCache.keys().next().value);
        mdCache.set(key, out);
      }
      return out;
    }
    function parseInlineCodePath(raw) {
      if (!raw || raw.includes("://") || raw.includes("//") || /[\s<>"'`*?;$&|()\\]/.test(raw)) return "";
      const base = raw.replace(/(?:#L\d+(?:-L?\d+)?|:\d+(?:[-:]\d+)?)$/i, "");
      if (!/^(?:~\/(?:[\w.\-+@%~\u4e00-\u9fff]+\/)*|\/(?:[\w.\-+@%~\u4e00-\u9fff]+\/)+)[\w.\-+@%~\u4e00-\u9fff]*[A-Za-z0-9_\u4e00-\u9fff][\w.\-+@%~\u4e00-\u9fff]*\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(base)) {
        return "";
      }
      const segs = (base.startsWith("~/") ? base.slice(2) : base.slice(1)).split("/");
      if (segs.some((seg) => !seg || seg === "." || /^\.{2,}$/.test(seg))) return "";
      return base;
    }
    function isPureHttpUrl(raw) {
      if (!/^https?:\/\/[^\x00-\x20<>"'`]+$/i.test(raw)) return false;
      try {
        const u = new URL(raw);
        if (u.protocol !== "http:" && u.protocol !== "https:") return false;
        const h = u.hostname;
        if (!h || h.startsWith(".") || h.endsWith(".")) return false;
        return h === "localhost" || h.includes(".") || h.startsWith("[") || Boolean(u.port);
      } catch {
        return false;
      }
    }
    // CommonMark ASCII punctuation characters that may be backslash-escaped.
    // inline() runs on HTML-escaped text, so the five escaped entities are
    // matched alongside the remaining 27 literal ASCII punctuation characters.
    const CM_ESC_ENTITY_RE = /^(?:&amp;|&lt;|&gt;|&quot;|&#39;)/;
    const CM_ESC_PUNCT_RE = /^[!#$%()*+,\-.\/:;=?@\[\\\]^_`{|}~]/;
    const isEscapedAt = (s, idx) => {
      let bs = 0;
      for (let k = idx - 1; k >= 0 && s[k] === "\\"; k--) bs++;
      return (bs & 1) === 1;
    };
    const hasUnescapedToken = (s, token) => {
      for (let p = s.indexOf(token); p >= 0; p = s.indexOf(token, p + token.length)) {
        if (!isEscapedAt(s, p)) return true;
      }
      return false;
    };
    // Heuristic for \(...\) and \[...\] so genuine LaTeX formulas render while
    // CommonMark-escaped prose like \(parens\) or \[brackets\] unescapes cleanly.
    function looksLikeLatexMath(raw) {
      const s = String(raw || "").trim();
      if (!s || /https?:\/\//i.test(s)) return false;
      if (/\\(?:[A-Za-z]+|[,;:!{}|%#$&_])/.test(s)) return true;
      if (/[=^_+<>~±×÷≈≠≤≥∞∑∫√∂∇∈∉⊂⊆∪∩∀∃→←↔⇒⇔α-ωΑ-Ω]/.test(s)) return true;
      if (/(?:^|\s)-\s*[A-Za-z0-9(\\]|(?<![A-Za-z])[A-Za-z0-9)\]]\s*-\s*(?:\d+|[A-Za-z](?![A-Za-z])|[(\\]|[A-Za-z]\()/.test(s)) return true;
      if (/^(?:\d+(?:\.\d+)?|[A-Za-z])(?:\s*[\/\*]\s*(?:\d+(?:\.\d+)?|[A-Za-z]))+$/.test(s)) return true;
      if (/^(?:\d+[A-Za-z]['′]?|[A-Za-z]['′]?(?:\s*,\s*[A-Za-z]['′]?)*|[A-Za-z]\([^()\n]+\)|\|[^|\n]+\|)$/.test(s)) return true;
      return false;
    }
    function renderMath(tex, displayMode, inlineWrap = false) {
      const src = String(tex || "").trim();
      if (!src) return "";
      const k = typeof katex !== "undefined" ? katex : (typeof globalThis !== "undefined" ? globalThis.katex : null);
      if (k && typeof k.renderToString === "function") {
        try {
          const html = k.renderToString(src, {
            displayMode: !!displayMode,
            throwOnError: false,
            errorColor: "var(--attn)",
            strict: "ignore",
            trust: false,
            maxSize: 20,
            maxExpand: 1000,
          });
          if (displayMode) {
            return inlineWrap
              ? `<span class="md-math-block" role="region" aria-label="数学公式">${html}</span>`
              : `<div class="md-math-block" tabindex="0" role="region" aria-label="数学公式">${html}</div>`;
          }
          return `<span class="md-math">${html}</span>`;
        } catch {}
      }
      return displayMode
        ? (inlineWrap
          ? `<span class="md-math-block md-math-fallback"><code>${esc(src)}</code></span>`
          : `<div class="md-math-block md-math-fallback"><code>${esc(src)}</code></div>`)
        : `<span class="md-math md-math-fallback"><code>${esc(src)}</code></span>`;
    }
    function extractMathBlocks(text, blocks, blockSpans) {
      const rawLines = text.split("\n");
      const outLines = [];
      for (let i = 0; i < rawLines.length; i++) {
        const line = rawLines[i];
        const trimmed = line.trim();
        if (trimmed.startsWith("$$")) {
          if (trimmed.length > 4 && trimmed.endsWith("$$") && !isEscapedAt(trimmed, trimmed.length - 2)) {
            const inner = trimmed.slice(2, -2);
            if (inner.trim() && !hasUnescapedToken(inner, "$$")) {
              blocks.push(renderMath(inner, true));
              outLines.push(`\u0000${blocks.length - 1}\u0000`);
              continue;
            }
          }
          const afterOpen = trimmed.slice(2);
          if (!hasUnescapedToken(afterOpen, "$$")) {
            let matched = false;
            for (let j = i + 1; j < rawLines.length; j++) {
              const nextTrim = rawLines[j].trim();
              if (!nextTrim || /^\u0000\d+\u0000$/.test(nextTrim)) break;
              const rt = rawLines[j].trimEnd();
              if (rt.endsWith("$$") && !isEscapedAt(rt, rt.length - 2)) {
                const beforeClose = rt.slice(0, -2);
                if (!hasUnescapedToken(beforeClose, "$$")) {
                  const expr = [afterOpen, ...rawLines.slice(i + 1, j), beforeClose].join("\n").trim();
                  if (expr) {
                    blockSpans?.set(blocks.length, j - i);
                    blocks.push(renderMath(expr, true));
                    outLines.push(`\u0000${blocks.length - 1}\u0000`);
                    i = j;
                    matched = true;
                  }
                }
                break;
              }
              if (hasUnescapedToken(rawLines[j], "$$")) break;
            }
            if (matched) continue;
          }
        } else if (trimmed.startsWith("\\[")) {
          if (trimmed.length > 4 && trimmed.endsWith("\\]") && !isEscapedAt(trimmed, trimmed.length - 2)) {
            const inner = trimmed.slice(2, -2);
            if (!hasUnescapedToken(inner, "\\]") && looksLikeLatexMath(inner)) {
              blocks.push(renderMath(inner, true));
              outLines.push(`\u0000${blocks.length - 1}\u0000`);
              continue;
            }
          }
          const afterOpen = trimmed.slice(2);
          if (!hasUnescapedToken(afterOpen, "\\]")) {
            let matched = false;
            for (let j = i + 1; j < rawLines.length; j++) {
              const nextTrim = rawLines[j].trim();
              if (!nextTrim || /^\u0000\d+\u0000$/.test(nextTrim)) break;
              const rt = rawLines[j].trimEnd();
              if (rt.endsWith("\\]") && !isEscapedAt(rt, rt.length - 2)) {
                const beforeClose = rt.slice(0, -2);
                if (!hasUnescapedToken(beforeClose, "\\]")) {
                  const expr = [afterOpen, ...rawLines.slice(i + 1, j), beforeClose].join("\n").trim();
                  if (looksLikeLatexMath(expr)) {
                    blockSpans?.set(blocks.length, j - i);
                    blocks.push(renderMath(expr, true));
                    outLines.push(`\u0000${blocks.length - 1}\u0000`);
                    i = j;
                    matched = true;
                  }
                }
                break;
              }
              if (hasUnescapedToken(rawLines[j], "\\]")) break;
            }
            if (matched) continue;
          }
        }
        outLines.push(line);
      }
      return outLines.join("\n");
    }
    const findLatexClose = (s, start, closeCh) => {
      for (let j = start; j < s.length; j++) {
        const ch = s[j];
        if (ch === "`") return -1;
        if (ch === "\\") {
          if (s[j + 1] === closeCh) return j;
          j++;
        }
      }
      return -1;
    };
    const findDoubleDollarClose = (s, start) => {
      for (let j = start; j < s.length - 1; j++) {
        if (s[j] === "`") return -1;
        if (s[j] === "\\") { j++; continue; }
        if (s[j] === "$" && s[j + 1] === "$") return j;
      }
      return -1;
    };
    const findDollarClose = (s, start) => {
      let braces = 0;
      for (let j = start; j < s.length; j++) {
        const ch = s[j];
        if (ch === "`") return -1;
        if (ch === "\\") { j++; continue; }
        if (ch === "{") { braces++; continue; }
        if (ch === "}") { if (--braces < 0) return -1; continue; }
        if (ch === "$") {
          if (j === start || braces !== 0) return -1;
          if (s[j + 1] === "$") return -1;
          if (/\s/.test(s[j - 1])) return -1;
          if (j + 1 < s.length && /[A-Za-z0-9_${]/.test(s[j + 1])) return -1;
          return j;
        }
      }
      return -1;
    };
    function extractFences(text, storeCode, spans, blocks) {
      const openFence = /^( {0,3})(`{3,}|~{3,})([^\n]*)$/gm;
      let result = "", cursor = 0, open;
      while ((open = openFence.exec(text))) {
        const [line, indent, fence, info] = open;
        if (fence[0] === "`" && info.includes("`")) continue;
        const contentStart = open.index + line.length + 1;
        const closeFence = new RegExp("^ {0,3}" + fence[0] + "{" + fence.length + ",}[ \\t]*$", "gm");
        closeFence.lastIndex = contentStart;
        const close = closeFence.exec(text);
        let code = text.slice(contentStart, close ? close.index : text.length);
        if (indent) code = code.replace(new RegExp("^ {1," + indent.length + "}", "gm"), "");
        if (spans) spans.set(blocks.length, text.slice(open.index, close ? close.index : text.length).split("\n").length - Number(!close));
        result += text.slice(cursor, open.index) + storeCode(info, code);
        if (!close) return result;
        cursor = openFence.lastIndex = close.index + close[0].length;
      }
      return result + text.slice(cursor);
    }
    function mdRender(src, session, rich, relativeFiles, sourceLines = false, fileImage = null) {
      const blocks = [];
      const spans = sourceLines ? new Map() : null;
      const attrs = (a, b = a) => sourceLines
        ? ` data-source-line="${a}"${a !== b ? ` data-source-end="${b}"` : ""}` : "";
      const storeCode = (info, code) => {
        const raw = code.replace(/\n$/, "");
        const block = rich?.fence(info, raw);
        if (block) return `\u0000${blocks.push(block) - 1}\u0000`;
        const lang = detectCodeLang(info, false);
        const pre = `<pre><code${lang ? ` data-lang="${lang.id}"` : ""}>${lang ? highlightCode(raw, lang.id) : esc(raw)}</code></pre>`;
        const label = lang?.label || info.trim().split(/\s+/, 1)[0] || "纯文本";
        blocks.push(session ? `<div class="md-code"><div class="md-code-bar"><span>${esc(label)}</span><button type="button" class="md-code-copy" aria-label="复制代码">复制</button></div>${pre}</div>` : pre);
        return `\u0000${blocks.length - 1}\u0000`;
      };
      let text = src.replace(/\r\n?/g, "\n").replace(/[\u0000\u0001]/g, "");
      text = session || rich ? extractFences(text, storeCode, spans, blocks)
        : text.replace(/```([^\n`]*)\n([\s\S]*?)(```|$)/g, (match, info, code) => {
          spans?.set(blocks.length, match.split("\n").length - 1);
          return storeCode(info, code);
        });
      text = extractMathBlocks(text, blocks, spans);
      text = esc(text);
      function remoteImage(url, alt, size = "") {
        const eu = esc(url);
        return `<button type="button" class="md-img-btn" data-img-url="${eu}" data-img-alt="${alt}" aria-label="${alt || "查看大图"}"><img class="md-img" src="${eu}" alt="${alt}"${size} loading="lazy"></button>`;
      }
      function localImage(path, alt, size = "") {
        const machine = fileImage?.machine;
        const scope = machine === undefined ? "" : ` data-img-machine="${esc(machine)}"`;
        const url = thumbnailURL(path, machine);
        return `<button type="button" class="thumb md-thumb" data-img="${esc(path)}"${scope} data-img-alt="${alt}" aria-label="${alt || esc("查看大图 " + path.split("/").pop())}"><img class="md-img" alt="${alt}"${size}${url ? ` src="${url}"` : ""}></button>`;
      }
      function previewImage(raw, alt, size = "") {
        raw = raw.trim();
        if (!raw || /[\\\x00-\x1f]/.test(raw)) return "";
        if (/^https?:\/\/[^\s<>"']+$/i.test(raw)) return remoteImage(raw, alt, size);
        const target = raw.split(/[?#]/, 1)[0];
        const relative = relativeFileTarget(target);
        const path = relative ? fileImage.resolve(relative) : /^(?:\/(?!\/)|~\/)/.test(target) ? target : "";
        return path && imagePattern.test(path) ? localImage(path, alt, size) : "";
      }
      const tagTokens = /&lt;|&gt;|&quot;|&#39;/g;
      const inline = (s) => {
        const stash = [];
        let imageLabels;
        const keep = (h) => `\u0001${stash.push(h) - 1}\u0001`;
        const linkLabel = (label) => imageLabels
          ? label.replace(/\u0001(\d+)\u0001/g, (token, index) => imageLabels.get(+index) ?? token) : label;
        let scanned = "";
        for (let i = 0; i < s.length; ) {
          const ch = s[i];
          if (fileImage && !externalContent && ch === "&" && /^&lt;img(?=\s)/i.test(s.slice(i, i + 8))) {
            // Stop at the next opening bracket even if this tag is malformed.
            const end = imageTagEnd(s, i + "&lt;img".length, tagTokens);
            const tag = end >= 0 && HTML_IMG.exec(unesc(s.slice(i, end)));
            if (tag) {
              const attrs = new Map();
              for (const [, name, double, single, plain] of tag[1].matchAll(IMG_ATTR)) {
                const key = name.toLowerCase();
                if (!attrs.has(key)) attrs.set(key, double ?? single ?? plain ?? "");
              }
              const size = imageSize("width", attrs.get("width")) + imageSize("height", attrs.get("height"));
              const alt = esc(unesc(attrs.get("alt") ?? ""));
              const image = previewImage(unesc(attrs.get("src") ?? ""), alt, size);
              if (image) {
                (imageLabels ??= new Map()).set(stash.length, alt || "图片");
                scanned += keep(image);
                i = end;
                continue;
              }
            }
          }
          if (ch === "`") {
            let ticks = 1;
            while (s[i + ticks] === "`") ticks++;
            let close = -1;
            for (let j = i + ticks; j < s.length; j++) {
              if (s[j] !== "`") continue;
              let n = 1;
              while (s[j + n] === "`") n++;
              if (n === ticks) { close = j; break; }
              j += n - 1;
            }
            if (close > i + ticks) {
              let c = s.slice(i + ticks, close);
              if (ticks > 1 && c.length >= 2 && c.startsWith(" ") && c.endsWith(" ") && c.trim()) {
                c = c.slice(1, -1);
              }
              const raw = unesc(c).trim();
              const cleanP = parseInlineCodePath(raw);
              const chip = raw.length <= CODE_CHIP_MAX ? " data-chip" : "";
              if (cleanP && !externalContent) {
                const ep = esc(cleanP);
                scanned += keep(`<a ${fileLinkAttrs(cleanP, ep, "打开这个文件")}><code class="code-link"${chip}>${c}</code></a>`);
              } else if (isPureHttpUrl(raw)) {
                const eu = esc(raw);
                scanned += keep(`<a class="url" href="${eu}" target="_blank" rel="noopener noreferrer" title="${eu}"><code class="code-link"${chip}>${c}</code></a>`);
              } else {
                scanned += keep(`<code${chip}>${c}</code>`);
              }
              i = close + ticks;
              continue;
            }
            scanned += s.slice(i, i + ticks);
            i += ticks;
            continue;
          }
          if (ch === "\\" && i + 1 < s.length) {
            const next = s[i + 1];
            if (next === "[" && !(i > 0 && /[A-Za-z0-9_]/.test(s[i - 1]))) {
              const close = findLatexClose(s, i + 2, "]");
              if (close > i + 2 && s[close + 2] !== "(") {
                const raw = unesc(s.slice(i + 2, close));
                if (looksLikeLatexMath(raw)) {
                  scanned += keep(renderMath(raw, true, true));
                  i = close + 2;
                  continue;
                }
              }
            }
            if (next === "(" && !(i > 0 && s[i - 1] === "]")) {
              const close = findLatexClose(s, i + 2, ")");
              if (close > i + 2) {
                const raw = unesc(s.slice(i + 2, close));
                if (looksLikeLatexMath(raw)) {
                  scanned += keep(renderMath(raw, false));
                  i = close + 2;
                  continue;
                }
              }
            }
            const rest = s.slice(i + 1);
            const ent = rest.match(CM_ESC_ENTITY_RE);
            if (ent) {
              scanned += keep(ent[0]);
              i += 1 + ent[0].length;
              continue;
            }
            if (CM_ESC_PUNCT_RE.test(next)) {
              scanned += keep(next);
              i += 2;
              continue;
            }
          }
          if (ch === "$") {
            if (s[i + 1] === "$") {
              const close = findDoubleDollarClose(s, i + 2);
              if (close > i + 2) {
                const raw = unesc(s.slice(i + 2, close));
                if (raw.trim()) {
                  scanned += keep(renderMath(raw, true, true));
                  i = close + 2;
                  continue;
                }
              }
              scanned += "$$";
              i += 2;
              continue;
            }
            if (!(i > 0 && /[A-Za-z0-9_]/.test(s[i - 1])) && i + 1 < s.length && !/\s/.test(s[i + 1])) {
              const close = findDollarClose(s, i + 1);
              if (close > i + 1) {
                const raw = unesc(s.slice(i + 1, close));
                const looksLikeCurrencyProse = !raw.includes("\\") && /^\d[\d,]*(?:\.\d+)?\s+[A-Za-z\u4e00-\u9fff]{2,}/.test(raw);
                if (!looksLikeCurrencyProse) {
                  scanned += keep(renderMath(raw, false));
                  i = close + 1;
                  continue;
                }
              }
            }
          }
          scanned += ch;
          i++;
        }
        let r = (rich?.inline(scanned, keep) ?? scanned)
          .replace(/\*\*([^*\n]+)\*\*/g, "<strong>$1</strong>")
          .replace(/!\[([^\]\n\u0001]*)\]\((https?:\/\/(?:[^()\s"\u0001]|\([^()\s"\u0001]*\))+)\)/g, (_, alt, u) => {
            if (externalContent) return alt || "图片";
            return keep(remoteImage(unesc(u), alt));
          })
          .replace(/!\[([^\]\n\u0001]*)\]\((?:file:\/\/)?((?:\/|~\/)[^)\s"#\u0001]+)(?:#[^)\s"\u0001]*)?\)/g, (_, alt, p) => {
            if (externalContent) return alt || "图片";
            p = unesc(p).replace(/:\d+(?:[-:]\d+)?$/, "");
            try { p = decodeURI(p); } catch {}
            const ep = esc(p);
            if (!imagePattern.test(p)) return keep(`<a ${fileLinkAttrs(p, ep, ep)}>${alt || ep}</a>`);
            return keep(localImage(p, alt));
          })
          .replace(/!\[([^\]\n\u0001]*)\]\(((?:[^()\s"\u0001]|\([^()\s"\u0001]*\))+)\)/g, (match, alt, src) => {
            if (!fileImage || externalContent) return match;
            const image = previewImage(unesc(src), alt);
            return image ? keep(image) : match;
          })
          .replace(/\[([^\]\n]+)\]\((https?:\/\/(?:[^()\s"\u0001]|\([^()\s"\u0001]*\))+)\)/g, (_, l, u) => keep(`<a href="${u}" target="_blank" rel="noopener noreferrer">${linkLabel(l)}</a>`))
          .replace(/(?<!!)\[([^\]\n]+)\]\((#\/inbox\/[^()\s\u0001]+)\)/g, (match, label, href) =>
            !externalContent && inboxLink(href) ? keep(`<a href="${href}">${linkLabel(label)}</a>`) : match)
          // [MergeStatus.tsx](file:///…/MergeStatus.tsx#L67-L84): the name, opening the file.
          .replace(/\[([^\]\n]+)\]\((?:file:\/\/)?((?:\/|~\/)[^)\s"#\u0001]+)(?:#[^)\s"\u0001]*)?\)/g, (_, label, p) => {
            if (externalContent) return label;
            p = unesc(p).replace(/:\d+(?:[-:]\d+)?$/, "");
            try { p = decodeURI(p); } catch {}
            const ep = esc(p);
            return keep(`<a ${fileLinkAttrs(p, ep, ep)}>${linkLabel(label)}</a>`);
          })
          .replace(/(?<!!)\[([^\]\n]+)\]\((?![\/#?]|~\/|[\w+.-]+:)([^()\s"#?\u0001]+)(?:#[^()\s"\u0001]*)?\)/g, (match, label, p) => {
            if (!relativeFiles || externalContent) return match;
            p = relativeFileTarget(unesc(p));
            if (!p) return match;
            return keep(`<a class="fpath" href="#" data-relative-file="${esc(p)}">${linkLabel(label)}</a>`);
          });
        r = replaceBareLinks(r, keep)
          .replace(filePattern, (_, pre, p) => {
            if (externalContent) return pre + p;
            const rawP = unesc(p);
            return `${pre}${keep(`<a ${fileLinkAttrs(rawP, p, "打开这个文件")}>${p}</a>`)}`;
          });
        r = (rich?.highlight(r, keep) ?? r)
          // *italic* and _italic_, after links so a URL's or path's * and _ stay
          // as they are; not inside a word (2*3*4, snake_case) or around spaces (a * b).
          .replace(/(?<![A-Za-z0-9*])\*(?![\s*])([^*\n]*?[^\s*])\*(?![A-Za-z0-9*])/g, "<em>$1</em>")
          .replace(/(?<![\p{L}\p{N}_])_(?![\s_])([^_\n]*?[^\s_])_(?![\p{L}\p{N}_])/gu, "<em>$1</em>");
        while (r.includes("\u0001")) r = r.replace(/\u0001(\d+)\u0001/g, (_, n) => stash[+n]);
        return r;
      };
      const out = [];
      let list = null, para = [];
      const flushPara = () => { if (para.length) { out.push(`<p>${para.map(({ line, n }) => sourceLines ? `<span${attrs(n)}>${inline(line)}</span>` : inline(line)).join("<br>")}</p>`); para = []; } };
      const flushList = () => { if (list) { out.push(`<${list.tag}${list.start > 1 ? ` start="${list.start}"` : ""}>${list.items.map(({ line, n }) => rich ? rich.listItem(line, inline) : `<li${attrs(n)}>${inline(line)}</li>`).join("")}</${list.tag}>`); list = null; } };
      // A GFM table: a | row, a |---| row, then more | rows.
      const cells = (row) => row.trim().replace(/^\|/, "").replace(/\|$/, "").split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, "|"));
      const isSep = (row) => /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/.test(row) && row.includes("-");
      const lines = text.split("\n");
      const details = rich?.detailsBlocks(lines);
      let offset = 0;
      const source = lines.map((line, i) => {
        const n = i + 1 + offset;
        if (spans) {
          for (const match of line.matchAll(/\u0000(\d+)\u0000/g)) {
            const index = +match[1], extra = spans.get(index) || 0;
            blocks[index] = blocks[index].replace(/^<[a-z][^\s>]*/i, "$&" + attrs(i + 1 + offset, i + 1 + offset + extra));
            offset += extra;
          }
        }
        return n;
      });
      for (let li = 0; li < lines.length; li++) {
        const line = lines[li], n = source[li];
        let m;
        if (details?.has(li)) { flushPara(); flushList(); out.push(details.get(li)); continue; }
        if (line.includes("|") && li + 1 < lines.length && isSep(lines[li + 1]) && lines[li + 1].includes("|")) {
          flushPara(); flushList();
          const head = cells(line);
          const align = cells(lines[li + 1]).map((c) => {
            if (c.endsWith(":")) return c.startsWith(":") ? "center" : "right";
            return session && c.startsWith(":") ? "left" : "";
          });
          const rows = [], rowSources = [];
          li += 2;
          while (li < lines.length && !details?.has(li) && lines[li].includes("|") && lines[li].trim()) {
            rows.push(cells(lines[li]));
            rowSources.push(source[li]);
            li++;
          }
          li--;
          const numeric = session ? head.map((_, k) => {
            const values = rows.map((row) => row[k]).filter(Boolean);
            return values.length > 0 && values.every((value) => TABLE_NUMBER.test(value));
          }) : [];
          const td = (tag, c, k) => {
            const direction = align[k] || (numeric[k] ? "right" : "");
            return `<${tag}${numeric[k] ? ' class="md-number"' : ""}${direction ? ` style="text-align:${direction}"` : ""}>${inline(c)}</${tag}>`;
          };
          const body = rows.map((row, i) => `<tr${attrs(rowSources[i])}>${head.map((_, k) => td("td", row[k] || "", k)).join("")}</tr>`).join("");
          out.push(`<div class="md-table" tabindex="0" role="region" aria-label="数据表格"><table><thead><tr${attrs(n)}>${head.map((c, k) => td("th", c, k)).join("")}</tr></thead><tbody>${body}</tbody></table></div>`);
          continue;
        }
        if (/^\u0000\d+\u0000$/.test(line.trim())) { flushPara(); flushList(); out.push(line.trim()); continue; }
        if (/^\s{0,3}([-*_])(\s*\1){2,}\s*$/.test(line)) { flushPara(); flushList(); out.push(`<hr${attrs(n)}>`); continue; }
        if ((m = line.match(/^(#{1,4})\s+(.*)$/))) { flushPara(); flushList(); const h = session ? m[1].length : Math.min(m[1].length + 1, 4); out.push(`<h${h}${attrs(n)}>${inline(m[2])}</h${h}>`); continue; }
        if ((m = line.match(/^\s*[-*•]\s+(.*)$/)) || (m = line.match(/^\s*\d+[.)]\s+(.*)$/))) {
          const tag = /^\s*\d/.test(line) ? "ol" : "ul";
          flushPara();
          // "2." after a few bullets carries on the numbering, as the agent wrote it.
          if (!list || list.tag !== tag) { flushList(); list = { tag, items: [], start: parseInt(line) || 1 }; }
          list.items.push({ line: m[1], n });
          continue;
        }
        if ((m = line.match(session ? QUOTE_LINE : /^&gt;\s?(.*)$/))) {
          flushPara(); flushList();
          const quote = [m[1]], callout = rich?.calloutMarker(m[1]);
          if (session || callout) {
            while ((m = lines[li + 1]?.match(QUOTE_LINE))) {
              quote.push(m[1]);
              li++;
            }
          }
          out.push(callout ? rich.callout(callout, quote.slice(1), inline) : `<blockquote${attrs(n, source[li])}>${quote.map(inline).join("<br>")}</blockquote>`);
          continue;
        }
        if (!line.trim()) { flushPara(); flushList(); continue; }
        flushList();
        para.push({ line, n });
      }
      flushPara(); flushList();
      return out.join("").replace(/\u0000(\d+)\u0000/g, (_, n) => blocks[+n]);
    }
    return md;
  }

  window.collieMarkdown = { createRenderer, esc, unesc, inboxLink, replaceBareLinks, replaceBareURLs };
})();
