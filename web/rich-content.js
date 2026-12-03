(() => {
  "use strict";
  const { esc } = window.collieMarkdown;
  const icon = (name) => window.collieIcons?.svg(name) || "";
  const CALLOUT = {
    NOTE: ["备注", "file-text"], TIP: ["提示", "zap"], IMPORTANT: ["重要", "info"],
    WARNING: ["警告", "alarm-clock"], CAUTION: ["谨慎", "shield-check"],
  };
  const STEPS = { done: ["已完成", "check"], failed: ["失败", "x"], running: ["进行中", ""], pending: ["待开始", ""] };

  function fence(info, source) {
    const [kind, ...label] = info.trim().split(/\s+/);
    if (!source.trim()) return "";
    const title = label.join(" ");
    if (kind === "mermaid" || kind === "svg" || kind === "html-card") {
      const card = kind === "html-card" ? "html" : kind;
      const heading = title || { mermaid: "图表", svg: "矢量图", html: "HTML 卡片" }[card];
      return `<figure class="rich-card" data-rich-card="${card}">
        <figcaption>${esc(heading)}${kind === "mermaid" ? `<button type="button" data-rich-expand aria-label="放大图表" title="放大图表">${icon("maximize-2")}</button>` : ""}</figcaption>
        <div class="rich-canvas"></div><pre class="rich-source" hidden>${esc(source)}</pre>
      </figure>`;
    }
    if (kind !== "kpi" && kind !== "timeline") return "";
    const rows = source.trim().split("\n").filter((line) => line.trim()).map((line) => line.split(/(?<!\\)\|/).map((cell) => cell.trim().replace(/\\\|/g, "|")));
    if (kind === "kpi" && rows.every((row) => row.length >= 2 && row.length <= 3)) {
      return `<dl class="rich-kpi">${rows.map(([name, value, note]) =>
        `<div><dt>${esc(name)}</dt><dd>${esc(value)}</dd>${note ? `<dd class="rich-kpi-note">${esc(note)}</dd>` : ""}</div>`).join("")}</dl>`;
    }
    if (kind === "timeline" && rows.every(([state, line, extra]) => Object.hasOwn(STEPS, state) && line && extra === undefined)) {
      return `<ol class="rich-timeline">${rows.map(([state, line]) => {
        const [label, glyph] = STEPS[state];
        return `<li data-step="${state}"${state === "running" ? ' aria-current="step"' : ""}><span class="rich-step" aria-hidden="true">${icon(glyph)}</span><strong>${label}</strong><span>${esc(line)}</span></li>`;
      }).join("")}</ol>`;
    }
    return "";
  }

  function inline(text, keep) {
    return text
      .replace(/&lt;kbd&gt;([^\u0001\n]+?)&lt;\/kbd&gt;/gi, (_, value) => keep(`<kbd>${value}</kbd>`))
      .replace(/\[\[([^|\]\u0001\n]+)\|([^\]\u0001\n]+)\]\]/g,
        (_, label, detail) => keep(`<button class="rich-entity" type="button" data-rich-entity="${detail}">${icon("file-text")}<span>${label}</span></button>`));
  }

  function highlight(text, keep) {
    return text.replace(/(?<![\p{L}\p{N}_=])==(?=[^=\s\u0001])([^=\u0001\n]*?[^=\s\u0001])==(?![\p{L}\p{N}_=])/gu,
      (_, value) => keep(`<mark class="rich-mark">${value}</mark>`));
  }

  function listItem(text, inlineText) {
    const task = text.match(/^\[([ xX])\](?:\s+|$)(.*)/);
    if (!task) return `<li>${inlineText(text)}</li>`;
    return `<li class="rich-task"><input type="checkbox" disabled${task[1] !== " " ? " checked" : ""} aria-label="${task[1] !== " " ? "已完成" : "待完成"}"><span>${inlineText(task[2])}</span></li>`;
  }

  function calloutMarker(line) {
    const marker = line.match(/^\[!([A-Z]+)\]\s*(.*)$/i);
    const tone = marker?.[1].toUpperCase();
    return Object.hasOwn(CALLOUT, tone) ? { tone, first: marker[2] } : null;
  }

  function callout({ tone, first }, body, inlineText) {
    const [label, glyph] = CALLOUT[tone];
    if (first) body.unshift(first);
    return `<aside class="rich-callout" data-tone="${tone.toLowerCase()}"><strong>${icon(glyph)}${label}</strong>${body.length ? `<div>${body.map(inlineText).join("<br>")}</div>` : ""}</aside>`;
  }

  // The input is already escaped and fences are opaque placeholders.
  function detailsBlocks(lines) {
    const openTag = /^ {0,3}&lt;details( open)?&gt;[ \t]*(.*?)\s*$/;
    const summaryTag = /^ {0,3}&lt;summary&gt;(.*?)&lt;\/summary&gt;\s*$/;
    const closeTag = /^ {0,3}&lt;\/details&gt;\s*$/;
    const stack = [], matches = new Map();
    for (let i = 0; i < lines.length; i++) {
      const open = openTag.exec(lines[i]);
      if (open) {
        const separate = !open[2];
        const title = summaryTag.exec(separate ? lines[i + 1] : open[2])?.[1];
        const valid = Boolean(title?.trim()) && !title.includes("\u0000");
        stack.push({ start: i, separate, title, open: !!open[1], valid });
        if (valid && separate) i++;
      } else if (closeTag.test(lines[i]) && stack.length) {
        const block = stack.pop();
        if (block.valid) matches.set(block.start, { ...block, end: i });
      }
    }
    const blocks = new Map();
    for (const { start, end, separate, title, open } of matches.values()) {
      if (stack.length && start >= stack[0].start) continue;
      blocks.set(start, `<details class="rich-details"${open ? " open" : ""}><summary>${icon("chevron-right")}<span>${title}</span></summary><div class="rich-details-body">`);
      if (separate) blocks.set(start + 1, "");
      blocks.set(end, "</div></details>");
    }
    return blocks;
  }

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
  window.collieMarkdownMath = { extractMathBlocks, looksLikeLatexMath, renderMath, findLatexClose, findDoubleDollarClose, findDollarClose };
  window.collieRichContent = { fence, inline, highlight, listItem, calloutMarker, callout, detailsBlocks };
})();
