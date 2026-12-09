# LC Core D5 · F4 清理归因修复报告

**结论：F4 已有本地候选，等待独立复审。** 单纯的 catalog 缓存 I/O 失败不再生成“外部 MCP 资源未释放”的 SQLite 义务；真实释放失败仍然保留该义务。没有集成 HP2，没有宣告整个 D5 通过。

## 候选身份

| 项目 | 结果 |
|---|---|
| 代码提交 | `13d6261deb114febdcbf15fb4cf27c40ceae9f63` |
| Tree | `af8630f149150ccbd258c0f02f6b6563cdede407` |
| Parent / 冻结基线 | `ba5e8ca2c609e133b18271cb34fc01faae4f7e7b` |
| 基线 Tree | `dfd87b3c1b2337f9085006f52186338614252435` |
| 本地分支 | `fix/core-d5-f4-attribution-dot-astra-20261209-v1` |
| Mac 项目下工作树 | `wt/core-d5-f4-attribution-dot-astra-20261209-v1` |
| 执行 | Dot Subagent，启动参数 `gpt-6.2-astra` / `max`，默认速度。直接调用 CB 文件与 shell 工具；未调 OMP、Codex 或 CB agent-start。 |
| 发布 | 本地提交。未推送、未合并、未发版、未启动 Hosted CI，未声称远端已包含该提交。 |

## 原因及修复边界

Registry 本来已分别收集外部释放故障与 catalog 故障，但在 `Close` 和 `PrepareReloadScope` 的出口使用了同一个合并错误。后续的 `Engine.Shutdown` 和 daemon 配置更新把“有任意错误”当成“释放未证实”。配置的磁盘写入已提交，SQLite 回执仍可能无端占用一项真正的外部清理义务。

修复在错误的生产位置区分两类结果，而不是在 SQLite 层过滤报错字符串：

1. `internal/mcp/registry.go`：加入 `CleanupResult`。释放链仍被完整 join；catalog 仍执行原有的有界回收。旧的 `Close`、`PrepareReloadScope`、`ReloadScope` API 保留合并错误，调用方需要释放证明时取明确的释放结果。
2. `runtime/engine.go`：同步 `Engine.Close` 继续报告完整错误；`Shutdown` 的确认状态不再被纯 catalog 错误污染。关闭与配置更新的缓存错误单独以 `mcp.catalog.persistence_failed` 写入现有诊断日志，并带操作名。其他未分类的 teardown 错误仍按原来的保守路径处理。
3. `internal/daemon/config_coord.go`：保留 prepare/finish 的锁顺序；只根据已 join 的外部释放结果证明此次义务。未改变 daemon receipt 生命周期、主体授权、SQLite schema、Host API 或锁结构。
4. 两份 daemon 测试：按字节保留原始 F4 探针，另建双轴矩阵。原探针 SHA-256 `696f1079b39b74decec007a503bff0a1958d26c970b3380707f803b1eaf4aa0b`。

## 实测结果

在冻结代码上仅加入原始 F4 测试，两种实际 RPC 在 Normal 和 Race 下都产生了假义务；`workspace.close` 还返回 `closed=false, unconfirmed=true`。同一测试在修复后均为 0 条假义务，workspace 返回 `closed=true, unconfirmed=false`。

新增矩阵使用本地 Unix RPC、真实数据库、非 root 的只读目录，以及真正建立过绑定会话的环回 MCP 测试服务。四种情况各自运行 `workspace.close` 和 `mcp.config.update`；在精确候选上 Normal、Race 均为 **8/8**。每个格子都验证 stop 一次且仅一次、真实文件存在/消失、诊断及 SQLite 结果。真实外部失败是服务明确拒绝关闭该绑定会话，不是替换成假错误码。测试 provider 是进程内确定性 fixture，不访问付费服务。

| 外部释放 | 缓存删除 | workspace 结果 | 独立缓存错误诊断 | 外部持久义务 |
|---|---|---|---|---:|
| 成功 | 成功 | 已关闭 | 无 | 0 |
| 成功 | 失败 | 已关闭 | 有 | 0 |
| 失败 | 成功 | 未确认 | 无 | 1 |
| 失败 | 失败 | 未确认 | 有 | 1 |

配置更新四种情况都保留已提交的配置；有真实释放失败的回执保持 `cleanup_pending`。核对了 receipt 的 principal、namespace、command、phase、outcome、结果，以及待清理项的工作区与进程标识。重复 Shutdown 未重发 stop。文件系统修复后：存活的 Registry 能在 terminal pass 重试；已经结束的 Registry 不会再借旧身份写文件，新的 Engine 在实际重新发现时可以修复缓存。**不声称引入了跨进程自动重试队列**，也不声称文件系统故障尚未修复时磁盘内容已更新。

## 验证范围

- Normal 和 Race：原始 F4、2×4 矩阵、原有真实 MCP 释放失败控制、选定 HP2 receipt/生命周期回归、Registry K5、七项 Workpack B 释放回归、运行时关闭及日志刷新回归。
- `go vet ./...`、`go build ./...`、`CGO_ENABLED=0 go build ./...` 成功；五份候选 Go 文件均通过 gofmt 和 diff 空白检查。Go 1.26.5，darwin/arm64，测试和构建使用 `GOPROXY=off` 和 `GOTOOLCHAIN=local`。
- 未运行全库 Normal/Race、原生 Windows 或 Hosted CI；没有执行 F1–F3 或 H1–H6 的实现/验证，也没有执行双独立复审。本报告不能作为合并或发版许可。

证据在本文件同目录：`TEST_RECEIPT.json`、`CLEANUP_ATTRIBUTION_MATRIX.json`、`logs/`、`SHA256SUMS`。01/02 是原样保留的预期 RED，不是被替换掉的失败尝试。独立审查应绑定上表代码 SHA，而不是随后仅含证据的提交。
