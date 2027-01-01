# Host 边界

Host 是运行 LumenCortex 的宿主程序。它负责提供模型、工具、权限、文件系统、进程和外部服务等真实能力。

Core 不应假定模型可以直接访问宿主资源；所有外部能力都必须通过 Host 明确提供的接口。

## 可验证的原生工单（仅 daemon，Host 1.21）

Slice A 已随 0051 实现。入口为 `goal.createV2`、`goal.getV2`、`goal.budget.getV2` 和 `bot.dispatch.{prepareOrderV2,workOrderV2,authorizeV2,startV2,revokeV2,evidenceV2}`。复读冻结工单后按修订号和摘要批准。执行要求执行意图；撤权要求派活控制权，不要求执行权。查看结果或回放回执不能启动 Worker。候选引用不代表可以发布或改动主检出。

## 人工交付与显式应用（Host 1.22）

创建时用 `goal.createDelivery` 选择交付模式，复用 1.21 的 checks 请求；`goal.createV2` 原义不变。Goal 处于 `waiting_publish` 时，用 `bot.dispatch.merges`（详情）查看待批提交与当前预期引用值。`bot.dispatch.merge`（执行及意图）批准，`bot.dispatch.cancelMerge`（控制）止损，`bot.dispatch.resolveMerge`（核销）按指定 fence 和证据摘要核实结果。止损、核销都不要求执行权。发布不写主检出。

实时 `worktree.reconciliation_required` 仅通知刷新，不携带证明。重连后用只读 `worktrees.pendingApply` 找回本主体未决的 namespace、命令 ID、状态、交付 OID 和证明摘要，不重试写操作。原 namespace 必须通过历史连续性验证。

`worktrees.pendingApply`、`worktrees.verifyAndApply` 与 `worktrees.resolveApply` 均要求当前附着、工作树管理和 Git 写权限。逐次确认确切交付 OID、分支与旧 HEAD。遇 `partial` 或 `outcome_unknown` 先检查原检出。核销使用原 namespace、命令 ID、状态、证明摘要及不同的核销命令 ID，不执行 Git、不占用新回执名额。

## 单槽委托（Host 1.23）

`bot.delegation.prepare / list / authorize / revoke` 分别要求 Exec、Detail、Exec、Control。批准前复读修订、摘要、基线和外部路由。活跃信封本身不启动模型；1.23 客户端另用 `goal.authorize` 启动有信封的连续 V2 Goal。暂停期间不准入新单；1.23 客户端显式调用 `goal.resume` 时重验信封，恢复原 Episode。`goal.budget.updateV2` 同时要求 Goal 管理与授权、原签约摘要、精确的新旧上限；冲突后重新读取修订。

`worktrees.dispatchHolds` 要求当前附着、工作区、守护进程分离、执行只读和工作树管理权限。`worktrees.resolveDispatchHold` 额外要求持久回执与派活核销，不要求 Git 写入或执行意图。人工确认进程树已停、检出已清理且外部会话关闭后，才提交列出的 fence 和摘要。`hub.respawnDriftedTask` 除附着命令权限外还要求父会话、Hub 控制与查看、会话读写及启动权限，核对父任务状态版本、原子会话、单元和契约版本。

## 派活批次（Host 1.24）

`bot.dispatch.startBatch` 是要求命令 ID 的全局 Exec 命令。`DispatchStartBatchRequest` 绑定 `botId`、`bindingId` 与 1–8 个互异的 `slots`（`slotNo` 为 1–8，另含 `orderId`、`expectedRevision`、`expectedDigest`）。涉及 OMP 时设置 `external`，守护进程核对实际执行器与外部权限。`DispatchBatchResult` 重放原始入队的 `batchId` 和槽位到派活 ID 的映射，不代表执行结果。单槽止损沿用派活控制；整体撤权沿用 Goal 或信封控制。旧客户端仍可单单派活。

## 工位（Host 1.25）

`bot.roster.appoint`、`clone`、`update`、`archive` 需要 Exec 与持久化命令 ID，重试原 ID 返回原回执。克隆只复制配置，不复制历史或授权。涉及既有工位时核对 `expectedRevision`。`bot.roster.list` 需要 Detail，只分页读取获权绑定。仅 1.25 客户端可批准管理工位或非禁用认知上限。

`checks` 审批向 Owner 展示 `OrderReceiptV2.baselineStatus` 和 `WorkOrderV2.baselineAcceptance` 完整判定（`green`、`not_green` 或 `unknown`，附 `baseOid`、`checkSetDigest`、`approvalEpoch`）。这些是返回字段，不能由客户端自报。`noBusinessAcceptanceCriterion` 为真时改为明确提示**无业务验收判据**，此时没有基线判定，也没有 Acceptance 证书。

## 私有助手与对话（仅 daemon，Host 1.20）

- `lcx bot soul get BOT` / `update BOT --file PATH --expect-digest DIGEST` 管理 `SOUL.md`（8 KiB）。`lcx bot skill list BOT`、`get BOT NAME`、`put BOT NAME --file PATH (--create | --expect-digest DIGEST)`、`delete BOT NAME --expect-digest DIGEST` 只管理 Home 内的 `skills/NAME/SKILL.md`（128 KiB）。`bot.soul.get/update` 与 `bot.skill.list/get/put/delete` 沿用 `bot.memory.read.v1` / `bot.memory.write.v1`。新建技能用显式空摘要；更新和删除必须匹配当前 SHA-256。内容是私有文本，不授予工具、脚本或工作区权限，后台不会替用户写入身份和记忆。
- `bot.chat.list/history/create/send/archive/delete` 需要 `bot.interact.v1` 与 `bot.memory.read.v1`；删除还需 `bot.manage.v1`。主对话 `main` 首次发言时建立，不可归档或删除。侧聊在创建时固定可选绑定；先归档，再按最新版本删除，清理遵守 Session 隐私围栏。历史只提供可见对话与公开工具摘要，卡片与例行任务链接受各自的读取权限约束。
- `bot.chat.list` 每页均用 `busy` 表示 Home 的唯一执行槽是否被占用，包括待准入回合和已预留的目标或例行任务尝试。仅显式 `false` 表示空闲，旧版 1.20 daemon 缺少该字段时忙闲未知。只有已准入且可见的持久对话才返回 `runningChat`，不受当前分页限制；其他工作只报告忙闲。等待答卡本身不占 Home 执行槽，发送仍需通过当前对话的准入检查。
- 保留 1.15 单轮接口。长回合断线后用原命令地址核对回执，再读对话历史；不要换命令 ID 重发。持续任务先创建草稿，复核契约后由所有者显式开启持续模式并授权。通知中心沿用 1.17，Webhook 只接收 `LCX_NOTIFY_*` 环境变量名，密钥留在 daemon。

## 受管 Goal 控制（仅 daemon，Host 1.16）

用启用 Bot 的签发者执行 `lcx goal help`。`create` 保存含验收与上限的草稿，`authorize` 才启动。`status`、`attempts`、`decisions`、`evidence`、`budget`、`effects` 用 `goal.inspect.v1` 查当前事实。暂停、恢复、取消、调整会话开关、增加预算、核对副作用均使用最新 Goal 修订。开启或加额不会启动。管理需 `goal.manage.v1`，授权和恢复还需 `goal.authorize.v1`、交互和 Memory 读取权。断连重试须复用命名空间、命令 ID 与参数；结果未知时先核对，不换 ID 重发。全局回执不含提示和回答。旧客户端不新增授权。

## Sentinel（仅 daemon，Host 1.17）

以启用 Bot 的签发者使用 `lcx card help`、`lcx routine help`、`lcx notification help`。旧客户端不增加权限。回答前查验卡片内容、动作、修订与摘要；`decision` 返回消费状态和直接会话续跑的 `continuationTurnId`。先看 `routine proposal` 再 `approve`，复核新修订后另行 `enable`。实质变化需要新提议。回执、执行、验收、投递是不同事实。断线重试须复用命名空间、命令 ID 和原参数。

渠道默认关闭。`system` 使用本机 macOS 或 Linux 通知服务。`webhook` 仅用公开 HTTPS 地址和非敏感简短路径，禁止凭证、查询参数、片段、跳转和代理。`--secret-env` 仅填符合 `LCX_NOTIFY_[A-Z][A-Z0-9_]{0,63}` 的 daemon 环境变量名，值至少 32 字节，命令行不传密钥。签名 JSON POST 仅含 `schemaVersion`（1）、`eventId`、`deliveryId`、`type`、`occurredAt`、`expiresAt`。核验 `LumenCortex-Signature`：`v1=` 加 HMAC-SHA256 小写十六进制，签名输入为 `v1\n` + `LumenCortex-Timestamp`（Unix 秒）+ `\n` + `LumenCortex-Delivery-Id` + `\n` + 原始正文。校验时效并按 `Idempotency-Key`（投递 ID）去重。2xx 只表示渠道接受，响应不能批准任何动作。

## 跨工作区控制（仅 daemon，Host 1.18）

`lcx dispatch --help` 列出 18 项操作，`--request -` 从标准输入读取一个 JSON 对象。`workspaces` 只列可见绑定，不授予执行；`harnesses` 不启动进程，`probe` 可启动 OMP，只确认本次探测的模型和模式。`prepare` 冻结工单，`authorize` 按原版本和摘要授权，`start` 使用原绑定及工单引用。`ready_only` 要求工作区已打开；`managed` 允许按原身份私下激活。指定 `harness` 必须与授权的 `lcx` 或 `omp` 一致。原生插话先用 `instruction` 提交，再以引用 `steer`。`cancel` 不是清理完成的证据，`resolve` 不能重放或授权执行。

Desktop 的全局 Muse 通过认证控制连接上的 `GetMuseAccess` 和 `MuseCall` 工作，无须先打开项目。默认授权不含私有管理；连接或有效能力改变时原视图失效。持久命令响应丢失时只按原命名空间及命令 ID 核对，不重发实时权限。OMP 授权绑定一次性权限 ID、Run、epoch 与 Fence，不是持久化卡片。

## Host 负责什么

- 提供模型请求和响应。
- 决定工作区和项目身份。
- 配置工具权限和人工批准。
- 启动受管理的 Shell、Eval、DAP 和 MCP 进程。
- 执行获准的检查并返回真实结果。
- 提供取消、超时和资源限制。
- 管理 Desktop 与 Core 之间的交互。

## Core 负责什么

- 验证请求身份和当前 Session/Run。
- 检查权限和工作区范围。
- 约束工具参数和状态变化。
- 记录来源、执行结果和生命周期事件。
- 执行隐私隔离、事务和恢复规则。
- 拒绝没有明确授权的操作。

## 重要边界

模型输出不是 Host 证据。模型不能自己声明文件已经写入、检查已经通过或任务已经完成。

Host 也不能绕过 Core 的权限、来源和状态规则，直接写入权威认知状态。

具体 API 和配置以当前 Go 接口及对应组件文档为准。
