import { createContext, useMemo, useRef, useState } from "react";
import type { HarnessDescriptor } from "../../types";

/** Only a clicked host registry command may become terminal input. Agent metadata, prompt
 * content and authentication responses are not sources of shell commands. */
export type HarnessLogin = string & { readonly __registryCommand: unique symbol };
export function loginCommand(descriptor?: HarnessDescriptor): HarnessLogin | undefined {
  const command = descriptor?.loginCommand;
  return command && command.length <= 256 && /^[A-Za-z][A-Za-z0-9._-]*( [A-Za-z0-9._-]+)*$/.test(command)
    ? command as HarnessLogin : undefined;
}

export type LoginRequest = { login: HarnessLogin; isCurrent: () => boolean };
export const HarnessTerminalContext = createContext<{
  request?: LoginRequest;
  open: (login: HarnessLogin) => void;
  consume: (request: LoginRequest, full: boolean) => void;
} | null>(null);

/** The terminal chunk, inventory or shell may still be loading. Keep the click tied to the
 * registry revision through the actual write, even if a previous configuration returns. */
export function useHarnessTerminal(workspace: string, generation: number, trusted: boolean, globalDigest: string,
  reveal: () => void, onFull: () => void) {
  const scope = useMemo(() => ({}), [workspace, generation, trusted, globalDigest]);
  const latest = useRef(scope);
  latest.current = scope;
  const [pending, setPending] = useState<LoginRequest>();
  const request = pending?.isCurrent() ? pending : undefined;
  if (pending && !request) setPending(undefined);
  return {
    request,
    open: (login: HarnessLogin) => {
      if (!workspace || !trusted || pending || latest.current !== scope) return;
      setPending({ login, isCurrent: () => latest.current === scope });
      reveal();
    },
    consume: (request: LoginRequest, full: boolean) => {
      setPending((current) => current === request ? undefined : current);
      if (full) onFull();
    },
  };
}
