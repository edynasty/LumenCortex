# 文档包验证说明

本文件描述设计资料的验证范围，不是 Core、Daemon 或 Desktop 生产验收。执行脚本为 [validate_design.py](validate_design.py)。

## 已完成的检查

- 24项HP决策的必需字段、唯一ID、唯一推荐和依赖引用；依赖图无环。
- 4项Owner frontier与机器版/文字版对应；未设置生产实施授权。
- 24个HP-G门禁完整编号，标为未来正式验收；未借用已有SR/R/FI编号。
- Markdown本地链接目标存在，JSON文件及API事件JSON示例可解析。
- Core/两个Desktop分支的60个源码条目绑定完整commit和原生字节摘要；收集过程对60个Git blob重算一致。索引不声称逐行全审。
- 两份上游索引的106个源码摘要固定revision；其余OMP/Claude/IPC研究以固定源码链接和符号作索引。
- IPC实验归档源码摘要与实际执行记录相符；7项断言通过。实验不替代Core集成或平台安全验证。
- 5份Mermaid源图从主设计代码块派生，存放 `diagrams/`；主文档为描述权威。图已做结构人工检查，未把自动渲染当成运行时验收。
- SHA256SUMS覆盖包内所有文件（不包含清单自身）；写入Mac后再次检查相同摘要及文档校验。

## 保存边界

目标为Core RC3的独立文档worktree：

`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-host-platform-design/docs/reports/host-platform-20261201/`

分支 `docs/core-host-platform-20261201`。仅报告目录及现有报告索引修改；生产代码、go.mod、已冻结ADR、Core/桌面现有工作区均不修改。没有git commit/push/merge/tag。原Core AGENTS.md内容摘要应保持 `84bb06cd73eb37997966e2d2e3cb8e8b181b27f97ff367d209f327bee818d1a0`。

本包生成后的校验回执由工具实际输出，最终交付说明给出结果。文件保存成功与摘要匹配不代表方案已获Owner裁决，状态仍为OWNER_DECISION_PENDING。

## 未执行

24项新Host正式门禁、Core生产实现、真实Core/IPC整合、Windows Named Pipe运行、当前Desktop native行为、上游全量测试、重复RC3 L4、TB2、付费Provider及发布均未执行。已有Core/CI/交割证据仅继承，不冒充本轮重跑。

