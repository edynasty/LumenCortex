# 20 — Phase 5 ECA 设计收敛冻结与双独立复验交接包（供 Opus 5.5 xhigh 与 Astra 6.1 并行审核）

- **冻结分支与工作树**：Branch `research/cognitive-eca`，Worktree `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca`
- **基线溯源**：Core `main@d0e631d4` → 原研究基线 `ae33f58` → Phase 4 冻结基线 `76845f9faef8d7e5fecb00bea4149b6d8b6fcf63` → **Phase 5 本次冻结提交（见最终 Commit F 及 Tree SHA）**
- **并行复验对象**：**Claude Opus 5.5 xhigh** 与 **Astra 6.1**（两者的 Phase 4 独立审核分支 `review/cognitive-eca-opus-76845f9@24f0c4af` 与 `wt/cognitive-eca-astra-audit-76845f9f@76845f9f` 全程零修改！）
- **全局状态红线（严禁越界解读）**：
  - 全部 Carbon 本轮修复均标为 **`CANDIDATE_FIXED_PENDING_INDEPENDENT_REVERIFICATION`**（绝不以自验替代独立关闭）；
  - 历史 2026-12-02 7 份 WAL 变异基准库永久标为 **`UNVERIFIABLE`（`CE-01`）**；
  - 真实 Core Engine `ID-10` 隐私边接线保持 **`PRODUCTION_BLOCKER_OPEN`（`CE-11`）**，生产集成保持 **`BLOCKED`**；
  - **`EXP-002` 与 `EXP-002-R` 均保持 `NOT_READY`**（本阶段零付费模型调用，零正式 TB2 修改，未合并、未推送、未发布）。

---

## 1. Phase 5 提交拆分清单（严格隔离代码、实验与文档，零共享生产文件修改）

| 提交次序 | Commit SHA | 范围 | 核心变更摘要 |
|---|---|---|---|
| **Commit A** | `7f02c3a3` | `internal/cogevo/{sessionlog,monitor,eca}` | 选择性吸收 Opus L1 补丁（`OPUS-ECA-01/02/23/28/33/34/35/39/40`）+ `timeout_sec`/`mode` 补强 + `DF-1` 统一 IDF 段落 BM25 & 多片段 ≤4 KiB 投影 + Astra `P4-02/03/08/15` & `CE-07/08/15` |
| **Commit B** | `64c61a37` | `internal/cogevo/eca/l2_*` | **P0** L2 `EvidenceSnapshot`/`SnapshotRevision`/`ValidateExposure` MVCC 一致性模型 + `DF-2` Well-Founded Alternating Fixed Point（Van Gelder 1993）+ 独立暴力 $2^{|K_0|}$ Stable Conflict Oracle + 真实临时 Core SQLite WAL `RevokeSession` 测试 |
| **Commit C** | `2ffd939b` | `internal/cogevo/eca/{l3,hint,l4,loop_min}*` | L3 `DF-4`/`DF-5`（`OPUS-ECA-07/08/09/24/26`, `P4-07`）+ Hint `DF-6` 追加式默认（`OPUS-ECA-10/11/16`, `P4-08/09`）+ L4 `DF-7`（`OPUS-ECA-14/15/17/18/22/30/36`, `P4-10/11/12/13`）+ `DF-3` 最小 4 边闭环 |
| **Commit D** | `3310121d` | `cmd/eca-exp11`, `cmd/exp002r-runner`, `EXP-011/results`, `EXP-002-R/` | 新增 `EXP-011` 收敛验证套件（原样保留冻结 `EXP-010/results/exp010-results.json`）+ `DF-8` `exp002r-runner`（单一预算权威 `900`/`4,500`、精确双侧 $\alpha=0.05$ 功效表、`CE-12` HTTP 本地回环硬上限重启持久化自测、V1–V3 隔离预检） |
| **Commit E** | `bc9cbd4c` | `docs/cognitive-evolution/` | 统一台账 [`17`](17-phase5-unified-finding-register.md)、Opus 补丁台账 [`18`](18-opus-patch-absorption-ledger.md)、Core 独立缺陷移交 [`19`](19-core-defect-cog-experience-step-deadlock.md)、修订 `01/04/05/06/07/08/09/10/12/13/14/15`、`decisions/README.md`、[`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) 与 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) |
| **Style** | `4920a7b7` | `internal/cogevo/eca/{l1,l2}*` | `gofmt` 对齐与 `l2_epistemic.go` Stable Conflict Oracle 注释同步 |
| **Commit F** | *(本交接提交)* | `docs/cognitive-evolution/{20,README}.md` | 冻结交接包与导航索引 |

---

## 2. 核心数据与工件校验和（SHA-256）

| 工件路径 | SHA-256 | 关键摘要 |
|---|---|---|
| `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202/MANIFEST.sha256` | `1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c` | 只读冻结语料清单（`?mode=ro&immutable=1`） |
| [`docs/cognitive-evolution/experiments/EXP-011/results/exp011-results.json`](experiments/EXP-011/results/exp011-results.json) | `20ba8ea238d0500833ce0107197d30611eab440a989b230afb712c3d7fbdc48e` | Phase 5 五部分全量离线聚合（`18.07 s`，0 付费） |
| [`docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json`](experiments/EXP-002-R/offline-dry-run.json) | `9bc30c51e087927ac4c1a4f8da0bcd21804392c7ec70ab874e5e5941f5c6e1cc` | `DF-8` 离线预检：`paidModelRequestsSent=0`、`allOfflineGatesPass=true` |
| [`docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json`](experiments/EXP-010/results/exp010-results.json) | *(Phase 4 冻结原件，未改动)* | `git diff 76845f9f..HEAD -- docs/cognitive-evolution/experiments/EXP-010/` 为空 |

---

## 3. 已验证的一键复现与边界核查命令（已于冻结前实跑通过）

```bash
cd /Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca

# 1. Phase 5 代码格式、静态检查与全量 -race 单元测试（含 L2 4,096 穷举 + 10,000 随机 Stable Oracle、真 SQLite WAL MVCC、CE-12 回环硬上限）
test -z "$(gofmt -l internal/cogevo/eca internal/cogevo/sessionlog internal/cogevo/monitor internal/cogevo/cmd/eca-exp11 internal/cogevo/cmd/exp002r-runner)"
go vet ./internal/cogevo/...
go test -race -count=1 ./internal/cogevo/...

# 2. 严格范围纯洁性与历史快照不可变性核查（均须为空输出）
test -z "$(git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution')"
test -z "$(git diff --stat 76845f9f..HEAD -- docs/cognitive-evolution/experiments/EXP-010/)"

# 3. Core 2.0 无冲突试合并校验（不修改任何分支或工作区）
git merge-tree --write-tree feat/core-host-contract-v1 HEAD

# 4. 离线重跑 EXP-011 与 EXP-002-R Dry-Run（零付费调用、零修改 CORPUS-F1）
go run ./internal/cogevo/cmd/eca-exp11 \
  -f1 /Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202 \
  -out /tmp/exp011-verify.json
go run ./internal/cogevo/cmd/exp002r-runner \
  -mode=dry-run \
  -out /tmp/exp002r-dry-verify.json
```

---

## 4. 并行独立复验重点清单

### 4.1 供 **Claude Opus 5.5 xhigh** 复验重点
1. **补丁吸收保真度（[`18`](18-opus-patch-absorption-ledger.md)）**：核查 `OPUS-ECA-01/02/05/07/10/15/19/23/25/28/30/33/34/35/39/40` 吸收完整性，及 `callHeadText` 对 `timeout_sec`/`mode` 的 Rank 1 保留（F1 TB2 实测 `70/76`）；
2. **DF-2 形式化语义与 Graph 33 发现（[`09`](09-belief-revision.md) + `l2_oracle_test.go`）**：独立检验 `DF-2` Well-Founded Alternating Fixed Point 对暴力 $2^{|K_0|}$ Stable Conflict Model（`S == Psi(S)`）的可靠性、`Graph 33` 反例（说明为何非形式化“最小闭集”启发式会出现无根基 2-cycle 误杀）以及 `OPUS-ECA-38 K=2000` 单轮收束；
3. **DF-1 / DF-3 / DF-4 / DF-5 / DF-6 / DF-7 / DF-8 收敛检查**：核查 `OPUS-ECA-20` 段落排序、`OPUS-ECA-24` 病因非抑制、`OPUS-ECA-08/26` Core `ClaimCoverage`、`OPUS-ECA-16` 通道区分、`OPUS-ECA-14/22/27/36` 学习闭环与 `Beta-UCB` 三大失效模式，以及 `exp002r-runner` 修正后精确双侧 $\alpha=0.05$ 符号检验功效表；
4. **Core 既有缺陷剥离（[`19`](19-core-defect-cog-experience-step-deadlock.md)）**：复核生产 `MaxExperienceSteps=16` vs `apply<=8` 与 `ArgsDigest` 调用链的准确性及修复选项 A1/A2。

### 4.2 供 **Astra 6.1** 复验重点
1. **P0 快照一致性（`P4-06`）**：对抗复测 `l2_epistemic.go`（`EvidenceSnapshot`/`SnapshotRevision`/`EvalWithExposureGate`）与 `l2_sqlite_snapshot_test.go`（真实临时 Core `session.Store` SQLite WAL 并发 `RevokeSession` → `ErrSnapshotStale` 及撤销后 `PrivacyWithheld`）；
2. **原 19 个独立反例断言逐项重跑（[`17`](17-phase5-unified-finding-register.md) §2）**：覆盖 `P4-01..15` 与 `CE-03/07/08/12/15`（包括 `P4-02` 精确字节会计/UTF-8、`P4-03` CAS 单调与权威读、`P4-04` 独立 `EvalNaiveDNFWithoutPrivacy`、`P4-07` `echo pytest` 拦截与四群体 14 任务聚类 Bootstrap、`P4-08` `HintID` & 原生 `sessionlog.Extract`、`P4-09` 等条件总成本 & `AllSegmentMismatches`、`P4-10/11/12/13` L4 归因/溢出报错/精确 `+0.15` 混合提升、`P4-14` 单一预算权威 `900`/`4,500`）；
3. **`CE-12` 硬请求上限与重启持久化回环证明**：在 `internal/cogevo/cmd/exp002r-runner/` 独立复跑 `TestExp002RHardRequestCapLoopbackAndRestartPersistence`，核实第 `N+1` 次请求（及重启后请求）严格 `HTTP 429`、`0` 额外上游命中、`0` 共享 Sub2API Key 改动；
4. **边界与历史不可变性红线**：核实 `CE-01` 维持 `UNVERIFIABLE`、`CE-11`/`ID-10` 维持 `PRODUCTION_BLOCKER_OPEN`、`EXP-010/results/exp010-results.json` 零修改、所有 6 个历史/审核工作树零改动。

---

## 5. 诚实非声明（Honest Non-Claims）

1. **未证明任何在线任务因果收益**：`EXP-011` 与 `exp002r-runner` 全部为离线验证（`0` 付费请求），绝不宣称任何认知组件已提升真实 LLM 编码任务成功率或降低实付账单；
2. **未冻结具体参数与学习内容**：仅确认 Owner 冻结的 10 项 ECA 架构原则；`DF-1..DF-8` 属于条件研究实施范围，L3 门控参数、L4 `DiagnosticRepairSchema` 内容与 `Beta-UCB` 均**未冻结**；
3. **未进入生产且未批准付费实验**：`EXP-002-R` 维持 **`NOT_READY`**，生产集成维持 **`BLOCKED`**，真实 Core Engine `ID-10` 维持 **`PRODUCTION_BLOCKER_OPEN`**；
4. **未标记独立关闭**：本交接包所有修复状态止步于 **`CANDIDATE_FIXED_PENDING_INDEPENDENT_REVERIFICATION`**，等待 Opus 5.5 xhigh 与 Astra 6.1 独立复验裁决。
