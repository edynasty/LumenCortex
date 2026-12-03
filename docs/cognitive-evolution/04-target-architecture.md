# 04 — ECA 统一目标认知架构（Epistemic Control Architecture — Phase 6 收敛版）

- **状态**：`PHASE6_REMEDIATED_PENDING_INDEPENDENT_AUDIT`（遵循 Owner 10 项已冻结架构原则、`DF-1..DF-8` 条件研究范围与 Phase 6 Owner §§5–12 裁决 `D-P5-1..6`；修复候选留待 **Gemini Carbon** 与 **Astra 6.1** 独立双审）
- **基线与约束**：Core `main@d0e631d`、Opus 原研究 `ae33f58`、Phase 5 冻结快照 `53eb5a08`；相对 `ae33f58` 零共享 Core 生产文件改动；生产集成严格保持 **`BLOCKED`**，`EXP-002-R` 严格保持 **`NOT_READY`**。
- **核心原则**：**不另建平行 Cognitive Framework**；全部能力以增量扩展方式对齐 Core 既有 `runtime` / `internal/session` / `internal/knowledge` / `internal/taskstate` / `internal/verify` 底座，所有生产协调统一登记于 [`14-core-2.0-integration.md`](14-core-2.0-integration.md)（`IDEP-P5-1..6`）。

---

## 1. 已冻结的 10 项架构原则与明确不冻结边界

- **已冻结原则（Owner Phase 5 §3）**：(1) L1 Episodic Evidence；(2) L2 Epistemic State；(3) L3 Metacognitive Control；(4) L4 Adaptive Learning；(5) Framework 与 LLM 职责分工；(6) Session Store 唯一原始历史权威；(7) 逻辑支持与隐私撤销严格隔离；(8) 认知提示与原始执行证据严格隔离；(9) 认知记忆绝不能自行升级为强制权限；(10) 新认知干预默认属于软辅助。
- **Phase 6 Owner 裁决新增收口（`D-P5-1..6`）**：
  - L2 **扩展 Core `AssessCognition`**（弱证据不压过强证据；被 Fence 的来源在有效冲突判定中视为不存在，不建第二冲突权威）；
  - 提示通道默认改为 **Locator-only `immutable_typed_side_notice`**（不在提示行持久化历史正文；正文仅在运行期经 `Store → Fence → derived_origins` 读取）；
  - `DiagnosticRepairSchema` 内容与 `Beta-UCB` 明确 **`NOT_FROZEN`**；
  - `EXP-002-R` 保持 **`NOT_READY`**，零付费请求。

---

## 2. 四层一闭环认知架构与 DF-3 真实反馈回路

```mermaid
flowchart LR
    OBS["1. Observation\n(ToolResult + Core Claims)"] --> L1["2. L1 Episodic Evidence\n(Session Store + 2-Lane Nav\nUnified-IDF SearchDamped + Centered 4 KiB)"]
    L1 --> L2["3. L2 Epistemic State\n(SQLite WAL MVCC + Extended AssessCognition\nAsymmetric Well-Founded LFP + Conjunctive Privacy)"]
    L2 --> L3["4. L3 Metacognitive Control\n(Descriptive Etiology + ExcessInfoNats Gate\n+ Core ClaimCoverage Soft Grounding)"]
    L3 --> CH["5. DF-6 Locator-Only Hint\n(OriginCognitiveHint Append-Only\nZero Persisted Prose + ResolveHintLocator)"]
    CH --> LLM["6. Decision & Action (LLM)\n(Open-Ended Reasoning + Read-Only Probe / Edit)"]
    LLM --> VER["7. External Verification\n(Core verify.Claim + Approved Checks)"]
    VER --> L4["8. L4 Research Learning\n(attention.Resolve Episode Notes\n+ Counterexample -> L2 Feedback)"]
    L4 -- "Edge 3: Indexed Notes" --> L1
    L4 -- "Edge 4: Verified Failure -> L2 Conflicted -> Suppress L3" --> L2
```

### 2.1 DF-3 真正闭环的四条可观测边（修复 `P5-LOOP-01..06`）
实现于 [`internal/cogevo/eca/loop_min.go`](../../internal/cogevo/eca/loop_min.go)（由 `MinimalLoopCoordinator` 持有跨步/跨会话研究态）：
1. **边 1（L1 → L3，带时间因果与血缘守卫）**：`BuildPrecedentFromNavAtTime` 仅从严格早于当前会话起始时间（`ended <= activeStart`）、非同 `LineageRoot` 且通过实时 `source_fences` 授权的历史会话提取已解决先例；
2. **边 2（L3 → DF-6 Locator-only Hint，消费 L2 反馈）**：持久化每会话 `L3SessionTracker` 消费 `MinimalLoopCoordinator.SuppressedClaims`（若某主张被 L2 判为 `Conflicted/Stale/Withheld` 则直接抑制推送，`SuppressedByL2 = true`），触发时仅发出 **Locator-only `OriginCognitiveHint`**；
3. **边 3（执行流 → `PrecedentEpisodeNote` → 回流 L1 索引）**：由 `attention.Resolve` + `CausalPrecedentLinked` + 非只读变更闭合为带 `TriggeredHintID` 与 `AuthoredByModel` 标志的情节注记，经 `EpisodeNoteToCorpusSession` 纳入后续会话的 L1 检索池；
4. **边 4（真实失败观测 → L2 冲突重算 → 回流 L3 抑制）**：`EmitL2CounterexampleFromCall` 仅在 `obsCall.Outcome == monitor.Failed` 时生成对立极性条目，在真实 `*EvidenceSnapshot` 上重算 L2 并调用 `RecordL2Feedback` 抑制未来会话对失效主张的推送。

> **诚实边界**：离线闭环仅证明控制回路数据语义连通，**绝不宣称已证明在线模型任务收益**；真实收益须待 `EXP-002-R`。

---

## 3. Framework 与 LLM 的严格认知分工

| 认知职责 | **Framework（确定性算法独占）** | **LLM（开放语义推理独占）** |
|---|---|---|
| **事实与溯源** | 不可变 `Session Store`、请求信封、`ExactLocator`、`source_fences`、`derived_origins`、物理擦除 | 理解需求、语义综合与跨文件推断 |
| **认识状态核验** | SQLite WAL MVCC 快照、入口有界 DNF + 非对称 `EvidenceRank` 冲突传播、合取隐私围栏 | 提出新假设、权衡设计取舍与解释矛盾 |
| **注意力与完成接地** | 描述性病因分类、统一 `ExcessInfoNats` 门控、读取 Core `ClaimCoverage` 发软提示、Locator-only 信封 | 决定是否解析定位符、自主排障与验证 |
| **执行与学习边界** | 强制工具策略/审批/沙箱、`attention.Resolve` 片段闭合、结构化线索匹配与不可变反例保存 | 设计只读探针、实例化修复与代码重构 |

---

## 4. 完整七领域 ↔ ECA 四层映射及生产重叠澄清（修复 `P5-ARCH-01/02`）

下表覆盖 LC 认知研究全部 7 个核心领域，并显式标明与 Core 既有子系统的语义关系（不再遗漏推理/信念修正/验证，也不再做未经在线实验支撑的“替换 Core 存储”宣称）：

| 认知领域 | Core 既有基线模块 | 对应 ECA 层 | 与 Core 的语义关系及 Phase 6 处置 |
|---|---|---|---|
| **1. Memory（工作/情景/语义记忆）** | `internal/session`（唯一原始权威）、`internal/threadctx`、`internal/taskstate`、`cognition_candidates` | **L1 + L2** | **保留 + 两道扩展（KEEP + EXTEND）**：保留 `Session Store` 与 `threadctx` 线程概览（Lane 1）；按需内存 `NavIndex` 提供统一 IDF `SearchDamped` 原文证据道（Lane 2，已弃用 Phase 4 Tier 1 线索）；`cognition_candidates` 暂停扩展并收口至 L2 读时重验。 |
| **2. Attention（注意与推送路由）** | `contextAttention`、`LocatorCatalog`、`AfterToolCall` Hook | **L3 + DF-6 Hint** | **软候选（PROPOSED，待 `EXP-002-R`）**：以描述性病因 + 统一 `ExcessInfoNats` 门控 + Append-only **Locator-only `OriginCognitiveHint`** 取代原始文本拼接（避免破坏 `ReceiptNotes` 与 `ID-10`），严禁在 `EXP-002-R` 与 `IDEP-P5-2` 完成前默认开启。 |
| **3. Reasoning（开放推理与判断）** | LLM 主循环（`internal/agent/loop.go`） | **LLM 独占（跨层消费）** | **明确归属 LLM（KEEP IN LLM）**：Framework 不造符号推理引擎替代 LLM，仅提供经围栏核验的结构化证据与软提示。 |
| **4. Belief Revision（信念修正与冲突）** | `internal/knowledge/semantics.go`（`AssessCognition`、`ClaimsConflict`、`EvidenceLevel`） | **L2** | **扩展 Core 既有语义（EXTEND CORE，不建第二权威）**：通过 `l2_core_bridge.go` 将 Core `EvidenceLevel` 与 `Assertion.ValueDigest()` 映射至非对称 `EvidenceRank` + 多值冲突 + 有根不动点 + 合取隐私围栏 + SQLite WAL MVCC 快照（`IDEP-P5-3`）；被 Fence 来源在有效冲突中视为不存在。 |
| **5. Verification（外部验证与完成接地）** | `internal/verify/claims.go`（`ClaimCoverage`）、`runtime/verifygate`、`eval_results` | **Core 权威 + L3 软消费（DF-5）** | **只读消费 Core（READ CORE ONLY，不造第二验证器）**：`AssessCompletionGroundingFromCore` 1:1 消费 `ClaimCoverage(currentFingerprint)` 与 `VerificationRecord`（`BlocksCompletion=false`）；离线正则函数已降级为语料诊断辅助，绝不入生产；避免与 Core `verifygate` 重复提醒（明确调用点仅在无 `verifygate` 阻断的软建议路径）。 |
| **6. Learning（过程与适应性学习）** | `internal/knowledge/experience.go`、`runtime/experience*.go` | **L4（`NOT_FROZEN` 研究态）** | **只作研究演进、零第二存储（RESEARCH ONLY）**：近期聚焦先例定位符 + `attention.Resolve` 闭合笔记；`DiagnosticRepairSchema` 投影已诚实标注非无损（`ProjectToExperienceProposal`）且受 Core `runtime/experience.go:210` 失败步 origin 边界约束；`Beta-UCB` 明确不冻结；Core 9–16 步契约死结独立移交 [`19`](19-core-defect-cog-experience-step-deadlock.md)（`IDEP-P5-5`）。 |
| **7. Governance（权限、隐私与安全治理）** | `Workflow`、`Approval`、`Sandbox`、`Tool Policy`、ADR-0018/0023 `source_fences`/`PurgeStep` | **Core 永久独占（KEEP AUTHORITY）** | **永久归 Core 与宿主独占（`D-07`）**：暂停废弃 Governor 评分公式（`D-06`），所有硬策略、审批与物理擦除永久归 Core 既有权威；`ID-10` 生产接线保持 `PRODUCTION_BLOCKER_OPEN`（`IDEP-P5-2`）。 |

---

## 5. 生产中 L3 状态与 `NavIndex` 生命周期归属（修复 `P5-ARCH-03`，登记为 `IDEP-P5-4`）

未来若经 `EXP-002-R` 获批进入 Core 2.0 生产集成，各运行态对象的权威归属如下（当前研究阶段位于 `internal/cogevo/eca/`，尚未接线 Core 生产）：
1. **L1 `NavIndex`（Workspace 级只读可丢弃内存缓存）**：归属 `runtime.Engine`（按 `workspaceID` 持有单个并发安全 `atomic.Pointer[indexGeneration]`，受 HP-P3 内存上限 `MaxMemoryBytes` 约束）；`RevokeSession` / `PurgeStep` 触发单调递增 `FenceEpoch` 后台重建或整索引丢弃（无需数据库迁移）；展示期强制调用 Core `Session Store` 权威读（`IDEP-P5-1`）。
2. **L3 `L3SessionTracker`（Run / Session 级瞬态状态）**：归属单次活跃运行的 `agent.Loop` / `runtime.Run` 实例（随 `RunOwner` 创建与释放，重启恢复时可从已持久化的 `OriginCognitiveHint` 行与工具调用日志确定性重放重建 `PushesUsed`/`PushedClasses`/`PushedLineages`，不新增私有持久化表）。
3. **L2 冲突反馈与快照边界**：不维护独立持久冲突库；每次决策在需要时通过 `SQLiteSnapshotWorld` 在单一只读 WAL 事务捕获 `source_fences` 与 `derived_origins` 并在暴露前 `ValidateExposure`（`IDEP-P5-3`）。

---

## 6. 核心模块、测试与安全不变量索引

| 模块 | 设计文档 | 原型源码 | Phase 6 专项回归测试 |
|---|---|---|---|
| **L1 导航与 `sessionlog`** | [`05-memory-architecture.md`](05-memory-architecture.md) | `l1_navigator.go`, `sessionlog/*.go` | `l1_phase6_test.go`, `tokens_phase6_test.go` |
| **L2 认识状态与 Oracle** | [`09-belief-revision.md`](09-belief-revision.md) | `l2_epistemic.go`, `l2_sqlite_snapshot.go`, `l2_core_bridge.go` | `l2_phase6_test.go`, `l2_oracle_test.go` |
| **L3 控制与 DF-3 闭环** | [`06-attention-architecture.md`](06-attention-architecture.md), [`10-metacognition.md`](10-metacognition.md) | `l3_metacog.go`, `loop_min.go` | `l3_loop_phase6_test.go` |
| **DF-6 Locator-only 提示** | [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md) | `hint_channel.go`, `hint_resolver.go` | `hint_phase6_test.go` |
| **L4 学习与 Core Deadlock** | [`07-learning-architecture.md`](07-learning-architecture.md), [`19`](19-core-defect-cog-experience-step-deadlock.md) | `l4_learning.go` | `l4_phase6_test.go`, `experience_deadlock_spec_test.go` |
| **`EXP-002-R` 离线准入** | [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) | `cmd/exp002r-runner/main.go` | `runner_test.go`, `runner_phase6_test.go` |
| **`EXP-012` 离线验证** | [`EXP-012`](experiments/EXP-012-phase6-remediation-validation.md) | `cmd/eca-exp12/main.go` | [`exp012-results.json`](experiments/EXP-012/results/exp012-results.json) |
