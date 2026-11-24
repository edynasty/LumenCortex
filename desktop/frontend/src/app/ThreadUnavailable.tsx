import { EmptyState } from "../components/primitives/EmptyState";
import { Button } from "../components/primitives/Button";
import type { AppCopy } from "../lib/i18n/app-copy";

/** A thread tab whose thread is gone: deleted elsewhere, or no longer in Core's recent page. */
export function ThreadUnavailable({ labels, onClose }: { labels: AppCopy; onClose: () => void }) {
  return (
    <EmptyState
      title={labels.tabUnavailable}
      body={labels.tabUnavailableBody}
      action={<Button onClick={onClose}>{labels.tabClose}</Button>}
    />
  );
}
