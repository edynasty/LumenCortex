# 07 — L4：证据接地自适应学习与诊断-修复研究原型（Learning Architecture — DF-7 & DF-3）

- **状态**：`PHASE7_RESEARCH_PROTOTYPE_NOT_FROZEN`（**`DiagnosticRepairSchema` 内容与 `Beta-UCB` 均明确不冻结**，Owner §9 / `D-P5-5`；跨会话在线因果迁移严格保持 `UNPROVEN_OFFLINE_REQUIRES_EXP002R`）
- **原型代码**：[`internal/cogevo/eca/l4_learning.go`](../../internal/cogevo/eca/l4_learning.go)、[`internal/cogevo/eca/loop_min.go`](../../internal/cogevo/eca/loop_min.go)
- **回归测试**：[`internal/cogevo/eca/l4_phase6_test.go`](../../internal/cogevo/eca/l4_phase6_test.go)、[`internal/cogevo/eca/l3_l4_phase7_test.go`](../../internal/cogevo/eca/l3_l4_phase7_test.go)、[`internal/cogevo/eca/experience_deadlock_spec_test.go`](../../internal/cogevo/eca/experience_deadlock_spec_test.go)
- **Core 既有缺陷移交**：生产精确动作宏 9–16 步死结与失败步 origin 拒收已独立成文移交，零修改共享 Core 生产文件，见 [`19-core-defect-cog-experience-step-deadlock.md`](19-core-defect-cog-experience-step-deadlock.md)（`IDEP-P5-5`）
- **对应实验**：[`EXP-012`](experiments/EXP-012-phase6-remediation-validation.md) Part 5（取代 Phase 5 单模板硬编码 20 场景循环；冻结历史 [`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) 保持只读不改）

---

## 1. Owner §9 七概念严格分离台账（绝不混同参数化与真实迁移）

Phase 5 双审（`P5-L4-01..15`、`F4-1..4`）与 Owner §9 强制要求：**必须严格区分以下七个独立概念，禁止将正则路径替换或单模板自匹配包装为“真实跨任务迁移”或“真实多因消歧”**。

| 序号 | 概念（Owner §9） | Phase 6 原型定义与边界 | 当前离线验证状态（严禁夸大） |
|---:|---|---|---|
| 1 | **模板参数化（Template Parameterization）** | `sanitizeAndParameterize` 将具体路径替换为 `{target_file}` / `{workspace_path}` | **仅正则/格式契约验证**（不等于学习或迁移） |
| 2 | **同症异因消歧（Same-Symptom Different-Cause Disambiguation）** | `deriveObservedCueFeatures` 跳过 `[project]` 等通用表头提取高辨识度特征行；`EvaluateDisambiguatingProbe` 对称净化 + 词边界匹配（消 `case_1` ↔ `case_10` 碰撞） | **离线特征与跨样例反例已验证**（`EXP-012` Part 5 含真实 F1 同症对 + 异构多因套件；仍非在线模型实测） |
| 3 | **过期经验降级（Stale Experience Degradation）** | 失败反例将 `State` 置为 `SchemaNeedsRevision` 并追加词元归一化 `AvoidWhen`；`EvaluateDisambiguatingProbe` 强制拒收非活跃态（`needs_revision`/`rejected`/`low_utility_advisory`）并经 `MinimalLoopCoordinator` 回流抑制未来 L3 推送 | **离线闭环已验证**（`AvoidWhen` 支持空格/连字符变体且不过度阻断 `_v2`/`.v2`；空上下文零污染） |
| 4 | **跨任务晋升（Cross-Task Promotion）** | `PromoteCrossTaskStrategy` 要求 $\ge 2$ 条领域执行笔记同时满足：非泛化领域错误类（拒 `exit status #`、`note text must be`、`command not found`）、不同 `TaskID` + 不同 `TaskFingerprint`、不同 `SessionID` + 不同 `LineageRoot` | **离线防伪造边界已验证**（仍非真实跨仓库收益证明） |
| 5 | **模型先探针再修复遵从（Probe-Before-Repair Compliance）** | 收到提示后，模型是否真正先执行只读探针再决定是否应用修复 | **`NOT_TESTED_OFFLINE`（待 `EXP-002-R` 在线实测）** |
| 6 | **真实任务迁移净收益（Real Task Transfer）** | 跨真实仓库与任务流的解决率、步数与成本净改善 | **`NOT_TESTED_OFFLINE`（待 `EXP-002-R` 在线实测）** |
| 7 | **经验选择与因果归因（Experience Selection & Causal Attribution）** | `Beta-UCB` 保持 `NOT_FROZEN` 研究反例；在 `EXP-002-R` 证明“推送先例”存在真实净收益之前，生产候选路径仅保留先例定位符与 `attention.Resolve` 闭合笔记 | **`DEFERRED / NOT_FROZEN`**（仅保留合成反例对比） |

---

## 2. Phase 6 算法与安全修订（完整响应 `P5-L4-01..15` 与 `F4-1..4`）

全部实现于 [`internal/cogevo/eca/l4_learning.go`](../../internal/cogevo/eca/l4_learning.go) 与 [`loop_min.go`](../../internal/cogevo/eca/loop_min.go)，并经红→绿单测验证（[`l4_phase6_test.go`](../../internal/cogevo/eca/l4_phase6_test.go)）：

1. **结构化线索提取与词边界匹配（`P5-L4-01` / `F4-1`）**：
   - `deriveObservedCueFeatures` 显式跳过 TOML/INI 节头（`[project]`）、裸括号/分隔符与注释行，优先提取具辨识度的诊断/依赖/环境赋值行（`ExpectedCueFeatures`）；两份同以 `[project]` 开头的真实 `pyproject.toml` 不再发生交叉误匹配；
   - `containsWithTokenBoundary` 在标识符起止位置强制校验词边界，彻底消除 `case_1` 与 `case_10..19` 的前缀碰撞。
2. **强制真实观测探针、拒绝合成线索（`P5-L4-03`）**：
   - `DisambiguatingProbe` 新增 `ProbeObserved bool`；当 `ep.ProbeIdx < 0` 或探针输出仅含无辨识度样板行时，`SynthesizeSchema` 与 `Validate()` 统一返回 **`ErrUnobservedProbe`**，彻底消除 `FailureStage_diagClass` 合成占位线索（Phase 5 F1 中 16/17 条）。
3. **对称路径净化（`P5-L4-04`）**：
   - 统一经 `normalizeProbeLine` / `normalizeProbeOutput` 对 `ExpectedCue` 与运行期 `actualProbeOutput` 施加完全一致的绝对路径脱敏与空白归一，`VIRTUAL_ENV=/opt/venv/py312` 稳定自匹配。
4. **过期状态门控、空上下文防污染与 `AvoidWhen` 词元归一（`P5-L4-05` / `F4-2`）**：
   - 新增 `sanitizeOptionalText`（空串返回 `""`），彻底杜绝空 `distinguishingContext` 向 `AvoidWhen` 污染字面量 `"parameterized_step"`；
   - `EvaluateDisambiguatingProbe` 强制拒收 `SchemaNeedsRevision`、`SchemaRejected`、`SchemaLowUtilityAdvisory`（即使上下文未命中 `AvoidWhen`）；
   - `avoidWhenMatches` 采用“复合标识符子词元全等 OR 连续空格词序列全等”规则：守卫 `offline_airgap_mirror` 可拦截 `offline airgap mirror` 与 `offline-airgap-mirror`，同时**绝不过度阻断** `offline_airgap_mirror_v2` / `offline_airgap_mirror.v2`。
5. **高危宿主门控与同血缘重试防自证（`P5-L4-06`）**：
   - `canonicalSessionLineage` 剥离 `#retry`/`:retry`/`/retry` 后缀，`s_origin#retry` 不再自证 `s_origin`；
   - 新增 `ApplyInterventionalFeedbackWithPolicy`（显式 `HostApproved bool`）：凡 `RequiresHostGate == true` 的高危 Schema（如 `git reset --hard`）在 `HostApproved == false` 时**永不自动晋升为 `SchemaValidated`**。
6. **扩展高危破坏性命令覆盖并导出独立分类器（`P5-L4-08` / `F4-3`）**：
   - 导出 `ClassifyRepairRisk(monitor.Call)` 支持不依赖片段提取直接验证；
   - 覆盖全部 Phase 4 具名形式 + Opus `P5-L4-08` 12 类漏检形式（`find -delete`、`truncate`、`git clean --force`、`git switch --discard-changes`、`dd of=`、`: > file`、普通 `rm`、`/bin/rm`、`shutil.rmtree`、`git push +refspec`、`rsync --delete`、`shred`）+ Astra `F4-3`（`mv`、`sed -i`、`perl -i`）。
   - **安全边界声明**：正则风险分类仅作 Schema 标注与晋升门控的纵深防御，**Core 工具策略与宿主审批门才是唯一权威执行安全边界**。
7. **拒绝只读 Shell 命令被误提为修复步骤（`P5-L4-15`）**：
   - `ExtractContrastiveEpisode` 新增 `isReadOnlyRepairCommand`，拒绝 `ps | grep`、`dpkg -l`、`ls`、`git status`、`pip list` 等只读检查命令被充当修复动作。
8. **诚实声明 Core 投影的非无损边界（`P5-L4-09`）**：
   - 删除 `ToExperienceProposal` 文档中失实的“无损（losslessly）”宣称，新增 `ProjectToExperienceProposal()` 显式返回 `Lossless: false`、`OmittedFields`（`risk_level`, `requires_host_gate`, `lifecycle_state`, `counterexamples`, `provenance_sessions`, `posterior`, `probe_observed`, `expected_cue_features`）以及 `RequiresCleanOriginTrace: true`（对应 Core `runtime/experience.go:210`）。
9. **删除失灵的绝对阈值 `UCB(1.28) < 0.35`（`P5-L4-10`）**：
   - 彻底移除绝对 `0.35` 阈值（避免错伤难题高提升策略、漏报易题有害策略）；`SchemaLowUtilityAdvisory` 仅在显式提供同难度层 `NullArmBaselineMean` 且 `exposures >= 6` 且 `UCB(1.28) < *NullArmBaselineMean` 时触发，并继续保持零自动删除。
10. **Tier-4 跨任务晋升防伪造（`P5-L4-07`, `P6-AUD-L4-04`）**：
    - `PromoteCrossTaskStrategy` 拒绝同会话挂双任务、同 `TaskFingerprint` 别名、泛化错误类（`exit status #`、`command not found`）及非领域契约错误（`note text must be`）；Phase 7 新增 `canonicalTaskFingerprint` 在 `TaskFingerprint == ""` 时剥离 `@trial`/`#retry`/`-trial`/`-retry` 等试验后缀，阻止 `"fix-scipy"` 与 `"fix-scipy@trial2"` 伪造跨任务晋升。
11. **Phase 7 Astra 审计根因修复（`P6-AUD-L4-01..07`，`l3_l4_phase7_test.go`）**：
    - **`P6-AUD-L4-01`（P1 真实 `CORPUS-F1` 自匹配修复）**：`deriveObservedCueFeatures` 改用 `cutUTF8TokenBoundary` 按 UTF-8 与 ASCII 标识符词边界截断（不再把 `"Allen"` 截成 `"Alle"` 导致 `containsWithTokenBoundary` 拒收），真实 `CORPUS-F1` 唯一探针 Schema 自匹配由 `0/1` 恢复至 `1/1 (100%)`；
    - **`P6-AUD-L4-02`**：`classifyStructure` 将裸切片 `ef[:48]` 替换为 `cutUTF8Head(ef, 48)`，消除跨第 48 字节多字节 UTF-8 rune 损坏；
    - **`P6-AUD-L4-03`**：`ContrastiveEpisode` 新增 `LineageRoot`、`DiagnosticRepairSchema` 新增 `OriginLineageRoots`、`canonicalSessionLineage` 增加 `-retry`/`_retry` 剥离，阻止同 `LineageRoot` 兄弟子代理与 `-retry2` 绕过独立性检查；
    - **`P6-AUD-L4-05`**：`Validate()` 与 `EvaluateDisambiguatingProbe` 强制校验 `readProbeTools[s.Probe.Tool]`（拒收 `Tool:"bash"`）；`ToExperienceProposal`/`ProjectToExperienceProposal` 拒收 `SchemaRejected`/`SchemaNeedsRevision`/`SchemaLowUtilityAdvisory`/空状态（返回 `ErrIneligibleSchemaState`）并在投影结构体显式暴露 `LifecycleState`/`RiskLevel`/`RequiresHostGate`/`EligibleForDirectApplication`；新增执行期选择器 `SelectApplicableSchemaForExecution` 严格要求 `SchemaValidated` 与高危 `hostApproved=true`；
    - **`P6-AUD-L4-06`**：`reDestructiveRepair` 补齐 9 种漏检 CLI 变体（`git push <remote> --force/-f/--force-with-lease`、`git clean -d -f`、`sed -Ei/--in-place`、`chmod --recursive`、`find ... \| xargs rm`、`wget ... \| sh`）；
    - **`P6-AUD-L4-07`**：最高分特征行上限由 `2` 扩至 `4` 以区分第 3 行差异配置；`VerifiedSuccess == true` 路径不再跳过 `exposures >= 6` 相对 `NullArmBaselineMean` 审查。明确记录已知局限：对称绝对路径脱敏（`{path}`）会在同键名不同绝对路径之间折叠，仍属未冻结研究边界。

---

## 3. 为什么 `Beta-UCB` 保持 `NOT_FROZEN`（修正 `F4-4`、`P5-L4-11`、`P5-L4-13`）

`SimulateBetaUCBFailureModes` 已按 Phase 6 双审意见全面修正为**合成世界反例套件**（非语料或真实模型证据）：

1. **真正配对 RNG 对比与自适应提升偏差（`F4-4` / `P5-L4-13`）**：
   - 消除 Phase 5 `4*trials` vs `2*trials` 的 RNG 消耗错位：每个随机种子预先一次性生成同一份 `(worldEasy[t], worldU[t])` 序列，同时喂给固定 $z=1.5$ 与 anytime $\sqrt{2\ln t}$；
   - 在配对 50 种子（`baseSeed=20261202`, `trials=400`）上：固定 $z$ 错选 **`5/50`（10.0%）**（撤回 Phase 5“首败一次即永锁”的不实叙事，实际为前若干次坏抽样导致上界低于 Null 停止探索），anytime 正确 `50/50`；
   - 明确披露：`InterventionalUCBAt` 是正态近似启发式（非 Kaufmann 分位数 Bayes-UCB），且自适应采样本身存在向上提升估计偏差（50 种子均值 **`+0.2138`** vs 真实混合提升 **`+0.1500`**，Nie et al. 2018）。
2. **多种子非平稳漂移分布区间（`F4-4`）**：
   - 取代 Phase 5 单种子报告，对全部 50 种子测量后半段漂移滞后：退化臂拉取占比均值 **`41.07%`**（**`p5 = 20.50%`**, **`p95 = 68.00%`**），证明平稳 `Beta-UCB` 在代码库演化下显著滞后。
3. **按方案（Per-Protocol）偏差 vs 随机化意向治疗（ITT）（`P5-L4-11`）**：
   - 当真实提升为 **`0.00`** 的安慰剂提示被模型选择性地在 85% 简单题采纳、15% 难题忽略时：仅按 `repairAttempted` 更新的按方案后验均值被严重高估至 **`0.8151`**（基线 `0.60`），朴素“采纳 vs 忽略”差值约 `+0.42`；而随机化提供下的意向治疗（ITT：`offered vs not-offered`）差值为 **`-0.0007`**（无偏收敛至 `0.00`）。
   - **架构结论**：在存在模型选择性采纳的 Agent 场景中，绝不可直接用按方案 `repairAttempted` 后验作为自动经验选择器；任何未来收益评估均须以随机化提供（ITT）+ 每签名显式 Null 臂为前提，且需 Owner 单独审批。

---

## 4. 安全不变量与近期简化边界

- **近期简化原则**：在 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) 证明“推送先例定位符”带来真实任务净收益之前，暂停继续扩展复杂 Schema 生命周期或自动 Bandit 选择器；聚焦验证最小闭环（先例定位符 + `attention.Resolve` 闭合笔记 + L2 冲突反馈抑制）。
- **安全不变量**：(1) 零第二套学习存储；(2) 高危修复强制 `RequiresHostGate=true` 且无 `HostApproved=true` 永不转正（Core 工具策略为权威执行门）；(3) 零自动删除/剪枝；(4) 反例会话完整纳入合取隐私血缘；(5) 容量超限时显式返回 `ErrProposalCapacityExceeded`，绝不静默截断；(6) **血缘缺失 fail-closed 晋升边界（`P6-AUD-L4-03`）**：当 `SynthesizeSchema` 缺少显式来源 `LineageRoot`（`HasExplicitOriginLineage == false`）或 `ApplyInterventionalFeedbackWithPolicy` 省略 `fb.LineageRoot` 时，自动晋升 `SchemaCandidate -> SchemaValidated` 一律 fail-closed 拒绝，防止未知血缘兄弟会话误自证。
