# 08 — 类型化认知提示通道（Phase 6 Locator-Only 架构与 ID-10 真实 Store 边界验证）

- **状态**：研究层原型 `CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`；**真实 Core Engine 生产 `ID-10` 接线保持 `PRODUCTION_BLOCKER_OPEN`**（严禁在 Core 2.0 `IDEP-P5-2` 完成前宣称生产隐私闭环）
- **Owner §8 强制裁决（Phase 6 架构收敛）**：
  > **Hint 只传 Locator，不持久化历史正文。**
  > **读取时必须严格执行：`Locator → 权威来源 → 权限检查 → 来源暴露登记 → 返回原文`。**
- **原型代码与验证测试**：
  - [`internal/cogevo/eca/hint_channel.go`](../../internal/cogevo/eca/hint_channel.go)（`HintLocator`、`BuildLocatorHintEnvelope`、`ProjectHintMessage`、逐信封动态 `AuditChannelInvariants`）
  - [`internal/cogevo/eca/hint_resolver.go`](../../internal/cogevo/eca/hint_resolver.go)（基于真实 Core SQLite `session.Store` 的五步读取与 `derived_origins` 原子登记 `ResolveHintLocator`）
  - [`internal/cogevo/eca/hint_phase6_test.go`](../../internal/cogevo/eca/hint_phase6_test.go)（红→绿复现 `P5-MEM-10/12/13` + 真实临时 SQLite `session.Store` 撤销/删除/洗白传播端到端测试）

---

## 1. Phase 5 双审发现与 Phase 6 根因修复

| Finding ID | 原问题 | Phase 6 根因修复 |
|---|---|---|
| `P5-MEM-10` (**P1**), Owner §8 | 只追加 `OriginCognitiveHint` 行将源历史正文原文持久化落盘，`PurgeSession` 后正文仍留在消费者会话；且 `internal/session/purge.go:502-510` `copyFilter` 不包含 `'cognitive_hint'` | 架构级收口为 **Locator-Only Hint**（`BuildLocatorHintEnvelope`，`LocatorOnly=true`）：只持久化 `HintLocator{SessionID, FirstSeq, LastSeq, CallID, Ordinal}` 与非源正文的结构化标签，**0 字节历史正文落盘**；若旧调用方仍构造非 Locator 拷贝信封，`AuditChannelInvariants` 如实将 `PurgeRemovesAllCopies` 标为 `false` |
| `P5-MEM-11` | 模型复述提示正文后被当作消费者会话原始证据洗白回 L1，源撤销后仍暴露 | 双重防线：(1) Hint 本身不再携带历史正文，大幅压缩被动洗白面；(2) 读取原文必须走 `ResolveHintLocator`，在返回首字节前于 Core `AdmitExecution` + `SettleExecution` 单事务内将 `(consumer -> source)` 原子写入 `derived_origins`，源撤销后 L2 `SQLiteSnapshotWorld` 自动传递抑制消费者侧复述证据（`TestPhase6Hint_Owner8_RealSQLiteStoreLocatorResolveAndID10Provenance`） |
| `P5-MEM-12` | `ProjectHintMessage` 未拒绝 `LineageComplete=false` 信封，渲染出永远无法撤销的孤立正文 | `ProjectHintMessage` 入口强检 `env == nil || !env.LineageComplete || !ValidHintKinds[env.Kind]`，直接返回空 `protocol.Message{}` |
| `P5-MEM-13`, Astra §3.3 | `AuditChannelInvariants` 将 `RecoveryAndCompactionTraceable`、`WorkflowUnmodified` 硬编码为通道常量，接受 `TTLSteps=1000` / 未知 `Kind` / `EmittedAtStep=0`，只测首个源且短正文 `"b"` 误触发工具 JSON 子串泄漏 | 重写为逐信封动态审计：强制校验 `ValidHintKinds`、`EmittedAtStep > 0`、`TTLSteps == 0`（对不可变追加通道）；逐个测试 `SourceSessionIDs` 全部源撤销；删除 `legacy` 硬编码 `WorkflowUnmodified`；改按 `FirstSeq == 2` 与标记检测 `Extract` 泄漏 |
| Astra §3.1 (`HintID` 缺 `Seq`) | `Seq=10` 与 `Seq=99` 产生相同 `HintID` 且仅截断 64-bit | `computeHintID` 绑定全部 `HintLocator.Canonical()`（含 `FirstSeq`/`LastSeq`/`CallID`/`Ordinal`）并扩展至 128-bit（32 hex chars） |
| `P5-MEM-14` | 以 `role="user"` 递送正文存在跨会话提示注入风险 | Locator-only 通道不再在 `role="user"` 槽位注入跨会话原始文本；同时在 `IDEP-P5-2` 明确 Core 2.0 需区分非用户角色或严格框架前缀边界 |
| `P5-MEM-15` | 缓存仿真显示剩余 >91 轮后追加式略贵于 mid-TTL（200 轮 `$0.558972` vs `$0.558655`），不能以成本最优论证追加式默认 | **修正决策理由**：`ChannelImmutableSideNotice`（`TTLSteps=0`）作为默认通道的唯一理由是**血缘可追溯性、Recovery/Compaction 确定性与跨 Provider 零缓存断点假设**，而非全轮次绝对成本最低（所有类型化通道总输入均在基线 `0.2%` 内；撤回占位符替换本身会触发一次前缀失效，已诚实记录于边界） |

---

## 2. 形式化契约与五步读取链路（Owner §8）

### 2.1 持久化信封（零历史正文落盘）
$$\mathcal{H}_{\text{loc}} = \langle \text{HintID}_{128\text{b}},\; \text{Origin}=\texttt{"cognitive\_hint"},\; \text{Kind} \in \mathcal{K}_{\text{valid}},\; \text{Locators}=[\langle \text{sid}, \text{seq}_1, \text{seq}_2, \text{callId}, \text{ord}\rangle],\;\text{LocatorOnly}=\top,\; \text{FenceEpoch},\; \text{TTLSteps}=0,\; \text{EmittedAtStep}>0 \rangle$$

- **正常投影**：`[cognitive_hint:<kind> hint_id=<id> locators=<sid#seq...> read_via=read_thread] <structural_label>`（**不含任何源消息正文**）；
- **撤销投影**：当 `SourceSessionIDs` 中任一源命中 `source_fences` 时，确定性投影为 `WithdrawnHintPlaceholder`；
- **索引隔离**：`sessionlog.Extract` 原生跳过 `Origin == OriginCognitiveHint`（注意：若上游丢失 `Origin` 字段将失去该隔离，故生产写路径必须持久化保存 `Origin`）。

### 2.2 按需读取五步管线（[`hint_resolver.go`](../../internal/cogevo/eca/hint_resolver.go)）
当模型决定采纳 Locator 提示读取原始历史证据时，必须经由 `ResolveHintLocator`（生产中对接既有 `read_thread` 工具链路）：
1. **Locator 校验**：要求 `SessionID != ""` 且 `FirstSeq > 0`；
2. **权威源读取**：直接从 Core `session.Store.EachMessageFrom` 读取 `(SessionID, FirstSeq..LastSeq, CallID, Ordinal)`，跳过 `OriginCognitiveHint` 行；
3. **实时权限检查**：查询实时 `Store.SessionFenced` 与 `Store.SessionWithdrawn`，命中即 fail-closed 返回 `ErrHintSourceFenced`；
4. **原子暴露登记**：在返回任何字节前，调用 Core `Store.AdmitExecution` + `Store.SettleExecution` 于单个 SQLite `writeTx` 中执行 `commitFenced`（含传递围栏检查）并持久化 `derived_origins(consumer -> source, lineage_complete=1)`；
5. **返回有界原文**：以 `cutUTF8Head` 返回合法 UTF-8 有界原文（$\le 4\text{ KiB}$）。

---

## 3. 真实 Engine `ID-10` 生产边界诚实声明（`PRODUCTION_BLOCKER_OPEN`）

> [!CAUTION]
> **原型与临时 `session.Store` 验证通过 $\neq$ 生产 `ID-10` 关闭！**
> `AuditChannelInvariants.EngineID10Wired` 严格维持 **`false`**。以下四项必须由 Core 2.0 协调落地（登记于 [`14-core-2.0-integration.md`](14-core-2.0-integration.md) `IDEP-P5-2`）并经真实 `runtime.Engine` 端到端撤销/删除/恢复/压缩实测后，方可关闭生产 `ID-10`：
> 1. **`internal/session/purge.go:502-510` (`copyFilter`)**：当前仅覆盖 `('task_result','knowledge','runtime_notice')` 且按字面 `session_id` 匹配，未纳入 `'cognitive_hint'` 与基于 `derived_origins` 边的清除；
> 2. **Engine 消息写入与 `Origin` 持久化**：`protocol.Message` 新增/登记 `OriginCognitiveHint` 并在 `internal/agent/loop.go` / `provenance.go` 接通发射与投影；
> 3. **Recovery / Compaction 投影重演**：确认 `runtime.ResetContext` 与 `repairStateMachine` 在重置、压缩与崩溃重启后仍完整保留撤销占位符与 `derived_origins` 边界；
> 4. **双 Epoch 对齐**：生产中将提示发射的 `FenceEpoch` 统一绑定至 Core `SELECT COALESCE(MAX(epoch),0) FROM source_fences`（消除当前原型 `NavIndex.Epoch()` 与 SQLite `source_fences.epoch` 两条独立代际源的漂移风险）。
