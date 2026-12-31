import { useId } from "react";
import glassUrl from "./a1-glass.png";

type MarkProps = { size?: number; className?: string; title?: string; variant?: "flat" | "glass" };

// Three identical ribbons turn around the triangle's centroid. a1-flat.svg is
// the fixed dark-ground version for the native panel, independent of WebKit.
export function BrandMark({ size = 20, className, title = "LumenCortex", variant = size >= 32 ? "glass" : "flat" }: MarkProps) {
  const id = useId().replace(/:/g, "");
  const outer = variant === "glass" ? `url(#${id}-ribbon)` : "var(--mark-face)";
  return (
    <svg width={size} height={size} viewBox="0 0 188 163" className={`a1-mark ${className ?? ""}`} role="img" aria-label={title}>
      <title>{title}</title>
      <defs>
        <linearGradient id={`${id}-ribbon`} x1="0" y1="0" x2=".8" y2="1">
          <stop offset="0" style={{ stopColor: "var(--mark-face)" }} />
          <stop offset=".57" style={{ stopColor: "var(--mark-edge)" }} />
          <stop offset="1" style={{ stopColor: "var(--mark-shadow)" }} />
        </linearGradient>
        <linearGradient id={`${id}-accent`} x1="0" y1="0" x2=".8" y2="1">
          <stop offset="0" style={{ stopColor: "var(--mark-light)" }} />
          <stop offset=".52" style={{ stopColor: "var(--mark-mid)" }} />
          <stop offset="1" style={{ stopColor: "var(--mark-deep)" }} />
        </linearGradient>
      </defs>
      {[0, 120, 240].map(angle => (
        <g key={angle} transform={`rotate(${angle} 94 108.6)`}>
          <path d="M94 0 162 118H140L83 19Z" fill={outer} />
          <path d="M79.5 25 133 118H119L72.5 37Z" fill={`url(#${id}-accent)`} />
        </g>
      ))}
      <path d="M94 96 104 114H84Z" fill={outer} />
    </svg>
  );
}

/** App icon preview: the macOS tile with the approved glass mark. */
export function AppIcon({ size = 64 }: { size?: number }) {
  const id = useId().replace(/:/g, "");
  return (
    <svg width={size} height={size} viewBox="0 0 1024 1024" role="img" aria-label="LumenCortex" className="a1-app-icon">
      <title>LumenCortex</title>
      <defs>
        <linearGradient id={`${id}-tile`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#123a86" />
          <stop offset="0.55" stopColor="#0a2152" />
          <stop offset="1" stopColor="#061433" />
        </linearGradient>
        <radialGradient id={`${id}-glow`} cx="0.5" cy="0.52" r="0.5">
          <stop offset="0" stopColor="#3d8bff" stopOpacity="0.45" />
          <stop offset="1" stopColor="#3d8bff" stopOpacity="0" />
        </radialGradient>
        <linearGradient id={`${id}-rim`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#9cc8ff" stopOpacity="0.55" />
          <stop offset="0.4" stopColor="#9cc8ff" stopOpacity="0.08" />
          <stop offset="1" stopColor="#9cc8ff" stopOpacity="0.25" />
        </linearGradient>
      </defs>
      {/* macOS icon grid: 824 px body, 185 px corner radius, centred on the 1024 canvas. */}
      <rect x="100" y="100" width="824" height="824" rx="185" fill={`url(#${id}-tile)`} />
      <rect x="100" y="100" width="824" height="824" rx="185" fill={`url(#${id}-glow)`} />
      <rect x="102" y="102" width="820" height="820" rx="183" fill="none" stroke={`url(#${id}-rim)`} strokeWidth="4" />
      <svg x="178" y="190" width="668" height="644" viewBox="39 59 337 297">
        <image href={glassUrl} x={39} y={59} width={337} height={297} />
      </svg>
    </svg>
  );
}
