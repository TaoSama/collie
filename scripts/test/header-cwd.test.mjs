import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../web/app-session-cwd.js", import.meta.url), "utf8");
const cwd = "/home/example/workspaces/a long & <literal> directory";
const subtitle = "test-computer · ~/workspaces/a long & <literal> directory";

function node(id) {
  const attrs = new Map();
  return Object.assign(new EventTarget(), {
    id, textContent: "", hidden: true, attrs,
    matches: () => false,
    setAttribute: (name, value) => attrs.set(name, value),
    removeAttribute: (name) => attrs.delete(name),
  });
}

function fixture(hasHover = true) {
  const labels = [node("d-cwd"), node("x-cwd")];
  const tips = new Map(labels.map(({ id }) => [`#${id}-tip`, node(`${id}-tip`)]));
  const document = new EventTarget();
  const media = Object.assign(new EventTarget(), { matches: hasHover });
  let render;
  vm.runInNewContext(source, {
    document,
    matchMedia(query) {
      assert.equal(query, "(hover: hover)");
      return media;
    },
    collieApp: { register(init) {
      const module = init({ $$: () => labels, $: (selector) => tips.get(selector) });
      render = module.next().value.renderSessionCwd;
      module.next();
    } },
  });
  return { document, labels, tips, render, media };
}

const pointer = (type, pointerType = "mouse") => Object.assign(new Event(type), { pointerType });

test("both session headers expose the literal path and dismiss it on pointer leave or Escape", () => {
  const { document, labels, tips, render } = fixture();
  for (const label of labels) {
    const tip = tips.get(`#${label.id}-tip`);
    render(label.id, subtitle, cwd);
    assert.equal(label.textContent, subtitle);
    assert.equal(tip.textContent, cwd);
    assert.equal(label.attrs.get("aria-describedby"), tip.id);
    assert.equal(label.attrs.get("tabindex"), "0");
    assert.equal(tip.hidden, true);
    label.dispatchEvent(pointer("pointerenter"));
    assert.equal(tip.hidden, false);
    label.dispatchEvent(pointer("pointerleave"));
    assert.equal(tip.hidden, true);
    label.dispatchEvent(pointer("pointerenter"));
    document.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
    assert.equal(tip.hidden, true);
  }
});

test("an open tooltip updates for a new directory and clears when the directory disappears", () => {
  const { labels: [, label], tips, render } = fixture();
  const tip = tips.get("#x-cwd-tip");
  render(label.id, subtitle, cwd);
  label.matches = (selector) => selector === ":focus-visible";
  label.dispatchEvent(new Event("focus"));
  assert.equal(tip.hidden, false);
  render(label.id, "test-computer · /example/next", "/example/next");
  assert.equal(tip.textContent, "/example/next");
  assert.equal(tip.hidden, false);
  label.dispatchEvent(new Event("blur"));
  assert.equal(tip.hidden, true);
  label.dispatchEvent(new Event("focus"));
  render(label.id, "test-computer");
  assert.equal(label.textContent, "test-computer");
  assert.equal(tip.textContent, "");
  assert.equal(tip.hidden, true);
  assert.equal(label.attrs.has("aria-describedby"), false);
  assert.equal(label.attrs.has("tabindex"), false);
});

test("touch never opens the tooltip and switching to hoverless input removes the tab stop", () => {
  const { labels: [label], tips, render, media } = fixture();
  const tip = tips.get("#d-cwd-tip");
  render(label.id, subtitle, cwd);
  label.dispatchEvent(pointer("pointerenter", "touch"));
  assert.equal(tip.hidden, true);
  label.dispatchEvent(pointer("pointerenter"));
  assert.equal(tip.hidden, false);
  media.matches = false;
  media.dispatchEvent(new Event("change"));
  assert.equal(label.attrs.has("tabindex"), false);
  label.dispatchEvent(pointer("pointerenter"));
  assert.equal(tip.hidden, true);
  assert.equal(label.attrs.get("aria-describedby"), tip.id);
});
