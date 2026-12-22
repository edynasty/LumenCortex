# Devin Desktop 视觉与动效调查

> 来源代号见 [DEVIN_PRODUCT_RESEARCH.md](DEVIN_PRODUCT_RESEARCH.md) §2。调查方式与 BLOCKED 原因见 [DEVIN_INTERACTION_AUDIT.md](DEVIN_INTERACTION_AUDIT.md) §1。

## 1. 可验证范围

| 维度 | 本轮能确认的 | 不能确认的 |
|---|---|---|
| 布局与比例 | Agents 视图在 1920×983 下的区域结构与近似尺寸（`[OBS-1]`） | IDE 视图；其它窗口宽度 |
| 颜色 | 该窗口当前主题下若干表面的像素色值（`[OBS-1]`） | 这是否为默认主题（Agent Window "follow your Devin Desktop theme" `[CL v3.11.212]`，取样值取决于 Owner 当前的主题设置） |
| 字体 | 官方称 Agent Window 默认 Inter `[CL v3.6.21]`，可在 Appearance 里改界面与代码字体 `[CL v3.11.212]` | 字号、行高、字重 |
| 图标 | 线性图标，粗细一致（`[OBS-1]`）；"web-app icon set at web-app sizing" `[CL v3.6.21]` | 图标库名称、尺寸 |
| 动效 | 运行中指示的循环动画存在（`[OBS-2]`）；若干定性的官方记录 | **所有时长、缓动、位移量** |

**没有任何 Devin 的动效数值可供引用。** 原设计 §4.1 的参数表已经自述为"LC 的建议设计值"，这一定位是准确的；它们需要对照的不是 Devin，而是 LC 仓库里已经生效的动效规范（见 §5 与 [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md)）。

## 2. 视觉结构观察（`[OBS-1]`）

### 2.1 层级与表面

| 表面 | 取样色（当前主题） | 观察 |
|---|---|---|
| 标题行、左侧图标栏 | `#212627` | 二者同色，形成一个 "L" 形外框 |
| Sessions 侧栏、主内容区 | `#141414` | 二者同色，仅以细线分隔；比外框更深 |
| 选中的侧栏行 | `#232323` | 与背景的明度差很小，靠形状（圆角底色）而不是颜色强调 |
| 图标栏选中项底色 | `#303436` | 圆角方形底色 |
| Composer 容器 | `#242424` | 圆角容器，比背景略亮，有细边 |
| 用户消息气泡 | `#393939` | 右对齐；是 Transcript 里唯一有底色的块 |

要点：

1. **整个界面是中性灰**，除头像外没有彩色强调。状态靠文字（"Working"、"Analyzing"）与小图形表达，不靠色块。
2. **只有两级底色**（外框 / 内容），层级靠明度的小幅差异与留白建立，没有卡片阴影、没有玻璃质感。
3. **Transcript 是定宽居中列**（约 666 px），窗口再宽也不拉伸；Composer 同宽居中。这让阅读宽度稳定，也意味着在 1920 宽度下两侧各有约 400 px 的空白。
4. **Agent 的输出不是气泡**：只有用户消息有底色，Agent 的文字、思考、工具调用都是无框的行。工具调用以单行 "Ran …" 呈现，超长截断，成组折叠在 "Working for 12m 34s" 之下。
5. **持久性界面元素很少**：没有状态栏、没有常驻的右侧面板、Session 头部只有一行。

### 2.2 信息密度

| 元素 | 量取（约） | 说明 |
|---|---|---|
| 标题行 | 40 px | 同时承担标题栏、导航、Tab |
| 侧栏行 | 行距 45 px，两行文字 | 标题 + 状态 / 时间 |
| 图标栏按钮 | 间距 38 px | — |
| Transcript 工具行 | 行距约 26 px | 单行、弱化色 |

### 2.3 官方记录的视觉变更

| 变更 | 证据 |
|---|---|
| Agent Window 默认 Inter 字体、Web App 图标集、圆角胶囊 Session Tab（带状态 / PR 图标） | `[CL v3.6.21]` |
| 标题栏左对齐；文件 Tab 的未保存标记；Quick Open 中 PR 图标对齐 | `[CL v3.7.16]` |
| 聊天中的 Diff 与行数使用 Devin 自己的 Diff 颜色，而不是编辑器主题的 Diff 颜色 | `[CL v3.13.4]` |
| 设置页与 MCP 市场页内容在宽面板上保持居中 | `[CL v3.1.7]` |
| ACC 内命令面板重新设计 | `[CL v3.5.17]` |
| ACC 默认隐藏状态栏 | `[CL v3.5.17]` |

## 3. 动效：能确认的全部内容

### 3.1 官方定性记录

| 记录 | 证据 | 说明 |
|---|---|---|
| Agent / Editor 模式切换平滑化，辅助窗口不再关闭再恢复 | `[CL v3.1.7]` | 目标是"不销毁再重建"，不是加动画 |
| 原地转换编辑器窗口，无重载 | `[CL v3.8.20]` | 同上 |
| 去除 `Cmd+P` 开合时的闪烁 | `[CL v3.7.16]` | 修的是闪烁，不是时长 |
| 短暂的远程连接中断不再闪出 "disconnected" 横幅 | `[CL v3.5.17]` | 对瞬时状态做去抖 |
| "cheaper loading spinners" | `[CL v3.10.23]` | 加载动画的成本被当作性能问题处理 |
| 长 Session 流式输出时保持响应，长 Transcript 滚动更平滑 | `[CL v3.11.212]` | 流式渲染性能 |
| 已登出的 Session Tab 显示登录提示而不是无尽的转圈 | `[CL v3.6.21]` | 不允许没有终点的加载动画 |

**[INF]** 这些记录的共同点是：Devin 团队花在动效上的工作主要是**消除不连续**（闪烁、重建、无尽转圈、瞬时横幅），而不是增加动画。这支持原设计 §4 的"连续性""克制""状态明确"三条原则，也说明"Devin 的动效更好"很可能来自少而稳，而不是来自某组特别的参数。这是推断，未经 GUI 逐帧验证。

### 3.2 运行中指示（`[OBS-2]`）

| 项 | 结果 |
|---|---|
| 位置 | Session Tab 标题左侧；侧栏中对应的 Session 行标题左侧 |
| 行为 | 两处在采样的 2.3 秒内每一帧都在变化，且变化幅度同步起伏 |
| 对照 | 模式选择器、Composer 的环形指示、停止按钮在 14 帧内像素完全一致 |
| 尺寸 | 变化局限在约 16 px 见方的图形内 |
| 文字配合 | 侧栏行同时有文字 "Working"；Transcript 末尾有文字 "Analyzing" |

可以确定：运行状态同时由**一个小的循环图形**与**文字**表达；除此之外，界面在 Agent 运行期间是静止的。这与 LC 现行规范一致——`docs/motion-design.md` §4 只允许 `.lumen-indicator` 这一个运行图形，且必须紧邻文字标签。

### 3.3 BLOCKED 的动效项

模式切换、Tab 打开 / 关闭 / 拖动、侧栏展开 / 折叠、下拉菜单、模态框、Toast、Tooltip 延迟、分屏、Diff 更新、减少动态效果下的降级。解除条件见交互调查 §5 的 R1、R3、R5、R13、R14。

## 4. 与 LC 现状的对照

LC 一侧的依据：现行 Token（`frontend/src/styles/tokens.css:17-91`、`:99-131`）与一张**历史**截图 `docs/reports/lumen-glass-integration/thread-inspector-1440-dark-en.png`（2026-10-18 的报告产物，使用演示数据；此后导航栏、终端等已有改动，**只用于说明视觉语言，不代表当前界面的逐项事实**）。

| 维度 | Devin（`[OBS-1]`，当前主题） | LC（Token 与历史截图） | 评注 |
|---|---|---|---|
| 色调 | 中性灰，无色相 | 蓝调深色：`--bg-window: #0b111c`，选中态 `rgba(84,150,255,0.16)` | 差异在品牌取向，不是质量问题。`docs/design-system.md` §1 要求 "neutral, calm, low-decoration"，蓝调玻璃是否仍符合"neutral"由 Owner 判断 |
| 表面层级 | 2 级底色 + 细线 | 玻璃面板（`--surface-content` 半透明）+ 16 px 圆角 Sheet + 面板间 8 px 间隙 | LC 的层次更多、装饰更强 |
| 常驻界面元素 | 很少：一行标题区、一行 Session 头 | 较多：标题区 + 标题下的状态 Chip 行 + 计划卡片 + 右侧 Inspector 常开 + 侧栏底部运行状态 | LC 的信息更全，同屏竞争注意力的元素也更多 |
| 阅读列 | 约 666 px 定宽居中 | `--reading-w: 760px`（`tokens.css:72`） | 同一思路 |
| Agent 输出 | 无框的行；工具调用单行、成组折叠 | 工具活动折叠行 + 通知块 + 计划卡片 | LC 有 Devin 没有的结构化信息（计划、完成阻塞、检查），这是 Cognitive Runtime 的可见部分，应保留 |
| 状态表达 | 小图形 + 文字 | 状态点 + 彩色状态文字（琥珀 / 红 / 蓝）+ 分组标题 | LC 的状态可见性更强，符合"不仅靠颜色"（每个状态都有文字） |
| 运行指示 | 一个循环图形 + 文字 | `.lumen-indicator`，周期 2.4 s（`frontend/src/styles/base.css:225-226`）+ 文字 | 一致 |
| 字体 | Inter（官方） | 系统字体 + PingFang SC（`tokens.css:17-19`） | LC 的选择更适合中文优先与原生观感 |
| 图标 | 线性图标 | Lucide（线性） | 一致 |

**[INF]** 原设计 §六说要"消除 LC 目前的视觉粗糙感"。本轮没有运行 LC 应用，无法对"粗糙感"作出事实判断。从上表能说的只有：LC 与 Devin 的主要视觉差异是**常驻元素的数量**与**表面装饰的强度**，而不是 Token 体系的缺失——LC 的 Token、断点、减少动态效果、高对比度支持都已存在且由测试约束（`frontend/src/test/architecture.test.ts:47-65`）。因此 2.0 的视觉工作应当是"在现有 Token 上收敛"，不是"重建设计系统"。这一点留给独立 UX 审核验证。

## 5. LC 现行动效规范与原设计的差异（事实对照）

LC 已有完整的动效 Token 与规则。下表左列是原设计 §4.1 / §10.2，右列是仓库现状。

| 原设计 | LC 现状 | 证据 |
|---|---|---|
| Hover 120 ms | `--dur-fast: 120ms` | `tokens.css:77` |
| Button Press 90 ms | `--dur-instant: 80ms` | `tokens.css:76` |
| Tab Active 150 ms | 无 Tab 组件；行选中用 `--dur-fast` | `docs/motion-design.md` §6 |
| Dropdown 140 ms，有 Enter 与 Exit | 弹出层只有进入动画（`pop-in`），关闭立即消失："Menus, popovers, Select … close at once, as native menus do" | `docs/motion-design.md` §3；`frontend/src/styles/base.css:55-56` |
| Sidebar Expand 200 ms `ease-in-out`，以宽度变化为主 | `--dur-panel: 200ms` + `--ease-out`；通过注册的自定义属性 `--sidebar-current` 过渡，拖动时关闭过渡 | `frontend/src/components/app-shell/shell.css:12-19`、`:27-30` |
| Mode Transition 220 ms `ease-in-out` | `--dur-page: 220ms`，"major workspace content" | `tokens.css:80` |
| Modal Enter 180 ms | `sheet-in`，`--dur-base`（160 ms） | `frontend/src/styles/overlays.css:19-20` |
| Toast Enter 200 / Exit 150 ms | 进入 `--dur-base`，退出 `--dur-fast` | `frontend/src/styles/toast.css:37-38`；`frontend/src/components/primitives/usePresence.ts:3-9` |
| `motion-slow` 280 ms | 规范上限 260 ms："No normal product transition should exceed 260 ms"；Token 注释 "nothing in the product transitions longer than --dur-page" | `docs/motion-design.md` §2；`tokens.css:75` |
| 曲线用关键字 `ease-out` / `ease-in` / `ease-in-out` | 三条贝塞尔：`--ease-standard`、`--ease-out`、`--ease-in` | `tokens.css:81-83` |
| "可关闭：支持减少动态效果" | `prefers-reduced-motion` 下所有时长降为 1 ms，循环动画只播一次 | `tokens.css:268-270` |
| "尽量避免 width / height 动画" | 规范同样禁止；但侧栏 / Inspector 的展开**实际上**在动画一个影响布局的长度属性 | `docs/motion-design.md` §1-5；`shell.css:19`、`:99`、`:172` |

最后一行是 LC 现状内部的一处不一致，也是 2.0 加入编辑器与多终端后最可能出性能问题的地方，已列为 `EXP-4`。
