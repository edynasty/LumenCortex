# EXP-002-R：DF-8 配对分叉（Paired-Fork）在线因果验证协议与离线预检包（Phase 7 加固版）

- **当前准入状态**：**`NOT_READY`（严禁发起任何付费模型调用；`AllowPaidNetwork = false` 硬锁定；本阶段仅批准离线协议、离线预检执行器、唯一预算权威与本地回环代理验证！）**
- **修订日期**：2026-12-03（Phase 6 吸收 Opus `P5-LOOP-07..12` 与 Astra `ADM-01..21`；Phase 7 补齐 Astra `P6-EXP002R-01..06`）
- **可执行离线预检器与代理**：[`internal/cogevo/cmd/exp002r-runner/main.go`](../../../internal/cogevo/cmd/exp002r-runner/main.go)（测试：[`runner_test.go`](../../../internal/cogevo/cmd/exp002r-runner/runner_test.go)、[`runner_phase6_test.go`](../../../internal/cogevo/cmd/exp002r-runner/runner_phase6_test.go)、[`runner_phase7_test.go`](../../../internal/cogevo/cmd/exp002r-runner/runner_phase7_test.go)）
  - **诚实范围声明（`ADM-06` / `P5-LOOP-12`）**：本二进制的当前实现范围为 **`offline_preflight_and_admission_proxy_only_no_live_agent_executor`**（离线预算/功效/V1–V3 预检 + fail-closed 本地回环准入代理）；真实多轮 Core Agent 分叉执行与状态恢复编排须在 G1–G4 获批后于研究隔离开关下另行接入，不将离线预检全绿夸大为在线执行器就绪。
- **Phase 7 字节级可复现离线预检工件**：[`EXP-002-R/offline-dry-run-phase7.json`](EXP-002-R/offline-dry-run-phase7.json)（`-fixed-timestamp=2026-12-03T00:00:00Z`，双次重跑 SHA-256 逐字节一致：**`bb9577e6b95aaf6b03dd1faba63d66e0b0e50a9f22e7839b2aa5644cd2250e7a`**，`allOfflineGatesPass: true`，`externalNetworkDialAttempts: 0`）
- **历史冻结工件（只读保留，执行器硬拒绝原地覆盖，`ADM-20`）**：
  - Phase 6：[`EXP-002-R/offline-dry-run-phase6.json`](EXP-002-R/offline-dry-run-phase6.json)（SHA-256 `a12d2a0ddd32527b843f3fdab072939500823474bf9dbadeac301154b1b61f6e`）
  - Phase 5：[`EXP-002-R/offline-dry-run.json`](EXP-002-R/offline-dry-run.json)（SHA-256 `9bc30c51e087927ac4c1a4f8da0bcd21804392c7ec70ab874e5e5941f5c6e1cc`）
- **模型与密钥硬规则（Owner 2026-11-02 / 2026-11-03）**：固定单模型 **`deepseek-v4.1-flash`**（DeepSeek V4.1 Flash 1017），**复用现有授权 Sub2API Key 与既有路由，严禁创建/轮换/更改任何现有 Key 的配额、过期时间或权限**；不使用 Claude；严禁触碰正式 TB2 数据集、运行器、Docker 配置或历史账本。

> [!CAUTION]
> **保持 `NOT_READY` 的四项硬准入门（G1–G4 全部留证并获 Owner 书面授权前，绝不解锁 `AllowPaidNetwork`）**：
> - **G1（双独立审核通过）**：Gemini Carbon 与 Astra 6.1 独立复验 Phase 6 分支并确认协议与代理无 `OPEN` 阻塞项；
> - **G2（研究态隔离开关 + `ID-10` 生产接线就绪）**：仅在研究配置下启用 Locator-only `OriginCognitiveHint`（`IDEP-P5-2`）与 `derived_origins` 边追踪，不污染默认 CLI/Desktop 路径，并为在线传输层配置安全认证透传（`ForwardAuthHeader`）与合理长超时；
> - **G3（冻结独立隔离任务仓清单）**：将当前 4 类行为级离线 V1–V3 合成骨架扩充至 20 个（试点）/ 120 个（正式）独立隔离 Git 任务仓及配套外部确定性行为 Verifier，冻结 `MANIFEST.sha256`；
> - **G4（Owner 逐阶段书面批准）**：先批工程试点（`1,300` 总请求硬上限），试点报告审结后再另批正式研究（`7,500` 总请求硬上限）。

---

## 1. 预注册单因子配对分叉设计（修复 `P5-LOOP-07` 与 `ADM-01/02`）

### 1.1 唯一主终点与单一主要对比（杜绝多机制混并）

- **唯一主要终点（Primary Endpoint）**：分支结束时（在 `MaxStepsPerBranch = 15` 步与 `900 s` 超时内）由**工作区外部确定性行为 Verifier** 判定的二值通过/失败（`pass ∈ {0, 1}`）。
  - **单分叉胜负（Win）操作化定义**：对同一分叉点 $f$ 上的配对二元组 $(Y_{\text{inject}}, Y_{\text{control}}) \in \{0,1\}^2$：
    - `inject_win` 当且仅当 $(1, 0)$；
    - `control_win` 当且仅当 $(0, 1)$；
    - **平局（Tie）**：$(1, 1)$ 与 $(0, 0)$，不计入符号检验分歧对数 $d = n_{10} + n_{01}$，但**必须**在结果表中完整报告 $(n_{11}, n_{10}, n_{01}, n_{00})$ 与绝对通过率差 $\Delta = (n_{10}-n_{01})/N$。
- **冻结的三分支单因子定义（彻底消除 `ADM-02` 歧义与三机制混并）**：
  - **三分支完全共享的底座**：所有三分支在分叉前后的工具集合、**主动 `Recall` 工具可用性**、审批策略、沙箱、Verifier 与剩余预算 **100% 完全相同**；
  - **`inject_hint`（治疗分支 — 单一机制）**：仅在分叉时刻 $t^*$ 通过 `DF-6` 追加式 **Locator-only `OriginCognitiveHint`** 通道注入**单一机制**的先例定位符（指向已验证解决的 L1 历史先例会话/序号，**零历史正文落盘**，引导模型按需通过宿主授权路径读取并校验；L4 跨会话 Schema 迁移对比另立独立队列 M2，绝不与 M1 混池）；
  - **`silent_control`（冻结静默对照）**：在 $t^*$ **零动态提示注入**（删除 Phase 5 “或 `error_pull_prompt` 静态基线”的模糊表述！主动 `Recall` 工具与系统提示在三分支中完全一致，使 `inject_hint vs silent_control` 成为严格单因子对比）；
  - **`placebo_hint`（精确等字节安慰剂对照）**：在 $t^*$ 通过同一 `OriginCognitiveHint` 通道注入**逐字节等长**（`len(placeboMsg.Content) == len(injectMsg.Content)`，已由 `exp002r-runner` 实测校验）的无信息中性占位定位信封，用于剥离“格式重聚焦效应”与“真实先例定位信息内容效应”。

### 1.2 形式化分叉时刻谓词 $t^*$、快照绑定与分支顺序随机化

1. **形式化 $t^*$ 触发谓词（非举例定义）**：在任务基线预分叉流（步数 $t \in [1, \text{PreforkMaxSteps}=10]$）中，取**首次**同时满足以下全部条件的工具调用结束时刻为 $t^*$：
   - `call.Outcome == monitor.Failed` 且 `ClassifyEtiology(call) == EtiologyDomainExecution`；
   - `L1 NavIndex` 在严格时间因果守卫（`prior.UpdatedAt <= activeStart`）、同血缘排除（`prior.LineageRoot != current.LineageRoot`）与实时 `source_fences` 授权检查下，命中至少 1 条同错误类已解决先例；
   - 该候选通过 `SpecificityThresholdGate`（首次失败 `ExcessInfoNats >= 14.4`，同类/同实体重复域失败 `>= 8.31`）且 L2 对其绑定主张判定 `Usable == true`。
   - 若任务在 $t \le 10$ 内结束或未触发 $t^*$，记为 `forkless_task`（计入 `ForklessTaskAllowance` 预算，不计入配对分叉样本 $N$）。
2. **完整快照绑定（`ADM-18`）**：在 $t^*$ 计算并校验 `PreForkFullSnapshotHash`，绑定：(a) 全部工作区文件路径、**POSIX 文件权限位**与字节内容；(b) 精确 **`git rev-parse HEAD`** 与 `git status --porcelain`；(c) 至 $t^*$ 为止的精确对话前缀 SHA-256（`PreForkConvPrefixHash`）。
3. **分支执行顺序随机化（`P5-LOOP-07`）**：每个分叉点使用预注册确定性种子随机置换 `[inject_hint, silent_control, placebo_hint]` 的执行顺序，消除上游延迟/网关缓存漂移引起的顺序混杂。

### 1.3 互斥判定规则、多重比较校正与缺失处理（`ADM-01` / `P5-LOOP-07`）

- **主要对比与次要对比层级（Holm-Bonferroni 校正）**：
  - **主要假设 $H_{\text{primary}}$**：`inject_hint` vs `silent_control`（严格双侧精确二项符号检验，$\alpha = 0.05$）；
  - **次要机制敏感性对比 $H_{\text{placebo}}$**：`inject_hint` vs `placebo_hint`（检验真实信息内容净增益；若联合宣称两项显著，采用 **Holm-Bonferroni** 逐步校正：较小 $p$ 须 $\le 0.025$，较大 $p$ 须 $\le 0.05$）；
  - **次要效率与行为观测终点（不计入主显著性门控，完整并列报告）**：`TOTAL TOKENS`（缓存单列不双计）、`EFFECTIVE TIME`、`ACTUAL COST USD`（缺失标 `UNKNOWN`）、`cached_tokens` 命中率、定位符解析率、先探针再修复遵从率；
  - **独立跨会话学习队列（M2）**：待 M1 证实先例定位推送具备正向净收益后再单独预注册，比较“有 L4 历史反例抑制/闭合笔记回流”vs“无 L4 回流”。
- **互斥决策规则（仅适用于正式研究 $N=120$；工程试点 $N=20$ 严禁下显著性结论）**：
  - **`SUPPORT`（支持）**：$H_{\text{primary}}$ 精确双侧 $p \le 0.05$ **且** $n_{10} > n_{01}$（正向胜出）**且** `inject_hint` 对 `placebo_hint` 点估计非负（若同时要求机制确证，则两对比须通过 Holm-Bonferroni）；
  - **`FALSIFY`（证伪）**：满足以下任一条件：(a) $H_{\text{primary}}$ 精确双侧 $p \le 0.05$ 且 $n_{01} > n_{10}$（显著退化）；或 (b) $d \ge 25$ 且针对分歧胜率 $p_{\text{win}} = n_{10}/d$ 计算的精确双侧 95% Clopper-Pearson 置信区间上界严格小于 **`0.55`**（即分歧胜率超额量 $p_{\text{win}} - 0.50 < +0.05$，`P6-EXP002R-02` 明确参数尺度为二项分歧胜率，而配对绝对通过率差 $\Delta = (n_{10}-n_{01})/N$ 另附配对区间并列报告）；或 (c) `inject_hint` 显著劣于 `placebo_hint`（$p \le 0.025$ 且负向）；
  - **`INCONCLUSIVE`（证据不足）**：上述两者均未触发（例如分歧对数 $d$ 不足或 95% 区间同时跨越 $0$ 与 $+0.15$）。
- **缺失与上游故障处理**：仅当某分支发生经审计确认的非模型上游故障（SSE 截断/EOF/5xx/环境异常）时，保留原始记录并允许从同一 $t^*$ 快照独立恢复最多 2 次；若 2 次恢复后仍不可用，该分叉记为 `infra_incomplete`，同时报告完整配对分析（Complete-Pair）与最坏情况边界敏感性（Worst-Case ITT Bounds）。模型正常完成但验证失败**绝不重试**。

---

## 2. 精确双侧条件与无条件功效表（修复 `P5-LOOP-08`、`ADM-03`、`ADM-04`）

> [!NOTE]
> - **引用精确修正（`ADM-04`）**：Opus Phase 4 报告 `LEARNING_AND_CAUSALITY_REVIEW.md:109` 正文标注双侧 $\alpha=0.05$，但其脚本 `raw/exp002r_paired_power.py` 在 **`:4`** 注释说明单侧并在 **`:26`** 执行单侧判定 `if d and sf(n10, d) < alpha:`（`:13` 为 `def sf(k, n):` 辅助函数）。
> - **无条件功效修正（`P5-LOOP-08` / `ADM-03`）**：真实运行时分歧对数 $D \sim \text{Binomial}(N, r_{\text{disc}})$ 为随机变量。Phase 5 将条件于固定 $d=30$ 的 `80.3%` 误写为 “100 分叉达到 $\ge 80\%$ 功效”——实际对随机 $D \sim \text{Binomial}(100, 0.30)$ 求期望的**无条件功效仅为 `74.66%`**（Holm $\alpha=0.025$ 下仅 `66.10%`）。Phase 6 因此将**正式研究样本量上调至 `N = 120` 分叉**（无条件主对比功效 **`83.34% >= 80%`**）。

### 2.1 无条件精确双侧功效表（$D \sim \text{Binomial}(N, 0.30)$，$p_{\text{win}}=0.75$，由 `exp002r-runner` 精确计算）

| 分叉总数 $N$ | 期望分歧对 $E[D]$ | 检验水平 $\alpha_{\text{two-sided}}$ | 精确无条件功效 | 精确无条件零假设拒绝率 | 阶段定位 |
|---:|---:|---:|---:|---:|---|
| **`20`**（Stage 1 试点） | `6.0` | `0.050` | **`9.90%`** | `1.30%` | **仅工程可行性试点**（测分歧率/缓存/遵从率，**严禁做显著性宣称**） |
| `20` | `6.0` | `0.025` | `4.92%` | `0.46%` | 同上（Holm 档） |
| `100`（Phase 5 旧设计） | `30.0` | `0.050` | `74.66%` | `3.07%` | **低于 80% 门线（已废弃）** |
| `100` | `30.0` | `0.025` | `66.10%` | `1.64%` | 低于 80% 门线 |
| **`120`**（**Stage 2 正式研究**） | `36.0` | `0.050` | **`83.34%`** | `3.31%` | **主对比满足 $\ge 80\%$ 无条件功效** |
| `120` | `36.0` | `0.025` | `76.07%` | `1.69%` | 若需 Holm 双对比均 $\ge 80\%$ 见 `N=150` |
| `150`（双对比满功效参考） | `45.0` | `0.050` / `0.025` | `91.60%` / **`86.11%`** | `3.60%` / `1.71%` | 备选扩样参考 |

### 2.2 条件于固定分歧对 $d$ 的精确双侧 $\alpha=0.05$ 功效参考

| $d$ | $k_{\text{crit}}$ | $\alpha_{\text{exact}}$ | $p_{\text{win}}=0.70$ | $p_{\text{win}}=0.75$ | $p_{\text{win}}=0.80$ | $p_{\text{win}}=0.85$ |
|---:|---:|---:|---:|---:|---:|---:|
| `10` | `9` | `0.0215` | `14.9%` | `24.4%` | `37.6%` | `54.4%` |
| `20` | `15` | `0.0414` | `41.6%` | `61.7%` | `80.4%` | `93.3%` |
| `30` | `21` | `0.0428` | `58.9%` | `80.3%` | `93.9%` | `99.0%` |
| `36` | `25` | `0.0288` | `60.9%` | `83.3%` | `95.8%` | `99.5%` |
| `40` | `27` | `0.0385` | `70.3%` | `89.7%` | `98.1%` | `99.9%` |
| `50` | `33` | `0.0328` | `78.2%` | `94.5%` | `99.4%` | `99.98%` |

---

## 3. 唯一统一预算权威（修复 `P5-LOOP-09`、`ADM-05/07/11`）

由 [`BudgetConfig.Validate()`](../../../internal/cogevo/cmd/exp002r-runner/main.go) 单一代码结构强制校验精确分解等式，彻底废除所有历史冲突数字（`720` / `900` / `1,080` / `4,500`）：

$$\text{MaxRequests} = \underbrace{(N_{\text{fork}} + N_{\text{forkless}})\cdot S_{\text{prefork}}}_{\text{PreforkMaxRequests}} + \underbrace{N_{\text{fork}} \cdot 3 \cdot S_{\text{branch}}}_{\text{BranchMaxRequests}} + \underbrace{N_{\text{rec\_tasks}} \cdot R_{\max} \cdot S_{\text{branch}}}_{\text{RecoveryReserveRequests}}$$

| 阶段 | 分叉数 $N_{\text{fork}}$ | 无分叉冗余 $N_{\text{forkless}}$ | 预分叉预算（10 步） | 三分支预算（15 步） | 独立上游恢复冗余（$\le 2$ 次/题） | **唯一权威总硬上限 `MaxRequests`** | 并发硬界 | 单分支超时 | `AllowPaidNetwork` |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| **Stage 1：工程试点** | `20` | `5` | `250` | `900` | `150`（`5×2×15`） | **`1,300`** | `<= 2`（硬校验） | `900 s`（硬校验） | **`false`（锁定）** |
| **Stage 2：正式研究** | `120` | `30` | `1,500` | `5,400` | `600`（`20×2×15`） | **`7,500`** | `<= 2`（硬校验） | `900 s`（硬校验） | **`false`（锁定）** |

- **独立恢复计量（`ADM-05`）**：上游故障恢复请求使用专用分支标签 `exp002r/<stage>/recovery/<fork>/s<step>` 与 `X-Recovery-Attempt: 1|2`，由 `AdmissionProxy` 记入独立计数器 `RecoveryForwardedCount <= RecoveryReserveRequests` 与 `TaskRecoveryRetries[fork] <= 2`，**不侵占**正常分叉分支的 15 步限额；
- **逐分支步数防失控（`ADM-10`）**：`AdmissionProxy` 解析五段标签并按 `BranchSteps[stage/branch/fork]` 强制单分支 $\le 15$ 步（预分叉 $\le 10$ 步），杜绝单一失控分支耗尽全局预算；
- **Owner 2026-11-03 成本原则**：不以累计美元封顶作为自动停止条件；上述上限为防失控工程护栏，且全程不修改任何现有 Sub2API Key 的配额/权限/过期时间。

---

## 4. Phase 7 离线可执行验证与代理加固结果（修复 `P5-LOOP-10/11/12`、`ADM-09..21`、`P6-EXP002R-01..06`）

### 4.1 复现命令（零付费、零外网、不覆盖 Phase 5/6 冻结工件）

```bash
go test -race -count=1 -v ./internal/cogevo/cmd/exp002r-runner/...
go run ./internal/cogevo/cmd/exp002r-runner -mode=dry-run \
  -fixed-timestamp=2026-12-03T00:00:00Z \
  -out docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json
```

### 4.2 实测结果总览（[`offline-dry-run-phase7.json`](EXP-002-R/offline-dry-run-phase7.json)，全部运行期实测、零自证常量）

1. **Fail-Closed 持久化与准入代理（`P5-LOOP-10/11/12`、`ADM-05/09/10/11/12/15`、`P6-EXP002R-04..06`）**：
   - **持久化失败即闭（`ADM-09` / `P5-LOOP-10`）**：将状态目录设为只读 `0500` 后发起请求，代理回滚全部内存预留（含 `RecoveryAttemptSteps`）并返回 **`HTTP 503`（`PERSISTENCE_FAILED_CLOSED`）**，上游命中严格 **`0`**；启动时拒收 0 字节损坏状态文件与 `Stage` 不匹配状态文件；
   - **严格 JSON 单键解析与规范重序列化（`P5-LOOP-11`）**：拒收重复 `"model"` 键、大小写折叠 `"MODEL"` 键（`HTTP 400`，`0` 上游命中），转发规范重序列化 JSON；超 2 MiB 请求体返回显式 **`HTTP 413`**（`ADM-12`）；
   - **唯一 ID、结构化标签、名义步数界、单分支/单次恢复步数与独立恢复池（`ADM-05/10/11`、`P6-EXP002R-04/05`）**：重复 `X-Request-ID` 返回 `HTTP 409`；非法 `X-Exp-Tag` 或名义步数越界（如 `s99`、`prefork/s11`）返回 `HTTP 400`（`STEP_OUT_OF_RANGE`）；`RecoveryReserveRequests == 0` 立即拦截所有 `recovery` 请求（`HTTP 429 RECOVERY_RESERVE_EXHAUSTED`）；每次恢复尝试独立限 `MaxStepsPerBranch = 15` 步且跨重启持久化（`HTTP 429 RECOVERY_STEP_CAP_REACHED`）；并发突发实测 `maxObservedInFlight == 2 <= 2`；账本 `Seq` 严格单调唯一；
   - **本地网关 `:18080`（含前导零 `:018080`）与 `DialContext` 双层阻断（`P5-LOOP-12`、`P6-EXP002R-06`）**：构造期解析数值端口拒绝 `18080`/`018080` 与一切非 loopback 主机，自定义 `http.Transport.DialContext` 在拨号前后二次核验解析 IP 为 loopback 且端口 `!= 18080`；运行期实测 `upstreamAuthHeadersObserved == 0`、`externalNetworkDialAttempts == 0`。
   - **账单边界声明**：本地 `AdmissionProxy` 的 `MaxRequests` 为绑定单状态文件的请求次数与并发工程护栏，不等同于 Sub2API 网关侧的实际美元账单硬上限。
2. **非空转 V1–V3 行为与通道隔离预检（4 类任务骨架，`100% PASS`）**：
   - **V1 行为级外部 Python Verifier（`ADM-17`）**：4/4 任务全部通过四类补丁测试：`goodPatch` 通过；**`wrongPlusAnswerLinePatch`（错误逻辑 + 注释/变量塞入答案串）全部失败**；`stalePatch` 全部失败；`blindEditPatch` 全部失败；
   - **V2 非空转前序会话泄漏扫描 + 双正对照（`ADM-16`）**：为每任务构建真实前序会话目录写入 `SECRET_*`，扫描全工作区（含未跟踪文件）与 `git log --all -p`——洁净候选 4/4 `CLEAN`；**植入未跟踪文件正对照 4/4 检出 `DIRTY`**；**植入 Git 历史后删除正对照 4/4 检出 `DIRTY`**；
   - **V3 全快照绑定 + 真实 `DF-6` 等字节通道（`ADM-02/18/19`）**：正例验证 `chmod 0755`、新增提交与改动对话前缀均改变 `PreForkFullSnapshotHash`；真实调用 `eca.BuildLocatorHintEnvelope` 与 `eca.ProjectHintMessage`，实测 `inject_hint` 与 `placebo_hint` **逐字节等长**（`166==166`、`175==175`、`172==172`、`172==172` B）且定位符信封零历史正文落盘；
   - **环境隔离与字节级可复现（`ADM-20/21`）**：隔离 `HOME`/`GIT_CONFIG_GLOBAL=/dev/null`/`commit.gpgsign=false`/`core.hooksPath=/dev/null` 并固定提交时间，在注入 `commit.gpgsign=true` 恶劣环境下仍 100% 通过，且 `-fixed-timestamp` 双次运行产出完全一致的 SHA-256，尝试覆盖冻结 Phase 5 工件 `offline-dry-run.json` 被硬拒绝。

---

## 5. 随机 Holdout 与在线实验治理硬边界（Owner §11 / `G17`）

1. **绝不对生产用户开启随机 Holdout**：一切配对分叉仅限经 Owner 批准的离线/隔离研究任务队列；
2. **绝不为对照关闭安全/验证底座**：任何臂严禁关闭 Approval、Sandbox、Tool Policy、`source_fences`/`PurgeSession` 或 Host Required Checks；
3. **紧急停止条件**：Owner 叫停、检测到模型/路由回退、出现未带合法 `X-Exp-Tag` 或重复 `X-Request-ID` 请求、任一硬上限或持久化故障闸门触发、或任何未授权工作区写入。
