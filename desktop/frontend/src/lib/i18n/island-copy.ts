/*
 * The words of the Dynamic Island, which the app draws natively at the top of the screen (island.go).
 * Go holds no copy: the window sends these with ConfigureIsland and Go fills in "{n}" and "{version}".
 */
import { copy, type Locale } from "./app-copy";
import { kindLabel } from "../session-status";
import { knownTools, toolVerb } from "../tool-verbs";
import type { IslandConfig } from "../../types";

const LABELS: Record<Locale, IslandConfig["labels"]> = {
  "zh-CN": {
    empty: "还没有会话",
    emptyHint: "在 LumenCortex 开始新会话，进度会显示在这里。",
    newChat: "新会话",
    openApp: "打开 LumenCortex",
    updateBadge: "可以更新",
    updateTitle: "LumenCortex {version} 已就绪",
    updateHint: "打开软件更新，安装并重启。",
    idle: "暂无活跃会话",
    running: "运行中",
    waiting: "等你批准",
    needs: "需要你批准才能继续",
    done: "已完成",
    failed: "失败",
    stopped: "已中断",
    writing: "正在输出",
    approve: "批准",
    approving: "正在批准",
    view: "查看",
    approveFailed: "批准失败",
    continueFailed: "已批准，但没能继续运行",
    noProject: "无项目",
    runningCount: "{n} 个运行中",
    waitingCount: "{n} 个等你批准",
    endedCount: "{n} 个已结束",
    more: "还有 {n} 个",
    now: "刚刚",
    minutes: "{n} 分钟",
    hours: "{n} 小时",
  },
  en: {
    empty: "No sessions yet",
    emptyHint: "Start a chat in LumenCortex to see its progress here.",
    newChat: "New chat",
    openApp: "Open LumenCortex",
    updateBadge: "Update available",
    updateTitle: "LumenCortex {version} is ready",
    updateHint: "Open Software Update to install and restart.",
    idle: "No active sessions",
    running: "Running",
    waiting: "Needs you",
    needs: "Needs your approval to go on",
    done: "Done",
    failed: "Failed",
    stopped: "Interrupted",
    writing: "Writing",
    approve: "Approve",
    approving: "Approving",
    view: "View",
    approveFailed: "Could not approve",
    continueFailed: "Approved, but the run did not go on",
    noProject: "No project",
    runningCount: "{n} running",
    waitingCount: "{n} need you",
    endedCount: "{n} ended",
    more: "{n} more",
    now: "Now",
    minutes: "{n} min",
    hours: "{n} h",
  },
};

/** Why a run ended, as Core names it. Another kind is only said to have failed or stopped. */
const CAUSES = [
  "cancelled", "max_steps", "empty_response", "output_limit", "provider:availability", "stale_run_recovered", "provider:auth",
  "provider:bad_request", "provider:capacity", "window_overflow", "transcript_unpaired", "config", "storage", "panic",
  "refusal", "resume_unsupported", "auth_required", "setup_required", "untrusted", "missing", "protocol_error",
];

export function islandWords(locale: Locale): Pick<IslandConfig, "labels" | "verbs" | "causes"> {
  return {
    labels: LABELS[locale],
    // "" is any tool without a name of its own here, an MCP server's say.
    verbs: Object.fromEntries(["", ...knownTools].map((tool) => [tool, toolVerb(tool, locale)])),
    causes: Object.fromEntries(CAUSES.map((kind) => [kind, kindLabel(copy[locale], kind)])),
  };
}
