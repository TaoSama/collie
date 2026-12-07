// Deterministic regression tests for the 9 topic-card / overlay / layout overlap fixes.
// node --test scripts/test/topic-card-ui-overlaps.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import { readAppSource } from "./app-source.cjs";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");
const app = readAppSource();

function appSection(start, end) {
  const from = app.indexOf(start), to = app.indexOf(end, from + start.length);
  assert.ok(from >= 0 && to > from, `missing section: ${start}`);
  return app.slice(from, to);
}

test("#1 & #2: topic wash CSS clears #super-working, aligns narrow avatar, and spaces untagged siblings", () => {
  const topicsCSS = readWeb("app-topics.css");
  const compactCSS = readWeb("app-compact-layout.css");
  assert.match(
    topicsCSS,
    /\.topics-on:not\(\.ptx-nowash\)\s+#super-thread:has\(>\s*:nth-last-child\(1 of :not\(\.pt-hide\)\)\[data-pt-end\]\)\s*\+\s*#super-working\s*\{[^}]*margin-top:\s*4px/,
  );
  assert.match(
    topicsCSS,
    /\.topics-on:not\(\.ptx-nowash\)\s+#super-thread\s*>\s*\[data-pt-end\]\s*\+\s*:is\(\.event,\s*\.needs,\s*\.say\.cont,\s*\.super-unread-separator\)\s*\{[^}]*margin-top:\s*22px/,
  );
  assert.match(compactCSS, /#v-collie\s+:is\(\.crew,\s*#super-thread,\s*#super-working\)\s*\{[^}]*padding-inline:\s*var\(--chat-gutter\)/);
});

test("#3: settings sticky .set-actions keeps #auto-body bottom padding at 0 while preserving card spacing", () => {
  const taskPanelCSS = readWeb("app-task-panel.css");
  const settingsCSS = readWeb("app-settings.css");
  assert.doesNotMatch(taskPanelCSS, /#auto-body:has\(#leader-mode-settings\)\s*\{/);
  assert.match(taskPanelCSS, /#auto-body:has\(#leader-mode-settings\):not\(:has\(\.set-actions\)\)\s*\{/);
  assert.match(settingsCSS, /\.auto-body:has\(\.set-actions\)\s*\{\s*padding-bottom:\s*0;\s*\}/);
  assert.match(settingsCSS, /\.auto-body:has\(\.set-actions\)\s*>\s*\.settings\s*\{[^}]*padding-bottom:\s*max\(14px,\s*env\(safe-area-inset-bottom\)\)/);
});

test("#4 & #5: task dock uses composer top when unpinned, inputBox when pinned, and syncs --collie-head-h", () => {
  function element(rect = {}) {
    const attrs = new Map(), style = new Map();
    return {
      attrs, style, hidden: false, classList: { toggle() {} },
      getBoundingClientRect: () => rect,
      setAttribute: (k, v) => attrs.set(k, String(v)),
      removeAttribute: (k) => attrs.delete(k),
      toggleAttribute(k, on) { if (on) attrs.set(k, ""); else attrs.delete(k); },
      addEventListener() {}, focus() {},
    };
  }
  let headHeight = 61, composerTop = 740, inputBoxTop = 820, resizeCb = null;
  const rootProps = new Map();
  const panel = element();
  panel.offsetTop = 40;
  panel.offsetParent = { clientTop: 0, getBoundingClientRect: () => ({ top: 40 }) };
  const nodes = {
    "#v-collie": element({ width: 1140, right: 1440, bottom: 960 }),
    "#v-collie > .chatbg": element({ top: 100 }),
    ".d-head": { getBoundingClientRect: () => ({ height: headHeight }) },
    "#task-panel": panel, "#task-dock-handle": element(), "#task-btn": element(),
    "#task-dock-restore": element(),
    "#super-composer": { ...element(), getBoundingClientRect: () => ({ top: composerTop }) },
    ".cbox": { getBoundingClientRect: () => ({ top: inputBoxTop }) },
  };
  const layout = nodes["#v-collie"].style;
  layout.setProperty = (k, v) => layout.set(k, v);
  const shared = {
    $: (s) => nodes[s], ico: () => "", narrow: () => false, narrowMQ: { addEventListener() {} },
    view: "collie", taskAuthenticated: true,
    store: { get: (_, fallback) => fallback, set() {} },
    dismissTaskPanel() { panel.hidden = true; },
  };
  const mod = vm.runInNewContext(readWeb("app-task-dock.js"), {
    collieApp: { register: (fn) => fn(shared) },
    innerWidth: 1440,
    document: { documentElement: { style: { setProperty: (k, v) => rootProps.set(k, v) } } },
    ResizeObserver: class { constructor(cb) { resizeCb = cb; } observe() {} },
  });
  const { value } = mod.next();
  mod.next();
  const dock = value.taskDock;

  // Initial --collie-head-h sync from .d-head height.
  assert.equal(rootProps.get("--collie-head-h"), "61px");
  // Unpinned popover stops 12px above #super-composer (740 - 12 - 80 = 648px), clearing #ptx-bar & #pending-wrap.
  dock.syncPanel();
  assert.equal(layout.get("--task-panel-height"), "648px");
  // Pinned dock stops 12px above .cbox (820 - 12 - 112 = 696px).
  dock.activate("pin");
  assert.equal(layout.get("--task-panel-height"), "696px");
  // Header growing to 2 rows updates --collie-head-h via ResizeObserver.
  headHeight = 124.3;
  resizeCb();
  assert.equal(rootProps.get("--collie-head-h"), "125px");

  // CSS rules for #decided and #update-bar consume --collie-head-h with two-row fallback.
  const decCSS = readWeb("app-decisions-search.css");
  const devCSS = readWeb("app-devices.css");
  assert.match(decCSS, /\.main:has\(>\s*#v-collie:not\(\[hidden\]\)\)\s*>\s*\.decided\s*\{[^}]*var\(--collie-head-h,\s*64px\)\s*\+\s*8px/);
  assert.match(decCSS, /\.main:has\(>\s*#v-collie:not\(\[hidden\]\)\s*>\s*\.d-head\s+\.hdr-slots:not\(\[hidden\]\)\)\s*>\s*\.decided\s*\{[^}]*var\(--collie-head-h,\s*114px\)\s*\+\s*8px/);
  assert.match(devCSS, /body\.show-main:has\(#v-collie:not\(\[hidden\]\)\)\s+#update-bar\s*\{[^}]*var\(--collie-head-h,\s*64px\)\s*\+\s*8px/);
  assert.match(devCSS, /body\.show-main:has\(#v-collie:not\(\[hidden\]\)\s*>\s*\.d-head\s+\.hdr-slots:not\(\[hidden\]\)\)\s+#update-bar\s*\{[^}]*var\(--collie-head-h,\s*114px\)\s*\+\s*8px/);
});

test("#6, #7, #9: floating .ptx-bar-panel, wrapping #v-collie .d-meta on phone, and lifted .pending-list above #ptx-bar", () => {
  const topicsCSS = readWeb("app-topics.css");
  const compactCSS = readWeb("app-compact-layout.css");
  const composerCSS = readWeb("app-composer.css");

  // #6: .ptx-bar is positioned and .ptx-bar-panel floats above it without crushing .viewer.
  assert.match(topicsCSS, /\.ptx-bar\s*\{[^}]*position:\s*relative/);
  assert.match(topicsCSS, /\.ptx-bar-panel\s*\{[^}]*position:\s*absolute;[^}]*bottom:\s*calc\(100%\s*\+\s*6px\)/);
  assert.match(topicsCSS, /\.ptx-bar-panel\s*\{[^}]*max-height:\s*clamp\(100px,\s*calc\(var\(--vh\)\s*-\s*260px\),\s*46vh\)/);

  // #7: #v-collie .d-meta wraps inside the shared mobile + landscape + foldable media block.
  const sharedBlock = compactCSS.slice(compactCSS.indexOf("@media (max-width: 760px)"));
  assert.match(sharedBlock, /#v-collie\s+\.d-meta\s*\{[^}]*flex-wrap:\s*wrap;[^}]*gap:\s*0 8px/);
  assert.match(sharedBlock, /#v-collie\s+\.d-meta\s*>\s*\.muted\s*\{[^}]*max-width:\s*100%/);

  // #9: .pending-list clears #ptx-bar (both default and with .ptx-bar-note).
  assert.match(composerCSS, /#super-composer:has\(#ptx-bar:not\(\[hidden\]\)\)\s+\.pending-list\s*\{[^}]*bottom:\s*calc\(100%\s*\+\s*42px\)/);
  assert.match(composerCSS, /#super-composer:has\(#ptx-bar:not\(\[hidden\]\)\s+\.ptx-bar-note\)\s+\.pending-list\s*\{[^}]*bottom:\s*calc\(100%\s*\+\s*68px\)/);
});

test("#8: renderPendingBar marks .multi-bucket only when all 3 states coexist and CSS hides squeezed summary on <=440px", () => {
  const classes = new Set();
  const makeEl = () => ({
    hidden: false, innerHTML: "",
    classList: {
      toggle(c, on) { if (on) classes.add(c); else classes.delete(c); },
      remove(...cs) { for (const c of cs) classes.delete(c); },
    },
    querySelector: () => null,
  });
  const wrap = makeEl(), bar = makeEl(), list = makeEl();
  const els = new Map([["#pending-wrap", wrap], ["#pending-bar", bar], ["#pending-list", list]]);
  let pending = [], pinned = [], agents = [];
  const ctx = vm.createContext({
    $: (id) => els.get(id),
    activePending: () => pending, activePinned: () => pinned,
    state: { get agents() { return agents; } },
    pendingOpen: false, pendingBarSig: "", pendingListSig: "",
    title: (a) => a.name, machineName: (n) => n, KIND_LABEL: { claude: "Claude" },
    esc: String, sepTime: String, pinDisplaySummary: (p) => p.summary,
    ICON_PIN: "", ICON_X: "", updateSuperJump() {},
  });
  vm.runInContext(appSection("  function panePrompts()", "  async function dismissPending("), ctx);

  // 2 buckets: multi-bucket stays off (summary remains visible on phone).
  pending = [{ id: "e1", summary: "Confirm scope", at: "12:00" }];
  pinned = [{ id: "e2", summary: "Pinned note", at: "12:01" }];
  agents = [];
  ctx.renderPendingBar();
  assert.equal(classes.has("multi-bucket"), false);

  // 3 buckets: multi-bucket turns on.
  agents = [{ pane_id: "w1:p1", name: "fix-flaky", kind: "claude", machine: "hub", status: "blocked" }];
  ctx.renderPendingBar();
  assert.equal(classes.has("multi-bucket"), true);

  // Empty: multi-bucket clears.
  pending = []; pinned = []; agents = [];
  ctx.renderPendingBar();
  assert.equal(classes.has("multi-bucket"), false);

  const composerCSS = readWeb("app-composer.css");
  assert.match(composerCSS, /@media\s*\(max-width:\s*440px\)\s*\{[\s\S]*\.pending-wrap\.multi-bucket\s+:is\(\.pending-sep,\s*\.pending-sum\)\s*\{\s*display:\s*none;\s*\}/);
  assert.match(composerCSS, /\.pending-wrap\.multi-bucket\s+\.pending-label\s*\{\s*flex:\s*1 1 auto;\s*\}/);
});
