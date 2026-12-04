# 33 — EXP-002-R Opus 最终系统审查 Finding 统一处置台账

- **当前状态**：Owner 已接受 [`GATE_A = PASS`](35-exp002r-gate-a-final-acceptance.md)。见 [§7 最终 Finding Register](#7-最终-finding-registerowner-验收)；§1–§6 是 `22feeeed` 时的实施历史，不覆盖最终处置。
- **历史候选**：`fix/exp002r-opus-final-findings` @ `1dabb8b8a1178304f39fefe3b0437065ed4679ac`（Tree `c0a5650072998cca15340e6bb3d586f393f1d9f1`）+ 文档交付 `22feeeed8e98d63d9783c828cd870c9255f80453`（交接见 [34](34-exp002r-opus-final-fixes-handoff.md)）。工作树 `wt/exp002r-opus-final-fixes`。
- **基线**：`fix/exp002r-final-local-closure` @ `dc4d48eefc91e2ac7a474e41fccab609b64da063`（Tree `72c42e492ba7f80359dc9be0134b848cede79388`）；Opus 探针作为回归基线提交为 `288d0d51`
- **审核来源**：Opus 5.5 最终系统审查 `review/exp002r-opus-final-acceptance-dc4d48ee` @ `ae94b2b9`（`FINAL_FINDING_LEDGER.md` 19 项原始编号，逐字保留）；Astra 最终定向复验（20 题 Verifier 超时矩阵启动竞争）；Carbon 最终科学回归签发（参照，不改写）
- **Finding Owner / 实施者（实际执行模型）**：集成方与全部 6 个切片代理（`GitTrustFix`、`SandboxDenialFix`、`ProviderWireFix`、`BudgetLedgerFix`、`LifecycleIttFix`、`VerifierMatrixSync`）均为 `local-anthropic/combo/claude-opus-5-5:high`（按 Owner D-2）。本轮没有任何 GPT-6.2 Sol 或 Gemini 调用参与实现，因此二者仍是未参与方。
- **红线（保持）**：`EXP-002-R = NOT_READY`；`AllowPaidNetwork = false`；`StatisticalClaimAllowed = false`；Stage 1 恢复禁用；`ID-10 = PRODUCTION_BLOCKER_OPEN`；`COG-EXPERIENCE-STEP-DEADLOCK = OPEN`；生产集成 `BLOCKED`；本轮 0 次真实 Provider 请求、未读取任何 Key

## 1. 分类口径

| 代码 | 分类 |
|---|---|
| SEC | 安全阻塞 |
| EXEC | 执行正确性阻塞 |
| SCI | 实验科学有效性阻塞 |
| BUDGET | 预算阻塞 |
| PREFLIGHT | 在线验证前置条件 |
| ENG | 非阻塞工程改进 |
| LIMIT | 已接受研究限制 |

状态值：`FIXED_PENDING_REVERIFY`（代码已改，待独立复验）；`DOC_FIXED_PENDING_REVERIFY`（只改文档，待独立复验）；`OPEN_REGISTERED`（未修复，已登记为门禁）；`DEFERRED_STAGE2`（按台账延期）。

## 2. 19 项原始 Finding 处置矩阵

证据路径相对 `experiments/EXP-002-R/opus-final-fixes/`；`raw/final/full-race-1dabb8b8.txt` 是候选 `1dabb8b8` 上的全量 `-race` 结果（所有列出的测试均 PASS）。

| # | Opus ID | 原严重度 / 分级 | 本轮分类 | 处置 | 提交 | 测试与证据 | 状态 |
|---|---|---|---|---|---|---|---|
| 1 | OPUS-FINAL-SANDBOX-03 | P1 / BLOCKS_PROVIDER_PREFLIGHT | PREFLIGHT + EXEC | D-1：请求显式携带 `"thinking":{"type":"disabled"}`，删除 effort 字段，计量白名单只放行该精确取值 | `7f6af2f4`、`345beab7` | `TestOpusFinalSandbox_Red_ThinkingModeToolRoundTrip` FAIL→PASS（`raw/provider/red-before.txt` → `red-after.txt`）；`TestBuildOpenAIChatRequestRequiresExplicitDisabledThinkingAndBound`；[slices/PROVIDER.md](experiments/EXP-002-R/opus-final-fixes/slices/PROVIDER.md) | `FIXED_PENDING_REVERIFY` |
| 2 | OPUS-FINAL-SANDBOX-04 | P2 / BLOCKS_PROVIDER_PREFLIGHT | PREFLIGHT | 独立冻结配置 `preflight-config.json`（2 次、串行、非流式、`max_tokens=256`、思考关闭、0 重试/fallback/恢复）；发送前逐字节比对授权请求，合并工具描述后重钉哈希 | `7f6af2f4`、`345beab7` | `TestPreflightConfigAndByteDriftRefusedBeforeDial`、`TestPreflightRequest2InputCapRefusedBeforeSend`、`TestPreflightHiddenFieldNamesMatchParser` 等 9 项（`raw/provider/preflight-tests.txt`、`preflight-frozen.txt`） | `FIXED_PENDING_REVERIFY` |
| 3 | OPUS-FINAL-PREFLIGHT-01 | P2 / BLOCKS_PROVIDER_PREFLIGHT | PREFLIGHT | 独立、默认锁定的 `cmd/exp002r-preflight` + [Runbook](experiments/EXP-002-R/PROVIDER-PREFLIGHT-RUNBOOK.md)；只对本地 TLS 模拟 Provider 测试 | `7f6af2f4` | `TestCLILockedByDefaultAndSingleEvidenceFile`、`TestCLIRunThenOfflineVerifyWithoutCredentialLeak`、`TestPreflightLockedAndMismatchedAuthorizationRefuseWithZeroDials`、`TestPreflightCredentialEchoIsRedacted` | `FIXED_PENDING_REVERIFY` |
| 4 | OPUS-FINAL-LIFECYCLE-01 | P1 / BLOCKS_STAGE1_LIVE | EXEC + SCI | 臂截止不取消在途请求；响应结算后才检查截止，过期则不执行其工具；六类原因分离；未运行任务/臂显式登记；不完整运行非零退出 | `a98f2c47` | `TestOpusFinalLifecycle_Red_ArmDeadlineDuringInFlightRequestHaltsSiblingArms` FAIL→PASS（`raw/lifecycle/opus-lifecycle-before.txt` → `-after.txt`）；`TestLifecycleITT_*` 10 项（`raw/lifecycle/lifecycle-itt-new.txt`）；[slices/LIFECYCLE.md](experiments/EXP-002-R/opus-final-fixes/slices/LIFECYCLE.md) | `FIXED_PENDING_REVERIFY` |
| 5 | OPUS-FINAL-SNAPSHOT-01 | P1 / BLOCKS_STAGE1_LIVE | SEC | 宿主 Git 查询只在临时 `GIT_DIR`（恒定宿主配置、仅复制数据）中运行；Agent 文件工具与 Seatbelt 拒写 `.git` | `75292ccb`、`1dabb8b8`（测试时序修复） | `TestOpusFinalSnapshot_Red_HostGitExecutesAgentFsmonitor`、`_Red_EndToEndPreforkFsmonitorHostExec`、`_Red_AgentToolsCanRewriteGitConfig` FAIL→PASS（`raw/gittrust/red-before.txt` → `red-after.txt`）；`TestGitTrust_*` 4 项（`raw/gittrust/gittrust-count3.txt`）；[slices/GITTRUST.md](experiments/EXP-002-R/opus-final-fixes/slices/GITTRUST.md) §10 | `FIXED_PENDING_REVERIFY` |
| 6 | OPUS-FINAL-SANDBOX-01 | P1 / BLOCKS_STAGE1_LIVE | SCI | 由可信宿主状态确定的结构化 `Disposition`；单进程策略拒绝不参与 $t^*$ 与先例匹配；三臂同一规则 | `c129549c` | `TestOpusFinalSandbox_Red_ForkDenialNotDomainFailure` FAIL→PASS（`raw/sandbox/before-red.txt` → `after-green.txt`）；`TestSingleProcess*` 5 项；[slices/SANDBOX.md](experiments/EXP-002-R/opus-final-fixes/slices/SANDBOX.md) | `FIXED_PENDING_REVERIFY` |
| 7 | OPUS-FINAL-LIFECYCLE-02 | P2 / BLOCKS_STAGE1_LIVE | SCI | 代理本地分支 Token 上限 → `branch_token_budget_exhausted`，运行 Verifier，计入 ITT；真实上游 429 仍为 `provider_failure` | `a98f2c47` | `TestOpusFinalLifecycle_Red_BranchTokenCapMisreportedAsProviderFailure` FAIL→PASS；`TestLifecycleITT_RealUpstream429IsProviderFailure` | `FIXED_PENDING_REVERIFY` |
| 8 | OPUS-FINAL-SANDBOX-02 | P2 / BLOCKS_STAGE1_LIVE | SCI | 工具描述不再声称 `/workspace` 工作目录（`ToolSchemasSHA256` 随之变化） | `c129549c` | `TestOpusFinalSandbox_Red_DescribedWorkspacePathResolves` FAIL→**SKIP**：该探针在 `288d0d51` 原文中即以“描述不再声称 `/workspace`”为跳过条件，即 Opus 写明的验收方式；相对路径检查由 `TestSingleProcessDispositionUnderAgentSandbox` 覆盖 | `FIXED_PENDING_REVERIFY` |
| 9 | OPUS-FINAL-BUDGET-01 | P2 / BLOCKS_STAGE1_LIVE | BUDGET | 账本只能显式 `create`/`resume`；独立于可变账本的注册表锚点绑定 RunID、Stage、预算配置、计量版本、授权引用；25 种情形 fail-closed | `04e2c232`、`c42ae474` | `TestOpusFinalBudget_Red_DeletedLedgerSilentlyResetsBudget` FAIL→PASS（`raw/budget/red-before.txt` → `budget-after.txt`）；`TestBudgetIdentity_FailClosedMatrix`、`TestRunnerBudget_*` 3 项；[slices/BUDGET.md](experiments/EXP-002-R/opus-final-fixes/slices/BUDGET.md) | `FIXED_PENDING_REVERIFY` |
| 10 | OPUS-FINAL-SYS-01 | P2 / BLOCKS_STAGE1_LIVE | EXEC（Stage 1 live 本地前置） | **未实现**。登记为本地前置：live 路径（真实计量契约、带认证 TLS 传输、执行器 live 模式与 Key 处理、持久账本接入）作为独立差异实现并经独立审核；G4 签字绑定该提交；D-3 下须同时给出可信成本上界依据 | 文档 | [31 §3](31-exp002r-final-local-closure-ledger.md)、[32 §6.1](32-exp002r-final-local-closure-handoff.md)、[G4 门禁 3b](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md) | `OPEN_REGISTERED` |
| 11 | OPUS-FINAL-PREFLIGHT-02 | P3 / NON_BLOCKER | ENG | 在线验证申请补充：网关侧重试/故障转移只读核实；对账时逐请求核对“恰好一条计费记录” | 文档 | [PROVIDER-ONLINE-VALIDATION-REQUEST.md](experiments/EXP-002-R/PROVIDER-ONLINE-VALIDATION-REQUEST.md) 第 3 项与对账条款 | `DOC_FIXED_PENDING_REVERIFY` |
| 12 | OPUS-FINAL-LIFECYCLE-03 | P3 / NON_BLOCKER | ENG（原拟 LIMIT，改为实测） | 每槽位 home 写入不含臂名的金丝雀，所有臂结束后扫描兄弟槽位；删除恒真的 `allHiddenReasoningExcluded`，改为计数 `hiddenReasoningResponses`（须为 0）；schema 升 v5 | `7d280dfb` | 未提交探针 FAIL（`raw/lifecycle/l03-red.txt`，探针原文 `l03_red_probe_test.go.txt`）→ `TestLifecycleCanary_*` 3 项 PASS（`raw/lifecycle/l03-green.txt`） | `FIXED_PENDING_REVERIFY` |
| 13 | OPUS-FINAL-LIFECYCLE-04 | P3 / NON_BLOCKER | ENG | `runStatus`、`corpusTasks`、`tasksNotAttempted`、`armsNotRun`、`statisticsScope`；`CompletionErr()`；runner 不完整运行非零退出 | `a98f2c47` | `TestLifecycleITT_UnconfirmedBillingHaltsRunAndListsUnattemptedTasks`、`TestLifecycleITT_CompletionErrRejectsPartialRuns` | `FIXED_PENDING_REVERIFY` |
| 14 | OPUS-FINAL-LIFECYCLE-05 | P3 / NON_BLOCKER | LIMIT | Stage 2 改用中性标签；Stage 1 不改（次要对比，已公开，见 G4 §7 限制 6） | — | — | `DEFERRED_STAGE2` |
| 15 | OPUS-FINAL-LIFECYCLE-06 | P3 / NON_BLOCKER | ENG | 测试更名为 `TestBatchD_S1F05_StartupBarrierThenCancelInterrupts` 并补查分类与进程；新增截止变体 `..._StartupBarrierThenDeadlineTimesOut` | `13990443` | [slices/MATRIX.md](experiments/EXP-002-R/opus-final-fixes/slices/MATRIX.md) | `FIXED_PENDING_REVERIFY` |
| 16 | OPUS-FINAL-BUDGET-02 | P3 / NON_BLOCKER | ENG | G4 改为：只有**不含**合法范围内 usage 的 429/5xx 才停机；带合法 usage 的按 usage 结算、记 `upstream_error`、不停机（代码行为不变） | 文档 | [G4 §4 第 4 层](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md)；行为由既有 `TestOpusFinalBudget_Holds_ErrorAndInvalidUsageMatrix` 覆盖 | `DOC_FIXED_PENDING_REVERIFY` |
| 17 | OPUS-FINAL-BUDGET-03 | P3 / NON_BLOCKER | ENG | 报告新增 `proxyObservedOverrunCostUsdLocalTariffNotBill`（本地费率估价，非账单）与 `proxyUnconfirmedRequests`；停机运行非零退出 | `04e2c232`、`c42ae474` | `TestBudgetReport_OverrunLocalTariffCostAndUnconfirmedCount`、`TestRunnerBudget_HaltedExperimentExitsNonZero` | `FIXED_PENDING_REVERIFY` |
| 18 | OPUS-FINAL-SNAPSHOT-02 | P3 / NON_BLOCKER | SEC（随 #5） | `.git` 内符号链接、硬链接、特殊文件、gitfile、`commondir`/`gitdir`/`config.worktree`/`sharedindex.*`/alternates/`modules/`/`worktrees/` 一律 fail-closed，不复制到各臂 | `75292ccb` | `TestOpusFinalSnapshot_Red_GitDirSymlinkReplicatedIntoArms` FAIL→PASS；`TestGitTrust_L2HostGitNeverExecutesAgentGitConfig` 各拒绝向量 | `FIXED_PENDING_REVERIFY` |
| 19 | OPUS-FINAL-SNAPSHOT-03 | P3 / NON_BLOCKER | ENG | 三臂全部恢复完成后才运行任何一臂；任一恢复失败删除全部槽位 | `a98f2c47` | `TestLifecycleITT_RestoreAllArmsBeforeRunning` | `FIXED_PENDING_REVERIFY` |

**Opus 探针汇总（候选 `1dabb8b8`）**：10 个 `_Red_` 探针在基线上全部 FAIL（`raw/red-baseline-288d0d51.txt`），现 9 PASS + 1 SKIP（#8，按 Opus 原文的验收条件）；32 个 `_Holds_` 探针全部 PASS。Opus 探针被修改 2 处，完整差异见 `raw/opus-probe-diff-288d0d51-to-head.patch`：

- `TestOpusFinalLifecycle_Holds_ArmDeadlineHaltEndsWholePilotWithNilError`：原断言固定的是 #4 的缺陷行为（单臂截止使整个试点停机），按 #4/#13 反转为“20 题全部尝试、未停机、该臂为 ITT `agent_arm_timeout`”；测试名与场景不变。
- 各探针中的 `ModelConfig` 从 `ThinkingEffort: "medium"` 改为 `Thinking: ThinkingDisabled`（#1，Owner D-1），`Holds_ArmsShareConfig…` 比较的字段从 `reasoning_effort` 改为 `thinking`。

## 3. Astra 与继承项

| 项 | 分类 | 处置 | 提交 / 证据 | 状态 |
|---|---|---|---|---|
| ASTRA-MATRIX-01 / LOCAL-TIME-01：20 题 Verifier 超时矩阵启动竞争 | EXEC（验收证据可信度） | 期望分类改由该作业自身的可信启动事件决定（生产中为 nil 的测试钩子）；不放宽阈值，不改运行时行为 | `13990443`；Astra overlay 修复前 FAIL（`raw/matrix/before-astra-overlay.txt`）、修复后 PASS；负载下 `-count=8` 8/8（`raw/matrix/stress-count8.txt`）；首批负载运行的 2 次失败如实保留（`raw/matrix/load-runs.txt`，见 MATRIX.md §3） | `FIXED_PENDING_REVERIFY` |
| NEVI / NEVI 阈值 / DiagnosticRepairSchema / Beta-UCB | LIMIT | 保持 UNPROVEN / NOT_FROZEN，Stage 1 执行路径不依赖 | — | 不变 |
| ID-10 | LIMIT | `PRODUCTION_BLOCKER_OPEN` | — | 不变 |
| COG-EXPERIENCE-STEP-DEADLOCK | LIMIT | `OPEN` | — | 不变 |
| CE-01 | LIMIT | `UNVERIFIABLE` | — | 不变 |

## 4. 集成方本轮发现并修复的问题

| 项 | 内容 | 提交 / 证据 |
|---|---|---|
| BUDGET 切片单独无法编译 | `04e2c232` 给三个报告字段赋值但未声明 | `c42ae474` |
| 切片合并重复定义 | provider 与 budget 切片各自定义 `sha256Hex` | `0affb599` |
| 预检请求哈希漂移 | 合并 sandbox 工具描述后请求字节变化，重新计算并钉住 `request1_sha256` / `template_sha256` | `345beab7`；`raw/provider/preflight-frozen.txt` |
| hooks 金丝雀依赖索引时序 | `7d280dfb` 全量 `-race` 中 `TestGitTrust_L2.../hooks_and_hooksPath` 存活性前置检查失败一次（标记计数为 0，不是宿主执行） | `1dabb8b8`；GITTRUST.md §10 |

## 5. 候选整体验证（`1dabb8b8`，2026-12-04）

| 检查 | 结果 | 证据 |
|---|---|---|
| `gofmt -l internal/cogevo/`、`go vet ./internal/cogevo/...` | 无输出 / exit 0 | `raw/final/full-race-1dabb8b8.txt` |
| `go test -race -count=1 -timeout=900s ./internal/cogevo/...` | 全部包 `ok`（`exp002r` 376s）；295 个顶层测试 PASS、0 FAIL、1 SKIP（#8） | 同上 |
| 相对 `dc4d48ee` 的改动边界 | `internal/cogevo` 与 `docs/cognitive-evolution` 之外 0 改动 | `raw/final/integrity.txt` |
| 冻结任务仓 | `MANIFEST.sha256` 123/123 OK | 同上 |
| 历史工件 | `stage1-corpus/`、`astra-remediation/`、`final-local-closure/`、`stage1-mock-e2e-drill*.json`、`offline-dry-run*.json`、`docs/reviews` 相对 `dc4d48ee` 0 改动 | 同上 |
| 20 题 Mock E2E v5 双次独立重放 | 两次 exit 0；20 题 / 17 可分叉 / 3 无先例 / 0 预分叉基础设施错误；`runStatus=completed`；`hiddenReasoningResponses=0`；`allCrossArmIsolated=true`；两次之间只有 `effectiveTimeMs` 不同 | `mock-e2e-v5/`，见 [34 §3](34-exp002r-opus-final-fixes-handoff.md) |
| v4 → v5 差分 | 计量完全一致（246 请求 / 278,125 输入 / 247,865 缓存 / 15,744 输出 / 293,869 Token）；配对结局与分叉状态 0 变化；17 个分叉任务的 `preForkFullSnapshotHash` 与 `canonicalLogicalSnapshotHash` 变化，原因是完整快照哈希覆盖 `ToolSchemasSHA256`（#8 改了工具描述）与 `ModelConfig`（#1 关闭思考）；工作区哈希、对话前缀哈希与环境指纹 20 题全部不变 | `mock-e2e-v5/v4-vs-v5-diff.json` |

## 6. 仍未解除的门禁

见 [G4 §7](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md) 新增门禁 1a / 2a / 3a / 3b。`OPUS-FINAL-SYS-01`（#10）未实现，Stage 1 live 运行在代码上仍不可能（`NewAdmissionProxy` 返回 `ErrUntrustedUpstream`，runner 无 live 模式）。

## 7. 最终 Finding Register（Owner 验收）

最终候选 `da4155f546109aa58da871f8c50657250448c63c`，代码 `8240daa33359890326de8216410eed95d48a53b1`。独立报告的精确锚点、路径与校验清单见 [35 §2](35-exp002r-gate-a-final-acceptance.md#2-独立签发与历史证据)。`CLOSED_VERIFIED` 仅关闭所列契约，不代表任何真实渠道验证。历史证据不改写。

| Finding | 最终处置 | 独立证据与边界 |
|---|---|---|
| `OPUS-FINAL-SANDBOX-03` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Carbon 非思考配置签发：本地公开工具多轮 wire 明确关闭 thinking；真实透传仍属 Gate B。 |
| `OPUS-FINAL-SANDBOX-04` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Opus `3e6470c6` §3：配置、模板与本地实际请求匹配；最终线上候选须重新绑定实际端点与配置。 |
| `OPUS-FINAL-PREFLIGHT-01` | `CLOSED_VERIFIED`（离线入口与契约） | Sol 矩阵记录独立入口已交付；Opus `3e6470c6` §§3–4 验证失败停止、授权绑定和持久单次消费。线上接线和外部证据不关闭。 |
| `OPUS-FINAL-LIFECYCLE-01` | `CLOSED_VERIFIED` | Sol 矩阵同 ID：臂超时、控载 STAT03 与继续其他任务；Carbon 签发 Lifecycle/ITT。 |
| `OPUS-FINAL-SNAPSHOT-01` | `CLOSED_VERIFIED` | Neon `FINAL_GIT_TRUST_ACCEPTANCE.md` §§1、3–6：独立端到端信任边界签发，补齐 Sol 未执行的证据。 |
| `OPUS-FINAL-SANDBOX-01` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Carbon 分叉纳入签发：结构化拒绝不参与领域失败或分叉，三臂能力一致。 |
| `OPUS-FINAL-LIFECYCLE-02` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Carbon Lifecycle/ITT：本地分支限额保留 ITT；上游 429 不冒充本地限额。 |
| `OPUS-FINAL-SANDBOX-02` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Carbon 工具说明核验：相对路径行为和描述一致。原 RED 为条件 `SKIP`，不计 `PASS`。 |
| `OPUS-FINAL-BUDGET-01` | `CLOSED_VERIFIED` | Sol 矩阵同 ID：原账本丢失/截断、部分创建与停机回归；Opus `3e6470c6` §2 补齐认领、消费及账本绑定。 |
| `OPUS-FINAL-SYS-01` | `OPEN_HARD_LOCKED` | Opus `3e6470c6` §§1、4；仍无真实 Stage 1 路径，独立 G4 3b，不列为 Gate A 缺陷。 |
| `OPUS-FINAL-PREFLIGHT-02` | `CLOSED_VERIFIED`（文档） | Sol 矩阵同 ID：申请已要求只读核对重试/故障转移及逐请求对账；实际网关行为仍属 Gate B。 |
| `OPUS-FINAL-LIFECYCLE-03` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Carbon v5 签发：跨臂隔离金丝雀及隐藏推理响应计数来自实测，不是固定布尔值。 |
| `OPUS-FINAL-LIFECYCLE-04` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Carbon Lifecycle/ITT：未运行任务和实验臂有原因，停机运行不会正常结束。 |
| `OPUS-FINAL-LIFECYCLE-05` | `DEFERRED_STAGE2` | Sol 矩阵同 ID、Carbon 科学签发：Stage 1 已公开次要对比盲法限制，不作机制归因；Stage 2 改中性标签。 |
| `OPUS-FINAL-LIFECYCLE-06` | `CLOSED_VERIFIED` | Sol 矩阵同 ID：控载验证启动后取消/截止分类、退出清理与无后续写入。 |
| `OPUS-FINAL-BUDGET-02` | `CLOSED_VERIFIED`（本地文档） | Sol 矩阵同 ID：独立核对本地错误计量及 G4；本次同步主协议 §3.2 的限定。Opus `3e6470c6` §5 O-2 保留为真实错误响应的外部前置，不宣称供应商结算已证。 |
| `OPUS-FINAL-BUDGET-03` | `CLOSED_VERIFIED` | Sol 矩阵同 ID、Astra `RV-02`：结算、异常观测、未确认预留及停机在报告分列。 |
| `OPUS-FINAL-SNAPSHOT-02` | `CLOSED_VERIFIED` | Neon `FINAL_GIT_TRUST_ACCEPTANCE.md` §§1、3–6：快照恢复、控制视图和非普通 Git 元数据拒绝的独立签发。 |
| `OPUS-FINAL-SNAPSHOT-03` | `CLOSED_VERIFIED` | Sol 矩阵同 ID：任一槽位恢复失败，零分支请求且清理已建槽位。 |
| `SOL-BUDGET-01` | `CLOSED_VERIFIED` | Opus `3e6470c6` §2：原始 RED→GREEN；非法恢复零转发、原记录不改，合法恢复保留累计账务。 |
| `SOL-PREFLIGHT-01` | `CLOSED_VERIFIED` | Opus `3e6470c6` §3.1：255/256 各两次命中；257 仅一次，持久保留超报和未确认预留。 |
| `SOL-PREFLIGHT-02` | `CLOSED_VERIFIED` | Opus `3e6470c6` §3.2：末笔再次要求工具时停止，恰好两次命中，不发送第三笔。 |
| `ASTRA-MATRIX-01` / `LOCAL-TIME-01` | `CLOSED_VERIFIED` | Sol 矩阵同 ID：20 题矩阵本体采用本次可信启动事件；未启动为基础设施失败，已启动截止才是 Verifier 超时。 |

继承：`RV-01` / `RV-02` 维持 `CLOSED_VERIFIED`（Astra `ACCEPTANCE.md` 裁决及 Neon/Sol 回归）；`EXP002R-REG-DOC-01` / `EXP002R-REG-OBS-01` 维持 `CLOSED_VERIFIED`（Carbon `dc4d48ee` 科学签发 §一，`22feeeed` 定向复验继承，以最终工具描述为准）；`EXP002R-LIMIT-SINGLEPROC` 为已接受能力限制。Astra 原 14 子项不重开，历史锚点见 [30](30-exp002r-stage1-astra-finding-register.md)、[31](31-exp002r-final-local-closure-ledger.md) 及 [35 §2](35-exp002r-gate-a-final-acceptance.md#2-独立签发与历史证据)；其中 `A14` 只接受未知费用拒发，真实费用上界仍开放。其余外部门禁、Stage 2 和生产阻塞见 [35](35-exp002r-gate-a-final-acceptance.md)、[36](36-exp002r-provider-admission-prerequisites.md)。
