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

本地 Daemon 的持久状态目录（`--state-dir`）保存 `clients.json`、`global_receipts.db` 和 `receipt_hmac.key`，每个 Workspace 的命令回执在各自的 `lumencortex.db`。同一状态目录同一时间只归一个 Daemon：它从启动到停止独占持有 `<state>/daemon-state.lock`，与所用 runtime 目录和端点无关；第二个 Daemon 即使换 `--runtime-dir` 也被 `ErrDaemonStateInUse` 拒绝。所有者崩溃后内核释放锁，下一个启动的 Daemon 执行崩溃恢复；`lcx-go daemon client` 管理命令不取该锁，也不做全库恢复。`cleanup_pending` 全局回执（未确认关闭的 `workspace.close`、有打开的 Engine 未能应用的 `mcp.config.update`）在 Core 验证清理完成前一直占用未决额度：当前进程中须 Engine 已离开 Workspace 池且关闭无错完成；重启后须原 Daemon 进程已不存在。回执的阶段、结果和命令身份不变；原响应未落盘的回执释放后为 `outcome_unknown`，仍需客户端确认。客户端确认和保留期 GC 都不能释放 `cleanup_pending`。

从备份恢复：Workspace 数据库与 `global_receipts.db` 是两个独立的 SQLite 库，两者的备份不是一个原子快照，也没有跨库的恰好一次保证。连续性栅栏能拒绝（`RECONCILIATION_REQUIRED`）单独回拨或重建的 Workspace 库，以及 Workspace 保有历史时被删除的 `global_receipts.db`，但不能发现两库被一起回拨到彼此一致的旧点。此时在任何客户端重新接入前：先断开所有消费者并停止 Daemon；恢复两类数据；在恢复后的状态上对备份时已存在的每个客户端身份执行 `lcx-go daemon client revoke <clientId>`（Daemon 可保持停止；只重新握手无效，恢复后的状态会把原命令命名空间还给同一客户端）；用 `lcx-go daemon client list` 核对旧身份均为 `revoked`；再注册新身份、下发新 Token，然后启动 Daemon 让消费者重连。备份之后已发生、快照未记录的外部效果（文件、进程、远程调用）须依据 Session/Run 状态和外部系统独立核账，Core 不会自动重放。

## 数据边界

- 读取必须检查 Session 和来源权限。
- 删除必须清理关联数据和派生数据。
- 事件通知不是权限凭证。
- Artifact 字节通过所属 Session 的授权 API 读取。
- 任何缓存或索引都不能成为绕过权威数据库状态的第二数据源。
