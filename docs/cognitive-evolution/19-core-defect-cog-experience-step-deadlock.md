# 19 — 独立 Core 生产缺陷交接报告：`COG-EXPERIENCE-STEP-DEADLOCK`

- **定位与归属**：本文件为独立 Core 生产缺陷技术交接材料（响应 Phase 5 §12 与 workspace `TODO.md` 条目 `COG-EXPERIENCE-STEP-DEADLOCK`）。
- **边界约束**：**绝不与 ECA 架构修改捆绑；严禁在 `research/cognitive-eca` 分支或当前 Core 2.0 活跃开发分支上擅自改动 Core 生产共享代码**。由 Core 主线负责人评估排期并在独立修复分支实施与验证。
- **核验基线**：Core `main` @ `d0e631d4830ee82b2f1e91bc1367e8b1915928da`（已逐行核实真实生产调用链）。

---

## 1. 真实生产调用链与语义核实

经逐行核实 `LumenCortex-Core` 生产源码，与 Experience 提取、应用准入和复现归因相关的完整调用链如下：

| 阶段 | 精确源码位置 | 实际生产约束与语义 |
|---|---|---|
| **1. 轨迹提取上限（1–16 步）** | `internal/knowledge/experience.go:25`<br>`internal/session/experience.go:56, 68` | `MaxExperienceSteps = 16`。`Store` 从 `derived_origins`（`kind='execution'`）读取最多 `MaxExperienceSteps + 1` 条记录；当执行步数 $\le 16$ 时，`Origin.Trace.Steps` 完整记录 1–16 步且 `Truncated = false`；仅当超过 16 步时置 `Truncated = true` |
| **2. 经验提案策略长度（1–8 文本步）** | `internal/knowledge/experience.go:56` | `ExperienceProposal.Validate()` 要求 `1 <= len(p.Strategy) <= 8`（文本建议条数上限为 8，与实际执行轨迹步数 `Origin.Trace.Steps` 属于不同概念） |
| **3. 运行时应用入口上限（1–8 动作）** | `runtime/experience_execution.go:166-169` | `cognitiveAccess.apply` 在入口硬检：`if len(actions) < 1 || len(actions) > 8 { return ..., errors.New("one to eight actions required") }` |
| **4. 存储事务唯一准入点（1–8 动作）** | `internal/session/cognitive_completion.go:46-49, 109` | `Store.BeginExperienceApplication` 双重硬检 `len(a.Actions) < 1 || len(a.Actions) > 8`，随后在同一写事务中调用 `matchExperienceActions(ctx, conn, x, a.Actions)` |
| **5. 动作序列精确匹配（要求等于全轨迹步数 + 工具名 + 规范 ArgsDigest）** | `internal/session/experience_actions.go:68-92` | `matchExperienceActions` 强制要求：<br>(a) `!x.Origin.Trace.Incomplete && !x.Origin.Trace.Truncated`；<br>(b) **`len(steps) != len(actions)` 即拒绝**（`"application must match the origin's complete action sequence"`）；<br>(c) 逐位置比较 `step.Tool == actions[i].Tool` 且 **`canonicalActionDigest(...) == actions[i].ArgsDigest`**（`"application action differs from the observed procedure"`） |
| **6. 复现判定（要求等于全轨迹步数 + 逐位置 Outcome）** | `internal/knowledge/application.go:61-71` | `Application.Reproduced(steps)` 要求 `a.Executed() && len(steps) == len(a.Actions)` 且逐位置 `action.Outcome == steps[i].Outcome`（不在此方法内重复校验 `ArgsDigest`，因准入阶段已在第 5 步强制校验） |

---

## 2. 缺陷本质与双审证据统一澄清

1. **确凿的容量集合无交集缺陷（非并发死锁，属契约容量死结）**：
   - 当某源会话的合法非截断执行轨迹长度为 **$9 \le |\text{Origin.Trace.Steps}| \le 16$** 时：
     - 提取阶段允许其合法创建为 `Experience`（`Truncated = false`，通过 `Experience.Validate()`）；
     - 但在任何后续会话调用 `apply_experience` 时，传入 $\le 8$ 个动作会被 `matchExperienceActions:73` 与 `Application.Reproduced:62` 以步数不相等拒绝，传入 $9..16$ 个动作又会被 `runtime/experience_execution.go:167` 与 `cognitive_completion.go:47` 以 `1..8` 上限拒绝；
   - 结果：所有 **9–16 步的完整正例经验在生产契约下 100% 永远无法被应用、复现或经应用获得验证支持**。
2. **对 Opus `OPUS-ECA-21` 与 Astra `CORE_2_0_COMPATIBILITY.md` 的精确统一**：
   - **Opus `OPUS-ECA-21` 正确指出**：Carbon Phase 4 `EXP-010` Part 5 仅用两个不同字符串比较就宣称“LC 宏迁移 0%”属于无效 harness 常量，且 `Application.Reproduced()` 方法本身确实只校验步数与 `Outcome`，不校验 `ArgsDigest`；
   - **Astra `CORE_2_0_COMPATIBILITY.md` 与本次生产链复核同时证实**：在真实生产 `apply_experience` 路径中，`Store.BeginExperienceApplication` 在执行任何外部动作前调用 `matchExperienceActions`（`internal/session/experience_actions.go:84-90`），**确实逐位置校验规范化 `ArgsDigest`**！因此真实生产路径上，路径变更导致不同参数摘要的回放会在 `BeginExperienceApplication` 阶段被拒绝——但该结论必须由真实 `Store` 集成测试证明，而绝不能用 `EXP-010` 中伪造的字符串常量替代。

---

## 3. 影响分析

- **严重度**：P2（不破坏现有安全、权限、隐私或 Stable Host Contract v1；不影响 1–8 步经验与常规单步/短链任务）。
- **受影响范围**：任何包含 9–16 次工具执行并希望通过 `apply_experience` 复现的已提取 `Experience` 记录。
- **未宣称事项**：不宣称在冻结语料 `CORPUS-F1` 的 TB2 试验中已观察到大量真实用户触发该路径（TB2 试验本身极少调用 Experience 流程）。

---

## 4. 最小修复设计选项（供 Core 主线负责人裁决）

| 选项 | 改动点 | 语义效果与权衡 | 推荐度 |
|---|---|---|---|
| **方案 A（推荐：统一常量为 `MaxExperienceActions = MaxExperienceSteps` 或统一收紧至 8）** | 方案 A1：将 `runtime/experience_execution.go:167` 与 `internal/session/cognitive_completion.go:47` 的硬编码 `8` 替换为单一共享常量 `knowledge.MaxExperienceSteps`（若业务希望支持至 16 步单次应用）；<br>或方案 A2：将 `knowledge.MaxExperienceSteps` 明确拆分为 `MaxExperienceTraceSteps = 16`（仅供观测）与 `MaxExecutableExperienceSteps = 8`（提取时 $>8$ 步即标 `Truncated=true` 或仅限指导模式，绝不生成“看似可应用实则必拒”的 9–16 步记录） | **方案 A1** 改动最小（2 处硬编码 `8` 换共享常量），使“可提取的非截断轨迹”与“可准入应用序列”集合 100% 相等，但需确认单次 `apply_experience` 最多执行 16 个工具调用符合 Core 运行时单调用步数预算；<br>**方案 A2** 维持单次 `apply_experience` $\le 8$ 步的安全半径，同时通过显式上限同步消除“静默死结” | **优先由 Core 主线在 A1（放宽至共享常量 16）与 A2（提取可应用上限同步为 8）之间二选一**；消除硬编码魔法数字 `8` 与 `16` 分离 |

---

## 5. 独立红绿回归测试建议（供 Core 修复分支实施）

建议在 Core 独立修复分支中补充以下两层测试（无需联网、无需付费模型）：

1. **红测试（在 `d0e631d` 上必红）**：
   - 在临时 SQLite `session.Store` 上构造一个包含 **9 个**已完成 `execution` 步骤（`Truncated=false`, `Incomplete=false`）的源会话，提取并通过校验生成合法 `Experience`；
   - 场景 1：经 `runtime` `apply_experience` 提交 9 个匹配动作 → 预期在修复前因 `one to eight actions required`（`experience_execution.go:168`）失败，或若走 `BeginExperienceApplication` 因 `len(a.Actions) > 8` 失败；
   - 场景 2：提交 8 个动作 → 预期被 `matchExperienceActions` 以 `application must match the origin's complete action sequence` 拒绝；
2. **绿测试（修复后必绿）**：
   - 若采 **方案 A1**：9 步与 16 步合法经验通过 `apply_experience` → `BeginExperienceApplication` → `FinishExperienceApplication` → `Application.Reproduced() == true`，且 17 步仍被 `Truncated=true` 与容量上限拒绝；
   - 若采 **方案 A2**：8 步合法经验完整闭环通过，9 步源会话在提取时即明确标记为超应用容量（不可进入“可精确重放”死结状态），且有清晰可读的拒绝原因。
3. **不变量保护**：验证现有正向经验拒绝 `Trace.Failed() == true`、隐私围栏检查、与 `matchExperienceActions` 越权替换拒绝测试全部保持全绿。
