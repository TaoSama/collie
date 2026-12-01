import { readFileSync } from "node:fs";

// Keep the fixture's cascade in the same order as the app.
const index = readFileSync(new URL("../../web/index.html", import.meta.url), "utf8");
export const appStyles = Array.from(index.matchAll(/<link rel="stylesheet" href="(\/app(?:-[^"]+)?\.css)">/g),
  ([, path]) => path);
