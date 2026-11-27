/*
 * The two editors Core v0.1.4 can back. A diff editor shows one path's changes in the checkout the IDE
 * works on (Core's GitDiff through its endpoint), read again whenever the checkout's status is. A file
 * editor names the file and says plainly why its text is not shown: reading and writing project files
 * needs Core's host-file access (CORE-REQ-02, docs/desktop-2.0/DESIGN_DECISIONS.md). Its actions all
 * work today.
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
import { copyText } from "../../lib/clipboard";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { languageFromPath } from "../../lib/syntax";
import type { GitDiff } from "../../types";
import type { Change } from "../../workbench/ide/git-status";
import "../review/review.css";

/** The path as breadcrumbs, then the line an editor was opened at. */
export function Breadcrumbs({ path, line, labels }: { path: string; line?: number; labels: AppCopy }) {
  const parts = path.split("/").filter(Boolean);
  return (
    <nav className="ide-crumbs" aria-label={path}>
      {parts.map((part, i) => (
        <span key={i} className={i === parts.length - 1 ? "is-leaf" : undefined}>
          {i > 0 ? <Icon name="expand" size={11} className="ide-crumb-sep" /> : null}
          {part}
        </span>
      ))}
      {line ? <span className="ide-crumb-line">{labels.ideFileLine(line)}</span> : null}
    </nav>
  );
}

type FileProps = {
  path: string;
  line?: number;
  /** The file's change in the checkout, working tree first: its diff is one click away. */
  change?: Change;
  labels: AppCopy;
  onOpenChange: (change: Change) => void;
  onSearchIn: (path: string) => void;
  onReveal: (path: string) => Promise<void>;
};

export function FileEditor({ path, line, change, labels, onOpenChange, onSearchIn, onReveal }: FileProps) {
  return (
    <div className="ide-editor">
      <div className="ide-editor-head">
        <Breadcrumbs path={path} line={line} labels={labels} />
      </div>
      <div className="ide-blocked" role="note">
        <Icon name="lock" size={20} className="ide-blocked-glyph" />
        <h3>{labels.ideFileBlocked}</h3>
        <p>{labels.ideFileBlockedBody}</p>
        <div className="ide-blocked-actions">
          {change ? (
            <Button size="sm" variant="primary" icon={<Icon name="diff" size={13} />} onClick={() => onOpenChange(change)}>
              {labels.ideOpenChanges}
            </Button>
          ) : null}
          <Button size="sm" icon={<Icon name="search" size={13} />} onClick={() => onSearchIn(path)}>
            {labels.ideFileSearchIn}
          </Button>
          <Button size="sm" variant="ghost" icon={<Icon name="reveal" size={13} />} onClick={() => void onReveal(path).catch(() => undefined)}>
            {labels.filesReveal}
          </Button>
          <Button size="sm" variant="ghost" icon={<Icon name="copy" size={13} />} onClick={() => void copyText(path)}>
            {labels.filesCopyPath}
          </Button>
        </div>
      </div>
    </div>
  );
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
        <Breadcrumbs path={path} labels={labels} />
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
