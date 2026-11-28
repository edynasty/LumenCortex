/*
 * Program debugging held by the window, not the side bar: the keys, the editors' gutters and the
 * debug toolbar work with Run and Debug closed (module-4-debug DESIGN §3.11). This binds
 * useIdeDebug to the workspace: the IDE's checkout, the Agent panel's conversation, the IDE in front.
 */
import { useIdeDebug } from "../../components/ide/debug/useIdeDebug";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { Session } from "../../types";
import { fileRef, linePosition } from "../../workbench/ide/resources";
import { workbench } from "../../workbench/store/store";
import type { WorkbenchState } from "../../workbench/store/types";
import type { IdeController } from "./useIdeController";

type Input = {
  workspace: string;
  workbenchState: WorkbenchState;
  ide: IdeController;
  sessions: readonly Session[];
  labels: AppCopy;
  onError: (message: string) => void;
};

export function useWorkspaceDebug({ workspace, workbenchState, ide, sessions, labels, onError }: Input) {
  return useIdeDebug({
    workspace,
    checkout: ide.checkout,
    chatActive: workbenchState.ide.chat.active,
    sessions,
    inFront: workbenchState.mode === "ide",
    labels,
    // A stop opens its file as a preview where the IDE keeps its editors; it never switches the
    // workspace in front (DESIGN §3.10), unlike ide.openFile.
    onShowFrame: (path, line) => workbench.dispatch({ type: "ideOpen", ref: fileRef(path), preview: true, position: linePosition(line) }),
    onShowView: () => ide.showView("debug"),
    onError,
  });
}
