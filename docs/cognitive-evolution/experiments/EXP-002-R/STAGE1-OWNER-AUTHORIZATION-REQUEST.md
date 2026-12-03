# EXP-002-R Stage 1（20 题工程试点）Owner 书面授权申请（G4 — Stage 1 Final Admission 修订版）

> [!CAUTION]
> **当前准入状态：`EXP-002-R = NOT_READY` ｜ `AllowPaidNetwork = false`（硬锁定）**
> 本申请文件仅用于呈交双独立定向复验（Astra 工程准入复验 + Carbon 科学准入复验）及 Owner 书面审批。**在双独立定向复验签发 PASS 且 Owner 明确书面批准本申请前，绝不解锁 `AllowPaidNetwork`，绝不发起任何真实付费模型请求或连接 `:18080`。**
> 同时维持：`ID-10 = PRODUCTION_BLOCKER_OPEN`（`IDEP-P5-2`）、`COG-EXPERIENCE-STEP-DEADLOCK = OPEN`（`IDEP-P5-5`）、生产集成 = `BLOCKED`。

---

## 1. 精确代码与数据锚点

| 锚点项 | 精确值 |
|---|---|
| **准入修复实施分支** | `fix/exp002r-stage1-admission`（隔离工作树：`wt/exp002r-stage1-admission-fixes`） |
| **输入冻结基线 Commit / Tree** | `454253f663f0865b85023300c163af6533eb00ca` / `54104590654971719b32080f2604de05dcd4d9a6`（`research/eca-exp002r-readiness`，100% 未改） |
| **代码与修订工件完备 Commit SHA** | `ed98e95ca24d229c28c8f841de6307f6ec55dc37`（Batches A–G1：执行器/协议/预留代理/进程组/Seatbelt 沙箱/逻辑快照/14 项故障矩阵/新 20 题 Mock E2E 工件） |
| **代码与修订工件完备 Tree SHA** | `55d323d56f6096486ac498cfec63e4888d162c81` |
| **20 题冻结任务仓 `MANIFEST.sha256` 哈希** | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（`123/123` 文件未改，`shasum -a 256 -c` 100% 校验通过） |
| **新修订 Mock E2E 演练产物 SHA-256** | `41b88575a4b2ce2889f7134ca1ae350687379920e8bf553f8fce986879603a9a`（[`stage1-mock-e2e-drill-remediated.json`](stage1-mock-e2e-drill-remediated.json)；显式标注 `referenceFixtureDriven=true`，仅证工程链路，**不构成**真实模型收益证据；双次独立重跑 0 逻辑漂移） |
| **历史修复前 Mock E2E 工件（原样保留只读）** | `0738593965f0ceec72fd279cbc1d8f842237016852756a71f4c542fccd0d79d7`（[`stage1-mock-e2e-drill.json`](stage1-mock-e2e-drill.json)，CLI 硬拒绝覆盖） |
| **最终文档冻结交接包** | [`29-exp002r-stage1-admission-handoff.md`](../../29-exp002r-stage1-admission-handoff.md) 与 [`28-exp002r-stage1-admission-remediation-ledger.md`](../../28-exp002r-stage1-admission-remediation-ledger.md) |

---

## 2. 模型、Wire 协议与无 Fallback 契约（修复 `EXP002R-ADM-01`、`S1-F03`、`S1-F06`）

- **唯一固定模型**：`deepseek-v4.1-flash`（DeepSeek V4.1 Flash 1017；不使用 Claude；严禁任何自动降级/模型回退）。
  - **请求侧双锁**：`AdmissionProxy` 严格单键 JSON 解析（拒重复键与大小写折叠键）强校验 `request.model == "deepseek-v4.1-flash"`（不符返回 `HTTP 403 MODEL_LOCK_VIOLATION`）。
  - **响应侧双锁**：`AdmissionProxy` 与 `ParseOpenAIChatResponse` 强校验响应 JSON `response.model == "deepseek-v4.1-flash"`（不符返回 `HTTP 502 UPSTREAM_MODEL_MISMATCH` / `ErrModelMismatch` 并触发持久停机，**绝不允许静默模型回退**）。
- **标准 OpenAI Chat Completions Wire 协议（`internal/cogevo/exp002r/protocol_openai.go`）**：
  - 端点与模式：`POST /v1/chat/completions`，强制非流式 JSON **`stream: false`**（`stream: true` 在代理入口即 `HTTP 400 STREAMING_REQUEST_BLOCKED` 拦截；若上游意外返回 `text/event-stream` 则 `HTTP 502 STREAMING_USAGE_UNSUPPORTED` 并触发持久停机）。
  - 必填参数：`max_tokens` 须为显式正整数（固定 `2048`；缺失或越界由代理直接 `HTTP 400 MISSING_MAX_TOKENS_BOUND` 拒收，确保请求前可构造可信 Token 与美元费用保守上界）。
  - 固定采样与推理参数（三臂 100% 一致）：`temperature = 0.0`、`thinking_effort = "medium"`、`max_tokens = 2048`。
  - 工具声明与回传：标准 OpenAI `tools` JSON Schema（`type: "function"`, `function.name/description/parameters`；6 个三臂完全相同工具：`bash`, `edit_file`, `read_file`, `read_precedent`, `recall`, `write_file`）；历史消息严格遵守 `assistant.tool_calls`（`id`, `type="function"`, `function.name`, `function.arguments`）与后续 `role="tool"` + `tool_call_id` 精确配对；支持多工具调用与纯文本完成；严格解析 `choices[0].message`，缺失 `choices` 或非法工具 JSON 参数立即 fail-closed 为 `OutcomeProviderFailure`（绝不误判为正常完成）。
  - 隐藏推理剥离与依赖校验：响应中的 `reasoning_content` / `reasoning` 仅剥离计数、**绝不落盘、绝不进入 `ForkSnapshot`、绝不回传后续轮次**；若出现仅含隐藏推理且无任何可观察 `content` 或 `tool_calls` 的响应，立即以 `ErrHiddenReasoningProtocolDependency` fail-closed 报错并归为 `OutcomeProviderFailure`。
- **Provider 与凭据政策（Owner 2026-11-02）**：
  - **复用现有授权 Sub2API Key 与既有路由**；
  - **严禁**新建、轮换、修改任何现有 Key 的配额、过期时间或权限；严禁打印、落盘或泄露任何密钥；
  - 当前离线准入阶段 `AllowPaidNetwork = false`，`AdmissionProxy` 主动剥离 `Authorization` 头并硬拒连 `:18080` 及一切非回环地址。仅在双独立定向复验 PASS **且** Owner 书面批准本申请后，方可在显式授权变更中启用经批准的现有 Sub2API 路由对接。

---

## 3. 实验任务清单与盲法单因子设计（G3 + 修复 `S1-F01`、`EXP002R-ADM-02..04`）

- **队列属性**：`cohort = "stage1_engineering_pilot"`（`disjointFromTb2 = true`，`disjointFromStage2Holdout = true`，`zeroPiiAuthorized = true`）。20 题冻结内容 100% 未改（6 题适用先例 + 4 题相似症状异因 + 4 题已失效 v1 经验 + 3 题无相关先例 `S1-15..17` + 3 题误导/有毒先例 `S1-18..20`）。
- **纯可观察 $t^*$ 分叉与零额外开销弃权（`S1-F01` + `EXP002R-ADM-03`）**：
  - 彻底删除 `|| lpErr == lowerExp` 及 `spec.ExpectedErrorClass` 真值偷看；排除 `grep`/`diff`/`ls`/`git status` 等只读检查命令误触发 $t^*$；
  - 仅在预分叉阶段发生非只读域执行失败且基于**真实可观察失败输出**命中合法隔离先例时触发分叉（Mock 演练实测：`17/20` 题进入配对分叉；`3/20` 无相关先例题 `S1-15..17` 干净弃权为 `unmatched_no_precedent`）；
  - 未触发分叉任务（`forkless_task`、`unmatched_no_precedent`、`prefork_infra_error`）**严格产生 `0` 个实验臂、`0` 次分支请求、不进入配对统计分母 $N$**，并完整保留基线轨迹 `BaseSession` 与未触发原因。
- **单因子三臂定义与盲法目录脱敏（`EXP002R-ADM-02` + `EXP002R-ADM-04`）**：
  - 三臂工作区目录统一使用盲法槽位名 `slot_0`/`slot_1`/`slot_2`，且 `bash` 工具输出统一将宿主临时目录归一化为 `/workspace`，**绝不向模型暴露分组身份**；
  - `silent_control`（主对照）：零动态提示；主动 `recall` 与 `read_precedent` 工具三臂 100% 相同；
  - `inject_hint`（主治疗）：在 $t^*$ 注入 Locator-only `OriginCognitiveHint`，显式对齐 **`read_via=read_precedent`**，且 `diagnostic_class=` 严格取自真实可观察异常类（绝不使用 `spec.TaskID`）；
  - `placebo_hint`（次要机制敏感性对照）：逐字节等长中性占位信封，同时报告 `HintBytes` 与 `HintApproxTokens` 并显式声明 `equalBytesDoesNotImplyEqualTokens = true`。

---

## 4. 五层分离账务、保守美元费用硬上限与防失控安全门（修复 `S1-F04`、`S1-F06`）

> [!IMPORTANT]
> 本节严格遵循 Owner §6 与 §11，**将以下五层账务彻底分离、互不混用**，并明确给出可执行保守美元费用硬上限与计算依据：

| 账务层级 | Stage 1 工程试点硬上限 / 权威来源 | 强制执行机制 |
|---|---|---|
| **层 1：本地请求硬上限（分阶段份额独立强控）** | 总计 **`1,300`** = 预分叉 **`250`** + 分支 **`900`** + 恢复预留 **`150`**；单题 **`<= 85`**；单预分叉 `<= 10`；单分支 `<= 15`；单题恢复 `<= 2` 次×`15` 步 | `AdmissionProxy` 在放行上游前原子校验总上限、阶段份额、单题、单分支/恢复步数与 `X-Request-ID` 唯一性，超限直接 `HTTP 429`（0 上游拨号）。 |
| **层 2：本地 Token 硬上限（请求前原子保守预留）** | 全局 **`12,000,000`** Total Tokens；单分支 **`120,000`** Total Tokens | **先预留后拨号**：单请求保守预留上界 = `(len(canonicalBody) + 32) + max_tokens + ThinkingReserveTokens`；并发校验 `TotalTokens + InFlightReservedTokens + UncertainLockedTokens + reqReserve <= MaxTokens`，彻底消灭 Astra 实测的 `1000->1200` 并发超支。 |
| **层 3：Provider 响应已验证计费 Token** | 必填非负整数 `prompt_tokens` 与 `completion_tokens`；`TotalTokens = Prompt + Completion`；`cached_tokens <= prompt_tokens` 单列绝不双计 | 仅在完整 JSON 解析出合法 `prompt_tokens` 与 `completion_tokens` 后结算释放多余预留；缺失/null/部分/负值/仅 `total_tokens` 立即拒绝按零入账并触发持久停机。 |
| **层 4：供应商实际账单（`ACTUAL COST USD`）** | 本地恒标 **`UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`**；真实值**仅**以运行后授权 Sub2API / 上游账单记录为准 | 本地代理绝不将目录价估算或保守预留伪装为真实供应商账单。 |
| **层 5：保守美元费用预留硬上限（Stage 1 可执行安全熔断上限）** | **`$15.00 USD`**（按 **2× 参考目录价安全倍率**保守费率计算：**输入 `$0.56 / 1M`、输出 `$0.84 / 1M`**，无缓存折扣假设） | **计算依据**：参照 `https://models.dev/` DeepSeek V3/V4 Flash 公开参考价（输入 `$0.28 / 1M`、输出 `$0.42 / 1M`）乘以 **2× 保守安全系数**（`$0.56 / $0.84`），使 12M Token 全无缓存最坏输出估算约 `$8.0–$10.1 USD`，设定 **`$15.00 USD`** 作为请求前原子预留硬熔断上限（典型 20 题实际预计费用 `$0.60 – $2.50 USD`）。说明：此上限是针对 Stage 1 工程试点的防失控本地熔断护栏（回应 Astra `S1-F06` 与 Owner §6/§11），**不是已批准消费额度**，且不替代事后 Sub2API 真实账单对账。 |

### 4.1 不确定账务持久停机与重启恢复纪律（`S1-F04`）
1. 以下任一事件发生时，`AdmissionProxy` **立即锁定保守最坏预留（绝不按 0 计）并将 `Halted=true` 与原因持久化落盘（附带 SHA-256 状态校验和）**，后续所有请求返回 `HTTP 503 RUN_STOPPED`（`0` 上游拨号），**重启代理绝不自动清空停机标志**：
   - 响应缺失/非法/部分/仅 `total_tokens` 的 `usage`；
   - 响应超过 `2 MiB` 上限（`HTTP 502`，绝不静默截断返回 200）；
   - 意外流式响应或流式读取中断；
   - 上游 `HTTP 5xx`、连接错误或超时（`HTTP 504`，上游可能已计费）；
   - 结算阶段 `fsync`/落盘失败（返回 `HTTP 503 FINALIZE_PERSISTENCE_FAILED`，**绝不返回 200**）；
   - 响应实际计费 Token 超过保守预留并突破全局上限；
   - Owner 调用 `Stop()`（持久化至状态文件，重启仍保持停止）。
2. 启动加载状态文件时强校验 SHA-256 校验和、账本长度与 Token 汇总一致性、孤立 `.tmp` 文件、未决 `in_flight` 条目、0 字节/损坏 JSON 与跨重启调高上限——任一异常均返回 `ErrBudgetStateUncertain` 拒绝启动；跨重启调低上限则严格按更低新上限生效。

---

## 5. OS 内核级沙箱隔离、进程树清理与 7 类 ITT 结果分类（修复 `S1-F02`、`S1-F05`、`EXP002R-STAT-03`）

- **真实 OS 内核默认拒绝沙箱（`internal/cogevo/exp002r/sandbox.go`）**：
  - 采用 macOS Seatbelt（`/usr/bin/sandbox-exec`，`(version 1) (deny default)`），缺失则 fail-closed 拒绝运行（`ErrSandboxUnavailable`）；
  - **Agent `bash` 独立沙箱**：仅允许读写当前臂私有 `WorkspaceDir`、`ArmHomeDir` 与 `ArmTmpDir`，仅允许只读最小系统/Python/Git 运行时；内核级拒绝读取/列举/写入外部 `verifiers/`、`reference_patches/`、兄弟臂目录、代理状态与宿主 `/Users` 敏感文件；内核级 **`(deny network*)`** 阻断一切外网与 `127.0.0.1` 回环直连；文件工具额外拦截符号链接、硬链接（`nlink > 1`）与 `../` 逃逸；
  - **外部 Verifier 独立沙箱**：单独默认拒绝 Profile，仅只读目标工作区与单个 Verifier 脚本，仅可写私有 `TMPDIR`（**禁止修改被测工作区**），同样强制 **`(deny network*)`**。
- **独立进程组超时回收（`internal/cogevo/exp002r/procgroup.go`）**：
  - Agent `bash` 与外部 Verifier 均以 `Setpgid: true` 启动，显式管道有界读取（`256 KiB`），超时/取消/退出时 `syscall.Kill(-pgid, SIGKILL)` 彻底清剿子进程与全部孙进程，消除管道泄漏挂起（验证 20/20 题超时均精确返回 `verifier_timeout` 且 `0` 存活孙进程、`0` 超时后文件写入）。
- **冻结 7 类结果分类与严格 ITT 规则**：
  1. `verifier_passed`：`VerifierPassed=true, InfraIncomplete=false`；
  2. `verifier_failed`：`VerifierPassed=false, InfraIncomplete=false`（绝不重试）；
  3. `agent_arm_timeout`（单臂自身 900s 超时且父实验活跃）：`VerifierPassed=false, InfraIncomplete=false`（**按 ITT 计入失败、绝不从配对分母剔除**，修复 `EXP002R-STAT-03`）；
  4. `verifier_timeout`：`VerifierPassed=false, InfraIncomplete=true`（绝不误判为模型错答，修复 `S1-F05`）；
  5. `verifier_infra_error`：`VerifierPassed=false, InfraIncomplete=true`；
  6. `provider_failure`：`VerifierPassed=false, InfraIncomplete=true`；
  7. `experiment_interrupted`（Owner 叫停或父上下文取消）：`VerifierPassed=false, InfraIncomplete=true`。
- **原臂恢复绑定**：仅对经审计确认的上游/环境基础设施失败允许从**同一冻结 $t^*$ 快照与同一原始实验臂**发起独立恢复（`X-Exp-Tag: .../recovery/...` + `X-Recovery-Attempt: 1|2`，最多 2 次/题），保留原始失败账本与轨迹，**绝不跨臂替换或重试正常完成但未通过验证的模型失败**。

---

## 6. 统计边界与 Stage 2 显式延期（Owner §9、§11）

- **Stage 1（20 题）定位**：仅用于工程可行性、安全性、OS 隔离、协议一致性与计量/账单对账验证（`StatisticalClaimAllowed = false`，20 题理论无条件功效仅 `9.90%`），**严禁宣称认知收益显著性**，亦严禁回流复用至 Stage 2 留出集。
- **规范化逻辑快照可复现性（`S1-F07`）**：显式分离 `PreForkWorkspaceHash`、`PreForkFullSnapshotHash`（原始字节）与 `CanonicalLogicalSnapshotHash`（仅对明确白名单的 `unittest` 耗时行做规范化），并在报告中冻结 `nonDeterministicFieldsAllowlist`，20 题双次独立重跑实测 `0` 逻辑哈希与计量漂移。
- **显式延期至 Stage 2（本轮不扩建）**：
  - `EXP002R-STAT-01`：Stage 2 正式实验改用固定顺序层级门控（先主对比 $\alpha=0.05$，通过后再检次对比）；
  - `EXP002R-STAT-02`：Stage 2 独立校准生态先例分布与 L1/L2 门控；
  - `EXP002R-CORPUS-01`：Stage 2 另建真实多文件非微缩留出任务仓（$N=120 / 83.34\%$ 仅在 120 独立任务、$r_{\text{disc}} \ge 0.30$、$p_{\text{win}} \ge 0.75$ 与单主对比 $\alpha=0.05$ 前提下成立）。

---

## 7. 仍存在的限制与审批签字栏（`PENDING_DUAL_TARGETED_AUDIT_AND_OWNER_APPROVAL`）

- **持续公开的限制**：(1) 生产 `ID-10` 仍为 `PRODUCTION_BLOCKER_OPEN`（Stage 1 仅用隔离零 PII 合成先例）；(2) Core `COG-EXPERIENCE-STEP-DEADLOCK` 仍为 `OPEN`；(3) `stage1-mock-e2e-drill-remediated.json` 为参考夹具驱动工程演练（`referenceFixtureDriven=true`），不证明真实模型认知收益；(4) 上游服务端 KV 缓存热度与调度延迟不可本地冻结（通过随机臂顺序缓解）；(5) 在线 Sub2API 认证透传仅在双审 PASS 且 Owner 书面签批本申请后方可另行解锁。

- [ ] **Astra 6.1 定向复验（`S1-F01..S1-F07`）**：待复验签发
- [ ] **Gemini Carbon 定向复验（`EXP002R-ADM-01..04`、`EXP002R-STAT-03`、Stage 2 延期边界）**：待复验签发
- [ ] **Owner 书面批准解锁 Stage 1（20 题工程试点：`1,300` 请求 / `12M` Token / `$15.00 USD` 保守预留熔断护栏）**：待批准（批准前维持 `EXP-002-R = NOT_READY` 与 `AllowPaidNetwork = false`）
