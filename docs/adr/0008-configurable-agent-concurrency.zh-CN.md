# ADR-0008：Agent 并发数可配置

## 决策
并发限制由 Core 全局配置管理，不允许项目仓库自行提高。

- 配置保存在全局 `lumencortex.json`。
- `maxAgents` 限制单个 Engine，`maxChildrenPerParent` 限制共享同一状态目录的各 Engine 为一个父会话启动的子任务总数。
- 每次启动 Run 或创建子任务时读取当前配置，不需要重启 Engine。
- 调低上限不会中止运行中的 Agent，只拒绝新的启动。
- 超限立即返回错误，不排队。
- Host 显式设置的 Engine Budget 可以覆盖全局配置。

## 实现原理
同步 `RunAgent` 和异步 `Start` 共用 Engine 槽位。新子任务在创建 Session 或 Worktree 前同时申请 Engine 和父会话槽位；Host 恢复也不能跳过。父配额以本地内核锁判定，包含正在准备但尚未提交 `BeginRun` 的任务；进程死亡即释放，不凭旧 `running` 行或 PID 认领任务。超限立即拒绝，不改变会话状态或恢复额度。
