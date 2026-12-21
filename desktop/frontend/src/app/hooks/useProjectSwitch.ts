import { useRef, useState } from "react";

export type ProjectSwitchConfirm = { open: boolean; runs: number; proceed(): void; cancel(): void };

type Request = { kind: "pick" } | { kind: "open"; path: string };

/**
 * Switching projects releases this window's attachment to the current project (DT-08 LIFE-01): its
 * running threads keep going in the daemon and can be checked or stopped after switching back. With
 * runs active the switch first says so and waits for the user's confirmation, and Cancel changes
 * nothing; without runs it happens at once.
 *
 * Core's own count decides, read when the switch is asked for: the window hears of a run a round trip
 * after Core has it (StartAgent's reply, `run.started`), and a switch inside that gap went ahead
 * without asking (M1-L09). The window's count stands in only when Core does not answer.
 *
 * Opening the project that is already open, under any spelling, is not a switch (WS-01, HB-D01): the
 * daemon keeps its attachment and runs. Its canonical path is opened at once, without asking; an alias
 * still asks (only Core can tell it is the same project), and the per-window state is reset only when
 * the project Core answers with is another one. A failed open (null) switched nothing (HB-D10).
 */
export function useProjectSwitch(input: {
  workspace: string;
  activeRuns: number;
  countActiveRuns: () => Promise<number>;
  pick: () => Promise<string | null>;
  open: (path: string) => Promise<string | null>;
  onSwitched: () => void;
}): { pickWorkspace(): Promise<void>; openWorkspace(path: string): Promise<void>; confirm: ProjectSwitchConfirm } {
  const [pending, setPending] = useState<{ request: Request; runs: number } | null>(null);
  const latest = useRef(input);
  latest.current = input;

  const perform = async (request: Request) => {
    const { pick, open, onSwitched, workspace } = latest.current;
    const opened = request.kind === "pick" ? await pick() : await open(request.path);
    if (opened !== null && opened !== workspace) onSwitched();
  };
  const request = async (next: Request) => {
    const { activeRuns, countActiveRuns, workspace } = latest.current;
    if (next.kind === "open" && workspace && next.path === workspace) {
      await perform(next);
      return;
    }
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
