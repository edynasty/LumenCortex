# Finding 处置 · Round 5 定向整改（Opus）

Finding Owner：Opus（同时是这两项 Finding 的发现者）。下表状态全部是实施者自验，独立 PASS 须由其他审核者给出。

| Finding | 级别 | 状态 | 修复提交 | 红（基线 975a1a51） | 绿（候选 3170af81） | 回签条件 |
|---|---|---|---|---|---|---|
| `OPUS-R5-D01` Delete 保留分支时，检查后出现的被忽略文件被删除 | P1 | `DESKTOP_FIXED_RESIDUAL_CORE_CR19`：Desktop 可控部分已修复；重读到 Core 加锁之间的窗口仍会丢数据，归 CR-19 | `92658142` | 原 Opus 探针 1 项失败（`.env` 被删，派发 1 次） | 原探针 4/4；`TestR5DeleteRefusesIgnoredFileSeenByRereadBeforeDispatch` 等 4 项 Go 测试；对话框重读顺序与重读失败测试 | 独立审核者确认：重读观察到漂移时确认作废且 0 次派发；未变时合法 Delete 仍成功；重读开始早于确认签发时不计入；Delete 不直连 Engine。残留窗口不在 Desktop 回签范围内 |
| `OPUS-R5-A01` Stop 后完整快照被单行补丁作废，线程显示仍在运行 | P2 | `FIXED_PENDING_INDEPENDENT_REVIEW` | `87379aea` | 原 Opus 探针 2 项失败（`activeRuns` 停在 `[r1]`），对照 1 项通过 | 原探针 3/3；`useWorkspaceController.a01.test.ts` 3 项；`useWorkspaceProjection.r5.test.ts` 2 项 | 独立审核者确认：迟到快照被安装且其后提交的补丁重新叠加；已删行不复活；行冲突按 Core `updatedAt`；64 个补丁上限与快照下限；owner 切换与旧 owner 读取仍被拒绝 |

## 原样探针中的失败（不计 PASS）

| 探针 | 失败项 | 基线是否同样失败 | 原因 |
|---|---|---|---|
| `hub-round4.review.test.ts` | 字符串 `NOT_SUPPORTED` 的旧接口断言 | 是 | Round 5 改为结构化拒绝（Opus Round 5 审核已核实安全不变量保留） |
| `delete-round4.review.go.txt` 第 30 行 | 裸 `ErrDeleteTargetStale` 的旧接口断言 | 是 | Round 5 改为 typed `stale` 拒绝（同上） |
| `delete-round4.review.go.txt` 第 37 行 | 单次检查后直接删除应到达授权边界 | 否，本轮新增 | D01 协议变化：凭证须经重读验证。同一场景加重读后恰好一次到达边界（`TestR5DeleteRefusesChangedCheckoutBeforeDispatch`） |

## Core 阻塞（保持）

- `DT04-CR-19`（Gate A）：破坏性目标身份的原子前提。本轮补充证据见 `CORE_CR19_SUPPLEMENTAL_EVIDENCE.md`，新增验收条件：KeepBranch 与默认清理也要在 Core 自身租约内比较确认时的 HEAD 与状态摘要（含 ignored 条目），不能只比较 Discard。
- `DT04-CR-18`（Gate B）：Scheduler 候选启动副作用，本轮未涉及。

## 观察项

`NEON-R5-OBS-01/02/03` 维持非阻塞观察项，不在本轮实施范围内。
