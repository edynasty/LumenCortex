# 08 — 类型化认知提示通道（Typed Cognitive Hint Channel — DF-6 Append-Only Default）

- **状态**：`PHASE5_CONVERGED_CANDIDATE`（`DF-6` 实施范围；原则 #7/#8/#9/#10 已冻结；真实 Core Engine `ID-10` 接线仍为 **`PRODUCTION_BLOCKER_OPEN`**）
- **原型代码**：[`internal/cogevo/eca/hint_channel.go`](../../internal/cogevo/eca/hint_channel.go)、[`internal/cogevo/sessionlog/unit.go`](../../internal/cogevo/sessionlog/unit.go)
- **核心集成依赖**：[`ID-09`、`ID-10`、`ID-11`、`ID-12`](14-core-2.0-integration.md)（在 `ID-10` 生产边界合入并独立验证前，跨会话提示通道严禁启用）
- **对应实验**：[`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) Part 4（渠道区分审计 + 等条件/含扰动双重缓存经济学仿真）

---

## 1. Phase 5 关键决策变更（`DF-6`：从尾槽 TTL 转向追加式不可变类型化提示）

Phase 4 曾将 `uncached_tail_typed_hint`（瞬态 TTL 尾槽）列为唯一推荐。Opus（`OPUS-ECA-11/16`）与 Astra（`P4-08/09`）独立指出了两项关键现实：
1. **恢复/压缩可追溯性缺陷（`OPUS-ECA-16`）**：任何带 `TTLSteps > 0` 的瞬态隐藏通道在 TTL 到期后从上下文投影消失，若模型已在后续轮次依据该提示作出决定，压缩（Compaction）与崩溃恢复（Recovery）均难以审计其来源链，且强依赖各上游 Provider 是否真的尊重动态尾槽断点；
2. **等条件成本差异微乎其微（`OPUS-ECA-11` / `P4-09`）**：Phase 4 报告的 `3,911×` 是“含 `ReceiptNotes` 破坏与 600B 正文的边际差额比”，而非等条件总输入成本比！在 `EXP-011` Part 4 等条件（同 280B 正文、无合成扰动）下：
   - 40 轮 TB2 规模：`immutable_typed_side_notice` 总输入成本 `$0.036154`（相对无提示 `1.0071×`）vs `uncached_tail_typed_hint` `$0.036043`（`1.0040×`，且产生 6 次尾部段失配）；
   - 200 轮 OMP 规模：`immutable_typed_side_notice` `$0.558972`（`1.0019×`）vs `uncached_tail_typed_hint` `$0.558072`（`1.0003×`）——**总成本差距不到 `0.16%`**！

因此，按 **`DF-6`** 裁决：
- **默认生产候选通道正式定为 `ChannelImmutableSideNotice`（`immutable_typed_side_notice`）**：追加式、不可变、带独立 `Origin = "cognitive_hint"` 的类型化侧栏消息；**0 次前缀缓存失效、0 次段失配、跨 Provider 无假设、Compaction/Recovery 全程可审计**；
- **撤销投影占位符（`WithdrawnHintPlaceholder`）**：当 `SourceSessionIDs` 中任一源会话被围栏或物理清除（`PurgeSession`）时，`ProjectHintMessage` 确定性替换为 `"[cognitive_hint: withdrawn due to source revocation]"`，既保持追加式历史可审计，又彻底不泄露撤销内容；
- **`uncached_tail_typed_hint` 降级为实验性非默认对照臂**（仅可在 `EXP-002-R` 实测上游 `cached_tokens` 时作为可选对照，不作为默认架构依赖）。

---

## 2. 形式化契约与 Phase 5 缺陷修复

### 2.1 `CognitiveHintEnvelope`（修复 `OPUS-ECA-10` 与 Astra `P4-08`）
$$\mathcal{H} = \langle \text{HintID},\; \text{Origin}=\texttt{"cognitive\_hint"},\; \text{Kind},\; \text{TargetCallID},\; \mathcal{P}_{\text{src}},\; \text{FenceEpoch},\; \text{LineageComplete},\; \text{Body}_{\le 320\text{ B}},\; \text{TTLSteps},\; \text{EmittedAtStep} \rangle$$
- **`HintID` 完整身份绑定（`P4-08`）**：哈希覆盖 `Kind | TargetCallID | sorted(SourceSessionIDs) | FenceEpoch | EmittedAtStep | Body`，杜绝不同源、代际或步数碰撞；
- **血缘完备性硬校验（`OPUS-ECA-10`）**：若 `SourceSessionIDs` 为空或含空字符串，置 `LineageComplete = false`，审计与投影均拒绝作为有效跨会话提示；
- **原生索引跳过（`P4-08`）**：[`sessionlog.Extract`](../../internal/cogevo/sessionlog/unit.go) 原生跳过 `m.Origin == OriginCognitiveHint`，`AuditChannelInvariants` 直接调用真实 `sessionlog.Extract`（零测试侧预过滤！）验证不重索引不变量。

### 2.2 四通道全量区分审计（`EXP-011` Part 4）

| 通道 | RawJSON & ReceiptNotes | ID-10 原型血缘 & Purge | 原生 `Extract` 跳过 | Recovery/Compaction 可追溯 | 前缀缓存无失效 | **`AllDF6InvariantsPass`** | **`EngineID10Wired`** |
|---|---|---|---|---|---|---|---|
| `legacy_hook_append` | FAIL | FAIL | FAIL | FAIL | FAIL | **FAIL** | `false` |
| `mid_prefix_ephemeral_ttl` (TTL=2) | PASS | PASS | PASS | **FAIL** | **FAIL** | **FAIL** | `false` |
| **`immutable_typed_side_notice` (DF-6 默认)** | **PASS** | **PASS** | **PASS** | **PASS** | **PASS** | **PASS** | **`false`（`CE-11` 未合入）** |
| `uncached_tail_typed_hint` (TTL=2, 非默认) | PASS | PASS | PASS | **FAIL** | PASS | **FAIL** | `false` |

---

## 3. 缓存经济学：等条件 vs. 含旧通道 `ReceiptNotes` 扰动（`OPUS-ECA-11` / `P4-09`）

完整数据见 [`exp011-results.json`](experiments/EXP-011/results/exp011-results.json) Part 4（输入侧 LCP 模拟，未计输出 token 与 64-token 块对齐，实测留待 `EXP-002-R`）：

### 3.1 等条件对比（均 `280 B` 正文，关闭合成 `task_state` 扰动）

| 通道 | 40 轮总输入 USD | 40 轮总比值 | 40 轮缓存失效 / 全段失配 | 200 轮总输入 USD | 200 轮总比值 | 200 轮缓存失效 / 全段失配 |
|---|---:|---:|---:|---:|---:|---:|
| 无提示基线 | `$0.035899` | `1.0000×` | `0 / 0` | `$0.557928` | `1.0000×` | `0 / 0` |
| `legacy_hook_append` (无扰动) | `$0.036154` | `1.0071×` | `0 / 0` | `$0.558972` | `1.0019×` | `0 / 0` |
| `mid_prefix_ephemeral_ttl` | `$0.036627` | `1.0203×` | `3 / 3` | `$0.558655` | `1.0013×` | `3 / 3` |
| **`immutable_typed_side_notice` (DF-6 默认)** | **`$0.036154`** | **`1.0071×`** | **`0 / 0`** | **`$0.558972`** | **`1.0019×`** | **`0 / 0`** |
| `uncached_tail_typed_hint` | `$0.036043` | `1.0040×` | `0 / 6` | `$0.558072` | `1.0003×` | `0 / 6` |

### 3.2 含旧通道 `ReceiptNotes` 破坏（`legacy` `600 B` + 每 8 轮前缀重建）
当 `legacy_hook_append` 破坏 `note_write` 严格 JSON 并使 `ReceiptNotes` 失效时：40 轮总输入成本升至 **`$0.062583`（`1.7433×` 总输入，5 次前缀失效）**，200 轮总输入成本升至 **`$1.121052`（`2.0093×` 总输入，24 次前缀失效）**；同期 `immutable_typed_side_notice` 维持 `1.0071×` / `1.0019×`（`0 / 0` 失效）。*(边际 ΔUSD 仅作辅助说明，不再脱离总输入成本单独引用倍数。)*

---

## 4. `ID-10` 生产最小暴露边界与显式阻断声明（`CE-11` / Owner §9）

> [!CAUTION]
> **生产阻断状态保持开启（`PRODUCTION_BLOCKER_OPEN`）**：`internal/cogevo/eca/hint_channel.go` 仅验证原型语义与通道不变量（`EngineID10Wired: false`），**绝未修改生产 Core 的 `internal/agent/loop.go` 或 `internal/agent/provenance.go`**。

未来若经 Owner 批准进入 Core 生产集成，最小暴露边界（`ID-10` + `ID-12`）仅需四处受控改动：
1. 在 `protocol.Message.Origin` 登记只读常量 `OriginCognitiveHint = "cognitive_hint"`（复用既有字符串列，零 schema 迁移）；
2. 在引擎消息追加点写入独立 `OriginCognitiveHint` 消息（原始 `ToolResult.Content` 字节级零修改）；
3. 在同一存储事务内，于 `internal/agent/provenance.go` 将 `CognitiveHintEnvelope.SourceSessionIDs` 原子写入 `derived_origins` 边并校验 `FenceEpoch`（若 `LineageComplete == false` 或 `FenceEpoch` 推进则 fail-closed 拒绝暴露）；
4. 在模型请求投影层读取当前 `source_fences`，将命中已围栏源的 `OriginCognitiveHint` 消息确定性投影为 `WithdrawnHintPlaceholder`，并在 `sessionlog.Extract` / Compaction 中隔离。
