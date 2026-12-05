<p align="center"><img src="web/icon.svg" width="72" alt="Collie"></p>

<h1 align="center">Collie</h1>

<p align="center"><b>在手机上养边牧，放牧一群 Agent</b><br>
Claude Code · Codex · Antigravity</p>

<p align="center">
<a href="https://collie.taoai.site/demo/"><b>▶ 在线体验</b></a> ·
<a href="https://collie.taoai.site/">主页</a> ·
<a href="#安装">安装</a> ·
<a href="https://github.com/TaoSama/collie/releases">下载</a>
</p>

电脑上开着的 Claude Code、Codex 和 Antigravity 会话，可以在手机上接着聊、看进度、处理确认。也可以直接把任务交给 Collie，让它选电脑和 Agent、并行派活，再把结果和需要你决定的事汇总到同一个对话里。

<p align="center"><img src="docs/img/demo.webp" alt="在 Collie 里选择派活电脑和思考强度，发送任务，查看 worker 回报并点选回复" width="900"></p>

## 日常使用

- **和 Collie 对话**。直接描述目标。输入框里的「派活」可以为这条消息指定 worker 的电脑、Agent、启动别名、模型和思考强度。页面顶部显示 Collie 自己的模型、思考强度和上下文用量（有数据时），多台电脑接入时还会标出它运行在哪台。 主聊天在设备间同步已读位置。新消息出现时，点未读按钮先到分隔线，再点跳到最新消息并标为已读。回复支持[消息富文本](docs/design/rich-text.md)，图片可在灯箱里跨消息连续浏览。
- **查看任务交付**。点主聊天顶部的「进行中的任务」，再点任务卡的「交付」。已关联的 GitHub PR 可在右侧阅读。自动关联需要 worker 所在电脑能用 `gh` 读取仓库，并能核对本轮推送和 PR 的提交。点灰色 PR 图标可粘贴链接手动绑定。
- **直接管理会话**。点侧栏的「+」启动 Agent 或终端，可选电脑和工作目录，也可以带上名称与首条任务。打开 Agent 后能在对话、屏幕和日志之间切换。输入框附近显示当前 Agent 的模型和思考强度，标题区会显示可获取的上下文用量。Codex（0.164+）和 Antigravity 支持在空闲时就地切换模型，思考强度选项视模型而定。在行首或空格后输入 `/`，会列出这个 Agent 在它所在电脑和目录下能用的内置命令、技能和自定义命令，边打字边筛选，用 ↑↓、Tab 或回车选中，手机上直接点选。Codex 的技能以 `$名字` 插入。
- **在侧栏找到任务**。「全部」和电脑视图按项目分组，「状态」视图聚合需要你、进行中和完成未看的会话。展开「已停止」或「已归档」可查看历史，Collie 归档可以取消，CLI 原生归档可查看正文。自动化 → 设置 → 其他可以开启停止后的延时归档，默认关闭，时长默认 24 小时。任务结案时会话仍在运行，等确认停止后再计时。还可以按 Agent 类型筛选，需要你处理的会话仍会显示。桌面右键或手机长按会话，可按会话类型重命名、标记已读或未读、复制对话 ID 或归档。
- **在手机处理确认**。可识别的终端确认框会在对话里显示为决策卡片，可以点选或用方向键和确认按钮作答，也可以打开「查看终端」核对原始画面。需要你确认或选择时，浏览器通知、飞书和 Webhook 只写任务名和要做的选择，点开直接到那张卡片；已经有人处理过的，会显示选了什么。选项不超过两个时，系统通知上可以直接点选。在「偏好设置」里可以调整主题、皮肤（默认、Codex、Linear、Kami）、字号、发送键、默认视图和浏览器通知。
- **接续其他终端里的会话**。支持的外部会话也能在侧栏打开。纯只读会话默认隐藏，可在「偏好设置」中开启「显示其他终端里的只读会话」。若看到「在 herdr 里接管」，点它会结束原终端的 Agent 进程，并在 herdr 里恢复同一会话；原来是经 shell alias 启动的，就用同一个 alias 恢复。
- **工作台**。先在「自动化 → 接入」里打开它（默认关闭），然后点侧栏底部的田字格图标，把常看的网页和 Collie 的页面放在一起，按分组整理。网站允许嵌入时直接显示在工作台里，不允许时点开新标签。给模块填上数据地址和只读 token 后，可以选择交给 Agent：「按需读」让 Collie 和它派出的 Agent 用 `collie wb read` 随时读取，「沉淀」再每天存一份快照，由 Collie 整理进记忆。标记为敏感的模块不会在飞书、微信等外部会话里被读取。
- **查看电脑状态**。打开「设备 → 电脑」，可查看在线状态、Agent 数量，以及可获取的 CPU、内存、网络、Token 和磁盘指标。展开电脑卡片的「详情」可查看版本和更新选项。

下面的桌面和手机截图来自 [在线体验](https://collie.taoai.site/demo/) 的模拟会话。

<table>
<tr>
<td width="62%"><img src="docs/img/hero-light.webp" alt="按项目分组的侧栏、Collie 的派活设置与 worker 回报"><br><sub><b>和 Collie 对话</b>，按项目找会话，在输入框配置派活并查看 worker 回报。</sub></td>
<td width="19%"><img src="docs/img/phone-list.webp" alt="手机列表里的待确认会话"><br><sub><b>手机列表</b>，从「需要你」找到待确认的会话，也可按电脑和 Agent 筛选。</sub></td>
<td width="19%"><img src="docs/img/phone-ask.webp" alt="手机上的决策卡片"><br><sub><b>决策卡片</b>，查看待执行的命令，点选一项即可回复。</sub></td>
</tr>
<tr>
<td colspan="3"><img src="docs/img/agent.webp" alt="Codex 对话中的模型、上下文用量和工具步骤"><br><sub><b>Agent 对话</b>，查看 Codex 的模型、思考强度、上下文用量和工具步骤。</sub></td>
</tr>
</table>

更多截图可查看 [会话菜单](docs/img/hero-dark.webp)、[设备监控](docs/img/devices.webp)、[屏幕视图](docs/img/screen.webp) 和 [自动化与记忆](docs/img/memory.webp)。

在对话正文里划选文字，可以复制或「引用到输入框」。支持连续引用多处文字、逐条填写意见，也能和文件划词及整条消息回复一起发送。引用和意见随会话草稿保存；手机长按正文选字，长按消息空白处仍可引用整条。

## 安装

在一台常开的 macOS 或 Linux 电脑上运行 hub，其他电脑通过 `collie node` 加入。手机、平板和浏览器访问 hub。node 主动发起出站连接，断线后自动重连，可在 NAT 后使用。

安装脚本下载 Collie 二进制，发布附带校验和时会验证下载，默认装到 `~/.local/bin/collie`。安装 hub 或 node 时，脚本会尝试安装并启动 herdr、为电脑上已安装的 Agent 补上集成，并注册后台服务（macOS 用 launchd，Linux 用 `systemd --user`）。

### 1. 启动 hub

```bash
curl -fsSL https://collie.taoai.site/install.sh | sh -s -- hub
```

用浏览器打开安装脚本给出的地址，首次登录可使用 hub 上 `~/.collie/token` 中的访问令牌。若要指定二维码和配对命令使用的地址，在安装命令末尾加 `--url` 和实际 URL。

### 2. 连接手机

在 hub 上运行 `collie pair`，或者用已登录的浏览器打开「设备 → 连接」生成二维码。用手机扫码，也可以在登录页输入 8 位配对码。配对码 10 分钟内有效，可使用一次。连接后可以把 Collie 添加到主屏幕。

### 3. 加入其他电脑

在「设备 → 连接」点击「生成连接命令」，把安装命令复制到要加入的电脑上执行。命令形如：

```bash
curl -fsSL https://collie.taoai.site/install.sh | sh -s -- node --hub http://192.168.1.20:7788 --code YOUR_CODE
```

要加入的电脑已安装 Collie 时，也可以在 hub 上运行 `collie pair --computer`，然后在那台电脑执行打印出的 `collie node` 命令。

通过安装脚本配对后，node 会保存连接信息并作为后台服务运行。每台通过配对加入的设备都有自己的访问令牌，可在「设备」页单独移除。跨网络连接时请通过 VPN、Tailscale 或 HTTPS 反向代理访问 hub。

### 4. 安装桌面应用（可选）

加入 hub 的电脑默认也在 `http://127.0.0.1:17788` 提供同一个界面。用 Chrome 打开并登录，再用浏览器的「安装 Collie」入口即可把它装成独立应用。

### 更新

在「设备 → 电脑」展开目标电脑的「详情」，有新版时可点「更新到 vX」。也可以在对应电脑上重跑安装命令。node 更新时只需传 `node`，无需重新配对。hub 如果用过 `--url` 等参数，更新时继续带上。

只安装命令，可运行 `curl -fsSL https://collie.taoai.site/install.sh | sh`。可用 `COLLIE_VERSION` 指定版本，用 `COLLIE_BIN_DIR` 指定安装目录。

### 连接多个 hub

在当前 hub 的「设备 → 连接 → 其他 hub」粘贴另一台 hub 的手机配对链接。另一台 hub 的会话会并入侧栏，并标出来源。浏览器需要能访问每台 hub，每台 hub 的 Collie 调度本 hub 连接的电脑。HTTPS 页面需要使用 HTTPS 地址访问其他 hub。

## 自动化

- 在「自动化 → 事件」查看进入 Collie 的所有事件和线程，在「定时」设置定时任务，在「设置」中配置 Collie 和默认派活选项。保存 Collie 自己的启动设置后，点「重启 Collie」或聊天里的「重启后生效」。空闲会话会先整理记忆，换电脑时会先同步旧电脑的记忆。
- **扩展**：在「自动化 → 接入」打开飞书扩展（以你本人的身份收发），扫码登录。它们的会话出现在「自动化 → 收件箱」。你本人发的、以触发词（默认 `/ai`，可改）开头的消息，在任何会话都会交给 Collie 或这个会话的专属 agent；会话开关只管别人的消息，回复带上尾标（可用 `{agent}`、`{model}`、`{elapsed}` 等变量）发回原会话。定时任务可以把结果发到打开的会话。规范见 [extensions/README.md](extensions/README.md)。
- 在「自动化 → 记忆」查看 Collie 记下的偏好、项目笔记和任务，或让 Collie 回顾最近的对话来整理记忆。
- 在「自动化 → 接入」复制 GitHub、飞书或通用 Webhook 地址。GitHub 的 Content type 选 `application/json`。通用事件向对应地址发送 JSON，可包含 `text`、`thread`、`from` 和 `id`，也可用 `X-Idempotency-Key` 去重。
- 终端里用 `collie say` 给 Collie 发消息，用 `collie timer ls` 查看定时任务。正文含反引号或 `$` 时，用单引号 heredoc，避免用双引号包裹正文。

  ```sh
  collie say <<'EOF'
  帮我检查 `go test ./...` 的结果。
  EOF
  ```

## 扩展市场

扩展市场把 GitHub 仓库里发布的扩展列在 Collie 中，供你浏览、安装和更新。Collie 默认添加公开市场 [TaoSama/collie-extensions](https://github.com/TaoSama/collie-extensions)，使用 `main` 分支，无需 Token。

1. 打开「自动化 → 接入 → 扩展市场」，找到需要的扩展，点「安装」。
2. 回到「接入」，打开已安装的扩展，按它的说明完成配置或登录。市场发布新版后，可以在市场页点「刷新」查看更新。

在市场卡片上点「停用」可以暂停读取该源和从该源安装或更新，之后可重新启用。点「移除」会从列表删除该源，后续升级也会记住这个选择。已安装的扩展可以继续使用。

### 添加自己的市场

如果要发布只供自己或团队使用的扩展，可以创建一个私有 GitHub 仓库。仓库根目录放 `collie-marketplace.json` 索引，各扩展可以放在 `extensions/<id>/`，每个扩展包都带 `collie-extension.json` 清单。索引示例、目录结构和 Release 包格式见 [自建扩展市场](https://github.com/TaoSama/collie-extensions/blob/main/README.md#自建扩展市场)。

在「自动化 → 接入 → 扩展市场」找到「添加市场」，填仓库的 `owner/name` 和分支或标签（留空使用仓库默认分支）。在 GitHub 创建细粒度个人访问 Token，授权范围只选这个私有仓库，仓库权限给 `Contents: Read-only`。将它填入 Token 栏后，点「添加或更新」。Token 保存在 hub，运行扩展的其他电脑无需配置它。

本地构建、验证和维护说明见 [CLAUDE.md](CLAUDE.md)。
