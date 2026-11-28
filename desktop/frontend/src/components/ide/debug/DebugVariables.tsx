/*
 * The selected frame's variables (module-4-debug DESIGN §3.6): one collapsible group per scope, values
 * read on demand 100 at a time, a variable with children expandable. Values are monospace; Core's
 * `truncated` is written out. While the program runs the last stop's values stay, greyed and closed
 * to expansion, since Core has already invalidated their references.
 */
import type { AppCopy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugVariable } from "../../../lib/program-debug-types";
import { Icon } from "../../primitives/Icon";
import type { DebugInspection, VariableNode } from "./useDebugInspection";

type Props = { inspection: DebugInspection; labels: AppCopy };

const DEPTH_INDENT = 12;

export function DebugVariables({ inspection, labels }: Props) {
  const { view, readable } = inspection;
  if (!view.scopes.length) return <p className="rd-empty">{readable && view.frozen ? labels.rdReading : labels.rdNotPaused}</p>;
  const live = readable && !view.frozen;

  const children = (node: VariableNode | undefined, depth: number, reference: number) => {
    if (node === "loading") return <p className="rd-empty" style={{ paddingLeft: depth * DEPTH_INDENT + 18 }}>{labels.rdReading}</p>;
    if (!node) return null;
    if ("error" in node) return <p className="rd-empty is-error" style={{ paddingLeft: depth * DEPTH_INDENT + 18 }}>{node.error}</p>;
    return (
      <>
        {node.items.map((item, index) => row(item, depth, index))}
        {node.truncated ? <p className="rd-empty" style={{ paddingLeft: depth * DEPTH_INDENT + 18 }}>{labels.rdTruncated}</p> : null}
        {node.more ? (
          <button type="button" className="rd-more" style={{ paddingLeft: depth * DEPTH_INDENT + 18 }} disabled={!live} onClick={() => inspection.moreVariables(reference)}>
            {labels.rdMoreVariables}
          </button>
        ) : null}
      </>
    );
  };

  const row = (variable: ProgramDebugVariable, depth: number, index: number) => {
    const reference = variable.variablesReference;
    const open = reference > 0 && view.expanded.includes(reference);
    return (
      <div key={`${variable.name}-${index}`} role="treeitem" aria-expanded={reference > 0 ? open : undefined} aria-level={depth + 2}>
        {/* Every row stays focusable with its full value in the tooltip: a disabled button gets neither,
            so a truncated leaf value could not be read at all. Only an expandable row acts. */}
        <button
          type="button"
          className="rd-var"
          style={{ paddingLeft: depth * DEPTH_INDENT + 4 }}
          aria-disabled={reference > 0 && !live ? true : undefined}
          title={`${variable.name}${variable.type ? `: ${variable.type}` : ""} = ${variable.value}`}
          onClick={() => { if (reference > 0 && live) inspection.toggleVariable(reference); }}
        >
          {reference > 0 ? <Icon name={open ? "collapse" : "expand"} size={12} className="rd-section-chevron" /> : <span className="rd-var-pad" aria-hidden />}
          <span className="rd-var-name">{variable.name}</span>
          <span className="rd-var-value">{variable.value}</span>
        </button>
        {open ? <div role="group">{children(view.variables[reference], depth + 1, reference)}</div> : null}
      </div>
    );
  };

  return (
    <div className={`rd-vars${view.frozen ? " is-frozen" : ""}`} role="tree" aria-label={labels.rdVariables}>
      {view.unsettled ? <p className="rd-empty">{labels.rdUnsettled}</p> : view.reread ? <p className="rd-empty">{labels.rdReread}</p> : null}
      {view.scopes.map((scope) => {
        const reference = scope.variablesReference;
        const open = view.expanded.includes(reference);
        return (
          <div key={`${scope.name}-${reference}`} role="treeitem" aria-expanded={open} aria-level={1}>
            <button type="button" className="rd-scope" disabled={!live} onClick={() => inspection.toggleVariable(reference)}>
              <Icon name={open ? "collapse" : "expand"} size={12} className="rd-section-chevron" />
              <span>{scope.name}</span>
            </button>
            {open ? <div role="group">{children(view.variables[reference], 0, reference)}</div> : null}
          </div>
        );
      })}
    </div>
  );
}
