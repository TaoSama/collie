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

  window.collieRichContent = { fence, inline, highlight, listItem, calloutMarker, callout, detailsBlocks };
})();
