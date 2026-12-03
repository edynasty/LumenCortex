# 19 — 独立 Core 生产缺陷交接报告：`COG-EXPERIENCE-STEP-DEADLOCK`

- **定位与归属**：本文件为独立 Core 生产缺陷技术交接材料（响应 Phase 5 §12、Phase 6 Owner §10、`OPUS-ECA-21`、`P5-L4-14` 与集成依赖登记 **`IDEP-P5-5`**）。
- **边界约束**：**绝不与 ECA 架构修改捆绑；严禁在 `fix/cognitive-eca-phase5-findings`、`research/cognitive-eca` 或 Core 2.0 活跃开发分支上擅自改动 Core 生产共享代码**。由 Core 主线负责人评估排期并在独立修复分支实施与验证。
- **核验基线**：Core `main` @ `d0e631d4830ee82b2f1e91bc1367e8b1915928da`（已逐行核实真实生产调用链，并由独立可执行规范测试 [`internal/cogevo/eca/experience_deadlock_spec_test.go`](../../internal/cogevo/eca/experience_deadlock_spec_test.go) 在真实 `knowledge`、`toolset` 与临时 SQLite `session.Store` 上端到端复现）。

---

## 1. 真实生产调用链与完整语义核实（含 Phase 6 `P5-L4-14` 补全）

经逐行核实 `LumenCortex-Core` 生产源码并用 `TestPhase6CoreDefect_COGExperienceStepDeadlockSpec` 实测验证，与 Experience 提取、模型工具 Schema、验证、应用准入和复现归因相关的完整调用链如下：

| 阶段 | 精确源码位置 | 实际生产约束与语义 |
|---|---|---|
| **1. 轨迹步数提取上限（1–16 步）与评估检查截断（>8 checks）** | `internal/knowledge/experience.go:25-26`<br>`internal/session/experience.go:56, 68, 88, 100-103` | `MaxExperienceSteps = 16`，`MaxExperienceChecks = 8`。`Store.ExperienceOrigin` 读取最多 `17` 条 `derived_origins`（`kind='execution'`），步数 $\le 16$ 时保留全轨迹；**同时（`P5-L4-14` 补齐）**，当同一源会话存在 $> 8$ 条 `eval_results` 记录时，即使执行步数仅 1 步，`experience.go:100-102` 也会将 `origin.Trace.Truncated = true`！ |
| **2. 经验提案策略长度（1–8 文本步）** | `internal/knowledge/experience.go:56` | `ExperienceProposal.Validate()` 要求 `1 <= len(p.Strategy) <= 8`（文本建议条数上限，与执行轨迹步数 `Origin.Trace.Steps` 不同）。 |
| **3. 源轨迹失败步拒收（`P5-L4-09/14` 补齐）** | `runtime/experience.go:210-211` | `validateExperience` 检查 `else if x.Origin.Trace.Failed() && x.Definition.ExpectedResult == "passed"`，直接将状态置为 **`ExperienceRejected`**（原因 `"failed_origin_action_is_not_success"`）。**关键架构影响**：任何包含“先失败 → 探针 → 修复 → 重跑通过”的同运行对比片段（`Trace.Failed() == true`），无论步数是否 $\le 8$，均无法通过 Core 现有正向 Experience 验证器。 |
| **4. 模型侧工具 Schema 上限（1–8 动作，`P5-L4-14` 补齐）** | `internal/toolset/cognitive.go:21` | `apply_experience` 的 JSON Schema 硬编码 `"actions": {"type": "array", "minItems": 1, "maxItems": 8, ...}`。**若方案 A1 仅放宽 `runtime` 与 `session` 而漏改此处，模型侧工具校验仍会阻断 9–16 步动作数组！** |
| **5. 运行时应用入口上限（1–8 动作）** | `runtime/experience_execution.go:166-169` | `cognitiveAccess.apply` 在入口硬检：`if len(actions) < 1 || len(actions) > 8 { return ..., errors.New("one to eight actions required") }`。 |
| **6. 存储事务唯一准入点（1–8 动作）** | `internal/session/cognitive_completion.go:46-49, 109` | `Store.BeginExperienceApplication` 双重硬检 `len(a.Actions) < 1 || len(a.Actions) > 8`（返回 `"invalid experience application"`），随后在同一写事务中调用 `matchExperienceActions(ctx, conn, x, a.Actions)`。 |
| **7. 动作序列精确匹配（全轨迹步数 + 工具名 + 规范 `ArgsDigest`）** | `internal/session/experience_actions.go:68-92` | `matchExperienceActions` 强制要求：(a) `!Incomplete && !Truncated`；(b) **`len(steps) != len(actions)` 即拒绝**（`"application must match the origin's complete action sequence"`）；(c) 逐位置比较 `step.Tool == actions[i].Tool` 且 **`canonicalActionDigest(...) == actions[i].ArgsDigest`**（`"application action differs from the observed procedure"`）。 |
| **8. 复现判定（全轨迹步数 + 逐位置 `Outcome`）** | `internal/knowledge/application.go:61-71` | `Application.Reproduced(steps)` 要求 `a.Executed() && len(steps) == len(a.Actions)` 且逐位置 `action.Outcome == steps[i].Outcome`（不重复校验 `ArgsDigest`，因准入阶段已在第 7 步强校验）。 |

---

## 2. 缺陷本质与双审证据统一澄清

1. **确凿的容量集合无交集缺陷（契约容量死结，非并发死锁）**：
   - 当某源会话的合法非截断执行轨迹长度为 **$9 \le |\text{Origin.Trace.Steps}| \le 16$** 且 `eval_results <= 8` 时：
     - `Store.ExperienceOrigin` 合法提取 9–16 步且 `Truncated = false`、`Incomplete = false`；
     - 在任何后续会话调用 `apply_experience` 时：提交 $\le 8$ 个动作被 `matchExperienceActions:73` 与 `Application.Reproduced:62` 以步数不相等拒绝；提交 $9..16$ 个动作又被 `internal/toolset/cognitive.go:21`（`"maxItems": 8`）、`runtime/experience_execution.go:167` 与 `internal/session/cognitive_completion.go:47` 以 `1..8` 上限拒绝；
   - 结果：所有 **9–16 步的完整正例经验在现行生产契约下 100% 永远无法被应用、复现或经应用获得验证支持**。
2. **补充暴露的两项独立契约事实（Phase 6 `P5-L4-09/14` 实证）**：
   - **Check 截断耦合（`session/experience.go:101`）**：超过 8 条 `eval_results` 会置位同一个 `origin.Trace.Truncated = true` 标志，进而导致 `validateExperience` 与 `matchExperienceActions` 直接拒收该经验，即便执行轨迹仅 1 步。
   - **失败步 origin 拒收（`runtime/experience.go:210`）**：Core 现有正向 `Experience` 验证语义要求整个源运行无任何失败步骤（`!Trace.Failed()`），这与“失败 → 探针 → 修复 → 重跑通过”的 L4 对比诊断片段存在本质语义边界——**ECA L4 不得伪称可将此类片段无损投射到 Core 正向 `Experience` 中**（详见 [`07-learning-architecture.md`](07-learning-architecture.md) 与 `ProjectToExperienceProposal`）。
3. **对 `OPUS-ECA-21` 与 Astra `CORE_2_0_COMPATIBILITY.md` 的精确统一**：
   - 真实生产 `apply_experience` 路径通过 `matchExperienceActions` 逐位置强校验规范化 `ArgsDigest`（`experience_actions.go:84-90`），但该事实已由真实代码链与可执行测试证实，彻底废弃 Phase 4 `EXP-010` Part 5 的字符串常量伪造口径。

---

## 3. 最小修复设计选项与方案 A1 的 5 处隐含卡点（`P6-AUD-DEADLOCK-01`，供 Core 主线裁决 `IDEP-P5-5`）

### 3.1 方案 A1 超越“三点 `8 -> 16`”的 5 处隐含卡点（Phase 7 补全）

Astra Phase 6 独立审计（`L3_L4_AUDIT.md` §4.2，`P6-AUD-DEADLOCK-01`）经真实 Core 包追踪实证：若方案 A1 仅将 `toolset/cognitive.go:21`、`runtime/experience_execution.go:167` 与 `session/cognitive_completion.go:47` 的 `8` 改为 `16`，9–16 步 Experience 在 Core 生产链路上仍受以下 **5 处隐含卡点**制约：

| 卡点编号 | 精确 Core 生产源码位置 | 实测阻断机制 |
|---|---|---|
| **`#C-H1`** | `runtime/experience_execution.go:35` | `decodeCognitiveInput` 强制单次工具调用 JSON `<= 32,768 B`；16 个中等写入动作（约 `2.2 KB/步`）序列化即超 `36 KB` 被直接拒收（`"cognitive input exceeds bound"`） |
| **`#C-H2`** | `internal/knowledge/experience.go:56` + `runtime/experience_reuse.go:77` | `ExperienceProposal.Strategy` 上限仍为 `8` 条文本，且 `adopt_experience` **完全不向消费侧返回 `Origin.Trace.Steps` 的步数/工具名/参数摘要**，消费侧模型无法盲猜出与 9–16 步源轨迹逐位置 SHA-256 `ArgsDigest` 一致的调用序列 |
| **`#C-H3`** | `internal/session/experience.go:55` vs `internal/agent/callback.go:38-52, 168, 181-186, 269` | `Store.ExperienceOrigin` 合法提取 `edit_go`、`lsp_rename` 等工具进入 `Origin.Trace.Steps`，但执行阶段 `callbackDispatcher` 沙箱硬拒这些工具（`"tool is outside the execution sandbox"`），导致 1–16 步均落入 `state="unknown"` |
| **`#C-H4`** | `internal/agent/loop.go:725-727` & `internal/agent/callback.go:252` | 16 个嵌套动作共享外层**单次 `apply_experience` 的 `ToolDeadline`**，9–16 步 `bash` 构建/测试极易中途超时并留下半途工作区副作用 |
| **`#C-H5`** | `internal/session/experience.go:100-102` | 同一源会话累积 `> 8` 条 `eval_results` 会置位同一个 `origin.Trace.Truncated = true`，在 `validateExperience:206` 与 `matchExperienceActions:69` 两处同时封死 1–16 步经验 |

### 3.2 修复设计选项对比（**明确推荐方案 A2**）

| 选项 | 完整改动点 | 语义效果与权衡 | 推荐度 |
|---|---|---|---|
| **方案 A2（优先推荐：保持单次应用上限 8 步，提取侧显式对齐并拆分截断标志）** | 1. 保持单次 `apply_experience` `<= 8` 步安全半径与 `toolset` Schema 不变；<br>2. 将 `MaxExperienceSteps` 明确区分为观测上限（16）与可精确重放上限（`MaxExecutableExperienceSteps = 8`），`>8` 步源轨迹在提取/验证阶段显式标为仅指导不可精确重放；<br>3. 拆分 `StepsTruncated` 与 `ChecksTruncated`（解耦 `#C-H5`），并在提取期过滤 `#C-H3` 沙箱外工具或显式标记不可自动重放 | 零扩大单次工具执行半径、规避 `#C-H1`/`#C-H2`/`#C-H4` 大规模协议改动，同时根治隐式 9–16 步死结与 `#C-H3`/`#C-H5` | **强烈优先推荐（Core 主线首选）** |
| **方案 A1（完整放宽至 16 步 — 需同时解耦 `#C-H1..#C-H5`）** | 除三处 `8 -> 16`（`toolset/cognitive.go:21`、`runtime/experience_execution.go:167`、`session/cognitive_completion.go:47`）外，**还必须同步处理 `#C-H1..#C-H5`**（输入字节上限、`Strategy` 与 `adopt_experience` 轨迹可见性、沙箱工具对称性、嵌套超时预算与 `ChecksTruncated` 拆分） | 改动面显著大于单纯三点修改，单次调用安全半径翻倍 | 仅当业务明确刚需 9–16 步精确宏重放且愿意一并解决 `#C-H1..#C-H5` 时才考虑 |

> **状态声明（不可混淆）**：本分支严格遵循零修改共享 Core 生产文件红线；**`COG-EXPERIENCE-STEP-DEADLOCK`（`OPUS-ECA-21` / `IDEP-P5-5`）在 Core 生产代码中维持 `OPEN` / `HANDED_TO_CORE_MAINLINE`**，待 Core 主线团队在独立分支按方案 A2 实施修复与验证。
> 注：`runtime/experience.go:210` 的 `failed_origin_action_is_not_success` 属 Core 既有正向经验语义设计，**不在本缺陷修复中放宽**；若未来需要支持“从失败后修复的对比片段提取经验”，须由 Core 主线单独设计显式 `origin_mode` 契约并经独立安全审核。

---

## 4. 已实现的独立复现测试与 Core 修复分支红绿验收规范

### 4.1 现行基线 `d0e631d` 上已可直接运行的复现测试

已交付独立规范测试 [`internal/cogevo/eca/experience_deadlock_spec_test.go`](../../internal/cogevo/eca/experience_deadlock_spec_test.go)（零修改任何共享 Core 文件），可直接执行：

```bash
go test -race -count=1 -v -run TestPhase6CoreDefect_COGExperienceStepDeadlockSpec ./internal/cogevo/eca/...
```

该测试在真实 `knowledge`、`toolset` 与临时 SQLite `session.Store` 上一次性实证：
1. `knowledge.MaxExperienceSteps == 16`、`knowledge.MaxExperienceChecks == 8` 而 `toolset.New` 注册的 `apply_experience` Schema 硬编码 `"maxItems": 8`；
2. 9 步已完成执行轨迹经 `Store.ExperienceOrigin` 提取为 `len(Steps)==9, Truncated==false, Incomplete==false`；
3. 对该 9 步源会话提交 9 动作至 `Store.BeginExperienceApplication` 被 `"invalid experience application"` 拒收，而提交 8 动作则被 `Application.Reproduced(origin9.Trace.Steps)` 返回 `false` 拒收；
4. 1 步执行 + 9 条合格 `eval_results` 经 `Store.ExperienceOrigin` 被截断为 8 条并置位 `Truncated == true`；
5. `fail → probe → repair → pass` 轨迹的 `ExperienceTrace.Failed() == true`（对应 `runtime/experience.go:210` 拒收）。

### 4.2 供 Core 独立修复分支使用的绿测试验收要求

1. **若采方案 A1**：9 步与 16 步合法经验通过 `toolset` Schema 校验 → `apply_experience` → `BeginExperienceApplication` → `FinishExperienceApplication` → `Application.Reproduced() == true`，且 17 步仍被 `Truncated=true` 与上限拒绝；
2. **若采方案 A2**：1–8 步合法经验完整闭环通过，9 步源会话在提取阶段即明确标注超精确重放容量且返回清晰拒绝原因；
3. **不变量保护**：现有正向经验拒绝 `Trace.Failed() == true`、隐私围栏检查、与 `matchExperienceActions` 规范 `ArgsDigest` 越权替换拒绝测试全部保持全绿。
