# EXP-002-R DeepSeek Stage 1B（Path B）Canary + 正式 20 题 Stage 1B 合并授权申请

> **前置门禁状态**：`owner-ds-stage1b-thinking-preflight-20261205-03` 已在最终锁定代码 Commit（`64f9f7228a8a0c1a61ed1795448b6daf403a3045`）与 `CGO_ENABLED=1` 二进制（SHA-256 `f87577a9b52ba8acffdadb825ba7ffe732588faab056302f69ca609647719f80`）上完成真实两步 SSE 工具往返实测，获得 **`PROTOCOL_PASS_NO_ECHO`** 裁决（零密钥泄漏、零隐藏推理落盘），并经 **GPT-6.2 Sol** 差量只读复验 **PASS**。**获得 Owner 本次批复前，未发起任何 Canary 或 Stage 1B 付费请求。**

---

## 1. Preflight（`-03`）实测摘要（已通过并锁定）

- **授权 ID**：`owner-ds-stage1b-thinking-preflight-20261205-03`（单次已消费，禁止复用；历史 `-01` / `-02` 保持原样只读不动）
- **日志目录**：`~/.lumen-exp002r-deepseek-preflight/8b710b00e28520cd5fea80c08490cd07b98466e5e646da724580d15fe8302ed8`
- **终态裁决**：`PROTOCOL_PASS_NO_ECHO`（不冒充 Echo 闭环 `PROTOCOL_PASS`；证明当前 `combo/deepseek-v4.1-flash` 路由在无 `delta.reasoning_content` Echo 下可稳定完成 `tool_calls -> tool result -> stop` 公开文本往返）
- **逐笔实测回执**：
  - **Req 1**：`HTTP 200`、`text/event-stream`（`used_sse=true`）、`reported_model=combo/deepseek-v4.1-flash`、`finish_reason=tool_calls`、`tool_call_count=1`（`read_file({"path":"PREFLIGHT.txt"})`）、`usage={prompt:364, completion:79, total:443, cached:256, reasoning:37}`、`echo_observed=false`、`check=OK`
  - **Req 2**：携带完整公开 tool call + Tool Result（未伪造 `reasoning_content`，`echo_sent_bytes=0`），`HTTP 200`、`text/event-stream`（`used_sse=true`）、`reported_model=combo/deepseek-v4.1-flash`、`finish_reason=stop`、`tool_call_count=0`、非空公开最终文本、`usage={prompt:438, completion:4, total:442, cached:256}`、`echo_observed=false`、`check=OK`
- **零泄漏审计**：全部 6 个落盘 JSON 文件 `leaked_key=False`、`leaked_reasoning_content=False`、`stripped_hidden_fields=[]`；`actual_cost_status=UNKNOWN_PENDING_RECONCILIATION`。

---

## 2. 合并授权总览（Canary → 正式 20 题 Stage 1B 顺序门禁推进）

本申请一次涵盖 **Canary（2 题合成）→ Stage 1B（20 题正式探索性试点）** 两个尚未消费的阶段，**全部重新绑定至本次新二进制 SHA-256 与 `-03` Preflight ID**；Canary 达到 `CANARY_FULL_CHAIN_PASS`（11/11 全链路 + 账本重放通过）后自动推进至 Stage 1B，任一阶段门禁或预算停机立即停止，不重试、不 fallback、不切模型：

| 阶段 | 单次授权 ID（均未消费） | 锁文件路径与 Schema | 前置门禁绑定 | 请求上限 | 本地费用预留上限 | Token 上限（总 / 单臂） | 单次最大输出 / Extra 预留 |
|---|---|---|---|---|---|---|---|
| **Stage 2：Canary（2 题合成）** | `owner-ds-stage1b-thinking-canary-20261205-01` | `~/.lumen-exp002r-deepseek-stage1b-canary/approval.json`<br>`exp002r-deepseek-stage1b-canary-approval-v1` | `preflight_authorization_id: owner-ds-stage1b-thinking-preflight-20261205-03`（`PROTOCOL_PASS_NO_ECHO`） | `<= 18`（串行） | `$1.00` | `250,000` / `80,000` | `max_tokens: 8192`<br>`ThinkingReserveTokens: 16,384` |
| **Stage 3：Stage 1B（20 题试点）** | `owner-ds-stage1b-thinking-20261205-01` | `~/.lumen-exp002r-deepseek-stage1b/approval.json`<br>`exp002r-deepseek-stage1b-approval-v1` | Preflight `-03` **且** Canary `-01` 达成 `CANARY_FULL_CHAIN_PASS` | `<= 765`（串行，17 eligible × 3 臂 × 15 步 + 3 负控 0 请求） | `$15.00` | `20,000,000` / `600,000` | `max_tokens: 8192`<br>`ThinkingReserveTokens: 16,384` |

- **合计新申请上限**：最多 `783` 次串行请求，本地费用预留上限 `$16.00`（`MaxConcurrency = 1`，单请求超时 `120s`，`MaxRecoveryRetries = 0`，`RecoveryReserveRequests = 0`，本地最坏估算费率 `0.56 / 0.84` USD/1M，实际美元账单以供应商为准，固定标注 `UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`）。

---

## 3. 新锁定工件、Endpoint、模型与语料哈希

| 绑定项 | 新锁定值 |
|---|---|
| **Worktree / 分支** | `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/exp002r-haiku-preflight`（`fix/exp002r-haiku-preflight`，已推送至 `origin`） |
| **锁定代码 Commit SHA** | `64f9f7228a8a0c1a61ed1795448b6daf403a3045`（经 **GPT-6.2 Sol** 差量只读复验 **PASS**；受保护路径差量为 0） |
| **新 `CGO_ENABLED=1` 二进制** | `/tmp/exp002r-deepseek-stage1-64f9f722`（`macos_seatbelt_singleton`，`networkBlocked=true`，`defaultDeny=true`） |
| **新二进制 SHA-256** | `f87577a9b52ba8acffdadb825ba7ffe732588faab056302f69ca609647719f80`（`shasum -a 256`、`stage1b-canary-describe`、`stage1b-describe` 三方一致） |
| **Endpoint 与 Key** | `https://ai.edynasty.asia/v1/chat/completions`，复用现有 `SUB2API_API_KEY`（绝不打印、落盘或修改） |
| **模型与 Wire 参数** | `model: "combo/deepseek-v4.1-flash"`、`thinking: {"type":"enabled"}`、`reasoning_effort: "high"`、省略 `temperature`（`provider_default_omitted`）、`stream: true`、`stream_options: {"include_usage": true}` |
| **Canary 语料 Manifest SHA-256** | `59f71129ca324c32d58670fb95e2d632cc4485e1b614722bfc31b26f3064b76d`（`11/11` 文件验证通过） |
| **Stage 1B 语料 Manifest SHA-256** | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（`123/123` 文件验证通过；17 eligible + 3 负控） |
| **实验与安全边界** | `RouteIdentityStatus = ROUTE_IDENTITY_UNVERIFIED`、`StatisticalClaimAllowed = false`、`deepseekStage1BSeed = 20261205`；运行中若上游某些请求带出 `reasoning_content` 仍由 `deepSeekArmEchoStore` 在单臂 RAM 内隔离回传并零落盘，未带出则按可选 Echo 正常推进 |

---

## 4. 请 Owner 一次确认

请确认是否批准上述 **Canary（`owner-ds-stage1b-thinking-canary-20261205-01`）+ Stage 1B（`owner-ds-stage1b-thinking-20261205-01`）合并授权**（均绑定至新二进制 SHA-256 `f87577a9b52ba8acffdadb825ba7ffe732588faab056302f69ca609647719f80` 与已通过的 Preflight `-03`）。批准后立即按 **Canary → Stage 1B** 串行执行并在完成后汇报完整配对实验结果。
