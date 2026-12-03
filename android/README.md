# Collie Android

Collie 的 Android 伴侣面向小米 HyperOS 3.0（Android 16，API 36）。App 首页汇总待处理事项、正在运行的任务、今天完成的任务、收件箱、电脑和定时。已看和最多三个选项的决策可在 App 内处理。会话确认与其他回复类型通过网页完成。桌面「待答信箱」和小米实时动态也可打开相应的 Collie 页面。

## 构建

使用 JDK 21、Android SDK Platform 36 和 Build Tools 36.0.0。把 SDK 地址设为 `ANDROID_HOME`，或在本目录的 `local.properties` 设置 `sdk.dir`。从本目录运行 Gradle Wrapper。

```sh
./gradlew testDebugUnitTest lintDebug assembleDevDebug assembleProdRelease
```

| 变体 | 包名 | APK 目录 |
| --- | --- | --- |
| `devDebug` | `io.github.taosama.collie.dev` | `app/build/outputs/apk/dev/debug/` |
| `prodRelease` | `io.github.taosama.collie` | `app/build/outputs/apk/prod/release/` |

Dev 与正式版可同时安装，分别配对。生成可安装的正式版时，在构建进程提供 `ANDROID_KEYSTORE_PATH`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS` 和 `ANDROID_KEY_PASSWORD`。

## 配对与日常使用

1. 在已登录的 Hub 上打开「设备」，生成用于手机或浏览器的一次性配对码。
2. 在 App 中填入 Hub 的 HTTPS 地址、配对码与设备名。App 使用 Android Keystore 保护配对凭证。
3. 长按小米桌面空白处，从小部件选择「待答信箱」。可调整长宽或添加多张，并分别选择模块、筛选和显示密度。
4. 在 App 设置中允许系统通知并启用实时动态。若使用手机提醒，可在 Collie 网页设置关闭网页推送以免重复响铃。设置底部的「运行自检」会显示通知通道和后台运行状态，并提供系统设置入口。
5. 浏览器需有同一个 Hub 的登录会话才能接续深链。可在 App 内解除配对，也可以在 Hub 的「设备」中撤销手机凭证。

任务交付直达需要支持 `#/collie?delivery=…` 的 Collie PWA。较早的版本可从 Collie 的任务面板打开交付。

App 可见时经 SSE 获取状态变化，进入后台后由 WorkManager 在联网时调度刷新。后台刷新时间由系统决定。断网时展示最近一次有效快照。已看或选方案前会核对事项是否仍可处理，快照过期时会先自动刷新。

实时动态依次显示最新待处理事项、有量化进度的工作流或持续运行的任务、普通运行任务。缓存还有活跃事项而同步滞后时显示「待同步」，同步确认三类事项均已清空后收起。

## Android CI 与发布

Android 路径的变更触发单测、lint 和 Dev APK 构建，也可从 Actions 手动运行。发布使用独立的 `android-v*` 标签，版本名来自标签，版本号采用工作流运行编号。签名 APK 发布在对应 Android 标签，Hub 安装与自更新继续读取仓库的 Latest Release。

在 GitHub 的 `android-release` 环境配置以下 secrets。

| Secret | 用途 |
| --- | --- |
| `ANDROID_KEYSTORE_BASE64` | 正式签名 keystore 的 Base64 编码 |
| `ANDROID_KEYSTORE_PASSWORD` | Keystore 密码 |
| `ANDROID_KEY_ALIAS` | 签名密钥别名 |
| `ANDROID_KEY_PASSWORD` | 签名密钥密码 |

配置完整时，发布任务验证 APK 签名并附上 `SHA256SUMS`。缺少任一签名配置时，工作流保留可核验的 `collie-android-unsigned.apk` 和校验和供下载。签名 APK 可在解压或下载后，用 `shasum -a 256 -c SHA256SUMS` 核对摘要。

## HyperOS 真机验收

评审通过后，连接 API 36 的小米真机，执行 `adb install -r app/build/outputs/apk/dev/debug/app-dev-debug.apk`。记录 ROM、Launcher 版本、桌面网格和通知权限设置。

- 添加两张待答信箱，给两张设不同模块或筛选。依次检查 4×1、4×2、4×4、2×2、2×4、1×4，覆盖浅色、深色、旋转与大字体。
- 用待你确认、会话确认、收件箱和任务交付验证 PWA 深链，覆盖浏览器已有会话与重新登录。用两个客户端重复确认同一条「已看」，另测快照过期、飞行模式及恢复联网后计数。
- 触发活跃任务与待确认，核对顶栏胶囊、点按浮卡、通知栏分卡、锁屏公开版和终态撤回。锁屏只应显示通用活动文案。用可信总量和未知总量分别核对进度样式。
- 复查熄屏待机、Doze、重启和进程回收后的同步。撤销设备凭证后，App 应回到配对，桌面旧数据和活动通知应撤回。
