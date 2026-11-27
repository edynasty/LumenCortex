/*
 * The docked right-hand column's content (AppShell): the front workspace's column and, kept mounted
 * behind it, the other workspace's. A switch hands the column to the other workspace; its content is
 * the same instance it was (React keys by workspace), so nothing remounts or reads Core again, and a
 * thread keeps its scroll and what was expanded (module-3-ide/DESIGN.md §3.4), as ModeStack does for
 * the main content. Each view carries its workspace (`data-mode-view`) and, behind, ModeStack's marks
 * of a view away (`is-away`, `inert`), so useModeFocus remembers and hands back the focus in it as in
 * the rest of the workspace.
 */
import type { ReactNode } from "react";
import type { InspectorSpec } from "./inspector-column";

/** A workspace's right-hand column: whose it is (a workspace mode, the instance key) and its content. */
export type InspectorView = { mode: string; node: ReactNode };

/**
 * The right-hand column of the workspace behind. It stays mounted, hidden, while its workspace has it
 * open and the window would dock it (its spec), at its own width so it does not reflow while hidden.
 */
export type KeptInspector = InspectorView & { open: boolean; width: number; spec: InspectorSpec };

/** Wraps a column's content for its workspace (the drawer's content too, so focus is tracked there). */
export function InspectorViewBox({ mode, children, kept = false, width }: { mode: string; children: ReactNode; kept?: boolean; width?: number }) {
  return (
    <div
      className={`inspector-view${kept ? " is-away" : ""}`}
      data-mode-view={mode}
      style={kept && width ? { width } : undefined}
      aria-hidden={kept || undefined}
      {...(kept ? { inert: "" } : {})}
    >
      {children}
    </div>
  );
}

export function InspectorFrame({ front, kept }: { front?: InspectorView; kept?: InspectorView & { width: number } }) {
  // Keyed, and in one order whichever is in front (by workspace, as ModeStack keeps its layers): React
  // would keep both instances if the front one came first, but it would move a node in the DOM on every
  // switch, and WebKit replays the CSS entrances of an element put back into the document - the
  // column behind ran its entrance again, hidden, during each switch (S5). The order does not show:
  // the view behind is out of flow, hidden and inert.
  const views = [
    front ? { mode: front.mode, view: <InspectorViewBox key={front.mode} mode={front.mode}>{front.node}</InspectorViewBox> } : null,
    kept ? { mode: kept.mode, view: <InspectorViewBox key={kept.mode} mode={kept.mode} kept width={kept.width}>{kept.node}</InspectorViewBox> } : null,
  ]
    .filter((entry) => entry !== null)
    .sort((a, b) => (a.mode < b.mode ? -1 : a.mode > b.mode ? 1 : 0))
    .map((entry) => entry.view);
  if (views.length === 0) return null;
  return <div className="inspector-frame">{views}</div>;
}
