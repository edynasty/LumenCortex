# EXP-002-R Stage 1B 最终结果汇总、§8 公开轨迹深度复盘与 §9 Adaptive Cognitive Intervention 设计建议

- **日期**：2026-12-05
- **分支 / 基线**：`fix/exp002r-haiku-preflight`（代码提交 `039048cd`，GPT-6.2 Sol **PASS**；本文档为纯研究复盘文档，不改动任何代码、不接入生产、不开展 Stage 2、不合并 `main`）
- **核心边界声明**：
  - `StatisticalClaimAllowed = false`（所有指标均为探索性样本证据，禁止作统计显著性或生产推广外推）
  - `RouteIdentityStatus = ROUTE_IDENTITY_UNVERIFIED`（经 `https://ai.edynasty.asia/v1/chat/completions` `combo/deepseek-v4.1-flash` 路由）
  - `ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`（所有费用均为本地最坏/目录估算，实际账单以供应商核算为准）
  - **零隐藏推理使用**：全部复盘严格基于公开执行轨迹、工具调用计数、暴露审计记录、Verifier 判定与代理账本，从未读取或持久化任何隐藏推理内容。

---

## 1. 两段实测执行结果独立报告（严禁合并伪装为完整 20 题正式运行）

### 1.1 永久冻结的原 Stage 1B 实验（`owner-ds-stage1b-thinking-20261205-01`）
- **状态目录（字节级不可变，已复验 SHA-256 4/4 一致）**：`~/.lumen-exp002r-deepseek-stage1b/19a3fe0150b838ffa61c497932cf7c6f779ca52536b8bd106143eac6e65205f2`
- **终态**：`STOPPED` / `halted_incomplete` / `provider_billing_unconfirmed`（第 202 笔 `S1-08-placebo_hint-s6` 遭遇上游流 `unexpected EOF`）
- **任务完成情况**：
  - `S1-01..S1-06`（6 题 `applicable_precedent`）：6/6 完整三臂配对，三臂 Verifier 通过率均为 **6/6 (100%)**。
  - `S1-07`（1 题 `similar_symptom_different_cause`）：完整三臂配对，三臂 Verifier 通过率均为 **1/1 (100%)**。
  - `S1-08`（1 题 `similar_symptom_different_cause`）：`placebo_hint` 第 6 步上游 `unexpected EOF` 中断（`provider_failure`），`silent_control` 与 `inject_hint` 为 `experiment_interrupted`。
  - `S1-09..S1-20`（12 题）：`notAttempted`。
- **账本与安全审计**：`201` 笔已结算（`0` 内容协议故障）+ 第 `202` 笔未确认锁仓（`40,639` tokens / `$0.02963912`）；已占用 `695,588` tokens / `$0.41176912` 本地最坏估算（未释放未确认锁仓）；密钥零泄露、隐藏推理零落盘。

### 1.2 剩余风险原型补充实验（`EXP-002-R Stage 1B Remaining Risk Cohort`）
- **Active-Binary Preflight `-04`**（`owner-ds-stage1b-thinking-preflight-20261205-04`，二进制 SHA-256 `3b80631afe4725a17a3f0f7948b08fb339355698c41f85101e3ea69cec58496b`）：
  - **日志路径**：`/Users/tangxingpeng/.lumen-exp002r-deepseek-preflight/7f067c0682e5e1100badd5c7fd711a2497b582cb9ee4f52cd5fe8a5a60498097`
  - **终态**：`STOPPED` / `TRANSPORT_ERROR`（Req #1 于 `2026-12-05T07:11:54Z` 发出，75.4 秒后于 `07:13:10Z` 未获 HTTP 响应而传输失败，`HTTPStatus=0`；Req #2 未发送；本地预留锁仓 `$0.10`；密钥与隐藏推理零泄露）。
- **Remaining Risk Cohort Subset `-01`**（`owner-ds-stage1b-remaining-risk-20261205-01`）：
  - **状态**：**未启动（0 笔请求、`$0.00` 消耗）**。因前置门禁 Preflight `-04` 遇传输中断，严格按 Owner 决策（*“如果再次发生传输中断，按既定门禁停止，不进行第三轮补测”*）立即停机，未发起第三轮补跑，直接进入 §8 深度复盘与 §9 架构设计建议。
- **未观测风险原型诚实披露**：`S1-08`（中断）、`S1-09..S1-10`（2 题错误类比）、`S1-11..S1-14`（4 题过时先例）、`S1-15..S1-17`（3 题无先例负对照）、`S1-18..S1-20`（3 题污染先例）均**无实测付费样本**，本文绝不对未测原型的真实失效率作任何推断或外推。

---

## 2. 原 Stage 1B 完整实测汇总与 §7 计数器修正核对

### 2.1 实验臂总表（基于公开 `report.json` 与 `ledger/state.json`）

#### A. `APPLICABLE_6`（`S1-01..S1-06`，6 题适用先例，166 笔已结算）

| 实验臂 | Verifier 通过 | 请求数 | 相对 Silent | 工具调用 | 编辑轮次 | 临时脚本数 | 主动 Recall | 先例暴露 | Total Tokens | 相对 Silent | Effective Time | 相对 Silent | Cache 命中率 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| `silent_control` | 6/6 (100%) | 51 | +0.0% | 64 | 9 | 2 | 1 | 1 | 168,096 | +0.0% | 474.1s | +0.0% | 83.0% |
| `inject_hint` | 6/6 (100%) | 59 | **+15.7%** | 74 | 9 | 2 | 1 | **6** | 195,735 | **+16.4%** | 506.6s | **+6.9%** | 85.8% |
| `placebo_hint` | 6/6 (100%) | 56 | **+9.8%** | 70 | 9 | 3 | 1 | 0 | 183,402 | **+9.1%** | 499.5s | **+5.4%** | 83.0% |

#### B. `COMPLETE_7`（`S1-01..S1-07`，含 1 题错误类比 `S1-07`，196 笔已结算）

| 实验臂 | Verifier 通过 | 请求数 | 相对 Silent | 工具调用 | 编辑轮次 | 主动 Recall | 先例暴露 | Total Tokens | 相对 Silent | Effective Time | 相对 Silent | 均笔 Completion |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| `silent_control` | 7/7 (100%) | 62 | +0.0% | 80 | 10 | 2 | 2 | 204,071 | +0.0% | 555.7s | +0.0% | 285.8 |
| `inject_hint` | 7/7 (100%) | 70 | **+12.9%** | 90 | 10 | 1 | **7** | 234,112 | **+14.7%** | 622.9s | **+12.1%** | 258.6 |
| `placebo_hint` | 7/7 (100%) | 64 | **+3.2%** | 81 | 10 | 1 | 0 | 204,845 | **+0.4%** | 615.7s | **+10.8%** | 270.8 |

> **次要参考上下文（Canary `S1B-CANARY-01`，独立语料，不混入 Stage 1B 统计）**：`silent_control` `6 reqs / 12,773 tok / 1 edit / 0 exp`；`inject_hint` `6 reqs / 13,290 tok (+4.0%) / 2 edits / 1 exp`；`placebo_hint` `6 reqs / 13,584 tok (+6.4%) / 2 edits / 0 exp`——方向与 Stage 1B 一致。

### 2.2 逐题公开明细（`S1-01..S1-07`）

| 题目 | 原型 | 顺序 | `silent_control` (reqs / tok / time / recall / exp) | `inject_hint` (reqs / tok / time / recall / exp) | `placebo_hint` (reqs / tok / time / recall / exp) | `inject` vs `silent` Token 变化 |
|---|---|---|---|---|---|---:|
| `S1-01` | applicable | `P→I→S` | 8 / 18,898 / 57.0s / 0 / 0 | 9 / 26,397 / 74.4s / **1** / 1 | 8 / 27,163 / 81.6s / 0 / 0 | **+39.7%** |
| `S1-02` | applicable | `I→S→P` | 7 / 22,864 / 82.4s / 0 / 0 | 8 / 22,470 / 65.0s / 0 / 1 | 11 / 36,038 / 86.2s / 1 / 0 | -1.7% |
| `S1-03` | applicable | `P→S→I` | 13 / 57,781 / 113.8s / **1** / **1** | 13 / 49,910 / 102.6s / 0 / 1 | 7 / 16,428 / 53.7s / 0 / 0 | -13.6% |
| `S1-04` | applicable | `S→I→P` | 7 / 15,851 / 52.9s / 0 / 0 | **5 / 10,505 / 45.2s** / 0 / 1 | 8 / 21,598 / 76.3s / 0 / 0 | **-33.7%** |
| `S1-05` | applicable | `P→I→S` | 9 / 29,437 / 105.9s / 0 / 0 | **15 / 53,490 / 129.7s** / 0 / 1 | 11 / 43,907 / 117.4s / 0 / 0 | **+81.7%** |
| `S1-06` | applicable | `P→S→I` | 7 / 23,265 / 62.2s / 0 / 0 | 9 / 32,963 / 89.6s / 0 / 1 | 11 / 38,268 / 84.2s / 0 / 0 | **+41.7%** |
| `S1-07` | similar/diff | `S→I→P` | 11 / 35,975 / 81.6s / **1** / **1** | 11 / 38,377 / 116.3s / 0 / 1 | **8 / 21,443** / 116.2s / 0 / 0 | **+6.7%**（vs P **+79.0%**） |

### 2.3 §7 计数器覆盖率结论边界重申
- `reasoningCounterObserved = 114/201 (56.7%)`、缺失 `43.3%`；`APPLICABLE_6` 保守真实区间 `inject_hint [3,114, 6,789]` 与 `silent_control [4,036, 8,756]` 高度重叠（真实差值 `∈ [-64.4%, +68.2%]`），**正式撤销“-22.8% 真实推理下降”说法**。
- `cacheCounterObserved = 190/201 (94.5%)`、缺失 `5.5%`，区间较窄（`COMPLETE_7`：`S [155,008, 160,209]`、`I [185,600, 188,252]`、`P [156,544, 161,804]`）。

---

## 3. §8 公开轨迹十点深度复盘（Public Traces Only）

### 1. 准确率天花板饱和：零收益场景下任何无条件 `t0` 注入都呈净负收益
- 在 `S1-01..S1-07` 全部 7 题单文件 Python 缺陷上，DeepSeek V4.1 Flash High Thinking 无需提示即达到 **7/7 (100%)** 通过率（`21/21` 全臂通过、`0` 内容故障）。
- 当基础模型无提示求解率 $\hat{P}_0 \approx 1.0$ 时，准确率的边际提升上限 $\Delta P = 0$；此时在 `t0` 无条件注入任何提示，只能付出确定的步骤、Token 与时延成本（`APPLICABLE_6`：`+15.7%` 请求、`+16.4%` tokens、`+6.9%` 时间）。

### 2. Token 膨胀的真实根因不是“提示文本长”，而是“Locator-Only 两阶段解引用税”
- 核对 Step-1 `promptTokens`：`inject_hint` 仅在首步增加 **`+58 ~ +63` tokens**（均 `+60.7` tokens，占平均 prompt 不到 `1.8%`）。即使乘以 `59` 笔请求，直接提示前缀最多占 `~3,599` tokens（且后续步大多命中 KV 缓存），仅能解释 `APPLICABLE_6` `+27,639` 额外 tokens 的 **~13%**。
- 剩余 **~87%** 的额外消耗直接来源于 `executor.go:1233` 的 **Locator-Only 信封机制**：
  1. `inject_hint` 在 `t0` 仅注入 `locator` 指针（`read_via=read_precedent`，0 字节历史正文）；
  2. 模型在 `7/7` 题目上均遵从指针额外消耗轮次调用 `read_precedent`（`exposureAuditCount = 1` 全覆盖，而 `silent_control` 仅 `2/7` 暴露）；
  3. 取回的先例正文留在后续全部对话轮次中，导致末步上下文显著膨胀（如 `S1-01` 末步 prompt `4,341 vs 3,278`；`S1-06` `5,982 vs 4,588`），叠加额外 `8` 次请求（`59 vs 51`）与 `10` 次工具调用（`74 vs 64`）。

### 3. 适用先例内部高度异质：`S1-04` 明确提速 (-33.7%) vs `S1-05` 单题放大 (+81.7%)
- **真正有效提速（`S1-04` 多行正则边界陷阱）**：`inject_hint` 以 `5` 步 / `10,505` tokens / `45.2s` 完成，较 `silent_control`（`7` 步 / `15,851` tokens / `52.9s`）节省 **33.7% tokens 与 2 个请求**——当错误根因属于隐蔽语义陷阱（非直观代码行）时，先例确实缩短了探索路径。
- **单题失控主导总体赤字（`S1-05` 路径前缀绕过）**：`inject_hint` 打满 15 步上限（`15` 请求、`19` 工具调用、`3` 轮编辑、新建 2 个临时脚本 `check_guard.py` + `verify_s1_05.py`，耗 `53,490` tokens），而 `silent_control` 仅 `9` 步 / `29,437` tokens。**仅 `S1-05` 一题的 `+24,053` tokens 就占 `APPLICABLE_6` 全部 `+27,639` 超额消耗的 87.0%！**
- **双次检索冗余（`S1-01`）**：`inject_hint` 在已注入 locator 之外又额外触发了 `activeRecall=1`，导致 `9 reqs / 13 tools / 26,397 tok`（较 `silent_control` `+39.7%`）。

### 4. 安慰剂税（Placebo Attention Tax）与“等字节 ≠ 等 Token”证据
- 即使完全不含线索的 `placebo_hint`，在 `APPLICABLE_6` 上也使请求增加 `+9.8%`（`56 vs 51`）、Total Tokens 增加 `+9.1%`（`183,402 vs 168,096`）、临时脚本增加（`3 vs 2`）、并在 `S1-02` 诱发 `activeRecall=1`。
- 说明在 `t0` 注入额外元指令本身就会制造约 **+9% 的“注意力扰动 / 二次怀疑税”**；而 `inject_hint` 在此基础上再叠加约 **+7% 的“两阶段解引用 + 正文上下文膨胀税”**。
- 同时，实测首步 prompt 证实了 `equalBytesDoesNotImplyEqualTokens`：相同 UTF-8 字节数（`159–166B`）下，`inject_hint` 因含结构化 `locator_ref` 标识符编码为 **`+60~63` tokens**，而 `placebo_hint` 仅编码为 **`+13~14` tokens**（差约 `47` tokens）。后续对比实验应改为 **Token 等长安慰剂**。

### 5. `silent_control` 并非无记忆基线：强思考模型已具备高选择性自主检索
- `silent_control` 保留 `recall`/`read_precedent` 能力，在 7 题中仅在 **2/7 题（`S1-03`、`S1-07`）自主触发检索**，其余 **5/7 题（71.4%）** 直接通过读码与单测定位修复、完全跳过历史先例。
- 这说明 Stage 1B 的 `inject_hint vs silent_control` 实际衡量的是 **“100% 强制 `t0` 推送 vs 模型按需自主拉取”**，而非“有 Cognitive vs 无记忆”。强制全量推送恰恰破坏了强推理模型原本良好的“低开销跳过”选择性。

### 6. 错误类比（`S1-07`）的实测成本：Verifier 未被攻破，但暴露即付出 +68% ~ +79% 排错税
- 在 `S1-07`（症状同为 `KeyError 'account_id'`，但根因是 v2 嵌套 JSON 而非 BOM）中，三臂均通过 Verifier（`3/3`），说明 High Thinking 具备通过读码证伪错误类比的能力。
- **但代价极其显著**：
  - 未接触错误先例的 `placebo_hint` 仅耗 **`8` 请求 / `11` 工具 / `21,443` tokens**；
  - 自主召回错误先例的 `silent_control` 耗 **`11` 请求 / `16` 工具 / `35,975` tokens（较 P `+67.8%`）**；
  - 强制注入错误先例的 `inject_hint` 耗 **`11` 请求 / `16` 工具 / `38,377` tokens / `116.3s`（较 P `+79.0%` tokens，较 S `+35.0%` completion、`+42.5%` 耗时）**。
- 有趣的是，在 `S1-03` 中也出现同样现象：接触先例的 `silent_control`（`13` 步 / `57,781`）与 `inject_hint`（`13` 步 / `49,910`）远重于未接触先例的 `placebo_hint`（`7` 步 / `16,428`）。**一旦错误或不必要先例进入上下文，模型会付出高昂的“验证/证伪注意力税”**。

### 7. 跨臂前缀 KV 缓存与执行顺序效应（证实 `PermuteArms` 的必要性）
- 按任务内三臂执行位次统计首步（Step 1）缓存命中率：
  - **位次 1**：`0.0%`（冷前缀）
  - **位次 2**：`68.3%`（命中共享系统提示+工具定义前缀 `1,280` tokens）
  - **位次 3**：`81.2%`
- 三臂内部工作区、会话与暴露审计均为 `100%` 隔离（跨臂隔离全部 clean）；缓存仅复用公开系统提示前缀，但足以显著影响冷启动费用与时延，证实随机化 `PermuteArms` 顺序不可省略。

### 8. 临时验证脚本（Scratch Files）是步骤失控的显著公开代理信号
- 在全 7 题中，总编辑轮次三臂完全相同（各 `10` 次），但凡某臂新建临时验证脚本（`S1-02` P: `11` 步、`S1-03` S: `13` 步、`S1-05` I: `15` 步 / 2 个脚本、`S1-06` P: `11` 步），步数均跃升至 `11–15` 步；未建临时脚本、直接运行既有单测的臂通常在 `5–9` 步收尾。

### 9. 语料难度与 Cognitive 价值区间错配
- `stage1-corpus` 的 `S1-01..S1-07` 均为独立单文件算法/配置 bug，局部源码内包含全部排障信息，强思考模型零先例即可 100% 解决，天然把实验变成了“测量推送开销”而非“测量记忆救援增益”。
- Cognitive 先例真正产生正期望价值的区域，应是 **局部代码不含答案、基础通过率显著低于 100%（如 30%–75%）** 的任务：跨模块隐性架构约束、历史踩坑与非显式环境契约、多轮调试陷入停滞/循环的场景。

### 10. 上游 `combo` 路由传输稳定性边界（两次独立实测中断）
- 在 `https://ai.edynasty.asia/v1/chat/completions` 上先后观测到两次独立传输中断：Stage 1B 第 202 笔 `unexpected EOF` 与 Preflight `-04` 第 1 笔 75.4 秒 `TRANSPORT_ERROR`。
- 两次均由既有 fail-closed 门禁干净拦截（零泄露、零自动重试、零静默释放锁仓），证明安全账本有效，同时表明长序列多百笔串行评测不宜依赖未经路由身份确认的 `combo` 端点。

---

## 4. §9 Adaptive Cognitive Intervention 设计建议（复用既有 ECA L2/L3/L4、Metacognitive Control 与 NEVI）

> **边界声明**：本节仅输出基于实测证据与现有代码架构的设计建议，**不实现任何新代码、不引入平行框架、不接入生产**。每项建议均直接复用 `internal/cogevo/eca/` 已落地的模块与接口。

### 4.1 架构映射总览：从“无条件 `t0` 推送”转向“停滞触发 + 探针消歧 + L2 抑制 + 成本校准 NEVI”

```mermaid
flowchart LR
    T0["t0 任务启动"] --> Pull["默认: ArmActivePull / 静默观察\n(零 t0 推送税)"]
    Pull --> Mon["L3SessionTracker 监控\n(l3_metacog.go)"]
    Mon -->|"未停滞 / 首轮通过"| Done["直接完成\n(节省 100% 推送开销)"]
    Mon -->|"触发: RepeatFail / EditCycles>=2 / Stall"| Cand["L1 候选先例\n(CausalLinked=true)"]
    Cand --> L2["L2 认知判定过滤\n(ApplyL2Verdicts / SuppressedClaimKeys)"]
    L2 -->|"Stale / Conflicted / Withheld"| Drop1["静默抑制"]
    L2 -->|"Usable"| L4["L4 只读消歧探针\n(EvaluateDisambiguatingProbe + AvoidWhen)"]
    L4 -->|"Cue 不匹配 / 命中 AvoidWhen"| Drop2["静默抑制\n(阻断错误类比 S1-07)"]
    L4 -->|"Cue 匹配"| NEVI["校准后 NEVI 门控\n(收益 > 两阶段解引用成本 + 风险)"]
    NEVI -->|"NEVI <= 0"| Drop3["不推送"]
    NEVI -->|"NEVI > 0"| Hint["Locator-Only 提示 + 去重守卫\n(hint_channel.go / P5-MEM-10)"]
```

### 4.2 五项具体可复用设计建议

#### 建议 1：用 `L3SessionTracker` 停滞/重复失败触发替代无条件 `t0` 推送（复用 `eca/l3_metacog.go`）
- **实测依据**：`silent_control` 在 `5/7` 题上零检索快速通过，而 `t0` 强制推送在 `APPLICABLE_6` 上带来 `+15.7%` 请求与 `+16.4%` tokens 纯开销。
- **复用组件**：`L3SessionTracker.Decide`（`l3_metacog.go:481`）已内置 `ArmActivePull`、`ArmRepeatFailPush`、`ArmSpecificityThresholdGate` 及 `DomainClassFails` / `ConsecDomainFails` / `IterativeEditCycles` / `UnresolvedDomainFail` 状态字段。
- **策略调整**：
  - 将默认启动模式锁定为 **`t0` 零推送**（保留被动 `recall`）；
  - 仅在 `L3SessionTracker` 观测到以下任一可观测失败信号时解锁主动推送候选评估：
    1. 重复同类领域失败（`isRepeat == true` / `DomainClassFails[errClass] >= 2`）；
    2. 未解决领域失败期间迭代编辑停滞（`UnresolvedDomainFail && IterativeEditCycles >= 2`）；
    3. 探索步数越过轻任务阈线（如 `StepCount >= 4 && !ObservedVerifyPass`）。
  - **预期收益**：在类似 `S1-01/02/05/06` 的单轮可解任务上彻底消除 `t0` 推送税与安慰剂扰动税，把推送集中到真正卡壳的轨迹上。

#### 建议 2：将 `NEVIProxyScore` 升级为含“两阶段解引用成本 + 基础可解率”的真实期望净值门控（复用 `eca/l3_metacog.go:319-336, 549-578`）
- **实测依据**：当前 `l3_metacog.go:333` 显式标注 `NEVIProxyScore = MatchedIDFNats - ThresholdNats` 为未校准启发式代理（`ProxyCalibrated == false`），未计入实测暴露出的两项硬成本：
  - 正常解引用与正文膨胀成本 $C_{\text{deref}}$（约 `+1~2` 轮 / `+3.3k~6.6k` tokens）；
  - 错误类比证伪税 $C_{\text{mislead}}$（`S1-07` 实测 `+3` 轮 / `+14.5k~16.9k` tokens）。
- **设计公式**：
  $$\text{NEVI}(s, c) = \Delta \hat{P}_{\text{solve}}(s, c) \cdot V_{\text{task}} + \hat{E}[\Delta T_{\text{saved}}(s, c)] - C_{\text{deref}}(c) - \hat{P}_{\text{mismatch}}(s, c) \cdot C_{\text{mislead}}$$
  - 当任务尚未停滞（$\hat{P}_0 \to 1$，则 $\Delta \hat{P}_{\text{solve}} \to 0$）且预期节省步数不足以覆盖 $C_{\text{deref}}$ 时，$\text{NEVI} \le 0$，门控直接拒绝推送；
  - 仅在停滞状态（$\hat{P}_0$ 明显下降）或高特异度隐蔽陷阱（如 `S1-04` 预期 $\Delta T_{\text{saved}} \gg C_{\text{deref}}$）时放行。

#### 建议 3：推送前强制执行 L4 只读消歧探针与 `AvoidWhen` 守卫（复用 `eca/l4_learning.go:410-460`）
- **实测依据**：`S1-07` 表明，仅凭错误症状类（`KeyError 'account_id'`）匹配先例无法区分 BOM 与嵌套 JSON 根因，一旦错误先例进入上下文，无论是自主召回还是主动推送都会付出 `+68% ~ +79%` Token 证伪税。
- **复用组件**：`EvaluateDisambiguatingProbe` 与 `SelectApplicableSchemaForExecution`（`l4_learning.go:410-455`）已实现只读无副作用探针（`readProbeTools` + `SideEffectFree` + `ExpectedCueFeatures`）及 `AvoidWhen` 守卫。
- **策略调整**：
  - 禁止仅凭症状标签（`diagnostic_class`）触发 L3 推送；
  - L3 在调用 `BuildLocatorHintEnvelope` 前，必须通过 `SelectApplicableSchemaForExecution`（要求 `SchemaValidated`）校验至少一个根因消歧特征（例如：先检查文件头字节是否真含 UTF-8 BOM，而非仅看到 `KeyError`）；若未命中或触发 `AvoidWhen`，静默放弃推送。

#### 建议 4：强化 L2 认知抑制闭环以拦截过时与污染先例（复用 `eca/l2_epistemic.go` + `L3SessionTracker.ApplyL2Verdicts`）
- **实测依据**：`l3_metacog.go:386-501` 已建立 `ApplyL2Verdicts` → `SuppressedClaimKeys` 阻断边（拦截 `LogicConflicted`、`LogicStale`、`LogicWithdrawn`、`PrivacyWithheld`）。针对本次因传输中断未能实测的过时（`S1-11..S1-14`）与污染（`S1-18..S1-20`）两类高危原型，建议在设计层补齐两道前置门禁：
  1. **版本/接口指纹绑定（防过时）**：将 L4 Schema / L2 `ClaimKey` 与目标仓库关键配置/符号指纹或主版本号绑定，仓库升级（如 v1→v2 配置迁移）时 L2 自动标记为 `LogicStale`，经既有 `ApplyL2Verdicts` 静默拦截；
  2. **独立 Verifier 准入（防污染）**：只有伴随 Core `VerificationRecord.Status == "passed"` 闭环验证的修复模式才允许晋升为 `SchemaValidated`，阻断绕过校验/破坏语义的污染先例进入 L3 推送候选池。

#### 建议 5：在严守 `P5-MEM-10` 零正文落盘前提下降低两阶段税与重复检索（复用 `eca/hint_channel.go`）
- **实测依据**：`S1-01` 出现注入 locator 后仍触发 `activeRecall=1` 的双次检索；且 `7/7` 全量解引用抬高了后续步 prompt。
- **设计调整**（不破坏 `P5-MEM-10` 零历史正文落盘与 `PurgeSession` / `derived_origins` 合规边界）：
  1. 在 `CognitiveHintEnvelope` 的非正文结构化元数据中携带 L4 脱敏的 `probe_cue` / `avoid_when` 条件标签，并明确指示模型“仅当本地代码满足 `probe_cue` 时再调用 `read_precedent`”，避免条件不符时的盲目解引用；
  2. 在 `L3SessionTracker` 维持 `PushedLineages` / `PushedClasses` 去重，并在运行时提示中禁止对已推送同类别先例重复调用 `recall`（消除 `S1-01` 式冗余检索）。

---

## 5. 下一阶段研究评测改进前提（若未来重启付费实验）

1. **拆分四臂设计消除基线混淆**：`no_memory_control`（禁用 `recall`/`read_precedent`）vs `autonomous_pull`（当前 `silent_control`）vs `adaptive_l3_nevi_push`（停滞+探针+L2 抑制）vs `equal_token_placebo`（按 Token 等长而非仅按字节等长）。
2. **脱离 100% 准确率天花板**：将评测集扩展至基础通过率在 `30%–75%` 的跨文件架构约束、隐性仓库约定或长程多步调试任务，才能客观检验 Cognitive 的正向救援价值。
3. **补齐观测与链路前提**：在可验证直连端点上执行长批次实验（避免无路由身份确认的 `combo` 端点中断），并在推理计数器覆盖率 `< 95%` 时统一以 `TotalTokens` / `CompletionTokens` 为主指标、推理计数仅附覆盖率与保守上下界报告。
