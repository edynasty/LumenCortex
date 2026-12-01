# DT-01 Extensible Workbench：精简内置贡献模型与插件接缝（定稿版）

> 状态：**DESIGN_FINALIZED**（2026-12-01，审核后集中修订）；**未实施生产代码**。上游：[DESIGN_DECISIONS.md](DESIGN_DECISIONS.md)（`LC-D03`、`LC-D12`、`LC-D16`、`LC-D20`）、[module-1-shell/DESIGN.md](module-1-shell/DESIGN.md) §10（视图贡献表，`0eb6eed`）、Core 冻结决策 HP-21 与 Core `PLUGIN_PLATFORM_EVOLUTION.md`（“没有具体消费者的贡献点登记 reserved，不生成空运行系统”）。
>
> 本文只设计 **当前有真实消费者的 LC 内置贡献整理**，以及将来接收 Core 插件贡献（HP-21 / HP-P4）的宿主接缝。它**不**提前定义与 HP-21 竞争的公共插件协议、不执行任何第三方 JavaScript、不建插件市场。

## 1. 现状与收敛裁决（源码事实，`5721539`）

| 机制 | 位置 | 现状 | 本轮定稿裁决 |
|---|---|---|---|
| 视图（Agents 4 页 / IDE 4 视图） | `workbench/contributions/views.ts:33-45` | 声明表 + `views.test.ts` | **保留现状**；按需仅补轻量 `requires` 门控 |
| 命令元数据 | `workbench/commands/default-keybindings.ts:3-54`；`app/command-titles.ts:8-132`（两个平行 50-case `switch`） | 标题与分类重复维护 | **纳入 `DT-01a`（精简版）**：归并为一张 `COMMAND_META: Record<CommandId, CommandMeta>` |
| 命令执行分发 | `app/useWorkspaceCommands.ts:312-478`（带 `never` 穷尽检查 `switch`） | 共享闭包辅助函数与多 case 穿透 | **保留既有类型安全 `switch`**（`DT-NEON-F06`）：不改写为 50 键闭包对象；待 HP-21 有外部命令时再在 `switch` 前加外部路由分支 |
| 键位 | `default-keybindings.ts:56-117`；`keymap.ts` | 46 行 / 44 命令 / **11 条 `native: true`** | **保留现状 + 修正校验**（见 §4 #3 与 `DT-DR-04`） |
| 原生菜单 | Go `menu.go`（**12 项**，`reset-layout` 为 `nil` accelerator）；TS `lib/native-menu.ts:25-40`（12 项）；`native-menu.test.ts:10`（手抄 11 项，缺 `reset-layout`，即 `DT01-F01`） | 两处手写 + 测试漏项 | **纳入 `DT-01b`**：完整 `native-menu.json` 两端共读 + 分离校验完整 12 项与带快捷键 11 项 + 独立行为断言 |
| 上下文菜单 | `primitives/ContextMenu.tsx` + 8 个表面 | 渲染统一 | **不纳入**（够用） |
| 设置项与设置分页 | `settings-registry.ts`（声明表）；`SettingsNav.tsx:15-53`（已有分组声明表 `NAV`）；`SettingsPaneBody.tsx:18-89`（70 行类型安全 props `switch`） | 导航已表化，内容为类型安全 props 适配 | **取消/推迟 `DT-01c` 强行重构（`DEFERRED` 至 `DT-06`）**：无外部消费者前不为了形式统一强造 25 字段 god-props 或 Context 间接层 |
| 底部面板 | `app/WorkspacePanel.tsx:31-84`（`terminal` / `console` 二元组） | 仅 2 个异构组件 | **取消/推迟 `DT-01c` 注册表重构（`DEFERRED` 至 `DT-06`）**：多终端 `DT-03g` 是终端内部子 Tab，不是新增面板类型 |
| 侧栏 / Inspector 宿主与 5 页 | `AppShell.tsx`、`Inspector.tsx:109-115` | 宿主已抽象，5 页上限保持 | **保留** |
| IDE 状态栏 | 当前缺失（`ACCEPTANCE_MATRIX.md:35`） | 0 项 | **纳入 `DT-01e`**：24px IDE 专属状态栏，**修正 LSP 绑定到 Active Worktree Tether**，光标走独立微 Store |
| 主题 / Composer 动作 | `lib/theme.ts`、`Composer.tsx` | 3 档主题 / ~6 槽位 | **不建注册表**（主题按 token schema 约束；Composer 动作保留现状） |
| 时间线渲染 | `components/timeline/timeline-copy.ts:81-174`（90 行纯 `switch` + 未知降级） | 已有完备未知类型降级 | **取消/推迟 `DT-01f` 注册表重构（`DEFERRED` 至 `DT-06`）**：不引入易掩蔽的前缀匹配表，待 HP-21 定义插件事件渲染契约后再加外挂钩子 |
| 错误隔离 | 仅 `main.tsx:16-18` 根 `ErrorBoundary` | 单视图崩溃带走整窗 | **纳入 `DT-01d`**：加固版 `ContributionBoundary`（含 `resetKeys`、异步错误出口、焦点与订阅/模型清理） |

## 2. 设计原则

1. **按真实消费者建表，不为抽象而抽象。** 不强迫 10 个异构点套用同一张 9 字段大表；只把当前存在真实多处同步痛点的点（Views、Commands 元数据、Native Menu、Status Bar）表化，其余无外部消费者的点登记为 `reserved`，留待 HP-21 落地后扩展。
2. **ID 是持久契约。** 既有内置 ID（`CommandId`、`AgentsPage`、`IdeView`、`SettingsPane`、`lcx-*` 持久化键）保持不变；为将来的插件贡献预留命名空间 `<pluginId>:<localId>`（内置 ID 不含冒号）。
3. **保留 TypeScript 静态类型安全。** `useWorkspaceCommands.ts` 与 `SettingsPaneBody.tsx` 的穷尽 `switch` 与精准 props 类型继续保留，不退化为弱类型 `Record<string, unknown>` 回调袋。
4. **能力只影响展示，权限权威永远在 Core。** `availability(entry, snapshot)` 仅决定 `available / unavailable(reason) / unsupported / unknown` 展示文案与 `aria-disabled`，真正执行经 `lib/bridge.ts` 由 Core 判定（PERM-01/02、APR-01 守护）。
5. **未知、降级与故障均须局部可见。** 缺失 ID、禁用/排空中的贡献、同步渲染崩溃与异步读取失败均原地给出可读原因与恢复动作，不白屏、不清空用户布局。
6. **不改冻结产品决定。** `LC-D03`、`LC-D12`、`LC-D14`、`LC-D16`、既有视图顺序/图标/无障碍名与快捷键保持不变。

## 3. 能力可用性判定（统一纯函数）

有能力依赖的贡献项（视图、命令、状态栏项、未来插件入口）共用单一纯函数 `availability(requires, snapshot)`：
- **输入**：`requires`（如 `{ core: "execution.notebook" }`、`{ plugin: "session-import" }`、`{ context: "hasProject" }`）与当前能力快照（今天取自 `PluginCatalog` 与运行期查询；DT-04/05 后取自跟随 Host handshake / workspace open 动态刷新的 `HostCapabilitySnapshot`，**不再使用进程级永固缓存**，见 `DT-NEON-F10`）。
- **输出**：`available` | `unavailable(reason)` | `unsupported(reason)` | `unknown`。禁用原因只能来自 Core 事实或 Desktop 明确上下文（未开项目、不在 IDE），DT-04 起按 `hostapi.CodeOf(err)` 映射，不按错误文本匹配。

## 4. 本阶段纳入实施的四项 Workbench 交付

### 4.1 `DT-01a`（精简版）：命令元数据单一声明表

- 新增 `frontend/src/workbench/contributions/commands.ts`，导出 `COMMAND_META: readonly`（或 `Record<CommandId, CommandMeta>`），每项仅含实际消费者字段：`{ id, title(labels), category, modes? }`。
- `app/command-titles.ts` 的 `commandTitle(id, labels)` 与 `commandCategory(id)` 改为直接查 `COMMAND_META`，消除两处平行 50-case `switch`；命令面板与快捷键设置页读同一来源。
- **明确不做**：不改动 `app/useWorkspaceCommands.ts:312-478` 的执行 `switch`，保留 `const exhaustive: never = command` 编译期守护与既有共享闭包结构。

### 4.2 `DT-01b`：原生菜单单一数据源（关闭 `DT-DR-04` 与 `DT01-F01`）

- 新增 `frontend/src/workbench/contributions/native-menu.json`，由 Go 根包 `menu.go` 通过 `//go:embed` 读取并生成 `buildMenu()`，同时由 TS `lib/native-menu.ts` 读取并生成 `menuCommandId`。
- **完整 Schema**（避免 Go 端仍需硬编码标题与快捷键）：
  ```json
  {
    "menus": [
      {
        "id": "file",
        "labels": { "zh-CN": "文件", "en": "File" },
        "items": [
          {
            "id": "new-thread",
            "command": "session.new",
            "accelerator": "mod+n",
            "labels": { "zh-CN": "新建对话", "en": "New Thread" },
            "separatorBefore": false
          }
        ]
      }
    ]
  }
  ```
  其中 `reset-layout` 的 `"accelerator": null`（明确无快捷键，**严禁为凑数给 `reset-layout` 强加快捷键**）。
- **分离校验不变量（修正 `DT-DR-04`）**：
  1. **完整菜单集（12 项）**：Go `buildMenu` 生成的全部自定义项与 `native-menu.json` 一致；TS `MenuCommand` 与 `menuCommandId` 覆盖全部 12 项且每个 `command` 均属于 `CommandId`（直接关闭 `DT01-F01`）。
  2. **带快捷键子集（11 项）**：`{ items in native-menu.json where accelerator != null }` 与 `{ rows in DEFAULT_KEYBINDINGS where native === true }` **严格双向相等，且对应的规范化键组合一致**；显式断言 `reset-layout` 存在于完整菜单集、不存在于 `native: true` 键位集且 `accelerator === null`。
  3. **反自证独立行为测试**：Go `menu_test.go` 与 TS `native-menu.test.ts` 保留对关键契约项的独立硬编码预期（如 `close-tab`→`Cmd+W`、`reopen-tab`→`Cmd+Shift+T`、`mode-agents`/`mode-ide`→`Ctrl+Cmd+1/2`、`reset-layout`→`""`、非 `darwin` 平台 `SetMenuLocale` 返回 `false` 由 WebView 接管且不双触发），防止误改 JSON 时测试同步通过。

### 4.3 `DT-01d`：加固版 `ContributionBoundary`（局部错误隔离与资源清理）

新增 `frontend/src/components/primitives/ContributionBoundary.tsx`，包在每个视图宿主（主区页/编辑器组/侧栏视图/Inspector 分页）、底部面板宿主（Terminal / DebugConsole）、状态栏项与时间线详情外，保留 `main.tsx` 根 `ErrorBoundary` 作为兜底：
- **错误复位（`resetKeys`）**：支持 `resetKeys?: readonly unknown[]`（如 `[mode, activeTabId, sessionId]` 或 `[editorId, revision]`）；当用户切换 Tab、会话、编辑器或模式时自动清零错误态，防止单个坏视图卡死整个槽位。
- **异步与事件错误处理**：明确 React ErrorBoundary 只捕获同步渲染/生命周期异常；搭配标准轻量化局部错误状态组件（`RegionErrorBanner`），将异步 `bridge.*` 拒绝、Wails 事件解析异常与超时统一在所属区域内原地展示（区分 `unsupported` / `permission_denied` / `error` + “重试”按钮），不抛未捕获拒绝。
- **焦点与资源清理**：错误回退界面包含 `role="alert"` 与可聚焦的“重试”按钮（保证 `F6`/`⇧F6` 区域循环正常进入与离开）；卸载故障子树时须由单元测试验证：① 依赖 `onRuntimeEvent` 的订阅函数正常执行 cleanup 退订；② 依赖 `CodeView` 的组件出错卸载时安全释放 Monaco model 引用计数（`releaseModel`），无内存/订阅泄漏。

### 4.4 `DT-01e`：Tether 对齐的 IDE 状态栏

24px 底部条，仅在 IDE 模式渲染（Agents 模式隐藏，遵守既有 `DR-01` / 规格）；每项声明真实数据源，**无数据即隐藏该项，不显示占位符**：

| 槽位 | 位置 | 真实数据源（修正 `DT-NEON-F06`） | 点击动作 |
|---|---|---|---|
| **系留目标** | 左 | `useTether`（`工作树 · 分支 · 跟随/钉住`；主项目检出显示 `项目根 · 分支`） | 打开系留切换菜单（与标题行 `CheckoutSegment` 同源） |
| **调试会话** | 左 | `useProgramDebug`（仅存在活跃/停住程序调试会话时显示状态词） | 聚焦 IDE 调试视图（`ide.view.debug`） |
| **只读 / 写入模式** | 右 | `FileEditor` 当前激活文件（`CORE-REQ-02` 写未授权前显示“只读”；启用后移除 `FileEditor` 顶栏重复的“只读”胶囊避免双写） | 显示原因提示（说明只读来源于当前 Core 能力） |
| **LSP 语言服务** | 右 | **按 IDE 当前 Tether 检出查询**（`bridge.lspStatus(tether.endpoint.sessionId ?? "")`，**绝不**复用绑定 Agents `selectedSessionId` 的 `useLSPController`！） | 打开语言服务详情 / 刷新状态 |
| **光标位置（行/列）** | 右 | `CodeView` 订阅 `editor.onDidChangeCursorPosition`（rAF 节流）写入独立微型外部 Store（`workbench/ide/editor-cursor-store.ts`），状态栏单项通过 `useSyncExternalStore` 独立订阅，**不触发 `AppShell` 重渲染**；非文件编辑器（Diff/空组/Settings）时自动隐藏 | 无（或后续接“转到行”） |

## 5. 保留为 `reserved` 的贡献点（推迟至 `DT-06` / HP-21）

以下贡献点当前仅有极少内置项且无外部消费者，**明确不在 DT-01 实施**：
- **Settings 分页注册表**（保留现有 `SettingsNav.tsx` `NAV` 表 + `SettingsPaneBody.tsx` 类型安全 `switch`）。
- **底部 Panels 注册表**（保留 `WorkspacePanel.tsx` 的 `terminal`/`console` 二元组；`DT-03g` 多终端作为 `TerminalPanel` 内部子 Tab 实施，不依赖面板注册表）。
- **Timeline 渲染表**（保留 `timeline-copy.ts` 90 行 `switch` 与未知降级；禁止引入易冲突的前缀匹配表）。
- **Composer 动作与 Themes 注册表**（按现行实现维持）。

## 6. 与 Core 插件平台的接缝预期（`DT-06`，等 HP-21，不提前定义公共协议）

```text
Core（唯一权威：HP-15 / HP-21 / HP-P4）           Desktop（可信 UI 宿主）
  Plugin Registry (desired/observed/generation) ──▶ 能力与插件目录快照（plugins.list）
  已校验声明式贡献（HP-21 schema，Core 定义）    ──▶ toContributions(snapshot) ──▶ buildRegistry(builtins, external)
  鉴权 Typed Host Action                        ◀── 用户点击 / 视图拉取（带 pluginId + generation）
```

在不预先发明 HP-21 字段名/Wire 协议的前提下，明确 Desktop 侧对接插件平台所需的四项宿主边界（闭合 `DT-NEON-F09`）：

1. **完整生命周期与 `generation` 对齐**：与 Core `PLUGIN_PLATFORM_EVOLUTION.md` §5 状态机对齐，Desktop 宿主区分 `active` / `degraded` / `disabling`（draining）/ `unavailable` / `removed`，并随每条外部贡献携带 Core 下发的 `instanceGeneration`：
   - 仅 `active` 状态允许触发新的 Typed Host Action；
   - `degraded` 在界面原地展示 Core 报告的降级原因，不静默隐藏；
   - `disabling` 期间立即禁用新触发、取消在途只读视图拉取（`AbortController`）、撤销该插件关联的 UI 事件监听，但保留在途排空状态反馈；
   - 重复 ID 冲突时内置永远胜出，外部条目被拒绝并在“设置 → 插件”写明原因。
2. **可信声明式视图的有界数据外壳（Typed Data Shell）**：针对首版 5 类可信内置渲染器（列表、表格、树、Markdown、受控表单），Desktop 宿主统一提供标准外壳：**有界条数上限、cursor 分页、手动刷新、`AbortSignal` 取消、加载保旧值、稳定错误码展示**；绝不 `eval`、不加载第三方 JS、不开未验证 iframe（`Isolated UI` 与 `Trusted Worker` 维持默认关闭）。
3. **贡献消失与持久化布局清理**：
   - 当已打开的外部视图因插件**暂时停用（`disabled`）**或**不支持的 required 贡献**消失时，保留 Tab/槽位位置并原地显示“此视图不可用：<原因>”，插件恢复后原地复原；
   - **明确清理策略**（替代原稿不可落地的“保留一个版本周期”）：当用户主动关闭该不可用 Tab，**或** Core 报告该插件进入 **`removed`（已卸载）终态**时，才从 `lcx-workbench:v2` 与 `lcx-rail-plugins` 中移除对应持久化条目；若插件未卸载仅暂时不可达，则原样保留不丢布局。
4. **焦点与无障碍连续性**：外部视图被禁用或卸载导致当前焦点所在区域消失时，焦点自动退回该容器内第一个可聚焦元素（或安全回落到主区），保持 `F6`/`⇧F6` 完整闭环。

## 7. 精简后的实施切片

| 切片 | 归属轨道 | 内容 | 门禁层级（D-L0～D-L4） | 退出条件 |
|---|---|---|---|---|
| **DT-01a（精简）** | Track A | `contributions/commands.ts` 元数据单表；`command-titles.ts` 查表；保留 `useWorkspaceCommands.ts` `switch` | **D-L1**：`tsc` + `command-titles.test.ts` + `default-keybindings.test.ts` + 命令面板/快捷键 Vitest | 50 命令标题与分类只在一处声明；无行为变化 |
| **DT-01b** | Track A | 完整 `native-menu.json` + Go `go:embed` + TS 读同文件；分离校验 12 菜单与 11 快捷键；关闭 `DT01-F01` / `DT-DR-04` | **D-L2**：Go `go test -run TestMenu .` + TS `native-menu.test.ts` 红绿验证（含独立行为断言）+ `tsc` | 菜单只在一处声明；`reset-layout` 保持无快捷键 |
| **DT-01d** | Track A | 加固版 `ContributionBoundary`（`resetKeys` + 异步错误约定 + 订阅/Monaco 模型清理）包住视图/面板/详情宿主 | **D-L1**：`tsc` + 新增边界单测（抛错隔离、切会话自动复位、卸载清理订阅与模型） | 单视图异常不再拖垮整窗且无资源泄漏 |
| **DT-01e** | Track A 衔接 | IDE 24px 状态栏（Tether 目标、调试状态、只读标记、Tether 对齐 LSP、独立光标微 Store） | **D-L2**：`tsc` + 状态栏与光标微 Store Vitest + IDE Playwright 行为/双主题代表截图 | 5 项均具真实数据源；LSP 跟随 Tether；光标移动不重渲染 `AppShell` |
| *DT-01c / DT-01f* | *已推迟* | *Settings/Panels/Timeline 外部贡献表* | *`DEFERRED` 至 `DT-06`（HP-21 落地真实外部消费者时再评估）* | — |

## 8. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01（初稿 `48a60a2`） | 建立：现状盘点、统一字段、十个贡献点、生命周期与隔离、HP-21 接缝、六个切片、`DT01-F01` |
| 2026-12-01（Neon 审核后定稿） | 精简 `DT-01a` 保留 `useWorkspaceCommands` 穷尽 `switch`；按 `DT-DR-04` 修正 `DT-01b` 完整 JSON schema 与 12-vs-11 分离反自证测试；取消/推迟无消费者 `DT-01c`/`DT-01f`；补全 `DT-01d` 复位/异步/清理协议；修正 `DT-01e` 状态栏 Tether LSP 与光标微 Store；完善 §6 插件生命周期过渡态、Data Shell 与布局清理策略 |
