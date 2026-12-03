# Desktop HB-S08 Round 5 定向整改报告 · Opus（OPUS-R5-D01 / OPUS-R5-A01）

**结论：`DT04_HB_S08_TARGETED_CLOSURE_READY_FOR_REVIEW`，同时保留 `PARTIAL_BLOCKED_BY_CORE_DT04_CR19` 与 `HB_S08_FINAL_GATE_BLOCKED_BY_CORE_DT04_CR18`。** 两项 Desktop 缺陷的 Desktop 可控部分已修复并通过实施者自验。D01 没有端到端完整关闭：Desktop 最后一次检查到 Core 加锁之间的窗口仍会丢数据，只能由 Core CR-19 关闭（`CORE_CR19_SUPPLEMENTAL_EVIDENCE.md`）。本报告为实施者自验，不是独立 PASS，不签署 HB-S08 PASS。

| 对象 | Commit | Tree |
|---|---|---|
| 整改基线（Round 5 生产候选） | `975a1a511c2420198286374a3168296fa3e19a2b` | `094a7f7ea516328849d321050b7c7be18fbb9c55` |
| 本轮生产候选 | `3170af81d405e6759393d28a1433185f511e779c` | `2a0a5f732fc0933d363223be7a20c203cf4545d2` |
| Core（未修改） | `9ccc20075de0f07d472e2d250348a4cb66df616c` | `e593758203bd14fa50c567178dd4fd956f8f8f9b` |
| Finding 来源（Opus Round 5 独立审核） | `02f1d28da205f7493ce410d4b6d500e1cd96b4c3` | — |

生产提交 `975a1a51..3170af81`，共 3 笔，14 个文件，+416/−28：

1. `92658142` fix: Host-only Delete 前重读 worktree（D01）。
2. `87379aea` fix: 完整 State 快照与单行补丁分开提交（A01）。
3. `3170af81` docs: `DT04_IMPLEMENTATION_RECORD.md` §4.25。

证据提交在生产候选之后单独提交，不属于生产候选。

## OPUS-R5-D01（P1）

**缺陷。** 用户按检查 I 确认 KeepBranch 后，owner checkout 里出现一个被忽略的文件（`.env`）。Host-only `DeleteSession` 只能读到 Host 行里的运行时种类和 branch，看不到 HEAD 和状态摘要，于是确认原样到达 Core。Core 的清理矩阵接受带 ignored 文件的 KeepBranch，删除了目录和 `.env`。基线复现见 `logs/01-baseline-975a1a51-repro.log`：1 项失败，3 项对照通过。

**修复。**
- `WorktreeCleanupDialog` 在 `deleteSession` 之前重新调用已登记的 `InspectSessionWorktree`。重读失败就报错，什么也不删。重读期间 Workspace 已切换就关闭对话框。发送的始终是用户确认的凭证，不是重读结果。
- `bindWorktreeInspection` 把每次 Core 检查与「这次读取开始之前」已签发的同 owner 记录比较（`worktreeIdentityDrift`：role、owner、path、branch、存在、登记、branch 存在、HEAD、状态摘要、确定性）。目标变了就删除那条记录，确认从此无法到达破坏性调用；没变就标记为已重读。开始时间早于记录签发的读取不计入，因为它可能比确认更旧。
- `DeleteSession` 只接受「仍存在且已被这样的读取验证过」的凭证，否则返回既有的 `stale` 拒绝，0 次 Host 派发。`DeleteSession` 仍不直连 Engine；`TestHostDirectAllowlist` 通过。
- Remove 路径不变（Embedded 缝本来就在派发前重读）。

**协议变化。** 检查凭证必须先经过一次之后开始的 `InspectSessionWorktree` 验证才能用于 Delete。只检查一次就立即删除的调用现在返回 `stale`。生产中唯一的调用方是清理对话框，它总会重读。Round 4 原样探针 `delete-round4.review.go.txt` 第 37 行（单次检查后直接删除应到达授权边界）因此不再成立，记为失败，不计 PASS；同一场景加上重读后仍恰好一次到达授权边界（`TestR5DeleteRefusesChangedCheckoutBeforeDispatch`）。

**未关闭的部分。** 用户思考期间（分钟级）的漂移已被拦截。重读与 Core 加锁之间仍有窗口。`logs/04-core-cr19-residual-window.log` 在 Desktop 全部检查之后、Host 请求之前写入 `.env`：Core 仍然删除了它，返回结果还报告 `IgnoredFiles:[]`。`hostapi.DeleteSessionRequest` 只携带 `KeepBranch` 和可选的 `Discard`，KeepBranch 删除不给 Core 任何可比较的身份。这一部分归 CR-19。

## OPUS-R5-A01（P2）

**缺陷。** 所有 `WorkspaceState` 写入共用一个提交序号。Stop 时 `reconcileAuthoritative` 并行发出 State 读取和线程读取；线程读取先完成，它的单行补丁（`interrupted`）抬高了序号，更早发出的权威快照（`activeRuns: []`）随后被丢弃。窗口显示 `interrupted`，`activeRuns` 却仍是 `[r1]`，线程看起来还在运行。基线复现：2 项失败，1 项对照通过。

**修复（`useWorkspaceController`）。**
- 完整快照（值写入，来自 `bridge.state()`）与局部补丁（函数写入）分开提交边界。快照只会被更新发出的快照取代。补丁保持原规则：任何更晚的提交都会取代它。
- 迟到的快照仍然安装，并把它发出之后才提交的补丁按提交顺序重新叠加上去。删除剪除、新建会话行和行补丁因此都保留，已确认的删除不会因迟到快照恢复。
- 同一行发生冲突时，按 Core 的 `updatedAt` 保留较新的行，不拿请求完成顺序冒充数据版本。版本未知时沿用补丁。
- 最多保留 64 个补丁。超出时抬高快照下限：更早发出的快照会被拒绝，不会缺补丁安装。Owner 切换清空补丁。普通读取依旧不能更换 owner。

`useWorkspaceProjection.r5.test.ts` 原先断言删除前发出的迟到快照「被拒绝」（`toBe(false)`），这正是本修复替换的机制。断言改为「被安装」，并新增断言：live 投影与分页投影都不含已删行，原有的消费者不变量保留。

## 验证摘要

详见 `VALIDATION_RESULTS.md`。原 Opus 探针：D01 4/4、A01 3/3。历史原样探针 18/18。Round 4 原样探针 10/12，两个失败与基线同一处，另有上文所述的第 37 行协议变化。Go 定向与根包全量 race 通过，Binding/allowlist 通过，`tsc` 通过，受影响前端套件 104 个文件 733/733。

## 未做

未修改 Core，未运行 TB2、付费模型、WKWebView/原生包或全量 Vitest/Playwright。未合并 main，未打 tag 或发布，未开启 Round 6，HP-P2 授权不变。三条 `NEON-R5-OBS` 保持非阻塞观察项，不在本轮范围内。
