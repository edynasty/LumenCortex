import { museCopy as t } from "./copy";

const states: Record<string, string> = {
  delivering: "投递中", retry_wait: "等待自动重试", delivery_unknown: "投递结果未知", accepted: "接收方已接受",
  permanent_failure: "投递失败，不再自动重试", unavailable: "渠道不可用", suppressed: "已停止投递", exhausted: "自动重试已用尽",
};
const events: Record<string, string> = {
  "channel.test": "渠道测试", "card.pending": "有待办需答复", "card.expired": "待办已过期",
  "routine.proposed": "例行任务待评审", "routine.enabled": "例行任务已启用", "routine.blocked": "例行任务已阻断",
  "routine.revoked": "例行任务已撤销", "goal.completed": "目标已完成", "goal.blocked": "目标已阻断",
  "goal.stalled": "目标进展停滞", "goal.budget_exhausted": "目标预算已用尽", "goal.reconciliation_required": "目标需要核对",
};
const reasons: Record<string, string> = {
  credential_unavailable: "请检查本机服务的签名密钥环境变量和密钥长度。", credential_refused: "接收方拒绝了凭据。",
  invalid_notification: "通知无效", invalid_endpoint: "地址无效", destination_refused: "目标地址不符合安全要求",
  certificate_invalid: "证书无效", possibly_sent: "通知可能已发出，请先向接收方核对。", connect_failed: "连接失败",
  accepted_by_webhook: "Webhook 已接受请求", accepted_by_os: "系统已接受请求", redirect_refused: "不允许重定向",
  rate_limited: "接收方限制了请求频率", remote_unavailable: "接收方暂不可用", request_refused: "接收方拒绝了请求",
  no_user_session: "没有可用的桌面会话", backend_unavailable: "系统通知服务不可用", unsupported: "当前系统不支持通知",
  permission_denied: "系统拒绝了通知权限", authority_changed: "授权已变化", channel_changed: "渠道已变化",
  binding_changed: "工作区绑定已变化", session_fenced: "会话已不可用", card_changed: "待办已变化", routine_changed: "例行任务已变化",
  goal_changed: "目标已变化", source_changed: "通知来源已变化", ttl: "已超过投递期限", manual_retry: "手动重试",
};

export const notificationCopy = {
  channels: "通知渠道", queue: "投递队列", detail: "投递详情", channelId: "渠道 ID", kind: "渠道类型", deliveryId: "投递 ID", eventId: "事件 ID",
  newChannel: "新建渠道", edit: "重新配置", save: "保存并启用", system: "系统通知", webhook: "HTTPS Webhook",
  hint: "通知只包含事件摘要，不包含对话或任务正文。每个助手最多配置 16 个渠道。",
  replace: "保存会替换原配置并启用渠道，旧版本中等待投递的通知会停止投递。原地址和变量名不会回显。",
  stale: "渠道版本已变化。请核对下方的最新记录，取消本次编辑后重新配置。",
  endpoint: "公网 HTTPS 地址", env: "签名密钥环境变量名", example: "https://alerts.example/notify", envExample: "LCX_NOTIFY_ALERTS",
  secretHint: "只填写以 LCX_NOTIFY_ 开头的变量名。请在本机服务的环境中设置至少 32 字节的密钥，不要在此输入密钥或带凭据的地址。",
  badId: "渠道 ID 需为 1–128 个英文字母、数字、点、下划线、冒号或短横线。",
  badEndpoint: "请使用公网 HTTPS 地址，不含账号、密码、查询参数或片段。路径最多 8 段，每段以小写字母开头，限 24 个小写字母、数字或短横线。",
  badEnv: "请输入 LCX_NOTIFY_ 加 1–64 个大写字母、数字或下划线，后缀以大写字母开头。",
  test: "发送测试通知", disable: "停用渠道", retry: "重试投递", due: "计划投递时间", reclaim: "投递占用到期时间",
  testConfirm: (id: string) => `确认通过「${id}」投递一条真实的测试通知？加入队列不代表已送达。`,
  disableConfirm: (id: string) => `停用「${id}」会停止该渠道中等待投递的通知，不会撤回已发出的通知。确认停用？`,
  retryConfirm: (id: string) => `确认重试投递 ${id}？请先核对接收方，避免重复通知。重试不会重新执行业务。`,
  queued: "投递请求已入队，不代表已送达。请查看最新投递状态。", exhausted: "已达到 7 次投递上限。",
  state: (value: string) => states[value] ?? t.state(value), event: (kind: string) => events[kind] ?? kind,
  reason: (reason?: string) => reason ? reasons[reason] ?? reason : undefined,
};
