# Devin Desktop 与 AppKit 标题栏实测（2026-11-24）

本文记录本轮在本机对 Devin Desktop 与 macOS 标题栏几何做的**只读测量**。设计裁决（[../DESIGN_DECISIONS.md](../DESIGN_DECISIONS.md)）引用的"实测"数字都来自这里。

## 1. 方法与边界

| 项 | 内容 |
|---|---|
| 环境 | macOS 27.0.1（26A434），Devin.app 3.14.30833（Electron），窗口 899×1130 pt |
| 权限 | 辅助功能（AX）可用；**屏幕录制不可用**（`CGPreflightScreenCaptureAccess` = false，`screencapture` 失败），所以没有 Devin 截图 |
| 读法 | 用 AX 读取元素的角色、可访问名称、坐标与尺寸；对 Electron 的网页内容，临时把 `AXManualAccessibility` 设为 true 以暴露网页树并读出 DOM class（Tailwind 类名即样式），读完立即恢复为 false |
| 操作 | 只按过 Devin 自己的控件（模式下拉、侧栏开关、设置、后退），每次都恢复原状；没有反编译、没有读取应用私有文件 |
| 工具 | [tools/](tools/)：`axdump`（元素树与坐标）、`fullattr`（某个纵向范围内的元素与 class）、`axpress`（按名称按一次控件）、`axoff`（恢复辅助功能开关）、`menudump`（菜单项与快捷键，只读）、`tbexp`（AppKit 标题栏几何实验） |
| 未测 | 动效时长与曲线、悬停与按下的实际颜色、拖动 Tab 的视觉——这些需要录屏或逐帧截图，本环境做不到，**标为未验证**，设计里不当事实使用 |
| 隐私 | Devin 窗口里有 Owner 的会话标题；本文只记几何与样式，不记内容 |

坐标为窗口坐标（左上角为原点），单位 pt。

## 2. Devin Desktop

### 2.1 标题行（Agents 视图）

| 元素 | 实测 | 样式（class 摘录） |
|---|---|---|
| 标题行 | 高 40；控件统一 28 高、y=6 | — |
| 交通灯 | 关闭 [13,12 16×16]、最小化 [36,12]、全屏 [59,12]；中心 y=20 | 原生 |
| 侧栏开关 | [82,6 28×28] | — |
| 模式选择 | 下拉按钮"Agents" [111,6 84×28]；菜单两项"Agents view / IDE view"，各 172×30 | — |
| 后退 / 前进 | 侧栏收起：[196,6] / [225,6]；侧栏展开：[251,6] / [280,6]，各 28×28 | — |
| Tab 区 | 侧栏收起从 x=256 起；**侧栏展开从 x=311 起 = 侧栏右缘**；Tab 区容器 `min-w-0 flex-1` | 列表 `flex overflow-x-auto gap-1`，溢出两端用 `mask-image` 渐隐 |
| Tab | 28 高，标题最多 120 宽，整 Tab 约 153 宽 | `h-[28px] rounded-[6px] text-13 leading-[18px] pl-[3px] pr-[6px] gap-1.5`；非活动 `text-text-secondary`；悬停 `bg-tint-secondary`；活动 `text-text-primary bg-tint-secondary`（与悬停同一层底色）；高对比度下加边框 |
| Tab 关闭 | 在 Tab **左端** [x+3, 9, 22×22]，默认 `opacity-0`，悬停或键盘聚焦时出现 | `size-[22px] rounded-[4px]`，图标 16 |
| 新建 Tab | 28×28，紧跟 Tab 列表 | `size-7 rounded-[6px]`，图标 18，`-webkit-app-region: no-drag`，容器窄于 13rem 时隐藏 |
| 设置 | 作为标题行里的一个 Tab 打开（"App settings"），内容区顶部有面包屑 | — |

### 2.2 窗口分层

| 元素 | 实测 | 样式 |
|---|---|---|
| 底色层 | 整窗，承载标题行与活动栏 | `bg-[rgb(var(--layout-ground)/0.4)]`（半透明），`pt-0 pr-1.5 pb-1.5`（右、下 6px） |
| 主内容框 | [52,40 841×1084] | `rounded-xl`（12px）、细边框、`bg-bg-page`、`shadow-shadow-L1` |
| 活动栏 | [0,40 52×1084]；按钮 36×36、x=8，纵向间距 38（44、82、120、158）；底部帮助、自定义、设置、头像 32×32 | 按钮 `size-9 rounded-[10px]`，图标 18 |
| 侧栏（展开） | [53,41 257×1082]；会话行 230×44，左右各 8 内缩 | — |

### 2.3 内容控件

| 元素 | 实测 | 样式 |
|---|---|---|
| 输入框（Composer） | [117,1001 712×108] | `rounded-[20px] p-3` |
| 输入框内选择器 | 28 高（如"Session folder" 118×28） | `rounded-full`，图标 14 |
| 发送 | 28×28 | — |
| 内容区图标按钮 | 24×24 | `size-6 rounded-[6px]`，图标 16 |
| 文字按钮 | 28 高 | `rounded-[6px] px-[10px] h-[28px] text-13` |

### 2.4 IDE 视图

- 根元素是 VS Code 工作台（`monaco-workbench`）：文件 Tab 在编辑器组里（`editor-tabs-multiple`），底部状态栏 22 高，Agent 在右侧辅助栏。
- 标题行保留，模式下拉显示"IDE"（[111,6 84×28]）。

### 2.5 菜单栏快捷键（只读）

| 菜单项 | 键 |
|---|---|
| File > New Session | ⌘N |
| File > New Agent Window | ⇧⌘N |
| File > New IDE Window | 无 |
| View > Command Palette | ⌘K |
| View > Toggle Sidebar | ⌘B |
| View > Toggle Terminal | ⌃\` |
| View > Notifications | ⌥N |
| View > Search Sessions | ⇧⌘A |
| View > Full Screen | ⌃⌘F |

**没有切换 Agents / IDE 视图的快捷键。**

## 3. AppKit 标题栏几何（本机，`tools/tbexp.swift`）

用不同标题栏配置各建一个窗口，读关闭按钮的位置：

| 配置 | 标题栏高 | 关闭按钮 | 交通灯中心 y | 最右按钮右缘 |
|---|---|---|---|---|
| 隐藏标题栏，无工具栏（Wails `TitleBarHidden`） | 32 | x 9、top 9、14×14 | 16 | 69 |
| 隐藏标题栏 + 统一工具栏（Wails `TitleBarHiddenInset`，LC 现状） | — | x 19、top 19 | 26 | 79 |
| 统一紧凑工具栏（`NSWindowToolbarStyleUnifiedCompact`） | 40 | x 12、top 13 | **20** | **72** |
| 展开式工具栏 | — | x 9、top 9 | 16 | 69 |

结论：28px 控件与交通灯同中心，只有行高 32、40、52 三种。LC 现在的 52 来自统一工具栏；Devin 的 40 与统一紧凑工具栏一致；42、46 都对不齐。Wails v2.16 的 `mac.TitleBar` 没有工具栏样式选项，需要自己在窗口出现前设置。
