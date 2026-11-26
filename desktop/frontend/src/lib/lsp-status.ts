import type { LSPServerStatus } from "../types";

// LSPWorkspaceStatus is the LSP side of a workspace as the inspector shows it: every server Core
// lists, or why the list could not be read. A failed read is not an empty catalogue, so it keeps its
// own field rather than reading as "no servers".
export type LSPWorkspaceStatus = {
  servers: LSPServerStatus[];
  error: string;
};

export const noLSPStatus = (): LSPWorkspaceStatus => ({ servers: [], error: "" });

// lspServerLive reports whether a listed server has a live process: "running" handles a request now,
// "idle" waits for the next one. "stopped" and "unavailable" have none.
export function lspServerLive(server: LSPServerStatus): boolean {
  return server.state === "running" || server.state === "idle";
}
