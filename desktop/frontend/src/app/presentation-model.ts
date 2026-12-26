import type { SidebarGroup } from "../components/sidebar/Sidebar";
import { listedAtTop, needsYouRank } from "../components/sessions/sessions-model";
import { sessionRuntime } from "../lib/session-runtime";
import { attentionTone as phaseTone, phaseFolder, sessionPhase, type SessionPhase } from "../lib/session-phase";
import { sessionUI } from "../lib/session-ui";
import type { ComponentProps } from "react";
import type { ThreadWorkspace } from "../components/thread/ThreadWorkspace";
import type { AppCopy } from "../lib/i18n/app-copy";
import type { Session } from "../types";

export type SessionStatusLabels = {
  active: string;
  created: string;
  completed: string;
  interrupted: string;
  waiting: string;
  runningElsewhere: string;
  unknown: string;
  failed: string;
};

type SidebarLabels = SessionStatusLabels & {
  runningThreads: string;
  attentionThreads: string;
  pinnedThreads: string;
  recentThreads: string;
  archivedThreads: string;
  sessionsInParent: (title: string) => string;
};

type SidebarGroupsInput = {
  sessions: Session[];
  activeRunIds: Set<string>;
  workspace: string;
  labels: SidebarLabels;
};

// The label of a phase (module-2-agents DESIGN §2); a status this build does not know is shown as stored.
export function phaseLabel(labels: SessionStatusLabels, phase: SessionPhase, status?: string): string {
  switch (phase) {
    case "running": return labels.active;
    case "elsewhere": return labels.runningElsewhere;
    case "gate": return labels.waiting;
    case "failed": return labels.failed;
    case "interrupted": return labels.interrupted;
    case "created": return labels.created;
    case "completed": return labels.completed;
    case "unknown": return status || labels.unknown;
  }
}

// The label comes from the durable status. `isRunning` means this process runs the
// session; a durably running session it does not run is running elsewhere.
export function sessionStatusLabel(labels: SessionStatusLabels, status?: string, isRunning = false): string {
  return phaseLabel(labels, sessionPhase(status, isRunning), status);
}

const updated = (session: Session) => Date.parse(session.updatedAt) || 0;
const byNeedsYou = (a: { rank: number; session: Session }, b: { rank: number; session: Session }) =>
  a.rank - b.rank || updated(b.session) - updated(a.session);

export function buildSidebarGroups({
  sessions,
  activeRunIds,
  workspace,
  labels,
}: SidebarGroupsInput): SidebarGroup[] {
  const runningThreads: SidebarGroup["sessions"] = [];
  const attentionThreads: (SidebarGroup["sessions"][number] & { rank: number })[] = [];
  const pinnedThreads: SidebarGroup["sessions"] = [];
  const recentThreads: SidebarGroup["sessions"] = [];
  const archivedThreads: SidebarGroup["sessions"] = [];

  const titles = new Map(sessions.map((session) => [session.id, sessionUI(session).title]));
  for (const session of sessions) {
    const ui = sessionUI(session);
    const active = activeRunIds.has(session.id);
    const phase = sessionPhase(session.status, active);
    const folder = phaseFolder(phase);
    // The All Sessions filing rule (sessions-model.listedAtTop, DESIGN §2): an archived child is listed in
    // the archive; any other child stays under its parent unless it needs you.
    if (!listedAtTop(ui.parentSessionId, folder, ui.archived)) continue;
    const parentTitle = ui.parentSessionId ? titles.get(ui.parentSessionId) : undefined;
    const attentionTone = phaseTone(phase);
    const thread = {
      session,
      runtime: sessionRuntime(session, workspace),
      title: ui.title,
      active,
      pinned: ui.pinned,
      archived: ui.archived,
      attentionTone,
      statusLabel: phaseLabel(labels, phase, session.status),
      ...(parentTitle ? { parent: labels.sessionsInParent(parentTitle) } : {}),
    };

    if (ui.archived) {
      archivedThreads.push(thread);
    } else if (folder === "running") {
      runningThreads.push(thread);
    } else if (folder === "attention") {
      attentionThreads.push({ ...thread, rank: needsYouRank(phase) });
    } else if (ui.pinned) {
      pinnedThreads.push(thread);
    } else {
      recentThreads.push(thread);
    }
  }

  return [
    // The inbox's order (needsYouEntries, CP-F12): waiting for approval, failed, interrupted; within one,
    // the most recently active first.
    { key: "attention", label: labels.attentionThreads, sessions: attentionThreads.sort(byNeedsYou).map(({ rank: _rank, ...thread }) => thread) },
    { key: "running", label: labels.runningThreads, sessions: runningThreads },
    { key: "pinned", label: labels.pinnedThreads, sessions: pinnedThreads },
    { key: "recent", label: labels.recentThreads, sessions: recentThreads },
    { key: "archived", label: labels.archivedThreads, sessions: archivedThreads },
  ].filter((group) => group.sessions.length > 0);
}

// threadWorkspaceLabels maps the app copy onto the thread view's labels; noModels is the picker's
// placeholder, which depends on the configuration.
export function threadWorkspaceLabels(labels: AppCopy, noModels: string): ComponentProps<typeof ThreadWorkspace>["labels"] {
  return {
    newTask: labels.newTask,
    running: labels.running,
    noMessages: labels.noMessages,
    finalAnswer: labels.finalAnswer,
    quotes: labels.quotes,
    code: { copy: labels.copy, copied: labels.copied, showAll: labels.codeShowAll, showLess: labels.codeShowLess },
    outcomeDone: labels.outcomeDone,
    outcomeChecks: labels.outcomeChecks,
    outcomeCopyFinal: labels.outcomeCopyFinal,
    outcomeOpenChanges: labels.outcomeOpenChanges,
    outcomeOpenInIde: labels.outcomeOpenInIde,
    start: labels.start,
    roleUser: labels.messageRoleUser,
    roleAssistant: labels.messageRoleAssistant,
    roleTool: labels.messageRoleTool,
    roleSystem: labels.messageRoleSystem,
    approvalTitle: labels.approvalTitle,
    gateApprove: labels.gateApprove,
    gateApproveContinue: labels.gateApproveContinue,
    loadEarlier: labels.loadEarlier,
    backToLatest: labels.backToLatest,
    historyWindow: labels.historyWindow,
    localRuntime: labels.localRuntime,
    runtimeUnknown: labels.runtimeUnknown,
    worktreeRuntime: labels.worktreeRuntime,
    plan: labels.plan,
    planRunning: labels.planRunning,
    planWaiting: labels.planWaiting,
    planSubagents: labels.planSubagents,
    planSubagentsOpen: labels.planSubagentsOpen,
    planSubagentUnnamed: labels.planSubagentUnnamed,
    copy: labels.copy,
    copied: labels.copied,
    remember: labels.remember,
    remembered: labels.remembered,
    rememberTitle: labels.rememberTitle,
    rememberSave: labels.rememberSave,
    rememberCancel: labels.rememberCancel,
    rememberClipped: labels.rememberClipped,
    taskNoteBytes: labels.taskNoteBytes,
    retry: labels.retry,
    retryCurrentSettingsHint: labels.retryCurrentSettingsHint,
    childRestartHint: labels.childRestartHint,
    failureTitle: labels.error,
    workTitle: labels.workTitle,
    workCalls: labels.workCalls,
    showOutput: labels.showOutput,
    hideOutput: labels.hideOutput,
    runningElsewhereNotice: labels.runningElsewhereNotice,
    runtimeNotice: labels.runtimeNotice,
    messageThought: labels.messageThought,
    messageWithheld: labels.messageWithheld,
    originTaskResult: labels.originTaskResult,
    messageOmitted: labels.messageOmitted,
    messageOmittedBody: labels.messageOmittedBody,
    originToolInterrupted: labels.originToolInterrupted,
    originToolInterruptedBody: labels.originToolInterruptedBody,
    originCompletionBlocked: labels.originCompletionBlocked,
    originResume: labels.originResume,
    originTurn: labels.originTurn,
    originImported: labels.originImported,
    originImportedNotice: labels.originImportedNotice,
    originImportedMarker: labels.originImportedMarker,
    originRuntimeRecord: labels.originRuntimeRecord,
    signalChecks: labels.signalChecks,
    signalChecksHint: labels.signalChecksHint,
    signalUsage: labels.signalUsage,
    signalUsageHint: labels.signalUsageHint,
    signalUsageEstimated: labels.signalUsageEstimated,
    signalNow: labels.signalNow,
    signalStep: labels.signalStep,
    signalGate: labels.signalGate,
    signalGateAction: labels.signalGateAction,
    signalFailedAction: labels.signalFailedAction,
    signalInterrupted: labels.signalInterrupted,
    signalInterruptedAction: labels.signalInterruptedAction,
    signalUnknown: labels.signalUnknown,
    signalUnknownHint: labels.signalUnknownHint,
    ctxExperienceCounterexample: labels.ctxExperienceCounterexample,
    ctxStaleEvidence: labels.ctxStaleEvidence,
    ctxExperienceConditionCheck: labels.ctxExperienceConditionCheck,
    ctxWhisperHint: labels.ctxWhisperHint,
  };
}
