(() => {
  const path = "#/auto/hooks/ext/lark-bot";
  const href = (id) => id ? path + "/" + encodeURIComponent(id) : path;
  const nameOf = (bot) => bot.name || bot.account || "飞书机器人";
  const modeOf = (bot) => bot?.login_method === "manual" ? "manual" : "create";
  const stateOf = (bot, v) => {
    if (!v.setting.enabled) return ["off", "已暂停"];
    if (v.proc?.state !== "running") return ["off", "未连接"];
    if (bot.state === "ok") return bot.detail?.connected === false ? ["info busy", "连接中"] : ["ok", "已连接"];
    if (bot.state === "starting") return ["info busy", "连接中"];
    if (bot.state === "not_signed_in") return ["off", "未登录"];
    return ["attn", "需重连"];
  };
  const chatsOf = (bot, convs) => bot.binding?.id ? convs.filter((c) => c.chat?.startsWith(bot.binding.id + "/")) : [];

  function page(v, machines, qr, convs, state, ui) {
    const { esc, ico, pageHead, extIcon, st, machineName, machine, machineNote, proxy, notes, logs, management, actionsHTML } = ui;
    const bots = v.status?.bots || [], requested = state.botID;
    const selected = bots.find((b) => b.id === requested) || bots[0];
    const openDetail = !!requested && selected?.id === requested;
    const on = !!v.setting.enabled;
    const connected = bots.filter((b) => stateOf(b, v)[0] === "ok").length;
    const avatar = (b) => `<span class="inbox-ava lark-bot-avatar" aria-hidden="true">${esc(Array.from(nameOf(b))[0])}${b.avatar_url?.startsWith("/api/ext/lark-bot/bot-avatar/") ? `<img class="inbox-pic" src="${esc(b.avatar_url)}" alt="" loading="lazy" decoding="async">` : ""}</span>`;
    const pill = (b) => {
      const [tone, label] = stateOf(b, v);
      return `<span class="pill ${tone}">${label}</span>`;
    };
    const rows = bots.map((b) => `<a class="row ext-row lark-bot-row${selected === b ? " selected" : ""}" href="${href(b.id)}"${selected === b ? ' aria-current="location"' : ""}>
      ${avatar(b)}<span><b>${esc(nameOf(b))}</b><small>${modeOf(b) === "create" ? "扫码创建" : "已有应用"} · ${chatsOf(b, convs).length} 个会话</small></span><span class="right">${pill(b)}<span class="chev" aria-hidden="true">›</span></span></a>`).join("");
    const menu = `<section class="card lark-bot-list"><div class="card-h">机器人 <span class="muted">${connected} 个已连接</span></div><div class="rows">${rows || `<div class="empty-row">${on && st.busy ? esc(st.text) : "新增机器人后，可在收件箱打开私聊。"}</div>`}</div></section>`;
    const status = v.problem || v.status?.error;
    const settings = `<section class="card lark-bot-runtime"><div class="card-h">${ui.cardTitle("settings-2", "扩展设置")}</div>
      <details class="lark-bot-settings-section" data-bot-section="runtime"><summary>运行与网络 <small>${esc(st.label)} · ${esc(machineName(machines, v.setting.machine))}</small></summary>
        <div class="form">${status ? `<p class="ext-warn">${esc(status)}</p>` : ""}${machine}${machineNote}${proxy}
          <div class="form-actions" data-ext-proxy-action hidden><button type="button" class="btn small primary" data-ext-proxy-apply>应用网络代理</button></div></div></details>
      <details class="lark-bot-settings-section" data-bot-section="personal"><summary>飞书个人号 <small>${state.personalAvailable ? "已连接" : "未连接"}</small></summary><div class="form"><p class="ext-desc">开启并登录飞书个人号后，可为各机器人绑定本人私聊。</p><a href="#/auto/hooks/ext/larkx">前往飞书个人号设置</a></div></details>
      <details class="lark-bot-settings-section" data-bot-section="notes"><summary>说明与最近日志</summary>${notes}${logs}</details>
      <details class="lark-bot-settings-section" data-bot-section="management"><summary>停用或卸载</summary>${management}</details>
    </section>`;
    const title = pageHead(esc(v.manifest.name), `<span class="muted">${esc(v.manifest.version)} · ${v.manifest.market ? "市场" : v.manifest.local ? "本地" : "内置"}</span>`, extIcon(v.manifest, st, true));
    return `<div class="lark-bot-page${openDetail ? " detail-open" : ""}" data-ext="lark-bot">
      <div class="lark-bot-head">${title}<button type="button" class="btn primary" data-bot-add>${ico("plus")} 新增机器人</button></div>
      <div class="lark-bot-layout">${menu}${selected ? detail(selected, v, chatsOf(selected, convs), state.personal?.[selected.id], { ...ui, avatar, pill, botAgentHTML: state.botAgentHTML }) : ""}</div>
      <div class="lark-bot-shared">${settings}${actionsHTML(v)}</div>${state.botWizard ? wizard(v, state.botWizard, qr, state, ui) : ""}</div>`;
  }

  function detail(bot, v, convs, personal, ui) {
    const { esc, ico, avatar, pill, botProfile, detailLine } = ui;
    const id = esc(bot.id), on = v.setting.enabled && v.proc?.state === "running";
    const connected = on && bot.state === "ok";
    const portal = '<a href="https://open.feishu.cn/app" target="_blank" rel="noopener noreferrer">飞书开放平台</a>';
    const profile = bot.detail?.profile_editable !== false ? botProfile(v, bot) : "";
    const profileHelp = modeOf(bot) === "create" ? `扫码应用的名称和头像可在创建时预填。已创建的应用请在${portal}查看是否可编辑。` :
      `该应用的资料可在${portal}查看。开通「修改应用信息」后可在这里编辑。`;
    const convLinks = convs.map((c) => `<a href="#/inbox/lark-bot/${esc(encodeURIComponent(c.chat))}">${esc(c.name || c.chat)}${c.on ? ' <small class="muted">已交给 AI</small>' : ""}</a>`).join("");
    return `<section class="card lark-bot-detail" aria-label="${esc(nameOf(bot))}">
      <header class="lark-bot-detail-head"><a class="btn ghost lark-bot-back" href="${path}">${ico("chevron-left")} 机器人列表</a>
        <div class="card-h">${avatar(bot)}<div><b>${esc(nameOf(bot))}</b>${detailLine(bot)}</div>${pill(bot)}</div>
      </header>
      ${ui.botAgentHTML?.() || ""}
      <div class="form lark-bot-bio"><strong>机器人资料</strong><p class="ext-desc">${profileHelp}</p>
        ${bot.error ? `<p class="ext-warn">${esc(bot.error)}</p>` : ""}
        <div class="lark-bot-actions">
          <details class="lark-bot-convs" data-bot-section="convs"><summary class="btn small">查看会话</summary><div class="lark-bot-conv-links">${convLinks || '<span class="muted">暂无会话</span>'}<a href="#/auto" data-auto-tab="inbox">打开收件箱</a></div></details>
          ${connected ? `<button type="button" class="btn small danger" data-ext-logout data-bot-id="${id}">退出登录</button>` : `<button type="button" class="btn small" data-bot-reconnect="${id}">重新连接</button>`}
          <button type="button" class="btn small danger" data-bot-remove="${id}" ${on ? "" : "disabled"}>移除机器人</button>
        </div>
        ${profile ? `<details data-bot-section="profile"><summary class="btn small">编辑资料</summary>${profile}</details>` : ""}
      </div>
      ${personalPanel(bot, connected && bot.detail?.connected !== false, personal, esc)}
    </section>`;
  }

  function personalPanel(bot, connected, p, esc) {
    const id = esc(bot.id);
    let state, body = "";
    if (!connected) state = "机器人连接后可绑定";
    else if (!p) state = "正在检查飞书个人号…";
    else if (p.error) {
      state = p.error;
      body = `<button type="button" class="btn small" data-bot-personal="retry" data-bot-id="${id}">重试</button>`;
    } else if (!p.available) {
      state = "飞书个人号未连接";
      body = '<a href="#/auto/hooks/ext/larkx">查看个人号</a>';
    } else if (p.linked) {
      state = "已绑定本人和该机器人的私聊";
      body = `<button type="button" class="switch" role="switch" aria-label="私聊时以本人发送" aria-checked="${!!p.enabled}" data-bot-personal="${p.enabled ? "disable" : "enable"}" data-bot-id="${id}"></button>`;
    } else if (p.challenge) {
      state = "在所选飞书私聊中发送下方验证码后，回到这里验证";
      body = `<div class="lark-bot-verify"><code>${esc(p.challenge)}</code><button type="button" class="btn small" data-bot-personal="verify" data-bot-id="${id}">验证</button></div>`;
    } else if (p.conversations?.length) {
      state = "尚未绑定本人私聊";
      body = `<form class="lark-bot-verify" data-bot-personal-form="${id}"><label>选择本人和它的私聊<select name="conversation" required><option value="" disabled selected>选择机器人私聊</option>${p.conversations.map((c) => `<option value="${esc(c.id)}">${esc(c.name)}</option>`).join("")}</select></label><button class="btn small">绑定</button></form>`;
    } else state = "尚无可绑定的聊天，请先在飞书给这只机器人发条消息";
    return `<div class="form lark-bot-personal${p?.linked && p.available && connected ? " linked" : ""}">
      <div><strong>私聊时以本人发送</strong><p class="ext-desc">${esc(state)}</p></div>
      ${body}<small class="muted">群聊以机器人身份发送。</small></div>`;
  }

  function wizard(v, w, qr, state, { esc, loginPanel }) {
    const manual = w.config.login_method === "manual", active = qr?.botID === w.id;
    const knownApp = w.reconnect && !!w.config.app_id;
    const method = `<div class="lark-bot-method">
      <button type="button" class="btn" data-bot-method="create" aria-pressed="${!manual}">扫码创建</button>
      <button type="button" class="btn" data-bot-method="manual" aria-pressed="${manual}">手填已有应用</button></div>`;
    const fields = manual
      ? `<label>飞书 App ID<input name="app_id" value="${esc(w.config.app_id)}" required autocomplete="off" spellcheck="false"><small>下一步输入 App Secret。已有应用需开启机器人能力和消息事件。</small></label>`
      : `<label>机器人名称<input name="signup_name" maxlength="64" value="${esc(w.config.signup_name)}" autocomplete="off"><small>预填到飞书扫码确认页，可留空。</small></label>${collieExt.signupAvatarField(w.config.signup_avatar, { preview: state.signupAvatarPreview })}`;
    const form = `<form data-bot-wizard-form>
      <div class="sheet-body form">${knownApp
        ? `<p class="ext-desc">使用原有应用重新连接。<code>${esc(w.config.app_id)}</code></p>`
        : method + fields}</div>
      <div class="sheet-foot"><button type="button" class="btn" data-ext-login-cancel>取消</button><button class="btn primary">${knownApp || manual ? "继续连接" : "生成二维码"}</button></div>
    </form>`;
    return `<dialog class="sheet lark-bot-wizard" aria-labelledby="lark-bot-wizard-title">
      <div class="sheet-head"><h3 id="lark-bot-wizard-title">${w.reconnect ? "重新连接机器人" : "新增机器人"}</h3></div>
      ${active ? `<div class="sheet-body form">${loginPanel(v, qr)}${qr.error && !qr.kind ? '<button type="button" class="btn small" data-bot-edit>返回编辑</button>' : ""}</div>` : form}
    </dialog>`;
  }

  window.collieLarkBotSettings = { href, nameOf, modeOf, page };
})();
