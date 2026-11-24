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

见 §11 的实施记录（分支、提交、是否推送）。

## 10. 仍需要的后续步骤

1. Owner 阅读 [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md) 并答复 §3 的最小集合；推翻任何"按建议执行"的事项都是允许的，成本已逐项注明。
2. 独立 UX 审核（审核者不应先读本目录的结论性章节，以免锚定）与最终架构复核——原计划中的两步，尚未进行。
3. Owner 审议并整合 `integ/harness-final-desktop-20261111`，连同 Core 发版（`OD-01`、`CS-25`）。
4. Phase 2 起的各阶段按 [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md) 进行。

## 11. 实施记录

（Phase 1 的实施范围、提交、实际运行的检查与结果、未完成项，随实施更新。）
