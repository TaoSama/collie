import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";

// P1-6 regression: a slow file send on a send_media="all" larkx conversation
// returns state=pending and must surface the "submitted, delivering later"
// toast rather than the success toast.
const source = readFileSync(
  join(import.meta.dirname, "../../web/app-inbox-integrations-actions.js"), "utf8");
const line = source.split("\n").find((l) => l.includes("res.state === \"pending\"") && l.includes("send_media"));
assert.ok(line, "pending expression not found");
const expr = line.slice(line.indexOf("res.state === \"pending\"")).replace(/;\s*$/, "");
const decide = new Function("res", "conv", "sendFiles", "personal", `return Boolean(${expr});`);

test("pending state covers send_media all with attachments", () => {
  const pending = { state: "pending" };
  const sent = { state: "sent" };
  const withFile = [{ name: "bundle.zip" }];
  // The larkx "all" capability now keeps the pending branch for file replies.
  assert.equal(decide(pending, { send_media: "all" }, withFile, false), true);
  assert.equal(decide(pending, { send_media: "images" }, withFile, false), true);
  assert.equal(decide(pending, { send_media: "all" }, [], false), false);
  assert.equal(decide(pending, { send_media: "none" }, withFile, false), false);
  // A settled response never takes the pending branch.
  assert.equal(decide(sent, { send_media: "all" }, withFile, false), false);
  // Personal sends keep their existing pending behaviour.
  assert.equal(decide(pending, { send_media: "none" }, [], true), true);
});
