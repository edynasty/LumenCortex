# EXP-002-R：DF-8 配对分叉（Paired-Fork）在线因果验证协议与离线预检报告

- **当前准入状态**：**`NOT_READY`（严禁发起任何付费模型调用；DF-8 仅批准协议、离线执行器、预算与计量设计！）**
- **修订日期**：2026-12-02（Phase 5 `DF-8` 完整重写，全面吸收 Opus `OPUS-ECA-19/32`、Astra `P4-14` / `CE-12/14` 与 Owner §§11–12 全部要求）
- **可执行离线执行器**：[`internal/cogevo/cmd/exp002r-runner/`](../../../internal/cogevo/cmd/exp002r-runner/main.go)（含单元/回环测试 [`runner_test.go`](../../../internal/cogevo/cmd/exp002r-runner/runner_test.go)）
- **冻结离线预检工件**：[`EXP-002-R/offline-dry-run.json`](EXP-002-R/offline-dry-run.json)（SHA-256: `9bc30c51e087927ac4c1a4f8da0bcd21804392c7ec70ab874e5e5941f5c6e1cc`，`paidModelRequestsSent: 0`，`allOfflineGatesPass: true`）
- **模型与密钥硬规则（Owner 2026-11-02 / 2026-11-03）**：固定单模型 **`deepseek-v4.1-flash`**（DeepSeek V4.1 Flash 1017），**复用现有授权 Sub2API Key 与既有路由，严禁创建/轮换/更改任何现有 Key 的配额、过期时间或权限**；不使用 Claude；严禁触碰正式 TB2 数据集、运行器、Docker 配置或历史账本。

> [!CAUTION]
> **保持 `NOT_READY` 的显式门禁（全部满足并获 Owner 书面授权前，绝不解锁 `AllowPaidNetwork`）**：
> 1. **Phase 5 双独立复验通过**：Opus 5.5 xhigh 与 Astra 6.1 独立复验本收敛分支并关闭阻塞项；
> 2. **生产侧实验隔离开关就绪**：仅在研究实验配置下启用 `DF-6` 追加式类型化提示（`immutable_typed_side_notice`）与 `ID-10` 边追踪（严禁污染默认 CLI/Desktop 生产路径）；
> 3. **真实多任务配对语料清单冻结**：将当前 4 类离线 V1–V3 合成骨架扩充至 20 个（试点）独立隔离 Git 任务仓并冻结 `MANIFEST.sha256`；
> 4. **Owner 逐阶段书面批准**：先批试点（`900` 请求硬上限），试点报告审结后再另批正式研究（`4,500` 请求硬上限）。

---

## 1. 为什么改为配对分叉设计（`DF-8` / `OPUS-ECA-19/32`）

Phase 4 的非配对 6 臂试点（6 题 × 6 臂 = 36 trials）在双审中被证明统计功效严重不足：由于不同编码任务本身难度方差巨大，6 题无配对设计几乎无法区分真实净收益与任务噪声。

Phase 5 遵循 **`DF-8`** 改用**同状态快照单因子配对分叉（Paired-Fork）设计**：
1. **确定性分叉时刻（Fork Moment）**：在一个独立任务的基线执行流首次触发预注册候选条件（例如：遇到具备已验证先例的领域失败、或处于长输出检索/跨路径排障节点）的**精确时刻 $t^*$** 暂停；
2. **精确状态快照（State Snapshot）**：在 $t^*$ 冻结并校验：
   - 完整工作区文件树内容摘要 `PreForkWorkspaceHash`（SHA-256）；
   - Git 仓库 HEAD 与工作树状态；
   - 至 $t^*$ 为止的精确对话前缀（字节级一致，确保三分支分叉前零差异）；
3. **工具与文件系统严格隔离（Branch Isolation）**：从同一快照深度克隆三个物理隔离的工作区副本（写入 `inject_hint` 目录的文件在 `silent_control` 与 `placebo_hint` 中绝对不可见），所有分支受相同外部确定性 Shell Verifier、相同超时（`900 s`）与相同剩余步数预算（`MaxStepsPerBranch = 15`）约束；
4. **单因子三分支对照（Single-Factor 3-Branch Comparison）**：
   - **`inject_hint`（治疗分支）**：在 $t^*$ 通过 `DF-6` 追加式类型化提示通道（`OriginCognitiveHint`）注入真实候选提示（L1 居中定位 / L3 先例定位 / L4 `PROBE → REPAIR → VERIFY`）；
   - **`silent_control`（静默对照）**：在 $t^*$ 零动态注入（基线或 `error_pull_prompt` 静态基线），衡量相对不干预的总净因果效应；
   - **`placebo_hint`（等字节安慰剂对照）**：在 $t^*$ 通过完全相同的 `OriginCognitiveHint` 格式与等字节数注入无关/无信息中性提示，严格剥离“纯格式提醒效应 / 注意力重聚焦效应”与“真实跨会话信息内容效应”！

---

## 2. 精确双侧 $\alpha=0.05$ 符号检验功效表（修正 Opus 脚本单双侧差异）

> [!NOTE]
> **Phase 5 审计发现并纠正的细节**：Opus 审查报告 `LEARNING_AND_CAUSALITY_REVIEW.md:109` 文字标注为“双侧 $\alpha=0.05$”，但其附带脚本 `raw/exp002r_paired_power.py:13` 实际执行的是单侧 `sf < 0.05`。本协议与 [`exp002r-runner`](../../../internal/cogevo/cmd/exp002r-runner/main.go) 采用**严格双侧精确二项符号检验**（要求 $2 \cdot P_{H_0}(X \ge k_{\text{crit}}) \le 0.05$，$H_0: p = 0.5$），下表直接由 `exp002r-runner` 生成并冻结于 [`offline-dry-run.json`](EXP-002-R/offline-dry-run.json)：

| 分歧对数 $d$（一方胜、另一方负） | 精确双侧临界胜场 $k_{\text{crit}}$ | 精确一类错误率 $\alpha_{\text{exact}}$ | $p_{\text{win}}=0.70$ 功效 | $p_{\text{win}}=0.75$ 功效 | $p_{\text{win}}=0.80$ 功效 | $p_{\text{win}}=0.85$ 功效 |
|---:|---:|---:|---:|---:|---:|---:|
| `10` | `9` | `0.0215` | `14.9%` | `24.4%` | `37.6%` | `54.4%` |
| `15` | `12` | `0.0352` | `29.7%` | `46.1%` | `64.8%` | `82.3%` |
| `20` | `15` | `0.0414` | `41.6%` | `61.7%` | **`80.4%`** | **`93.3%`** |
| `25` | `18` | `0.0433` | `51.2%` | `72.7%` | **`89.1%`** | **`97.5%`** |
| `30` | `21` | `0.0428` | `58.9%` | **`80.3%`** | **`93.9%`** | **`99.0%`** |
| `40` | `27` | `0.0385` | `70.3%` | **`89.7%`** | **`98.1%`** | **`99.9%`** |
| `50` | `33` | `0.0328` | `78.2%` | **`94.5%`** | **`99.4%`** | **`99.98%`** |

**样本量含义**：
- 若真实配对分歧率约为 `30%` 且条件胜率 $p_{\text{win}} \ge 0.75$，需约 **`100` 个分叉点（产生 $\approx 30$ 个分歧对）**才能在严格双侧 $\alpha=0.05$ 下达到 $\ge 80\%$ 统计功效；
- **试点阶段（`20` 分叉点）**的科学目标不是做最终显著性宣称，而是实测：(1) 真实分歧率与 `cached_tokens` 命中率、(2) 模型采纳率与探针遵从率、(3) 排除明显负效应或网关故障，再决定是否申请 `100` 分叉点正式研究。

---

## 3. 单一统一预算权威与三项主效率指标（修复 Astra `P4-14` `720 vs 1080` 冲突）

全部预算数字由 [`BudgetConfig.Validate()`](../../../internal/cogevo/cmd/exp002r-runner/main.go) 单一代码结构强制校验精确等式 `MaxRequests == ForkCount * BranchesPerFork * MaxStepsPerBranch`（任何算术不一致即拒绝运行）：

| 阶段 | 分叉点 `ForkCount` | 每分叉分支数 | 每分支步数上限 | **单一权威防失控硬上限 `MaxRequests`** | 并发上限 | 单分支超时 | `AllowPaidNetwork` |
|---|---:|---:|---:|---:|---:|---:|---|
| **Stage 1：配对分叉试点** | `20` | `3` | `15` | **`900`**（`20 × 3 × 15`） | `<= 2` | `900 s` | **`false`（锁定）** |
| **Stage 2：配对分叉正式** | `100` | `3` | `15` | **`4,500`**（`100 × 3 × 15`） | `<= 2` | `900 s` | **`false`（锁定）** |

- **Owner 2026-11-03 成本口径**：不以累计美元封顶作为自动停止条件；上述 `MaxRequests` 是**防止死循环与失控调用的本地工程硬护栏**，且全程不修改现有 Sub2API Key 的任何配额、过期时间或权限；
- **三项主效率输出指标（与原始 Verifier 成功率并列报告，不合成加权分）**：
  1. **TOTAL TOKENS**（总输入含缓存 + 输出，缓存单列绝不重复相加；缺失标 `UNKNOWN`）；
  2. **EFFECTIVE TIME**（墙钟时间仅扣减可归因上游 429/5xx/传输失败等待及退避，保留原始墙钟与明细）；
  3. **ACTUAL COST USD**（按每请求唯一 `X-Request-ID` 与 `X-Exp-Tag: exp002r/<stage>/<branch>/<fork>/<step>` 对账本地 Sub2API 实付账单，无法对账处保持 `UNKNOWN`）。

---

## 4. 离线可执行验证结果（修复 Astra `CE-12` 硬上限回环自测与 V1–V3）

执行命令（零付费、零外网）：
```bash
go test -race -count=1 -v ./internal/cogevo/cmd/exp002r-runner/...
go run ./internal/cogevo/cmd/exp002r-runner -mode=dry-run \
  -out docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json
```

实测验证结果（[`offline-dry-run.json`](EXP-002-R/offline-dry-run.json)，`allOfflineGatesPass: true`）：
1. **`CE-12` 本地 HTTP 回环硬请求上限与重启持久化证明（`TestExp002RHardRequestCapLoopbackAndRestartPersistence` PASS）**：
   - 在真实 `httptest.Server` 计数目标 + 本地 `AdmissionProxy` 上配置 `MaxRequests = 20`（单元测试亦验证 `12`），发送 `25` 个有效请求：目标服务器精确收到 **`20`** 次请求，第 `21..25` 次在转发前被硬拒绝返回 **`HTTP 429`（`HARD_MAX_REQUESTS_REACHED`）**；
   - **进程重启持久化验证**：关闭代理实例并从原子落盘的 `proxy-state.json` 重载新代理实例后，再发第 `26` 次请求仍被硬拒绝（`HTTP 429`），上游命中数严格维持 **`20`**；
   - **元信息与模型锁**：缺失 `X-Request-ID` / `X-Exp-Tag` 返回 `HTTP 400`（`0` 上游命中）；错误模型（`claude-opus-4`）返回 `HTTP 403`（`0` 上游命中）；任何非 loopback 地址在构造期即被拒绝；`sharedSub2ApiKeyTouched = false`。
2. **V1–V3 配对分叉隔离预检（4 类任务骨架 `100% PASS`）**：
   - **V1**：正确补丁通过外部确定性验证器，错误/盲改补丁全部失败（`4/4`）；
   - **V2**：初始工作区及完整 `git log --all -p` 历史扫描确认跨会话答案零泄漏（`4/4`）；
   - **V3**：三分支克隆前 `PreForkWorkspaceHash` 逐字节一致，向 `inject_hint` 写入文件在 `silent_control` 与 `placebo_hint` 中不可见（`4/4`）。

---

## 5. 随机 Holdout 与在线实验治理硬边界（Owner §12 / `G17`）

1. **绝不对生产用户开启随机 Holdout**：一切随机分派与配对分叉严格限定于经 Owner 批准的离线/隔离研究实验任务队列；
2. **绝不为对照而关闭安全或验证底座**：任何实验臂均**严禁关闭**审批（Approval）、沙箱（Sandbox）、工具策略（Tool Policy）、来源隐私围栏（`source_fences` / `PurgeSession`）或 Host/User 声明的 Required Checks；对照差异仅限于是否注入软认知提示；
3. **异常恢复纪律**：仅确认非模型原因（SSE 截断、EOF、畸形 DSML、5xx、环境异常）时保留首次日志并最多独立恢复 2 次；模型正常完成但功能失败绝不自动重试；
4. **紧急停止条件**：Owner 叫停、检测到模型/路由回退、出现未带 `X-Exp-Tag` 请求、硬上限闸门触发、或任何未授权工作区写入。

---

## 6. 修订记录

- `2026-12-02`（Phase 4）：首版 M1/M2 非配对协议（标记 `NOT_READY`）。
- `2026-12-02`（Phase 5 `DF-8`）：重写为三分支配对分叉协议，统一预算单一权威（`900` / `4,500`），修正双侧 $\alpha=0.05$ 精确符号检验功效表，并实现与验证可执行离线执行器、V1–V3 隔离与 `CE-12` 本地回环硬上限重启持久化自测；**保持 `NOT_READY`，0 付费请求**。
