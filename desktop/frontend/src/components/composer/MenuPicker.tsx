import { Fragment, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { AnchoredPopover, type PopoverPlacement } from "../primitives/AnchoredPopover";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import type { PickerOption } from "./ComposerPickers";
import "./composer.css";

type PickerProps = {
  ariaLabel: string;
  value: string;
  /** `apart`: a line sets the option off from the ones before it. */
  options: (PickerOption & { apart?: boolean; title?: string })[];
  disabled?: boolean;
  onChange: (value: string) => void;
};

/** What the arrow keys move through: the options and the footer action. */
const MENU_ITEMS = '[role="menuitemradio"]:not([disabled]), [role="menuitem"]:not([disabled])';

/**
 * A compact chip that opens a radio menu (project, runtime, policy, agent, delegation, effort). The
 * options carry their own icon and a description line under the name; an optional footer action after
 * a separator leads to where the choices are managed. Opening (click, Enter, Space, ArrowDown or
 * ArrowUp on the chip) moves focus to the checked option; arrow keys move through the menu (the footer
 * included), Enter picks, Esc closes and returns focus to the chip.
 */
export function MenuPicker({ ariaLabel, value, options, placeholder, disabled, disabledReason, collapsible, placement = "above-start", footer, controls, children, onChange }: PickerProps & {
  /** An alternative to the radio list, and controls that stay mounted while switching views. */
  children?: ReactNode;
  controls?: ReactNode;
  placeholder: string;
  /** Narrow composers show only the icon; the accessible name still carries the choice. */
  collapsible?: boolean;
  /** Why the control is capped (Ask mode); shown on the disabled chip. */
  disabledReason?: string;
  /** Right-side controls anchor their menu to the right edge so it stays in the viewport. */
  placement?: PopoverPlacement;
  /** A last item after a separator, e.g. "Manage agents…". */
  footer?: { label: string; icon?: IconName; onSelect: () => void };
}) {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const selected = options.find((option) => option.value === value);
  const custom = Boolean(children);

  // Focus goes into the menu on open (the checked option, else the first) and back to the chip on
  // close, so Esc or a pick keeps the toolbar keyboard flow.
  useEffect(() => {
    if (!open) return;
    const anchor = triggerRef.current?.parentElement;
    const checked = anchor?.querySelector<HTMLButtonElement>('[role="menuitemradio"][aria-checked="true"]:not([disabled])');
    (checked ?? anchor?.querySelector<HTMLElement>(custom ? 'input[type="range"]' : MENU_ITEMS))?.focus({ preventScroll: custom });
    return () => {
      // Tab and a press outside already chose a different focus target.
      if (document.activeElement === document.body || anchor?.contains(document.activeElement)) triggerRef.current?.focus();
    };
  }, [open, custom]);

  const onTriggerKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (open || (event.key !== "ArrowDown" && event.key !== "ArrowUp")) return;
    event.preventDefault();
    setOpen(true);
  };

  const onMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const items = [...event.currentTarget.querySelectorAll<HTMLButtonElement>(MENU_ITEMS)];
    if (!items.length) return;
    const current = items.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const next = current < 0 ? 0 : (current + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
      items[next].focus();
    } else if (event.key === "Home") {
      event.preventDefault();
      items[0].focus();
    } else if (event.key === "End") {
      event.preventDefault();
      items[items.length - 1].focus();
    }
  };

  return (
    <span className="popover-anchor">
      <button
        ref={triggerRef}
        type="button"
        className={`chip${collapsible ? " is-collapsible" : ""}`}
        title={disabled && disabledReason ? disabledReason : selected?.title ?? (collapsible ? selected?.label ?? placeholder : undefined)}
        disabled={disabled}
        onClick={() => setOpen(!open)}
        onKeyDown={onTriggerKeyDown}
        aria-haspopup={controls ? "dialog" : "menu"}
        aria-expanded={open}
        aria-label={`${ariaLabel}: ${selected?.label ?? placeholder}`}
      >
        {selected?.icon && <Icon name={selected.icon} size={14} />}
        <span className="chip-label">{selected?.label ?? placeholder}</span>
        <Icon name="collapse" size={12} className="chip-caret" />
      </button>
      <AnchoredPopover open={open} onClose={() => setOpen(false)} placement={placement} label={ariaLabel} className={controls ? "option-menu with-controls" : "option-menu"}>
        {children ?? <GlideList row=".menu-item" current='[aria-checked="true"]' className="menu" role="menu" aria-label={ariaLabel} onKeyDown={onMenuKeyDown}>
          {options.map((option, index) => (
            <Fragment key={option.value}>
              {option.apart && index > 0 && <div role="separator" className="menu-sep" />}
              <button
                type="button"
                role="menuitemradio"
                aria-checked={option.value === value}
                data-mark-key={option.value}
                title={option.title}
                className="menu-item"
                onClick={() => {
                  setOpen(false);
                  onChange(option.value);
                }}
              >
                {option.icon && <Icon name={option.icon} size={15} />}
                <span className="menu-item-body">
                  <span>{option.label}</span>
                  {option.description && <span className="menu-item-sub">{option.description}</span>}
                </span>
                <span className="option-check" aria-hidden="true">{option.value === value && <Icon name="checkmark" size={14} className="menu-check" />}</span>
              </button>
            </Fragment>
          ))}
          {footer && (
            <>
              <div role="separator" className="menu-sep" />
              <button
                type="button"
                role="menuitem"
                className="menu-item"
                onClick={() => {
                  setOpen(false);
                  footer.onSelect();
                }}
              >
                <Icon name={footer.icon ?? "tune"} size={15} />
                <span className="menu-item-body"><span>{footer.label}</span></span>
                <Icon name="expand" size={13} />
              </button>
            </>
          )}
        </GlideList>}
        {controls}
      </AnchoredPopover>
    </span>
  );
}
