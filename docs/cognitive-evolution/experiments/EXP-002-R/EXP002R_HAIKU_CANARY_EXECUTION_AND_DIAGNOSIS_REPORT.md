# EXP-002-R Haiku Part A Canary 执行与离线诊断统一报告（2026-12-05）

- **实验阶段**：Owner 批准的合并授权方案 1 — Part A 独立 1 题合成全链路 Canary（`CANARY-01`）；Part B 20 题 Stage 1 **按停机条件未启动**
- **最终裁决**：**`CANARY_INCOMPLETE_OR_FAILED`**（9 项全链路核验中 **6 项通过 / 3 项因 `placebo_hint` 第 1 步单一故障联动未通过**）
- **付费边界状态**：**全部付费调用已按约停止**（Part A 共计 11 笔 `HTTP 200` 结算，Part B `0` 笔 / `$0.00`，无重试、无补跑、无切模型、无扩大预算）
- **非正式样本声明**：`canaryOnlyNotFormalSample = true`，`statisticalClaimAllowed = false`；本报告仅记录工程全链路核验、Prompt Cache 实测与离线根因诊断，不构成任何 Cognitive 效能统计结论。

---

## 1. 一句话核心结论

本次 Part A 合成 Canary 取得了关键工程突破：**首次在线跑通 `combo/claude-haiku-5-5` 的完整 `prefork → 真实 t* 分叉 → 快照恢复 → 独立沙箱修复 → Verifier 通过` 闭环**（`silent_control` 与 `inject_hint` 两臂均 `VERIFIER_PASS:CANARY-01`，11/11 笔上游 `HTTP 200` 无停机、无未确认请求、无隐藏推理；Prompt Cache 静态前缀 + 分叉边界断点使**全部 11 笔请求的绝对未缓存输入仅 `2` token/笔**，`placebo_hint` 首步缓存命中率达 **`98.87%`** 超过 98% 目标，`inject_hint` 首步达 **`97.16%`**）。

唯一故障精准锁定在 `seq=11`（`CANARY-01-placebo_hint-s1`）：上游返回合法 `HTTP 200` 与合法 Usage，但本地代理内容投影触发固定诊断码 **`TOOL_ARGS_INVALID`**（返回臂级本地 `HTTP 502`），导致 `placebo_hint` 在第 1 步终止为 `provider_failure`（`infra_incomplete`），进而使依赖三臂全部完成的 3 项 Canary 核验（`tool_failure_roundtrip`、`three_arms_executed`、`verifier_evaluated`）判定失败。按 Owner 授权停机条件，**未启动 Part B 20 题 Stage 1**，已完成源码级离线诊断并形成明确后续选项供 Owner 决策。

---

## 2. 执行溯源与不可变证据清单

| 项目 | 精确值 |
|---|---|
| Git 仓库 / 分支 | `wt/exp002r-haiku-preflight` / `fix/exp002r-haiku-preflight` |
| 代码基线提交 | `2c44b14fbaacdeb520f54cbc4c798d496af749e1`（授权申请文档提交 `e2e6ce4fecb5d61716efa20e03f9abce947f6fc4`） |
| 独立复核记录 | OMP `local/combo/gpt-6.2-sol`（Agent `b57fdc7b-0633-4189-b080-10ce7f5220fa`）复核 `PASS`（6/6 定向 `-race` 测试 6.509s 通过） |
| 执行二进制 | `/tmp/exp002r-haiku-preflight-2c44b14f`（`CGO_ENABLED=1`，`darwin/arm64`，含 `spawn_bootstrap`） |
| 二进制 SHA-256 | `075d44d24ce002a38cb27a801e08215818c3a6ead54ec2fa34b19c219b10272f` |
| 依赖 Preflight #3 授权 ID | `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1`（勘误：此前合并授权申请书正文中尾段误笔录为 `...78f605`，实际落盘 `claim.json` 及本次 Canary 绑定均为准确值 `...ccfb1c1`） |
| Part A Canary 授权 ID | `haiku-canary-20261205-56d217e4b23b91ad`（单次认领，永不复用） |
| Part A 审批摘要 SHA-256 | `ceec02e146696e097cfca96c8246ba24e2ad86c8e9b76879efadbe5597740523` |
| Canary 语料库清单 SHA-256 | `2571ee6ee0eb347e234af4ec7ec836535039a16b42f933675b2370ffe5584638`（6/6 文件验签通过） |
| 端点 / 模型 / 思考 / 温度 | `https://ai.edynasty.asia/v1/messages` / `combo/claude-haiku-5-5` / `thinking: disabled` / `temperatureOmitted: true`（`provider_default_omitted`） |
| 执行时间窗（UTC） | `2026-12-04T23:56:29.938Z` 认领，首笔 `23:56:31.274Z`，末笔 `23:57:04.144Z`（约 36 秒） |
| 不可变证据目录 | `/Users/tangxingpeng/.lumen-exp002r-haiku-canary/866d3ff7a4f4fc8cb5b5a9a170022c366c1d22293636f5394667372e6d37264c/` |
| Part B Stage 1 授权状态 | **未签发、未认领、0 笔请求、$0.00** |

### 不可变落盘文件校验和

| 文件 | 大小 | SHA-256 |
|---|---:|---|
| `claim.json` | 977 B | `8279afb750a215ad6d41235dedcf5cd0693011ac6fd1bfbccf39c306d88bb14e` |
| `terminal.json` | 293 B | `3a350997b7f02b62c3f769a895a9dde93582bd09d520f9cdadece9300da1e079` |
| `report.json` | 16,476 B | `2d7e0dbc2abe940012fa0699fb3a862341f223d875d04e5c751a49380407b1db` |
| `ledger/state.json` | 14,694 B | `56cba8814d0dbfd4312bf9ee30764f703609e5e174f3ce9b1716c40e8cbf8533`（内部 `stateChecksumSha256`: `874967d15b1cd782a96852bd3468b658ae2c0bcfeddbd91a212910b92e736874`） |

---

## 3. 九项全链路核验结果（6/9 PASS，3/9 联动 FAIL）

| # | 核验链路 | 状态 | 实证说明 |
|---|---|---|---|
| 1 | `normal_text_reply` | **PASS** | `silent_control` 与 `inject_hint` 均正常返回最终文本并 `stopReason = "completed"` |
| 2 | `tool_call_executed` | **PASS** | `prefork`（1 次 `bash`）、`silent_control`（4 次工具调用）、`inject_hint`（5 次工具调用）全部真实执行 |
| 3 | `tool_failure_roundtrip` | **FAIL（联动）** | `prefork` 第 1 步实际完成真实 `bash` 失败回环并观测到 `ValueError: sliding_window_bucket_drift` 触发 `t*`，但 `evaluateHaikuCanaryChecks`（`stage1_haiku_canary.go:188`）将其与 `allThreeArmsRan` 绑定，故被 `placebo_hint` 联动置 `false` |
| 4 | `complete_observable_turn` | **PASS** | `baseSession` 完整通过 `ValidateCompleteObservableHistory`（4 条消息，零隐藏推理，`totalPreforkInfraErrors = 0`） |
| 5 | `paired_fork_and_snapshot_restore` | **PASS** | `forkStatus = "forked_eligible"`，`triggerReason = "domain_failure_with_matched_precedent"`，4 组快照哈希均非空并恢复到 3 个独立沙箱槽位 |
| 6 | `three_arms_executed` | **FAIL** | `placebo_hint` 第 1 步触发 `TOOL_ARGS_INVALID` 本地 `502`，臂侧 `requests = 0`（跨臂隔离 `allCrossArmIsolated = true`、等字节对照 `allPlaceboEqualBytes = true` 均正常） |
| 7 | `verifier_evaluated` | **FAIL** | `silent_control` 与 `inject_hint` 均完成外部 Verifier 评测并通过，`placebo_hint` 因 `provider_failure` 未进入 Verifier |
| 8 | `usage_and_ledger_durable` | **PASS** | 账本重放一致性校验通过，`runStatus = "completed"`，`proxyHalted = false`，`unconfirmed = 0`，`uncertainLockedTokens = 0` |
| 9 | `cache_metered` | **PASS** | 四桶精确守恒：`uncached (22) + cacheRead (33,718) + cacheWrite (6,546) = 40,286 = proxyTotalPromptTokens` |

---

## 4. 三臂结果与 Verifier 判定（`CANARY-01`）

### Pre-fork 阶段（共享前缀）

- **请求数 / Token**：`1` 笔请求（`CANARY-01-prefork-s1`），`2,391` tokens（input `2,307`，output `84`）。
- **执行轨迹**：模型调用 `bash` 执行 `python3 -B -m unittest discover -s tests`，沙箱真实捕获 `ValueError: sliding_window_bucket_drift: expired window bucket retained at cutoff`，成功匹配历史先例 `prec_canary_01_hist#1@1` 并触发真实 `t*` 分叉。
- **提示注入字节对称性**：`injectHintBytes = 165`（估算 ~48 tok）、`placeboHintBytes = 165`（估算 ~48 tok），`placeboEqualBytes = true`，同时披露 `equalBytesDoesNotImplyEqualTokens = true`（实测增量写入 token 为 `inject_hint` `80` tok vs `placebo_hint` `30` tok，因重复点号 `.` 的 BPE 压缩率更高）。

### 三臂独立执行对照（盲化槽位顺序：`silent_control` → `inject_hint` → `placebo_hint`）

| 指标 | `silent_control`（`slot_0`） | `inject_hint`（`slot_1`） | `placebo_hint`（`slot_2`） |
|---|---|---|---|
| 最终类别 (`outcomeCategory`) | **`verifier_passed`** | **`verifier_passed`** | **`provider_failure`** |
| ITT 归类 (`ittDisposition`) | `model_success` | `model_success` | `infra_incomplete` |
| Verifier 判定 | **`PASS`**（`VERIFIER_PASS:CANARY-01`） | **`PASS`**（`VERIFIER_PASS:CANARY-01`） | 未评测（`provider_server_error_http_502`） |
| 终止原因 (`stopReason`) | `completed` | `completed` | `provider_failure`（代理故障码 `TOOL_ARGS_INVALID`） |
| 有效完成请求数（代理结算笔数） | `5`（`5`） | `4`（`4`） | `0`（`1`，上游 `HTTP 200` 已结算） |
| 工具调用次数 / 编辑轮次 | `4` / `1` | `5` / `1` | `0` / `0` |
| 修改文件 | `src/quota_window.py` | `src/quota_window.py` | 无 |
| 先例提示解析 (`hintLocatorResolved`) | `false`（无提示） | **`true`**（`prec_canary_01_hist#1@1`，审计记录 `1` 条） | `false`（中性占位无 locator） |
| 主动 Recall 调用 (`activeRecallCalls`) | `0` | `0` | `0` |
| 臂总输入 / 缓存命中 / 输出 / 总 Token | `18,747` / `16,527` / `911` / `19,658` | `16,391` / `14,382` / `1,005` / `17,396` | 代理结算：`2,841` / `2,809` / `80` / `2,921`（臂报告记 `0`） |
| 有效耗时 (`effectiveTimeMs`) | `16,207 ms` | `10,426 ms` | `1,407 ms` |
| 跨臂隔离 / 隐藏推理 | 干净 / `0` | 干净 / `0` | 干净 / `0` |

> **说明**：`inject_hint` 在第 1 步读取了 `prec_canary_01_hist#1@1` 并比 `silent_control` 少用 1 轮推理、少耗时 ~5.8s 完成修复；但因样本量 `N=1` 且为合成 Canary，**不作任何统计或效能推断**。

---

## 5. Prompt Cache 实测、绝对未缓存 Token 与冷热缓存差异

缓存命中率公式：`cache_read_input_tokens / (input_tokens + cache_read_input_tokens + cache_creation_input_tokens)`。工程目标 98% 为观测指标，非执行门槛。

### 5.1 阶段与臂级汇总（直接取自 `report.json` `cacheBreakdown`）

| 观测分桶 | 请求数 | 绝对未缓存 Input (`uncached`) | 缓存读取 (`cache_read`) | 缓存写入 (`cache_write`) | 总输入 (`total_input`) | 实际缓存命中率 |
|---|---:|---:|---:|---:|---:|---:|
| **总体 (`overall`)** | **11** | **22**（仅 2 tok/笔） | **33,718** | **6,546** | **40,286** | **83.70%** |
| 冷启动 (`runColdStart` / `taskFirstTurn`) | 1 | 2 | 0 | 2,305 | 2,307 | 0.00% |
| 热预分叉 (`warmPrefork`) | 0 | 0 | 0 | 0 | 0 | — |
| **分叉首轮 (`forkFirstTurn`，三臂 s1)** | **3** | **6** | **7,923** | **614** | **8,543** | **92.74%** |
| **臂后续轮次 (`armSubsequentTurns`)** | **7** | **14** | **25,795** | **3,627** | **29,436** | **87.63%** |
| 按臂：`prefork` | 1 | 2 | 0 | 2,305 | 2,307 | 0.00% |
| 按臂：`silent_control` | 5 | 10 | 16,527 | 2,210 | 18,747 | 88.16% |
| 按臂：`inject_hint` | 4 | 8 | 14,382 | 2,001 | 16,391 | 87.74% |
| 按臂：`placebo_hint` | 1 | 2 | 2,809 | 30 | 2,841 | **98.87%** |

### 5.2 逐笔完整账本明细（11/11 笔，全部 `HTTP 200`）

| Seq | Request ID | HTTP | Uncached | Cache Read | Cache Write | Total Input | Output | Total Tok | 命中率 | 本地最坏预留 (USD) | 内容故障码 |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| 1 | `CANARY-01-prefork-s1` | 200 | 2 | 0 | 2,305 | 2,307 | 84 | 2,391 | 0.00% | $0.001652 | — |
| 2 | `CANARY-01-silent_control-s1` | 200 | 2 | 2,305 | 504 | 2,811 | 92 | 2,903 | 82.00% | $0.001987 | — |
| 3 | `CANARY-01-silent_control-s2` | 200 | 2 | 2,809 | 510 | 3,321 | 56 | 3,377 | 84.58% | $0.002216 | — |
| 4 | `CANARY-01-silent_control-s3` | 200 | 2 | 3,319 | 390 | 3,711 | 495 | 4,206 | 89.44% | $0.003557 | — |
| 5 | `CANARY-01-silent_control-s4` | 200 | 2 | 3,709 | 676 | 4,387 | 69 | 4,456 | 84.55% | $0.002914 | — |
| 6 | `CANARY-01-silent_control-s5` | 200 | 2 | 4,385 | 130 | 4,517 | 199 | 4,716 | **97.08%** | $0.003321 | — |
| 7 | `CANARY-01-inject_hint-s1` | 200 | 2 | **2,809** | 80 | 2,891 | 166 | 3,057 | **97.16%** | $0.002222 | — |
| 8 | `CANARY-01-inject_hint-s2` | 200 | 2 | 2,889 | 1,115 | 4,006 | 495 | 4,501 | 72.12% | $0.003741 | — |
| 9 | `CANARY-01-inject_hint-s3` | 200 | 2 | 4,004 | 676 | 4,682 | 69 | 4,751 | 85.52% | $0.003099 | — |
| 10 | `CANARY-01-inject_hint-s4` | 200 | 2 | 4,680 | 130 | 4,812 | 275 | 5,087 | **97.26%** | $0.003695 | — |
| 11 | `CANARY-01-placebo_hint-s1` | 200 | 2 | **2,809** | 30 | 2,841 | 80 | 2,921 | **98.87%** | $0.001976 | **`TOOL_ARGS_INVALID`** |
| **合计** | **11 笔** | **11×200** | **22** | **33,718** | **6,546** | **40,286** | **2,080** | **42,366** | **83.70%** | **$0.030379** | **`TOOL_ARGS_INVALID`: 1** |

### 5.3 冷启动与热缓存差异分析

1. **静态前缀 + 分叉边界 4 断点策略完全生效**：
   - **绝对未缓存 Token 仅 `2` token/请求**（总计 `22 / 40,286 = 0.055%`），几乎全部前缀与历史轮次均进入缓存读或一次性增量写。
   - **冷启动（`seq=1`）** 写入 `2,305` tokens（tools + system + user prompt）后，`silent_control-s1`（`seq=2`）直接 `100%` 命中该 `2,305` tokens，并把预分叉的 `assistant` 工具调用 + `bash` 报错输出写入 `504` tokens，建立起完整的 **`2,809` tokens 分叉点前缀缓存**。
   - **跨臂分叉首轮共享（`seq=7`、`seq=11`）**：`inject_hint-s1` 与 `placebo_hint-s1` 均精准 **`100%` 命中全部 `2,809` tokens 的预分叉前缀**，各自仅写入其单因子提示后缀（`80` / `30` tokens），单步命中率分别达 **`97.16%`** 与 **`98.87%`**（超越 98% 工程目标）。
2. **为何整体命中率为 `83.70%` 而非 98%？**
   - 在仅 4–5 步的短任务中，每一轮新产生的工具结果（例如读取源码 `510`–`1,115` tokens、单元测试输出 `130`–`676` tokens）在首次进入上下文时必然计入 `cache_creation_input_tokens` 写一次，下一轮再全部命中（见 `seq=6` `97.08%`、`seq=10` `97.26%`）。这不是缓存失效或前缀漂移，而是短轨迹中“首写分摊”的物理下限；在 20 题多轮长轨迹中（且跨题共享静态 `tools + system` 前缀），整体命中率还会进一步提升。

---

## 6. 费用与账务完整性

| 计费维度 | 数值 | 说明 |
|---|---|---|
| **ACTUAL COST USD（真实账单）** | **`UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`** | 须以 Sub2API / 上游真实账单对账为准；定位窗口 `2026-12-04T23:56:31Z`–`23:57:04Z`（11 笔请求，运行 ID `exp002r-haiku-canary-866d3ff7a4f4fc8c`） |
| 本地最坏单价结算预留 (`proxySettledEstCostUsd`) | **`$0.030379`** | 按输入 `$0.625/1M`（全部输入按 5m 写价保守计）、输出 `$2.50/1M` 计；占 Part A `$1.00` 上限的 **3.04%** |
| 目录阶梯参考估算（**非实际账单**） | `$0.010988` | 仅供口径参考：uncached `22×$0.50/1M ($0.000011)` + read `33,718×$0.05/1M ($0.001686)` + write `6,546×$0.625/1M ($0.004091)` + output `2,080×$2.50/1M ($0.005200)` |
| 未确认请求 / 不确定锁定 / 代理停机 | `0` / `0` tok (`$0.00`) / `false` | 全部 11 笔精确结算，无停机、无残留锁定 |
| Part B Stage 1 消耗 | **`0` 笔 / `$0.00`** | 按 Canary 失败停机条件未启动 |

---

## 7. `TOOL_ARGS_INVALID` 离线根因诊断（零额外线上调用）

### 7.1 已证事实（100% 来自账本、报告与源码）

1. **故障精确位置**：仅 `seq=11`（`CANARY-01-placebo_hint-s1`）触发 `contentFaultCode = "TOOL_ARGS_INVALID"`。该笔请求的前置校验已**全部通过**：
   - 上游 `HTTP 200`、合法 JSON、无凭据回显；
   - `model == "combo/claude-haiku-5-5"`；
   - `usage` 四桶 + 扩展字段严格校验通过，`thinking == 0`；
   - **Pass 1 全响应 fail-closed 预扫通过**（无隐藏推理块、无私有字段/signature、无未知块类型）；
   - `haikuBlockShape`（块形态）、`tool_use.id` 正则、ID 去重、以及 **工具名属于 6 个已启用工具之一** 全部通过。
2. **唯一拒绝点**：`stage1_haiku.go:614` 调用 `validateOpenAIToolCall(call, schema)`（定义于 `protocol_openai.go:260-292`）返回错误，被统一映射为单一诊断码 `TOOL_ARGS_INVALID`，代理返回臂级 `HTTP 502` 直接终止整条 `placebo_hint` 臂。
3. **`validateOpenAIToolCall` 当前把 4 类不同模型参数错误折叠进同一个码**（`protocol_openai.go:268-290`）：
   - **分支 1（非对象）**：`input` 不是 JSON object（如 `null` 或数组）；
   - **分支 2（多余或重复键）**：模型传入 schema 未声明的参数键（例如模型按常见 coding agent 习惯给 `read_file` 传 `offset`/`limit`/`start_line`/`end_line`，给 `bash` 传 `timeout`/`description`，或给 `edit_file` 传 `replace_all`）；
   - **分支 3（非字符串值）**：任意参数值不是 JSON string（例如整数、布尔值或 `null`）；
   - **分支 4（缺少必填键）**：对象缺少 `required` 键（例如传 `{}` 或省略 `locator_ref` / `query` / `path` / `command`）。
   - **诚实边界声明**：因实验隐私/安全合约规定不落盘原始模型响应文本，仅凭当前单一 `TOOL_ARGS_INVALID` 码**不能证明** `seq=11` 具体命中上述 4 个分支中的哪一个（例如无法事后证明究竟是 `read_file` 多传可选参数，还是在无 locator 的 `placebo_hint` 下误调 `read_precedent` 传空 `{}`/`null`）。

### 7.2 关键架构发现：与 LumenCortex Core 及 EXP-002-R 自有 `tools.go` 的职责错位

对照只读 Core `LumenCortex-Core/provider/anthropic/wire.go:289-302,469-481` 与 EXP-002-R 自有 `tools.go:61-63,195-518`：

1. **Core `provider/anthropic/wire.go` 的协议层职责**：线缆/协议适配器只校验协议结构与安全边界（合法 JSON、非空工具名、回放时非对象 `input` 规范化为 `{}`），**从不在代理/协议层把“模型填错工具参数”当作 `HTTP 502` 致命故障杀死整个会话**。
2. **EXP-002-R `tools.go` 已原生具备工具参数报错回环能力**：`tools.go:61-63` 已明确定义 `ToolDispositionUnsupportedCapability = "unsupported_capability"`（注释原话：*“The call asked for something the tool interface does not offer (unknown tool, malformed arguments, empty command); nothing ran”*），且该处置**永不触发 `t*` 领域失败**，而是把结构化错误信息作为 `tool_result` 返回给模型，让模型在既有步数预算内自行修正。
3. **当前错位对 20 题 Stage 1 的直接风险**：
   - 在真实 20 题 × 3 臂（约 300–600 笔请求）中，即便 Haiku 在 Anthropic Messages API 协议层 100% 兼容，模型偶发多传一个可选参数（如 `offset`/`limit`/`timeout`）或漏填必填参数是**模型侧工具调用失误**，而非上游网关/供应商协议故障。
   - 若继续在代理层一刀切返回 `HTTP 502`：不仅会立刻终止整条实验臂，更会把**模型自身能力/遵从误差**错误归类为 `infra_incomplete`（导致有效配对样本被踢出完整对对比、拉宽最坏 ITT 区间），这也很可能解释了前一晚 20 题 Stage 1 中 15/20 题触发 `HAIKU_CONTENT_PROTOCOL_INVALID` 的主要成因之一。

---

## 8. 下一步建议（等待 Owner 决策；当前严格保持零新增线上调用）

基于本次离线诊断，建议 Owner 在以下两个清晰路径中拍板（在您批准前，不改共享协议代码、不发任何线上请求）：

- **方案 A（推荐）：将“模型侧工具参数 schema 错误”归还工具层 `tool_result` 回环 + 细化诊断子码**
  - **代理层继续严格 fail-closed（零安全退让）**：仍由 Pass 1 拦截一切隐藏推理/私有字段/未知块类型；仍拒绝非 `text`/`tool_use` 块、非法/重复 `tool_use.id`、未启用工具名、非 JSON object 的 `input`（以及嵌套/超长或含隐藏字段键的畸形对象）。
  - **工具层（`tools.go`）承接参数 schema 校验**：当模型对合法已启用工具传错参数（多余键、非字符串值、缺少必填键）时，不杀死整臂，而是记录固定细分计数（`TOOL_ARGS_UNEXPECTED_KEY` / `TOOL_ARGS_NON_STRING` / `TOOL_ARGS_MISSING_REQUIRED` + 工具名枚举）并返回标准 `ToolDispositionUnsupportedCapability` `tool_result` 错误消息（不触发 `t*`），让模型在原有步数预算内自纠。
  - **说明**：该改动涉及 `stage1_haiku.go`、`protocol_openai.go`（`ValidateCompleteObservableHistory` 对已记录的失败工具调用的回放兼容性）与 `tools.go`，属于测试底座/Gate A 边界相邻调整，需您显式批准后实施，并经独立复核后再做一次 Canary 验证。

- **方案 B（仅细化诊断码，不改代理 502 行为）**：
  - 仅在 `stage1_haiku.go` 将 `TOOL_ARGS_INVALID` 拆分为 4 个固定子码（`TOOL_ARGS_NOT_OBJECT` / `TOOL_ARGS_UNEXPECTED_OR_DUP_KEY` / `TOOL_ARGS_NON_STRING_VALUE` / `TOOL_ARGS_MISSING_REQUIRED`），保留代理返回 `HTTP 502` 的现有严格行为，再申请一次新的 Part A Canary 以观测具体命中的子码。
  - **权衡**：多花一次 Canary 仅确认具体是 4 个分支中的哪一个，但若真实 Haiku 在 20 题里仍偶发多传参数或漏参，代理 502 仍会在 Stage 1 造成 `infra_incomplete` 污染。

---

## 9. 总结核对表

- [x] Part A Canary 按单次授权执行完成，证据目录不可变保留。
- [x] 检测到 `CANARY_INCOMPLETE_OR_FAILED` 后立即停止付费执行，**Part B Stage 1 未启动（0 笔 / $0.00）**。
- [x] 固定诊断码（`TOOL_ARGS_INVALID: 1`）、9 链路结果、三臂与 Verifier 判定、实际缓存命中率（总体 `83.70%` / 冷启动 `0.00%` / 分叉首轮 `92.74%` / `placebo_hint-s1` `98.87%` / 绝对未缓存 `22` tok = `2` tok/笔）、本地预留费用（`$0.030379`）及待对账声明完整记录。
- [x] 源码级离线诊断完成，严格区分已证事实与未落盘假设，给出明确方案 A/B 交 Owner 裁决。
