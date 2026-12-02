import { CircleHelp, GitBranch, HardDrive } from "lucide-react";
import type { SessionRuntimeView } from "../../types";

type Props = {
  runtime: SessionRuntimeView;
  localLabel: string;
  worktreeLabel: string;
  /** A runtime Core's row does not record (a worktree without a checkout, or a malformed record): not local. */
  unknownLabel: string;
  compact?: boolean;
};

export function RuntimeIdentity({ runtime, localLabel, worktreeLabel, unknownLabel, compact = false }: Props) {
  if (runtime.kind === "worktree") {
    return (
      <span className={`runtime-identity worktree ${compact ? "compact" : ""}`} title={runtime.path}>
        <GitBranch size={compact ? 11 : 12} strokeWidth={1.7} aria-hidden />
        <span>{worktreeLabel}</span>
        {runtime.branch && <code>{runtime.branch}</code>}
        {!compact && runtime.base && <small>base {runtime.base}</small>}
        {!compact && runtime.path && <small className="runtime-path">{runtime.path}</small>}
      </span>
    );
  }
  if (runtime.kind === "unknown") {
    return (
      <span className={`runtime-identity unknown ${compact ? "compact" : ""}`}>
        <CircleHelp size={compact ? 11 : 12} strokeWidth={1.7} aria-hidden />
        <span>{unknownLabel}</span>
      </span>
    );
  }
  return (
    <span className={`runtime-identity local ${compact ? "compact" : ""}`} title={runtime.path}>
      <HardDrive size={compact ? 11 : 12} strokeWidth={1.7} aria-hidden />
      <span>{localLabel}</span>
    </span>
  );
}
