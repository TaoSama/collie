// Runs in an opaque iframe scoped to a single offline diagram.
(() => {
  "use strict";
  const host = document.querySelector("#diagram");
  const note = document.querySelector("#note");
  const notes = new Map();
  const diagramKind = /^(flowchart|graph|sequenceDiagram|stateDiagram(?:-v2)?|erDiagram|classDiagram(?:-v2)?|gantt|pie)(?=\s|$)/;
  const horizontalFlow = /^((?:flowchart|graph)[ \t]+)(?:LR|RL)(?=[;\s]|$)/;
  const readableFont = 13;
  let requested = false;

  function textScale(svg) {
    const sizes = [...svg.querySelectorAll("text")].map((label) => parseFloat(getComputedStyle(label).fontSize));
    return readableFont / Math.min(...sizes.filter((size) => size > 0));
  }

  async function draw(source, narrow) {
    const render = async (text) => {
      const { svg } = await mermaid.render("collie-diagram", text, host);
      host.innerHTML = svg;
      return host.querySelector("svg");
    };
    let svg = await render(source);
    if (!narrow) return;
    const viewBox = () => svg.viewBox.baseVal;
    if (horizontalFlow.test(source) && viewBox().width * textScale(svg) > host.clientWidth && viewBox().width > viewBox().height) {
      svg = await render(source.replace(horizontalFlow, "$1TD"));
    }
    host.classList.add("diagram-scroll");
    svg.style.minWidth = `${Math.ceil(viewBox().width * textScale(svg))}px`;
  }

  function resize() {
    parent.postMessage({ type: "collie-diagram-size", height: Math.ceil(document.body.getBoundingClientRect().height) }, "*");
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
    const source = event.data.source.trim().replace(/^\s*%%\s+@note\s+([-\p{L}\p{M}\p{N}_]+)[ \t]+([^\n]+)$/gmu, (_, id, description) => {
      notes.set(id, description.trim());
      return "";
    }).trim();
    try {
      const kind = diagramKind.exec(source)?.[1];
      if (!kind || /%%\s*\{/.test(source)) throw new Error("Unsupported diagram or configuration directive");
      mermaid.initialize({
        startOnLoad: false, securityLevel: "strict", htmlLabels: false,
        maxTextSize: 12000, maxEdges: 200, theme: "neutral",
        flowchart: { htmlLabels: false, useMaxWidth: true },
      });
      await draw(source, event.data.narrow);
      for (const link of host.querySelectorAll("a")) {
        link.replaceWith(...link.childNodes);
      }
      for (const node of host.querySelectorAll("g.node, g:has(> rect.actor[name])")) {
        const id = node.getAttribute("data-id") || node.id.match(/^collie-diagram-(?:flowchart|state)-(.*)-\d+$/)?.[1] ||
          node.querySelector(":scope > rect.actor[name]")?.getAttribute("name");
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
      note.textContent = host.querySelector('[role="button"]') ? "选择节点查看说明" : "";
      new ResizeObserver(resize).observe(document.body);
      resize();
    } catch (error) {
      console.warn("Mermaid:", error);
      parent.postMessage({ type: "collie-diagram-error" }, "*");
    }
  });
})();
