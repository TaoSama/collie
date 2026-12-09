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
  // Keyed by entry object so pending messages without a server id still get
  // their topic attributes.
  function computeTopicDecorations(entries) {
    const T = window.collieTopics;
    const byTopic = T?.effectiveTopics ? T.effectiveTopics(entries) : new Map();
    const meta = new Map();
    let prev = "";
    let prevRec = null;
    for (const e of entries) {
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
      meta.set(e, rec);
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

  // Carry the open state of rich-detail trays onto a replacement row.
  function migrateRichDetails(previous, fresh) {
    const oldTrays = previous.querySelectorAll(".rich-details");
    if (!oldTrays.length) return;
    fresh.querySelectorAll(".rich-details").forEach((detail, i) => {
      const old = oldTrays[i];
      if (old?.firstElementChild && detail.firstElementChild &&
        old.firstElementChild.innerHTML === detail.firstElementChild.innerHTML) {
        detail.open = old.open;
      }
    });
  }

  // Apply the new row list with node reuse wherever key + signature match.
  // Unchanged nodes stay connected inside the same parent the whole time:
  // detaching a row through a DocumentFragment would reload its sandboxed
  // iframes and clear the active text selection. Returns the keys whose nodes
  // were freshly created or replaced.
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
    const changed = new Set();
    const wanted = new Set();
    let cursor = box.firstChild;
    rows.forEach((row, i) => {
      const fresh = freshNodes[i];
      const existing = previous.get(row.key);
      wanted.add(row.key);
      if (existing && existing.dataset.rowSig === row.sig &&
          existing.tagName === fresh.tagName) {
        // Refresh topic attributes in place (data-pt-topic / pt-end can
        // change without the row HTML itself changing).
        decorateRow(existing, row);
        if (existing !== cursor) box.insertBefore(existing, cursor);
        cursor = existing.nextSibling;
      } else {
        if (existing) {
          migrateRichDetails(existing, fresh);
          changed.add(row.key);
        } else {
          changed.add(row.key);
        }
        decorateRow(fresh, row);
        box.insertBefore(fresh, cursor);
      }
    });
    for (const el of [...box.children]) {
      const k = el.dataset?.rowKey;
      if (k && !wanted.has(k)) el.remove();
    }
    return changed;
  }
});
