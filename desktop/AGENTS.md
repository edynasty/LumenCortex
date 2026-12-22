# LumenCortex Desktop 规则

`desktop/` 是独立 Go 子模块（Wails + React/TypeScript）。通用规则（契约、推理不持久化、实现纪律、发版顺序）见 [../AGENTS.md](../AGENTS.md)。

按改动类型先读：[架构](docs/architecture.md)、[前端规范](docs/frontend-development-standard.md)、[AI 开发规范](docs/ai-development-standard.md)；改 Provider/模型配置读 [schema](docs/lumencortex.schema.json)。

## 架构边界

```text
React/TS UI → frontend/src/lib/bridge.ts → Wails App（薄适配层）→ internal/backend → UDS → lcx-go（Core）
```

- `DT-08`：纯外部受管守护进程，`0 coreCalls`。进程内只允许 `host_allowlist_test.go` 的 `coreRules` 列出的无状态 config 规则函数。
- 运行时行为归 Core；前端不重实现，不虚构后端能力，不引入会话/Provider/配置的第二真值源。
- 取消须传递到 I/O；长任务不得阻塞 Wails 回调。

## Go 文件组织

根包按业务域收敛。`app.go` 为装配入口，9 个业务域文件：

`app_agents_hub.go`、`app_config_daemon.go`、`app_context_inspector.go`、`app_debug_lsp.go`、`app_events.go`、`app_extensions.go`、`app_notebooks_eval.go`、`app_sessions.go`、`app_terminal.go`

7 个领域测试文件：

`app_agents_hub_test.go`、`app_inspector_events_test.go`、`app_lifecycle_test.go`、`app_sessions_worktree_test.go`、`app_terminal_test.go`、`app_test.go`、`host_ipc_scenarios_test.go`

新代码并入对应域文件。**严禁**再建 `app_w4_*.go`、`app_subwp*.go`、`r6_*.go` 等带工单/轮次代号的碎片文件。

## 绑定门禁

- `host_allowlist_test.go` 的分类 `switch` 中，`desktopModule` 分支须排在 `coreModule` 之前（Desktop 模块路径以 Core 路径为前缀，颠倒会把自身调用误判为 Core 调用）。
- 三份基线在 `docs/desktop-2.0/host-integration/`：`direct-allowlist.json`、`wails-binding-baseline.json`、`frontend-call-map.json`。
- 绑定或前端 RPC 变更须通过 `TestHostDirectAllowlist`、`TestHostBaseline*`、`TestBridge*`、`TestWireTypes*` 并同步对齐基线。重算 allowlist 用 `-update-host-allowlist`，须人工审查 diff。
- 新 Wails API 齐备：Go 实现、`bridge.ts` 类型化方法、TS 类型（`frontend/src/types.ts` 或域类型模块）、非平凡行为的后端测试。

## 本地联调与验证

```bash
# 仓库根：构建临时守护进程
export GOWORK=off LCX_WAVE0_DAEMON=/tmp/lcx-dev/lcx-go
CGO_ENABLED=1 go build -o "$LCX_WAVE0_DAEMON" ./cmd/lcx-go

# desktop/
CGO_ENABLED=1 go test -race -p 4 -count=1 ./internal/backend . && go vet ./...

# desktop/frontend/
npx tsc --noEmit && npx vitest run
```

- 结束后清理 `/tmp/lcx-dev`。
- `internal/hostipc` 的冻结客户端验收需先跑 `scripts/wave0/freeze-ipc.sh`（见 `desktop-ci.yml`）。
- 打包相关改动跑 `scripts/build-macos.sh`；界面改动需在真实界面上验证。
- CI frontend job 另跑 `npm audit --audit-level=high`；改依赖时本地一并跑。

## UI 口径

- 简体中文默认（保留英文可选），简洁无黑话；文案集中管理。
- 图标只用 Lucide React；颜色、间距、圆角、字体、层级只用设计 token。
- 支持 1440 / 1180 / 820 / 560 px 宽度。
- 长生命周期集合须有界、分页或虚拟化。
- API Key 不进 localStorage、持久化状态、SQLite、日志或截图；用 `{env:NAME}` 引用。模型标识为 `provider/model`，日常界面给模型选择器，不暴露原始 endpoint/key。

## 版本与打包

- 版本唯一来源 `wails.json` 的 `info.productVersion`，只用 `scripts/bump-version.sh` 修改。
- `--version` 与 `--self-check` 两种模式须保持可用（bundle 校验和发版检查依赖）。
- `build/bin` 是 Wails 草稿目录；本地产物在 `build/local`，发行物在 `build/releases`。当前为 ad-hoc 签名、未公证，不得声称已公证。
