# S1-F02 / S1-F05 — Darwin 作业域、FD 与判题

**结论：修复候选只支持受控的单进程作业，可使用线程；不是通用多进程沙箱。** 实验工具和外部判题共用同一启动路径。旧 `Setpgid` 只能说明初始进程组，不能证明作业清空。历史证据记录了两个入口继承同一个合成 inode；没有把“此前没有证据证明进程组以外已清空”改写成真实攻击事件。

| 约束 | 实现与可观察证据 |
|---|---|
| 默认关闭 FD，而不是依赖 `exec.Cmd.ExtraFiles=nil` | 两次 Darwin `posix_spawn` 都指定 `POSIX_SPAWN_CLOEXEC_DEFAULT`。可信 bootstrap 仅接收 stdin/out/err 与私有 fd 3；被测映像只保留 0、1、2。父进程故意打开非 CLOEXEC 合成文件，工具和判题分别以 dev/inode 核对身份，不只数 FD。 |
| 启动成功有证据 | bootstrap 在新的 session 中先加载 Seatbelt、核验 `process-fork` 已被内核拒绝，再通过私有通道发准备记录并 `SETEXEC`。父进程还须得到同一 PID 的内核 exec 事件。stdout、EOF、单个退出码都不能替代此证据。无效/不约束 fork 的 Profile 不执行 payload，标记文件不存在。 |
| 作业清空与边界 | 根进程可以 exec-in-place、运行线程；子进程、孙进程、后台任务需要的额外进程从源头不可创建。监控并回收确切拥有的 PID，不通过扫描整机或向进程组发信号来认证清空。`Started`、`JobEmpty`、正常退出、信号、超时、输出截断、启动/清理异常分别记录。无法证明清空不计正常结束。测试包括本身是新 session/进程组首领的任务、普通子执行/后台拒绝、超时后不写文件及 read-only verifier 返回。没有编写或执行逃逸利用。 |
| 文件访问 | 主机文件工具用 rooted fd 相对操作；拒绝链接及特殊对象；替换而不是截断预先存在的 inode。普通声明外的资源读取、网络连接及写入，用本地合成资源和真实副作用验证。 |
| 判题与 ITT | 仅实际完成的冻结断言/公开判决进入对错统计。`verifier_failed → model_failure`；`agent_arm_timeout` 是独立原因，仍计 ITT 失败。`verifier_crash`、`verifier_signal_termination`、`verifier_timeout`、`sandbox_profile_failure`、`infrastructure_failure`、`unknown_outcome` 等保留为不可判定/基础设施，不算模型错。`ittDisposition` 与 `outcomeCategory` 分列。仅退出 0、错误任务标记、不完整输出、程序抛异常或信号均不是成功判决。 |

**边界**：这里证明的是冻结研究题库和 mock 前提。判题脚本与被测 Python 模块在同一解释器；没有将它认证为能抵抗任意敌对解释器内干预的通用评分系统。Host Core/TB2 未接入，不做生产声明。不支持的平台、缺 Python 或无法执行 required policy 必须阻断，不退回普通 `exec.Cmd`。

[既有 FD 对照](red-fd-identity.json) · [Profile 加载反例](red-profile-denial.json) · [崩溃历史](red-verifier-classes.json) · [历史组边界](baseline-process-group-scope.json) · [判题与 ITT 的 RED](red-snapshot-verdict.txt) · [已跑用例](joined-focused-observations.txt)。
