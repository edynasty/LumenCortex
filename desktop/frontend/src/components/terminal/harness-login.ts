import { createContext, useState } from "react";

/** Login is a local gesture, never an instruction received from a peer. */
export type HarnessLogin = "omp" | "agy";
export function loginCommand(id: HarnessLogin) {
  return id === "omp" ? "omp login" : "agy acp --login";
}

type Request = { id: HarnessLogin; workspace: string; generation: number };
export const HarnessTerminalContext = createContext<{
  request?: Request;
  open: (id: HarnessLogin) => void;
  consume: (request: Request, full: boolean) => void;
} | null>(null);

/** The terminal chunk may still be loading. Hold at most one launch, scoped to this workspace. */
export function useHarnessTerminal(workspace: string, generation: number, reveal: () => void, onFull: () => void) {
  const [pending, setPending] = useState<Request>();
  return {
    request: pending?.workspace === workspace && pending.generation === generation ? pending : undefined,
    open: (id: HarnessLogin) => {
      setPending({ id, workspace, generation });
      reveal();
    },
    consume: (request: Request, full: boolean) => {
      setPending((current) => current === request ? undefined : current);
      if (full) onFull();
    },
  };
}
