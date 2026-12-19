/*
 * The IDE's two editors. A file editor shows one checkout file read through Core (CORE-REQ-02) in a
 * read-only VS Code editor (module-3-ide/DESIGN.md §2.5), or Core's reason for not reading it. A diff
 * editor shows one path's changes in the checkout the IDE works on (Core's GitDiff through its
 * endpoint), read again whenever the checkout's status is.
 */
import { useEffect, useMemo, useState } from "react";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { diffStats, parseUnifiedDiff, splitDiffRows } from "../review/diff";
import { DiffCount, ReviewDiffViewer, useSplitDiffAvailable } from "../review/ReviewDiffViewer";
import type { DiffScope } from "../review/useReviewState";
import type { CheckoutEndpoint } from "./checkout-endpoint";
import { CodeView, type CodeDebug } from "./code/CodeView";
import { useWorkspaceFile, type FileState } from "./code/useWorkspaceFile";
import { copyText } from "../../lib/clipboard";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { formatByteSize } from "../../lib/omp-import";
import { languageFromPath } from "../../lib/code-language";
import type { GitDiff } from "../../types";
import type { Change } from "../../workbench/ide/git-status";
import "../review/review.css";

/** The path as breadcrumbs. */
export function Breadcrumbs({ path }: { path: string }) {
  const parts = path.split("/").filter(Boolean);
  return (
    <nav className="ide-crumbs" aria-label={path}>
      {parts.map((part, i) => (
        <span key={i} className={i === parts.length - 1 ? "is-leaf" : undefined}>
          {i > 0 ? <Icon name="expand" size={11} className="ide-crumb-sep" /> : null}
          {part}
        </span>
      ))}
    </nav>
  );
}

type FileProps = {
  /** The project: part of every cache key, so another project's file of the same path never shows. */
  workspace: string;
  /** The checkout the file is read from. */
  endpoint: CheckoutEndpoint;
  path: string;
  /** The editor's id, under which its cursor and scroll are remembered. */
  editorId: string;
  /** A line to show, from a search result. */
  line?: number;
  /** The checkout's status revision: a new one reads the file again (window focus, Stage, Commit). */
  revision: number;
  /** The file's change in the checkout, working tree first: its diff is one click away. */
  change?: Change;
  labels: AppCopy;
  onOpenChange: (change: Change) => void;
  onSearchIn: (path: string) => void;
  onReveal: (path: string) => Promise<void>;
  /** Breakpoints and the paused line in this file, and the gutter's click (module-4-debug DESIGN §3.9). */
  debug?: CodeDebug;
  /** ⌘L from the head: quotes the selection into the Agent panel, or only focuses it without one. */
  onAskAgent?: () => void;
  /** The chord ⌘L is bound to, for the button's label. */
  askAgentChord?: string;
};

export function FileEditor({ workspace, endpoint, path, editorId, line, revision, change, labels, onOpenChange, onSearchIn, onReveal, debug, onAskAgent, askAgentChord }: FileProps) {
  const { state, reload } = useWorkspaceFile({ workspace, endpoint, path, revision });
  const text = state.status === "ready" && !state.file.binary ? state.file : null;
  const note = fileNote(state, labels);
  return (
    <div className="ide-editor">
      <div className="ide-editor-head">
        <Breadcrumbs path={path} />
        <span className="ide-editor-actions">
          {onAskAgent && text ? (
            <button
              type="button"
              className="ide-ask-agent"
              title={labels.askAgentQuote}
              aria-label={askAgentChord ? `${labels.askAgentQuote} (${askAgentChord})` : labels.askAgentQuote}
              // The selection lives in the editor; keep its focus so the quote reads the focused group.
              onMouseDown={(event) => event.preventDefault()}
              onClick={onAskAgent}
            >
              <Icon name="quote" size={13} />
              <span>{labels.askAgent}</span>
              {askAgentChord ? <kbd className="kbd">{askAgentChord}</kbd> : null}
            </button>
          ) : null}
          {change ? (
            <IconButton size="sm" label={labels.ideOpenChanges} icon={<Icon name="diff" size={13} />} onClick={() => onOpenChange(change)} />
          ) : null}
          <IconButton size="sm" label={labels.ideFileSearchIn} icon={<Icon name="search" size={13} />} onClick={() => onSearchIn(path)} />
          <IconButton size="sm" label={labels.filesReveal} icon={<Icon name="reveal" size={13} />} onClick={() => void onReveal(path).catch(() => undefined)} />
          <IconButton size="sm" label={labels.filesCopyPath} icon={<Icon name="copy" size={13} />} onClick={() => void copyText(path)} />
        </span>
      </div>
      <div className="ide-file-body">
        <CodeView
          scope={`${workspace}\n${endpoint.key}`}
          file={text}
          line={line}
          viewKey={editorId}
          debug={debug}
          labels={{
            ariaLabel: labels.ideFileEditorLabel(path),
            readOnlyMessage: labels.ideFileReadOnlyMessage,
            loading: labels.loading,
            failed: labels.ideEditorLoadFailed,
            retry: labels.retry,
          }}
        />
        {note ? (
          <div className="ide-blocked code-view-cover" role={note.alert ? "alert" : "note"}>
            <Icon name={note.icon} size={20} className="ide-blocked-glyph" />
            <h3>{note.title}</h3>
            {note.body ? <p>{note.body}</p> : null}
            {note.alert ? (
              <div className="ide-blocked-actions">
                <Button size="sm" icon={<Icon name="refresh" size={13} />} onClick={reload}>{labels.retry}</Button>
              </div>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );
}

type Note = { icon: "file" | "lock" | "failed" | "search"; title: string; body?: string; alert?: boolean };

/** What the editor says instead of text: Core's reason, a binary file, or a failed read. */
function fileNote(state: FileState, labels: AppCopy): Note | null {
  switch (state.status) {
    case "loading":
      return null;
    case "ready":
      return state.file.binary ? { icon: "file", title: labels.ideFileBinary, body: labels.ideFileBinaryBody(formatByteSize(state.file.size)) } : null;
    case "error":
      return { icon: "failed", title: labels.ideFileReadFailed, body: state.message, alert: true };
    case "problem":
      switch (state.problem) {
        case "not_found":
          return { icon: "search", title: labels.ideFileNotFound, body: labels.ideFileNotFoundBody };
        case "too_large":
          return { icon: "file", title: labels.ideFileTooLarge, body: labels.ideFileTooLargeBody(state.size ? formatByteSize(state.size) : "") };
        case "not_regular":
          return { icon: "file", title: labels.ideFileNotRegular, body: labels.ideFileNotRegularBody };
        case "refused":
          return { icon: "lock", title: labels.ideFileRefused, body: labels.ideFileRefusedBody };
        case "worktree_missing":
          return { icon: "failed", title: labels.ideFileWorktreeMissing, body: labels.ideFileWorktreeMissingBody };
        case "worktree_not_ready":
          return { icon: "failed", title: labels.ideFileWorktreeNotReady, body: labels.ideFileWorktreeNotReadyBody, alert: true };
        case "worktree_unavailable":
          return { icon: "failed", title: labels.ideFileWorktreeUnavailable, body: labels.ideFileWorktreeUnavailableBody, alert: true };
      }
  }
}

type DiffProps = {
  /** The project: part of the cache key, so another project's diff of the same path never shows. */
  workspace: string;
  /** The checkout the diff is read from; part of the cache key too. */
  endpoint: CheckoutEndpoint;
  path: string;
  scope: DiffScope;
  /** The checkout's status revision: a new one reads the diff again (after Stage, Commit, focus). */
  revision: number;
  /** The path's current change in this scope; absent once it has none. */
  change?: Change;
  labels: AppCopy;
  onOpenFile: (path: string) => void;
  onToggleStage: (path: string, scope: DiffScope) => void;
};

/**
 * The last diff read per editor resource, so switching back to a diff tab shows it at once while it is
 * read again, instead of a loading flash. Bounded; the oldest entry goes first.
 */
const DIFF_CACHE_MAX = 32;
const diffCache = new Map<string, GitDiff>();
function remember(key: string, diff: GitDiff) {
  diffCache.delete(key);
  diffCache.set(key, diff);
  if (diffCache.size > DIFF_CACHE_MAX) diffCache.delete(diffCache.keys().next().value as string);
}

export function DiffEditor({ workspace, endpoint, path, scope, revision, change, labels, onOpenFile, onToggleStage }: DiffProps) {
  const key = `${workspace}\n${endpoint.key}\n${scope}:${path}`;
  const [read, setRead] = useState<{ key: string; diff: GitDiff | null; error: string }>(() => ({ key, diff: diffCache.get(key) ?? null, error: "" }));
  const [mode, setMode] = useState<"unified" | "split">("unified");
  const splitAvailable = useSplitDiffAvailable();
  // A different resource in this editor slot starts from its own cached read, never the previous one's.
  const current = read.key === key ? read : { key, diff: diffCache.get(key) ?? null, error: "" };
  const { diff, error } = current;

  useEffect(() => {
    let cancelled = false;
    endpoint.git.diff(path, scope === "staged")
      .then((next) => {
        if (cancelled) return;
        remember(key, next);
        setRead({ key, diff: next, error: "" });
      })
      .catch((err) => {
        if (!cancelled) setRead({ key, diff: null, error: err instanceof Error ? err.message : String(err) });
      });
    return () => {
      cancelled = true;
    };
  }, [key, path, scope, revision, endpoint]);

  const content = diff?.content ?? "";
  const lines = useMemo(() => parseUnifiedDiff(content), [content]);
  const rows = useMemo(() => splitDiffRows(lines), [lines]);
  const stats = useMemo(() => diffStats(lines), [lines]);
  const language = useMemo(() => languageFromPath(path), [path]);
  // The viewer resets how much it shows only when the diff itself changes, not on every status read.
  const contentHash = useMemo(() => hashText(content), [content]);
  const binary = /(^|\n)(Binary files .* differ|GIT binary patch)(\n|$)/.test(content);
  const shown = splitAvailable ? mode : "unified";
  const untracked = change?.tone === "untracked";

  return (
    <div className="ide-editor">
      <div className="ide-editor-head">
        <Breadcrumbs path={path} />
        <span className="ide-editor-scope">{scope === "staged" ? labels.staged : labels.worktree}</span>
        {diff && content ? <DiffCount added={stats.additions} removed={stats.deletions} /> : null}
        <span className="ide-editor-actions">
          {splitAvailable ? (
            <SegmentedControl
              size="sm"
              value={mode}
              ariaLabel={labels.unified}
              options={[
                { value: "unified", label: labels.unified },
                { value: "split", label: labels.split },
              ]}
              onChange={setMode}
            />
          ) : null}
          {change && change.tone !== "deleted" ? (
            <IconButton size="sm" label={labels.ideOpenFile} icon={<Icon name="file" size={13} />} onClick={() => onOpenFile(path)} />
          ) : null}
          {change ? (
            <IconButton
              size="sm"
              label={scope === "staged" ? labels.unstage : labels.stage}
              icon={<Icon name={scope === "staged" ? "minus" : "plus"} size={13} />}
              onClick={() => onToggleStage(path, scope)}
            />
          ) : null}
        </span>
      </div>
      {error ? (
        <p className="ide-view-note is-error" role="alert">{error}</p>
      ) : diff && !content ? (
        <div className="ide-blocked" role="note">
          <Icon name={untracked ? "create" : "checkmark"} size={20} className="ide-blocked-glyph" />
          <h3>{untracked ? labels.ideDiffUntracked : labels.ideDiffEmpty}</h3>
          {untracked ? <p>{labels.ideDiffUntrackedBody}</p> : null}
          {/* Nothing to compare yet: the file itself is the next step. */}
          {untracked ? <Button variant="primary" size="sm" icon={<Icon name="file" size={13} />} onClick={() => onOpenFile(path)}>{labels.ideOpenFile}</Button> : null}
        </div>
      ) : (
        <>
          {diff?.truncated ? <p className="ide-view-note">{labels.diffTruncated}</p> : null}
          <ReviewDiffViewer
            loading={diff === null}
            binary={binary}
            selectedPath={path}
            contentKey={`${path}:${scope}:${contentHash}`}
            mode={shown}
            lines={lines}
            rows={rows}
            language={language}
            loadingLabel={labels.loading}
            binaryLabel={labels.binaryDiff}
            loadMoreLabel={labels.loadMoreDiff}
            quotePath={scope === "staged" ? undefined : path}
          />
        </>
      )}
    </div>
  );
}

/** FNV-1a over UTF-16 code units: a cheap identity for a diff's text. */
function hashText(text: string): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < text.length; i += 1) {
    hash ^= text.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193);
  }
  return `${text.length}:${(hash >>> 0).toString(36)}`;
}
