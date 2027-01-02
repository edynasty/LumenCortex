# Workflow Contract（工作流约束）

Workflow Contract 用来明确一项任务要完成什么、允许采取什么行动、经过哪些步骤，以及什么条件满足后才能结束。

它与 Cognitive Graph 分开管理：Graph 保存知识和关系；Workflow 约束当前任务的执行过程。

<p align="center">
  <img src="../assets/architecture/workflow-cognitive-dual-plane.zh-CN.png" alt="Workflow 合法性控制面与 Cognitive 有界认知面正交分离图" width="100%">
</p>

_关键实现锚点：Workflow 运行时与工具白名单 `internal/workflow/runtime.go:60-252` · 验收裁决 `internal/evaluator/evaluator.go:251-322` · 来源围栏 `internal/session/fences.go:60-136`。_

## Contract 包含什么

- **Facts**：当前任务已确认的事实。
- **Action**：需要完成的动作。
- **Route**：执行步骤和分支。
- **Gate**：必须满足的人工批准或检查条件。

Host 选择并提供 Contract，不能从模型生成的文字中自动推断权限或完成要求。

## 执行规则

Core 根据 Contract 限制当前 Agent 可见的工具和操作。工具结果可以形成持久化事实，满足条件后才允许进入下一步。

如果需要人工批准，Session 会进入 `waiting_gate`，等待明确处理，不会继续消耗模型轮次。

任务不能仅凭模型说“完成了”就结束。必须满足规定的 Action、检查和终态条件。

## 无人值守修复

[示例工作流](../../examples/workflows/verified-code-fix.json)适用于能在 60 秒内跑完的前台回归测试。默认命令是 `bash scripts/test.sh`，失败返回 1，成功返回 0。启动前按项目修改动作描述和两处命令精确匹配条件。只在隔离且可信的工作区使用：`full` 允许执行任意命令，匹配条件只筛选证据，不限制 Shell。

```bash
LCX_POLICY=full LCX_MAX_MODEL_REQUESTS=16 LCX_DEADLINE=10m \
  LCX_WORKFLOW=examples/workflows/verified-code-fix.json \
  lcx agent "修复失败用例并报告验证结果"
```

- 基线失败后进入修复，实际写入成功后再跑同一测试。复验失败就回到修复，必须重新写入。`timeout_sec` 和 `yield_sec` 都设为 60，避免自动转后台。超时、拒绝、只有后台任务 ID 或无关命令都不算测试结论。
- 日志被截断时，用 `read_output` 和失败回执中的 `middle.handle` 找回报错。该工具依赖 `bash` 权限，所以修复阶段保留两者；此时即使命令重跑通过，也不能替代编辑工具的写入回执。
- 未修改时基线就通过，进入 `waiting_gate`，不宣称已修复。确认已恢复失败条件后，用 `lcx approve SESSION_ID retry-baseline NAME` 批准重试，再用 `LCX_POLICY=full LCX_MAX_MODEL_REQUESTS=16 LCX_DEADLINE=10m lcx resume SESSION_ID` 恢复。合约沿用原版本，限额按次计算，不要在耗尽后无条件重启。
- 复验通过进入 `report`，`allowedTools: []` 禁用工具，只能报告。其他必需检查和 Host 门禁仍然生效。示例不保护测试脚本不被修改，也不能证明覆盖率；正式验收应配置已批准的必需检查。

默认以通过验收为终点。若另有优化目标，以已通过验收的版本为基线，只保留有实测收益且复验仍通过的修改；无收益或预算耗尽就停止。示例不会自动开启后续优化。

## 验证和权限

Workflow 只使用已注册、获准的工具和检查。模型不能自行伪造检查结果，也不能通过普通工具调用绕过 Gate。

- `all`、`any`、`not` 必须单独占一个对象，前两者需要非空条件数组。只有 Outcome 的 `when` 能读取工具调用；动作前置条件、路由、条件 Gate 和 `completeWhen` 只能检查事实或布尔值。
- 每个路径条件最多写一个比较符。要求分数在 90 到 100 之间，写 `{"all":[{"fact":"score","gte":90},{"fact":"score","lte":100}]}`。`ok`、`mutatesWorkspace` 和 `exists` 必须是布尔值。同一次 `set` 不能同时写父路径和子路径。加载和恢复都会拒绝之前可能漏判的歧义条件；合约本身有误时，修正后另开会话，不替换已存合约。
- 被拒绝或中断的调用不写事实。`fact`、`arg`、`result` 路径缺失时不能用 `notEquals` 等比较判定成功。`exists: false` 匹配缺失或空值，`equals: null` 只匹配显式空值。
- `ok` 和布尔条件 `mutatesWorkspace` 读取运行时标志，不采信工具正文中的同名字段。指定文件编辑工具并同时要求两者为真，可以排除预览和未写入的操作。其他工具的变更标志也可能表示无法排除副作用。
- 人工 Gate 必须有本次进入该动作、对应 Gate 的人工批准记录。初始值、工具写入和其他动作的批准无效。重新进入动作，或改写批准事实及其父、子路径，都要重新批准；恢复同一次进入则保留批准。同一动作内 Gate ID 不能重复，人工批准路径不能重叠。只判断事实值时用条件 Gate。

每次请求前，Core 只判断**当前动作**是否还有取证途径。非终态没有路由、没有可用的事实写入规则，或根据已有事实和可能的写入仍无法满足 `completeWhen`、条件 Gate 或任一可选路由时，运行以 `failed/config` 结束，不再请求主模型或自动推理强度判定模型。例如只读权限下能记录已读脚本 `inspected`，但不能替代只有 `bash` 才能写入的 `passed`。若只是权限不足，可在获得所需授权后从原动作恢复。允许多次调用逐步取证；工具结果、父子路径覆盖或事实组合无法确定时不提前拒绝。该检查不证明验收成功，也不保证后续动作可达。验收已通过的终态允许禁用所有工具后报告。

进入人工等待不额外消耗步数。即使最后一步刚好触发审批，也返回 `waiting_gate` 而非 `max_steps`，顶层运行保留后台任务。排队输入留到批准后的下一步处理；等待本身不代表批准，也不发起新请求。

`apply_experience` 只记录内部实际执行的工具，不记录包装调用。`use_extension` 即使只做
`describe` 也须至少获准一个方法；实际调用按方法名记录。

Workflow 状态与 Cognitive Graph 状态分开保存，避免把任务步骤误当成长期知识。

## 相关资料

- [Agent Runtime](agent-runtime.zh-CN.md)
- [执行流程](../architecture/execution-flow.zh-CN.md)
- [安全与信任](security-and-trust.zh-CN.md)
