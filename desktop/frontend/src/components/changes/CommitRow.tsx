import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";

/** The page's last row: commits what is staged, and pushes. */
export function CommitRow({ busy, labels, onCommit, onPush }: { busy: boolean; labels: AppCopy; onCommit: (message: string) => void; onPush: () => void }) {
  const [message, setMessage] = useState("");
  const ready = message.trim() !== "" && !busy;
  return (
    <form
      className="commit-row"
      onSubmit={(event) => {
        event.preventDefault();
        if (!ready) return;
        onCommit(message.trim());
        setMessage("");
      }}
    >
      <Icon name="commit" size={14} />
      <input value={message} placeholder={labels.commitPlaceholder} aria-label={labels.commitPlaceholder} onChange={(event) => setMessage(event.target.value)} />
      <Button type="submit" size="sm" disabled={!ready}>{labels.commit}</Button>
      <Button size="sm" variant="ghost" disabled={busy} onClick={onPush}>{labels.push}</Button>
    </form>
  );
}
