/*
 * The IDE's Agent panel, wired to the window (docs/desktop-2.0/module-3-ide/DESIGN.md §3): the store's
 * `ide.chat` gives its tabs and the window's panel conversation (useConversation) what it shows. That
 * conversation is the Core session the Agents workspace shows; nothing here is a second copy of it.
 */
import { useMemo, type KeyboardEvent, type Ref } from "react";
import { AgentPanelFrame, RecentConversations } from "../components/agent-panel/AgentPanelFrame";
import { focusEditorGroup } from "../components/ide/EditorArea";
import type { ContextMenuItem } from "../components/primitives/ContextMenu";
import { LumenIndicator } from "../components/primitives/LumenIndicator";
import type { SettingsPane } from "../components/settings/SettingsView";
import type { SidebarGroup } from "../components/sidebar/Sidebar";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import { formatRelative } from "../lib/relative-time";
import type { AgentPolicy, ConfigState, Delegation, RuntimeEvent, Session } from "../types";
import { keysFor } from "../workbench/commands/default-keybindings";
import { chordLabel } from "../workbench/commands/keymap";
import { workbench } from "../workbench/store/store";
import type { ChatState } from "../workbench/store/types";
import { ConversationView } from "./ConversationView";
import type { EditorSelectionQuote } from "./hooks/useEditorSelectionQuotes";
import type { Conversation } from "./hooks/useConversation";
import { chatSessionId, chatTabId, chatTabViews } from "./tab-views";

// The new conversation lists a few recent threads; the Recent menu reaches further back.
const RECENT_SHORTCUTS = 5;
const RECENT_MENU = 12;

type Props = {
  chat: ChatState;
  conversation: Conversation;
  groups: SidebarGroup[];
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  workspace: string;
  locale: Locale;
  labels: AppCopy;
  config: ConfigState;
  trusting: boolean;
  policy: AgentPolicy;
  /** The window's runtime events for the conversation in front. */
  events: RuntimeEvent[];
  textareaRef: Ref<HTMLTextAreaElement>;
  onTrustWorkspace: () => void;
  onPolicyChange: (policy: AgentPolicy) => void;
  onPickWorkspace: () => void;
  onOpenSettings: (pane: SettingsPane) => void;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
  /** A new conversation in front, with a clean composer. */
  onNew: () => void;
  /** Hides the panel: the docked column (remembered) or, in a narrow window, its drawer. */
  onClosePanel: () => void;
  /** Shows a conversation as a tab of the Agents workspace and brings Agents forward. */
  onOpenInAgents: (sessionId: string) => void;
  /** Shows a quote's lines in the IDE editor (CP-F09). */
  onJumpToQuote?: (quote: EditorSelectionQuote) => void;
};

const open = (sessionId: string) => workbench.dispatch({ type: "chatOpen", sessionId });

export function AgentPanel(props: Props) {
  const { chat, conversation, labels, locale } = props;
  const tabs = chatTabViews({
    chat, groups: props.groups, sessions: props.sessions, activeRunIds: props.activeRunIds, workspace: props.workspace, labels,
  }).map((view) => (view.running ? { ...view, runningMark: <LumenIndicator size={14} /> } : view));

  // The project's threads as the sidebar lists them (archived ones aside), most recently updated first.
  const recent = useMemo(() => {
    const seen = new Set<string>();
    return props.groups
      .filter((group) => group.key !== "archived")
      .flatMap((group) => group.sessions)
      .filter((thread) => !seen.has(thread.session.id) && Boolean(seen.add(thread.session.id)))
      .sort((a, b) => Date.parse(b.session.updatedAt) - Date.parse(a.session.updatedAt))
      .slice(0, RECENT_MENU);
  }, [props.groups]);
  const now = Date.now();
  const detail = (thread: (typeof recent)[number]) => `${thread.statusLabel} · ${formatRelative(thread.session.updatedAt, now, locale)}`;
  const recentItems: ContextMenuItem[] = recent.map((thread) => ({
    id: thread.session.id,
    label: thread.title,
    detail: detail(thread),
    icon: thread.runtime.kind === "worktree" ? "worktree" : "discussion",
    checked: thread.session.id === chat.active,
    run: () => open(thread.session.id),
  }));

  const newChord = keysFor("session.new")[0];
  const close = (tabId: string) => {
    const sessionId = chatSessionId(tabId);
    // The new conversation gives way to the conversation before it; it has no session to close.
    if (sessionId === "") {
      const last = chat.sessions[chat.sessions.length - 1];
      if (last) open(last);
      return;
    }
    workbench.dispatch({ type: "chatClose", sessionId });
  };
  const closeOthers = (tabId: string) => {
    const keep = chatSessionId(tabId);
    workbench.dispatch({ type: "chatDrop", match: (sessionId) => sessionId !== keep });
    open(keep);
  };
  const closeToRight = (tabId: string) => {
    const keep = chatSessionId(tabId);
    if (keep === "") return;
    const right = chat.sessions.slice(chat.sessions.indexOf(keep) + 1);
    if (right.length > 0) workbench.dispatch({ type: "chatDrop", match: (sessionId) => right.includes(sessionId) });
  };

  // Escape in an empty composer hands the keyboard back to the editor, as VS Code's chat view does. In
  // a drawer (a narrow window) Escape is the drawer's own: it closes and the focus goes back.
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== "Escape" || event.nativeEvent.isComposing || event.defaultPrevented) return;
    const target = event.target;
    if (!(target instanceof HTMLTextAreaElement) || target.value !== "") return;
    if (event.currentTarget.closest(".drawer")) return;
    event.preventDefault();
    focusEditorGroup(workbench.getState().ide.activeGroupId);
  };

  return (
    <AgentPanelFrame
      tabs={tabs}
      activeTabId={chatTabId(chat.active)}
      recent={recentItems}
      onOpenInAgents={conversation.session ? () => props.onOpenInAgents(conversation.sessionId) : undefined}
      labels={labels}
      newLabel={newChord ? `${labels.newTask} ${chordLabel(newChord)}` : labels.newTask}
      onActivate={(tabId) => open(chatSessionId(tabId))}
      onClose={close}
      onCloseOthers={closeOthers}
      onCloseToRight={closeToRight}
      onCloseAll={() => workbench.dispatch({ type: "chatDrop", match: () => true })}
      onNew={props.onNew}
      onClosePanel={props.onClosePanel}
    >
      <div className="agent-panel-conversation" onKeyDown={onKeyDown}>
        <ConversationView
          conversation={conversation}
          variant="panel"
          labels={labels}
          workspace={props.workspace}
          config={props.config}
          trusting={props.trusting}
          policy={props.policy}
          events={props.events}
          textareaRef={props.textareaRef}
          newTitle={labels.agentPanelTitle}
          newSubtitle={labels.agentPanelSubtitle}
          newShortcuts={(
            <RecentConversations
              label={labels.agentPanelRecent}
              items={recent.slice(0, RECENT_SHORTCUTS).map((thread) => ({ id: thread.session.id, title: thread.title, detail: detail(thread) }))}
              onOpen={open}
            />
          )}
          onTrustWorkspace={props.onTrustWorkspace}
          onPolicyChange={props.onPolicyChange}
          onPickWorkspace={props.onPickWorkspace}
          onOpenSettings={props.onOpenSettings}
          onOpenSession={open}
          onDelegationChange={props.onDelegationChange}
          onJumpToQuote={props.onJumpToQuote}
          onCloseUnavailable={() => workbench.dispatch({ type: "chatClose", sessionId: conversation.sessionId })}
        />
      </div>
    </AgentPanelFrame>
  );
}
