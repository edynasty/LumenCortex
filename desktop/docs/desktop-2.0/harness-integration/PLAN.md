# 旧 Harness 集成分支：整合计划

> 依据 [AUDIT.md](AUDIT.md)。状态：**执行中**（2026-11-28 起）。O-2 已由 Owner 决定（H1，[../DESIGN_DECISIONS.md](../DESIGN_DECISIONS.md) `LC-D15`）：在单独的 `feat/desktop-2.0-harness` 上、经本地 Core 执行步骤 1–5；O-1（发布 Core）仍未授权，所以步骤 6 BLOCKED，该分支不可发布。

## 1. 只有 Owner 能满足的前提

| # | 前提 | 为什么 |
|---|---|---|
| O-1 | 决定用哪个 Core 提交发版，并**发布一个包含 Harness API 的 Core 版本**（≥ `v0.1.5`）且推送 Tag | 没有已发布的 Core 版本包含这些 API；Desktop 的发布检查拒绝 `replace` 与伪版本。发版与打 Tag 需要明确授权（Core `AGENTS.md`） |
| O-2 | 同意把该分支整合进 Desktop 2.0 的分支（而不是先单独合入 `main`） | 工作区 `TODO.md` 的 `HARNESS-FINAL-ACCEPTANCE-20261111` 写明"下一步由 Owner 审议整合" |

在 O-1 之前，任何整合分支都只能经 `scripts/with-local-core.sh` 构建，**不能发布**；可以开发与验收，但模块 4、5 的"打包应用验收"将基于本地 Core，文档里必须如实标注。

## 2. 步骤

| 步骤 | 内容 | 前提 | 检查 |
|---|---|---|---|
| 0 | **证明能对上当前的 Core。** 已执行（2026-11-24），结果见 §2.1 | 无 | — |
| 1 | **合入纯新增的部分**（与 2.0 无重叠）：`internal/backend/` 的 9 个适配文件及其测试、根包的 `app_*.go`、`frontend/src/lib/*-types.ts`、新增的组件 / 钩子 / 样式 / 测试。删除死代码 `WatchEditEvents`（`HB-05`） | O-2；本地 Core | 后端测试；`npm run build`；Vitest（含 350 行上限） |
| 2 | **机械合并**：`bridge.ts`、`types.ts`、`app-copy.ts`、`icons.ts`、`app-stub.ts`、`app.go` | 步骤 1 | 文案中英文键对齐测试；架构测试 |
| 3 | **路由改为视图**：不引入 `notebook` / `runtime` 路由种类；在对话 Tab 的位置里增加视图 `timeline`（原"运行时"）与 `notebook`；工具栏分段控件按能力显示 | 步骤 2 | `route-tabs` 的往返测试；Tab 历史（后退 / 前进）测试 |
| 4 | **重新安置面板**（见 §3），一个模块一批 | 步骤 3 | 每批：Vitest、视觉测试、打包应用内的探针验收 |
| 5 | **随迁修复**：`HB-01`（等待路径的 stop 也提供"终止 / 分离"选择）、`HB-06`（切换项目时显式停止 Hub 流）、`HB-03`；`HB-02` 需要 Core 导出哨兵错误，向 Core 提出 | 步骤 1 起 | 每项一个回归测试；登记到 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md)，由未参与修复的一方复核 |
| 6 | **钉住已发布的 Core**：`go.mod` 改为新 Tag，去掉本地 Core 的构建路径；`scripts/release-check.sh --mode local`；`scripts/build-macos.sh` | O-1 | 发布检查与打包构建通过 |

### 2.1 步骤 0 的结果

在 `/tmp` 下用 `git archive` 导出 Desktop `27880d8` 与 Core `main`（`b21049c`）的已提交状态，只加一条指向导出目录的 `replace`；没有改动任何检出或工作树，`go.sum` 不需要变化。

| 命令 | 结果 |
|---|---|
| `go build ./internal/backend/...`、`go vet ./internal/backend/...`、`go build .` | 全部通过：**该分支的适配层能对当前的 Core `main` 编译** |
| `go test -count=1 -timeout 600s ./internal/backend/...` | 2 个测试失败，其余通过 |

| 失败的测试 | 性质 | 处理 |
|---|---|---|
| `TestSchemaIdentityWithCore` | 真实不一致：Desktop 的 `docs/lumencortex.schema.json` 落后于 Core（Core 新增了 Provider ID、模型键的长度上限并收紧了 `provider/model` 的格式） | 整合时把 Core 的 Schema 同步到 Desktop |
| `TestCheckResultsPageAndArtifactsReadAsText` | 期望两次运行后有 2 条检查结果，实际 1 条；输出里没有工具链缺失的迹象。**根因未查明** | 整合时先定位：是 Core 的行为变化还是测试假设过时 |

这两项都不是该分支新增适配层的问题（两个测试在 `main` 上就存在），而是 Desktop 与 Core `main` 之间已有的漂移——它们同样是 `OD-01`（升级钉住版本）要付的成本。

## 3. 面板的去向

Desktop 2.0 的约束：调试是独立的视图而不是更多的 Inspector 分页；时间线是对话 Tab 的视图；Inspector 分页不超过 5 个。

| 该分支的面板 | 去向 | 所属模块 |
|---|---|---|
| 事件时间线、详情、Worker 树与快照（`RuntimeInspectorWorkspace` 的上半部分） | 对话 Tab 的"时间线"视图 | 2 |
| `AgentHubPanel`（任务、Agent、动作、Worker 消息） | 对话 Tab 的"时间线"视图旁的 Hub 区，或 Inspector 的"任务"分页（设计时定） | 2 |
| `AgentDebuggerControls` | 对话工具栏的"调试"开关 + Inspector 的调试主体 | 4 |
| `ProgramDebugPanel` | IDE 模式的"运行与调试"视图 + 底部面板的调试控制台 | 4 |
| `EditingPanel`（写租约、修订、差异） | 文件的 Inspector 主体（"历史"），以及 Diff 中的来源标注 | 3 |
| `ContextEvidencePanel`、`ResourceInspector` | 认知工作区（上下文 / 证据） | 5 |
| `KernelPanel`、`ExecutionNotebookWorkspace` | 对话 Tab 的"Notebook"视图；内核状态进入其工具栏 | 5（或单列） |

这是整合里真正有设计成本的部分：每个面板进入对应模块时，按该模块的 Design → Build → Verify 循环处理，而不是一次性搬运。

进展（2026-11-28）：前两行已安置。事件时间线与详情进入会话 Tab 的"时间线"视图；Worker 树由 Hub 的 Agent 树取代（不再读 `GetWorkerTree`，同一棵树不画两遍）；`AgentHubPanel` 的任务、Agent、动作与 Worker 消息进入同一视图的 Agent / 任务栏与详情栏（不进 Inspector）；旧的"运行时"页删除。切片 A2-7，[module-2-agents/DESIGN.md](../module-2-agents/DESIGN.md) §14、[验收](../module-2-agents/ACCEPTANCE.md) §10。

第三行（`AgentDebuggerControls`）按模块 4 的设计改了去向：Agent 执行调试不是对话工具栏的开关加 Inspector 主体，而是时间线视图里 Agent 详情的一部分（暂停点、"下一轮开始时暂停"、停住时的边界条与单步），因为停住的位置、原因与单步都是对某个 Agent 的某次运行说的，时间线已经把它选中（[module-4-debug/DESIGN.md](../module-4-debug/DESIGN.md) §1、§2，`LC-D18`）。旧组件在 `49f3a4b` 删除；切片 D4-1，[验收](../module-4-debug/ACCEPTANCE.md) §1。第四行（`ProgramDebugPanel`）由 D4-2a 的 IDE"运行与调试"视图取代，组件已删除（`71b919b`）。

最后一行已安置（2026-11-28，切片 A2-8）：`ExecutionNotebookWorkspace` 是会话 Tab 的第四个视图"Notebook"，只在 Core 的执行运行时开启时出现；内核状态在它工具条下的内核行；它内嵌的 `ResourceInspector` 随之挂载，并随每次运行重读。`KernelPanel` 不挂载：它是同一批内核上的第二个运行入口（[module-2-agents/DESIGN.md](../module-2-agents/DESIGN.md) §15.5），独有的变量检查与"保留文件的重启"登记在 TODO。[验收](../module-2-agents/ACCEPTANCE.md) §11。仍未挂载：`EditingPanel`（模块 3）、`ContextEvidencePanel`（模块 5），在 `components/inspector/` 里。

## 4. 对各模块的影响

| 模块 | 影响 |
|---|---|
| 2 Agents Workspace | 时间线与 Hub 不重写，来自该分支；在步骤 1–3 完成并有本地 Core 的前提下可以开始。没有它们的部分（首页、全部会话、看板 / 列表、待处理）不依赖 Core 新版本，可以先做 |
| 3 IDE Workspace | 变更归属用得上 `EditingPanel` 背后的修订与差异接口；编辑与保存仍缺宿主读写接口（`CORE-REQ-02`） |
| 4 Debugger | 两类调试的适配层与面板都已存在；工作是整合、重新安置、修 `HB-01`、在打包应用里验收 |
| 5 Cognitive Workspace | 上下文证据、资源、运行时事件来自该分支；记忆等其余部分另行核对 Core |

## 5. 分支与本地 Core（H1，2026-11-28）

| 项 | 值 |
|---|---|
| Desktop 分支 | `feat/desktop-2.0-harness`，工作树 `wt/desktop-2.0-harness`，起于 2.0 分支 `feat/desktop-2.0-workbench` |
| 钉住版本 | `go.mod` 不改，仍是 `v0.1.4`；**该分支不可发布** |
| 构建方式 | 每一次 Go 构建、测试、打包都经 `LCX_CORE_SOURCE=<Core 检出> scripts/with-local-core.sh <命令>`，退出时还原 `go.mod` / `go.sum` |
| Core 检出 | 步骤 1–5 先对 Core `main` `b21049c`（独立的分离工作树 `wt/core-b21049c-desktop-harness`，不改动）；`CORE-REQ-02` 的读取提交出现后改为对 `feat/core-req-02-host-file-read` 上的确切提交，届时在下表登记 |
| 2.0 分支的后续修复 | 定期合入该分支；反方向等 O-1 |

| 日期 | Core 提交 | 原因 |
|---|---|---|
| 2026-11-28 | `b21049c` | 步骤 1 起 |
