# 04 — ECA 统一目标认知架构（Epistemic Control Architecture）

- **状态**：`PROPOSED_PHASE5_CONVERGENCE`（Phase 5 设计收敛版，遵循 Owner 10 项架构冻结原则与 `DF-1..DF-8` 边界；交由 Opus 5.5 xhigh 与 Astra 6.1 并行独立复验）
- **继承基线**：Core `main@d0e631d`、Opus 原研究 `ae33f58`、Phase 4 冻结快照 `76845f9f`、Opus 40 项审核（`24f0c4af`）与 Astra 15 项新增审计
- **Owner 裁决冻结边界（Phase 5 §3）**：
  - **已冻结架构原则（10 项）**：(1) L1 Episodic Evidence；(2) L2 Epistemic State；(3) L3 Metacognitive Control；(4) L4 Adaptive Learning；(5) Framework 与 LLM 职责分工；(6) Session Store 唯一原始历史权威；(7) 逻辑支持与隐私撤销严格隔离；(8) 认知提示与原始执行证据严格隔离；(9) 认知记忆不能自行升级为强制权限；(10) 新认知干预默认属于软辅助。
  - **明确不冻结（持续研究与待复验项）**：L2 具体冲突算法参数（待独立 Oracle 与双审通过）、L3 注意力门控与收益估计器（`DF-4`）、L4 学习模板/选择算法（`DF-7`）、`EXP-002-R` 在线准入（保持 **`NOT_READY`**）及任何生产集成（保持 **`BLOCKED`**）。
- **核心原则**：**不另建平行 Cognitive Framework**；所有能力映射到既有 `runtime` / `internal/session` / `internal/knowledge` / `internal/taskstate` / `internal/verify` 底座，先在 `internal/cogevo/eca/` 研究工作区验证，生产接线全部走显式 Integration Dependency（`14-core-2.0-integration.md`）。

---

## 0. Phase 5 最小四边认知闭环收敛（DF-3，回应 `OPUS-ECA-27`）

Phase 4 冻结快照被 Opus `OPUS-ECA-27` 准确指出“四层在原型中尚无直接数据连线”。Phase 5 遵循 **DF-3** 与收敛原则，**仅接通以下四条最小可观测数据边**（实现于 `internal/cogevo/eca/loop_min.go`），其余非必要耦合一律不建：
1. **边 1（L1 → L3）**：L3 的先例候选直接由 L1 `NavIndex.Navigate` 产出的授权 `LocatedEvidence`（带伙伴调用头）提供，不再由测试 harness 另起炉灶拼接；
2. **边 2（L3 → DF-6 通道）**：L3 决策结果经 DF-6 默认**只追加类型化认知提示消息（`OriginCognitiveHint`）**封装，携带完整 `SourceSessionIDs`、`FenceEpoch`、`EmittedAtStep` 与唯一 `HintID`；
3. **边 3（执行流 → L4 情节闭合）**：L4 对比情节统一由 `attention.Resolve` 严格后继批次三元组（`失败 → 成功变更 → 同工具成功验证`）闭合，彻底摒弃宽松的“最后变更 + 任意验证”规则（`OPUS-ECA-14`）；
4. **边 4（L4 → L1/L2 回流）**：情节闭合后输出供模型审阅的结构化先例记录（兼容既有 Notes / `ExperienceProposal` 存储），并将运行期验证反例显式回写为 L2 极性相反、带观测定位符的条目，使后续 L1 检索与 L2 读时重验自然形成最小闭环。

> **诚实声明**：上述 4 条边在离线回放中构成可验证的最小数据闭环，但**绝不宣称已证明在线模型任务收益**；在线因果效用必须等待经 Owner 批准的配对分叉 `EXP-002-R`（`DF-8`）测量。

---

## 1. 理论基础（Theoretical Foundation）

ECA 将 LumenCortex 认知架构从两种极端中解放出来：（1）LC `d0e631d` 的**认识论控制倒置**（把后台记忆维护暴露为 6 个需模型自调的死锁工具）；（2）Opus `ae33f58` 的**检索中心还原论**（把认知简化为原始日志 BM25 + 首次报错文本拼接）。

ECA 建立在四项规范性计算理论（Normative Computational Theories）与 Core 既有安全契约的汇合点上（完整分级裁决见 `01-theoretical-foundations.md`）：
1. **信息价值与有限理性元推理（Howard 1966; Simon 1955; Russell & Wefald 1991; Horvitz 1999）**：认知干预消耗前缀缓存、Token 预算与模型注意力，仅当净边际决策效用大于保持静默时才应介入；
2. **预测加工与主动推理（Rao & Ballard 1999; Friston 2010; Zacks 2007）**：以可观察预测误差（报错、验证失败、状态漂移）界定学习与监控边界，明确区分降熵的**认识论探针（Epistemic Probe）**与改变外部状态的**务实修改（Pragmatic Mutation）**；
3. **有根析取理由维护与基底收缩（Doyle 1979 JTMS; Hansson 1994）**：以读取时有界 DNF 重验统一单源前提合取与多源独立印证，并与 `ADR-0018/0023` 合取隐私围栏严格解耦；
4. **解释基泛化、结构映射与反事实因果选择（Mitchell et al. 1986; Gentner 1983; Pearl 2009; Lattimore & Szepesvári 2020）**：从“僵局 $\to$ 探针 $\to$ 修复 $\to$ 验证通过”对比窗口提取参数化诊断策略，并区分观测胜率与干预因果收益。

---

## 2. 真实问题（Real Problem）

综合双审查复核与 `EXP-010` 实测，LC 当前面临四类具体的、可测量的工程与认知缺口：
1. **L1 定位与可见性断裂（`CE-03`）**：检索在 64 KiB 单元全文上匹配成功，但真实 `read_thread` 截断为 4 KiB 头部视图，实测 TB2 长工具输出尾段关键线索保留率为 **`0/403 (0.0%)`**；并行多调用共用 `session#seq` 定位符产生碰撞；
2. **L2 逻辑支撑与隐私传播失配（`CE-09` + Phase 4 §6）**：扁平合取 `belief.Recheck` 在多源规则局部文件漂移时假失效 **`100%`**、且把空支撑/孤儿观察误判为 `Applicable`；而未拆分隐私格的纯 DNF 又会违反 `ADR-0018/0023` 隐私撤销传播义务；
3. **L3 无信息价值推送与静默虚假完成（`EXP-008` / `CE-11` / `C-EXP-2`）**：无病因门控推送在 TB2 上将 `115/155 (74.2%)`（全集）/`53/62 (85.5%)`（test）推送打在自诊断契约报错上（`note_write` 228/400 失败），拼进 `ToolResult.Content` 既击穿 `ReceiptNotes` KV-Cache 又触发 `ID-10`（P0 隐私阻塞）；同时 `35/93 (37.6%)` 的 TB2 失败会话属于未解领域错误下正常退出的静默虚假完成；
4. **L4 过程宏死锁与不可迁移（§9–§10）**：LC `Experience` 提取上限 16 步而应用上限 8 步（9–16 步数学死锁）、要求盲猜 SHA-256 参数摘要（路径微变迁移率 **`0.0%`**）、且任一探索报错即拒验正向经验。

---

## 3. 形式化定义（Formal Definition）

### 3.1 四层一闭环认知模型与九阶段状态转移

```mermaid
flowchart LR
    OBS["1. Observation\n(ToolResult + Exit + Checks)"] --> EV["2. Evidence (L1)\n(Immutable Store + 3-Tier Nav)"]
    EV --> ES["3. Epistemic State (L2)\n(Task State + Bounded RecheckDNF\n+ Conjunctive Privacy Gate)"]
    ES --> ATT["4. Attention (L3)\n(Etiology + NEVI Proxy\n+ Typed Uncached-Tail Hint)"]
    ATT --> DEC["5. Decision (LLM)\n(Open-Ended Reasoning\n& Semantic Judgment)"]
    DEC --> ACT["6. Action\n(Read-Only Probe | Mutation | Finish)"]
    ACT --> VER["7. Verification\n(Approved Closed Episodes\n+ Soft Completion Grounding)"]
    VER --> LRN["8. Learning (L4)\n(Contrastive Window ->\nDiagnostic-Repair Schema)"]
    LRN --> REV["9. Revision (L2+L4)\n(Counterexample AvoidWhen\n+ Interventional Posterior)"]
    REV --> ES
    VER --> OBS
```

运行步 $t$ 的 ECA 认知状态定义为五元组：
$$\Sigma_t = \langle W_t,\; \mathcal{I}_t^{(e)},\; \mathcal{G}_t,\; \mathcal{M}_t,\; \mathcal{D}_t \rangle$$
- $W_t$：权威工作记忆 `Task State`（$\le 10\text{KiB}$，纯 Go Git-Blob 兼容文件指纹 + `session#seq` 观测锚点）；
- $\mathcal{I}_t^{(e)}$：L1 不可变代际内存导航索引（绑定当前 `FenceEpoch` $e$ 与 Engine 内存硬上限，Session Store 保持唯一历史与读授权权威）；
- $\mathcal{G}_t = (V, \mathcal{J}, \mathcal{P})$：L2 有界 DNF 信念图（含逻辑支撑集 $\mathcal{J}$ 与正交合取隐私血缘 $\mathcal{P}$）；
- $\mathcal{M}_t$：L3 可观察元认知轨迹态（错误病因、持久度计数、验证状态与四维完成接地评估，零隐藏 CoT 依赖）；
- $\mathcal{D}_t$：L4 复用 `knowledge.Experience` 存储契约的 `DiagnosticRepairSchema` 集合与分账后验（严格分离观测计数与干预计数）。

### 3.2 Framework 与 LLM 的严格认知分工边界

> **防越界硬原则（§4）**：Framework 绝不试图用规则系统替代 LLM 的通用开放推理与语义判断。

| 认知职责维度 | **Framework（确定性算法独占）** | **LLM（开放语义推理独占）** |
|---|---|---|
| **事实与溯源** | 不可变日志、请求信封、`ExactLocator`、来源围栏、隐私擦除 | 理解业务需求与长上下文语义 |
| **信念核验** | 按需 `RecheckDNF`、文件字节哈希、闭环检查指纹、对称冲突标注 | 提出新假设、解释矛盾背后的设计原因 |
| **注意力与提示** | 病因分类、预算封顶、类型化通道与来源边登记、缓存边界保护 | 判断收到的只读提示是否适用、决定是否调用 `read_thread` 深挖 |
| **执行与学习** | 强制工具权限/审批/沙箱、从对比窗口抽取结构模板、不可变记录反例 | 设计最小复现探针、实例化参数化修复、综合权衡重构方案 |

---

## 4. 核心算法与四层职责（Core Algorithms & Four Layers）

| ECA 层级 | 核心职责与详细设计文档 | 核心原型实现 | 核心算法 |
|---|---|---|---|
| **L1 Episodic Evidence** | 不可变历史权威 + 三级认知导航（诊断线索→线程概览→居中窗口原文） + 原子代际切换（[05-memory-architecture.md](05-memory-architecture.md)） | `internal/cogevo/eca/l1_navigator.go` | `Navigate`（`Query→Locate→Authorize→Read→Interpret→Verify`）、`ProjectBoundedRead`（居中 4 KiB 窗）、`ExcessInfo`、`GitBlobSHA1` |
| **L2 Epistemic State** | 有界 DNF 多源支撑重验 + 严格合取隐私围栏 + 存在性检验 + 对称冲突检测（[09-belief-revision.md](09-belief-revision.md)） | `internal/cogevo/eca/l2_epistemic.go` | `EvalBoundedDNFWithPrivacy`（4-Pass 有根不动点 + 隐私合取传播） |
| **L3 Metacognitive Control** | 病因过滤 + 6 臂统一对照框架 + NEVI 代理门控 + 四维软完成接地（[06-attention-architecture.md](06-attention-architecture.md)、[10-metacognition.md](10-metacognition.md)） | `internal/cogevo/eca/l3_metacog.go` | `ClassifyEtiology`、`L3SessionTracker.Decide`、`AssessCompletionGrounding` |
| **Typed Hint Channel** | 隔离于 `ToolResult.Content` 的非缓存尾部类型化认知提示通道，闭合 `ID-10` 与 `ReceiptNotes`（[08-typed-cognitive-hint-channel.md](08-typed-cognitive-hint-channel.md)） | `internal/cogevo/eca/hint_channel.go` | `BuildTypedHintEnvelope`、`AuditChannelInvariants`、`SimulateChannelEconomics` |
| **L4 Adaptive Learning** | `Episode→Hypothesis→Probe→Repair→Verification→Feedback→Revision` 闭环，复用 `Experience` 契约（[07-learning-architecture.md](07-learning-architecture.md)） | `internal/cogevo/eca/l4_learning.go` | `ExtractContrastiveEpisode`、`SynthesizeSchema`、`ToExperienceProposal`、`ApplyInterventionalFeedback`、`Beta-UCB` |

---

## 5. 现有 Cognitive 七领域与 ECA 四层的精确能力映射及模块处置（§13.6 & §13.7）

### 5.1 七领域 ↔ ECA 映射表

| 原 LC 7-Domain / 现有子系统 | 对应 ECA 层 | 处置结论 | 精确工程依据与迁移边界 |
|---|---|---|---|
| **Working Memory (`internal/taskstate`, `ContextEpoch`, `ReceiptNotes`)** | **L2** | **保留并增强（KEEP + IMPROVE）** | 10 KiB 有界块与 `ContextEpoch` 极扎实；通过 `ID-08` 补纯 Go `GitBlobSHA1` 与 `session#seq` 引用、扩容笔记上限，并通过类型化提示通道消除对 `ReceiptNotes` 的 JSON 破坏。 |
| **Episodic Recall (`internal/threadctx`, `runtime/threads.go`, `transcript.go`)** | **L1** | **保留并扩展为三级导航（EXTEND）** | 保留现有线程概览作为 Tier 2；新增有界内存原文证据索引（Tier 3，居中 4 KiB 读页）与诊断线索头（Tier 1）；不废除 Session Store 唯一权威。 |
| **Semantic Candidates (`cognition_candidates`, `MaintainCognition`, `read_knowledge`)** | **L2** | **简化收口（SIMPLIFY）** | 与原生图双脑分裂，统一接入 `RecheckDNF` 读取重验契约；取消无验证自由文本晋升。 |
| **Native Graph & Assessment (`cognition_nodes`, `assess_cognition`)** | **L2** | **暂停加码、按 `D-06` 保留不删（DEFER）** | CLI/普通运行无写入源且恒返 0 条；保留底层表结构不破兼容，暂停投入，待 L2 `RecheckDNF` 经 `EXP-002-R` 验证后统一演进。 |
| **Procedural Experience (`internal/knowledge/experience.go`, `runtime/experience*.go`)** | **L4** | **复用存储与断言契约、替换执行语义（REPLACE SEMANTICS / REUSE STORE）** | 保留 `knowledge.ExperienceProposal`、`Assertion`、`Origin`、`Uses` 安全边界，废除 9–16 步死锁的 SHA-256 精确回调重放，以 `Diagnostic-Repair Schema` 适配写入（`ToExperienceProposal()`）。 |
| **Attention (`contextAttention`, `LocatorCatalog`, Opus `T1`)** | **L3 + Hint Channel** | **替换（REPLACE）** | `LocatorCatalog` 从未接线，Opus `T1` 缺病因门控且违背 `ID-10`；统一由 L3 6 臂控制器 + 非缓存尾部类型化通道承接。 |
| **Governance (`GovernorAnalyzer`, `LLMGovernorCurator`, `GovernorApply`)** | **L4 / Core Policy** | **按 `D-06` 暂停废弃评分公式，权限保留给 Core（DEFER / KEEP POLICY）** | 停止维护 0.19 恒零权重与自拒 `Epoch` 计划；硬安全边界（`D-07`）永久归宿主 `Workflow / Approval / Sandbox / ADR-0017/0018` 独占。 |

---

## 6. 状态与数据结构（State & Data Structures）

完整 Go 结构体定义见 `internal/cogevo/eca/{l1_navigator,l2_epistemic,l3_metacog,hint_channel,l4_learning}.go`：
- L1：`NavIndex`（`atomic.Pointer[indexGeneration]`）、`NavConfig`、`LocatedEvidence`、`DiagnosticCueEntry`；
- L2：`EpistemicGraph`、`EpistemicItem`、`EpistemicVerdict{Logical, Privacy, Usable}`；
- L3：`L3SessionTracker`、`ControlArm`（6 臂枚举）、`InterventionDecision`、`CompletionGroundingAssessment`；
- Channel：`CognitiveHintEnvelope{HintID, Origin, Kind, TargetCallID, SourceSessionIDs, FenceEpoch, LineageComplete, Body, TTLSteps}`；
- L4：`DiagnosticRepairSchema`、`StructuralSignature`、`DisambiguatingProbe`、`ParameterizedRepair`、`VerificationObligation`、`CounterexampleRecord`、`BanditPosterior`。

---

## 7. 安全不变量（Safety Invariants）

1. **INV-1（权威非升级，对齐 `D-07`）**：任何 ECA 层数据结构（提示、先例、诊断模式、后验分数）永远无法创建、放宽或覆盖 `Hard Policy`（工具白名单、审批上限、沙箱、Workflow 状态、受批检查）。
2. **INV-2（Session Store 唯一原始权威）**：所有衍生内存索引与诊断线索都是可丢弃重建的从属视图；展示前必须经实时授权与围栏核查。
3. **INV-3（逻辑支持与隐私传播严格正交，§6）**：`RecheckDNF` 的析取仅用于逻辑新鲜度；隐私撤销/删除（`source_fences` / `PurgeSession`）严格执行**合取传播**，任一贡献源受围栏即全量拦截。
4. **INV-4（`ID-10` 来源边完备与原始载荷零污染，§8）**：认知提示严禁修改 `ToolResult.Content`；跨会话提示必须携带完整 `SourceSessionIDs` 并标记 `OriginCognitiveHint`，禁止被回灌索引为原始事实。
5. **INV-5（软干预默认与无自动高风险执行/删除，§7 & §9）**：L3 完成接地默认仅发软提示（`BlocksCompletion=false`）；L4 低效用模式仅标 `SchemaLowUtilityAdvisory` 不自动删除，高风险修复强制 `RequiresHostGate=true`。

---

## 8. 计算成本（Computational Cost）

- **L1 内存与检索**：有界于 `NavConfig.MaxMemoryBytes`（默认 128 MiB），超限优雅降级；单次 `Navigate` 为毫秒级，原子指针读零锁竞争；
- **L2 重验**：有界 DNF（`MaxClauses=8, MaxClauseWidth=6`）使最坏单节点子句数常数封顶，千节点重验约亚毫秒级（`~0.26 ms`）；
- **L3 与提示通道**：单步观测 $O(1)$；`ChannelUncachedTailTypedHint` 在 40 轮 / 200 轮轨迹上保持 **`0` 次 KV-Cache 前缀失效**，单会话 3 次提示净增量成本仅 **`+$0.000144`**（相比 `ChannelLegacyHookAppend` 在 200 轮上的 `+$0.5631` 节省 **3,900×**）。

---

## 9. 可证伪假设（Falsifiable Hypotheses）

1. **H-ECA-L1**：居中 4 KiB 投影在真实长输出上使定位命中后的实际可读保留率显著高于头部 4 KiB 截断（离线 `EXP-010` Part 1 验证）。
2. **H-ECA-L2**：`EvalBoundedDNFWithPrivacy` 在全部 8 类逻辑与隐私反例场景下严格击败扁平合取、无隐私 DNF 与简单计数器（离线 `EXP-010` Part 2 验证；**仅证算法正确性，不证生产效益**）。
3. **H-ECA-CH**：非缓存尾部类型化通道同时满足 6 项 §8 安全不变量且在真实前缀缓存计费模型下严格便宜于中段 TTL 删除与旧 hook 拼接（离线 `EXP-010` Part 4 验证）。
4. **H-ECA-ONLINE（核心终极证伪门）**：在 `EXP-002-R` 模型在环对照中，ECA 机制必须在单会话（M1）或跨会话（M2）真实任务上显著优于零推送强基线（含 `error_pull_prompt`），且在无先例干扰池与过时先例池上无显著负迁移；否则未达标层级必须降级或裁剪。

---

## 10. 实验结果（Experimental Results）

详见 [EXP-010-eca-l1-l4-offline-validation.md](experiments/EXP-010-eca-l1-l4-offline-validation.md) 与 [exp010-results.json](experiments/EXP-010/results/exp010-results.json)：
- **L1**：真实 TB2 403 条长单元尾段保留率由 `0.0%` 升至 **`89.8%`**；100 条合成长输出由 `0.0%` 升至 **`100.0%`**；
- **L2**：4 算法 800 次反例消融中，唯 `eca_bounded_dnf_with_privacy` 达成 8/8 维度 `1.000`；
- **L3**：全集 TB2 `first_fail_push` 155 次推送中 115 次落在契约报错，`repeat_fail_push`（15 次）与 `nevi_proxy_gate`（32 次）契约误推 `0` 且因果纯度 `100%`；成功/失败会话中段编辑循环均值分别为 `6.25` / `6.15`；完成接地硬阻断 `0`；
- **Hint Channel**：`uncached_tail_typed_hint` 6/6 不变量全绿、`0` 缓存失效、`+$0.000144` 增量成本；
- **L4**：路径迁移率 `100%`（旧宏 `0%`）、症状别名探针安全弃权 `100%`、`ExperienceProposal` 契约兼容率 `100%`、辛普森悖论 5/5 种子证实干预 `Beta-UCB` 击败观测胜率。

---

## 11. 已知限制与尚未解决的问题（Known Limitations & Open Problems）

### 已知限制
1. **反事实行为效用仍为 `UNPROVEN`**：本阶段全部实验为离线与受控合成验证，尚未经过 DeepSeek V4.1 Flash 1017 真实模型在环测试（`EXP-002` / `EXP-002-R` 严格保持 `NOT_READY` 等待授权）；
2. **非缓存尾部槽位依赖上游 Provider 前缀缓存断点行为**：不同模型供应商（DeepSeek / Anthropic / OpenAI）的隐式/显式缓存匹配粒度存在差异，需在真实运行中按 `cached_input_tokens` 实测校验；
3. **跨语言/同义改写检索盲区仍在**：在未引入稠密向量（`LD-03` 延续）前，完全无词法交集的自然语言改写仍依赖 Tier 1 诊断线索头覆盖，未覆盖领域召回可能掉点。

### 尚未解决的问题
1. **O-1（多探针组合开销）**：当同一症状匹配多条竞争 `DiagnosticRepairSchema` 分支时，如何以最少只读探针步数完成信息增益最大化的二分判别？
2. **O-2（生产级 `ID-10` 与 Compaction 交互）**：当会话发生上下文压缩（`RepairContext` / `ResetContext`）时，如何既保留 `OriginCognitiveHint` 触发的 `derived_edges` 以便未来 `Revoke` 生效，又避免已折叠提示重复注入？
3. **O-3（跨工作区诊断模式脱敏边界）**：除 `SafeExperienceText` 规则过滤外，跨仓库共享脱敏模式是否需要显式人工确认门？
