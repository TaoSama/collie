import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const start = app.indexOf("  const inboxCardActions = new Set();");
const end = app.indexOf('  $("#auto-body").addEventListener("change"', start);
assert.ok(start >= 0 && end > start);

for (const kind of ["card", "calendar"]) {
  test(`${kind} updates preserve the active reaction strip and restore card focus`, async () => {
    const convId = "larkx:g", msgId = "item", actionId = "respond";
    const document = { activeElement: null };
    const reaction = { pending: true };
    const strip = { children: [reaction] };
    const calls = [], errors = [];
    let respond;

    const bubble = {
      strip,
      set innerHTML(html) {
        this.card = makeCard(html);
        this.strip = null;
      },
      get firstElementChild() { return this.card; },
      contains(node) { return this.card.contains(node) || this.strip?.children.includes(node); },
      querySelector(sel) {
        assert.equal(sel, ":scope > .im-card");
        return this.card;
      },
      querySelectorAll(sel) {
        assert.equal(sel, "[data-im-id]");
        return [this.card.control];
      },
    };
    function makeCard(html) {
      const card = {
        html,
        dataset: { imConv: convId, imMsg: msgId },
        contains(node) { return node === this.control; },
        set outerHTML(next) {
          if (this.contains(document.activeElement)) document.activeElement = null;
          bubble.card = makeCard(next);
        },
      };
      card.control = {
        tagName: kind === "card" ? "BUTTON" : "SELECT",
        dataset: { imId: actionId, imVal: "accept" },
        closest: (sel) => sel === ".im-card" ? card : null,
        focus(options) {
          assert.equal(options.preventScroll, true);
          document.activeElement = this;
        },
      };
      return card;
    }
    bubble.card = makeCard("原内容");
    const ctx = vm.createContext({
      document,
      $: () => bubble,
      inboxCur: convId, inboxLoading: null,
      inboxDetails: new Map(),
      inboxDetail: { msgs: [{ id: msgId, view: { kind, title: "原内容" } }] },
      view: "auto", autoTab: "inbox",
      CSS: { escape: (s) => s },
      busy: (el, value = true) => { el.busy = value; },
      toast: (msg) => errors.push(msg),
      api: (p, opts) => {
        calls.push({ path: p, body: { ...opts.body } });
        return new Promise((resolve) => { respond = resolve; });
      },
      collieInboxMessage: { render: (view) => view.title },
    });
    vm.runInContext(app.slice(start, end), ctx);
    const opts = { kind, actionId, sig: "sig", value: "accept" };

    for (const index of [1, 2]) {
      ctx.inboxDetails.set(convId, ctx.inboxDetail);
      const control = bubble.card.control;
      document.activeElement = control;
      const pending = ctx.runInboxAction(control, opts);
      assert.equal(kind === "card" ? control.busy : control.disabled, true);
      await ctx.runInboxAction(control, opts);
      assert.equal(calls.length, index, "the same card operation is blocked until its response");
      if (index === 2) document.activeElement = reaction;
      respond({ msg: { id: msgId, view: { kind, title: `已更新 ${index}` } } });
      await pending;

      assert.equal(bubble.card.html, `已更新 ${index}`);
      assert.equal(ctx.inboxDetails.has(convId), false);
      assert.equal(bubble.strip, strip);
      assert.equal(bubble.strip.children[0].pending, true);
      assert.equal(document.activeElement, index === 1 ? bubble.card.control : reaction);
      assert.equal(kind === "card" ? control.busy : control.disabled, false);
    }
    assert.deepEqual(calls, Array.from({ length: 2 }, () => ({
      path: "/api/inbox/action",
      body: { id: convId, message_id: msgId, kind, action_id: actionId, sig: "sig", value: "accept" },
    })));
    assert.deepEqual(errors, []);
  });
}
