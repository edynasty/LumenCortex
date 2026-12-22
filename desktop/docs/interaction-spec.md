# LumenCortex Desktop — Interaction Specification

## 1. New Task interaction

### Default state
- Project selected.
- Composer focused.
- Effective default model selected.
- Agent selected (Agent by default); its ceilings cap the permission and delegation grant.
- Workspace permission selected.
- Local run environment selected.

### Submit
- Enter submits.
- Shift+Enter inserts newline.
- Disabled if task is empty.
- On submit:
  1. create durable session,
  2. immediately start agent,
  3. show thread,
  4. mark sidebar row running.

### Failure
- Session creation failure: remain in composer, preserve draft.
- Agent start failure after session creation: keep created thread and show actionable error.
- Missing model: show direct link to Models & Providers.

## 1a. Agent picker

Display:
- the conversation agents of Core's catalog, built-ins first, each with a one-line description.

Behaviour:
- An open thread shows its pinned agent (`SessionInfo.Agent`); picking another one sends `agent`
  with the next turn.
- Switching agent sends no model: Core re-pins to that agent's first model.
- The model picker sends a model only when the user explicitly picks one.
- Delegation-only agents (Explore, Worker) are not offered for a conversation.
- `ErrUnknownAgent` (the pinned agent was removed) and `ErrAgentNotForConversation` ask the user to
  pick an agent; nothing is written.

## 2. Model picker

Display:
- Provider display name,
- Model display name,
- optional context/output metadata.

Persist/run with:
- `provider/model`.

Do not expose:
- resolved API key,
- raw Authorization header.

## 3. Provider management

### Scope control
Segment:
- Global
- Current Project

Project scope disabled when no project is open.

### Provider row
Collapsed row shows:
- name,
- provider ID,
- base URL/protocol,
- model count.

Actions:
- expand,
- edit,
- delete.

### Model row
Shows:
- model display name,
- upstream modelID,
- limits,
- local default,
- effective default.

Actions:
- set default,
- edit,
- delete.

### Advanced JSON
Collapsed by default.
Use only for:
- bulk edits,
- unsupported advanced fields.

Saving malformed JSON:
- do not overwrite existing config,
- show parse error,
- preserve editor text.

## 4. Running thread

Main thread should show:
- task intro,
- assistant/user messages,
- compact tool steps,
- milestone/progress blocks,
- final result,
- follow-up composer.

Raw events live in Activity inspector.

### Tool cards
Collapsed by default unless:
- error,
- approval needed,
- user explicitly opens.

Summary should include:
- tool name,
- target file/command,
- duration/status,
- concise result.

## 5. Approval interaction

When backend enters `waiting_gate`:
- thread gets attention indicator,
- inline approval card appears,
- sidebar marks thread,
- run controls change.

Approval card must show:
- requested operation,
- scope,
- risk/permission meaning,
- Approve,
- Deny.

Do not hide approval only in Activity.

## 6. Stop / Resume

### Stop
- available while running,
- calls real cancellation,
- optimistic visual may show "Stopping…" only if backend can confirm cancellation path.

### Resume
- shown for interrupted sessions,
- resumes from durable thread state where runtime semantics support it.

## 7. Review interaction

### Entry
Review becomes available when changed-file metadata exists.

### File list
- status badge,
- filename/path,
- additions/deletions.

### Diff
Modes:
- Unified
- Split

Actions:
- inline comment,
- revert file,
- stage/unstage.

### Inline feedback
Comment can be converted into a follow-up instruction for the agent.

## 8. Sidebar interaction

Thread groups:
- Running
- Needs attention
- Recent
- Completed

Thread row:
- task title,
- status,
- relative/latest time.

Keyboard target:
- Cmd/Ctrl+N new task,
- Cmd/Ctrl+K search/switch (Cmd/Ctrl+Shift+P is a second key for the same palette).

Clicking the rail button of the page already shown collapses or restores the sidebar.

## 9. Inspector behavior

Inspector is not open by default on initial empty state.

Provider settings may use a wider panel.

At <=1180:
- inspector becomes overlay drawer.

At <=820:
- sidebar also becomes overlay drawer.

Escape should close the active drawer/dialog where safe.

## 10. Error model

Errors must be classified:
- user/config,
- provider/network,
- runtime,
- permission,
- cancellation,
- internal.

UI should show:
- concise summary,
- technical detail when useful,
- recovery action when available.

Never surface secrets in error text.

## 11. Long-task behavior

- Live event list capped.
- Terminal tail capped.
- Message history paged/capped.
- Large tool output truncated.
- Manual scrolling should not be yanked to bottom.
- "Jump to latest" appears when user is reviewing older content.

## 12. Empty states

### No project
Primary action: Open project.

### No models
Primary action: Configure model/provider.

### No threads
Primary action: New task.

### No review changes
Explain that no file changes were detected; do not show empty diff chrome.

### No activity
Show quiet placeholder, not a large illustration.

## 13. Window commands (macOS)

### Close tab, or hide — ⌘W
- Closes the active tab (section 14). Closing a tab never stops, changes or deletes the thread it showed.
- When no tab can be closed (only the permanent New thread tab is open, or no project is open) it
  hides the window; the app keeps running, including any run in progress. Clicking the Dock icon
  brings the window back; ⌘H hides at any time.
- ⌘W never quits, so it cannot drop a run by accident.
- While a dialog, the palette or the Settings sheet is open, ⌘W does nothing to the tabs behind it.

### Quit — ⌘Q
- The only shortcut that quits. The App menu's Quit item carries the same key.
- With no run in progress it quits at once.
- With one or more runs in progress it shows a native question naming the count: "Keep Running"
  (default, also the cancel button) or "Quit Anyway". Quitting stops the runs.
- Closing the only window is the same quit request and asks the same way.

## 14. Tabs

The main pane shows one tab at a time; the strip above it lists the open tabs. The full specification
is `docs/desktop-2.0/LC_DESKTOP_DETAILED_INTERACTION_SPEC.md` section 6; this section is the contract
of what is implemented.

### What a tab is
- A tab is a view: a thread, or one of the pages (Source Control, Context, Agents, Plugins). The first
  tab is the permanent New thread tab; it cannot be closed, pinned or moved.
- Settings is a tab while a project is open; it is a sheet on the welcome screen, where no project exists.
  The settings tab keeps its unsaved edits while the project stays open, including after it is closed.
- A resource has at most one tab. Opening a thread from the sidebar, the palette, a subagent link or
  an import focuses its tab if it has one (as it was left, Changes stays Changes) and opens one otherwise.
- Closing a tab is not an action on the thread: a running thread keeps running, stays in the sidebar
  and can be opened again. Deleting a thread removes its tab; archiving closes it.
- Each tab has its own history (Conversation ↔ Changes, Source Control checkouts). Back and Forward
  in the toolbar act on the active tab only and never open or close tabs.
- Each thread, and the New thread tab, keeps its own unsent composer text while the app runs.
- Tabs, their order, pinning, the active tab and recent history are saved per project on this
  machine and restored when the project is opened again. No message, file content or credential is
  stored with them. A restored tab whose thread no longer exists is dropped silently.

### Commands

| Key | Command |
|---|---|
| ⌘W | Close tab (hide the window when none can be closed) |
| ⇧⌘T | Reopen the most recently closed tab (up to 20 are remembered) |
| ⌘T, ⌘N | New thread tab |
| ⌃Tab, ⌃⇧Tab | Next / previous tab by most recent use; releasing Control confirms |
| ⌥⌘→, ⌥⌘← | Next / previous tab by position |
| ⌘1 … ⌘8, ⌘9 | Tab by position; the last tab |
| ⌘[, ⌘] | Back / Forward in the active tab |
| ⌘J, ⌃` | Toggle the bottom panel |

In the tab strip: arrows, Home and End move and activate; Delete closes the focused tab; Shift+F10
opens its menu (Close, Close others, Close to the right, Close all, Pin / Unpin, Reopen closed tab);
a middle click closes. Pinned tabs sit after the New thread tab and survive Close others / Close all.

While the terminal has focus only ⌘K, ⌘, ⌘N, ⌘T, ⌘W, ⇧⌘T, ⌘B, ⌘J and ⌃` are taken by the app;
every other key goes to the shell.

### Switching projects
Opening another project stops the threads that are running in the current one. With runs in
progress the app asks first, naming the count; Cancel is the default.

