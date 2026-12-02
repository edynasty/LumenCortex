# DT-04 实施记录：Embedded Host Adapter 与 HB-S08 消费者联调

日期：2026-12-02。分支 `feat/desktop-2.0-dt04-host-integration`（工作树 `wt/desktop-2.0-dt04-host-integration`），自 `3daabe3` 分出。Core 只读参照 `wt/core-hp-p1c-consumer-1ef291d`（detached `1ef291d`）。实现者：Opus（实施与工程自验）；本文不含任何独立 PASS。

## 1. DT-04.0 准入（四项）

| 项 | 实测 | 结论 |
|---|---|---|
| 精确 Core 依赖 | 裁决 `HP_P1C_INDEPENDENT_ACCEPTANCE_PASS`（`bench/evidence/host-contract-p1c-accepted-handoff-1ef291d-20261202/HP_P1C_ACCEPTANCE_RULING.md`）；Commit `1ef291d1769388d681e8e3e46caacfe01aca2d6b`，Tree `b034917ec7170929db94b911f6a8e4bbb4811877`；`ACCEPTED_CONTRACT_SOURCE_SHA256SUMS` 135/135、目录 `SHA256SUMS` 4/4 与检出一致；`git status --porcelain` 为空。构建经 `scripts/with-local-core.sh`：`go list -m -json github.com/edynasty/LumenCortex` 的 `Replace.Dir` 就是该检出，`host` / `hostclient` / `runtime` 包目录均解析到同一路径（`CONSUMER_DEPENDENCY_BINDING.json`）。Go `go1.26.5 darwin/arm64`，Core `go.mod` 声明 `go 1.23.0` | PASS |
| Binding 与契约覆盖 | 按当前源码重新生成：Wails 绑定 191 个（`target`：host 172、desktop 7、desktop+host 7、desktop-resource 5）；Host API v1.0 25 方法 + v1.1 18 方法。两者不换算：迁移覆盖逐绑定登记于 `DT04_BINDING_COVERAGE.md` 与机器可读 `direct-allowlist.json` | PASS（数字与历史基线一致，不强行维持） |
| D4-1 调试启动意图 | `withRunDebug`（`frontend/src/lib/agent-pause-points.ts:185`）只在有断点或“下一轮开始即暂停”时给 `AgentConfig` 加 `debug`；Go `AgentConfig.Debug *lcx.AgentDebugOptions` 原样进入 `AgentOptions.Debug`；HP-P1C `StartIntentRequest` 没有调试字段（C2 明确排除）。调用前可确定性区分 → **方案 I**（`DT-D17`） | 方案 I |
| `HB-RC3-03` 产品签核 | Owner 在本任务中授权：保留真实 runtime notice 与顺序、区分用户消息与运行记录、按系统记录显示（`DT-D16`） | 已登记 |

## 2. DT-04a：Core 参照切换与 HB-RC3-01～05

| ID | 原行为（`5721539` + Core `6180347`） | `1ef291d` 实测 | Desktop 处理 | 证据 |
|---|---|---|---|---|
| `HB-RC3-01` | 绑定基线 `history/wails-binding-baseline-desktop5721539-core6180347.json`（原样保存，SHA256 `e1bef113…`） | 19 个绑定可达的 Core 类型变化：新增 `config.Budget`、`taskstate.ChildEffortInputs`、`agent.PromptProjection`、`protocol.InputUsage`/`TokenBucket`、`runtime.AcceptanceTarget`；`TaskBounds` 加 deadline/budget/childEffort，`TaskMark` 加 notification/generation/attempts/ACK/disposition，`TaskStateInfo` 加 `notifications`，`CheckInfo` 加 `specDigest/approved/acceptance/refused`，`ChecksInfo` 加 epoch/revision，`ActiveRun` 加 `runId`，`SessionRuntime` 加 `provisioning`，`HubSpend` 加 `inputUsage`，`workflow.Gate` 改为 Core 自定义 JSON。全部为**新增字段或 Core 自定义序列化**，没有删除页面读取的字段 | 新基线写回 `wails-binding-baseline.json`（SHA256 `83fb2ee1…`）；页面类型不复制这些 Core 内部结构；新增字段由页面忽略，类型化读取改走 HP-P1C DTO（DT-04c） | `TestHostBaselineWailsBindings`；`logs/03-dt04a-pinned-go-test.log` |
| `HB-RC3-02` | `docs/lumencortex.schema.json` 与 Core 不同 | Core canonical `docs/lumencortex.schema.json` | 字节复制（`cmp` 一致），不手工维护第二份；`TestSchemaIdentityWithCore` 保留 | 同上 |
| `HB-RC3-03` | 取消工具后续聊：`user assistant tool user assistant` | `user assistant tool user user(origin=runtime_notice) assistant`；notice 是 Core 的恢复证据，在用户后续输入之后 | 测试改为逐行断言角色与 `origin`；页面按 `origin=runtime_notice` 显示“运行时记录”（`lib/runtime-notice.ts`），不按正文前缀猜测 | `TestContinueAgentAfterCancelledToolLeavesPairedTranscript` |
| `HB-RC3-04` | 任务结果只认 `origin=task_result` | 首次投递是 `origin=runtime_notice` + 正文首行 `protocol.TaskResultHeader`，重投为 `task_result`；结果未丢 | Go 测试与页面 `taskResultOf` 同时接受两种来源，但 runtime notice 必须带 header；其他 runtime notice 不当作结果。读取不 ACK | `TestDelegationGrantProposalStartAndDelivery`；`execution-tasks.test.ts` |
| `HB-RC3-05` | 经 Desktop 直接 `StartAgent` 子会话可启动 | Core 对缺少原始 launch authority 的子执行直接 Start fail-closed（`ErrChildLaunchContract`） | 测试保留为负例：拒绝、无新 Run、无新消息行；borrower/dependents 语义（借用者阻止 owner 清理、结束后可删）不变。子任务完整控制归 HP-P3 | `TestBorrowerAndDependentsThroughDesktop` |

DT-04a 首轮在 `1ef291d` 上运行完整 Go 测试的失败与修正过程保留在 `logs/02-dt04a-post-go-test.log`（首轮 `HB-RC3-03` 断言写错位置而失败）与 `logs/03-dt04a-pinned-go-test.log`（修正后全绿）。
