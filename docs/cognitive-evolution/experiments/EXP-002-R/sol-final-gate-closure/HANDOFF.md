# EXP-002-R — Sol 定向门禁修复与独立复验交接

状态：定向修复已交付，待 Opus 5.5 与 Gemini Neon 独立复验。不关闭 Finding，不解除在线硬锁。实施基线 `22feeeed8e98d63d9783c828cd870c9255f80453`（Tree `7870477dc5deec5d9676effb78485832589837ca`）；代码来源 `1dabb8b8a1178304f39fefe3b0437065ed4679ac`（Tree `c0a5650072998cca15340e6bb3d586f393f1d9f1`）。独立 RED 来源 `26dcbb0537cc9bc3ac77ffefe69eb2270f7a4c12`，未作为实施基线。

独立复验代码：Commit `8240daa33359890326de8216410eed95d48a53b1`，Tree `d7c9092bb6ef46196f3711e3418ddf74ecc0795d`。后续交付提交只加入文档和证据。

| ID | 门禁 | 原始反例／证据缺口 | 实施处置 |
|---|---|---|---|
| `SOL-BUDGET-01` | A | 认领缺失，原候选仍允许恢复 | 绑定双侧锚点、认领/消费和账本身份；失配时零新增转发、零改写，正常恢复保留累计账务。待 Opus |
| `OPUS-FINAL-SNAPSHOT-01` | A | 原始宿主执行探针未复跑 | 惰性配置对照通过；无 Git 生产改动，零执行不能签发。待 Neon |
| `SOL-PREFLIGHT-01` | B | 首笔报告 257 输出 Token 后仍命中第二笔，误判 PASS | 257 只命中一次，违规数值与完整预留持久保留；255/256 对照各命中两次。待 Opus |
| `SOL-PREFLIGHT-02` | B | 第二笔再次要求工具，命中两次但误判 PASS | 第二笔只接受正常公开文本；重复工具时仍恰好两笔，`STOPPED`，无第三笔。待 Opus |
| `OPUS-FINAL-PREFLIGHT-01` 授权缺口 | B | 证据路径排他不是单次授权，也不是可信费用约束 | 可信控制面绑定 + 单次消费 + 持久预留与处理结果在 TLS 夹具中验证，真实准入仍缺。待 Opus |
| `OPUS-FINAL-SYS-01` | 独立 G4 | 完整真实路径未实现 | `OPEN_HARD_LOCKED`；不在本轮实现 |

[原始失败](raw/sol-original-red.txt) · [原始探针源码](raw/sol-original-probe.go.txt)

## 独立复验范围

- **Opus 5.5**：独立 checkout 到交付 Commit/Tree。复验 `TestSolGateBudgetClaim`、`TestBudgetIdentity_*`、`TestSolGatePreflight*`、`TestPreflight*` 与公开 CLI 硬锁。核对真实命中次数、拒绝后记录不变、持久预留/结果、错误响应隔离及预算和阶段边界。不要用 Mock 或离线证据签发真实渠道或账单。
- **Gemini Neon**：独立环境、独立行为证据；按 [Git 防御验证说明](GIT_BOUNDARY.md) 区分已证明与未证明的路径。Gap 未关闭前不签发 Gate A；本交接不代表 Neon 已运行。
- [持久账务与授权](BUDGET_AND_AUTHORIZATION.md) · [Preflight v2 契约](../PROVIDER-PREFLIGHT-RUNBOOK.md) · [分离裁决及外部前置](GATES.md) · [定向 GREEN](raw/targeted-final.txt)。

## 验证记录

- [定向 Race](raw/targeted-final.txt)、[vet](raw/vet.txt)、[123 项清单及历史/格式检查](raw/integrity.txt)、[live 入口拒绝](raw/live-lock.txt)。
- [首次汇总回归](raw/regression.txt) 的 Go 测试进程在 120 秒总时限耗尽；该轮已完成的 20 题 Verifier 矩阵、启动屏障、STAT03 与 Mock E2E 独立保留，不作为整轮通过。后续使用前序交接规定的 900 秒**包测试时限**，没有修改任何 Verifier 或 Agent 超时。
- [最终离线 Race](raw/race-offline.txt)：`./internal/cogevo/...` 14 个包通过；32/32 原始 Holds、10 项 Lifecycle/ITT、5 项 Batch D（含 20 题 Verifier 矩阵和 STAT03）、20 题 Mock E2E 均通过。6 项涉及宿主命令执行的 Git 探针未运行；`TestOpusFinalSandbox_Red_DescribedWorkspacePathResolves` 为既有条件 SKIP，不计 PASS。结论不是无排除的全量通过。

本轮零真实 Provider/Sub2API 请求、未读取或改动真实 Key；无 Core 共享生产路径、TB2、任务仓、科学协议或历史工件变更。仅交付本地提交；未合并、推送或发布。
