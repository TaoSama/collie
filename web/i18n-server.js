/* Collie i18n — pure-frontend localizers for server-emitted quota, event and status strings.
   Loaded last among i18n scripts so applyDOM() runs once all dictionaries are registered. */
(() => {
  "use strict";
  const I = globalThis.CollieI18n;
  if (!I) return;

  const QUOTA_EXACT = {
    "订阅用量": "Subscription usage",
    "订阅额度": "Subscription quota",
    "今日用量": "Today's usage",
    "今日": "Today",
    "其他在线电脑": "Other online computers",
    "用量 · 未检测到订阅": "Usage · No subscriptions detected",
    "未检测到登录": "No active sign-in",
    "点击卡片切换顶栏显示": "Click a card to pin in header",
    "跟随模型": "Follow model",
    "顶栏自动跟随当前会话模型": "Automatically follow current session model",
    "全部": "All",
    "顶栏同时展示全部订阅": "Show all subscriptions in header",
    "可用": "Available",
    "缓存": "Cached",
    "已重置": "Reset",
    "待刷新": "Refresh needed",
    "即将重置": "Resetting soon",
    "等待刷新": "Waiting to refresh",
    "等待本机 Agent 刷新": "Waiting for local agent refresh",
    "缓存已过期 · 等待刷新": "Cache expired · Waiting to refresh",
    "使用缓存": "Using cached data",
    "节点暂离线": "Node offline",
    "用量接口限流，已自动退避": "Usage API rate limited, backing off",
    "上游暂未返回额度窗口": "Upstream returned no quota windows",
    "采集超时": "Collection timed out",
    "已限流": "Rate limited",
    "读取失败": "Read failed",
    "暂不可用": "Unavailable",
    "需升级节点": "Node update required",
    "采集失败": "Collection failed",
    "今日无用量": "No usage today",
    "月": "Month",
    "加量": "Boost",
    "周": "Week",
    "日": "Day",
  };

  function localizeQuotaText(text) {
    if (I.getLang() !== "en" || !text) return String(text ?? "");
    const raw = String(text);
    if (Object.prototype.hasOwnProperty.call(QUOTA_EXACT, raw)) return QUOTA_EXACT[raw];
    let s = raw;
    s = s.replace(/^点击取消固定\s+(.+?)，恢复跟随当前会话模型$/, "Click to unpin $1 and follow the current session model");
    s = s.replace(/^点击在顶栏固定显示\s+(.+)$/, "Click to pin $1 in the header");
    s = s.replace(/^已扫描\s+(\d+)\s*台在线电脑/, "Scanned $1 online computers");
    s = s.replace(/^(\d+)\s*台今日无用量$/, "$1 idle today");
    s = s.replace(/^(\d+)\s*台在线电脑$/, "$1 online computers");
    s = s.replace(/^(\d+)\s*台电脑\s*·\s*(\d+)\s*个订阅$/, "$1 computers · $2 subscriptions");
    s = s.replace(/^(\d+)\s*个订阅$/, "$1 subscriptions");
    s = s.replace(/(\d+)\/(\d+)\s*可用/g, "$1/$2 available");
    s = s.replace(/剩余\s+(\d+%)\s*（已用\s*(\d+%)）/g, "$1 left ($2 used)");
    s = s.replace(/：\s*剩余\s+(\d+%)\s*（已用\s*(\d+%)）/g, ": $1 left ($2 used)");
    s = s.replace(/^剩\s*(\d+%)$/, "$1 left");
    s = s.replace(/^用\s*(\d+%)$/, "$1 used");
    s = s.replace(/^剩余\s+(.+)$/, "$1 left");
    s = s.replace(/预计\s+(.+?)\s+恢复/g, "Expected reset $1");
    s = s.replace(/即将重置（([^）]+)）/g, "Resetting soon ($1)");
    s = s.replace(/(\S+)\s*后（([^）]+)）/g, "in $1 ($2)");
    s = s.replace(/(\S+)\s*后重置/g, "Resets in $1");
    s = s.replace(/·\s*重置\s+/g, "· Resets ");
    s = s.replace(/·\s*今日\s+/g, "· Today ");
    s = s.replace(/^今日\s+/, "Today ");
    s = s.replace(/缓存\s*(\d+(?:\.\d+)?%)/g, "Cache $1");
    s = s.replace(/(\S+)\s*次请求/g, "$1 requests");
    s = s.replace(/读\s*(\S+)\s*\/\s*写\s*(\S+)/g, "Read $1 / Write $2");
    s = s.replace(/^读\s*(\S+)$/, "Read $1");
    s = s.replace(/^写\s*(\S+)$/, "Write $1");
    s = s.replace(/\s+已重置$/g, " reset");
    s = s.replace(/\s+待刷新$/g, " stale");
    s = s.replace(/^原重置于\s+(.+?)\s*·\s*缓存已过期$/, "Reset at $1 · Cache expired");
    s = s.replace(/：缓存已过期，等待刷新$/, ": Cache expired, waiting to refresh");
    s = s.replace(/^使用缓存（([^）\s]+)\s*前）\s*·\s*(.+)$/, (_, age, reason) => `Cached (${age} ago) · ${localizeQuotaText(reason)}`);
    s = s.replace(/^使用缓存（([^）\s]+)\s*前）$/, "Cached ($1 ago)");
    s = s.replace(/^使用缓存\s*·\s*(.+)$/, (_, reason) => `Cached · ${localizeQuotaText(reason)}`);
    s = s.replace(/·\s*缓存$/g, "· Cached");
    s = s.replace(/^订阅用量$/, "Subscription usage");
    return s;
  }

  function localizeEventText(text) {
    if (I.getLang() !== "en" || !text) return String(text ?? "");
    let s = String(text);
    s = s.replace(/^Collie 正在重启/, "Collie is restarting");
    s = s.replace(/^定时任务触发：/, "Timer triggered: ");
    s = s.replace(/^定时触发：/, "Timer triggered: ");
    return s;
  }

  function localizeServerText(text) {
    if (I.getLang() !== "en" || !text) return String(text ?? "");
    const raw = String(text);
    if (Object.prototype.hasOwnProperty.call(QUOTA_EXACT, raw)) return QUOTA_EXACT[raw];
    const map = {
      "对话框已变化": "The dialog has changed",
      "令牌不对": "Invalid token",
      "配对码无效或已过期": "Pairing code is invalid or expired",
      "配对失败": "Pairing failed",
      "这个配对码不是给手机或浏览器用的": "This pairing code is not for a phone or browser",
      "这个配对码不是给电脑用的": "This pairing code is not for a computer",
      "离线": "Offline",
      "在线": "Online",
      "运行中": "Running",
      "已停止": "Stopped",
      "未安装": "Not installed",
      "Claude 桌面版": "Claude Desktop",
      "Codex 桌面版": "Codex Desktop",
      "Antigravity 桌面版": "Antigravity Desktop",
    };
    if (Object.prototype.hasOwnProperty.call(map, raw)) return map[raw];
    return localizeQuotaText(raw);
  }

  I.registerLocalizers({ localizeQuotaText, localizeEventText, localizeServerText });

  if (typeof document !== "undefined" && document.body) {
    I.applyDOM(document);
  }
})();
