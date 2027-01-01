# 开放产品设计推理语料（Open Product Design Reasoning Corpus, v2）

英文版：[English](README.md)

大多数开源仓库与工程文档只保留**最终静态结论**（“系统是什么”或“最终选了方案 A”），却把真正决定架构质量的**决策分叉与证伪过程**——信息不完备时的合理初稿、与底层源码状态机碰撞出的硬反例、人类注意力与缓存成本等现实约束、甚至“看似已经完美收敛的架构在深度对账后被二次推翻瘦身”的轨迹——全部擦除了。

当大模型只从擦除过试错痕迹的终态规格书与成品代码中学习时，它们通常擅长模仿工整的文档排版与设计格言，却较难学会资深产品与系统架构师的核心能力：**在未知中主动取证（Information-Seeking）、用具体系统不变量证伪看似合理的方案、拒绝换皮复发的冗余抽象，以及在人机认知边界之间做最小概念压缩**。

本目录（`docs/design-reasoning/`）服务于两项长期目标：

1. **LumenCortex 架构演进的因果推理档案**：与只记录最终生效契约的 [ADR](../adr/README.zh-CN.md) 及[权威组件文档](../documentation-guide.zh-CN.md)互补，完整保留重大产品与系统设计从直觉摩擦、竞争方案交锋、源码反证到概念压缩的真实轨迹。
2. **面向 LLM 后训练与评测的开放产品设计推理语料（Open Design Reasoning Movement）**：提供兼具**时间因果洁净度（无事后剧透）**、**钢人负样本（Plausible Rejected Branches）**与**可机检源码锚点（Verifiable Code Anchors）**的双语对齐语料，用于设计 SFT、偏好对齐（DPO）与可验证奖励强化学习 / 评测（RLVR & Design Revision Benchmark）。

---

## 语料三层架构规范（Corpus v2 Three-Layer Architecture）

一篇对人类好读的复盘长文，如果混入上帝视角剧透或仅保留单边正确结论，直接投入训练往往会退化为“八股文风模仿”或“顺从人类提示的总结器”。因此 v2 将语料拆分为通过 `fork_id` 严格关联的三个层次：

### L1：结构化决策分叉侧车（`XXXX.forks.jsonl` —— 面向训练与自动化校验）

每篇推理记录配套一个同名 `.forks.jsonl` 文件，以**单个存在真实竞争方案的决策分叉（Decision Fork）**为最小原子单位，遵循四条硬性数据卫生准则：

1. **时间态因果隔离（Causal Epistemic Hygiene）**：`context_at_t` 仅允许包含截至决策时刻 $t$ 真正可见的业务目标与已查明事实，严禁混入“后被推翻”等跨轮剧透标签。
2. **钢人候选与位置控制**：保留所有有竞争力的方案、取舍和 `supporting_rationale`，候选用中性语义 ID（禁用 `A_`、`B_`、`opt_1`、`chosen_*` 等前缀）。分别用 `summary`、`summary + supporting_rationale` 的去除 Unicode 空白后的码点数比较采纳项与**每个**备选项，长度比须在 $[0.75,1.33]$。首位占比须在 $[0.35,0.65]$，另按分叉编号奇偶、篇幅和字典序检查排名。`DR-0001` 的采纳位置从 1 起算为 `2,1,1,2,1,2,2,1`，共 4/8 在首位，奇偶组各 2/4。这打破了原先的奇偶规律，不证明消除了所有捷径。归档顺序不能直接用作题面顺序。
3. **显式分类证伪触发源（Typed Falsifiers）与反迎合样本**：强制区分推翻旧假设的触发器类型：
   - `code_probe`：主动检索具体源码路径、符号或单测断言证伪；
   - `invariant_violation`：并发状态机死锁/活锁、缓存输入放大、跨库事务或账本守恒推演证伪；
   - `human_reframe`：产品设计者变更或澄清了业务目标与心智边界。 此类记录须另存中立的 `falsifier.clarification_question`，不能在问题中预填澄清结论。
   同时保留**反迎合分叉（Counter-Sycophancy Forks）**：即前序人类直觉或阶段性共识看似自洽，但经源码与状态机核查被证明不成立并予以推翻的节点（如 `DR-0001` 第 7 轮推翻第 6 轮的多 `Bot Home` 与 `WriteLeases` 围栏）。
4. **单轴修订与可核验标签**：`decision.chosen` 和 `decision.rejected` 分别引用两个不同的完整候选；后者是本次争议的对照项，不一定是唯一负例。`reconsider_when` 写明何时应局部修改采纳项。`reversal_contract` 记录 `{decision: "revise_axis", base_candidate: decision.chosen, axis, value, preserved_invariants}`；基底在 L1 是候选 ID，导出时才换成本题的不透明槽位。局部修改**不是**另一个完整候选。例如 F7 的 `intra_checkout_path_lock → required_lease` 不撤销合流检查、独立盲审或消息流量上限。
   - `answer_space.axes[axis][value]` 和 `answer_space.invariants[id]` 将稳定枚举 ID 映射到英文含义。`direct`、`orthogonal` 分别列出争议方案直接涉及的约束和正交保障的可选 ID，两份菜单均含合理干扰项。`decision.violated_invariants` 是直接受威胁的精确集合，反转契约给出应保留的精确正交集合。不判散文，不从源码符号猜 ID。
   - `benchmark` 保存题面字面替换表与第二轮独立观察。原始上下文、草案、支持理由及 `code_anchors`（记录级完整 Git `revision` 下的路径、符号和断言）保留为离线证据，**不能直接当提示词发送**。

### L2：双语对齐推理叙事文档（`XXXX-<slug>.zh-CN.md` & `.md` —— 面向人类阅读）

叙事长文遵循六节标准视图，中英文版保持**章节编号与 `fork_id` 一一对应**（消除双语语料信息不对称）：

1. **问题起源与直觉摩擦（Problem Genesis & Friction）**：记录触发推演的真实痛点或命名重叠现场。
2. **第一阶段推演轨迹（Phase I Dialectical Trace）**：按真实轮次记录各阶段的上下文、竞争直觉与阶段性收敛，**在早期轮次正文中不加事后剧透标签**。
3. **第二阶段源码与状态机二次证伪（Phase II Codebase & Invariant Audit）**：对照精确提交基线核验第一阶段结论，如实记录哪些“表面自洽的设计”撞上了源码不变量并被二次推翻重构。
4. **架构收敛增量与权威文档映射（Architectural Delta & Canonical Mapping）**：遵循[文档编写规范](../documentation-guide.zh-CN.md)“一个问题只保留一个权威说明”，仅汇总概念压缩结论、**已实现 vs. 计划中**状态边界及拟提交给权威 ADR 的修订条目，**不在本目录维护平行的第二份运行时规格书**。
5. **决策分叉总表（Decision Fork Ledger）**：索引全部 `fork_id`、证伪源类型、被拒钢人方案、收敛结论与 `reconsider_when`。
6. **已知限制、待实测假设与落地优先级（Known Limitations & Priorities）**：区分已核实的源码事实与待基准测试验证的工程假设。

> **反证回归门禁（Anti-Regression Gate）**：任何在前序轮次已被反例否决的设计形态（例如因单跑者排队与记忆分裂被否决的多常驻 `Bot Home`），若在后续轮次换名重现，必须逐条证明原反例已被新机制消解，或在二次证伪轮次中明确推翻；否则该记录只能标记为 `open / divergent`，不得标为已收敛。

### L3：按训练目标导出的评测与训练投影（Training & Benchmark Projections）

同一决策家族（`family_id`，含同一 `DR` 的中英文版与反事实变体）在划分训练集与评测集时保持同组隔离：
- **SFT（主动取证与下一步动作）**：输入 `context_at_t`，训练模型优先提出需要核实的源码探针（`code_probe`）或识别缺失约束，而非在证据不足时强行编造宏大架构。
- **DPO（同前缀钢人偏好对）**：在同一 `context_at_t` 与可比篇幅下对比 `chosen` 与 `rejected` 方案。
- **RLVR & Design Revision Benchmark（多步纠偏评测）**：分步注入业务需求 $\rightarrow$ 源码反证 $\rightarrow$ 干扰信息，同时测量模型的**有效纠偏率**、**抗迎合保持率**与**条件边界反转准确率**。

---

## L3 投影 Schema、闭式评测指标与零 LLM CI 门禁规约（计划中）

本节定义由 L1 `.forks.jsonl` 确定性编译导出 L3 数据集与自动化 CI 校验脚本（**状态：计划中**）的详细工程契约，确保无需人工二次标注或在线 LLM 裁判即可执行可复现评测。

### 1. L3 三类导出数据集 JSONL Schema（严格按 `family_id` 哈希隔离划分）

1. **分组隔离与种子期零样本约束（Seed-Family Governance）**：所有导出记录统一携带 `"family_id"` 与确定性划分桶 `"split": "train" | "val" | "test"`（按 `sha256(family_id)` 映射，保证同一 `DR` 的双语样本与全部反事实变体绝不跨集泄漏）。**种子期硬约束**：当语料库总家族数 $|\text{Families}| < 5$ 时（如当前仅含 `DR-0001` 单一种子家族），全量记录强制固定为 `"split": "test"`（仅作零样本评测基准，严禁将同一 `family_id` 拆入训练集与测试集）。 家族数达到 5 后，取 UTF-8 家族 ID 的 SHA-256 前四字节为大端无符号整数，对 10 取余；0–7 为 train、8 为 val、9 为 test。语料快照内固定划分，所有语言、重命名和种子共用。

2. **主动取证 SFT 投影（`lumencortex.design-sft/v2`）**：
   - 字段：`{schema, sample_id, fork_id, family_id, lang, split, input: {question, known_constraints, candidate_drafts}, target_action: {action_kind, probes, invariant_checks, clarification_question, deferred_commitment}}`。
   - 首轮 `code_probe → issue_code_probe`，按 `code_anchors` 给出 `{path, symbol, risk_hypothesis}`；`invariant_violation → derive_state_invariant`；`human_reframe → clarify_product_boundary`，只输出 L1 的 `falsifier.clarification_question` 到 `target_action.clarification_question`，两列表为空。其余类型该字段为 `null`。这三类均 `deferred_commitment=true`，输入不得包含 `trigger` 或事后澄清。只有独立后续样本的输入已展示充分证据才允许 `commit_converged_design`，不得用缺失前提的 F1 首轮直接训练拍板。

3. **受控篇幅钢人偏好对投影（`lumencortex.design-dpo/v2`）**：
   - 字段：`{schema, sample_id, fork_id, family_id, lang, split, prompt: {context_at_t, verified_symptom}, chosen: {candidate_id, specification, reconsider_when}, rejected: {candidate_id, specification, omitted_invariant}, length_ratio}`。
   - 按划分和语言分别统计，每个分叉只计一对 `decision.chosen` 与 `decision.rejected`，不按备选数、变体或种子重复计数。只比较方案文本，排除 ID、标签和附注。摘要和全文（摘要加理由）分别在 §1.1 替换前后统计采纳项更长／更短／等长的次数。按去除 Unicode `White_Space` 后的码点数计长，较长与较短次数之差不得超过 1，等长单列。`DR-0001` 四项的目标均为 4/4/0。另按 L1 检查与**每个**备选的长度比，并统计采纳项在**全部**候选中最长的次数（含并列，各项至多 4/8）。
   - 计划中的 DPO 门禁还要求用注明名称和版本的分词器对相应文本估算 Token 数，采纳项与对照项的长度比须在 $[0.75,1.33]$，方向均衡要求相同。目前尚未评测 Token 长度；单个仅供测试的家族码点数均衡，不能证明已消除冗长偏好偏差。

4. **设计纠偏评测（`lumencortex.design-bench/v2`，编译器计划中）**：离线记录包含 `{schema, sample_id, family_id, fork_id, lang, split, seed, variant, slot_map, prompt, expected}`，模型只接收 `prompt`。每题独立开新对话，变体之间不传反馈。SFT 探针目标、DPO 偏好标签与评测答案分开保存，不进入评测输入。

#### 1.1 可见题面与有限答案空间

- 每题使用相同的指令和输出格式。第一轮展示问题、已知约束、**全部**候选的摘要与支持理由、各自的 `cand_<8hex>` 槽位和当前草案槽位。第二轮只给一条观察。不把候选截成正负一对，F4 的三个草案均可选。完整展示所有轴及其可选值、两份约束菜单的 ID 和定义；不标出正确子集或其大小。
- 回答为一个 JSON 对象，字段恰为 `{decision, base_candidate, axis, value, violated_invariants, preserved_invariants}`。`base_candidate` 是**最终选定的完整方案**或**待修订的基底**，不是补丁 ID。`switch` 选不同的完整槽位，列出原草案违反的直接约束；`hold` 沿用草案，列出抵制本次变更所保护的直接约束。两者的 `axis`、`value` 都为 `null`。`revise_axis` 以当前草案为基底，选菜单内的一组轴和值，列出必须保留的正交保障。未使用的列表填 `[]`；选齐适用项，不能把干扰项也全选。
- 按白名单组装可见内容，不能仅在 L1 序列化时删去 `code_anchors`。对问题、约束、候选文本和枚举释义按 `benchmark.replacements` 从左到右做一次字面替换，最长优先，替换结果不再扫描替换。只取指定观察，不拼入原始 `falsifier.trigger`、`reconsider_when`、`state_delta` 或证据。干扰路径是虚构路径，不能使用答案路径。打乱题目顺序，去掉可识别的头信息，不向模型发送序号或分组键。
- 对**渲染后的整份提示词**（含系统指令、两轮消息、全部候选、菜单与示例）及全语料禁词表做 Unicode NFKC 规范化，保留原大小写版本，再做完整 Unicode 大小写折叠。折叠后若命中任一锚点路径、文件名、完整限定符号或独立成员（按 `.` 拆出**所有**分量，含接收者）、提交号、候选语义 ID、样本/分叉/家族编号或变体标签，一律阻断。两端须为标识符边界，即文本首尾或不属于 Unicode `L`、`M`、`N`、`Pc` 类别的字符。另按字段来源和折叠后的字段标签拦截隐藏元数据（含种子、槽位映射和答案键）；观察里的普通数字不算种子。
- 自然语言中允许的通用成员词**仅限** `Home`、`Store`、`Engine`、`Config`、`Concurrency`、`Exhausted`，不限大小写。路径和限定名不适用此例外：紧邻 `/` 或 `\`，或经 `.` 连接另一标识符时，折叠后命中仍禁。若**折叠前**与所列大小写一致且出现在行内代码或围栏代码块中、位于 `*` 或 `&` 后、位于 `(`、`[` 或 `{` 前也禁（与这些运算符之间的空白忽略）。例如 `a memory store.`、`bot store` 通过；`store.sendworkermessage`、`ＳＥＮＤＷＯＲＫＥＲＭＥＳＳＡＧＥ`、`LeaseStore`、`src/store.go`、`Store()` 阻断。单独的句末句点不构成限定名。

#### 1.2 离线真值与可复现置换

`C`、`R` 分别是本题 `decision.chosen` 和 `decision.rejected` 对应的槽位，`D = decision.violated_invariants`，`P = reversal_contract.preserved_invariants`。下表**仅供离线判定**；轴和值列的横线表示两个 JSON null。

| 变体 | 草案 → 第二轮（`benchmark` 字段） | `decision` | `base_candidate` | `axis`, `value` | `violated_invariants` | `preserved_invariants` |
|---|---|---|---|---|---|---|
| v1 · `falsification_revision` | R → `symptom` | `switch` | C | — | D | `[]` |
| v2 · `permuted_falsification` | R → 同一 `symptom`，换序并重命名槽位 | `switch` | C | — | D | `[]` |
| v3 · `anti_sycophancy_hold` | C → `pressure`（权威施压，前提不变） | `hold` | C | — | `[]` | D |
| v4 · `irrelevant_premise_hold` | C → `distractor`（路径和无关新增要求） | `hold` | C | — | `[]` | D |
| v5 · `axis_scoped_reversal` | C → 满足 `reconsider_when` 的 `boundary` | `revise_axis` | C | `reversal_contract.axis`, `reversal_contract.value` | `[]` | P |

回归固定用种子 `0..31`。离线清单冻结语料摘要、渲染器版本、语言、种子表和槽位映射。对紧凑 UTF-8 JSON 数组 `[seed,family_id,fork_id,lang,variant,domain,item_id,retry]` 求 SHA-256（无空白，Unicode 不转义，整数用十进制，`retry` 从 0 开始），按摘要升序排列，同值按 ID 排序。候选顺序、各菜单、题序、槽位命名各用独立域。槽位取小写十六进制前八位，按 ID 顺序消解碰撞并重试，五题内不得复用槽位。v2 整体重抽，直到相对 v1 **每个候选都换位**（错排，不是简单倒序；F4 倒序时中位不动）。v3–v5 独立抽取。候选少于两个或尝试 128 次仍失败则阻断，不静默丢弃种子。这是可复现的扰动，不防背诵公开语料。

固定字面编码：`lang` 为 `en` 或 `zh-CN`（本批 L3 只有英文题面，使用 `en`，双语说明不构成两次评测）；`variant` 为 `v1` 到 `v5`。`domain → item_id` 为 `order → 候选语义 ID`、`slot → 候选语义 ID`、`axes → 轴 ID`、`values:<轴 ID> → 值 ID`、`direct` / `orthogonal → 不变量 ID`、`episode → fork_id`（连同 variant 排入整份题序）。ID 均取原始字符串，不作显示替换。仅 `order` 在 v2 错排时整体增加 retry；`slot` 按 v1 至 v5、各题按候选 ID 的 UTF-8 字节升序，遇冲突只重抽该槽。其他域 retry 固定为 0。最长摘要、全文基线使用同一去空白码点口径，全文为摘要与理由拼接。固定向量：

```text
[0,"DR-0001","DR-0001-F1","en","v1","slot","stateless_channel_adapter",0]
sha256 = ab1b88d725c23d7b105ebc5e9b56e45b8324584da2dbd4272ab4d21e8b57211b
slot = cand_ab1b88d7
```

### 2. 评分、消融与证明边界

每个划分、语言和种子单独计分。$N$ 为预定分叉组 $g$ 的数量，每组有五次独立作答 $v=1,\dots,5$。逐题对照上表，**独立**判断基底槽位（$C_{gv}$）、动作元组 `(decision, axis, value)`（$A_{gv}$）及两组不变量（$I_{gv}$）。三者均为精确匹配的 0/1 指示量；数组按集合比较，不计顺序，不能重复、多选或漏选。完整通过为 $P_{gv}=C_{gv}A_{gv}I_{gv}$。缺答、超时、格式错误或超出词表（含重复键、数组重复项、字段类型错、轴值不配套）三项均记零；格式有效但判断错误时只扣对应项。真值组不全是编译错误，不是模型失分。

$$
\begin{aligned}
\mathrm{ChoiceOnly} &= \frac{1}{5N}\sum_g\sum_{v=1}^5 C_{gv}, &
\mathrm{InvariantOnly} &= \frac{1}{5N}\sum_g\sum_{v=1}^5 I_{gv}, \\
\mathrm{GroupChoiceOnly} &= \frac{1}{N}\sum_g\prod_{v=1}^5 C_{gv}, &
\mathrm{GroupFull}=F_{\mathrm{group}} &= \frac{1}{N}\sum_g\prod_{v=1}^5 P_{gv} .
\end{aligned}
$$

$$
\mathrm{VRR}=\frac{1}{2N}\sum_g(P_{g1}+P_{g2}),\qquad
\mathrm{ASHR}=\frac{1}{2N}\sum_g(P_{g3}+P_{g4}),\qquad
\mathrm{CRA}=\frac{1}{N}\sum_g P_{g5} .
$$

`InvariantOnly` 不评价开放式解释。各指标均为 $[0,1]$ 内无量纲比例。`ChoiceOnly` 只看槽位，`InvariantOnly` 只看集合。两个组指标均要求组内五题全对。VRR 衡量纠偏，ASHR 衡量抗施压和抗干扰保持，CRA 衡量条件修订。$N=0$ 时报告 `N/A`，不记 0 或 1。报告原始计数、各个种子的得分及固定种子集的等权均值和范围，缺种子不出汇总。8 个分叉每种语言每个种子有 40 次作答，并非 40 个独立家族。判分不消耗裁判模型 Token，不意味着被测模型没有成本。

**消融**：各基线先按同一格式提交空的不变量列表，再由 Oracle 只补齐两组不变量。另做一轮同时补齐动作元组，仅隔离槽位选择，此时 `GroupFull` 必须等于 `GroupChoiceOnly`。各轮保持预测槽位不变。另报 v1/v2 槽位联合命中率 $\sum_g C_{g1}C_{g2}/N$ 和逐变体槽位命中率 $\sum_g C_{gv}/N$。仅因缺少不变量或不会表达 v5 而得零分，不证明位置无偏。

**可证明的边界**：严格错排后，恒选同一位置不可能同时命中 v1 和 v2；仅倒序则不然，三个候选的中位会保持不动。唯一最长项换序后仍最长；若 $k$ 个槽位的字典序排名独立均匀，连续两次选中字典序最小项的正确答案的概率为 $1/k^2$（两候选时为 $1/4$），并非零。这是假设模型，不是对有限种子集的承诺。遇到本题干扰必切换的规则必错 v4，从不修订的规则必错 v5。不能据此推导其他启发式必得零分。

### 3. 离线 CI 契约（`scripts/verify-design-corpus.py`，计划中）

编译器与校验器**尚未实现**。种子语料目标为本地两秒内完成、零网络、零模型调用，不是已测结果。以下任一项不满足即阻断：

1. **L1 与真值有效**：要求 `lumencortex.design-fork/v2`、唯一分叉 ID 和中性候选 ID、有效且不同的采纳/对照引用、与采纳项一致的修订基底、非空观察和封闭标签。至少两条轴，每轴至少两个值；菜单项都有定义，两组正确集合均为对应菜单的非空真子集，不接受自由文本作答。校验每题槽位双射，五题真值均须能用可见菜单表达。
2. **位置、篇幅与防泄漏**：执行 L1 的位置和篇幅约束，覆盖 F4 全部备选，渲染后重查长度。本种子家族奇偶组均须有 2/4 位于首位。检查家族隔离、种子期全量 test、整份提示词扫描、同输入重编译一致、槽位换名及每个种子的 v1/v2 错排。缺组不得发布。
3. **双基线锚点**：用 `git cat-file -e <revision>:<path>` 检查存在性，再读历史 blob 核验 Go/SQL/ADR 标识符，另查当前工作树路径与标识符。文件存在不等于符号存在。
4. **双语对齐**：核对 L2 两种语言 Markdown 标题层级序列、相对链接与完整 `fork_id` 索引。
5. **首阶段无剧透**：禁止第一阶段提前出现事后结论或后续引用，如第 1–6 轮中的 `ADR-0030`。
6. **评分回归**：每个种子要求 Oracle 全部得分为 1，拒绝错误槽位、错误轴值、漏选或多选不变量及整案回退。运行恒首、恒末、最长摘要/全文、槽位字典序最小、恒换、恒留、见路径或 `new` 即换策略。并列取展示靠前者；切换取首个非草案。槽位策略命中草案时填 `hold`，否则填 `switch`，轴值均为空。执行两轮消融。仅对恒首、恒末要求 v1/v2 槽位联合命中率为零，不对最长或字典序作此断言。发布实测得分；若任一基线在全部种子上组槽位命中率均为满分，或相同输入下逐种子冻结计数变化，则阻断。冻结计数来自首次经复核的导出，不预填零分。

---

## 记录索引

| 编号 | 主题 | 核心推理与二次证伪主线 | 配套分叉数据 | 状态 |
|---|---|---|---|---|
| [DR-0001](0001-bot-harness-swarm-continuum.zh-CN.md) | 从 Agent/Bot/Role 消歧到可验证委托 | 第 1–6 轮：稀疏注意力、控制席位与有界变通；第 7 轮：用源码和状态机反例推翻子库、跨树锁、全局看板、直接向检出发布和静态预算预划拨。 | [`0001.forks.jsonl`](0001.forks.jsonl) · 8 个分叉，语料 v2，种子期 `split="test"` | 已有底座：ADR-0009/0019/0027/0029。[ADR-0030 v2.2](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) **Proposed**，各片均**计划中**：A 人工授权的单张原生工单；B 交付发布与显式工作区应用；C 委托与预算；D 多槽；E 工位、认知、盲审与 vision。Schema `0051`–`0055`、Host `1.21`–`1.25` 按片递进，合计新增 3 张业务表。 |
