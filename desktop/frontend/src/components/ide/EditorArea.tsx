/*
 * The IDE's editor area: its editor groups, each with its tabs and its active editor (VS Code's
 * layout). Only the active editor of a group is rendered. File editors share one mount per group, so
 * its VS Code editor widget swaps models between tabs instead of being rebuilt (module-3-ide/DESIGN.md
 * §2.5); a diff editor shows its last read at once while it reads again. Settings is an editor here
 * too: its slot adopts the window's one Settings view (app/settings-host.ts), so edits made in either
 * workspace are the same edits. With no editor open the group shows the IDE's starting keys, read
 * from the keymap so they never disagree with it.
 */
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
import { focusCodeIn } from "./code/CodeView";
import { DiffEditor, FileEditor } from "./editors";
import { EditorTabs } from "./EditorTabs";
import "./ide.css";

type Props = {
  workspace: string;
  state: IdeState;
  ide: IdeController;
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

export function EditorArea({ workspace, state, ide, labels }: Props) {
  const settingsUnsaved = useUnsavedPanes(workspace).size > 0;
  return (
    <div className="ide-editor-area">
      {state.groups.map((group) => (
        <Group key={group.id} group={group} workspace={workspace} ide={ide} labels={labels} settingsUnsaved={settingsUnsaved} />
      ))}
    </div>
  );
}

const NONE: ReadonlySet<string> = new Set();

type GroupProps = { group: EditorGroup; workspace: string; ide: IdeController; labels: AppCopy; settingsUnsaved: boolean };

function Group({ group, workspace, ide, labels, settingsUnsaved }: GroupProps) {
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
        />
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
          <ActiveEditor key={active.ref.kind === "file" ? "file" : active.id} editor={active} workspace={workspace} ide={ide} labels={labels} />
        ) : (
          <Watermark labels={labels} />
        )}
      </div>
    </section>
  );
}

function ActiveEditor({ editor, workspace, ide, labels }: { editor: Editor; workspace: string; ide: IdeController; labels: AppCopy }) {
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
    />
  );
}

// The empty editor's keys, as in VS Code and Devin; Ask Agent first, it is what the IDE adds.
const WATERMARK: { command: CommandId; label: (labels: AppCopy) => string }[] = [
  { command: "agent.ask", label: (labels) => labels.askAgent },
  { command: "ide.quickOpen", label: (labels) => labels.ideQuickOpen },
  { command: "ide.view.search", label: (labels) => labels.ideSearch },
  { command: "ide.view.explorer", label: (labels) => labels.ideExplorer },
  { command: "workbench.palette.commands", label: (labels) => labels.commandPalette },
  { command: "workbench.view.togglePanel", label: (labels) => labels.terminalToggle },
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
