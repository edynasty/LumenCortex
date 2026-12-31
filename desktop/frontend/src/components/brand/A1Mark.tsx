import { useId } from "react";
import appIcon from "../../../../build/appicon.svg";
import smallAppIcon from "../../../../build/appicon-small.svg";

type MarkProps = { size?: number; className?: string; title?: string; variant?: "flat" | "glass" };

// Three identical ribbons turn around the triangle's centroid. a1-flat.svg is
// the fixed dark-ground version for the native panel, independent of WebKit.
export function BrandMark({ size = 20, className, title = "LumenCortex", variant = size >= 32 ? "glass" : "flat" }: MarkProps) {
  const id = useId().replace(/:/g, "");
  const outer = variant === "glass" ? `url(#${id}-ribbon)` : "var(--mark-face)";
  return (
    <svg width={size} height={size} viewBox="0 0 188 163" className={`a1-mark ${className ?? ""}`}
      role={title ? "img" : undefined} aria-label={title || undefined} aria-hidden={!title || undefined}>
      {title && <title>{title}</title>}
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

/** Preview the same size-specific artwork used by the macOS iconset. */
export function AppIcon({ size = 64 }: { size?: number }) {
  return <img src={size <= 32 ? smallAppIcon : appIcon} width={size} height={size} alt="LumenCortex" className="a1-app-icon" />;
}
