# EXP-002-R DeepSeek Stage 1B（Path B Thinking-Enabled）三阶段合并付费授权申请

> **当前状态**：已按 Owner 路径 B 决策完成 Usage 兼容性整合、保守 Extra 预算计量、安全错误诊断、`ROUTE_IDENTITY_UNVERIFIED` 与探索性试点边界加固；通过完整 `./internal/cogevo/exp002r` 离线 `-race` 测试矩阵，并在同一最终代码 Commit（`1f4f44b411479764e2711c52f8cb9e073e36082e`）与 `CGO_ENABLED=1` 二进制（SHA-256 `660645ab89b0a76be26564535df487c13e0f87ec4697d78fa6bfa07164671138`）上获得 **GPT-6.2 Sol** 与 **AGY Carbon** 的双重独立只读 `PASS`。**在获得 Owner 本次合并授权批复前，零付费网络调用；绝不复用已消耗历史授权 `owner-ds-stage1b-preflight-20261205-01` 或 `owner-ds-stage1b-thinking-preflight-20261205-01`。**

---

## 1. 合并授权总览（Preflight → Canary → Stage 1B 顺序自动门禁推进）

本申请一次涵盖三个顺序阶段；获得 Owner 批复后将按顺序自动执行，**每个阶段均受独立单次授权锁文件与硬门禁约束，任一门禁失败立即停机并汇报诊断，绝不越级推进，也不在中途拆分二次审批**：

| 阶段 | 新建单次未使用授权 ID | 锁文件路径与 Schema | 请求上限 | 本地费用预留阀值 | Token 上限（总 / 单臂） | 单次最大输出 / Extra 预留 | 串联前置门禁 |
|---|---|---|---|---|---|---|---|
| **1. Preflight** | `owner-ds-stage1b-thinking-preflight-20261205-02` | `~/.lumen-exp002r-deepseek-preflight/approval.json`<br>`exp002r-deepseek-preflight-approval-v1` | `<= 2`（串行） | `$0.20`（`budget_usd_cents: 20`，`reserve_usd_cents: [10, 10]`） | `observed_input_stop_tokens: [4096, 16384]` | `max_tokens: 1024`<br>`Extra <= 16,384` | 无（发包前静态+动态 Echo 预留校验） |
| **2. Canary（2 题合成）** | `owner-ds-stage1b-thinking-canary-20261205-01` | `~/.lumen-exp002r-deepseek-stage1b-canary/approval.json`<br>`exp002r-deepseek-stage1b-canary-approval-v1` | `<= 18`（串行） | `$1.00` | `250,000` / `80,000` | `max_tokens: 8192`<br>`ThinkingReserveTokens: 16,384` | Preflight `PROTOCOL_PASS` + 双步 `UsedSSE=true` + Core Echo 等字节闭环 + 相同二进制 SHA-256 |
| **3. Stage 1B（20 题正式试点）** | `owner-ds-stage1b-thinking-20261205-01` | `~/.lumen-exp002r-deepseek-stage1b/approval.json`<br>`exp002r-deepseek-stage1b-approval-v1` | `<= 765`（串行，17 题 × 3 臂 × 15 步 + 3 负控 0 请求） | `$15.00` | `20,000,000` / `600,000` | `max_tokens: 8192`<br>`ThinkingReserveTokens: 16,384` | Preflight 通过 **且** Canary `CANARY_FULL_CHAIN_PASS`（11/11 链路校验通过 + 账本重放通过） + 相同二进制 SHA-256 |

- **全局硬约束（三阶段完全一致）**：
  - 串行执行 `MaxConcurrency = 1`，单请求超时 `120s`；
  - 禁止重试（`MaxRecoveryRetries = 0`、`RecoveryReserveRequests = 0`）、禁止 fallback、禁止自动切换模型、禁止修改 Sub2API 服务端或渠道/Key 配置；
  - 本地最坏情景估算费率：`worst_case_input_usd_per_1m = 0.56`，`worst_case_output_usd_per_1m = 0.84`（`unattributed_extra_tokens` 按较高输出单价 `0.84/1M` 保守计费）；
  - 三份锁文件授权有效期均为签发后 `24h`（代码硬上限 `<= 24h`）；
  - 实际美元支出以 Sub2API 供应商账单为准（本地回执与报告固定标注 `UNKNOWN_PENDING_RECONCILIATION` / `UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`）；
  - 历史已消耗 Preflight 日志目录（`8ce1bafc...`、`2b8d5eeb...`、`361e28c0...`）保持原样只读不动。

---

## 2. 锁定工件、Endpoint、模型与语料哈希

| 绑定项 | 锁定值 |
|---|---|
| **Worktree / 分支** | `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/exp002r-haiku-preflight`（`fix/exp002r-haiku-preflight`，已推送至 `origin`） |
| **锁定代码 Commit SHA** | `1f4f44b411479764e2711c52f8cb9e073e36082e`（后续仅追加本授权文档，不改动任何 Go 代码，二进制 SHA-256 严格不变） |
| **最终 `CGO_ENABLED=1` 二进制** | `/tmp/exp002r-deepseek-stage1-1f4f44b4`（macOS Seatbelt `macos_seatbelt_singleton`，`networkBlocked=true`，`defaultDeny=true`） |
| **二进制 SHA-256** | `660645ab89b0a76be26564535df487c13e0f87ec4697d78fa6bfa07164671138`（`shasum -a 256`、`describe`、`stage1b-canary-describe`、`stage1b-describe` 四方一致） |
| **Endpoint 与 Key 策略** | `https://ai.edynasty.asia/v1/chat/completions`，直接复用现有 `SUB2API_API_KEY`（绝不打印、落盘或修改 Key/配额） |
| **模型与 Wire 参数** | `model: "combo/deepseek-v4.1-flash"`、`thinking: {"type":"enabled"}`、`reasoning_effort: "high"`、省略 `temperature`（`provider_default_omitted`）、`stream: true`、`stream_options: {"include_usage": true}` |
| **Preflight 公开预览 SHA-256** | Req 1：`ddeed514498b71030b847186fbfeeb4bf7f7269c8c5b65cc43d5def248b855ca`（`771` bytes）；Req 2 模板：`99e81849223e1ce5924a13207d08bda8defc76c553fc7200b4f6730dee120d3c`（`1131` bytes） |
| **Canary 语料 Manifest SHA-256** | `59f71129ca324c32d58670fb95e2d632cc4485e1b614722bfc31b26f3064b76d`（`11/11` 文件验证通过，隔离于正式语料） |
| **Stage 1B 语料 Manifest SHA-256** | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（`123/123` 文件验证通过；20 题 = 17 eligible + 3 negative controls `S1-15/16/17`） |
| **受保护路径零变更验证** | `git diff 5e5d4ee5..1f4f44b4` 对 `provider/`、`protocol/`、`config/`、`stage1-corpus/`、`stage1b-canary-corpus/`、`stage1_haiku*`、`haiku_*`、`cmd/exp002r-haiku-*` 差量为 **0** |

---

## 3. Path B Usage 兼容性、Echo 安全与实验结论边界

1. **辅助字段 `usage.cost`（§3.1）**：
   - 仅放行 `null` 或经精确有理数校验（`math/big.Rat`，长度 `<= 64`、指数范围 `[-64, 12]`，无 IEEE-754 浮点舍入绕过）的非负 JSON 数字 `[0, 10000]`；
   - 仅记录布尔标记 `aux_cost_field_observed` 与 `usage_anomaly_flags: ["aux_cost_field_present"]`，绝不采信为真实美元账单、不假设币种或计费单位、不允许任意对象/文本落盘；所有其他未知 `usage` 字段继续 fail-closed 拒收（`unknown_usage_key`）。
2. **Token 加总差异与保守预算计量（§3.2 & §3.3）**：
   - 完整保留 `wire_prompt_tokens`、`wire_completion_tokens`、`wire_total_tokens`、`computed_total_tokens`、`unattributed_extra_tokens`、`reasoning_tokens`、`usage_anomaly_flags`；
   - 当 `wire_total_tokens > prompt + completion` 时，记录 `unattributed_extra_tokens = wire_total - (prompt + completion)` 与 `wire_total_exceeds_sum`，**绝不自动归因为 `reasoning_tokens`**；代理层与报告层按保守上限 `max(wire_total, computed_total)` 计量，通过 `ThinkingReserveTokens = 16,384` 与 `ProviderUsage.Extra` 按较高输出费率（`OutputPicosPerToken` / `0.84/1M`）预留与结算；
   - 保持严格 fail-closed：`wire_total_tokens < prompt + completion`（`total_tokens_less_than_sum`）、负数/非整数/溢出、`reasoning_tokens > completion_tokens`、`cached_tokens > prompt_tokens`、多段冲突/回退 SSE `usage`（`conflicting_sse_usage_events` / `earlier_sse_usage_invalid`，强制清空受信任 `ProviderUsage`）、或 `Extra > 16,384` 超出预留上限均立即停机；
   - 缺失 `reasoning_tokens` 或缓存计数时保持缺席/`UNKNOWN`（`ReasoningCounterObserved=false`、`CacheCounterObserved=false`），绝不伪造为 `0`；
   - 只要任一账本条目存在 `Extra > 0`、`WireTotalExceedsSum`、未确认请求（`unconfirmed > 0`）、`UncertainLockedTokens > 0`、`observedOverrunTokens > 0` 或代理停机，报告强制设置 `ExactTokenSavingsClaimAllowed = false`。
3. **Core Echo 8 项不变量与错误态安全诊断（§4）**：
   - 保持全部 8 项已通过评审的 Echo 安全不变量（仅当前运行/单臂 RAM、同 Provider 对齐回传、禁止序列化、零落盘、零跨臂共享、零进入 Cognitive、零跨运行/Snapshot 恢复、请求/单臂/Stop/任意内部 halt 互斥封存与物理清零 `out.Echo` 与 `coreResp.Echo`）；
   - 即使触发 Usage 或协议错误，仍安全记录非敏感诊断元数据（`echo_observed`、`echo_bytes`、`echo_sent_bytes`、`tool_call_count`、`wire_total_tokens`、`response_media`、`x-request-id` / `x-client-request-id`、`route_identity_status`），绝不落盘任何隐藏推理文本或原始响应。
4. **路由身份与探索性试点边界（§5）**：
   - 显式标注 `RouteIdentityStatus = "ROUTE_IDENTITY_UNVERIFIED"`（绝不伪造或猜测渠道信息）；
   - 保持基于固定种子 `deepseekStage1BSeed = 20261205` 的预先冻结三臂随机化顺序（`PermuteArms`），不中途挑选样本或渠道；
   - 显式维持 `StatisticalClaimAllowed = false` 与 `ExploratoryScopeNote = "exploratory_engineering_pilot_under_combo_routing_non_statistical"`；不进入 Stage 2，不接入生产，不合并至 `main`。

---

## 4. 独立双重评审与离线 `-race` 验证记录

| 审核 / 验证项 | 执行方 / 配置 | 裁决 | 绑定 Commit / 二进制 | 要点 |
|---|---|---|---|---|
| **工程 / Path B / Echo / 计量增量评审** | **GPT-6.2 Sol**（`omp/local/combo/gpt-6.2-sol`，`modeId: full`，`thinkingOptionId: high`） | **PASS** | `1f4f44b411479764e2711c52f8cb9e073e36082e` / `660645ab...` | 历经 3 轮严格只读差量审核（`c9db3378` → `9fe03441` → `1f4f44b4`），逐一闭环全部 5 项增量发现（冲突/回退 SSE `usage` 阻断与零信任 Usage、Preflight 发包前静态+动态 Echo 预留校验、overrun 与 unconfirmed 停机下禁用 `ExactTokenSavingsClaimAllowed`、`math/big.Rat` 精确十进制 `cost` 上界校验）后签发最终 `PASS` |
| **方法论与计量边界增量评审** | **AGY Carbon**（`antigravity/gemini-4-carbon`，`modeId: full-access`，`thinkingOptionId: high`） | **PASS** | `1f4f44b411479764e2711c52f8cb9e073e36082e` / `660645ab...` | 三轮连续只读确认 `c9db3378` → `9fe03441` → `1f4f44b4` 全部 `PASS`（零 P0/P1/P2）；确认 Path B 计量语义诚实无归因篡改、`ExactTokenSavingsClaimAllowed` 覆盖 overrun/unconfirmed、`ROUTE_IDENTITY_UNVERIFIED` 与 `StatisticalClaimAllowed=false` 保护探索性试点结论边界、受保护路径差量为 0 |
| **离线 `-race` 测试矩阵** | `env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1 go test -race -count=1` | **PASS** | `c9db3378` 全量 `./internal/cogevo/exp002r`（`475.5s`）+ `1f4f44b4` Path B 专项 9/9 子测试 | 全量包级 `-race` 与全部新增 Path B / Sol 回归子测试全部通过，零竞态、零跳过 |

---

## 5. 需要 Owner 一次性批复的事项

请 Owner 确认是否批准本次 **EXP-002-R DeepSeek Stage 1B（Path B）三阶段合并付费授权**：

1. **批准顺序签发并执行以下三个单次授权（绑定最终二进制 SHA-256 `660645ab89b0a76be26564535df487c13e0f87ec4697d78fa6bfa07164671138`、Endpoint `https://ai.edynasty.asia/v1/chat/completions` 与模型 `combo/deepseek-v4.1-flash`）**：
   - Preflight：`owner-ds-stage1b-thinking-preflight-20261205-02`（`<= 2` 请求，`$0.20` 本地预留）
   - Canary：`owner-ds-stage1b-thinking-canary-20261205-01`（`<= 18` 请求，`$1.00` 本地预留，`250,000` / `80,000` tokens）
   - Stage 1B：`owner-ds-stage1b-thinking-20261205-01`（`<= 765` 请求，`$15.00` 本地预留，`20,000,000` / `600,000` tokens）
2. **批准自动门禁推进**：Preflight 实测通过后自动进入 Canary；Canary 11/11 全链路通过后自动进入 20 题 Stage 1B；任一阶段未通过或触发安全/预算停机则立即停止并回报完整诊断，不重试、不 fallback、不切模型；
3. **确认计量与结论边界**：知悉实际支出以 Sub2API 上游账单为准，且本次 Stage 1B 属于 combo 路由下的工程探索性试点（`ROUTE_IDENTITY_UNVERIFIED`、`StatisticalClaimAllowed=false`、存在 `unattributed_extra_tokens` 时禁用精确省 token 宣称）。
