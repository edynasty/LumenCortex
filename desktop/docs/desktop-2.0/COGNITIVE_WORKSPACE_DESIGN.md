# DT-02 Cognitive Workspace：认知投影的产品设计

> 状态：DESIGN_COMPLETE（2026-12-01）；未实施。上游：`RC-NEW-03`（Context Budget X-Ray）、`RC-NEW-04`（证据驱动交付台）、[module-2-agents/DESIGN.md](module-2-agents/DESIGN.md) §2（状态词汇）、§7（交付台）、§8（Inspector）、§14（时间线）、§15（Notebook）；Core 冻结决策 HP-18（恢复与 Cognitive 权威在 Core）、HP-08（未知字段与枚举）。
>
> 目标：用户打开一个会话，三秒内能回答五个问题——**Agent 在做什么、为什么这样做、依据是什么、交付了什么、还需要我做什么**。不是把 Core 内部的图、记忆和推理全部搬到界面上。

## 1. 边界

- 数据只来自 Core 的读接口；Desktop 不推断"已验证""已记住""已恢复"。
- 不展示隐藏推理、provider echo、原始提示词全文以外的私有内容、凭证、未经授权的原始内部图。有效提示词（`EffectivePromptPanel`）是 Core 给出的可审计层，保持现状。
- 每个数值标"实际"或"估算"，标不出来的写"未知"，不写 0。
- Host Contract v1 明确不含 Cognitive（`hostapi/methods.go` `CapCognitive: "not in Host API v1"`）。HP-P3 前只用 Embedded 已绑定的读方法，按能力显示；HP-P3 后按 Core 的 `cognitive` / `check_evidence` 契约换数据源（`CORE-REQ-16`），界面不变。
- 不新增第三个与 Agents / IDE 平级的全局模式（`LC-D06`）。

## 2. 现有部件（源码事实，`5721539`）

| 部件 | 是否挂载 | 位置 | 数据 |
|---|---|---|---|
| `TaskStatePanel`（任务页） | 是 | Inspector 第 1 页 | `GetTaskState`：简述、引用、笔记、收尾状态、`readyForReview`、义务、执行任务、待合并编辑 |
| `WindowPane` | 是 | Inspector 第 3 页"窗口" | `GetState().Health`：已用字节、软 / 硬上限、`maxAgents`；最近 10 个检查点；重置上下文 |
| `ChecksPanel` | 是 | Inspector 第 4 页"检查" | `GetSessionChecks` / `GetCheckResults` / `GetCheckArtifact` / `AcceptCheck` |
| `MilestoneList` | 是 | Inspector 第 5 页"运行" | 运行时事件的纯投影（上限 80） |
| 交付清单（A2-5） | 是 | 会话"变更"视图顶部 | 五个条件：已提交、无冲突、可应用、必需检查、无剩余义务；满足 / 未满足 / 不适用 / 未知 + 来源 |
| `TimelineView` + Agent Hub | 是 | 会话"时间线"视图 | `GetHubView`、`hub:event` 流、`ResumeRuntimeEvents`；花费 `HubSpend`（`costKnown`） |
| `ResourceInspector` | 是 | 会话"Notebook"视图 | `ExecutionResources`、`ProcessCensus`：内核健康、限额与执行方式、最近用量 |
| 恢复通知 | 是 | `lib/runtime-notice.ts`（消息内）、`app/error-recovery.ts`（Toast 动作） | 消息的 `origin`；未知 origin 原样显示 |
| `EffectivePromptPanel` | 是 | 设置 → 智能体 → 提示词 | `GetEffectivePrompt`：层、工具与原因 |
| `ContextEvidencePanel` | **否**（无引用者） | `components/inspector/` | `GetContextGraph`：节点（来源、验证、新鲜度）、链接、注意项、`truncated` / `prunedThrough` / `rejectedCandidates` |
| `EditingPanel` | **否**（只有测试） | `components/inspector/` | `WriteLeases`、`FileRevision`、`EditDiff`、`edit.committed` / `edit.conflict` 事件 |
| `KernelPanel` | **否**（`module-2-agents/IMPLEMENTATION.md:533` 有意不挂：同一内核的第二个运行入口） | `components/inspector/` | 内核预算与执行方式 |
| 上下文页的"图" | 是 | Agents 活动栏"上下文"页 | **不是 Core 的图**：`context-page-types.ts:91` 在前端由 Task State 拼出线程 + 文件 + 边 |
| 记忆 | **无专门界面** | 笔记（`NotesSection`、`RememberAction` 写 `EditTaskNote`） | 笔记不是 Core 的长期记忆 |

两个已建好但没有入口的投影（`ContextEvidencePanel`、`EditingPanel`）是本设计的第一批原料；上下文页的前端拼图与 Core 的上下文图同名不同物，是需要消除的混淆。

## 3. 数据来源与阶段

| 投影 | Embedded 现在可用（经 `backend.Runtime`） | Core 依赖 | HP-P3 前能否独立推进 |
|---|---|---|---|
| Cognitive Overview | `GetTaskState`、`GetState().Health`、`GetSessionChecks`、`GetHubView`、`WorktreeHandoffPlan` | 无新增 | **能**（只组合已有数据） |
| Context Inspector | `GetContextGraph`（Core HEAD，未发布；Desktop 经 `with-local-core.sh`） | `CORE-REQ-01`（发布）；HP-P3 `cognitive` | 能，在不可发布分支上；无能力时整页"此 Core 不提供" |
| Context Budget X-Ray | `Health.usedBytes/softBytes/hardBytes` 与检查点（实际）；分段构成**没有** | `CORE-REQ-16`：分段（系统、工具定义、任务状态、对话、检索内容、预留）及每段"实际 / 估算" | 只能做总量条（实际）；分段等 Core |
| Memory References | 无 | `CORE-REQ-16`：本轮引用了哪些长期记忆、来源、授权范围 | **不能**；不以笔记冒充 |
| Evidence | `GetContextGraph` 节点的 `sourceRef` / `validation` / `freshness`；检查产物；`edit.committed` | HP-P3 `check_evidence` | 能（现有字段） |
| Verification | `GetCheckResults`（`provenance`）、`AcceptCheck` | `VerifyDelivery`（Core HEAD，`RC-NEW-04`） | 能显示检查结果；"已验证"结论等 Core |
| Completion Gates | Task State `obligations` / `readyForReview` / `resolution`；工作流闸门 `WorkflowSummary` | HP-P3 `task_edit` 的服务端派生 actor（M-11） | 能（只读）；批准动作已有，actor 迁移等契约 |
| Recovery Notices | 消息 `origin`、`run.stopped`、`session.interrupted` 事件 | HP-P3 恢复（HP-18：显式用户恢复，不自动续跑） | 能（现有文案）；"可恢复 / 不可恢复"判断等 Core |
| Execution Resources | `ExecutionResources`、`ProcessCensus`、`HubSpend` | 无新增 | 能 |

## 4. 信息位置（不新增全局模式，不扩 Inspector 页数）

Inspector 的 5 个页（任务、文件、窗口、检查、运行）上限保持；会话 Tab 的视图（对话、时间线、变更、Notebook，`LC-D17`）不加第五个。认知内容落位：

| 投影 | 位置 | 理由 |
|---|---|---|
| **Cognitive Overview** | 会话页顶部（对话视图标题下）一条 40px 摘要行，点击展开为 Inspector "任务"页顶部的概览卡 | 回答"在做什么 / 需要我做什么"必须在会话里第一眼可见；不占新页 |
| **Context Inspector** | Inspector "窗口"页改名"上下文"（`labels.windowTab` 文案改，页 ID `window` 不变，持久化不受影响），上半部分预算，下半部分 `ContextEvidencePanel` 挂载于此 | "窗口"页已经在讲上下文窗口；把来源放到同一处，删掉一个无入口部件 |
| **Context Budget X-Ray** | 同上，页顶分段条 | 与重置上下文、检查点同屏 |
| **Memory References** | 同上，"来源"列表中的一种来源类型（`memory`），与文件、笔记、检索结果并列 | 记忆是上下文来源的一种，不单列；Core 未提供前不出现该类型 |
| **Evidence** | Inspector "检查"页改名"证据"（页 ID `checks` 不变）：检查结果 + 产物 + 来源节点 | 证据与检查是同一个问题"凭什么相信" |
| **Verification** | 会话"变更"视图顶部交付清单（A2-5）的一行；"已验证"只在 Core `VerifyDelivery` 回答后出现 | 已冻结的 A2-5 规则：清单不替 Core 下结论 |
| **Completion Gates** | 交付清单 + 收件箱"需要你"（A2-3/A2-4）；Overview 摘要行显示数量 | 已有就地处理路径，复用 |
| **Recovery Notices** | 消息流内（现状）+ Overview 摘要行状态词 | 恢复是会话事件，跟着会话走 |
| **Execution Resources** | Notebook 视图（现状）；Overview 只显示"花费：实际 / 估算 / 未知" | 不复制资源面板 |
| **编辑租约与修订**（`EditingPanel`） | Inspector "文件"页下半部分 | 文件页已列本会话涉及的文件；租约与修订是它们的状态 |

上下文页（Agents 活动栏）的前端拼图：标题改为"线程与文件"（视图 ID `context` 不变），说明它来自任务状态；"上下文"一词留给 Core 的上下文投影，消除同名混淆。

## 5. Cognitive Overview：一行与一张卡

摘要行（会话标题下，40px，单行，可截断，完整文字在 `title` 与展开卡里）：

```text
[状态图标] 运行中 · 正在：修改 3 个文件（tool: edit）  ·  需要你：1 个审批  ·  上下文 62%（实际）  ·  检查 2/3  ·  花费 ≈$0.14（估算）
```

| 段 | 来源 | 未知时 |
|---|---|---|
| 状态词 | `session-phase.ts`（§2 词汇，已冻结） | 原样显示 Core 的状态字符串，中性色 |
| 正在 | `HubView` 当前工具 / 最近 `tool.start`；Core 不给工具主体时只写工具名（`CORE-REQ-12`） | 省略该段 |
| 需要你 | 收件箱同一计数函数（Focus Pulse 共用） | 0 时省略 |
| 上下文 | `usedBytes / hardBytes`，标"实际" | 写"上下文 未知" |
| 检查 | 必需检查的满足数 / 总数 | 无检查时省略；读取失败写"检查 未知" |
| 花费 | `HubSpend`：`costKnown` 为真写实际，否则"≈"加估算；都没有写"未知" | — |

展开卡（Inspector 任务页顶部）：目标（Task State 简述）、当前步骤、阻塞原因（闸门 / 审批 / 失败 / 中断的原文）、交付状态（交付清单结论）、下一步建议只来自 Core（义务列表），Desktop 不生成建议。

## 6. 状态矩阵（每个投影都要满足）

| 状态 | 表现 |
|---|---|
| 空 | 一句说明为什么空（"这一轮还没有引用任何来源"），不放插画 |
| 加载 | 保留上一次的答案，只在没有任何数据时显示骨架；骨架 ≤ 3 行 |
| 未知 | 字段缺失或值不在已知枚举：写"未知"或原样显示值，中性色，不当作成功 / 空闲（HP-08，`session-phase.ts` 已有规则） |
| 过期 | 数据带 `capturedAt` / `stateVersion`；会话在运行且数据早于最近一个事件时，标"可能已过期 · 刷新" |
| 不支持 | Core 未提供该能力（无绑定、能力报告缺失）："此 Core 版本不提供<投影名>"，不显示空表 |
| 无权限 | Core 拒绝：显示 Core 的拒绝原因（DT-04 后按错误码），不隐藏区块 |
| 截断 | `truncated` / `prunedThrough`：写"只显示最近 N 项，更早的已被 Core 修剪" |
| 窄屏 | 560px 以下摘要行只留状态词与"需要你"；Inspector 在 1240px 以下按既有规则变为覆盖层 |
| 主题 | 只用 token；色调永远与文字、图标同时出现 |
| 国际化 | 中英文 `AppCopy` 对齐；Core 返回的原文不翻译，以等宽或引号标出 |

## 7. 优先级与切片

| 切片 | 内容 | 依赖 | 优先级 |
|---|---|---|---|
| DT-02a Overview 摘要行 + 展开卡 | §5 | 无（现有数据） | P1 |
| DT-02b "窗口"页 → "上下文"页：总量条 + 挂载 `ContextEvidencePanel` | §4 | `GetContextGraph` 在不可发布分支可用；无能力时"不支持" | P1 |
| DT-02c "检查"页 → "证据"页；"文件"页挂载 `EditingPanel` | §4 | 无 | P2 |
| DT-02d 上下文页改名"线程与文件" | §4 | 无 | P2 |
| DT-02e 预算分段、记忆引用、"已验证"结论、可恢复判断 | §3 | `CORE-REQ-16`、HP-P3、`VerifyDelivery` | 等 Core |

验收：每片的 Vitest 覆盖 §6 的状态矩阵（空、未知、不支持、截断至少各一例）；Playwright 视觉测试两套主题 × 560 / 1024 / 1440；打包应用截图一次（`scripts/ui-probe`）。真实 Core 集成只以 Embedded 下的真实 Engine 为准（BASELINE fixtures 的同一隔离环境），不以 `visual/app-stub.ts` 宣称集成通过。

## 8. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01 | 建立：现有部件盘点、数据来源与阶段、信息位置、Overview、状态矩阵、五个切片 |
