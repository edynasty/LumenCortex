import type { SidebarGroup } from "../components/sidebar/Sidebar";
import type { IconName } from "../components/primitives/icons";
import type { AppCopy } from "../lib/i18n/app-copy";
import { sessionRuntime } from "../lib/session-runtime";
import { sessionUI } from "../lib/session-ui";
import type { Session } from "../types";
import type { TabView } from "../workbench/tabs/TabStrip";
import type { ChatState, Tab } from "../workbench/store/types";

export type TabViewLabels = Pick<
  AppCopy,
  "newTask" | "tabUnavailable" | "sourceControl" | "contextPage" | "agentsPage" | "pluginsPage" | "settings" | "draftUnsaved"
>;

type Input = {
  tabs: Tab[];
  groups: SidebarGroup[];
  sessions: Session[];
  selectedSessionId: string;
  running: boolean;
  workspace: string;
  /** Settings holds an unsaved edit for this project (module-1-shell DESIGN §7.5). */
  settingsUnsaved?: boolean;
  labels: TabViewLabels;
};

const PAGES: Record<string, { title: (labels: TabViewLabels) => string; icon: IconName }> = {
  scm: { title: (labels) => labels.sourceControl, icon: "worktree" },
  context: { title: (labels) => labels.contextPage, icon: "context" },
  agents: { title: (labels) => labels.agentsPage, icon: "agents" },
  plugins: { title: (labels) => labels.pluginsPage, icon: "plugin" },
};

/** What each open tab shows in the strip: the thread's title and state, or the page's name. */
export function tabViews({ tabs, groups, sessions, selectedSessionId, running, workspace, settingsUnsaved = false, labels }: Input): TabView[] {
  const entries = groups.flatMap((group) => group.sessions);
  return tabs.map((tab): TabView => {
    const base = { id: tab.id, pinned: tab.pinned };
    if (tab.ref.kind === "home") {
      return { ...base, title: labels.newTask, icon: "newThread", closable: false };
    }
    if (tab.ref.kind === "settings") {
      const unsaved = settingsUnsaved ? { unsaved: true, status: labels.draftUnsaved } : {};
      return { ...base, title: labels.settings, icon: "settings", closable: true, ...unsaved };
    }
    if (tab.ref.kind === "page") {
      const page = PAGES[tab.ref.key];
      return { ...base, title: page ? page.title(labels) : labels.tabUnavailable, icon: page?.icon ?? "discussion", closable: true };
    }
    const sessionId = tab.ref.key;
    return { ...base, ...sessionTab(sessionId, entries, sessions, workspace, labels, (id) => running && id === selectedSessionId) };
  });
}

type SessionTab = Pick<TabView, "title" | "icon" | "closable" | "running" | "attention" | "status">;

/**
 * A thread's tab: from its sidebar entry when it has one (title, run state, attention), else from the
 * session list (subagent threads are not in the sidebar groups), else unavailable.
 */
function sessionTab(
  sessionId: string,
  entries: SidebarGroup["sessions"],
  sessions: Session[],
  workspace: string,
  labels: TabViewLabels,
  childRunning: (sessionId: string) => boolean,
): SessionTab {
  const entry = entries.find((item) => item.session.id === sessionId);
  if (entry) {
    return {
      title: entry.title,
      icon: entry.runtime.kind === "worktree" ? "worktree" : "discussion",
      closable: true,
      running: entry.active,
      attention: entry.attentionTone,
      status: entry.statusLabel,
    };
  }
  const session = sessions.find((item) => item.id === sessionId);
  if (session) {
    return {
      title: sessionUI(session).title,
      icon: sessionRuntime(session, workspace).kind === "worktree" ? "worktree" : "discussion",
      closable: true,
      running: childRunning(session.id),
    };
  }
  return { title: labels.tabUnavailable, icon: "discussion", closable: true };
}

// A session's tab is "chat-<id>"; the new conversation's id has a colon, which no session id has.
const CHAT_PREFIX = "chat-";
export const CHAT_NEW_TAB = "chat:new";
/** The Agent panel's tab id for a conversation; the new conversation's is CHAT_NEW_TAB. */
export const chatTabId = (sessionId: string) => (sessionId ? `${CHAT_PREFIX}${sessionId}` : CHAT_NEW_TAB);
/** The session a panel tab shows; "" for the new conversation. */
export const chatSessionId = (tabId: string) => (tabId.startsWith(CHAT_PREFIX) ? tabId.slice(CHAT_PREFIX.length) : "");

type ChatInput = {
  chat: ChatState;
  groups: SidebarGroup[];
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  workspace: string;
  labels: TabViewLabels;
};

/**
 * The IDE Agent panel's tabs (docs/desktop-2.0/module-3-ide/DESIGN.md §3.2): its conversations, then
 * the new conversation while it is in front. The new conversation closes only when there is another
 * tab to show.
 */
export function chatTabViews({ chat, groups, sessions, activeRunIds, workspace, labels }: ChatInput): TabView[] {
  const entries = groups.flatMap((group) => group.sessions);
  const views = chat.sessions.map((sessionId): TabView => ({
    id: chatTabId(sessionId),
    pinned: false,
    ...sessionTab(sessionId, entries, sessions, workspace, labels, (id) => activeRunIds.has(id)),
  }));
  if (chat.active !== "") return views;
  return [...views, { id: CHAT_NEW_TAB, title: labels.newTask, icon: "newThread", pinned: false, closable: views.length > 0 }];
}
