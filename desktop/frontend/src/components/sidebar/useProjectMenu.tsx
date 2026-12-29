/* A project's menu: "…", a right-click or ⇧F10 on its name. */
import { useState } from "react";
import type { WorkspaceRoute } from "../../app/workspace-route";
import { bridge } from "../../lib/bridge";
import { copyText } from "../../lib/clipboard";
import type { ListedProject } from "../../lib/projects";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import type { sidebarCopy } from "./sidebar-copy";

type Input = {
  copy: (typeof sidebarCopy)["en"];
  order: readonly string[];
  onOrder: (order: string[]) => void;
  onGo: (path: string, route: WorkspaceRoute) => void;
  onRemove: (path: string) => void;
};

export function useProjectMenu({ copy, order, onOrder, onGo, onRemove }: Input) {
  const [menu, setMenu] = useState<{ project: ListedProject; at: { x: number; y: number } } | null>(null);

  const items = ({ path, name, open, missing }: ListedProject): ContextMenuItem[] => {
    const index = order.indexOf(path);
    const swap = (other: number) => {
      const next = [...order];
      [next[index], next[other]] = [next[other], next[index]];
      onOrder(next);
    };
    return [
      ...(missing ? [] : [
        { id: "new", label: copy.newIn(name), icon: "newThread" as const, run: () => onGo(path, { kind: "new-task" }) },
        { id: "sessions", label: copy.sessionsOf, icon: "sessions" as const, run: () => onGo(path, { kind: "sessions", folder: "all", layout: "list" }) },
        // Core shows folders of the open project only.
        ...(open ? [{ id: "reveal", label: copy.reveal, icon: "reveal" as const, run: () => void bridge.revealInFinder("").catch(() => undefined) }] : []),
      ]),
      { id: "copy", label: copy.copyPath, icon: "copy", run: () => void copyText(path) },
      { kind: "separator" },
      { id: "up", label: copy.moveUp, icon: "moveUp", disabled: index <= 0, run: () => swap(index - 1) },
      { id: "down", label: copy.moveDown, icon: "moveDown", disabled: index === order.length - 1, run: () => swap(index + 1) },
      // The open project stays listed; the list only forgets a folder, it never touches it.
      ...(open ? [] : [{ kind: "separator" as const }, { id: "remove", label: copy.remove, icon: "close" as const, run: () => onRemove(path) }]),
    ];
  };

  return {
    openPath: menu?.project.path ?? "",
    open: (project: ListedProject, at: { x: number; y: number }) => setMenu({ project, at }),
    node: (
      <ContextMenu
        open={menu !== null}
        at={menu?.at ?? { x: 0, y: 0 }}
        label={menu ? copy.projectMenu(menu.project.name) : ""}
        items={menu ? items(menu.project) : []}
        onClose={() => setMenu(null)}
      />
    ),
  };
}
