# 检查点 2026-11-28（Owner 暂停无界的截图比较）

> Owner 2026-11-28 指示：先建检查点，停止无界的视觉差异追踪，IDE 复用成熟开源组件（`LC-D20`），剩余工作按 Harness 面板逐个迁移。本文记录检查点那一刻的状态；之后的进展写在各模块的 `IMPLEMENTATION.md` / `ACCEPTANCE.md` 与 [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md)。

## 1. 会话与运行

| 项 | 值 |
|---|---|
| OMP 会话 | `01a20d2b-8c27-7464-bc67-79b15184f256`（会话文件 `~/.omp/agent/sessions/-IdeaProjects-me-LumenCortex/2026-11-24T10-48-07-463Z_01a20d2b-….jsonl`） |
| 最近的打包探针运行 | `2026-11-28T10-06-46Z-m4-d2`：21 / 21，探针包 `1effe07-dirty`（10:04:25Z），本地 Core `wt/core-req-02-host-file-read` `6180347`；记录已复制到 [verification/runs/2026-11-28T10-06-46Z-m4-d2/](verification/runs/2026-11-28T10-06-46Z-m4-d2/)，原件仍在 `/tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/` |
| 检查点时在跑的作业 | `bg_654`：`M4-L17` 修复后的一次全量 Playwright（`/tmp/pw-ideeditor.config.ts`），结果见 §5 |
| 本会话启动、仍在运行的开发服务（未停止，Owner 未授权） | `ide-editor-vite`（:34417，本工作树）、`views-vite`（:34331）、`lc-vite-sessions`（:34116，`wt/desktop-2.0-workbench`）、`lc-vite-s2r`（:34115，同上） |

## 2. Git

| 仓库 / 工作树 | 分支 | HEAD | 说明 |
|---|---|---|---|
| Desktop `wt/desktop-2.0-ide-editor` | `feat/desktop-2.0-harness-views` | `1effe07` | 当前实施分支；包含 `feat/desktop-2.0-harness`（`86ef5c3`，领先 81 个提交）与 `feat/desktop-2.0-workbench`（`06e59fc`）。`go.mod` 仍钉 `v0.1.4`；构建经 `scripts/with-local-core.sh`，**不可发布**（`LC-D15`） |
| Desktop `wt/desktop-2.0-workbench` | `feat/desktop-2.0-workbench` | `06e59fc` | 2.0 主分支，钉 `v0.1.4` |
| Desktop `wt/desktop-2.0-harness` | `feat/desktop-2.0-harness` | `86ef5c3` | Harness 整合步骤 1、2、5 |
| Core `wt/core-req-02-host-file-read` | `feat/core-req-02-host-file-read` | `6180347` | `b21049c` + 宿主文件读取；未发版、无 Tag、未改 Core `main` |

检查点时 `wt/desktop-2.0-ide-editor` 的未提交内容（全部保留）：

| 路径 | 内容 |
|---|---|
| `frontend/src/components/primitives/primitives.css` | `M4-L17` 修复：`.desktop-select-trigger { max-width: 100% }` |
| `frontend/src/visual/debug-fixture.ts` | 夹具的 `lldb` 版本改为真实 `lldb-dap` 报的串 |
| `frontend/visual-tests/run-debug.spec.ts` | 展开启动表单后再量侧栏（`M4-L17` 回归；红 31 px / 绿 0） |
| `docs/desktop-2.0/module-4-debug/ACCEPTANCE.md`、`REVIEW_LEDGER.md` | `AC-D-05` 引用重跑、§5.3 `M4-L17`、§5.4 运行表、账本行 |
| `docs/desktop-2.0/verification/runs/2026-11-28T10-06-46Z-m4-d2/` | 重跑的报告与 8 张快照（1440，由 2880 缩小） |
| `frontend/dist/.keep`（删除） | 构建产物，检查点之前就存在，不提交 |

## 3. 功能状态

已完成（详见 [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md) §1）：

- P1 设计融合；P2 模块 1（标题行、模式开关与控制器、Tab 与拖动、活动栏、侧栏 / 面板宿主、命令面板、设置、动效、布局持久化、Focus Pulse）——打包验证、独立审核通过。
- P3 模块 2：A2-1 至 A2-6、A2-1b；**A2-7 时间线视图与 Agent Hub**（Harness 面板 1）——打包 `m2-a7`、独立审核 PASSED WITH FIXES。
- P4 模块 3：IDE Agent 面板、终端几何、工作树系留（I3-T）、只读文件编辑器（I3-E1，VS Code 编辑器部件）。
- P5 模块 4：**D4-1 Agent 执行调试**（Harness 面板 2）——打包 `m4-d1`、独立审核 PASSED WITH FIXES；**D4-2 程序调试**（Harness 面板 3：运行和调试视图、断点槽、当前行、工具条、调试控制台、Agents 小节）——打包 `m4-d2`（真实 `lldb-dap`）、独立审核 PASSED WITH FIXES。

未完成：

| 项 | 状态 |
|---|---|
| `M4-L17`（启动表单下拉撑宽侧栏） | 已修复未提交；Playwright 红 / 绿；修复后未重拍打包快照；INDEPENDENT_REVIEW_PENDING |
| Harness 面板 4：Notebook（`ExecutionNotebookWorkspace`、`KernelPanel`） | 组件在 `components/notebook/`、`components/inspector/` 里未挂载；会话 Tab 的 `notebook` 视图按 `LC-D17` 预留 |
| `EditingPanel`（写租约、修订、差异）、`ContextEvidencePanel`、`ResourceInspector` | 未挂载；分属模块 3 / 5，不在 Owner 本轮的四个面板里 |
| Context X-Ray（`RC-NEW-03`） | 设计研究进行到 Core 的窗口预算（`internal/window`、`llm.request` 事件）；未成文、未实现 |
| IDE 编辑与保存 | 等 `CORE-REQ-02` 写入授权 |
| IDE 差异编辑器 | 仍是 Agents 的 `ReviewDiffViewer` + 72 行关键字着色（`lib/syntax.ts`）；按 `LC-D20` 应换成 VS Code 的差异编辑器（`LC-D16` 的 E2） |
| P6 全局精修、`OD-01` Core 发版、MANUAL_UAT 清单 | 未开始 / 需 Owner |

## 4. `LC-D20` 合规情况（检查点时）

- 依赖：编辑器 `monaco-editor` → `@codingame/monaco-vscode-editor-api@40.1.1`、`@codingame/monaco-vscode-api` 及 TextMate / 主题 / 语言包 40.1.1；终端 `@xterm/xterm` 6、`@xterm/addon-fit`。没有 CodeMirror、Electron、code-server、Node 业务后端。
- 编辑器里的 LC 部分只用 Monaco API：断点槽与当前行是 `createDecorationsCollection` 的装饰（`components/ide/code/engine.ts`）；文本编辑键位归 Monaco，LC 的键位注册表只管外壳与调试命令（`F5` / `F10` / `F11` 等）。
- 不合规、待替换：IDE 差异编辑器与对话代码块用 1.x 的 `lib/syntax.ts`（关键字着色）。按 `LC-D13`"只修缺陷、不加功能"保留到替换；替换项见 §3。
- LC 自建的 Explorer / Search / 源代码管理视图是 Core 之上的 LC 视图（数据与权限必须经 Core，`LC-D13`），不扩展功能。

## 5. 测试状态

| 检查 | 结果 |
|---|---|
| `run-debug.spec.ts` | `1effe07` 时 22 / 22；`M4-L17` 修复后那一项修复前红（31 px）、修复后绿；控制台图版与 `settled()` 改动后整份 22 / 22（1.1 min，一次） |
| 全量 Playwright（`M4-L17` 修复后一次，11.2 min） | 247 / 248。失败的是 `app.spec.ts`"a dismissed drawer plays its exit…"：测试逐个属性断言关闭动画期间（`--dur-fast`）的状态，几次往返之后层已卸载；单独跑 3 次 1 次失败，与 `M4-L17` 无关。修复：在 Escape 之前装 `MutationObserver`，在关闭的那次提交时记录 `inert` 与 `pointer-events`；修复后单独 10 / 10。全量未再跑 |
| 图版 | 全量运行只重写了 3 张 `d4-2c-console-*`：差异在时刻列（`x 346–379`）。图版测试固定时钟后，`1440-{light,dark}` 连续 3 次一致；`560-dark` 概览标尺上 13 × 2 px 的 Monaco 标记时有时无，3 次复现后记为已知限制（[module-4-debug/screenshots/README.md](module-4-debug/screenshots/README.md)） |
| 打包探针 | `m4-d2` 21 / 21（`1effe07`）；`m4-d1`、`m2-a7`、`m3-*`、`m1-*` 的最近结果见各模块 `ACCEPTANCE.md` |

截图稳定性规则（Owner 2026-11-28）：时间戳归一化或遮罩；Monaco 着色等可见区稳定；滚动条淡出统一截图时机；等待用可靠的渲染状态，不无限轮询；单个不稳定问题最多 3 次有效复现，之后记录为已知限制。

## 6. 之后的顺序

1. 关闭程序调试：提交 `M4-L17`（修复 + 回归 + 文档），不再追截图像素差。
2. Harness 面板 4 Notebook：设计 → 实现 → 测试 → 打包探针 → 文档 → 提交，一个面板一批。
3. 本轮结束时报告剩余任务，不自动扩展范围。

后续（本检查点之后，表格保留检查点时的状态）：第 1 项已提交；第 2 项为切片 A2-8，记录见 [module-2-agents/IMPLEMENTATION.md](module-2-agents/IMPLEMENTATION.md) §14 与 [ACCEPTANCE.md](module-2-agents/ACCEPTANCE.md) §11，`ResourceInspector` 随 Notebook 视图挂载，`KernelPanel` 不挂载（DESIGN §15.5）；A2-8 独立审核 PASSED WITH FIXES（`M2A8-IR-F01`–`F04` 拣选进本分支，修复后打包探针 `2026-11-28T13-29-48Z-m2-a8` 8 / 8，见 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) A2-8）。
