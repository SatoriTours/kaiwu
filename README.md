# 开悟 · kaiwu

**从想法到作品，在创造中更新认知。**

开悟是一个本地优先的个人 AI 开发工作台。用专题看板组织任务，在独立对话中与 Agent 协作，跟踪开发进展、查看实际效果，再决定是否确认和合并。

[快速开始](#快速开始) · [使用说明](apps/web/README.md) · [路线图](docs/roadmap.md) · [反馈问题](https://github.com/SatoriTours/kaiwu/issues)

## 界面预览

![开悟桌面工作台：专题看板、独立任务对话与成果确认](docs/images/workbench-desktop.png)

<details>
<summary>查看手机界面</summary>
<br>
<img src="docs/images/workbench-mobile.png" width="320" alt="开悟手机界面：任务进展、成果确认与聊天">
</details>

<sub>当前 Web 界面的演示截图，使用合成项目和对话，不包含真实用户数据。</sub>

## 核心功能

- **按专题组织任务**：功能分组与执行状态独立，进展一目了然。
- **一任务一上下文**：项目与任务分别绑定独立 pi 会话，历史和草稿互不混淆。
- **隔离开发**：任务在独立 Git worktree 中执行，中断后按新的发送意图接回原会话。
- **看结果再确认**：查看进展、工具记录、错误原因及受控网页预览，不把模型回复结束当作验收通过。
- **保留你的控制权**：模型可在全局设置配置，也可沿用服务器 pi；审核后显式选择本地合并或合并并推送，不自动上传，也不把 Git 成功当作 CI／部署通过。

## 开发版与客户端

[滚动开发版](https://github.com/SatoriTours/kaiwu/releases/tag/dev)提供 Android APK 和内嵌 Web 的 Linux x64 服务器。每次成功发布都会更新同一个预发布。核对版本时请以发布说明中的提交号为准。

- [Android 使用说明](apps/android/README.md)涵盖连接、任务对话和更新。开发版与正式版独立安装。
- [构建和部署说明](docs/development/local-deployment.md)介绍如何核对 GitHub Actions 运行、选择产物及验证服务。正式版由 `vX.Y.Z` 标签触发。
- 工作台代用户项目自动提交和推送的功能仍默认关闭。项目自身发布不会启用这项功能。

## 本地开发进展

### 工作台 V3（2026-12-02，已部署）

现行设计稿收尾已通过本地独立功能及视觉验收：子 Agent 只读详情、多轮历史与聊天成果决策卡、自动交付设置及其只读保护。普通问答不顶替开发成果，确认与合并仍需显式审核；没有启用自动交付。[逐页覆盖及验收范围](docs/development/web-workbench-v3-design-coverage.md)。

轻量看板、桌面停靠聊天及窄屏全屏聊天已实现并通过独立功能与视觉验收；模型和合并弹窗的跨断点切换已定向复验。2026-12-02，修订 `dbb5383` 已部署至 `192.168.2.91:7331`。该修订的本地全量门禁通过（含 115 项浏览器用例）；本次部署未调用真实模型，也不是 GitHub Actions 验证。[设计稿](docs/design/workbench-refinement-v3.md) · [实施与验收](docs/superpowers/plans/2026-11-29-workbench-refinement-v3.md)

### 当前状态（2026-11-21 复核）

以下条目保留各批实现与验收时的原始记录，本节只校正与 Git、部署事实直接冲突的状态；阶段顺序见[路线图](docs/roadmap.md)。

- **本地全量门禁通过**：main 提交 `dd3137c` 的干净归档全量门禁含 `go vet ./...`、`go test ./... -count=1`、`npm ci`、前端单元测试、前端构建，以及旧交互、V2 交互、主流程两组、主题与抽屉、创建任务、项目工具、版本套件全部浏览器套件。
- **已提交**：`dd3137c` 在 main；托管项目 A/B、pi 连接设置 V2 与子 Agent 只读概览已随 `7fad880` 进入 main，相关条目此前的“未提交”记录已过期。提交不等于实际入口的专项验收通过。
- **实际部署**：2026-11-21 经获准的登录入口在 `http://192.168.2.91:7331` 核实运行修订为 `dd3137c`（builtAt 2026-11-15T00:32:31Z），与部署记录的 00:38:56Z 成功一致；前端资源 `assets/index-ChUd1pW9.js` 与 `assets/index-CWJyle6m.css` 均返回 200。运行版本此前未核实，现已有证据，但版本收口阶段仍需关键入口独立验收后才关闭。
- **真实单任务闭环（部分通过）**：2026-11-21 在临时仓库以默认模型 `minimax-cn／MiniMax-M3.1-Flash` 跑通创建任务、独立 worktree 改动、`go test` 与报告一致、结果确认、本地合并，主分支 `8eae24a`→`329636c`，任务分支与工作区保留。同一轮自动标题调用明确失败、回落为需求摘要，标题功能不算验收通过；标题流失败已细分为取消／超时／进程退出／流提前结束／流中断，只缩小排查范围，不保证下次定位。隔离协议补测（非真实模型故障验证）：真实 `/api/socket` 连接在 fake pi 屏障执行中被关闭，任务继续完成且新连接读回同一任务与会话；回复帧丢失后按同 operationId 重放，仍只有一次 prompt 与一次文件副作用。停止当前轮的 Go 后端已通过限定独立验收；Web 入口已本地实现，仅已核归属的显式 opt-in 受管任务可停止。Chromium 经真实隔离 Go／systemd／fake pi 验证停止后用新消息接回原会话／worktree；停止功能已通过本机独立功能及桌面／手机视觉验收；真实浏览器断线仍仅协议模拟覆盖，全仓／最终 SHA CI 和正式部署尚未完成。[停止设计与后端边界](docs/superpowers/specs/2026-11-22-stop-current-turn-design.md)。
- **仍未完成**：执行隔离的磁盘硬配额与 systemd 沙箱产品接线、自动交付安全门禁未闭合。自动交付目前只由部署配置剥离本进程 `KAIWU_GITHUB_*` 维持关闭，属部署策略而非运行态检查。

创建任务单框与双入口及后续优化已本地实现：完整需求经所选模型无工具总结标题（临时摘要保底）、等宽“创建／创建并开始”、下拉对齐；聊天内启动反馈、安全重试与回执丢失防重复建卡。构建、默认前端、Go五包race及14项创建＋19项分组旧浏览器路径有通过证据；独立功能／安全／视觉限定验收通过，重启pending标题状态Minor已红绿修正并窄复验。用户已授权提交交付，按干净归档全量门禁更新既有7331入口；实际运行修订号为准，真实模型质量与额度调用未测试。[范围与证据](docs/development/web-task-create-verification.md)。

手机专题列头已按获批方案接入本地代码：取消重复标题／整行灰框，专题切换并入列头，＋任务常驻，新建专题进入菜单；保留列背景、待处理计数和原删除确认。构建、默认108项前端及新增6项＋相关23项浏览器路径自测通过（限流用例按隔离fixture补验），独立功能／视觉验收通过，1项列头缩屏焦点Minor已修并复验关闭；用户已要求提交代码，按干净归档全量门禁交付，运行版本以实际入口修订号为准。[范围与证据](docs/development/web-mobile-toolbar-verification.md)。


任务卡片轻量改版已按第二轮设计接入本地代码：标题优先、编号／真实 Git 同底栏、右侧操作归组，深浅色局部样式与手机44px操作；更多菜单按视口定位，滚动／调整窗口时关闭。按最新截图反馈恢复专题列整块主题背景，卡片样式不变（定向功能／视觉独立复验通过）。默认108项前端测试／构建、新增6项卡片及13项主题／抽屉、2项相关控件回归通过；独立功能／视觉验收通过，两项小问题已修复并复验关闭；用户已要求与手机列头一并提交，按全量门禁交付，部署结果以实际入口修订号为准。[范围与证据](docs/development/web-task-card-refinement-verification.md)。


托管项目 A/B 已本地实现并通过独立限定验收：名称创建／显式失败恢复、稳定身份与旧项目兼容；文件 AI 配置继承、版本化保存、任务规则与技能正文冻结，managed 会话／HOME／TMP／worktree／附件及预览、合并路径按项目解析。新增项目菜单「AI 配置」，模板变化不追溯已有任务；未绑定提供商的服务器凭据引用在声明和启动两处拒绝。Go 全量、受影响包 race／vet、前端测试／构建、新增 5 项和旧入口 6 项浏览器通过，独立功能与桌面／手机读图通过。新建托管入口仍受生产门禁关闭，不迁移旧目录，不代表 OS 沙箱或整份计划完成；这批代码已随 `7fad880` 进入 main，实际部署以入口修订号为准。C 已完成 `.91` 预检与获准的原生 systemd 临时基座试验，CPU／内存／PID 硬限制和有限隔离断言实测通过；这不是完整 C 验收，硬磁盘限额及产品接线仍缺失，C 尚未完成，D/E 未实现。[计划与执行记录](docs/superpowers/plans/2026-11-01-managed-projects.md#执行记录2026-11-01)。[C 原生 systemd 实施子计划](docs/superpowers/plans/2026-11-01-managed-sandbox-systemd.md)通过独立设计修订检查后，已开始门禁内 Go 基础层：纯准入、固定 bridge 的 systemd 参数构造、只读 sandbox.json 校验；尚未接入 Agent／终端／预览，不代表实际执行已隔离。随后已实现 schema 5 持久运行归属、双 nonce 控制桥握手、Linux peer pidfd／SCM_RIGHTS、宿主启动事务及回执丢失只查询恢复；本轮 Go 全量／race／vet 及独立限定复验通过，认证共享超时缺口已修复。进一步已落地桥端 Prepare/一次执行、有限耐久 spool、鉴权 wire/Remote 和原 OFD 反向交接；真实本地子进程、宿主子进程骤退＋SQLite 组合，以及独立并发／故障／FD 复验限定通过。这不等于 systemd 沙箱：已新增只读 systemd ownership Inspector 和 peer 适配，本地自测及独立限定验收通过；另已实现持久 per-run key／公共 bootstrap、稳定目录的 host socket 回接及早期 hardening API；初审发现 NNP 线程边界缺口，已修为要求并验证可信 pre-exec 的 NNP 继承，修后自测与独立窄复验通过（B-I1 关闭），仅本地切片限定通过。桥侧公共 bootstrap 安全读取已通过自测与独立本地限定验收；鉴权后的 PREPARE／FD／attestation 回执及 SQLite 启动事务本地组合已通过自测与独立限定验收；BridgeRuntime 已持有跨连接 Session／租约并处理丢回执后的只查询回接，自测与独立本地生命周期验收通过；实际 unit 组合、Start/Attestor、bridge CLI 入口与完整 RPC 重接尚未接入，磁盘仍无项目硬配额证据；受控出口与生产开放门禁保留。


pi 连接设置 V2 已本地实现：全局「设置 → 模型与账号」支持 URL＋API Key、OpenAI ChatGPT／Anthropic Claude 授权入口，模型刷新、搜索多选及手动添加；编辑留空保留 Key，已有会话保留凭据快照。默认前端测试／构建、受影响 Go 四包 race／vet、5 项连接浏览器、11 项主题／控件与4项看板／模型选择回归通过，独立功能、安全及桌面／手机视觉验收通过。未进行真实账号授权／模型调用；代码已随 `7fad880` 进入 main，实际部署以入口修订号为准。[范围与验证](docs/development/web-pi-connections-verification.md)。

终端精修 A 已本地实现：终端控件并入48px全站顶栏，正文零边距、紧凑行距与实时深浅色；支持自动打开、同工作区多Shell、关闭网页后接回原ID和选择、结束确认。默认前端测试／构建、相关Go四包race及修复后16项真实Shell／文件／主题浏览器回归分组通过，独立功能及桌面／手机深浅色验收通过。用户已要求提交交付，将按干净归档全量门禁更新既有实际入口 `http://192.168.2.91:7331`，运行版本以入口修订号为准；服务重启不保证恢复Shell。[本批记录](docs/development/web-terminal-refinement-verification.md)。

网页终端已在本地改为 xterm.js＋WebGL：直接在提示符输入，支持历史／Tab 补全／Ctrl+C／清屏／颜色、窗口尺寸同步及切页接回，移除底部命令框。前端测试／构建、Go 相关两包 race、3 项真实 Shell 浏览器回归与独立功能／桌面手机视口视觉验收通过。用户已要求提交交付，将按干净归档全量门禁更新既有 7331 入口，实际版本以入口修订号为准；未做真机键盘或真实模型测试。[本批记录](docs/development/web-xterm-verification.md)。

聊天气泡间距与网页结果链接已本地优化：收紧用户消息上下留白，结果 URL 直接显示在回复下，并要求网页任务说明真实访问地址或受控预览入口。100项前端测试、构建、受影响Go两包及5项浏览器回归通过，独立功能与桌面／手机读图验收通过；用户已要求提交交付，实际版本以入口修订号为准，未做真实模型联调。[本批记录](docs/development/web-chat-spacing-links-verification.md)。

聊天状态轻提示已在本地实现：空闲 pi 断开静默，真正中断／失败归属对应轮次并以一行小字展示，可用原因按需查看；旧结果保留，送达未知不直接重试。15 项定向单元、默认前端测试／构建、Go 相关两包及 11 项隔离浏览器自测通过；独立功能与桌面／手机深浅色读图验收通过；用户已要求提交代码，交付版本以实际入口修订号为准。[本批记录](docs/development/web-chat-quiet-status-verification.md)。

子 Agent 运行概览已补齐本地只读界面：卡片与聊天入口、运行列表、任务／工具详情、分页及离线历史；新增 7 项单元、3 项真实 Go＋临时 SQLite 浏览器自测、相关 Go 两包及 race、生产构建通过。独立功能验收与四张桌面／手机原图的视觉补验通过，保留一项非阻塞徽标文案问题。这是运行记录的展示链路，真实派发桥尚未实现；“未部署到 7331”是该批当时的历史状态，代码已随后进入 main，实际入口未专项核验。[验收记录](docs/development/web-task-subagents-verification.md) · [当前台账](docs/development/web-task-subagents-ledger.md)。

C 冷灰聊天已在本地实现（深色已按“太黑”反馈提亮为石板灰，亮度调整13项回归及独立窄复验通过）：无框回复、紧凑输入、历史正文直读，任务完成移入卡片菜单并显式确认；保留浅色及720px覆盖式抽屉。独立单元、14项核心浏览器和聊天／菜单／对话框视觉验收通过；基线 `4f36acc` 已通过干净归档全量门禁（79项浏览器）并更新实际7331入口；后续HTTP被动状态／前台Open并发重挂载失效已补受控红绿回归，见[修正边界](docs/development/web-task-result-preview-verification.md#2026-10-29-被动状态回执与前台open并发)。随后受控夹具证实DOM更新而原生输入几何仍旧，SDK匹配156也会出现；测试现先独立原生悬停再点击，7项预览与43项业务、77单元、163路由自测通过，独立关键4项通过。不把少量成功当全部间歇已消除；用户已要求提交代码，按既有全量门禁／推送／实际入口核验交付，实际版本以入口修订号为准。[实现与验收边界](docs/development/web-cold-chat-verification.md)。

项目文件管理、Linux 命令行终端与聊天图片／文件附件已接入本地代码，自测与独立功能复验通过，独立视觉及图片预览修复复验通过；已随基线 `4f36acc` 推送并部署，后续实际版本以运行修订号为准；未做真实业务模型联调。[范围、限制与证据](docs/development/web-project-tools-verification.md)。

## 快速开始

需要 **Linux、Go 1.25+、Node.js 22.18+（含 npm）和 Git**。使用 AI 功能前，还需在服务器安装 pi，并确保服务的 `PATH` 能找到它。模型连接可在全局「设置 → 模型与账号」添加 URL／API Key 或支持的账号授权，也可沿用服务器 pi 的已有登录。任务所需的编译器和工具也应安装在服务器上。

```bash
git clone https://github.com/SatoriTours/kaiwu.git
cd kaiwu

npm --prefix apps/web ci
npm --prefix apps/web run build

export KAIWU_DATA_DIR="$PWD/.kaiwu"
export KAIWU_WEB_TOKEN="$(node -p 'require("node:crypto").randomBytes(32).toString("hex")')"
printf '本机访问令牌：%s\n' "$KAIWU_WEB_TOKEN"
GOTOOLCHAIN=local go -C server run ./cmd/kaiwu-server
```

打开 **http://127.0.0.1:7331**，输入上面的令牌。添加服务器项目目录、选择模型并创建任务，准备好后点击「开始开发」。端口已被占用时，先检查已有服务。

> `.kaiwu/` 保存数据库、会话等私有数据，请勿提交。远程访问请使用受信任的局域网或已有 VPN，并保留认证；Git worktree 不是系统安全沙箱。

## 开发与文档

前端使用 **Vue 3 + TypeScript + Vite**，由 **Go** 同源托管；状态保存在 **SQLite**，Go 通过 RPC 管理第三方 **pi CLI**。

```bash
npm --prefix apps/web test
GOTOOLCHAIN=local go -C server test ./...
```

- [Web 使用与配置](apps/web/README.md) · [服务端开发](server/README.md)
- [产品需求](docs/product-requirements.md) · [架构与边界](docs/architecture.md)
- [本地部署与版本核查](docs/development/local-deployment.md) · [历史开发记录](docs/development/project-history.md)

## 项目状态

聊天待处理交互 V2 已在本地实现：输入／选择／确认使用聊天内弹层，任务卡片优先显示待处理状态并可一键打开；收起保留草稿，回答后收敛为折叠记录。70 项基线单元、26 项交互／命令单元、构建及 2 项真实 Go＋fake pi 新用例自测通过；独立 8 项交互、3 项抽屉、22 项聊天回归通过，历史状态及筛选问题已修正，最终构建 2 项 V2 浏览器独立窄复验通过，功能验收通过。后续独立读图补验确认桌面及 390／360px 实现截图符合设计，原视觉阻塞已解除，本批本地限定范围验收通过。用户已要求提交代码，现按既有流水线交付，运行版本以实际入口修订号为准；未调用真实模型。[本批记录](docs/development/web-interaction-v2-verification.md)。

聊天已在本地改为右侧独立抽屉：默认收起，看板占满全宽；卡片／项目对话打开720px浮层，手机全屏，关闭不停止任务或丢草稿。57项主配置浏览器、70项单元及22项聊天回归独立通过；独立读图及浅色截图窄复验通过；用户已要求提交代码，主题与抽屉按既有流水线交付；运行版本以实际入口修订号为准。[本批验证](docs/development/web-chat-drawer-verification.md)。

Web 深色模式已在本地实现：默认跟随系统并实时切换，可手选浅色／深色，浏览器记住偏好；登录、看板、聊天、Markdown、菜单及弹窗沿用灰绿风格（其后获批的聊天抽屉布局另见上文）。7项主题浏览器、70项单元与构建自测通过，独立功能／回归／读图验收通过，首轮发现的顶栏高度回归已修复并窄复验关闭；本批已获提交代码授权，与聊天抽屉一并交付，运行版本以实际入口为准。[本批验证](docs/development/web-theme-verification.md)。

任务聊天 V5 已实现并以 `1ebcc7a` 推送 main：保留原 Kanban 与顶栏，支持左右消息、轻量结果操作、折叠历史，普通问答不替换开发结果；独立功能、22 项聊天回归及独立视觉验收通过。用户追加授权修复旧部署门禁：V5 交互断言、测试服务生命周期及真实 Git fixture 追踪已修正，47 项浏览器与150项部署脚本测试及独立复核通过。保留两项非阻塞的回归覆盖缺口，不跳过部署门禁；部署版本以实际入口为准。线上生效以实际入口完整修订号为准。[本批验证](docs/development/web-task-chat-focus-verification.md)。

登录页已按紧凑灰绿设计完成本地改版：支持令牌显示／隐藏，保留 30 天登录；10 项登录浏览器测试及独立复验通过；实际部署以入口显示的修订号为准。[本批记录](TODO.md#当前改版紧凑灰绿登录页)。

2026-10-24 的成果流程增量已在本地实现：静态网页新标签页、显式文件下载、双合并审核与每问题一条可展开回复。下载 Go 后端的 manifest 绑定修复已通过独立复验；前端 68 项单测与构建通过；登录同步及夹具容量问题修正后，正式 `cd apps/web && npm run test:chat-turn` 自动串行分片的全部 19 项 Chromium 自测通过，独立功能／质量窄复验通过，独立视觉验收仍受模型能力限制，待补授权。**用户已要求提交，收尾交付进行中；独立视觉与真实 UI 远端联调尚未完成，不将本地测试称为整体交付通过。线上生效以实际入口完整修订号为准。** [当前台账](TODO.md) · [验证范围](docs/development/web-task-result-preview-verification.md#2026-10-24-产物直达与双合并增量)。

自动交付的 C2 远程执行边界已完成一批安全修复并通过限定独立复验，含配置重验、凭据环境隔离、HTTP 传输覆盖及仓库 askpass 防护；Git／交付／凭据回归与手动调用层检查通过。I1 SSH 接线及本轮 `%` 密钥路径／最终远程 URL 收尾已独立通过，三包回归与相关 race／vet 通过。C3 实际 workflow 冻结首片已独立通过：按实际 Git 对象冻结 `.github` 定义，原 `refs/replace` 绕过已用独立机器级红绿对照关闭；定向 race／vet 通过。显式检查脚本／配置文件声明保护亦经独立验收通过，含相关 Go／Web 回归、设置保存重开及桌面／手机视觉核查；只保护已声明文件，不推断传递依赖；恢复调度屏障、push 核查与 CI 计时起点已补确定性修复；独立初验发现的多 pending push 提前放行亦已修复，相关 Go 回归／race 与独立聚焦复验通过（仅 I11 子片）；非 push 写权／意图、暂停撤销及其余 CI 门禁仍开放，worker 继续禁用；本批进入提交交付，部署状态以实际入口修订号为准。[安全裁决与范围](docs/development/web-automated-delivery-review-resolution.md)。

项目仍在开发中，当前优先打磨 **Web + pi** 的任务流程。Android 使用 Kotlin / KMP / Compose。桌面端（Windows / macOS / Linux，Nim + Leaf）仍是目标。Codex、自动多 Agent 编排和真实自动交付尚未开放。

欢迎通过 [Issues](https://github.com/SatoriTours/kaiwu/issues) 交流问题与建议。**许可证尚未确定**，公开仓库不代表已授予使用、修改或分发许可。

- 2026-11-07 本地UI增量：聊天“正在开发／回复”行直接展开／收起执行过程，去掉重复入口、外部分隔线和省略号；完成结果操作保留。前端单元／构建及11项相关浏览器通过；用户已授权提交交付，实际部署以入口修订号为准。见[聊天状态记录](docs/development/web-chat-quiet-status-verification.md)。
