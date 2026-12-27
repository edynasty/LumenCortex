# 数据模型与持久化

Core 使用 SQLite 保存 Agent 执行状态和认知数据。数据库位于工作区状态目录，不应与项目源码混在一起。

## 主要数据

| 数据 | 用途 |
|---|---|
| Session | 一次持续对话/任务的身份和状态 |
| Session Messages | 模型消息和工具结果 |
| Agent Steps | 每轮执行记录 |
| Runtime Events | 生命周期事件和查询游标 |
| Graph Nodes / Edges | 知识节点和关系 |
| Cognitive Commits / Refs | 认知图版本和引用 |
| Search Documents / Symbols | 文本和代码符号索引 |
| Journal | 需要持久化的运行记录 |
| Jobs | 后台命令状态和输出位置 |
| Notebooks | Run 自己的工作笔记 |

## 一致性

关键状态变更使用 SQLite 事务或 CAS（比较并交换）保护，避免并发 Run 覆盖较新的状态。

WAL 允许读取者并行访问数据库。迁移由统一 Migration Registry 管理，不允许不同模块各自维护一套 Schema 版本。

## 历史和恢复

Session 历史使用增量写入，不会每个 Step 都删除并重写全部消息。Core 重启后可以读取已持久化历史，但不能把没有保存的进程内状态假装恢复。

本地 Daemon 的持久状态目录（`--state-dir`）保存 `clients.json`、`global_receipts.db` 和 `receipt_hmac.key`，每个 Workspace 的回执保存在自己的 `lumencortex.db`。Daemon 独占持有 `<state>/daemon-state.lock`，与 runtime 目录和端点无关；崩溃后释放锁只证明状态目录可以移交，不证明资源已清理。`lcx-go daemon client` 管理命令不取该锁，也不做全库恢复。

`workspace.close` 和 `mcp.config.update` 在触及相关 Engine 前登记持久清理义务。`cleanup_pending` 占用未决额度，只有确认相关资源已释放（包括已经移出 Registry 但仍在释放的 MCP 客户端），或证明操作没有启动，才能结算。普通确认、回执写入及 GC 均不能释放义务。原所有者消失或历史记录无法核实时，后继 Daemon 保留义务，不按 PID 或状态锁推断成功。缺少已落盘结果时，验证清理后仍按 `outcome_unknown` 处理。

从备份恢复：Workspace 数据库与 `global_receipts.db` 是两个独立的 SQLite 库，两者的备份不是一个原子快照，也没有跨库的恰好一次保证。连续性栅栏能拒绝（`RECONCILIATION_REQUIRED`）单独回拨或重建的 Workspace 库，以及 Workspace 保有历史时被删除的 `global_receipts.db`，但不能发现两库被一起回拨到彼此一致的旧点。此时在任何客户端重新接入前：先断开所有消费者并停止 Daemon；恢复两类数据；在恢复后的状态上对备份时已存在的每个客户端身份执行 `lcx-go daemon client revoke <clientId>`（Daemon 可保持停止；只重新握手无效，恢复后的状态会把原命令命名空间还给同一客户端）；用 `lcx-go daemon client list` 核对旧身份均为 `revoked`；再注册新身份、下发新 Token，然后启动 Daemon 让消费者重连。备份之后已发生、快照未记录的外部效果（文件、进程、远程调用）须依据 Session/Run 状态和外部系统独立核账，Core 不会自动重放。

## 探针标记与冻结区间（格式 35）

[`0035_session_context_marks.sql`](../internal/migrate/sql/0035_session_context_marks.sql) 新增只追加的 `STRICT` 账本 `session_context_marks`（[ADR-0027](adr/0027-anchorfold-light-context-architecture.zh-CN.md)）。所属 `session_id` 级联删除。`(session_id, revision)` 确定顺序，`(session_id, cause, ordinal)` 防重复写入。`CommitToolResult` 核对 Run 和 epoch、预期修订号与执行绑定，在同一事务中提交探针、工具结果、执行结算与来源关联。`open_seq` 标识探针；`[from_seq, through_seq]` 为闭区间。`close` 止于自身助手组之前。重置追加 `reset` 屏障。`WorkingTokens` 仍用 `task_states` 与 `task_state_inbox`。有标记时拒绝降级。

每个完整分段必须满足 `Loop.closeProbe` 的 $\Delta_{\mathrm{fold}}=T_{\mathrm{raw}}([s_{\mathrm{from}}..s_{\mathrm{through}}])-T_{\mathrm{anchor}}\ge8{,}192$ 本地 `window.Estimate` 单位：原始公开物理行减去整条锚点消息，不含运行期 echo 和像素。`fold` 立即生效，确认的 `candidate` 等待水位压力。两者均冻结格式 v1 的 UTF-8 `anchor`（≤1,024 字节）、`anchor_digest`（SHA-256）和 `witness_json`（有效 JSON，≤4,096 字节，最多八条执行引用），不覆盖 `session_messages`。

`fold_source` 将 `source_revision` 关联到有索引的 `target_session_id`，目标端不设级联外键。目标缺失、命中会话围栏或其细粒度来源围栏时，投影和准入均抑制依赖内容。隐私清除删除被删会话的自有标记，将存续会话的依赖标签、锚点、摘要及见证擦除为 `withdrawn`。保留物理覆盖范围，防止回退到原文。这是唯一允许的原位擦除例外。`Patch.Abandon` 与 `completed` 一起提交或回滚；只有激活候选证书能独立提交。

## 数据边界

- 读取必须检查 Session 和来源权限。
- 删除必须清理关联数据和派生数据。
- 事件通知不是权限凭证。
- Artifact 字节通过所属 Session 的授权 API 读取。
- 任何缓存或索引都不能成为绕过权威数据库状态的第二数据源。
