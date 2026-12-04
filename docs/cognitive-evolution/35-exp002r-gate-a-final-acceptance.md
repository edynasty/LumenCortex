# 35 — EXP-002-R Gate A 最终验收与冻结

Owner 接受同一候选上的独立工程与安全验收，并继承 Carbon 的科学签发。本记录归档裁决，不修改已验收执行器，不授予真实 Provider 访问或支出权限。

## 1. 裁决与冻结锚点

| 项目 | 当前裁决 |
|---|---|
| `LOCAL_ENGINEERING_ADMISSION` / `GATE_A` | `PASS` — 本地工程冻结 |
| `ECA_RESEARCH_CONVERGENCE` | `PASS` — 结束计划内理论、架构及本地实验基础设施综合审核 |
| `STAGE1_SCIENTIFIC_ADMISSION` | `PASS` — 继承 Carbon；仅为 20 题工程试点科学协议准入 |
| `GATE_B` | `BLOCKED_EXTERNAL_PREREQUISITES` — 本地 Preflight 契约通过，不具备真实执行准入 |
| `OPUS-FINAL-SYS-01` | `OPEN_HARD_LOCKED` — 没有完整真实 Stage 1 路径，G4 3b 未签发 |
| `EXP-002-R` / Stage 1 live | `NOT_READY`；`AllowPaidNetwork = false`；`StatisticalClaimAllowed = false`；禁用恢复 |
| Core 生产集成 | `BLOCKED` |

实施分支：`fix/exp002r-sol-final-gate-closure`。

| 锚点 | Commit | Tree |
|---|---|---|
| 最终验收候选 | `da4155f546109aa58da871f8c50657250448c63c` | `ce1b0f541db59a3da366b91656f83c3c69ae8bd3` |
| 冻结代码候选 | `8240daa33359890326de8216410eed95d48a53b1` | `d7c9092bb6ef46196f3711e3418ddf74ecc0795d` |
| Carbon 定向科学复验候选 / Sol 前轮独立工程候选 | `22feeeed8e98d63d9783c828cd870c9255f80453` | `7870477dc5deec5d9676effb78485832589837ca` |

`8240daa3..da4155f5` 仅为文档和证据；本归档提交同样只改文档。相对 Carbon 审核候选，定向修复的生产差异仅为持久实验授权/账本绑定及独立 Preflight；分叉纳入、$t^*$、三臂、ITT、主要终点、非思考模式配置、任务仓、统计声明硬锁均无行为变化。Carbon 未被视为重新签发 `da4155f5`；继承依据是相关实现及工件无漂移。

## 2. 独立签发与历史证据

下表的 `wt/...` 路径相对于工作区根。跨工作树证据保留在原位置，不复制到实施分支；detached 工作树内未提交的报告由路径、审核候选及清单摘要定位，而不是声称报告包含于候选 Git Tree。

| 证据 | 锚点与定位 | 清单核验 |
|---|---|---|
| **Opus**：预算、持久授权与 Preflight | `review/exp002r-budget-preflight-reverify-da4155f5` @ `3e6470c6825af41b96a577ec0f3dda0cc1bc7b4d`（Tree `2077f77c1cc0f686a52aa625b76c84359092eaf4`）；`wt/exp002r-budget-preflight-reverify-da4155f5/docs/reviews/cognitive-evolution/exp002r-budget-preflight-reverify/FINAL_VERDICT.md` | 11/11；`b5b3a8835c9ee37a0e1e0fb94c9bfa2bcbd2b941e5c47b718e853cb633dea31e` |
| **Neon**：Git 信任边界与快照隔离 | detached `da4155f5`；`wt/exp002r-git-trust-acceptance-da4155f5/docs/reviews/cognitive-evolution/exp002r-git-trust-acceptance/FINAL_GIT_TRUST_ACCEPTANCE.md` | 12/12；`2b229b1dad65a733304eeca7a8d4e0643e8cc58e950bdcc3e10f2796e18e1d15` |
| **Carbon**：最终科学协议回归 | detached `22feeeed`；`wt/cognitive-eca-exp002r-carbon-acceptance-22feeeed/docs/reviews/cognitive-evolution/exp002r-carbon-final-acceptance/CARBON_FINAL_SCIENTIFIC_SIGNOFF.md` | 7/7；`94ec3d22867e7a10c89cc5eb60576f549a7baa733ab9ebea0c0f9510da2fb356` |
| **Sol**：19 项独立工程矩阵及新增反例 | `review/exp002r-sol-final-acceptance-22feeeed` @ `26dcbb0537cc9bc3ac77ffefe69eb2270f7a4c12`；`wt/exp002r-sol-final-acceptance-22feeeed/docs/reviews/cognitive-evolution/exp002r-sol-final/FINDING_REVERIFICATION_MATRIX.md` 与同目录 `FINAL_ACCEPTANCE_VERDICT.md` | 20/20；`6aed4eb50926301a66dc0e974d6526ed42d46f566c978b6ca98a19463bc93c25` |
| **原始 Opus**：19 项台账、原始审查裁决及不变量 | `review/exp002r-opus-final-acceptance-dc4d48ee` @ `ae94b2b9625ea7bcadd7ebb44fc3d280f8ed5cfd`；`wt/exp002r-opus-final-acceptance-dc4d48ee/docs/reviews/cognitive-evolution/exp002r-opus-final/` 中 `FINAL_FINDING_LEDGER.md`、`FINAL_ACCEPTANCE_VERDICT.md`、`CROSS_LAYER_INVARIANTS.md` | 33/33（从该审核工作树根校验）；`5e6a7dc179ab8264ea0b1c5c279be0d02826969e51a1426e1c8e355d78f8e668` |

其余历史索引：

- **Astra**：`wt/exp002r-local-acceptance-astra-dc4d48ee/docs/reviews/cognitive-evolution/exp002r-local-acceptance-astra/ACCEPTANCE.md`（`dc4d48ee`，RV-01/RV-02 独立关闭与矩阵反例）；原 14 子项见 [30](30-exp002r-stage1-astra-finding-register.md)。
- **前轮 Neon**：`wt/exp002r-stage1-final-reverify-d6ec6de5/docs/reviews/cognitive-evolution/exp002r-stage1-final-reverify/FINAL_ENGINEERING_REVERIFICATION.md`（`d6ec6de5`）；**前轮 Carbon**：`wt/cognitive-eca-exp002r-final-signoff-dc4d48ee/docs/reviews/cognitive-evolution/exp002r-final-scientific-signoff/FINAL_SCIENTIFIC_REGRESSION_SIGNOFF.md`（`dc4d48ee`）。收尾回归索引见 [31](31-exp002r-final-local-closure-ledger.md)、[32](32-exp002r-final-local-closure-handoff.md)。
- **修复与交接**：[Opus 交接 34（含原始 RED/Holds、切片、v4→v5 差异）](34-exp002r-opus-final-fixes-handoff.md)、[Sol 定向交接](experiments/EXP-002-R/sol-final-gate-closure/HANDOFF.md)、[Sol 修复交付清单](experiments/EXP-002-R/sol-final-gate-closure/MANIFEST.sha256)（16/16；清单 SHA-256 `61a4e329c5acfd853c4fe7671211ecaeb333c195b376208fbb913d58792d91d7`）。
- **冻结工件**：[123 项任务仓清单](experiments/EXP-002-R/stage1-corpus/MANIFEST.sha256)（123/123；清单 SHA-256 `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`）；[v5-a](experiments/EXP-002-R/opus-final-fixes/mock-e2e-v5/stage1-mock-e2e-v5-a.json)、[v5-b](experiments/EXP-002-R/opus-final-fixes/mock-e2e-v5/stage1-mock-e2e-v5-b.json) 的 SHA-256 与 [34 §3](34-exp002r-opus-final-fixes-handoff.md#3-20-题-mock-e2e-v5-双次独立重放) 的冻结值一致；v4 及更早工件定位见 [31 §2](31-exp002r-final-local-closure-ledger.md#2-本轮新增证据与工件清单精确-sha-256) 和交接 32/34。无新 Mock 运行；原始测试结果不改写。

## 3. 最终 Finding 处置

[统一 Finding Register（33 §7）](33-exp002r-opus-final-findings-disposition-ledger.md#7-最终-finding-registerowner-验收) 逐项保留 19 个原始 ID、3 个 Sol ID 与 Astra 矩阵项及独立证据。原始 19 项为 17 项按其本地代码或文档范围 `CLOSED_VERIFIED`、1 项 `DEFERRED_STAGE2`、1 项 `OPEN_HARD_LOCKED`。

本次正式登记 `SOL-BUDGET-01`、`SOL-PREFLIGHT-01`、`SOL-PREFLIGHT-02`、`OPUS-FINAL-SNAPSHOT-01`、`OPUS-FINAL-SNAPSHOT-02` 为 `CLOSED_VERIFIED`。预算及 Preflight 的独立结果来自 Opus，Git 的独立结果来自 Neon；本记录不替任何审核者签发。`PREFLIGHT-01/02` 本地关闭不覆盖真实路由、接线、账单或执行授权。

## 4. 已验证能力与接受的限制

- **本地账务**：创建和恢复严格分离；认领、消费、持久身份和账本绑定；失配/部分丢失拒绝，不重置停机或释放未知预留；有效恢复保留历史账务。已结算、异常观测与锁定预留分开。信任宿主控制平面及其受保护存储，不保证能抵御可任意控制该存储的管理员。
- **Git / 快照**：Neon 在隔离环境独立验证 Agent 工具写保护、宿主可信 Git 控制视图、捕获、恢复、HEAD/Verifier 检查和清理。仅覆盖冻结宿主可信基及同进程快照契约；`.git` 备份不是跨进程可导入的认证工件。
- **Lifecycle / Verifier / ITT**：区分臂超时、未启动基础设施失败、启动后 Verifier 超时及全局停机；不完整试点显式列未执行任务/臂；Astra 矩阵使用本次可信启动事件。原 `/workspace` RED 的条件 `SKIP` 不计 `PASS`，由相对路径行为证据替代。
- **Stage 1 单进程限制**：`EXP002R-LIMIT-SINGLEPROC` 仅适用于冻结的 Stage 1；非通用多进程沙箱。能力拒绝不参与领域诊断或分叉；外部程序内部遭内核拒绝的操作仍受已披露分类限制。三臂同能力，关闭思考，不与 TB2 思考模式直接比较。
- **独立 Preflight 的本地契约**：两笔串行、第一笔违规不发第二笔、末笔必须正常文本结束、授权单次消费。没有真实渠道、TLS、模型映射、无重试/fallback、thinking 透传、Usage 或真实计费签发。Mock 不是模型能力或收益证据。

## 5. 开放门禁、延期与研发收敛

- **Gate B / G4 3a**：按 [36 — Provider 准入前置](36-exp002r-provider-admission-prerequisites.md) 先取得可核验的路由、传输、计量和两笔可信费用上界；再独立审核最小真实接线、取得 Owner 单次书面授权。执行前硬锁不变。
- **SYS-01 / G4 3b**：独立实现并验收真实计量合同、认证 TLS、唯一真实路由、覆盖完整 Stage 1 的可信请求及费用上界、持久预算/停机及完整 live runner。二笔 Preflight 成功不证明完整 Stage 1 的上界。G4 最后一项须另由 Owner 书面批准；`$15` 仅为本地预留阈值。
- **Stage 2**：`OPUS-FINAL-LIFECYCLE-05`（安慰剂中性标签）、`EXP002R-STAT-01`（层级门控）、`EXP002R-STAT-02`（先例分布及校准）、`EXP002R-CORPUS-01`（独立、互不相交的 120 题留出集）、受控恢复和扩大多进程能力都不在 Stage 1 冻结范围，须独立协议或准入。
- **生产与研究状态**：`ID-10 = PRODUCTION_BLOCKER_OPEN`、`COG-EXPERIENCE-STEP-DEADLOCK = OPEN`、`NEVI = UNPROVEN`、`DiagnosticRepairSchema = NOT_FROZEN`、`Beta-UCB = NOT_FROZEN`、`CE-01 = UNVERIFIABLE`；生产集成保持 `BLOCKED`，见 [25 — ECA 冻结边界](25-eca-architecture-freeze-and-deferral.md)。

此后仅复核 Gate B 新接线、SYS-01 新 live 路径、实际新增且影响安全或正确性的缺陷、Stage 2 独立协议、最终生产集成。不重启计划内全面审核，不因外部依赖未取得重开本地已关闭项。
