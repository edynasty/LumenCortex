/*
 * The debug toolbar (module-4-debug DESIGN §3.11): at the right end of the rightmost editor group's tab
 * row while the selected debug session lives, where VS Code keeps a group's editor actions. It sits in
 * the layout, so it never covers code, the breadcrumbs, the editor's own buttons or the find widget.
 * It drives the same session as Run and Debug and the F-keys. The state is a dot and a word, never the
 * dot alone. A session the Agent controls shows that, and Take Over, instead of controls that could
 * not work.
 *
 * Also the window's one Stop dialog (§3.7): the toolbar, the side bar and ⇧F5 all open it.
 */
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { Button } from "../../primitives/Button";
import { Dialog } from "../../primitives/Dialog";
import { Icon } from "../../primitives/Icon";
import { IconButton } from "../../primitives/IconButton";
import { stateWord } from "./debug-copy";
import { isGone } from "./debug-model";
import { stateTone, statusLine } from "./DebugSessionBar";
import type { IdeDebug } from "./useIdeDebug";
import type { DebugCommand } from "./useProgramDebug";
import "./debug.css";

type Props = { debug: IdeDebug; labels: AppCopy };

/** The toolbar shows while the selected debug session lives. */
export function toolbarShown(debug: IdeDebug): boolean {
  const session = debug.program.selected;
  return Boolean(session && !isGone(session));
}

export function DebugToolbar({ debug, labels }: Props) {
  const { program } = debug;
  const session = program.selected;
  if (!session || isGone(session)) return null;
  const mine = session.owner === "human";
  const paused = session.state === "stopped";
  const running = session.state === "running";
  const status = statusLine(session, program.stop, program.exitCode, labels);
  // Not disabled while a command is on its way: the buttons would flicker on every step, and the
  // controller takes one action at a time anyway (a second press is dropped).
  const run = (action: DebugCommand) => void program.command(action);

  return (
    <div className="rd-toolbar" role="toolbar" aria-label={labels.rdControls}>
      <span className="rd-toolbar-state" title={status}>
        <span className={`rd-dot is-${stateTone(session.state)}`} aria-hidden />
        <span>{stateWord(session.state, labels)}</span>
      </span>
      {session.target && program.notice ? (
        <span className="rd-toolbar-note" role={program.notice.tone === "error" ? "alert" : "status"}>{program.notice.text}</span>
      ) : null}
      {mine ? (
        <>
          {paused || !running ? (
            <IconButton size="sm" label={`${labels.rdContinue} (F5)`} icon={<Icon name="run" size={14} />} disabled={!paused} onClick={() => run("continue")} />
          ) : (
            <IconButton size="sm" label={labels.rdPause} icon={<Icon name="paused" size={14} />} onClick={() => run("pause")} />
          )}
          <IconButton size="sm" label={`${labels.rdStepOver} (F10)`} icon={<Icon name="stepOver" size={14} />} disabled={!paused} onClick={() => run("step_over")} />
          <IconButton size="sm" label={`${labels.rdStepInto} (F11)`} icon={<Icon name="stepInto" size={14} />} disabled={!paused} onClick={() => run("step_into")} />
          <IconButton size="sm" label={`${labels.rdStepOut} (⇧F11)`} icon={<Icon name="stepOut" size={14} />} disabled={!paused} onClick={() => run("step_out")} />
          <span className="rd-toolbar-sep" aria-hidden />
          <IconButton size="sm" className="rd-stop" label={`${labels.rdStop} (⇧F5)`} icon={<Icon name="stop" size={13} />} onClick={debug.askStop} />
        </>
      ) : (
        <>
          <span className="rd-toolbar-note">{labels.rdFloatAgent}</span>
          <Button size="sm" variant="ghost" disabled={program.busy} onClick={() => void program.transfer("human")}>{labels.rdTakeover}</Button>
        </>
      )}
    </div>
  );
}

export function DebugStopDialog({ debug, labels }: Props) {
  const session = debug.program.selected;
  return (
    <Dialog
      open={debug.stopAsked}
      title={labels.rdStopTitle}
      description={labels.rdStopBody}
      closeLabel={labels.cancel}
      onOpenChange={(open) => { if (!open) debug.cancelStop(); }}
      footer={
        <>
          <Button onClick={debug.cancelStop}>{labels.cancel}</Button>
          <Button onClick={() => debug.stop(false)}>{labels.rdStopDetach}</Button>
          <Button variant="danger" onClick={() => debug.stop(true)}>{labels.rdStopTerminate}</Button>
        </>
      }
    >
      {session?.adapterId === "lldb" ? <p className="rd-dialog-note">{labels.rdStopDetachNote}</p> : null}
    </Dialog>
  );
}
