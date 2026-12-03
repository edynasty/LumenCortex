# DT04-CR-19 补充证据（交 Core 规划线）

来源：Opus Round 5 独立审核 `OPUS-R5-D01`，以及本轮定向整改之后的残留窗口复现。Desktop 候选 `3170af81`，Core `9ccc2007`（未修改）。真实 Embedded Core，临时 Git 仓库，无模型，未使用用户工作区。

## 事实

1. **会真实丢数据。** 用户按检查 I 确认 KeepBranch 删除后，owner checkout 里出现被忽略的 `.env`。在基线 `975a1a51` 上，确认到达 Core，Core 删除了目录和 `.env`（`logs/01-baseline-975a1a51-repro.log`）。
2. **Desktop 能缩小窗口，但关不掉。** 候选 `3170af81` 在 Delete 前重读 Core 检查，看到漂移就作废确认，用户思考期间的变化因此被拦截。探针 `probes/opus-tc-cr19-residual-window.review.go.txt` 在 Desktop 全部检查之后、Host 请求之前（`deleteDispatchHook`）写入 `.env`：Core 仍然删除了目录和 `.env`，返回结果却是 `IgnoredFiles:[]`，`BranchKept:true`（`logs/04-core-cr19-residual-window.log`，退出码 1，符合预期）。
3. **契约缺口。** `hostapi.DeleteSessionRequest` 只携带 `KeepBranch` 和可选的 `Discard{ExpectHead, ExpectStatusDigest}`。KeepBranch 与默认清理不带任何确认时的身份，Core 的 `planCleanup` 只在 owner 分支且 `Discard != nil` 时比较 head/digest。Desktop 的规则是 Discard 与 KeepBranch 互斥，所以 KeepBranch 删除没有办法把确认身份交给 Core。

## 建议追加的 CR-19 验收条件

- 每一种破坏性清理（默认、KeepBranch、Discard；Delete 与 Remove）都要能携带确认时的目标身份：至少 checkout path、HEAD 和状态摘要，摘要需覆盖被忽略的条目。
- Core 在自身的 run lock / worktree lease 之内比较这份身份，不一致时返回结构化的 stale 拒绝，并且不做任何变更。
- 返回结果里的 `IgnoredFiles` 要反映实际删除时的磁盘状态，不能沿用过期检查。
- 验收用例：本目录的残留窗口探针在 Core 修复后应转绿（`.env` 保留，返回 stale）。

Desktop 不修改 Core，也不自行宣称 CR-19 关闭。
