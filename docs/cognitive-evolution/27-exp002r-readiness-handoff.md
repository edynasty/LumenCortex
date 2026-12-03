# 27 — Research Convergence & EXP-002-R Engineering Readiness 双独立审核交接包

- **阶段**：LumenCortex Cognitive Evolution — Research Convergence & EXP-002-R Engineering Readiness
- **实施分支与隔离工作区**：
  - Branch：`research/eca-exp002r-readiness`
  - Worktree：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/eca-exp002r-readiness`
- **冻结输入基线（只读未改）**：
  - Branch：`fix/cognitive-eca-phase6-audit-findings`
  - Commit：`28da149c9c710675f13c67d745ab7b1b6feb3a12`（Tree `12f783cdb9e980931897064995ce87664414672a`）
- **独立审核分工**：
  - **Astra 6.1**：独立审核工程实现、隔离安全、14 项预算/故障门禁、20 题任务仓/Verifier 与科学有效性；
  - **Gemini Carbon**：独立审核 ECA 架构冻结边界、单因子对照设计、先例原型覆盖与实验理论有效性。

> [!CAUTION]
> **强制状态与红线声明（本交接包绝不越权放行）**
> - **`EXP-002-R`**：继续维持 **`NOT_READY`**（`AllowPaidNetwork = false`，`0` 次付费模型调用，`0` 次连接 `:18080`，零触碰 Sub2API Key）；
> - **生产集成**：继续维持 **`BLOCKED`**（相对 `ae33f58`，`internal/cogevo/` 与 `docs/cognitive-evolution/` 之外修改文件数严格为 **`0`**）；
> - **未闭阻塞项原样保留**：`ID-10`（`IDEP-P5-2` / `P6-ID10-08,09`）= **`PRODUCTION_BLOCKER_OPEN`**；`COG-EXPERIENCE-STEP-DEADLOCK`（`IDEP-P5-5` / `P6-AUD-DEADLOCK-01`）= **`OPEN`**；`CE-01`/`URC-17` = **`UNVERIFIABLE`**；
> - **未冻结研究内容原样保留**：`NEVI` = **`UNPROVEN`**；NEVI 阈值（`14.4 / 8.31`）= **`NOT_FROZEN`**；`DiagnosticRepairSchema` 学习内容 = **`NOT_FROZEN`**；`Beta-UCB` = **`NOT_FROZEN`**；
> - **零 Finding 自闭**：本阶段所有修复项均标注 **`CANDIDATE_FIXED_PENDING_AUDIT`**，须由 Astra 与 Carbon 独立复验后决定关闭；
> - **零合并、零推送、零发布**；所有历史冻结产物（`EXP-010`、`EXP-011`、`EXP-012`、`offline-dry-run*.json`）与正式 TB2 100% 保持只读未改。

---

## 1. 十项最终交付物与原子提交索引（对应 Owner §12）

| # | 交付物 | 精确路径 | 对应提交 |
|---|---|---|---|
| **1** | ECA 架构冻结及明确延期清单 | [`25-eca-architecture-freeze-and-deferral.md`](25-eca-architecture-freeze-and-deferral.md) | `8565fd6b` (Batch 1) |
| **2** | Residual Finding Register（全量保留 Carbon + Astra 编号，六分类收敛） | [`26-residual-finding-register.md`](26-residual-finding-register.md) | `8565fd6b` (Batch 1) + 定向修复 `3c8ede62` (Batch 2) |
| **3** | **`ADM-06` 真实研究态配对分叉执行器**（G2） | [`internal/cogevo/exp002r/executor.go`](../../internal/cogevo/exp002r/executor.go)、[`snapshot.go`](../../internal/cogevo/exp002r/snapshot.go)、[`tools.go`](../../internal/cogevo/exp002r/tools.go)、[`stats.go`](../../internal/cogevo/exp002r/stats.go) | `010c5320` (Batch 4) |
| **4** | **20 题隔离 Stage 1 任务仓与 `MANIFEST.sha256`**（G3） | [`experiments/EXP-002-R/stage1-corpus/`](experiments/EXP-002-R/stage1-corpus/)（`tasks.json`、`tasks/S1-01..20/`、`MANIFEST.sha256` = `c04d3e2f…`） | `907ab934` (Batch 3) |
| **5** | **20 个固定外部行为 Verifier**（严格位于工作区外部） | [`experiments/EXP-002-R/stage1-corpus/verifiers/`](experiments/EXP-002-R/stage1-corpus/verifiers/) + 零模型校验 [`corpus_test.go`](../../internal/cogevo/exp002r/corpus_test.go) | `907ab934` (Batch 3) |
| **6** | **Mock Provider + 本地工具 20 题端到端演练** | [`mock_provider.go`](../../internal/cogevo/exp002r/mock_provider.go)、[`cmd/exp002r-runner/main.go`](../../internal/cogevo/cmd/exp002r-runner/main.go)（`-mode=mock-e2e`）、[`stage1-mock-e2e-drill.json`](experiments/EXP-002-R/stage1-mock-e2e-drill.json) | `010c5320` (Batch 4) |
| **7** | **14 项请求/Token/恢复/故障硬门禁** | [`proxy.go`](../../internal/cogevo/exp002r/proxy.go) + [`executor_and_gates_test.go`](../../internal/cogevo/exp002r/executor_and_gates_test.go) | `010c5320` (Batch 4) |
| **8** | **G2/G3 准入证据与协议收敛更新** | [`EXP-002-R-cognitive-control-and-learning.md`](experiments/EXP-002-R-cognitive-control-and-learning.md)、[`stage1-mock-e2e-drill.json`](experiments/EXP-002-R/stage1-mock-e2e-drill.json) | `010c5320` + Batch 5 |
| **9** | **Stage 1 Owner 书面授权申请（G4）** | [`STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md)（完整覆盖 Owner §11 全部 16 项） | Batch 5 |
| **10** | **双独立审核交接包（本文件）** | [`27-exp002r-readiness-handoff.md`](27-exp002r-readiness-handoff.md) | Batch 5 |

### Batch 2 定向残余缺陷修复摘要（`3c8ede62`）
- **`P7-L2-01`**（[`l2_core_bridge.go`](../../internal/cogevo/eca/l2_core_bridge.go)）：沿 `Dependencies` 固定点传播最弱前提 `EvidenceRank` 与适用度钳位；移除 `StatusQualified` 豁免对齐 Core `Status=="active"`；补全 `n.Experience` 来源会话覆盖（`Origin`/`Validation`/`Uses`）。
- **`P7-L2-02`**（[`l2_epistemic.go`](../../internal/cogevo/eca/l2_epistemic.go)）：`hasCleanNonStaleClause` 排除依赖 `PrivacyWithheld` 上游 `Item` 的子句。
- **`L2-P6-09` + 深链内存上界**（[`l2_epistemic.go`](../../internal/cogevo/eca/l2_epistemic.go)）：将 `MaxGraphItems`/`MaxGraphLocators` 在 `enforceBounds=false` 下纳入 `g.oversized`；在权威入口 `EvalWithExposureGate` 新增 `MaxGraphDistinctSessions=1024` 与 `MaxSourceClosureEntries=262144` fail-closed 上界（`ErrResourceLimitExceeded`）。
- **`L2-P6-08`**（[`l2_epistemic.go`](../../internal/cogevo/eca/l2_epistemic.go)）：新增 `ExpandSessionKeys` 辅助并显式声明 `SnapshotKeys` 世界侧祖先展开义务；统一 `Obs` 撤销先于缺失判定返回 `LogicStale`。
- **`P6-AUD-L4-03`**（[`l4_learning.go`](../../internal/cogevo/eca/l4_learning.go)）：`DiagnosticRepairSchema` 记录 `HasExplicitOriginLineage`；当来源或反馈任一侧缺失显式 `LineageRoot` 时，`ApplyInterventionalFeedbackWithPolicy` 严格 fail-closed 拒绝晋升 `SchemaValidated`。
- **`P7-EXP002R-01`**（[`cmd/exp002r-runner/main.go`](../../internal/cogevo/cmd/exp002r-runner/main.go)）：`StateSnapshot()` 深拷贝 `RecoveryAttemptSteps`。
- **`L2-P6-05` & `P7-DOC-01`**（[`09-belief-revision.md`](09-belief-revision.md)、[`14-core-2.0-integration.md`](14-core-2.0-integration.md)）：修正定理 2 无条件双射措辞、补充显式资源上限文档、补全 40 位 `feat/core-host-contract-v1` Commit SHA。

---

## 2. 关键工件 SHA-256 与不可变性核对清单

| 工件 | 预期 SHA-256 | 性质 |
|---|---|---|
| `docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus/MANIFEST.sha256` | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804` | **新增 G3 冻结清单（123 文件，20 题）** |
| `docs/cognitive-evolution/experiments/EXP-002-R/stage1-mock-e2e-drill.json` | `0738593965f0ceec72fd279cbc1d8f842237016852756a71f4c542fccd0d79d7` | **新增 G2 20 题 Mock E2E 实测产物（282 请求 / 253,733 tokens / 100% 隔离）** |
| `docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json` | `bb9577e6b95aaf6b03dd1faba63d66e0b0e50a9f22e7839b2aa5644cd2250e7a` | **历史冻结（只读未改，`-mode=dry-run` 逐字节一致）** |
| `docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase6.json` | `a12d2a0ddd32527b843f3fdab072939500823474bf9dbadeac301154b1b61f6e` | **历史冻结（只读未改）** |
| `docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json` | `9bc30c51e087927ac4c1a4f8da0bcd21804392c7ec70ab874e5e5941f5c6e1cc` | **历史冻结（只读未改）** |
| `docs/cognitive-evolution/experiments/EXP-012/results/exp012-revised-phase7.json` | `c7dacde0552a42b72b0878e64c55b0389b84459d828eb7cb4624014bbc22512a` | **历史冻结（只读未改）** |
| `docs/cognitive-evolution/experiments/EXP-012/results/exp012-results.json` | `3495bc72e19052ec7d294819cf0dd8da682d3b6f5d1559305ccb19c1de2ecd1f` | **历史冻结（只读未改）** |
| `docs/cognitive-evolution/experiments/EXP-011/results/exp011-results.json` | `20ba8ea238d0500833ce0107197d30611eab440a989b230afb712c3d7fbdc48e` | **历史冻结（只读未改）** |
| `docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json` | `42de3b7f6205c8d7a0e101555e58c81efa60216092d438813bcb32f2019b0cb5` | **历史冻结（只读未改）** |

### Core 2.0 三分支只读 `git merge-tree` 复核（锚点 `010c5320`）
- `feat/core-host-contract-v1`（`9ccc20075de0f07d472e2d250348a4cb66df616c`）：**0 冲突**（Tree `79e8f58158363dac372100816092fce420c03349`）
- `feat/core-2.0-final-completion`（`7240e8eefcc2398cc026793c2d520365f0d54d3e`）：仅 3 处继承 `ID-09` 历史文件冲突，`internal/cogevo/` 与 `docs/cognitive-evolution/` **0 冲突**（含冲突树 `bf5d619c268c4e05b959bd794b8c569edb49483a`，按 `IDEP-P5-6` 一律取 Core 2.0 侧）
- `fix/core-p2-joint-remediation-20261202`（`c127ad8d3cf6d4747b346535d2b56a5c395972c8`）：相同 3 处 `ID-09` 冲突，0 新增冲突（含冲突树 `8eab11c0ba8aeb9bcc526fbdeb204cdd0ea56f22`）

---

## 3. 独立复验一键命令清单（零联网、零付费、只读复现）

```bash
cd /Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/eca-exp002r-readiness
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOWORK=off CGO_ENABLED=1

# 1. 格式、静态检查与全量 cogevo 竞态测试（含 Batch 2 定向修复 + G3 20 题零模型校验 + G2 14 门禁 + 20 题 Mock E2E）
test -z "$(gofmt -l internal/cogevo/)"
go vet ./internal/cogevo/...
go test -race -count=1 ./internal/cogevo/...

# 2. 范围纯洁性与历史冻结产物零篡改校验
test -z "$(git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution')"
test -z "$(git diff --stat 28da149c..HEAD -- \
  docs/cognitive-evolution/experiments/EXP-010/ \
  docs/cognitive-evolution/experiments/EXP-011/results/ \
  docs/cognitive-evolution/experiments/EXP-012/results/ \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase6.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json)"

# 3. G3 20 题任务仓 MANIFEST.sha256 校验
(cd docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus && shasum -a 256 -c MANIFEST.sha256)

# 4. 付费模式硬拒绝 + Phase 7 dry-run 逐字节一致 + Mock E2E 独立重跑
! go run ./internal/cogevo/cmd/exp002r-runner -mode=live 2>/dev/null
diff -u docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json \
  <(go run ./internal/cogevo/cmd/exp002r-runner -mode=dry-run -fixed-timestamp=2026-12-03T00:00:00Z)
go run ./internal/cogevo/cmd/exp002r-runner -mode=mock-e2e -fixed-timestamp=2026-12-03T00:00:00Z -out /tmp/exp002r-audit-rerun.json
```

---

## 4. 定向审核核查清单

### 4.1 供 Astra 6.1（工程实现、隔离安全与科学有效性审核）
1. **Batch 2 残余缺陷独立复验**：`P7-L2-01`（多跳最弱前提 `EvidenceRank`、`StatusQualified`、`Experience.Origin`）、`P7-L2-02`、`L2-P6-09`（16,385 条目诊断图 + `MaxSourceClosureEntries` 深链 fail-closed）、`L2-P6-08`（`ExpandSessionKeys`）、`P6-AUD-L4-03`（缺 `LineageRoot` fail-closed）、`P7-EXP002R-01`（`RecoveryAttemptSteps` 深拷贝）；
2. **G2 真实配对分叉执行器与 14 项硬门禁**：审查 `internal/cogevo/exp002r/` 的 `ForkSnapshot` 冻结/恢复完整性（文件+POSIX 权限+Git HEAD/index+零隐藏推理）、物理跨臂隔离、工具沙箱、实时隐私围栏、以及 14 项代理门禁（特别关注 Token 预算独立计量、不双计缓存、`fsync` 失败回滚、异常退出 `in_flight`/损坏文件 fail-closed、中途停止与超时）；
3. **G3 20 题任务仓与外部 Verifier**：独立重跑 20 题零模型红/绿/作弊对照与 `MANIFEST.sha256`，核实零 TB2 重叠、零 PII、零 Verifier 答案泄漏。

### 4.2 供 Gemini Carbon（实验理论有效性、单因子设计与架构收敛审核）
1. **架构冻结与延期纪律**：审查 [`25`](25-eca-architecture-freeze-and-deferral.md) 与 [`26`](26-residual-finding-register.md)，确认 10 项冻结契约准确界定设计边界，未擅自冻结 `NEVI` 阈值/`DiagnosticRepairSchema`/`Beta-UCB`，未将生产阻塞重新归类为研究限制；
2. **单因子对照与先例覆盖理论有效性**：审查 20 题五类先例原型分布（`6` 适用 / `4` 同症异因 / `4` 过期 v1 / `3` 无相关 / `3` 误导有毒）、主动 `recall` 三臂一致性、Locator-only 通道与等字节 `placebo_hint` 对比是否严格隔离主动推送净效应；
3. **统计协议与 G4 申请**：核实 [`STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md) 对 `N=20` 工程试点定位与 `N=120 / 83.34%` 功效前提的边界声明是否充分严谨。
