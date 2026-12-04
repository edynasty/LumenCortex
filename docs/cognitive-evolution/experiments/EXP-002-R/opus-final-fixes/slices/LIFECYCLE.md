# LIFECYCLE 切片：臂截止、停止原因、不完整运行与隔离实测（`OPUS-FINAL-LIFECYCLE-01/02/03/04`、`OPUS-FINAL-SNAPSHOT-03`）

LIFECYCLE-01/02/04 与 SNAPSHOT-03 由切片代理 `LifecycleIttFix` 实现（报告原文英文，本文为中文整理）；LIFECYCLE-03 由集成方 Opus 在合并后实现（切片代理未改动）。

## 1. 提交

- `a98f2c47`（切片代理，分支 `fix/exp002r-ofx-lifecycle`，Tree `19d5ea70`）：前序 WIP `54a6cbbf`，再合并 `0affb599`（`230dbc7d`，无冲突）。合并进集成分支：`4b362f9b`。
- `7d280dfb`（集成方）：LIFECYCLE-03。
- 变更（相对 `0affb599`，切片部分）：`executor.go` / `proxy.go` / `cmd/exp002r-runner/main.go` 合计 +449/−82，`opus_final_lifecycle_test.go` ±21，`lifecycle_itt_test.go` +456（新）。LIFECYCLE-03：`executor.go` +60/−13、`lifecycle_canary_test.go` +180（新）、`executor_and_gates_test.go` 与 runner 各 ±3。

## 2. 设计

- **臂截止（LIFECYCLE-01）**：提供方请求在父上下文下发送，只受单请求客户端超时约束；响应到达后照常结算用量，然后才检查臂截止。已过截止则臂记为 `agent_arm_timeout`（ITT 失败），该响应的工具调用一律不执行；工具执行本身仍受臂截止约束。单臂超出 900s 的上界为一个单请求超时（`RequestTimeoutSeconds=120`）。
- **代理本地拒绝（LIFECYCLE-02）**：`AdmissionProxy.LocalDenialReason(reqID)` 暴露代理自己在转发前的拒绝（预留拒绝与 `RUN_STOPPED`），只读进程内状态，从不解析响应正文。`BRANCH_TOKEN_BUDGET_EXHAUSTED` → 停止原因 `branch_token_budget_exhausted`，运行 Verifier，臂留在 ITT（与 `max_branch_steps_reached` 相同）；运行级上限拒绝 → `run_budget_cap_reached`，停止运行，臂结局 `run_budget_exhausted`（基础设施不完整）。真实上游 429 仍为 `provider_failure`，不停机、无本地拒绝记录。
- **六类原因各有代码**：
  1. 臂自身时间预算：`agent_arm_timeout`，臂内局部；
  2. Verifier 超时：`verifier_timeout`，臂内局部，基础设施不完整；
  3. 执行器放弃的在途请求：`provider_request_canceled`，运行以 `provider_billing_unconfirmed` 停止；
  4. 代理记为不确定的请求：`provider_billing_unconfirmed`，运行停止；
  5. 账本持久化失败或用量超出预留：运行以 `budget_state_untrusted` 停止；
  6. Owner 停止：`owner_stop`；父上下文取消：`experiment_interrupted`。
- **不等代理先失效闭合**：第 3 类由执行器自己锁存停止，在代理把该条目记为不确定之前就不再花费。停止优先级：持久代理停机 → 执行器锁存 → 操作中断；计费未知的停止从不被改标为中断。
- **报告（LIFECYCLE-04）**：新增 `runStatus`（`completed` / `halted_incomplete` / `interrupted` / `aborted_harness_error`）、`runHaltReason`、`corpusTasks`、`tasksNotAttempted[{taskId,reason}]`、`armsNotRun[{taskId,arm,reason}]`、`tasksReconciled`、`statisticsScope` 与逐题 `runHaltObserved`。`statisticsScope` 写明停止原因，并说明数字只覆盖停止前已尝试的配对。
- **错误契约**：任何不完整运行 `report.CompletionErr()` 返回 `*RunIncompleteError`（匹配 `ErrRunIncomplete`）。`RunStage1PairedFork` 只在 harness 错误时返回非 nil 错误，此时仍返回已对账的部分报告；停机运行返回 `err == nil`，以 `runStatus` + `CompletionErr()` 表达状态——原因是 Opus 预算 Holds 探针 `Holds_ReportTakenAfterLastRequest` 与 RV-02 测试在停机运行上调用 `t.Fatal(err)`。runner 在 `CompletionErr() != nil` 时非零退出。
- **SNAPSHOT-03**：三臂全部恢复完成后才运行任何一臂；任一恢复失败则删除全部槽位目录。
- **LIFECYCLE-03（集成方）**：
  - 每个槽位 home 在任何臂运行前写入 `.exp002r_isolation_canary`，内容为 `EXP002R_ISOLATION_` + SHA-256(`exp002r.arm-isolation-canary.v1\0` + taskID + `\0` + arm) 前 16 字节十六进制，不含臂名。
  - 所有臂结束后扫描每个槽位（workspace 与 home，跳过 `.git` 与 `__pycache__`）：出现兄弟臂金丝雀或 `arm_<兄弟臂>` 即 `crossArmIsolationClean=false`；符号链接只在指向常规文件时读取；遍历错误或不可读文件按不干净处理。
  - 删除恒为 true 的 `allHiddenReasoningExcluded`，改为 `hiddenReasoningResponses`（预分叉 `preforkHiddenReasoningResponses` + 各臂 `hiddenReasoningStrippedCount` 之和）。runner 与 20 题演练要求为 0。隐藏推理正文从不解码或存储。报告 schema 升为 `exp002r-stage1-local-closure-v5`。

## 3. RED → GREEN

| 探针 | 修复前 | 修复后 |
|---|---|---|
| `TestOpusFinalLifecycle_Red_ArmDeadlineDuringInFlightRequestHaltsSiblingArms` | FAIL：`proxy halted=true reason=UPSTREAM_TRANSPORT_ERROR_BILLING_UNCONFIRMED`，主对 `infra_incomplete`（`raw/lifecycle/opus-lifecycle-before.txt`） | PASS：未停机，inject=`verifier_passed`，placebo=`verifier_failed`，主对 `n10_inject_win`（`raw/lifecycle/opus-lifecycle-after.txt`） |
| `TestOpusFinalLifecycle_Red_BranchTokenCapMisreportedAsProviderFailure` | FAIL：`provider_failure`、`fail=provider_rate_limited_http_429`、`verifierOutput` 为空 | PASS：停止原因 `branch_token_budget_exhausted`，`fail=proxy_local_denial:BRANCH_TOKEN_BUDGET_EXHAUSTED`，Verifier 运行（`VERIFIER_FAIL:S1-01`），`infra=false` |
| LIFECYCLE-03 定向探针（未提交，原文 `raw/lifecycle/l03_red_probe_test.go.txt`，在 `4b362f9b` 上运行） | FAIL：三臂 `clean=true` 但自身金丝雀从未落盘（检查是空转）；1 个响应携带隐藏推理，`allHiddenReasoningExcluded` 仍为 true（`raw/lifecycle/l03-red.txt`） | 被 `lifecycle_canary_test.go` 三个测试取代，PASS（`raw/lifecycle/l03-green.txt`） |

## 4. 新增测试

`lifecycle_itt_test.go`（`raw/lifecycle/lifecycle-itt-new.txt`）：

- `ArmTimeoutDuringToolIsArmLocal`：普通臂超时不停止运行、不丢兄弟臂。
- `InFlightArmDeadlineSettlesUsage`：迟到响应在账本中结算（`completed`，764 Token），臂为 ITT 超时，0 个工具执行，超出在上界内。
- `CanceledInFlightRequestFailsClosed`：放弃的请求 → `provider_request_canceled`，运行停止原因 `provider_billing_unconfirmed`，后续臂 0 请求，代理停机。
- `UnconfirmedBillingHaltsRunAndListsUnattemptedTasks`：派发后上游损坏 → `halted_incomplete`，19 题逐题列出，2 个臂进入 `armsNotRun`，`CompletionErr` 非空，统计范围绑定停止原因。
- `RealUpstream429IsProviderFailure`、`OwnerStopHaltsRunExplicitly`、`BudgetStateUntrustedHaltsRun`（注入 fsync 失败）、`RunBudgetCapStopsRun`、`RestoreAllArmsBeforeRunning`（恢复失败 → 0 分支请求、无残留槽位）、`CompletionErrRejectsPartialRuns`。

`lifecycle_canary_test.go`：

- `SiblingCanaryInAnySlotIsDetected`：真实任务后每臂 home 有自己的金丝雀且不含臂名；把末臂金丝雀写入首臂 workspace、把首臂金丝雀写入末臂 home、经符号链接指向兄弟金丝雀、不可读文件，四种情况都判为不干净。
- `HiddenReasoningResponsesAreCounted`：只给 inject_hint 第 1 个响应加 `reasoning_content`，该臂计 1、其他臂与预分叉计 0，结果 JSON 不含隐藏正文。
- `RunReportCountsHiddenReasoning`：同一注入下 20 题全量运行，`hiddenReasoningResponses=1`，报告 JSON 不含隐藏正文。

## 5. 被改动的 Opus 探针

- `Holds_ArmDeadlineHaltEndsWholePilotWithNilError`：原断言固定缺陷行为（`err=nil attempted=1 halted=true`），按 LIFECYCLE-01/04 反转为：`attempted=20`、未停机、`runStatus=completed`、0 题未尝试、已对账、`CompletionErr()==nil`、第 0 题 silent 臂为 ITT `agent_arm_timeout`、主对非 infra。测试名与场景不变。
- `Holds_ArmsShareConfig…`：比较字段 `reasoning_effort` 改为 `thinking`（Owner D-1）。
- 完整差异：`raw/opus-probe-diff-288d0d51-to-head.patch`。

## 6. 残余限制

- 单题请求上限拒绝（`TASK_REQUEST_CAP_REACHED`）按运行级预算停止处理。
- 停机运行返回 `err == nil`（见错误契约）；调用方必须检查 `runStatus` / `CompletionErr()`。
- 金丝雀扫描只能发现**内容**跨臂；只读取兄弟槽位而不写入的泄漏（例如读取后只影响模型输出）不在其检测范围内，后者由 Seatbelt 配置（拒绝读写兄弟臂目录）与文件工具的工作区路径检查约束。
