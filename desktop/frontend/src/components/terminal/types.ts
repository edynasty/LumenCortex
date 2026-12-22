/** A checkout a shell can start in (module-3-ide/DESIGN.md §4.7): its identity, name and path. */
export type TerminalCheckout = { key: string; name: string; path: string };

/** Starts a shell at the root of a checkout; Core names the directory and answers the pty id. */
export type StartTerminal = (cols: number, rows: number) => Promise<string>;

/** The open project's trust. Core runs no shell in an untrusted one. */
export type TerminalTrust = {
  trusted: boolean;
  /** A trust request is in flight, from here or from another entry. */
  trusting: boolean;
  /** Trusts the project; answers "" once it is, else why it is not. */
  onTrust: () => Promise<string>;
};
