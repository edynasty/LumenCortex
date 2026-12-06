# 30. ACI Phase 2 架构设计：可信公开证据驱动的离线认知决策链路（Grounded Cognitive Decision Pipeline）

- **文档状态**：`ACI_PHASE2_OFFLINE_PIPELINE_DESIGN`（仅离线研究实现与验证；**0 笔新增付费调用**；不修改 Core 生产执行链路、Desktop、Provider）
- **冻结基线（Owner 裁决 2026-12-05）**：`ACI_PHASE1_ACCEPTED_WITH_KNOWN_P2` @ `0167e75db707acaf997e6cc1df79a12b1fb24d69`（`research/cognitive-aci-phase1`）
- **Phase 2 分支与工作树**：`research/cognitive-aci-phase2`（`wt/cognitive-aci-phase2`）
- **目标终态**：`ACI_PHASE2_OFFLINE_PIPELINE_READY`（仅代表可信证据驱动的离线认知决策链路完成，不代表 Cognitive 已证明真实生产收益）

> [!IMPORTANT]
> **四层认知诚实边界（延续 Phase 1）**
> 1. **真实公开事件回放**（`real_session_store_replay`）：来自真实 Core SQLite `session.Store`（只读 `immutable=1`）或冻结 Stage 1B 公开账本；无法从真实记录观测的字段一律标 `UNKNOWN`，绝不补造历史、绝不用虚构成功概率填充 NEVI。
> 2. **受控端到端集成场景**（`controlled_e2e_integration`）：在临时 Core SQLite `session.Store` 与真实 `L1 NavIndex` / `L2 EpistemicGraph + SQLiteSnapshotWorld` / `L3 ACISessionMonitor` / `L4 SynthesizeSchema(StructuredProbeArgs)` / `ACIController` 上逐层得出候选、状态与 Shadow Decision。
> 3. **合成单元与边界测试**（`synthetic_unit_boundary`）：针对参数碰撞、类型边界、旧版本迁移与隐私清除的确定性反例测试。
> 4. **禁止混淆反事实**：任何 Shadow Decision 均仅表示离线策略输出（`CounterfactualBehaviorClaimAllowed = false`），绝不宣称真实模型在在线运行时会产生等价行为。

---

## 1. 扁平化与信息丢失根因调查（ACI-P2-01）

### 1.1 参数流经的完整链路与失真位置

通过逐层审计既有代码，定位到工具参数发生扁平化与信息丢失的**两个确切位置**：

| 层次 | 文件与符号 | 参数形态 | 信息保留 / 丢失结论 |
|---|---|---|---|
| **Core Session Store（权威源）** | `internal/session/store.go` (`session_messages.json`) → `protocol/agent.go` (`protocol.ToolCall.Arguments`) | `json.RawMessage`（原始 JSON 对象） | **无损权威源**：完整保留字段边界、`string` / `integer` / `boolean` 精确类型与键名。 |
| **Core Toolset Schema（校验权威）** | `internal/toolset/toolset.go:298-304` (`builtinSpecs` / `Set.Specs(nil)`) | `protocol.ToolSpec.Parameters`（JSON Schema，`additionalProperties: false`） | **只读权限与参数契约权威**：`read_file`（`path`*, `start_line`, `end_line`, `anchors`）、`list_dir`（`path`*）、`find_files`（`pattern`*, `path`, `limit`）、`search_text`（`query`*, `path`, `limit`）。 |
| **失真层 1：`monitor.Call`** | `internal/cogevo/monitor/monitor.go:82-123` (`actionArgs` → `sessionlog.ArgsText`) | 仅保留 `Args string`（按行 `key: value`），丢弃 `c.Arguments` | **首次丢弃原始 JSON**：类型信息（`1` vs `"1"`、`true` vs `"true"`）与 JSON 键边界在此丢失；多键按字母序换行拼接。 |
| **失真层 2：`L4 SynthesizeSchema`** | `internal/cogevo/eca/l4_learning.go:57-64, 725-767` (`DisambiguatingProbe.CommandTemplate`) | `sanitizeAndParameterize(Args)`（折叠 `\n` 为空格） | **二次不可逆扁平化**：`{"path":"report start_line: 1"}` 与 `{"path":"report","start_line":1}` 均折叠为同一字符串 `"path: report start_line: 1"`，导致 Phase 1 Sol 保留的结构性 P2。 |

### 1.2 结构化、类型安全、可版本化的 `StructuredProbeArgs` 契约

在 `internal/cogevo/monitor/monitor.go` 仅做最小增量扩展（为 `monitor.Call` 增加 `RawArgs json.RawMessage`，严格保留 `Args string` 向后兼容），并在 `internal/cogevo/eca/aci_probe_args.go` + `l4_learning.go` 建立权威结构化契约：

- **核心结构**：
  - `StructuredProbeArgs`（`ContractVersion = 1`）：
    - `CanonicalTool string`：必须映射到 Core `toolset.New(..., PolicyReadOnly).Specs(nil)` 中 `Permission == "read"` 的内置只读工具（`read_file` / `list_dir` / `find_files` / `search_text`；OMP 别名 `read`/`glob`/`find`/`grep` 仅做工具名规范化，**不猜测重命名参数字段**）。
    - `Args map[string]StructuredProbeArgValue`：显式区分 `ProbeArgString`、`ProbeArgInteger`（`*int64`）、`ProbeArgBoolean`（`*bool`）。
    - `SchemaVersion int64`：强制绑定 `DiagnosticRepairSchema.DefinitionVersion`（> 0）。
    - `SourceSessions []string`：强制绑定完整合取隐私溯源闭包（排序去重，并在 `ApplyInterventionalFeedbackWithPolicy` 引入新反例/复现来源时同步更新）。
    - `CanonicalDigest string`：对 `(ContractVersion, CanonicalTool, sorted(key, kind, typedValue), SchemaVersion, sorted(SourceSessions))` 的 SHA-256，防止篡改或跨版本漂移。
- **严格校验规则（绝不从扁平字符串猜测恢复）**：
  1. 使用流式 `json.Decoder`（`UseNumber()`）逐 token 扫描顶层 JSON 对象，**严格拒绝重复键**（如 `{"path":"a","path":"b"}`）、尾随 token、嵌套对象/数组、`null` 值及非法 JSON。
  2. 仅允许 Core `toolset` JSON Schema 中声明的属性名（`additionalProperties: false`）；OMP 别名调用允许剥离 OMP 叙述字段 `"i"`，Core 内置工具拒绝一切未知字段。
  3. 严格校验精确类型与范围：`string` 拒绝数字/布尔/控制字符/密钥敏感路径（如 `~/.ssh`、`.env`、`id_rsa`、超过 256 字节文本）但**原样保留含空格、冒号、等号、Unicode 的合法工作区相对路径与搜索字面量**；`integer` 仅接受无小数 JSON 整数并强制校验 `minimum`/`maximum` 以及 `read_file` 的 `start_line <= end_line`；`boolean` 仅接受 JSON `true`/`false`。
  4. 强制校验全部 `required` 必填字段存在。
  5. **`CommandTemplate` 降级为纯展示文本**：删除 Phase 1 中的所有字符串回推解析器（`isReadOnlyProbeCommandBoundToTool` / `isStructuredReadProbeArgs` 彻底移除）；ACI 仅信任校验通过且签名匹配的 `StructuredProbeArgs`。
  6. **不复制敏感正文**：`ProbeArgs` 仅存已校验的只读参数标量，绝不携带历史探针结果正文；仍遵守 `ExecuteRepairAllowed == false`（仅建议探针，不执行）。

### 1.3 既有 Schema 兼容性、身份、隐私与旧版本迁移策略

- **既有 `DiagnosticRepairSchema` 序列化兼容**：
  - `DisambiguatingProbe` 新增 `ProbeArgs *StructuredProbeArgs`（`json:"probeArgs,omitempty"`）与 `LegacyUnstructured bool`（`json:"legacyUnstructured,omitempty"`），保持旧 JSON 可反序列化。
  - `SynthesizeSchema` 在 `ep.Calls[ep.ProbeIdx].RawArgs` 存在时直接提取并验证 `StructuredProbeArgs`（非法 `RawArgs` 直接 fail-closed 报错）；当旧测试/历史调用未提供 `RawArgs` 时，设置 `ProbeArgs = nil`、`LegacyUnstructured = true`（**绝不从 `Args` 字符串伪造 `ProbeArgs`**）。
- **迁移接口 `MigrateLegacyDiagnosticSchema(s DiagnosticRepairSchema)`**：
  - 若 `Probe.ProbeArgs != nil`：校验工具 Schema、版本、隐私来源与 `CanonicalDigest`，合法则保留 `LegacyUnstructured = false`。
  - 若 `Probe.ProbeArgs == nil`（仅含历史扁平 `CommandTemplate`）：显式置 `LegacyUnstructured = true` 且 `State = SchemaNeedsRevision`（当原状态为 `candidate`/`validated` 时），在 ACI 控制器中触发 fail-closed `INSUFFICIENT_EVIDENCE`（`REASON_LEGACY_PROBE_NEEDS_REVALIDATION`），**永不伪造参数**。
- **Privacy / Purge / Hint Channel 闭环**：
  - `ProbeArgs.SourceSessions` 必须与 `collectAuthoritativeSources(cand)` 的完整合取闭包一致；任一来源被 `source_fences` 隔离或隐私清除，候选整体在公共输出层与 `Candidate == nil` 不可区分（隐私非干涉），并从 `ProbeSuggestion` 与 `HintEnvelope` 中完全阻断。

---

## 2. 真实公开证据转换链路（ACI-P2-02）

在 `internal/cogevo/eca/aci_evidence.go` 建立只读公开证据转换器，直接复用 Core 既有 `session.Store` SQLite 表结构、`corpus.Session`、`taskstate.VerificationRecord`、`monitor.Call` 及 `l2_sqlite_snapshot.go`，**绝不建设第二套事实数据库**。

### 2.1 `ACIStepInput` 全字段可审计来源映射矩阵

| `ACIStepInput` 字段 | 权威来源（Core 既有只读结构） | 提取规则 | 可观测条件 | 缺失语义（`UNKNOWN` / 绝不冒充零值） | 时间与事件边界 | 不确定性 | 隐私与访问权限 |
|---|---|---|---|---|---|---|---|
| `ModelRequestDelta` | `session_messages(role='assistant', origin!='cognitive_hint')`（或 `request_envelopes` 存在时对照） | 每个已提交 assistant 批次记 `+1` | 存在已提交 `assistant` 消息行 | 无已提交行时不产生决策步；标注 `request_envelopes` 是否缺失 | `seq <= batchEndSeq` | 重试/中途断流若未落 `request_envelopes` 仅反映已提交消息数 | 仅公开已提交消息；忽略 `Reasoning` |
| `ToolCallDelta` | `session_messages(role='tool')` 与同批次 `assistant.tool_calls` 配对 | 统计 `seq <= batchEndSeq` 中已配对工具结果数 | 存在配对 `tool` 行 | 无工具调用时为 `0`（标注 `OBSERVED`） | `seq <= batchEndSeq` | 未返回结果的悬空调用不计入已提交结果 | 跳过 `OriginCognitiveHint`；尊重 `source_fences` |
| `EditActionDelta` | `monitor.Call` (`editTools[call.Tool]` 且 `!NotStarted`) | 统计本批次中真实执行的编辑工具数 | 本批次含工具调用 | 无编辑调用为 `0`；若 `Call.NotStarted` 不计入 | `seq <= batchEndSeq` | 经 `bash` 发起的隐式文件改动仅在可识别时计入，否则说明不确定 | 不复制编辑文件内容 |
| `ProgressObserved` + `ProgressState` | 综合 `task_states.verification`、`attention.Resolve`（同工具由失败转成功）、已提交非重复工具成功 | 仅当验证通过/改进、先前失败 `ProblemKey` 同工具成功、或无未解失败且产生新成功动作时为 `OBSERVED_TRUE`；重复同失败/编辑无验证改善为 `OBSERVED_FALSE` | 至少一项已提交结果具有已知 `CallOutcome.Known` 或已因果绑定的 `VerificationRecord` | 缺少结果状态（`!Outcome.Known` 且无已绑定 `VerificationRecord`）或纯叙述轮次时为 **`UNKNOWN`**（**不递增无进展计数**） | 严格前缀 `seq <= batchEndSeq` 与 `CommittedAtSeq <= batchEndSeq` 或 Core `request_envelopes(state='answered', answered_seq)` × `agent_steps.taskStateVersion`（且批次已完整到达 step 终点）绑定 | 区分“观测到无进展（`OBSERVED_FALSE`）”与“无法观测进展（`UNKNOWN`）” | 禁止使用隐藏 Verifier `Reward` 或未来步骤 |
| `VerifyRan` / `VerifyPassed` / `VerifyImproved`（及三态字段） | **仅权威 `task_states.json -> $.verification`（`taskstate.VerificationRecord`）** | `VerificationRecord.Status == "passed"` 判通过；与前一已提交版本比对失败→通过判改善；Shell 工具命令行文本（如 `true \|\| pytest`）只是请求而非执行证据，无权威 `VerificationRecord` 时三者严格保持 `UNKNOWN` | 存在因果绑定到当前步骤/前缀的 `task_states.verification`（`CommittedAtSeq <= batchEndSeq` 或 Core `request_envelopes.answered_seq` × `agent_steps` 完整步终点绑定） | 无权威 `VerificationRecord` 且存在 Shell 工具调用时三者严格标 **`UNKNOWN`**（非 Shell 且有已观测工具结果时 `VerifyRan=OBSERVED_FALSE`） | 仅按 `CommittedAtSeq <= batchEndSeq` 或 Core 权威 `request_envelopes(purpose='main', state='answered', answered_seq == batch.AssistantSeq)` 与 `agent_steps(projection.requestId, toolCalls, taskStateVersion)` 精确关联并在批次全部 assistant 工具结果均已落盘时绑定（仅允许 `Origin == protocol.OriginToolNotStarted` 的已落盘拒绝结果缺席 `agent_steps.toolCalls`，与 Core `loop.go` 一致），绝不按序号猜测、不借用 `journal.at` 或 `sessions.updated_at`；续跑错位或批内 `MaxSeq` 截断均 fail-closed 保持 `UNKNOWN` | 彻底杜绝 Shell 文本伪阳性、已完成会话误丢恢复、续跑序号错位、批内截断泄漏、`OriginToolNotStarted` 误丢有效步状态与早先通过误放终态 | 严禁读取外部隐藏 Verifier 结果 |
| `FailureObserved` + `FailureState` + `FailureKind` | 优先 `journal(event='tool.end')` 的 `CallOutcome{Known, OK, Denied}`；OMP 导入会话读取 `[error]` 标记 | `Known && !OK && !Denied && !NotStarted` 记 `OBSERVED_TRUE`，由 `ClassifyACIFailure` 分离 `infra` vs `domain`；`Known && OK` 记 `OBSERVED_FALSE` | 存在 `CallOutcome.Known == true` | 无 `CallOutcome.Known` 时标 **`UNKNOWN`**（严格区分“无失败”与“缺失败记录”） | `seq <= batchEndSeq` | 缺失 `journal.tool.end` 时对未知结果保持 `UNKNOWN` | 拒绝读取隐私隔离会话 |
| `ProblemKey` | `monitor.DiagnosticClass(failCall)`（已脱敏归一化错误类） | 仅在 `FailureState == OBSERVED_TRUE && FailureKind == ACIFailureDomain` 时提取 | 存在域内失败调用 | 无域内失败或失败状态 `UNKNOWN` 时为空并标 `UNAVAILABLE` | `seq <= batchEndSeq` | 受报错文本截断影响 | 不含原始绝对路径或敏感凭据 |
| `StrategyFingerprint` | `SHA-256(tool + "\x00" + monitor.NormArgs(args))` | 对本批次已提交工具动作集合计算稳定指纹 | 本批次存在已提交工具调用 | 无工具调用时为空并标 `UNAVAILABLE` | `seq <= batchEndSeq` | 仅哈希规范化动作签名 | 不泄露明文敏感参数 |
| `EvidenceRevision` | 单调递增公开证据修订号（已提交最大 `seq` + `task_state.version` 映射） | 每次新增已提交公开消息或 `task_state` 版本严格递增 | 始终来自已提交主键 | 若无公开记录则不推进 | 单调前缀边界 | 隐式推理不推进修订号 | 仅公开已提交主键 |
| `EvidenceDigest` | `SHA-256`（前缀已提交 `seq`、`tool`、归一化 outcome、`ProblemKey`、`taskStateVersion`） | 确定性前缀摘要 | 存在已提交公开记录 | 缺失记录仅对已有前缀计算并记录缺口 | `seq <= batchEndSeq` | 同一前缀完全确定 | 不含隐藏推理、不含未来行 |
| `ObservedPublicCues` | 已提交只读探针成功结果（`readProbeTools[c.Tool] && c.Outcome == monitor.OK`） | 经既有 `deriveObservedCueFeatures(c.Result)` 抽取并归一化（上限 16 条） | 存在已提交成功只读探针 | 无只读探针成功调用时为空并标 `OBSERVED`（0 条） | `seq <= batchEndSeq` | 仅限公开工具输出 | 禁止来自隐藏推理或未来步骤 |
| `NewlyReadPrecedentIDs` / `NewlyReadLocators` | 已提交自主检索调用（`read_thread` / `recall` / `read_knowledge` / `recall_experiences`）的 `RawArgs` | 从已提交 `RawArgs` JSON 读取 `id` / `session_id` / `locator` 字段 | 存在已提交自主检索工具调用 | 无相关调用时为空 | `seq <= batchEndSeq` | 仅记录当前步已提交的读取动作 | 遵循 `source_fences` |

---

## 3. 完整离线认知决策链路（ACI-P2-03）

在 `internal/cogevo/eca/aci_pipeline.go` 实现 `GroundedACIPipeline`，确保端到端链路**全部由真实底层模块逐层计算**，禁止仅靠手工填充最终标签伪造端到端能力：

```mermaid
flowchart LR
    S["Core Session Store / corpus.Session (Read-Only)"] --> E["ACI-P2-02 公开证据转换 (Strict Causal Prefix + UNKNOWN Audit)"]
    E --> L3["L3 状态观察 (ACISessionMonitor + L3SessionTracker)"]
    L3 --> L1["L1 候选检索 (完整闭环+L2隐私预授权后构建 NavIndex + Lineage Exclusion + Temporal/Revision Guard)"]
    L1 --> L2["L2 状态与来源判定 (EpistemicGraph / SQLiteSnapshotWorld / ExtendCoreAssessment)"]
    L2 --> L4["L4 适用性与消歧 (SynthesizeSchema StructuredProbeArgs + AvoidWhen + Version Drift)"]
    L4 --> NEVI["ACI NEVI 保守门控 (Uncalibrated: ObservedCost vs ResearchHypothesis vs Unknown)"]
    NEVI --> D["Shadow Decision (5 语义 + Locator-Only + ExecuteRepairAllowed=false)"]
```

### 3.1 关键工程与研究不变量
1. **多候选竞争（Multi-Candidate Competition）**：
   - L1 返回排序后的全部历史候选，统一送入**单次快照一致的 L2 图评估**（避免逐个孤立评估掩盖候选间互斥冲突）。
   - 隐私被隔离/撤回的候选在公共排序与暴露追踪前静默剥离（保持**隐私非干涉**：外部输出与该候选不存在完全一致）。
   - 若首位候选因错误类比（`AvoidWhen`）或已过期（`confirmed_stale`）被抑制，且存在不与同一冲突 `ClaimKey` 矛盾的独立有效候选时，继续按确定性顺序评估次优候选；若所有候选均被抑制或竞争冲突，返回明确原因码。
2. **问题级状态隔离**：
   - `ACISessionMonitor` 在保留 Phase 1 连续失败语义的基础上，按 `ProblemKey` 隔离不同问题的状态：不同问题的单次失败不继承上一问题的连续失败计数；问题 A 的候选去重不影响问题 B 的候选或自主 `recall`。
3. **NEVI 未校准诚实披露**：
   - 明确区分三类量：`ObservedCost`（从上下文/信封字节实测的保守开销）、`UnknownIncrementalValue`（真实回放默认 `Known=false` → 保守静默）、`ResearchHypothesis`（仅在受控集成测试中显式标 `IsResearchHypothesis=true, Calibrated=false` 注入以覆盖下游状态机分支）。**真实回放严禁填充虚构成功概率或固定正收益。**

---

## 4. 真实数据观测缺口与生产接入前剩余问题清单

### 4.1 历史真实数据调查结果（0 付费调用）
1. **EXP-002-R Stage 1B 状态目录**（`~/.lumen-exp002r-deepseek-stage1b/19a3fe01...`）：
   - 经只读核查，目录内仅含 `report.json`、`ledger/state.json`、`claim.json`、`terminal.json`、`approval.json`，**不存在逐步骤 `session_messages`、`task_states`、`journal` 或 `VerificationRecord` SQLite 数据库**。
   - **不可恢复观测缺口结论**：Phase 1 的 8 条 Stage 1B 公开账本轨迹（74 步）全为 `KEEP_SILENT` 并非控制器缺陷，而是历史实验运行器未落盘逐步骤消息与验证记录。本阶段如实记录该缺口，**绝不补造历史**。
2. **本地 Core SQLite 数据库**（`LumenCortex/.lumencortex/lumencortex.db`，只读 `immutable=1`，WAL 为空）：
   - 实测含 **20 条真实已完成会话 / 5,855 条已提交 `session_messages`**（2,349 条含结构化 JSON `tool_calls` 的 assistant 消息、3,384 条 tool 结果；`task_states: 1`、`journal: 1`、`agent_steps: 0`）。
   - 本阶段直接在该只读数据库上运行 `GroundedACIPipeline` 进行真实公开事件回放与字段可观测性审计（结果见 `31-aci-phase2-grounded-replay-report.md`，仅汇报脱敏聚合统计，**绝不复制任何私有会话文本进仓库**）。

### 4.2 生产接入前剩余问题清单（明确未解除）
| 编号 | 类别 | 当前状态 | 说明 |
|---|---|---|---|
| `EngineID10Wired == false` | Core 生产接线 | **未解除** | 认知提示通道与 ACI 仍严格隔离于离线研究包，未接入 Core `internal/agent` 运行循环。 |
| `IDEP-P5-1..6` | Core 事务/清除契约 | **未解除** | Core `purge.go` 物理清除升级、原子交付+`derived_origins` 事务提交等仍属 Core 生产 blocker。 |
| `CE-11` | Core 并发/生命周期 | **未解除** | 生产并发控制与运行期挂起边界未变更。 |
| `COG-EXPERIENCE-STEP-DEADLOCK` | Core 经验步骤死锁 | **未解除** | Core `experience` 生产缺陷保持登记未解除。 |
| `NEVI-UNCALIBRATED` | 决策收益校准 | **未校准** | 无真实非饱和任务的增量收益实测数据；真实回放必须保持 `UNKNOWN` 保守静默。 |
| `L4-CORE-STORE-PERSISTENCE` | L4 生产存储 | **未接入** | `StructuredProbeArgs` 目前仅在 `internal/cogevo/eca` 离线研究层持久化/迁移，未修改 Core `cognition_nodes` 表结构。 |
| `IMPORTED-SESSION-JOURNAL-GAP` | 历史导入数据缺口 | **已知缺口** | 导入自外部 harness 的旧会话缺少 `journal.tool.end` 与 `task_states.verification`，离线转换器按设计标 `UNKNOWN`。 |
