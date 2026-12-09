// Extensions (extensions/README.md): the Integrations page cards, detail pages,
// marketplaces, and shared helpers. Inbox rendering lives in ext-inbox.js.
(() => {
  const tx = (key, vars, zh) => globalThis.CollieI18n?.t(key, vars, zh) ?? (vars ? String(zh).replace(/\{(\w+)\}/g, (_, k) => (vars[k] ?? "")) : zh);
  const locManifest = (m) => globalThis.CollieI18n?.localizeExtManifest ? globalThis.CollieI18n.localizeExtManifest(m) : m;
  const extLabel = (id, fb) => globalThis.CollieI18n?.localizeExtLabel ? globalThis.CollieI18n.localizeExtLabel(id, fb) : (fb || id || "");
  let esc = (s) => String(s ?? "");
  let hhmm, calendarDate, fullTime;
  let md = (s) => esc(s);
  let workerHref = () => "";

  const { svg: ico, title: cardTitle } = window.collieIcons;
  const symTile = (name) => `<span class="ext-icon sym" aria-hidden="true">${ico(name)}</span>`;

  function init(h) {
    ({ esc, hhmm, calendarDate, fullTime, md, workerHref } = h);
  }

  const declarative = (m) => !!m.runtime?.feature || (!m.runtime?.command && !m.runtime?.builtin && !m.contributes?.connector?.id);
  const needsLogin = (m) => !!m.contributes?.connector?.login;
  function connectionIssue(key, text) {
    if (key === "login") return { key, dot: "blocked", label: tx("ext.stNotSignedIn", null, "未登录"), text: tx("ext.stNotSignedIn", null, "未登录"), login: true };
    if (key === "error") return { key, dot: "blocked", label: tx("ext.stError", null, "出错"), text: text || tx("ext.stError", null, "出错") };
    return null;
  }
  function stateOf(v) {
    const m = v.manifest;
    if (!v.setting.enabled) return { key: "off", dot: "asleep", label: tx("ext.stOff", null, "未开启"), text: tx("ext.stOff", null, "未开启") };
    if (declarative(m)) {
      if (v.status?.state === "ok") {
        return { key: "on", dot: "online", label: tx("ext.stRunning", null, "运行中"), text: v.status.account ? tx("ext.stEnabledAccount", { account: v.status.account }, "已开启 · " + v.status.account) : tx("ext.stEnabled", null, "已开启"), ok: true };
      }
      return { key: "on", dot: "online", label: tx("ext.stEnabled", null, "已开启"), text: tx("ext.stEnabledNoProc", null, "已开启（不需要运行程序）"), ok: true };
    }
    if (v.problem && !v.proc) return connectionIssue("error", tx("ext.stUnreachable", { problem: v.problem }, "连不上它所在的电脑：" + v.problem));
    const p = v.proc || { state: "starting" };
    if (p.state === "error") return connectionIssue("error", p.error || tx("ext.stStartFailed", null, "启动失败"));
    if (p.state !== "running") {
      const busyText = p.state === "installing" ? tx("ext.stInstalling", null, "正在安装，第一次大约要 1–2 分钟…") : tx("ext.stStarting", null, "正在启动…");
      return { key: needsLogin(m) ? "login" : "starting", dot: "starting", label: needsLogin(m) ? tx("ext.stNotSignedIn", null, "未登录") : tx("ext.procStarting", null, "启动中"), text: busyText, busy: true };
    }
    const s = v.status;
    if (!s) return { key: "starting", dot: "starting", label: tx("ext.procStarting", null, "启动中"), text: tx("ext.stReadingStatus", null, "正在读取状态…"), busy: true };
    if (s.state === "ok") return { key: "on", dot: "online", label: tx("ext.stRunning", null, "运行中"), text: needsLogin(m) ? (s.account ? tx("ext.stSignedInAccount", { account: s.account }, "已登录 · " + s.account) : tx("ext.stSignedIn", null, "已登录")) : tx("ext.stRunning", null, "运行中"), title: s.account_id || "", ok: true };
    if (s.state === "not_signed_in") return connectionIssue("login");
    if (p.since && Date.now() - Date.parse(p.since) < 5 * 60e3) return { key: needsLogin(m) ? "login" : "starting", dot: "starting", label: needsLogin(m) ? tx("ext.stNotSignedIn", null, "未登录") : tx("ext.procStarting", null, "启动中"), text: s.error || tx("ext.stStarting", null, "正在启动…"), busy: true };
    return connectionIssue("error", s.error);
  }
  const TONE_OF = { on: "ok", login: "attn", error: "bad", starting: "info busy", off: "off" };
  const statePill = (st) => `<span class="pill ${TONE_OF[st.key] || "off"}">${esc(st.label)}</span>`;
  const TONE = { asleep: "off", blocked: "bad" };
  const extIcon = (m, st, big) => `<span class="ext-icon ${TONE[st?.dot] || ""}${m.icon_url ? " logo" : ""}${big ? " big" : ""}" aria-hidden="true">${m.icon_url ? `<img src="${esc(m.icon_url)}" alt="">` : esc((m.label || m.name || m.id).slice(0, 1))}</span>`;
  function usesSecretLogin(v) {
    const m = v.manifest, config = v.setting.config;
    return m.contributes?.connector?.login === "secret" || (m.id === "lark-bot" && (config?.login_method === "manual" || !!config?.app_id?.trim()));
  }
  const loginWord = (v) => {
    if (usesSecretLogin(v)) return tx("ext.enterSecret", null, "填写密钥");
    const m = locManifest(v.manifest);
    return m.label ? tx("ext.signInWith", { label: m.label }, "登录" + m.label) : tx("ext.signIn", null, "登录");
  };

  function machineOptions(ms, cur, pick) {
    const M = window.collieMachines;
    return (pick ? `<option value="" disabled selected>${esc(tx("ext.pickMachine", null, "选一台电脑"))}</option>` : "") + M.options(M.choices(ms, { keep: cur }), { cur: pick ? undefined : cur });
  }
  const machineName = (ms, id) => { const x = ms.find((x) => x.id === (id || "")); return x?.local ? "hub" : x?.name || id || "hub"; };
  const sourceLabel = (m) => m.market ? tx("ext.srcMarket", null, "市场") : m.local ? tx("ext.srcLocal", null, "本地") : tx("ext.srcBuiltin", null, "内置");

  function actionsHTML(v) {
    const m = locManifest(v.manifest);
    const acts = m.contributes?.connector?.actions || [];
    if (!acts.length) return "";
    const writes = acts.some((a) => !a.readonly);
    const allowLabel = tx("ext.allowWrites", null, "允许会改动的动作");
    return `<div class="card"><div class="card-h">${cardTitle("zap", tx("ext.actionsTitle", null, "给 agent 的动作"))}</div><div class="form">
      <p class="ext-desc">${tx("ext.actionsHint", { id: esc(m.id) }, `agent 用 <code>collie ext do ${esc(m.id)} &lt;动作&gt;</code> 调用。`)}</p>
      <ul class="ext-actions">${acts.map((a) => `<li><code>${esc(a.name)}</code>${a.readonly ? "" : ` <span class="tag attn">${esc(tx("ext.tagWrites", null, "会改动"))}</span>`}${a.untrusted ? ` <span class="tag">${esc(tx("ext.tagUntrusted", null, "第三方内容"))}</span>` : ""}${a.slow ? ` <span class="tag">${esc(tx("ext.tagSlow", null, "慢"))}</span>` : ""} <span class="muted">${esc(a.description)}</span></li>`).join("")}</ul>
      ${writes ? `<div class="conv-rule"><button type="button" class="switch" role="switch" aria-checked="${!v.setting.no_writes}" aria-label="${esc(allowLabel)}" data-ext-writes></button><span>${esc(allowLabel)}</span></div>` : ""}</div></div>`;
  }

  function configFields(v, entry) {
    const m = locManifest(v.manifest);
    const props = m.configuration?.properties || {};
    return Object.entries(props).map(([k, p]) => {
      const val = v.setting.config?.[k] ?? p.default;
      if (k === "signup_avatar" && m.contributes?.connector?.capabilities?.includes("signup_avatar")) {
        return signupAvatarField(val, entry);
      }
      if (p["x-secret"]) {
        const isSet = (v.secrets || []).includes(k);
        return `<label>${esc(p.title || k)}<input type="password" autocomplete="off" data-ext-config="${esc(k)}" placeholder="${esc(isSet ? tx("ext.secretSet", null, "已设置，留空不改") : tx("ext.secretUnset", null, "未设置"))}">${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
      }
      if (p.type === "boolean") return `<label class="check"><input type="checkbox" class="switch" role="switch" data-ext-config="${esc(k)}" ${val ? "checked" : ""}><span>${esc(p.title)}${p.description ? `<small>${esc(p.description)}</small>` : ""}</span></label>`;
      if (p.enum) return `<label class="ext-field">${esc(p.title)}<select data-ext-config="${esc(k)}" data-pick="compact">${p.enum.map((e, i) => `<option value="${esc(e)}" ${e === val ? "selected" : ""}>${esc(p["x-labels"]?.[i] || e)}</option>`).join("")}</select>${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
      if (p.type === "integer") return `<label>${esc(p.title)}<input type="number" step="1" data-ext-config="${esc(k)}" data-ext-type="integer" value="${esc(val ?? "")}">${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
      if (p["x-multiline"]) return `<label class="span2 ext-textarea">${esc(p.title)}<textarea data-ext-config="${esc(k)}" rows="3"${p["x-placeholder"] ? ` placeholder="${esc(p["x-placeholder"])}"` : ""}>${esc(val ?? "")}</textarea>${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
      return `<label>${esc(p.title)}<input data-ext-config="${esc(k)}" value="${esc(val ?? "")}"${p["x-placeholder"] ? ` placeholder="${esc(p["x-placeholder"])}"` : ""}>${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
    });
  }
  function wechatAvatarField(v) {
    if (v?.manifest?.runtime?.builtin !== "wechat") return "";
    const pic = v.avatar_url ? `<img class="inbox-pic" src="${esc(v.avatar_url)}" alt="">` : "";
    return `<div class="ext-avatar"><span>${esc(tx("ext.avatar", null, "头像"))}</span><div class="ext-avatar-row">
      <span class="inbox-ava sq">${ico("user")}${pic}${logo(v.manifest.id)}</span>
      <input type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden data-ext-avatar-input>
      <button type="button" class="btn small" data-ext-avatar-pick>${esc(v.avatar_url ? tx("ext.avatarChange", null, "更换") : tx("ext.avatarUpload", null, "上传"))}</button>
      ${v.avatar_url ? `<button type="button" class="btn small danger" data-ext-avatar-clear>${esc(tx("ext.avatarReset", null, "恢复默认"))}</button>` : ""}
    </div><small>${esc(tx("ext.avatarWechatHint", null, "显示在 Duomu 的微信会话中。"))}</small></div>`;
  }
  function signupAvatarField(link, { preview, scanning }) {
    return `<div class="ext-avatar" data-signup-avatar><span>${esc(tx("ext.signupAvatar", null, "创建时的头像"))}</span><div class="ext-avatar-row">
      <span class="inbox-ava sq">${ico("user")}<img class="inbox-pic" alt="${esc(tx("ext.signupAvatarAlt", null, "头像预览"))}" ${preview ? `src="${esc(preview)}"` : "hidden"}></span>
      <input type="file" accept="image/png,image/jpeg" hidden data-signup-avatar-input>
      <button type="button" class="btn small" data-signup-avatar-pick ${scanning ? "disabled" : ""}>${esc(preview ? tx("ext.avatarChange", null, "更换") : tx("ext.avatarUpload", null, "上传"))}</button>
      <button type="button" class="btn small ghost" data-signup-avatar-clear ${preview ? "" : "hidden"} ${scanning ? "disabled" : ""}>${esc(tx("common.remove", null, "移除"))}</button>
    </div><small>${esc(tx("ext.signupAvatarHint", null, "选图后裁成正方形，点登录时上传。"))}</small>
    <details class="signup-avatar-advanced"><summary>${esc(link ? tx("ext.signupAvatarAdvSet", null, "高级选项 · 已设链接") : tx("ext.signupAvatarAdv", null, "高级选项"))}</summary>
      <label>${esc(tx("ext.signupAvatarUrl", null, "HTTPS 头像链接"))}<input type="url" data-ext-config="signup_avatar" value="${esc(link ?? "")}"><small>${esc(tx("ext.signupAvatarUrlHint", null, "可使用飞书能访问的图片链接。已选图片优先。"))}</small></label>
    </details></div>`;
  }
  function configGrid(v, entry) {
    const props = Object.entries(v.manifest.configuration?.properties || {});
    const fields = configFields(v, entry), hides = props.map(([, p]) => p.type === "boolean" && !!p["x-hide"]);
    const pick = (f) => fields.filter((_, i) => f(props[i][1], hides[i])).join("");
    const choices = pick((p) => p.type !== "boolean") + wechatAvatarField(v), switches = pick((p, h) => p.type === "boolean" && !h), hidden = pick((_, h) => h);
    return (choices ? `<div class="set-grid">${choices}</div>` : "") + (switches ? `<div class="ext-switches">${switches}</div>` : "")
      + (hidden ? `<div class="set-sub">${esc(tx("ext.hiddenInInbox", null, "收件箱里不显示"))}</div><div class="ext-switches">${hidden}</div>` : "");
  }

  function detailLine(s) {
    const d = s?.detail;
    if (!d) return "";
    const parts = [];
    if (d.window_left) parts.push(tx("ext.windowLeft", { time: d.window_left }, "回复窗口还剩 " + d.window_left));
    if (d.sends_left != null) parts.push(tx("ext.sendsLeft", { n: d.sends_left }, "可发 " + d.sends_left + " 条"));
    if (d.phase) parts.push(d.phase);
    return parts.length ? `<div class="ext-detail">${esc(parts.join(" · "))}</div>` : "";
  }

  function loginPanel(v, qr) {
    const m = locManifest(v.manifest);
    if (!qr || qr.id !== m.id) return "";
    const secretLogin = qr.botID ? qr.config?.login_method === "manual" || !!qr.config?.app_id : usesSecretLogin(v);
    if (qr.waiting) return `<div class="ext-login"><span class="spinner" aria-hidden="true"></span><div><b>${esc(tx("ext.loginPrep", null, "正在准备登录"))}</b><p class="muted">${esc(secretLogin ? tx("ext.loginPrepSecret", null, "扩展装好、启动后会自动出现密钥输入框。第一次大约要 1–2 分钟。") : tx("ext.loginPrepQr", null, "扩展装好、启动后会自动出现二维码。第一次大约要 1–2 分钟。"))}</p></div><button type="button" class="btn small ghost" data-ext-login-cancel>${esc(tx("common.cancel", null, "取消"))}</button></div>`;
    if (qr.error && !qr.kind) return `<div class="ext-login"><p class="ext-warn" role="alert">${esc(qr.error)}</p><button type="button" class="btn small ghost" data-ext-login-cancel>${esc(tx("common.close", null, "关闭"))}</button></div>`;
    if (qr.kind === "secret") return `<form class="ext-login ext-secret" data-ext-secret="${esc(qr.step || "")}"><label>${esc(qr.label || tx("ext.loginSecretLabel", null, "密钥"))}<input type="password" name="secret" autocomplete="off" required><small>${esc(qr.hint || "")} ${esc(tx("ext.loginSecretNote", null, "提交后由扩展自己保存，Duomu 不显示也不记录。"))}</small></label>${qr.error ? `<p class="ext-warn">${esc(qr.error)}</p>` : ""}<div class="form-actions"><button type="button" class="btn small ghost" data-ext-login-cancel>${esc(tx("common.cancel", null, "取消"))}</button><button class="btn primary small">${esc(tx("ext.loginSubmit", null, "提交"))}</button></div></form>`;
    if (qr.registrationComplete && !qr.done) return `<div class="ext-login"><span class="spinner" aria-hidden="true"></span><div><b>${esc(tx("ext.loginAppCreated", null, "应用已创建"))}</b>${qr.error ? `<p class="ext-warn">${esc(qr.error)}</p>` : ""}</div><button type="button" class="btn small ghost" data-ext-login-cancel>${esc(tx("common.close", null, "关闭"))}</button></div>`;
    const open = !qr.done && /^https:\/\//i.test(qr.url || "") ? `<a class="btn small" href="${esc(qr.url)}" target="_blank" rel="noopener noreferrer">${esc(tx("ext.loginOpenHere", null, "在此设备打开"))}</a>` : "";
    const appName = m.id === "lark-bot" ? extLabel("larkx", "飞书") : m.label || tx("ext.loginPhone", null, "手机");
    return `<div class="ext-login ext-qr">${qr.img ? `<img src="${esc(qr.img)}" alt="${esc(tx("ext.loginQrAlt", null, "登录二维码"))}">` : `<span class="spinner" aria-hidden="true"></span>`}<div><b>${qr.done ? esc(tx("ext.loginSuccess", null, "登录成功")) : esc(qr.label || tx("ext.loginScanPrompt", { app: appName }, `用${appName} App 扫码并确认`))}</b><p class="muted">${esc(qr.hint || (qr.done ? "" : tx("ext.loginQrHint", null, "确认后这里会自动继续，二维码过期会自动刷新。")))}</p>${qr.error ? `<p class="ext-warn">${esc(qr.error)}</p>` : ""}${open}${qr.done ? "" : `<button type="button" class="btn small ghost" data-ext-login-cancel>${esc(tx("common.cancel", null, "取消"))}</button>`}</div></div>`;
  }

  const extRank = (m) => (m?.id === "usage" ? -1 : m?.market ? 1 : m?.local ? 2 : 0);
  const skelRow = (small = false) => `<div class="row skel-row" aria-hidden="true"><span class="skel-box${small ? " sm" : ""}"></span><div class="skel-lines"><span class="skel-line"></span><span class="skel-line short"></span></div><span class="right"><span class="skel-pill"></span></span></div>`;
  const loadStatus = (text) => `<div class="skel-status" role="status"><span class="spinner small" aria-hidden="true"></span><span>${esc(text)}</span></div>`;
  const errBox = (msg, src) => `<div class="skel-err"><p class="ext-warn bad">${esc(msg)}</p><button type="button" class="btn small" data-auto-retry="${esc(src)}">${esc(tx("common.retry", null, "重试"))}</button></div>`;
  function githubHookCleanup(failures) {
    if (!failures?.length) return "";
    return `<div class="card"><div class="form"><details><summary>${esc(tx("ext.ghCleanupSummary", { n: failures.length }, `GitHub 有 ${failures.length} 个仓库的 Webhook 待清理`))}</summary>
      <p class="ext-warn">${esc(tx("ext.ghCleanupHint", null, "请先列出仓库的 Hook，确认是 Duomu 管理的地址，再用对应 ID 删除。"))}</p>
      <ul class="ext-actions">${failures.map((entry) => `<li><b>${esc(entry.repo)}</b> ${esc(entry.reason || tx("ext.ghCleanupUnconfirmed", null, "未确认删除"))}
        <div><code>${esc(entry.list_command)}</code></div><div><code>${esc(entry.delete_command)}</code></div></li>`).join("")}</ul>
      </details></div></div>`;
  }
  function convCountText(total, on) {
    return on ? tx("ext.convsCountOn", { n: total, on }, `${total} 个会话，${on} 个已交给 AI`) : tx("ext.convsCount", { n: total }, `${total} 个会话`);
  }
  function hooksList(r, inbox, markets, state = {}) {
    const list = [...(r?.extensions || [])].sort((a, b) => extRank(a.manifest) - extRank(b.manifest) || String(a.manifest?.id || "").localeCompare(String(b.manifest?.id || "")));
    const ms = r?.machines || [], convs = inbox?.convs || [];
    const row = (v) => {
      const m = locManifest(v.manifest), st = stateOf(v);
      const n = convs.filter((c) => c.ext === m.id), on = n.filter((c) => c.on).length;
      const sub = [sourceLabel(m), n.length ? convCountText(n.length, on) : "",
        (m.contributes?.connector?.capabilities || []).includes("header_status") ? tx("ext.headerStatus", null, "标题栏状态") : "",
        (m.contributes?.connector?.actions || []).length ? tx("ext.actionsCount", { n: m.contributes.connector.actions.length }, `${m.contributes.connector.actions.length} 个动作`) : ""].filter(Boolean).join(" · ");
      return `<a class="row ext-row" href="#/auto/hooks/ext/${encodeURIComponent(m.id)}">${extIcon(m, st)}
        <div><div class="meta"><b>${esc(m.name)}</b></div><div class="text">${esc(sub)}</div></div>
        <span class="right ext-row-state"><span class="ext-st">${statePill(st)}${v.setting.enabled && !declarative(m) ? `<span class="ext-st-on">${esc(machineName(ms, v.setting.machine))}</span>` : ""}</span><span class="chev" aria-hidden="true">›</span></span></a>`;
    };
    const nav = (href, title, sub, icon) => `<a class="row ext-row" href="${href}">${symTile(icon)}<div><div class="meta"><b>${esc(title)}</b></div><div class="text">${esc(sub)}</div></div><span class="right"><span class="chev" aria-hidden="true">›</span></span></a>`;
    const updates = (markets?.markets || []).filter((mk) => !mk.disabled).reduce((n, mk) => n + (mk.index || []).filter((e) => mk.installed?.[e.id] && mk.installed[e.id] !== e.version).length, 0);
    const extBody = r
      ? (list.map(row).join("") || `<div class="empty-row with-ico">${ico("package")}<div>${esc(tx("ext.emptyList", null, "没有可用的扩展"))}</div></div>`)
      : state.extErr ? errBox(tx("ext.loadListFail", { err: state.extErr }, "读取扩展列表失败：" + state.extErr), "ext") : skelRow() + skelRow() + skelRow() + loadStatus(tx("ext.loadingList", null, "正在读取扩展…"));
    const marketsSub = markets
      ? (updates ? tx("ext.marketsCountUp", { n: (markets.markets || []).length, u: updates }, `${(markets.markets || []).length} 个市场 · ${updates} 个可更新`) : tx("ext.marketsCount", { n: (markets.markets || []).length }, `${(markets.markets || []).length} 个市场`))
      : state.marketsErr ? tx("ext.marketsLoadFail", null, "读取市场失败，点进去重试") : tx("ext.marketsLoading", null, "正在读取市场…");
    return `<p class="panel-intro">${esc(tx("ext.hooksIntro", null, "接上飞书、微信，就能在那边和 Collie 对话；有的扩展还能让 agent 多做些事。扩展默认都关着，点进去开启、登录后才生效。"))}</p>
      ${githubHookCleanup(r?.webhook_cleanup)}
      <div class="card"${!r && !state.extErr ? ' aria-busy="true"' : ""}><div class="card-h">${cardTitle("package", tx("ext.sectionTitle", null, "扩展"))}</div><div class="rows">${extBody}</div></div>
      <div class="card"><div class="rows">
        ${nav("#/auto/hooks/reply", tx("ext.replyNav", null, "唤起与回复"), tx("ext.replyNavSub", { trigger: r?.trigger || r?.default_trigger || "/ai" }, `触发词 ${r?.trigger || r?.default_trigger || "/ai"} · 回复尾标`), "message-square-reply")}
        ${nav("#/auto/hooks/markets", tx("ext.marketsNav", null, "扩展市场"), marketsSub, "store")}
      </div></div>`;
  }

  const pageHead = (title, sub = "", icon = "") => `<div class="sub-head"><a class="sub-back" href="#/auto" data-sub-back aria-label="${esc(tx("ext.backHooks", null, "返回接入"))}">${esc(tx("ext.backHooksShort", null, "‹ 接入"))}</a>${icon ? `<div class="ext-head">${icon}<div><h3>${title}</h3>${sub}</div></div>` : `<h3>${title}</h3>${sub}`}</div>`;

  function botProfile(v, bot = v.status) {
    const m = v.manifest;
    if (!v.setting.enabled || bot?.state !== "ok" || !m.contributes?.connector?.capabilities?.includes("bot_profile")) return "";
    const portal = `<a href="https://open.feishu.cn/app" target="_blank" rel="noopener noreferrer">${esc(tx("bot.portal", null, "飞书开放平台"))}</a>`;
    const heading = `<div class="card-h">${cardTitle("bot", tx("bot.profileTitle", null, "机器人资料"))}</div>`;
    if (bot.detail?.profile_editable === false) {
      return `<section class="card">${heading}<div class="form"><p class="ext-desc">${tx("bot.profileReadonly", { portal }, `扫码应用的名称和头像可在创建时预填。已创建的应用请在${portal}查看是否可编辑。`)}</p></div></section>`;
    }
    return `<section class="card" data-ext="${esc(m.id)}">${heading}
      <form class="form" data-bot-profile>
        ${bot.id ? `<input type="hidden" name="bot_id" value="${esc(bot.id)}">` : ""}
        <div class="set-grid">
          <label>${esc(tx("bot.profileName", null, "机器人名称"))}<input name="name" maxlength="64" autocomplete="off" placeholder="${esc(tx("bot.profileNamePh", null, "留空保留现有名称"))}"><small>${esc(tx("bot.profileNameHint", null, "更新飞书应用的简体中文名称。"))}</small></label>
          <label>${esc(tx("ext.avatar", null, "头像"))}<input name="avatar" type="file" accept="image/png,image/jpeg"><small>${esc(tx("bot.profileAvatarHint", null, "PNG 或 JPEG，宽高均大于 240 像素，最多 2 MiB。"))}</small></label>
        </div>
        <p class="ext-desc">${tx("bot.profilePermNote", { portal }, `支持开发者后台创建并已开通「修改应用信息」权限的自建应用。保存后在${portal}提交发布，审核通过后生效。`)}</p>
        <div class="form-actions"><button class="btn small">${esc(tx("bot.profileSave", null, "保存资料"))}</button></div>
      </form>
    </section>`;
  }

  function extRuntime(v, r, manualProxy = false) {
    const m = v.manifest, ms = r?.machines || [], ask = m.defaults?.machine === "ask" && !v.setting.chosen;
    const runOn = esc(tx("ext.runOn", null, "运行在"));
    const machine = declarative(m) ? "" : m.contributes?.connector?.capabilities?.includes("inbox_items") ? `<span class="ext-field">${runOn}<b>hub</b></span>` : m.local
      ? `<span class="ext-field">${runOn}<b>${esc(machineName(ms, m.local_on))}</b></span>`
      : `<label class="ext-field">${runOn}<select data-ext-machine data-pick="compact" data-title="${esc(tx("ext.runOnTitle", null, "在哪台电脑上运行"))}">${machineOptions(ms, v.setting.machine || "", ask)}</select></label>`;
    const machineNote = declarative(m) || m.contributes?.connector?.capabilities?.includes("inbox_items") ? "" : `<small class="muted ext-field-note">${esc(m.local ? tx("ext.localRunNote", null, "本地扩展，只在装了它的那台电脑上运行") : (ask ? tx("ext.askRunPrefix", null, "它只能在一台电脑上运行，先选好再开启。") : "") + tx("ext.switchRunNote", null, "换电脑会停掉原来那台上的；登录状态留在原来那台，新电脑上可能要重新登录。"))}</small>`;
    const proxy = declarative(m) ? "" : `<label class="ext-field ext-proxy">${esc(tx("ext.proxyLabel", null, "网络代理"))}<input type="text" data-ext-proxy ${manualProxy ? "data-ext-proxy-manual" : ""} inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="${esc(tx("ext.proxyPh", null, "跟随这台电脑"))}" value="${esc(v.setting.proxy || "")}"><small class="muted">${esc(tx("ext.proxyHint", null, "留空沿用所在电脑的代理设置；填 direct 直连；填 http://主机:端口 时，它的网络请求都走这个代理（本机地址除外）。改了会重启扩展。"))}</small></label>`;
    return { machine, machineNote, proxy };
  }

  function extPageSections(v, st) {
    const m = locManifest(v.manifest), on = v.setting.enabled;
    const danger = (attr, label, note) => `<button type="button" class="btn small danger" ${attr}>${esc(label)}</button><small class="muted">${esc(note)}</small>`;
    const hostSep = globalThis.CollieI18n?.isEn?.() ? ", " : "、";
    const notes = `<div class="card"><div class="card-h">${cardTitle("info", tx("ext.notesTitle", null, "说明"))}</div><div class="form">
        <p class="ext-desc">${esc(m.description)}</p>
        ${m.warning ? `<p class="ext-warn">${esc(m.warning)}</p>` : ""}
        ${m.market ? `<p class="ext-desc">${esc(tx("ext.fromMarket", { repo: m.market.repo, ref: m.market.package ? m.market.package.replace(/^release:/, "Release ") : (m.market.commit || "").slice(0, 7) }, `从市场 ${m.market.repo}（${m.market.package ? m.market.package.replace(/^release:/, "Release ") : (m.market.commit || "").slice(0, 7)}）安装`))}</p>` : ""}
        ${m.local ? `<p class="ext-warn">${esc(tx("ext.fromLocal", { id: m.id, ver: m.version }, `从本地目录（${m.id}/pkg/${m.version}）加载，Duomu 不检查它的内容，请确认来源可信。`))}</p>` : ""}
        ${(m.permissions?.network || []).length ? `<p class="ext-desc">${esc(tx("ext.networkHosts", { hosts: m.permissions.network.join(hostSep) }, `会连接这些网站：${m.permissions.network.join("、")}`))}</p>` : ""}
      </div></div>`;
    const logs = v.proc?.logs?.length ? `<div class="card"><details class="ext-logs"><summary class="card-h">${cardTitle("scroll-text", tx("ext.recentLogs", null, "最近日志"))}</summary><pre>${esc(v.proc.logs.join("\n"))}</pre></details></div>` : "";
    const management = `<div class="card" data-ext="${esc(m.id)}"><div class="form ext-danger">
        ${on ? danger("data-ext-disable", tx("ext.disableExt", null, "关闭扩展"), m.runtime?.feature ? tx("ext.disableFeatureNote", null, "关闭后立即停用该功能，配置会保留。") : tx("ext.disableConnectorNote", null, "只是暂停收发，数据和登录都还在。")) : `<button type="button" class="btn small" data-ext-enable>${esc(tx("ext.enable", null, "开启"))}</button><small class="muted">${esc(m.runtime?.feature ? tx("ext.enableFeatureNote", null, "开启后立即生效。") : tx("ext.enableConnectorNote", null, "开启后开始收发。"))}</small>`}
        ${on && st.ok && needsLogin(m) ? danger("data-ext-logout", tx("ext.logout", null, "退出登录"), tx("ext.logoutNote", null, "会清掉登录状态，之后要重新登录。")) : ""}
        ${m.market ? danger("data-ext-uninstall", tx("ext.uninstall", null, "卸载"), tx("ext.uninstallNote", null, "停掉它，删掉它的设置和安装包。")) : ""}
      </div></div>`;
    return { notes, logs, management };
  }

  function extPage(v, r, qr, inbox, state = {}) {
    if (!v) {
      const h = esc(tx("ext.extTitle", null, "扩展"));
      if (!r && state.extErr) return pageHead(h) + `<div class="card">${errBox(tx("ext.loadOneFail", { err: state.extErr }, "读取扩展信息失败：" + state.extErr), "ext")}</div>`;
      if (!r && state.extLoading) return pageHead(h) + `<div class="card" aria-busy="true"><div class="rows">${skelRow()}</div>${loadStatus(tx("ext.loadingOne", null, "正在读取扩展信息…"))}</div>`;
      return pageHead(h) + `<div class="card"><div class="empty-row">${esc(tx("ext.notFound", null, "没有这个扩展"))}</div></div>` + githubHookCleanup(r?.webhook_cleanup);
    }
    const m = locManifest(v.manifest), st = stateOf(v);
    const primary = st.key === "off" ? (needsLogin(m) ? `<button class="btn primary" data-ext-login>${esc(loginWord(v))}</button>` : `<button class="btn primary" data-ext-enable>${esc(tx("ext.enable", null, "开启"))}</button>`)
      : st.login && needsLogin(m) && !(qr && qr.id === m.id) ? `<button class="btn primary" data-ext-login>${esc(loginWord(v))}</button>` : "";
    const convs = (inbox?.convs || []).filter((c) => c.ext === m.id);
    const multiBot = m.id === "lark-bot" && m.contributes?.connector?.capabilities?.includes("multi_bot");
    const { machine, machineNote, proxy } = extRuntime(v, r, multiBot);
    const { notes, logs, management } = extPageSections(v, multiBot ? {} : st);
    if (multiBot) return collieLarkBotSettings.page(v, r?.machines || [], qr, convs, state, {
      esc, ico, cardTitle, pageHead, extIcon, st, machineName, machine, machineNote, proxy, notes, logs, management, botProfile, actionsHTML, loginPanel, detailLine,
    });
    const convCount = convCountText(convs.length, convs.filter((c) => c.on).length);
    return `${pageHead(esc(m.name), `<span class="muted">${esc(m.version)} · ${esc(sourceLabel(m))}</span>`, extIcon(m, st, true))}
      <div class="card ext-card" data-ext="${esc(m.id)}"><div class="form">
        <div class="ext-status">${statePill(st)}<div><b${st.title ? ` title="${esc(st.title)}"` : ""}>${esc(st.text)}</b>${st.busy ? `<span class="spinner small" aria-hidden="true"></span>` : ""}${detailLine(v.status)}</div>${machine}${primary}</div>
        ${machineNote}${proxy}${loginPanel(v, qr)}
      </div></div>
      ${botProfile(v)}
      ${m.id === "github" ? githubHookCleanup(r?.webhook_cleanup) + collieGitHubInbox.connection(inbox?.channels?.github, esc) : ""}
      ${m.configuration ? `<div class="card" data-ext="${esc(m.id)}"><div class="card-h">${cardTitle("settings-2", tx("ext.settingsTitle", null, "设置"))}</div><div class="form ext-config">${configGrid(v, { preview: state.signupAvatarPreview, scanning: qr?.id === m.id && !qr.done && (!qr.error || !!qr.kind) })}<div class="form-actions"><span class="ext-dirty muted">${esc(tx("ext.dirtyHint", null, "有改动，保存后生效"))}</span><button class="btn small" data-ext-save>${esc(tx("ext.saveSettings", null, "保存设置"))}</button></div></div></div>` : ""}
      ${m.id === "small-model" ? `<div id="sm-panel-mount" data-ext-custom="small-model"></div>` : ""}
      ${m.id === "larkx" ? `<div id="mt-panel-mount" data-ext-custom="larkx"></div>` : ""}
      <div data-ext="${esc(m.id)}">${actionsHTML(v)}</div>
      ${m.contributes?.connector?.capabilities?.some((c) => c === "archive" || c === "receive") ? `<div class="card"><div class="rows"><a class="row ext-row" href="#/auto" data-auto-tab="inbox">${symTile("inbox")}<div><div class="meta"><b>${esc(tx("ext.convsCardTitle", null, "会话"))}</b></div><div class="text">${esc(tx("ext.convsCardSub", { count: convCount }, `${convCount}，在收件箱里打开要处理的`))}</div></div><span class="right"><span class="chev" aria-hidden="true">›</span></span></a></div></div>` : ""}
      ${notes}${logs}${management}`;
  }

  function replyPage(r, state = {}) {
    const h = esc(tx("ext.replyNav", null, "唤起与回复"));
    if (!r && state.extErr) return pageHead(h) + `<div class="card">${errBox(tx("ext.replyLoadFail", { err: state.extErr }, "读取设置失败：" + state.extErr), "ext")}</div>`;
    if (!r && state.extLoading) return pageHead(h) + `<div class="card" aria-busy="true"><div class="rows">${skelRow()}</div>${loadStatus(tx("ext.replyLoading", null, "正在读取设置…"))}</div>`;
    return `${pageHead(h)}
      <div class="card"><form class="form" id="ext-settings-form">
        <div class="set-grid">
          <label>${esc(tx("ext.triggerLabel", null, "触发词"))}<input name="trigger" value="${esc(r?.trigger || "")}" placeholder="${esc(r?.default_trigger)}" autocorrect="off" autocapitalize="off" spellcheck="false"><small>${esc(tx("ext.triggerHint", { def: r?.default_trigger || "/ai" }, `打开处理的会话里，以它开头的消息才交给 agent；留空用 ${r?.default_trigger}。微信的绑定人不需要`))}</small></label>
          <label>${esc(tx("ext.otherTriggerLabel", null, "他人唤起词"))}<input name="other_trigger" value="${esc(r?.other_trigger || "")}" placeholder="${esc(r?.default_other_trigger || "/aiq")}" autocorrect="off" autocapitalize="off" spellcheck="false"><small>${esc(tx("ext.otherTriggerHint", { def: r?.default_other_trigger || "/aiq" }, `留空用 ${r?.default_other_trigger || "/aiq"}。不能含空白，最长 16 字；不能与触发词相同，或以触发词加冒号开头`))}</small></label>
          <label class="check span2"><input type="checkbox" class="switch" role="switch" name="other_trigger_enabled" ${r?.other_trigger_enabled ? "checked" : ""}><span>${esc(tx("ext.otherTriggerEnabled", null, "他人定向唤起"))}<small>${esc(tx("ext.otherTriggerEnabledHint", null, "开启后，他人的裸触发词不再唤起你：使用他人唤起词（群聊/文档 @我 + /aiq 或 /aiq + @我、私聊 /aiq）无需先开单会话权限，仍按非本人受限规则执行；普通 /ai（群聊/文档需真 @你）仍需先开会话处理与任何人；自己的触发方式不变"))}</small></span></label>
          <label class="span2">${esc(tx("ext.footerLabel", null, "回复尾标"))}<input name="footer" value="${esc(r?.footer || "")}" placeholder="${esc(r?.default_footer)}" autocorrect="off" autocapitalize="off" spellcheck="false">
            <small>${esc(tx("ext.footerHint", null, "留空用默认。可用：{agent} {model} {effort} {elapsed} 耗时 {machine} 电脑 {worker} {ctx} 上下文 {time} {by} 谁唤起的。尾标也用来认出 Collie 自己发的消息"))}</small></label>
        </div>
        <div class="form-actions"><button class="btn primary small">${esc(tx("common.save", null, "保存"))}</button></div>
      </form></div>`;
  }

  function marketsHTML(mr, state = {}) {
    const ms = mr?.markets || [];
    const entryTile = (e, have) => { const u = have && icons[e.id]; return u ? `<span class="ext-icon logo" aria-hidden="true"><img src="${esc(u)}" alt=""></span>` : symTile("package"); };
    const entry = (m, e) => {
      const loc = locManifest(e);
      const have = m.installed?.[e.id], newer = have && have !== e.version;
      const st = !have ? "" : newer ? `<span class="pill info">${esc(tx("ext.marketUpdatePill", { ver: have }, `可更新 · 已装 ${have}`))}</span>` : `<span class="pill ok">${esc(tx("ext.marketInstalled", null, "已安装"))}</span>`;
      const dis = m.disabled || m.error ? " disabled" : "";
      const act = !have ? `<button class="btn small" data-market-install="${esc(e.id)}"${dis}>${esc(tx("ext.marketInstall", null, "安装"))}</button>`
        : newer ? `<button class="btn small primary" data-market-install="${esc(e.id)}"${dis}>${esc(tx("ext.marketUpdateTo", { ver: e.version }, `更新到 ${e.version}`))}</button>` : "";
      return `<li class="row market-entry">${entryTile(e, have)}<div><div class="meta"><b>${esc(loc.name || e.id)}</b><span class="mono">${esc(e.id)} ${esc(e.version)}</span></div><div class="text">${esc(loc.description || "")}</div></div><span class="right market-act">${st}${act}</span></li>`;
    };
    const market = (m) => `<div class="card market" data-market="${esc(m.repo)}">
        <div class="card-h market-h">${symTile("folder-git-2")}<div class="market-t"><b>${esc(m.name || m.repo)}</b><span class="muted mono">${esc(m.repo)}${m.ref ? "@" + esc(m.ref) : ""}${m.commit ? " · " + esc(m.commit.slice(0, 7)) : ""}</span></div>
          ${m.disabled ? `<span class="pill off">${esc(tx("ext.marketDisabled", null, "已停用"))}</span>` : m.error ? `<span class="pill bad">${esc(tx("ext.stError", null, "出错"))}</span>` : `<span class="pill ok">${esc(tx("ext.marketAvail", null, "可用"))}</span>`}${m.has_token ? `<span class="pill plain off">${esc(tx("ext.marketHasToken", null, "有 token"))}</span>` : ""}
          <button class="btn small" data-market-disable="${!m.disabled}">${esc(m.disabled ? tx("ext.marketEnable", null, "启用") : tx("ext.marketDisable", null, "停用"))}</button>
          <button class="btn small danger" data-market-remove>${esc(tx("common.remove", null, "移除"))}</button></div>
        ${!m.disabled && m.error ? `<p class="ext-warn bad market-err">${esc(m.error)}</p>` : ""}
        <ul class="rows">${(m.index || []).map((e) => entry(m, e)).join("") || (m.disabled || m.error ? "" : `<li class="empty-row">${esc(tx("ext.marketEmpty", null, "这个市场里还没有扩展"))}</li>`)}</ul></div>`;
    const body = mr
      ? `${state.error ? `<div class="card">${errBox(tx("ext.marketRefreshFail", { err: state.error }, "刷新扩展市场失败：" + state.error), "markets")}</div>` : ""}${ms.map(market).join("") || `<div class="card"><div class="empty-row with-ico">${ico("store")}<div>${esc(tx("ext.marketNone", null, "还没有市场，在下面添加一个"))}</div></div></div>`}`
      : state.error ? `<div class="card">${errBox(tx("ext.marketReadFail", { err: state.error }, "读取扩展市场失败：" + state.error), "markets")}</div>`
      : `<div class="card market" aria-busy="true"><div class="card-h market-h"><span class="skel-box sm" aria-hidden="true"></span><div class="market-t skel-lines"><span class="skel-line"></span><span class="skel-line short"></span></div></div><div class="rows">${skelRow(true)}${skelRow(true)}</div>${loadStatus(tx("ext.marketLoading", null, "正在读取扩展市场…"))}</div>`;
    return `${pageHead(esc(tx("ext.marketsNav", null, "扩展市场")))}
      <div class="market-bar"><p class="ext-desc">${esc(tx("ext.marketIntro", null, "订阅用量、飞书、微信和工作台是自带的，其他扩展从市场安装。市场就是一个 GitHub 仓库，根目录放 collie-marketplace.json（格式见 extensions/README.md）。"))}</p>
        ${mr && ms.length ? `<button class="btn small" data-market-refresh>${ico("refresh-cw")}${esc(tx("common.refresh", null, "刷新"))}</button>` : ""}</div>
      ${body}
      <div class="card"><div class="card-h">${cardTitle("plus", tx("ext.marketAddTitle", null, "添加市场"))}</div>
        <form class="form" id="market-form"><div class="set-grid">
          <label>${esc(tx("ext.marketRepo", null, "仓库"))}<input name="repo" placeholder="owner/name" autocorrect="off" autocapitalize="off" spellcheck="false" required></label>
          <label>${esc(tx("ext.marketRef", null, "分支或标签"))}<input name="ref" placeholder="${esc(tx("ext.marketRefPh", null, "默认分支"))}" autocorrect="off" autocapitalize="off" spellcheck="false"></label>
          <label class="span2">${esc(tx("ext.marketToken", null, "Token（私有仓库需要）"))}<input name="token" type="password" autocomplete="off" placeholder="${esc(tx("ext.marketTokenPh", null, "留空不改"))}"><small>${esc(tx("ext.marketTokenHint", null, "只存在 hub 上，填完不再显示。填已有市场的仓库就是更新它的分支或 token。"))}</small></label>
        </div><div class="form-actions"><button class="btn primary small">${esc(tx("ext.marketAddBtn", null, "添加或更新"))}</button></div></form></div>`;
  }

  const labels = {}, icons = {};
  function learn(r) {
    for (const v of r?.extensions || []) { labels[v.manifest.id] = v.manifest.label || v.manifest.name; icons[v.manifest.id] = v.manifest.icon_url || ""; }
    for (const c of r?.convs || []) labels[c.ext] = c.label;
    Object.assign(icons, r?.icon_urls);
    for (const [id, ch] of Object.entries(r?.channels || {})) { labels[id] = ch.label; if (ch.icon_url) icons[id] = ch.icon_url; }
  }
  const label = (source) => {
    if (!source?.startsWith("ext:")) return "";
    const id = source.slice(4);
    return extLabel(id, labels[id] || id);
  };
  function logo(id) { const u = icons[id]; return u ? `<img class="src-logo" src="${esc(u)}" alt="">` : ""; }

  const inboxApi = window.collieExtInbox ? window.collieExtInbox.create({
    getEnv: () => ({ esc, hhmm, calendarDate, fullTime, md, workerHref }),
    ico, logo, connectionIssue, statePill,
  }) : {};

  window.collieExt = {
    usesSecretLogin, signupAvatarField, init,
    hooksList, extPage, replyPage, marketsHTML, pageHead,
    wechatAvatarField, label, logo, learn, stateOf,
    ...inboxApi,
  };
})();
