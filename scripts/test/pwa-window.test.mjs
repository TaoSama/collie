import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

// The wide-reader link must navigate the single installed-app window instead
// of stacking standalone windows; ordinary browser tabs keep target="_blank".
function loadControls({ standaloneMedia = false, iosStandalone = false } = {}) {
  const docListeners = [];
  const location = { hash: "" };
  const shared = {
    $(selector) {
      return { selector, hidden: false, classList: { toggle() {} }, addEventListener() {} };
    },
    dragGrip() {},
  };
  const context = vm.createContext({
    collieApp: {
      register: (fn) => {
        const module = fn(shared);
        module.next();
        module.next();
      },
    },
    document: { addEventListener: (type, handler) => docListeners.push({ type, handler }) },
    addEventListener() {},
    location,
    navigator: { standalone: iosStandalone || undefined },
    matchMedia: (query) => ({ matches: standaloneMedia && query.includes("standalone") }),
    collieHTMLSelection: { bindSwipe() {} },
  });
  vm.runInContext(
    readFileSync(new URL("../../web/app-file-preview-controls.js", import.meta.url), "utf8"),
    context,
  );
  const click = docListeners.filter(({ type }) => type === "click").map(({ handler }) => handler);
  return { click, location };
}

function wideClick(handler, { button = 0, defaultPrevented = false, href = "#/file?path=%7E%2Fa.md" } = {}) {
  const event = {
    button,
    defaultPrevented,
    prevented: 0,
    preventDefault() { this.prevented += 1; this.defaultPrevented = true; },
    target: {
      closest(selector) {
        return selector === "#fv-wide"
          ? { getAttribute: (name) => (name === "href" ? href : null) }
          : null;
      },
    },
  };
  handler(event);
  return event;
}

test("standalone display mode opens the wide reader in the same window", () => {
  const { click, location } = loadControls({ standaloneMedia: true });
  const event = wideClick(click.at(-1));
  assert.equal(event.prevented, 1, "the target=_blank navigation must be cancelled");
  assert.equal(location.hash, "#/file?path=%7E%2Fa.md");
});

test("iOS standalone navigator flag opens the wide reader in the same window", () => {
  const { click, location } = loadControls({ iosStandalone: true });
  const event = wideClick(click.at(-1));
  assert.equal(event.prevented, 1);
  assert.equal(location.hash, "#/file?path=%7E%2Fa.md");
});

test("a normal browser tab leaves the new-tab link untouched", () => {
  const { click, location } = loadControls();
  const event = wideClick(click.at(-1));
  assert.equal(event.prevented, 0);
  assert.equal(location.hash, "");
});

test("standalone interception ignores non-primary clicks and already handled events", () => {
  const { click, location } = loadControls({ standaloneMedia: true });
  assert.equal(wideClick(click[0], { button: 1 }).prevented, 0);
  assert.equal(wideClick(click[0], { defaultPrevented: true }).prevented, 0);
  assert.equal(location.hash, "");
});

test("clicks outside the wide reader link are ignored", () => {
  const { click, location } = loadControls({ standaloneMedia: true });
  const event = {
    button: 0, defaultPrevented: false, prevented: 0,
    preventDefault() { this.prevented += 1; },
    target: { closest: () => null },
  };
  click.at(-1)(event);
  assert.equal(event.prevented, 0);
  assert.equal(location.hash, "");
});

test("the manifest reuses an existing installed-app window on launch", () => {
  const manifest = JSON.parse(readFileSync(new URL("../../web/manifest.webmanifest", import.meta.url), "utf8"));
  assert.equal(manifest.display, "standalone");
  assert.deepEqual(manifest.launch_handler.client_mode, ["navigate-existing", "auto"]);
});
