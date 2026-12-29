import { useContext, useEffect, useId, useRef, useState } from "react";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { ThreadCopyContext } from "./thread-copy";

type Props = {
  text: string;
  /** Names the thought across its hand-over from the live answer to its row, so one that is open stays open. */
  id: string;
  label: string;
  /** It is being thought now. */
  live?: boolean;
  /** How long it took, when that is known. */
  ms?: number;
  /** It is open: what it stands in has to make room. */
  onOpen?: () => void;
};

const opened = new Set<string>();

/** What the model thought: one quiet line that opens in place. Display only: never copied, noted or sent. */
export function Thought({ text, id, label, live = false, ms, onOpen }: Props) {
  const words = useContext(ThreadCopyContext);
  const [open, setOpen] = useState(() => opened.has(id));
  const body = useRef<HTMLDivElement>(null);
  const bodyId = useId();

  // While it is written, the open thought shows its end.
  useEffect(() => {
    if (open && live && body.current) body.current.scrollTop = body.current.scrollHeight;
  }, [open, live, text]);

  const makeRoom = useRef(onOpen);
  makeRoom.current = onOpen;
  useEffect(() => { if (open) makeRoom.current?.(); }, [open]);

  const toggle = () => {
    if (open) opened.delete(id);
    else opened.add(id);
    setOpen(!open);
  };
  return (
    <div className="thought">
      <button type="button" className="log-line" aria-expanded={open} aria-controls={bodyId} onClick={toggle}>
        <span className="log-mark"><Icon name="effort" size={13} /></span>
        <span className={live ? "is-live-text" : undefined}>{live ? words.thinking : ms === undefined ? label : words.thoughtFor(words.time(ms))}</span>
        <Icon name="expand" size={12} className="log-caret" />
      </button>
      <Fold open={open} id={bodyId}>
        <div ref={body} className="thought-body" tabIndex={0}>{text}</div>
      </Fold>
    </div>
  );
}
