# Desktop 2.0 需求追踪矩阵

> 从 Owner 的 Desktop 2.0 任务书（2026-11-25，按其章节号）到裁决、模块 / 切片、实现提交与证据的追踪。只写当前事实；"证据"一栏指向能复现的测试或打包应用场景。
> 状态：**DONE**（实现 + 自动化证据 + 打包应用证据）· **IMPL**（实现 + 自动化证据，打包应用证据待补或只能人工）· **PARTIAL** · **DESIGNED**（设计定稿，未实现）· **BLOCKED**（写明阻塞）· **DEFERRED**（写明触发条件）· **TODO**（未开始）。
> 打包应用场景在 `scripts/ui-probe/scenarios/<场景>/`，方法见 [verification/UI_PROBE.md](verification/UI_PROBE.md)；运行记录见 [module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md)。

## §5.1 标题栏与 Tab

| 需求 | 裁决 | 切片 | 实现 | 证据 | 状态 |
|---|---|---|---|---|---|
| 原生窗口控制区、40pt 行高 | `RC-CHG-01`、`LC-D01` | R3 | `titlebar_darwin.go`（紧凑统一工具栏，macOS 11+）、`shell.css` | 设计实验 `heights` 板；探针 `m1-r3/03`（交通灯与控件中线） | DONE |
| Agents / IDE 选择器 | `RC-CHG-03`、`LC-D05/06` | S3 | `workbench/mode/ModeSwitch.tsx`；在别处发起的切换由朗读区播报（`9c6fd5d`） | `ModeSwitch.test.tsx`；`workspace-modes.spec.ts`；探针 `m1-s3/03`、`10`（真实 `⌃⌘2` / `⌃⌘1` 的播报） | DONE |
| Back / Forward | S0、`LC-D02` | S0 / S3 | `TitleNav`、每 Tab 历史 | 探针 `m1-s0/08` | DONE |
| 标题栏 Tab（Agents） | `RC-CHG-04`、`LC-D03` | R1 / R3 | `workbench/tabs/TabStrip.tsx` | `titlebar-drag.spec.ts`；探针 `m1-r3` | DONE |
| New Tab | `LC-D11` ① | R3 / S3 | Tab 后的"＋"，`⌘T` | 探针 `m1-r3/09` | DONE |
| Overflow | `RC-CHG-01`、`LC-D11` ④ | R3 | 横向滚动、渐隐、"所有 Tab"、活动 Tab 完整（`reveal.ts`） | `reveal.test.ts`；`titlebar-drag.spec.ts`（四个宽度）；探针 `m1-s0/23` | DONE |
| 窗口拖动区域（Carbon 发现的坍缩） | `CARBON-F01` | R3 | `.toolbar-spacer` 保留区 96 / 48px | `titlebar-drag.spec.ts`（红 / 绿由 R3 审核者复现）；探针 `m1-r3/04–06`、`12–13`（CGEvent 真实拖动） | DONE（独立复核 VERIFIED） |
| 状态提示、全局操作入口 | `LC-D11` ② | S3 | 命令面板、终端、活动面板；紧凑窗口收进"更多" | `titlebar-drag.spec.ts` | IMPL |
| 42 / 46 / 52 比较 | `RC-CHG-01` | P1 | 设计实验 `heights` 板 | [design-lab/](design-lab/README.md) | DONE |
| 胶囊 / 柔和圆角 / 紧凑矩形比较；各状态 | `RC-CHG-02`、`LC-D07` | P1 / R3 | 设计实验 `tabs` 板；`tabs.css` | `tabs-*.png`；对比度测试 | DONE |
| Dirty / Pinned Tab | — | R3 | 钉住已实现；Dirty 属于编辑器（IDE 编辑器组的 Tab，模块 3） | `TabStrip` 单测 | PARTIAL（Dirty 待编辑器） |
| Dragging / Closing | R3、`RC-ENH-01` | R3 / S4 | 拖动已实现；关闭锁宽（`useCloseWidthLock.ts`，`788ec9e`）：右边的 Tab 取被关闭者的宽度，滚动中的 Tab 条不被夹回 | `tab-drag` 板；探针 `m1-r3/08`；`TabStrip.test.tsx`、`shell-s4.spec.ts`（1440、820 三种位置）；探针 `m1-s4/13–14`（WebKit 中锁定后的几何） | DONE；指针不动的连续真实点击列入 Owner 清单（模块 1 验收 §4 第 12 项） |
| 长标题截断、Close Button | `DESIGN_SYSTEM.md` §6 | R3 | `tabs.css` | `titlebar-drag.spec.ts` | DONE |

## §5.2 模式选择器

| 需求 | 裁决 | 状态 |
|---|---|---|
| 比较 A Devin 下拉 / B Carbon 分段 / C 融合，给出视觉依据 | `RC-CHG-03`：C；设计实验 `modes` 板 | DONE |
| 操作次数、可发现性、空间、状态表达、560 窄窗、Focus Pulse、键盘 | C：一次点击；窄窗只留图标；非当前分段承载脉冲；`radiogroup` + `←/→`；`⌃⌘1/⌃⌘2` | DONE（实现 `806288f`；探针 `m1-s3/11` 窄窗） |

## §5.3 设计系统

| 需求 | 文档 | 状态 |
|---|---|---|
| 颜色、字体、间距、圆角、边框、层级、阴影、图标、密度、组件状态、深 / 浅主题、焦点环、语义色、动效 token | [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) §1–§11 | DONE（文档）；圆角守护测试、对比度测试在 Vitest |
| 不靠放大圆角追求现代感 | `RC-CHG-02`、`LC-D04/07` | DONE |

## §6 高保真页面

15 个页面的现状、原型与阻塞见 [DESIGN_MASTER.md](DESIGN_MASTER.md) §4。已交付高保真（生产组件 + 夹具截图）：Welcome、Agents 首页、Agent 会话、IDE（资源管理器、源代码管理 + 差异、终端），见 [module-1-shell/screenshots/](module-1-shell/screenshots/README.md)。其余页面随模块 2–5 设计。逐页的状态矩阵（正常 / 悬停 / 焦点 / 选中 / 加载 / 空 / 错误 / 离线 / 禁用 / 无权限 / 长内容 / 窄窗 / 两套主题）在各模块 `DESIGN.md` 中随页面给出。

## §7 双模式

| 需求 | 裁决 | 切片 / 模块 | 证据 | 状态 |
|---|---|---|---|---|
| §7.1 输入优先首页 | `OD-02`（Owner 定） | 模块 2 A2-2（`7b44e3a`、审核修复 `5a3927b`） | `sessions-model.test.ts`（`homeSections`）、`HomeSections.test.tsx`、`presentation-model.test.ts`、`visual-tests/home.spec.ts`；探针 `m2-a2` 8 / 8 | DONE，独立审核 PASS WITH FIXES（就地处理随 A2-3）；[验收](module-2-agents/ACCEPTANCE.md) §4 |
| §7.1 全部会话列表 / 看板 | `RC-DEL-02` | 模块 2 A2-1（`a9a5a59`、`e5fe078`、`b565bd6`）；多选与批量操作 A2-1b（`c322b10`、`4c66425`） | `sessions-model.test.ts`、`useSessionsPage.test.tsx`、`sessions-selection.test.ts`、`NoticeToast.test.tsx`、`app.spec.ts`（右键菜单）、`sessions-batch.spec.ts`；探针 `m2-a1` 13 / 13、`m2-a1b` 9 / 9 | DONE；A2-1 独立审核 PASS WITH FIXES，A2-1b 独立审核待进行；[验收](module-2-agents/ACCEPTANCE.md) §1、§9 |
| §7.1 通知收件箱（Focus Pulse 徽标 → "需要你"，就地确认人工闸门） | `RC-NEW-05` | 模块 2 A2-3（`50f46e3`、`56f218c`） | `PulseInbox.test.tsx`、`workflow-gate.test.ts`、`ModeSwitch.test.tsx`、`workspace-modes.spec.ts`；探针 `m2-a3` 7 / 7 | DONE（委派提案就地启动推迟，见模块 2 DESIGN §5）；独立审核 PASS WITH FIXES（[审核台账](REVIEW_LEDGER.md)）；[验收](module-2-agents/ACCEPTANCE.md) §5 |
| §7.1 Inspector 主体与钉住 | `RC-ENH-02` | 模块 2 A2-4（`bb868e7`、`2ae0207`） | `useInspectorSubject.test.ts`、`Inspector.test.tsx`、`reducer.test.ts`、`persistence.test.ts`、`visual-tests/inspector-pin.spec.ts`；探针 `m2-a4` 6 / 6 | PARTIAL：会话主体与钉住 DONE；工具调用、任务、文件主体随时间线与 IDE 切片 TODO；独立审核 PASS WITH FIXES（[审核台账](REVIEW_LEDGER.md)）；[验收](module-2-agents/ACCEPTANCE.md) §6 |
| §7.1 父子会话、多 Agent、时间线、工具活动、审批、变更、证据 | `RC-ENH-04`、`RC-NEW-04` | 模块 2 | `execution-tasks.test.ts`、`SubagentTreePanel.test.tsx`、`timeline-model.test.ts`、`TimelineView.test.tsx`、`visual-tests/timeline.spec.ts`；探针 `m2-a3`（就地确认）、`m2-a6`（标题状态与侧栏一致）、`m2-a7`（时间线与 Hub，本地 Core） | PARTIAL：执行任务卡片与子 Agent 树用共用的状态词汇，需要你的在前（A2-6，`2447176`，独立审核待做；[验收](module-2-agents/ACCEPTANCE.md) §8）；审批就地确认（A2-3）；交付清单（A2-5）；会话 Tab 的时间线视图（按运行分组、工具配对、事件详情）与 Agent Hub（Agent 树、任务、暂停 / 继续 / 引导），A2-7 `b97aebc`、`4f4ebe8`，只在本地 Core 分支（`LC-D15`），独立审核待做（[验收](module-2-agents/ACCEPTANCE.md) §10）。运行中的回复逐段显示 BLOCKED `CORE-REQ-13`（`M2-L18`） |
| §7.2 活动栏、资源管理器、搜索、源代码管理 | `RC-CHG-04` | S3 | `workspace-modes.spec.ts`；探针 `m1-s3/03–08` | DONE |
| §7.2 编辑器、编辑器 Tab、编辑器组、面包屑 | `RC-CHG-04`、`LC-D13` | S3 / 模块 3 | `ide-reducer.test.ts`；探针 `m1-s3/05–07` | PARTIAL：手写的编辑器组、预览 / 固定 Tab、差异编辑器已实现，不再加新功能；编辑器工作台改为复用 VS Code（`LC-D13`），V1–V8 准入 TODO；文件读写 BLOCKED `CORE-REQ-02`（Owner A / B / C，见 [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md) §5） |
| §7.2 终端 | `RC-ENH-03`、`LC-D14` | S3 / 模块 3 | 探针 `m1-s3/09`；`m3-panel`（终端只在主区之下，拉高不改变右侧栏） | PARTIAL：单终端已实现；多终端 TODO |
| §7.2 Problems、Output、Debug Console、Run and Debug | `LC-D13` | 模块 3 / 4 | — | TODO：随 VS Code 部件，不手写假页签；DAP BLOCKED（Core HEAD，`OD-01`） |
| §7.2 Agent Chat（IDE 内） | `LC-D12` | 模块 3 | `ide-agent-panel.spec.ts`；探针 `m3-panel`（14 / 14） | DONE：右侧常驻 Agent 面板，自己的会话 Tab、同一个 Core 会话、`⌘L` / `⌥⌘B`、窄窗抽屉（[module-3-ide/ACCEPTANCE.md](module-3-ide/ACCEPTANCE.md)） |
| §7.2 状态栏 | `LC-D13` | 模块 3 | — | DEFERRED：随 VS Code 部件（`GitStatus` 不含分支） |
| §7.3 共享 / 各自保存的状态 | `RC-KEEP-01` | S3 | `persistence.test.ts`、`ide-reducer.test.ts` | DONE |
| §7.3 切换不停止 Agent、不重启 Runtime、不重发请求、不丢输入 / 编辑、不重建终端、不改目标 | DESIGN.md §6.4 | S3 | `workspace-modes.spec.ts`（无 bridge 调用、草稿保留）；探针 `m1-s3/02`、`09`、`10`（运行中切换、终端进程不变） | DONE |

## §8 认知交互创新

| 需求 | 裁决 | 状态 |
|---|---|---|
| §8.1 Active Worktree Tether | `INN-TETHER`（[DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) §3.1） | DONE（I3-T，[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §4）：跟随 / 钉住 / 手动选择；命令中心的检出段与菜单；资源管理器、搜索、源代码管理、差异与新终端按检出取数；终端不改目录、标出"≠ IDE"；按检出暂存编辑器布局；会话消失、不可访问、Core 断连时保留原检出并说明。`AC-I-32`–`AC-I-39`；探针 `m3-tether` 10 / 10（真实 Core、真实工作树）。独立审核 PASS WITH FIXES（[reviews/m3-i3t/REVIEW.md](reviews/m3-i3t/REVIEW.md)） |
| §8.2 WriteLease + CAS | `RC-NEW-01` | DESIGNED；BLOCKED（Core HEAD `runtime/editing.go`、`CORE-REQ-02`） |
| §8.3 证据驱动交付 | `RC-NEW-04` | 现有接口部分 DONE：交付清单（A2-5，`1b0ea05`；打包应用探针 `m2-a5`，[模块 2 验收](module-2-agents/ACCEPTANCE.md) §7）；`VerifyDelivery`、`WorktreeHandoff` 交接证据 BLOCKED（Core HEAD，未钉住） |
| §8.4 Context Budget X-Ray | `RC-NEW-03` | DESIGNED；BLOCKED（`GetContextGraph`） |
| §8.5 双栖调试器 | `RC-NEW-02` | DESIGNED；BLOCKED（DAP、Agent 调试在 Core HEAD） |
| §8.6 Focus Pulse | `RC-NEW-05`、`LC-D06` | DONE（基础设施、收件箱与就地确认）：聚合与分段徽标（`focus-pulse.test.ts`、`ModeSwitch.test.tsx`；探针 `m1-s3/09`）；`M1S3-IR-F01` 已修复并 VERIFIED（`09ab634`）；收件箱、对话页闸门卡片（A2-3、A2-6；探针 `m2-a3`、`m2-a6`）。断点来源 BLOCKED（DAP 在 Core HEAD，`OD-01`） |
| §8.7 全域引用总线 | `RC-NEW-06`、`LC-D12` | PARTIAL：`⌘L` = 询问 Agent 已实现（IDE：面板 Composer；Agents：对话 Composer）；带项目、工作树、路径、行范围、修订的引用芯片随 VS Code 编辑器实现 |

## §9 Settings

| 需求 | 裁决 | 状态 |
|---|---|---|
| 双宿主（Tab / Sheet） | `RC-KEEP-02` | DONE（`m1-s2` 8 / 8） |
| IDE 中作为编辑器、同一视图不重复 | `RC-KEEP-02` | DONE（`settings-host.ts`；`workspace-modes.spec.ts`） |
| 注册表、搜索、分类、草稿、未保存标记、保存 / 放弃、校验、作用域、信任、权限、需重启提示、恢复默认 | `RC-CHG-05` | DONE（`f8a3bbb`、`b49ccd6`；探针 `m1-s2r` 18 / 18）。没有需要重启应用的设置（`DR-14`），改为每项写出生效时机；"恢复默认"只有 Core 给出默认值的并发数；应用外修改的冲突提示只覆盖带摘要的写入（`AC-G-06`） |
| Agents 配置入口与 Agent 工作入口分开 | `RC-DEL-03` | DONE（`b49ccd6`）：活动栏只留工作入口；"管理智能体…"一步到"设置 > 智能体"（`Rail.test.tsx`、`ThreadComposer.test.tsx`、Playwright；探针 `m1-s2r/08`） |
| 敏感字段不进草稿持久化与日志 | `RC-CHG-05` ③ | DONE：`DraftStore` 只在内存、不持久化，测试检查其中没有 API Key（`ProviderCredentialSection.test.tsx`、`ProviderSettingsPanel.test.tsx`）；前端唯一的控制台输出是渲染错误边界，适配层没有记录密钥的日志调用（2026-11-26 检索） |

## §10 动效

| 需求 | 状态 |
|---|---|
| 模式切换、Tab 打开 / 关闭 / 拖动 / 重排、侧栏、面板、Inspector、下拉、菜单、提示、对话框 | DONE（Shell 范围）：规格 [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md) §3.1–§3.5、§5 已逐项核对并改正（[module-1-shell/DESIGN.md](module-1-shell/DESIGN.md) §9；`c852e17`–`be2a847`）；全部样式表的时长与曲线由架构测试约束 |
| Composer、流式回复、工具调用、任务状态、通知、差异更新 | 规格 §3.6–§3.9；模块 2 / 3 |
| 减少动态效果 | DONE（`tokens.css`；`DESIGN_SYSTEM.md` §11） |
| WKWebView 实测（无闪烁、无白屏、无布局跳动） | PARTIAL：打包应用里测帧（`m1-s5`，[module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md) §3.7）；Agents 的模式切换、Inspector、新 Tab 达标；IDE 里终端打开时开合侧栏超出帧预算（P3）；活动窗口与 ProMotion 下的观感是 OWNER_CHECK |

## §11–§12 架构、Core 与 Harness

| 需求 | 状态 |
|---|---|
| Wails + React + Go Core、薄适配层、Store、键位表；不引入 Node 后端 / 第二套运行时 / 重复账本 | 遵守；架构测试守护 `bridge.ts` 与 Store 解耦 |
| 编辑器选型（原 CodeMirror 6 隔离实验） | `LC-D13`：复用 VS Code 工作台（`@codingame/monaco-vscode-api`），取代 `OD-05` 的方向。隔离入口的 V1–V8 准入 DONE（[module-3-ide/VSCODE_PROBE.md](module-3-ide/VSCODE_PROBE.md)；V4 输入法 OWNER_CHECK），有条件准入（[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2.4）。多缓冲、撤销、脏缓冲、差异、LSP、DAP、文件修订、CAS、WriteLease 的检查项不变，随生产接入验证 |
| 核实 Desktop 依赖 Core 版本 | DONE：`go.mod` 钉住 `v0.1.4`，`--version` 报告 `coreVersion v0.1.4`、`coreLocal false` |
| 旧 Harness 分支复用与拆分 | 审计与计划完成（[harness-integration/](harness-integration/AUDIT.md)）；整合属于 P5 |

## §15 测试与验收

见 [ACCEPTANCE_MATRIX.md](ACCEPTANCE_MATRIX.md)。宽度覆盖：Chromium 已有 560、820、1180、1440、1568；768、1024（Agents）、宽屏待补（[IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md) §2.1）。

## 修订记录

| 日期 | 修订 |
|---|---|
| 2026-11-25 | 建立本文 |
| 2026-11-25 | 同步 IDE 修正（`LC-D12`–`LC-D14`）：IDE 内 Agent Chat DONE、编辑器选型改为 VS Code 工作台、引用总线 PARTIAL；`AC-S-01` 播报；`M1S3-IR-F01` |
| 2026-11-27 | S4：关闭锁宽 DONE（`788ec9e`，探针 `m1-s4`） |
