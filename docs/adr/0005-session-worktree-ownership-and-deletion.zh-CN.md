# ADR-0005：Session Worktree 的所有权、租约和删除

## 背景
多个 Session 可能访问同一 Git Worktree。若不区分所有者和借用者，清理操作可能误删其他任务正在使用的文件。

## 决策
- 区分 Owner、Borrower 和无法确认归属的 Uncertain 状态。
- Worktree 使用明确 Lease；Run 操作使用 Session/Run 锁。
- 删除前重新检查所有权、租约、后代 Session 和磁盘状态。
- 任一检查冲突就拒绝操作，不做部分写入。

## 删除流程
1. 锁定相关 Session 和后代。
2. 获取独占 Worktree Lease。
3. 重新检查磁盘状态和删除条件。
4. 执行磁盘清理。
5. 在一个数据库事务中删除 Session 或 Worktree 关联。
6. 写 Journal、清理锁文件并释放锁。

## 实现原理
先确认所有权，再执行破坏性操作。数据库和磁盘状态必须一起核对；无法证明安全时拒绝删除。子 Session、部分失败和 Worktree 丢失有单独规则，见英文原文。

DT04-CR-19 修订（2026-12-03）：Worktree 含被忽略文件时，单独的 `KeepBranch`（Host API 1.0–1.2 客户端只能发送这一形式）会被拒绝；只有附带与检查结果一致的 `Expect`（HEAD 和状态摘要）才会进入后续判断。状态摘要包含整棵目录树的元数据见证，分支只在检查时的提交上删除。

DT04-CR-19 Final Safety Scope Closure 修订（2026-12-05，Sol Option A）：由于 POSIX `renameat` / `renameat2(RENAME_NOREPLACE)` / `renameatx_np(RENAME_EXCL)` 在同 UID 非协作并发进程下无法提供原子的源身份 compare-and-rename，也不能用事后补偿回滚替代授权，Core 不再放松源身份与跨 Workspace 授权契约，而是显式收缩无法证明安全的自动迁移能力：
- 凡涉及移动或删除现存 Checkout 目录、自动恢复历史中断隔离/Vault `.staging-` 目录，以及 CLI/Host 自动 Vault Restore 的入口，均在第一次不可信文件移动之前 fail-closed 拒绝（`ErrWorktreeAutoMoveUnsupported` / `ErrQuarantineRestoreUnsupported`，Host 返回 `NOT_SUPPORTED` 与 `worktree_auto_move_unsupported`，`ProvablyPreEffect=true`、`SideEffectStarted=false`），保留全部用户数据、Checkout、分支及控制记录。
- Host API 1.3 保留按 Workspace 隔离的只读 `worktree.quarantine.list` 与 `worktree.quarantine.inspect`（`worktrees.quarantine.read.v1`），移除并显式标记 `worktree.quarantine.restore`（`worktrees.quarantine.restore.v1`）为不支持。
- 保留全部安全无迁移操作：普通 Session 生命周期、无 Checkout 文件移动的 Session 删除（Local、Borrower、Uncertain+`KeepBranch`），以及用户在本地移除 Checkout 目录并显式解除目标 Git Worktree 注册后的目标范围分支 Tip CAS 删除与 Session 删除（如实回报 `DirectoryRemoved=false` 与 `BranchDeleted`/`BranchKept`）。当目标 Checkout 目录已不存在但其 Git Worktree 注册仍存在时，单 Session Delete/Remove 绝不执行仓库级 `git worktree prune --expire now`（以免波及无关 detached HEAD 引用或其他 Session 的注册记录），而是事前拒绝并返回 `ErrWorktreeRegistrationPending`（Host `PRECONDITION_FAILED` / `worktree_registration_pending`，`ProvablyPreEffect=true`、`SideEffectStarted=false`），保留 Session、绑定、分支与全部注册记录。详见英文原文。

执行子会话或原生恢复后继在首次 Run 准备前，持子会话 Run 锁写入持久准入。Git provisioning 前已有持久计划，绑定确认前不可使用。`BeginRun` 原子提交首个 Run、epoch 和后继恢复命令结果。准备开始前已证明的临时失败可释放该次准入；结算中断或失败则保留准入，重启不重放，也不把待确认记录视为已启动或已中止。确定性拒绝时，Abort 元数据与 checkpoint 一起提交；保留原会话、绑定、命令身份和本地处置义务。检查归属后，只在本地处理相关 checkout 及目标 Git 注册，再执行受保护的未启动会话清理或隐私删除。`Expect` 和 `Discard` 均不授权自动移动或删除 checkout 或其中的 ignored 文件。
