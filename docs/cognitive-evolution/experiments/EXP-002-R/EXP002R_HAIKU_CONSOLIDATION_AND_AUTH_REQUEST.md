# EXP-002-R — Haiku Provider 兼容性整合报告与合并授权申请

> **状态声明（2026-12-05）**
> - **昨晚自主执行授权已结束**：本轮未复用任何历史已消费授权，未读取 `SUB2API_API_KEY`，未发起任何外部付费网络请求（`0` 笔新增线上调用）。
> - **保留历史记录不变**：昨晚 `a96d48b1318d5682aa2431fe6251efb877eac196fc113d3e01da1055c6a40501`（51 笔 HTTP 200 / 15 题 `HAIKU_CONTENT_PROTOCOL_INVALID` / 5 题 `forkless_task` / 0 分叉）与 DeepSeek 停止记录完整保留，未覆盖。
> - **本轮仅收敛 Haiku (`combo/claude-haiku-5-5`)**：DeepSeek 路径保持暂停；Core 共享生产代码（含 `provider/anthropic/`）、Gate A 硬锁（`NewAdmissionProxy` / `AllowPaidNetwork`）、ECA 架构、正式 20 题语料 `stage1-corpus/`（123/123）及正式 TB2 均未改动。
> - **历史根因诚实声明**：昨晚 15 题 `HAIKU_CONTENT_PROTOCOL_INVALID` 触发时尚未落盘细分子码与原始响应体，因此本文**不臆断**其单一历史根因；下文所有兼容性整合均基于与 LC Core 成熟 Anthropic 适配器的代码级横向对照，并将通过新的无敏感内容固定枚举诊断与独立合成 Canary 实证核验。

---

## 1. 基线与验证锚点

| 项目 | 精确标识 |
|---|---|
| 工作树与分支 | `wt/exp002r-haiku-preflight` · `fix/exp002r-haiku-preflight`（已同步 `origin`） |
| 整合提交 | `c48217331dea6966cf2601399d8f3c3a96ae2dcc`（内容投影整合 + 静态缓存断点 + 独立合成 Canary） |
| P1 修复提交 | `2c44b14fbaacdeb520f54cbc4c798d496af749e1`（全响应 Pass 1 fail-closed 预扫） |
| 可执行文件 | `/tmp/exp002r-haiku-preflight-2c44b14f`（`darwin/arm64`, `CGO_ENABLED=1`, 含 `spawn_bootstrap` 符号） |
| 二进制 SHA-256 | `075d44d24ce002a38cb27a801e08215818c3a6ead54ec2fa34b19c219b10272f` |
| 复用的 Preflight #3 | `haiku-preflight-0b03ecb8a379c3de2a5e571cdc78f605`（`PROTOCOL_PASS`，首请求保持 655 B，SHA-256 `8aa0787372103ac666e194e5639772d8fa9d227c9d961b81113619547e1c3b07` 不变） |
| 合成 Canary 语料 | `docs/cognitive-evolution/experiments/EXP-002-R/haiku-canary-corpus/`（6/6 文件，Manifest SHA-256 `2571ee6ee0eb347e234af4ec7ec836535039a16b42f933675b2370ffe5584638`） |
| 正式 20 题 Stage 1 语料 | `docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus/`（123/123 文件未变，Manifest SHA-256 `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`） |

---

## 2. 横向对照 LC Core 成熟实现与整合方案（§3–§5）

### 2.1 对照 LC Core `provider/anthropic/`（只读参照，未改 Core 共享代码）

| 维度 | LC Core `provider/anthropic/` | EXP-002-R 旧实现 (`80c566cc`) | 本轮整合 (`2c44b14f`) |
|---|---|---|---|
| `text` 与 `tool_use` 块顺序 | `wire.go:455-485` 接受任意合法交错/尾随排列并拼接公开文本、按序收集工具调用 | `stage1_haiku.go:390` 硬拒 `tool_use` 后出现的任何 `text` 块（含尾随空行/注释） | 接受合法交错/尾随 `text`+`tool_use`，按源序拼接文本并在含 `tool_use` 时忽略纯空白尾块；仍校验每块结构与字符串类型 |
| 文档化惰性扩展字段 | `wire.go` 仅解码公开核心字段 | `haikuBlockShape` 拒绝 `text.citations: []`、`tool_use.caller: null`、`cache_control: null` | 安全接受惰性空形式（`citations: null \| []`、`caller: null \| {"type":"direct"}`、`cache_control: null`），重放时剥离；非空/非 `direct`/未知字段继续 fail-closed |
| `stop_reason` 映射 | `wire.go:542-559` 映射 `end_turn`/`stop_sequence`→`stop`，`max_tokens`/`model_context_window_exceeded`→`length`，拒绝 `refusal` | 仅接受 `end_turn`、`tool_use`、`max_tokens` | 对齐 Core 映射 `stop_sequence`→`stop`、`model_context_window_exceeded`→`length`；`refusal` 与未知值继续显式拒绝 |
| 无敏感内容故障诊断 | N/A | 全部坍缩为单一 `HAIKU_CONTENT_PROTOCOL_INVALID`，账本无子码 | 引入闭集固定枚举 `haikuContentError`（21 项常量）并写入 `LedgerEntry.ContentFaultCode` 与 `report.ContentFaultCounts`，绝不记录原文、字段名、值或密钥 |
| 整包安全预扫 | N/A | 逐块遇到首个内容错即返回，可能遮蔽后置私有块 | **Pass 1 全响应 fail-closed 预扫**：在任何臂级 `haikuContentFault` 结算前先扫描全部 `blocks`，遇非法 JSON、隐藏字段/`signature`、非字符串/缺失 `type` 或非 `text`/`tool_use` 块立即以 `ErrProtocolViolation` 硬停且零结算 |
| Prompt Cache 静态前缀断点 | `cache.go:28-82` 标记 `tools[last]` + `system` + 尾部动态用户消息（总计 `<= 4`） | 仅在最后 1 条消息末块放 1 个断点；跨题冷启动 0.00% 命中，分叉首轮三臂前缀边界未对齐 | 最多 4 断点：`tools[last]` + `system[0]` + 分叉前 `tool_result`（或次末 `user` 末块）+ 末消息末块；Preflight #3 保持原 655 B 无缓存形态不变 |

### 2.2 固定枚举诊断码表（闭集，写入 `LedgerEntry.ContentFaultCode`）

`CONTENT_EMPTY`、`TEXT_FIELD_MISSING`、`TEXT_CITATIONS_NOT_NULL`、`TEXT_CACHE_CONTROL_NOT_NULL`、`TEXT_FIELD_UNKNOWN`、`TEXT_NOT_STRING`、`TOOL_USE_FIELD_MISSING`、`TOOL_USE_CALLER_NOT_DIRECT`、`TOOL_USE_CACHE_CONTROL_NOT_NULL`、`TOOL_USE_FIELD_UNKNOWN`、`TOOL_USE_ID_OR_NAME_INVALID`、`TOOL_ID_INVALID`、`TOOL_ID_DUPLICATE`、`TOOL_DISABLED`、`TOOL_ARGS_INVALID`、`STOP_REASON_REFUSAL`、`STOP_REASON_UNEXPECTED`、`TOOL_USE_WITHOUT_CALLS`、`END_TURN_WITH_CALLS`、`MAX_TOKENS_WITH_CALLS`、`END_TURN_EMPTY_TEXT`。

所有隐私/协议违约（`thinking`、`redacted_thinking`、`signature`、隐藏推理字段、未知语义块如 `server_tool_use`、非字符串/缺失 `type`、`thinking_tokens > 0`、明文或 JSON 转义凭据反射、Usage 缺失或未知计费字段、模型名不匹配）均触发全运行硬停，绝不作为臂级内容错误结算。

### 2.3 Prompt Cache 静态前缀与统计口径

- **零人工填充、不改科学控制**：三臂共享完全一致的 6 个工具定义与 `DefaultSystemPrompt`，历史严格追加；`inject_hint` / `placebo_hint` 仅在分叉 `tool_result` 之后追加，且断点 #3 落于分叉前 `tool_result` 块上，Cognitive Hint 绝不回写共享前缀。
- **统计口径**：`Stage1CacheBreakdown` 从已确认结算账本实时汇总 `overall`、`runColdStart`、`taskFirstTurn`、`warmPrefork`、`forkFirstTurn`、`armSubsequentTurns` 与 `byArm`（`prefork` / `silent_control` / `inject_hint` / `placebo_hint`），显式按供应商 Usage 计算：
  $$\text{CacheHitRate} = \frac{\text{cache\_read\_input\_tokens}}{\text{input\_tokens} + \text{cache\_read\_input\_tokens} + \text{cache\_creation\_input\_tokens}}$$
  并同步报告绝对未命中输入量（`uncachedInputTokens`）与写入量（`cacheWriteTokens`）。**98% 仅作为工程优化观察目标，不设放行门禁。**

---

## 3. 独立小规模全链路合成 Canary 入口（§6）

- **完全隔离**：独立目录 `haiku-canary-corpus/`（1 题合成 Python 边界缺陷 `CANARY-01`，`cohort="haiku_synthetic_full_chain_canary_only"`），与 20 题 `stage1-corpus/` 双向互斥校验（`LoadStage1Corpus` 拒绝 Canary，`LoadHaikuCanaryCorpus` 拒绝 Stage 1）。
- **独立控制目录与命令**：`~/.lumen-exp002r-haiku-canary/approval.json`（`0700`/`0600`，`schema="exp002r-haiku-canary-approval-v1"`），CLI 子命令 `stage1-canary-describe` / `stage1-canary-run`；先核验真实 Seatbelt 沙箱再单次消费授权、最后才读密钥。
- **非功效声明**：`CanaryOnlyNotFormalSample=true`、`StatisticalClaimAllowed=false`，绝不用于任何 Cognitive 效果结论。
- **9 链路硬核验（全部为 `true` 才返回 `CANARY_FULL_CHAIN_PASS`）**：
  1. `normal_text_reply`（至少 1 臂通过正常 `end_turn`/`stop_sequence` 文本结束）
  2. `tool_call_executed`（Seatbelt 内执行合法工具调用）
  3. `tool_failure_roundtrip`（预分叉 `bash` 触发真实领域测试失败 `sliding_window_bucket_drift`，其 `tool_result` 成功回传给 3 条实验臂）
  4. `complete_observable_turn`（公开可观测历史完整、`HiddenReasoningResponses == 0`、零 `prefork_infra_error`）
  5. `paired_fork_and_snapshot_restore`（触发真实 `t*` 分叉，生成完整工作区/前缀/逻辑快照哈希并恢复至 3 个盲槽）
  6. `three_arms_executed`（`silent_control` / `inject_hint` / `placebo_hint` 三臂均完成至少 1 轮调用，跨臂零泄漏，等字节安慰剂成立）
  7. `verifier_evaluated`（外部 Seatbelt 隔离 Verifier 对 3 条臂全部产出非基建裁决）
  8. `usage_and_ledger_durable`（零未确认请求、零未确定锁定、账本校验和与重放自洽）
  9. `cache_metered`（全部已结算请求含完整 4 桶 Usage 计数且与 `CacheBreakdown` 严格一致）

---

## 4. 非作者独立验收与预检结果（§7）

1. **第一轮定向评审 — Codex `gpt-6.2-sol`**（Agent `923937a4-f7b9-43a3-a270-e8f30a88e1e5`，针对 `c4821733`）：
   - 7 项中 6 项通过，发现 **1 项 P1 阻塞项**：前序畸形块（如 `{"type":null}` 或坏工具参数）可能早于后置 `thinking` 块返回臂级 `haikuContentFault` 而被结算。
   - 记录 **1 项非阻塞观测（P3）**：分叉首轮 `silent_control` 额外在 `messages[0]` 放有断点而 `inject_hint`/`placebo_hint` 将第 3 断点放在分叉 `tool_result` 上，内容前缀一致但标注位置略有差异（待 Canary 实测缓存命中率后决定是否统一，不阻塞主线）。
2. **P1 修复与增量独立复核 — OMP `local/combo/gpt-6.2-sol`**（Agent `b57fdc7b-0633-4189-b080-10ce7f5220fa`，针对 `c4821733..2c44b14f` 与重编二进制 `/tmp/exp002r-haiku-preflight-2c44b14f`）：
   - **裁决：`PASS`**（0 项 P0/P1 未闭环）。
   - 验证提交：`2c44b14fbaacdeb520f54cbc4c798d496af749e1`；验证二进制 SHA-256：`075d44d24ce002a38cb27a801e08215818c3a6ead54ec2fa34b19c219b10272f`。
   - 验证 `CGO_ENABLED=1`、`darwin/arm64`、`spawn_bootstrap`、`describe`（655 B `8aa07873…`）、`stage1-canary-describe`（6/6）、`stage1-describe`（123/123）、无授权拒绝（`CANARY_LOCKED_OWNER_APPROVAL_REQUIRED`）及 6 组定向离线 `-race` 测试全部通过（6.509s，含 4 组 Pass 1 防遮蔽回归测试）。

---

## 5. 合并后的唯一一次 Owner 授权申请（Part A + 条件放行 Part B）

> **一次性审批机制**：Owner 只需回复批准本合并申请（或指出调整项），即可按 **Part A → 硬门禁核验 → Part B** 的单次顺序自动执行；**绝不跳过 Part A 直接执行 Part B**。

### Part A — 小规模全链路合成 Canary 实测（前置必需）

| 授权参数 | 绑定值 |
|---|---|
| 授权 Schema & 路径 | `exp002r-haiku-canary-approval-v1` · `~/.lumen-exp002r-haiku-canary/approval.json`（单次消费） |
| 复用既有凭据与 Preflight | 复用环境既有 `SUB2API_API_KEY`（不新建/不轮换/不修改 Key）；复用已通过的 Preflight #3 `haiku-preflight-0b03ecb8a379c3de2a5e571cdc78f605` |
| 端点与模型 | `POST https://ai.edynasty.asia/v1/messages` · `combo/claude-haiku-5-5`（`thinking={"type":"disabled"}`，省略 `temperature`，`max_tokens=2048`） |
| 绑定二进制 SHA-256 | `075d44d24ce002a38cb27a801e08215818c3a6ead54ec2fa34b19c219b10272f`（`/tmp/exp002r-haiku-preflight-2c44b14f`） |
| 绑定语料 | `haiku-canary-corpus/`（1 题 `CANARY-01`，6/6 文件，SHA-256 `2571ee6ee0eb347e234af4ec7ec836535039a16b42f933675b2370ffe5584638`） |
| 并发与步数上限 | 串行 `MaxConcurrency=1`；`PreforkMaxSteps=6`、`MaxStepsPerBranch=6`（预计实际约 7–14 笔请求） |
| 预算硬上限 | `MaxRequests=24`（无恢复重试）、`MaxTokens=250,000`、`MaxTokensPerBranch=80,000`、`MaxCostUSD=$1.00`（本地最坏费率预留 `$0.625/1M in`, `$2.50/1M out`，`LOCAL_RESERVE_NOT_SUPPLIER_CAP`；实际费用以 Sub2API 账单为准） |
| 停机与放行条件 | 出现任何账务未确认/隐藏推理/凭据反射/模型违约/配额越界立即硬停。**仅当 9 项全链路核验全部通过（`CANARY_FULL_CHAIN_PASS`，且无系统性内容投影拒绝）才自动进入 Part B；若任一项失败则立即停止并向 Owner 报告具体固定枚举诊断码与缓存实测结果，绝不启动 Part B。** |

### Part B — 条件放行的新一轮 20 题 Haiku Stage 1 实测（严格以 Part A `CANARY_FULL_CHAIN_PASS` 为前置）

| 授权参数 | 绑定值 |
|---|---|
| 启动前置硬门禁 | **必须先取得 Part A 落盘终态 `verdict == "CANARY_FULL_CHAIN_PASS"`**（含真实分叉、三臂隔离执行、外部 Verifier 评估与零未确认账务）。否则不生成 Part B 授权文件、不执行 Part B。 |
| 授权 Schema & 路径 | `exp002r-haiku-stage1-approval-v1` · `~/.lumen-exp002r-haiku-stage1/approval.json`（全新独立单次授权 ID，绝不覆盖昨晚 `a96d48b1` 账本与报告） |
| 复用既有凭据与 Preflight | 复用环境既有 `SUB2API_API_KEY`；复用 Preflight #3 `haiku-preflight-0b03ecb8a379c3de2a5e571cdc78f605` |
| 端点与模型 | `POST https://ai.edynasty.asia/v1/messages` · `combo/claude-haiku-5-5`（`thinking={"type":"disabled"}`，省略 `temperature`，`max_tokens=2048`） |
| 绑定二进制 SHA-256 | `075d44d24ce002a38cb27a801e08215818c3a6ead54ec2fa34b19c219b10272f`（同一二进制） |
| 绑定语料 | `stage1-corpus/`（冻结 20 题，123/123 文件，SHA-256 `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`） |
| 并发与步数上限 | 串行 `MaxConcurrency=1`；`PreforkMaxSteps=10`、`MaxStepsPerBranch=15`、单请求超时 `120s` |
| 预算硬上限 | `MaxRequests=1,300`（可用 `1,150`，恢复预留 `150` 禁用）、`MaxTokens=12,000,000`、`MaxTokensPerBranch=120,000`、`MaxCostUSD=$15.00`（本地最坏费率预留 `$0.625/1M in`, `$2.50/1M out`，`LOCAL_RESERVE_NOT_SUPPLIER_CAP`；按上轮 51 笔 `$0.189` 与新静态前缀缓存估算，20 题真实消耗远低于 `$15.00`，最终以 Sub2API 账单对账为准） |
| 停机与科学边界 | 无自动重试、无跨模型降级、无断点续跑；任何账务未确认/隐藏推理/凭据反射/模型违约/配额越界立即全运行硬停；`StatisticalClaimAllowed=false`（仅工程可行性、缓存效率与配对执行验证，不做正式统计效能宣称）。 |

---

## 6. Owner 签批确认方式

请回复以下任一选项：
1. **批准合并授权（Part A Canary + 条件放行 Part B 20 题 Stage 1）**：我将按上述精确参数签发单次授权，先跑 Part A，验证 `CANARY_FULL_CHAIN_PASS` 后立即执行 Part B 并交付完整实验与缓存报告。
2. **仅批准 Part A 合成 Canary**：先取得 1 题 9 链路实测数据与真实缓存命中率，再由您决定是否执行 Part B。
3. **调整预算/步数上限或暂缓**。
