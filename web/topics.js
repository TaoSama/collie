// Topics and goals (话题与目标), the pure part: what the browser reads out
// of memory/okr.md and the hub's topic list, and the markup it draws from
// them. app-topics.js puts it on the page while the hub setting is on.
(() => {
  "use strict";
  const COLORS = 6;
  const STATE_LABEL = { pending: "待拍板", doing: "进行中", done: "已完成" };
  // How full an unfinished key result's ring is when it gives no number.
  const RING = { doing: 0.55, ready: 0.3 };
  const CUE_MAX = 8;
  const SUMMARY_MAX = 64;

  // The color a topic's name hashes to (the hub's FNV-1a), for a topic the
  // hub no longer lists: older chat loaded from history.
  function colorOf(name) {
    let h = 0x811c9dc5;
    for (const b of new TextEncoder().encode(String(name))) h = Math.imul(h ^ b, 0x01000193) >>> 0;
    return (h % COLORS) + 1;
  }

  // memory/okr.md: a "## " heading per objective, "- [ ] / [~] / [x]" lines
  // for its key results, "**title**：detail", "触发：condition", and a link to
  // a topic as "（话题：name）" at the end.
  function parseOKR(md) {
    const objs = [];
    let cur = null, line = 0;
    for (const raw of String(md || "").split("\n")) {
      line++;
      const t = raw.trim();
      if (/^#{2,3}\s/.test(t)) { cur = { title: t.replace(/^#+\s*/, ""), line, items: [] }; objs.push(cur); continue; }
      const m = raw.match(/^\s*[-*+]\s+`?\[([ xX~/])\]`?\s+(.+)$/);
      if (!m || !cur) continue;
      const status = /x/i.test(m[1]) ? "done" : /[~/]/.test(m[1]) ? "doing" : "todo";
      let topic = "";
      const body = m[2].replace(/[（(]话题[:：]\s*(.+?)[）)]\s*$/, (_, n) => { topic = n.trim(); return ""; }).trim();
      const bm = body.match(/^\*\*(.+?)\*\*(?:\s*[:：]\s*(.*))?$/);
      const title = (bm ? bm[1] : body.split("：")[0]).trim();
      const detail = (bm ? bm[2] || "" : body.split("：").slice(1).join("：")).trim();
      const trig = (detail.match(/触发[:：]\s*(.+)$/) || [])[1] || "";
      const state = status === "done" ? "done" : status === "doing" ? "doing"
        : /已就绪|可启动|ready/i.test(trig || detail) ? "ready" : /待确认|待拍板|拍板/.test(detail) ? "confirm" : "waiting";
      const pct = detail.match(/(\d{1,3})\s*%/), frac = detail.match(/(\d+)\s*\/\s*(\d+)/);
      const progress = state === "done" ? 1 : pct ? Math.min(1, +pct[1] / 100)
        : frac && +frac[2] > 0 ? Math.min(1, frac[1] / frac[2]) : RING[state] || 0;
      const shortTrig = trig.replace(/[（(].*$/, "");
      const cue = { done: "已完成", doing: "推进中", ready: "条件已就绪", confirm: "待确认" }[state]
        || (shortTrig.length > CUE_MAX ? shortTrig.slice(0, CUE_MAX) + "…" : shortTrig);
      cur.items.push({ title, detail, status, state, progress, cue, line, topic });
    }
    const rank = { doing: 0, ready: 1, confirm: 2, waiting: 2, done: 3 };
    for (const o of objs) {
      o.items.sort((a, b) => rank[a.state] - rank[b.state] || a.line - b.line);
      o.done = o.items.filter((i) => i.status === "done").length;
    }
    const kept = objs.filter((o) => o.items.length);
    return { objs: kept, open: kept.reduce((s, o) => s + o.items.length - o.done, 0) };
  }

  // The topics the chat shows: the hub's list, plus older ones the loaded
  // history carries. Each knows the entries of it that are loaded.
  function buildTopics(views, entries) {
    const topics = new Map();
    for (const v of views || []) topics.set(v.name, { ...v, ids: [], latestEntry: null });
    for (const e of entries || []) {
      if (!e?.topic || e.removed) continue;
      let t = topics.get(e.topic);
      if (!t) {
        t = { name: e.topic, color: colorOf(e.topic), state: "done", count: 0, latest: e.at, ids: [], latestEntry: null, old: true };
        topics.set(e.topic, t);
      }
      if (!t.ids.includes(e.id)) t.ids.push(e.id);
      t.latestEntry = e;
      if (t.old) t.count = t.ids.length;
    }
    return topics;
  }
  // Waiting on the human first, then by latest activity.
  const activeTopics = (topics) => [...topics.values()].filter((t) => t.state !== "done")
    .sort((a, b) => (a.state === "pending" ? 0 : 1) - (b.state === "pending" ? 0 : 1) || Date.parse(b.latest) - Date.parse(a.latest));
  const doneTopics = (topics) => [...topics.values()].filter((t) => t.state === "done")
    .sort((a, b) => Date.parse(b.latest) - Date.parse(a.latest));
  const summary = (e) => String(e?.text || "").replace(/\*\*|`/g, "").split("\n")[0].slice(0, SUMMARY_MAX);

  // Markup. esc escapes text for HTML.
  const tone = (t) => `style="--tc:var(--topic-${Number(t.color) || 1})"`;
  const dot = (t) => `<span class="pt-dot" ${tone(t)}></span>`;
  const cue = (t) => `<span class="pt-cue${t.state === "pending" ? " is-pending" : ""}">${STATE_LABEL[t.state] || ""}</span>`;
  function ring(it) {
    if (it.state === "done") return `<svg class="pt-ring is-done" viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="5.4"/><path d="M3.7 6.1l1.5 1.5 3.1-3.2"/></svg>`;
    const r = 4.6, c = 2 * Math.PI * r;
    return `<svg class="pt-ring is-${it.state}" viewBox="0 0 12 12" aria-hidden="true"><circle class="tr" cx="6" cy="6" r="${r}"/><circle class="fl" cx="6" cy="6" r="${r}" stroke-dasharray="${(c * it.progress).toFixed(2)} ${c.toFixed(2)}"/></svg>`;
  }

  // The task panel's 目标 tab: an objective a group, its key results with a
  // ring; one linked to a topic opens the topic, the others their line in okr.md.
  function goalsHTML(okr, topics, esc) {
    if (okr.error) return `<div class="tp-empty" role="status">读取失败：${esc(okr.error)}</div>`;
    if (!okr.loaded) return `<div class="tp-empty" role="status">加载中…</div>`;
    const objs = okr.objs || [];
    const groups = objs.map((o) => `<section class="ptg-obj"><div class="ptg-h"><button type="button" class="ptg-t" data-pt-okr="${o.line}" title="在 okr.md 中查看">${esc(o.title)}</button><small>${o.done}/${o.items.length}</small></div>${o.items.map((it) => {
      const t = it.topic && topics.get(it.topic);
      const act = t ? `data-pt-open="${esc(t.name)}" title="读话题「${esc(t.name)}」"` : `data-pt-okr="${it.line}" title="在 okr.md 中查看"`;
      return `<button type="button" class="ptg-kr is-${it.state}" ${act}>${ring(it)}<span class="ptg-kr-t">${esc(it.title)}</span>${t ? dot(t) : ""}<span class="pt-cue${it.state === "confirm" ? " is-pending" : ""}">${esc(it.cue)}</span></button>`;
    }).join("")}</section>`).join("");
    const empty = groups ? "" : `<div class="tp-empty">还没有目标<span>Collie 会把你定的目标记在 memory/okr.md，一个目标一组。</span></div>`;
    const foot = okr.exists ? `<div class="ptg-foot"><button type="button" data-pt-okr="1" class="mono">okr.md</button><span aria-hidden="true">·</span><button type="button" data-pt-okr-done class="pt-link">已归档 <span class="mono">okr-done.md</span></button></div>` : "";
    return `<div class="ptg">${groups}${empty}${foot}</div>`;
  }

  // The bar above the composer: 全部, a chip per active topic, the color
  // toggle and the full list folded under 话题 N.
  const ICON = (d) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${d}"/></svg>`;
  const EYE_ON = "M2 12s3.6-6 10-6 10 6 10 6-3.6 6-10 6S2 12 2 12zM12 9.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5";
  const EYE_OFF = "M3 3l18 18M10.6 6.1A10.6 10.6 0 0 1 12 6c6.4 0 10 6 10 6a17 17 0 0 1-3 3.6M6.6 6.6A17 17 0 0 0 2 12s3.6 6 10 6a10 10 0 0 0 4.4-1";
  const UP = "M7 14l5-5 5 5", DOWN = "M7 10l5 5 5-5";
  function barHTML(topics, { filter = "", open = false, washes = true, shown = 0 }, esc) {
    const act = activeTopics(topics), hist = doneTopics(topics);
    const chip = (t) => `<button type="button" class="ptx-chip${filter === t.name ? " on" : ""}" data-ptx-filter="${esc(t.name)}" ${tone(t)} aria-pressed="${filter === t.name}"><span>${esc(t.name)}</span></button>`;
    // A finished topic is mostly out of the chat window: read it in the panel.
    const row = (t) => `<button type="button" class="pt-row" ${t.state === "done" ? "data-pt-open" : "data-ptx-filter"}="${esc(t.name)}">${dot(t)}<span class="pt-row-main"><span class="pt-row-title">${esc(t.name)}</span><span class="pt-row-sub">${esc(summary(t.latestEntry))}</span></span>${cue(t)}</button>`;
    const sec = (label, list) => list.length ? `<div class="ptx-bar-sec"><div class="ptx-bar-sh">${label} <small>${list.length}</small></div>${list.map(row).join("")}</div>` : "";
    const t = filter && topics.get(filter);
    const note = t ? `<div class="ptx-bar-note" ${tone(t)}>${dot(t)}<span>只看「${esc(t.name)}」· ${shown} 条</span><span class="spacer"></span><button type="button" class="pt-link" data-pt-open="${esc(t.name)}">在面板里读</button><button type="button" class="pt-link" data-ptx-filter="">看全部</button></div>` : "";
    const panel = open ? `<div class="ptx-bar-panel">${sec("待拍板", act.filter((x) => x.state === "pending"))}${sec("进行中", act.filter((x) => x.state === "doing"))}${sec("已完成", hist)}</div>` : "";
    return `${panel}${note}<div class="ptx-bar-row"><button type="button" class="ptx-chip ptx-all${filter ? "" : " on"}" data-ptx-filter="" aria-pressed="${!filter}">全部</button><div class="ptx-chips">${act.map(chip).join("")}</div><button type="button" class="ptx-eye${washes ? "" : " off"}" data-ptx-eye aria-pressed="${!washes}" title="${washes ? "隐藏" : "显示"}话题色底" aria-label="${washes ? "隐藏" : "显示"}话题色底">${ICON(washes ? EYE_ON : EYE_OFF)}</button><button type="button" class="ptx-more" data-ptx-bar-toggle aria-expanded="${open}">话题 ${topics.size}${ICON(open ? DOWN : UP)}</button></div>`;
  }

  // A file in memory as read-only source lines, the given one marked.
  function sourceHTML(name, text, line, esc) {
    const note = `memory/${esc(name)} · Collie 维护，人可以直接改${name === "okr.md" ? " · 完成超过 3 天的条目由 Dream 归档" : ""}`;
    const lines = String(text || "").split("\n").map((l, i) => `<span class="pt-src-l${i + 1 === line ? " on" : ""}" data-n="${i + 1}">${esc(l) || " "}</span>`).join("");
    return `<div class="pt-run-meta">${note}</div><pre class="pt-src">${lines}</pre>`;
  }

  window.collieTopics = { COLORS, STATE_LABEL, colorOf, parseOKR, buildTopics, activeTopics, doneTopics, summary, dot, cue, goalsHTML, barHTML, sourceHTML };
})();
