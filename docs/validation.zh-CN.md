# 验证与测试证据

本文说明如何区分代码实现、机制测试和实际运行证据。

## Slice A 验证（0051、Host 1.21）

`TestV51MinimalMigrationAndLegacyDigest` 验证迁移往返、拒绝降级和 V1 摘要。`TestSealCandidateCrashAfterRefBeforeTicket` 中断真实 Git 与 SQLite 结算，覆盖引用前后两处断点、冲突、撤权、计量和重投。`TestVerificationBudgetSurvivesRestart` 覆盖闭合、失主预扣和过期。`TestVerificationBudgetWorkerClock` 与 `TestVerifyCandidatePreflightArtifact` 区分阶段时限和基线行为。`TestDispatchCandidateNative` 与 `TestV2UnknownBaselineCannotComplete` 覆盖批准前判定、过期判据、显式放行及纯 Guard 工单。`TestVerifyCandidateHostIsolation` 与 `TestVerifyCandidateExitCodes` 区分系统隔离和业务失败。这些确定性断点不是穷尽进程强杀矩阵，也不代表计划中的 Slices C–E 已通过验证。

## Slice B 验证（0052、Host 1.22）

`TestV52PublicationRoundTrip`、`TestV52DeliveryGuards`、`TestV52ApplyDowngradeGuard` 覆盖迁移、损坏和未决义务。`TestDispatchCandidateNative/delivery` 覆盖人工等待、全局确认丢失、原提交 CAS、脏检出、换基重验，以及发出后撤权时历史可信与证据不明两种情况。`TestPublicationInheritedLockFencesOrphanGit`、`TestPublicationRetentionAndExplicitPush` 覆盖迟到写入和本地引用。`TestApplyCheckoutRefLockAndBranchRace`、`TestApplyRestartAfterGitBeforeSettlement`、`TestApplyResolutionRetiredFullExactIdentity` 检查半应用、恢复不重放及满容量核销。

## Slice E 验证（0055、Host 1.25）

执行 `TestV55RosterRoundTrip`、`TestV55SeatRace`、`TestSeatDispatchPauseAndPublication`、`TestBlindReviewVisibility`、`TestWorkerFactRootCapacityAndCoalescing`、`TestVisionAttachmentClosure`、`TestVisionFallbackGroup` 与 `TestRosterSDKGrants`。冷启动容量边界保留两个前台工作区名额。

## Slice D 验证（0054、Host 1.24）

`TestV54BatchRoundTrip` 验证 0053 数据无损往返及有损降级拒绝。`TestDispatchBatchAtomicHandoff`、`TestDispatchBatchFairRecoveryAndCancel`、`TestDispatchBatchPublicationContention`、`TestDispatchBatchWakeAndSiblingRevoke` 覆盖准入、过期、取消、发布争用、迟到重复与计费。`TestDispatchBatchContinuousNoticePrefix` 证明投递不等于消费。`TestDispatchCandidateNative/batch` 恢复丢失的外层回执。`TestDispatchBatchSDKAuthority`、`TestDispatchBatchBridge` 检查权限与版本协商。

## Slice C 验证（0053、Host 1.23）

`TestV53LosslessRollback`、`TestV53DownBounds`、`TestV53SchemaGuards`、`TestV53FrozenUsage` 区分可逆迁移与有新增义务时的拒绝降级。`TestAvailableBudgetHandoffUTC`、`TestDelegationReceiptCrossProduct`、`TestDispatchAccountingLateNegative`、`TestBudgetUpdateWatchPreservesApproval` 验证账本。`TestDispatchCandidateNative/delivery_envelope` 注入全局回执丢失、从零订单派生并在最后一次请求后发布。`TestDispatchTargetCancellationFence`、`TestDispatchHoldZeroStartAtomic`、`TestContractDriftParentCASAndStop`、`TestDelegationSDKMinimumAuthority` 分别覆盖隔离、事务恢复、父级重派与逐项撤权。

## 验证层次

1. **Build**：代码能否编译。
2. **Vet / 静态检查**：是否发现常见代码问题。
3. **Unit Test**：指定函数和状态变化是否符合预期。
4. **Integration Test**：多个组件组合后是否按预期工作。
5. **Race Test**：并发访问是否出现数据竞争。
6. **Runtime Test**：在指定操作系统、架构和环境中实际运行。
7. **Independent Review**：未参与实现的人检查源码、反例和证据。

这些层次不能互相替代。交叉编译不能证明原生运行；测试通过不能证明未覆盖的行为；实施方自测不能冒充独立复审。

## 报告必须包含

- 准确 Commit 和源码哈希；
- OS、架构和工具链版本；
- 完整执行命令；
- 开始/结束时间和退出码；
- PASS、FAIL、SKIP 分开统计；
- 原始日志；
- 失败原因和修复提交；
- 哪些历史结果因源码完全一致而复用。

## 证据边界

SKIP 不计入 PASS。被中断的命令不算通过。环境失败与产品失败必须分开。真实模型收益、经验迁移和长期认知演化不能仅凭单元测试得出结论。
