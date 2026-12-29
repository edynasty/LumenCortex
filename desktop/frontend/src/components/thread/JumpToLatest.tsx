import { useContext } from "react";
import { Icon } from "../primitives/Icon";
import { usePresence } from "../primitives/usePresence";
import { ThreadCopyContext } from "./thread-copy";

/** Takes a reader who has scrolled up back to the end; its dot says that something was written meanwhile. */
export function JumpToLatest({ open, fresh, onJump }: { open: boolean; fresh: boolean; onJump: () => void }) {
  const words = useContext(ThreadCopyContext);
  const { present, state } = usePresence(open);
  if (!present) return null;
  const label = fresh ? `${words.jumpToLatest} · ${words.newText}` : words.jumpToLatest;
  return (
    <button type="button" className="jump-latest" data-state={state} aria-label={label} title={label} onClick={onJump}>
      <Icon name="moveDown" size={16} />
      {fresh && <span className="jump-dot" />}
    </button>
  );
}
