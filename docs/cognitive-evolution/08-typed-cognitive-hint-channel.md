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

### 2.2 按需读取六步安全管线（[`hint_resolver.go`](../../internal/cogevo/eca/hint_resolver.go)，Phase 7 修复 `P6-ID10-02/06/07/08/09`）
当模型决定采纳 Locator 提示读取原始历史证据时，必须经由 `ResolveHintLocator` / `ResolveHintEnvelopeLocator` / `ResolveHintWithTargetRef`（生产中对接既有 `read_thread` 工具链路）：
1. **Locator 与信封校验**：要求 `SessionID` 匹配安全标识符字符集、`FirstSeq >= 0`（匹配 Core 0-based `seq`；修正原 `FirstSeq > 0` 笔误，`P6-ID10-04`）、`Ordinal >= 0`、`CallID` 合法；`BuildLocatorHintEnvelope` 自动去重 `cleanLocs` 并要求结构化标签满足 `ValidStructuralLabel`（`^[A-Za-z0-9_.:=,/-]{0,120}$`，`P6-ID10-03`）；旧带正文构造函数显式更名为 `DeprecatedLegacyBuildTypedHintEnvelope[AtStep]`（`P6-ID10-05`）；
2. **读前权限/围栏预检（先查后读，`P6-ID10-06`）**：在将任何源消息字节读入 Go 内存**之前**，对**全部共同来源 `SourceSessionIDs` 与消费者自身**检查 `SessionFenced` 与 `SessionWithdrawn`——已物理删除/撤销源立即返回 `ErrHintSourceFenced`（不误报 `NotFound`，零密文入堆）；
3. **严格权威源读取（`P6-ID10-02`）**：从 Core `session.Store.EachMessageFrom` 读取，跳过 `OriginCognitiveHint`；当 `Ordinal > 0` 时严格校验 `1 <= Ordinal <= len(ToolCalls)` 与 `CallID` 匹配，越界或失配立即失败返回 `ErrHintSourceNotFound`（绝不回退兄弟调用或 `assistant` 正文）；`Ordinal == 0 && CallID == ""` 时支持纯工具调用 `assistant` 行；
4. **多源暴露血缘登记（两阶段 Core Store 写事务，`P6-ID10-06/07/09`）**：调用 Core `Store.AdmitExecution` + `SettleExecution`（两段独立 `BEGIN IMMEDIATE` 写事务，非单事务；生产单事务合并至 `CommitToolResult + AdmitRequest` 已登记 `IDEP-P5-2`），在单次 `SettleExecution` 内执行 `commitFenced` 并为**全部非自身共同来源**写入 `derived_origins` 边；支持调用方传入 Core `projection.go:edgeRows` 识别的 `TargetRef`（`message:<cons>:<seq>` / `tool:<req>:<call>`）以实现行级 `Withheld` + `AcknowledgeProjection` 恢复而非永久 `unmapped_source` 隔离；
5. **返回前 Window W2 TOCTOU 复检（`P6-ID10-06`）**：`SettleExecution` 提交后、返回任何原文前，二次复检消费者与全部源会话的 `SessionFenced` / `SessionWithdrawn`，若在窗口 W2 内被撤销则清零文本返回 `ErrHintSourceFenced`；
6. **返回有界原文与可擦除工具载荷（`P6-ID10-08`）**：以 `cutUTF8Head` 返回合法 UTF-8 有界原文，并提供 `FormatPurgeSafeToolPayload()`（输出含 `"id"` 与 `"sourceSessionIds"` 的 `read_thread` 兼容 JSON，确保写入 `role='tool'` 行时经 Core `BeginPrivacyDeletion` + `PurgeStep` + `VACUUM` 物理擦除至 **0 字节明文残留**）。

### 2.3 L1 跨层反洗白与合成笔记围栏（Phase 7 修复 `P6-ID10-01`）
- `NavIndex` 通过 `NavConfig.DerivedFrom` / `RebuildWithDerived` 复用 `computeTransitiveFencedSessions` 展开 `derived_origins` 传递围栏，并在 `Navigate` 中对候选会话的全部传递祖先同步执行 `g.fenced` 与 `liveAuthorized`（生产接线须绑定 `SessionWithdrawn` 而非投影确认后会归 `false` 的 `SessionFenced`）；
- `EpisodeNoteToCorpusSession` 在返回的 `corpus.Session.ProvenanceSources` 中强制保留真实 `ProvenanceSource` / `SessionID` / `LineageRoot`（无来源则 fail-closed 返回 `nil`），杜绝合成 `"note_*"` ID 绕过 SQLite `source_fences`。

---

## 3. 真实 Engine `ID-10` 生产边界诚实声明（`PRODUCTION_BLOCKER_OPEN`）

> [!CAUTION]
> **原型与临时 `session.Store` 验证通过 $\neq$ 生产 `ID-10` 关闭！**
> `AuditChannelInvariants.EngineID10Wired` 严格维持 **`false`**。以下五项必须由 Core 2.0 协调落地（登记于 [`14-core-2.0-integration.md`](14-core-2.0-integration.md) `IDEP-P5-2`）并经真实 `runtime.Engine` 端到端撤销/删除/恢复/压缩实测后，方可关闭生产 `ID-10`：
> 1. **`internal/session/purge.go:485-510` (`copyFilter`，`P6-ID10-08`)**：当前仅覆盖 `('task_result','knowledge','runtime_notice')` 且按字面 `session_id` 子串匹配，未纳入 `'cognitive_hint'` 与基于 `derived_origins` `target_ref` 行的物理擦除；生产同时禁止裸写无源 ID 的解析文本；
> 2. **Engine 消息写入、单事务门控与 `Origin` 持久化**：`protocol.Message` 登记 `OriginCognitiveHint`，在 `internal/agent/loop.go` / `provenance.go` 接通发射与投影，并将提示读取暴露登记收口至 `CommitToolResult` + `AdmitRequest` 单事务边界；
> 3. **Recovery / Compaction 与并行工具组约束（`P6-ID10-09`）**：暴露边必须绑定 `tool:<req>:<call>` 或 `message:<sid>:<seq>` 避免 `unmapped_source`；提示行严禁插在未闭合并行工具组之间（避免 `window.ErrUnpaired`）；恢复加载需支持已落盘提示行的围栏遮蔽重投影；
> 4. **推理 `Echo` 保留（`P6-ID10-09`）**：`internal/agent/transcript.go:556,611` 对 `OriginCognitiveHint` 豁免 `Role=="user"` 清空 `r.turn` 推理回显的副作用；
> 5. **双 Epoch 对齐**：生产中将提示发射的 `FenceEpoch` 统一绑定至 Core `SELECT COALESCE(MAX(epoch),0) FROM source_fences`。

### 独立复验要求（供 Carbon & Astra）
- 重跑 `go test -race -count=1 -v -run "TestPhase7ID10|TestPhase7L1|TestPhase6Hint" ./internal/cogevo/eca`，独立核验六阶段（Locator 创建、严格 Ordinal 读取、读前围栏+Window W2 TOCTOU+多源登记、L1 `NavIndex` & `EpisodeNoteToCorpusSession` 传递反洗白、`FormatPurgeSafeToolPayload` 真 SQLite `PurgeStep`+`VACUUM` 磁盘 0 字节残余、`Store.Projection` 非 `unmapped_source` + `window.Groups` 闭组）及 `EngineID10Wired == false`。
