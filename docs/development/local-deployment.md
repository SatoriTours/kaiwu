# GitHub Actions 构建、发布与局域网部署

本文涵盖 [发布工作流](../../.github/workflows/release.yml)、部署脚本（`scripts/`）、运行版本接口
`GET /api/version` 与目标上的用户级 systemd 服务。本文不含任何真实机器名、地址、
凭据或密钥；真实目标配置只存在于被 Git 忽略的 `.kaiwu/local-deployment.conf`。

## 目标与边界

- GitHub Actions 构建并发布 Go 服务（内含 Web，Linux x64）及 Android APK。局域网内显式拉取通过验证的开发版，不向 GitHub 提供内网访问权限。
- 用户能在实际入口看到运行中的完整修订号、构建时间与最近一次部署结果；失败不冒充
  成功，未部署的开发构建明确显示 `dev`。
- 使用目标上已有的用户级 systemd（`systemctl --user`），不写系统目录、不新增
  轮询或 AI 调度、不安装全局工具、不接管其他任务的进程与端口。
- 脚本只读取显式传入的本地配置，不复制模型或 GitHub 凭据，不提交、合并或推送。

## 运行版本接口

`GET /api/version` 在现有登录 Cookie 与同源检查内返回，响应始终
`Cache-Control: no-store`：

```json
{
  "revision": "8b54309f03dd75759291be48ff3f3b766ab89b5e",
  "shortRevision": "8b54309",
  "summary": "版本可见性与部署状态",
  "builtAt": "2026-10-19T01:02:03Z",
  "deployedAt": "2026-10-19T01:03:00Z",
  "deployment": {
    "revision": "8b54309f03dd75759291be48ff3f3b766ab89b5e",
    "status": "succeeded",
    "at": "2026-10-19T01:03:00Z",
    "message": "部署成功"
  }
}
```

约定：

- `revision` 永远来自运行中的二进制（构建时用 `-ldflags -X` 注入的完整 40 位小写
  Git id）。没有注入值的开发构建为 `dev`，服务不读取 checkout 的 `HEAD` 冒充版本。
- `builtAt` 是构建时间（UTC RFC3339），与部署时间分开；无法解析时为空字符串。
- `deployedAt` 只在部署状态记录的“最近一次成功修订号”等于运行修订号时返回，否则为空。
- `deployment` 描述最近一次尝试（可能失败，修订号可与运行版本不同）。
- `deployment.status` 取值固定为 `testing`、`building`、`deploying`、`succeeded`、
  `failed`、`unknown`；`message` 是服务端根据状态给出的固定中文说明，不回显状态文件
  内容，因此不会泄露路径、命令或凭据。`failed` 的固定说明是“部署未完成，请核对当前
  版本/服务状态”，不再无条件声称“当前版本保持不变”。字段缺失、格式错误或缺少可用
  修订号和时间时一律降级为 `unknown`，不声称成功。

UI 只通过认证 HTTP 读取该接口；加载失败或字段为空时显示“版本未知”，不沿用旧的
成功结果。前端构建必须嵌入 `VITE_BUILD_REVISION`，与 `revision` 不一致时提示刷新页面；部署也强制要求产物内嵌完整候选修订号。

## 部署状态文件（只读）

目标服务数据目录（`KAIWU_DATA_DIR`，绝对路径、私有权限）下的
`deployment-status.json` 由部署脚本原子写入（0600），服务只读、有界（64 KiB）读取，
缺失或损坏按 `unknown` 处理：

```json
{
  "revision": "<最近一次成功激活的完整修订号>",
  "deployedAt": "<该次激活时间，UTC RFC3339>",
  "deployment": {
    "revision": "<本次尝试的完整修订号>",
    "status": "succeeded",
    "at": "<本次尝试时间，UTC RFC3339>"
  }
}
```

## 构建和发布

- 推送 `main` 后，工作流串行更新一个 `dev` 预发布。开发版 APK 名为 `kaiwu-dev.apk`。固定的 `dev` 标签只在首次创建，GitHub 默认生成的源码压缩包可能指向旧版本。请以发布说明和 `kaiwu-manifest.json` 的 `revision` 为准。
- 推送 `vX.Y.Z` 版本标签后，工作流检查远端提交，创建对应正式版及 `kaiwu.apk`，拒绝覆盖已有正式版。两个渠道的服务包都叫 `kaiwu-server-linux-amd64.tgz`，服务包和 APK 均附 `.sha256` 文件。
- Android 的 `versionCode` 取本工作流的运行序号。开发版名称为 `dev.<运行序号>`，正式版名称为去掉 v 的版本号。保持工作流文件名不变，迁移前核实版本序号连续性。
- Android 编译任务使用 Java 21、SDK 36 和 Build Tools 36.0.0，运行单元测试并生成未签名 APK。独立签名任务不检出源码，只给签名步骤注入对应渠道的 Actions Secrets。开发版使用 `ANDROID_DEV_KEYSTORE_BASE64` 和 `ANDROID_DEV_STORE_PASSWORD`，正式版使用 `ANDROID_RELEASE_KEYSTORE_BASE64` 和 `ANDROID_RELEASE_STORE_PASSWORD`。使用单个别名的 PKCS12，密钥密码与库密码相同。缺少任一项即阻止发布，不跨渠道借用密钥。
- Go 任务在固定提交的干净归档运行 `go vet`、`go test`、Web 安装、单元测试、构建和[九组浏览器检查](#浏览器检查与已知基线)。前端嵌入完整 SHA，扫描测试标记，Go 包嵌入同一份页面、修订号、构建时间与提交说明。
- 两端通过且签名校验成功后才发布。滚动更新先上传临时名称的全部文件，再逐一更名并更新说明，最后移除上一批资产。发布过程中会重查主分支，普通切换失败会尝试恢复旧名称。GitHub 不提供多资产原子更新，强制取消或网络中断后可能仍有临时文件、旧文件或名称缺失，重新部署前应核对清单、文件摘要和实际运行结果。

## 局域网部署

在已配置目标的机器上使用已登录的 `gh`、`jq`、`sha256sum`、`ssh` 和 `scp`。保留已有服务配置，旧版仓库钩子调用 `--hook` 会直接退出。

```bash
# 如果仍有本仓库安装的旧钩子，可移除
scripts/install-hooks.sh --uninstall

# 等待 release.yml 成功，再从局域网执行
scripts/deploy.sh
scripts/deploy.sh --status
```

1. 校验本地配置，获取部署锁。读取 `SatoriTours/kaiwu` 的开发版清单，核实本地与远端 `main`、提交、工作流路径、触发方式、运行编号、尝试次数和成功状态。
2. 按编号下载 Actions 的 `server` 产物并对照发布清单核验 SHA256。产物缺失、过期或不匹配时停止，不在本机重新构建。向目标传包，切换前再核对主分支和工作流状态。
3. 目标侧 `apply`：**先停自有服务**。`systemctl stop` 必须成功且有界；随后必须取得确定
   停止证据（`ActiveState` inactive/failed、`SubState` dead/failed、`MainPID=0`、
   `ControlPID=0`，cgroup 可读时必须无进程）。失败、超时或状态未知一律视为未停，不开始
   备份。取得证据后才用用户级 Node 内置 `node:sqlite` 备份 API（或可校验的
   `sqlite3 .backup`）把 SQLite 一致备份到私有备份目录并做完整性校验；两者都不可用时
   才在已停写的前提下整体快照 DB＋WAL＋SHM，并记录所用方法。随后记录 schema 标记
   （`PRAGMA user_version`）与文件状态，用同目录临时符号链接加 `rename` 原子切换
   `current`，再启动服务。
4. 服务就绪后通过**实际访问入口**登录并核对：HTTP 必须真实返回 200；`/api/version` 的
   完整修订号等于候选、声明 `no-store` 且类型为 JSON；页面引用的静态资源按扩展名核对
   `Content-Type`，拒绝被 SPA 回退伪装的 HTML；静态 JS 必须无条件嵌入完整候选修订号，
   与后端一致。只有全部满足才写入 `succeeded`。

失败语义：

- Actions 测试、构建或签名失败时不启动部署，现有运行记录和服务保持不变。
- 候选启动前失败（例如备份失败）：重新启动原服务，不切换。
- 候选已启动后失败：先停候选；只有确认数据库 schema（`user_version`）未变化、或数据库
  完全未写入时才切回上一个发布；否则**不自动回退**，把候选保持停止、保留失败发布目录与
  备份，标记 `failed` 并要求人工核对。任何情况下都不覆盖或回滚数据库内容。

## 本地配置

复制 `scripts/deployment.conf.example` 到 `.kaiwu/local-deployment.conf` 并替换占位符。
`.kaiwu/` 已被 Git 忽略，不要把真实地址、机器名或凭据写进仓库。支持的项目：

| 配置项 | 说明 |
| --- | --- |
| `DEPLOY_BRANCH` | 仅允许 `main` |
| `DEPLOY_SSH_HOST` / `DEPLOY_SSH_PORT` | 目标 SSH 主机与端口 |
| `DEPLOY_REMOTE_BASE` | 目标发布目录（绝对路径，存放 releases、current、备份、日志） |
| `DEPLOY_DATA_DIR` | 目标服务数据目录（绝对路径，存放 SQLite 与部署状态） |
| `DEPLOY_DB_NAME` | 服务 SQLite 文件名（默认 `workbench.db`） |
| `DEPLOY_SERVICE_NAME` | 用户级 systemd 服务名 |
| `DEPLOY_LISTEN_ADDR` | 服务监听地址（数字私网 IP 加固定端口） |
| `DEPLOY_HEALTH_URL` | 交付给用户的实际入口（`http://地址:端口`，无路径参数） |
| `DEPLOY_HEALTH_TIMEOUT` | 就绪等待秒数 |
| `DEPLOY_HTTP_CONNECT_TIMEOUT` / `DEPLOY_HTTP_MAX_TIME` | 每次 HTTP 的连接与总超时秒数 |
| `DEPLOY_LOCK_TIMEOUT` | 等待其他部署结束的秒数 |
| `DEPLOY_STOP_TIMEOUT` | 停止自有服务并取得确定停止证据的秒数（默认 20） |
| `DEPLOY_REMOTE_PATH` | 远端服务 `PATH`，留空使用用户级 pi／node 与系统默认路径 |
| `DEPLOY_REMOTE_NODE` | 远端 Node 绝对路径，留空自动查找 |

配置值不能包含空白或 shell 元字符；端口、地址、URL、路径都会被严格校验，未知配置项会
被拒绝，脚本在接触目标前终止。

## 凭据、权限与数据

- 首次部署时在目标生成随机访问令牌，只写入目标私有文件 `service.env`（0600），不进日志、
  不打包、不回传，也不复制模型或 GitHub 凭据。
- 目标发布目录、数据目录、备份目录、日志目录均为 0700，状态文件、备份与临时文件为
  0600；核对用的私有临时目录由 `mktemp -d` 加 `umask 077` 创建，成功、失败与信号终止
  （EXIT/INT/TERM）都会清理，信号路径同样不留下含 cookie 的目录。
- 用户单元的 `UnsetEnvironment` 显式取消继承的 `KAIWU_GITHUB_*` 自动交付凭据，部署不会
  意外启用未验收的交付 worker。
- 持久数据目录与发布目录分离；失败候选保留现场，数据库由服务自身管理，脚本从不写入或
  回滚数据库内容。
- 目标只使用用户级 systemd 和用户目录，不需要也无权写系统目录；只会 `stop`／`start`
  自己创建并核对归属的用户单元，不会杀进程或接管同名外来服务。

## 浏览器检查与已知基线

Actions 强制执行浏览器检查。旧配置中的浏览器开关与端口仍可读取，不改变 Actions 测试范围。门禁分为九次 Playwright 调用：原有交互、V2 交互、主流程分组一（预览／历史）、主流程分组二（其余主流程与交付等）、主题／抽屉、创建任务、日常看板、项目工具／终端，以及版本 UI（`playwright.version.config.ts`）。

日常看板单独执行 `playwright.board-workflow.config.ts` 的全部用例，不按数量截取：覆盖归档／检索／恢复及双客户端同步、跨专题待处理跳转、移动视口与键盘焦点，并验证停止结果未知时仍可恢复展示，以及断线后区分回执查询失败与写入被拒绝。它使用新启动的测试服务和隔离数据库，不继承其他套件的登录限流或驻留会话；沿用 `DEPLOY_BROWSER_PORTS` 第一个端口，仅在临时归档中替换服务监听、健康检查和测试 Origin。真实 CLI、Xvfb 等有额外环境依赖的专项仍为本地补验，不是本门禁的前提。

主流程受产品“最多 8 个驻留会话、不自动回收”的限制，
必须按既有回归记录分成两个独立服务生命周期，`scripts/deploy.sh` 已内建该分组。运行前会
把临时归档内的主流程测试端口替换为 `DEPLOY_BROWSER_PORTS` 指定的独立端口，版本套件端口
由 `DEPLOY_VERSION_BROWSER_PORT` 通过 `KAIWU_VERSION_TEST_PORT` 传入；任一端口被占用都
具名失败而不接管该进程。任一套件失败都会具名报告并阻止上传与切换。干净归档里没有
预构建页面，因此前端构建严格先于浏览器门禁；版本夹具的后端修订号与断言由
`KAIWU_VERSION_TEST_REVISION` 传入候选值，不用固定 `8b54309`。
主流程分组二失败时不随临时归档一起丢失现场：该阶段用独立的 `--output` 与
`--trace retain-on-failure` 写入私有目录
`$HOME/.local/state/agent-artifacts/kaiwu/<UTC 时间戳>-<候选 SHA>-<mktemp 后缀>/main-flow-2/`。
每次运行用 `mktemp -d` 分配独占目录，同一候选的两次运行不共享也不互相清空；阶段名只用
ASCII 与 `._-`（如 `main-flow-2`）。根目录可用 `KAIWU_BROWSER_EVIDENCE_DIR` 改到别处，但
**必须是绝对路径**：套件以归档为工作目录，相对根会落进被 trap 删除的树，故直接具名拒绝并
中止该阶段，不解析成相对当前目录。失败日志给出绝对路径、候选修订号、阶段名与诊断文件数；
只有实际存在非空 `trace.zip` 或 `error-context*.md` 才报“已保留”，仅 `.last-run.json` 或空
子目录时报“未生成可用诊断产物”。只保留 Playwright 自己写出的合成夹具产物（trace、
error-context），不复制归档、数据库、`service.env` 或真实会话；成功阶段删除本轮目录。已知的 Go 崩溃注入
用例位于自动交付路径，若出现偶发失败按实际名称报告，不用跳过或换模型绕过。

## 隔离测试

```bash
sh -n scripts/lib/common.sh scripts/remote-deploy.sh
bash -n scripts/deploy.sh scripts/install-hooks.sh scripts/tests/deploy_test.sh
bash scripts/tests/deploy_test.sh
bash scripts/tests/actions_test.sh
# 可选：真实用户 systemd 的停止证据复现（只创建自己独特名的瞬态 unit）
bash scripts/tests/stop_service_systemd_test.sh
# 必需：真实干净归档端到端流水线（真实 go/npm/chromium + 假 SSH/目标 systemd）
bash scripts/tests/archive_pipeline_test.sh
```

`actions_test.sh` 用假 gh 验证开发版和正式版、旧运行拒绝、发布失败回退、包损坏与未通过运行拒绝。

其余隔离测试将构建与远端部署组合在临时目录中，使用真实临时 Git 仓库与真实临时 SQLite 数据库，并以本地假
`ssh`／`scp`／`systemctl`／`curl`／`go`／`npm` 运行，不联网、不接触真实目标、不加载模型；
临时目录全部落在测试自己的 `TMPDIR` 下。覆盖：旧钩子不再触发构建或部署、未提交文件不进入归档、全量 Go 失败不替换当前版本、真实测试输出写入私有日志、
真实 200 与资源类型／前端 SHA 核对、SPA 回退伪装被拒绝、前端未嵌入完整 SHA 时构建阶段
失败、远端核对不可用参数绕过、SQLite 一致备份与完整性校验、schema 未变化时才回退、
schema 变化时不自动回退并保留现场、`deactivating` 过程中进程仍存活时不得继续或备份、
`systemctl stop` 非零或状态未知时失败、核对临时目录在成功／失败／信号后均无残留、目标
不可达时保留旧版本、并发部署串行、同名外来用户单元与无归属服务被拒绝、私有权限、原子
切换、浏览器必需与四套件端口可配置且不接管、配置被 Git 忽略、`install-hooks` 拒绝仓库外
共享路径／`/dev/null`／未忽略或已跟踪配置、非法配置值在接触目标前被拒绝、所有 curl 调用
都带连接与总超时。

真实 systemd 复现脚本在无用户 systemd 时报 SKIP；它只创建、停止并清理自己的瞬态 unit，
不碰任何外来服务。`archive_pipeline_test.sh` 把工作区内容复制到一个临时 Git 测试仓库并
提交（不是项目提交），用 `git archive` 生成无 `.git` 的干净归档，再以真实
go/npm/chromium 完整跑一遍流水线；假 SSH 与假目标 systemd 真实启动构建出的二进制。它
断言：归档内所有 Go 构建成功（N1）、前端构建先于浏览器门禁且页面已就绪（N2）、版本
套件收到候选修订号、构建产物无 `__MOCK_` 标记、最终打包二进制与实际入口返回的完整
SHA 等于候选而不等于夹具常量，并打印二进制与静态脚本的 sha256。HOME/XDG/TMPDIR 与
端口隔离，共享缓存只读为主，不写项目主目录、不接触真实目标或凭据。

## 未覆盖

- 本文档不代表任何真实目标已部署或已验收；真实机器信息只在原协调会话的本地说明中，
  实际部署与入口核验由原协调会话按其授权执行。
- 真实模型调用、远程交付、跨平台与新浏览器组合不在本批范围。前端必须嵌入
  `VITE_BUILD_REVISION`；缺失时构建阶段即失败，远端也强制核对，不能用参数关闭。


### 2026-10-29：工具浏览器与旧空库前提隔离

新增 `project-tools` 测试会写真实项目与会话，不能排在旧主流程的空库断言之前复用同一个服务。部署主流程第二组明确运行 existing／delivery／ui-consistency／theme／drawer，之后以独立服务运行 project-tools，再运行版本套件。各项目及历史互补筛选均保留，不删除旧空库断言、不提高产品会话上限。脚本回归新增分组命令与工具失败不上传／不切换检查。

主题与抽屉另用全新服务生命周期，不继承主流程已消耗的真实登录限流及驻留会话预算；产品认证／限流／八会话上限原样保留。主流程第二组为existing／delivery／ui-consistency；主题与抽屉、工具、版本分别执行，无用例或断言被跳过。


### 2026-11-15 浏览器门禁失败证据跨归档留存

干净归档由既有 EXIT trap 删除，主流程分组二的失败 trace 与 error-context 会随之消失。现改为该阶段直接用 `--output` 与 `--trace retain-on-failure` 写入 `<artifacts>/kaiwu/<UTC 时间戳>-<候选 SHA>-<mktemp 后缀>/main-flow-2/`（目录 0700、沿用流水线 umask 077）；每次运行 `mktemp -d` 独占目录，同一候选重复运行不会覆盖或清空旧证据，成功只删除本轮目录。证据根必须绝对，相对 `KAIWU_BROWSER_EVIDENCE_DIR` 具名拒绝（归档是工作目录）。只有非空 `trace.zip`／`error-context*.md` 才算已保留，仅 `.last-run.json` 或空目录报“未生成可用诊断产物”；失败日志打印绝对路径、候选、阶段与诊断文件数。失败仍不部署，trap 清理、端口与分组语义不变；`scripts/tests/deploy_test.sh` 覆盖留存／缺失／成功／相对根拒绝／仅 last-run／旧证据不变六类断言。

### 2026-11-07 创建任务门禁增量

单框创建、模型标题与启动反馈新增套件 `playwright.task-create.config.ts`，在部署流水线中使用独立服务生命周期执行，避免继承其他套件的登录限流与驻留会话；端口仍由既有归档端口替换逻辑处理。脚本隔离测试包含该入口的必执行断言。不调用真实业务模型。
