# 22 — Phase 6 ECA 双审缺陷修复冻结交接包（Neon → Gemini Carbon & Astra 6.1 独立双审）

- **阶段**：LumenCortex Cognitive Evolution — Phase 6（ECA 双审问题修复、架构收敛与核心实现）
- **主实施负责人**：**Neon**（自 Opus 5.5 xhigh 正式接任；遵循“谁实施谁负责，另两模型独立审核”原则，**严禁自闭任何 Finding**）
- **独立双审对象分工**：
  - **Gemini Carbon**：理论语义、ECA 四层边界、Owner §§6–11 裁决一致性、架构收敛与文档自洽性独立审核；
  - **Astra 6.1**：核心算法、独立 Oracle 与复杂度、真实 SQLite `ID-10` / `Deadlock` 实测、实验统计有效性、`EXP-002-R` 准入代理与 Core 2.0 兼容性独立审核。
- **隔离工作树与分支**：
  - Branch：`fix/cognitive-eca-phase5-findings`
  - Worktree：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-neon-fixes`
  - 冻结输入基线：`research/cognitive-eca` @ `53eb5a0829d7a6db582e35ed299479be4aa0a222`（tree `17b6d2b3526a48173fa0de6128874936563f38f0`）
  - 最终冻结提交 SHA 与 Tree SHA：以交接报告中给出的本分支 `HEAD` 提交哈希与 `HEAD^{tree}` 哈希为唯一锚点（按 `git rev-parse HEAD HEAD^{tree}` 复核）。

> [!IMPORTANT]
> **硬红线与诚实非宣称边界（全部经命令实测确认）**
> 1. **零共享 Core 生产文件改动**：相对 `ae33f58`，`git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'` 为空；生产集成严格保持 **`BLOCKED`**；
> 2. **零修改历史冻结与审核工作树**：`LumenCortex-Core@d0e631d4`、`wt/cognitive-evolution@ae33f58a`、`wt/cognitive-eca@53eb5a08`、`wt/cognitive-eca-opus-phase5-53eb5a0@9026654f`、`wt/cognitive-eca-astra-phase5-53eb5a08@53eb5a08` 及冻结工件 `EXP-010/results/`、`EXP-011/results/`、`EXP-002-R/offline-dry-run.json` 100% 保持原样未改；
> 3. **零付费模型调用**：`EXP-002-R` 维持 **`NOT_READY`**（`AllowPaidNetwork = false`）；
> 4. **关键永久/未闭状态如实保留**：`CE-01` = **`UNVERIFIABLE`**；生产 `ID-10` / `CE-11` = **`PRODUCTION_BLOCKER_OPEN`**（`EngineID10Wired = false`，登记 `IDEP-P5-2`）；`DiagnosticRepairSchema` 内容与 `Beta-UCB` = **`NOT_FROZEN`**；未合并、未推送、未发布；全部已修条目最高标注 **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`** / **`CANDIDATE_FIXED_WITH_INTEGRATION_DEP`**。

---

## 1. 分批原子提交清单（Batches 1–9，逐批红→绿实证）

| 批次 | Commit SHA | 范围与核心交付 | 覆盖编号 |
|---|---|---|---|
| **Batch 1** | `effb99b6` | 建立 Phase 6 统一 Finding Register 与 67 项 Opus 响应矩阵（`21`） | 全局治理（`P6-RC-01..10`） |
| **Batch 2** | `0c494453` | **L2 认识状态与独立 Oracle**：入口严拒越界（零运行期截断）、扩展 Core `AssessCognition`（非对称 `EvidenceRank` + 多值冲突 + 被 Fence 反方不可见）、线性 Tarjan SCC 扁平位图 DP（`evals` 全计入）、非测试 `SQLiteSnapshotWorld` + `WorkspaceFingerprint` + `context.Canceled` `%w` 透传、修正 `09` §4.3 | `P5-L2-01..08`, `ORACLE-A..D`, Owner §6 |
| **Batch 3** | `fbab110e` | **L1 导航与 `sessionlog`**：删除双 `passageIndex` 改为单一统一 IDF `SearchDamped`（`OX20` 全 6 词距 #1/20）、`readAuthoritativePartnerText` 零涂黑泄漏、1-based `Ordinal` 重复 CallID 消歧、单数 span 修复与回归恢复、`ProjectBoundedReadDetailed` 精确字节与段数、无条件伙伴预算与顶层 Rank-1 限幅 | `P5-MEM-01..09`, `F1-1..5` |
| **Batch 4** | `6e21456a` | **Owner §8 Locator-Only 提示通道与真实 SQLite `ID-10` 实证**：`BuildLocatorHintEnvelope` 零历史正文落盘、`ResolveHintLocator` 端到端实证（`Store → Fence → derived_origins → bounded text` + 防消费者复述洗白）、逐信封动态 `AuditChannelInvariants`、拒绝不完整血缘投影、诚实保持 `EngineID10Wired=false` | `P5-MEM-10..15`, `CE-11`, `HINT_PRIVACY_ID10`, Owner §8 |
| **Batch 5** | `60c2bd5a` | **L3 元认知与 DF-3 真实反馈闭环**：`AssessCompletionGroundingFromCore` 1:1 对齐 Core `verify/claims.go:310-322`（检出 `ClaimRejected`/`ClaimRevalidated`/空指纹）、降格正则为语料诊断、`isReadOnlyOrNoopShell` 保护 `TrailingDomainFailure`、`declaresUnresolvedBlocker` 否定过滤、仅域失败 `isRepeat`、`MinimalLoopCoordinator` 闭合双真实反馈边（L2 抑制未来 L3 + 笔记回灌 L1）与时间因果/血缘根守卫 | `P5-L3-01..13`, `P5-LOOP-01..06`, `P5-L4-12`, `F3-5/6`, Owner §7 |
| **Batch 6** | `c5062aa6` | **L4 结构化消歧与 Core Deadlock 独立规范**：跳过 `[project]` 通用节头的结构化特征线索 + 对称路径净化 + 词边界匹配、强制 `ProbeObserved=true` 拒合成线索、`EvaluateDisambiguatingProbe` 态门控 + 词元归一 `AvoidWhen`（零 `"parameterized_step"` 污染、不误拦 `_v2`）、高危 `HostApproved` + 14 类破坏性命令、拒只读修复、删除绝对 `<0.35` 阈值、真配对 `Beta-UCB` + 50 种子漂移区间 + ITT vs 按方案；补全 `19` 方案 A1 并交付真实 `toolset`/`session.Store` 规范测试 `experience_deadlock_spec_test.go` | `P5-L4-01..15`, `F4-1..4`, `OPUS-ECA-21`, Owner §§9–10 |
| **Batch 7** | `8058e141` | **`EXP-002-R` 协议与 Fail-Closed 离线执行器**：唯一主终点 + 单一机制主对比（冻结 `silent_control` 共享主动 `Recall`）+ 形式化 $t^*$ + 互斥决策规则 + Holm-Bonferroni + 无条件功效（`N=120` 达 `83.34% >= 80%`）；唯一预算权威 `1,300`/`7,500`；`persistLocked` `fsync` 失败闭环返 `HTTP 503`、严格 JSON 单键模型锁、唯一 `X-Request-ID` / 结构化 `X-Exp-Tag` / 单臂步数 / 独立恢复计数 / 并发信号量 / 拒 `:18080`；4 补丁行为级 V1、双正对照 V2、HEAD/权限/前缀/等字节 DF-6 V3、隔离 Git 环境与字节级可复现输出 | `P5-LOOP-07..12`, `ADM-01..21`, Owner §11 |
| **Batch 8** | `96429d03` | **`EXP-012` 修订离线验证与文档全量收敛**：运行 `eca-exp12` 产出 `exp012-results.json` 与报告 `EXP-012`；重写 `04-target-architecture.md`（完整 7 域映射 + L3/`NavIndex` 归属）；更新 `14-core-2.0-integration.md`（登记 `IDEP-P5-1..6` + 双分支 `merge-tree` 记录）、`15-implementation-roadmap.md`（删 `720` 矛盾）、`decisions/README.md`（`D-P5-1..6`, `LD-25..29`）、`12`（`G18`）与 `13` | `P5-ARCH-01..03`, `P5-MEM-16`, `P5-L3-08/09/10`, `P5-L4-02`, `CORE20_COMPATIBILITY` |
| **Batch 9** | *(本提交)* | 回填 `21` 全量 67 项精确 Commit 与红绿状态、新增交接包 `22`、更新 `README.md` 并完成全量验证门禁 | 全局交接 |

---

## 2. 冻结与 Phase 6 工件 SHA-256 核验清单

| 工件路径 | 类别 | SHA-256（实测） |
|---|---|---|
| `archives/cogevo-corpus-f1-20261202/MANIFEST.sha256` | 只读输入语料 | `1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c` |
| `docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json` | **历史冻结（未改）** | `42de3b7f6205c8d7a0e101555e58c81efa60216092d438813bcb32f2019b0cb5` |
| `docs/cognitive-evolution/experiments/EXP-011/results/exp011-results.json` | **历史冻结（未改）** | `20ba8ea238d0500833ce0107197d30611eab440a989b230afb712c3d7fbdc48e` |
| `docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json` | **历史冻结（未改）** | `9bc30c51e087927ac4c1a4f8da0bcd21804392c7ec70ab874e5e5941f5c6e1cc` |
| `docs/cognitive-evolution/experiments/EXP-012/results/exp012-results.json` | **Phase 6 新增** | `3495bc72e19052ec7d294819cf0dd8da682d3b6f5d1559305ccb19c1de2ecd1f` |
| `docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase6.json` | **Phase 6 新增（字节可复现）** | `a12d2a0ddd32527b843f3fdab072939500823474bf9dbadeac301154b1b61f6e` |

---

## 3. 一键全量复现与门禁核验脚本（零外网、零付费）

```bash
cd /Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-neon-fixes

# 1. 代码格式与静态检查
test -z "$(gofmt -l internal/cogevo/eca internal/cogevo/sessionlog internal/cogevo/cmd/eca-exp12 internal/cogevo/cmd/exp002r-runner)"
go vet ./internal/cogevo/...

# 2. 全量竞态与单测（全部 11 个含测包）
go test -race -count=1 ./internal/cogevo/...

# 3. 范围纯洁性与历史冻结工件未改动证明（两条输出必须为空！）
git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'
git diff --stat 53eb5a08..HEAD -- \
  docs/cognitive-evolution/experiments/EXP-010/ \
  docs/cognitive-evolution/experiments/EXP-011/results/ \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json

# 4. 字节级可复现 EXP-002-R 离线预检与模式/冻结保护
go run ./internal/cogevo/cmd/exp002r-runner -mode=live || echo "LIVE_BLOCKED_OK"
go run ./internal/cogevo/cmd/exp002r-runner -mode=dry-run -fixed-timestamp=2026-12-03T00:00:00Z -out /tmp/p6-check.json
shasum -a 256 docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase6.json /tmp/p6-check.json
rm -f /tmp/p6-check.json

# 5. 重跑 EXP-012（只读 CORPUS-F1）
go run ./internal/cogevo/cmd/eca-exp12 -out /tmp/exp012-check.json && rm -f /tmp/exp012-check.json

# 6. Core 2.0 双分支 merge-tree 兼容性检查
git merge-tree --write-tree feat/core-host-contract-v1 HEAD
git merge-tree --write-tree feat/core-2.0-final-completion HEAD || true  # 预期仅 3 处继承 ID-09 冲突
```

---

## 4. 面向双独立审核者的定向检查清单

### 4.1 供 Gemini Carbon（理论、形式化语义与架构一致性独立审核）
1. **L2 语义与 Owner §6**：核查 [`09-belief-revision.md`](09-belief-revision.md)、`l2_epistemic.go` 与 `l2_core_bridge.go`——弱证据绝不压过强证据、`EvidenceRank` 与 Core `knowledge.EvidenceLevel` 及 `Assertion.ValueDigest()` 对齐、被 Fence 来源在有效冲突中不可见、§4.3 公式自洽、1,516 WFS 怀疑性归因准确；
2. **Owner §8 Locator-only 提示边界**：核查 [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md) 与 `hint_channel.go` / `hint_resolver.go`——提示行零历史正文、复述洗白经 `derived_origins` 闭环、~91 轮成本权衡诚实披露；
3. **Owner §7 / §9 概念分离与非冻结纪律**：核查 [`06`](06-attention-architecture.md)、[`10`](10-metacognition.md)、[`07`](07-learning-architecture.md) 与 [`04`](04-target-architecture.md)——L3 6 类完成状态与 Core `ClaimCoverage` 1:1 对齐、L4 7 概念不混淆、`DiagnosticRepairSchema` 与 `Beta-UCB` 严格保持 `NOT_FROZEN`；
4. **架构与集成文档自洽**：核查 `04` 完整 7 域映射与 L3/`NavIndex` 归属、`14` `IDEP-P5-1..6`、`15` 无 `720` 残余、`decisions/README.md` `D-P5-1..6`。

### 4.2 供 Astra 6.1（算法反例、独立复算、实验有效性与工程边界独立审核）
1. **L2 独立 Oracle 与线性复杂度（`ORACLE-A..D`）**：独立复验 `l2_phase6_test.go`——入口 `ErrSupportBoundExceeded`、1,000 越界图 0 翻转、1,500 非对称+围栏暴力 $2^{|U_1|}$ Oracle 0 错误、Tarjan SCC 扁平位图 DP `N=2k→8k` `evals` 严格线性 `4.00×`、`GraphHasUndecidedCycle` 0-模型局部化证书、`T-10000-pure` 独立洗牌 RNG；
2. **L1 算法反例（`F1-1..5`、`P5-MEM-01..09`）**：独立验证单一统一 IDF `SearchDamped` 在 `OX20` 6 词距与短文档分数等价、`readAuthoritativePartnerText` 零涂黑泄漏、重复 CallID `Ordinal`、单数 span、`limit=300` 硬界、40 嵌套键与 `EXP-012` 诚实 `0/362` vs `41/403` 及 `auth=false` 拒绝用例；
3. **Hint / ID-10 真实 SQLite 实证与 Deadlock 规范测试**：复跑 `TestPhase6Hint_Owner8_RealSQLiteStoreLocatorResolveAndID10Provenance` 与 `TestPhase6CoreDefect_COGExperienceStepDeadlockSpec`，核实 `copyFilter` 缺口与 `toolset/cognitive.go:21 maxItems:8` / `session/experience.go:101` / `runtime/experience.go:210` 均经真实 Core 包复现且零改动共享 Core；
4. **L3 / DF-3 / L4 反例（`F3-1..6`, `F4-1..4`）**：验证 `ls`/`git status`/`grep` 保留 `TrailingDomainFailure`、DF-3 `MinimalLoopCoordinator` 真实双反馈边与时间因果守卫、结构化 `[project]` 与 `case_1`/`case_10` 消歧、`AvoidWhen` 空格与 `_v2` 边界、14 类高危命令、`Beta-UCB` 真配对 RNG 与 50 种子漂移区间 + ITT；
5. **`EXP-002-R` 准入与 Core 2.0 兼容性（`ADM-01..21`, `CORE20_COMPATIBILITY`）**：复验无条件功效（`N=20/100/120`）、`1,300`/`7,500` 唯一预算、`persistLocked` 写失败 `HTTP 503`、重复/大小写 JSON `model` 拒绝、`:18080` 拒接、行为级 4 补丁 V1、双正对照 V2、HEAD/权限/前缀/等字节 DF-6 V3、恶劣 `commit.gpgsign=true` 环境隔离、字节级可复现 SHA-256 以及双 Core 2.0 分支 `merge-tree`。
