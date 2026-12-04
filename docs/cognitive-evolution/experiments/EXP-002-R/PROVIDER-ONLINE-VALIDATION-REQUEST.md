# EXP-002-R — 独立 Haiku Preflight 在线验证申请（Gate B 规范 Owner 请求）

> [!CAUTION]
> **当前状态：`GATE_B=BLOCKED_PREFLIGHT_USAGE`；Stage 1 `AllowPaidNetwork=false`；Gate A 归档锚点 `b840a8f0`。**
> 本文件是 **Gate B 唯一新增集成**的规范 Owner 请求：一个隔离的 Haiku Preflight，只验证候选原生 Anthropic Messages 接线本身。
> **真实实测：只发首笔，HTTP 200，模型回显匹配，但 Usage 契约未通过；未发第二笔，已消费的一次性授权不重跑。** 逐笔费用尚未核实，保留首笔预留。结果见 §8。
> 本次授权不覆盖 SYS-01 或 Stage 1（20 题）。

## 0. 目的、候选与非目标

- **目的**：在 Gate A 归档 `b840a8f0` 之上，新增唯一一个隔离的在线 Preflight，验证候选**原生 Anthropic Messages** 接线在真实路由上的最小协议形状、字面模型别名回显、Usage 观测与停机行为。
- **候选**：`POST` 完整 Operator 配置的认证 HTTPS `/v1/messages`，非流式，最多两笔串行请求，单例合成工具 `read_file`，路径固定 `PREFLIGHT.txt`。
- **非目标（明确不做）**：
  - 不证明上游供应商身份、权重来源或渠道归属；不要求响应头或模型字段“强制断言”某上游供应商；
  - 不做费用/价目调研，不给出供应商侧费用上界或 `$` 硬顶；
  - 不建立真实运行的最坏 Token/费用上界，不解除 `ErrUntrustedUpstream`，不解锁 SYS-01 或 Stage 1；
  - 不修改 Gate A 归档、SYS-01、Core runtime、Stage 1 runner 或 `NewAdmissionProxy`；
  - 不读取历史任务、用户文件、隐藏推理或任何既有 Key 以外的凭据。

## 1. 冻结的请求契约

| 项目 | 约定 |
|---|---|
| 端点 | Operator 在 approval 中给出的**完整**认证 HTTPS URL；path 必须精确为 `/v1/messages`，禁止 userinfo、query、fragment、原始路径改写；仅 `https`。 |
| 方法/流式 | `POST`；非流式；`Content-Type: application/json`、`Accept: application/json`、`Anthropic-Version: 2023-06-01`、`X-Api-Key`、`X-Request-ID`。 |
| 模型 | 请求固定 `combo/claude-haiku-5-5`；授权须预先指定 `expected_response_model` 为 `combo/claude-haiku-5-5` 或 `claude-haiku-5-5` 之一，两笔均须精确一致。不把响应字符串当实际模型证明。 |
| 输出上限 | `max_tokens = 256`。 |
| 采样与思考 | `thinking: {"type":"disabled"}`；**省略** `temperature`、`top_p`、`top_k` 及任何 effort 字段。 |
| 工具 | 仅一个合成只读工具 `read_file`；唯一合成路径 `PREFLIGHT.txt`；第一笔须恰好一个工具调用，第二笔只回传该工具结果并取得非空公开文本结束。 |
| 客户端字节上限 | 第一笔请求体 ≤ `1,024` 字节；第二笔请求体 ≤ `8,192` 字节；超限即拒发。 |
| 响应与超时 | 每笔响应 ≤ `2 MiB`、超时 ≤ `120s`，并受授权截止时间约束；TLS ≥ 1.2、正常校验证书与主机名；响应须为 `application/json`。 |
| 网络行为 | **无**客户端自动重试、无模型 fallback、不跟随重定向、不使用代理、不保持连接/不复用连接、不重放请求体；每逻辑请求一条新连接。 |
| 请求数/并发 | 最多 `2` 笔，严格串行，同一授权只消费一次；任何失败即停止，**不恢复、不补发、不重跑**。 |
| 缓存 | 记录 cache read / cache write；缺失桶为未知而非零。**98% 是优化目标，不是历史实测或首次在线验证门槛**。 |

## 2. 真实 CLI、固定控制目录与 approval 绑定

1. **入口**：真实 CLI 为 `exp002r-haiku-preflight`，来自新增命令包 `internal/cogevo/cmd/exp002r-haiku-preflight`。`describe` 只报告程序自身 SHA-256 与冻结请求摘要，不读取 approval、不读取凭据、不打开套接字；只有 `run` 会执行下述流程。
2. **固定目录**：`run` 只从**实际 OS 账户**的 home（`os/user.Current().HomeDir`）下的 `$HOME/.lumen-exp002r-haiku-preflight` 读取 Owner 编写的 `approval.json`；不接受 CLI 参数、环境变量、工作区或“替代运行时根”覆盖。目录权限必须为 `0700`，`approval.json` 必须为普通文件、`0600`、≤ `4,096` 字节。
3. **approval 已知 schema/字段**（`schema = "exp002r-haiku-preflight-approval-v1"`，拒绝未知字段、重复键、`null`）：
   - `schema`
   - `authorization_id`（唯一；`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`）
   - `risk_acceptance`（必须精确为 `LOCAL_RESERVE_NOT_SUPPLIER_CAP`）
   - `executable_sha256`（必须等于当前运行程序的 SHA-256）
   - `endpoint`（精确 HTTPS `/v1/messages`，规则见 §1）
   - `expected_response_model`（从 §1 的两个值中选一个；不可为空）
   - `issued_at` / `expires_at`（有效区间；当前时间须在区间内，且跨度 ≤ `24h`）
   - `reserve_usd_cents`（长度 2 的正整数数组，逐笔本地预留）
   - `budget_usd_cents`（本地总预算，须 ≥ 两笔预留之和）
   - `observed_input_stop_tokens`（长度 2 的正整数数组，逐笔观测停止阈值）
4. **绑定与拒绝**：程序在读取凭据或拨号前校验上述全部字段、程序 SHA、端点、有效期与预算；任一不匹配即拒绝。历史明文 `:18080`、旧 v2 授权、临时直连或配置漂移均不获豁免。
5. **一次性认领**：以 `sha256(authorization_id)` 为名排他新建并同步认领目录，持久写入 `claim.json`（有效审批字段及原文件摘要）。目录已存在即拒绝，删除目录内记录不会重新开放授权。认领、预留或上一笔结果未成功落盘均不得继续发送；不能删除消费目录或另发授权来代替账务对账。
6. **凭据**：仅在 approval 校验通过**且**认领持久化之后，从既有环境变量 `SUB2API_API_KEY` 读取现有凭据；**不新建、不轮换、不修改任何 Key/配额/权限**。凭据不得进入命令输出、日志、证据或 Git；响应中出现凭据即停机。

## 3. 本地 USD 预留、观测阈值与持久停机

1. **整数美分本地预留**：每笔请求发送前，先持久写入 `N-reserved.json`（请求 ID、请求体 SHA-256、输入字节数、输出上限 256、该笔本地预留美分），再发送。两笔预留之和不得超过 `budget_usd_cents`。
2. **建议的本地许可额度**：每笔 `10` 美分、合计 `20` 美分。这是 **Owner 可自行调整的本地许可额度**，不是供应商侧 cap，不是价格估算，也不构成数学上有界的最坏风险。
3. **观测停止阈值**：每笔响应须给出合法 `usage`；`output_tokens > 256`，或 `input_tokens + cache_read_input_tokens + cache_creation_input_tokens` 超过该笔 `observed_input_stop_tokens`，即持久停机；缺失/非法 Usage、非 `200`、非 JSON、重定向、响应丢失、凭据反射均停机，且**不发下一笔**。
4. **预留不释放**：无论成功、错误或不确定，已写预留都保留到完成；`ActualCostStatus` 始终为 `UNKNOWN_PENDING_RECONCILIATION`，不以 `usage_observed` 冒充账单，不按零结算、不释放、不重跑。完成后仍须按请求 ID 逐笔对账；未对账即没有费用结论。
5. **证据边界**：保留 `claim.json`、逐笔 `reserved`/`result`、`terminal.json` 等脱敏记录；只记录白名单字段与单值安全响应头。`PROTOCOL_PASS` 仅表示本地协议观测完成，**不是** Gate B PASS、Grant 或费用结论。

## 4. 路由响应头：只作观测，不作证明

- 仅当响应头 `Request-Id`、`X-Request-Id`、`X-Channel-Id`、`X-Upstream-Model` 恰好单值、匹配安全字符集且不含凭据时，才作为 `response_metadata` 记录。
- 这些头**只是观测**，不是认证、不是渠道证明、不是上游供应商归属证明；不得据此断言权重来源、供应商身份或“无静默路由改写”。
- 不强制要求任何上游供应商响应头或模型断言；真实渠道归属仍须由 Owner/服务方另行提供的权威证据决定，本 Preflight 不采集、不补证。

## 5. 离线准备与授权后执行

从本候选 worktree 离线构建并识别**同一个**可执行文件（不读取批准文件或凭据）：

```sh
BIN_DIR="$(mktemp -d)"
GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go build -trimpath -buildvcs=false -o "$BIN_DIR/exp002r-haiku-preflight" ./internal/cogevo/cmd/exp002r-haiku-preflight
"$BIN_DIR/exp002r-haiku-preflight" describe
```

`describe` 给出可执行文件 SHA-256、首笔精确哈希/大小和示例次笔哈希/大小。实际次笔仅使用已校验的工具调用 ID，实发哈希进入预留日志。根据 Owner 明确授权，由执行者从既有启动配置核实 HTTPS Messages 网关、模型和普通推理认证入口，绑定一次性 ID、二进制摘要、RFC 3339 时窗（最长 24 小时）、预留和观测停止阈值，再将批准文件独占写入固定私有目录。文件不含凭据，不入库。

仅在 Owner 授权、定向复验均已通过，且批准文件和进程内凭据已就绪时启动同一文件。按请求 ID 或可唯一匹配的关联证据核对账单；不能归因则保持 `UNKNOWN_PENDING_RECONCILIATION`。**§8 所记授权已消费，本节不得用于重跑。**

**离线验证证据（实施者自验，不是独立签发）**：本地 TLS 夹具下，授权并发认领只成功一次、正常流程恰好两笔，第二笔发送前首笔结果已落盘。255/256 可继续，257、输入超阈值、首笔异常计量/响应、重定向或落盘失败不发第二笔；次笔续要工具不通过且没有第三笔。证书不受信时应用层收到零请求。对旧 Preflight 入口的无授权及不匹配授权零拨号回归亦通过。真实启用前只对新增接线做非作者定向复验，不重开 Gate A。

```sh
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local
go test -race -count=1 ./internal/cogevo/exp002r ./internal/cogevo/cmd/exp002r-preflight -run 'Test(Haiku|CLILockedByDefaultAndSingleEvidenceFile|CLIWellFormedAuthorizationCannotUnlockOnlineAdmission|PreflightLockedAndMismatchedAuthorizationRefuseWithZeroDials)'
go vet ./internal/cogevo/exp002r ./internal/cogevo/cmd/exp002r-haiku-preflight
```

本机离线构建身份：二进制 SHA-256 `ac738b773195e4e64bab3ce174f36a358ff40b5a558a45b16271754ce25d62bf`；首笔 655 字节，SHA-256 `8aa0787372103ac666e194e5639772d8fa9d227c9d961b81113619547e1c3b07`；示例次笔（`toolu_preflight_template`）1,006 字节，SHA-256 `88d9b1abaa86141271ac39efbaef1b5757163beff73b7560639dc227e2cdb837`。如在另一环境重新构建，审批须绑定实际使用的二进制哈希，不沿用旧值。

## 6. Owner 必须接受的两项声明

> 以下两项须由 Owner **分别、明确**书面接受；缺一不可执行。

1. **有限取代 D-3**：仅就本 Preflight 的两笔请求，Owner 接受以“本地整数美分预留 + 观测 Usage 阈值停机 + 预留保留待逐笔对账”取代 D-3 对“可信成本上界”的要求。Owner 同时明确知悉：该机制**不是供应商侧费用上限，也不是数学上有界的最坏风险**；实际费用在逐笔对账前未知。
2. **单独授权 ≤2 笔真实请求**：Owner 单独授权最多两笔、串行、一次性、无重试/回退/重定向/恢复的真实请求；仅复用既有 `SUB2API_API_KEY`，不新建或修改 Key；不发起任何其他模型请求。任何失败即终止，不补发。

**证据边界**：申请及独立离线复验期间无真实请求；随后仅执行 §8 记录的一次性实测。离线夹具不计作在线证据。

## 7. 审批签字栏

- [x] Owner 接受 §6 第 1 项：仅本次 Preflight 每笔 USD 0.10、合计 USD 0.20 为本地预留，实际扣费可能超出。
- [x] Owner 接受 §6 第 2 项：`abdcbc7de6` 新增接线经非作者定向复验通过后，授权一次最多两笔真实串行请求，不再申请同一授权。
- [x] 一次性批准已绑定实际二进制 SHA-256、现有 HTTPS `/v1/messages`、精确响应模型、30 分钟有效区间、`[10, 10]` 美分逐笔 / `20` 美分合计、`[2048, 4096]` 观测输入停止阈值及 `LOCAL_RESERVE_NOT_SUPPLIER_CAP`；已消费。

## 8. 独立复验与当前执行状态

**候选**：`abdcbc7de6f2b035aac256c37ae26d0ddecea1ef`，Tree `e90eef3f5fab5175d1b2c1a26052d2da91fb57b3`。Gate A 冻结代码和旧 Preflight 未变。

| 检查 | 裁决 | 证据 |
|---|---|---|
| 独立准入与账本差量 | PASS | 非作者 PreflightGuardReview（Opus 5.5）检查 `loadApproval`、`run`、`request`：凭据读取前验证并认领，逐笔预留与回执持久化，无客户端重放或第三笔；无阻塞项。 |
| 独立协议与计量差量 | PASS | 非作者 PreflightProtocolReview（Opus 5.5）重建 655 / 1,006 字节请求，哈希与 §5 一致；核验公开工具往返、模型校验、计量和账务未知状态。首笔带正文、额外字段或回执模型拼写不同可能安全停机，登记为研究限制，不作发前阻塞。 |
| 定向离线检查 | PASS | 主会话复跑 §5 的 `go test -race`、`go vet`，重新构建并核对可执行文件及两个请求摘要。独立 reviewer 的结果来自源码审阅与字节重建，不冒称他们运行了 Go 测试。 |
| 真实执行 | **STOPPED，1/2 笔** | 从 OMP `local-anthropic` 的既有 Anthropic Messages 配置绑定 `https://ai.edynasty.asia/v1/messages`；TLS 主机名校验通过，既有普通推理认证只注入执行进程。首笔于 `2026-12-04T12:02:11.162044Z` 持久预留，`12:02:16.565122Z` 记录结果。无第二笔预留或结果，无重试。 |
| 协议与模型 | **未通过** | 首笔 HTTP 200，`response.model=combo/claude-haiku-5-5` 字面匹配；这不证明实际渠道或上游模型。`USAGE_MISSING_OR_INVALID` 在公开工具形状、结束原因的验收之前返回；工具往返及非思考模式生效未验证。 |
| 响应 Usage | **部分观测，整体验收失败** | 非缓存输入 `493`，输出 `55`，缓存读 `0`、写 `0`。这四个计数合法且未超观测阈值；`haikuUsageStrict` 同时检查额外字段、元数据类型及缓存细分一致性。持久投影不保存导致拒绝的字段及类型，不能从四个计数反推具体失败字段，也不能据此放宽校验。 |
| 实际扣费 | **`UNKNOWN_PENDING_RECONCILIATION`** | 请求 ID `exp002r-haiku-43d830a8fd7d5c798f0045aef450d5ab-1`；回执未带可用的网关请求 ID 或渠道头。现有只读管理用量接口返回 HTTP 401；DBX 无已登记 Sub2API 连接，已知账务主机 SSH 在握手阶段超时。没有权威逐笔账单行；本地 `10` 美分预留继续锁定，不按零结算。 |

**对账定位**：Sub2API 本地源码的管理用量查询按账本 `request_id` 精确匹配；`RequestLogger` 可能把客户端 `X-Request-ID` 记为入口日志 ID，而 `resolveUsageBillingRequestID` 优先使用 `client:<网关关联 ID>`。现存回执未保存这个网关关联 ID，故账本直接按客户端 ID 查不到也不能认定零消费。恢复只读入口后，先按上述客户端 ID 关联入口日志，再按日志中的网关关联 ID 查账本；若只能按 UTC 时间、Messages 路径、模型及四个 Token 桶缩小候选，不据此单独确认扣费。保留原回执和终态，确认金额后另记对账证据。此映射来自本地源码，尚未由本次实测确认。

**最小只读查询**（以下参数由本地 Sub2API 源码核实，尚未在该部署取得结果）：用已有授权会话访问 `GET /api/v1/admin/ops/system-logs`，令 `request_id` 等于表中的客户端 ID，窗口 `start_time=2026-12-04T12:02:00Z`、`end_time=2026-12-04T12:03:00Z`。若得到唯一匹配，取该日志的 `client_request_id`，再查 `GET /api/v1/admin/usage`，令 `request_id=client:<该关联 ID>`。对账只需关联 ID、时间、模型、四个 Token 桶与 `actual_cost`；不需要整条日志、凭据或正文。日志不存在、关联不唯一或账单无匹配时，保留 `UNKNOWN_PENDING_RECONCILIATION`，不释放预留。该查询不会补发任何模型请求。

原始私有账本保留在固定控制目录的本次已认领子目录 `43d830a8fd7d5c798f0045aef450d5ab498fe0554a20c95ae610da866b006f6b`；文件权限 `0600`。逐笔回执 SHA-256 `89d63d8a570458bced7cd7f8b1543d3a7b7e30f100e1d7b1c43d0bf32b10dbda`；`terminal.json` SHA-256 `165279735dd602838acb5e1290a2391e6d30358bca70753f98b2c0b2362bd32a`。账单对账与协议打通是两件事：账单行缺失或超期仍标未知；即使补齐账单，也不能把本次 `STOPPED` 改成通过。

**在线协议阻塞 `GATEB-HAIKU-USAGE-01`（P1，Sol）**：首笔 HTTP 200 在 `haiku_preflight_wire.go` 的 `haikuUsageStrict` 校验失败；尚不能区分合法扩展未被客户端识别与上游格式错误。按 Owner 最新决定，不再查询 SSH、数据库或管理接口，不复用已消费的批准，不补发请求。原始请求 ID、回执、扣费未知状态和 $0.10 预留保留。历史对账不阻塞 SYS-01 离线开发，也不能替代真实协议验收。

**已确认的兼容性边界，不是本次根因**：[Anthropic 官方 SDK 的 Messages `Usage` 类型](https://github.com/anthropics/anthropic-sdk-python/blob/main/src/anthropic/types/usage.py) 声明了 `speed`、`server_tool_use` 和 `output_tokens_details` 等可选字段；本候选会把这些键归类为未知字段。原回执未保留字段结构，不能证明 Sub2API 在这笔请求中返回了其中任何字段；也不能用官方类型替代该路由的实际计量或扣费证据。若该次日志仍在，只需提供关联的网关请求 ID、逐笔实际扣费，以及可用的脱敏 Usage 结构；无需响应正文或凭据。

**离线诊断修订（未用于实测）**：回执新增固定 `usage_faults` 分类；不记录未知字段名、字段值或正文。`X-Client-Request-Id` 仅在单值、字符安全且不包含凭据时记录，供 Sub2API 逐笔关联，不作身份或账单证明。沿用同一个严格计量验证器，不放宽字段、类型、缓存细分关系或阈值。`TestHaikuPreflightDiagnosesUsageStopWithoutStoringUnknownFields` 在旧实现上因缺诊断和关联 ID 失败，修订后通过；TLS 夹具断言只命中首笔、无第二笔预留、原异常 Usage 和账务未知状态保留。Haiku/旧入口硬锁定向 `go test -race` 与两个受影响包的 `go vet` 通过。此修订不能恢复已丢弃的首笔字段，也不构成 Gate B 或独立验收 PASS；没有再次执行。

---

## 附录 A — 历史存档：旧 DeepSeek 在线验证申请（已被上方规范请求取代，仅供审计）

> 以下为 Gate A 归档 `b840a8f0` 时点的旧申请原文，保留用于历史追溯；其状态、预算、参数与结论均**不再有效**，不得据此执行任何请求。当前唯一规范请求是上方 Haiku Preflight 申请。

# EXP-002-R — 独立 Provider 在线验证申请（Stage 1 解锁前置门禁）

> [!CAUTION]
> **当前状态：`BLOCKED_EXTERNAL_PREREQUISITES` ｜ `AllowPaidNetwork = false`（硬锁定） ｜ `NewAdmissionProxy` 真实上游硬返回 `ErrUntrustedUpstream`**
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
| **可信费用上限** | 未获证据；历史 `< $0.01 USD` 仅估算，不是上界，不可作为授权依据 |

### 6.2 立即停止条件（触发任一条即立刻终止并留存原始脱敏证据，绝不补发第 2 次或重试）

1. **HTTP / 网络异常**：连接失败、超时、非 `200` 状态码（4xx/429/5xx）或响应超过 `2 MiB`；
2. **协议 / 流式违约**：返回 `text/event-stream`、非法 JSON、缺失 `choices[0].message`、请求 1 的工具调用数不为 1 或工具名不是 `read_file`、非法工具 JSON 参数、**出现任何隐藏推理字段**（思考关闭后不应出现）；
3. **模型 / 路由违约**：响应缺失 `model`、`response.model != "deepseek-v4.1-flash"`、或既有 Sub2API 路由记录显示存在 fallback/非 1017 渠道；
4. **计量 / 账单异常**：缺失或非法 `usage.prompt_tokens` / `usage.completion_tokens`、出现计量契约不认识的 usage 键、`cached_tokens > prompt_tokens`、`reasoning_tokens > 0`（思考未关闭）、发现 `completion_tokens` 不受 `max_tokens` 约束且无明确可信上界、或无法在 Sub2API/上游账单中定位对应消费记录；
5. **凭据 / 边界异常**：任何凭据有暴露风险、或被要求新建/轮换/修改现有 Sub2API Key 配额权限；
6. **Owner 随时叫停**。
7. **请求 2 不完整**：须为 `finish_reason=stop`、非空公开文本且无工具调用。任何异常都停止，不发送第 3 笔。

### 6.3 执行方法（`OPUS-FINAL-PREFLIGHT-01` / `OPUS-FINAL-SANDBOX-04`）

完整操作手册：[`PROVIDER-PREFLIGHT-RUNBOOK.md`](PROVIDER-PREFLIGHT-RUNBOOK.md)。要点：

1. **执行器**：独立的最小程序 `internal/cogevo/cmd/exp002r-preflight`（源码随本申请提交审阅）。它不修改、不复用 `NewAdmissionProxy`、`AllowPaidNetwork` 或实验执行器的网络路径；`exp002r-runner` 仍没有 live 模式。
2. **真实入口硬锁**：v2 授权文件不能启用 CLI。候选仅在本地 TLS 夹具验证授权原文摘要、程序与候选身份、渠道、TLS、时效和可信费用字段绑定，以及独立于输出路径的单次认领、账务预留与停机。
3. **冻结配置**：`internal/cogevo/cmd/exp002r-preflight/preflight-config.json`（无默认值，拒绝重复键/未知字段/null）：2 次、并发 1、非流式、`max_tokens=256`、思考关闭、0 重试、无 fallback/恢复、超时 120 秒、响应上限 2 MiB；远端地址必须为 https，只有数字 loopback 允许 http。
4. **冻结字节与哈希**（集成分支，合并 sandbox 工具描述后用 `-print-frozen` 重新计算，`pins_match=true`）：
   - `request1_sha256 = b4c380a277281f880bb764e7ba89442c0ca7a9ec505520cfa97bcf6a393fcfab`（716 字节）
   - `template_sha256 = ae37f91125f93bcc5fd7ac85eba168231e931577d72cd5822e54ef6f1b945853`
   - `config_sha256 = ffb7b92215f22014aacf827c693938ffb325adc019733455efb30c474ed88009`
   - 请求 1 字节由 Stage 1 的 `BuildOpenAIChatRequest` 生成并按代理同一套计量白名单规范化；请求 2 = 请求 1 + 响应 1 的公开 assistant 消息 + 一条固定 `role:"tool"` 结果，发送前再次逐项核对模板。
5. **历史端点无豁免**：`http://127.0.0.1:18080` 仅作为离线配置历史锚点。须取得实际认证 TLS 端点与唯一渠道的可信证据，独立复验真实准入接线；不得临时直连。
6. **凭据**：当前 CLI 在读取凭据前拒绝。未来仅在独立准入和 Owner 授权后，可使用既有授权凭据，不改 Key。
7. **证据**：保留规范请求、白名单响应投影、有效数值 Usage、持久预留/结果；离线验证只证明证据内部一致性。
8. **本地测试证据**：上述行为只在本地 loopback/TLS 模拟服务上测试过（`preflight_test.go`、`cmd/exp002r-preflight/main_test.go`），**0 次真实 Provider 请求**。
9. **不是成本上界**：按 Owner D-3，预检结果不构成真实运行的可信成本上界。

---

## 7. 审批签字栏

- [ ] **Owner 单独批准真实 Preflight**：仅在可信端点/渠道与费用证据、真实准入接线及独立复验齐备后签发。绑定两个请求上界、配置/请求/模板 SHA-256、二进制 SHA-256、审定 Commit/Tree、TLS 身份和授权有效期；不得据此解锁完整 Stage 1。
