collieApp.register(function* (shared) {
  "use strict";
  yield {
    get ICON_MORE() { return ICON_MORE; },
    get drawThread() { return drawThread; },
    get drawFallback() { return drawFallback; },
    get drawLive() { return drawLive; },
    get readDialog() { return readDialog; },
    get refreshChatAsk() { return refreshChatAsk; },
    get FILE_RE() { return FILE_RE; },
    get detectCodeLang() { return detectCodeLang; },
    get highlightCode() { return highlightCode; },
    get HL_MAX_BYTES() { return HL_MAX_BYTES; },
    get HL_MAX_LINES() { return HL_MAX_LINES; },
  };

  const ICON_STEPS = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3.5l8.5 4.5-8.5 4.5L3.5 8z"/><path d="M3.5 12l8.5 4.5 8.5-4.5"/><path d="M3.5 16l8.5 4.5 8.5-4.5"/></svg>`;
  const ICON_MORE = `<svg class="chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6l6 6-6 6"/></svg>`;
  function drawThread(msgs, el = (0, shared.$)("#thread"), empty = "还没有对话。发一条消息开始吧。") {
    const rest = el._restore;
    // Just opened: start at the latest message, unless restoring a scroll position.
    const was = rest ? !!rest.atBottom : (el._fresh || (0, shared.nearBottom)(el) || !el.childElementCount);
    if (msgs.length) el._fresh = false;
    const open = new Set((0, shared.$$)("details[data-i][open]", el).map((d) => d.dataset.i));
    const pane = el.id === "thread" && shared.find?.(shared.current);
    const worker = (pane ? (0, shared.isWorker)?.(pane.name) : el._historyWorker) && window.collieWorkerTurns;
    const plan = worker ? worker.plan(msgs, el._workerStatus || pane?.status) : null;
    if (worker) worker.bind(el, msgs, plan.receipts);
    if (!msgs.length) { el.innerHTML = `<div class="thread-empty">${empty}</div>`; el._sig = ""; el._blocks = null; return; }
    // A finished turn (the agent says when) folds what came before its answer,
    // what it said on the way and the tools it ran, into one line with the
    // time it took: first step → [end, ms].
    const turns = new Map();
    for (let j = 0, s = 0; !worker && j < msgs.length; j++) {
      if (msgs[j].kind === "user") s = j + 1;
      if (!msgs[j].turn_ms) continue;
      const kind = msgs[j].kind;
      let end = kind === "assistant" || kind === "ask" ? j : j + 1;
      if (kind === "ask" && end > s && msgs[end - 1].kind === "assistant") end--;
      if (end > s) turns.set(s, [end, msgs[j].turn_ms]);
      s = j + 1;
    }
    let html = "", i = 0;
    // The messages up to to, as blocks; a finished turn's steps (only at the
    // top level) become one block.
    function walk(to, top, skip) {
      const blocks = [];
      const cut = () => { if (html) blocks.push(html); html = ""; };
      const appendReceipt = (index) => {
        const receipt = top && plan?.receipts.get(index);
        if (receipt) { html += worker.receipt(receipt, index, open.has("files" + index)); cut(); }
      };
      while (i < to) {
        if (i === skip) { i++; continue; }
        const m = msgs[i];
        const group = top && plan?.turns.get(i);
        if (group) {
          const key = "turn" + i;
          const body = walk(group.end, false, group.running ? group.current : undefined).join("");
          const runningStep = group.running && group.current !== undefined;
          const finishedSteps = group.steps - Number(runningStep);
          const label = group.running
            ? (finishedSteps ? `已执行 ${finishedSteps} 个步骤` : "过程说明")
            : (group.ms ? `已工作 ${(0, shared.took)(group.ms)}` : "已工作");
          if (body) {
            html += `<details class="turn worker-turn" data-i="${key}" ${open.has(key) ? "open" : ""}><summary>${ICON_STEPS}<span>${label}</span>${ICON_MORE}</summary><div class="turn-body">${body}</div></details>`;
            cut();
          }
          for (const row of worker.failureRows(group)) { html += row; cut(); }
          if (runningStep) {
            html += worker.live(msgs[group.current], group.current, open.has(String(group.current)));
            cut();
          } else {
            // Tool-only turns place their file list below the folded steps.
            appendReceipt(i - 1);
          }
          continue;
        }
        const turn = top && turns.get(i);
        if (turn) {
          const key = "turn" + i, body = walk(turn[0], false).join("");
          html += `<details class="turn" data-i="${key}" ${open.has(key) ? "open" : ""}><summary>${ICON_STEPS}<span class="n">已工作 ${(0, shared.took)(turn[1])}</span>${ICON_MORE}</summary>
            <div class="turn-body">${body}</div></details>`;
          cut();
          continue;
        }
        if (m.kind === "tool") {
          // Keep the current work or a failure visible when the run folds.
          const start = i;
          i++;
          while (i < to && msgs[i].kind === "tool" && i !== skip && !(top && (turns.has(i) || plan?.turns.has(i)))) i++;
          const run = msgs.slice(start, i);
          // Existing nodes only report output and errors.
          const pending = worker?.pending || ((t) => !t.tool_done && !t.error && !t.output);
          const row = (t, k) => {
            const cls = t.error ? "err" : (pending(t) ? "pending" : "");
            return `<details class="tool ${cls}" data-i="${k}" ${open.has(String(k)) ? "open" : ""}>`
              + `<summary><span class="tname">${(0, shared.esc)(t.name)}</span><span class="targ">${(0, shared.esc)(t.input)}</span>${worker && t.error ? '<span class="worker-tool-error">失败</span>' : ""}</summary>`
              + (t.output ? `<pre>${(0, shared.esc)(t.output)}</pre>` : "") + (worker ? worker.toolLinks(t, k) : "") + `</details>`;
          };
          if (((!worker || top) && run.length <= 3) || !shared.prefs.fold()) {
            html += `<div class="tools">${run.map((t, k) => row(t, start + k)).join("")}</div>`;
            cut();
            continue;
          }
          const key = "run" + start;
          const names = [...new Set(run.map((t) => t.name))].slice(0, 4).join("、");
          let runningIndex, failureIndex, errs = 0;
          run.forEach((t, k) => {
            if (pending(t)) runningIndex = k;
            if (t.error) { failureIndex = k; errs++; }
          });
          const featured = worker && !top ? -1 : runningIndex ?? failureIndex ?? run.length - 1;
          html += `<div class="tools"><details class="toolrun" data-i="${key}" ${open.has(key) ? "open" : ""}>
            <summary><span class="n">${run.length} 个步骤</span><span class="targ">${(0, shared.esc)(names)}${errs ? ` · <b class="errs">${errs} 个出错</b>` : ""}</span></summary>
            <div class="toolrun-body">${run.map((t, k) => k === featured ? "" : row(t, start + k)).join("")}</div>
          </details>${featured < 0 ? "" : row(run[featured], start + featured)}</div>`;
          cut();
          continue;
        }
        if (m.kind === "ask" && m.name === "recap") {
          html += `<div class="recap-note">${(0, shared.esc)(m.input)}</div>`;
          cut();
          appendReceipt(i);
          i++;
          continue;
        }
        if (m.kind === "ask") {
          // A question to you: AskUserQuestion is answered in the app it runs
          // in; the Claude app's end-of-turn buttons just send their label.
          const later = msgs.slice(i + 1).some((x) => x.kind === "user");
          const box = m.name === "wrap_up";
          const open = box ? !later : !m.output;
          const opts = (m.options || []).map((o) => box && open
            ? `<button type="button" class="btn small" data-act="ask-reply" data-text="${(0, shared.esc)(o)}">${(0, shared.esc)(o)}</button>`
            : `<span class="opt">${(0, shared.esc)(o)}</span>`).join("");
          html += `<div class="ask-card ${open ? "open" : ""}">`
            + (m.input ? `<div class="recap">${(0, shared.esc)(m.input)}</div>` : "")
            + `<div class="q"><span class="dot ${open ? "blocked" : "unknown"}"></span>${(0, shared.esc)(m.text)}</div>`
            + (opts ? `<div class="opts">${opts}</div>` : "")
            + (m.output ? `<div class="answer">${(0, shared.esc)(m.output)}</div>`
              : open && !box ? (el.id === "x-thread" && /^cd-/.test(shared.extCur || "")
                ? `<div class="where"><button type="button" class="btn small" data-act="ask-reveal">去 Claude 桌面版回答</button><span>这个对话框只能在电脑上答</span></div>`
                : el.id === "thread" ? "" : `<div class="where">在电脑上的会话里回答</div>`) : "")
            + `</div>`;
          cut();
          appendReceipt(i);
          i++;
          continue;
        }
        html += m.kind === "user"
          ? `<div class="msg user${m.sending ? " sending" : ""}">${(0, shared.userText)(m.text)}</div>`
          : `<div class="msg assistant${top ? " session-markdown" : ""}${top && worker && (m.turn_ms || m.turn_done || plan.receipts.has(i)) ? " worker-turn-answer" : ""}">${(0, shared.md)(m.text, { session: top, rich: true })}</div>`;
        cut();
        appendReceipt(i);
        i++;
      }
      return blocks;
    }
    const blocks = walk(msgs.length, true);
    const earlier = el._earlier;
    if (earlier?.loading) blocks.unshift(`<div class="earlier-row">加载中…</div>`);
    const sig = blocks.join("");
    if (sig === el._sig) return;
    el._sig = sig;
    const old = el._blocks;
    if (old && el.children.length === old.length && el.lastElementChild === el._last) {
      // Keep what did not change (and its open/closed state); redraw from
      // the first block that did.
      let k = 0;
      while (k < old.length && k < blocks.length && old[k] === blocks[k]) k++;
      while (el.children.length > k) el.lastElementChild.remove();
      el.insertAdjacentHTML("beforeend", blocks.slice(k).join(""));
    } else {
      el.innerHTML = sig;
    }
    el._blocks = blocks; el._last = el.lastElementChild;
    if (worker) syncWorkerStep(el.querySelector(".worker-turn-live"), el._workerLive);
    if (rest && !rest.atBottom) {
      (0, shared.restoreSimpleScroll)((0, shared.scroller)(el), rest);
      if (msgs.length && !el.querySelector(".thread-skel")) el._restore = null;
    } else {
      (0, shared.stick)(el, was);
    }
    // Too short to scroll, with more before it: there is no top to scroll
    // to, so bring the earlier page in now.
    if (earlier?.url && !earlier.loading && !earlier.failed && (0, shared.earlierCursor)(el) > 0) {
      const s = (0, shared.scroller)(el);
      if (s.scrollHeight <= s.clientHeight + 100) setTimeout(() => (0, shared.loadEarlier)(el, earlier));
    }
  }

  function drawFallback(text) {
    const el = (0, shared.$)("#thread");
    const was = (0, shared.nearBottom)(el) || !el.childElementCount;
    const v = (0, shared.find)(shared.current);
    const note = v && v.is_agent ? `${(0, shared.esc)(shared.KIND_LABEL[v.kind] || v.kind)} 还没有可读取的会话记录，先显示终端输出` : "普通终端，这里显示终端输出";
    el.innerHTML = `<div class="fallback-note">${note}</div><pre class="termcard">${(0, shared.esc)((0, shared.cleanLog)(text))}</pre>`;
    (0, shared.stick)(el, was);
  }

  function syncWorkerStep(step, live) {
    const clock = step?.querySelector("[data-turn-at]");
    if (clock) window.collieWorkerTurns.tick(clock);
    const tail = step?.querySelector("[data-turn-tail]");
    const text = live?.status === "working" ? live.tail || "" : "";
    if (tail) {
      if (tail.textContent !== text) tail.textContent = text;
      tail.hidden = !text;
    }
  }

  let lastLive = null;
  function drawLive(l) {
    lastLive = l;
    const box = (0, shared.$)("#live");
    const th = (0, shared.$)("#thread");
    const was = (0, shared.nearBottom)(th);
    th._workerLive = l;
    th.classList.toggle("asking", l.status === "blocked" && !!l.approval);
    let html = "";
    const step = th.querySelector(".worker-turn-live");
    syncWorkerStep(step, l);
    if (l.status === "working" && l.tail && !step) {
      html = `<div class="live-working"><span class="dot working"></span><pre>${(0, shared.esc)(l.tail)}</pre><span class="meta"></span></div>`;
    } else if (l.status === "blocked" && l.approval) {
      const v = (0, shared.find)(shared.current);
      html = askHTML(l.approval, v ? (0, shared.title)(v) : "agent", l.approval_sig);
    }
    // Live updates arrive every second (the agent's clock ticks); redrawing
    // an unchanged card would make it jump. One that changes (the cursor
    // moved, the next question) is redrawn "still", without a second entrance.
    if (html !== box._html) {
      box._html = html;
      const had = !!box.querySelector(".ask");
      box.innerHTML = html;
      if (had) box.querySelector(".ask")?.classList.add("still");
    }
    // The counters tick every second: only their text changes.
    const meta = box.querySelector(".live-working .meta");
    if (meta && meta.textContent !== (l.meta || "")) meta.textContent = l.meta || "";
    box.hidden = !html;
    (0, shared.stick)(th, was);
    (0, shared.flashAsk)();
  }

  // Terminal dialogs arrive hard-wrapped at the terminal's width. Rebuild the
  // paragraphs so the card can use its own width, and find the real question.
  const CJK = /[　-鿿＀-￯]/;
  function readDialog(text) {
    const raw = (text || "").split("\n");
    const ind = (l) => l.match(/^ */)[0].length;
    const filled = raw.filter((l) => l.trim());
    const base = filled.length ? Math.min(...filled.map(ind)) : 0;
    const paras = [];
    let cur = [];
    for (const l of raw) {
      if (l.trim()) cur.push(l);
      else if (cur.length) { paras.push(cur); cur = []; }
    }
    if (cur.length) paras.push(cur);
    // A line that ends mid-word and is followed by a capitalised line is a real
    // line break ("This command requires approval" / "Do you want…"), not a wrap.
    const split = [];
    for (const p of paras) {
      let part = [p[0]];
      for (let k = 1; k < p.length; k++) {
        const prev = p[k - 1].trim(), next = p[k].trim();
        if (ind(p[k]) === ind(p[k - 1]) && /[A-Za-z0-9]$/.test(prev) && /^[A-Z]/.test(next)) { split.push(part); part = []; }
        part.push(p[k]);
      }
      split.push(part);
    }
    let blocks = split.map((p) => {
      const t0 = p[0].trim();
      // Indented deeper than the dialog's text, or a lone path: show as-is.
      if (p.every((l) => ind(l) > base) || (p.length === 1 && /^[~/.][^\s]*$/.test(t0))) {
        const cut = Math.min(...p.map(ind));
        return { code: true, text: p.map((l) => l.slice(cut)).join("\n") };
      }
      let t = "";
      for (const l of p.map((x) => x.trim())) t += !t ? l : (CJK.test(t.slice(-1)) && CJK.test(l[0]) ? "" : " ") + l;
      return { code: false, text: t };
    });
    // Terminal chrome that means nothing in a card.
    // Claude's question box heads itself with tabs ("☐ Color  ✔ Submit").
    blocks = blocks.filter((b) => !/^(←\s*)?[☐☒✔]\s/.test(b.text.trim()));
    blocks = blocks.filter((b, i) => b.code || !(/^tip:/i.test(b.text) ||
      (i === blocks.length - 1 && b.text.split(/\s+/).length <= 3 && !/[.:?？。：]/.test(b.text))));
    // The question is the last sentence ending in "?"; it becomes the title.
    for (let i = blocks.length - 1; i >= 0; i--) {
      const b = blocks[i];
      if (b.code) continue;
      const ms = [...b.text.matchAll(/[^.!?。！？]*[?？]/g)];
      if (!ms.length) continue;
      const m = ms[ms.length - 1];
      const rest = (b.text.slice(0, m.index) + b.text.slice(m.index + m[0].length)).trim();
      const out = blocks.slice();
      if (rest) out[i] = { code: false, text: rest }; else out.splice(i, 1);
      // "Quick safety check: Is this…" → the label adds nothing to a title.
      const q = m[0].trim().replace(/^[^:：?？]{1,24}[:：]\s*(?=\S)/, "");
      return { q, blocks: out };
    }
    // No question: a dialog heads itself with its title ("Update available").
    const head = blocks.findIndex((b) => !b.code);
    if (head < 0) return { q: "要继续吗？", blocks };
    return { q: blocks[head].text, blocks: blocks.filter((_, k) => k !== head) };
  }

  // A calm decision sheet: the question as the title, the dialog's text
  // reflowed under it, the choices as a list.
  function askHTML(a, who, sig) {
    const { q, blocks } = readDialog(a.question);
    const choices = sig ? (a.choices || []) : [];
    const needsSignature = !sig && a.choices?.length;
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${(0, shared.esc)(b.text)}</pre>` : `<p>${(0, shared.esc)(b.text)}</p>`).join("");
    return `<div class="ask" data-sig="${(0, shared.esc)(sig || "")}">
      <div class="ask-head"><span class="dot blocked"></span><span class="who">${(0, shared.esc)(who)}</span><span>需要你确认</span><span class="spacer"></span>
        <button data-raw>${shared.showRaw ? "收起终端" : "查看终端"}</button></div>
      <div class="ask-q"><div class="q">${(0, shared.esc)(q)}</div>${(0, shared.approvalMarkHTML)(a.mark)}${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${shared.showRaw ? `<pre class="ask-raw">${(0, shared.esc)(a.screen)}</pre>` : ""}
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button class="choice ${c.current ? "current" : ""}" data-choice="${i}" data-label="${(0, shared.esc)(c.label)}">
          <span class="n">${(0, shared.esc)(c.text || i + 1)}</span><span class="l">${(0, shared.esc)(c.label)}${c.desc ? `<span class="d">${(0, shared.esc)(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button data-k="esc">Esc 取消</button></div>`
      : needsSignature ? `<div class="ask-keys" role="status">正在核对选项…</div>`
      : `<div class="ask-keys"><button data-k="up">↑</button><button data-k="down">↓</button><button data-k="esc">Esc</button><button class="go" data-k="enter">确认 ↵</button></div>`}
    </div>`;
  }

  async function refreshChatAsk(pane) {
    const es = shared.stream?.es, live = lastLive;
    try {
      const r = await (0, shared.api)((0, shared.paneURL)(pane, "ask"));
      if (pane !== shared.current || es !== shared.stream?.es || live !== lastLive || shared.view !== "pane" || (0, shared.curMode)() !== "chat") return;
      drawLive(r.asking ? { status: "blocked", approval: r.approval, approval_sig: r.sig } : { status: "blocked" });
    } catch (err) {
      console.warn("reading the dialog:", err);
    }
  }

  (0, shared.$)("#live").addEventListener("mousedown", (e) => { if (e.target.closest(".ask button")) e.preventDefault(); });
  (0, shared.$)("#live").addEventListener("click", async (e) => {
    const b = e.target.closest("button"), pane = shared.current;
    if (!b || !pane) return;
    if (b.hasAttribute("data-raw")) { shared.showRaw = !shared.showRaw; if (lastLive) drawLive(lastLive); return; }
    const card = b.closest(".ask"), choice = b.dataset.label, key = b.dataset.k;
    if (!card || card.dataset.busy || (choice == null && !key)) return;
    card.dataset.busy = "1";
    card.style.opacity = ".5";
    try {
      if (choice != null) await (0, shared.answerCard)(pane, card.dataset.sig, choice, () => refreshChatAsk(pane));
      else await (0, shared.sendKeys)([key]);
    } catch (err) {
      (0, shared.toast)(err.message, "attn");
    } finally {
      delete card.dataset.busy;
      card.style.opacity = "";
    }
  });

  (0, shared.$)("#kbd-toggle").addEventListener("click", () => {
    const on = (0, shared.$)("#keys").classList.toggle("open");
    (0, shared.$)("#kbd-toggle").classList.toggle("on", on);
  });

  // A file path in a message: ~/… or /…, ending in a name with an extension.
  // It runs on escaped text, so it never meets a raw quote or tag.
  const FILE_RE = /(^|[\s`(（：，、；>;])((?:~|\/)[\w.\-+@%~\/]*\/[\w.\-+@%~]+\.[A-Za-z0-9]{1,8})(?![\w\/])/g;

  const { detectCodeLang, highlightCode, HL_MAX_BYTES, HL_MAX_LINES } = window.collieHighlight.createHighlighter(shared.esc);

});
