export type ProgramDebugGrant = { enabled: boolean; allowAttach: boolean; allowEvaluate: boolean };

// One adapter with the discovery status the host probe reported. `available: false` carries the
// reason this host cannot run it; the UI shows that instead of a failed launch.
export type ProgramDebugAdapter = {
  id: string;
  language: string;
  available: boolean;
  version?: string;
  reason?: string;
  preset?: boolean;
};

/**
 * The debugger configuration of this Mac and of the open project (module-4-debug DESIGN §3.1). Core
 * builds a project's debugger when the project opens, so `discover` (the setting now) can disagree
 * with `source` (what the open project was opened with) until the project is opened again.
 */
export type ProgramDebugHost = {
  /** LCX_DEBUG_CONFIG decides; the app's setting does not. */
  environment: boolean;
  discover: boolean;
  /** "" = the open project has no debugger. */
  source: "" | "environment" | "setting";
  adapters: ProgramDebugAdapter[];
};

export type ProgramDebugSession = {
  id: string; sessionId: string; runId?: string; adapterId: string;
  state: string; owner: string; epoch: number; threadId?: number; stopEpoch?: number; stopReason?: string;
  startedAt: string; deadline: string; droppedOutput: number; error?: string; targetPid?: number; adapterPid?: number;
  exceptionFilters?: string[] | null;
};

export type ProgramDebugState = {
  adapters: ProgramDebugAdapter[] | null;
  sessions: ProgramDebugSession[] | null;
  grant: ProgramDebugGrant;
};

export type ProgramDebugStart = { sessionId: string; adapterId: string; program: string; args: string[]; prepareForAttach: boolean };
export type ProgramDebugControl = { sessionId: string; debugId: string; epoch: number; action?: string; threadId?: number };

export type ProgramBreakpoint = { line: number; condition?: string; hitCondition?: string };

// The adapter's answer to a breakpoint request, never an echo: a line the adapter could not bind is
// unverified, with the adapter's message when it gave one.
export type ProgramDebugBreakpointState = { line: number; verified: boolean; message?: string; source?: string };
export type ProgramDebugBreakpointResult = {
  path: string;
  breakpoints: ProgramDebugBreakpointState[];
  exceptionFilters: string[];
};

export type ProgramDebugExceptionResult = { selected: string[]; supported: string[] };

export type ProgramDebugFrame = {
  id: number;
  name: string;
  line: number;
  source: { name?: string; path?: string; outsideCheckout: boolean };
};
export type ProgramDebugVariable = { name: string; value: string; type: string; variablesReference: number };

// One bounded inspection. `stale` reports that the reference was minted at an earlier stop, so the
// panel refreshes threads/stack instead of reading an empty variable list as a fact.
export type ProgramDebugView = {
  threads?: { id: number; name: string }[];
  stackFrames?: ProgramDebugFrame[];
  scopes?: { name: string; variablesReference: number }[];
  variables?: ProgramDebugVariable[];
  truncated: boolean;
  stale?: boolean;
};

// The StopInfo of a control call that waited for a stop. reason is breakpoint, step, exception,
// pause, entry, terminated, exited, lost, timeout or pending (async).
export type ProgramDebugStopInfo = {
  reason: string;
  threadId?: number;
  stopEpoch?: number;
  state?: string;
  topFrames?: { id: number; name: string; line: number; path?: string }[];
  exception?: { id?: string; description?: string; breakMode?: string; message?: string };
};

export type ProgramDebugStop = { session: ProgramDebugSession; stop: ProgramDebugStopInfo };

// The cleanup Core ran on a stop: disconnect, detach or kill.
export type ProgramDebugStopResult = { session: ProgramDebugSession; cleanup: string };

export type ProgramDebugEvaluation = { expression: string; value: string; notGranted?: boolean; stale?: boolean };