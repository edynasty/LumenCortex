import { useEffect, useRef, useState } from "react";
import { copyText } from "../../lib/clipboard";
import { Icon } from "../primitives/Icon";

/** Copies a message; for a moment its mark says that it did. */
export function CopyAction({ text, labels }: { text: string; labels: { copy: string; copied: string } }) {
  const [copied, setCopied] = useState(false);
  const timer = useRef(0);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const label = copied ? labels.copied : labels.copy;
  return (
    <button
      type="button"
      className="msg-action"
      aria-label={label}
      title={label}
      onClick={async () => {
        if (!(await copyText(text))) return;
        setCopied(true);
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => setCopied(false), 1200);
      }}
    >
      <span className="mark-swap" key={copied ? "done" : "copy"}><Icon name={copied ? "checkmark" : "copy"} size={13} /></span>
    </button>
  );
}
