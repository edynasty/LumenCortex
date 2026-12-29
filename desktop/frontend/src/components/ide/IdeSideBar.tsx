/*
 * The IDE's side bar: the activity bar's four views. A view is mounted the first time it is shown and
 * then kept, hidden while another view is current, so the Explorer's open folders, a typed search and
 * a half-written commit message are all where the person left them. A request to move the keyboard
 * into a view waits until the side bar is actually on screen (it may be unfolding, or the IDE coming
 * forward in the same moment), then is handed to that view once. Each view names itself (a labelled
 * section); the container is plain layout.
 */
import { useEffect, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { editorPath, parseDiffKey } from "../../workbench/ide/resources";
import { activeEditor } from "../../workbench/store/ide-reducer";
import type { IdeState, IdeView } from "../../workbench/store/types";
import type { IdeController } from "../../app/hooks/useIdeController";
import { checkoutName } from "./checkout-endpoint";
import type { DebugAgentRuns } from "./debug/DebugAgents";
import { DebugView, type DebugLinks } from "./debug/DebugView";
import type { IdeDebug } from "./debug/useIdeDebug";
import { ExplorerView } from "./ExplorerView";
import { ScmView } from "./ScmView";
import { SearchView } from "./SearchView";
import "./ide.css";

type Props = {
  workspace: string;
  /** What the project is called. */
  name: string;
  state: IdeState;
  ide: IdeController;
  /** The window's program debugging (useIdeDebug), which Run and Debug shows. */
  debug: IdeDebug;
  debugLinks: DebugLinks;
  /** The project's runs in progress, for Run and Debug's Agents part. */
  debugAgents: DebugAgentRuns;
  /** The IDE is in front and its side bar is showing. */
  shown: boolean;
  labels: AppCopy;
};

const NO_REQUESTS: Record<IdeView, number> = { explorer: 0, search: 0, scm: 0, debug: 0 };

export function IdeSideBar({ workspace, name, state, ide, debug, debugLinks, debugAgents, shown, labels }: Props) {
  const { view } = state;
  const [seen, setSeen] = useState<ReadonlySet<IdeView>>(() => new Set([view]));
  if (!seen.has(view)) setSeen(new Set([...seen, view]));

  const [requests, setRequests] = useState(NO_REQUESTS);
  const handled = useRef(0);
  const ask = ide.focusAsk;
  useEffect(() => {
    if (!shown || !ask || ask.seq === handled.current) return;
    handled.current = ask.seq;
    setRequests((current) => ({ ...current, [ask.view]: current[ask.view] + 1 }));
  }, [shown, ask]);

  const editor = activeEditor(state);
  const activePath = editor ? editorPath(editor.ref) : null;
  const diff = editor?.ref.kind === "diff" ? parseDiffKey(editor.ref.key) : null;

  const pane = (which: IdeView, content: JSX.Element) =>
    seen.has(which) ? (
      <div key={which} className={`ide-sidebar-view${which === view ? "" : " is-away"}`} {...(which === view ? {} : { inert: "" })}>
        {content}
      </div>
    ) : null;

  return (
    <div className="ide-sidebar">
      {pane("explorer", (
        <ExplorerView
          workspace={workspace}
          endpoint={ide.endpoint}
          name={ide.checkout.key === "" ? name : checkoutName(ide.checkout, labels)}
          visible={shown && view === "explorer"}
          activePath={activePath}
          decorations={ide.git.decorations}
          labels={labels}
          focusRequest={requests.explorer}
          onOpen={ide.openFile}
          onOpenChanges={(change) => ide.openChange(change, false)}
          onRetry={ide.tether.retry}
          onUseProjectCheckout={() => ide.pin("")}
        />
      ))}
      {pane("search", (
        <SearchView
          workspace={workspace}
          endpoint={ide.endpoint}
          labels={labels}
          focusRequest={requests.search}
          scope={ide.searchScope}
          onScopeChange={ide.setSearchScope}
          onOpenMatch={(path, line, preview) => ide.openFile(path, preview, line)}
        />
      ))}
      {pane("scm", (
        // Keyed by the checkout: its commit message and the last failure belong to that checkout, so
        // another checkout's list starts without them (DESIGN §4.6, I3T-IR-O04).
        <ScmView
          key={ide.endpoint.key}
          checkout={ide.git}
          git={ide.endpoint.git}
          labels={labels}
          focusRequest={requests.scm}
          activeChange={diff}
          onOpenChange={ide.openChange}
          onOpenFile={(path) => ide.openFile(path, false)}
        />
      ))}
      {pane("debug", (
        <DebugView
          debug={debug}
          links={debugLinks}
          labels={labels}
          focusRequest={requests.debug}
          agentRuns={debugAgents}
          onOpenFile={(path, line) => ide.openFile(path, true, line)}
        />
      ))}
    </div>
  );
}
