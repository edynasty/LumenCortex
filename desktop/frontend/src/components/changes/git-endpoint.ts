import { bridge } from "../../lib/bridge";
import type { GitActionResult, GitDiff, GitStatus } from "../../types";

export type DiffScope = "worktree" | "staged";

/** Git in one checkout: a session's worktree, or the project's own. Every call is Core's. */
export type GitEndpoint = {
  status: () => Promise<GitStatus>;
  diff: (path: string, staged: boolean) => Promise<GitDiff>;
  stage: (path: string) => Promise<GitActionResult>;
  unstage: (path: string) => Promise<GitActionResult>;
  revert: (path: string) => Promise<GitActionResult>;
  commit: (message: string) => Promise<GitActionResult>;
  push: () => Promise<GitActionResult>;
};

export function sessionGitEndpoint(sessionId: string): GitEndpoint {
  return {
    status: () => bridge.sessionGitStatus(sessionId),
    diff: (path, staged) => bridge.sessionGitDiff(sessionId, path, staged),
    stage: (path) => bridge.sessionGitStage(sessionId, path),
    unstage: (path) => bridge.sessionGitUnstage(sessionId, path),
    revert: (path) => bridge.sessionGitRevert(sessionId, path),
    commit: (message) => bridge.sessionGitCommit(sessionId, message),
    push: () => bridge.sessionGitPush(sessionId),
  };
}

export function checkoutGitEndpoint(): GitEndpoint {
  return {
    status: () => bridge.gitStatus(),
    diff: (path, staged) => bridge.gitDiff(path, staged),
    stage: (path) => bridge.gitStage(path),
    unstage: (path) => bridge.gitUnstage(path),
    revert: (path) => bridge.gitRevert(path),
    commit: (message) => bridge.gitCommit(message),
    push: () => bridge.gitPush(),
  };
}
