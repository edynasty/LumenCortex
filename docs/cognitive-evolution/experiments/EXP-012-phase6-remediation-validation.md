# EXP-012：Phase 6 双审缺陷修复、实验有效性重校与离线复现报告

- **实验级别**：**L1 算法正确性 + L2 回顾性离线诊断（严禁宣称为 L3 在线模型任务收益！）**
- **复现基线**：`fix/cognitive-eca-phase5-findings`（基于 `research/cognitive-eca@53eb5a08`），零付费模型调用，零共享 Core 生产文件修改
- **冻结输入语料**：`CORPUS-F1`（`archives/cogevo-corpus-f1-20261202`，`MANIFEST.sha256` = `1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c`，严格 `mode=ro&immutable=1` 打开）
- **历史冻结工件保护**：[`EXP-010/results/exp010-results.json`](EXP-010/results/exp010-results.json)、[`EXP-011/results/exp011-results.json`](EXP-011/results/exp011-results.json) 与 [`EXP-002-R/offline-dry-run.json`](EXP-002-R/offline-dry-run.json) 100% 保持只读未改
- **可执行套件与原始结果**：[`internal/cogevo/cmd/eca-exp12/main.go`](../../../internal/cogevo/cmd/eca-exp12/main.go) → [`EXP-012/results/exp012-results.json`](EXP-012/results/exp012-results.json)（SHA-256: **`3495bc72e19052ec7d294819cf0dd8da682d3b6f5d1559305ccb19c1de2ecd1f`**，耗时 `4.28 s`）

```bash
go run ./internal/cogevo/cmd/eca-exp12 \
  -out docs/cognitive-evolution/experiments/EXP-012/results/exp012-results.json
```

---

## 1. Part 1 — L1 导航与 `sessionlog`（响应 `P5-MEM-01..09`、`F1-1..5`）

| 指标 | Phase 6 实测值 | 对 `EXP-011` / 双审发现的精确修正 |
|---|---:|---|
| TB2 全量消息单元 / `>4096 B` / **`>5000 B`** | `11,376` / `659` / `521` | 修正 `>5 KiB` 误标，明确标注 `len > 5000` 字节 |
| 预选尾段单元拆分（字面词 vs `#h:` 别名） | **`403 = 362 字面 + 41 #h:`** | 诚实披露 `head4KiBLiteral = 0/362` 且 **`41/41` `#h:` 7-hex 前缀首现于头部**（`F1-1/2`） |
| 居中 4 KiB 投影命中率（字面 / 全部 403） | `100.0%` / `100.0%` | 精确字节会计 + 结构化 `FragmentCount`（`P5-MEM-05`） |
| **诚实两阶段已知项检索 + 真实拒绝授权（`F1-3` / `P5-MEM-09`）** | 允许 **`37/37`**；拒绝 **`37/37` 零泄漏** | 撤回“7 阶段独立漏斗”误导表述，新增实测 `auth=false` 拒绝用例 |
| **可区分 `OX20` 长日志压测（`P5-MEM-01` / `F1-5`）** | 原始 BM25 **`0/50`** & **`0/6` 词距**；Phase 6 统一 IDF `SearchDamped` **`50/50`** & **`6/6` 词距** | 消除 Phase 5 双重 IDF 空间与 20/20 倒数排名缺陷 |
| 真实长调用顶层 `timeout_sec`/`mode` 保留（`P5-MEM-08`） | **`79/79 (100%)`**（`len(Arguments)>512` 顶层键）；40 嵌套键对抗 `cmd` 保留 **`true`** | 修正 Phase 5 子串扫描分母偏差与嵌套键挤出风险（`P5-MEM-07`） |
| 伙伴头权威涂黑零泄漏 / 重复 CallID `Ordinal` / `limit=300` 硬界 | **全部 `true`** | 修复 `P5-MEM-02/03/06` |

---

## 2. Part 2 — L2 认识状态与独立 Oracle（响应 `P5-L2-01..08`、`ORACLE-A..D`、Owner §6）

| 指标 | Phase 6 实测值 | 对 `EXP-011` / 双审发现的精确修正 |
|---|---:|---|
| `T-4096` 穷举双键拓扑（不安全错误） | `4,096` 图 / **`0`** 错误 | 显式区分 `T-4096` 与 `E-4096` |
| `T-10000-pure`（独立洗牌 RNG，`ORACLE-D`） | `10,000` 图 / **`0`** 不安全 / **`0`** 顺序敏感 | 分离图生成 RNG 与排列洗牌 RNG |
| 非对称 `EvidenceRank` + 多值 + 围栏反方 `1,500` 图 | `1,500` 图 / **`0`** 不安全 / **`0`** 精确证书违背 | 完整实现 Owner §6（扩展 Core `AssessCognition` + 被围栏反方不污染洁净主张，`P5-L2-04`） |
| 越界图 `1,000` 例（`>8` 子句、`ORACLE-A` / `P5-L2-01/02`） | `1,000` 图 / **`0`** 不安全 / **`0`** 重排翻转；入口严格拒绝 **`true`** | 彻底删除运行期静默截断，改为入口 `ErrSupportBoundExceeded` |
| 线性复杂度标度（`ORACLE-B` / `P5-L2-06`） | `N=2000` `9,999 evals` → `N=8000` `39,999 evals`（**`4.0003×`** 严格线性）；`OX38 K=2000` **`0.877 ms`** | Tarjan SCC 扁平位图 DP + 全量计入 `evals`，消除 $O(n^2)$ 瓶颈 |
| SQLite WAL MVCC + `context.Canceled` `%w` 保留 | **`true`** | 移出 `_test.go`、校验 `WorkspaceFingerprint`、错误路径全量置 `SnapshotVerified=false`（`P5-L2-08`） |

---

## 3. Part 3 — L3 元认知控制与 Core 完成接地（响应 `P5-L3-01..13`、`F3-1..6`、Owner §7）

| 指标 | Phase 6 实测值 | 对 `EXP-011` / 双审发现的精确修正 |
|---|---:|---|
| TB2 母体构成（总会话 / 有奖 / **无奖披露**） | `258` / `186`（`93 R1 + 93 R0`）/ **`72`** | 显式披露被排除的 `72` 个无奖会话（`P5-L3-08`） |
| `host_verified` 动态实测（`P5-L3-09` / `F3-2`） | `0`（**`N/A_NO_CORE_CLAIM_COVERAGE_OR_VERIFICATION_RECORD_IN_TB2`**） | 废除硬编码常量 `0`，标明 TB2 无 Core 验证记录 |
| `all_rewarded` 周期对比（会话加权 / 任务均衡 / 任务内配对 `R0−R1`） | 会话 `R1=6.59` vs `R0=6.53`；任务均衡 `R1=7.06` vs `R0=4.95`；任务内 **`-2.86 [-5.02, -0.67]`** | 消除辛普森悖论并对齐估计量（`F3-1`），标明新周期指标不与 `EXP-010` 混比 |
| `completed_status` 周期对比（`66 R1 + 35 R0`） | 会话 `R1=4.83` vs `R0=10.46`；任务均衡 `R1=5.52` vs `R0=9.43`；任务内 **`+1.90 [-2.15, +6.74]`** | 诚实披露 95% 聚类 Bootstrap 置信区间跨越 0 |
| 离线软完成提示分布（修复只读命令后，`F3-5/6` / `P5-L3-10`） | `all_rewarded`: `3/93 R0` vs `3/93 R1`；`completed`: `2/35 R0` vs `1/66 R1`；`HardBlocks = 0` | 诚实披露离线正则灵敏度低（Youden $J \approx 0$），**绝不升级硬门禁**；实证只读命令（`ls`/`git status`/`grep`/`cd && echo`）保留 `TrailingDomainFailure` |
| Core `AssessCompletionGroundingFromCore` 真例验证（`P5-L3-01/02`） | `ClaimRejected` 检出 **`true`**；`ClaimRevalidated` + 空指纹对齐 Core **`true`** | 1:1 对齐 Core `verify/claims.go:310-322` |
| 仅领域失败重复触发率（`P5-L3-07`） | `R1 = 30.1%`、`R0 = 30.1%`（较 Phase 5 `71%` 显著收紧） | 排除契约报错与 `note_write` 噪声触发 `isRepeat` |

---

## 4. Part 4 — Locator-Only 提示通道与真实 SQLite `ID-10`（响应 `P5-MEM-10..15`、Owner §8）

- **Locator-only `immutable_typed_side_notice`**：通过全部 DF-6 原型不变量（`locatorOnlyImmutablePass = true`）；旧复制正文行诚实报告 `PurgeRemovesAllCopies = false`（`legacyCopiedProsePurgeReportsFalse = true`）。
- **真实临时 Core SQLite `session.Store` 端到端实证**：`ResolveHintLocator` 零历史正文落盘（`con_1` 提示行 0 字节密文）、原子写 `derived_origins`、`RevokeSession` 立即阻断读取并经 `SQLiteSnapshotWorld` 传递拦截消费者复述洗白（`realSqliteLocatorResolveAndId10Pass = true`, `realSqliteEchoLaunderingBlockedPass = true`）。
- **生产阻断如实保持**：`engineId10Wired = false`（`PRODUCTION_BLOCKER_OPEN`，登记于 `IDEP-P5-2`）。
- **成本曲线诚实说明（`P5-MEM-15`）**：等条件总输入倍数 `40t = 1.0070×`、`200t = 1.0025×`；明确披露纯 Token 成本在剩余约 `91` 轮后不再低于 mid-TTL，默认选型依据是 Compaction/Recovery 可审计性、零 Provider 尾槽假设与 Owner §8 Locator-only 零正文保障。

---

## 5. Part 5 — L4 结构化消歧、真实 F1 漏斗、DF-3 闭环反馈与配对 `Beta-UCB`（响应 `P5-L4-01..15`、`P5-LOOP-01..06`、`F4-1..4`）

| 指标 | Phase 6 实测值 | 对 `EXP-011` / 双审发现的精确修正 |
|---|---:|---|
| 异构 10 族多因消歧套件（取代 Phase 5 20×单模板，`P5-L4-02`） | 同因命中 **`10/10`**；跨样例误匹配 **`0/90`**（0 `[project]` 碰撞、0 `case_1`/`case_10` 碰撞）；同症异因拒收 **`10/10`** | 彻底消除同语反复与前缀碰撞（`P5-L4-01` / `F4-1`） |
| `AvoidWhen` 变体拦截 / `_v2` 不过度阻断 / `NeedsRevision` 洁净上下文拒收 | **`10/10`** / **`10/10`** / **`10/10`** | 修复 `P5-L4-05` 与 `F4-2` |
| **真实 `CORPUS-F1` 258 会话严格过滤漏斗** | 仅变更修复片段 **`20`** → 真实观测探针 Schema **`1`**（0 合成线索！）→ 领域门控后 Tier-4 晋升 **`0`**（0 噪声晋升！） | 彻底清除 Phase 5 的 16/17 合成线索（`P5-L4-03`）、2 条噪声晋升（`P5-L4-07`）与只读修复（`P5-L4-15`） |
| DF-3 结果→未来决策真实闭环 & 时间因果守卫 | **全部 `true`** | 闭合 `P5-LOOP-01` 与 `P5-LOOP-06` |
| 14 类破坏性命令高危门控（12 Opus + 2 Astra） | **`true`** | 闭合 `P5-L4-08` 与 `F4-3` |
| 配对 `Beta-UCB` 50 种子合成反例（**`NOT_FROZEN`**） | 固定 $z$ 错选 `5/50` vs anytime `50/50`；自适应提升均值 **`+0.2138`**（真值 `+0.15`）；非平稳滞后均值 **`41.07%`** [`p5=20.5%`, `p95=68.0%`]；按方案安慰剂后验 **`0.8151`** vs 随机化 ITT **`-0.0007`** | 闭合 `F4-4`、`P5-L4-11`、`P5-L4-13`，维持 **`NOT_FROZEN`** |
