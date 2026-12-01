# LumenCortex Desktop 2.0 — 独立产品架构与交互设计建议（Gemini Neon）

> 本文在尊重既已验收的 Lumen Glass 视觉语言、工作台骨架（`LC-D01`～`LC-D20`）及 Core Host Platform 冻结原则（HP-01～HP-24）的前提下，针对 **Cognitive Workspace、Extensible Workbench、Desktop Plugin Platform、IDE 开源组件复用与人机协作交互** 提出更简洁、更成熟、更具 LC 差异化价值的替代方案。

---

## 1. Cognitive Workspace 专项审核与替代设计（对应 §7.1）

### 1.1 对 10 个核心产品问题的独立判断

| # | 问题 | 独立判断（基于 `ThreadWorkspace.tsx`、`ThreadIntro.tsx`、`ThreadProgress.tsx`、`AgentPanel.tsx`、`context_graph.go`） |
|---|---|---|
| 1 | 40px 摘要行是否真正提高效率？ | **否。** 剔除 2 项错误/虚构指标（`DT-DR-01` 上下文 %、`DT-DR-02` 花费 $）后，新增常驻 40px 横条每屏吞掉约 2 行对话，却只多出 2 个低频数字（当前工具与检查比），信噪比偏低。 |
| 2 | 是否重复 Session Header、Focus Pulse、Timeline、Task State？ | **严重重复。** 当前页面已有 `PageBar(36px) + ThreadIntro(~64px) + ThreadProgress(~56px)`；原摘要行的“状态图标+运行中”重复 `ThreadIntro`/`ThreadProgress`/Tab/侧栏，“需要你：1 个审批”重复 Focus Pulse/侧栏/ApprovalCard。叠加后顶部非消息 Chrome 高达 ~236px。 |
| 3 | 是否过于密集或接近技术监控仪表盘？ | **是。** 6 段用 `·` 拼接的常驻横条（含百分比与美元符号）本质是后端监控 Ribbon，违背 `AGENTS.md:22`“agent-first rather than dashboard-first”与 Devin 安静克制的对话首屏气质。 |
| 4 | 哪些信息必须第一眼展示？ | **只留回答“此刻需不需要我介入 + Agent 当前推进到哪”的 3 类强行动信号**：① 当前阶段与阻塞原因（如等待审批/失败原因/需恢复）；② 运行期正在执行的动作（当前工具名或工作流步名）；③ 一目了然的交付/检查结果摘要（仅当存在检查或交付门禁时作为紧凑徽标出现）。 |
| 5 | 哪些信息应该按需展开？ | 累计请求数/Token/缓存命中、上下文来源列表（`GetContextGraph` 节点与引用）、Experience 经验命中详情、检查产物原文、工作区运行内存（`Health`）与检查点历史——全部按需展开到 Inspector 对应分页或悬浮详情卡，**绝不常驻压在对话正文之上**。 |
| 6 | 空闲、运行、等待审批、失败、恢复状态是否需要不同表现？ | **必须不同！** 静态 6 段模板无法匹配认知负荷差异：<br>• **空闲/已完成（无待办）**：安静收敛到 `ThreadIntro` 既有 meta 行，零额外高度。<br>• **运行中**：合并进 `ThreadProgress`，显示流光环 + 当前步骤/工具 + 子 Agent 数 + 一键打开时间线/Inspector。<br>• **等待审批**：温暖警示色突出具体待批闸门 + 就地确认入口（不靠纯数字“1 个审批”）。<br>• **失败/中断/恢复**：直出 Core 原始退出类别与可行动按钮（查看失败原因 / 重试 / 显式恢复），不伪装成普通历史会话。 |
| 7 | IDE 右侧窄 Agent 面板（`LC-D12`）如何展示？ | 原方案完全遗漏！IDE 右侧 `AgentPanel` 宽度仅 300–400px（即便窗口是 1440px），直接复用 `ConversationView variant="panel"`。**必须用 CSS Container Queries（`@container`）而非视口 `560px` 媒体查询**，在 `panel` 变体下仅保留 `ThreadIntro` 的单行微芯片（状态 + 当前工具/阻塞 +“在 Agents 打开详情”图标），严禁出现 40px 多段横条。 |
| 8 | 560 / 1024 / 1440 宽度下的合理布局？ | • **1440px**：主区自适应状态条（仅运行/阻塞出现）+ 右侧可停靠 Inspector（280–440px）；IDE 下 `AgentPanel` 走容器窄态。<br>• **1024px**：同上，Inspector 超过 1240 以下自动转抽屉覆盖层（保留既有规则），主区状态条单行截断低优次要段（先隐 Token，再隐检查，永不截断阻塞动作）。<br>• **560px**：仅留状态词 + 唯一行动芯片（如“待批 1”），点击拉出审批/详情抽屉。 |
| 9 | Context、Evidence、Memory、Resources 的信息关系？ | 必须建立**零歧义分层**：<br>• **Session Context（Inspector“上下文”页，ID `window` 不变）**：回答“模型这轮看见了什么、信不信得过”——未来 `CORE-REQ-16a` 真实 Token 窗口条（就绪前不伪造）+ 本会话 `GetContextGraph` 来源与 Attention + **Experience 经验记忆引用** + 重置上下文与检查点。<br>• **Evidence（Inspector“证据”页，ID `checks` 不变）**：回答“凭什么相信结果能交付”——检查结果、检查产物、必需声明（Claims）与验证状态。<br>• **Runtime Resources（Inspector“运行”页 + Notebook `ResourceInspector`）**：回答“本机宿主跑了什么进程与内存”——把 `Health.usedBytes / softBytes / hardBytes`（工作区 Go 内存）明确归位并标注为“宿主运行内存”，绝不冒充 LLM 上下文！<br>• **项目引用图（Agents 活动栏“线程与文件”，ID `context` 不变）**：回答“整个项目里哪些线程关联了哪些文件与笔记”。 |
| 10 | 是否具有 LC 自身的产品差异化价值？ | 原方案做成“上下文 % + 美元估算 + 列表”，反而趋同于通用聊天框状态栏。**LC 真正的不可替代差异化在 Core 已有的认知资产**：① **Experience 反例警示**（`context_graph.go:374` `experience_counterexample`——告诉开发者“历史经验在这个场景曾翻车，需要注意条件校验”）；② **证据新鲜度与失效溯源**（`validation: record_checked` + `freshness: stale/current`——磁盘变了就立刻标出旧验证已过期）；③ **证据驱动交付门禁**（`RC-NEW-04` 五条件清单 + Claims 未闭环提醒）。 |

### 1.2 推荐替代方案：状态自适应统一认知条（Unified Adaptive Status Strip）

**改进前（Opus 原案）**：
```text
[Titlebar 40px]
[PageBar 36px: 对话 | 时间线 | 变更 | Notebook · 停止]
[ThreadIntro ~64px: 标题 + 状态胶囊 + 结案胶囊 + 模型 + Worktree]
[NEW Cognitive Overview 40px: 运行中 · 正在：tool:edit · 需要你:1 · 上下文 62%(伪) · 检查 2/3 · 花费≈$0.14(伪)]
[ThreadProgress ~56px: 计划 · 当前步骤 · 2 个子智能体]
--- 共 ~236px Chrome，IDE 340px AgentPanel 严重挤压 ---
```

**改进后（Neon 推荐方案）**：
- **空闲/已完成且无阻塞**（零新增行高）：
```text
[ThreadIntro] 修复登录鉴权竞态
  ● 已完成 · 可审阅 · deepseek/v4.1 · worktree: fix-auth  [检查 3/3] [18.2k tok · 4 req]
                                                            ↑ 点击直达 Inspector 证据/上下文页
```
- **运行中**（升级并复用现有 `ThreadProgress`，不叠加第二条）：
```text
[ThreadProgress 升级版 (单行紧凑)]
  ◎ 运行中 · 正在：edit_file (步 4) · 2 个子智能体        [检查 2/3] [详情 ↗]
```
- **存在阻塞 / Experience 反例告警**（仅在有高信号异常时展开一条清晰行动带）：
```text
[阻塞/认知提示带]
  ▲ 等待人工闸门：部署前确认 · 另有 1 条历史经验反例需核对    [就地审批] [查看依据]
```
- **IDE 右侧窄 `AgentPanel`（`variant="panel"` / `@container (max-width: 480px)`）**：
```text
[ThreadIntro 紧凑态]
  ◎ 运行中 · edit_file · 2/3 检查                          [↗]
```

**数据订阅安全护栏**：对话页严禁调用 `StartHubEvents`（防止顶掉时间线视图唯一的窗口级 Hub 流 `app_hub.go:94-102`）；运行中当前工具直接派生自窗口已订阅的 `runtime:event`（`tool.start`/`tool.end`/`budget.spend`），仅在打开会话与回合结束时按需点查 `GetHubView`。

---

## 2. Extensible Workbench 收敛设计（对应 §7.2）

### 2.1 十个贡献点的务实取舍（拒绝无消费者抽象）

Core `PLUGIN_PLATFORM_EVOLUTION.md:65` 已给出极佳原则：**“没有具体消费者的贡献点登记 reserved，不生成空运行系统。”** 对照 DT-01 的 10 个点，建议收敛如下：

| # | 贡献点 | 原 DT-01 方案 | Neon 裁决 | 理由与具体改法 |
|---|---|---|---|---|
| 1 | **Views** | 已有 `views.ts`，拟加 `modes/requires/component` | **保留现状 + 轻量增补** | 保持 `views.ts` 简洁；只加 `requires?: CapabilityReq`，不在无外部视图前强塞通用 `scope`/`order` 模板。 |
| 2 | **Commands** | 新表 + 改写 `useWorkspaceCommands.ts` 为 `Record<CommandId, Handler>` | **减半采纳（DT-01a 精简）** | **做**：合并 `command-titles.ts` 两个 50-case `switch` 为一张 `COMMAND_META: Record<CommandId, { title; category; modes? }>`。<br>**不做**：保留 `useWorkspaceCommands.ts` 既有带 `never` 穷尽检查的 `switch`，避免每次调用重建 50 键闭包对象；等 HP-21 引入外部命令时再在 `switch` 前加一层 `externalCommands.get(id)` 分发。 |
| 3 | **Menus** | `native-menu.json`（缺 `accelerator`/`labels`）+ 自证测试 | **修订后采纳（DT-01b）** | 补全 JSON schema：`{ id, menu, command, accelerator: string \| null, labels: { "zh-CN", "en" }, separatorBefore? }`；按 `DT-DR-04` 分开校验完整 12 项与带快捷键 11 项，保留独立行为断言。 |
| 4 | **Settings 分页** | 造新分页注册表取代 `SettingsNav` + `SettingsPaneBody` | **取消提前重构（推迟至 DT-06）** | `SettingsNav.tsx` 已有分组声明表 `NAV`；`SettingsPaneBody.tsx` 的 70 行 `switch` 是类型安全的 props 适配层，强行表化只会逼出 25 字段 god-props 或 Context 间接层。 |
| 5 | **Panels（底部）** | 造注册表替换 `["terminal", "console"]` | **取消提前重构（推迟至 DT-06）** | 只有 2 个异构组件（终端 vs 调试控制台）；多终端（`DT-03g`）是终端面板内部的会话子 Tab，不是新增面板类型。 |
| 6 | **Status Bar** | IDE 24px 底部条（4+1 项） | **修订后采纳（DT-01e）** | 采用声明式项数组，但修正两处硬伤：① LSP 状态绑定到 IDE Tether `endpoint.sessionId` 而非 Agents 的 `selectedSessionId`；② 光标行列通过 Monaco `onDidChangeCursorPosition` 写入轻量外部微 store，由状态栏独立订阅（不触发 `AppShell` 重渲染），仅文件编辑器显示；③ 去掉与 `FileEditor` 顶栏重复的“只读”纯冗余项或统一只放状态栏一处。 |
| 7 | **Themes** | 不建注册表 | **同意保留** | 保持 `system/light/dark` + token schema，禁止插件注入任意 CSS。 |
| 8 | **Keybindings** | 已有 `default-keybindings.ts` + 加错误双向校验 | **保留现状 + 修正校验** | 仅校验带 accelerator 的菜单子集（11 项）与 `native: true` 键位双向一致。 |
| 9 | **Composer actions** | 暂不迁移 | **同意保留** | 保持现状，避免空架子。 |
| 10 | **Timeline renderers** | `describeRow` 改表驱动 + 前缀匹配（`DT-01f`） | **取消提前重构（推迟至 DT-06）** | 90 行 `switch` 已有完备未知类型降级；前缀匹配易引入 `agent.handoff` vs `agent.handoff.failed` 掩蔽 bug；待 HP-21 定义插件事件渲染契约后再加 `externalTimelineDescribers`。 |

### 2.2 `ContributionBoundary`（`DT-01d`）健壮性补全

仅包裹 React `ErrorBoundary` 不足以隔离现代桌面前端故障。建议 `DT-01d` 按以下最小完备协议落地：
1. **自动重置键（`resetKeys`）**：接收 `[mode, activeTabId, sessionId]`，切换 Tab 或会话时自动清除上一个视图的错误态，避免错误卡死整个槽位。
2. **异步与事件错误出口**：统一提供轻量 `useBoundaryError()` 或标准面板错误横幅（区分 `capability_unsupported` / `permission_denied` / `runtime_error`），不让异步 `bridge.*` 拒绝静默吞掉或裸抛未捕获异常。
3. **资源与焦点收口**：错误态回退组件提供可聚焦的“重试”按钮与 `role="alert"`，防止 `F6` 区域循环陷入空容器；补单测证明包裹 `CodeView` 或带 `onRuntimeEvent` 订阅的组件抛错卸载后，其 cleanup 正常释放 Monaco 模型与事件监听器。

---

## 3. Desktop Plugin Platform 演进建议（对应 §7.3，对标 Orca / Paseo / T3 Code / VS Code）

严格遵守 **HP-21 权威在 Core、不提前定义竞争协议、首版不执行第三方任意 JS/iframe、不建插件市场** 的红线，结合 Core 既有源码研究（`ARCHITECTURE_RESEARCH.md` 与 `PLUGIN_PLATFORM_EVOLUTION.md`）对标四个参考项目：

| 维度 | VS Code | Paseo | Orca | T3 Code | LC Desktop 2.0 吸收与取舍 |
|---|---|---|---|---|---|
| **身份与双端协同** | 独立扩展清单，extHost 私有 RPC | **同 `pluginId` 对齐服务端 + 客户端入口与共享 DTO** | 稳定 Host Facade + Manifest 分级 | 外置 Typed RPC 契约（无通用插件平台） | **吸收 Paseo/Orca**：同一 Core `pluginId` 统管后台（MCP/hooks/import）与 Desktop UI 声明；Desktop 绝不维护第二套启停状态。 |
| **执行边界与隔离** | 同 UID Node extHost（非 OS 沙箱） | Client `Function` + Child Process（非沙箱） | `data` / `declarative` / `trusted-worker` 分级 + `generation` 重检 | 无第三方代码执行 | **吸收 Orca 分级与 `generation`**：首版仅 `Data` + `Declarative`，杜绝 Paseo 的 `Function` 求值与 VS Code 任意 JS 扩展。 |
| **故障与卸载清理** | `DisposableStore` + 熔断重启限制 | 按连接与来源归属的订阅清理 | `PluginSupervisor` 撤权与代次屏障 | Receipt + 限流预算 | **吸收三者优点**：每次插件激活绑定 `instanceGeneration`；`disabling/draining` 期间 UI 立即置灰阻断新动作、撤销订阅并展示排空态；崩溃限次降级不无限重启。 |
| **声明式 UI 长期扩展瓶颈** | 全能力 WebView | 全能力 React 组件 | 少量声明式点（部分 reserved-empty） | 内置专用视图 | **警惕“纯静态模板不够用”陷阱**：静态表/列表撑不住真实工程插件（如 GitHub PR / CI 日志 / 审批面板），但又不能一上来开不安全任意 JS。 |

### 推荐的三阶段演进路线（不与 HP-21 冲突，作为 Desktop 侧对接预期）

1. **阶段 P4a（HP-21 首版：可信结构化声明式宿主）**：
   - 仅开放有真实内置/首批集成消费者（如 Session Import、GitHub/CI 集成）的 4 个贡献点：**Commands、Views（带标准数据外壳）、Settings 项、Status/Timeline 摘要**。
   - **关键增强（弥补 `DT-NEON-F09`）**：Desktop 为声明式视图提供统一的 **Typed Data Shell**（支持 cursor 分页、关键字过滤、手动刷新、AbortSignal 取消、有界条数上限、稳定错误码与 `degraded`/`disabling` 状态条），后台动作全部映射为 Core 鉴权的 Typed Host Action。
2. **阶段 P4b（结构化交互增强，仍零第三方代码）**：
   - 支持声明式只读详情抽屉（Markdown + 结构化键值 + 跳转文件/Diff 链接）、受控表单（带 JSON Schema 校验后提交 Typed Host Action）以及受控 Composer 附着（插件只产出只读引用芯片或文本片段，绝不直接调用写工具或静默发送消息）。
3. **远期（仅当真实业务证明声明式触顶且通过独立安全验收）**：
   - 参考 Core `PLUGIN_PLATFORM_EVOLUTION.md` §4 的 `Isolated UI` profile：在经过实测验证（CSP、独立 origin、受限消息桥、无网络/存储/原生权限逃逸）的隔离 WebView 中按需开放定制只读视图，默认关闭；绝不因为局部诉求在主 WebView 内加载任意第三方 JS。

---

## 4. IDE 开源组件复用与 Diff/代码高亮唯一推荐（对应 §7.4）

### 4.1 十二个 IDE 表面逐项评估矩阵

| 表面 | 复用策略 | 内存/冷启动 | WKWebView & 中文 IME | 权限与 Core 权威 | 维护成本 & Agent 适配 | 裁决与行动 |
|---|---|---|---|---|---|---|
| **1. 文本编辑器** | 直接复用 `@codingame/monaco-vscode-editor-api` 部件 | 重（7.3 MiB，+492 MiB 级，仅 IDE 懒加载） | WKWebView 已过 V1–V3/V5–V8；**V4 中文 IME 仍待 Owner 实机过关** | 文本只经 Core `ReadWorkspaceFile`，写入须经 `CORE-REQ-02` CAS+Lease | 低（共享上游内核），支持断点槽/只读/黏性滚动 | **保持复用**；推 Q4 立项 `CORE-REQ-02` 写 + Owner 尽快完成 V4 IME 验收。 |
| **2. TextMate 语法与主题** | IDE 内由 Monaco 复用；**Agents/Patch 内改由 Shiki 复用同一 TextMate 生态** | Shiki JS 引擎仅 ~80–150 KB gzip + 按需语法 | 零 WASM、零 Worker、零 WKWebView 风险 | 纯只读文本渲染 | 极低，彻底删除 `lib/syntax.ts` | **双端同生态、零重型泄露**（详见 §4.2）。 |
| **3. Diff 差异视图** | **分层策略**：Patch Review 保留轻量 Patch Viewer + Shiki；IDE 全文件 Diff 等 `CORE-REQ-18` 后用 `monaco.editor.createDiffEditor` | Patch Viewer 极轻；Monaco Diff 复用 IDE 已加载实例 | 均无 IME 风险（只读）；未来右侧可写继承 V4 | 严禁从截断 Patch 伪造双侧模型；全文件对比须 Core 原子双侧读 | 避免两套竞态修补与伪 Diff 缺陷 | **采纳分层唯一推荐**（详见 §4.2）。 |
| **4. 对话代码块（Chat）** | **改用 `shiki/core`（JS 引擎）**，拒绝 `monaco.editor.colorize` | ~80–150 KB，Agents 模式 **0 MiB Monaco 税** | 同步/微任务渲染，WKWebView 零 Worker 抖动 | 纯展示，零权限面 | 低，与 Diff Patch 共用单一封装 `lib/highlight.ts` | **立即替代 `DT-03b`**。 |
| **5. Explorer** | 保留 LC 视图（数据走 Core `ListDir`/`SessionListDir`） | 极轻 | 原生 HTML 树，无兼容问题 | 100% 遵循 Core 路径与受保护目录护栏 | 低；无需接管 VS Code 文件系统提供者 | **保持 LC 实现**，DT-07 微调行高与焦点环即可。 |
| **6. Search** | 保留 LC 视图（数据走 Core `SearchText`） | 极轻 | 无兼容问题 | Core `rg` 限流与路径隔离 | 低；功能缺口在 `CORE-REQ-04`（正则/大小写/Glob） | **保持 LC 实现**，等 `CORE-REQ-04` 后补选项开关。 |
| **7. SCM** | 保留 LC 视图（数据走 Core `Git*`/`SessionGit*`） | 极轻 | 无兼容问题 | Core 控制工作树与提交边界 | 低；与 Active Worktree Tether 天然一致 | **保持 LC 实现**，等 `CORE-REQ-05` 补分支/Hunk 操作。 |
| **8. Editor Groups & Tabs** | 保留 LC Store（`LC-D16`） | 极轻 | 已有完整视觉与键盘测试 | 与 Worktree Tether 按检出切布局无缝结合 | ~200 行清晰状态机，避免与 VS Code 内部存储双源冲突 | **坚定保持 LC 实现**，不挂 `renderEditorPart`。 |
| **9. Status Bar** | LC 轻量声明式宿主（`DT-01e`） | 极轻 | 无障碍 ARIA 清晰 | 仅展示 Core/Tether/Monaco 真实数据源 | 极低；VS Code 状态栏服务深度绑定其内部 Service 不适合搬入 | **LC 实现**（修正 LSP Tether 与光标微 Store）。 |
| **10. Terminal** | 直接复用 `@xterm/xterm` ^6 + `@xterm/addon-fit`（懒加载） | 中等，按需加载 | 已打包验收 | PTY 归属随 HP-16 迁入 Daemon，视图保持 xterm.js | 低；`DT-03g` 多终端仅增面板内子 Tab | **保持复用**。 |
| **11. LSP** | 后台由 Core 管理（HP-17）；前端消费诊断经 Monaco `setModelMarkers` | 零前端语言服务器开销 | 无兼容问题 | 进程与工作区权限全在 Core，禁直连 `monaco-languageclient` | 低；须先修 `useLSPController` 对齐 IDE Tether | **保持 Core 后台 + Monaco 标记展示**。 |
| **12. DAP** | 后台由 Core 管理（HP-17）；前端复用 LC 调试视图 + Monaco 断点槽 | 轻（已打包验收真实 `lldb-dap`） | 无兼容问题 | 租约、权限与断联不续跑由 Core 守护 | 中；待 `CORE-REQ-14/15` 补齐程序输出与配置态 | **保持现状**。 |

### 4.2 DR-03 唯一技术推荐：Shiki 轻量高亮 + 两层 Diff 架构

为彻底解决 `DT-DR-03` 并避免在“为了形式复用破坏 C3”与“保留 72 行手写高亮器违背 `LC-D20`”之间两难，给出**唯一推荐方案**：

1. **统一轻量高亮引擎（立即实施，替代原 `DT-03b`）**：
   - 引入 `shiki` 的细粒度入口（`shiki/core` + `shiki/engine/javascript` + 常用 15–20 种语言按需 `import()` + VS Code 默认 `dark-plus` / `light-plus` 主题），封装为单一模块 `frontend/src/lib/highlight.ts`。
   - **同时服务于**：`thread/CodeBlock.tsx` 与 `review/ReviewDiffViewer.tsx`（及三处 Diff 调用方），立即删除 `frontend/src/lib/syntax.ts` 与 `components/code/SyntaxLine.tsx`。
   - **为什么胜过 `monaco.editor.colorize`**：
     - 同一套 VS Code TextMate 语法与配色，无视觉割裂；
     - 纯 JS 正则引擎，**0 WASM、0 Web Worker、0 Monaco 服务初始化**，Agents 模式彻底维持 0 MiB Monaco 内存增量；
     - 支持同步降级无色等宽文本 + 微任务异步替换，不阻塞消息流滚动。
2. **两层 Diff 架构（诚实区分 Patch Review 与 Full-File Diff）**：
   - **第一层：Patch Review（Agents“变更”页、SCM 快速审阅、只读补丁视图）**——保留 `ReviewDiffViewer` 的 Unified/Split 补丁展示定位，接入 Shiki 逐行高亮，并可选增加极轻的**词级行内差异（character/word diff）与 Hunk 折叠**（若希望进一步减少自维护代码，可做 30 分钟原型对比 `@pierre/diffs` 或保留精简的 139 行 `ReviewDiffViewer` + Shiki；因现有 `ReviewDiffViewer` 已有分块渲染、双栏自适应与完整测试，接入 Shiki + 轻量 word-diff 往往性价比最高）。
   - **第二层：全文件交互式 Monaco Diff Editor（仅 IDE 模式，等 `CORE-REQ-18`）**——当 Core 交付原子、有界、受权限约束的 `GitDiffPair` / `SessionGitDiffPair` 后，在 IDE 内复用已激活的 Monaco 实例调用 `monaco.editor.createDiffEditor`（补齐 `diffEditor.insertedTextBackground` / `removedTextBackground` 等 token 映射），并在 `CORE-REQ-02` 写入落地后自然演进为“右侧可编辑 Diff”。

### 4.3 高价值前置体验机会：`⌘L` 选区引用到 Agent（`REC-06`）

- 现状：`LC-D12` 与 `RC-NEW-06` 已将 `⌘L` 定义为无条件“询问 Agent”（有选区时附带血统引用），当前只实现了把焦点移进 Agent Composer，尚未附带选区引用；`DESKTOP_EXECUTION_ROADMAP.md:51` 把它和编辑保存混在 `DT-03` 后期。
- **独立洞察**：`I3-E1` 的只读 Monaco 编辑器**已经完整支持鼠标/键盘选区**，且 `useWorkspaceFile` 已持有 `path`、`WorkspaceFile.Revision` 与 `CheckoutEndpoint`（工作树身份）！实现“在只读编辑器或 Diff 中选中代码按 `⌘L` → 向 IDE Agent 面板或当前对话插入带 `path:startLine-endLine@rev` 的引用芯片”**完全不需要等待 `CORE-REQ-02` 写入**，实现成本仅 1 个小切片，却能立刻打通 Devin / Cursor 式“读代码 → 圈选问 Agent”的核心日常闭环！

---

## 5. 产品改进建议总览（改进前后对比、价值、成本与优先级）

| 编号 | 改进项 | 改进前（Opus 原案） | 改进后（Neon 方案） | 实际产品价值 | 实现成本 | 推荐优先级 |
|---|---|---|---|---|---|---|
| `REC-01` | **状态自适应统一认知条 + IDE 面板适配** | 会话顶常驻 40px 6 段监控条（含 2 项假数据 + 2 项重复），未考虑 IDE 340px `AgentPanel` | 空闲零新增高度，运行合并进 `ThreadProgress`，阻塞单行带行动钮，IDE 面板 `@container` 微芯片，禁抢 `HubStream` | 消除仪表盘感与 ~40px Chrome 税；同时修好 Agents 与 IDE 双场景可读性 | 低（与原 `DT-02a` 相当甚至更少代码） | **P1（随 `DT-02a`）** |
| `REC-02` | **产品化 `ContextInspector` + 突出 `experience` 反例与新鲜度** | 原样挂载调试样式的 `ContextEvidencePanel`（刷新清屏、无过期、未感知已有 `experience` 节点） | Lumen Glass 样式、刷新保旧值、实时过期标记、专项呈现 `experience` 经验反例卡与 `stale` 证据警示 | 首次把 LC Cognitive Core 的核心差异化能力诚实地交付给用户 | 中（约 1–1.5 天） | **P1（随 `DT-02b`）** |
| `REC-03` | **用只读租约徽标替代挂载 `EditingPanel`** | 直接挂入含未确认 `releaseWriteLease`、4096 字符手工输入框、已删 `.pd-*` 样式与失忆事件的 `EditingPanel` | 在“文件”页既有列表行内展示只读租约持有人+TTL 徽标，删除内部调试组件 | 守住只读认知边界、消除误放写锁风险、保持界面干净 | 低（比强修 `EditingPanel` 更省） | **P1（替代 `DT-02c`）** |
| `REC-04` | **Shiki（JS 引擎）统一接管对话与 Patch Diff 高亮** | `DT-03b` 用 `monaco.editor.colorize` 击穿 Agents C3；`DT-03a` 强上无双侧输入的 Monaco Diff | `shiki/core` + JS 引擎统一替换 `lib/syntax.ts`，可选加轻量行内 word-diff；全文件 Monaco Diff 等 `CORE-REQ-18` | 零 Core 阻塞立即可交；Agents 保持 0 MiB Monaco 税；彻底符合 `LC-D20` | 低（0.5–1 天） | **P1（首批立即做）** |
| `REC-05` | **精简 DT-01 + 加固 `ContributionBoundary` + 修 IDE 状态栏** | 10 点一刀切抽象（强拆 2 面板/11 设置/90 行时间线），状态栏 LSP 错绑 Agents 会话且光标未接通 | 聚焦命令单表、完整 `native-menu.json`、`resetKeys` 错误边界与 Tether 对齐状态栏+光标微 Store；推迟无消费者表 | 减少 ~40% 无收益重构工作量，提前补齐真实故障隔离与 IDE 信息准确性 | 低（比原 DT-01 更省） | **P1（首批立即做）** |
| `REC-06` | **前置交付 `⌘L` 选区引用到 Agent** | 排在后期与写能力捆绑 | 复用只读 Monaco 选区 + `WorkspaceFile.Revision` + Tether 工作树，一键引用代码片段进 Agent 面板 | 零 Core 依赖即刻提升 IDE + Agent 协作核心体验 | 低（0.5–1 天） | **P1（紧随 `DT-03b`）** |
| `REC-07` | **三阶段插件声明式数据外壳预期** | 仅列 5 种静态渲染器名称，缺少 `degraded`/`disabling` 与分页/取消协议 | 对齐 Core `generation`/过渡态，规划统一有界 Data Shell（分页/取消/过滤/错误码），不与 HP-21 竞争 | 防止 `DT-06` 首版落地即触顶或倒退回特化硬编码 | 零（当前仅文档预留） | **P3（随 HP-P4 落地）** |
