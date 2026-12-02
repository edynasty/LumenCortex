# EXP-011：Phase 5 ECA 设计收敛、独立 Oracle 差分与科学有效性修订验证

- **执行日期**：2026-12-02（Phase 5 收敛验证，**0 付费模型调用**）
- **历史快照保护**：Phase 4 冻结工件 [`EXP-010/results/exp010-results.json`](EXP-010/results/exp010-results.json) 原样保留、零修改（`LD-24`）；全部 Phase 5 修订重测归档于独立新编号 **`EXP-011`**。
- **原始聚合结果**：[`EXP-011/results/exp011-results.json`](EXP-011/results/exp011-results.json)（SHA-256: `20ba8ea238d0500833ce0107197d30611eab440a989b230afb712c3d7fbdc48e`，耗时 `18.07 s`）
- **输入语料清单**：`CORPUS-F1` 只读冻结副本（`MANIFEST.sha256` = `1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c`，`?mode=ro&immutable=1`）
- **证据级别声明**：**仅覆盖 L1 算法/并发/MVCC 不变量验证、L2 回顾性语料分层审计与数学反例验证**；**严禁解读为在线模型因果收益或生产就绪证明**；`EXP-002-R` 维持 `NOT_READY`，生产集成维持 `BLOCKED`。

---

## 1. 一键离线复现命令（零付费、零写入语料）

```bash
go run ./internal/cogevo/cmd/eca-exp11 \
  -f1 /Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202 \
  -out docs/cognitive-evolution/experiments/EXP-011/results/exp011-results.json
```

---

## 2. 对冻结 `EXP-010` 的勘误与方法学修订对照表

| 编号 | `EXP-010`（Phase 4 冻结快照）缺陷 | `EXP-011`（Phase 5 修订）纠正 | 对应审查编号 |
|---|---|---|---|
| **E-1** | 报告 `362/403 (89.8%)` 并将缺失 41 例归因为多片段分散；未披露完整母体（`11,376`）与端到端检索漏斗 | 公布完整母体 `11,376 → 659 (>4KiB) → 521 (>5KiB) → 403`（`287 result / 96 call / 20 assistant`），证实 41 例为 `#h:` 虚拟十六进制别名；吸收 `StreamSpans` 后局部达 `403/403 (100%)`，并如实公布单词全库七阶段 Top-8 `158/362 (43.6%)` | `OPUS-ECA-33`、Astra `P4-01/02`、Owner §7 |
| **E-2** | L2 未测试多键依赖冲突的稳定语义与跨键并发快照一致性；`EvalNaiveDNFWithoutPrivacy` 曾调用主求值器 | 独立暴力 $2^{|K_0|}$ Stable Conflict Oracle 差分验证 `4,096` 穷举图 + `10,000` 随机稠密图 + **Graph 33** + `OPUS-ECA-38 K=2000`（1 轮）；400 次并发翻转 + 真实临时 Core SQLite WAL `RevokeSession` MVCC 验证；重写独立基线 `EvalNaiveDNFWithoutPrivacy` | `OPUS-ECA-04/05/06/29/38`、Astra `P4-04/05/06` |
| **E-3** | 将全量 `93/93` 的 `meanIterEditCycles (6.15 vs 6.25)` 与 `completed (35/66)` 计数拼在同一表格；允许 `echo pytest` 触发假验证；将两档 IDF 阈值称为 `nevi_proxy_gate` 并用病因抑制推送 | 严格拆分四群体（`all_rewarded`、`completed_status`、`model_claims_success`、`host_verified=0`）并附 14 任务聚类 Bootstrap 95% CI；阻断 `echo pytest` 并接入 Core `ClaimCoverage` (`DF-5`)；更名 `specificity_threshold_gate` 且病因仅作分层不做抑制 (`DF-4`) | `OPUS-ECA-07/08/09/24/26`、Astra `P4-07`、Owner §8 |
| **E-4** | 脱离总成本单独放大 `3,911×` 边际差额倍数；不变量测试未区分 append-only 与 TTL 且测试侧预过滤 `OriginCognitiveHint` | 同时输出等条件无扰动（280B）与含 `ReceiptNotes` 扰动（600B）的**总输入 USD 及比值**、`AllSegmentMismatches`；无预过滤直测真实 `sessionlog.Extract`；区分 `RecoveryAndCompactionTraceable` 确立 `immutable_typed_side_notice` 为 `DF-6` 默认；显式输出 `EngineID10Wired: false` | `OPUS-ECA-10/11/16`、Astra `P4-08/09`、`CE-11`、Owner §9 |
| **E-5** | 混淆路径槽替换与跨任务迁移；误标 Schema B 均匀混合真实提升为 `+0.25`；未区分期望伪遗憾与样本噪声；未揭示 `Beta-UCB` 失效模式 | 显式九阶段归因台账；新增真实多因同症/过期教训探针消歧反例（`20/20`）、`DF-3` 四边闭环与 `DF-7` $\ge 2$ 任务晋升；修正 `SchemaBTrueCausalLift=+0.15` 与非负 `ExpectedPseudoRegret=0.0256`；实证 `Beta-UCB` 固定 $z$ 饥饿/非平稳滞后/选择性采纳混淆三大失效模式 | `OPUS-ECA-14/15/17/18/22/27/30/36`、Astra `P4-10/11/12/13`、Owner §10 |

---

## 3. 五部分实测汇总

### 3.1 Part 1 — L1 七阶段导航与长日志审计（`DF-1`）
- **母体与拆解**：`11,376` 全量单元 → `659 (>4 KiB)` → `521 (>5 KiB)` → `403` 预选尾词单元（`287 result / 96 call / 20 assistant`），精确分解为 **`362` 字面词 + `41` `#h:` 虚拟十六进制别名**；
- **局部视窗保留率**：Head 4 KiB `0.0%` vs Centered 4 KiB **`100.0%` (`362/362` 字面 + `41/41` `#h:` = `403/403`)**；`byteAccountingExactPass = true`、`partnerHeadValidUtf8Pass = true`；
- **七阶段全库端到端（362 字面单 token）**：`158/362 (43.6%)` 进入全库 Top-8；在这 `158` 条命中中，`158/158 (100%)` 通过实时授权、`158/158 (100%)` 视窗包含目标词、`158/158 (100%)` `ExactLocator` 精确匹配；
- **难负例拒检（`CE-04`）**：零交集查询 `0/5` 命中；部分交集查询 `CovAll >= 0.80` `0/5` 命中；
- **`OPUS-ECA-20` 长日志段落排序**：50 例 40 KiB 长日志对抗 10 短干扰项 Top-1 **`50/50 (100%)`**；
- **`OPUS-ECA-39/40` 长调用参数头**：`1,416` 个 `>512 B` 真实调用中 `76` 个含 `timeout_sec`/`mode`/`cwd`，其中 **`70/76 (92.1%)`** 完整保留在 512 B 伙伴头内；
- **并发单调与权威读（`P4-03`）**：`casMonotoneAndLiveSourcePass = true`、`gitBlobSha1RawParityPass = true`。

### 3.2 Part 2 — L2 P0 快照一致性与 `DF-2` 独立 Stable Oracle 差分测试
- **四算法 10 维度矩阵**：`eca_df2_well_founded_dnf_with_privacy` 在全部 10 个维度（含 `ObsLocatorPrivacy` 与 `LogicalWithdrawn`）均达 **`1.00`** 且 `combinatorialBoundGuardPass = true`；
- **穷举 2-key 冲突图**：`4,096` 张图，`0` 处不安全误放行（`160` 零模型奇环、`16` 多稳定模型）；
- **随机稠密冲突图**：`10,000` 张图，`0` 处不安全误放行、`0` 处顺序依赖差异（`2,292` 零模型奇环、`7,659` 唯一模型、`49` 多模型）；
- **Graph 33**：`graph33UniqueStableMatchPass = true`（反证非形式化“最小闭集”启发式并证实与唯一稳定模型一致）；
- **`OPUS-ECA-38 K=2000` 冗余链**：**`1` 轮**收束（`47,992` 次求值操作，耗时 `104.2 ms`）；
- **P0 快照与真实 SQLite WAL MVCC**：`400` 次并发翻转 `0` 撕裂读；真实临时 Core `session.Store` 执行 `RevokeSession` 后 `RealSQLiteMVCCStaleCaughtPass = true`、`RealSQLitePostRevokeWithheldPass = true`。

### 3.3 Part 3 — L3 四群体分层审计、`DF-4` 病因非抑制与 `DF-5` Core 接地
- **四群体 `IterativeEditCycles`（14 任务聚类 Bootstrap 95% CI）**：
  - `all_rewarded` (`93` R0 / `93` R1): `6.53` vs `6.59`，差值 `-0.06`，95% CI **`[-3.89, +3.62]`**；
  - `completed_status` (`35` R0 / `66` R1): `10.46` vs `4.83`，差值 `+5.62`，95% CI **`[+0.62, +10.25]`**；
  - `model_claims_success` (`25` R0 / `54` R1): `11.32` vs `5.76`，差值 `+5.56`，95% CI **`[-0.81, +12.28]`**；
  - `host_verified` (`0` / `258`)：TB2 Harbor 不写入 Core `ClaimCoverage`/`VerificationRecord`。
- **DF-4 六臂矩阵（病因仅分层）**：`first_fail_push = 155`、`repeat_fail_push = 101`、`specificity_threshold_gate = 139`；若退回旧病因抑制将分别丢失 `121 / 85 / 106` 次推送；
- **DF-5 与不变量**：`echoPytestFalseVerifyBlockedPass = true`、`df5CoreClaimCoveragePass = true`、`hardBlocksInjected = 0`。

### 3.4 Part 4 — `DF-6` 类型化通道区分与双重缓存经济学
- **通道区分**：仅 `immutable_typed_side_notice` 通过全部 `AllDF6InvariantsPass`（`RecoveryAndCompactionTraceable = true` 且 `PrefixCachePreserved = true`）；所有 4 通道均如实输出 **`EngineID10Wired: false`**（`CE-11` 保持 `PRODUCTION_BLOCKER_OPEN`）；`emptyLineageRejectedPass = true`、`nativeSessionlogExtractExclusionPass = true`；
- **等条件无扰动（280B）**：`immutable_typed_side_notice` 总输入成本在 40 轮为 `1.0071×`（`$0.036154`）、200 轮为 `1.0019×`（`$0.558972`），与 `uncached_tail_typed_hint`（`1.0040×` / `1.0003×`，6 次全段失配）相差 `< 0.16%`；
- **含旧 `ReceiptNotes` 扰动（`legacy` 600B）**：40 轮总输入成本 `1.7433×`（5 次缓存失效），200 轮总输入成本 `2.0093×`（24 次缓存失效）。

### 3.5 Part 5 — L4 九阶段归因、消歧反例、`DF-3` 四边闭环与 `Beta-UCB` 失效模式
- **消歧与反例**：20 场景 Cause A 探针匹配 `100%`、同症异因 Cause B 安全弃权 `100%`、反例后过期教训 `AvoidWhen` 拦截 `100%`；`unrelatedEditOx14RejectedPass`、`reverseBatchP410RejectedPass`、`destructiveRiskOx30Pass`、`unattemptedNoAlphaP411Pass`、`oversizedProposalErrP412Pass`、`df3Minimal4EdgeLoopPass`、`df7TwoTaskPromotionPass` **全部 `true`**；
- **混淆反例与 `Beta-UCB` 不冻结证据**：5/5 种子观察选中有害 A、anytime UCB 选中有益 B（精确混合提升 `+0.15`，`expectedPseudoRegret = 0.0256 >= 0`）；50 种子失效测试实证固定 $z=1.5$ 饥饿锁死 `2/50`（anytime UCB `50/50`）、非平稳漂移后半段仍拉取退化臂 `43.0%`（期望遗憾 `0.1075`）、零因果提升安慰剂在选择性采纳下产生 **`+0.4525`** 虚假朴素提升。
