# 模块 1：Application Shell — 实现记录

> 设计见 [DESIGN.md](DESIGN.md)；验收见 [ACCEPTANCE.md](ACCEPTANCE.md)。本文记录：变更、提交、测试结果、验证环境、已知问题、未完成项。

## 1. 提交

分支 `feat/desktop-2.0-workbench`（工作树 `../wt/desktop-2.0-workbench`，自 Desktop `main` @ `4a6c2f3` 分出）。**没有推送、没有合入 `main`、没有打 Tag；Core 未改动，钉住版本仍是 `v0.1.4`。**

| 提交 | 切片 | 内容 |
|---|---|---|
| `8b261f0`、`fda15e9` | — | 调研、审计与基线规格 13 份文档；实施计划的 P1 范围说明 |
| `37f6d9a` | S0 | 工作台 Store（Reducer、不变量、持久化）与键位表；纯逻辑，未接入界面 |
| `5e62ccb` | S0 | 主区 Tab、右键菜单、后退 / 前进、按项目恢复；路由由活动 Tab 派生 |
| `fd79dc2` | S0 | 统一键位与命令分发、Tab 快捷键、原生菜单与 `⌘W`、活动栏、切换项目确认、规范文档同步 |
| `fa6b389` | — | 实施记录（现已移入本文） |

## 2. S0 变更文件

新增（非测试）：

| 位置 | 文件 |
|---|---|
| `frontend/src/workbench/store/` | `types.ts`、`reducer.ts`、`persistence.ts`、`store.ts` |
| `frontend/src/workbench/commands/` | `keymap.ts`、`default-keybindings.ts` |
| `frontend/src/workbench/tabs/` | `TabStrip.tsx`、`tabs.css` |
| `frontend/src/components/primitives/` | `ContextMenu.tsx` |
| `frontend/src/app/` | `route-tabs.ts`、`tab-views.ts`、`WorkspaceTabs.tsx`、`ThreadUnavailable.tsx`、`ProjectSwitchDialog.tsx`、`WorkspaceWelcome.tsx` |
| `frontend/src/app/hooks/` | `useWorkbenchRoute.ts`、`useComposerDraft.ts`、`useKeybindings.ts`、`useProjectSwitch.ts` |

修改：`frontend/src/App.tsx`、`frontend/src/app/WorkspaceView.tsx`、`frontend/src/app/WorkspaceChrome.tsx`、`frontend/src/app/WorkspaceRouteContent.tsx`、`frontend/src/app/WorkspaceLayers.tsx`、`frontend/src/app/useWorkspaceCommands.ts`、`frontend/src/app/hooks/useSessionRuntimeState.ts`、`frontend/src/app/hooks/useSessionMaintenanceActions.ts`、`frontend/src/app/hooks/useAgentActions.ts`、`frontend/src/app/hooks/useWorkspaceController.ts`、`frontend/src/components/app-shell/AppShell.tsx`、`frontend/src/components/app-shell/WorkspaceTopbar.tsx`、`frontend/src/components/app-shell/Rail.tsx`、`frontend/src/components/app-shell/shell.css`、`frontend/src/components/primitives/Tooltip.tsx`、`frontend/src/components/primitives/primitives.css`、`frontend/src/components/primitives/icons.ts`、`frontend/src/lib/bridge.ts`、`frontend/src/lib/native-menu.ts`、`frontend/src/lib/i18n/app-copy.ts`、`frontend/src/styles/tokens.css`、`frontend/src/test/architecture.test.ts`、`frontend/src/visual/app-stub.ts`、`frontend/src/visual-main.tsx`、`frontend/visual-tests/app.spec.ts`、`menu.go`、`menu_test.go`、`main.go`，以及 `docs/interaction-spec.md`、`docs/information-architecture.md`、`docs/frontend-architecture.md`。

新增的 Wails 方法：`HideWindow()`（`menu.go`；桥接 `bridge.hideWindow`；`menu_test.go` 覆盖菜单结构）。

## 3. S0 实施记录（原 "Phase 1"）

状态：已实现并通过自动化检查的部分见 §3.1；未实现的部分见 §3.2（已分配到切片 S2–S4）；打包应用内的验收见 [ACCEPTANCE.md](ACCEPTANCE.md)。

### 3.1 已实现

| 计划项 | 实现 | 主要位置 |
|---|---|---|
| P1-1 工作台 Store | 纯 Reducer（15 种动作）、8 条不变量（每个测试步骤后检查，另有 2000 步带种子的随机序列）、无新依赖 | `frontend/src/workbench/store/` |
| P1-2 持久化与恢复 | 按项目保存到 `lcx-workbench:v1:<项目>`；256 KB 上限与逐级降级；读取时严格校验，不合法即丢弃；恢复时丢弃会话已不存在的 Tab | `frontend/src/workbench/store/persistence.ts`、`frontend/src/app/hooks/useWorkbenchRoute.ts` |
| P1-3 命令与键位 | 键位表（带上下文条件、原生菜单归属、终端焦点规则）、唯一的按键监听器、一个穷举的命令分发函数；原有三处监听器已删除 | `frontend/src/workbench/commands/`、`frontend/src/app/hooks/useKeybindings.ts`、`frontend/src/app/useWorkspaceCommands.ts` |
| P1-4 资源接入 | 路由由活动 Tab 派生；对话、新对话（固定首位）、源代码管理、上下文、Agent、插件都是 Tab；会话的"变更"是其 Tab 内的视图 | `frontend/src/app/route-tabs.ts` |
| P1-5 Tab 条 | 漫游焦点的 `tablist`、方向键 / Home / End / Delete / Shift+F10、中键关闭、固定、溢出滚动与"全部标签页"菜单、右键菜单、最近关闭（20）、运行指示与"需要注意"圆点 | `frontend/src/workbench/tabs/`、`frontend/src/components/primitives/ContextMenu.tsx` |
| P1-6 导航 | 每 Tab 的历史；工具栏的后退 / 前进（不可用时保持原位、可聚焦、不响应）；`⌘[` / `⌘]` | `frontend/src/components/app-shell/WorkspaceTopbar.tsx` |
| P1-8 活动栏 | 按钮 40×40；右侧 Tooltip；点击当前页面的按钮折叠 / 恢复侧栏 | `frontend/src/components/app-shell/Rail.tsx` |
| P1-9 原生菜单 | 新建标签页、关闭标签页（`⌘W`）、重新打开已关闭的标签页、切换面板；每个菜单项只发出一个命令；`⌘W` 在没有可关闭的 Tab 时经 `HideWindow` 隐藏窗口 | `menu.go`、`frontend/src/lib/native-menu.ts` |
| P1-10 基础组件 | `ContextMenu` | `frontend/src/components/primitives/` |
| P1-11 切换项目的确认 | 有运行时先确认，默认按钮是取消 | `frontend/src/app/hooks/useProjectSwitch.ts` |
| P1-12 规范文档同步 | `docs/interaction-spec.md`（§13 改写、新增 §14 Tabs）、`docs/information-architecture.md`、`docs/frontend-architecture.md` | — |

计划之外、因 Tab 而必须一并解决的三处：

1. **切换 Tab 不再闪现上一个对话的消息；切换后才返回的读取被丢弃**（`frontend/src/app/hooks/useSessionRuntimeState.ts`）。此前切换对话时旧消息会停留到新对话加载完成。
2. **每个对话与"新对话"Tab 各自保留未发送的输入**（`frontend/src/app/hooks/useComposerDraft.ts`）。此前全应用共用一份。
3. **对话已不存在的 Tab 显示明确的"对话不可用"状态**，而不是新建任务的输入框。

### 3.2 没有实现的（转入后续切片）

| 项 | 状态与原因 |
|---|---|
| **P1-7 设置作为 Tab** | **未实现。** 设置在没有打开项目时也必须可用，而 Tab 只存在于项目内，因此需要同一组面板的两种宿主；现有视觉测试有 40 余处依赖设置对话框。作为独立的一步更稳妥。相应地 `AC-G-01`–`AC-G-03` 未满足，快捷键的只读列表也未做 |
| Tab 的拖动排序 | 未实现（取决于 `EXP-8`）。Store 已有 `move` 动作并有测试，没有界面入口 |
| `F6` 区域循环 | 未实现；`AC-X-02` 未满足 |
| 删除对话后的说明性提示条 | 未实现：用户自己删除对话时 Tab 直接消失；`AC-T-12` 只满足了"Tab 被移除、不可重新打开"的部分 |
| "全部标签页"菜单内的搜索 | 未实现，目前是可点选的列表 |
| 关闭 Tab 后其余 Tab 保持宽度直到指针离开 | 未实现（动效规格 §3.3 的细节） |
| Tab 右键菜单里的会话动作（重命名、归档…） | 未实现；这些动作仍在侧栏的行菜单里 |
| `Skeleton`、提示条的"撤销" | 未实现：Phase 1 里没有使用它们的界面 |
| 布局按项目保存（`G-05`） | 推迟到 P4，见实施计划 §4 |

### 3.3 与基线规格不同之处（有意为之）

| 规格 | 实际 | 理由 |
|---|---|---|
| `AR-03`：状态含 `mode`、`groups`、`preview`、`layouts` | 单组、单模式子集 | 没有界面使用的状态无法验收；用到时再加并迁移（实施计划 §4） |
| 交互规格 §6.2：首位 Tab 叫"首页"，Tab 条有"新建"按钮 | 首位 Tab 叫"新对话"（它现在就是新建任务页），没有"新建"按钮 | 二者在 P1 做同一件事；P2 首页有了内容后再改名并加按钮 |
| 交互规格 §2.3：源代码管理进入 IDE 模式、Agent 页并入设置 | 都暂作为 Agents 模式下的 Tab，活动栏保持五个页面入口 | IDE 模式与设置 Tab 都还不存在 |
| 交互规格 §7.3：`⌥⌘A`、`F6`、`⌘L`、`⌘\`、`⌘P` 等 | 未加入键位表 | 对应的功能在后续阶段 |
| 交互规格 §3.3：工具栏含模式切换与资源动作区 | 只加了后退 / 前进，去掉了标题 | 模式切换在 P4 |

### 3.4 实际运行的检查

在提交 `fd79dc2` 上（本节之后的提交只改文档）：

| 检查 | 结果 |
|---|---|
| `cd frontend && npm run build`（`tsc` + Vite） | 通过 |
| `cd frontend && npm run test`（Vitest，含架构测试） | 90 个文件 / 604 个测试全部通过（基线 76 / 411） |
| `go build ./...`、`go vet ./...`、`go test -count=1 -timeout 180s ./...` | 通过（2 个包） |
| `cd frontend && npm run visual:test`（Playwright，Chromium，对着桩数据） | 117 个测试全部通过（基线 97，其中 2 个在基线上不稳定；本轮各次全量运行中未再失败） |
| `scripts/build-macos.sh` | 通过：生成并校验了 `build/local/LumenCortex Desktop.app`（arm64，Core `v0.1.4`） |
| 打包产物的 `--version` 与 `--self-check` | 通过 |

**没有运行、因此不能视为通过的：**

- **打包后的应用里的任何界面操作。** 应用没有被启动过；执行环境没有 macOS 辅助功能权限，无法操作界面。以下各项只有 Chromium + 桩数据下的证据，需要 Owner 在真实应用里确认（OWNER_CHECK）：
  1. `⌘W` 关闭 Tab；只剩"新对话"Tab 时隐藏窗口，点击 Dock 图标恢复；任何情况下都不退出（`AC-T-05`）。
  2. 原生菜单的新增项、快捷键与中英文标题（`AC-N-06`）；原生菜单接管的键在网页侧不会再触发一次。
  3. 运行中的对话：关闭其 Tab 后运行继续，重新打开能看到期间的全部消息（`AC-T-07`）——这一条需要真实的模型运行，本轮没有发起任何模型请求。
  4. 退出并重启后 Tab 恢复（`AC-P-01`）；在两个项目之间切换各自恢复（`AC-P-02`）。
  5. 终端获得焦点时，除白名单外的键都进入 Shell；中文输入法组合输入期间快捷键不误触发（`AC-N-03`、`AC-N-04`，即 `EXP-9`）。
  6. `⌃Tab` 在 WKWebView 中能被网页收到（部分系统设置会拦截）。
  7. 有运行时切换项目出现确认（`AC-A-14`）。
  8. 四个宽度、两套主题、**中文界面**下 Tab 条的观感（视觉测试用的是英文界面）；VoiceOver 对 Tab 条与菜单的朗读（`AC-X-03`）。
- 帧率、输入延迟等性能测量（`AC-M-04`、`AC-P-*` 中标 M 的条目）。
- 减少动态效果**关闭**时的动效：视觉测试全程开启了减少动态效果。

### 3.5 后续接手时需要知道的

- `frontend/src/App.tsx` 与 `frontend/src/app/WorkspaceView.tsx` 距离 350 行的架构测试上限只差 1–2 行；再往里加东西之前需要先把属性分组或把逻辑移入钩子。
- `npm run build` 会清空 `frontend/dist` 并删除被跟踪的占位文件 `frontend/dist/.keep`（既有行为）；提交前用 `git show HEAD:frontend/dist/.keep` 恢复。
- 视觉测试的桩页面默认在每次加载时清空本机偏好；需要跨加载保留 Tab 的测试用 `?tabs=keep`。
- 会话列表是 Core 返回的最近一页：恢复时不在这一页里的对话，其 Tab 会被丢弃（已在代码注释中注明）。

## 4. S1：打包应用验收探针

方法与证据见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)。

| 项 | 内容 |
|---|---|
| 新增 | `uiprobe.go`（仅 `uiprobe` 构建标记）、`uiprobe_off.go`、`uiprobe_test.go`、`probe_off_test.go`、`scripts/build-probe-macos.sh`、`scripts/ui-probe/`（`run.mjs`、`prelude.js`、`fake-model.mjs`、`window-id.swift`、`README.md`、`scenarios/smoke/`） |
| 修改 | `app.go`（启动时调用探针入口，默认构建里是空函数）、`version.go`（`--version` 仅在探针构建里带 `probe`）、`app_test.go`、`scripts/verify-macos-bundle.sh`（拒绝探针包）、`.gitignore`（`build/probe/`） |
| 测试 | 默认标记：`go vet ./...`、`go test -count=1 ./...` 通过；探针标记：`go vet -tags uiprobe ./...`、`go test -tags uiprobe -count=1 ./...` 通过；`scripts/build-probe-macos.sh` 与 `scripts/build-macos.sh` 均通过；冒烟场景 5 步通过 |
| 实现中发现并修复 | 后台窗口被遮挡时不渲染，截图无效 → 置顶 + 渲染检查（见验证文档 §5） |
| 已知限制 | 合成事件不经过 AppKit；窗口不是活动窗口。见验证文档 §4 |

## 5. S2：设置作为 Tab（已实现；打包应用验收通过）

| 项 | 内容 |
|---|---|
| 新增 | `frontend/src/components/settings/SettingsView.tsx`（导航 + 面板，Sheet 与 Tab 两种宿主共用）、`frontend/src/components/settings/ShortcutsPane.tsx`（只读的快捷键列表）、`frontend/src/app/command-titles.ts`（每个命令的标题与类别，穷举）、对应测试、`scripts/ui-probe/scenarios/m1-s2/` |
| 修改 | `frontend/src/components/settings/SettingsSheet.tsx`（变为薄的 Sheet 外壳）、`frontend/src/app/WorkspaceLayers.tsx`（经 Portal 把设置页渲染进主区，并保持挂载）、`frontend/src/app/workspace-route.ts`、`route-tabs.ts`、`tab-views.ts`、`useWorkspaceCommands.ts`、`WorkspaceRouteContent.tsx`、`WorkspaceChrome.tsx`、`WorkspaceView.tsx`、`frontend/src/components/app-shell/AppShell.tsx`、样式、文案、`docs/interaction-spec.md` §14 |
| 自动化测试 | `tsc` 通过；Vitest 93 个文件 / 621 个测试通过；Go `build` / `vet` / `test` 通过；Playwright 视觉测试上一次全量为 130 通过（之后只增删了测试代码，未重跑全量） |
| 打包应用验收 | `m1-s2` 场景 8 / 8 步通过（提交 `0afe945` 上）：欢迎页上设置仍是 Sheet；打开项目后设置是 Tab；面板切换与后退；快捷键面板；经菜单命令关闭再重新打开；560 宽。首次运行时步骤 07 失败，定位为**场景脚本的错误**：它等待设置区域从 DOM 消失，而设置视图按设计在关闭 Tab 后仍保持挂载（只是隐藏）；改为检查可见性 |
| 未验证 | 重启后设置 Tab 及其面板的恢复；Provider / 扩展面板在 Tab 宿主里的宽度是否不窄于 Sheet |
| 已知的设计差异（待写回设计文档） | 欢迎页在视觉测试桩里无法到达（桩会自动重新打开最近的项目），因此 Sheet 宿主没有视觉测试，由 Vitest 与探针证据代替；760 px 的内容列上限不作用于 Provider 布局 |

## 6. R1 / R2：Tab 移入标题行；圆角加大（Owner 反馈）

设计见 [DESIGN.md](DESIGN.md) §4。提交 `0afe945`（移动与圆角）、其后的修正提交（Tab 宽度、"＋"图标、拖拽区）。

| 项 | 内容 |
|---|---|
| 新增 | `frontend/src/components/app-shell/PageBar.tsx`（主区顶部、仅对话 Tab 显示：父对话、运行位置、停止 / 继续、对话｜变更） |
| 修改 | `frontend/src/components/app-shell/AppShell.tsx`、`WorkspaceTopbar.tsx`（只剩后退 / 前进、Tab、右侧按钮）、`shell.css`、`frontend/src/workbench/tabs/TabStrip.tsx`、`tabs.css`（胶囊样式、"＋"按钮、按内容定宽）、`frontend/src/app/WorkspaceChrome.tsx`、`WorkspaceTabs.tsx`、`frontend/src/styles/tokens.css`（圆角 6 / 8 / 10 / 14 / 18 / 16 / 20，删除 `--tabstrip-h`）、若干样式里的字面量圆角、`docs/design-system.md` §5、视觉测试与两个探针场景里随之移动的选择器 |
| 自动化测试 | `tsc` 通过；Vitest 93 个文件 / 621 个测试；Playwright 130；Go `build` / `vet` / `test` 通过 |
| 打包应用验收 | `m1-s0` 26 / 26（移动后与修正后各跑一次）、`m1-s2` 8 / 8。人工查看的截图：标题行里的 Tab 胶囊与"＋"、对话 Tab 下方的页面栏、560 宽、浅色主题、设置 Tab |
| 审阅中发现并修复 | Tab 在空的标题行里仍停在最小宽度（标题被截成 "probe t…"）；"＋"按钮与"新对话"Tab 用了同一个图标；Tab 没有显式排除出窗口拖拽区 |
| 未验证 / 待 Owner 确认 | 在真实应用里用鼠标拖动标题行空白处移动窗口、拖动 Tab 不移动窗口（探针发不出真实的鼠标拖动）；圆角的嵌套关系只抽查了 Composer、分段控件、菜单、抽屉、Inspector 卡片 |

## 7. R3 与 S3

这两个切片的实现没有在本文逐文件记录。设计按实现回填在 [DESIGN.md](DESIGN.md) §5（R3）、§6（S3）；提交列在 [../IMPLEMENTATION_ROADMAP.md](../IMPLEMENTATION_ROADMAP.md) §2；打包应用验收在 [ACCEPTANCE.md](ACCEPTANCE.md) §3.3、§3.4；独立审核的发现与修复在 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md)。

## 8. S2-R：设置重构（`RC-CHG-05`、`RC-DEL-03`）

设计见 [DESIGN.md](DESIGN.md) §7；验收见 [ACCEPTANCE.md](ACCEPTANCE.md) §3.5。

| 项 | 内容 |
|---|---|
| 提交 | `f8a3bbb`（第 1 部分：`DraftStore`、保存条、未保存标记；`M1-L10` 根治）、`b49ccd6`（第 2 部分：注册表与搜索、作用域标签、分组导航；智能体与插件移入设置，活动栏只留工作入口）、`48eec47`（探针：停放窗口的显示器选择；`m1-s2r` 场景 18 步）、`5f5bc78`（场景：英文查询、切换分页后再 `⌘W`）、`cde37e6`（首页提问的字号）、`9290fa7`（Playwright："管理智能体…"、Provider 表单的草稿；失败时保留 trace）、`c88501f`（协议名"OpenAI Compatible"，`M1-L11`），以及本节所在的文档提交（场景步骤 19–22、截图、验收记录） |
| 新增 | `components/settings/`：`draft-store.ts`、`DraftBar.tsx`、`draft-bar.css`、`unsaved-panes.ts`、`settings-registry.ts`（及测试）、`SettingsSearch.tsx`、`SettingsNav.tsx`、`SettingsPaneBody.tsx`、`ScopeTag.tsx`、`useSettingsReveal.ts`；`scripts/ui-probe/scenarios/m1-s2r/` |
| 删除 | 活动栏的插件页：`components/plugins/PluginsPage.tsx`、`usePluginsPage.tsx`、`plugins-page.css` 及其测试。功能并入"设置 > 插件"（`PluginsPane.tsx`） |
| 修改 | 8 个草稿编辑器接入 `DraftStore`：并发数（`SettingsPanes.tsx` 的 `ConcurrencySection`）、Provider 与模型表单和高级 JSON（`useProviderSettingsController.ts`、`ProviderForms.tsx`）、智能体（`AgentsPage.tsx`、`AgentEditor.tsx`）、工具权限（`ToolPermissionsPanel.tsx`）、MCP（`useMCPWorkspaceController.ts`、`MCPWorkspacePanel.tsx`）、技能（`useSkillsController.ts`、`SkillEditor.tsx`）。设置的外壳：`SettingsView.tsx`、`SettingsSheet.tsx`、`PluginsPane.tsx`。活动栏：`Rail.tsx`、`lib/rail-plugins.ts`。输入框的智能体菜单："管理智能体…"（`Composer.tsx`、`MenuPicker.tsx`）。Store 的 `retarget`（`reducer.ts`、`types.ts`）与路由（`route-tabs.ts`、`tab-views.ts`、`workspace-route.ts`）。键位 `settings.search`（`default-keybindings.ts`）。未保存圆点：`TabStrip.tsx`、`EditorTabs.tsx`。首页提问的字号：`new-task-composer.css`。文案 `app-copy.ts`；视觉测试桩 |
| 自动化测试 | 2026-11-26，本节所在提交的代码：`tsc` 通过；Vitest 109 个文件 / 763 个测试；Vite 构建通过；Playwright 全量见 [ACCEPTANCE.md](ACCEPTANCE.md) §3 的执行记录。新增的确定性测试：草稿跨卸载与跨项目（`ConcurrencySection.test.tsx`）、跨分页与关闭（`SettingsSheet.test.tsx`）、注册表每项的锚点都在分页上（同上）与排序和查询归一化（`settings-registry.test.ts`）、组字期间回车不打开结果（`SettingsSheet.test.tsx`）、MCP 表单跨启动保留与"保存后已停止"（`ExtensionsWorkspace.test.tsx`）、草稿里没有密钥（`ProviderCredentialSection.test.tsx`、`ProviderSettingsPanel.test.tsx`）、活动栏没有配置页（`Rail.test.tsx`）、"管理智能体…"（`ThreadComposer.test.tsx`；Playwright 端到端）、旧的智能体 / 插件 Tab 换成设置 Tab（`route-tabs.test.ts`）、Provider 表单跨分页与关闭（Playwright，`AC-G-03`） |
| 打包应用验收 | `m1-s2r` 22 / 22（`2026-11-27T01-51-20Z`，探针包 `c88501f`），按键都是经 AppKit 的真实按键；步骤 1–18 第一次在 `48eec47` 上 18 / 18，同一探针包上其余 6 个场景的回归全部通过（[ACCEPTANCE.md](ACCEPTANCE.md) §3、§3.5） |
| 实现中发现并修复 | ① 探针：窗口停放在另一应用的全屏 Space 所在的显示器上时不被渲染，08:06 的运行停在渲染检查（`48eec47` 修复；失败的运行保留在 [../verification/runs/](../verification/runs/README.md)）。② 首页提问仍用 `--text-display`，违反 [../DESIGN_SYSTEM.md](../DESIGN_SYSTEM.md) §7（24 只给欢迎页的产品名），改为 `--text-xl`（DESIGN §7.6，`cde37e6`）。③ `M1-L10` 的红 / 绿见 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md)。④ 协议选项名"[OI] Compatible"（`M1-L11`，`c88501f`）。⑤ 场景脚本：步骤 20 起初把一直挂载、位于隐藏图层下的 OMP 导入 Sheet 计为确认框，改为只计屏幕上可见的对话框 |
| 与提交说明不符之处 | `b49ccd6` 的说明写"第二次 Esc 离开搜索框"。实际行为（也是 DESIGN §7.7）：Tab 宿主里没有查询时 `Esc` 不做事，焦点留在搜索框；Sheet 宿主里关闭 Sheet。Chromium 中核对（2026-11-26：两次 `Esc` 后焦点仍在搜索框、设置 Tab 仍选中）；打包应用只断言了设置 Tab 仍打开（`m1-s2r/08`） |
| 有意的取舍 | 重新打开的设置 Tab 从"通用"开始，不跳到有草稿的分页：导航上的圆点指出草稿在哪里。关闭设置 Tab 不弹确认：草稿不随 Tab 丢失，没有东西可放弃（`AC-G-03` 的预期据此修订，见验收 §3.5） |
| 未验证 | 输入法组字只有 jsdom 测试；VoiceOver 对未保存标记与作用域标签的朗读；MCP 表单在真实 Server 启停时保留修改（只有组件测试，探针没有 MCP Server）；退出应用时草稿丢失前的确认（`AC-I-16`，P5，未实现） |
| 已知限制 | MCP、技能、工具权限的保存仍是后写覆盖：应用外的修改会被设置里的保存覆盖，没有冲突提示（`AC-G-06` 的其余部分；MCP 与技能的写入在 Core，Core 的接口没有摘要参数） |

## 9. S4：命令面板提供者、`F6`、重置布局、All Tabs 过滤、关闭锁宽

设计见 [DESIGN.md](DESIGN.md) §8；验收见 [ACCEPTANCE.md](ACCEPTANCE.md) §3.6。

| 项 | 内容 |
|---|---|
| 提交 | `788ec9e`（Tab：All Tabs 过滤、关闭锁宽、共用的查询归一化）、`735826a`（外壳：转到文件并入命令面板、前缀、设置项与最近使用、`F6` / `⇧F6`、重置布局、原生菜单项）、`d4ed883`（Playwright `shell-s4.spec.ts` 与探针场景 `m1-s4`）、`18d1072`（DESIGN §8），以及本节所在的文档提交（验收记录、运行记录、探针说明） |
| 新增 | `workbench/tabs/AllTabsPopover.tsx`、`workbench/tabs/useCloseWidthLock.ts`、`lib/search-text.ts`、`app/focus-regions.ts`（及测试）、`components/settings/settings-reveal-request.ts`；`visual-tests/shell-s4.spec.ts`；`scripts/ui-probe/scenarios/m1-s4/` |
| 删除 | `components/ide/QuickOpen.tsx`：转到文件成为命令面板的一个入口（同一个覆盖层，不同的默认提供者） |
| 修改 | `CommandPalette.tsx`（提供者、前缀、分组、`data-autofocus`）、`useWorkspaceCommands.ts`（`resetLayout`、两个 `F6` 命令、面板的打开方式）、`WorkspaceLayers.tsx`、`AppShell.tsx`、`TabStrip.tsx`（锁宽、All Tabs 弹出层、按钮的焦点返回）、`tabs.css`、`overlays.css`、`layout-preference.ts`（`defaultLayoutPreference`）、`default-keybindings.ts`（`F6` 可在终端里用）、`settings-registry.ts` 与 `SettingsSearch.tsx`（归一化移到 `search-text.ts`）、`SettingsView.tsx`（接收"定位到某项"）、`Rail.tsx` 与 `ActivityBar.tsx`（`data-region`）、`menu.go`（视图 > 重置布局）、`native-menu.ts`、`bridge.ts`、`app-copy.ts`；探针的 `native-input.swift`（`F6` 键码 97 与 fn 修饰） |
| 自动化测试 | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §3.6。新增的确定性测试：面板的分组、两种语言、最近使用、只呈现最新一次查询、前缀切换、`Esc` 的焦点返回（`CommandPalette.test.tsx`）；区域顺序、跳过不可见区域、回到上次的元素（`focus-regions.test.ts`）；重置只动前台工作区（`useWorkspaceCommands.test.tsx`）；All Tabs 的过滤、无匹配、`↩`、`Esc`、点击未使按钮获得焦点时的返回，锁宽的左右宽度、连续关闭、带过渡解除、键盘关闭与新 Tab 不锁（`TabStrip.test.tsx`） |
| 打包应用验收 | `m1-s4` 14 / 14（`2026-11-27T03-15-25Z`，探针包 `18d1072`，工作树干净）；同一探针包上其余 7 个场景全部通过 |
| 实现中发现并修复 | ① **命令面板 `Esc` 后焦点丢失**（打包应用步骤 04）：输入框用 React 的 `autoFocus`，在提交阶段就获得焦点，焦点陷阱随后记下的"打开前的位置"是输入框自己。jsdom 里同样可复现：Vitest 先红（焦点没有回到打开面板的按钮）后绿。改为焦点陷阱按 `data-autofocus` 聚焦。② **All Tabs `Esc` 后焦点没回到按钮**（步骤 13）：macOS 的 WebKit 点击按钮不使按钮获得焦点，弹出层记下的"打开时的焦点"不是按钮。Vitest 用不聚焦的点击复现（先红后绿），改为由按钮的点击事件记下按钮并传给弹出层。③ All Tabs 的过滤框在 WebKit 里不获得焦点：弹出层定位前不可见，`autoFocus` 落空；改为定位后聚焦。④ 滚动中的 Tab 条关闭时滚动位置被浏览器夹回（820 宽滚到最末：340→240，全部 Tab 右移 100px）：末尾补一段关闭前算好的空白。⑤ 探针场景：对不活动窗口的第一下点击只会激活窗口，需要按下的真实点击与拖动前都先点一下标题行的拖动区（同 `m1-s3/04`）；步骤 11 的"选中的 Tab"限定在标题行的 Tab 条里（隐藏的 IDE 也有选中的编辑器 Tab） |
| 有意的取舍 | 跳到行（`:`）与符号（`@`）不提供：编辑器在 `CORE-REQ-02` 之前不显示内容，IDE 的检出还没有自己的语言服务（DESIGN §8.2、§8.7）。重置布局没有快捷键（DESIGN §8.4）：它不常用，误按会丢掉调好的宽度 |
| 未验证 | 真实窗口中浮层的毛玻璃（快照不画，[../verification/UI_PROBE.md](../verification/UI_PROBE.md) §4）；"指针不动、连续真实点击"关闭（打包应用只验证了锁定后的几何）；`F6` 从终端里；输入法组字下的面板与过滤框（只有 jsdom 测试） |
| 独立审核之后（2026-11-27） | 审核 PASS WITH FIXES（[../reviews/s4/REVIEW.md](../reviews/s4/REVIEW.md)）。审核者的两个修复 `1d69027`（`S4-IR-F01`）、`06fbf7a`（`S4-IR-F02`）已在本分支，审核要求的打包应用步骤加为 `m1-s4/15–20`。两个需要设计决定的观察项由设计负责人决定并实现：`S4-IR-O01` → `f1b8fd5`（转到文件的结果在路上时 `↩` 等它到达，DESIGN §8.2）；`S4-IR-O03` → `38396fa`（弹出层不是覆盖层：新的 `useLightDismiss` 让 All Tabs、锚定弹出层、选择框、上下文菜单、项目菜单在焦点离开时关闭，替换五份各自的"外部按下"监听；DESIGN §8.3），打包应用步骤 `m1-s4/21–22`。实现中的两处连带：上下文菜单的关闭监听须先于焦点返回清理，否则还给打开者的焦点会再关一次；Tab 菜单打开时须撤销"等下一次渲染再聚焦活动 Tab"，否则它把焦点拉出菜单、菜单随即关闭（Vitest 红后绿） |

## 10. S5：Shell 范围的动效逐项核对与帧测量

设计见 [DESIGN.md](DESIGN.md) §9；验收见 [ACCEPTANCE.md](ACCEPTANCE.md) §3.7。

| 项 | 内容 |
|---|---|
| 提交 | `c852e17`（外壳：`InspectorFrame` 固定顺序、`.rail-top` 淡入、侧栏只靠宽度）、`7f72850`（Tab：注意圆点与落点线的出现）、`a2ed26c`（对话：已显示过的历史不重播）、`eb6484d`（全部样式表写明曲线，架构测试 `AC-M-01`；提交说明写"30-odd"，实际是 42 处没有曲线、8 处进入曲线不对）、`be2a847`（探针的帧测量与场景 `m1-s5`），以及本节所在的文档提交 |
| 新增 | `components/thread/drawn-messages.ts`（`useSettledThrough`）与测试；`components/app-shell/InspectorFrame.test.tsx`；`scripts/ui-probe/scenarios/m1-s5/`；探针 `probe.frames`、`probe.motion`、指令 `// @shown` |
| 修改 | `InspectorFrame.tsx`；`shell.css`、`tabs.css`、`thread.css`；`MessageItem.tsx`、`WorkGroup.tsx`、`ThreadWorkspace.tsx`；其余 12 个样式表只改曲线（`base.css`、`overlays.css`、`composer.css`、`context.css`、`ide.css`、`inspector.css`、`primitives.css`、`review.css`、`scm.css`、`draft-bar.css`、`plugins.css`、`sidebar.css`），`inspector.css` 的分页内容（`.tp-pane`）另从 `--dur-base` 改为 `--dur-fast`（规格 §3.7 的主体与分页切换）；`architecture.test.ts`；`run.mjs`、`prelude.js` |
| 自动化测试 | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §3.7。新增的确定性测试：切换工作区时右侧栏不产生 DOM 移动（`InspectorFrame.test.tsx`，先红后绿）；历史读一次并保持、之后到达的仍浮入、同一视图换对话时重新读取（`drawn-messages.test.ts`）；样式表的时长、曲线、进入 / 退出曲线与尺寸过渡白名单（`architecture.test.ts`，在 `758c403` 上 50 处红） |
| 打包应用验收 | `m1-s5` 5 / 5（`2026-11-27T04-28-33Z`，探针包 `be2a847`）；同一探针包上其余 8 个场景全部通过。`AC-M-04` 的超出项见验收 §3.7 |
| 实现中发现并修复 | ① **模式切换时后面的工作区重播进入动画**：诊断场景列出切换后一帧所有在跑的动画，后面的工作区里有 Inspector 的 `inspectorEnter`、终端分页与活动 Tab 的 `fade-in`。原因是 `InspectorFrame` 把前台视图放在数组第一位：React 保留两个实例，但每次切换都把一个节点移到另一个之前，WebKit 对重新插入文档的元素重播 CSS 动画。改为按工作区固定顺序。探针在修复前的包上红（`…04-12-56Z`），修复后绿。② **侧栏的整块淡入淡出**：WKWebView 里每帧重绘整个侧栏；一次性诊断（未归档，`S5-IR-O04`）测得去掉后运动中的慢帧从每轮 1–9 个降到 0–1 个。③ **切回对话 Tab 时历史重新浮入**：视图重新挂载、消息重新读取，`rise-in` 每次都播。探针步骤 `m1-s5/03` 在审核后改为等消息画出再采样（`S5-IR-O01`），在撤掉修复的包上红（`2026-11-27T05-12-21Z-m1-s5-red`），在修复后的包上绿（`…05-12-56Z-m1-s5`）。④ `ThreadWorkspace.tsx` 超过 350 行的组件上限（361）：判断逻辑移进 `useSettledThrough`。⑤ 探针：停放的窗口只有一窄条在屏幕内，WebKit 可能只画可见的分块，测帧的步骤用 `// @shown` 把窗口整个移进屏幕 |
| 有意的取舍 | 终端随容器重算而不是过渡结束后一次（规格 §5 修订）：结束后一次会在侧栏展开的 200 ms 里裁掉右侧列。帧预算分"响应"与"运动中"两段判定（DESIGN §9.2）。活动栏切换侧栏视图用 `--dur-fast`（规格 §3.9）。场景把超出帧预算记在 `budget` 而不判失败：帧时间随机器负载变化，判定写在验收记录 |
| 已知未达标 | IDE 里终端打开时开合侧栏，每次约第 55 ms 一帧 21–41 ms（DESIGN §9.3，P3，评分 28）。终端关闭时没有；Agent 面板开合同样改变终端宽度却没有。没有分离出机理 |
| 未验证 | 活动窗口与 ProMotion 下的节奏与观感；WKWebView 下的减少动态效果（只有 Chromium）；过渡中打断与拖动期间的帧（`AC-M-05`、`AC-M-06`）。前两项列入 Owner 清单（验收 §4 第 13、14 条） |

## 11. 之后的切片

（随实现补充。）
