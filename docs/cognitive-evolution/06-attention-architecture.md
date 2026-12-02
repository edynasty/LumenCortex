# 06 — L3：注意力控制与净认知信息价值（Attention Architecture & NEVI）

- **状态**：`PROPOSED_PHASE4_CANDIDATE`（修订自 `ae33f58`；响应 Astra `CE-04/08/11/17/18` 与 Phase 4 §7 全部硬要求；所有因果任务效用声明严格保持 **`UNPROVEN_OFFLINE_REQUIRES_EXP002R`**）
- **原型代码**：`internal/cogevo/eca/l3_metacog.go`、`internal/cogevo/attention/attention.go`（已修复 `CE-08` 同批次伪成功与 `change.Outcome == OK` 约束）
- **对应实验**：`EXP-008`、`EXP-010` Part 3；在线模型对照协议见 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md)（`NOT_READY`）

---

## 1. 理论基础（Theoretical Foundation）

L3 注意力架构建立在**信息价值理论（Howard 1966 VoI）**、**理性元推理（Russell & Wefald 1991）**与 **Norman & Shallice 监督注意系统**之上，并显式遵循 LumenCortex `01` §3.1/§3.5/§3.7 的转移边界：

1. **信息相关性 $\neq$ 干预净价值（NEVI 核心公理）**：对冻结权重 LLM Agent 而言，推送历史先例的决策准则不是“候选是否语义相关”，而是**主动干预相对于保持静默的净决策价值（Net Epistemic Value of Intervention, NEVI）**。若 Agent 仅靠工具自诊断错误消息就能在 1–3 步内自行修复（如 `note_write` 长度超限），推送的边际信息增益接近零，但仍支付注意力干扰、前缀复利字节与误导迁移风险；
2. **前瞻性记忆的双通路对照（McDaniel & Einstein 2000）**：战略监控（显式拉取 `recall`）与焦点线索触发（错误时被动推送）并非二选一，必须以“不干预 / 主动拉取 / 错误时提示拉取”为基线，验证“首次失败推送 / 重复失败推送 / NEVI 代理门控”是否真正产生正增量；
3. **不采用无依据的加权和**：拒绝沿用旧 Governor 价值函数（无校准权重累加相关性、新近度、重要性）；采用**确定性病因分层 + 因果前置门控 + 预算硬上限**；
4. **严格区分“理论公式”与“已校准估计”（Phase 4 §7 & 自省纠偏 `S-4`）**：NEVI 是规范性决策框架；离线重放无法观测模型在有/无推送下的真实反事实轨迹，因此**任何离线公式都是未校准启发式代理（`ProxyCalibrated = false`）**，不得伪装为可靠反事实效用估计。

---

## 2. 真实问题（Real Problem）

1. **盲目首次失败推送被工具契约错误主导（`EXP-008` & `EXP-010` Part 3）**：在冻结语料 `CORPUS-F1` TB2 全量（258 会话）中，原 `first_fail_push`（复现 Opus T1 逻辑）触发 **155 次**推送，其中 **115 次（74.2%）** 属于 `contract_self_diagnosing`（主要为 LC 自身 `note_write` 拒收，其中 104 次超 512B、100 次无 Git/不可哈希、22 次非法路径，`CE-17`），6 次属于只读探索探针 `env_discovery_probe`，仅 **34 次（21.9%）** 属于真正的领域执行障碍 `domain_execution`；
2. **高自愈率带来静默优势**：`EXP-008` 实测 43–55% 的推送落在 Agent 3 步内自愈的错误上；
3. **无因果实体关联的伪解决（`CE-08`）**：原 `attention.Resolve` 允许同一决策批次并行调用（`Batch` 相同）或失败的变更调用被当作“解决步骤”，已在 Commit 1 (`4feaf017`) 修复为强制要求严格后继批次（`c.Batch > calls[p].Batch`）且变更调用必须 `Outcome == OK`；
4. **旧通道污染原始工具结果与 `ReceiptNotes`（`CE-11`）**：原 `AfterToolCall` 文本拼接把 `[hook]` 文本写入 `ToolResult.Content`，破坏严格 JSON、触发 `ReceiptNotes` 静默失效并绕过 `ID-10` 隐私传播（详见证据与修复见 [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md)）。

---

## 3. 形式化定义（Formal Definition）

### 3.1 决策理论目标（规范定义，非离线可测常量）
在会话状态 $s_t$ 发生工具失败 $c_t$ 时，令 $a_{\text{silent}}$ 为保持静默，$a_{\text{hint}}(h)$ 为通过类型化提示通道注入提示 $h$：
$$\mathrm{NEVI}(h \mid s_t, c_t) = \underbrace{\mathbb{E}\big[U(\tau \mid \text{do}(a_{\text{hint}}(h)), s_t) - U(\tau \mid \text{do}(a_{\text{silent}}), s_t)\big]}_{\Delta U_{\text{causal}} \text{（仅可由 } \text{EXP-002-R} \text{ 随机对照测量）}} - C_{\text{token}}(h, s_t) - C_{\text{distract}}(h, s_t) - C_{\text{wrong\_transfer}}(h, s_t)$$

> [!IMPORTANT]
> 上式中的 $\Delta U_{\text{causal}}$ 与 $C_{\text{distract}}$ 在任何离线静态语料上均**不可识别（non-identifiable）**。离线阶段仅能构建确定性结构代理以筛选进入 `EXP-002-R` 的候选臂。

### 3.2 三分病因函数（`ClassifyEtiology`）
确定性映射 $\mathcal{E}(c_t) \in \{\text{contract\_self\_diagnosing},\; \text{env\_discovery\_probe},\; \text{domain\_execution}\}$：
- `contract_self_diagnosing`：权限拒绝、`NotStarted`、契约类工具（`note_write` / `claim_write` / `work_unit_*` 等）或编辑匹配失败（`old_string not found` / `exceeds 512 bytes` 等自诊断参数错误）；
- `env_discovery_probe`：只读探测工具（`read_file` / `search_text` / `list_dir` 等）或只读 shell 探针（`ls`/`stat`/`which`/`test -f` 等）的 `not found`；
- `domain_execution`：编译、测试、依赖导入、运行期异常等真正的领域执行失败。

### 3.3 Phase 4 §7 强制保留的 6 个对照控制臂（`AllControlArms`）

| 臂 ID | 机制定义 | 通道形式 | 推送触发条件 |
|---|---|---|---|
| `no_intervention` | 无跨会话记忆/无干预基线 | `none` | 永不推送 |
| `active_pull` | 仅提供按需 L1/L2 `recall` + `read_thread`（含明确工具描述） | `none` | 永不主动推送 |
| `error_pull_prompt` | 静态一句提示“遇陌生持久错误时调用 `recall`”（零动态注入） | `static_prompt_only` | 永不主动推送 |
| `first_fail_push` | 首次失败即推送（Opus T1 基线，经 `CE-08` 因果/批次修复） | `typed_locator_hint` | 任意带错误线索的首次失败 + 身份/解决/去重门 |
| `repeat_fail_push` | 重复失败推送（`Etiology == domain_execution` 且 $k_{\text{impasse}} \ge 2$ 且因果实体关联） | `typed_locator_hint` | 同类/同实体/连续领域失败 $\ge 2$ + 因果关联 |
| `nevi_proxy_gate` | NEVI 离线启发式代理门控（`ProxyCalibrated = false`） | `typed_locator_hint` | 领域执行失败 + 因果关联 + 代理得分 $(1 - \hat{p}_{\text{self}}) \cdot \hat{q}_{\text{idf}} - 0.36 > 0$ |

---

## 4. 核心算法（Core Algorithm）

`L3SessionTracker.ObserveCall` 与 `L3SessionTracker.Decide`（`internal/cogevo/eca/l3_metacog.go`）：

1. **状态更新（`ObserveCall`）**：
   - 若调用成功且为非探测/非契约领域工具，清零 `ConsecDomainFails` 与 `TrailingDomainFailure`；
   - 若调用失败，计算 $\mathcal{E}(c_t)$ 与诊断错误类 $\kappa_t = \text{monitor.DiagnosticClass}(c_t)$（修正 Python Traceback 合并与 Go `--- FAIL:` 提取）；
   - 仅对 `domain_execution` 累加 `ClassFails[κ]`、`EntityFails[e]`（从参数中抽取文件 basename 与标识符）与 `ConsecDomainFails`，判定 `isRepeat = (ClassFails[κ] >= 2 || max(EntityFails) >= 2 || ConsecDomainFails >= 2)`；
2. **候选因果关联核验（`CausalPrecedentLinked`）**：
   - 先验调用与解决调用必须分属严格后继批次（`prec[res.Success].Batch > prec[failIdx].Batch`）；
   - 若存在中间变更调用 `res.Change`，强制要求 `prec[res.Change].Outcome == monitor.OK`，且变更调用与失败/成功调用存在目标实体交集，或为紧邻（$\le 4$ 步）源码编辑；
3. **六臂分派与去重预算（`Decide`）**：
   - 强制硬预算：`MaxPushes = 3 / session`，每错误类 $\kappa$ 与每源血缘根 `LineageRoot` 至多推送一次；
   - 通过 `BuildTypedHintEnvelope` 封装为类型化、携带完整 `SourceSessionIDs` 与 `FenceEpoch` 的 `CognitiveHintEnvelope`（$\le 320\text{ B}$），显式标明 `ProxyCalibrated: false`。

---

## 5. 状态与数据结构（State & Data Structures）

核心类型定义于 `internal/cogevo/eca/l3_metacog.go`：
- `L3SessionTracker`：维护 `SessionID`, `LineageRoot`, `PushesUsed`, `MaxPushes (3)`, `ClassFails`, `EntityFails`, `ConsecDomainFails`, `PushedClasses`, `PushedLineages` 及软完成接地状态字段；纯进程内会话级状态，零持久化迁移；
- `PrecedentCandidate`：携带 `SourceSessionID`, `LineageRoot`, `Seq`, `CausalLinked`, `MatchedIDFNats`, `CompactText`；
- `InterventionDecision`：返回 `Arm`, `Triggered`, `ChannelKind`, `NEVIProxyScore`, **`ProxyCalibrated`（离线恒为 `false`）** 与 `*CognitiveHintEnvelope`。

---

## 6. 安全不变量（Safety Invariants）

1. **零权限升级（`D-07` / `G2`）**：L3 仅产出软认知提示，绝不修改工具参数、不拒绝工具调用、不创建或提升任何 Hard Policy；
2. **禁止污染原始工具结果（§8）**：候选生产通道迁移至类型化提示通道（`OriginCognitiveHint`），彻底隔离 `ToolResult.Content`、Workflow 与 `ReceiptNotes`；
3. **隐私血缘完整性（`ID-10`）**：每次跨会话提示必须携带 `SourceSessionIDs` 与 `FenceEpoch`；若未实现 `ID-10` 边记录，内容推送路径严格保持生产阻断状态；
4. **严禁自我强化回环（`G4`）**：`OriginCognitiveHint` 消息在 L1 索引提取时强制跳过，永远不会成为后续会话的“失败先例证据”；
5. **非因果诚实标注（§7）**：所有离线代理分数在 API 结构与报告中显式标记 `ProxyCalibrated = false` 与 `UNPROVEN_OFFLINE_REQUIRES_EXP002R`。

---

## 7. 计算成本（Computational Cost）

- **病因分类与实体抽取**：单次失败调用 $O(|\text{args}| + |\text{errLine}|)$ 正则扫描，实测 $< 0.05\text{ ms}$，零模型调用；
- **L1 检索 + 因果验证**：沿用 `EXP-008` 实测规模（TB2 约 $4\text{--}9\text{ ms}$，OMP 32 万单元 p95 $133\text{ ms}$）；
- **全量 258 TB2 会话 6 臂矩阵重放**（含 L1/L2/L4 全部 `EXP-010` 套件）：端到端 wall time **`6.72 s`**；
- **Token 预算对比**：在 `EXP-010` TB2 258 会话上，单次推送均约 70–75 B（定位符优先）；复利携带字节从 `first_fail_push` 的 `111,748 B` 降至 `nevi_proxy_gate` 的 `37,639 B`（-66.3%）和 `repeat_fail_push` 的 `14,073 B`（-87.4%）；结合无缓存尾部通道（见 [`08`](08-typed-cognitive-hint-channel.md)），单次 40 轮会话边际输入美元成本低至 **`+$0.000144`**。

---

## 8. 可证伪假设（Falsifiable Hypotheses）

| ID | 假设陈述 | 层次 | 验证实验 | 证伪条件 | 当前状态 |
|---|---|---|---|---|---|
| **H-ATT-ECA-1** | 病因分层可消除 $\ge 90\%$ 源于自诊断工具契约与只读探测的无价值推送，同时保留领域执行障碍 | L2（回顾诊断） | `EXP-010` Part 3 | 契约/探测类占比未被消除或领域执行推送全部消失 | **回顾诊断成立**（115/115 契约 + 6/6 探测消除，保留 32/34 领域推送）；**非新数据独立确认** |
| **H-ATT-ECA-2** | `error_pull_prompt`（零推送静态提示）在错误恢复任务上的任务成功率与步数与被动推送臂持平或更优 | L3（在线因果） | `EXP-002-R` M1 | `repeat_fail_push` 或 `nevi_proxy_gate` 显著优于 `error_pull_prompt` 且未升高过拟合/干扰失败 | **`UNPROVEN`（待 `EXP-002-R`）** |
| **H-ATT-ECA-3** | 在真实跨任务错误恢复中，`repeat_fail_push` / `nevi_proxy_gate` 的净任务收益（成功率、恢复步数、实际 USD）优于 `first_fail_push` 与 `no_intervention` | L3（在线因果） | `EXP-002-R` M1 | 任务成功率下降 $\ge 2$ 题，或总成本增加而恢复步数无下降 | **`UNPROVEN`（待 `EXP-002-R`）** |

---

## 9. 实验结果（Experimental Results）

来源：`docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json`（`CORPUS-F1` TB2 全量 258 会话，标签：**`RETROSPECTIVE_DIAGNOSTIC_ON_CORPUS_F1_NO_NEW_TEST_TUNING`**）：

### 9.1 `note_write` 拒收分层（回应 Astra `CE-17`）
258 个 TB2 会话中共观测到 `400` 次 `note_write` 调用，其中 **`228` 次（57.0%）** 失败：
- `text_exceeds_512_bytes`：`104`（45.6%）
- `cite_missing_git_or_unhashable`：`100`（43.9%）
- `cite_invalid_or_out_of_workspace_path`：`22`（9.6%）
- `other`：`2`（0.9%）

### 9.2 六臂控制矩阵（TB2 258 会话回顾诊断）

| 控制臂 | 总推送数 | 契约自诊断推送 | 环境探测推送 | 领域执行推送 | 因果关联占比 | 单次总字节 | 复利携带字节 | 反事实任务效用状态 |
|---|---:|---:|---:|---:|---:|---:|---:|---|
| `no_intervention` | 0 | 0 | 0 | 0 | — | 0 B | 0 B | `UNPROVEN_OFFLINE_REQUIRES_EXP002R` |
| `active_pull` | 0 | 0 | 0 | 0 | — | 0 B | 0 B | `UNPROVEN_OFFLINE_REQUIRES_EXP002R` |
| `error_pull_prompt` | 0 | 0 | 0 | 0 | — | 0 B | 0 B | `UNPROVEN_OFFLINE_REQUIRES_EXP002R` |
| `first_fail_push` | 155 | 115 | 6 | 34 | 90.3% | 11,727 B | 111,748 B | `UNPROVEN_OFFLINE_REQUIRES_EXP002R` |
| `repeat_fail_push` | 15 | 0 | 0 | 15 | 100.0% | 1,105 B | 14,073 B | `UNPROVEN_OFFLINE_REQUIRES_EXP002R` |
| `nevi_proxy_gate` | 32 | 0 | 0 | 32 | 100.0% | 2,299 B | 37,639 B | `UNPROVEN_OFFLINE_REQUIRES_EXP002R` |

---

## 10. 已知限制（Known Limitations）

1. **回顾性语料局限（`CE-02`）**：`EXP-010` Part 3 运行于此前已分析过的 `CORPUS-F1` TB2 全量，因此仅可作为**机制与结构诊断证据**，绝不构成独立新样本的统计确认；
2. **未校准的代理系数**：`nevi_proxy_gate` 中的 `pSelfProxy (0.55 / 0.22)`、`MatchedIDFNats/18.0` 与偏移量 `0.36` 仅为首轮启发式构造；其真实阈值只能通过 `EXP-002-R` 试点阶段学习与锁定；
3. **无模型采纳测量**：静态重放无法判断模型是否真正阅读类型化提示、是否跟随定位符调用 `read_thread`，还是忽略它或被其误导。

---

## 11. 尚未解决的问题（Open Questions）

1. 在 `EXP-002-R` M1 中，`error_pull_prompt`（零动态推送、零架构入侵）是否已能获取 80% 以上的潜在收益，从而无需任何运行时主动推送？
2. 当模型遇到跨项目的同名错误（如 `ModuleNotFoundError` 指向不同包管理器）时，携带读-only 探针的 L4 Schema 提示与纯定位符提示谁的负迁移率更低？
3. 在线场景中应如何跨会话抑制“多次推送却从未被采纳或多次导致验证失败”的高频先例（`EXP-008 D7`）？
