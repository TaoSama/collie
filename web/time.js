// Shared RFC 3339 nanosecond timestamp parser and comparator for sorting.
// Matches Go time.Time and Android java.time.Instant ordering across offsets
// and sub-millisecond fractional digits.
(() => {
  "use strict";

  const RFC3339_RE = /^(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$/i;

  function parseExact(value) {
    if (!value) return null;
    const s = String(value).trim();
    const m = RFC3339_RE.exec(s);
    if (m) {
      const year = +m[1];
      if (year < 1970) return null;
      let ms = Date.UTC(year, +m[2] - 1, +m[3], +m[4], +m[5], +m[6]);
      if (!Number.isFinite(ms)) return null;
      const tz = m[8];
      if (tz !== "Z" && tz !== "z") {
        const sign = tz[0] === "-" ? -1 : 1;
        ms -= sign * (+tz.slice(1, 3) * 60 + +tz.slice(4, 6)) * 60_000;
      }
      const sec = Math.trunc(ms / 1000);
      const ns = +(m[7] || "").slice(0, 9).padEnd(9, "0");
      if (sec < 0 || (sec === 0 && ns === 0)) return null;
      return [sec, ns];
    }
    const ms = Date.parse(s);
    if (!Number.isFinite(ms) || ms <= 0) return null;
    const sec = Math.floor(ms / 1000);
    return [sec, (ms - sec * 1000) * 1_000_000];
  }

  function compareExact(a, b) {
    const ta = parseExact(a), tb = parseExact(b);
    if (!ta && !tb) return 0;
    if (!ta) return -1;
    if (!tb) return 1;
    return ta[0] !== tb[0] ? ta[0] - tb[0] : ta[1] - tb[1];
  }

  function maxExact(a, b) {
    if (!parseExact(b)) return parseExact(a) ? a : "";
    if (!parseExact(a)) return b;
    return compareExact(b, a) > 0 ? b : a;
  }

  window.collieTime = { parseExact, compareExact, maxExact };
})();
