import { useEffect, useRef, useState } from "react";
import { bridge } from "../../../lib/bridge";
import { debugControlFor } from "../../../lib/program-debug-types";
import type { ProgramDebugSession } from "../../../lib/program-debug-types";
import { errorMessage } from "./debug-copy";

const OUTPUT_LIMIT = 256 * 1024;
type Line = { offset: string; text: string; bytes: number };
type Output = {
  key: string;
  offset: string;
  lines: Line[];
  bytes: number;
  omitted: boolean;
  ended: boolean;
  error: string;
  decoder: TextDecoder;
};

/** A read-only subscription while the console is open. No debugger action is needed to close it. */
export function useDaemonDebugOutput(visible: boolean, session: ProgramDebugSession | undefined) {
  const target = session?.target;
  const key = target ? `${session.sessionId}:${target.serverInstanceId}:${target.debugId}` : "";
  const latest = useRef(session);
  latest.current = session;
  const stored = useRef<Output | null>(null);
  const [output, show] = useState<Output | null>(null);
  const [retry, setRetry] = useState(0);
  const attempt = useRef(0);

  useEffect(() => {
    const current = latest.current;
    if (!visible || !key || !current?.target) return;
    const control = debugControlFor(current.sessionId, current);
    let next = stored.current?.key === key ? stored.current : {
      key, offset: "0", lines: [], bytes: 0, omitted: false, ended: false, error: "", decoder: new TextDecoder(),
    };
    if (next.ended || (next.error && retry === attempt.current)) return;
    attempt.current = retry;
    let closed = false;
    void (async () => {
      try {
        while (!closed) {
          const { items } = await bridge.readProgramDebugOutput(control, next.offset);
          if (closed) return;
          if (stored.current?.key === key) next = stored.current;
          if (!items?.length && !next.error) continue;
          next = { ...next, error: "", lines: [...next.lines] };
          for (const item of items ?? []) {
            next.offset = item.nextOffset;
            if (item.kind === "gap" || item.omissionVisible) {
              next.omitted = true;
              next.decoder = new TextDecoder();
            } else if (item.kind === "data" && item.dataBase64) {
              const bytes = Uint8Array.from(atob(item.dataBase64), (ch) => ch.charCodeAt(0));
              const text = next.decoder.decode(bytes, { stream: true });
              if (text) next.lines.push({ offset: item.offset, text, bytes: bytes.length });
              next.bytes += text ? bytes.length : 0;
            } else if (item.kind === "end") {
              const text = next.decoder.decode();
              if (text) next.lines.push({ offset: item.offset, text, bytes: 0 });
              next.ended = true;
            }
          }
          while (next.bytes > OUTPUT_LIMIT || next.lines.length > 500) {
            const first = next.lines.shift();
            next.bytes -= first?.bytes ?? 0;
            next.omitted = true;
          }
          stored.current = next;
          show(next);
          if (next.ended) return;
        }
      } catch (cause) {
        // Includes a stale controller or disconnect. A newer view never retries this subscription.
        if (!closed) {
          const failed = { ...(stored.current?.key === key ? stored.current : next), error: errorMessage(cause) };
          stored.current = failed;
          show(failed);
        }
      }
    })();
    return () => { closed = true; };
  }, [key, visible, retry]);

  return {
    output: output?.key === key ? output : null,
    retry: () => setRetry((value) => value + 1),
    clear: () => {
      const current = stored.current;
      if (current?.key !== key) return;
      const cleared = { ...current, lines: [], bytes: 0, omitted: false };
      stored.current = cleared;
      show(cleared);
    },
  };
}
