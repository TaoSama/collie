/* Collie — Lightweight zero-dependency bilingual i18n (zh / en, auto system detection).
   Loaded before all app modules; dictionaries register via CollieI18n.add(pairs). */
(() => {
  "use strict";

  const STORAGE_KEY = "collie.lang";
  const VALID_PREFS = new Set(["auto", "zh", "en"]);
  const ZH_LOCALE_RE = /^zh(?:[-_]|$)/i;

  function normalizePref(v) {
    const s = String(v ?? "").trim().toLowerCase();
    if (s === "zh-cn" || s === "zh-hans") return "zh";
    if (s === "en-us" || s === "en-gb") return "en";
    return VALID_PREFS.has(s) ? s : "auto";
  }

  function isZhLocale(value) {
    return ZH_LOCALE_RE.test(String(value ?? "").trim());
  }

  // Resolve the system language for "auto" mode.
  // - Explicit argument: deterministic contract for tests / callers.
  // - No argument: combine navigator.language, navigator.languages and Intl locale;
  //   any Chinese signal wins so Chinese devices with English-first lists stay Chinese.
  function detectSystemLang(navLang) {
    if (navLang !== undefined) {
      if (Array.isArray(navLang)) return navLang.some(isZhLocale) ? "zh" : "en";
      return isZhLocale(navLang) ? "zh" : "en";
    }
    const signals = [];
    try {
      if (typeof navigator !== "undefined") {
        if (navigator.language) signals.push(navigator.language);
        if (Array.isArray(navigator.languages)) signals.push(...navigator.languages);
      }
    } catch {}
    try {
      if (typeof Intl !== "undefined" && Intl && typeof Intl.DateTimeFormat === "function") {
        const intlLocale = Intl.DateTimeFormat().resolvedOptions().locale;
        if (intlLocale) signals.push(intlLocale);
      }
    } catch {}
    return signals.some(isZhLocale) ? "zh" : "en";
  }

  function readPref() {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (raw == null || raw === "") return "auto";
      try {
        return normalizePref(JSON.parse(raw));
      } catch {
        return normalizePref(raw);
      }
    } catch {
      return "auto";
    }
  }

  function writePref(pref) {
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(normalizePref(pref)));
    } catch {}
  }

  function resolveLang(pref = readPref(), navLang) {
    const p = normalizePref(pref);
    if (p === "zh" || p === "en") return p;
    return detectSystemLang(navLang);
  }

  function htmlLang(lang) {
    return lang === "en" ? "en" : "zh-CN";
  }

  function localeFor(lang) {
    return lang === "en" ? "en-US" : "zh-CN";
  }

  function interpolate(tpl, vars) {
    if (!vars || typeof tpl !== "string") return String(tpl ?? "");
    return tpl.replace(/\{([a-zA-Z0-9_]+)\}/g, (m, k) => (
      Object.prototype.hasOwnProperty.call(vars, k) && vars[k] !== undefined && vars[k] !== null
        ? String(vars[k])
        : m
    ));
  }

  const D = { zh: Object.create(null), en: Object.create(null) };

  function add(pairs) {
    if (!pairs || typeof pairs !== "object") return;
    for (const [key, pair] of Object.entries(pairs)) {
      if (!Array.isArray(pair) || pair.length !== 2) continue;
      D.zh[key] = pair[0];
      D.en[key] = pair[1];
    }
  }

  let curPref = readPref();
  let curLang = resolveLang(curPref);
  const listeners = new Set();

  function t(key, vars, fallback) {
    const dict = D[curLang] || D.zh;
    let raw = dict[key];
    if (raw === undefined) raw = D.zh[key];
    if (raw === undefined) raw = fallback !== undefined ? fallback : key;
    return interpolate(raw, vars);
  }

  function tx(key, zh, vars) {
    return t(key, vars, zh);
  }

  function setLeadingText(el, text) {
    if (!el) return;
    const first = el.firstChild;
    if (first && first.nodeType === 3) {
      const want = text + " ";
      if (first.nodeValue !== want) first.nodeValue = want;
    } else if (typeof document !== "undefined" && document.createTextNode) {
      el.insertBefore(document.createTextNode(text + " "), first || null);
    }
  }

  function syncHtmlAttrs() {
    if (typeof document === "undefined" || !document.documentElement) return;
    document.documentElement.lang = htmlLang(curLang);
    document.documentElement.dataset.lang = curLang;
    document.documentElement.dataset.langPref = curPref;
  }

  function syncLoginLang(doc) {
    doc.querySelectorAll?.(".login-lang [data-lang-opt]").forEach((btn) => {
      const active = btn.dataset.langOpt === curLang;
      btn.classList.toggle("on", active);
      btn.setAttribute("aria-checked", String(active));
      btn.tabIndex = active ? 0 : -1;
    });
  }

  function applyDOM(root) {
    const doc = root || (typeof document !== "undefined" ? document : null);
    if (!doc || typeof doc.querySelectorAll !== "function") return;
    syncHtmlAttrs();
    doc.querySelectorAll("[data-i18n]").forEach((el) => {
      const k = el.getAttribute("data-i18n");
      if (k) el.textContent = t(k);
    });
    doc.querySelectorAll("[data-i18n-html]").forEach((el) => {
      const k = el.getAttribute("data-i18n-html");
      if (k) el.innerHTML = t(k);
    });
    doc.querySelectorAll("[data-i18n-placeholder]").forEach((el) => {
      const k = el.getAttribute("data-i18n-placeholder");
      if (k) el.setAttribute("placeholder", t(k));
    });
    doc.querySelectorAll("[data-i18n-title]").forEach((el) => {
      const k = el.getAttribute("data-i18n-title");
      if (k) el.title = t(k);
    });
    doc.querySelectorAll("[data-i18n-aria]").forEach((el) => {
      const k = el.getAttribute("data-i18n-aria");
      if (k) el.setAttribute("aria-label", t(k));
    });
    doc.querySelectorAll("[data-i18n-pick-title]").forEach((el) => {
      const k = el.getAttribute("data-i18n-pick-title");
      if (k) el.dataset.title = t(k);
    });
    doc.querySelectorAll("[data-i18n-lead]").forEach((el) => {
      const k = el.getAttribute("data-i18n-lead");
      if (k) setLeadingText(el, t(k));
    });
    const forceRestartBtn = doc.querySelector?.('#collie-menu [data-act="router-restart"]');
    if (forceRestartBtn) forceRestartBtn.textContent = t("collie.menuForceRestart");
    const demoBadge = doc.querySelector?.(".demo-badge");
    if (demoBadge) demoBadge.textContent = t("demo.badge", null, "演示 · 数据是虚构的 · 返回主页");
    syncLoginLang(doc);
    if (typeof document !== "undefined" && doc === document && typeof document.title === "string") {
      if (typeof window !== "undefined" && window.__collieDemo) document.title = t("demo.title", null, "Collie 演示");
      else if (!document.title || document.title === "Collie" || document.title === "Collie 演示" || document.title === "Collie Demo") {
        document.title = t("app.title", null, "Collie");
      }
    }
  }

  function notifyListeners() {
    const detail = { pref: curPref, lang: curLang };
    for (const fn of listeners) {
      try { fn(detail); } catch (err) {
        try { console.error("CollieI18n listener failed:", err); } catch {}
      }
    }
    try {
      if (typeof window !== "undefined" && typeof window.dispatchEvent === "function" && typeof CustomEvent === "function") {
        window.dispatchEvent(new CustomEvent("collie:lang", { detail }));
      }
    } catch (err) {
      try { console.error("CollieI18n event dispatch failed:", err); } catch {}
    }
  }

  function setLang(pref, opts = {}) {
    const { persist = true, notify = true, navLang } = opts;
    const nextPref = normalizePref(pref);
    const nextLang = resolveLang(nextPref, navLang);
    const changed = nextPref !== curPref || nextLang !== curLang;
    curPref = nextPref;
    curLang = nextLang;
    if (persist) writePref(curPref);
    applyDOM();
    if (notify && changed) notifyListeners();
    return curLang;
  }

  function onChange(fn) {
    if (typeof fn !== "function") return () => {};
    listeners.add(fn);
    return () => listeners.delete(fn);
  }

  syncHtmlAttrs();

  if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
    window.addEventListener("storage", (ev) => {
      if (!ev || !ev.key || ev.key === STORAGE_KEY) {
        setLang(readPref(), { persist: false, notify: true });
      }
    });
    window.addEventListener("languagechange", () => {
      if (curPref === "auto") {
        setLang("auto", { persist: false, notify: true });
      }
    });
    window.addEventListener("DOMContentLoaded", () => {
      queueMicrotask(() => applyDOM());
    });
  }

  const pass = (v) => String(v ?? "");
  const api = {
    STORAGE_KEY,
    D,
    add,
    t,
    tx,
    getLang: () => curLang,
    getPref: () => curPref,
    isEn: () => curLang === "en",
    locale: () => localeFor(curLang),
    htmlLang: () => htmlLang(curLang),
    detectSystemLang,
    resolveLang,
    normalizePref,
    setLang,
    applyDOM,
    onChange,
    localizeQuotaText: pass,
    localizeEventText: pass,
    localizeServerText: pass,
    registerLocalizers(fns) {
      if (!fns || typeof fns !== "object") return;
      for (const [k, fn] of Object.entries(fns)) {
        if (typeof fn === "function") api[k] = fn;
      }
    },
  };

  if (typeof window !== "undefined") window.CollieI18n = api;
  if (typeof globalThis !== "undefined") globalThis.CollieI18n = api;
})();
