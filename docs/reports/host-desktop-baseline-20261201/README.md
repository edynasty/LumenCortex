# Host Platform — Desktop 5721539 基线补充决策包

**状态：DESIGN_SUPPLEMENT_READY_FOR_REVIEW；仅文档，未实施，未提交。**

本包是 ADR-0026 / HP-P0 冻结之后的可审查增量，以已冻结 Host P1 候选 e1b169e7ae6d69a9bf35dd12bd0d85ff516b581c 为文档 worktree 底座，不修改原候选、旧研究包、原冻结登记表或已验收 RC3。

- Desktop：5721539c755472fe6af64b59bb743c345a40cc4e，原行为参照 Core 6180347。
- Core 主线基线：d0e631d4830ee82b2f1e91bc1367e8b1915928da。
- Host P1 生产候选：6a826de1c11eda2f292ee59e2ae3a47f0b4358c5，文档候选 e1b169e。
- [原 ADR-0026](../../adr/0026-host-platform-and-stable-host-contract.md) · [原冻结 Frontier](../host-contract-v1-20261201/DESIGN_FRONTIER.json) · [原设计包](../host-platform-20261201/README.md)。

## 阅读顺序

1. [Host Contract 补充设计](HOST_CONTRACT_DESIGN_SUPPLEMENT.md)：8 项批量推荐 A；真正新增的 scope/product 裁决集中提出，不推翻 24 项原决策。
2. [HB-RC3-01..05 根因](HB_RC3_ROOT_CAUSE.md)：01 固定源码和既有基线；02..05 精确 export 复现四项原断言失败，确认配置漂移/恢复通知/投递 origin/安全拒绝。原测试未改绿，迁移仍待实施。
3. [覆盖矩阵](DESKTOP_CONTRACT_COVERAGE_MATRIX.md) · [JSON](DESKTOP_CONTRACT_COVERAGE_MATRIX.json)：191 个绑定、5 个事件、177 个生产调用者全部分配语义/阶段；8 个绑定已有映射候选、14 个部分覆盖、157 个新/缺失映射、5 个资源迁移、7 个纯 Desktop。此计数不是 API 覆盖率或 157 个新增 RPC。
4. [兼容门禁补充](CORE_DESKTOP_COMPATIBILITY_DELTA.md)：9 个 invariant、2 个 Embedded-only 行为、HP-G01..24 和真实旧客户端门禁。
5. [实施路线补充](CORE_2_0_INTEGRATION_PLAN_DELTA.md)：HP-P1C 建议及 M-01..15 全部归属。
6. [增量决策 JSON](DESIGN_DECISION_REGISTER.delta.json) · [重算 Frontier 提案](DESIGN_FRONTIER.proposed.json)。
7. [源码索引](SOURCE_INDEX.json)、[定向诊断回执](evidence/DIAGNOSTIC_RECEIPT.json)、原始诊断日志与 SHA256SUMS。

## 结论与限制

P1 仍待独立审核，建议现有 6.2 Sol 审核会话引用本包，不重审 RC3 或重新调查八个 ADE。新增 HP-P1C 是建议，不是已获授权的实施。P2 前解决已证明的 P1 缺陷并批准/完成必要契约补齐；P3/P4 逐域接管剩余功能；P5 不允许任何仍有生产调用的 Runtime/DB/config bypass。

HP-02 A 的目标是已准入 Daemon Run 不随 Desktop 退出而停止；LIFE-01/02 旧 Embedded 测试继续保留，未来 Daemon 使用有意的新断言。CORE-REQ-02 只读路径已进入 RC3，写入和 CORE-REQ-06 overlay 独立授权。HB-UNK-01 未知状态分类需 Owner 确认，HB-STREAM-01 不扩展为本期硬门禁。

本轮没有正式代码实施、发布、合并或 Push；仅在独立临时副本诊断四个原测试。真实 Embedded Adapter/Desktop/Daemon parity 仍未验证。文档生成器按 Git 对象读取，不依赖用户工作树中的临时修改。

## 证据归档补充

原设计 worktree 与 P1 实施 worktree 的原设计清单均为 37/37；但从 e1b169e 新建的干净 worktree 只有 36/37，原因是原 IPC 实验日志被 Git 的 *.log 忽略规则漏提交。原始文件仍存在，SHA-256 与原清单完全一致。本包保留[原始日志逐字节副本](evidence/original-ipc-feasibility-macos-stdout.txt)及[归档观察记录](evidence/IMPORT_OBSERVATION.json)。不重跑实验、不修改旧清单或原候选；下一次获准的文档提交应恢复原路径并显式暂存该日志。本包的定向诊断日志也须显式暂存（如被忽略）。这属于证据归档遗漏，不是新的生产缺陷。
