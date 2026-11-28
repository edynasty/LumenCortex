/*
 * The checkout the IDE works on, as calls (docs/desktop-2.0/module-3-ide/DESIGN.md §4.5): the project
 * checkout through the project-scoped bridge, a worktree through its session's calls. The IDE's views
 * take an endpoint and never call a project-scoped function themselves, so whichever checkout the
 * command center names is the one every read and every Git action reaches.
 */
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { DirListing, FileRead, FileResult, SearchResult } from "../../types";
import { baseName } from "../../workbench/ide/resources";
import type { Checkout } from "../../workbench/store/types";
import { checkoutGitEndpoint, sessionGitEndpoint, type GitEndpoint } from "../review/useReviewState";

export type CheckoutEndpoint = {
  /** The checkout's identity: "" for the project checkout, else the worktree's path. */
  key: string;
  git: GitEndpoint;
  listDir: (path: string) => Promise<DirListing>;
  /** One file's text and revision, or Core's reason for not reading it (CORE-REQ-02). */
  readFile: (path: string) => Promise<FileRead>;
  searchText: (query: string, path: string, limit: number) => Promise<SearchResult>;
  findFiles: (pattern: string, path: string, limit: number) => Promise<FileResult>;
  reveal: (path: string) => Promise<void>;
  /** A shell at the checkout's root. Core names the directory; the page never passes one. */
  startTerminal: (cols: number, rows: number) => Promise<string>;
};

export const PROJECT_ENDPOINT: CheckoutEndpoint = {
  key: "",
  git: checkoutGitEndpoint(),
  listDir: (path) => bridge.listDir(path),
  readFile: (path) => bridge.readWorkspaceFile(path),
  searchText: (query, path, limit) => bridge.searchText(query, path, limit),
  findFiles: (pattern, path, limit) => bridge.findFiles(pattern, path, limit),
  reveal: (path) => bridge.revealInFinder(path),
  startTerminal: (cols, rows) => bridge.terminalStart("", cols, rows),
};

/**
 * Core omits the `.git` directory from a listing; a worktree's root has a `.git` *file* instead (the
 * pointer to the main repository's Git data), which Core lists. The Explorer hides it the same way, as
 * VS Code's default `files.exclude` does: it is Git's bookkeeping, not part of the checkout.
 */
function withoutGitPointer(listing: DirListing): DirListing {
  if (listing.path !== "" || !listing.entries.some((entry) => entry.name === ".git")) return listing;
  return { ...listing, entries: listing.entries.filter((entry) => entry.name !== ".git") };
}

export function checkoutEndpoint(checkout: Pick<Checkout, "key" | "session">): CheckoutEndpoint {
  const { key, session } = checkout;
  // The identity decides, not the session: a worktree named without a session reaches Core with an
  // empty session id and is refused, rather than quietly reading the project checkout (AC-I-32).
  if (key === "") return PROJECT_ENDPOINT;
  return {
    key,
    git: sessionGitEndpoint(session),
    listDir: (path) => bridge.sessionListDir(session, path).then(withoutGitPointer),
    readFile: (path) => bridge.sessionReadWorkspaceFile(session, path),
    searchText: (query, path, limit) => bridge.sessionSearchText(session, query, path, limit),
    findFiles: (pattern, path, limit) => bridge.sessionFindFiles(session, pattern, path, limit),
    reveal: (path) => bridge.sessionRevealInFinder(session, path),
    startTerminal: (cols, rows) => bridge.sessionTerminalStart(session, cols, rows),
  };
}

/** What a checkout is called on screen: "Project checkout", else its branch (its folder when detached). */
export function checkoutName(checkout: Pick<Checkout, "key" | "branch">, labels: Pick<AppCopy, "scmCheckout">): string {
  if (checkout.key === "") return labels.scmCheckout;
  return checkout.branch || baseName(checkout.key) || checkout.key;
}
