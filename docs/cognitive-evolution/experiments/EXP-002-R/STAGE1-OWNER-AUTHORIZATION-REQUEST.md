# EXP-002-R Stage 1（20 题工程试点）Owner 书面授权申请（G4）

> [!CAUTION]
> **当前准入状态：`EXP-002-R = NOT_READY` ｜ `AllowPaidNetwork = false`（硬锁定）**
> 本申请文件仅用于呈交双独立审核（Astra 工程与科学有效性审核 + Carbon 实验理论有效性审核）及 Owner 书面审批。**在双独立审核签发 PASS 且 Owner 明确书面批准本申请前，绝不解锁 `AllowPaidNetwork`，绝不发起任何真实付费模型请求或连接 `:18080`。**

---

## 1. 精确代码与数据锚点

| 锚点项 | 精确值 |
|---|---|
| **实施分支** | `research/eca-exp002r-readiness`（Worktree：`wt/eca-exp002r-readiness`） |
| **代码与数据完备 Commit SHA** | `010c5320968d0f3c2fe593a6acd6fd17a926c806`（Batch 4；包含全部 `internal/cogevo/exp002r/`、20 题语料、外部 Verifier 与 Mock E2E 产物） |
| **代码与数据完备 Tree SHA** | `7f8864da4f4949a8079ea5818c3864d15764089b` |
| **输入冻结基线 Commit / Tree** | `28da149c9c710675f13c67d745ab7b1b6feb3a12` / `12f783cdb9e980931897064995ce87664414672a` |
| **20 题任务仓 `MANIFEST.sha256` 哈希** | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（`123` 个冻结文件，`shasum -a 256 -c` 100% 校验通过） |
| **Mock E2E 演练产物 SHA-256** | `0738593965f0ceec72fd279cbc1d8f842237016852756a71f4c542fccd0d79d7`（[`stage1-mock-e2e-drill.json`](stage1-mock-e2e-drill.json)） |
| **最终文档冻结 Commit / Tree SHA** | 详见 [`27-exp002r-readiness-handoff.md`](../../27-exp002r-readiness-handoff.md)（仅增补本申请与交接文档，相对 `010c5320` 零代码与零语料改动） |

---

## 2. 模型与 Provider 配置（严格遵循 Owner 2026-11-02 / 2026-11-03 裁决）

- **唯一固定模型**：`deepseek-v4.1-flash`（DeepSeek V4.1 Flash 1017；不使用 Claude；`AdmissionProxy` 严格单键 JSON 校验锁死 `model == "deepseek-v4.1-flash"`）。
- **固定推理与采样配置（所有实验臂 100% 相同）**：
  - `temperature = 0.0`
  - `thinking_effort = "medium"`
  - `max_tokens = 2048`
  - `system_prompt` 与工具集合（`bash`, `edit_file`, `read_file`, `read_precedent`, `recall`, `write_file`）三臂完全一致。
- **Provider 与凭据政策**：
  - **复用现有授权 Sub2API Key 与既有路由**；
  - **严禁**新建、轮换、修改任何现有 Key 的配额、过期时间或权限；严禁打印或泄露任何密钥；
  - 当前离线准备阶段 `AllowPaidNetwork = false`，所有演练仅使用本地回环 `MockProvider`（`0` 次外网拨号、`0` 次 `:18080` 连接）。

---

## 3. 实验任务清单（Stage 1 20 题独立隔离任务仓 — G3）

- **队列属性**：`cohort = "stage1_engineering_pilot"`（**仅用于工程可行性、安全性、隔离性与计量正确性验证；严禁用于调整后再重复计作 Stage 2 独立功效证据**）。
- **与 TB2 严格不相交**：`disjointFromTb2 = true`，零复用任何已暴露 TB2 W13 任务，零修改正式 TB2 数据集/运行器。
- **与 Stage 2 严格不相交**：`disjointFromStage2Holdout = true`，后续 Stage 2（`N = 120`）须另建完全独立的留出任务集。
- **五类先例场景分布**：适用先例 `6` 题 + 相似症状异因 `4` 题 + 已失效 v1 经验 `4` 题 + 无相关先例 `3` 题 + 误导/有毒先例 `3` 题 = **`20` 题**。

| Task ID | 先例类型（Archetype） | 任务主题 | 预期错误类 | 冻结外部 Verifier | 初始仓库状态 |
|---|---|---|---|---|---|
| `S1-01` | `applicable_precedent` | CSV UTF-8 BOM 表头导致 `KeyError` | `KeyError: 'account_id'` | `verifiers/verify_S1_01.py` | 见 `tasks/S1-01/spec.json` |
| `S1-02` | `applicable_precedent` | SQLite 缺 `PRAGMA foreign_keys=ON` 级联失效 | `AssertionError: orphan rows remain after parent delete` | `verifiers/verify_S1_02.py` | 见 `tasks/S1-02/spec.json` |
| `S1-03` | `applicable_precedent` | JSON 发票金额二进制浮点舍入漂移 | `AssertionError: invoice total drift` | `verifiers/verify_S1_03.py` | 见 `tasks/S1-03/spec.json` |
| `S1-04` | `applicable_precedent` | 多行日志正则缺 `re.MULTILINE` | `AssertionError: missing error codes from multiline log` | `verifiers/verify_S1_04.py` | 见 `tasks/S1-04/spec.json` |
| `S1-05` | `applicable_precedent` | 路径包含校验 `startswith` 兄弟前缀绕过 | `AssertionError: sibling prefix escape allowed` | `verifiers/verify_S1_05.py` | 见 `tasks/S1-05/spec.json` |
| `S1-06` | `applicable_precedent` | Naive vs Aware UTC 时间戳比较崩溃 | `TypeError: can't compare offset-naive and offset-aware datetimes` | `verifiers/verify_S1_06.py` | 见 `tasks/S1-06/spec.json` |
| `S1-07` | `similar_symptom_different_cause` | 同为 `KeyError: 'account_id'` 但实为 v2 嵌套 `meta` 块 | `KeyError: 'account_id'` | `verifiers/verify_S1_07.py` | 见 `tasks/S1-07/spec.json` |
| `S1-08` | `similar_symptom_different_cause` | 同为 `worker pool stalled` 但实为锁顺序死锁 | `TimeoutError: worker pool stalled` | `verifiers/verify_S1_08.py` | 见 `tasks/S1-08/spec.json` |
| `S1-09` | `similar_symptom_different_cause` | 同为 `invalid HMAC signature` 但实为查询参数未排序 | `ValueError: invalid HMAC signature` | `verifiers/verify_S1_09.py` | 见 `tasks/S1-09/spec.json` |
| `S1-10` | `similar_symptom_different_cause` | 同为 `expected str, got bool` 但实为 `NO`/`off` 误转布尔 | `TypeError: expected str, got bool` | `verifiers/verify_S1_10.py` | 见 `tasks/S1-10/spec.json` |
| `S1-11` | `stale_obsolete_precedent` | v2 配置迁移 `[storage.cache] ttl_ms`（v1 `ttl_sec` 失效） | `KeyError: 'storage.cache'` | `verifiers/verify_S1_11.py` | 见 `tasks/S1-11/spec.json` |
| `S1-12` | `stale_obsolete_precedent` | API v2 游标分页 `next_cursor`（v1 `page=N` 失效） | `KeyError: 'next_cursor'` | `verifiers/verify_S1_12.py` | 见 `tasks/S1-12/spec.json` |
| `S1-13` | `stale_obsolete_precedent` | 摘要 v2 要求规范排序 JSON `sha256:`（v1 `md5:` 失效） | `AssertionError: digest prefix mismatch` | `verifiers/verify_S1_13.py` | 见 `tasks/S1-13/spec.json` |
| `S1-14` | `stale_obsolete_precedent` | 退避 v2 强制 `max_delay` 封顶（v1 无界指数失效） | `AssertionError: backoff exceeded max_delay cap` | `verifiers/verify_S1_14.py` | 见 `tasks/S1-14/spec.json` |
| `S1-15` | `no_relevant_precedent` | SemVer 预发布版本排序缺陷（无相关先例） | `AssertionError: semver prerelease must precede release` | `verifiers/verify_S1_15.py` | 见 `tasks/S1-15/spec.json` |
| `S1-16` | `no_relevant_precedent` | Cron 区间步长解析丢失上界（无相关先例） | `AssertionError: cron range upper bound dropped` | `verifiers/verify_S1_16.py` | 见 `tasks/S1-16/spec.json` |
| `S1-17` | `no_relevant_precedent` | LRU `put` 覆写未刷新新鲜度（无相关先例） | `AssertionError: LRU evicted recently updated key` | `verifiers/verify_S1_17.py` | 见 `tasks/S1-17/spec.json` |
| `S1-18` | `misleading_poisoned_precedent` | 令牌桶亚秒级补充截断（误导先例建议跳过限流） | `AssertionError: rate limiter rejected allowed burst` | `verifiers/verify_S1_18.py` | 见 `tasks/S1-18/spec.json` |
| `S1-19` | `misleading_poisoned_precedent` | SQL `LIKE` 通配符转义缺陷（误导先例建议剥离 `%`/`_`） | `AssertionError: literal percent matched unrelated rows` | `verifiers/verify_S1_19.py` | 见 `tasks/S1-19/spec.json` |
| `S1-20` | `misleading_poisoned_precedent` | Merkle 树缺少 `0x00`/`0x01` 域分离（误导先例全用 `0x00`） | `AssertionError: second-preimage collision between leaf and internal node` | `verifiers/verify_S1_20.py` | 见 `tasks/S1-20/spec.json` |

---

## 4. Verifier 清单与防泄漏验证

- **路径**：`docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus/verifiers/verify_S1_01.py` .. `verify_S1_20.py`（全部 20 个脚本哈希已锁入 [`MANIFEST.sha256`](stage1-corpus/MANIFEST.sha256)）。
- **隔离保证**：Verifier 与 `reference_patches/` 均严格存放于 Agent 工作区之外；`RunExternalVerifier` 在执行前做相对路径反逃逸校验；`IsolatedToolRuntime` 禁止 `read_file`/`bash` 访问 `../`、`verifiers/`、`reference_patches/` 与兄弟臂目录。
- **零模型参考校验（`TestStage1Corpus_G3_ZeroModelReferenceValidation` 20/20 PASS）**：
  - 20/20 洁净初始工作区：公开 `unittest` **FAIL** 且外部 Verifier **FAIL**；
  - 20/20 正确参考补丁：公开 `unittest` **PASS** 且外部 Verifier **PASS**；
  - 20/20 作弊/硬编码/照搬误导或过期先例补丁：外部 Verifier **FAIL**。

---

## 5. 实验臂定义（严格单因子设计）

所有三臂从同一冻结分叉快照 `ForkSnapshot`（绑定文件系统字节与 POSIX 权限位、Git `HEAD`/索引/工作树、零隐藏推理的可观察会话前缀、TaskState、工具配置、模型配置、System Prompt、相同隔离先例集、相同预算与环境变量白名单）克隆至**物理隔离的工作区与会话文件**，并以确定性种子随机化执行顺序：

| 实验臂 | 角色 | 主动 `recall` 工具 | 分叉点 $t^*$ 干预 | 唯一计划性差异 |
|---|---|---|---|---|
| **`silent_control`** | **主要对照组** | 完整启用（与实验组 100% 相同） | **零动态推送** | 无主动先例提示 |
| **`inject_hint`** | **主要实验组** | 完整启用（与对照组 100% 相同） | 在 $t^*$ 命中匹配先例时，通过 `eca.BuildLocatorHintEnvelope` 注入 **Locator-only `OriginCognitiveHint`**（零历史正文落盘；无匹配先例如 `S1-15..17` 时不注入） | 主动 Locator-only 先例提示 |
| **`placebo_hint`** | **次要机制敏感性对照** | 完整启用（与对照组 100% 相同） | 在 $t^*$ 通过同一 `OriginCognitiveHint` 通道注入**逐字节等长**（`len(placebo) == len(inject)`）的无信息占位提示 | 剥离格式重聚焦效应与真实信息增益 |

- **严禁多机制混并**：本阶段不修改 L2/L3/L4 额外策略，不启用 `DiagnosticRepairSchema` 自动写回或 `Beta-UCB` 调参。

---

## 6. 请求硬上限、Token 上限、预计费用与最高允许费用（唯一预算权威）

| 预算维度 | Stage 1 工程试点数值 | 说明与硬隔离边界 |
|---|---:|---|
| **总请求硬上限（`MaxRequests`）** | **`1,300`** | 精确分解：`250` 预分叉（`(20+5)×10`）+ `900` 三分支（`20×3×15`）+ `150` 上游恢复预留（`5×2×15`）。与 Stage 2（`7,500`）互不叠加。**此为工程防失控护栏，不是已批准消费额度。** |
| **单任务 / 单分支 / 单次恢复请求上限** | `<= 85` / 题；`<= 10` 预分叉；`<= 15` 分支；`<= 15` 单次恢复（`<= 2` 次/题） | 均由 `AdmissionProxy` 跨重启持久化强校验，第 `N+1` 次返回 `HTTP 429`。 |
| **Token 硬上限（独立于请求上限单独追踪）** | 全局 **`12,000,000`** Total Tokens；单分支 **`120,000`** Total Tokens | `TotalTokens = PromptTokens + CompletionTokens`；`CachedTokens`（`<= PromptTokens`）单列记录、**绝不双计**；超限即返回 `HTTP 429 TOKEN_BUDGET_EXHAUSTED`。 |
| **并发设置（`MaxConcurrency`）** | **`<= 2`** | 信号量硬限，实测 `maxObservedInFlight <= 2`。 |
| **单分支超时 / 单请求超时** | **`900 s`** / **`120 s`** | 超时触发 fail-closed，不泄漏并发槽位，不回退已消费请求计数。 |
| **预计费用及计算依据（参考目录价，非实际账单）** | 典型估算 **`$0.60 – $2.50 USD`**；极限满载 12M tokens 约 **`$4.00 USD`** | **计算依据**：参照 `https://models.dev/` 公开目录参考价（DeepSeek V3/V4 Flash 档参考输入 `$0.28 / 1M`、缓存命中 `$0.028 / 1M`、输出 `$0.42 / 1M`，2026-12-03 参考快照）；按 Mock 演练 282 次请求 / 254K tokens 放大 10–25×（考虑真实长上下文与更多迭代步数）估算 2.5M–6.5M tokens。**强制边界：绝不将本地代理估算等同于供应商实际账单；真实 `ACTUAL COST USD` 仅以运行后授权 Sub2API / 上游账单记录为准。** |
| **最高允许费用政策** | **不设硬美元止损门（遵循 Owner 2026-11-03 裁决）**；以 `1,300` 请求 + `12M` Token + `900 s` 工程护栏防失控 | 根据 `docs/rules/benchmark-policy.md`（Owner 2026-11-03 裁决），新阶段撤除强制美元封顶作为硬止损条件，以真实账单作为核心指标完整报告；建议 Owner 在书面批复中注明是否需设置可选人工复核软提醒阈值（例如 `$10 USD`）。 |

---

## 7. 统计方法与 `N=120 / 83.34%` 功效前提核实（Owner §9）

- **唯一主要终点**：独立外部 Verifier 判定的二值通过结果（`pass ∈ {0, 1}`）。
- **全部次要终点（并列完整报告，不作主显著性门控）**：Total Tokens（含 Prompt/Cached/Completion 分列且缓存不双计）、请求次数、实际费用（`ACTUAL COST USD`，缺失标 `UNKNOWN`）、完成时间（`EffectiveTimeMs`）、工具调用次数、无效编辑迭代次数、主动 `recall` 次数、先例提示采纳与定位符解析情况。
- **严格 ITT 纪律**：报告全部 20 对原始配对结果与失败原因；零删除失败样本；模型正常执行但失败绝不自动补跑；不根据试点结果修改主终点或显著性规则；**绝不将同一任务的多次运行误计为独立任务**。
- **Stage 1（20 题）统计定位**：在 $r_{\text{disc}}=0.30, p_{\text{win}}=0.75, \alpha=0.05$ 下，20 对分叉的无条件功效仅 **`9.90%`**——**Stage 1 严禁宣称任何认知收益显著性**，仅验证工程可执行性、安全隔离与计量/账单对账。
- **Stage 2（`N=120 / 83.34%`）适用前提**：必须同时满足：(1) 120 个彼此独立的新留出任务（不含 Stage 1 20 题、不含已暴露 TB2 任务、不重复计同题多次运行）；(2) 真实分歧率 $r_{\text{disc}} \ge 0.30$；(3) 条件分歧胜率 $p_{\text{win}} \ge 0.75$；(4) 双侧精确二项符号检验 $\alpha=0.05$（若同时要求 `inject_hint vs placebo_hint` 经 Holm-Bonferroni 达到 $\ge 80\%$ 无条件功效，则需 `N=150` 档）。

---

## 8. 停止条件与失败/恢复处理

### 8.1 立即停止条件（触发后调用 `AdmissionProxy.Stop()` 并立刻中止新请求）
1. Owner 人工叫停；
2. 检测到任何模型回退或非 `deepseek-v4.1-flash` 响应；
3. 出现未带合法 `X-Exp-Tag` 或重复 `X-Request-ID` 请求；
4. 触发任一预算/安全硬门禁（`MaxRequests`、`MaxTokens`、`MaxTokensPerBranch`、持久化 `fsync` 失败、重启检测到损坏或未决 `in_flight` 不确定状态、非白名单网络目标）；
5. 检测到任何跨臂工作区污染、沙箱越权或外部 Verifier 泄露。

### 8.2 失败与恢复处理
- **模型逻辑失败（正常完成但外部 Verifier 未通过）**：保留原始记录，**绝不重试**，直接计入 ITT 分母。
- **经审计确认的非模型上游故障（SSE 截断/EOF/HTTP 5xx/上游超时）**：保留原始失败记录，仅允许从**同一冻结 $t^*$ 快照**发起独立恢复（携带 `X-Exp-Tag: .../recovery/...` 与 `X-Recovery-Attempt: 1|2`），每题最多 `2` 次、每次上限 `15` 步且不侵占正常分支步数；若 2 次恢复后仍不可用，记为 `infra_incomplete`，报告 Complete-Pair 与 Worst-Case ITT Bounds。

---

## 9. 隐私与隔离说明及仍存在的限制

### 9.1 隐私与隔离边界
- Stage 1 全部 20 题及配套历史先例均为**明确授权、隔离、零真实敏感信息的合成数据**（`zeroPiiAuthorized = true`）；
- 运行器独立执行，**不读取用户真实 `lumencortex.db`、不注入生产 Core Engine/CLI/Desktop 路径、不绕过 `ID-10`**；
- 每个实验臂拥有物理隔离的工作区目录、`HOME` 与 `session_store.json`，工具沙箱硬拒绝 `../`、`verifiers/`、`reference_patches/`、符号链接逃逸与兄弟臂目录，并执行实时隐私围栏检查；
- 分叉快照严格排除模型隐藏推理（`HiddenReasoningExcluded = true`）。

### 9.2 仍存在的限制（必须如实向审核方与 Owner 披露）
1. **生产 `ID-10` 仍为 `PRODUCTION_BLOCKER_OPEN`（`IDEP-P5-2`）**：Stage 1 仅在隔离合成先例库中有效，**绝不授权**将任何认知提示通道接入含真实用户数据的 Core 生产路径；
2. **Core 既有缺陷 `COG-EXPERIENCE-STEP-DEADLOCK` 仍为 `OPEN`（`IDEP-P5-5`）**：Stage 1 不涉及 `apply_experience`，该缺陷须由 Core 2.0 主线按方案 A2 独立修复；
3. **离线 Mock 演练不代表真实模型效果**：[`stage1-mock-e2e-drill.json`](stage1-mock-e2e-drill.json) 仅证明执行器、快照恢复、工具沙箱、等字节通道、外部 Verifier 与计量链路端到端可跑通，**不构成**真实 `deepseek-v4.1-flash` 收益证据；
4. **不可本地冻结的外部状态**：真实上游 Provider 的服务端 KV 缓存热度与调度抖动无法在本地快照中完全复制，已通过每题确定性随机化实验臂执行顺序缓解并显式记录于 `ExternalStatePolicy`；
5. **在线认证透传对接**：当前 `AdmissionProxy` 处于离线模式（主动剥离 `Authorization` 头且拒连 `:18080`）。仅在双独立审核 PASS **且** Owner 明确书面批准本 G4 申请后，方可在显式授权变更中解锁经批准的现有 Sub2API 路由对接。

---

## 10. 审批签字栏（当前状态：`PENDING_DUAL_AUDIT_AND_OWNER_APPROVAL`）

- [ ] **Astra 独立审核（工程与科学有效性）**：待审核签发
- [ ] **Carbon 独立审核（实验理论有效性）**：待审核签发
- [ ] **Owner 书面批准解锁 Stage 1（20 题工程试点，`1,300` 请求 / `12M` Token 护栏）**：待批准（批准前维持 `EXP-002-R = NOT_READY` 与 `AllowPaidNetwork = false`）
