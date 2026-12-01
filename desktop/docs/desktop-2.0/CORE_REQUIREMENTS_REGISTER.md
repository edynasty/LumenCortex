# Desktop → Core 需求登记（CORE-REQ）

> 状态：DOCUMENTATION（2026-12-01，DT-00）。本文把原先分散在三处的 Core 需求合成一张表，并把每一项对到 Core 已冻结的 Host Contract 阶段。它**不定义**公共 DTO、方法名或字段：Core 是 Host Contract 的唯一权威（ADR-0026，HP-23）。本文只写 Desktop 需要哪种产品能力、为什么、在没有它时 Desktop 怎么做。
>
> 原始出处保持不变、不删除：`CORE-REQ-01`–`11` 定义在 [LC_DESKTOP_FEATURE_GAP_MATRIX.md](LC_DESKTOP_FEATURE_GAP_MATRIX.md) §3；`CORE-REQ-12`–`15` 定义在工作区 `TODO.md`（不在 Git 里）；Host 迁移项 M-01–M-15 在 [host-integration/ADAPTER_MIGRATION.md](host-integration/ADAPTER_MIGRATION.md)。三处与本文冲突时，以原出处的事实为准，回头改本文。

## 1. Core 侧资料的状态（读本表前先看）

| 资料 | 版本 | 状态 | Desktop 可以据此做什么 |
|---|---|---|---|
| Host Platform 设计包 `host-platform-20261201` | Core `404745b`（逐字导入） | Owner 已批准统一架构；24 项决策 HP-01–HP-24 | 作为方向与阶段归属 |
| Host Contract v1（HP-P0 冻结 + HP-P1 Embedded 适配） | 生产候选 `6a826de1c11eda2f292ee59e2ae3a47f0b4358c5`，文档 `e1b169e7ae6d69a9bf35dd12bd0d85ff516b581c`，分支 `feat/core-host-contract-v1` | ADR-0026 与 `DESIGN_DECISION_REGISTER.frozen.json`（24 项 FROZEN）。实现为 `HOST_CONTRACT_V1_READY_FOR_INDEPENDENT_REVIEW`：**实施者自验证，未独立审核**；25 个方法 | 读契约、设计适配切片；**不得**作为正式生产 API 接入，直到 P1 独立审核通过 |
| Desktop 基线补充 `host-desktop-baseline-20261201` | 文档 worktree `wt/core-host-desktop-baseline-design`（以 `e1b169e` 为底），**未提交**；`SHA256SUMS` 18/18 校验通过（2026-12-01 核对） | `DESIGN_SUPPLEMENT_READY_FOR_REVIEW`：HB-S01–S08 推荐，HP-P1C 为**提议** | 作为待批准输入；不当作已批准范围 |
| HP-P2–P5、Daemon | — | 未授权、未开始 | 不实施、不计为通过 |

## 2. 登记表

列说明：**Host 阶段**取自 Core 基线补充的覆盖矩阵（`DESKTOP_CONTRACT_COVERAGE_MATRIX.md` 的 group → phase）；"—"表示不在 Host Contract 的范围里，仍是 Core 的独立需求。**Desktop 现在的做法**是没有该能力时的现行行为，不随本文改变。

| ID | 能力（Desktop 要的结果） | 来源 / 触发 | 当前状态（2026-12-01 核实） | Host 阶段 / Core 对应 | Desktop 现在的做法 | 阻塞的 DT 工作 |
|---|---|---|---|---|---|---|
| CORE-REQ-01 | 一个可钉住的已发布 Core 版本 | GAP 矩阵 23 行；Harness O-1；`OD-01` | 未发布。Desktop `go.mod` 仍是 `v0.1.4`；开发经 `scripts/with-local-core.sh` 对 `feat/core-req-02-host-file-read` `6180347`（`LC-D15`，不可发布） | 发布与钉住按 ADR-0026"Core 先发、Desktop 验证后再发" | 能力按真实可用显示；不可发布分支照常开发 | DT-08 |
| CORE-REQ-02 | 宿主文件读写：读（已有）；写、CAS、WriteLease、新建 / 重命名 / 删除 | IDE 编辑与保存 | **读**：已进入 RC3（`96c03ad`；`runtime/workspace_file.go` 与 `6180347` 一致），Host v1 有 `files.read`。**写**：未授权 | 读：HP-P1（`file_read`，MAPPED_NEEDS_PARITY）。写：HP-P3 `editing` 组且需 Owner 另行授权 | 编辑器只读（I3-E1） | DT-03 的编辑与保存 |
| CORE-REQ-03 | 外部文件变化通知 | G-62 | 未实现 | 未分配（建议并入 P3 `file_navigation`） | 用修订比对替代 | 无（可后置） |
| CORE-REQ-04 | 搜索选项：正则、大小写、整词、Glob、上下文 | G-65 | 未实现（`rg --fixed-strings`） | HP-P3 `file_navigation` | 只有固定字符串搜索 | DT-03 搜索增强 |
| CORE-REQ-05 | Git：分支、领先 / 落后、获取 / 拉取、切换、合并状态、按 Hunk 应用 | G-07/G-79/G-82 | 未实现 | HP-P3 `repository` | 现有 7 个 Git 操作 | DT-03 SCM 增强 |
| CORE-REQ-06 | 面向编辑器的 LSP（未保存缓冲区、补全、签名、代码动作、格式化） | G-68/G-74；`RC-DEF-02` 拒绝推迟 | 未实现；`OD-06` 未决 | HP-P4 `lsp`（HP-17：先磁盘态；overlay 独立范围） | 磁盘态跳转、引用、诊断 | DT-03 LSP 编辑体验 |
| CORE-REQ-07 | 交互式工具审批（Allow / Ask / Deny，持久待审） | G-49/G-99 | 未实现；需 Core ADR | — （HB-S04 只覆盖 workflow gate、check、task resolution 三类审批） | 只有 workflow gate 与检查接受 | 无（DT 不依赖） |
| CORE-REQ-08 | 撤销 / 修改已排队的引导 | G-46 | 未实现 | — | 不做客户端排队（`RC-NEW-06` DEFER） | 引用总线的待发队列 |
| CORE-REQ-09 | 会话分叉；用户发起的子会话 | G-19 | 未实现 | — （`task_control` 不包含分叉） | 不提供 | 无 |
| CORE-REQ-10 | Desktop 退出后运行继续，可重新连接 | 原验收场景 20；`OD-04` | 架构已定：HP-02 A（已准入的 Daemon Run 不随 Desktop 退出停止）。未实现 | HP-P2（单工作区断连）/ HP-P3（多工作区） | Embedded：退出取消运行（`LIFE-01/02`，EMBEDDED_ONLY） | DT-05 |
| CORE-REQ-11 | 图片输入 | G-44 | 未实现 | — | 不提供 | 无 |
| CORE-REQ-12 | 持久运行事件带工具对象与失败原因 | `m2-a7`；TODO score 42 | 未实现 | HB-S02 / HP-10：事件按已承诺种类定义稳定最小 payload（P1C 定义，P3 完成） | 时间线写原始类型名 | DT-02 的时间线可读性 |
| CORE-REQ-13 | 运行中的回复文字实时到达（`M2-L18`） | `m1-s4`/`m2-a7`；TODO score 51 | 未实现 | HB-STREAM-01：**可选**未来能力，Core 建议不列入本期必需 | 存储后重读 | 无（产品体验项） |
| CORE-REQ-14 | 被调试程序的输出 | 模块 4；TODO score 47 | 未实现 | HP-P4 `dap` | 控制台写固定说明 | DT-03 调试 |
| CORE-REQ-15 | 启动的调试会话离开 `configuring` | `m4-d2`；TODO score 46 | 未实现 | HP-P4 `dap` | 只为 Desktop 自己发起的调试绕过 | DT-03 调试 |
| CORE-REQ-16 | **认知投影（本轮新增）**：上下文预算分段（实际 / 估算）、上下文来源、证据与验证、记忆引用、完成门禁、恢复通知的**用户可读、受权限约束的只读视图** | DT-02 设计（[COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md)）；`RC-NEW-03`/`RC-NEW-04` | Host v1 没有；Embedded 现有 Engine 读方法见 DT-02 §3 | HP-P3 `cognitive` 与 `check_evidence`（HP-18：Cognitive 权威在 Core；不传隐藏推理、provider echo、凭证、原始内部图） | 只用 Embedded 已有读方法，按能力显示，未知写未知 | DT-02 的 Host 迁移（不阻塞 DT-02 的 Embedded UI） |
| CORE-REQ-17 | **声明式 UI 贡献（本轮新增）**：同一 plugin 身份下的 commands / views / settings / status / timeline 声明，由 Core 给出 desired / observed 状态与禁用原因 | DT-06；HP-21 | HP-21 已冻结方向，契约未定义 | HP-P4 `plugin_management` | 侧栏只显示 Core 已报告的插件入口（`lib/plugins.ts`） | DT-06 |

`CORE-REQ-16`、`17` 是 Desktop 对 Core 已有阶段条目的**产品需求说明**，不是另一套 API 提议；字段、方法与错误码由 Core 在对应阶段定义。

## 3. Host 迁移项与 Core 契约的交接

M-01–M-15 的 Core 侧归属以 Core 补充 `CORE_2_0_INTEGRATION_PLAN_DELTA.md` 为准（未提交、待批准），逐项摘录与 Desktop 切片的对应见 [host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md)。

## 4. 维护规则

- 新需求先在这里登记（ID、来源、触发、Desktop 现在的做法），再到工作区 `TODO.md` 写一行指向本文；不再新开第四处。
- 状态只写核实过的事实：引用 Core 提交、报告或测试；"自验证""独立审核通过""已批准""已发布"四者分开写。
- Core 交付后由 Desktop 验收 UI 行为（HP-22/HP-23：Core 证明契约，Desktop 证明产品行为）。

## 5. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01 | 建立：合并 `CORE-REQ-01`–`15`，对到 Host 阶段；新增 `CORE-REQ-16`（认知投影）、`CORE-REQ-17`（声明式贡献） |
