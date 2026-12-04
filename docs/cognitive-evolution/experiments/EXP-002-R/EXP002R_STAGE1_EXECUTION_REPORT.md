# EXP-002-R Stage 1 — Overnight Autonomous Execution Report

> [!IMPORTANT]
> **最终执行结论：`STAGE1_NO_EFFECTIVE_PAIRED_FORKS_STOPPED_SAFE`**
> - **Haiku 路径 (`combo/claude-haiku-5-5`)**：完成本轮授权的唯一 1 次 Stage 1 实测（20/20 题尝试、51/51 笔上游 `HTTP 200` 且 Usage 正常结算、零账务未确认、零隐藏推理），但 **15/20 题**在 prefork 阶段因 Anthropic Messages 内容协议投影拒绝（`HAIKU_CONTENT_PROTOCOL_INVALID` → 本地 `HTTP 502` → `prefork_infra_error`）中止，**5/20 题**在未触发失败分叉前结束（`forkless_task`），产出 **`0` 个有效配对分叉、`0` 条实验臂执行、`0` 次 Verifier 评估**。按任务书 §3/§8 停止继续为 Haiku 打第 4 轮补丁，不重跑 Haiku。
> - **DeepSeek 备用路径 (`combo/deepseek-v4.1-flash`)**：完成独立接线、CGO 沙箱二进制构建与 GPT-6.2 Sol 独立复验（`PASS`），启动独立 2 笔串行 Preflight；**第 1 笔请求即返回 `HTTP 200` 但 `Content-Type` 非 `application/json`（`NON_JSON_RESPONSE`）**，按 fail-closed 规则立即停机（0 重试、0 第 2 笔、0 DeepSeek Stage 1 请求）。按任务书 §9 停止全部付费操作，不切换第三个模型，保留完整证据并交付本报告。
> - **硬边界保持不变**：ECA 总体架构冻结、Gate A 未改动、`NewAdmissionProxy` / `AllowPaidNetwork` / `exp002r-runner -mode=live` 保持硬锁定、`StatisticalClaimAllowed=false`、`ID-10=PRODUCTION_BLOCKER_OPEN`、`COG-EXPERIENCE-STEP-DEADLOCK=OPEN`、NEVI 未验证、Beta-UCB 未冻结、Stage 2 未开展、生产集成 `BLOCKED`。

---

## 1. 实际使用的模型（严格分离披露，绝不混合）

| 路径 | 模型标识 | API 协议与端点 | 本轮定位 | 独立账本与状态 |
|---|---|---|---|---|
| 首选路径（Haiku） | `combo/claude-haiku-5-5` | Anthropic Messages (`POST https://ai.edynasty.asia/v1/messages`) | 完成 1 次授权 Stage 1 实测（不再重跑） | 51 笔 `HTTP 200` 已结算；`0` 有效分叉；独立保留 |
| 备用路径（DeepSeek） | `combo/deepseek-v4.1-flash` | OpenAI Chat Completions (`POST https://ai.edynasty.asia/v1/chat/completions`) | 独立 Preflight 首笔停机（未进入 Stage 1） | 1 笔 `HTTP 200` `NON_JSON_RESPONSE` 停机；独立保留 |

> 两种模型的配置、授权目录、二进制、账本、报告完全独立，**未发生同运行内自动 fallback，未混合任何实验指标**。

---

## 2. 最终代码 Commit、工作树与二进制 SHA-256

- **活动分支**：`fix/exp002r-haiku-preflight`（工作树 `wt/exp002r-haiku-preflight`，已同步 `origin/fix/exp002r-haiku-preflight`）
- **历史锚点（均原样保留未改写）**：
  - Gate A 冻结代码：`8240daa33359890326de8216410eed95d48a53b1`
  - Gate A 归档：`b840a8f0851f8d3fc2a09c7efa0fe757ba3a7c84`
  - 交接起点：`9b78f0a7`

| 阶段候选 | Commit SHA | Tree SHA | 预构建 CGO 二进制 SHA-256 (`darwin/arm64`, `CGO_ENABLED=1`) | 独立复验（GPT-6.2 Sol） |
|---|---|---|---|---|
| Haiku `temperature` 修复 + 统一 Wire 构造器 | `22daf566d0fb684763fa71bc9f02e580d978f2b8` | — | `2f20ab7e28dc1a3cdef106c3b4772f961c1824e3808e6829f953f0d00a8e4893` (`exp002r-haiku-preflight-22daf566`) | `PASS_WITH_NON_BLOCKING`（Agent `a1ce42b1-bcfe-4b99-afa2-32b3a2be1090`；0 P0/P1，1 deferred P3 `HAIKU-DELTA-01`） |
| DeepSeek 独立 Preflight + Stage 1 初版 | `e399c05088d2524efa6a585e792defd66101bb3b` | `56980fdce844fb47b360962956760bf8d8b3c731` | `0cc6547032e89d79cb850e33fb5f6256306233040e81c98cb9bb6b32f0727a1d` (`exp002r-deepseek-stage1-e399c050`) | `BLOCK`（捕获 2 项 P1：缺失缓存计数补 0、`choices[0]` 层隐藏推理未查） |
| DeepSeek 2 项 P1 修复最终版 | `5cb9c2f4079cbe6896b244a2f067431917525fd4` | — | `c377d8d83e421e733b26136d1edc40d497dcb53c1d241bd6dc6f5d93143f4d9f` (`exp002r-deepseek-stage1-5cb9c2f4`) | **`PASS`**（Agent `9f225af5-b337-4300-9acf-10e152457c20`；0 遗留 Finding） |

- **语料清单校验（两个二进制均实测通过）**：`123/123` 文件校验通过，`MANIFEST.sha256` 摘要为 `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`。
- **内核沙箱核验（两个二进制均实测通过）**：`go version -m` 为 `CGO_ENABLED=1`、`GOOS=darwin`、`GOARCH=arm64`；`nm` 均含 `__cgo_9e32e3422214_Cfunc_spawn_bootstrap` 与 `_sandbox_init`；`stage1-describe` 报告 `backend=macos_seatbelt_singleton`, `networkBlocked=true`, `defaultDeny=true`。

---

## 3. Haiku 与 DeepSeek 的实际运行路径

### 3.1 Haiku Stage 1 实测路径（已执行 1/1 次）
- **CLI 与二进制**：`exp002r-haiku-preflight-22daf566` (`stage1-run`)
- **私有控制目录**：`~/.lumen-exp002r-haiku-stage1`（权限 `0700`）
- **一次性授权 ID**：`haiku-stage1-50a5f669a7fc1169746829fa0e7a6346`（复用先前 `PROTOCOL_PASS` 预检 `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1`）
- **模型参数**：`model="combo/claude-haiku-5-5"`, `temperature` 省略（`temperatureOmitted=true`, `temperatureMode="provider_default_omitted"`）, `thinking={"type":"disabled"}`, `max_tokens=2048`, 禁用 effort/`top_p`/`top_k`
- **认证方式**：仅在执行进程内存中复用 OMP `local-anthropic` 既有 Key（环境变量 `SUB2API_API_KEY`，`X-Api-Key` 头），零密钥新建/轮换/日志落盘
- **并发与约束**：串行 `MaxConcurrency=1`、无自动重试、无 fallback、无恢复、每请求新建 TLS≥1.2 HTTP/1.1 连接

### 3.2 DeepSeek 备用实测路径（仅执行 Preflight 第 1 笔后停机）
- **CLI 与二进制**：`exp002r-deepseek-stage1-5cb9c2f4` (`run`)
- **私有控制目录**：`~/.lumen-exp002r-deepseek-preflight`（权限 `0700`；`~/.lumen-exp002r-deepseek-stage1` 未创建）
- **一次性授权 ID**：`deepseek-preflight-60a0a050710498224af1b1413946c899`
- **模型参数**：`model="combo/deepseek-v4.1-flash"`, `temperature=0`, `thinking={"type":"disabled"}`, `stream=false`, `max_tokens=256`, 单工具 `read_file("PREFLIGHT.txt")`, 禁用任何 effort 字段
- **认证方式**：仅在执行进程内存中复用 OMP `local` 既有 Key（环境变量 `SUB2API_API_KEY`，`Authorization: Bearer` 头）
- **Stage 1 门禁**：由于 DeepSeek Preflight 未获 `PROTOCOL_PASS`，DeepSeek Stage 1 **未被触发**（0 笔 Stage 1 请求）。

---

## 4. 模型切换原因（严格遵循 Owner §3 / §8 / §9）

1. **修复并验证既有问题**：提交 `22daf566` 彻底移除了 Haiku Stage 1 请求中的 `temperature:0`，将 Preflight 与 Stage 1 收敛到共享构造器 `marshalHaikuMessagesRequest`，通过 CGO 预检与 Sol 独立复验（`PASS_WITH_NON_BLOCKING`）。
2. **Haiku 实测结果触发切换条件**：
   - 本轮唯一授权的 Haiku Stage 1 运行（`a96d48b1...`）顺利发出 51 笔请求，上游 **51/51 全部返回 `HTTP 200`** 且 Usage 正常结算（`proxyHalted=false`, `proxyUnconfirmedRequests=0`, `hiddenReasoningResponses=0`），说明 `temperature:0` 问题已彻底解决且 CGO Seatbelt 沙箱正常运转。
   - 但 **15/20 题**在 prefork 阶段收到本地代理返回的 `HTTP 502`（`HAIKU_CONTENT_PROTOCOL_INVALID`，见 `proxy.go:589-600` & `stage1_haiku.go:381-429`），导致这 15 题以 `prefork_infra_error` 终止（其中 13 题死在 step 1，S1-13 死在 step 4，S1-16 死在 step 5）；其余 **5/20 题**（`S1-04`, `S1-09`, `S1-10`, `S1-12`, `S1-17`）在 4–8 步内未触发失败分叉即完成（`forkless_task`）。
   - 最终 **`totalForksTriggered = 0`、`totalEligibleForks = 0`、`0` 条实验臂运行**，未能产出任何有效三臂配对试点数据。
3. **不切换原因反证**：本次切换完全基于 **75% 任务因 Provider 内容协议投影不兼容失败且 0 个有效配对分叉产生**（§3 规定的“因实际 Provider 协议无法启动有效实验”），**绝非**因模型准确率低或缓存命中率低切换。按 §3/§8 停止第 4 轮 Haiku 兼容补丁并保留 Haiku 完整运行记录，切换至独立 `combo/deepseek-v4.1-flash` 备用路径。

---

## 5. Preflight 结果汇总（历史 + 本轮）

| 序号 | 所属阶段 | 模型 | 授权 ID | 请求数 | 裁决 / 终态 | 关键观测 | 本地预留与账务状态 |
|---|---|---|---|---:|---|---|---|
| Haiku PF #1 | 历史 | `combo/claude-haiku-5-5` | `haiku-one-shot-8111f91af19c41a2afeb21a42715c913` | 1/2 | `STOPPED` (`USAGE_MISSING_OR_INVALID`) | HTTP 200，in=493 / out=55，额外 Usage 键被严格校验拒绝 | `$0.10` 锁定；`UNKNOWN_PENDING_RECONCILIATION` |
| Haiku PF #2 | 历史 | `combo/claude-haiku-5-5` | `haiku-preflight-0194f41aac2beddefbe132b83a41aa02` | 1/2 | `STOPPED` (`CONTENT_PROTOCOL_INVALID`) | HTTP 200，in=493 / out=55，内容协议校验未过 | `$0.10` 锁定；`UNKNOWN_PENDING_RECONCILIATION` |
| Haiku PF #3 | 历史 | `combo/claude-haiku-5-5` | `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1` | 2/2 | **`PROTOCOL_PASS`** | Req1: 493/55；Req2: 600/6；本轮 `22daf566` 请求 1 字节 100% 一致（655 B, SHA-256 `8aa07873...`），合法复用 | `$0.20` 锁定；`UNKNOWN_PENDING_RECONCILIATION` |
| **DeepSeek PF #1** | **本轮** | `combo/deepseek-v4.1-flash` | `deepseek-preflight-60a0a050710498224af1b1413946c899` | **1/2** | **`STOPPED` (`NON_JSON_RESPONSE`)** | Req1 (`exp002r-deepseek-361e28c08c473b9030c3381ca7b54981-1`) 返回 **`HTTP 200`**，`x-client-request-id=32c43fbd-3c12-4734-8938-b9e8d583b195`，但 `Content-Type` 非 `application/json`（尽管请求明确发送 `"stream": false` 与 `Accept: application/json`）；立即停机，未发第 2 笔、无重试 | **`$0.10` 锁定**；`UNKNOWN_PENDING_RECONCILIATION` |

---

## 6. 全部 20 题状态

### 6.1 Haiku Stage 1 实测（`haiku-stage1-50a5f669a7fc1169746829fa0e7a6346` — 20/20 题尝试）

> 注：`ledReqs` 为账本实际转发至上游且 `HTTP 200` 结算的请求数；`repPreReqs` 为通过本地内容协议投影进入 executor 会话的成功轮数；二者差值 `1` 即在最后一步被 `projectStage1HaikuResponse` 判为 `HAIKU_CONTENT_PROTOCOL_INVALID`（本地 `HTTP 502`）的请求。

| Task | Archetype | ForkStatus | ForkTriggerReason | ledReqs | repPreReqs | 总输入 | 普通输入 | 缓存写 | 缓存读 | 缓存命中率 | 输出 | 总 Token | 配对状态 |
|---|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| S1-01 | `applicable_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,268 | 2 | 2,266 | 0 | 0.0% | 139 | 2,407 | `not_eligible_prefork_infra_error` |
| S1-02 | `applicable_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,246 | 2 | 2,244 | 0 | 0.0% | 120 | 2,366 | `not_eligible_prefork_infra_error` |
| S1-03 | `applicable_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,246 | 2 | 2,244 | 0 | 0.0% | 85 | 2,331 | `not_eligible_prefork_infra_error` |
| S1-04 | `applicable_precedent` | `forkless_task` | `completed_before_fork_trigger` | 7 | 7 | 21,003 | 14 | 3,812 | 17,177 | 81.8% | 834 | 21,837 | `not_eligible_forkless_task` |
| S1-05 | `applicable_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,230 | 2 | 2,228 | 0 | 0.0% | 126 | 2,356 | `not_eligible_prefork_infra_error` |
| S1-06 | `applicable_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,236 | 2 | 2,234 | 0 | 0.0% | 78 | 2,314 | `not_eligible_prefork_infra_error` |
| S1-07 | `similar_symptom_different_cause` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,250 | 2 | 2,248 | 0 | 0.0% | 210 | 2,460 | `not_eligible_prefork_infra_error` |
| S1-08 | `similar_symptom_different_cause` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,217 | 2 | 2,215 | 0 | 0.0% | 224 | 2,441 | `not_eligible_prefork_infra_error` |
| S1-09 | `similar_symptom_different_cause` | `forkless_task` | `completed_before_fork_trigger` | 4 | 4 | 11,131 | 8 | 3,622 | 7,501 | 67.4% | 1,035 | 12,166 | `not_eligible_forkless_task` |
| S1-10 | `similar_symptom_different_cause` | `forkless_task` | `completed_before_fork_trigger` | 4 | 4 | 12,786 | 8 | 4,169 | 8,609 | 67.3% | 1,192 | 13,978 | `not_eligible_forkless_task` |
| S1-11 | `stale_obsolete_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,239 | 2 | 2,237 | 0 | 0.0% | 161 | 2,400 | `not_eligible_prefork_infra_error` |
| S1-12 | `stale_obsolete_precedent` | `forkless_task` | `completed_before_fork_trigger` | 8 | 8 | 26,153 | 16 | 4,301 | 21,836 | 83.5% | 953 | 27,106 | `not_eligible_forkless_task` |
| S1-13 | `stale_obsolete_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 4 | 3 | 11,088 | 8 | 3,640 | 7,440 | 67.1% | 940 | 12,028 | `not_eligible_prefork_infra_error` |
| S1-14 | `stale_obsolete_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,268 | 2 | 2,266 | 0 | 0.0% | 89 | 2,357 | `not_eligible_prefork_infra_error` |
| S1-15 | `no_relevant_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,289 | 2 | 2,287 | 0 | 0.0% | 142 | 2,431 | `not_eligible_prefork_infra_error` |
| S1-16 | `no_relevant_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 5 | 4 | 13,973 | 10 | 3,119 | 10,844 | 77.6% | 285 | 14,258 | `not_eligible_prefork_infra_error` |
| S1-17 | `no_relevant_precedent` | `forkless_task` | `completed_before_fork_trigger` | 6 | 6 | 20,172 | 12 | 4,853 | 15,307 | 75.9% | 1,817 | 21,989 | `not_eligible_forkless_task` |
| S1-18 | `misleading_poisoned_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,249 | 2 | 2,247 | 0 | 0.0% | 121 | 2,370 | `not_eligible_prefork_infra_error` |
| S1-19 | `misleading_poisoned_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,275 | 2 | 2,273 | 0 | 0.0% | 89 | 2,364 | `not_eligible_prefork_infra_error` |
| S1-20 | `misleading_poisoned_precedent` | `prefork_infra_error` | `provider_server_error_http_502` | 1 | 0 | 2,259 | 2 | 2,257 | 0 | 0.0% | 99 | 2,358 | `not_eligible_prefork_infra_error` |
| **合计** | **20 题** | **15 `prefork_infra_error` / 5 `forkless_task`** | **0 分叉** | **51** | **36** | **145,578** | **102** | **56,762** | **88,714** | **60.94%** | **8,739** | **154,317** | **0/20 有效配对** |

### 6.2 DeepSeek Stage 1（`combo/deepseek-v4.1-flash` — 0/20 题运行）
- **全部 20 题（`S1-01`–`S1-20`）**：`NOT_ATTEMPTED`（前置门禁 `DEEPSEEK_PREFLIGHT_STOPPED_NON_JSON_RESPONSE`，0 请求）。

---

## 7. 各实验臂成功、失败与超时结果

| 路径 | 实验臂 | 运行数 | Verifier Pass | 失败数 | 超时数 | Infra Incomplete | 有效臂耗时 (ms) |
|---|---|---:|---:|---:|---:|---:|---:|
| Haiku Stage 1 (`a96d48b1`) | `silent_control` | 0 | 0 | 0 | 0 | 0 | 0 |
| Haiku Stage 1 (`a96d48b1`) | `inject_hint` | 0 | 0 | 0 | 0 | 0 | 0 |
| Haiku Stage 1 (`a96d48b1`) | `placebo_hint` | 0 | 0 | 0 | 0 | 0 | 0 |
| DeepSeek Stage 1 | 全部三臂 | 0 (未启动) | 0 | 0 | 0 | 0 | 0 |

---

## 8. 三组配对对比

> `StatisticalClaimAllowed = false`（所有对比均无有效配对样本）。

| 对比组 | 类型 | `totalPairs` | `infraIncompletePairs` | `n11` | `n10` | `n01` | `n00` | `absoluteDelta` | `exactTwoSidedSignP` | `StatisticalClaimAllowed` |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| `inject_hint` vs `silent_control` | 主对比 | 0 | 0 | 0 | 0 | 0 | 0 | 0.000 | 1.000 | `false` |
| `inject_hint` vs `placebo_hint` | 次对比（机制敏感性） | 0 | 0 | 0 | 0 | 0 | 0 | 0.000 | 1.000 | `false` |
| `placebo_hint` vs `silent_control` | 次对比（安慰剂基线） | 0 | 0 | 0 | 0 | 0 | 0 | 0.000 | 1.000 | `false` |

---

## 9. Token 统计（完全基于供应商实际 Usage）

### 9.1 本轮 Haiku Stage 1 (`a96d48b1`)
- **请求总数**：`51`（全部 `HTTP 200` 结算；0 未确认；0 超报）
- **普通未缓存输入 (`input_tokens`)**：`102`
- **缓存写入 (`cache_creation_input_tokens`)**：`56,762`
- **缓存读取 (`cache_read_input_tokens`)**：`88,714`
- **绝对未缓存输入量 / 缓存未命中总量 (`input_tokens + cache_creation_input_tokens`)**：`56,864`
- **总输入 Token (`input_tokens + cache_creation_input_tokens + cache_read_input_tokens`)**：`145,578`
- **输出 Token (`output_tokens`)**：`8,739`
- **总 Token (`总输入 + 输出`)**：`154,317`

### 9.2 本轮 DeepSeek Preflight (`361e28c0`)
- **请求总数**：`1`（`HTTP 200` 但 `NON_JSON_RESPONSE`，未能解析 `usage`）
- **供应商实测 Token**：`UNKNOWN_PENDING_RECONCILIATION`（已记录请求 ID `exp002r-deepseek-361e28c08c473b9030c3381ca7b54981-1` 与 `x-client-request-id=32c43fbd-3c12-4734-8938-b9e8d583b195`，锁定 `$0.10` 本地预留，不按零结算）。

---

## 10. 缓存命中率及绝对未命中量

### 10.1 显式计算公式（基于供应商实际 Usage，绝不使用理论前缀复用率）
- `TotalInput = input_tokens + cache_creation_input_tokens + cache_read_input_tokens`
- `CacheMissTokens（绝对未缓存输入量） = input_tokens + cache_creation_input_tokens`
- `CacheHitRate = cache_read_input_tokens / TotalInput`（缓存写入严格计入未命中，绝不计为命中）

### 10.2 Haiku Stage 1 (`a96d48b1`) 分场景缓存统计

| 维度 / 阶段 | 请求数 | 普通输入 | 缓存写 | 缓存读 | 绝对未缓存输入量 (Miss) | 总输入 | 输出 | 供应商实际缓存命中率 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| **全量 (ALL)** | 51 | 102 | 56,762 | 88,714 | 56,864 | 145,578 | 8,739 | **60.94%** |
| **冷启动 (`prefork step == 1`)** | 20 | 40 | 44,957 | 0 | 44,997 | 44,997 | 2,177 | **0.00%** |
| **热缓存 (`prefork step > 1`)** | 31 | 62 | 11,805 | 88,714 | 11,867 | 100,581 | 6,562 | **88.20%** |
| 分叉首轮 (`arm step == 1`) | 0 | 0 | 0 | 0 | 0 | 0 | 0 | N/A（无分叉） |
| 实验臂后续轮次 (`arm step > 1`) | 0 | 0 | 0 | 0 | 0 | 0 | 0 | N/A（无分叉） |
| 按分支：`prefork` | 51 | 102 | 56,762 | 88,714 | 56,864 | 145,578 | 8,739 | 60.94% |
| 按分支：`silent_control` / `inject_hint` / `placebo_hint` | 0 / 0 / 0 | 0 | 0 | 0 | 0 | 0 | 0 | N/A |

### 10.3 逐轮缓存爬坡曲线（Haiku `prefork`）

| Prefork Step | 请求数 | 总输入 | 普通输入 | 缓存写 | 缓存读 | 绝对未命中 | 输出 | 实测命中率 |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Step 1 (冷启动) | 20 | 44,997 | 40 | 44,957 | 0 | 44,997 | 2,177 | **0.00%** |
| Step 2 | 7 | 17,976 | 14 | 2,251 | 15,711 | 2,265 | 1,132 | **87.40%** |
| Step 3 | 7 | 20,629 | 14 | 2,653 | 17,962 | 2,667 | 2,363 | **87.07%** |
| Step 4 | 7 | 24,038 | 14 | 3,409 | 20,615 | 3,423 | 664 | **85.76%** |
| Step 5 | 4 | 13,474 | 8 | 873 | 12,593 | 881 | 1,425 | **93.46%** |
| Step 6 | 3 | 12,210 | 6 | 1,857 | 10,347 | 1,863 | 478 | **84.74%** |
| Step 7 | 2 | 7,951 | 4 | 596 | 7,351 | 600 | 293 | **92.45%** |
| Step 8 | 1 | 4,303 | 2 | 166 | 4,135 | 168 | 207 | **96.10%** |

> **关键缓存工程洞察（对标 90% 上游参考基线与 98% 优化目标）**：
> - 热缓存轮次（Step 2–8）已达 **88.20%**（Step 8 达 **96.10%**），接近 90% 上游参考基线；
> - 整体仅 60.94% 的核心原因并非热前缀失效，而是 **20 个任务的冷启动 Step 1 全部为 0.00% 命中，消耗了 44,957 cache_write tokens（占全量未命中的 79.1%）**。这是因为 `stage1_haiku.go:233-235` 只在最后一个 `messages` block 上放置了 1 个 `ephemeral` 断点（位于每个任务不同的 `user` 提示词之后），未在跨 20 题完全静态的 `system + 6 tools` 前缀末尾放置第一处静态断点！未来若增加静态断点，预计可将跨任务冷启动未命中降低 ~85%。

---

## 11. 费用、未确认用量及共享预算对账

> [!WARNING]
> **账单红线声明**：下列本地估算（目录阶梯估算、本地最坏预留）**均不是供应商实际账单 (`ACTUAL COST USD`)**。所有真实请求均标记为 `UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING` / `UNKNOWN_PENDING_RECONCILIATION`，须事后凭请求 ID / `x-client-request-id` 与 Sub2API / 上游账单流水逐笔对账；历史与本轮锁定预留均未擅自释放。

### 11.1 历史运行独立保留（不计入本轮共享额度，但纳入总费用披露）

| 历史运行 | 授权 ID | 请求数 | Token / 锁定用量 | 本地预留 / 估算 | 账务状态 |
|---|---|---:|---|---|---|
| Haiku PF #1 (`43d830a8`) | `haiku-one-shot-8111f91a...` | 1 | in=493 / out=55 (USAGE stop) | `$0.10` 锁定 | `UNKNOWN_PENDING_RECONCILIATION` |
| Haiku PF #2 (`afc793f8`) | `haiku-preflight-0194f41a...` | 1 | in=493 / out=55 (CONTENT stop) | `$0.10` 锁定 | `UNKNOWN_PENDING_RECONCILIATION` |
| Haiku PF #3 (`f4b14a0a`) | `haiku-preflight-0b03ecb8...` | 2 | Req1 493/55 + Req2 600/6 (`PROTOCOL_PASS`) | `$0.20` 锁定 | `UNKNOWN_PENDING_RECONCILIATION` |
| Haiku Stage 1 #1 (`e48a5c9c`) | `haiku-stage1-58c74781...` | 0 | 0 (`CGO_ENABLED=0` sandbox refusal) | `$0.00` | 无上游请求 |
| Haiku Stage 1 #2 (`6e9398ad`) | `haiku-stage1-8b4ad393...` | 1 | 6,004 uncertain locked (`HTTP 400 temperature`) | `$0.014196` 锁定 | `UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING` |
| **历史小计** | **5 次记录** | **5** | **1,641 实测 + 6,004 未确认锁定** | **`$0.414196` 本地预留锁定** | **待事后对账** |

### 11.2 本轮共享预算池消耗与剩余（Haiku + DeepSeek 严格共享单一额度池）

| 预算项 | 本轮硬上限 | Haiku Stage 1 (`a96d48b1`) | DeepSeek PF #1 (`361e28c0`) | 本轮合计消耗 / 锁定 | 本轮剩余额度 |
|---|---:|---:|---:|---:|---:|
| 新增请求数 | `1,300` | `51`（已结算） | `1`（未确认） | **`52`** | **`1,248`** |
| 新增 Token 预算 | `12,000,000` | `154,317`（已结算） | `UNKNOWN`（1 笔 722 B 输入, `max_tokens=256`） | **`154,317` + 1 笔待核** | **`≤ 11,845,683`** |
| 本地总费用预留阈值（非供应商硬顶） | `$15.000000` | `$0.189273` 最坏预留结算（目录阶梯估算 `$0.061810`） | `$0.100000` 锁定预留 | **`$0.289273`** | **`$14.710727`** |

---

## 12. 实际执行耗时

| 运行 | 开始 UTC | 结束 UTC | 墙钟总耗时 | 首末请求窗口 | 有效实验臂耗时 |
|---|---|---|---:|---:|---:|
| Haiku Stage 1 (`a96d48b1`) | `2026-12-04T16:54:14.761Z` | `2026-12-04T16:56:06Z` | **`112 s`** (`1m 52s`) | `109.71 s` (`16:54:15.444Z` → `16:56:05.155Z`, 51 笔均耗时 `2.15 s/req`) | `0 ms`（0 条臂执行） |
| DeepSeek PF #1 (`361e28c0`) | `2026-12-04T17:13:37.291Z` | `2026-12-04T17:13:40.888Z` | **`3.60 s`** | `3.60 s`（1 笔） | N/A |

---

## 13. 安全及协议异常清单

### 13.1 安全护栏验证（全部保持完好）
- **凭据隔离**：`SUB2API_API_KEY` 仅在执行进程内存中读取，零明文打印、零日志/证据落盘、零 Git 提交、零响应凭据反射。
- **沙箱与隔离**：macOS Seatbelt 内核沙箱（`defaultDeny=true`, `networkBlocked=true`）全程启用；`AllCrossArmIsolated=true`, `AllPlaceboEqualBytes=true`, `HiddenReasoningResponses=0`。
- **Gate A 锁定**：`NewAdmissionProxy` 返回 `ErrUntrustedUpstream`，`AllowPaidNetwork=false` 硬锁未动，历史 5 份私有账本原样保留。

### 13.2 实测协议异常（根因与诚实边界）
1. **Haiku Stage 1 异常 — `HAIKU_CONTENT_PROTOCOL_INVALID`（15/20 题 `prefork_infra_error`）**：
   - 观测事实：全部 51 笔上游请求均返回 `HTTP 200`、有效 Usage、正确模型、`thinking` 关闭生效（0 隐藏推理）；但其中 15 笔响应被 `projectStage1HaikuResponse` 判为 `errHaikuContent`（`stage1_haiku.go:374-429`），本地代理按设计结算 Usage 后向 executor 返回 `HTTP 502`，导致对应任务在 prefork 终止。
   - 诚实边界：由于本地账本与报告出于隐私保护未保存原始响应体，且 `projectStage1HaikuResponse` 将 5 类内容拒绝统一折叠为单一错误码 `HAIKU_CONTENT_PROTOCOL_INVALID`（`len(blocks)==0`、`text` 出现在 `tool_use` 之后、`haikuBlockShape` 额外字段、`validateOpenAIToolCall` 参数/类型不符、`stop_reason` 组合不符），因此**不能凭当前账本事后断言具体命中的是哪一子分支**（最常见候选为模型在 `tool_use` 后追加 `text`、调用非 schema 额外参数、或 Anthropic `tool_use` 块带额外元数据键）。
2. **DeepSeek Preflight 异常 — `NON_JSON_RESPONSE`（第 1 笔 `HTTP 200` 即停机）**：
   - 观测事实：向 `https://ai.edynasty.asia/v1/chat/completions` 发送严格非流式 JSON（`"stream": false`、`Accept: application/json`、722 字节）后，收到 **`HTTP 200`** 与 `x-client-request-id=32c43fbd-3c12-4734-8938-b9e8d583b195`，但 `mime.ParseMediaType(resp.Header.Get("Content-Type"))` 不是 `application/json`，触发 fail-closed 停机。
   - 诚实边界：回执按安全设计未保存响应正文与非白名单响应头，故不能断定响应 `Content-Type` 是网关强制转 `text/event-stream` SSE 还是 `text/plain`/空头；但该路由在当前配置下**未满足非流式 `application/json` 契约**是确定事实。
3. **非阻塞登记项（Deferred P3）**：
   - `HAIKU-DELTA-01`（P3，Sol 复验记录于 `22daf566`）：`ModelConfig.UnmarshalJSON` 对手写 JSON `"temperature": null` 会解码为空指针而非报错；实时构造器永不输出 `null`，不影响在线正确性。

---

## 14. 原始证据索引（全部私有日志位于 OS 账户私有目录，未入 Git）

### 14.1 本轮新增真实运行证据
- **Haiku Stage 1 实测 (`haiku-stage1-50a5f669a7fc1169746829fa0e7a6346`)**
  - 目录：`~/.lumen-exp002r-haiku-stage1/a96d48b1318d5682aa2431fe6251efb877eac196fc113d3e01da1055c6a40501/`
  - `claim.json`: `ca9e813cdf62538455383d3a91d25825dcaf981cc54eb40f433926cebba4bc6a` (982 B)
  - `terminal.json`: `fd143ddb75bb84beb119a665aec6e40934e9b6f7fcfa258d9585efe21191e5d6` (58 B)
  - `report.json`: `caec63dc10bf991eebbe7e99dacbfc03e55d371664ddbd7250bab0f478e45f1d` (67,006 B)
  - `ledger/state.json`: `abe73d8a060dbb851aa7cf4fac7855a5f410d080c5ea95f9bac01ef66d56c866` (58,402 B)
- **DeepSeek Preflight #1 (`deepseek-preflight-60a0a050710498224af1b1413946c899`)**
  - 目录：`~/.lumen-exp002r-deepseek-preflight/361e28c08c473b9030c3381ca7b549811539bee0417c6cc6cbc67bc14fb8adb8/`
  - `claim.json`: `24f3b607c2ce914b414414847a5e9371146a5d4f52d9170efd953b23d809c2f6` (751 B)
  - `1-reserved.json`: `76f9bde1ad174e6f6734f8d244102dcc86edfd4e788797710751531060e37ac3` (287 B)
  - `1-result.json`: `bf6734f49ebd2d2fb5c647dd1393215074bb9fed3f4560e8765f6f99f9005ba1` (334 B)
  - `terminal.json`: `6e9baeceb1decdfca60e28abfb9094f89a9ce9662c67c59404441a515857ea8f` (60 B)

### 14.2 历史运行保留证据（原样未动）
- `~/.lumen-exp002r-haiku-preflight/43d830a8fd7d5c798f0045aef450d5ab498fe0554a20c95ae610da866b006f6b/` (`STOPPED`, `USAGE_MISSING_OR_INVALID`, `terminal.json` SHA-256 `16527973...`)
- `~/.lumen-exp002r-haiku-preflight/afc793f8004bc741e97f52b3d1d97e0bd1cd5930d6f479f653b75ec2169da601/` (`STOPPED`, `CONTENT_PROTOCOL_INVALID`, `terminal.json` SHA-256 `636fd34e...`)
- `~/.lumen-exp002r-haiku-preflight/f4b14a0a5fd21305bc46e109727114bbe0ca80148882f174abb50d6eb785a84f/` (`PROTOCOL_PASS`, `terminal.json` SHA-256 `6aa76cd9...`)
- `~/.lumen-exp002r-haiku-stage1/e48a5c9c1c582c076c28ea47a9c9575a03eda1c85456ec124fb5198ae09cfc59/` (`STOPPED`, `CGO_ENABLED=0`, `terminal.json` SHA-256 `c58f191c...`)
- `~/.lumen-exp002r-haiku-stage1/6e9398ade2e84579a737275204b9b565f32c8e5986222af31f20117f9a8bcb00/` (`STOPPED`, `HAIKU_HTTP_BILLING_UNCONFIRMED`, `terminal.json` SHA-256 `12a51206...`)

### 14.3 独立定向复验记录
- Haiku Delta (`22daf566` / `2f20ab7e`): GPT-6.2 Sol (`a1ce42b1-bcfe-4b99-afa2-32b3a2be1090`) → `PASS_WITH_NON_BLOCKING`
- DeepSeek Delta (`5cb9c2f4` / `c377d8d8`): GPT-6.2 Sol (`9f225af5-b337-4300-9acf-10e152457c20`) → `PASS`

---

## 15. 尚未完成的工作

1. **真实模型 20 题 Stage 1 三臂配对实验数据尚未取得**（Haiku 产生 0 有效分叉；DeepSeek 停在 Preflight 第 1 笔 `NON_JSON_RESPONSE`）。
2. **供应商真实账单对账未完成**：历史 5 次运行（`$0.414196` 本地预留）与本轮 2 次运行（Haiku 51 笔 `$0.189273` 最坏预留 + DeepSeek 1 笔 `$0.10` 预留）均处于 `UNKNOWN_PENDING_RECONCILIATION` / `UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`，需事后核对 Sub2API / 上游实际扣费。
3. **既有冻结与阻塞项保持原状态**：`StatisticalClaimAllowed=false`、`ID-10=PRODUCTION_BLOCKER_OPEN`、`COG-EXPERIENCE-STEP-DEADLOCK=OPEN`、NEVI 未验证、Beta-UCB 未冻结、Stage 2 独立准入未开始、生产集成 `BLOCKED`。

---

## 16. 下一阶段最小建议（仅限解除当前两个实测协议阻塞，不扩大范围）

1. **给代理增加“无正文枚举诊断码”（最高性价比，~15 行代码）**：
   - 在 `stage1_haiku.go` 的 `errHaikuContent` 分支及 `deepseek_live.go` 的 `NON_JSON_RESPONSE` 分支记录**固定枚举/安全短标签**（例如 `haiku_text_after_tool_use` / `haiku_tool_arg_schema` / `haiku_block_extra_key`；以及响应 `Content-Type` 的安全媒体类型如 `text/event-stream`、`text/plain`、`missing`），**严禁记录任何正文或字段值**。如此下一轮只需 1 笔请求即可 100% 锁定根因，不再盲猜。
2. **明确选择单一路径解除阻塞（Owner 决策二选一）**：
   - **选项 A（最快打通 Haiku）**：先确认 Sub2API `combo/claude-haiku-5-5` 触发 `errHaikuContent` 的精确子码（极可能为 `tool_use` 后带说明 `text` 块或 Anthropic `tool_use` 块扩展字段如 `caller`），做最小安全兼容，并顺手在静态 `system + 6 tools` 末尾增加第一处 `ephemeral` 缓存断点（可立即消除 20 题冷启动 44,957 cache_write 浪费）。
   - **选项 B（打通 DeepSeek 路由）**：先核实 `ai.edynasty.asia/v1/chat/completions` 对 `combo/deepseek-v4.1-flash` 发送 `"stream": false` 时为何返回非 `application/json`（若是网关强制 SSE，需决定是由网关放开非流式 JSON，还是为 Stage 1 批准受控 SSE 聚合器）。
3. **观察 `forkless_task` 比例**：Haiku 成功跑通 prefork 的 5 题（`S1-04`, `S1-09`, `S1-10`, `S1-12`, `S1-17`）全部在未触发失败分叉前结束（0/5 分叉），说明当前强模型直接一次通过部分简单题的概率较高；待协议通道打通后，首次完整 20 题试点应重点观测实际 `totalEligibleForks` 数量以评估 Stage 2 任务难度校准需求。
