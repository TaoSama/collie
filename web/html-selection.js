(() => {
  "use strict";

  const MAX = 16000;
  function matchHTML(source, selected, heading = "") {
    const lines = source.split(/\r\n?|\n/);
    const normalize = (s) => s.replace(/<[^>]*>/g, "").replace(/\s+/g, " ").trim();
    const first = selected.split("\n").find((s) => s.trim())?.trim().replace(/\s+/g, " ") || "";
    const probe = first.slice(0, 32);
    if (!probe) return { a: 0, b: 0 };
    const candidates = [];
    let section = "";
    lines.forEach((line, i) => {
      if (/<h[1-6]\b/i.test(line)) section = normalize(line);
      if (normalize(line).includes(probe)) candidates.push({ i, section });
    });
    const inSection = heading && candidates.filter((c) => c.section === heading);
    const found = inSection?.length === 1 ? inSection[0] : candidates.length === 1 ? candidates[0] : null;
    if (!found) return { a: 0, b: 0 };
    const last = selected.trim().split("\n").at(-1).trim().replace(/\s+/g, " ");
    const endProbe = last.slice(-32);
    const end = lines.findIndex((line, i) => i >= found.i && normalize(line).includes(endProbe));
    return { a: found.i + 1, b: end < 0 ? found.i + 1 : end + 1 };
  }

  function reportSelection(max, toTop) {
    let timer;
    function report() {
      const selection = getSelection(), text = selection.toString().trim().slice(0, max);
      const target = toTop ? top : parent;
      if (!text) { target.postMessage({ type: "collie-file-selection", selection: null }, "*"); return; }
      const rect = selection.getRangeAt(0).getBoundingClientRect();
      let heading = "";
      for (const h of document.querySelectorAll("h1,h2,h3,h4,h5,h6")) {
        if (h.contains(selection.anchorNode) || h.compareDocumentPosition(selection.anchorNode) & Node.DOCUMENT_POSITION_FOLLOWING) {
          heading = h.textContent.trim().slice(0, 180);
        } else break;
      }
      target.postMessage({ type: "collie-file-selection", selection: { text, heading,
        left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom } }, "*");
    }
    document.addEventListener("selectionchange", () => { clearTimeout(timer); timer = setTimeout(report, 90); });
    document.addEventListener("scroll", report, { passive: true });
  }

  const bridge = (toTop) => `<script>(${reportSelection.toString()})(${MAX}, ${toTop});<\/script>`;
  const validSelection = (s) => s && typeof s.text === "string" && s.text.trim() && s.text.length <= MAX &&
    [s.left, s.top, s.right, s.bottom].every(Number.isFinite);
  const headingOf = (s) => typeof s.heading === "string" ? s.heading.slice(0, 180).replace(/[\r\n]+/g, " ") : "";

  // The scoped reader runs in an opaque origin as well. Only it can see
  // both its child frame and the original srcdoc used for source matching.
  function startScopedReader() {
    const template = document.querySelector("template[data-version]");
    const frame = template.content.querySelector("iframe");
    const source = frame.getAttribute("srcdoc");
    const version = template.dataset.version;
    if (parent !== self) {
      addEventListener("message", (e) => {
        if (e.source !== frame.contentWindow || e.origin !== "null" || e.data?.type !== "collie-file-selection") return;
        const s = e.data.selection;
        if (s && !validSelection(s)) return;
        const heading = s ? headingOf(s) : "";
        const selection = s ? { text: s.text, heading, left: s.left, top: s.top, right: s.right, bottom: s.bottom,
          ...matchHTML(source, s.text, heading) } : null;
        parent.postMessage({ type: "collie-file-selection", selection }, "*");
      });
      parent.postMessage({ type: "collie-file-version", version }, "*");
      frame.srcdoc = source + bridge(false);
    }
    template.replaceWith(template.content);
  }

  window.collieHTMLSelection = { bridge, headingOf, matchHTML, startScopedReader, validSelection };
})();
