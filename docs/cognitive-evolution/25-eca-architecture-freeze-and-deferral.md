# 25 — ECA 架构原则冻结与明确延期清单（Research Convergence）

- **阶段**：LumenCortex Cognitive Evolution — Research Convergence & EXP-002-R Engineering Readiness
- **生效日期**：2026-12-03
- **冻结输入基线**：`fix/cognitive-eca-phase6-audit-findings` @ `28da149c9c710675f13c67d745ab7b1b6feb3a12`（Tree `12f783cdb9e980931897064995ce87664414672a`）
- **实施分支**：`research/eca-exp002r-readiness`（Worktree `wt/eca-exp002r-readiness`）
- **独立审核输入**：
  - Carbon Phase 7 最终架构审核（`REVIEW.md`、`FINDING_LEDGER.md`、`DESIGN_FREEZE_RECOMMENDATION.md`）
  - Astra Phase 7 独立复验（6 份报告与 51 项原始编号矩阵）
- **Owner 裁决**：结束大范围离线认知理论研究，不再引入新的 Cognitive Architecture、新的认知层、新的独立存储或新的大型离线算法研究方向；聚焦架构冻结、残余缺陷收敛与 `EXP-002-R` 真实模型实验工程准入。

> [!IMPORTANT]
> **冻结边界声明（绝不混淆设计契约冻结与生产实现就绪）**
> 本文档冻结的是 **ECA 架构原则与设计契约**，**不是**宣称全部生产实现已经完成，**也不是**批准 Core 生产集成或付费模型实验。
> 生产集成总状态保持 **`BLOCKED`**；`EXP-002-R` 保持 **`NOT_READY`**（`AllowPaidNetwork = false`）；所有未经 Astra/Carbon 独立复验认可的 Finding 均不得自我关闭。

---

## 1. 冻结的十项 ECA 架构原则与设计契约

| 编号 | 冻结原则 / 设计契约 | 权威规范文档与研究原型锚点 | 冻结边界（已定案 vs 未定案） |
|---|---|---|---|
| **F-01** | **ECA L1–L4 四层总体职责** | [`04-target-architecture.md`](04-target-architecture.md)、[`05`](05-memory-architecture.md)–[`10`](10-metacognition.md) | 冻结四层边界：L1 情景证据导航与权威溯源、L2 认识状态与隐私正交求值、L3 元认知注意力控制与软接地、L4 诊断修复经验提炼与反例抑制。不再新增第五层或平行认知框架。 |
| **F-02** | **Framework 与 LLM 的职责分工** | [`00-vision-and-principles.md`](00-vision-and-principles.md)、[`04-target-architecture.md`](04-target-architecture.md) | 冻结分工：Framework 负责权威事实存储、围栏/权限执行、确定性验证状态、定位符导航与预算/安全门控；LLM 负责语义推理、诊断、代码编辑与按需验证。不把 LLM 自由文本推理当作硬状态机或权威事实。 |
| **F-03** | **Session Store 唯一原始历史权威** | [`05-memory-architecture.md`](05-memory-architecture.md)、[`14-core-2.0-integration.md`](14-core-2.0-integration.md)（`IDEP-P5-1`） | 冻结存储权威：不建第二套独立记忆数据库；原始历史文本仅以 Core `Session Store`（`lumencortex.db`）为唯一事实源；L1 索引为可丢弃派生索引，正文须经权威读路径（含 `ordinal`）动态读取。 |
| **F-04** | **Locator-only Hint** | [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md)（`DF-6`）、`hint_channel.go`、`hint_resolver.go` | 冻结提示形态：主动推送仅经追加式类型化信封传递**零历史正文**的定位符（`OriginCognitiveHint` / `immutable_typed_side_notice`），严禁将历史原文直接拷贝进工具结果或上下文提示；内容读取必须经宿主授权与实时围栏复检。生产接线保持 **`PRODUCTION_BLOCKER_OPEN`**（`IDEP-P5-2`）。 |
| **F-05** | **逻辑支持与隐私撤销正交** | [`09-belief-revision.md`](09-belief-revision.md)、`l2_epistemic.go`、`l2_sqlite_snapshot.go` | 冻结双格分离：逻辑真值/冲突状态与隐私围栏状态严格正交；围栏源不得向未授权方暴露，且遵循 `Usable = (Logical == Applicable) && (Privacy == Clear) && SnapshotConsistent`；隐私撤销传播高于逻辑冗余。 |
| **F-06** | **认知提示不是原始执行事实** | [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md)、[`12-governance-and-safety.md`](12-governance-and-safety.md) | 冻结事实时态边界：任何认知提示/先例线索绝不改写原始 `ToolResult.Content`，不进入 `ReceiptNotes` 解析，不提升工具权限，不伪造执行输出或验证通过记录。 |
| **F-07** | **Completion Grounding 不新增硬完成门禁** | [`10-metacognition.md`](10-metacognition.md)（`DF-5`）、`l3_metacog.go` | 冻结门控语义：Completion Grounding 直接消费 Core 既有 `ClaimCoverage` 与 `VerificationRecord`，仅产生非阻塞软提示（`BlocksCompletion = false`）；绝不引入第二套正则完成状态机或硬阻断循环。 |
| **F-08** | **标准三值 WFS 的保守语义** | [`09-belief-revision.md`](09-belief-revision.md)、`l2_epistemic.go`、`l2_core_bridge.go` | 冻结推理语义：采用多项式时间标准单边三值 Well-Founded Semantics（$\Phi_{\text{std}}$），以零不安全假可用（soundness）为底线，接受三值 WFS 的固有保守漏判，**不再追求所有二值稳定模型共同结论的指数级完备枚举**；深链与高会话数输入以显式规模/资源上界与 fail-closed 行为治理，不再开展无边界性能优化。 |
| **F-09** | **实测探针、独立血缘及宿主权限护栏** | [`07-learning-architecture.md`](07-learning-architecture.md)、[`12-governance-and-safety.md`](12-governance-and-safety.md)、`l4_learning.go` | 冻结安全护栏：L4 消歧探针必须源自只读白名单工具的实际历史观测；跨会话晋升必须验证显式独立血缘（`LineageRoot` 缺失时拒绝自动晋升）与规范化任务身份；所有高危修复命令强制宿主审批（正则分类仅为纵深防御，Core Approval/Sandbox/Tool Policy 为唯一执行权威）。 |
| **F-10** | **DF-3 最小认知反馈闭环的目标契约** | [`04-target-architecture.md`](04-target-architecture.md)、[`13-experiment-methodology.md`](13-experiment-methodology.md)、`loop_min.go` | 冻结闭环目标契约：在严格时间因果守卫（拒收 `running`/空状态/未来会话）、同血缘排除、实时围栏与有状态会话追踪器下形成可验证的最小单因子反馈闭环；实验验证先检验单因子先例定位提示（M1），再视实测结果决定是否推进跨会话学习队列（M2）。 |

---

## 2. 明确未冻结、未证明、未关闭与延期清单

下表状态为硬约束，任何后续报告、测试摘要或交接文档均不得擅自降级或提前宣称关闭：

| 对象 | 强制维持状态 | 原因与解除条件 |
|---|---|---|
| **NEVI（Net Expected Value of Information）** | **`THEORETICAL_ESTIMAND / UNPROVEN`** | 当前仅为理论估计框架与离线分析定义，缺乏真实模型在线因果验证；需通过已授权的 `EXP-002-R` 正式研究（`N=120`）检验实际任务收益。 |
| **NEVI 阈值（`14.4` / `8.31` nats）** | **`NOT_FROZEN`** | 离线经验设定值，未经独立留出集与真实模型响应曲线校准；仅作为 `EXP-002-R` 预注册协议中的当前实验参数，非永久冻结常量。 |
| **`DiagnosticRepairSchema` 学习内容** | **`NOT_FROZEN`** | 离线真实语料 `CORPUS-F1` 仅产生 1 条可评估自匹配 Schema，尚无跨任务真实模型修复迁移证据；须待 `EXP-002-R` M1 通过后于独立 M2 队列验证。 |
| **`Beta-UCB` 效用更新与抑制参数** | **`NOT_FROZEN`** | 缺乏真实多会话在线反馈分布验证；已移除绝对阈值并改为相对空臂基线预警，参数与策略均不冻结。 |
| **生产 `ID-10`（`IDEP-P5-2` / `CE-11` / `P6-ID10-08,09`）** | **`PRODUCTION_BLOCKER_OPEN`** | Core 共享权威代码（`protocol/agent.go`、`internal/agent/loop.go`、`provenance.go`、`internal/session/purge.go` `copyFilter`、Window W2 原子投递及 Recovery 选择性行级重投影）均未接入，`EngineID10Wired == false`。**绝不得重新归类为研究限制**，且 `EXP-002-R` 不得绕过该缺口污染生产路径。 |
| **Core 既有缺陷 `COG-EXPERIENCE-STEP-DEADLOCK`（`IDEP-P5-5` / `P6-AUD-DEADLOCK-01`）** | **`OPEN`** | Core 生产侧 `MaxExperienceSteps=16` 与 `apply_experience <= 8` 及精确 `ArgsDigest` 冲突尚未在 Core 主线修复（已移交方案 A2 规范 [`19`](19-core-defect-cog-experience-step-deadlock.md)）。 |
| **Core 2.0 生产集成（`IDEP-P5-1..6`）** | **`BLOCKED`** | 相对 `ae33f58` 严禁改动 `internal/cogevo/` 与 `docs/cognitive-evolution/` 之外的共享生产文件；须在 `EXP-002-R` 获批验证且 Core 2.0 主线协调关闭全部集成依赖后另行立项。 |
| **`EXP-002-R` 付费模型实验准入** | **`NOT_READY`**（`AllowPaidNetwork = false`） | 须完成 G2/G3 工程准备、通过 Astra（工程与科学有效性）及 Carbon（实验理论有效性）双独立审核，并获得 Owner 书面批准 G4 后，方可解锁 Stage 1 工程试点。 |
| **`CE-01` / `URC-17`（2026-12-02 历史 7 组 DB 事发前字节）** | **`UNVERIFIABLE`** | 事发前原始字节无法由后续 `CORPUS-F1` 快照事后重建，永久维持不可验证。 |
| **WFS 完备多模型共同结论枚举** | **`DEFERRED / OUT_OF_SCOPE`** | 指数复杂度与 Core 延迟预算不兼容；接受标准三值 WFS 合法保守性，不再投入离线算法优化。 |
| **L2 深链高基数会话内存无边界优化** | **`DEFERRED / BOUNDED_FAIL_CLOSED`** | `\|S\|=N` 场景输出本身为 $\Theta(N\cdot\|S\|)$；以显式输入规模/会话数/估算内存上界与 fail-closed 拒绝替代无边界微调。 |

---

## 3. 本阶段禁止扩张红线

1. **禁止新架构扩张**：不引入新认知层、新推理引擎、新学习数据库、新代理框架或新离线理论实验（不再新增 `EXP-013+`）。
2. **禁止擅自关闭审计项**：Astra Phase 7 矩阵中 10 项 `PARTIALLY_RESOLVED`、2 项 `PRODUCTION_BLOCKER`、1 项 `OPEN` 只能在本阶段提交可复验修复证据或如实保持开放，最终关闭权归独立审核方。
3. **禁止破坏历史冻结产物**：`EXP-010/results/`、`EXP-011/results/`、`EXP-012/results/exp012-results.json`、`EXP-012/results/exp012-revised-phase7.json`、`EXP-002-R/offline-dry-run.json`、`offline-dry-run-phase6.json`、`offline-dry-run-phase7.json` 以及正式 TB2 数据集/运行器 100% 保持只读。
4. **禁止真实联网与付费调用**：本阶段所有演练均严格使用本地 Mock Provider + 本地隔离工具，`AllowPaidNetwork = false`，零真实 Provider 请求，零 `:18080` 连接，零读取/修改现有 Sub2API Key。
