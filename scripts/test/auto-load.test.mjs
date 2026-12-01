import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

const app = readFileSync(new URL("../../web/app.js", import.meta.url), "utf8");
const start = app.indexOf("  function openAuto(");
const end = app.indexOf("  async function loadAuto(", start);
assert.ok(start >= 0 && end > start);

function fixture(tab, { moved = false, workbench = false } = {}) {
  const body = { innerHTML: "", _memSig: "" };
  const autoData = {};
  const autoErr = {};
  const draws = [];
  let pendingLoad;
  let pendingIcon;
  let icons = 0;
  let loads = 0;
  const finishedLoading = new Promise((resolve) => { pendingLoad = resolve; });
  const finishedIcons = new Promise((resolve) => { pendingIcon = resolve; });
  const source = workbench || tab === "inbox" ? "inbox" : "triggers";
  const runtime = {
    $: () => body, view: workbench ? "wb" : "auto", autoTab: tab, autoData, autoErr, current: null,
    inboxLink: () => null, hooksSub: () => "", memEditing: false, botWizard: null,
    shownAutoTab: () => workbench ? "inbox" : runtime.autoTab,
    workbenchInbox: () => workbench, inboxMoved: () => moved,
    inboxOpen: () => workbench || (runtime.view === "auto" && runtime.autoTab === "inbox" && !moved),
    wbMessagesPath: "#/wb/_/messages", ico: () => "",
    syncInboxChrome() {}, markTab() {},
    loadAuto() { loads++; return finishedLoading; },
    autoSources: () => [source], AUTO_API: { inbox: "inbox", events: "triggers" },
    drawAuto: (r) => draws.push(r),
    fetchAuto() { icons++; return finishedIcons; },
    autoTimer: null, clearInterval() {}, setInterval() {},
  };
  const open = vm.runInNewContext(app.slice(start, end) + "\nopenAuto;", runtime);
  return { open, pendingLoad, pendingIcon, source, autoData, autoErr, body, draws, icons: () => icons, loads: () => loads };
}

for (const tab of ["inbox", "events"]) {
  test(`extension logo hydration preserves the ${tab} loading error`, async () => {
    const f = fixture(tab);
    f.open();
    f.body.innerHTML = "error with retry";
    f.autoErr[f.source] = "503";
    f.pendingLoad();
    await Promise.resolve();
    assert.equal(f.icons(), 0);
    assert.equal(f.body.innerHTML, "error with retry");
    assert.deepEqual(f.draws, []);
  });
}

test("an error arriving during extension logo hydration blocks redraw", async () => {
  const f = fixture("inbox");
  f.open();
  f.autoData[f.source] = { convs: [] };
  f.pendingLoad();
  await Promise.resolve();
  assert.equal(f.icons(), 1);
  f.autoErr[f.source] = "503";
  f.pendingIcon();
  await Promise.resolve();
  assert.deepEqual(f.draws, []);
});

test("events load the full extension list when the inbox already has channel logos", async () => {
  const f = fixture("events");
  f.autoData.inbox = { icon_urls: { larkx: "/api/ext/larkx/icon" } };
  f.open();
  f.autoData.triggers = { triggers: [] };
  f.pendingLoad();
  await Promise.resolve();
  assert.equal(f.icons(), 1);
  f.pendingIcon();
  await Promise.resolve();
  assert.deepEqual(f.draws, [f.autoData.triggers]);
});

test("inbox logos from its response need no extension list request", async () => {
  const f = fixture("inbox");
  f.open();
  f.autoData.inbox = { icon_urls: { larkx: "/api/ext/larkx/icon" } };
  f.pendingLoad();
  await Promise.resolve();
  assert.equal(f.icons(), 0);
});

test("automation leaves a link when the inbox is available in workbench", () => {
  const f = fixture("inbox", { moved: true });
  f.open();
  assert.match(f.body.innerHTML, /href="#\/wb\/_\/messages">工作台 → 消息<\/a>/);
  assert.equal(f.loads(), 0);
  assert.deepEqual(f.draws, []);
});

test("workbench loads the inbox even when another automation tab is selected", () => {
  const f = fixture("events", { workbench: true });
  const inbox = f.autoData.inbox = { convs: [], icon_urls: {} };
  f.open();
  assert.equal(f.loads(), 1);
  assert.deepEqual(f.draws, [inbox]);
});
