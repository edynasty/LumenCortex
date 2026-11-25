/*
 * The activity indicator, the one moving glyph in the app (docs/motion-design.md section 4): a ring on
 * the icon grid, the size and stroke of the status circles it stands among (done, failed, interrupted),
 * with a light that runs round it and fades out behind itself. Accent while an agent runs, neutral while
 * data loads. It always sits beside a text label, which carries the state, so it is hidden from assistive
 * technology; under reduced motion it holds still. Design: docs/desktop-2.0/DESIGN_DECISIONS.md LC-D10,
 * design lab plate "activity".
 *
 * Only the wrapper's transform animates (base.css, lumen-turn), so the compositor turns it and the SVG is
 * never repainted. Every ring's animation starts at the document timeline's origin, so the tab, the
 * sidebar row and the thread's own indicators turn in step, whenever each one mounted. A hidden ancestor
 * (display: none) cancels the animation and showing it again starts a new one, as does turning reduced
 * motion off, so the new one is pinned when it starts.
 */
import { useId, useLayoutEffect, useRef } from "react";
import { ICON_STROKE } from "./icons";

const C = 12;
const R = 10;
function at(deg: number): [number, number] {
  const t = (deg * Math.PI) / 180;
  return [C + R * Math.sin(t), C - R * Math.cos(t)];
}
function arc(from: number, to: number): string {
  const [x1, y1] = at(from);
  const [x2, y2] = at(to);
  return `M${x1.toFixed(3)} ${y1.toFixed(3)}A${R} ${R} 0 0 1 ${x2.toFixed(3)} ${y2.toFixed(3)}`;
}
// The head is at twelve o'clock and the tail runs 300° back round the ring, in two arcs under 180° each:
// along such an arc a linear gradient on its chord changes monotonically, so the tail fades evenly.
const HEAD = at(0);
const MID = at(210);
const END = at(60);
const TAIL_FAR = arc(60, 210);
const TAIL_NEAR = arc(210, 360);

type Props = { size?: number; tone?: "accent" | "neutral"; className?: string };

function pinToTimeline(el: Element | null) {
  for (const animation of el?.getAnimations?.() ?? []) animation.startTime = 0;
}

export function LumenIndicator({ size = 14, tone = "accent", className }: Props) {
  const id = useId().replace(/:/g, "");
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => pinToTimeline(ref.current), []);
  return (
    <span
      ref={ref}
      className={`lumen-indicator is-${tone}${className ? ` ${className}` : ""}`}
      style={{ width: size, height: size }}
      aria-hidden="true"
      onAnimationStart={(event) => pinToTimeline(event.currentTarget)}
    >
      <svg viewBox="0 0 24 24" width={size} height={size} fill="none" strokeWidth={ICON_STROKE}>
        <defs>
          <linearGradient id={`${id}-near`} gradientUnits="userSpaceOnUse" x1={MID[0]} y1={MID[1]} x2={HEAD[0]} y2={HEAD[1]}>
            <stop offset="0" stopColor="currentColor" stopOpacity={0.4} />
            <stop offset="1" stopColor="currentColor" />
          </linearGradient>
          <linearGradient id={`${id}-far`} gradientUnits="userSpaceOnUse" x1={END[0]} y1={END[1]} x2={MID[0]} y2={MID[1]}>
            <stop offset="0" stopColor="currentColor" stopOpacity={0} />
            <stop offset="1" stopColor="currentColor" stopOpacity={0.4} />
          </linearGradient>
        </defs>
        <circle cx={C} cy={C} r={R} stroke="currentColor" strokeOpacity={0.16} />
        <path d={TAIL_FAR} stroke={`url(#${id}-far)`} />
        <path d={TAIL_NEAR} stroke={`url(#${id}-near)`} />
        <circle cx={HEAD[0]} cy={HEAD[1]} r={ICON_STROKE / 2} fill="currentColor" />
      </svg>
    </span>
  );
}
