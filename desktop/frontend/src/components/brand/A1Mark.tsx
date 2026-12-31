import { useId, useSyncExternalStore } from "react";
import appIcon from "../../../../build/appicon.svg";
import smallAppIcon from "../../../../build/appicon-small.svg";

type MarkProps = { size?: number; className?: string; title?: string; variant?: "flat" | "glass" };

/**
 * WKWebView caches the brush painted for a gradient id: repainting the same id with the theme's new
 * custom properties can leave the previous brush on screen. The id therefore carries the ground it
 * was painted on, including live colours when the palette family stays "custom".
 */
function markGroundKey(): string {
  const { dataset, style } = document.documentElement;
  const custom = dataset.palette === "custom"
    ? ["--p-soft", "--p-day", "--p-night", "--p-night-mark", "--p-deep"]
        .map(name => style.getPropertyValue(name).replace(/[^a-f0-9]/gi, "")).join("-")
    : "";
  return `${dataset.theme ?? "dark"}-${dataset.palette ?? "default"}-${custom}`;
}

function subscribeGround(change: () => void) {
  const observer = new MutationObserver(change);
  observer.observe(document.documentElement, {
    attributes: true, attributeFilter: ["data-theme", "data-palette", "style"],
  });
  return () => observer.disconnect();
}

// Three identical ribbons turn around the triangle's centroid. a1-flat.svg is
// the fixed dark-ground version for the native panel, independent of WebKit.
export function BrandMark({ size = 20, className, title = "LumenCortex", variant = size >= 32 ? "glass" : "flat" }: MarkProps) {
  const id = useId().replace(/:/g, "");
  const ground = useSyncExternalStore(subscribeGround, markGroundKey, () => "default");
  const paintID = `${id}-${ground}`;
  const outer = variant === "glass" ? `url(#${paintID}-ribbon)` : "var(--mark-face)";
  return (
    <svg key={ground} width={size} height={size} viewBox="0 0 188 163" className={`a1-mark ${className ?? ""}`}
      role={title ? "img" : undefined} aria-label={title || undefined} aria-hidden={!title || undefined}>
      {title && <title>{title}</title>}
      <defs>
        <linearGradient id={`${paintID}-ribbon`} x1="0" y1="0" x2=".8" y2="1">
          <stop offset="0" style={{ stopColor: "var(--mark-face)" }} />
          <stop offset=".57" style={{ stopColor: "var(--mark-edge)" }} />
          <stop offset="1" style={{ stopColor: "var(--mark-shadow)" }} />
        </linearGradient>
        <linearGradient id={`${paintID}-accent`} x1="0" y1="0" x2=".8" y2="1">
          <stop offset="0" style={{ stopColor: "var(--mark-light)" }} />
          <stop offset=".52" style={{ stopColor: "var(--mark-mid)" }} />
          <stop offset="1" style={{ stopColor: "var(--mark-deep)" }} />
        </linearGradient>
      </defs>
      {[0, 120, 240].map(angle => (
        <g key={angle} transform={`rotate(${angle} 94 108.6)`}>
          <path d="M94 0 162 118H140L83 19Z" fill={outer} />
          <path d="M79.5 25 133 118H119L72.5 37Z" fill={`url(#${paintID}-accent)`} />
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
