# 06 — L3 注意力控制、执行监测与 DF-3 闭环反馈（Phase 6 收敛版）

- **状态**：`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`（`DF-3`、`DF-4`；**具体门控参数与控制臂不冻结**，留待 `EXP-002-R` 在线配对分叉验证；待 Carbon & Astra 独立审核）
- **核心代码与测试**：
  - [`internal/cogevo/eca/l3_metacog.go`](../../internal/cogevo/eca/l3_metacog.go)（执行监测、域内重复失败判定、统一 `ExcessInfoNats` 特异性门、L2 否定反馈消费、Locator-only 提示发射）
  - [`internal/cogevo/eca/loop_min.go`](../../internal/cogevo/eca/loop_min.go)（`MinimalLoopCoordinator` 持久会话状态、`BuildPrecedentFromNavAtTime` 时间因果守卫与代际根排除、真实失败驱动 Edge 4、闭合笔记 `HintID` 归因与回写 L1 检索）
  - [`internal/cogevo/eca/l3_loop_phase6_test.go`](../../internal/cogevo/eca/l3_loop_phase6_test.go)、[`internal/cogevo/eca/l3_l4_phase7_test.go`](../../internal/cogevo/eca/l3_l4_phase7_test.go)

---

## 1. 诚实定位（Execution Monitoring + Advisory Control，非过度宣称的“元认知”）

按 Phase 5 双审意见（Opus `P5_L3.md` Q8）与 Owner §7：
- L3 当前监测的是**可观测工具调用轨迹与 Core 校验记录**（而非模型内部隐含置信度），并提供**默认软辅助（soft advisory）**，绝不引入未经授权的强制中断或完成门禁；
- **NEVI 仅保留为理论估计量（research estimand）**：离线语料无法识别反事实决策收益，代码与实验不把任何常数阈值或代理分值包装为已校准的 NEVI 因果收益（`ProxyCalibrated = false`）。

---

## 2. Phase 6 / Phase 7 根因修复台账

| Finding ID | 原问题 | 根因修复（Phase 6 + Phase 7） |
|---|---|---|
| `P5-L3-05`, Astra `F3-5`, **`P6-AUD-L3-01`** | Shell 只读判定双向失准：Phase 6 修复了简单只读命令后，仍漏检 `LANG=C ls`/`/bin/ls`/`(ls)`/`ps aux \| grep`/`dpkg -l`/`pip list`，且误将 `env PYTHONPATH=. pytest`、多行 `"cd /app\npytest"`、`find . -delete`、`git branch -D` 判为只读 | Phase 7 新增 `isReadOnlyShellSegment` 并按 `\r?\n` 同步切分：剥离括号、环境变量赋值、`/bin/` 路径与 `env` 包装器（仅裸 `env` 为只读），纳入 `ps`/`dpkg -l`/`pip list`，并将 `find -delete/-exec` 与 `git branch -D` 纳入 `reECAMutate`；L4 `isReadOnlyRepairCommand` 统一复用 `isReadOnlyOrNoopShell`（`TestPhase7L3_P6AUDL301_ReadOnlyShellBidirectionalAndL4Parity`） |
| `P5-L3-06`, `P5-L3-12`, **`P6-AUD-L3-03`** | 特异性门口径与算符不一致，且 `l3_metacog.go:221` 仍导出 `ArmNEVIProxyGate` 别名 | 统一口径为 **L1 `ExcessInfoNats`**，算符统一为 `>=`（`SpecificityThresholdFirst=14.4`、`SpecificityThresholdRepeat=8.31` 明确标注为未校准启发式起点）；Phase 7 **彻底删除 `ArmNEVIProxyGate` 别名**并将历史 `cmd/eca-exp` 迁移至 `ArmSpecificityThresholdGate` |
| `P5-L3-07` | `isRepeat` 放宽至所有病因与 `ConsecFails`，单次 `note_write` 拒绝或 `ls` 失败导致下一个域失败误标重复，在 R1 成功会话触发 71% | 恢复 `isRepeat` 严格限定于域执行失败（`EtiologyDomainExecution` 的 `DomainClassFails >= 2 \|\| DomainEntityFails >= 2 \|\| ConsecDomainFails >= 2`），同时维持 `ErrorEtiology` 不做抑制门（`OPUS-ECA-24`） |
| `P5-L3-13`, Astra `F3-4` | `06:64` 无依据宣称后两臂被抑推送（85/106）包含可复用线索；`ablationDrop` 错作反事实收益 | **撤回该未测宣称**；明确 `etiologySuppressionAblationDrop` 仅为离线描述性上界计数，非反事实因果估计 |
| `P5-LOOP-01` (**P1**) | "四边闭环"实际开环：结果不回流至未来 L3 决策，笔记不入检索，L2 冲突不抑推送 | 新增 `MinimalLoopCoordinator` 真正闭合两条 outcome→决策反馈边：(a) Edge 4 L2 `Conflicted`/`Stale`/`PrivacyWithheld` 判定经 `RecordL2Feedback` 写入 `SuppressedClaimKeys`，后续会话 `Decide` 自动抑制推送（`SuppressedByL2=true`）；(b) Edge 3 闭合的 `PrecedentEpisodeNote` 经 `EpisodeNoteToCorpusSession` 回写 `NavIndex`，被后续会话通过 L1 检索命中（`TestPhase6Loop_P5Loop01...`） |
| `P5-LOOP-02`, `P5-L4-12` | Edge 4 只要 `counterexampleObsSeq > 0` 即触发并伪造快照，误用通过调用 seq 14 `"4 passed"` 当反例 | 新增 `EmitL2CounterexampleFromCall` 严格要求 `obsCall.Outcome == monitor.Failed && obsCall.Seq > 0`，`RunClosedLoopStep` 强制消费调用方传入的真实 `*EvidenceSnapshot`（缺省 fail-closed） |
| `P5-LOOP-03`, `P5-ARCH-03` | 每步新建 `L3SessionTracker` 导致 LD-13 去重与 `MaxPushes` 跨步失效 | `MinimalLoopCoordinator.SessionTracker` 跨步持久持有每会话 `L3SessionTracker`，不重放已观测步并严格去重（生产归属登记于 `14-core-2.0-integration.md` `IDEP-P5-4`） |
| `P5-LOOP-04` | 同代际排除比较 `SessionID` 而非 `LineageRoot` | 统一解析 `lineageBySession[activeSession.ID]` 传入 `BuildPrecedentFromNavAtTime` 与 `L3SessionTracker`，彻底排除同代际兄弟分叉 |
| `P5-LOOP-05` | `CloseEpisodeNote` 恒传 `""` 生成固定模板且无 `HintID` 归因 | `CloseEpisodeNoteWithMeta` 显式记录 `TriggeredHintID` 与 `AuthoredByModel`（区分真实模型作者解释与回退模板） |
| `P5-LOOP-06`, **`P6-AUD-LOOP-01`** | Edge 1 在 `sessionEndTime` 为零时未检 `Thread.Status` 即回退 `UpdatedAt`，放行 `Status=="running"` 未结束会话；无状态旧入口 `RunMinimalClosedLoopStep` 易误用 | Phase 7 新增 `isTerminalSessionStatus` 白名单（仅 `completed`/`failed`/`closed`/`interrupted`/`canceled`/`done` 允许回退 `UpdatedAt`，严格拒收 `running`/`created`/空态）；旧无状态入口重命名为 `DeprecatedStatelessClosedLoopStep`（`TestPhase7Loop_P6AUDLOOP01_RunningSessionTemporalGuard`） |

---

## 3. 单因子实验臂定位（对齐 `EXP-002-R`）

- 历史离线六臂矩阵（`no_intervention`、`active_pull`、`error_pull_prompt`、`first_fail_push`、`repeat_fail_push`、`specificity_threshold_gate`）中后三臂同时改变多个因子，仅作为离线流量盘点，**绝不作为因果效果证据**；
- 在 `EXP-002-R` 配对分叉实验中（见 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md)），采用严格单因子设计：**两组保持完全一致的主动 Recall 能力**，唯一自变量为是否注入 Locator-only 先例推送（主对比）及等字节安慰剂（次要灵敏度对比）。
