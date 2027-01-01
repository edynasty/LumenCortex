# ADR-0030 Slice A 决策记录

记录人：Muse（指挥侧）。规则：指挥侧做出的规格/执行决策经 CodeBridge MCP 写入本文档，决策前先经 MCP 查代码与规格原文再定（2027-01-01 09:55 Owner 指令）。

## 2027-01-01 09:53 两条规格分歧裁决（Owner 批准）

背景：carbon 首轮审核 commit 37211d32，15 项 10 过 5 不过，另单列 2 条规格分歧。裁决依据 ADR-0030 §2.1 原文（第 65、72、74 行）与代码现状。

### A. 基线 Acceptance 判定位置与预算归属
- 决定：判定放 Prepare 阶段（Owner 批准前），结果作为审批材料呈现，按 (BaseOID, CheckSetDigest, ApprovalEpoch) 绑定缓存；不扣 verifyMs、不拦截派单。
- 结论过期/未判定：不拦截派单；终验 Acceptance 全绿且无 allowPrePassingAcceptance 标记时 Goal 不得自动完结。
- 理由：ADR 第 72 行明文「基线 Acceptance 只决定是否需要 allowPrePassingAcceptance，不能用其失败拦截派单」；verifyMs 定义（第 74 行）只覆盖 Guard 预检、预热、终验。原实现放派单预检并扣 verifyMs 为双重违例（carbon P0-07 子项）。
- 落地：astra 修复轮一并实现；ADR 双语补澄清句，不改语义；carbon 复审按此判定。

### B. AcceptanceChecks 下限
- 决定：允许 0（ADR 第 65 行每组 0..32，仅 GuardChecks 在 checks 写单 ≥1）。审批界面 Acceptance=0 时显式提示「无业务验收判据」，Owner 知情批准。
- 母 Goal 是否必须 ≥1 留 Slice B/C 定（指挥侧倾向必须，子工单可为 0）。
- 理由：强制 ≥1 逼 Owner 编造假业务判据，假证明比无证明更危险；纯工程单 Guard 全绿即完成合理。
- 落地：同上。

## 指挥规则备忘
- 给 agent 的指挥提示词一律英文 + Owner 模板（Mandate/Outcome/Autonomy/Evidence/Falsifiable Constraints/Backpressure/Self-Review）；Owner 硬边界（不 push/merge、额度护栏、不动主检出与他人会话、破坏性操作需批准）为 immovable external limit。
- 分工：astra 主实现（max，不开 fast），carbon 只读审核，neon 轻量明确只读任务。

## 2027-01-01 12:45 追认两项增补契约（Owner 批准）
Slice B 实现新增 goal.createDelivery 与 worktrees.pendingApply，Host 1.22 方法数 6→8。carbon 裁定机制合理安全、不计 FAIL，但属公开契约面扩展、合入后 host-api-v1.22.json 永久冻结。Owner 追认保留，ADR §4.3 双语回填两行，随 Slice C 首个里程碑提交。理由：两方法为发布流程必要入口（创建交付、查待应用），冻结前补规格优于事后补丁版。
