import { regionErrorKind } from "../../lib/region-error";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { scmCopy } from "./scm-copy";

export type GitProblem = "repository" | "unsupported" | "denied" | "error";

/** Wails may reject with either a string or an Error. Never render the diagnostic (it can include paths). */
export function gitProblem(error: unknown): GitProblem {
  const message = error instanceof Error ? error.message : String(error);
  if (/\b(?:NOT_GIT_REPOSITORY|not a git repository|no git repository)\b/i.test(message)) return "repository";
  if (/\bNOT_SUPPORTED\b/i.test(message)) return "unsupported";
  if (/\b(?:PERMISSION_DENIED|WORKSPACE_UNTRUSTED)\b/i.test(message)) return "denied";
  return regionErrorKind(error);
}

export function GitReadError({ problem, labels, workspace, onOpenFolder, onRetry, message, history = false }: {
  problem: GitProblem;
  labels: AppCopy;
  workspace?: string;
  onOpenFolder?: () => void;
  onRetry: () => void;
  message: string;
  history?: boolean;
}) {
  const t = scmCopy(labels);
  const unavailable = problem === "repository" || problem === "unsupported";
  return (
    <div className="scm-blank" role={problem === "error" ? "alert" : "status"}>
      <Icon name={unavailable ? "worktree" : "stale"} size={22} />
      {unavailable ? (
        <>
          <strong>{history && problem === "unsupported" ? t.unsupportedLog : t.unavailable}</strong>
          {workspace && <code dir="auto">{workspace}</code>}
          {(!history || problem !== "unsupported") && <p>{t.unavailableHint}</p>}
          {onOpenFolder && <Button icon={<Icon name="projectOpen" size={14} />} onClick={onOpenFolder}>{t.openFolder}</Button>}
        </>
      ) : (
        <>
          <strong>{problem === "denied" ? t.denied : message}</strong>
          <Button size="sm" onClick={onRetry}>{labels.retry}</Button>
        </>
      )}
    </div>
  );
}
