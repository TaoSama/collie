collieApp.register(function* (shared) {
  "use strict";
  yield {
    get validTimestamp() { return validTimestamp; },
    get statusIsBlocked() { return statusIsBlocked; },
    get statusSubKind() { return statusSubKind; },
    get statusBucket() { return statusBucket; },
    get statusLeaderState() { return statusLeaderState; },
    get resolveStatusSortTime() { return resolveStatusSortTime; },
    get compareStatusRows() { return compareStatusRows; },
    get statusSubtitlePrefixHTML() { return statusSubtitlePrefixHTML; },
    get mergedCountHTML() { return mergedCountHTML; },
  };

  const RUNNING_STATES = new Set(["working", "compacting", "waiting", "starting"]);
  const SRC_ORDER = { pane: 0, ext: 1, hist: 2 };
  const cmpLex = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

  function validTimestamp(v) {
    if (v == null || v === "" || v === 0) return 0;
    if (typeof v === "number") return Number.isFinite(v) && v > 0 ? v : 0;
    const ms = Date.parse(v);
    return Number.isFinite(ms) && ms > 0 ? ms : 0;
  }

  function rawStateOf(r) {
    return r.rawStatus ?? r.status ?? "";
  }

  // Priority in the status view:
  //   blocked > running (strictly beats manual unread) > unread > idle/recent/term.
  function statusIsBlocked(r) {
    if (!r || r.bucket === "term") return false;
    if (r.src === "ext") return !!(r.live && rawStateOf(r) === "blocked");
    return !r.quietAsk && (rawStateOf(r) === "blocked" || r.bucket === "attn");
  }

  function statusIsRunning(r) {
    if (!r || r.bucket === "term" || statusIsBlocked(r)) return false;
    if (r.quietAsk) return true;
    const raw = rawStateOf(r);
    if (r.src === "ext") return !!(r.live && (RUNNING_STATES.has(raw) || raw === ""));
    if (r.src === "hist") return false;
    if (RUNNING_STATES.has(raw)) return true;
    return !raw && r.bucket === "going";
  }

  function statusIsUnread(r) {
    if (!r || r.bucket === "term" || statusIsBlocked(r) || statusIsRunning(r)) return false;
    const raw = rawStateOf(r);
    if (raw === "done") return true;
    if (r.mark?.unread) return true;
    return !raw && r.bucket === "done";
  }

  function statusSubKind(r) {
    if (statusIsBlocked(r)) return "blocked";
    if (statusIsRunning(r)) return "running";
    if (statusIsUnread(r)) return "unread";
    return "";
  }

  function statusBucket(r) {
    if (!r) return "recent";
    if (r.bucket === "term") return "term";
    if (statusIsBlocked(r)) return "attn";
    if (statusIsRunning(r) || statusIsUnread(r)) return "going";
    return r.bucket === "going" || r.bucket === "done" ? "recent" : (r.bucket || "recent");
  }

  function statusLeaderState(r) {
    if (statusIsBlocked(r)) return "attn";
    if (r.pinned) return "pinned";
    const sub = statusSubKind(r);
    if (sub === "running" || sub === "unread") return "going:" + sub;
    return statusBucket(r);
  }

  // Stable event time used to interleave unread and running rows without jitter.
  // Never reads streaming `updated`, `mark.at`, or SSE arrival time.
  function resolveStatusSortTime(r) {
    const sub = statusSubKind(r);
    if (sub === "unread") {
      return validTimestamp(r.doneSince)
        || validTimestamp(r.mark?.unread_at)
        || validTimestamp(r.endedAt)
        || validTimestamp(r.humanAt)
        || validTimestamp(r.startedAt)
        || 0;
    }
    if (sub === "running") {
      return validTimestamp(r.humanAt)
        || validTimestamp(r.startedAt)
        || 0;
    }
    return validTimestamp(r.endedAt)
      || validTimestamp(r.humanAt)
      || validTimestamp(r.startedAt)
      || 0;
  }

  function workspaceSortNum(r) {
    if (r.src !== "pane") return Infinity;
    if (typeof r.wsNum === "number" && Number.isFinite(r.wsNum)) return r.wsNum;
    const m = String(r.ws || "").match(/^w(\d+)(?:@|$)/);
    return m ? Number(m[1]) : Infinity;
  }

  function compareStatusTie(a, b) {
    const mc = cmpLex(String(a.machine || ""), String(b.machine || ""));
    if (mc !== 0) return mc;
    const sa = SRC_ORDER[a.src] ?? 9, sb = SRC_ORDER[b.src] ?? 9;
    if (sa !== sb) return sa - sb;
    const wa = workspaceSortNum(a), wb = workspaceSortNum(b);
    if (wa !== wb) return wa < wb ? -1 : 1;
    return cmpLex(String(a.id || ""), String(b.id || ""));
  }

  function compareStatusRows(a, b) {
    const ta = resolveStatusSortTime(a), tb = resolveStatusSortTime(b);
    const ha = ta > 0 ? 1 : 0, hb = tb > 0 ? 1 : 0;
    if (ha !== hb) return hb - ha;
    if (ta !== tb) return tb - ta;
    return compareStatusTie(a, b);
  }

  function statusPrefixWord(r) {
    const sub = statusSubKind(r);
    if (sub === "unread") return globalThis.CollieI18n?.t("side.grp.done") ?? "完成未看";
    if (sub !== "running") return "";
    if (r.quietAsk) return globalThis.CollieI18n?.t("side.running") ?? "正在运行";
    const raw = rawStateOf(r);
    if (raw === "compacting") return globalThis.CollieI18n?.t("status.compacting") ?? "正在压缩上下文";
    if (raw === "waiting") return globalThis.CollieI18n?.t("side.state.waiting") ?? "等后台任务";
    if (raw === "starting") return globalThis.CollieI18n?.t("status.starting") ?? "启动中";
    if (r.src === "ext" && raw === "working") return globalThis.CollieI18n?.t("side.ext.working") ?? "在干活";
    return globalThis.CollieI18n?.t("side.running") ?? "正在运行";
  }

  function statusSubtitlePrefixHTML(r) {
    const sub = statusSubKind(r);
    const word = statusPrefixWord(r);
    if (!word) return "";
    const cls = sub === "unread" ? "st-done" : "st-run";
    return `<span class="sub-st ${cls}">${(0, shared.esc)(word)}</span>`;
  }

  function mergedCountHTML(rows) {
    let unread = 0, running = 0;
    for (const r of rows) {
      const sub = statusSubKind(r);
      if (sub === "unread") unread++;
      else if (sub === "running") running++;
    }
    const parts = [];
    if (unread) {
      const label = globalThis.CollieI18n?.t("side.dualUnread", { n: unread }) ?? `${unread} 未看`;
      parts.push(`<span class="cd-unread">${(0, shared.esc)(label)}</span>`);
    }
    if (running) {
      const label = globalThis.CollieI18n?.t("side.dualRunning", { n: running }) ?? `${running} 在跑`;
      parts.push(`<span class="cd-run">${(0, shared.esc)(label)}</span>`);
    }
    if (!parts.length) return "";
    return `<span class="count count-dual">${parts.join('<span class="cd-sep" aria-hidden="true">·</span>')}</span>`;
  }
});
