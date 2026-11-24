# 旧 Harness 集成分支：独立审计

| 项 | 内容 |
|---|---|
| 审计对象 | Desktop 分支 `integ/harness-final-desktop-20261111` @ `27880d8`（工作树 `../wt/desktop-harness-final-integration-20261111`），领先 `main`（`4a6c2f3`）42 个提交，未合入 |
| 审计日期 | 2026-11-24 |
| 审计者 | 一个只读的探索子代理，独立上下文，未参与该分支或 Desktop 2.0 的任何实现。**它运行在哪个模型上，在本环境里无法查证，因此不作声明** |
| 方式 | 只读：阅读该工作树、Desktop `main`、Core 检出与工作区 `TODO.md`。没有编译、没有运行、没有修改任何文件 |
| 复核 | Desktop 2.0 的实现负责人对其中 6 项结论做了命令级抽查（§7）。抽查不是独立 PASS |
| 结论的性质 | 审计结论与发现；**没有修复**（该分支不在本任务的修改授权范围内）。修复随整合进行，见 [PLAN.md](PLAN.md) |

## 1. 结论

**技术上可靠、可以整合，但按提交的状态既不能构建也不能发布。**

1. 它的 `go.mod` 仍钉住 Core `v0.1.4`，而它调用的 API 在 `v0.1.4` 里一个都没有；只能经 `scripts/with-local-core.sh` 在构建时临时注入 `replace` 指向一个未发布的 Core 检出。**没有任何已发布的 Core 版本包含这些 API**（Core 的 Tag 只有 `v0.1.0`–`v0.1.4`）。
2. 适配层质量高：拒绝、授权、所有权纪元、强制策略都如实呈现；没有发现任何展示或持久化隐藏推理的地方；集合有界；`window.go` 只出现在桥里；文案集中且双语齐全；350 行上限在该分支的开发中被遵守。
3. 新界面全部挂在一个"运行时 Inspector"整页视图和一个 Notebook 路由上，这两种路由 Desktop 2.0 的 Tab 模型里没有。**整合是一次界面重新安置，不是文件合并。**
4. 仍有两处小缺陷（`HB-01`、`HB-05`）与若干 P3。

## 2. 基线与 Core 依赖

| 项 | 事实 |
|---|---|
| 提交的钉住版本 | `github.com/edynasty/LumenCortex v0.1.4`，没有 `replace` |
| 构建方式 | `scripts/with-local-core.sh` 临时注入 `replace … => $LCX_CORE_SOURCE`，退出时还原 `go.mod` / `go.sum` |
| 当时的 Core 基线 | 报告记录为 `f5a0e0b`；工作区 `TODO.md` 的 `HARNESS-FINAL-ACCEPTANCE-20261111` 记录的可审批组合是 **Core `208ad6b` + Desktop `27880d8`**，结论 `PASS_WITH_FINDINGS` |
| `208ad6b` 现在在哪 | 分支 `integ/cognitive-core-main-delivery-20261111`；其登记的工作树目录已不在磁盘上，提交仍在对象库里 |
| 与当前 Core `main` 的关系 | 该分支调用的每一个 API，在当前检出的 Core `main` 的 `runtime/` 包里都存在；逐个阅读签名**未发现不一致**。未逐字段比对 `Event`、`RuntimeEventQuery` 与 `evalapi` 的类型——一次编译才是决定性证据（[PLAN.md](PLAN.md) 步骤 0） |

## 3. 能力清单

所有 Wails 方法都在 `*App` 上（根包 `app_*.go`），适配逻辑在 `internal/backend/`。路径相对该分支的工作树。

| 能力 | Go 适配 | Wails 方法 | 事件 | 前端 | 测试 |
|---|---|---|---|---|---|
| Agent Hub（控制面） | `internal/backend/hub.go`、`hub_events.go` | `ConfigureHub`、`GetHubView`、`ControlHub`、`StartHubEvents`、`StopHubEvents`、`SendWorkerMessage`、`GetWorkerMessages` | `hub:event`（批量事件 + 游标 + 缺口 / 已修复 / 已结束 / 错误标记） | `lib/hub-types.ts`；`components/inspector/AgentHubPanel.tsx` 及 `AgentHubAgents` / `AgentHubActions` / `AgentHubTasks`、`useHubStream.ts` | `hub_test.go`；`AgentHubPanel.test.tsx` |
| Agent 执行调试 | `agent_debugger.go` | `GetAgentDebugSnapshot`、`ControlAgentDebug` | — | `AgentDebuggerControls.tsx` | 共用的后端测试 |
| 程序调试（DAP） | `dap_debugger.go` | `GetProgramDebugState`、`SetProgramDebugGrant`、`StartProgramDebug`、`AttachProgramDebug`、`ControlProgramDebug`、`ControlAndWaitProgramDebug`、`StopProgramDebug`、`TakeoverProgramDebug`、`SetProgramBreakpoints`、`SetProgramExceptionBreakpoints`、`InspectProgramDebug`、`EvaluateProgramDebug` | — | `lib/program-debug-types.ts`；`ProgramDebugPanel.tsx` | `dap_debugger_test.go`、`dap_debugger_real_test.go`（真实 `lldb-dap`）；`ProgramDebugPanel.test.tsx` |
| 编辑（写租约 / 修订 / 差异） | `editing.go` | `WriteLeases`、`AcquireWriteLease`、`ReleaseWriteLease`、`GetFileRevision`、`GetEditDiff`、`GetEditSnapshot` | 经通用事件转发的 `edit.committed` / `edit.conflict` | `lib/editing-types.ts`；`EditingPanel.tsx` | `editing_test.go`；`EditingPanel.test.tsx` |
| 运行时事件与 Inspector | `runtime_events.go` | `QueryRuntimeEvents`、`ResumeRuntimeEvents`、`GetRunSnapshot`、`GetWorkerTree`、`GetExecutionTimeline`、`GetRuntimeEventDetails` | `runtime:event` | `RuntimeInspectorWorkspace.tsx`、`useExecutionInspector.ts`、`InspectorArtifact.tsx`、`ResourceInspector.tsx` | `useExecutionInspector.test.ts`、`ResourceInspector.test.tsx` |
| 可执行 Notebook | `execution_notebooks.go` | 18 个：Notebook 的列出 / 读 / 建 / 存 / 删，单元格的增改删移，运行单元格 / 整本，中断，内核重置 / 关闭，产物读取，导入 / 导出，配置与文件选择 | — | `components/notebook/` 下 4 个文件 + `useExecutionNotebook.ts` | `execution_notebooks_test.go`、`eval_options_test.go`；`ExecutionNotebookWorkspace.test.tsx` |
| 求值内核 | `eval_kernels.go` | `EvalKernels`、`CreateEvalKernel`、`ExecuteEvalKernel`、`InspectEvalKernel`、`RestartEvalKernel`、`ResetEvalKernel`、`InterruptEvalKernel`、`CloseEvalKernel`、`ProcessCensus` | — | `lib/eval-kernel-types.ts`；`KernelPanel.tsx` | `eval_kernels_test.go`；`KernelPanel.test.tsx` |
| 上下文证据 | `context_evidence.go` | `GetContextGraph`、`ExecutionResources` | — | `ContextEvidencePanel.tsx` | `context_evidence_test.go` |

## 4. 发现

严重度：P0 数据丢失 / 安全；P1 很可能出现的错误行为；P2 边界情况下的错误或有实际成本的可维护性问题；P3 轻微。

| ID | 严重度 | 位置 | 问题 | 审计者的核实程度 |
|---|---|---|---|---|
| HB-01 | P2 | `internal/backend/dap_debugger.go:205-212` | 经"控制并等待"路径发出的 `stop` 被硬编码为 `DebugDisconnect(…, true)`：总是终止被调试程序，无法只分离；而 `StopProgramDebug` 把同一个选择交给了界面 | 端到端读过代码路径 |
| HB-02 | P3 | `internal/backend/dap_debugger.go:99`、`:319-348` | "引用已过期"靠匹配错误消息的字符串识别；Core 没有导出哨兵错误，措辞一变就退化成原始报错 | 读过 |
| HB-03 | P3 | `internal/backend/editing.go:188-194` | `EditSnapshot.DiffAvailable` 写死为 `true` | 读过 |
| HB-04 | P3 | `internal/backend/context_evidence.go:53-77` | `ExecutionResources` 每个内核发 2 次引擎调用，随内核数线性增长 | 读过 |
| HB-05 | P3 | `internal/backend/editing.go:114-154` | `WatchEditEvents` 是死代码（没有绑定也没有调用方），且其停止标志不是并发安全的 | 读过 |
| HB-06 | P3 | `app.go:107-108` 与 `app_hub.go:87-95` | 切换项目时关闭了终端，却没有显式停止 Hub 事件流；旧流只因旧引擎的通道关闭而结束 | 读过 |
| HB-07 | P3 | `app_hub.go:59-63` | 上下文尚未就绪或已关闭时，通知被静默丢弃 | 读过 |

**审计过、没有发现问题的方面**

| 方面 | 结果 |
|---|---|
| 是否放宽 Core 的授权 | 没有：调试授权原样传递，未授权时不列出会话；求值未授权作为独立状态返回，不会自动授权；Hub 的拒绝作为结果返回，不绕过重试；写租约冲突返回 Core 给出的持有者 |
| 隐藏推理 | 没有任何新界面展示或持久化 thinking / 推理链。仅有的匹配是 OMP 导入的"已略去 thinking 块"计数与 Provider 的推理格式设置 |
| 事件投递 | 先订阅后补读、按游标去重、`hub.events.gap` 后从持久历史修复、流结束通知、有界缓冲、指数退避重连；`EventsEmit` 非阻塞，慢的界面不会卡住转发协程 |
| 前端集合有界 | Hub 输出 / 引导 / 消息上限 40 / 20 / 200；编辑事件 100；时间线分页 |
| `window.go` / `window.runtime` | 只在 `lib/bridge.ts` |
| 文案 | 全部经集中文案模块；抽查的键中英文齐全 |
| 350 行上限 | 该分支上通过（Hub 面板为此被拆成四个文件） |
| 生命周期 | 关闭应用时停止 Hub 流与终端；启动运行的 Hub 命令有意脱离调用的取消（已在该分支的整改中处理） |

## 5. 界面现状

Inspector 的分页**没有增加**，仍是 5 个（任务、文件、窗口、检查、运行）。新能力通过两种新增的**路由**进入：

| 路由 | 内容 |
|---|---|
| `{ kind: "runtime", sessionId }` | 一个整页的纵向堆叠视图：页眉与过滤 → Worker 树与快照 → 事件时间线与详情 → 上下文证据 → 资源 → 输出 → Agent Hub → Agent 调试控制 → 程序调试 → 内核 → 编辑 |
| `{ kind: "notebook", sessionId }` | 可执行 Notebook 工作区 |

入口是对话工具栏上的分段控件（对话 / 变更 / Notebook / 运行时）。

## 6. 与 Desktop 2.0 的合并面

| 文件 | 该分支相对 `main` 的改动 | 与 Desktop 2.0 |
|---|---|---|
| `frontend/src/app/workspace-route.ts` | 新增 `notebook`、`runtime` 两种路由 | **语义冲突**：2.0 的路由由 Tab 派生。处理：把它们表达为对话 Tab 内的**视图**（位置的 `view`），不新增路由种类 |
| `frontend/src/app/WorkspaceRouteContent.tsx` | 新增两种路由的渲染分支 | **语义冲突**：改为按视图渲染 |
| `frontend/src/App.tsx`、`WorkspaceView.tsx`、`WorkspaceChrome.tsx`、`WorkspaceTopbar.tsx` | 加入进入两种视图的入口与接线 | **语义冲突**：以 2.0 的 Shell 为准，把视图切换重新接到 2.0 的工具栏分段控件上 |
| `frontend/src/app/useWorkspaceCommands.ts` | 少量 | 文本冲突（2.0 重写了分发），以 2.0 为准 |
| `frontend/src/lib/bridge.ts`、`types.ts`、`lib/i18n/app-copy.ts`、`components/primitives/icons.ts`、`visual/app-stub.ts` | 追加方法、类型、文案、图标、桩 | 机械合并（两边都在追加） |
| `app.go` | +6 行（Hub 流的字段与关闭接线） | 机械合并 |
| `menu.go`、`main.go` | **未改动** | 无重叠 |
| `internal/backend/*`、根包 `app_*.go`、新增的前端文件与测试 | 全部是新文件 | 无重叠 |

## 7. 实现负责人的抽查（非独立 PASS）

| 抽查 | 命令级结果 |
|---|---|
| 新增路由种类 | 该分支的 `workspace-route.ts` 含 `notebook`、`runtime`，其余与 `main` 相同 ✔ |
| `HB-01` | `dap_debugger.go:205-209`：`Action == "stop"` → `e.DebugDisconnect(ctx, c, true)` ✔ |
| `HB-05` | `WatchEditEvents` 在该分支的非测试 Go 文件里只有定义、没有调用 ✔ |
| Inspector 分页数 | `InspectorTab = "task" \| "files" \| "window" \| "checks" \| "run"` ✔ |
| `menu.go` 是否改动（审计者列为未知） | `git diff --stat 4a6c2f3 <分支> -- menu.go main.go app.go`：只有 `app.go` +6 行 → **未改动**，已填入 §6 |
| 文本冲突面（审计者列为未知） | 只读的三方合并（`git merge-tree`）显示"两边都改"的文件 8 个：`WorkspaceChrome.tsx`、`WorkspaceRouteContent.tsx`、`useWorkspaceCommands.ts`、`WorkspaceTopbar.tsx`、`icons.ts`、`bridge.ts`、`app-copy.ts`、`app-stub.ts`；其中出现冲突标记 4 处 |

## 8. 仍然未知

| 未知 | 什么能确定它 |
|---|---|
| 当前 Core `main` 的类型是否与该分支逐字段兼容 | 用 Core `main` 编译该分支并跑其后端测试（[PLAN.md](PLAN.md) 步骤 0） |
| 该分支的任何界面在真实应用里的表现 | 它自己的验证也从未启动过原生应用（其整改报告如是说）；需要在打包应用里逐个面板验收 |
| `208ad6b` 与当前 Core `main` 的差异 | 两个提交之间的比对；只在决定以哪个 Core 提交发版时需要 |
