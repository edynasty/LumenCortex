# 模块 1：Application Shell — 设计

> 基线规格：[../LC_DESKTOP_DETAILED_INTERACTION_SPEC.md](../LC_DESKTOP_DETAILED_INTERACTION_SPEC.md) §3–§7、§15、§17–§18；[../LC_DESKTOP_ARCHITECTURE_REVISIONS.md](../LC_DESKTOP_ARCHITECTURE_REVISIONS.md) `AR-02`–`AR-04`；[../LC_DESKTOP_MOTION_SPEC.md](../LC_DESKTOP_MOTION_SPEC.md)。
> 本文是模块 1 **生效中的设计**：按切片记录"现状核对 → Devin 对照 → 设计 → 与基线不同之处"。与基线规格不一致时以本文为准。实现情况见 [IMPLEMENTATION.md](IMPLEMENTATION.md)，验收见 [ACCEPTANCE.md](ACCEPTANCE.md)。

## 0. 范围与切片

| 模块目标（Owner） | 切片 | 状态 |
|---|---|---|
| Tab Manager、Navigation | S0 | 已实现 |
| Activity Bar（按钮、提示、折叠侧栏） | S0 | 已实现；按模式的视图集在 S3 |
| 验收基础设施 | S1 | 进行中 |
| Settings Tab | S2 | 设计完成 |
| Agents / IDE 切换、Sidebar、Panel Host、Workspace Layout | S3 | 待设计 |
| Command Palette（提供者、快速打开）、布局重置、`F6`、Tab 拖动 | S4 | 待设计 |
| 动效和视觉统一（Shell 范围） | S5 | 待设计 |

## 1. S0：Tab、导航、键位（已实现）

### 1.1 现状核对与 Devin 对照

| 项 | LC 改动前 | Devin（官方记录） | 结论 |
|---|---|---|---|
| Tab | 没有；一个 7 种取值的路由，单一主内容区（`CS-01`） | Agent Command Center 有会话 Tab，每个 Tab 有独立的前进 / 后退（`[CL v3.13.4]`）；关闭 Tab 不影响会话（`[CL v3.12.32]`） | 新建 Tab 层；Tab 是视图，不是业务实体 |
| 快捷键 | 两处硬编码监听 + 原生菜单 4 项 | `⌘W` 关闭 Tab（`[CL v3.6.21]`） | 一张键位表、一个监听器、一个命令分发函数 |
| 活动栏 | 36 px 按钮，原生 `title` 提示 | 无官方尺寸数据 | 40 px、Tooltip 基础组件 |

### 1.2 设计（与实现一致）

**数据**：工作台 Store（`frontend/src/workbench/store`）。状态 `{ version: 1, tabs, activeTabId, mru, closed, nextId }`；Tab 为 `{ id, ref: { kind, key }, pinned, history: Position[], cursor }`，`Position = { view?, anchor? }`。八条不变量（首位是固定的首页 Tab；资源不重复；顺序为首页 → 固定 → 其余；活动 Tab 存在；`mru` 是全体 Tab 的排列；历史 1–50 条且游标在范围内；最近关闭 ≤ 20；ID 单调）。按项目保存在 `localStorage` 的 `lcx-workbench:v1:<项目路径>`，上限 256 KB，读取时严格校验，不含消息、文件内容、草稿、凭据。

**资源与路由**：`WorkspaceRoute` 保留，由活动 Tab 派生；设置路由 = 打开或聚焦显示它的 Tab。

| 路由 | 资源 `ref` | 位置 |
|---|---|---|
| `new-task` | `home` | — |
| `thread(id)` / `review(id)` | `session:id` | 视图为空 / `changes` |
| `scm(checkout)` | `page:scm` | 视图 = checkout |
| `context` / `agents` / `plugins` | `page:<名>` | — |

规则：点击另一个对话 → 聚焦它的 Tab 并保持它离开时的视图；对活动 Tab 设置路由 → 在该 Tab 内导航（历史 +1）。

**Tab 条**（主区顶部，高 `--tabstrip-h` 34 px；Tab 高 `--tab-h` 30 px，宽 `--tab-min-w` 96 – `--tab-max-w` 200 px）：

| 状态 | 表现 |
|---|---|
| 非活动 | 透明底、`--fg-3`；悬停 `--state-hover` |
| 活动 | `--state-selected` 底、`--fg`、底部 2 px `--accent` 线；关闭按钮常显 |
| 固定 | 图钉替代关闭按钮；不收缩；标题至多 8 字 |
| 运行中 | 图标位置显示运行指示 |
| 需要注意 | 图标右上角静态圆点（警示 / 危险），状态文字进入可访问名称 |
| 键盘焦点 | 2 px 焦点环 |

交互：点击激活；中键关闭；右键 / `⇧F10` 菜单（关闭、关闭其它、关闭右侧、全部关闭、固定 / 取消固定、重新打开已关闭的标签页）；方向键 / `Home` / `End` 移动并激活；`Delete` 关闭。溢出时横向滚动并出现"全部标签页"菜单。动效：悬停与激活 `--dur-fast`；新 Tab 淡入 `--dur-fast`；关闭无动画。

**关闭语义**：关闭 Tab 不停止、不改变、不删除对话。删除对话 → 其 Tab 被移除且不进入"最近关闭"；归档 → 关闭（可重新打开）；对话已不存在的 Tab 显示"对话不可用"。

**导航**：每 Tab 一条历史；工具栏的后退 / 前进作用于活动 Tab，不可用时保持原位、可聚焦、不响应。

**命令与键位**（`frontend/src/workbench/commands`）：键位行 = `{ key, command, when?, native?, inTerminal? }`。解析：按键 → 规范化和弦 → 匹配（`mod` = ⌘ 或 ⌃）→ `when` 为真 → 终端获得焦点时只保留 `inTerminal` 的行 → 带条件的行优先、后者优先。由原生菜单拥有的键在菜单安装后网页侧不处理。有模态层打开时，除命令面板与设置外的命令都不执行（按键与菜单一致）。

| 键 | 命令 |
|---|---|
| `⌘W` | 关闭 Tab；没有可关闭的 Tab 时隐藏窗口（永不退出） |
| `⇧⌘T` | 重新打开已关闭的 Tab |
| `⌘T`、`⌘N` | 新对话 Tab |
| `⌃Tab` / `⌃⇧Tab` | 按最近使用切换，松开 `⌃` 确认 |
| `⌥⌘→` / `⌥⌘←` | 按位置切换 |
| `⌘1`–`⌘8`、`⌘9` | 第 N 个 / 最后一个 Tab |
| `⌘[` / `⌘]` | 后退 / 前进 |
| `⌘K`、`⇧⌘P` | 命令面板 |
| `⌘B` / `⌘I` / `⌘J`、`` ⌃` `` | 侧栏 / Inspector / 底部面板 |

**活动栏**：按钮 40×40；右侧 Tooltip（与按钮同名时对辅助技术隐藏）；点击当前页面的按钮折叠 / 恢复侧栏。

**切换项目**：有运行时先确认（标题写明数量，默认按钮是取消）。

### 1.3 与基线规格不同之处

| 基线 | 实际设计 | 原因 |
|---|---|---|
| `AR-03` 的状态含 `mode`、`groups`、`preview`、`layouts` | 单组、单模式子集；用到时再加并迁移 | 没有界面使用的状态无法验收 |
| 首位 Tab 叫"首页"，Tab 条有"新建"按钮 | 首位 Tab 叫"新对话"，没有"新建"按钮 | 模块 2 的首页有内容之前，二者做同一件事 |
| 源代码管理属于 IDE 模式、Agent 页并入设置 | 暂为 Agents 模式下的 Tab | IDE 模式（S3）与设置 Tab（S2）之前的过渡 |
| 工具栏含资源标题 | 去掉标题（Tab 上已有），加入后退 / 前进 | 不重复显示 |

## 2. S1：打包应用验收探针

见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)。它不是产品功能，只在带 `uiprobe` 构建标记的探针构建里存在。

## 3. S2：设置作为 Tab

### 3.1 现状核对

| 事实 | 位置 |
|---|---|
| 设置是覆盖全窗口的 Sheet（`Modal`，920×640），左侧 8 项导航 + 右侧面板 | `frontend/src/components/settings/SettingsSheet.tsx` |
| 首次打开后**保持挂载**（关闭时只是隐藏），为的是未保存的 Provider 与扩展编辑不丢 | 同上文件头注释；`frontend/src/app/WorkspaceLayers.tsx` 的 `settings.mounted` |
| 没有打开项目时（欢迎页）也能打开设置：全局 Provider 目录不依赖项目 | `frontend/src/components/settings/SettingsSheet.tsx`（`settingsNoProject` 分支） |
| 打开方式：`⌘,`、原生菜单、活动栏底部按钮、命令面板、错误提示条的恢复动作、各处"打开模型设置" | `frontend/src/app/useWorkspaceCommands.ts` 的 `openSettings(pane)` |
| 视觉测试中有 10 余处以 `dialog[name=Settings]` 断言 | `frontend/visual-tests/app.spec.ts` |

### 3.2 Devin 对照

设置在 Agent Command Center 里作为 Tab 打开；"定制"面板可搜索（`[CL v3.7.16]`）；在 IDE 模式下，设置在当前模式里开 Tab 而不切换模式（`[CL v3.12.32]`）。键盘快捷键页同样是 Tab。

### 3.3 设计

**一个设置视图，两种宿主。**

| 情况 | 宿主 | 说明 |
|---|---|---|
| 已打开项目 | 主区的一个 Tab | 资源 `settings`（唯一），位置的视图 = 当前面板 |
| 没有打开项目 | 现有的 Sheet | 没有项目就没有工作台（Tab 按项目保存），欢迎页上仍需能配置全局 Provider |

两种宿主渲染同一个 `SettingsView` 组件（导航 + 面板），区别只在外层容器与关闭方式。面板内容不重写、不合并：Provider、MCP、技能、插件、权限仍是各自独立的面板与保存语义（规范 `docs/information-architecture.md` §9 "No giant settings page mixing unrelated concepts" 不变）。

**路由与 Tab**

- `WorkspaceRoute` 增加 `{ kind: "settings"; pane: SettingsPane }`；`routeTarget` → `ref { kind: "settings", key: "" }`、位置 `{ view: pane }`；`tabRoute` 反向映射，面板名不合法时回到 `general`。
- `routePage(settings)` = `threads`：设置 Tab 活动时侧栏保持对话列表（设置自己的导航在 Tab 内容里）；活动栏底部的设置按钮在设置 Tab 活动时为选中态，上方页面按钮都不选中（沿用现有 `settingsOpen` 规则）。
- Tab 标题"设置"，图标 `settings`，可关闭、可固定；重启后恢复（含所在面板）。

**打开规则**

| 触发 | 行为 |
|---|---|
| `⌘,`、菜单、活动栏按钮、命令面板"设置" | 已有设置 Tab → 聚焦它，停留在它上次的面板；没有 → 打开并显示"通用" |
| 指定面板的入口（"模型与 Provider"、错误恢复动作、插件页的"设置"） | 聚焦或打开设置 Tab 并导航到该面板（Tab 历史 +1） |
| 设置 Tab 内切换面板 | Tab 历史 +1；`⌘[` / 工具栏后退回到上一个面板 |
| 设置 Tab 活动时再按 `⌘,` | 不变（已在设置） |

**未保存编辑的保留**（与现状等价的保证）

- 设置视图在首次打开后保持挂载：Tab 不活动时隐藏（`hidden`），**关闭设置 Tab 后仍保持挂载**，直到切换项目或退出应用。因此"关掉设置再打开，未保存的 Provider 编辑还在"这一现有行为不变，也不需要新增"放弃修改"确认。
- 切换项目时卸载（现状也是如此：面板内容属于上一个项目）。
- 基线规格 §15.5 的"关闭设置 Tab 时确认放弃"不采用：它依赖各面板上报未保存状态，而现有面板没有这个接口；保持挂载以更小的改动给出了同样不丢数据的结果。

**布局**（Tab 宿主）

```text
┌ 主区 ─────────────────────────────────────────────────────────┐
│ Tab 条：[新对话][对话 A][设置 ×]                                │
├──────────┬────────────────────────────────────────────────────┤
│ 设置导航  │ 面板标题（h2）                                      │
│ 210      │ ─────────────────────────────────────────────────  │
│ 通用      │ 面板内容（可滚动；内容列最大宽 760，左对齐）         │
│ 模型…     │                                                    │
│ …        │                                                    │
│ 快捷键    │                                                    │
│ 关于      │                                                    │
└──────────┴────────────────────────────────────────────────────┘
```

| 元素 | 规格 |
|---|---|
| 容器 | 填满主区内容；`role="region"`，`aria-label` = "设置"。不是对话框：没有遮罩、不陷焦点、`Esc` 不关闭 |
| 导航 | 宽 210（沿用 `.settings-nav`）；窗口容器宽 ≤ 760 时收为 64 的图标列（沿用现有容器查询）；`aria-current="page"` 标当前项；`↑` `↓` 在项间移动 |
| 面板标题 | 高 56；Tab 宿主里**没有关闭按钮**（关闭靠 Tab）；Sheet 宿主保留关闭按钮 |
| 面板内容 | 沿用 `.settings-scroll` 的内边距；内容列最大宽 760 |
| 表面材质 | Tab 宿主用主区自身的材质（不再叠一层 `--surface-content-solid`）；导航用 `--surface-sunken` 并带右侧分隔线 |
| 动效 | 切换面板：内容 `fade-in` `--dur-fast`；无位移 |
| 响应式 | 1440 / 1180 / 820：导航 210；560：图标列。任何宽度下面板内容不出现横向滚动条 |

**新增面板：键盘快捷键（只读）**

- 导航项"快捷键"，位于"关于"之前，图标 `keyboard`。
- 内容：按类别分组的表格（标签页、导航、视图、应用），两列：命令名、按键（`chordLabel`，多个键用顿号分隔）。数据来自 `DEFAULT_KEYBINDINGS`，不另写一份。
- 每个命令需要一个中英文标题：新增文案键，按命令 ID 映射（`frontend/src/app/command-titles.ts`），并由测试保证每个有默认键位的命令都有标题。
- 面板顶部一句说明："快捷键目前不能修改。"（可编辑在 P7。）
- 没有项目时也可查看。

**不做**：设置搜索（模块 2 之后与设置项注册表一起做）；合并 Agent 页到设置（等 S3 调整活动栏视图集时一并处理）。

### 3.4 Core 接口、事件、数据、持久化

不需要新的 Core 或适配层接口。持久化只有工作台状态里多一个 `settings` Tab 及其面板位置（沿用既有键与校验；`knownRef` 接纳 `settings`）。

### 3.5 需要修订的规范与测试

- `docs/interaction-spec.md` §14：加入"设置是一个标签页；没有项目时是 Sheet"。
- 视觉测试中以 `dialog[name=Settings]` 断言且处于已打开项目状态的用例，改为 `region[name=Settings]`；欢迎页上的用例不变。
- `frontend/src/app/useKeybindings.ts` 的模态判定不受影响：设置 Tab 不是模态层，`⌘W` 在其上关闭的就是设置 Tab。

## 4. 修订记录

| 日期 | 内容 |
|---|---|
| 2026-11-24 | 建立本文；S0 按实现回填；S2 设计 |
