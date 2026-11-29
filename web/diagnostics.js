// The machine self-check's fixed groups, summary and expandable evidence.
(() => {
  const groups = [
    ["连通", "globe", [["heartbeat", "Hub 心跳"], ["claude-api", "Claude 模型服务"], ["codex-api", "OpenAI 模型服务"], ["agy-api", "Antigravity 模型服务"]]],
    ["代理", "shield-check", [["proxy", "HTTPS 代理"]]],
    ["Agent 命令", "terminal", [["claude", "claude"], ["codex", "codex"], ["agy", "antigravity"]]],
    ["版本与资源", "cpu", [["version", "Collie"], ["disk", "磁盘"], ["memory", "内存"]]],
  ];
  const titles = new Map(groups.flatMap(([, , rows]) => rows));
  const progressTotal = titles.size;
  const statusIcon = { ok: "circle-check", bad: "circle-x", warn: "triangle-alert", skip: "circle-dot", run: "loader-circle", off: "wifi-off" };
  const checkStates = new Set(["ok", "bad", "warn", "skip"]);
  const icon = (name) => window.collieIcons.svg(name);

  function summary(checks) {
    const byID = new Map(checks.map((c) => [c.id, c]));
    const ordered = [...titles.keys()].map((id) => byID.get(id)).filter(Boolean);
    const bad = ordered.filter((c) => c.state === "bad"), warn = ordered.filter((c) => c.state === "warn");
    const models = bad.filter((c) => c.id.endsWith("-api"));
    const proxy = bad.find((c) => c.id === "proxy");
    const proxyModels = models.filter((c) => c.cause === "proxy-connect");
    const proxyIssue = proxyModels.length > 0;
    const first = bad[0] || warn[0];
    const title = proxyIssue ? (proxy ? "Agent 连不上模型服务：代理没有响应" : "Agent 连不上模型服务：代理连接失败")
      : first ? `${titles.get(first.id)}：${first.value}` : "一切正常";
    const status = bad.length ? "bad" : warn.length ? "warn" : "ok";
    const count = [bad.length && `${bad.length} 项异常`, warn.length && `${warn.length} 项注意`].filter(Boolean).join("，")
      || (ordered.some((c) => c.state !== "ok") ? `${ordered.filter((c) => c.state === "ok").length} 项通过` : `${ordered.length} 项都通过`);
    const host = (proxy || checks.find((c) => c.id === "proxy"))?.evidence?.find(([k]) => k === "地址")?.[1] || "";
    return { status, title, count, host, proxyModels };
  }

  function copyReport(name, report) {
    const { title } = summary(report.checks);
    const checks = new Map(report.checks.map((c) => [c.id, c]));
    return [name + " 自检", title, new Date(report.at).toLocaleString(), ...groups.flatMap(([group, , rows]) => [
      "", group, ...rows.flatMap(([id, label]) => {
        const c = checks.get(id);
        return c ? [`${label} · ${c.value}`, ...(c.evidence || []).map(([k, v]) => `  ${k} · ${v}`)] : [];
      }),
    ])].join("\n");
  }

  function render(m, state, { esc, bytesText, updateCmd }) {
    const { report, partial, run, open, old, loading } = state;
    const btn = (act, text, i = "", cls = "small") => `<button type="button" class="btn ${cls}" data-diag-act="${act}">${i ? icon(i) : ""}${text}</button>`;
    const rerun = btn("run", "重新测", "refresh-cw");
    const empty = (i, title, text, action = "") => `<section class="dg"><div class="dg-empty">${icon(i)}<h3>${title}</h3><p>${text}</p>${action}</div></section>`;
    const clock = (at) => new Date(at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
    if (!run && !report) {
      if (loading) return empty("loader-circle", "正在读取上次自检", "");
      if (!m.online) return empty("wifi-off", `${esc(m.name)} 离线，现在测不了`, "这台电脑还没有自检结果。");
      if (old) return empty("refresh-cw", "这台电脑的 Collie 还不会自检", `${esc(m.name)} 上是 ${esc(m.version || "旧版 Collie")}，请更新后重试。`,
        `<button type="button" class="btn" data-copy="${esc(updateCmd)}">${icon("copy")}复制更新命令</button>`);
      return empty("list-checks", "电脑在线，但 Agent 起不来？", "测一下这台电脑的 Agent 命令、代理、到模型服务的连通、Collie 版本和资源。只读，十几秒。",
        btn("run", "测这台", "play", "primary"));
    }

    const checks = run ? partial : report.checks;
    const { status, title, count, host, proxyModels } = summary(checks);
    let head = title, meta = "", actions = "", tone = status;
    if (run) {
      head = `正在测 ${m.name}…`;
      meta = `已完成 ${checks.length} / ${progressTotal} 项 · 只读检查`;
      tone = "run";
      actions = btn("stop", "停止");
    } else if (!m.online) {
      head = `${m.name} 离线，现在测不了`;
      meta = `下面是 ${clock(report.at)} 那次的结果 · ${title}`;
      tone = "off";
      actions = `<button type="button" class="btn small" disabled>${icon("refresh-cw")}重新测</button>`;
    } else if (old) {
      head = "这台电脑的 Collie 还不会自检";
      meta = `下面是 ${clock(report.at)} 那次的结果 · ${title}`;
      tone = "warn";
      actions = `<button type="button" class="btn small" data-copy="${esc(updateCmd)}">${icon("copy")}复制更新命令</button>`;
    } else {
      meta = `检查于 ${clock(report.at)} · 用时 ${(report.ms / 1000).toFixed(1)} 秒 · ${count}`;
      actions = btn("copy", "复制结果", "copy") + rerun;
    }
    const proxyDetail = !run && m.online && !old && proxyModels.length ? `<div class="dg-next">
      <div><b>为什么电脑在线却起不来：</b>${host ? `HTTPS 代理（${esc(host)}）连接失败，` : "HTTPS 代理连接失败，"}${esc(proxyModels.map((c) => titles.get(c.id)).join("、"))}不可达。Hub 隧道仍有回应，所以电脑显示在线。</div>
      <div><b>可以先：</b>确认代理软件已启动，或核对代理设置并重开会话，然后点「重新测」。</div>
      <div class="dg-acts">${btn("command", "复制核对命令", "terminal")}${btn("proxy", "查看代理检查", "", "small ghost")}</div></div>` : "";
    const byID = new Map(checks.map((c) => [c.id, c]));
    const rows = groups.map(([group, i, defs]) => `<div class="dg-group"><h4>${icon(i)}${group}</h4>${defs.map(([id, label]) => {
      const c = byID.get(id);
      if (!c && !run) return "";
      const s = !c ? "run" : checkStates.has(c.state) ? c.state : "skip";
      const sub = c?.free != null ? "剩 " + bytesText(c.free) : c?.sub || (id === "heartbeat" ? "这台电脑和 hub 之间" : "");
      const evidence = c?.evidence || [];
      const expanded = open.has(id) && !!c;
      return `<button type="button" class="dg-check" aria-expanded="${expanded}" aria-controls="dg-${id}" data-diag-check="${id}" ${c ? "" : "disabled"}>
        <span class="dg-status ${s}">${icon(statusIcon[s])}</span><span><span class="dg-title">${label}</span>${sub ? `<span class="dg-sub">${esc(sub)}</span>` : ""}</span>
        <span class="dg-value ${s}">${esc(c?.value || "检查中")}</span><span class="dg-chevron">${icon("chevron-right")}</span>
      </button><div class="dg-evidence" id="dg-${id}" ${expanded ? "" : "hidden"}>
        ${evidence.length ? `<dl>${evidence.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${esc(v)}</dd>`).join("")}</dl>` : ""}
        ${id === "proxy" ? "<p>只显示代理地址和端口。自检不使用或上传代理账号、密码和令牌。</p>" : ""}
        ${id === "disk" ? btn("disk", "看磁盘去向 ›") : ""}
        ${id === "version" && c?.state === "warn" ? "<p>更新命令在电脑卡片的「详情」里。</p>" : ""}
      </div>`;
    }).join("")}</div>`).join("");

    return `<section class="dg"><div class="dg-sum">
      <span class="dg-badge ${tone}">${icon(tone === "ok" ? "check" : statusIcon[tone])}</span>
      <div class="dg-heading" aria-live="polite"><h3>${esc(head)}</h3><p>${esc(meta)}</p></div><div class="dg-acts">${actions}</div>
    </div>${proxyDetail}${rows}</section>`;
  }

  // A fixed, credential-free command. It checks the same path when run in
  // the node's shell with the same proxy environment as Collie.
  const verifyCommand = "curl -I --max-time 10 https://api.anthropic.com";
  window.collieDiagnostics = { render, copyReport, verifyCommand };
})();
