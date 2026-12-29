import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ConfigWarning } from "../../types";
import { Button } from "../primitives/Button";
import { viewWarnings } from "./config-warnings";
import "./config-warnings.css";

type Props = {
  labels: AppCopy;
  warnings: ConfigWarning[];
  trusting: boolean;
  // default_limit is informational; the composer surfaces leave it to the provider panel.
  hideDefaultLimit?: boolean;
  /** Absent where the page already offers trust beside it. */
  onTrust?: () => void;
};

export function ConfigWarnings({ labels, warnings, trusting, hideDefaultLimit = false, onTrust }: Props) {
  const view = viewWarnings(labels, warnings, hideDefaultLimit);
  if (!view.untrustedKeys.length && !view.lines.length) return null;

  return (
    <section className="config-warnings" role="status" aria-label={labels.configWarningsTitle}>
      {view.untrustedKeys.length > 0 && (
        <div className="config-warning-untrusted">
          <div>
            <p>{labels.configWarningUntrusted}</p>
            <ul>{view.untrustedKeys.map((key) => <li key={key}><code>{key}</code></li>)}</ul>
          </div>
          {view.trustable && onTrust && (
            <Button size="sm" disabled={trusting} title={labels.configTrustHint} onClick={onTrust}>
              {trusting ? labels.configTrusting : labels.configTrustWorkspace}
            </Button>
          )}
        </div>
      )}
      {view.lines.map((line, index) => <p key={index}>{line}</p>)}
    </section>
  );
}
