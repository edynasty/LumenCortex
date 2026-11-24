# LumenCortex Desktop 2.0 — 审计、设计规格与实施记录

> **状态：设计规格已完成；Owner 指示"设计完直接实现"，Phase 1（工作台基础）按本目录的规格实施，记录见 §11。**
> 需要 Owner 决定的事项列在 [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md)：阻塞 Phase 1 的几项按文中的建议值执行并已标注，可被推翻；涉及 Core 发版、新增第三方依赖、改变 Core 公开契约的事项**没有**执行，仍等待明确授权。
> 本目录是对《LumenCortex Desktop 2.0 产品、UI/UX、交互、动效与技术架构详细设计基线》（下称"原设计"）的独立研究、代码核实与修订结果。

## 1. 任务与边界

| 项 | 内容 |
|---|---|
| 任务 | 主审计 Agent：Devin 实际产品调查 + LC 代码核实 + 原设计 21 项评审 + 修订后的详细设计 |
| 执行日期 | 2026-11-24 |
| 实际执行模型 | Devin CLI，模型路由显示为 **Fusion（Claude Fable 5.2 Max + Claude Haiku 5.5 Medium）**。原计划写的是 "Opus 5.5"；本报告不声称由 Opus 执行 |
| 不在本轮范围 | 独立 UX 审核（`DESKTOP_UX_INDEPENDENT_REVIEW.md`，由第二个 Agent 另行完成）、最终架构复核（第三个 Agent）。Owner 随后指示设计完成后直接实现，因此这两步尚未进行；它们的结论可能要求修订本目录与已实现的 Phase 1 |
| 原始需求存档 | 本会话的用户消息全文；评审所指的"原设计"章节号（§1–§18、一–十）均指该消息 |

## 2. 基线（所有 `文件:行号` 引用都以此为准）

| 仓库 | 分支 / HEAD | 工作区状态 |
|---|---|---|
| LumenCortex-Desktop | `main` @ `4a6c2f3ebae95f7832f32f2bcac3471047fae508`（领先 `origin/main` 1 个提交） | 既有未提交改动：`AGENTS.md`、`README.md`、`docs/architecture.md`（修改）、构建产物目录下的占位文件（删除），以及若干未跟踪文件。**`frontend/src` 与全部 `*.go` 与 HEAD 一致**，因此源码行号可复现 |
| LumenCortex-Core（HEAD） | `main` @ `ef10ca7c8e8031e75fdf27f449924b8254f0e2bb` | 仅 `AGENTS.md` 有改动。**审计期间 Core `main` 前进了 9 个提交到 `b21049c`（均为文档合并）**；本目录的 `core@HEAD` 一律指 `ef10ca7`，可用 `git show ef10ca7:<路径>` 复现 |
| LumenCortex-Core（Desktop 钉住版本） | tag `v0.1.4` = `42ee23424f8cfd3bfdcee4b1c9270bcb9bac6dba` | `go.mod:7` `github.com/edynasty/LumenCortex v0.1.4`，无 `replace`、无 `go.work` |
| LumenCortex-Desktop（未合入的集成分支） | `integ/harness-final-desktop-20261111` @ `27880d8` | 领先 `main` 42 个提交，未合入、未发布；已桥接多项 Core HEAD 能力。本目录**没有**审计它的代码，只记录其存在与范围（`CS-25`） |
| Devin Desktop（本机） | `/Applications/Devin.app` 3.14.30833（`product.json` 日期 2026-11-20） | 仅被动观察，未发送任何输入 |

引用写法约定：

- Desktop 仓库内路径直接写相对路径，例如 `frontend/src/components/app-shell/AppShell.tsx:25-30`。
- Core 写 `core@HEAD:路径:行` 或 `core@v0.1.4:路径:行`。**两者差 470 个提交，能力差异极大，任何结论都必须注明版本。**
- Devin 官方资料写 `[CL vX.Y.Z]`（官方 Changelog 对应版本条目）或 `[DOC 页面名]`（`docs.devin.ai/desktop/...`）。

## 3. 证据等级

| 标记 | 含义 |
|---|---|
| **[FACT]** | 可复现的事实：源码行、命令输出、官方文档/官方 Changelog 原文 |
| **[OBS]** | 本机 GUI 的实际观察（本轮只有被动截图与帧差，无交互操作） |
| **[INF]** | 由事实推出的推断，写明前提 |
| **[REC]** | 建议，不是事实 |
| **BLOCKED** | 无法在本轮核实，写明阻塞原因与解除条件 |
| **UNKNOWN** | 证据不足，不作判断 |

评审裁决：`ACCEPT` / `ACCEPT_WITH_CHANGE` / `REJECT` / `NEEDS_EXPERIMENT` / `UNKNOWN`。

## 4. 文档索引与阅读顺序

| # | 文档 | 回答什么 |
|---|---|---|
| 1 | [DEVIN_PRODUCT_RESEARCH.md](DEVIN_PRODUCT_RESEARCH.md) | Devin 的产品结构、官方证实的能力、原设计中 Devin 事实的逐条核对 |
| 2 | [DEVIN_INTERACTION_AUDIT.md](DEVIN_INTERACTION_AUDIT.md) | 26 个调查步骤的逐项记录（官方 / 观察 / BLOCKED） |
| 3 | [DEVIN_VISUAL_AND_MOTION_AUDIT.md](DEVIN_VISUAL_AND_MOTION_AUDIT.md) | 视觉结构与动效的可验证部分 |
| 4 | [LC_DESKTOP_CURRENT_STATE_AUDIT.md](LC_DESKTOP_CURRENT_STATE_AUDIT.md) | LC Desktop 与 Core 的真实实现，15 项重点核查 |
| 5 | [LC_DESKTOP_FEATURE_GAP_MATRIX.md](LC_DESKTOP_FEATURE_GAP_MATRIX.md) | 原设计每项能力 × Desktop 现状 × Core v0.1.4 × Core HEAD × 差距 |
| 6 | [LC_DESKTOP_DESIGN_REVIEW.md](LC_DESKTOP_DESIGN_REVIEW.md) | 21 项裁决、五组挑战问题、设计补充 |
| 7 | [LC_DESKTOP_ARCHITECTURE_REVISIONS.md](LC_DESKTOP_ARCHITECTURE_REVISIONS.md) | 修订后的技术架构、事件模型、文件同步、编辑器选型、数据结构、API 对照 |
| 8 | [LC_DESKTOP_DETAILED_INTERACTION_SPEC.md](LC_DESKTOP_DETAILED_INTERACTION_SPEC.md) | 页面 IA、组件树、状态机、Tab 生命周期、快捷键、各状态、响应式 |
| 9 | [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md) | 动效 Token、逐场景参数、实现规则、验收方法 |
| 10 | [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md) | 分阶段实施、依赖、涉及文件、每阶段门禁 |
| 11 | [LC_DESKTOP_ACCEPTANCE_CRITERIA.md](LC_DESKTOP_ACCEPTANCE_CRITERIA.md) | 视觉 / 交互 / 真实业务三层验收与 20 个场景脚本 |
| 12 | [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md) | 需要 Owner 决策的事项、选项、后果、建议 |

统一编号：`CS-`（现状核查项）、`G-`（差距）、`DR-`（设计评审裁决）、`AR-`（架构修订）、`CORE-REQ-`（需要 Core 提供的能力）、`ADP-`（Desktop 适配层工作）、`EXP-`（实验）、`OD-`（Owner 决策）、`AC-`（验收条目）。

## 5. 与仓库既有规范文档的关系

Desktop 仓库已有一套生效中的规范：`docs/design-system.md`、`docs/motion-design.md`、`docs/interaction-spec.md`、`docs/information-architecture.md`、`docs/frontend-architecture.md`、`docs/screen-specs.md`、`docs/product-requirements.md`、`docs/ui-product-blueprint.md`。

- 本目录**不替换**这些文档；在 Owner 冻结之前，它们仍是当前产品的契约。
- 原设计与既有规范存在多处直接冲突（见 [LC_DESKTOP_DESIGN_REVIEW.md](LC_DESKTOP_DESIGN_REVIEW.md) §2"与既有规范的冲突清单"）。每一处都需要 Owner 明确选择"修订既有规范"或"修订 2.0 设计"，见 `OD-14`。
- 冻结后的同步方式：在 Phase 1 的第一个提交里把被取代的章节改写并指向本目录，避免出现两套并存的事实来源。

## 6. 本轮实际执行的检查

| 检查 | 结果 |
|---|---|
| `EXP-1`：以临时 `GOWORK`（位于 `/tmp`，不触碰两个仓库）用 Core HEAD 编译 Desktop 的 `./internal/backend` | **失败，1 个编译错误**：`internal/backend/lsp.go:40:9`，`engine.LSPStatus` 在 HEAD 返回 `[]runtime.LSPServerStatus`。说明升级钉住版本不是源码兼容的 |
| `EXP-2`：Devin 窗口被动截图 1 帧 + 连续 14 帧帧差 | 取得 Agents 视图的区域结构与"运行中"指示的循环动画证据；截图保存在 `/tmp`，未入库 |
| 两个 Core 版本的公开 `Engine` 方法集合比对 | v0.1.4：90 个；HEAD：242 个；删除 0 个，新增 152 个 |
| Devin 官方文档 22 页与官方 Changelog 全文下载后按主题检索 | 见研究文档的引用 |
| 文档内 `文件:行号` 引用与 Mermaid 语法的机械核对 | 见 §8 |
| 实施前的基线健康检查（Desktop `main` @ `4a6c2f3`，未改动任何代码） | `npm run build` 通过；`npm run test` 76 个文件 / 411 个测试全部通过；`go build ./...`、`go vet ./...` 通过；`go test -count=1 ./...` 2 个包通过；`npm run visual:test` 97 个中 95 个通过，2 个失败（`visual-tests/app.spec.ts:199` 终端停靠区拖动、`visual-tests/app.spec.ts:1068` 命令面板关闭），这两个单独重跑通过——**基线上就存在的、与顺序或时序有关的不稳定测试**，不是本次改动引入 |

**设计阶段没有执行的检查**：任何 Devin GUI 交互操作、任何运行时行为验证、Wails 打包构建。实施阶段的检查见 §11。

## 7. 限制与未核实事项

1. **Devin GUI 交互调查为 BLOCKED。** 本机唯一的 Devin 实例正承载 Owner 的在线会话（包含执行本任务的会话），且当前进程链没有 macOS 辅助功能权限（`AXIsProcessTrusted=false`），无法也不应注入点击与按键。26 个调查步骤中凡需要操作的，都以官方文档为依据并标注 BLOCKED，解除条件见 `OD-16`。
2. **Devin 的动效时长、缓动曲线、精确像素尺寸没有任何官方公开数据。** 本目录的动效参数全部是 LC 自己的设计值，不是"Devin 的数值"。
3. **Core HEAD 的行为兼容性未验证**，只验证了一次编译。
4. 所有"现有代码在运行时会怎样"的陈述都来自阅读源码，未在运行的应用中复现；涉及此类陈述处均已注明。
5. 第三方站点（devincentral、apidog、producthunt 等）未被用作产品事实来源。
6. **未合入的集成分支没有被审计**（`CS-25`）。现状审计、差距矩阵中"Desktop 未桥接"的陈述都针对 `main`。
7. **独立 UX 审核与最终架构复核没有进行**（原计划的第 2、4 步）。本目录的结论只经过作者自己的核对与机械检查。

## 8. 机械核对记录

脚本保存在仓库之外（`/tmp/lc-redesign/verify/`，不入库）：`check_docs.py` 检查引用与交叉引用，`check_mermaid.mjs` 用 mermaid 12.3.0 解析每个图。最后一次运行（全部 13 个文档）的结果：

| 检查 | 结果 |
|---|---|
| `路径:行号` 引用（含 `core@HEAD`、`core@v0.1.4`、省略文件名的续写） | 204 处，全部解析到存在的文件且行号在范围内。`core@HEAD` 按基线提交 `ef10ca7` 读取 |
| 不带行号的路径引用 | 167 处：142 处存在；24 处是规格中**提议新建**的模块（预期不存在）；1 处是本文对一个已删除占位文件的描述（已改写） |
| Mermaid 图 | 10 个，全部解析通过 |
| 文档间链接 | 51 处，全部指向存在的文件 |
| 编号（`CS-` `G-` `DR-` `AR-` `CORE-REQ-` `ADP-` `EXP-` `OD-` `AC-` `C-`） | 定义 375 个；被引用但未定义的 0 个；重复定义 0 个 |
| `交互规格 §N` 引用 | 49 处，全部对应到存在的章节 |

第一次运行发现 9 处问题（Core 路径漏写 `core@HEAD:` 前缀 8 处、对已删除文件的引用 1 处），均已修正。**机械核对只证明引用存在、行号在范围内，不证明引用的内容支持所在的论述**；后者由作者在撰写时逐条阅读源码保证，没有第二人复核。

`CS-25` 加入之后未重新运行脚本；它引用的路径位于另一条分支上，文中已注明。

## 9. 提交状态

| 项 | 内容 |
|---|---|
| 工作树 | `../wt/desktop-2.0-workbench`（相对 Desktop 仓库；Desktop 主工作区未被改动） |
| 分支 | `feat/desktop-2.0-workbench`，自 `main` @ `4a6c2f3` 分出 |
| 提交 | `8b261f0` 设计文档 13 份 · `fda15e9` 实施计划的 P1 范围说明（其提交说明里提到的 `CS-25` 实际已包含在 `8b261f0` 中）· `37f6d9a` 工作台 Store 与键位表 · `5e62ccb` 主区 Tab · `fd79dc2` 统一键位、原生菜单、活动栏、切换项目确认、规范文档同步 · 本节所在的提交 |
| 推送 / 合并 / 发布 | **都没有**。没有推送到远端，没有合入 `main`，没有打 Tag |
| Core | 未改动；钉住版本仍是 `v0.1.4` |
| 工作树里的未跟踪文件 | `build/darwin/Info.plist`、`frontend/package.json.md5`、`frontend/wailsjs/`：`scripts/build-macos.sh` 的生成物（Desktop 主工作区里同样存在且未跟踪），未提交 |

## 10. 仍需要的后续步骤

1. Owner 阅读 [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md) 并答复 §3 的最小集合；推翻任何"按建议执行"的事项都是允许的，成本已逐项注明。
2. **在打包后的应用里做 Phase 1 的人工验收**（§11.4 的 OWNER_CHECK 清单）。这一步没有任何自动化证据可以替代。
3. 独立 UX 审核（审核者不应先读本目录的结论性章节，以免锚定）与最终架构复核——原计划中的两步，尚未进行。
4. Owner 审议并整合 `integ/harness-final-desktop-20261111`，连同 Core 发版（`OD-01`、`CS-25`）。它与本分支改动同一批 Shell 文件，合并需要人工处理。
5. Phase 1 余下的项（§11.2）与 Phase 2 起的各阶段，按 [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md) 进行。

## 11. 实施记录：Phase 1（工作台基础）

状态：**已实现并通过自动化检查的部分见 §11.1；未实现的部分见 §11.2；没有做人工验收（§11.4）。** Phase 1 因此**不能**被称为"已验收"。

### 11.1 已实现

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

### 11.2 Phase 1 中没有实现的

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

### 11.3 与规格不同之处（有意为之）

| 规格 | 实际 | 理由 |
|---|---|---|
| `AR-03`：状态含 `mode`、`groups`、`preview`、`layouts` | 单组、单模式子集 | 没有界面使用的状态无法验收；用到时再加并迁移（实施计划 §4） |
| 交互规格 §6.2：首位 Tab 叫"首页"，Tab 条有"新建"按钮 | 首位 Tab 叫"新对话"（它现在就是新建任务页），没有"新建"按钮 | 二者在 P1 做同一件事；P2 首页有了内容后再改名并加按钮 |
| 交互规格 §2.3：源代码管理进入 IDE 模式、Agent 页并入设置 | 都暂作为 Agents 模式下的 Tab，活动栏保持五个页面入口 | IDE 模式与设置 Tab 都还不存在 |
| 交互规格 §7.3：`⌥⌘A`、`F6`、`⌘L`、`⌘\`、`⌘P` 等 | 未加入键位表 | 对应的功能在后续阶段 |
| 交互规格 §3.3：工具栏含模式切换与资源动作区 | 只加了后退 / 前进，去掉了标题 | 模式切换在 P4 |

### 11.4 实际运行的检查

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

### 11.5 后续接手时需要知道的

- `frontend/src/App.tsx` 与 `frontend/src/app/WorkspaceView.tsx` 距离 350 行的架构测试上限只差 1–2 行；再往里加东西之前需要先把属性分组或把逻辑移入钩子。
- `npm run build` 会清空 `frontend/dist` 并删除被跟踪的占位文件 `frontend/dist/.keep`（既有行为）；提交前用 `git show HEAD:frontend/dist/.keep` 恢复。
- 视觉测试的桩页面默认在每次加载时清空本机偏好；需要跨加载保留 Tab 的测试用 `?tabs=keep`。
- 会话列表是 Core 返回的最近一页：恢复时不在这一页里的对话，其 Tab 会被丢弃（已在代码注释中注明）。
