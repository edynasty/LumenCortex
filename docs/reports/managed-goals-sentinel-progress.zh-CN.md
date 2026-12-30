# 受管 Goal 与 Sentinel 交付进展（2026-12-30）

基线：`main` / `7cbe3d5d`，接手时 203 个已跟踪改动、117 个未跟踪文件，暂存区为空。缓存优化在 `internal/agent`、`internal/toolset`、`provider` 等；Slice 1 为 ADR-0029、Bot Home、0039、daemon 和 Host 1.15；Slice 2 为 0040、Goal 存储、Scheduler、Runtime 和未收口的 Host 1.16。另有 Desktop、导入、Git 历史等无关工作。不覆盖、不回退。续作依赖既有未提交文件且共用改动行，不能独立提交，不提交、不推送。

## Slice 2

| 里程碑 | 接手证据与状态 |
|---|---|
| M2.1 状态与租约 | 既有迁移、Claim 与状态测试；旧会话定向 race 通过 |
| M2.2 跨 Run 预算 | 既有 Campaign、请求准入与结算；旧会话定向 race 通过 |
| M2.3 确定性验收 | 当前证据验收、Episode 高水位及熔断；旧会话定向 race 通过 |
| M2.4 Watch | 事件去重、空闲调度与来源校验；旧会话定向 race 通过 |
| M2.5 恢复 | 先检查执行和费用，不确定则阻塞；旧会话定向 race 通过 |
| M2.6 Host 与 CLI | 完成，1.16 新契约、私有回执、显式授权与控制面 IPC 已通过联合验证 |
| M2.7 缓存 | 完成，跨 Run 离线 HTTP 用例、转义后工具预算与边界文档已通过联合验证 |

边界自检：第三次停滞恰逢额度耗尽时，原先可通过加额恢复绕开熔断；改为验收优先、熔断后不可通过加额恢复。JSON 验收拒绝额外的空值和非字符串。回执重读与重试也检查命令必需权限。

本次复验：`go test ./hostapi` 通过；`scripts/test.sh --wait-lock --jobs=4 --run=…` 在 migrate、session、schedule、agent、toolset、runtime、daemon、host、hostclient、cmd/lcx 的 Goal、Bot、DueSource、租约、缓存、工具预算、推理隔离与兼容用例中普通 107/107（42 秒）、race 107/107（66 秒），无跳过；`go vet ./...`、`go build ./...` 均通过。独立评审在联调后进行。采用全局多工作区 Muse、目标和事件驱动、会话级持续开关；默认仅受管后台，批准前不得主动找活。MCP/Skills 负责外部业务，MEMORY.md 不写进度。派活（含 ACP）与 Desktop 属于后续切片。

## Slice 3

| 里程碑 | 实现及验收点 |
|---|---|
| M3.1 持久化 | 已接入 0041–0044：会话链、卡片、决定、Routine、投递与降级保护 |
| M3.2 受控暂停 | 原始批次检查、原子暂存、按确切执行和清理结果发布；等待不占 Run |
| M3.3 人工回答与恢复 | 版本及摘要 CAS，后续准入原子消费，私有决定与全局回执之间故障注入 |
| M3.4 提议 | 私有工具仅生成不可变提议；无自动授权和触发 |
| M3.5 批准与启用 | 独立批准、启用、暂停、禁用、撤销；一次、定时、精确来源事件与工作项去重 |
| M3.6 通知 | 系统及 HTTPS 适配，事务出站队列、分渠道租约与有限退避；无真实外发 |
| M3.7 撤销与预算 | 绑定、会话、权限变更联动；沿用原预算，等待不重置熔断 |
| M3.8 Host / CLI | 1.17 新增 23 个方法，覆盖 CLI、SDK、真实 Run、SQLite 重开及本地 IPC |

首轮：Host 契约通过，普通定向 180 通过、1 失败。`hotWALCopy` 会先修改源库，损坏注入用例污染了正常降级夹具。改成每个损坏点使用独立数据库，补充撤权、隐私触发器完整性校验。第二轮 Host 契约、普通 185/185（46 秒）、race 185/185（65 秒），无跳过，vet 与 build 通过。覆盖独立进程在工具准入后、提交前和提交后退出，以及决定、Routine 启用和测试投递在 Home 提交后丢失全局回执。未进行付费推理、真实系统弹窗或外部 webhook 投递。

对照 06cc8c14 场景五与预算章节追加联调：定时限量读取已批准的精确来源，空页不推理；0045 保留按授权、Episode 及 UTC 窗口归属的消耗，始终受原始终身总额和绝对期限限制。不可约束的任意 MCP 选择器拒绝，不借 Slice 4 派活桥访问项目。

追加边界：拒绝显式零扫描间隔和零页长；Sentinel 准入须匹配已回答的请求与当前 Run，缺失或过期的 Goal 租约不得借用直接 Turn 的预算；续跑不能篡改截止时刻。首次 196 通过、2 失败：两个新 IPC 夹具将空工具集写成了 `null`，协议按设计拒绝。改为明确的空数组，未放宽解析。两项定向复测、Host 契约普通和 race、联调普通 198/198、race 198/198、vet 和 build 通过，含运行中撤销和工作区范围代次变化。

## 独立增量评审与回归

实现分工与评审均使用 `local/combo/gpt-6.3-astra:high`。一轮并行评审：StateReview 返回 3 个 P1 和 1 个 P2；BoundaryReview 进程中断，没有独立结论，不能当作运行时及通知侧通过。存储发现与处理：

- P1：普通 Watch 也建立控制会话到 Episode 的来源边；撤回时停止分配，已经在跑的尝试保留租约到结算，后续请求与工具拒绝。
- P1：删除原提议或控制会话时，预览和清理沿明确的派生关系处理目标正文和回答，不擦除独立会话；保留无正文结算凭据。
- P1：决策过期与额度截止重合、或回答后额度不足，均不能通过加额跳过人工决定。
- P2：重启晚于期限时仍按持久化终态时刻核对完成证据，过期才完成的结果和真实撤销不得算成功。

同时修正手动 Turn 对未知执行状态的识别、未定时事件发现的实时授权检查；批准与重验只读来源水位而不取历史事件正文。回归首轮发现撤回用例以前提为“允许写入成功凭据”的辅助函数模拟收尾。真实存储返回 `ErrFenced`，现分别断言允许终态清理、拒绝成功凭据和必须结算。撤回覆盖事件分配前、分配后、Run 开始后三种顺序；隐私用例覆盖普通 Watch、一次性 Routine 及 Routine Watch，清理跨库重开，验证原文不留在数据库与 WAL，独立会话和无正文结算记录保留。

## 最终结果

Core（macOS arm64，`GOWORK=off CGO_ENABLED=1 GOFLAGS=`）已完成 M2.1–M2.7、M3.1–M3.8 的定向验收。最后一次修改后：

| 验证 | 结果 |
|---|---|
| `go test -timeout 45s ./internal/session ./internal/daemon -run …` | 评审修复与关联回归通过，daemon 复用缓存 |
| `go test ./hostapi`、`go test -race -p 4 ./hostapi` | 通过，race 复用缓存；1.16 与 1.17 使用独立 schema |
| `scripts/test.sh --wait-lock --jobs=4 --run=…` | 227 通过，0 失败，0 跳过，50 秒 |
| 同一选择器加 `--race` | 227 通过，0 失败，0 跳过，78 秒 |
| `go vet ./...`、`go build ./...` | 均退出 0 |

定向覆盖 `internal/{migrate,session,schedule,agent,toolset,bot,notify,daemon}`、`runtime`、`host`、`hostclient`、`cmd/lcx`，含 SQLite 迁移、重开、隐私、进程中断、权限变化、并发控制、缓存和真实本地 IPC。以上不等于整个 Core 全量测试。未改 Desktop，未验证其他操作系统、真实外部模型缓存计费、真实系统弹窗或公网 webhook。外部投递允许同一 Delivery ID 有限重试，接收方应去重。

本轮无待修复的已确认评审项。独立评审的剩余覆盖缺口为运行时、Host 和通知适配；后续可在受控环境验证实机通知与接收端去重。Slice 4 的跨工作区派活、ACP 和 Desktop 未启动。所有变更保留在原工作树，无提交、无推送。

## Slice 4 续跑

接手时 `main` 仍为 `7cbe3d5d`，已有 216 个已跟踪改动及 146 个未跟踪文件。已读 05f44975 计划；本轮需直接扩展缓存、Home、Goal、Sentinel 的既有未提交文件，不能干净拆出提交，不提交、不推送。

- Slice 1 收口：Bot 内容入口与磁盘读取均拒绝 daemon 令牌前缀；手动 Turn 在模型请求和受管工具准入写事务内校验原始 Fence、精确 Session/Run/Epoch、运行状态、数据库租期、授权及 Binding。缺失/过期/错位/撤销均不得产生新请求。`go test -race -p 4 -run '^Test(Document|BotTurn|Sentinel|Card)' ./internal/bot ./internal/session ./runtime ./internal/daemon` 通过。
- M4.1–M4.4 实施中：工单与授权分离，Home 和 Target 分账；先固定准入、回收及不重放语义，再接 Desktop。联合门禁结果待记录。

### 06:12 停止后，单会话恢复

- 起点仍为 `7cbe3d5d`，227 个已跟踪改动、199 个未跟踪文件，无暂存；缓存、Slice 1–3 和中断的派活改动混在同一工作树。26 个派活 Go 文件能解析，4 个 SQL 迁移有结尾；缺的是依赖和接线，不回退原改动。沿用不提交、不推送；本段不启动子代理，不跑付费模型。
- 恢复编译：首轮 ACP 客户端通过，runtime 缺少 DispatchBaseline；补齐 Git 基线、索引和文件系统三层计量后 repository/runtime 的 TestDispatch 通过。daemon 仍缺 Host DTO 和私有工具。新增 Host 1.18 独立契约及显式能力，hostapi 全包及 hostclient 的 Bot/Goal/Sentinel 定向通过，旧快照未重写。
- 接入四个私有工具：仅已有派活授权的 Goal 提供固定工具集，订单、实际 harness 和结果走尾部。列表 16 KiB，操作回执 2 KiB，还受当前工具预算限制。派活交接需干净中断及同一执行事务；中断核对、撤权、双账结算、Desktop 和综合门禁待验证。

### M4.1–M4.4 Core 联合验证

- M4.1 已通过定向：Host 1.18 新增 18 个显式操作、SDK、`lcx dispatch`；绑定不授予执行，工单冻结、摘要授权、派活分开。支持已打开与显式受管冷启动。列表不启动引擎，不探测外部进程。仓库层不自动合并、不清理用户改动。
- M4.2 已通过定向：Home 唯一工单、预算转移、Target 独立 Session/Checkout、结果及 ACK。覆盖换命令 ID 重提、撤权、同版本控制竞争、丢失外层回执、子进程发出前后中断、Target 重开、过期 Fence、取消先于 Start。未确认用量冻结，恢复只核对，不重放。
- M4.3 已通过定向：`workspace_list/dispatch/steer/cancel` 走同一私有执行账。HTTP 线级回归中 Home 两个 Run 三次请求、Target 一次请求，工具两次；原始输入前缀、缓存键、会话路由和工具 schema 一致。未测上游缓存命中或计费。
- M4.4 已接通 OMP ACP 路径：注册、探测、配置确认、派活、实时权限、外部退出与清理分别记录。真实 stdio 子进程是本地测试程序，不是另一个 agent。验证配置漂移、非零与强制退出、回包丢失、一次性权限和旧 Fence 拒绝。无可验证请求/工具数时只展示未知；未运行需启动已安装 OMP 的 opt-in 测试，不调用付费模型。
- `go test ./hostapi` 和 `go test -race -p 4 ./hostapi` 均通过。Core `scripts/test.sh --wait-lock --jobs=4 --run=…` 及同范围 `--race` 均为 287 通过、0 失败、1 跳过（55s / 104s），覆盖前述 Slice 1–3 包以及 repository、acpclient、dispatch。`go vet ./...`、`go build ./...` 均通过。这是相关用例，不是全仓全量。单会话自检，无独立子代理评审。M4.5 Desktop 进行中。

### M4.5 Desktop 与本段收口

- 已接通全局 Muse。欢迎页、侧栏及命令面板都可打开，使用认证后的 daemon 控制连接，不依赖当前项目。连接或授权变化会使旧响应失效。新客户端不默认获取 Bot、Goal、Sentinel 或派活能力，不自动扩大既有授权。`GetMuseAccess`、`MuseCall` 和三份 Host 基线已同步；224 个 Wails 绑定合计 0 个直接 Core 调用。
- 已接入助手生命周期、手动轮次、工作区绑定、记忆并发冲突、持续与监听目标、会话开关、预算和决策、副作用核对、卡片确认与选择、Routine 审批和启用、工单冻结及授权、原生插话、精确取消、OMP 探测及一次性权限、执行和验收证据。侧栏仅统计可见的有限页，存在后续页时用 `+` 标示下界。请求结果不确定时保留命令地址供核对，不持久化输入、记忆、权限载荷或凭证。
- 联调修复：在途工单已从 Home 移交给 Target，但 `goal.get` / `goal.budget.get` 原先仅显示活动 Home Attempt 的预留。现在按同一目标修订号读取持有中预留，避免把尚未释放的配额显示为可用。`TestDispatchInstructionAndCancelCAS` 验证运行期预留和取消后只结算一次。新增侧栏项后，导入入口键盘移动用例改验实际移动一格、恢复原间隙，不再假定最后一个页面是源码管理。
- 最终 Core：`go test -p 4 -run '^Test(Dispatch|GoalWirePrefixAcrossRuns|GoalBudget)' ./internal/session ./internal/daemon` 通过。预算修正后，Core 两轮定向脚本普通及 race 各 200 通过、0 失败、1 跳过，`go vet ./...`、`go build ./...` 通过。另跑 ContextEpoch、StepBudget、DisplayThought、派活崩溃/取消、跨 Run HTTP 前缀与 Goal 预算：普通和 race 各 29/29，无跳过。各轮范围有重叠，不累加。
- 最终 Desktop：`scripts/test.sh --wait-lock --run=… ./internal/backend .` 及同范围 `--race` 通过，覆盖 Muse、注册授权、HostDirectAllowlist、HostBaseline、Bridge、WireTypes；`go vet ./...`、`go build ./...` 均通过。`npx tsc --noEmit` 通过，7 个 Vitest 文件 88/88 通过。`npm run build` 通过，Vite 提示部分产物超过 500 kB。浏览器在仓库 `visual.html` 只读数据下操作过欢迎页、深色项目侧栏、五个面板、执行详情、工单表单和缺权限页；560、820、1180、1440 px 抽测无横向溢出，Tab 焦点可见。浏览器样例不等于原生 Wails 真机验收。
- 文档：ADR-0029、agent-runtime、host-boundary、data-model 的双语版补齐 1.18 派活、双账、各维度额度、变更量计算、模型可见结果上限与恢复条件。
- 未验证：`TestDispatchOMPInstalledOffline` 按显式开关跳过。本段禁止启动额外 agent，未运行已安装的 OMP，未调用付费提供方，未测真实上游成本或缓存命中率。未做原生打包、跨平台实机、全仓无筛选测试或独立代理评审。下一步在允许单独启动 OMP 后，使用隔离本机回环用例验证安装版，再在原生窗口从授权到收回做联调。工作树仍与原改动交织；本段不提交、不推送。
