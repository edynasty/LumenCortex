# LumenCortex Desktop 2.0 设计总纲

> 本文是 Desktop 2.0 的**顶层设计**：产品是什么、由哪些部分组成、各部分遵守什么规则、现在做到了哪里、细节写在哪份文档。它不重复细节。
> 权威顺序：Owner 的新决定 > [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md)（逐项裁决）> 各模块 `DESIGN.md`（经过实现校验的细节）> 本文（总纲）> 2026-11-24 的基线规格（`LC_DESKTOP_*`、`DEVIN_*`）。本文与上游冲突时以上游为准，并回头修正本文。
> 设计负责人：Desktop 2.0 主设计师 / 实施负责人。建立于 2026-11-25，基于 `feat/desktop-2.0-workbench` @ `31fae2d`、Core 钉住 `v0.1.4`。

## 1. 产品定义

LumenCortex Desktop 是一个**本机优先的开发环境**：开发者和 Agent 在同一个项目上工作，开发者随时能看到 Agent 在做什么、改了什么、证据是什么，并能在同一个窗口里亲手写代码、跑命令、管 Git、调试。所有运行时事实（会话、运行、任务、文件修订、权限、证据）都来自 LumenCortex Core；Desktop 只是 Core 之上的一层薄界面。

2.0 把四个来源融合成一个产品，而不是拼贴：

| 来源 | 2.0 从中取什么 | 不取什么 |
|---|---|---|
| LC 原有设计 | Core 是唯一事实来源；任务状态、证据、上下文、子 Agent；本机 SQLite；读屏与键盘完整；A1 品牌 | 页面式活动栏（每个入口一个整页）；巨型运行时页面；只有 Agent 没有 IDE |
| Devin Desktop（本机实测，见 [research/DEVIN_AX_MEASUREMENTS.md](research/DEVIN_AX_MEASUREMENTS.md)） | 两个视图；标题行里的会话 Tab；40pt 紧凑标题行与 28px 控件；内容是一个带 12px 圆角与细边的框；克制的动效 | 两次点击的模式下拉；悬停与活动 Tab 几乎同色；只靠颜色的状态 |
| VS Code / GitHub Copilot | IDE 的全部骨架：活动栏、侧栏视图、编辑器组与预览 Tab、底部面板、命令面板、`⌘P`、键位习惯 | 把 Agent 降级为侧边聊天面板 |
| Carbon 独立评审（[reviews/carbon/](reviews/carbon/README.md)） | Store v2、拖动保留区、Focus Pulse、WriteLease 共编、证据交付台、Context X-Ray、引用总线、工作树系留 | 42px 行高、八级圆角、`⌘E` / `⇧⌘L`、IDE 文件进标题行（裁决见 [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md)） |

## 2. 设计原则

1. **Core 说了算。** 界面只显示 Core 报告的状态；运行状态不做乐观更新；只在 Core 真有某项能力时显示对应操作（按能力显示，不按版本猜）。做不到的事写明原因（例：IDE 文件编辑器说明读写需要 `CORE-REQ-02`），不伪装。
2. **切换从不破坏状态。** 切换模式、Tab、会话、面板都不停止 Agent、不重发请求、不丢草稿、不重建终端、不改变文件操作目标。
3. **原生几何是底线。** 标题行用 AppKit 紧凑统一工具栏的真实几何（40pt，交通灯中心 y=20）；任何 Tab 数量下都保留可拖动区；拖动、菜单、快捷键在打包应用里用系统级事件验收（`LC-D09`）。
4. **圆润来自比例与层次，不来自放大圆角。** 两层窗口（底色层承载标题行与活动栏，内容在 12px 圆角框里）、按控件高度分级的五级圆角、实底凸起的活动 Tab、只在需要时出现的边框。
5. **开发工具的密度。** 一行一个基线（28px 控件、16px 图标、36px 活动栏按钮），不做网页仪表盘式的大卡片和大字号。
6. **状态不只靠颜色。** 图标形状、文字、数字至少其一；重要状态不闪烁；动效可被打断，遵守"减少动态效果"。
7. **证据而非断言。** "已验证"只来自 Core 的验证结果；未知就写未知；夹具数据明确标注为夹具。
8. **键盘与输入法安全。** 所有命令走统一键位表；新键逐个核对原生菜单、编辑器、终端与中文输入法组合期间的冲突。

## 3. 窗口结构

```text
┌ ●●● [侧栏][Agents|IDE] [←][→] │ 工作区自己的标题行内容 ⟨拖动保留区⟩ [⌘K][终端][右侧栏] ┐  40pt，底色层
│ 活动栏 │ 侧栏框              │ 内容框（12px 圆角，距右、下 6px）          │ 右侧栏（通高）     │
│ 52px  │ （随工作区换内容）     │ ┌ 主区：Agents 路由 ｜ IDE 编辑器组 ───┐ │ Agents：Inspector │
│ 随工作 │                     │ │                                    │ │ IDE：Agent 面板    │
│ 区换   │                     │ ├ 底部面板：一个窗口一个终端（只在主区下）┤ │                   │
│ 按钮   │                     │ └────────────────────────────────────┘ │                   │
└──────────────────────────────────────────────────────────────────────────────────────────┘
```

| 区域 | Agents 在前 | IDE 在前 |
|---|---|---|
| 标题行 | 后退 / 前进 + 会话与页面 Tab + "＋" | 命令中心"项目 · 检出"（点开即 `⌘P`），两侧是拖动区；右端多一个 Agent 面板开关 |
| 活动栏 | 对话、上下文、源代码管理，以及固定到活动栏的插件功能入口（如"导入会话"）；底部设置。智能体、插件的配置在设置里（`RC-DEL-03`） | 资源管理器、搜索、源代码管理、运行和调试；底部设置 |
| 侧栏 | 对话列表（需要你 / 进行中 / 已固定 / 最近 / 已归档） | 当前视图（树、搜索结果、变更列表）；运行和调试视图说明它依赖的 Core 能力（模块 4） |
| 主区 | 首页（输入优先）、对话、变更评审、源代码管理页、上下文、设置 | 编辑器组：文件、差异、设置；预览与固定 Tab；空编辑器的水印列出常用键（第一项"询问 Agent ⌘L"） |
| 右侧 | Inspector（运行、文件、LSP、子 Agent、检查点） | Agent 面板：自己的会话 Tab、同一个 Core 会话的对话、Composer；默认打开（`LC-D12`，[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §3） |
| 底部 | 终端，只在主区下；右侧栏不让位（`LC-D14`） | 同左 |

两个工作区**同时挂载**：后面的那个不可见、不可交互，但布局、滚动、输入原样保留（主区与侧栏由 `ModeStack`，右侧栏由 `InspectorFrame`）。切换只是一次 `setMode`，没有 Core 调用（打包应用探针 `m3-panel/07` 计数为 0）。细节：[module-1-shell/DESIGN.md](module-1-shell/DESIGN.md) §6。

### 3.1 共享与各自保存

| 共享（由 Core 持有，切换不读写） | 每个工作区各自保存 |
|---|---|
| Core 运行时、项目、会话、任务、工作树、资源身份、设置、权限、通知 | 当前 Tab / 编辑器、侧栏折叠与宽度、底部面板开合与高度、Inspector 状态、导航历史、视图显示状态 |

持久化：工作台 Store v2（每个项目一份，`lcx-workbench:v2:<项目>`，IDE 的 Agent 面板 Tab 在其中的 `ide.chat`）；布局 `lcx-layout`（Agents）/ `lcx-layout-ide:v2`（IDE，含 Agent 面板的开合与宽度）。

## 4. 页面清单与状态

"现状"只写已经在生产代码里、由真实 Core 能力驱动的部分；高保真原型与截图另列。

| # | 页面 | 工作区 / 模块 | 现状 | 原型 / 截图 | 主要阻塞 |
|---|---|---|---|---|---|
| 1 | Welcome | 窗口 / 模块 1 | 已实现：打开项目、最近项目（缺失目录置灰） | [screenshots](module-1-shell/screenshots/README.md) `welcome-*` | — |
| 2 | Agents 首页（输入优先） | Agents / 模块 2 | 已实现（A2-2）：没有会话时只有居中的输入框；有会话时输入框下两个分区，与侧栏"需要你"同源 | [module-2-agents/screenshots](module-2-agents/screenshots/README.md) | — |
| 3 | 全部会话 · 列表 | Agents / 模块 2 | 已实现（A2-1、A2-1b）：`ListSessions` 的列表，多选与批量固定 / 归档 / 撤销 | 同上 | — |
| 4 | 全部会话 · 看板 | Agents / 模块 2 | 已实现（A2-1）：按 Core 状态分列 | 同上 | 看板只是 Core 状态的分组视图，不拖卡改状态（`RC-DEL-02`） |
| 5 | Agent 会话 | Agents / 模块 2 | 已实现：会话 Tab 的对话 / 变更 / 时间线三种视图（`LC-D17`），交付清单（A2-5），状态词汇（A2-6） | 同上 | 子会话、复制会话：`CORE-REQ-09`；Notebook 视图见模块 5 |
| 6 | IDE 工作区 | IDE / 模块 1 S3 → 模块 3 | 外壳已实现（活动栏、侧栏视图、编辑器组、命令中心、终端）；右侧 Agent 面板（`LC-D12`）；工作树系留（I3-T）；VS Code 文本编辑器只读显示真实内容（I3-E1，本地 Core） | `ide-*`；[module-3-ide/screenshots](module-3-ide/screenshots/README.md) | 编辑与保存：`CORE-REQ-02` 写入未授权 |
| 7 | 资源管理器 | IDE / S3 | 已实现：目录树（适配层 `ListDir`）、Git 状态标记、预览 / 固定、在 Finder 中显示 | `ide-explorer-*` | 新建 / 删除 / 重命名：`CORE-REQ-02` |
| 8 | 搜索 | IDE / S3 | 已实现：Core `SearchText`（固定字符串，按文件分组） | — | 正则、大小写、Glob：`CORE-REQ-04` |
| 9 | 源代码管理 | IDE / S3；Agents 页 1.x | 已实现：暂存 / 取消暂存 / 还原 / 提交，每次操作后重读状态 | `ide-scm-diff-*` | 分支、同步：`CORE-REQ-05` |
| 10 | 差异评审 | IDE / S3；Agents 变更评审 1.x | 已实现：差异编辑器（Core `GitDiff`）；会话变更评审页 | `ide-scm-diff-*` | Hunk 级暂存：`CORE-REQ-05` |
| 11 | 终端 | 两个工作区 / S3 → 模块 3 | 已实现：一个窗口一个真实 PTY，切换不重建 | `ide-explorer-terminal-*` | — |
| 12 | 调试工作台 | 时间线 / IDE / 模块 4 | 已实现（本地 Core）：Agent 执行调试在时间线的 Agent 详情（D4-1）；程序调试在 IDE 的"运行和调试"、断点槽、调试工具条、调试控制台（D4-2，真实 `lldb-dap` 打包验收） | [module-4-debug/screenshots](module-4-debug/screenshots/README.md) | 发版 `OD-01`；被调试程序的输出 `CORE-REQ-14` |
| 13 | 设置 | 两个工作区 / S2、S2-R | 已实现：Tab / Sheet 双宿主；分组导航、搜索（注册表）、作用域标签、草稿与保存条、未保存标记；智能体与插件分页 | `settings-general-*`、`settings-search-1440-dark` | 应用外修改的冲突提示：MCP、技能的写入在 Core，接口没有摘要（`AC-G-06`） |
| 14 | 运行时检查器 | Agents / 模块 2 | 已实现：Inspector 主体与钉住（A2-4，`RC-ENH-02`）；运行时事件与 Agent Hub 在会话的时间线视图（A2-7，本地 Core） | 同模块 2 | Hub 事件：发版 `OD-01` |
| 15 | 认知检查器 | Agents / 模块 5 | 1.x 上下文页（任务状态图）；X-Ray 未实现 | — | `GetContextGraph` 在 Core HEAD |

## 5. LC 独有能力

| 能力 | 裁决 | 现状 | 下一步 |
|---|---|---|---|
| Focus Pulse（跨工作区注意力） | `RC-NEW-05`、`LC-D06` | 已实现：非当前模式的分段上显示"数字 + 最急项的形状"，不闪烁；收件箱与就地确认（A2-3） | 断点命中进入脉冲（模块 4 之后） |
| 工作树系留（Active Worktree Tether） | `INN-TETHER`，[DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) §3.1 | 已实现（I3-T）：跟随 / 钉住 / 手动，终端目录永不改写，按检出暂存编辑器布局 | 脏缓冲保护随编辑（写入授权后） |
| WriteLease + CAS 共编 | `RC-NEW-01` | 设计完成 | Core 阻塞：`WriteLeases` 在 Core HEAD；宿主文件读写 `CORE-REQ-02` |
| 证据驱动交付 | `RC-NEW-04` | 交付清单已实现（A2-5）：五个条件，每行写来源，不下"已验证"结论 | `VerifyDelivery` 接入（模块 5） |
| Context Budget X-Ray | `RC-NEW-03` | 设计完成 | Core 阻塞（`GetContextGraph`）；只显示实际 / 估算，不显示隐藏推理 |
| 双栖调试器 | `RC-NEW-02` | 已实现（模块 4，本地 Core）：两种协议各自的状态、权限、生命周期；彼此只留入口（`LC-D18`） | 发版 `OD-01` |
| 引用总线（`⌘L`） | `RC-NEW-06`、`LC-D12` | `⌘L` = 询问 Agent 已实现（IDE：面板 Composer；Agents：对话 Composer）；引用芯片未实现 | 随 VS Code 编辑器：有选区时附加带项目、工作树、路径、行范围、修订的引用 |

## 6. 视觉语言（摘要）

| 项 | 规则 | 细节 |
|---|---|---|
| 行高与控件 | 标题行 40pt；标题行控件一律 28px、16px 图标；活动栏 52px 列、36px 按钮、18px 图标 | [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) §5，`LC-D01`、`LC-D08` |
| 材质 | 底色层 → 内容框（12px 圆角、细边、一级阴影）→ 浮层；不做装饰性毛玻璃与渐变 | §2，`LC-D04` |
| 圆角 | `--r-xs 4` / `--r-sm 6` / `--r-md 8` / `--r-lg 12` / `--r-xl 16` + 胶囊；按控件高度取值；代码里禁止圆角字面量（架构测试） | §4，`LC-D07` |
| Tab | 柔和圆角 8px；活动 = 实底 + 0.5px 描边 + 控件阴影；悬停只是叠层；溢出时滚动 + 渐隐 + "所有 Tab"；活动 Tab 永远完整 | §6，`LC-D11` |
| 模式开关 | 中性凹槽 + 凸起滑块，与活动 Tab 同材质，不用强调色；窄窗只留图标 | `RC-CHG-03`，[设计实验 modes 板](design-lab/README.md) |
| 活动指示 | 流光环：与状态图标同尺寸的完整圆，1.2s 匀速、所有实例同相、总是配文字 | `LC-D10`，[activity 板](design-lab/README.md) |
| 颜色与主题 | 深色 / 浅色两套语义 token；高对比度模式加强描边；状态色总有形状或文字配合 | §3、§10 |

## 7. 动效（摘要）

- 时长 token：80 / 120 / 160 / 200 / 220ms；产品里最长的过渡 220ms。缓动三条：标准、进入、退出。
- 连续动画只动 `transform` / `opacity`（合成层）；高频运行时更新（流式文字、状态变化、看板换列）不做位移动画。
- 模式切换：新工作区一次淡入，旧工作区立即隐藏，不交叉；侧栏宽度直接到位（避免编辑器与终端逐帧重排）。
- 拖动期间零延迟跟手；`Esc`、失焦、丢失指针捕获都取消。
- "减少动态效果"：过渡为 0、动画单次 1ms；运行指示静止，由文字表达状态。

逐交互的触发、起止状态、时长、缓动、可中断性：[LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md)（2.0 扩展）与仓库现行规范 `docs/motion-design.md`。

## 8. 技术架构边界

| 保持 | 禁止 |
|---|---|
| Wails v2 + React + TypeScript；Go Core 通过薄适配层（`internal/backend`）暴露；工作台 Store（`useSyncExternalStore` + 纯 reducer + 不变量）；统一键位表；现有安全与权限体系 | Node 业务后端；第二套 Agent Runtime；重复的事件存储、CAS、任务系统、文件修改账本；为界面方便绕过 Core |

- 编辑器工作台：复用 VS Code（`LC-D13`，Owner 2026-11-25"ide 最好复用 vscode 不要自己写"）——`@codingame/monaco-vscode-api` 的工作台服务与部件挂进 LC 外壳的槽位，以隔离入口的 V1–V8 验证（WKWebView、外壳槽位、体积与冷启动、中文输入法、键位归属、主题、数据只经 Core、内存）为准入；取代原先"CodeMirror 6 隔离实验"（`OD-05`）的方向。多缓冲、撤销、脏缓冲、差异、LSP、DAP、文件修订、CAS、WriteLease 的检查项不变。未保存缓冲区的基础 LSP 同步仍是 2.0 目标（`RC-DEF-02` 拒绝推迟，`CORE-REQ-06`）。
- 能力控制：依赖 Core HEAD 的界面一律按真实能力显示或隐藏；本轮 Owner 不授权 Core 发版与正式钉住（`OD-01`），允许在独立环境用精确 Core 提交做兼容实验。
- 旧 Harness 分支 `integ/harness-final-desktop-20261111`（`27880d8`）：适配层复用、巨型运行时页面按功能拆开归位（`RC-DEL-01`），见 [harness-integration/PLAN.md](harness-integration/PLAN.md)。

## 9. 交付顺序

Owner 的六个阶段（详见 [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md)）：P1 设计融合 → P2 模块 1 收尾 → P3 Agents 工作区 → P4 IDE 工作区 → P5 调试与认知 → P6 全局精修。每个模块内部按"设计 → 原型 → 实现 → 验证 → 修订 → 文档 → 提交"闭环，不等全部设计完成再开工。

## 10. 文档地图

| Owner 要求的文档 | 本目录中的文件 | 说明 |
|---|---|---|
| DESIGN_MASTER.md | 本文 | 顶层设计 |
| DESIGN_DECISIONS.md | [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) | 26 项 + 认知方向的裁决，`LC-D01…` |
| FEATURE_TRACEABILITY_MATRIX.md | [FEATURE_TRACEABILITY_MATRIX.md](FEATURE_TRACEABILITY_MATRIX.md) | Owner 要求 → 裁决 → 模块 → 实现 → 证据 |
| CARBON_INTEGRATION_RECORD.md | [CARBON_INTEGRATION_RECORD.md](CARBON_INTEGRATION_RECORD.md) | Carbon 评审的来源、整合方式、Finding |
| DESIGN_SYSTEM.md | [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) | Token、组件状态、圆角、尺寸 |
| MOTION_SPEC.md | [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md) | 已有等价文档，持续更新，不另建 |
| IMPLEMENTATION_ROADMAP.md | [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md) | 当前路线与状态；文件级细节仍在基线计划 [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md) |
| ACCEPTANCE_MATRIX.md | [ACCEPTANCE_MATRIX.md](ACCEPTANCE_MATRIX.md) | 跨模块的验收状态；条目定义仍在 [LC_DESKTOP_ACCEPTANCE_CRITERIA.md](LC_DESKTOP_ACCEPTANCE_CRITERIA.md)（`AC-`） |
| 每个模块的 DESIGN / IMPLEMENTATION / ACCEPTANCE | `module-N-*/` | 模块 1：[设计](module-1-shell/DESIGN.md) · [实现](module-1-shell/IMPLEMENTATION.md) · [验收](module-1-shell/ACCEPTANCE.md)；模块 3：[设计](module-3-ide/DESIGN.md) · [实现](module-3-ide/IMPLEMENTATION.md) · [验收](module-3-ide/ACCEPTANCE.md) |
| 审核台账 | [REVIEW_LEDGER.md](REVIEW_LEDGER.md) | 发现、负责人、修复提交、复核状态 |
| 原型与截图 | [design-lab/](design-lab/README.md)、[module-1-shell/screenshots/](module-1-shell/screenshots/README.md)、[module-3-ide/screenshots/](module-3-ide/screenshots/README.md) | 设计比较板（2 倍）与生产界面整窗截图（夹具数据，已标注） |
| 打包应用验收方法 | [verification/UI_PROBE.md](verification/UI_PROBE.md) | 能证明什么、不能证明什么 |

## 11. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-11-25 | 建立本文：产品定义、原则、窗口结构、15 个页面的现状、LC 独有能力、视觉与动效摘要、架构边界、文档地图 |
| 2026-11-25 | Owner 的 IDE 修正：IDE 右侧常驻 Agent 面板（`LC-D12`）、编辑器工作台复用 VS Code（`LC-D13`，取代 CodeMirror 6 实验方向）、底部面板只在主区之下（`LC-D14`）；窗口结构图、页面 6、引用总线、文档地图随之更新 |
