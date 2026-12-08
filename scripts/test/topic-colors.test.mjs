// Unit tests for the 12-color topic palette, pill visual tokens, backend
// persisted color pass-through, and fallback hash range.
// node --test scripts/test/topic-colors.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const readWeb = (file) => readFileSync(new URL("../../web/" + file, import.meta.url), "utf8");
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

function loadTopics() {
  const ctx = { window: {}, TextEncoder, AbortController, AbortSignal, URLSearchParams };
  for (const file of ["icons.js", "topics.js"]) vm.runInNewContext(readWeb(file), ctx);
  return ctx.window.collieTopics;
}

function hexToRgb(hex) {
  const h = hex.replace("#", "");
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16));
}
const mixRgb = (a, b, p) => a.map((v, i) => v * p + b[i] * (1 - p));
const srgbToLin = (c) => { const x = c / 255; return x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; };
const luminance = (rgb) => { const [r, g, b] = rgb.map(srgbToLin); return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
const contrastRatio = (a, b) => { const la = luminance(a), lb = luminance(b); return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05); };
function rgbToLab(rgb) {
  const [r, g, b] = rgb.map(srgbToLin);
  const x = (r * 0.4124564 + g * 0.3575761 + b * 0.1804375) / 0.95047;
  const y = (r * 0.2126729 + g * 0.7151522 + b * 0.0721750) / 1.0;
  const z = (r * 0.0193339 + g * 0.1191920 + b * 0.9503041) / 1.08883;
  const f = (t) => (t > 0.008856 ? Math.cbrt(t) : 7.787 * t + 16 / 116);
  return [116 * f(y) - 16, 500 * (f(x) - f(y)), 200 * (f(y) - f(z))];
}
const deltaE = (a, b) => {
  const la = rgbToLab(a), lb = rgbToLab(b);
  return Math.hypot(la[0] - lb[0], la[1] - lb[1], la[2] - lb[2]);
};

function parseTopicVars(cssBlock) {
  const vars = {};
  for (const m of cssBlock.matchAll(/--topic-(\d+):\s*(#[0-9a-fA-F]{6})/g)) {
    vars[Number(m[1])] = m[2];
  }
  return vars;
}

test("palette defines 12 distinct light & dark tokens meeting WCAG AA contrast and ΔE thresholds", () => {
  const T = loadTopics();
  assert.equal(T.COLORS, 12);

  const css = readWeb("app-topics.css");
  const lightBlock = css.match(/:root\s*\{([\s\S]*?)\}/)?.[1] || "";
  const darkBlock = css.match(/:root\[data-theme="dark"\]\s*\{([\s\S]*?)\}/)?.[1] || "";
  const lightVars = parseTopicVars(lightBlock);
  const darkVars = parseTopicVars(darkBlock);

  for (let i = 1; i <= 12; i++) {
    assert.ok(lightVars[i], `missing light --topic-${i}`);
    assert.ok(darkVars[i], `missing dark --topic-${i}`);
  }

  const lightColors = Array.from({ length: 12 }, (_, i) => hexToRgb(lightVars[i + 1]));
  const darkColors = Array.from({ length: 12 }, (_, i) => hexToRgb(darkVars[i + 1]));

  // Verify WCAG AA (>= 4.5:1) for pill text on pill bg across Default & Kami light/dark themes.
  for (const [label, bgHex, fgHex, cols, mixBg, mixFg] of [
    ["default light", "#ffffff", "#111111", lightColors, 0.15, 0.80],
    ["kami light", "#faf9f5", "#141413", lightColors, 0.15, 0.80],
    ["default dark", "#0b0b0c", "#f3f3f4", darkColors, 0.16, 0.82],
    ["codex dark", "#181818", "#dfdfdf", darkColors, 0.16, 0.82],
    ["kami dark", "#1b1a17", "#ede9df", darkColors, 0.16, 0.82],
  ]) {
    const bg = hexToRgb(bgHex), fg = hexToRgb(fgHex);
    for (let i = 0; i < cols.length; i++) {
      const cr = contrastRatio(mixRgb(cols[i], fg, mixFg), mixRgb(cols[i], bg, mixBg));
      assert.ok(cr >= 4.5, `${label} --topic-${i + 1} contrast ${cr.toFixed(2)} < 4.5`);
    }
  }

  // Verify pairwise dot ΔE >= 20 and pill background ΔE >= 4.0 in both light and dark.
  for (const [label, bgHex, cols, mixBg] of [
    ["light", "#ffffff", lightColors, 0.15],
    ["dark", "#0b0b0c", darkColors, 0.16],
  ]) {
    const bg = hexToRgb(bgHex);
    for (let i = 0; i < cols.length; i++) {
      for (let j = i + 1; j < cols.length; j++) {
        const dotDE = deltaE(cols[i], cols[j]);
        const bgDE = deltaE(mixRgb(cols[i], bg, mixBg), mixRgb(cols[j], bg, mixBg));
        assert.ok(dotDE >= 20, `${label} dot ΔE(${i + 1},${j + 1})=${dotDE.toFixed(1)} < 20`);
        assert.ok(bgDE >= 4.0, `${label} pill bg ΔE(${i + 1},${j + 1})=${bgDE.toFixed(2)} < 4.0`);
      }
    }
  }

  // Pill CSS includes dot size, hue border, and mix tokens.
  assert.match(css, /\.ptx-pill\s*\{[^}]*var\(--topic-pill-bg\)[^}]*var\(--topic-pill-fg\)[^}]*box-shadow:\s*inset 0 0 0 1px color-mix\(in srgb,\s*var\(--tc\) var\(--topic-pill-border\)/);
  assert.match(css, /\.ptx-pill \.pt-dot\s*\{[^}]*width:\s*6px;\s*height:\s*6px/);
});

test("fallback hash spans 1..12 and buildTopics respects backend color and savedColors", () => {
  const T = loadTopics();
  const seen = new Set();
  for (let i = 0; i < 200; i++) {
    const c = T.colorOf(`topic-${i}`);
    assert.ok(Number.isInteger(c) && c >= 1 && c <= 12);
    seen.add(c);
  }
  assert.equal(seen.size, 12, "fallback hash should cover all 12 palette slots");

  const savedColors = new Map([["历史旧话题", 10]]);
  const topics = T.buildTopics(
    [
      { name: "后端指定色", color: 12, state: "doing", count: 2, last_chat_at: "2026-12-08T12:00:00Z" },
      { name: "缺失色号", state: "doing", count: 1, last_chat_at: "2026-12-08T11:55:00Z" },
    ],
    [
      { id: "e1", role: "collie", topic: "历史旧话题", text: "旧内容", at: "2026-12-08T08:00:00Z" },
      { id: "e2", role: "collie", topic: "未落库旧话题", text: "更旧", at: "2026-12-08T07:00:00Z" },
    ],
    { savedColors },
  );
  assert.equal(topics.get("后端指定色").color, 12);
  assert.equal(topics.get("缺失色号").color, T.colorOf("缺失色号"));
  assert.equal(topics.get("历史旧话题").color, 10);
  assert.equal(topics.get("未落库旧话题").color, T.colorOf("未落库旧话题"));

  const html = T.barHTML(topics, {}, esc);
  assert.match(html, /data-ptx-filter="后端指定色" style="--tc:var\(--topic-12\)"[^>]*><span class="ptx-pill"><span class="pt-dot" aria-hidden="true"><\/span><span>后端指定色<\/span>/);
});
