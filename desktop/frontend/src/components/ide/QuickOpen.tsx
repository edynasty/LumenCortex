/*
 * Go to File (⌘P), VS Code's quick open over Core's FindFiles (quick-open.ts). With nothing typed it
 * lists the files of the editors used most recently; as you type it asks Core after a short pause and
 * ranks the answer. ↑/↓ move, Enter opens (never during IME composition), Esc closes.
 */
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { fileGlyph } from "../inspector/FilesPanel";
import { Icon } from "../primitives/Icon";
import { Modal } from "../primitives/Modal";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { namePattern, rankPaths } from "../../workbench/ide/quick-open";
import { baseName } from "../../workbench/ide/resources";

const FIND_LIMIT = 500;
const SHOWN = 50;
const TYPE_DELAY_MS = 120;

type Props = {
  labels: AppCopy;
  /** Files of recently used editors, most recent first: the list before anything is typed. */
  recent: string[];
  onOpen: (path: string) => void;
  onClose: () => void;
};

type Found = { query: string; paths: string[]; truncated: boolean };

export function QuickOpen({ labels, recent, onOpen, onClose }: Props) {
  const [query, setQuery] = useState("");
  const [found, setFound] = useState<Found | null>(null);
  const [error, setError] = useState("");
  const [cursor, setCursor] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const latest = useRef(0);

  const pattern = namePattern(query);
  useEffect(() => {
    const request = ++latest.current;
    if (!pattern) {
      setFound(null);
      setError("");
      return;
    }
    const timer = window.setTimeout(() => {
      bridge.findFiles(pattern, "", FIND_LIMIT)
        .then((result) => {
          if (request !== latest.current) return;
          setFound({ query, paths: rankPaths(result.paths, query, SHOWN), truncated: result.truncated || result.paths.length > SHOWN });
          setError("");
        })
        .catch((err) => {
          if (request !== latest.current) return;
          setFound(null);
          setError(err instanceof Error ? err.message : String(err));
        });
    }, TYPE_DELAY_MS);
    return () => window.clearTimeout(timer);
    // The query is read for ranking only when the pattern Core needs has changed or settled.
  }, [pattern, query]);

  const paths = useMemo(() => (pattern ? found?.paths ?? [] : recent.slice(0, SHOWN)), [pattern, found, recent]);
  useEffect(() => setCursor(0), [paths]);
  useEffect(() => {
    list.current?.querySelector(".is-cursor")?.scrollIntoView?.({ block: "nearest" });
  }, [cursor]);

  const open = (path: string | undefined) => {
    if (!path) return;
    onClose();
    onOpen(path);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setCursor((value) => Math.min(paths.length - 1, value + 1));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setCursor((value) => Math.max(0, value - 1));
    } else if (event.key === "Enter") {
      event.preventDefault();
      open(paths[cursor]);
    }
  };

  const waiting = Boolean(pattern) && found?.query !== query && !error;
  return (
    <Modal label={labels.ideQuickOpen} onClose={onClose} className="palette quick-open">
      <div className="palette-input">
        <Icon name="file" size={16} />
        <input
          autoFocus
          value={query}
          spellCheck={false}
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={onKeyDown}
          placeholder={labels.ideQuickOpenPlaceholder}
          aria-label={labels.ideQuickOpen}
          role="combobox"
          aria-expanded="true"
          aria-controls="quick-open-list"
          aria-activedescendant={paths[cursor] ? `quick-open-${cursor}` : undefined}
          aria-busy={waiting}
        />
        <kbd className="kbd">Esc</kbd>
      </div>
      <div className="palette-list" ref={list} role="listbox" id="quick-open-list" aria-label={labels.ideQuickOpen}>
        {error ? <p className="popover-empty" role="alert">{`${labels.ideQuickOpenFailed}: ${error}`}</p> : null}
        {!error && pattern && found && paths.length === 0 ? <p className="popover-empty">{labels.ideQuickOpenEmpty}</p> : null}
        {paths.map((path, index) => {
          const dir = path.slice(0, Math.max(0, path.lastIndexOf("/")));
          return (
            <button
              key={path}
              id={`quick-open-${index}`}
              type="button"
              role="option"
              aria-selected={index === cursor}
              tabIndex={-1}
              className={`palette-row${index === cursor ? " is-cursor" : ""}`}
              onMouseMove={() => setCursor(index)}
              onClick={() => open(path)}
            >
              <span className="palette-glyph"><Icon name={fileGlyph({ name: baseName(path), path, kind: "file" })} size={15} /></span>
              <span className="palette-label">{baseName(path)}</span>
              {dir ? <span className="quick-open-dir">{dir}</span> : null}
            </button>
          );
        })}
        {!error && pattern && found?.truncated ? <p className="popover-empty">{labels.ideQuickOpenTruncated}</p> : null}
      </div>
    </Modal>
  );
}
