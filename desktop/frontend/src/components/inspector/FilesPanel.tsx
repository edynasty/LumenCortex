import { useEffect, useMemo, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { bridge } from "../../lib/bridge";
import { copyText } from "../../lib/clipboard";
import { useDirTree } from "../../lib/useDirTree";
import type { DirEntry } from "../../types";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { IconName } from "../primitives/icons";

type Props = {
  // The open workspace; a change resets the tree to the new root.
  workspace: string;
  workspaceOpen: boolean;
  labels: AppCopy;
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

// FilesPanel is the inspector's file tree: one Core listing per expanded directory, loaded when
// the directory is first opened, with a refresh that reloads the root and every open branch.
export function FilesPanel({ workspace, workspaceOpen, labels }: Props) {
  const state = useDirTree(workspace, workspaceOpen);
  const { toggle } = state;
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
            {`${labels.filesError}: ${error}`}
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
            <span className="file-row-actions">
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
    return render("", 0);
  }, [state.listings, state.errors, state.expanded, copied, labels]);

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
          onClick={state.refresh}
        />
      </header>
      {rootError ? <p className="tp-pane-error">{`${labels.filesError}: ${rootError}`}</p> : null}
      {rootLoading && !root ? <p className="tp-pane-muted files-note">{labels.filesLoading}</p> : null}
      {root && root.entries.length === 0 ? <p className="tp-pane-muted files-note">{labels.filesEmpty}</p> : null}
      <div className="files-tree" role="tree" aria-label={labels.files}>
        {rows}
      </div>
      {root?.truncated ? (
        <p className="tp-pane-muted files-note">{labels.filesTruncated}</p>
      ) : null}
    </div>
  );
}
