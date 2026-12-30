import { createContext, useContext, useState, type Dispatch, type ReactNode, type SetStateAction } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";

const DraftContext = createContext<[string, Dispatch<SetStateAction<string>>] | null>(null);

/** Source Control can swap the diff for a log or a read error. Keep unsent text above both. */
export function CommitDrafts({ scope, children }: { scope: string; children: ReactNode }) {
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const update: Dispatch<SetStateAction<string>> = (change) => setDrafts((current) => {
    const value = typeof change === "function" ? change(current[scope] ?? "") : change;
    if (value === current[scope]) return current;
    return { ...current, [scope]: value };
  });
  return <DraftContext.Provider value={[drafts[scope] ?? "", update]}>{children}</DraftContext.Provider>;
}

/** The page's last row: commits what is staged, and pushes. */
type Props = {
  visible: boolean;
  busy: boolean;
  labels: AppCopy;
  onCommit: (message: string) => Promise<boolean>;
  onPush: () => void;
};

export function CommitRow({ visible, busy, labels, onCommit, onPush }: Props) {
  const local = useState("");
  const [message, setMessage] = useContext(DraftContext) ?? local;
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
