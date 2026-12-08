import { readAppSource } from "./app-source.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";

const app = readAppSource();
const history = app.slice(app.indexOf("  function answersPending("), app.indexOf("  function clientPinSummary("));
const render = app.slice(app.indexOf("  function replyOptsIn("), app.indexOf("  function renderSuper(opts)"));

for (const hasPending of [true, false]) {
  test(`quoted follow-ups keep option buttons available (hasPending=${hasPending})`, () => {
    const option = { id: "opt", options: ["方案 A", "方案 B"] };
    const check = { id: "check", check: true };
    const sup = { hasPending, pending: [option, check] };
    const dismissedLocal = new Set();
    const pendingSays = [];
    const { activePending, replyOptsIn } = vm.runInNewContext(
      history + render + "({ activePending, replyOptsIn })",
      { sup, pendingSays, dismissedLocal, esc: (s) => s },
    );
    const reply = (entry, text) => ({ role: "user", text, re: { entry }, pending: true });
    const question = reply(option.id, "方案 A 是什么意思？");
    const ack = reply(check.id, "看过了");
    const entries = [option, check, question, ack];
    pendingSays.push(question, ack);
    assert.deepEqual(Array.from(activePending(), (p) => p.id), ["opt"]);
    assert.match(replyOptsIn(entries)(option, 0), /data-opt="方案 A"/);
    const settledCheck = replyOptsIn(entries)(check, 1);
    assert.doesNotMatch(settledCheck, /data-ack=/);
    assert.match(settledCheck, /data-settled-record="check"/);

    const answer = reply(option.id, "  方案 B  ");
    entries.push(answer);
    pendingSays.push(answer);
    assert.equal(activePending().length, 0);
    const settledOpt = replyOptsIn(entries)(option, 0);
    assert.doesNotMatch(settledOpt, /data-opt=/);
    assert.match(settledOpt, /data-settled-record="opt" data-settled-kind="opt"/);
    assert.match(settledOpt, /<span class="settled-pill-txt">方案 B<\/span>/);

    // A fresh server snapshot keeps the buttons closed after explicit resolve.
    entries.pop();
    pendingSays.length = 0;
    sup.pending = [];
    if (hasPending) assert.equal(replyOptsIn(entries)(option, 0), "");
    dismissedLocal.add(option.id);
    assert.equal(replyOptsIn(entries)(option, 0), "");
  });
}
