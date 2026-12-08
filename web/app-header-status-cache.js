collieApp.register(function* (shared) {
  "use strict";
  yield {
    get hsCache() { return hsCache; },
  };

  // Validation, TTL, and cross-tab auth-generation helpers for header status cache.
  const HS_CACHE_KEY = "header-status-cache";
  const HS_AUTH_GEN_KEY = "header-status-auth-gen";
  const HS_AUTH_PENDING_PREFIX = "header-status-auth-pending.";
  const HS_CACHE_LOCK_NAME = "collie-header-status-cache";
  const HS_CACHE_TTL_MS = 30 * 60e3;
  const HS_AUTH_SWITCH_TTL_MS = 5 * 60e3;
  const HS_MAX_FOLD_DEPTH = 4;

  const hsIsObj = (x) => !!x && typeof x === "object" && !Array.isArray(x);
  const hsOptStr = (v) => v === undefined || v === null || typeof v === "string";
  const hsOptNum = (v) => v === undefined || v === null || (typeof v === "number" && Number.isFinite(v));
  const hsOptBool = (v) => v === undefined || v === null || typeof v === "boolean";
  const hsArrOf = (a, fn) => a === undefined || (Array.isArray(a) && a.every(fn));

  const hsValidAction = (a) => hsIsObj(a) && hsOptStr(a.name) && hsOptStr(a.label) && (a.args == null || hsIsObj(a.args));
  const hsValidBadge = (b) => hsIsObj(b) && hsOptStr(b.text) && hsOptStr(b.tone);
  const hsValidItem = (it) => hsIsObj(it) && hsOptStr(it.label) && hsOptStr(it.value) && hsOptStr(it.sub)
    && hsOptStr(it.icon) && hsOptStr(it.accent) && hsOptStr(it.tone) && hsOptStr(it.tooltip) && hsOptNum(it.percent);
  const hsValidChip = (c) => hsIsObj(c) && hsOptStr(c.label) && hsOptStr(c.tone) && hsOptBool(c.selected)
    && (c.action == null || hsValidAction(c.action));
  const hsValidRow = (r, depth = 0) => depth <= HS_MAX_FOLD_DEPTH && hsIsObj(r)
    && hsOptStr(r.label) && hsOptStr(r.sublabel) && hsOptStr(r.value) && hsOptStr(r.detail)
    && hsOptStr(r.badge) && hsOptStr(r.icon) && hsOptStr(r.accent) && hsOptStr(r.tone)
    && hsOptBool(r.current) && hsOptBool(r.selected)
    && hsArrOf(r.badges, hsValidBadge) && hsArrOf(r.meters, hsValidItem)
    && (r.metric == null || hsValidItem(r.metric)) && (r.action == null || hsValidAction(r.action))
    && (r.folded_rows === undefined || (Array.isArray(r.folded_rows) && r.folded_rows.every((f) => hsValidRow(f, depth + 1))));
  const hsValidSection = (sec) => hsIsObj(sec) && hsOptStr(sec.title) && hsOptStr(sec.meta)
    && hsOptStr(sec.icon) && hsOptStr(sec.accent) && hsOptBool(sec.collapsible) && hsOptBool(sec.collapsed)
    && hsArrOf(sec.chips, hsValidChip)
    && (sec.rows === undefined || (Array.isArray(sec.rows) && sec.rows.every((r) => hsValidRow(r, 0))));

  function hsIsValidSlot(s) {
    if (!hsIsObj(s) || typeof s.id !== "string" || !s.id || typeof s.state !== "string") return false;
    if (!hsOptStr(s.name) || !hsOptStr(s.label) || !hsOptStr(s.icon_url) || !hsOptStr(s.error)) return false;
    if (!hsIsObj(s.status)) return false;
    const st = s.status;
    if (!hsOptStr(st.title) || !hsOptStr(st.compact) || !hsOptStr(st.subline)
      || !hsOptStr(st.tone) || !hsOptStr(st.error) || !hsOptStr(st.updated_at)) return false;
    return hsArrOf(st.items, hsValidItem) && hsArrOf(st.sections, hsValidSection);
  }

  function hsHasReadableStatus(slot) {
    if (!hsIsValidSlot(slot) || slot.state !== "ok") return false;
    const st = slot.status;
    if (st.compact === "用量 · 未检测到订阅" || st.compact === "用量 · 暂不可用") return false;
    const secs = Array.isArray(st.sections) ? st.sections : [];
    if (secs.some((sec) => Array.isArray(sec.rows) && sec.rows.length > 0)) return true;
    const items = Array.isArray(st.items) ? st.items : [];
    return items.some((it) => (it.value || it.percent != null) && it.value !== "未检测到登录" && it.value !== "暂不可用");
  }

  function hsIsServerCached(slot) {
    const st = slot?.status;
    if (!hsIsObj(st)) return false;
    const exactCached = /(?:^|·\s*)缓存(?:\s*·|$)/;
    if (exactCached.test(st.compact || "") || exactCached.test(st.subline || "")) return true;
    const quotaSec = (Array.isArray(st.sections) ? st.sections : []).find((sec) => sec.title === "订阅额度");
    const rows = Array.isArray(quotaSec?.rows) ? quotaSec.rows : [];
    if (!rows.length) return false;
    return rows.every((r) => (Array.isArray(r.badges) && r.badges.some((b) => b.text === "缓存")) || r.badge === "缓存");
  }

  function hsSlotQuotaSignature(slot) {
    const st = slot?.status;
    if (!hsIsObj(st)) return "";
    const quotaSec = (Array.isArray(st.sections) ? st.sections : []).find((sec) => sec.title === "订阅额度");
    const rows = (Array.isArray(quotaSec?.rows) ? quotaSec.rows : []).map((r) => ({
      l: r.label || "",
      m: (Array.isArray(r.meters) ? r.meters : []).map((m) => `${m.label || ""}:${m.value || ""}:${m.percent ?? ""}`),
    }));
    return JSON.stringify({ c: st.compact || "", r: rows });
  }

  function hsParseServerTime(slot, now) {
    const raw = slot?.status?.updated_at;
    if (typeof raw !== "string" || !raw) return null;
    const ts = Date.parse(raw);
    return Number.isFinite(ts) && ts <= now + 60e3 ? ts : null;
  }

  function hsResolveObservedAt(slot, prevSlot, prevSavedAt, now) {
    if (!hsIsServerCached(slot)) return now;
    const srvAt = hsParseServerTime(slot, now);
    if (prevSlot && typeof prevSavedAt === "number" && hsSlotQuotaSignature(prevSlot) === hsSlotQuotaSignature(slot)) {
      return typeof srvAt === "number" ? Math.min(prevSavedAt, srvAt) : prevSavedAt;
    }
    if (typeof srvAt === "number") return srvAt;
    return typeof prevSavedAt === "number" ? prevSavedAt : null;
  }

  function hsFmtCacheAge(savedAt, now) {
    const mins = Math.floor((now - savedAt) / 60e3);
    if (mins < 1) return "";
    if (mins < 60) return `${mins}m`;
    const h = Math.floor(mins / 60), m = mins % 60;
    return m ? `${h}h${m}m` : `${h}h`;
  }

  function hsMarkCachedCopy(slot, savedAt, now) {
    const st = slot.status || {};
    const hasTag = (t) => /(?:^|·\s*)(?:部分)?缓存(?:\s*·|$)/.test(String(t || ""));
    const age = typeof savedAt === "number" ? hsFmtCacheAge(savedAt, now) : "";
    const detail = age ? `使用缓存（${age} 前）` : "使用缓存";
    const sections = Array.isArray(st.sections) ? st.sections.map((sec) => {
      if (sec.title !== "订阅额度" || !Array.isArray(sec.rows)) return sec;
      return { ...sec, rows: sec.rows.map((r) => {
        const badges = Array.isArray(r.badges) ? r.badges.slice() : (r.badge ? [{ text: r.badge, tone: "" }] : []);
        if (!badges.some((b) => b.text === "缓存" || b.text === "部分缓存")) badges.push({ text: "缓存", tone: "muted" });
        const nextDetail = !r.detail || /^使用缓存(?:（[^）]+）)?$/.test(r.detail) ? detail : r.detail;
        return { ...r, badges, detail: nextDetail };
      }) };
    }) : st.sections;
    const compact = st.compact && !hasTag(st.compact) ? `${st.compact} · 缓存` : st.compact;
    const subline = st.subline ? (hasTag(st.subline) ? st.subline : `${st.subline} · 缓存`) : "缓存";
    return { ...slot, status: { ...st, compact, subline, sections } };
  }

  function hsWithCacheLock(fn) {
    const locks = typeof navigator !== "undefined" ? navigator?.locks : null;
    if (locks && typeof locks.request === "function") {
      try {
        const p = locks.request(HS_CACHE_LOCK_NAME, () => fn());
        if (p && typeof p.catch === "function") p.catch(() => {});
        return p;
      } catch {}
    }
    return fn();
  }

  function hsReadAuthGen(store) {
    const v = store?.get?.(HS_AUTH_GEN_KEY, "");
    return typeof v === "string" && v ? v : "0";
  }

  function hsPendingKeys(store) {
    if (typeof store?.keys === "function") return store.keys(HS_AUTH_PENDING_PREFIX);
    try {
      if (typeof localStorage !== "undefined") {
        const full = "collie." + HS_AUTH_PENDING_PREFIX, out = [];
        for (let i = 0; i < localStorage.length; i++) {
          const k = localStorage.key(i);
          if (k && k.startsWith(full)) out.push(k.slice(7));
        }
        return out;
      }
    } catch {}
    return [];
  }

  function hsIsAuthSwitching(store, now = Date.now()) {
    let active = false;
    for (const k of hsPendingKeys(store)) {
      const ts = store?.get?.(k, null);
      if (typeof ts === "number" && Number.isFinite(ts)
        && ts <= now + 60e3 && now - ts < HS_AUTH_SWITCH_TTL_MS) {
        active = true;
      } else {
        store?.del?.(k);
      }
    }
    return active;
  }

  function hsBumpAuthGen(store, channel) {
    const gen = `${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
    store?.set?.(HS_AUTH_GEN_KEY, gen);
    store?.del?.(HS_CACHE_KEY);
    hsPruneExpiredStorage(store);
    try { channel?.postMessage?.({ type: "reset", authGen: gen }); } catch {}
    return gen;
  }

  function hsBeginAuthSwitch(store, channel, now = Date.now()) {
    const id = `${now}-${Math.random().toString(36).slice(2, 10)}`;
    store?.set?.(HS_AUTH_PENDING_PREFIX + id, now);
    hsBumpAuthGen(store, channel);
    return id;
  }

  function hsEndAuthSwitch(store, channel, switchId) {
    if (switchId) store?.del?.(HS_AUTH_PENDING_PREFIX + switchId);
    return hsBumpAuthGen(store, channel);
  }

  function hsRowHasSublabel(r) {
    if (!hsIsObj(r)) return false;
    if (Object.prototype.hasOwnProperty.call(r, "sublabel") && r.sublabel !== undefined) return true;
    return Array.isArray(r.folded_rows) && r.folded_rows.some(hsRowHasSublabel);
  }

  function hsSlotHasSublabel(slot) {
    const secs = slot?.status?.sections;
    return Array.isArray(secs) && secs.some((sec) => Array.isArray(sec?.rows) && sec.rows.some(hsRowHasSublabel));
  }

  function hsSanitizeRowForCache(r) {
    if (!hsIsObj(r)) return r;
    const out = { ...r };
    delete out.sublabel;
    if (Array.isArray(r.folded_rows)) out.folded_rows = r.folded_rows.map(hsSanitizeRowForCache);
    return out;
  }

  function hsSanitizeSlotForCache(slot) {
    if (!hsIsObj(slot) || !hsIsObj(slot.status)) return slot;
    const st = slot.status;
    const sections = Array.isArray(st.sections)
      ? st.sections.map((sec) => (hsIsObj(sec) && Array.isArray(sec.rows)
        ? { ...sec, rows: sec.rows.map(hsSanitizeRowForCache) }
        : sec))
      : st.sections;
    return { ...slot, status: { ...st, sections } };
  }

  function hsIsValidStoredEntry(raw, curGen, now) {
    return hsIsObj(raw) && raw.v === 2 && typeof raw.authGen === "string" && raw.authGen === curGen
      && typeof raw.savedAt === "number" && Number.isFinite(raw.savedAt)
      && now - raw.savedAt <= HS_CACHE_TTL_MS && raw.savedAt <= now + 60e3
      && hsIsValidSlot(raw.slot) && raw.slot.id === "usage" && hsHasReadableStatus(raw.slot);
  }

  function hsHasRawCacheKey(store) {
    if (typeof store?.keys === "function") return store.keys(HS_CACHE_KEY).includes(HS_CACHE_KEY);
    try {
      if (typeof localStorage !== "undefined") return localStorage.getItem("collie." + HS_CACHE_KEY) !== null;
    } catch {}
    return true;
  }

  function hsPruneExpiredStorageUnlocked(store, now = Date.now()) {
    const latest = store?.get?.(HS_CACHE_KEY, null);
    if (latest === null && !hsHasRawCacheKey(store)) return false;
    const curGen = hsReadAuthGen(store);
    if (hsIsAuthSwitching(store, now) || !hsIsValidStoredEntry(latest, curGen, now)) {
      store?.del?.(HS_CACHE_KEY);
      return true;
    }
    return false;
  }

  function hsPruneExpiredStorage(store, now = Date.now()) {
    return hsWithCacheLock(() => hsPruneExpiredStorageUnlocked(store, now));
  }

  function hsMigrateLegacySlot(store, expectedGen, expectedSavedAt, now = Date.now()) {
    return hsWithCacheLock(() => {
      if (hsIsAuthSwitching(store, now) || hsReadAuthGen(store) !== expectedGen) return false;
      const latest = store?.get?.(HS_CACHE_KEY, null);
      if (!hsIsValidStoredEntry(latest, expectedGen, now)
        || latest.savedAt !== expectedSavedAt || !hsSlotHasSublabel(latest.slot)) {
        return false;
      }
      store?.set?.(HS_CACHE_KEY, {
        v: 2, authGen: latest.authGen, savedAt: latest.savedAt,
        slot: hsSanitizeSlotForCache(latest.slot),
      });
      return true;
    });
  }

  function hsLoadCachedSlots(store, slotSavedAt, now = Date.now()) {
    if (hsIsAuthSwitching(store, now)) {
      hsPruneExpiredStorage(store, now);
      return [];
    }
    const raw = store?.get?.(HS_CACHE_KEY, null);
    const curGen = hsReadAuthGen(store);
    if (!hsIsValidStoredEntry(raw, curGen, now)) {
      if (raw !== null || hsHasRawCacheKey(store)) hsPruneExpiredStorage(store, now);
      return [];
    }
    const cleanSlot = hsSanitizeSlotForCache(raw.slot);
    if (hsSlotHasSublabel(raw.slot)) {
      hsMigrateLegacySlot(store, raw.authGen, raw.savedAt, now);
    }
    slotSavedAt.set("usage", raw.savedAt);
    return [hsMarkCachedCopy(cleanSlot, raw.savedAt, now)];
  }

  function hsSaveCachedSlots(store, slots, slotSavedAt, persistIds, reqAuthGen, now = Date.now(), reqSwitching = false) {
    const usage = (Array.isArray(slots) ? slots : []).find((s) => s?.id === "usage");
    const savedAt = slotSavedAt.get("usage");
    const shouldPersist = persistIds.has("usage");
    return hsWithCacheLock(() => {
      if (reqSwitching || hsIsAuthSwitching(store, now)) {
        store?.del?.(HS_CACHE_KEY);
        return;
      }
      if (hsReadAuthGen(store) !== reqAuthGen) return;
      if (!usage || (usage.state === "ok" && !hsHasReadableStatus(usage))) {
        store?.del?.(HS_CACHE_KEY);
        return;
      }
      if (!hsHasReadableStatus(usage) || typeof savedAt !== "number"
        || !Number.isFinite(savedAt) || now - savedAt > HS_CACHE_TTL_MS || savedAt > now + 60e3) {
        hsPruneExpiredStorageUnlocked(store, now);
        return;
      }
      if (shouldPersist) {
        const latest = store?.get?.(HS_CACHE_KEY, null);
        if (hsIsObj(latest) && latest.v === 2 && latest.authGen === reqAuthGen
          && typeof latest.savedAt === "number" && latest.savedAt > savedAt
          && now - latest.savedAt <= HS_CACHE_TTL_MS) {
          return;
        }
        store?.set?.(HS_CACHE_KEY, {
          v: 2, authGen: reqAuthGen, savedAt, slot: hsSanitizeSlotForCache(usage),
        });
      }
    });
  }

  function hsEvictExpiredSlots(store, slots, slotSavedAt, now = Date.now()) {
    hsPruneExpiredStorage(store, now);
    const savedAt = slotSavedAt.get("usage");
    if (typeof savedAt !== "number" || !Number.isFinite(savedAt)) return { changed: false, slots };
    if (now - savedAt <= HS_CACHE_TTL_MS && savedAt <= now + 60e3) return { changed: false, slots };
    slotSavedAt.delete("usage");
    let changed = false;
    const next = (Array.isArray(slots) ? slots : []).map((s) => {
      if (s?.id !== "usage" || !hsHasReadableStatus(s)) return s;
      changed = true;
      return hsExpireUsageSlot(s);
    });
    return { changed, slots: next };
  }

  function hsExpireUsageSlot(slot, errMsg) {
    return {
      id: "usage",
      name: slot?.name || "订阅用量",
      label: slot?.label || "用量",
      icon_url: slot?.icon_url || "",
      state: "error",
      error: errMsg || "暂不可用",
    };
  }

  const hsCache = {
    CACHE_KEY: HS_CACHE_KEY,
    AUTH_GEN_KEY: HS_AUTH_GEN_KEY,
    AUTH_PENDING_PREFIX: HS_AUTH_PENDING_PREFIX,
    CACHE_TTL_MS: HS_CACHE_TTL_MS,
    isValidSlot: hsIsValidSlot,
    hasReadableStatus: hsHasReadableStatus,
    isServerCached: hsIsServerCached,
    resolveObservedAt: hsResolveObservedAt,
    markCachedCopy: hsMarkCachedCopy,
    readAuthGen: hsReadAuthGen,
    isAuthSwitching: hsIsAuthSwitching,
    bumpAuthGen: hsBumpAuthGen,
    beginAuthSwitch: hsBeginAuthSwitch,
    endAuthSwitch: hsEndAuthSwitch,
    sanitizeSlotForCache: hsSanitizeSlotForCache,
    pruneExpiredStorage: hsPruneExpiredStorage,
    evictExpiredSlots: hsEvictExpiredSlots,
    loadCachedSlots: hsLoadCachedSlots,
    saveCachedSlots: hsSaveCachedSlots,
    expireUsageSlot: hsExpireUsageSlot,
  };
  void shared;
});
