/*
 * The IDE workspace's window-level state and actions (docs/desktop-2.0/module-1-shell/DESIGN.md §6):
 * its own layout, the checkout it works on (module-3-ide/DESIGN.md §4) and that checkout's Git status,
 * Go to File, the search scope, and the requests that unfold the side bar and move the keyboard into a
 * view. An action that shows something in the IDE brings the IDE to the front first; nothing here
 * touches sessions, which both workspaces share.
 */
import { useEffect, useMemo, useState } from "react";
import { checkoutEndpoint } from "../../components/ide/checkout-endpoint";
import { useCheckoutStatus } from "../../components/ide/useCheckoutStatus";
import { useLayoutPreference } from "../../lib/layout-preference";
import type { Change } from "../../workbench/ide/git-status";
import { diffRef, editorPath, fileRef, linePosition, type DiffScope } from "../../workbench/ide/resources";
import { activeGroup } from "../../workbench/store/ide-reducer";
import { workbench } from "../../workbench/store/store";
import { PROJECT_CHECKOUT, type IdeState, type IdeView, type WorkbenchState } from "../../workbench/store/types";
import { tetherIntent, useTether } from "./useTether";

/** A request to move the keyboard into a side bar view; `seq` makes each request distinct. */
export type FocusAsk = { view: IdeView; seq: number };

/** Brings the IDE to the front; nothing happens when it already is. */
export function showIde(): void {
  if (workbench.getState().mode !== "ide") workbench.dispatch({ type: "setMode", mode: "ide" });
}

/** Files of the editors used most recently, the active group first: Go to File's list before typing. */
export function recentFiles(ide: IdeState): string[] {
  const first = activeGroup(ide);
  const seen = new Set<string>();
  for (const group of [first, ...ide.groups.filter((candidate) => candidate !== first)]) {
    for (const id of group.mru) {
      const editor = group.editors.find((candidate) => candidate.id === id);
      const path = editor ? editorPath(editor.ref) : null;
      if (path) seen.add(path);
    }
  }
  return [...seen];
}

type Input = {
  workspace: string;
  checkoutUnavailable: string;
  workbenchState: WorkbenchState;
  onError: (message: string) => void;
  /** ⌘L: quotes the editor selection into the Agent panel (the editor head's Ask Agent button runs it too). */
  onAskAgent?: () => boolean;
};

export function useIdeController({ workspace, checkoutUnavailable, workbenchState, onError, onAskAgent }: Input) {
  const ide = workbenchState.ide;
  const inFront = workbenchState.mode === "ide";
  const [layout, setLayout] = useLayoutPreference("ide");
  const tether = useTether(workspace, tetherIntent(ide.tether), checkoutUnavailable);
  // The workbench state belongs to the project it was loaded for, and the render that first sees a new
  // project still carries the previous one (useWorkbenchRoute loads the store in a layout effect, after
  // this render). Until the store holds this project the IDE works on the project checkout: no read and
  // no shell goes through another project's session, which Core would refuse. One frame, no call out.
  const loaded = workbench.project() === workspace;
  const checkout = loaded ? ide.checkout : PROJECT_CHECKOUT;
  const { key, session } = checkout;
  const endpoint = useMemo(() => checkoutEndpoint({ key, session }), [key, session]);
  const git = useCheckoutStatus(workspace, endpoint, inFront);
  const [searchScope, setSearchScope] = useState("");
  const [quickOpen, setQuickOpen] = useState(false);
  const [focusAsk, setFocusAsk] = useState<FocusAsk | null>(null);
  // Read by the window shell after the render that brings the IDE forward, so it unfolds the IDE's
  // side bar, never the Agents one.
  const [revealRequest, setRevealRequest] = useState(0);

  // Another project starts with nothing pending and the whole checkout as the search scope.
  useEffect(() => {
    setSearchScope("");
    setQuickOpen(false);
    setFocusAsk(null);
  }, [workspace]);
  // A folder of one checkout is not a scope in another.
  useEffect(() => setSearchScope(""), [key]);

  const showView = (view: IdeView) => {
    showIde();
    workbench.dispatch({ type: "ideView", view });
    setRevealRequest((value) => value + 1);
    setFocusAsk((ask) => ({ view, seq: (ask?.seq ?? 0) + 1 }));
  };

  const openFile = (path: string, preview: boolean, line?: number) => {
    showIde();
    workbench.dispatch({ type: "ideOpen", ref: fileRef(path), preview, position: linePosition(line) });
  };

  const openChange = (change: Change, preview: boolean) => {
    showIde();
    workbench.dispatch({ type: "ideOpen", ref: diffRef(change.path, change.scope), preview });
  };

  const searchIn = (path: string) => {
    setSearchScope(path);
    showView("search");
  };

  // A diff editor's Stage / Unstage. Source Control reports its own errors in its view; here the
  // toast does, and the status is read again either way so the editor shows what Git now has.
  const toggleStage = (path: string, scope: DiffScope) => {
    const run = scope === "worktree" ? endpoint.git.stage(path) : endpoint.git.unstage(path);
    void run
      .catch((err) => onError(err instanceof Error ? err.message : String(err)))
      .finally(() => void git.refresh());
  };

  const recent = useMemo(() => recentFiles(ide), [ide]);

  return {
    inFront,
    layout,
    setLayout,
    /** The checkout in front (Core's answer) and the calls that reach it. */
    checkout,
    endpoint,
    tether,
    /** Pins the IDE to a checkout ("" = the project's, else a session's), or follows again (null). */
    pin: (pinned: string | null) => workbench.dispatch({ type: "ideTether", pinned }),
    git,
    searchScope,
    setSearchScope,
    focusAsk,
    revealRequest,
    showView,
    openFile,
    openChange,
    searchIn,
    toggleStage,
    askAgent: onAskAgent,
    /** Go to File opens over either workspace; picking a file brings the IDE forward. */
    openQuickOpen: () => setQuickOpen(true),
    quickOpen: {
      open: quickOpen && workspace !== "",
      recent,
      findFiles: endpoint.findFiles,
      onOpen: (path: string) => {
        setQuickOpen(false);
        openFile(path, false);
      },
      onClose: () => setQuickOpen(false),
    },
  };
}

export type IdeController = ReturnType<typeof useIdeController>;
