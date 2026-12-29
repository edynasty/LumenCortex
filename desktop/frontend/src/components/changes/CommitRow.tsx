import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";

/** The page's last row: commits what is staged, and pushes. */
type Props = {
  visible: boolean;
  busy: boolean;
  labels: AppCopy;
  onCommit: (message: string) => Promise<boolean>;
  onPush: () => void;
};

export function CommitRow({ visible, busy, labels, onCommit, onPush }: Props) {
  const [message, setMessage] = useState("");
  // Keep the draft with this checkout when a different scope has not loaded yet.
  if (!visible) return null;
  const ready = message.trim() !== "" && !busy;
  return (
    <form
      className="commit-row"
      onSubmit={(event) => {
        event.preventDefault();
        if (!ready) return;
        void onCommit(message.trim()).then((applied) => {
          if (applied) setMessage((now) => now === message ? "" : now);
        });
      }}
    >
      <Icon name="commit" size={14} />
      <input value={message} placeholder={labels.commitPlaceholder} aria-label={labels.commitPlaceholder} onChange={(event) => setMessage(event.target.value)} />
      <Button type="submit" size="sm" disabled={!ready}>{labels.commit}</Button>
      <Button size="sm" variant="ghost" disabled={busy} onClick={onPush}>{labels.push}</Button>
    </form>
  );
}
