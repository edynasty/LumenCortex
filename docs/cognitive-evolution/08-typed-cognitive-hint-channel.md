# 08 — 类型化认知提示通道（Typed Cognitive Hint Channel）

- **状态**：`PROPOSED_PHASE4_CANDIDATE`（新建文档；完整回应 Phase 4 §8、Astra `CE-11` 与 Carbon Phase 3 自省纠偏 `S-3`）
- **原型代码**：`internal/cogevo/eca/hint_channel.go`
- **核心集成依赖**：[`ID-09`、`ID-10`、`ID-11`、`ID-12`](14-core-2.0-integration.md)（在 `ID-10` 未正式合入生产循环前，任何携带源文本的跨会话推送通道均处于生产阻断状态）
- **对应实验**：`EXP-010` Part 4（6 项硬不变量审计 + 真实前缀 KV-Cache 经济学仿真）

---

## 1. 理论基础（Theoretical Foundation）

类型化认知提示通道解决的是 LLM Agent 工程与认知架构交界处的三个第一性原理问题：

1. **观察事实与元认知建议的通道隔离（Data vs. Advisory Separation）**：工具返回值（`ToolResult.Content`）是环境反馈的原始物理观察；认知提示（先例定位、诊断模式、软完成接地）是 Framework 派生的建议。两者共享同一原始文本字段必然违反关注点分离，破坏下游结构化消费者（JSON 解析、`ReceiptNotes`、Workflow）与证据边界；
2. **血缘传播与隐私删除完备性（Information-Flow Provenance，ADR-0018/0023）**：任何跨会话派生的提示在语义上都是源会话的衍生制品；其通道契约必须原生携带显式 `SourceSessionIDs` 并触发原子 `derived_edges` 写入，使后续 `Revoke` / `PurgeSession` 无需依赖脆弱的“正文中是否恰好出现字面 ID”字符串匹配；
3. **前缀 KV-Cache 经济学与“字节缩减 $\neq$ 美元缩减”悖论（Carbon 自省纠偏 `S-3`）**：现代推理提供商（如 DeepSeek 10:1 缓存折扣：未命中 `$0.30/1M`，命中 `$0.03/1M`）按**最长公共前缀（LCP）**匹配 KV-Cache。若为了节省序列字节而在对话历史**前缀中间**插入并在 TTL 到期后删除提示，**每一次 TTL 删除都会击穿其后全部历史轮次的 KV-Cache，导致实际 API 成本反超“永不删除的不可变提示”！** 只有将瞬态 TTL 提示严格渲染在最终缓存断点之后的**无缓存动态尾部（Uncached Tail）**，才能同时实现零前缀击穿与零复利携带。

---

## 2. 真实问题（Real Problem）

Opus 此前采用的 `AfterToolCall` Hook 字符串追加方案（`ToolResult.Content += "\n\n[hook] ..."`）在双审查与实测中暴露出 **5 项结构性缺陷**：
1. **破坏原始工具 JSON 与 `ReceiptNotes`（`CE-11` / `ID-11`）**：Core 中 `internal/agent/receipt_notes.go` 使用严格 JSON 解码（`DisallowUnknownFields`）识别 `note_write` 响应。一旦在 `note_write` 失败结果后追加 `[hook]` 文本，不仅破坏 `json.Valid`，还会在该会话剩余轮次中**永久关闭 `ReceiptNotes` 优化**，迫使前端 Task State 块反复变更并持续击穿全前缀 KV-Cache！
2. **绕过 `ID-10` 隐私撤销与物理清理（`HOOK-PROBE H-HOOK-4` / `CE-11`）**：`internal/agent/provenance.go:resultSessions` 仅提取 `recall` / `read_thread` 的源会话边；Hook 追加文本没有边记录，源会话被撤销后不会自动围栏消费会话，若摘要未含字面源 ID 则连 `PurgeSession` 都清理不掉残留副本；
3. **自我强化回环（`G4`）**：`[hook]` 文本直接落盘在工具行中，会被后续 L1 证据检索重新索引为“工具真实打印的错误”，必须额外维护脆弱的文本后缀剥离日志；
4. **传统 mid-prefix TTL 槽的隐藏成本陷阱（Carbon `S-3` 自我证伪）**：Phase 3 初步设想的“在触发点插入瞬态 TTL 提示并在 2 步后删除”虽然把提示字节降了 13 倍，但在 40 轮会话实测中触发 3 次前缀缓存失效，反而比不可变侧栏消息贵 **2.86 倍**！

---

## 3. 形式化定义（Formal Definition）

### 3.1 `CognitiveHintEnvelope` 类型化信封
$$\mathcal{H} = \langle \text{HintID},\; \text{Origin} = \texttt{"cognitive\_hint"},\; \text{Kind},\; \text{TargetCallID},\; \mathcal{P}_{\text{src}},\; \text{FenceEpoch},\; \text{Body}_{\le 320\text{ B}},\; \text{TTLSteps} \rangle$$
其中：
- `Kind` $\in \{\texttt{precedent\_locator},\; \texttt{diagnostic\_schema},\; \texttt{completion\_grounding}\}$；
- $\mathcal{P}_{\text{src}} = \text{SourceSessionIDs}$ 为不可省略的血缘会话集（跨会话提示严禁为空）；
- `Origin = "cognitive_hint"` 与工具角色消息彻底隔离。

### 3.2 四种候选通道形式化对比（Phase 4 §8 必选对比）

| 通道方案 | 渲染位置 | 持久/瞬态 | 原 JSON & `ReceiptNotes` | `ID-10` 撤销与 Purge | 不被再索引 | KV-Cache 失效次数（40 轮 / 200 轮） | 边际成本 ΔUSD（40 轮 / 200 轮） | 裁决 |
|---|---|---|---|---|---|---:|---:|---|
| **A. `legacy_hook_append`**（Opus D-04） | 拼接到 `ToolResult.Content` | 持久污染 | **FAIL** | **FAIL** | **FAIL** | 5 / 24 | `+$0.026684` / `+$0.563124` | **否决（不得用于生产）** |
| **B. `mid_prefix_ephemeral_ttl`**（Carbon Phase 3 初想） | 历史前缀中间插入，TTL 后删 | 瞬态（改前缀） | PASS | PASS | PASS | **3 / 3**（每次到期破缓存！） | `+$0.000727` / `+$0.000727` | **自我否决（反直觉更贵！）** |
| **C. `immutable_typed_side_notice`**（更简备选） | 追加独立 `OriginCognitiveHint` 消息 | 不可变追加 | PASS | PASS | PASS | **0 / 0** | `+$0.000254` / `+$0.001044` | **最简兼容备选**（若提供商不支持尾槽断点） |
| **D. `uncached_tail_typed_hint`**（ECA Phase 4 推荐） | 稳定历史只追加；活跃 TTL 提示**严格渲染在最终缓存断点之后的无缓存动态尾部** | 逻辑审计持久 + 视图瞬态尾部 | **PASS** | **PASS** | **PASS** | **0 / 0** | **`+$0.000144` / `+$0.000144`** | **唯一推荐**（不变量全过 + 字节与美元双最优） |

---

## 4. 核心算法（Core Algorithm）

实现于 `internal/cogevo/eca/hint_channel.go`：

1. **信封构造与有界净化（`BuildTypedHintEnvelope`）**：强制截断正文至有效 UTF-8 $\le 320\text{ B}$，去重 `SourceSessionIDs`，生成确定性内容摘要 `HintID`；
2. **投影解耦算法（`uncached_tail_typed_hint` 请求组装）**：
   - **存储/审计层（持久化与恢复兼容）**：原始 `ToolResult` 零修改写入 `session_messages`；提示元数据以独立类型化记录（`Origin = "cognitive_hint"`）持久化，并由 Agent Loop 原子写入 `derived_edges(consumer_session, source_session)`（`ID-10`）；
   - **推理请求投影层**：前缀 $M_{0..k}$ 严格只包含不可变系统提示、稳定 Task State（受 `ReceiptNotes` 保护）与历史对话；当存在未过期（`turn - emittedAt < ttlSteps`）且未围栏的提示时，**仅附加于 $M_{k}$ 之后的无缓存尾部槽**；到期或源会话 `FenceEpoch` 推进后自动不再投影；
   - **压缩与恢复契约兼容（Compaction / Recovery）**：上下文压缩器（Compaction）直接忽略过期 `OriginCognitiveHint` 记录，永不将其摘要为永久事实；Crash Recovery 按事件序号重放时，直接从 `EmittedAtStep + TTLSteps` 确定性恢复当前活跃尾槽，不破坏 ADR-0025 恢复契约；
   - **L1 索引隔离**：`sessionlog.Extract` 遇到 `m.Origin == OriginCognitiveHint` 直接跳过，彻底免除脆弱的文本后缀剥离日志。

---

## 5. 状态与数据结构（State & Data Structures）

- `CognitiveHintEnvelope`（`hint_channel.go:26-37`）：JSON 可序列化类型化契约；
- `HintDeliveryChannel`（`hint_channel.go:66-82`）：四通道枚举；
- `ChannelInvariantReport`（`hint_channel.go:85-94`）：6 项硬不变量逐项审计结果；
- `ChannelCostReport` & `PricingModel`（`hint_channel.go:98-111, 204-214`）：严格分离 `HintSerializedBytes`、`TotalInputTokens`、`CachedInputTokens`、`UncachedInputTokens`、`CacheHitRatio`、`CacheInvalidations` 与 `EstimatedInputCostUSD`。

---

## 6. 安全不变量（Safety Invariants — Phase 4 §8 全部 6 项硬约束）

1. **`RawToolResultJSONIntact`**：原始 `ToolResult.Content` 字节级零修改，JSON 语义 100% 完好；
2. **`ReceiptNotesIntact`**：`note_write` 严格 JSON 解码器（`DisallowUnknownFields`）不受任何干扰，`ReceiptNotes` 缓存保护保持启用；
3. **`WorkflowUnmodified`**：Workflow 永远只观察干净的原始工具结果（与 `ID-09` 互补并从根源消除污染）；
4. **`ID10RevokePropagates`**：每次跨会话提示写入 `derived_edges`，撤销源会话立即传递围栏至消费会话；
5. **`PurgeRemovesAllCopies`**：即使提示正文不包含字面源会话 ID，物理删除（`PurgeSession`）仍可通过边关系 100% 清除所有衍生提示副本；
6. **`NonReindexedAsRawFact`**：L1 索引器强制跳过 `OriginCognitiveHint`，绝不将提示当作原始观察证据再次索引。

---

## 7. 计算成本（Computational Cost）

- 信封构造与去重：$O(|\mathcal{P}_{\text{src}}| + |\text{Body}|)$，实测 $< 0.01\text{ ms}$；
- **真实 KV-Cache 经济学对比（DeepSeek 峰值定价：未缓存 `$0.30/1M`，缓存 `$0.03/1M`，`3.5 B/token`，3 条提示）**：
  - **40 轮 TB2 规模**：`uncached_tail_typed_hint` 仅增加 `1,680 B` 提示字节、**0 次缓存失效**、**`+$0.000144`**；显著优于 `immutable_typed_side_notice`（`22,120 B`，0 次失效，`+$0.000254`）、`mid_prefix_ephemeral_ttl`（`1,680 B`，**3 次失效**，`+$0.000727` — 贵 **2.86×**于不可变通道！）与 `legacy_hook_append`（破坏 `ReceiptNotes`，5 次失效，**`+$0.026684`** — 贵 **185×**！）；
  - **200 轮 OMP 规模**：`uncached_tail_typed_hint` 仍保持 **`+$0.000144`（0 次失效）**，而 `legacy_hook_append` 飙升至 **`+$0.563124`（24 次失效，贵 3,911×！）**。

---

## 8. 可证伪假设（Falsifiable Hypotheses）

| ID | 假设陈述 | 层次 | 验证实验 | 证伪条件 | 当前状态 |
|---|---|---|---|---|---|
| **H-CHAN-1** | `legacy_hook_append` 违反原始 JSON、`ReceiptNotes`、`ID-10` 撤销、无字面 ID 删除及不重索引 5 项不变量，而类型化通道 6/6 全通过 | L1（不变量验证） | `EXP-010` Part 4 + `eca_test.go` | 任意类型化通道不变量失败 | **L1 已证实（6/6 PASS vs 1/6 FAIL）** |
| **H-CHAN-2** | 在 10:1 前缀缓存折扣下，`mid_prefix_ephemeral_ttl` 因 TTL 删减破坏前缀，40 轮会话边际美元成本高于 `immutable_typed_side_notice`；而 `uncached_tail_typed_hint` 在 40 轮与 200 轮均取得最低成本 | L1（经济学仿真） | `EXP-010` Part 4 | 仿真中 `mid_prefix_ephemeral_ttl` 比 `uncached_tail_typed_hint` 更便宜 | **L1 仿真已证实**（40 轮：`$0.000144 < $0.000254 < $0.000727 < $0.026684`） |
| **H-CHAN-3** | 在真实 Provider（Sub2API DeepSeek 路由）上，将提示放在最后一个缓存断点之后的尾部消息确实产生 0 次前缀缓存失效，且模型对尾部类型化提示的注意力采纳率不低于内联工具文本 | L3（真实网关 + 模型） | `EXP-002-R` M1 | 网关未命中缓存或模型完全忽略尾部类型化提示 | **`UNPROVEN`（待 `EXP-002-R` 实测）** |

---

## 9. 实验结果（Experimental Results）

来源：`docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json`（Part 4）：

- **6 项硬不变量审计**：
  - `legacy_hook_append`：`RawJSON=false`, `ReceiptNotes=false`, `Workflow=true (with ID-09)`, `ID10Revoke=false`, `Purge=false`, `NonReindexed=false` → **`AllInvariantsPass = false`**；
  - `mid_prefix_ephemeral_ttl` / `immutable_typed_side_notice` / `uncached_tail_typed_hint` → 全部 **`6/6 AllInvariantsPass = true`**；
- **40 轮 TB2 规模 / 200 轮 OMP 规模 KV-Cache 成本**：详见 §3.2 与 §7 精确对照表；若实测某上游 Provider 不支持尾部动态区（即整个请求前缀自动缓存且忽略尾部分割），则安全降级为 **方案 C `immutable_typed_side_notice`**（0 次缓存失效，40 轮仅 `+$0.000254`，200 轮仅 `+$0.001044`，且 6 项不变量同样 100% 满足）。

---

## 10. 已知限制（Known Limitations）

1. **仿真未含真实上游缓存实现细节**：DeepSeek / OpenAI 自动前缀缓存按 token 块粒度（如 64 tokens）对齐，而 `SimulateChannelEconomics` 按段级精确 LCP 建模；尾部最后 64-token 块可能产生微小对齐差异，需在 `EXP-002-R` 实测真实 `cached_tokens`；
2. **尚未接入生产 Agent Loop（`ID-10` / `ID-12` 未实施）**：按 Phase 4 边界，本通道仅在 `internal/cogevo/eca/` 完成原型与审计，未触碰 `internal/agent/loop.go` 或 `protocol.Message` 生产代码；
3. **无模型注意力对比数据**：尾部独立 `OriginCognitiveHint` 消息与紧邻失败工具行的内联位置在模型注意力权重上的差异，在真实模型测试前属于未知数。

---

## 11. 尚未解决的问题（Open Questions）

1. 在 `EXP-002-R` 中，当上游网关存在 `cached_tokens` 报告时，`uncached_tail_typed_hint` 与 `immutable_typed_side_notice` 的实测缓存命中率与模型采纳率差异几何？
2. 若将来进入 Core 2.0 生产实现（`ID-12`），`OriginCognitiveHint` 应映射为独立 `protocol.Message.Origin` 常量（零 schema 迁移，仅复用现有 `origin` 字符串列）还是投影层虚拟尾部块？
3. 若单轮内同时存在 L3 先例提示、L4 诊断模式提示与软完成提示，它们在 320 B 尾部槽内的确定性优先级排序如何制定（当前建议：完成接地 > 诊断模式 > 先例定位，每轮至多 1 条）？
