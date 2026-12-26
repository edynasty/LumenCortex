# LumenCortex 仓库规则

本仓是单仓双 Go 模块：根目录是 Core（coding-agent harness/runtime），`desktop/` 是 Wails 桌面端（另见 [desktop/AGENTS.md](desktop/AGENTS.md)）。在 LumenCortex 工作区内时同时遵守 `../AGENTS.md`。

## 模块边界

| 模块 | 路径 | 约束 |
|---|---|---|
| `github.com/edynasty/LumenCortex` | 仓库根 | `go 1.25.0`，纯 Go；旧 Node Core 已移除，不得恢复。**禁止依赖 `desktop/`** |
| `github.com/edynasty/LumenCortex/desktop` | `desktop/` | 开发态保持 `replace github.com/edynasty/LumenCortex => ../` |

- 全局 `GOWORK=off`，不引入 `go.work`。
- 根目录的 `./...` 不包含 `desktop/`；两个模块分别验证。
- Core 拥有：执行生命周期、工具编排、持久化与迁移、恢复与并发语义、上下文构造、Provider 抽象、评测证据、worktree 服务和公共契约。桌面呈现逻辑不进 Core。

## 运行时与契约红线

- `hostapi` 是唯一契约真值源。已冻结的 `hostapi/schema/host-api-v1*.json` 禁止原地修改；新增能力走次版本号演进，并补 fixtures 与契约测试。
- Desktop 遵循 `DT-08`：只通过外部受管的 UDS 守护进程 `lcx-go` 访问 Core，所有 Wails 绑定 `0 coreCalls`。
- 生命周期、持久化、恢复、并发改动：每条退出路径有明确终态，保留取消语义，崩溃/重启行为显式；半成品运行不得恢复为成功。用回归测试证明。
- **思考展示与模型上下文隔离**：仅允许将已接纳回答的用户可见思考文本/摘要写入 SQLite `session_messages.reasoning_text` 展示专列（`reasoning.persist` 默认 `true`）。仅供用户历史详情、ACP `session/load` 展示，遵守撤回围栏。不落库隐藏推理、scratchpad、Echo、签名、加密项或失败/丢弃尝试。任何展示思考不得进入后续模型请求、任务状态、压缩、子代理交接、执行回放或恢复输入。改持久化/上下文/恢复路径须覆盖此边界。
- Harness 优先：Provider 特性收敛在适配器边界内，不为单一模型改造通用状态、恢复或编排语义。
- 不为方便持久化密钥；不静默改公共契约；不为过测试而弱化断言。

## 实现纪律

- 先读相关代码和测试；做能完整解决问题的最小改动，修根因。
- 不做投机抽象，不保留新旧并行实现，不顺手拉入后续里程碑。
- 行为变更补回归测试（含失败路径）。报告实际执行的验证，未验证项明说。

## 验证与构建（Apple Silicon）

```bash
scripts/test.sh                                   # 全量；--race、--json=FILE、包路径可选
CGO_ENABLED=1 go vet ./... && CGO_ENABLED=1 go build ./...
```

- 开发中先跑受影响包；收尾跑上述全量。桌面端命令见 `desktop/AGENTS.md`。
- 跑整个 `./runtime`（含 `./...`）一律用 `scripts/test.sh`，不直接 `go test`：该包 1100+ 个测试串行约 22 分钟，编译只占约 10 秒；脚本把它分到多个进程，并核对每个测试恰好有一个结果。
- 全量和 `-race` 门禁只在最终提交上跑一次。独立复核与全量同时启动；复核后还要改代码时先停掉在跑的门禁，修复期间只跑受影响包。
- SQLite 相关编译与测试统一 `CGO_ENABLED=1`；不混用非常规 `GOTOOLCHAIN`/`GOFLAGS`（会分裂构建缓存）。
- `-race` 控制并发度（如 `-p 4`）。`/tmp/lcx-*` 临时产物用完即清。
- 本地 RepoWiki 钩子无需重新生成时：`RWIKI_HOOK_ACTIVE=1 git commit ...`。

## CI

| Workflow | 触发 | 职责 |
|---|---|---|
| `go-runtime.yml` | push/PR 到 `main`（忽略纯文档/`bench/`） | 根模块 test、vet、build、Linux shell 归属 `-race`；Windows 进程检查仅手动 |
| `desktop-ci.yml` | `desktop/`、Host/runtime 相关路径、`go.*`（纯 `*.md` 改动除外） | frontend、visual-qa、backend（真实 `lcx-go`）、macOS universal 构建 |
| `release.yml` | tag `vX.Y.Z` | `scripts/release-check.sh --mode release` 后发布 Core |
| `desktop-release.yml` | tag `desktop/vX.Y.Z` | ad-hoc 签名 Universal 包并发布 Desktop |

## 发版顺序

Tag 与 Release 须 Owner 单独授权；不移动、不重建已有 Tag。

1. **Core**：版本号与 `runtime.GoRuntimePreviewVersion` 的数字部分一致；`scripts/release-check.sh --mode local` → 提交 → 打 `vX.Y.Z` → `--mode release` → 推送 tag。
2. **Desktop 锁版**：确认 Core tag 已发布；在 `desktop/` 执行 `go mod edit -dropreplace=github.com/edynasty/LumenCortex`，`require` 精确锁到同一 `vX.Y.Z`（无 pseudo-version），`scripts/bump-version.sh X.Y.Z`，提交。
3. **Desktop tag**：在锁版提交上打 `desktop/vX.Y.Z` 并推送。
4. **恢复开发态**：后续提交加回 `replace ... => ../`。`scripts/verify-core-dev-pin.sh` 同时接受开发态和锁版态（稳定 `vX.Y.Z` = `productVersion` 且本仓有该 tag），锁版提交可单独推送。

细节见 [desktop/docs/release-process.md](desktop/docs/release-process.md)。
