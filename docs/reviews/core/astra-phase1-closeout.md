# Phase 1 封板复核：上下文、命令输出与运行时证据

**原始落点 `a73f3d60`：NO-GO。** `17338b40..a73f3d60` 的 4 个提交、71 个变更文件中，四组行为均找到了可执行反例。下列修复后，定向复核未留 P0–P2。最终放行以同一提交上的独立复核、Core 全量、受影响包 race、Host 与 Desktop 门禁回执为准。

## 裁决依据

以 Phase 0 的[封板记录](astra-phase0-closeout.md)、架构图及 Astra / Opus / Carbon 裁决为基线，按 ADR-0019、ADR-0024、[上下文证据](../../reference/context-evidence.zh-CN.md)及 Agent Hub 的公开语义核对实际调用链。复核对象为 `7ed19383`、`46822e73`、`02778aba`、`a73f3d60`，修复均为追加提交。没有改变完成门的授信规则，也没有将诊断图加入模型请求。

## 反例与修复

下表给出失败时的可观察行为和修复后的判据。测试入口均为 Go 顶层测试，表中省略 `Test` 前缀。

|严重度|反例|修复与回归入口|
|---|---|---|
|P1|重试预算把已发前缀的 Echo 或回退 State 算给无 Hold 的候选。两次提前裁剪分别从 seq 3 跳到 5、从 8 跳到 9；反向又会给出过大预算。|`22abd16ad4`：按重试实际可能保留的前缀计价。三个样例的预算从 4248、3799、4505 分别改为 4631、4566、1955。`HeldCapacityRetryPricesTheUnheldPrefix`、`HeldCapacityRetryDropsEchoPadding`。|
|P1|A 返回 503，B 提交 OriginTurn 后拒绝容量，同一步重试悄悄丢掉约 4700 token 的工具组，甚至以只剩 turn 的请求完成。|答复前保留最小进展，能换候选则交给 C，不能则明确报容量不足。两组裁剪钩子计数从 `[2 2 3 4]` 改为 `[2 2 3 2]`，答复后可继续滚动。`HeldTurnProgressSurvivesCapacityRetry`、`HeldTurnProgressEndsAtAnswer`。|
|P1|删除已清空签发结果，另一条调用的 ID 或 hook 反馈仍可令原句柄可读；实测返回 64 字节。|`ceff1512ac`：只认本会话可见 bash 结果的 stdout/stderr middle。`EmptiedBashResultCannotBeReissuedByCallID`、`VisibleToolResultFollowsTheProjection`。|
|P1|其他会话正在写的 `.part` 在清理后仍可发布；引用被删 ID 的 base64 分页未计入预览且删除后仍在。|先处理未发布副本，再扫已发布文件；预览和分批擦除共用判定，按原字节核对二进制页。`DeletionCoversUnpublishedMentions`、`DeletionErasesBinaryOutputMentions`。|
|P1|暂存目录已是符号链接时，读取、写入和删除都作用于目录外。|拒绝链接目录，保证已有外部副本不变。`KeptOutputDirectoryMustNotBeALink`。|
|P2|UTF-8 字符被 head/tail 与 middle 切开；二进制页后接文本页时，部分字节出现两次。|跨界字符完整归入 middle，二进制页不把下一文本页的字符切开。`BashMiddleOwnsCharactersCutAtBothEnds`、`BinaryToTextPagesDoNotRepeatBytes`。|
|P2|缺 offset、显式 null、非字符串 find 或未知参数会被当作有效读取。|按已公布的 schema 拒绝，只有缺省的可选项使用默认值。`ReadOutputSharesBashsPolicyAndChecksItsArguments`。|
|P1|宿主 shell 及 eval 执行后 `UnknownEffectAt` 仍为 0，已清理的 job 被遗忘；被拒绝的 eval 反会污染结果。|`ab4daf793f`：覆盖宿主生命周期、未结算操作、已清理任务的留存事件和拒绝路径。运行时证明降为未知，人工采信不被此规则改写。`UnknownEffectAt`、`ValidityIndexHostShellInvalidatesOnlyRuntimeProof`、`ValidityIndexHostEvalCell`。|
|P1|后续通过会让从未闭合的 episode 被当作已取代，引用它的 claim 误报有效。|只有曾经作出裁决的记录能被取代，保留当前指纹、审批与定义隔离。`ValidityIndexDoesNotPromoteUndecidedEvidence`、`ValidityIndexFollowsApprovalAndLaterDecisions`。|
|P1|子任务修改的既有文件在父树消失，父检查通过后仍报 `replaced`；取差异时子树变脏，仍返回混合切面。|缺失产物仍未应用，区分子任务预期删除。复查可见终态子集、运行代次、绑定、HEAD 与工作区见证；漂移拒绝返回部分结果。`ValidityIndexMissingModifiedProduct`、`ValidityIndexRejectsChildWorktreeDrift`。|
|P1|创建工作单元的来源撤回后，后续状态更新能使原名称重现。|沿历史版本遮蔽名称，保留匿名义务与依赖。`ValidityIndexWithholdsRevisedUnitName`、`ValidityIndexWithholdsWhatAWithdrawnCallWrote`。|
|P2|工作单元可占用长 ID 的缩写名，导致诊断图漏报依赖；Hub 多级阻塞只传播一层。|保留摘要命名空间，按反向等待关系传播，不依赖列表顺序。`UnitCannotAliasAnotherUnitsShortID`、`HubPropagatesBlockedDependenciesInEitherOrder`。|
|P1|子代理 Start 已提交、启动钩子尚未交接时，本地单查和列表都误报 `foreign`。|在持久身份匹配后认领本地 admission，单查、列表共用观测规则；不提前开放停止能力。`ObservedRunsDuringChildHandoff`、`ObserveRunStaysActiveUntilTheRunLockIsFree`、`ObservedRunsNameTheForeignSuccessor`。|

## 单轮独立增量复核

`local/combo/gpt-6.3-astra:high` 两个只读 reviewer 分别复核 `a73f3d60..27009c3522` 的窗口与输出、有效性与运行归属。四条反馈均复现；已停止初次门禁，逐条补红绿回归后再启动最终门禁。未做第二轮委派。

- **P1**：删除预览漏算派生候选的二进制页，进一步验证发现含候选 ID 的暂存流仍在。`DeletionIncludesDerivedOutputCopies` 先见预览增量 0 且流残留，后见增量 1、页擦除、流删除。预览、文件、分批清理共用直接与派生标识；扩大准入围栏不扩大销毁范围。
- **P1**：旧工具名 `shell` 被拒也会计为执行，甚至抵消并发宿主命令。`DeniedRenamedToolIsNotAHostShell` 与 `UnknownEffectAt/denied_during_host_shell` 分别验证不留副作用和仍为运行中。
- **P1**：命令含 2720 或 4000 个需 JSON 转义的字符时，已结束命令分别被判为永久运行中、未运行。`HostShellEffectsSurviveOversizedEvents` 验证持久元数据独立于实时正文上限。
- **P2**：读到运行态后本地运行退出，仍进行可能阻挡下次 Start 的共享探锁。`ObserveRunRereadsARunThatEndsMeanwhile` 校验探测前先排除终态，探测后再校验身份，防止归错后继。

## 可执行证据与边界

- 缺陷回归先在对应修复前得到行为断言失败，再在修复后通过。Go 1.26.5，darwin/arm64，`CGO_ENABLED=1`、`GOWORK=off`。首次定向收口 10 包、162 个顶层测试通过；独立复核修复后定向 68 项及 3 个删除、适配器用例通过，按包和顶层测试名去重合计 185 项。包含删除失败重入、跨会话隔离、运行结束与外部接管、菱形和历史依赖、审批恢复与内容合流。
- 窗口另用临时探针覆盖 53,125 组 Hold 输入以及新旧决策回放、篡改拒绝。`SentMessagesNeverChange`、`DeadlineRowKeepsEcho`、`PrefixCheckedThinking` 和运行中工具表稳定性检查通过。`SchemaMatchesTheDTOs` 覆盖 v1 至 v1.8，冻结客户端与目录用例通过。
- 只校验可观察到的来源和内容：清理以受管副本中出现的标识为准，不重写用户或模型创作；工作树与数据库的前后见证用于检测漂移，不承诺跨进程原子快照。未改 `hostapi`、数据表或 Desktop，未向真实模型发请求，未跑付费评测、托管 CI 或发版。
