# LumenCortex Desktop 2.0 现有设计与核心架构对齐审计（Carbon Review）

> 本文件在独立方案完成之后，回头对 `wt/desktop-2.0-workbench`（`74b6c44`）当前代码、既有 `docs/desktop-2.0/` 基线设计以及未合入分支 `integ/harness-final-desktop-20261111`（`27880d8`）进行**四向归因对比**，并逐项核验全部 **11 个 Go Core 子系统**的真实支撑能力。

---

## 1. 四向归因与已报告现状核实

### 1.1 对 Prompt 所列 15 项现状的源码与文档逐条核实

| # | 初始报告声称 | 实证核查位置（`wt/desktop-2.0-workbench` @ `74b6c44`） | 核实结论 |
|---|---|---|---|
| 1 | Tab 已经移到窗口标题行 | `AppShell.tsx:185-199`、`WorkspaceTopbar.tsx:58`、`TabStrip.tsx:186` | **已证实**；但暴露 `.toolbar-spacer` `min-width: 0`（`shell.css:45`）导致 6+ Tab 时挤死窗口拖拽区 |
| 2 | Tab 使用圆角胶囊样式 | `tabs.css:24-36`（`border-radius: var(--r-md)` 即 `10px`，高 `28px`）、`DESIGN.md:203` | **已证实**；但 `R2` 拉高圆角加上实底无描边，视觉偏软偏胖，且活动态缺少微边区分 |
| 3 | 新对话按钮位于 Tab 后方 | `TabStrip.tsx:245-252`（`.tabstrip-new`，采用 `plus` 图标） | **已证实**；溢出时留在列表之外不被挤走，交互合理 |
| 4 | 标题行剩余空白区域用于拖动窗口 | `shell.css:45`、`:48-49`（`.toolbar-spacer` + `--wails-draggable: drag` / `no-drag`） | **部分成立**；`.tab` 与按钮已正确豁免拖拽，但缺少 `--drag-reserve-min`，溢出时空白坍缩为 0px |
| 5 | 对话专属控件移到了主内容区 | `PageBar.tsx:74-124`、`shell.css:47-53`（40px 页顶栏含父面包屑/Worktree/停止继续/对话｜变更） | **已证实**；方向极佳，省去顶部混乱，Carbon 仅建议收紧高度 `40px → 36px` |
| 6 | 圆角 Token 整体增大 | `tokens.css:44-51`（6/8/10/14/18/16/20）、`docs/design-system.md:64-73` | **已证实**；同时暴露文档同心漂移（`design-system.md:83` `--r-card` 仍写 `10`，而 `--r-lg` 改成了 `14`） |
| 7 | Settings 在打开项目后采用 Tab | `SettingsView.tsx:88`、`:58-60`（`host: "tab"`）、`workspace-route.ts:20` | **已证实**；但 `AgentsPage` 尚未收编进去，且缺设置搜索框 |
| 8 | 欢迎页无项目时仍使用 Sheet | `SettingsView.tsx:88`（`host: "sheet"`）、`WorkspaceLayers.tsx`、`DESIGN.md:114` | **已证实**；逻辑闭环，双宿主复用组件做法应当保留 |
| 9 | 新增快捷键只读面板 | `ShortcutsPane.tsx`、`SettingsView.tsx:34`、`:161`、`command-titles.ts` | **已证实**；由 `DEFAULT_KEYBINDINGS` 唯一来源生成，无冗余硬编码 |
| 10 | 未保存的 Settings 编辑在关闭 Tab 后保留 | `SettingsView.tsx:127`（`hidden` 保持挂载）与 `AppShell.tsx:227`（`settings-host`） | **已证实**；但靠隐藏 DOM 保状态导致**没有未保存小红点提示，也没有显式丢弃/校验栏** |
| 11 | Tab、导航和快捷键自动化测试已扩展 | `IMPLEMENTATION.md:91, 136, 149`（记录 Vitest 93 文件 / 621 测试，Playwright 130 测试） | **文档记录已核实**（本轮按只读规则未重跑打包测试，沿用提交记录） |
| 12 | 打包应用探针验证已完成部分场景 | `IMPLEMENTATION.md:124-150`（`m1-s0` 26/26、`m1-s2` 8/8 在 `uiprobe` 下运行通过） | **文档记录已核实**；且文档诚实声明合成事件不经过真实 AppKit |
| 13 | 原生窗口拖动、真实快捷键和中文 IME 仍需人工验证 | `IMPLEMENTATION.md:97-109, 152`（明确标记 `OWNER_CHECK`） | **已证实**；确系当前探针与无辅助权限环境边界 |
| 14 | Agents / IDE 模式切换尚未实现 | `README.md:27`（`S3 待设计`）、`workspace-route.ts:1-33`（无 Mode 字段） | **已证实**；IDE 编辑器、Explorer 文件操作、模式开关均未开始 |
| 15 | Sidebar Host、Panel Host、Palette 扩展和 Motion 统一未完成 | `README.md:27-29`（`S3–S5 待设计`） | **已证实**；底栏仅挂载单一 xterm（`WorkspaceChrome.tsx:137-150`），`CommandPalette` 仍只有命令+会话 |

### 1.2 四向设计归因对照表

| 归属类别 | 代表设计要素 | 具体说明 |
|---|---|---|
| **A. Carbon 独立提出的新设计** | 1. “One Runtime, Dual-Lens” 架构与 **Active Worktree Tether（工作树系留）**<br>2. `42px Title Deck` + `96px` 硬拖拽保留区 + `⌘\` 伴随分屏<br>3. `8px` 同心精雕 Tab + 分透镜独立 Tab 集 + 指针延迟防误关重排<br>4. `Agents｜IDE` 分段透镜开关 (`⌘E`) 与 IDE 内 `Focus Pulse` 胶囊<br>5. 6 项 LC 独有认知工程 UX（写租约共编护栏、Agent+DAP 双栖接管、Context Budget X-Ray 等）<br>6. `--lease` 与 `--evidence` 双新语义色 + 双密度挡位 | 独立于原 `docs/desktop-2.0/` 与 `74b6c44` 推导，彻底打通监督态与编码态断层 |
| **B. 当前 LC 已实现的正确基建** | 1. 无外部依赖 `useSyncExternalStore` 模块化 Store 与 8 条严格不变量<br>2. 统一 `DEFAULT_KEYBINDINGS` 注册表、`inTerminal` 白名单与 `⌘W` 永不意外退出的原生菜单<br>3. `SettingsView` 单视图双宿主（Tab/Sheet）复用<br>4. 对话列表消息竞态保护与每 Tab 独立 Composer 草稿 | 已落地在 `74b6c44`，工程质量极高，直接作为地基保留 |
| **C. 其他方案（`docs/desktop-2.0/` 与 `27880d8`）值得保留的部分** | 1. `docs/desktop-2.0/LC_DESKTOP_ARCHITECTURE_REVISIONS.md` 中的**能力探测 `Capabilities`**、**事件游标补读（`AR-05`）**与**Inspector 主体协议（`DR-10`）**<br>2. `integ/harness-final-desktop-20261111`（`27880d8`）中经过审阅的 Go 适配层（`hub.go`、`dap_debugger.go`、`editing.go`、`execution_notebooks.go`、`context_evidence.go`）与非阻塞 SSE/事件转发器 | `27880d8` 后端适配质量极佳（见 `AUDIT.md`），应整合其 Go 适配与 Hooks |
| **D. 必须改变的既有设计与实现** | 1. **推翻 `74b6c44` `R1/R2` 的 52px 顶栏、无保底拖拽区与膨胀圆角**<br>2. **推翻 `27880d8` 把 11 个运行时/调试/Hub 面板纵向硬堆进 `{ kind: "runtime" }` 单一超长页面**<br>3. **推翻原 `OD-08` 建议的 `⌥⌘A` 难按快捷键与 Devin 式下拉模式开关**<br>4. **推翻原 `SettingsView` 靠隐藏 DOM 偷留草稿、把 `Agents` 配置留在活动栏的做法**<br>5. **推翻 `go.mod` 继续滞留在 Core `v0.1.4` 的被动局面** | 消除界面割裂、防误触阻塞与桌面工程级可用性缺陷 |

---

## 2. Go Core 11 大子系统架构对齐与接口缺口总表

> **硬规则遵守**：所有设计绝不在 React 或新增 Node 后台重复造 Core，绝不伪造后台能力。下表基于直接读取 `LumenCortex-Core` (`main` @ `b21049c`) 与 `Desktop` (`go.mod` @ `v0.1.4`) 得出：

| Core 子系统 | `v0.1.4` (Desktop 现钉住) | Core `HEAD` (`b21049c`) 实测能力 | Carbon 桌面功能映射 | 缺失能力与正式 Core 接口提案 (`CORE-REQ-*`) |
|---|---|---|---|---|
| **1. Go Core 总线与生命周期** | 90 个公开 `Engine` 方法；单项目锁；运行监督器 | **242 个公开 `Engine` 方法**；`runlock` 跨进程文件锁；`db.lock` 架构隔离 | 多透镜共享同一 `Engine`；崩溃后 `Reconcile` 自动安全恢复 | **`CORE-REQ-01`**：发布包含 HEAD 能力的 Core SemVer Tag，解除 `v0.1.4` 封印 |
| **2. Cognitive Core（认知核心）** | 仅基础 `ThreadNotes` | `GetContextGraph`、`VerifyCognitiveNode`、`CognitiveMemory`、`MaintainCognitiveMemory`、`ExtractExperience` / `ValidateExperience`、`projectRun`（`ADR-0024`） | `Cognitive Inspector` 双栏图谱 + 预算 X-Ray + 断言验证 + 经验采纳流 | **无阻塞缺口**（HEAD 已完整提供，仅需整合适配层与 UI） |
| **3. Agent Runtime（运行与 Hub）** | 基础 `Start`/`Cancel`、策略档位 | `Hub` 控制面（`ConfigureHub`、`SteerAgent`、`GetWorkerTree`、`HubSnapshot`、Task Lease） | `All Sessions` 父子树、`Steer` 运行中引导队列、`Task Details` DAG | **`CORE-REQ-08`**：增加已入队客户端/服务端引导指令的修改与撤回接口；**`CORE-REQ-09`**：会话分叉复制；**`CORE-REQ-10`（2.1）**：进程外守护宿主 |
| **4. Task System（任务状态与交付）** | 基础 `task_states` 与工作流闸门 | `WorkUnits` 依赖图、Check 绑定裁决、`VerifyDelivery` 只读复验、`Resolution` | `Task Details`、`Evidence-Gated Land` 交付门禁 | **`CORE-REQ-07`**：交互式命令行/路径/URL 细粒度 Allow / Ask / Deny 审批状态与挂起回调 |
| **5. Event Store（事件存储）** | 仅内存实时提示广播（前端缓存 180 条） | 持久事件表 + `QueryRuntimeEvents` + `ResumeRuntimeEvents` 游标防丢包 + `GetRuntimeEventDetails` | 断线补读、`Execution Timeline`、`Focus Pulse` 精确通知 | **无阻塞缺口**（遵循 `AR-05` 快照 + 游标增量规范即可） |
| **6. CAS / Editing（编辑修订与租约）** | 无 | `WriteLeases`（`Acquire`/`Renew`/`Release`）、`FileRevision`、`EditDiff` | `Write-Lease` 非锁死共编护栏、Explorer 锁标、文件修订比对 | 需与 **`CORE-REQ-02`** 配合暴露 `CommitHostEdit(baseRev, actor="user")` 防止人机覆盖冲突 |
| **7. Git Adapter & Worktrees** | `GitStatus`、Stage/Commit/Push、基础 Worktree | 增加 `WorktreeConflicts`、`WorktreeHandoffPlan`、`ApplySessionWorktree` | `Source Control`、`Diff Review` 重叠文件飞行预检与安全 Land | **`CORE-REQ-05`**：新增 Branch List/Checkout/Fetch/Pull/Ahead-Behind 同步状态与 Hunk 级 `StageHunk`/`RevertHunk` |
| **8. LSP（语言服务）** | 启动/停止/按文件诊断 | 扩展至多 Server 状态（`[]LSPServerStatus`）、`LSPHover`、`LSPDefinition`、`LSPReferences`、`LSPDocumentSymbols`、`LSPWorkspaceSymbols`、`LSPRename` | IDE-0 只读代码悬停/跳定义/找引用/大纲与安全重命名 | **`CORE-REQ-06`（2.1）**：支持编辑器未保存缓冲区的增量覆盖层同步（`didChange`）以解锁实时补全与内联诊断 |
| **9. DAP & Agent Debug** | 无 | `AgentDebugSnapshot` + `ControlAgentDebug`（RunID+Rev）；全套程序 `DAP`（`DebugStart`/`Attach`/`Takeover`/`SetBreakpoints`/`DebugView`/`DebugEvaluate`） | **创新 2：统一双平面调试器**与人机调试控制权交接 | 修复 `27880d8` 已知小缺陷 `HB-01`（`ControlAndWait` stop 分离参数）与 `HB-02`（导出哨兵 `ErrDebugStale`） |
| **10. File APIs（宿主文件与搜索）** | 仅 `ListDir`、`SearchText`（字面量） | 同左（Core 两个版本均未开放宿主编辑器直接读写文件接口） | IDE 查看器/CodeMirror 6 编辑器、Explorer CRUD、高级正则检索 | **`CORE-REQ-02`（P0 阻塞 IDE）**：`ReadHostFile`（限 4MiB/含 Rev 与二进制探测）、`CommitHostEdit`、`Create/Rename/DeletePath`；**`CORE-REQ-04`**：`SearchText` 增加正则/大小写/Glob/忽略选项；**`CORE-REQ-03`（可选）**：外部文件变动 Watch |
| **11. Runtime Inspector** | `GetState` + 内存指标 | `GetWorkerTree`、`GetRuntimeEventDetails`、`DiagnosticStats`、`ProcessCensus` | Inspector 5 分页、`Debugger` 进程审计、Settings 诊断导出 | **无阻塞缺口**（切忌把全部详情塞进一个巨型纵向滚屏页，须按 Subject Protocol 分离呈现） |

### 关键新接口请求签名草案（供 Core ADR 立项）
```go
// CORE-REQ-02: 宿主安全文件读写（遵守受限工作区边界与 WriteLease/CAS 校验）
func (e *Engine) ReadHostFile(ctx context.Context, checkout, relPath string) (HostFileContent, error)
// HostFileContent{ Content string, Revision string, Size int64, Binary bool, EOL string, ReadOnlyReason string }

func (e *Engine) CommitHostEdit(ctx context.Context, req HostEditRequest) (HostEditResult, error)
// HostEditRequest{ Checkout, Path, BaseRevision, Content string, ForceOverwrite bool }
// 若路径正被非本宿主 Holder 持有 WriteLease，返回 ErrLeaseConflict{Holder, ExpiresAt}
// 若 BaseRevision != 磁盘当前 Revision 且 !ForceOverwrite，返回 ErrRevisionConflict{CurrentRevision}

func (e *Engine) MutateHostPath(ctx context.Context, req HostPathOp) error // create_file | mkdir | rename | delete
```
