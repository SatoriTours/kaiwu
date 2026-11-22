# 停止当前轮：限定设计与实施顺序

## 授权与范围
用户在“补停止当前轮，保留会话与工作区，之后新消息继续”的建议后确认实施。
以下技术细节是主控在现有 Go/pi/WebSocket 架构内的实现决策，不代表用户另行批准提交、部署或真实模型测试。
既有工作区 main 中所有未提交改动均保留。此功能不修标题生成、不开放自动交付、不新增系统沙箱。

## 用户行为
- 当前任务聊天正在启动或运行时，在现有输入区提供一个紧凑停止图标，提示及可访问名称为“停止当前轮”。不新增看板栏目或重做聊天布局。
- 点击后显示“正在停止”，防重复点击；保留草稿，待服务确认停止才显示“已中断”，不变成完成/待验收。
- 保留已有文件、Git 分支、worktree、聊天历史和原 pi session 文件；停止不回滚代码、不提交、不合并。
- 中断后发新消息沿既有恢复链继续同一 session/worktree；没有新用户意图不启动、不重放旧指令。
- 仅操作捕获的当前任务及轮次。切卡片、迟到回执、旧请求重放不得停止另一任务或新的轮次。首次仅任务聊天提供入口，项目对话不扩大本批 UI 范围。
- 已结束轮次不是停止对象，旧完成结果保留；自然结束与停止竞态以服务端原子准入顺序为准，不事后抹去已完成结果。

## 执行与持久化
- 沿既有 commands + /api/socket 和 operationId 回执机制，新增 stop_task（名称由后端冻结后交 UI），携带 projectId/taskId/conversationId/roundId。
- 服务端核实归属、活动轮次和写入权限；明确停止意图先持久化。操作回执仅代表接受，不代表进程已退出。
- 需要独立于浏览器连接生命周期的停止流程；同轮并发停止共用一次执行，旧 operationId 只查回执，不触发对新轮的停止。
- 复用现有 pirpc/进程组及工作区租约，先核实际 pi 版本/abort 契约；若采用 abort，则接受回执不能替代终止证据。通过有界关闭该会话所持 pi 及归属进程组、Wait 的 Reaped/CleanupError 和既有写入锁核验，确认没有该归属写入者后才宣告已中断及允许继续。
- 不使用 Manager.Close、不取消服务全局 context、不按裸 PID 杀进程；不得停止另一会话/终端/预览。仅对已验证归属资源操作，不宣称提供 OS 沙箱或回收脱离现有归属边界的任意进程。
- 启动尚无 client、prompt 在途、完成事件迟到、工具执行、故障退出和关闭超时均有明确结果；未知停止状态保留保护与可读错误，不假成功、不放行新写入。
- 消息/轮次/Execution/待处理交互状态一致；旧 native 请求不得在停止后答到新轮。已结束的等待用户状态不凭空当成运行任务。
- 重启只核查持久停止意图及原执行归属，不重放 prompt，不根据可复用 PID 杀进程。保存失败时不可仅在内存宣称停止成功。
- 自动交付、Git 集成、预览持有任务时拒绝不安全停止，不绕过既有归属门禁。
- 不新增通用调度框架。若必须改变权限、安全模型或无法复用现有持久归属，报告主控处理。

## 方案选择
仅发送 RPC abort 无法证明工具进程停止；直接杀服务会影响全部会话，均不采用。
采用“精确任务/轮次停止意图 + 受控会话关闭核验 + 原会话新意图恢复”；具体最小字段与锁实现由复杂编码负责人依据代码落实。

## 串行实施与验收
1. 后端负责人完整实现存储准入、Manager 停止生命周期、HTTP/WS 接入及隔离测试，冻结给 UI 的字段、状态、错误与幂等合同。
2. UI 负责人接入已有输入区和 pending/unknown 回执恢复；错误可见，切范围不会串状态。后端停写后再构建前端/浏览器夹具，防 Go embed 竞争。
3. 独立验收关键路径及必要回归，主控核增量证据。普通缺陷回原负责人，非逐文件换人。
4. 限定功能通过后更新 README/roadmap 与现有唯一状态索引，不自行提交或部署。

后端必须实证：受控 fake pi 正在执行→产品停止命令→未完成结果→归属资源确认退出→新消息原 session/worktree 继续；旧/新 prompt 各一次；重复/丢回执、停止与完成竞态、停止启动期、跨任务隔离、异常关闭/超时失败关闭、重启不重放。关键进程/锁断言用真实无害子进程，假模型不冒充真实模型。
UI 必须覆盖：停止入口状态、双击、防迟到跨任务影响、停止期间禁止错误继续、草稿保留、失败/送达未知恢复、桌面/手机及键盘可访问性。不以按钮点击代替后端退出证据。
测试均使用隔离本机回环服务/临时 Git 与 fake pi，不追加业务模型调用，不重启 .91:7331。
证据与短状态沿用 ~/.local/state/agent-artifacts/kaiwu/2026-11-21-baseline-closure/，分阶段更新同一 status.md，保留既有失败和已通过范围。

## 后端核查：进程归属阻塞，入口关闭

目前仅保留 Go 原型与门禁，**不是后端切片完成**。正式 HTTP/WS 快照的 `capabilities.stopTask=false`；直接调用 `stop_task` 返回 503 / `stop_task_unavailable`，不写停止意图或回执、不停当前轮。不要接 UI，也不要仅改能力位开放。原型使用 `projectId/taskId/conversationId/roundId/operationId` 绑定同一轮，`operations/<operationId>` 为原回执查询，`conversation.stop.phase` 预留 `stopping/stopped/unknown`；这些不是已开放的产品能力。

本机 pi 1.6.0 的 Bash（模型工具与直接 RPC Bash 都使用 `createLocalBashOperations`）默认在 Linux 建独立进程组。正常协作式 `abort` 等会话 idle；内置 Bash 在收到取消信号后尝试向自己的 PGID 发 SIGKILL，再等待直接工具子进程（close，或观察 exit 后等待管道结束／空闲宽限）。这比单纯接受命令更强，但不是独立核验工具组已空。直接 RPC `abort_bash` 则先请求取消，自己的 ACK 不等待 Bash 返回。SIGTERM/SIGHUP 有 pi 的已跟踪工具清理；EOF 走 runtime dispose，SIGKILL 无法执行 JS 清理。正式服务仍只掌握 pi 自己的 PGID，不能以 `Wait.Reaped` 或其组已空为由认定默认 Bash 已退出。

隔离运行本机真实 pi、临时 HOME/工作区、直接原生 RPC Bash（不是模型路径）：确认 Bash PGID 与 pi 不同；只强杀并等待本次拥有的 pi 后才放行固定 canary，Bash 仍能写入，然后自行退出。另有 Go 无害 `setsid` 对照：旧进程组回收甚至可干净返回，组外工具仍可写。两者不说明正常协作取消必败，也不能替代生产联调。生产 .91 只引用先前 pi 1.3.0 观测，未复查、未运行生产命令。

最小候选均需主控裁决：
1. **协作式停止**：固定并验证实际服务 pi 版本，按该版本队列及交互契约有界 abort 并等待 idle，再独立回收 pi；对超时、回执丢失或崩溃始终保留未知与写入保护，不靠重启后的 pi PGID 清空解锁。成本较小，但不能承诺无独立证据的后代清理；若要把它作为产品成功，需要重新明确承诺边界。
2. **可信 cgroup 归属**：只在任务执行从启动前即进入已证明独占的 Linux cgroup v2 时开放；复用 `executionenv` 身份账本／systemd 参数、只读 pin 观测和现有桥，不给旧运行实例补挂归属。仍缺产品 Start/Attestor、身份绑定的停止及退出证据（如受监督停止＋原 cgroup `populated 0`），需获准环境、用户 systemd 控制权限及接线／现场验证；不能把现有只读观察、unit 不可见或 PID 复用当成退出证明。没有改 systemd、现场权限或部署。

## cgroup 路线已获准：本轮实施边界（2026-11-22）

用户了解“任务进程盒子”的用途后要求开始优化，选择上面的可信 cgroup 路线；授权包含 .91 上仅本任务、用户级、短寿命临时单元的能力验证，不包含重启现用服务、全局配置／权限变更、安装工具、迁移旧任务或直接部署。

本轮交付目标是停止所需的进程归属与退出证明，不是提前宣告完整托管项目 C 或系统安全沙箱完成。磁盘硬配额、网络出口、完整文件隔离及托管项目生产开放门禁保持原样；不得为了复用 execbridge 偷偷放宽其 Check/Attestor/配额前提，也不另造通用调度系统。

1. 先核 .91 实际用户 systemd/cgroup v2、当前服务身份与 pi 版本。只记录服务 MainPID/InvocationID/运行修订等非秘密信息，不读取整个进程环境、个人配置或真实会话日志。
2. 使用唯一任务前缀临时 unit 和合成工作区，验证后代正常 fork/setsid 仍在原 cgroup；父 pi 异常退出后后代仍可被所属单元停止；不同任务互不影响；停止时能保留并核对原 unit/BootID/InvocationID/cgroup 身份与明确组空证据。记录脚本 hash、实际身份与先后顺序，不能仅留摘要或以 unit 消失替代组空证明。
3. 临时验证不调用模型。可用实际安装 pi 的直接原生 Bash RPC及无害 Go/shell 子进程；不得加载个人扩展。不新开 LAN 端口，不停现用 kaiwu-server，不改用户 systemd 全局策略、委派权限或 sudo 配置。
4. 能力满足后，原后端负责人连续补最小产品启动／传输／身份持久化／停止／恢复接线，优先复用 executionenv 身份、pin 观测与现有桥。启动前先纳入所持独占单元，不能先裸跑再补挂、不能用 systemd-run 代理 PID 充当 pi 身份。
5. 从未托管的旧驻留任务不迁移、不强停，不能冒称可安全停止；能力随具体任务可信归属决定，不全局翻一个 true。原会话文件与 worktree 保持；未知归属或缺少退出证据继续闭锁。新模式必须说明继承范围，只声称已验证的进程生命周期保障，不将其当恶意代码隔离保证。
6. 中断意图在宿主重启后仅核查同一执行身份，不重复启动或重发旧 prompt；明确确认组空之后才交写权。先前恢复保护不能因为加入 cgroup 被放宽到“找不到就是退出”。
7. 完成后端隔离测试与实际 .91 临时组合验收，再串行接 UI 并独立验收。运行程序未更新前不能把本地代码称作线上可用；提交/推送与生产发布仍遵守当前授权和新的项目流水线约定。

现场权限或必要内核能力缺失时，只报告一个具体阻塞及最小所需授权，不自行降级为 PGID 成功、不扩展为整机改造。

### A 策略：以内核确认删除原 cgroup 作为退出凭证

已选用现有权限可验证的 A 策略，不调整 Delegate。实际 .91 内核为 `6.18.58-x64v3-xanmod1`，构建后缀 `gcc385b1`。已查 [XanMod cc385b1 的 cgroup 实现](https://gitlab.com/xanmod/linux/-/blob/cc385b1/kernel/cgroup/cgroup.c)、[kernfs](https://gitlab.com/xanmod/linux/-/blob/cc385b1/fs/kernfs/dir.c)、[VFS](https://gitlab.com/xanmod/linux/-/blob/cc385b1/fs/namei.c)及 [fsnotify](https://gitlab.com/xanmod/linux/-/blob/cc385b1/include/linux/fsnotify.h)，四文件与 stable `v6.18.58` 对应文件 SHA-256 一致。该版本的 `cgroup_destroy_locked` 拒绝 populated 或存在在线子组的删除，并在相同锁保护下禁用再迁入后移除组；`vfs_rmdir` 成功时经 `d_delete_notify` 发父目录 `IN_DELETE|IN_ISDIR`。这与 [内核 cgroup v2 官方契约](https://www.kernel.org/doc/html/latest/admin-guide/cgroup-v2.html)一致，不是仅按最新 master 推断。

仅接受与本次唯一 unit/RunID、BootID、InvocationID 和固定 cgroup2fs 父／子 dev+inode 绑定、在关闭启动闸且不再派发该次执行后连续捕获的删除事件。拒绝 watcher 丢失／溢出、名称移动／重建、不匹配的身份和缺凭证的重启；不能用 unit 消失或路径 ENOENT 当组空。退出凭证必须先耐久保存，再交还写权。此能力仅覆盖该组内的普通 fork／setsid 后代，不承诺恶意代码不能经同 UID 服务／user bus 或主动迁移逃逸；不改变 managed 完整 C 的 namespace／磁盘／出口门禁。

### 独立的 systemd 托管任务（仅进程生命周期）：接线合同

**启用与隔离承诺。** 管理员显式 opt-in，且只在 Linux 用户 systemd / cgroup v2 与下述身份能力经核实后接入新的任务会话启动。未启用沿用旧路径；已托管记录即使配置关闭也只能按原归属清理，不转回 PGID。旧活体不迁移，旧归属无法可靠核实时拒绝新写入。保留原 pi session 文件、项目／任务及 worktree；项目对话不扩范围。托管按任务实际执行身份发布能力，不以固定 OS 条件或整体配置冒充。沿现场属性用 `Restart=no`、`ExitType=cgroup`、`KillMode=control-group`、资源上限、NNP、只读 cgroup 与隐藏默认用户管理器 socket / bus；只保证该组内普通后代，不覆盖主动迁移或借同 UID 外部服务逃逸。现有完整 `ManagedSandbox` 的 PREPARE、Attestor、namespace、disk、egress 与 ledger 验证不变。

**一次性启动闸。** 新运行先持久分配随机不可复用 run ID / unit / BootID，将精确 project/task/conversation/execution/round 和原 session/worktree 绑定到独立生命周期 writer 账本；原 worktree flock/归属准入须先通过。再由固定绝对路径的 systemd-run 启动专用 Go gate，`--pipe --wait` 只接 RPC 字节，代理 PID 绝不作为运行身份。gate 仅接一次本次宿主的 Unix 私有握手，宿主与 gate 用内核认证的 peer PIDFD/进程身份，核对彼此预期宿主启动身份、unit MainPID、BootID、InvocationID、固定 cgroup 父／子 dev+inode。身份前后重核后落库；原任务/轮次/消息改变或宿主身份不符，拒绝 commit。持久 `commit-intent` 与同一握手绑定后才能把 Go gate 的唯一启动授权交给它，gate 验证授权的 run/身份及仍存活的宿主 peer，不复用凭证，不再接新授权。没有获得授权 gate 在有界启动窗口退出。真实启动参数、凭据引用和环境仅经权限受限握手交给 gate，不经 systemd argv/unit 属性、浏览器或账本存放；gate 不继承个人扩展。gate 在所属 cgroup 内启动 pi；为覆盖常见的直接 pi 退出，gate 自身可作为有限职责的守护进程保留该组，启动后关闭自己的 RPC 管道拷贝并只等待或落实所属 unit 的退出，不产生同一个 run 的第二次启动。宿主凭持久记录和真实协议握手判断会话可用，既不把代理存活当 pi 活体，也不宣称跨崩溃透明接管流或继续生成。

**持久记录与停止。** 独立于完整 C 的账本，只保存运行所有者、唯一 unit、阶段/版本、见证身份以及不含秘密的退出凭证。SQLite 事务预占并发写权，限制同任务/会话最多一个未终止 writer；Git/预览/终端、普通新消息和恢复在现有写权共享门禁读取该记录，不能只看代理 PID。一次 durable stop 意图先关发送／启动闸再进入已核所有权停止，观察器在核实同一次 BootID/InvocationID 与固定父子 inode 后建立；unit 名未复用、按用户名下同一次固定 unit 停止，必须有可信组退出事件及完整队列检查。可信退出凭证先耐久存储，账本已退出与对话中断可在同一事务落地，再松工作区锁；状态存储错误或矛盾一律保护。产品 receipt 只表示停止请求被接收；断开浏览器不终止 RPC 或停止流程；晚到自然完成事件按现有轮次门禁，不能覆写停止意图。成功之后仅新用户意图允许用原会话/工作区再启动，不重复旧消息。

**崩溃窗口（不得偷偷重放）。** 写入启动意图失败 → 不起 unit；systemd 请求、授权发送、代理连接或回执未知 → 保留原时间窗及原 unit identity，不重复 start/commit/exec/prompt。服务重启仅查记录，RPC 代理已断时不承诺原运行继续；已有持久退出凭证可以接纳，没凭证且原组仍可精确验证时，仅经新停止/继续意图重新建 watch 并清理、落证后再接回；原组消失而缺凭证、同名重建、监视丢失或身份不明时继续闭锁，不发送信号给不明单元或以 ENOENT/旧 PGID 假造成功。启用前还需证明上述启停/回环应用全链、写账故障与现场能力，当前产品入口保持关闭。

#### 独立审查修订（已采纳）

- 同一 run / writer / round 门禁内以持久 commit-intent 为启动线性化点，绑定一次性认证握手和冻结配置摘要；stop 先取得门禁则不发授权；已提交、已发送或在途授权按“可能已执行”处理。该 gate 只可在同一原 unit 内启动一次，`Restart=no`、不复用 unit，停止关闭发送闸并终止该原组，覆盖 gate→pi 在途启动；不依赖撤回已发授权。未知 ACK 不重授、不重启、不重发 prompt。
- 真实授权前已经核原组并建立连续退出 watch。RPC EOF、pi 直接退出、代理 reap 与可信 cgroup 退出分别记录；前三者不是交权凭证。gate 锚留原组、关闭自己的 RPC 管道拷贝并不给 pi 继承控制 FD，正常闲置的 pi 保持会话。无 watch／无耐久凭证的崩溃继续阻塞。
- writer 账本用原 flock 保护的规范路径及锁文件 dev/inode 防止不同任务/别名旁路；持原 flock 检查账本并持久预占，正常派发、集成及恢复、交付、终端、预览直接或间接取得同一工作区锁时都经过共享准入。兼容原 marker，不新增第三套独立写锁；新 run/round CAS 防旧更新，退出凭证与可交权状态提交后才松 flock。
- 实际任务的 stop 能力须基于明确 opt-in、已认可的 A 内核版本/契约和真实可工作的启动—停止链，不能仅依赖 Linux/systemd 存在。能力未知不开放、不启动新托管任务，不在生产暗跑探针；配置变化不得降级已经归属的旧 run。

#### 后端接线与界面名词（本机独立验收通过，未发布）

- 管理员 opt-in：`KAIWU_SYSTEMD_TASK_LIFECYCLE=1`；默认关闭。当前只认可已实证的 Linux `6.18.58-x64v3-xanmod1`／`gcc385b1` 内核、cgroup v2 和实际可用的用户 systemd 接线；不自动探测启动单元，不承诺任意内核支持。实际 .91 生产配置未改。SQLite schema 6 为独立的 lifecycle writer 账本，旧二进制应拒绝新的 schema；不得用旧二进制硬降级正在使用的数据库。
- HTTP/WS 快照 `capabilities.stopTask` 表示服务器选择该端口，任务对话 `stopAvailable` 表示此实例已具备原单位身份及连续见证。只在选中任务、该任务 `stopAvailable` 且最后一轮处于活动状态（`runState` 为 starting/running、最后 `round.phase` 为 running），未存在 unresolved stop 时显示入口；旧裸跑不显示。首次启动正在建立身份但尚无可信见证时不显示。已确认停止后字段恢复 false。后端和 Web 已通过本机限定独立验收，未部署。
- `stop_task` 走 `commands`，必须给 `projectId, taskId, conversationId, roundId, operationId`；不依赖全局 revision，按目标轮校验。HTTP/WS 状态 202 表示持久接收，回执包含 `type, revision, conversationId, roundId`；见证完成且账本与状态耐久提交后才由 `conversation.stop.phase=stopped` 和 `runState=interrupted` 证明成功。pending 用 `stopping`，归属/清理或恢复未知用 `unknown` 并展示 `error`，不得把 unknown 渲染成成功。
- 连接断开时查 `operations/<operationId>`（HTTP `GET /api/operations/<operationId>`，WS 同名方法）；原操作复用同一 payload 的重复请求返回相同 receipt/原 revision，不重做。404 只表示查不到接受记录；未接收时仍须按后端精确校验，不能改造轮次自动重试。跨项目/任务/会话归属 404，旧轮/忙碌保留/尚无可信归属 409，服务器未选择或平台不支持 503 `stop_task_unavailable`。已知是非活跃轮时不发 stop。
- 崩溃后如果旧组仍能按原身份验证，用户的新消息或继续开发进入原组清理／耐久落证，再回原 pi 文件和 worktree；旧操作回执为查询，不触发清理。没见证且旧单元已不在、身份不完整、找不到可信 flock 身份仍明确报冲突，不偷换进程或解锁。运行中的原生交互随原进程结束而过期；不宣称完成结果，也不回滚文件。

#### Web 接线状态（本机独立功能及视觉验收通过，未部署）

- 以上端口合同已接入任务聊天输入区；旧原型“不要接 UI”指未确权版本，生产开关与部署未调整。只在 WebSocket 已连接、两个能力位为真、精确任务最后一轮仍活动时提供停止；正在停止和未知均保留草稿，未知不放行新的发送／继续开发。
- 标签页只保留原回执查询标识（不存草稿或自动重放 payload）；断线或刷新后查询同一个 `operations/<operationId>`，缺回执不补发。命令被拒绝的 404 与回执查询 404 分开显示。迟到响应只归原任务/会话/轮次；仅服务端 `stopped` 且 `interrupted` 显示停止成功。
- 本地 Chromium 真组合使用实际 Go WebSocket、SQLite、托管 gate、systemd／cgroup 和 fake pi；停止后明确发送新消息验证原会话文件／worktree 续接。浏览器协议模拟覆盖失败、丢回执、断线与刷新，不能替代实际进程取证。没有真实模型或 7331 联调。
