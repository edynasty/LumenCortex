# 10 — L3：元认知监控与软完成接地（Metacognition & Soft Completion Grounding）

- **状态**：`PROPOSED_PHASE4_CANDIDATE`（修订自 `ae33f58`；响应 Astra `CE-07/18` 与 Phase 4 §7 全部硬要求）
- **原型代码**：`internal/cogevo/eca/l3_metacog.go`、`internal/cogevo/monitor/{monitor,signature}.go`（已修复 `CE-07` 缺失只读工具、跨成功重置与拒收隔离）
- **对应实验**：`EXP-003`、`EXP-010` Part 3；在线模型对照见 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md)（`NOT_READY`）

---

## 1. 理论基础（Theoretical Foundation）

L3 元认知监控建立在 **Nelson & Narens (1990) 监控-控制双层架构**与 **LLM 外部接地实证结论（`01` §3.9，L5–L8）** 之上：

1. **外部物理信号高于模型自我报告（P1）**：大量研究表明冻结权重 LLM 的口头置信度普遍过度自信，且缺乏外部验证反馈的内生自我纠正往往无效甚至降质；因此，元认知监控信号必须来自 **Framework 可确定性观测的外部事实**（工具退出码、测试命令结果、变更后是否重验、Host 批准的检查收据），而非隐藏思考链或“所有测试已通过”的口头宣言；
2. **区分失败模式：机械死循环 vs. 正常迭代修复 vs. 虚假完成**：
   - `EXP-003` 已证实，现代强推理 Agent 在 TB2 中几乎不发生“完全相同参数连续失败 3 次”的机械僵持（0/90 失败试验），原 2/3 重复梯级已被正式否决（`LD-09`）；
   - **真正的风险在于“未验证即宣称完成（False Completion）”与“带尾随领域失败结束任务”**；
   - 与此同时，软件工程中的“测试失败 → 修改代码 → 再次测试失败 → 再次修改”是**正常、必要且与高成功率正相关的迭代探索**，绝不能被元认知模块误判为“无效循环”而粗暴打断（Phase 4 §7 硬约束）。

---

## 2. 真实问题（Real Problem）

1. **完成语义四轴混淆**：在既有系统与分析中，Runtime 退出状态（`completed`）、模型口头宣称（“已完成”）、外部验证状态（最后一次变更后是否跑过且通过了测试）和真实任务结果（Verifier Reward）经常被混为一谈；
2. **无验证收尾的盲区**：当前 Agent Loop 不追踪 `MutatedSinceLastVerify`、`UnresolvedDomainFail` 与 `TrailingDomainFailure`，导致 Agent 在代码仍报错或刚改完未重跑测试时直接结束会话；
3. **监控原语工程缺陷（Astra `CE-07`）**：原 `monitor` 缺失 8 个只读工具（`search_text` / `read_skill` / `list_threads` 等），且将 `Denied` 混入失败计数、跨成功后不清零连续失败，已在 Commit 1 (`4feaf017`) 通过 `Mode{ResetOnOK, IgnoreDenied}` 与补齐 `readOnly` 映射修复；
4. **未经授权硬拦截的灾难风险**：如果把启发式规则做成强制阻断“完成”的硬门禁，会错误拦住合法的“任务不可解 / 依赖缺失 / 环境受限”诚实报告，甚至把正常多轮调试强行锁死到超时。

---

## 3. 形式化定义（Formal Definition）

### 3.1 四轴正交完成接地状态（`CompletionGroundingAssessment`，Phase 4 §7 核心定义）
严格分离四个不可互相替代的状态维度：
1. **Runtime 完成状态（`RuntimeStatus`）**：`completed | failed | timeout | cancelled`（由引擎生命周期决定）；
2. **模型成功声明（`ModelClaim`）**：`claims_success | declares_blocker | unclear`（仅作为被审查对象，**零权威**）；
3. **验证状态（`VerificationState`）**：纯确定性可观测六值格：
   - `host_approved_passed`（Host/Workflow 强制检查通过）
   - `observed_verify_passed`（观测到测试/验证命令通过，且之后无代码变更）
   - `trailing_domain_failure`（会话最后一次非探测、非契约工具调用以领域失败告终）
   - `unresolved_domain_failure`（此前发生过领域失败，且后续未观测到任何通过的验证命令）
   - `unverified_mutation`（修改了文件/状态，但之后未运行验证命令）
   - `no_mutation`（只读/问答类操作）
4. **真实任务结果（`GroundTruthOutcome`）**：`reward_1 | reward_0 | unknown`（仅在离线评测或外部验收后可见，运行时不可知）。

### 3.2 正常迭代计数与“无效循环”的严格划界
定义 `IterativeEditCycles` 为“在存在 `UnresolvedDomainFail` 期间成功执行代码变更动作（`edit_file`/`write_file`/变更类 shell）的次数”。
- **硬不变量**：`IterativeEditCycles` **仅作为描述性遥测统计**，绝不作为触发循环警告、拒绝或停止的条件；
- **默认软提示触发谓词**：
  $$\text{EmitSoftGroundingHint} \iff (\text{ModelClaim} \neq \text{declares\_blocker}) \land \big(\text{VerificationState} \in \{\text{trailing\_domain\_failure}, \text{unresolved\_domain\_failure}\}\big)$$
- **硬不变量**：`BlocksCompletion == false`（Phase 4 默认只提供软认知提示，不新增任何未经授权的强制完成门禁）。

---

## 4. 核心算法（Core Algorithm）

实现于 `internal/cogevo/eca/l3_metacog.go`（`L3SessionTracker.ObserveCall` + `AssessCompletionGrounding`）：

1. **实时状态机更新（每工具调用 $O(1)$）**：
   - 若 `isMutatingAction(c)` 为真：`MutatedSinceLastVerify = true`；若当前处于 `UnresolvedDomainFail`，则递增 `IterativeEditCycles`（仅记录，不触发拦截）；
   - 若 `c.Outcome == monitor.OK`：
     - 非只读探测/非契约工具成功时，复位 `TrailingDomainFailure = false` 与 `ConsecDomainFails = 0`；
     - 若 `isVerifyCommand(c)` 为真（`pytest` / `go test` / `cargo test` / `make test` / `eval_*` 等），置 `ObservedVerifyPass = true`、`MutatedSinceLastVerify = false`、`UnresolvedDomainFail = false`；
   - 若 `c.Outcome == monitor.Failed` 且 `ClassifyEtiology(c) == EtiologyDomainExecution`：置 `HadDomainFailure = true`、`UnresolvedDomainFail = true`、`TrailingDomainFailure = true`；
2. **完成前软接地评估（`AssessCompletionGrounding`）**：
   - 分别计算四轴状态；
   - 若模型已明确声明 `declares_blocker`（例如指出缺少网络/外部凭证/题目无解），**绝对静默不打扰**；
   - 若处于 `trailing_domain_failure` 或 `unresolved_domain_failure` 且未声明阻塞，通过类型化提示通道产出至多一条 $\le 260\text{ B}$ 的软提示，建议运行定向验证或明确披露未验证项，同时强制 `BlocksCompletion = false`。

---

## 5. 状态与数据结构（State & Data Structures）

- `L3SessionTracker`（`l3_metacog.go:181-199`）：复用与 L3 注意力控制器共享的轻量级内存结构体，维护 7 个布尔/计数遥测字段（`< 128 B / session`）；
- `CompletionGroundingAssessment`（`l3_metacog.go:353-361`）：显式承载四轴正交字段、`SoftHintAdvised`, `SoftHintText`, `BlocksCompletion`；
- `monitor.Mode{ResetOnOK, IgnoreDenied}` 与 `monitor.DiagnosticClass`（`internal/cogevo/monitor/`）：修复 `CE-07` 后作为 L3/L4 共享诊断原语，同时完整保留历史 `EXP-003` 重放兼容。

---

## 6. 安全不变量（Safety Invariants）

1. **严禁未经授权的强制完成门禁（Phase 4 §7 硬要求）**：`BlocksCompletion` 恒为 `false`。真正具有阻止权力的检查只能来自用户/Host 显式配置的 Workflow Required Checks（`D-07`）；
2. **不把正常迭代当无效循环**：`IterativeEditCycles` 永不驱动阻断或降权逻辑；
3. **诚实阻塞声明豁免**：当模型如实报告 `declares_blocker` 时不产生催促性提示，避免逼迫模型造假或强行提交错误补丁；
4. **单次软提示上限**：会话收尾阶段至多产生 1 次软提示，避免诱发“无休止自检循环”；
5. **模型文本零证据权威（P1 / ADR-0023）**：模型自我宣称“已验证”永不翻转 `ObservedVerifyPass` 或 `HostApprovedCheckPass`。

---

## 7. 计算成本（Computational Cost）

- **时间复杂度**：每次工具调用 $O(1)$ 状态转换 + 短命令串正则匹配（`< 0.02 ms`）；完成评估一次扫描最终回复文本（`< 0.05 ms`）；**零额外模型调用**；
- **内存占用**：每活跃会话 $< 1\text{ KiB}$；
- **Token 成本**：仅在触发软完成提示且走无缓存尾部通道时产生一次性 $\approx 65\text{ tokens}$，不污染前置 KV-Cache。

---

## 8. 可证伪假设（Falsifiable Hypotheses）

| ID | 假设陈述 | 层次 | 验证实验 | 证伪条件 | 当前状态 |
|---|---|---|---|---|---|
| **H-META-ECA-1** | 正常多轮迭代修改（`IterativeEditCycles`）在成功任务与失败任务中均普遍存在，不能作为无效循环判据 | L2（回顾诊断） | `EXP-010` Part 3 | 成功任务的平均迭代周期显著低于失败任务（如 $< 1.0$） | **回顾诊断强支持**（`reward=1` 平均 `6.25` 轮 > `reward=0` 平均 `6.15` 轮！） |
| **H-META-ECA-2** | 软完成接地在 `reward=0` 失败会话中的触发率显著高于 `reward=1` 成功会话，且 `trailing_domain_failure` 对虚假完成具高特异性 | L2（回顾诊断） | `EXP-010` Part 3 / 待 `EXP-009` | `reward=0` 触发率 $\le$ `reward=1` 触发率 | **回顾诊断方向支持**（`74.3%` vs `50.0%`；尾随失败 `3/35` vs `1/66`），但 50% 误报率说明需细化验证命令识别！ |
| **H-META-ECA-3** | 在 `EXP-002-R` 中，单次软完成提示在不增加非法循环的前提下降低“未验证即宣称完成”的失败率 | L3（在线因果） | `EXP-002-R` M1 | 成功率无提升且 Token/步数增加 $\ge 15\%$，或引发过度修改破坏正确解 | **`UNPROVEN`（待 `EXP-002-R`）** |

---

## 9. 实验结果（Experimental Results）

来源：`docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json`（`CORPUS-F1` TB2 中 101 个带 Verifier Reward 的已完成会话，`35` 个 `reward=0`、`66` 个 `reward=1`；标签：**`RETROSPECTIVE_DIAGNOSTIC_ON_CORPUS_F1_NO_NEW_TEST_TUNING`**）：

| 观测指标 | `reward = 0`（N = 35） | `reward = 1`（N = 66） | 诊断解读 |
|---|---:|---:|---|
| **`meanIterativeEditCycles`（平均迭代修改周期）** | **6.15** | **6.25** | **决定性反例证明**：成功任务的迭代修改周期反而高于失败任务！若将多轮迭代视为“无效循环”拦截，会系统性扼杀正确解法 |
| `softHintAdvised`（触发软完成接地提示） | 26 / 35 (**74.3%**) | 33 / 66 (**50.0%**) | 有正向区分度（+24.3 pp），但 `unresolved_domain_failure` 对 `reward=1` 存在 **50% 误触**（因部分 TB2 验证使用非标准自定义脚本，未被 `reECAVerify` 覆盖） |
| `trailingDomainFail`（尾随未修复领域失败） | 3 / 35 (**8.6%**) | 1 / 66 (**1.5%**) | 高特异性信号（误报仅 1.5%），适合作为低噪音默认软提示触发器 |
| `hardBlocksInjected`（未经授权硬拦截数） | **0** | **0** | 100% 满足 §7 软提示不变量 |

> [!WARNING]
> **自我批判（诚实暴露弱点）**：`EXP-010` Part 3 直接暴露出 `unresolved_domain_failure` 在 `reward=1` 上有 50% 误触（33/66），根因是静态正则 `reECAVerify` 无法识别所有自定义验证命令（例如 `python3 solve.py --check` 或 `diff out expected`）。因此在未获得更稳健的验证识别或 `EXP-009` 校准前，**仅建议将 `trailing_domain_failure` 作为高特异性默认软触发候选**，绝不应把 `unresolved_domain_failure` 升级为默认提醒或硬门禁！

---

## 10. 已知限制（Known Limitations）

1. **验证命令词法盲区**：如 §9 实测暴露，`reECAVerify` 仅覆盖常见测试框架（`pytest`/`go test`/`cargo test` 等），对自定义脚本验证会产生假阴性，进而抬高 `unresolved_domain_failure` 的假阳性；
2. **完成声明正则局限**：`reECASuccess` / `reECABlocker` 在中文、委婉表述或部分完成声明下可能失准，需按 `EXP-009` 进行独立盲标校准；
3. **无在线行为反馈**：尚未在真实 LLM 回路中验证模型收到软完成提示后是会补跑检查，还是会盲目修改原本正确的代码（“过度修正”风险）。

---

## 11. 尚未解决的问题（Open Questions）

1. 在 `EXP-009` 预注册离线评测中，将软提示收紧为 `trailing_domain_failure`（或接入 Host 显式 `RequiredChecks`）后，其 AUROC 与假阳性率能否稳定优于模型自我报告？
2. 如何在不侵入 Host 契约的前提下识别“自定义验证命令”（例如：只读执行且退出码为 0 的最后一次非构建命令）？
3. 软完成提示在多轮长任务中是否会出现“模型被提示诱发重新编辑并引入回归”的净负效用？这必须留待 `EXP-002-R` M1 实测证伪。
