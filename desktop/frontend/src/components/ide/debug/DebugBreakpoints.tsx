/*
 * Run and Debug's Breakpoints part (module-4-debug DESIGN §3.9): the checkout's breakpoints grouped
 * by file, each with its switch, its place (a click opens the file at the line), what the adapter made
 * of it and a remove button; Remove All in the head. With a live session you control whose adapter
 * declared exception filters, those come first as switches, remembered per debugger.
 *
 * The marks mean what the gutter's do (debug-model `breakpointStatus`): filled = set or verified,
 * hollow = the adapter could not bind it, grey = turned off.
 */
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { clearBreakpoints, removeBreakpoint, setBreakpointEnabled, useExceptionFilters } from "../../../lib/program-breakpoints";
import { baseName } from "../../../workbench/ide/resources";
import { Icon } from "../../primitives/Icon";
import { IconButton } from "../../primitives/IconButton";
import { fill } from "../../../lib/i18n/fill";
import { breakpointStatus, isGone, type BreakpointStatus } from "./debug-model";
import { DebugSection } from "./DebugSection";
import type { IdeDebug } from "./useIdeDebug";

type Props = { debug: IdeDebug; labels: AppCopy; onOpenFile: (path: string, line: number) => void };

function statusNote(status: BreakpointStatus, labels: AppCopy): string {
  if (status.state === "unverified") return status.message || labels.rdBpUnverified;
  if (status.boundLine) return fill(labels.rdBpBound, { line: status.boundLine });
  return "";
}

export function DebugBreakpoints({ debug, labels, onOpenFile }: Props) {
  const { storageKey, breakpoints, program } = debug;
  const session = program.selected;
  const live = Boolean(session && !isGone(session));
  const supported = live && session?.owner === "human" ? session.exceptionFilters ?? [] : [];
  const chosen = useExceptionFilters(session?.adapterId ?? "");
  const files = Object.keys(breakpoints).sort((a, b) => a.localeCompare(b));
  const count = files.reduce((sum, path) => sum + (breakpoints[path]?.length ?? 0), 0);

  const toggleFilter = (id: string, on: boolean) => {
    const next = on ? [...chosen.filter((item) => supported.includes(item)), id] : chosen.filter((item) => item !== id && supported.includes(item));
    void program.exceptionFilters(next);
  };

  return (
    <DebugSection
      title={labels.rdBreakpoints}
      count={count}
      actions={count ? <IconButton size="sm" label={labels.rdBpRemoveAll} icon={<Icon name="remove" size={13} />} onClick={() => clearBreakpoints(storageKey)} /> : null}
    >
      {supported.length ? (
        <div className="rd-filters" role="group" aria-label={labels.rdExceptionFilters}>
          <span className="rd-label">{labels.rdExceptionFilters}</span>
          {supported.map((id) => (
            <label key={id} className="rd-check">
              <input type="checkbox" checked={chosen.includes(id)} disabled={program.busy} onChange={(event) => toggleFilter(id, event.target.checked)} />
              <span className="rd-filter-id">{id}</span>
            </label>
          ))}
        </div>
      ) : null}
      {files.length === 0 ? <p className="rd-empty">{labels.rdBpEmpty}</p> : files.map((path) => {
        const answers = live ? program.verification?.[path] : undefined;
        const fileError = answers && "error" in answers ? answers.error : "";
        const name = baseName(path);
        const dir = path.slice(0, Math.max(0, path.length - name.length - 1));
        return (
          <div key={path} className="rd-bp-file" role="group" aria-label={path}>
            <div className="rd-bp-file-head" title={path}>
              <Icon name="file" size={12} className="rd-bp-file-glyph" />
              <span className="rd-bp-file-name">{name}</span>
              {dir ? <span className="rd-bp-file-dir">{dir}</span> : null}
            </div>
            {fileError ? <p className="rd-hint is-error" role="alert">{fileError}</p> : null}
            <ul className="rd-bps" role="list">
              {(breakpoints[path] ?? []).map((point) => {
                const status = breakpointStatus(point, answers);
                // A file the adapter refused as a whole says why once, above its rows.
                const note = fileError ? "" : statusNote(status, labels);
                const where = `${name}:${point.line}`;
                return (
                  <li key={point.line} className={`rd-bp is-${status.state}`}>
                    <input
                      type="checkbox"
                      className="rd-bp-toggle"
                      aria-label={fill(labels.rdBpEnable, { where })}
                      checked={point.enabled}
                      onChange={(event) => setBreakpointEnabled(storageKey, path, point.line, event.target.checked)}
                    />
                    <span className={`rd-bp-dot is-${status.state}`} aria-hidden />
                    <button type="button" className="rd-bp-where" title={`${path}:${point.line}`} onClick={() => onOpenFile(path, point.line)}>{where}</button>
                    {note ? <span className="rd-bp-note" title={note}>{note}</span> : null}
                    <IconButton size="sm" className="rd-bp-remove" label={fill(labels.rdBpRemove, { where })} icon={<Icon name="close" size={12} />} onClick={() => removeBreakpoint(storageKey, path, point.line)} />
                  </li>
                );
              })}
            </ul>
          </div>
        );
      })}
    </DebugSection>
  );
}
