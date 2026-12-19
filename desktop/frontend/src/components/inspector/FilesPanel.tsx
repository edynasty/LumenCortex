import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import { copyText } from "../../lib/clipboard";
import { editEventOf, type EditEvent, type WriteLease } from "../../lib/editing-types";
import { leaseRemaining, leasesOn, noteEdit, placeLease, type PlacedLease } from "../../lib/file-edit-state";
import { useDirTree } from "../../lib/useDirTree";
import type { DirEntry } from "../../types";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { RegionErrorBanner, regionErrorText } from "../primitives/ContributionBoundary";
import { regionErrorKind } from "../../lib/region-error";
import type { IconName } from "../primitives/icons";

type Props = {
  // The open workspace; a change resets the tree to the new root.
  workspace: string;
  workspaceOpen: boolean;
  /**
   * Whether a session works in this checkout (the project's, not a worktree): Core reports an edit's
   * path relative to the session's own checkout, so only those edits belong on this tree.
   */
  editsHere: (sessionId: string) => boolean;
  labels: AppCopy;
  /** Opens a file of the project checkout in the IDE (CP-F09); absent where nothing can. */
  onOpenFile?: (path: string) => void;
};

const IMAGE_EXTENSIONS: Record<string, true> = { png: true, jpg: true, jpeg: true, gif: true, svg: true, webp: true, ico: true, bmp: true, tif: true, tiff: true, avif: true };
const ARCHIVE_EXTENSIONS: Record<string, true> = { zip: true, tar: true, gz: true, tgz: true, bz2: true, xz: true, "7z": true, rar: true, dmg: true };
const DATA_EXTENSIONS: Record<string, true> = { json: true, jsonc: true, yaml: true, yml: true, toml: true, ini: true, conf: true, config: true, xml: true, plist: true, lock: true, csv: true };
const TEXT_EXTENSIONS: Record<string, true> = { md: true, mdx: true, txt: true, rst: true, adoc: true, log: true, env: true };

/** One glyph per file kind, so a row is readable before its name is. */
export function fileGlyph(entry: DirEntry): IconName {
  if (entry.kind === "dir") return "folder";
  if (entry.kind === "symlink") return "symlink";
  const name = entry.name.toLowerCase();
  const extension = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1) : "";
  if (IMAGE_EXTENSIONS[extension]) return "fileImage";
  if (ARCHIVE_EXTENSIONS[extension]) return "fileArchive";
  if (DATA_EXTENSIONS[extension]) return "fileData";
  if (TEXT_EXTENSIONS[extension]) return "fileText";
  return "file";
}

/**
 * Core's editing state for the tree, read-only (DT-02c): the write leases Core holds (re-read with the
 * tree's refresh and after each edit event) and the latest conflict per path this window saw.
 */
function useEditState(workspace: string, enabled: boolean, editsHere: (sessionId: string) => boolean) {
  const [leases, setLeases] = useState<WriteLease[]>([]);
  const [leaseError, setLeaseError] = useState<unknown>();
  const here = useRef(editsHere);
  here.current = editsHere;
  const [conflicts, setConflicts] = useState<ReadonlyMap<string, EditEvent>>(new Map());
  const [now, setNow] = useState(() => Date.now());
  const generation = useRef(0);

  const readLeases = useCallback(() => {
    const started = ++generation.current;
    bridge.writeLeases().then(
      (value) => { if (started === generation.current) { setLeases(value); setLeaseError(undefined); setNow(Date.now()); } },
      (cause) => {
        if (started !== generation.current) return;
        console.warn("WriteLeases failed", cause); // the banner shows the class, never the raw text
        setLeaseError(cause ?? "error");
      },
    );
  }, []);

  useEffect(() => {
    setLeases([]);
    setConflicts(new Map());
    if (enabled) readLeases();
  }, [workspace, enabled, readLeases]);

  useEffect(() => {
    if (!enabled) return undefined;
    return onRuntimeEvent((event) => {
      const edit = editEventOf(event);
      if (!edit) return;
      if (here.current(edit.sessionId)) setConflicts((current) => noteEdit(current, edit));
      readLeases();
    });
  }, [enabled, readLeases]);

  // The time left on a lease moves while nothing else does; a coarse tick keeps it honest.
  const live = leases.length > 0;
  useEffect(() => {
    if (!live) return undefined;
    const timer = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(timer);
  }, [live]);

  const placed = useMemo(
    () => leases.map((lease) => placeLease(lease, workspace)).filter((lease): lease is PlacedLease => lease !== undefined),
    [leases, workspace],
  );
  return { leases, placed, leaseError, conflicts, now, readLeases };
}

function leaseText(lease: WriteLease, now: number, labels: AppCopy): string {
  const ttl = leaseRemaining(lease.expires, now);
  return ttl
    ? fill(labels.filesLeaseBadge, { holder: lease.holder, ttl })
    : fill(labels.filesLeaseExpired, { holder: lease.holder });
}

// FilesPanel is the inspector's file tree: one Core listing per expanded directory, loaded when
// the directory is first opened, with a refresh that reloads the root and every open branch. Each row
// carries Core's write lease and the latest refused write on it, read-only (DT-02c).
export function FilesPanel({ workspace, workspaceOpen, editsHere, labels, onOpenFile }: Props) {
  const state = useDirTree(workspace, workspaceOpen);
  const { toggle } = state;
  const edits = useEditState(workspace, workspaceOpen, editsHere);
  const [copied, setCopied] = useState("");
  const copiedTimer = useRef<number | undefined>(undefined);

  useEffect(() => () => window.clearTimeout(copiedTimer.current), []);

  const copy = async (path: string) => {
    if (!(await copyText(path))) {
      setCopied("");
      return;
    }
    setCopied(path);
    window.clearTimeout(copiedTimer.current);
    copiedTimer.current = window.setTimeout(() => setCopied(""), 1500);
  };

  // Read through a ref so a new callback does not rebuild every row.
  const openFile = useRef(onOpenFile);
  openFile.current = onOpenFile;
  const canOpen = Boolean(onOpenFile);

  const reveal = (path: string) => {
    void bridge.revealInFinder(path).catch(() => undefined);
  };

  const rows = useMemo(() => {
    const render = (path: string, depth: number): JSX.Element[] => {
      const listing = state.listings[path];
      if (!listing) {
        const error = state.errors[path];
        return error && depth > 0 ? [
          <p key={`error-${path}`} className="tp-pane-error file-row-error" style={{ paddingLeft: 20 + depth * 12 }}>
            {`${labels.filesError}: ${regionErrorText(regionErrorKind(error), labels)}`}
          </p>,
        ] : [];
      }
      return listing.entries.flatMap((entry) => {
        const open = entry.kind === "dir" && Boolean(state.expanded[entry.path]);
        const row = (
          <div key={entry.path} className="file-row" role="treeitem" aria-level={depth + 1} aria-expanded={entry.kind === "dir" ? open : undefined}>
            {entry.kind === "dir" ? (
              <button
                type="button"
                className="file-row-main"
                style={{ paddingLeft: 4 + depth * 12 }}
                aria-expanded={open}
                onClick={() => toggle(entry.path)}
              >
                <Icon name={open ? "collapse" : "expand"} size={12} className="file-row-chevron" />
                <Icon name={open ? "folderOpen" : "folder"} size={14} className="file-row-glyph" />
                <span className="file-row-name">{entry.name}</span>
              </button>
            ) : (
              <span className="file-row-main" style={{ paddingLeft: 4 + depth * 12 }}>
                <span className="file-row-chevron" aria-hidden />
                <Icon name={fileGlyph(entry)} size={14} className="file-row-glyph" />
                <span className="file-row-name">{entry.name}</span>
              </span>
            )}
            {badges(entry.path)}
            <span className="file-row-actions">
              {canOpen && entry.kind === "file" && (
                <IconButton
                  size="sm"
                  label={labels.filesOpenInIde}
                  icon={<Icon name="open" size={12} />}
                  onClick={() => openFile.current?.(entry.path)}
                />
              )}
              <IconButton
                size="sm"
                label={copied === entry.path ? labels.filesCopied : labels.filesCopyPath}
                icon={<Icon name={copied === entry.path ? "checkmark" : "copy"} size={12} />}
                onClick={() => void copy(entry.path)}
              />
              <IconButton
                size="sm"
                label={labels.filesReveal}
                icon={<Icon name="reveal" size={12} />}
                onClick={() => reveal(entry.path)}
              />
            </span>
          </div>
        );
        return open ? [row, ...render(entry.path, depth + 1)] : [row];
      });
    };
    const badges = (path: string) => {
      const held = leasesOn(path, edits.placed);
      const conflict = edits.conflicts.get(path);
      if (held.length === 0 && !conflict) return null;
      return (
        <span className="file-row-badges">
          {held.length > 0 && (() => {
            const text = held.map((lease) => leaseText(lease, edits.now, labels)).join("\n");
            const expired = held.every((lease) => !leaseRemaining(lease.expires, edits.now));
            return (
              <span className={`file-badge is-lease${expired ? " is-expired" : ""}`} role="img" aria-label={text} title={text}>
                <Icon name="lock" size={11} />
              </span>
            );
          })()}
          {conflict && (() => {
            const text = [
              fill(labels.filesConflictBadge, { code: conflict.code ?? "—" }),
              conflict.holder ? fill(labels.filesConflictHolder, { holder: conflict.holder }) : "",
              conflict.hint ?? "",
            ].filter(Boolean).join("\n");
            return (
              <span className="file-badge is-conflict" role="img" aria-label={text} title={text}>
                <Icon name="stale" size={11} />
              </span>
            );
          })()}
        </span>
      );
    };
    return render("", 0);
  }, [state.listings, state.errors, state.expanded, copied, labels, edits.placed, edits.conflicts, edits.now, canOpen]);

  if (!workspaceOpen) {
    return <p className="tp-pane-muted files-note">{labels.filesNoWorkspace}</p>;
  }

  const root = state.listings[""];
  const rootError = state.errors[""];
  const rootLoading = state.loading[""];
  return (
    <div className="files-pane">
      <header className="pane-head">
        <h4>{labels.files}</h4>
        <span className="tp-pane-count">{root ? root.entries.length : ""}</span>
        <span className="toolbar-spacer" />
        <IconButton
          size="sm"
          label={labels.filesRefresh}
          icon={<Icon name="refresh" size={13} />}
          onClick={() => { state.refresh(); edits.readLeases(); }}
        />
      </header>
      {edits.leaseError !== undefined && <RegionErrorBanner error={edits.leaseError} labels={labels} onRetry={edits.readLeases} />}
      {edits.leases.length > 0 && (
        <section className="files-leases" aria-label={labels.filesLeasesTitle}>
          <h5>{labels.filesLeasesTitle} <span className="tp-pane-count">{edits.leases.length}</span></h5>
          <ul>
            {edits.leases.map((lease) => {
              const placed = placeLease(lease, workspace);
              const ttl = leaseRemaining(lease.expires, edits.now);
              const where = placed ? (placed.rel === "" ? labels.filesLeaseWholeCheckout : placed.rel) : lease.target;
              return (
                <li key={`${lease.target}:${lease.holder}`} className={ttl ? undefined : "is-expired"}>
                  <Icon name="lock" size={11} />
                  <code className="files-lease-target" title={lease.target}>{where}{lease.prefix && placed?.rel !== "" ? "/" : ""}</code>
                  <span className="files-lease-holder" title={lease.holder}>{lease.holder}</span>
                  <span className="files-lease-ttl">{ttl ?? labels.filesLeaseExpiredShort}</span>
                </li>
              );
            })}
          </ul>
          <p className="tp-pane-muted">{labels.filesLeasesHint}</p>
        </section>
      )}
      {/* A failed root read is the area's banner, as a failed lease read is (CP-F12); Core's text stays out. */}
      {rootError ? <RegionErrorBanner error={rootError} labels={labels} onRetry={state.refresh} /> : null}
      {rootLoading && !root ? <p className="tp-pane-muted files-note">{labels.filesLoading}</p> : null}
      {root && !root.truncated && root.entries.length === 0 ? <p className="tp-pane-muted files-note">{labels.filesEmpty}</p> : null}
      <div className="files-tree" role="tree" aria-label={labels.files}>
        {rows}
      </div>
      {root?.truncated ? (
        <p className="tp-pane-muted files-note">{labels.filesTruncated}</p>
      ) : null}
    </div>
  );
}
