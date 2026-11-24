import { useRef, useState } from "react";

export type ProjectSwitchConfirm = { open: boolean; runs: number; proceed(): void; cancel(): void };

type Request = { kind: "pick" } | { kind: "open"; path: string };

/**
 * Switching projects replaces the Core engine, and the previous project's running threads stop with
 * it. With runs active the switch waits for the user's confirmation; without runs it happens at once.
 */
export function useProjectSwitch(input: {
  activeRuns: number;
  pick: () => Promise<boolean>;
  open: (path: string) => Promise<boolean>;
  onSwitched: () => void;
}): { pickWorkspace(): void; openWorkspace(path: string): void; confirm: ProjectSwitchConfirm } {
  const [pending, setPending] = useState<Request | null>(null);
  const latest = useRef(input);
  latest.current = input;

  const perform = async (request: Request) => {
    const { pick, open, onSwitched } = latest.current;
    const switched = request.kind === "pick" ? await pick() : await open(request.path);
    if (switched) onSwitched();
  };
  const request = (next: Request) => {
    if (latest.current.activeRuns === 0) void perform(next);
    else setPending(next);
  };

  return {
    pickWorkspace: () => request({ kind: "pick" }),
    openWorkspace: (path) => request({ kind: "open", path }),
    confirm: {
      open: pending !== null,
      runs: input.activeRuns,
      proceed: () => {
        const next = pending;
        setPending(null);
        if (next) void perform(next);
      },
      cancel: () => setPending(null),
    },
  };
}
