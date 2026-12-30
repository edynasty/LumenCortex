import { useState, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { terminalCopy } from "./terminal-copy";
import type { TerminalInstance } from "./useTerminalInstances";
import "./terminal.css";

type HeadProps = {
  title?: ReactNode;
  labels: AppCopy;
  onClose: () => void;
  children?: ReactNode;
  actions?: ReactNode;
};

/** Keep the same title, panel switcher and minimize action during inventory, errors and empty states. */
export function TerminalHead({ title, labels, onClose, children, actions }: HeadProps) {
  const shortcut = title ? "⌘J" : "⌃`";
  return (
    <header className="terminal-head">
      {title ?? <h4>{labels.terminal}</h4>}
      {children}
      <span className="toolbar-spacer" />
      {actions}
      <IconButton size="sm" label={`${title ? labels.closePanel : labels.terminalClose} ${shortcut}`}
        title={`${terminalCopy(labels).minimize} (${shortcut})`} icon={<Icon name="minus" size={16} />} onClick={onClose} />
    </header>
  );
}

function TerminalMenu({ label, icon, items }: {
  label: string;
  icon: "more" | "collapse";
  items: () => ContextMenuItem[];
}) {
  const [at, setAt] = useState<DOMRect>();
  const show = (button: HTMLButtonElement) => {
    button.focus();
    setAt(button.getBoundingClientRect());
  };
  return (
    <>
      <IconButton size="sm" label={label} icon={<Icon name={icon} size={15} />}
        aria-haspopup="menu" aria-expanded={Boolean(at)}
        onPointerDown={(event) => {
          // Let a second press toggle the menu without light-dismiss reopening it on click.
          if (at) { event.preventDefault(); event.stopPropagation(); }
        }}
        onClick={(event) => at ? setAt(undefined) : show(event.currentTarget)}
        onKeyDown={(event) => {
          if (event.key !== "ArrowDown") return;
          event.preventDefault();
          show(event.currentTarget);
        }} />
      <ContextMenu open={Boolean(at)} label={label} className="terminal-menu"
        at={at ? { x: at.left, y: at.bottom, endX: at.right, endY: at.top } : { x: 0, y: 0 }}
        items={at ? items() : []} onClose={() => setAt(undefined)} />
    </>
  );
}

export function TerminalChooser({ instances, shown, onSelect, labels }: {
  instances: TerminalInstance[];
  shown: TerminalInstance;
  onSelect: (key: number, takeKeyboard: boolean) => void;
  labels: AppCopy;
}) {
  return <TerminalMenu label={terminalCopy(labels).switch} icon="collapse" items={() => instances.map((tab) => ({
    id: String(tab.key),
    label: fill(labels.terminalTabLabel, { ordinal: tab.ordinal, checkout: tab.checkout.name }),
    detail: tab.status === "exited" ? fill(labels.terminalExited, { code: tab.exitCode }) : tab.checkout.path,
    icon: tab.checkout.key ? "worktree" : "shell",
    checked: tab.key === shown.key,
    run: () => onSelect(tab.key, true),
  }))} />;
}

type ViewProps = { shown: TerminalInstance; labels: AppCopy };

export function TerminalActions({ shown, labels, restart, checkout }: ViewProps & { restart: () => void; checkout: string }) {
  const t = terminalCopy(labels);
  const items = (): ContextMenuItem[] => {
    const entries: ContextMenuItem[] = [
      { id: "focus", label: t.focus, icon: "keyboard", run: () => shown.view.current?.focus() },
      { id: "select", label: t.select, icon: "fileText", disabled: shown.status === "starting", run: () => {
        shown.view.current?.selectAll();
        shown.view.current?.focus();
      } },
    ];
    if (shown.managedGeneration === undefined) {
      entries.push({ kind: "separator" }, {
        id: "restart", label: t.restart, detail: fill(t.restartHint, { checkout }), icon: "refresh", danger: true, run: restart,
      });
    }
    return entries;
  };
  return <TerminalMenu label={t.actions} icon="more" items={items} />;
}

/** These operate on the display only: never type a command, reset the parser or disturb a job. */
export function TerminalTools({ shown, labels }: ViewProps) {
  const t = terminalCopy(labels);
  const pending = shown.status === "starting";
  const invoke = (command: "scrollToTop" | "scrollToBottom" | "clear") => {
    const terminal = shown.view.current;
    if (!terminal) return;
    terminal[command]();
    terminal.focus();
  };
  return (
    <div className="terminal-tools" role="group" aria-label={t.tools}>
      <IconButton size="sm" label={t.top} disabled={pending} icon={<Icon name="moveUp" size={15} />} onClick={() => invoke("scrollToTop")} />
      <IconButton size="sm" label={t.bottom} disabled={pending} icon={<Icon name="moveDown" size={15} />} onClick={() => invoke("scrollToBottom")} />
      <IconButton size="sm" label={t.clear} disabled={pending} icon={<Icon name="clearLog" size={15} />} onClick={() => invoke("clear")} />
    </div>
  );
}
