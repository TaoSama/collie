// Keyed, single-pass row rendering for the main conversation.
//
// The old pipeline built one HTML string, wiped #super-thread and then let
// app-topics re-insert topic headers in a second pass — two structural writes
// per refresh with two different scroll compensators. Here every row carries
// a stable key and a content signature: unchanged rows keep their DOM nodes
// (rich iframes, selections, hover and open trays survive), and topic headers
// are produced as ordinary rows in the same list.
collieApp.register(function* (shared) {
  "use strict";
  yield {
    get chatRowKeys() { return KEYS; },
    get computeTopicDecorations() { return computeTopicDecorations; },
    get patchThreadRows() { return patchThreadRows; },
  };

  const KEYS = {
    hello: "hello",
    unread: "unread-sep",
    needs: "needs",
    routerError: "router-error",
    pagerOlder: "pager:older",
    pagerNewer: "pager:newer",
    msg: (id) => "msg:" + id,
    evt: (id) => "evt:" + id,
    pending: (clientId) => "local:" + clientId,
    sepBefore: (id) => "sep:before:" + id,
    ptSeg: (topic, firstId) => "ptseg:" + topic + ":" + firstId,
  };

  // Pure topic assignment over the visible entries: which topic each entry
  // belongs to, where a topic header starts a new run and where a run ends.
  function computeTopicDecorations(entries) {
    const T = window.collieTopics;
    const byTopic = T?.effectiveTopics ? T.effectiveTopics(entries) : new Map();
    const meta = new Map();
    let prev = "";
    let prevRec = null;
    for (const e of entries) {
      if (!e?.id) continue;
      const name = byTopic.get(e) || "";
      if (!name) {
        if (prevRec) prevRec.end = true;
        prev = "";
        prevRec = null;
        continue;
      }
      const start = name !== prev;
      if (start && prevRec) prevRec.end = true;
      const rec = { topic: name, start, end: false };
      meta.set(e.id, rec);
      prev = name;
      prevRec = rec;
    }
    if (prevRec) prevRec.end = true;
    return meta;
  }

  function decorateRow(el, row) {
    el.dataset.rowKey = row.key;
    el.dataset.rowSig = row.sig;
    if (row.ptTopic) el.dataset.ptTopic = row.ptTopic;
    else el.removeAttribute("data-pt-topic");
    if (row.ptSeg) el.dataset.ptSeg = row.ptSeg;
    if (row.ptEnd) el.setAttribute("data-pt-end", "");
    else el.removeAttribute("data-pt-end");
  }

  // Apply the new row list with node reuse wherever key + signature match.
  // Returns the keys whose nodes were freshly created or replaced.
  function patchThreadRows(box, rows) {
    const previous = new Map();
    for (const el of box.children) {
      const k = el.dataset?.rowKey;
      if (k) previous.set(k, el);
    }
    const template = document.createElement("template");
    template.innerHTML = rows.map((r) => r.html).join("");
    const freshNodes = [...template.content.children];
    if (freshNodes.length !== rows.length) {
      // A row descriptor must map 1:1 to an element; fall back to a hard
      // replace rather than silently dropping content.
      box.replaceChildren(...template.content.childNodes);
      return new Set(rows.map((r) => r.key));
    }
    const out = document.createDocumentFragment();
    const changed = new Set();
    rows.forEach((row, i) => {
      const existing = previous.get(row.key);
      if (existing && existing.dataset.rowSig === row.sig &&
          existing.tagName === freshNodes[i].tagName) {
        out.append(existing);
      } else {
        decorateRow(freshNodes[i], row);
        out.append(freshNodes[i]);
        changed.add(row.key);
      }
    });
    box.replaceChildren(out);
    return changed;
  }
});
