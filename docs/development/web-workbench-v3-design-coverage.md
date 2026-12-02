# 开悟 Web 工作台 V3 设计覆盖与实现对照

- **对应设计来源**：`docs/design/workbench-refinement-v3.md`、`docs/design/workbench-refinement-v3.html`（及配套 V3 PNG）、`docs/design/delivery-settings-v2.html`（自动交付信息结构，沿用 V3 视觉令牌）
- **基线提交**：`7685bb3`（保留前序 V3 主体与抽屉双向嵌套修复基线）
- **说明**：组件标本页与左下角评审浮标仅用于静态样稿审阅，不进入正式产品；V1/V2 已被否定的满高列框、双顶栏和聊天全屏遮罩不回退。

## 逐项覆盖表

| 设计视角 | 实际产品入口与组件 | 关键实现与等效适配（保留真实业务边界） | 本地验证证据与限制 |
| :--- | :--- | :--- | :--- |
| 桌面 48px 单顶栏、几何品牌徽标、项目菜单与视图导航 | `App.vue`（`header.top`、`.logo`、`.project-tools-nav`、`.project-chat-top`、`.pi-settings-entry`、`.settings-toggle`）、`ProjectMenu.vue`、`ThemePicker.vue`、`VersionBadge.vue`、`style.css` | 将旧“悟”字符与 `◌`/`⚙`/`⋯` Unicode 符号统一替换为 V3 几何品牌 SVG 与线性 SVG 图标；保留项目切换/新建/重命名/AI 配置/Git/交付设置、开发版本徽章、默认模型、在线状态与退出等真实入口，桌面端窄至 `1100px` 以下自动收进全局菜单。 | `v3-completion.browser.spec.ts`（2/2）、`theme.browser.spec.ts`（7/7）；实图：`board-topbar-light-1440.png`、`board-topbar-dark-1440.png`。未做 Safari / 真机实测。 |
| 手机端入口与窄屏导航（360 / 390px） | `App.vue`（`.mobile-switch`、顶栏紧凑响应）、`KanbanBoard.vue`（`.mobile-board-header`、`CustomSelect.vue`）、`style.css` | `.mobile-switch` 去除 `▦`/`◌` 原始符号，改用看板/聊天 SVG 图标与细下划线；移动端单列专题切换器合并数量与新建/删除专题（保护默认专题），保持主要触控区 ≥44px 且零横向溢出。与样稿略有等效适配：移动端同时保留顶栏文件/终端图标与二级看板/聊天切换，不删减既有真实入口。 | `mobile-toolbar.browser.spec.ts`（6/6）、`v3-completion.browser.spec.ts`；实图：`board-mobile-light-390.png`、`board-mobile-light-360.png`。 |
| 功能专题列与七种任务卡片状态 | `KanbanBoard.vue`、`board-cards.css`、`TaskActionIcon.vue`、`MergeIcon.vue`、`GitStatus.vue`、`CompleteTaskDialog.vue` | 清白纸面 + 自适应内容高度的暖灰托底（深色石板托底 `#151D27`）；列头与卡片菜单改用线性 SVG 图标（移除原始 `⋯`/`＋`）；保留未开始/执行中/待验收/待回答/已完成/执行失败/已中断七态及独立 Git/交付/子 Agent 徽标与显式完成确认弹窗。 | `task-cards.browser.spec.ts`（6/6）、`drawer.browser.spec.ts` #7；已核对实图与 248px/360px 溢出。 |
| 项目与任务聊天（含桌面停靠、窄屏模态、跨断点嵌套、待答停靠） | `ChatDrawer.vue`、`ChatPanel.vue`、`AssistantReply.vue`、`InteractionCard.vue`、`InteractionHistory.vue`、`ChatFailure.vue`、`chat-focus.css`、`interaction.css` | 桌面右侧非模态停靠（可直接切卡）、`<1024px` 模态；双向延迟原生模式切换并由有界 `MutationObserver` 在嵌套弹窗关闭/卸载后重同步；输入区附件与截图按钮由 `＋`/`▣` 升级为线性回形针与图片 SVG；待答交互卡不覆盖草稿，历史交互卡保持轮次归属。 | `drawer.browser.spec.ts`（10/10，含 1024↔1023/390 双向嵌套与快速 resize）、`interaction.browser.spec.ts`（3/3 定向）；实图见 `history-selected-*`、`automated-delivery-*`。 |
| 多轮历史、开发成果阅读与验收决策 | 实际渲染入口：`ChatPanel.vue`（`.round-history-bar`、`.round-history-active-banner`）、`AssistantReply.vue`（`.round-turn-meta`、`.v3-tool-evidence`、`.v3-decision-card`、`.historical-result`）、`ResultPreview.vue`（`.result-round-bar`）、`result-history.ts`、`task-state.ts`、`App.vue`、`chat-focus.css`、`progress.css` | 拆分三套语义并集中复用 `latestDevelopmentRound` / `developmentResultRounds` / `livePreviewRoundId`（与 Go `LatestDevelopmentRound` 及 `preview.Manager.target` 对齐）：`ChatPanel` 通用轮次索引保留全部聊天轮次；`ResultPreview` 结果导航仅列出已结束具实名 id 的开发成果，排除普通 `answered` 问答、失败与中断轮次；最新开发轮次若中断/失败/运行中绝不提升更早完成轮次为当前工作区预览，历史轮次零 `previews/*` 请求且不借用当前 `execution.tools`。仅在最新可验收开发成果下方直接呈现 V3「实际工具依据」（与 AI 摘要独立、首 3 项直显+其余折叠）与「本轮成果待验收 · 有依据的下一步」决策卡（工作区变动 / 工具与验证 / Git 状态三格真实事实 + `确认任务完成` 经 `CompleteTaskDialog` 显式确认 + `合并到主分支…` 经 `MergeDialog` 本地审核，绝不直写确认/合并/推送）。缺失或无效时间戳统一用 `formatRoundTime` / 有效日期守卫，不渲染 `Invalid Date` 或假时间。 | `npm test`（含 `result-history` / `task-state` 新增单测）、`v3-rework.browser.spec.ts`（3/3，覆盖 2 开发+2 问答、中断降级、缺时间戳、决策弹窗与零越权请求）、`v3-completion.browser.spec.ts`（2/2）；实图：`rework/shots/v3-decision-light-1440.png`、`v3-decision-dark-1440.png`、`v3-decision-dark-390.png`、`result-preview-latest-dev-1440.png`。 |
| 子 Agent 运行清单与只读详情抽屉 | `SubagentPanel.vue`、`SubagentBadge.vue`、`subagents.css`、`subagents.ts` | 列表卡片首行展示标题 + 真实语义状态胶囊，次行展示时间与模型来源，三行截断摘要；详情头明确标注「只读」与「运行结束不代表验收通过」；清晰区分「任务要求」与「执行记录」，工具输入默认折叠、长文本换行且不渲染 HTML；支持分页加载、离线提示、失败保留已读记录与重试、Escape/焦点恢复及 360px 44px 触控；零新增写操作。 | `subagents.browser.spec.ts`（3/3，含 108 条分页、防乱序、离线重连增量、360px 触控）；实图：`list-desktop.png`、`detail-desktop.png`、`detail-desktop-dark.png`、`list-mobile.png`。 |
| 自动交付设置与相邻交付状态 | `DeliverySettings.vue`、`DeliveryStatus.vue`、`delivery.ts`、`delivery-settings.ts` | 沿用 `delivery-settings-v2.html` 概览三项与三步向导信息结构，全面切换为 V3 浅色/石板深色令牌；已启用只读模式移除「可先保存配置草稿」误导横幅并如实展示完整策略（`allowCreateMain` 真值、精确秒数与单位如 `420 秒 (7 分钟)` / `2400 秒 (40 分钟)` / `5400 秒 (1 小时 30 分钟)`、本地检查 `argv/dir/timeout/definitionPaths`、任务与主分支 workflow 及 jobs、受控凭据引用与授权快照，不回显密钥）；响应缺失 `policy` 或 `enabled` 非 boolean、加载中或失败时统一 fail closed（「状态未知 · 已保护」/「读取失败」+ `重试读取`，UI 与 `handleSaveDraft` 双层守卫禁止编辑与保存，且不误称「未启用」）；`DeliveryStatus.vue` 与 `InteractionHistory.vue` 同步有效时间守卫。 | `npm test`（含 `formatDurationSeconds` / `classifyDeliveryPolicyResponse` 单测）、`v3-rework.browser.spec.ts` #2、`delivery.browser.spec.ts`（10/10）；实图：`rework/shots/delivery-enabled-readonly-1440.png`、`delivery-enabled-readonly-390.png` 及前序草稿/向导/交付状态截图。 |
| 核心表单弹窗（创建任务 / 合并审核 / 模型与 pi 连接） | `TaskDialog.vue`、`MergeDialog.vue`、`ModelDialog.vue`、`PiSettings.vue`、`AIConfigDialog.vue`、`CustomSelect.vue` | 沿用前序已验收 V3 弹窗令牌、无原生遮罩错乱与隔离说明；本轮复核 `drawer.browser.spec.ts` 中模型与合并审核双向断点嵌套无回归。 | `drawer.browser.spec.ts`（10/10）；其余表单细项复用前序 V3 `task-create`（14/14）与 `ui-consistency`（4/4）验收基线。 |
| 文件浏览与交互终端 | `ProjectTools.vue`、`TerminalSurface.vue`、`TerminalToolbar.vue` | 本轮未改动文件/终端逻辑，保持非编辑器边界、附件添加到聊天与单行终端顶栏；复用前序 V3 独立验收通过证据。 | 复用前序 V3 `project-tools` 与 `terminal`（含 `761px`）验收记录。 |
| 登录页、无项目空态与错误提示条 | `App.vue`（`.login-page`、`.no-project-entry`、`.global-error`）、`style.css` | 登录页与顶栏统一为 V3 几何品牌 SVG（移除旧“悟”字符与 `::after` hack），修复手机端 `<480px` 说明/页脚字号至 `>=12px`；无项目空态升级为 V3 居中卡片；全局错误/未知送达确认条补齐细线与按钮排版；移除通用 `button` 背景色过渡以消除切换深浅主题时的白闪。 | `login.browser.spec.ts`（10/10）、`v3-completion.browser.spec.ts`、`theme.browser.spec.ts`（7/7）；实图：`login-light-1440.png`、`login-dark-1440.png`、`empty-project-light-1440.png`。 |

## 最终独立验收（2026-12-02）

本地限定范围通过。子 Agent 清单与详情、有效 V3 视图覆盖已核；历史结果和交付策略的首轮缺陷均已关闭，包括普通问答后返回正确开发成果、已启用策略准确只读、未知状态禁止保存、历史时间缺失时不误显、最新成果回复中的工具依据与显式审核入口。最终独立探针 1/1 对照选中最新开发成果与真正旧轮次，横幅、可用操作和返回目标一致，草稿保留。实看 1440px 与 390px 截图，无确认、合并或预览写入。

候选 Web diff SHA-256：`fae4f0ac206d1e5e0e88e24e4642a87e173af9d6f5dce3417135ca43317909a2`。分阶段证据保存在 `~/.local/state/agent-artifacts/kaiwu/2026-12-02-v3-ui-completion/acceptance/`，最终复验索引 `rework/banner/README.md`。本地通过不等于上线或全量发布门禁通过。

## 已知边界与遗留说明

1. 本次全部自动化与截图均基于本地 Go 回环测试夹具与合成 fake pi/GitHub 数据，不构成真实模型调用、全量 CI、`http://192.168.2.91:7331` 线上部署或独立验收通过。
2. 未覆盖真机触控软键盘与 Safari 浏览器实测。
3. 遗留未挂载组件 `apps/web/src/ProgressCard.vue` 本次按范围保持未删，未作为多轮历史修改入口。
