/*
 * Both workspaces' content in one place (a sidebar body, the main pane). The one in front shows; the
 * other stays mounted behind it, out of sight, out of the pointer's and assistive technology's reach
 * (`visibility: hidden` + `inert`) but still laid out, so its scroll positions, measured sizes, typed
 * text and running work are exactly as they were when it comes back. Nothing remounts on a switch.
 * The IDE's side is null until the IDE first comes to the front.
 */
import { useState, type ReactNode } from "react";
import type { WorkbenchMode } from "../store/types";
import "./mode-stack.css";

type Props = {
  mode: WorkbenchMode;
  agents: ReactNode;
  ide: ReactNode | null;
  /** The main pane's stack: each side can take focus itself when a switch has nowhere better to put it. */
  focusable?: boolean;
};

export function ModeStack({ mode, agents, ide, focusable = false }: Props) {
  // Latches on the first switch (state from the previous render, React's documented pattern), so the
  // arrival fade plays on switches and never on the window's first paint.
  const [seen, setSeen] = useState({ mode, switched: false });
  if (seen.mode !== mode) setSeen({ mode, switched: true });
  const switched = seen.switched || seen.mode !== mode;
  const view = (which: WorkbenchMode, content: ReactNode) => {
    const away = which !== mode;
    return (
      <div
        className={`mode-view${away ? " is-away" : ""}`}
        data-mode-view={which}
        data-mode-main={focusable || undefined}
        tabIndex={focusable ? -1 : undefined}
        aria-hidden={away || undefined}
        {...(away ? { inert: "" } : {})}
      >
        {content}
      </div>
    );
  };
  return (
    <div className={`mode-stack${switched ? " is-switched" : ""}`}>
      {view("agents", agents)}
      {ide != null ? view("ide", ide) : null}
    </div>
  );
}
