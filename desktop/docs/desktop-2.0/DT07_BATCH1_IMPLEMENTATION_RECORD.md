# DT-07 Batch 1 产品精修实施记录

> 状态（2026-12-02）：**IMPLEMENTATION_COMPLETE（7 组）+ `CP-F05` BLOCKED_BY_CORE；IMPLEMENTER_VERIFIED；INDEPENDENT_REVIEW_PENDING**。
> 实现者：Opus 单会话（OMP，`local-anthropic/combo/claude-opus-5-5`）。本记录是实现者的自验，不是独立 PASS；每项需由未参与实现的审核者复核后才能记为 `INDEPENDENTLY_VERIFIED`（工作区 `AGENTS.md` "Review ownership and finding closure"）。
> 原始 Finding：Carbon Max 产品体验审核 [reviews/carbon-product/PRODUCT_FINDINGS.md](reviews/carbon-product/PRODUCT_FINDINGS.md)（`2606d56`）；范围：[reviews/carbon-product/DT07_RECOMMENDED_SCOPE.md](reviews/carbon-product/DT07_RECOMMENDED_SCOPE.md) 桶 A，另加 Owner 提前的 `CP-F05`（需先过准入）。

## 1. 基线与边界

| 项 | 值 |
|---|---|
| 分支 / 工作树 | `feat/desktop-2.0-dt-implementation` / `wt/desktop-2.0-dt-implementation` |
| 起点 | `a19cf2c`（首批实施验收证据，保留）→ fast-forward 至 Carbon 审核提交 `2606d56`（tree `12249b31`；只加报告与截图） |
| 生产代码提交 | `e489578` → `a357cd6`（7 个，见 §2）；本记录与台账在其后的文档提交 |
| Core | 开发参照 `6180347`（`wt/core-req-02-host-file-read`，经 `scripts/with-local-core.sh` 临时改写 `go.mod`）；正式 `go.mod` 仍为 `v0.1.4` |
| 未做 | 未改 Core；未定义 Host DTO；未实施文件保存、完整 Monaco Diff、LSP 后台服务、`CORE-REQ-06` overlay；未启动 `DT-04`/`DT-05`/Daemon；未改版本号 |
| 新依赖 | `marked@14.0.0` 作为直接依赖，与 `@codingame/monaco-vscode-api` 已带入的版本一致，产物里不新增一份 |

## 2. 逐项修复

| Finding | 提交 | 修复要点 | 测试 |
|---|---|---|---|
| `CP-F03`（P1） | `e489578` | 摘录按草稿键（线程 id 或新对话键）存于窗口级 store，与草稿同生命周期；每条摘录带项目路径与检出键（项目检出为 `""`，工作树为 Core 给出的路径），状态 `match`/`confirmed`/`mismatch`/`foreign` 只按身份判定，`checkoutLabel` 只用于显示；另一检出的摘录须对当前目标逐次确认，换目标确认失效；另一项目的摘录不能发送；`submitTask` 发送时按实际目标复核；目标检出无法识别（声明了工作树但无路径）时视为未知、不自动附加；芯片可预览原文、删除，显示路径、行范围、观测 revision 与截断；`FileEditor` 顶栏新增"询问 Agent ⌘L"；项目切换或线程消失时有界清理；UTF-8 字节、行数、条数上限不变 | `useConversation.quotes.test.tsx`（新）、`SelectionQuotes.test.tsx`（新）、`useEditorSelectionQuotes.test.ts`、`useAgentActions.test.ts` |
| `CP-F01` + `INN-06`（P1） | `63072c2` | `threadOutcome` 按会话记录判定：最终回答已作为回复显示时收为一行交付尾条，未显示时只打印一次；运行中、失败、取消、中断时不显示最终回答（Core 只在完成时写 `session.final`，否则是上一轮的）；尾条含运行状态、检查计数（打开 Inspector 检查页）、变更与交付清单、在 IDE 中审阅、复制最终回答 | `ThreadOutcome.test.tsx`（新） |
| `CP-F02`（P1） | `6f1a601` | `Markdown.tsx` 改为把 marked 的 GFM 词法结果映射为 React：表格横向滚动、有序/嵌套/任务列表、引用、强调、删除线、任意长度围栏；不插入任何 HTML（原始标签与图片按文本显示），链接只对 http(s)/mailto 由系统浏览器打开；带 ⌘L 摘录的用户消息折叠在摘录标题下（两种语言）并按 Markdown 渲染，复制仍复制原文 | `Markdown.test.tsx`（新，含不可信输入用例）、`MessageItem.test.tsx` |
| `CP-F06` + `CP-F07`（P2） | `0f6588c` | `composer.focus`（⌘/）与 `composer.pickModel`（⇧⌘M）进入键位表，作用于当前前台的输入框（IDE 中先显示 Agent 面板）；代码编辑器内 ⌘/ 仍是切换行注释；`Composer` 不再挂 `window` keydown；线程输入框占位改为跟进提示（运行中另有文案）；`App.tsx`/`WorkspaceView.tsx` 拆出 `useComposerTargets`、`workspace-view-props.ts` 以回到 350 行限制 | `ThreadComposer.test.tsx`、`useWorkspaceCommands*.test.tsx`、`command-titles.test.ts`、设置搜索两份测试 |
| `CP-F04`（P1） | `806b3f1` | 交付清单可折叠为一行摘要（计数、运行提示、刷新、有提交时的"应用"），选择在窗口内跨会话保持；"还原"改为 ghost，指向时才转红，确认对话框不变；变更工具栏只显示分支名，路径放 tooltip；审阅说明框起始一行、写入后最多三行 | `DeliveryChecklist.test.tsx`、Playwright `the Changes view folds its checklist…`（1440×900：Diff 286px → 577px，清单 327px → 37px） |
| `CP-F11`（P2） | `faa8a6e` | `CodeBlock` 复制按钮本地化并有"已复制"反馈；行号列（选择时跳过）；超过 30 行默认折叠，"显示全部 N 行 / 收起"，去掉 420px 内嵌滚动；`.thread-markdown` 正文 14px（IDE Agent 面板保持 `--text-sm`）；≤560px 时助手消息的复制/记住按钮以低不透明度保留 | `CodeBlock.test.tsx`（新）、Playwright 代码块滚轮用例 |
| `CP-F10`（P2） | `a357cd6` | `run-debug` 的 `settled()` 等待带颜色类的 token（`span[class*="mtk"]:not(.mtk1)`），原选择器先命中空行的无类 span；`shell-s4` 布局重置用例改填 `.composer textarea`；`run-debug`/`notebook-view` 的图版默认写 `test-results/plates`，仅 `LCX_WRITE_PLATES=1` 时写入 `docs/`，回归运行不再改写已提交截图 | 三份 spec 42/42；全量见 §4 |
| 词级 Diff 高亮（`CP-F11` 第 5 点） | — | 不在 Batch 1 推荐范围，归 Batch 2 `INN-04` | — |

## 3. `CP-F05` 准入核实：BLOCKED_BY_CORE

核实对象：Core 开发参照 `6180347` 的 `runtime/lsp.go`、`internal/lsp/{manager,client,features}.go`；Desktop `internal/backend/lsp.go`、`app.go:445-458`。

| 问题 | 事实 |
|---|---|
| 是否启动语言服务器 | **是。** `Engine.LSPDiagnostics` → `lspFor` → `Manager.Diagnostics` → `m.host()`（`origin = byHost`）："a host API asked for them, so they start the server a request needs"。Desktop 每次读取诊断都可能在工作区启动一个语言服务器进程 |
| 权限 | 宿主请求不受工作区信任约束：只有 run 在未信任工作区是 `attachOnly`（ADR-0013，"a language server loads code from the repository it serves"）。宿主读取诊断即在未信任仓库里执行其语言服务器 |
| 工作区 / Session 路由 | `sessionID == ""` → Engine 工作区（项目检出）；否则 `agentWorkspace` 按会话运行时解析工作树（校验受管路径、缺失时 `WorktreeMissingError`）。路由本身可用 |
| 数据有效期 | `syncDocument` 读磁盘、`didOpen`/`didChange`，然后等待推送诊断**最多 350ms**，超时返回 `[]`。返回值不带 revision 或版本号；"空"无法区分"无问题"与"服务器还没算完"。缓存中的诊断按 URI 保存，可能是上一版本内容的 |

结论：按 Owner 条件（"严禁无条件启动后台进程"、"将诊断与文件 revision 绑定"、"不允许旧诊断覆盖新模型"、"诚实降级"），现有接口不满足：

1. 打开文件即读取会在未信任工作区启动语言服务器；只有 `LSPStatus` 不启动进程，但它不给诊断。要做到"仅在服务器已运行时读取"，Desktop 只能先读 `LSPStatus` 再调用 `LSPDiagnostics`，两次调用之间服务器可能退出（空闲超时），第二次调用会重新启动它——这个"仅附着"语义只有 Core 能保证。
2. 结果不带内容 revision，350ms 截止的空列表不可区分，无法证明诊断属于编辑器显示的那一版文件。

处置：**不改 Desktop 行为**（IDE 编辑器仍无诊断标记，Agents Inspector 的手动 LSP 表单与状态栏 LSP 状态保持原样）。登记 Core 需求 `CORE-REQ-19`（[CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md)）：宿主只附着、不启动的磁盘态诊断读取，结果带被诊断内容的 revision/版本与"已发布 / 未到达"区分。`INN-03`"让 Agent 修复诊断"随之等待。

## 4. 验证（实现者自验，`a357cd6`）

| 检查 | 结果 |
|---|---|
| `tsc --noEmit` | 通过 |
| Vitest（全量一次） | 172 文件 / 1312 例全部通过（`a19cf2c` 时 167 / 1276） |
| `vite build`（`tsc && vite build`） | 通过（只有既有的 chunk 体积提示） |
| Playwright（全量一次） | **260 / 260 通过**（6.5 分钟）。上一轮 249 / 259 的 10 例失败已由 `CP-F10` 消除 |
| Go：`go vet ./...`、`go build ./...`、`go test ./...`（经 `with-local-core.sh` → `6180347`） | 通过：根包 19.0s（含 `TestHostBaseline*` 行为 fixture、菜单测试）、`internal/backend` 60.6s |
| Go 直接对 `v0.1.4` | 不能编译（`evalapi`/`evalruntime` 不在 `v0.1.4`），与首批实施时相同，属正式发布缺口 `CORE-REQ-01` |
| 红 / 绿重放 | 把每个修复提交改动的 Vitest 文件放到其父提交上运行：见下表 |
| 打包应用 | 见 §5 |

红 / 绿重放（`/tmp` 下用 `git archive` 导出父提交与本提交，叠加该提交的测试文件，共用 `node_modules`）：

| 提交 | 父提交（红） | 本提交（绿） | 说明 |
|---|---|---|---|
| `e489578` `CP-F03` | 17 失败 / 28 | 28 / 28 | 含部分导入级失败（新导出），其余为行为断言 |
| `63072c2` `CP-F01` | 测试文件无法加载 | 7 / 7 | 只有模块级红（`thread-outcome.ts` 为新文件）；行为红需独立审核者用旧 `ThreadOutcome` 对照 |
| `6f1a601` `CP-F02` | 6 失败 / 18 | 18 / 18 | 行为断言（表格、列表、围栏、摘录折叠） |
| `0f6588c` `CP-F06/F07` | 8 失败 / 75 | 75 / 75 | 1 处导入级，其余行为 |
| `806b3f1` `CP-F04` | 1 失败 / 17 | 17 / 17 | 行为 |
| `faa8a6e` `CP-F11` | 2 失败 / 3 | 3 / 3 | 行为 |

继续保留并在全量回归中通过的既有行为：Agents / IDE 切换不向 Core 读取（`workspace-modes`、`ide-agent-panel`）；Session Tab 关闭不停止 Agent（Go `TestHostBaseline*` 与 `app_lifetime_test.go`）；D4-1 Agent Debug 与 Program Debugger（`run-debug.spec.ts` 全部转绿）；Notebook（`notebook-view.spec.ts`）；审批走 Core（`approveWorkflowGate`，未改）。

## 5. 打包应用

见 §5.1 运行记录。需要辅助功能权限的四个场景（`m3-tether`/`m3-panel`/`m3-editor`/`m2-a5`）在首批实施时已因本环境无权限中止，本轮未重试（Owner 规则：不无界重试、不绕过 TCC），仍为 **MANUAL_UAT_REQUIRED**。

### 5.1 运行记录

探针包：`scripts/build-probe-macos.sh`（经 `with-local-core.sh` → Core `6180347`），`a357cd6-dirty`，2026-12-02 02:17Z；脏标记为未提交文档、新场景与构建期间临时改写的 `go.mod`/`go.sum`。报告存于 [verification/runs/](verification/runs/README.md)。

| 运行 | 结果 | 证明什么 |
|---|---|---|
| `2026-12-02T02-18-07Z-smoke` | 5 / 5 | 打包应用启动、打开项目、隔离、主区渲染 |
| `2026-12-02T02-18-17Z-m3-shiki` | 5 / 5 | 加行号、折叠与本地化复制后，Shiki 在 WKWebView 深浅两主题仍全部着色、对比度 ≥ 4.5:1 |
| `2026-12-02T02-20-02Z-dt07-thread`（新场景 `scripts/ui-probe/scenarios/dt07-thread`） | 2 / 2 | 真实 Core 完成一次 `[code]` 运行：5 个代码块各显示一次，无"最终结果"卡，一条交付尾条（"本轮已完成 · 查看变更与交付清单 · 在 IDE 中审阅 · 复制最终答复"），代码块行号从 1 起、复制按钮为"复制"；快照另见线程输入框占位"继续此对话：补充要求或追问…" |

不能证明：真实键盘与鼠标路径（`⌘L`、`⌘/`、`⇧⌘M`、折叠按钮点击）——这些需要辅助功能权限，只有 Chromium Playwright 与 Vitest 证据。

### 5.2 HP-P1C 状态（只记录，不扩大范围）

Core `feat/core-host-contract-v1` 已推 `origin` 的最新提交为 `36ed3da`（HP1C-ACC-F01/F02、OBS-02 的验收修复）；2026-12-02 未在 Core 仓库的报告目录找到对它的正式独立 PASS 记录。本轮未启动 `DT-04`/`DT-05`。

## 6. Finding 状态与归属

Carbon 发现（审核者 Carbon Max，只读审核）→ Opus 实施（本记录）→ 待独立复核。按工作区规则，只读审核者的 Finding 由实现者修复时，关闭须由未参与修复的第三方复核。

| Finding | 状态 |
|---|---|
| `CP-F01`+`INN-06`、`CP-F02`、`CP-F03`、`CP-F04`、`CP-F06`、`CP-F07`、`CP-F10`、`CP-F11` | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`；`INDEPENDENT_REVIEW_PENDING` |
| `CP-F05` | `BLOCKED_BY_CORE`（`CORE-REQ-19`）；行为未变 |
| `CP-F08`/`F09`/`F12`、`INN-01`–`05`、Diff 选区摘录、SCM 批量暂存、Search 清除 | `DEFERRED` → Batch 2 |
| `CP-C01`–`C05` | `BLOCKED_BY_CORE`（不变） |

## 7. 独立审核建议范围

`2606d56..a357cd6` 的生产代码与测试。重点（高风险）：摘录的会话/工作树/项目隔离与发送时复核（`useEditorSelectionQuotes.ts`、`useConversation.ts`、`SelectionQuotes.tsx`）；最终结果与运行身份（`thread-outcome.ts`）；Markdown 不可信输入（`Markdown.tsx`）；全局快捷键收口（`default-keybindings.ts`、`useComposerTargets.ts`、`Composer.tsx`）；还原确认（`DeliveryChecklist.tsx`）。`CP-F05` 的准入结论需复核 §3 的源码事实。
