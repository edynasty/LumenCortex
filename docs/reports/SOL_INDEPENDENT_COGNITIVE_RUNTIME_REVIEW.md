# LumenCortex Cognitive Core v1.0 — Sol 独立对抗性 Runtime 集成审查

## 最终状态

`FINDINGS_REQUIRING_REMEDIATION`

修复状态：`SELF_REMEDIATION_COMPLETE_PENDING_INDEPENDENT_VERIFICATION`（SOL-CR-001–003；独立验证结果单独记录）。
SOL-CR-004 是尚未修复的 P1 `OWNER_DECISION_SCOPE_BLOCKED`。因此本报告不授予
`INDEPENDENT_PASS` 或 `PASS_WITH_NOTES`。

### 结论

Carbon 已把 Cognitive Core v1.0 接入 LC 的真实 Go Agent Runtime 入口，且在单进程、串行 CLI 路径上调用链成立：`agent`/`resume` 打开统一 Engine，创建或检查 Session，启用持久 Cognition，Runtime 按当前维护状态构造工具集，六个认知工具进入模型请求；Experience 的提取、验证、采纳、应用、结果观察和反馈仍由 Core 负责。

这不是完整的“认知能力已证明”结论：

- `EnableCognition` 是项目数据库内的持久启用，没有 v1.0 Disable API；`LCX_COGNITION=0` 不是回滚开关。
- `LCX_COGNITION_AUTO` 默认关闭，认知事件记录和 Experience 终结仍可发生，但语义候选维护不会自动发生，除非显式运行 `cognition maintain` 或设置 `LCX_COGNITION_AUTO=1`。
- 已复现跨进程 P1：A 在 `LCX_COGNITION=0` 下检查到未启用后，B 启用同一数据库，A 随后仍可发出含 35 个工具的模型请求。CLI 层没有把检查与 Runtime 准入线性化；本轮不擅自改 Runtime/API/Schema。
- 正式 TB2 没有启动；Synthetic Stage C 只能证明本地入口和线缆行为，不能证明官方 Reward、模型能力或同条件学习收益。

## 审查范围与保护边界

- Core 基线：`c73d17359f5d9dd16ef88b0de4525862593fddaa`。
- Carbon 实施：`cb5e25a06806f89102faa1ed68243120892d52c4`。
- Carbon 候选：`ec2927297d727ccc6cbc63aacdfe9866c8971bd4`。
- Sol 修复提交：`aac9971ff53e6c3582494671a969592b87f20d94`，分支 `fix/sol-cognitive-runtime-review-20261117`。
- TB2 Harness：`3c0bc0eb462fd2044dfda51cd26d974721607fa2`。
- 独立 worktree：`wt/core-sol-cognitive-runtime-review-20261117`。
- 证据目录：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/`；该目录位于 Core Git 仓库外，不声称已提交。
- 未修改：Core `main`、Carbon worktree、Harness、Desktop、官方任务、Verifier、Reward、Sandbox、历史数据库和正式测试证据。
- 付费模型请求：`0`。正式 TB2 Trial：`0`。没有启动正式 TB2。
- LSP 未为本项目配置；调用链按源码、公开 Runtime API、SQLite 证据和可执行测试核验。

## 1. CLI 初始化与默认启用

### 已确认的调用链

`cmd/lcx-go/main.go` 只在 `agent`、`resume` 和会改变 Cognition 状态的 `cognition enable|maintain` 路径解析 `LCX_COGNITION*`。`health`、`sessions`、`session-delete`、只读 cognition 子命令和普通数据库管理不再被无关的非法认知设置阻断。

`agent` 路径现在是：预检 → 解析 Agent 选项 → `LCX_COGNITION=0` 时先检查持久状态 → `NewSession` → 启用 Cognition → 必要时清理这个新建且未启动的 Session → `RunAgent`。`resume` 先验证 Session 存在，再检查 Cognition 状态。`engine.Close` 仍由 CLI 统一 defer 管理。

### 环境变量真实语义

`strconv.ParseBool` 的语义适用于 `LCX_COGNITION`：

- 未设置：`true`，但只对 `agent`/`resume` 的 Runtime 入口生效。
- `LCX_COGNITION=true`：启用或复用项目数据库中的持久 Cognition。
- `LCX_COGNITION=0`：解析为 `false`。新数据库保持非认知工具目录（通常 29 个工具）；已经存在 `maintenance_state` 时 fail-closed 拒绝运行，不会删除持久状态，也不会假装关闭。
- `LCX_COGNITION_AUTO=1`：请求一次同步的、受同一绝对 Agent deadline 约束的维护 pass；不是后台无限循环。

这符合 Core v1.0 “Enable 持久、无 Disable”现状，但不是通常意义上的可逆单次开关。README 已记录该限制；不自行增加 Disable API。

### Sol-CR-001 与 Sol-CR-002

原始 red 证据：`logs/red_ec29272_cli_boundaries.log`。

- `SOL-CR-001`：非法 `LCX_COGNITION*` 原先阻断 `health`、`cognition status` 和隐私删除；修复改为按命令懒解析。`TestSOLCognitionSettingsDoNotBlockInspectionOrDeletion` green。
- `SOL-CR-002`：原先在 `NewSession` 前持久写入 `maintenance_state`。修复把启用移到成功创建 Session 后；启用失败只删除当前新建的未启动 Session，清理失败会显式返回。`TestSOLCognitionEnablementWaitsForSessionCreation` green。

## 2. 持久启用、关闭和并发语义

`runtime.(*Engine).EnableCognition` 调用 `EnsureMaintenanceState`，以项目数据库的单行 `maintenance_state` 作为持久权威。该状态跨进程、重启和后续 Session 保留；新的 `XDG_STATE_HOME` 可以选择另一份外部状态，但不会迁移、覆盖既有状态定位规则下的旧数据库。

`LCX_COGNITION=0` 在新数据库上是“不启用本次 Runtime”，在已启用数据库上是“拒绝本次运行”；它不是 Disable。这个产品语义必须在 UI/CLI 文案中保持显式，否则用户可能误以为 Cognition 已被关闭。

仍存在 `SOL-CR-004`：CLI 的 `CognitionState` 检查、后续 Session/Run 准入和 Runtime 在 `RunAgent` 内读取 `maintenance_state` 不是同一个跨进程原子操作。隐藏认知工具、轮询 SQLite 或增加 Disable API 都不能修复这个根因。需要 Owner 决定以下一类 Runtime 级契约：把单次 Run posture 与持久激活在线性化入口绑定；或者明确禁止同一项目的并发启用/opt-out 状态转换并由 Runtime 拒绝。该变更超出本轮 CLI-only 授权。

## 3. 维护生命周期

`CognitionOptions.Auto` 在 CLI `OpenContext` 中保持 `false`，避免 one-shot 进程在 `defer engine.Close()` 时与 Runtime 背景 goroutine 竞态。显式 Auto 路径由 `executeAgentRun` 同步调用 `MaintainCognition`，并且修复后先用 `AgentOptions.Deadline` 创建覆盖 Agent 与维护 pass 的 absolute deadline。

维护流程由 Core 负责：获取 lease；按 `cursor_revision`/`dirty_revision` 选取 source；受 byte/step/time 上限约束运行只读 `read_thread` maintainer；解析不可信输出；只使用宿主预先绑定的精确 assertion/check；在 lease、source revision 和当前状态仍有效时 CAS 提交候选、观察和 cursor；失败释放 lease、保留 dirty source 并记录错误。`MaintainCognition` 的取消路径也保留可恢复的 pending state。

这解决的是 CLI 生命周期竞态，不改变产品策略：默认 Auto 关闭意味着候选维护不会自动发生。已完成/失败顶层 Run 的 Cognition source 记录和 ordinary Runtime 的 proposal finalization 与 Auto 分离；Candidate maintenance、host-bound verification、Experience adoption/application 和后续复用不能混称为一次“已学习”。如果产品最终目标要求每次任务自动提取并验证候选，需要 Owner 单独批准默认维护的成本、模型调用和跨进程调度语义。

`SOL-CR-003` red/green：`TestSOLAutoMaintenanceHonorsAgentDeadline` 证明迟到 maintainer 被取消，原始 completed Agent result 保留，warning 可见，lease 已释放且 `cursor_revision < dirty_revision`。维护失败不改写原始 Agent 结果。

## 4. 六个认知工具的真实权限链

工具规格由 `internal/toolset/cognitive.go` 注册；绑定的 `CognitiveAccess` 由 Engine 按 Session/Run 注入，模型不能选择 Reader、Workspace、Project 或 Source identity。工具的 `Permission` 字段不是全部安全边界，实际执行继续经过 Runtime、Store、Scope、Fence、Evidence、approval 和普通 Tool callback。

| 工具 | 真实路径与约束 | 结论 |
|---|---|---|
| `read_knowledge` | 通过当前 Session 构造 Reader，按 Scope/Time/Evidence/visibility 读取；未知、冲突、过期和 source fence 保持显式。 | 只读；没有跨 Workspace 读路径。 |
| `recall_experiences` | `RecallExperiences` 使用当前 reader；结果逐项 `readExperience` 再记录访问；撤回/删除/版本不匹配拒绝或隐藏。 | 相关性不等于正确性；不会因 recall 自动增加成功率或晋升。 |
| `adopt_experience` | `adoptExperience` 重查当前版本、validated 状态、来源/消费者 Scope、条件和生命周期；记录当前 consumer/run 的 adoption。 | 采纳不是执行，也不是成功；不能自我批准。 |
| `apply_experience` | 必须有 active run callback；重查 current experience、adoption owner/version、conditions；创建 application receipt；每个 action 经普通 callback/tool policy/hooks/budget；最后立即检查 expected outcome 并结算。 | 未绕过 Governor/Tool policy/CAS/Fence；不重放历史 action。它标为 `MutatesWorkspace`，嵌套 action 仍由当前普通工具授权决定。 |
| `propose_experience` | 只写带当前 Session/Run 的 untrusted pending proposal；proposal 不能指定 source、scope、check、evidence、state 或 success。 | 没有真实终结 Run 和宿主绑定检查时不能成为 validated。 |
| `assess_cognition` | 调用 Runtime decision path，读取有限节点/依赖/peer，写不可伪造的 decision receipt；action 只表达 continue/gather/ask/defer/stop。 | 评估不授予动作权限，不是 Governor Apply。 |

`apply_experience` 是本次最重要的权限链检查点。沿 `CognitiveCall` → `apply` → `BeginExperienceApplication` → `caller.Call` → `FinishExperienceApplication` 追踪，未发现 CLI 集成绕过 callback、Scope、Evidence、CAS、Fence 或结果检查的旁路。

## 5. Experience 完整生命周期

当前实现的可证生命周期是：

1. 模型通过 `propose_experience` 提交不可信 proposal；Core 绑定真实 source/session/run。
2. 终结 Run 后 Core 提取并验证；没有宿主 check binding 时状态保持 `needs_evidence`，模型总结不被当作执行证据。
3. `adopt_experience` 只采纳当前 validated definition/version，并重新观察当前条件。
4. `apply_experience` 只接受当前 consumer 的 adoption，写 application receipt，逐个执行明确 action，保留 execution IDs 和 action digests。
5. 最后一个 action 结束后立即进行 expected-outcome check；后续 Run 改动不能反向冒充该应用的收益。
6. 结果是 `held`、`not_held` 或 `not_observed`；无真实执行、被拒绝、取消、未知检查和失败不会被写成成功。反馈不改变因果收益未测量这一限制。
7. 版本修订、source withdrawal、consumer deletion 和 fence 会使当前使用失效；历史观察保留在允许的隐私边界内，撤回 source 不会被召回为可用经验。

对应可执行证据包括 `TestCLICognitionSingleSessionLifecycleAndAuditSubcommands`、`TestCLICognitionCrossSessionClosedLoopNegativeLearningIsolationAndRecovery`、`TestExperienceFeedbackWithoutExecutionIsNotSuccess`、`TestCognitionCurrentReadReflectsBindingRevocation`、`TestCognitionPrivacySIGKILLRecovery`、`TestCognitionR2StateTransitionsPreserveHistory` 及 Runtime 的 application/freshness/recovery 套件。反馈测试在定向 cognition Runtime race 套件中通过；全量运行到该测试刚开始时触发整个 runtime 包的默认 10 分钟 deadline，不是该测试自身等待了 10 分钟，不能据此确认 SQLite 死锁。

## 6. SQLite、Scope、隐私和恢复

Core 的 Cognitive schema 顺序是 migration `0014`–`0017`，`PRAGMA user_version` 为唯一 schema authority。持久状态、source cursor、lease、candidate、observation、native graph、decision、application 和 finalization 使用同一 SQLite，写入事务不执行模型/Git 工作；Store 层执行 revision/CAS/Fence 检查。

独立审查没有修改数据库或历史证据。已有 race/Runtime 证据覆盖 WAL/SHM 重启、SIGKILL 后恢复、lease 释放、source withdrawal、consumer privacy、Scope narrowing、跨 Session isolation 和 unknown/conflict 状态。Synthetic DB 的实际只读检查为 `user_version=17`、`maintenance_state=1`、`dirty_revision=2`、`cursor_revision=0`、无 lease；这与“记录已发生、候选维护尚未完成”一致。

## 7. TB2 入口和产物核验

只做静态/本地 Synthetic 核验，没有正式 Trial：

- `bench/run_tb2.py` 解析到 canonical sandbox entry；adapter 解析到 Harness `3c0bc0e` 的 `benchmark_agent.py`。
- Carbon binary SHA-256 为 `2e532b156053e0a7de710ef19fa3179b846edfd6f9b29416d40f2ac3b9698a76`。
- 用固定 Go `1.23.12`、CGO、`--network none --pull never` 从 ec29272 git archive 重建，得到完全相同的 SHA 和字节；证据 `logs/carbon_artifact_rebuild.log`、`build/carbon_artifact_comparison.sha256`。
- Synthetic wire 请求包含 35 个工具，其中六个认知工具全部出现；对照 c73d173 为 29 个工具。证据 `stage-c1-inspection.json` 和 `stage-c-container-cognitive-events.json`。
- Adapter 将 `XDG_STATE_HOME` 放在 container 内独立 `/tmp/lcx/state`，收集 Trial state；secure Docker 禁止普通 host mounts、固定 admission port、默认拒绝网络和参考答案扫描。该隔离由源码和 Synthetic 入口验证，不等于四题官方运行。
- Synthetic provider 是 loopback SSE，结果写的是 `NATIVE_SYNTHETIC_VERIFIED`；`paid_requests=0`、`official_verifier=0`。不得把 Synthetic reward/verified delivery 写成官方 TB2 成绩。

保留一个重要 provenance 限制：Synthetic `entry-provenance.json` 的 `runtime_core` 字段仍为旧的 `937e16177b1e73334c0912199eb835703615aa91`，虽然 `stage-c1-inspection.json` 标记 ec29272 且 binary 与 ec29272 可复现构建完全同字节。正式 TB2 必须新建 Owner 授权的 cohort、`CORE_BINDING.json` 和与实际 binary 一致的 provenance；本轮不修改 Harness 或启动正式 Trial。

## 8. Carbon 原 Findings 复核

| Finding | 独立结论 |
|---|---|
| `CC-TB2-001` | 真实存在于 c73d173：CLI 未启用，wire 为 29 工具且无 cognition state。Carbon 在 ec29272 接入 `OpenContext`/`EnableCognition`；独立 default-on 与 35-tool 证据支持该修复，但它不解决 SOL-CR-004。 |
| `CC-TB2-002` | 原候选已启用数据库上的 opt-out 暴露及 one-shot Auto/Close 生命周期问题有原始源码/测试线索；Carbon 将 opt-out 检查放在 NewSession 前、将维护改为同步。串行拒绝路径与同步维护回归通过，但不覆盖 SOL-CR-002 的 enabled-mode 初始化副作用、SOL-CR-003 的绝对 deadline 或 SOL-CR-004 的并发激活，因此不能扩大为完整关闭语义 PASS。 |
| `CC-TB2-003` | 不是 CLI 代码缺陷，而是 canonical Harness 的 Core SHA/cohort authorization gate。历史 c73d173 cohort 保持不变；正式运行 ec29272 需要新的 Owner authorization/binding。 |
| `F1` | 已由 ec29272 修复并有 red/green：`cognition enable|maintain` 在 `LCX_COGNITION=0` 下拒绝。 |
| `F2` | 已由 ec29272 修复并有 red/green：不存在 Session 的 resume 在 Cognition enablement 前拒绝。 |
| `F3` | 已由 ec29272 修复并有 CLI 参数 red/green：空 Session、重复 flag 和 flag-prefixed value 被拒绝。 |
| `F4` | 已由 ec29272 增加严格错误断言和 subprocess coverage；CLI normal/race 均通过。 |

## 9. Sol Findings 与处置

详细机器可读记录见 `docs/reports/SOL_FINDING_LEDGER.json`。

| ID | 级别 | 当前处置 |
|---|---:|---|
| `SOL-CR-001` | P2 | CLI-only 修复已提交 `aac9971`；green 已通过；等待不同 reviewer 的独立验证。 |
| `SOL-CR-002` | P2 | CLI-only 修复已提交 `aac9971`；真实 SQLite trigger red/green 已通过；等待独立验证。 |
| `SOL-CR-003` | P1 | CLI-only deadline 修复已提交 `aac9971`；loopback cancellation、原结果保留和 lease settlement green 已通过；等待独立验证。 |
| `SOL-CR-004` | P1 | 确定性反例已复现；无安全的 CLI-only root fix；`OWNER_DECISION_SCOPE_BLOCKED`，不能进入正式 TB2。 |

发现者拥有并实施了 SOL-CR-001–003 的修复；在独立 reviewer 完成前，这些修复只标记 `SELF_REMEDIATION_COMPLETE_PENDING_INDEPENDENT_VERIFICATION`，不自授 Independent PASS。

### 独立验证状态

本轮启动了两个不共享修复文件的 `reviewer` 验证 job：`CliBoundaryVerifier` 负责 SOL-CR-001/002，`MaintBoundaryVerifier` 负责 SOL-CR-003。两者都在源码读取和测试启动前，由实际路由 `local-anthropic/combo/claude-opus-5-5` 连续重试后收到 `503 No available accounts: no available accounts` 并终止。没有独立审查结论、没有独立测试结果，也没有 reviewer 修改源文件；失败回执见证据目录的 `INDEPENDENT_VERIFICATION_ATTEMPTS.json`。运行元数据确认两者 `resolvedModelIsFallback=false`；没有成功执行的模型审查，不能称作 Opus 独立 PASS。

因此 SOL-CR-001–003 的状态仍是“自验证完成、独立验证未完成”，不是独立 PASS 或独立 FAIL。该限制是 reviewer 账户可用性问题，不是对修复正确性的额外证据。

## 10. 验证记录

通过：

- `go test -count=1 -v ./cmd/lcx-go/...` — PASS，29 tests。
- `go test -race -count=1 -v ./cmd/lcx-go/...` — PASS，29 tests。
- `go vet ./cmd/lcx-go/...` — PASS。
- `go build -o .../build/lcx-go ./cmd/lcx-go/...` — PASS。
- `go test -race -count=1 -v ./runtime -run '^(TestCogniti|TestCognition|TestExperience|TestCompletion)'` — PASS，119 tests，包含 Experience/maintenance 相关回归。
- `go test -race -count=1 ./internal/session ./internal/knowledge ./internal/cognition ./internal/toolset ./internal/migrate` — PASS。
- ec29272 固定离线重建 — PASS，输出与 Carbon artifact 字节一致。

未通过/限制：

- `go test -count=1 -json ./...` — exit 1。已观察到 2,582 个 individual test/subtest PASS、41 SKIP，42 个测试包 PASS，runtime 包在累计 600.782 秒时触发默认 `-timeout=10m`。当时 `TestExperienceFeedbackWithoutExecutionIsNotSuccess` 刚运行约 0.16 秒，栈位于 fixture 的 SQLite open/exec；证据不能证明它挂死或发现新的 SQLite 缺陷。原始日志：`logs/core_test.log`；定向 Runtime cognition race 随后完整通过。全量未完成，不声称 PASS，不重跑全量或改代码掩盖该结果。
- `go build ./...` — PASS。
- `go vet ./...` — PASS。
- 未运行真实模型、付费请求、官方 Verifier、正式 TB2 或真实 Reward。

## 11. Owner 决策与正式 TB2 建议

### 必须决策

`SOL-CR-004` 需要 Runtime 级方案和独立修复审查：

1. 在 `RunAgent` 准入处以一次数据库/运行锁线性化“本次 Run 的 cognition posture”和 `maintenance_state`，使 opt-out 不会在检查后被另一个进程激活；或
2. 明确规定同一 Workspace 的启用/关闭转换不能与 Agent Run 并发，并由 Runtime 以可观测错误拒绝冲突，而不是由 CLI 轮询猜测；或
3. Owner 接受当前语义，仅把 `LCX_COGNITION=0` 定义为非并发环境的 best-effort opt-out，并在产品文案中明确，不得称作跨进程 fail-closed。

本轮不选择、不实现以上 Runtime/API/Schema 方案，不增加 Disable API，不绕过真实 gate。

### 正式 TB2 建议

当前建议：`BLOCKED / DO NOT LAUNCH`。原因不是缺少付费额度，而是：

- SOL-CR-004 的 P1 跨进程工具暴露边界未解决或未被 Owner 明确接受；
- Synthetic provenance 仍携带旧 runtime core 字段，正式运行需要新 cohort/binding；
- 全量 Core normal gate 未完成（runtime 包累计 10 分钟超时）；定向 Cognition race 通过，但不能替代完整 gate。该超时是验证覆盖限制，不是已确认的 SQLite 产品缺陷。

在 Owner 处理上述边界并建立新的精确授权 cohort 前，不启动正式 TB2、不修改历史账本、不写入官方 Reward。

## 12. 证据索引

- Red：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/logs/red_ec29272_cli_boundaries.log`
- CLI green：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/logs/green_cli_boundaries_final.log`
- CLI race：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/logs/cli_race.log`
- Core timeout：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/logs/core_test.log`
- Runtime cognition race：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/logs/cognition_runtime_race.log`
- Store/tool race：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/logs/cognition_store_tools_race.log`
- Cross-process counterexample: `bench/evidence/cognitive-tb2-runtime-sol-review-20261117/sol_optout_counterexample_test.go`
- Stage C wire/DB evidence：`bench/evidence/cognitive-tb2-runtime-integration-audit-20261117/stage-c1-inspection.json`、`stage-c-container-cognitive-events.json`
- Artifact rebuild：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/logs/carbon_artifact_rebuild.log`、`build/carbon_artifact_comparison.sha256`
- Artifact/SQLite inspection receipt：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/TB2_ARTIFACT_INSPECTION.json`
- 独立验证失败回执：`bench/evidence/cognitive-tb2-runtime-sol-review-20261117/INDEPENDENT_VERIFICATION_ATTEMPTS.json`
