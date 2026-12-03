# 24 — Phase 7 Astra 审计缺陷修复冻结与独立双审交接包

- **阶段**：LumenCortex Cognitive Evolution — Phase 7（Phase 6 Astra 独立审计缺陷修复与简化收敛）
- **交付方**：主实施工程师（Neon）
- **独立审核接收方**：
  - **Gemini Carbon**（理论、架构与设计边界独立审核）
  - **Astra 6.1**（算法、安全、实验统计学与 Go 工程独立复验）
- **冻结分支与隔离工作区**：
  - Branch：`fix/cognitive-eca-phase6-audit-findings`
  - Worktree：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-phase7-fixes`
  - 输入冻结基线：`fix/cognitive-eca-phase5-findings` @ `4796362209c1a7765f533af0e0213c0637e07fc0`（Tree `8191aee1853886ab36c3a3576f14eb65965d0c5d`）
  - 原始研究基线：`research/cognitive-evolution` @ `ae33f58` / Core `main` @ `d0e631d4`
  - 审计来源（100% 只读未改）：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-phase6-audit-47963622/docs/reviews/cognitive-evolution/phase6-audit/`

> [!CAUTION]
> **强制非声明边界与未闭阻断项（绝不自我关闭、绝不夸大、绝不越界）**
> 1. **零 Finding 自闭**：本交接包中所有 Phase 7 修复项最高状态仅为 **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`** 或 **`CANDIDATE_FIXED_WITH_INTEGRATION_DEP`**，均须由 Carbon 与 Astra 独立复验后裁定关闭。
> 2. **零改动共享 Core 生产文件**：相对 `ae33f58`，`internal/cogevo/` 与 `docs/cognitive-evolution/` 之外改动文件数严格为 **`0`**。
> 3. **生产集成与在线实验均维持未放行**：
>    - 生产 `ID-10` / `CE-11`（`IDEP-P5-2`）：**`PRODUCTION_BLOCKER_OPEN`**（`EngineID10Wired == false`）；
>    - Core 既有缺陷 `COG-EXPERIENCE-STEP-DEADLOCK`（`OPUS-ECA-21` / `IDEP-P5-5`）：Core 生产侧维持 **`OPEN`**（已补充 `#C-H1..#C-H5` 并推荐方案 A2）；
>    - `EXP-002-R`：**`NOT_READY`**（`AllowPaidNetwork == false`，全程 `0` 次付费模型调用，`0` 次连接 `:18080`）；
>    - `Beta-UCB` 与 `DiagnosticRepairSchema`：**`NOT_FROZEN`**；
>    - `CE-01`（2026-12-02 历史 7 组 DB 事发前字节）：永久 **`UNVERIFIABLE`**；
>    - 生产集成总状态：**`BLOCKED`**；本分支**未合并、未推送、未发布**。

---

## 1. Phase 7 六批原子提交清单

| 批次 | Commit SHA | 核心范围与覆盖 Finding ID | 核心 RED→GREEN 测试 |
|---|---|---|---|
| **Batch 1** | `b49723de` | 完整消化 Astra 10 份报告 + 226 项矩阵 + 44 项新/残余 ID，建立六分类统一修复台账 [`23`](23-phase7-astra-audit-remediation-register.md) | 文档台账建立 |
| **Batch 2** | `059c399a` | **L2 算法、Core 桥接、双 Tarjan SCC 性能与独立 Oracle**：`L2-P6-01, 02, 04, 05, 06, 07, 08, 09, 10`（冒号 `session_id` 围栏修复、`ExtendCoreAssessment` 5 处对齐、标准单边三值 WFS $\Phi_{\text{std}}$、混合洁净/围栏子句隔离、双 Tarjan SCC + 连续 arena + 全量 `evals`、空指纹/全三张撤销表、`09-belief-revision.md` 重写性能保证） | [`l2_phase7_test.go`](../../internal/cogevo/eca/l2_phase7_test.go)（7 项全绿）+ 独立 Oracle [`l2_phase6_test.go`](../../internal/cogevo/eca/l2_phase6_test.go) |
| **Batch 3** | `5ba89c01` | **ID-10 隐私通道、L1 权威读、TOCTOU 与 `PurgeStep` 契约**：`P6-ID10-01..09`, `L1-AUD-01..03`（`NavIndex` `derived_origins` 传递围栏、`EpisodeNoteToCorpusSession` 真实血缘、严格 `Ordinal` 零越界回退、`ValidStructuralLabel`、先检围栏 + Window W2 TOCTOU、多源信封解析 `ResolveHintEnvelopeLocator`、`FormatPurgeSafeToolPayload` 真 SQLite `PurgeStep`+`VACUUM` 0 字节扫描、`ResolveHintWithTargetRef` 非 `unmapped_source`、`AuthoritativeUnitReader` `ordinal int` + `edit_file` 伙伴裁剪） | [`id10_l1_phase7_test.go`](../../internal/cogevo/eca/id10_l1_phase7_test.go)（4 组端到端真 SQLite 套件全绿） |
| **Batch 4** | `fec252cd` | **L3 Shell/阻塞/NEVI、DF-3 时间守卫与 L4 截断/血缘/高危门**：`P6-AUD-L3-01..03`, `P6-AUD-LOOP-01`, `P6-AUD-L4-01..07`（双向只读 Shell 统一 L3/L4、转折阻塞句与 `.go` 保护、彻底删除 `ArmNEVIProxyGate`、`VerificationRecord` 空指纹对称、`Status=="running"` 拦截、重命名 `DeprecatedStatelessClosedLoopStep`、`cutUTF8TokenBoundary` 修复真实 `CORPUS-F1` 唯一探针 `0/1→1/1` 自匹配、`cutUTF8Head(ef,48)`、`OriginLineageRoots` + `-retry`、`canonicalTaskFingerprint`、`SelectApplicableSchemaForExecution`、全 23 类破坏性命令、4 特征行上限） | [`l3_l4_phase7_test.go`](../../internal/cogevo/eca/l3_l4_phase7_test.go)（7 项全绿） |
| **Batch 5** | `b26aebcf` | **`EXP-012` 修订与 `EXP-002-R` 代理加固**：`EXP12-AUD-01..05`, `L2-P6-03`, `L1-AUD-07/08`, `P6-EXP002R-01..06`（`exp002r-runner` 名义步数 `400`、`RecoveryReserveRequests==0` 拒收、单次恢复 `15` 步跨重启硬限、`:018080` 数值端口 + `DialContext` 双阻断、`d=36` 精确表 & `FALSIFY (b)` 明确尺度；`eca-exp12` 内嵌洁净室独立 $2^{|U_1|}$ 稳定击败集 Oracle [`oracle.go`](../../internal/cogevo/cmd/eca-exp12/oracle.go)、补齐 `Pin+Versions` 与 `E-4096` & 真实 `OX38 K=2000`、258 会话 `ExactLocator` `161/362` vs `129/362`、两阶段分层 Bootstrap、`HostVerifiedRecordCount` 动态扫描、`79/79` & `70/70` 并列、真实 F1 自匹配 `1/1`） | [`runner_phase7_test.go`](../../internal/cogevo/cmd/exp002r-runner/runner_phase7_test.go) + [`exp12_phase7_test.go`](../../internal/cogevo/cmd/eca-exp12/exp12_phase7_test.go) |
| **Batch 6** | *(本冻结提交)* | **Core 2.0 集成文档收敛与最终交接**：`P6-AUD-DEADLOCK-01`（[`19`](19-core-defect-cog-experience-step-deadlock.md) 补齐 `#C-H1..#C-H5` 并推荐方案 A2）、`P6-CORE20-01`（[`14`](14-core-2.0-integration.md) §10 三分支 `merge-tree`）、`P6-EXP002R-03`（[`15`](15-implementation-roadmap.md) & [`decisions/README.md`](decisions/README.md) 历史废止注记）、回填 [`23`](23-phase7-astra-audit-remediation-register.md) 与本文档 [`24`](24-phase7-freeze-handoff.md) | 见 §3 完整冻结验收命令 |

---

## 2. 历史冻结工件与 Phase 7 新增产物 SHA-256 清单

### 2.1 100% 保持只读未改的历史冻结工件

| 工件路径 | 预期 / 实测 SHA-256 | 保护机制 |
|---|---|---|
| `archives/cogevo-corpus-f1-20261202/MANIFEST.sha256` | `1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c` | 严格 `?mode=ro&immutable=1` 打开 |
| `docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json` | `42de3b7f6205c8d7a0e101555e58c81efa60216092d438813bcb32f2019b0cb5` | `eca-exp12` 硬拒覆盖 |
| `docs/cognitive-evolution/experiments/EXP-011/results/exp011-results.json` | `20ba8ea238d0500833ce0107197d30611eab440a989b230afb712c3d7fbdc48e` | `eca-exp12` 硬拒覆盖 |
| `docs/cognitive-evolution/experiments/EXP-012/results/exp012-results.json` | `3495bc72e19052ec7d294819cf0dd8da682d3b6f5d1559305ccb19c1de2ecd1f` | `eca-exp12` 硬拒覆盖 |
| `docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json` | `9bc30c51e087927ac4c1a4f8da0bcd21804392c7ec70ab874e5e5941f5c6e1cc` | `exp002r-runner` 硬拒覆盖 |
| `docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase6.json` | `a12d2a0ddd32527b843f3fdab072939500823474bf9dbadeac301154b1b61f6e` | `exp002r-runner` 硬拒覆盖 |

### 2.2 Phase 7 独立新增修订产物

| 新增工件 | 字节数 | SHA-256 | 复现性说明 |
|---|---:|---|---|
| [`EXP-012/results/exp012-revised-phase7.json`](experiments/EXP-012/results/exp012-revised-phase7.json) | `10,476` | `c7dacde0552a42b72b0878e64c55b0389b84459d828eb7cb4624014bbc22512a` | 除 `elapsedSeconds` 与 `ox38K2000ElapsedMs` 两项实时耗时外，全部非时间字段确定性复现（`-fixed-timestamp=2026-12-03T00:00:00Z`） |
| [`EXP-002-R/offline-dry-run-phase7.json`](experiments/EXP-002-R/offline-dry-run-phase7.json) | `14,939` | `bb9577e6b95aaf6b03dd1faba63d66e0b0e50a9f22e7839b2aa5644cd2250e7a` | `-fixed-timestamp=2026-12-03T00:00:00Z` 双次重跑 SHA-256 **100% 逐字节一致** |

---

## 3. 独立复验一键命令清单（零联网、零付费）

```bash
cd /Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-phase7-fixes
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOWORK=off CGO_ENABLED=1

# 1. 格式、静态检查与全量 11 包竞态测试
test -z "$(gofmt -l internal/cogevo/)"
go vet ./internal/cogevo/...
go test -race -count=1 ./internal/cogevo/...

# 2. 范围纯洁性与历史冻结工件不可变核查
test -z "$(git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution')"
test -z "$(git diff --stat 47963622..HEAD -- \
  docs/cognitive-evolution/experiments/EXP-010/ \
  docs/cognitive-evolution/experiments/EXP-011/results/ \
  docs/cognitive-evolution/experiments/EXP-012/results/exp012-results.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase6.json)"

# 3. EXP-002-R 付费锁与字节级可复现校验
! go run ./internal/cogevo/cmd/exp002r-runner -mode=live 2>/dev/null
diff -u docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json \
  <(go run ./internal/cogevo/cmd/exp002r-runner -mode=dry-run -fixed-timestamp=2026-12-03T00:00:00Z)

# 4. 三分支 Core 2.0 merge-tree 只读核查（绝不执行真实合并）
git merge-tree --write-tree feat/core-host-contract-v1 HEAD
git merge-tree --write-tree feat/core-2.0-final-completion HEAD || true
git merge-tree --write-tree fix/core-p2-joint-remediation-20261202 HEAD || true
```

---

## 4. 分工定向独立复核要点

### 4.1 供 Gemini Carbon（理论、架构与复杂度收敛审核）
1. 核查 [`09-belief-revision.md`](09-belief-revision.md) 中标准单边三值 WFS $\Phi_{\text{std}}$ 与重新定义的诚实性能保证（`|S|=1` $O(N)$ vs `|S|=N` $O(N^2)$ 与双 Tarjan SCC 推导），确认无虚假线性声明且未破坏 Owner §6 隐私不可见性；
2. 核查 [`19-core-defect-cog-experience-step-deadlock.md`](19-core-defect-cog-experience-step-deadlock.md) 方案 A1 的 `#C-H1..#C-H5` 与推荐方案 A2 是否自洽，以及 [`14-core-2.0-integration.md`](14-core-2.0-integration.md) `IDEP-P5-1..6` 是否完整界定共享 Core 边界；
3. 核查 [`06`](06-attention-architecture.md)、[`07`](07-learning-architecture.md)、[`10`](10-metacognition.md) 是否坚守“不扩展新模块、`Beta-UCB` & `DiagnosticRepairSchema` 不冻结、`ArmNEVIProxyGate` 已彻底移除”的简化收敛纪律。

### 4.2 供 Astra 6.1（对抗性算法、安全与实验复现审核）
1. **L2 专项**：用独立对抗探针复核 `obsSessionID` 含冒号 ID（`L2-P6-01`）、`ExtendCoreAssessment` 全部 5 处 Core `AssessCognition` 语义（`L2-P6-02`）、`OPUS-ECA-37` 与 `T-4096`/`E-4096`/`T-10000-pure`/`AsymFenced-1500` 对独立洁净室 Oracle 0 错误（`L2-P6-03/05/06`）、双 Tarjan SCC `S=2000` 派生链与 `|S|=N` 全量 `evals`（`L2-P6-04`）、`ValidateExposure` 始终执行与全三张 SQLite 撤销表（`L2-P6-07/08`）；
2. **ID-10 & L1 专项**：复核 `NavIndex` 传递围栏与 `EpisodeNoteToCorpusSession` 血缘（`P6-ID10-01`）、`Ordinal` 越界零回退（`P6-ID10-02`、`L1-AUD-01/02`）、`ValidStructuralLabel`（`P6-ID10-03`）、SQLite `AFTER INSERT` Window W2 TOCTOU（`P6-ID10-06`）、多源信封解析（`P6-ID10-07`）、`FormatPurgeSafeToolPayload` 经真实 `PurgeStep`+`VACUUM` 0 字节扫描（`P6-ID10-08`）及 `Store.Projection` 非 `unmapped_source`（`P6-ID10-09`）；
3. **L3/L4/Loop 专项**：复核双向只读 Shell 矩阵（`P6-AUD-L3-01`）、转折阻塞句与文件名点号（`P6-AUD-L3-02`）、`running` 会话时间守卫（`P6-AUD-LOOP-01`）、真实 `CORPUS-F1` 唯一探针 `1/1` 自匹配（`P6-AUD-L4-01`）、UTF-8 `ef[:48]`（`P6-AUD-L4-02`）、同 `LineageRoot` 兄弟防自证与空指纹别名（`P6-AUD-L4-03/04`）、`SelectApplicableSchemaForExecution` 与 23 类破坏性命令（`P6-AUD-L4-05/06`）；
4. **实验与执行器专项**：复跑 `eca-exp12` 对比 [`exp012-revised-phase7.json`](experiments/EXP-012/results/exp012-revised-phase7.json) 与复跑 `exp002r-runner` 校验 `P6-EXP002R-01..06` 及全部历史冻结快照 SHA-256 零变化。
