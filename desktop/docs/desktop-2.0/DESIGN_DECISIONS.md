# Desktop 2.0 设计裁决

> 本文是 Desktop 2.0 设计决策的权威记录。它逐项裁决 Carbon 独立评审提出的 26 项修改建议（[reviews/carbon/CARBON_RECOMMENDED_CHANGES.md](reviews/carbon/CARBON_RECOMMENDED_CHANGES.md)）和 Owner 列出的 7 项认知交互方向（Carbon 文档里是 6 项创新，另加工作树系留），并记录主设计师另外提出的决定。
> 裁决人：Desktop 2.0 主设计师 / 实施负责人。只有 Owner 的新决定可以推翻本文；推翻时在 §5 留痕，不改写原条目。
> 基线：Desktop `feat/desktop-2.0-workbench` @ `aa3fb3c`（= Carbon 评审提交，已快进合入；它的父提交 `74b6c44` 是 Carbon 评审时看到的代码），Core `main` @ `b21049c`，Desktop 发布钉住 Core `v0.1.4`（`go.mod` 已核实）。

## 0. 取值与读法

| 取值 | 含义 |
|---|---|
| ACCEPT | 按 Carbon 的方案采用 |
| ACCEPT_WITH_REVISION | 采用方向，但具体做法按本文修改 |
| REJECT | 不采用，理由写明 |
| PROTOTYPE_REQUIRED | 需要可运行原型和截图才能定稿；原型在 [design-lab/](design-lab/) |
| DEFER | 推迟，写明重新考虑的触发条件 |
| CORE_DEPENDENCY_BLOCKED | 设计已定；实现受 Core 能力或发布阻塞，阻塞项单独登记 |
| FINDING_REMEDIATION_REQUIRED | 是客观缺陷，不是设计意见；按"谁发现谁修复"处理，见 [CARBON_INTEGRATION_RECORD.md](CARBON_INTEGRATION_RECORD.md) |

每项包含：Carbon 原始建议 · 当前实现 · 独立判断 · 最终方案 · 理由 · 体验影响 · 技术影响 · 阶段 · 验收。阶段编号沿用 Owner 的六阶段：P1 设计融合，P2 模块 1 收尾，P3 Agents，P4 IDE，P5 Debug 与认知，P6 全局精修。

"实测"表示本轮在本机做过的测量，方法写在 [research/DEVIN_AX_MEASUREMENTS.md](research/DEVIN_AX_MEASUREMENTS.md) 或对应测试里；Carbon 的 Devin 观察受 TCC 权限限制，凡未被本轮实测复核的视觉细节都不当事实使用。

## 1. 总表

| ID | 主题 | 裁决 | 阶段 |
|---|---|---|---|
| RC-KEEP-01 | 纯 Store + 不变量，升级 v2 | ACCEPT_WITH_REVISION | P2 |
| RC-KEEP-02 | Settings 双宿主（Tab / Sheet） | ACCEPT | 已实现 |
| RC-KEEP-03 | 统一键位表、终端白名单、`⌘W` 不退出 | ACCEPT_WITH_REVISION（不加 `⌘E`、`⇧⌘L`） | P2 起逐步 |
| RC-KEEP-04 | PageBar 承载会话控件 | ACCEPT_WITH_REVISION（36px；子视图另议） | P2 / P3 |
| RC-CHG-01 | 标题行 42px + 拖动保留区 | ACCEPT_WITH_REVISION（40px 原生紧凑几何；保留区 96 / 48）；拖动缺陷部分另按 Finding 处理 | P2 |
| RC-CHG-02 | 收紧圆角、8px Tab | ACCEPT_WITH_REVISION（按控件高度定圆角，5 级而非 8 级） | P2 |
| RC-CHG-03 | 分段模式开关 + `⌘E` | ACCEPT_WITH_REVISION + PROTOTYPE_REQUIRED（分段，`⌃⌘1/⌃⌘2`，无 `⌘E`） | P2 |
| RC-CHG-04 | 按模式分 Tab 集 + `⌘\` 伴随分屏 | ACCEPT_WITH_REVISION（Agents 用标题行 Tab；IDE 用 VS Code 编辑器组）；伴随分屏 DEFER | P2 / P4 |
| RC-CHG-05 | Settings 草稿、搜索、作用域、收编 Agents | ACCEPT_WITH_REVISION | P2（S2-R） |
| RC-CHG-06 | 升级 Core、重新安置 Harness 前端 | CORE_DEPENDENCY_BLOCKED（重新安置部分 ACCEPT） | P5 |
| RC-ENH-01 | All Tabs 过滤 + 关闭时锁宽 | ACCEPT | P2（S4） |
| RC-ENH-02 | Inspector 主体协议 + 钉住 | ACCEPT | P3 |
| RC-ENH-03 | 多终端 Tab + `⌘L` | ACCEPT（终端）；引用见 RC-NEW-06 | P4 |
| RC-ENH-04 | 节制的系统通知 + 收件箱 | ACCEPT_WITH_REVISION；系统通知 PROTOTYPE_REQUIRED | P3 |
| RC-DEL-01 | 删除 `{kind:"runtime"}` 大页 | ACCEPT | P5 |
| RC-DEL-02 | 不做拖卡改状态、不显示隐藏推理 | ACCEPT | 全程 |
| RC-DEL-03 | Agents 配置移出活动栏、欢迎标题降级 | ACCEPT_WITH_REVISION | P2 |
| RC-DEF-01 | 多窗口、多项目 | DEFER | 2.1 |
| RC-DEF-02 | 未保存缓冲区 LSP 同步、Hunk 暂存推迟到 2.1 | REJECT 推迟；CORE_DEPENDENCY_BLOCKED | P4 |
| RC-DEF-03 | Hot Exit、快捷键录制、后台认知演化 | DEFER（关闭确认三选一 ACCEPT） | 2.1 / P4 |
| RC-NEW-01 | WriteLease 共编护栏 | ACCEPT_WITH_REVISION；CORE_DEPENDENCY_BLOCKED | P5 |
| RC-NEW-02 | 双栖调试器 | ACCEPT_WITH_REVISION；CORE_DEPENDENCY_BLOCKED | P5 |
| RC-NEW-03 | Context Budget X-Ray | ACCEPT_WITH_REVISION；CORE_DEPENDENCY_BLOCKED | P5 |
| RC-NEW-04 | 证据驱动交付台 | ACCEPT_WITH_REVISION（现有接口先做一半） | P3 / P5 |
| RC-NEW-05 | Focus Pulse | ACCEPT_WITH_REVISION（放在非当前模式分段上） | P2 基础设施 / P3 |
| RC-NEW-06 | `⌘L` 引用总线 + 引导排队 | ACCEPT_WITH_REVISION（`⌘L` 保留、`⇧⌘L` 拒绝；排队 DEFER） | P4 |
| INN-TETHER | Active Worktree Tether | ACCEPT_WITH_REVISION（本文 §3.1 设计） | P4 |

主设计师另外的决定见 §4（LC-D01 … LC-D09）。

## 2. 逐项裁决

### RC-KEEP-01 纯 Store 升级 v2

- **Carbon**：保留 `useSyncExternalStore` + reducer + `checkInvariants()`；Schema 升到 v2，分 `agents` / `ide` 两套 Tab 与布局，v1 → v2 无损迁移，≥2000 步随机不变量测试。
- **当前**：`frontend/src/workbench/store/`（`types.ts`、`reducer.ts`、`persistence.ts`），存储键前缀 `lcx-workbench:v1:`，256 KiB 分级降级持久化；只有一套 `tabs[]`，没有模式字段。
- **判断**：内核正确，保留。但"两套同构的 Tab 集"不对：IDE 的文件不进标题行（见 RC-CHG-04 / LC-D03），IDE 的状态是"编辑器组 + 每组的编辑器列表"，与 Agents 的标题行 Tab 不是同一种结构。
- **最终方案**：v2 = `{ mode, agents: 现有 v1 状态, ide: { groups, activeGroup, … }, layout: { agents, ide } }`。v1 原样成为 `agents`，`ide` 取初始值；`mode` 默认 `agents`。两套状态各自满足不变量，另加跨模式不变量：同一资源在一个模式里最多一个 Tab / 编辑器；模式切换不改变任何一方的内容。
- **理由**：不引入第三方状态库；迁移是一个纯函数，可穷举测试。
- **体验**：切换模式时两边各自的 Tab、滚动、草稿都在原处。
- **技术**：`types.ts`、`reducer.ts`、`persistence.ts`、`invariants`；`bridge.ts` 零耦合（架构测试已覆盖）。
- **阶段**：P2（模式控制器）。
- **验收**：v1 存档加载后等价于 v2 的 `agents`；随机属性测试覆盖两个模式和模式切换；切换模式不触发任何 bridge 调用（测试计数）。

### RC-KEEP-02 Settings 双宿主

- **Carbon**：保留"项目内 Tab + 欢迎页 Sheet"。
- **当前**：`SettingsView.tsx` 的 `host: "tab" | "sheet"`，已在打包应用验收（`m1-s2` 8/8）。
- **判断 / 最终方案**：ACCEPT，不改结构；内容层的修改见 RC-CHG-05。IDE 模式下 Settings 作为编辑器组里的一个编辑器打开（VS Code 习惯），Agents 模式下作为标题行 Tab；两者是同一个资源，只在当前模式的宿主里出现一次。
- **验收**：现有 `m1-s2` 场景继续通过；IDE 模式下 `⌘,` 在当前编辑器组打开设置。

### RC-KEEP-03 统一键位表

- **Carbon**：保留单一键位表、`native` 去重、终端白名单；追加 `⌘E`、`⌘\`、`⌘L`、`⌘P`、`F6`。
- **当前**：`workbench/commands/default-keybindings.ts`，`⌘1…⌘9` 已用于跳到第 N 个 Tab，`⌘K` 命令面板，`⌃\`` / `⌘J` 面板。
- **判断**：机制保留。追加的键逐个核对冲突（见 §4 LC-D05、RC-NEW-06）：`⌘E` 在 macOS 文本系统是"用所选内容查找"、在 JetBrains 是"最近文件"、在 VS Code 是查找所选，拒绝作为模式切换；`⇧⌘L` 是 VS Code 的"选中所有匹配项"，拒绝；`⌘\`（IDE 拆分编辑器，同 VS Code）、`⌘P`（快速打开，同 VS Code）、`F6`（区域轮转）、`⌘L`（有选区时引用到 Agent）采用。
- **最终方案**：新增 `⌃⌘1` / `⌃⌘2`（切到 Agents / IDE）、`⌘P`、`⌘\`（仅 IDE）、`F6` / `⇧F6`、`⌘L`（仅在可引用的选区存在时生效，否则把按键交还该区域的原生行为）。每个新键都要过一遍：原生菜单、编辑器、终端（`inTerminal`）、中文输入法组合期间（`isComposing` 时不处理）。
- **验收**：键位冲突检查测试（同一上下文无重复键）；打包应用合成按键；真实键盘与输入法：MANUAL_UAT_REQUIRED。

### RC-KEEP-04 PageBar

- **Carbon**：保留下移结构，40 → 36px，右侧分段扩展为"对话 ｜ 变更 ｜ 任务"。
- **当前**：`PageBar.tsx`，40px，"对话 ｜ 变更"。
- **判断**：采用 36px：标题行降到 40px 后，36px 的页顶栏与 28px 控件上下各 4px，和标题行同一节奏。"任务"子视图属于 Agents 工作区设计（P3），在那里与 Task Timeline 一起定，不在这里预先加按钮。
- **最终方案**：`--page-bar-h: 36px`；子视图仍是"对话 ｜ 变更"，P3 再定是否加"任务"。
- **验收**：非对话 Tab（Settings、Home）没有 PageBar；对话 Tab 切走再切回，PageBar 立即恢复且无跳动。

### RC-CHG-01 标题行高度与拖动保留区

- **Carbon**：52 → 42px，交通灯留白 84 → 76px；`.toolbar-spacer` 改为 `flex: 1 0 var(--drag-reserve-min)`（≥880 为 96px，<880 为 48px）。称 6+ 个 Tab 时"标题栏没有任何空白可拖动"，定为 P1。
- **当前（实测）**：`shell.css:32` `--toolbar-h: 52px`，`shell.css:45` `.toolbar-spacer { flex: 1; min-width: 0 }`。新测试 `visual-tests/titlebar-drag.spec.ts` 打开 8 个 Tab 后沿标题行中线逐像素取点：最长可拖动段 ≥820 宽时 24px、560 宽时 12px，保留区宽度 0。但 Tab 上下各有 12px 的带仍可拖（`y = 3` 一线整行可拖），所以"完全不能拖"不成立；缺陷本身成立。
- **判断**：拖动保留区：采用。高度：42px 不是 macOS 能对齐的高度。实测 AppKit 交通灯几何（[research/DEVIN_AX_MEASUREMENTS.md](research/DEVIN_AX_MEASUREMENTS.md) §3）：无工具栏时中心 y=16（行高 32），统一工具栏中心 y=26（行高 52，即当前值），**紧凑统一工具栏中心 y=20（行高 40）**。42 或 46 都会让 28px 控件与交通灯错位 1–3px，只能靠移动系统按钮的私有视图层级弥补，跨 macOS 版本脆弱。Devin 实测正是 40px 行、28px 控件、交通灯中心 y=20。
- **最终方案**：40px。主窗口工具栏样式设为 `NSWindowToolbarStyleUnifiedCompact`（Wails v2.16 没有这个选项，用一个 darwin 专用的 cgo 文件在窗口显示前设置，见 LC-D01）；交通灯占 0–72px，首个控件从 80px 起；保留区 `flex: 1 0 var(--drag-reserve)`，宽窗 96px、窄窗（<880）48px；Tab 列表先进入自身的横向滚动和 All Tabs。
- **理由**：与系统按钮对齐是原生质感的底线；保留区是可用性底线；两者都不靠视觉妥协。
- **体验**：竖向省 12px；任意 Tab 数量下都有一块稳定的可抓区域；双击该区域按系统设置缩放 / 最小化（`TitleBarDoubleClick` 已实现）。
- **技术**：`tokens.css`、`shell.css`、`tabs.css`、新文件 `titlebar_darwin.go`。
- **阶段**：P2。
- **验收**：① `titlebar-drag.spec.ts`：1440/1180/820/560 四个宽度、8 个 Tab，中线最长可拖动段 ≥96（宽）/≥48（窄）；② 打包应用里用 AX 读交通灯与标题行控件的实际坐标，中心差 ≤1px；③ 打包应用里用系统级鼠标事件（CGEvent，非网页合成事件）在保留区拖动，窗口位置随之改变；④ 交通灯在窗口出现前已是紧凑位置（不出现启动跳动）。
- **Finding 部分**：拖动保留区坍缩是 Carbon 发现的客观缺陷，登记为 `CARBON-F01`。Owner 在本轮任务 §5.1 明确要求主设计师"验证并必须保障可用的原生窗口拖动区域"，因此由主设计师在标题行 R3 中修复，Carbon 保留发现者身份，修复须由未参与修复的一方独立复核。见 [CARBON_INTEGRATION_RECORD.md](CARBON_INTEGRATION_RECORD.md)。

### RC-CHG-02 圆角

- **Carbon**：收敛为 `4/6/7/8/10/12/14/18` 八级同心序列；Tab 8px，活动 Tab 用 0.5px 内描边 + 微阴影 + 实底。
- **当前**：`tokens.css:44-51` `6/8/10/14/18/16/20`；Tab 28px 高、10px 圆角、实底无描边。`docs/design-system.md:83` 的 `--r-card` 与代码不一致（`CARBON-F02`）。
- **判断**：方向对，八级太多（7 与 8 肉眼不可分，等于给每个组件发明一个圆角）。Devin 实测（[research/DEVIN_AX_MEASUREMENTS.md](research/DEVIN_AX_MEASUREMENTS.md) §2）：28px 的 Tab、新建按钮、文字按钮都是 6px，22px 的关闭按钮 4px，36px 的活动栏按钮 10px，主内容框 12px，输入框 20px，芯片全圆。规律是"控件圆角约为高度的 0.2–0.3，容器按层级"。Devin 的活动 Tab 与悬停用同一层底色，悬停一个非活动 Tab 时两者难分——这一点不照搬。
- **最终方案**：五级加胶囊——`--r-xs 4`（复选框、行内标记、22px 的关闭按钮）、`--r-sm 6`（≤24px 的按钮、菜单行）、`--r-md 8`（28–32px 的 Tab、按钮、输入框、列表行；比 Devin 的 6px 略软，与 macOS 26 之后更大的窗口圆角协调）、`--r-lg 12`（卡片、浮层、菜单、主内容框）、`--r-xl 16`（输入框 Composer、Sheet、对话框）、`--r-pill`（只给状态胶囊、徽标）。嵌套时内圆角 = 外圆角 − 内边距，不足 4 取 4。Tab 三态分开：悬停 = 浅色叠层；活动 = 实底凸起面 + 0.5px `--line` 内描边 + 主文字色（浅色主题再加一级控件阴影）；高对比度下描边改 1px `--line-strong`。Tab 列表横向溢出时两端渐隐（Devin 实测做法）。
- **理由**：圆润感来自比例与层次，不来自统一放大的圆角。
- **体验**：控件更利落；Tab 不再像网页筛选胶囊；卡片与浮层层级更清楚。
- **技术**：只改 token 值与少数直接写字面量的规则；架构测试已禁止圆角字面量。
- **阶段**：P2。
- **验收**：架构测试无圆角字面量；对比度测试中活动 Tab 边界 ≥3:1（高对比度）；设计实验室截图对比 R2 与 R3。

### RC-CHG-03 模式开关

- **Carbon**：标题行左段 116×26 分段开关 `[Agents ｜ IDE]`，`⌘E` 切换，`⌃⌘1/⌃⌘2` 直达，非当前模式有阻塞时亮 6px 静态点。
- **当前**：未实现（S3）。旧开放决定 `OD-08` 在下拉与分段间未定。
- **判断**：比较三个方案（原型与截图见 [design-lab/](design-lab/)）：
  - A Devin 下拉（实测 84×28，弹出"Agents view / IDE view"两项，菜单栏无对应快捷键）：两次点击；收起时看不到另一个模式；视觉最安静；不适合承载"另一个模式需要你"的提示——提示会落在当前模式的名字上，语义错位。
  - B Carbon 分段：一次点击；两个模式一直可见；但 26px 与 28px 的 Tab 不同高；带强调色的选中段会和活动 Tab 争夺注意力，读起来像"两排 Tab"。
  - C 融合（采用）：分段控件，但做成"凹槽 + 中性凸起滑块"，不用强调色；高度 28px 与 Tab 同一基线；宽窗显示图标 + 文字，窄窗只显示图标（约 60px，比 Devin 下拉还窄）；非当前模式的分段承载 Focus Pulse（数字 + 形状，不只是颜色）；`⌃⌘1/⌃⌘2` 直达，不设 `⌘E`。
- **最终方案**：C。键盘：`Tab` 进入，`←/→` 切换（`role="radiogroup"`）。
- **理由**：切换模式是双模式产品最频繁的全局操作，应一次点击；分段让当前与另一个模式同时可见，也给 Focus Pulse 一个语义正确的位置。
- **体验**：一次点击；窄窗不挤 Tab；跨模式提醒不需要额外胶囊。
- **技术**：`ModeSwitch` 组件、`mode` 状态、键位与原生菜单"显示"下两项。
- **阶段**：P2。
- **验收**：一次点击切换；`⌃⌘1/⌃⌘2` 在终端获焦时也生效；切换不重建终端、不丢草稿、不发 bridge 请求；窄窗只剩图标且有可访问名称；原型截图入库。

### RC-CHG-04 按模式分 Tab 集与伴随分屏

- **Carbon**：Store 拆成 `agents.tabs` / `ide.tabs`，两者都由标题行 Tab 驱动；不做多编辑器组，改为 `⌘\` 伴随分屏（右半区 28px 上下文条）。
- **当前**：单一 `tabs[]`。
- **判断**：分模式保存状态：采用。IDE 文件进标题行：不采用。Owner 明确要求 IDE 以 VS Code / Copilot 为基准并列出 Editor Tabs 与 Editor Groups；Devin 的 IDE 视图（实测为 VS Code 工作台）同样把文件 Tab 放在编辑器组里、标题行只留模式选择和命令中心。把十几个文件塞进标题行会立刻复现拖动区和溢出问题。
- **最终方案**：Agents 模式：标题行承载会话 / 页面 Tab（现状）。IDE 模式：标题行承载命令中心（快速打开、当前工作树）与全局操作；文件 Tab 在编辑器组内（VS Code 语义：`⌘\` 拆分、`⌘1…` 聚焦组、预览 Tab）。Agents 的伴随分屏：DEFER——Inspector 已覆盖"对话旁看变更 / 证据"，等 P3 的会话页设计证明仍有缺口再做。
- **体验**：VS Code 用户零学习成本；Agents 标题行不被文件挤占。
- **阶段**：P2（状态分离）/ P4（编辑器组）。
- **验收**：Agents 开 5 个会话、IDE 开 12 个文件互不挤占；切换模式后两边原样。

### RC-CHG-05 Settings 重构

- **Carbon**：显式 `SettingsDraftStore` + 蓝点 + 底部"放弃 / 校验保存"；`SettingsRegistry` + `⌘F` 搜索；六大域；`[本机/全局/项目/会话]` 作用域标签；`AgentsPage` 收编进设置。
- **当前**：未保存编辑靠 `hidden` 的 DOM 保留，没有未保存标记；9 个平铺分页，无搜索；`AgentsPage` 在活动栏。
- **判断**：草稿、搜索、作用域、收编都采用；三处修改：① 未保存标记不只是蓝点（颜色之外有"未保存"文字或形状，Owner 要求重要状态不能只靠颜色）；② 只标 Core 配置系统真实存在的作用域（本机 / 全局 / 项目），"会话"级参数属于输入框，不进设置；③ 敏感字段（API Key）不进草稿持久化、不进日志，只在内存里存"已修改"标记。注册表只是元数据（标题、关键词、所属分页、作用域、是否需要重启），读写仍走现有 Core 配置接口，不另建配置系统。
- **最终方案**（2026-11-26 按实现回填）：分组：通用、模型与提供商、智能体（原 AgentsPage）；工具与权限（工具权限、MCP 服务器、技能、插件）；工作区信任、快捷键、关于。8 个草稿编辑器各以同一个保存条结束（放弃 / 保存；校验不通过时写出原因并禁用保存）；开关与明确的动作立即生效，不进草稿。没有需要重启应用的设置，所以不设重启提示，改为每项写出生效时机（保存条、搜索结果）。详见 [module-1-shell/DESIGN.md](module-1-shell/DESIGN.md) §7。
- **阶段**：P2（S2-R）。**已实现**：`f8a3bbb`、`b49ccd6`（2026-11-26）；验收见 [module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md) §3.5。
- **验收**：关闭含未保存修改的设置 Tab 再打开，草稿仍在且标记一致；搜索覆盖注册表里的全部设置项（测试按注册表逐项检查）；草稿与日志里不出现密钥。

### RC-CHG-06 Core 升级与 Harness 前端重新安置

- **Carbon**：请 Owner 授权从 `b21049c` 打 Tag 升级；吸收 `27880d8` 的 Go 适配层；前端按能力拆开归位。
- **当前**：钉住 `v0.1.4`；`27880d8` 的适配层质量可靠但构建靠临时 `replace`（[harness-integration/AUDIT.md](harness-integration/AUDIT.md)）。
- **判断**：重新安置方案与既有 [harness-integration/PLAN.md](harness-integration/PLAN.md) 一致，采用。Core 发版与正式钉住：本轮 Owner 明确不授权，因此 CORE_DEPENDENCY_BLOCKED；允许在独立开发环境用精确 Core 提交做兼容实验，所有依赖 Core HEAD 的界面按真实 capability 显示或隐藏。
- **阶段**：P5。
- **验收**：无 `{kind:"runtime"}` 整页路由；`go test ./...` 在实验组合（精确 Core 提交）下通过；正式钉住待 Owner 发版决定。

### RC-ENH-01 All Tabs 过滤与关闭锁宽

- **Carbon**：All Tabs 浮层加过滤输入；关闭 Tab 时锁住其它 Tab 宽度，指针离开 Tab 条后再恢复。
- **当前**：`TabStrip.tsx` 的 All Tabs 是静态菜单；关闭后立即重排。
- **判断 / 最终方案**：两项都采用（Chrome / Safari 的成熟做法）。按模式分组不需要：IDE 文件不在标题行。过滤支持标题子串与拼音首字母留待 P6 评估，P2 先做子串与键盘 `↑/↓/Enter`。
- **阶段**：P2（S4）。
- **验收**：连续点 4 个 `×` 指针不动即可依次关闭；离开 Tab 条后宽度恢复且有过渡；过滤后回车打开。

### RC-ENH-02 Inspector 主体协议与钉住

- **Carbon**：`InspectorSubject = Session | WorkUnit | ToolCall | FileLease | CognitiveNode | DebugFrame`，头部显示主体与图钉。
- **当前**：Inspector 绑定当前会话。原 2.0 设计已有 `DR-10` 主体协议。
- **判断 / 最终方案**：采用，与 `DR-10` 合并为一份协议。实现（A2-4，[module-2-agents/DESIGN.md](module-2-agents/DESIGN.md) §8）修订两点：图钉与主体名不放在头部，放在头部下方的主体条（头部的五个分页在 280px 时已占满）；钉住状态不放在窗口布局里，随项目的 Tab 状态保存（钉住的会话只属于一个项目）。先交付会话主体；工具调用、任务、文件等主体随对应切片加入。
- **阶段**：P3（A2-4 已交付会话主体）。
- **验收**：钉住会话 A 后切到会话 B，Inspector 仍显示 A，主体条有"已钉住"文字与按下的图钉。打包应用 `m2-a4` 通过，见 [module-2-agents/ACCEPTANCE.md](module-2-agents/ACCEPTANCE.md) §6。

### RC-ENH-03 多终端

- **Carbon**：多 PTY 子页签（Go 端已支持 8 个），从当前工作树启动；`⌘L` 引用见 RC-NEW-06。
- **当前**：`terminal.go` `maxTerminals = 8`；界面一个终端。
- **判断 / 最终方案**：采用。每个终端标签显示其工作目录所属的工作树；新终端在当前系留目标里启动；已有终端的工作目录永不被改写（见 §3.1）。
- **阶段**：P4。
- **验收**：同时开 4 个绑定不同工作树的真实 Shell；切换模式、切换会话后终端仍是原进程。

### RC-ENH-04 通知与收件箱

- **Carbon**：只在 `waiting_gate` / `completed` / `failed` 时最多发一次系统通知；标题行铃铛 + 收件箱（50 条上限）。
- **当前**：只有读屏播报（`useRunAnnouncement.ts`）。
- **判断**：节制原则采用。两处修改：① 系统通知只在窗口不在前台时发（前台时由 Focus Pulse 表达，避免双重打扰）；② Wails v2.16 没有现成的 macOS 通知接口，需要 `UNUserNotificationCenter` 与授权提示，ad-hoc 签名下行为未验证——PROTOTYPE_REQUIRED。收件箱放在 Focus Pulse 的弹出层里，不再加一个铃铛（标题行空间与"同一件事一个入口"）。
- **阶段**：P3（收件箱）/ P6（系统通知）。
- **验收**：同一会话多步运行不重复通知；进入审批等待时发一次；点通知回到对应会话。

### RC-DEL-01 删除整页运行时视图

- **判断 / 最终方案**：ACCEPT。与 [harness-integration/PLAN.md](harness-integration/PLAN.md) 一致：Hub / Worker 树归任务详情，Agent 调试与 DAP 归 IDE 的运行和调试，ContextGraph 归认知检查器，时间线与详情归会话页与 Inspector。
- **阶段**：P5。**验收**：代码里不存在整页堆叠的运行时路由。

### RC-DEL-02 不拖卡改状态、不显示隐藏推理

- **判断 / 最终方案**：ACCEPT。Board 只是 Core 状态的分组视图；改变运行状态只能通过显式按钮，且以 Core 回报为准；任何界面都不渲染或持久化隐藏推理。
- **阶段**：全程。**验收**：架构测试与 UI 测试中不存在 `thinking` 渲染路径或拖放改状态的代码。

### RC-DEL-03 Agents 配置移出活动栏

- **Carbon**：活动栏移除配置型 `agents`，迁入"设置 > 模型与智能体"；首页 Agent 选择器底部放"管理智能体"链接；欢迎页标题去掉 24px 膨胀。
- **当前**：`Rail.tsx:35-40`：对话、上下文、源代码管理、智能体（配置）、插件。
- **判断**：采用。补充 Owner 的要求：Agents 模式的活动栏必须保留正常的工作入口（首页、全部会话、变更与交付、上下文与认知），不能因为配置归并而少了工作入口。字号：Carbon 建议 Agents 首页与欢迎页的主标题都从 24 收到 22，理由是中文问句在 24 显得笨重。采用理由、不采用数值：中文问句是 Agents 首页的提问，改用页面标题级 `--text-xl`（20），让输入框成为这一页的主体；欢迎页的产品名是短的拉丁字母、位于 88px 的应用图标之下，保留 `--text-display`（24），与 [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) §7 一致。22 会成为只有两处使用的第八级字号。对照：[design-lab/display-size-compare.png](design-lab/display-size-compare.png)。
- **阶段**：P2。**已实现**（2026-11-26）：活动栏只留工作入口、智能体与插件进设置、"管理智能体…"（原定 P3 的首页链接）在 `b49ccd6`；首页提问的字号在 `cde37e6`。"首页""全部会话"入口属于 P3（Agents 工作区）。
- **验收**：活动栏没有配置型入口；从 Agent 选择器一步到达"设置 > 智能体"。

### RC-DEF-01 多窗口、多项目

- **判断**：DEFER 到 2.1，同意 Carbon 的理由（Wails v2 单窗口、Core 单工作区）。触发条件：Wails v3 迁移决定或 Owner 提出多项目并行需求。

### RC-DEF-02 未保存缓冲区 LSP 同步与 Hunk 暂存

- **Carbon**：推迟到 2.1。
- **判断**：REJECT 推迟。Owner 本轮明确"未保存缓冲区的基础 LSP 同步仍然是 Desktop 2.0 的目标之一，存在真实 Core 阻塞就单独记录，不得擅自降低目标"。状态改为 CORE_DEPENDENCY_BLOCKED：需要 Core 提供缓冲区覆盖层（`CORE-REQ-06`）与 Hunk 级暂存（`CORE-REQ-05`）。在此之前先交付磁盘态的跳转、引用、诊断与文件级暂存，界面按 capability 只显示真实可用的操作。
- **阶段**：P4。

### RC-DEF-03 Hot Exit 等

- **判断**：Hot Exit、快捷键录制器、后台认知演化：DEFER（触发条件：编辑器上线后出现真实的未保存丢失报告）。带未保存修改关闭 Tab / 退出时的"保存 / 不保存 / 取消"：ACCEPT，随编辑器在 P4 交付。

### RC-NEW-01 WriteLease 共编护栏

- **Carbon**：只对 Agent 正持租约的文件显示护栏（TTL、请求释放）；其余文件可自由编辑；保存走 `CommitHostEdit(baseRev)`；新增 `--lease` 色。
- **判断**：粒度到文件、以 Core 租约和修订为准：采用。修改：租约状态以图标 + 持有者 + 剩余时间文字表达，颜色只是辅助（`--lease` 映射到现有的信息色，不新增色相）；用户保存冲突时给出三方比较，不自动覆盖。
- **状态**：CORE_DEPENDENCY_BLOCKED——`WriteLeases` 等在 Core HEAD（`runtime/editing.go`），不在 `v0.1.4`；宿主文件读写需要 `CORE-REQ-02`，须独立设计、安全审查与授权。
- **阶段**：P5。

### RC-NEW-02 双栖调试器

- **判断**：一个"运行和调试"工作台，两类会话（Agent 执行 / 程序 DAP）各自保留状态、权限、生命周期与控制语义，不合并协议；控制权（Agent / 用户）以文字标出。复用 `27880d8` 的适配层，先修 `HB-01`。CORE_DEPENDENCY_BLOCKED（同上）。
- **阶段**：P5。

### RC-NEW-03 Context Budget X-Ray

- **判断**：采用分段条与可审计来源；每段标"实际"或"估算"，数据只来自 Core；不展示隐藏推理。CORE_DEPENDENCY_BLOCKED（`GetContextGraph` 等在 Core HEAD）。
- **阶段**：P5。

### RC-NEW-04 证据驱动交付台

- **判断**：采用。现有接口已能做一半：Desktop 已有 `WorktreeHandoffPlan`、`WorktreeConflicts`、`GetCheckResults`、`AcceptCheck`、`InspectSessionWorktree`。`VerifyDelivery`（Core HEAD）未钉住前，"已验证"一律不显示，只显示"检查结果 / 冲突 / 未验证"。
- **阶段**：P3（现有接口部分）/ P5（VerifyDelivery）。
- **A2-5 实现（2026-11-27，Desktop `1b0ea05`）**：会话"变更"视图顶部的交付清单，五个条件（已提交、没有冲突、可以应用到主检出、必需的检查、没有剩余义务），结论为满足 / 未满足 / 不适用 / 未知，每行写出来源；"未验证"也不作为结论词出现，因为清单不对验证下任何结论。设计见 [module-2-agents/DESIGN.md](module-2-agents/DESIGN.md) §7，验收见同目录 `ACCEPTANCE.md` §7。

### RC-NEW-05 Focus Pulse

- **Carbon**：Agents 首页"需要你裁决"分诊条；IDE 标题行右上一个胶囊（`2 运行 · 1 待批`），阻塞时一颗琥珀点，点击就地审批。
- **判断**：采用机制，改变位置：脉冲放在非当前模式的分段上（LC-D06），一个位置、语义正确、不另占标题行；数字 + 形状（审批为手形 / 阻塞为暂停 / 失败为叉 / 断点为点）表达，不闪烁；点击分段徽标弹出"需要你"列表，可就地处理 Core 允许的人工审批，或跳过去。数据先用现有会话状态与运行时事件，Core Hub 的注意力信号钉住后接入。
- **阶段**：P2（聚合与显示基础设施）/ P3（列表与就地审批）。

### RC-NEW-06 引用总线

- **Carbon**：编辑器、Diff、终端、调试控制台统一 `⌘L` 生成带血统的引用芯片；`⇧⌘L` 切去完整对话；输入区上方客户端待发队列 + `SteerAgent`。
- **判断**：`⌘L` 采用（Cursor 已让它成为 AI IDE 的通行键；只在存在可引用选区时接管，否则交还原生行为，如编辑器的"选中整行"）；`⇧⌘L` 拒绝（VS Code 选中全部匹配项）。引用必须携带适用的项目、工作树、路径、行范围、文件修订、来源与时间。待发队列：DEFER 到 P3 设计，必须先确认 Core 的撤回语义（`CORE-REQ-08`），避免重复发送。
- **2026-11-25 修订（`LC-D12`）**：`⌘L` 改为**始终**是"询问 Agent"（IDE：打开 Agent 面板并把焦点放进它的 Composer；Agents：当前对话的 Composer），存在可引用选区时**同时**附加引用。依据：Devin IDE 视图的空编辑器水印就是"Ask Devin ⌘L"（Owner 截图），Cursor、Windsurf 同样无条件占用；"只在有选区时接管"会让同一个键时而聊天、时而选行，难以形成肌肉记忆。VS Code 的"展开行选择"在 VS Code 编辑器接入后经命令面板与菜单可用；输入法组字期间不处理。
- **阶段**：P4。

## 3. Owner 认知方向中需要补全设计的部分

### 3.1 Active Worktree Tether（工作树系留）

IDE 的文件根是"一个工作树"，不是"一个项目"。

| 模式 | 行为 |
|---|---|
| 跟随（默认） | 跟随 Agents 模式里最近聚焦的会话所用的工作树 |
| 钉住 | 固定在当前工作树，会话切换不影响 |
| 手动 | 从工作树列表选择 |

规则：
- 当前系留目标始终可见：IDE 标题行命令中心与状态栏都显示 `工作树名 · 分支`，并标出模式（跟随 / 钉住）。
- 跟随模式下切换会话：如果当前工作树有未保存的编辑器，**不静默切换**，改为提示"会话 X 在工作树 Y 工作：切换 / 保持"，选择前系留自动转为钉住。
- 已有终端的工作目录永不改写；新终端在当前目标启动；终端标签写明所属工作树。
- 工作树被删除或不可访问：显示"工作树已移除"，编辑器转只读，提供"回到项目根目录"。
- 分支变化：刷新标签与源代码管理；已打开文件若磁盘内容变化，标记并提供重新载入，不覆盖未保存内容。
- 多 Agent 并发：只跟随最近聚焦的会话，不跟随"任意正在运行的会话"。
- Core 断连：冻结当前目标并显示离线状态；恢复后重新校验目标再继续。
- 数据来源：现有 `InspectSessionWorktree`、`SessionListDir`、`SessionGitStatus` 等会话作用域接口。

### 3.2 其余方向

WriteLease（RC-NEW-01）、证据交付（RC-NEW-04）、Context X-Ray（RC-NEW-03）、双栖调试（RC-NEW-02）、Focus Pulse（RC-NEW-05）、引用总线（RC-NEW-06）的裁决见上文；各自的完整交互设计在对应模块的 `DESIGN.md` 中随阶段展开。

## 4. 主设计师的其它决定

| ID | 决定 | 依据 |
|---|---|---|
| LC-D01 | 标题行 40px 用原生紧凑统一工具栏（`NSWindowToolbarStyleUnifiedCompact`），在窗口显示前设置；网页侧只按测得的几何留出交通灯区（0–72px，首个控件 80px） | 实测三种 AppKit 几何中只有 32 / 40 / 52 能与系统按钮对齐；Devin 实测 40 |
| LC-D02 | 侧栏停靠时，标题行的导航与 Tab 从侧栏右缘开始，与下方主区对齐；侧栏收起时紧跟模式开关。两者由同一个 `--sidebar-current` 过渡驱动 | Devin 实测：展开侧栏时 Back 从 x=196 移到 251、Tab 从 256 移到 311（= 侧栏右缘） |
| LC-D03 | 标题行内容随模式变化：Agents = 会话 / 页面 Tab；IDE = 命令中心（快速打开 + 系留工作树）；文件 Tab 在编辑器组内 | Devin 的 IDE 视图实测为 VS Code 工作台；Owner 列出 Editor Tabs / Groups |
| LC-D04 | 窗口分两层：底色层承载标题行与活动栏；主内容是一个 12px 圆角、带细边与一级阴影的框，距窗口右、下边缘 6px | Devin 实测 `rounded-xl` + `pb-1.5 pr-1.5`；比给每个控件加大圆角更能产生"圆润"感 |
| LC-D05 | 模式直达键 `⌃⌘1` / `⌃⌘2`，不设 `⌘E` | `⌘E` 在 macOS 文本系统、JetBrains、VS Code 都有既有含义；Devin 菜单栏实测没有模式快捷键 |
| LC-D06 | Focus Pulse 放在非当前模式的分段上，数字 + 形状，不闪烁 | 一个位置、语义正确；Owner 要求不能只靠颜色 |
| LC-D07 | 圆角按控件高度与层级分五级（RC-CHG-02） | Devin 实测比例 |
| LC-D08 | 标题行所有控件 28px 同高，图标 16px；活动栏按钮 36px、图标 18px | Devin 实测；一行一个基线 |
| LC-D09 | 窗口拖动验收必须用系统级鼠标事件（CGEvent）在打包应用里完成，网页合成事件与 CSS 断言只作为回归防护 | Owner §5.1 |
| LC-D10 | 活动指示（Agent 运行中、数据加载中）统一为一个"流光环"（`LumenIndicator`）：半径 10 的圆环，16% 不透明的轨道上一段 300° 渐隐尾 + 圆头；与"完成 / 失败 / 中断"状态图标同尺寸、同描边，放在同一位置；Agent 运行时用强调色，加载时用中性色；1.2s 匀速一圈，只旋转外层的 `transform`（合成层，SVG 不重绘）；所有实例按文档时间线对齐，Tab、侧栏行、对话内的指示同相转动；总是和文字标签一起出现，读屏器读标签；"减少动态效果"时静止。替换旧的 A1 三分转（描摹轮廓、偏心转轴、一停一转）和聊天式三点 | Owner 要求重做加载 / 运行指示。[设计实验 activity 板](design-lab/README.md)并排比较旧 A1、三点与 A 弧、B 流光、C 流光环、D 三点环行、E 光圈；C 的外形始终是完整的圆，与状态图标切换时不跳形。打包应用 `m1-s0/15`：运行中三处指示相位一致（同一时刻 −16°、稍后 30°） |
| LC-D11 | 标题行按优先级让出宽度。① 一个动作一个控件：新对话只有 Tab 后的"＋"（`⌘T`），侧栏隐藏时不再在左段另放一个"新对话 ⌘N"按钮（两者执行同一命令；`⌘N`、侧栏的"新对话"行不变）。② 紧凑窗口（<640）把右段的终端、活动面板两个开关收进一个"更多"菜单（`menuitemcheckbox`，勾选态即开关态）；命令面板留在外面。只剩一个开关时不收。③ 侧栏开关、模式开关、后退 / 前进在任何宽度都保留、不收进菜单；它们的位置只随侧栏停靠变化（LC-D02），不随窗口宽度变化。④ 活动 Tab 永远完整显示；列表滚动时，它的图标和关闭按钮不落在边缘渐隐里（列表放不下"Tab + 两侧渐隐"时居中） | 打包应用 560 宽实测：Tab 列表只剩 72px，而活动 Tab 最小 104px，活动 Tab 被切掉（`M1-L08`，[REVIEW_LEDGER.md](REVIEW_LEDGER.md)）。收起重复按钮 +32px、收起两个开关 +34px，列表 138px。收起尾部项是 macOS 工具栏放不下时的原生做法（溢出菜单从尾部开始）；Devin 的窄窗口行为未实测，不作依据 |
| LC-D12 | IDE 工作区 = 编辑器工作台 + 右侧常驻 Agent 面板。窗口右侧栏按工作区归属：Agents 中是 Inspector，IDE 中是 Agent 面板，各自保存开合与宽度（`lcx-layout` / `lcx-layout-ide:v2`）。面板里的对话就是 Core 的同一个会话（消息、运行、审批、任务同一份），但面板有自己的会话 Tab（`ide.chat`，每项目一份，最多 8 个）、自己的 Agent / 模型选择；草稿按会话共用。两个工作区的右侧栏同时挂载（`InspectorFrame` 按工作区作 key，背后一侧隐藏并 `inert`），切换模式不重挂、不读 Core。键位：`⌘L` 询问 Agent，`⌘I` / `⌥⌘B` 开关右侧栏，Composer 为空时 `Esc` 回到编辑器（输入法组字期间不处理） | Owner 2026-11-25："你看一下 devin.app 的逻辑，我感觉你做的不对"。S3 的 IDE 是没有 Agent 的代码浏览器，从命令面板打开对话会把窗口切回 Agents。Devin IDE 视图（Owner 截图、`research/DEVIN_AX_MEASUREMENTS.md` §2.4）右侧是常驻 Agent 栏。细节见 [module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §3 |
| LC-D13 | 编辑器工作台复用 VS Code（`@codingame/monaco-vscode-api` 的工作台服务与部件，挂进 LC 外壳的槽位），以隔离入口的 V1–V8 验证为准入；文件、终端、Git、搜索、调试的数据与权限仍经 Wails 桥接走 Core。手写的 IDE 部件在替换前保持可用、只修缺陷、不加功能。不采用 code-server / openvscode-server 子进程（Node 业务后端，绕过 Core 权限）；整体换成 VS Code 分叉 + Electron 属于更换技术栈，需 Owner 单独决定。**2026-11-28 准入裁决：有条件准入**（V1–V3、V5–V8 打包实测通过，V4 输入法待 Owner 验收）；条件 C1–C6：编辑器表面等 `CORE-REQ-02`、IDE 就绪内存增量不超过 +505 MiB、只在第一次进入 IDE 时加载、键位按作用域归属（`⌘L` 在 IDE 里仍归 Agent）、V4 通过前不作为默认编辑器发布、不运行第三方扩展 | Owner 2026-11-25："ide 最好复用 vscode 不要自己写"。任务书 §11 禁止 Node 业务后端与绕过 Core；§17 禁止擅自更换技术栈。见 [module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2、[VSCODE_PROBE.md](module-3-ide/VSCODE_PROBE.md) |
| LC-D14 | 底部面板（终端）只在主区之下，宽度与主区相同；窗口右侧栏（Agents 的 Inspector、IDE 的 Agent 面板）从标题行下一直到窗口底部。打开、关闭、拖高终端都不改变右侧栏的高度，对话的 Composer 始终在窗口底部。取代 `65b0281` 的"终端横跨对话与 Inspector" | VS Code 的默认面板对齐是 Center："面板只跨编辑器区域"（code.visualstudio.com/docs/configure/custom-layout，Panel alignment），辅助栏不让位；Devin 的 IDE 视图基于 VS Code 工作台（`research/DEVIN_AX_MEASUREMENTS.md` §2.4）。实测：旧结构（终端在主区与右侧栏之下）下 1440×900 打开 280px 的终端，Agent 面板从 854px 降到 568px，Composer 跟着上移——`ide-agent-panel.spec.ts`"the terminal opens under the editors"在恢复旧结构的临时副本上失败（854 → 568），在新结构上通过；打包应用探针 `m3-panel/08`：打开终端前后面板都是 `y 40 · 高 854`，终端与主区同宽、右缘对齐。Agents 的 Inspector 同一规则：两个工作区共用一个外壳，不为一边另立一套几何 |
| LC-D15 | **Owner 2026-11-28 的两项决定与分支布局。** ① `CORE-REQ-02` 选 A：在 Core 功能分支 `feat/core-req-02-host-file-read`（起于 Core `main` `b21049c`，工作树 `wt/core-req-02-host-file-read`）实现宿主文件**读取**——限定在检出内、4 MiB 上限、返回与 `read_file` / 编辑事件相同的修订；不发版、不打 Tag、不改 Core `main`；写入另行授权。② Harness 选 H1：整合到 Desktop 分支 `feat/desktop-2.0-harness`（起于 2.0 分支），用本地 Core 构建，只做开发与验收，文档标明不可发布；2.0 分支继续钉住 `v0.1.4`。布局：**一个本地 Core 开发分支**。`feat/desktop-2.0-harness` 的 `go.mod` 不改（仍是 `v0.1.4`），每次构建与测试经 `LCX_CORE_SOURCE=<Core 检出> scripts/with-local-core.sh` 临时注入 `replace`；所用的确切 Core 提交写在 [harness-integration/PLAN.md](harness-integration/PLAN.md) §5。Harness 的步骤先对 `b21049c`；`CORE-REQ-02` 的读取提交出现后改为对它（= `b21049c` + 读取），IDE 文件编辑器的接入也在这个分支。2.0 分支上不依赖新 Core 的修复定期合入它；反方向要等 Core 发布含这些 API 的版本（`OD-01` / Harness O-1）后一次合并、改钉住版本 | Owner 在表单里选 A 与 H1（2026-11-28）。两个都需要未发布的 Core：分成两个本地 Core 分支会有两份互不包含的注入与两次合并；一个分支只有一个要在发版时改的钉住点。2.0 分支保持可发布（发布检查拒绝 `replace` 与伪版本） |
| LC-D16 | IDE 的编辑器组与 Tab 仍归 LC 的 Store（打开了什么、哪个组、顺序、重开、导航历史、按检出保存的布局）；VS Code 提供组内的**编辑器部件**（文本编辑器先行，只读；差异编辑器 E2 再定）。修订 `LC-D13` / [module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2.2 中"编辑器组等 VS Code 部件替换"一句。E2 若改用 VS Code 的整个编辑器部件，先用原型证明检出切换时整组状态的换入换出可靠 | VS Code 的编辑器部件自带组、Tab、历史与重开并持久化在自己的存储；LC 已有按检出切换的编辑器布局（I3-T §4.6，`AC-I-35`）、`⌘⇧T`、导航历史、命令面板接入。两套并存就是两份"打开了什么"的状态加双向同步。Owner 要的"不要自己写"落在编辑内核（高亮、查找、输入法、多光标、差异），而 Tab 条已在 LC 的视觉语言里、约 200 行。切片 I3-E1，[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2.5 |
| LC-D17 | 会话 Tab 有四种视图：对话、变更、时间线、Notebook（执行运行时开启时）。视图是路由 `thread` 的 `view` 字段与 Tab 位置的 `position.view`，取代单独的 `review` 种类；不引入 `runtime` / `notebook` 路由种类。**Agent Hub 放进时间线视图**（左栏 Agent 树与任务、右栏 Agent / 任务详情与命令），不进 Inspector：Inspector 已有五个分页（上限）、宽 280–520，而 Hub 要同时看树、事件与一个 Agent 的控制；时间线视图选中 Agent 即切到该 Agent 的事件，两者本是一件事。调试器、内核、编辑租约、证据不进时间线视图，各回模块 3 / 4 / 5 | Harness 整合 PLAN 步骤 3 与 §3（"Hub 区或 Inspector 的任务分页，设计时定"）。旧分支给每个视图加一个路由种类，结果每个判断都要写成 `thread || review || notebook || runtime`（旧分支 `routeSessionId`）。细节见 [module-2-agents/DESIGN.md](module-2-agents/DESIGN.md) §14 |
| LC-D18 | 两类调试分开放：**Agent 执行调试进入会话 Tab 的时间线视图**（Agent 详情里的暂停点、"下一轮开始时暂停"、停住时的边界条与单步）；**程序调试进入 IDE**（"运行和调试"视图、编辑器断点槽与当前行、调试工具条、底部面板的调试控制台）。两者在对方处只留入口（"运行和调试"的"Agent"小节；时间线里该 Agent 拥有的程序调试会话数），不复制控制。修订 `LC-D17` 的最后一句：调试器中 Agent 执行调试进入时间线，程序调试仍然不进 | Core 里 Hub 的暂停 / 继续 / 单步就是 Agent 调试控制器（同一状态机、同一修订号），另放一套按钮会让两处的修订号互相作废；程序调试的断点、当前行、调用栈都指向源码，源码在编辑器里，VS Code 的布局是 Owner 熟悉的。细节见 [module-4-debug/DESIGN.md](module-4-debug/DESIGN.md) §1 |
| LC-D19 | 程序调试的**宿主对话按 IDE 的检出决定**，不另设选择：工作树检出 → 该工作树的会话；项目检出 → Agent 面板当前的对话（须也在项目检出）；没有时视图给"新建调试对话"。调试器的"查找本机调试器"是本机设置，**下次打开项目时**生效（设置的新生效类 `nextOpen`），`LCX_DEBUG_CONFIG` 优先 | Core 要求调试会话挂在对话下，程序必须在该对话的运行路径里，授权按对话、只在内存，对话里的 Agent 也用同一授权（§0）。按检出决定使"程序在哪里"与"挂在谁下"不会不一致，且不多一个选择器；Core 只在打开项目时建调试管理器，所以不能"立即生效"，也不应为此静默重开项目（会打断运行中的 Agent）。细节见 [module-4-debug/DESIGN.md](module-4-debug/DESIGN.md) §3.1–§3.2 |
| LC-D20 | **Owner 2026-11-28：LC IDE 复用成熟开源组件，绝不自己重新开发一套 VS Code。** 编辑器只用 `monaco-editor`（`@codingame/monaco-vscode-editor-api`）+ `@codingame/monaco-vscode-api` + VS Code 的 TextMate / 主题 / 语言包；终端只用 xterm.js；优先复用成熟开源组件与 VS Code 工作台部件。**禁止**：自写编辑器内核、自写语法高亮引擎、自写编辑器键位体系、自写终端模拟器、为模仿 VS Code 维护一整套重复的 IDE 组件、引入 CodeMirror 作第二套编辑器、引入 Electron / code-server / Node 业务后端。**LC 自己负责**：应用外壳、Agents / IDE 模式、Tab 与工作区、Agent 体验、认知界面、Core 适配、权限与 WriteLease、LC 特有的执行 / 调试 / 证据工作流。同时定下工作节奏：单个视觉问题最多 3 次有效复现，之后记录证据、原因与影响，标为已知限制；已通过的全量测试不重复跑；剩余工作按 Harness 面板逐个迁移（时间线 / Hub → Agent 调试 → 程序调试 → Notebook），每个面板独立设计、实现、测试、打包验证、文档与提交 | 收紧 `LC-D13`（"手写的 IDE 部件只修缺陷、不加功能"）为硬约束，`OD-05` 的 CodeMirror 实验方向在 `LC-D13` 已被取代，本条明确不再引入。检查点时的合规情况见 [CHECKPOINT_2026-11-28.md](CHECKPOINT_2026-11-28.md) §4：依赖里只有 `@codingame/monaco-vscode-*` 40.1.1 与 `@xterm/xterm` 6、`@xterm/addon-fit`，没有 CodeMirror / Electron / Node 后端；断点槽、当前行用 Monaco 的装饰 API，编辑器内的键位归 Monaco |

## 5. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-11-24 | 建立本文：26 项与工作树系留的裁决、LC-D01…D09 |
| 2026-11-25 | LC-D10：活动指示"流光环"；LC-D11：标题行宽度优先级（重复的新对话按钮、紧凑窗口的"更多"菜单、活动 Tab 避开渐隐） |
| 2026-11-25 | LC-D12：IDE = 编辑器工作台 + 常驻 Agent 面板；LC-D13：编辑器工作台复用 VS Code，V1–V8 准入；LC-D14：底部面板只在主区之下，右侧栏通高 |
| 2026-11-28 | LC-D13 准入裁决：有条件准入（条件 C1–C6，[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2.4） |
| 2026-11-28 | LC-D15：Owner 选 `CORE-REQ-02` A 与 Harness H1；一个本地 Core 开发分支的布局 |
| 2026-11-28 | LC-D16：编辑器组与 Tab 归 LC，VS Code 提供编辑器部件（切片 I3-E1） |
| 2026-11-28 | LC-D17：会话 Tab 的四种视图（路由 `view`）；Agent Hub 放进时间线视图（切片 A2-7） |
| 2026-11-28 | LC-D18：两类调试的位置（D4-1 时已在模块 4 设计里使用，此前漏记于本表）；LC-D19：程序调试的宿主对话与调试器设置（切片 D4-2） |
| 2026-11-28 | LC-D20：Owner 要求 IDE 复用成熟开源组件、不自己重写 VS Code；视觉问题 3 次复现上限与面板逐个迁移的节奏 |
