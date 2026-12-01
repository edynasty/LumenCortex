# Desktop 2.0 实施路线

> **2026-12-01 起被 [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md)（DT-00–DT-08）接替为当前路线；本文保留为 P1–P6 的阶段记录。**
>
> 本文原为当前路线：Owner 的六个阶段、每个阶段的范围与出口、现在的位置、下一步、阻塞与需要 Owner 决定的事。
> 文件级的拆分与依赖仍以 2026-11-24 的基线计划 [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md) 为参考；**注意两份文档的 P 编号不同**（对照见 §4）。[DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) 中的"阶段"一律指本文的编号。
> 每个模块内部按"设计 → 原型 → 实现 → 验证 → 修订 → 文档 → 提交"闭环；阶段之间不等待全部设计完成。

## 1. 阶段与状态

状态位见 [README.md](README.md) §0.2：DESIGN_COMPLETE、PROTOTYPE_COMPLETE、IMPLEMENTATION_COMPLETE、AUTOMATED_TESTS_PASS、PACKAGED_APP_VERIFIED、MANUAL_UAT_REQUIRED、DOCUMENTATION_COMMITTED、INDEPENDENT_REVIEW_PENDING / PASSED。

| 阶段 | 内容 | 状态（2026-11-28） |
|---|---|---|
| P1 设计融合 | 读 Carbon 全部文档；26 项 + 认知方向裁决；统一设计；必要的视觉实验；Carbon 客观 Finding 核实 | DESIGN_COMPLETE、PROTOTYPE_COMPLETE（标题行、Tab、模式开关、活动指示的设计实验）、DOCUMENTATION_COMMITTED |
| P2 模块 1 收尾 | 标题栏、模式开关、模式控制器、Tab 与拖动、活动栏、侧栏宿主、面板宿主、命令面板、设置、动效、布局持久化、Focus Pulse 基础设施 | IMPLEMENTATION_COMPLETE、AUTOMATED_TESTS_PASS、PACKAGED_APP_VERIFIED、INDEPENDENT_REVIEW_PASSED（2026-11-27 关闭，§2.1 第 6 项）；MANUAL_UAT_REQUIRED：依赖 AppKit 与真实输入的项见 [module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md) 的 Owner 清单 |
| P3 Agents 工作区（模块 2） | 输入优先首页、会话、全部会话（列表 / 看板）、多 Agent、任务时间线、审批、Inspector、证据交付、通知收件箱 | 模块 2 设计 §11 的切片全部实现并通过打包应用探针——A2-1 全部会话、A2-1b 列表多选与批量操作、A2-2 首页、A2-3 收件箱与就地确认、A2-4 Inspector 主体与钉住、A2-5 交付清单、A2-6 会话页状态词汇（[模块 2 验收](module-2-agents/ACCEPTANCE.md)）；七个切片的独立审核均 PASS WITH FIXES，修复均已复核（`M2A6-V-F01` 的复核在 I3-T 审核里）。来自 Harness 分支、依赖本地 Core（`LC-D15`，不可发布）的两批：A2-7 时间线视图与 Agent Hub（任务、多 Agent 树）PACKAGED_APP_VERIFIED（`m2-a7`）、独立审核 PASSED WITH FIXES；A2-8 Notebook 视图 IMPLEMENTATION_COMPLETE、AUTOMATED_TESTS_PASS、PACKAGED_APP_VERIFIED（`m2-a8`，真实 Python 内核；修复后再跑 8 / 8）、独立审核 PASSED WITH FIXES（`M2A8-IR-F01`–`F04` 已拣选）、MANUAL_UAT_REQUIRED（验收 §11）。发布仍 BLOCKED 于 §5 的 `OD-01` / Harness O-1 |
| P4 IDE 工作区（模块 3） | 资源管理器、编辑器、搜索、源代码管理、终端、差异、Agent Chat、工作树系留、引用总线 | 部分交付，见 §3：Agent 面板（`LC-D12`）、终端几何（`LC-D14`）、工作树系留（I3-T，独立审核 PASS WITH FIXES）、只读文件编辑器（I3-E1，本地 Core，独立审核 PASS WITH FIXES）；编辑与保存等 `CORE-REQ-02` 写入授权 |
| P5 调试与认知（模块 4、5） | DAP、Agent 调试器、运行时事件、Context X-Ray、记忆、证据、WriteLease 协作 | 进行中，开发与验收依赖本地 Core（`LC-D15`，不可发布）：D4-1 Agent 执行调试 IMPLEMENTATION_COMPLETE、AUTOMATED_TESTS_PASS、PACKAGED_APP_VERIFIED（`m4-d1`）、独立审核 PASSED WITH FIXES（[module-4-debug/ACCEPTANCE.md](module-4-debug/ACCEPTANCE.md) §1.6）；程序调试（D4-2a–c）IMPLEMENTATION_COMPLETE、AUTOMATED_TESTS_PASS、PACKAGED_APP_VERIFIED（`m4-d2`，真实 `lldb-dap`，`AC-D-04`–`10`）、D4-2a–c 独立审核 PASSED WITH FIXES，打包验收中的修复 `M4-L12`–`L16` 独立审核 PASSED WITH FIXES（`D42P-IR-F01`–`F03` 已拣选）；其余未开始 |
| P6 全局精修（模块 6） | 视觉一致性、动效、快捷键、响应式、无障碍、性能、真实 macOS 验收 | 未开始（各模块随做随对齐） |

## 2. P2 模块 1 收尾：逐项

| Owner 列出的项 | 切片 | 状态 | 提交 |
|---|---|---|---|
| 原生标题栏 | R3 | 已实现；打包应用验收（几何、真实拖动） | `a97bda4`、`72486be` |
| Mode Selector | S3 | 已实现；切换由按键、菜单、命令面板发起时由朗读区播报（`AC-S-01`） | `806288f`、`9c6fd5d` |
| Agents / IDE Mode Controller | S3 | 已实现（Store v2 + `ModeStack` + `useModeFocus`）；切换零 Core 调用（打包应用计数） | `7187ec2`、`806288f`、`8194097` |
| Tab 投影与拖动 | R3 | 已实现（指针拖动、键盘、菜单） | `a97bda4`、`dcf214b`、`e5c23dc` |
| Activity Bar | S0 / S3 / S2-R | 已实现：IDE 活动栏；Agents 活动栏只留工作入口，智能体与插件的配置进设置（`RC-DEL-03`）。"首页""全部会话"入口属于 P3 | `806288f`、`b49ccd6` |
| Sidebar Host | S3 | 已实现（每个工作区自己的侧栏内容与宽度） | `806288f`、`8faa33e` |
| Panel Host | S3 / 模块 3 | 已实现：一个窗口一个终端，每个工作区记住开合；终端只在主区之下，右侧栏通高（`LC-D14`） | `806288f`、`2cce87c` |
| Command Palette | S4 | 已实现：一个覆盖层，命令、对话、设置项、最近使用与文件（`⌘P` 是它的转到文件入口，`/`、`>` 前缀）；`F6` / `⇧F6` 区域循环；探针 `m1-s4` 14 / 14。跳到行与符号随模块 3（DESIGN §8.7） | `f052ed9`、`735826a`、`d4ed883` |
| Settings | S2 / S2-R | 已实现：Tab / Sheet 双宿主；注册表与搜索、作用域标签、分组导航、`DraftStore` 与保存条、未保存标记、智能体与插件分页（`RC-CHG-05`）；探针 `m1-s2r` 18 / 18。应用外修改的冲突提示只覆盖带摘要的写入（`AC-G-06`） | `5b9d7e1`、`f8a3bbb`、`b49ccd6` |
| Motion System | S5 | 已实现：token、流光环、模式切换与侧栏规则；S5 逐项核对规格 §3.1–§3.5、§5（全部样式表写明曲线并由架构测试约束；去掉侧栏的整块淡入淡出；切换时后面的工作区不重播；对话历史不重播），打包应用测帧（`m1-s5`）。IDE 里终端打开时开合侧栏超出帧预算，P3（[module-1-shell/DESIGN.md](module-1-shell/DESIGN.md) §9.3） | `0c431d9`、`806288f`、`c852e17`、`7f72850`、`a2ed26c`、`eb6484d`、`be2a847` |
| 布局持久化 | S3 / S4 | 按工作区保存已实现（含 IDE 的 Agent 面板）；视图 > 重置布局（只重置前台工作区的几何）已实现，打包应用里真实拖动后重置 | `806288f`、`2cce87c`、`735826a` |
| Focus Pulse 基础设施 | S3 | 已实现（聚合 + 分段徽标）；独立审核发现的重播问题（`M1S3-IR-F01`）已修复并 VERIFIED（M1V-IR）；列表与就地审批属于 P3 | `806288f`、`09ab634` |
| All Tabs 过滤、关闭时锁宽 | S4 | 已实现（`RC-ENH-01`；拼音首字母留 P6）；打包应用里真实点击、`↩`、`Esc` 与锁定后的几何；"指针不动、连续真实点击"列入 Owner 清单 | `788ec9e` |
| 宽度覆盖 560 / 768 / 1024 / 1440 / 宽屏 | 验收 | Chromium：`responsive.spec.ts` 在 560 / 768 / 1024 / 1240 / 1440 / 1920 / 2560 × 两套主题 × 两个工作区（列最多的状态）量一行标题、并排的列、主区最小宽度与停靠阈值；`pane-widths.test.ts` 逐宽度验证宽度算式。打包应用：560（`m1-r3`）、768（`m1-s5` 抽屉）、820（`m1-s0`、`m1-s4`）、1440（全部场景）；1024 与宽屏未在打包应用执行 | `90e5f7b`、`e37cb54` |

P2 的出口：上表全部实现；[module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md) 的条目在打包应用里执行并留证；依赖 AppKit 的项列入 MANUAL_UAT_REQUIRED 并附复现步骤；独立审核通过（[REVIEW_LEDGER.md](REVIEW_LEDGER.md)）。

### 2.1 P2 剩余工作的顺序

1. ~~宽度覆盖~~：Chromium 已完成（上表）；打包应用步骤并入第 5 项。
2. ~~摘入 S3 独立审核的修复~~：F01–F06、O1 已摘入；第二轮 O2 / O4 / O5 / O10 于 2026-11-26 摘入；2026-11-27 由 `M1FixVerification` 全部 VERIFIED（[REVIEW_LEDGER.md](REVIEW_LEDGER.md)）。
3. ~~S2-R 设置重构（`RC-CHG-05`）+ `RC-DEL-03`~~：已完成（`f8a3bbb`、`b49ccd6`；探针 `m1-s2r` 18 / 18；`M1-L10`、`M1-L11` VERIFIED）。独立审核 PASS WITH FIXES：`S2R-IR-F01`–`F04` 已在本分支（`aec15dc`、`ea3ee55`、`b317c57`），`F01` 的新断言已在打包应用重跑通过；四项的复核并入第 6 项。
4. ~~S4：命令面板提供者、`F6` / `⇧F6`、布局重置、All Tabs 过滤与关闭锁宽~~：已完成（`788ec9e`、`735826a`、`d4ed883`、`18d1072`；探针 `m1-s4` 14 / 14，其余 7 个场景回归通过）。复核并入第 6 项。
5. ~~S5：Shell 范围的动效逐项核对与 WKWebView 实测~~：已完成（`c852e17`–`be2a847`；探针 `m1-s5` 5 / 5，其余 8 个场景回归通过）。复核并入第 6 项。
6. ~~模块 1 独立复核关闭~~：已关闭（2026-11-27）。S5 独立审核 PASS WITH FIXES；S4 审核要求的打包应用步骤已执行（`m1-s4/15–20`，22 / 22）；`O01`、`O03` 已决定并实现（`f1b8fd5`、`38396fa`，DESIGN §8.2、§8.3）；`S2R-IR-F01`–`F04`、`S4-IR-F01`、`F02`、`O01`、`O03`、`S5-IR-F01`、`O01` 均由未参与修复的审核者 VERIFIED（`S4IndependentReview`、`S5IndependentReview`、`S4FixVerification`）；复核中新发现并修复的 `S4V-F01`、`F02` 由第三位审核者 `S4VFixVerify` VERIFIED。留存：`S4-IR-O02`（DEFERRED，Owner 清单）、`S5-IR-O09`（P3）。见 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) 模块 1。

## 3. P4 IDE 工作区：已提前交付的部分

Owner 2026-11-25 的 IDE 修正（`LC-D12`–`LC-D14`）把 IDE 的一部分提前到 P2 之内完成，因为它纠正的是两个工作区之间的基本逻辑（IDE 里看不到、也指挥不了 Agent）。

| 项 | 状态 | 证据 |
|---|---|---|
| 资源管理器、搜索、源代码管理、差异、编辑器组（只读） | 已实现（模块 1 S3）；手写部件**不再加新功能**，等 VS Code 工作台替换 | 探针 `m1-s3`（13 / 13） |
| Agent 面板（`LC-D12`）：自己的会话 Tab、同一个 Core 会话、Composer、`⌘L` / `⌥⌘B`、窄窗抽屉、按项目保存 | 已实现 | `2cce87c`、`c0d01ed`；Chromium `ide-agent-panel.spec.ts`；探针 `m3-panel`（14 / 14）；[module-3-ide/ACCEPTANCE.md](module-3-ide/ACCEPTANCE.md) |
| 终端几何（`LC-D14`） | 已实现 | 同上（`AC-I-27`） |
| 编辑器工作台复用 VS Code（`LC-D13`） | 准入验证已做（打包探针，[module-3-ide/VSCODE_PROBE.md](module-3-ide/VSCODE_PROBE.md)）；2026-11-28 **有条件准入**，条件 C1–C6 见 [module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2.4。编辑器表面的生产接入等 `CORE-REQ-02`（C1），V4 输入法为 Owner 验收（C5） | `081033e`–`1afcfe9`（探针，从 `lab/desktop-2.0-vscode-probe` cherry-pick） |
| 文件内容的读取 | 已实现（I3-E1，`8a259ff`、`2bcff4b`、`3c3e30c`）：VS Code 文本编辑器只读显示 Core 读到的内容，经本地 Core（`CORE-REQ-02` 读取，`LC-D15`，不可发布）；独立审核 PASS WITH FIXES | [module-3-ide/ACCEPTANCE.md](module-3-ide/ACCEPTANCE.md) §5a |
| 文件的编辑与保存、WriteLease、CAS | 未授权：`CORE-REQ-02` 的**写入**需要 Owner 另行授权（`LC-D15`） | — |
| 工作树系留（`INN-TETHER`，I3-T）：跟随 / 钉住 / 手动选择检出；资源管理器、搜索、源代码管理、差异与新终端按检出取数；终端不改目录、标出"≠ IDE"；按检出暂存编辑器布局 | 已实现（[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §4，`AC-I-32`–`AC-I-39`）；独立审核 PASS WITH FIXES（`I3TReview`，`I3T-IR-F01` 已复核） | `cf2cae6`、`3cbd061`、`37087d0`、`d097c15`、`b6c7487`、`02e1ac2`；探针 `m3-tether` 10 / 10（真实 Core、真实工作树）；[module-3-ide/ACCEPTANCE.md](module-3-ide/ACCEPTANCE.md) §5 |
| 引用总线的引用芯片、状态栏、底部面板的多分页 | 设计完成；随 VS Code 工作台实现，不手写 | — |

## 4. 与基线计划的编号对照

| 本文 | 基线计划（LC_DESKTOP_IMPLEMENTATION_PLAN.md） |
|---|---|
| P1 设计融合 | P0 决策与实验（部分） |
| P2 模块 1 收尾 | P1 工作台基础；P4 IDE-0 只读浏览的外壳部分 |
| P3 Agents 工作区 | P2 Agents 工作区 |
| P4 IDE 工作区 | P4 IDE-0、P5 IDE-1 编辑、P6 的 LSP 部分 |
| P5 调试与认知 | P3 Core 升级与事件桥 v2、P6 的调试部分 |
| P6 全局精修 | P7 打磨与验收 |

## 5. 阻塞与需要 Owner 决定的事

| 事项 | 影响 | 需要谁 | 现在怎么做 |
|---|---|---|---|
| `CORE-REQ-02` 宿主文件读写 | IDE 打开与编辑文件、资源管理器的增删改、WriteLease 共编 | **Owner 2026-11-28 选 A**（`LC-D15`）：读取在 Core 功能分支 `feat/core-req-02-host-file-read` 实现，Desktop 在 `feat/desktop-2.0-harness` 上经本地 Core 接入；不发版、不打 Tag、不改 Core `main`。**写入仍需另行授权** | 读取已完成：Core `feat/core-req-02-host-file-read` `6180347`（独立审核 PASSED WITH FIXES，`CR02-IR-F01`/`F02` 已关闭，见 Core 的 `docs/reports/core-req-02-host-file-read-20261128.md`）；Desktop I3-E1 接入。写入未授权，编辑器保持只读 |
| `OD-01` Core 发版与升级钉住版本 | P5 的大部分（WriteLease、调试、X-Ray、Hub、`VerifyDelivery`）；Harness 分支界面的发布 | Owner（本轮明确不授权发版） | 界面按真实能力显示；允许在独立环境用精确 Core 提交做兼容实验，不发版、不打 Tag、不改 Core `main` |
| `CORE-REQ-06` 未保存缓冲区覆盖层（LSP） | 未保存缓冲区的基础 LSP 同步（2.0 目标，`RC-DEF-02`） | Core | 先交付磁盘态的跳转、引用、诊断 |
| `LC-D13` VS Code 工作台准入 | P4 编辑器；取代原 `OD-05`（CodeMirror 6 隔离实验） | 已裁决：有条件准入（2026-11-28，[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2.4）；V4 中文输入法需 Owner 按 [VSCODE_PROBE.md](module-3-ide/VSCODE_PROBE.md) §5.4 验收 | 生产接入受 C1（`CORE-REQ-02`）、C2（内存不超过 +505 MiB）、C5（V4）约束 |
| 系统通知（`RC-ENH-04`） | P3 / P6 | 原型验证 ad-hoc 签名下的授权行为 | PROTOTYPE_REQUIRED |
| `CARBON-F02` | `docs/design-system.md` 的圆角表与代码不一致 | Carbon（发现者） | 前置条件（R3 token 修改已提交，`a97bda4`）已满足，等待 Carbon 修复 |
| Harness 分支整合的 O-1 / O-2（[harness-integration/PLAN.md](harness-integration/PLAN.md) §1） | P3 的时间线与 Hub、P5 的 Agent 调试器、程序调试、上下文证据、Notebook | O-2：**Owner 2026-11-28 选 H1**——整合到单独的 `feat/desktop-2.0-harness`，本地 Core 构建、不可发布，2.0 分支继续钉住 `v0.1.4`（`LC-D15`）。O-1（发布 Core 版本）仍未授权 | 进行中：PLAN 步骤 1 起在该分支执行 |

## 6. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-11-25 | 建立本文：Owner 六阶段、模块 1 收尾逐项状态与剩余顺序、与基线计划的编号对照、阻塞 |
| 2026-11-25 | 同步 Owner 的 IDE 修正（`LC-D12`–`LC-D14`）与模块 3 已交付部分（§3）；`OD-05` 由 `LC-D13` 取代；`CORE-REQ-02` 的 A / B / C 选项落库（§5）；`AC-S-01` 播报、`M1S3-IR-F01`、宽度覆盖的现状 |
| 2026-11-28 | A2-1b 与 A2-1 至 A2-6 的状态（§1 P3）；`LC-D13` 准入裁决：V1–V8 探针证据并入本分支，有条件准入（§3、§5） |
| 2026-11-28 | P2 关闭（§1）；P3 七个切片的审核状态；I3-T 工作树系留已实现（§3）；Harness 整合的 O-1 / O-2 列入 §5 |
| 2026-11-28 | Owner 选 `CORE-REQ-02` A 与 Harness H1（`LC-D15`）：两行改为进行中 |
| 2026-11-28 | §1 P3：时间线与 Hub 不再写 BLOCKED（A2-7 已交付并审核）；A2-8 Notebook 视图的状态；发布仍等 `OD-01` |
| 2026-11-28 | §1 P3：A2-8 独立审核 PASSED WITH FIXES，修复拣选与修复后的打包探针见 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) A2-8 |
