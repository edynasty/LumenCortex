# 28 — EXP-002-R Stage 1 双审统一准入修复台账（Admission Remediation Ledger）

- **实施分支**：`fix/exp002r-stage1-admission`（隔离工作树 `wt/exp002r-stage1-admission-fixes`）
- **冻结输入基线**：`research/eca-exp002r-readiness` @ `454253f663f0865b85023300c163af6533eb00ca`（Tree `54104590654971719b32080f2604de05dcd4d9a6`；代码/语料 `010c5320968d0f3c2fe593a6acd6fd17a926c806`）
- **独立审核输入（100% 只读未改）**：
  - **Astra 6.1**（7 份工程准入报告 + 独立故障探针）：`wt/exp002r-astra-admission-454253f6/docs/reviews/cognitive-evolution/exp002r-stage1-astra/`（`S1-F01..S1-F07`）
  - **Gemini Carbon**（5 份科学准入报告 + Finding Ledger）：`wt/cognitive-eca-exp002r-audit-454253f6/docs/reviews/cognitive-evolution/exp002r-scientific-admission-review/`（`EXP002R-ADM-01..04`、`EXP002R-STAT-01..03`、`EXP002R-CORPUS-01`）

> [!CAUTION]
> **状态纪律（绝不自我关闭、绝不扩大 Stage 2 范围）**
> - 本台账所有修复项在本分支最高标注 **`CANDIDATE_FIXED_PENDING_TARGETED_AUDIT`**，须由 Astra 与 Carbon 定向复验后关闭；
> - 保持 `AllowPaidNetwork = false`、`EXP-002-R = NOT_READY`、`ID-10 = PRODUCTION_BLOCKER_OPEN`、`COG-EXPERIENCE-STEP-DEADLOCK = OPEN`、生产集成 = `BLOCKED`；
> - 冻结的 20 题任务仓（`stage1-corpus/MANIFEST.sha256` = `c04d3e2f…`）、历史 `EXP-010/011/012`、`offline-dry-run*.json`、`stage1-mock-e2e-drill.json` 与正式 TB2 100% 保持只读不变。

---

## 1. 双审原始 Finding 全量去重与批次映射

| 原始 Finding ID | 来源 | 级别 | 准入归属 | 根因摘要 | 目标修复批次 | 复验前目标状态 |
|---|---|---|---|---|---|---|
| **`S1-F01`** | Astra | **P1** | Stage 1 阻塞 | 模型正常结束 `fork=false` 时仍启动 3 臂发 4 次请求；无先例匹配任务仍进入配对分母 $N$。 | **Batch A** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`S1-F07`** | Astra | **P2** | Stage 1 阻塞 | `ForkSnapshot` 未拒绝符号/硬链接，未将预算/工具/任务/分配全部绑定进 `PreForkFullSnapshotHash`，`FinalGitHead` 取自起点而非运行后实测；40 个快照哈希跨次漂移。 | **Batch A + Batch F** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`EXP002R-ADM-01` / `S1-F03`** | Carbon & Astra | **P1** | Stage 1 阻塞 | `ObservableMessage` 缺 `assistant.tool_calls`；`ProviderChatRequest.Tools` 发送 `[]string` 而非 OpenAI Function JSON Schema；未解析标准 `choices[0].message` 与响应 `model` 校验，不可解析回包被误当正常完成。 | **Batch A + Batch B** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`EXP002R-ADM-02`** | Carbon | **P1** | Stage 1 阻塞 | `OriginCognitiveHint` 渲染 `read_via=read_thread` 与实际工具 `read_precedent` 冲突；`diagnostic_class=` 填入 `spec.TaskID` 而非真实可观察异常类。 | **Batch B** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`EXP002R-ADM-03`** | Carbon | **P1** | Stage 1 阻塞 | `findMatchingPrecedent` 含 `\|\| lpErr == lowerExp` 偷看真值字段；`lastErrClass = spec.ExpectedErrorClass`；任意非零 `bash`（含 `grep`/`diff` 等只读命令）误触发分叉。 | **Batch B** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`EXP002R-ADM-04`** | Carbon | **P2** | Stage 1 建议/必改 | 分叉目录名 `arm_<name>` 通过报错栈向模型暴露分组身份，并致临时路径污染哈希。 | **Batch B + Batch F** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`S1-F04`** | Astra | **P1** | **最高优先级安全阻塞** | 并发 1,000 Token 上限结算 1,200、单分支 100 结算 120（缺请求前保守预留）；缺失/非法/截断 usage 按零入账；超时/流式中断后继续放行；结算 `fsync` 失败仍返 200；`Stop()` 重启丢失；分类份额与调低上限未强制；删/篡改状态缺少一致性校验。 | **Batch C** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`S1-F05`** | Astra | **P1** | Stage 1 阻塞 | 20/20 Verifier 超时被误判为普通模型失败（`passed=false, err=nil`）；后代进程可活过返回并拖延管道关闭。 | **Batch D** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`EXP002R-STAT-03`** | Carbon | **P1** | Stage 1 阻塞 | 单臂自身 900s 超时被标 `InfraIncomplete=true` 脱离符号检验分母，违反 ITT。 | **Batch D** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`S1-F02`** | Astra | **P1** | Stage 1 阻塞 | 独立目录 + 应用层字符串过滤不构成 OS 沙箱；未强制阻止跨臂/Verifier/参考补丁/宿主文件读取与绕过代理直连外网。 | **Batch E** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`S1-F06`** | Astra | **P1** | Stage 1 G4 阻塞 | G4 申请书缺少明确可执行美元费用硬上限与计算依据、完整 wire 协议/无 fallback/计费归属契约、不确定账务持久停机及原臂恢复绑定。 | **Batch C + Batch G** | `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT` |
| **`EXP002R-STAT-01`** | Carbon | **P2** | Stage 2 阻塞（暂不扩建） | 无序 Holm-Bonferroni 在 $N=120$ 时压低主终点阈值至 `0.025`（功效 `76.07%`）；Stage 2 须改为固定顺序层级门控。 | 登记延期（Owner §11） | `DEFERRED_STAGE2` |
| **`EXP002R-STAT-02`** | Carbon | **P2** | Stage 2 阻塞（暂不扩建） | Stage 2 需独立校准生态先例分布与 L1/L2 门控，防止非适用先例稀释功效。 | 登记延期（Owner §11） | `DEFERRED_STAGE2` |
| **`EXP002R-CORPUS-01`** | Carbon | **P2** | Stage 1 已接受限制 / Stage 2 阻塞 | Stage 1 20 题微缩单文件仅作工程可行性验证（`StatisticalClaimAllowed=false`），严禁沿用至 Stage 2。 | 登记延期（Owner §11） | `ACCEPTED_STAGE1_DEFERRED_STAGE2` |
| **`P7-L2-01` 空 Status 注记** | Astra Batch 2 复核 | **P3** | 非 Stage 1 阻塞 | `ExtendCoreAssessment` 空 `Status==""` 与 Core `Stale` 差异；Stage 1 不调用 `ExtendCoreAssessment`，登记保留。 | 登记保留 | `NON_BLOCKER_DOCUMENTED` |

---

## 2. 逐批原子提交与 RED→GREEN 追踪（全部已实测验证并回填）

| 批次 | 目标范围 | Commit SHA | 核心 RED→GREEN 验证证据（全部 `-race -count=1` PASS） |
|---|---|---|---|
| **Batch 0** | 统一准入修复台账（本文档） | `57ca15ae` | 完整映射 Astra `S1-F01..S1-F07` + Carbon `EXP002R-ADM-01..04`, `STAT-01..03`, `CORPUS-01` |
| **Batch A** | 分叉执行器 `fork=false` 零分支请求 + 完整可观察快照（含 `assistant.tool_calls`、拒绝链接、全输入绑定、实测 `FinalGitHead`） | `d50bc079` | RED 复现旧版 `fork=false` 发 4 请求且接受符号链接；GREEN `TestBatchA_S1F01_*`、`TestBatchA_S1F07_*` 严格 `0` 分支请求与全输入绑定 |
| **Batch B** | 标准 OpenAI Chat Completions 协议适配 + `read_via=read_precedent` + 真实异常 `diagnostic_class` + 删除 `lpErr==lowerExp` + 排除只读命令误触发 + 盲法槽位目录 `/workspace` + 等字节/Token 双报 | `5cf39496` | `TestBatchB_OpenAIChatCompletionsStrictProtocol` + `TestBatchB_ADM02_ADM03_ADM04_InterventionSemantics` 全过；20 题纯可观察触发 `17` 合格分叉 / `3` 干净弃权 |
| **Batch C** | 请求前原子 Token/费用/份额保守预留 + 未知 Usage/超时/中断/fsync 失败持久停机 + 崩溃重启恢复 + 校验和与 5 层账务分离 | `bbd9c5ed` | `TestBatchC_S1F04_ConcurrentTokenAndCostReservation`（彻底消除 `1000->1200` 并发超支）、`TestBatchC_S1F04_UnknownUsageTimeoutFinalizeAndRestartPersistStop`、`TestBatchC_S1F04_StageSharesLoweredCapsAndCrashRecovery`、`TestBudgetGates_All14OwnerSection8Invariants` 全过 |
| **Batch D** | Verifier 独立进程组超时回收 + 7 类结果分类 + `EXP002R-STAT-03` ITT 冻结 + 20 题全矩阵（含超时/后代清理） | `d22464ad` | `TestBatchD_S1F05_VerifierTimeoutProcessTreeCleanupAndNoPostTimeoutWrites`（0 存活孙进程、0 超时后写入）、`TestBatchD_STAT03_AgentArmTimeoutCountsAsITTFailureNotInfraDrop`、`TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix`（20/20 全矩阵）全过 |
| **Batch E** | macOS `sandbox-exec` 内核级默认拒绝沙箱（Agent 臂与 Verifier 双隔离域 + 禁外网 + 禁读 Verifier/参考补丁/兄弟臂/宿主敏感文件） | `baa26479` | `TestBatchE_S1F02_OSKernelSandboxBlocksAllEscapeAndNetworkVectors`（全部混淆路径读取/列表/写越权与回环直连 TCP 均被内核 `EPERM` 拒绝，0 连接，且 20 题真实 Verifier/`python3`/`git` 全通） |
| **Batch F** | 原始/规范化逻辑快照身份分离 + 冻结非确定性字段边界 + `/workspace` 脱敏因果一致性 | `6361dbcf` | `TestBatchF_S1F07_CanonicalLogicalSnapshotReproducibility`（跨独立临时目录双次全量运行 `0` 逻辑快照哈希与计量漂移） |
| **Batch G1** | 14 项故障场景完整矩阵测试 + 新修订 20 题 Mock E2E 工件（保留旧冻结件） | `ed98e95c`（Tree `55d323d5`） | `TestBatchG_All14OwnerSection10FaultScenarios`（14/14 PASS）+ `stage1-mock-e2e-drill-remediated.json`（SHA-256 `41b88575…`，双次独立重跑 20 题 `0` 逻辑漂移） |
| **Batch G2** | 修订 G4 Owner 授权申请 + 台账回填 + 双独立定向复验交接包（`29`）+ 索引更新 | *(本提交)* | 仅文档收口，相对 `ed98e95c` 零代码与零语料改动 |
