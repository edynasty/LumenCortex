import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react";
import type { DiffScope } from "../review/useReviewState";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { ChangesCopy } from "./changes-copy";
import type { ChangedFile } from "./changes-loader";
import { DiffCount } from "./DiffCount";
import { letterOf } from "./file-view";

type Props = {
  files: readonly ChangedFile[];
  scope: DiffScope;
  current: string;
  viewed: ReadonlySet<string>;
  fresh: ReadonlySet<string>;
  copy: ChangesCopy;
  onSelect: (path: string) => void;
};

/** With fewer files the whole list is in view and a filter would only be in the way. */
const FILTER_FROM = 12;

/** The changed files by folder, in the order they are read in. The arrow keys move through them. */
export function FileList({ files, scope, current, viewed, fresh, copy, onSelect }: Props) {
  const id = useId();
  const list = useRef<HTMLDivElement>(null);
  const [filter, setFilter] = useState("");
  const shown = useMemo(() => {
    const words = filter.trim().toLowerCase();
    return files.filter((file) => file.path.toLowerCase().includes(words));
  }, [files, filter]);
  const at = shown.findIndex((file) => file.path === current);

  useEffect(() => {
    list.current?.querySelector(".is-current")?.scrollIntoView?.({ block: "nearest" });
  }, [current]);

  function onKeyDown(event: KeyboardEvent) {
    const next = event.key === "ArrowDown" ? at + 1 : event.key === "ArrowUp" ? at - 1 : event.key === "Home" ? 0 : event.key === "End" ? shown.length - 1 : undefined;
    if (next === undefined) return;
    event.preventDefault();
    const file = shown[Math.max(0, Math.min(shown.length - 1, next))];
    if (file) onSelect(file.path);
  }

  let folder: string | undefined;
  return (
    <div className="diff-list" ref={list}>
      {files.length >= FILTER_FROM && (
        <label className="diff-list-filter">
          <Icon name="search" size={12} />
          <input value={filter} placeholder={copy.filter} aria-label={copy.filter} onChange={(event) => setFilter(event.target.value)} />
        </label>
      )}
      {shown.length === 0 && <p className="diff-list-none">{copy.noMatch}</p>}
      <GlideList
        role="listbox" tabIndex={0} aria-label={copy.fileList} aria-activedescendant={at >= 0 ? `${id}-${at}` : undefined}
        row=".diff-list-file" current=".diff-list-file.is-current" onKeyDown={onKeyDown}
      >
        {shown.map((file, index) => {
          const slash = file.path.lastIndexOf("/");
          const inside = file.path.slice(0, Math.max(0, slash));
          const head = inside !== folder && inside ? <p className="diff-list-folder" title={inside}><bdi>{inside}</bdi></p> : null;
          folder = inside;
          const letter = letterOf(file, scope);
          return (
            <div key={file.path} role="presentation">
              {head}
              <div
                id={`${id}-${index}`}
                role="option"
                aria-selected={file.path === current}
                data-mark-key={file.path}
                className={`diff-list-file${file.path === current ? " is-current" : ""}${viewed.has(file.path) ? " is-viewed" : ""}`}
                title={file.path}
                onClick={() => onSelect(file.path)}
              >
                <span className={`file-status st-${letter}`}>{letter}</span>
                <span className="diff-list-name">{file.path.slice(slash + 1)}</span>
                {fresh.has(file.path) && <span className="diff-head-fresh" role="img" aria-label={copy.updated} />}
                {viewed.has(file.path) ? <Icon name="checkmark" size={12} className="diff-list-viewed" /> : <DiffCount added={file.added} removed={file.removed} />}
              </div>
            </div>
          );
        })}
      </GlideList>
    </div>
  );
}
