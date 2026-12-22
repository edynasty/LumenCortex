import type { ReactNode } from "react";

type Props = {
  label: string;
  children: ReactNode;
  /** Where the bubble sits: above the control (default) or to its right, vertically centred. */
  side?: "top" | "right";
  /** The control already has this name, so the bubble is hidden from assistive technology. */
  decorative?: boolean;
};

export function Tooltip({ label, children, side = "top", decorative = false }: Props) {
  return (
    <span className={`desktop-tooltip ${side === "right" ? "is-right" : ""}`.trim()}>
      {children}
      <span className="desktop-tooltip-content" role={decorative ? undefined : "tooltip"} aria-hidden={decorative || undefined}>{label}</span>
    </span>
  );
}
