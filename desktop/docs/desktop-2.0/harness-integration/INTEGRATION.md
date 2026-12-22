# 旧 Harness 集成分支：整合记录

> 依据 [PLAN.md](PLAN.md) 与 [AUDIT.md](AUDIT.md)。执行日期 2026-11-28。分支 `feat/desktop-2.0-harness`，工作树 `wt/desktop-2.0-harness`，起点 `c19d7cb`（2.0 分支）。Owner 决定 H1（[../DESIGN_DECISIONS.md](../DESIGN_DECISIONS.md) `LC-D15`）：**开发与验收用，不可发布**。

| 项 | 值 |
|---|---|
| 合入的 Harness 提交 | `integ/harness-final-desktop-20261111` @ `27880d8`（与 2.0 的合并基点 `4a6c2f3`） |
| Core | `b21049c`（检出 `wt/core-b21049c-desktop-harness`，只读，未改动） |
| Core 钉住版本 | `go.mod` 仍是 `v0.1.4`；`go.mod` / `go.sum` 与 `c19d7cb` **逐字节相同**，没有新增依赖 |
| 构建方式 | 所有 Go 构建 / 测试 / 打包都经 `LCX_CORE_SOURCE=<Core 检出> scripts/with-local-core.sh <命令>` |
| 完成范围 | PLAN 步骤 1、2、5，以及步骤 0 遗留的两个测试；步骤 3–4（界面重新安置）与步骤 6（钉住已发布 Core）**未做** |

## 1. 合入了什么

按能力分组（全部为新增文件，2.0 的架构没有被改写）：

| 能力 | Go 适配（`internal/backend/`） | Wails（根包） | 前端 |
|---|---|---|---|
| Agent Hub 控制面 | `hub.go`、`hub_events.go`、`hub_test.go` | `app_hub.go` | `lib/hub-types.ts`、`AgentHubPanel.tsx`（+ `AgentHubAgents` / `AgentHubActions` / `AgentHubTasks`）、`useHubStream.ts`、`agent-hub.css` |
| Agent 执行调试 | `agent_debugger.go` | `app_agent_debugger.go` | `AgentDebuggerControls.tsx` |
| 程序调试（DAP） | `dap_debugger.go`、`dap_debugger_test.go`、`dap_debugger_real_test.go`（真实 `lldb-dap`） | `app_dap_debugger.go` | `lib/program-debug-types.ts`、`ProgramDebugPanel.tsx`、`program-debug.css` |
| 编辑（租约 / 修订 / 差异） | `editing.go`、`editing_test.go` | `app_editing.go` | `lib/editing-types.ts`、`EditingPanel.tsx` |
| 运行时事件与 Inspector | `runtime_events.go` | `app_runtime_events.go` | `RuntimeInspectorWorkspace.tsx`、`useExecutionInspector.ts`、`InspectorArtifact.tsx`、`ResourceInspector.tsx`、`runtime-inspector.css` |
| 可执行 Notebook | `execution_notebooks.go`、`eval.go`、`eval_options_test.go` | `app_notebooks.go` | `components/notebook/`（工作区、工具栏、单元格、输出视图、`useExecutionNotebook`）、`notebook.css` |
| 求值内核 | `eval_kernels.go`、`eval_kernels_test.go` | `app_eval_kernels.go` | `lib/eval-kernel-types.ts`、`KernelPanel.tsx` |
| 上下文证据 | `context_evidence.go`、`context_evidence_test.go` | `app_context_evidence.go` | `lib/context-evidence-types.ts`、`ContextEvidencePanel.tsx` |

另外：`app_lifetime_test.go`（绑定层生命周期）、`docs/architecture.md` 与三份 Harness 报告原文。

**未合入**（属步骤 3–4，由负责人在后续设计）：`workspace-route.ts` 的 `notebook` / `runtime` 路由种类、`WorkspaceRouteContent.tsx` / `WorkspaceChrome.tsx` / `WorkspaceTopbar.tsx` / `useWorkspaceCommands.ts` 的入口与接线。导入的面板**编译、通过自身测试、通过架构测试，但未挂载**。

## 2. 冲突处理与理由

| 文件 | 处理 | 理由 |
|---|---|---|
| `internal/backend/lsp.go`（+ `lsp_test.go`、前端 LSP 全套） | **cherry-pick `6f3f9af`**（已评审的 LSP 修复），两处冲突按 2.0 侧解析 | Core `b21049c` 的 `Engine.LSPStatus` 已改为 `[]LSPServerStatus`；2.0 分支不带该修复时 `internal/backend/lsp.go:40` 无法编译（实测报错）。Harness 分支自带的是"取列表中的一个"的中间层，**不采用**，只保留一份实现 |
| `frontend/src/app/WorkspaceChrome.tsx`、`WorkspaceView.tsx` | 取 2.0 侧，仅把 `lspStatus: LSPStatus` 改为 `LSPWorkspaceStatus`（LSP 修复的类型） | 2.0 重写了这两个文件（模式切换、Agent 面板、工作树跟随）；Harness 侧只是把新面板接进旧布局 |
| `app.go` | 两边都保留：Harness 的 Hub 流字段与 `shutdown` 停止，2.0 的 `ensureCompactTitlebar` / `startUIProbe` | 互不重叠 |
| `internal/backend/runtime.go` | 两边都保留：Harness 的 `AgentConfig.Debug`、`Open` 传 `Eval`/`Debug`；2.0 的 `SessionSearchText` / `SessionFindFiles` | 2.0 的会话级搜索 / 查找 / 跳转 / 终端一律保留 |
| `frontend/src/lib/bridge.ts`、`types.ts` | 纯追加（Harness 方法 + 2.0 方法并存） | 两边都在追加，无同义竞争 |
| `frontend/src/lib/i18n/app-copy.ts` | 两段插入块都保留，按 2.0 的顺序收尾；zh 与 en 键对齐 | 两边的键集合不相交；`pluginsPage` 只出现在 Harness 侧，保留 |
| `frontend/src/components/primitives/icons.ts` | 合并导入与映射：新增 `NotebookPen`、`Play`（`notebook`、`run`），去掉 Harness 重复的 `Network` | 2.0 已有 `Network`；图标语言必须一概念一图标 |
| `frontend/src/visual/app-stub.ts`、`fixture-data.ts` | 两边都保留（Harness 的新面板桩 + 2.0 的 `HideWindow` / 工作树桩） | 视觉夹具是纯数据 |
| `frontend/src/app/hooks/useAgentCatalog.test.ts` | 不采用 Harness 的 `waitFor(loading===false)` | 2.0 已重写该测试并在同一处有等价等待 |
| `frontend/index.html` | **不采用** Harness 的改动（删掉 `noautoinject` 与两个 `<script>`） | 2.0 的探针打包与 `verify-macos-bundle.sh` 按现状验证通过；这是构建期机制，不在本任务授权内，且未经打包验证 |
| `frontend/src/components/notebook/notebook.css` | 两处 `transition` 补上 `var(--ease-standard)` | 2.0 的架构测试（AC-M-01）要求每个 transition 都写曲线令牌 |
| `frontend/src/components/inspector/Inspector.test.tsx` | LSP 夹具改为 `{ servers: [], error: "" }` | 跟随 LSP 修复的 `LSPWorkspaceStatus` |
| `docs/lumencortex.schema.json` | 从 Core `b21049c` **逐字节复制** | `TestSchemaIdentityWithCore` 与 `docs.ConfigSchema` 比对，不能手改 |

## 3. `TestCheckResultsPageAndArtifactsReadAsText` 的根因

**结论：Core 行为没有变坏，是测试夹具（fixture）的假设过时；断言没有被放宽。**

- 现象：两次运行后期望 2 条检查结果，实际 1 条（PLAN §2.1）。
- 证据链（Core `b21049c`）：
  1. 夹具两次都写 `README.md`，内容**逐字节相同**。Core 的 `write_file` 在"写了但内容没变"时报告 `MutatesWorkspace=false`（`internal/toolset/editing.go:172` `receiptWrote`，`files.go:151`）。
  2. 于是该轮 `r.mutated` 保持 false（`internal/agent/loop.go:727`）。
  3. 交互式会话在回合结束时，只有"改动过工作区"的回合才判定必需检查（`internal/agent/loop.go:427-436`，ADR-0006 D3："A turn that changed the workspace still has its required checks decided … a question-only turn runs none"）。第二轮因此没有判定、也没有落库任何行。
  4. 实测插桩：第一轮后 `results=1`，第二轮后仍 `results=1`，会话 `status=completed`、无 error，4 次 provider 请求全部正常——不是工具链或超时问题。
- 处理：夹具让每一轮写**不同**内容（`edited by the run <n>`），这正是测试注释原本声称的"每一轮都编辑工作区"。`len(all) != 2` 仍然会让测试失败。
- 附带：Harness 分支的 `approveChecks` 辅助函数（ADR-0017：未批准的检查集不判定任何东西）一并带入 `openChecksWorkspace`。

## 4. HB-* 状态

| ID | 状态 | 提交 | 回归测试（未修复时红 / 修复后绿） |
|---|---|---|---|
| HB-01 | **已修** | `0a54df0` | `TestProgramDebuggerStopInTheWaitPathCanDetach`（真实 lldb-dap）：红 21.5s 后失败（被调试程序没写出标记文件，说明被终止）；绿 4.3s（`reason=detached`，标记文件出现） |
| HB-02 | **CORE 依赖，未改** | — | 需要 Core 导出"引用已过期"的哨兵错误；Desktop 现在匹配 Core 文档里的消息文本（`internal/backend/dap_debugger.go` `staleReferenceMarker`）。措辞一变就退化为原始报错。**不修改 Core** |
| HB-03 | **已修** | `dc7f9a4` | `TestEditSnapshotClaimsOnlyWhatCoreAnswered`：红 `{"leaseCount":0,"diffAvailable":true}`；绿（只有 `leaseCount`）。字段被**删除**而不是猜一个值：Core 没有工作区级的差异能力查询，差异调用自己报 `unknown_rev` |
| HB-04 | **记录，未修（P3 性能）** | — | `ExecutionResources` 每个内核 2 次引擎调用，随内核数线性增长。不是正确性问题，未在本任务修复 |
| HB-05 | **已修** | `dc7f9a4` | `WatchEditEvents`、`EditEvent`、`EditEventOf` 一并删除（无调用方、无绑定，停止标志不是并发安全的）。`edit.*` 仍作为运行时事件到达页面，由页面投影（`lib/editing-types.ts`）；适配层测试改为与页面同样解码载荷 |
| HB-06 | **已修** | `6ed5565` | `TestProjectSwitchStopsTheHubStream`：红"上一个项目的 Hub 流活过了切换"；绿。切换项目**和**重开同一项目都显式停止流（两者都会替换引擎） |
| HB-07 | **已修** | `6ed5565` | `TestHubStreamWithoutAWindowContextIsRefused`：红（无窗口上下文时仍 `started=true err=<nil>`，通知被静默丢弃）；绿（拒绝并返回错误；窗口关闭后的通知会停止流，页面看到"结束"并回落到读视图）。**不采用"丢弃是唯一正确行为"**：Core 的视图游标会从持久历史修复，读视图是完整答案 |
| HB-08 | **已修（Desktop 部分）；分离后程序被 SIGHUP 结束记为 Core / 适配器依赖** | `9438a02`（停止原因）、`8e90ada`（测试修订） | 见下方"HB-08" |

**复核（主负责人，2026-11-28，非实现者）。** 在 `86ef5c3` 的分离工作树里经 `with-local-core.sh` + Core `b21049c` 重跑：

| ID | 方法 | 红 | 绿 |
|---|---|---|---|
| HB-01 | 修复提交的实现文件退回 `0a54df0^` | 编译失败：旧 `ProgramDebugControlWait` 没有终止 / 分离的选择参数——旧代码对停止**写死** `DebugDisconnect(..., true)`，结构上不能分离；读差异确认新代码把调用者的选择原样交给 Core 并按它报告 `detached` / `terminated` | `ok`（5.4s，真实 lldb-dap） |
| HB-03 | 实现文件退回 `dc7f9a4^` | `FAIL`（行为红） | `ok` |
| HB-06 | `go test -overlay`：只删掉 `OpenWorkspace` 里的 `a.stopHubStream()` | `FAIL`："the previous project's Hub stream outlived the switch" | `ok` |
| HB-07 | `go test -overlay`：只把无上下文分支改回 `ctx = context.Background()` | `FAIL`："started=true err=<nil>" | `ok` |

HB-01、HB-06、HB-07 退回整个修复提交时测试编译不过（测试用到修复引入的参数与发送缝），所以 HB-06 / HB-07 另用只撤掉修复逻辑的覆盖层取得行为红。HB-05 是删除无调用方的代码，没有单独的红绿；它由 `go build` / `go vet` 与 `internal/backend` 全包测试覆盖。结论：HB-01、03、06、07 **VERIFIED**；HB-05 经检查接受。实现者模型：`local/combo/deepseek-v4.1-flash`（其运行时自报）。

**HB-08（主负责人发现并修复，2026-11-28）。** I3-E1 的 Go 检查中，`TestProgramDebuggerStopInTheWaitPathCanDetach` 单独重跑 3 次失败 1 次：HB-01 的"绿"不稳定。最初测试在程序**运行中**（`continue` 之后、`sleep(3)` 期间）发送分离。实测：

| 条件 | 结果 |
|---|---|
| `7aed37e`（未改动的代码），运行中分离，与其他测试并发 | 6 次中 1 次通过；5 次都报告 `Reason:detached`，程序却没写出标记文件 |
| `9438a02` 的代码，运行中分离 | 8 次中 2 次失败：1 次 Core 按 `disconnect` 已应答处理、程序仍然消失；1 次适配器没在 Core 的 2 秒期限内应答 `disconnect`，Core 杀掉适配器，新代码报告 `"killed"`（2.009 s）；10 个 `yes` 占满 CPU 时 10 次失败 1 次；另 1 次失败时 `ps` 里已没有被调试程序（被终止，不是挂起） |
| `9438a02` 的代码，**停在断点时**分离（`9438a02` 当时的测试） | 当时：无负载 10 / 10；10 个 `yes` 负载下 10 / 10。**之后不成立**：I3-E1 收尾的全量 `go test ./...`（与 Playwright 并行）失败 1 次；与并行的 `go test ./...` 同跑 8 次失败 2 次、10 次失败 2 次（停止调用只用了 36 ms、119 ms，没有走到 Core 的 2 秒等待）；包运行结束后单独连跑仍在失败，所以不是负载造成的 |
| 被调试程序捕获 SIGHUP / SIGTERM / SIGINT / SIGPIPE 并写出信号号（一次性诊断） | 6 次中 1 次没有存活，它记下的信号是 **1（SIGHUP）** |
| 被调试程序忽略 SIGHUP（现在的测试） | 绿：连跑 10 / 10；与并行的 `go test ./...` 同跑 20 次的结果见 §5。红：把等待路径的停止改回总是终止（HB-01），3 / 3 失败 |

两处问题，分开处理：

1. **Desktop 缺陷（已修，`9438a02`）。** `ProgramDebugControlWait` 按**请求**写停止原因，Core 实际杀掉适配器（`cleanup="kill"`）时界面仍会说"已分离"。现在原因取自 Core 返回的清理方式（`stopReason`）：`disconnect` + 终止 → `terminated`；`disconnect` 或 `detach`（他方服务器持有的会话）→ `detached`；其余 → `killed`。`TestStopReasonReportsWhatCoreDid` 固定这一映射；旧实现在失败运行里一律报告 `detached`（上表第一行），新实现报告了 `killed`（第二行）。
2. **分离后的程序被 SIGHUP 结束（未修，Core / 适配器依赖）。** 观察到的：分离后没有存活的程序捕获到的是 SIGHUP（上表倒数第二行），忽略 SIGHUP 后不再失败。来源 `[推断，未核实]`：lldb-dap 让被调试程序的标准输入输出走伪终端，分离之后适配器退出，终端挂断，已经分离的程序收到 SIGHUP（默认动作是结束）；调试器还连着时信号先交给调试器，所以只在分离先于挂断完成时发生，时有时无。Core 报告的 `disconnect` 是真的，Desktop 从结果里看不出程序随后被结束。产品影响：对一个由 lldb-dap 启动的普通程序选"分离"，程序可能随即结束——"分离"在今天不可靠。测试的被调试程序因此忽略 SIGHUP：它要证明的只是 Desktop 把终止 / 分离的选择交给 Core（HB-01），终止的程序不靠 SIGHUP 也会失败（上表最后一行的红）。运行中分离要先中断程序，另有 2 秒期限的竞争（上表第二行）。触发条件：模块 4（Debugger）挂载程序调试面板之前，请 Core 核实 SIGHUP 的来源并决定 lldb 预设的启动方式，或在界面只对暂停的程序提供"分离"并说明后果（`CORE-REQ` 另立）。

`9438a02` 中"停在断点时分离稳定"的结论是错的（主负责人自己的记录，本次更正）。没有独立复核（需要一个未参与修复的审核者）。

## 5. 实际执行过的检查

| 检查 | 结果 |
|---|---|
| `scripts/with-local-core.sh go build ./...` | 通过 |
| `scripts/with-local-core.sh go vet ./...` | 通过（无输出） |
| `scripts/with-local-core.sh go test -count=1 ./...` | **通过**：根包 `ok 13.686s`，`internal/backend` `ok 35.767s` |
| `cd frontend && npx tsc --noEmit` | 通过 |
| `cd frontend && npx vitest run` | **141 文件 / 1041 测试全部通过** |
| `cd frontend && npx vite build` | 通过（仅有既有的 chunk 体积警告） |
| `cd frontend && npx playwright test --config tmp-pw.config.ts`（临时配置，端口 34315，跑完删除） | **220 / 220 通过**（4.2 分钟） |
| 探针打包 `scripts/with-local-core.sh scripts/build-probe-macos.sh` | 通过：`build/probe/LumenCortex Desktop Probe.app`，`core: (devel) (runtime 0.1.4-preview)`，`self-check: ok` |

**HB-08 测试修订后（2026-11-28，`feat/desktop-2.0-ide-editor`，本地 Core `wt/core-req-02-host-file-read`）：**

| 检查 | 结果 |
|---|---|
| `TestProgramDebuggerStopInTheWaitPathCanDetach`（被调试程序忽略 SIGHUP）单独连跑 `-count=10` | 10 / 10 通过（停止调用 51–236 ms） |
| 同一测试 `-count=20`，与 `go test -p 8 ./... -run "Program\|Debug\|Read\|Tether\|Session"` 并行 | 20 / 20 通过；并行的两个包都 `ok` |
| 红：`ProgramDebugControlWait` 的停止改为 `DebugDisconnect(ctx, c, true)`（HB-01 的缺陷），`-count=3` | 3 / 3 失败："the detached debuggee never wrote its marker"；复原后 `dap_debugger.go` 与 HEAD 无差异 |

### 打包应用内的探针验收（本地 Core，**不是发布**）

| 场景 | 结果 | 记录 |
|---|---|---|
| `scripts/ui-probe/scenarios/smoke` | **pass**，5/5 步 | [runs/2026-11-27T23-28-50-180Z-smoke-harness](../verification/runs/2026-11-27T23-28-50-180Z-smoke-harness/report.md) |
| `scripts/ui-probe/scenarios/m3-panel` | **pass**，14/14 步（含真实重启） | [runs/2026-11-27T23-29-11-745Z-m3-panel-harness](../verification/runs/2026-11-27T23-29-11-745Z-m3-panel-harness/report.md) |

只保存 `report.json` / `report.md`，没有 PNG。

## 6. 未做的事

| 项 | 原因 |
|---|---|
| PLAN 步骤 3（路由改为视图：对话 Tab 的 `timeline` / `notebook` 视图、工具栏分段控件） | 属负责人的设计工作；本任务明确不做 |
| PLAN 步骤 4（把各面板重新安置进对应模块并逐个验收） | 同上。面板当前**未挂载** |
| PLAN 步骤 6（钉住已发布的 Core、`release-check.sh --mode release`） | 需要 O-1：发布一个包含这些 API 的 Core 版本。该分支**不可发布** |
| HB-02 修复 | 需要 Core 导出哨兵错误；不改 Core |
| HB-04 修复 | P3 性能，记录不修 |
| `frontend/index.html` 的 Wails 注入改动 | 2.0 现状已验证；不在授权内 |
