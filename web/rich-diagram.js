// Runs in an opaque iframe scoped to a single offline diagram.
(() => {
  "use strict";
  const host = document.querySelector("#diagram");
  const note = document.querySelector("#note");
  const notes = new Map();
  let requested = false;

  function resize() {
    parent.postMessage({ type: "collie-diagram-size", height: document.body.scrollHeight }, "*");
  }

  function raiseNote(event, node, detail) {
    event.preventDefault();
    host.querySelector('[aria-pressed="true"]')?.setAttribute("aria-pressed", "false");
    node.setAttribute("aria-pressed", "true");
    note.textContent = detail;
  }

  window.addEventListener("message", async (event) => {
    if (event.source !== parent || event.data?.type !== "collie-diagram-render") return;
    for (const [name, value] of Object.entries(event.data.palette)) document.documentElement.style.setProperty(name, value);
    if (requested) return;
    requested = true;
    const source = event.data.source.trim().replace(/^\s*%%\s+@note\s+([-\w]+)[ \t]+([^\n]+)$/gm, (_, id, description) => {
      notes.set(id, description.trim());
      return "";
    }).trim();
    try {
      if (!/^(?:flowchart|graph)\s+(?:TB|TD|BT|RL|LR)\b/.test(source) || /%%\s*\{/.test(source)) throw new Error("Expected a flowchart");
      mermaid.initialize({
        startOnLoad: false, securityLevel: "strict", htmlLabels: false,
        maxTextSize: 12000, maxEdges: 200, theme: "neutral",
        flowchart: { htmlLabels: false, useMaxWidth: true },
      });
      const { svg } = await mermaid.render("collie-flow", source, host);
      host.innerHTML = svg;
      for (const link of host.querySelectorAll("a")) {
        link.removeAttribute("href");
        link.removeAttribute("xlink:href");
        link.removeAttribute("target");
      }
      for (const node of host.querySelectorAll("g.node")) {
        const id = node.id.match(/^collie-flow-flowchart-(.*)-\d+$/)?.[1];
        const detail = notes.get(id);
        if (!detail) continue;
        node.setAttribute("tabindex", "0");
        node.setAttribute("role", "button");
        node.setAttribute("aria-label", node.textContent.trim());
        node.setAttribute("aria-pressed", "false");
        node.addEventListener("click", (event) => raiseNote(event, node, detail));
        node.addEventListener("keydown", (event) => {
          if (event.key === "Enter" || event.key === " ") raiseNote(event, node, detail);
        });
      }
      note.textContent = notes.size ? "选择节点查看说明" : "";
      new ResizeObserver(resize).observe(document.body);
      resize();
    } catch (error) {
      console.warn("Mermaid:", error);
      parent.postMessage({ type: "collie-diagram-error" }, "*");
    }
  });
})();
