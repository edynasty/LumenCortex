import { useContext, useId, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ConfigWarning } from "../../types";
import { viewWarnings } from "../config/config-warnings";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { ThreadCopyContext } from "./thread-copy";

type Props = { labels: AppCopy; warnings: ConfigWarning[]; trusting: boolean; onTrust: () => void };

/**
 * What the composer's next run will not take from the configuration: one line by the composer with its
 * action. Which settings, and what trusting the project does, opens in place. The settings pages show the
 * same findings in full (ConfigWarnings).
 */
export function ConfigNotice({ labels, warnings, trusting, onTrust }: Props) {
  const words = useContext(ThreadCopyContext);
  const [open, setOpen] = useState(false);
  const detailId = useId();
  const { untrustedKeys, trustable, lines } = viewWarnings(labels, warnings, true);
  if (!untrustedKeys.length && !lines.length) return null;
  const only = !untrustedKeys.length && lines.length === 1;
  const text = untrustedKeys.length ? words.ignoredSettings(untrustedKeys.length) : only ? lines[0] : words.configNotes(lines.length);
  return (
    <section className="dock-notice" role="status" aria-label={labels.configWarningsTitle}>
      <div className="dock-notice-line">
        <Icon name="stale" size={13} />
        <span className="dock-notice-text" title={text}>{text}</span>
        {!only && (
          <button type="button" className="thread-inline-action" aria-expanded={open} aria-controls={detailId} onClick={() => setOpen(!open)}>
            {words.details}<Icon name="expand" size={12} className="log-turn" />
          </button>
        )}
        {trustable && (
          <button type="button" className="thread-inline-action is-main" disabled={trusting} onClick={onTrust}>
            {trusting ? labels.configTrusting : labels.configTrustWorkspace}
          </button>
        )}
      </div>
      <Fold open={open} id={detailId}>
        <div className="dock-notice-details">
          {untrustedKeys.length > 0 && <p>{labels.configWarningUntrusted} {untrustedKeys.map((key) => <code key={key}>{key}</code>)}</p>}
          {trustable && <p>{labels.configTrustHint}</p>}
          {lines.map((line) => <p key={line}>{line}</p>)}
        </div>
      </Fold>
    </section>
  );
}
