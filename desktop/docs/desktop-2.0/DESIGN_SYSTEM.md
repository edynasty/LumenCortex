# Desktop 2.0 设计系统

> 2.0 的设计系统规则。**数值的唯一来源是 [`frontend/src/styles/tokens.css`](../../frontend/src/styles/tokens.css)**；本文写规则、用途和取舍，引用 token 名而不重复抄写全部数值。与本文冲突时以 token 文件为准，并修正本文。
> 1.x 的 [`docs/design-system.md`](../design-system.md) 记录的是 1.x 数值，其中圆角表与代码不一致的问题登记为 `CARBON-F02`（见 [CARBON_INTEGRATION_RECORD.md](CARBON_INTEGRATION_RECORD.md)），由 Carbon 修复。
> 决策依据见 [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md)（RC-CHG-01/02、LC-D01…D09）与实测记录 [research/DEVIN_AX_MEASUREMENTS.md](research/DEVIN_AX_MEASUREMENTS.md)。

## 1. 方向

成熟的原生桌面开发工具，不是网页后台。圆润感来自**比例、层次与节奏**，不来自放大圆角：

- 窗口分两层：**底色层**（标题行、活动栏、侧栏直接坐在上面，没有自己的底色）和**内容框**（主内容、Inspector、底部面板，各是一张带细边和一级阴影的圆角框）。
- 一行一个基线：标题行内所有控件同高（28px），与交通灯同中心。
- 圆角随控件高度与层级变化，不是所有东西一个圆角。
- 颜色只用于语义和焦点；状态同时用形状或文字表达。
- 不做：装饰性玻璃、无意义的渐变、到处是卡片和描边、超大字号、为了"高级感"牺牲信息密度。

## 2. 材质层级（由后到前）

| 层 | token | 用途 |
|---|---|---|
| 底色 | `--bg-window`、`--bg-ground` | 窗口底色；标题行、活动栏、侧栏没有自己的填充 |
| 内容框 | `--surface-content`（`--surface-content-solid` 为不透明版本） | 主内容、Inspector、底部面板；`--shadow-pane`（含 0.5px 描边） |
| 卡片 | `--surface-card` | 内容里的块：任务、审批、检查结果；`--shadow-card` 只是一圈 0.5px 线 |
| 控件 | `--surface-control` | 次级按钮、输入框底 |
| 浮层 | `--surface-float` | 菜单、弹出层、命令面板；`--shadow-float`；只有浮层使用模糊（`--blur-float`） |
| 不透明浮层 | `--surface-float-solid` | 抽屉、Toast：它们盖在遮罩上或只存在几秒，不做模糊 |

高对比度（系统"增加对比度"）下所有半透明表面改为不透明，`--line` 改为 `--line-strong`，`--fg-4` 提到 `--fg-3`。

## 3. 颜色

| 组 | token | 规则 |
|---|---|---|
| 文字 | `--fg`、`--fg-2`、`--fg-3`、`--fg-4` | `--fg-3` 是最浅的可读文字（在内容、卡片悬停、控件、选中、浮层上 ≥4.5:1）；`--fg-4` 只给非文字（图标、分隔、圆点，≥3:1） |
| 线 | `--line`、`--line-strong`、`--edge-highlight` | 分隔用 `--line`；需要看清的边界（活动 Tab、高对比度）用 `--line-strong` |
| 状态叠层 | `--state-hover`、`--state-pressed`、`--state-selected`、`--state-selected-strong` | 叠在任意表面上；不用来表达语义 |
| 强调 | `--accent` 系列 | 主按钮、选中标记、焦点；同一视野里只有一个强调主体 |
| 语义 | `--ok`、`--warn`、`--bad`、`--info` 及 `-soft`、`-line` | 成功 / 需要注意 / 失败 / 信息；**永远同时配图标或文字** |
| 数据系列 | `--c1`…`--c6` | 图表、Git 分支线；不得用于状态 |
| 代码 | `--syntax-*`、`--diff-*` | 代码与差异 |

Agent 状态的颜色映射（不新增色相）：运行中 = `--accent` + 运行标记；等待审批 = `--warn` + 手形图标；阻塞 = `--warn` + 暂停图标；失败 = `--bad` + 叉形图标；完成 = `--ok` + 勾；写入租约（WriteLease，P5）= `--info` + 锁形图标与持有者文字。

主题：`html[data-theme]` 由应用设置决定，不直接跟随 `prefers-color-scheme`；暗色与浅色使用同一组 token 名。

## 4. 圆角

规则：**控件圆角约为高度的 0.2–0.3，容器按层级**。五级加胶囊：

| token | 值 | 用于 |
|---|---|---|
| `--r-xs` | 4 | 复选框、行内标记、22px 的 Tab 关闭按钮 |
| `--r-sm` | 6 | ≤24px 的按钮、菜单行 |
| `--r-md` | 8 | 28–36px 的控件：Tab、标题行按钮、活动栏按钮、输入框、列表行 |
| `--r-lg` | 12 | 卡片、浮层、内容框 |
| `--r-xl` | 16 | 输入区（Composer）、Sheet、对话框 |
| `--r-pill` | 999 | 状态胶囊、徽标、计量条 |

语义别名（组件应优先用它们）：`--r-card` = `--r-lg`，`--r-float` = `--r-lg`（菜单、弹出层、Toast），`--r-pane` = `--r-lg`（内容框），`--r-sheet` = `--r-xl`，`--r-inset` = `--r-sm`（卡片或控件内部的行、分段）。

嵌套：内圆角 = 外圆角 − 内边距，不足 4 取 4。例：28px Tab（8）里 22px 的关闭按钮离边 3px，取 4。

守护：`src/test/architecture.test.ts`"rounds corners only with radius tokens"——CSS 里的 `border-radius` 只允许圆角 token、`0`、`50%`（圆点）、`inherit` 与 ≤2px 的细线标记。

## 5. 尺寸与间距

**间距**：4px 网格，`--sp-1`(4) `--sp-2`(8) `--sp-3`(12) `--sp-4`(16) `--sp-5`(20) `--sp-6`(24) `--sp-8`(32)。

**控件高度**：

| token | 值 | 用于 |
|---|---|---|
| `--ctl-xs` | 22 | Tab 关闭按钮、行内小按钮 |
| `--ctl-sm` | 26 | 内容区紧凑按钮（`--ctl-icon`） |
| `--ctl-title` | 28 | **标题行内所有控件**：Tab、模式开关、导航、操作按钮 |
| `--ctl-md` | 30 | 输入框、选择框（`--ctl-field`）、内容区图标按钮（`--ctl-icon-lg`） |
| `--ctl-rail` | 36 | 活动栏按钮（图标 18px） |

**窗口几何**：

| token | 值 | 说明 |
|---|---|---|
| `--toolbar-h` | 40 | 标题行。macOS 用紧凑统一工具栏，交通灯中心 y=20（`titlebar_darwin.go`）；32 / 40 / 52 是仅有的三个对齐高度 |
| `--drag-reserve` | 96（<880 宽为 48） | 标题行永远保留的可拖动空白；Tab 列表先滚动 |
| `--page-bar-h` | 36 | 会话页顶栏 |
| `--rail-w` | 52 | 活动栏 |
| `--pane-gap` | 6 | 内容框距窗口右、下边缘与彼此的间距 |
| `--sidebar-w` / `--inspector-w` | 264 / 320 | 默认宽度，用户可拖动（`lib/layout-preference.ts` 有上下限） |
| `--tab-h` / `--tab-min-w` / `--tab-max-w` | 28 / 96 / 200 | 标题行 Tab；活动 Tab 最小 104 |
| `--reading-w` | 760 | 对话阅读宽度 |

macOS 交通灯占 x 12–72，标题行第一个控件从 80 开始（`html[data-chrome="mac-inset"]`）。

## 6. 组件状态

所有交互控件都有下列状态；表里写的是表达方式，颜色只是其中一层。

| 状态 | 表达 |
|---|---|
| 默认 | 透明底（标题行、活动栏、侧栏控件）或 `--surface-control` |
| 悬停 | `--state-hover` 叠层，文字提一级 |
| 按下 | `--state-pressed` 叠层 |
| 选中 / 当前 | `--state-selected` + 强调色文字；活动栏另有左缘 3px 标记；列表行加中等字重。**菜单例外**：菜单的悬停与键盘焦点已经用了一块底色，选中项（`menuitemradio` / `menuitemcheckbox` 的 `aria-checked="true"`）改为行尾强调色对勾，不加底色，否则指针停在另一项上时两行看起来一样（`M3-L07`） |
| 焦点（键盘） | 2px `--focus-ring` 外框，`outline-offset` 与圆角协调；不对鼠标点击显示 |
| 禁用 | 文字 `--fg-4`，无悬停；仍可聚焦并朗读原因时用 `aria-disabled` |
| 加载 | 原位占位或行内进度；不整页白屏 |
| 空 | 一句说明 + 一个下一步动作 |
| 错误 | `--bad` 图标 + 文字原因 + 可执行的恢复动作 |
| 离线（Core 断开） | 中性条带"已离线"+ 重连状态；内容冻结为只读，不清空 |
| 权限不足 | 锁形图标 + 缺少的权限名 + 去处（信任工作区、设置） |

**标题行 Tab**（`workbench/tabs/tabs.css`）：

| 状态 | 表达 |
|---|---|
| 非活动 | 透明底，`--fg-3`，图标 14px |
| 悬停 | `--state-hover`，`--fg-2`；关闭按钮出现 |
| 按下 | `--state-pressed` |
| 活动 | `--surface-content-solid`（与下方内容框同一材质）+ 0.5px `--line-strong` 内描边 + `--shadow-control`，`--fg`，中等字重；悬停不改变它（悬停与活动永不相同） |
| 关闭按钮 | 22px、`--r-xs`，离 Tab 右缘 3px（与上下各 3px 同心）；活动、悬停、键盘聚焦时显示 |
| 钉住 | 不收缩，图钉 12px 取代关闭按钮，标题截断到 8 个字符（`TabStrip.tsx` `PINNED_TITLE_CHARS`） |
| 需要注意 | 图标右上 8px 圆点（`--warn` / `--bad`），Tab 的可访问名称同时包含状态文字 |
| 未保存 | 关闭按钮的位置显示 7px 中性圆点（`--fg-2`，`.draft-mark`），悬停或键盘聚焦时变回关闭按钮；钉住的 Tab 用它取代图钉。可访问名称与提示都带"未保存的修改"。不用 `--warn`：未保存不是"需要注意"，两种圆点的颜色和位置都不同（目前只有设置 Tab 会出现；IDE 编辑器 Tab 同此） |
| 溢出 | 列表横向滚动，被截断的一端 24px 渐隐（`--tab-fade`）；出现"所有 Tab"按钮。活动 Tab 总是完整显示，图标与关闭按钮不落在渐隐里（`reveal.ts`，LC-D11） |
| 高对比度 | 活动描边改 1px `--line-strong`，非活动文字提到 `--fg-2` |
| 键盘 | `←/→/Home/End` 移动并激活，`Delete` 关闭，`Shift+F10` 菜单 |

## 7. 字体

| token | 值 | 用于 |
|---|---|---|
| `--text-3xs` / `--text-2xs` / `--text-xs` | 10 / 11 / 12 | 元数据、徽标、状态栏 |
| `--text-sm` | 13 | **界面正文默认**：Tab、列表、按钮、设置 |
| `--text-md` | 14 | 对话正文 |
| `--text-lg` / `--text-xl` | 16 / 20 | 分区标题 / 页面标题 |
| `--text-display` | 24 | 仅欢迎页的产品名一处 |
| `--mono-size` | 12 | 代码、终端、路径 |

字族：`--font-ui`（SF Pro Text + 苹方）、`--font-display`、`--font-mono`（SF Mono）。字重只有常规、`--weight-medium` 500、`--weight-semibold` 600。数字列用 `font-variant-numeric: tabular-nums`。

## 8. 图标

- 来源：`lucide-react`，统一笔画 `ICON_STROKE = 1.75`（`components/primitives/icons.ts`），只通过 `Icon` 组件使用；不用 Emoji 或 Unicode 字符代替图标。
- 尺寸：标题行与内容区按钮 16；活动栏 18；Tab 与列表行 14；行内标记与关闭按钮 12。
- 状态图标与语义色成对出现（§3）；纯装饰图标 `aria-hidden`。

## 9. 密度

| 区域 | 密度 | 行高 |
|---|---|---|
| Agents 对话 | 宽松（阅读） | 对话 `--leading-read` 1.62，阅读宽度 760 |
| 侧栏列表、All Sessions List | 标准 | 会话行两行约 44px |
| IDE（资源管理器、搜索结果、源代码管理） | 紧凑（VS Code 节奏） | 单行 22–24px，`--text-sm` |
| 设置 | 标准 | 每项一行标签 + 说明 |

## 10. 焦点与可访问性

- 焦点环：2px `--focus-ring`；只对键盘焦点显示（`:focus-visible`）。
- 对比度：正文 ≥4.5:1，非文字 ≥3:1；`app.spec.ts` 的对比度测试在两个主题下检查关键文字。
- 状态不只靠颜色：图标 / 形状 / 文字至少其一。
- 动效遵守系统"减少动态效果"（§11）。

## 11. 动效 token

| token | 值 | 用途 |
|---|---|---|
| `--dur-instant` | 80ms | 按下、开关 |
| `--dur-fast` | 120ms | 悬停、焦点、状态色 |
| `--dur-base` | 160ms | 行选中、弹出层、对话框、Toast、内容出现 |
| `--dur-panel` | 200ms | 侧栏、Inspector、抽屉 |
| `--dur-page` | 220ms | 工作区主内容；产品里最长的过渡 |
| `--ease-standard` | `cubic-bezier(0.2, 0, 0, 1)` | 状态变化 |
| `--ease-out` | `cubic-bezier(0.16, 1, 0.3, 1)` | 进入、展开 |
| `--ease-in` | `cubic-bezier(0.4, 0, 1, 1)` | 退出 |

"减少动态效果"时（`tokens.css` 末尾）：过渡时长一律为 0、动画只播 1ms 一次，终态保留、状态不跳过；时长 token 仍为 1ms，只用于让"淡出后隐藏"这类延迟保持先后顺序。过渡不用 1ms 的原因：`transition: all` 的元素会在每个属性上多出一帧过渡，`visibility` 也不例外，同一帧内显示并聚焦的视图（切换工作区）在 `focus()` 时仍是隐藏的，键盘会落到 `<body>`。每个交互的触发、起止状态、属性与可中断性见 [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md)。

## 12. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-11-24 | 建立 2.0 设计系统：五级圆角、40px 标题行与 28px 控件基线、拖动保留区、两层窗口、Tab 状态表、活动栏 36px、圆角守护测试 |
| 2026-11-25 | 钉住 Tab 的标题长度以代码为准（8 个字符，`R3-IR-O6`）；溢出时活动 Tab 完整显示、不落在渐隐里（`LC-D11`）；"减少动态效果"下过渡时长改为 0（§11） |
