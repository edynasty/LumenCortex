# ADR-0026：Host Platform 与稳定 Host 契约 v1

- **状态：** 已接受（Owner，2026-12-01）。授权 HP-P0 与 HP-P1；HP-P2 至 HP-P5 未授权。
- **基线：** RC3 main `d0e631d4830ee82b2f1e91bc1367e8b1915928da`。
- **依据：** [Owner 批准记录](governance/host-platform-owner-approval-2026-12-01.md)：HP-01 至 HP-04 选 A，其余 20 项建议全部批准。决策见[冻结登记表](../reports/host-contract-v1-20261201/DESIGN_DECISION_REGISTER.frozen.json)；研究见原样导入的[设计资料](../reports/host-platform-20261201/README.md)。以[英文原文](0026-host-platform-and-stable-host-contract.md)为准。
- **不改变：** ADR-0012、ADR-0021、ADR-0023、ADR-0024、ADR-0025，已冻结的 Recovery、安全、权限与版本决策，Cognitive Core 目标，以及 Core/Desktop 统一产品版本。

## 背景

Desktop 目前直接调用 `runtime`，每个面板都依赖 Core 内部结构，第二种 Host（daemon、CLI、未来的远程客户端）无法共用。Core 需要一个 Host 面向编程的公共契约，同时 Runtime 仍是唯一权威。

## 决策

1. **Host Platform 是 Core 2.0 的一个阶段**，单独验收（HP-01），不重开 RC3 Finding。
2. **一个契约、一个 Facade**（HP-05）。`hostapi` 包是稳定 Host 契约 v1：方法目录、DTO、稳定错误码、能力名、事件信封、限额和 `Transport` 接口，只依赖标准库。`host` 包是唯一的 Facade，把契约映射到现有 Engine 和 RunSupervisor。`hostclient` 是客户端：基于任意 `Transport` 的类型化客户端和事件跟踪器。
3. **没有第二个权威。** Facade 不拥有 Session、Run、Job、Task State、事件、审批、恢复或插件状态，唯一的状态是进程级命令回执表（commandId → Start 提交的 Run ID）。所有权限检查仍在 Core；Facade 只能更早拒绝（授权、范围、严格解码），不能放宽。
4. **权威来自服务端**（HP-13）。请求不能携带操作者、审批人、信任、租约、写权限、恢复授权或插件权限。HP-P1 中主体与授权由受信嵌入代码配置。能力状态区分 *supported*、*available*、*permitted*；能看到能力不等于有权使用。
5. **版本**（HP-04、HP-06）。Host API `1.0` 与产品版本分开。major 1 内只做增量变更并经握手协商。客户端忽略未知响应字段，服务端拒绝未知请求字段。删除字段、码、方法、能力或改变其含义需要新 major。维护当前与上一个 major；安全撤销以稳定错误码拒绝。
6. **未知值**（HP-08）。枚举开放：未知 Session 状态不算终态，未知 Job 状态可能仍在运行，未知错误码按其重试类别处理（缺省按 `INTERNAL`）。未知事件类型要求刷新；更新 schema 的事件使客户端视图只读直至重建。
7. **错误**（HP-09）。24 个稳定错误码，每个有固定重试类别（`never`、`same_command`、`after_refresh`、`after_reconcile`）。客户端按码和类别决策，不解析消息文本；消息不含 Provider 响应体、DSN、凭证或原始内部错误。
8. **事件**（HP-10、HP-11）。事件只是通知，不是权威。`durable` 事件来自 Core 既有持久事件库，带绑定 workspace 与 session 的不透明游标；`live` 事件没有游标。客户端先订阅，再从最后*已应用*游标查询历史；缺口以显式条目给出；游标过期返回 `CURSOR_EXPIRED`，从权威读取重建。不把 Run 快照当作原子全量快照。revision 不透明，只用于相等比较与 CAS。
9. **命令与未知结果**（HP-12）。`execution.start` 按 `(commandNamespace, commandId)` 幂等：一条命令至多一个 Run；同一 ID 不同请求返回 `IDEMPOTENCY_CONFLICT`。回执分开 `phase`、`outcome`、`dispositionRef`；`outcome_unknown` 绝不改写为成功。HP-P1 回执为进程级（`durability: "process"`）：其他服务实例或已轮换命名空间的命令返回 `RECONCILIATION_REQUIRED`，不再执行。持久回执属于 HP-P2。
10. **传输**（HP-07）。HP-P1 只提供 Embedded 传输。本地 daemon 传输（Unix domain socket 或受保护命名管道上的 HTTP/1.1，无 TCP 回退）在 HP-P2 复用同一目录与 DTO。
11. **Embedded 不是 daemon**（HP-02、HP-24）。经 Embedded 启动的 Run 生存在 Host 进程中，随 Host 的 supervisor 结束，与直接调用 `RunSupervisor.Start` 相同。`daemon.detach.v1` 不支持。Desktop 迁移后仍支持受信 Go 嵌入，只退役产品的双路径（HP-P5）。
12. **未实现的能力如实报告，不伪装。** 持久回执、daemon detach、经 Host 的原生子 Agent 恢复、Task State 编辑、CAS 文件写入、PTY、LSP、DAP、插件管理与声明式贡献、配置与认知均列为不支持，并注明所属阶段。
13. **兼容门禁**（HP-22、HP-23）。Core 负责契约、生成的 schema（`hostapi/schema/host-api-v1.json`）和只增不改的 wire fixture（`hostapi/testdata/v1`）。Desktop 负责 UI 行为验收。HP-P1 实现 HP-G01 至 G07 及 HP-G22/G23 基线；完整验收在冻结的最终候选上运行一次。

## 后果

- Desktop 可通过一个 Adapter 迁移到 `hostclient`，Core 移到 daemon 之后仍能编译。
- 契约变化体现为 schema diff；破坏性变化体现为无法再解码的 fixture。
- HP-P2 之前 Host 重启会丢失回执；客户端从 Session 与 Run 状态对账，这些本来就是权威。
- Core 为 Facade 增加三个窄接口：`Engine.RunIdentity`、`RunSupervisor.StartRun/CancelRun/ActiveRun`、`toolset.ErrPathEscape`。运行时行为未改变。
