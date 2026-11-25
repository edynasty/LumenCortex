import { LumenIndicator } from "./LumenIndicator";

type Props = {
  label: string;
  compact?: boolean;
  /** Accent when the wait is an agent running; neutral (the default) while data loads. */
  tone?: "accent" | "neutral";
};

export function LoadingState({ label, compact = false, tone = "neutral" }: Props) {
  return (
    <div
      className={`desktop-loading-state ${compact ? "compact" : ""}`}
      role="status"
      aria-live="polite"
    >
      <LumenIndicator size={14} tone={tone} />
      <span>{label}</span>
    </div>
  );
}
