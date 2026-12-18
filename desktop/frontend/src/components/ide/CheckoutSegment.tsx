/*
 * The command center's checkout segment (module-3-ide/DESIGN.md §4.7–4.8): the checkout the IDE works
 * on, always on screen, with how it got there (a link while following the current session, a pin when
 * pinned) and a warning glyph, not a colour alone, when the intended checkout could not be read. A
 * click opens the menu: "Follow the current session" as a checkbox, then the checkouts to pin as
 * radios (the project checkout, then the distinct worktrees of the open sessions, read when the menu
 * opens).
 */
import { useEffect, useRef, useState, type MouseEvent } from "react";
import { loadCheckoutChoices, type CheckoutChoice } from "../../app/hooks/useTether";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { baseName } from "../../workbench/ide/resources";
import type { Checkout, Tether } from "../../workbench/store/types";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { checkoutName } from "./checkout-endpoint";

export type CheckoutSegmentProps = {
  workspace: string;
  checkout: Checkout;
  tether: Tether;
  /** Why the intended checkout could not be read; "" when the one in front is the intended one. */
  error: string;
  /** The open sessions whose worktrees the menu offers (useTether's openSessions). */
  sessionIds: string[];
  sessionTitle: (sessionId: string) => string;
  /** Pins the IDE to a session's checkout ("" = the project's), or follows again (null). */
  onPin: (pinned: string | null) => void;
};

type Props = CheckoutSegmentProps & { labels: AppCopy };

/**
 * The checkout menu and what the checkout is called, for the command center's segment and the IDE
 * status bar (DT-01e): one menu, opened from either. `open` places it at a point; `endY` lets it flip
 * up from a control at the bottom of the window.
 */
export function useCheckoutMenu({ workspace, checkout, tether, error, sessionIds, sessionTitle, onPin, labels }: Props) {
  const [menuAt, setMenuAt] = useState<{ x: number; y: number; endY?: number } | null>(null);
  const [choices, setChoices] = useState<CheckoutChoice[] | null>(null);
  const opened = useRef(0);
  const following = tether.pinned === null;
  const name = checkoutName(checkout, labels);
  const path = checkout.key || workspace;

  // Read the open sessions' worktrees each time the menu opens; a later opening wins.
  useEffect(() => {
    if (!menuAt) return;
    const request = ++opened.current;
    setChoices(null);
    void loadCheckoutChoices(sessionIds).then((next) => {
      if (request === opened.current) setChoices(next);
    });
  }, [menuAt]);

  const mode = following
    ? fill(labels.ideTetherFollowing, { session: tether.followed ? sessionTitle(tether.followed) : labels.scmCheckout })
    : labels.ideTetherPinned;
  const errorText = error ? fill(labels.ideTetherError, { error }) : "";
  const hint = [errorText, `${mode} · ${path}`].filter(Boolean).join("\n");

  const listed = choices ?? [];
  // The checkout in front is always offered, even when its session is no longer open.
  const shown = checkout.key !== "" && !listed.some((choice) => choice.checkout.key === checkout.key)
    ? [{ session: checkout.session, checkout }, ...listed]
    : listed;
  const items: ContextMenuItem[] = [
    {
      id: "follow",
      label: labels.ideTetherFollow,
      icon: "link",
      checked: following,
      toggle: true,
      // Leaving follow pins what is on screen, so nothing moves.
      run: () => onPin(following ? checkout.session : null),
    },
    { kind: "separator" },
    {
      id: "project",
      label: labels.scmCheckout,
      detail: baseName(workspace) || workspace,
      icon: "local",
      checked: checkout.key === "",
      run: () => onPin(""),
    },
    ...shown.map((choice): ContextMenuItem => ({
      id: `wt:${choice.checkout.key}`,
      label: checkoutName(choice.checkout, labels),
      detail: sessionTitle(choice.session),
      icon: "worktree",
      checked: checkout.key === choice.checkout.key,
      run: () => onPin(choice.session),
    })),
    ...(choices === null ? [{ id: "reading", label: labels.ideTetherReading, disabled: true, run: () => undefined }] : []),
  ];

  return {
    name,
    mode,
    hint,
    following,
    /** The accessible name of a control that opens the menu. */
    ariaLabel: `${labels.ideCheckoutTarget}: ${name}. ${mode}${errorText ? `. ${errorText}` : ""}`,
    expanded: menuAt !== null,
    open: setMenuAt,
    menu: <ContextMenu open={menuAt !== null} at={menuAt ?? { x: 0, y: 0 }} label={labels.ideTetherMenu} items={items} onClose={() => setMenuAt(null)} />,
  };
}

export function CheckoutSegment(props: Props) {
  const { checkout, error } = props;
  const menu = useCheckoutMenu(props);
  const open = (event: MouseEvent<HTMLButtonElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    menu.open({ x: rect.left, y: rect.bottom + 4 });
  };

  return (
    <>
      <button
        type="button"
        className={`command-center-checkout ${error ? "is-error" : ""}`}
        aria-label={menu.ariaLabel}
        aria-haspopup="menu"
        aria-expanded={menu.expanded}
        title={menu.hint}
        onClick={open}
      >
        {error ? <Icon name="stale" size={13} className="command-center-warn" /> : <Icon name={checkout.key === "" ? "local" : "worktree"} size={13} />}
        <span className="command-center-branch">{menu.name}</span>
        <Icon name={menu.following ? "link" : "pin"} size={11} className="command-center-mode" />
      </button>
      {menu.menu}
    </>
  );
}
