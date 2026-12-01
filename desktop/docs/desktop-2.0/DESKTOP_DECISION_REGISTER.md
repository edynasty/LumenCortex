# Desktop 决策登记（总索引 + 本轮批量决策）

> 状态：DOCUMENTATION（2026-12-01）。本文是 Desktop 所有决策来源的**索引**与本轮新增决策的登记。它不改写已有决策的原文：`RC-*` 与 `LC-D01`–`LC-D20` 仍以 [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) 为准，`OD-*` 以 [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md) 为准，`HP-*` 以 Core 冻结登记 `wt/core-host-contract-v1/docs/reports/host-contract-v1-20261201/DESIGN_DECISION_REGISTER.frozen.json`（ADR-0026，`e1b169e`）为准。
>
> 本轮新增的 `DT-D*` 是**设计负责人的专业裁决**，在 Owner 授权的产品范围内生效；§4 列出必须由 Owner 决定的最小集合。

## 1. 决策来源与编号空间

| 前缀 | 范围 | 权威文件 | 数量 / 状态 |
|---|---|---|---|
| `RC-KEEP/CHG/ENH/DEL/DEF/NEW-*` | Carbon 评审 26 项的逐项裁决 | `DESIGN_DECISIONS.md` §2–§3 | 26，已裁决 |
| `LC-D01`–`LC-D20` | 2.0 设计与 Owner 决定 | `DESIGN_DECISIONS.md` §4 | 20，生效 |
| `OD-01`–`OD-18` | 2026-11-24 基线阶段的待决事项 | `LC_DESKTOP_OPEN_DECISIONS.md` | 见 §2 的对账 |
| `HP-01`–`HP-24` | Core Host Platform（Core 是权威，Desktop 只引用） | Core 冻结登记 | 24，全部 `FROZEN`、选 A |
| `DT-D01`– | 本轮（DT 路线）新增 | 本文 §3 | 本轮建立 |
| `CORE-REQ-*` | Desktop 对 Core 的需求 | [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) | 01–17 |

## 2. `OD-*` 对账（不改原文件，只记录实际状态）

| ID | 原状态 | 实际状态（证据） |
|---|---|---|
| OD-01 Core 发版与钉住 | 待定 | **仍待定**；拆为 `CORE-REQ-01`。Core 侧已有方向：ADR-0026"Core 先发、Desktop 验证后再发"，Host Contract v1 位于未合入的 `feat/core-host-contract-v1` |
| OD-02 Agents 首页形态 | 待定 | 已按建议实现（A2-2"输入优先首页"）；视为**已执行**，未经 Owner 正式关闭 |
| OD-04 退出后 Agent 继续运行 | 待定 | Core **HP-02 已冻结选 A**：Daemon 拥有已准入的运行，连接只拥有 attachment。Desktop 侧：Embedded 期间保持现状（LIFE-01 / LIFE-02 fixtures），HP-P2 后按 HP-02 改写 |
| OD-05 编辑器引擎 | 待定（原建议 CodeMirror 6） | **被 `LC-D13` / `LC-D20` 取代**：VS Code 编辑器部件，禁止 CodeMirror |
| OD-06 编辑器 LSP 架构 | 待定 | Core **HP-17 冻结选 A**：服务由宿主管理，视图只 attach，未保存 buffer 另立版本化契约。Desktop 不再需要单独裁决 |
| OD-07 交互式命令审批 | 待定 | 仍待 Core 立项（`CORE-REQ-07`）；与 Host 的 `tool_policy` 阶段一致 |
| OD-08 模式开关形态 | 待定 | **已执行**：`LC-D05`（`⌃⌘1` / `⌃⌘2`）、`RC-CHG-03` 分段控件 |
| OD-15 Hot Exit | 待定 | 2.0 不做（`RC-DEF-03`）；保持 |
| OD-16 Devin 主动研究 | 待定 | 不在 DT 路线内；保持 |
| OD-17 并排会话上限 | 待定 | 不在 DT 路线内；保持初值 4 |

`LC_DESKTOP_OPEN_DECISIONS.md` 本身不在本轮修改（历史基线文档），本表为准。

## 3. 本轮决策（`DT-D*`）

| ID | 决策 | 理由 | 依据 |
|---|---|---|---|
| DT-D01 | **唯一开发基线**为 `feat/desktop-2.0-host-baseline`（`5721539`，已推送）。`feat/desktop-2.0-workbench`、`-harness`、`-harness-views`、`-ide-editor` 全部是它的祖先（0 个独有提交），冻结为历史，不再在其上开发 | 三条历史线已收敛；继续多线开发只会再产生合流 | §5 Git 事实 |
| DT-D02 | Workbench 贡献按"一个贡献点一张声明表"组织于 `workbench/contributions/`；内置 ID 不变；插件命名空间 `<pluginId>:<localId>` 预留 | 复用 `views.ts` 已验证的形态，不建全局可变注册中心 | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) |
| DT-D03 | 认知投影不新增全局模式，不增加 Inspector 页数，不增加会话视图；"窗口"页改称"上下文"、"检查"页改称"证据"，页 ID 不变；会话页增加一行 Overview | `LC-D06`、`LC-D17` 与 Inspector 5 页上限 | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) |
| DT-D04 | 差异视图换成 VS Code 差异编辑器；对话代码块用 `monaco.editor.colorize`；删除 `lib/syntax.ts` | `LC-D20` 不合规项；依赖已在包里 | [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) |
| DT-D05 | Host 迁移按 Core 覆盖矩阵的阶段切片（DT-04.0 起），每片以 [BASELINE.md](host-integration/BASELINE.md) 的 INVARIANT fixtures 原样通过为完成条件；先等 Core 消除 §3 列出的 4 条文档冲突 | Core 是契约权威；Desktop 不猜 | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) |
| DT-D06 | Desktop 插件平台只渲染 Core 已校验的声明式贡献，使用 Desktop 自己的可信渲染器；不执行第三方 JavaScript，不做 iframe 或远程 UI | HP-03 / HP-21 冻结选 A | WORKBENCH_EXTENSION_DESIGN §6 |
| DT-D07 | 无 Core 能力的投影显示"不支持"，不用空表、0 或笔记冒充；"已验证"只由 Core 给出 | `RC-NEW-04`、HP-08 | COGNITIVE_WORKSPACE_DESIGN §6 |
| DT-D08 | 历史分支清理按批次、先归档后删除、每批由 Owner 精确授权；本轮**不删除**任何分支或工作树 | 项目 Git 治理规则（Owner 对删除批次有最终审批） | §5 |

## 4. 需要 Owner 决定的最小集合

| # | 问题 | 选项 | 推荐 | 不决定的后果 |
|---|---|---|---|---|
| Q1 | 首个生产实施任务 | A：DT-01a+b 命令表与菜单单一数据源（纯内部整理，零 Core 依赖）；B：DT-02a+b Cognitive Overview 与上下文页；C：DT-03a VS Code 差异编辑器 | **B**：用户可见价值最高，只用现有数据；A 作为 B 的前置小切片并行 | 继续只做文档 |
| Q2 | Core pin 的过渡 | A：保持 `v0.1.4` + `with-local-core.sh` 对 `feat/core-req-02-host-file-read` 开发，等 Core 发 Host v1 版本；B：改为对 `feat/core-host-contract-v1` 本地开发（同样不可发布） | **A**，直到 Core 发布含 Host v1 的版本（`CORE-REQ-01`） | 无（A 是现状） |
| Q3 | 历史分支清理第一批 | A：只删除"补丁等价已全部合入"的 16 个分支（15 个 `review/desktop-2.0-*` + `lab/desktop-2.0-vscode-probe`）及其无用户改动的工作树（§5 表 B）；B：再加上有独有补丁的审核分支，先打归档 tag；C：本轮不清理 | **A**（零信息损失，`git cherry` 证明） | 工作树与分支继续增长（现 52 个工作树） |
| Q4 | `CORE-REQ-02` 写入 | A：授权 Core 立项宿主写入（CAS + WriteLease），Desktop 随后做 DT-03e；B：保持只读 | 由 Owner 依产品优先级定；设计已就绪 | IDE 保持只读 |
| Q5 | `CORE-REQ-16`（认知投影契约）是否进入 Core HP-P3 必需范围 | A：进入；B：作为 HP-P3 之后的扩展 | **A**（预算分段与记忆引用没有它无法做） | DT-02e 无期限阻塞 |

## 5. Git 事实（2026-12-01，`LumenCortex-Desktop`；只读核查，未改动）

- 远端 `origin` 只有 4 个分支：`main`、`feat/desktop-2.0-host-baseline`、`feature/agent-runner-ui`、`feature/desktop-foundation`。本地 56 个分支，52 个工作树。
- 方法：`git rev-list --count feat/desktop-2.0-host-baseline..<b>`（提交可达）与 `git cherry`（补丁等价）。

**表 A：基线本身及其祖先（13 个分支，0 个独有提交）** — `feat/desktop-2.0-host-baseline` 本身，以及 `feat/desktop-2.0-workbench`、`-harness`、`-harness-views`、`-ide-editor`、`review/desktop-2.0-a2-7`、`-s4`、`-carbon`、`p0/ui-fixes` 与两个 `archive/merged/*`、`main`、`docs/desktop-2.0-dt-roadmap`。

**表 B：提交不可达但补丁已全部等价合入（16 个）** — `lab/desktop-2.0-vscode-probe`（8）、`review/desktop-2.0-a2-8`（7）、`-m2-a5`（5）、`-s2r`（4）、`-d4-1`（4）、`-d4-2a`（12）、`-m2-a4`、`-m2-a2`、`-m2-a1b`（各 3）、`-s5`、`-i3t`、`-d4-2b`（各 2）、`-verify-s4v`、`-verify-m1`、`-r3-independent`、`-i3e1`（各 1）。括号为提交数；`git cherry` 无 `+` 行。

**表 C：有独有补丁（需逐个判断，可能是红测试夹具或审核记录）**

| 分支 | 独有补丁 / 提交 |
|---|---|
| `review/desktop-2.0-m1-s3` | 2 / 7 |
| `review/desktop-2.0-d4-2c` | 2 / 4 |
| `review/desktop-2.0-verify-s4`、`-m2-a3`、`-m1-s3-r2`、`-d4-2-packaged`、`-m2-a1`、`-d4-2c-agents`、`-m2-a6` | 各 1 |
| 1.x 时期：`integ/harness-final-desktop-20261111`（38/42）、`fix/harness-final-desktop-hub-journal-20261111`（38/40）、`fix/harness-review-desktop-20261111`（36/38）、`feat/harness-evolution-impl-ui`（22/24）、`rt/execution-runtime-desktop`、`review/astra-runtime-desktop-20261102`（各 19/20）、`feat/harness-evo-desktop-tools`（18）、`-hub`（13）、`feat/agent-debugger-execution-platform-ui`（8）、`rt/desktop-plugins-notebook`（7）、`lab/workbench`（5）、`design/ui-demo`（24） | 多数被 2.0 Harness 整合以重写方式吸收（`harness-integration/AUDIT.md`）；不可凭补丁数判断，删除前需归档 tag |
| `fix/unified-execution-runtime-opus-remediation`、`fix/desktop-lsp-compat-20261125`、`design/ux-refinement`、`cog/t7-s0-r1a`（各 2）、`feat/unified-execution-runtime`、`feat/desktop-app-icon`（各 1） | 同上 |

**未提交改动的工作树（16 个，不触碰）**：`LumenCortex-Desktop`（`main`：`AGENTS.md`、`README.md`、`docs/architecture.md` 有用户修改 + 构建产物）；`.worktrees/desktop-p0`、`.worktrees/desktop-workbench`；`wt/desktop-2.0-review-r3`、`-r3-red`（未跟踪的审核配置与红测试 `titlebar-drag.spec.ts`）；其余为 Wails 生成物（`frontend/wailsjs/`、`build/darwin/Info*.plist`、`package.json.md5`、`frontend/dist/.keep` 删除）或 `node_modules`。清理工作树前须确认这些不是用户工作。

## 6. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01 | 建立：编号空间索引、`OD-*` 对账、`DT-D01`–`DT-D08`、Owner 最小决策集 Q1–Q5、Git 事实 |
