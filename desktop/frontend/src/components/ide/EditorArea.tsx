/*
 * The IDE's editor area: its editor groups, each with its tabs and its active editor (VS Code's
 * layout). Only the active editor of a group is rendered. File editors share one mount per group, so
 * its VS Code editor widget swaps models between tabs instead of being rebuilt (module-3-ide/DESIGN.md
 * §2.5); a diff editor shows its last read at once while it reads again. Settings is an editor here
 * too: its slot adopts the window's one Settings view (app/settings-host.ts), so edits made in either
 * workspace are the same edits. With no editor open the group shows the IDE's starting keys, read
 * from the keymap so they never disagree with it. While a debug session lives, the debug toolbar sits
 * at the right end of the rightmost group's tab row (a bare row when that group is empty) and each
 * file editor's gutter shows breakpoints and the paused line (module-4-debug DESIGN §3.9–§3.11).
 */
import type { ReactNode } from "react";
import { setIdeSettingsSlot } from "../../app/settings-host";
import type { IdeController } from "../../app/hooks/useIdeController";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { keysFor, type CommandId } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { parseDiffKey, positionLine } from "../../workbench/ide/resources";
import { workbench } from "../../workbench/store/store";
import type { Editor, EditorGroup, IdeState } from "../../workbench/store/types";
import { Icon } from "../primitives/Icon";
import { useUnsavedPanes } from "../settings/unsaved-panes";
import { focusCodeIn, type CodeDebug } from "./code/CodeView";
import { DebugStopDialog, DebugToolbar, toolbarShown } from "./debug/DebugToolbar";
import type { IdeDebug } from "./debug/useIdeDebug";
import { DiffEditor, FileEditor } from "./editors";
import { EditorTabs } from "./EditorTabs";
import "./ide.css";
import { ContributionBoundary } from "../primitives/ContributionBoundary";

type Props = {
  workspace: string;
  state: IdeState;
  ide: IdeController;
  debug: IdeDebug;
  labels: AppCopy;
};

/**
 * Moves the keyboard into an editor group's content (⌘1…⌘8, ⌥⌘→/←), once it has rendered: into the
 * code editor when it shows a file, otherwise onto the group.
 */
export function focusEditorGroup(groupId: string): void {
  requestAnimationFrame(() => {
    const group = document.querySelector<HTMLElement>(`[data-ide-group="${groupId}"]`);
    if (group && !focusCodeIn(group)) group.focus({ preventScroll: true });
  });
}

export function EditorArea({ workspace, state, ide, debug, labels }: Props) {
  const settingsUnsaved = useUnsavedPanes(workspace).size > 0;
  const last = state.groups[state.groups.length - 1]?.id;
  const toolbar = toolbarShown(debug) ? <DebugToolbar debug={debug} labels={labels} /> : null;
  return (
    <div className="ide-editor-area">
      {state.groups.map((group) => (
        <Group
          key={group.id}
          group={group}
          workspace={workspace}
          ide={ide}
          debug={debug}
          toolbar={group.id === last ? toolbar : null}
          labels={labels}
          settingsUnsaved={settingsUnsaved}
        />
      ))}
      <DebugStopDialog debug={debug} labels={labels} />
    </div>
  );
}

/** What a file editor's gutter shows and does (DESIGN §3.9–§3.10). */
function codeDebug(debug: IdeDebug, path: string): CodeDebug {
  const here = debug.paused.filter((line) => line.path === path);
  // A frame picked in the call stack is the line to show; otherwise the stop's own line.
  const target = here.find((line) => line.kind === "selected") ?? here[0];
  return {
    marks: debug.marks(path),
    onToggle: (line) => debug.toggleBreakpointAt(path, line),
    ...(target ? { reveal: { key: `${debug.frameKey}\n${path}`, line: target.line } } : {}),
  };
}

const NONE: ReadonlySet<string> = new Set();

type GroupProps = {
  group: EditorGroup;
  workspace: string;
  ide: IdeController;
  debug: IdeDebug;
  /** The debug toolbar, for the rightmost group's tab row. */
  toolbar: ReactNode;
  labels: AppCopy;
  settingsUnsaved: boolean;
};

function Group({ group, workspace, ide, debug, toolbar, labels, settingsUnsaved }: GroupProps) {
  const panelId = `ide-group-${group.id}`;
  const active = group.editors.find((editor) => editor.id === group.activeEditorId);
  // Settings is the IDE's only editor that holds unsaved edits until files can be written.
  const unsaved = settingsUnsaved ? new Set(group.editors.filter((editor) => editor.ref.kind === "settings").map((editor) => editor.id)) : NONE;
  return (
    <section className="ide-group" aria-label={labels.ideEditorTabs}>
      {group.editors.length > 0 ? (
        <EditorTabs
          group={group}
          labels={labels}
          panelId={panelId}
          unsaved={unsaved}
          onActivate={(editorId) => workbench.dispatch({ type: "ideActivate", editorId })}
          onClose={(editorId) => workbench.dispatch({ type: "ideClose", editorId })}
          onKeep={(editorId) => workbench.dispatch({ type: "ideKeep", editorId })}
          onReveal={ide.endpoint.reveal}
          trailing={toolbar}
        />
      ) : toolbar ? (
        <div className="ide-tabs is-bare">{toolbar}</div>
      ) : null}
      <div
        className="ide-group-body"
        id={panelId}
        role={active ? "tabpanel" : undefined}
        aria-labelledby={active ? `ide-tab-${active.id}` : undefined}
        data-ide-group={group.id}
        tabIndex={-1}
      >
        {active ? (
          // One editor failing leaves the group's tabs and the other groups working; switching tab retries.
          <ContributionBoundary region={labels.ideEditorTabs} resetKeys={[active.id]} labels={labels}>
            <ActiveEditor key={active.ref.kind === "file" ? "file" : active.id} editor={active} workspace={workspace} ide={ide} debug={debug} labels={labels} />
          </ContributionBoundary>
        ) : (
          <Watermark labels={labels} />
        )}
      </div>
    </section>
  );
}

function ActiveEditor({ editor, workspace, ide, debug, labels }: { editor: Editor; workspace: string; ide: IdeController; debug: IdeDebug; labels: AppCopy }) {
  const { ref } = editor;
  const { git, endpoint } = ide;
  if (ref.kind === "settings") return <div ref={setIdeSettingsSlot} className="ide-settings-slot" />;
  if (ref.kind === "diff") {
    const parsed = parseDiffKey(ref.key);
    if (!parsed) return null;
    const list = parsed.scope === "staged" ? git.changes.staged : git.changes.unstaged;
    return (
      <DiffEditor
        workspace={workspace}
        endpoint={endpoint}
        path={parsed.path}
        scope={parsed.scope}
        revision={git.revision}
        change={list.find((change) => change.path === parsed.path)}
        labels={labels}
        onOpenFile={(path) => ide.openFile(path, false)}
        onToggleStage={ide.toggleStage}
      />
    );
  }
  return (
    <FileEditor
      workspace={workspace}
      endpoint={endpoint}
      path={ref.key}
      editorId={editor.id}
      line={positionLine(editor.position)}
      revision={git.revision}
      change={git.decorations.files.get(ref.key)}
      labels={labels}
      onOpenChange={(change) => ide.openChange(change, false)}
      onSearchIn={ide.searchIn}
      onReveal={endpoint.reveal}
      debug={codeDebug(debug, ref.key)}
      onAskAgent={ide.askAgent ? () => { ide.askAgent?.(); } : undefined}
      askAgentChord={askChord()}
    />
  );
}

/** ⌘L's chord as the keymap shows it, for the file editor head's Ask Agent button. */
function askChord(): string | undefined {
  const chord = keysFor("agent.ask")[0];
  return chord ? chordLabel(chord) : undefined;
}

// The empty editor's keys, as in VS Code and Devin; Ask Agent first, it is what the IDE adds.
const WATERMARK: { command: CommandId; label: (labels: AppCopy) => string }[] = [
  { command: "agent.ask", label: (labels) => labels.askAgent },
  { command: "ide.quickOpen", label: (labels) => labels.ideQuickOpen },
  { command: "ide.view.search", label: (labels) => labels.ideSearch },
  { command: "ide.view.explorer", label: (labels) => labels.ideExplorer },
  { command: "workbench.palette.commands", label: (labels) => labels.commandPalette },
  { command: "workbench.view.toggleTerminal", label: (labels) => labels.terminalToggle },
  { command: "workbench.mode.agents", label: (labels) => labels.modeAgentsView },
];

function Watermark({ labels }: { labels: AppCopy }) {
  return (
    <div className="ide-empty">
      <Icon name="modeIde" size={40} className="ide-empty-mark" />
      <h3>{labels.ideEditorEmpty}</h3>
      <p>{labels.ideEditorEmptyHint}</p>
      <dl className="ide-watermark">
        {WATERMARK.map(({ command, label }) => {
          const chord = keysFor(command)[0];
          return chord ? (
            <div key={command}>
              <dt>{label(labels)}</dt>
              <dd><kbd className="kbd">{chordLabel(chord)}</kbd></dd>
            </div>
          ) : null;
        })}
      </dl>
    </div>
  );
}
