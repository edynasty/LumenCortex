/*
 * Local failure isolation for one workbench area: a view body, an editor group, the Inspector or a
 * panel view (WORKBENCH_EXTENSION_DESIGN.md §4.3, DT-01d). The root ErrorBoundary (app-shell) stays as
 * the last line of defence.
 *
 * React error boundaries catch render and lifecycle errors only. Errors of promises and event
 * handlers never reach them, so an area that reads asynchronously shows its own failure with
 * RegionErrorBanner (below) and keeps its last good content; it must not rethrow into render.
 *
 * When the boundary catches, React unmounts the failed subtree, which runs its effect cleanups:
 * event subscriptions are cancelled and an editor gives its model back (CodeView's cleanup). The
 * error text is logged, never shown: it can carry paths or internal detail.
 */
import { Component, type ErrorInfo, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { isWorkspaceUntrusted, regionErrorKind, type RegionErrorKind } from "../../lib/region-error";
import { Button } from "./Button";
import { Icon } from "./Icon";

type BoundaryLabels = Pick<AppCopy, "regionFailedTitle" | "regionFailedHint" | "regionRetry">;

type Props = {
  /** What the area is, for the alert's accessible name and the console. */
  region: string;
  /**
   * Identity of what the area shows ([mode, tabId, sessionId], an editor id…). When any entry
   * changes, a caught error is cleared and the new content renders: one bad view never sticks to
   * a slot after the user moves on.
   */
  resetKeys?: readonly unknown[];
  labels: BoundaryLabels;
  children: ReactNode;
};

type State = { failed: boolean; attempt: number };

function sameKeys(a: readonly unknown[] = [], b: readonly unknown[] = []): boolean {
  return a.length === b.length && a.every((value, index) => Object.is(value, b[index]));
}

export class ContributionBoundary extends Component<Props, State> {
  state: State = { failed: false, attempt: 0 };

  static getDerivedStateFromError(): Partial<State> {
    return { failed: true };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(`render error in ${this.props.region}`, error.message, info.componentStack);
  }

  componentDidUpdate(previous: Props) {
    if (this.state.failed && !sameKeys(previous.resetKeys, this.props.resetKeys)) this.retry();
  }

  private retry = () => {
    // A new key remounts the children, so the retry starts from fresh state.
    this.setState((state) => ({ failed: false, attempt: state.attempt + 1 }));
  };

  render() {
    const { failed, attempt } = this.state;
    const { labels, region, children } = this.props;
    if (!failed) return <ContributionKey key={attempt}>{children}</ContributionKey>;
    return (
      <div className="region-error" role="alert" aria-label={region}>
        <Icon name="failed" size={18} className="region-error-glyph" />
        <strong>{labels.regionFailedTitle}</strong>
        <p>{labels.regionFailedHint}</p>
        <Button size="sm" onClick={this.retry}>{labels.regionRetry}</Button>
      </div>
    );
  }
}

/** `children` inside a ContributionBoundary: the short form for a slot's JSX prop. */
export function bounded(region: string, resetKeys: readonly unknown[], labels: BoundaryLabels, children: ReactNode) {
  return <ContributionBoundary region={region} resetKeys={resetKeys} labels={labels}>{children}</ContributionBoundary>;
}

function ContributionKey({ children }: { children: ReactNode }) {
  return <>{children}</>;
}

type BannerLabels = Pick<AppCopy, "regionUnsupported" | "regionDenied" | "regionLoadFailed" | "regionRetry">;

/** What the area says for a failed read of its kind; never the raw error text (lib/region-error.ts). */
export function regionErrorText(kind: RegionErrorKind, labels: Omit<BannerLabels, "regionRetry">): string {
  return kind === "unsupported" ? labels.regionUnsupported : kind === "denied" ? labels.regionDenied : labels.regionLoadFailed;
}

/**
 * An asynchronous read of the area failed. Shown in place, above whatever the area last showed;
 * `unsupported` offers no retry (the build lacks the capability).
 */
export function RegionErrorBanner({ error, labels, onRetry }: { error: unknown; labels: BannerLabels & Pick<AppCopy, "hostErrors">; onRetry?: () => void }) {
  const untrusted = isWorkspaceUntrusted(error);
  const kind = untrusted ? "denied" : regionErrorKind(error);
  const text = untrusted ? labels.hostErrors.WORKSPACE_UNTRUSTED : regionErrorText(kind, labels);
  return <RegionBanner alert={kind === "error"} text={text} retry={kind !== "unsupported" && onRetry ? { label: labels.regionRetry, run: onRetry } : undefined} />;
}

/** The banner itself, for an area that has words of its own; `alert` when nothing of what was asked for is there. */
export function RegionBanner({ text, alert = false, retry }: { text: string; alert?: boolean; retry?: { label: string; run: () => void } }) {
  return (
    <div className={`region-banner ${alert ? "is-error" : ""}`} role={alert ? "alert" : "status"}>
      <span>{text}</span>
      {retry && <Button size="sm" variant="ghost" onClick={retry.run}>{retry.label}</Button>}
    </div>
  );
}
