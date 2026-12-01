# DT-02 Cognitive Workspace：诚实认知投影与交互设计（定稿版）

> 状态：**DESIGN_FINALIZED**（2026-12-01，审核后集中修订）；**未实施生产代码**。上游：`RC-NEW-01`（WriteLease 共编护栏）、`RC-NEW-03`（Context Budget X-Ray）、`RC-NEW-04`（证据驱动交付台）、[module-2-agents/DESIGN.md](module-2-agents/DESIGN.md)、Core 冻结决策 HP-08（未知状态保守语义）、HP-18（恢复与 Cognitive 权威在 Core）及 Owner 已批准的 **`HB-S05`**（`HB-UNK-01`）。
>
> 目标：用户打开一个会话，三秒内能诚实回答五个问题——**Agent 在做什么、依据是什么（含历史经验与反例）、当前有没有阻塞/需要我做什么、交付证据是否新鲜可信、下一步行动是什么**。绝不做成堆砌监控指标的“技术仪表盘”，绝不伪造任何 Core 未提供的上下文占比或花费金额。

## 1. 不可突破的数据与产品边界

1. **只读权威原则**：认知投影只消费 Core 的只读接口；Desktop 不推断“已验证”“已记住”“已恢复”，**严禁在只读认知投影中混入无确认写操作**（例如强制释放写租约，见 `DT-NEON-F02`）。
2. **严禁伪造核心指标（关闭 `DT-DR-01` / `DT-DR-02`）**：
   - **`Health.usedBytes / Health.budget.hardBytes` 是 Engine 级 Go 进程工作内存（默认 768 MiB / 1 GiB，且全 Core 生产路径零调用 `ReserveWorkingMemory`）**，**绝不是** Session 模型上下文 Token 占用率！在 Core 经 `CORE-REQ-16a` 交付真实 Session Token 窗口投影之前，界面绝不显示任何伪造上下文百分比。
   - **Core 与 Desktop 的 `HubSpend` 均无美元花费字段且 `costKnown` 恒为 `false`**（遵循 ADR-0019 §6）。没有权威上游计费或 Core 明确给出的可信数值时，绝不展示 `花费 ≈$0.14（估算）` 类虚假金额；优先展示真实的 **请求次数、累计 Token 与（RC3 起）缓存命中信息**。
3. **隐藏推理与隐私红线**：不展示隐藏推理（`thinking`/`redacted_thinking`）、provider echo、凭证或未授权原始内部图。
4. **不新增全局模式，不扩 Inspector 5 页上限，不扩会话 4 视图上限**（`LC-D06`、`LC-D17`）。
5. **不抢占窗口级唯一 Hub 流**：`app_hub.go:94-102` 规定一窗仅持有一条 `hub:event` 流（`setHubStream` 会关闭前一个流）。对话视图的认知条**禁止调用 `StartHubEvents`**，实时工具态与用量增量只消费窗口已订阅的全局 `runtime:event`（`tool.start`、`tool.end`、`budget.spend`），仅在打开会话与回合结束时按需只读点查 `GetHubView`。

## 2. 现有部件与真实 Core 能力盘点（源码事实，`5721539` & Core `6180347`/`d0e631d`）

| 部件 / 接口 | 现状 | 本轮核实与处置 |
|---|---|---|
| `ThreadIntro` + `ThreadProgress` + `Focus Pulse` | 已挂载于会话顶部与标题行 | **整合复用**：升级合并为**状态自适应统一认知条**（§4），不再另加 40px 独立监控横条 |
| `TaskStatePanel`（Inspector 第 1 页“任务”） | 已挂载 | 顶部承接任务目标、阻塞原文与 Core 义务列表（按需展开） |
| `WindowPane`（Inspector 第 3 页“窗口”） | 已挂载 | 改名“上下文”（页 ID `window` 不变）；其中的 `Health.usedBytes / softBytes / hardBytes` **明确标注为“宿主运行内存（工作区级）”**（或折叠至底部/归位至“运行”页），与 LLM 上下文彻底隔离 |
| `ContextEvidencePanel` + Core `GetContextGraph` | 未挂载；`GetContextGraph` 在 `6180347` 与 RC3 `d0e631d` 均已存在 | **重要核实（`DT-NEON-F05`）**：Core `runtime/context_graph.go:220-250, 371-375` **已经投影 `Kind: "experience"` 长期经验记忆节点与 `experience_counterexample` 高优反例告警**！现有 `ContextEvidencePanel.tsx` 存在刷新清屏、裸露 Go 错误、无过期感知与内部调试样式缺陷（`DT-NEON-F08`），须**产品化重构为 `ContextInspector`** 后挂载至“上下文”页 |
| `ChecksPanel`（Inspector 第 4 页“检查”） | 已挂载 | 改名“证据”（页 ID `checks` 不变），整合检查结果、检查产物与必需声明（Claims） |
| `EditingPanel`（未挂载调试件） | 未挂载 | **正式否决直接挂载（`DT-NEON-F02`）**：含无确认 `bridge.releaseWriteLease` 写操作、4096 字符手工 revision 框、已随 `program-debug.css` 删除的 `.pd-*` 样式及“切页卸载丢事件”缺陷。在 `DT-02c` 替换为**只读文件租约与冲突徽标**并删除该内部调试件 |
| `session-phase.ts`（状态词表） | 已挂载 | **重要核实（`HB-UNK-01` / `DT-NEON-F05`）**：当前 `phaseFolder("unknown")` 错落入 `completed`、`PHASE_GLYPH.unknown` 用 `idle` 图标、`reviewReady` 未排除 `unknown`。须按 Owner 已批准的 `HB-S05` 在 Track B 修正 |
| Agents 活动栏“上下文”页（`context-page-types.ts`） | 已挂载（前端由 Task State 拼装线程-文件引用图） | 改名“线程与文件”（视图 ID `context` 不变），消除与 Core `GetContextGraph` 的同名混淆 |
| `KernelPanel` | 有意不挂载 | 保持不挂载 |

## 3. 数据来源与阶段边界

| 投影内容 | 当前 Embedded 可用真数据源 | Core 依赖（`CORE-REQ`） | Track B 能否独立交付 |
|---|---|---|---|
| **自适应统一认知条** | `sessionPhase`（修 `HB-UNK-01`）、`ThreadIntro`/`ThreadProgress`、`runtime:event`（`tool.start`/`tool.end`/`budget.spend`）、按需只读 `GetHubView`（`requests`/`totalTokens`）、`GetSessionChecks`、收件箱计数 | 零新增（**不显示伪造上下文 % 与美元**） | **能（DT-02a）** |
| **ContextInspector（含 Experience 记忆与反例）** | `GetContextGraph`（`6180347` / RC3 本地可用；无此绑定/能力时整区显“此 Core 版本不提供”）；含 `nodes`（`experience`、`reference`、`note`、`verification`、`delivery`、`tool`、`worker`、`workflow`）、`attention`（含 `experience_counterexample`）、`freshness`、`validation`、`truncated`/`prunedThrough` | `CORE-REQ-16b`（HP-P3 稳定 Host DTO 与记忆授权范围）；`CORE-REQ-01`（正式发布） | **能（DT-02b，能力门控）** |
| **Session Context Budget X-Ray（Token 窗口）** | **当前无权威来源**（`Health.usedBytes` 仅作“宿主运行内存”单列，绝不冒充） | **`CORE-REQ-16a`**（HP-P3：基于 `internal/window` 暴露 `modelContextLimit`、`usableLimit`、`projectionMode: full\|compact`、分段 `exact/estimated/unknown` 与最近压缩点） | **不能**（占位说明“等待 Core 上下文窗口遥测”或隐藏该条） |
| **Evidence & Verification** | `GetCheckResults`、`GetCheckArtifact`、`AcceptCheck`、`GetContextGraph` 中的 `verification`/`delivery`/`claim` 节点与 `freshness`；A2-5 交付清单 | `CORE-REQ-16c`（HP-P3：`VerifyDelivery` 结论与稳定 `check_evidence`） | 检查与新鲜度**能**；“已验证”结论等 Core |
| **只读文件租约与冲突显示** | `WriteLeases`（只读快照）+ 窗口级有界 `edit.committed`/`edit.conflict` 内存缓冲（不随 Inspector 切页卸载丢失） | `CORE-REQ-02` 写入（共编保存与受控释放交互归 `DT-03e`） | 只读展示**能（DT-02c）**；无强制释放按钮 |
| **Recovery 判定** | 现有消息 `origin`、`run.stopped`、`session.interrupted` | `CORE-REQ-16c`（HP-P3 / HP-18：显式可恢复/阻塞判定） | 现有提示**能**；权威判定等 Core |

## 4. 状态自适应统一认知条（替代原 40px 常驻监控栏）

**核心设计原则（闭合 `DT-NEON-F03`）**：不叠床架屋增加第五条顶栏；根据会话所处认知状态与宿主容器宽度动态呈现最小充分信号：

### 4.1 按状态差异化呈现（Agents 主区）

1. **空闲 / 已完成且无阻塞（零额外高度）**：
   - 不渲染额外横条。仅在 `ThreadIntro` 既有的 `.task-meta` 行末尾，按“有则显、无则隐”追加轻量可点击微芯片：
     - 必需检查存在时：`检查 3/3`（点击打开 Inspector“证据”页）；
     - 存在用量记录时：`4 次请求 · 18.2k tokens`（来自 `HubSpend` / `budget.spend`，RC3 有 `InputUsage` 时悬浮提示缓存读取占比；**永不显示虚假 `$`**）。
2. **运行中（升级并复用既有 `ThreadProgress`，不叠加第二条）**：
   - 将既有 `ThreadProgress` 升级为单行可展开认知进度条：`[流光环] 运行中 · 正在：edit_file（步 4）· 2 个子智能体` + 右侧紧凑芯片 `[检查 2/3]` + `[详情 ↗]`（展开/聚焦 Inspector 任务概览卡）。
   - 若 Core 未提供工具操作对象，仅显示工具名（`CORE-REQ-12`），绝不猜测参数。
3. **等待审批 / 失败 / 中断 / 恢复 / 存在 Experience 反例告警**：
   - 呈现一条高信号状态行动带，直接显示 **Core 阻塞/失败原文** 或 **Experience 反例提示**，并附 1 个主行动按钮（`就地审批` / `查看失败` / `查看经验反例` / `重试`），不以冷冰冰的纯数字代替行动。
4. **未知状态（`HB-UNK-01`）**：
   - 显示中性灰标 + Core 原始状态字符串 + “未知状态，已转为保守只读核验”，不显示“可审阅”，不提供误导性继续/完成动作。

### 4.2 容器宽度自适应（含 IDE 右侧窄 `AgentPanel`）

放弃仅依赖视口宽度 `560px` 的媒体查询，**在对话容器外层启用 CSS Container Queries（`container-type: inline-size`）**：
- **宽容器（`>= 680px`，Agents 1024/1440 主区）**：完整展示上述状态自适应条与微芯片，次要信息按优先级自动省略（先省略 Token 计数，再省略检查比，永不截断状态词与阻塞主按钮）。
- **中容器（`480px–679px`，Agents 窄窗或 560px 窗口）**：仅保留状态词 + 当前工具名/唯一阻塞行动按钮，完整细节点击打开 Inspector 抽屉。
- **窄面板容器（`< 480px` 或 `ConversationView variant="panel"`，即 IDE 右侧 300–400px 常驻 `AgentPanel`）**：**永不渲染独立认知横条**；仅在 `ThreadIntro` 内嵌单行微芯片（状态图标 + 当前工具或阻塞词 + “在 Agents 中查看详情”图标按钮），保住狭长侧栏的对话阅读面积。

## 5. 信息落位与 `ContextInspector` 产品化规范

保持 Inspector 5 页上限（`task` / `files` / `window` / `checks` / `run`）与会话 4 视图上限不变：

| Inspector 分页（ID 不变） | 新标题 | 承载内容（定稿） |
|---|---|---|
| `task` | 任务 | 顶部紧凑概览卡（目标、阻塞原文、Core 义务与交付状态）+ 既有 `TaskStatePanel` |
| `files` | 文件 | 既有会话文件列表 + **`DT-02c` 只读租约与冲突徽标**（行内标注活跃 `WriteLease` 持有人与剩余 TTL、只读冲突摘要；**无** `releaseWriteLease` 按钮、**无** 4096 字符手工输入框、**无**废弃 `.pd-*` 样式） |
| `window` | **上下文** | ① **Session 上下文窗口区**：`CORE-REQ-16a` 交付前明确显示“此 Core 版本暂不提供 Token 窗口分段”，绝不显示字节进度条；② **产品化 `ContextInspector`（DT-02b）**：优先突出 **注意项（Attention）**——特别是 `experience_counterexample` 经验反例卡与 `stale` 过期验证警示，其下按分组展示 **经验记忆（`experience`）**、**引用来源（`reference`/`note`）**、**执行与校验节点（`tool`/`worker`/`verification`/`delivery`）**，带 `validation` / `freshness` 双语映射徽标与 `truncated`/`prunedThrough` 截断说明；③ **检查点与重置上下文**（既有）。`Health` 宿主工作内存移出上下文语义（标为“宿主运行内存（工作区）”并归入 `run` 页或折叠诊断区） |
| `checks` | **证据** | 既有 `ChecksPanel`（检查结果、产物查看、接受检查）+ 来自 `GetContextGraph` 的未闭环必需 Claims 与新鲜度状态 |
| `run` | 运行 | 既有 `RunSettingsPanel` + 工作区“宿主运行内存（`Health.usedBytes / softBytes / hardBytes`）”只读诊断行 |

**Agents 活动栏“上下文”页**（视图 ID `context` 不变）：标题改为 **“线程与文件”**（`DT-02d`），副标题注明来源为项目内近期线程的 Task State 引用关系，彻底消除与本会话 `ContextInspector` 的同名混淆。

### `ContextInspector` 对原 `ContextEvidencePanel` 的强制修复清单（关闭 `DT-NEON-F08`）
1. **刷新保旧值**：重新拉取 `GetContextGraph` 时保留上一次成功快照与滚动位置，仅在顶部显示轻量刷新态；仅首次无数据时显示 ≤3 行骨架。
2. **过期感知与自动并发重试提示**：订阅窗口既有 `runtime:event`，当该会话收到新事件且晚于 `graph.capturedAt` 时显示温和提示条“运行已推进，快照可能已过期 · 刷新”；遇到 Core `context changed during projection; refresh` 时友好提示“上下文刚刚更新”并提供一键刷新，不裸吐英文内部错误。
3. **枚举双语化与未知降级**：将 `record_checked`、`unverified`、`current`、`stale`、`historical`、`requires_condition_check`、`experience_counterexample`、`unresolved_verification` 集中映射到 `AppCopy`；不在已知集合内的未来枚举原样等宽中性显示。
4. **视觉合规**：全部使用 Lumen Glass `InspectorSection` / `InspectorRow` 与语义 token，退役 `runtime-inspector.css` 内部调试样式。

## 6. `HB-UNK-01` 未知状态产品语义定稿（关闭 `DT-NEON-F05`）

依据 Core 冻结决策 **HP-08** 与 Owner 已批准的 **`HB-S05`**：
- `frontend/src/lib/session-phase.ts` 新增独立归类 **`unknown`**（`PhaseFolder` 扩展为 `"attention" | "running" | "created" | "completed" | "unknown"`，中文“未知 / 待核验”、英文 `Unknown`）：
  - **不再**把未知状态落入 `completed` 文件夹或看板“已结束”列；
  - `PHASE_GLYPH.unknown` **不再**借用 `idle` 图标，改用中性问号/待核验图标与中性灰 tone；
  - `reviewReady(readyForReview, status)` 显式排除 `unknown`（`status === "created" || sessionPhase(status, false) === "unknown"` 一律返回 `false`）；
  - 不自动派生“停止 / 继续 / 审批”可用资格；在文案中如实原样展示 Core 返回的未知状态字符串。
- 更新对应 `session-phase.test.ts` 与全部会话/侧栏分组单测，并在实施 PR 中附“测试变更表”（遵循既有测试诚实规则）。

## 7. 状态矩阵（所有认知投影共同遵守）

| 状态 | 规范表现 |
|---|---|
| 空 | 一句说明原因的纯文字（如“本轮尚未记录任何上下文来源”），不放装饰插画 |
| 加载 | 刷新保留上一次结果；仅首次无数据时显骨架（≤ 3 行） |
| 未知 | 字段缺失或未知枚举：写“未知”或原样等宽展示，中性色，绝不当作 `completed` / `idle` / `reviewReady` |
| 过期 | 比较 `capturedAt` / `stateVersion` 与最新 `runtime:event`，运行推进后标“可能已过期 · 刷新” |
| 不支持 | Core 无该能力/未提供绑定：原地显示“此 Core 版本不提供 `<投影名>`”，不用空表或 0 冒充 |
| 无权限 | 显示 Core 拒绝原因（DT-04 起按错误码），不隐藏区块 |
| 截断 | `truncated` 或 `prunedThrough > 0`：写明“仅展示有界最新条目，更早记录已被 Core 修剪” |
| 容器自适应 | 基于 `@container` 断点（≥680 / 480–679 / <480），确保 560/1024/1440 与 IDE 340px `AgentPanel` 均无溢出 |
| 主题与无障碍 | 仅用共享 token；所有警示与状态同时具备文字 + 图标，不靠纯色表达 |
| 确定性测试夹具 | 所有含 `capturedAt` / 相对时间的组件在 Vitest/Playwright 中注入固定时钟，杜绝动态时间戳导致截图误报 |

## 8. 实施切片与验收（Track B）

| 切片 | 内容 | 门禁层级（D-L0～D-L4） | 依赖 | 优先级 |
|---|---|---|---|---|
| **HB-UNK-01** | 修正 `session-phase.ts` 及侧栏/全部会话分组的未知状态归类与 `reviewReady` 护栏 | **D-L1**：`tsc` + `session-phase.test.ts` + 分组/首页 Vitest | 无（`HB-S05` 已批准） | P1（Track B 第 1 步） |
| **DT-02a** | 状态自适应统一认知条（复用 `ThreadIntro`/`ThreadProgress`、真实请求/Token、`@container` 适配 IDE `AgentPanel`、禁抢 `StartHubEvents`）+ Inspector 任务概览卡 | **D-L2**：`tsc` + 状态矩阵 Vitest + 固定时钟 Playwright（560/1024/1440 + IDE 340px `AgentPanel`） | `HB-UNK-01` | P1（Track B 第 2 步） |
| **DT-02b** | “窗口”→“上下文”页 + 产品化 `ContextInspector`（`experience` 记忆与反例、新鲜度、保旧刷新、过期提示）+ `Health` 宿主内存语义隔离 | **D-L2**（加本地 Core `GetContextGraph` 真实 Go/集成验证点） | 本地 Core 已有 `GetContextGraph`；无能力时显“不支持” | P1（Track B 第 3 步） |
| **DT-02d** | Agents 活动栏“上下文”页改名“线程与文件” | **D-L1**：`tsc` + `app-copy.test.ts` + `views.test.ts` | 无 | P2（Track B 第 4 步） |
| **DT-02c（修订）** | “检查”→“证据”页；“文件”页新增只读租约与冲突徽标（提升有界 `edit.*` 监听）；**删除废弃 `EditingPanel.tsx`** | **D-L2**：`tsc` + 只读边界与切页不丢事件 Vitest + 确认零 `releaseWriteLease` 与零 `.pd-*` | 无 | P2（Track B 第 5 步） |
| **DT-02e** | 真实 Token 窗口分段条、稳定记忆授权范围、“已验证”交付结论、可恢复判定 | **D-L3**（真实 Core 契约 fixtures） | Core `CORE-REQ-16a/b/c`（HP-P3） | `BLOCKED_BY_CORE` |

## 9. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01（初稿 `48a60a2`） | 建立：现有部件盘点、数据来源与阶段、信息位置、Overview、状态矩阵、五个切片 |
| 2026-12-01（Neon 审核后定稿） | 删除伪造的 `usedBytes/hardBytes` 上下文 %（`DT-DR-01`）与无来源美元估算（`DT-DR-02`）；以状态自适应统一认知条替代 40px 独立监控条并补齐 IDE 窄 `AgentPanel` `@container` 适配与禁抢 `StartHubEvents`（`DT-NEON-F03`）；纳入 `GetContextGraph` 已有 `experience` 经验与反例、重构 `ContextInspector`（`DT-NEON-F05`/`F08`）；纳入 `HB-UNK-01` 未知状态产品语义；正式否决直接挂载 `EditingPanel` 改只读租约徽标（`DT-NEON-F02`） |
