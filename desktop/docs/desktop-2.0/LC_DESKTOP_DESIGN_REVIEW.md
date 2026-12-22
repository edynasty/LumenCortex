# LC Desktop 2.0 设计评审

> 评审对象：《LumenCortex Desktop 2.0 产品、UI/UX、交互、动效与技术架构详细设计基线》（"原设计"；章节号 §1–§18 指其第七部分的正式文档，"一"至"六"指前六部分）。
> 证据：`CS-` 见 [LC_DESKTOP_CURRENT_STATE_AUDIT.md](LC_DESKTOP_CURRENT_STATE_AUDIT.md)；`G-`、`CORE-REQ-`、`ADP-` 见 [LC_DESKTOP_FEATURE_GAP_MATRIX.md](LC_DESKTOP_FEATURE_GAP_MATRIX.md)；`[CL …]`、`[DOC …]`、`[OBS-…]` 见 [DEVIN_PRODUCT_RESEARCH.md](DEVIN_PRODUCT_RESEARCH.md)。
> 本文是**评审意见**，其中的修订内容是建议；产品取舍由 Owner 决定（[LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md)）。

## 1. 总体结论

原设计的**方向是对的**：共用 Shell、Tab 与业务实体分离、每 Tab 的导航历史、状态必须来自真实数据、两类调试分离、事件要能断线恢复、不为视觉牺牲认知架构——这些都被 Devin 的官方记录或 LC 的代码事实支持。

需要修订的地方集中在四类：

1. **把尚不存在的东西当成了已有的。** 编辑器、文件读写接口、命令审批、文件监听、"Workspace 包含多个 Project"在 LC 里都不存在；事件存储、CAS、DAP 只存在于 Desktop 尚未使用的 Core 版本。
2. **与仓库现行规范直接冲突而没有说明。** 共 14 处（§2）。
3. **把正交的概念混在一起。** Tab 的九种"状态"、四级配置作用域、看板的六列，都混入了不存在或不同层次的东西。
4. **个别依据不成立。** `Cmd+.` 切换模式、拖动看板卡片改变状态，都没有官方依据。

### 1.1 21 项裁决一览

| # | 条目 | 裁决 | 一句话 |
|---|---|---|---|
| DR-01 | Application Shell | ACCEPT_WITH_CHANGE | 演进现有 `AppShell`；页眉、模式选择器、导航并入现有工具栏一行；Tab 条归属于每个 Tab 组 |
| DR-02 | Mode Selector | ACCEPT_WITH_CHANGE | 两模式共用 Shell 成立；快捷键不能用 `⌘.`；模式是布局选择，不是路由 |
| DR-03 | Activity Bar | ACCEPT_WITH_CHANGE | 改为"按模式的视图集 + 公共底部区"；去掉与模式选择器重复的 Home / Agents |
| DR-04 | Sidebar | ACCEPT_WITH_CHANGE | 视图容器成立；状态存 Store 而不是靠保持挂载；删去 Move to Workspace |
| DR-05 | Workspace | ACCEPT_WITH_CHANGE | 2.0 取 Workspace = Project；多项目是架构决策，不是界面功能 |
| DR-06 | Tab System | ACCEPT_WITH_CHANGE | 统一为"带历史的导航容器"；状态改为正交标志；每模式各有 Tab 集，资源模型共享 |
| DR-07 | Tab Groups | ACCEPT_WITH_CHANGE + NEEDS_EXPERIMENT | 先只做水平分屏；上限由宽度与内存预算决定 |
| DR-08 | Agents Workspace | ACCEPT_WITH_CHANGE | 首页以 Composer 为先；看板列由 Core 状态派生；不做拖动改状态 |
| DR-09 | IDE Workspace | ACCEPT_WITH_CHANGE + NEEDS_EXPERIMENT | 分四级交付；编辑器需选型实验；依赖 Core 新能力 |
| DR-10 | Inspector | ACCEPT_WITH_CHANGE | 主体协议成立；分页不超过 5 个；可钉住主体 |
| DR-11 | Source Control | ACCEPT_WITH_CHANGE | 保留 LC 已有的"按 checkout"模型；分支 / 拉取 / 合并等 Core 尚无 |
| DR-12 | Diff Review | ACCEPT_WITH_CHANGE | 四类归属需要 Core HEAD + 编辑器经 Core 写入；先做文件级动作并写清撤销 |
| DR-13 | Debug Workbench | ACCEPT（需补充） | 与 Core HEAD 的两套调试能力吻合；需补所有权 / 授权界面 |
| DR-14 | Settings | ACCEPT_WITH_CHANGE | 作为 Tab 成立；按能力显示；作用域为三层 + 本机偏好 |
| DR-15 | Motion Design | ACCEPT_WITH_CHANGE | 采用现行 Token；不加 280 ms；菜单关闭不做动画；Tab 关闭不做布局动画 |
| DR-16 | Design Tokens | ACCEPT_WITH_CHANGE | 体系已存在，按需增补 |
| DR-17 | Core Integration | ACCEPT_WITH_CHANGE | 适配层已存在；先解决 Core 发版与能力探测 |
| DR-18 | Event Model | ACCEPT_WITH_CHANGE | 不新建 `DesktopEvent`；采用 Core HEAD 的信封与游标协议 |
| DR-19 | Persistence | ACCEPT_WITH_CHANGE | 界面状态按项目存本机；不存文件内容、对话内容、密钥 |
| DR-20 | Accessibility | ACCEPT_WITH_CHANGE | 基线已有；补 Tab 条 / 树 / 分屏的键盘模型 |
| DR-21 | Performance | ACCEPT_WITH_CHANGE | 目标合理；补内存预算与"在打包应用内测量"的方法 |

没有 `REJECT` 整项的条目；被否决的是若干子项（见各节的"否决的子项"）。没有 `UNKNOWN` 整项的条目。

## 2. 与仓库现行规范的冲突清单

以下每一处，原设计与 Desktop 仓库生效中的规范文档或代码契约不一致。**在 Owner 明确选择之前，现行规范优先**（Desktop `AGENTS.md`："preserve existing architecture unless the task explicitly changes it"；"silently replace an established design system" 被禁止）。

| # | 原设计 | 现行规范 / 契约 | 建议 |
|---|---|---|---|
| C-01 | Agents 首页默认显示 Command Center 看板与状态汇总（二.2.2、§5.1） | "No dashboard-first landing page"（`docs/information-architecture.md` §9）；"Task first… The composer is the primary control surface"（`docs/product-requirements.md` §2） | 首页以新建任务的 Composer 为先，其下是"需要处理"与"运行中"；看板 / 列表是"全部会话"页。修订 IA 措辞需 Owner 同意（`OD-02`） |
| C-02 | 一个包含七大类的 Settings 页面（三.3.6、§9） | "No giant settings page mixing unrelated concepts. Provider, MCP, Skills, Plugins, LSP remain separate concepts"（同上 §9） | Settings Tab 只是导航与搜索外壳；每个概念仍是独立面板、独立保存。需 Owner 确认这符合原约束的本意（`OD-10`） |
| C-03 | `Cmd+W` 关闭 Tab（三.3.2） | "`⌘W` — Hides the window… never quits, so it cannot drop a run by accident"（`docs/interaction-spec.md` §13）；原生菜单实现于 `menu.go:59` | `⌘W` 关闭当前 Tab；没有可关闭的 Tab 时隐藏窗口。"永不退出、不丢运行"的保证不变（`OD-09`） |
| C-04 | `motion-slow` 280 ms（§10.2） | "No normal product transition should exceed 260 ms"（`docs/motion-design.md` §2） | 不引入；没有哪个场景需要它 |
| C-05 | Dropdown 有 Enter 与 Exit（四.4.1、4.3） | "Menus, popovers, Select and the project switcher close at once, as native menus do"（同上 §3） | 保持现行：只有进入动画 |
| C-06 | 侧栏展开"以宽度变化为主"（四.4.2-C） | "Avoid animating width, height…"（同上 §1-5）；但现实现正是宽度过渡（`CS-15`） | 现状已是既成折中，保留；加入编辑器与多终端前做 `EXP-4` |
| C-07 | Tab 关闭 160 ms、其余 Tab 平滑填补（四.4.1、4.2-B） | 同上 §1-5；"Do not animate list reordering when high-frequency runtime updates arrive"（§6） | 关闭即移除，不做布局动画（理由见 `DR-15`） |
| C-08 | Activity Bar 48、Sidebar 260（210–420）、Inspector 320（260–480）、Bottom 240（120–480）（二.2.1、§2.2） | Rail 52、Sidebar 264（216–380）、Inspector 320（280–440）、Terminal 280（140–640）（`frontend/src/styles/tokens.css:67-72`；`frontend/src/lib/layout-preference.ts:11-13`） | 沿用现值。差异在 4 px 量级，没有证据表明改了更好，而改动会使已保存的布局与视觉基线失效 |
| C-09 | Activity Bar 图标 20 px（三.3.3） | "Typical icon size: 12–16 px inside rows and controls; up to 22 px for brand and empty states"（`docs/design-system.md` §10）；现为 19 px（`Rail.tsx:55`） | 保持 19–20 px；在规范里把"导航图标"单列一档 |
| C-10 | Workspace Service、Tab Service、Layout、Command Registry 等共享服务（五.5.1–5.2） | "Do not add Redux/Zustand by default… A global frontend store should only be introduced when multiple independent views need coordinated transient state"（`docs/frontend-architecture.md` §7） | 条件已满足，引入一个**不带新依赖**的工作台 Store（`useSyncExternalStore`，仓库已有先例）。需 Owner 确认（`OD-11`） |
| C-11 | "UI 不应轮询多个接口拼凑 Agent 状态"，以统一事件作为状态来源（五.5.3） | "Wails runtime events are hints that state changed. They are not the source of truth… It must not reconstruct runtime truth by replaying live events"（同上 §9） | 两者可以统一为"快照为准 + 事件增量 + 游标补读"，见 `DR-18` |
| C-12 | Agent Inspector 作为一种 Tab；时间线、诊断进入主区（§4.1、§5.6–5.7） | "Runtime telemetry cannot become the main center view"（`docs/information-architecture.md` §9） | 遥测留在 Inspector 与次级视图；主区仍是任务与对话。时间线作为会话 Tab 内的一个视图，而不是独立的顶层 Tab 类型 |
| C-13 | 列出尚无运行时支持的功能入口（Debug、Approvals、Sandbox、Cognitive 下多数项） | "The UI must not imply a capability that the runtime cannot perform"（`docs/product-requirements.md` §8） | 按能力显示：运行时没有的入口不渲染，而不是渲染成禁用 |
| C-14 | 界面名词均为英文（Agents、Explorer、Run & Debug…） | "Chinese is the default UI language"（Desktop `AGENTS.md`） | 中文为默认文案；"Agents""IDE"作为产品名词保留原文（交互规格 §19） |

另有一处**原设计内部**的不一致：四.4.2-C 要求侧栏"以宽度变化为主"，§10.4 又要求"尽量避免 width/height 动画"。

## 3. 逐项评审

### DR-01　Application Shell　——　ACCEPT_WITH_CHANGE

**原设计**：十一层结构（Native Window、Application Header、Mode Selector、Navigation Bar、Activity Bar、Sidebar、Tab Bar、Main Workspace、Auxiliary Sidebar、Bottom Panel、Status Bar），由统一的布局管理服务控制；Tab Bar 38 px 独立一行。

**证据**

- LC 已有统一外壳，包含其中 7 个区域（`CS-02`、现状审计 §2）。
- Devin 的 Agents 视图把窗口控制、模式选择器、前进后退、Tab、"+" 放在**同一行**（`[OBS-1]`，约 40 px），其下每个会话另有一行约 40 px 的头部；没有状态栏（`[CL v3.5.17]`）。
- LC 工具栏高 48 px，红绿灯内嵌其左侧（`main.go:47-48`；`shell.css:33`）；它现在承载当前会话的标题、视图切换与动作。

**保留**：统一 Shell；布局由一处管理；所有可调区域有上下限；主工作区优先。

**修订**

1. **Header、Mode Selector、Navigation Bar 合并为现有的一条工具栏**（48 px），不新增行。顺序：窗口控制预留区 → 侧栏开关 → 模式选择器 → 后退 / 前进 → 当前资源的视图切换与动作（沿用现有工具栏的这一段）→ 命令面板入口 → 右侧面板开关 → 底部面板开关。"不重复显示相同导航信息"是原设计 §2.3 自己的要求。
   **Tab 条不放进工具栏，而是属于每个 Tab 组**（34 px，位于该组内容的上方；只有一个组时，它看起来就是原设计的 Tab Bar 行）。不照搬 Devin 把 Tab 放进标题行的做法，理由有三：① 原设计要求分屏（§4.4），IDE 模式还需要编辑器分组，"每组一条 Tab 条"是唯一在多组与两种模式下都一致的位置；放进工具栏则只能表示一个组，分屏时 Tab 必须搬家；② LC 的工具栏已经承载当前资源的视图切换与动作，Tab 占用它之后这些动作仍需要另起一行，垂直空间并不会省（Devin 也是"标题行 + 会话头"两行）；③ 工具栏是窗口拖拽区，在其中拖动 Tab 需要与拖动窗口区分。
2. **Status Bar 只在 IDE 模式显示**（24 px，新 Token）。Agents 模式下，现有侧栏底部的运行状态已承担同样职责。依据：Devin 在 ACC 默认隐藏状态栏。
3. **Auxiliary Sidebar 就是现有的 Inspector 槽**，不新建第二个右侧区域。Agents 模式放 Inspector，IDE 模式放 Agent 面板（`DR-09`）。
4. **Bottom Panel 由"终端停靠区"泛化为带分页的面板**（终端 / 问题 / 输出 / 调试控制台），沿用现有高度约束与 `Ctrl+\`` 开关。
5. 尺寸沿用现行 Token（冲突 C-08）。

**否决的子项**：面板位置调整（`G-04`）——固定拓扑可覆盖常见布局，换位引入的状态组合在 4 个断点下难以保证质量。

**需要的实验**：`EXP-8`——用指针事件实现 Tab 拖动（排序、跨组、从侧栏拖入主区分屏）在 WKWebView 中的表现。

**留给 UX 审核的问题**：加入 Tab 条后，会话内容区顶部的大标题与 Tab 标题重复；建议把它收敛为一行元信息（状态、Agent、模型、运行位置）。

### DR-02　Mode Selector　——　ACCEPT_WITH_CHANGE

**原设计**：左上角下拉选择器；`Cmd/Ctrl+.` 循环切换；各模式布局分别保存；切换不重载、不终止 Agent、不丢编辑器状态；当前 Tab 在新模式不适用时保留但不强行关闭。

**证据**

- 原地切换、不重载：`[CL v3.8.20]`。观察到标题行的 "Agents ⌄"（`[OBS-1]`）。
- `Cmd/Ctrl+.` 在官方记录中是 "cycles the agent mode"（`[CL v3.11.212]`），不是视图切换。在 VS Code 系编辑器里它是 Quick Fix 的惯用键；在 macOS 上 `⌘.` 是通用的"取消"。
- LC 没有模式概念（`CS-03`）；运行由 Go 侧的监督器持有，与界面无关（`CS-14`），所以"切换不终止 Agent"在架构上天然成立。
- Devin 切换后出现过状态栏不恢复、窗口按钮不恢复的缺陷（`[CL v3.11.228]`、`[CL v3.14.30819]`）。

**保留**：两模式共用 Shell；布局分别保存；切换是纯界面状态变化。

**修订**

1. **模式的定义**：模式 = "当前使用哪一套工作台布局"（Tab 组、侧栏视图、右侧面板内容、底部面板、状态栏显隐）。它不是路由，也不拥有任何业务状态。Shell 各部件的显隐必须是 `(mode, 窗口宽度)` 的纯函数，切换时不允许任何部件"记住"上一个模式的显隐——这直接防住 Devin 出过的那类缺陷。
2. **快捷键不用 `⌘.`**。建议 `⌥⌘A`（再按一次返回），并在视图菜单中列出。最终键位由 `OD-08` 决定，决定前做 `EXP-9`（与系统快捷键、Wails 编辑菜单、xterm、将来的编辑器键位表做冲突核对）。
3. **选择器形态**：只有两个模式时，下拉需要两次点击且收起后看不到另一项；分段控件（`Agents｜IDE`）一次点击、两种状态始终可见。建议用分段控件，窄窗口下收成图标；如 Owner 希望与 Devin 一致，下拉也可接受（`OD-08`）。
4. **跨模式的 Tab**：每个模式有自己的 Tab 组；资源在"当前模式能承载"时就地打开，否则切到能承载它的模式（`DR-06` 的宿主能力矩阵）。底层的资源模型（会话视图模型、文档缓冲、Diff 模型）按资源键共享，不按 Tab 复制——这是防止"模式切换导致状态重复"的机制。
5. **IDE 模式的可用性**：在 IDE-0（`DR-09`）交付之前，模式选择器不显示（冲突 C-13）。

### DR-03　Activity Bar　——　ACCEPT_WITH_CHANGE

**原设计**：稳定的全局导航，9 个入口对两个模式通用：Home、Agents、Explorer、Search、Source Control、Run & Debug、Approvals、Integrations、Settings；支持排序与隐藏。

**证据**

- LC 的 Rail：5 个页面 + 插件 + 设置，52 px 宽，按钮 36 px（现状审计 §2）。
- Devin 的 Agents 视图图标栏与 VS Code 式的 IDE 图标集不是同一套（`[OBS-1]`；IDE 一侧为推断）。
- 同时存在"模式选择器的 Agents""Activity Bar 的 Agents""Home"三个入口，指向同一个地方。

**问题**：九个入口对两个模式通用，会出现"在 Agents 模式点 Explorer 该发生什么"的歧义——要么隐式切模式（点击图标导致整个工作区变化，因果不直观），要么在 Agents 模式里也塞一个文件树（两套侧栏内容并存）。

**修订**

1. Activity Bar 是一个组件、两个分区：
   - **上区：当前模式的视图**。Agents 模式：会话、待处理、上下文。IDE 模式：资源管理器、搜索、源代码管理、运行与调试（后者在 `P6` 前不显示）。
   - **下区：两模式共用**。集成（插件、MCP、技能）、设置。
2. 去掉 Home 与 Agents 两个入口：模式选择器已经承担；Agents 模式的首页是固定在首位的 Tab（`DR-08`）。
3. "Approvals" 改名为"待处理"，内容是**所有需要人的事项**：等待放行的工作流闸门、待启动的委派提案、失败与中断的会话；将来加入检查审批与命令审批。徽标数字就是这个列表的长度。这样徽标有明确含义，也不需要一个只在少数时候有内容的独立页面。
4. LC 现有的 "Agent" 页（Agent 目录与编辑）并入设置的 "Agents" 分类；"源代码管理"页进入 IDE 模式；会话自己的变更仍在会话 Tab 内。
5. 按钮点击区从 36 px 加到 40 px（52 px 宽的栏内可行）；提示改用现有的 `Tooltip` 基础组件。

**否决的子项**：视图排序与隐藏（`G-14`）。VS Code 需要它是因为扩展会无限增加图标；LC 每个模式 3–4 个固定视图，没有这个问题。

### DR-04　Sidebar　——　ACCEPT_WITH_CHANGE

**保留**：侧栏是视图容器；切换视图不重建整个侧栏；标题区有视图名与动作。

**修订**

1. "不重建"的实现方式：视图的界面状态（展开的目录、滚动位置、过滤条件、搜索词与结果）存入工作台 Store，**只挂载当前视图**。不采用"所有视图保持挂载、隐藏不活动的"做法——那会让文件树、搜索结果、会话列表同时常驻内存，违背有界内存的要求（Desktop `AGENTS.md`："bounded in frontend memory"）。
2. 标题区去掉"视图切换"控件（与 Activity Bar 重复）。保留：视图名、该视图的主要动作（如新建会话、刷新）、"…"菜单、折叠。
3. Agents 模式的会话视图沿用现有分组（需要处理 / 运行中 / 置顶 / 最近 / 已归档）；"Favorites"即现有的"置顶"，不新增概念（`G-17`）；增加状态过滤与排序。
4. 右键菜单与行内"…"菜单使用同一份动作表。动作：打开、在新 Tab 打开、在侧边打开、重命名、置顶 / 取消置顶、标记完成、归档、删除。
5. **删除** "Move to Workspace"（`CS-05`：会话存于项目自己的数据库）。**暂缓** "Duplicate""Create Child Session"（`CORE-REQ-09`）。

### DR-05　Workspace　——　ACCEPT_WITH_CHANGE

**原设计**：Workspace 是用户工作环境，包含 Project References、Tabs、布局、导航历史；可创建、重命名、收藏；不同 Workspace 布局独立；"Session 是否可以跨 Workspace 使用，应由 Core 的真实模型决定"。

**证据**：一次一个项目、一个 Engine；切换项目会关闭上一个项目的运行（`CS-05`）；114 个桥接方法都隐含"当前项目"。

**裁决说明**：原设计自己把决定权交给了 Core 的真实模型，而真实模型的答案是：**Session 属于且仅属于一个项目目录**。

**修订**

1. 2.0 中 **Workspace 与 Project 是同一个东西**，界面上只出现"项目"一个词。实体关系：

   ```text
   Application ── 1:1 ── 当前 Project（目录路径）── 1:N ── Session ── 1:N ── Task / 子 Session
                                   │
                                   └── 1:1 ── WorkbenchState（Tab、布局、导航历史；存本机）
   ```
2. 工作台状态**按项目路径**保存；切换项目时恢复该项目上次的 Tab 与布局。
3. 切换项目前如有运行在进行，**必须确认**（现在没有，`CS-05`）。这是一个独立于 2.0 的现存风险，建议提前修。
4. "多个项目同时打开且各自的 Agent 都在运行"是一项架构工作（适配层持有多个 Engine，所有接口带项目句柄），不是界面功能。列为 `OD-03`；在它被批准之前，设计中所有"按 Workspace 分组""Workspace Selector""多项目树"均不实现。

### DR-06　Tab System　——　ACCEPT_WITH_CHANGE

**原设计**：三类 Tab（Application / Agent / Resource）；九种状态；十五条规则；每 Tab 独立历史；右键菜单；快捷键表。

**证据**：ACC Tab 各自有前进 / 后退历史（`[CL v3.13.4]`）；关闭 Tab 不影响会话（`[CL v3.12.32]`、`[CL v3.13.4]`）；IDE 模式下设置在当前模式开 Tab（`[CL v3.12.32]`）。LC 完全没有 Tab（`CS-01`）。

**保留**：Tab 是界面导航载体，不是业务实体；关闭 Tab ≠ 关闭 / 终止 / 删除；每 Tab 独立历史；固定、排序、溢出、右键、恢复最近关闭。

**修订**

1. **一个模型，而不是三类生命周期。** Tab = "带历史的导航容器"。它当前显示的资源决定标题、图标、可用动作与关闭时的确认规则。原设计的三类区别实际上是"资源种类的属性"，放在资源种类的描述符里即可（交互规格 §6.2）。
2. **状态改为正交的字段**。原设计的 New / Preview / Open / Pinned / Dirty / Active / Inactive / Closing / Closed 不是同一维度上的互斥状态：

   | 维度 | 取值 | 来源 |
   |---|---|---|
   | 固定 | `pinned: boolean` | Tab 自身 |
   | 预览 | `preview: boolean` | Tab 自身 |
   | 活动 | 派生自所在组的 `activeTabId` | 组 |
   | 未保存 | 派生自资源（文档缓冲） | 资源模型 |
   | 关闭中 | 仅在等待确认时存在 | 瞬时 |
   | 已关闭 | 进入"最近关闭"栈（上限 20） | Store |

   "New" 不需要。
3. **Preview 只用于文件、Diff、搜索结果。** 会话不用预览：打开会话是有意的动作，预览语义会让一次误点替换掉正在看的运行中会话。
4. **去重**：同一组内同一资源只有一个 Tab；再次打开即聚焦。
5. **每个模式有自己的 Tab 组**；"宿主能力矩阵"决定某类资源在哪个模式的主区可以打开（交互规格 §6.3）。
6. **Tab 条属于 Tab 组，位于该组内容上方**（`DR-01`）。溢出时横向滚动，并在末尾出现"全部 Tab"菜单。
7. **快捷键修订**：

   | 原设计 | 问题 | 修订 |
   |---|---|---|
   | `Cmd+W` 关闭 Tab | 与现行契约冲突（C-03） | 关闭当前 Tab；没有可关闭的 Tab 时隐藏窗口 |
   | `Cmd+T` 新建 Tab | 可用 | Agents 模式：新建任务页；IDE 模式（有 LSP 后）让位给"转到工作区符号"并改用 `⌘N` |
   | `Ctrl+Tab` 切换下一个 | 语义不明 | 按最近使用顺序切换（按住 `Ctrl` 连按 `Tab` 循环）；按位置切换用 `⌥⌘←` / `⌥⌘→` |
   | "最近 Tab" `Cmd+Shift+T` | 该键位的通行含义是"重新打开已关闭的 Tab" | 改为"重新打开已关闭的 Tab" |
   | 前进 / 后退 `Cmd+]` / `Cmd+[` | 在代码编辑器里这两个键是缩进 / 反缩进 | 焦点不在代码编辑器时用 `⌘[` / `⌘]`；在编辑器内用 `⌃-` / `⌃⇧-` |
   | 命令面板 `Cmd+Shift+P` | LC 现为 `⌘K`（原生菜单拥有） | `⌘K` 为主，`⇧⌘P` 为别名；`⌘P` 为快速打开 |

   这要求键位带"上下文条件"，即一个真正的键位注册表（`G-32`）。
8. **右键菜单**去掉 "Copy Link"（LC 没有可分享的链接）与 "Move to New Group"（并入 "在侧边打开"）；其余保留。
9. **关闭确认规则**按资源种类：会话——不确认（运行不受影响）；有未保存修改的文件——确认；调试——询问是否终止被调试程序（对应 `DebugDisconnect(terminateDebuggee)`）；其余——不确认。

### DR-07　Tab Groups　——　ACCEPT_WITH_CHANGE + NEEDS_EXPERIMENT

**保留**：分屏；数量以空间和性能为限而不是固定为 8。

**修订**

1. 2.0 只做**水平分屏**（Split Right、关闭组、组间移动 Tab、拖动分隔条、双击均分）。Split Down、Maximize Group 推迟（`G-29`）。数据模型按树形预留，实现只用一层。
2. 上限：`maxGroups = min(4, floor((主区宽度 + 间隙) / (360 + 间隙)))`。360 px 是会话视图在不换成单列的前提下可读的最小宽度（取现有抽屉内容宽度的量级）；4 是内存上限的初值。1440 宽、侧栏展开、右侧面板关闭时可得 3 组。
3. 每个可见的会话面板有自己**有界**的运行时状态（消息窗口 + 180 条事件尾巴）；不可见的 Tab 只保留恢复所需的最小信息。现在这份状态全应用只有一份（`CS-14`），是本项的主要工作量。

**需要的实验**：`EXP-5`——1 至 4 个会话面板同时流式输出时的内存与帧率；据此确定上限 4 是否成立。

### DR-08　Agents Workspace　——　ACCEPT_WITH_CHANGE

**证据**：`CS-17`（状态与控制面）；`G-34`–`G-51`；冲突 C-01、C-12。

**保留**：Board 与 List 是同一份数据的两种视图；状态必须映射 Core 状态；卡片字段清单；Session Workspace 的组成；时间线；不暴露隐藏推理。

**修订**

1. **首页**（固定在首位、不可关闭的 Tab）自上而下：新建任务 Composer → "需要处理"（与 Activity Bar 的待处理视图同源）→ "运行中" → "最近"。状态汇总（"运行中 3""等待 2"）做成**可点击的过滤条件**，不是指标卡片。看板 / 列表是从这里进入的"全部会话"页。
2. **看板列由 Core 状态派生**，不自创：

   | 列 | 包含的 Core 状态 | 版本 |
   |---|---|---|
   | 需要处理 | `waiting_gate`、`failed`、`interrupted` | 钉住 |
   | 运行中 | 本进程在运行；以及 `running` 但不在本进程（标注"在别处运行"） | 钉住 |
   | 已暂停 | `paused`、`pause_requested`、`interrupted(paused)` | HEAD |
   | 未开始 | `created` | 钉住 |
   | 已完成 | `completed` | 钉住 |

   **没有 Queued 列与 Blocked 列**：Core 没有这两种会话状态。任务层面的"受阻"在卡片上以标记显示。
3. **否决"拖动卡片改变状态"**。理由：① 状态是运行的结果，不是可以指派的字段；② 把"停止运行""重试"这类有后果的操作藏在拖放手势里，用户无法在松手前知道会发生什么；③ 没有任何 Devin 官方依据（交互调查步骤 8）。改为卡片上的显式动作，逐一对应 Core 命令：停止、继续、放行闸门；HEAD 之后增加暂停、单步、重试。
4. **Composer 运行中的两种发送**（依据 `[CL v3.11.212]`）：`Enter` = 引导当前运行（需要 Core HEAD 的 `SteerAgent`）；`⌘↩` = 排队到本轮结束。排队在客户端实现，必须明确显示"尚未提交"，可编辑、可撤销，应用退出即丢弃并在退出确认中提示。在钉住版本上只有排队。
5. **Agent Inspector 的 8 个分页收敛为 5 个**（`DR-10`）。
6. **否决 / 暂缓的子项**：Composer 的图片（`CORE-REQ-11`）；Tool / MCP 引用（`G-45`，未核实）；批量删除（每个会话的 Worktree 安全检查不同，逐项确认）。

### DR-09　IDE Workspace　——　ACCEPT_WITH_CHANGE + NEEDS_EXPERIMENT

**证据**：没有编辑器（`CS-06`）；没有宿主读写文件的 Core 接口（`CS-11`）；LSP 只有查询式接口（`CS-07`）；没有文件监听（`CS-10`）；搜索只支持字面量（`CS-19`）；Git 能力有限（`CS-09`）；DAP 仅 HEAD（`CS-08`）。

**原设计 §6.4 的立场正确**："选型必须先评估现有编辑器，不允许未经对比直接替换。"评估结果是：**没有现有编辑器**。

**修订：分四级交付，每一级都是可独立验收、有真实功能的版本。**

| 级别 | 用户得到什么 | 前置条件 |
|---|---|---|
| IDE-0 只读代码浏览 | 资源管理器、只读文件查看（高亮、Hover、转到定义）、搜索、Diff、多终端、右侧 Agent 面板、从代码 / 终端引用到 Composer | `CORE-REQ-02` 的读取部分；`ADP-04` |
| IDE-1 编辑 | 编辑与保存、未保存标记、冲突处理、文件操作、外部修改检测 | 编辑器选型（`EXP-3`、`OD-05`）；`CORE-REQ-02` 的写入部分；Core 升级 |
| IDE-2 语言智能 | 补全、内联诊断、代码动作、格式化、重命名预览、问题面板 | `CORE-REQ-06`（`OD-06`） |
| IDE-3 调试 | 程序调试界面 | Core 升级；IDE-1（断点槽位） |

**编辑器选型**（详见 [LC_DESKTOP_ARCHITECTURE_REVISIONS.md](LC_DESKTOP_ARCHITECTURE_REVISIONS.md) `AR-07`）：候选 CodeMirror 6 与 Monaco。LC 的特殊条件是：语言服务在 Go 侧（编辑器只需要一层薄的适配，用不上 Monaco 自带的语言 Worker）、渲染引擎是 WKWebView、仓库要求控制体积与内存、中文输入法是一等场景。据此 CodeMirror 6 是领先候选，但必须由一次有通过标准的实验决定，而不是在文档里指定。引入编辑器是一个新依赖，需要 Owner 批准。

**其它修订**

1. **Agent Chat 面板**与 Agents 模式的会话视图是**同一个组件**的紧凑布局（窄于 480 px 时隐藏次要信息），不写第二套。它放在现有的右侧槽内；该槽的最大宽度需要从 440 提高（聊天需要 360–560）。
2. **Bottom Panel**：把 "Output" 与 "Logs" 合并为一个带通道选择的"输出"；"问题"在 IDE-2 之前只显示已打开文件的诊断。
3. **Status Bar** 的每一项都必须有数据来源：分支（会话运行时信息 / 需 `CORE-REQ-05` 才有主工作区分支与同步状态）、诊断计数（IDE-2）、语言 / 编码 / 行列 / 缩进（编辑器本地）、Agent 状态（`activeRuns`，已有）。没有来源的项不显示。
4. "多项目树"不做（`DR-05`）。

### DR-10　Inspector　——　ACCEPT_WITH_CHANGE

**保留**：按当前对象展示上下文；统一协议、内容由各模块提供。这是 LC 相对 Devin 的差异化所在——Devin 没有对等的强项（研究文档 §5 第 10 行）。

**修订**

1. **主体协议**：`InspectorSubject = { kind, id, … }`，种类为 `session`、`task`、`toolCall`、`file`、`debug`、`project`。各模块注册"某种主体提供哪些分区"。
2. **主体跟随规则**：默认主体 = 活动 Tab 的资源。在 Transcript 里点一个工具调用、在任务树里点一个任务，主体随之变化。提供"钉住"开关：钉住后不再跟随选择，直到取消。没有钉住时，频繁点击会让右侧内容不停跳变。
3. **分页不超过 5 个**。现有 5 个分页在英文下已经出现过放不下的问题（提交 `65b0281` 的说明）。会话主体的分页：概览（任务简述 + 运行设置）、任务（Task State、子 Agent / 任务图）、活动（工具调用与事件时间线合并，按种类过滤）、上下文（窗口占用、记忆）、检查。"Files" 移到侧栏与会话的变更视图；"Diagnostics" 进入设置的高级分类。
4. 每种主体的数据来源与版本要求见交互规格 §10.3。"文件由哪个 Agent 修改"在钉住版本上无法回答（`G-56`）。
5. Agents 模式下 Inspector 默认关闭，由用户打开（现行规范，冲突清单未列入因为原设计也未要求默认打开）。

### DR-11　Source Control　——　ACCEPT_WITH_CHANGE

**证据**：`CS-09`。LC 已有的 SCM 按"主工作区 / 某个会话的 Worktree"组织，比原设计 §7.1 的单仓库视图更贴合"每个写入的 Agent 有自己的工作树"这一 Core 默认模型。

**修订**

1. 保留 checkout 选择器（主工作区｜各会话的 Worktree）作为 SCM 视图的第一层。
2. 只呈现 Core 提供的动作：暂存、取消暂存、还原、提交、推送、Worktree 的检查 / 冲突 / 应用 / 移除。
3. 分支切换、拉取、合并状态、同步状态：`CORE-REQ-05` 之前不显示入口。
4. 现有的"分支图"是由 Worktree 状态合成的示意，不是提交历史；在界面上不要称为"提交图"。

### DR-12　Diff Review　——　ACCEPT_WITH_CHANGE

**原设计**：区分 Agent / User / External / Git 四类变更；显示变更的 Agent、Task、Session、验证状态；Accept / Reject / Revert 等动作要有明确的目标版本和撤销策略。

**证据**：`G-80`–`G-84`；`CS-11`。

**修订**

1. **归属的可行性分版本说明**：

   | 类别 | 钉住版本 | Core HEAD |
   |---|---|---|
   | Agent 变更 | 只能按 Worktree 区分"哪个会话"；共享工作树内无法归属到某次编辑 | `edit.committed` 事件带会话与运行标识；`EditDiff` 可取任意两个修订之间的差异 |
   | 用户变更 | 无法识别 | 仅当编辑器经 Core 的写入路径保存，并带用户身份（`CORE-REQ-02`） |
   | 外部变更 | 无法识别 | 当前修订不等于最后一次已知提交的修订 |
   | Git 变更 | `GitStatus` / `GitDiff` | 同左 |

   因此"四类归属"是 IDE-1 之后的能力，不是 Diff 视图本身的功能。
2. **动作定义**（每个动作写清目标与撤销）：

   | 动作 | 含义 | 目标 | 撤销 |
   |---|---|---|---|
   | 暂存 | `GitStage` | 该 checkout 的索引 | 取消暂存 |
   | 取消暂存 | `GitUnstage` | 同上 | 暂存 |
   | 还原 | `GitRevert`：丢弃工作区修改 | 该 checkout 的工作区文件 | **不可撤销**——必须确认，文案写明"无法恢复" |
   | 应用到主工作区 | `ApplySessionWorktree` | 主工作区 | 先看交接计划与冲突；应用后的撤销依赖 Git |
   | 在编辑器中打开 | 打开文件 Tab 并定位 | — | — |

   原设计的 "Accept / Reject" 不直接采用：在 LC 里它们分别对应"暂存 / 应用"与"还原"，含义因 checkout 而异，用具体动词更不容易误解。
3. Hunk 级接受 / 拒绝：`CORE-REQ-05`，暂缓。Devin 自己也把 diff zones 设为默认关闭（`[CL v3.11.212]`）。
4. "自上次查看以来"：值得做（`G-83`），需要 HEAD 的编辑事件与游标。

### DR-13　Debug Workbench　——　ACCEPT（需补充）

**证据**：`CS-08`。原设计"两类调试，统一 Inspector 入口，协议、生命周期和权限边界独立"与 Core HEAD 的实现一一对应，且 Devin 没有公开的 Agent 执行调试能力——这是 LC 的差异化。

**需要补充的三点**（原设计未涉及）

1. **所有权**。Core 的调试会话归属于一个 Agent 会话，带 `Owner` 与 `Epoch`，可以 `DebugTakeover`。界面必须始终显示"现在由谁控制被调试程序：Agent 还是你"，并提供接管 / 交还。由用户发起、没有 Agent 参与的调试是否需要一个承载它的会话，需实验确认（`EXP-7`）。
2. **授权**。`DebugGrant{Enabled, AllowAttach, AllowEvaluate}` 是宿主对会话的授权，默认应当关闭；求值有 `sideEffects` 开关。这些是安全相关的开关，放在调试视图顶部而不是设置深处。
3. **顺序**。Agent 执行调试不依赖编辑器，可以在 Core 升级后（`P3`）先交付；程序调试的断点槽位依赖编辑器，放在 IDE-1 之后（`P6`）。

关闭调试 Tab 时的规则已在 `DR-06` 第 9 点给出。

### DR-14　Settings　——　ACCEPT_WITH_CHANGE

**证据**：`CS-13`；`G-89`–`G-103`；冲突 C-02、C-13；`[CL v3.7.16]`、`[CL v3.12.32]`。

**保留**：作为 Tab；左侧导航 + 搜索；每项声明默认值、当前值、作用域、校验、生效时机、恢复默认。

**修订**

1. **作用域是三层配置 + 一类本机偏好**，不是四级：

   | 作用域 | 存放位置 | 例 |
   |---|---|---|
   | 本机界面偏好 | `localStorage` | 语言、主题、布局、最近项目 |
   | 全局 | `~/.config/lumencortex/lumencortex.json` 与凭据库 | Provider、模型、Agent 目录、并发上限 |
   | 项目 | `<项目>/lumencortex.json` 等（需受信任） | 项目级 Provider 覆盖、MCP、技能、工具权限 |
   | 会话 | 每次运行的参数 | 模型、努力等级、策略、步数、委派 |

   生效优先级：会话 > 项目 > 全局（越具体越优先）。原设计写的 `Global > Project > Workspace > Session` 容易被读成优先级从左到右递减，应改写。
2. **按能力显示**。下列分类在对应能力到位前不出现：Keyboard Shortcuts（`P1` 只读、`P7` 可编辑）、Notifications（`P2`）、Editor / Files（`P5`）、Cognitive 下除"上下文"外的各项（`P3`）、Approvals / Sandbox（`CORE-REQ-07`）、Storage / Diagnostics / Logs（`P3`）。
3. **每个面板保持独立保存语义**（冲突 C-02）。现有模型面板"打开后保持挂载以保留未保存编辑"的做法（`SettingsSheet.tsx:99-102`）在 Tab 化后改为：未保存的草稿存入面板自己的状态，切换面板不丢，关闭 Settings Tab 时如有未保存草稿则确认。
4. "Restart Requirement" 字段保留在描述符里，但 LC 目前没有任何需要重启的设置，不要为它设计专门的界面。
5. 全局配置的写入已有乐观并发（`globalDigest`）；设置页在检测到外部修改时应提示重新载入，而不是覆盖。

### DR-15　Motion Design　——　ACCEPT_WITH_CHANGE

**证据**：[DEVIN_VISUAL_AND_MOTION_AUDIT.md](DEVIN_VISUAL_AND_MOTION_AUDIT.md) §3、§5；冲突 C-04–C-07。

**保留**：六条原则（因果、连续、克制、状态明确、性能优先、可关闭）；运行状态必须对应真实事件；拖动期间无过渡延迟；不对流式文本逐 Token 做动画。这些与现行规范一致。

**修订**（完整参数见 [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md)）

1. **以现行 5 个时长 Token 与 3 条缓动为基础**，新场景映射上去，不新建一套平行的 Token 名（`motion-fast` 等）。
2. 不引入 280 ms。
3. 曲线使用现行的三条贝塞尔，不用 CSS 关键字。
4. **菜单 / 下拉关闭不做动画**（现行规范；原生菜单也是如此）。
5. **Tab 关闭不做布局动画**。理由：① 连续按 `⌘W` 时，每次 160 ms 的收拢会让下一个目标位置在移动中；② 浏览器类产品的通行做法是关闭后保持其余 Tab 的宽度不变，直到指针离开 Tab 条，让下一个关闭按钮落在指针下；③ 现行规范禁止宽度动画。
6. **模式切换**：Shell 的外框（工具栏、图标栏）不动；侧栏内容与主区内容做 `--dur-base` 的透明度交叉；面板宽度变化沿用现有的 `--dur-panel` 过渡。总时长不超过 `--dur-page`。
7. 运行指示沿用 `.lumen-indicator` 并始终配文字（现行规范；与 `[OBS-2]` 一致）。

**需要的实验**：`EXP-4`——主区含编辑器与多个终端时，侧栏宽度过渡的每帧成本。

### DR-16　Design Tokens　——　ACCEPT_WITH_CHANGE

Token 体系已存在且由测试约束（`CS-15`）。增补清单：状态栏高度、Tab 的高度 / 最小宽 / 最大宽、拖放指示色、编辑器与语法配色（现有 `frontend/src/lib/syntax.ts` 的类别需对应到 Token）、分屏分隔线。

- "暗色主题优先，浅色必须具备完整 Token"——已满足（两套完整定义 + 高对比度）。
- "Interface Font / Code Font / CJK Fallback"——已满足（`tokens.css:17-19`）。不建议改用 Inter（`OD-18`）。
- "图标不混用"——已满足（Lucide；规范禁止第二个图标库）。

### DR-17　Core Integration　——　ACCEPT_WITH_CHANGE

**证据**：现状审计 §5；`EXP-1`。

**修订**

1. "统一经过适配层"已是现状（114 个方法、类型化桥、架构测试）。
2. 原设计列出的 Event Store、CAS、DAP 在钉住版本中不存在。**第一件事是 Core 发版与升级**（`CORE-REQ-01`、`ADP-01`、`OD-01`），它阻塞 23 项差距。
3. **能力探测**：Core HEAD 有 `Capabilities()`；Desktop 已有 `GetBuildInfo`。界面按"适配层报告的能力集合"决定显示哪些入口，而不是按版本号写死。这同时满足冲突 C-13。
4. 原设计把 Core Integration 排在 IDE 之后（Phase 4 在 Phase 3 之后）。应当提前：IDE-1 的保存、Diff 归属、时间线、调试都依赖它。

### DR-18　Event Model　——　ACCEPT_WITH_CHANGE

**原设计**：建议 `DesktopEvent{ID, Type, Version, Timestamp, WorkspaceID, ProjectID, SessionID, TaskID, Payload}`；并写明"如果 Core 已经存在等价的事件机制，应直接复用，不能再建第二套 Event Store"。

**证据**：`CS-12`。Core HEAD 的事件信封已包含原设计要求的全部字段及更多：

| 原设计字段 | Core HEAD 字段 |
|---|---|
| `ID` | `ID` |
| `Type` | `Type` |
| `Version` | `SchemaVersion` |
| `Timestamp` | `At` |
| `SessionID` | `SessionID` |
| `TaskID` | `TaskID` |
| `Payload` | `Data` |
| `WorkspaceID`、`ProjectID` | 无——一个 Engine 只服务一个项目，不需要 |
| — | `RunID`、`ParentRunID`、`WorkerID`、`Sequence`、`Cursor`、`Phase`、`CorrelationID`、`CausationID`、`Sensitivity`、`Reliability` |

**裁决**：按原设计自己的条件，**不新建 `DesktopEvent`**。直接透传 Core 的事件。

**修订：同步协议**（详见架构修订 `AR-05`）

| 原设计要求 | 处理方式 |
|---|---|
| 状态恢复 | 先取快照（`GetRunSnapshot` / `GetState`），快照带游标 |
| 断线重连 | 以最后处理的游标调用 `ResumeRuntimeEvents` |
| 事件重复 | 按 `ID` / `Cursor` 去重 |
| 事件乱序 | 持久事件按 `Cursor` 排序应用；小于等于已处理游标的丢弃 |
| 丢失 | 收到 `hub.events.gap` 即补读；游标过期（`ErrEventCursorExpired`）则重新取快照 |
| 版本兼容 | 未知的 `Type` 忽略；`SchemaVersion` 高于已知时只取已知字段 |
| 多窗口订阅 | 不适用（单窗口） |
| UI 订阅者销毁 | 订阅与可见的会话面板同生命周期；取消订阅函数在卸载时调用 |
| 长时间运行 | 每会话保留 10000 条持久事件；界面只保留有界窗口 |

"事件即提示"的现行原则不废除，而是成为这个协议在钉住版本上的退化形态：没有游标时，收到任何相关事件就重新读取权威状态。

事件类别的对应关系见架构修订 `AR-05` 的映射表；原设计列出的 `FileChanged`、`DiffUpdated`、`DebugStateChanged` 只在 HEAD 有对应事件。

### DR-19　Persistence　——　ACCEPT_WITH_CHANGE

**修订**

1. 界面状态（Tab、组、布局、导航历史、最近关闭）存 `localStorage`，**每个项目一份**，带版本号，容量有上限（建议 256 KB，超出时先丢弃历史）。
2. **不得存入**：文件内容、未保存的编辑、对话内容、密钥。依据：Desktop `AGENTS.md` 禁止在 `localStorage` 存密钥，而文件与对话内容可能含密钥。
3. 恢复时**逐项校验**资源是否仍然存在（会话是否还在、文件是否还在）；不存在的 Tab 静默丢弃，不弹错误。
4. 导航历史每 Tab 内存中保留 50 条，持久化最近 20 条；只存"资源 + 位置"，滚动位置不持久化。
5. "Dirty State 的恢复策略"：2.0 不做 Hot Exit；退出或关闭 Tab 时对未保存修改给出确认（`OD-15`）。
6. 启动顺序：先用本机保存的工作台状态渲染外壳与 Tab（标题用上次的），再向 Core 取权威数据校正——与 Devin 的做法一致（`[CL v3.7.25]`）。

### DR-20　Accessibility　——　ACCEPT_WITH_CHANGE

基线已有：焦点陷阱、对话框与抽屉的焦点返回、命令面板的 `combobox` 语义、分隔条的键盘操作、朗读区、减少动态效果、高对比度、状态都有文字（现状审计 §2）。

**补充**

1. Tab 条：`tablist` / `tab` / `tabpanel`；方向键移动焦点；`Home` / `End`；`Delete` 或 `⌘W` 关闭；`Shift+F10` 打开菜单。
2. 树：现有文件树有 `tree` 语义但没有方向键导航（`CS` §2），需要补齐上下移动、左右折叠展开、首字母定位。
3. 区域循环：`F6` / `Shift+F6` 在 工具栏 → 图标栏 → 侧栏 → 主区各组 → 右侧面板 → 底部面板 → 状态栏 之间移动焦点。
4. 拖放的每个操作都要有键盘等价物（移动 Tab：`⌃⌘←/→`；分屏：命令）。
5. "快捷键可配置"依赖键位注册表；可配置界面排在 `P7`。

### DR-21　Performance　——　ACCEPT_WITH_CHANGE

**保留**：§15 的目标值（Hover 150 ms 内、Tab 切换 200 ms 内、模式切换 300 ms 内、侧栏展开 250 ms 内、60 fps、虚拟化）。

**补充**

1. **内存预算**（原设计没有）：每个可见会话面板 = 消息窗口 + 180 条事件；每个后台 Tab 只留恢复信息；可见会话面板最多 4 个；终端最多 8 个（Go 侧既有上限）、每个回滚 5000 行。
2. **测量方法**：必须在打包后的应用（WKWebView）内测量，视觉测试的 Chromium 结果不能作为帧率与输入延迟的证据（`CS-24`）。
3. **切换的"完成"定义**：目标内容可交互（焦点就位、可滚动），而不是动画播放完。
4. 高频事件（流式输出、终端输出）不触发工作台 Store 的更新；它们走各自面板的局部状态。

## 4. 重点挑战问题的回答

### 4.1 Tab Architecture

| 问题 | 回答 |
|---|---|
| Tab 是否应该与 Session 完全分离？ | 是。运行由 Go 侧监督器持有（`CS-14`），会话存在 Core 数据库里，Tab 只是视图。Devin 为此修过多个缺陷（交互调查步骤 9） |
| 是否需要多种 Tab 生命周期？ | 不需要多种"生命周期"，需要的是每种**资源**声明自己的属性（能否预览、关闭是否确认、哪个模式能承载）。Tab 本身只有一个模型（`DR-06`） |
| Preview Tab 是否合理？ | 对文件、Diff、搜索结果合理；对会话不合理（`DR-06` 第 3 点） |
| Tab Group 如何持久化？ | 作为工作台状态的一部分按项目保存：组的顺序、各组占比、各组的 Tab 与活动 Tab（架构修订 `AR-03`） |
| Session Tab 关闭后如何恢复？ | 三条路径：侧栏点击；"重新打开已关闭的 Tab"；命令面板。会话本身没有变化，所以恢复只是重新建立视图 |
| Agent 运行中关闭 Tab 是否安全？ | 安全，且不需要确认。运行继续，侧栏与待处理视图继续反映其状态，通知照常。需要验收证明（`AC-T-06`、`AC-T-07`） |

### 4.2 Agents / IDE

| 问题 | 回答 |
|---|---|
| 两种模式是否应共享同一 Shell？ | 是（`DR-01`、`DR-02`） |
| 如何防止模式切换导致状态重复？ | 资源模型按资源键全局唯一（一个会话一个视图模型、一个文件一个文档缓冲），Tab 只引用它们；模式只保存布局 |
| 如何处理不同模式的 Sidebar？ | 一个侧栏容器，视图集随模式不同；每个模式记住自己上次的视图、宽度、折叠状态 |
| 是否需要独立布局？ | 需要：每个模式一份布局，按项目保存 |
| 是否应支持跨模式 Tab？ | 不做"一个 Tab 同时属于两个模式"。同一资源可以在两个模式各开一个 Tab，它们指向同一个资源模型 |

### 4.3 IDE 技术

| 问题 | 回答 |
|---|---|
| 现有 Editor 是否足够？ | 没有现有编辑器（`CS-06`） |
| 是否需要 Monaco？CodeMirror 6 是否适合？ | 由 `EXP-3` 决定；按 LC 的条件 CodeMirror 6 领先（`AR-07`） |
| 是否已有可复用的编辑器集成？ | 没有。可复用的是只读的 Diff 渲染与逐行语法着色 |
| LSP、DAP、Diff 如何集成？ | 都经 Go 适配层调用 Core，不在前端运行语言客户端或调试客户端（`AR-07`、`AR-08`） |
| 是否有不必要的技术重构？ | 原设计没有要求替换技术栈；需要避免的是为 IDE 重写 Shell（不必要）与为事件新建协议（不必要） |

### 4.4 动效

见 `DR-15` 与 [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md)。结论：时长数量级合理；问题在于另起了一套 Token、三处违反现行规范、两处是布局动画。

### 4.5 Agent 与 IDE 状态一致性

| 场景 | 设计能否正确处理 | 依据 |
|---|---|---|
| Agent 修改文件 | HEAD：`edit.committed` 事件 → 文档缓冲比对修订 → 无本地修改则重载，有则进入冲突态 | `AR-06` |
| 用户修改文件 | 保存经 Core 写入路径并带基准修订；修订不符则保存被拒绝并进入冲突态 | 需 `CORE-REQ-02` |
| 多 Agent 修改同一文件 | Core 的默认模型是每个写入的 Agent 一个工作树，冲突在应用 Worktree 时由交接计划暴露；共享工作树时由写租约拒绝 | `CS-11` |
| 未保存编辑 | 永不被静默覆盖：外部或 Agent 的新修订只会把缓冲标为"磁盘已变化" | `AR-06` |
| CAS 更新 | 即 Core 的按修订比较后写入 | `CS-11` |
| Git Diff | 与编辑修订是两套机制：Git 回答"相对提交改了什么"，修订回答"谁在何时改了哪一版" | `DR-12` |
| 外部文件变化 | 没有监听；在窗口聚焦、Tab 激活、保存前比对修订 | `CS-10`、`CORE-REQ-03` |
| Session 关闭 | 关闭 Tab 无影响；删除会话是独立的、带确认的动作 | `DR-06` |
| Runtime 重连 | 应用内没有"连接"会断（Engine 在同一进程）；真正的中断是应用退出，重启后以快照 + 游标恢复 | `DR-18`、`CS-16` |

**在钉住版本上，前五行全部无法实现。** 这不是设计缺陷，而是依赖关系：它们都需要 Core 升级与 `CORE-REQ-02`。

## 5. 设计补充

原设计要求从完整产品角度补齐。下表给出每项的现状与建议；规格见交互规格的对应章节。

| 项 | LC 现状 | 建议 | 阶段 |
|---|---|---|---|
| Command Palette | `⌘K`；命令 + 8 个会话 | 提供者模型：命令、会话、文件、设置项、符号；前缀切换范围；最近使用置顶 | P1（文件：P4；符号：P6） |
| Quick Open | 无；`FindFiles` 已桥接 | `⌘P`：IDE 模式查文件，Agents 模式查会话 | P1 / P4 |
| Breadcrumb | 工具栏有一级面包屑样式 | 文件 Tab 内：路径段 + 符号（符号需 `ADP-04`） | P4 |
| Editor Groups / Split View | 无 | 复用 Tab 组（`DR-07`） | P2 / P5 |
| Context Menu | 只有行内菜单 | 新建 `ContextMenu` 基础组件；每个菜单都有键盘入口与等价的可见按钮 | P1 |
| Drag and Drop | 无 | Tab 排序与跨组移动；文件拖入 Composer；会话拖到主区分屏。每个拖放都有键盘等价物 | P1 / P2 |
| Notifications | 朗读区播报 | 应用内"待处理"+ 可选的系统通知（默认关闭，每会话一条） | P2 |
| Undo / Redo | 无全局撤销 | 编辑器内由编辑器负责；破坏性较轻的界面动作（归档、关闭 Tab）用带"撤销"的提示条；不可撤销的动作（还原、删除）必须确认 | P1 起 |
| Recent History | 最近项目 8 个 | 加上最近关闭的 Tab、最近的命令 | P1 |
| Workspace Restore | 重新打开上次的项目 | 加上恢复该项目的工作台状态 | P1 |
| Search UX | 无界面 | 输入即搜（去抖 250 ms）、结果按文件分组可折叠、有界且提示"结果已截断"、单击预览双击固定 | P4 |
| Error Recovery | 已有按种类的恢复动作（Provider、权限、迁移、重新打开项目） | 保持；新增的每种错误都要归类并给出恢复动作 | 随功能 |
| Loading Skeleton | 只有加载点 | 规则：预期超过 300 ms 且内容形状已知时用骨架；否则用现有加载点；不允许没有终点的加载 | 随功能 |
| Empty States | 有 `EmptyState` 组件与规范 | 每个新视图定义空状态与主要动作 | 随功能 |
| Keyboard Navigation | 部分 | `DR-20` | P1 起 |
| Multi-Window | 不支持 | 不做（`OD-13`） | — |
| Multi-Monitor | 无 | 保存窗口位置；恢复时校验是否仍在某个屏幕内 | P7 |
| Window Resize | 4 个断点已定义 | Tab 条与分屏的收敛规则（交互规格 §17） | P1 / P2 |
| Agent Background Execution | 隐藏窗口继续运行；退出需确认 | 明确写入验收；"退出后继续"见 `OD-04` | — |
| **切换项目的确认**（原设计未列） | 没有 | 有运行时切换项目必须确认 | 建议立即 |
| **引用到 Composer 的统一动作**（原设计分散提及） | 无 | 一个动作、一个快捷键（`⌘L`），适用于 Transcript 选区、终端选区、代码选区、Diff 选区、文件 | P2 起 |
| **能力探测**（原设计未列） | 仅构建信息 | 界面按能力集合显示入口 | P1 |

## 6. 小结：保留、修订、补充

**保留**：统一 Shell 与原地切换；Tab 与业务实体分离；每 Tab 历史；Board 与 List 同源；状态来自真实数据；Inspector 按对象展示；两类调试分离；复用 Core 的事件机制；编辑器先评估后选型；三层验收；分阶段且每阶段独立验收；不暴露隐藏推理。

**必须修订**：

1. 页眉、模式选择器、导航栏三者 → 现有的一行工具栏；Tab Bar 由 Shell 级的一行改为每个 Tab 组各一条；
2. `⌘.` → 另选键位；
3. 九入口通用 Activity Bar → 按模式的视图集；
4. Workspace ⊃ Project → Workspace = Project；
5. 九种 Tab 状态 → 正交字段；
6. 看板六列与拖动改状态 → 由 Core 状态派生的列 + 显式动作；
7. Command Center 作为落地页 → Composer 优先的首页；
8. `DesktopEvent` → Core 的事件信封；
9. 四级作用域 → 三层 + 本机偏好；
10. 新的动效 Token 与 280 ms → 现行 Token；
11. 菜单退出动画、Tab 关闭动画 → 不做；
12. Phase 顺序 → Core 集成提前到 IDE 之前；
13. "应用关闭后 Agent 不被终止" → 按现架构重新表述，或作出架构决策；
14. 英文界面名词 → 中文默认。

**需要补充**：能力探测；调试的所有权与授权；内存预算与测量方法；切换项目的确认；"待处理"作为审批的归宿；引用到 Composer 的统一动作；排队消息的"未提交"语义；键位的上下文条件；恢复时的资源校验。
