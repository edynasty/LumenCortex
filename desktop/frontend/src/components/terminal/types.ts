/** A checkout a shell can start in (module-3-ide/DESIGN.md §4.7): its identity, name and path. */
export type TerminalCheckout = { key: string; name: string; path: string };

/** Starts a shell at the root of a checkout; Core names the directory and answers the pty id. */
export type StartTerminal = (cols: number, rows: number) => Promise<string>;
