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
