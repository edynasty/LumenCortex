# MATRIX 切片：Verifier 超时矩阵启动竞争与截止变体（Astra `ASTRA-MATRIX-01` / `LOCAL-TIME-01`、`OPUS-FINAL-LIFECYCLE-06`）

切片代理 `VerifierMatrixSync` 实现（报告原文英文，本文为中文整理）。只改测试代码，外加一个生产中恒为 nil 的测试钩子；不改运行时行为，不放宽任何阈值。

## 1. 提交

- `13990443`（分支 `fix/exp002r-ofx-matrix`，Tree `746dc735`，父提交 `0affb599`）。合并进集成分支：`ffae57df`。
- 变更：`batch_d_verifier_itt_test.go` +324/−53、`procgroup.go` +24、`launch_darwin.go` +9。

## 2. 设计

- **钩子**：包变量 `testHookSandboxLaunch`（声明在 `procgroup.go`），生产中为 nil，只由 `_test.go` 中的 `init()` 赋值。`launch_darwin.go` 仅在非 nil 时、在启动器本来就经过的三个点调用它：
  1. 派生之前（在既有截止检查之前）；
  2. 可信 bootstrap 派生后、仍处于挂起状态时（kqueue 监视与 SIGCONT 之前）；
  3. 收到所属子进程的首个内核 exec 通知时。bootstrap 只有在写出“profile loaded”记录后才 exec，这与 `Started` 已使用的证据相同。

  钩子只提供同步点，运行时不变。测试通过把探针放进对应作业的 context 来选择作业，并发作业互不影响。
- **矩阵**：每题三行截止变体，期望分类来自该作业自身的启动事件，不再按时间猜测（删除原 `clamp(3×rGood, 600ms, 2s)`）：
  - 截止在派生前到达（启动被挂住）→ `infrastructure_failure`，没有任何进程派生；
  - 截止在 bootstrap 挂起期间到达 → `infrastructure_failure`；若内核已报告 exec 则为 `verifier_timeout`；
  - 挂在 exec 事件直到截止、payload 经检查仍存活 → `verifier_timeout`。

  每行都检查清理：`kill(pid,0)` 与 `kill(-pid,0)` 均返回 ESRCH，Verifier 私有临时目录已删除，整个矩阵期间打开的 fd 数不增长。
- **STAT03**：`silent_control` 唯一的工具调用先写 ready 文件，再阻塞在测试永不释放的屏障上，因此该臂只能经由自身截止结束。测试检查 ready 文件存在、`Requests=1`、代理未停机，从而排除 LIFECYCLE-01 路径。原 600ms 臂超时改为 8s，只作为必须通过的臂的时间上限；超时会明确报出，不会报成错误分类。
- **LIFECYCLE-06**：`TestBatchD_S1F05_DeterministicStartupBarrierTimeout` 更名为 `TestBatchD_S1F05_StartupBarrierThenCancelInterrupts`（旧名保留在注释中），并补查 `experiment_interrupted` 分类与进程已不存在；原来 Opus 指出永远不会失败的“迟到文件”检查改为进程检查。新增 `TestBatchD_S1F05_StartupBarrierThenDeadlineTimesOut`：挂在 exec 事件直到截止，启动器漏判真实超时或留下进程即失败。

## 3. 修复前 → 修复后（`raw/matrix/`）

- **Astra overlay，修复前**：`S1-14 … expected verifier_timeout, got infrastructure_failure (dur=601ms)`，exit 1（`before-astra-overlay.txt`）。
- **Astra diff 原样套用到修复后**：PASS（`after-astra-overlay-fixed.txt`）。这一项证明力有限：修复后已没有任何行使用它针对的 600ms–2s 窗口。
- **同一机制移植到每个 S1-14 短截止**（`startup-delay-ported.diff`）：三行中 S1-14 都正确判为 `infrastructure_failure`。测试仍失败，原因如实报出：overlay 让 payload 永远无法启动，挂起行与 exec 行报“前置条件未满足”（`after-astra-overlay-ported.txt`）。
- 上面两个“修复后”文件录于切片最后一次改动之前；最后一次改动只给前三行的错误信息增加了细节。
- **CPU 负载下**（10 个 `yes` 循环加其他代理的测试，负载均值 200–360，`-race`）：5 个归属测试连续 5 次通过（`load-runs-2.txt`）；矩阵 `-count=8` 8/8 通过，每轮 20/20/20 行符合期望（`stress-count8.txt`）。
- **首批负载运行中的两次失败**（`load-runs.txt`，如实保留）：
  - 负载均值约 191 时，S1-02 的**初始行**（15s 截止、无挂起）返回 `infrastructure_failure`。这不是超时竞争；当时错误信息没有细节，之后 13 次运行未复现，原因未知。这些行的失败信息现已打印 spawned/exec/err。
  - 负载均值约 299 时，既有测试 `TestBatchD_S1F05_VerifierTimeoutProcessTreeCleanupAndNoPostTimeoutWrites` 的“作业 2s 内结束”检查失败（实际 2.55s）。该测试不属本切片，未改动。

## 4. 被改动的测试

- 矩阵与 STAT03 如上。
- Opus `Holds_*` 全部原样通过，没有反转。

## 5. 哈希/身份变化

无（只有测试代码与一个 nil 钩子）。

## 6. 残余限制

- 作业截止从启动前开始计时，不改运行时代码就无法改变。因此在“exec 之后”各行中，截止同时也是到达 exec 事件的时间上限（矩阵 8s，单项测试 5s）。未到达时报“liveness precondition unmet”，从不报成错误分类。
- 文档中旧测试名 `TestBatchD_S1F05_DeterministicStartupBarrierTimeout` 出现在 `31` 第 23 行与 `32` 第 34/69/101 行，以及 Astra 的标准命令中；这些是 `dc4d48ee` 的历史交接记录，保持原样，新命令以本轮交接为准。
