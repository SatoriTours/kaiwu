# 开悟 Android

原生客户端支持登录、项目与专题切换、新建任务、开始或继续开发、任务聊天、查看进展与确认结果。项目管理、模型设置和待答表单暂时使用 Web 工作台。

## 连接

1. 在 Web 工作台添加项目，配置服务器 pi 和默认模型。
2. 输入完整的服务器地址和访问令牌。地址用 `http://内网IPv4:端口`，支持局域网、VPN 私有地址和本机回环地址。只在可信网络中使用，HTTP 不加密。客户端禁用登录重定向和代理。
3. 选择项目和专题，点击「新任务」。新建任务使用服务器配置快照，点击「开始开发」才启动开发。点击「确认结果」后需要再次确认。此操作不会合并代码或推送。

SQLite 只保存上次登录成功的地址。访问令牌只用于登录，会话 Cookie 和草稿只留在进程内。主动退出会请求服务器撤销登录。关闭或切到后台会断开实时连接，不会终止服务器任务。回到前台后重新读取完整快照。发送时断线会保留本进程内的操作标识并查询回执，客户端不会自动重发。回执始终未知时，请在 Web 核对操作记录后再决定是否重新登录。

## 构建与测试

使用 JDK 21、Android SDK Platform 36 和 Build Tools 36.0.0。最低 Android 9（API 28）。`shared` 是 Kotlin Multiplatform 模块，包含 Compose Multiplatform 看板、任务和登录界面，目前编译 Android 目标。`app` 承载网络、SQLite、更新、生命周期与系统安装接口。

在本目录执行以下命令进行本地验证。Gradle Wrapper 已固定发行包的 SHA-256。

```sh
./gradlew --no-daemon :app:testDebugUnitTest :app:assembleDebug
./gradlew --no-daemon :app:assembleRelease -Pchannel=dev -PversionName=dev.17 -PversionCode=17
```

调试 APK 在 `app/build/outputs/apk/debug/app-debug.apk`，包名追加 `.debug`。调试时可把模拟器通过 ADB reverse 映射到隔离的 Go 测试服务，客户端填写 `http://127.0.0.1:端口`。使用固定假 pi 和临时项目验证创建任务、消息、进展、确认与重连，避免接触真实仓库与付费模型。

正式交付由 GitHub Actions 构建。Gradle 产出 `app/build/outputs/apk/release/app-release-unsigned.apk`，再由发布流程对齐并签名。构建参数 `channel` 取 `dev` 或 `stable`。两个渠道分别保持签名一致，`versionCode` 在各渠道内严格递增。

| 渠道 | 包名 | Release | APK |
| --- | --- | --- | --- |
| 开发版 | cn.kaiwu.workbench.dev | dev 预发布 | kaiwu-dev.apk |
| 正式版 | cn.kaiwu.workbench | 最新 vX.Y.Z 正式版 | kaiwu.apk |

## 检查更新

在登录页或看板点击「检查更新」。客户端通过 HTTPS 读取 SatoriTours/kaiwu 对应渠道的 GitHub Release，按发布说明中的独立行 `versionCode=数字` 判断版本。用户同意后才下载，并校验 GitHub 资产的 SHA-256、包名、版本号和现有安装签名。缺少校验信息时拒绝安装。若系统要求授权，请按提示允许从开悟安装应用，返回后再点「下载并安装」。最终安装由 Android 系统确认，不支持静默安装或跨渠道覆盖。
