# EXP-002-R DeepSeek Stage 1B（Thinking-Enabled）单次 Preflight 付费授权申请

> **当前状态**：已完成 Owner 架构决策（Thinking-Enabled Cognitive Experiment）全部代码实现、离线 `-race` 全量与专项回归验证，并通过 **GPT-6.2 Sol（工程 / Echo / SSE / 计量）** 与 **AGY Carbon（方法论与实验边界）** 在同一最终 Commit 与二进制 SHA-256 上的双重独立只读 `PASS`。**本申请仅覆盖单次 DeepSeek Preflight（最多 2 次串行请求），不包含 Canary 与正式 Stage 1B；在获得 Owner 新批复前，零付费网络调用，绝不复用已消耗的历史授权 `owner-ds-stage1b-preflight-20261205-01`。**

---

## 1. 申请范围（仅单次 Preflight，不含 Canary / Stage 1B）

| 项目 | 锁定参数 |
|---|---|
| **授权阶段** | **仅 DeepSeek Thinking-Enabled 最小协议 Preflight（`<= 2` 次串行请求）** |
| **新建单次授权 ID** | `owner-ds-stage1b-thinking-preflight-20261205-01`（历史已消耗授权 `owner-ds-stage1b-preflight-20261205-01` 及其日志目录 `8ce1bafc...` 保持只读不动） |
| **锁文件路径与 Schema** | `~/.lumen-exp002r-deepseek-preflight/approval.json`（`exp002r-deepseek-preflight-approval-v1`） |
| **目标模型** | `combo/deepseek-v4.1-flash` |
| **目标 Endpoint** | `https://ai.edynasty.asia/v1/chat/completions`（直接复用当前 OMP 已配置的 Sub2API 端点与环境变量 `SUB2API_API_KEY`，不新建/轮换 Key，不修改渠道或网关配置） |
| **请求上限与并发** | 最多 **2** 次串行请求（`MaxConcurrency=1`），禁止重试、禁止 fallback、禁止自动切换模型，单请求超时 `120s` |
| **本地预算安全阀** | `budget_usd_cents: 20`（`$0.20` 本地预留），`reserve_usd_cents: [10, 10]`，`observed_input_stop_tokens: [4096, 16384]`（放宽 Req 2 上界以容纳 Core Echo 回传）；实际费用以 Sub2API 账单为准 |
| **授权有效期** | 签发后 `24h`（代码硬上限 `<= 24h`） |
| **后续推进约束** | 本次仅执行 Preflight 并回报观测结果（含 `reasoning_tokens`、Echo 字节数、`UsedSSE` 与零落盘校验）；Canary 与 Stage 1B 需在 Preflight 通过后由 Owner 另行决定 |

---

## 2. 锁定工件、冻结 Wire Payload 与 Core Echo 边界

- **Worktree / 分支**：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/exp002r-haiku-preflight`，分支 `fix/exp002r-haiku-preflight`（已推送至 `origin`）
- **锁定代码 Commit SHA**：`e5fa68b29b5fb31269555b259a1a19d8549f5d6e`
- **最终 `CGO_ENABLED=1` 二进制**：`/tmp/exp002r-deepseek-stage1-e5fa68b2`（macOS Seatbelt `macos_seatbelt_singleton`，`networkBlocked=true`，`defaultDeny=true`）
- **二进制 SHA-256**：`77c9418c3cf5099901be592a1489e8b903ba1895b476b82eab6d5fd426c83e0a`
- **复用 LC Core 机制（零修改共享 Core 包）**：直接复用 Core `provider/openai.Client`、`protocol.Echo`、`config.ReasoningEchoContent`、`protocol.ProviderRequest.Echo` 与 `protocol.ProviderResponse.Echo`；受保护路径 `provider/`、`protocol/`、`config/`、`stage1-corpus/`、`stage1b-canary-corpus/`、`stage1_haiku*`、`haiku_*` 对基线 `5e5d4ee5` 差量为 **0**。
- **冻结思考模式 Wire 配置（离线 `describe` 已验证）**：
  - `"model": "combo/deepseek-v4.1-flash"`
  - `"thinking": {"type": "enabled"}`
  - `"reasoning_effort": "high"`（当前 OMP 对 DeepSeek 无显式覆盖，按 Owner 决策采用 DeepSeek 官方默认 `high`）
  - 省略 `"temperature"` 字段（`temperatureMode: "provider_default_omitted"`）
  - `"stream": true`、`"stream_options": {"include_usage": true}`
  - `"max_tokens": 1024`（Preflight；Stage 1B / Canary 为 `8192`）
  - **Preflight 首请求公开预览 SHA-256**：`ddeed514498b71030b847186fbfeeb4bf7f7269c8c5b65cc43d5def248b855ca`（`771` bytes）
  - **Preflight 次请求公开模板预览 SHA-256**：`99e81849223e1ce5924a13207d08bda8defc76c553fc7200b4f6730dee120d3c`（`1131` bytes；实际 Req 2 仅在内存中通过 `ProviderRequest.Echo` 对齐回传 Req 1 的 `reasoning_content`，公开 `body_sha256` 永不包含 Echo 原文）
- **Core Echo 8 项不变量与 Preflight 强制闭环门槛（`echo_policy: "in_memory_core_echo_arm_isolated_non_persistent"`）**：
  1. 仅保存在当前运行 / 当前实验臂的内存中（`deepSeekArmEchoStore` 与 Preflight 栈变量 `prevEcho`）；
  2. 仅对齐回传给同一 Provider 的当前轮次后续 `assistant` 工具调用请求；
  3. 禁止序列化（`MarshalJSON` / `MarshalText` fail-closed 返回 `protocol.ErrEchoNotSerializable`），永不写入 SQLite、Transcript、Step、Event、Ledger、Receipt、日志或报告（磁盘仅记录无内容布尔/字节数元数据 `echo_observed` / `echo_bytes` / `echo_sent_bytes`）；
  4. 永不进入 Cognitive 记忆或先例索引；
  5. 严禁跨实验臂共享（三臂按 `stage/taskID/arm` 隔离，臂前臂后与 Phase A 后强制 `ClearArmEcho`）；
  6. 永不跨运行或通过 `ForkSnapshot` 恢复；
  7. 不可被其他 Agent 或审核者从落盘文件读取；
  8. 每次请求返回、单臂结束、代理 `Stop` 或任意内部 halt 时均在互斥锁下封存并物理清零内存字节（`clear(e.Data())` + `CloseAndClear()`）。
  - **Preflight 强门禁**：Req 1 必须观测到非空 Core Echo（否则 fail-closed 返回 `THINKING_ECHO_MISSING` 且阻断 Req 2）；Req 2 必须原样回传精确等字节数 Echo（`rec2.EchoSentBytes == rec1.EchoBytes > 0`），且仅当两步均 `Check == "OK"`、`UsedSSE == true` 与 Echo 闭环验证通过时，未来 `stage1bPreflightPassed` 才放行。

---

## 3. Usage 计量与安全规则

- **Token 计量（零重复计费）**：接受 `0 <= reasoning_tokens <= completion_tokens`（超出或为负 fail-closed 拒收）；`reasoning_tokens` 归属真实 `completion_tokens` 子集并在 Usage / Ledger / `ArmRunResult` / `PairedForkRunReport` 中单独记录，绝不重复叠加进 `completion_tokens` 或 `total_tokens`。
- **缓存与账单透明**：冷启动缺失缓存字段绝不伪造为 0；本地回执固定标注 `actual_cost_status = "UNKNOWN_PENDING_RECONCILIATION"`，真实美元花费仅以 Sub2API 上游账单为准。
- **凭证与隐藏字段防护**：仅在思考开启时的合法 `choices[0].delta.reasoning_content`（SSE）或 `choices[0].message.reasoning_content`（JSON）中放行字符串推理内容；任何越界位置（顶层、`choice`、SSE `message`、tool args、跨 ID 分片）或其他隐藏字段（`thinking`、`chain_of_thought` 等）仍触发全局 `DEEPSEEK_HIDDEN_REASONING_DETECTED` 停机；SSE 原始审计独立拼接 `reasoning_content`、`delta.content` 与 `message.content`（退出即清零）并在 Core 报错分类前扫描凭证回显，防止跨片凭证随 DSML/工具错误降级为单臂结算。
- **实验边界不变**：维持 `StatisticalClaimAllowed = false`、三臂（`silent_control` / `inject_hint` / `placebo_hint`）完全同配置（`thinking=enabled`、`effort=high`、`temperature` 省略、`max_tokens=8192`）、`t0` 受控基线与 20 题资格矩阵不变（17 eligible + 3 negative controls `S1-15/16/17`）、不推进 Stage 2、不接入生产、不合并至 `main`。

---

## 4. 独立双重评审与离线验证证据

| 审核 / 验证项 | 执行方 / 配置 | 裁决 | 绑定 Commit / 二进制 | 要点 |
|---|---|---|---|---|
| **工程 / Echo / SSE / 计量增量评审** | **GPT-6.2 Sol**（`omp/local/combo/gpt-6.2-sol`，`modeId: full`，`thinkingOptionId: high`） | **PASS** | `e5fa68b29b5fb31269555b259a1a19d8549f5d6e` / `77c9418c...` | 历经 3 轮严格只读差量审核，逐一闭环全部 4 项首轮问题（`defer` 闭包清零与 `Stop`/halt 互斥封存、跨 `reasoning_content`/`delta.content` 分片凭证扫描与真实 DSML 闭合序列控制检验、Preflight Echo 强制闭环门槛、旧禁用思考 TLS fixture meter 隔离）后签发最终 `PASS` |
| **方法论与实验边界增量评审** | **AGY Carbon**（`antigravity/gemini-4-carbon`，`modeId: full-access`，`thinkingOptionId: high`） | **PASS** | `e5fa68b29b5fb31269555b259a1a19d8549f5d6e` / `77c9418c...` | 验证三臂同思考配置一致性、Echo 零跨臂/零落盘/零进入 Cognitive 边界、`reasoning_tokens` 无重复计数、受保护路径零变更、CGO Seatbelt 二进制与离线 `describe` / `stage1b-describe` 一致；零 P0/P1/P2 缺陷 |
| **离线 `-race` 测试矩阵** | `env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1 go test -race -count=1` | **PASS** | `43e10de1` 全量 `./internal/cogevo/...` + `e5fa68b2` 全套 DeepSeek/Stage 1B/Sol 回归 | 全量 `./internal/cogevo/...` `-race` 全绿；`TestDeepSeek*`、`TestStage1B*`、`TestStage1DeepSeekOfflinePairedFork`、`TestStage1BDeepSeekSolDeltaRegressions`（7/7 子测试）与 Gate A / Haiku / Meter / Proxy 回归全部通过，零竞态、零跳过 |

---

## 5. 需要 Owner 批复的事项

请 Owner 确认是否批准执行本次 **EXP-002-R DeepSeek Thinking-Enabled 单次 Preflight**（仅 `<= 2` 次串行请求）：

1. 批准使用 `authorization_id = "owner-ds-stage1b-thinking-preflight-20261205-01"` 签发 `~/.lumen-exp002r-deepseek-preflight/approval.json`（绑定最终二进制 SHA-256 `77c9418c3cf5099901be592a1489e8b903ba1895b476b82eab6d5fd426c83e0a`、Endpoint `https://ai.edynasty.asia/v1/chat/completions` 与模型 `combo/deepseek-v4.1-flash`）；
2. 批准参数：`thinking={"type":"enabled"}`、`reasoning_effort="high"`、省略 `temperature`、`max_tokens=1024`、`budget_usd_cents=20`、`reserve_usd_cents=[10,10]`、`observed_input_stop_tokens=[4096,16384]`、有效期 `24h`；
3. 确认本次仅运行 Preflight（最多 2 次请求），完成后即刻停机并汇报实测回执（SSE、Echo 回传字节数、`reasoning_tokens`、缓存字段、零落盘验证），不自动进入 Canary 或 Stage 1B。
