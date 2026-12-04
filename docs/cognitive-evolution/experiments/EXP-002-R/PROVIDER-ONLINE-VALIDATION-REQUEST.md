# EXP-002-R — 独立 Provider 在线验证申请（Stage 1 解锁前置门禁）

> [!CAUTION]
> **当前状态：`PENDING_OWNER_APPROVAL` ｜ `AllowPaidNetwork = false`（硬锁定） ｜ `NewAdmissionProxy` 真实上游硬返回 `ErrUntrustedUpstream`**
> 本文件是**独立于 Stage 1（20 题试点）的最小在线验证前置申请**。
> **本申请获 Owner 书面批准前：严禁访问真实 Provider、严禁连接 `:18080`、严禁读取/触碰现有 Sub2API Key、严禁绕过 `ErrUntrustedUpstream` 或发起任何付费请求。**
> 即使本验证后续获批并全部通过，亦**不自动构成**对 Stage 1（20 题试点）的运行授权；Stage 1 仍须单独获批 [`STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](STAGE1-OWNER-AUTHORIZATION-REQUEST.md)。

---

## 0. 目的、凭据红线与非替代声明

- **核心目的**：在启动任何 20 题 Stage 1 实验之前，以最小、非敏感、有严格停机边界的在线探针，实证核验既有授权 Sub2API 路由与 `deepseek-v4.1-flash`（DeepSeek V4.1 Flash 1017）的线上协议、实际路由、Usage/真实账单一致性，以及是否具备可解除 `ErrUntrustedUpstream` 的可信最坏 Token 上界与供应商侧费用约束依据。
- **凭据硬规则（Owner 2026-11-02）**：
  - **复用现有已授权 Sub2API Key 与既有路由**；
  - **严禁**新建专用 Key、轮换 Key、或修改任何现有 Key 的配额、过期时间或权限；
  - **严禁**在命令输出、日志、报告、快照或 Git 历史中打印或写入任何凭据；
  - 仅在获得 Owner 书面批准后，于隔离验证环境中只读引用现有凭据完成本申请限定范围内的探针。

---

## 1. 维度一：协议兼容性验证（OpenAI Chat Completions 非流式 Wire 契约）

验证目标路由能否 100% 满足 `internal/cogevo/exp002r/protocol_openai.go` 与 `ParseOpenAIChatResponse` 的 fail-closed 契约：

1. **端点与非流式强约束**：`POST /v1/chat/completions` 携带 `"stream": false`、`max_tokens = 256`、`temperature: 0`、`"thinking": {"type": "disabled"}`（Owner D-1；**不携带任何 effort 字段**），响应须为 `HTTP 200` + `application/json`（严禁返回 `text/event-stream` SSE）。两次请求的精确字节由冻结的预检程序生成并钉住哈希，见 §6.3。
2. **工具声明与多轮回传**：请求 1 声明标准 OpenAI `tools` JSON Schema（`type: "function"`）并诱导单个最小只读/纯计算合成工具调用；核验响应 `choices[0].message.tool_calls` 具备合法非空 `id`、`type == "function"`、`function.name` 与合法 JSON `function.arguments`；请求 2 回传 `role: "tool"` + 对应 `tool_call_id` 后能正常返回非空公开 `content` 结束。
3. **隐藏推理字段**：思考模式已显式关闭，因此响应中**不应**出现 `reasoning_content` / `reasoning` / 别名字段，`completion_tokens_details.reasoning_tokens` 应为 `0` 或缺省。预检把出现任何隐藏推理字段或 `reasoning_tokens > 0` 视为停机条件（说明 `thinking` 未生效）；留存证据只保存剥离后的响应，并记录被剥离字段的名称与字节数，绝不落盘隐藏文本、绝不回传。
4. **usage 字段形状（只读历史证据，2026-12-04 核对）**：`bench/evidence/bench001-smoke-preparation-20261031/preserved-metering-before-smoke/bodies/*.resp.txt`（2026-10-26，同一模型 `deepseek-v4.1-flash`，**流式**）中观测到的 usage 键为 `prompt_tokens`、`completion_tokens`、`total_tokens`、`prompt_tokens_details.cached_tokens`，未见 DeepSeek 原生的 `prompt_cache_hit_tokens` / `prompt_cache_miss_tokens`；与冻结计量契约接受的键集合一致。**非流式响应与当前路由配置未观测过**：如果路由返回计量契约不认识的键，预检请求 1 会以 `USAGE_MISSING_OR_INVALID` 停机，不发请求 2；这本身是需要修订真实计量契约（`OPUS-FINAL-SYS-01`）的结论，不是预检故障。

---

## 2. 维度二：实际模型路由验证（无 Fallback 与溯源诚实边界）

1. **响应模型字段强校验**：两次请求的响应 JSON 必须显式包含 `response.model` 且精确匹配请求模型标识 `deepseek-v4.1-flash`（缺失、为空、或返回任何其他模型/回退模型均判定失败并立即停止）。
2. **明确披露诚实溯源边界**：
   - 仅靠上游 JSON 返回 `response.model == "deepseek-v4.1-flash"` 字符串别名，**本身不能密码学证明后端权重必为 DeepSeek V4.1 Flash 1017 且未发生静默路由改写**；
   - 因此本维度须**同步核对 Sub2API 网关侧/路由配置的实际目标渠道与请求记录**（不改配置、不导出密钥），确认无 fallback 规则、无跨模型降级路由。若无法从既有路由记录确认目标模型渠道，标为 `ROUTE_PROVENANCE_UNVERIFIED` 并中止解锁。
3. **网关侧重试与故障转移（`OPUS-FINAL-PREFLIGHT-02`）**：本地“0 重试”只约束客户端。须从 Sub2API 既有路由与渠道配置中**只读**核实该路由的网关侧自动重试次数、跨账号/跨渠道故障转移目标与超时设置（不改配置、不导出密钥）。存在同模型网关重试或故障转移而无法逐请求定位实际渠道时，标为 `ROUTE_PROVENANCE_UNVERIFIED`。

---

## 3. 维度三：Usage 字段与真实账单核实（本地计量与供应商账单分离）

1. **响应 `usage` 字段结构核实**：
   - 检查响应 JSON 是否稳定返回非负整数 `usage.prompt_tokens`、`usage.completion_tokens`，以及是否存在 `prompt_tokens_details.cached_tokens`（须满足 `0 <= cached_tokens <= prompt_tokens`）与 `completion_tokens_details.reasoning_tokens`（确认 `completion_tokens` 是否已包含推理 Token，或存在独立计费字段）；
   - 若出现缺失 `prompt_tokens`/`completion_tokens`、null、负值、非整数、或仅返回 `total_tokens` 的情况，立即判定不兼容并停止。
2. **真实 Sub2API / 上游账单记录对账**：
   - 在 2 次验证请求完成后，核对授权 Sub2API / 上游账单流水中的实际记录（请求 ID/时间窗口、计费输入 Token、缓存命中 Token、计费输出/推理 Token、实际扣费 `ACTUAL COST USD`）；
   - 将响应体 `usage` 与账单流水逐项比对，确认：`cached_tokens` 未被双计、`reasoning_tokens` 是否计入 `completion_tokens` 或单独计费、以及 `https://models.dev/` 目录参考价与实际账单单价的偏差方向。
   - **硬纪律**：本地参考价估算绝不可冒充 `ACTUAL COST USD`；若无法获取对应请求的真实账单对账记录，标为 `BILLING_RECONCILIATION_UNVERIFIED`。
   - **逐请求计数（`OPUS-FINAL-PREFLIGHT-02`）**：对账时检查每次客户端请求是否**恰好**对应一条计费记录；出现零条、多条或无法区分（网关重试/故障转移导致的重复计费）时，标为 `BILLING_RECONCILIATION_UNVERIFIED`。

---

## 4. 维度四：可信最坏 Token 上界依据（解除 `ErrUntrustedUpstream` 的核心前置）

> [!WARNING]
> **必须显式说明的科学/工程限制：2 次成功在线验证请求仅能提供协议兼容性与有限样本计量证据，绝不能仅凭 2 次采样就证明未来所有请求（含长上下文、多轮工具输出、或含隐藏推理的请求）的最坏 Token 消耗上界！**

当前本地代码（`internal/cogevo/exp002r/proxy.go`）在 `NewAdmissionProxy` 中对真实上游硬返回 `ErrUntrustedUpstream`，正是因为本地无法凭空证明：
- 上游 Tokenizer 不会对相同字节产出远高于本地估算的 `prompt_tokens`；
- 上游不会在 `max_tokens` 之外附加额外未计入 `max_tokens` 约束的 `reasoning_tokens`（或系统包装开销）导致上游实际回报 `usage.total_tokens` 突破本地请求前预留上界。

因此，本维度要求明确分离两类证据：
1. **本次 2 次探针实际可提供的证据**：实测该路由下 `prompt_tokens / len(canonicalBody)` 比值、`reasoning_tokens` 与 `max_tokens` 的真实关系（是否被 `max_tokens` 严格封顶），以及是否存在额外系统/工具模板 Token 开销；
2. **解除 `ErrUntrustedUpstream` 所需的额外上界依据（须在验证报告中逐项论证并提交 Owner/双审确认）**：
   - **依据 A（编码/输入上界）**：基于实测 Tokenizer 行为与官方/网关文档确认最坏字符-Token 膨胀倍率与固定工具模板开销，建立带显式安全余量的请求前输入预留函数；
   - **依据 B（输出/推理封顶契约）**：确认 `max_tokens`（或供应商等价推理上限参数）对 `completion_tokens`（含 `reasoning_tokens`）的硬封顶语义；若供应商 `reasoning_tokens` 不受 `max_tokens` 约束，则必须显式给出已验证的上界参数或要求网关侧硬限制，**否则不得解除 `ErrUntrustedUpstream`**；
   - **依据 C（超报即持久停机兜底）**：即使未来解封，本地仍保留“任一上游回报超过预留即锁定预留、单列 `ProxyObservedOverrunTokens` 并持久停机”的 fail-closed 机制（已由 `RV-02` 实测闭环）。

---

## 5. 维度五：供应商侧费用约束与账单边界

1. **明确非等价声明**：本地 G4 中的 **`$15.00 USD` 仅为本地保守预留熔断阈值（`LocalCostThresholdUSD`），不是供应商实际美元账单硬上限**（`SupplierBillCapVerified = false`）。
2. **供应商侧约束核实项（不改动任何现有 Key 配额或权限）**：
   - 只读核实既有授权 Sub2API 账户/上游侧的实时用量查询方式与账单延迟（分钟级/实时），确保 Stage 1 运行期间及结束后可按请求窗口精确核对 `ACTUAL COST USD`；
   - 明确在“不新建 Key、不修改既有 Key 配额（Owner 2026-11-02）”约束下，供应商侧是否已存在账户级告警/可观测账单机制；若供应商侧无独立单实验美元硬封顶，必须在 Stage 1 授权时由 Owner 明确知情并接受“以本地请求/Token 护栏 + 单并发/低并发人工监控 + 事后真实账单对账”作为风险控制模式，**绝不伪称存在供应商侧 `$15` 硬封顶**。

---

## 6. 维度六：独立验证预算与立即停止条件

### 6.1 最小验证预算（严格硬限定）

| 参数 | 严格限定值 |
|---|---|
| **最大请求总数** | **最多 `2` 次**真实请求（请求 1：触发 1 个合成工具调用；请求 2：回传该工具结果并获取最终文本） |
| **并发数** | **`1`**（严格串行） |
| **模型与参数** | `model = "deepseek-v4.1-flash"`、`stream = false`、`max_tokens = 256`（Stage 1 为 `2048`）、`temperature = 0`、`thinking = {"type":"disabled"}`、只带一个公开工具 `read_file` |
| **输入内容** | **100% 非敏感极短合成提示**（不含项目代码、不含 PII、不含真实任务仓、不含任何密钥） |
| **重试与回退** | **`0` 自动重试、`0` 模型 fallback、`0` 正式 Stage 1 任务执行** |
| **预估参考费用** | `< $0.01 USD`（仍以实际 Sub2API 账单为准） |

### 6.2 立即停止条件（触发任一条即立刻终止并留存原始脱敏证据，绝不补发第 2 次或重试）

1. **HTTP / 网络异常**：连接失败、超时、非 `200` 状态码（4xx/429/5xx）或响应超过 `2 MiB`；
2. **协议 / 流式违约**：返回 `text/event-stream`、非法 JSON、缺失 `choices[0].message`、请求 1 的工具调用数不为 1 或工具名不是 `read_file`、非法工具 JSON 参数、**出现任何隐藏推理字段**（思考关闭后不应出现）；
3. **模型 / 路由违约**：响应缺失 `model`、`response.model != "deepseek-v4.1-flash"`、或既有 Sub2API 路由记录显示存在 fallback/非 1017 渠道；
4. **计量 / 账单异常**：缺失或非法 `usage.prompt_tokens` / `usage.completion_tokens`、出现计量契约不认识的 usage 键、`cached_tokens > prompt_tokens`、`reasoning_tokens > 0`（思考未关闭）、发现 `completion_tokens` 不受 `max_tokens` 约束且无明确可信上界、或无法在 Sub2API/上游账单中定位对应消费记录；
5. **凭据 / 边界异常**：任何凭据有暴露风险、或被要求新建/轮换/修改现有 Sub2API Key 配额权限；
6. **Owner 随时叫停**。

### 6.3 执行方法（`OPUS-FINAL-PREFLIGHT-01` / `OPUS-FINAL-SANDBOX-04`）

完整操作手册：[`PROVIDER-PREFLIGHT-RUNBOOK.md`](PROVIDER-PREFLIGHT-RUNBOOK.md)。要点：

1. **执行器**：独立的最小程序 `internal/cogevo/cmd/exp002r-preflight`（源码随本申请提交审阅）。它不修改、不复用 `NewAdmissionProxy`、`AllowPaidNetwork` 或实验执行器的网络路径；`exp002r-runner` 仍没有 live 模式。
2. **默认锁定**：没有逐项匹配的 Owner 授权记录（`exp002r-provider-preflight-authorization-v1`）时，程序在**零连接**下拒绝运行。授权记录是精确匹配记录，不是密码学签名；“一次授权只运行一次”只在本地以拒绝覆盖已有证据文件来保证。
3. **冻结配置**：`internal/cogevo/cmd/exp002r-preflight/preflight-config.json`（无默认值，拒绝重复键/未知字段/null）：2 次、并发 1、非流式、`max_tokens=256`、思考关闭、0 重试、无 fallback/恢复、超时 120 秒、响应上限 2 MiB；远端地址必须为 https，只有数字 loopback 允许 http。
4. **冻结字节与哈希**（集成分支，合并 sandbox 工具描述后用 `-print-frozen` 重新计算，`pins_match=true`）：
   - `request1_sha256 = b4c380a277281f880bb764e7ba89442c0ca7a9ec505520cfa97bcf6a393fcfab`（716 字节）
   - `template_sha256 = ae37f91125f93bcc5fd7ac85eba168231e931577d72cd5822e54ef6f1b945853`
   - `config_sha256 = ffb7b92215f22014aacf827c693938ffb325adc019733455efb30c474ed88009`
   - 请求 1 字节由 Stage 1 的 `BuildOpenAIChatRequest` 生成并按代理同一套计量白名单规范化；请求 2 = 请求 1 + 响应 1 的公开 assistant 消息 + 一条固定 `role:"tool"` 结果，发送前再次逐项核对模板。
5. **端点（Owner 确认项）**：配置写的是 `http://127.0.0.1:18080/v1/chat/completions`。它与 TB2 适配器在容器内访问的 `host.docker.internal:18080` 是否为同一路由属于**推断，未核实**；本地实验代码禁止 `:18080`，授权记录是这两次请求的唯一豁免。改端点只改变 `config_sha256`。
6. **凭据**：Key 只从环境变量 `EXP002R_PREFLIGHT_API_KEY` 读入进程，只放进 `Authorization` 头；响应中回显的 Key 会被替换；证据写盘前检查不含 Key。禁止 `curl -v`、`set -x`、记录请求头或写入 shell 历史。
7. **留存与离线核验**：每次运行写一份证据文件（请求体、HTTP 状态、`Content-Type`、剥离后的响应体、上游请求 ID 与 UTC 时间窗口），可用 `-verify-evidence` 离线复核：重新运行冻结的 `ParseOpenAIChatResponse` 和计量 usage 规则，不需要联网。
8. **本地测试证据**：上述行为只在本地 loopback/TLS 模拟服务上测试过（`preflight_test.go`、`cmd/exp002r-preflight/main_test.go`），**0 次真实 Provider 请求**。
9. **不是成本上界**：按 Owner D-3，预检结果不构成真实运行的可信成本上界。

---

## 7. 审批签字栏

- [ ] **Owner 书面批准执行上述独立 Provider 在线验证（最多 2 次非敏感短请求，复用现有授权 Sub2API Key，零 Key 改动，零 Stage 1 解锁）**：待批准（批准前严格保持 `AllowPaidNetwork = false`、0 次真实网络请求）。授权记录须绑定 §6.3 的 `config_sha256`、`request1_sha256`、`template_sha256`、确认后的端点，以及经独立复验的预检程序提交 SHA（待复验后填写）。
