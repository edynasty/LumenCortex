# Host Contract：Desktop 实际基线补充设计

状态：PROPOSED_SUPPLEMENT；仅研究和文档授权。继承 ADR-0026 及已冻结 HP-01..24；不重签 Owner 决策、不修改候选生产实现、不将待审 HP-P1 标记为 VERIFIED。

## 1. 事实与目标

Desktop 5721539（Tree cff03ffb6b4250b770c650a7572b9b1cba37fc40）已经提供真实 UI 边界与行为基线。旧 Core 参照为 618034763c447570b7d0cf207fa6fd5b04406a8c（与 RC3 分叉）；RC3 为 d0e631d4830ee82b2f1e91bc1367e8b1915928da；当前 Host 候选 e1b169e7ae6d69a9bf35dd12bd0d85ff516b581c，代码 6a826de1c11eda2f292ee59e2ae3a47f0b4358c5。Desktop 报告的“HP-P0 未冻结”是当时事实，不是当前状态。原报告和原冻结包保持不变。

191 个绑定、177 个有生产调用者、14 个无生产调用者、5 个事件；127 个绑定暴露 179 个 Core 命名类型，其中 89 个来自 internal。当前 Host 方法目录为 25 个；不能把 Wails 绑定数当作 RPC 需求数。详见 [逐绑定覆盖矩阵](DESKTOP_CONTRACT_COVERAGE_MATRIX.md) 与 [JSON](DESKTOP_CONTRACT_COVERAGE_MATRIX.json)。

目标是客户端依赖稳定领域行为、类型和权限，而非 API 数量。Desktop 原生窗口、菜单、文件框与 UI 偏好继续归 Desktop；Core 负责可信路径、文件读写权限、任务和运行状态。现有 7 个纯 Desktop 绑定不迁移；7 个 Desktop+Host 绑定拆分原生交互与 Core 用例；5 个 terminal 绑定按 HP-16 迁移资源所有权。14 个无调用者只作兼容盘点，不自动删除，也不为其机械创建 RPC。

## 2. 批量决策补充（基于已冻结决策）

以下 HB-S01..08 为新增细化建议，不是替代 HP-01..24 的第二套架构。每项均推荐 A；需 Owner 确认新增工作范围后才实施。原先的成熟 ADE 源码研究仍适用，不重新调研上游。

### HB-S01 — HP-05/22/23/24：完整产品用例的阶段归属

- 当前：HOST_CONTRACT_V1_FREEZE 和 methods.go 仅有 25 个方法；不少现有 Desktop 能力列为 not in v1，无阶段归属。Desktop 迁移清单要求 M-01..15 全部有目标。真正缺的是语义与验收归属，不是 191 个 RPC。
- A（推荐）：保留单一 Host Facade，增加 HP-P1C 契约兼容补齐门槛（拟议的 P1 增量，不新建第二套 Runtime），之后按 P2/P3/P4 领域包增加向后兼容能力。每个生产用例必须在 P5 前由公共契约覆盖，或有明确的非 Core 原生归属/Owner 批准下线；未覆盖能力在迁移期间不假称可用。
- B：当前 25 个方法即完整产品 API，遗漏的永久调用 Runtime。C：机械包装所有 Wails/Engine/Supervisor 方法。拒绝 B/C。
- 收益：保护产品完整性，控制新增范围；代价：需冻结新语义、增加真实行为回归，不能马上全量切换。依据：T3 contract package、Codex App Server、OpenCode 单一服务图的既有源码研究。依赖 HP-05/06/22/24；门槛：全量覆盖矩阵、现有调用者不丢功能、P5 无 Runtime bypass。
- 影响：P1C 先做 WS/SES/APR/PERM/事件最小充分路径，不将 191 个绑定全塞入 P1；P2 入口依赖 P1 独审 + P1C 正式批准与验收。

### HB-S02 — HP-05/06/08/10/11：嵌套 JSON 也是公共契约

- 当前证据：hostapi/types.go MessageView.Content 为 Core 原始 JSON；hostapi/workspace.go TaskStateView.State/Notifications 为 RawMessage，host/handlers.go handleTaskState 直接 Marshal(ts.State/Notifications)；host/events.go envelope 直接赋 e.Data 和 Core SchemaVersion。类型隔离测试不能单独证明嵌套语义隔离。Desktop 的 15 个绑定漂移正是这种问题。
- A（推荐）：外层 DTO 和 UI 消费的嵌套投影同时版本化。Message projection 明确 user input、assistant、tool call/result、runtime notice、task-result、unknown、withheld/omitted 的不同语义；Task view 明确 task、note、pending edit、opaque revision、notification identity/generation、ACK 与 disposition；event data 按已承诺事件种类定义稳定最小 payload，其他只作不可解释的有界数据/提示。Core marshal 只能位于映射内部，不能把未审定的存储字节直接当稳定投影。保留事件详情按权限显式查询。schema/fixture 覆盖嵌套形状、null/omitted、未知变体、历史数据和红测。
- 现有 1.0 方法和 fixture 不静默改变；若能以相同 JSON 形状映射则保持，新增投影用协商的 additive 字段/方法和 capability。若证明冻结前候选语义必须修订，提交显式 pre-release amendment，核实尚无已交付旧客户端，Owner 批准后才更新 fixture；不能用“没发布”无限绕过冻结。
- B：只冻结外层 envelope；C：所有数据改成不受版本约束的 any。拒绝。成本：Core 维护投影与 fixture；风险：漏掉动态字段/隐私语义。参考 Codex public DTO、T3 持久事件。依赖 HP-04/05/06/08/10/11；P1C，G01..07/G20/G21/G22。Go import 无内部类型不等于 wire 无内部耦合。

### HB-S03 — HP-02/12/13/18：准入约束、取消与 mutation receipt

- 当前证据：Desktop backend/runtime.go 的 AgentConfig/agentOptionsFor 传 MaxSteps、MaxToolCallsPerStep、MaxTokens、Temperature、ToolDenylist、Delegation、Debug，Interactive=true；现有 StartExecutionRequest/admitStart 只传 Input/Agent/Model/Effort/Policy/Interactive。Desktop 读取 .lumencortex/tool-permissions.json 后与每次启动 denylist 合并。当前 facade 未接这个策略来源。若直接替换 adapter 会丢约束，PERM-01 不可推定通过。host/handlers.go admitStart 使用 context.WithoutCancel(ctx)，未证明准入前取消与持久提交的精确边界。execution.cancel 的可空 RunID 路径调用 Cancel；非空时 CancelRun 只在该 session 活跃 run 匹配时取消，不能替代闲置父线程 CancelSubtree。目录把 cancel 标为 idempotent，空 precondition 重送有误取消后继 run 的风险，须独审核实。
- A（推荐）：公共 start 接受明确的用户 intent 和收紧的 limits（预算/steps/tool 次数、denylist、delegation、模型/effort/交互模式），server 从配置、principal、已有契约计算有效权限，拒绝未知/未协商约束，不接收内部 grant/allowlist/launch credential；调试、附件等以能力扩展，不默默丢弃。保留一次性 durable admission 的真实原子提交点；准入前 request 可取消，准入后 daemon owner 接管原期限。为 Run stop 与 Session/subtree stop 定义不同显式意图，后者覆盖 idle parent 有活动子孙，按 Core 原取消级联和 epoch/fence 审核；不能把旧 Run 的 cancel 自动转为无绑定 cancel。
- P1C 验证 Embedded 约束和 scoped stop；P2 durable receipt 统一覆盖有副作用且响应丢失后不可安全盲重试的命令（包括 create/delete、审批、后续 git push 等），绑定 principal/workspace/method/intent/command identity，原 outcome_unknown 不改写；已有可安全重复操作也必须有正确 scope/CAS 语义。旧非幂等方法保持“未知须权威读取，不能盲 resend”；新增 receipt-aware 方法/能力后客户端协商使用，不能在握手时默认降级。P3 子任务/Hub 命令复用现有 receipts/ledger。
- B：将 AgentOptions 原样暴露，客户端自行补权限；C：所有命令无差别自动 retry。拒绝。收益：PERM-01/02、SES03 和 ADR-0025 不退化；代价：持久准入接缝和跨连接测试。参考 T3 command receipt、OMP owner generation；依赖 HP-02/12/13/18；G09..12/G14/G20/G23。

### HB-S04 — HP-09/13/15/20：审批、配置和错误的真实权威

- 当前证据：Desktop App.GetWorkflowSummary/ApproveWorkflowGate 返回 any，App.ApproveWorkflowGate、ResolveThread、AcceptCheck 写死 desktop-user。Core host/handlers.go 的 checks.get/approve 对应 Engine.CheckApprovalState/ApproveChecks（项目 check-set digest），不是 Engine.SessionChecks/AcceptCheck（session 检查结果）或 Engine.ApproveWorkflowGate（人工闸门）。不得用名称相似的 RPC 代替。PERM-01 设置路径是 Desktop backend/tool_permissions.go 的工作区文件；26 个哨兵与前端错误文本匹配说明错误接口仍不稳定。
- A（推荐）：三个批准用例分别定义 typed view、目标身份和当前 digest/version/epoch 前置条件：项目检查集批准、session 检查结果接受、workflow human gate 决定；Task resolution 用当前 task-state revision；server 从认证 principal 派生 actor，Core 重新核验所有事实。P1C 补 APR-01、session check acceptance 和 tool-policy read/update 最小契约；P3 补 Task resolution/其余任务。配置 P2 单 writer 负责 scope、schema 版本/摘要、冲突、trust、provider/agent/skills/MCP 配置（运行时 reconcile 在 P3/P4），禁止 Desktop 直接改 Core 配置。工具禁用文件保持兼容或明确原子迁移，迁移完成前不得有两个写者；per-run denylist 只收紧。凭证按 HP-20 复用 FileCredentialStore/resolver，Host 返回状态、写入、删除，不读回原值；WebView 输入短暂存在仅用于提交，不保留在状态、日志、receipt、事件或诊断中。连接认证 secret 与 provider secret 分离。错误映射使用稳定 code+retry+结构化 refusal，不按文案识别，不漏原始 provider 响应。
- B：一个通用 approve(any)；C：维持 Desktop actor 和 config 直接写；拒绝。收益：真实权限边界与兼容错误；风险：已打开页面的 stale approval、双 writer 丢更新；代价：typed gate/check DTO 和冲突测试。参考 Codex 批准请求、Orca permission gate；依赖 HP-09/13/15/20；G03/G12/G14/G20/G21/G24。

### HB-S05 — HP-08/10/11/22：未知状态和事件的保守语义

- 当前：frontend/src/lib/session-phase.ts 的 unknown 分到 completed 文件夹，图标/tone 为 idle；reviewReady 对除 created 外的状态未排除 unknown；现有模块 2 视觉规则冻结。HP-08 要求 unknown 不等于成功/idle。当前 Tracker 对高 schema 进入 readonly；同 schema 的未知 type 只 refresh；required 与 optional 必须有可靠区分。
- A（推荐）：unknown 独立中性“未知/待核验”分类，不进入 completed/idle/ready-for-review 计数，不自动派生停止/继续/审批资格。现有视觉风格不重做，这一有意产品语义变化单独记录 Owner 批准。事件元数据或协商目录明确 required/optional；不认识的 required 或不可判定安全性的事件保守 readonly/resync，只有完成权威重读且必需能力兼容才解除，不能 Reset 后盲写。optional/非关键 hint 可忽略或刷新；gap/expiry/received vs applied cursor 明确、代次过滤、跨 Engine 权威读收敛。禁止私有推理/secret/raw provider echo。
- SES-02 现有行为是最终消息持久化后重读，不要求文本增量。HB-STREAM-01 只记录候选 future optional live text capability；不把它当已存在功能或本期回归，不将 live delta 当权威历史。需要产品新增实时文本时单独授权，序号/有界/最终重读验收。
- B：未知归已完成，依赖字符串匹配；C：所有事件都要求 durable exactly-once。拒绝。收益：未知不会误授权/显示成功；代价：局部 UI 分类变更及事件 fixture。参考 T3 replay、OpenCode volatile events；依赖 HP-08/10/11；P1C 定义语义，P3 完成重连/收敛，G05..08/G20/G21。

### HB-S06 — HP-02/14/16/17/19：生命周期和本地资源

- 当前：Desktop backend.Runtime 切换 Engine 与 App.shutdown 停旧 Run/PTY；terminalManager 自有 PTY（最多 8）；LSP/DAP 现有 Core 宿主 API。LIFE-01/02 是 EMBEDDED_ONLY，不是 Daemon 目标。TAB-01 已冻结“Tab 是视图”。
- A（推荐）：Embedded 保留现有行为及提示直到切换；Daemon 准入后切项目/关窗/退出/kill 仅 detach，释放订阅和 client controller，不停止 run。新 App 重连同一 session/run/epoch，旧窗口无后续事件；显式 Stop 与 daemon stop/drain 另行处理。P2 单 workspace 真进程断连，P3 多 workspace 切换/隔离，P4 PTY/LSP/DAP/Notebook/Eval 资源迁移。PTY host 实际复用终端代码的可移植部分，保留有界数量/字节环，generation+writer lease+offset，断连输入不重放；退出资源不是 tab close。DAP 控制租约与 debug/target generation、暂停/恢复权限、失联不自动 continue；LSP workspace 服务生命周期与未保存 buffer 分开，先支持磁盘态。CORE-REQ-06 未保存 overlay 按原授权独立推进，不假称已有。P4 核验每个资源 inventory、终止、空闲回收、crash/upgrade 的真实边界。
- B：保留 LIFE-01/02 为 Daemon invariant；C：承诺所有 PTY/调试进程跨 daemon crash 无条件保活。拒绝。收益：后台 Agent 与产品窗口解耦；代价：资源 owner 迁移和真实平台验收。参考 OMP unit/FD、Codex 分资源断连；依赖 HP-02/13/14/16/17/19；G09..12/G15..20/G22。
- 文件能力：Core RC3 已包含 96c03ad 合入的 host read（runtime/workspace_file.go 与 6180347 内容一致），P1 files.read 验证读、路径 guard、revision、大小与 binary 语义。CORE-REQ-02 写入仍未授权；编辑器保持只读，既有 lease/evidence 查询可以契约化，但不得据此新增保存或绕过 CAS。CORE-REQ-06 同样不被本补充授权。

### HB-S07 — HP-03/15/21/24：插件与贡献点

- 当前：Desktop 0eb6eed 已重构内置 views 为 workbench contributions；现有 plugin import 来源依赖 Core enablement。新 registry 不能变成第二套插件安装/启用权威。
- A（推荐）：保留 Desktop 内置 contribution registry 与现有 Core Plugin Registry。版本化声明描述同 pluginId 的贡献，typed Host action 引用经过认证的 capability；Core desired/observed generation 为权威，Desktop 只呈现贡献和可用状态，disable/uninstall 撤销 action、订阅和后台资源并报告 draining/failed。首版 Data/Declarative + 现有受信能力，不开放任意 executable 或把进程隔离说成沙箱。原生 UI renderer 受可信宿主管理；权限不来自 manifest 自我声明。内置 views 的顺序、图标、a11y、命令 id 保持；未知 required contribution 预检拒绝。
- B：另建 Desktop 插件 registry 的后台 enablement；C：通过 WebView/worker 任意访问凭证、Core DB/Engine。拒绝。参考 Orca/Paseo/VS Code 原研究；依赖 HP-03/13/15/21；P4，G13/G14/G16/G20/G24。

### HB-S08 — HP-22/23/24：兼容测试矩阵与单路径迁移

- 当前：Desktop 基线有真实 Core Go tests、前端 bridge 替身、Playwright 整壳替身和既有打包探针；HP-P1 的 frozen Go client fixture 与 Core 测试没有运行真实 Desktop Adapter。两类证据不能替代。
- A（推荐）：继承真实旧 Desktop 基线和原始失败；迁移分为 contract projection、Embedded adapter 同行为、daemon transport 同一 fixture、真实旧客户端与新 daemon、最终打包 App。每次仅一个实际 owner；过渡期尚未迁移的能力在同一个可信 Embedded backend 集中，不设置“Host 拒绝时直调 Runtime”的 fallback，不得在 Daemon profile 使用 legacy backend/数据库/配置旁路。最终 HP-P5 必须关闭所有有生产调用的 Core-dependent row 或取得明确产品下线决策。旧绑定兼容由 Desktop adapter 映射，不把 Wails DTO 当公共 Core schema。原版 fixtures 保留，任何预期语义变化有独立批准/新断言与负向证据，不能用 regenerate 使旧失败消失。
- B：编译即兼容；C：无限维护两套生产 runtime 路径。拒绝。收益：可以稳定推进 UI、真正解耦；代价：保存旧 binary 和 native 行为矩阵。参考 T3/Codex 协议 fixture、VS Code extension API；依赖 HP-22/23/24 与 HB-S01..07；G01..24 按阶段验证，最终单次完整 L4。

## 3. 契约演进约束

公共产品版本仍遵守 Core/Desktop 同版本；Host/Wire/Plugin 独立兼容窗口。现有 v1 请求 strict decode，不允许发送旧端未知安全约束：新增字段/方法必须通过 minor+capability 明确协商，旧 server 无能力时拒绝该用例而非移除安全字段后重试。错误码和未知状态不改义。新增功能不意味着改变既有 permission/recovery/sandbox 边界。公开 Cognitive 是可消费投影，不是 Engine/Context Pipeline 对象。

## 4. Owner 集中确认

推荐 HB-S01..08 全部 A；其中实质新增授权仅两类：
1. 批准 HP-P1C 工作包与 P2/P3/P4 剩余产品用例的阶段归属（不是本轮生产实施授权）；独审先对精确 P1 给结论，后续统一批准实施及验收。
2. 允许 HB-UNK-01 从旧“completed”归类变成中性待核验；HB-STREAM-01 不作为当前必需功能。两项有意产品语义变化不得默默更改原 UI 测试。

其余是现有冻结安全/架构原则的明确化。不能重新打开 RC3 七项 Finding；不能将本补充算作 P1 或 Daemon 通过。
