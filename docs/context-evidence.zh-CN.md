# Context 与 Evidence

Context 是当前任务提供给模型的信息集合；Evidence 是支持某个判断的来源和检查记录。两者相关，但不能混为一谈。

## Context

Context 可以包含：

- 当前任务目标和限制；
- 相关 Session 历史；
- Notes 和知识片段；
- Cognitive Graph 中相关节点；
- 已有经验候选；
- 尚未解决的问题和冲突。

Context 必须有大小上限。系统应优先选择与当前任务有关的信息，而不是把全部历史塞给模型。

## Evidence

Evidence 至少需要说明：

- 它支持哪个判断；
- 来源在哪里；
- 由谁或什么过程产生；
- 适用哪个项目、环境和时间；
- 是否经过真实检查；
- 是否已被撤销、过期或出现冲突。

模型生成的文字可以作为待验证的主张，不能自动成为独立 Evidence。

## 使用规则

读取知识时，需要结合当前 Reader、Scope、Time 和来源状态判断是否仍然适用。

如果证据不足，应该保留 Unknown；如果证据冲突，应明确呈现冲突；不能仅因检索到了某条内容就把它当成事实。

## 有效性索引

`Engine.ValidityIndex(ctx, sessionID)` 推导一个 Session 的哪些义务和结论现在仍然成立。它是 Go 侧的 Host 诊断接口：不属于 Host API，任何 Run 都不会调用它，也不进入 Provider 请求。它没有自己的表；每次调用只读取 Task State、检查结果与审批、执行记录、子会话关系和当前工作区，不运行检查，也不写入任何内容。

它回答三个问题：

| 列表 | 内容 |
|---|---|
| `owed` | 未完成、等待依赖（`blockedBy`）或证明已失效的 Work Unit；现在不成立的必需检查和 Claim；未满足的交付契约 |
| `invalidated` | 曾经成立、现在不成立的检查结果、Claim、带引用的 Note、上次验证和交付，以及依赖它们的节点（`affects`，由近到远） |
| `joins` | 已结束的子会话，以及其产物在父会话当前工作区中的状态；`open` 表示仍需应用或复验 |

节点分为义务、命题、工件版本和证据；边分为 `requires`、`supports`、`reads` 和 `supersedes`。节点只包含 ID、原因代码、摘要值，以及被引用文件的路径，不包含目标、陈述、Note 正文或错误文本。Work Unit、检查和 Claim 的 ID 按 Task State 原样显示。

每个节点有三个互相独立的状态：

- `execution`：历史记录（`completed`、`passed`、`failed`），之后不会改变。
- `validity`：该记录现在是否仍适用。`valid` 需要运行时裁决或人工决定，且针对当前版本；`stale` 表示工作区、引用文件、检查定义或审批已变化；`refuted` 表示在当前版本上失败或被否决；`unknown` 表示曾有裁决但无法比较，例如非 Git 目录中的检查没有指纹、运行时检查通过后本 Session 又有影响未知的操作（任何 Shell 命令、后台任务或 eval 单元，以及未完整读取目标的文件修改）、Worktree 已不存在、依赖、要求或证据本身不成立；`unverified` 表示没有独立裁决。没有检查的已完成 Work Unit 无论填写了什么证据文字都是 `unverified`，Note 永远不会是 `valid`。
- `visibility`：Note 自身的来源或其引用文件版本的来源被撤回时为 `withheld`，只保留 ID。来源被撤回的 Work Unit 同样为 `withheld`：义务仍然存在，但 ID 只表示位置（`withheld-unit:1`）。被撤回的子会话完全不出现：没有节点、边、计数或路径。Session 自身有尚未投影的隔离围栏时，接口直接拒绝。

`joins` 把子会话提交的文件与父会话工作树按内容和文件模式比较，因此 squash 或手工复制的产物也算已应用，合并后又被还原的产物不算。状态如下：

| 状态 | 产物在父会话工作区中的情况 |
|---|---|
| `report_only`、`no_product` | 没有需要应用的产物 |
| `unapplied` | 部分或全部缺失，或子会话尚未提交 |
| `unverified` | 与子会话的版本一致；父会话没有当前有效的检查 |
| `verified` | 与子会话的版本一致；父会话的检查当前有效 |
| `diverged` | 应用后又被修改；父会话没有当前有效的检查 |
| `replaced` | 应用后又被修改；父会话的检查对替换后的内容有效，但不能证明子会话的版本 |
| `unknown` | 无法判断，例如 Worktree 已不存在，或子会话只写了被 Git 忽略的文件 |

子会话自己的检查只证明它自己的 Worktree；`verified` 要求父会话的必需检查，以及该子会话所分配 Work Unit 的检查，在当前版本上有效。

`valid` 不代表可以跳过检查：完成门在每次 Run 中仍会重新裁决运行时检查（ADR-0017）。`cut` 记录本次读取对应的 Task State 版本、已结束的检查结果数、审批代次、未知影响时间和工作区摘要。切点相同且子会话未变时，两次结果完全一致；读取过程中来源发生变化则返回 `ErrContextObservationDrift`。单次最多返回 512 个节点、1024 条边、每个列表 256 项、每项 64 个 `affects`，并检查最新的 64 个子 Worktree。`truncated` 表示列表被截断，`totals` 始终统计全部。

## 限制

Context 被选中不代表内容正确；Evidence 存在也不代表它足以证明所有相关结论。每项检查只能支持它实际检查的范围。
