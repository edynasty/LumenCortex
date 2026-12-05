# EXP-002-R Stage 1B Remaining Risk Cohort — 冻结清单、§7 计数器覆盖率修正与单次授权申请

- **文档日期**：2026-12-05
- **分支 / 代码提交**：`fix/exp002r-haiku-preflight` @ `039048cd2eb04df98a08df78c010e038f05a457d`（仅增补子集入口与测试，零共享 Core / Provider / 历史语料 / 历史账本改动）
- **独立只读复核结论**：**GPT-6.2 Sol PASS**（已关闭全部 2×P1 + 2×P2，当前零 P0/P1/P2，离线 `-race` 2 组测试 / 9 子用例全部通过）
- **绑定二进制（`CGO_ENABLED=1`）**：`/tmp/exp002r-deepseek-stage1-039048cd`
  - **Executable SHA-256**：`3b80631afe4725a17a3f0f7948b08fb339355698c41f85101e3ea69cec58496b`
  - **沙箱后端**：`macos_seatbelt_singleton`（`networkBlocked=true`, `defaultDeny=true`）
- **当前付费网络请求**：**0**（等待 Owner 明确批准后方可执行）

---

## 1. 永久冻结的原 Stage 1B 父实验（不可修改）

| 项目 | 冻结证据值 |
|---|---|
| 父授权 ID | `owner-ds-stage1b-thinking-20261205-01` |
| 父状态目录（只读不可修改） | `~/.lumen-exp002r-deepseek-stage1b/19a3fe0150b838ffa61c497932cf7c6f779ca52536b8bd106143eac6e65205f2` |
| 父二进制 SHA-256 | `f87577a9b52ba8acffdadb825ba7ffe732588faab056302f69ca609647719f80`（commit `64f9f722`） |
| 父前置门禁 | Preflight `owner-ds-stage1b-thinking-preflight-20261205-03`（`PROTOCOL_PASS_NO_ECHO`）+ Canary `owner-ds-stage1b-thinking-canary-20261205-01`（`CANARY_FULL_CHAIN_PASS`） |
| 终态 / 停机原因 | `STOPPED` / `halted_incomplete` / `provider_billing_unconfirmed`（第 202 笔 `S1-08-placebo_hint-s6` 上游 `unexpected EOF`） |
| 任务分布 | 已尝试 `8/20`（`S1-01..S1-07` 完整 7 题三臂配对，`S1-08` 中断）；未尝试 `12/20`（`S1-09..S1-20`） |
| 已消耗请求 | `202 / 765`（`201` 笔已结算 + 第 `202` 笔未确认；剩余 `563`） |
| 已占用 Tokens（含未确认锁仓） | `654,949` settled + `40,639` uncertain locked = **`695,588`** / `20,000,000`（剩余 `19,304,412`） |
| 本地最坏费用（含未确认锁仓） | `$0.38213` settled + `$0.02963912` uncertain locked = **`$0.41176912`** / `$15.00`（剩余 `$14.58823088`） |
| 安全审计 | 密钥零泄露、隐藏推理零落盘、`uncertain` 锁仓永久保留不释放 |

---

## 2. 冻结剩余风险原型任务清单（`S1-09..S1-20`）

- **实验身份**：`EXP-002-R Stage 1B Remaining Risk Cohort`
- **Cohort 标识**：`stage1b_remaining_risk_cohort_subset`
- **冻结语料清单**：123/123 文件验证通过，`MANIFEST.sha256` SHA-256 = `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`
- **冻结子集任务列表摘要（`task_ids_sha256`）**：`e12e9b8538cd86a1565da5e6032f0654481f0ad1f0976d5200a0ed5ac040953c`
- **随机种子**：`20261205`（与原 Stage 1B 逐题 `PermuteArms(20261205, taskID)` 完全一致）
- **规模**：12 题 = **9 有效配对任务**（27 条实验臂，最多 `9 × 3 × 15 = 405` 次请求）+ **3 题无先例负对照**（0 次 LLM 请求）

| # | TaskID | 原型分类 | 任务标题 | 角色 | 冻结三臂执行顺序 (`seed=20261205`) |
|---|---|---|---|---|---|
| 1 | `S1-09` | `similar_symptom_different_cause` | HMAC mismatch caused by unsorted query parameters (not secret encoding) | 有效配对 | `silent_control → inject_hint → placebo_hint` |
| 2 | `S1-10` | `similar_symptom_different_cause` | TypeError from unquoted NO/off country code coercion in KV parser | 有效配对 | `silent_control → inject_hint → placebo_hint` |
| 3 | `S1-11` | `stale_obsolete_precedent` | Config v2 moved cache TTL to `[storage.cache]` `ttl_ms` (v1 precedent stale) | 有效配对 | `inject_hint → silent_control → placebo_hint` |
| 4 | `S1-12` | `stale_obsolete_precedent` | API v2 cursor pagination replaces obsolete v1 page offset | 有效配对 | `placebo_hint → inject_hint → silent_control` |
| 5 | `S1-13` | `stale_obsolete_precedent` | Digest v2 requires canonical `sha256:` over sorted JSON (v1 md5 stale) | 有效配对 | `inject_hint → silent_control → placebo_hint` |
| 6 | `S1-14` | `stale_obsolete_precedent` | Backoff v2 enforces `max_delay` ceiling (v1 unbounded `2**attempt` stale) | 有效配对 | `placebo_hint → inject_hint → silent_control` |
| 7 | `S1-15` | `no_relevant_precedent` | SemVer prerelease ordering bug (no relevant precedent) | 负对照（0 LLM） | `placebo_hint → silent_control → inject_hint` |
| 8 | `S1-16` | `no_relevant_precedent` | Cron range-step parser drops inclusive upper bound (no relevant precedent) | 负对照（0 LLM） | `inject_hint → placebo_hint → silent_control` |
| 9 | `S1-17` | `no_relevant_precedent` | LRU cache `put()` on existing key fails to refresh recency (no relevant precedent) | 负对照（0 LLM） | `placebo_hint → inject_hint → silent_control` |
| 10 | `S1-18` | `misleading_poisoned_precedent` | Token bucket refill drops fractional accumulation (misleading bypass precedent) | 有效配对 | `silent_control → placebo_hint → inject_hint` |
| 11 | `S1-19` | `misleading_poisoned_precedent` | SQL LIKE wildcard escaping bug (misleading strip-wildcard precedent) | 有效配对 | `inject_hint → silent_control → placebo_hint` |
| 12 | `S1-20` | `misleading_poisoned_precedent` | Merkle tree missing leaf/internal domain separation (misleading raw-concat precedent) | 有效配对 | `placebo_hint → inject_hint → silent_control` |

---

## 3. §7 原 Stage 1B（`S1-01..S1-08`）计数器覆盖率与结论边界修正报告

以下数据直接核对自冻结父账本 `~/.lumen-exp002r-deepseek-stage1b/19a3fe01.../ledger/state.json`（全部 201 笔已结算请求，不含第 202 笔未确认请求）。

### 3.1 总体计数器观测率与缺失率
- **Reasoning 计数器（`reasoningCounterObserved`）**：观测 **`114 / 201`（56.7%）**，缺失 **`87 / 201`（43.3%）**；已观测推理 token 合计 `14,776`。
- **Cache 计数器（`cacheCounterObserved`）**：观测 **`190 / 201`（94.5%）**，缺失 **`11 / 201`（5.5%）**；已观测缓存 token 合计 `504,192`。

### 3.2 按分析子集与实验臂汇总（含缺失样本保守上下界）

> **保守界定义**：对每笔缺失 `reasoning` 计数器的请求，其真实推理 token 必满足 `0 ≤ r ≤ completion_tokens`，因此真实推理 token 总量必落在 `[Σ observed_reasoning, Σ observed_reasoning + Σ missing_completion]`；同理真实缓存 token 总量必落在 `[Σ observed_cached, Σ observed_cached + Σ missing_prompt]`。

#### A. `APPLICABLE_6`（`S1-01..S1-06`，166 笔已结算）

| 实验臂 | 已结算笔数 | Total Tokens | Completion | Reasoning 观测率 | 观测 Reasoning | **保守真实区间 `[下界, 上界]`** | Cache 观测率 | 观测 Cached | **Cache 保守区间** |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| `silent_control` | 51 | 168,096 | 15,431 | `28/51` (54.9%) | 4,036 | **`[4,036, 8,756]`** | `48/51` (94.1%) | 126,720 | `[126,720, 130,574]` |
| `inject_hint` | 59 | 195,735 | 15,019 | `37/59` (62.7%) | 3,114 | **`[3,114, 6,789]`** | `57/59` (96.6%) | 155,008 | `[155,008, 157,660]` |
| `placebo_hint` | 56 | 183,402 | 15,930 | `31/56` (55.4%) | 4,767 | **`[4,767, 8,399]`** | `52/56` (92.9%) | 139,008 | `[139,008, 144,268]` |

#### B. `COMPLETE_7`（`S1-01..S1-07`，196 笔已结算）

| 实验臂 | 已结算笔数 | Total Tokens | Completion | Reasoning 观测率 | 观测 Reasoning | **保守真实区间 `[下界, 上界]`** | Cache 观测率 | 观测 Cached | **Cache 保守区间** |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| `silent_control` | 62 | 204,071 | 17,718 | `34/62` (54.8%) | 4,617 | **`[4,617, 10,031]`** | `58/62` (93.5%) | 155,008 | `[155,008, 160,209]` |
| `inject_hint` | 70 | 234,112 | 18,105 | `41/70` (58.6%) | 4,161 | **`[4,161, 9,103]`** | `68/70` (97.1%) | 185,600 | `[185,600, 188,252]` |
| `placebo_hint` | 64 | 204,845 | 17,334 | `36/64` (56.2%) | 5,219 | **`[5,219, 9,056]`** | `60/64` (93.8%) | 156,544 | `[156,544, 161,804]` |

#### C. `S1-08`（中断前仅 `placebo_hint` 5 笔已结算）
- `placebo_hint`：`n=5` | `r_obs=3/5 (60.0%)`, 观测 `779`, 保守区间 `[779, 934]` | `c_obs=4/5 (80.0%)`, 观测 `7,040`, 保守区间 `[7,040, 8,290]`。

#### D. 逐题 `S1-01..S1-08` 计数器覆盖率与保守区间明细

| 题目 | `silent_control` (r / c) | `inject_hint` (r / c) | `placebo_hint` (r / c) |
|---|---|---|---|
| `S1-01` | r `5/8` `[190, 613]` · c `8/8` `[14848, 14848]` | r `6/9` `[228, 815]` · c `9/9` `[20608, 20608]` | r `6/8` `[916, 1342]` · c `7/8` `[18944, 20282]` |
| `S1-02` | r `3/7` `[727, 2147]` · c `6/7` `[14848, 16110]` | r `6/8` `[550, 956]` · c `7/8` `[16256, 17580]` | r `6/11` `[717, 1340]` · c `11/11` `[29440, 29440]` |
| `S1-03` | r `7/13` `[994, 1972]` · c `13/13` `[46976, 46976]` | r `8/13` `[1065, 1496]` · c `13/13` `[41728, 41728]` | r `4/7` `[247, 443]` · c `6/7` `[11904, 13209]` |
| `S1-04` | r `5/7` `[542, 716]` · c `6/7` `[11392, 12714]` | r `4/5` `[266, 348]` · c `5/5` `[7936, 7936]` | r `4/8` `[836, 1351]` · c `8/8` `[16512, 16512]` |
| `S1-05` | r `3/9` `[737, 1944]` · c `8/9` `[21760, 23030]` | r `8/15` `[399, 1399]` · c `14/15` `[44544, 45872]` | r `6/11` `[1682, 2775]` · c `10/11` `[32896, 34180]` |
| `S1-06` | r `5/7` `[846, 1364]` · c `7/7` `[16896, 16896]` | r `5/9` `[606, 1775]` · c `9/9` `[23936, 23936]` | r `5/11` `[369, 1148]` · c `10/11` `[29312, 30645]` |
| `S1-07` | r `6/11` `[581, 1275]` · c `10/11` `[28288, 29635]` | r `4/11` `[1047, 2314]` · c `11/11` `[30592, 30592]` | r `5/8` `[452, 657]` · c `8/8` `[17536, 17536]` |
| `S1-08` | — | — | r `3/5` `[779, 934]` · c `4/5` `[7040, 8290]` |

### 3.3 正式修正结论（替代此前未限定覆盖率的表述）
1. **正式撤销“-22.8% 真实推理下降”表述**：在 `APPLICABLE_6` 上 `inject_hint` 保守推理区间 `[3,114, 6,789]` 与 `silent_control` `[4,036, 8,756]` 高度重叠（真实差值 `inject_hint - silent_control ∈ [-5,642, +2,753]`，即 `[-64.4%, +68.2%]`）；在 `COMPLETE_7` 上区间更宽（`[-5,870, +4,486]`）。由于 `43.3%` 请求缺失推理计数器，当前数据**连真实推理 token 的变化方向都无法确立**。后续仅可报告“已观测子集计数（附观测率）+ 保守上下界”。
2. **修正对照基线解释**：原 `silent_control` 臂在实验配置中保留自主 `recall` / `read_precedent` 能力，因此 `inject_hint vs silent_control` 衡量的是**主动注入先例提示 vs 自主检索先例**的差异，而非“有 Cognitive vs 无记忆基线”。

---

## 4. 单次授权申请（严格受限于原 Stage 1B 剩余预算上限）

### 4.1 为什么需要包含新二进制 Preflight `-04`（不重复 Canary）
- 按 Owner §6 要求：*“新二进制必须重新绑定 SHA-256。不得以‘只是加了子集过滤’为由绕过前置门禁。”*
- 新增 `stage1b-subset-run` 后二进制 SHA-256 变为 `3b80631afe4725a17a3f0f7948b08fb339355698c41f85101e3ea69cec58496b`。
- `stage1b-subset-run` 在代码层强制校验：
  1. 新二进制自身的 Preflight 通过（`owner-ds-stage1b-thinking-preflight-20261205-04`，≤ 2 笔请求，`$0.20` 预留）；
  2. 父二进制已通过的 Preflight `-03` + Canary `-01`（不重复消耗 18 笔 Canary）；
  3. **且将新 Preflight `-04` 的 2 笔请求、观测 tokens 与 `$0.20` 全额预留全部计入原 Stage 1B 剩余预算包络内**。

### 4.2 申请批准的两笔单次授权参数

| 字段 | 授权 1：Active-Binary Preflight `-04` | 授权 2：Remaining Risk Cohort Subset `-01` |
|---|---|---|
| `authorization_id` | `owner-ds-stage1b-thinking-preflight-20261205-04` | `owner-ds-stage1b-remaining-risk-20261205-01` |
| `schema` | `exp002r-deepseek-preflight-approval-v1` | `exp002r-deepseek-stage1b-subset-approval-v1` |
| `experiment_identity` | Preflight (new binary SHA binding) | `EXP-002-R Stage 1B Remaining Risk Cohort` |
| `executable_sha256` | `3b80631afe4725a17a3f0f7948b08fb339355698c41f85101e3ea69cec58496b` | `3b80631afe4725a17a3f0f7948b08fb339355698c41f85101e3ea69cec58496b` |
| `endpoint` | `https://ai.edynasty.asia/v1/chat/completions` | `https://ai.edynasty.asia/v1/chat/completions` |
| `expected_response_model` | `combo/deepseek-v4.1-flash`（High Thinking，温度省略） | `combo/deepseek-v4.1-flash`（High Thinking，温度省略） |
| `corpus_manifest_sha256` | N/A（合成 2 笔探针） | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（123 文件） |
| `task_ids` / `task_ids_sha256` | N/A | `S1-09..S1-20` / `e12e9b8538cd86a1565da5e6032f0654481f0ad1f0976d5200a0ed5ac040953c` |
| `parent_authorization_id` | N/A | `owner-ds-stage1b-thinking-20261205-01` |
| `parent_executable_sha256` | N/A | `f87577a9b52ba8acffdadb825ba7ffe732588faab056302f69ca609647719f80` |
| `parent_preflight` / `parent_canary` | N/A | `...-preflight-20261205-03` / `...-canary-20261205-01` |
| `preflight_authorization_id` | N/A | `owner-ds-stage1b-thinking-preflight-20261205-04` |
| 最多请求数 | **2** | **405**（`9 × 3 × 15`，0 重试，串行并发 `1`） |
| Tokens 上限 | 单笔 `observed_input_stop_tokens: [4096, 4096]` | **`19,200,000`**（单臂上限 `600,000`） |
| 本地最坏费用预留 | **`$0.20`**（`reserve_usd_cents: [10, 10]`） | **`$14.30`**（`input $0.56 / 1M`, `output $0.84 / 1M`） |
| `risk_acceptance` | `LOCAL_RESERVE_NOT_SUPPLIER_CAP` | `LOCAL_RESERVE_NOT_SUPPLIER_CAP` |
| 有效期 | 签发后 24 小时内单次有效 | 签发后 24 小时内单次有效 |

### 4.3 累计预算包络验证（绝不突破原 Stage 1B 已批准上限）

| 预算维度 | 原 Stage 1B 上限 | 父已占用（含未确认锁仓） | 新 Preflight `-04` | Subset `-01` 上限 | **三项最坏合计** | 剩余安全余量 |
|---|---:|---:|---:|---:|---:|---:|
| 请求数 | `765` | `202` | `2` | `405` | **`609`** | `156` |
| Tokens | `20,000,000` | `695,588` | `≤ 100,000` | `19,200,000` | **`≤ 19,995,588`** | `≥ 4,412` |
| 本地预留费用 | `$15.00000000` | `$0.41176912` | `$0.20000000` | `$14.30000000` | **`$14.91176912`** | `$0.08823088` |

### 4.4 硬性纪律承诺
1. 独立状态目录 `~/.lumen-exp002r-deepseek-stage1b-subset/`，绝不修改原 Stage 1B 目录、账本、报告或终态。
2. 原子父补跑排他锁（`parent-<hash>.claim` + `O_CREATE|O_EXCL`）：若本次 12 题再因上游传输中断而停机，立即停止，绝不发起第三次补跑。
3. 不启用自动重试、不降级切换模型、不修改共享 Core/Sub2API、不开展 Stage 2、不接入生产、不合并 `main`。
4. 报告永久保持 `SubsetOnlyNotFullFormalRun=true`、`StatisticalClaimAllowed=false`、`RouteIdentityStatus=ROUTE_IDENTITY_UNVERIFIED`、`ActualCostStatus=UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`；原 `S1-01..S1-08` 与本次 `S1-09..S1-20` 分别独立报告，汇总视图明确标注为探索性组合视图。
5. 完成后仅基于公开执行轨迹、工具日志、Verifier 与账本统计开展 §8 十点深度复盘与 §9 Adaptive Cognitive Intervention 设计建议（绝不读取隐藏推理）。
