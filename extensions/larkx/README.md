# 飞书（larkx）

以你本人的飞书身份收发消息：扫码登录飞书网页版，你的会话出现在「自动化 → 收件箱」，打开某个会话后，以触发词（默认 `/ai`）开头的消息交给 Collie 或这个会话的专属 agent，回复以你的身份发出。回复是飞书富文本：Markdown 的段落、引用、行内代码、代码块和链接照样显示，尾标是末尾的一段引用。

## 打开前要知道

- **飞书网页版接口**：底层是 [cv-cat/LarkAgentX](https://github.com/cv-cat/LarkAgentX)，用的是飞书网页版接口，飞书升级后可能失效。用哪个账号由你决定；公司账号先确认公司规定。
- **登录态是完整的网页会话**：只保存在运行它的那台电脑的 `COLLIE_HOME/ext/larkx/secrets.json`（0600），不上传 hub。扩展自己不存历史消息，`data/` 里只有依赖包、已发送记录（`sent.json`，ref 和消息 id，保留 7 天）和 hub 不可达期间暂存的待补投队列（`pending.json`，送达后清除，最长保留 24 小时）。
- **跑在哪台**：在「接入」里任选。默认是 Router 所在的电脑。
- **前提**：那台电脑有 `python3`（≥3.9，带 pip），首次启动能访问 raw.githubusercontent.com、pypi.org、files.pythonhosted.org（扩展进程继承 Collie 的代理变量）。

## 这个目录里有什么

- `collie-extension.json`：清单。`source.base` 锁定 LarkAgentX 的 commit `97ad48e`，`source.files` 只列用到的 13 个文件和 sha256，第一次打开时逐个下载并校验。上游代码一行不改，本仓库也不放它（上游没有许可证）。
- `pkg/`：适配层，随 collie 二进制打包，安装时和下载的文件放在同一个包目录（`extensions/README.md` 第 9 节）。
  - `bin/larkx`：找一个 ≥3.9 的 `python3` 启动 `adapter/main.py`。
  - `adapter/main.py`：协议和状态。只用标准库，所以 Collie 立刻能握手；依赖在后台装进 `data/deps-<锁文件 hash>/`（`deps.py`，`pip --require-hashes`）。
  - `adapter/lark.py`：调用上游的扫码登录（`QrLogin`），将推送转成 Collie 消息，经网关（`_gateway_post`、`api`）发送帖子和表情。凭据由 `connector.secrets.*` 存取。
  - `adapter/lark_ws.py`：维护 WebSocket 连接，解码并分派推送。使用上游的地址、心跳、应答（`build_ws_url`、`heartbeat_loop`、`send_ack`）和消息解码。
  - `adapter/richtext.py`：Markdown 和飞书富文本互转。
  - `adapter/history.py`、`adapter/message_view.py`：按需读取最近消息，生成正文结构和预览，以及按消息资源键读取附件。
  - `adapter/fake.py`：不联网的假飞书，测试用（`COLLIE_LARKX_FAKE=1`）。
  - `requirements.txt`：上游用到的包，带 hash 锁定（`uv pip compile requirements.in --generate-hashes --universal --python-version 3.9`）。
- `test/test_adapter.py`：适配层的测试。

## 和 Collie 怎么接

- **重启后重新登录**：用保存的凭据登录时，连不上飞书（超时、连接失败、5xx）不算凭据过期：状态显示「正在连接飞书」，按 2s、5s、15s 退避重试，之后每分钟一次，日志里不提示重新导入。只有飞书明确说会话已失效、且隔 2 秒再问一次仍这么说，才算过期、要重新扫码。websocket 取 ticket 失败时同样先再确认一次。
- **握手、登录、状态**：`initialize`、`connector.login.step`（返回要编码成二维码的文字，每 2 秒轮询一次；过期自动换新码，最多 3 次）、`connector.status`、`connector.logout`。
- **收推送**：适配层自己读 websocket 的帧（上游的循环只认未压缩的 cmd 6）：压缩过的帧（gzip、zlib）先解开；cmd 6000 只推 sid，按 sid 补拉（`improto.PullPacketsBySidsRequest`）；cmd 14004 是云文档的评论、回复和 @你（`docs.PushDocFeedRequest`），同一账号下按文档类型和文件标识聚合为一个会话。上线和重连时分别从飞书收件箱及已处理列表回扫，按通知 ID 去重。已存的 `doc:<feed id>` 链接会在确认文档对应关系后指向聚合会话。读不了的帧计数，每 10 分钟最多记一条日志。
- **折叠的会话**：在飞书里被折叠的会话（会话的 feed 卡片挂在「折叠的会话」盒子下，`parentCardId` 不为 0，网关 `feed.PullFeedCardsByIdsRequest`），消息带上 `folded: true`，收件箱不列出它。和会话信息一样缓存一小时。
- **@自己唤起**（默认开）：你本人发的消息里用飞书的 @ 真的 @ 了自己（AT 元素的 userId 是你，不是打出来的文字），也算请求，交给 Collie 时去掉这个 @。别人 @ 你不算。和触发词一样，一收到就先加「在做了」。
- **群话题各开对话**（默认开）：群里不在话题里的请求开一段新对话（回复会在它下面开出话题），之后这个话题里的请求接着这段对话；私聊照旧是一段对话。关掉后群里的请求都进同一段对话。
- **收件箱显示**：「接入」里飞书扩展有三个开关，默认都开：免打扰的会话不显示、Meego 需求同步群不显示、Meego 缺陷同步群不显示。Meego 为每个需求或缺陷建的群，群描述就是它的链接（`…/story/detail/<id>` 或 `…/issue/detail/<id>`，域名 `meego.*` 或 `project.*`），适配层据此给消息带上 `chat_tags`（`meego-story`、`meego-issue`）；群名带「[需求同步群]」「[缺陷同步群]」的也算。只认群名不够：飞书把群名截到 64 个字符，长标题的「- [缺陷同步群]」常被截掉（2026-11-26 实测 54 个 Meego 群里有 19 个这样漏掉）。还没带过标签的旧会话按群名规则隐藏。和机器人或应用的私聊（成员的 `type` 是 2，真人是 1）带 `chat_tags: ["bot"]`，收件箱的「单聊」不算它们；读未读数时也一并带上，早就有的会话也能补上。它们是 Collie 自己的设置（清单里的 `x-hide`），改了不会重启扩展。隐藏只影响列表，你本人发的触发词照常处理。
- **已读和未读**（能力 `read`）：Collie 每 30 秒问一次每个会话在飞书里的未读数（`chats.PullChatsByIdsRequest`，100 个一批，不用一小时的名字缓存），以飞书的数为准。普通会话按消息角标差值 `lastMessagePositionBadgeCount - readPositionBadgeCount` 计数，话题群（`chatMode` 3）按话题角标差值 `lastThreadPositionBadgeCount - readThreadPositionBadgeCount` 计数。飞书提供原生位置时，未读数也受最新位置与有效阅读位置的差值限制，读到最新位置后角标清零。别人 @ 你或 @所有人（AT 元素的 userId 是你或 `all`）的消息带 `at_me`；每轮未读数也带上飞书自己记的未读 @（`messages.PullUnreadAtMessageIdsRequest` 给最新 100 条消息 id，`messages.PullMessagesByIdsRequest` 查出它们的会话，查过的记住），这样卡片里的 @、扩展没在跑时来的 @ 都算。飞书提供可验证的阅读位置时，Collie 在前台只从第一条未读开始推进连续可见的消息。「读到这里」推进到选中消息。各设备共用同一进度，话题评论各自记录位置。缺少可验证边界时，保留打开会话即标为已读的兼容行为。

  开启「在 Collie 里读过的同步为飞书已读」（默认关）后，普通会话的浏览进度和「读到这里」按签名位置回写。扩展先核对签名位置对应的账号与当前扫码登录账号，再通过 `messages.PutReadMessagesRequest` 把选中的消息位置作为 `maxPosition` 写入飞书。右滑标为已读和「全部已读」仍同步到当前会话末尾，「全部已读」只处理当前列表中的会话。话题群和话题评论的已读只记在 Collie。

  如果回执缺少 `readPosition` 或回执位置早于请求位置，扩展用 `chats.PullChatsByIdsRequest` 主动查询飞书，确认已读位置已经到达或超过请求位置。按消息位置回写失败时只记日志，同一位置不会再次回写。要手动补同步，请在更后面的消息上点「读到这里」。已读到最后一条时，如果收件箱仍显示未读，可右滑标为已读或点「全部已读」补同步。如果收件箱的未读已清零，请在飞书里标为已读。
- **头像**：群用会话信息里头像的 key，拼成飞书 CDN 上 180px 的 https 地址（`s1-imfile.feishucdn.com/static-resource/v1/<key>~?image_size=180x180…`，会话信息中的普通 HTTP 地址不会使用）；私聊用对方的头像，和自己的会话用自己的（`chats.PullChatChattersRequest` 里的 `avatar.thumbnail`），一小时问一次，每轮未读数最多顺带查 10 个私聊。Lark 站点不知道 CDN，群不带头像。这些地址不需要登录态，由 hub 去取。
- **名字每轮更正**：未读数里带上每个会话现在的名字（群名；私聊按下面的规则），Collie 据此更正存下的名字，所以以前起错的名字（如「私聊（还不知道对方是谁）」）不用等新消息也会改过来。私聊的成员（名字和头像）一小时查一次，每轮最多新查 10 个私聊，其余下一轮再查。
- **私聊的名字**：私聊在飞书里没有会话名。对方发来的消息用对方的名字；你自己发的，用会话成员（`chats.PullChatChattersRequest`）找出对方；只有你一个人的是「和自己」，名字是「你的名字（我）」。都拿不到时显示「私聊」加 id 末 6 位，悬停看完整 id，不再出现「还不知道对方是谁」。已有会话下次收到消息时更新名字。
- **免打扰**：会话在飞书里设了免打扰（会话信息的 `isRemind` 为 false），消息带上 `muted: true`。Collie 的收件箱不为它提醒，未读数照常显示但用灰色。会话信息缓存一小时，所以在飞书里改了免打扰，最多一小时后跟上。
- **收消息**：websocket 推来的每条消息都用 `channel.receive` 交给 Collie，会话开关、谁能唤起和触发词在 Collie 侧判定。系统消息不交；图片和文件（20 MB 以内）下载后作为附件交过去；引用的消息在本次运行见过时带上原文。自己发出的帖子推回来时按 `cid` 认出来丢掉，不会再触发。
- **收件箱详情**：打开会话详情时按消息位置读最近 12 条（话题群 `chatMode == 3` 的会话本身没有消息位置，按 `lastVisibleThreadPosition` / `lastThreadPosition` 调 `thread.PullThreadsByPositionsRequest` 读最近话题及回复），后台缓存 30 秒，收到新推送时刷新。加载更早消息或话题时，按最近一页返回的游标向前读，保留正在看的行。未读分隔线需要原生位置及角标证明。话题列表的未读话题和评论分别显示。评论提示仅在来源同时提供已读根帖、可见回复位置和新增未读角标时出现。判据已用协议夹具验证，真实话题群的字段覆盖率待核对。普通群话题里的回复（位置为负）不在会话自己的位置里，按位置读不到，详情把扩展这次运行以来推来的话题回复按时间并进来，所以列表预览是话题回复时，点开也能看到它；运行前的话题回复不在里面。发送者和回应者共用批量资料查询 `chats.PullChatChattersByIDsRequest`，同时缓存昵称和头像一小时；缺姓名时，历史发送者回退到单人查询，回应显示人数。Hub 代取头像。表情资源、常用表情和历史可并行读取，链接预览在后台补齐。卡片、富文本、日历和附件走同一套结构化显示，系统通知随历史显示。卡片支持链接、图片、分栏、列表和折叠面板。已提供飞书请求地址和操作 ID 的回调走当前扫码账号，带确认文案的回调在提交前会弹出确认。其余操作显示「需在飞书中操作」。未开处理的会话在 hub 仍只持久化预览。
- **引用与消息回执**：回复引用用直接父消息 `parentId`，优先复用当前页的原消息，缺失的父消息按页批量查询 `messages.PullMessagesByIdsRequest`。原文属于当前会话且能读到发送者和摘要时才显示；加载了原消息后可以点击跳转。真人私聊里本人发出的消息，用 `messages.PullMessageReadStateRequest`（cmd 12）读取对方的明确回执。每次详情缓存刷新最多批量查询 48 条，含最近取过的历史消息。收到 `PushMessageReadCountNotice`（cmd 41）时刷新对应会话的详情缓存，页面沿用已有的详情刷新。超出追踪窗口的历史回执在重读该页时更新。普通群复用这一链路，从单条消息的完整名单中扣除发送者计算进度。点进度圈时按名单查姓名和头像，复用成员资料缓存。超大群、话题群和名单不完整的消息不显示进度。
- **发消息**：`channel.send`。正文和尾标分开（`footer`），排成一条 post（`PutMessageRequest` type 2）。按 ref 只发一次：发之前先记下 ref，答复里拿到消息 id 才算发出；连不上或被拒收是「失败」，其余（超时、断线、答复里没有 id）是「可能已发出」，不再重发。暂时只发文字，带图片或文件的发送直接失败。
- **在做了**：给 Collie 接下的请求加一个「OnIt」（在做了）表情回复，以你本人的身份（网关 `reactions.PutReactionRequest`，cmd 25），只加这个表情，不撤。你本人发的、以触发词开头的消息（触发词由 `channel.settings` 告知）在本地一收到就加，不等 Collie 往返（从收到推送到发出请求不到 1ms）；别人发的由 Collie 判定后用 `channel.working` 通知。每条消息只加一次。本地先加时判定和 Collie 一样严：只认你本人 10 分钟内的新消息、按 Collie 收到的同样文字判断触发词，不认自己发出的帖子；来源策略忽略飞书时一个也不加。日志里记下每次的耗时：收到推送后多久发出请求、飞书多久答复。
- **回复位置**：Router 在私聊里默认直发，指定 `--re` 时在主线引用对应消息。专属助手在私聊主线引用本轮请求，并从会话记录中核对本轮请求后再取回复。滚动升级期间，旧 node 的回复沿用原有取法，并在 Hub 记录缺少本轮核对的提示。Router 向群聊主线发送时默认直发，线程带话题根 `#root` 时回到对应话题。指定 `--re` 时按原消息所在话题回复。Router 直接回复按本轮开始计时，指定的请求在本轮中途到达时从该请求开始计时。专属助手自动回复和 Router 通过 worker 报告代发都从 Collie 收到原请求起计时。代发尾标使用报告记录的 worker 和模型。拿不到模型时显示「模型未知」。

## 收件箱的飞书操作

- 点消息下的表情可以加上或撤销自己的回应。手机长按或电脑右键打开常用表情、回复、转发、创建话题和复制。展开可看到当前账号可用的表情。表情和回应者由当前扫码账号从飞书读取，名单不齐时显示人数。
- 话题群按话题展示。可以点赞、评论、转发、订阅或发布话题，也可以查看当前列表中已订阅的话题。话题列表查询最近 12 个位置，打开话题后查询最近 50 个评论位置。
- 消息和话题在操作前会核对所属会话。转发只有收到飞书消息回执才显示成功，超时或缺少回执时提示先去目标会话核对。公开飞书接口的 token 不参与这些操作。

## 文档评论

在「自动化 → 收件箱 → 飞书」中选择「文档评论」。扫码账号接收评论、回复和提及通知。Collie 会在首次连通时从飞书的「收件箱」和「已处理」各回扫最多六页，重连各回扫最多两页。只有飞书提供对应的评论标识时，才能从通知定位到评论。非 Docx 文件保留通知和飞书入口。

要在 Collie 中查看 Docx 评论、回复和选区，先在飞书开放平台配置用户 OAuth 应用。在应用中添加 `https://<Collie 配置的公开地址>/api/inbox/lark-doc-auth` 作为重定向地址，然后在「接入 → 飞书」填写应用的 App ID 和 App Secret。在文档详情中选择「连接飞书文档授权」。Collie 通过飞书分别读取扫码账号与 OAuth 用户的企业邮箱。租户需要开通飞书企业邮箱。两端地址一致后绑定当前应用的 Open ID，任一端缺少企业邮箱时无法完成绑定。所需权限包括 `docs:document.comment:read` 和用于核对两端企业邮箱的 `contact:user.employee:readonly`。本人回复、解决或重开、读取选区正文分别使用 `docs:document.comment:create`、`docs:document.comment:update` 和 `docx:document:readonly`。`offline_access` 用于续期。用户授权和刷新令牌保存在运行扩展的电脑上，退出扫码登录时清除。

点击「读文档并起草」会把当前讨论和选区附近少量段落交给扩展所在电脑的 Claude Code，模型只返回草稿。该电脑需要安装并登录 Claude Code。切到「发给 Collie」可取消勾选不想交办的引用。飞书回复必须经预览和确认，遇到写入结果不明时请到飞书核对。

文档通知默认只记录 Collie 已读。独立开启「允许同步飞书文档通知已读」后，进入「通知」，选择并确认同步单条通知。浏览评论以及收件箱「全部已读」仅更新 Collie。解决状态独立于阅读进度。

## 测试

```sh
# 适配层：需要锁定 commit 的上游 larkx/（LARKX_UPSTREAM 指向它的上一级）和装好依赖的 Python
LARKX_UPSTREAM=/path/to/upstream python -m unittest discover extensions/larkx/test
# Collie 侧完整流程：安装（下载 + 自带文件）、握手、扫码、收消息、发送和尾标
COLLIE_LARKX_UPSTREAM=/path/to/upstream COLLIE_LARKX_DEPS=/path/to/deps go test ./internal/collie -run TestLarkxFake -count=1
```

开发实例里想不登录就看效果：`COLLIE_EXT_PASS_ENV=COLLIE_LARKX_FAKE COLLIE_LARKX_FAKE=1 collie ...`，扫码后收件箱出现两个示例会话。

## 实测

- 2026-11-27：会话里的消息位置从 0 起（`firstChatMessagePosition` 是 -1），只有一条消息的机器人私聊 `lastMessagePosition` 是 0。详情原来从位置 1 起读，这类会话读出来是空的，只显示一行预览；现在从 0 起读。

- 2026-11-27：一个群列表显示的最新消息点开看不到：那条是话题回复，位置 -3，会话主线最后一条比它早约 4 小时，详情只按主线位置读。`thread.PullThreadMessagesByPositionsRequest` 能读话题里的消息，`thread.PullThreadsByPositionsRequest` 和 `messages.PullChatMessagesRequest` 网关返回 400。

- 2026-11-26：Collie 原来自己数的未读和飞书差得多，原因有两个：Collie 只数扩展运行以后推来的消息（话题群还把话题里的回复也算上），而且从来不知道你在飞书里读过。线上 218 个会话里，飞书已读的有 89 个，Collie 认为已读的只有 4 个，两边数一致的只有 5 个。309 个会话问一轮未读数约 2.7 秒（4 批）。

- 2026-11-26：276 个群里由 Meego 建的 54 个（15 个需求、39 个缺陷）描述都是对应的 story/issue 链接，按描述全部认出；其余 222 个群没有一个被认成 Meego 群。

- Linux 开发环境验证：上游 13 个文件重新下载后 sha256 全部一致；Python 3.9 和 3.12 下适配层测试通过，`pip --require-hashes` 安装依赖约 20 秒；`TestLarkxFake` 通过。
