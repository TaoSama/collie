# 磁盘扫描

## Mac 上慢在等端点安全审核，不在文件系统

公司 Mac 装了端点安全扩展（Defender、SentinelOne），非 Apple 二进制的每次 open 和读目录都要排队，等用户态客户端放行。2026-11-29 在 macpro 上（M4 Pro，home 约 105 万文件、14.4 万目录）实测：

- 同一段 fts 遍历自己编译后要 61 秒，Apple 的 `find` 只要 7.8 秒。real 远大于 sys，时间花在等待上。
- 单个 getattrlistbulk 遍历：open 平均约 150 µs，每读一次目录约 200 µs。
- 并发 1/2/4/8/12 时整棵 home 分别用 53/21/11/7.0/9.9 秒，8 最稳。

所以在 Mac 上：

- **每个目录的 open 次数是第一成本。** 不要每批都从根把祖先目录逐级重开一遍（这一项曾占 78% 的时间）。darwin 用 `fcntl(F_GETPATH)` 比对内核记录的当前路径，对不上才逐级重开（`internal/collie/disk_scan_read_darwin.go`）。
- **吞吐靠并发数**，worker 数在 `disk_scan_read_*.go` 里按平台设置。
- **一个大根会拖住整次扫描**。之前 `~/Library/Containers` 单个 job 就跑了 19.5 秒，其余 job 7 秒就扫完了。有空闲槽时把子目录 fork 出去，父目录读完自己的列表后再 join（`internal/collie/disk_scan_fork.go`）。helper 定期发布部分合计，父目录在等待 join 时继续采样，所以进度和截止时的回退快照都包含还没 join 的子树。
- **描述符按 walker 数 × 目录深度增长。** launchd 给的软限制是 256、硬限制不限。Go 运行时在启动时会把软限制提到 `kern.maxfilesperproc`（macpro 上为 184320，已实测），不需要自己再调。如果硬限制本身很低，`diskScanSlots` 按限制减少 walker 数。open 返回 EMFILE 时停止 fork，先 join 当前目录的 fork 再重试。慢 open 的 helper 遇到 EMFILE 时也停止 fork，等拿到槽位（说明有 walker 扫完、还回了描述符）后从根重开一次。
- 用 getattrlistbulk 一次取回名字和分配大小，就不用逐个文件 stat。压缩文件、dataless 占位文件和 firmlink 仍走 fstatat，结果与 stat 一致（`internal/collie/disk_bulk_darwin.go`）。
- dataless 目录（被 iCloud 或其他文件提供者移出的目录）不要打开：读它的目录项会让提供者把内容下载回来。

自己写的基准跑出来的数字，与 collie node（launchd 拉起）的实际表现可能差好几倍。比较前后版本时，要在同一台机器、同一种启动方式下对比。

## 隐私授权弹窗会让读取一直卡住

launchd 拉起的 collie 第一次读到受 TCC 保护的目录（Desktop、Documents、Downloads、Pictures、Music、Movies、iCloud Drive、照片、其他 App 的容器）时，macOS 会弹授权框，open 要等人点完才返回，可能卡上几分钟。2026-11-29 上线 v2026.1129.43 后，扫描第一次走到这些目录，macpro 上 node 卡住，后续扫描都返回「正在扫描」。终端里的进程沿用终端的权限，测不出这个问题。

- 心跳判卡死：job 和 fork 各在自己的 goroutine 里跑，每处理一条和每次采样都发心跳。超过 `diskStallLimit`（10 秒）没进展就放弃这棵子树，已扫到的部分合计保留，扫描照常结束，并打一行 log。walker 会记下自己正在处理的目录，只把真正卡住的那个目录记为无法读取，记进 `diskStalledPaths`。系统调用返回之前，后续扫描都跳过这个目录，不会把整个 `~/Library` 跳掉。截止之后才放弃的（阈值 1 秒）不算无法读取。代码在 `internal/collie/disk_scan_stall.go`。
- 放弃时把 walker 的槽位还给本次扫描，卡住的 walker 不占并发。
- 只有当前还卡着的目录才延后：所在的根在之后的扫描里排到最后。被放弃的 walker 返回（通常是人点了授权）后就移除记录，按常规顺序扫，避免 Documents 每次都被排到扫描时限之后。记录只在内存里。
- iCloud Drive（`Library/Mobile Documents`）、`Library/CloudStorage`、`Library/Group Containers` 和照片容器在 Mac 上作为独立的根（`internal/collie/disk_scan_read_darwin.go`）。`Library/Containers` 本来就是独立的根。
- 被放弃的 walker 可能活得比扫描还久，所以 job 和 fork 各自 dup 一份根目录描述符，不会用到扫描已经关掉的那份。

## 受保护目录多了，等待会排队吃光时限

2026-11-30 macpro 上 v2026.1130.8 扫满 120 秒只读到 72 万文件。本机复现（同一棵 home，未授权）：130 多个 open 各等 5–6 秒才返回（多为 EINTR，少数 EPERM）。`Library/Containers/*/Data` 有 61 个，`Library/Group Containers/*` 有 24 个，另有 Desktop、Documents、Downloads、Movies、Music、`.Trash`、`Library/Safari` 等。正常的目录 open 都在 1 毫秒以内，两类延迟分得很开。累计约 730 秒的等待排在 8 个槽位后面，还有一部分排在父目录逐个列子项之后。node 上弹窗没人点时，每个要等 10 秒才被放弃。

- open 超过 `diskOpenWait`（20 毫秒）还没返回，walker 就不再等：子目录交给一个不占槽位的 fork，open 返回后再拿槽位扫；job 根目录等待期间把槽位还回去（`internal/collie/disk_scan_open.go`）。job goroutine 数是槽位的 4 倍，几个 job 都在等也不会把调度堵住。这类 helper 从 fork 到扫完，总数不超过 `diskPendingOpens`（1024），也不超过剩余描述符的四分之一。macpro 上同时等待的超过 400 个，上限设成 256 时整次扫描多花 5 秒。
- 只在 macOS 上这样开目录（`openDiskChildWithin`，`internal/collie/disk_scan_read_darwin.go`）。每次 open 多一次 dup、一个 goroutine 和一个计时器，在 Linux 上慢 8%–18%（devbox 实测），而 Linux 没有这种等待，所以直接同步 open。
- 内联扫完的目录如果还有 fork 没结束，就整体交给 helper 去 join（`detach`，`internal/collie/disk_scan_fork.go`），父目录接着列兄弟项。否则每个容器都要等它的 `Data` 返回。
- 修复后同机同树：11.2 秒扫完 75.1 万文件，修复前 120 秒超时、69.6 万文件。不涉及受保护目录的 `~/Workspaces`（15 万文件）前后都在 1.2 秒左右。
- 系统 `du` 不快：同机单个 `du -x -k -s ~/Workspaces` 要 4.3 秒，按子目录 8 路并发是 1.24 秒，和扫描器持平；`du` 也会逐个等受保护目录，`~/Library/Caches` 要 100 秒，扫描器只要 5.8 秒。
- 探针要注意：不要用 `os.NewFile` 包装借来的描述符取路径。被 GC 回收时 finalizer 会关掉它，扫描随后报大量 EBADF，看起来像丢了整棵子树。

## 扫描和请求时限

目录扫描最多 120 秒，hub 等 node 流最多 130 秒，浏览器等整个请求最多 140 秒。后两层留出的时间用于建立连接、保存结果和传输最终帧。扫描期间每 750 毫秒采样，浏览器用样本里的已用时间更新进度条。
