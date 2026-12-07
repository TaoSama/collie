// Extensions (extensions/README.md): the 接入 page's cards, the 收件箱 of
// their conversations, and what became of each answer sent back. Only
// drawing lives here; app.js fetches and wires the clicks.
(() => {
  let esc = (s) => String(s ?? "");
  let hhmm, calendarDate, fullTime;
  let md = (s) => esc(s);
  let workerHref = () => "";

  const AI_HANDLED_LABEL = "已交给 AI";
  const PROC = { installing: "安装中", starting: "启动中", running: "运行中", error: "出错", stopped: "已停止" };
  const OUT = {
    pending: ["发送中", ""], sent: ["已发出", "ok"], deferred: ["暂缓，稍后送达", "attn"],
    uncertain: ["可能已发出，为避免重复没有重发，去原应用确认", "bad"], failed: ["没发出", "bad"], expired: ["已过期，没发出", "bad"],
  };
  const KIND = { dm: "私聊", group: "群", self: "和自己", doc: "文档评论" };
  // A direct chat with a bot (tag bot) says so, not 私聊.
  const isBot = (c) => !!c.tags?.includes("bot");
  const kindLabel = (c) => isBot(c) ? "bot" : KIND[c.kind] || c.kind || "";
  const KIND_ICON = { dm: "user", group: "users", self: "user", doc: "file-text" };
  const { svg: ico, title: cardTitle } = window.collieIcons;
  // A line icon on the same tile as an extension's logo, for the rows
  // beside them that lead somewhere else.
  const symTile = (name) => `<span class="ext-icon sym" aria-hidden="true">${ico(name)}</span>`;

  function init(h) {
    ({ esc, hhmm, calendarDate, fullTime, md, workerHref } = h);
  }

  // Where an extension is, in four words (and what to do next).
  const declarative = (m) => !!m.runtime?.feature || (!m.runtime?.command && !m.runtime?.builtin && !m.contributes?.connector?.id);
  const needsLogin = (m) => !!m.contributes?.connector?.login;
  function connectionIssue(key, text) {
    if (key === "login") return { key, dot: "blocked", label: "未登录", text: "未登录", login: true };
    if (key === "error") return { key, dot: "blocked", label: "出错", text: text || "出错" };
    return null;
  }
  function stateOf(v) {
    const m = v.manifest;
    if (!v.setting.enabled) return { key: "off", dot: "asleep", label: "未开启", text: "未开启" };
    if (declarative(m)) {
      if (v.status?.state === "ok") {
        return { key: "on", dot: "online", label: "运行中", text: "已开启" + (v.status.account ? " · " + v.status.account : ""), ok: true };
      }
      return { key: "on", dot: "online", label: "已开启", text: "已开启（不需要运行程序）", ok: true };
    }
    if (v.problem && !v.proc) return connectionIssue("error", "连不上它所在的电脑：" + v.problem);
    const p = v.proc || { state: "starting" };
    if (p.state === "error") return connectionIssue("error", p.error || "启动失败");
    if (p.state !== "running") {
      const busy = p.state === "installing" ? "正在安装，第一次大约要 1–2 分钟" : "正在启动";
      return { key: needsLogin(m) ? "login" : "starting", dot: "starting", label: needsLogin(m) ? "未登录" : "启动中", text: busy + "…", busy: true };
    }
    const s = v.status;
    if (!s) return { key: "starting", dot: "starting", label: "启动中", text: "正在读取状态…", busy: true };
    if (s.state === "ok") return { key: "on", dot: "online", label: "运行中", text: needsLogin(m) ? "已登录" + (s.account ? " · " + s.account : "") : "运行中", title: s.account_id || "", ok: true };
    if (s.state === "not_signed_in") return connectionIssue("login");
    // Just started, an extension may say "error" while it prepares (a first
    // start downloads what it needs): that is starting, not broken.
    if (p.since && Date.now() - Date.parse(p.since) < 5 * 60e3) return { key: needsLogin(m) ? "login" : "starting", dot: "starting", label: needsLogin(m) ? "未登录" : "启动中", text: s.error || "正在启动…", busy: true };
    return connectionIssue("error", s.error);
  }
  // The state as a coloured pill (app.css .pill): running green, needs you
  // amber, broken red, getting ready blue, off grey.
  const TONE_OF = { on: "ok", login: "attn", error: "bad", starting: "info busy", off: "off" };
  const statePill = (st) => `<span class="pill ${TONE_OF[st.key] || "off"}">${esc(st.label)}</span>`;
  // Its logo (or first letter) on a tile that says how it is: faded when
  // off, ringed when it needs you.
  const TONE = { asleep: "off", blocked: "bad" };
  const extIcon = (m, st, big) => `<span class="ext-icon ${TONE[st?.dot] || ""}${m.icon_url ? " logo" : ""}${big ? " big" : ""}" aria-hidden="true">${m.icon_url ? `<img src="${esc(m.icon_url)}" alt="">` : esc((m.label || m.name || m.id).slice(0, 1))}</span>`;
  function usesSecretLogin(v) {
    const m = v.manifest, config = v.setting.config;
    return m.contributes?.connector?.login === "secret" ||
      (m.id === "lark-bot" && (config?.login_method === "manual" || !!config?.app_id?.trim()));
  }
  const loginWord = (v) => usesSecretLogin(v) ? "填写密钥" : "登录" + (v.manifest.label || "");

  // Until one is chosen, none is picked; drawn as every computer picker (machines.js).
  function machineOptions(ms, cur, pick) {
    const M = window.collieMachines;
    return (pick ? `<option value="" disabled selected>选一台电脑</option>` : "") + M.options(M.choices(ms, { keep: cur }), { cur: pick ? undefined : cur });
  }
  const machineName = (ms, id) => { const x = ms.find((x) => x.id === (id || "")); return x?.local ? "hub" : x?.name || id || "hub"; };

  // The actions it offers agents (collie ext do), and the switch for the
  // ones that change something.
  function actionsHTML(v) {
    const acts = v.manifest.contributes?.connector?.actions || [];
    if (!acts.length) return "";
    const writes = acts.some((a) => !a.readonly);
    return `<div class="card"><div class="card-h">${cardTitle("zap", "给 agent 的动作")}</div><div class="form">
      <p class="ext-desc">agent 用 <code>collie ext do ${esc(v.manifest.id)} &lt;动作&gt;</code> 调用。</p>
      <ul class="ext-actions">${acts.map((a) => `<li><code>${esc(a.name)}</code>${a.readonly ? "" : ` <span class="tag attn">会改动</span>`}${a.untrusted ? ` <span class="tag">第三方内容</span>` : ""}${a.slow ? ` <span class="tag">慢</span>` : ""} <span class="muted">${esc(a.description)}</span></li>`).join("")}</ul>
      ${writes ? `<div class="conv-rule"><button type="button" class="switch" role="switch" aria-checked="${!v.setting.no_writes}" aria-label="允许会改动的动作" data-ext-writes></button><span>允许会改动的动作</span></div>` : ""}</div></div>`;
  }

  function configFields(v, entry) {
    const props = v.manifest.configuration?.properties || {};
    return Object.entries(props).map(([k, p]) => {
      const val = v.setting.config?.[k] ?? p.default;
      if (k === "signup_avatar" && v.manifest.contributes?.connector?.capabilities?.includes("signup_avatar")) {
        return signupAvatarField(val, entry);
      }
      if (p["x-secret"]) {
        const isSet = (v.secrets || []).includes(k);
        return `<label>${esc(p.title || k)}<input type="password" autocomplete="off" data-ext-config="${esc(k)}" placeholder="${isSet ? "已设置，留空不改" : "未设置"}">${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
      }
      if (p.type === "boolean") return `<label class="check"><input type="checkbox" class="switch" role="switch" data-ext-config="${esc(k)}" ${val ? "checked" : ""}><span>${esc(p.title)}${p.description ? `<small>${esc(p.description)}</small>` : ""}</span></label>`;
      if (p.enum) return `<label class="ext-field">${esc(p.title)}<select data-ext-config="${esc(k)}" data-pick="compact">${p.enum.map((e, i) => `<option value="${esc(e)}" ${e === val ? "selected" : ""}>${esc(p["x-labels"]?.[i] || e)}</option>`).join("")}</select>${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
      if (p.type === "integer") return `<label>${esc(p.title)}<input type="number" step="1" data-ext-config="${esc(k)}" data-ext-type="integer" value="${esc(val ?? "")}">${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
      return `<label>${esc(p.title)}<input data-ext-config="${esc(k)}" value="${esc(val ?? "")}">${p.description ? `<small>${esc(p.description)}</small>` : ""}</label>`;
    });
  }
  function wechatAvatarField(v) {
    if (v?.manifest?.runtime?.builtin !== "wechat") return "";
    const pic = v.avatar_url ? `<img class="inbox-pic" src="${esc(v.avatar_url)}" alt="">` : "";
    return `<div class="ext-avatar"><span>头像</span><div class="ext-avatar-row">
      <span class="inbox-ava sq">${ico("user")}${pic}${logo(v.manifest.id)}</span>
      <input type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden data-ext-avatar-input>
      <button type="button" class="btn small" data-ext-avatar-pick>${v.avatar_url ? "更换" : "上传"}</button>
      ${v.avatar_url ? `<button type="button" class="btn small danger" data-ext-avatar-clear>恢复默认</button>` : ""}
    </div><small>显示在 Collie 的微信会话中。</small></div>`;
  }
  function signupAvatarField(link, { preview, scanning }) {
    return `<div class="ext-avatar" data-signup-avatar><span>创建时的头像</span><div class="ext-avatar-row">
      <span class="inbox-ava sq">${ico("user")}<img class="inbox-pic" alt="头像预览" ${preview ? `src="${esc(preview)}"` : "hidden"}></span>
      <input type="file" accept="image/png,image/jpeg" hidden data-signup-avatar-input>
      <button type="button" class="btn small" data-signup-avatar-pick ${scanning ? "disabled" : ""}>${preview ? "更换" : "上传"}</button>
      <button type="button" class="btn small ghost" data-signup-avatar-clear ${preview ? "" : "hidden"} ${scanning ? "disabled" : ""}>移除</button>
    </div><small>选图后裁成正方形，点登录时上传。</small>
    <details class="signup-avatar-advanced"><summary>高级选项${link ? " · 已设链接" : ""}</summary>
      <label>HTTPS 头像链接<input type="url" data-ext-config="signup_avatar" value="${esc(link ?? "")}"><small>可使用飞书能访问的图片链接。已选图片优先。</small></label>
    </details></div>`;
  }
  // The choices first, then the switches in one column, and those that
  // leave chats out of the 收件箱 (x-hide) under a heading of their own.
  function configGrid(v, entry) {
    const props = Object.entries(v.manifest.configuration?.properties || {});
    const fields = configFields(v, entry), hides = props.map(([, p]) => p.type === "boolean" && !!p["x-hide"]);
    const pick = (f) => fields.filter((_, i) => f(props[i][1], hides[i])).join("");
    const choices = pick((p) => p.type !== "boolean") + wechatAvatarField(v), switches = pick((p, h) => p.type === "boolean" && !h), hidden = pick((_, h) => h);
    return (choices ? `<div class="set-grid">${choices}</div>` : "") + (switches ? `<div class="ext-switches">${switches}</div>` : "")
      + (hidden ? `<div class="set-sub">收件箱里不显示</div><div class="ext-switches">${hidden}</div>` : "");
  }

  function detailLine(s) {
    const d = s?.detail;
    if (!d) return "";
    const parts = [];
    if (d.window_left) parts.push("回复窗口还剩 " + d.window_left);
    if (d.sends_left != null) parts.push("可发 " + d.sends_left + " 条");
    if (d.phase) parts.push(d.phase);
    return parts.length ? `<div class="ext-detail">${esc(parts.join(" · "))}</div>` : "";
  }

  // The sign-in in progress: a QR code to scan, or a key to paste.
  function loginPanel(v, qr) {
    const m = v.manifest;
    if (!qr || qr.id !== m.id) return "";
    const secretLogin = qr.botID ? qr.config?.login_method === "manual" || !!qr.config?.app_id : usesSecretLogin(v);
    if (qr.waiting) return `<div class="ext-login"><span class="spinner" aria-hidden="true"></span><div><b>正在准备登录</b><p class="muted">扩展装好、启动后会自动出现${secretLogin ? "密钥输入框" : "二维码"}。第一次大约要 1–2 分钟。</p></div><button type="button" class="btn small ghost" data-ext-login-cancel>取消</button></div>`;
    if (qr.error && !qr.kind) return `<div class="ext-login"><p class="ext-warn" role="alert">${esc(qr.error)}</p><button type="button" class="btn small ghost" data-ext-login-cancel>关闭</button></div>`;
    if (qr.kind === "secret") return `<form class="ext-login ext-secret" data-ext-secret="${esc(qr.step || "")}"><label>${esc(qr.label || "密钥")}<input type="password" name="secret" autocomplete="off" required><small>${esc(qr.hint || "")} 提交后由扩展自己保存，Collie 不显示也不记录。</small></label>${qr.error ? `<p class="ext-warn">${esc(qr.error)}</p>` : ""}<div class="form-actions"><button type="button" class="btn small ghost" data-ext-login-cancel>取消</button><button class="btn primary small">提交</button></div></form>`;
    if (qr.registrationComplete && !qr.done) return `<div class="ext-login"><span class="spinner" aria-hidden="true"></span><div><b>应用已创建</b>${qr.error ? `<p class="ext-warn">${esc(qr.error)}</p>` : ""}</div><button type="button" class="btn small ghost" data-ext-login-cancel>关闭</button></div>`;
    const open = !qr.done && /^https:\/\//i.test(qr.url || "") ? `<a class="btn small" href="${esc(qr.url)}" target="_blank" rel="noopener noreferrer">在此设备打开</a>` : "";
    return `<div class="ext-login ext-qr">${qr.img ? `<img src="${esc(qr.img)}" alt="登录二维码">` : `<span class="spinner" aria-hidden="true"></span>`}<div><b>${qr.done ? "登录成功" : esc(qr.label || `用${m.id === "lark-bot" ? "飞书" : m.label || "手机"} App 扫码并确认`)}</b><p class="muted">${esc(qr.hint || (qr.done ? "" : "确认后这里会自动继续，二维码过期会自动刷新。"))}</p>${qr.error ? `<p class="ext-warn">${esc(qr.error)}</p>` : ""}${open}${qr.done ? "" : `<button type="button" class="btn small ghost" data-ext-login-cancel>取消</button>`}</div></div>`;
  }

  // 接入: one line per extension, then the shared settings, the
  // marketplaces and the webhooks, each a page of its own.
  const extRank = (m) => (m?.id === "usage" ? -1 : m?.market ? 1 : m?.local ? 2 : 0);
  const skelRow = (small = false) => `<div class="row skel-row" aria-hidden="true"><span class="skel-box${small ? " sm" : ""}"></span><div class="skel-lines"><span class="skel-line"></span><span class="skel-line short"></span></div><span class="right"><span class="skel-pill"></span></span></div>`;
  const loadStatus = (text) => `<div class="skel-status" role="status"><span class="spinner small" aria-hidden="true"></span><span>${esc(text)}</span></div>`;
  const errBox = (msg, src) => `<div class="skel-err"><p class="ext-warn bad">${esc(msg)}</p><button type="button" class="btn small" data-auto-retry="${esc(src)}">重试</button></div>`;
  function githubHookCleanup(failures) {
    if (!failures?.length) return "";
    return `<div class="card"><div class="form"><details><summary>GitHub 有 ${failures.length} 个仓库的 Webhook 待清理</summary>
      <p class="ext-warn">请先列出仓库的 Hook，确认是 Collie 管理的地址，再用对应 ID 删除。</p>
      <ul class="ext-actions">${failures.map((entry) => `<li><b>${esc(entry.repo)}</b> ${esc(entry.reason || "未确认删除")}
        <div><code>${esc(entry.list_command)}</code></div><div><code>${esc(entry.delete_command)}</code></div></li>`).join("")}</ul>
      </details></div></div>`;
  }
  function hooksList(r, inbox, markets, state = {}) {
    const list = [...(r?.extensions || [])].sort((a, b) => extRank(a.manifest) - extRank(b.manifest) || String(a.manifest?.id || "").localeCompare(String(b.manifest?.id || "")));
    const ms = r?.machines || [];
    const convs = inbox?.convs || [];
    const row = (v) => {
      const m = v.manifest, st = stateOf(v);
      const n = convs.filter((c) => c.ext === m.id), on = n.filter((c) => c.on).length;
      const sub = [m.market ? "市场" : m.local ? "本地" : "内置", n.length ? `${n.length} 个会话${on ? `，${on} 个${AI_HANDLED_LABEL}` : ""}` : "",
        (m.contributes?.connector?.capabilities || []).includes("header_status") ? "标题栏状态" : "",
        (m.contributes?.connector?.actions || []).length ? `${m.contributes.connector.actions.length} 个动作` : ""].filter(Boolean).join(" · ");
      return `<a class="row ext-row" href="#/auto/hooks/ext/${encodeURIComponent(m.id)}">${extIcon(m, st)}
        <div><div class="meta"><b>${esc(m.name)}</b></div><div class="text">${esc(sub)}</div></div>
        <span class="right ext-row-state"><span class="ext-st">${statePill(st)}${v.setting.enabled && !declarative(m) ? `<span class="ext-st-on">${esc(machineName(ms, v.setting.machine))}</span>` : ""}</span><span class="chev" aria-hidden="true">›</span></span></a>`;
    };
    const nav = (href, title, sub, icon) => `<a class="row ext-row" href="${href}">${symTile(icon)}<div><div class="meta"><b>${title}</b></div><div class="text">${esc(sub)}</div></div><span class="right"><span class="chev" aria-hidden="true">›</span></span></a>`;
    const updates = (markets?.markets || []).filter((mk) => !mk.disabled)
      .reduce((n, mk) => n + (mk.index || []).filter((e) => mk.installed?.[e.id] && mk.installed[e.id] !== e.version).length, 0);
    const extBody = r
      ? (list.map(row).join("") || `<div class="empty-row with-ico">${ico("package")}<div>没有可用的扩展</div></div>`)
      : state.extErr
        ? errBox("读取扩展列表失败：" + state.extErr, "ext")
        : skelRow() + skelRow() + skelRow() + loadStatus("正在读取扩展…");
    const marketsSub = markets
      ? `${(markets.markets || []).length} 个市场${updates ? ` · ${updates} 个可更新` : ""}`
      : state.marketsErr
        ? "读取市场失败，点进去重试"
        : "正在读取市场…";
    return `<p class="panel-intro">接上飞书、微信，就能在那边和 Collie 对话；有的扩展还能让 agent 多做些事。扩展默认都关着，点进去开启、登录后才生效。</p>
      ${githubHookCleanup(r?.webhook_cleanup)}
      <div class="card"${!r && !state.extErr ? ' aria-busy="true"' : ""}><div class="card-h">${cardTitle("package", "扩展")}</div><div class="rows">${extBody}</div></div>
      <div class="card"><div class="rows">
        ${nav("#/auto/hooks/reply", "唤起与回复", `触发词 ${r?.trigger || r?.default_trigger || "/ai"} · 回复尾标`, "message-square-reply")}
        ${nav("#/auto/hooks/markets", "扩展市场", marketsSub, "store")}
      </div></div>`;
  }

  // icon: an extension's page leads with its icon, the name and version beside it.
  const pageHead = (title, sub = "", icon = "") => `<div class="sub-head"><a class="sub-back" href="#/auto" data-sub-back aria-label="返回接入">‹ 接入</a>${icon ? `<div class="ext-head">${icon}<div><h3>${title}</h3>${sub}</div></div>` : `<h3>${title}</h3>${sub}`}</div>`;

  function botProfile(v, bot = v.status) {
    const m = v.manifest;
    if (!v.setting.enabled || bot?.state !== "ok" ||
      !m.contributes?.connector?.capabilities?.includes("bot_profile")) return "";
    const portal = '<a href="https://open.feishu.cn/app" target="_blank" rel="noopener noreferrer">飞书开放平台</a>';
    const heading = `<div class="card-h">${cardTitle("bot", "机器人资料")}</div>`;
    if (bot.detail?.profile_editable === false) {
      return `<section class="card">${heading}<div class="form"><p class="ext-desc">扫码应用的名称和头像可在创建时预填。已创建的应用请在${portal}查看是否可编辑。</p></div></section>`;
    }
    return `<section class="card" data-ext="${esc(m.id)}">${heading}
      <form class="form" data-bot-profile>
        ${bot.id ? `<input type="hidden" name="bot_id" value="${esc(bot.id)}">` : ""}
        <div class="set-grid">
          <label>机器人名称<input name="name" maxlength="64" autocomplete="off" placeholder="留空保留现有名称"><small>更新飞书应用的简体中文名称。</small></label>
          <label>头像<input name="avatar" type="file" accept="image/png,image/jpeg"><small>PNG 或 JPEG，宽高均大于 240 像素，最多 2 MiB。</small></label>
        </div>
        <p class="ext-desc">支持开发者后台创建并已开通「修改应用信息」权限的自建应用。保存后在${portal}提交发布，审核通过后生效。</p>
        <div class="form-actions"><button class="btn small">保存资料</button></div>
      </form>
    </section>`;
  }

  function extRuntime(v, r, manualProxy = false) {
    const m = v.manifest, ms = r?.machines || [];
    const ask = m.defaults?.machine === "ask" && !v.setting.chosen;
    // Where it runs sits on the state's line, what that means under it.
    const machine = declarative(m) ? "" : m.contributes?.connector?.capabilities?.includes("inbox_items") ? `<span class="ext-field">运行在<b>hub</b></span>` : m.local
      ? `<span class="ext-field">运行在<b>${esc(machineName(ms, m.local_on))}</b></span>`
      : `<label class="ext-field">运行在<select data-ext-machine data-pick="compact" data-title="在哪台电脑上运行">${machineOptions(ms, v.setting.machine || "", ask)}</select></label>`;
    const machineNote = declarative(m) || m.contributes?.connector?.capabilities?.includes("inbox_items") ? "" : `<small class="muted ext-field-note">${m.local ? "本地扩展，只在装了它的那台电脑上运行" : `${ask ? "它只能在一台电脑上运行，先选好再开启。" : ""}换电脑会停掉原来那台上的；登录状态留在原来那台，新电脑上可能要重新登录。`}</small>`;
    // Its own proxy on the computer it runs on (ext_proxy.go); saved on change.
    const proxy = declarative(m) ? "" : `<label class="ext-field ext-proxy">网络代理<input type="text" data-ext-proxy ${manualProxy ? "data-ext-proxy-manual" : ""} inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="跟随这台电脑" value="${esc(v.setting.proxy || "")}"><small class="muted">留空沿用所在电脑的代理设置；填 direct 直连；填 http://主机:端口 时，它的网络请求都走这个代理（本机地址除外）。改了会重启扩展。</small></label>`;
    return { machine, machineNote, proxy };
  }

  function extPageSections(v, st) {
    const m = v.manifest, on = v.setting.enabled;
    // The buttons that stop or remove it, each with what it does beside it.
    const danger = (attr, label, note) => `<button type="button" class="btn small danger" ${attr}>${label}</button><small class="muted">${note}</small>`;
    const notes = `<div class="card"><div class="card-h">${cardTitle("info", "说明")}</div><div class="form">
        <p class="ext-desc">${esc(m.description)}</p>
        ${m.warning ? `<p class="ext-warn">${esc(m.warning)}</p>` : ""}
        ${m.market ? `<p class="ext-desc">从市场 ${esc(m.market.repo)}（${m.market.package ? esc(m.market.package.replace(/^release:/, "Release ")) : esc((m.market.commit || "").slice(0, 7))}）安装</p>` : ""}
        ${m.local ? `<p class="ext-warn">从本地目录（${esc(m.id)}/pkg/${esc(m.version)}）加载，Collie 不检查它的内容，请确认来源可信。</p>` : ""}
        ${(m.permissions?.network || []).length ? `<p class="ext-desc">会连接这些网站：${esc(m.permissions.network.join("、"))}</p>` : ""}
      </div></div>`;
    const logs = v.proc?.logs?.length ? `<div class="card"><details class="ext-logs"><summary class="card-h">${cardTitle("scroll-text", "最近日志")}</summary><pre>${esc(v.proc.logs.join("\n"))}</pre></details></div>` : "";
    const management = `<div class="card" data-ext="${esc(m.id)}"><div class="form ext-danger">
        ${on ? danger("data-ext-disable", "关闭扩展", m.runtime?.feature ? "关闭后立即停用该功能，配置会保留。" : "只是暂停收发，数据和登录都还在。") : `<button type="button" class="btn small" data-ext-enable>开启</button><small class="muted">${m.runtime?.feature ? "开启后立即生效。" : "开启后开始收发。"}</small>`}
        ${on && st.ok && needsLogin(m) ? danger("data-ext-logout", "退出登录", "会清掉登录状态，之后要重新登录。") : ""}
        ${m.market ? danger("data-ext-uninstall", "卸载", "停掉它，删掉它的设置和安装包。") : ""}
      </div></div>`;
    return { notes, logs, management };
  }

  // One extension's page: its state and the one thing to do next on top.
  function extPage(v, r, qr, inbox, state = {}) {
    if (!v) {
      if (!r && state.extErr) return pageHead("扩展") + `<div class="card">${errBox("读取扩展信息失败：" + state.extErr, "ext")}</div>`;
      if (!r && state.extLoading) return pageHead("扩展") + `<div class="card" aria-busy="true"><div class="rows">${skelRow()}</div>${loadStatus("正在读取扩展信息…")}</div>`;
      return pageHead("扩展") + `<div class="card"><div class="empty-row">没有这个扩展</div></div>` + githubHookCleanup(r?.webhook_cleanup);
    }
    const m = v.manifest, st = stateOf(v);
    const primary = st.key === "off" ? (needsLogin(m) ? `<button class="btn primary" data-ext-login>${esc(loginWord(v))}</button>` : `<button class="btn primary" data-ext-enable>开启</button>`)
      : st.login && needsLogin(m) && !(qr && qr.id === m.id) ? `<button class="btn primary" data-ext-login>${esc(loginWord(v))}</button>` : "";
    const convs = (inbox?.convs || []).filter((c) => c.ext === m.id);
    const multiBot = m.id === "lark-bot" && m.contributes?.connector?.capabilities?.includes("multi_bot");
    const { machine, machineNote, proxy } = extRuntime(v, r, multiBot);
    const { notes, logs, management } = extPageSections(v, multiBot ? {} : st);
    if (multiBot) return collieLarkBotSettings.page(v, r?.machines || [], qr, convs, state, {
      esc, ico, cardTitle, pageHead, extIcon, st, machineName, machine, machineNote, proxy,
      notes, logs, management, botProfile, actionsHTML, loginPanel, detailLine,
    });
    return `${pageHead(esc(m.name), `<span class="muted">${esc(m.version)} · ${m.market ? "市场" : m.local ? "本地" : "内置"}</span>`, extIcon(m, st, true))}
      <div class="card ext-card" data-ext="${esc(m.id)}"><div class="form">
        <div class="ext-status">${statePill(st)}<div><b${st.title ? ` title="${esc(st.title)}"` : ""}>${esc(st.text)}</b>${st.busy ? `<span class="spinner small" aria-hidden="true"></span>` : ""}${detailLine(v.status)}</div>${machine}${primary}</div>
        ${machineNote}
        ${proxy}
        ${loginPanel(v, qr)}
      </div></div>
      ${botProfile(v)}
      ${m.id === "github" ? githubHookCleanup(r?.webhook_cleanup) + collieGitHubInbox.connection(inbox?.channels?.github, esc) : ""}
      ${m.configuration ? `<div class="card" data-ext="${esc(m.id)}"><div class="card-h">${cardTitle("settings-2", "设置")}</div><div class="form ext-config">${configGrid(v, { preview: state.signupAvatarPreview, scanning: qr?.id === m.id && !qr.done && (!qr.error || !!qr.kind) })}<div class="form-actions"><span class="ext-dirty muted">有改动，保存后生效</span><button class="btn small" data-ext-save>保存设置</button></div></div></div>` : ""}
      <div data-ext="${esc(m.id)}">${actionsHTML(v)}</div>
      ${m.contributes?.connector?.capabilities?.some((c) => c === "archive" || c === "receive") ? `<div class="card"><div class="rows"><a class="row ext-row" href="#/auto" data-auto-tab="inbox">${symTile("inbox")}<div><div class="meta"><b>会话</b></div><div class="text">${convs.length} 个会话${convs.filter((c) => c.on).length ? `，${convs.filter((c) => c.on).length} 个${AI_HANDLED_LABEL}` : ""}，在收件箱里打开要处理的</div></div><span class="right"><span class="chev" aria-hidden="true">›</span></span></a></div></div>` : ""}
      ${notes}${logs}${management}`;
  }

  function replyPage(r, state = {}) {
    if (!r && state.extErr) return pageHead("唤起与回复") + `<div class="card">${errBox("读取设置失败：" + state.extErr, "ext")}</div>`;
    if (!r && state.extLoading) return pageHead("唤起与回复") + `<div class="card" aria-busy="true"><div class="rows">${skelRow()}</div>${loadStatus("正在读取设置…")}</div>`;
    return `${pageHead("唤起与回复")}
      <div class="card"><form class="form" id="ext-settings-form">
        <div class="set-grid">
          <label>触发词<input name="trigger" value="${esc(r?.trigger || "")}" placeholder="${esc(r?.default_trigger)}" autocorrect="off" autocapitalize="off" spellcheck="false"><small>打开处理的会话里，以它开头的消息才交给 agent；留空用 ${esc(r?.default_trigger)}。微信的绑定人不需要</small></label>
          <label class="span2">回复尾标<input name="footer" value="${esc(r?.footer || "")}" placeholder="${esc(r?.default_footer)}" autocorrect="off" autocapitalize="off" spellcheck="false">
            <small>留空用默认。可用：{agent} {model} {effort} {elapsed} 耗时 {machine} 电脑 {worker} {ctx} 上下文 {time} {by} 谁唤起的。尾标也用来认出 Collie 自己发的消息</small></label>
        </div>
        <div class="form-actions"><button class="btn primary small">保存</button></div>
      </form></div>`;
  }

  // 扩展市场: the repositories extensions are installed from, each with how
  // it is and what each of its extensions is to you; adding one below, apart.
  function marketsHTML(mr, state = {}) {
    const ms = mr?.markets || [];
    const entryTile = (e, have) => {
      const u = have && icons[e.id];
      return u ? `<span class="ext-icon logo" aria-hidden="true"><img src="${esc(u)}" alt=""></span>` : symTile("package");
    };
    const entry = (m, e) => {
      const have = m.installed?.[e.id], newer = have && have !== e.version;
      const state = !have ? "" : newer ? `<span class="pill info">可更新 · 已装 ${esc(have)}</span>` : `<span class="pill ok">已安装</span>`;
      const dis = m.disabled || m.error ? " disabled" : "";
      const act = !have ? `<button class="btn small" data-market-install="${esc(e.id)}"${dis}>安装</button>`
        : newer ? `<button class="btn small primary" data-market-install="${esc(e.id)}"${dis}>更新到 ${esc(e.version)}</button>` : "";
      return `<li class="row market-entry">${entryTile(e, have)}<div><div class="meta"><b>${esc(e.name || e.id)}</b><span class="mono">${esc(e.id)} ${esc(e.version)}</span></div><div class="text">${esc(e.description || "")}</div></div><span class="right market-act">${state}${act}</span></li>`;
    };
    const market = (m) => `<div class="card market" data-market="${esc(m.repo)}">
        <div class="card-h market-h">${symTile("folder-git-2")}<div class="market-t"><b>${esc(m.name || m.repo)}</b><span class="muted mono">${esc(m.repo)}${m.ref ? "@" + esc(m.ref) : ""}${m.commit ? " · " + esc(m.commit.slice(0, 7)) : ""}</span></div>
          ${m.disabled ? `<span class="pill off">已停用</span>` : m.error ? `<span class="pill bad">出错</span>` : `<span class="pill ok">可用</span>`}${m.has_token ? `<span class="pill plain off">有 token</span>` : ""}
          <button class="btn small" data-market-disable="${!m.disabled}">${m.disabled ? "启用" : "停用"}</button>
          <button class="btn small danger" data-market-remove>移除</button></div>
        ${!m.disabled && m.error ? `<p class="ext-warn bad market-err">${esc(m.error)}</p>` : ""}
        <ul class="rows">${(m.index || []).map((e) => entry(m, e)).join("") || (m.disabled || m.error ? "" : `<li class="empty-row">这个市场里还没有扩展</li>`)}</ul></div>`;
    const body = mr
      ? `${state.error ? `<div class="card">${errBox("刷新扩展市场失败：" + state.error, "markets")}</div>` : ""}${ms.map(market).join("") || `<div class="card"><div class="empty-row with-ico">${ico("store")}<div>还没有市场，在下面添加一个</div></div></div>`}`
      : state.error
        ? `<div class="card">${errBox("读取扩展市场失败：" + state.error, "markets")}</div>`
        : `<div class="card market" aria-busy="true"><div class="card-h market-h"><span class="skel-box sm" aria-hidden="true"></span><div class="market-t skel-lines"><span class="skel-line"></span><span class="skel-line short"></span></div></div><div class="rows">${skelRow(true)}${skelRow(true)}</div>${loadStatus("正在读取扩展市场…")}</div>`;
    return `${pageHead("扩展市场")}
      <div class="market-bar"><p class="ext-desc">订阅用量、飞书、微信和工作台是自带的，其他扩展从市场安装。市场就是一个 GitHub 仓库，根目录放 collie-marketplace.json（格式见 extensions/README.md）。</p>
        ${mr && ms.length ? `<button class="btn small" data-market-refresh>${ico("refresh-cw")}刷新</button>` : ""}</div>
      ${body}
      <div class="card"><div class="card-h">${cardTitle("plus", "添加市场")}</div>
        <form class="form" id="market-form"><div class="set-grid">
          <label>仓库<input name="repo" placeholder="owner/name" autocorrect="off" autocapitalize="off" spellcheck="false" required></label>
          <label>分支或标签<input name="ref" placeholder="默认分支" autocorrect="off" autocapitalize="off" spellcheck="false"></label>
          <label class="span2">Token（私有仓库需要）<input name="token" type="password" autocomplete="off" placeholder="留空不改"><small>只存在 hub 上，填完不再显示。填已有市场的仓库就是更新它的分支或 token。</small></label>
        </div><div class="form-actions"><button class="btn primary small">添加或更新</button></div></form></div>`;
  }

  function outLine(o) {
    if (!o || o.state === "sent") return "";
    const [text, tone] = OUT[o.state] || [o.state, ""];
    return `<span class="ext-out ${tone}">${esc(text)}${o.reason && o.state !== "pending" ? "：" + esc(o.reason) : ""}</span>`;
  }

  // A list's time: the hour today, then 昨天 or the weekday within this year,
  // and the date for older messages.
  const WEEKDAY = "日一二三四五六";
  function shortTime(t) {
    const d = new Date(t);
    if (!(d.getFullYear() > 2000)) return "";
    const now = new Date(), day = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
    const days = Math.round((day(now) - day(d)) / 864e5);
    if (d.getFullYear() !== now.getFullYear()) return calendarDate(d, now);
    if (days <= 0) return hhmm(t);
    if (days === 1) return "昨天";
    if (days < 7) return "周" + WEEKDAY[d.getDay()];
    return calendarDate(d, now);
  }
  const unreadText = (n) => n > 99 ? "99+" : String(n);
  // A message's day as a chat shows it (今天, 昨天, the date) and its hour.
  function dayLabel(t) {
    const d = new Date(t), now = new Date();
    const days = Math.round((new Date(now.getFullYear(), now.getMonth(), now.getDate()) - new Date(d.getFullYear(), d.getMonth(), d.getDate())) / 864e5);
    if (d.getFullYear() !== now.getFullYear()) return calendarDate(d, now);
    if (days <= 0) return "今天";
    if (days === 1) return "昨天";
    return calendarDate(d, now);
  }
  // A chat's round tile: its picture (through the hub) over the icon of its
  // kind, which stays when there is none or it fails to load; the app's logo
  // in the corner.
  // WeChat's pictures are rounded squares, as WeChat draws them; others round.
  const SQUARE = new Set(["wechat"]);
  const avatar = (c, title = "") => `<span class="inbox-ava${SQUARE.has(c.ext) ? " sq" : ""}"${title ? ` title="${esc(title)}"` : ""}>${c.ext === "larkx" && c.kind === "doc" ? window.collieLarkDocIcons.svg(c.doc_type) : ico(KIND_ICON[c.kind] || "message-circle")}${c.avatar ? `<img class="inbox-pic" src="${esc(c.avatar)}" alt="" loading="lazy" decoding="async">` : ""}${logo(c.ext)}</span>`;
  const firstLetter = (name) => Array.from(name.trim())[0] || "?";
  const workbenchAvatar = (c, title) => `<span class="inbox-ava wb-message-avatar${SQUARE.has(c.ext) ? " sq" : ""}" title="${esc(title)}" aria-hidden="true">${esc(firstLetter(c.name || c.chat || "?"))}<span class="wb-message-channel-mark">${esc(firstLetter(c.label || c.ext))}</span></span>`;

  // 收件箱: the channels first (飞书, 微信 …) with 已交给 AI apart, a
  // channel's own filters above its chats, and the open chat beside them.
  const unread = (c) => c.unread > 0;
  // Badge counts follow the chat-app convention: muted conversations do not bump the unread
  // badge (unreadOf feeds the channel nav and the workbench shell badge). The 未读 filter
  // itself still lists every unread conversation, muted ones included, so the filter view
  // stays a complete inbox; the muted row carries its own marker.
  const unreadActive = (c) => unread(c) && !c.muted;
  const atMe = (c) => unread(c) && c.at_me;
  const AI_ON = "on"; // the channel key of 已交给 AI
  const INBOX_ALL = ":all";
  // A channel's filters: [key, label, which chats, icon]; 单聊、@我、群聊
  // only where it has both direct chats and groups. 全部 lists every chat,
  // 置顶 and 文档评论 also include read conversations.
  const SUBS = [
    ["", "全部", () => true, "message-square-text"],
    ["pinned", "置顶", (c) => c.pinned, "pin"],
    ["unread", "未读", unread, "message-square-dot"],
    ["dm", "单聊", (c) => unread(c) && (c.kind === "dm" || c.kind === "self") && !isBot(c), "user", true],
    ["at", "@我", atMe, "at-sign", true],
    ["group", "群聊", (c) => unread(c) && c.kind === "group", "users", true],
    ["doc", "文档评论", (c) => c.kind === "doc", "file-text"],
  ];
  const filterCount = (convs, key, pick) => convs.filter(
    (c) => pick(c) && (key !== "doc" || unread(c))).length;
  const channelSubs = (ch) => SUBS.filter(([key]) => key !== "doc" || ch.id === "larkx");
  const listed = (r) => (r?.convs || []).filter((c) => !c.hidden); // folded, or switched off in 接入
  // The channels, by id: label, chats, and whether it has both kinds of chat.
  function channels(r) {
    const by = new Map();
    for (const c of listed(r)) {
      if (!by.has(c.ext)) by.set(c.ext, { id: c.ext, label: c.label || c.ext, convs: [] });
      by.get(c.ext).convs.push(c);
    }
    for (const ch of by.values()) ch.mixed = new Set(ch.convs.map((c) => c.kind === "group" ? "group" : "dm")).size > 1;
    return [...by.values()].sort((a, b) =>
      Number(a.id === "lark-bot") - Number(b.id === "lark-bot") || a.id.localeCompare(b.id));
  }
  // Where the list is: a channel (the first when none or a gone one is
  // asked for) and its filter, or 已交给 AI.
  function inboxPlace(r, channel, sub, workbench = false) {
    const chs = channels(r);
    if (workbench || channel === INBOX_ALL) return {
      chs, all: true, on: channel === AI_ON, github: channel === "github",
      ch: chs.find((x) => x.id === channel), sub: window.collieWorkbenchMessages.filterFor(r, sub, channel),
    };
    if (channel === AI_ON) return { chs, on: true, sub: "" };
    const ch = chs.find((x) => x.id === channel) || chs[0];
    const s = ch && channelSubs(ch).find(([k, , , , mixed]) => k === (sub || "") && (!mixed || ch.mixed));
    return { chs, ch, sub: s ? s[0] : "" };
  }
  function inboxShown(r, channel, sub, query = "", matches, workbench = false) {
    const p = inboxPlace(r, channel, sub, workbench);
    let list = p.all ? window.collieWorkbenchMessages.show(r, p.sub, channel)
      : p.on ? listed(r).filter((c) => c.on)
      : (p.ch ? p.ch.convs.filter(SUBS.find(([k]) => k === p.sub)[2]) : []);
    const q = String(query || "").trim().toLowerCase();
    if (q) {
      list = list.filter((c) => {
        const hay = `${c.name || ""} ${c.chat || ""} ${c.preview || ""}`.toLowerCase();
        return hay.includes(q) || matches?.has(c.id);
      });
    }
    return list;
  }
  function hi(text, query) {
    const s = String(text ?? ""), q = String(query || "").trim();
    if (!q) return esc(s);
    const low = s.toLowerCase(), ql = q.toLowerCase();
    let out = "", pos = 0, idx;
    while ((idx = low.indexOf(ql, pos)) >= 0) {
      out += esc(s.slice(pos, idx)) + `<mark class="inbox-hl">${esc(s.slice(idx, idx + q.length))}</mark>`;
      pos = idx + q.length;
    }
    return out + esc(s.slice(pos));
  }
  // Channel nav badge and the workbench shell badge count active unread conversations
  // only (muted chats set aside). The 未读 filter chip is a separate, complete unread
  // view that keeps muted rows via the base `unread` predicate — do not merge the two.
  const unreadOf = (convs) => convs.filter(unreadActive).length;

  // The channel list: each channel with its unread chats (amber with an @
  // for you), then 已交给 AI apart. On narrow screens, a row of tabs.
  function channelsHTML(p, r, helpOpen = false, compact = false) {
    const item = (key, lead, label, n, tone, on) => {
      const issue = connectionIssue(r?.channel_issues?.[key]);
      const countTitle = compact && key === "github" && n ? ` title="${esc(n)} 项需要我"` : "";
      return `<button type="button" class="inbox-ch${on ? " on" : ""}${issue ? " inbox-ch-issue" : ""}" data-inbox-channel="${esc(key)}"${on ? ' aria-current="true"' : ""}>${lead}<span class="inbox-ch-l">${esc(label)}${issue ? statePill(issue) : ""}</span>${n ? `<span class="inbox-ch-n${tone}"${countTitle}>${unreadText(n)}</span>` : ""}</button>`;
    };
    const ai = listed(r).filter((c) => c.on).length;
    return `<nav class="inbox-chs" aria-label="渠道">
        ${compact ? item(INBOX_ALL, "", "全部渠道", 0, "", !p.github && !p.on && !p.ch) : ""}
        ${p.chs.map((ch) => item(ch.id, compact ? "" : logo(ch.id) || ico("message-circle"), ch.label, unreadOf(ch.convs), !compact && ch.convs.some(atMe) ? " attn" : "", !p.github && !p.on && p.ch?.id === ch.id)).join("")}
        ${r?.channels?.github ? item("github", compact ? "" : logo("github") || ico("git-branch"), r.channels.github.label, r.channels.github.view?.count, compact ? " plain" : " attn", p.github) : ""}
        <span class="inbox-chs-sep" aria-hidden="true"></span>
        ${item(AI_ON, compact ? "" : ico("bot"), AI_HANDLED_LABEL, ai, " plain", p.on)}
        ${helpButton(helpOpen)}
      </nav>`;
  }
  const helpButton = (open) => `<button type="button" class="inbox-help-btn${open ? " on" : ""}" data-inbox-help aria-expanded="${!!open}" title="收件箱使用说明">${ico("help-circle")}<span>说明</span></button>`;
  function inboxChipHTML(key, label, count, icon, on, tone, workbench = false) {
    const unreadLabel = key === "doc" ? ` aria-label="${esc(label)}，${count} 篇未读"` : "";
    return `<button type="button" class="inbox-chip${on ? " on" : ""}" data-inbox-sub="${esc(key)}"${workbench ? ` data-wb-inbox-filter="${esc(key)}"` : ""}${on ? ' aria-current="true"' : ""}${unreadLabel}>${icon ? ico(icon) : ""}<span>${esc(label)}</span><span class="inbox-nav-n${tone}">${count}</span></button>`;
  }
  const inboxChipsHTML = (label, chips) => `<div class="inbox-chips" role="toolbar" aria-label="${esc(label)}">${chips}</div>`;
  function inboxFilterRailHTML(channel, chips) {
    const arrow = (direction, icon, label) => `<button type="button" class="inbox-filter-arrow" data-inbox-filter-arrow="${direction}" aria-label="${label}" aria-disabled="true" title="${label}">${ico(icon)}</button>`;
    return `<div class="inbox-filter-rail" data-inbox-filters="${esc(channel)}">${arrow(-1, "chevron-left", "向左滚动筛选")}${chips}${arrow(1, "chevron-right", "向右滚动筛选")}</div>`;
  }
  // A channel's filters. Document badges count unread conversations.
  function inboxFiltersHTML(p) {
    if (p.on || !p.ch) return "";
    const chip = ([k, l, pick, icon, mixed]) => {
      if (mixed && !p.ch.mixed) return "";
      const n = filterCount(p.ch.convs, k, pick), on = p.sub === k;
      const tone = n && k === "at" ? " attn" : n && k && k !== "pinned" ? " info" : "";
      return inboxChipHTML(k, l, n, icon, on, tone);
    };
    return inboxChipsHTML(`筛选${p.ch.label}会话`, channelSubs(p.ch).map(chip).join(""));
  }

  const inboxUnreadTitle = (n, muted) => `${n} 条未读${muted ? "（免打扰）" : ""}`;
  const inboxUnreadBadge = (n, muted) => n > 0
    ? `<span class="inbox-unread${muted ? " muted" : ""}" title="${inboxUnreadTitle(n, muted)}">${unreadText(n)}</span>`
    : "";

  function syncInboxUnreadBadge(root, c) {
    const row = root.querySelector(`#inbox-rows [data-conv="${CSS.escape(c.id)}"]`);
    if (!row) return;
    const n = c.unread || 0;
    row.classList.toggle("unread", n > 0);
    if (!atMe(c)) row.querySelector(".inbox-at")?.remove();
    const badge = row.querySelector(".inbox-unread");
    if (n <= 0) {
      badge?.remove();
    } else if (badge) {
      badge.textContent = unreadText(n);
      badge.title = inboxUnreadTitle(n, c.muted);
      badge.classList.toggle("muted", !!c.muted);
    } else {
      row.querySelector(".inbox-l2").insertAdjacentHTML("beforeend", inboxUnreadBadge(n, c.muted));
    }
  }

  function inboxListRowsHTML(r, cur, channel, sub, query = "", matches, workbench = false) {
    const p = inboxPlace(r, channel, sub, workbench);
    const shown = inboxShown(r, channel, sub, query, matches, workbench);
    const q = String(query || "").trim();
    const row = (c) => {
      const n = c.unread > 0 ? c.unread : 0, kind = kindLabel(c);
      const name = c.name || c.chat;
      const line = c.ext === "larkx" ? collieInboxMessage.legacyPreview(c.preview) : c.preview || "";
      const preview = c.kind === "dm" && line.startsWith(name + ": ") ? line.slice(name.length + 2) : line;
      const pinLabel = c.pinned ? "取消置顶" : "置顶";
      const mention = atMe(c) ? `<span class="inbox-at">${p.all ? "@我" : "[有人@我]"}</span>` : "";
      const alarm = p.all && window.collieWorkbenchMessages.alert(c) ? '<span class="wb-messages-alert">告警</span>' : "";
      return `<li class="inbox-item">
        <div class="inbox-swipe pin" aria-hidden="true">${ico("pin")}<span>${pinLabel}</span></div>
        ${n ? `<div class="inbox-swipe read" aria-hidden="true">${ico("check")}<span>标为已读</span></div>` : ""}
        <div class="row inbox-row${n ? " unread" : ""}${c.id === cur ? " sel" : ""}" data-conv="${esc(c.id)}">
          ${p.all ? workbenchAvatar(c, `${c.label} · ${kind}`) : avatar(c, `${c.label} · ${kind}`)}
          <div class="inbox-main">
            <div class="inbox-l1"><button type="button" class="inbox-name inbox-open"${name !== c.chat ? ` title="${esc(name)}"` : ""}>${hi(name, q)}</button>${c.pinned ? `<span class="inbox-pin" role="img" aria-label="已置顶" title="已置顶">${ico("pin")}</span>` : ""}${c.muted ? `<span class="inbox-mute" title="在原应用里设了免打扰">${ico("bell-off")}</span>` : ""}${c.on ? `<span class="pill plain info inbox-on">AI</span>` : ""}<time class="inbox-time" datetime="${esc(c.last_at || "")}" title="${esc(fullTime(c.last_at))}">${esc(shortTime(c.last_at))}</time><span class="inbox-acts">
              <button type="button" class="row-act pin-act${c.pinned ? " on" : ""}" data-inbox-row-act="pin" aria-label="${pinLabel}" aria-pressed="${!!c.pinned}" title="${pinLabel}">${ico("pin")}</button>
              ${n ? `<button type="button" class="row-act" data-inbox-row-act="read" aria-label="标为已读" title="标为已读">${ico("check")}</button>` : ""}
            </span></div>
            <div class="inbox-l2"><span class="inbox-prev">${mention}${alarm}${hi(preview, q)}</span>${inboxUnreadBadge(n, c.muted)}</div>
            ${c.on ? outLine(c.out) : ""}
          </div>
        </div>
      </li>`;
    };
    if (shown.length) return shown.map(row).join("");
    if (q) return `<li class="empty-row inbox-empty-q"><div>没有匹配「${esc(q)}」的会话</div><button type="button" class="btn small ghost" data-inbox-search-clear>清空搜索</button></li>`;
    if (p.all) return `<li class="empty-row">${window.collieWorkbenchMessages.emptyText(p.sub)}</li>`;
    return `<li class="empty-row">${p.sub === "pinned" ? "还没有置顶会话" : p.sub ? "都读过了" : "没有会话"}</li>`;
  }

  const inboxIntro = (r) => `打开的扩展收到的会话都在这里。你本人发的、以触发词 <b>${esc(r?.trigger || "/ai")}</b> 开头的消息，在任何会话都会交给 Collie 或专属 agent，回复带尾标发回原会话；会话开关只管别人的消息。<br>交给专属 agent 时，/ai 后可加 alias 指定 agent，如 /ai agyn …；不写用默认`;
  const inboxHelp = (r) => `<div class="inbox-help-bar"><p>${inboxIntro(r)}</p><button type="button" class="icon-btn" data-inbox-help aria-label="收起说明">${ico("x")}</button></div>`;

  const inboxReadAllHTML = (unreadHere, items = false) => `<button type="button" class="btn small ghost inbox-read-all" ${items ? 'data-gh="read-all"' : "data-inbox-read-all"} aria-label="全部已读" ${unreadHere ? "" : "disabled"} title="把这个列表里的${items ? "事项" : "会话"}都标为已读">${ico("check-check")}<span>全部已读</span></button>`;
  const inboxSearchHTML = (query, count) => `<div class="inbox-search">
        ${ico("search")}
        <input type="search" value="${esc(query)}" placeholder="搜索会话或消息…" aria-label="搜索会话" title="搜索会话名称、预览和 Collie 保留的消息正文" data-inbox-search autocomplete="off" spellcheck="false">
        <span class="inbox-search-meta"${query.trim() ? "" : " hidden"}><span class="inbox-search-cnt">${count}</span><button type="button" class="inbox-search-clr" data-inbox-search-clear aria-label="清空搜索" title="清空搜索">${ico("x")}</button></span>
      </div>`;

  function inboxHTML(r, cur, detail, channel, sub, opts = {}) {
    const convs = listed(r);
    const query = String(opts.query || "");
    const helpOpen = !!opts.helpOpen;
    const introText = inboxIntro(r);
    const p = inboxPlace(r, channel, sub, opts.workbench);
    if (!convs.length && !r?.channels?.github && !p.all) return `<p class="panel-intro">${introText}</p><div class="card"><div class="empty-row with-ico">${ico("inbox")}<div>还没有会话。先在 <a href="#/auto" data-auto-tab="hooks">接入</a> 打开一个扩展并登录</div></div></div>`;
    if (!convs.length && !p.on) return `<div class="inbox-split">${p.all ? "" : channelsHTML(p, r, helpOpen)}<div class="inbox-col"><div class="card"><div class="empty-row with-ico">${ico("inbox")}<div>还没有会话。先在 <a href="#/auto" data-auto-tab="hooks">接入</a> 打开一个扩展并登录</div></div></div></div></div>`;
    const shown = inboxShown(r, channel, sub, query, opts.matches, opts.workbench);
    const unreadHere = shown.some((c) => c.unread > 0);
    const helpBar = helpOpen ? inboxHelp(r) : "";
    const chLabel = p.on ? AI_HANDLED_LABEL : p.ch?.label || "";
    const issue = p.ch && connectionIssue(r?.channel_issues?.[p.ch.id]);
    const issueBanner = issue ? `<div class="conv-banner warn inbox-channel-banner" role="status"><span>${esc(chLabel)}${esc(issue.label)}，消息已停止同步</span><a href="#/auto/hooks/ext/${encodeURIComponent(p.ch.id)}">${issue.login ? "去登录" : "查看接入"}</a></div>` : "";
    const filters = inboxFiltersHTML(p);
    const head = p.all ? "" : filters
      ? inboxFilterRailHTML(p.ch.id, filters)
      : `<div class="inbox-head"><span class="inbox-head-t">${esc(chLabel)}<span class="muted">${shown.length}</span></span></div>`;
    return `${helpBar}<div class="inbox-split ${cur ? "has-cur" : ""}">
        ${p.all ? "" : channelsHTML(p, r, helpOpen)}
        <div class="inbox-col">
          ${issueBanner}
          ${p.all ? "" : `<div class="inbox-search-actions">${inboxSearchHTML(query, shown.length)}${inboxReadAllHTML(unreadHere)}</div>`}
          ${head}
          <div class="card inbox-list"><ul class="rows" id="inbox-rows">${inboxListRowsHTML(r, cur, channel, sub, query, opts.matches, opts.workbench)}</ul></div>
        </div>
        <div class="inbox-detail" id="inbox-detail">${detailHTML(cur, detail, r?.trigger, opts.detailOpts)}</div>
      </div>`;
  }

  function convPreviewHTML(d, linkedStatus, workbench) {
    const c = d?.conv;
    const clean = c?.ext === "larkx" ? collieInboxMessage.legacyPreview : (text) => text;
    const preview = clean(c?.preview);
    const messages = (d?.msgs || []).map((m) => clean(m.text)).filter(Boolean);
    return `<div class="card conv-card" data-inbox-conv-preview aria-busy="true">
      <div class="card-h conv-head${workbench ? " wb-conv-head" : ""}">
        <button type="button" class="icon-btn conv-back" data-conv-close aria-label="返回会话列表" title="返回会话列表">${ico("chevron-left")}</button>
        ${c ? `<div class="conv-title">${workbench ? workbenchAvatar(c, c.label || c.ext) : avatar(c)}<div class="conv-title-meta"><div class="conv-title-name">${esc(c.name || c.chat)}</div></div></div>` : ""}
      </div>
      <div class="conv-stage">
        <div class="conv-preview-msgs">
          ${messages.length ? `<ul class="rows" aria-label="本地已保留消息">${messages.map((text) => `<li class="empty-row">${esc(text)}</li>`).join("")}</ul>`
            : preview ? `<div class="empty-row">${esc(preview)}</div>` : ""}
        </div>
        <div class="conv-banner" role="status">${esc(linkedStatus || (messages.length ? "正在同步完整历史，暂显示本地已保留消息…" : "正在读取会话…"))}</div>
      </div>
    </div>`;
  }

  const detailHTML = (cur, detail, trigger, opts = {}) => cur ? detail ? convHTML(detail, trigger, opts) : convPreviewHTML(opts.preview, opts.linkedTopicStatus, opts.workbench)
    : `<div class="card conv-empty-card"><div class="empty-row with-ico">${ico("messages-square")}<div><b>选一个会话</b><span class="muted">查看时间正序历史、直接回复、AI 帮回或带上下文发给 Collie</span></div></div></div>`;

  const inboxHistoryHTML = (older, topicFeed) => (older?.next || older?.error)
    ? `<li class="conv-history">
        ${older.next ? `<button type="button" class="btn ghost" data-inbox-older ${older.loading ? 'disabled aria-busy="true"' : ""}>${older.loading ? "正在加载…" : older.error ? "重试加载更早消息" : topicFeed ? "加载更早话题" : "加载更早消息"}</button>` : ""}
        ${older.error ? `<span role="status">${esc(older.error)}</span>` : ""}</li>`
    : "";

  // Chronological order (oldest on top, newest at bottom), scrolled to latest on open.
  function convHTML(d, trigger, opts = {}) {
    if (!d) return `<div class="card conv-card"><div class="empty-row">正在读取…</div></div>`;
    const c = d.conv, msgs = d.msgs || [], outs = d.outbox || {};
    if (c.kind === "doc") return window.collieInboxDocs.render(d);
    const workbench = !!opts.workbench;
    const messageAlert = workbench && window.collieWorkbenchMessages.alert(c);
    const chName = c.label || (c.ext === "wechat" ? "微信" : "飞书");
    const lark = c.ext === "larkx" && d.lark ? { ...d.lark } : null;
    const { topicRoot, topicMsgs, topicFilter = "all", larkReply, larkPublish } = opts;
    const reactions = lark || topicRoot ? collieInboxLark.reactionRenderer(lark) : null;
    const topicFeed = !!lark?.topic_mode && !topicRoot;
    const kindName = topicRoot ? `${c.name || c.chat} · 话题` : topicFeed ? "话题群" : kindLabel(c);
    const seg = (name, val, optsList) => `<div class="seg">${optsList.map(([v, l]) => `<button type="button" data-conv-set="${name}" data-v="${v}" class="${String(val) === String(v) ? "on" : ""}">${l}</button>`).join("")}</div>`;
    const href = c.worker ? workerHref(c.worker) : "";
    const worker = c.worker ? (href ? `<a href="${esc(href)}">${esc(c.worker)} →</a>` : esc(c.worker)) : "";
    const handling = c.on ? (c.bot_agent || c.handler === "agent" ? (c.worker || "专属 agent") : "Collie 处理") : "";
    const subParts = [chName, workbench && kindName === "群" ? "群聊" : kindName, workbench ? "" : handling].filter(Boolean);

    const RUN_GAP = 5 * 60e3;
    const who = (m) => (!m.human && (m.ref || m.bot)) ? "ai" : m.mine ? "me" : m.sender || m.sender_name || "";
    const unreadAnchor = topicRoot ? "" : opts.unreadAnchor || "";
    const unreadCount = opts.unreadCount || 0;
    const mentionJump = !topicRoot && opts.mentionJump;
    const sendAs = c.send_as || (c.owner ? "bot" : "self");
    const canSend = sendAs !== "none";
    const botSend = sendAs === "bot";
    const personalSend = botSend && c.ext === "lark-bot" && c.kind === "dm" && c.personal_send;
    const hasAI = canSend && !botSend && c.ext !== "wechat";
    const noFooter = !!c.no_footer || botSend;
    const sendMedia = c.send_media || (c.ext === "larkx" ? "none" : (canSend ? "all" : "none"));

    const outTime = (o) => Date.parse(o.done_at || o.at);
    const orderedOuts = Object.values(outs).filter(Boolean).sort((a, b) => outTime(b) - outTime(a));
    const failed = orderedOuts.find((o) => ["failed", "uncertain", "expired"].includes(o.state));
    const sent = orderedOuts.find((o) => o.state === "sent");
    const outAlert = failed && failed.ref !== opts.dismissedOutRef && !(sent && outTime(sent) > outTime(failed))
      ? `<div class="conv-banner warn">${outLine(failed)}<button type="button" class="icon-btn" data-conv-out-alert-close="${esc(failed.ref)}" aria-label="关闭发件提示">${ico("x")}</button></div>` : "";
    const sentBanner = opts.sentBanner ? `<div class="conv-banner info"><span>${esc(opts.sentBanner)}</span><a href="#/collie">查看对话 →</a><button type="button" class="icon-btn" data-conv-banner-close aria-label="关闭提示">${ico("x")}</button></div>` : "";

    let indexedList, quoteIndex;
    const msg = (m, i, list, topicUnreadAnchor = false) => {
      const o = m.ref ? outs[m.ref] : null;
      const rich = m.view && !m.ref && (m.view.kind !== "forward" || m.view.forward);
      let text = c.ext === "larkx" ? collieInboxMessage.legacyPreview(m.text) : m.text;
      if (c.ext === "larkx" && /^\[合并转发\] [^\r\n]+ 共\d+条:\r?\n/.test(text)) {
        text = text.replace(/^ {2}\d+: \[富文本\](?:[ \t]*\r?\n|[ \t]+)(?=\S)/gm, "");
      }
      const day = dayLabel(m.at), prev = list[i - 1];
      const dayEl = !prev || dayLabel(prev.at) !== day ? `<li class="conv-day"><span>${esc(day)}</span></li>` : "";
      const unreadText = opts.unreadExact ? (workbench ? "以下未读" : "第一条未读消息") : "未读范围参考";
      const unreadEl = !topicFeed && unreadAnchor && m.id === unreadAnchor && unreadCount > 0
        ? `<li class="conv-unread-line" data-unread-anchor><span>${unreadText}</span></li>` : "";
      if (m.view?.kind === "system") return `${dayEl}${unreadEl}<li class="conv-sys" data-msg-id="${esc(m.id || "")}"${topicUnreadAnchor ? " data-unread-anchor" : ""}>${collieInboxMessage.render(m.view)}</li>`;
      const ai = who(m) === "ai", mine = ai ? !c.owner : m.mine;
      // Chronological: a run's header sits on its first (top) message, or right after the unread divider.
      const head = !prev || !!unreadEl || who(prev) !== who(m) || dayLabel(prev.at) !== day || Date.parse(m.at) - Date.parse(prev.at) > RUN_GAP;
      const bot = ai && c.owner, pic = bot ? c.avatar : m.avatar;
      const name = bot ? c.name : ai ? "" : m.mine ? "你" : m.sender_name || "";
      const onlyLinkCards = rich && m.view.kind === "post" && !m.view.title && Array.isArray(m.view.nodes) && m.view.nodes.length > 0 && m.view.nodes.every((n) => n && n.kind === "link-card");
      const card = rich && (["card", "calendar", "media", "forward"].includes(m.view.kind) || onlyLinkCards);
      const body = rich ? collieInboxMessage.render(m.view, { convId: c.id, msgId: m.id, lark })
        : (m.ref && !m.human) ? md(m.text) : c.ext === "larkx" ? window.collieInboxEmoji.text(text, lark, collieInboxMessage.plainText) : esc(text);
      if (c.ext === "larkx" && m.reply_quote && indexedList !== list) {
        indexedList = list;
        quoteIndex = collieInboxLark.messageIndex(list);
      }
      const quote = c.ext === "larkx" && m.reply_quote ? collieInboxLark.messageQuote(m.reply_quote, quoteIndex, topicRoot, lark) : "";
      const receipt = c.ext === "larkx" ? collieInboxLark.messageReceipt(c, m) : "";
      const metaInBubble = workbench && mine && !rich && (!m.ref || m.human);
      const meta = head ? `<div class="meta">${name ? `<b>${esc(name)}</b>` : ""}${ai ? `<span class="conv-ai">${ico("bot")}AI 代答</span>` : ""}${workbench && (name || ai) ? '<span aria-hidden="true">·</span>' : ""}<time title="${esc(fullTime(m.at))}">${esc(hhmm(m.at))}</time></div>` : "";
      return `${dayEl}${unreadEl}<li class="conv-msg ${mine ? "me" : "them"}${head ? " head" : ""}" data-msg-id="${esc(m.id || "")}"${topicUnreadAnchor ? " data-unread-anchor" : ""}>
        ${mine || workbench ? "" : `<span class="conv-ava${SQUARE.has(c.ext) ? " sq" : ""}" aria-hidden="true">${head ? `${ai ? ico("bot") : esc((name || "?").slice(0, 1))}${pic ? `<img class="inbox-pic" src="${esc(pic)}" alt="" loading="lazy" decoding="async">` : ""}` : ""}</span>`}
        <div class="conv-body">${metaInBubble ? "" : meta}
          <div class="msg conv-bubble${card ? " bare" : ""} ${rich ? "im-rich" : (m.ref && !m.human) ? "assistant" : ""}"${lark ? collieInboxLark.messageAttrs(m, lark) : ""}>${metaInBubble ? meta : ""}${quote}${body}${lark ? reactions(m) : ""}${receipt}</div>
          ${lark && !topicRoot && !topicFeed ? collieInboxLark.openButton(m) : ""}${o ? outLine(o) : ""}</div></li>`;
    };

    let mode = canSend ? (opts.composerMode || "reply") : "collie";
    if (mode === "ai" && !hasAI) mode = "reply";
    const inputText = opts.inputText || "";
    const draft = opts.draft || null;
    const history = topicRoot ? "" : inboxHistoryHTML(opts.older, topicFeed);
    const showUnreadBtn = !!unreadAnchor && unreadCount > 0;
    const ctxN = Math.min(msgs.length, workbench ? 10 : 20);
    const replyTabLabel = personalSend ? "直接发送" : botSend ? "机器人发送" : "我直接回复";
    const sendBtnLabel = botSend ? "以机器人发送" : topicRoot ? "发表评论" : topicFeed || larkReply?.mode === "create_topic" ? "发布话题" : `发送到${chName}`;
    const inputHint = personalSend ? `发消息给「${c.name || chName}」…` : botSend ? `以机器人身份发到你的${chName}…` : topicRoot ? "写评论…" : topicFeed || larkReply?.mode === "create_topic" ? "写下话题内容…" : `回复「${c.name || c.chat}」…`;
    const draftTarget = topicRoot ? `确认后在「${collieInboxLark.title(topicRoot)}」下发表评论`
      : topicFeed || larkReply?.mode === "create_topic" ? `确认后在「${c.name || c.chat}」发布话题` : `确认后发往${chName}`;
    const confirmBtnLabel = topicRoot ? "确认发表评论"
      : topicFeed || larkReply?.mode === "create_topic" ? "确认发布话题" : `确认发送到${chName}`;
    const attachBtn = `<button type="button" class="icon-btn attach" title="添加图片或文件" aria-haspopup="menu" aria-expanded="false"><svg viewBox="0 0 24 24"><path d="M12 5v14M5 12h14"/></svg></button>`;
    const emojiBtn = c.ext === "larkx" ? window.collieInboxEmoji.button(lark) : "";
    const modeTabs = `<div class="conv-modes${hasAI ? "" : " two"}" role="tablist" aria-label="回复或处理方式">
      <button type="button" role="tab" class="conv-mode${mode === "reply" ? " on" : ""}" aria-selected="${mode === "reply"}" data-conv-mode="reply" ${canSend ? "" : "disabled title=\"该扩展不支持直接发送\""}>${ico("send")}<span>${esc(replyTabLabel)}</span></button>
      ${hasAI ? `<button type="button" role="tab" class="conv-mode${mode === "ai" ? " on" : ""}" aria-selected="${mode === "ai"}" data-conv-mode="ai">${ico("sparkles")}<span>AI 帮回</span></button>` : ""}
      <button type="button" role="tab" class="conv-mode${mode === "collie" ? " on" : ""}" aria-selected="${mode === "collie"}" data-conv-mode="collie">${ico("bot")}<span>发给 Collie</span></button>
    </div>`;
    const doneButton = !topicRoot && (c.unread > 0 || unreadCount > 0)
      ? `<button type="button" class="btn small ghost" data-wb-inbox-done>${messageAlert ? "标为已看" : "不用回"}</button>` : "";
    const handoffButton = mode !== "collie" ? `<button type="button" class="btn small" data-conv-mode="collie">交给 Collie</button>` : "";
    const shortcutHint = (action) => opts.sendShortcut ? `<span class="conv-shortcut muted">${esc(opts.sendShortcut)} ${action}</span>` : "";
    const assistBar = (action, tools = "", shortcut = "") => `<div class="cbar conv-cbar wb-conv-actions">
      ${action}${handoffButton}${doneButton}<span class="spacer"></span>${tools}
      <details class="wb-conv-modes"><summary class="icon-btn" title="回复方式" aria-label="回复方式">${ico("ellipsis")}</summary>${modeTabs}</details>
      ${shortcut ? shortcutHint(shortcut) : ""}
    </div>`;
    const last = workbench && (topicRoot ? topicMsgs || [] : msgs).findLast((m) => m.text?.trim() && !["recalled", "system"].includes(m.view?.kind));
    const recent = workbench ? last?.text || (topicRoot ? topicRoot.text : c.preview) || "" : "";
    const excerpt = recent && c.ext === "larkx" ? collieInboxMessage.legacyPreview(recent) : recent;
    const chars = [...excerpt.replace(/\s+/g, " ").trim()];
    const assistHead = !workbench ? "" : chars.length
      ? `<div class="wb-conv-assist-head">${ico("sparkles")}<b>最近消息</b>${mode !== "collie" ? '<span class="muted">· 由你发送</span>' : ""}</div>
        <div class="wb-conv-summary">${esc(chars.length <= 180 ? chars.join("") : chars.slice(0, 180).join("") + "…")}</div>`
      : `<div class="wb-conv-assist-head">${ico("sparkles")}<b>${mode === "collie" ? "交给 Collie" : "回复"}</b></div>`;

    const draftProgress = (label) => `<span class="conv-draft-title"><span class="spinner small" aria-hidden="true"></span><b data-draft-stage role="status">${label}</b><span class="muted conv-draft-elapsed" data-draft-elapsed></span></span>`;
    let dockBody = "";
    if (mode === "reply" && topicFeed && !larkPublish) {
      const publish = `<button type="button" class="btn primary small" data-lark-publish>${ico("plus")}发布话题</button>`;
      dockBody = workbench ? assistBar(publish) : `<div class="lark-publish-row"><button type="button" class="btn primary" data-lark-publish>${ico("plus")}发布话题</button></div>`;
    } else if (mode === "reply") {
      const replyHint = personalSend
        ? "以你的飞书账号发文字给机器人。图片和文件可用机器人身份发送。"
        : botSend
          ? (c.ext === "lark-bot"
            ? `以机器人「${esc(c.name || chName)}」身份发送到飞书${sendMedia === "all" ? "，支持文字、图片和文件" : "，支持文字"}`
            : `${esc(chName)}仅支持以机器人「${esc(c.name || chName)}」身份发到你的${esc(chName)}（不能以你本人身份发送，支持文字/图片/文件）`)
          : `以你本人身份直接发送到${esc(chName)}${sendMedia === "images" ? "，支持文字和图片" : ""}，不带 AI 尾标`;
      const topicCancel = topicFeed && larkPublish ? '<button type="button" class="btn small ghost" data-lark-cancel-reply>取消</button>' : "";
      const shortenSend = workbench && !topicRoot && !topicFeed && larkReply?.mode !== "create_topic";
      const sendReply = `<button type="button" class="btn ${personalSend ? "" : "primary "}small conv-act-btn" data-conv-send-reply${shortenSend ? ` title="${esc(sendBtnLabel)}"` : ""}>${ico("send")}<span>${shortenSend && !personalSend ? "发送" : esc(sendBtnLabel)}</span></button>`;
      const sendPersonal = personalSend ? `<button type="button" class="btn primary small conv-act-btn" data-conv-send-reply data-conv-send-personal${workbench ? ' title="以本人发送"' : ""}>${ico("send")}<span>${workbench ? "发送" : "以本人发送"}</span></button>` : "";
      const showHint = !workbench || botSend;
      dockBody = `${showHint ? `<div class="conv-dock-hint">${workbench ? "" : logo(c.ext)}<span>${replyHint}</span></div>` : ""}
        <div class="cbox conv-cbox" data-send-media="${esc(sendMedia)}">
          <div class="files" hidden></div>
          <div class="conv-media-warn" data-conv-media-warn hidden></div>
          ${larkReply ? collieInboxLark.quoteHTML(larkReply, lark) : ""}
          <textarea class="conv-input" rows="${workbench ? 2 : 1}" data-conv-input placeholder="${esc(inputHint)}">${esc(inputText)}</textarea>
          ${workbench ? assistBar(sendPersonal || sendReply, `${personalSend ? sendReply : ""}${attachBtn}${emojiBtn}${topicCancel}`, "发送") : `<div class="cbar conv-cbar">
            ${attachBtn}${emojiBtn}
            <span class="spacer"></span>
            ${shortcutHint("发送")}${topicCancel}${sendReply}${sendPersonal}
          </div>`}
          <input type="file" multiple hidden>
        </div>`;
    } else if (mode === "ai") {
      if (draft && draft.loading && !draft.text) {
        dockBody = `<div class="conv-draft conv-draft-wait">
            <div class="conv-draft-head">
              <span class="conv-draft-status">
                ${draftProgress("正在起草回复…")}
                <span class="muted conv-draft-context">生成后可编辑草稿</span>
              </span>
              <button type="button" class="btn small ghost" data-conv-draft-cancel>取消</button>
            </div>
          </div>${workbench ? assistBar("") : ""}`;
      } else if (draft && draft.text) {
        const discard = `<button type="button" class="btn small ghost" data-conv-draft-cancel>放弃</button>`;
        const confirm = `<button type="button" class="btn primary small" data-conv-draft-send ${draft.loading ? "disabled" : ""}${workbench ? ` title="${esc(confirmBtnLabel)}"` : ""}>${ico(workbench ? "send" : "check")}<span>${esc(workbench && !topicRoot && !topicFeed ? "发送" : confirmBtnLabel)}</span></button>`;
        const footer = noFooter ? `<span class="muted conv-draft-note">由 ${esc(draft.via || "Collie")} 起草</span>` : `<label class="conv-draft-opt"><input type="checkbox" data-conv-draft-footer ${draft.footer ? "checked" : ""}><span>附带 AI 代答尾标</span></label>`;
        dockBody = `<div class="conv-draft">
            <div class="conv-draft-head">
              <span class="conv-draft-status">${draft.loading
                ? draftProgress("改写中…")
                : `<span class="conv-draft-title">${ico("sparkles")}<b>AI 草稿</b></span>`}
                <span class="muted conv-draft-context">${esc(draftTarget)}，尚未发出</span></span>
              <div class="conv-draft-tools">
                <button type="button" class="conv-chip-btn" data-conv-draft-refine="shorter" ${draft.loading ? "disabled" : ""}>${draft.loading ? "改写中…" : "更简短"}</button>
                <button type="button" class="conv-chip-btn" data-conv-draft-refine="formal" ${draft.loading ? "disabled" : ""}>更正式</button>
                <button type="button" class="icon-btn" data-conv-draft-cancel aria-label="取消草稿" title="放弃草稿">${ico("x")}</button>
              </div>
            </div>
            <div class="cbox conv-cbox" data-send-media="${sendMedia === "none" ? "draft" : esc(sendMedia)}">
              <div class="files" hidden></div>
              <div class="conv-media-warn" data-conv-media-warn hidden></div>
              <textarea class="conv-draft-text" rows="${workbench ? 2 : 3}" data-conv-draft-text aria-label="编辑 AI 起草的回复">${esc(draft.text)}</textarea>
              ${workbench ? assistBar(confirm, `${footer}${attachBtn}${emojiBtn}${discard}`, "发送") : `<div class="cbar conv-cbar conv-draft-foot">
                ${attachBtn}${emojiBtn}${footer}
                <span class="spacer"></span>
                <div class="conv-draft-acts">
                  ${shortcutHint("发送")}${discard}${confirm}
                </div>
              </div>`}
              <input type="file" multiple hidden>
            </div>
          </div>`;
      } else {
        const generate = `<button type="button" class="btn primary small conv-act-btn" data-conv-draft-gen ${draft?.loading ? "disabled" : ""}>${ico("sparkles")}<span>${draft?.loading ? "起草中…" : "生成草稿"}</span></button>`;
        dockBody = `<div class="conv-dock-hint">${ico("sparkles")}<span>AI 读取最近消息起草回复，由你审阅确认后再发送到${esc(chName)}</span></div>
          <div class="conv-quick-row">
            <button type="button" class="conv-chip-btn" data-conv-ai-quick="先回复收到，告知我会跟进">先回收到</button>
            <button type="button" class="conv-chip-btn" data-conv-ai-quick="说明正在排查，有进展同步">同步进展</button>
            <button type="button" class="conv-chip-btn" data-conv-ai-quick="礼貌说明改期到明天下午">礼貌改期</button>
          </div>
          <div class="cbox conv-cbox" data-send-media="draft">
            <div class="files" hidden></div>
            <div class="conv-media-warn" data-conv-media-warn hidden></div>
            <textarea class="conv-input" rows="${workbench ? 2 : 1}" data-conv-input placeholder="输入回复意图（可点 + 附截图让 AI 参考，留空则直接起草）…">${esc(inputText)}</textarea>
            ${workbench ? assistBar(generate, attachBtn, "起草") : `<div class="cbar conv-cbar">
              ${attachBtn}
              <span class="spacer"></span>
              ${shortcutHint("起草")}${generate}
            </div>`}
            <input type="file" multiple hidden>
          </div>`;
      }
    } else {
      const ask = `<button type="button" class="btn primary small conv-act-btn" data-conv-send-collie${messageAlert ? " data-wb-inbox-watch" : ""}>${ico("bot")}<span>${messageAlert ? "交给 Collie 盯着" : workbench ? "交给 Collie" : "发给 Collie"}</span></button>`;
      const handoffContext = !workbench || ctxN ? `附带「${esc(c.name || c.chat)}」最近 ${ctxN || 1} 条消息上下文 · ` : "";
      const handoffHint = `<div class="conv-dock-hint">${ico("bot")}<span>${handoffContext}仅发给 Collie，不发回${esc(chName)}</span></div>
        <div class="conv-quick-row">
          <button type="button" class="conv-chip-btn" data-conv-collie-quick="帮我总结这个会话的重点结论和待办">总结要点</button>
          <button type="button" class="conv-chip-btn" data-conv-collie-quick="根据会话里提到的报错和需求，帮我查一下相关代码">查相关代码</button>
          <button type="button" class="conv-chip-btn" data-conv-collie-quick="把会话里需要我处理的事情列个清单">提取待办</button>
        </div>`;
      const handoffInput = `<textarea class="conv-input" rows="${workbench ? 2 : 1}" data-conv-input placeholder="让 Collie 总结、查代码或派活处理…">${esc(inputText)}</textarea>`;
      dockBody = `${messageAlert ? "" : handoffHint}
        <div class="cbox conv-cbox" data-send-media="all">
          <div class="files" hidden></div>
          ${messageAlert ? `<details class="wb-conv-watch-options"${inputText ? " open" : ""}><summary>补充说明</summary>${handoffHint}${handoffInput}</details>` : handoffInput}
          ${workbench ? assistBar(ask, attachBtn, "发送") : `<div class="cbar conv-cbar">
            ${attachBtn}
            <span class="spacer"></span>
            ${shortcutHint("发送")}${ask}
          </div>`}
          <input type="file" multiple hidden>
        </div>`;
    }

    return `<div class="card conv-card${topicRoot ? " lark-topic-conv" : ""}">
      <div class="card-h conv-head${topicRoot ? " lark-topic-head" : ""}${workbench ? " wb-conv-head" : ""}">
        ${topicRoot ? `<button type="button" class="icon-btn conv-back lark-topic-back" data-lark-back aria-label="返回会话" title="返回会话">${ico("chevron-left")}</button>`
          : `<button type="button" class="icon-btn conv-back" data-conv-close aria-label="返回会话列表" title="返回会话列表">${ico("chevron-left")}</button>`}
        <div class="conv-title">
          ${workbench ? workbenchAvatar(c, chName) : avatar(c)}
          <div class="conv-title-meta">
            <div class="conv-title-name"${c.name && c.name !== c.chat ? ` title="${esc(c.chat)}"` : ""}>${topicRoot ? window.collieInboxEmoji.text(collieInboxLark.title(topicRoot), lark) : esc(c.name || c.chat)}</div>
            <div class="conv-title-sub">${esc(subParts.join(" · "))}</div>
          </div>
        </div>
        <div class="conv-head-acts">
          ${topicRoot ? collieInboxLark.subscribeButton(topicRoot, true) : ""}
          ${workbench ? (opts.linkedTopicStatus ? "" : `<button type="button" class="icon-btn wb-conv-assistant" data-conv-mode="collie" aria-label="用当前会话问 Collie" title="用当前会话问 Collie">${ico("sparkles")}</button>`) : `<div class="conv-ai-pill" title="处理这个会话：打开后自动响应 ${esc(trigger || "/ai")}">
            <span class="conv-ai-lab">AI</span>
            <button type="button" class="switch" role="switch" aria-checked="${!!c.on}" aria-label="处理这个会话" data-conv-on></button>
          </div>`}
          <button type="button" class="icon-btn conv-cfg-btn${workbench ? " wb-conv-settings" : ""}${opts.settingsOpen ? " on" : ""}" data-conv-cfg aria-expanded="${!!opts.settingsOpen}" aria-label="会话设置" title="会话处理设置">${ico(workbench ? "ellipsis" : "sliders-horizontal")}</button>
        </div>
      </div>
      ${opts.settingsOpen ? `<div class="form conv-settings">
        <div class="conv-rule"><button type="button" class="switch" role="switch" aria-checked="${!!c.on}" aria-label="处理这个会话" data-conv-on></button><span><b>处理这个会话</b><small class="muted">打开后，以 ${esc(trigger || "/ai")} 开头的消息交给 agent，并保存会话上下文</small></span></div>
        ${c.on ? `${c.owner ? "" : `<div class="conv-rule"><span class="tm-lab">谁能唤起</span>${seg("anyone", !!c.anyone, [[false, "只有我"], [true, "任何人"]])}</div>
          ${c.anyone ? (c.ext === "larkx" ? `<div class="conv-rule"><span class="tm-lab conv-danger-label">允许危险操作</span>
            <button type="button" class="switch" role="switch" aria-checked="${!!c.allow_dangerous}" aria-label="允许危险操作" aria-describedby="conv-danger-desc" data-conv-danger></button></div>
            <p class="ext-warn" id="conv-danger-desc">关时，其他成员唤起的 Agent 不读私人资料、不执行高风险操作。<br>这是模型行为限制。开启后，本会话的任何成员都可以提出此类请求。</p>`
            : `<p class="ext-warn">任何人都能唤起时，专属 agent 在隔离目录里工作，但那不是沙箱：只对信任的群打开。</p>`) : ""}`}
          <div class="conv-rule"><span class="tm-lab">交给</span>${c.bot_agent ? '<b>机器人专属 Agent</b>' : seg("handler", c.handler, [["collie", "Collie"], ["agent", "专属 agent"]])}${c.bot_agent || c.handler === "agent" ? `<span class="muted">${worker || "第一次唤起时启动"}</span>` : ""}</div>` : ""}
      </div>` : ""}
      ${outAlert}${sentBanner}
      <div class="conv-stage">
        ${topicRoot ? collieInboxLark.topicDetail(topicRoot, topicMsgs || msgs, c, lark, reactions, hhmm, msg)
          : topicFeed ? collieInboxLark.topicFeed(msgs, c, lark, reactions, hhmm, msg, topicFilter, unreadAnchor, unreadCount, history, opts.unreadExact)
          : msgs.length || history ? `<ul class="conv-msgs" aria-label="最近消息">${history}${msgs.map(msg).join("")}</ul>`
          : `<div class="conv-msgs conv-msgs-empty"><div class="empty-row">${esc(c.ext === "larkx" ? collieInboxMessage.legacyPreview(c.preview) : c.preview || "")
            || (c.on ? "打开以后的消息会出现在这里" : "暂无消息")}</div></div>`}
        ${d.history_connecting ? `<div class="conv-banner info" role="status">正在连接飞书</div>`
          : d.history_unavailable ? `<div class="conv-banner warn">暂时无法从飞书读取最近消息</div>` : ""}
        <div class="conv-jumps" aria-label="消息快速跳转">
          ${mentionJump ? `<button type="button" class="conv-jump conv-jump-unread" data-conv-jump-mention title="跳转到第一条未读 @ 消息" hidden${opts.mentionLoading ? ' aria-busy="true" disabled' : ""}>${ico("arrow-up")}<span>@ 你</span></button>` : ""}
          <button type="button" class="conv-jump conv-jump-unread" data-conv-jump-unread title="${opts.unreadExact ? "跳转到第一条未读" : "跳转到未读范围参考"}"${showUnreadBtn && !mentionJump ? "" : " hidden"}>${ico("arrow-up")}<span>${unreadCount} ${topicFeed ? "个未读话题" : "条未读"}</span></button>
          <button type="button" class="conv-jump conv-jump-bottom" data-conv-jump-bottom aria-label="跳到最新消息" title="跳到最新消息" hidden>${ico("arrow-down")}</button>
        </div>
      </div>
      ${opts.linkedTopicStatus ? `<div class="conv-banner" role="status">${esc(opts.linkedTopicStatus)}</div>` : `<div class="conv-dock${workbench ? " wb-conv-assist" : ""}" data-mode="${esc(mode)}">
        ${workbench ? assistHead : modeTabs}
        <div class="conv-dock-body">${dockBody}</div>
      </div>`}
    </div>`;
  }

  // The timer form's 发到: Collie, or an open conversation.
  function timerChannels(r) {
    return (r?.convs || []).filter((c) => c.on).map((c) => `<option value="ext:${esc(c.id)}" data-sub="${esc(c.label)}">${esc(c.label)} · ${esc(c.name || c.chat)}</option>`).join("");
  }

  // Short names and logos of extensions, from what the pages fetched (manifest label).
  const labels = {}, icons = {};
  function learn(r) {
    for (const v of r?.extensions || []) { labels[v.manifest.id] = v.manifest.label || v.manifest.name; icons[v.manifest.id] = v.manifest.icon_url || ""; }
    for (const c of r?.convs || []) labels[c.ext] = c.label;
    Object.assign(icons, r?.icon_urls);
    for (const [id, ch] of Object.entries(r?.channels || {})) {
      labels[id] = ch.label;
      if (ch.icon_url) icons[id] = ch.icon_url;
    }
  }
  const label = (source) => source?.startsWith("ext:") ? labels[source.slice(4)] || source.slice(4) : "";
  // A small logo beside an extension's name, once its list has been read.
  function logo(id) { const u = icons[id]; return u ? `<img class="src-logo" src="${esc(u)}" alt="">` : ""; }

  window.collieExt = {
    usesSecretLogin, signupAvatarField, init, shortTime, githubChannels: (r, help, workbench) => ({ nav: workbench ? "" : channelsHTML({ chs: channels(r), github: true }, r, help), help: help ? inboxHelp(r) : "" }),
    hooksList, extPage, replyPage, marketsHTML, pageHead, inboxHTML, inboxListRowsHTML, syncInboxUnreadBadge, inboxFiltersHTML, inboxShown, inboxPlace,
    inboxFilters: { channel: INBOX_ALL, aiChannel: AI_ON, subs: SUBS, listed, unread, atMe, filterCount, chip: inboxChipHTML, chips: inboxChipsHTML, rail: inboxFilterRailHTML,
      channelMenu: (p, r, help) => channelsHTML(p, r, help, true), search: inboxSearchHTML, readAll: inboxReadAllHTML },
    convHTML, detailHTML, inboxHistoryHTML, timerChannels, wechatAvatarField, label, logo, learn, stateOf,
  };
})();
