collieApp.register(function* (shared) {
  "use strict";
  yield {};

  function source(message) {
    const thread = message.closest("#super-thread, #run-thread, #thread, #x-thread");
    const forms = { "super-thread": "super-composer", "run-thread": "run-composer", thread: "composer", "x-thread": "x-composer" };
    const form = (0, shared.$)("#" + forms[thread.id]);
    if (!form?.getClientRects().length || form.hidden) return null;
    const context = (0, shared.feedbackContext)(form), draft = form._selectDraft();
    const entry = message.dataset.id || "";
    const record = entry && (0, shared.chatEntries)().find((e) => e.id === entry);
    const agent = thread.id === "thread" ? (0, shared.find)(shared.current) : thread.id === "x-thread" ? shared.ext.find((e) => e.id === shared.extCur) : null;
    const who = message.classList.contains("user") ? "你" : agent ? agent.name || agent.kind || "Agent" : "Collie";
    const at = record?.at || message.dataset.time || "";
    const anchor = `第 ${[...thread.querySelectorAll(".msg")].indexOf(message) + 1} 条消息`;
    return { form, draft, quote: { who, entry, thread: context, at, anchor }, label: `${who}${entry ? " · #" + entry : " · " + (at || anchor)}`,
      current: () => form.getClientRects().length > 0 && !form.hidden && (0, shared.feedbackContext)(form) === context && form._selectDraft() === draft };
  }
  window.collieChatQuotes.bindSelection({
    source, icon: shared.ico,
    copy: async (text) => { if (!await (0, shared.copyText)(text)) throw new Error("复制失败"); (0, shared.toast)("已复制选中的文字"); },
    error: (err) => (0, shared.toast)(err.message, "attn"),
    add: async (quote, target) => {
      await target.draft.loading;
      if (!target.current() || target.draft.revoked || shared.draftsSignedOut) return;
      quote.id = [...crypto.getRandomValues(new Uint32Array(2))].map((n) => n.toString(16)).join("-");
      target.draft.quotes.push(quote);
      target.form._refreshQuotes(target.draft, quote.id);
      await target.draft.writing;
    },
  });
});
