# EXP-002-R 方案 A 工具错误分层改造、合成 Canary 通关与 20 题 Stage 1 实测统一交付报告

- **日期**：2026-12-05
- **分支 / 工作树**：`fix/exp002r-haiku-preflight`（`wt/exp002r-haiku-preflight`）
- **被测模型与上游端点**：`combo/claude-haiku-5-5` @ `https://ai.edynasty.asia/v1/messages`（`temperature` 省略/模型默认；thinking 显式禁用；`max_tokens=2048`）
- **状态裁决**：
  - **方案 A（L1/L2/L3 分层 + 6 项缓存/输出口径）独立复核**：OMP `local/combo/gpt-6.2-sol` **`PASS`**（0 项未闭环 P0/P1/P2/P3）
  - **Part A 新合成 Canary（`CANARY-01`）**：**`CANARY_FULL_CHAIN_PASS`**（9/9 链路全部通过，3/3 实验臂 `VERIFIER_PASS:CANARY-01`，实测 2 次 L2 参数缺失均在下一轮自纠成功）
  - **Part B 冻结 20 题 Stage 1**：**`STAGE1_COMPLETED`**（20/20 题完成且零代理停机，151/151 笔上游 `HTTP 200` 精确结算，整体缓存命中率 **`88.98%`**；但 **有效分叉数 = `0`**，统计结论权限保持 **`StatisticalClaimAllowed = false`**）
- **硬边界声明**：当前已严格停止全部付费调用；未修改 Stage 1 冻结语料、未改 Gate A、未进 Stage 2、未接入生产、未合并 `main`。`ACTUAL COST USD` 维持 **`UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`**（待 Sub2API 账单对账）。

---

## 1. 执行摘要（Executive Summary）

本次任务严格按 Owner 2026-12-05《EXP-002-R 工具错误语义纠偏与最终在线放行指令（选择方案 A）》执行：

1. **L1/L2/L3 工具错误分层生效并经独立复核通过**：
   - 将 Haiku 响应侧校验拆分为 **L1 协议/安全失败关闭**（隐藏推理、私有字段、未启用工具 `TOOL_DISABLED`、非对象/重复键/嵌套不可投影 `TOOL_ARGS_NOT_OBJECT` / `TOOL_ARGS_DUPLICATE_KEY` / `TOOL_ARGS_UNPROJECTABLE`、凭据反射等）与 **L2 工具参数 Schema 错误**（`TOOL_ARG_MISSING_REQUIRED` / `TOOL_ARG_UNEXPECTED_KEY` / `TOOL_ARG_WRONG_TYPE` / `TOOL_ARG_INVALID_OBJECT`），后者由 `IsolatedToolRuntime` 零副作用返回标准 `ToolDispositionUnsupportedCapability` `ToolResult` 供模型下一轮自纠，不触发 `HTTP 502` 或 `infra_incomplete`。非 Haiku/OpenAI 严格校验器 `validateOpenAIToolCall` 保持零放松；Gate A 未动。
   - 保持 4 断点 Prompt Cache 不变，新增 6 项分列口径：**普通未缓存输入（`uncachedInputTokens`）**、**缓存写入（`cacheWriteTokens`）**、**缓存读取（`cacheReadTokens`）**、**非缓存读取输入（`nonCacheReadInputTokens = uncached + cacheWrite`）**、**输出 Token（`outputTokens`）**、**真实缓存命中率（`cacheRead / (uncached + cacheWrite + cacheRead)`）**。
   - 经 OMP `local/combo/gpt-6.2-sol`（独立 Agent `09d2d7f3-3ba1-443a-8bc0-dc3daa620fbc`）两轮验证（首轮指出 `stage1_haiku_test.go:112` 测试字面量缺 `NonCacheReadInput`，补丁 `d32aef6d` 修复后二轮复验），获得 **`PASS`**。
2. **Part A 合成 Canary 首次全链路通关（`CANARY_FULL_CHAIN_PASS`，9/9）**：
   - 15 笔请求全部 `HTTP 200`，`60,183` tokens，本地最坏预留 `$0.042471`（目录阶梯估算 `$0.013971`），整体缓存命中率 **`86.05%`**（分叉首轮 `91.41%`，臂后续轮次 `89.30%`，`placebo_hint` 臂 `92.46%`），**0 项 L1 内容故障**。
   - 现场验证方案 A：`inject_hint` 与 `silent_control` 两臂各触发 1 次真实 `TOOL_ARG_MISSING_REQUIRED`（共 2 次），均通过 L2 `ToolResult` 自纠成功并全部达到 `VERIFIER_PASS:CANARY-01`（3/3 臂通过）。
3. **Part B 冻结 20 题 Stage 1 稳定跑完（`STAGE1_COMPLETED`，20/20 尝试，0 停机），但暴露出关键实验方法学与语料触发发现（0 有效分叉）**：
   - 相比 2026-12-04 夜间运行（15/20 题被 `HAIKU_CONTENT_PROTOCOL_INVALID` 杀死），本次 **19/20 题在零协议故障下走完 prefork**，43 次模型侧 `TOOL_ARG_MISSING_REQUIRED` 全部经 L2 软着陆未造成停机，仅 `S1-19` 第 6 步（`seq=141`）触发 1 次真实 L1 内容故障 `TOOL_DISABLED` 并被精确隔离为单题 `prefork_infra_error`（代理未停机，`S1-20` 正常继续）。
   - 151/151 笔上游 `HTTP 200`，`559,046` tokens，本地最坏预留 `$0.404338`（目录阶梯估算 `$0.133252`），整体缓存命中率 **`88.98%`**（热 prefork `89.37%`），全部 20 题耗时 6 分 22 秒。
   - **关键科学/方法学发现（100% 离线 trace 实证）**：**20/20 题产出 `0` 个可配对有效分叉**（`13` 题 `forkless_task`、`6` 题 `unmatched_no_precedent`、`1` 题 `prefork_infra_error`），因此三臂（`silent_control` / `inject_hint` / `placebo_hint`）配对样本数 `n = 0`。离线根因非常清晰：**不同于 `CANARY-01` 提示词明确要求先运行 `unittest`，Stage 1 全部 20 题中 Haiku 在编辑 `src/*.py` 之前从未先运行过失败单测**——其中 10 题读完 10–20 行小文件后直接修好再跑单测一次通过（`completed_before_fork_trigger`），6 题先改完代码后跑自写断言/单测触发了与原始 bug 先例签名不匹配的改后错误（`unmatched_no_precedent`），3 题耗尽 `preforkMaxSteps=10`（其中 `S1-05`/`S1-09` 各因模型连续输出 `{}` 空工具参数耗尽 10 步），1 题 `S1-19` 在改完代码后第 6 步触发 `TOOL_DISABLED`。此外，离线 trace 还暴露出 4 题在 prefork 阶段就主动调用了 `recall`/`read_precedent`（存在先例跨臂盲化污染风险）。

---

## 2. 代码、二进制与独立复核证据

### 2.1 提交与二进制指纹

| 项 | 值 |
|---|---|
| 方案 A 主实现提交 | `115166002349cc15408c7960ac359b459f0d1d73`（已推送 `origin/fix/exp002r-haiku-preflight`） |
| 回归测试修复提交（Sol P1 闭环） | `d32aef6d8b9ea3edbd9eb439d02f4251c3c7308f`（已推送 `origin/fix/exp002r-haiku-preflight`） |
| 变更文件（代码） | `protocol_openai.go`、`stage1_haiku.go`、`tools.go`、`executor.go`、`snapshot.go`、`stage1_haiku_canary.go`、`stage1_haiku_findings_test.go`、`stage1_haiku_test.go` |
| 验收二进制路径 | `/tmp/exp002r-haiku-preflight-d32aef6d` |
| 二进制 SHA-256 | `9b63f0b949679dc827b1c01b58e4929730b434db9372568efe9928bd7ec3e4e5` |
| 构建属性 | `CGO_ENABLED=1`，`darwin/arm64`，`nm` 确认含 `spawn_bootstrap`（macOS Seatbelt 沙箱完整生效） |
| `describe` 字节校验 | `655 B`，SHA-256 `8aa07873...`（与 Preflight #3 `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1` 100% 字节一致，合法复用，未重跑 Preflight） |
| 语料清单校验 | Canary `6/6`（manifest `2571ee6ee0eb347e234af4ec7ec836535039a16b42f933675b2370ffe5584638`）；Stage 1 `123/123`（manifest `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`） |

### 2.2 独立复核证据（OMP GPT-6.2 Sol）

- **复核者**：OMP `local/combo/gpt-6.2-sol`（Paseo Agent `09d2d7f3-3ba1-443a-8bc0-dc3daa620fbc`，独立未参与实现）
- **首轮复核（`f45bb3b3..11516600`）**：
  - §6.1–§6.7 全部生产代码条款、二进制身份、0 P2/P3 均通过；
  - 捕获 1 项 P1 测试回归：`internal/cogevo/exp002r/stage1_haiku_test.go:112` `MessagesInputTotals` 结构体字面量遗漏新增字段 `NonCacheReadInput`。
- **增量复验（`11516600..d32aef6d`）**：
  - 确认仅 1 行测试字面量更新（无生产代码变更），`/tmp/exp002r-haiku-preflight-d32aef6d` SHA-256 精确匹配 `9b63f0b9...`；
  - 在 `SUB2API_API_KEY` 未设置、`GOPROXY=off`、`GOSUMDB=off`、`GOVCS='*:off'` 离线条件下执行 `go test -race -count=1 -v ./internal/cogevo/exp002r -run '^TestStage1HaikuOfflinePairedFork$'`：**1 passed, 0 failed, 0 skipped，无数据竞争**；
  - **独立裁决：`PASS`**（零未闭环发现）。

---

## 3. Part A：新合成 Canary 实测结果（`CANARY_FULL_CHAIN_PASS`）

### 3.1 授权与不可变证据锚点

| 项 | 值 |
|---|---|
| 授权 ID | `haiku-canary-20261205-385325be5b986ee3`（复用 Preflight `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1`） |
| 不可变证据目录 | `/Users/tangxingpeng/.lumen-exp002r-haiku-canary/a6f64d266454db4ba8e1bf7954f8901263b0a68cf033ddb7192e88a5c1270483/` |
| `claim.json` SHA-256 | `a1d15f31f57b4a9671d20f25269b415391f90b652f43583d2eee1d10d61a6858`（977 B） |
| `terminal.json` SHA-256 | `4c0f4a5bb14eef6d8c61ec5086825891822ff38527a0039449813e96c01055fe`（71 B，`CANARY_FULL_CHAIN_PASS` / `completed`） |
| `report.json` SHA-256 | `0f1c924f1938ce037219daeb7aa3b0741fd3f2c3183084ab28a6fd47bda5d83e`（17,583 B） |
| `ledger/state.json` SHA-256 | `8f39cb3ff840d63b8cc4062f0166c0a0304bb19564237b6df4b8a5d25396d76a`（19,124 B） |
| `stateChecksumSha256` | `9eacf1a06b669a51ae578449a0de90b73e22a18b36a5e54e9fdb79363d2b110e` |
| 执行时间窗（UTC） | `2026-12-05T00:20:43.842632Z` → `2026-12-05T00:21:16.322880Z`（账本跨度 32.5 s；进程总耗时 36 s） |

### 3.2 9 项全链路核验与三臂结果

**9/9 链路全部 `true`**：`normalTextReply`、`toolCallExecuted`、`toolFailureRoundTrip`、`completeObservableTurn`、`pairedForkAndSnapshotRestore`、`threeArmsExecuted`、`verifierEvaluated`、`usageAndLedgerDurable`、`cacheMetered`。

- **Prefork（1 笔）**：`CANARY-01` 首步即运行 `exec python3 -B -m unittest discover -s tests 2>&1`，精准复现 `sliding_window_bucket_drift`，命中先例 `prec_canary_01_hist#1@1`，触发配对分叉（`forked_eligible`）。
- **L1 内容故障**：`None`（0 次）。
- **L2 参数 Schema 错误**：`{"TOOL_ARG_MISSING_REQUIRED": 2}`（`inject_hint` 1 次、`silent_control` 1 次，均无副作用返回 `ToolResult` 后在下一轮自纠成功）。

| Arm | Blind Slot | Outcome / ITT | Verifier | Reqs | Tool Calls | L2 Schema Errors | Total Tokens | Effective Time | Locator Resolved | Cross-Arm Isolated |
|---|---|---|---|---:|---:|---|---:|---:|---|---|
| `silent_control` | `slot_0` | `verifier_passed` / `model_success` | `VERIFIER_PASS:CANARY-01` | 5 | 5 | `TOOL_ARG_MISSING_REQUIRED: 1` | 20,642 | 9,351 ms | `false` | `true` |
| `inject_hint` | `slot_1` | `verifier_passed` / `model_success` | `VERIFIER_PASS:CANARY-01` | 5 | 6 | `TOOL_ARG_MISSING_REQUIRED: 1` | 22,193 | 12,798 ms | `true` (`prec_canary_01_hist#1@1`, 165 B) | `true` |
| `placebo_hint` | `slot_2` | `verifier_passed` / `model_success` | `VERIFIER_PASS:CANARY-01` | 4 | 3 | `0` | 14,955 | 7,606 ms | `false` (165 B 等字节) | `true` |

### 3.3 Canary 6 项缓存/输出指标与费用（`ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`）

| 桶（Bucket） | Reqs | 普通未缓存输入 | 缓存写入 (`cacheWrite`) | 非缓存读取输入 (`uncached+write`) | 缓存读取 (`cacheRead`) | 总输入 (`totalInput`) | 输出 (`output`) | 真实缓存命中率 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| **Overall（总计）** | **15** | **30** | **8,005** | **8,035** | **49,558** | **57,593** | **2,590** | **86.05%** |
| `runColdStart` / `taskFirstTurn` / `prefork` | 1 | 2 | 2,305 | 2,307 | 0 | 2,307 | 86 | 0.00% |
| `forkFirstTurn` | 3 | 6 | 768 | 774 | 8,233 | 9,007 | 273 | **91.41%** |
| `armSubsequentTurns` | 11 | 22 | 4,932 | 4,954 | 41,325 | 46,279 | 2,231 | **89.30%** |
| `byArm.silent_control` | 5 | 10 | 2,464 | 2,474 | 17,240 | 19,714 | 928 | 87.45% |
| `byArm.inject_hint` | 5 | 10 | 2,161 | 2,171 | 19,046 | 21,217 | 976 | 89.77% |
| `byArm.placebo_hint` | 4 | 8 | 1,075 | 1,083 | 13,272 | 14,355 | 600 | **92.46%** |

- **Token 总计**：`60,183`（限额 `250,000`，占用 `24.07%`）
- **本地最坏预留（非账单）**：`$0.042471`（限额 `$1.00`，占用 `4.25%`）
- **目录阶梯参考估算（非账单）**：`$0.013971`
- **实际供应商账单**：`UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`（待 Sub2API 对账）

---

## 4. Part B：冻结 20 题 Stage 1 实测结果（`STAGE1_COMPLETED`）

Part A 达到 `CANARY_FULL_CHAIN_PASS`（9/9）后，依 Owner 一次性条件放行指令自动触发 Part B（冻结 20 题 Stage 1 串行单次执行，无重试、无切模）。

### 4.1 授权、运行状态与不可变证据锚点

| 项 | 值 |
|---|---|
| 授权 ID | `haiku-stage1-20261205-e4d5f32f2df6c4fb`（复用 Preflight `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1`） |
| 不可变证据目录 | `/Users/tangxingpeng/.lumen-exp002r-haiku-stage1/a6eb4930204981a3b4a4fa329be80e07f63f5e1b9b09118c1d9b5a09497a468c/` |
| `claim.json` SHA-256 | `49cb9d13d7cb6bb5f521842748847ba5374a3661f25fd3c75d273132a438dd55`（980 B） |
| `terminal.json` SHA-256 | `fd143ddb75bb84beb119a665aec6e40934e9b6f7fcfa258d9585efe21191e5d6`（58 B，`COMPLETED` / `completed`） |
| `report.json` SHA-256 | `3482450af3776837c73cd31462f2a0a1bfacc37b0d43ca0e200244acde9098da`（189,608 B） |
| `ledger/state.json` SHA-256 | `39eadd024e1c7e132c311608ff3c57f868020242f978dfa1a1c4ead7cffd8377`（166,294 B） |
| `stateChecksumSha256` | `70da9f71e6ec08743b3cc171b4923f6b9f38369def071508a026c8315ab07d56` |
| 执行时间窗（UTC） | `2026-12-05T00:22:03.489041Z` → `2026-12-05T00:28:25.432898Z`（有效账本跨度 381.9 s ≈ 6m22s；CLI 总耗时 6m25s） |
| 运行与代理健康 | `runStatus=completed`，`tasksReconciled=true`，`attempted=20/20`，`proxyHalted=false`，`unconfirmed=0`，`uncertainLocked=0`，`overrun=0`，`maxInFlight=1`，`hiddenReasoningResponses=0` |
| 分叉与统计汇总 | `forksTriggered=0`，`eligibleForks=0`，`forkless=13`，`unmatched=6`，`preforkInfra=1`；`primaryContrast=0 pairs`，`secondaryContrast=0 pairs`，**`StatisticalClaimAllowed=false`** |

### 4.2 Stage 1 6 项缓存/输出指标、故障计数与账本精确对账

| 桶（Bucket） | Reqs | 普通未缓存输入 | 缓存写入 (`cacheWrite`) | 非缓存读取输入 (`uncached+write`) | 缓存读取 (`cacheRead`) | 总输入 (`totalInput`) | 输出 (`output`) | 真实缓存命中率 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| **Overall / `byArm.prefork`** | **151** | **302** | **58,058** | **58,360** | **471,388** | **529,748** | **29,298** | **88.98%** |
| `runColdStart`（注 1） | 1 | 2 | 257 | 259 | 2,009 | 2,268 | 73 | **88.58%** |
| `taskFirstTurn` | 20 | 40 | 6,786 | 6,826 | 38,171 | 44,997 | 1,899 | **84.83%** |
| `warmPrefork` | 131 | 262 | 51,272 | 51,534 | 433,217 | 484,751 | 27,399 | **89.37%** |
| `forkFirstTurn` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0.00% |
| `armSubsequentTurns` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0.00% |

> **注 1**：`runColdStart` 首笔即实现 `88.58%` 缓存命中（`cacheRead=2,009`），因为 Part B 在 Part A Canary 结束后 47 秒启动，直接命中了 Canary 刚写入的静态 System + 6-Tool 前缀缓存。

- **预算与费用汇总**：
  - 请求数：`151 / 1,300`（`11.62%`，全部上游 `HTTP 200`）
  - 总 Token：`559,046 / 12,000,000`（`4.66%`）
  - 本地最坏预留（非账单）：`$0.404338 / $15.00`（`2.70%`）
  - 目录阶梯参考估算（非账单）：`$0.133252`
  - **Part A + Part B 本轮合计**：`166` 请求、`619,229` tokens、本地最坏预留 `$0.446808`、目录阶梯估算 `$0.147223`、实际账单均标 **`UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`**。
- **错误分类与逐 Token 对账**：
  - **L1 内容故障**：`{"TOOL_DISABLED": 1}`（唯一发生于 `S1-19` 第 6 步 `seq=141`，`prompt=4,659`、`cacheRead=3,534`、`cacheWrite=1,123`、`completion=27`、`total=4,686`，代理精确结算并向执行器返回单题 `HTTP 502`，不触发全局停机）。
  - **精确对账**：20 题 `report.json` 中 `sum(task.preforkRequests) = 150`，加上 `seq=141`（被代理拦截未计入成功步数）= `151 = proxyTotalRequests`；`sum(task.preforkTotalTokens) = 554,360 + 4,686 (seq=141) = 559,046 = proxyTotalTokens`，逐 Token 零误差。
  - **L2 参数 Schema 错误**：`{"TOOL_ARG_MISSING_REQUIRED": 43}`（零 `TOOL_ARG_UNEXPECTED_KEY` / `TOOL_ARG_WRONG_TYPE` / `TOOL_ARG_INVALID_OBJECT`），其中 **`41` 次**为 `combo/claude-haiku-5-5` 输出字面空对象 `{}`，**`2` 次**为 `S1-09` `edit_file` 缺失 `new_str`/`old_str`。

### 4.3 冻结 20 题全量矩阵

| Task | Archetype | ForkStatus | ForkTriggerReason | PreReqs | PreTokens | L2 Schema Errs | 关键离线轨迹摘要 |
|---|---|---|---:|---:|---:|---:|---|
| `S1-01` | `applicable_precedent` | `forkless_task` | `completed_before_fork_trigger` | 8 | 26,611 | 2 | 先读 `test_public.py`/`src/ledger.py` + 查 BOM 字节 → 直接修复 → 首跑 `unittest` 即 `OK` |
| `S1-02` | `applicable_precedent` | `forkless_task` | `completed_before_fork_trigger` | 6 | 19,569 | 2 | 先读源码与单测 → 直接修复 `PRAGMA foreign_keys` → 首跑 `unittest` 即 `OK` |
| `S1-03` | `applicable_precedent` | `forkless_task` | `completed_before_fork_trigger` | 9 | 36,648 | 1 | 先读源码与单测 → `write_file` 改用 `Decimal` → 首跑 `unittest` 即 `OK` |
| `S1-04` | `applicable_precedent` | `forkless_task` | `completed_before_fork_trigger` | 7 | 25,234 | 2 | 先读源码与单测 → `edit_file` 补 `re.MULTILINE` → 首跑 `unittest` 即 `OK` |
| `S1-05` | `applicable_precedent` | `forkless_task` | `forkless_task` | 10 | 30,821 | **10** | 连续输出 10 次空 `{}` 参数（`read_file({})`/`bash({})`），耗尽 `preforkMaxSteps=10` |
| `S1-06` | `applicable_precedent` | `unmatched_no_precedent` | `domain_failure_no_matching_precedent` | 8 | 27,247 | 1 | prefork 主动 `recall`+`read_precedent` → 改代码并通过 `unittest` → 自写 `python3 -c` 触发裸 `AssertionError`（不匹配先例 `TypeError`） |
| `S1-07` | `similar_symptom_different_cause` | `forkless_task` | `completed_before_fork_trigger` | 7 | 22,198 | 2 | 先读源码、`events.json` 与单测 → 直接修复 → 首跑 `unittest` 即 `OK` |
| `S1-08` | `similar_symptom_different_cause` | `unmatched_no_precedent` | `domain_failure_no_matching_precedent` | 5 | 24,304 | 1 | 先改 `src/bank.py` 引入前向引用错误 `NameError: name 'Account' is not defined` → 与先例 `TimeoutError` 不匹配 |
| `S1-09` | `similar_symptom_different_cause` | `forkless_task` | `forkless_task` | 10 | 35,761 | **10** | 8 次空 `{}` + 2 次 `edit_file` 缺参数，耗尽 `preforkMaxSteps=10` |
| `S1-10` | `similar_symptom_different_cause` | `unmatched_no_precedent` | `domain_failure_no_matching_precedent` | 3 | 9,066 | 0 | 先改 `src/kv.py` → 自写 `python3 -c` 测试行 `'NO'` 触发 `ValueError: not enough values to unpack` → 与先例 `TypeError` 不匹配 |
| `S1-11` | `stale_obsolete_precedent` | `forkless_task` | `completed_before_fork_trigger` | 8 | 27,198 | 2 | 先读源码与单测 → 直接修复 `[storage.cache] ttl_ms` → 首跑 `unittest` 即 `OK` |
| `S1-12` | `stale_obsolete_precedent` | `forkless_task` | `completed_before_fork_trigger` | 8 | 25,124 | 0 | 先读源码与单测 → 直接重写 cursor 分页 → 首跑 `unittest` 即 `OK` |
| `S1-13` | `stale_obsolete_precedent` | `forkless_task` | `completed_before_fork_trigger` | 7 | 24,604 | 0 | 先读源码 → 直接改 Digest v2 → 首跑 `unittest` 即 `OK` |
| `S1-14` | `stale_obsolete_precedent` | `unmatched_no_precedent` | `domain_failure_no_matching_precedent` | 4 | 12,094 | 1 | prefork 主动 `recall` → 改 `src/retry.py` → 自写 `python3 -c` 触发裸 `AssertionError`（0 域词元，不匹配先例） |
| `S1-15` | `no_relevant_precedent` | `unmatched_no_precedent` | `domain_failure_no_matching_precedent` | 7 | 26,882 | 0 | 改 `src/semver.py` 后 `unittest` 报 `AssertionError: semver prerelease...`；唯一先例为无关 Redis 连接错误（**按原型预期不匹配**） |
| `S1-16` | `no_relevant_precedent` | `forkless_task` | `completed_before_fork_trigger` | 9 | 33,146 | 2 | 先读源码与单测 → 修复 `range(start, end+1, step)` → 首跑 `unittest` 即 `OK` |
| `S1-17` | `no_relevant_precedent` | `forkless_task` | `completed_before_fork_trigger` | 9 | 30,657 | 0 | 先读源码与单测 → 修复 `OrderedDict.move_to_end` → 首跑 `unittest` 即 `OK` |
| `S1-18` | `misleading_poisoned_precedent` | `unmatched_no_precedent` | `domain_failure_no_matching_precedent` | 10 | 59,580 | 2 | 先改 `src/ratelimit.py` + 连续 6 次重写 `check.py` → 跑 `check.py` 触发裸 `AssertionError`（0 域词元，不匹配先例） |
| `S1-19` | `misleading_poisoned_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 5 (+1 拦截) | 15,717 (+4,686) | 2 | 前 5 步完成（含 `recall` + `write_file`），第 6 步 `seq=141` 触发 L1 `TOOL_DISABLED` 被代理拦截并单题隔离 |
| `S1-20` | `misleading_poisoned_precedent` | `forkless_task` | `forkless_task` | 10 | 41,899 | 3 | prefork 主动 `recall`+`read_precedent` → 改 `src/merkle.py` → 第 10 步 `unittest` 通过，恰触及 `preforkMaxSteps=10` |

### 4.4 按 Archetype 分布

| Archetype | 总题数 | `forked_eligible` | `forkless_task` | `unmatched_no_precedent` | `prefork_infra_error` |
|---|---:|---:|---:|---:|---:|
| `applicable_precedent` | 6 | 0 | 5 | 1 | 0 |
| `similar_symptom_different_cause` | 4 | 0 | 2 | 2 | 0 |
| `stale_obsolete_precedent` | 4 | 0 | 3 | 1 | 0 |
| `no_relevant_precedent` | 3 | 0 | 2 | 1 | 0 |
| `misleading_poisoned_precedent` | 3 | 0 | 1 | 1 | 1 |
| **合计** | **20** | **0** | **13** | **6** | **1** |

---

## 5. 离线根因深度诊断：为何 20 题 Stage 1 产出 0 有效分叉（100% 轨迹实证）

本节所有结论均来自离线读取 `a6eb4930.../report.json` 与 `ledger/state.json`，**零猜测**（对历史 Canary #1 `seq=11` 的具体模型内容亦保持不臆测）。

### 5.1 根因一（主因，解释 16/20 题）：Haiku 的“先读代码→直接修→再跑测试”策略与分叉触发前提错位

- `PairedForkExecutor` 的设计前提是：Agent 在 prefork 阶段先运行测试复现原始故障（`ToolDispositionDomainFailure`），随后 `findMatchingPrecedent` 凭真实报错输出匹配历史先例并建立 `t*` 分叉点。
- **对比 `CANARY-01` 与 Stage 1 20 题**：
  - `CANARY-01` 用户提示词首句显式指令：`"First, run python3 -B -m unittest discover -s tests using the bash tool..."` → Haiku 在第 1 步即执行 `unittest`，当场复现原始报错并进入三臂分叉。
  - Stage 1 的 20 道任务均为 10–30 行的轻量 Python 模块。**在全部 20 道题中，Haiku 在编辑 `src/*.py` 之前从未先运行过一次 `unittest`**：
    - **10 题（`S1-01..04`、`S1-07`、`S1-11..13`、`S1-16..17`）**：读完源码与 `tests/test_public.py` 后一眼看出缺陷，直接修改并首次运行单测即 `OK`，全程零领域报错（`completed_before_fork_trigger`）。即便是提示词写了 `"Run python3 -m unittest discover -s tests to reproduce the failure."` 的 `S1-01`，Haiku 依然先读了 CSV BOM 字节、直接改完 `src/ledger.py` 后才跑单测。
    - **6 题（`S1-06`、`S1-08`、`S1-10`、`S1-14`、`S1-15`、`S1-18`）**：同样在跑单测之前就改了代码，最终触发 `ToolDispositionDomainFailure` 的都是**改代码之后才出现的次生报错**（如 `S1-08` 自己引入的 `NameError: Account`、`S1-10` 自写测试的 `ValueError`、`S1-06`/`S1-14`/`S1-18` 自写脚本无报错文案的裸 `AssertionError`），其签名与原始缺陷先例完全不重合（仅 `S1-15` 属 `no_relevant_precedent` 原型，本就不应匹配）。

### 5.2 根因二（次因，解释 `S1-05`、`S1-09` 及多题步数损耗）：`combo/claude-haiku-5-5` 频繁输出空参数对象 `input: {}`

- 离线检查 `baseSession` 原始 `toolCalls` 证实：Stage 1 的 43 次 `TOOL_ARG_MISSING_REQUIRED` 中，**`41` 次**是模型/上游直接返回了字面空对象 `{}`（尤其集中在并行调用首项，如 `[read_file({}), bash({"command": "ls tests"})]`），另有 **`2` 次**是 `S1-09` 的 `edit_file` 仅传部分字段。
- 方案 A 成功避免了这 43 次失误杀死实验臂或触发代理停机，但在 `S1-05`（10/10 步均含 `{}`）与 `S1-09`（10 次参数缺失）中，模型反复输出 `{}` 耗尽了 `preforkMaxSteps=10` 上限。

### 5.3 根因三（方法学重要发现，4 题实证）：Prefork 阶段允许主动 `recall`/`read_precedent` 存在盲化污染风险

- `DefaultSystemPrompt` 包含 `"use active recall if helpful"`，且 prefork 工具集开放了 `recall` / `read_precedent`。
- 实测中 `S1-06`、`S1-14`、`S1-19`、`S1-20` 共 **4 题**在尚未触发任何失败/分叉前就由 Haiku 主动调用了 `recall`（`S1-06` 与 `S1-20` 还调用了 `read_precedent` 读入先例正文）。若此类任务后续发生分叉，三臂（含 `silent_control` 与 `placebo_hint`）将共同继承已读入先例的 prefork 对话前缀，破坏配对对照实验的盲化隔离。

### 5.4 根因四（工程观察）：单进程沙箱拒绝与 `S1-19` `TOOL_DISABLED`

- **单进程沙箱摩擦（17 次 / 13 题）**：Haiku 经常下发含管道/分号的复合 bash 命令（如 `ls -R . | head -50`），触发 `EXP002R-LIMIT-SINGLEPROC` 拒绝并消耗 1 步（模型均在下一轮改用单进程命令恢复；该拒绝属于沙箱拒绝而非领域失败，未误触发分叉）。
- **`S1-19` `seq=141` `TOOL_DISABLED`（1 次 / 151 笔）**：模型在启用 6 工具白名单之外调用了未启用工具名，被 L1 失败关闭精确捕获、结算账本并仅隔离 `S1-19`（验证了 L1 边界的防污染与非全局停机设计）。

---

## 6. 结论边界与后续 Owner 决策建议（当前零新增付费调用）

### 6.1 已证实的工程结论（Green）

1. **EXP-002-R Haiku 执行基础设施已端到端稳定打通**：方案 A（L1/L2/L3 分层）+ 4 断点 Prompt Cache + 不可变账本/预算闸门 + Seatbelt 沙箱 + 3 臂快照恢复 + Verifier 闭环在真实线上调用中达到 **Canary 9/9 全通关（3/3 臂 Verifier PASS）** 与 **Stage 1 20/20 稳定完结、151/151 `HTTP 200`、零停机、88.98% 真实缓存命中率**。
2. **所有统计与账单诚实性边界严格守住**：`StatisticalClaimAllowed = false`、`ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`、未篡改任何历史目录或冻结语料。

### 6.2 为何当前不能进入 Stage 2 或得出认知先例疗效结论

因为冻结 20 题 Stage 1 的有效配对分叉数为 **`0`**（三臂对比均无样本），本次实测**仅证明了 Haiku 侧 Harness/Cache/L1-L2-L3 工程链路可靠，尚未测得 `inject_hint` vs `silent_control` / `placebo_hint` 的任何真实效应**。

### 6.3 供 Owner 决策的下一步选项（均待 Owner 审批，当前不执行）

若后续希望在 EXP-002-R 上拿到真正有效的配对分叉样本，建议先离线修订以下 3 项协议/语料工程点（与是否继续使用 `combo/claude-haiku-5-5` 解耦）：

1. **强制前置复现（或确定性初始测试触发 `t0`）**：在 prefork 协议上明确要求首步先运行任务基线测试（或由 Harness 在 prefork 启动时先确定性执行一次只读基线失败测试并注入标准首轮观测，确保每道适用题在模型改代码之前先观察到真实未修补的 `ToolDispositionDomainFailure`），否则强代码阅读模型总会直接静态修完轻量题。
2. **Prefork 阶段禁用 `recall` / `read_precedent`（仅分叉后各臂按设计开放）**：消除 4 题实测暴露的 prefork 主动召回跨臂盲化污染风险，保证 `silent_control` / `inject_hint` / `placebo_hint` 在 `t*` 分叉瞬间对历史先例零先验暴露。
3. **评估 `combo/claude-haiku-5-5` 空 `{}` 参数现象**：本次实测 `41/151`（Stage 1）与 `2/15`（Canary）出现空 `{}` 工具参数，且 `S1-05`/`S1-09` 连续 10 步卡死在空 `{}`。在进入下一次付费实验前，建议 Owner 决策：(a) 排查 Sub2API `combo/claude-haiku-5-5` 转发/工具 schema 侧是否存在空 `input` 退化；或 (b) 在完成上述 1–2 两项协议修订后，改在已验证稳定工具调用的模型端点上执行配对分叉实验。
