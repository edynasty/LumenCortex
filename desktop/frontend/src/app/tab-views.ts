import type { SidebarGroup } from "../components/sidebar/Sidebar";
import type { IconName } from "../components/primitives/icons";
import type { AppCopy } from "../lib/i18n/app-copy";
import { sessionRuntime } from "../lib/session-runtime";
import { sessionUI } from "../lib/session-ui";
import type { Session } from "../types";
import type { TabView } from "../workbench/tabs/TabStrip";
import type { Tab } from "../workbench/store/types";

export type TabViewLabels = Pick<
  AppCopy,
  "newTask" | "tabUnavailable" | "sourceControl" | "contextPage" | "agentsPage" | "pluginsPage" | "settings"
>;

type Input = {
  tabs: Tab[];
  groups: SidebarGroup[];
  sessions: Session[];
  selectedSessionId: string;
  running: boolean;
  workspace: string;
  labels: TabViewLabels;
};

const PAGES: Record<string, { title: (labels: TabViewLabels) => string; icon: IconName }> = {
  scm: { title: (labels) => labels.sourceControl, icon: "worktree" },
  context: { title: (labels) => labels.contextPage, icon: "context" },
  agents: { title: (labels) => labels.agentsPage, icon: "agents" },
  plugins: { title: (labels) => labels.pluginsPage, icon: "plugin" },
};

/** What each open tab shows in the strip: the thread's title and state, or the page's name. */
export function tabViews({ tabs, groups, sessions, selectedSessionId, running, workspace, labels }: Input): TabView[] {
  const entries = groups.flatMap((group) => group.sessions);
  return tabs.map((tab): TabView => {
    const base = { id: tab.id, pinned: tab.pinned };
    if (tab.ref.kind === "home") {
      return { ...base, title: labels.newTask, icon: "newThread", closable: false };
    }
    if (tab.ref.kind === "settings") {
      return { ...base, title: labels.settings, icon: "settings", closable: true };
    }
    if (tab.ref.kind === "page") {
      const page = PAGES[tab.ref.key];
      return { ...base, title: page ? page.title(labels) : labels.tabUnavailable, icon: page?.icon ?? "discussion", closable: true };
    }

    const sessionId = tab.ref.key;
    const entry = entries.find((item) => item.session.id === sessionId);
    if (entry) {
      return {
        ...base,
        title: entry.title,
        icon: entry.runtime.kind === "worktree" ? "worktree" : "discussion",
        closable: true,
        running: entry.active,
        attention: entry.attentionTone,
        status: entry.statusLabel,
      };
    }
    // Subagent threads are not in the sidebar groups, so they are looked up in the session list.
    const session = sessions.find((item) => item.id === sessionId);
    if (session) {
      return {
        ...base,
        title: sessionUI(session).title,
        icon: sessionRuntime(session, workspace).kind === "worktree" ? "worktree" : "discussion",
        closable: true,
        running: running && session.id === selectedSessionId,
      };
    }
    return { ...base, title: labels.tabUnavailable, icon: "discussion", closable: true };
  });
}
