# 15 — Research and implementation roadmap

- **Status:** PROPOSED. Date 2026-12-01, revised 2026-12-02 (EXP-003, EXP-005, EXP-006, EXP-008 done; EXP-002 protocol written). Revised after every experiment.
- **Method:** Problem → Theory → Design → Prototype → Experiment → Revision for each module ([13](13-experiment-methodology.md)). Offline mechanism work proceeds without asking; model-in-loop work waits for an approved protocol and budget; production integration waits for a FROZEN decision and the dependencies in [14](14-core-2.0-integration.md).

## 1. Core research questions

| ID | Question | Why it matters | Where answered |
|---|---|---|---|
| RQ1 | Is raw visible history a better evidence base than curated summaries? | Decides what memory *is* in LC | EXP-001 (offline: yes for evidence queries, no for topic queries); EXP-002 (task level) |
| RQ2 | Does a reachable memory change task outcomes, or only retrieval metrics? | Separates mechanism from benefit | EXP-002 |
| RQ3 | Why does the agent not use the memory it has, and does event-triggered retrieval fix that without noise? | TB2 (single-thread): 6.7% `recall` use, 0 Experience calls; B3 needed a prompt change | EXP-002; EXP-003 measured the repeat trigger (too rare to matter); **EXP-008: the error trigger is cheap, and the gates bring precision to the bar on omp** (labeller-dependent on tb2). Use by the model is EXP-002 |
| RQ4 | How should retrieval abstain on large histories? | Raw retrieval without θ is as noisy as today | **EXP-006: not by lexical coverage alone.** The dev-chosen rule left held-out FalseHit 0.193 (tb2) and 0.306 (omp) vs 0.10; coverage is kept as a cost gate, and the result names terms that occur nowhere (LD-10). Open: a signal that separates same-event hits from common-word hits |
| RQ5 | How often does the agent repeat a failing action, and can a deterministic monitor detect it with a low false-alarm rate? | Perseveration is a costly failure class; nothing observes it today | **EXP-003: rarely.** No failed LC TB2 trial reaches three identical failures (0/90); the monitor is not built ([10](10-metacognition.md)) |
| RQ6 | Can a failed check or contradicting result revise dependent notes and claims automatically and exactly? | Stale beliefs persist today | EXP-005 |
| RQ7 | Is LC learning, or replaying verified macros? Can abstracted procedures transfer without over-generalizing? | Experience transfer is unmeasured | EXP-004 |
| RQ8 | How do two problems that look different get recognized as the same? (failure signature vs error class vs task family) | Basis for transfer and for the monitor | EXP-003 for one call: the normalized signature, precision 0.957; error class alone merges different actions. Across tasks: EXP-004 |
| RQ9 | How much working state helps, and where should it sit in the prompt? | Task State cost is paid on every request | EXP-007 |
| RQ10 | What is the cheapest storage for the evidence index that fits the Engine budget? | Production feasibility | **EXP-006:** both arms exact; in-process index recommended (27 MB / 0.8 s at tb2 size, 507 MB / 31 s at 400 MB), table 3× text on disk and above the write bar at 400 MB (D-02) |
| RQ11 | Do validated lessons survive a model change? | Substrate drift (P10) | Later, needs approval |
| RQ12 | Which time base (wall clock, task count, commits) predicts staleness? | Ranking decay and freshness | Not tested in EXP-006 (its protocol narrowed to storage and abstention); the current-value cue rule was nearly idle on real queries, so ID-03 is not triggered. Later model runs |
| RQ13 | Does the agent's own completion claim predict success, compared with the run's external evidence? | False completion is observable end to end and may matter more than perseveration | EXP-009 |

## 2. Experiment registry

| ID | Hypotheses | Level | Data | Model calls | Status | Order |
|---|---|---|---|---|---|---|
| EXP-001 | H-EP-1, H-SEG-1, H-CUE-1, H-SEM-1 | L2 | synth, tb2 (260 DBs), omp (285 sessions) | 0 | **Done**, revised R4 after challenge review ([report](experiments/EXP-001-session-log-retrieval.md)) | — |
| EXP-003 | H-EF-1, H-META-1, H-META-2, H-CLASS, H-NORM | L2 | tb2 (260 DBs), omp sessions | 0 in the replay; blinded labeller (DeepSeek Flash, 161 pairs) | **Done**: H-EF-1 rejected, signature supported ([report](experiments/EXP-003-repeated-failure-monitor.md)) | — |
| EXP-006 | H-ST-1..3 (storage), H-ABS-1 (abstention on a dev/test split), current-value rule, common errors | L1/L2 | tb2, omp, synth seeds | 0 | **Done**: H-ST-2 falsified at 400 MB, H-ABS-1 falsified on both corpora ([report](experiments/EXP-006-evidence-index-storage-and-abstention.md)) | — |
| EXP-005 | H-BR-1a, H-BIND-1/2, H-BR-3 | L1/L2 | Generated support graphs; tb2 and omp notes | 0 in the mechanism; labeller (DeepSeek V4.1 Flash, fresh OMP `task` session per split) for binder and trigger labels | **Done**: recheck supported, binder and `touch` trigger rejected ([report](experiments/EXP-005-evidence-binding-and-propagation.md)) | — |
| EXP-008 | H-ATT-1, H-ATT-2: cost and precision of an error-triggered push (H-GW-1 offline precondition) | L2 | tb2, omp replay on the frozen corpus F1 | 0 in the replay; two labellers (DeepSeek V4.1 Flash, GPT-6.2 Sol; fresh OMP `task` sessions) | **Done**: H-ATT-1 holds on both; H-ATT-2 holds on omp (weak), labeller-dependent on tb2; push arms go to EXP-002 ([report](experiments/EXP-008-error-triggered-push.md)) | — |
| EXP-009 | H-META-SR (RQ13) | L2 | tb2 trials with verifier reward | 0 in the run; labeller sample for the claim rule | To pre-register | 4 |
| EXP-002 | H-E2-1..4 (H-GW-1, RQ2, RQ3) | L3 | Purpose-built continuation tasks, not TB2 ([protocol](experiments/EXP-002-memory-in-the-loop.md)) | Yes | **[SUPERSEDED by EXP-002-R Single Budget Authority `1,300`/`7,500`, `NOT_READY` — see §4 & §9]** *(legacy draft: pilot 24 trials)* | 5 |
| EXP-004 | H-PROC-1, H-SOAR-1, H-CLS-1 | L2 then L3 | Archive mining of repeated task families; then model runs | Later | Planned | 6 |
| EXP-007 | H-WM-1 | L3 | Same task set as EXP-002 | Yes | Planned, needs approval | 7 |

### 2.1 EXP-003 — Repeated-failure monitor, offline (done)

Result in [EXP-003](experiments/EXP-003-repeated-failure-monitor.md) §7 and [10](10-metacognition.md). The falsifier pre-registered here fired: fewer than 5% of failed runs contain a repeat loop (0%). The ladder is not built; the signature is kept for counting and locating failures, as negative evidence in learning (EXP-004) and as failure identity in belief revision (EXP-005). Error pushes are de-duplicated by class, not signature (EXP-008). Re-run with copied calls left out corpus-wide (T6), no decision changed.

### 2.2 EXP-006 — Retrieval follow-up, offline (done)

Result in [EXP-006](experiments/EXP-006-evidence-index-storage-and-abstention.md) §7 and [05](05-memory-architecture.md) §5.4, §7. Storage arms rank identically; the choice is resource-based and favours the in-process index (D-02). No coverage rule reached 0.10 false hits on held-out no-answer queries; coverage is a cost gate and never licenses a push. Narrowed from the plan here: command units were answered by EXP-001 R4 (message units win on commands); the time base (RQ12) was not tested.

### 2.3 EXP-005 — Belief propagation, offline (done)

Result in [EXP-005](experiments/EXP-005-evidence-binding-and-propagation.md) §7 and [09](09-belief-revision.md). Read-time recheck matches an independent oracle; support cannot be inferred lexically with the required precision, and a later call on a note's basis is not a revision signal (LD-11, ID-08).

### 2.4 EXP-008 — Error-triggered push, offline (done)

Result in [EXP-008](experiments/EXP-008-error-triggered-push.md) §8.2 and [06](06-attention-architecture.md) §8. The first test run was superseded: copied omp sessions (T1) and a labeller that answered by the note's format (T2). The deciding run used the frozen corpus F1 and two labellers. Push arms A3l and A3t enter EXP-002. Not decided here: whether to wait for a second failure, and a cross-session limit per precedent (D7). Both need new data.

## 3. Tracks and documents

| Track | Document | Current status | Next step |
|---|---|---|---|
| Theory | [01](01-theoretical-foundations.md) | RESEARCHING (graded) | H-EF-1 result recorded; H-META-SR moved to EXP-009; revise grades after EXP-002 |
| Audit | [02](02-current-architecture-audit.md) | Snapshot of `d0e631d` | Re-audit only changed modules |
| External | [03](03-reference-research.md) | Done for this round | Verify `[UNVERIFIED]` items when cited by a decision |
| Architecture | [04](04-target-architecture.md) | HYPOTHESIS | Update after each experiment |
| Memory | [05](05-memory-architecture.md) | Evidence lane PROTOTYPED / supported offline; abstention gate rejected as reliability signal; storage measured (D-02) | EXP-002 (task level); a same-event signal for abstention |
| Attention | [06](06-attention-architecture.md) | Error-triggered push PROTOTYPED; cost holds, precision weak (omp) and labeller-dependent (tb2) (EXP-008) | EXP-002 push arms (task effect, uptake) |
| Reasoning | 07 (to write) | — | Fact / observation / hypothesis / decision taxonomy over existing claims |
| Learning | 08 (to write) | Audit only | EXP-004 design; answer RQ7/RQ8 |
| Belief revision | [09](09-belief-revision.md) | Recheck EXPERIMENTALLY_SUPPORTED as an algorithm; inferred support and `touch` trigger REJECTED (EXP-005) | Cheap, Git-free citing (ID-08); H-BR-1b needs a model in the loop |
| Metacognition | [10](10-metacognition.md) | Grounding kept; repeat notice REJECTED; signature PROTOTYPED | EXP-009 (false completion) |
| Executable memory | 11 (to write) | Tiers in 04 §4.3 | Rewrite its trigger set without the repeat ladder; Horon comparison in 03 §2 |
| Governance | 12 (to write) | Principles in 00 | Consolidate authority rules |
| Method | [13](13-experiment-methodology.md) | PROPOSED | — |
| Integration | [14](14-core-2.0-integration.md) | PROPOSED | Update when HP-P1 merges |

Documents 06–12 are written when their first experiment has a result, not before; this keeps them from being speculative designs.

## 4. EXP-002-R protocol (supersedes earlier EXP-002 drafts; fixes `P5-LOOP-09`)

> **Phase 6 Single Budget Authority Update (2026-12-03):** The legacy Phase 3/4 `EXP-002` draft (24 trials, `≤ 720` requests, `$6.3`) and Phase 5 branch-only numbers (`900` / `4,500`) are **SUPERSEDED**. The sole authoritative protocol and unified budget live in [`EXP-002-R-cognitive-control-and-learning.md`](experiments/EXP-002-R-cognitive-control-and-learning.md) and [`BudgetConfig.Validate()`](../../internal/cogevo/cmd/exp002r-runner/main.go):
> - **Stage 1 Engineering Pilot (feasibility only, NOT powered for significance):** `20` forks + `5` forkless (`250` prefork) + `20×3×15` (`900` branch) + `5×2×15` (`150` bounded upstream recovery reserve) = **`1,300` MaxRequests** (`MaxConcurrency <= 2`, `TrialTimeoutSec = 900`, `AllowPaidNetwork = false`).
> - **Stage 2 Powered Full Study (`N = 120` forks, `83.34%` unconditional two-sided $\alpha=0.05$ power):** `120` forks + `30` forkless (`1,500` prefork) + `120×3×15` (`5,400` branch) + `20×2×15` (`600` recovery reserve) = **`7,500` MaxRequests**.
> - **Current Status:** Strictly **`NOT_READY`** (G1–G4 open; zero paid model calls authorized).

## 5. Milestones

| M | Content | Exit evidence | Gate |
|---|---|---|---|
| M1 (this delivery) | Theory and audit, reference research, target architecture v0, memory architecture v0, EXP-001 prototype and offline results, methodology, integration analysis | Documents + `internal/cogevo` tests green + EXP-001 reproducible | Owner review of the decision package |
| M2 | EXP-003, EXP-005, EXP-006, EXP-008 offline (done); EXP-009 offline (to pre-register); documents 06, 09, 10 (written) | Reports with raw aggregates | None (offline) |
| M3 | EXP-002 pilot, then full | Approved protocol; usage ledger | **Owner approval and budget** |
| M4 | Production proposals: ID-01, ID-02, ID-05 | FROZEN decisions; Core 2.0 coordination | Owner + Core 2.0 owner |
| M5 | Learning track: EXP-004, documents 08, 11 | Transfer results | Approval for model runs |

---

## 6. Phase 4 ECA 整合修订、模块处置清单与 Phase 5 路线图（2026-12-02，历史快照；预算数字 `720`/`721st` 已被 §4 & §9 唯一权威 `1,300`/`7,500` 废止）

### 6.1 Phase 4 新增实验与文档映射

| 编号 / 文档 | 类型 | 内容摘要 | 当前状态 |
|---|---|---|---|
| **`EXP-010`** | 离线算法 / 消融 / 反例套件（L1 + 回顾 L2） | 覆盖 L1 居中 4 KiB 截断修复、L2 四算法含隐私正交对比、L3 六臂与四轴软完成接地、§8 四通道不变量与 KV-Cache 成本悖论、L4 迁移/探针/契约与辛普森悖论混淆（零付费调用，耗时 `6.72 s`） | **已完成**（[`EXP-010`](experiments/EXP-010-eca-l1-l4-offline-validation.md)，[`exp010-results.json`](experiments/EXP-010/results/exp010-results.json)） |
| **`EXP-002-R`** | 在线模型因果验证协议（L3：M1 单会话控制 + M2 跨会话学习） | *[Phase 4 历史快照；旧 `721st blocked` 预算已被 §4 & §9 唯一预算权威 `1,300` 试点 / `7,500` 正式研究废止]* 取代旧 `EXP-002` 试点计划 | **`NOT_READY`**（见最新 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md)） |
| **`07` / `08` / `11`** | Phase 4 核心设计文档 | [`07-learning-architecture.md`](07-learning-architecture.md)（L4 Diagnostic-Repair Schema）、[`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md)（类型化认知提示通道）、[`11-dual-review-response-ledger.md`](11-dual-review-response-ledger.md)（双审查统一响应台账） | **`PROPOSED_PHASE4_CANDIDATE`** |

### 6.2 现有七领域模块处置矩阵（保留 / 简化 / 替换 / 暂缓）

> 详细能力映射见 [`04-target-architecture.md`](04-target-architecture.md) §4。本表汇总对既有 Cognitive Core 生产代码与研究原型的处置建议（Phase 4 尚未实施任何生产删除或重构）：

| 处置类别 | 具体模块 / 能力 | 理由与触发边界 |
|---|---|---|
| **保留（Keep）** | `Session Store`（唯一原始权威）、ADR-0018/0023 隐私围栏与物理删除、外部验证检查与 `verify/claims` 模型零结算权威、`knowledge.Experience` 与 `Assertion` 存储契约、`ID-09` Workflow 观察点修复、L1 `threadctx.Recall` 策划通道 | 已经过实证与源码审计验证的核心底座，符合“一个循环、一套权威” |
| **简化（Simplify）** | `contextAttention` 静态梯度、`assess_cognition` 主动工具、L3 触发规则（以三分病因 + 预算硬界替代无校准权重和）、L1 按需内存索引（不引入持久化倒排表迁移） | 避免无实证收益的工程复杂度与写路径开销（`D-02`, `D-06`） |
| **替换（Replace — 需 `EXP-002-R` + Owner 批准后落地）** | `legacy_hook_append` 文本拼接 → **`uncached_tail_typed_hint`（备选 `immutable_typed_side_notice`）**（`ID-11/12`）；扁平合取 `belief.Recheck` → **`EvalBoundedDNFWithPrivacy`**（`ID-13`）；精确参数哈希回放宏 → **参数化 `DiagnosticRepairSchema`（复用 `ExperienceProposal`）**（`ID-14`）；4 KiB 头部盲截断 → **居中窗口读取** | 旧机制已在 `EXP-010` 复现明确结构缺陷（`ReceiptNotes` 破坏、`0%` 隐私/多源/路径迁移率、`0%` 尾部针保留率） |
| **暂缓（Defer）** | ADR-0023 持久化 postings 表（`D-03`）、Governor 价值函数与 LLM Curator 删除（`D-06` 仅停止投入暂不删）、全局跨语种 Embedding 主检索器（`LD-03`）、任何未经授权的强制完成硬门禁、旧 `EXP-002` 直接开跑（维持 **`NOT_READY`**） | 缺乏任务级正向收益证据或需等待 Core 2.0 后续阶段协调 |

### 6.3 Phase 4 → Phase 5 阶段演进门禁

| 阶段 | 目标 | 准出证据 | 硬门禁 |
|---|---|---|---|
| **M4-Freeze（本次交付）** | 冻结 `research/cognitive-eca` 候选分支与完整离线证据包，提交 **Opus 5.5 xhigh** 与 **Astra 6.1** 独立双审 | 全部设计文档 11 要素齐全、`go test -race ./internal/cogevo/...` 全绿、`EXP-010` 可复现、`merge-tree` 零冲突、零付费调用 | 不合并、不推送、不启用生产 |
| **M5-PreFlight（历史快照）** | *[旧 `721st` 预算表述已由 §4 & §9 `1,300`/`7,500` 唯一权威废止]* 按双审意见修订；实现 `EXP-002-R` 离线任务种子、脚本化 Dry-Run 与本地代理硬请求上限自测 | 离线 V1–V3 全过、本地代理硬闸门回环测试通过、`EXP-009` 报告归档 | 零付费调用；`EXP-002-R` 维持 `NOT_READY` |
| **M5-Online（Owner 明确审批后）** | 依次执行 `EXP-002-R` M1（单会话六臂控制与缓存实测）→ 试点报告 → Owner 放行 M2（跨会话 L4 学习与反例对照） | 真实请求级计量账本、Sub2API 实际计费对账、因果任务胜率与缓存命中率报告 | **必须 Owner 逐阶段明确授权**；严禁触碰正式 TB2 |
| **M6-Core2.0（仅对实证获胜机制）** | 仅将 `EXP-002-R` 证明正净收益的最小能力经 `ID-01..ID-15` 与 `IDEP-P5-1..6` 分步合入 Core 2.0 | FROZEN 决策包 + Core 2.0 负责人联合评审 | 零 Host Contract v1 破坏、零未经批准的 Schema 迁移 |

---

## 7. Phase 5 设计收敛结果与下一阶段演进门禁（2026-12-02，历史快照；预算与门禁已被 §8 与 `EXP-002-R` Phase 6 替代）

### 7.1 Phase 5 新增与修订工件

| 工件 | 类型 | 摘要 | 当前状态 |
|---|---|---|---|
| [`17-phase5-unified-finding-register.md`](17-phase5-unified-finding-register.md) | 统一缺陷台账 | 归并 Astra `CE-01..18` + `P4-01..15` + Opus `OPUS-ECA-01..40` + `DF-1..DF-8` 为 22 项去重根因 `URC-01..22` | 历史快照（由 [`21`](21-phase6-unified-finding-register.md) 接续） |
| [`18-opus-patch-absorption-ledger.md`](18-opus-patch-absorption-ledger.md) | 补丁吸收台账 | 精确记录 Opus 审查分支已验证修复的逐提交吸收、拒绝项及 `OPUS-ECA-40` `timeout_sec`/`mode` 补强 | 历史快照 |
| [`19-core-defect-cog-experience-step-deadlock.md`](19-core-defect-cog-experience-step-deadlock.md) | Core 独立缺陷移交 | 源码级复核生产 `MaxExperienceSteps=16` vs `apply<=8` 与 `ArgsDigest` 死锁及修复选项 A1/A2（Phase 6 已补全三处源码位点与真实 Store 规范测试） | 独立移交 Core（`IDEP-P5-5`），未改动生产 Core |
| [`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) + [`exp011-results.json`](experiments/EXP-011/results/exp011-results.json) | Phase 5 收敛实验套件 | 全母体 7 阶段 L1、L2 4,096 穷举 + 10,000 随机独立 Stable Oracle + 真 SQLite WAL MVCC、L3 四群体聚类 Bootstrap、DF-6 等条件/扰动双表、L4 九阶段与 Beta-UCB 三大失效模式 | 历史冻结未改（由 [`EXP-012`](experiments/EXP-012-phase6-remediation-validation.md) 修订复验） |
| `internal/cogevo/cmd/exp002r-runner/` + [`offline-dry-run.json`](experiments/EXP-002-R/offline-dry-run.json) | `DF-8` 离线配对分叉执行器（Phase 5 快照） | 历史分支预算快照（`900`/`4,500`，**已被 Phase 6 唯一预算权威 `1,300`/`7,500` 及 `offline-dry-run-phase6.json` 取代**） | 历史冻结未改；**`EXP-002-R` 保持 `NOT_READY`** |

### 7.2 Phase 5 → Phase 6 历史门禁记录（已由 Phase 5 双审触发进入 Phase 6）

| 阶段 | 目标 | 准出证据 | 硬门禁 |
|---|---|---|---|
| **M5-Freeze（历史）** | 冻结 Phase 5 收敛候选 Commit & Tree（`53eb5a08`），提交 Opus 5.5 xhigh 与 Astra 6.1 并行独立复验 | 已完成双审并产出 Opus 67 项 + Astra 95 项矩阵 | 未合并、未推送 |
| **M5.5-DualReverify（历史）** | 双审形成缺陷清单，转入 Phase 6 由 Neon 统一实施修复 | 见 [`21-phase6-unified-finding-register.md`](21-phase6-unified-finding-register.md) | 见 §8 |

---

## 8. Phase 6 双审缺陷修复里程碑（2026-12-03，历史快照，输入 `47963622`）

- **统一台账**：[`21-phase6-unified-finding-register.md`](21-phase6-unified-finding-register.md) 与交接 [`22-phase6-neon-freeze-handoff.md`](22-phase6-neon-freeze-handoff.md)（已完成 Astra Phase 6 独立复验，触发进入 Phase 7 修复）。

---

## 9. Phase 7 Astra Phase 6 审计缺陷修复与冻结里程碑（2026-12-03，当前唯一活跃权威）

- **统一台账**：[`23-phase7-astra-audit-remediation-register.md`](23-phase7-astra-audit-remediation-register.md)（全量接收 Astra Phase 6 10 份报告 + 226 项矩阵 + 44 项新/残余编号，分 6 批红→绿修复，绝不自闭）。
- **离线修订验证**：[`EXP-012`](experiments/EXP-012-phase6-remediation-validation.md) §6 修订产物 [`exp012-revised-phase7.json`](experiments/EXP-012/results/exp012-revised-phase7.json) 与 [`EXP-002-R/offline-dry-run-phase7.json`](experiments/EXP-002-R/offline-dry-run-phase7.json)（100% 保留 `EXP-010/results/`、`EXP-011/results/`、`exp012-results.json`、`offline-dry-run.json` 与 `offline-dry-run-phase6.json` 只读未改）。
- **唯一活跃预算权威**：`EXP-002-R` Stage 1 工程试点 **`1,300`**（`250` pre-fork + `900` branch + `150` recovery reserve），Stage 2 正式实验（`N=120` forks，无条件功效 `83.34% >= 80%`）**`7,500`**（`1,500` pre-fork + `5,400` branch + `600` recovery reserve），由 [`BudgetConfig.Validate()`](../../internal/cogevo/cmd/exp002r-runner/main.go) 唯一校验，并已补齐单次恢复 15 步跨重启硬限、名义步数界校验与 `:018080`/`DialContext` 防护。
- **下阶段唯一门禁**：交付冻结交接包 [`24-phase7-freeze-handoff.md`](24-phase7-freeze-handoff.md) 给 **Gemini Carbon** 与 **Astra 6.1** 独立复核；`EXP-002-R` 严格维持 **`NOT_READY`**，生产 `ID-10` 维持 **`PRODUCTION_BLOCKER_OPEN`**，`COG-EXPERIENCE-STEP-DEADLOCK` 维持 **`OPEN`**，`Beta-UCB` & `DiagnosticRepairSchema` 维持 **`NOT_FROZEN`**，生产集成严格 **`BLOCKED`**。

