# 23 — Phase 7 Astra Phase 6 独立审计缺陷统一修复台账

- **阶段**：LumenCortex Cognitive Evolution — Phase 7（Phase 6 Astra 独立审计缺陷修复与简化收敛）
- **主实施工程师**：主实施者（严格遵循“谁实施谁负责，Carbon 与 Astra 独立审核；绝不自行关闭任何 Finding”）
- **冻结输入基线**：
  - Phase 6 分支：`fix/cognitive-eca-phase5-findings`
  - Phase 6 Commit：`4796362209c1a7765f533af0e0213c0637e07fc0`
  - Phase 6 Tree：`8191aee1853886ab36c3a3576f14eb65965d0c5d`
- **Phase 7 独立实施工作区**：
  - Branch：`fix/cognitive-eca-phase6-audit-findings`
  - Worktree：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-phase7-fixes`
  - 独立审计来源（只读，未修改）：`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-phase6-audit-47963622/docs/reviews/cognitive-evolution/phase6-audit/`（10 份报告 + 226 项全量复验矩阵 + 全部 `probes/` 与 `raw/` 证据）

> [!IMPORTANT]
> **Phase 7 状态与范围纪律（红线）**
> 1. **不重新设计 ECA、不扩大架构范围、不增加新的 Cognitive 模块**，以修复真实缺陷与简化不必要复杂度为唯一目标。
> 2. **绝不机械关闭或自行关闭任何 Finding**：所有代码/文档修复条目最高仅可标注 **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`** 或 **`CANDIDATE_FIXED_WITH_INTEGRATION_DEP`**，等待 Gemini Carbon 与 Astra 6.1 独立复验后裁定关闭。
> 3. **零改动共享 Core 生产文件**：相对 `ae33f58` 不修改 `internal/cogevo/` 与 `docs/cognitive-evolution/` 之外任何生产代码；涉及共享 Core 生产代码的改动全部登记于 Core 2.0 Integration Dependency（`IDEP-P5-1..6`），交由 Core 主线负责人协调。
> 4. **保留全部历史冻结证据**：不改动正式 TB2 历史证据、`EXP-010/results/`、`EXP-011/results/`、`EXP-012/results/exp012-results.json`、`EXP-002-R/offline-dry-run.json` 与 `EXP-002-R/offline-dry-run-phase6.json`；Phase 7 修正重跑另立修订产物文件并记录前后差异。
> 5. **永久/未闭状态如实维持**：生产 `ID-10` / `CE-11` = **`PRODUCTION_BLOCKER_OPEN`**；`COG-EXPERIENCE-STEP-DEADLOCK`（`OPUS-ECA-21` / `IDEP-P5-5`）生产侧 = **`OPEN`**；`EXP-002-R` = **`NOT_READY`**（0 付费调用，`AllowPaidNetwork=false`）；`Beta-UCB` & `DiagnosticRepairSchema` = **`NOT_FROZEN`**；`CE-01` = **`UNVERIFIABLE`**；未合并、未推送、未发布。

---

## 1. Astra Phase 6 复验输入基线总览（226 项原始编号 + 44 项新检出/残余编号）

Astra Phase 6 独立审计在 `47963622` 上完成对 226 项原始编号的逐行复验：
- **Opus Phase 5（67 项）**：`36 CLOSED_VERIFIED`、`31 PARTIALLY_RESOLVED`、`0 OPEN`
- **Astra 原始复验矩阵（95 项：`CE` 18 + `P4` 15 + `OPUS-ECA` 40 + `URC` 22）**：`44 CLOSED_VERIFIED`、`37 PARTIALLY_RESOLVED`、`2 OPEN`（`OPUS-ECA-21`, `URC-14`）、`2 PRODUCTION_BLOCKER`（`CE-11`, `URC-04`）、`8 ACCEPTED_LIMITATION`、`2 UNVERIFIABLE`（`CE-01`, `URC-17`）
- **Carbon `DF-1..DF-8`（8 项）**：`1 CLOSED_VERIFIED`（`DF-4`）、`6 PARTIALLY_RESOLVED`、`1 PRODUCTION_BLOCKER`（`DF-6`）
- **Neon `P6-RC-01..10`（10 项）**：`8 PARTIALLY_RESOLVED`、`1 OPEN`（`P6-RC-07`）、`1 PRODUCTION_BLOCKER`（`P6-RC-03`）
- **`ADM-01..21`（21 项）**：`18 CLOSED_VERIFIED`、`2 PARTIALLY_RESOLVED`（`ADM-05`, `ADM-06`）、`1 ACCEPTED_LIMITATION`（`ADM-13`）
- **算法专项（25 项：`ORACLE`/`F1`/`F3`/`F4`）**：`15 CLOSED_VERIFIED`、`7 PARTIALLY_RESOLVED`、`3 ACCEPTED_LIMITATION`

新检出/残余缺陷全量保留原始编号，按六大类别与五大根因批次分组如下（零遗漏）。

---

## 2. 六分类根因修复总表（保留全部原始 Astra Phase 6 ID）

类别编码：
- **`[ALG]` 算法缺陷**
- **`[SEC]` 安全和隐私缺陷**
- **`[PERF]` 性能缺陷**
- **`[EXP]` 实验方法缺陷**
- **`[CORE20]` Core 2.0 集成阻塞**
- **`[LIMIT]` 已接受的研究限制**

### 2.1 第一优先级：L2 认识状态、Core 桥接与性能保证（计划 Batch 2）

| Astra ID | 级别 | 六分类 | 关联历史编号 | 精确源码/文档位置 | 核心缺陷摘要 | Phase 7 目标状态与修复批次 |
|---|---|---|---|---|---|---|
| **`L2-P6-01`** | **P1** | `[SEC]` | `P5-L2-04`, `OPUS-ECA-05`, `URC-03`, `DF-2` | `eca/l2_epistemic.go` | `obsSessionID` 用 `strings.IndexAny(ref, ":#")` 首冒号截断，合法含 `:` 的 Core `session_id`（如 `"ws:s_secret:9"`）绕过 `FencedSessions` 返 `PrivacyClear, Usable=true` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`, `l2_phase7_test.go` RED→GREEN） |
| **`L2-P6-02`** | **P1** | `[ALG]` | `P5-ARCH-02`, `DF-2` | `eca/l2_core_bridge.go` | `ExtendCoreAssessment` 与 Core `AssessCognition` 5 处语义背离：(a) 拒 6..16 合法依赖；(b) 忽略 `Times.Valid` 重叠 & `scopeKey` `"\|"` 碰撞；(c) `ExtraJustifications` 丢弃 `baseCheckID` 把 `Stale` 错提为 `Current`；(d) `CandidateOnly` 置 `Usable=true` 且对抗 `Unknown(2)` 失配；(e) 非会话 `Withdrawn` 降级 `Unknown` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`, `l2_phase7_test.go` RED→GREEN） |
| **`L2-P6-04`** | **P2** | `[PERF]` | `P5-L2-06`, `ORACLE-B`, `OPUS-ECA-06/38` | `eca/l2_epistemic.go`, `09-belief-revision.md` | `sessClosure` 无缩点逐会话 BFS 在派生链上退化 `15.91×`（`19.23×` 耗时）；`\|S\|=N` 活链逐节点物化 `[]string` 耗时 `13.03×`、堆 `1.81 GB`（`18.37×`）且内层字/切片循环未计入 `evals`，证伪定理 4 线性声明 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`: 双 Tarjan SCC + 连续 arena + 全量 `evals` + 重写定理 4） |
| **`L2-P6-05`** | **P2** | `[ALG]` | `OPUS-ECA-37`, `URC-02` | `eca/l2_epistemic.go`, `09-belief-revision.md` | `phiFromGrounded` 附加多余的 `hasClauseIn(i, valid)` 导致 79.7% 唯一稳定模型非必要漏判与 `OPUS-ECA-37` 失配，文档 §5 误归因于 co-NP 回溯；升级为更简单的标准三值 WFS $\Phi_{\text{std}}$ 并保持独立洁净室 Oracle 分离 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`: `OPUS-ECA-37` 0 未决, `T-4096` 漏判 `64→32`, 洁净室 Oracle 分离） |
| **`L2-P6-06`** | **P2** | `[ALG]` `[SEC]` | `P5-L2-04`, `URC-03` | `eca/l2_epistemic.go` | 多子句反方含 1 条洁净子句 + 1 条围栏子句时，条目级 `priv[N]==PrivacyWithheld` 连坐抹除其洁净冲突，使对立主张翻为 `Usable=true` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`: 拆分 `ownFenced` 与 `clause.fencedObs`） |
| **`L2-P6-07`** | **P2** | `[SEC]` | `P5-L2-08`, `P4-06`, `URC-01` | `eca/l2_epistemic.go` | `!anyUsable` 时跳过 `ValidateExposure`，吞掉中段 `context.Canceled` 与 `WorkspaceFingerprint` 漂移并置 `SnapshotVerified=true` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`: 始终执行 `ValidateExposure`） |
| **`L2-P6-08`** | **P2** | `[SEC]` | `P5-L2-08`, `P4-06`, `URC-01` | `eca/l2_sqlite_snapshot.go`, `l2_epistemic.go` | 初始 `WorkspaceFingerprint==""` 跳过漂移复核；漏查 `session_relations`/`child_session`；未深克隆输入 map、缺 `Revoked`；`CollectKeys` 未含派生祖先且缺 `nil` 保护 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`: 全三张撤销表 + 空指纹复核 + `maps.Clone` + `Revoked`） |
| **`L2-P6-09`** | **P3** | `[ALG]` | `P5-L2-01/02` | `eca/l2_epistemic.go` | `g.oversized` 死字段（`EvalWithExposureGate` 未拒 `enforceBounds=false` 越界图）；`NewEpistemicGraph` 浅拷贝切片可被准入后篡改；`EvalBoundedDNFWithPrivacy(g, nil)` panic；`SnapshotWorld` 硬编码 `evals=len(g.order)` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`） |
| **`L2-P6-10`** | **P3** | `[ALG]` | `URC-02` | `eca/l2_epistemic.go` | `top1Rank`/`top2Rank` 以 `math.MinInt` 作未设置哨兵导致 `EvidenceRank==math.MinInt` 矛盾双方同 `Usable=true` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`059c399a`: `hasTop1`/`hasTop2` 布尔标记） |

### 2.2 第二优先级：ID-10 隐私通道、L1 权威读取与围栏传播（计划 Batch 3）

| Astra ID | 级别 | 六分类 | 关联历史编号 | 精确源码/文档位置 | 核心缺陷摘要 | Phase 7 目标状态与修复批次 |
|---|---|---|---|---|---|---|
| **`P6-ID10-01`** | **P1** | `[SEC]` | `P5-MEM-11`, `P5-LOOP-01`, `URC-04`, `DF-3`, `DF-6` | `corpus/corpus.go`, `eca/l1_navigator.go`, `eca/loop_min.go` | (1) L1 `NavIndex` 无 `derived_origins` (`SessionDerivedFrom`) 传递围栏闭包；(2) `EpisodeNoteToCorpusSession` 合成 `"note_..."` SessionID 丢弃 `ProvenanceSource`，绕过全量 SQLite `source_fences` 泄漏复述密文 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`, `id10_l1_phase7_test.go`） |
| **`P6-ID10-02`** | **P2** | `[SEC]` `[ALG]` | `P5-MEM-03`, `P4-08` | `eca/hint_resolver.go`, `eca/loop_min.go` | `Ordinal > 0` 越界或与 `CallID` 失配静默回退兄弟调用或 `pm.Content`；纯工具行 `Ordinal=0, CallID=""` 误报 `NotFound`；`BuildPrecedentFromNavAtTime` 漏填 `Ordinal` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`, 严禁越界回退 + 补填 `Ordinal`） |
| **`P6-ID10-03`** | **P2** | `[SEC]` | `P5-MEM-10/13/14` | `eca/hint_channel.go`, `eca/l3_metacog.go` | `sanitizeStructuralLabel` 允许 120B 多行散文/指令注入 `Role="user"`；`AuditChannelInvariants` 未检 `env.Body` 合规性 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`, `ValidStructuralLabel` 双侧强检） |
| **`P6-ID10-04`** | **P3** | `[SEC]` | `P4-08`, `P5-MEM-12` | `eca/hint_channel.go`, `08-typed-cognitive-hint-channel.md` | `cleanLocs` 未去重改变 `HintID`；`HintLocator.Valid()` 未拒负 `Ordinal` 与非法字符；文档 `08:39` 笔误 `FirstSeq > 0` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`） |
| **`P6-ID10-05`** | **P3** | `[SEC]` | `P5-MEM-10/13` | `eca/hint_channel.go` | `ProjectHintMessage` 未拒 `EmittedAtStep<=0` / `TTLSteps>0`；旧拷贝正文构造函数未显式弃用隔离 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`, 重命名 `DeprecatedLegacy*`） |
| **`P6-ID10-06`** | **P2** | `[SEC]` | `P5-MEM-10`, `CE-11` | `eca/hint_resolver.go`, `08-typed-cognitive-hint-channel.md` | 先读密文入内存再查围栏（已物理删源报 `NotFound` 非 `Fenced`）；返回前 Window W2 TOCTOU 未二次复检消费者/源围栏；文档误称单事务 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`: 先检围栏 + SQLite `AFTER INSERT` 确定性 W2 TOCTOU 复检） |
| **`P6-ID10-07`** | **P2** | `[SEC]` | `P5-MEM-10/11`, `P4-08` | `eca/hint_resolver.go` | `ResolveHintLocator` 仅按单定位符工作，多源信封 `[s1, s2]` 在 `s2` 围栏后解析 `loc1` 仍放行且漏写 `consumer -> s2` 边 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`: 新增 `ResolveHintEnvelopeLocator` + 全源校验/登记） |
| **`P6-ID10-08`** | **P1** | `[CORE20]` `[SEC]` | `CE-11`, `P5-MEM-10`, `URC-04`, `DF-6`, `IDEP-P5-2` | `internal/session/purge.go`（共享 Core 未改）, `eca/hint_resolver.go` | Core `copyFilter` 不含 `'cognitive_hint'`，且不含字面源 ID 的 `role='tool'` 解析行经 `PurgeStep`+`VACUUM` 后 100% 明文留盘 | **`CANDIDATE_FIXED_WITH_INTEGRATION_DEP`**（`5ba89c01`: `FormatPurgeSafeToolPayload` 真 SQLite `PurgeStep`+`VACUUM` 0 字节扫描；Core 侧登记 **`IDEP-P5-2`**，生产维持 **`PRODUCTION_BLOCKER_OPEN`**） |
| **`P6-ID10-09`** | **P2** | `[CORE20]` `[SEC]` | `CE-11`, `P5-MEM-13/14`, `IDEP-P5-2` | `eca/hint_resolver.go`, `14-core-2.0-integration.md` | `target_ref="hint_read:..."` 触发 `Store.Projection` 永久 `Isolated="unmapped_source"`；未解析提示恢复不重投影；并行组内插触发 `window.ErrUnpaired`；`Role="user"` 清空推理 `Echo` | **`CANDIDATE_FIXED_WITH_INTEGRATION_DEP`**（`5ba89c01`: `ResolveHintWithTargetRef` 真 SQLite `Store.Projection` 非 `unmapped_source` + `window.Groups` 闭组；Core 4 项登记 **`IDEP-P5-2`**，维持 **`PRODUCTION_BLOCKER_OPEN`**） |
| **`L1-AUD-01`** | **P2** | `[SEC]` `[ALG]` | `P5-MEM-02/03`, `P4-03`, `OPUS-ECA-34`, `URC-05` | `eca/l1_navigator.go` | `SourceReader==nil` 时删行回退构建期缓存 `u.Text`/`pu.Text`；重复 `CallID` 删 `@2` 穿透返兄弟 `@1` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`, fail-closed 零缓存/兄弟回退） |
| **`L1-AUD-02`** | **P2** | `[ALG]` `[CORE20]` | `P5-MEM-02/03`, `OPUS-ECA-34/35/39`, `IDEP-P5-1` | `eca/l1_navigator.go`, `14-core-2.0-integration.md` | `AuthoritativeUnitReader` 缺 `ordinal int` 参数；`SourceReader != nil` 跳过 `callHeadTextBounded` 丢失 `edit_file` `path` / `patches[].path` | **`CANDIDATE_FIXED_WITH_INTEGRATION_DEP`**（`5ba89c01`: 补齐 `ordinal int` + `rankRenderedCallHeadBounded`，同步 `IDEP-P5-1`） |
| **`L1-AUD-03`** | **P3** | `[ALG]` | `P5-MEM-05`, `P4-02` | `eca/l1_navigator.go` | 单窗口居中返回未对齐 `start`（可落入 UTF-8 续字节偏移 1..3 B） | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`5ba89c01`, `utf8.RuneStart` 对齐） |

### 2.3 第三优先级：L3 元认知、DF-3 闭环与 L4 诊断学习（计划 Batch 4）

| Astra ID | 级别 | 六分类 | 关联历史编号 | 精确源码/文档位置 | 核心缺陷摘要 | Phase 7 目标状态与修复批次 |
|---|---|---|---|---|---|---|
| **`P6-AUD-L4-01`** | **P1** | `[ALG]` | `P5-L4-01/02/04`, `F4-1`, `P4-10`, `URC-10` | `eca/l4_learning.go` | `deriveObservedCueFeatures` 120B 词中截断（`[Paul G. Alle`）与 `containsWithTokenBoundary` 冲突，致真实 `CORPUS-F1` 唯一探针 Schema 自匹配 `0/1 = 0%` 失败 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd` + `b26aebcf`: `cutUTF8TokenBoundary`, 真实 `CORPUS-F1` 自匹配 `1/1 = 100%`） |
| **`P6-AUD-L4-02`** | **P2** | `[ALG]` | `P5-L4-01/04` | `eca/l4_learning.go` | `classifyStructure` 裸切片 `ef[:48]` 切碎多字节 UTF-8 rune | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: `cutUTF8Head(ef, 48)`） |
| **`P6-AUD-L3-01`** | **P2** | `[ALG]` | `P5-L3-05`, `F3-5`, `P5-L4-15`, `OPUS-ECA-08` | `eca/l3_metacog.go`, `eca/l4_learning.go` | `isReadOnlyOrNoopShell` 双向漏洞：`LANG=C ls`/`/bin/ls`/`(ls)`/`ps aux`/`dpkg -l`/`pip list` 误清尾部失败（且绕过 `isReadOnlyRepairCommand`）；`env pytest`/多行 `"cd\npytest"`/`find . -delete`/`git branch -D` 误判只读 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: `isReadOnlyShellSegment` 统一 L3/L4） |
| **`P6-AUD-L3-02`** | **P2** | `[ALG]` | `P5-L3-11` | `eca/l3_metacog.go` | `declaresUnresolvedBlocker` 漏切 `, but`/`, however` 复合转折句（吞阻塞甚至误判 `claims_success`）；按 `.` 切分令 `runner.go`/`parser.py` 假阳性复发；漏 `blockers`/`TODO remains` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: `reSentenceSplit` + `reContrastiveSplit` + `FindAllStringIndex`） |
| **`P6-AUD-L3-03`** | **P3** | `[ALG]` `[EXP]` | `P5-L3-02/09/12`, `F3-2` | `eca/l3_metacog.go`, `cmd/eca-exp/main.go`, `cmd/eca-exp12/main.go` | 删除不应导出的 `ArmNEVIProxyGate` 别名；修 `VerificationRecord` 空 `currentFingerprint` 与 `Claim.Stale("")` 不对称及空 `Status` 尾下划线 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd` + `b26aebcf`） |
| **`P6-AUD-L4-03`** | **P2** | `[ALG]` | `P5-L4-06`, `OPUS-ECA-15`, `CE-06` | `eca/l4_learning.go` | `DiagnosticRepairSchema` 未存 `OriginLineageRoots`，同 `LineageRoot` 兄弟会话 `sess_child_a`→`sess_child_b` 及 `-retry2` 后缀可自证晋升 `SchemaValidated` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: `OriginLineageRoots` + `-retry` 剥离） |
| **`P6-AUD-L4-04`** | **P2** | `[ALG]` | `P5-L4-07`, `URC-10` | `eca/loop_min.go` | 空 `TaskFingerprint` 回退裸 `TaskID`，使 `"fix-scipy"` 与 `"fix-scipy@trial2"` 触发假跨任务晋升 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: `canonicalTaskFingerprint`） |
| **`P6-AUD-L4-05`** | **P2** | `[ALG]` `[SEC]` | `P5-L4-03/05/09` | `eca/l4_learning.go` | `Validate()` 未校验 `readProbeTools[s.Probe.Tool]`；`ToExperienceProposal`/`ProjectToExperienceProposal` 未拒 `Rejected`/`NeedsRevision`/`LowUtilityAdvisory` 且不透传高危门标记 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: `ErrIneligibleSchemaState` + `SelectApplicableSchemaForExecution`） |
| **`P6-AUD-L4-06`** | **P3** | `[SEC]` | `P5-L4-08`, `F4-3`, `OPUS-ECA-30` | `eca/l4_learning.go` | `ClassifyRepairRisk` 漏检 `git push <remote> --force`/`-f`/`--force-with-lease`、`git clean -d -f`、`sed -Ei`/`--in-place`、`chmod --recursive`、`find \| xargs rm`、`wget \| sh` | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: 全 23 类破坏性命令高危门控） |
| **`P6-AUD-L4-07`** | **P3** | `[ALG]` | `P5-L4-01/04/10` | `eca/l4_learning.go` | 放宽特征行上限避免第 3 行差异配置交叉误配；修 `VerifiedSuccess==true` 早退跳过第 6 次相对空臂效用检查 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: 特征上限 `2→4` + `applyNullArmLowUtilityAdvisory`） |
| **`P6-AUD-LOOP-01`** | **P2** | `[ALG]` | `P5-LOOP-01/03/06`, `URC-12`, `DF-3` | `eca/loop_min.go` | `BuildPrecedentFromNavAtTime` 在 `sessionEndTime` 为零时未检 `Thread.Status=="running"` 即回退 `UpdatedAt`；将旧无状态 `RunMinimalClosedLoopStep` 明确弃用重命名防误用 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`fec252cd`: `isTerminalSessionStatus` + `DeprecatedStatelessClosedLoopStep`） |
| **`P6-AUD-DEADLOCK-01`** | **P2** | `[CORE20]` | `P5-L4-14`, `OPUS-ECA-21`, `URC-14`, `IDEP-P5-5` | `19-core-defect-cog-experience-step-deadlock.md`, `14-core-2.0-integration.md` | 补录方案 A1 的 5 处隐含卡点（`#C-H1..#C-H5`），向 Core 主线明确推荐方案 A2；Core 生产侧维持 **`OPEN`（`IDEP-P5-5`）** | **`HANDED_TO_CORE_MAINLINE` (`OPEN` in Core)**（Batch 6 已完整补全交接文档 `19` & `14`） |

### 2.4 第四优先级：`EXP-012` 修订与 `EXP-002-R` 执行器加固（计划 Batch 5）

| Astra ID | 级别 | 六分类 | 关联历史编号 | 精确源码/文档位置 | 核心缺陷摘要 | Phase 7 目标状态与修复批次 |
|---|---|---|---|---|---|---|
| **`EXP12-AUD-01`** / **`L2-P6-03`** | **P1** | `[EXP]` | `ORACLE-D`, `P4-04`, `OPUS-ECA-38`, `P6-RC-10` | `cmd/eca-exp12/main.go`, `oracle.go`, `exp12_phase7_test.go` | Part 2 漏填 `snap.Versions` 与 `Pin="v1"` 致 `T-4096`/`T-10000-pure`/`runChain` 全部 `Item` 边死成 `Stale`；缺真实独立 Oracle 与 `E-4096`；`WFSUndecidedCount < 0` 恒假；`OverBound1000` 重复算单图 1,000 次；`OX38K2000ElapsedMs` 误取死链耗时 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`, 产出 `exp012-revised-phase7.json`，原 `exp012-results.json` 只读未改） |
| **`EXP12-AUD-02`** / **`L1-AUD-07`** | **P2** | `[EXP]` | `P5-MEM-09`, `F1-3`, `CE-03`, `URC-06` | `cmd/eca-exp12/main.go` | Part 1 `37/37` 仅测单会话 `mini` 索引且未检 `ExactLocator`；需扩至 258 会话全库 `ExactLocator` 召回（`SearchDamped` vs raw BM25）+ 单会话精确对账 + 精准命名 `ox20` 字段 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`: 258 会话 `161/362` vs `129/362` + `362/362` 拒绝零泄漏） |
| **`EXP12-AUD-03`** | **P2** | `[EXP]` | `P5-L3-08`, `F3-1`, `CE-10` | `cmd/eca-exp12/main.go` | Part 3 显式报告配对保留题数（`13/9/6`）、被弃单边题（含 `pytorch-model-cli`）、`synthetic-task` 构成及两阶段分层聚类 Bootstrap CI | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`） |
| **`EXP12-AUD-04`** / **`L1-AUD-08`** | **P3** | `[EXP]` | `P5-L3-09`, `F3-2`, `P5-MEM-08` | `cmd/eca-exp12/main.go`, `05-memory-architecture.md` | 动态扫描 `s.Beliefs.Claims` / `s.Beliefs.Verification` / `s.DBRows["eval_results"]` 替换字面 `= 0`；统一 `70/70`（`len(u.Text)>512`）与 `79/79`（`len(Arguments)>512`）说明 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`） |
| **`EXP12-AUD-05`** | **P2** | `[EXP]` | `P5-L4-02`, `OPUS-ECA-22` | `cmd/eca-exp12/main.go` | 将 Part 5 10 组手工夹具明确标注为 `synthetic`，并新增对真实 `CORPUS-F1` 提取出的唯一带探针 Schema 执行真实 `EvaluateDisambiguatingProbe` 自匹配检验 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`: 标注 `HAND_CODED_SYNTHETIC` + 真实 F1 自匹配 `1/1 = 100%`） |
| **`P6-EXP002R-05`** | **P2** | `[EXP]` `[SEC]` | `ADM-05`, `P5-LOOP-09`, `CE-12`, `DF-8` | `cmd/exp002r-runner/main.go`, `runner_phase7_test.go` | `isRecovery` 分支强制单次恢复尝试 `<= 15` 步硬上限（持久化跨重启），且 `RecoveryReserveRequests == 0` 时严格返回 `429` 拦截恢复请求 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`, 产出字节可复现 `offline-dry-run-phase7.json`，原 `phase6` 未改） |
| **`P6-EXP002R-04`** | **P3** | `[EXP]` | `ADM-10` | `cmd/exp002r-runner/main.go`, `runner_phase7_test.go` | 校验 `X-Exp-Tag` 名义步数 `parsed.Step <= capSteps`（越界如 `s99` 返回 `400`） | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`） |
| **`P6-EXP002R-06`** | **P3** | `[SEC]` | `ADM-13`, `P5-LOOP-12` | `cmd/exp002r-runner/main.go`, `runner_phase7_test.go` | 数值解析端口拦截 `:018080` 前导零变形，并在 `Transport.DialContext` 校验实际连接远端 `TCPAddr` IP/端口非 `18080` 且为回环 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf`） |
| **`P6-EXP002R-01/02/03`** | **P3** | `[EXP]` | `ADM-01/03/07`, `P5-LOOP-07/08/09` | `EXP-002-R`, `15-implementation-roadmap.md`, `decisions/README.md` | 修正 `d=36` 表精确舍入（`60.9% / 83.3% / 95.8% / 99.5%`）、明确 `FALSIFY (b)` Clopper-Pearson 上界 `< 0.55`（即 $p_{\text{win}}-0.50 < +0.05$）、为历史段落加废止标记 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（`b26aebcf` + Batch 6） |
| **`P6-CORE20-01`** | **P3** | `[CORE20]` | `URC-20`, `P5-ARCH-03` | `14-core-2.0-integration.md` §10 | 在 Phase 7 复算全部 3 个 Core 2.0 目标分支（`feat/core-host-contract-v1`、`feat/core-2.0-final-completion`、`fix/core-p2-joint-remediation-20261202`）精确 `merge-tree` 哈希并如实记录 | **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**（Batch 6 + 冻结交接复验） |

### 2.5 已接受的研究限制与永久不可核验项（`[LIMIT]` / `UNVERIFIABLE` — 严禁伪装关闭）

| 原始编号 | 分类 | 精确边界说明 |
|---|---|---|
| `CE-01` / `URC-17` | `UNVERIFIABLE` | 2026-12-02 历史 7 组 DB 事发前原始字节不可恢复；永久保持 `UNVERIFIABLE`，不回写正式 TB2。 |
| `CE-02` / `URC-18` | `[LIMIT]` | `CORPUS-F1` 仅作回顾诊断基准，不可当作前瞻盲测集。 |
| `CE-04` / `F1-4` / `URC-15` | `[LIMIT]` | `FalseHit` 仅为词法成本代理，不充当语义无答案金标。 |
| `CE-14` / `URC-16` | `[LIMIT]` | 禁用未绑定权重的历史向量缓存主路径。 |
| `F1-8` / `URC-21` | `[LIMIT]` | `GitBlobSHA1` 仅作 `--no-filters` raw SHA-1 离线回退，不替代生产 `FileBlobs`。 |
| `OPUS-ECA-31` | `[LIMIT]` | 对称偶环双稳态公共交集为空，判 `LogicConflicted` 属可靠三值语义固有性质。 |
| `F3-6` | `[LIMIT]` | 离线末端正则提醒 Youden $J=0$，永久保持软提醒 `BlocksCompletion=false`。 |
| `L1-AUD-04/05/06` | `[LIMIT]` | 64 KiB 建索引截断上界、Rank-0 极端 40 嵌套路径权衡、`SearchDamped` 无词距项在纯常见词 `burstTF<=5` 下的退化边界（写入 `05` 文档）。 |
| `ADM-06` / `ADM-13` | `[LIMIT]` / 在线 G2 | `exp002r-runner` 仅为离线预检与回环准入代理（非多轮在线 Agent 分叉执行器），且本地请求硬限 $\neq$ 供应商实际 USD 账单硬限；`EXP-002-R` 维持 `NOT_READY`。 |
| `CE-11` / `URC-04` / `P6-ID10-08/09` / `IDEP-P5-2` | `[CORE20]` (`PRODUCTION_BLOCKER_OPEN`) | Core `protocol`/`internal/session`/`internal/agent`/`runtime` 未接入 `OriginCognitiveHint`、`purge.go` `copyFilter`、行级 `edgeRows` 恢复与 `transcript.go` `Echo` 豁免；研究层不得越界修改共享 Core。 |
| `OPUS-ECA-21` / `URC-14` / `P6-AUD-DEADLOCK-01` / `IDEP-P5-5` | `[CORE20]` (`OPEN`) | Core `MaxExperienceSteps=16` vs `8` 死锁及 `#C-H1..#C-H5` 在共享 Core 中未改，独立交由 Core 主线按方案 A2 推进。 |

---

## 3. 分批原子提交推进追踪表（Phase 7）

| 批次 | 目标模块 | 覆盖 Finding ID | Commit SHA | RED→GREEN 状态 |
|---|---|---|---|---|
| **Batch 1** | 统一修复台账（本文档） | 全局 44 项新 ID + 226 项映射 | `b49723de` | 文档建立 |
| **Batch 2** | L2 认识状态、Core 桥接、性能重写与独立 Oracle | `L2-P6-01/02/04/05/06/07/08/09/10` | `059c399a` | **`RED→GREEN PASS`**（`l2_phase7_test.go`, `-race` 全绿） |
| **Batch 3** | ID-10 隐私通道、L1 权威读、`NavIndex` 传递围栏与 TOCTOU | `P6-ID10-01..09`, `L1-AUD-01..03` | `5ba89c01` | **`RED→GREEN PASS`**（`id10_l1_phase7_test.go`, `-race` 全绿） |
| **Batch 4** | L3 Shell/阻塞/NEVI、DF-3 时间守卫、L4 截断/血缘/高危门 | `P6-AUD-L3-01..03`, `P6-AUD-L4-01..07`, `P6-AUD-LOOP-01` | `fec252cd` | **`RED→GREEN PASS`**（`l3_l4_phase7_test.go`, `-race` 全绿） |
| **Batch 5** | `EXP-012` 修订重跑与 `EXP-002-R` 执行器加固 | `EXP12-AUD-01..05`, `L2-P6-03`, `L1-AUD-07/08`, `P6-EXP002R-01..06` | `b26aebcf` | **`RED→GREEN PASS`**（`runner_phase7_test.go` + `exp12_phase7_test.go`, `-race` 全绿） |
| **Batch 6** | Core 2.0 集成文档收敛、`19` A2 补全、全量门禁与 Phase 7 冻结交接 | `P6-AUD-DEADLOCK-01`, `P6-CORE20-01`, `P6-EXP002R-03`, 交接 `24` | *(Batch 6 冻结提交)* | **全量 11 包 `-race` + `go vet` + `gofmt` + 不可变性门禁** |
