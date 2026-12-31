import type { AppAPI } from "../lib/bridge";
import type { BotView, CardView, DispatchView, GoalView, RoutineView } from "../lib/muse-types";

// Visual QA data only. Production builds do not import the visual entry.
export function museFixture(): Pick<AppAPI, "GetMuseAccess" | "MuseCall"> {
  const bot: BotView = { botId: "muse", enabled: true, displayName: "Muse · 界面测试", state: "ready", agent: "default", revision: 2 };
  const deadlineMs = Date.now() + 3600000;
  const acceptance = { requiredKeys: ["summary"] };
  const limits = { maxAttempts: 3, maxRequests: 12, maxTools: 8, maxActiveMs: 300000, deadlineMs };
  const goal: GoalView = {
    botId: bot.botId, goalId: "release-check", controlSessionId: "control", mode: "continuous", objective: "检查发布前的变更，汇总需要复核的文件。",
    desired: "active", state: "waiting_dispatch", revision: 3, fence: 1, specDigest: "test-goal", policyRevision: 1, enabled: true, acceptance,
    budget: { limits, attempts: 1, requests: 2, tools: 1, activeMs: 7300, unknownRequests: 0, unknownMs: 0, reservedRequests: 2, reservedTools: 2, reservedMs: 60000 },
  };
  const job: DispatchView = { dispatchId: "dispatch-review", goalId: goal.goalId, orderId: "order-review", harness: "lcx", state: "running", controlRevision: 1, startedMs: deadlineMs - 3600000, deadlineMs, bindingId: "backend" };
  const card: CardView = { botId: bot.botId, sessionId: "session", id: "decision", expiresMs: deadlineMs, revision: 1, state: "pending", digest: "test-decision",
    spec: { title: "选择报告范围", message: "本次检查需要包含哪些项目？", kind: "choice", options: [{ id: "selected", label: "仅已选项目" }, { id: "all", label: "全部已绑定项目" }], expiresInSeconds: 3600 } };
  const routine: RoutineView = { botId: bot.botId, id: "daily-review", state: "proposed", digest: "test-proposal", revision: 1, sessionId: "session",
    spec: { title: "每日检查", objective: "汇总当天需要复核的变更。", trigger: { kind: "interval", intervalSeconds: 86400 }, mode: "watch", limits, acceptance, discovery: false, requestedTools: [] } };
  const blockedChat = { chatId: "side_archived", title: "上次复盘", bindingId: "old", bindingState: "blocked", revision: 2, archived: false };
  return {
    GetMuseAccess: async () => ({ generation: "visual", namespace: "preview", version: "1.20", clientId: "desktop-preview", missing: new URLSearchParams(location.search).has("muse") ? {} : { BotList: ["bot.inspect.v1"] } }),
    MuseCall: async request => {
      switch (request.operation) {
        case "BotList": return { data: { bots: [bot] } };
        case "BotChatList": return { data: { busy: false, chats: [{ chatId: "main", title: "Main", revision: 1, archived: false }, blockedChat] } };
        case "BotChatHistory": return request.body.chatId === blockedChat.chatId ? { data: { chat: blockedChat, messages: [] } } : { data: { chat: { chatId: "main", title: "Main", revision: 1, archived: false, state: "awaiting_card" }, messages: [
          { seq: 1, role: "user", text: "整理一份发布前的检查报告。" },
          { seq: 2, role: "assistant", text: "先确认检查范围，再汇总需要复核的文件。", tool: "show_card", cardId: card.id },
        ] } };
        case "BotSoulGet": return { data: { digest: "test-soul", content: "用简短的中文说明需要复核的变更。" } };
        case "BotSkillList": return { data: { skills: [] } };
        case "CardGet": return { data: card };
        case "RoutineGet": return { data: routine };
        case "NotificationChannels": return { data: { channels: [{ id: "local", kind: "system", state: "enabled", revision: 1 }] } };
        case "NotificationList": return { data: { deliveries: [{ id: "summary", kind: "system", channelId: "local", eventId: "weekly", state: "failed", revision: 1, attempts: 1, dueMs: deadlineMs }] } };
        case "BotBindingList": return { data: { bindings: [{ botId: bot.botId, bindingId: "backend", workspaceId: "api", state: "active" }] } };
        case "Workspaces": return { data: [{ id: "api", name: "API", state: "ready", trusted: true }] };
        case "BotMemoryGet": return { data: { revision: 1, digest: "test-memory", content: "偏好中文报告。" } };
        case "GoalList": return { data: { goals: [goal] } };
        case "GoalGet": return { data: goal };
        case "GoalDecisions": return { data: { attempts: [] } };
        case "DispatchList": return { data: { items: [job] } };
        case "DispatchGet": return { data: job };
        case "DispatchHistory": return { data: { events: [{ state: job.state, atMs: job.startedMs, revision: 1 }] } };
        case "DispatchWorkOrder": return { data: { orders: [] } };
        case "BotWorkspaceList": return { data: { items: [{ bindingId: "backend", workspaceId: "api", availability: "ready", allowedHarnesses: [] }] } };
        case "CardList": return { data: { cards: [card] } };
        case "RoutineProposals": return { data: { routines: [routine] } };
        case "RoutineList": return { data: { routines: [] } };
        default: throw new Error("Visual preview is read-only");
      }
    },
  };
}
