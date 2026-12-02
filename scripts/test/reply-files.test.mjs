import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

test("chat file cards escape metadata and use the existing preview click handler", () => {
  const listeners = new Map(), opens = [], galleries = [], lightboxes = [];
  const shared = {
    $: () => ({ addEventListener() {} }),
    md: () => "<p>Reply text</p>",
    imagesIn: () => "",
    inboxLink: () => null,
    ico: () => "",
    dragGrip: () => {},
    IMG_EXT: /\.png$/,
    openFile: (...args) => opens.push(args),
    collectGallery: (_, item) => { galleries.push(item); return { items: [item], index: 0 }; },
    openLightbox: (...args) => lightboxes.push(args),
  };
  const context = vm.createContext({
    collieApp: { register: (fn) => {
      const module = fn(shared);
      Object.defineProperties(shared, Object.getOwnPropertyDescriptors(module.next().value));
      module.next();
    } },
    window: {},
    document: { addEventListener: (event, handler) => listeners.set(event, handler) },
    MutationObserver: class { observe() {} },
    collieHTMLSelection: { bindSwipe() {} },
    addEventListener() {},
    setInterval() {},
  });
  function load(name) {
    vm.runInContext(readFileSync(new URL("../../web/" + name, import.meta.url), "utf8"), context);
  }
  load("markdown.js");
  shared.esc = context.window.collieMarkdown.esc;
  load("app-file-feedback-message-actions.js");
  load("app-file-preview-controls.js");

  const html = shared.talkHTML({ id: "e1", files: [
    { name: 'Report "</a>.md', path: '/reports/Read "me".md', machine: "" },
    { name: "Chart.png", path: "/reports/chart.png", machine: "node&1" },
  ] }, {});
  assert.match(html, /<p>Reply text<\/p><ul class="reply-files">/);
  assert.match(html, /data-path="\/reports\/Read &quot;me&quot;\.md" data-file-machine=""/);
  assert.match(html, /Report &quot;&lt;\/a&gt;\.md/);
  assert.match(html, /class="fpath reply-file img-link"[^>]+data-file-machine="node&amp;1"/);
  assert.doesNotMatch(shared.talkHTML({ id: "legacy" }, {}), /reply-files/);

  function click(path, machine) {
    const link = { dataset: { path, fileMachine: machine }, closest: () => null };
    let prevented = false;
    listeners.get("click")({
      target: { closest: (selector) => selector === "a.fpath" ? link : null },
      preventDefault: () => { prevented = true; },
    });
    assert.equal(prevented, true);
  }
  click("/reports/Read me.md", "");
  assert.equal(opens[0][0], "/reports/Read me.md");
  assert.equal(opens[0][1], false);
  assert.equal(opens[0][2].machine, "");
  click("/reports/chart.png", "node&1");
  assert.equal(galleries[0].path, "/reports/chart.png");
  assert.equal(galleries[0].machine, "node&1");
  assert.equal(lightboxes[0][0][0], galleries[0]);
});
