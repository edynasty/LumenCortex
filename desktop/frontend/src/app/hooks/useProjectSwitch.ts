import { useRef, useState } from "react";

export type ProjectSwitchConfirm = { open: boolean; runs: number; proceed(): void; cancel(): void };

type Request = { kind: "pick" } | { kind: "open"; path: string };

/**
 * Switching projects replaces the Core engine, and the previous project's running threads stop with
 * it. With runs active the switch waits for the user's confirmation; without runs it happens at once.
 *
 * Core's own count decides, read when the switch is asked for: the window hears of a run a round trip
 * after Core has it (StartAgent's reply, `run.started`), and a switch inside that gap stopped the run
 * without asking (M1-L09). The window's count stands in only when Core does not answer.
 */
export function useProjectSwitch(input: {
  activeRuns: number;
  countActiveRuns: () => Promise<number>;
  pick: () => Promise<boolean>;
  open: (path: string) => Promise<boolean>;
  onSwitched: () => void;
}): { pickWorkspace(): Promise<void>; openWorkspace(path: string): Promise<void>; confirm: ProjectSwitchConfirm } {
  const [pending, setPending] = useState<{ request: Request; runs: number } | null>(null);
  const latest = useRef(input);
  latest.current = input;

  const perform = async (request: Request) => {
    const { pick, open, onSwitched } = latest.current;
    const switched = request.kind === "pick" ? await pick() : await open(request.path);
    if (switched) onSwitched();
  };
  const request = async (next: Request) => {
    const { activeRuns, countActiveRuns } = latest.current;
    const runs = await countActiveRuns().catch(() => activeRuns);
    if (runs === 0) await perform(next);
    else setPending({ request: next, runs });
  };

  return {
    pickWorkspace: () => request({ kind: "pick" }),
    openWorkspace: (path) => request({ kind: "open", path }),
    confirm: {
      open: pending !== null,
      runs: pending?.runs ?? 0,
      proceed: () => {
        const next = pending?.request;
        setPending(null);
        if (next) void perform(next);
      },
      cancel: () => setPending(null),
    },
  };
}
