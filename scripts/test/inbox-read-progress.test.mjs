import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const window = {};
vm.runInNewContext(readFileSync(new URL("../../web/inbox-read-progress.js", import.meta.url), "utf8"), { window });
const { visibleThrough, apply } = window.collieInboxReadProgress;
const row = (position, badge) => ({ inbox_position: { position, badge } });

test("a visible native successor can bridge a badge gap", () => {
  const first = row(9, 6);
  const next = row(10, 8);
  assert.equal(visibleThrough([next, first], { position: 8, badge: 5 }), next);
});

test("a gap in both streams or an unknown native position cannot skip an unseen message", () => {
  const first = row(9, 6);
  const later = row(11, 9);
  assert.equal(visibleThrough([later, first], { position: 8, badge: 5 }), first);
  assert.equal(visibleThrough([first], { position: null, badge: 4 }), undefined);
});

test("an inbox summary receipt does not attach per-topic read positions", () => {
  const source = { stream: "t", account: "example", badge: 2 };
  const row = { read_source: source, app_unread: 3, unread: 3 };
  const receipt = { read_source: source, read_through: { stream: "t", badge: 3, position: 7 },
    read_topics: { "r:example": { stream: "r:example", badge: 2, position: 4 } } };
  assert.equal(apply(row, receipt, false).read_topics, undefined);
  assert.equal(apply(row, receipt, false).unread, 2);
  assert.equal(apply(row, receipt).read_topics["r:example"].badge, 2);
});
