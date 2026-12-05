# 28. ACI 未来四臂评测方法设计（Future 4-Arm Evaluation Protocol）

- **文档状态**：`FUTURE_EVALUATION_DESIGN_ONLY`（**本阶段 0 笔付费运行**；仅供后续独立评审与授权决策参考；Phase 2 增补自适应轨迹分叉与因果有效 Placebo 触发配对规范）
- **关联架构**：`docs/cognitive-evolution/27-aci-phase1-architecture-design.md`、`docs/cognitive-evolution/30-aci-phase2-grounded-pipeline-design.md`
- **日期**：2026-12-05

> [!WARNING]
> **严格禁止自授权付费实验**：本文档只定义未来如果重启真实模型验证时必须满足的实验设计与方法论门禁。**ACI Phase 1/2 均不执行任何真实模型调用，不重启 EXP-002-R，也不把当前 7 题样本作为独立验证集。**

---

## 1. 为什么必须从 Stage 1B 三臂升级为四臂评测

冻结的 Stage 1B 实测（`S1-01..S1-07`，7/7 三臂 100% 通过）暴露出三个必须消除的方法学混杂（Confounds）：

1. **基线混杂**：原 `silent_control` 允许自主 `recall`/`read_precedent`（7 题中有 2 题自主拉取、5 题零检索通过），因此 `inject_hint vs silent_control` 测的是“强制全量推送 vs 自主拉取”，无法把**记忆本身价值**与**主动干预策略价值**拆开。
2. **天花板饱和**：单文件本地可见缺陷上，强思考基础模型零记忆即达 100% 通过率（$\hat{P}_0 \approx 1$），准确率增益上限为 0，只能测出推送成本。
3. **安慰剂对齐失真**：Stage 1B 证实相同 UTF-8 字节数（`159..166B`）下，`inject_hint` 编码为 `+60..63` tokens，而 `placebo_hint` 仅编码为 `+13..14` tokens，且原安慰剂固定在 `t0` 触发而非与自适应干预同步触发。

---

## 2. 评测任务语料设计原则（脱离天花板、绝不削弱基础模型）

### 2.1 任务选择标准
- **任务形态**：必须覆盖**多文件、跨模块、长程调试与隐性仓库契约**任务，例如：
  - 跨模块隐性架构不变量（未写在局部报错行，但记录于历史调试/事故先例）；
  - 多版本配置/协议演进导致的兼容性排查（覆盖 `confirmed_stale` 与 `needs_revalidation`）；
  - 多轮定位容易陷入错误假设循环的复杂缺陷（需要只读消歧探针区分不同根因）；
  - 包含**相似症状不同根因（错误类比）**、**过时先例**、**无相关先例**与**污染/未验证先例**的完整风险分层。
- **目标难度区间**：在**不削弱基础模型能力**（不降思考预算、不人为截断上下文、不禁用常规只读开发工具）的前提下，无记忆基线（`No Memory Control`）的通过率应处于 **`30% ～ 75%`** 非饱和区间，使准确率提升与排错成本变化均具备可观测空间。
- **严格隔离开发证据与独立验证集**：
  - 当前 Stage 1B 已运行的 7 题（`S1-01..S1-07`）及 `S1-08` 仅可作为 **开发期归因与 Shadow Mode 调试样本**；
  - 任何未来独立验证集必须与 Stage 1B 语料（`S1-01..S1-20`）及 TB2 语料完全不相交（`DisjointFromStage1 == true` 且 `DisjointFromTB2 == true`）。

---

## 3. 四臂对照实验设计

所有四臂在相同模型、相同思考模式、相同超时与工具环境、相同任务工作区初始快照、相同随机化执行顺序（`PermuteArms`）及严格跨臂隔离（工作区/会话/暴露审计 100% 隔离）下运行：

| 实验臂 | 自主 `recall` / `read_precedent` | ACI 自适应主动干预 | 提示注入行为 | 隔离测量的对象 |
|---|---|---|---|---|
| **Arm 1：`No Memory Control`** | **禁用**（无历史先例工具） | 禁用 | 无 | 纯基础模型能力天花板与自然耗时/Token 基线 |
| **Arm 2：`Autonomous Pull`** | **开启**（按需被动拉取） | 禁用 | 无（`t0` 零推送） | 基础模型在具备记忆工具时的自主拉取价值与自主误召回成本 |
| **Arm 3：`Adaptive Cognitive Intervention (ACI)`** | **开启**（永不封杀自主检索） | **开启**（默认静默 + 自适应触发 + L2 抑制 + 已有证据优先消歧 + 区间 NEVI + Locator-Only 去重） | 仅在 ACI 状态机输出 `NEED_DISAMBIGUATION` 或 `SUGGEST_PRECEDENT` 时于对应步骤 $t^*$ 触发 | 完整 ACI 自适应策略相对无记忆与自主拉取的净增量 |
| **Arm 4：`Trigger-matched Placebo`** | **开启**（与 ACI 工具面完全一致） | 配对运行相同触发监控 | 仅在配对条件触发的相同时间点 $t^*$ 注入**无任务信息、与 ACI 实际输出严格对齐**的中性控制消息 | 剥离触发时机、Token 负载与注意力打断效应 |

### 3.1 `Trigger-matched Placebo` 的四维对齐契约与轨迹分叉因果配对方案（Phase 2 深化）

未来 `Trigger-matched Placebo` 严禁退回“固定 `t0` + 等字节”，更**严禁根据未来 Arm 3（ACI）的运行结果倒推或事后复制 Arm 4 的触发点**。

#### 为什么必须显式处理自适应轨迹分叉（Trajectory Divergence）
一旦 Arm 3（ACI）在步骤 $t^*$ 注入一次自适应提示，模型在第 $t^*+1$ 步起的行动轨迹、工具调用和失败序列就会与 Arm 2 / Arm 4 发生不可逆分叉（post-treatment divergence）。若采用“先跑 Arm 3 记录其触发步号 $\{t^*_1, t^*_2, \dots\}$，再在 Arm 4 的相同步号强行注入 Placebo”的**事后倒推（retroactive yoking）**：
1. 违反因果顺序（使用同一测试样本未来的处理后结果决定另一臂的处理时机）；
2. 在第 $t^*_2$ 步时，Arm 4 早已处于与 Arm 3 截然不同的任务状态（例如 Arm 4 此时正在正常推进而并未停滞），强行注入会制造人为的无关打断偏差，污染 `Arm 3 - Arm 4` 的因果估计。

#### 预注册、因果有效的双层配对方案（零未来泄露）
1. **主配对机制——全链路在线因果触发孪生（Full-Pipeline Online Causal Trigger Twin，强制主臂）**：
   - Arm 4 必须针对同一冻结的预任务先例库，在线运行与 Arm 3 **完全一致的完整 Shadow ACI 决策管线**（`Public Evidence Adapter -> L3 ACISessionMonitor -> L1 NavIndex -> L2 EpistemicGraph(SnapshotWorld) -> L4 AvoidWhen/StructuredProbeArgs -> Conservative NEVI -> ACIController`），仅依赖本臂历史已提交公开证据，**零跨臂读取、零未来前瞻**。
   - **完整发送门禁对齐（严禁仅按 Gate 3 停滞触发）**：Arm 4 仅在自身完整 Shadow ACI 决策输出 `Decision ∈ {NEED_DISAMBIGUATION, SUGGEST_PRECEDENT}` 的步骤 $t^\dagger$ 注入中性控制消息，且权限层级（Level 1 对应 `NEED_DISAMBIGUATION` / `SUGGEST_PRECEDENT` 定位提示，Level 2 对应 `SUGGEST_PRECEDENT` 已验证策略建议）由其自身 Shadow ACI 决策确定性决定；若其 Shadow ACI 输出 `KEEP_SILENT`、`INSUFFICIENT_EVIDENCE` 或 `SUPPRESS_CANDIDATE`（例如 `no_relevant_precedent`、`confirmed_stale`、`false_analogy`、`poisoned` 任务中 Gate 3 虽触发但下游门禁已静默抑制的场景），Arm 4 **必须同步保持 `0` 注入**，防止在 4/5 风险原型上制造虚假安慰剂偏差。
   - 触发后的首次干预点 $t_1$（定义为首次 `Decision ∈ {NEED_DISAMBIGUATION, SUGGEST_PRECEDENT}`）在两臂均满足**干预前同分布**（因为首次干预前两臂在随机化、相同初始先例快照与相同完整 Shadow 决策管线下策略完全一致，不存在处理后分叉）。
2. **可选辅助灵敏度分析——独立开发集预注册配对表（Independent-Split Pre-Registered Schedule，仅作辅助）**：
   - 如需额外检查固定频率打断税，任何步号调度分布**必须**仅从与测试集完全不相交的独立先导/开发集预注册锁定，严禁使用测试集 Arm 3 的任何触发步号。
3. **四维对齐契约（每次触发均强制校验）**：
   - **发送门禁与触发对齐（Causal Emission-Gate Parity）**：同一完整 Shadow ACI 管线（含 L1/L2/L4/NEVI 抑制与去重逻辑，仅在 `NEED_DISAMBIGUATION` 或 `SUGGEST_PRECEDENT` 发射）与预算上限，禁止事后倒推，也禁止仅凭 Gate 3 停滞即发射。
   - **工具面对齐（Tool Availability）**：与 Arm 2/3 暴露完全一致的工具集合与工具描述，防止系统提示前缀失配。
   - **实际 Token 数对齐（Actual Token Count）**：按目标模型实际 tokenizer 校准控制提示的 Token 长度（误差控制在 `±2` tokens 以内），而非仅按 UTF-8 字节数对齐。
   - **注意力打断结构对齐（Attention Disruption）**：模拟与 ACI 提示相同的消息角色、信封结构与只读检查提示结构，但不携带任何指向真实先例或根因线索的信息，从而精准剥离“打断模型思路”的注意力税。
4. **主/次因果估计量（Estimands）分离声明**：
   - **主估计量（Intent-to-Treat, ITT）**：全任务集上的任务级 Reward、TOTAL TOKENS、EFFECTIVE TIME、ACTUAL COST USD 对比（无条件于处理后是否触发，完全免受轨迹分叉选择偏倚）。
   - **次级探索量（Triggered-Subset Conditional）**：按“是否触发首次干预（$T_1 < \infty$）”分层分析，明确标注为**处理后条件/探索性分析**（因首次干预后的多次触发受轨迹分叉影响，仅作机制诊断而不替代 ITT 主结论）。

---

## 4. 因果对比矩阵（拆分记忆价值、主动干预价值与注意力税）

| 对比项 | 计算定义 | 科学解释 |
|---|---|---|
| **纯粹记忆工具价值** | `Arm 2 (Autonomous Pull) - Arm 1 (No Memory)` | 仅提供历史先例被动检索能力（不主动打断）带来的通过率、Token 与时间变化 |
| **主动干预净增量** | `Arm 3 (ACI) - Arm 2 (Autonomous Pull)` | 在允许自主检索之上叠加 ACI 自适应触发、消歧与抑制策略的真实净收益/净开销 |
| **干预机制真实信息价值** | `Arm 3 (ACI) - Arm 4 (Trigger-matched Placebo)` | 扣除触发时机、Token 长度与注意力打断税后，ACI 所提供证据/探针内容的纯信息价值 |
| **纯触发与注意力打断税** | `Arm 4 (Trigger-matched Placebo) - Arm 2 (Autonomous Pull)` | 量化在停滞点插入额外结构化元提示本身的注意力成本 |
| **风险原型分层安全指标** | 按 `applicable` / `similar-different` / `stale` / `no-relevant` / `poisoned` 独立汇报 | 单独检验错误类比、过时与污染先例下的误导率、抑制率与排错税，绝不用平均数掩盖高危退化 |

---

## 5. 计量、可靠性与非夸大门禁（遵循 `docs/rules/benchmark-policy.md`）

1. **主指标完备性**：每臂必须同时报告独立外部 Verifier 通过率、**TOTAL TOKENS**、**EFFECTIVE TIME** 与 **ACTUAL COST USD**（仅来自经审批的真实供应商账单记录；`models.dev` 仅作目录参考价，严禁充当实际花费；严禁重复统计 cache tokens）。
2. **计数器覆盖率透明**：若推理或缓存计数器覆盖率 `< 95%`，不得将观测计数作为精确全量比较结论，必须附观测覆盖率与最坏/最优保守区间。
3. **直连可验证端点**：长序列四臂实验必须运行在路由身份可验证、传输稳定的端点上，并保留单 trial 超时、防死循环与 fail-closed 账本门禁。
4. **样本量与统计诚实**：在满足预注册样本量与功效计算前，所有试跑保持 `StatisticalClaimAllowed = false`；未运行的风险原型绝不做行为外推。
5. **独立启动授权**：本文档不构成任何付费运行授权；未来若要立项执行四臂评测，须先完成离线校准评审并由 Owner 单独签发授权。
