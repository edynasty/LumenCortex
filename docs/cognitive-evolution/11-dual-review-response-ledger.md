# 11 — 双审查统一响应台账（Astra 6.1 × Carbon Independent Audits）

- **状态**：`ACTIVE`（Phase 4 ECA 整合基线，`research/cognitive-eca`）
- **覆盖审查基线**：
  - 核心生产基线：`LumenCortex-Core` `main@d0e631d4830ee82b2f1e91bc1367e8b1915928da`
  - 原认知研究基线：`research/cognitive-evolution@ae33f58ab989bd7b2dd4e3259d9bd65f4096c190`（tree `f90e8579cc43a9ccbf2610caa61d6e35bff4364f`）
  - **Astra 6.1 独立审计包**：11 份报告、18 项 Finding（`CE-01`–`CE-18`，2 P0 / 9 P1 / 7 P2），只读留存于 `wt/cognitive-evolution-astra-audit-ae33f58/docs/reviews/cognitive-evolution/astra/`（历史原件未作任何改动）
  - **Carbon 独立理论审查包**：8 份报告 + `C-AUDIT-0 / C-EXP-1..4`，只读留存于 `review/cognitive-evolution-carbon-ae33f58@863df4fa`（历史原件未作任何改动）

> **科学诚实与自我挑战原则**  
> 本台账不仅逐项吸收并响应 Astra 与 Carbon 的全部发现，而且**主动纠正 Carbon Phase 3 自身报告中的理论超前推断与文档偏差**（见第 3 节）。任何由主实施者提出的理论（ECA、NEVI、RecheckDNF、瞬态 TTL 提示槽、Diagnostic-Repair Schema）均被视为**待证伪假设**，绝不默认成立。

---

## 1. Astra 6.1 全部 18 项 Finding（`CE-01`–`CE-18`）逐项响应台账

| ID | 级别 | 核实结论 | 独立复核与根因判断 | Phase 4 处置动作与验证门 |
|---|---|---|---|---|
| **CE-01** | **P0** | **CONFIRMED** | 历史 7 组 TB2 DB/WAL/SHM 在 2026-12-02 02:55Z 非只读查询事件前的原始字节状态永久不可据此后快照认证；6 组已导出 288 条消息与 122 个步骤核对一致，第 7 组仅核对末条；无证据要求改动正式 TB2 Raw Reward。 | **保留原件为 `UNVERIFIABLE`，绝不篡改历史清单或 Reward**；在 `13-experiment-methodology.md` 固化“严禁在 live 证据目录打开可写 SQLite；历史事件前字节永久标注 `UNVERIFIABLE`”铁律。 |
| **CE-02** | **P1** | **CONFIRMED** | 原 FNV 低位在 14/14 具名任务上互补反转；35 组 lineage 跨 trial、31/33 组跨 split；OMP 按 mtime 选择未冻结于 `MANIFEST.sha256`；且已被观察修改过的 test 集不再是独立确认性 holdout。 | **已修正并降级定性**：将既有 F1 dev/test 全部降级为**回顾性诊断集（Retrospective Diagnostic）**，严禁再在 F1 test 上调参并宣称独立确认；在 `13-experiment-methodology.md` 与 `EXP-010` 要求冻结有序文件列表 + 纳秒 mtime + lineage 连通分量整组留出。 |
| **CE-03** | **P1** | **CONFIRMED** | 实证复现成功：`Unit.Locator()` 仅记 `session#seq`，同一 assistant 行并行多调用碰撞；乱序结果下 `GranularitySession` 末 `LastSeq` 截断；更重要的是 `EvLocated` 检查 64 KiB 全文而真实 `read_thread` 截断为 4 KiB（命中 ≠ 可见！）。 | **双步修复**：（1）独立 bugfix 提交在 `sessionlog/unit.go` 新增 `CallID`/`Ordinal`/`ResultSeqs`/`ExactLocator()` 并修正 `LastSeq` 极大值（回归测试 `TestParallelCallExactLocatorAndSessionMaxSeq`）；（2）在 ECA L1（`eca/l1_navigator.go`）建立端到端 `Query→Locate→Authorize→Read(4KiB)→Interpret→Verify` 评估器并对比居中窗口读 vs 头部截断读。 |
| **CE-04** | **P1** | **CONFIRMED** | `ABSTAIN` 仅查完整规范化原句 `cd.atom` 不在 eval，不查抽样词与语义等价答案；F1 TB2 test 全部 300 负例仅出自 1 个任务；`FalseHit` 仅为“无整句匹配仍返回”的代理指标。 | 降级 `H-ABS-1` 口径为“流量/成本代理门”，在 `EXP-010` 中引入**跨多任务留出 + 词/同义/否定/数字硬负例**，不再把 `FalseHit` 宣称为通用幻觉率。 |
| **CE-05** | **P2** | **CONFIRMED** | `RealQueries` 与 `exp006Queries` 单轮复用同一 PCG 流，新增 ERR 候选会扰动 CMD 抽样，违背 `LD-08`。 | **独立 bugfix 提交已修复**：在 `cmd/retrieval-exp/{queries,exp006}.go` 引入 `typeRNG(seed, tag)` 为每类查询派生独立确定性随机流（回归测试 `TestSeparateRandomStreamsPerQueryType`）。 |
| **CE-06** | **P1** | **CONFIRMED** | `corpus/lc.go` 漏检 `mrows.Err()`；同 session 内 ToolCall ID 重用（F1 实测 10 次）被单键 map 覆盖；两个均真实执行（`Ran=true`）的前驱 A/B 产生相同内容键时，第 3 会话 C 被静默归属 A。 | **独立 bugfix 提交已修复**：补齐 `mrows.Err()` 检查；在 `corpus/lineage.go` 新增 `Ambiguous(session, id)` 追踪多独立执行源，遇到歧义时 fail-closed 不静默归属（回归测试 `TestAmbiguousMultiProducerLineage`）。 |
| **CE-07** | **P2** | **CONFIRMED** | `Monitor.Observe` 遇 `OK` 不清零（`Failed → OK → Failed` 仍误报 level-2）；`Denied` 未执行调用仍计数；且 `monitor.readOnly` 漏标 `search_text` 等 8 个只读工具。 | **独立 bugfix 提交已修复**：补全 `readOnly` 工具表；修正 Python 异常尾行与 Go `--- FAIL:` 提取；新增 `Mode{ResetOnOK, IgnoreDenied}`（回归测试 `TestAuditFixesReadOnlyResetAndGoPythonClass`）。同时在 ECA L3 中明确区分正常迭代修复与真正停滞。 |
| **CE-08** | **P1** | **CONFIRMED** | `attention.Resolve` 未检 `c.Batch > calls[p].Batch`，导致同一 assistant 批次并行发出的兄弟调用被误判为“观察失败后的 3 步自解”（OMP 30 fast 中占 2 例）；且失败的 mutating 调用会覆盖真实 `Change`，`ArmTop1` 的 `p.Res` 恒空。 | **独立 bugfix 提交已修复**：在 `attention/attention.go` 强制跨批次 `c.Batch > calls[p].Batch`、仅成功 `OK` 的 mutating 调用可更新 `Change`，并为 `ArmTop1` 填充 `p.Res`（回归测试 `TestResolveExcludesSameBatchSiblingAndFailedChange`）。 |
| **CE-09** | **P1** | **CONFIRMED** | `belief.direct` 对 `Obs` 仅查 `!Revoked`，空支撑集与指向从未存在 `session#99` 的孤儿观察均判 `Applicable`；且 `belief.Recheck` 合取语义无法表达独立多源支持。 | 在 ECA L2（`eca/l2_epistemic.go`）全面重构：引入显式存在性与授权检查 `WorldExistence`（空支撑/未观测源返回 `Unknown/Unsupported`，绝不返回 `Applicable`），并与**隐私撤销传播义务严格解耦**（详见第 6 节及 `09-belief-revision.md`）。 |
| **CE-10** | **P1** | **CONFIRMED** | `EXP-008` 双 judge 在 TB2 上严重分歧（`37/40` vs `19/40`，$\kappa = 0.137$，40 项仅 12 个先例）；`renderTop` 与 `Render` 格式未盲化；`top1` 与 `design` 同时改了 $k$、过滤与渲染，未做三门独立消融。 | **全面采纳**：不再宣称 `EXP-008` 已证实推送精度或三门各自因果归因；在 `EXP-010` 中对病因门、因果关联门、重复门做独立消融，并在 `EXP-002-R` 中强制同模板盲化与 6 臂解耦对照。 |
| **CE-11** | **P0** | **CONFIRMED（生产硬阻塞）** | 通过 `AfterToolCall` 向 `ToolResult.Content` 拼接跨会话正文没有 `sessionSourceEdges` 血缘边，源会话 `Revoke` 不传递到读者，不带源 ID 的副本在 `PurgeSession` 后残留在 DB；同时还破坏 `ReceiptNotes` 严格 JSON 校验。 | **列为最高级生产硬阻塞（ID-10 保持 BLOCKED）**：设计独立的**类型化认知提示通道（Typed Cognitive Hint Channel，`08-typed-cognitive-hint-channel.md` + `eca/hint_channel.go`）**，强制携带显式 `SourceSessionIDs`、原子写入来源边、禁止篡改 `ToolResult.Content`、并验证 `Revoke/Purge/Compaction/Cache` 四重闭环。 |
| **CE-12** | **P1** | **CONFIRMED** | `EXP-002` 当前仅是提案文本而非冻结可执行清单：24×30=720 是假设而非硬门限；`$6.264` 是峰价估算；`bench002_proxy.py` 的 `uncapped` 模式拒绝 `request_limit`；缺 arm 接线、V1–V3 manifest 与 scripted dry-run。 | **保持 `EXP-002` 为 `NOT_READY`**；在 `EXP-002-R-cognitive-control-and-learning.md` 建立完整准入门清单（含第 721 请求硬拒断代理设计、独立恢复计数、零网络 scripted dry-run 与 Owner 独立审批前提），本阶段零付费模型调用。 |
| **CE-13** | **P2** | **CONFIRMED** | `belief/graph.go` 中 `slices.Contains(comp, x)` 在 $n$ 节点环上退化为 $O(V^2)$；`sessionlog/index.go` 全量排序为 $O(P + M \log M + S \log S)$ 而非文档声称的 $O(P + M \log k)$；且无并发读写/fence 原子切换协议。 | **独立 bugfix + L1 原型已修复**：`belief/graph.go` 已改用 `inComp` 哈希集达到真 $O(V+E)$；文档修正真实复杂度边界；ECA L1 原型采用不可变代际指针 `atomic.Pointer` 在 fence epoch 切换时原子替换（通过 `go test -race` 验证）。 |
| **CE-14** | **P2** | **CONFIRMED** | `cmd/retrieval-exp/embed.go` 仅校验数组长度，不校验有序 unit/query 文本与模型权重哈希；合成向量的 731 条 unit 文本已与 `6717dda` 导出漂移。 | 在 `13-experiment-methodology.md` 规定所有外部特征/向量缓存必须绑定有序文本+查询+模型权重 SHA-256 manifest 并 fail-closed；本阶段维持 `LD-03`（不把稠密向量作主检索器）。 |
| **CE-15** | **P2** | **CONFIRMED** | `sessionlog/unit.go` 使用 `json.Unmarshal` 到 `any`（`float64`），使 `9007199254740992` 与 `9007199254740993` 折叠为同一字符串。 | **独立 bugfix 提交已修复**：改用 `json.NewDecoder` + `UseNumber()` 无损保留精确整数与指数表示（回归测试 `TestLosslessLargeIntegerIdentifiers`）。 |
| **CE-16** | **P2** | **CONFIRMED** | `split_lists.py` 的 `either@1` 拥有两次首位机会（与单路 `fused@1` 不对称）；`fused` 按 `max(bytes_i)` 计字节低估真实序列化开销；`lcRecall` 离线模拟未含真实工作区过滤与实时时钟。 | 修正 `05-memory-architecture.md` 与 `decisions/README.md` `D-01` 的结论边界：保留双层/三级导航为方向，**撤回“永久禁止一切融合”的过度推论**，在 `EXP-010` 中按严格等总可见字节与真实 4 KiB 读页对比单路与多路导航。 |
| **CE-17** | **P1** | **CONFIRMED** | `EXP-005` 仅对成功写入的 `NoteVersion` 打分（170/72 次带 cite 请求仅留住 25/17），非 Git、绝对路径、目录、长度超限共同造成非随机缺失（Selection Bias），不能将接受样本表现外推全部笔记。 | 在 `EXP-010` 中对全部 `228/400` 失败 `note_write` 做精确拒绝原因分层统计（文本超 512B vs 无 Git/cite 失败 vs 参数格式错误），不再把所有拒绝笼统归因于 Git。 |
| **CE-18** | **P2** | **CONFIRMED** | `01-theoretical-foundations.md` 中多项心理学假设（`H-GW-1 / H-ACT-1 / H-CL-1 / H-FOR-1`）并无对应实验处理；`EXP-002` 中 `A2` 同时改变工具描述、字节预算和候选集，无法分离纯 ranker 与提示效应。 | 在 `01-theoretical-foundations.md` 严格标注 `ANALOGY / HYPOTHESIS / OFFLINE_PROTOTYPED / UNPROVEN` 四级标签；在 `EXP-002-R` 中强制拆解 `A1`（旧摘要）→ `A2-pull`（加原文、同提示）→ `A2-prompt`（加一句错误时拉取提示、零推送）→ 推送臂，确保每一步仅改变单一实验因子。 |

---

## 2. Carbon 审查源码发现的独立复核与确证（第 10 节必查项）

我们对 Carbon Phase 3（`863df4fa`）提出的全部 7 项核心工程发现逐行回到 `LumenCortex-Core` 真实源码进行了二次核验：

| 核查项 | 真实源码精确位置 | 复核结论 | 精确工程语义与边界澄清 |
|---|---|---|---|
| **1. Cognitive 使用率统计分母** | `internal/cogevo/corpus/lc.go:115-133`；`internal/session/run_posture.go:230`；`C-AUDIT-0` | **CONFIRMED** | `CORPUS-F1` 260 个唯一 TB2 数据库中，**243 个（93.5%）根本无 `cognition_nodes`/`maintenance_state` 表**，6 个 `maintenance_state=0`，仅 **11 个（4.2%）** 启用（其中 `read_knowledge` 被调 4 次）；`recall` 17 次发生在单题隔离容器内。故“254 会话 0 调用”不能证明模型在有多线程需求时拒绝使用认知工具，只说明历史语料绝大多数未启用认知姿态且无跨线程历史。 |
| **2. Experience 16 步与 8 步语义** | `internal/knowledge/experience.go:25`；`runtime/experience_execution.go:167`；`internal/session/experience_actions.go:68-92` | **CONFIRMED** | 逐行核实：`MaxExperienceSteps = 16`（提取端），`apply` 硬拒 `len(actions) < 1 || len(actions) > 8`（应用端），`matchExperienceActions` 硬要求 `len(steps) == len(actions)` 且逐位置精确匹配 `Tool` 与规范化 JSON `ArgsDigest`（而 `AdoptExperience` 仅返回自然语言 `Strategy`）。**9–16 步的已验证 Experience 确在数学上无法通过 `apply_experience`**；且 `RecordExperienceActions` 将只读工具一并记入 `Trace.Steps`，任一步探索失败即触发 `Trace.Failed()` 拒验正向经验。 |
| **3. Governor 无效权重与计划适用性** | `internal/cognition/governor.go:263-350, 467-499`；`runtime/governor.go:36-79`；`runtime/cognitive_lifecycle.go:65-67` | **CONFIRMED（补充精确边界）** | `CognitiveGraphSnapshot` 确实从未填充 `activationFrequency`（0.09）、`AccessCount`（0.06）与 `LastAccessAt`（0.04），合计 `0.19` 权重在运行时恒为 0；`GovernorApply` 确实硬拒 `len(plan.Branch)>0 \|\| len(plan.Promote)>0 \|\| (plan.Epoch!=nil && plan.Epoch.Proposed)`，而 `DeterministicGovernorPlan` 默认保留这些提议字段——因此宿主若不手动剥离提议字段，直接把 `GovernorPlan().Plan` 传给 `GovernorApply()` 必被拒。按 `D-06` 保持暂停加码、不擅自删除。 |
| **4. `note_write` 限制与 Git 依赖** | `internal/agent/tasktools.go:283-326`；`internal/repository/blobs.go:20-70`；`internal/taskstate/notes.go:18-24` | **CONFIRMED（叠加 Astra `CE-17` 细分）** | `FileBlobs` 确调外部 `git hash-object`（文件 $\le 4$ MiB），无 Git 环境直接返回 `""` 拒写；但 TB2 中 `228/400 (57.0%)` 的失败由 512B 文本上限、无 Git/非工作区路径 cite 与参数错误共同造成（精确分解见 `EXP-010` 实测）。 |
| **5. `ReceiptNotes` JSON 污染** | `internal/agent/receipt_notes.go:106-118, 161-196`；`internal/agent/callback.go:488-506` | **CONFIRMED（比初审更严重）** | `decodeNoteWriteResult` 对窗口内**所有** `note_write` 返回行（含失败行）执行 `decodeStrictJSON`（`DisallowUnknownFields`，仅容许 `note/notes/max/error/deadline` 五键）。不仅常规 `\n\n[hook] ...` 会使 `json.Valid` 为 false，连 `appendHookFeedback` 的 commit-display `"hookFeedback"` 键也会被 `DisallowUnknownFields` 拒绝——**任何形式的 `AfterToolCall` 文本/字段注入都会永久击穿 `ReceiptNotes` 前缀缓存**！ |
| **6. `ID-09` 与 `ID-10`** | `internal/agent/loop.go:804-831`；`internal/agent/callback.go:340-357`；`internal/agent/provenance.go:95-130` | **CONFIRMED** | `ID-09` 对顶层与 Experience 回调的 `observeWorkflow` 窄修复成立，但未覆盖 `ReceiptNotes` 校验与 `eval` 沙箱返回污染；`ID-10`（跨会话推送缺少来源边与隐私传播）确为 **P0 生产阻塞项**，必须在 Phase 4 通过类型化认知提示通道设计予以闭合。 |
| **7. F1 语料冻结与样本选择** | `archives/cogevo-corpus-f1-20261202/MANIFEST.sha256`；`CORPUS_INTEGRITY_AUDIT.md` | **CONFIRMED** | F1 现有 14,470 文件逐字节完整；但事件前 7 库原件 `UNVERIFIABLE`，且 OMP 选集受 mtime 影响、F1 dev/test 已被多次观察，故 Phase 4 所有新对照必须区分“回顾性诊断”与“新合成/隔离对抗验证”。 |

---

## 3. Carbon Phase 3 自我挑战与主动纠偏记录（Self-Corrections）

作为 Phase 4 首席认知架构师，必须以同等严苛标准审视自己先前提出的理论、算法与报告，公开纠正 **5 项关键偏差**：

1. **纠偏 S-1（Phase 3 `D-01..D-07` 编号错位）**：Carbon Phase 3 的 `DECISION_RECOMMENDATIONS.md` 未逐项对齐 Opus `decisions/README.md` 的官方编号（把 `D-01` 误当 `evindex`、把 `D-05` 误当跨项目边界、把 `D-06` 误当 `note_write`、把 `D-07` 误当 Embedding）。Phase 4 在 `decisions/README.md` 中**100% 恢复官方 `D-01..D-07` 定义**，新议题严格顺延编号为 `D-08..D-10`（遵守 `LD-07` 绝不复用旧编号）。
2. **纠偏 S-2（`RecheckDNF` 必须将“逻辑支持”与“隐私撤销”严格拆分为正交双通道）**：Carbon Phase 3 曾笼统声称“在多源巩固规则中，若 1 个源会话被 Purge/Withdraw，其余 $m-1$ 个独立源仍使规则 `Applicable`”。**这是严重隐私边界疏漏（Phase 4 §6 精准点破）！** 若一条派生结论在生成/融合过程中消费了源 $S_1$ 的内容，即便 $S_2$ 也独立支持该结论，对 $S_1$ 的 `Withdrawn / Purged` 围栏仍具有**强制隐私传播义务（Conjunctive Privacy Gate）**——逻辑上可以支持，但隐私上必须拦截展示，除非该派生项由未围栏源 $S_2$ 独立重新构造且血缘彻底不含 $S_1$！Phase 4 的 `RecheckDNF` 已将逻辑格（DNF）与隐私血缘格（AND）彻底拆离。
3. **纠偏 S-3（瞬态 TTL 提示槽对 KV-Cache 前缀的实际影响：字节下降 $\neq$ API 成本下降）**：Carbon Phase 3 乐观计算“2 步 TTL 瞬态提示把 OMP 携带字节从 18 MB 降到 23 KB（-99.87%）”。但从 Transformer KV-Cache 物理机制自我挑战：**如果在历史对话中间（缓存断点之前）删除过期 TTL 提示，会直接破坏后续全部前缀的缓存命中，令每轮缓存命中 Token（10% 费率）退化为全价未缓存输入（100% 费率），反而导致真实 API 账单暴涨！** 瞬态提示唯有放置在**最后一道 KV-Cache 断点之后的非缓存尾部槽位（Uncached Ephemeral Tail）**才能实现字节与真实 API 成本同步下降！我们在 `08-typed-cognitive-hint-channel.md` 与 `EXP-010` Part 4 中严格建模并实测了这一反直觉现象。
4. **纠偏 S-4（NEVI 代理评分不能冒充已校准的反事实决策效用）**：Carbon Phase 3 的 `voi.go` 使用了经验常数（`pSelf=0.55/0.22`、`c_interf=0.28`）构建 NEVI 演示器。必须诚实降级定性：**在缺乏模型在环随机对照（`EXP-002-R`）之前，离线计算的任何 NEVI 公式都只是“启发式代理门控（NEVI Proxy Gate）”，其真实反事实效用状态为 `UNPROVEN`**，绝不能包装成已校准的概率效用估计器。
5. **纠偏 S-5（`ExcessInfoScore` 严格阈值下的召回代价）**：Carbon Phase 3 `C-EXP-4` 已显示，在 23.8 万单元的 OMP 大语料上把 `FalseHit` 死压到 ~12% 会同时把正样本放行率拉低到 `42.5%–50.6%`。因此在 Phase 4 中不再宣称单一 `ExcessInfoScore` 阈值通吃一切，而是区分**主动拉取（温和阈值、返回未命中词解释交模型判读）**与**被动提示（必须叠加结构/错误类硬门控，不靠词法阈值单兵放行）**。

---

## 4. 三方冲突观点裁决矩阵（Opus vs. Astra vs. Carbon）

| 冲突议题 | 三方分歧摘要 | 关键证据 | 候选方案 | Phase 4 唯一推荐 | 适用边界与翻转条件 |
|---|---|---|---|---|---|
| **1. 检索通道形态（`D-01` / `CE-16`）** | Opus 主张双路并列且永久否决融合；Astra 指出 `either@1` 存在双首位不对称，驳回“永不融合”；Carbon 提出三级认知导航（诊断头→摘要→精确原文）。 | F1 已知报错 raw `34/40` vs curated `6/40`；topic 相反；`read_thread` 4 KiB 截断导致 `EvLocated != Shown`。 | A: 单路；B: 扁平双路并列；C: 固定 RRF 融合；D: **三级认知导航（诊断线索头 + 线程摘要 + 居中窗口原文证据）**。 | **方案 D（不预封融合）**，以等可见字节端到端读页指标评判。 | 若 `EXP-002-R` 显示模型不利用诊断线索头或单路等字节已平手，则简化回双路。 |
| **2. 索引存储策略（`D-02` / `D-03`）** | Opus 推荐按需内存索引并保留 `evindex` 备选；Astra 要求按 Engine 资源预算、并发与 fence 代际切换验内存方案，暂缓 `D-03`；Carbon 批评 `evindex` 无密钥 FNV64 隐私风险。 | `evindex` 写放大 2.4–3.1×、p95 72ms 超标、无密钥 FNV64 易字典探测、Purge 留 freelist；内存 27 MB / 0.8s（TB2 规模）。 | A: `evindex` 入主库；B: **有界按需内存索引 + `atomic.Pointer` 代际切换（暂不冻结持久方案）**。 | **方案 B（暂不引入生产持久化索引，保持 `D-03` DEFER）**。 | 超过 Engine 内存预算时优雅降级关闭并显式提示；未来若确需落盘必须独立 keyed-HMAC 衍生文件与独立 `D-03` ADR 审批。 |
| **3. 认知提示注入通道（`D-04` / `ID-09` / `ID-10`）** | Opus 拟借 `AfterToolCall` 拼 `[hook]` 文本；Astra 判 `ID-10` 为 P0 生产阻塞；Carbon 发现击穿 `ReceiptNotes` 缓存并曾提议通用 TTL 槽。 | `receipt_notes.go:112,194` 严格校验拒绝任何追加内容；`provenance.go` 无 hook 来源边；中间删 TTL 击穿 KV Cache。 | A: 拼进 `ToolResult.Content`；B: 中间层可变 TTL 槽；C: **独立类型化尾部瞬态认知提示通道（`CognitiveHintEnvelope`，放于最后缓存断点之后，带强制来源边）**。 | **方案 C（生产正文推送在 `ID-10` 闭合前严格保持 BLOCKED）**。 | 仅限默认关闭的研究通道；若上游 provider 不支持稳定前缀断点，则降级为不可变紧凑 locator-only 尾部通知并实测真实账单。 |
| **4. 信念支撑结构（`EXP-005` / `CE-09`）** | Opus 用扁平合取 `Support []Locator`；Astra 指出孤儿 `Obs` 与空支持误判 `Applicable`；Carbon 提出 DNF `RecheckDNF`。 | 扁平合取在多源巩固局部失效时假失效 100%；纯 DNF 若混入隐私撤销会破坏 `ADR-0018/0023` 隐私传播。 | A: 扁平合取；B: 无界 DNF；C: **有界 DNF 逻辑重验 + 强制合取隐私围栏 + 存在性检验（`RecheckDNF v2`）**。 | **方案 C**（`MaxClauses=8, MaxWidth=6` 防组合爆炸）。 | 单源笔记自动退化为 1 个子句，与扁平语义等价；合成图 100% 仅证明算法正确，不代表真实任务提分。 |
| **5. 学习层去留（`D-06` / L4）** | LC v1.0 建了死锁的精确宏；Opus 暂搁学习层只做日志搜索；Astra 要求证明跨新任务纵向收益且不建第二套权限；Carbon 提出 Diagnostic-Repair Schema。 | 旧 `Experience` 9–16 步死锁 + 盲猜 SHA-256；但纯日志搜索无法聚合反例与剥离表面常量。 | A: 维持旧精确宏；B: 彻底放弃学习；C: **复用 `Experience` 契约演进为 `Diagnostic-Repair Schema`（强制只读探针 + 参数化修复 + 反例窄化）**。 | **方案 C（复用现有 `Experience` 存储语义，不建第二套存储，不自动高风险执行或自动删除）**。 | 若 `EXP-002-R` Track M2 上跨任务迁移不优于原文定位符，则裁剪慢巩固层。 |
| **6. 元认知与完成门（`EXP-003` / `EXP-009`）** | Opus 否决字面重复报警但未跑 `EXP-009`；Astra 指出同签名可能是正常迭代（`CE-07`）；Carbon `C-EXP-2` 发现 37.6% TB2 失败为静默虚假完成但中段循环在成败会话等频（~48%）。 | 中段编辑循环 `reward=0` 47.3% vs `reward=1` 48.4%；尾部领域报错拦截在测试集误报 0%。 | A: 中段循环硬阻断；B: 强制完成门禁；C: **四维分离状态观测 + 仅在尾部未解领域错误处给软认知提示（不增未授权硬门禁）**。 | **方案 C（纯软提示，硬验证门禁专属宿主 `ADR-0017`）**。 | 必须通过 `EXP-002-R` Track M1 验证软提示能救回虚假完成且不增加超时。 |
