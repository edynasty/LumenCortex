# EXP-002-R Stage 1 — Astra 原始 Finding 与修复台账

Finding Owner：Astra；基线 `8abcf46944d1cfc4fd372c354323b6c90959cc7d` / 树 `084f4ae527552e6549a0c168bb273119fe4ecd9c`。独立本地分支 `fix/exp002r-stage1-astra-findings`。`EXP-002-R=NOT_READY`、`AllowPaidNetwork=false`、`ID-10=PRODUCTION_BLOCKER_OPEN`。仅修改隔离的研究包/研究文档；不修改正式 TB2、共享生产代码、原实施分支或历史审核树，不推送。

原始审核根（相对工作区）：`wt/exp002r-astra-final-8abcf469/docs/reviews/cognitive-evolution/exp002r-final-astra/`。原始报告沿用 `S1-F01..S1-F07`，没有为十四个子项单列新 ID；下表 A01–A14 是本轮交叉索引，**不是对历史 ID 的改写**。全部原始报告、日志、探针原地只读，以[逐文件 SHA-256](experiments/EXP-002-R/astra-remediation/original-audit.sha256)定位。下表“证据”均在该历史审核根下。所有条目初始为 `OPEN`；实现和自验证最多到 `CANDIDATE_FIXED_PENDING_NEON_CARBON`，不代表独立关闭。

| 子项／原 ID | 严重性 | 触发、影响 / 位置 | 原始证据 | 修复及复验条件 |
|---|---|---|---|---|
| A01 / F01,F03 | P1 | 首项触发时快照只含一个结果但声明两次调用；executor/protocol | raw/wire-errors-full.log | 仅完整合法公开轮分叉；取消/重复 ID 不造结果；八种顺序用例 |
| A02 / F03 | P1 | 缺 response.model 被当成功；protocol | 同上 | 缺失和不匹配一律拒绝 |
| A03 / F03 | P1 | 只有 reasoning 别名的响应被当正常结束 | 同上 | 无公开动作拒绝；不提取隐藏文本 |
| A04 / F03 | P1 | 429 任意错误正文泄漏到 FailureReason | 同上 | 成功/错误/流/解码路径共享可记录字段边界，递归污染测试 |
| A05 / F05 | P1 | 崩溃/信号被判模型错；corpus/ITT | raw/judge-infrastructure.json | 只接受正常可信判决；超时/崩溃/信号分列 |
| A06 / F02,F05 | P1 | Profile 拒载未执行 payload，却算功能失败 | raw/sandbox-load-fault.json | 拒载不运行被测代码；基础设施分类 |
| A07 / F04 | P1 | 1000 cap，两个 237 预留分别结算 600；proxy | raw/reservation-and-settlement.log | 无可信最坏上界不发，预留/在途/结算守恒；异常用量保留、停机 |
| A08 / F04 | P1 | 429 有 usage 算零，无 usage 自动释放 | 同上、raw/durability.log | 429/5xx/截断/失联/非法用量及 fsync/重启实测 |
| A09 / F02 | P1 | 工具与 verifier 都继承同一个父 FD 对象 | raw/fd-identity.json | 明示传递，子进程检查合成 FD 身份 |
| A10 / F02,F05 | P1 | 只清理初始进程组；域外清空未经实证，非已观测攻击 | raw/owned-group.json、VERIFIER_SANDBOX.md | 内核约束或证明整个域已清空，否则不返回正常完成 |
| A11 / F04,F06 | P1 | 无原始失败/原臂/快照亦接受恢复 | raw/reservation-and-settlement.log | 本轮采用明确授权的选择：Stage 1 禁用恢复，保留预留不挪用 |
| A12 / F07 | P1 | 一般 read_file 正文被计时正则归并；snapshot | raw/wire-errors-full.log | 原始和逻辑身份完整区分所有不同公开文本 |
| A13 / F07 | P1 | 3.11.9 对旧哈希 17/17，3.14.6 仅 3/17 | raw/interpreter-ab.json | 锁版本/路径/指纹，旧工件逐题原样比较；不用新工件覆盖 |
| A14 / F06,F04 | P1 | 2× 参考价不是 Provider 账单硬限 | BUDGET.md、AUTHORIZATION_BOUNDARY.md | 冻结计价/缓存/路由/错误重试合同；未知不拨号且不得称真实 $15 硬限 |

独立验收保留给 Neon 与 Gemini Carbon；没有自签、没有线上授权。修复提交、可执行证据及限制只记录实际结果。

## 本轮实现、自验证与复审状态

十四个子项均为 **`CANDIDATE_FIXED_PENDING_NEON_CARBON`**。实现负责人 Astra；Neon、Gemini Carbon 均未签发独立结论。本轮“修复”对 A10 是拒绝不受控的多进程工作，对 A11 是禁用恢复，对 A14 是未知费用拒发；不意味着供应商计费或通用作业域已得到认证。

| 子项 | 实现提交（最终组合见 `13b8df5e`） | 已观察到的自验证 | 仍不主张 |
|---|---|---|---|
| A01 | `df5e4c08`、`13b8df5e` | 八种完整批次、首/次项触发或失败、重复 ID、部分取消、多轮，逐个检查发出的真实调用与返回 | 未完成的轮不是合法分叉 |
| A02–A04 | `0ffd98ca`、`df5e4c08`、`13b8df5e` | 模型缺失/不符或纯隐藏输出拒绝；嵌套污染的正常/错误/流式/解码路径，报告、会话、后续请求及记账无合成标记 | 公开文件字段的合法正文不会被任意删词；非线上协议证书 |
| A05–A06 | `99109a22`、`13b8df5e` | 有效正确/错误对照、崩溃、信号、超时、无判决、错误任务、Profile 拒载与未执行、arm 自身超时单列 ITT；20 题裁判矩阵通过 | 不把无效判决扣在模型头上 |
| A07–A08、A11、A14 | `0ffd98ca` | 原有 1,200 超额结算 RED；十类用量、并发、崩溃持久化和硬拒发对照；恢复禁用 | 不能保证供应商账单 ≤ $15；未知用量绝不记零 |
| A09–A10 | `99109a22` | 工具/verifier 两个入口按合成 inode 核对；新 session、普通二次工作和后台拒绝、确切 PID 回收、超时后不写；线程化测试仍可运行 | 不是多进程或任意敌对程序的隔离证明，未进行主动逃逸利用 |
| A12–A13 | `99109a22`、`13b8df5e` | 不同 `read_file` 正文产生不同原始与逻辑身份；同一运行环境两次重放；新旧逐题对照；3.11.9 与 3.14.6 的旧格式分别匹配 17/17、3/17 | 旧版逻辑哈希没被重写；新版不是对旧哈希零漂移 |

[完整证据与双审入口](experiments/EXP-002-R/astra-remediation/HANDOFF.md) · [最终验证命令与退出码](experiments/EXP-002-R/astra-remediation/verification.txt) · [全研究包竞态输出](experiments/EXP-002-R/astra-remediation/race-all.txt)。
