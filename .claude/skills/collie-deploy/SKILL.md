---
name: collie-deploy
description: |
  把已推送到 origin/main 的 Collie 部署上线：构建并发布 Release，原子替换 hub 二进制后单次重启，再经 hub 逐台升级全部 node，最后核对线上版本、静态文件和 Router。
  用户说“部署”“上线”“发版”“升级 hub / node”“把 main 推到线上”“让所有电脑跑最新版”，或改动合并后需要让线上生效时，都用这个技能，即使只提到其中一步（只升 hub、只升某台 node、只做线上核对）。
  纯文档、skill 或 docs/ 站点的改动不需要部署，不用触发。
---

# Collie 部署上线（hub + 全部 node）

从仓库根目录的 `CLAUDE.local.md` 准备本次部署所需的配置。该文件受 Git 忽略，新 clone 和临时构建目录中通常没有。worktree 中可查看主工作区的本地配置。当前执行机缺少配置时，从有权访问的配置来源准备所需字段。

| 变量或配置 | 用途 |
| --- | --- |
| `URL` | hub 的公网访问地址 |
| `HUB_HOST`、`HUB_PORT`、`HUB_USER` | hub 的 SSH 地址、端口和登录用户 |
| `HUB_VAULT`、`HUB_ITEM` | 保存 SSH 字段的 1Password 保险库和条目 |
| `HUB_ADDR`、`HUB_ARGS` | hub 本机监听地址及当前部署需要的启动参数 |
| `COLLIE_DARWIN_CODESIGN_OP_VAULT`、`COLLIE_DARWIN_CODESIGN_OP_ITEM` | 保存 macOS 代码签名 `.p12` 与口令的 1Password 保险库和条目（也可改用 `COLLIE_DARWIN_CODESIGN_P12` 和 `COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE`） |
| node 清单、执行机和目标 node 的网络配置 | 升级目标、Git 与 GitHub Release 的访问方式 |

公开示例使用变量和占位符。实际主机、账号、代理地址和凭证留在本地配置或授权的凭证存储中。以下命令用 Bash 执行。用 `${TARGET}:web/…` 引用 Git 对象，避免 shell 把冒号后的内容解释成变量修饰符。

## 0. 前提

- **只部署 `origin/main` 上已推送的提交**。`git fetch origin && TARGET=$(git rev-parse origin/main)`，本地未推送、未合并的改动不上线。
- **同一时间只有一个 agent 部署**。多人同时改代码时，由一个 agent 在大家都推完后统一部署一次。并发部署会反复重启 hub。开始前先查两处：
  - `collie list` 看有没有别的 worker 正在部署；
  - `gh release list --repo TaoSama/duomu --limit 3` 看最近有没有新发的版本。

  有人在部署，或者刚发了版但线上还没升完，就由发版的人部署到底，你不要再发版或切换 hub。等它完成后，只做第 4 步的核对。你的提交如果不在它发的版本里，就告诉它（`collie send`），或在报告里写明还需要再部署一次。
- 只改了 `docs/`、`.claude/`、`*.md` 的提交不需要部署。
- **发版前核对开发节点上的 worker**。按第 2 步的认证方式读取 `GET /api/super`，用 `.workers[].machine` 对照本地配置里的开发节点，必要时在节点上用 `herdr agent list` 复核。还有 worker 在跑或状态无法确认时，先告知相关人员再发版。

## 1. 构建与发布 Release

node 的 `/api/update` 从 GitHub Release 下载二进制（`internal/collie/updates.go` 的 `selfUpdate`），所以必须先发布 Release，node 才能升级。

如果执行机用 SSH 访问 GitHub 超时，在隔离构建区按本地配置选用可用的 HTTPS 远端和网络出口。分别检查 Git 拉取、推标签和 GitHub CLI 的连通性。

在 `/tmp` 下用全新 clone 构建，不要用 worktree：

```bash
WT=/tmp/collie-deploy-$TARGET
git clone -q . "$WT" && cd "$WT"
git remote set-url origin "$(git -C "$OLDPWD" remote get-url origin)"   # release.sh 要把标签推到 GitHub
git fetch -q origin main && git checkout -q --detach "$TARGET"   # 本地 main 可能落后于 TARGET
```

- 全量测试约 100 秒，放后台跑，等它结束再看结果，不要挂在前台等超时。
- **发布 clone 必须保留完整历史**：更新说明由 `scripts/release-copy.mjs` 从上一个日期 tag 到当前提交的区间生成，浅克隆会把区间截断成只剩 tip 提交（通常是没有 feat/fix 条目的 merge 主题），发出只有安装命令的空说明。`release.sh --publish` 已内置 `git fetch --unshallow` 自愈和 `merge-base --is-ancestor` 区间守卫，失败会中止发布；不要用 `--depth` 克隆发布目录，若手工准备过浅克隆，先 `git fetch --unshallow` 再发布。
- 在非交互或含自定义 alias 的环境里，用临时空 `ZDOTDIR` 隔离用户 zsh 初始化文件。先确认 `command -v claude` 能找到 CLI。缺失时从本地配置确认可信安装目录 `CLAUDE_BIN_DIR`，只在本次检查中加入 `PATH`。

  ```bash
  (
    if ! command -v claude >/dev/null; then
      export PATH="${CLAUDE_BIN_DIR:?需要配置 Claude CLI 目录}:$PATH"
    fi
    command -v claude >/dev/null || exit 1
    tmp_zdot=$(mktemp -d) || exit 1
    trap 'rm -rf -- "$tmp_zdot"' EXIT
    ZDOTDIR="$tmp_zdot" sh scripts/check.sh
  )
  ```

检查通过后在 macOS 上构建并签名待发布产物（`release.sh` 会从 1Password 导入隔离临时钥匙串，给 `collie-darwin-*` 签上固定标识符和叶证书，校验 `-dvv` 与精确 DR 后删除临时钥匙串，再算 `checksums.txt`）。

```bash
# 版本号 vYYYY.MMDD.N：N 取当天已有标签的下一个
git tag -l "v$(date +%Y.%m%d).*"
V=v$(date +%Y.%m%d).1   # 按上一行结果递增

# 预先导出配置表中的 1Password 凭据变量，或本地 0600 的 .p12 与口令文件变量
COLLIE_DARWIN_CODESIGN_REQUIRED=1 sh scripts/release.sh "$V" --dry
go version -m dist/collie-linux-amd64 | grep -E 'vcs\.(revision|modified)'
for b in dist/collie-darwin-amd64 dist/collie-darwin-arm64; do
  codesign -dvv "$b" 2>&1 | grep -E '^(Identifier|Authority)='
  codesign -dr - "$b" 2>&1
done
```

- `vcs.revision` 必须等于 `$TARGET`，`vcs.modified` 必须是 `false`，`collie-darwin-amd64` 与 `collie-darwin-arm64` 的 `codesign -dvv` 与 `-dr -` 必须含固定 `Identifier`、证书 `Authority` 和锁定叶指纹的精确 DR，有一项不符或没有输出就停下。
- 不要在主工作区构建，那里可能有别人未提交的改动。也不要用 worktree 构建，Go 会把提交记错：
  - 在 `.claude/worktrees/` 下的 worktree 里，Go 认不出 worktree 的 `.git` 文件，会往上找到主仓库，把主工作区的 HEAD 记成 `vcs.revision`；
  - 放在 `/tmp` 下的 worktree 则完全不记录提交。
- 确认后运行 `sh scripts/release.sh "$V" --publish`。脚本核对当前提交、标签、四平台产物、darwin 代码签名和校验和，再推送标签并把同一批产物上传到 Release（需要 `gh` 已登录，发布阶段不再读取私钥）。
- 资产上传或 Release 创建遇到代理超时、长时间停滞、HTTP 408/5xx 或连接中断，先终止仍在运行的发布命令。写操作报错不代表服务端没生效：先读远端实际状态再动手，**沿用同一版本号恢复，不顺延版本号、不重复创建 Release**。附注标签以 `^{}` 解引用后的提交为准：

  ```bash
  git ls-remote --tags origin "refs/tags/$V" "refs/tags/$V^{}"
  gh release view "$V" --repo TaoSama/duomu --json tagName,isDraft,assets \
    --jq '{tagName, isDraft, assets: [.assets[] | {name, size, state}]}'
  # view 查不到时再用 REST 复核；两条读路径都 404，才能认定 Release 不存在
  gh api "repos/TaoSama/duomu/releases/tags/$V" \
    --jq '{id, tag_name, draft, assets: [.assets[].name]}'
  ```

  按读到的状态分支处理：

  - **已发布且资产齐全**：标签解引用等于 `$TARGET`、`isDraft=false`、六个资产（四个平台二进制、`LICENSE`、`checksums.txt`）全部 `state=uploaded`，不重发，直接做独立下载复验，通过后继续部署。
  - **草稿存在，或已发布但资产不全**：沿用当前 `$V` 续传，不要重跑 `release.sh --publish`——脚本对已存在的 Release 会再次 `gh release create` 并以 422 失败。先确认本地 `dist/` 与 `checksums.txt` 一致、`go version -m` 仍是 `vcs.revision=$TARGET` 且 `vcs.modified=false`、darwin 签名校验不变；`dist/` 已销毁就用同一 `$V` 重新 `--dry` 并完成上述核对。然后只补缺的资产（已存在且大小一致的不重传，确需替换才带 `--clobber`，替换后重新核对校验和），再取消草稿完成发布：

    ```bash
    existing=$(gh release view "$V" --repo TaoSama/duomu --json assets --jq '.assets[].name')
    missing=''
    for f in collie-darwin-amd64 collie-darwin-arm64 collie-linux-amd64 \
             collie-linux-arm64 LICENSE checksums.txt; do
      printf '%s\n' "$existing" | grep -qx "$f" || missing="$missing dist/$f"
    done
    # $missing 需要按空格分词展开为多个文件参数
    gh release upload "$V" $missing --repo TaoSama/duomu
    gh release edit "$V" --draft=false --repo TaoSama/duomu
    ```

    续传或取消草稿再遇 5xx 时，不重复创建，回到读路径核对实际状态；没到位就幂等重试同一写操作，并保存响应头中的 `X-GitHub-Request-Id`。空响应体的 500 可能是写已生效、只是响应中断，一律以读路径结果为准。
  - **确认 Release 不存在**：`view` 与 REST 都返回 404 时才允许重新创建。标签仍在且指向 `$TARGET` 就用同一 `$V` 重跑发布；标签也缺失时重跑 `release.sh "$V" --publish`，脚本会重推标签再创建。
  - **归属不清就停下**：标签解引用不是 `$TARGET`、Release 属于并发部署，或状态反复查不到时，不动任何远端对象，先核对再继续。

  发布后在全新临时目录做独立复验：`gh release download "$V"` 后 `shasum -a 256 -c checksums.txt`，四个二进制逐个 `go version -m` 核对 revision、`vcs.modified=false` 与 GOOS/GOARCH，再用 `gh release view` 断言 `isDraft=false` 且六个资产均 `state=uploaded`，并确认 `gh api repos/TaoSama/duomu/releases/latest --jq .tag_name` 等于 `$V`。

  确认故障出在代理上传、执行机又能直连 GitHub API 和资产上传入口时，可只让 `gh` 直连，Git 推标签继续走已验证的路由，下面的函数只在这个子 shell 中生效。续传分支在子 shell 里同样走 `gh release upload` / `gh release edit`；只有「确认 Release 不存在」的分支才重跑发布脚本：

    ```bash
    (
      gh() {
        env -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY \
          -u http_proxy -u https_proxy -u all_proxy gh "$@"
      }
      export -f gh
      gh api rate_limit --silent &&
        gh release upload "$V" $missing --repo TaoSama/duomu &&
        gh release edit "$V" --draft=false --repo TaoSama/duomu
    )
    ```

- **多余空草稿的清理**只在同时满足以下条件时进行：`isDraft=true`、资产列表为空、标签解引用提交与本次构建记录一致（归属明确）、`/api/version` 与 `/api/state` 中没有任何 hub 或 node 运行该版本。删除用 `gh release delete "$V" --repo TaoSama/duomu --yes`（不带 `--cleanup-tag`，保留附注标签）。删除返回 5xx 时先回读确认，可能已经生效；仍存在就退避重试。持续失败则记录 Release ID 与请求 ID 作为遗留上报，不宣称清理成功，也不顺延版本号。

## 2. 切换 hub

hub 启动横幅可能把主令牌写到标准输出。通过服务配置核对生产日志的输出方式，避免启动标准输出进入日志。例如使用 systemd 用户服务时可通过本地 drop-in 设置 `StandardOutput=null`，保留标准错误的诊断日志。用 `systemctl --user show collie-hub -p StandardOutput -p StandardError` 核对生效值。排查用状态接口，避免把历史启动日志带入会话。

**SSH** 从授权的 1Password 条目按字段读取所需值，例如 `op read "op://$HUB_VAULT/$HUB_ITEM/<字段>"`。读取前关闭命令跟踪（`set +x`）。将私钥写到 `mktemp` 创建的临时文件 `$KEY`，确认权限为 `600`，并用 `trap 'rm -f "$KEY"' EXIT` 清理。连接相关变量只用于本次操作。

如果 SSH 在 banner 交换阶段超时（`Connection timed out during banner exchange`），可重试并建立 ControlMaster 主连接，后面的 `ssh`、`scp` 都复用它，不再每次握手：

```bash
SSH_OPTS=(-i "$KEY" -o ConnectTimeout=20 -o ControlMaster=auto -o "ControlPath=/tmp/collie-hub-%C" -o ControlPersist=15m)
for i in 1 2 3 4 5; do ssh "${SSH_OPTS[@]}" -p "$HUB_PORT" -fN "$HUB_USER@$HUB_HOST" && break; sleep 5; done
hub() { ssh "${SSH_OPTS[@]}" -p "$HUB_PORT" "$HUB_USER@$HUB_HOST" "$@"; }
# api <路径> [方法]：在 hub 本机带主令牌调用 API
api() { hub "curl -s -H \"Authorization: Bearer \$(cat ~/.collie/token)\" ${2:+-X $2} 'http://$HUB_ADDR$1'"; }
```

**切换前**：

```bash
hub 'systemctl --user show collie-hub -p MainPID; ~/.local/bin/collie version; uname -m; systemctl --user cat collie-hub | grep ExecStart'
api /api/super | jq '{queued, queued_router, router: .router | {status, pane_id, machine, handover, dreaming}}'
```

- 记下 MainPID、当前版本、Router 的 `pane_id` 和 `machine`，最后核对要用。
- 等到 `queued_router == 0`、`handover` 和 `dreaming` 都不为 true、Router 不是 `working` 时再切换。这时切换不会打断 Router 正在处理的事情。
- `ExecStart` 要带齐 `HUB_ARGS`。缺了哪个（比如工作台代理用的 `-wb-domain`）就先备份 `~/.config/systemd/user/collie-hub.service`，在 `ExecStart` 末尾补上，再 `systemctl --user daemon-reload`。下面那次 restart 一并生效，不要单独多重启一次。补完 `-wb-domain` 后，`api /api/wb | jq .proxy` 应为 `true`。
- 如果 MainPID 和你开始时看到的不一样，说明有人刚部署过。先看线上版本，已经是 `$V` 或更新就不要再部署，只做第 4 步的核对。

**替换并重启**，按 `uname -m` 选 `collie-linux-amd64` 或 `collie-linux-arm64`：

```bash
scp "${SSH_OPTS[@]}" -P "$HUB_PORT" dist/collie-linux-amd64 docs/install.sh "$HUB_USER@$HUB_HOST:/tmp/"
hub 'COLLIE_BINARY=/tmp/collie-linux-amd64 COLLIE_NO_HERDR=1 COLLIE_NO_OPEN=1 sh /tmp/install.sh \
  && ~/.local/bin/collie version && systemctl --user restart collie-hub \
  && rm -f /tmp/collie-linux-amd64 /tmp/install.sh'
```

- 不带模式运行 `install.sh` 只安装二进制：先写到 `collie.new`，再 `mv` 到原位，替换是原子的，正在运行的 hub 不受影响。不要用 `install.sh hub`，它会重写 unit，然后先 `enable --now` 再 `restart`，hub 会重启两次。
- 由 systemd 用户 unit 只重启一次。用 `hub 'systemctl --user is-active collie-hub && systemctl --user show collie-hub -p MainPID'` 确认返回 `active`，且新 MainPID 非零并与切换前不同。然后轮询 `/api/state` 直到 `ok: true`，用 `/api/version` 确认 `version` 为 `$V`，用 `/api/super` 确认 Router 的 `pane_id` 与切换前一致且 `alive: true`。
- 重启期间所有 pane 会短暂显示 exited，随后恢复，这是正常现象。

## 3. 逐台升级 node

hub 启动时会查一次最新 Release，先确认它已经知道 `$V`：

```bash
api /api/version     # latest 应为 $V，outdated 列出待升级的电脑
api /api/state | jq '.machines[] | {id, name, version, online, local}'
```

对每台 `local == false` 的电脑**一台一台**升级，等前一台确认后再升下一台。Router 所在的电脑（第 2 步记下的 `machine`）放到最后：

```bash
api '/api/update?machine=<id>' POST   # 期望 {"ok":true,"from":…,"version":"$V"}
```

- 升级后进程原地 exec 成新版本，herdr 和里面的 agent 继续运行。轮询 `/api/state`，直到这台 `online == true` 且 `version == $V`。
- 返回 `EOF` 或空响应不一定是失败：node 可能已经升好并 exec，只是没来得及回话。先等它重新上线，看 `/api/state` 里这台的 `version`，已经是 `$V` 就算完成，不要再发一次升级。
- **Linux node 升级禁止用 `systemctl restart/stop collie-node`（含 `--user`），也不要跑 `install.sh node`**。安装器的 node 模式会停启服务。旧 unit 若仍是 `KillMode=control-group`，停服务会连同同一 cgroup 里的 herdr 和 worker 一起结束。
- node 自更新超时或失败时，先看 `/api/state`，确认是否已经切换。确认未切换且现有 node 进程能访问 GitHub 时，再用 `/api/update` 重试原地 exec。返回 409 时等正在进行的升级结束，再查状态。
- 自更新仍失败或返回 400（源码编译的 `dev` 版本）时，确认自更新已结束，再手装二进制。下载或传入 `$V` 中匹配目标平台的二进制，核对它的 SHA-256 与同一 Release 的 `checksums.txt` 一致，并执行候选文件的 `version` 确认版本。在 node 当前二进制的实际路径旁写入临时可执行文件，再用 `mv` 原子替换。手装只更新磁盘文件，运行中的 node 仍是旧版本。只有 `/api/state` 显示该 node 在线且版本为 `$V` 才算完成，否则报告待切换。
- 旧版本自更新后可能留下僵尸子进程（`docs/pitfall/child-processes.md`）。在那台电脑上看 `ps -o pid,ppid,stat,comm -A | awk '$3 ~ /Z/'`。父进程是 collie 时，记录 PID 和 PPID，等下一次可用的原地自更新由新版本的 `reapInherited` 回收。
- node 掉线后自动重连有退避，最长约 5 分钟会自己恢复。先等，不要反复重启。

## 4. 线上核对

全部满足才算部署完成：

1. **静态文件和目标提交一致**：
   ```sh
   sum() { shasum -a 256 | cut -d' ' -f1; }
   for f in app.js app.css skins.css; do
     [ "$(curl -s "$URL/$f" | sum)" = "$(git show "${TARGET}:web/$f" | sum)" ] && echo "ok $f" || echo "MISMATCH $f"
   done
   [ "$(curl -s "$URL/" | sum)" = "$(git show "${TARGET}:web/index.html" | sum)" ] && echo "ok index.html" || echo "MISMATCH index.html"
   ```
   `index.html` 要用 `/` 取，请求 `/index.html` 会被重定向。`sw.js` 由服务端生成，不参与比较。
2. **认证接口正常**：`api /api/state | jq .ok` 为 `true`。
3. **全部 node 在线且版本相同**：`.machines[]` 都是 `online: true`、`version: "$V"`（hub 自己是 `local: true`，看 `/api/version` 的 `version`），`/api/version` 的 `outdated` 为空。
4. **Router 没换**：`/api/super` 的 `router.pane_id` 和第 2 步记下的一样，`alive: true`。

核对只用只读接口。不要在生产环境新建测试会话、测试 worker 或测试设备。要在浏览器里实测页面，按 `collie-web-verify` 技能做（`.claude/skills/collie-web-verify/SKILL.md`），它规定了怎么登录、测完删哪台设备、关掉哪些测试数据。

## 5. 收尾

- `rm -rf "$WT"`，删掉私钥临时文件，`ssh "${SSH_OPTS[@]}" -p "$HUB_PORT" -O exit "$HUB_USER@$HUB_HOST"` 关掉主连接。
- 报告内容：`$V`、`$TARGET`、hub 切换前后的 PID、每台 node 的结果，以及第 4 步四项核对的结论。按节点角色和版本汇报，省略私有地址、账号、凭证及完整启动参数。
