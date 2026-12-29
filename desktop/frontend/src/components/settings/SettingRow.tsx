/*
 * What every settings pane is built from: a section (a small heading over one card), its rows (title and
 * one quiet line on the left, the control on the right edge), the switch, and the info button that holds
 * an explanation too long for a row.
 */
import { useId, useState, type ReactNode } from "react";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";

export function InfoTip({ label, children }: { label: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <span className="popover-anchor info-tip">
      <IconButton size="sm" icon={<Icon name="about" size={13} />} label={label} aria-expanded={open} onClick={() => setOpen((value) => !value)} />
      <AnchoredPopover open={open} onClose={() => setOpen(false)} label={label} className="info-pop">{children}</AnchoredPopover>
    </span>
  );
}

export function SettingSection({ title, count, info, scope, actions, note, plain, anchor, children, ...rest }: {
  title?: ReactNode;
  count?: number;
  /** An InfoTip beside the heading. */
  info?: ReactNode;
  /** Where the section's values are kept (ScopeTag): said here once, never on its rows. */
  scope?: ReactNode;
  actions?: ReactNode;
  /** One quiet line under the card. */
  note?: ReactNode;
  /** No card: the children draw their own surface. */
  plain?: boolean;
  anchor?: string;
  children: ReactNode;
  "data-testid"?: string;
}) {
  const id = useId();
  return (
    <section {...rest} className="setting-section" aria-labelledby={title ? id : undefined} data-setting={anchor}>
      {(title || actions || scope) && (
        <header className="setting-section-head">
          {title && <h4 id={id}>{title}{count !== undefined && <span className="setting-count">{count}</span>}</h4>}
          {info}
          <span className="setting-section-end">{actions}{scope}</span>
        </header>
      )}
      {plain ? children : <div className="setting-card">{children}</div>}
      {note && <p className="setting-note">{note}</p>}
    </section>
  );
}

export function SettingRow({ title, titleId, hint, icon, anchor, className = "", children, ...rest }: {
  title: ReactNode;
  titleId?: string;
  hint?: ReactNode;
  icon?: ReactNode;
  /** The item's `data-setting` value, which Settings search reveals. */
  anchor?: string;
  className?: string;
  children?: ReactNode;
  "data-testid"?: string;
}) {
  return (
    <div {...rest} className={`setting-row ${className}`.trim()} data-setting={anchor}>
      {icon && <span className="setting-tile" aria-hidden="true">{icon}</span>}
      <div className="setting-row-text">
        <span id={titleId} className="setting-row-title">{title}</span>
        {hint && <span className="setting-row-hint">{hint}</span>}
      </div>
      {children !== undefined && <div className="setting-row-control">{children}</div>}
    </div>
  );
}

export function SettingSwitch({ checked, label, labelledBy, title, disabled, onChange }: {
  checked: boolean;
  label?: string;
  labelledBy?: string;
  title?: string;
  disabled?: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <button
      type="button"
      className="switch"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      aria-labelledby={labelledBy}
      title={title}
      disabled={disabled}
      onClick={() => onChange(!checked)}
    >
      <span />
    </button>
  );
}
