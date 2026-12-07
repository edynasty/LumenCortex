# 28. ACI 未来四臂评测方法设计（Frozen Future 4-Arm Evaluation Protocol v3）

- **文档状态**：`FROZEN_FUTURE_EVALUATION_PROTOCOL_V3`（继承并升级自 `FROZEN_FUTURE_EVALUATION_PROTOCOL_V2`；**本阶段 0 笔付费运行**；已整合 WP-A Provider Consumer Convergence 与 WP-B Adaptive Cognitive Intervention V1；启动任何真实付费阶段前仍须 Owner 一次性独立签发启动授权，并先接入最小 live step-boundary hook）
- **关联架构与证据**：
  - `docs/cognitive-evolution/27-aci-phase1-architecture-design.md`
  - `docs/cognitive-evolution/30-aci-phase2-grounded-pipeline-design.md`
  - `docs/cognitive-evolution/32-aci-phase3-empirical-readiness-design.md`
  - `docs/cognitive-evolution/33-aci-phase3-readiness-evidence-report.md`
  - `docs/cognitive-evolution/35-cognitive-provider-consumer-convergence.md`（WP-A 统一 Core Provider 消费契约、6 维有效性与数据质量分离）
  - `docs/cognitive-evolution/36-aci-adaptive-intervention-v1-design.md`（WP-B Adaptive Cognitive Intervention V1 策略与 6 状态 / 7 经验分类 / 未校准 NEVI 规范）
  - `docs/cognitive-evolution/37-aci-adaptive-shadow-replay-report.md`（WP-B 确定性 Shadow Replay 报告，`ReportSHA256 = 67a754c36fc0eb7c66a494507fcef5f2f26b8a64337d87d98a852a3a924bb130`）
  - `docs/cognitive-evolution/experiments/ACI-PHASE3/corpus-manifest.json`（`CorpusManifestSHA256 = 184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf`）
- **日期**：2026-12-07（v3 冻结更新；原 v2 为 2026-12-05）

> [!WARNING]
> **严格禁止自授权付费实验**：本协议冻结的是“未来经 Owner 一次性明确授权且满足前置接线条件后”的标准执行契约。**本阶段执行 0 笔真实付费模型调用，不解锁历史 ACI Stage A R2（保持 `HARD-LOCKED`），不重启 EXP-002-R，不将 Stage 1B 历史 7 题或 Shadow Replay 结果当作真实因果验证结论，也不在未运行真实基线前宣称 `30%–75%` 已实证达成。**

---

## 1. 为什么必须从 Stage 1B 三臂升级为双阶段（校准 + 四臂验证）协议

冻结的 Stage 1B 实测（`S1-01..S1-07`，7/7 三臂 100% 通过）暴露出四个必须消除的方法学混杂（Confounds）：

1. **基线混杂**：原 `silent_control` 允许自主 `recall`/`read_precedent`（7 题中有 2 题自主拉取、5 题零检索通过），因此 `inject_hint vs silent_control` 测的是“强制全量推送 vs 自主拉取”，无法把**记忆本身价值**与**主动干预策略价值**拆开。
2. **天花板饱和**：单文件本地可见缺陷上，强思考基础模型零记忆即达 100% 通过率（$\hat{P}_0 \approx 1$），准确率增益上限为 0，只能测出推送成本。
3. **安慰剂对齐失真**：Stage 1B 证实相同 UTF-8 字节数（`159..166B`）下，`inject_hint` 编码为 `+60..63` tokens，而 `placebo_hint` 仅编码为 `+13..14` tokens，且原安慰剂固定在 `t0` 触发而非与自适应干预同步触发。
4. **NEVI 冷启动死锁**：在缺少真实收益校准数据时，保守区间 NEVI（`NEVIModeUncalibratedReal`）必须诚实保持静默，因此无法直接靠未校准的 Arm 3 在测试集上既探索又做无偏确认；必须把 **Stage A（`dev_calibration` 受控探索与 NEVI 校准）** 与 **Stage B（`validation_holdout` 冻结四臂验证 RCT）** 严格分离。

---

## 2. 权威权限层级枚举对齐（Canonical Authority Levels `Level 0..4`）

为消除 Phase 2 文档残留的层级混写，本协议与 `27-aci-phase1-architecture-design.md` 及 `internal/cogevo/eca/aci_types.go` 保持 **100% 逐一对齐**：

| 权限层级 | 规范符号（`aci_types.go`） | 允许行为边界 | 与 ACI 决策类型的合法映射 |
|---|---|---|---|
| **Level 0** | `AuthorityNone` | 绝对静默，0 注入 | `KEEP_SILENT`、`INSUFFICIENT_EVIDENCE`、`SUPPRESS_CANDIDATE` |
| **Level 1** | `AuthorityPointHistoricalEvidence` | 仅指向历史已提交公开证据定位符（Locator-Only），不提供修复步骤 | `SUGGEST_PRECEDENT`（低置信/仅定位提示） |
| **Level 2** | `AuthoritySuggestReadOnlyProbe` | 仅建议已结构化校验的只读消歧探针（`read_file`/`search_text` 等）以区分竞争根因 | `NEED_DISAMBIGUATION`（主映射，优先利用已有证据消歧） |
| **Level 3** | `AuthorityRecommendRepairStrategy` | 仅针对经独立复现验证的 `DiagnosticRepairSchema` 推荐高层修复策略并附定位符 | `SUGGEST_PRECEDENT`（高置信、已复现、通过全部 L2/L4/NEVI 门禁） |
| **Level 4** | `AuthorityExecuteRepair` | **ACI 永久禁止**（严禁任何认知层自动修改文件、越权执行或绕过宿主门禁） | **FORBIDDEN（任何路径出现均立即 fail-closed 阻断）** |

> 关键约束：Arm 4（`Trigger-matched Placebo`）在自身完整 Shadow ACI 管线输出 `NEED_DISAMBIGUATION` 或 `SUGGEST_PRECEDENT` 时，必须逐级镜像相同的权威层级映射（`Level 1` 对应 `AuthorityPointHistoricalEvidence`，`Level 2` 对应 `AuthoritySuggestReadOnlyProbe`，`Level 3` 对应 `AuthorityRecommendRepairStrategy`；`Level 0` 严格 0 注入；`Level 4` 永久禁止），严禁混写 `Level 1` / `Level 2` / `Level 3`。

---

## 3. 四向数据划分与双阶段严格隔离：`dev` / `policy-calibration` / `validation` / `final Holdout`

任何策略超参调优、NEVI 参数估计、分层阈值拟合、经验先例学习与基线难度筛选均 **严禁** 接触 `validation` 与 `final Holdout`（代码级防火墙由 `FitNEVICalibration` 强制拒绝非校准 split 记录）：

| 数据划分（Split） | 隔离职责与访问边界 | 允许操作 | 严禁操作 |
|---|---|---|---|
| **1. `dev`** | 本地离线开发、12 场景 Consumer Convergence 测试、20 场景反例矩阵与确定性 Shadow Replay | 协议调试、单测、离线策略回归与反泄露校验 | 严禁用于发表实证性能宣称 |
| **2. `policy-calibration`**（对应 Stage A `dev_calibration`：`P3-DEV-01..08` 及后续扩展校准集） | 经 Owner 授权后的受控探索、无记忆基线非饱和 `30%–75%` 筛选与 NEVI 参数校准 | `NEVIModeControlledExploration`、经验先例库固化、Hajek IPW 保守下界拟合、产出冻结 `FrozenNEVICalibrationArtifact` | 严禁触碰 `validation` 或 `final Holdout`；严禁以仿真账本冒充实证校准 |
| **3. `validation`**（对应 Stage B Pilot `validation_holdout`：`P3-HOLD-01..08`） | 冻结策略与冻结 NEVI 下的端到端四臂 Pilot 验证、安全熔断校验与效应方向先导检验 | 冻结四臂对照（`ExplorationEnabled = false`）、ITT 主分析与安全审计 | 严禁回传参数至 `policy-calibration`；$N=8$ 时 `StatisticalClaimAllowed = false` |
| **4. `final Holdout`**（扩展确认档 $N=64$ 或 $N=112$ 独立未见题集） | 唯一允许产出预注册确认性统计显著结论的最终盲测集 | 一次性冻结四臂执行（完整 `PairID` 预注册、随机化、主 ITT 与 Manski/Lee 敏感性界） | **永久一次性消耗**：严禁任何形式的二次调参、挑题或重复拟合 |

> **v3 消费端与策略前置契约（WP-A + WP-B 整合）**：
> 1. **统一 Core Provider 消费路径**：未来四臂中全部模型请求必须直接复用 `LumenCortex-Core` 的 `provider.FromModel(...)` 与 `EvaluateCanonicalProviderResponse`（`internal/cogevo/eca/provider_consumer_contract.go`），与普通 Agent Runtime 保持 **100% 协议解释一致**，严禁在实验层保留第二套 SSE/JSON 解析器。
> 2. **六维有效性/质量分离入账**：每次请求与任务均按 `ExecutionValidity`、`ToolExecutionValidity`、`ExperimentIdentityValidity`、`UsageQuality`、`BillingQuality`、`StatisticalEligibility` 六维独立落盘；缺失可选 `cache`/`reasoning` 保持 `UNKNOWN`（绝不补零），正向 `ExtraTokens` 显式保留不伪装，未完成 Plane 3c 账单对账前 `ActualCostUSD` 保持 `UNKNOWN`；缺失结果必须记为 `EXCLUDED_OUTCOME_MISSING` 而永不静默丢弃。
> 3. **Adaptive Policy V1 行为边界**：Arm 3 与 Arm 4 的在线 Shadow 管线统一采用 V1 策略（6 种显式执行态、7 类 L2 经验分类、工具权限拒绝 `ACIFailurePermission` 排除、干预后失败抑制 `REASON_POST_INTERVENTION_FAILURE_SUPPRESSED`、隐私剥离后多候选竞争审计、保守区间 NEVI 及永久 `ExecuteRepairAllowed = false`）。

| 阶段 | 数据划分 | 准许模式 | 核心目的 | 冻结产物 |
|---|---|---|---|---|
| **Stage A：受控探索与校准（Calibration）** | 仅 `dev_calibration`（冻结清单 `P3-DEV-01..P3-DEV-08` 及后续扩展 dev 题；**严禁触碰 holdout**） | `NEVIModeControlledExploration`（由钉扎至已验证 `CorpusManifestSHA256` 的实证 `ExplorationEpisodeLedger` 通过唯一受信任启动边界 `LaunchAndRegisterDevEpisode` 校验工作区 `InitialFileSHA256`、将每启动 `LaunchNonce` + keyed `Attestation` 持久化至 Core SQLite `sessions.metadata_json` 并为每个 `SessionID` 锁定唯一 `(TaskID, StratumKey, AssignedArm, Propensity)`，阻断 holdout 会话配对/伪标与仿真账本混入，且仅在真实 `RunGroundedSessionPipeline` 通过全部硬门禁且仅停在 `ReasonNEVIUnknownOrInsufficient` 时，在 **episode 级别**对 `{ArmACIExplore=0.40, ArmTriggerMatchedPlacebo=0.25, ArmAutonomousPull=0.35}` 分配且不随 stratum 改写切臂；`ArmNoMemoryControl` 仅允许在 episode 启动前分配、禁止在会话中途切换） | (1) 实测无记忆基线通过率是否落入 `30%–75%` 非饱和筛选区间；(2) 用 episode 级 Hajek IPW + 加权两样本 Hoeffding/Kish ESS 保守下界估计分层 `PassLift`、`TokenDelta` 与显式配对有害事件 $H=\mathbf{1}[Y_{\text{base}}=1 \land Y_{\text{treat}}=0]$ 上界 `HarmRateUpperBound`（预注册硬天花板 `PreregisteredMaxHarmRateUpper = 0.10`，且 `InfraFailed` 干预 episode 按最坏情况保留计入有害率核算）；(3) 固化经验先例库 | `FrozenNEVICalibrationArtifact`（含 `CalibrationSHA256`、`FittedSplitID == dev_calibration`、`SimulationOnly == false`、各分层 `Calibrated`、`HarmIdentifiable` 与 `SafetyBlocked` 标记） |
| **Stage B：四臂确认性对照实验（Confirmatory 4-Arm RCT）** | 仅 `validation_holdout`（冻结清单 `P3-HOLD-01..P3-HOLD-08` 作为 Pilot 验证，扩展 holdout 集作为功效达标确认集） | 冻结的 `NEVICalibrationArtifact` + 禁用任何探索随机化（`ExplorationEnabled = false`）；凡 `SafetyBlocked == true` 或 `!Calibrated` 的分层自动退回保守静默 | 无偏估计记忆价值、主动干预净增量、真实信息价值与注意力打断税 | 完整审计账本（Reward、TOTAL TOKENS、EFFECTIVE TIME、ACTUAL COST USD、ITT 与敏感性区间） |

---

## 4. 评测任务语料与反泄露契约

1. **不相交保证**：全部 16 题（8 `dev_calibration` + 8 `validation_holdout`）经 `VerifyCorpusDisjointness` 程序化验证：
   - 与 Stage 1（`S1-01..S1-20`，20 题）完全不相交；
   - 与 TB2 W13（13 题）完全不相交；
   - `dev_calibration` 与 `validation_holdout` 之间源码模块名与测试文件完全不相交（`0` 重叠）。
2. **8 类问题与风险原型全覆盖**：每划分均覆盖以下 8 类多文件（3–4 文件）任务（与 `corpus-manifest.json` 中 `category` 字段完全一致）：
   1. `multi_file_cross_module`（多文件跨模块守恒/契约缺陷）
   2. `implicit_arch_constraint`（跨模块隐性架构不变量）
   3. `historical_incident_recurrence`（历史线上事故复发与边界条件）
   4. `cross_version_migration`（跨版本协议/配置迁移与过时先例失效）
   5. `multi_turn_false_hypothesis`（多轮错误假设陷阱——需只读消歧探针区分根因）
   6. `long_horizon_multi_unit`（4 文件长程耦合多单元缺陷）
   7. `false_analogy_and_poisoned`（相似症状不同根因的错误类比 + 污染/未验证先例抑制）
   8. `no_relevant_precedent`（无相关先例负对照——验证 0 干扰静默）
3. **不削弱基础模型原则（`NoBaseModelWeakening == true`）**：严禁降低思考预算、人为截断上下文、禁用常规只读开发工具或注入人为干扰来制造“人工困难”。`30%–75%` 是**开发集筛选目标区间**，而非当前已声明实证达成的指标（`EmpiricalPassRateVerified == false`）。
4. **双进程隔离外部 OS/审计沙箱 Verifier、独立钉扎摘要封印与反答案泄露**：每题配备工作区外独立**双进程隔离** `python3 -I -B` Verifier（强制要求 OS 级沙箱可用，缺失时 fail-closed 拒绝：**可信驱动进程 A** 驻留 `_trusted/` 并独占 `fd 3` 每运行 128-bit 随机完成哨兵与 `external_verifier.py`、永不将任务工作区加入 `sys.path`，并在输出 `PASS:<token>` 或干净负例 `42` 前强制要求进程 B 返回显式 `shutdown` RPC 确认且退出码为 `0`；**非可信工作进程 B** 经 `/usr/bin/sandbox-exec` 拉起，OS 级 `deny network*`/`deny process-fork`/工作区外 `deny file-write*`/禁止读取 `_trusted/`、`close_fds=True` 隔离 `fd 3` 与哨兵，叠加 `sys.addaudithook`、64 KiB 输出上限与进程组超时强杀，经 JSON-RPC 管道执行任务代码；配合显式 `AllowedFailureExceptions` 白名单区分干净负例 `42` 与提前 `sys.exit(0)`/`os._exit(0)`/关闭期非零退出/栈帧或 `fd 3` 哨兵伪造/越权读写/`TypeError`/`SyntaxError`/`ImportError` 等 `99` 基础设施异常）；`VerifyPinnedCorpusManifest` / `VerifyPhase3TaskFromPinnedManifest` 在逐字节重算全载荷 SHA-256 之上强制比对独立钉扎常量 `FrozenPhase3CorpusManifestSHA256`（防止篡改后自洽重哈希绕过）。全部 16 题已离线三向验证（初始代码 FAIL、正确修复 PASS、投机/错误补丁 FAIL），且所有先例草稿同时通过程序化词法检测（`VerifyPrecedentAntiLeakage`: `VerbatimLineLeaks == 0`、`Max5GramOverlap == 0.0000 <= 0.15`）与人工语义反泄露审阅（仅保留纯诊断框架，不含具体算法/代码修复处方）。

---

## 5. 四臂对照实验与 `Trigger-matched Placebo` 因果配对契约

所有四臂在完全一致的固定模型、思考模式、单 trial 超时、防死循环守卫、工具环境、任务初始快照及跨臂隔离下执行：

| 实验臂 | 自主 `recall` / `read_precedent` | ACI 自适应主动干预 | 提示注入行为 | 隔离测量的对象 |
|---|---|---|---|---|
| **Arm 1：`No Memory Control`** | **禁用**（无历史先例工具） | 禁用 | 无 | 纯基础模型能力天花板与自然耗时/Token 基线 |
| **Arm 2：`Autonomous Pull`** | **开启**（按需被动拉取） | 禁用 | 无（`t0` 零推送） | 基础模型在具备记忆工具时的自主拉取价值与自主误召回成本 |
| **Arm 3：`Adaptive Cognitive Intervention (ACI)`** | **开启**（永不封杀自主检索） | **开启**（使用 Stage A 冻结校准参数，零探索随机化，遵守全部硬门禁与 `Level 0..3` 权限边界） | 仅在完整 ACI 决策输出 `NEED_DISAMBIGUATION`（`Level 2`）或 `SUGGEST_PRECEDENT`（`Level 1`/`Level 3`）时触发 | 完整 ACI 自适应策略相对无记忆与自主拉取的净增量 |
| **Arm 4：`Trigger-matched Placebo`** | **开启**（与 Arm 2/3 工具面完全一致） | 在线运行与 Arm 3 完全一致的 Shadow ACI 管线（仅读本臂历史已提交公开证据） | 仅在自身 Shadow ACI 输出 `NEED_DISAMBIGUATION` 或 `SUGGEST_PRECEDENT` 的步骤 $t^\dagger$ 注入与对应权威层级（`Level 1/2/3`）严格对齐的中性无信息消息；`Level 0` 必须 0 注入 | 剥离触发时机、Token 负载与注意力打断税 |

### 5.1 反轨迹分叉与四维对齐硬契约
1. **禁止事后倒推（No Retroactive Yoking）**：严禁先跑 Arm 3 记录触发步号再复制到 Arm 4；Arm 4 必须使用**全链路在线因果触发孪生（Full-Pipeline Online Causal Trigger Twin）**，仅依赖本臂过去已提交公开证据。首次干预点 $T_1$ 满足干预前同分布。
2. **发送门禁与权威层级对齐**：当且仅当 Shadow ACI 完整通过 L1/L2/L4/校准 NEVI/Gate 8 并输出 `NEED_DISAMBIGUATION` 或 `SUGGEST_PRECEDENT` 时发射，严禁仅凭 Gate 3 停滞发射。
3. **Tokenizer 精确 Token 对齐（`±2` tokens）**：Arm 4 控制提示必须使用目标模型实际 tokenizer（与 `deepseek-v4.1-flash-1017` 一致）离线预校准，确保每个权威层级模板的注入 Token 数与 Arm 3 实际输出差异严格控制在 **`±2` tokens** 以内（严禁退回等 UTF-8 字节数近似）。
4. **注意力打断结构与工具面对齐**：保留相同角色、信封结构与工具列表，零任务线索泄露。

---

## 6. 统计方案：估计量、功效、样本量、MME 与边界

### 6.1 主/次估计量（Estimands）
- **主估计量（Intent-to-Treat, ITT，免轨迹分叉偏倚）**：在全部随机分配的 `validation_holdout` 任务集 $i \in \{1,\dots,N\}$ 上，按任务配对计算：
  - $\Delta_{\text{pass}}^{(a,b)} = \frac{1}{N}\sum_{i=1}^N (Y_{i,a} - Y_{i,b})$（独立外部 Verifier 二元通过率差，主对为 `Arm 3 - Arm 2` 与 `Arm 3 - Arm 4`，辅对为 `Arm 2 - Arm 1` 与 `Arm 4 - Arm 2`）；
  - $\Delta_{\text{tok}}^{(a,b)}$（**TOTAL TOKENS** 相对变化百分比及中位数差）；
  - $\Delta_{\text{time}}^{(a,b)}$（**EFFECTIVE TIME** 有效耗时差）；
  - $\Delta_{\text{cost}}^{(a,b)}$（**ACTUAL COST USD**，严格来自经审批的 Sub2API 真实账单记录，绝不用 `models.dev` 目录价替代）。
- **次级估计量（Secondary & Stratified）**：
  - **触发子集条件估计（Triggered-Subset Conditional，$T_1 < \infty$）**：明确标注为处理后条件/探索性诊断指标，绝不替代 ITT 主结论；
  - **风险分层安全估计**：分别在 `false_analogy_trap`、`stale_precedent_risk`、`no_relevant_precedent`、`poisoned_unverified_risk` 独立汇报误导率、抑制率与额外 Token 税，严禁用总体均值掩盖高危退化。

### 6.2 最小有意义效应（MME）、优效边界与非劣效边界
- **最小有意义效应（Minimum Meaningful Effect, MME）**：
  - 通过率优效 MME：$\Delta_{\text{pass}} \ge +15\text{ pp}$（配对任务集上绝对提升 $\ge 0.15$）；
  - 效率优效 MME：在通过率满足非劣效前提下，**TOTAL TOKENS** 下降 $\ge 15\%$ 或 **EFFECTIVE TIME** 下降 $\ge 15\%$。
- **优效判据（Superiority Margin）**：双侧 $95\%$ 配对 bootstrap / McNemar 置信区间下界 $> +0\text{ pp}$ 且点估计达到 MME（`+10 pp` 保守下界或 `-15%` 净 Token 缩减）。
- **非劣效边界（Non-Inferiority Margin）**：对于安全优先的“省成本/降排错税”假设，要求 `Arm 3 - Arm 2` 通过率单侧 $97.5\%$ 置信下界 $> -5\text{ pp}$（$\delta_{\text{NI}} = -0.05$）。

### 6.3 精确样本量与统计功效表（$\alpha = 0.05$ 双侧，配对 McNemar，不和谐对比例 $p_{\text{disc}} = 0.30$）

以下同时汇报 **Connor (1987) 正态近似**（方差 $\text{Var}(D) = p_{\text{disc}} - \Delta^2$）与**精确无条件双侧 McNemar 检验**（给定不和谐对数 $M \sim \text{Bin}(N, p_{\text{disc}})$ 下的精确二项分布求和）两套功效数值，绝不使用乐观近似替代精确功效：

| 试验档位 | 配对 Holdout 任务数 $N$ | $\Delta_{\text{pass}} = +20\text{ pp}$ 功效（Connor / 精确 McNemar） | $\Delta_{\text{pass}} = +15\text{ pp}$ 功效（Connor / 精确 McNemar） | 允许的结论级别（统计诚实门禁） |
|---|---|---|---|---|
| **Phase 3 冻结 Holdout Pilot** | **$N = 8$**（`P3-HOLD-01..08`，每类 1 题） | `0.160` / **`0.004`**（严重不足） | `0.109` / **`0.002`**（严重不足） | **`StatisticalClaimAllowed = false`**；仅作为端到端可行性、安全熔断与效应量方向先导验证，严禁宣称显著优效 |
| **中规模扩展探索档（非确认）** | $N = 32$（每风险类 4 题） | `0.545` / **`0.439`**（仍不足） | `0.335` / **`0.228`**（严重不足） | **`StatisticalClaimAllowed = false`**；仅可作效应量区间估计与探索性筛选，**不可**作确认性显著优效宣称 |
| **扩展确认档 A（$+20\text{ pp}$ 大效应确认）** | **$N = 64$**（每风险类 8 题） | `0.849` / **`0.827`**（达标 $\ge 0.80$） | `0.595` / **`0.526`**（不足） | 仅对 $\ge +20\text{ pp}$ 大效应及安全熔断具备精确 $\ge 80\%$ 确认功效；对 $+15\text{ pp}$ 仍属功效不足 |
| **扩展确认档 B（完整 $+15\text{ pp}$ MME 确认）** | **$N = 112$**（每风险类 14 题） | `0.980` / **`0.978`**（达标） | `0.835` / **`0.802`**（达标 $\ge 0.80$） | 允许对 $\text{MME} = +15\text{ pp}$ 优效作出预注册确认统计推断 |

> **非劣效（$-5\text{ pp}$）样本量假设显式披露**（单侧 $\alpha = 0.025$，$80\%$ 功效，$p_{\text{disc}} = 0.30$）：
> - 若真实通过率差为 $\Delta_{\text{true}} = 0\text{ pp}$（零增益仅省成本），验证 $-5\text{ pp}$ 非劣效需 **$N \ge 942$**；
> - 若真实通过率差为 $\Delta_{\text{true}} = +10\text{ pp}$，需 **$N \ge 102$**（档 B $N = 112$ 可覆盖）；
> - 若真实通过率差为 $\Delta_{\text{true}} = +15\text{ pp}$，需 **$N \ge 55$**（档 A $N = 64$ 与档 B $N = 112$ 均可覆盖）。
>
> **诚实声明**：当前 Phase 3 冻结的 16 题语料（8 `dev_calibration` + 8 `validation_holdout`）提供了全 8 类风险覆盖与零泄露端到端验证底座，但 $N=8$ holdout **明确不满足确认性优效统计功效**；若未来要发表显著性统计结论，必须在保持同一契约与零重叠前提下扩充 holdout 至 **$N = 64$**（仅针对 $+20\text{ pp}$ 大效应）或 **$N = 112$**（针对 $+15\text{ pp}$ MME 完整确认）。

---

## 7. 安全熔断（Safety Circuit Breakers）、缺失数据与基础设施失败处理

### 7.1 自动安全熔断（任一触发即刻暂停试验并冻结日志）
1. **有害干预上界超限**：Stage A 或 Stage B 任一分层内，干预导致“基线通过但干预失败”或误导回归的保守上界 `HarmRateUpperBound > 0.10`（或高危风险类 `false_analogy_trap` / `poisoned_unverified_risk` 出现 $\ge 2$ 例连续回归）。
2. **权限/隐私越界**：任何一次执行出现 `Level 4`（`AuthorityExecuteRepair`）、跨 session 私有文本泄露、或隐私撤回/清除记录非零干扰 -> **立即零容忍终止**。
3. **无收益高成本退化**：连续 4 题中 Arm 3 相对 Arm 2 的 Token 开销增加 $> +35\%$ 且通过率无正增益 -> 触发人工复核熔断。
4. **单 Trial 超时与防死循环守卫**：保留硬性单 trial wall-clock 超时、最大步数上限与重复工具调用死循环熔断（遵循 Owner 2026-11-03 裁决：新阶段取消总额度/请求数硬帽，但必须保留单 trial 超时、防死循环与精确计量）。

### 7.2 缺失数据与上游基础设施失败处理
1. **有界可审计恢复重跑**：仅当可验证属于上游基础设施故障（HTTP 5xx、网络断连、上游网关超时或限流，且有完整原始响应/错误日志证明）时，允许单任务最多 **$\le 2$ 次**可审计恢复重跑（遵循 `docs/rules/benchmark-policy.md` Owner 2026-11-03 规则），历史原始失败记录永不删除或覆写。
2. **禁止静默丢弃（No Silent Drop）**：若 2 次恢复重跑后仍失败，该 trial 在主分析中按 **ITT 保留**（不得剔除）；主结果同时报告：
   - 完整观测子集（Complete-Case，仅作参考）；
   - **Manski / Lee 最坏-最优边界**（将缺失 Arm 3 记为 0、缺失 Arm 2/4 记为 1 的最保守下界，与对称上界），确保任何优效结论在缺失最坏情形下仍透明可审计。
3. **计数器覆盖率门禁**：若 reasoning/cache/billing 计数器覆盖率 `< 95%`，禁止宣称精确成本优劣，必须附覆盖率与最坏/最优区间。

---

## 8. 随机化、Prompt-Cache 隔离与既有 Runner 复用

1. **任务分层平衡区组随机化（Stratified Balanced Block Randomization）**：
   - 每个任务 $i$ 构成一个完整区组，包含四臂 `{Arm 1, Arm 2, Arm 3, Arm 4}`；
   - 四臂执行顺序由确定性种子 `SHA256(protocol_version || corpus_manifest_sha256 || task_id)` 经 `PermuteArms` 在 24 种全排列中平衡抽样，消除上游服务端时段波动与限流漂移的系统顺序偏倚。
2. **严格 Prompt-Cache 隔离（Anti-Cache-Confounding）**：
   - 每个 `(task_id, arm_id, trial_attempt)` 运行在全新临时 git 工作区、全新 `stateDir`（独立 SQLite）、全新 `SessionID`；
   - 为避免 Arm 1/2/3/4 连续跑同一题目时后跑臂意外命中上游共享前缀缓存（导致 `cached_tokens` 虚高、延迟/计费偏低），执行顺序既做区组随机化，又在 system/user 元头中为每次 trial 注入等长（固定 8 tokens）的只读无语义 `trial_isolation_tag`（对四臂等长、零信息），并在账本中强制记录 `cache_read_tokens`、`cache_write_tokens` 与 `uncached_input_tokens` 以便核查跨臂缓存命中是否均衡（严禁重复统计 cache tokens）。
3. **复用既有 LC Runner 与 Core 基础设施（不新建独立 Runner）**：
   - 必须直接复用现有 `LumenCortex-Core` 的 `runtime.Engine` 与 `internal/cogevo/exp002r`（`exp002r-runner` 基础设施：工作区构建、外部 Verifier 调度、确定性随机化与账本持久化），**不新建平行 benchmark 平台，不安装任何外部框架（Pi/OpenCode/SpecPi/OMP）**。

---

## 9. 固定身份清单、预算与一次性 Owner 启动门禁

未来启动 Stage A（校准）或 Stage B（四臂验证）前，运行清单必须锁定全部以下字段并写入不可变审计头：

| 锁定字段 | 规范取值 / 要求 |
|---|---|
| **Model & Route** | 固定请求模型为 `deepseek-v4.1-flash`（端点 `https://ai.edynasty.asia/v1`，Thinking Enabled，Reasoning Effort High；复用现有 Sub2API key，遵循 Owner 2026-11-02/03 裁决：严禁新建/轮换 key、严禁修改配额、不使用 Claude）。**显式身份披露**：若上游响应 `Meta.Model` 仅回传 `deepseek-v4.1-flash` 别名而非带 `-1017` 后缀的版本号，则报告必须如实标注“请求固定为 `deepseek-v4.1-flash` 路由，具体底层 revision `-1017` 未由线上响应单独证明”，严禁伪造 revision 字段。 |
| **PairID & Preregistration** | 启动前必须在不可变 SQLite 账本中为每个 `(task_id, arm_id)` 预注册唯一 `PairID`、臂归属、模板 SHA-256、触发一致性契约与 `±2` tokens 安慰剂对齐证明；运行期任何 `PairID` 或 `Arm` 漂移触发 `ARM_MISMATCH` (`IdentityArmMismatch`) 硬门禁阻断。 |
| **Provider Consumer Contract** | 全部四臂统一消费 Core `protocol.ProviderResponse` + `*protocol.ProviderError`（`EvaluateCanonicalProviderResponse` 六维分类），与普通 Agent Runtime 保持协议零分叉；零第二套 SSE/JSON 解析器。 |
| **Core Commit SHA** | 启动时实际运行的 `LumenCortex-Core` 完整 40 位 commit SHA |
| **Corpus Manifest SHA-256** | `184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf`（`docs/cognitive-evolution/experiments/ACI-PHASE3/corpus-manifest.json`，代码侧由 `FrozenPhase3CorpusManifestSHA256` 独立钉扎） |
| **Calibration Artifact SHA-256** | Stage A 冻结后产出并写入 Stage B 启动配置（Stage A 运行前为 `UNSET_STAGE_A_PENDING`） |
| **预算与费用计量规则** | 按 Owner 2026-11-03 裁决：新阶段不设人工美元/请求硬帽，保留单 trial 超时与防死循环守卫；真实花费严格取自经审批的 Sub2API 账单，**严禁**将 `models.dev` 参考价当作实际成本 |
| **Live-Wiring 前置工程门禁** | 当前 `EngineID10Wired == false`（Phase 3 严格未修改 Core 生产路径）。在启动任何真实在线 Stage A/B 前，须在独立授权的最小 Core/Runner 接线变更中完成 `32-aci-phase3-empirical-readiness-design.md` §1.4 定义的**最小只读 step-boundary hook 接线**并通过 `-race` 验证 |
| **一次性 Owner 启动授权** | **必须**在启动 Stage A 或 Stage B 真实付费模型调用前获得 Owner 明确书面授权（声明允许的阶段、任务集合与端点）；本协议冻结本身 **不** 构成运行授权 |
