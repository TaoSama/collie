(() => {
  // Quoted paths can include spaces. Unquoted paths end at whitespace,
  // punctuation or an optional source line number. URLs have their own scheme.
  const localPath = /(?<![\p{L}\p{N}_:/\\])(?:[A-Za-z]:[\\/]|\\\\(?=[^\\\s])|~\/|\/(?!\/))[\p{L}\p{N}._~@%+=/\\-]+/gu;
  const quotedPath = /`((?:[A-Za-z]:[\\/]|\\\\|~\/|\/(?!\/))[^\n`]+)`/gu;
  const pathTokens = new RegExp(quotedPath.source + "|" + localPath.source, "gu");
  const clean = (value) => String(value ?? "")
    .replace(/^[ \t]*```[^\n]*$/gm, "")
    .replace(/\bfile:\/\/(?:localhost(?=\/))?\/(?=[A-Za-z]:\/)/gi, "")
    .replace(/\bfile:\/\/(?:localhost(?=\/))?(?=\/)/gi, "")
    .replace(/\[image:[^\]\n]+\]/g, "")
    .replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1")
    .replace(/^[ \t]*(?:[#>*•+-]+|\d+[.)])[ \t]+/gm, "")
    .replace(/\*\*|__/g, "").trim();
  const plain = (value) => value.replaceAll("`", "");
  const basename = (path) => path.replace(/[\\/]+$/, "").split(/[\\/]/).at(-1) || "文件";
  function paths(raw, encode, renderPath) {
    const text = clean(raw);
    let previous = 0, output = "";
    for (const match of text.matchAll(pathTokens)) {
      const path = match[1] || match[0];
      output += encode(plain(text.slice(previous, match.index))) + renderPath(basename(path), path);
      previous = match.index + match[0].length;
    }
    return output + encode(plain(text.slice(previous)));
  }

  const preview = (raw) => paths(raw, (value) => value, (name) => name);
  function clamp(value, max) {
    const letters = Array.from(value);
    return letters.length <= max ? value : letters.slice(0, max - 1).join("").trimEnd() + "…";
  }
  const line = (raw, max = 160) => clamp(preview(raw).replace(/\s+/g, " ").trim(), max);
  function title(raw, max = 56) {
    const first = preview(raw).split("\n", 1)[0]?.trim() || "";
    const heading = first.split(/：|:(?![\d/])/, 1)[0].trim();
    return clamp(heading || first, max);
  }
  const markup = (raw, esc) => paths(raw, esc, (name, path) => `<span class="wb-file-chip" title="${esc(path)}">${esc(name)}</span>`);

  window.collieWorkbenchText = { preview, title, line, markup };
})();
