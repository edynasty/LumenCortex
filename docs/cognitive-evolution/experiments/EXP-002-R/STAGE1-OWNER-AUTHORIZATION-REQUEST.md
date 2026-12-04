# EXP-002-R Stage 1（20 题工程试点）Owner 书面授权申请（G4 — Final Local Admission Closure 版）

> **现行范围：** [§0 是 20 题 Haiku 试点的当前审批草案](#0-现行拟签范围未授权)；其余各节保留 Gate A 历史基线，不能用来启动 Haiku。Preflight 的 D-3 有限例外仅覆盖已授权的最多两笔合成请求，不延伸至 SYS-01 或 Stage 1。

> [!CAUTION]
> **当前准入状态：`EXP-002-R = NOT_READY` ｜ `AllowPaidNetwork = false`（硬锁定） ｜ `NewAdmissionProxy` 真实上游返回 `ErrUntrustedUpstream`**
> **当前状态：**[Gate A 本地工程及 Carbon 科学准入已签发](../../35-exp002r-gate-a-final-acceptance.md)，不构成本申请的在线或支出授权。
> 在 [Gate B](../../36-exp002r-provider-admission-prerequisites.md) 单独获批并完成验证、`OPUS-FINAL-SYS-01`（G4 3b）独立验收、且 Owner 书面批准本试点前，**Stage 1 不解锁 `AllowPaidNetwork`，不发起真实付费请求**。Gate B 经单独授权的最多两笔请求不使用 Stage 1 live runner；历史明文 `:18080` 不是已批准的端点。
>
> 同时持续维持：`ID-10 = PRODUCTION_BLOCKER_OPEN`（`IDEP-P5-2`）、`COG-EXPERIENCE-STEP-DEADLOCK = OPEN`（`IDEP-P5-5`）、生产集成 = `BLOCKED`。

## 0. 现行拟签范围（未授权）

**状态：审批草案已备；未提交签发。** Haiku Preflight 首笔因 Usage 校验失败停机，未发第二笔，实际扣费待对账。按 Owner 最新决定，历史对账不阻塞 SYS-01 离线实现和定向验证；真实协议未通过，不解锁 Stage 1，也不补发或重批旧请求。见 [Gate B 原始回执](PROVIDER-ONLINE-VALIDATION-REQUEST.md#8-独立复验与当前执行状态)。

| 签发时须绑定 | 当前草案与验收条件 |
|---|---|
| 候选和运行身份 | [Gate A](../../35-exp002r-gate-a-final-acceptance.md) 继续冻结。绑定独立复验通过的 SYS-01 Commit、Tree、执行程序 SHA-256、一次性 RunID、配置摘要和授权窗口；当前均未签发。 |
| 任务与设计 | 只运行 `S1-01`–`S1-20` 冻结队列一次；[123 项任务仓清单](stage1-corpus/MANIFEST.sha256)。沿用预注册的分叉纳入、$t^*$、三臂、Verifier、ITT 和主终点（`inject_hint` 对 `silent_control`）；`placebo_hint` 仅作次要诊断。不增加对照运行、不从缓存指标推断认知收益。 |
| Provider 与对称性 | 固定 `combo/claude-haiku-5-5`，端点、非流式 Messages 参数和响应模型约定以 Gate B 实测和 SYS-01 候选为准；显式关闭 thinking，无客户端重试或 fallback，复用现有普通推理 Key。预分叉与三臂固定同一模型、工具权限、缓存策略与预算规则；未知的网关内部行为如实记录，不把回显当成上游身份认证。 |
| 拟定请求范围 | 不扩大本地历史护栏：单题预分叉最多 10 笔，分叉后每臂最多 15 笔、最多三臂。按 20 题和该步数约束推得最多 `20 × (10 + 3 × 15) = 1,100` 笔客户端请求；不是实际请求数或供应商尝试数。历史全局 `1,300` 包含禁止使用的恢复预留，不能当作可用额度。最终客户端请求上限单独写入 G4 授权。 |
| 拟定预算与停止 | 历史 `12M` Token／`$15.00` 仅作本地护栏参照，不是 Haiku 的已批准预算或供应商硬上限。提交时填写实际请求计量、预留、逐笔/累计预算、适用的计费依据及不确定账务停止规则。未知、超报或持久化失败时锁定预留并停机；不补发、不恢复，保留未运行任务/臂及原因。Preflight 的 `$0.10`/笔、`$0.20` 合计例外不沿用。 |
| 报告及验收 | 按任务、实验臂、请求 ID 分别记录成功/失败、时间、非缓存输入、缓存读取、缓存写入、输出、合计 Token 和逐笔实际扣费；区分冷启动、热缓存、分叉首轮与后续轮次。缺失维度及不可归属扣费保持未知。缓存命中用供应商读取 Token ÷ 完整输入 Token，并同时列绝对非缓存输入和总输入；98% 是优化目标，不是准入条件。`StatisticalClaimAllowed=false`，不宣称统计显著性。 |

**在线签发顺序：** 真实协议和计量兼容 → SYS-01 真实准入差量定向复验 → Owner 单独批准实际请求范围、费用预算及正式执行。历史账单待对账不阻塞离线工作。此前保持 `SYS-01=OPEN_HARD_LOCKED`、`EXP-002-R=NOT_READY`、`AllowPaidNetwork=false`，Stage 1 禁用恢复，生产集成 `BLOCKED`。

### 0.1 SYS-01 离线验证

本地夹具使用数值回环 HTTPS、固定证书和合成凭据，完整经过 Stage 1 执行器、请求预留、原生 Messages 工具往返、持久结算和三臂报告。请求固定为 `combo/claude-haiku-5-5`、非流式、显式关闭 thinking、输出上限 2,048；不读取真实凭据，不接受远程端点，无 CLI 付费入口。原子账本在发送前记录预留，异常回包及不具结算权威的 HTTP 错误保留预留并停止。分开报告非缓存输入、缓存读、缓存写、输出和本地估算；夹具预算不是供应商限额，夹具命中也不是上游缓存证据。

**离线实证（实施者自验）**：`TestStage1HaikuOfflinePairedFork` 完成冻结 20 题队列，夹具触发 1 次符合协议的分叉、覆盖全部三臂；实际收到 23 笔回环请求，与落盘账本逐笔一致。结算为 2,300 非缓存输入、1,610 缓存读取、690 缓存写入、575 输出，合计 5,175 Token，实际扣费仍标未知。夹具同时验证首笔缺失或错误 Usage、超报、429/500 携带 Usage、模型失配、私有块及重定向均不重放；落盘失败时保留停机或事务护栏；全局停机时明确列出 19 道未启动任务。Haiku、预算持久化、Lifecycle 和原 Preflight 锁的定向 `go test -race`、受影响包的 `go vet`、任务仓 SHA-256 123/123 均通过；构建的 Stage 1 CLI 拒绝 `-mode=live`。此处不签发独立验收。

该路径不改分叉定义、任务仓、ITT 或历史工件。真实 Usage 兼容、正式授权和独立在线准入仍未签发；本节不授权补发历史 Preflight。

---

## 1. 精确代码与数据锚点

当前 Gate A 的最终 Commit/Tree、冻结代码及 v5 锚点见 [35 §§1–2](../../35-exp002r-gate-a-final-acceptance.md)。下表列前轮本地收尾及 v4 的历史锚点，不是未来获准的 live 候选。

| 锚点项 | 精确值 |
|---|---|
| **最终本地收尾实施分支** | `fix/exp002r-final-local-closure`（隔离工作树：`wt/exp002r-final-local-closure`） |
| **输入冻结基线 Commit / Tree** | `d6ec6de509a65196fb64242b803097826068900f` / `e0c6aa03f3da97ee90d469d9c7c9fa4ccc56cc1f`（`fix/exp002r-stage1-astra-findings`，100% 未改） |
| **代码修订完备 Commit / Tree** | `1f04ee6937b5498a47eb5d6aef33e2e68345888d` / `f8e6fc402a09e43b573de14b01aa674c110c1bcb`（包含 `RV-01` `7a1762c5`、`RV-02` `e9a53c5d`、协议口径与单进程工具描述同步 + 确定性启动屏障超时测试 `1f04ee69`） |
| **代码 + v4 工件完备 Commit / Tree** | `97226f4a22d029501d470b4031851f72b9bf70a7` / `a740d5756d013fce7e28c8e2f9df3ea4a4049e0d` |
| **20 题冻结任务仓 `MANIFEST.sha256` 哈希** | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（`123/123` 文件原样未改，`shasum -a 256 -c` 100% 通过） |
| **最新 v4 20 题 Mock E2E 双次重放产物** | `v4-a` = `0bab5321b81dde23251d5731b4872f9d457c42e3f5ab3a8772d1f4f055827d1e`（[`stage1-mock-e2e-v4-a.json`](final-local-closure/stage1-mock-e2e-v4-a.json)）；`v4-b` = `42364e98b657ccc50b023f13a7da71c8af9e194fe22f4d54cc643d40975fa835`（[`stage1-mock-e2e-v4-b.json`](final-local-closure/stage1-mock-e2e-v4-b.json)）；去除 `effectiveTimeMs` 后 `v4-a == v4-b` 零漂移；显式标注 `referenceFixtureDriven=true`，仅证工程链路，**绝不构成真实模型认知收益证明** |
| **v3 vs v4 差分报告 SHA-256** | `0e501f7455e58b67dc1d7b650778bed631b78b435a405aa111e1740edca16fc5`（[`v3-vs-v4-diff.json`](final-local-closure/v3-vs-v4-diff.json)；20/17/3/51/246/293,869 全不变，17/17 完整与逻辑快照哈希因绑定 `ToolSchemasSHA256` 与更新 `bash` 单进程说明而预期变更） |
| **全部历史冻结工件（100% 原样只读保留）** | `v3-a`（`f697b947...`）、`v3-b`、`stage1-mock-e2e-drill-remediated.json`（`41b88575...`）、`stage1-mock-e2e-drill.json`（`07385939...`）、`offline-dry-run-phase7/6/5.json`（均未改动，CLI `O_EXCL` 拒覆盖） |
| **收尾台账、双审交接与前置在线验证申请** | [`31-exp002r-final-local-closure-ledger.md`](../../31-exp002r-final-local-closure-ledger.md) · [`32-exp002r-final-local-closure-handoff.md`](../../32-exp002r-final-local-closure-handoff.md) · [`PROVIDER-ONLINE-VALIDATION-REQUEST.md`](PROVIDER-ONLINE-VALIDATION-REQUEST.md) |

---

## 2. 模型、Wire 协议与无 Fallback 契约

- **唯一固定模型**：`deepseek-v4.1-flash`（DeepSeek V4.1 Flash 1017；不使用 Claude；严禁任何自动降级/模型回退）。
  - **请求侧双锁**：`AdmissionProxy` 严格单键 JSON 解析（拒重复键与大小写折叠键）强校验 `request.model == "deepseek-v4.1-flash"`（不符返回 `HTTP 403 MODEL_LOCK_VIOLATION`）。
  - **响应侧双锁**：`AdmissionProxy` 与 `ParseOpenAIChatResponse` 强校验响应 JSON **存在且精确等于** `response.model == "deepseek-v4.1-flash"`（缺失或不符均拒绝并返回 `HTTP 502 UPSTREAM_MODEL_MISMATCH` / `ErrModelMismatch`，触发持久停机）。
- **标准 OpenAI Chat Completions Wire 协议（`internal/cogevo/exp002r/protocol_openai.go`）**：
  - 端点与模式：`POST /v1/chat/completions`，强制非流式 JSON **`stream: false`**（`stream: true` 入口 `HTTP 400` 拦截；意外 SSE 响应 `HTTP 502` 并持久停机）。
  - 必填参数（Owner D-1，`OPUS-FINAL-SANDBOX-03/04`）：唯一 `Stage1ModelConfig()` = `model = "deepseek-v4.1-flash"`、`temperature = 0`、`thinking = {"type":"disabled"}`、`max_tokens = 2048`，三臂相同；**不携带任何 effort 字段**。请求构造器不再填充默认值，拒绝空模型、非 `disabled` 的思考设置和 `max_tokens <= 0`；计量白名单只放行 `thinking` 的这一个精确取值（其他取值 `UNSUPPORTED_THINKING_MODE`，任何 effort 字段 `UNSUPPORTED_REQUEST_FIELD`，带 `tools` 却缺 `thinking` 为 `THINKING_MODE_NOT_DISABLED`）。**非思考模式的 Stage 1 结果不得与 TB2 思考模式结果直接比较。** 在线验证预检使用同一构造器，只把 `max_tokens` 改为 `256`、只带 `read_file` 一个工具（见在线验证申请 §6.3）。
  - 工具声明与公开轮边界：标准 OpenAI `tools` JSON Schema（6 个三臂 100% 相同工具：`bash`, `edit_file`, `read_file`, `read_precedent`, `recall`, `write_file`）。`bash` 描述告知 Stage 1 单进程限制（`EXP002R-REG-OBS-01`），并按 `OPUS-FINAL-SANDBOX-02` 修订：不再声称 cwd 为不存在的 `/workspace`，说明使用相对工作区根目录的路径；补充 `||`、普通命令上的重定向、`$(...)`/反引号、子 shell、嵌套 shell、`xargs`、`/usr/bin` 开发者工具包装器（`git`/`make`）均被拒绝，以及 `exec cmd 2>&1` 可用。`ToolSchemasSHA256` = `dc90ef97486a91967f7a8233f522fd545691a6e9d4f422b44df29e142a96adbc`（原 `c58083f8…b007`），经加密绑定进 `ForkSnapshot`；响应错误/成功/流/解码全路径统一字段白名单投影，防止错误正文或隐藏推理泄漏。
  - 隐藏推理：思考已关闭，正常响应不应含隐藏推理字段。若仍出现，`reasoning_content` / `reasoning` / 别名仅做结构剥离、**绝不落盘、绝不进入 `ForkSnapshot`、绝不回传**，并逐臂计数；仅含隐藏推理而无公开 `content` 或 `tool_calls` 的响应以 `ErrHiddenReasoningProtocolDependency` 立即 fail-closed 拒收。
- **Provider 与凭据政策（Owner 2026-11-02）**：
  - **复用现有授权 Sub2API Key 与既有路由**；
  - **严禁**新建、轮换、修改任何现有 Key 的配额、过期时间或权限；严禁打印、落盘或泄露任何密钥；
  - 当前离线收尾阶段维持 `AllowPaidNetwork = false` 且 `NewAdmissionProxy` 对真实上游硬返回 `ErrUntrustedUpstream`。须先完成 [`PROVIDER-ONLINE-VALIDATION-REQUEST.md`](PROVIDER-ONLINE-VALIDATION-REQUEST.md) 独立在线验证并获本申请书面批准，方可解封真实上游接入。

---

## 3. 实验任务清单、完整公开工具轮 $t^*$ 与盲法单因子设计

- **队列属性**：`cohort = "stage1_engineering_pilot"`（`disjointFromTb2 = true`，`disjointFromStage2Holdout = true`，`zeroPiiAuthorized = true`）。20 题冻结内容 100% 未改（6 题适用先例 + 4 题相似症状异因 + 4 题已失效 v1 经验 + 3 题无相关先例 `S1-15..17` + 3 题误导/有毒先例 `S1-18..20`）。
- **纯可观察完整公开工具调用轮 $t^*$ 与零开销弃权（`EXP002R-REG-DOC-01`、`A01`）**：
  - **$t^*$ 精确定义**：预分叉基线流（步数 $t \in [1, 10]$）中，**包含首次合格领域执行失败的完整公开工具调用轮结束时刻**；多工具调用轮必须按序执行完该轮全部合法工具调用并写入全部对应 `tool_call_id` 结果后才在轮次边界冻结快照，绝不产生半截工具轮、重复 ID 或伪造结果。“合格领域执行失败”在实现上精确等于：非只读 `bash` 调用且可信结构化 `Disposition == domain_failure`（`OPUS-FINAL-SANDBOX-01`）；单进程策略拒绝、启动/基础设施失败、超时、取消、截断输出与不支持的调用都不参与 $t^*$ 与先例匹配，三臂与预分叉同一规则。残余限制见协议 §1.2 第 5 项。
  - 严禁偷看 `spec.ExpectedErrorClass` 真值，排除只读检查命令误触发；Mock v4 双次独立重放确认 `17/20` 进入配对分叉、`3/20`（`S1-15..17`）干净弃权为 `unmatched_no_precedent`（`0` 臂、`0` 分支请求，不入配对分母）。
- **快照恢复前零副作用契约（`RV-01`）**：
  - `RestoreForkSnapshotToArm` 在**创建任何目标目录、复制 `.git` 或写入任何文件之前**，强制核验：(1) 当前可信运行环境指纹一致且非空/非全零；(2) `ValidateCompleteObservableHistory`（完整工具调用轮、所有 `tool_call_id` 一一对应且无重复）；(3) 全部冻结文件内容 SHA-256、`PreForkWorkspaceHash`、`PreForkConvPrefixHash`、`SystemPromptSHA256`、`ToolSchemasSHA256`、`PreForkFullSnapshotHash`、`CanonicalLogicalSnapshotHash` 一致。任一失败零副作用拒绝。
- **单因子三臂与盲法脱敏**：
  - 三臂工作区目录名统一为盲法槽位 `slot_0`/`slot_1`/`slot_2`；Verifier 回溯中统一显示为 `/workspace`（工具描述说明该目录不存在、应使用相对路径）；`silent_control`（主对照）零动态提示；`inject_hint`（主治疗）在 $t^*$ 注入 Locator-only `OriginCognitiveHint`（`read_via=read_precedent`，真实可观察异常类）；`placebo_hint`（次要敏感性对照）注入逐字节等长中性占位信封并显式标注 `equalBytesDoesNotImplyEqualTokens = true`。占位信封自带 `placebo` 字样，削弱了次要对比的盲法（`OPUS-FINAL-LIFECYCLE-05`，Stage 1 不下结论、保持不改，Stage 2 改用中性标签）。
- **宿主 Git 控制平面隔离（`OPUS-FINAL-SNAPSHOT-01/02`）**：快照捕获、恢复与臂后查询中的宿主 git 只在临时 `GIT_DIR`（恒定宿主配置、只复制数据）上运行；`.git` 内的链接、特殊文件与控制文件 fail-closed，不复制到各臂；Agent 文件工具与 Seatbelt 均拒写 `.git`。

---

## 4. 分离账务、本地保守预留阈值（非供应商账单硬限）与持久停机透传（`A07/A08/A11/A14` + `RV-02`）

> [!IMPORTANT]
> 本节严格遵循 Owner 规则并诚实披露边界：**`$15.00 USD` 仅为本地保守预留熔断阈值（`LocalCostThresholdUSD`），不是经过认证的供应商美元账单硬上限**（`SupplierBillCapVerified = false`，`ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`）。

| 账务维度 | Stage 1 本地工程护栏 / 权威来源 | 强制执行与报告透传机制 |
|---|---|---|
| **1. 本地请求硬上限** | 总计 **`1,300`** = 预分叉 `250` + 分支 `900` + 恢复预留 `150`（**Stage 1 禁用恢复，保留不挪用**）；单题 `<= 85`；单预分叉 `<= 10`；单分支 `<= 15` | 放行上游前原子校验，超限 `HTTP 429`（`0` 拨号）；任何 `recovery` 请求在 Stage 1 一律返回 `HTTP 403 RECOVERY_DISABLED`。 |
| **2. 本地 Token 预留上限** | 全局 **`12,000,000`** Total Tokens；单分支 **`120,000`** Total Tokens | 请求前原子预留并在在途集合中锁定；`NewAdmissionProxy` 对真实上游默认返回 `ErrUntrustedUpstream`，直到在独立在线验证中建立可信最坏 Token 上界依据前绝不放行真实上游。 |
| **3. 已验证计费 Token（结算层）** | 响应必填非负整数 `prompt_tokens`、`completion_tokens`；`TotalTokens = Prompt + Completion`；`cached_tokens <= prompt_tokens` 单列不双计 | 导出为报告 `ProxyTotalTokens` / `ProxySettledEstCostUSD`；缺失/非法/部分/仅 `total_tokens` 拒绝按零入账并立即锁定预留持久停机。 |
| **4. 未确定锁定与超报审计层（`RV-02`）** | 单独导出 `ProxyHalted`、`ProxyHaltReason`、`ProxyUncertainLockedTokens`、`ProxyUncertainLockedCostUSD`、`ProxyObservedOverrunTokens` | 上游**不含合法范围内 usage 的** 429/5xx、超时、截断、非法 usage 或超报用量发生时，立即持久化 `Halted=true` 与原因（重启不清空），**并在最终 `PairedForkRunReport` 中完整显式暴露**；超报可观测用量单独记入 `ProxyObservedOverrunTokens`，既不静默按 0 处理，也不与结算或未确定锁定混计/双计。**带合法范围内 usage 的 429/5xx** 按该 usage 结算、记为 `upstream_error`、**不停机**，对应臂记为 `provider_failure`（基础设施不完整）（`OPUS-FINAL-BUDGET-02`，与 `TestOpusFinalBudget_Holds_ErrorAndInvalidUsageMatrix` 的 `429_with_usage`/`503_with_usage` 一致）。 |
| **5. 供应商实际账单（`ACTUAL COST USD`）与本地 `$15.00 USD` 阈值** | 本地恒标 `ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`、`SupplierBillCapVerified = false`；本地保守预留阈值 **`$15.00 USD`**（基于 `models.dev` 参考价 2× 保守费率 `$0.56/$0.84 / 1M`） | `$15.00 USD` 仅为本地防失控预留熔断阈值（不是已批准消费额度，亦不能证明供应商侧账单必 `<= $15`）；真实 `ACTUAL COST USD` **唯一**以运行后授权 Sub2API / 上游账单对账记录为准。 |
| **6. 实验身份与账本持久性（`OPUS-FINAL-BUDGET-01`）** | 每个实验在账本之外有不可变身份锚点：创建记录（`exp002r-experiment-creation-v1`：RunID、Stage、计量版本、上游 ID、账本路径、预算配置 SHA-256、授权引用 SHA-256）先以 `O_EXCL` + `fsync` 写入，首个账本镜像持久化后再写完成记录；授权引用一经使用即被占用 | 运营运行必须显式 `-state-root <目录> -run-id <ID> -experiment create|resume`：`create` 拒绝任何曾记录过的 RunID、已占用的账本路径和已用过的授权引用；`resume` 拒绝未知、配置不一致、未完成创建或已停机的实验。缺失或截断的账本、半完成的创建、不可读的注册表一律 fail-closed（`ErrBudgetStateUncertain`），不会因为删掉可变账本而重置预算或停机状态。不带 `-state-root` 的 Mock 演练使用临时目录并在报告 `proxyLedgerScope` 中标为 `EPHEMERAL_MOCK_DRILL`（预算不跨调用持久）。信任模型：这些记录是 Owner 自持的普通文件，防的是崩溃、重跑、临时目录清理、新运行目录、操作失误和部分持久化，**不防**拥有完整写权限且有意重写全部记录的主体。 |
| **7. 报告与退出码（`OPUS-FINAL-BUDGET-03`）** | 报告新增 `ProxyObservedOverrunCostUSD`（按本地最坏费率对 `ProxyObservedOverrunTokens` 估价，**不是账单**）与 `ProxyUnconfirmedRequests`（已放行但用量未确认的请求数） | 代理停机时，runner 先写出报告作为证据，再以非零状态退出；停机的运行不会被当作成功。 |

> **Owner D-3（2026-12-04）与本地前置 `OPUS-FINAL-SYS-01`**：真实上游运行路径在代码中尚不存在（`NewAdmissionProxy` 无条件拒绝；计量契约只有 `loopback-fixture-v1` 与 `research-mock-v1`；代理只支持明文 HTTP、不带认证头；runner 没有 live 模式）。因此在申请第 4 项签字前，还须**本地**完成：真实计量契约版本（把在线验证得到的 A/B 依据写成代码）、带认证的 TLS 上游传输、执行器 live 模式与 Key 处理（只读引用，不打印、不落盘），以及跨重启持久账本对账，并经独立审核；签字绑定该审核过的提交 SHA。live 路径必须同时给出可信成本上界依据（供应商侧硬限，或经验证的最坏 Token 上界），否则 `ErrUntrustedUpstream` 不得解除。在此之前，第 4 项不可签。

---

## 5. OS 内核级沙箱、Stage 1 单进程限制与 13 类精确结果/ITT 分类

- **macOS Seatbelt 内核级默认拒绝沙箱与明示 FD/作业核验（`A09/A10`）**：
  - Agent `bash` 与外部 Verifier 均在 `(version 1) (deny default)` + `(deny network*)` 独立 Profile 下执行；显式关闭无关继承 FD 并核验私有启动凭证与确切 PID 退出/清空；
  - **正式登记限制 `EXP002R-LIMIT-SINGLEPROC`**：Stage 1 沙箱策略为**单进程执行模型**——允许同进程多线程（Python `threading` / `unittest`），内核级拒绝派生子进程、管道 `|`、后台任务 `&`、复合链 `&&`/`;` 与 `git` 子进程。该限制已显式写入模型可见 `bash` 工具描述（`EXP002R-REG-OBS-01`），确保三臂对称知情；**绝不将此 Stage 1 策略外推为通用多进程 Agent 沙箱认证**。
- **13 类 `OutcomeCategory` 与严格 ITT 纪律（`A05/A06` + `EXP002R-STAT-03`；Opus 最终审查后由 12 类增至 13 类）**：
  - **有效模型/ITT 结局（`InfraIncomplete = false`）**：`verifier_passed`、`verifier_failed`、`model_failure`、`agent_arm_timeout`（单臂自身 900s 超时按 ITT 计为失败，不剔除分母；截止不取消在途请求，响应结算后不再执行其工具调用，单臂超出 900s 的上界为一个单请求超时 120s，`OPUS-FINAL-LIFECYCLE-01`）。停止原因 `max_branch_steps_reached` 与 `branch_token_budget_exhausted`（代理本地分支 Token 上限，`OPUS-FINAL-LIFECYCLE-02`）都运行 Verifier，结局按 Verifier 计入 ITT；
  - **基础设施不完整（`InfraIncomplete = true`，绝不误判为模型错答）**：`verifier_timeout`、`verifier_crash`、`verifier_signal_termination`、`sandbox_profile_failure`、`infrastructure_failure`、`provider_failure`、`experiment_interrupted`、`unknown_outcome`、`run_budget_exhausted`（运行级预算上限拒绝，新增）；
  - **运行级停止（`OPUS-FINAL-LIFECYCLE-01/04`）**：只有计费无法确认、预算状态不可信、主动停止、运行级预算上限会停止整个运行（另有操作中断与 harness 错误）；停止后 `runStatus = halted_incomplete`，`tasksNotAttempted` / `armsNotRun` 逐项列出，runner 非零退出；**不完整运行不得作为 Stage 1 试点结果**。
- **Stage 1 禁用恢复（方案 B，`A11`）**：Stage 1 工程试点不执行自动或手动臂恢复；任何基础设施不完整分叉完整留存原始记录并计入 Complete-Pair 与 Worst-Case ITT 敏感性边界。

---

## 6. 统计边界与 Stage 2 显式延期

- **Stage 1（20 题）定位**：仅用于工程可执行性、安全隔离、协议一致性与计量/真实账单对账验证（`StatisticalClaimAllowed = false`，20 题理论无条件功效仅 `9.90%`），**严禁宣称认知收益显著性**，亦严禁回流至 Stage 2 留出集。
- **零正则归并快照身份（`A12/A13` + `RV-01`）**：同时导出 `PreForkWorkspaceHash`、`PreForkConvPrefixHash`、`SystemPromptSHA256`、`ToolSchemasSHA256`、`EnvironmentFingerprint`、`PreForkFullSnapshotHash` 与 `CanonicalLogicalSnapshotHash`，对用户可见公开文本零正则抹除；仅锁定当前运行环境可复现性，不宣称跨解释器/跨平台零漂移。
- **显式延期至 Stage 2（本轮不扩建）**：`EXP002R-STAT-01`（固定顺序层级门控）、`EXP002R-STAT-02`（生态先例分布与 L1/L2 独立校准）、`EXP002R-CORPUS-01`（真实多文件非微缩独立留出任务仓，$N=120 / 83.34\%$ 适用五项前提）、以及 Stage 2 受控恢复契约。

---

## 7. 公开限制与四阶段审批签字栏（`PENDING_GATE_B_SYS01_AND_OWNER_G4`）

- **持续公开的限制**：
  1. 生产 `ID-10` 保持 `PRODUCTION_BLOCKER_OPEN`（Stage 1 仅用隔离零 PII 合成先例）；Core `COG-EXPERIENCE-STEP-DEADLOCK` 保持 `OPEN`；生产集成保持 `BLOCKED`；
  2. `stage1-mock-e2e-v4-a/b.json` 为参考夹具驱动工程演练（`referenceFixtureDriven=true`），**绝不证明真实模型认知收益**；
  3. Stage 1 沙箱受 **`EXP002R-LIMIT-SINGLEPROC`** 单进程模型约束，不是通用多进程隔离证明；
  4. 本地 `$15.00 USD` 仅为预留熔断阈值，**不是**供应商账单硬上限；在完成独立在线验证前，`NewAdmissionProxy` 维持 `ErrUntrustedUpstream` 硬拒发。
  5. Stage 1 关闭思考模式（Owner D-1），结果不得与 TB2 思考模式结果直接比较；
  6. `.git` 备份未做哈希绑定；外部程序内部被内核拒绝的操作仍记为 `domain_failure`（协议 §1.2 第 5 项）；`placebo_hint` 信封自带 `placebo` 字样（`OPUS-FINAL-LIFECYCLE-05`，延期至 Stage 2）。

- [ ] **1. Astra 最终定向复验（`RV-01`、`RV-02`、`batch_d` 启动屏障、协议口径与 v4 重放）**：待复验签发
- [ ] **2. Gemini Carbon 最终定向复验（`EXP002R-REG-DOC-01`、`EXP002R-REG-OBS-01`、`EXP002R-LIMIT-SINGLEPROC`、G4 与在线验证边界）**：待复验签发
- [ ] **3. Owner 书面批准前置独立验证 [`PROVIDER-ONLINE-VALIDATION-REQUEST.md`](PROVIDER-ONLINE-VALIDATION-REQUEST.md)（最多 2 次非敏感短请求）并核验结果**：待批准
- [ ] **4. Owner 书面批准解锁 Stage 1（20 题工程试点：`1,300` 请求 / `12M` 本地 Token 护栏 / `$15.00 USD` 本地预留阈值；Stage 1 禁用恢复）**：待批准（全部完成前维持 `EXP-002-R = NOT_READY` 与 `AllowPaidNetwork = false`）

**Opus 最终系统审查（2026-12-04，`ae94b2b9`）后新增的门禁**：上面第 1、2 项是对 `dc4d48ee` 的历史复验，保持原样；它们不覆盖本轮修复。本轮修复分支的处置见 [33](../33-exp002r-opus-final-findings-disposition-ledger.md)，按以下顺序推进：

- [x] **1a. 独立工程复验**：Sol 前轮独立复验 19 项与 Astra 矩阵；Opus、Neon 对同一最终候选完成定向复验，Owner 接受 Gate A（精确锚点及独立签发见 [35](../../35-exp002r-gate-a-final-acceptance.md)）。
- [x] **2a. Gemini Carbon 受影响科学协议定向复验**：`22feeeed` 签发 `STAGE1_SCIENTIFIC_ADMISSION = PASS`，相关实现与工件未被后续修复改变，见 [35](../../35-exp002r-gate-a-final-acceptance.md)。
- [ ] **3a. Gate B 单独在线验证完成**：一次性授权已消费；首笔 Usage 校验失败，未发第二笔，实际扣费待核。不补发，不解锁 Stage 1。见 [实测与账务证据](PROVIDER-ONLINE-VALIDATION-REQUEST.md#8-独立复验与当前执行状态)。
- [ ] **3b. `OPUS-FINAL-SYS-01` 真实准入路径与独立审核**：回环离线路径及自验见 §0.1；真实接线未启用，正式签字仍须绑定独立审核过的提交 SHA。
- [ ] 第 4 项只能在 1a、2a、3a、3b 都完成后签署。
