(() => {
  const time = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

  function render({ esc, ico, item }) {
    const back = `<a class="wb-triage-back" href="#/wb" data-wb-home>${ico("chevron-left")}返回今天</a>`;
    if (!item) return `<section class="wb-triage" tabindex="-1" aria-labelledby="wb-triage-title">
      <div class="wb-triage-content">${back}<h2 id="wb-triage-title">这条待处理事项已不可用</h2></div>
    </section>`;

    const { title, source, at, body, quote, judgment, draft, href } = item;
    const url = /^#\/d\/(?:pane\/)?[\w~.@%-]+$/.test(href || "") ? esc(href) : "";
    const when = Date.parse(at);
    const stamp = Number.isFinite(when) ? `<time datetime="${esc(at)}">${time.format(when)}</time>` : esc(at);
    const sourceName = source ? `${ico(source.startsWith("Collie") ? "bot" : "message-square-text")}<span>${esc(source)}</span>` : "";
    const sourceLine = [sourceName, stamp].filter(Boolean).join('<span class="wb-triage-sep" aria-hidden="true">·</span>');
    const original = (who, text) => `<blockquote class="wb-triage-quote">
      ${who ? `<p class="wb-triage-who">${esc(who)}</p>` : ""}<p>${esc(text)}</p></blockquote>`;
    const options = (item.options || []).filter(Boolean).map((text) => `<li>${esc(text)}</li>`).join("");
    const context = (item.context || []).map(({ label, text, meta }) => `<div class="wb-triage-fact">
      <dt>${esc(label)}</dt><dd>${esc(text)}${meta ? `<small>${esc(meta)}</small>` : ""}</dd></div>`).join("");

    return `<section class="wb-triage" tabindex="-1" aria-labelledby="wb-triage-title"><div class="wb-triage-content">
      ${back}
      ${sourceLine || url ? `<div class="wb-triage-source">${sourceLine}
        ${url ? `<a class="wb-triage-original" href="${url}">在原处打开${ico("external-link")}</a>` : ""}
      </div>` : ""}
      <h2 id="wb-triage-title">${esc(title)}</h2>
      ${body ? original("", body) : ""}
      ${quote?.text && quote.text !== body ? original(quote.who, quote.text) : ""}
      ${judgment ? `<section class="wb-triage-judgment">
        <h3>${ico("bot")}Collie 的判断</h3><p>${esc(judgment)}</p>
      </section>` : ""}
      ${draft ? `<div class="wb-triage-draft">
        <label for="wb-triage-draft">回复草稿 · 只读预览</label>
        <textarea id="wb-triage-draft" rows="3" readonly>${esc(draft)}</textarea>
      </div>` : ""}
      ${options ? `<ul class="wb-triage-options" aria-label="决策选项">${options}</ul>` : ""}
      ${url ? `<div class="wb-triage-actions"><a class="btn primary" href="${url}">打开决策</a></div>` : ""}
      ${context ? `<section class="wb-triage-context"><h3>上下文</h3><dl>${context}</dl></section>` : ""}
    </div></section>`;
  }

  window.collieWorkbenchTriage = { render };
})();
