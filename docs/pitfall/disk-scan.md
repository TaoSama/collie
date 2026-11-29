# 磁盘扫描

## Mac 上慢在等端点安全审核，不在文件系统

企业受管设备 装了端点安全扩展（endpoint protection），非 Apple 二进制的每次 open 和读目录都要排队，等用户态客户端放行。2026-11-29 在 sample-mac 上（Apple silicon，大型 home 目录）实测：

- 同一段 fts 遍历自己编译后要 61 秒，Apple 的 `find` 只要 7.8 秒。real 远大于 sys，时间花在等待上。
- 单个 getattrlistbulk 遍历：open 平均约 150 µs，每读一次目录约 200 µs。
- 并发 1/2/4/8/12 时整棵 home 分别用 53/21/11/7.0/9.9 秒，8 最稳。

所以在 Mac 上：

- **每个目录的 open 次数是第一成本。** 不要每批都从根把祖先目录逐级重开一遍（这一项曾占 78% 的时间）。darwin 用 `fcntl(F_GETPATH)` 比对内核记录的当前路径，对不上才逐级重开（`internal/collie/disk_scan_read_darwin.go`）。
- **吞吐靠并发数**，worker 数在 `disk_scan_read_*.go` 里按平台设置。
- **一个大根会拖住整次扫描**。之前 `~/Library/Containers` 单个 job 就跑了 19.5 秒，其余 job 7 秒就扫完了。有空闲槽时把子目录 fork 出去，父目录读完自己的列表后再 join（`internal/collie/disk_scan_fork.go`）。helper 定期发布部分合计，父目录在等待 join 时继续采样，所以进度和截止时的回退快照都包含还没 join 的子树。
- **描述符按 walker 数 × 目录深度增长。** launchd 给的软限制是 256、硬限制不限。Go 运行时在启动时会把软限制提到 `kern.maxfilesperproc`（sample-mac 上为 184320，已实测），不需要自己再调。如果硬限制本身很低，`diskScanSlots` 按限制减少 walker 数。open 返回 EMFILE 时停止 fork，先 join 当前目录的 fork 再重试。
- 用 getattrlistbulk 一次取回名字和分配大小，就不用逐个文件 stat。压缩文件、dataless 占位文件和 firmlink 仍走 fstatat，结果与 stat 一致（`internal/collie/disk_bulk_darwin.go`）。
- dataless 目录（被 iCloud 或其他文件提供者移出的目录）不要打开：读它的目录项会让提供者把内容下载回来。

自己写的基准跑出来的数字，与 collie node（launchd 拉起）的实际表现可能差好几倍。比较前后版本时，要在同一台机器、同一种启动方式下对比。

## 隐私授权弹窗会让读取一直卡住

launchd 拉起的 collie 第一次读到受 TCC 保护的目录（Desktop、Documents、Downloads、Pictures、Music、Movies、iCloud Drive、照片、其他 App 的容器）时，macOS 会弹授权框，open 要等人点完才返回，可能卡上几分钟。2026-11-29 上线 v2026.1129.43 后，扫描第一次走到这些目录，sample-mac 上 node 卡住，后续扫描都返回「正在扫描」。终端里的进程沿用终端的权限，测不出这个问题。

- 心跳判卡死：job 和 fork 各在自己的 goroutine 里跑，每处理一条和每次采样都发心跳。超过 `diskStallLimit`（10 秒）没进展就放弃这棵子树，已扫到的部分合计保留，扫描照常结束，并打一行 log。walker 会记下自己正在处理的目录，只把真正卡住的那个目录记为无法读取，记进 `diskStalledPaths`。系统调用返回之前，后续扫描都跳过这个目录，不会把整个 `~/Library` 跳掉。截止之后才放弃的（阈值 1 秒）不算无法读取。代码在 `internal/collie/disk_scan_stall.go`。
- 放弃时把 walker 的槽位还给本次扫描，卡住的 walker 不占并发。
- 只有当前还卡着的目录才延后：所在的根在之后的扫描里排到最后。被放弃的 walker 返回（通常是人点了授权）后就移除记录，按常规顺序扫，避免 Documents 每次都被排到扫描时限之后。记录只在内存里。
- iCloud Drive（`Library/Mobile Documents`）、`Library/CloudStorage`、`Library/Group Containers` 和照片容器在 Mac 上作为独立的根（`internal/collie/disk_scan_read_darwin.go`）。`Library/Containers` 本来就是独立的根。
- 被放弃的 walker 可能活得比扫描还久，所以 job 和 fork 各自 dup 一份根目录描述符，不会用到扫描已经关掉的那份。

## 扫描和请求时限

目录扫描最多 120 秒，hub 等 node 流最多 130 秒，浏览器等整个请求最多 140 秒。后两层留出的时间用于建立连接、保存结果和传输最终帧。扫描期间每 750 毫秒采样，浏览器用样本里的已用时间更新进度条。
