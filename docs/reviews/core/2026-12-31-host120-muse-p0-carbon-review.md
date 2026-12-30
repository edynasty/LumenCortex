# Host API 1.20 与 Muse Slice A–D：Carbon 终审闭环（2026-12-31）

**状态：离线门禁全绿（0 P0 / 0 P1 / 0 P2），待原生 Wails 打包实机冒烟。** Carbon 对基线 `a9c71393` 之上 Host API 1.20 与 Muse Slice A–D 未提交工作区的三轮独立异构终审结论为 `PASS`。初审 7 项问题、实现侧 2 项自审补丁及二审 1 项增量问题（`P1-NEW-01`）均已闭合，契约冻结红线与 DT-08 零直连 Core 基线核验通过。本报告仅记录当前工作区离线审计与回归证据，不替代后续提交合流或原生打包后的实机验收。

## 范围与可复核对象

|对象|Git 标识与边界|
|---|---|
|主工作区基线|`a9c71393e8a118845671b5d2f233c4801bbe9900`（`main`）|
|审计工作区规模|归档前共 95 个文件：77 个已跟踪修改文件（`+3535 / -499`）+ 18 个未跟踪新文件|
|Host API 契约增量|新增 `hostapi/schema/host-api-v1.20.json`（12 个个人助手/文档/技能/会话方法）；`v1.0`–`v1.19` 既有 schema 零修改|
|SQLite 迁移增量|新增 `internal/migrate/sql/0048_bot_chats.sql` 与 `down/0048_bot_chats.down.sql`；`0043` / `0046` 既有迁移零修改|
|Core 审计域|持久主对话/侧聊生命周期与 WAL 隐私删除（`internal/session/`、`internal/daemon/`）、`SOUL.md` 与 `skills/<name>/SKILL.md` 文件安全与每 Run 快照（`internal/bot/`、`internal/skills/`、`internal/diag/`）|
|Desktop 审计域|Muse Slice A–D 前后端交互闭环（`desktop/internal/backend/muse.go`、`desktop/frontend/src/components/muse/`）与 Host 调用图静态门禁（`desktop/host_allowlist_test.go`）|
|审计闭环轨迹|一审（检出 `P0-01`..`P3-02` 共 7 项）→ 修复 + 2 项自审补丁 → 二审（核销 6 项，检出 `P1-NEW-01`）→ 三审定点复核通过（`PASS`）|

## 初审、自审与二审修复证据

|编号|修复位置与约束|离线证据|
|---|---|---|
|P0-01|`internal/session/sentinel_card.go`（同步更新 `docs/adr/0029-managed-bots-and-continuous-goals*.md`、`docs/agent-runtime*.md`）：`withinCardLimit` 对直连回合（`goal_id IS NULL`）通过 `bot_turn_limits` 关联根回合 `bot_turns.epoch`，将弹卡计数收敛至当前显式用户回合链（每用户回合最多 2 张且 0 拒绝；缺失限额行时 fail-closed），消除持久聊天跨多轮累计 8 张卡片后永久锁死。|`TestBotChatSentinelCardsResetAcrossExplicitUserTurns`、`TestCardDirectMissingRoot`、`TestCardGoalSessionPublicationLimit` 通过 `-race`。|
|P1-01|`internal/bot/memory.go`、`internal/bot/skills.go`、`internal/skills/skillmeta/metadata.go`：`SafeText` 接入 `diag.MaskEventText` 与环境变量引用分类；`loadSkill`（覆盖 `ReadSkill`、`ListSkills`、`WalkSkills`）及带 frontmatter 的 `SOUL.md` 在磁盘直读与 RPC 写入双入口统一执行 `SkillMetadata` YAML 解码后 `SafeText` 复验，阻断十六进制/Unicode 转义绕过。|`TestBotSafeTextRejectsEnvSecretReferencesAndEscapedFrontmatter`、`TestDocumentRejectsSensitiveDiskAndAPIContent` 通过 `-race`。|
|P1-02|`internal/session/goal_watch.go`、`goals.go`、`goal_attempt.go`、`goal_decision.go`、`goal_recovery.go`、`internal/migrate/sql/0048_bot_chats.sql`、`down/0048_bot_chats.down.sql`、`internal/daemon/bot_chats.go`：`checkWatchSource` 支持零回合 `bot_chats` 侧聊并在 `resume`/`claimGoal` 复验；`bot_watch_source_fenced` 触发器在删聊事务内将关联无绑定非终态 Watch Goal 置为 `blocked`/`recovering` + `desired='paused'` + `reason='session_fenced'`（联动 `0046` `dispatch_goal_stop` 吊销执行授权）并取消未决事件；daemon 主动取消在途 Attempt，`finishGoal` 与崩溃重启 `RecoverGoals` 均优先按 `session_fenced` 收敛至 `blocked`，降级脚本完整清理触发器。|`TestGoalWatchZeroTurnSideChatAndDeleteFencesGoal`（含在途运行与崩溃恢复子场景）、`TestBotChatDeleteCancelsRunningWatchGoal`、`TestBotChatDowngradeGuard` 通过 `-race`。|
|P2-01|`internal/session/bot_chats.go`、`internal/daemon/bot_chats.go`、`desktop/frontend/src/components/muse/ChatPanel.tsx`：绑定失效（`bindingState="blocked"`）的侧聊保持列表可见及多客户端 Workspace Scope 隔离；`bot.chat.history` 扣留消息正文并返回空列表以避免报错锁死 UI，禁止继续发送与解档恢复，但允许归档及 `bot.chat.delete` 执行跨 WAL 重开的物理擦除。|`TestBotChatDeleteAllowedAfterBindingRevoked` 通过 `-race`；`MuseView.test.tsx` 验证失效绑定侧聊仅保留归档与隐私删除。|
|P2-02|`desktop/frontend/src/app/hooks/useWorkbenchRoute.ts`、`desktop/frontend/src/components/muse/MuseView.tsx`：引入 `onObjectiveConsumed` 单次消费回调，仅在首次就绪且无 `pending` 回执时注入目标草稿，消除 `CONNECTION_CHANGED` 或 `access.generation` 轮换导致已关闭/已提交的 `GoalForm` 重复弹出。|`MuseView.test.tsx` 与 `useWorkbenchRoute.test.tsx` 验证连接抖动、权限代次变更与回执结算期间仅消费一次。|
|P3-01|`desktop/host_allowlist_test.go`、`desktop/docs/desktop-2.0/host-integration/direct-allowlist.json`：调用图扫描扩展覆盖 `ast.Preorder` 标识符引用与 `info.InitOrder` 包级变量初始化表（捕获 `var museOperations` 操作分发表），`MuseCall` 与 `GetMuseAccess` 基线由 `3` 项刷新为完整可达的 `87` 项 `hostCalls`，`coreCalls` 保持 `0`。|`TestHostCallGraphOperationTable`、`TestHostDirectAllowlist`、`TestHostBaselineMatchesApprovedSnapshot` 通过 `-race`。|
|P3-02|`desktop/frontend/src/components/muse/NotificationsPanel.tsx`：前端 `publicIPv4` / `publicIPv6` / `validEndpoint` 补齐保留段、运营商级 NAT、基准测试段、文档地址、NAT64/TEREDO/ORCHIDv2 及 IPv4-mapped IPv6 等特殊地址拦截，与后端 `internal/notify/transport.go` 严密对齐。|`NotificationsPanel.test.tsx`（31 项用例）覆盖特殊 IPv4/IPv6 字面量、HTTPS 约束、`revision` 与 `LCX_NOTIFY_*` 校验。|
|自审补丁-01|`internal/bot/memory.go`：豁免精确的工作目录引用 `$PWD`、`${PWD}`、`$OLDPWD` 与 `${OLDPWD}`，同时维持对 `PWD=...` 等密码赋值语句的拦截。|`TestBotSafeTextRejectsEnvSecretReferencesAndEscapedFrontmatter` 验证安全模板读写与目录引用往返。|
|自审补丁-02|`desktop/frontend/src/app/workspace-route.ts`、`useWorkbenchRoute.ts`、`WorkspaceView.tsx`、`MuseView.tsx`：目标交接携带单调递增 `handoff` 序号并按序号核销，支持 Muse 标签页已打开时的二次目标交接且不误清更新的交接请求。|`MuseView.test.tsx`（`accepts a second goal handoff while Muse remains open`）与 `useWorkbenchRoute.test.tsx` 通过。|
|P1-NEW-01|`internal/diag/redact.go`、`internal/bot/memory.go`：`secretSuffixes` 纳入 `"pwd"`（排除 POSIX `"oldpwd"`），覆盖 `DB_PWD`、`ADMIN_PWD`、`MYSQL_PWD` 等后缀键；`hasSecretReference` 强制 `PWD`/`OLDPWD` 仅在裸 `$VAR` 或紧邻 `}` 闭合的 `${VAR}` 时豁免，并扫描 `${...}` 展开修饰符/默认值及带 `_` 的裸敏感环境变量名。|`TestIsSecretKeyPasswordSuffix` 与 `TestBotSafeTextRejectsEnvSecretReferencesAndEscapedFrontmatter` 覆盖 `$DB_PWD`、`$ADMIN_PWD`、`$PWD_TOKEN`、`${PWD-...}`、`${!OPENAI_API_KEY}`、`os.Getenv("OPENAI_API_KEY")` 拦截及 `${WORKSPACE:-.}`、`max_tokens`、`pwd_dir` 放行。|

## 契约边界、静态基线与验证边界

- **契约冻结与回执零明文**：`hostapi/schema/host-api-v1.0.json` 至 `v1.19.json` 及 `0043` / `0046` 迁移脚本零改动；协商版本低于 `1.20` 的客户端调用 12 个新方法均被拦截。`bot.soul.update`、`bot.skill.put`、`bot.chat.send` 写入全局持久回执时仅保存意图哈希摘要，零正文落盘；`bot.chat.delete` 在预检、执行与回执重读三处一致要求 `Interact + MemoryRead + Manage`。`0048_bot_chats.down.sql` 在存在任何活跃/归档聊天或持久聊天回合时拒绝有损降级。
- **DT-08 零直连 Core 基线**：`desktop/internal/backend/muse.go` 全部操作经 `hostclient` 转发；升级包级操作表追踪后，`desktop/docs/desktop-2.0/host-integration/direct-allowlist.json` 记录 `MuseCall` 与 `GetMuseAccess` 各 `87` 项 `hostCalls`、`0` 项 `coreCalls`。
- **离线实跑回归证据（全程 `GOWORK=off CGO_ENABLED=1`）**：
  - Core `-race`：`go test -race -count=1 ./internal/diag ./internal/bot ./internal/skills/... ./hostapi`、`go test -race ./internal/migrate`、`go test -race ./internal/session -run '^Test(BotChat|BotTurn|Card|Sentinel|GoalWatch)'`、`go test -race ./internal/daemon -run '^TestBot(Chat|Personal|Documents|Turn|Sentinel|Resident)'` 全部通过。
  - Desktop Go `-race`：`go test -race ./desktop -run '^Test(HostCallGraphOperationTable|HostDirectAllowlist|HostBaseline)'`、`go test -race ./desktop/internal/backend -run '^TestMuse'` 全部通过。
  - Desktop Frontend：`npx tsc --noEmit` 零错误；`npx vitest run`（`MuseView.test.tsx`、`GoalPanel.test.tsx`、`IdentityPanel.test.tsx`、`NotificationsPanel.test.tsx`、`PageBar.test.tsx`、`useWorkbenchRoute.test.tsx` 共 6 份测试文件、83 项用例）全部通过。
- **待实机验收边界**：本轮终审不包含真实付费模型端到端对话、生产环境外部 Webhook 投递、发布签名或原生 Wails 打包 `.app` 窗口实机冒烟测试；前端单测与离线契约门禁不替代原生窗口手工验收。
