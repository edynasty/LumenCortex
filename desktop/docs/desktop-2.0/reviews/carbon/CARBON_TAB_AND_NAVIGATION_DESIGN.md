# Tab 系统与多维导航架构设计（Carbon Review）

> 本文件针对 Owner 最关注的**标题行 Tab、胶囊形态、分屏 Tab Group、跨模式流转、溢出与拖放**给出独立且明确的架构裁决——既尊重单行顶栏的克制美感，又彻底根治现有实现（`74b6c44`）的结构隐患。

---

## 1. 独立裁决：标题行 Tab 该不该留？

### 1.1 现状核查与三大结构病灶（基于 `74b6c44`）
Owner 在 `R1/R2` 反馈中要求把 Tab 移入标题行并采用更圆润的形态（已实现于 `0afe945` 与 `4e8e433`）。方向直觉完全正确——**取消“主区顶部再插一条 34px Tab 条”，避免 `Toolbar (48px) + TabBar (34px) + PageBar (40px)` 三层叠加压扁主内容区。**

但实查 `74b6c44` 的代码实现，当前版本存在**三个硬伤**：
1. **窗口拖拽区被挤死（Verified P1 Defect）**：`shell.css:45` 将 `.toolbar-spacer` 设为 `flex: 1; min-width: 0;`，`.tabstrip` 设为 `flex: 0 1 auto;`。当打开 6 个以上 Tab（或 820px 窄窗下仅 4 个 Tab），`.toolbar-spacer` 宽度坍缩为 **`0px`**——整个 macOS 标题行除了几个按钮外**没有任何区域可以拖动窗口！**
2. **52px 标题行与 999px 风格冲突**：`tokens.css` 与 `shell.css:32` 把 `mac-inset` 工具栏拉高到 `52px`，而 Tab 在里面孤零零只占 `28px` 高；再加上大号圆角使 Tab 像极了网页过滤器标签，与精密桌面工程工具的冷静感产生脱节。
3. **与将来分屏的冲突未解**：若按传统 VS Code 做法把 Tab 放在每个分屏内部，标题行又要退回去变成空的浪费空间；若把所有分屏的 Tab 都塞进标题行，分屏时 Tab 会不知属于左侧还是右侧。

### 1.2 Carbon 最终裁决：**保留标题行单一主 Tab 条，并配套三项结构升级**
1. **标题行收紧为 `42px`（`Title Deck`）**，左右上下视觉居于黄金比例，macOS 交通灯天然居中，比原 `52px` 省出 `10px` 净工作区。
2. **硬性拖拽保留区（Guaranteed Drag Reserve）**：`.toolbar-spacer` 改为 `flex: 1 0 var(--drag-reserve-min)`（`≥880px` 为 `96px`，`<880px` 为 `48px`）。Tab 优先收缩并在达到保留下限时自动进入内部横向滚动，**无论开 20 个 Tab 还是缩到 560px，窗口永远可顺滑拖动**。
3. **分屏采用“主区由标题行 Tab 驱动 + 伴随分屏（Companion Split `⌘\`）”模型**：标题行永远管理**主工作区（Primary Pane）的 Tab**；当你按下 `⌘\` 开启右侧伴随分屏（例如左对话右 Diff、或左代码右对照文档），伴随面板只使用一个极轻的 **`28px` 上下文头栏**（资源图标 + 标题 + 交换位置 `⇄` + 升级为主 Tab `↗` + 关闭 `×`），**绝不在内容区上面再堆一条完整 Tab 条！**

---

## 2. Tab 视觉几何对比与选型

| 对比维度 | VS Code 尖角页签 | 当前 `74b6c44` 胶囊 Tab | **Carbon 8px 精雕同心 Tab（推荐）** |
|---|---|---|---|
| **外形几何** | 直角贴底（`radius: 0` 或 `4px` 上圆角），靠 1px 顶/底色线切割 | 过宽大圆角（`--r-md: 10px`，实际常被当胶囊感知），靠纯实底填充 | **高度 `28px`，统一同心圆角 `8px`（`--r-tab`）**，内置 `0.5px` 玻璃微边 + 顶部 `1px` 高光线 |
| **与 `Title Deck (42px)` 嵌套关系** | 贴底接缝，与 macOS 原生红绿灯格格不入 | `52px` 顶栏内上下各留 `12px` 空荡荡黑带 | `42px` 顶栏内上下各留 `7px`（$(42-28)/2 = 7\text{px}$），遵循同心圆角公式 |
| **活动态识别** | 顶/底粗线 + 高亮底色 | 仅实底填充（无边框、无下划线，低对比屏幕下容易糊成一团） | **`--surface-content-solid` 微抬升实底 + `--shadow-control` 微阴影 + `0.5px` `--line-strong` 亮边 + 中等字重 + 常显关闭 `×`** |
| **状态信号承载** | 易被插件塞满花哨文字 | 图标位变旋转加载 + 右上角点 | 左侧 `14px` 类型图标（运行态平滑切为静止/脉冲圆环）；右侧功能位：**平时悬停出 `×`，Fixed 变 `📌`，Dirty 变 `6px` 实心圆点（悬停变成 `×`），WriteLease 变青色小锁角标** |
| **宽度策略** | 等宽挤压 | 内容自适应 `96–200px`（活动态最小 `104px`） | **内容自适应 `92–196px`**（活动态保护最小 `116px`，固定 Tab 缩为 `图标 + 最多 6 汉字`） |

---

## 3. 分透镜 Tab 集合与跨透镜流转矩阵

> **核心原则**：在 IDE 里点开 12 个源码文件，绝不能把 Agents 模式下正在监工的 4 个核心对话 Tab 挤出视线。因此 **Workbench Store 为两个透镜维护两套独立 Tab 列表（`agents.tabs` 与 `ide.tabs`）**，而底层会话与文档缓冲全局共享。

| 用户动作 / 触发来源 | 当前所在透镜 | 落地目标透镜与行为 | 原因与直觉依据 |
|---|---|---|---|
| 新建会话 (`⌘N`) / 点击侧栏对话 | `Agents` | 在 `agents.tabs` 打开/聚焦 `{ kind: "session" }` | 原地完成 |
| 在 `Agents` 中点击对话内文件链接或 `在 IDE 中打开` | `Agents` | 自动绑定 `activeCheckout` → **切换至 `IDE` 透镜** → 在 `ide.tabs` 打开/聚焦该文件 | “查看单行改动”留给会话页内 `变更` 视图；“真正进代码树编辑”瞬间穿透至 IDE |
| 在 `IDE` 中点击右侧 Co-Pilot 顶部 `在完整会话中打开` | `IDE` | **切换至 `Agents` 透镜** → 聚焦该会话 Tab | 需要长篇审批、查看子任务 DAG 时进入大画布 |
| 打开设置 (`⌘,`) | `Agents` 或 `IDE` | **留在当前透镜原地打开 `{ kind: "settings" }` Tab**（单例跨透镜仅保留当前可见一个或切换时跟随迁移） | 修改主题、字体、快捷键、模型不应强行打断当前工作模式 |
| 触发 `⌘\ ` 伴随分屏 | 任一透镜 | 在当前透镜主区右侧拆出伴随面板，可跨类型配对（如左 `Session` + 右 `Diff Review`） | 无需切换透镜即可实现左右对照 |

---

## 4. Preview Tab（预览标签）精确规则

1. **适用范围严格限定**：**仅限 `IDE` 透镜下的 `{ kind: "file" | "diff" }` Tab**。Agents 透镜下的会话（`session`）、任务台（`home`）、设置（`settings`）**永远不是预览 Tab**（会话承载用户思考与上下文，绝不能在下次点击时被静默顶替掉）。
2. **视觉区分**：预览 Tab 的标题使用**斜体样式**（中文无真斜体时配合 `0.82` 不透明度 + 标题前 `1px` 虚线微标，确保中英文混排清晰可辨）。
3. **唯一槽位复用**：同一时刻 `ide.tabs` 至多存在 **1 个** `preview: true` 的 Tab；在 Explorer、Search 或 SCM 中**单击**新文件时，直接就地替换该预览 Tab，并将旧位置压入该 Tab 的导航历史（所以按 `⌘[` 仍能回到刚才预览的上一个文件！）。
4. **转为永久固定态的 5 个触发条件**：
   - 在 Explorer / Search 中**双击**打开；
   - 在预览编辑器中敲入任何字符（变成 Dirty）；
   - 通过 `⌘K P`（Keep Open）或右键菜单点击“保持打开”；
   - 将该 Tab 固定（Pin）或拖入伴随分屏；
   - 在设置中允许显式关闭 Preview 机制。

---

## 5. 溢出管理与防误触关闭机制

### 5.1 Tab 溢出与“全部标签页 (All Tabs)”模糊检索浮层
当标题行 Tabs 总宽触及 `Title Deck` 可用上限（保留 `≥96px` 拖拽区后）：
1. 横向滚动作用于 `.tabstrip-list`，切换/打开 Tab 时使用即时 `scrollIntoView({ block: "nearest", inline: "nearest" })`（**禁止 `behavior: "smooth"`**，防止连续 `⌃Tab` 切换产生视觉滞后）。
2. 在 `+` 按钮右侧出现 **`全部标签页 (All Tabs ▾)`** 按钮（带数字指示总 Tab 数，如 `▾ 9`）。
3. 点击打开宽 `300px` 浮层：**顶部内置即时过滤框**（自动聚焦，支持拼音首字母/中文标题/文件路径模糊匹配），列表分组展示“当前透镜 Tabs”与“另一透镜活跃 Tabs（标明可一键跨模式跳转）”，并直接显示“运行中 / 待审批 / 未保存”状态徽标与单行关闭按钮。

### 5.2 指针安全延迟重排（Safari-Style Close Reflow）
- 当用户用鼠标连续点击一排 Tab 的关闭按钮 `×` 时，**如果每关一个就立刻收缩重排剩余 Tab 的宽度，下一个 Tab 的 `×` 会瞬间移位导致误点错标签**。
- **Carbon 规范**：鼠标指针留在 `.tabstrip-list` 区域内点击关闭某个 Tab 时，该 Tab 立即从 DOM 移除，其右侧所有 Tab **暂时锁住原有宽度并通过右外边距补位（或锁定容器最小宽）**，使下一个 Tab 顺着固定节拍滑到指针正下方（类似 Chrome / Safari 原生体验）；一旦鼠标移出 Tab 条（`onPointerLeave`），一次性瞬间恢复正常自适应宽度（无平移动画，防抖动）。

---

## 6. Tab 拖放状态机与伴随分屏交互

```mermaid
stateDiagram-v2
  [*] --> Idle
  Idle --> PressPending: "PointerDown on Tab (Left Button)"
  PressPending --> Idle: "PointerUp (< 4px 移动, 触发激活)"
  PressPending --> DraggingReorder: "PointerMove >= 4px 水平移动"
  PressPending --> DraggingSplit: "PointerMove 拖出 Tab 条进入主区右半侧"

  DraggingReorder --> DraggingReorder: "更新 2px 蓝色插入指示线位置 (跳过首页/不可跨越 Pin 边界)"
  DraggingReorder --> CommitReorder: "PointerUp 有效落点"
  DraggingReorder --> Idle: "Esc 取消或无效落点"

  DraggingSplit --> DraggingSplit: "窗口 >=1040px 时主区右侧 45% 显示蓝色落点框"
  DraggingSplit --> CommitCompanionSplit: "PointerUp 落入右侧分屏热区"
  DraggingSplit --> Idle: "Esc 或窗宽 <1040px 回退"

  CommitReorder --> Idle: "Dispatch TAB_MOVE (无重排动画)"
  CommitCompanionSplit --> Idle: "Dispatch SET_COMPANION_SPLIT"
```

**拖拽约束硬规则**：
- **不与窗口拖动冲突**：`.tab` 明确设置 `--wails-draggable: no-drag`，使用原生 Pointer Events（`setPointerCapture`），绝不使用 HTML5 `draggable`（避免 WKWebView 半透明原生鬼影闪烁和拖拽失效）。
- **边界保护**：`home`（首位任务台 Tab）不可被拖拽越过，Pinned Tabs 只能与 Pinned Tabs 相互排序，非 Pinned Tabs 只能在普通区内部排序（维持 Store 不变量 3）。
- **拖拽降级**：窗宽 `<1040px` 时进入主区不再显示伴随分屏热区，避免在窄屏强行劈成两半。

---

## 7. 导航历史栈、右键菜单与完整快捷键矩阵

### 7.1 双层导航历史模型
1. **Per-Tab Navigation Stack（`history: Location[]`, 上限 50）**：
   - 支持跨视图回退：例如在 `Session #12` 中点开 `变更视图` → 点击跳到 `Task Details` → 按 `⌘[` 原路退回 `变更视图` → 再按 `⌘[` 回到 `对话流` 精确滚动锚点。
   - **不可用按钮不隐藏**：`WorkspaceTopbar` 左段的 `←` / `→` 在栈底/栈顶时保持原位、可聚焦（`aria-disabled="true"`）、呈现静音灰态（`is-inert`），避免工具栏按钮跳动。
2. **IDE 跨文件光标历史**：在 `IDE` 透镜内每次触发 `跳到定义 (F12)` 或切换文件行号时自动记录位置；`⌘[` / `⌘]` 既可退回 Tab 内前一个视图，当处于 Tab 历史起点时可按跨文件光标堆栈跳回上一个文件的精确行号（与 VS Code `Ctrl+-` 一致习惯，同时额外保留独立别名）。

### 7.2 右键上下文菜单（Tab & 伴随分屏头）
- **Tab 右键 / `⇧F10`**：
  - `关闭 (⌘W)` · `关闭其他标签页` · `关闭右侧标签页` · `关闭所有未固定标签页`
  - `固定 / 取消固定`（首页 Tab 禁用此项）
  - `在右侧伴随分屏中打开 (⌘\)`（窗宽 `≥1040px` 可用）
  - `重新打开已关闭的标签页 (⇧⌘T)`
  - *(会话 Tab 专属分组)*：`在 IDE 中打开关联工作树` · `重命名会话` · `归档会话`
- **禁止在 Tab 右键菜单中放入“删除会话”**：破坏性磁盘/数据库删除动作留在侧栏行菜单并需二次确认框，防止在标题行密集操作时误删。

### 7.3 Carbon 完整快捷键表（经冲突审计）

| 快捷键（macOS） | 命令 ID | 作用域 / `when` 条件 | 终端内是否透传 | 说明（与现有/竞品对比） |
|---|---|---|---|---|
| **`⌘E`** | `workbench.lens.toggle` | `hasProject` | 透传（或菜单捕获） | **Carbon 确定值**：在 `Agents` 与 `IDE` 透镜间原地秒切（不用冲突的 `⌘.`，也比 `⌥⌘A` 好按） |
| **`⌘K`** / `⇧⌘P` | `workbench.palette.commands` | 全局 | 白名单保留 | 命令面板（命令 · 会话 · 设置项 · 符号） |
| **`⌘P`** | `workbench.palette.quickOpen` | `hasProject` | 白名单保留 | 快速打开文件（`IDE` 直接开预览，在 `Agents` 选完后可切去 IDE 或作为引用） |
| **`⇧⌘F`** | `workbench.view.search` | `hasProject` | 白名单保留 | 聚焦全局代码搜索（自动切入或借用 IDE Search） |
| **`⌘N`** | `session.new` | `hasProject` | 白名单保留 | 聚焦 `Agents Home` Composer 或新建待发会话 |
| **`⌘T`** | `workbench.tab.new` | `hasProject` | 白名单保留 | Agents 模式下新任务 Tab；IDE 模式下新建未命名临时缓冲或开 Quick Open |
| **`⌘W`** | `workbench.tab.close` | 全局（原生菜单拥有） | 白名单保留 | 关闭当前 Tab（若有伴随分屏先关伴随分屏？否，关闭聚焦面板）→ 无可关闭 Tab 时 **隐藏窗口，永不退出** |
| **`⇧⌘T`** | `workbench.tab.reopenClosed` | `hasProject` | 白名单保留 | 恢复当前透镜最近关闭的 Tab（最多 20 步栈） |
| **`⌃Tab`** / **`⌃⇧Tab`** | `workbench.tab.nextRecent` | `hasProject` | 仅主区（终端内保留 `⌃Tab` 选项或 `⌥⌘→`） | MRU 切换器浮层（松开 `⌃` 提交激活，比纯线性盲切快得多） |
| **`⌥⌘←`** / **`⌥⌘→`** | `workbench.tab.previous/next` | `hasProject && !inputFocus` | 透传给 Shell | 按物理位置切换相邻 Tab |
| **`⌘1`–`⌘8` / `⌘9`** | `workbench.tab.goTo.*` | `hasProject` | 透传/可配置 | 直达当前透镜第 1–8 个 / 最后一个 Tab（取代旧版 `⌘1-5` 切 Rail 页，符合浏览器/VS Code 直觉） |
| **`⌘[` / `⌘]`** | `workbench.navigate.back/forward` | `hasProject` | 透传 | Tab 内与代码光标历史后退/前进 |
| **`⌘\`** | `workbench.split.toggleCompanion` | `hasProject && width>=1040` | 透传 | 开启/聚焦或关闭右侧伴随分屏 |
| **`⌘L`** | `composer.quoteSelection` | `hasProject` | 白名单拦截选区 | **杀手键**：在代码、Diff、终端、日志中划选内容立即注入活跃 Agent 会话 |
| **`⌘B` / `⌘I` / `⌃\``** | 面板显隐切换 | 全局 / `inspectorAvailable` | 白名单保留 | 折叠/展开 侧栏 · Inspector/Co-Pilot · 底部终端宿主 |
| **`F6` / `⇧F6`** | `workbench.focus.nextRegion` | `hasProject` | 捕获切换 | 5 大无障碍区域循环焦点：`Title Tabs → Rail → Sidebar → Main (→ Companion) → Inspector → Bottom Panel` |
| **`⌘,`** | `app.settings` | 全局（原生菜单） | 白名单保留 | 打开或聚焦 Settings Tab（欢迎页打开 Sheet） |

### 7.4 重启与崩溃后恢复契约（对齐 Core `AR-09`）
1. **第一帧冷启动（<30ms）**：从 `lcx-workbench:v2:<project>` 读取上次 Tab 标题缓存与布局，立刻画好外壳、Title Deck Tabs 与静音占位骨架（绝不渲染上次的缓存消息体或未保存文件明文）。
2. **Core `OpenWorkspace` 校验**：Core 自动执行 `Reconcile`，将意外断电/强退留下的 `running` 会话修复为 `interrupted/stale_run_recovered`。
3. **有效性与降级**：若某个 Tab 指向的 `sessionId` 已从数据库删除，静默摘除该 Tab；若指向的 `file` 已不在磁盘（如分支切换导致），在 IDE 编辑器中显示明确恢复卡片（`文件在当前工作树不存在 · [关闭标签页] [切换到对应会话 worktree]`），绝不报错崩溃。
