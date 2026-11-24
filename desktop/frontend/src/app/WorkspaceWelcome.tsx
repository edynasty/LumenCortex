import type { ReactNode } from "react";
import { Welcome } from "../components/app-shell/Welcome";
import type { AppCopy } from "../lib/i18n/app-copy";

type Props = {
  labels: AppCopy;
  recentProjects: string[];
  missingProjects: string[];
  onRemoveRecentProject: (path: string) => void;
  busy: boolean;
  online: boolean;
  onPickWorkspace: () => void;
  onOpenWorkspace: (path: string) => void;
  overlays: ReactNode;
};

/** The window with no project open: recent projects and the open actions, plus the window layers. */
export function WorkspaceWelcome(props: Props) {
  return (
    <div className="lc-window is-welcome">
      <header className="toolbar drag-region"><div className="toolbar-lead" /></header>
      <Welcome
        labels={props.labels}
        recentProjects={props.recentProjects}
        missingProjects={props.missingProjects}
        onRemoveRecentProject={props.onRemoveRecentProject}
        busy={props.busy}
        online={props.online}
        onPickWorkspace={props.onPickWorkspace}
        onOpenWorkspace={props.onOpenWorkspace}
      />
      {props.overlays}
    </div>
  );
}
