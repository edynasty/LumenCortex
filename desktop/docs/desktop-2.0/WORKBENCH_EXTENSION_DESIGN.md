# DT-01 Extensible Workbench：内置贡献模型与插件接缝

> 状态：DESIGN_COMPLETE（2026-12-01）；未实施。上游：[DESIGN_DECISIONS.md](DESIGN_DECISIONS.md)（`LC-D03`、`LC-D12`、`LC-D16`、`LC-D20`）、[module-1-shell/DESIGN.md](module-1-shell/DESIGN.md) §10（视图贡献表，`0eb6eed`）、Core 冻结决策 HP-21（Plugin manifest 与 Desktop contributions）与 Core `PLUGIN_PLATFORM_EVOLUTION.md`。
>
> 本文只设计 **LC 内置贡献** 的统一机制，以及将来接收 Core 插件贡献的接缝。它**不**定义插件 Manifest、不执行任何第三方 JavaScript、不建插件市场。插件贡献的格式、权限、启用状态由 Core（HP-21 / HP-P4）定义；Desktop 只渲染。

## 1. 现状（源码事实，`5721539`）

| 机制 | 位置 | 形态 | 数量 | 判断 |
|---|---|---|---|---|
| 视图（Agents 页 / IDE 视图） | `workbench/contributions/views.ts:33-45` | 声明表 `{id, icon, title(labels), command?}`；`views.test.ts` 守唯一与双语 | 4 + 4 | 已是注册表 |
| 命令 | `CommandId` 联合 `workbench/commands/default-keybindings.ts:3-54`；标题 `app/command-titles.ts:8-68`、分类 `:70-136`；执行 `app/useWorkspaceCommands.ts:312-480`；IDE Tab 效果 `workbench/ide/ide-commands.ts:37-95` | 联合类型 + 三个平行 `switch`（`never` 穷尽检查） | 50 | 硬编码，三处要同步改 |
| 键位 | `default-keybindings.ts:56-117`；`keymap.ts`（`when` 语法、`evalWhen` 解析失败返回 false） | 声明表；9 个上下文键；`key|when` 唯一测试 | 46 行 / 44 命令 / 11 原生 | 已是注册表 |
| 原生菜单 | Go `menu.go` `buildMenu()`（File 5 + View 7）；TS `lib/native-menu.ts:25-40` | Go 构造 + TS `switch` | 12 | 两处手写；`native-menu.test.ts:10` 的清单是**手抄副本**（11 项，不含 `reset-layout`），菜单新增项不会被测试发现（DT-01 发现 `DT01-F01`，P3） |
| 上下文菜单 | `primitives/ContextMenu.tsx` 共用渲染；8 个表面各自构造条目 | 渲染统一，内容分散 | 8 | 足够；不纳入第一批 |
| 设置项 | `components/settings/settings-registry.ts:42-109` | 声明表（14 项 + 44 个快捷键行 = 58 个可搜索条目） | 14 | 已是注册表 |
| 设置分页 | `SettingsView.tsx:24` 联合 + `SettingsNav.tsx:15-40` + `SettingsPaneBody.tsx:21-88` `switch` | 三处平行 | 11 | 硬编码 |
| 底部面板 | `app/hooks/usePanelDock.ts`（`"terminal"|"console"`）；`app/WorkspacePanel.tsx:31-48` 写死二元组 | 硬编码；终端 `React.lazy` | 2 | 硬编码 |
| 侧栏 / Inspector 宿主 | `AppShell.tsx:230-341` 区域；`inspector-column.ts`、`pane-widths.ts`（纯函数，有测试） | 宿主已抽象 | — | 保留 |
| Inspector 分页 | `components/inspector/Inspector.tsx:109-114` | 固定 5 个（任务、文件、窗口、检查、运行）；上限 5 是既有约束 | 5 | 硬编码，可接受 |
| 状态栏 | — | **不存在**（`ACCEPTANCE_MATRIX.md:35`"状态栏未实现"；规格 `LC_DESKTOP_DETAILED_INTERACTION_SPEC.md` 24px、只在 IDE、每项必须有数据源） | 0 | 缺 |
| 主题 | `lib/theme.ts`（`system|light|dark`，`lcx-theme`）；`styles/tokens.css`；编辑器主题 `ide/code/engine.ts:150-153` | 单开关 | 3 | 不需要注册表 |
| Composer 动作 | `components/composer/Composer.tsx:91-320`、`ComposerPickers.tsx`、`ContextAttachments.tsx` | 写死；每个选择器自带 `disabledReason` | ~6 | 硬编码 |
| 时间线渲染 | `components/timeline/timeline-copy.ts:81-176` `describeRow` 一个 `switch`（约 33 种事件 + 默认原样显示类型名） | 硬编码 | 33 | 未知类型已安全降级 |
| 布局持久化 | `lcx-layout`、`lcx-layout-ide:v2`、`lcx-workbench:v2:<项目>`（256 KiB 上限、v1 迁移、不变量闸门）；`RETIRED_PAGES`（`app/route-tabs.ts:12`） | 有版本 | — | 保留 |
| 错误隔离 | 只有根 `ErrorBoundary`（`main.tsx:16-18`） | — | 1 | 缺：一个视图崩溃会带走整个窗口 |
| 按需加载 | `TerminalPanel`、Monaco 引擎两处动态 import | — | 2 | 够用，按需扩展 |
| 插件 → UI | `types.ts:1092-1122` `PluginInfo`；`lib/plugins.ts` 只认 `session-import` 一种能力；`railPlugins` = 启用 ∧ 未隐藏 ∧ 有入口 | 由 Core 报告派生 | 1 种能力 | 接缝雏形 |

结论：已经有四张声明表（视图、键位、设置项、插件派生），缺的是**命令**这一张中心表，以及把面板、设置分页、状态栏、时间线渲染变成同一种声明形式。不需要新造一个"大注册中心"；按贡献点扩展 `workbench/contributions/`，每个贡献点一张表、一个查找函数、一组守护测试，与 `views.ts` 同构。

## 2. 设计原则

1. **一个贡献点一张表。** 新贡献点放在 `workbench/contributions/<point>.ts`，导出 `readonly` 数组与查找函数。不建运行时可变的全局单例，不建事件总线。
2. **ID 是持久契约。** 已存在的 ID（`workbench.tab.close`、`threads`、`shortcut.<CommandId>` 设置项、`lcx-*` 存储键里的视图键）不改名。新的内置 ID 用 `<区域>.<对象>.<动作>`。为将来的插件贡献**预留**命名空间 `<pluginId>:<localId>`（冒号不出现在内置 ID 中），本轮不实现。
3. **声明与执行分开。** 表里是数据（ID、标题、图标、模式、条件、能力要求、默认键位）；执行留在现有钩子里，但从 `switch` 改为以 ID 为键的处理器对象 `Record<CommandId, Handler>`，TypeScript 仍然保证穷尽。
4. **能力只影响显示，权限永远在 Core。** `requires` 决定按钮是否可用与写哪条原因；真正的调用经 `lib/bridge.ts` 到 Core，由 Core 判定（PERM-01/02、APR-01 fixtures 守住）。前端不新增任何权限判断。
5. **未知与失败可见。** 找不到的 ID、被禁用的贡献、渲染崩溃，都显示一个有原因的占位，而不是消失或白屏。
6. **不改冻结的产品决定。** 内置视图的顺序、图标、无障碍名、命令 ID、键位保持；`LC-D03`（标题行内容按模式）、`LC-D12`（IDE 右侧 Agent 面板）、`LC-D14`（面板只在主区下）、`LC-D16`（编辑器组与 Tab 归 LC）不动。

## 3. 统一的贡献字段

所有贡献点共享下面这组字段（每个点只取用得上的）：

| 字段 | 含义 | 规则 |
|---|---|---|
| `id` | 稳定 ID | 内置唯一（测试守）；插件命名空间预留 |
| `source` | `{kind: "builtin"}`；将来 `{kind: "plugin", pluginId, generation}` | 本轮只有 builtin。插件条目的来源与代次来自 Core，Desktop 不生成 |
| `title(labels)` / `icon` | 文案与图标 | 文案走 `AppCopy`，中英文对齐测试已存在（`app-copy.test.ts`） |
| `modes` | `("agents" | "ide")[]` | 缺省两者。模式切换不调用 Core（TAB-01 / `m3-panel/07` 计数 0） |
| `scope` | 状态保存在哪：`window` / `project` / `session` | 决定持久化键：`window` 进 `lcx-layout*`；`project` 进 `lcx-workbench:v2:<项目>`；`session` 只跟随会话，不另存 |
| `when` | 可见性条件 | 复用 `keymap.ts` 的 `when` 语法与 `evalWhen`（解析失败 = 不可见）；上下文键沿用现有 9 个，新增键需登记 |
| `requires` | 能力要求，如 `{core: "execution.notebook"}`、`{plugin: "session-import"}` | 由一个纯函数 `availability(entry, snapshot)` 给出 `available / unavailable(reason) / unsupported / unknown`。快照现在来自 `lib/execution-capability.ts` 与 `PluginCatalog`；DT-04 后来自 `hostclient` 的 `supported / available / permitted`，函数签名不变 |
| `order` / `group` | 排序 | 内置用整数；插件条目永远排在同组内置之后，不能插队 |
| `component` | 视图、面板、详情的渲染 | 重的用 `() => import(...)`；每个宿主包一层 `ContributionBoundary` |

**禁用原因的来源**：`unavailable(reason)` 的原因只能是（a）Core 报告的事实（插件被停用、能力不在、会话不存在）或（b）Desktop 自己的上下文（没有打开项目、不在 IDE）。现有文案 `pluginEntryDisabled`、`agentCapsControls`、`effortNotConfigurable` 等并入这一个函数。Core 的拒绝原因（HP-09 错误码）在 DT-04 之后按码映射，不按文本。

## 4. 各贡献点

| # | 贡献点 | 第一批内容（只迁移现有，不加功能） | 关键规则 |
|---|---|---|---|
| 1 | **Views**（已存在） | Agents 4 页、IDE 4 视图 | 加 `modes`、`requires`、`component`；Agents "上下文"页的内容按 DT-02 调整，ID `context` 不变 |
| 2 | **Commands**（新表） | 50 个命令的 `{id, title, category, modes, when?, requires?}`；`command-titles.ts` 两个 `switch` 改为读表；执行器改为处理器对象 | 每个命令必须有标题与分类（测试）；命令面板、快捷键设置页、原生菜单都读这张表 |
| 3 | **Menus**（新表） | 原生菜单 12 项：`{menu: "file"|"view", command, order, separatorBefore?}` 放在 `workbench/contributions/native-menu.json`；Go 用 `//go:embed` 读同一个文件生成 `buildMenu()`，TS 用它生成 `menuCommandId` 映射 | 一份数据两端读，替换 `native-menu.test.ts` 的手抄清单（修 `DT01-F01`）；上下文菜单本批不动 |
| 4 | **Settings** | 设置项表已存在；新增分页表 `{id, icon, title, group, component, scopes}` 取代 `SettingsView` 联合 + `SettingsNav` + `SettingsPaneBody` 三处 | 分页 ID 不变（11 个）；草稿与未保存标记（`draft-store.ts`、`unsaved-panes.ts`）按分页 ID 查表 |
| 5 | **Panels**（底部） | `terminal`、`console`：`{id, title, icon, modes, component(lazy), when}` | 一个窗口一个终端（`LC-D14`）；关闭面板 ≠ 关闭终端进程（TAB-01 / HP-16 的资源与视图分离） |
| 6 | **Status bar**（新增宿主，只在 IDE） | 24px；第一批 4 项，全部是已有数据：系留目标"工作树 · 分支 · 跟随/钉住"（`useTether`）、只读标记（`CORE-REQ-02` 写入未授权）、语言服务状态（`useLSPController`）、调试会话状态（`useProgramDebug`）。光标位置来自 Monaco 的只读模型 | 每项必须声明数据源；没有数据就不显示该项，不显示占位数字；点击执行一个已登记的命令 |
| 7 | **Themes** | 不建注册表：`system / light / dark` 三档 + 高对比度 token。插件主题（HP-21 Data profile）将来只允许提供 token 值，经 Desktop 的 token schema 校验 | 不允许插件注入 CSS 选择器或字体文件路径 |
| 8 | **Keybindings**（已存在） | 加一条校验：命令表里每个 `native` 键必须在菜单表里，反之亦然（替代手抄清单） | 插件键位将来：不能覆盖原生行、输入法组字期间不触发、冲突时内置优先并在快捷键设置页写明 |
| 9 | **Composer actions** | 本批不迁移；只登记现有槽位：策略、智能体、模型、强度、附件、发送 / 停止 | 将来插件动作只能产出受控输入（附件、引用、文本片段）或打开一个视图，不能直接提交高权限调用（Core `PLUGIN_PLATFORM_EVOLUTION.md` §4） |
| 10 | **Timeline renderers** | `describeRow` 的 `switch` 改为 `{type 或 type 前缀 → describe(row)}` 表；默认渲染（原样写类型名）不变 | 渲染函数抛错时退回默认渲染并保留原始类型名；详情组件在 `ContributionBoundary` 里 |

## 5. 生命周期、焦点、加载、持久化、隔离

| 主题 | 设计 |
|---|---|
| 注册与注销 | 内置：模块加载时的常量数组，`buildRegistry(builtins, external = [])` 纯函数合并并校验。外部（将来的插件）条目来自 Core 目录快照：每次快照到达整体重算，不做增量注册；条目消失即注销 |
| 重复 ID | 内置之间重复：测试失败（构建期）。外部与内置重复、外部之间重复：拒绝外部条目，在 设置 → 插件 写原因，内置永不被覆盖 |
| 已打开内容的贡献消失 | 与 `RETIRED_PAGES` 同一做法：Tab / 面板 / 侧栏视图保留位置，显示"此视图不可用：<原因>"，不清掉用户的布局；贡献恢复后原地复原 |
| 焦点 | 视图与面板声明所属焦点区域（`app/focus-regions.ts`）；`F6` / `⇧F6` 循环只经过可见区域；贡献消失时焦点回到所在区域的第一个可聚焦元素 |
| 按需加载 | 视图、面板、时间线详情可声明 `component: () => import()`；首次显示时加载（`LC-D13` C3 的 IDE 首次进入懒加载同一做法），失败显示可重试的占位 |
| 布局持久化 | 以贡献 ID 为键写入现有键（`lcx-layout*`、`lcx-workbench:v2`）；不认识的 ID 原样保留一个版本周期（插件暂时停用不丢布局），同时不渲染；Store 版本不因本设计升级 |
| 错误隔离 | 新增 `ContributionBoundary`（React error boundary），包在每个视图宿主、面板宿主、状态栏项、时间线详情外：显示"此部分出错"与重试，错误写进开发日志，其他区域不受影响。根 `ErrorBoundary` 保留为最后一层 |
| 权限与禁用原因 | §3 的 `availability()`；按钮 `aria-disabled` + 可见文字原因；不用"隐藏"表达"无权限" |

## 6. 与 Core 插件平台的接缝（HP-21，不在本轮实现）

```text
Core（权威）                                Desktop
  Plugin Registry ─ desired/observed ──▶  catalog 快照（今天：Plugins 绑定；DT-04 后：plugins.list）
  声明式贡献（HP-21 schema，未定义）  ──▶  适配函数 toContributions(snapshot)  ──▶ buildRegistry(builtins, external)
  typed Host action（经授权）        ◀──  命令执行 = 调用该 action；结果与拒绝由 Core 决定
```

- Desktop 只接受 Core 已校验的声明式条目，只用 Desktop 自己的可信渲染器（列表、表格、树、Markdown 文本、表单这几种），不 `eval`、不加载远程脚本、不开 iframe。Isolated UI 与 Trusted Worker profile 不在 DT-01 / DT-06 的首版内。
- 插件的启用 / 停用只有一个写者：Core（HP-15、HP-21）。Desktop 的 `lcx-rail-plugins` 只是"是否钉在活动栏上"的展示偏好，不是启用状态。
- 未知的 required 贡献类型：整个插件的 UI 贡献不显示，并在 设置 → 插件 写"此版本的 Desktop 不支持该插件需要的界面"；不静默丢掉一部分。

## 7. 实施切片

| 切片 | 内容 | 验收 | 停止条件 |
|---|---|---|---|
| DT-01a 命令表 | `contributions/commands.ts`；`command-titles.ts` 读表；执行器改处理器对象；命令面板、快捷键页不变 | `command-titles.test.ts`、`default-keybindings.test.ts`、`useWorkspaceCommands*.test.tsx`、`tsc`；`shell-s4`、`workspace-modes` Playwright | 50 个命令只在一张表里声明；行为与截图不变 |
| DT-01b 原生菜单单一数据源 | `native-menu.json` + Go `go:embed` + TS 读同一文件；修 `DT01-F01` | Go `menu_test.go`、`native-menu.test.ts`（改为从 JSON 推导）；打包应用菜单标题与快捷键抽查（`m1-s4` 已有步骤） | 菜单只在一处声明 |
| DT-01c 设置分页与底部面板表 | 两张表取代三处平行 `switch` 与写死的二元组 | `settings-registry.test.ts`、设置与面板现有 Vitest、`m1-s2r` 关键步骤 | 分页与面板只在表里声明 |
| DT-01d `ContributionBoundary` | 包住视图、面板、时间线详情宿主 | 新增一个测试：一个视图抛错时其余区域仍可用，重试后恢复 | 不再只有根边界 |
| DT-01e IDE 状态栏 | 宿主 + 第一批 4 项 | 新视觉测试（两套主题、560/1024/1440）；打包应用截图一次 | 4 项全部有真实数据源；无数据不显示 |
| DT-01f 时间线渲染表 | `describeRow` 改表驱动；渲染错误退回默认 | `timeline-model.test.ts`、`timeline-copy` 现有测试 | 行为不变 |

每片都是不改变用户可见行为的内部整理（DT-01e 除外，它是新功能），按 lc-testing 的定向回归执行，不跑全量；DT-01e 需要一次打包应用截图与 MANUAL_UAT（VoiceOver 读状态栏）登记。

## 8. 本轮发现

| ID | 严重度 | 内容 | 处理 |
|---|---|---|---|
| `DT01-F01` | P3 | `native-menu.test.ts:10` 用手抄的 11 项菜单清单（不含 `reset-layout`），而 `menu.go` 与 `menuCommandId` 都有 12 项；新增菜单项不会被该测试发现 | 本轮只读，不改代码；在 DT-01b 修复（发现者负责），登记于 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) |

## 9. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01 | 建立：现状盘点、统一字段、十个贡献点、生命周期与隔离、HP-21 接缝、六个实施切片、`DT01-F01` |
