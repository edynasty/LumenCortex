# EXP-002-R Provider Preflight 执行手册（默认锁定）

- 关闭的终审项：`OPUS-FINAL-SANDBOX-03`（Stage 1 显式关闭思考模式）、`OPUS-FINAL-SANDBOX-04`（授权参数等于真实请求字节）、`OPUS-FINAL-PREFLIGHT-01`（最小在线验证入口）。
- 当前状态：**LOCKED**。本轮没有 Owner 授权记录，也不得创建。在 Owner 新的书面授权之前，不得运行真实请求。本轮所有测试只使用本地 loopback 模拟 Provider（`httptest`，含 TLS）。
- EXP-002-R 仍为 `NOT_READY`；`AllowPaidNetwork=false`；Stage 1 live 仍禁用。Preflight 的任何结果都**不**解锁 Stage 1。

## 1. 它是什么，不是什么

| 是 | 不是 |
|---|---|
| 独立程序 `internal/cogevo/cmd/exp002r-preflight`，核心逻辑在 `internal/cogevo/exp002r/preflight.go` | Stage 1 live runner；不复用 `AdmissionProxy`、预算账本或 `exp002r-runner` 的网络路径 |
| 最多 2 次、串行、非流式、`thinking` 显式关闭、零重试、零 fallback、零恢复 | `NewAdmissionProxy` 的放宽：它仍对任何上游返回 `ErrUntrustedUpstream`，本入口不调用它 |
| 请求字节在发送前与冻结配置和 Owner 授权逐字节核对，不一致即在拨号前拒绝 | 计费上限证明：本地护栏与事后对账不是可信成本上界（Owner D-3） |

## 2. 冻结配置

配置文件：`internal/cogevo/cmd/exp002r-preflight/preflight-config.json`（`exp002r-provider-preflight-config-v1`）。它与 Stage 1 的 `Stage1ModelConfig()` 完全独立，二者不共享任何隐式默认值。加载器要求每个字段都显式出现：缺字段、未知字段、重复键、大小写冲突键或 `null` 一律拒绝。

| 字段 | 冻结值 | 校验规则 |
|---|---|---|
| `endpoint` | `http://127.0.0.1:18080/v1/chat/completions` | 精确 URL；路径必须是 `/v1/chat/completions`；不得含用户信息、查询串或片段；非 loopback 地址必须用 `https`，明文 `http` 只允许数字 loopback 地址 |
| `model` | `deepseek-v4.1-flash` | 必须等于 `FixedModelID` |
| `api_key_env` | `EXP002R_PREFLIGHT_API_KEY` | 只从这个环境变量读取 Key |
| `max_requests` / `concurrency` | `2` / `1` | 必须严格等于这两个值（串行） |
| `stream` / `temperature` / `thinking` | `false` / `0` / `"disabled"` | 必须严格等于这三个值 |
| `max_tokens` | `256` | 取值范围 `[1,256]`，两次请求使用同一个值 |
| `request1_max_input_bytes` | `1024` | 请求 1 的完整请求体字节上限（当前 716 字节） |
| `request2_max_input_bytes` | `8192` | 请求 2 的完整请求体字节上限，发送前检查 |
| `max_response_bytes` | `2097152` | 响应体上限（2 MiB），超出记为 `RESPONSE_TOO_LARGE` |
| `timeout_seconds` | `120` | 取值范围 `[1,120]`；作用于客户端总超时、拨号、TLS 握手和等待响应头 |
| `max_retries` / `fallback` / `recovery` | `0` / `"none"` / `"none"` | 必须严格等于这三个值 |
| `route_identity` | `{"mode":"declared_unavailable","header":"","expected":""}` | 可选 `header_equals`：两次响应都必须带有该头且值精确相等。`declared_unavailable` 表示 Owner 明确声明路由不暴露身份头，此时证据记录 `route_identity_verified=false` |
| `evidence_response_headers` | `["Date","X-Request-Id"]` | 只留存这些响应头和 `Content-Type`；禁止列入 `Authorization`、`Cookie`、`Set-Cookie` 等凭据类头 |
| `request1_sha256` / `template_sha256` | 见 §3 | 程序重新计算出的值必须与配置中钉住的值一致，否则在拨号前拒绝 |

**端点说明（Owner 决策项）**：`127.0.0.1:18080` 对应既有 Sub2API 路由在宿主机上的 loopback 地址。TB2 适配器在容器内访问的是 `host.docker.internal:18080`，两者是否为同一路由属于推断，必须由 Owner 在授权时确认。本地实验代码禁止使用 `:18080`，授权记录就是对这两次请求的唯一豁免。修改端点只改变 `config_sha256`，不改变请求 1 和模板的哈希。

## 3. 冻结请求字节

请求 1 和请求 2 都由 Stage 1 的投影代码 `BuildOpenAIChatRequest` 生成，再经过 `AdmissionProxy` 使用的同一套计量白名单规范化（键排序、`thinking` 只能是 `{"type":"disabled"}`、拒绝任何 effort 字段）。因此 Preflight 验证的是执行器的线上形状。与 Stage 1 只有三处差异：`max_tokens=256`（Stage 1 为 2048）、只带一个标准公开工具 `read_file`（Stage 1 带 6 个）、消息是合成的非敏感文本。

请求 1（716 字节，`request1_sha256 = b4c380a277281f880bb764e7ba89442c0ca7a9ec505520cfa97bcf6a393fcfab`；集成分支合并 sandbox 切片的工具描述后重新计算）：

```json
{"max_tokens":256,"messages":[{"role":"system","content":"EXP-002-R provider preflight. This is a synthetic, non-sensitive protocol check with no task data."},{"role":"user","content":"Call the read_file tool exactly once with path \"PREFLIGHT.txt\". Do not reply with text."}],"model":"deepseek-v4.1-flash","stream":false,"temperature":0,"thinking":{"type":"disabled"},"tools":[{"type":"function","function":{"name":"read_file","description":"Read a UTF-8 file by its path relative to the task workspace root.","parameters":{"additionalProperties":false,"properties":{"path":{"description":"Path relative to the task workspace root (no leading /workspace)","type":"string"}},"required":["path"],"type":"object"}}}]}
```

- `template_sha256 = ae37f91125f93bcc5fd7ac85eba168231e931577d72cd5822e54ef6f1b945853`。模板绑定以下内容：请求 1 的哈希、工具名 `read_file`、固定工具结果文本 `PREFLIGHT.txt: synthetic non-sensitive fixture line for protocol validation. Reply with the single word DONE.`，以及请求 2 的生成规则。
- `config_sha256 = ffb7b92215f22014aacf827c693938ffb325adc019733455efb30c474ed88009`（把程序重新计算出的两个哈希代入配置后序列化再取 SHA-256；因此工具描述或配置字段变化会改变它，而配置文件里写错的 pin 不会改变它，只会让 `pins_match=false` 并拒绝运行）。
- **请求 2 的生成规则**：请求 2 是请求 1 的副本，`messages` 末尾追加两条消息：一条是响应 1 的 assistant 消息（公开 `content` 与 `tool_calls` 原样保留，不含任何隐藏推理），另一条是 `role:"tool"` 消息（`tool_call_id` 为响应 1 中唯一调用的 ID，`name` 为 `read_file`，`content` 为固定工具结果）。除 `messages` 外，其他字段与请求 1 逐字节相同；请求 1 的消息前缀也逐字节相同。发送前程序会独立再核对一遍，违反时记为 `REQUEST2_TEMPLATE_VIOLATION`，超出字节上限时记为 `REQUEST2_INPUT_CAP_EXCEEDED`，两种情况都不发送请求 2。
- 工具描述由 sandbox 切片维护。工具描述一旦变化，上述哈希都会变化。合并后必须重新运行 `-print-frozen`，用输出值更新配置文件中钉住的哈希，并同步更新在线验证申请。

## 4. Owner 授权记录格式（`exp002r-provider-preflight-authorization-v1`）

所有字段必填，并且必须与冻结配置和程序重新计算出的值逐项相等，否则在拨号前拒绝（`PREFLIGHT_AUTHORIZATION_MISMATCH`）：

| 字段 | 规则 |
|---|---|
| `schema_version` | `exp002r-provider-preflight-authorization-v1` |
| `authorization_id` | `[A-Za-z0-9][A-Za-z0-9._-]{0,127}` |
| `endpoint`、`model` | 与配置完全相同 |
| `config_sha256`、`request1_sha256`、`template_sha256` | 与 `-print-frozen` 的输出完全相同 |
| `max_requests`、`max_tokens` | `2`、`256` |
| `issued_at`、`expires_at` | RFC 3339 格式；必须满足 `issued_at ≤ 当前时间 < expires_at`，有效期不超过 7 天 |
| `signer` | 签发人，不得为空 |

信任模型：授权记录是一份可审计的精确匹配记录，**不是**密码学签名。“一次性”在本地的实现方式是：证据文件以 `O_EXCL` 方式创建，已存在即拒绝运行。跨目录重复使用无法在本地阻止，由 Owner 流程控制。

## 5. 命令

```bash
cd LumenCortex-Core
go build -o /tmp/exp002r-preflight ./internal/cogevo/cmd/exp002r-preflight

# 1) 离线：打印冻结身份（不联网；配置中钉住的哈希不一致时退出码为 2）
/tmp/exp002r-preflight -config internal/cogevo/cmd/exp002r-preflight/preflight-config.json \
  -print-frozen -request1-out /tmp/preflight-request1.json
shasum -a 256 /tmp/preflight-request1.json

# 2) 默认锁定：不提供授权记录时直接拒绝，零拨号（退出码 2）
/tmp/exp002r-preflight -config internal/cogevo/cmd/exp002r-preflight/preflight-config.json -evidence-out /tmp/x.json

# 3) 仅在获得 Owner 新书面授权后执行：
#    Key 从既有配置读入当前 shell 变量，不得回显；禁止 set -x、curl -v、把 Key 写在命令行或 shell 历史里
read -rs EXP002R_PREFLIGHT_API_KEY && export EXP002R_PREFLIGHT_API_KEY
/tmp/exp002r-preflight -config internal/cogevo/cmd/exp002r-preflight/preflight-config.json \
  -authorization <Owner 授权记录路径> -evidence-out <新证据文件路径>
unset EXP002R_PREFLIGHT_API_KEY

# 4) 离线复核（不需要 Key，不联网）
/tmp/exp002r-preflight -config internal/cogevo/cmd/exp002r-preflight/preflight-config.json -verify-evidence <证据文件路径>
```

Key 只用于 `Authorization: Bearer` 请求头。它不会出现在请求体、日志、错误信息或证据中。响应体或响应头如果回显了 Key，程序会替换为 `[REDACTED_API_KEY]`，并记录 `credential_redacted=true`。写出证据前，程序会再检查一次证据中是否含有 Key；如果含有，就不写证据并退出。测试使用金丝雀 Key 验证上述各点。

## 6. 预期结果与退出码

| 退出码 | 含义 | 证据文件 |
|---|---|---|
| `0` | `PASS`：2 次请求全部通过检查；或离线复核通过（`EVIDENCE_VERIFIED`） | 有 |
| `1` | `STOPPED`：已发送 1 或 2 次请求后按停止条件终止 | 有（证据中写明 `stop_reason` 和 `stop_after_request`） |
| `2` | `REFUSED`：发生在拨号前，包括锁定、配置无效或漂移、授权不匹配、缺少 Key、证据文件已存在；或离线复核失败 | 无（零请求） |
| `64` | 用法错误 | 无 |

## 7. 停止条件

请求 1 出现以下任一情况，都不发送请求 2；请求 2 出现以下任一情况，立即终止。任何情况下都不重试。

| 代码 | 条件 |
|---|---|
| `TRANSPORT_ERROR` / `TIMEOUT` | 连接或读取失败，或超时 |
| `HTTP_STATUS_NOT_200` | 状态码不是 200（含 3xx：不跟随重定向；含 4xx、429、5xx） |
| `RESPONSE_TOO_LARGE` | 响应体超过 `max_response_bytes` |
| `HIDDEN_REASONING_PRESENT` | assistant 消息中出现任何隐藏推理字段（如 `reasoning_content`），说明 `thinking: disabled` 没有生效；证据只记录字段名和字节数 |
| `CONTENT_TYPE_NOT_JSON` | 响应不是 `application/json`（例如 SSE） |
| `ERROR_ENVELOPE` / `MODEL_MISMATCH` / `RESPONSE_PROTOCOL_INVALID` | 冻结解析器 `ParseOpenAIChatResponse` 拒绝该响应；模型名必须与 `deepseek-v4.1-flash` 精确一致 |
| `USAGE_MISSING_OR_INVALID` | Stage 1 计量的 usage 规则拒绝该响应（例如缺少字段，或出现未知 usage 键 `prompt_cache_hit_tokens`）。这本身就是一项发现：Stage 1 计量合同需要调整 |
| `REASONING_TOKENS_NONZERO` | `completion_tokens_details.reasoning_tokens > 0` |
| `ROUTE_IDENTITY_MISMATCH` | 只在 `header_equals` 模式下检查：身份头缺失或值不同 |
| `TOOL_CALL_NOT_EXACTLY_ONE` | 只检查请求 1：`finish_reason` 不是 `tool_calls`，或标准工具调用不是恰好一个 |
| `REQUEST2_TEMPLATE_VIOLATION` / `REQUEST2_INPUT_CAP_EXCEEDED` | 请求 2 在发送前未通过模板核对或超出字节上限 |

## 8. 证据结构（`exp002r-provider-preflight-evidence-v1`）

顶层字段：`authorization_id`、`endpoint`、`model`、`config_sha256`、`request1_sha256`、`template_sha256`、`started_at`、`finished_at`、`verdict`（`PASS` 或 `STOPPED`）、`stop_reason`、`stop_after_request`、`route_identity_verified`、`requests[]`。

每条请求记录包含：`index`、`request_sha256`、`request_bytes`、`request_body`（合成的非敏感规范请求体）、`sent_at`、`latency_ms`、`transport_error`、`http_status`、`response_headers`（只含白名单中的头）、`response_body_sha256`、`response_body`（原样保存；如果剥离了隐藏推理，则保存剥离后的版本）、`response_body_truncated`、`credential_redacted`、`stripped_hidden_fields[]`（只记录字段名和字节数）、`response_model`、`finish_reason`、`tool_call_count`、`usage`（经 Stage 1 计量校验后的值）、`usage_keys`（只记录键名）、`check`。

证据中不包含 Key、任何请求头或隐藏推理内容。离线复核（`-verify-evidence`）会根据配置和留存字节重新推导每一项判断：请求 1 与冻结字节是否一致；请求 2 是否等于模板作用于响应 1 的结果；每个响应的检查结果、模型、usage 和工具调用数；发送顺序（失败之后不得再有请求）；以及最终裁决。任何一处不一致，复核都不通过。

## 9. 两次请求能证明什么，不能证明什么

| 能证明（仅限这两个请求体） | 不能证明 |
|---|---|
| 该路由接受执行器形状的非流式请求体，包括 `thinking:{"type":"disabled"}`，并返回 JSON | 计费上界。两次请求不能给出后续请求最坏情况下的 Token 或美元上界；本地护栏加事后对账不是可信成本上界（D-3） |
| 单个标准公开工具调用的往返：assistant 的 `tool_calls` 原样回传，随后是带 `tool_call_id` 的 tool 结果，以及完整的公开历史协议 | 一次响应包含多个工具调用时的行为、长上下文下的分词膨胀、并发下的限流、1,300 次请求期间路由是否稳定 |
| 响应中 `model` 字段的字符串值、usage 字段的形状，以及 Stage 1 计量能否接受这些字段 | 后端权重确实是 DeepSeek V4.1 Flash，且没有被网关静默改写 |
| 响应中没有隐藏推理字段，且 `reasoning_tokens` 为 0（部分证据，需要与账单对照） | **Sub2API 是否透传并正确执行 `thinking` 参数**：这是外部准入前置条件，需要从网关配置和账单核实。两次请求只能给出部分观测 |
| | 网关侧是否有同模型重试或跨渠道故障转移（`OPUS-FINAL-PREFLIGHT-02`）：需要只读核实 Sub2API 路由配置，并逐请求对账 |

**Preflight 自身费用的估计（[INFERENCE]，不是上界）**：输入最多 1,024 + 8,192 字节，输出最多 2 × 256 Token。按本地冻结的保守费率（每百万 Token 输入 $0.56、输出 $0.84），并假设“Token 数 ≤ 字节数 + 32”（这是本地 fixture 的假设，没有经过供应商分词器验证），合计约 $0.006。这个估计只依赖“2 次、串行、零重试、有超时”这些结构约束，不依赖供应商侧的任何封顶。

## 10. 与 Stage 1 的关系，以及不可比性

- Stage 1 规范请求的唯一来源是 `Stage1ModelConfig()`：`model=deepseek-v4.1-flash`、`temperature=0`、`thinking=disabled`、`max_tokens=2048`，三臂逐字节一致。请求体中没有 `reasoning_effort` 或 `thinking_effort`，历史中不含隐藏推理，快照中也不保存隐藏推理。
- Stage 1 测的是 V4.1 Flash 的**非思考模式**，其成绩**不能**直接与 TB2 思考模式的成绩比较。所有报告都必须写明这一点。
- 在线验证通过，只说明这条路由对这种请求体在协议和计量形状上兼容。它不构成 Stage 1 的运行条件：真实计量合同、带认证的上游传输、执行器 live 模式、账本持久化等 `STAGE1_LIVE_READINESS` 项仍需各自独立审核（`OPUS-FINAL-SYS-01`）。
