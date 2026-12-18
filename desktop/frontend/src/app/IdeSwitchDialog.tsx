/* Asks before the IDE leaves the checkout the user pinned it to (useIdeNavigate, CP-F09). */
import type { AppCopy } from "../lib/i18n/app-copy";
import { fill } from "../lib/i18n/fill";
import { Button } from "../components/primitives/Button";
import { Dialog } from "../components/primitives/Dialog";
import type { IdeSwitchAsk } from "./hooks/useIdeNavigate";

export function IdeSwitchDialog({ ask, labels, onCancel }: {
  ask: IdeSwitchAsk | null;
  labels: Pick<AppCopy, "ideSwitchTitle" | "ideSwitchBody" | "ideSwitchConfirm" | "cancel" | "close">;
  onCancel: () => void;
}) {
  return (
    <Dialog
      open={ask !== null}
      title={labels.ideSwitchTitle}
      description={ask ? fill(labels.ideSwitchBody, { from: ask.from, to: ask.to }) : undefined}
      closeLabel={labels.close}
      onOpenChange={(open) => { if (!open) onCancel(); }}
      footer={(
        <>
          <Button variant="secondary" onClick={onCancel}>{labels.cancel}</Button>
          <Button variant="primary" onClick={() => ask?.confirm()}>{labels.ideSwitchConfirm}</Button>
        </>
      )}
    />
  );
}
