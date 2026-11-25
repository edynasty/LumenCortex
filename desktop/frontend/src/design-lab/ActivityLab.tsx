/*
 * Design lab: the activity indicator (an agent running, data loading). C is the shipped LumenIndicator;
 * the A1 turn it replaced and the other candidates are lab-only renderings on the same icon grid (r 10,
 * ICON_STROKE). Each can be drawn still at a phase of its turn, so one captured image shows how it moves
 * (the capture runs with reduced motion).
 */
import type { CSSProperties } from "react";
import { useId } from "react";
import { BrandMark } from "../components/brand/A1Mark";
import { ICON_STROKE } from "../components/primitives/icons";
import { LumenIndicator } from "../components/primitives/LumenIndicator";

const C = 12;
const R = 10;
const SW = ICON_STROKE;

function point(deg: number, r = R): [number, number] {
  const t = (deg * Math.PI) / 180;
  return [C + r * Math.sin(t), C - r * Math.cos(t)];
}
/** Clockwise arc from `from` to `to` degrees, 0 at twelve o'clock. */
function arc(from: number, to: number): string {
  const [x1, y1] = point(from);
  const [x2, y2] = point(to);
  return `M ${x1.toFixed(3)} ${y1.toFixed(3)} A ${R} ${R} 0 ${to - from > 180 ? 1 : 0} 1 ${x2.toFixed(3)} ${y2.toFixed(3)}`;
}

export type Candidate = "a1" | "dots" | "arc" | "comet" | "comet-track" | "orbit" | "aperture";

type Props = { kind: Candidate; size: number; tone?: "accent" | "neutral"; phase?: number };

/** One candidate at one size. `phase` (0–1) draws it still at that point of its turn; without it, it turns. */
export function Indicator({ kind, size, tone = "accent", phase }: Props) {
  if (kind === "a1") {
    // The A1 turn as it shipped until LC-D10: the flat mark, a third of a turn at a time, off-centre.
    const turn = phase === undefined ? undefined : [0, 120, 240][Math.floor(phase * 3) % 3];
    return (
      <span className={`lab-a1${turn === undefined ? " is-turning" : ""}`} style={{ "--lab-turn": `${turn ?? 0}deg` } as CSSProperties}>
        <BrandMark size={size} variant="flat" />
      </span>
    );
  }
  if (kind === "dots") {
    return <span className="lab-dots" aria-hidden><i /><i /><i /></span>;
  }
  const turn = phase === undefined ? undefined : kind === "aperture" ? Math.floor(phase * 8) * 45 : phase * 360;
  const still = turn === undefined ? undefined : ({ transform: `rotate(${turn.toFixed(1)}deg)` } as CSSProperties);
  if (kind === "comet-track") {
    return <span className="lab-ind" style={still}><LumenIndicator size={size} tone={tone} /></span>;
  }
  const style = { width: size, height: size, color: tone === "accent" ? "var(--accent)" : "var(--fg-3)", ...still } as CSSProperties;
  return (
    <span className={`lab-ind lab-ind-${kind}${turn === undefined ? " is-turning" : ""}`} style={style} aria-hidden>
      <Glyph kind={kind} />
    </span>
  );
}

function Glyph({ kind }: { kind: "arc" | "comet" | "orbit" | "aperture" }) {
  const id = useId().replace(/:/g, "");
  switch (kind) {
    case "arc":
      return (
        <svg viewBox="0 0 24 24" width="100%" height="100%" fill="none" stroke="currentColor" strokeWidth={SW}>
          <circle cx={C} cy={C} r={R} opacity={0.2} />
          <path d={arc(0, 100)} strokeLinecap="round" />
        </svg>
      );
    case "comet": {
      const [hx, hy] = point(360);
      const [mx, my] = point(210);
      const [tx, ty] = point(60);
      return (
        <svg viewBox="0 0 24 24" width="100%" height="100%" fill="none" strokeWidth={SW}>
          <defs>
            <linearGradient id={`${id}-near`} gradientUnits="userSpaceOnUse" x1={mx} y1={my} x2={hx} y2={hy}>
              <stop offset="0" stopColor="currentColor" stopOpacity={0.4} />
              <stop offset="1" stopColor="currentColor" stopOpacity={1} />
            </linearGradient>
            <linearGradient id={`${id}-far`} gradientUnits="userSpaceOnUse" x1={tx} y1={ty} x2={mx} y2={my}>
              <stop offset="0" stopColor="currentColor" stopOpacity={0} />
              <stop offset="1" stopColor="currentColor" stopOpacity={0.4} />
            </linearGradient>
          </defs>
          <path d={arc(60, 210)} stroke={`url(#${id}-far)`} />
          <path d={arc(210, 360)} stroke={`url(#${id}-near)`} />
          <circle cx={hx} cy={hy} r={SW / 2} fill="currentColor" />
        </svg>
      );
    }
    case "orbit":
      return (
        <svg viewBox="0 0 24 24" width="100%" height="100%" fill="currentColor">
          {([[0, 2.6, 1], [120, 2.1, 0.6], [240, 1.6, 0.3]] as const).map(([deg, r, o]) => {
            const [x, y] = point(-deg, 7.5);
            return <circle key={deg} cx={x} cy={y} r={r} opacity={o} />;
          })}
        </svg>
      );
    case "aperture":
      return (
        <svg viewBox="0 0 24 24" width="100%" height="100%" fill="none" stroke="currentColor" strokeWidth={SW} strokeLinecap="round">
          {Array.from({ length: 8 }, (_, i) => {
            const [x1, y1] = point(-i * 45, 5);
            const [x2, y2] = point(-i * 45, 9.5);
            return <line key={i} x1={x1} y1={y1} x2={x2} y2={y2} opacity={1 - i * 0.11} />;
          })}
        </svg>
      );
  }
}

export const CANDIDATES: Array<{ kind: Candidate; name: string; note: string }> = [
  { kind: "a1", name: "旧 · A1 三分转", note: "描摹的品牌轮廓 + 固定渐变；120° 一停一转，转轴偏心（50% 55%）" },
  { kind: "dots", name: "旧 · 三点", note: "LoadingState：聊天里的\u201c正在输入\u201d，不是加载" },
  { kind: "arc", name: "A · 弧", note: "淡轨道 + 100° 圆头弧（GitHub / VS Code 一类）" },
  { kind: "comet", name: "B · 流光", note: "300° 渐隐尾 + 圆头，无轨道" },
  { kind: "comet-track", name: "C · 流光环 · 采用", note: "B 加 16% 轨道：外形始终是完整的圆，与状态图标同尺寸同描边" },
  { kind: "orbit", name: "D · 三点环行", note: "三点成三角（呼应 A1 的三角），大小、透明度递减" },
  { kind: "aperture", name: "E · 光圈", note: "macOS 原生样式，8 辐条，8 步一圈" },
];

const SIZES = [12, 14, 16, 20, 48];
const PHASES = [0, 0.125, 0.25, 0.375, 0.5, 0.625, 0.75, 0.875];

/** Every candidate at every size, and still frames through one turn. */
export function ActivityMatrix() {
  return (
    <div className="lab-activity-matrix">
      <span />
      {SIZES.map((size) => <span key={size} className="lab-activity-col">{size}px</span>)}
      <span className="lab-activity-col">一圈的 8 个相位（20px 静帧）</span>
      {CANDIDATES.map(({ kind, name, note }) => (
        <div key={kind} className="lab-activity-row">
          <span className="lab-activity-name"><b>{name}</b><small>{note}</small></span>
          {SIZES.map((size) => <span key={size} className="lab-activity-cell"><Indicator kind={kind} size={size} phase={0.08} /></span>)}
          <span className="lab-activity-phases">
            {kind === "dots" ? <Indicator kind={kind} size={20} /> : PHASES.map((phase) => <Indicator key={phase} kind={kind} size={20} phase={phase} />)}
          </span>
        </div>
      ))}
    </div>
  );
}
