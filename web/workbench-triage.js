(() => {
  const time = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

  function sync(target) {
    for (const details of target.querySelectorAll("[data-wb-triage-quote]")) {
      const quote = details.previousElementSibling;
      details.hidden = !details.open && quote.scrollHeight <= quote.clientHeight + 1;
    }
  }

  function render({ esc, ico, item }) {
    const back = `<a class="wb-triage-back" href="#/wb" data-wb-home>${ico("chevron-left")}今天</a>`;
    if (!item) return `<section class="wb-triage" tabindex="-1" aria-labelledby="wb-triage-title">
      <div class="wb-triage-content">${back}<h2 id="wb-triage-title">这条待处理事项已不可用</h2></div>
    </section>`;

    const { id, title, source, at, body, quote, href } = item;
    const formatText = window.collieWorkbenchText;
    const url = /^#\/d\/(?:pane\/)?[\w~.@%-]+$/.test(href || "") ? esc(href) : "";
    const when = Date.parse(at);
    const stamp = Number.isFinite(when) ? `<time datetime="${esc(at)}">${time.format(when)}</time>` : esc(at);
    const sourceName = source ? `${ico(source.startsWith("Collie") ? "wb-collie" : "message-square-text")}<span>${esc(source)}</span>` : "";
    const review = item.review?.state === "done" ? "本机已标记完成" : item.review?.state === "snoozed" ? "本机已稍后" : "";
    const sourceLine = [sourceName, stamp, review && `<span>${review}</span>`].filter(Boolean)
      .join('<span class="wb-triage-sep" aria-hidden="true">·</span>');
    const choices = (item.options || []).filter(Boolean);
    const worker = /worker|会话确认/.test(source || "");
    const sourceRole = worker ? "这是 worker 发起的确认。" : "这项确认正在等你处理。";
    const nextStep = choices.length ? `有 ${choices.length} 个选项，请在原决策里选择。` : "打开原决策核对内容后再确认。";
    const judgment = item.judgment || sourceRole + nextStep;
    const draft = item.draft || (choices.length
      ? `请帮我比较这 ${choices.length} 个选项，说明你的建议和依据，等我确认。`
      : "请帮我核对这项待确认的内容，整理关键信息，等我确认。");
    const quoteParts = [body ? formatText.markup(body, esc) : ""];
    if (quote?.text && quote.text.trim() !== body?.trim()) {
      quoteParts.push([formatText.markup(quote.who || "", esc), formatText.markup(quote.text, esc)].filter(Boolean).join("\n"));
    }
    const original = quoteParts.filter(Boolean).join("\n\n");
    const options = choices.map((choice) => `<li>${formatText.markup(choice, esc)}</li>`).join("");
    const label = formatText.title(title) || "待确认";
    const context = (item.context || []).map(({ label, text, meta }) => `<div class="wb-triage-fact">
      <dt>${esc(label)}</dt><dd>${formatText.markup(text, esc)}${meta ? `<small>${esc(meta)}</small>` : ""}</dd></div>`).join("");
    const action = (name, label) => `<button type="button" class="btn ghost" data-wb-triage-action="${name}" data-wb-item="${esc(id)}">${label}</button>`;

    return `<section class="wb-triage" tabindex="-1" aria-labelledby="wb-triage-title"><div class="wb-triage-content">
      ${back}
      ${sourceLine || url ? `<div class="wb-triage-source">${sourceLine}
        ${url ? `<a class="wb-triage-original" href="${url}">在原处打开${ico("external-link")}</a>` : ""}
      </div>` : ""}
      <h2 id="wb-triage-title">${esc(label)}</h2>
      ${original ? `<blockquote class="wb-triage-quote">
        <p id="wb-triage-quote-text">${original}</p>
        <details data-wb-triage-quote="${esc(id)}" hidden><summary aria-controls="wb-triage-quote-text">
          <span class="wb-triage-expand">展开</span><span class="wb-triage-collapse">收起</span>
        </summary></details>
      </blockquote>` : ""}
      <section class="wb-triage-judgment">
        <h3>${ico("sparkles")}Collie 的判断</h3><p>${formatText.markup(judgment, esc)}</p>
      </section>
      <div class="wb-triage-draft">
        <label for="wb-triage-draft">${item.draft ? "草稿" : "交给 Collie 的草稿"}</label>
        <textarea id="wb-triage-draft" rows="2" data-item="${esc(id)}">${esc(formatText.preview(draft))}</textarea>
      </div>
      ${url ? `<div class="wb-triage-actions" role="group" aria-label="待处理操作">
        <a class="btn primary" href="${url}">打开决策</a>
        ${action("delegate", "交给 Collie")}
        <span class="wb-triage-actions-spacer"></span>
        ${action("snooze", "稍后")}${action("done", "完成")}
      </div>` : ""}
      ${context || options ? `<section class="wb-triage-context"><h3>上下文</h3>
        ${options ? `<div class="wb-triage-fact"><span>选项</span><ul class="wb-triage-options" aria-label="决策选项">${options}</ul></div>` : ""}
        ${context ? `<dl>${context}</dl>` : ""}</section>` : ""}
    </div></section>`;
  }

  window.collieWorkbenchTriage = { render, sync };
})();
