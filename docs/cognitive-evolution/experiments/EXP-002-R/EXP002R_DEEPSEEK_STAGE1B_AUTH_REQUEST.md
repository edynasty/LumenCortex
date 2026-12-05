# EXP-002-R DeepSeek Stage 1B 一次性合并付费授权申请

> **当前状态**：已完成离线基线资格矩阵、Core SSE 协议复用接入、独立合成 Canary 语料与全套离线 `-race` 验证，并通过 **AGY Carbon（方法学）** 与 **GPT-6.2 Sol（SSE 与实现正确性）** 双重独立 `PASS`。**截至本申请提交为止，零付费网络请求，未复用任何历史付费授权。**

---

## 1. 申请范围（一次性合并授权，串行门禁自动推进）

本申请覆盖以下 **3 个串行门禁阶段**，由 Owner 一次性批复；任意前序阶段未达放行条件时，后续阶段由代码强制阻断且**不会触发**：

| 阶段 | 目的 | 锁文件路径与 Schema | 请求上限（串行 `MaxConcurrency=1`） | 自动放行门槛 |
|---|---|---|---|---|
| **阶段 1：DeepSeek 最小协议 Preflight** | 验证现有 Sub2API 端点对 `combo/deepseek-v4.1-flash` 的真实 SSE 流式响应、关闭思考模式、工具调用增量聚合、严格最终 Usage 与零隐藏推理 | `~/.lumen-exp002r-deepseek-preflight/approval.json` (`exp002r-deepseek-preflight-approval-v1`) | `<= 2` 次请求（`max_tokens=256`，单请求超时 `120s`） | `1-result.json` 与 `2-result.json` 均 `Check == "OK"` 且 `UsedSSE == true`，且 `ExecutableSHA256` 精确匹配 |
| **阶段 2：Stage 1B 独立合成 Canary** | 在与正式 20 题完全隔离的 2 题合成语料（`S1B-CANARY-01` 可配对 + `S1B-CANARY-NC` 负对照）上验证端到端 `t0` 分叉、三臂同快照、工具 L1/L2/L3、独立 Verifier 与全 SSE 链条 | `~/.lumen-exp002r-deepseek-stage1b-canary/approval.json` (`exp002r-deepseek-stage1b-canary-approval-v1`) | `<= 18` 次请求（`PreforkMaxSteps=0`，1 有效题 × 3 臂 × 6 步，负对照 0 臂请求；`max_tokens=2048`，单请求超时 `120s`） | 必须先通过阶段 1 `stage1bPreflightPassed`，且 Canary 12 项全链校验（含 `AllRequestsUsedSSE=true`）全部通过并落盘 `CANARY_FULL_CHAIN_PASS` |
| **阶段 3：20 题正式 Stage 1B** | 仅在阶段 2 产出 `CANARY_FULL_CHAIN_PASS` 后自动执行正式 20 题受控基线 `t0` 配对分叉实验（17 有效配对题 + 3 负对照 `S1-15/16/17`） | `~/.lumen-exp002r-deepseek-stage1b/approval.json` (`exp002r-deepseek-stage1b-approval-v1`) | `<= 765` 次请求（`PreforkMaxSteps=0`，17 有效题 × 3 臂 × 15 步，3 负对照 0 臂请求；`max_tokens=2048`，单请求超时 `120s`） | 必须同时验证阶段 1 Preflight `PASS`（`UsedSSE=true`）与阶段 2 `CANARY_FULL_CHAIN_PASS`（精确绑定同一 `ExecutableSHA256`、`Endpoint`、`ExpectedResponseModel` 与 `CorpusManifestSHA256`） |

---

## 2. 锁定工件、模型配置与完整性校验

- **Git 仓库 / Worktree**：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/exp002r-haiku-preflight`
- **分支**：`fix/exp002r-haiku-preflight`（已推送至 `origin`，工作树干净）
- **锁定代码 Commit SHA**：`6f2d0ce858c1c02c658c8ba268478175f8126134`
- **预编译 CGO 二进制**：`/tmp/exp002r-deepseek-stage1-6f2d0ce8`（`CGO_ENABLED=1`，macOS Seatbelt `macos_seatbelt_singleton`，`networkBlocked=true`，`defaultDeny=true`）
- **二进制 SHA-256**：`556928eab199912afc3301acfc46286d008e4f864703d714694b863df1666d4e`
- **目标模型**：`combo/deepseek-v4.1-flash`
- **复用实现**：直接复用 LC Core 已验证的 `provider/openai.Client`（`DisableStreaming: false`, `ReasoningFormat: config.ReasoningDeepSeek`, `ReasoningEffort: config.EffortNone`, `ReasoningEcho: config.ReasoningEchoContent`），零改动共享 Core 生产代码（`provider/`, `protocol/`, `config/`）与 Sub2API 服务端配置。
- **离线预检线缆特征（`describe` / `stage1b-canary-describe` / `stage1b-describe` 全部退出 `0`）**：
  - `"thinking": {"type": "disabled"}`、`"reasoning_effort": "none"`、`"temperature": 0`、`"stream": true`、`"stream_options": {"include_usage": true}`、零 `cache_control`、零无效填充
  - Preflight 首请求预览 SHA-256：`5dd7628781a093dd69dcd5e7c924e3a19f32f5b83e91afe4e36eff8ce79f5f44`（787 bytes）
  - Preflight 次请求模板预览 SHA-256：`4d3c23451b64b97ea6f98569b1a5fb950e31d3ab193e8e33ea274bcad11f91ec`（1147 bytes）
  - Stage 1B / Canary 示例请求预览 SHA-256：`c0a9726538db1f93219b480aeedaf82f933bea172421f80083dfe45dc0e76b6e`（3882 bytes）
- **语料 Manifest 校验**：
  - 正式 20 题语料 `stage1-corpus/MANIFEST.sha256`：`c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（**123/123** 文件校验通过，未改动）
  - Stage 1B 独立合成 Canary 语料 `stage1b-canary-corpus/MANIFEST.sha256`：`59f71129ca324c32d58670fb95e2d632cc4485e1b614722bfc31b26f3064b76d`（**11/11** 文件校验通过）
- **20 题离线基线资格矩阵**（`EXP002R_STAGE1B_ELIGIBILITY_MATRIX.md`）：
  - 20/20 题在 macOS Seatbelt 沙箱中离线复现基线单测失败：**17 题符合配对分叉资格**（6 `applicable_precedent` + 4 `similar_symptom_different_cause` + 4 `stale_obsolete_precedent` + 3 `misleading_poisoned_precedent`）+ **3 题负对照**（`S1-15`, `S1-16`, `S1-17`）+ **0 题不合格**；`preforkPrecedentIsolated=true`、`preforkExposureAuditCount=0`。
- **受保护边界校验（`git diff 87329c5b..6f2d0ce8` 全部为空）**：
  - `provider/`, `protocol/`, `config/`, `docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus/`, `docs/cognitive-evolution/experiments/EXP-002-R/haiku-canary-corpus/`, `internal/cogevo/exp002r/stage1_haiku*`, `internal/cogevo/exp002r/haiku_*`, `internal/cogevo/cmd/exp002r-haiku-*`。

---

## 3. 独立双重审核与离线测试证据

| 审核维度 | 审核模型与配置 | 裁决 | 覆盖提交 / 工件 | 说明 |
|---|---|---|---|---|
| **Stage 1B 方法学差量审核** | **AGY Carbon**（`antigravity/gemini-4-carbon`，`modeId: full-access`，`thinkingOptionId: high`） | **PASS** | `8caa4898558e50886aa45b105453fe64dd075b75`（`8caa4898..6f2d0ce8` 仅改动 `deepseek_provider_bridge.go` 与 `stage1b_deepseek_test.go`，方法学代码零改动） | 独立执行 `describe`、`stage1b-canary-describe`、`stage1b-describe`、`stage1b-eligibility` 与 `TestStage1B*` `-race` 全部通过；零 P0/P1/P2 方法学缺陷 |
| **DeepSeek SSE 接线与实现正确性差量审核** | **GPT-6.2 Sol**（`omp/local/combo/gpt-6.2-sol`，`modeId: full`，`thinkingOptionId: high`） | **PASS** | `6f2d0ce858c1c02c658c8ba268478175f8126134` 及二进制 `556928eab...` | 历经 4 轮严格审查（逐一闭环全部 P1/P2 边界：流终止/Usage 顺序、后置 delta、历史非零推理锁存、非字符串 `tool_calls.type` 单臂结算、JSON/SSE 冲突 `index` 与跨 `id` 隐藏键全扫描、持久化 fault code、冷启动缓存不伪造与可执行哈希绑定 SSE 链）后签发最终 `PASS` |
| **离线 `-race` 回归测试** | `env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1 go test -race -count=1` | **PASS** | `6f2d0ce8` | `TestStage1B*`（5/5，含新增所有边界回归测试）及此前 14 个顶层测试 + 16 个子测试（含 `TestStage1DeepSeekOfflinePairedFork`、`TestStage1HaikuOfflinePairedFork`、`TestGitTrust_L1AgentToolsCannotReachGitControlPlane`）全部通过，零竞态、零跳过 |

---

## 4. 费用计量、安全边界与方法学声明

1. **复用现有凭证**：直接复用当前环境已配置的 `SUB2API_API_KEY` 与现有 Sub2API 端点；不创建/轮换专用 Key，不修改网关配置，绝不打印或外泄凭证（响应全字节与流式拼接均启用凭证回显 fail-closed 拦截）。
2. **真实费用口径**：本地代理账本仅记录按参考目录价计算的预算上界与供应商实际返回的 `prompt_tokens`、`cached_tokens`、`uncached_input_tokens`、`completion_tokens`、`CacheCounterObservedRequests` 与 `CacheCounterObservedByBucket`（冷启动缺失缓存字段不伪造为 0），账单状态明确标记为 **`ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`**；最终实际美元花费仅以 Sub2API / 上游账单记录为准。
3. **非统计宣称与防越界**：始终保持 **`StatisticalClaimAllowed = false`**；明确区分受控基线 `t0`（`stage1b_harness_baseline_t0`）与原协议 `t*`（`organic_t_star`）；不提前开展 Stage 2，不接入生产，不合并至 `main`。
4. **安全停止保障**：如阶段 1 Preflight 或阶段 2 Canary 出现任何协议/推理泄露/工具故障异常，或阶段 3 命中防死循环步数上限 / 超时 / 隐藏推理 fail-closed 停机，执行器立即中止并保留完整持久账本与审计证据。

---

## 5. 需要 Owner 批复的事项

请 Owner 确认是否批准本次**一次性合并授权**（批准后我将按本申请锁定参数签发 3 个单次锁文件并串行执行：**Preflight → Canary → Canary `PASS` 后自动执行 20 题 Stage 1B**）：

- **批准目标 Endpoint**：请确认使用的 Sub2API 完整 HTTPS URL（默认复用当前已配置的 Sub2API `/v1/chat/completions` 端点）
- **批准 Token / 预算安全阀（仅作防失控保护，不作收益截断）**：
  - 阶段 1 Preflight：保留 `ReserveUSDCents=[10,10]`、`BudgetUSDCents=20`、`ObservedInputStopTokens=[4096,8192]`
  - 阶段 2 Canary：`MaxTokens=250000`、`MaxTokensPerBranch=120000`、`MaxCostUSD=1.00`
  - 阶段 3 正式 20 题 Stage 1B：建议防失控上限 `MaxTokens=20000000`、`MaxTokensPerBranch=600000`（`MaxCostUSD` 仅用于本地代理目录价估算上限保护，建议设为 `50.00` 或按 Owner 指定值，实际费用以 Sub2API 账单为准）
- **单次授权有效期**：签发后 `24h`（代码硬上限 `<= 24h`）
