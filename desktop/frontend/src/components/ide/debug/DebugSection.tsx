/*
 * One collapsible part of Run and Debug (Variables, Call Stack, Breakpoints, …) with VS Code's
 * header: an uppercase name, a count and actions on the right. Collapsed parts keep their content
 * mounted so a reopened part shows what it showed.
 */
import { useId, useState, type ReactNode } from "react";
import { Icon } from "../../primitives/Icon";

type Props = {
  title: string;
  count?: number;
  actions?: ReactNode;
  defaultOpen?: boolean;
  children: ReactNode;
};

export function DebugSection({ title, count, actions, defaultOpen = true, children }: Props) {
  const [open, setOpen] = useState(defaultOpen);
  const body = useId();
  return (
    <section className={`rd-section${open ? " is-open" : ""}`}>
      <div className="rd-section-head">
        <button type="button" className="rd-section-toggle" aria-expanded={open} aria-controls={body} onClick={() => setOpen(!open)}>
          <Icon name={open ? "collapse" : "expand"} size={12} className="rd-section-chevron" />
          <span>{title}</span>
          {count !== undefined && count > 0 ? <span className="ide-count">{count}</span> : null}
        </button>
        {actions ? <span className="rd-section-actions">{actions}</span> : null}
      </div>
      <div id={body} className="rd-section-body" hidden={!open}>{children}</div>
    </section>
  );
}
