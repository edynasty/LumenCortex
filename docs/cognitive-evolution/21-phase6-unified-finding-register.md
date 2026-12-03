# 21 — Phase 6 统一 Finding Register（双审全量接收、根因聚类与 67 项 Opus 响应矩阵）

- **阶段**：LumenCortex Cognitive Evolution — Phase 6（ECA 双审问题修复、架构收敛与核心实现）
- **主实施负责人**：Neon（自 Opus 5.5 xhigh 正式交接；后续由 Gemini Carbon 独立审核理论与架构，Astra 6.1 独立审核算法、实验与工程）
- **实施分支与隔离工作树**：`fix/cognitive-eca-phase5-findings` @ `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-neon-fixes`
- **冻结输入基线**：`research/cognitive-eca` @ `53eb5a0829d7a6db582e35ed299479be4aa0a222`（tree `17b6d2b3526a48173fa0de6128874936563f38f0`）
- **全量只读吸收来源（原审查分支与历史工作树零修改）**：
  1. **Opus Phase 5 独立审查**（`review/cognitive-eca-opus-phase5-53eb5a0@9026654f`）：新增 **67 项** Finding（`0 P0 / 12 P1 / 35 P2 / 20 P3`）+ **40 项** Phase 4 `OPUS-ECA-01..40` 复验状态 + `D-P5-1..6` + `IDEP-P5-1..6`；
  2. **Astra Phase 5 独立审查**（detached `53eb5a08`）：**95 项**复验矩阵（`CE-01..18` + `P4-01..15` + `OPUS-ECA-01..40` + `URC-01..22`：`31 CLOSED_VERIFIED / 53 PARTIALLY_RESOLVED / 5 ACCEPTED_LIMITATION / 2 UNVERIFIABLE / 2 PRODUCTION_BLOCKER / 2 OPEN`）+ Phase 5 专项发现（`ORACLE-A..D`、`F1-1..8`、`F3-1..8`、`F4-1..5`、`ADM-01..21` 与 Hint/ID-10、WAL、Core 2.0 `7240e8ee` 冲突及 EXP-011 复现发现）；
  3. **Carbon Phase 5 冻结交付**：[`17-phase5-unified-finding-register.md`](17-phase5-unified-finding-register.md)、[`18-opus-patch-absorption-ledger.md`](18-opus-patch-absorption-ledger.md)、[`19-core-defect-cog-experience-step-deadlock.md`](19-core-defect-cog-experience-step-deadlock.md)、[`20-phase5-eca-freeze-handoff.md`](20-phase5-eca-freeze-handoff.md) 与 `DF-1..DF-8`。

> [!IMPORTANT]
> **Phase 6 状态纪律（Owner §4 / §12 / §13 硬规则）**
> 1. **禁止重复计数**：同一缺陷在不同审校者或 Phase 4/5 编号下的重合项统一收拢到 10 个 **Phase 6 根因簇（`P6-RC-01..P6-RC-10`）**，保留全部原始编号以便双向溯源；
> 2. **禁止自行关闭 Finding**：所有由 Neon 修复并通过红→绿验证的条目，最高只允许标注 **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**，等待 Carbon（理论/架构）与 Astra（算法/实验/工程）独立审核后方可由审校者关闭；
> 3. **永久红线**：`CE-01` 维持 **`UNVERIFIABLE`**；`CE-11` / 真实 Core Engine 生产 `ID-10` 接线维持 **`PRODUCTION_BLOCKER_OPEN`**（生产集成维持 `BLOCKED`）；`Beta-UCB` 维持 **`NOT_FROZEN`**；`EXP-002-R` 维持 **`NOT_READY`**（零付费模型请求）。

---

## 1. Phase 6 十大根因聚类总表（不重复计数、覆盖全部双审编号）

类别标记：`[C]` 代码缺陷（Code）、`[T]` 理论与语义（Theory/Design）、`[E]` 实验与统计（Experiment/Reporting）、`[I]` 生产集成依赖（Production Integration）。

| 根因簇 | 最高级别 | 缺陷分类 | 收拢的 Opus P5 编号 | 收拢的 Astra P5 / P4 / CE / URC 编号 | 对应 DF & Owner 裁决 | 目标提交批次 | 验收标准（供 Carbon & Astra 独立复验） |
|---|---|---|---|---|---|---|---|
| **P6-RC-01** | **P1** (含 P0 残留) | `[C][T]` | `P5-L2-01..08` | `ORACLE-A..D`, `P4-04/05/06`, `CE-09`, `OPUS-ECA-04/06/19/25/31/37/38`, `URC-01/02/03/22` | `DF-2`, Owner §6 (`AssessCognition` 扩展) | **Batch 2 (L2)** | 入口拒绝越界子句、求值无运行期截断；独立暴力 $2^V$ Oracle 验证 0 假可用 / 0 子句序翻转；Fence 来源在冲突中不可见；弱证据不压强证据（映射 Core `knowledge.EvidenceLevel`）；线性 Pass 2 工作队列 + Tarjan SCC `EffectiveSources` 证明 $4\times$ 链长为线性扩展；非测试 SQLite 快照 + `WorkspaceFingerprint` + `context.Canceled` 透传；清晰解释 1,516 WFS 怀疑性与 0-模型局部化 |
| **P6-RC-02** | **P1** | `[C][E]` | `P5-MEM-01..09` | `F1-1..8`, `P4-01/02/03`, `CE-03/04/13/16`, `OPUS-ECA-03/20/33/34`, `URC-05/06/15` | `DF-1` | **Batch 3 (L1)** | 单一统一 IDF 空间段落 BM25（`TestOX20` 长日志在全词距稳居 Top-1）；伙伴头走权威当前源读取（禁用构建期缓存泄漏）；按 `(session, seq, ordinal)` 权威读取重复 Call ID；恢复 Opus `StreamSpans` / `args` 回归测试并修单数 span；精确多片段字节与段数统计；`PageReadLimitBytes<=512` 守预算；Rank-1 嵌套键限幅；2 阶段口径与 `70/70`、`41/403` 诚实报告 |
| **P6-RC-03** | **P1** (+ 生产阻断) | `[C][T][I]` | `P5-MEM-10..16` | `CE-11`, `P4-08/09`, `OPUS-ECA-10/11/16`, `HINT_PRIVACY_ID10` §3.1-3.8, `URC-04` | `DF-6`, Owner §8 (`Locator-only Hint`), `IDEP-P5-2` | **Batch 4 (Hint/ID-10)** | **Hint 仅携带 `HintLocator`（含 `Seq`/`Ordinal`），不持久化历史正文**；读取必须走 `ResolveHintLocator`: `Locator → 权威 Store → source_fences 检查 → derived_origins 暴露登记 → 有界原文`；`ProjectHintMessage` 拒绝不完整溯源；真实逐信封审计（删通道硬编码常量，测试全部多源、拒绝 `TTLSteps>0` 与未知 Kind）；真实临时 `session.Store` 端到端测试实证 `copyFilter` 缺口并登记 `IDEP-P5-2`，诚实维持生产 `ID-10` 为 `PRODUCTION_BLOCKER_OPEN` |
| **P6-RC-04** | **P1** | `[C][T][E]` | `P5-L3-01..13` | `F3-1..8`, `P4-07`, `CE-10/17`, `OPUS-ECA-08/24/26`, `URC-09` | `DF-4`, `DF-5`, Owner §7 | **Batch 5 (L3 & Loop)** | `AssessCompletionGroundingFromCore` 直接以 Core `cov.Complete()` / `cov.Missing` / `cov.Rejected` 为唯一权威（0 分歧）；清晰区分 6 类完成状态；将正则辅助降格并重命名为离线语料诊断函数；修 `TrailingDomainFailure`（`ls`/`git status`/`grep`/`true`/`sleep`/`cd && echo` 不再清除失败状态）；修 `reECABlocker` 否定短语误触；统一 `ExcessInfo` 口径；恢复 `isRepeat` 域失败限定；删 `ArmNEVIProxyGate` 别名与死代码 `isVerifyCommand`；`EXP-012` 补任务内 `R0-R1`、披露 72 无奖会话并动态度量 `host_verified` |
| **P6-RC-05** | **P1** | `[C][T]` | `P5-LOOP-01..06`, `P5-ARCH-03` | `F4-5`, `OPUS-ECA-27`, `URC-12` | `DF-3` | **Batch 5 (L3 & Loop)** | 跨步持久化 `L3SessionTracker`（恢复去重与 `MaxPushes`）；按 `LineageRoot` 排除而非仅 `SessionID`；Edge 1 加时间因果守卫（`endedBefore <= activeStart`）；Edge 4 仅由真实校验失败驱动并读真实世界快照；**真正闭合 outcome→未来决策反馈边**：`Decide` 消费 L2 verdict 抑制 `Conflicted`/`Stale`/`PrivacyWithheld` 先例 + 闭合的 `PrecedentEpisodeNote`（含 `HintID`）回写 L1 并被后续会话检索 |
| **P6-RC-06** | **P1** | `[C][T][E]` | `P5-L4-01..13`, `P5-L4-15` | `F4-1..4`, `P4-10/11/12/13`, `OPUS-ECA-14/15/17/18/22/30/36`, `URC-10/11` | `DF-7`, Owner §9 (`Beta-UCB` 不冻结) | **Batch 6 (L4)** | 结构化特征探针线索 + 对称归一化 + 词边界匹配（修 `[project]` 同首行冲突、`case_1`/`case_10` 前缀碰撞、路径自不匹配）；无观测探针不得通过 `Validate`；评估与选择器强制检查 `State`（抑制 `NeedsRevision`/`Rejected`/`LowUtilityAdvisory`）与结构化词元集合 `AvoidWhen`；高危 Schema 需显式宿主审批记录；扩展 `reDestructiveRepair` 覆盖 Opus 11 类 + Astra `mv`/`sed -i`；Tier-4 需独立任务指纹与域内病因；剔除 `ps \| grep`/`dpkg -l` 伪修复；删绝对 `<0.35` 阈值改相对空臂；真配对 RNG (`2*trials`) + 多随机种子漂移置信区间；真实 F1 同症对照 + 跨例/变异探针集 |
| **P6-RC-07** | **P2** (`OPEN`) | `[C][I]` | `P5-L4-14`, `P5-L4-09` (failed-origin 部分) | `OPUS-ECA-21`, `URC-14` | Owner §10 (`COG-EXPERIENCE-STEP-DEADLOCK`), `IDEP-P5-5` | **Batch 6 (Deadlock Spec)** | 补全文档 19 方案 A1（加入 `internal/toolset/cognitive.go:21 "maxItems": 8`、`session/experience.go:101` >8 eval checks 截断、`runtime/experience.go:210` 失败步骤 origin 拒收）+ 交付不改动共享 Core 源码的独立调用链红绿复现测试 `experience_deadlock_spec_test.go` 与生产影响分析 + 登记 `IDEP-P5-5` |
| **P6-RC-08** | **P1** | `[C][E]` | `P5-LOOP-07..12` | `ADM-01..21`, `P4-14`, `CE-12/18`, `OPUS-ECA-12`, `URC-13` | `DF-8`, Owner §11 (`EXP-002-R` 离线准入) | **Batch 7 (EXP-002-R)** | 唯一预算权威（显式涵盖预分叉、无分叉任务、分叉 3 臂与独立有界恢复重试额度，消除 `720/900/1080/4500` 冲突）；主终点+单因子主对比（两组相同主动 Recall，隔离推送增量）+ 互斥支持/证伪/不确定规则 + Holm-Bonferroni 校正 + 无条件功效（`N=120` 达 ≥80%）；持久化失败 fail-closed (HTTP 503，0 上游命中) + 启动完整性与 stage 绑定；严格 JSON `model` 防解析差异；唯一 `X-Request-ID`、`X-Exp-Tag` 语法、单臂步数上限、`MaxConcurrency` 信号量、可配超时、禁回环命中本地 `:18080`；隔离 Git 环境；真行为 Shell Verifier + V2 正对照检漏 + V3 `HEAD`/权限/对话前缀/DF-6 Locator 注入 + 运行时实测计数（零付费） |
| **P6-RC-09** | **P2** | `[T][I]` | `P5-ARCH-01`, `P5-ARCH-02`, `P5-ARCH-03` | `CORE20_COMPATIBILITY` (`7240e8ee` 3 冲突), `URC-20/21` | `IDEP-P5-1..6`, `D-P5-1..6` | **Batch 8 (Arch & Core 2.0)** | 重写 `04-target-architecture.md` 对齐 DF 与 Owner Phase 6 裁决（补齐 7 域映射、`AssessCognition` 扩展、Locator-only Hint、撤回无证据 `REPLACE`、清除 Tier 1/NEVI/正则完成状态机）；更新 `14-core-2.0-integration.md`（登记 `IDEP-P5-1..6`、记录 `7240e8ee` 3 处历史 `ID-09` 冲突取 Core 2.0 侧方案、修 `:83` 尾槽旧表述、明确 L3/`NavIndex` 生产归属）；更新 `15-implementation-roadmap.md`（删 `:77` 720 旧预算）与 `decisions/README.md` |
| **P6-RC-10** | **P2** | `[E]` | `P5-MEM-08/09`, `P5-L3-08/09`, `P5-L4-02`, `P5-LOOP-08/09` | `EXP011_REPRODUCTION`, `ORACLE-D`, `F1-1/2/3/5`, `F3-1/2/3/4/6`, `F4-1/4`, `CE-01/02/14` | 方法学收敛 | **Batch 8 & 9 (EXP-012 & Freeze)** | 冻结原样保留 `EXP-010/results/` 与 `EXP-011/results/`；新增 `eca-exp12` 产出诚实离线复核报告 `EXP-012`（完整拆解全部 5 部分修复前后指标、精确区分 `T-4096`/`E-4096` 与独立 RNG、`len>5000` 字节准确标注、无付费请求）；生成最终 Commit/Tree SHA、SHA-256 清单与双独立审核交接包 `22` |

---

## 2. Opus Phase 5 全部 67 项 Finding 响应矩阵（逐条溯源，零遗漏）

状态值约定：
- `PLANNED_PHASE6_REMEDIATION`：已定位根因并纳入对应提交批次，待实施与红绿验证；
- `CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`：已完成红→绿测试、代码与文档修复，等待 Carbon & Astra 独立审核；
- `CANDIDATE_FIXED_WITH_INTEGRATION_DEP`：离线/研究层已修复并实证，生产接线受 Core 2.0 边界约束已登记 `IDEP-P5-*`，生产状态维持 `BLOCKED`；
- `REJECTED_WITH_EVIDENCE`：经源码与反例核实原 Finding 不成立（必须附完整证据）。

| 序号 | Opus P5 ID | 级别 | 分类 | 归属根因簇 | 批次 | 核心问题摘要 | 修复与验证状态（随批次提交回填精确 Commit & 红绿证据） |
|---:|---|---|---|---|---|---|---|
| 1 | `P5-L2-01` | **P1** | `[C][T]` | `P6-RC-01` | Batch 2 | 运行期 8 子句 / 宽 6 截断对反方反保守导致 65 例假 `Applicable` | `PLANNED_PHASE6_REMEDIATION` |
| 2 | `P5-L2-02` | **P1** | `[C]` | `P6-RC-01` | Batch 2 | 越界条目子句重排翻转判定（972 翻转），违背定理 2 | `PLANNED_PHASE6_REMEDIATION` |
| 3 | `P5-L2-03` | P2 | `[T][E]` | `P6-RC-01` | Batch 2 | 未知反方采用闭世界语义未声明，缺 `ContestedUnverified` 标注 | `PLANNED_PHASE6_REMEDIATION` |
| 4 | `P5-L2-04` | P2 | `[T][C]` | `P6-RC-01` | Batch 2 | 被 Fence 反方仍可使洁净主张 `Conflicted`（侧信道与窗期抖动） | `PLANNED_PHASE6_REMEDIATION` |
| 5 | `P5-L2-05` | P2 | `[E][C]` | `P6-RC-01` | Batch 2 | 裸 `EpistemicWorld` 未执行文档声称的双读稳定性校验 | `PLANNED_PHASE6_REMEDIATION` |
| 6 | `P5-L2-06` | P3 | `[E][C]` | `P6-RC-01` | Batch 2 | Pass 2 陈旧链与 `EffectiveSources` 均呈 $O(n^2)$ 且漏计 `evals` | `PLANNED_PHASE6_REMEDIATION` |
| 7 | `P5-L2-07` | P3 | `[T]` | `P6-RC-01` | Batch 2 | `09` §4.3 终态公式字面不可满足（`Key ∈ C*∪U*` 与 `v ∈ M*+` 互斥） | `PLANNED_PHASE6_REMEDIATION` |
| 8 | `P5-L2-08` | P3 | `[T][C]` | `P6-RC-01` | Batch 2 | SQLite 快照仅在 `_test.go`、吞掉 `derived_origins` 错、未验 `WorkspaceFingerprint` | `PLANNED_PHASE6_REMEDIATION` |
| 9 | `P5-L3-01` | **P1** | `[C]` | `P6-RC-04` | Batch 5 | `AssessCompletionGroundingFromCore` 忽略 Core `ClaimRejected` 误报已确认 | `PLANNED_PHASE6_REMEDIATION` |
| 10 | `P5-L3-02` | P2 | `[C]` | `P6-RC-04` | Batch 5 | 自写 switch 与 Core `Coverage.Missing` 在 revalidated/unpinned/空指纹分歧 | `PLANNED_PHASE6_REMEDIATION` |
| 11 | `P5-L3-03` | **P1** | `[T][E]` | `P6-RC-04` | Batch 5 | 正则完成状态机仍留在核心且产生全部 EXP-011 Part 3 数值；FromCore 未跑实数 | `PLANNED_PHASE6_REMEDIATION` |
| 12 | `P5-L3-04` | P2 | `[T]` | `P6-RC-04` | Batch 5 | DF-5 必选主张提醒与 Core `verifygate` 反馈重复且无调用点规范 | `PLANNED_PHASE6_REMEDIATION` |
| 13 | `P5-L3-05` | P2 | `[C]` | `P6-RC-04` | Batch 5 | `echo` 仅查首词，`cd && echo`/`ls`/`git status`/`true`/`sleep` 清除尾部失败；死代码 | `PLANNED_PHASE6_REMEDIATION` |
| 14 | `P5-L3-06` | P2 | `[C][T]` | `P6-RC-04` | Batch 5 | 特异性门输入在 EXP-011（IDF 和）与 DF-3（`ExcessInfo`）不一致且常数无来源 | `PLANNED_PHASE6_REMEDIATION` |
| 15 | `P5-L3-07` | P2 | `[T]` | `P6-RC-04` | Batch 5 | `isRepeat` 放宽至非域失败与 `ConsecFails`，在 R1 成功会话触发 71% | `PLANNED_PHASE6_REMEDIATION` |
| 16 | `P5-L3-08` | P2 | `[E]` | `P6-RC-04` | Batch 8 | EXP-011 Part 3 混并任务构成辛普森悖论、未披露 72 无奖会话及指标漂移 | `PLANNED_PHASE6_REMEDIATION` |
| 17 | `P5-L3-09` | P2 | `[E]` | `P6-RC-04` | Batch 8 | `host_verified=0` 系硬编码常量非动态测量 | `PLANNED_PHASE6_REMEDIATION` |
| 18 | `P5-L3-10` | P3 | `[E]` | `P6-RC-04` | Batch 8 | 离线软提示灵敏度塌缩（3/93 vs 3/93），Youden $J \approx 0$ | `PLANNED_PHASE6_REMEDIATION` |
| 19 | `P5-L3-11` | P3 | `[C]` | `P6-RC-04` | Batch 5 | `reECABlocker` 将否定短语（`"Nothing is unfinished"`）误判为阻塞声明 | `PLANNED_PHASE6_REMEDIATION` |
| 20 | `P5-L3-12` | P3 | `[E][C]` | `P6-RC-04` | Batch 5 | 六臂非单因子、残余 `ArmNEVIProxyGate` 别名与 `≥`/`>` 注释不符、8.3077 舍入 | `PLANNED_PHASE6_REMEDIATION` |
| 21 | `P5-L3-13` | P3 | `[E]` | `P6-RC-04` | Batch 5 | `06:64` 宣称被抑推送含可复用线索对后两臂未实测 | `PLANNED_PHASE6_REMEDIATION` |
| 22 | `P5-L4-01` | **P1** | `[T][C]` | `P6-RC-06` | Batch 6 | 首行子串 `ExpectedCue` 无法区分同首行真实文件（如 `[project]`） | `PLANNED_PHASE6_REMEDIATION` |
| 23 | `P5-L4-02` | **P1** | `[E]` | `P6-RC-06` | Batch 6/8 | EXP-011 Part 5 "20 场景" 为单模板硬编码循环重放，属自证同语反复 | `PLANNED_PHASE6_REMEDIATION` |
| 24 | `P5-L4-03` | P2 | `[C][E]` | `P6-RC-06` | Batch 6 | 无观测探针时的合成线索 `FailureStage_diagClass` 仍通过 `Validate`（F1 占 16/17） | `PLANNED_PHASE6_REMEDIATION` |
| 25 | `P5-L4-04` | P2 | `[C]` | `P6-RC-06` | Batch 6 | 脱敏仅施加于 `ExpectedCue` 而非新探针输出，含绝对路径线索永不自匹配 | `PLANNED_PHASE6_REMEDIATION` |
| 26 | `P5-L4-05` | **P1** | `[T][C]` | `P6-RC-06` | Batch 6 | 过期/`NeedsRevision` 状态被求值器忽略、`AvoidWhen` 逐字匹配、空串产 `"parameterized_step"` | `PLANNED_PHASE6_REMEDIATION` |
| 27 | `P5-L4-06` | P2 | `[T][C]` | `P6-RC-06` | Batch 6 | 晋升 `Validated` 仅查新会话串 + 调用方布尔；高危 Schema 无需宿主审批即转正 | `PLANNED_PHASE6_REMEDIATION` |
| 28 | `P5-L4-07` | P2 | `[T][C]` | `P6-RC-06` | Batch 6 | Tier-4 仅数不同 `TaskID` 字符串；F1 两条晋升均为非域噪声 | `PLANNED_PHASE6_REMEDIATION` |
| 29 | `P5-L4-08` | P2 | `[C]` | `P6-RC-06` | Batch 6 | 11 类破坏性命令绕过 `reDestructiveRepair` 宿主门（另加 Astra `mv`/`sed -i`） | `PLANNED_PHASE6_REMEDIATION` |
| 30 | `P5-L4-09` | P2 | `[C][I]` | `P6-RC-06`/`07` | Batch 6 | 声称"无损"的 `ToExperienceProposal` 丢弃风险/门控/状态；Core 拒绝含失败步的 origin | `PLANNED_PHASE6_REMEDIATION` |
| 31 | `P5-L4-10` | P2 | `[T][C]` | `P6-RC-06` | Batch 6 | 绝对阈值 `UCB(1.28) < 0.35` 仍在运行，错伤难题有益策略、漏报易题有害策略 | `PLANNED_PHASE6_REMEDIATION` |
| 32 | `P5-L4-11` | P2 | `[T][E]` | `P6-RC-06` | Batch 6 | 仅按 `repairAttempted` 更新属 per-protocol 偏差；零效应安慰剂得后验 `0.807` | `PLANNED_PHASE6_REMEDIATION` |
| 33 | `P5-L4-12` | P2 | `[C]` | `P6-RC-05` | Batch 5 | Edge 4 只要 `counterexampleObsSeq > 0` 即发反例（连通过测试也当反例） | `PLANNED_PHASE6_REMEDIATION` |
| 34 | `P5-L4-13` | P3 | `[E]` | `P6-RC-06` | Batch 6 | 静态 z 锁死叙事失实（实为 4/10 次抽样、5000 种子错选 9.24%）；自适应提升估计偏高 | `PLANNED_PHASE6_REMEDIATION` |
| 35 | `P5-L4-14` | P3 | `[E][I]` | `P6-RC-07` | Batch 6 | 文档 19 方案 A1 漏 `toolset/cognitive.go:21 maxItems:8`、>8 checks 截断与失败 origin 拒收 | `PLANNED_PHASE6_REMEDIATION` |
| 36 | `P5-L4-15` | P2 | `[C][E]` | `P6-RC-06` | Batch 6 | F1 提取产出低且将只读 `ps \| grep`、`dpkg -l` 误当修复动作 | `PLANNED_PHASE6_REMEDIATION` |
| 37 | `P5-LOOP-01` | **P1** | `[T][C]` | `P6-RC-05` | Batch 5 | "四边闭环"实际开环：结果不回流至未来 L3 决策，笔记不入检索，L2 不抑推送 | `PLANNED_PHASE6_REMEDIATION` |
| 38 | `P5-LOOP-02` | P2 | `[C]` | `P6-RC-05` | Batch 5 | Edge 4 靠调用方常量与人造快照驱动，误用 seq 14 `"4 passed"` 为反例 | `PLANNED_PHASE6_REMEDIATION` |
| 39 | `P5-LOOP-03` | P2 | `[C]` | `P6-RC-05` | Batch 5 | 每步新建 `L3SessionTracker` 导致 LD-13 去重与 `MaxPushes` 跨步失效 | `PLANNED_PHASE6_REMEDIATION` |
| 40 | `P5-LOOP-04` | P2 | `[C]` | `P6-RC-05` | Batch 5 | 同代际排除比较 `SessionID` 而非 `LineageRoot` | `PLANNED_PHASE6_REMEDIATION` |
| 41 | `P5-LOOP-05` | P3 | `[E][T]` | `P6-RC-05` | Batch 5 | `CloseEpisodeNote` 恒传 `""` 生成固定模板且缺失 `HintID` 归因字段 | `PLANNED_PHASE6_REMEDIATION` |
| 42 | `P5-LOOP-06` | P2 | `[T][C]` | `P6-RC-05` | Batch 5 | Edge 1 缺少时间因果守卫（F1 上 22/45 候选来自未来/未结束会话） | `PLANNED_PHASE6_REMEDIATION` |
| 43 | `P5-LOOP-07` | **P1** | `[T][E]` | `P6-RC-08` | Batch 7 | `EXP-002-R` 协议缺主终点、多重校正、明确 `silent_control`、精确 `t*` 与顺序随机化 | `PLANNED_PHASE6_REMEDIATION` |
| 44 | `P5-LOOP-08` | P2 | `[E]` | `P6-RC-08` | Batch 7 | 混淆条件功效（80.3%）与无条件功效（100 分叉仅 74.7%/66.1%，需约 120 分叉） | `PLANNED_PHASE6_REMEDIATION` |
| 45 | `P5-LOOP-09` | P2 | `[T][E]` | `P6-RC-08` | Batch 7/8 | 预算漏算预分叉/无分叉/恢复重试；单臂步数与标签未强制；`15:77` 与 D-05 仍残留旧数 | `PLANNED_PHASE6_REMEDIATION` |
| 46 | `P5-LOOP-10` | P2 | `[C]` | `P6-RC-08` | Batch 7 | `exp002r-runner` 静默丢弃 `persistLocked` 错误（故障重启可突破上限）且不校验空文件/stage | `PLANNED_PHASE6_REMEDIATION` |
| 47 | `P5-LOOP-11` | P3 | `[C]` | `P6-RC-08` | Batch 7 | 模型锁 JSON 解析存在大小写与重复键差异（验证后原样转发原始字节） | `PLANNED_PHASE6_REMEDIATION` |
| 48 | `P5-LOOP-12` | P2 | `[E][C]` | `P6-RC-08` | Batch 7 | Dry-run V1–V3 自证循环、硬编码安全布尔字面量、缺真实分叉/执行器、回环放行 `:18080` | `PLANNED_PHASE6_REMEDIATION` |
| 49 | `P5-MEM-01` | **P1** | `[C][E]` | `P6-RC-02` | Batch 3 | `OPUS-ECA-20` 未解：长日志全词距仍排 20/20，且两套独立 IDF 空间经 `max` 混并 | `PLANNED_PHASE6_REMEDIATION` |
| 50 | `P5-MEM-02` | **P1** | `[C]` | `P6-RC-02` | Batch 3 | 伙伴调用头读构建期缓存 `callHead`/`pu.Text`，绕过权威读取泄漏已涂黑内容 | `PLANNED_PHASE6_REMEDIATION` |
| 51 | `P5-MEM-03` | P2 | `[C]` | `P6-RC-02` | Batch 3 | `readAuthoritativeText` 忽略 `Ordinal`，同条重复 Call ID 返回错误兄弟文本 | `PLANNED_PHASE6_REMEDIATION` |
| 52 | `P5-MEM-04` | P3 | `[C][E]` | `P6-RC-02` | Batch 3 | 单数词元 span 尾部包含 `s` 回归，且删除两项 Opus `sessionlog` 回归测试 | `PLANNED_PHASE6_REMEDIATION` |
| 53 | `P5-MEM-05` | P3 | `[C]` | `P6-RC-02` | Batch 3 | 多片段 `OmittedBytes` 错计分隔符字节、`FragmentCount` 被源正文分隔串误导 | `PLANNED_PHASE6_REMEDIATION` |
| 54 | `P5-MEM-06` | P3 | `[C]` | `P6-RC-02` | Batch 3 | `PageReadLimitBytes ≤ 512` 时伙伴头未计入总预算导致超限 | `PLANNED_PHASE6_REMEDIATION` |
| 55 | `P5-MEM-07` | P3 | `[T][C]` | `P6-RC-02` | Batch 3 | Rank-1 嵌套执行上下文键无深度/数量上限，40 嵌套键挤掉 `cmd` | `PLANNED_PHASE6_REMEDIATION` |
| 56 | `P5-MEM-08` | P3 | `[E]` | `P6-RC-02` | Batch 3 | `70/76 (92.1%)` 误用子串扫描，按真实参数键实为 `70/70 (100%)` | `PLANNED_PHASE6_REMEDIATION` |
| 57 | `P5-MEM-09` | P2 | `[E]` | `P6-RC-02` | Batch 3/8 | EXP-011 Part 1 实为 2 阶段已知项检索，含恒真授权与自证计数器 | `PLANNED_PHASE6_REMEDIATION` |
| 58 | `P5-MEM-10` | **P1** | `[T][I]` | `P6-RC-03` | Batch 4 | 只追加提示行持久化历史正文，源物理删除后正文仍留盘（Owner 裁决改 Locator-only） | `PLANNED_PHASE6_REMEDIATION` |
| 59 | `P5-MEM-11` | P2 | `[T]` | `P6-RC-03` | Batch 4 | 模型复述提示正文后被当作消费会话原始证据洗白回 L1 | `PLANNED_PHASE6_REMEDIATION` |
| 60 | `P5-MEM-12` | P2 | `[C][E]` | `P6-RC-03` | Batch 4 | `ProjectHintMessage` 未按文档 `08:30` 拒绝 `LineageComplete=false` 信封 | `PLANNED_PHASE6_REMEDIATION` |
| 61 | `P5-MEM-13` | P2 | `[E][C]` | `P6-RC-03` | Batch 4 | `AuditChannelInvariants` 多项判别器为通道常量或自指检查（TTL/Kind/多源漏测） | `PLANNED_PHASE6_REMEDIATION` |
| 62 | `P5-MEM-14` | P3 | `[T][I]` | `P6-RC-03` | Batch 4 | 以 `role="user"` 递送原始正文形成跨会话提示注入面 | `PLANNED_PHASE6_REMEDIATION` |
| 63 | `P5-MEM-15` | P3 | `[E]` | `P6-RC-03` | Batch 4 | 缓存仿真不足以按成本支撑只追加默认（剩余 >91 轮反贵于 mid-TTL）且漏建模撤回 | `PLANNED_PHASE6_REMEDIATION` |
| 64 | `P5-MEM-16` | P3 | `[E]` | `P6-RC-09` | Batch 8 | `14-core-2.0-integration.md:83` 仍残留旧 `uncached_tail` 优先表述 | `PLANNED_PHASE6_REMEDIATION` |
| 65 | `P5-ARCH-01` | P2 | `[E][T]` | `P6-RC-09` | Batch 8 | `04-target-architecture.md` 未收敛至 DF 规范，多节残留 Phase 4 旧方案 | `PLANNED_PHASE6_REMEDIATION` |
| 66 | `P5-ARCH-02` | P2 | `[T][I]` | `P6-RC-09`/`01` | Batch 2/8 | 7 域映射缺失推理/信念修正/验证，且与 Core 存在 3 处未说明语义重复 | `PLANNED_PHASE6_REMEDIATION` |
| 67 | `P5-ARCH-03` | P3 | `[T][I]` | `P6-RC-05`/`09` | Batch 5/8 | 生产中每会话 L3 状态与 `NavIndex` 生命周期归属未定义 | `PLANNED_PHASE6_REMEDIATION` |

---

## 3. Astra Phase 5 全量复验映射（原 18 项 CE + 15 项 P4 + 40 项 Opus P4 + 22 项 URC + Phase 5 专项发现）

### 3.1 95 项历史矩阵基线分布（Astra `FINDING_REVERIFICATION_MATRIX.md` @ `53eb5a08`）

| 组别 | 总计 | `CLOSED_VERIFIED` | `PARTIALLY_RESOLVED` | `ACCEPTED_LIMITATION` | `UNVERIFIABLE` | `PRODUCTION_BLOCKER` | `OPEN` | Phase 6 处置策略 |
|---|---:|---:|---:|---:|---:|---:|---:|---|
| `CE-01..18` | 18 | 4 (`05,07,08,15`) | 10 (`03,04,06,09,10,12,13,16,17,18`) | 2 (`02,14`) | 1 (`01`) | 1 (`11`) | 0 | 保留 4 项已闭与 3 项永久边界（`CE-01/02/14`）；`CE-11` 保持 `PRODUCTION_BLOCKER_OPEN` 并以 Locator-only + 真实 Store 测试明确生产缺口；其余 10 项按 `P6-RC-01..08` 深化修复 |
| `P4-01..15` | 15 | 6 (`02,05,11,12,13,15`) | 9 (`01,03,04,06,07,08,09,10,14`) | 0 | 0 | 0 | 0 | 保留 6 项已闭；其余 9 项全部映射至 `P6-RC-01..08` 补齐反例缺口（含 P0 `P4-06` 非测试 SQLite 快照 + `WorkspaceFingerprint` + 暴露边界清晰声明） |
| `OPUS-ECA-01..40` | 40 | 18 (`01,02,04,05,07,09,10,13,14,23,27,28,29,32,34,35,39,40`) | 21 | 0 | 0 | 0 | 1 (`21`) | 保留 18 项已闭（其中 `OPUS-ECA-34` 发现残余 `P5-MEM-03`、`OPUS-ECA-27` 发现残余 `P5-LOOP-01` 均在 Phase 6 补修）；`OPUS-ECA-21` 在 `P6-RC-07` 补全独立缺陷方案与红绿测试规范 |
| `URC-01..22` | 22 | 3 (`07,12,19`) | 13 | 3 (`16,18,21`) | 1 (`17`) | 1 (`04`) | 1 (`14`) | 全部非关闭根因逐一映射到 `P6-RC-01..10` |
| **合计** | **95** | **31** | **53** | **5** | **2** | **2** | **2** | 零重复计数，全部留待 Carbon & Astra 独立复验 |

### 3.2 Astra Phase 5 专项新发现全量映射（`ORACLE-A..D`、`F1/F3/F4`、`ADM-01..21` 与未编号专项）

| Astra 专项命名空间 | 全部 `OPEN` / 未闭编号 | 归属 Phase 6 根因簇 | 对应提交批次 | Phase 6 目标动作 |
|---|---|---|---|---|
| **L2 Oracle (`ORACLE-A..D`)** | `ORACLE-A` (`OPEN`), `ORACLE-B` (`OPEN`), `ORACLE-C` (`OPEN`), `ORACLE-D` (`OPEN`) | `P6-RC-01`, `P6-RC-10` | Batch 2 & 8 | 入口强约束删运行期截断（消 `ORACLE-A`）；线性 Tarjan SCC `EffectiveSources` + 计入 `evals`（消 `ORACLE-B`）；显式诊断字段暴露 0-模型局部化与 WFS 1,516 怀疑性（`ORACLE-C`）；区分 `T-4096`/`E-4096` 与独立 shuffle RNG（`ORACLE-D`） |
| **L1 算法 (`F1-1..8`)** | `F1-1..5` (`PARTIALLY_RESOLVED`), `F1-8` (`ACCEPTED_LIMITATION`) | `P6-RC-02`, `P6-RC-10` | Batch 3 & 8 | 拆分字面 `0/362` 与 `#h:` 头部别名 `41/403`（`F1-1/2`）；实测 deny-case 授权与独立定位断言（`F1-3`）；保持词法无答案限定（`F1-4`）；可区分长日志基线对比使 `OX20` 真实翻转（`F1-5`） |
| **L3 算法 (`F3-1..8`)** | `F3-5` (**`OPEN`**), `F3-6` (`OPEN` 口径), `F3-1/3/4` (`PARTIALLY_RESOLVED`), `F3-2` (`UNVERIFIABLE`) | `P6-RC-04`, `P6-RC-10` | Batch 5 & 8 | 禁止 `ls`/`git status`/`grep` 等只读命令清除 `TrailingDomainFailure`（`F3-5`）；诚实披露 3/93 R1 软提醒且不升级硬门（`F3-6`）；对齐聚类估计量与任务内对比（`F3-1`）；动态测量 `host_verified` 标注 `N/A`（`F3-2`）；重命名跨阶段指标与上界计数（`F3-3/4`） |
| **L4 算法 (`F4-1..5`)** | `F4-1..4` (`PARTIALLY_RESOLVED`) | `P6-RC-06`, `P6-RC-10` | Batch 6 & 8 | 结构化特征线索 + 词边界消 `case_1`/`case_10` 碰撞（`F4-1`）；词元归一化 `AvoidWhen`（`F4-2`）；将 `mv`/`sed -i` 及 11 类破坏性形式纳入高危并独立单测（`F4-3`）；真配对 `2*trials` RNG 流 + 多随机种子漂移区间（`F4-4`） |
| **EXP-002-R 准入 (`ADM-01..21`)** | **11 `OPEN`**: `ADM-01,02,05,09,10,11,12,16,17,18,21`；**6 `PARTIALLY_RESOLVED`**: `ADM-03,04,06,15,19,20` | `P6-RC-08` | Batch 7 | 全面补齐协议主终点/互斥规则/多重校正/无条件功效、`persistLocked` fail-closed、`X-Request-ID`/`X-Exp-Tag`/单臂步数/并发/超时/授权头、真实行为 Shell Verifier、非空转 V2 正对照检漏、绑定 `HEAD`/文件权限/对话前缀与 DF-6 注入的 V3、隔离 Git 环境、非原地覆盖输出与运行期真实计数器 |
| **Hint / ID-10 专项 (`HINT_PRIVACY_ID10_AUDIT.md`)** | §3.6 `purge.go:502-510` `copyFilter` 漏 `cognitive_hint` (**`PRODUCTION_BLOCKER`**)；§3.1 `HintID` 漏 `Seq`；§3.3 审计缺口；§3.5/3.7/3.8 写路径/压缩恢复/双 epoch 漂移 | `P6-RC-03` | Batch 4 & 8 | 按 Owner §8 改 **Locator-only Hint**（彻底不在提示行落盘历史正文），补 `HintID` 含 `Seq`/`Ordinal`，重写逐信封真实审计，编写临时真实 `session.Store` 集成测试实证 `Locator→Store→Fence→derived_origins→原文` 与 `copyFilter` 缺口，登记 `IDEP-P5-2`；维持生产 `ID-10` = `PRODUCTION_BLOCKER_OPEN` |
| **Core 2.0 兼容性 (`CORE20_COMPATIBILITY.md`)** | 相对 `feat/core-2.0-final-completion@7240e8ee` 的 3 处历史 `ID-09` 冲突（`callback.go`, `loop.go`, `hook_feedback_probe_test.go`） | `P6-RC-09` | Batch 8 & 9 | 零新增共享生产文件改动；在 `14-core-2.0-integration.md` 与 `22` 交接包同时记录对 `feat/core-host-contract-v1@9ccc2007` 与 `feat/core-2.0-final-completion@7240e8ee` 的 `git merge-tree` 验证结果与取 Core 2.0 侧 3 文件的明确解决路径 |

---

## 4. DF-1 至 DF-8 与 Owner Phase 6 裁决（`D-P5-1..6` / `IDEP-P5-1..6`）控制表

| 编号 | 裁决/依赖摘要 | Phase 6 执行定位 | 最终预期状态（本轮上限） |
|---|---|---|---|
| `D-P5-1` | 先修 P1 缺陷再议冻结，不整体冻结 ECA | 全部 12 项 Opus P1 + Astra `OPEN` 按根因分批红→绿修复 | 待 Carbon & Astra 独立审核 |
| `D-P5-2` / Owner §6 | **扩展 Core `AssessCognition`**，弱证据不压强证据，不建第二权威 | Batch 2 增加 `EvidenceRank` 非对称冲突与 Core `AssessCognition` 桥接 | `CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT` |
| `D-P5-3` / Owner §6 | **被 Fence 的来源在有效冲突判定中视为不存在** | Batch 2 将隐私过滤纳入冲突前条件并在独立 Oracle 中同步验证 | `CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT` |
| `D-P5-4` / Owner §8 | **Hint 只传 Locator，不持久化历史正文** | Batch 4 重构 `TypedHintEnvelope` 与 `ResolveHintLocator` 读链路 | 原型 `CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`；生产 `ID-10` 保持 `PRODUCTION_BLOCKER_OPEN` |
| `D-P5-5` / Owner §9 | `Beta-UCB` **不冻结**，L4 仅作研究演进不建第二存储 | Batch 6 补强诊断探针与反例实验，维持 `Beta-UCB` 未冻结 | `NOT_FROZEN`（研究演进） |
| `D-P5-6` / Owner §11 | `EXP-002-R` 维持 `NOT_READY`，零付费调用，先补齐离线准入 | Batch 7 完成单因子协议、唯一预算、fail-closed 代理与真实 V1–V3 | 离线准入包待双审；实验保持 `NOT_READY` |
| `IDEP-P5-1..6` | L1 权威读 API、Hint `ID-10/ID-12` 生产接线与 `copyFilter`、L2 快照事务接口、L3/`NavIndex` 归属、`COG-EXPERIENCE-STEP-DEADLOCK`、`ID-09` 3 冲突合并选择 | Batch 4/6/8 逐项登记于 [`14-core-2.0-integration.md`](14-core-2.0-integration.md) 与 [`19`](19-core-defect-cog-experience-step-deadlock.md) | `REGISTERED_FOR_CORE_2_0_COORDINATION` |

---

## 5. 分批提交实施进度与证据总索引（随各批次提交实时回填）

| 批次 | 目标范围 | 覆盖根因簇 | Commit SHA | 状态 |
|---|---|---|---|---|
| **Batch 1** | 统一 Finding Register 与 67 项响应矩阵 | 全局治理 | *(本提交)* | `COMMITTED` |
| **Batch 2** | L2 形式化语义、非对称 `AssessCognition` 扩展、线性复杂度与独立 Oracle | `P6-RC-01` | *(待提交)* | `PENDING` |
| **Batch 3** | L1 统一 IDF 段落排序、权威伙伴头/序号读与字节会计 | `P6-RC-02` | *(待提交)* | `PENDING` |
| **Batch 4** | Locator-only Typed Hint Channel 与真实 `session.Store` ID-10 验证 | `P6-RC-03` | *(待提交)* | `PENDING` |
| **Batch 5** | L3 Core Grounding、只读命令修复与 DF-3 闭环反馈 | `P6-RC-04`, `P6-RC-05` | *(待提交)* | `PENDING` |
| **Batch 6** | L4 结构化诊断探针、高危策略、真配对 Beta-UCB 与 Deadlock 独立报告 | `P6-RC-06`, `P6-RC-07` | *(待提交)* | `PENDING` |
| **Batch 7** | `EXP-002-R` 协议收敛、唯一预算权威与 fail-closed 离线执行器 | `P6-RC-08` | *(待提交)* | `PENDING` |
| **Batch 8** | `EXP-012` 修订复现实验与架构/Core 2.0/路线图文档全量收敛 | `P6-RC-09`, `P6-RC-10` | *(待提交)* | `PENDING` |
| **Batch 9** | 全量验证记录、台账回填与双独立审核交接包 `22` | 全局交接 | *(待提交)* | `PENDING` |
