# LumenCortex Desktop 2.0 实施优先级、价值评分与验收路线（Carbon Review）

> **执行纲领（严格对齐工作区 `AGENTS.md` 主线优先与机会评分法则）**：  
> 优先打通到达可观测里程碑的最短安全路径；区分**硬阻塞项（Blocker）**与**非阻塞优化项（Scored Non-Blocker：`Score = 8V + 5R + 4T + 3E`）**。严禁在核心底座尚未升级、文件读写尚未打通前空转打磨边角功能。

---

## 1. 总体路线与里程碑依赖拓扑（M0 → M5）

```mermaid
flowchart LR
  M0["M0: Core 发版打 Tag (b21049c) + 整合 27880d8 Go 适配层 [OD-01 Blocker]"]
  M1["M1: Shell R3 纠偏 (42px 顶栏/硬拖拽/8px Tab) + ⌘E 双透镜骨架"]
  M2["M2: Agents 任务台首页 + All Sessions + Settings 搜索/草稿/收编"]
  M3["M3: 认知工作区 (X-Ray/图谱) + 证据门禁交付台 + Agent 调试"]
  M4["M4: IDE-0 只读浏览 + 伴随分屏 ⌘\\ + LSP 导航 + ⌘L 血统总线"]
  M5["M5: IDE-1 CodeMirror 6 + WriteLease 共编 + 双栖 DAP 接管 [CORE-REQ-02 + OD-05]"]
  V21["2.1 演进池: 多窗口 · 多项目 · LSP覆盖层 · Hunk 暂存 · Hot Exit"]

  M0 --> M1
  M1 --> M2
  M0 --> M3
  M2 --> M3
  M1 --> M4
  M0 --> M4
  M4 --> M5
  M3 --> M5
  M5 -.-> V21
```

---

## 2. 硬性前置门禁（Owner 授权与阻塞项清单）

在进入对应里程碑前，以下三项不属于前端可自行绕过的决策，必须由 Owner 明确拍板：

| 门禁 ID | 涉及决定 | 阻塞阶段 | 解除条件与影响 |
|---|---|---|---|
| **GATE-01 (`OD-01`)** | **Core 发版与升级** | **阻塞 M0 / M3 / M4** | 授权 Core 基于 `b21049c` 走 `release-check.sh --mode release` 打出正式 Tag（如 `v0.2.0`），随后将 Desktop `go.mod` 从 `v0.1.4` 升级并合并 `27880d8` 经审计的 Go 适配层。 |
| **GATE-02 (`CORE-REQ-02`)** | **Core 宿主文件读写与修改原语** | **阻塞 M4(读) / M5(写)** | 立项 Core ADR 并实现 `ReadHostFile`（≤4MiB/含 Revision）、`CommitHostEdit`（CAS + WriteLease 冲突返回）与 `MutateHostPath`。不经 Core 绝不允许前端直接写盘。 |
| **GATE-03 (`OD-05`)** | **引入 CodeMirror 6 编辑器依赖** | **阻塞 M5** | 批准前端引入 `@codemirror/*` 包组（经封装隔离于 `ide-workspace/editor`，不锁死工作台）；M4 阶段用现有 `SyntaxLine` + 虚拟列表先交付零新增依赖的只读 IDE-0。 |

---

## 3. 分阶段交付内容与非阻塞项 `8V + 5R + 4T + 3E` 评分

> **评分标准**：`V` = 对 Owner 里程碑价值（0–5），`R` = 实质风险降低（0–5），`T` = 时间紧迫度（0–5），`E` = 实现易用/低耗程度（5=极省，0=昂贵）。`HIGH 80–100` 随主线推进，`MEDIUM 50–79` 排期至合适阶段，`LOW 0–49` 留待 2.1。

### M0：地基打通（Core Release + Harness Go 适配合并）
- **核心动作**：Core 发新 Tag → Desktop `go.mod` 升级并修复 `internal/backend/lsp.go:40` 编译变更 → 合并 `27880d8` 中高质量 Go 适配层（修复 `HB-01` Stop 参数硬编码与 `HB-02` 哨兵错误）→ 落地 `GetCapabilities` 接口。
- **不包含**：绝不合入 `27880d8` 中堆叠 11 个面板的 `{ kind: "runtime" }` 大瀑布页面。

### M1：Application Shell R3 纠偏与双透镜框架（无 Core 升级依赖，可与 M0 并行先跑）
| 工作项 | 类型 / 得分 | 核心交付与约束 |
|---|---|---|
| 修复 Title Deck `42px` + 硬拖拽保留区 `96px` (`RC-CHG-01`) | **P1 Blocker** | 彻底根治开多 Tab 窗体不可拖动 Bug；校准交通灯 `76px` 留白 |
| 同心圆角 `R3` 校准 + `8px` 精雕 Tab + 延迟重排 (`RC-CHG-02`, `RC-ENH-01`) | `V4 R4 T4 E5 = 83 (HIGH)` | 统一 `tokens.css` 与 `design-system.md`；加入 `All Tabs ▾` 模糊搜索 |
| 分透镜独立 Tab 集 + `⌘E` 分段开关 + `Focus Pulse` 胶囊 | **主线核心** | `lcx-workbench:v2` 存储与 v1 自动迁移；`Status Strip` 常驻 `24px` |
| 活动栏收敛（Agents 4项 / IDE 5项） + 伴随分屏 `⌘\` 容器 | **主线核心** | `≥1040px` 支持右侧 `28px` 头条伴随分屏；`PageBar` 缩至 `36px` |

### M2：Agents 任务台首页、会话调度与 Settings 升级
| 工作项 | 类型 / 得分 | 核心交付与约束 |
|---|---|---|
| `Agents Home`（Composer 优先 + Attention 分诊流） | **主线核心** | 替换空白“新对话”占位页；绝不把重型看板塞进首页 |
| `All Sessions`（表格式列表 + 可选 4 列状态看板 + 批量归档） | `V4 R3 T3 E4 = 71 (MEDIUM-HIGH)` | 看板严格只读派生，带显式动词按钮，禁止卡片拖拽改运行态 |
| Settings `⌘F` 搜索、显式 `SettingsDraftStore`、6 大域及 `AgentsPage` 收编 | `V5 R4 T3 E4 = 84 (HIGH)` | 去除隐式 DOM 留存风险；标注 4 级作用域与 `ADR-0013` Trust 门 |
| 反疲劳系统通知 + 铃铛 Inbox + `Esc Esc` 防误触中断 | `V4 R3 T3 E4 = 71` | 1 终态最多 1 次 OS 通知；支持运行中客户端排队消息编辑/撤回 |

### M3：认知工程工作区与证据交付（依赖 M0 Core Tag）
| 工作项 | 类型 / 得分 | 核心交付与约束 |
|---|---|---|
| `Task Details`（Hub WorkUnit DAG + Check 实测输出 + Worker 树） | **主线核心** | 落地可观测阶段进展，完全取代隐藏思维链猜疑 |
| **创新 4**：`Diff Review` 语义分组 + `VerifyDelivery` 飞行检查交付台 | `V5 R5 T4 E4 = 93 (HIGH)` | 整合 `WorktreeHandoffPlan`，重叠文件显式阻塞拦截 |
| **创新 3**：`Cognitive Inspector` 双栏图谱 + **Context Budget X-Ray** | `V5 R4 T3 E3 = 81 (HIGH)` | 展示 `ADR-0024` 上下文窗口占比与节点 `Validation / Freshness` |
| **创新 2 (半程)**：Agent 运行断点控制器（`AgentDebugSnapshot` + `ControlAgentDebug`） | `V4 R3 T3 E4 = 71` | 不依赖代码编辑器即可提前交付 Agent 单步断点控制 |
| Inspector 主体协议（Subject Protocol + 钉住开关 `📌`） | `V4 R3 T2 E4 = 67` | 支持聚焦切换为 `Session / WorkUnit / ToolCall / CognitiveNode` |

### M4：IDE-0 只读穿透工作区与多终端（依赖 M0 + M1 + `CORE-REQ-02` 只读部分）
| 工作项 | 类型 / 得分 | 核心交付与约束 |
|---|---|---|
| **Active Worktree Tether**：`⌘E` 自动系留 Worktree + Co-Pilot 副驾驶 | **主线核心** | 切换至 IDE 时 Explorer/Search/Git/Terminal/LSP 自动对齐会话工作树 |
| `Explorer`（含 Git 修饰 + **WriteLease 青色锁标**）+ 只读高速文件查看器 + `⌘P` 快速打开 | **主线核心** | 基于既有 `SyntaxLine` 虚拟化实现，不等待 CodeMirror 选型即可验证全流程 |
| Core LSP 只读查询（Hover / F12 定义 / 引用 / 符号 / 文件诊断）+ `Search` 视图 | `V4 R4 T3 E4 = 76` | 将现有 `SearchText` 升级出可见左侧栏与固定 Tab |
| **创新 6**：`⌘L` 全域血统引文总线 + 多标签 PTY 终端（释放 8 并发 PTY） | `V5 R4 T4 E4 = 88 (HIGH)` | 支持从编辑器、Diff、终端精准选区并附带 `FileRevision` 投喂 Agent |

### M5：IDE-1 可写协同与双栖调试收官（依赖 `CORE-REQ-02` 写入 + `OD-05` CodeMirror 6）
| 工作项 | 类型 / 得分 | 核心交付与约束 |
|---|---|---|
| 接入 **CodeMirror 6** + **创新 1**：**Write-Lease 非锁死共编护栏** | **主线核心** | 通过 `CommitHostEdit(baseRev)` 写入磁盘，被 Agent 持锁文件安全只读保护 |
| Explorer 文件增删改重命名（`MutateHostPath`）+ 外部修改冲突条 | `V4 R4 T3 E3 = 73` | 严格限制在受控 Worktree 边界内 |
| **创新 2 (完整版)**：统一双平面调试器 + `DebugTakeover` 控制权交接 + Breakpoint 槽 | `V4 R4 T2 E3 = 69` | 集成 `27880d8` DAP 适配层，提供完整栈帧/变量/Console 求值 |
| 双密度挡位（`Comfortable` / `Compact`）+ 全站 WKWebView 帧率调优 | `V3 R2 T2 E4 = 54` | 实测 `ResizeObserver` 防抖后拖动 P95 帧间隔 `≤ 16.7ms` |

### 2.1 演进保留池（明确不挤占 2.0 关键路径）
| 延期项 | `8V+5R+4T+3E` 得分 | 延后触发依据 |
|---|---|---|
| 多窗口拆窗 (`OD-13`) & 多项目引擎 (`OD-03`) | `V3 R1 T1 E0 = 33 (LOW)` | 需重塑 Wails 窗口模型及全套 Go API 签名 |
| 未保存缓冲区实时 LSP 覆盖层 (`CORE-REQ-06`) | `V4 R1 T1 E1 = 44 (LOW)` | 2.0 保存即更新诊断已满足“精修”定位 |
| Hunk 级 Git 暂存 (`CORE-REQ-05`) & Hot Exit (`OD-15`) | `V3 R2 T1 E1 = 41 (LOW)` | 需新建安全磁盘缓冲与交互式 Patch 引擎 |
| 交互式快捷键修改器 & 活动栏图标拖序 | `V2 R1 T1 E2 = 31 (LOW)` | 默认键位表经过冲突核对，2.0 只需读检索 |

---

## 4. 三层验收体系（保证设计真正落地）

每个里程碑完成时必须依次通过以下三层门槛，缺一不可：
1. **第一层：静态与单元契约（Vitest + Go Test + Architecture Gate）**
   - `frontend/src/test/architecture.test.ts` 保持强约束：非测试 `.tsx ≤ 350` 行、`window.go/runtime` 仅限 `lib/bridge.ts`、全部 CSS Token 与 `@keyframes` 存在定义；追加两条新规则：`workbench/store` 禁止 `import lib/bridge`；仅 `resources/*` 可直接订阅运行事件。
   - Go 侧所有新增/合并适配层跑通 `go test -count=1 ./...` 与 `go vet ./...`。
2. **第二层：打包态 WKWebView + 真实 Go 引擎探针（`uiprobe` + Playwright 对比度/宽度检查）**
   - 每个切片更新 `scripts/ui-probe/scenarios/` 自动化场景，在真 `LumenCortex Desktop.app` 内核验证 4 档宽度（`1440 / 1180 / 820 / 560`）、Dark/Light 双主题对比度、真实中文文案渲染、焦点回归与动画帧率。
3. **第三层：Owner 真机物理输入终验（`OWNER_CHECK`）**
   - 专门核实探针无法仿真的原生 macOS 链路：真鼠标拖动标题行 `96px` 保留区移动窗口、真拖动 Tab 不挪动窗口、中文拼音输入法（IME）候选窗选词期间快捷键零误触发、`⌘E`/`⌘W`/`⌃Tab`/`⌘L` 在真实 WKWebView 与终端焦点中的原生态响应。
