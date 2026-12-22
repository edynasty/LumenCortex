/*
 * What the window's bottom panel holds (module-4-debug DESIGN §3.12): the terminal in both workspaces
 * and, in the IDE, the Debug Console beside it under one row of view tabs. A view stays mounted once
 * shown and is hidden while the other is in front, so a running shell and an unsent expression survive
 * a view or workspace switch.
 */
import { lazy, Suspense, useRef } from "react";
import { DebugConsole } from "../components/ide/debug/DebugConsole";
import type { IdeDebug } from "../components/ide/debug/useIdeDebug";
import type { StartTerminal, TerminalCheckout, TerminalTrust } from "../components/terminal/types";
import { useTerminalFocusGuard } from "../components/terminal/useTerminalInstances";
import type { AppCopy } from "../lib/i18n/app-copy";
import type { WorkbenchMode } from "../workbench/store/types";
import type { PanelDock, PanelView } from "./hooks/usePanelDock";

// xterm and its CSS load as their own chunk, only after the terminal is first shown.
const TerminalDock = lazy(() => import("../components/terminal/TerminalDock"));

type Props = {
  mode: WorkbenchMode;
  panel: PanelDock;
  workspace: string;
  /** The Host's workspace generation: a new one (even for the same path) has closed every shell. */
  workspaceGeneration?: number;
  /** The checkout a new shell starts in. */
  checkout: TerminalCheckout;
  startTerminal: StartTerminal;
  terminalTrust: TerminalTrust;
  debug: IdeDebug;
  labels: AppCopy;
};

const viewId = (view: PanelView) => `panel-view-${view}`;

/** The IDE panel's views. Choosing one moves the keyboard into it, as VS Code's panel does. */
function PanelTabs({ shown, onShow, labels }: { shown: PanelView; onShow: (view: PanelView) => void; labels: AppCopy }) {
  const views: [PanelView, string][] = [["terminal", labels.terminal], ["console", labels.debugConsole]];
  return (
    <div className="segmented segmented-sm panel-tabs" role="tablist" aria-label={labels.panelViews}>
      {views.map(([view, label]) => (
        <button
          key={view}
          type="button"
          role="tab"
          aria-selected={view === shown}
          aria-controls={viewId(view)}
          className={view === shown ? "is-on" : undefined}
          onClick={() => onShow(view)}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

export function WorkspacePanel({ mode, panel, workspace, workspaceGeneration, checkout, startTerminal, terminalTrust, debug, labels }: Props) {
  const ide = mode === "ide";
  const tabs = ide ? <PanelTabs shown={panel.shown} onShow={panel.show} labels={labels} /> : undefined;
  const terminalShown = panel.shown === "terminal";
  const close = () => panel.setOpen(false);
  const terminalView = useRef<HTMLDivElement>(null);
  const focusGuard = useTerminalFocusGuard(panel.terminalFocus, terminalView);
  return (
    <>
      {panel.terminalMounted ? (
        <div ref={terminalView} className="panel-view" id={viewId("terminal")} role={ide ? "tabpanel" : undefined} aria-label={ide ? labels.terminal : undefined} hidden={!terminalShown}>
          <Suspense fallback={<p className="tp-pane-muted files-note">{labels.terminalStarting}</p>}>
            <TerminalDock
              workspace={workspace}
              workspaceGeneration={workspaceGeneration}
              workspaceOpen={Boolean(workspace)}
              checkout={checkout}
              start={startTerminal}
              trust={terminalTrust}
              visible={panel.open && terminalShown}
              focusRequest={panel.terminalFocus}
              focusGuard={focusGuard}
              onClose={close}
              title={tabs}
              labels={labels}
            />
          </Suspense>
        </div>
      ) : null}
      {panel.consoleMounted ? (
        <div className="panel-view" id={viewId("console")} role="tabpanel" aria-label={labels.debugConsole} hidden={terminalShown}>
          <DebugConsole debug={debug} title={tabs} visible={panel.open && !terminalShown} focusRequest={panel.consoleFocus} onClose={close} labels={labels} />
        </div>
      ) : null}
    </>
  );
}
